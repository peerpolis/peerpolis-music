package resolvers

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// External policy values for album warmup submissions.
const (
	PrefetchExternalAuto  = "auto"
	PrefetchExternalNever = "never"
	PrefetchExternalForce = "force"
)

// PrefetchRequest is the JSON payload of stream.prefetch.
type PrefetchRequest struct {
	RequestToken   uint64             `json:"request_token"`
	Track          metadata.TrackMeta `json:"track"`
	NextTrack      metadata.TrackMeta `json:"next_track"`
	QueueKind      string             `json:"queue_kind"`
	PositionMS     int64              `json:"position_ms"`
	DurationMS     int64              `json:"duration_ms"`
	GaplessHandoff bool               `json:"gapless_handoff"`
	// SourceAffinity pins prefetch to the source that is playing now.
	SourceAffinity *SourceAffinity `json:"source_affinity,omitempty"`
}

// SourceAffinity identifies the currently playing provider/locator so the next
// track can be warmed from the same source without a global search.
type SourceAffinity struct {
	Kind             string `json:"kind"`
	ProviderID       string `json:"provider_id,omitempty"`
	ProviderKind     string `json:"provider_kind,omitempty"`
	ProviderName     string `json:"provider_name,omitempty"`
	InfoHash         string `json:"info_hash,omitempty"`
	MagnetURI        string `json:"magnet_uri,omitempty"`
	ReleaseTitle     string `json:"release_title,omitempty"`
	FileIndex        int    `json:"file_index,omitempty"`
	ArchiveID        string `json:"archive_identifier,omitempty"`
	ArchiveFile      string `json:"archive_file_name,omitempty"`
	YouTubeAlbumID   string `json:"youtube_album_id,omitempty"`
	DebridProviderID string `json:"debrid_provider_id,omitempty"`
	DebridProvider   string `json:"debrid_provider_name,omitempty"`
}

// PrefetchWarm is the JSON projection of one warm entry.
type PrefetchWarm struct {
	TrackKey         string `json:"track_key"`
	CandidateID      string `json:"candidate_id,omitempty"`
	Tier             int    `json:"tier,omitempty"`
	Delivery         string `json:"delivery,omitempty"`
	ProviderID       string `json:"provider_id,omitempty"`
	ProviderName     string `json:"provider_name,omitempty"`
	TransferID       string `json:"transfer_id,omitempty"`
	State            string `json:"state,omitempty"`
	Ready            bool   `json:"ready"`
	BufferReadyBytes uint64 `json:"buffer_ready_bytes"`
	TotalBytes       uint64 `json:"total_bytes"`
	OpenedAtUnixMS   int64  `json:"opened_at_unix_ms"`
	ExpiresAtUnixMS  int64  `json:"expires_at_unix_ms"`
	WarmState        string `json:"warm_state"`
	QueueKind        string `json:"queue_kind,omitempty"`
}

// PrefetchUpdate is the typed prefetch.updated payload.
type PrefetchUpdate struct {
	RequestToken   uint64           `json:"request_token"`
	TrackKey       string           `json:"track_key"`
	WarmState      string           `json:"warm_state"`
	Ready          bool             `json:"ready"`
	TransferID     string           `json:"transfer_id,omitempty"`
	QueueKind      string           `json:"queue_kind,omitempty"`
	ProviderStatus int              `json:"provider_status,omitempty"`
	Candidate      *StreamCandidate `json:"candidate,omitempty"`
}

// ProviderPressure is the internal prefetch.provider_error payload.
type ProviderPressure struct {
	RequestToken uint64 `json:"request_token"`
	ProviderID   string `json:"provider_id,omitempty"`
	HTTPStatus   int    `json:"http_status"`
}

// PrefetchPreferences are the live playback settings that gate prefetch.
type PrefetchPreferences struct {
	Enabled      bool
	Tier4Enabled bool
	AllowMetered bool
}

type prefetchEntry struct {
	mu             sync.Mutex
	token          uint64
	trackKey       string
	albumKey       string
	externalPolicy string
	allowOpen      bool
	seeded         bool
	request        PrefetchRequest
	candidate      *StreamCandidate
	infoHash       string
	fileIndex      int32
	delivery       string
	transferID     string
	state          string
	ready          bool
	bufferReady    uint64
	totalBytes     uint64
	openedAt       time.Time
	expiresAt      time.Time
	cancel         context.CancelFunc
	failed         bool
	done           bool
	providerStatus int
}

// PrefetchManager owns the asynchronous warm-stream registry.
type PrefetchManager struct {
	resolver *StreamResolver
	emit     func(eventType string, payload any)

	mu      sync.Mutex
	entries map[uint64]*prefetchEntry
	prefs   PrefetchPreferences
}

// NewPrefetchManager creates the manager bound to resolver.
func NewPrefetchManager(resolver *StreamResolver, emit func(string, any)) *PrefetchManager {
	return &PrefetchManager{
		resolver: resolver,
		emit:     emit,
		entries:  make(map[uint64]*prefetchEntry),
		prefs:    PrefetchPreferences{Enabled: true, Tier4Enabled: true},
	}
}

// WithEmitter replaces the push-event emitter.
func (m *PrefetchManager) WithEmitter(fn func(string, any)) *PrefetchManager {
	if m != nil {
		m.emit = fn
	}
	return m
}

// SetPreferences updates the live gates.
func (m *PrefetchManager) SetPreferences(p PrefetchPreferences) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.prefs = p
	m.mu.Unlock()
}

// Enabled reports playback.prefetch_enabled.
func (m *PrefetchManager) Enabled() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs.Enabled
}

func (m *PrefetchManager) preferences() PrefetchPreferences {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs
}

type prefetchSubmitOptions struct {
	albumKey       string
	externalPolicy string
	allowOpen      bool
}

// Submit registers a playback prefetch request and returns immediately.
func (m *PrefetchManager) Submit(req PrefetchRequest) (PrefetchWarm, bool, string) {
	if m == nil || m.resolver == nil {
		return PrefetchWarm{}, false, "disabled"
	}
	prefs := m.preferences()
	if !prefs.Enabled {
		return PrefetchWarm{}, false, "disabled"
	}
	kind := strings.ToLower(strings.TrimSpace(req.QueueKind))
	switch kind {
	case "context", "radio", "manual":
	case "party":
		return PrefetchWarm{}, false, "queue_excluded"
	default:
		return PrefetchWarm{}, false, "queue_excluded"
	}
	if req.RequestToken == 0 {
		return PrefetchWarm{}, false, "invalid_argument"
	}
	trackKey := prefetchTrackKey(req.NextTrack)
	if trackKey == "" {
		return PrefetchWarm{}, false, "no_candidate"
	}
	if prefetchTrackKey(req.Track) == trackKey {
		return PrefetchWarm{}, false, "same_track"
	}
	offline, metered := m.resolver.NetworkSnapshot()
	if offline {
		return PrefetchWarm{}, false, "policy_offline"
	}
	resolveOnly := metered && !prefs.AllowMetered
	policy := PrefetchExternalNever
	if prefs.Tier4Enabled && !resolveOnly {
		policy = PrefetchExternalForce
	}
	if req.SourceAffinity != nil && strings.EqualFold(req.SourceAffinity.Kind, "youtube_music") && !resolveOnly {
		// The user asked for the same source; do not downgrade to local-only
		// prefetch because the optional Tier 4 toggle is off.
		policy = PrefetchExternalForce
	}
	return m.submit(req, prefetchSubmitOptions{externalPolicy: policy, allowOpen: !resolveOnly})
}

// SubmitAlbumTrack registers a resolve-only album warm entry. It never opens a stream.
func (m *PrefetchManager) SubmitAlbumTrack(albumKey string, track metadata.TrackMeta, token uint64, externalPolicy string) (PrefetchWarm, bool, string) {
	if m == nil || m.resolver == nil {
		return PrefetchWarm{}, false, "disabled"
	}
	albumKey = strings.TrimSpace(albumKey)
	if albumKey == "" || token == 0 {
		return PrefetchWarm{}, false, "invalid_argument"
	}
	switch strings.ToLower(strings.TrimSpace(externalPolicy)) {
	case PrefetchExternalAuto, PrefetchExternalNever:
	case "":
		externalPolicy = PrefetchExternalNever
	default:
		return PrefetchWarm{}, false, "invalid_argument"
	}
	req := PrefetchRequest{RequestToken: token, NextTrack: track, QueueKind: "album"}
	return m.submit(req, prefetchSubmitOptions{
		albumKey:       albumKey,
		externalPolicy: strings.ToLower(strings.TrimSpace(externalPolicy)),
		allowOpen:      false,
	})
}

func (m *PrefetchManager) submit(req PrefetchRequest, opt prefetchSubmitOptions) (PrefetchWarm, bool, string) {
	prefs := m.preferences()
	if !prefs.Enabled {
		return PrefetchWarm{}, false, "disabled"
	}
	trackKey := prefetchTrackKey(req.NextTrack)
	if trackKey == "" {
		return PrefetchWarm{}, false, "no_candidate"
	}
	offline, _ := m.resolver.NetworkSnapshot()
	if offline {
		return PrefetchWarm{}, false, "policy_offline"
	}

	var seed *StreamCandidate
	seedScore := -1
	m.mu.Lock()
	for _, e := range m.entries {
		e.mu.Lock()
		sameTrack := e.trackKey == trackKey
		dup := sameTrack && !e.failed && !e.done
		// Playback prefetch ignores album resolve-only entries so it can open;
		// album warmup may adopt any live entry for the track.
		if dup && opt.albumKey == "" && e.albumKey != "" {
			dup = false
		}
		if dup {
			e.mu.Unlock()
			m.mu.Unlock()
			return warmOf(e), false, "duplicate"
		}
		if sameTrack && opt.albumKey == "" && e.albumKey != "" && !e.failed && !e.done && e.candidate != nil {
			score := entryScoreLocked(e)
			if seed == nil || score > seedScore {
				cp := *e.candidate
				seed = &cp
				seedScore = score
			}
		}
		e.mu.Unlock()
	}
	m.mu.Unlock()
	if seed != nil {
		cp := *seed
		seed = &cp
	}
	m.mu.Lock()
	ctx, cancel := context.WithCancel(context.Background())
	entry := &prefetchEntry{
		token:          req.RequestToken,
		trackKey:       trackKey,
		albumKey:       opt.albumKey,
		externalPolicy: opt.externalPolicy,
		allowOpen:      opt.allowOpen,
		seeded:         seed != nil,
		request:        req,
		state:          "opening",
		openedAt:       time.Now().UTC(),
		cancel:         cancel,
	}
	if seed != nil {
		entry.candidate = seed
		entry.infoHash = strings.ToLower(strings.TrimSpace(seed.InfoHashV2Hex))
		if entry.infoHash == "" {
			entry.infoHash = strings.ToLower(strings.TrimSpace(seed.InfoHash))
		}
		if seed.FileIndex != nil {
			entry.fileIndex = *seed.FileIndex
		} else {
			entry.fileIndex = -1
		}
		entry.delivery = seed.Delivery
	}
	m.entries[req.RequestToken] = entry
	m.mu.Unlock()

	go m.warm(ctx, entry)
	return warmOf(entry), true, ""
}

func (m *PrefetchManager) warm(ctx context.Context, entry *prefetchEntry) {
	// M14/F7: prefetch is a background flow. It may still learn trackers
	// passively, but it must never read the managed provider or merge managed
	// trackers into inspect/open requests before the user presses play.
	workCtx, cancel := context.WithTimeout(withManagedTrackersDisabled(ctx), 45*time.Second)
	defer cancel()

	if entry == nil {
		return
	}
	entry.mu.Lock()
	seeded := entry.candidate
	allowOpen := entry.allowOpen
	albumKey := entry.albumKey
	policy := entry.externalPolicy
	track := entry.request.NextTrack
	entry.mu.Unlock()
	if entry.isDone() {
		return
	}

	if seeded != nil {
		m.finishCandidate(workCtx, entry, *seeded, nil, allowOpen, albumKey)
		return
	}

	opts := ResolveOptions{MaxCandidates: 10}
	switch policy {
	case PrefetchExternalForce:
		yes := true
		opts.IncludeExternal = &yes
	case PrefetchExternalNever:
		no := false
		opts.IncludeExternal = &no
	default:
		// Auto: leave nil so the resolver applies its own prefer-group/fallback policy.
	}
	affinity := entry.request.SourceAffinity
	if affinity == nil || strings.EqualFold(affinity.Kind, "local") || strings.EqualFold(affinity.Kind, "offline") {
		// A cached/local current track must keep using the provider it was
		// originally downloaded from.
		if stored := m.resolver.StoredTrackAffinity(workCtx, entry.request.Track); stored != nil {
			affinity = stored
		}
	}
	applyPrefetchAffinity(&opts, affinity)
	if affinity != nil {
		if cand, aerr := m.resolver.ResolveAffinityCandidate(workCtx, track, affinity); aerr == nil && cand != nil {
			m.resolver.StoreTrackAffinity(workCtx, track, *cand)
			m.finishCandidate(workCtx, entry, *cand, nil, allowOpen, albumKey)
			return
		}
	}
	res, err := m.resolver.Resolve(workCtx, track, opts)
	if err != nil || res.Best == nil {
		m.fail(entry, "no_candidate")
		return
	}
	m.noteProviderPressure(entry, res.ProviderErrors)
	if entry.isDone() {
		return
	}
	m.finishCandidate(workCtx, entry, *res.Best, res.Candidates, allowOpen, albumKey)
}

func (m *PrefetchManager) finishCandidate(ctx context.Context, entry *prefetchEntry, best StreamCandidate, candidates []StreamCandidate, allowOpen bool, albumKey string) {
	if entry == nil {
		return
	}
	entry.muSetCandidate(&best, "resolved")
	entry.muSetState("warming")

	ttl := 10 * time.Minute
	if best.Delivery == DeliveryArchive && entry.request.SourceAffinity == nil {
		// Archive playback opens a core loopback stream; background prefetch is
		// intentionally opt-in and remains off by default. Same-item affinity is
		// explicit, so it may open.
		entry.muSetState("resolved")
		entry.muSetReady(false, "resolved")
	} else if strings.TrimSpace(best.StreamURL) != "" {
		entry.muSetReady(true, "ready")
	} else if best.Tier >= TierExternal && allowOpen {
		queue := []StreamCandidate{best}
		for i := range candidates {
			if candidates[i].CandidateID == best.CandidateID {
				continue
			}
			if len(queue) >= 3 {
				break
			}
			queue = append(queue, candidates[i])
		}
		opened, oerr := m.resolver.OpenBestCandidate(ctx, queue, entry.request.NextTrack, "", 2)
		if oerr != nil {
			m.fail(entry, "error")
			return
		}
		openedCandidate := opened.Candidate
		if openedCandidate.YouTubeExpiresAtUnixMS > 0 {
			untilExpiry := time.Until(time.UnixMilli(openedCandidate.YouTubeExpiresAtUnixMS)) - 15*time.Second
			if untilExpiry < 30*time.Second {
				untilExpiry = 30 * time.Second
			}
			if untilExpiry < ttl {
				ttl = untilExpiry
			}
		}
		m.resolver.StoreTrackAffinity(ctx, entry.request.NextTrack, openedCandidate)
		entry.muSetCandidate(&openedCandidate, "ready")
		entry.muSetReady(true, "ready")
	} else if best.Tier >= TierExternal && albumKey != "" {
		// Resolve-only album candidate: usable for Play, not buffered.
		entry.muSetState("resolved")
		entry.muSetReady(false, "resolved")
	} else {
		m.fail(entry, "no_candidate")
		return
	}

	entry.setExpiry(ttl)
	m.emitUpdate(entry, true)
	token := entry.token
	time.AfterFunc(ttl, func() { m.Cancel(token) })
}

func (m *PrefetchManager) fail(entry *prefetchEntry, state string) {
	if entry == nil || entry.isDone() {
		return
	}
	entry.mu.Lock()
	entry.failed = true
	entry.state = state
	entry.expiresAt = time.Now()
	entry.mu.Unlock()
	m.emitUpdate(entry, false)
	token := entry.token
	time.AfterFunc(time.Minute, func() { m.Cancel(token) })
}

// Cancel removes a warm entry, cancels its work, and emits one terminal update.
func (m *PrefetchManager) Cancel(token uint64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	entry, ok := m.entries[token]
	if ok {
		delete(m.entries, token)
		entry.mu.Lock()
		entry.done = true
		entry.state = "canceled"
		entry.ready = false
		entry.mu.Unlock()
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	if entry.cancel != nil {
		entry.cancel()
	}
	m.emitUpdate(entry, false)
	return true
}

// InvalidateTrack cancels all live entries for a track after a prefetched open failure.
func (m *PrefetchManager) InvalidateTrack(trackKey string) int {
	if m == nil || trackKey == "" {
		return 0
	}
	m.mu.Lock()
	var tokens []uint64
	for token, e := range m.entries {
		e.mu.Lock()
		if e.trackKey == trackKey {
			tokens = append(tokens, token)
		}
		e.mu.Unlock()
	}
	m.mu.Unlock()
	for _, token := range tokens {
		m.Cancel(token)
	}
	return len(tokens)
}

// CancelAll cancels every entry (Router.Stop).
func (m *PrefetchManager) CancelAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	tokens := make([]uint64, 0, len(m.entries))
	for token := range m.entries {
		tokens = append(tokens, token)
	}
	m.mu.Unlock()
	for _, token := range tokens {
		m.Cancel(token)
	}
}

// Status returns warm entries, optionally for one token.
func (m *PrefetchManager) Status(token uint64) []PrefetchWarm {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PrefetchWarm, 0, len(m.entries))
	for t, e := range m.entries {
		if token != 0 && t != token {
			continue
		}
		out = append(out, warmOf(e))
	}
	return out
}

// Pinned returns the best live warm candidate for trackKey (used by stream.resolve).
func (m *PrefetchManager) Pinned(trackKey string) (*StreamCandidate, bool) {
	if m == nil || trackKey == "" {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.bestEntryLocked(trackKey)
	if e == nil {
		return nil, false
	}
	e.mu.Lock()
	if e.candidate == nil {
		e.mu.Unlock()
		return nil, false
	}
	cp := *e.candidate
	state := e.state
	e.mu.Unlock()
	if state == "" {
		return nil, false
	}
	cp.Prefetched = true
	return &cp, true
}

// OnTransferStatus updates readiness from the daemon transfer watcher.
func (m *PrefetchManager) OnTransferStatus(kind string, st *pbv1.TransferStatus) {
	if m == nil || st == nil {
		return
	}
	if strings.EqualFold(kind, "ENDED") {
		m.mu.Lock()
		for token, e := range m.entries {
			e.mu.Lock()
			matched := e.matchesTransferLocked(st)
			cancelFn := e.cancel
			if matched {
				e.done = true
			}
			e.mu.Unlock()
			if matched {
				delete(m.entries, token)
				if cancelFn != nil {
					cancelFn()
				}
			}
		}
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	var changed []*prefetchEntry
	for _, e := range m.entries {
		e.mu.Lock()
		if e.done || !e.matchesTransferLocked(st) {
			e.mu.Unlock()
			continue
		}
		e.transferID = st.GetTransferId()
		e.totalBytes = st.GetTotalBytes()
		e.bufferReady = st.GetBufferReadyBytes()
		e.state = strings.TrimPrefix(st.GetState().String(), "TRANSFER_STATE_")
		ready := e.bufferReady >= minUint64(2<<20, e.totalBytes) || e.state == "STREAMING" || e.state == "COMPLETED" || e.state == "SEEDING"
		if ready && !e.ready {
			e.ready = true
			e.state = "ready"
		}
		if e.state == "ERROR" {
			e.failed = true
		}
		e.mu.Unlock()
		changed = append(changed, e)
	}
	m.mu.Unlock()
	for _, e := range changed {
		m.emitUpdate(e, false)
	}
}

// WarmForToken returns one warm entry.
func (m *PrefetchManager) WarmForToken(token uint64) (PrefetchWarm, bool) {
	if m == nil {
		return PrefetchWarm{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[token]
	if !ok {
		return PrefetchWarm{}, false
	}
	return warmOf(e), true
}

// WarmForTrack returns the best live warm entry for a track key.
func (m *PrefetchManager) WarmForTrack(trackKey string) (PrefetchWarm, bool) {
	if m == nil || trackKey == "" {
		return PrefetchWarm{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.bestEntryLocked(trackKey)
	if e == nil {
		return PrefetchWarm{}, false
	}
	return warmOf(e), true
}

func (m *PrefetchManager) bestEntryLocked(trackKey string) *prefetchEntry {
	var best *prefetchEntry
	bestScore := -1
	for _, e := range m.entries {
		e.mu.Lock()
		if e.trackKey != trackKey || e.failed || e.done || e.candidate == nil {
			e.mu.Unlock()
			continue
		}
		score := entryScoreLocked(e)
		token := e.token
		e.mu.Unlock()
		if best == nil || score > bestScore || (score == bestScore && token < best.token) {
			best = e
			bestScore = score
		}
	}
	return best
}

// entryScoreLocked ranks a live entry: playable URL > candidate > pending. The
// caller must hold e.mu.
func entryScoreLocked(e *prefetchEntry) int {
	if e == nil {
		return -1
	}
	if e.ready || (e.candidate != nil && strings.TrimSpace(e.candidate.StreamURL) != "") {
		return 3
	}
	switch e.state {
	case "opening", "warming", "resolved", "ready":
		return 2
	default:
		return 1
	}
}

func (e *prefetchEntry) isDone() bool {
	if e == nil {
		return true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.done
}

func (e *prefetchEntry) matchesTransferLocked(st *pbv1.TransferStatus) bool {
	if st == nil {
		return false
	}
	if e.infoHash != "" {
		h := strings.ToLower(strings.TrimSpace(st.GetInfoHash()))
		if h != "" && h != strings.ToLower(e.infoHash) {
			return false
		}
	}
	if int32(st.GetFileIndex()) != e.fileIndex && e.fileIndex >= 0 {
		return false
	}
	return true
}

func (e *prefetchEntry) muSetCandidate(c *StreamCandidate, state string) {
	if e == nil || c == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := *c
	e.candidate = &cp
	e.infoHash = strings.ToLower(strings.TrimSpace(c.InfoHashV2Hex))
	if e.infoHash == "" {
		e.infoHash = strings.ToLower(strings.TrimSpace(c.InfoHash))
	}
	if c.FileIndex != nil {
		e.fileIndex = *c.FileIndex
	} else {
		e.fileIndex = -1
	}
	if e.delivery == "" {
		e.delivery = c.Delivery
	}
	if state != "" {
		e.state = state
	}
}

func (e *prefetchEntry) muSetState(state string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if state != "" {
		e.state = state
	}
}

func (e *prefetchEntry) muSetReady(ready bool, state string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ready = ready
	if state != "" {
		e.state = state
	}
}

func (e *prefetchEntry) setExpiry(d time.Duration) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if d <= 0 {
		e.expiresAt = time.Now()
		return
	}
	e.expiresAt = time.Now().Add(d)
}

func (m *PrefetchManager) noteProviderPressure(entry *prefetchEntry, errs []ProviderError) {
	if m == nil || m.emit == nil || entry == nil {
		return
	}
	maxStatus := 0
	providerID := ""
	for _, pe := range errs {
		if pe.HTTPStatus == 429 || pe.HTTPStatus == 503 {
			if pe.HTTPStatus > maxStatus {
				maxStatus = pe.HTTPStatus
			}
			if providerID == "" {
				providerID = pe.ProviderID
			}
		}
	}
	if maxStatus == 0 {
		return
	}
	entry.mu.Lock()
	entry.providerStatus = maxStatus
	token := entry.token
	entry.mu.Unlock()
	m.emit("prefetch.provider_error", ProviderPressure{
		RequestToken: token,
		ProviderID:   providerID,
		HTTPStatus:   maxStatus,
	})
}

func (m *PrefetchManager) emitUpdate(entry *prefetchEntry, includeCandidate bool) {
	if m == nil || m.emit == nil || entry == nil {
		return
	}
	warm, token := warmOfWithToken(entry)
	payload := PrefetchUpdate{
		RequestToken: token,
		TrackKey:     warm.TrackKey,
		WarmState:    warm.WarmState,
		Ready:        warm.Ready,
		TransferID:   warm.TransferID,
		QueueKind:    warm.QueueKind,
	}
	entry.mu.Lock()
	payload.ProviderStatus = entry.providerStatus
	gapless := entry.request.GaplessHandoff
	cand := entry.candidate
	ready := entry.ready
	entry.mu.Unlock()
	if includeCandidate && gapless && cand != nil && ready {
		cp := *cand
		payload.Candidate = &cp
	}
	m.emit("prefetch.updated", payload)
}

func warmOf(e *prefetchEntry) PrefetchWarm {
	w, _ := warmOfWithToken(e)
	return w
}

func warmOfWithToken(e *prefetchEntry) (PrefetchWarm, uint64) {
	if e == nil {
		return PrefetchWarm{}, 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	w := PrefetchWarm{
		TrackKey:         e.trackKey,
		TransferID:       e.transferID,
		State:            e.state,
		Ready:            e.ready,
		BufferReadyBytes: e.bufferReady,
		TotalBytes:       e.totalBytes,
		OpenedAtUnixMS:   e.openedAt.UnixMilli(),
		WarmState:        e.state,
		QueueKind:        e.request.QueueKind,
	}
	if e.ready {
		w.WarmState = "ready"
	}
	if e.candidate != nil {
		w.CandidateID = e.candidate.CandidateID
		w.Tier = e.candidate.Tier
		w.Delivery = e.candidate.Delivery
		w.ProviderID = e.candidate.DebridProviderID
		w.ProviderName = e.candidate.DebridProviderName
	}
	if !e.expiresAt.IsZero() {
		w.ExpiresAtUnixMS = e.expiresAt.UnixMilli()
	}
	return w, e.token
}

func prefetchTrackKey(track metadata.TrackMeta) string {
	return library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
}

func minUint64(a, b uint64) uint64 {
	if b == 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

// applyPrefetchAffinity narrows resolver options to the source that is already
// playing. Local/offline never touch the network; YouTube affinity only queries
// the YouTube provider. Unknown kinds keep the normal prefetch behavior until
// their locator strategy lands.
func applyPrefetchAffinity(opts *ResolveOptions, affinity *SourceAffinity) {
	if opts == nil || affinity == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(affinity.Kind)) {
	case "local", "offline":
		no := false
		opts.IncludeExternal = &no
	case "youtube_music":
		opts.ForceYouTube = true
		yes := true
		opts.IncludeExternal = &yes
		opts.OnlyProviderKinds = []string{ProviderKindYouTubeMusic}
	}
}
