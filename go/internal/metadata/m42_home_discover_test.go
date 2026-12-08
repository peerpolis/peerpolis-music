package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestM42HomeDiscoverShelvesToggleAndFilter(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/lb/1/stats/sitewide/release-groups":
			switch r.URL.Query().Get("range") {
			case "all_time":
				_, _ = w.Write([]byte(`{"payload":{"release_groups":[{"release_group_mbid":"rg-all-1","release_group_name":"OK Computer","artist_name":"Radiohead","artist_mbids":["art-rh"],"listen_count":990000}]}}`))
			case "this_month":
				_, _ = w.Write([]byte(`{"payload":{"release_groups":[{"release_group_mbid":"rg-mo-1","release_group_name":"Random Access Memories","artist_name":"Daft Punk","artist_mbids":["art-dp"],"listen_count":150000}]}}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/lb/1/explore/fresh-releases/":
			_, _ = w.Write([]byte(`{"payload":{"releases":[{"release_mbid":"rel-fr-1","release_group_mbid":"rg-fr-1","release_name":"Obscure Tape","artist_credit_name":"Unknown","artist_mbids":["art-u"],"release_date":"2026-11-20","caa_release_mbid":"rel-fr-1"}]}}`))
		case "/mb/release-group":
			q := r.URL.Query().Get("query")
			if strings.Contains(q, `tag:"jazz"`) {
				_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-jazz-1","title":"Kind of Blue","primary-type":"Album","first-release-date":"1959-08-17","artist-credit":[{"name":"Miles Davis","artist":{"id":"art-md","name":"Miles Davis"}}]}]}`))
				return
			}
			if strings.Contains(q, `1980-01-01 TO 1989-12-31`) {
				_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-80s-1","title":"Remain in Light","primary-type":"Album","first-release-date":"1980-10-08","artist-credit":[{"name":"Talking Heads","artist":{"id":"art-th","name":"Talking Heads"}}]}]}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cache := library.NewMetadataCache(db)

	agg := NewAggregator(AggregatorOptions{
		Endpoints: Endpoints{
			MusicBrainz:     srv.URL + "/mb",
			CoverArtArchive: srv.URL + "/caa",
			ListenBrainz:    srv.URL + "/lb",
			LRCLIB:          srv.URL + "/lrc",
		},
		Settings: config.MetadataSettings{
			MusicBrainzEnabled:     true,
			ListenBrainzEnabled:    true,
			CoverArtArchiveEnabled: false,
		},
		HomeDiscover: config.HomeDiscoverSettings{
			FreshReleasesEnabled:   false,
			PopularAllTimeEnabled:  true,
			PopularMonthEnabled:    true,
			PopularByGenreEnabled:  true,
			SelectedGenre:          "jazz",
			PopularByDecadeEnabled: true,
			SelectedDecade:         1980,
		},
		Cache: cache,
	})

	feed, err := agg.GetHome(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Shelves) != 4 {
		t.Fatalf("expected 4 configured shelves (no fresh), got %d: %+v", len(feed.Shelves), feed.Shelves)
	}
	wantIDs := []string{"popular-all-time", "popular-month", "popular-genre", "popular-decade"}
	for i, want := range wantIDs {
		if feed.Shelves[i].ID != want {
			t.Fatalf("shelf[%d] = %q, want %q", i, feed.Shelves[i].ID, want)
		}
	}
	if feed.Shelves[2].Title != "Popular in Jazz" || feed.Shelves[2].Items[0].Title != "Kind of Blue" {
		t.Fatalf("unexpected genre shelf: %+v", feed.Shelves[2])
	}
	if feed.Shelves[3].Title != "Popular in the 1980s" || feed.Shelves[3].Items[0].Title != "Remain in Light" {
		t.Fatalf("unexpected decade shelf: %+v", feed.Shelves[3])
	}

	// Second call hits SQLite cache for all 4 shelves (zero new HTTP requests).
	hitsBefore := hits.Load()
	cachedFeed, err := agg.GetHome(context.Background())
	if err != nil || len(cachedFeed.Shelves) != 4 {
		t.Fatalf("cached GetHome failed: len=%d err=%v", len(cachedFeed.Shelves), err)
	}
	if hits.Load() != hitsBefore {
		t.Fatalf("expected second GetHome to hit SQLite cache, HTTP hits rose %d -> %d", hitsBefore, hits.Load())
	}

	// Disabling all shelves returns 0 shelves cleanly (respecting user toggle-off).
	agg.UpdateHomeDiscover(config.HomeDiscoverSettings{
		SelectedGenre:  "jazz",
		SelectedDecade: 1980,
	})
	emptyFeed, err := agg.GetHome(context.Background())
	if err != nil || len(emptyFeed.Shelves) != 0 {
		t.Fatalf("expected 0 shelves when all toggles off, got %+v err=%v", emptyFeed.Shelves, err)
	}

	// Turning only FreshReleasesEnabled on exposes listenbrainz-fresh on demand.
	agg.UpdateHomeDiscover(config.HomeDiscoverSettings{
		FreshReleasesEnabled: true,
		SelectedGenre:        "jazz",
		SelectedDecade:       1980,
	})
	freshFeed, err := agg.GetHome(context.Background())
	if err != nil || len(freshFeed.Shelves) != 1 || freshFeed.Shelves[0].ID != "listenbrainz-fresh" {
		t.Fatalf("expected only listenbrainz-fresh, got %+v err=%v", freshFeed.Shelves, err)
	}
}
