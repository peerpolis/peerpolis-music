package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM42RouterSettingsUpdateAndCatalogHomeShelves(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lb/1/stats/sitewide/release-groups":
			rangeParam := r.URL.Query().Get("range")
			_, _ = w.Write([]byte(`{"payload":{"release_groups":[{"release_group_mbid":"rg-` + rangeParam + `","release_group_name":"Popular ` + rangeParam + `","artist_name":"Popular Artist","artist_mbids":["art-p"]}]}}`))
		case "/lb/1/explore/fresh-releases/":
			_, _ = w.Write([]byte(`{"payload":{"releases":[{"release_mbid":"rel-fr","release_group_mbid":"rg-fr","release_name":"Fresh Album","artist_credit_name":"Indie","artist_mbids":["art-i"]}]}}`))
		case "/mb/release-group":
			q := r.URL.Query().Get("query")
			if strings.Contains(q, `tag:"electronic"`) {
				_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-elec","title":"Homework","primary-type":"Album","first-release-date":"1997-01-20","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-dp","name":"Daft Punk"}}]}]}`))
				return
			}
			if strings.Contains(q, `2000-01-01 TO 2009-12-31`) {
				_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-2000s","title":"Kid A","primary-type":"Album","first-release-date":"2000-10-02","artist-credit":[{"name":"Radiohead","artist":{"id":"art-rh","name":"Radiohead"}}]}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"release-groups":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := isolatedConfig(t, metadata.Endpoints{
		MusicBrainz:  srv.URL + "/mb",
		ListenBrainz: srv.URL + "/lb",
	})
	router := NewRouter(cfg, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// Update home_discover preferences via settings.update
	rawUpd := router.Call(context.Background(), "settings.update", []byte(`{
		"home_discover": {
			"fresh_releases_enabled": false,
			"popular_all_time_enabled": true,
			"popular_month_enabled": true,
			"popular_by_genre_enabled": true,
			"selected_genre": "electronic",
			"popular_by_decade_enabled": true,
			"selected_decade": 2000
		}
	}`))
	var updEnv Envelope
	if err := json.Unmarshal(rawUpd, &updEnv); err != nil || !updEnv.OK {
		t.Fatalf("settings.update failed: %s", string(rawUpd))
	}

	rawHome := router.Call(context.Background(), "catalog.home", []byte(`{}`))
	var homeEnv struct {
		OK   bool              `json:"ok"`
		Data metadata.HomeFeed `json:"data"`
	}
	if err := json.Unmarshal(rawHome, &homeEnv); err != nil || !homeEnv.OK {
		t.Fatalf("catalog.home failed: %s", string(rawHome))
	}
	if len(homeEnv.Data.Shelves) != 4 {
		t.Fatalf("expected 4 configured shelves, got %d (%+v)", len(homeEnv.Data.Shelves), homeEnv.Data.Shelves)
	}
	if homeEnv.Data.Config.FreshReleasesEnabled {
		t.Fatalf("expected fresh_releases_enabled=false")
	}
	if homeEnv.Data.Shelves[2].Title != "Popular in Electronic" || homeEnv.Data.Shelves[3].Title != "Popular in the 2000s" {
		t.Fatalf("unexpected configured shelf titles: %+v / %+v", homeEnv.Data.Shelves[2].Title, homeEnv.Data.Shelves[3].Title)
	}
}
