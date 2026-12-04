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

// PrefetchRequest is the JSON payload of stream.prefetch.
type PrefetchRequest struct {
	RequestToken   uint64             `json:"request_token"`
	Track          metadata.TrackMeta `json:"track"`
	NextTrack      metadata.TrackMeta `json:"next_track"`
	QueueKind      string             `json:"queue_kind"`
	PositionMS     int64              `json:"position_ms"`
	DurationMS     int64              `json:"duration_ms"`
	GaplessHandoff bool               `json:"gapless_handoff"`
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
}

// PrefetchPreferences are the live playback settings that gate prefetch.
type PrefetchPreferences struct {
	Enabled      bool
	Tier4Enabled bool
	AllowMetered bool
}

type prefetchEntry struct {
	mu          sync.Mutex
	token       uint64
	trackKey    string
	request     PrefetchRequest
	candidate   *StreamCandidate
	infoHash    string
	fileIndex   int32
	delivery    string
	transferID  string
	state       string
	ready       bool
	bufferReady uint64
	totalBytes  uint64
	openedAt    time.Time
	expiresAt   time.Time
	cancel      context.CancelFunc
	failed      bool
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

// Submit registers a prefetch request and returns immediately. The work runs in a goroutine
// bounded to 45s and is cancellable through Cancel.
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

	m.mu.Lock()
	for _, e := range m.entries {
		e.mu.Lock()
		dup := e.trackKey == trackKey && !e.failed
		e.mu.Unlock()
		if dup {
			m.mu.Unlock()
			return warmOf(e), false, "duplicate"
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &prefetchEntry{
		token:    req.RequestToken,
		trackKey: trackKey,
		request:  req,
		state:    "opening",
		openedAt: time.Now().UTC(),
		cancel:   cancel,
	}
	m.entries[req.RequestToken] = entry
	m.mu.Unlock()

	go m.warm(ctx, entry, resolveOnly)
	return warmOf(entry), true, ""
}

func (m *PrefetchManager) warm(ctx context.Context, entry *prefetchEntry, resolveOnly bool) {
	// M14/F7: prefetch is a background flow. It may still learn trackers
	// passively, but it must never read the managed provider or merge managed
	// trackers into inspect/open requests before the user presses play.
	workCtx, cancel := context.WithTimeout(withManagedTrackersDisabled(ctx), 45*time.Second)
	defer cancel()

	prefs := m.preferences()
	include := true
	opts := ResolveOptions{MaxCandidates: 10}
	if prefs.Tier4Enabled && !resolveOnly {
		opts.IncludeExternal = &include
	} else {
		no := false
		opts.IncludeExternal = &no
	}
	res, err := m.resolver.Resolve(workCtx, entry.request.NextTrack, opts)
	if err != nil || res.Best == nil {
		m.fail(entry, "no_candidate")
		return
	}
	best := *res.Best
	entry.muSetCandidate(&best, "resolved")
	entry.muSetState("warming")

	if best.Tier >= TierExternal && !resolveOnly && strings.TrimSpace(best.StreamURL) == "" {
		queue := []StreamCandidate{best}
		for i := range res.Candidates {
			if res.Candidates[i].CandidateID == best.CandidateID {
				continue
			}
			if len(queue) >= 3 {
				break
			}
			queue = append(queue, res.Candidates[i])
		}
		opened, oerr := m.resolver.OpenBestCandidate(workCtx, queue, entry.request.NextTrack, "", 2)
		if oerr != nil {
			m.fail(entry, "error")
			return
		}
		openedCandidate := opened.Candidate
		best = openedCandidate
		entry.muSetCandidate(&best, "ready")
	} else if strings.TrimSpace(best.StreamURL) == "" {
		m.fail(entry, "no_candidate")
		return
	} else {
		entry.muSetState("resolved")
	}

	entry.muSetReady(true, "ready")
	entry.setExpiry(10 * time.Minute)
	m.emitUpdate(entry, true)
	// Warm entries expire after 10 minutes unless consumed/cancelled.
	token := entry.token
	time.AfterFunc(10*time.Minute, func() { m.Cancel(token) })
}

func (m *PrefetchManager) fail(entry *prefetchEntry, state string) {
	if entry == nil {
		return
	}
	entry.muSetState(state)
	entry.setExpiry(0)
	m.emitUpdate(entry, false)
	token := entry.token
	time.AfterFunc(time.Minute, func() { m.Cancel(token) })
}

// Cancel removes a warm entry and cancels its work.
func (m *PrefetchManager) Cancel(token uint64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	entry, ok := m.entries[token]
	if ok {
		delete(m.entries, token)
	}
	m.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
	return ok
}

// CancelAll cancels every entry (Router.Stop).
func (m *PrefetchManager) CancelAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	entries := m.entries
	m.entries = make(map[uint64]*prefetchEntry)
	m.mu.Unlock()
	for _, e := range entries {
		if e.cancel != nil {
			e.cancel()
		}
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

// Pinned returns a live warm candidate for trackKey (used by stream.resolve).
func (m *PrefetchManager) Pinned(trackKey string) (*StreamCandidate, bool) {
	if m == nil || trackKey == "" {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		e.mu.Lock()
		if e.trackKey != trackKey || e.failed || e.candidate == nil {
			e.mu.Unlock()
			continue
		}
		state := e.state
		ready := e.ready
		var cp StreamCandidate
		if ready || state == "opening" || state == "warming" || state == "resolved" || state == "ready" {
			cp = *e.candidate
		}
		e.mu.Unlock()
		if ready || state == "opening" || state == "warming" || state == "resolved" || state == "ready" {
			cp.Prefetched = true
			return &cp, true
		}
	}
	return nil, false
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
		if !e.matchesTransferLocked(st) {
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

// WarmForTrack returns the warm entry for a track key.
func (m *PrefetchManager) WarmForTrack(trackKey string) (PrefetchWarm, bool) {
	if m == nil || trackKey == "" {
		return PrefetchWarm{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.trackKey == trackKey {
			return warmOf(e), true
		}
	}
	return PrefetchWarm{}, false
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

func (m *PrefetchManager) emitUpdate(entry *prefetchEntry, includeCandidate bool) {
	if m == nil || m.emit == nil || entry == nil {
		return
	}
	warm := warmOf(entry)
	payload := map[string]any{
		"request_token": entry.token,
		"track_key":     entry.trackKey,
		"warm_state":    warm.WarmState,
		"ready":         warm.Ready,
		"transfer_id":   warm.TransferID,
	}
	if includeCandidate && entry.request.GaplessHandoff && entry.candidate != nil && entry.ready {
		payload["candidate"] = entry.candidate
	}
	m.emit("prefetch.updated", payload)
}

func warmOf(e *prefetchEntry) PrefetchWarm {
	if e == nil {
		return PrefetchWarm{}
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
	return w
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
