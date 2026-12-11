package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI Milestone 64 command tests: the sleep timer is a pure Go state machine with
// an injectable clock/timer; speed and silence-skip are device preferences
// persisted through the settings store.

type m64Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

type m64Event struct {
	Type    string
	Payload map[string]any
}

type m64Events struct {
	mu     sync.Mutex
	events []m64Event
}

func (e *m64Events) emit(eventType, payloadJSON string) {
	var payload map[string]any
	_ = json.Unmarshal([]byte(payloadJSON), &payload)
	e.mu.Lock()
	e.events = append(e.events, m64Event{Type: eventType, Payload: payload})
	e.mu.Unlock()
}

func (e *m64Events) byType(eventType string) []m64Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]m64Event, 0, len(e.events))
	for _, ev := range e.events {
		if ev.Type == eventType {
			out = append(out, ev)
		}
	}
	return out
}

func (e *m64Events) reset() {
	e.mu.Lock()
	e.events = nil
	e.mu.Unlock()
}

type m64FakeTimer struct {
	mu        sync.Mutex
	now       time.Time
	durations []time.Duration
	callbacks []func()
	stopped   []bool
}

func newM64FakeTimer() *m64FakeTimer {
	return &m64FakeTimer{now: time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)}
}

func (f *m64FakeTimer) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *m64FakeTimer) After(d time.Duration, cb func()) comfortsTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := len(f.callbacks)
	f.durations = append(f.durations, d)
	f.callbacks = append(f.callbacks, cb)
	f.stopped = append(f.stopped, false)
	return &m64FakeHandle{owner: f, index: idx}
}

func (f *m64FakeTimer) Advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *m64FakeTimer) FireAll() {
	f.mu.Lock()
	callbacks := append([]func(){}, f.callbacks...)
	f.mu.Unlock()
	for _, cb := range callbacks {
		if cb != nil {
			cb()
		}
	}
}

type m64FakeHandle struct {
	owner *m64FakeTimer
	index int
}

func (h *m64FakeHandle) Stop() bool {
	h.owner.mu.Lock()
	defer h.owner.mu.Unlock()
	already := h.owner.stopped[h.index]
	h.owner.stopped[h.index] = true
	return !already
}

func (h *m64FakeHandle) wasStopped() bool {
	h.owner.mu.Lock()
	defer h.owner.mu.Unlock()
	return h.owner.stopped[h.index]
}

func startM64Router(t *testing.T, base string) (*Router, *m64Events) {
	t.Helper()
	events := &m64Events{}
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
		OfflineMode:   true,
	}, events.emit)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	return r, events
}

func installM64FakeTimer(t *testing.T, r *Router) *m64FakeTimer {
	t.Helper()
	fake := newM64FakeTimer()
	m := r.playbackComforts
	if m == nil {
		t.Fatalf("playback comforts not initialized")
	}
	m.mu.Lock()
	m.now = fake.Now
	m.after = fake.After
	m.mu.Unlock()
	return fake
}

func callM64(t *testing.T, r *Router, method string, req any) m64Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var env m64Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

type m64ComfortsState struct {
	Speed       float64 `json:"speed"`
	SilenceSkip bool    `json:"silence_skip"`
	SleepTimer  struct {
		Mode         string `json:"mode"`
		Minutes      int    `json:"minutes"`
		RemainingSec int    `json:"remaining_sec"`
		DeadlineUnix int64  `json:"deadline_unix"`
	} `json:"sleep_timer"`
}

func decodeM64State(t *testing.T, env m64Envelope) m64ComfortsState {
	t.Helper()
	if !env.OK {
		t.Fatalf("comforts call failed: code=%q error=%q", env.Code, env.Error)
	}
	var state m64ComfortsState
	if err := json.Unmarshal(env.Data, &state); err != nil {
		t.Fatalf("decode comforts state: %v", err)
	}
	return state
}

func m64State(t *testing.T, r *Router) m64ComfortsState {
	t.Helper()
	return decodeM64State(t, callM64(t, r, "playback.comforts.get", map[string]any{}))
}

func TestM64SleepTimerStopsAtDeadlineAndEndOfTrack(t *testing.T) {
	base := t.TempDir()
	r, events := startM64Router(t, base)
	t.Cleanup(r.Stop)
	fake := installM64FakeTimer(t, r)

	// Deadline mode: countdown, cancel and firing.
	state := decodeM64State(t, callM64(t, r, "playback.comforts.sleep_timer.set", map[string]any{"minutes": 30}))
	if state.SleepTimer.Mode != "deadline" || state.SleepTimer.Minutes != 30 || state.SleepTimer.RemainingSec != 1800 {
		t.Fatalf("armed timer = %+v", state.SleepTimer)
	}
	fake.Advance(29 * time.Minute)
	state = m64State(t, r)
	if state.SleepTimer.RemainingSec != 60 {
		t.Fatalf("remaining after 29m = %d, want 60", state.SleepTimer.RemainingSec)
	}
	events.reset()
	fake.Advance(time.Minute)
	fake.FireAll()
	fired := events.byType("playback.comforts.sleep_timer_fired")
	if len(fired) != 1 || fired[0].Payload["reason"] != "deadline" {
		t.Fatalf("deadline fired events = %+v", fired)
	}
	state = m64State(t, r)
	if state.SleepTimer.Mode != "off" || state.SleepTimer.RemainingSec != 0 {
		t.Fatalf("timer after firing = %+v", state.SleepTimer)
	}

	// Cancel disarms and a stale callback never fires.
	callM64(t, r, "playback.comforts.sleep_timer.set", map[string]any{"minutes": 15})
	events.reset()
	state = decodeM64State(t, callM64(t, r, "playback.comforts.sleep_timer.cancel", map[string]any{}))
	if state.SleepTimer.Mode != "off" {
		t.Fatalf("cancel left mode %q", state.SleepTimer.Mode)
	}
	fake.FireAll()
	if got := events.byType("playback.comforts.sleep_timer_fired"); len(got) != 0 {
		t.Fatalf("cancelled timer fired: %+v", got)
	}

	// End-of-track mode stops exactly once and clears itself.
	state = decodeM64State(t, callM64(t, r, "playback.comforts.sleep_timer.set", map[string]any{"end_of_track": true}))
	if state.SleepTimer.Mode != "end_of_track" {
		t.Fatalf("end-of-track mode = %q", state.SleepTimer.Mode)
	}
	events.reset()
	var stopResp struct {
		Stop bool `json:"stop"`
	}
	env := callM64(t, r, "playback.comforts.track_ended", map[string]any{})
	if !env.OK {
		t.Fatalf("track_ended failed: %s", env.Error)
	}
	if err := json.Unmarshal(env.Data, &stopResp); err != nil || !stopResp.Stop {
		t.Fatalf("track_ended = %s (err %v), want stop=true", env.Data, err)
	}
	fired = events.byType("playback.comforts.sleep_timer_fired")
	if len(fired) != 1 || fired[0].Payload["reason"] != "end_of_track" {
		t.Fatalf("end-of-track fired events = %+v", fired)
	}
	env = callM64(t, r, "playback.comforts.track_ended", map[string]any{})
	if err := json.Unmarshal(env.Data, &stopResp); err != nil || stopResp.Stop {
		t.Fatalf("second track_ended = %s, want stop=false", env.Data)
	}
	if state := m64State(t, r); state.SleepTimer.Mode != "off" {
		t.Fatalf("end-of-track timer not cleared: %+v", state.SleepTimer)
	}

	// Bounds are validated.
	if env := callM64(t, r, "playback.comforts.sleep_timer.set", map[string]any{"minutes": 0}); env.OK || env.Code != "invalid_argument" {
		t.Fatalf("minutes=0 accepted: %+v", env)
	}
	if env := callM64(t, r, "playback.comforts.sleep_timer.set", map[string]any{"minutes": 721}); env.OK || env.Code != "invalid_argument" {
		t.Fatalf("minutes=721 accepted: %+v", env)
	}
}

func TestM64SpeedPersistsAndResetsOnRestart(t *testing.T) {
	base := t.TempDir()
	r, _ := startM64Router(t, base)

	state := m64State(t, r)
	if state.Speed != 1.0 || state.SilenceSkip {
		t.Fatalf("fresh comforts = %+v, want 1.0x and silence off", state)
	}

	state = decodeM64State(t, callM64(t, r, "playback.comforts.set", map[string]any{"speed": 1.5}))
	if state.Speed != 1.5 {
		t.Fatalf("speed after set = %v", state.Speed)
	}

	// The preference is persisted, so a restart restores it.
	r.Stop()
	r2, _ := startM64Router(t, base)
	t.Cleanup(r2.Stop)
	if got := m64State(t, r2).Speed; got != 1.5 {
		t.Fatalf("speed after restart = %v, want 1.5", got)
	}
	// A fresh device starts at 1x.
	fresh, _ := startM64Router(t, t.TempDir())
	t.Cleanup(fresh.Stop)
	if got := m64State(t, fresh).Speed; got != 1.0 {
		t.Fatalf("fresh device speed = %v, want 1.0", got)
	}

	// Out-of-range values clamp to the supported range and persist clamped.
	if got := decodeM64State(t, callM64(t, r2, "playback.comforts.set", map[string]any{"speed": 9})).Speed; got != 2.0 {
		t.Fatalf("speed 9 clamped to %v, want 2.0", got)
	}
	if got := decodeM64State(t, callM64(t, r2, "playback.comforts.set", map[string]any{"speed": 0.1})).Speed; got != 0.5 {
		t.Fatalf("speed 0.1 clamped to %v, want 0.5", got)
	}

	// A partial settings.update also drives the live comfort state and persists.
	env := callM64(t, r2, "settings.update", map[string]any{"playback": map[string]any{"speed": 1.25}})
	if !env.OK {
		t.Fatalf("settings.update: %s", env.Error)
	}
	if got := m64State(t, r2).Speed; got != 1.25 {
		t.Fatalf("speed after settings.update = %v, want 1.25", got)
	}
	r2.Stop()
	r3, _ := startM64Router(t, base)
	t.Cleanup(r3.Stop)
	if got := m64State(t, r3).Speed; got != 1.25 {
		t.Fatalf("speed after second restart = %v, want 1.25", got)
	}

	// settings.get exposes the same preference surface.
	env = callM64(t, r3, "settings.get", map[string]any{})
	if !env.OK {
		t.Fatalf("settings.get: %s", env.Error)
	}
	var settings config.Settings
	if err := json.Unmarshal(env.Data, &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings.Playback.Speed != 1.25 {
		t.Fatalf("settings playback.speed = %v", settings.Playback.Speed)
	}
}

func TestM64SilenceSkipToggle(t *testing.T) {
	base := t.TempDir()
	r, _ := startM64Router(t, base)

	if m64State(t, r).SilenceSkip {
		t.Fatalf("silence skip must default to off")
	}
	state := decodeM64State(t, callM64(t, r, "playback.comforts.set", map[string]any{"silence_skip": true}))
	if !state.SilenceSkip {
		t.Fatalf("silence skip not enabled")
	}

	// Persisted across restart.
	r.Stop()
	r2, _ := startM64Router(t, base)
	t.Cleanup(r2.Stop)
	if !m64State(t, r2).SilenceSkip {
		t.Fatalf("silence skip preference was not persisted")
	}
	state = decodeM64State(t, callM64(t, r2, "playback.comforts.set", map[string]any{"silence_skip": false}))
	if state.SilenceSkip {
		t.Fatalf("silence skip not disabled")
	}
	r2.Stop()
	r3, _ := startM64Router(t, base)
	t.Cleanup(r3.Stop)
	if m64State(t, r3).SilenceSkip {
		t.Fatalf("silence skip disable did not persist")
	}

	// Invalid JSON is rejected with a stable code.
	raw := []byte("{")
	var env m64Envelope
	if err := json.Unmarshal(r3.Call(context.Background(), "playback.comforts.set", raw), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.OK || env.Code != "invalid_argument" {
		t.Fatalf("invalid request = %+v", env)
	}
	if !strings.Contains(env.Error, "playback.comforts.set") {
		t.Fatalf("error lacks context: %q", env.Error)
	}
}
