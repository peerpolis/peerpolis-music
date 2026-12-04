package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// Parity fixtures: the same hermetic MusicBrainz payloads must feed `all` and
// every filtered category so the slices are identical by id and order.
const (
	parityArtistsJSON = `{"artists":[
		{"id":"art-1","name":"Daft Punk","country":"FR"},
		{"id":"art-2","name":"Justice","country":"FR"}
	]}`
	parityAlbumsJSON = `{"release-groups":[
		{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1"}}]},
		{"id":"rg-2","title":"Cross","primary-type":"Album","first-release-date":"2007-06-18","artist-credit":[{"name":"Justice","artist":{"id":"art-2"}}]}
	]}`
	parityTracksJSON = `{"recordings":[
		{"id":"rec-1","title":"One More Time","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1"}}]},
		{"id":"rec-2","title":"Digital Love","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1"}}]}
	]}`
)

// newParityMBFixture starts a hermetic fake MusicBrainz server and returns it
// with a counter of every request it received (so offline tests can assert that
// no remote call happened). When failArtistQuery is non-empty, artist searches
// for that exact query return HTTP 500 to simulate a degraded provider.
func newParityMBFixture(t *testing.T, failArtistQuery string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/mb/artist":
			if failArtistQuery != "" && r.URL.Query().Get("query") == failArtistQuery {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(parityArtistsJSON))
		case "/mb/release-group":
			_, _ = w.Write([]byte(parityAlbumsJSON))
		case "/mb/recording":
			_, _ = w.Write([]byte(parityTracksJSON))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// parityLocalFallback returns a deterministic PeerPolis local catalog stub used
// by every parity assertion; it ignores the query and limit on purpose so the
// local slices are trivially comparable across filters.
func parityLocalFallback() stubLocalFallback {
	return stubLocalFallback{search: SearchResults{
		Artists: []ArtistSummary{{
			MBID:      "local:artist:1",
			Name:      "Local Indie Band",
			AccentHex: DefaultAccentHex,
		}},
		Albums: []AlbumMeta{{
			ReleaseGroupMBID: "local:album:1",
			Title:            "Basement Sessions",
			ArtistName:       "Local Indie Band",
			AccentHex:        DefaultAccentHex,
		}},
		Tracks: []TrackMeta{{
			RecordingMBID:    "local:track:1",
			Title:            "Midnight Rehearsal",
			ArtistName:       "Local Indie Band",
			AvailabilityTier: AvailabilityLocal,
		}},
	}}
}

func newParityAggregator(t *testing.T, srv *httptest.Server, offline bool) *MetadataAggregator {
	t.Helper()
	settings := config.DefaultSettings().Metadata
	settings.MusicBrainzEnabled = true
	settings.DeezerEnabled = false
	return NewAggregator(AggregatorOptions{
		Version: "0.3.0-test",
		Endpoints: Endpoints{
			MusicBrainz:     srv.URL + "/mb",
			CoverArtArchive: srv.URL + "/caa",
			ListenBrainz:    srv.URL + "/lb",
			LRCLIB:          srv.URL + "/lrc",
		},
		Settings:      settings,
		LocalFallback: parityLocalFallback(),
		OfflineMode:   offline,
	})
}

func parityArtistIDs(list []ArtistSummary) []string {
	ids := make([]string, len(list))
	for i, a := range list {
		ids[i] = a.MBID
	}
	return ids
}

func parityAlbumIDs(list []AlbumMeta) []string {
	ids := make([]string, len(list))
	for i, a := range list {
		ids[i] = a.ReleaseGroupMBID
	}
	return ids
}

func parityTrackIDs(list []TrackMeta) []string {
	ids := make([]string, len(list))
	for i, tr := range list {
		ids[i] = tr.RecordingMBID
	}
	return ids
}

func requireParityIDs(t *testing.T, label string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s parity mismatch: filtered=%v all=%v", label, got, want)
	}
}

// TestSearchParity is the permanent contract that for the same trimmed query
// and clamped limit the artists/albums/tracks slices of filter="artists"/
// "albums"/"tracks" are identical (same ids, same order) to filter="all",
// including the merged local PeerPolis fallback and normalized filter spellings.
func TestSearchParity(t *testing.T) {
	srv, _ := newParityMBFixture(t, "")
	agg := newParityAggregator(t, srv, false)
	ctx := context.Background()

	const query = "daft punk"
	const limit = 10

	all, err := agg.Search(ctx, query, "all", limit)
	if err != nil {
		t.Fatalf("search all: %v", err)
	}
	artists, err := agg.Search(ctx, query, "artists", limit)
	if err != nil {
		t.Fatalf("search artists: %v", err)
	}
	albums, err := agg.Search(ctx, query, "albums", limit)
	if err != nil {
		t.Fatalf("search albums: %v", err)
	}
	tracks, err := agg.Search(ctx, query, "tracks", limit)
	if err != nil {
		t.Fatalf("search tracks: %v", err)
	}

	if all.Degraded || len(all.DegradedCategories) != 0 {
		t.Fatalf("healthy search must not be degraded: %+v", all)
	}
	if all.Query != query || all.Filter != "all" {
		t.Fatalf("unexpected echo query=%q filter=%q", all.Query, all.Filter)
	}
	allArtistIDs := parityArtistIDs(all.Artists)
	if len(allArtistIDs) != 3 { // 1 local + 2 MusicBrainz
		t.Fatalf("unexpected all artists: %v", allArtistIDs)
	}
	if allArtistIDs[0] != "local:artist:1" {
		t.Fatalf("expected the local fallback first, got %v", allArtistIDs)
	}

	requireParityIDs(t, "artists", parityArtistIDs(artists.Artists), allArtistIDs)
	requireParityIDs(t, "albums", parityAlbumIDs(albums.Albums), parityAlbumIDs(all.Albums))
	requireParityIDs(t, "tracks", parityTrackIDs(tracks.Tracks), parityTrackIDs(all.Tracks))
	if artists.Filter != "artists" || albums.Filter != "albums" || tracks.Filter != "tracks" {
		t.Fatalf("filter echo mismatch: %q %q %q", artists.Filter, albums.Filter, tracks.Filter)
	}

	// The clamped limit must be part of the contract: a small limit keeps the
	// same filtering path and therefore the same id/order prefix parity.
	allLimited, err := agg.Search(ctx, query, "all", 3)
	if err != nil {
		t.Fatalf("search all limited: %v", err)
	}
	artistsLimited, err := agg.Search(ctx, query, "artists", 3)
	if err != nil {
		t.Fatalf("search artists limited: %v", err)
	}
	albumsLimited, err := agg.Search(ctx, query, "albums", 3)
	if err != nil {
		t.Fatalf("search albums limited: %v", err)
	}
	tracksLimited, err := agg.Search(ctx, query, "tracks", 3)
	if err != nil {
		t.Fatalf("search tracks limited: %v", err)
	}
	requireParityIDs(t, "limited artists", parityArtistIDs(artistsLimited.Artists), parityArtistIDs(allLimited.Artists))
	requireParityIDs(t, "limited albums", parityAlbumIDs(albumsLimited.Albums), parityAlbumIDs(allLimited.Albums))
	requireParityIDs(t, "limited tracks", parityTrackIDs(tracksLimited.Tracks), parityTrackIDs(allLimited.Tracks))

	// Normalized filter spellings must project the exact same slices.
	emptyFilter, err := agg.Search(ctx, query, "", limit)
	if err != nil {
		t.Fatalf("search empty filter: %v", err)
	}
	if emptyFilter.Filter != "all" {
		t.Fatalf("empty filter normalized to %q, want all", emptyFilter.Filter)
	}
	requireParityIDs(t, "all via empty filter", parityArtistIDs(emptyFilter.Artists), allArtistIDs)
	for _, spelling := range []string{"Artist", " artists ", "ARTISTS"} {
		res, err := agg.Search(ctx, query, spelling, limit)
		if err != nil {
			t.Fatalf("search filter %q: %v", spelling, err)
		}
		if res.Filter != "artists" {
			t.Fatalf("filter %q normalized to %q, want artists", spelling, res.Filter)
		}
		requireParityIDs(t, "artists via "+spelling, parityArtistIDs(res.Artists), allArtistIDs)
	}

	// "song" is a singular alias of "songs"/"tracks".
	songRes, err := agg.Search(ctx, query, "song", limit)
	if err != nil {
		t.Fatalf("search song: %v", err)
	}
	if songRes.Filter != "tracks" {
		t.Fatalf("filter song normalized to %q, want tracks", songRes.Filter)
	}
	requireParityIDs(t, "tracks via song", parityTrackIDs(songRes.Tracks), parityTrackIDs(all.Tracks))

	// The query itself is trimmed before use and echoed trimmed.
	trimmed, err := agg.Search(ctx, "  "+query+"  ", "all", limit)
	if err != nil {
		t.Fatalf("search trimmed query: %v", err)
	}
	if trimmed.Query != query {
		t.Fatalf("query echo %q, want %q", trimmed.Query, query)
	}
	requireParityIDs(t, "artists via trimmed query", parityArtistIDs(trimmed.Artists), allArtistIDs)
}

// TestSearchParityDegraded proves that when one provider category fails the
// remaining local + remote slices are still filter-parity and the failed
// category is reported structurally in DegradedCategories (warnings stay).
func TestSearchParityDegraded(t *testing.T) {
	const query = "degraded query"
	srv, _ := newParityMBFixture(t, query)
	agg := newParityAggregator(t, srv, false)
	ctx := context.Background()

	all, err := agg.Search(ctx, query, "all", 10)
	if err != nil {
		t.Fatalf("search all: %v", err)
	}
	if !all.Degraded {
		t.Fatalf("expected degraded result, got %+v", all)
	}
	if !reflect.DeepEqual(all.DegradedCategories, []string{"artists"}) {
		t.Fatalf("unexpected degraded categories: %v", all.DegradedCategories)
	}
	if len(all.Warnings) == 0 {
		t.Fatal("expected human-readable warnings to be kept")
	}
	// The artists slice is local-only because the remote category failed.
	if got := parityArtistIDs(all.Artists); !reflect.DeepEqual(got, []string{"local:artist:1"}) {
		t.Fatalf("expected local-only artists, got %v", got)
	}

	artists, err := agg.Search(ctx, query, "artists", 10)
	if err != nil {
		t.Fatalf("search artists: %v", err)
	}
	if !artists.Degraded || !reflect.DeepEqual(artists.DegradedCategories, []string{"artists"}) {
		t.Fatalf("unexpected degraded artist response: %+v", artists)
	}
	if len(artists.Warnings) == 0 {
		t.Fatal("expected warnings on the degraded filtered response")
	}
	requireParityIDs(t, "degraded artists", parityArtistIDs(artists.Artists), parityArtistIDs(all.Artists))

	albums, err := agg.Search(ctx, query, "albums", 10)
	if err != nil {
		t.Fatalf("search albums: %v", err)
	}
	tracks, err := agg.Search(ctx, query, "tracks", 10)
	if err != nil {
		t.Fatalf("search tracks: %v", err)
	}
	if albums.Degraded || len(albums.DegradedCategories) != 0 {
		t.Fatalf("album category succeeded and must not be degraded: %+v", albums)
	}
	if tracks.Degraded || len(tracks.DegradedCategories) != 0 {
		t.Fatalf("track category succeeded and must not be degraded: %+v", tracks)
	}
	requireParityIDs(t, "degraded albums", parityAlbumIDs(albums.Albums), parityAlbumIDs(all.Albums))
	requireParityIDs(t, "degraded tracks", parityTrackIDs(tracks.Tracks), parityTrackIDs(all.Tracks))
}

// TestSearchParityOffline proves local-only parity in offline mode and that
// DegradedCategories lists every wanted category, with no remote call at all.
func TestSearchParityOffline(t *testing.T) {
	srv, hits := newParityMBFixture(t, "")
	agg := newParityAggregator(t, srv, true)
	ctx := context.Background()

	const query = "Garage Collective"
	const limit = 10

	all, err := agg.Search(ctx, query, "all", limit)
	if err != nil {
		t.Fatalf("offline search all: %v", err)
	}
	if !all.Degraded {
		t.Fatalf("offline search must be degraded: %+v", all)
	}
	if !reflect.DeepEqual(all.DegradedCategories, []string{"artists", "albums", "tracks"}) {
		t.Fatalf("unexpected offline degraded categories: %v", all.DegradedCategories)
	}
	if len(all.Warnings) == 0 {
		t.Fatal("offline search must keep its human-readable warning")
	}

	artists, err := agg.Search(ctx, query, "artists", limit)
	if err != nil {
		t.Fatalf("offline search artists: %v", err)
	}
	albums, err := agg.Search(ctx, query, "albums", limit)
	if err != nil {
		t.Fatalf("offline search albums: %v", err)
	}
	tracks, err := agg.Search(ctx, query, "tracks", limit)
	if err != nil {
		t.Fatalf("offline search tracks: %v", err)
	}
	song, err := agg.Search(ctx, query, "song", limit)
	if err != nil {
		t.Fatalf("offline search song: %v", err)
	}

	if !reflect.DeepEqual(artists.DegradedCategories, []string{"artists"}) {
		t.Fatalf("unexpected offline artist categories: %v", artists.DegradedCategories)
	}
	if !reflect.DeepEqual(albums.DegradedCategories, []string{"albums"}) {
		t.Fatalf("unexpected offline album categories: %v", albums.DegradedCategories)
	}
	if !reflect.DeepEqual(tracks.DegradedCategories, []string{"tracks"}) {
		t.Fatalf("unexpected offline track categories: %v", tracks.DegradedCategories)
	}
	if !reflect.DeepEqual(song.DegradedCategories, []string{"tracks"}) {
		t.Fatalf("unexpected offline song categories: %v", song.DegradedCategories)
	}

	requireParityIDs(t, "offline artists", parityArtistIDs(artists.Artists), parityArtistIDs(all.Artists))
	requireParityIDs(t, "offline albums", parityAlbumIDs(albums.Albums), parityAlbumIDs(all.Albums))
	requireParityIDs(t, "offline tracks", parityTrackIDs(tracks.Tracks), parityTrackIDs(all.Tracks))
	requireParityIDs(t, "offline song tracks", parityTrackIDs(song.Tracks), parityTrackIDs(all.Tracks))

	if got := parityArtistIDs(all.Artists); !reflect.DeepEqual(got, []string{"local:artist:1"}) {
		t.Fatalf("offline search must return local-only artists, got %v", got)
	}
	if hits.Load() != 0 {
		t.Fatalf("offline search made %d remote calls, want 0", hits.Load())
	}
}

// TestNormalizeSearchFilter locks the canonical filter keys shared by the router,
// the aggregator, and the QML layer.
func TestNormalizeSearchFilter(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "all"},
		{"   ", "all"},
		{"all", "all"},
		{"ALL", "all"},
		{"Artist", "artists"},
		{"artists", "artists"},
		{" ARTISTS ", "artists"},
		{"album", "albums"},
		{"Albums", "albums"},
		{"song", "tracks"},
		{"songs", "tracks"},
		{"track", "tracks"},
		{"Tracks", "tracks"},
		{"unsupported-filter", "all"},
	}
	for _, tc := range cases {
		if got := NormalizeSearchFilter(tc.in); got != tc.want {
			t.Errorf("NormalizeSearchFilter(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// The response echo must expose the normalized key for each spelling.
	srv, _ := newParityMBFixture(t, "")
	agg := newParityAggregator(t, srv, true) // offline keeps the test remote-free
	ctx := context.Background()
	for _, tc := range cases {
		res, err := agg.Search(ctx, "query", tc.in, 10)
		if err != nil {
			t.Fatalf("search filter %q: %v", tc.in, err)
		}
		if res.Filter != tc.want {
			t.Errorf("Search filter echo for %q = %q, want %q", tc.in, res.Filter, tc.want)
		}
	}
}

// TestClampSearchLimit guards the shared limit bounds used by the router cache
// key and the aggregator.
func TestClampSearchLimit(t *testing.T) {
	cases := map[int]int{-3: 10, 0: 10, 1: 1, 12: 12, 30: 30, 31: 30, 500: 30}
	for in, want := range cases {
		if got := ClampSearchLimit(in); got != want {
			t.Errorf("ClampSearchLimit(%d) = %d, want %d", in, got, want)
		}
	}
}
