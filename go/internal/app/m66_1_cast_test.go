package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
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
	firstDev := m661ChromecastDevice()
	secondDev := m661ChromecastDevice()
	secondDev.UDN = strings.Repeat("cd", 16)
	secondDev.Name = "Bedroom TV"
	secondDev.IP = "192.168.1.61"
	secondDev.Addr = "192.168.1.61:8009"
	mdns := &fakeCastMDNS{devices: []cast.Device{firstDev, secondDev}}
	conn := chromecasttest.NewFakeConn()
	r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
	callM66(t, r, "cast.discover", map[string]any{})

	first := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": firstDev.UDN, "track": m66Track()}), "prepare")
	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   first.PrepareID,
		"device_udn":   firstDev.UDN,
		"position_ms":  1_000,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("first start failed")
	}

	// Starting on a *different* device while already casting must be refused.
	otherPrep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": secondDev.UDN, "track": m66Track()}), "prepare other")
	otherStart := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   otherPrep.PrepareID,
		"device_udn":   secondDev.UDN,
		"position_ms":  2_000,
		"local_paused": true,
	}), "start other")
	if otherStart.Started || otherStart.Code != "already_casting" {
		t.Fatalf("second device start = %+v, want already_casting", otherStart)
	}

	// UI M66.11: starting a replacement track on the *same* connected device
	// seamlessly replaces media in-session via LOAD without closing CC1AD845.
	samePrep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": firstDev.UDN, "track": m66Track()}), "prepare same")
	sameStart := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   samePrep.PrepareID,
		"device_udn":   firstDev.UDN,
		"position_ms":  2_000,
		"local_paused": true,
	}), "start same")
	if !sameStart.Started {
		t.Fatalf("same-device in-session start = %+v, want Started=true", sameStart)
	}
	loads, closes, launches := 0, 0, 0
	for _, kind := range conn.Types() {
		switch kind {
		case "LOAD":
			loads++
		case "CLOSE":
			closes++
		case "LAUNCH":
			launches++
		}
	}
	if loads != 2 || closes != 0 || launches != 1 {
		t.Fatalf("types = %v (loads=%d closes=%d launches=%d, want 2/0/1)", conn.Types(), loads, closes, launches)
	}
}

func TestM66_11AppStatusConnectedAndQueueStopKeepsReceiver(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	dev := m661ChromecastDevice()
	mdns := &fakeCastMDNS{devices: []cast.Device{dev}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
	callM66(t, r, "cast.discover", map[string]any{})

	// Connect-first leaves session idle but connected.
	connResp := decodeM66[struct {
		Connected bool `json:"connected"`
	}](t, callM66(t, r, "cast.connect", map[string]any{"device_udn": dev.UDN}), "connect")
	if !connResp.Connected {
		t.Fatal("cast.connect failed")
	}

	// Even if activeKind were cleared, activeSession() honors chrome.Connected()
	// and cast.status reports connected: true with device_udn.
	mgr.mu.Lock()
	mgr.activeKind = ""
	mgr.mu.Unlock()
	status := decodeM66[castStatusResponse](t, callM66(t, r, "cast.status", map[string]any{}), "status")
	if !status.Session.Connected || status.Session.DeviceUDN != dev.UDN {
		t.Fatalf("status.Session = %+v, want connected=true device_udn=%s", status.Session, dev.UDN)
	}

	// Start playback then send cast.stop("queue"): must NOT close CC1AD845.
	prep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": dev.UDN, "track": m66Track()}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prep.PrepareID,
		"device_udn":   dev.UDN,
		"position_ms":  5_000,
		"local_paused": true,
	})
	callM66(t, r, "cast.stop", map[string]any{"reason": "queue"})
	if conn.Closed() {
		t.Fatal("cast.stop(\"queue\") closed the Chromecast connection")
	}
	if !mgr.chrome.Connected() {
		t.Fatal("cast.stop(\"queue\") disconnected Chromecast session")
	}
}

type m6610RoundTripFunc func(*http.Request) (*http.Response, error)

func (fn m6610RoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestM66_10PickCastMediaBaseUsesSubnetMaskAndGateProbesAllLANURLs(t *testing.T) {
	t.Parallel()
	// First advertised URL is an unreachable virtual bridge; second is reachable.
	fake := m66FakeDaemon("http://172.17.0.1:17424")
	fake.info.LanUrls = []string{"http://172.17.0.1:17424", "http://192.168.100.10:17424"}
	fake.info.DlnaEnabled = false
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, chromecasttest.NewFakeConn())
	mgr.http = &http.Client{
		Transport: m6610RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "192.168.100.10:17424" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("")),
					Header:     make(http.Header),
				}, nil
			}
			return nil, errors.New("dial tcp: unreachable")
		}),
	}

	gate, _ := mgr.evaluateGate(context.Background())
	if !gate.Supported || !gate.Backends[cast.KindChromecast].Supported {
		t.Fatalf("evaluateGate failed when second LANURL was reachable: %+v", gate)
	}

	// Verify cast.status also sees the reachable gate.
	status := decodeM66[castStatusResponse](t, callM66(t, r, "cast.status", map[string]any{}), "status")
	if !status.Capability.Supported {
		t.Fatalf("cast.status capability = %+v", status.Capability)
	}

	// Subnet mask matching: /16 and /23 subnets must match even across different /24 octets.
	_, net16, _ := net.ParseCIDR("10.20.0.10/16")
	net16.IP = net.ParseIP("10.20.0.10")
	_, net23, _ := net.ParseCIDR("192.168.100.10/23")
	net23.IP = net.ParseIP("192.168.100.10")
	_, netDocker, _ := net.ParseCIDR("172.17.0.1/16")
	netDocker.IP = net.ParseIP("172.17.0.1")
	ifaceNets := []*net.IPNet{netDocker, net16, net23}

	urls := []string{
		"http://172.17.0.1:17424",
		"http://10.20.0.10:17424",
		"http://192.168.100.10:17424",
	}
	// Device 10.20.5.42 is in 10.20.0.0/16 (different /24 from 10.20.0.10).
	if got := pickCastMediaBaseWithNets(urls, "10.20.5.42", ifaceNets); got != "http://10.20.0.10:17424" {
		t.Fatalf("/16 subnet match = %q, want http://10.20.0.10:17424", got)
	}
	// Device 192.168.101.42 is in 192.168.100.0/23 (different /24 from 192.168.100.10).
	if got := pickCastMediaBaseWithNets(urls, "192.168.101.42", ifaceNets); got != "http://192.168.100.10:17424" {
		t.Fatalf("/23 subnet match = %q, want http://192.168.100.10:17424", got)
	}
	// Without matching host interface nets, fall back to /24.
	if got := pickCastMediaBaseWithNets(urls, "192.168.100.119", nil); got != "http://192.168.100.10:17424" {
		t.Fatalf("/24 fallback = %q, want http://192.168.100.10:17424", got)
	}
	// When first candidate is unreachable during resolveHandoff, fall back to the reachable LAN URL.
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mgr.ifaceNetsFn = func() []*net.IPNet { return ifaceNets }
	handoff, cerr := mgr.resolveHandoff(context.Background(), fake.info, m661ChromecastDevice(), castTrackRequest{
		ContentID:  m66ContentID,
		Title:      "Song A",
		ArtistName: "Artist A",
		DurationMS: 240_000,
	})
	if cerr != nil {
		t.Fatalf("resolveHandoff failed when second LANURL was reachable: %v", cerr)
	}
	if !strings.HasPrefix(handoff.mediaURL, "http://192.168.100.10:17424/media/") {
		t.Fatalf("resolved mediaURL = %q, want http://192.168.100.10:17424/media/...", handoff.mediaURL)
	}
}
