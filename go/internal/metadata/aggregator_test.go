package metadata

import (
	"context"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type stubLocalFallback struct {
	artist *ArtistMeta
	album  *AlbumMeta
	search SearchResults
}

func (s stubLocalFallback) SearchLocal(context.Context, string, int) (SearchResults, error) {
	return s.search, nil
}
func (s stubLocalFallback) GetLocalArtist(_ context.Context, id string) (*ArtistMeta, error) {
	if s.artist != nil && s.artist.MBID == id {
		return s.artist, nil
	}
	return nil, nil
}
func (s stubLocalFallback) GetLocalAlbum(_ context.Context, id string) (*AlbumMeta, error) {
	if s.album != nil && s.album.ReleaseGroupMBID == id {
		return s.album, nil
	}
	return nil, nil
}

func TestMetadataAggregatorOrchestrationAndLocalFallback(t *testing.T) {
	t.Parallel()

	coverPNG := makeSyntheticPNG(t, color.RGBA{R: 180, G: 70, B: 200, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lb/1/explore/fresh-releases/":
			_, _ = w.Write([]byte(`{
				"payload": {"releases": [{
					"release_mbid": "rel-1",
					"release_group_mbid": "rg-1",
					"release_name": "Discovery",
					"artist_credit_name": "Daft Punk",
					"artist_mbids": ["art-1"],
					"release_date": "2026-11-10",
					"caa_release_mbid": "rel-1"
				}]}
			}`))
		case "/mb/artist":
			_, _ = w.Write([]byte(`{"artists":[{"id":"art-1","name":"Daft Punk","country":"FR"}]}`))
		case "/mb/release-group":
			_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}]}]}`))
		case "/mb/recording":
			_, _ = w.Write([]byte(`{"recordings":[{"id":"rec-1","title":"One More Time","length":320000,"artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}]}]}`))
		case "/mb/artist/art-1":
			_, _ = w.Write([]byte(`{
				"id": "art-1",
				"name": "Daft Punk",
				"country": "FR",
				"release-groups": [{"id": "rg-1", "title": "Discovery", "primary-type": "Album", "first-release-date": "2001-03-12"}]
			}`))
		case "/mb/release-group/rg-1":
			_, _ = w.Write([]byte(`{
				"id": "rg-1",
				"title": "Discovery",
				"primary-type": "Album",
				"first-release-date": "2001-03-12",
				"artist-credit": [{"name": "Daft Punk", "artist": {"id": "art-1", "name": "Daft Punk"}}],
				"releases": [{"id": "rel-1", "status": "Official", "date": "2001-03-12"}]
			}`))
		case "/mb/release/rel-1":
			_, _ = w.Write([]byte(`{
				"id": "rel-1",
				"title": "Discovery",
				"date": "2001-03-12",
				"label-info": [{"label": {"name": "Virgin"}}],
				"media": [{"position": 1, "tracks": [{"id":"t-1","position":1,"title":"One More Time","length":320000,"recording":{"id":"rec-1","title":"One More Time","length":320000}}]}]
			}`))
		case "/lb/1/popularity/top-recordings-for-artist/art-1":
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-1","recording_name":"One More Time","release_group_mbid":"rg-1","release_name":"Discovery","length":320000}]`))
		case "/lb/1/similarity/artist/art-1":
			// Simulate secondary endpoint failure -> aggregator must degrade gracefully
			w.WriteHeader(http.StatusInternalServerError)
		case "/caa/release/rel-1/front-250", "/caa/release-group/rg-1/front-250", "/caa/release-group/rg-1/front-500":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(coverPNG)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	db, err := library.Open(context.Background(), filepath.Join(tmp, "agg.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	httpClient := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	agg := NewAggregator(AggregatorOptions{
		Version: "0.3.0-test",
		Endpoints: Endpoints{
			MusicBrainz:     srv.URL + "/mb",
			CoverArtArchive: srv.URL + "/caa",
			ListenBrainz:    srv.URL + "/lb",
			LRCLIB:          srv.URL + "/lrc",
		},
		Settings:   config.DefaultSettings().Metadata,
		Cache:      library.NewMetadataCache(db),
		Artwork:    NewArtworkCache(filepath.Join(tmp, "artwork"), httpClient),
		HTTPClient: httpClient,
		LocalFallback: stubLocalFallback{
			artist: &ArtistMeta{MBID: "local:indie-1", Name: "Local Indie Band", AccentHex: DefaultAccentHex},
			search: SearchResults{
				Tracks: []TrackMeta{{RecordingMBID: "local:trk-1", Title: "Demo Tape", ArtistName: "Local Indie Band", AvailabilityTier: AvailabilityLocal}},
			},
		},
	})

	// Home feed
	home, err := agg.GetHome(context.Background())
	if err != nil || len(home.Shelves) != 1 || len(home.Shelves[0].Items) != 1 {
		t.Fatalf("unexpected HomeFeed: %+v err=%v", home, err)
	}
	if home.Shelves[0].Items[0].CoverPath == "" || home.Shelves[0].Items[0].AccentHex == DefaultAccentHex {
		t.Fatalf("expected cached artwork and extracted AccentHex on home item: %+v", home.Shelves[0].Items[0])
	}

	// Search merges MusicBrainz + local fallback
	searchRes, err := agg.Search(context.Background(), "Daft Punk", "all", 10)
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if searchRes.TopResult == nil || searchRes.TopResult.EntityType != "artist" || searchRes.TopResult.Title != "Daft Punk" {
		t.Fatalf("unexpected TopResult: %+v", searchRes.TopResult)
	}
	if len(searchRes.Tracks) != 2 {
		t.Fatalf("expected 1 local + 1 MB track, got %+v", searchRes.Tracks)
	}

	// Artist view degrades gracefully when similarity returns 500
	artist, err := agg.GetArtist(context.Background(), "art-1")
	if err != nil {
		t.Fatalf("GetArtist failed: %v", err)
	}
	if len(artist.PopularTracks) != 1 || len(artist.Albums) != 1 || artist.AccentHex == DefaultAccentHex {
		t.Fatalf("unexpected artist aggregation: %+v", artist)
	}

	// Local fallback artist resolves directly
	localArtist, err := agg.GetArtist(context.Background(), "local:indie-1")
	if err != nil || localArtist.Name != "Local Indie Band" {
		t.Fatalf("unexpected local fallback artist: %+v err=%v", localArtist, err)
	}

	// Album view propagates cover art to tracks
	album, err := agg.GetAlbum(context.Background(), "rg-1")
	if err != nil {
		t.Fatalf("GetAlbum failed: %v", err)
	}
	if album.CoverFullPath == "" || len(album.Tracks) != 1 || album.Tracks[0].CoverPath == "" {
		t.Fatalf("expected album & track cover paths: %+v", album)
	}
}
