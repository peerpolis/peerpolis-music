package resolvers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// M23 Torznab fixtures: the indexer answers only the query forms it can rank and
// returns an empty feed for everything else, which pins the variant cascade.

const m23EmptyTorznabRSS = `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Empty</title></channel></rss>`

type m23TorznabQueryRecorder struct {
	mu      sync.Mutex
	queries []string
}

func (rec *m23TorznabQueryRecorder) record(q string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.queries = append(rec.queries, q)
}

func (rec *m23TorznabQueryRecorder) snapshot() []string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]string(nil), rec.queries...)
}

func m23TorznabItemXML(title, infoHash string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>%s</title>
    <torznab:attr name="infohash" value="%s"/>
    <torznab:attr name="seeders" value="42"/>
  </item></channel>
</rss>`, title, infoHash)
}

func TestSymbolQueryTorznabVariantPlan(t *testing.T) {
	t.Parallel()

	const (
		albumHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		titleHash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)

	if got := metadata.BuildSearchQueryPlan("@").Class; got != metadata.SearchQuerySymbolOnly {
		t.Fatalf("fixture precondition failed: plan class for %q = %v, want symbol_only", "@", got)
	}

	rec := &m23TorznabQueryRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		rec.record(q)
		w.Header().Set("Content-Type", "application/rss+xml")
		switch q {
		case "Consummation":
			_, _ = w.Write([]byte(m23TorznabItemXML("@ - Consummation (2001) [FLAC]", albumHash)))
		case "1000000 Won":
			_, _ = w.Write([]byte(m23TorznabItemXML("@ - 1000000 Won [FLAC]", titleHash)))
		default:
			_, _ = w.Write([]byte(m23EmptyTorznabRSS))
		}
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-m23-symbol",
		Name:       "Symbol Indexer",
		BaseURL:    srv.URL + "/api",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := tz.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "1000000 Won",
		ArtistName: "@",
		AlbumTitle: "Consummation",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("expected 2 symbol-only candidates (album + title terms), got %d: %+v", len(cands), cands)
	}

	queries := rec.snapshot()
	wantQueries := []string{"Consummation", "1000000 Won"}
	if len(queries) > maxTorznabVariantSearchSteps {
		t.Fatalf("symbol-only cascade used %d variant queries, cap is %d: %v", len(queries), maxTorznabVariantSearchSteps, queries)
	}
	if len(queries) != len(wantQueries) {
		t.Fatalf("symbol-only cascade queries = %v, want %v", queries, wantQueries)
	}
	for i := range wantQueries {
		if queries[i] != wantQueries[i] {
			t.Fatalf("symbol-only cascade queries = %v, want %v", queries, wantQueries)
		}
	}
	for _, q := range queries {
		if strings.Contains(q, "@") {
			t.Fatalf("symbol-only cascade leaked a punctuation-only term into q=%q (all queries: %v)", q, queries)
		}
		if strings.Contains(strings.ToLower(q), "discography") {
			t.Fatalf("symbol-only cascade ran a discography step: q=%q (all queries: %v)", q, queries)
		}
	}
}

func TestSymbolQueryTorznabRelevanceGate(t *testing.T) {
	t.Parallel()

	rec := &m23TorznabQueryRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r.URL.Query().Get("q"))
		w.Header().Set("Content-Type", "application/rss+xml")
		// Unrelated title-only release for every query form: the relevance gate must reject it.
		_, _ = w.Write([]byte(m23TorznabItemXML("Totally Different Band - Unrelated Song (2019) [FLAC]",
			"cccccccccccccccccccccccccccccccccccccccc")))
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-m23-symbol-gate",
		Name:       "Symbol Indexer",
		BaseURL:    srv.URL + "/api",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := tz.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "1000000 Won",
		ArtistName: "@",
		AlbumTitle: "Consummation",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("relevance gate accepted unrelated symbol-only candidates: %+v", cands)
	}
	for _, q := range rec.snapshot() {
		if strings.Contains(q, "@") {
			t.Fatalf("symbol-only cascade leaked a punctuation-only term into q=%q", q)
		}
	}
}

func TestM23TorznabNameLikeSafeVariant(t *testing.T) {
	t.Parallel()

	const safeHash = "dddddddddddddddddddddddddddddddddddddddd"

	if got := metadata.BuildSearchQueryPlan("AC/DC").Class; got != metadata.SearchQueryNameLike {
		t.Fatalf("fixture precondition failed: plan class for %q = %v, want name_like", "AC/DC", got)
	}

	rec := &m23TorznabQueryRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		rec.record(q)
		w.Header().Set("Content-Type", "application/rss+xml")
		if q == "AC DC Album" {
			_, _ = w.Write([]byte(m23TorznabItemXML("AC DC - Album (1976) [FLAC]", safeHash)))
			return
		}
		_, _ = w.Write([]byte(m23EmptyTorznabRSS))
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-m23-namelike",
		Name:       "Name-Like Indexer",
		BaseURL:    srv.URL + "/api",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := tz.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Title",
		ArtistName: "AC/DC",
		AlbumTitle: "Album",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) != 1 || cands[0].InfoHash != safeHash {
		t.Fatalf("expected safe-variant candidate %s, got %+v", safeHash, cands)
	}

	queries := rec.snapshot()
	wantQueries := []string{"AC/DC Album", "AC/DC Title", "AC DC Album"}
	if len(queries) != len(wantQueries) {
		t.Fatalf("name-like cascade queries = %v, want %v", queries, wantQueries)
	}
	for i := range wantQueries {
		if queries[i] != wantQueries[i] {
			t.Fatalf("name-like cascade queries = %v, want %v", queries, wantQueries)
		}
	}
	if len(queries) != maxTorznabVariantSearchSteps {
		t.Fatalf("name-like cascade used %d variant queries, want the cap %d: %v", len(queries), maxTorznabVariantSearchSteps, queries)
	}
	for _, q := range queries {
		if strings.EqualFold(q, "AC/DC") || strings.Contains(strings.ToLower(q), "discography") {
			t.Fatalf("name-like cascade ran a discography/bare-artist step: q=%q (all queries: %v)", q, queries)
		}
	}
}

func TestM23TorznabNormalCascadeUnchanged(t *testing.T) {
	t.Parallel()

	const artistHash = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

	if got := metadata.BuildSearchQueryPlan("Daft Punk").Class; got != metadata.SearchQueryNormal {
		t.Fatalf("fixture precondition failed: plan class for %q = %v, want normal", "Daft Punk", got)
	}

	rec := &m23TorznabQueryRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		rec.record(q)
		w.Header().Set("Content-Type", "application/rss+xml")
		if q == "Daft Punk" {
			_, _ = w.Write([]byte(m23TorznabItemXML("Daft Punk - Complete Studio Works [FLAC]", artistHash)))
			return
		}
		_, _ = w.Write([]byte(m23EmptyTorznabRSS))
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-m23-normal",
		Name:       "Normal Indexer",
		BaseURL:    srv.URL + "/api",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := tz.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "One More Time",
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) != 1 || cands[0].InfoHash != artistHash {
		t.Fatalf("expected broad-artist fallback candidate %s, got %+v", artistHash, cands)
	}

	// Pre-M23 cascade order: album, track, discography, bare artist. No safe variant.
	queries := rec.snapshot()
	wantQueries := []string{"Daft Punk Discovery", "Daft Punk One More Time", "Daft Punk discography", "Daft Punk"}
	if len(queries) != len(wantQueries) {
		t.Fatalf("normal cascade queries = %v, want %v", queries, wantQueries)
	}
	for i := range wantQueries {
		if queries[i] != wantQueries[i] {
			t.Fatalf("normal cascade queries = %v, want %v", queries, wantQueries)
		}
	}
}
