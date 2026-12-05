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
)

// M23 HTTP addon fixtures: the addon answers only the lookup paths it supports,
// which pins the ordered lookup-ID plan (raw query first, one normalized variant).

type m23AddonPathRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (rec *m23AddonPathRecorder) record(path string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.paths = append(rec.paths, path)
}

func (rec *m23AddonPathRecorder) snapshot() []string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]string(nil), rec.paths...)
}

func TestSymbolQueryAddonFallback(t *testing.T) {
	t.Parallel()

	if got := metadata.BuildSearchQueryPlan("@").Class; got != metadata.SearchQuerySymbolOnly {
		t.Fatalf("fixture precondition failed: plan class for %q = %v, want symbol_only", "@", got)
	}

	rec := &m23AddonPathRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/stream/track/query:1000000 Won.json") {
			_, _ = w.Write([]byte(`{"streams":[{"title":"@ - 1000000 Won [FLAC]","infoHash":"3333333333333333333333333333333333333333","seeders":7}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	resolver := NewHTTPAddonResolver(library.HTTPAddonRecord{
		ID:            "addon-m23-symbol",
		Name:          "Symbol Addon",
		BaseURL:       srv.URL,
		IDPrefixes:    []string{"mbid:", "isrc:", "query:"},
		PriorityOrder: 1,
	}, srv.Client(), "")

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "1000000 Won",
		ArtistName: "@",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("addon Resolve failed: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("expected 1 symbol-only addon candidate, got %d: %+v", len(cands), cands)
	}

	paths := rec.snapshot()
	if len(paths) != 2 {
		t.Fatalf("expected exactly 2 addon lookups (raw then title-only), got %d: %v", len(paths), paths)
	}
	if !strings.Contains(paths[0], "/stream/track/query:@ - 1000000 Won.json") {
		t.Fatalf("first addon lookup = %q, want the raw query first", paths[0])
	}
	if !strings.Contains(paths[1], "/stream/track/query:1000000 Won.json") {
		t.Fatalf("second addon lookup = %q, want the normalized title-only query", paths[1])
	}
}

func TestM23AddonHonorsIDPrefixes(t *testing.T) {
	t.Parallel()

	rec := &m23AddonPathRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r.URL.Path)
		_, _ = w.Write([]byte(`{"streams":[{"title":"Should never be requested","infoHash":"4444444444444444444444444444444444444444"}]}`))
	}))
	defer srv.Close()

	resolver := NewHTTPAddonResolver(library.HTTPAddonRecord{
		ID:            "addon-m23-prefixes",
		Name:          "MBID Only Addon",
		BaseURL:       srv.URL,
		IDPrefixes:    []string{"mbid:"},
		PriorityOrder: 1,
	}, srv.Client(), "")

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "1000000 Won",
		ArtistName: "@",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("addon Resolve failed: %v", err)
	}
	if cands != nil {
		t.Fatalf("expected nil candidates when declared IDPrefixes match no available ID, got %+v", cands)
	}
	if paths := rec.snapshot(); len(paths) != 0 {
		t.Fatalf("expected zero HTTP requests when declared IDPrefixes match no available ID, got %v", paths)
	}
}

func TestM23AddonNormalArtistRawQueryOnly(t *testing.T) {
	t.Parallel()

	if got := metadata.BuildSearchQueryPlan("Daft Punk").Class; got != metadata.SearchQueryNormal {
		t.Fatalf("fixture precondition failed: plan class for %q = %v, want normal", "Daft Punk", got)
	}

	rec := &m23AddonPathRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/stream/track/query:Daft Punk - One More Time.json") {
			_, _ = w.Write([]byte(`{"streams":[{"title":"Daft Punk - One More Time [FLAC]","infoHash":"5555555555555555555555555555555555555555","seeders":9}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	resolver := NewHTTPAddonResolver(library.HTTPAddonRecord{
		ID:            "addon-m23-normal",
		Name:          "Normal Addon",
		BaseURL:       srv.URL,
		IDPrefixes:    []string{"mbid:", "isrc:", "query:"},
		PriorityOrder: 1,
	}, srv.Client(), "")

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "One More Time",
		ArtistName: "Daft Punk",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("addon Resolve failed: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("expected 1 normal-artist addon candidate, got %d: %+v", len(cands), cands)
	}

	paths := rec.snapshot()
	if len(paths) != 1 {
		t.Fatalf("expected exactly 1 addon lookup for a normal artist, got %d: %v", len(paths), paths)
	}
	if !strings.Contains(paths[0], "/stream/track/query:Daft Punk - One More Time.json") {
		t.Fatalf("addon lookup = %q, want the raw query only", paths[0])
	}
}

func TestM23AddonLookupIDOrder(t *testing.T) {
	t.Parallel()

	ids := buildAddonLookupIDs(metadata.TrackMeta{
		RecordingMBID: "rec-1",
		ISRC:          "USRC17607839",
		ArtistName:    "@",
		Title:         "1000000 Won",
	}, []string{"mbid:", "isrc:", "query:"})

	want := []string{
		"mbid:rec-1",
		"isrc:USRC17607839",
		"query:@ - 1000000 Won",
		"query:1000000 Won",
	}
	if len(ids) != len(want) {
		t.Fatalf("addon lookup IDs = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("addon lookup IDs = %v, want %v", ids, want)
		}
	}
}
