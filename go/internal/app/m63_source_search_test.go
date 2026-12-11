package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 63: the play path has one measured silence budget shared by
// stream.resolve and stream.openCandidate, and the direct-playback fallback is
// raced against an inspection instead of waiting for it.

type m63AppProvider struct {
	calls atomic.Int32
	gate  <-chan struct{}
	cands []resolvers.StreamCandidate
}

func (p *m63AppProvider) ID() string    { return "m63-provider" }
func (p *m63AppProvider) Kind() string  { return resolvers.ProviderKindTorznab }
func (p *m63AppProvider) Name() string  { return "M63 Provider" }
func (p *m63AppProvider) Priority() int { return 10 }
func (p *m63AppProvider) Resolve(ctx context.Context, _ metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	p.calls.Add(1)
	if p.gate != nil {
		select {
		case <-p.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	out := make([]resolvers.StreamCandidate, len(p.cands))
	copy(out, p.cands)
	return out, nil
}

// m63BlockingTorrentBridge never resolves BEP 9 metadata: it blocks until the
// open deadline cancels it, exactly like the measured 20 s inspects.
type m63BlockingTorrentBridge struct{}

func (b *m63BlockingTorrentBridge) SupportsExternalStreams() bool { return true }
func (b *m63BlockingTorrentBridge) InspectExternalTorrent(ctx context.Context, _ *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (b *m63BlockingTorrentBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, context.DeadlineExceeded
}

// m63FastYouTubeBridge opens the loopback proxy immediately (the fallback path).
type m63FastYouTubeBridge struct{}

func (b *m63FastYouTubeBridge) SupportsYouTube() bool { return true }
func (b *m63FastYouTubeBridge) ProbeYouTube(context.Context, *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	return &pbv1.ProbeYouTubeResponse{Enabled: true, State: pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY}, nil
}
func (b *m63FastYouTubeBridge) SearchYouTube(context.Context, *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	return &pbv1.SearchYouTubeResponse{}, nil
}
func (b *m63FastYouTubeBridge) GetYouTubeAlbum(context.Context, *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error) {
	return &pbv1.GetYouTubeAlbumResponse{}, nil
}
func (b *m63FastYouTubeBridge) OpenYouTubeStream(_ context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	return &pbv1.OpenYouTubeStreamResponse{
		StreamUrl:   "http://127.0.0.1:17420/stream/youtube/" + req.GetVideoId(),
		SizeBytes:   1024,
		ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
	}, nil
}

func m63OpenEnvelope(t *testing.T, raw []byte) (bool, map[string]any, string) {
	t.Helper()
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, raw)
	}
	if !env.OK {
		t.Logf("open error: %q code=%q", env.Error, env.Code)
	}
	return env.OK, env.Data, env.Code
}

func m63TorrentCandidate() map[string]any {
	return map[string]any{
		"candidate": map[string]any{
			"candidate_id":  "m63-torrent",
			"info_hash":     strings.Repeat("b", 40),
			"release_title": "Kavinsky - Nightcall (OutRun)",
			"tier":          4,
			"delivery":      "swarm",
			"seeders":       5,
		},
		"track": map[string]any{
			"recording_mbid": "rec-m63-1",
			"title":          "Nightcall",
			"artist_name":    "Kavinsky",
			"album_title":    "OutRun",
			"duration_ms":    258000,
		},
	}
}

func TestM63SilencePlanDerivation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   time.Duration
		want time.Duration
	}{
		{3 * time.Second, 18 * time.Second},
		{10 * time.Second, 18 * time.Second},
		{30 * time.Second, 40 * time.Second},
	}
	for _, tc := range cases {
		plan := deriveSourceBudgetPlan(45*time.Second, tc.in)
		if plan.MaxSilence != tc.want {
			t.Fatalf("track=%s MaxSilence=%s, want %s", tc.in, plan.MaxSilence, tc.want)
		}
		// The fan-out window is now at least the Torznab per-query cap.
		wantExternal := tc.in / 2
		if wantExternal < 10*time.Second {
			wantExternal = 10 * time.Second
		}
		if wantExternal > 14*time.Second {
			wantExternal = 14 * time.Second
		}
		if plan.TrackExternal != wantExternal {
			t.Fatalf("track=%s TrackExternal=%s, want %s", tc.in, plan.TrackExternal, wantExternal)
		}
	}
}

func TestM63YouTubeFallbackHonorsMaxSilence(t *testing.T) {
	r, _, clean := startM38Router(t)
	defer clean()
	plan := sourceBudgetPlan{
		TrackTotal:     2 * time.Second,
		TrackExternal:  100 * time.Millisecond,
		MaxSilence:     600 * time.Millisecond,
		YouTubeReserve: 100 * time.Millisecond,
	}
	r.budgetOverride = &plan
	r.resolver.SetExternalBridge(&m63BlockingTorrentBridge{})
	r.resolver.SetYouTubeBridge(&m63FastYouTubeBridge{})

	payload := m63TorrentCandidate()
	payload["hedge_candidate"] = map[string]any{
		"candidate_id":     "m63-youtube",
		"tier":             4,
		"delivery":         "youtube_music",
		"youtube_video_id": "yt63",
		"provider_id":      "youtube_music",
		"provider_kind":    "youtube_music",
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	start := time.Now()
	ok, data, _ := m63OpenEnvelope(t, r.Call(context.Background(), "stream.openCandidate", raw))
	elapsed := time.Since(start)
	if !ok {
		t.Fatalf("openCandidate failed: %+v", data)
	}
	if data["hedge_used"] != true {
		t.Fatalf("hedge_used = %v, want true", data["hedge_used"])
	}
	if notice, _ := data["play_notice"].(string); notice == "" {
		t.Fatal("play_notice must explain the YouTube fallback")
	}
	if elapsed > 2*plan.MaxSilence {
		t.Fatalf("open took %s, want < %s", elapsed, 2*plan.MaxSilence)
	}
	cand, _ := data["candidate"].(map[string]any)
	if cand["stream_url"] != "http://127.0.0.1:17420/stream/youtube/yt63" {
		t.Fatalf("candidate stream_url = %v, want the YouTube loopback URL", cand["stream_url"])
	}
}

func TestM63OpenBoundedWithoutHedge(t *testing.T) {
	r, _, clean := startM38Router(t)
	defer clean()
	plan := sourceBudgetPlan{
		TrackTotal:     700 * time.Millisecond,
		TrackExternal:  100 * time.Millisecond,
		MaxSilence:     400 * time.Millisecond,
		YouTubeReserve: 100 * time.Millisecond,
	}
	r.budgetOverride = &plan
	r.resolver.SetExternalBridge(&m63BlockingTorrentBridge{})

	raw, _ := json.Marshal(m63TorrentCandidate())
	start := time.Now()
	ok, _, code := m63OpenEnvelope(t, r.Call(context.Background(), "stream.openCandidate", raw))
	elapsed := time.Since(start)
	if ok {
		t.Fatal("expected the open to fail once the silence deadline expired")
	}
	if code != "play_silence_exceeded" {
		t.Fatalf("code = %q, want play_silence_exceeded", code)
	}
	if elapsed > 3*plan.MaxSilence {
		t.Fatalf("open took %s, want it bounded by %s", elapsed, plan.MaxSilence)
	}
}

func TestM63OpenBoundedForLegacyClient(t *testing.T) {
	r, _, clean := startM38Router(t)
	defer clean()
	plan := sourceBudgetPlan{
		TrackTotal:     500 * time.Millisecond,
		TrackExternal:  100 * time.Millisecond,
		MaxSilence:     300 * time.Millisecond,
		YouTubeReserve: 50 * time.Millisecond,
	}
	r.budgetOverride = &plan
	r.resolver.SetExternalBridge(&m63BlockingTorrentBridge{})

	// No deadline_ms: the handler still applies the derived ceiling.
	raw, _ := json.Marshal(m63TorrentCandidate())
	start := time.Now()
	ok, _, code := m63OpenEnvelope(t, r.Call(context.Background(), "stream.openCandidate", raw))
	if ok || code != "play_silence_exceeded" {
		t.Fatalf("legacy open: ok=%v code=%q, want a bounded failure", ok, code)
	}
	if elapsed := time.Since(start); elapsed > 3*plan.MaxSilence {
		t.Fatalf("legacy open took %s, want it bounded by %s", elapsed, plan.MaxSilence)
	}
}

func TestM63SingleExternalSearchActionNoDuplicate(t *testing.T) {
	r, _ := startM35Router(t)
	plan := sourceBudgetPlan{
		TrackTotal:     2 * time.Second,
		TrackExternal:  500 * time.Millisecond,
		MaxSilence:     3 * time.Second,
		YouTubeReserve: 500 * time.Millisecond,
	}
	r.budgetOverride = &plan
	gate := make(chan struct{})
	provider := &m63AppProvider{gate: gate}
	r.resolver.RegisterExternalResolver(provider)

	payload := map[string]any{
		"track": map[string]any{
			"recording_mbid": "rec-m63-dedupe",
			"title":          "Nightcall",
			"artist_name":    "Kavinsky",
			"album_title":    "OutRun",
		},
		"include_external": true,
		"resolve_token":    "pass-1",
	}
	raw, _ := json.Marshal(payload)

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		_ = r.Call(context.Background(), "stream.resolve", raw)
	}()
	m63WaitFor(t, func() bool { return provider.calls.Load() == 1 })

	ok, data, _ := m35MethodCall(r, "stream.resolve", payload)
	if !ok {
		t.Fatalf("dedupe reply failed: %+v", data)
	}
	if data["deduped"] != true {
		t.Fatalf("second identical pass was not deduped: %+v", data)
	}
	close(gate)
	<-firstDone
	if got := provider.calls.Load(); got != 1 {
		t.Fatalf("provider calls = %d, want exactly 1 (no duplicate network work)", got)
	}
}

func m63WaitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met within 3s")
}

// UI M63 fix: a stale client deadline (from an earlier play attempt) must not be
// forwarded as a 1 s open. The server ignores values below the floor and derives
// the full silence budget; a usable remainder still shortens the window.
func TestM63StaleClientDeadlineIsIgnored(t *testing.T) {
	plan := normalizeSourceBudgetPlan(sourceBudgetPlan{TrackTotal: 10 * time.Second})
	full := silenceBudget(plan)

	stale := time.Until(silenceDeadline(plan, 1000))
	if stale < full-500*time.Millisecond {
		t.Fatalf("1 s client deadline was honored: got %v, want ~%v", stale, full)
	}
	usable := time.Until(silenceDeadline(plan, 5000))
	if usable > 6*time.Second {
		t.Fatalf("5 s client deadline was not honored: got %v", usable)
	}
}

// UI playback fix: the first interactive resolve of a session gets a wider
// window (cold yt-dlp probe, empty caches, CPU contention) but never exceeds
// the configured caps.
func TestM63ColdStartGraceWidensFirstResolve(t *testing.T) {
	plan := deriveSourceBudgetPlan(45*time.Second, 10*time.Second)
	grace := coldStartGrace(plan)
	if grace.TrackTotal <= plan.TrackTotal || grace.TrackExternal <= plan.TrackExternal || grace.MaxSilence <= plan.MaxSilence {
		t.Fatalf("cold grace did not widen: before=%+v after=%+v", plan, grace)
	}
	if grace.TrackTotal > 30*time.Second || grace.TrackExternal > trackExternalMaxConfigured || grace.MaxSilence > playSilenceCap {
		t.Fatalf("cold grace exceeded caps: %+v", grace)
	}
	huge := sourceBudgetPlan{TrackTotal: 60 * time.Second, TrackExternal: 40 * time.Second, MaxSilence: 60 * time.Second}
	capped := coldStartGrace(huge)
	if capped.TrackTotal != 30*time.Second || capped.TrackExternal != trackExternalMaxConfigured || capped.MaxSilence != playSilenceCap {
		t.Fatalf("cold grace caps = %+v", capped)
	}
}
