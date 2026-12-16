package config

import (
	"math"
	"path/filepath"
	"testing"
)

func TestM93PlaybackPresetNormalization(t *testing.T) {
	store, err := NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	s := store.Get()
	if len(s.Playback.SleepPresetMinutes) != SleepPresetSlotCount ||
		len(s.Playback.SpeedPresetValues) != SpeedPresetSlotCount {
		t.Fatalf("default presets = %+v", s.Playback)
	}

	s.Playback.SleepPresetMinutes = []int{0, 3, 719, 900}
	s.Playback.SpeedPresetValues = []float64{0.1, math.NaN(), 0.9004, 1.5, 2.5, 1.234, math.Inf(1), 0.5}
	updated, err := store.Update(s)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	wantSleep := []int{5, 5, 720, 720}
	for i, want := range wantSleep {
		if updated.Playback.SleepPresetMinutes[i] != want {
			t.Fatalf("sleep = %v, want %v", updated.Playback.SleepPresetMinutes, wantSleep)
		}
	}
	wantSpeed := []float64{0.5, 0.75, 0.9, 1.0, 2.0, 1.23, 1.75, 0.5}
	for i, want := range wantSpeed {
		if math.Abs(updated.Playback.SpeedPresetValues[i]-want) > 1e-9 {
			t.Fatalf("speed = %v, want %v", updated.Playback.SpeedPresetValues, wantSpeed)
		}
	}

	// Wrong lengths fall back to full defaults.
	s.Playback.SleepPresetMinutes = []int{30}
	s.Playback.SpeedPresetValues = []float64{1.0}
	updated, err = store.Update(s)
	if err != nil {
		t.Fatalf("Update wrong length: %v", err)
	}
	if len(updated.Playback.SleepPresetMinutes) != SleepPresetSlotCount ||
		len(updated.Playback.SpeedPresetValues) != SpeedPresetSlotCount {
		t.Fatalf("wrong-length presets not reset: %+v", updated.Playback)
	}
	if updated.Playback.SleepPresetMinutes[0] != 15 || updated.Playback.SpeedPresetValues[2] != 0.9 {
		t.Fatalf("defaults after wrong length = %+v", updated.Playback)
	}

	// Snapshot isolation: mutating a Get copy must not mutate the store.
	snapshot := store.Get()
	snapshot.Playback.SleepPresetMinutes[0] = 700
	snapshot.Playback.SpeedPresetValues[0] = 1.9
	again := store.Get()
	if again.Playback.SleepPresetMinutes[0] != 15 || again.Playback.SpeedPresetValues[0] != 0.5 {
		t.Fatalf("store snapshot leaked mutation: %+v", again.Playback)
	}
}
