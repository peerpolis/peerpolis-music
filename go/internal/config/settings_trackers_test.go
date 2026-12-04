package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrackerSettingsDefaults(t *testing.T) {
	def := DefaultSettings()
	if !def.Trackers.UseManagedTrackers {
		t.Fatal("use_managed_trackers should default to true")
	}
	if def.Trackers.AutoEnableDiscovered {
		t.Fatal("auto_enable_discovered should default to false")
	}

	// The settings file must never carry tracker records or URLs.
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatalf("marshal defaults: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal defaults: %v", err)
	}
	trackers, ok := decoded["trackers"].(map[string]any)
	if !ok {
		t.Fatalf("trackers section missing from settings JSON: %s", raw)
	}
	if len(trackers) != 2 {
		t.Fatalf("trackers settings must expose only two booleans, got %+v", trackers)
	}
	if _, exists := trackers["records"]; exists {
		t.Fatalf("trackers settings must not carry records: %+v", trackers)
	}
	if strings.Contains(string(raw), "http://") || strings.Contains(string(raw), "https://") || strings.Contains(string(raw), "udp://") {
		t.Fatalf("default settings leaked a tracker URL: %s", raw)
	}
}

func TestTrackerSettingsPartialOverlayPreservesOtherSections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}

	// Recreate the partial-overlay path used by settings.update: unmarshal the
	// payload over the current settings snapshot.
	next := store.Get()
	if err := json.Unmarshal([]byte(`{"trackers":{"auto_enable_discovered":true}}`), &next); err != nil {
		t.Fatalf("overlay: %v", err)
	}
	updated, err := store.Update(next)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !updated.Trackers.UseManagedTrackers {
		t.Fatal("partial overlay must preserve use_managed_trackers default true")
	}
	if !updated.Trackers.AutoEnableDiscovered {
		t.Fatal("partial overlay must apply auto_enable_discovered")
	}
	if updated.Playback.QualityProfile == "" || !updated.Debrid.Enabled {
		t.Fatalf("partial overlay damaged unrelated settings: %+v", updated)
	}

	reloaded, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !reloaded.Get().Trackers.AutoEnableDiscovered || !reloaded.Get().Trackers.UseManagedTrackers {
		t.Fatalf("tracker preferences not persisted: %+v", reloaded.Get().Trackers)
	}
}

func TestTrackerSettingsBridgePayload(t *testing.T) {
	s := DefaultSettings()
	s.Trackers.AutoEnableDiscovered = true
	payload := SettingsBridgePayload(s)

	trackers, ok := payload["trackers"].(map[string]any)
	if !ok {
		t.Fatalf("bridge payload missing trackers: %+v", payload)
	}
	if trackers["use_managed_trackers"] != true {
		t.Fatalf("use_managed_trackers = %v", trackers["use_managed_trackers"])
	}
	if trackers["auto_enable_discovered"] != true {
		t.Fatalf("auto_enable_discovered = %v", trackers["auto_enable_discovered"])
	}
	for key := range trackers {
		if key != "use_managed_trackers" && key != "auto_enable_discovered" {
			t.Fatalf("unexpected trackers bridge key %q", key)
		}
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	for _, marker := range []string{"SUPERSECRET", "tracker.invalid", "tracker_url", "\"records\"", "announce"} {
		if strings.Contains(string(raw), marker) {
			t.Fatalf("bridge payload contains %q: %s", marker, raw)
		}
	}
}

func TestTrackerSettingsRedactedForLogIsUnchanged(t *testing.T) {
	s := DefaultSettings()
	s.Trackers = TrackerSettings{UseManagedTrackers: false, AutoEnableDiscovered: true}
	redacted := s.RedactedForLog()
	if redacted.Trackers != s.Trackers {
		t.Fatalf("tracker preferences must not be redacted: got %+v want %+v", redacted.Trackers, s.Trackers)
	}
}
