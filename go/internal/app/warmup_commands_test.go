package app

import (
	"testing"
	"time"
)

func TestM15AlbumWarmupCommandWiring(t *testing.T) {
	router, _, cleanup := startM11Router(t, &m11MockDaemon{})
	defer cleanup()

	ok, data, _, _ := callEnvelope(t, router, "album.warmup",
		`{"album_mbid":"rg-m15","album_title":"M15","artist_name":"A","client_token":"w1","album_track_count":1,"tracks":[{"recording_mbid":"rec-1","title":"One","artist_name":"A","album_mbid":"rg-m15"}]}`)
	if !ok {
		t.Fatalf("album.warmup envelope failed: %+v", data)
	}
	if accepted, _ := data["accepted"].(bool); accepted {
		t.Fatalf("warmup should be disabled by default: %+v", data)
	}
	if data["reason"] != "disabled" {
		t.Fatalf("reason = %v want disabled", data["reason"])
	}

	time.Sleep(1100 * time.Millisecond)
	ok, _, _, code := callEnvelope(t, router, "settings.update", `{"playback":{"warm_on_album_view":true}}`)
	if !ok {
		t.Fatalf("settings.update failed: %s", code)
	}
	ok, settingsData, _, _ := callEnvelope(t, router, "settings.get", `{}`)
	if !ok {
		t.Fatal("settings.get failed")
	}
	if playback, ok := settingsData["playback"].(map[string]any); !ok || playback["warm_on_album_view"] != true {
		t.Fatalf("settings.get did not persist warm_on_album_view: %+v", settingsData)
	}
	ok, data, _, _ = callEnvelope(t, router, "album.warmup",
		`{"album_mbid":"rg-m15","album_title":"M15","artist_name":"A","client_token":"w2","album_track_count":1,"tracks":[{"recording_mbid":"rec-1","title":"One","artist_name":"A","album_mbid":"rg-m15"}]}`)
	if !ok {
		t.Fatalf("enabled album.warmup envelope failed: %+v", data)
	}
	if accepted, _ := data["accepted"].(bool); !accepted {
		t.Fatalf("warmup should be accepted after enabling: %+v", data)
	}
	ok, data, _, _ = callEnvelope(t, router, "transfers.summary", `{}`)
	if !ok {
		t.Fatal("transfers.summary failed")
	}
	if _, found := data["warmup"]; !found {
		t.Fatalf("transfers.summary missing warmup counters: %+v", data)
	}
}
