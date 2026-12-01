package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestMusicBrainzSearchDiscographyAndReleaseTracklist(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ws/2/artist":
			_, _ = w.Write([]byte(`{
				"artists": [
					{"id": "art-1", "name": "Daft Punk", "sort-name": "Daft Punk", "country": "FR", "disambiguation": "French electronic duo"}
				]
			}`))
		case r.URL.Path == "/ws/2/release-group":
			_, _ = w.Write([]byte(`{
				"release-groups": [
					{
						"id": "rg-1",
						"title": "Discovery",
						"primary-type": "Album",
						"first-release-date": "2001-03-12",
						"artist-credit": [{"name": "Daft Punk", "artist": {"id": "art-1", "name": "Daft Punk"}}]
					}
				]
			}`))
		case r.URL.Path == "/ws/2/recording":
			_, _ = w.Write([]byte(`{
				"recordings": [
					{
						"id": "rec-1",
						"title": "One More Time",
						"length": 320000,
						"isrcs": ["GBDUW0000053"],
						"artist-credit": [{"name": "Daft Punk", "artist": {"id": "art-1", "name": "Daft Punk"}}],
						"releases": [{"id": "rel-1", "title": "Discovery", "release-group": {"id": "rg-1", "title": "Discovery"}}]
					}
				]
			}`))
		case r.URL.Path == "/ws/2/artist/art-1":
			_, _ = w.Write([]byte(`{
				"id": "art-1",
				"name": "Daft Punk",
				"sort-name": "Daft Punk",
				"country": "FR",
				"genres": [{"name": "electronic", "count": 42}, {"name": "french house", "count": 30}],
				"release-groups": [
					{"id": "rg-alb-1", "title": "Random Access Memories", "primary-type": "Album", "first-release-date": "2013-05-17"},
					{"id": "rg-alb-2", "title": "Discovery", "primary-type": "Album", "first-release-date": "2001-03-12"},
					{"id": "rg-sin-1", "title": "Get Lucky", "primary-type": "Single", "first-release-date": "2013-04-19"},
					{"id": "rg-ep-1", "title": "Daft Club EP", "primary-type": "EP", "first-release-date": "2003-12-01"},
					{"id": "rg-comp-1", "title": "Musique Vol. 1", "primary-type": "Album", "secondary-types": ["Compilation"], "first-release-date": "2006-04-03"},
					{"id": "rg-live-1", "title": "Alive 2007", "primary-type": "Album", "secondary-types": ["Live"], "first-release-date": "2007-11-19"}
				]
			}`))
		case r.URL.Path == "/ws/2/release-group/rg-1":
			_, _ = w.Write([]byte(`{
				"id": "rg-1",
				"title": "Discovery",
				"primary-type": "Album",
				"first-release-date": "2001-03-12",
				"artist-credit": [{"name": "Daft Punk", "artist": {"id": "art-1", "name": "Daft Punk"}}],
				"releases": [
					{"id": "rel-promo", "title": "Discovery Promo", "status": "Promotion", "date": "2001-02-01"},
					{"id": "rel-official", "title": "Discovery", "status": "Official", "date": "2001-03-12"}
				]
			}`))
		case r.URL.Path == "/ws/2/release/rel-official":
			_, _ = w.Write([]byte(`{
				"id": "rel-official",
				"title": "Discovery",
				"date": "2001-03-12",
				"artist-credit": [{"name": "Daft Punk", "artist": {"id": "art-1", "name": "Daft Punk"}}],
				"label-info": [{"label": {"name": "Virgin Records"}}],
				"media": [
					{
						"position": 1,
						"tracks": [
							{
								"id": "tr-1",
								"position": 1,
								"title": "One More Time",
								"length": 320000,
								"recording": {"id": "rec-1", "title": "One More Time", "length": 320000, "isrcs": ["GBDUW0000053"]}
							},
							{
								"id": "tr-2",
								"position": 2,
								"title": "Aerodynamic",
								"length": 207000,
								"recording": {"id": "rec-2", "title": "Aerodynamic", "length": 207000, "isrcs": ["GBDUW0000054"]}
							}
						]
					}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "mb.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	client := NewMusicBrainzClient(srv.URL+"/ws/2", srv.URL+"/caa", NewRateLimitedHTTPClient("0.3.0-test", srv.Client()), library.NewMetadataCache(db))

	// Search
	artists, err := client.SearchArtists(context.Background(), "Daft Punk", 5)
	if err != nil || len(artists) != 1 || artists[0].MBID != "art-1" {
		t.Fatalf("SearchArtists unexpected: %+v err=%v", artists, err)
	}
	albums, err := client.SearchReleaseGroups(context.Background(), "Discovery", 5)
	if err != nil || len(albums) != 1 || albums[0].ReleaseGroupMBID != "rg-1" {
		t.Fatalf("SearchReleaseGroups unexpected: %+v err=%v", albums, err)
	}
	tracks, err := client.SearchRecordings(context.Background(), "One More Time", 5)
	if err != nil || len(tracks) != 1 || tracks[0].ISRC != "GBDUW0000053" {
		t.Fatalf("SearchRecordings unexpected: %+v err=%v", tracks, err)
	}

	// Artist discography categorization
	artist, err := client.GetArtist(context.Background(), "art-1")
	if err != nil {
		t.Fatalf("GetArtist failed: %v", err)
	}
	if len(artist.Albums) != 2 || artist.Albums[0].Title != "Random Access Memories" {
		t.Fatalf("expected 2 studio albums sorted newest-first, got %+v", artist.Albums)
	}
	if len(artist.SinglesAndEPs) != 2 {
		t.Fatalf("expected 2 singles/EPs, got %+v", artist.SinglesAndEPs)
	}
	if len(artist.Compilations) != 1 || artist.Compilations[0].Title != "Musique Vol. 1" {
		t.Fatalf("expected 1 compilation, got %+v", artist.Compilations)
	}
	if len(artist.LiveAlbums) != 1 || artist.LiveAlbums[0].Title != "Alive 2007" {
		t.Fatalf("expected 1 live album, got %+v", artist.LiveAlbums)
	}
	if len(artist.Genres) != 2 || artist.Genres[0] != "electronic" {
		t.Fatalf("unexpected genres: %+v", artist.Genres)
	}

	// Album preferred official release + tracklist
	album, err := client.GetAlbum(context.Background(), "rg-1")
	if err != nil {
		t.Fatalf("GetAlbum failed: %v", err)
	}
	if album.PreferredReleaseMBID != "rel-official" || album.Label != "Virgin Records" {
		t.Fatalf("unexpected album header: %+v", album)
	}
	if len(album.Tracks) != 2 || album.TrackCount != 2 || album.TotalDurationMS != 527000 {
		t.Fatalf("unexpected album tracklist: %+v", album)
	}
	if album.Tracks[0].ISRC != "GBDUW0000053" || album.Tracks[1].TrackNumber != 2 {
		t.Fatalf("unexpected tracks: %+v", album.Tracks)
	}

	// CAA URL builder
	caaURL := client.CoverArtURL("release-group", "rg-1", 500)
	if !strings.HasSuffix(caaURL, "/caa/release-group/rg-1/front-500") {
		t.Fatalf("unexpected CAA URL: %q", caaURL)
	}
}
