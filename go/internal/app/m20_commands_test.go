package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func TestM20SourcePinDownloadsListVerifyRemove(t *testing.T) {
	base := t.TempDir()
	r := NewRouter(Config{LogLevel: "error", ConfigDir: filepath.Join(base, "config"), CacheDir: filepath.Join(base, "cache"), DisableDaemon: true}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()

	audio := []byte(strings.Repeat("ogg-audio-", 2048))
	copy(audio, "OggS")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(audio) }))
	defer srv.Close()

	tracks := []metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist", AlbumTitle: "Album"}}
	sess, err := r.sourceSessions.Create(albumKeyFor("alb-1", "", "Album"), "alb-1", "tok", tracks, resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
		SourceID: "src_1", ReleaseTitle: "Album", Tier: 1, Visibility: "LOCAL", TotalTracks: 1,
		MatchedTracks: 1, Percent: 100, CoverageComplete: true, Downloadable: true,
		TrackCandidates: map[string]resolvers.StreamCandidate{"rec-1": {
			CandidateID: "cand-1", Tier: 1, StreamURL: srv.URL, FileName: "one.ogg", SizeBytes: uint64(len(audio)),
		}},
	}}})
	if err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"scope_type": "album", "scope_id": "alb-1",
		"source_session_id": sess.ID, "album_source_id": "src_1",
		"tracks": []map[string]any{{"recording_mbid": "rec-1", "title": "One", "artist_name": "Artist", "album_title": "Album"}},
	})
	env := r.Call(context.Background(), "offline.pin", payload)
	var pin struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &pin); err != nil || !pin.OK {
		t.Fatalf("pin env=%s", env)
	}
	if pin.Data["download_id"] == nil || pin.Data["pinned_count"].(float64) != 1 {
		t.Fatalf("pin data=%+v", pin.Data)
	}

	env = r.Call(context.Background(), "transfers.list", []byte(`{"tab":"completed"}`))
	var list struct {
		OK   bool `json:"ok"`
		Data struct {
			Rows []map[string]any `json:"rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal(env, &list); err != nil || !list.OK || len(list.Data.Rows) != 1 {
		t.Fatalf("list env=%s", env)
	}
	id := list.Data.Rows[0]["download_id"].(string)
	env = r.Call(context.Background(), "transfers.verify", []byte(`{"download_id":"`+id+`"}`))
	var verify struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &verify); err != nil || !verify.OK || verify.Data["verification_state"] != "verified" {
		t.Fatalf("verify env=%s", env)
	}
	env = r.Call(context.Background(), "transfers.removeOffline", []byte(`{"download_id":"`+id+`","confirm":true}`))
	var remove struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &remove); err != nil || !remove.OK {
		t.Fatalf("remove env=%s", env)
	}
	if remove.Data["removed_pins"].(float64) != 1 {
		t.Fatalf("remove data=%+v", remove.Data)
	}
}

func TestM20AlbumSourcesResolveEmptyIsHermetic(t *testing.T) {
	base := t.TempDir()
	r := NewRouter(Config{LogLevel: "error", ConfigDir: filepath.Join(base, "config"), CacheDir: filepath.Join(base, "cache"), DisableDaemon: true}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	payload, _ := json.Marshal(map[string]any{
		"album_mbid": "alb-1", "album_title": "Album", "artist_name": "Artist", "client_token": "t1",
		"tracks":           []map[string]any{{"recording_mbid": "rec-1", "title": "One", "artist_name": "Artist", "album_title": "Album"}},
		"include_external": false,
	})
	env := r.Call(context.Background(), "album.sources.resolve", payload)
	var out struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &out); err != nil || !out.OK {
		t.Fatalf("resolve env=%s", env)
	}
	if out.Data["session_id"] == nil || out.Data["sources"] == nil {
		t.Fatalf("resolve data=%+v", out.Data)
	}
	if _, ok := out.Data["sources"].([]any); !ok {
		t.Fatalf("sources type %T", out.Data["sources"])
	}
}

func TestM20CancelCommandKeepsTempClean(t *testing.T) {
	base := t.TempDir()
	r := NewRouter(Config{LogLevel: "error", ConfigDir: filepath.Join(base, "config"), CacheDir: filepath.Join(base, "cache"), DisableDaemon: true}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		_, _ = w.Write([]byte(strings.Repeat("x", 1024)))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-block:
		case <-req.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)
	tracks := []metadata.TrackMeta{{RecordingMBID: "rec-c", Title: "Cancel", ArtistName: "A", AlbumTitle: "Album"}}
	sess, err := r.sourceSessions.Create(albumKeyFor("alb-c", "", "Album"), "alb-c", "tok", tracks, resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
		SourceID: "src_1", ReleaseTitle: "Album", Tier: 1, TotalTracks: 1, MatchedTracks: 1, Percent: 100,
		Downloadable: true, TrackCandidates: map[string]resolvers.StreamCandidate{"rec-c": {
			CandidateID: "cand-c", Tier: 1, StreamURL: srv.URL, FileName: "c.ogg", SizeBytes: 1048576,
		}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{
		"scope_type": "album", "scope_id": "alb-c", "source_session_id": sess.ID, "album_source_id": "src_1",
		"tracks": []map[string]any{{"recording_mbid": "rec-c", "title": "Cancel", "artist_name": "A", "album_title": "Album"}},
	})
	pinDone := make(chan []byte, 1)
	go func() { pinDone <- r.Call(context.Background(), "offline.pin", payload) }()
	time.Sleep(120 * time.Millisecond)
	env := r.Call(context.Background(), "offline.cancel", []byte(`{"scope_type":"album","scope_id":"alb-c"}`))
	var cres struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &cres); err != nil || !cres.OK || cres.Data["canceled"] != true {
		t.Fatalf("cancel env=%s", env)
	}
	select {
	case raw := <-pinDone:
		var pres struct {
			OK   bool           `json:"ok"`
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(raw, &pres)
		if !pres.OK {
			t.Fatalf("pin env=%s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pin did not return after cancel")
	}
	entries, _ := os.ReadDir(filepath.Join(base, "cache"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp left: %s", e.Name())
		}
	}
}
