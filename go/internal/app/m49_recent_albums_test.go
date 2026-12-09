package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func writeSolidPNG(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png %s: %v", path, err)
	}
}

func artworkCacheFilePath(artworkDir, rawURL, ext string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return filepath.Join(artworkDir, hex.EncodeToString(sum[:16])+ext)
}

func TestM49RecentAlbumsValidationEmptyAndEventEmission(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		events []capturedEvent
	)
	cfg := isolatedConfig(t, metadata.Endpoints{})
	cfg.OfflineMode = true
	router := NewRouter(cfg, func(eventType, payloadJSON string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, capturedEvent{eventType: eventType, payloadJSON: payloadJSON})
	})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// Empty history returns exact {"ok":true,"data":{"albums":[]}}.
	rawEmpty := router.Call(context.Background(), "library.history.recentAlbums", nil)
	if string(rawEmpty) != `{"ok":true,"data":{"albums":[]}}` {
		t.Fatalf("unexpected empty recentAlbums response: %s", string(rawEmpty))
	}

	// Rejects invalid JSON.
	rawInvalid := router.Call(context.Background(), "library.history.recentAlbums", []byte(`{"limit":"bad"}`))
	var errEnv Envelope
	if err := json.Unmarshal(rawInvalid, &errEnv); err != nil {
		t.Fatalf("unmarshal error envelope: %v (%s)", err, string(rawInvalid))
	}
	if errEnv.OK {
		t.Fatalf("expected error for invalid JSON, got %s", string(rawInvalid))
	}

	// library.history.record emits library.updated with section: "history".
	rawRec := router.Call(context.Background(), "library.history.record", []byte(`{
		"recording_mbid":"rec-ev-1",
		"title":"Event Track",
		"artist_name":"Event Artist",
		"album_mbid":"rg-ev-1",
		"album_title":"Event Album"
	}`))
	var recEnv Envelope
	if err := json.Unmarshal(rawRec, &recEnv); err != nil || !recEnv.OK {
		t.Fatalf("library.history.record failed: %s", string(rawRec))
	}

	mu.Lock()
	defer mu.Unlock()
	foundHistoryEvent := false
	for _, ev := range events {
		if ev.eventType != "library.updated" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal([]byte(ev.payloadJSON), &payload) == nil && payload["section"] == "history" {
			foundHistoryEvent = true
			break
		}
	}
	if !foundHistoryEvent {
		t.Fatalf("expected library.updated event with section=history, got %+v", events)
	}
}

func TestM49RecentAlbumsLocalEnrichmentZeroNetwork(t *testing.T) {
	t.Parallel()

	var networkHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		networkHits.Add(1)
		t.Errorf("unexpected outbound HTTP request: %s %s", r.Method, r.URL.String())
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	cfg := isolatedConfig(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		LRCLIB:          srv.URL + "/lrc",
		TheAudioDB:      srv.URL + "/tadb",
		FanartTV:        srv.URL + "/fanart",
		LastFM:          srv.URL + "/lastfm",
		Deezer:          srv.URL + "/deezer",
		AcoustID:        srv.URL + "/acoustid",
	})
	cfg.OfflineMode = true

	router := NewRouter(cfg, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	ctx := context.Background()
	now := time.Date(2026, 12, 8, 15, 0, 0, 0, time.UTC)
	router.libraryStore.WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	// 1. Saved album enrichment (cover_thumb_path, accent_hex, release_date, release_type, artist_mbid).
	savedCoverPath := filepath.Join(t.TempDir(), "saved-cover.png")
	writeSolidPNG(t, savedCoverPath, color.RGBA{R: 0x33, G: 0x99, B: 0xEE, A: 0xFF})
	if _, _, err := router.libraryStore.ToggleSavedAlbum(ctx, library.SavedAlbum{
		ReleaseGroupMBID: "rg-saved-1",
		Title:            "Discovery",
		ArtistMBID:       "art-daft",
		ArtistName:       "Daft Punk",
		ReleaseType:      "Album",
		ReleaseDate:      "2001-03-12",
		CoverThumbPath:   savedCoverPath,
		AccentHex:        "#2277CC",
	}); err != nil {
		t.Fatalf("ToggleSavedAlbum: %v", err)
	}

	// 2. Metadata cache + local disk artwork cache enrichment (no saved_albums row).
	metaCache := library.NewMetadataCache(router.db)
	rgPayload := `{
		"id":"rg-cached-2",
		"title":"Cached EP",
		"primary-type":"EP",
		"first-release-date":"2014-09-15",
		"artist-credit":[{"name":"Boards of Canada","artist":{"id":"art-boc","name":"Boards of Canada"}}],
		"releases":[{"id":"rel-cached-2","status":"Official","date":"2014-09-15"}]
	}`
	if err := metaCache.Set(ctx, library.CacheEntry{
		Key:         "mb:release-group:rg-cached-2",
		Provider:    "musicbrainz",
		EntityType:  "release_group",
		PayloadJSON: rgPayload,
	}, 0); err != nil {
		t.Fatalf("cache.Set release-group: %v", err)
	}

	caaURL := router.aggregator.MusicBrainzClient().CoverArtURL("release", "rel-cached-2", 500)
	cachedArtPath := artworkCacheFilePath(router.paths.ArtworkDir, caaURL, ".png")
	writeSolidPNG(t, cachedArtPath, color.RGBA{R: 0xE0, G: 0x55, B: 0x20, A: 0xFF})

	// Record plays with missing cover_path and missing artist_mbid.
	if _, err := router.libraryStore.RecordPlay(ctx, library.PlayHistoryEntry{
		LibraryTrack: library.LibraryTrack{
			RecordingMBID: "rec-saved-1",
			Title:         "One More Time",
			ArtistName:    "Daft Punk",
			AlbumMBID:     "rg-saved-1",
			AlbumTitle:    "Discovery",
		},
	}); err != nil {
		t.Fatalf("RecordPlay 1: %v", err)
	}
	if _, err := router.libraryStore.RecordPlay(ctx, library.PlayHistoryEntry{
		LibraryTrack: library.LibraryTrack{
			RecordingMBID: "rec-cached-2",
			Title:         "Reach for the Dead",
			ArtistName:    "",
			AlbumMBID:     "rg-cached-2",
			AlbumTitle:    "Cached EP",
		},
	}); err != nil {
		t.Fatalf("RecordPlay 2: %v", err)
	}

	raw := router.Call(ctx, "library.history.recentAlbums", []byte(`{"limit":10}`))
	var resp struct {
		OK   bool                 `json:"ok"`
		Data RecentAlbumsResponse `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || !resp.OK {
		t.Fatalf("library.history.recentAlbums failed: %s (err=%v)", string(raw), err)
	}
	if len(resp.Data.Albums) != 2 {
		t.Fatalf("expected 2 albums, got %d (%+v)", len(resp.Data.Albums), resp.Data.Albums)
	}

	// Newest first: Cached EP, then Discovery.
	ep := resp.Data.Albums[0]
	if ep.AlbumKey != "rg-cached-2" || ep.EntityType != "album" ||
		ep.CoverPath != cachedArtPath ||
		ep.ReleaseDate != "2014-09-15" || ep.ReleaseType != "EP" ||
		ep.ArtistMBID != "art-boc" || ep.ArtistName != "Boards of Canada" {
		t.Fatalf("unexpected metadata_cache+disk enriched album: %+v", ep)
	}
	if ep.AccentHex == "" || ep.AccentHex == metadata.DefaultAccentHex {
		t.Fatalf("expected extracted AccentHex from cached PNG, got %q", ep.AccentHex)
	}

	disc := resp.Data.Albums[1]
	if disc.AlbumKey != "rg-saved-1" || disc.EntityType != "album" ||
		disc.CoverPath != savedCoverPath || disc.AccentHex != "#2277CC" ||
		disc.ReleaseDate != "2001-03-12" || disc.ReleaseType != "Album" ||
		disc.ArtistMBID != "art-daft" {
		t.Fatalf("unexpected saved_albums enriched album: %+v", disc)
	}

	if hits := networkHits.Load(); hits != 0 {
		t.Fatalf("expected 0 outbound network requests, got %d", hits)
	}
}
