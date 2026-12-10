package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 60.1: cold inspection rate is observable through the existing
// client telemetry surface, and a persisted hit survives a router restart.

type m601AppProvider struct {
	hash string
}

func (p *m601AppProvider) ID() string    { return "m601-app" }
func (p *m601AppProvider) Kind() string  { return resolvers.ProviderKindTorznab }
func (p *m601AppProvider) Name() string  { return "M60.1 App" }
func (p *m601AppProvider) Priority() int { return 1 }

func (p *m601AppProvider) Resolve(_ context.Context, track metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return []resolvers.StreamCandidate{{
		CandidateID:  "m601-" + track.RecordingMBID,
		Tier:         resolvers.TierExternal,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     p.hash,
		ProviderID:   "m601-app",
		ProviderName: "M60.1 App",
		ReleaseTitle: "M60.1 Album",
		FileName:     track.Title + ".flac",
		Seeders:      10,
		Codec:        "FLAC",
	}}, nil
}

type m601AppBridge struct {
	mu    sync.Mutex
	calls int
	block bool
}

func (b *m601AppBridge) SupportsExternalStreams() bool { return true }

func (b *m601AppBridge) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.mu.Lock()
	b.calls++
	block := b.block
	b.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	files := []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "01 M60.1 Track.flac", SizeBytes: 1000},
		{FileIndex: 1, Path: "02 M60.1 Track Two.flac", SizeBytes: 1000},
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "M60.1 Album",
		Files:          files,
		TotalFileCount: 2,
		AudioFileCount: 2,
	}, nil
}

func (b *m601AppBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func (b *m601AppBridge) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func startM601AppRouter(t *testing.T, base string) *Router {
	t.Helper()
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
	}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	return r
}

func m601AppPayload(token string, force bool) map[string]any {
	tracks := []map[string]any{
		{"recording_mbid": "rec-m601-1", "title": "M60.1 Track", "artist_name": "M60.1 Artist", "album_title": "M60.1 Album"},
		{"recording_mbid": "rec-m601-2", "title": "M60.1 Track Two", "artist_name": "M60.1 Artist", "album_title": "M60.1 Album"},
	}
	return map[string]any{
		"album_mbid":       "alb-m601",
		"album_title":      "M60.1 Album",
		"artist_name":      "M60.1 Artist",
		"client_token":     token,
		"tracks":           tracks,
		"include_external": true,
		"force_refresh":    force,
	}
}

func m601InspectCache(t *testing.T, r *Router) map[string]any {
	t.Helper()
	ok, data, msg := m35MethodCall(r, "transfers.summary", nil)
	if !ok {
		t.Fatalf("transfers.summary: %s", msg)
	}
	stats, _ := data["inspect_cache"].(map[string]any)
	if stats == nil {
		t.Fatalf("transfers.summary has no inspect_cache: %+v", data)
	}
	return stats
}

func m601Stat(t *testing.T, stats map[string]any, key string) uint64 {
	t.Helper()
	value, ok := stats[key].(float64)
	if !ok {
		t.Fatalf("inspect_cache.%s missing: %+v", key, stats)
	}
	return uint64(value)
}

func TestM60_1ColdInspectionRateCounted(t *testing.T) {
	base := t.TempDir()
	hash := strings.Repeat("c", 40)

	firstBridge := &m601AppBridge{}
	r1 := startM601AppRouter(t, base)
	r1.resolver.RegisterExternalResolver(&m601AppProvider{hash: hash})
	r1.resolver.SetExternalBridge(firstBridge)
	ok, data, msg := m35MethodCall(r1, "album.sources.resolve", m601AppPayload("m601:first", false))
	if !ok {
		t.Fatalf("first album resolve: %s", msg)
	}
	if sources, _ := data["sources"].([]any); len(sources) == 0 {
		t.Fatalf("first resolve returned no sources: %+v", data)
	}
	if firstBridge.callCount() == 0 {
		t.Fatal("first resolve never inspected the torrent")
	}
	stats := m601InspectCache(t, r1)
	if got := m601Stat(t, stats, "cold_inspections"); got < 1 {
		t.Fatalf("cold_inspections = %d, want >= 1", got)
	}
	if got := m601Stat(t, stats, "persistent_hits"); got != 0 {
		t.Fatalf("persistent_hits = %d before a restart, want 0", got)
	}
	r1.Stop()

	// Restart: a new router with the same cache directory must serve the same
	// inspection from disk without calling the daemon bridge.
	secondBridge := &m601AppBridge{}
	r2 := startM601AppRouter(t, base)
	defer r2.Stop()
	r2.resolver.RegisterExternalResolver(&m601AppProvider{hash: hash})
	r2.resolver.SetExternalBridge(secondBridge)
	ok, data, msg = m35MethodCall(r2, "album.sources.resolve", m601AppPayload("m601:second", true))
	if !ok {
		t.Fatalf("second album resolve: %s", msg)
	}
	if sources, _ := data["sources"].([]any); len(sources) == 0 {
		t.Fatalf("second resolve returned no sources: %+v", data)
	}
	if secondBridge.callCount() != 0 {
		t.Fatalf("persisted hit called the daemon bridge %d times", secondBridge.callCount())
	}
	stats = m601InspectCache(t, r2)
	if got := m601Stat(t, stats, "persistent_hits"); got < 1 {
		t.Fatalf("persistent_hits = %d after restart, want >= 1", got)
	}
	if got := m601Stat(t, stats, "cold_inspections"); got != 0 {
		t.Fatalf("cold_inspections = %d after a full persisted hit, want 0", got)
	}

	// A slow inspection that hits the phase deadline increments over_budget and
	// still returns partial/ready rows (the M60 contract is untouched).
	slowBase := t.TempDir()
	slowBridge := &m601AppBridge{block: true}
	r3 := startM601AppRouter(t, slowBase)
	defer r3.Stop()
	r3.resolver.RegisterExternalResolver(&m601AppProvider{hash: strings.Repeat("d", 40)})
	r3.resolver.SetExternalBridge(slowBridge)
	plan := m60TestPlan()
	plan.AlbumTotal = 400 * time.Millisecond
	plan.AlbumProviderPhase = 100 * time.Millisecond
	plan.AlbumInspectCall = 40 * time.Millisecond
	r3.budgetOverride = &plan
	ok, data, msg = m35MethodCall(r3, "album.sources.resolve", m601AppPayload("m601:slow", true))
	if !ok {
		t.Fatalf("slow album resolve: %s", msg)
	}
	stats = m601InspectCache(t, r3)
	if got := m601Stat(t, stats, "over_budget") + m601Stat(t, stats, "skipped_for_budget"); got < 1 {
		t.Fatalf("over_budget/skipped_for_budget = %d, want >= 1: %+v", got, stats)
	}
}
