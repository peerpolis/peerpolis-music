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
	wantOfflineDir := filepath.Join(wantDataDir, "offline")
	if paths.OfflineDir != wantOfflineDir {
		t.Fatalf("OfflineDir = %q, want %q", paths.OfflineDir, wantOfflineDir)
	}
	wantMirrorDir := filepath.Join(wantDataDir, "library-mirror")
	if paths.MirrorDir != wantMirrorDir {
		t.Fatalf("MirrorDir = %q, want %q", paths.MirrorDir, wantMirrorDir)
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
	// UI M27.1: the legacy offline root is created lazily, never at startup.
	if _, statErr := os.Stat(paths.OfflineDir); !os.IsNotExist(statErr) {
		t.Fatalf("legacy offline dir %q must not be pre-created by EnsureDirs", paths.OfflineDir)
	}
	// UI M27.2: the remote-daemon mirror root is created lazily, never at startup.
	if _, statErr := os.Stat(paths.MirrorDir); !os.IsNotExist(statErr) {
		t.Fatalf("mirror dir %q must not be pre-created by EnsureDirs", paths.MirrorDir)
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
	if got.Metadata.TheAudioDBEnabled || got.Metadata.FanartTVEnabled || got.Metadata.LastFMEnabled || !got.Metadata.DeezerEnabled {
		t.Fatalf("expected optional enrichers disabled by default except Deezer (UI M94): %+v", got.Metadata)
	}
	if !got.Playback.PreferPeerPolisGroups || got.Playback.ExternalFallbackMode != ExternalFallbackAuto || got.Playback.QualityProfile != "lossless" {
		t.Fatalf("unexpected default playback resolver preferences: %+v", got.Playback)
	}

	if got.Playback.AudioBackend != AudioBackendAuto || !got.Playback.GaplessEnabled || got.Playback.CrossfadeSec != 0 ||
		got.Playback.ReplayGainMode != ReplayGainTrack || got.Playback.ReplayGainPreampDB != 0 || !got.Playback.ReplayGainPreventClipping ||
		got.Playback.EQEnabled || got.Playback.EQActivePresetID != "flat" {
		t.Fatalf("unexpected default audiophile playback settings: %+v", got.Playback)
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
	next.Playback.AudioBackend = "MPV"
	next.Playback.GaplessEnabled = false
	next.Playback.CrossfadeSec = 19.5
	next.Playback.ReplayGainMode = "ALBUM"
	next.Playback.ReplayGainPreampDB = 11.0
	next.Playback.ReplayGainPreventClipping = false
	next.Playback.EQEnabled = true
	next.Playback.EQActivePresetID = "  rock  "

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
	if updated.Playback.AudioBackend != AudioBackendMPV || updated.Playback.GaplessEnabled || updated.Playback.CrossfadeSec != MaxCrossfadeSec ||
		updated.Playback.ReplayGainMode != ReplayGainAlbum || updated.Playback.ReplayGainPreampDB != MaxReplayGainPreampDB ||
		updated.Playback.ReplayGainPreventClipping || !updated.Playback.EQEnabled || updated.Playback.EQActivePresetID != "rock" {
		t.Fatalf("expected clamped audiophile playback settings, got %+v", updated.Playback)
	}

	// Verify negative out-of-range values and invalid enums fall back / clamp cleanly.
	clampedNeg := updated
	clampedNeg.Playback.AudioBackend = "invalid-backend"
	clampedNeg.Playback.CrossfadeSec = -4.0
	clampedNeg.Playback.ReplayGainMode = "bogus"
	clampedNeg.Playback.ReplayGainPreampDB = -99.0
	clampedNeg.Playback.EQActivePresetID = "   "
	clampedRes, err := store.Update(clampedNeg)
	if err != nil {
		t.Fatalf("Update clampedNeg failed: %v", err)
	}
	if clampedRes.Playback.AudioBackend != AudioBackendAuto || clampedRes.Playback.CrossfadeSec != 0.0 ||
		clampedRes.Playback.ReplayGainMode != ReplayGainTrack || clampedRes.Playback.ReplayGainPreampDB != MinReplayGainPreampDB ||
		clampedRes.Playback.EQActivePresetID != "flat" {
		t.Fatalf("unexpected negative clamp/fallback result: %+v", clampedRes.Playback)
	}

	// Restore updated values before reload assertion below.
	if _, err := store.Update(updated); err != nil {
		t.Fatalf("restore updated settings: %v", err)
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
	if reloaded.Playback.AudioBackend != AudioBackendMPV || reloaded.Playback.CrossfadeSec != MaxCrossfadeSec ||
		reloaded.Playback.ReplayGainMode != ReplayGainAlbum || reloaded.Playback.ReplayGainPreampDB != MaxReplayGainPreampDB ||
		!reloaded.Playback.EQEnabled || reloaded.Playback.EQActivePresetID != "rock" {
		t.Fatalf("persisted audiophile playback mismatch: %+v", reloaded.Playback)
	}
}

func TestLegacyPreM6SettingsPreserveAudiophileDefaults(t *testing.T) {
	t.Parallel()

	settingsPath := filepath.Join(t.TempDir(), "legacy-settings.json")
	legacyJSON := `{"playback":{"quality_profile":"balanced","volume":0.6}}`
	if err := os.WriteFile(settingsPath, []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}

	store, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}
	got := store.Get().Playback
	if got.QualityProfile != "balanced" || got.Volume != 0.6 {
		t.Fatalf("legacy fields lost: %+v", got)
	}
	if got.AudioBackend != AudioBackendAuto || !got.GaplessEnabled || got.CrossfadeSec != 0 ||
		got.ReplayGainMode != ReplayGainTrack || !got.ReplayGainPreventClipping || got.EQActivePresetID != "flat" {
		t.Fatalf("audiophile defaults not preserved for legacy settings: %+v", got)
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

func TestM7SettingsRedactionAndNetworkPolicy(t *testing.T) {
	t.Parallel()

	settingsPath := filepath.Join(t.TempDir(), "settings-m7.json")
	store, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}

	def := store.Get()
	if def.Network.WiFiQualityProfile != "lossless" || def.Network.MeteredQualityProfile != "balanced" ||
		!def.Network.WiFiOnlyTier0Sync || !def.Network.WiFiOnlyProactiveSeeding ||
		def.Network.ChargingOnlySync || def.Network.OfflineModeForced {
		t.Fatalf("unexpected M7 network defaults: %+v", def.Network)
	}

	next := def
	next.Network.WiFiQualityProfile = "FASTEST"
	next.Network.MeteredQualityProfile = "BALANCED"
	next.Network.ChargingOnlySync = true
	next.Network.OfflineModeForced = false
	next.AcoustID.APIKey = "  acoust-secret  "
	next.AcoustID.FpcalcPath = "  /usr/bin/fpcalc  "
	next.Scrobble.ListenBrainzEnabled = true
	next.Scrobble.ListenBrainzToken = "  lb-token-xyz  "
	next.Scrobble.LastFMEnabled = true
	next.Scrobble.LastFMAPIKey = " lfm-key "
	next.Scrobble.LastFMAPISecret = " lfm-sec "
	next.Scrobble.LastFMSessionKey = " lfm-sk "

	updated, err := store.Update(next)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated.Network.WiFiQualityProfile != "fastest" || updated.AcoustID.APIKey != "acoust-secret" ||
		updated.AcoustID.FpcalcPath != "/usr/bin/fpcalc" {
		t.Fatalf("unexpected normalized M7 settings: %+v", updated)
	}

	// UI M79: scrobbling credentials are normalized out of the persisted fields and
	// handed to the secret-store migration instead of being written to settings.json.
	if updated.Scrobble.ListenBrainzToken != "" || updated.Scrobble.LastFMAPIKey != "" ||
		updated.Scrobble.LastFMAPISecret != "" || updated.Scrobble.LastFMSessionKey != "" {
		t.Fatalf("scrobbling credentials must not remain on the persisted fields: %+v", updated.Scrobble)
	}
	legacy := updated.Scrobble.TakeLegacySecrets()
	if legacy.ListenBrainzToken != "lb-token-xyz" || legacy.LastFMAPIKey != "lfm-key" ||
		legacy.LastFMAPISecret != "lfm-sec" || legacy.LastFMSessionKey != "lfm-sk" {
		t.Fatalf("expected migrated legacy secrets, got %+v", legacy)
	}

	toRedact := updated
	toRedact.Scrobble.LegacySecrets = legacy
	redacted := toRedact.RedactedForLog()
	if redacted.AcoustID.APIKey != "[REDACTED]" ||
		redacted.Scrobble.LegacySecrets.ListenBrainzToken != "[REDACTED]" ||
		redacted.Scrobble.LegacySecrets.LastFMAPIKey != "[REDACTED]" ||
		redacted.Scrobble.LegacySecrets.LastFMAPISecret != "[REDACTED]" ||
		redacted.Scrobble.LegacySecrets.LastFMSessionKey != "[REDACTED]" {
		t.Fatalf("expected secrets redacted: %+v", redacted)
	}

	// Policy evaluation tests
	netCfg := DefaultSettings().Network
	wifiDec := EvaluateNetworkPolicy(NetworkState{ConnectionType: ConnWiFi, IsCharging: true}, netCfg, "lossless")
	if wifiDec.EffectiveOffline || wifiDec.EffectiveQualityProfile != "lossless" || !wifiDec.Tier0SyncAllowed || !wifiDec.ProactiveSeedingAllowed {
		t.Fatalf("unexpected Wi-Fi decision: %+v", wifiDec)
	}

	meteredDec := EvaluateNetworkPolicy(NetworkState{ConnectionType: ConnMetered, IsCharging: true}, netCfg, "lossless")
	if meteredDec.EffectiveOffline || meteredDec.EffectiveQualityProfile != "balanced" ||
		meteredDec.Tier0SyncAllowed || meteredDec.Tier0SyncDeferReason != DeferReasonMetered ||
		meteredDec.ProactiveSeedingAllowed || meteredDec.ProactiveSeedingReason != DeferReasonMetered {
		t.Fatalf("unexpected metered decision: %+v", meteredDec)
	}

	netCfg.ChargingOnlySync = true
	notChargingDec := EvaluateNetworkPolicy(NetworkState{ConnectionType: ConnWiFi, IsCharging: false}, netCfg, "lossless")
	if notChargingDec.Tier0SyncAllowed || notChargingDec.Tier0SyncDeferReason != DeferReasonNotCharging ||
		notChargingDec.ProactiveSeedingAllowed || notChargingDec.ProactiveSeedingReason != DeferReasonNotCharging {
		t.Fatalf("unexpected not-charging decision: %+v", notChargingDec)
	}

	netCfg.OfflineModeForced = true
	offlineDec := EvaluateNetworkPolicy(NetworkState{ConnectionType: ConnWiFi, IsCharging: true}, netCfg, "lossless")
	if !offlineDec.EffectiveOffline || offlineDec.Tier0SyncAllowed || offlineDec.Tier0SyncDeferReason != DeferReasonOffline {
		t.Fatalf("unexpected forced offline decision: %+v", offlineDec)
	}
}

func TestM34SourceOrderDefaultsNormalizationAndPersistence(t *testing.T) {
	t.Parallel()

	wantDefault := []string{
		SourceKindArchive,
		SourceKindDebridCached,
		SourceKindPeerPolisGroup,
		SourceKindPublicSwarm,
		SourceKindYouTubeMusic,
	}
	if got := DefaultSourceOrder(); len(got) != len(wantDefault) ||
		got[0] != wantDefault[0] ||
		got[1] != wantDefault[1] ||
		got[2] != wantDefault[2] ||
		got[3] != wantDefault[3] ||
		got[4] != wantDefault[4] {
		t.Fatalf("DefaultSourceOrder() = %v, want %v", got, wantDefault)
	}

	normalized := NormalizeSourceOrder([]string{"  SWARM ", "Internet_Archive", "unknown_kind", "debrid", "swarm", "ytm"})
	wantNorm := []string{SourceKindPublicSwarm, SourceKindArchive, SourceKindDebridCached, SourceKindYouTubeMusic, SourceKindPeerPolisGroup}
	if len(normalized) != len(wantNorm) ||
		normalized[0] != wantNorm[0] ||
		normalized[1] != wantNorm[1] ||
		normalized[2] != wantNorm[2] ||
		normalized[3] != wantNorm[3] ||
		normalized[4] != wantNorm[4] {
		t.Fatalf("NormalizeSourceOrder() = %v, want %v", normalized, wantNorm)
	}

	settingsPath := filepath.Join(t.TempDir(), "settings-m34.json")
	store, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}
	def := store.Get()
	if len(def.Playback.SourceOrder) != 5 || def.Playback.SourceOrder[0] != SourceKindArchive || def.Playback.SourceOrder[4] != SourceKindYouTubeMusic {
		t.Fatalf("unexpected default SourceOrder: %v", def.Playback.SourceOrder)
	}
	if def.Playback.WeakTorrentMinSeeders != DefaultWeakTorrentMinSeeders {
		t.Fatalf("WeakTorrentMinSeeders = %d, want %d", def.Playback.WeakTorrentMinSeeders, DefaultWeakTorrentMinSeeders)
	}

	next := def
	next.Playback.SourceOrder = []string{"groups", "debrid_cached", "bogus", "groups"}
	next.Playback.WeakTorrentMinSeeders = 4
	updated, err := store.Update(next)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	wantPersisted := []string{SourceKindPeerPolisGroup, SourceKindDebridCached, SourceKindArchive, SourceKindPublicSwarm, SourceKindYouTubeMusic}
	if len(updated.Playback.SourceOrder) != len(wantPersisted) {
		t.Fatalf("updated SourceOrder = %v, want %v", updated.Playback.SourceOrder, wantPersisted)
	}
	for i := range wantPersisted {
		if updated.Playback.SourceOrder[i] != wantPersisted[i] {
			t.Fatalf("updated SourceOrder = %v, want %v", updated.Playback.SourceOrder, wantPersisted)
		}
	}
	if updated.Playback.WeakTorrentMinSeeders != 4 {
		t.Fatalf("updated WeakTorrentMinSeeders = %d, want 4", updated.Playback.WeakTorrentMinSeeders)
	}

	reloadedStore, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("reload SettingsStore failed: %v", err)
	}
	reloaded := reloadedStore.Get()
	for i := range wantPersisted {
		if reloaded.Playback.SourceOrder[i] != wantPersisted[i] {
			t.Fatalf("reloaded SourceOrder = %v, want %v", reloaded.Playback.SourceOrder, wantPersisted)
		}
	}
	if reloaded.Playback.WeakTorrentMinSeeders != 4 {
		t.Fatalf("reloaded WeakTorrentMinSeeders = %d, want 4", reloaded.Playback.WeakTorrentMinSeeders)
	}

	// Legacy JSON without WeakTorrentMinSeeders or youtube_music normalizes cleanly.
	legacyPath := filepath.Join(t.TempDir(), "settings-legacy-m38.json")
	if err := os.WriteFile(legacyPath, []byte(`{"playback":{"source_order":["public_swarm","archive","debrid_cached","peerpolis_groups"]}}`), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	legacyStore, err := NewSettingsStore(legacyPath)
	if err != nil {
		t.Fatalf("load legacy store: %v", err)
	}
	legacy := legacyStore.Get()
	if legacy.Playback.WeakTorrentMinSeeders != DefaultWeakTorrentMinSeeders {
		t.Fatalf("legacy WeakTorrentMinSeeders = %d, want %d", legacy.Playback.WeakTorrentMinSeeders, DefaultWeakTorrentMinSeeders)
	}
	if len(legacy.Playback.SourceOrder) != 5 || legacy.Playback.SourceOrder[4] != SourceKindYouTubeMusic {
		t.Fatalf("legacy SourceOrder = %v, want youtube_music appended last", legacy.Playback.SourceOrder)
	}
}

func TestM27_2MirrorSettingsDefaultsNormalizationAndEffectiveDir(t *testing.T) {
	t.Parallel()

	settingsPath := filepath.Join(t.TempDir(), "settings-m27-2.json")
	if err := os.WriteFile(settingsPath, []byte(`{"playback":{"quality_profile":"balanced"}}`), 0o600); err != nil {
		t.Fatalf("write legacy settings: %v", err)
	}
	store, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("NewSettingsStore failed: %v", err)
	}

	def := store.Get()
	if !def.Mirror.Enabled || def.Mirror.Dir != "" || def.Mirror.MaxBytes != DefaultMirrorMaxBytes {
		t.Fatalf("unexpected default MirrorSettings: %+v", def.Mirror)
	}
	defaultMirrorDir := filepath.Join(t.TempDir(), "library-mirror")
	if got := def.EffectiveMirrorDir(defaultMirrorDir); got != defaultMirrorDir {
		t.Fatalf("EffectiveMirrorDir(default) = %q, want %q", got, defaultMirrorDir)
	}
	if got := def.EffectiveMirrorDir(""); got != "" {
		t.Fatalf("EffectiveMirrorDir(empty) = %q, want empty", got)
	}

	customDir := filepath.Join(t.TempDir(), "custom-mirror")
	next := def
	next.Mirror.Enabled = false
	next.Mirror.Dir = "  " + customDir + "/  "
	next.Mirror.MaxBytes = 1024 // below MinMirrorMaxBytes -> clamped
	updated, err := store.Update(next)
	if err != nil {
		t.Fatalf("Update below-min failed: %v", err)
	}
	if updated.Mirror.Enabled || updated.Mirror.Dir != customDir+"/" || updated.Mirror.MaxBytes != MinMirrorMaxBytes {
		t.Fatalf("unexpected clamped MirrorSettings: %+v", updated.Mirror)
	}
	if got := updated.EffectiveMirrorDir(defaultMirrorDir); got != customDir {
		t.Fatalf("EffectiveMirrorDir(override) = %q, want %q", got, customDir)
	}

	// Zero max_bytes falls back to DefaultMirrorMaxBytes.
	zeroBudget := updated
	zeroBudget.Mirror.MaxBytes = 0
	zeroBudget.Mirror.Dir = "   "
	updatedZero, err := store.Update(zeroBudget)
	if err != nil {
		t.Fatalf("Update zero failed: %v", err)
	}
	if updatedZero.Mirror.Dir != "" || updatedZero.Mirror.MaxBytes != DefaultMirrorMaxBytes {
		t.Fatalf("unexpected zero-normalized MirrorSettings: %+v", updatedZero.Mirror)
	}

	// Custom valid budget persists across reload.
	customBudget := updatedZero
	customBudget.Mirror.Enabled = true
	customBudget.Mirror.Dir = "  " + customDir + "  "
	customBudget.Mirror.MaxBytes = 2 << 30
	if _, err := store.Update(customBudget); err != nil {
		t.Fatalf("Update custom failed: %v", err)
	}
	reloaded, err := NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	gotReloaded := reloaded.Get().Mirror
	if !gotReloaded.Enabled || gotReloaded.Dir != customDir || gotReloaded.MaxBytes != 2<<30 {
		t.Fatalf("reloaded MirrorSettings mismatch: %+v", gotReloaded)
	}
}

func TestM94DefaultSettingsEnableDeezerButRespectPersistedFalse(t *testing.T) {
	t.Parallel()
	if !DefaultSettings().Metadata.DeezerEnabled {
		t.Fatal("fresh defaults must enable Deezer public metadata (UI M94)")
	}
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"metadata":{"deezer_enabled":false}}`), 0o600); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	store, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	if store.Get().Metadata.DeezerEnabled {
		t.Fatal("persisted deezer_enabled=false must remain respected after load")
	}
}
