package resolvers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

func TestDefaultUserAgentUsesBareCurrentRelease(t *testing.T) {
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")

	want := metadata.DefaultUserAgent(version.Release())
	if got := defaultUserAgent(); got != want {
		t.Fatalf("defaultUserAgent() = %q, want %q", got, want)
	}
	if strings.Contains(want, "+dev") || strings.Contains(want, "-dev") {
		t.Fatalf("defaultUserAgent() must not contain dev suffix: %q", want)
	}

	var (
		mu      sync.Mutex
		headers []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Get("User-Agent"))
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/manifest.json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"org.example.ua","name":"UA Addon","version":"1.0.0","resources":["stream"],"types":["track"]}`))
		default:
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel></channel></rss>`))
		}
	}))
	defer srv.Close()

	if _, err := FetchHTTPAddonManifest(context.Background(), srv.Client(), "", srv.URL+"/manifest.json"); err != nil {
		t.Fatalf("FetchHTTPAddonManifest failed: %v", err)
	}

	torznab := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:      "idx-ua",
		Name:    "UA Torznab",
		BaseURL: srv.URL + "/api",
		Enabled: true,
	}, srv.Client(), "")
	if _, err := torznab.Resolve(context.Background(), metadata.TrackMeta{ArtistName: "Artist", Title: "Title"}, ResolveOptions{}); err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}

	sr := NewStreamResolver(nil, "balanced")
	if sr.userAgent != want {
		t.Fatalf("StreamResolver default userAgent = %q, want %q", sr.userAgent, want)
	}

	debridProvider, err := NewDebridProvider(DebridProviderConfig{
		ID:      "rd-ua",
		Kind:    "realdebrid",
		Name:    "UA Debrid",
		BaseURL: srv.URL,
		Token:   "test-token",
	})
	if err != nil {
		t.Fatalf("NewDebridProvider failed: %v", err)
	}
	_, _ = debridProvider.TestAccount(context.Background())

	mu.Lock()
	defer mu.Unlock()
	if len(headers) < 3 {
		t.Fatalf("expected at least 3 requests across addon/torznab/debrid, got %d", len(headers))
	}
	for i, got := range headers {
		if got != want {
			t.Fatalf("request %d User-Agent = %q, want %q", i, got, want)
		}
		if strings.Contains(got, "+dev") || strings.Contains(got, "-dev") {
			t.Fatalf("request %d User-Agent leaked dev suffix: %q", i, got)
		}
	}
}
