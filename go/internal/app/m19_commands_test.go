package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type m19Router struct {
	router *Router
	base   string
	clean  func()
}

func startM19Router(t *testing.T) *m19Router {
	t.Helper()
	base := t.TempDir()
	r := NewRouter(Config{
		LogLevel: "error", ConfigDir: filepath.Join(base, "config"),
		CacheDir: filepath.Join(base, "cache"), DisableDaemon: true,
	}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	return &m19Router{router: r, base: base, clean: func() { r.Stop() }}
}

func (h *m19Router) call(t *testing.T, method string, payload any) (bool, map[string]any, string, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	env := h.router.Call(context.Background(), method, raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(env, &out); err != nil {
		t.Fatalf("%s: decode envelope: %v (%s)", method, err, string(env))
	}
	return out.OK, out.Data, out.Error, out.Code
}

func saveM19GenericProvider(t *testing.T, h *m19Router, srv *httptest.Server) string {
	t.Helper()
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	ok, data, errText, _ := h.call(t, "debrid.providers.save", map[string]any{
		"kind": "generic", "name": "Fake", "base_url": srv.URL, "token": "test-token",
	})
	if !ok {
		t.Fatalf("save provider: %s", errText)
	}
	provider, _ := data["provider"].(map[string]any)
	id, _ := provider["id"].(string)
	if id == "" {
		t.Fatalf("provider id missing")
	}
	return id
}

func TestM19CloudSubmitIsDBOnlyAndDedupes(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count only provider submissions. The cloud manager's reconcile pass
		// legitimately lists remote torrents on its first tick; that is not a
		// submit and must not make this dedupe assertion timing-dependent.
		if r.Method == http.MethodPost && r.URL.Path == "/cloud/torrents" {
			atomic.AddInt32(&requests, 1)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)

	payload := map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("a", 40),
		"album_title": "Discovery", "artist_name": "Daft Punk",
		"tracks":    []map[string]any{{"title": "Track", "artist_name": "Daft Punk", "track_number": 1}},
		"cache_all": true,
	}
	ok, data, errText, _ := h.call(t, "debrid.cloud.submit", payload)
	if !ok {
		t.Fatalf("submit: %s", errText)
	}
	if atomic.LoadInt32(&requests) != 0 {
		t.Fatalf("submit must not perform provider HTTP (got %d)", requests)
	}
	if dedup, _ := data["deduplicated"].(bool); dedup {
		t.Fatalf("first submit must not be deduplicated")
	}
	ok, data, errText, _ = h.call(t, "debrid.cloud.submit", payload)
	if !ok {
		t.Fatalf("second submit: %s", errText)
	}
	if dedup, _ := data["deduplicated"].(bool); !dedup {
		t.Fatalf("second submit must be deduplicated")
	}
	if atomic.LoadInt32(&requests) != 0 {
		t.Fatalf("dedupe must not call the provider")
	}
}

func TestM19SubmitRejectsMagnetField(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
		"provider_id": providerID, "info_hash": strings.Repeat("b", 40),
		"magnet_uri": "magnet:?xt=urn:btih:" + strings.Repeat("b", 40),
	})
	if ok || code != "invalid_argument" {
		t.Fatalf("magnet_uri must be rejected, ok=%v code=%s", ok, code)
	}
}

func TestM19CloudSettingsClampAndPersist(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	ok, data, errText, _ := h.call(t, "debrid.cloud.settings", nil)
	if !ok {
		t.Fatalf("settings get: %s", errText)
	}
	if mode, _ := data["mode"].(string); mode != "manual" {
		t.Fatalf("default mode: %q", mode)
	}
	ok, data, errText, _ = h.call(t, "debrid.cloud.settings.set", map[string]any{
		"mode": "auto", "max_concurrent_jobs": 99, "per_provider_cap": 99,
	})
	if !ok {
		t.Fatalf("settings set: %s", errText)
	}
	if v, _ := data["max_concurrent_jobs"].(float64); int(v) != 8 {
		t.Fatalf("max jobs not clamped: %v", data["max_concurrent_jobs"])
	}
	if v, _ := data["per_provider_cap"].(float64); int(v) != 4 {
		t.Fatalf("per-provider cap not clamped: %v", data["per_provider_cap"])
	}
	if mode, _ := data["mode"].(string); mode != "auto" {
		t.Fatalf("mode: %q", mode)
	}
	if _, _, _, code := h.call(t, "debrid.cloud.settings.set", map[string]any{"mode": "sometimes"}); code != "invalid_argument" {
		t.Fatalf("unknown mode code: %q", code)
	}
}

func TestM19DiagnosticsDebridLocalWhenDaemonOffline(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)

	job, _, err := h.router.debridCloudStore.Create(context.Background(), library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("c", 40),
		AlbumTitle: "Discovery", Status: library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{{Index: 1, Path: "Album/01 - Track.flac", SizeBytes: 1000}},
		Tracklist:     []library.DebridCloudTrack{{Title: "Track", ArtistName: "Daft Punk", TrackNumber: 1}},
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	_ = job
	ok, data, errText, _ := h.call(t, "diagnostics.get", nil)
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	debrid, _ := data["debrid"].(map[string]any)
	if debrid == nil {
		t.Fatalf("debrid section missing offline")
	}
	if configured, _ := debrid["configured"].(bool); !configured {
		t.Fatalf("debrid.configured should be true")
	}
	cloud, _ := debrid["cloud"].(map[string]any)
	jobs, _ := cloud["jobs"].(map[string]any)
	if ready, _ := jobs["ready"].(float64); int(ready) != 1 {
		t.Fatalf("jobs.ready: %v", jobs)
	}
	reciprocity, _ := debrid["reciprocity"].(map[string]any)
	if stale, _ := reciprocity["stale"].(bool); !stale {
		t.Fatalf("reciprocity must be stale offline")
	}

	blob, _ := json.Marshal(data)
	if strings.Contains(string(blob), "test-token") || strings.Contains(string(blob), srv.URL) {
		t.Fatalf("diagnostics leaked a secret/URL")
	}
}

func TestM19DebridStatsAndCacheClear(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	if err := h.router.debridAvailability.Put(context.Background(), library.DebridAvailabilityRecord{
		ProviderID: providerID, InfoHash: strings.Repeat("d", 40), FileIndex: -1, Available: true,
		CheckedAt: 1, ExpiresAt: 2,
	}); err != nil {
		t.Fatalf("put availability: %v", err)
	}
	ok, stats, errText, _ := h.call(t, "debrid.stats", nil)
	if !ok {
		t.Fatalf("debrid.stats: %s", errText)
	}
	cache, _ := stats["cache"].(map[string]any)
	if entries, _ := cache["entries"].(float64); int(entries) != 1 {
		t.Fatalf("cache entries: %v", cache)
	}
	ok, cleared, errText, _ := h.call(t, "debrid.cache.clear", map[string]any{"provider_id": ""})
	if !ok {
		t.Fatalf("cache clear: %s", errText)
	}
	if n, _ := cleared["cleared_entries"].(float64); int(n) != 1 {
		t.Fatalf("cleared entries: %v", cleared)
	}
}

func TestM19TransfersCloseOffline(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	_, _, _, code := h.call(t, "transfers.close", map[string]any{"transfer_id": "debrid:x:1"})
	if code != "not_connected" {
		t.Fatalf("offline transfers.close code: %q", code)
	}
}

func TestM19MaybeAutoCacheRespectsMode(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Count only provider submissions. The cloud manager's reconcile pass
		// legitimately lists remote torrents on its first tick; that is not a
		// submit and must not make this dedupe assertion timing-dependent.
		if r.Method == http.MethodPost && r.URL.Path == "/cloud/torrents" {
			atomic.AddInt32(&requests, 1)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)

	// UI M58: auto-cache must scope the provider selection, so the candidate has to
	// identify its torrent file (the album set is used when the source is a
	// discography).
	fileIndex := int32(2)
	candidate := resolvers.StreamCandidate{
		CandidateID: "cand-m19", Tier: resolvers.TierExternal,
		InfoHash: strings.Repeat("e", 40), DebridProviderID: providerID,
		DebridStatus: resolvers.DebridStatusNotCached,
		FileIndex:    &fileIndex, FileName: "01 - Track.flac", SizeBytes: 1024,
	}
	track := metadata.TrackMeta{Title: "Track", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1}

	if _, ok := h.router.maybeAutoCache(context.Background(), candidate, track); ok {
		t.Fatalf("manual mode must not auto-cache")
	}
	if _, _, _, code := h.call(t, "debrid.cloud.settings.set", map[string]any{"mode": "auto"}); code != "" {
		t.Fatalf("set auto mode failed: %s", code)
	}
	jobID, ok := h.router.maybeAutoCache(context.Background(), candidate, track)
	if !ok || jobID == "" {
		t.Fatalf("auto mode should queue a job")
	}
	if _, err := h.router.debridCloud.Job(context.Background(), jobID); err != nil {
		t.Fatalf("job not persisted: %v", err)
	}
	if atomic.LoadInt32(&requests) != 0 {
		t.Fatalf("auto-cache must be DB-only at queue time")
	}
}
