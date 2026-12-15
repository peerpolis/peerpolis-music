package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

const (
	albumWarmupTTL          = 10 * time.Minute
	albumWarmupMinInterval  = 10 * time.Minute
	albumWarmupMaxTargets   = 3
	albumWarmupMaxTracks    = 100
	albumWarmupMaxString    = 1024
	albumWarmupTrackPerMin  = 6
	albumWarmupTier4PerMin  = 2
	albumWarmupMaxSessions  = 2
	albumWarmupRequestsMin  = 12
	albumWarmupRequestGap   = time.Second
	albumWarmupTombstoneTTL = 2 * time.Minute
	albumWarmupTokenBase    = uint64(1) << 62
)

// AlbumWarmupRequest is the album.warmup command payload.
type AlbumWarmupRequest struct {
	AlbumMBID       string               `json:"album_mbid"`
	AlbumTitle      string               `json:"album_title"`
	ArtistName      string               `json:"artist_name"`
	ClientToken     string               `json:"client_token"`
	AlbumTrackCount int                  `json:"album_track_count"`
	Tracks          []metadata.TrackMeta `json:"tracks"`
}

// AlbumWarmupCancelRequest is the album.warmup.cancel payload.
type AlbumWarmupCancelRequest struct {
	AlbumMBID   string `json:"album_mbid"`
	ClientToken string `json:"client_token"`
}

// AlbumWarmupSnapshot is the command response and album.warmup event payload.
type AlbumWarmupSnapshot struct {
	AlbumMBID       string         `json:"album_mbid"`
	ClientToken     string         `json:"client_token"`
	SessionID       string         `json:"session_id"`
	Accepted        bool           `json:"accepted"`
	Duplicate       bool           `json:"duplicate"`
	State           string         `json:"state"`
	Reason          string         `json:"reason,omitempty"`
	AlbumTrackCount int            `json:"album_track_count"`
	TargetTracks    int            `json:"target_tracks"`
	ReadyTracks     int            `json:"ready_tracks"`
	ResolvedTracks  int            `json:"resolved_tracks"`
	TierMix         map[string]int `json:"tier_mix"`
	ExpiresAtUnixMS int64          `json:"expires_at_unix_ms,omitempty"`
}

// AlbumWarmupCancelResponse is the cancel response.
type AlbumWarmupCancelResponse struct {
	AlbumMBID   string `json:"album_mbid"`
	ClientToken string `json:"client_token"`
	Canceled    bool   `json:"canceled"`
}

type warmupCounters struct {
	Started             uint64 `json:"started"`
	Ready               uint64 `json:"ready"`
	Partial             uint64 `json:"partial"`
	Failed              uint64 `json:"failed"`
	Canceled            uint64 `json:"canceled"`
	RejectedBudget      uint64 `json:"rejected_budget"`
	RejectedPolicy      uint64 `json:"rejected_policy"`
	RejectedMinInterval uint64 `json:"rejected_min_interval"`
	RejectedLocalOnly   uint64 `json:"rejected_local_only"`
	RejectedBusy        uint64 `json:"rejected_busy"`
	ProviderBackoff     uint64 `json:"provider_backoff"`
	TrackResolves       uint64 `json:"track_resolves"`
	Tier4TrackResolves  uint64 `json:"tier4_track_resolves"`
}

type albumWarmTrackState struct {
	trackKey string
	state    string // queued, warming, resolved, ready, failed, skipped
	ready    bool
	resolved bool
	tier     int
}

type albumWarmupSession struct {
	albumKey     string
	albumMBID    string
	clientToken  string
	sessionID    string
	state        string
	reason       string
	albumTracks  int
	targetTracks int
	tracks       map[string]*albumWarmTrackState
	pending      []metadata.TrackMeta
	inflight     int
	ownedTokens  map[uint64]bool
	expiresAt    time.Time
	timer        *time.Timer
	canceled     bool
}

type albumWarmSink interface {
	SubmitAlbumTrack(albumKey string, track metadata.TrackMeta, token uint64, externalPolicy string) (resolvers.PrefetchWarm, bool, string)
	Cancel(token uint64) bool
	WarmForTrack(trackKey string) (resolvers.PrefetchWarm, bool)
}

type albumWarmupDeps struct {
	prefetch        albumWarmSink
	store           *library.AlbumWarmupStore
	settings        *config.SettingsStore
	resolver        *resolvers.StreamResolver
	albumCache      *library.AlbumCacheManager
	pins            *library.OfflinePinStore
	activeAlbum     func(albumKey, albumMBID string) bool
	daemonConnected func() bool
	emit            func(string, any)
	now             func() time.Time
}

type albumWarmupManager struct {
	prefetch        albumWarmSink
	store           *library.AlbumWarmupStore
	settings        *config.SettingsStore
	resolver        *resolvers.StreamResolver
	albumCache      *library.AlbumCacheManager
	pins            *library.OfflinePinStore
	activeAlbum     func(albumKey, albumMBID string) bool
	daemonConnected func() bool
	emit            func(string, any)
	now             func() time.Time

	mu            sync.Mutex
	sessions      map[string]*albumWarmupSession
	byAlbum       map[string]*albumWarmupSession
	tokens        map[uint64]*albumWarmupSession
	tracks        map[string]*albumWarmupSession
	tombs         map[string]time.Time
	requestTimes  []time.Time
	trackStarts   []time.Time
	tier4Starts   []time.Time
	backoffUntil  time.Time
	backoffReset  time.Time
	pressureCount int
	sessionSeq    uint64
	tokenSeq      uint64
	counters      warmupCounters
	stopped       bool
}

func newAlbumWarmupManager(deps albumWarmupDeps) *albumWarmupManager {
	now := deps.now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &albumWarmupManager{
		prefetch:        deps.prefetch,
		store:           deps.store,
		settings:        deps.settings,
		resolver:        deps.resolver,
		albumCache:      deps.albumCache,
		pins:            deps.pins,
		activeAlbum:     deps.activeAlbum,
		daemonConnected: deps.daemonConnected,
		emit:            deps.emit,
		now:             now,
		sessions:        make(map[string]*albumWarmupSession),
		byAlbum:         make(map[string]*albumWarmupSession),
		tokens:          make(map[uint64]*albumWarmupSession),
		tracks:          make(map[string]*albumWarmupSession),
		tombs:           make(map[string]time.Time),
	}
}

// Start prunes old aggregate rows. It starts no goroutine.
func (m *albumWarmupManager) Start(ctx context.Context) {
	if m == nil || m.store == nil {
		return
	}
	cutoff := m.now().Add(-24 * time.Hour).Unix()
	if _, err := m.store.DeleteBefore(ctx, cutoff); err != nil {
		// Best-effort cleanup; the manager remains usable.
	}
}

// Stop cancels every session and timer. Album warmup never closes streams.
func (m *albumWarmupManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.cancelSession(id, "shutdown")
	}
}

// OnSettingsChanged cancels active sessions when display warmup or prefetch is disabled.
func (m *albumWarmupManager) OnSettingsChanged(settings config.Settings) {
	if m == nil {
		return
	}
	if settings.Playback.WarmOnAlbumView && settings.Playback.PrefetchEnabled {
		return
	}
	m.mu.Lock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.cancelSession(id, "disabled")
	}
}

// Counters returns the aggregate warmup counters for transfers.summary.
func (m *albumWarmupManager) Counters() warmupCounters {
	if m == nil {
		return warmupCounters{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counters
}

func (m *albumWarmupManager) handleWarmup(reqJSON []byte) []byte {
	if m == nil {
		return EncodeOK(AlbumWarmupSnapshot{Accepted: false, State: "idle", Reason: "disabled", TierMix: emptyTierMix()})
	}
	var req AlbumWarmupRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	snap := m.start(req)
	return EncodeOK(snap)
}

func (m *albumWarmupManager) handleCancel(reqJSON []byte) []byte {
	if m == nil {
		return EncodeOK(AlbumWarmupCancelResponse{Canceled: false})
	}
	var req AlbumWarmupCancelRequest
	if err := json.Unmarshal(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	token := sanitizeWarmupToken(req.ClientToken)
	mbid := sanitizeWarmupText(req.AlbumMBID, 128)
	if token == "" {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("client_token is required"))
	}
	m.mu.Lock()
	var session *albumWarmupSession
	for _, s := range m.sessions {
		if s.clientToken == token && (mbid == "" || s.albumMBID == mbid) {
			session = s
			break
		}
	}
	if session == nil {
		m.tombs[token] = m.now().Add(albumWarmupTombstoneTTL)
		if len(m.tombs) > 128 {
			for k, exp := range m.tombs {
				if m.now().After(exp) {
					delete(m.tombs, k)
				}
			}
		}
	}
	id := ""
	if session != nil {
		id = session.sessionID
	}
	m.mu.Unlock()
	if session != nil {
		m.cancelSession(id, "canceled")
	}
	return EncodeOK(AlbumWarmupCancelResponse{AlbumMBID: mbid, ClientToken: token, Canceled: true})
}

func (m *albumWarmupManager) start(req AlbumWarmupRequest) AlbumWarmupSnapshot {
	now := m.now()
	token := sanitizeWarmupToken(req.ClientToken)
	if token == "" || len(req.Tracks) > albumWarmupMaxTracks {
		return rejectSnapshot(req, "invalid_argument")
	}
	req.AlbumMBID = sanitizeWarmupText(req.AlbumMBID, 128)
	req.AlbumTitle = sanitizeWarmupText(req.AlbumTitle, albumWarmupMaxString)
	req.ArtistName = sanitizeWarmupText(req.ArtistName, albumWarmupMaxString)

	m.mu.Lock()
	if m.stopped || m.prefetch == nil || m.resolver == nil {
		m.mu.Unlock()
		return rejectSnapshot(req, "disabled")
	}
	if exp, ok := m.tombs[token]; ok && now.Before(exp) {
		delete(m.tombs, token)
		m.mu.Unlock()
		return rejectSnapshot(req, "canceled")
	}
	if !m.allowRequestLocked(now) {
		m.mu.Unlock()
		return rejectSnapshot(req, "rate_limited")
	}
	m.mu.Unlock()

	settings := config.Settings{}
	if m.settings != nil {
		settings = m.settings.Get()
	}
	if !settings.Playback.WarmOnAlbumView || !settings.Playback.PrefetchEnabled {
		return rejectSnapshot(req, "disabled")
	}
	if m.daemonConnected == nil || !m.daemonConnected() {
		return rejectSnapshot(req, "daemon_disconnected")
	}
	offline, _ := m.resolver.NetworkSnapshot()
	if offline {
		return rejectSnapshot(req, "offline")
	}

	if len(req.Tracks) == 0 {
		return rejectSnapshot(req, "no_tracks")
	}
	albumKey := library.CanonicalAlbumKey(req.AlbumMBID, req.ArtistName, req.AlbumTitle)
	if strings.TrimSpace(albumKey) == "" || albumKey == "album:|" {
		return rejectSnapshot(req, "no_tracks")
	}
	hash := library.AlbumWarmupHash(albumKey)
	selected := m.selectTracks(req.Tracks)
	if len(selected) == 0 {
		m.mu.Lock()
		m.counters.RejectedLocalOnly++
		m.mu.Unlock()
		return rejectSnapshot(req, "local_only")
	}
	if m.albumDownloadActive(albumKey, req.AlbumMBID) {
		return rejectSnapshot(req, "user_download")
	}
	if m.albumCacheActive(albumKey) {
		return rejectSnapshot(req, "album_cache")
	}

	m.mu.Lock()
	if existing := m.byAlbum[hash]; existing != nil && !existing.canceled {
		if existing.clientToken == token {
			snap := m.snapshotLocked(existing)
			snap.Accepted = true
			snap.Duplicate = true
			m.mu.Unlock()
			return snap
		}
		m.mu.Unlock()
		return rejectSnapshot(req, "already_warming")
	}
	m.mu.Unlock()

	if m.store != nil {
		rec, ok, err := m.store.Get(context.Background(), hash)
		if err == nil && ok && rec.LastAttemptAt > 0 && now.Sub(time.Unix(rec.LastAttemptAt, 0)) < albumWarmupMinInterval {
			m.mu.Lock()
			m.counters.RejectedMinInterval++
			m.mu.Unlock()
			return rejectSnapshot(req, "min_interval")
		}
	}

	m.mu.Lock()
	if len(m.sessions) >= albumWarmupMaxSessions {
		m.counters.RejectedBusy++
		m.mu.Unlock()
		return rejectSnapshot(req, "busy")
	}
	if !m.allowTrackStartLocked(now, 0) {
		m.counters.RejectedBudget++
		m.mu.Unlock()
		return rejectSnapshot(req, "budget")
	}
	m.sessionSeq++
	sessionID := fmt.Sprintf("warmup-%d", m.sessionSeq)
	session := &albumWarmupSession{
		albumKey:     albumKey,
		albumMBID:    req.AlbumMBID,
		clientToken:  token,
		sessionID:    sessionID,
		state:        "warming",
		albumTracks:  req.AlbumTrackCount,
		targetTracks: len(selected),
		tracks:       make(map[string]*albumWarmTrackState, len(selected)),
		pending:      selected,
		ownedTokens:  make(map[uint64]bool),
		expiresAt:    now.Add(albumWarmupTTL),
	}
	if session.albumTracks <= 0 {
		session.albumTracks = len(req.Tracks)
	}
	for _, tr := range selected {
		key := library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
		session.tracks[key] = &albumWarmTrackState{trackKey: key, state: "queued"}
	}
	m.sessions[sessionID] = session
	m.byAlbum[hash] = session
	m.counters.Started++
	session.timer = time.AfterFunc(albumWarmupTTL, func() { m.cancelSession(sessionID, "expired") })
	snap := m.snapshotLocked(session)
	m.mu.Unlock()

	m.persistAttempt(hash, session)
	m.emitSnapshot(snap)
	m.pump(session)
	return snap
}

func (m *albumWarmupManager) pump(session *albumWarmupSession) {
	if m == nil || session == nil {
		return
	}
	for {
		m.mu.Lock()
		if session.canceled || m.stopped || len(session.pending) == 0 || session.inflight >= 2 {
			m.mu.Unlock()
			return
		}
		track := session.pending[0]
		session.pending = session.pending[1:]
		key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
		state := session.tracks[key]
		if state == nil {
			m.mu.Unlock()
			continue
		}
		state.state = "warming"
		m.mu.Unlock()

		if m.albumDownloadActive(session.albumKey, session.albumMBID) {
			m.abandonPending(session, "user_download")
			return
		}
		if m.albumCacheActive(session.albumKey) {
			m.abandonPending(session, "album_cache")
			return
		}
		now := m.now()
		m.mu.Lock()
		if !m.allowTrackStartLocked(now, 1) {
			state.state = "skipped"
			state.resolved = false
			m.counters.RejectedBudget++
			m.mu.Unlock()
			m.recomputeAndEmit(session)
			continue
		}
		policy := m.externalPolicyLocked(now)
		if policy == resolvers.PrefetchExternalAuto && !m.allowTier4StartLocked(now) {
			policy = resolvers.PrefetchExternalNever
		}
		m.tokenSeq++
		token := albumWarmupTokenBase + m.tokenSeq
		m.counters.TrackResolves++
		if policy == resolvers.PrefetchExternalAuto {
			m.counters.Tier4TrackResolves++
		}
		// Register the token/track before submitting: a cached resolve can emit a
		// terminal prefetch.updated before SubmitAlbumTrack returns.
		session.inflight++
		session.ownedTokens[token] = true
		m.tokens[token] = session
		m.tracks[key] = session
		if st := session.tracks[key]; st != nil {
			st.state = "warming"
		}
		m.mu.Unlock()

		warm, accepted, reason := m.prefetch.SubmitAlbumTrack(session.albumKey, track, token, policy)
		m.mu.Lock()
		if accepted {
			// If the entry already emitted a terminal event, it removed the token
			// and decremented inflight; do not resurrect it here.
			if session.ownedTokens[token] {
				if st := session.tracks[key]; st != nil && st.state == "warming" {
					st.ready = warm.Ready
					st.resolved = warm.WarmState == "resolved" || warm.Ready
					st.tier = warm.Tier
				}
			}
			m.mu.Unlock()
			m.recomputeAndEmit(session)
			continue
		}
		// Rejected: roll back the optimistic registration.
		if session.ownedTokens[token] {
			delete(session.ownedTokens, token)
			delete(m.tokens, token)
			if session.inflight > 0 {
				session.inflight--
			}
		}
		if reason == "duplicate" {
			m.tracks[key] = session
			if st := session.tracks[key]; st != nil {
				applyWarmToState(st, warm)
			}
			m.mu.Unlock()
			m.recomputeAndEmit(session)
			continue
		}
		if st := session.tracks[key]; st != nil {
			st.state = "failed"
			st.ready = false
			st.resolved = false
		}
		m.mu.Unlock()
		m.recomputeAndEmit(session)
	}
}

func (m *albumWarmupManager) abandonPending(session *albumWarmupSession, reason string) {
	if session == nil {
		return
	}
	m.mu.Lock()
	for _, track := range session.pending {
		key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
		if st := session.tracks[key]; st != nil {
			st.state = "skipped"
			st.ready = false
			st.resolved = false
		}
	}
	session.pending = nil
	session.reason = reason
	m.mu.Unlock()
	m.recomputeAndEmit(session)
}

// OnPrefetchUpdate folds one prefetch event into the owning album session.
func (m *albumWarmupManager) OnPrefetchUpdate(update resolvers.PrefetchUpdate) {
	if m == nil {
		return
	}
	m.mu.Lock()
	session := m.tokens[update.RequestToken]
	if session == nil {
		session = m.tracks[update.TrackKey]
	}
	if session == nil || session.canceled {
		m.mu.Unlock()
		return
	}
	_, owned := session.ownedTokens[update.RequestToken]
	if owned && isWarmupTerminal(update.WarmState) {
		delete(session.ownedTokens, update.RequestToken)
		delete(m.tokens, update.RequestToken)
		if session.inflight > 0 {
			session.inflight--
		}
	}
	m.mu.Unlock()

	// Recompute the best live state, not just the event, because album and
	// playback entries can coexist for the same track.
	warm, found := m.prefetch.WarmForTrack(update.TrackKey)
	m.mu.Lock()
	if session.canceled {
		m.mu.Unlock()
		return
	}
	if st := session.tracks[update.TrackKey]; st != nil {
		if found {
			applyWarmToState(st, warm)
		} else if isWarmupTerminal(update.WarmState) {
			st.state = "failed"
			st.ready = false
			st.resolved = false
		}
	}
	m.mu.Unlock()
	m.pump(session)
	m.recomputeAndEmit(session)
}

// OnProviderPressure applies a global 429/503 cooldown for Tier 4 album warmup.
func (m *albumWarmupManager) OnProviderPressure(pressure resolvers.ProviderPressure) {
	if m == nil || (pressure.HTTPStatus != 429 && pressure.HTTPStatus != 503) {
		return
	}
	now := m.now()
	m.mu.Lock()
	if m.backoffReset.IsZero() || now.After(m.backoffReset) {
		m.pressureCount = 0
	}
	m.pressureCount++
	delay := 2 * time.Minute
	for i := 1; i < m.pressureCount && delay < 30*time.Minute; i++ {
		delay *= 2
	}
	if delay > 30*time.Minute {
		delay = 30 * time.Minute
	}
	m.backoffUntil = now.Add(delay)
	m.backoffReset = now.Add(10 * time.Minute)
	m.counters.ProviderBackoff++
	m.mu.Unlock()
}

func (m *albumWarmupManager) cancelSession(sessionID, reason string) {
	if m == nil || sessionID == "" {
		return
	}
	m.mu.Lock()
	session := m.sessions[sessionID]
	if session == nil || session.canceled {
		m.mu.Unlock()
		return
	}
	session.canceled = true
	session.state = "canceled"
	session.reason = reason
	if session.timer != nil {
		session.timer.Stop()
	}
	delete(m.sessions, sessionID)
	if m.byAlbum[library.AlbumWarmupHash(session.albumKey)] == session {
		delete(m.byAlbum, library.AlbumWarmupHash(session.albumKey))
	}
	for token := range session.ownedTokens {
		delete(m.tokens, token)
	}
	for key, owner := range m.tracks {
		if owner == session {
			delete(m.tracks, key)
		}
	}
	tokens := make([]uint64, 0, len(session.ownedTokens))
	for token := range session.ownedTokens {
		tokens = append(tokens, token)
	}
	snap := m.snapshotLocked(session)
	m.counters.Canceled++
	m.mu.Unlock()
	for _, token := range tokens {
		m.prefetch.Cancel(token)
	}
	m.persistTerminal(session)
	m.emitSnapshot(snap)
}

func (m *albumWarmupManager) recomputeAndEmit(session *albumWarmupSession) {
	if m == nil || session == nil {
		return
	}
	m.mu.Lock()
	if session.canceled {
		m.mu.Unlock()
		return
	}
	pending, ready, resolved := 0, 0, 0
	tierMix := emptyTierMix()
	for _, st := range session.tracks {
		switch st.state {
		case "queued", "warming":
			pending++
		case "skipped":
			// terminal but contributes nothing
		default:
			if st.ready {
				ready++
			}
			if st.resolved || st.ready {
				resolved++
			}
			if st.tier > 0 {
				tierMix[fmt.Sprintf("%d", st.tier)]++
			}
		}
	}
	prevState := session.state
	switch {
	case pending > 0:
		session.state = "warming"
	case ready == session.targetTracks:
		session.state = "ready"
	case resolved > 0:
		session.state = "partial"
	default:
		session.state = "failed"
	}
	if session.state != prevState {
		switch session.state {
		case "ready":
			m.counters.Ready++
		case "partial":
			m.counters.Partial++
		case "failed":
			m.counters.Failed++
		}
	}
	snap := m.snapshotLocked(session)
	m.mu.Unlock()
	m.persistTerminalIfDone(session)
	m.emitSnapshot(snap)
}

func (m *albumWarmupManager) snapshotLocked(session *albumWarmupSession) AlbumWarmupSnapshot {
	ready, resolved := 0, 0
	tierMix := emptyTierMix()
	for _, st := range session.tracks {
		if st.ready {
			ready++
		}
		if st.resolved || st.ready {
			resolved++
		}
		if st.tier > 0 {
			tierMix[fmt.Sprintf("%d", st.tier)]++
		}
	}
	expires := int64(0)
	if !session.expiresAt.IsZero() {
		expires = session.expiresAt.UnixMilli()
	}
	return AlbumWarmupSnapshot{
		AlbumMBID:       session.albumMBID,
		ClientToken:     session.clientToken,
		SessionID:       session.sessionID,
		Accepted:        true,
		State:           session.state,
		Reason:          session.reason,
		AlbumTrackCount: session.albumTracks,
		TargetTracks:    session.targetTracks,
		ReadyTracks:     ready,
		ResolvedTracks:  resolved,
		TierMix:         tierMix,
		ExpiresAtUnixMS: expires,
	}
}

func (m *albumWarmupManager) emitSnapshot(snap AlbumWarmupSnapshot) {
	if m == nil || m.emit == nil {
		return
	}
	m.emit("album.warmup", snap)
}

func (m *albumWarmupManager) persistAttempt(hash string, session *albumWarmupSession) {
	if m == nil || m.store == nil || session == nil {
		return
	}
	rec := library.AlbumWarmupRecord{
		AlbumKeyHash:  hash,
		State:         library.AlbumWarmupStateWarming,
		LastAttemptAt: m.now().Unix(),
		AlbumTracks:   session.albumTracks,
		TargetTracks:  session.targetTracks,
		UpdatedAt:     m.now().Unix(),
	}
	_ = m.store.Upsert(context.Background(), rec)
}

func (m *albumWarmupManager) persistTerminalIfDone(session *albumWarmupSession) {
	if session == nil {
		return
	}
	m.mu.Lock()
	done := session.state == "ready" || session.state == "partial" || session.state == "failed" || session.state == "canceled"
	m.mu.Unlock()
	if done {
		m.persistTerminal(session)
	}
}

func (m *albumWarmupManager) persistTerminal(session *albumWarmupSession) {
	if m == nil || m.store == nil || session == nil {
		return
	}
	m.mu.Lock()
	ready, resolved := 0, 0
	tierMix := emptyTierMix()
	for _, st := range session.tracks {
		if st.ready {
			ready++
		}
		if st.resolved || st.ready {
			resolved++
		}
		if st.tier > 0 {
			tierMix[fmt.Sprintf("%d", st.tier)]++
		}
	}
	rec := library.AlbumWarmupRecord{
		AlbumKeyHash:   library.AlbumWarmupHash(session.albumKey),
		State:          session.state,
		Reason:         session.reason,
		LastAttemptAt:  m.now().Unix(),
		ExpiresAt:      session.expiresAt.Unix(),
		AlbumTracks:    session.albumTracks,
		TargetTracks:   session.targetTracks,
		ReadyTracks:    ready,
		ResolvedTracks: resolved,
		Tier1:          tierMix["1"],
		Tier2:          tierMix["2"],
		Tier3:          tierMix["3"],
		Tier4:          tierMix["4"],
		UpdatedAt:      m.now().Unix(),
	}
	m.mu.Unlock()
	if session.state == "ready" || session.state == "partial" {
		rec.LastReadyAt = rec.UpdatedAt
	}
	_ = m.store.Upsert(context.Background(), rec)
}

func (m *albumWarmupManager) selectTracks(tracks []metadata.TrackMeta) []metadata.TrackMeta {
	out := make([]metadata.TrackMeta, 0, albumWarmupMaxTargets)
	for _, tr := range tracks {
		if len(out) >= albumWarmupMaxTargets {
			break
		}
		if strings.TrimSpace(tr.Title) == "" && strings.TrimSpace(tr.RecordingMBID) == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(tr.AvailabilityTier), metadata.AvailabilityLocal) {
			continue
		}
		if m.pins != nil {
			key := library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
			pin, ok, err := m.pins.FindPinnedTrack(context.Background(), key, tr.RecordingMBID, tr.ArtistName, tr.Title)
			if err == nil && ok && pin != nil && pin.Status != "failed" && pin.Status != "canceled" {
				continue
			}
		}
		out = append(out, tr)
	}
	return out
}

func (m *albumWarmupManager) albumDownloadActive(albumKey, albumMBID string) bool {
	if m == nil || m.activeAlbum == nil {
		return false
	}
	return m.activeAlbum(albumKey, albumMBID)
}

func (m *albumWarmupManager) albumCacheActive(albumKey string) bool {
	if m == nil || m.albumCache == nil {
		return false
	}
	jobs, err := m.albumCache.Status(context.Background(), albumKey)
	if err != nil {
		// Fail closed: do not duplicate work while cache state is unknown.
		return true
	}
	for _, job := range jobs {
		if job.State == library.AlbumCacheStateQueued || job.State == library.AlbumCacheStateRunning {
			return true
		}
	}
	return false
}

func (m *albumWarmupManager) externalPolicyLocked(now time.Time) string {
	if m.backoffUntil.After(now) {
		return resolvers.PrefetchExternalNever
	}
	settings := config.Settings{}
	if m.settings != nil {
		settings = m.settings.Get()
	}
	offline, metered := m.resolver.NetworkSnapshot()
	if offline || metered || !settings.Playback.PrefetchTier4 || settings.Playback.ExternalFallbackMode != config.ExternalFallbackAuto {
		return resolvers.PrefetchExternalNever
	}
	return resolvers.PrefetchExternalAuto
}

func (m *albumWarmupManager) allowRequestLocked(now time.Time) bool {
	cutoff := now.Add(-time.Minute)
	kept := m.requestTimes[:0]
	for _, t := range m.requestTimes {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	m.requestTimes = kept
	if len(m.requestTimes) >= albumWarmupRequestsMin {
		return false
	}
	if len(m.requestTimes) > 0 && now.Sub(m.requestTimes[len(m.requestTimes)-1]) < albumWarmupRequestGap {
		return false
	}
	m.requestTimes = append(m.requestTimes, now)
	return true
}

func (m *albumWarmupManager) allowTrackStartLocked(now time.Time, n int) bool {
	cutoff := now.Add(-time.Minute)
	kept := m.trackStarts[:0]
	for _, t := range m.trackStarts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	m.trackStarts = kept
	if n <= 0 {
		return len(m.trackStarts) < albumWarmupTrackPerMin
	}
	if len(m.trackStarts)+n > albumWarmupTrackPerMin {
		return false
	}
	for i := 0; i < n; i++ {
		m.trackStarts = append(m.trackStarts, now)
	}
	return true
}

func (m *albumWarmupManager) allowTier4StartLocked(now time.Time) bool {
	cutoff := now.Add(-time.Minute)
	kept := m.tier4Starts[:0]
	for _, t := range m.tier4Starts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	m.tier4Starts = kept
	if len(m.tier4Starts) >= albumWarmupTier4PerMin {
		return false
	}
	m.tier4Starts = append(m.tier4Starts, now)
	return true
}

func isWarmupTerminal(state string) bool {
	switch state {
	case "ready", "resolved", "no_candidate", "error", "failed", "canceled":
		return true
	default:
		return false
	}
}

func applyWarmToState(st *albumWarmTrackState, warm resolvers.PrefetchWarm) {
	if st == nil {
		return
	}
	st.ready = warm.Ready
	st.resolved = warm.WarmState == "resolved" || warm.Ready
	st.tier = warm.Tier
	switch warm.WarmState {
	case "ready":
		st.state = "ready"
	case "resolved":
		st.state = "resolved"
	case "no_candidate", "error", "failed", "canceled":
		st.state = "failed"
	default:
		if st.state == "" || st.state == "queued" {
			st.state = "warming"
		}
	}
}

func rejectSnapshot(req AlbumWarmupRequest, reason string) AlbumWarmupSnapshot {
	return AlbumWarmupSnapshot{
		AlbumMBID:   req.AlbumMBID,
		ClientToken: sanitizeWarmupToken(req.ClientToken),
		Accepted:    false,
		State:       "idle",
		Reason:      reason,
		TierMix:     emptyTierMix(),
	}
}

func emptyTierMix() map[string]int {
	return map[string]int{"1": 0, "2": 0, "3": 0, "4": 0}
}

func sanitizeWarmupToken(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 64 {
		return ""
	}
	for _, r := range raw {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' {
			return ""
		}
	}
	return raw
}

func sanitizeWarmupText(raw string, max int) string {
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if max > 0 && len(raw) > max {
		raw = raw[:max]
	}
	return raw
}
