package chromecast

import (
	"context"
	"sync"
	"testing"
	"time"

	vcast "github.com/vishen/go-chromecast/cast"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
)

func TestM66_13ColdTVLaunchWithinExtendedBudget(t *testing.T) {
	t.Parallel()

	// Verify production default budgets are cold-TV safe (launch >= 25s, load >= 15s).
	prod := NewSession(nil, nil, nil)
	if prod.launchBudget() < 25*time.Second {
		t.Fatalf("launchBudget = %v, want >= 25s for cold TV wake-up", prod.launchBudget())
	}
	if prod.loadBudget() < 15*time.Second {
		t.Fatalf("loadBudget = %v, want >= 15s", prod.loadBudget())
	}

	// Simulate a sleeping TV that drops the first dial attempt and then takes
	// longer than a single requestTimeout to boot CC1AD845.
	fake := casttest.NewFakeConn()
	fake.DialFailCount = 1
	fake.LaunchDelay = 120 * time.Millisecond

	session, _ := newTestSession(t, fake)
	session.SetTimeouts(80*time.Millisecond, 250*time.Millisecond)
	defer session.Close()

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("cold TV Start failed on first attempt: %v (code=%q)", err, cast.ErrorCode(err))
	}
	if !session.Active() || !session.Connected() {
		t.Fatalf("expected active connected session, snap=%+v", session.Snapshot())
	}
}

func TestM66_13LoadTimeoutAdoptsLivePlaybackInsteadOfMaybePlaying(t *testing.T) {
	t.Parallel()

	fake := casttest.NewFakeConn()
	fake.LoadSilentThenPlaying = true

	var mu sync.Mutex
	var events []cast.Event
	session := NewSession(func(ev cast.Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}, time.Now, func() vcast.Conn { return fake })
	session.SetTimeouts(80*time.Millisecond, 100*time.Millisecond)
	session.SetPollInterval(25 * time.Millisecond)
	defer session.Close()

	err := session.Start(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("Start returned error instead of adopting live PLAYING receiver: %v (code=%q)", err, cast.ErrorCode(err))
	}
	if !session.Active() || !session.Connected() {
		t.Fatalf("session not active/connected after adoption: snap=%+v", session.Snapshot())
	}
	if fake.Closed() {
		t.Fatal("connection was closed instead of adopting live playback")
	}

	// Verify pollLoop is actually running and tracking progress.
	fake.SetCurrentTime(45)
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		if session.Snapshot().PositionMS >= 45000 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pos := session.Snapshot().PositionMS; pos < 45000 {
		t.Fatalf("position did not advance after adoption: got %d ms, want >= 45000", pos)
	}
}

func TestM66_13IdleLoadTimeoutConfirmsReceiverStopNoFalseMaybePlaying(t *testing.T) {
	t.Parallel()

	fake := casttest.NewFakeConn()
	fake.SilentOnLoad = true
	fake.ConfirmReceiverStop = true
	fake.SetState("IDLE", "")

	session, _ := newTestSession(t, fake)
	session.SetTimeouts(80*time.Millisecond, 100*time.Millisecond)
	defer session.Close()

	err := session.Start(context.Background(), testRequest())
	if err == nil {
		t.Fatal("expected load error when receiver never starts playback")
	}
	if code := cast.ErrorCode(err); code == "renderer_maybe_playing" {
		t.Fatalf("got false-positive renderer_maybe_playing even though receiver confirmed STOP(sessionId): %v", err)
	}
	// Verify receiver-level STOP was sent to receiver-0 with sessionId.
	foundReceiverStop := false
	for _, sent := range fake.Sent() {
		if sent.Type == "STOP" && sent.DestinationID == receiverID && sent.Namespace == namespaceReceiver {
			if sid, _ := sent.Payload["sessionId"].(string); sid != "" {
				foundReceiverStop = true
			}
		}
	}
	if !foundReceiverStop {
		t.Fatalf("expected receiver-level STOP(sessionId) on %s/%s, sent=%+v", receiverID, namespaceReceiver, fake.Sent())
	}
}

func TestM66_13TrackEndAutoAdvanceResetsMediaSessionIDAndSyncsProgress(t *testing.T) {
	t.Parallel()

	fake := casttest.NewFakeConn()
	var mu sync.Mutex
	var events []cast.Event
	session := NewSession(func(ev cast.Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}, time.Now, func() vcast.Conn { return fake })
	session.SetTimeouts(80*time.Millisecond, 200*time.Millisecond)
	session.SetPollInterval(25 * time.Millisecond)
	defer session.Close()

	// Track 1 plays with mediaSessionId = 1.
	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Track 1 Start failed: %v", err)
	}
	if fake.MediaSessionID() != 1 {
		t.Fatalf("track 1 mediaSessionId = %d, want 1", fake.MediaSessionID())
	}

	// Track 1 finishes via IDLE/FINISHED.
	fake.PushRaw("transport-1", "sender-0", namespaceMedia, map[string]any{
		"type": "MEDIA_STATUS",
		"status": []map[string]any{{
			"mediaSessionId": 1,
			"playerState":    "IDLE",
			"idleReason":     "FINISHED",
			"currentTime":    240,
		}},
	})
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if !session.Active() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if session.Active() {
		t.Fatal("expected session idle after Track 1 FINISHED")
	}

	// Track 2 LOAD replies initially with BUFFERING and mediaSessionId=0 (reproducing RC-2A),
	// then subsequent polls report PLAYING with mediaSessionId=2 and advancing currentTime.
	fake.ReturnZeroMediaSessionOnLoad = true
	req2 := testRequest()
	req2.MediaURL = "http://192.168.1.10:17424/media/tr-track-2"
	req2.Track.Title = "Track 2"
	req2.PositionMS = 0
	if err := session.Load(context.Background(), req2); err != nil {
		t.Fatalf("Track 2 Load failed: %v", err)
	}

	// Simulate Track 2 transitioning from BUFFERING to PLAYING with advancing time.
	fake.SetState("PLAYING", "")
	fake.SetCurrentTime(18)

	deadline = time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		snap := session.Snapshot()
		if snap.Transport == "PLAYING" && snap.PositionMS >= 18000 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	snap := session.Snapshot()
	if snap.Transport != "PLAYING" || snap.PositionMS < 18000 {
		t.Fatalf("Track 2 progress/transport stayed desynced (RC-2A): snap=%+v", snap)
	}

	// Pause, Resume, and Seek MUST all succeed on Track 2 (mediaSessionId = 2).
	if err := session.Pause(context.Background()); err != nil {
		t.Fatalf("Pause on Track 2 failed: %v", err)
	}
	if got := session.Snapshot().Transport; got != "PAUSED" {
		t.Fatalf("transport after Pause = %q, want PAUSED", got)
	}
	if err := session.Resume(context.Background()); err != nil {
		t.Fatalf("Resume on Track 2 failed: %v", err)
	}
	if err := session.Seek(context.Background(), 65000); err != nil {
		t.Fatalf("Seek on Track 2 failed: %v", err)
	}
	if pos := session.Snapshot().PositionMS; pos < 64000 {
		t.Fatalf("position after Seek = %d, want ~65000", pos)
	}
}

func TestM66_13ReconnectAndUnsolicitedPlayingRestartPollLoop(t *testing.T) {
	t.Parallel()

	t.Run("reconnect_restarts_poll_loop_and_emits_active", func(t *testing.T) {
		t.Parallel()

		conn1 := casttest.NewFakeConn()
		conn2 := casttest.NewFakeConn()
		conn2.SetRunningReceiver("transport-2", "session-2")
		conn2.SetMediaSessionID(2)
		conn2.SetState("PLAYING", "")
		conn2.SetCurrentTime(55)

		var factoryMu sync.Mutex
		calls := 0
		var eventsMu sync.Mutex
		var events []cast.Event
		session := NewSession(func(ev cast.Event) {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		}, time.Now, func() vcast.Conn {
			factoryMu.Lock()
			defer factoryMu.Unlock()
			calls++
			if calls == 1 {
				return conn1
			}
			return conn2
		})
		session.SetTimeouts(80*time.Millisecond, 200*time.Millisecond)
		session.SetPollInterval(25 * time.Millisecond)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		// Drop conn1 unexpectedly; session reconnects onto conn2.
		conn1.SimulateEOF()

		// Advance time on conn2 and verify pollLoop resumed and updates Snapshot().
		deadline := time.Now().Add(1 * time.Second)
		for time.Now().Before(deadline) {
			if conn2.Started() && conn2.MediaStatusPollCount() >= 2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if conn2.MediaStatusPollCount() < 2 {
			t.Fatalf("pollLoop did not restart after reconnect: conn2 polls = %d, want >= 2", conn2.MediaStatusPollCount())
		}
		conn2.SetCurrentTime(72)
		deadline = time.Now().Add(800 * time.Millisecond)
		for time.Now().Before(deadline) {
			if session.Snapshot().PositionMS >= 72000 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if pos := session.Snapshot().PositionMS; pos < 72000 {
			t.Fatalf("position did not track conn2 after reconnect: %d", pos)
		}
	})

	t.Run("unsolicited_playing_after_connected_idle_restarts_poll_loop", func(t *testing.T) {
		t.Parallel()

		fake := casttest.NewFakeConn()
		var eventsMu sync.Mutex
		var events []cast.Event
		session := NewSession(func(ev cast.Event) {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		}, time.Now, func() vcast.Conn { return fake })
		session.SetTimeouts(80*time.Millisecond, 200*time.Millisecond)
		session.SetPollInterval(20 * time.Millisecond)
		defer session.Close()

		if err := session.Start(context.Background(), testRequest()); err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		// Transition to connected-idle (simulating expired empty-poll grace).
		session.transitionConnectedIdle()
		if session.Active() {
			t.Fatal("expected idle after transitionConnectedIdle")
		}
		// Must have emitted an idle event so the UI knows the receiver went idle.
		eventsMu.Lock()
		sawIdle := false
		for _, ev := range events {
			if ev.State == cast.EventIdle {
				sawIdle = true
			}
		}
		eventsMu.Unlock()
		if !sawIdle {
			t.Fatalf("transitionConnectedIdle did not emit cast.EventIdle; events=%+v", events)
		}

		pollsBefore := fake.MediaStatusPollCount()
		fake.SetState("PLAYING", "")
		fake.SetCurrentTime(91)
		// Unsolicited MEDIA_STATUS PLAYING arrives after connected-idle.
		fake.PushRaw("transport-1", "sender-0", namespaceMedia, map[string]any{
			"type": "MEDIA_STATUS",
			"status": []map[string]any{{
				"mediaSessionId": fake.MediaSessionID(),
				"playerState":    "PLAYING",
				"currentTime":    91,
				"media":          map[string]any{"duration": 240},
			}},
		})

		deadline := time.Now().Add(800 * time.Millisecond)
		for time.Now().Before(deadline) {
			if session.Active() && fake.MediaStatusPollCount() >= pollsBefore+2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !session.Active() {
			t.Fatalf("session did not re-enter active on unsolicited PLAYING: snap=%+v", session.Snapshot())
		}
		if fake.MediaStatusPollCount() < pollsBefore+2 {
			t.Fatalf("pollLoop did not restart on unsolicited PLAYING: pollsBefore=%d now=%d", pollsBefore, fake.MediaStatusPollCount())
		}
	})
}

func TestM66_13TransportSelfHealsMissingMediaSessionID(t *testing.T) {
	t.Parallel()

	fake := casttest.NewFakeConn()
	session, _ := newTestSession(t, fake)
	session.SetTimeouts(80*time.Millisecond, 200*time.Millisecond)
	defer session.Close()

	if err := session.Start(context.Background(), testRequest()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Case 1: mediaSessionID drifted / was cleared while receiver is still playing.
	session.mu.Lock()
	session.mediaSessionID = 0
	session.state = cast.StateIdle
	session.mu.Unlock()

	if err := session.Pause(context.Background()); err != nil {
		t.Fatalf("Pause failed instead of self-healing via GET_STATUS: %v", err)
	}
	if got := session.Snapshot().Transport; got != "PAUSED" {
		t.Fatalf("transport after self-healed Pause = %q, want PAUSED", got)
	}

	// Case 2: receiver rejects first PLAY with INVALID_MEDIA_SESSION_ID; sendMedia
	// refreshes via GET_STATUS and retries once cleanly.
	fake.FailMediaOnceInvalidSession = true
	if err := session.Resume(context.Background()); err != nil {
		t.Fatalf("Resume failed after INVALID_MEDIA_SESSION_ID instead of refreshing & retrying: %v", err)
	}
	if got := session.Snapshot().Transport; got != "PLAYING" {
		t.Fatalf("transport after retried Resume = %q, want PLAYING", got)
	}
}
