package app

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

type m93Presets struct {
	SleepPresetMinutes []int     `json:"sleep_preset_minutes"`
	SpeedPresetValues  []float64 `json:"speed_preset_values"`
}

func decodeM93Presets(t *testing.T, env m64Envelope) m93Presets {
	t.Helper()
	if !env.OK {
		t.Fatalf("presets call failed: code=%q error=%q", env.Code, env.Error)
	}
	var got m93Presets
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatalf("decode preset payload: %v", err)
	}
	return got
}

func m93Settings(t *testing.T, r *Router) config.Settings {
	t.Helper()
	env := callM64(t, r, "settings.get", map[string]any{})
	if !env.OK {
		t.Fatalf("settings.get failed: %s", env.Error)
	}
	var settings config.Settings
	if err := json.Unmarshal(env.Data, &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	return settings
}

func assertSleepPresets(t *testing.T, got, want []int) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sleep presets = %v, want %v", got, want)
	}
}

func assertSpeedPresets(t *testing.T, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("speed presets = %v, want %v", got, want)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("speed presets = %v, want %v", got, want)
		}
	}
}

func TestM93SleepPresetAdjustResetClampAndPersist(t *testing.T) {
	base := t.TempDir()
	r, events := startM64Router(t, base)
	t.Cleanup(r.Stop)

	settings := m93Settings(t, r)
	assertSleepPresets(t, settings.Playback.SleepPresetMinutes, []int{15, 30, 60, 90})
	assertSpeedPresets(t, settings.Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0})

	events.reset()
	got := decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 0, "delta": 5}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{20, 30, 60, 90})
	updated := events.byType("settings.updated")
	if len(updated) != 1 {
		t.Fatalf("settings.updated events = %d, want 1", len(updated))
	}
	pb, _ := updated[0].Payload["playback"].(map[string]any)
	if arr, _ := pb["sleep_preset_minutes"].([]any); len(arr) != 4 || arr[0].(float64) != 20 {
		t.Fatalf("settings.updated playback = %+v", pb)
	}

	// Clamp and 5-minute grid rounding.
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 0, "delta": -1000}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{5, 30, 60, 90})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 1, "delta": 10000}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{5, 720, 60, 90})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 2, "delta": 3}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{5, 720, 65, 90})

	// Reset writes the slot default, including the 90-minute slot.
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.reset",
		map[string]any{"kind": "sleep", "slot": 2}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{5, 720, 60, 90})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.reset",
		map[string]any{"kind": "sleep", "slot": 3}))
	assertSleepPresets(t, got.SleepPresetMinutes, []int{5, 720, 60, 90})

	// Persist a distinctive value, restart, and read it back from settings.get.
	decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 0, "delta": 10}))
	decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 2, "delta": -5}))
	r.Stop()
	r2, _ := startM64Router(t, base)
	t.Cleanup(r2.Stop)
	assertSleepPresets(t, m93Settings(t, r2).Playback.SleepPresetMinutes,
		[]int{15, 720, 55, 90})

	// Invalid requests never mutate the store.
	for _, req := range []map[string]any{
		{"kind": "bogus", "slot": 0, "delta": 5},
		{"kind": "sleep", "slot": -1, "delta": 5},
		{"kind": "sleep", "slot": 4, "delta": 5},
		{"kind": "sleep", "slot": 0, "delta": 0},
		{"kind": "sleep", "slot": 0},
	} {
		if env := callM64(t, r2, "playback.comforts.presets.adjust", req); env.OK || env.Code != "invalid_argument" {
			t.Fatalf("adjust %+v accepted: %+v", req, env)
		}
	}
	for _, req := range []map[string]any{
		{"kind": "bogus", "slot": 0},
		{"kind": "sleep", "slot": -1},
		{"kind": "sleep", "slot": 4},
	} {
		if env := callM64(t, r2, "playback.comforts.presets.reset", req); env.OK || env.Code != "invalid_argument" {
			t.Fatalf("reset %+v accepted: %+v", req, env)
		}
	}
}

func TestM93SpeedPresetAdjustClampFixed1xAndPersist(t *testing.T) {
	base := t.TempDir()
	r, events := startM64Router(t, base)
	t.Cleanup(r.Stop)

	settings := m93Settings(t, r)
	assertSpeedPresets(t, settings.Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0})

	events.reset()
	got := decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 2, "delta": 0.05}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.95, 1.0, 1.25, 1.5, 1.75, 2.0})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 2, "delta": -0.1}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.5, 1.75, 2.0})
	updated := events.byType("settings.updated")
	if len(updated) != 2 {
		t.Fatalf("settings.updated events = %d, want 2", len(updated))
	}
	pb, _ := updated[len(updated)-1].Payload["playback"].(map[string]any)
	if arr, _ := pb["speed_preset_values"].([]any); len(arr) != 8 || math.Abs(arr[2].(float64)-0.85) > 1e-9 {
		t.Fatalf("settings.updated playback = %+v", pb)
	}

	// Clamp to [0.5, 2.0] and round to two decimals.
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 0, "delta": -5}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.5, 1.75, 2.0})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 7, "delta": 5}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.5, 1.75, 2.0})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 5, "delta": 0.004}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.5, 1.75, 2.0})
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 5, "delta": 0.006}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.51, 1.75, 2.0})

	// Slot 3 (1.00x) rejects adjust and reset is a successful no-op.
	if env := callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 3, "delta": 0.05}); env.OK || env.Code != "invalid_argument" {
		t.Fatalf("fixed 1.00x slot adjust = %+v", env)
	}
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.reset",
		map[string]any{"kind": "speed", "slot": 3}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.85, 1.0, 1.25, 1.51, 1.75, 2.0})

	// Reset writes the default for the slot.
	got = decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.reset",
		map[string]any{"kind": "speed", "slot": 2}))
	assertSpeedPresets(t, got.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 1.25, 1.51, 1.75, 2.0})

	// Restart persistence.
	decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 4, "delta": 0.05}))
	r.Stop()
	r2, _ := startM64Router(t, base)
	t.Cleanup(r2.Stop)
	assertSpeedPresets(t, m93Settings(t, r2).Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 1.3, 1.51, 1.75, 2.0})

	// A settings.update cannot make 1.00x editable or escape clamps.
	env := callM64(t, r2, "settings.update", map[string]any{
		"playback": map[string]any{
			"speed_preset_values": []float64{0.1, 0.75, 0.9, 1.5, 3.0, 1.5, 1.75, 2.0},
		},
	})
	if !env.OK {
		t.Fatalf("settings.update failed: %s", env.Error)
	}
	assertSpeedPresets(t, m93Settings(t, r2).Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 2.0, 1.5, 1.75, 2.0})

	// Invalid requests.
	for _, req := range []map[string]any{
		{"kind": "bogus", "slot": 0, "delta": 0.05},
		{"kind": "speed", "slot": -1, "delta": 0.05},
		{"kind": "speed", "slot": 8, "delta": 0.05},
		{"kind": "speed", "slot": 0, "delta": 0},
		{"kind": "speed", "slot": 0},
	} {
		if env := callM64(t, r2, "playback.comforts.presets.adjust", req); env.OK || env.Code != "invalid_argument" {
			t.Fatalf("speed adjust %+v accepted: %+v", req, env)
		}
	}
	for _, req := range []map[string]any{
		{"kind": "speed", "slot": -1},
		{"kind": "speed", "slot": 8},
	} {
		if env := callM64(t, r2, "playback.comforts.presets.reset", req); env.OK || env.Code != "invalid_argument" {
			t.Fatalf("speed reset %+v accepted: %+v", req, env)
		}
	}
}

func TestM93SleepTimerEndOfAlbumModeAndExclusiveSelector(t *testing.T) {
	base := t.TempDir()
	r, events := startM64Router(t, base)
	t.Cleanup(r.Stop)

	settings := m93Settings(t, r)
	assertSleepPresets(t, settings.Playback.SleepPresetMinutes, []int{15, 30, 60, 90})
	assertSpeedPresets(t, settings.Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0})

	events.reset()
	state := decodeM64State(t, callM64(t, r, "playback.comforts.sleep_timer.set",
		map[string]any{"end_of_album": true}))
	if state.SleepTimer.Mode != "end_of_album" || state.SleepTimer.Minutes != 0 || state.SleepTimer.DeadlineUnix != 0 {
		t.Fatalf("end_of_album armed state = %+v", state.SleepTimer)
	}
	if got := m64State(t, r).SleepTimer.Mode; got != "end_of_album" {
		t.Fatalf("comforts.get mode = %q, want end_of_album", got)
	}
	if len(events.byType("playback.comforts.updated")) == 0 {
		t.Fatalf("end_of_album did not emit playback.comforts.updated")
	}

	events.reset()
	env := callM64(t, r, "playback.comforts.track_ended", map[string]any{})
	var ended struct {
		Stop bool `json:"stop"`
	}
	if err := json.Unmarshal(env.Data, &ended); err != nil || !ended.Stop {
		t.Fatalf("first track_ended = %s, want stop=true", env.Data)
	}
	fired := events.byType("playback.comforts.sleep_timer_fired")
	if len(fired) != 1 || fired[0].Payload["reason"] != "end_of_album" {
		t.Fatalf("end_of_album fired events = %+v", fired)
	}
	if state := m64State(t, r); state.SleepTimer.Mode != "off" || state.SleepTimer.Minutes != 0 {
		t.Fatalf("state after track_ended = %+v", state.SleepTimer)
	}
	events.reset()
	env = callM64(t, r, "playback.comforts.track_ended", map[string]any{})
	if err := json.Unmarshal(env.Data, &ended); err != nil || ended.Stop {
		t.Fatalf("second track_ended = %s, want stop=false", env.Data)
	}
	if got := events.byType("playback.comforts.sleep_timer_fired"); len(got) != 0 {
		t.Fatalf("second track_ended fired again: %+v", got)
	}

	// End-of-track still reports its own reason.
	decodeM64State(t, callM64(t, r, "playback.comforts.sleep_timer.set",
		map[string]any{"end_of_track": true}))
	events.reset()
	env = callM64(t, r, "playback.comforts.track_ended", map[string]any{})
	if err := json.Unmarshal(env.Data, &ended); err != nil || !ended.Stop {
		t.Fatalf("end_of_track track_ended = %s, want stop=true", env.Data)
	}
	fired = events.byType("playback.comforts.sleep_timer_fired")
	if len(fired) != 1 || fired[0].Payload["reason"] != "end_of_track" {
		t.Fatalf("end_of_track fired events = %+v", fired)
	}

	// Conflicting selectors are rejected without arming a mode.
	for _, req := range []map[string]any{
		{"end_of_track": true, "end_of_album": true},
		{"end_of_album": true, "minutes": 15},
		{"end_of_track": true, "minutes": 15},
	} {
		if env := callM64(t, r, "playback.comforts.sleep_timer.set", req); env.OK || env.Code != "invalid_argument" {
			t.Fatalf("conflicting selector %+v accepted: %+v", req, env)
		}
	}
	if got := m64State(t, r).SleepTimer.Mode; got != "off" {
		t.Fatalf("mode after rejected selector = %q, want off", got)
	}

	// Presets persist across a full router restart on the same data dir.
	decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "sleep", "slot": 1, "delta": 5}))
	decodeM93Presets(t, callM64(t, r, "playback.comforts.presets.adjust",
		map[string]any{"kind": "speed", "slot": 2, "delta": 0.05}))
	r.Stop()
	r2, _ := startM64Router(t, base)
	t.Cleanup(r2.Stop)
	settings = m93Settings(t, r2)
	assertSleepPresets(t, settings.Playback.SleepPresetMinutes, []int{15, 35, 60, 90})
	assertSpeedPresets(t, settings.Playback.SpeedPresetValues,
		[]float64{0.5, 0.75, 0.95, 1.0, 1.25, 1.5, 1.75, 2.0})
}
