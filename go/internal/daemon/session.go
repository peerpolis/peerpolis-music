package daemon

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/protobuf/proto"
)

const (
	// MaxPartyReactionHistory bounds the in-memory ephemeral reaction ring buffer per room.
	MaxPartyReactionHistory = 50
	// MaxReactionEmojiRunes caps emoji/code strings in ephemeral room reactions.
	MaxReactionEmojiRunes = 16
	// MaxReactionTextRunes caps short ephemeral room reaction text messages.
	MaxReactionTextRunes = 160

	defaultPartyResolveTimeout = 15 * time.Second
	defaultPartyLeaveTimeout   = 2 * time.Second
)

// ErrPartyNotActive is returned when a party command is issued while not joined to any session.
var ErrPartyNotActive = errors.New("listening party is not active")

// ErrPartyNotHost is returned when a non-host participant attempts a host-only transport command.
var ErrPartyNotHost = errors.New("only the current listening party host can perform this action")

// ErrPartySelfGroupUnsupported is returned when attempting to start a Listening Party on Tier 0 SELF.
var ErrPartySelfGroupUnsupported = errors.New("listening parties are not available on Tier 0 Self-Groups")

// ==========================================
// Typed gRPC Session Wrappers on *Client
// ==========================================

// JoinGroupSession executes DaemonService.JoinGroupSession.
func (c *Client) JoinGroupSession(ctx context.Context, groupID, displayName string) (*pbv1.SessionState, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	resp, err := svc.JoinGroupSession(ctx, &pbv1.JoinGroupSessionRequest{
		GroupId:     id,
		DisplayName: strings.TrimSpace(displayName),
	})
	if err != nil {
		return nil, err
	}
	return resp.GetState(), nil
}

// LeaveGroupSession executes DaemonService.LeaveGroupSession.
func (c *Client) LeaveGroupSession(ctx context.Context, groupID string) (*pbv1.LeaveGroupSessionResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	return svc.LeaveGroupSession(ctx, &pbv1.LeaveGroupSessionRequest{
		GroupId: id,
	})
}

// SendSessionCommand executes DaemonService.SendSessionCommand.
func (c *Client) SendSessionCommand(ctx context.Context, groupID string, cmd *pbv1.SessionCommand) (*pbv1.SessionState, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	if cmd == nil {
		return nil, errors.New("session command must not be nil")
	}
	resp, err := svc.SendSessionCommand(ctx, &pbv1.SendSessionCommandRequest{
		GroupId: id,
		Command: cmd,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetState(), nil
}

// GetGroupSession executes DaemonService.GetGroupSession (empty groupID returns all active sessions).
func (c *Client) GetGroupSession(ctx context.Context, groupID string) (*pbv1.GetGroupSessionResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.GetGroupSession(ctx, &pbv1.GetGroupSessionRequest{
		GroupId: strings.TrimSpace(groupID),
	})
}

// WatchGroupSession opens a DaemonService.WatchGroupSession server stream.
func (c *Client) WatchGroupSession(ctx context.Context, groupID string) (pbv1.DaemonService_WatchGroupSessionClient, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.WatchGroupSession(ctx, &pbv1.WatchGroupSessionRequest{
		GroupId: strings.TrimSpace(groupID),
	})
}

// ==========================================
// Pure-Go Drift Calculation & Sanitization
// ==========================================

// ComputeTargetPositionMS computes the deterministic target playback offset in milliseconds
// from SessionState at nowMS:
//   - When is_playing == true: reference_pos_ms + max(0, now_ms - reference_wall_ms),
//     clamped to [0, active_track.duration_ms] when duration_ms > 0.
//   - When is_playing == false: frozen at clamped reference_pos_ms.
func ComputeTargetPositionMS(state *pbv1.SessionState, nowMS int64) int64 {
	if state == nil {
		return 0
	}
	pos := state.GetReferencePosMs()
	if pos < 0 {
		pos = 0
	}
	if state.GetIsPlaying() {
		elapsed := nowMS - state.GetReferenceWallMs()
		if elapsed > 0 {
			pos += elapsed
		}
	}
	if tr := state.GetActiveTrack(); tr != nil && tr.GetDurationMs() > 0 && pos > tr.GetDurationMs() {
		pos = tr.GetDurationMs()
	}
	return pos
}

// IsHostOnlySessionCommand reports whether cmdType requires the sender to be the current session host.
func IsHostOnlySessionCommand(cmdType pbv1.SessionCommandType) bool {
	switch cmdType {
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY,
		pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PAUSE,
		pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SEEK,
		pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK,
		pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_NEXT,
		pbv1.SessionCommandType_SESSION_COMMAND_TYPE_TRANSFER_HOST:
		return true
	default:
		return false
	}
}

// SanitizePartyReaction strips ASCII control characters, trims whitespace, caps rune lengths,
// and ensures at least one of emoji or text is non-empty.
func SanitizePartyReaction(emoji, text string) (cleanEmoji, cleanText string, err error) {
	cleanEmoji = truncateRunes(stripControlRunes(strings.TrimSpace(emoji)), MaxReactionEmojiRunes)
	cleanText = truncateRunes(stripControlRunes(strings.TrimSpace(text)), MaxReactionTextRunes)
	if cleanEmoji == "" && cleanText == "" {
		return "", "", errors.New("reaction requires an emoji or message")
	}
	return cleanEmoji, cleanText, nil
}

func stripControlRunes(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			if r == '\n' || r == '\r' || r == '\t' {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

// ==========================================
// Interfaces & Normalized JSON DTOs
// ==========================================

// SessionClientAPI narrows the *Client surface required by PartySessionManager.
type SessionClientAPI interface {
	IsConnected() bool
	Status() DaemonStatus
	GetGroup(ctx context.Context, groupID string) (*pbv1.GetGroupResponse, error)
	ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error)
	JoinGroupSession(ctx context.Context, groupID, displayName string) (*pbv1.SessionState, error)
	LeaveGroupSession(ctx context.Context, groupID string) (*pbv1.LeaveGroupSessionResponse, error)
	SendSessionCommand(ctx context.Context, groupID string, cmd *pbv1.SessionCommand) (*pbv1.SessionState, error)
	GetGroupSession(ctx context.Context, groupID string) (*pbv1.GetGroupSessionResponse, error)
	WatchGroupSession(ctx context.Context, groupID string) (pbv1.DaemonService_WatchGroupSessionClient, error)
}

// PartyResolvedStream carries the resolved playback stream details for an active party track.
type PartyResolvedStream struct {
	StreamURL   string         `json:"stream_url,omitempty"`
	Candidate   map[string]any `json:"candidate,omitempty"`
	Codec       string         `json:"codec,omitempty"`
	Visibility  string         `json:"visibility,omitempty"`
	Tier        int            `json:"tier,omitempty"`
	SourceLabel string         `json:"source_label,omitempty"`
	GroupName   string         `json:"group_name,omitempty"`
	Seeders     int            `json:"seeders,omitempty"`
	CoverPath   string         `json:"cover_path,omitempty"`
}

// PartyStreamResolver abstracts StreamResolver so daemon does not import resolvers (avoiding cycles).
type PartyStreamResolver interface {
	ResolvePartyTrack(ctx context.Context, sessionGroupID string, track *pbv1.SessionTrackRef) (*PartyResolvedStream, error)
}

// PartyTrackDTO is the normalized JSON projection of pbv1.SessionTrackRef plus resolved local stream info.
type PartyTrackDTO struct {
	GroupID           string         `json:"group_id,omitempty"`
	ManifestID        string         `json:"manifest_id,omitempty"`
	PiecesRootHex     string         `json:"pieces_root_hex,omitempty"`
	Title             string         `json:"title"`
	Artist            string         `json:"artist,omitempty"`
	ArtistName        string         `json:"artist_name,omitempty"`
	Album             string         `json:"album,omitempty"`
	AlbumTitle        string         `json:"album_title,omitempty"`
	DurationMS        int64          `json:"duration_ms"`
	RecordingMBID     string         `json:"recording_mbid,omitempty"`
	AddedByUserID     string         `json:"added_by_user_id,omitempty"`
	AddedByName       string         `json:"added_by_name,omitempty"`
	StreamURL         string         `json:"stream_url,omitempty"`
	StreamResolving   bool           `json:"stream_resolving,omitempty"`
	StreamError       string         `json:"stream_error,omitempty"`
	ResolvedCandidate map[string]any `json:"resolved_candidate,omitempty"`
	CoverPath         string         `json:"cover_path,omitempty"`
	Codec             string         `json:"codec,omitempty"`
	Visibility        string         `json:"visibility,omitempty"`
	Tier              int            `json:"tier,omitempty"`
	SourceLabel       string         `json:"source_label,omitempty"`
	GroupName         string         `json:"group_name,omitempty"`
	Seeders           int            `json:"seeders,omitempty"`
}

// PartyParticipantDTO is the normalized JSON projection of pbv1.SessionParticipant.
type PartyParticipantDTO struct {
	UserID      string `json:"user_id"`
	PeerID      string `json:"peer_id"`
	DeviceID    string `json:"device_id,omitempty"`
	DisplayName string `json:"display_name"`
	LastSeenMS  int64  `json:"last_seen_ms"`
	IsHost      bool   `json:"is_host"`
	IsLocal     bool   `json:"is_local"`
}

// PartyReactionDTO is the normalized ephemeral room reaction / short message event payload.
type PartyReactionDTO struct {
	GroupID      string `json:"group_id"`
	SessionID    string `json:"session_id,omitempty"`
	SenderPeerID string `json:"sender_peer_id,omitempty"`
	SenderUserID string `json:"sender_user_id,omitempty"`
	SenderName   string `json:"sender_name"`
	Emoji        string `json:"emoji,omitempty"`
	Text         string `json:"text,omitempty"`
	EmojiOrText  string `json:"emoji_or_text"`
	TimestampMS  int64  `json:"timestamp_ms"`
}

// PartyStateDTO is the normalized room snapshot emitted in "party.state" and returned by party commands.
type PartyStateDTO struct {
	Active           bool                  `json:"active"`
	SessionID        string                `json:"session_id,omitempty"`
	GroupID          string                `json:"group_id,omitempty"`
	GroupName        string                `json:"group_name,omitempty"`
	HostPeerID       string                `json:"host_peer_id,omitempty"`
	HostDisplayName  string                `json:"host_display_name,omitempty"`
	IsLocalHost      bool                  `json:"is_local_host"`
	LocalPeerID      string                `json:"local_peer_id,omitempty"`
	Version          uint64                `json:"version"`
	UpdatedAtMS      int64                 `json:"updated_at_ms"`
	IsPlaying        bool                  `json:"is_playing"`
	TargetPosMS      int64                 `json:"target_pos_ms"`
	ReferenceWallMS  int64                 `json:"reference_wall_ms"`
	ReferencePosMS   int64                 `json:"reference_pos_ms"`
	ComputedAtMS     int64                 `json:"computed_at_ms"`
	ActiveTrack      *PartyTrackDTO        `json:"active_track,omitempty"`
	Queue            []PartyTrackDTO       `json:"queue"`
	Participants     []PartyParticipantDTO `json:"participants"`
	ParticipantCount int                   `json:"participant_count"`
	RecentReactions  []PartyReactionDTO    `json:"recent_reactions"`
}

// PartyHostChangedDTO is emitted on "party.hostChanged" when deterministic host handoff occurs.
type PartyHostChangedDTO struct {
	GroupID            string `json:"group_id"`
	SessionID          string `json:"session_id,omitempty"`
	PreviousHostPeerID string `json:"previous_host_peer_id,omitempty"`
	HostPeerID         string `json:"host_peer_id"`
	HostDisplayName    string `json:"host_display_name,omitempty"`
	IsLocalHost        bool   `json:"is_local_host"`
	Version            uint64 `json:"version"`
	TimestampMS        int64  `json:"timestamp_ms"`
}

// PartyEndedDTO is emitted on "party.ended" when the local node leaves or the room ends.
type PartyEndedDTO struct {
	GroupID     string `json:"group_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	Reason      string `json:"reason"`
	TimestampMS int64  `json:"timestamp_ms"`
}

// PartyErrorDTO is emitted on "party.error" for stream disconnect or resolution errors.
type PartyErrorDTO struct {
	GroupID     string `json:"group_id,omitempty"`
	Error       string `json:"error"`
	Recoverable bool   `json:"recoverable"`
	TimestampMS int64  `json:"timestamp_ms"`
}

// PartyLeaveResult is returned by Leave().
type PartyLeaveResult struct {
	Active  bool   `json:"active"`
	Left    bool   `json:"left"`
	GroupID string `json:"group_id,omitempty"`
}

// ==========================================
// PartySessionManager (100% In-Memory)
// ==========================================

// PartySessionManager maintains at most one active Group Listening Party in RAM,
// manages the WatchGroupSession gRPC stream cleanly without goroutine leaks,
// auto-resolves active tracks into loopback stream URLs, and emits non-blocking UI push events.
type PartySessionManager struct {
	client         SessionClientAPI
	streamResolver PartyStreamResolver
	onEvent        EventHandler
	clock          func() time.Time
	logger         *slog.Logger

	mu              sync.Mutex
	closed          bool
	activeGroupID   string
	activeGroupName string
	activeSessionID string
	lastState       *pbv1.SessionState
	lastHostPeerID  string

	watchGen      uint64
	watchCancel   context.CancelFunc
	watchWG       sync.WaitGroup
	resolveGen    uint64
	resolveCancel context.CancelFunc
	resolveWG     sync.WaitGroup

	activeTrackKey  string
	resolvedStream  *PartyResolvedStream
	streamResolving bool
	streamErr       string
	reactions       []PartyReactionDTO
}

// NewPartySessionManager creates a new in-memory Listening Party session manager.
func NewPartySessionManager(
	client SessionClientAPI,
	streamResolver PartyStreamResolver,
	onEvent EventHandler,
	logger *slog.Logger,
) *PartySessionManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &PartySessionManager{
		client:         client,
		streamResolver: streamResolver,
		onEvent:        onEvent,
		clock:          time.Now,
		logger:         logger,
		reactions:      make([]PartyReactionDTO, 0, MaxPartyReactionHistory),
	}
}

// SetClock overrides the wall clock (for deterministic unit tests).
func (m *PartySessionManager) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.clock = fn
	m.mu.Unlock()
}

// ActiveGroupID returns the currently joined party group_id, or empty if inactive.
func (m *PartySessionManager) ActiveGroupID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeGroupID
}

// Join joins (or switches to) the ephemeral Listening Party for groupID.
// Joining a new group cleanly cancels the previous WatchGroupSession stream and leaves the previous room.
func (m *PartySessionManager) Join(ctx context.Context, groupID, displayName string) (PartyStateDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m.client == nil || !m.client.IsConnected() {
		return PartyStateDTO{}, ErrNotConnected
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return PartyStateDTO{}, errors.New("group_id is required")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return PartyStateDTO{}, errors.New("party session manager is closed")
	}
	prevGroupID := m.activeGroupID
	m.mu.Unlock()

	groupName, tier, err := m.lookupGroupInfo(ctx, id)
	if err == nil && tier == pbv1.GroupTier_GROUP_TIER_SELF {
		return PartyStateDTO{}, ErrPartySelfGroupUnsupported
	}
	if groupName == "" {
		groupName = id
	}

	// If already in a different group, cleanly tear down the previous session & stream first.
	if prevGroupID != "" && prevGroupID != id {
		m.stopActiveSession(ctx, true, "switched_group", false)
	}

	state, err := m.client.JoinGroupSession(ctx, id, strings.TrimSpace(displayName))
	if err != nil {
		return PartyStateDTO{}, err
	}
	if state == nil {
		return PartyStateDTO{}, errors.New("daemon returned empty session state")
	}

	var (
		dto          PartyStateDTO
		needWatcher  bool
		watchCtx     context.Context
		watchGen     uint64
		needResolve  bool
		resolveCtx   context.Context
		resolveGen   uint64
		trackToRes   *pbv1.SessionTrackRef
		resolveGrpID string
	)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return PartyStateDTO{}, errors.New("party session manager is closed")
	}
	isSameActive := (m.activeGroupID == id && m.watchCancel != nil)
	if !isSameActive {
		m.activeGroupID = id
		m.activeGroupName = groupName
		m.activeSessionID = state.GetSessionId()
		m.lastHostPeerID = state.GetHostPeerId()
		m.reactions = m.reactions[:0]
		m.activeTrackKey = ""
		m.resolvedStream = nil
		m.streamResolving = false
		m.streamErr = ""

		m.watchGen++
		watchGen = m.watchGen
		watchCtx, m.watchCancel = context.WithCancel(context.Background())
		m.watchWG.Add(1)
		needWatcher = true
	} else if groupName != "" {
		m.activeGroupName = groupName
	}

	m.lastState = cloneSessionState(state)
	m.activeSessionID = state.GetSessionId()
	if state.GetHostPeerId() != "" {
		m.lastHostPeerID = state.GetHostPeerId()
	}

	needResolve, resolveCtx, resolveGen, trackToRes, resolveGrpID = m.prepareTrackResolveLocked(state)
	dto = m.buildStateDTOLocked(m.nowMSLocked())
	m.mu.Unlock()

	if needWatcher {
		go m.watchSessionLoop(watchCtx, id, watchGen)
	}
	if needResolve {
		go m.resolveActiveTrackAsync(resolveCtx, resolveGrpID, resolveGen, trackToRes)
	}

	m.emit("party.state", dto)
	return dto, nil
}

// Leave cleanly exits the active Listening Party, cancels its WatchGroupSession stream,
// clears all ephemeral RAM state, and emits party.ended.
func (m *PartySessionManager) Leave(ctx context.Context) (PartyLeaveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	prevGroupID, _, hadActive := m.stopActiveSession(ctx, true, "left", true)
	if !hadActive {
		return PartyLeaveResult{Active: false, Left: false}, nil
	}
	return PartyLeaveResult{
		Active:  false,
		Left:    true,
		GroupID: prevGroupID,
	}, nil
}

// Status returns the current active room snapshot (recomputing live target_pos_ms)
// or {active: false}. If no local watcher is running yet while daemon reports an active
// session, Status rehydrates local tracking and attaches a WatchGroupSession stream.
func (m *PartySessionManager) Status(ctx context.Context) (PartyStateDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	m.mu.Lock()
	if m.activeGroupID != "" && m.lastState != nil {
		dto := m.buildStateDTOLocked(m.nowMSLocked())
		m.mu.Unlock()
		return dto, nil
	}
	closed := m.closed
	m.mu.Unlock()

	if closed || m.client == nil || !m.client.IsConnected() {
		return inactivePartyStateDTO(), nil
	}

	resp, err := m.client.GetGroupSession(ctx, "")
	if err != nil {
		return inactivePartyStateDTO(), nil
	}
	var st *pbv1.SessionState
	if resp.GetState() != nil && resp.GetActive() {
		st = resp.GetState()
	} else if len(resp.GetActiveSessions()) > 0 {
		st = resp.GetActiveSessions()[0]
	}
	if st == nil || strings.TrimSpace(st.GetGroupId()) == "" {
		return inactivePartyStateDTO(), nil
	}

	groupID := strings.TrimSpace(st.GetGroupId())
	groupName, tier, grpErr := m.lookupGroupInfo(ctx, groupID)
	if grpErr == nil && tier == pbv1.GroupTier_GROUP_TIER_SELF {
		return inactivePartyStateDTO(), nil
	}
	if groupName == "" {
		groupName = groupID
	}

	var (
		dto          PartyStateDTO
		needWatcher  bool
		watchCtx     context.Context
		watchGen     uint64
		needResolve  bool
		resolveCtx   context.Context
		resolveGen   uint64
		trackToRes   *pbv1.SessionTrackRef
		resolveGrpID string
	)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return inactivePartyStateDTO(), nil
	}
	if m.activeGroupID == "" {
		m.activeGroupID = groupID
		m.activeGroupName = groupName
		m.activeSessionID = st.GetSessionId()
		m.lastState = cloneSessionState(st)
		m.lastHostPeerID = st.GetHostPeerId()
		m.reactions = m.reactions[:0]
		m.watchGen++
		watchGen = m.watchGen
		watchCtx, m.watchCancel = context.WithCancel(context.Background())
		m.watchWG.Add(1)
		needWatcher = true
		needResolve, resolveCtx, resolveGen, trackToRes, resolveGrpID = m.prepareTrackResolveLocked(st)
	}
	dto = m.buildStateDTOLocked(m.nowMSLocked())
	m.mu.Unlock()

	if needWatcher {
		go m.watchSessionLoop(watchCtx, groupID, watchGen)
	}
	if needResolve {
		go m.resolveActiveTrackAsync(resolveCtx, resolveGrpID, resolveGen, trackToRes)
	}
	if needWatcher {
		m.emit("party.state", dto)
	}
	return dto, nil
}

// SendCommand validates local role hygiene, dispatches SendSessionCommand to peerpolisd,
// updates in-memory state, and returns the refreshed normalized PartyStateDTO.
func (m *PartySessionManager) SendCommand(ctx context.Context, cmd *pbv1.SessionCommand) (PartyStateDTO, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m.client == nil || !m.client.IsConnected() {
		return PartyStateDTO{}, ErrNotConnected
	}
	if cmd == nil || cmd.GetType() == pbv1.SessionCommandType_SESSION_COMMAND_TYPE_UNSPECIFIED {
		return PartyStateDTO{}, errors.New("session command type is required")
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return PartyStateDTO{}, errors.New("party session manager is closed")
	}
	groupID := m.activeGroupID
	curState := cloneSessionState(m.lastState)
	nowMS := m.nowMSLocked()
	m.mu.Unlock()

	if groupID == "" {
		return PartyStateDTO{}, ErrPartyNotActive
	}

	localPeerID := strings.TrimSpace(m.client.Status().NodePeerID)
	if IsHostOnlySessionCommand(cmd.GetType()) && curState != nil {
		hostPeer := strings.TrimSpace(curState.GetHostPeerId())
		if hostPeer != "" && localPeerID != "" && hostPeer != localPeerID {
			return PartyStateDTO{}, ErrPartyNotHost
		}
	}

	cmdCopy := proto.Clone(cmd).(*pbv1.SessionCommand)
	if cmdCopy.IssuedAtMs <= 0 {
		cmdCopy.IssuedAtMs = nowMS
	}

	updated, err := m.client.SendSessionCommand(ctx, groupID, cmdCopy)
	if err != nil {
		return PartyStateDTO{}, err
	}

	if updated == nil {
		m.mu.Lock()
		dto := m.buildStateDTOLocked(m.nowMSLocked())
		m.mu.Unlock()
		return dto, nil
	}

	var (
		dto          PartyStateDTO
		hostChanged  *PartyHostChangedDTO
		needResolve  bool
		resolveCtx   context.Context
		resolveGen   uint64
		trackToRes   *pbv1.SessionTrackRef
		resolveGrpID string
	)

	m.mu.Lock()
	if m.activeGroupID == groupID {
		prevHost := m.lastHostPeerID
		m.lastState = cloneSessionState(updated)
		m.activeSessionID = updated.GetSessionId()
		nextHost := updated.GetHostPeerId()
		if prevHost != "" && nextHost != "" && prevHost != nextHost {
			hc := m.buildHostChangedDTOLocked(prevHost, nextHost, m.nowMSLocked())
			hostChanged = &hc
		}
		if nextHost != "" {
			m.lastHostPeerID = nextHost
		}
		needResolve, resolveCtx, resolveGen, trackToRes, resolveGrpID = m.prepareTrackResolveLocked(updated)
	}
	dto = m.buildStateDTOLocked(m.nowMSLocked())
	m.mu.Unlock()

	if needResolve {
		go m.resolveActiveTrackAsync(resolveCtx, resolveGrpID, resolveGen, trackToRes)
	}
	if hostChanged != nil {
		m.emit("party.hostChanged", *hostChanged)
	}
	return dto, nil
}

// Close cancels active WatchGroupSession and stream-resolve goroutines, waits for zero leaks,
// sends a best-effort LeaveGroupSession if still active, and clears all in-memory state.
func (m *PartySessionManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	groupID := m.activeGroupID
	watchCancel := m.watchCancel
	resolveCancel := m.resolveCancel
	m.watchCancel = nil
	m.resolveCancel = nil
	m.activeGroupID = ""
	m.activeGroupName = ""
	m.activeSessionID = ""
	m.lastState = nil
	m.lastHostPeerID = ""
	m.activeTrackKey = ""
	m.resolvedStream = nil
	m.streamResolving = false
	m.streamErr = ""
	m.reactions = nil
	m.mu.Unlock()

	if watchCancel != nil {
		watchCancel()
	}
	if resolveCancel != nil {
		resolveCancel()
	}
	m.watchWG.Wait()
	m.resolveWG.Wait()

	if groupID != "" && m.client != nil && m.client.IsConnected() {
		leaveCtx, cancel := context.WithTimeout(context.Background(), defaultPartyLeaveTimeout)
		_, _ = m.client.LeaveGroupSession(leaveCtx, groupID)
		cancel()
	}
}

func (m *PartySessionManager) stopActiveSession(
	ctx context.Context,
	sendLeaveRPC bool,
	reason string,
	emitEnded bool,
) (prevGroupID string, prevSessionID string, hadActive bool) {
	m.mu.Lock()
	if m.activeGroupID == "" {
		m.mu.Unlock()
		return "", "", false
	}
	prevGroupID = m.activeGroupID
	prevSessionID = m.activeSessionID
	watchCancel := m.watchCancel
	resolveCancel := m.resolveCancel
	m.watchGen++
	m.resolveGen++
	m.watchCancel = nil
	m.resolveCancel = nil
	m.activeGroupID = ""
	m.activeGroupName = ""
	m.activeSessionID = ""
	m.lastState = nil
	m.lastHostPeerID = ""
	m.activeTrackKey = ""
	m.resolvedStream = nil
	m.streamResolving = false
	m.streamErr = ""
	m.reactions = m.reactions[:0]
	nowMS := m.nowMSLocked()
	m.mu.Unlock()

	if watchCancel != nil {
		watchCancel()
	}
	if resolveCancel != nil {
		resolveCancel()
	}
	m.watchWG.Wait()
	m.resolveWG.Wait()

	if sendLeaveRPC && m.client != nil && m.client.IsConnected() {
		leaveCtx, cancel := context.WithTimeout(ctx, defaultPartyLeaveTimeout)
		if _, err := m.client.LeaveGroupSession(leaveCtx, prevGroupID); err != nil {
			m.logger.Debug("leave group session RPC failed", "group_id", prevGroupID, "error", err)
		}
		cancel()
	}

	if emitEnded {
		m.emit("party.ended", PartyEndedDTO{
			GroupID:     prevGroupID,
			SessionID:   prevSessionID,
			Reason:      reason,
			TimestampMS: nowMS,
		})
	}
	return prevGroupID, prevSessionID, true
}

func (m *PartySessionManager) watchSessionLoop(watchCtx context.Context, groupID string, myWatchGen uint64) {
	defer m.watchWG.Done()

	stream, err := m.client.WatchGroupSession(watchCtx, groupID)
	if err != nil {
		if watchCtx.Err() == nil {
			m.emit("party.error", PartyErrorDTO{
				GroupID:     groupID,
				Error:       fmt.Sprintf("watch listening party stream: %v", err),
				Recoverable: true,
				TimestampMS: m.nowMS(),
			})
		}
		return
	}

	for {
		ev, err := stream.Recv()
		if err != nil {
			if watchCtx.Err() != nil {
				return
			}
			errMsg := err.Error()
			if errors.Is(err, io.EOF) {
				errMsg = "listening party stream closed by peerpolisd"
			}
			m.emit("party.error", PartyErrorDTO{
				GroupID:     groupID,
				Error:       errMsg,
				Recoverable: true,
				TimestampMS: m.nowMS(),
			})
			return
		}
		if ev == nil {
			continue
		}
		if m.handleWatchEvent(groupID, myWatchGen, ev) {
			return
		}
	}
}

// handleWatchEvent processes a single WatchGroupSessionEvent and returns true if the watcher should stop.
func (m *PartySessionManager) handleWatchEvent(groupID string, myWatchGen uint64, ev *pbv1.WatchGroupSessionEvent) bool {
	kind := ev.GetKind()

	if kind == pbv1.SessionEventKind_SESSION_EVENT_KIND_REACTION {
		cmd := ev.GetCommand()
		if cmd == nil {
			return false
		}
		emoji, text, err := SanitizePartyReaction(cmd.GetReactionEmoji(), cmd.GetReactionText())
		if err != nil {
			return false
		}

		m.mu.Lock()
		if m.closed || m.watchGen != myWatchGen || m.activeGroupID != groupID {
			m.mu.Unlock()
			return true
		}
		if st := ev.GetState(); st != nil {
			m.lastState = cloneSessionState(st)
		}
		ts := ev.GetTimestampMs()
		if ts <= 0 {
			ts = m.nowMSLocked()
		}
		senderName := resolveParticipantName(m.lastState, ev.GetActorPeerId(), ev.GetActorUserId())
		reaction := PartyReactionDTO{
			GroupID:      groupID,
			SessionID:    m.activeSessionID,
			SenderPeerID: ev.GetActorPeerId(),
			SenderUserID: ev.GetActorUserId(),
			SenderName:   senderName,
			Emoji:        emoji,
			Text:         text,
			EmojiOrText:  formatEmojiOrText(emoji, text),
			TimestampMS:  ts,
		}
		m.appendReactionLocked(reaction)
		m.mu.Unlock()

		m.emit("party.reaction", reaction)
		return false
	}

	if kind == pbv1.SessionEventKind_SESSION_EVENT_KIND_SESSION_ENDED {
		var (
			ended         PartyEndedDTO
			resolveCancel context.CancelFunc
		)
		m.mu.Lock()
		if m.closed || m.watchGen != myWatchGen || m.activeGroupID != groupID {
			m.mu.Unlock()
			return true
		}
		ts := ev.GetTimestampMs()
		if ts <= 0 {
			ts = m.nowMSLocked()
		}
		ended = PartyEndedDTO{
			GroupID:     groupID,
			SessionID:   m.activeSessionID,
			Reason:      "session_ended",
			TimestampMS: ts,
		}
		resolveCancel = m.resolveCancel
		m.resolveCancel = nil
		m.resolveGen++
		m.watchCancel = nil
		m.activeGroupID = ""
		m.activeGroupName = ""
		m.activeSessionID = ""
		m.lastState = nil
		m.lastHostPeerID = ""
		m.activeTrackKey = ""
		m.resolvedStream = nil
		m.streamResolving = false
		m.streamErr = ""
		m.reactions = m.reactions[:0]
		m.mu.Unlock()

		if resolveCancel != nil {
			resolveCancel()
		}
		m.emit("party.ended", ended)
		return true
	}

	// State update, host change, participant joined/left.
	st := ev.GetState()
	if st == nil {
		return false
	}

	var (
		dto          PartyStateDTO
		hostChanged  *PartyHostChangedDTO
		needResolve  bool
		resolveCtx   context.Context
		resolveGen   uint64
		trackToRes   *pbv1.SessionTrackRef
		resolveGrpID string
	)

	m.mu.Lock()
	if m.closed || m.watchGen != myWatchGen || m.activeGroupID != groupID {
		m.mu.Unlock()
		return true
	}
	prevHost := m.lastHostPeerID
	m.lastState = cloneSessionState(st)
	if st.GetSessionId() != "" {
		m.activeSessionID = st.GetSessionId()
	}
	nextHost := st.GetHostPeerId()
	ts := ev.GetTimestampMs()
	if ts <= 0 {
		ts = m.nowMSLocked()
	}
	if nextHost != "" && ((prevHost != "" && prevHost != nextHost) || (kind == pbv1.SessionEventKind_SESSION_EVENT_KIND_HOST_CHANGED && prevHost != nextHost)) {
		hc := m.buildHostChangedDTOLocked(prevHost, nextHost, ts)
		hostChanged = &hc
	}
	if nextHost != "" {
		m.lastHostPeerID = nextHost
	}
	needResolve, resolveCtx, resolveGen, trackToRes, resolveGrpID = m.prepareTrackResolveLocked(st)
	dto = m.buildStateDTOLocked(m.nowMSLocked())
	m.mu.Unlock()

	if needResolve {
		go m.resolveActiveTrackAsync(resolveCtx, resolveGrpID, resolveGen, trackToRes)
	}
	if hostChanged != nil {
		m.emit("party.hostChanged", *hostChanged)
	}
	m.emit("party.state", dto)
	return false
}

func (m *PartySessionManager) prepareTrackResolveLocked(state *pbv1.SessionState) (
	needResolve bool,
	resolveCtx context.Context,
	myGen uint64,
	track *pbv1.SessionTrackRef,
	groupID string,
) {
	if state == nil || state.GetActiveTrack() == nil {
		if m.resolveCancel != nil {
			m.resolveCancel()
			m.resolveCancel = nil
		}
		m.resolveGen++
		m.activeTrackKey = ""
		m.resolvedStream = nil
		m.streamResolving = false
		m.streamErr = ""
		return false, nil, 0, nil, ""
	}

	nextKey := partyTrackIdentityKey(m.activeGroupID, state.GetActiveTrack())
	if nextKey == m.activeTrackKey && (m.resolvedStream != nil || m.streamResolving) {
		return false, nil, 0, nil, ""
	}

	if m.resolveCancel != nil {
		m.resolveCancel()
		m.resolveCancel = nil
	}
	m.resolveGen++
	m.activeTrackKey = nextKey
	m.resolvedStream = nil
	m.streamErr = ""

	if m.streamResolver == nil {
		m.streamResolving = false
		return false, nil, 0, nil, ""
	}

	m.streamResolving = true
	myGen = m.resolveGen
	resolveCtx, m.resolveCancel = context.WithTimeout(context.Background(), defaultPartyResolveTimeout)
	m.resolveWG.Add(1)
	track = proto.Clone(state.GetActiveTrack()).(*pbv1.SessionTrackRef)
	groupID = m.activeGroupID
	return true, resolveCtx, myGen, track, groupID
}

func (m *PartySessionManager) resolveActiveTrackAsync(
	resolveCtx context.Context,
	groupID string,
	myGen uint64,
	track *pbv1.SessionTrackRef,
) {
	defer m.resolveWG.Done()

	res, err := m.streamResolver.ResolvePartyTrack(resolveCtx, groupID, track)

	var (
		dto       PartyStateDTO
		shouldEmt bool
		errEvent  *PartyErrorDTO
	)

	m.mu.Lock()
	if m.closed || m.resolveGen != myGen || m.activeGroupID != groupID {
		m.mu.Unlock()
		return
	}
	m.streamResolving = false
	if err != nil {
		m.resolvedStream = nil
		m.streamErr = err.Error()
		errEvent = &PartyErrorDTO{
			GroupID:     groupID,
			Error:       fmt.Sprintf("resolve party track %q: %v", track.GetTitle(), err),
			Recoverable: true,
			TimestampMS: m.nowMSLocked(),
		}
	} else if res == nil || strings.TrimSpace(res.StreamURL) == "" {
		m.resolvedStream = nil
		m.streamErr = "no playable stream source found for this party track"
	} else {
		m.resolvedStream = cloneResolvedStream(res)
		m.streamErr = ""
	}
	dto = m.buildStateDTOLocked(m.nowMSLocked())
	shouldEmt = true
	m.mu.Unlock()

	if shouldEmt {
		m.emit("party.state", dto)
	}
	if errEvent != nil {
		m.emit("party.error", *errEvent)
	}
}

func (m *PartySessionManager) appendReactionLocked(r PartyReactionDTO) {
	if len(m.reactions) >= MaxPartyReactionHistory {
		copy(m.reactions, m.reactions[1:])
		m.reactions[len(m.reactions)-1] = r
		return
	}
	m.reactions = append(m.reactions, r)
}

func (m *PartySessionManager) buildHostChangedDTOLocked(prevHost, nextHost string, ts int64) PartyHostChangedDTO {
	localPeerID := ""
	if m.client != nil {
		localPeerID = strings.TrimSpace(m.client.Status().NodePeerID)
	}
	var ver uint64
	if m.lastState != nil {
		ver = m.lastState.GetVersion()
	}
	return PartyHostChangedDTO{
		GroupID:            m.activeGroupID,
		SessionID:          m.activeSessionID,
		PreviousHostPeerID: prevHost,
		HostPeerID:         nextHost,
		HostDisplayName:    resolveParticipantName(m.lastState, nextHost, ""),
		IsLocalHost:        localPeerID != "" && nextHost == localPeerID,
		Version:            ver,
		TimestampMS:        ts,
	}
}

func (m *PartySessionManager) buildStateDTOLocked(nowMS int64) PartyStateDTO {
	if m.activeGroupID == "" || m.lastState == nil {
		return inactivePartyStateDTO()
	}

	st := m.lastState
	localPeerID := ""
	if m.client != nil {
		localPeerID = strings.TrimSpace(m.client.Status().NodePeerID)
	}
	hostPeerID := st.GetHostPeerId()
	isLocalHost := localPeerID != "" && hostPeerID != "" && hostPeerID == localPeerID

	participants := make([]PartyParticipantDTO, 0, len(st.GetParticipants()))
	userNames := make(map[string]string, len(st.GetParticipants()))
	hostDisplayName := ""
	for _, p := range st.GetParticipants() {
		if p == nil {
			continue
		}
		disp := strings.TrimSpace(p.GetDisplayName())
		if disp == "" {
			disp = shortID(p.GetUserId(), p.GetPeerId())
		}
		if p.GetUserId() != "" {
			userNames[p.GetUserId()] = disp
		}
		isHost := hostPeerID != "" && p.GetPeerId() == hostPeerID
		if isHost {
			hostDisplayName = disp
		}
		participants = append(participants, PartyParticipantDTO{
			UserID:      p.GetUserId(),
			PeerID:      p.GetPeerId(),
			DeviceID:    p.GetDeviceId(),
			DisplayName: disp,
			LastSeenMS:  p.GetLastSeenMs(),
			IsHost:      isHost,
			IsLocal:     localPeerID != "" && p.GetPeerId() == localPeerID,
		})
	}
	if hostDisplayName == "" && hostPeerID != "" {
		hostDisplayName = shortID("", hostPeerID)
	}

	var activeTrackDTO *PartyTrackDTO
	if tr := st.GetActiveTrack(); tr != nil {
		dto := trackRefToDTO(tr, userNames)
		dto.StreamResolving = m.streamResolving
		dto.StreamError = m.streamErr
		if m.resolvedStream != nil {
			dto.StreamURL = m.resolvedStream.StreamURL
			dto.ResolvedCandidate = cloneCandidateMap(m.resolvedStream.Candidate)
			dto.Codec = m.resolvedStream.Codec
			dto.Visibility = m.resolvedStream.Visibility
			dto.Tier = m.resolvedStream.Tier
			dto.SourceLabel = m.resolvedStream.SourceLabel
			dto.GroupName = m.resolvedStream.GroupName
			dto.Seeders = m.resolvedStream.Seeders
			dto.CoverPath = m.resolvedStream.CoverPath
		}
		activeTrackDTO = &dto
	}

	queueDTOs := make([]PartyTrackDTO, 0, len(st.GetQueue()))
	for _, qt := range st.GetQueue() {
		if qt == nil {
			continue
		}
		queueDTOs = append(queueDTOs, trackRefToDTO(qt, userNames))
	}

	reactionsCopy := make([]PartyReactionDTO, len(m.reactions))
	copy(reactionsCopy, m.reactions)

	return PartyStateDTO{
		Active:           true,
		SessionID:        st.GetSessionId(),
		GroupID:          m.activeGroupID,
		GroupName:        m.activeGroupName,
		HostPeerID:       hostPeerID,
		HostDisplayName:  hostDisplayName,
		IsLocalHost:      isLocalHost,
		LocalPeerID:      localPeerID,
		Version:          st.GetVersion(),
		UpdatedAtMS:      st.GetUpdatedAtMs(),
		IsPlaying:        st.GetIsPlaying(),
		TargetPosMS:      ComputeTargetPositionMS(st, nowMS),
		ReferenceWallMS:  st.GetReferenceWallMs(),
		ReferencePosMS:   st.GetReferencePosMs(),
		ComputedAtMS:     nowMS,
		ActiveTrack:      activeTrackDTO,
		Queue:            queueDTOs,
		Participants:     participants,
		ParticipantCount: len(participants),
		RecentReactions:  reactionsCopy,
	}
}

func (m *PartySessionManager) lookupGroupInfo(ctx context.Context, groupID string) (name string, tier pbv1.GroupTier, err error) {
	if resp, gErr := m.client.GetGroup(ctx, groupID); gErr == nil && resp != nil && resp.GetGroup() != nil {
		return strings.TrimSpace(resp.GetGroup().GetName()), resp.GetGroup().GetTier(), nil
	}
	groups, lErr := m.client.ListGroups(ctx)
	if lErr != nil {
		return "", pbv1.GroupTier_GROUP_TIER_UNSPECIFIED, lErr
	}
	for _, g := range groups {
		if g != nil && g.GetGroupId() == groupID {
			return strings.TrimSpace(g.GetName()), g.GetTier(), nil
		}
	}
	return "", pbv1.GroupTier_GROUP_TIER_UNSPECIFIED, errors.New("group not found")
}

func (m *PartySessionManager) nowMS() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nowMSLocked()
}

func (m *PartySessionManager) nowMSLocked() int64 {
	if m.clock != nil {
		return m.clock().UTC().UnixMilli()
	}
	return time.Now().UTC().UnixMilli()
}

func (m *PartySessionManager) emit(eventType string, payload any) {
	if m.onEvent != nil {
		m.onEvent(eventType, payload)
	}
}

func inactivePartyStateDTO() PartyStateDTO {
	return PartyStateDTO{
		Active:          false,
		Queue:           []PartyTrackDTO{},
		Participants:    []PartyParticipantDTO{},
		RecentReactions: []PartyReactionDTO{},
	}
}

func trackRefToDTO(tr *pbv1.SessionTrackRef, userNames map[string]string) PartyTrackDTO {
	addedByID := tr.GetAddedByUserId()
	addedByName := userNames[addedByID]
	if addedByName == "" && addedByID != "" {
		addedByName = shortID(addedByID, "")
	}
	piecesHex := ""
	if len(tr.GetPiecesRoot()) > 0 {
		piecesHex = hex.EncodeToString(tr.GetPiecesRoot())
	}
	return PartyTrackDTO{
		GroupID:       tr.GetGroupId(),
		ManifestID:    tr.GetManifestId(),
		PiecesRootHex: piecesHex,
		Title:         tr.GetTitle(),
		Artist:        tr.GetArtist(),
		ArtistName:    tr.GetArtist(),
		Album:         tr.GetAlbum(),
		AlbumTitle:    tr.GetAlbum(),
		DurationMS:    tr.GetDurationMs(),
		RecordingMBID: tr.GetRecordingMbid(),
		AddedByUserID: addedByID,
		AddedByName:   addedByName,
	}
}

func partyTrackIdentityKey(sessionGroupID string, tr *pbv1.SessionTrackRef) string {
	if tr == nil {
		return ""
	}
	gid := strings.TrimSpace(tr.GetGroupId())
	if gid == "" {
		gid = strings.TrimSpace(sessionGroupID)
	}
	piecesHex := hex.EncodeToString(tr.GetPiecesRoot())
	return strings.Join([]string{
		gid,
		strings.TrimSpace(tr.GetManifestId()),
		piecesHex,
		strings.TrimSpace(tr.GetRecordingMbid()),
		strings.ToLower(strings.TrimSpace(tr.GetArtist())),
		strings.ToLower(strings.TrimSpace(tr.GetTitle())),
	}, "|")
}

func resolveParticipantName(st *pbv1.SessionState, peerID, userID string) string {
	if st != nil {
		for _, p := range st.GetParticipants() {
			if p == nil {
				continue
			}
			if (peerID != "" && p.GetPeerId() == peerID) || (userID != "" && p.GetUserId() == userID) {
				if name := strings.TrimSpace(p.GetDisplayName()); name != "" {
					return name
				}
			}
		}
	}
	return shortID(userID, peerID)
}

func shortID(userID, peerID string) string {
	val := strings.TrimSpace(userID)
	if val == "" {
		val = strings.TrimSpace(peerID)
	}
	if val == "" {
		return "Listener"
	}
	if len(val) <= 12 {
		return val
	}
	return val[:6] + "…" + val[len(val)-4:]
}

func formatEmojiOrText(emoji, text string) string {
	if emoji != "" && text != "" {
		return emoji + " " + text
	}
	if emoji != "" {
		return emoji
	}
	return text
}

func cloneSessionState(st *pbv1.SessionState) *pbv1.SessionState {
	if st == nil {
		return nil
	}
	return proto.Clone(st).(*pbv1.SessionState)
}

func cloneResolvedStream(in *PartyResolvedStream) *PartyResolvedStream {
	if in == nil {
		return nil
	}
	cp := *in
	cp.Candidate = cloneCandidateMap(in.Candidate)
	return &cp
}

func cloneCandidateMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
