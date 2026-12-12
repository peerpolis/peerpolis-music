package config

import "testing"

func TestM84VolumeRestoredAndClamped(t *testing.T) {
	var s Settings
	s.Playback.Volume = 1.7
	s.Playback.PauseOnMute = true
	s = normalizeSettings(s)
	if s.Playback.Volume != 1 {
		t.Fatalf("volume clamp = %v, want 1", s.Playback.Volume)
	}
	s.Playback.Volume = -0.2
	s = normalizeSettings(s)
	if s.Playback.Volume != 0 {
		t.Fatalf("volume clamp = %v, want 0", s.Playback.Volume)
	}
	if !s.Playback.PauseOnMute {
		t.Fatal("pause_on_mute was not preserved")
	}
}
