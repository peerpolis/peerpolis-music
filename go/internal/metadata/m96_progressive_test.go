package metadata

import (
	"context"
	"errors"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestM96ArtworkNegativeCacheAndLookupCached(t *testing.T) {
	t.Parallel()

	pngBytes := makeSyntheticPNG(t, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var okHits, missHits, goneHits atomic.Int32
	var flakyCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			okHits.Add(1)
			_, _ = w.Write(pngBytes)
		case "/missing.jpg":
			missHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/gone.jpg":
			goneHits.Add(1)
			w.WriteHeader(http.StatusGone)
		case "/flaky.jpg":
			if flakyCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "art.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	metaCache := library.NewMetadataCache(db)

	client := NewRateLimitedHTTPClient("0.96.0-test", srv.Client())
	client.SetRetryPolicy(0, time.Millisecond)
	cache := NewArtworkCache(t.TempDir(), client).WithNegativeCache(metaCache)

	// LookupCached before download makes zero HTTP calls and reports a miss.
	if _, _, ok := cache.LookupCached(srv.URL + "/ok.png"); ok {
		t.Fatal("LookupCached unexpectedly hit before download")
	}
	if okHits.Load() != 0 {
		t.Fatalf("LookupCached made HTTP calls: %d", okHits.Load())
	}

	localPath, accent, err := cache.Ensure(context.Background(), srv.URL+"/ok.png")
	if err != nil || localPath == "" || accent == DefaultAccentHex {
		t.Fatalf("Ensure(ok) = %q, %q, %v", localPath, accent, err)
	}
	cachedPath, cachedAccent, ok := cache.LookupCached(srv.URL + "/ok.png")
	if !ok || cachedPath != localPath || cachedAccent != accent {
		t.Fatalf("LookupCached = %q, %q, %v", cachedPath, cachedAccent, ok)
	}
	if okHits.Load() != 1 {
		t.Fatalf("LookupCached triggered HTTP: hits=%d", okHits.Load())
	}

	// 404 is negative-cached in memory and persisted for 24 h.
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/missing.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("first 404 Ensure err = %v", err)
	}
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/missing.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("second 404 Ensure err = %v", err)
	}
	if missHits.Load() != 1 {
		t.Fatalf("404 was not negative-cached in memory: hits=%d", missHits.Load())
	}
	// A fresh in-memory cache sharing SQLite should also skip the network.
	freshDir := t.TempDir()
	cache2 := NewArtworkCache(freshDir, client).WithNegativeCache(metaCache)
	if _, _, err := cache2.Ensure(context.Background(), srv.URL+"/missing.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("persisted 404 Ensure err = %v", err)
	}
	if missHits.Load() != 1 {
		t.Fatalf("persisted 404 negative cache did not skip HTTP: hits=%d", missHits.Load())
	}

	// 410 is also negative-cached.
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/gone.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("410 Ensure err = %v", err)
	}
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/gone.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("second 410 Ensure err = %v", err)
	}
	if goneHits.Load() != 1 {
		t.Fatalf("410 was not negative-cached: hits=%d", goneHits.Load())
	}

	// Transient 503 is never negative-cached; the next call retries and succeeds.
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/flaky.jpg"); err == nil {
		t.Fatal("expected transient 503 Ensure to fail")
	}
	if path, _, err := cache.Ensure(context.Background(), srv.URL+"/flaky.jpg"); err != nil || path == "" {
		t.Fatalf("retry after transient 503 failed: path=%q err=%v", path, err)
	}
	if flakyCalls.Load() != 2 {
		t.Fatalf("transient 503 retry calls = %d, want 2", flakyCalls.Load())
	}

	// Clear resets the in-memory negative cache (a fresh 404 attempt hits HTTP again).
	if _, err := cache.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	beforeClearHits := missHits.Load()
	// SQLite still holds the persisted negative entry, so clear SQLite too.
	if _, err := metaCache.Clear(context.Background(), ""); err != nil {
		t.Fatalf("metaCache.Clear failed: %v", err)
	}
	if _, _, err := cache.Ensure(context.Background(), srv.URL+"/missing.jpg"); !errors.Is(err, ErrArtworkNotFound) {
		t.Fatalf("post-clear 404 Ensure err = %v", err)
	}
	if missHits.Load() != beforeClearHits+1 {
		t.Fatalf("expected a fresh HTTP attempt after clearing caches: before=%d after=%d", beforeClearHits, missHits.Load())
	}
}

func TestM96ParallelEnrichersAndDeezerPortraitMatch(t *testing.T) {
	t.Parallel()

	pngBytes := makeSyntheticPNG(t, color.RGBA{R: 200, G: 40, B: 120, A: 255})
	var (
		mu             sync.Mutex
		deezerCalls    int
		portraitHits   atomic.Int32
		wrongHits      atomic.Int32
		seenLimitThree bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/tadb/key/artist-mb.php":
			time.Sleep(120 * time.Millisecond)
			_, _ = w.Write([]byte(`{"artists":[{"strBiographyEN":"TADB bio","strArtistThumb":"http://` + r.Host + `/img/tadb-avatar.png","strArtistFanart":"http://` + r.Host + `/img/tadb-banner.png"}]}`))
		case r.URL.Path == "/fanart/art-1":
			time.Sleep(120 * time.Millisecond)
			_, _ = w.Write([]byte(`{"artistthumb":[{"url":"http://example.invalid/fanart-avatar.png"}]}`))
		case r.URL.Path == "/lastfm/":
			time.Sleep(120 * time.Millisecond)
			_, _ = w.Write([]byte(`{"artist":{"name":"Daft Punk","bio":{"summary":"LastFM bio"},"similar":{"artist":[{"name":"Air","mbid":"art-air"}]}}}`))
		case r.URL.Path == "/deezer/search/artist":
			mu.Lock()
			deezerCalls++
			if r.URL.Query().Get("limit") == "3" {
				seenLimitThree = true
			}
			mu.Unlock()
			q := r.URL.Query().Get("q")
			switch strings.ToLower(q) {
			case "daft punk":
				_, _ = w.Write([]byte(`{"data":[
					{"id":1,"name":"Daft Punk Tribute","picture_big":"http://` + r.Host + `/img/wrong.png"},
					{"id":2,"name":"Daft Punk","picture_big":"http://` + r.Host + `/img/daft.png"}
				]}`))
			case "air":
				_, _ = w.Write([]byte(`{"data":[
					{"id":3,"name":"Air Tribute","picture_big":"http://` + r.Host + `/img/wrong.png"},
					{"id":4,"name":"Air","picture_big":"http://` + r.Host + `/img/air.png"}
				]}`))
			default:
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case r.URL.Path == "/img/daft.png", r.URL.Path == "/img/air.png", r.URL.Path == "/img/tadb-avatar.png", r.URL.Path == "/img/tadb-banner.png":
			portraitHits.Add(1)
			_, _ = w.Write(pngBytes)
		case r.URL.Path == "/img/wrong.png":
			wrongHits.Add(1)
			_, _ = w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "enr.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	metaCache := library.NewMetadataCache(db)
	httpClient := NewRateLimitedHTTPClient("0.96.0-test", srv.Client())
	endpoints := Endpoints{
		TheAudioDB: srv.URL + "/tadb",
		FanartTV:   srv.URL + "/fanart",
		LastFM:     srv.URL + "/lastfm",
		Deezer:     srv.URL + "/deezer",
	}
	suite := NewEnricherSuite(endpoints, httpClient, metaCache)

	settings := config.DefaultSettings().Metadata
	settings.TheAudioDBEnabled = true
	settings.TheAudioDBAPIKey = "key"
	settings.FanartTVEnabled = true
	settings.FanartTVAPIKey = "key"
	settings.LastFMEnabled = true
	settings.LastFMAPIKey = "key"
	settings.DeezerEnabled = true

	// Parallel EnrichArtist should finish close to the slowest provider (4*120ms sequential).
	// Note: test server paths are prefixed by their endpoint base paths.
	start := time.Now()
	enr := suite.EnrichArtist(context.Background(), settings, "art-1", "Daft Punk")
	elapsed := time.Since(start)
	if elapsed > 450*time.Millisecond {
		t.Fatalf("EnrichArtist ran sequentially: elapsed=%v", elapsed)
	}
	if enr.Bio != "TADB bio" || !strings.Contains(enr.BannerURL, "/img/tadb-banner.png") || !strings.Contains(enr.AvatarURL, "/img/tadb-avatar.png") {
		t.Fatalf("unexpected deterministic merge: %+v", enr)
	}
	if len(enr.SimilarArtists) != 1 || enr.SimilarArtists[0].MBID != "art-air" {
		t.Fatalf("unexpected similar artists: %+v", enr.SimilarArtists)
	}

	// Exact-name match picks the real Deezer artist, never the homonym.
	avatarURL, err := suite.ResolveArtistPortraitURL(context.Background(), settings, "art-air", "Air")
	if err != nil {
		t.Fatalf("ResolveArtistPortraitURL: %v", err)
	}
	if !strings.Contains(avatarURL, "/img/air.png") {
		t.Fatalf("ResolveArtistPortraitURL picked %q, want /img/air.png", avatarURL)
	}
	if wrongHits.Load() != 0 {
		t.Fatalf("homonym portrait was accepted: wrongHits=%d", wrongHits.Load())
	}
	mu.Lock()
	gotLimit3 := seenLimitThree
	mu.Unlock()
	if !gotLimit3 {
		t.Fatal("Deezer portrait search did not use limit=3")
	}

	// Cache-only lookup returns the stored URL without an HTTP request.
	mu.Lock()
	beforeCachedLookup := deezerCalls
	mu.Unlock()
	cachedURL := suite.LookupCachedArtistPortraitURL(context.Background(), settings, "art-air", "Air")
	if !strings.Contains(cachedURL, "/img/air.png") {
		t.Fatalf("LookupCachedArtistPortraitURL = %q", cachedURL)
	}
	mu.Lock()
	afterCachedLookup := deezerCalls
	mu.Unlock()
	if afterCachedLookup != beforeCachedLookup {
		t.Fatalf("LookupCachedArtistPortraitURL made HTTP calls: %d -> %d", beforeCachedLookup, afterCachedLookup)
	}

	// Opting out of Deezer makes zero Deezer HTTP calls.
	disabled := settings
	disabled.DeezerEnabled = false
	disabled.TheAudioDBEnabled = false
	disabled.FanartTVEnabled = false
	mu.Lock()
	beforeDisabled := deezerCalls
	mu.Unlock()
	url, err := suite.ResolveArtistPortraitURL(context.Background(), disabled, "art-new", "Brand New Artist")
	if err != nil || url != "" {
		t.Fatalf("disabled ResolveArtistPortraitURL = %q, %v", url, err)
	}
	mu.Lock()
	afterDisabled := deezerCalls
	mu.Unlock()
	if afterDisabled != beforeDisabled {
		t.Fatalf("disabled Deezer made HTTP calls: %d -> %d", beforeDisabled, afterDisabled)
	}
}
