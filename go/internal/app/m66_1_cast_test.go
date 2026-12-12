package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	casttest "github.com/peerpolis/peerpolis-music/go/internal/cast/casttest"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	vcast "github.com/vishen/go-chromecast/cast"
)

// UI M66.1 command-layer tests: Chromecast discovery, gate split, dispatch and
// the shared M66 handoff invariants, all with a fake CASTV2 transport.

const m661ChromecastID = "abababababababababababababababab"

type fakeCastMDNS struct {
	mu      sync.Mutex
	devices []cast.Device
	err     error
	calls   int
}

func (f *fakeCastMDNS) Browse(context.Context, time.Duration) ([]cast.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return append([]cast.Device(nil), f.devices...), f.err
}

func (f *fakeCastMDNS) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func m661ChromecastDevice() cast.Device {
	return cast.Device{
		Kind:     cast.KindChromecast,
		UDN:      m661ChromecastID,
		Name:     "Living Room TV",
		Model:    "Chromecast",
		IP:       "192.168.1.60",
		Addr:     "192.168.1.60:8009",
		LastSeen: time.Now(),
		MaxAge:   30 * time.Minute,
	}
}

func m661Router(t *testing.T, fake castRPCClient, ssdp cast.Searcher, mdns chromecast.Discoverer, conn *chromecasttest.FakeConn) (*Router, *castManager, *chromecast.Session, *m66EventSink) {
	t.Helper()
	sink := &m66EventSink{}
	mgr := newCastManager(fake, nil, nil, sink.emit)
	if ssdp != nil {
		mgr.searcher = ssdp
	} else {
		// Keep tests hermetic: never browse the real SSDP network.
		mgr.searcher = &casttest.Searcher{}
	}
	if mdns != nil {
		mgr.mdns = mdns
	}
	var session *chromecast.Session
	if conn != nil {
		session = chromecast.NewSession(mgr.onEvent, time.Now, func() vcast.Conn { return conn })
		session.SetTimeouts(300*time.Millisecond, 800*time.Millisecond)
		mgr.chrome = session
	}
	r := &Router{castMgr: mgr, started: true, ctx: context.Background()}
	t.Cleanup(func() { mgr.Close() })
	return r, mgr, session, sink
}

func TestM66_1ChromecastHandoffKeepsPosition(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	// dlna=false: the gate must still allow Chromecast.
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, session, _ := m661Router(t, fake, nil, mdns, conn)
	if session != nil {
		session.SetPollInterval(2 * time.Second)
	}

	discovered := decodeM66[struct {
		Devices    []castDeviceView `json:"devices"`
		Capability castGate         `json:"capability"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if len(discovered.Devices) != 1 {
		t.Fatalf("devices = %+v", discovered.Devices)
	}
	device := discovered.Devices[0]
	if device.Kind != cast.KindChromecast || device.KindLabel != "Chromecast" {
		t.Fatalf("device = %+v", device)
	}
	if !discovered.Capability.Supported || !discovered.Capability.Backends[cast.KindChromecast].Supported {
		t.Fatalf("capability = %+v", discovered.Capability)
	}
	dlnaGate := discovered.Capability.Backends[cast.KindDLNA]
	if dlnaGate.Supported || dlnaGate.Reason != "dlna_disabled" {
		t.Fatalf("dlna gate = %+v", dlnaGate)
	}

	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": device.UDN,
		"track":      m66Track(),
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("prepare = %+v", prepared)
	}

	started := decodeM66[struct {
		Started    bool   `json:"started"`
		DeviceName string `json:"device_name"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   device.UDN,
		"position_ms":  87_400,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatalf("start = %+v", started)
	}

	expectedURL := media.URL + "/media/tr" + strings.TrimPrefix(fake.items[m66ContentID].GetItemId(), "itm_")
	if got := conn.URL(); got != expectedURL {
		t.Fatalf("contentId = %q, want %q", got, expectedURL)
	}
	if got := conn.ContentType(); got != "audio/flac" {
		t.Fatalf("contentType = %q", got)
	}
	metadata := conn.Metadata()
	if metadata["title"] != "Song A" || metadata["artist"] != "Artist A" || metadata["subtitle"] != "Test Album" {
		t.Fatalf("metadata = %+v", metadata)
	}
	load, _ := conn.Find("LOAD")
	current, _ := load.Payload["currentTime"].(float64)
	if int(current) != 87 {
		t.Fatalf("LOAD currentTime = %v, want 87", load.Payload["currentTime"])
	}

	status := decodeM66[castStatusResponse](t, callM66(t, r, "cast.status", map[string]any{}), "status")
	if status.Session.State != cast.StateActive || status.Session.PositionMS != 87_400 {
		t.Fatalf("status = %+v", status.Session)
	}

	paused := decodeM66[struct {
		OK        bool   `json:"ok"`
		Transport string `json:"transport"`
	}](t, callM66(t, r, "cast.transport", map[string]any{"action": "pause"}), "pause")
	if !paused.OK || paused.Transport != "PAUSED" {
		t.Fatalf("pause = %+v", paused)
	}
	if _, ok := conn.Find("PAUSE"); !ok {
		t.Fatalf("PAUSE not sent: %v", conn.Types())
	}

	stopped := decodeM66[struct {
		Stopped        bool  `json:"stopped"`
		LastPositionMS int64 `json:"last_position_ms"`
	}](t, callM66(t, r, "cast.stop", map[string]any{"reason": "user"}), "stop")
	if !stopped.Stopped {
		t.Fatalf("stop = %+v", stopped)
	}
	if diff := stopped.LastPositionMS - 87_000; diff < -1000 || diff > 1000 {
		t.Fatalf("last = %d", stopped.LastPositionMS)
	}
	if mgr.activeSession().Active() {
		t.Fatal("session still active after stop")
	}
	if !conn.Closed() {
		t.Fatal("connection not closed after stop")
	}
}

func TestM66_1ChromecastFailureFallsBackLocally(t *testing.T) {
	t.Parallel()

	t.Run("load rejected", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		conn.RejectLoad = true
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		started := decodeM66[struct {
			Started            bool   `json:"started"`
			Code               string `json:"code"`
			FallbackPositionMS int64  `json:"fallback_position_ms"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"position_ms":  87_400,
			"local_paused": true,
		}), "start")
		if started.Started || started.Code != "renderer_rejected_load" {
			t.Fatalf("start = %+v", started)
		}
		if started.FallbackPositionMS != 87_400 {
			t.Fatalf("fallback = %d", started.FallbackPositionMS)
		}
	})

	t.Run("media not served", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusNotFound)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			Castable bool   `json:"castable"`
			Reason   string `json:"reason"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		if prepared.Castable || prepared.Reason != "media_not_found" {
			t.Fatalf("prepare = %+v", prepared)
		}
		if conn.Started() {
			t.Fatal("device was contacted before the media preflight")
		}
	})

	t.Run("local not paused", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		started := decodeM66[struct {
			Started bool   `json:"started"`
			Code    string `json:"code"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"position_ms":  1_000,
			"local_paused": false,
		}), "start")
		if started.Started || started.Code != "local_playing" {
			t.Fatalf("start = %+v", started)
		}
		if conn.Started() {
			t.Fatal("device was dialed without a local pause")
		}
	})
}

func TestM66_1ChromecastLostAndEnded(t *testing.T) {
	t.Parallel()

	t.Run("lost", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, session, sink := m661Router(t, fake, nil, mdns, conn)
		session.SetPollInterval(10 * time.Millisecond)
		session.SetTimeouts(30*time.Millisecond, 200*time.Millisecond)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"position_ms":  42_000,
			"local_paused": true,
		})
		conn.SetSilent(true)
		ev := sink.waitState(t, "lost", 3*time.Second)
		if ev["error_code"] != "renderer_lost" {
			t.Fatalf("lost = %+v", ev)
		}
	})

	t.Run("finished", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, session, sink := m661Router(t, fake, nil, mdns, conn)
		session.SetPollInterval(10 * time.Millisecond)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"position_ms":  10_000,
			"local_paused": true,
		})
		conn.SetState("IDLE", "FINISHED")
		ev := sink.waitState(t, "ended", 3*time.Second)
		if ev["ended_reason"] != cast.EndedTrackEnd {
			t.Fatalf("ended = %+v", ev)
		}
	})
}

func TestM66_1ChromecastDiscoveryAndGate(t *testing.T) {
	t.Parallel()

	t.Run("chromecast only", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.info.DlnaEnabled = false
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		env := callM66(t, r, "cast.discover", map[string]any{})
		var payload struct {
			Devices    []castDeviceView `json:"devices"`
			Capability castGate         `json:"capability"`
		}
		if err := json.Unmarshal(env.Data, &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !payload.Capability.Supported {
			t.Fatalf("capability = %+v", payload.Capability)
		}
		if payload.Capability.Backends[cast.KindDLNA].Reason != "dlna_disabled" {
			t.Fatalf("dlna gate = %+v", payload.Capability.Backends[cast.KindDLNA])
		}
		if len(payload.Devices) != 1 || payload.Devices[0].Kind != cast.KindChromecast {
			t.Fatalf("devices = %+v", payload.Devices)
		}
	})

	t.Run("media server disabled", func(t *testing.T) {
		t.Parallel()
		fake := &fakeCastDaemon{connected: true, info: &pbv1.MediaServerStatus{Enabled: false}}
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		env := callM66(t, r, "cast.discover", map[string]any{})
		var payload struct {
			Capability castGate         `json:"capability"`
			Devices    []castDeviceView `json:"devices"`
		}
		if err := json.Unmarshal(env.Data, &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload.Capability.Supported || payload.Capability.Reason != "media_server_disabled" {
			t.Fatalf("capability = %+v", payload.Capability)
		}
		if len(payload.Devices) != 0 {
			t.Fatalf("devices = %+v", payload.Devices)
		}
		if mdns.Calls() != 0 {
			t.Fatal("mDNS browsed behind a failed gate")
		}
	})

	t.Run("both transports merged", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		defer renderer.Close()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, searcher, mdns, conn)
		discovered := decodeM66[struct {
			Devices []castDeviceView `json:"devices"`
		}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
		if len(discovered.Devices) != 2 {
			t.Fatalf("devices = %+v", discovered.Devices)
		}
		kinds := map[string]int{}
		for _, device := range discovered.Devices {
			kinds[device.Kind]++
		}
		if kinds[cast.KindDLNA] != 1 || kinds[cast.KindChromecast] != 1 {
			t.Fatalf("kinds = %+v", kinds)
		}
	})
}

func TestM66_1NoDuplicatePlayback(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
	callM66(t, r, "cast.discover", map[string]any{})

	first := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   first.PrepareID,
		"position_ms":  1_000,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("first start failed")
	}

	second := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
	again := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   second.PrepareID,
		"position_ms":  2_000,
		"local_paused": true,
	}), "start")
	if again.Started || again.Code != "already_casting" {
		t.Fatalf("second start = %+v", again)
	}
	loads := 0
	for _, kind := range conn.Types() {
		if kind == "LOAD" {
			loads++
		}
	}
	if loads != 1 {
		t.Fatalf("LOAD count = %d", loads)
	}
}
