package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM23SearchQueryPlan(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw    string
		class  SearchQueryClass
		artist string
	}{
		{"@", SearchQuerySymbolOnly, `artist:"@"`},
		{"!!!", SearchQuerySymbolOnly, `artist:"!!!"`},
		{"M", SearchQueryNameLike, `artist:"M"`},
		{"U2", SearchQueryNameLike, `artist:"U2"`},
		{"AC/DC", SearchQueryNameLike, `artist:"AC/DC"`},
		{"C++", SearchQueryNameLike, `artist:"C++"`},
		{"M.I.A.", SearchQueryNameLike, `artist:"M.I.A."`},
		{"Discovery", SearchQueryNormal, "Discovery"},
		{"Adele", SearchQueryNormal, "Adele"},
		{"Jay-Z", SearchQueryNormal, "Jay-Z"},
		{"slow-switch", SearchQueryNormal, "slow-switch"},
		{"Daft Punk", SearchQueryNormal, "Daft Punk"},
		{"  ", SearchQueryNormal, ""},
	}
	for _, tc := range cases {
		plan := BuildSearchQueryPlan(tc.raw)
		if plan.Class != tc.class {
			t.Fatalf("BuildSearchQueryPlan(%q).Class = %v, want %v", tc.raw, plan.Class, tc.class)
		}
		if got := plan.MBQuery(MBEntityArtist); got != tc.artist {
			t.Fatalf("BuildSearchQueryPlan(%q).MBQuery = %q, want %q", tc.raw, got, tc.artist)
		}
	}
	if plan := BuildSearchQueryPlan("@"); plan.MBArtistFallback() != `alias:"@"` {
		t.Fatalf("symbol fallback = %q", plan.MBArtistFallback())
	}
	if plan := BuildSearchQueryPlan("AC/DC"); plan.MBArtistFallback() != "AC/DC" {
		t.Fatalf("name-like fallback = %q", plan.MBArtistFallback())
	}
	if plan := BuildSearchQueryPlan("M"); plan.MBArtistFallback() != "" {
		t.Fatalf("short pure-alnum fallback should be empty, got %q", plan.MBArtistFallback())
	}
	if got := NormalizeSearchTerm("AC/DC & Friends!"); got != "AC DC Friends" {
		t.Fatalf("NormalizeSearchTerm = %q", got)
	}
}

// newMBRecordingServer starts a MusicBrainz fixture that answers only a
// field-targeted artist query and records every request query.
func newMBSymbolFixture(t *testing.T) (*httptest.Server, *[]string, *sync.Mutex) {
	t.Helper()
	var (
		mu      sync.Mutex
		queries []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query().Get("query"))
		mu.Unlock()
		if r.URL.Query().Get("query") != `artist:"@"` {
			_, _ = w.Write([]byte(`{"artists":[],"release-groups":[],"recordings":[]}`))
			return
		}
		switch r.URL.Path {
		case "/mb/artist":
			_, _ = w.Write([]byte(`{"artists":[{"id":"artist-at","name":"@"}]}`))
		case "/mb/release-group":
			_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-at","title":"Consummation","artist-credit":[{"name":"@","artist":{"id":"artist-at"}}]}]}`))
		case "/mb/recording":
			_, _ = w.Write([]byte(`{"recordings":[{"id":"rec-at","title":"1000000 Won","artist-credit":[{"name":"@","artist":{"id":"artist-at"}}]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &queries, &mu
}

func newM23Aggregator(t *testing.T, srv *httptest.Server, known KnownEntitySource) *MetadataAggregator {
	t.Helper()
	settings := config.DefaultSettings().Metadata
	settings.MusicBrainzEnabled = true
	settings.DeezerEnabled = false
	return NewAggregator(AggregatorOptions{
		Version: "0.8.0-test",
		Endpoints: Endpoints{
			MusicBrainz:     srv.URL + "/mb",
			CoverArtArchive: srv.URL + "/caa",
			ListenBrainz:    srv.URL + "/lb",
			LRCLIB:          srv.URL + "/lrc",
		},
		Settings:      settings,
		LocalFallback: stubLocalFallback{search: SearchResults{}},
		KnownEntities: known,
	})
}

func TestSymbolQueryMusicBrainzFieldTargeted(t *testing.T) {
	t.Parallel()
	srv, queries, mu := newMBSymbolFixture(t)
	agg := newM23Aggregator(t, srv, nil)

	res, err := agg.Search(context.Background(), "@", "all", 12)
	if err != nil {
		t.Fatalf("Search(@): %v", err)
	}
	if len(res.Artists) != 1 || res.Artists[0].MBID != "artist-at" {
		t.Fatalf("expected artist @, got %+v", res.Artists)
	}
	if len(res.Albums) != 1 || res.Albums[0].ReleaseGroupMBID != "rg-at" {
		t.Fatalf("expected album by @, got %+v", res.Albums)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].RecordingMBID != "rec-at" {
		t.Fatalf("expected recording by @, got %+v", res.Tracks)
	}
	mu.Lock()
	got := append([]string(nil), (*queries)...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("expected 3 MusicBrainz requests, got %v", got)
	}
	for _, q := range got {
		if q != `artist:"@"` {
			t.Fatalf("unexpected query form %q", q)
		}
	}
}

func TestM23MusicBrainzNormalQueryUnchanged(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.Query().Get("query"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"artists":[],"release-groups":[],"recordings":[]}`))
	}))
	t.Cleanup(srv.Close)
	agg := newM23Aggregator(t, srv, nil)
	if _, err := agg.Search(context.Background(), "Daft Punk", "all", 12); err != nil {
		t.Fatalf("Search: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 3 {
		t.Fatalf("expected 3 requests, got %v", queries)
	}
	for _, q := range queries {
		if q != "Daft Punk" {
			t.Fatalf("normal query changed: %q", q)
		}
	}
}

type fakeKnownEntities struct {
	artists []ArtistSummary
	albums  []AlbumMeta
}

func (f fakeKnownEntities) MatchKnownArtists(context.Context, string, int) ([]ArtistSummary, error) {
	return f.artists, nil
}

func (f fakeKnownEntities) MatchKnownAlbums(context.Context, string, int) ([]AlbumMeta, error) {
	return f.albums, nil
}

func TestSymbolQueryLocalKnownEntities(t *testing.T) {
	t.Parallel()
	srv, _, _ := newMBSymbolFixture(t)
	known := fakeKnownEntities{
		artists: []ArtistSummary{{MBID: "local:artist:sym-40", Name: "@", AccentHex: DefaultAccentHex}},
	}
	agg := newM23Aggregator(t, srv, known)
	res, err := agg.Search(context.Background(), "@", "all", 12)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := false
	for _, a := range res.Artists {
		if a.MBID == "local:artist:sym-40" {
			found = true
		}
	}
	if !found {
		t.Fatalf("known local artist not surfaced: %+v", res.Artists)
	}
	if res.Degraded {
		t.Fatalf("symbol-only warning must not mark the search degraded")
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("expected a non-degraded local-limitation warning")
	}
}

func TestSymbolQueryLocalFTSStaysEmpty(t *testing.T) {
	t.Parallel()
	srv, _, _ := newMBSymbolFixture(t)
	agg := newM23Aggregator(t, srv, nil)
	res, err := agg.Search(context.Background(), "@", "tracks", 12)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(res.Tracks) != 1 {
		// The remote fixture provides one recording; local docs cannot.
		t.Fatalf("expected the remote recording only, got %+v", res.Tracks)
	}
	if len(res.Warnings) == 0 {
		t.Fatalf("expected local-limitation warning")
	}
}

func TestM23LocalSymbolArtistIdentity(t *testing.T) {
	t.Parallel()
	mk := func(artist, album string) string {
		hit := &pbv1.SearchHit{
			GroupId:       "grp-1",
			PiecesRootHex: "deadbeef",
			FileName:      "01 - Song.flac",
			Tags: map[string]string{
				"artist": artist,
				"album":  album,
				"title":  "Song",
			},
		}
		tr, _, _ := hitToTrackMeta(hit, nil, "")
		return tr.ArtistMBID + "|" + tr.AlbumMBID
	}
	at := mk("@", "Consummation")
	bang := mk("!!!", "Consummation")
	sameArtistOtherAlbum := mk("@", "!!!")
	if !strings.HasPrefix(strings.Split(at, "|")[0], "local:artist:sym-") {
		t.Fatalf("symbol artist id not unique/encoded: %q", at)
	}
	if at == bang {
		t.Fatalf("two symbol artists share identity: %q", at)
	}
	if at == sameArtistOtherAlbum {
		t.Fatalf("two symbol album titles share identity: %q", at)
	}
}

func TestM23LocalArtistGuardDoesNotCallMusicBrainz(t *testing.T) {
	t.Parallel()
	var hits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	agg := newM23Aggregator(t, srv, nil)
	if _, err := agg.GetArtist(context.Background(), "local:artist:sym-40"); err == nil {
		t.Fatalf("expected local-not-found error")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("local artist lookup reached MusicBrainz (%d requests)", hits)
	}
}
