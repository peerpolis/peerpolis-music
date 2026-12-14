package chromecast

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
)

func newTestSession(t *testing.T, fake *casttest.FakeConn) (*Session, chan cast.Event) {
	t.Helper()
	events := make(chan cast.Event, 32)
	session := NewSession(func(ev cast.Event) {
		select {
		case events <- ev:
		default:
		}
	}, time.Now, func() vcast.Conn { return fake })
	session.SetTimeouts(300*time.Millisecond, 500*time.Millisecond)
	return session, events
}

func testRequest() cast.StartRequest {
	return cast.StartRequest{
		Device: cast.Device{
			Kind: cast.KindChromecast,
			UDN:  strings.Repeat("ab", 16),
			Name: "Living Room TV",
			Addr: "192.168.1.60:8009",
		},
		Track: cast.Track{
			Title:      "Song A",
			Artist:     "Artist A",
			Album:      "Test Album",
			MimeType:   "audio/flac",
			DurationMS: 240_000,
		},
		MediaURL:    "http://192.168.1.42:17424/media/tr2d26df985c269c3b7894e902",
		PositionMS:  87_400,
		DurationMS:  240_000,
		LocalPaused: true,
	}
}

func waitEvent(t *testing.T, events chan cast.Event, state string, timeout time.Duration) cast.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case ev := <-events:
			if ev.State == state {
				return ev
			}
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatalf("event %q never arrived", state)
	return cast.Event{}
}

func TestM66_1ChromecastStartLoadsTrack(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !session.Active() {
		t.Fatal("session is not active")
	}
	if got := fake.URL(); got != testRequest().MediaURL {
		t.Fatalf("contentId = %q", got)
	}
	if got := fake.ContentType(); got != "audio/flac" {
		t.Fatalf("contentType = %q", got)
	}
	metadata := fake.Metadata()
	if metadata["title"] != "Song A" || metadata["artist"] != "Artist A" || metadata["subtitle"] != "Test Album" {
		t.Fatalf("metadata = %+v", metadata)
	}
	if kind, _ := metadata["metadataType"].(float64); kind != 3 {
		t.Fatalf("metadataType = %v", metadata["metadataType"])
	}

	types := fake.Types()
	want := []string{"CONNECT", "GET_STATUS", "LAUNCH", "GET_STATUS", "CONNECT", "GET_STATUS", "LOAD"}
	if len(types) < len(want) {
		t.Fatalf("types = %v", types)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("types = %v, want prefix %v", types, want)
		}
	}

	load, _ := fake.Find("LOAD")
	current, _ := load.Payload["currentTime"].(float64)
	if int(current) != 87 {
		t.Fatalf("LOAD currentTime = %v, want 87", load.Payload["currentTime"])
	}
	snapshot := session.Snapshot()
	if snapshot.State != cast.StateActive || snapshot.PositionMS != 87_400 {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	last, err := session.Stop(context.Background())
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if diff := last - 87_400; diff < -1000 || diff > 1000 {
		t.Fatalf("last = %d, want ~87400", last)
	}
	types = fake.Types()
	if !stringInSlice(types, "STOP") || !stringInSlice(types, "CLOSE") {
		t.Fatalf("teardown missing: %v", types)
	}
	if session.Active() {
		t.Fatal("session still active after stop")
	}
}

func TestM66_8LoadRelaunchesClosedReceiver(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()
	req := testRequest()
	if err := session.Connect(context.Background(), req.Device); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	fake.SetReceiverClosed(true)
	if err := session.Load(context.Background(), req); err != nil {
		t.Fatalf("Load after receiver close: %v", err)
	}
	if got := countTypes(fake.Types(), "LAUNCH"); got != 2 {
		t.Fatalf("LAUNCH count = %d, want 2 (relaunch)", got)
	}
	if fake.URL() != req.MediaURL {
		t.Fatalf("loaded URL = %q", fake.URL())
	}
}

func TestM66_8LoadRetriesRejectedOnce(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.RejectLoadOnce = true
	session, _ := newTestSession(t, fake)
	defer session.Close()
	req := testRequest()
	if err := session.Connect(context.Background(), req.Device); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := session.Load(context.Background(), req); err != nil {
		t.Fatalf("Load after one rejection: %v", err)
	}
	if got := countTypes(fake.Types(), "LOAD"); got != 2 {
		t.Fatalf("LOAD count = %d, want 2", got)
	}
}

func TestM66_7ConnectThenLoadKeepsSession(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, events := newTestSession(t, fake)
	session.SetPollInterval(10 * time.Millisecond)
	defer session.Close()

	req := testRequest()
	if err := session.Connect(context.Background(), req.Device); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !session.Connected() {
		t.Fatal("not connected after Connect")
	}
	if snapshot := session.Snapshot(); snapshot.State != cast.StateIdle || snapshot.DeviceName != "Living Room TV" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	types := fake.Types()
	if !stringInSlice(types, "LAUNCH") || stringInSlice(types, "LOAD") {
		t.Fatalf("connect must launch without loading: %v", types)
	}

	if err := session.Load(context.Background(), req); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !session.Active() || fake.URL() != req.MediaURL {
		t.Fatalf("load did not start: active=%v url=%q", session.Active(), fake.URL())
	}
	if loads := countTypes(types, "LAUNCH"); loads != 1 {
		t.Fatalf("launch count = %d", loads)
	}

	// End of track keeps the connection: the queue can load the next track.
	fake.SetState("IDLE", "FINISHED")
	ev := waitEvent(t, events, cast.EventEnded, 2*time.Second)
	if ev.EndedReason != cast.EndedTrackEnd {
		t.Fatalf("ended reason = %q", ev.EndedReason)
	}
	if !session.Connected() {
		t.Fatal("connection dropped at end of track")
	}

	next := req
	next.Track.Title = "Song B"
	next.MediaURL = "http://192.168.1.42:17424/media/trnext"
	if err := session.Load(context.Background(), next); err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if fake.URL() != next.MediaURL {
		t.Fatalf("second load URL = %q", fake.URL())
	}
	if countTypes(fake.Types(), "LAUNCH") != 1 {
		t.Fatal("second load relaunched the receiver")
	}
}

func countTypes(types []string, want string) int {
	count := 0
	for _, kind := range types {
		if kind == want {
			count++
		}
	}
	return count
}

func TestM66_4BufferingStartIsAccepted(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.NeverPlaying = true
	session, _ := newTestSession(t, fake)
	defer session.Close()

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("a buffering receiver must be accepted: %v", err)
	}
	if !session.Active() {
		t.Fatal("session is not active")
	}
	if snapshot := session.Snapshot(); snapshot.Transport != "BUFFERING" {
		// The LOAD reply may already carry the transport name; PLAYING is also fine
		// if a status arrived first.
		if snapshot.Transport != "PLAYING" {
			t.Fatalf("snapshot = %+v", snapshot)
		}
	}
}

func TestM66_4RejectedLoadStopsRemote(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.RejectLoad = true
	session, _ := newTestSession(t, fake)
	defer session.Close()

	err := session.Start(context.Background(), testRequest())
	if code := cast.ErrorCode(err); code != "renderer_rejected_load" {
		t.Fatalf("code = %q", code)
	}
	if session.Active() {
		t.Fatal("session active after a rejected load")
	}
	if !fake.Closed() {
		t.Fatal("connection not closed after a rejected load")
	}
}

func TestM66_4UnconfirmedStopReportsMaybePlaying(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.SilentOnLoad = true
	session, _ := newTestSession(t, fake)
	session.SetTimeouts(50*time.Millisecond, 100*time.Millisecond)
	defer session.Close()

	err := session.Start(context.Background(), testRequest())
	if code := cast.ErrorCode(err); code != "renderer_maybe_playing" {
		t.Fatalf("code = %q", code)
	}
	if session.Active() {
		t.Fatal("session active after an unconfirmed stop")
	}
}

func TestM66_1ChromecastRejectedLoadFallsBack(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.RejectLoad = true
	session, _ := newTestSession(t, fake)
	defer session.Close()

	err := session.Start(context.Background(), testRequest())
	if err == nil {
		t.Fatal("expected start failure")
	}
	if code := cast.ErrorCode(err); code != "renderer_rejected_load" {
		t.Fatalf("code = %q", code)
	}
	if session.Active() {
		t.Fatal("session active after rejected load")
	}
	if !fake.Closed() {
		t.Fatal("connection not closed after rollback")
	}
}

func TestM66_1ChromecastNeverPlaying(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	fake.NeverPlaying = true
	session, _ := newTestSession(t, fake)
	session.SetTimeouts(100*time.Millisecond, 150*time.Millisecond)
	defer session.Close()

	// A receiver that stays in BUFFERING is a valid handoff: the poller keeps
	// watching instead of failing and resuming local playback.
	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !session.Active() {
		t.Fatal("session is not active")
	}
}

func TestM66_1ChromecastLostAfterSilence(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, events := newTestSession(t, fake)
	defer session.Close()
	session.SetPollInterval(10 * time.Millisecond)
	session.SetTimeouts(30*time.Millisecond, 100*time.Millisecond)

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	fake.SetSilent(true)
	ev := waitEvent(t, events, cast.EventLost, 2*time.Second)
	if ev.FallbackMS <= 0 {
		t.Fatalf("fallback = %d", ev.FallbackMS)
	}
	if session.Active() {
		t.Fatal("session active after loss")
	}
}

func TestM66_1ChromecastEndedMappings(t *testing.T) {
	t.Parallel()

	t.Run("finished", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, events := newTestSession(t, fake)
		defer session.Close()
		session.SetPollInterval(10 * time.Millisecond)
		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		fake.SetState("IDLE", "FINISHED")
		ev := waitEvent(t, events, cast.EventEnded, 2*time.Second)
		if ev.EndedReason != cast.EndedTrackEnd {
			t.Fatalf("reason = %q", ev.EndedReason)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, events := newTestSession(t, fake)
		defer session.Close()
		session.SetPollInterval(10 * time.Millisecond)
		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		fake.SetState("IDLE", "CANCELLED")
		ev := waitEvent(t, events, cast.EventEnded, 2*time.Second)
		if ev.EndedReason != cast.EndedDevice {
			t.Fatalf("reason = %q", ev.EndedReason)
		}
	})
}

func TestM66_1ChromecastControls(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := session.Pause(context.Background()); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if snapshot := session.Snapshot(); snapshot.State != cast.StatePaused || snapshot.Transport != "PAUSED" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	pause, ok := fake.Find("PAUSE")
	if !ok {
		t.Fatal("PAUSE not sent")
	}
	if id, _ := pause.Payload["mediaSessionId"].(float64); id != 1 {
		t.Fatalf("mediaSessionId = %v", pause.Payload["mediaSessionId"])
	}

	if err := session.Seek(context.Background(), 30_000); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if got := fake.CurrentTime(); got < 29.9 || got > 30.1 {
		t.Fatalf("currentTime = %v", got)
	}

	if err := session.Resume(context.Background()); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if snapshot := session.Snapshot(); snapshot.State != cast.StateActive {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestM66_1ChromecastRequiresLocalPause(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()

	req := testRequest()
	req.LocalPaused = false
	err := session.Start(context.Background(), req)
	if code := cast.ErrorCode(err); code != "local_playing" {
		t.Fatalf("code = %q", code)
	}
	if fake.Started() {
		t.Fatal("dialed the device before local pause")
	}
}

func TestM66_6DiscoveryUnescapesTXTBytes(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("cd", 16)
	store := newDeviceStore(func() []netip.Prefix { return nil }, time.Now)
	if !store.Upsert(rawAnnouncement{
		SourceKey:     "mdns|chromecast-escritorio",
		InstanceLabel: "Chromecast-escritorio",
		Port:          8009,
		TXT:           parseDNSTXT([]string{"id=" + id, `fn=Escrit\195\179rio`, "md=Chromecast"}),
		IPv4:          []netip.Addr{netip.MustParseAddr("192.168.100.60")},
		LastSeen:      time.Now(),
		MaxAge:        30 * time.Minute,
	}) {
		t.Fatal("entry rejected")
	}
	devices := store.Snapshot()
	if len(devices) != 1 {
		t.Fatalf("devices = %+v", devices)
	}
	if devices[0].Name != "Escritório" {
		t.Fatalf("name = %q, want Escritório", devices[0].Name)
	}
}

func TestM66_1DiscoveryEntryParsing(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("ab", 16)
	baseAnn := rawAnnouncement{
		SourceKey:     "mdns|chromecast-1234",
		InstanceLabel: "Chromecast-1234",
		Port:          8009,
		TXT:           parseDNSTXT([]string{"id=" + id, "fn=Living Room TV", "md=Chromecast"}),
		IPv4:          []netip.Addr{netip.MustParseAddr("192.168.1.60")},
		LastSeen:      time.Now(),
		MaxAge:        30 * time.Minute,
	}
	store := newDeviceStore(func() []netip.Prefix { return nil }, time.Now)
	if !store.Upsert(baseAnn) {
		t.Fatal("entry rejected")
	}
	devices := store.Snapshot()
	if len(devices) != 1 {
		t.Fatalf("devices = %+v", devices)
	}
	device := devices[0]
	if device.Kind != cast.KindChromecast || device.UDN != id || device.Name != "Living Room TV" || device.Model != "Chromecast" {
		t.Fatalf("device = %+v", device)
	}
	if device.Addr != "192.168.1.60:8009" {
		t.Fatalf("addr = %q", device.Addr)
	}

	short := baseAnn
	short.TXT = parseDNSTXT([]string{"id=abc", "fn=TV"})
	shortStore := newDeviceStore(func() []netip.Prefix { return nil }, time.Now)
	if shortStore.Upsert(short) {
		t.Fatal("short id accepted")
	}

	public := baseAnn
	public.IPv4 = []netip.Addr{netip.MustParseAddr("203.0.113.9")}
	publicStore := newDeviceStore(func() []netip.Prefix { return nil }, time.Now)
	publicStore.Upsert(public)
	if got := publicStore.Snapshot(); len(got) != 0 {
		t.Fatalf("public address accepted: %+v", got)
	}

	ipv6 := baseAnn
	ipv6.IPv4 = nil
	ipv6.IPv6 = []netip.Addr{netip.MustParseAddr("fd00::1")}
	ipv6Store := newDeviceStore(func() []netip.Prefix { return nil }, time.Now)
	ipv6Store.Upsert(ipv6)
	gotV6 := ipv6Store.Snapshot()
	if len(gotV6) != 1 || gotV6[0].Addr != "[fd00::1]:8009" {
		t.Fatalf("ipv6 device = %+v", gotV6)
	}

	if got := txtValue([]string{"fn=" + strings.Repeat("x", 400)}, "fn"); len(got) != maxTextLen {
		t.Fatalf("txtValue length = %d", len(got))
	}
}

func stringInSlice(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestM66_9PollerPublishesPosition(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, events := newTestSession(t, fake)
	session.SetPollInterval(10 * time.Millisecond)
	defer session.Close()
	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	fake.SetCurrentTime(10)
	ev := waitEventPosition(t, events, 10_000, 2*time.Second)
	if ev.State != cast.EventActive {
		t.Fatalf("state = %q", ev.State)
	}
	fake.SetCurrentTime(12)
	ev = waitEventPosition(t, events, 12_000, 2*time.Second)
	if ev.PositionMS != 12_000 {
		t.Fatalf("position = %d", ev.PositionMS)
	}
}

func waitEventPosition(t *testing.T, events chan cast.Event, position int64, timeout time.Duration) cast.Event {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case ev := <-events:
			if ev.PositionMS == position {
				return ev
			}
		case <-time.After(5 * time.Millisecond):
		}
	}
	t.Fatalf("event with position %d never arrived", position)
	return cast.Event{}
}
