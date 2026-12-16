package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestListenBrainzPopularTracksSimilarArtistsAndFreshReleases(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1/popularity/top-recordings-for-artist/art-1":
			_, _ = w.Write([]byte(`[
				{"recording_mbid":"rec-1","recording_name":"One More Time","release_group_mbid":"rg-1","release_name":"Discovery","artist_name":"Daft Punk","length":320000,"total_listen_count":150000},
				{"recording_mbid":"rec-2","recording_name":"Harder, Better, Faster, Stronger","release_group_mbid":"rg-1","release_name":"Discovery","length":224000,"total_listen_count":120000}
			]`))
		case "/similar-artists/json":
			if r.URL.Query().Get("artist_mbids") != "art-1" || r.URL.Query().Get("algorithm") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`[
				{"artist_mbid":"art-2","name":"Justice","score":9200,"reference_mbid":"art-1"},
				{"artist_mbid":"art-3","name":"Phoenix","score":8500,"reference_mbid":"art-1"}
			]`))
		case "/1/explore/fresh-releases/":
			_, _ = w.Write([]byte(`{
				"payload": {
					"releases": [
						{
							"release_mbid": "rel-fresh-1",
							"release_group_mbid": "rg-fresh-1",
							"release_name": "Hyperdrama",
							"artist_credit_name": "Justice",
							"artist_mbids": ["art-2"],
							"release_date": "2026-11-20",
							"caa_release_mbid": "rel-fresh-1"
						}
					]
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "lb.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	client := NewListenBrainzClient(srv.URL, NewRateLimitedHTTPClient("0.3.0-test", srv.Client()), library.NewMetadataCache(db))

	tracks, err := client.GetArtistPopularTracks(context.Background(), "art-1", "Daft Punk", 5)
	if err != nil || len(tracks) != 2 || tracks[0].Title != "One More Time" || tracks[1].ArtistName != "Daft Punk" {
		t.Fatalf("unexpected popular tracks: %+v err=%v", tracks, err)
	}

	similar, err := client.GetSimilarArtists(context.Background(), "art-1", 5)
	if err != nil || len(similar) != 2 || similar[0].MBID != "art-2" || similar[0].Name != "Justice" {
		t.Fatalf("unexpected similar artists: %+v err=%v", similar, err)
	}

	fresh, err := client.GetFreshReleases(context.Background(), 5)
	if err != nil || len(fresh) != 1 || fresh[0].ReleaseGroupMBID != "rg-fresh-1" || fresh[0].ArtistName != "Justice" {
		t.Fatalf("unexpected fresh releases: %+v err=%v", fresh, err)
	}
}
