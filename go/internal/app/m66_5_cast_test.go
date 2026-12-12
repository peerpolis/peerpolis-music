package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
)

// UI M66.7: selecting a device connects immediately; the first start loads on
// the same session instead of relaunching the receiver.
func TestM66_7ConnectCommandThenStartLoads(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _, _, _ := m661Router(t, fake, nil, mdns, conn)

	callM66(t, r, "cast.discover", map[string]any{})
	connected := decodeM66[struct {
		Connected  bool   `json:"connected"`
		DeviceName string `json:"device_name"`
	}](t, callM66(t, r, "cast.connect", map[string]any{"device_udn": m661ChromecastID}), "connect")
	if !connected.Connected || connected.DeviceName != "Living Room TV" {
		t.Fatalf("connect = %+v", connected)
	}
	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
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
	types := conn.Types()
	if countString(types, "LOAD") != 1 {
		t.Fatalf("LOAD count = %d", countString(types, "LOAD"))
	}
	if countString(types, "LAUNCH") != 1 {
		t.Fatalf("LAUNCH count = %d (receiver relaunched)", countString(types, "LAUNCH"))
	}
}

func countString(values []string, want string) int {
	count := 0
	for _, value := range values {
		if value == want {
			count++
		}
	}
	return count
}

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

func TestM66_9StatusKeepsSessionAfterTrackEnd(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _, session, _ := m661Router(t, fake, nil, mdns, conn)
	session.SetPollInterval(10 * time.Millisecond)
	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	})
	conn.SetState("IDLE", "FINISHED")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status := decodeM66[castStatusResponse](t, callM66(t, r, "cast.status", map[string]any{}), "status")
		if status.Session.State == cast.StateIdle && status.Session.DeviceName == "Living Room TV" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("cast.status lost the connected session after track end")
}
