package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDebridSettingsDefaultsAndNormalization(t *testing.T) {
	def := DefaultSettings()
	if !def.Debrid.Enabled {
		t.Fatal("debrid should be enabled by default")
	}
	if !def.Playback.PrefetchEnabled || !def.Playback.PrefetchTier4 || def.Playback.WarmOnAlbumView || def.Playback.AlbumAutoCache || !def.Playback.PreferDebridOverSwarm {
		t.Fatalf("unexpected playback debrid defaults: %+v", def.Playback)
	}
	if !def.Network.WiFiOnlyAlbumCache || def.Network.PrefetchOnMetered {
		t.Fatalf("unexpected network defaults: %+v", def.Network)
	}

	s := def
	s.Debrid.Providers = []DebridProviderSettings{
		{ID: " a ", Kind: "real-debrid", Token: " tok ", Enabled: true},
		{ID: "a", Kind: "torbox", Token: "dupe"},
		{ID: "b", Kind: "nonsense"},
	}
	norm := normalizeSettings(s)
	if len(norm.Debrid.Providers) != 1 {
		t.Fatalf("expected duplicate/invalid providers dropped, got %+v", norm.Debrid.Providers)
	}
	p := norm.Debrid.Providers[0]
	if p.ID != "a" || p.Kind != "realdebrid" || p.Token != "tok" || p.PriorityOrder <= 0 {
		t.Fatalf("unexpected normalized provider: %+v", p)
	}
}

func TestSettingsBridgePayloadMasksDebridTokens(t *testing.T) {
	s := DefaultSettings()
	s.Debrid.Providers = []DebridProviderSettings{{
		ID: "rd", Kind: "realdebrid", Name: "RD", Token: "supersecrettoken", Enabled: true, PriorityOrder: 10,
	}}
	payload := SettingsBridgePayload(s)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if strings.Contains(string(raw), "supersecrettoken") {
		t.Fatalf("token leaked into bridge payload: %s", string(raw))
	}
	debrid := payload["debrid"].(map[string]any)
	providers := debrid["providers"].([]any)
	first := providers[0].(map[string]any)
	if first["token_set"] != true {
		t.Fatalf("token_set missing: %+v", first)
	}
	if first["token_hint"] != "oken" {
		t.Fatalf("token_hint = %v", first["token_hint"])
	}
}

func TestSettingsStoreMutateIsAtomicUnderConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = store.Mutate(func(next *Settings) error {
				next.Playback.PrefetchEnabled = !next.Playback.PrefetchEnabled
				return nil
			})
		}()
	}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = store.Mutate(func(next *Settings) error {
				next.Network.PrefetchOnMetered = true
				return nil
			})
		}()
	}
	wg.Wait()

	reopened, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if !reopened.Get().Network.PrefetchOnMetered {
		t.Fatal("concurrent mutation lost the network toggle")
	}
	// Provider CRUD and playback saves must not lose each other.
	_, err = store.Mutate(func(next *Settings) error {
		next.Debrid.Providers = []DebridProviderSettings{{ID: "rd", Kind: "realdebrid", Token: "t0ken-value", Enabled: true, PriorityOrder: 10}}
		return nil
	})
	if err != nil {
		t.Fatalf("seed provider: %v", err)
	}
	_, err = store.Mutate(func(next *Settings) error {
		next.Playback.AlbumAutoCache = true
		return nil
	})
	if err != nil {
		t.Fatalf("toggle album cache: %v", err)
	}
	final := store.Get()
	if len(final.Debrid.Providers) != 1 || !final.Playback.AlbumAutoCache {
		t.Fatalf("lost update between provider and playback mutations: %+v", final)
	}
}

func TestSettingsStoreTightensLegacyPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"playback":{"quality_profile":"lossless"}}`), 0o644); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	if _, err := NewSettingsStore(path); err != nil {
		t.Fatalf("load: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("legacy settings mode = %o, want 600", info.Mode().Perm())
	}
}

func TestM19CloudSettingsDefaultsAndClamp(t *testing.T) {
	s := DefaultSettings()
	if s.Debrid.Cloud.Mode != DebridCloudModeManual {
		t.Fatalf("default mode = %q, want manual", s.Debrid.Cloud.Mode)
	}
	if s.Debrid.Cloud.MaxConcurrentJobs != 2 || s.Debrid.Cloud.PerProviderCap != 1 {
		t.Fatalf("default caps = %+v", s.Debrid.Cloud)
	}
	if s.Debrid.Cloud.AutoDownloadAfterCache {
		t.Fatalf("auto-download must default off")
	}
	clamped := NormalizeCloud(DebridCloudSettings{
		Mode: "AUTO", MaxConcurrentJobs: 99, PerProviderCap: 0, AutoDownloadAfterCache: true,
	})
	if clamped.Mode != DebridCloudModeAuto || clamped.MaxConcurrentJobs != 8 || clamped.PerProviderCap != 1 {
		t.Fatalf("clamp = %+v", clamped)
	}
	legacy := DebridCloudSettings{}
	if NormalizeCloud(legacy).Mode != DebridCloudModeManual {
		t.Fatalf("empty mode must normalize to manual")
	}
}
