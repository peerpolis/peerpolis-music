package app

import (
	"context"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	casttest "github.com/peerpolis/peerpolis-music/go/internal/cast/casttest"

	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	vcast "github.com/vishen/go-chromecast/cast"
)

// UI M66.2: Chromecast is advertised by default and the Settings switch turns
// it off without disabling DLNA or the media server.

func m662Store(t *testing.T) *config.SettingsStore {
	t.Helper()
	store, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	return store
}

func m662Router(t *testing.T, fake castRPCClient, store *config.SettingsStore, ssdp cast.Searcher, mdns chromecast.Discoverer, conn *chromecasttest.FakeConn) (*Router, *castManager) {
	t.Helper()
	sink := &m66EventSink{}
	mgr := newCastManager(fake, store, nil, sink.emit)
	if ssdp != nil {
		mgr.searcher = ssdp
	} else {
		// Keep tests hermetic: never browse the real SSDP network.
		mgr.searcher = &casttest.Searcher{}
	}
	mgr.mdns = mdns
	if conn != nil {
		session := chromecast.NewSession(mgr.onEvent, time.Now, func() vcast.Conn { return conn })
		session.SetTimeouts(300*time.Millisecond, 800*time.Millisecond)
		mgr.chrome = session
	}
	r := &Router{castMgr: mgr, settingsStore: store, logger: slog.Default(), started: true, ctx: context.Background()}
	t.Cleanup(func() { mgr.Close() })
	return r, mgr
}

func m662DisableChromecast(t *testing.T, store *config.SettingsStore) {
	t.Helper()
	next := store.Get()
	disabled := false
	next.Cast.ChromecastEnabled = &disabled
	if _, err := store.Update(next); err != nil {
		t.Fatalf("disable chromecast: %v", err)
	}
}

func TestM66_2ChromecastEnabledByDefault(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	store := m662Store(t)
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	r, _ := m662Router(t, fake, store, nil, mdns, chromecasttest.NewFakeConn())

	if !store.Get().Cast.ChromecastCastingEnabled() {
		t.Fatal("Chromecast must be enabled by default")
	}
	get := decodeM66[map[string]any](t, callM66(t, r, "settings.get", nil), "settings.get")
	castSection, ok := get["cast"].(map[string]any)
	if !ok {
		t.Fatalf("settings.get cast = %#v", get["cast"])
	}
	if castSection["chromecast_enabled"] != true {
		t.Fatalf("chromecast_enabled = %#v", castSection["chromecast_enabled"])
	}

	discovered := decodeM66[struct {
		Devices    []castDeviceView `json:"devices"`
		Capability castGate         `json:"capability"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if !discovered.Capability.Supported {
		t.Fatalf("capability = %+v", discovered.Capability)
	}
	if backend := discovered.Capability.Backends[cast.KindChromecast]; !backend.Supported || backend.Reason != "" {
		t.Fatalf("chromecast gate = %+v", backend)
	}
	if len(discovered.Devices) != 1 || discovered.Devices[0].Kind != cast.KindChromecast {
		t.Fatalf("devices = %+v", discovered.Devices)
	}
}

func TestM66_2ChromecastDisabledGatesAndHidesDevices(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	store := m662Store(t)
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _ := m662Router(t, fake, store, nil, mdns, conn)

	// Prepare while enabled so a stale token exists after the switch flips.
	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("prepare = %+v", prepared)
	}

	env := callM66(t, r, "settings.update", map[string]any{
		"cast": map[string]any{"chromecast_enabled": false},
	})
	if env.Error != "" {
		t.Fatalf("settings.update: %s", env.Error)
	}
	if store.Get().Cast.ChromecastCastingEnabled() {
		t.Fatal("setting did not persist as disabled")
	}

	started := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  1_000,
		"local_paused": true,
	}), "start")
	if started.Started || started.Code != "chromecast_disabled" {
		t.Fatalf("stale start = %+v", started)
	}
	if conn.Started() {
		t.Fatal("disabled Chromecast was dialed")
	}

	discovered := decodeM66[struct {
		Devices    []castDeviceView `json:"devices"`
		Capability castGate         `json:"capability"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if discovered.Capability.Supported {
		t.Fatalf("capability = %+v", discovered.Capability)
	}
	if discovered.Capability.Reason != "cast_disabled" {
		t.Fatalf("reason = %q, want cast_disabled", discovered.Capability.Reason)
	}
	if len(discovered.Devices) != 0 {
		t.Fatalf("devices = %+v", discovered.Devices)
	}
	if mdns.Calls() < 1 {
		// The enabled discovery browsed (plus its background pass); the disabled
		// one must not add a browse.
		t.Fatalf("mDNS browse count = %d, want at least 1", mdns.Calls())
	}
}

func TestM66_2ChromecastDisabledKeepsDLNA(t *testing.T) {
	t.Parallel()
	renderer := casttest.NewRenderer()
	t.Cleanup(renderer.Close)
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = true
	searcher := &casttest.Searcher{}
	searcher.Add(renderer.SSDPResponse())
	store := m662Store(t)
	m662DisableChromecast(t, store)
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	r, _ := m662Router(t, fake, store, searcher, mdns, chromecasttest.NewFakeConn())

	discovered := decodeM66[struct {
		Devices    []castDeviceView `json:"devices"`
		Capability castGate         `json:"capability"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if !discovered.Capability.Supported {
		t.Fatalf("capability = %+v", discovered.Capability)
	}
	if !discovered.Capability.Backends[cast.KindDLNA].Supported {
		t.Fatalf("dlna gate = %+v", discovered.Capability.Backends[cast.KindDLNA])
	}
	if backend := discovered.Capability.Backends[cast.KindChromecast]; backend.Supported || backend.Reason != "chromecast_disabled" {
		t.Fatalf("chromecast gate = %+v", backend)
	}
	if len(discovered.Devices) != 1 || discovered.Devices[0].Kind != cast.KindDLNA {
		t.Fatalf("devices = %+v", discovered.Devices)
	}
	if mdns.Calls() != 0 {
		t.Fatalf("mDNS browsed while Chromecast is disabled: %d", mdns.Calls())
	}
}

func TestM66_6MediaBaseMatchesDeviceSubnet(t *testing.T) {
	t.Parallel()
	urls := []string{"http://192.168.122.1:17424", "http://192.168.100.136:17424"}
	if got := pickCastMediaBase(urls, "192.168.100.60"); got != "http://192.168.100.136:17424" {
		t.Fatalf("base = %q, want the Wi-Fi URL", got)
	}
	if got := pickCastMediaBase(urls, "192.168.122.20"); got != "http://192.168.122.1:17424" {
		t.Fatalf("base = %q, want the virbr0 URL", got)
	}
}

func TestM66_6DiscoveryKeepsFreshDevices(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	first := m661ChromecastDevice()
	second := first
	second.UDN = strings.Repeat("ef", 16)
	second.Name = "Quarto"
	mdns := &fakeCastMDNS{devices: []cast.Device{first, second}}
	r, _, _, _ := m661Router(t, fake, nil, mdns, chromecasttest.NewFakeConn())

	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if len(discovered.Devices) != 2 {
		t.Fatalf("first discover = %+v", discovered.Devices)
	}

	// A second browse misses one device; the fresh cached entry must survive.
	mdns.mu.Lock()
	mdns.devices = []cast.Device{first}
	mdns.mu.Unlock()
	discovered = decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if len(discovered.Devices) != 2 {
		t.Fatalf("second discover dropped a fresh device: %+v", discovered.Devices)
	}
}

func TestM66_8BackgroundDiscoveryMerges(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	first := m661ChromecastDevice()
	second := first
	second.UDN = strings.Repeat("ef", 16)
	second.Name = "Quarto"
	mdns := &fakeCastMDNS{devices: []cast.Device{first}}
	r, mgr, _, sink := m661Router(t, fake, nil, mdns, chromecasttest.NewFakeConn())

	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if len(discovered.Devices) != 1 {
		t.Fatalf("initial discover = %+v", discovered.Devices)
	}

	// Let the automatic background pass finish, then make the next pass see the
	// second device; the picker receives it through cast.devices.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		mgr.refreshMu.Lock()
		running := mgr.refreshing
		mgr.refreshMu.Unlock()
		if !running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mdns.mu.Lock()
	mdns.devices = []cast.Device{first, second}
	mdns.mu.Unlock()
	mgr.startBackgroundDiscovery()
	list := sink.waitDevices(t, 2, 8*time.Second)
	if len(list) != 2 {
		t.Fatalf("background devices = %+v", list)
	}
}

func TestM66_9DeviceRetentionWindows(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)

	if got := mgr.deviceRetention(m661ChromecastID); got != 5*time.Minute {
		t.Fatalf("idle retention = %v, want 5m", got)
	}
	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	})
	if got := mgr.deviceRetention(m661ChromecastID); got != 10*time.Minute {
		t.Fatalf("active retention = %v, want 10m", got)
	}
}

type fakeLiveDiscoverer struct {
	mu       sync.Mutex
	started  int
	closed   int
	ctx      context.Context
	onUpdate func([]cast.Device)
	devices  []cast.Device
}

func (f *fakeLiveDiscoverer) Start(ctx context.Context, onUpdate func([]cast.Device)) {
	f.mu.Lock()
	f.started++
	f.ctx = ctx
	f.onUpdate = onUpdate
	f.mu.Unlock()
}

func (f *fakeLiveDiscoverer) Browse(context.Context, time.Duration) ([]cast.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cast.Device(nil), f.devices...), nil
}

func (f *fakeLiveDiscoverer) Close() {
	f.mu.Lock()
	f.closed++
	f.mu.Unlock()
}

func (f *fakeLiveDiscoverer) Push(list []cast.Device) {
	f.mu.Lock()
	f.devices = append([]cast.Device(nil), list...)
	cb := f.onUpdate
	f.mu.Unlock()
	if cb != nil {
		cb(append([]cast.Device(nil), list...))
	}
}

func TestM66_10LiveDiscoveryLifecyclePushesAndDeduplicates(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	store := m662Store(t)
	live := &fakeLiveDiscoverer{}

	sink := &m66EventSink{}
	mgr := newCastManager(fake, store, nil, sink.emit)
	mgr.searcher = &casttest.Searcher{}
	mgr.mdns = live
	r := &Router{castMgr: mgr, settingsStore: store, logger: slog.Default(), started: true, ctx: context.Background()}

	// cast.status starts continuous discovery when Chromecast is supported.
	callM66(t, r, "cast.status", map[string]any{})
	live.mu.Lock()
	started := live.started
	liveCtx := live.ctx
	live.mu.Unlock()
	if started != 1 || liveCtx == nil {
		t.Fatalf("live discoverer not started: started=%d", started)
	}

	dev := m661ChromecastDevice()
	dev.Name = "Cinema"
	dev.IP = "192.168.100.119"
	dev.Addr = "192.168.100.119:8009"
	live.Push([]cast.Device{dev})
	live.Push([]cast.Device{dev}) // identical push must be deduped

	list := sink.waitDevices(t, 1, 2*time.Second)
	if len(list) != 1 || list[0].IP != "192.168.100.119" {
		t.Fatalf("live devices = %+v", list)
	}
	countDeviceEvents := func() int {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		return len(sink.deviceLists)
	}
	if got := countDeviceEvents(); got != 1 {
		t.Fatalf("expected identical live update to be deduped, got %d cast.devices events", got)
	}

	// IP change updates in place and emits a fresh cast.devices event.
	dev.IP = "192.168.100.155"
	dev.Addr = "192.168.100.155:8009"
	live.Push([]cast.Device{dev})
	if got := countDeviceEvents(); got != 2 {
		t.Fatalf("expected IP change to emit update, got %d events", got)
	}
	devices, _ := mgr.devicesSnapshot()
	if len(devices) != 1 || devices[0].IP != "192.168.100.155" || devices[0].Addr != "192.168.100.155:8009" {
		t.Fatalf("in-place IP update failed: %+v", devices)
	}

	// Closing castManager cancels the live context and closes the discoverer cleanly.
	mgr.Close()
	if liveCtx.Err() == nil {
		t.Fatal("live discoverer context not cancelled on Close")
	}
	live.mu.Lock()
	closed := live.closed
	live.mu.Unlock()
	if closed != 1 {
		t.Fatalf("live discoverer closed = %d, want 1", closed)
	}
}
