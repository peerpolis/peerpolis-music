package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestEnrichersNoopWhenDisabledAndEnrichWhenEnabled(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch {
		case r.URL.Path == "/tadb/test-tadb-key/artist-mb.php":
			_, _ = w.Write([]byte(`{
				"artists": [{
					"strBiographyEN": "Iconic French duo.",
					"strArtistThumb": "http://example.local/tadb-avatar.jpg",
					"strArtistFanart": "http://example.local/tadb-banner.jpg"
				}]
			}`))
		case r.URL.Path == "/fanart/art-1":
			_, _ = w.Write([]byte(`{
				"artistbackground": [{"url": "http://example.local/fanart-banner.jpg"}],
				"artistthumb": [{"url": "http://example.local/fanart-avatar.jpg"}]
			}`))
		case r.URL.Path == "/lastfm/":
			_, _ = w.Write([]byte(`{
				"artist": {
					"name": "Daft Punk",
					"bio": {"summary": "French duo <a href=\"https://last.fm\">Read more</a>"},
					"similar": {"artist": [{"name": "Air", "mbid": "art-air"}]}
				}
			}`))
		case r.URL.Path == "/deezer/search/artist":
			_, _ = w.Write([]byte(`{
				"data": [{"id": 27, "name": "Daft Punk", "picture_big": "http://example.local/deezer-dp.jpg"}]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "enrich.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	endpoints := Endpoints{
		TheAudioDB: srv.URL + "/tadb",
		FanartTV:   srv.URL + "/fanart",
		LastFM:     srv.URL + "/lastfm",
		Deezer:     srv.URL + "/deezer",
	}
	suite := NewEnricherSuite(endpoints, NewRateLimitedHTTPClient("0.3.0-test", srv.Client()), library.NewMetadataCache(db))

	// Disabled settings -> strictly zero HTTP calls (UI M94: Deezer defaults on,
	// so explicitly model the user opting every provider out).
	disabledSettings := config.DefaultSettings().Metadata
	disabledSettings.DeezerEnabled = false
	empty := suite.EnrichArtist(context.Background(), disabledSettings, "art-1", "Daft Punk")
	if empty.Bio != "" || empty.AvatarURL != "" || empty.BannerURL != "" || len(empty.SimilarArtists) != 0 {
		t.Fatalf("expected empty enrichment when disabled, got %+v", empty)
	}
	if _, err := suite.QuickSearchDeezer(context.Background(), disabledSettings, "Daft Punk", 5); err != nil {
		t.Fatalf("disabled QuickSearchDeezer failed: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests when enrichers disabled, got %d", hits.Load())
	}

	// Enabled settings with keys -> merges bio, banner, avatar, and similar artists
	enabledSettings := disabledSettings
	enabledSettings.TheAudioDBEnabled = true
	enabledSettings.TheAudioDBAPIKey = "test-tadb-key"
	enabledSettings.FanartTVEnabled = true
	enabledSettings.FanartTVAPIKey = "test-fanart-key"
	enabledSettings.LastFMEnabled = true
	enabledSettings.LastFMAPIKey = "test-lastfm-key"
	enabledSettings.DeezerEnabled = true

	enriched := suite.EnrichArtist(context.Background(), enabledSettings, "art-1", "Daft Punk")
	if enriched.Bio != "Iconic French duo." {
		t.Fatalf("Bio = %q, want TheAudioDB bio", enriched.Bio)
	}
	if enriched.BannerURL != "http://example.local/tadb-banner.jpg" {
		t.Fatalf("BannerURL = %q", enriched.BannerURL)
	}
	if enriched.AvatarURL != "http://example.local/tadb-avatar.jpg" {
		t.Fatalf("AvatarURL = %q", enriched.AvatarURL)
	}
	if len(enriched.SimilarArtists) != 1 || enriched.SimilarArtists[0].MBID != "art-air" {
		t.Fatalf("unexpected Last.fm similar artists: %+v", enriched.SimilarArtists)
	}

	// Deezer quick search returns portrait URLs when enabled
	dz, err := suite.QuickSearchDeezer(context.Background(), enabledSettings, "Daft Punk", 5)
	if err != nil {
		t.Fatalf("QuickSearchDeezer failed: %v", err)
	}
	if dz.ArtistPortraits["daft punk"] != "http://example.local/deezer-dp.jpg" {
		t.Fatalf("unexpected deezer portraits: %+v", dz.ArtistPortraits)
	}
}
