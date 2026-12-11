package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 60: measured, configurable source-resolution budgets. These
// tests exercise the observable contract; the budget plan is overridden with
// sub-second values so the suite stays fast and hermetic.

type m60Provider struct {
	id   string
	kind string
	name string

	mu      sync.Mutex
	calls   int
	timeout time.Duration
	gate    <-chan struct{}
	cands   []resolvers.StreamCandidate
	err     error
}

func (p *m60Provider) ID() string    { return p.id }
func (p *m60Provider) Kind() string  { return p.kind }
func (p *m60Provider) Name() string  { return p.name }
func (p *m60Provider) Priority() int { return 1 }

func (p *m60Provider) Resolve(ctx context.Context, _ metadata.TrackMeta, opts resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	p.mu.Lock()
	p.calls++
	p.timeout = opts.ProviderTimeout
	gate := p.gate
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	out := make([]resolvers.StreamCandidate, len(p.cands))
	copy(out, p.cands)
	return out, nil
}

func (p *m60Provider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *m60Provider) lastTimeout() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.timeout
}

type m60Bridge struct{}

func (b *m60Bridge) SupportsExternalStreams() bool { return true }

func (b *m60Bridge) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    req.GetInfoHash(),
		TorrentName: "M60 Album",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "01 M60 Track.flac", SizeBytes: 1000},
			{FileIndex: 1, Path: "02 M60 Track Two.flac", SizeBytes: 1000},
		},
	}, nil
}

func (b *m60Bridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func m60Tracks() []map[string]any {
	return []map[string]any{
		{"recording_mbid": "rec-m60-1", "title": "M60 Track", "artist_name": "M60 Artist", "album_title": "M60 Album", "track_number": 1},
		{"recording_mbid": "rec-m60-2", "title": "M60 Track Two", "artist_name": "M60 Artist", "album_title": "M60 Album", "track_number": 2},
	}
}

func m60AlbumPayload(token string) map[string]any {
	return map[string]any{
		"album_mbid":       "alb-m60",
		"album_title":      "M60 Album",
		"artist_name":      "M60 Artist",
		"client_token":     token,
		"tracks":           m60Tracks(),
		"include_external": true,
	}
}

// m60TestPlan keeps every phase short but ordered: provider phase < visible
// budget, visible budget < visible + grace.
func m60TestPlan() sourceBudgetPlan {
	return sourceBudgetPlan{
		AlbumTotal:         500 * time.Millisecond,
		AlbumGrace:         400 * time.Millisecond,
		AlbumLocal:         50 * time.Millisecond,
		AlbumProviderPhase: 200 * time.Millisecond,
		AlbumProviderCall:  120 * time.Millisecond,
		AlbumInspectCall:   150 * time.Millisecond,
		AlbumInspectConcur: 2,
		AlbumYouTube:       80 * time.Millisecond,
		TrackTotal:         300 * time.Millisecond,
		TrackExternal:      100 * time.Millisecond,
		DebridJob:          200 * time.Millisecond,
		DebridProvider:     100 * time.Millisecond,
	}
}

func m60FastCandidate(hash string) resolvers.StreamCandidate {
	return resolvers.StreamCandidate{
		CandidateID:  "m60-fast",
		Tier:         resolvers.TierExternal,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     hash,
		ProviderID:   "m60-fast",
		ProviderName: "M60 Fast",
		ReleaseTitle: "M60 Album",
		FileName:     "01 M60 Track.flac",
		Seeders:      12,
		Codec:        "FLAC",
	}
}

func m60StringSlice(value any) []string {
	raw, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestM60SourceBudgetDefaultsAndClamp(t *testing.T) {
	r, _ := startM35Router(t)

	ok, data, msg := m35MethodCall(r, "settings.get", nil)
	if !ok {
		t.Fatalf("settings.get: %s", msg)
	}
	playback, _ := data["playback"].(map[string]any)
	if got := int(playback["album_source_budget_sec"].(float64)); got != config.DefaultAlbumSourceBudgetSec {
		t.Fatalf("default album budget = %d, want %d", got, config.DefaultAlbumSourceBudgetSec)
	}
	if got := int(playback["track_source_budget_sec"].(float64)); got != config.DefaultTrackSourceBudgetSec {
		t.Fatalf("default track budget = %d, want %d", got, config.DefaultTrackSourceBudgetSec)
	}

	ok, data, msg = m35MethodCall(r, "settings.update", map[string]any{
		"playback": map[string]any{
			"album_source_budget_sec": 1,
			"track_source_budget_sec": 999,
		},
	})
	if !ok {
		t.Fatalf("settings.update clamp: %s", msg)
	}
	playback, _ = data["playback"].(map[string]any)
	if got := int(playback["album_source_budget_sec"].(float64)); got != config.MinAlbumSourceBudgetSec {
		t.Fatalf("clamped album budget = %d, want %d", got, config.MinAlbumSourceBudgetSec)
	}
	if got := int(playback["track_source_budget_sec"].(float64)); got != config.MaxTrackSourceBudgetSec {
		t.Fatalf("clamped track budget = %d, want %d", got, config.MaxTrackSourceBudgetSec)
	}

	// Zero/negative values fall back to the defaults (legacy files and old UIs).
	ok, data, msg = m35MethodCall(r, "settings.update", map[string]any{
		"playback": map[string]any{
			"album_source_budget_sec": -5,
			"track_source_budget_sec": 0,
		},
	})
	if !ok {
		t.Fatalf("settings.update defaults: %s", msg)
	}
	playback, _ = data["playback"].(map[string]any)
	if got := int(playback["album_source_budget_sec"].(float64)); got != config.DefaultAlbumSourceBudgetSec {
		t.Fatalf("fallback album budget = %d, want %d", got, config.DefaultAlbumSourceBudgetSec)
	}
	if got := int(playback["track_source_budget_sec"].(float64)); got != config.DefaultTrackSourceBudgetSec {
		t.Fatalf("fallback track budget = %d, want %d", got, config.DefaultTrackSourceBudgetSec)
	}

	// A non-numeric value is rejected, never silently accepted.
	if ok, _, _ := m35MethodCall(r, "settings.update", map[string]any{
		"playback": map[string]any{"album_source_budget_sec": "soon"},
	}); ok {
		t.Fatal("settings.update accepted a non-numeric album budget")
	}

	// A legacy settings file (no budget fields) upgrades to the defaults.
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"playback":{"weak_torrent_min_seeders":3}}`), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	store, err := config.NewSettingsStore(path)
	if err != nil {
		t.Fatalf("load legacy settings: %v", err)
	}
	legacy := store.Get()
	if legacy.Playback.AlbumSourceBudgetSec != config.DefaultAlbumSourceBudgetSec ||
		legacy.Playback.TrackSourceBudgetSec != config.DefaultTrackSourceBudgetSec {
		t.Fatalf("legacy upgrade = %d/%d", legacy.Playback.AlbumSourceBudgetSec, legacy.Playback.TrackSourceBudgetSec)
	}
}

func TestM60FirstOpenTimeoutReportsPartialNotEmpty(t *testing.T) {
	plan := m60TestPlan()
	gate := make(chan struct{})

	r, _ := startM35Router(t)
	r.budgetOverride = &plan
	r.coldStart.Store(false)
	r.resolver.SetExternalBridge(&m60Bridge{})
	fast := &m60Provider{id: "m60-fast", kind: resolvers.ProviderKindTorznab, name: "M60 Fast", cands: []resolvers.StreamCandidate{m60FastCandidate(strings.Repeat("a", 40))}}
	slow := &m60Provider{id: "m60-slow", kind: resolvers.ProviderKindTorznab, name: "M60 Slow", gate: gate}
	r.resolver.RegisterExternalResolver(fast)
	r.resolver.RegisterExternalResolver(slow)

	ok, data, msg := m35MethodCall(r, "album.sources.resolve", m60AlbumPayload("m60:partial"))
	if !ok {
		t.Fatalf("album.sources.resolve: %s", msg)
	}
	if data["timed_out"] != true || data["partial"] != true {
		t.Fatalf("timeout contract = timed_out:%v partial:%v", data["timed_out"], data["partial"])
	}
	sources, _ := data["sources"].([]any)
	if len(sources) == 0 {
		t.Fatalf("a timed-out pass with an answered provider returned no sources: %+v", data)
	}
	if state, _ := data["state"].(string); state == "empty" || state == "timed_out" {
		t.Fatalf("state = %q, want partial/ready with rows", state)
	}
	if got := int64(data["deadline_ms"].(float64)); got != plan.AlbumTotal.Milliseconds() {
		t.Fatalf("deadline_ms = %d, want %d", got, plan.AlbumTotal.Milliseconds())
	}
	if got := int64(data["late_window_ms"].(float64)); got != plan.AlbumGrace.Milliseconds() {
		t.Fatalf("late_window_ms = %d, want %d", got, plan.AlbumGrace.Milliseconds())
	}
	pending := m60StringSlice(data["providers_pending"])
	if len(pending) != 1 || pending[0] != "m60-slow" {
		t.Fatalf("providers_pending = %v, want [m60-slow]", pending)
	}

	// The zero-row variant must be a distinguished timeout, never "no sources".
	plan2 := m60TestPlan()
	r2, _ := startM35Router(t)
	r2.budgetOverride = &plan2
	onlySlow := &m60Provider{id: "m60-slow", kind: resolvers.ProviderKindTorznab, name: "M60 Slow", gate: make(chan struct{})}
	r2.resolver.RegisterExternalResolver(onlySlow)
	ok, data, msg = m35MethodCall(r2, "album.sources.resolve", m60AlbumPayload("m60:empty"))
	if !ok {
		t.Fatalf("zero-row album.sources.resolve: %s", msg)
	}
	if state, _ := data["state"].(string); state != "timed_out" {
		t.Fatalf("zero-row state = %q, want timed_out", state)
	}
	reason, _ := data["empty_reason"].(string)
	if reason != "search_timeout" {
		t.Fatalf("empty_reason = %q, want search_timeout", reason)
	}
	if len(data["sources"].([]any)) != 0 {
		t.Fatalf("zero-row timeout must not invent sources: %+v", data["sources"])
	}
	// No timeout result may be replayed from the cache.
	ok, data, msg = m35MethodCall(r2, "album.sources.resolve", m60AlbumPayload("m60:empty"))
	if !ok {
		t.Fatalf("repeat album.sources.resolve: %s", msg)
	}
	if data["cached"] == true {
		t.Fatal("a timed-out album result was cached and replayed")
	}
	close(gate)
}

func TestM60LateProviderAppendsAfterDeadline(t *testing.T) {
	plan := m60TestPlan()
	plan.AlbumTotal = 400 * time.Millisecond
	plan.AlbumProviderPhase = 160 * time.Millisecond
	plan.AlbumGrace = 500 * time.Millisecond
	gate := make(chan struct{})

	r, capture := startM35Router(t)
	r.budgetOverride = &plan
	r.resolver.SetExternalBridge(&m60Bridge{})
	fast := &m60Provider{id: "m60-fast", kind: resolvers.ProviderKindTorznab, name: "M60 Fast", cands: []resolvers.StreamCandidate{m60FastCandidate(strings.Repeat("a", 40))}}
	slow := &m60Provider{
		id: "m60-slow", kind: resolvers.ProviderKindTorznab, name: "M60 Slow", gate: gate,
		cands: []resolvers.StreamCandidate{{
			CandidateID: "m60-late", Tier: resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
			InfoHash: strings.Repeat("b", 40), ProviderID: "m60-slow", ProviderName: "M60 Slow",
			ReleaseTitle: "M60 Late Album", FileName: "01 M60 Track.flac", Seeders: 7, Codec: "FLAC",
		}},
	}
	r.resolver.RegisterExternalResolver(fast)
	r.resolver.RegisterExternalResolver(slow)

	ok, data, msg := m35MethodCall(r, "album.sources.resolve", m60AlbumPayload("m60:late"))
	if !ok {
		t.Fatalf("album.sources.resolve: %s", msg)
	}
	sessionID, _ := data["session_id"].(string)
	if sessionID == "" {
		t.Fatalf("missing session_id: %+v", data)
	}
	fastCallsAfterFirstPass := fast.callCount()
	close(gate)

	deadline := time.After(3 * time.Second)
	var lateKeys []string
	lateDone := false
	for !lateDone {
		select {
		case ev := <-capture.ch:
			if ev.eventType != "album.sources.progress" {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(ev.payload), &payload); err != nil {
				t.Fatalf("decode progress: %v", err)
			}
			phase, _ := payload["phase"].(string)
			if phase == "late_done" {
				lateDone = true
				continue
			}
			if phase != "late" {
				continue
			}
			rows, _ := payload["sources"].([]any)
			for _, raw := range rows {
				row, _ := raw.(map[string]any)
				if key, _ := row["source_key"].(string); key != "" {
					lateKeys = append(lateKeys, key)
					if id, _ := row["source_id"].(string); id == "" {
						t.Fatalf("late row has no source_id: %+v", row)
					}
				}
			}
		case <-deadline:
			t.Fatalf("no late_done event; late keys = %v", lateKeys)
		}
	}
	if len(lateKeys) == 0 {
		t.Fatal("no late row was appended after the deadline")
	}
	if fast.callCount() != fastCallsAfterFirstPass {
		t.Fatalf("late pass re-queried an answered provider (calls %d -> %d)", fastCallsAfterFirstPass, fast.callCount())
	}

	sess, err := r.sourceSessions.Get(sessionID)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	seenKeys := map[string]bool{}
	seenIDs := map[string]bool{}
	for _, src := range sess.Result.Sources {
		if seenKeys[src.SourceKey] {
			t.Fatalf("duplicate source key in session: %s", src.SourceKey)
		}
		seenKeys[src.SourceKey] = true
		if src.SourceID == "" || seenIDs[src.SourceID] {
			t.Fatalf("missing/duplicate source id %q for %s", src.SourceID, src.SourceKey)
		}
		seenIDs[src.SourceID] = true
	}
	foundLate := false
	for _, key := range lateKeys {
		if seenKeys[key] {
			foundLate = true
		}
	}
	if !foundLate {
		t.Fatalf("late row was emitted but not upserted into the session: keys=%v sources=%+v", lateKeys, sess.Result.Sources)
	}
}

func TestM60TrackBudgetIndependentFromAlbumBudget(t *testing.T) {
	plan := m60TestPlan()
	plan.AlbumProviderCall = 111 * time.Millisecond
	plan.TrackExternal = 77 * time.Millisecond
	plan.TrackTotal = 200 * time.Millisecond

	r, _ := startM35Router(t)
	r.budgetOverride = &plan
	r.coldStart.Store(false) // cold-start grace is covered by its own test
	rec := &m60Provider{id: "m60-rec", kind: resolvers.ProviderKindTorznab, name: "M60 Rec"}
	r.resolver.RegisterExternalResolver(rec)

	if ok, _, msg := m35MethodCall(r, "album.sources.resolve", m60AlbumPayload("m60:indep")); !ok {
		t.Fatalf("album resolve: %s", msg)
	}
	if got := rec.lastTimeout(); got != 111*time.Millisecond {
		t.Fatalf("album provider timeout = %v, want 111ms", got)
	}

	trackPayload := map[string]any{
		"track":            map[string]any{"recording_mbid": "rec-m60-1", "title": "M60 Track", "artist_name": "M60 Artist"},
		"include_external": true,
	}
	if ok, _, msg := m35MethodCall(r, "stream.resolve", trackPayload); !ok {
		t.Fatalf("track resolve: %s", msg)
	}
	if got := rec.lastTimeout(); got != 77*time.Millisecond {
		t.Fatalf("track provider timeout = %v, want 77ms", got)
	}

	// Changing only the album budget must not move the track timeout.
	plan.AlbumProviderCall = 93 * time.Millisecond
	secondAlbum := m60AlbumPayload("m60:indep-2")
	secondAlbum["force_refresh"] = true
	if ok, _, msg := m35MethodCall(r, "album.sources.resolve", secondAlbum); !ok {
		t.Fatalf("second album resolve: %s", msg)
	}
	if got := rec.lastTimeout(); got != 93*time.Millisecond {
		t.Fatalf("second album provider timeout = %v, want 93ms", got)
	}
	if ok, _, msg := m35MethodCall(r, "stream.resolve", trackPayload); !ok {
		t.Fatalf("second track resolve: %s", msg)
	}
	if got := rec.lastTimeout(); got != 77*time.Millisecond {
		t.Fatalf("track timeout changed with the album budget: %v", got)
	}
}

func TestM60BudgetAppliesLiveWithoutRestart(t *testing.T) {
	r, _ := startM35Router(t)
	rec := &m60Provider{id: "m60-live", kind: resolvers.ProviderKindTorznab, name: "M60 Live"}
	r.resolver.RegisterExternalResolver(rec)

	ok, first, msg := m35MethodCall(r, "album.sources.resolve", m60AlbumPayload("m60:live"))
	if !ok {
		t.Fatalf("first album resolve: %s", msg)
	}
	if got := int64(first["deadline_ms"].(float64)); got != 45000 {
		t.Fatalf("first deadline_ms = %d, want 45000", got)
	}
	if got := rec.lastTimeout(); got != 8*time.Second {
		t.Fatalf("first album provider timeout = %v, want 8s", got)
	}

	ok, updated, msg := m35MethodCall(r, "settings.update", map[string]any{
		"playback": map[string]any{"album_source_budget_sec": 20},
	})
	if !ok {
		t.Fatalf("settings.update: %s", msg)
	}
	playback, _ := updated["playback"].(map[string]any)
	if got := int(playback["album_source_budget_sec"].(float64)); got != 20 {
		t.Fatalf("updated album budget = %d, want 20", got)
	}

	ok, second, msg := m35MethodCall(r, "album.sources.resolve", m60AlbumPayload("m60:live"))
	if !ok {
		t.Fatalf("second album resolve: %s", msg)
	}
	if got := int64(second["deadline_ms"].(float64)); got != 20000 {
		t.Fatalf("second deadline_ms = %d, want 20000 (live apply)", got)
	}
	if second["cached"] == true {
		t.Fatal("budget change did not invalidate the album result cache")
	}
	// B=20s -> H=30s, P=10.5s, C=min(8s, P/2)=5.25s.
	if got := rec.lastTimeout(); got != 5250*time.Millisecond {
		t.Fatalf("second album provider timeout = %v, want 5.25s", got)
	}
}
