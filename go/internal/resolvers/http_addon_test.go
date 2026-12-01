package resolvers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestHTTPAddonFetchManifestAndValidation(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/addon/manifest.json":
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "PeerPolisMusic/") {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{
				"id": "org.local.musicaddon",
				"name": "Local Test Music Addon",
				"version": "1.2.3",
				"description": "Hermetic test addon",
				"types": ["track"],
				"resources": [{"name": "stream", "types": ["track"], "idPrefixes": ["mbid:", "isrc:", "query:"]}]
			}`))
		case "/no-stream/manifest.json":
			_, _ = w.Write([]byte(`{"id":"bad","name":"Catalog Only","version":"1.0","resources":["catalog"]}`))
		case "/malformed/manifest.json":
			_, _ = w.Write([]byte(`{not-valid-json`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	manifest, err := FetchHTTPAddonManifest(context.Background(), srv.Client(), "", srv.URL+"/addon/manifest.json")
	if err != nil {
		t.Fatalf("FetchHTTPAddonManifest valid failed: %v", err)
	}
	if manifest.ID != "org.local.musicaddon" || manifest.Name != "Local Test Music Addon" || manifest.BaseURL != srv.URL+"/addon" {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if len(manifest.IDPrefixes) != 3 {
		t.Fatalf("expected 3 idPrefixes, got %v", manifest.IDPrefixes)
	}

	if _, err := FetchHTTPAddonManifest(context.Background(), srv.Client(), "", srv.URL+"/no-stream/manifest.json"); err == nil {
		t.Fatal("expected error for manifest lacking stream resource")
	}
	if _, err := FetchHTTPAddonManifest(context.Background(), srv.Client(), "", srv.URL+"/malformed/manifest.json"); err == nil {
		t.Fatal("expected error for malformed manifest json")
	}
	if _, err := FetchHTTPAddonManifest(context.Background(), srv.Client(), "", "file:///etc/passwd"); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
}

func TestHTTPAddonResolvePrefixesErrorsAndTimeout(t *testing.T) {
	t.Parallel()

	var requestedPaths []string
	slowGate := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.EscapedPath())
		switch {
		case strings.Contains(r.URL.Path, "mbid:rec-hit"):
			_, _ = w.Write([]byte(`{
				"streams": [
					{
						"name": "FLAC 24bit",
						"title": "Daft Punk - Discovery (FLAC)",
						"infoHash": "ABCDEF0123456789ABCDEF0123456789ABCDEF01",
						"fileIdx": 2,
						"codec": "FLAC",
						"bitrateKbps": 980,
						"seeders": 45,
						"leechers": 4,
						"sizeBytes": 36000000,
						"sources": ["tracker:udp://tracker.example.invalid:1337/announce"]
					}
				]
			}`))
		case strings.Contains(r.URL.Path, "isrc:FRZ010000001"):
			_, _ = w.Write([]byte(`{
				"streams": [
					{
						"title": "Daft Punk - One More Time [MP3 320kbps]",
						"magnet": "magnet:?xt=urn:btih:1111111111111111111111111111111111111111&dn=Discovery",
						"seeders": 12
					}
				]
			}`))
		case strings.Contains(r.URL.Path, "query:"):
			if strings.Contains(r.URL.Path, "Slow") {
				select {
				case <-r.Context().Done():
					return
				case <-slowGate:
				}
			}
			if strings.Contains(r.URL.Path, "Malformed") {
				_, _ = w.Write([]byte(`{"streams": [invalid`))
				return
			}
			_, _ = w.Write([]byte(`{
				"streams": [
					{
						"title": "Fallback Query Hit Opus",
						"infoHash": "2222222222222222222222222222222222222222",
						"seeders": 9
					}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer func() {
		close(slowGate)
		srv.Close()
	}()

	resolver := NewHTTPAddonResolver(library.HTTPAddonRecord{
		ID:            "addon-1",
		Name:          "Test Stremio Addon",
		BaseURL:       srv.URL,
		IDPrefixes:    []string{"mbid:", "isrc:", "query:"},
		PriorityOrder: 1,
	}, srv.Client(), "")

	// 1. MBID lookup with explicit fileIdx and sources tracker
	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		RecordingMBID: "rec-hit",
		Title:         "Digital Love",
		ArtistName:    "Daft Punk",
	}, ResolveOptions{})
	if err != nil || len(cands) != 1 {
		t.Fatalf("MBID resolve unexpected: cands=%+v err=%v", cands, err)
	}
	if cands[0].InfoHash != "abcdef0123456789abcdef0123456789abcdef01" || cands[0].FileIndex == nil || *cands[0].FileIndex != 2 || cands[0].RequiresInspect || cands[0].Codec != "FLAC" || len(cands[0].Trackers) != 1 {
		t.Fatalf("unexpected MBID candidate: %+v", cands[0])
	}

	// 2. ISRC fallback when MBID returns 404
	cands, err = resolver.Resolve(context.Background(), metadata.TrackMeta{
		RecordingMBID: "rec-miss",
		ISRC:          "FRZ010000001",
		Title:         "One More Time",
		ArtistName:    "Daft Punk",
	}, ResolveOptions{})
	if err != nil || len(cands) != 1 || cands[0].InfoHash != "1111111111111111111111111111111111111111" || !cands[0].RequiresInspect || cands[0].Codec != "MP3" || cands[0].BitrateKbps != 320 {
		t.Fatalf("ISRC fallback unexpected: cands=%+v err=%v", cands, err)
	}

	// 3. Query fallback when MBID & ISRC absent
	cands, err = resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Aerodynamic",
		ArtistName: "Daft Punk",
	}, ResolveOptions{})
	if err != nil || len(cands) != 1 || cands[0].Codec != "OPUS" {
		t.Fatalf("query fallback unexpected: cands=%+v err=%v", cands, err)
	}

	// 4. Malformed JSON returns error
	if _, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Malformed",
		ArtistName: "Test",
	}, ResolveOptions{}); err == nil {
		t.Fatal("expected error for malformed JSON stream response")
	}

	// 5. Context timeout cancels hung request promptly
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := resolver.Resolve(ctx, metadata.TrackMeta{
		Title:      "Slow",
		ArtistName: "Test",
	}, ResolveOptions{}); err == nil {
		t.Fatal("expected context deadline error for slow addon")
	}
}
