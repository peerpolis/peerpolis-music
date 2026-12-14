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
	// UI M66.11: connectReceiver wakes immediately on LAUNCH's RECEIVER_STATUS
	// without sleeping and polling an extra GET_STATUS.
	want := []string{"CONNECT", "GET_STATUS", "LAUNCH", "CONNECT", "GET_STATUS", "LOAD"}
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

func TestM66_11TransientEmptyMediaStatusDoesNotCloseReceiver(t *testing.T) {
	t.Parallel()

	t.Run("two_empty_polls_absorbed_then_playing", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, events := newTestSession(t, fake)
		session.SetPollInterval(15 * time.Millisecond)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		// Drain initial active event.
		waitEvent(t, events, cast.EventActive, 1*time.Second)

		// Inject 2 consecutive empty MEDIA_STATUS polls followed by PLAYING at 95 s.
		fake.SetEmptyMediaPolls(2)
		fake.SetCurrentTime(95)

		// Session must stay active, keep the connection open, and emit position 95 s.
		ev := waitEventPosition(t, events, 95_000, 2*time.Second)
		if ev.State != cast.EventActive {
			t.Fatalf("state = %q, want active", ev.State)
		}
		if !session.Active() || !session.Connected() {
			t.Fatalf("session dropped after 2 transient empty polls: active=%v connected=%v", session.Active(), session.Connected())
		}
		if fake.Closed() {
			t.Fatal("connection was closed on transient empty MEDIA_STATUS")
		}
		if countTypes(fake.Types(), "CLOSE") != 0 {
			t.Fatalf("unexpected CLOSE frames sent: %v", fake.Types())
		}
	})

	t.Run("three_empty_polls_with_live_receiver_becomes_connected_idle", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, _ := newTestSession(t, fake)
		session.SetPollInterval(15 * time.Millisecond)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}

		// 3+ consecutive empty polls while CC1AD845 is still running.
		fake.SetEmptyMediaPolls(10)

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && session.Active() {
			time.Sleep(10 * time.Millisecond)
		}
		if session.Active() {
			t.Fatal("session stayed Active after 3 consecutive empty polls")
		}
		if !session.Connected() {
			t.Fatal("receiver connection was dropped even though CC1AD845 is still running")
		}
		if fake.Closed() {
			t.Fatal("conn.Close() called even though CC1AD845 is still running")
		}
		if countTypes(fake.Types(), "CLOSE") != 0 {
			t.Fatalf("unexpected CLOSE frames sent: %v", fake.Types())
		}
	})
}

func TestM66_11InSessionLoadReplacesTrackWithoutClosingReceiver(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, events := newTestSession(t, fake)
	session.SetPollInterval(50 * time.Millisecond)
	defer session.Close()

	reqA := testRequest()
	if err := session.Start(context.Background(), reqA); err != nil {
		t.Fatalf("Start Track A: %v", err)
	}
	waitEvent(t, events, cast.EventActive, 1*time.Second)
	if fake.MediaSessionID() != 1 {
		t.Fatalf("initial mediaSessionId = %d, want 1", fake.MediaSessionID())
	}

	// Replace Track A with Track B while PLAYING (in-session LOAD, zero CLOSE, zero extra LAUNCH).
	reqB := reqA
	reqB.Track.Title = "Song B"
	reqB.MediaURL = "http://192.168.1.42:17424/media/trsongb"
	reqB.PositionMS = 0
	if err := session.Load(context.Background(), reqB); err != nil {
		t.Fatalf("in-session Load Track B: %v", err)
	}
	if fake.URL() != reqB.MediaURL {
		t.Fatalf("loaded URL = %q, want %q", fake.URL(), reqB.MediaURL)
	}
	if fake.MediaSessionID() != 2 {
		t.Fatalf("second mediaSessionId = %d, want 2", fake.MediaSessionID())
	}
	if countTypes(fake.Types(), "CLOSE") != 0 {
		t.Fatalf("unexpected CLOSE during in-session Load: %v", fake.Types())
	}
	if countTypes(fake.Types(), "LAUNCH") != 1 {
		t.Fatalf("LAUNCH count = %d, want 1", countTypes(fake.Types(), "LAUNCH"))
	}

	// Drain any active events from Load B.
	for len(events) > 0 {
		<-events
	}

	// Inject a late unsolicited IDLE/FINISHED for superseded mediaSessionId=1.
	fake.PushRaw("transport-1", "sender-0", namespaceMedia, vcast.MediaStatusResponse{
		PayloadHeader: vcast.PayloadHeader{Type: "MEDIA_STATUS", RequestId: 0},
		Status: []vcast.Media{{
			MediaSessionId: 1,
			PlayerState:    "IDLE",
			IdleReason:     "FINISHED",
		}},
	})
	time.Sleep(80 * time.Millisecond)

	if !session.Active() {
		t.Fatal("late IDLE/FINISHED from superseded mediaSessionId=1 ended Track B")
	}
	for len(events) > 0 {
		ev := <-events
		if ev.State == cast.EventEnded {
			t.Fatalf("unexpected EventEnded from superseded mediaSessionId=1: %+v", ev)
		}
	}
}

func TestM66_11LoadFailedSurfacesDetailedErrorCode(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()

	req := testRequest()
	if err := session.Connect(context.Background(), req.Device); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	fake.LoadFailedCode = 104
	fake.LoadFailedReason = "MEDIA_ERROR"

	err := session.Load(context.Background(), req)
	if err == nil {
		t.Fatal("expected LOAD_FAILED error")
	}
	if code := cast.ErrorCode(err); code != "renderer_rejected_load" {
		t.Fatalf("error code = %q, want renderer_rejected_load (err=%v)", code, err)
	}
	if !strings.Contains(err.Error(), "104") {
		t.Fatalf("error message %q does not contain detailedErrorCode 104", err.Error())
	}
	if !session.Connected() {
		t.Fatal("healthy CASTV2 connection was closed after LOAD_FAILED")
	}
	if fake.Closed() {
		t.Fatal("conn.Close() was called on an already-connected receiver after LOAD_FAILED")
	}
}

func TestM66_11CloseAndReceiverStatusHandled(t *testing.T) {
	t.Parallel()

	t.Run("unsolicited_close_from_transport", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, events := newTestSession(t, fake)
		session.SetPollInterval(10 * time.Second)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitEvent(t, events, cast.EventActive, 1*time.Second)

		fake.PushRaw("transport-1", "sender-0", namespaceConnection, map[string]any{"type": "CLOSE"})
		ev := waitEvent(t, events, cast.EventEnded, 1*time.Second)
		if ev.EndedReason != cast.EndedDevice {
			t.Fatalf("ended reason = %q, want %q", ev.EndedReason, cast.EndedDevice)
		}
		if got := session.transport(); got != "" {
			t.Fatalf("transportID = %q, want empty after CLOSE", got)
		}
		if session.Active() {
			t.Fatal("session still active after transport CLOSE")
		}
	})

	t.Run("unsolicited_receiver_status_without_default_app", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		session, events := newTestSession(t, fake)
		session.SetPollInterval(10 * time.Second)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitEvent(t, events, cast.EventActive, 1*time.Second)

		// TV switched to another app (Netflix/YouTube): CC1AD845 is no longer listed.
		preempt := vcast.ReceiverStatusResponse{
			PayloadHeader: vcast.PayloadHeader{Type: "RECEIVER_STATUS", RequestId: 0},
		}
		preempt.Status.Applications = []vcast.Application{{AppId: "233637DE", TransportId: "youtube-1"}}
		fake.PushRaw(receiverID, senderID, namespaceReceiver, preempt)
		ev := waitEvent(t, events, cast.EventEnded, 1*time.Second)
		if ev.EndedReason != cast.EndedDevice {
			t.Fatalf("ended reason = %q, want %q", ev.EndedReason, cast.EndedDevice)
		}
		if got := session.transport(); got != "" {
			t.Fatalf("transportID = %q, want empty after preemption", got)
		}
		if session.Active() {
			t.Fatal("session still active after preemption RECEIVER_STATUS")
		}
	})

	t.Run("launch_error_surfaces_reason_immediately", func(t *testing.T) {
		t.Parallel()
		fake := casttest.NewFakeConn()
		fake.LaunchErrorReason = "NOT_ALLOWED"
		session, _ := newTestSession(t, fake)
		defer session.Close()

		start := time.Now()
		err := session.Connect(context.Background(), testRequest().Device)
		if err == nil {
			t.Fatal("expected launch error")
		}
		if code := cast.ErrorCode(err); code != "renderer_launch_failed" {
			t.Fatalf("code = %q, want renderer_launch_failed", code)
		}
		if !strings.Contains(err.Error(), "NOT_ALLOWED") {
			t.Fatalf("error %q missing LAUNCH_ERROR reason NOT_ALLOWED", err.Error())
		}
		if time.Since(start) > 1*time.Second {
			t.Fatalf("LAUNCH_ERROR took too long (%v); should wake immediately", time.Since(start))
		}
	})
}

func TestM66_12ChromecastLoadIncludesAlbumNameAndCoverArt(t *testing.T) {
	t.Parallel()
	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	defer session.Close()

	req := testRequest()
	req.Track.Title = "Digital Love"
	req.Track.Artist = "Daft Punk"
	req.Track.Album = "Discovery"
	req.Track.AlbumArtist = "Daft Punk"
	req.Track.TrackNumber = 3
	req.Track.ArtURL = "http://192.168.1.42:17424/art/tr2d26df985c269c3b7894e902"
	req.Track.MimeType = "audio/flac"
	req.Track.DurationMS = 301_000
	req.DurationMS = 301_000
	req.PositionMS = 45_500

	if err := session.Start(context.Background(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}

	load, ok := fake.Find("LOAD")
	if !ok {
		t.Fatalf("LOAD not sent: %v", fake.Types())
	}
	media, _ := load.Payload["media"].(map[string]any)
	if media == nil {
		t.Fatalf("LOAD missing media object: %+v", load.Payload)
	}
	if got, _ := media["contentType"].(string); got != "audio/flac" {
		t.Fatalf("contentType = %q, want audio/flac", got)
	}
	if dur, _ := media["duration"].(float64); dur < 300.9 || dur > 301.1 {
		t.Fatalf("media.duration = %v, want 301", media["duration"])
	}
	meta, _ := media["metadata"].(map[string]any)
	if meta == nil {
		t.Fatalf("media missing metadata: %+v", media)
	}
	if kind, _ := meta["metadataType"].(float64); kind != 3 {
		t.Fatalf("metadataType = %v, want 3", meta["metadataType"])
	}
	if meta["title"] != "Digital Love" || meta["artist"] != "Daft Punk" {
		t.Fatalf("title/artist = %+v", meta)
	}
	if meta["albumName"] != "Discovery" {
		t.Fatalf("albumName = %v, want Discovery", meta["albumName"])
	}
	if meta["albumArtist"] != "Daft Punk" {
		t.Fatalf("albumArtist = %v, want Daft Punk", meta["albumArtist"])
	}
	if num, _ := meta["trackNumber"].(float64); int(num) != 3 {
		t.Fatalf("trackNumber = %v, want 3", meta["trackNumber"])
	}
	images, _ := meta["images"].([]any)
	if len(images) != 1 {
		t.Fatalf("images = %+v, want 1 entry", meta["images"])
	}
	img0, _ := images[0].(map[string]any)
	if img0["url"] != req.Track.ArtURL {
		t.Fatalf("images[0].url = %v, want %q", img0["url"], req.Track.ArtURL)
	}
}
