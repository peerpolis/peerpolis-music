package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePathsUsesXDGEnvAndOverrides(t *testing.T) {
	cfgBase := t.TempDir()
	cacheBase := t.TempDir()
	dataBase := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgBase)
	t.Setenv("XDG_CACHE_HOME", cacheBase)
	t.Setenv("XDG_DATA_HOME", dataBase)

	paths, err := ResolvePaths("", "")
	if err != nil {
		t.Fatalf("ResolvePaths failed: %v", err)
	}
	wantCfgDir := filepath.Join(cfgBase, AppDirName)
	wantCacheDir := filepath.Join(cacheBase, AppDirName)
	wantDataDir := filepath.Join(dataBase, AppDirName)
	wantPluginsDir := filepath.Join(wantDataDir, "plugins")
	if paths.ConfigDir != wantCfgDir {
		t.Fatalf("ConfigDir = %q, want %q", paths.ConfigDir, wantCfgDir)
	}
	if paths.CacheDir != wantCacheDir {
		t.Fatalf("CacheDir = %q, want %q", paths.CacheDir, wantCacheDir)
	}
	if paths.SettingsFile != filepath.Join(wantCfgDir, "settings.json") {
		t.Fatalf("SettingsFile = %q", paths.SettingsFile)
	}
	if paths.MetadataDBPath != filepath.Join(wantCacheDir, "metadata.db") {
		t.Fatalf("MetadataDBPath = %q", paths.MetadataDBPath)
	}
	if paths.ArtworkDir != filepath.Join(wantCacheDir, "artwork") {
		t.Fatalf("ArtworkDir = %q", paths.ArtworkDir)
	}
	if paths.DataDir != wantDataDir || paths.PluginsDir != wantPluginsDir {
		t.Fatalf("DataDir=%q PluginsDir=%q, want %q / %q", paths.DataDir, paths.PluginsDir, wantDataDir, wantPluginsDir)
	}

	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs failed: %v", err)
	}
	for _, dir := range []string{paths.ConfigDir, paths.CacheDir, paths.ArtworkDir, paths.PluginsDir} {
		info, statErr := os.Stat(dir)
		if statErr != nil || !info.IsDir() {
			t.Fatalf("expected directory %q to exist", dir)
		}
	}

	overrideCfg := filepath.Join(t.TempDir(), "custom-cfg")
	overrideCache := filepath.Join(t.TempDir(), "custom-cache")
	overridePlugins := filepath.Join(t.TempDir(), "custom-plugins")
	overridden, err := ResolvePathsWithPlugins(overrideCfg, overrideCache, overridePlugins)
	if err != nil {
		t.Fatalf("ResolvePathsWithPlugins failed: %v", err)
	}
	if overridden.ConfigDir != overrideCfg || overridden.CacheDir != overrideCache || overridden.PluginsDir != overridePlugins {
		t.Fatalf("unexpected overridden paths: %+v", overridden)
	}
}

func TestSettingsStoreDefaultsAndPersistence(t *testing.T) {
	t.Parallel()

	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	store, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}

	got := store.Get()
	if !got.Metadata.MusicBrainzEnabled || !got.Metadata.CoverArtArchiveEnabled || !got.Metadata.ListenBrainzEnabled || !got.Metadata.LRCLIBEnabled {
		t.Fatalf("expected core providers enabled by default: %+v", got.Metadata)
	}
	if got.Metadata.TheAudioDBEnabled || got.Metadata.FanartTVEnabled || got.Metadata.LastFMEnabled || got.Metadata.DeezerEnabled {
		t.Fatalf("expected optional enrichers disabled by default: %+v", got.Metadata)
	}
	if !got.Playback.PreferPeerPolisGroups || got.Playback.ExternalFallbackMode != ExternalFallbackAuto || got.Playback.QualityProfile != "lossless" {
		t.Fatalf("unexpected default playback resolver preferences: %+v", got.Playback)
	}

	next := got
	next.Metadata.TheAudioDBEnabled = true
	next.Metadata.TheAudioDBAPIKey = "  key-123  "
	next.Metadata.DeezerEnabled = true
	next.Metadata.ListenBrainzEnabled = false
	next.Daemon.GRPCAddr = "  127.0.0.1:17421  "
	next.Daemon.StreamBaseURLOverride = " http://127.0.0.1:17420/ "
	next.Playback.QualityProfile = "BALANCED"
	next.Playback.PreferPeerPolisGroups = false
	next.Playback.ExternalFallbackMode = "ASK"
	next.Playback.AudioOutputDeviceID = " alsa_output.pci "
	next.Playback.Volume = 1.5

	updated, err := store.Update(next)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Metadata.TheAudioDBAPIKey != "key-123" {
		t.Fatalf("expected trimmed API key, got %q", updated.Metadata.TheAudioDBAPIKey)
	}
	if updated.Daemon.GRPCAddr != "127.0.0.1:17421" || updated.Daemon.StreamBaseURLOverride != "http://127.0.0.1:17420" {
		t.Fatalf("expected normalized daemon settings, got %+v", updated.Daemon)
	}
	if updated.Playback.QualityProfile != "balanced" || updated.Playback.PreferPeerPolisGroups || updated.Playback.ExternalFallbackMode != ExternalFallbackAsk || updated.Playback.Volume != 1.0 {
		t.Fatalf("expected normalized playback settings, got %+v", updated.Playback)
	}

	reloadedStore, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("reload SettingsStore failed: %v", err)
	}
	reloaded := reloadedStore.Get()
	if !reloaded.Metadata.TheAudioDBEnabled || reloaded.Metadata.TheAudioDBAPIKey != "key-123" || !reloaded.Metadata.DeezerEnabled || reloaded.Metadata.ListenBrainzEnabled {
		t.Fatalf("persisted settings mismatch: %+v", reloaded.Metadata)
	}
	if reloaded.Daemon.GRPCAddr != "127.0.0.1:17421" || reloaded.Playback.QualityProfile != "balanced" || reloaded.Playback.PreferPeerPolisGroups || reloaded.Playback.ExternalFallbackMode != ExternalFallbackAsk {
		t.Fatalf("persisted daemon/playback mismatch: daemon=%+v playback=%+v", reloaded.Daemon, reloaded.Playback)
	}
}

func TestDefaultDaemonGRPCAddr(t *testing.T) {
	rtDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rtDir)
	got := DefaultDaemonGRPCAddr()
	want := "unix://" + filepath.Join(rtDir, "peerpolis.sock")
	if got != want {
		t.Fatalf("DefaultDaemonGRPCAddr() = %q, want %q", got, want)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	if fallback := DefaultDaemonGRPCAddr(); fallback != DefaultDaemonTCPAddr {
		t.Fatalf("DefaultDaemonGRPCAddr() fallback = %q, want %q", fallback, DefaultDaemonTCPAddr)
	}
}

func TestEnvDaemonGRPCAddr(t *testing.T) {
	t.Setenv("PEERPOLIS_GRPC_ADDR", "")
	t.Setenv("PEERPOLIS_DAEMON_ADDR", "")
	if got := EnvDaemonGRPCAddr(); got != "" {
		t.Fatalf("EnvDaemonGRPCAddr() = %q, want empty", got)
	}

	t.Setenv("PEERPOLIS_DAEMON_ADDR", "127.0.0.1:17422")
	if got := EnvDaemonGRPCAddr(); got != "127.0.0.1:17422" {
		t.Fatalf("EnvDaemonGRPCAddr() fallback = %q, want 127.0.0.1:17422", got)
	}

	t.Setenv("PEERPOLIS_GRPC_ADDR", "  unix:///tmp/pp-node-a/peerpolis.sock  ")
	if got := EnvDaemonGRPCAddr(); got != "unix:///tmp/pp-node-a/peerpolis.sock" {
		t.Fatalf("EnvDaemonGRPCAddr() primary = %q, want unix:///tmp/pp-node-a/peerpolis.sock", got)
	}
}
