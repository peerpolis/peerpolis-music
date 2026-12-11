package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// UI M66.2: Chromecast is enabled unless the settings file explicitly says no.
func TestCastChromecastEnabledDefaultAndRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	if !store.Get().Cast.ChromecastCastingEnabled() {
		t.Fatal("default must be enabled")
	}
	raw, err := json.Marshal(store.Get())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"chromecast_enabled":true`) {
		t.Fatalf("serialized settings miss chromecast_enabled=true: %s", raw)
	}

	next := store.Get()
	disabled := false
	next.Cast.ChromecastEnabled = &disabled
	if _, err := store.Update(next); err != nil {
		t.Fatalf("Update: %v", err)
	}
	reloaded, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Get().Cast.ChromecastCastingEnabled() {
		t.Fatal("disabled setting was not persisted")
	}

	// A legacy file without the field keeps the default-on behavior.
	legacy := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"cast":{"last_device_name":"Old TV"}}`), 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	loaded, err := NewSettingsStore(legacy)
	if err != nil {
		t.Fatalf("load legacy: %v", err)
	}
	if !loaded.Get().Cast.ChromecastCastingEnabled() {
		t.Fatal("legacy settings without the field must default to enabled")
	}
}
