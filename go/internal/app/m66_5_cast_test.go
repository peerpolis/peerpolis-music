package app

import (
	"net/http"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
)

// UI M66.5: a track that is playing locally but is not in the shared library is
// registered with the core cast proxy and handed to the receiver.
func TestM66_5NonLibraryTrackUsesCastProxy(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.streamPath = "/cast/tok123"
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _, _, _ := m661Router(t, fake, nil, mdns, conn)

	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":        "Streamed Song",
			"artist_name":  "Streamed Artist",
			"album_title":  "Streamed Album",
			"duration_ms":  180000,
			"stream_url":   "http://127.0.0.1:17420/stream/youtube/token",
			"content_type": "audio/ogg",
		},
	}), "prepare")
	if !prepared.Castable {
		t.Fatal("non-library track was not castable")
	}
	if len(fake.streamCalls) != 1 {
		t.Fatalf("RegisterCastStream calls = %d", len(fake.streamCalls))
	}
	if got := fake.streamCalls[0].GetStreamUrl(); got != "http://127.0.0.1:17420/stream/youtube/token" {
		t.Fatalf("stream_url = %q", got)
	}
	if got := fake.streamCalls[0].GetContentType(); got != "audio/ogg" {
		t.Fatalf("content_type = %q", got)
	}

	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("start failed")
	}
	if got := conn.URL(); got != media.URL+"/cast/tok123" {
		t.Fatalf("contentId = %q, want %q", got, media.URL+"/cast/tok123")
	}
	if got := conn.ContentType(); got != "audio/ogg" {
		t.Fatalf("contentType = %q", got)
	}
	if got := conn.Metadata()["title"]; got != "Streamed Song" {
		t.Fatalf("metadata title = %v", got)
	}
}
