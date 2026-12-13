package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// TestM81PlainLyricsFallback pins the catalog.lyrics outcomes the fullscreen
// karaoke surface depends on: synced lyrics pass through, a plain-only or
// instrumental track degrades gracefully, and provider failures carry stable
// codes so the UI can tell "not found" from "unreachable" and "turned off".
func TestM81PlainLyricsFallback(t *testing.T) {
	t.Parallel()

	var getHits, searchHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/get":
			getHits.Add(1)
			switch r.URL.Query().Get("track_name") {
			case "Plain Only":
				_, _ = w.Write([]byte(`{"id":1,"trackName":"Plain Only","artistName":"Band","instrumental":false,"plainLyrics":"Line one\nLine two","syncedLyrics":""}`))
			case "Instrumental":
				_, _ = w.Write([]byte(`{"id":2,"trackName":"Instrumental","artistName":"Band","instrumental":true}`))
			case "Unknown":
				w.WriteHeader(http.StatusNotFound)
			case "Boom":
				w.WriteHeader(http.StatusInternalServerError)
			default:
				_, _ = w.Write([]byte(`{"id":3,"trackName":"Synced","artistName":"Band","instrumental":false,"plainLyrics":"One\nTwo","syncedLyrics":"[00:02.50]One\n[00:01.00]Two"}`))
			}
		case "/api/search":
			searchHits.Add(1)
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{LRCLIB: server.URL + "/api"}), nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	defer router.Stop()
	ctx := context.Background()

	type lyricsEnvelope struct {
		OK    bool                `json:"ok"`
		Data  metadata.LyricsData `json:"data"`
		Error string              `json:"error"`
		Code  string              `json:"code"`
	}
	call := func(t *testing.T, body string) lyricsEnvelope {
		t.Helper()
		var env lyricsEnvelope
		raw := router.Call(ctx, "catalog.lyrics", []byte(body))
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal catalog.lyrics response: %v (raw=%s)", err, string(raw))
		}
		return env
	}
	query := func(track string) string {
		return `{"artist_name":"Band","track_name":"` + track + `","album_name":"Album"}`
	}

	t.Run("synced lyrics are sorted and plain text is kept", func(t *testing.T) {
		env := call(t, query("Synced"))
		if !env.OK || env.Code != "" {
			t.Fatalf("expected ok response, got %+v", env)
		}
		if len(env.Data.SyncedLines) != 2 {
			t.Fatalf("expected 2 synced lines, got %+v", env.Data.SyncedLines)
		}
		if env.Data.SyncedLines[0].TimestampMS != 1000 || env.Data.SyncedLines[1].TimestampMS != 2500 {
			t.Fatalf("expected sorted timestamps, got %+v", env.Data.SyncedLines)
		}
		if strings.TrimSpace(env.Data.PlainText) == "" {
			t.Fatalf("expected plain text to be preserved, got %+v", env.Data)
		}
	})

	t.Run("cache hit never refetches", func(t *testing.T) {
		before := getHits.Load()
		env := call(t, query("Synced"))
		if !env.OK || len(env.Data.SyncedLines) != 2 {
			t.Fatalf("expected cached synced response, got %+v", env)
		}
		if got := getHits.Load(); got != before {
			t.Fatalf("expected the permanent cache to serve the second lookup, HTTP hits %d -> %d", before, got)
		}
	})

	t.Run("plain-only lyrics degrade", func(t *testing.T) {
		env := call(t, query("Plain Only"))
		if !env.OK {
			t.Fatalf("expected ok response, got %+v", env)
		}
		if len(env.Data.SyncedLines) != 0 {
			t.Fatalf("expected no synced lines, got %+v", env.Data.SyncedLines)
		}
		if env.Data.PlainText != "Line one\nLine two" {
			t.Fatalf("expected plain text, got %q", env.Data.PlainText)
		}
	})

	t.Run("instrumental tracks have no lines", func(t *testing.T) {
		env := call(t, query("Instrumental"))
		if !env.OK || !env.Data.IsInstrumental {
			t.Fatalf("expected instrumental response, got %+v", env)
		}
		if len(env.Data.SyncedLines) != 0 || env.Data.PlainText != "" {
			t.Fatalf("expected no lyrics for an instrumental, got %+v", env.Data)
		}
	})

	t.Run("not found carries a stable code", func(t *testing.T) {
		env := call(t, query("Unknown"))
		if env.OK {
			t.Fatalf("expected a failure envelope, got %+v", env)
		}
		if env.Code != "lyrics_not_found" {
			t.Fatalf("expected lyrics_not_found, got %q (%s)", env.Code, env.Error)
		}
		if searchHits.Load() == 0 {
			t.Fatalf("expected the /search fallback to be attempted")
		}
	})

	t.Run("provider failure carries a stable code", func(t *testing.T) {
		env := call(t, query("Boom"))
		if env.OK {
			t.Fatalf("expected a failure envelope, got %+v", env)
		}
		if env.Code != "lyrics_unavailable" {
			t.Fatalf("expected lyrics_unavailable, got %q (%s)", env.Code, env.Error)
		}
	})

	t.Run("missing query fields are invalid arguments", func(t *testing.T) {
		env := call(t, `{"artist_name":"Band"}`)
		if env.OK || env.Code != "invalid_argument" {
			t.Fatalf("expected invalid_argument, got %+v", env)
		}
	})

	t.Run("disabled provider is reported", func(t *testing.T) {
		raw := router.Call(ctx, "settings.update", []byte(`{"metadata":{"lrclib_enabled":false}}`))
		var update struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(raw, &update); err != nil || !update.OK {
			t.Fatalf("settings.update failed: %s", string(raw))
		}
		env := call(t, query("Synced"))
		if env.OK || env.Code != "lyrics_provider_disabled" {
			t.Fatalf("expected lyrics_provider_disabled, got %+v", env)
		}
	})
}
