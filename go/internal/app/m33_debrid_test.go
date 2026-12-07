package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 33 app-level tests: the post-render availability check.

type m33Event struct {
	typ     string
	payload string
}

type m33Router struct {
	router *Router
	base   string
	events chan m33Event
	clean  func()
}

func startM33Router(t *testing.T) *m33Router {
	t.Helper()
	base := t.TempDir()
	events := make(chan m33Event, 256)
	r := NewRouter(Config{
		LogLevel: "error", ConfigDir: base + "/config", CacheDir: base + "/cache", DisableDaemon: true,
	}, func(eventType, payload string) {
		select {
		case events <- m33Event{typ: eventType, payload: payload}:
		default:
		}
	})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	return &m33Router{router: r, base: base, events: events, clean: func() { r.Stop() }}
}

func (h *m33Router) call(t *testing.T, method string, payload any) (map[string]any, string) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	env := h.router.Call(context.Background(), method, raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(env, &out); err != nil {
		t.Fatalf("%s: decode: %v (%s)", method, err, string(env))
	}
	return out.Data, out.Code
}

func (h *m33Router) saveProvider(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	data, code := h.call(t, "debrid.providers.save", map[string]any{
		"kind": "generic", "name": "Fake", "base_url": srv.URL, "token": "test-token",
	})
	if code != "" {
		t.Fatalf("save provider: %s", code)
	}
	provider, _ := data["provider"].(map[string]any)
	id, _ := provider["id"].(string)
	if id == "" {
		t.Fatalf("provider id missing: %+v", data)
	}
	return id
}

func m33Track() metadata.TrackMeta {
	return metadata.TrackMeta{
		RecordingMBID: "rec-m33", Title: "One", ArtistName: "Artist",
		AlbumTitle: "Album", TrackNumber: 1, DurationMS: 180000,
	}
}

func m33AlbumKey() string {
	track := m33Track()
	return albumKeyFor("alb-m33", track.ArtistName, track.AlbumTitle)
}

func m33ExternalSource(hash string) resolvers.AlbumSource {
	return resolvers.AlbumSource{
		SourceID: "src_ext", SourceKey: "external:hash:" + hash, Tier: resolvers.TierExternal,
		AvailabilityTier: metadata.AvailabilityExternal, Visibility: "PUBLIC_OPEN",
		ReleaseTitle: "Album [FLAC]", InfoHash: hash, Codec: "FLAC", Quality: "lossless",
		SizeBytes: 1000, MatchedTracks: 1, TotalTracks: 1, Percent: 100,
		CoverageComplete: true, Downloadable: true,
		TrackCandidates: map[string]resolvers.StreamCandidate{},
	}
}

func (h *m33Router) seed(t *testing.T, sources ...resolvers.AlbumSource) {
	t.Helper()
	res := resolvers.AlbumSourcesResult{Sources: sources, Complete: true, TierMix: map[string]int{"4": len(sources)}}
	h.router.sourceSessions.PutCached(albumSourcesResultCacheKey(m33AlbumKey(), true, 1), res)
}

func (h *m33Router) resolve(t *testing.T, token string, force bool) map[string]any {
	t.Helper()
	data, code := h.call(t, "album.sources.resolve", map[string]any{
		"album_mbid": "alb-m33", "album_title": "Album", "artist_name": "Artist",
		"client_token": token, "include_external": true, "force_refresh": force,
		"tracks": []map[string]any{{
			"recording_mbid": "rec-m33", "title": "One", "artist_name": "Artist",
			"album_title": "Album", "duration_ms": 180000,
		}},
	})
	if code != "" {
		t.Fatalf("resolve: %s", code)
	}
	return data
}

func m33FirstSource(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	list, _ := data["sources"].([]any)
	if len(list) == 0 {
		t.Fatalf("no sources in response: %+v", data)
	}
	src, _ := list[0].(map[string]any)
	if src == nil {
		t.Fatalf("source is not an object: %+v", list[0])
	}
	return src
}

func m33WaitDebridEvent(t *testing.T, h *m33Router, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev := <-h.events:
			if ev.typ != "album.sources.progress" {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(ev.payload), &payload); err != nil {
				continue
			}
			if payload["phase"] == "debrid" {
				return payload
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a debrid progress event")
			return nil
		}
	}
}

func m33NoDebridEvent(t *testing.T, h *m33Router, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case ev := <-h.events:
			if ev.typ != "album.sources.progress" {
				continue
			}
			var payload map[string]any
			_ = json.Unmarshal([]byte(ev.payload), &payload)
			if payload["phase"] == "debrid" {
				t.Fatalf("unexpected debrid event: %s", ev.payload)
			}
		case <-deadline:
			return
		}
	}
}

func TestAlbumSourcesDebridStatusArrivesAfterRows(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	hash := strings.Repeat("a", 40)
	release := make(chan struct{})
	var releaseOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/availability" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		<-release
		hashes := strings.Split(r.URL.Query().Get("hashes"), ",")
		results := map[string]any{}
		for _, hh := range hashes {
			results[hh] = map[string]any{
				"cached": true,
				"files":  []map[string]any{{"index": 0, "path": "01 - One.flac", "size": 1000}},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer func() {
		releaseOnce.Do(func() { close(release) })
		srv.Close()
	}()
	h.saveProvider(t, srv)
	h.seed(t, m33ExternalSource(hash))

	started := time.Now()
	data := h.resolve(t, "t1", false)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("resolve blocked on availability: %s", elapsed)
	}
	src := m33FirstSource(t, data)
	if got, _ := src["debrid_status"].(string); got != resolvers.DebridStatusChecking {
		t.Fatalf("initial debrid status = %q, want checking (row: %+v)", got, src)
	}
	if src["downloadable"] != true {
		t.Fatalf("checking row should stay downloadable: %+v", src)
	}
	check, _ := data["debrid_check"].(map[string]any)
	if check == nil || check["scheduled"] != true || check["hashes"] != float64(1) {
		t.Fatalf("debrid_check = %+v", data["debrid_check"])
	}
	m33NoDebridEvent(t, h, 150*time.Millisecond)

	releaseOnce.Do(func() { close(release) })
	payload := m33WaitDebridEvent(t, h, 3*time.Second)
	rows, _ := payload["sources"].([]any)
	if len(rows) != 1 {
		t.Fatalf("debrid event rows = %d (%s)", len(rows), payload)
	}
	row, _ := rows[0].(map[string]any)
	if got, _ := row["debrid_status"].(string); got != resolvers.DebridStatusCached {
		t.Fatalf("terminal debrid status = %q (row: %+v)", got, row)
	}
	if got, _ := row["debrid_state_source"].(string); got != "provider" {
		t.Fatalf("state source = %q", got)
	}
	if got, _ := row["debrid_provider_name"].(string); got != "Fake" {
		t.Fatalf("provider name = %q", got)
	}
	if ts, _ := row["debrid_checked_at_unix_ms"].(float64); ts <= 0 {
		t.Fatalf("checked_at missing: %+v", row)
	}
	if row["downloadable"] != true || row["requires_debrid_cache"] == true {
		t.Fatalf("cached row download flags: %+v", row)
	}
}

func TestAlbumSourcesDebridTimeoutIsUnknown(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/availability" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	h.saveProvider(t, srv)
	h.seed(t, m33ExternalSource(strings.Repeat("b", 40)))

	data := h.resolve(t, "t2", false)
	if got, _ := m33FirstSource(t, data)["debrid_status"].(string); got != resolvers.DebridStatusChecking {
		t.Fatalf("initial status = %q", got)
	}
	payload := m33WaitDebridEvent(t, h, 4*time.Second)
	rows, _ := payload["sources"].([]any)
	if len(rows) == 0 {
		t.Fatalf("no terminal rows: %s", payload)
	}
	row, _ := rows[0].(map[string]any)
	if got, _ := row["debrid_status"].(string); got != resolvers.DebridStatusUnknown {
		t.Fatalf("timeout status = %q (row: %+v)", got, row)
	}
	if row["downloadable"] != true {
		t.Fatalf("unknown row must stay downloadable: %+v", row)
	}
	if row["requires_debrid_cache"] == true {
		t.Fatalf("unknown must not require cache: %+v", row)
	}
}

func TestAlbumSourcesDebridNegativeRequiresEveryProvider(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	// One provider answers a definitive negative: not_cached.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/availability" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		results := map[string]any{}
		for _, hh := range strings.Split(r.URL.Query().Get("hashes"), ",") {
			if hh == "" {
				continue
			}
			results[hh] = map[string]any{"cached": false}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer srv.Close()
	h.saveProvider(t, srv)
	h.seed(t, m33ExternalSource(strings.Repeat("c", 40)))

	h.resolve(t, "t3", false)
	payload := m33WaitDebridEvent(t, h, 4*time.Second)
	rows, _ := payload["sources"].([]any)
	row, _ := rows[0].(map[string]any)
	if got, _ := row["debrid_status"].(string); got != resolvers.DebridStatusNotCached {
		t.Fatalf("status = %q (row: %+v)", got, row)
	}
	if row["downloadable"] != false || row["requires_debrid_cache"] != true {
		t.Fatalf("not_cached flags: %+v", row)
	}
	if reason, _ := row["download_disabled_reason"].(string); reason == "" {
		t.Fatalf("not_cached reason missing: %+v", row)
	}
}

func TestAlbumSourcesDebridMappingSkipsProvider(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/availability" {
			atomic.AddInt32(&calls, 1)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	providerID := h.saveProvider(t, srv)

	hash := strings.Repeat("d", 40)
	track := m33Track()
	mapping, err := h.router.debridContentStore.UpsertFromDownload(context.Background(), library.DebridContentMappingInput{
		AlbumKey: m33AlbumKey(), AlbumMBID: "alb-m33", AlbumTitle: "Album", ArtistName: "Artist",
		ProviderID: providerID, InfoHash: hash,
		Files: []library.DebridContentFile{{
			TrackKey: library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title),
			Title:    track.Title, FileIndex: 0, FilePath: "01 - One.flac", SizeBytes: 1000,
			State: library.DebridContentFileMatched,
		}},
	})
	if err != nil {
		t.Fatalf("upsert mapping: %v", err)
	}
	if err := h.router.debridContentStore.SetState(context.Background(), mapping.MapID, library.DebridContentCached, "", time.Now().UTC().Unix()); err != nil {
		t.Fatalf("mark mapping cached: %v", err)
	}
	// Only the synthetic mapping source exists; the scan found nothing.
	h.seed(t)

	data := h.resolve(t, "t4", false)
	src := m33FirstSource(t, data)
	if got, _ := src["debrid_status"].(string); got != resolvers.DebridStatusCached {
		t.Fatalf("mapping status = %q (row: %+v)", got, src)
	}
	if got, _ := src["debrid_state_source"].(string); got != "mapping" {
		t.Fatalf("mapping provenance = %q", got)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("mapping short-circuit called the provider %d times", got)
	}
	if data["debrid_check"] != nil {
		t.Fatalf("no check should be scheduled for a fresh mapping: %+v", data["debrid_check"])
	}
}

func TestAlbumSourcesDebridCheckStopsOnCancel(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	release := make(chan struct{})
	var releaseOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/availability" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		releaseOnce.Do(func() { close(release) })
		srv.Close()
	}()
	h.saveProvider(t, srv)
	h.seed(t, m33ExternalSource(strings.Repeat("f", 40)))

	h.resolve(t, "t7", false)
	if _, code := h.call(t, "album.sources.cancel", map[string]any{
		"album_mbid": "alb-m33", "album_title": "Album", "artist_name": "Artist", "client_token": "t7",
	}); code != "" {
		t.Fatalf("cancel: %s", code)
	}
	releaseOnce.Do(func() { close(release) })
	m33NoDebridEvent(t, h, 500*time.Millisecond)
}

func TestAlbumSourcesDebridNoProviderIsUnavailable(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	h.seed(t, m33ExternalSource(strings.Repeat("1", 40)))
	data := h.resolve(t, "t8", false)
	src := m33FirstSource(t, data)
	if got, _ := src["debrid_status"].(string); got != resolvers.DebridStatusUnavailable {
		t.Fatalf("status = %q (row: %+v)", got, src)
	}
	if got, _ := src["debrid_check_reason"].(string); got != "no_provider" {
		t.Fatalf("reason = %q", got)
	}
	if data["debrid_check"] != nil {
		t.Fatalf("no check should be scheduled: %+v", data["debrid_check"])
	}
}

func TestAlbumSourcesDebridV2OnlyIsUnavailable(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	h.saveProvider(t, srv)

	srcIn := m33ExternalSource("")
	srcIn.InfoHash = ""
	srcIn.InfoHashV2 = strings.Repeat("2", 64)
	h.seed(t, srcIn)
	data := h.resolve(t, "t9", false)
	src := m33FirstSource(t, data)
	if got, _ := src["debrid_status"].(string); got != resolvers.DebridStatusUnavailable {
		t.Fatalf("status = %q (row: %+v)", got, src)
	}
	if got, _ := src["debrid_check_reason"].(string); got != "v2_only" {
		t.Fatalf("reason = %q", got)
	}
}
