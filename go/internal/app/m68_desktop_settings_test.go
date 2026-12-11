package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

func TestM68DesktopSettingsDefaultsAndValidation(t *testing.T) {
	t.Parallel()
	r, _ := startM68Router(t)

	env := callM68(t, r, "settings.get", nil)
	if !env.OK {
		t.Fatalf("settings.get: %s", env.Error)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatal(err)
	}
	desktop := got["desktop"]
	if desktop == nil {
		t.Fatal("settings.get is missing desktop")
	}
	wantDefaults := map[string]any{
		"tray_enabled": true, "close_to_tray": true, "close_to_tray_hint_shown": false,
		"notifications_enabled": true, "notify_downloads": true, "notify_playback_errors": true,
		"notify_update_available": true, "notifications_include_titles": false,
		"update_check_enabled": false, "update_channel": "stable",
		"update_notice_dismissed_version": "", "crash_reports_enabled": false,
	}
	for key, want := range wantDefaults {
		if desktop[key] != want {
			t.Fatalf("desktop[%s] = %v, want %v", key, desktop[key], want)
		}
	}

	// Junk channel and dismissed version are normalized; unknown keys are ignored.
	env = callM68(t, r, "settings.update", map[string]any{
		"desktop": map[string]any{
			"update_channel":                  "BETA",
			"update_notice_dismissed_version": "1.2.3-rc.1",
			"tray_enabled":                    false,
			"notifications_include_titles":    true,
			"unknown_future_key":              "ignored",
		},
	})
	if !env.OK {
		t.Fatalf("settings.update: %s", env.Error)
	}
	d := r.DesktopSettingsForTest()
	if d.UpdateChannel != "beta" || d.UpdateNoticeDismissedVersion != "1.2.3-rc.1" {
		t.Fatalf("normalization failed: %+v", d)
	}
	if d.TrayEnabled || !d.NotificationsIncludeTitles {
		t.Fatalf("boolean update failed: %+v", d)
	}
	if !d.CloseToTray || !d.NotificationsEnabled || !d.NotifyDownloads {
		t.Fatalf("partial update reset other keys: %+v", d)
	}

	// Invalid values fall back safely.
	if env := callM68(t, r, "settings.update", map[string]any{"desktop": map[string]any{
		"update_channel": "nightly", "update_notice_dismissed_version": "not-a-version",
	}}); !env.OK {
		t.Fatalf("settings.update: %s", env.Error)
	}
	d = r.DesktopSettingsForTest()
	if d.UpdateChannel != "stable" || d.UpdateNoticeDismissedVersion != "" {
		t.Fatalf("invalid values persisted: %+v", d)
	}

	// A partial desktop payload never disturbs unrelated settings.
	playbackBefore := r.settingsStore.Get().Playback
	if env := callM68(t, r, "settings.update", map[string]any{"desktop": map[string]any{"tray_enabled": true}}); !env.OK {
		t.Fatalf("settings.update: %s", env.Error)
	}
	if !reflect.DeepEqual(r.settingsStore.Get().Playback, playbackBefore) {
		t.Fatal("desktop update changed playback settings")
	}
}

func TestM68CrashConsentMarkerLifecycle(t *testing.T) {
	base := t.TempDir()
	cfgDir := filepath.Join(base, "config")
	dataDir := filepath.Join(base, "data")
	start := func() *Router {
		r := NewRouter(Config{
			LogLevel: "error", ConfigDir: cfgDir, CacheDir: filepath.Join(base, "cache"),
			DataDir: dataDir, DisableDaemon: true, OfflineMode: true,
		}, nil)
		if _, err := r.Start(context.Background()); err != nil {
			t.Fatalf("start: %v", err)
		}
		return r
	}
	r := start()
	marker := crashConsentMarkerPath(cfgDir)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("marker exists before consent: %v", err)
	}
	if env := callM68(t, r, "settings.update", map[string]any{"desktop": map[string]any{"crash_reports_enabled": true}}); !env.OK {
		t.Fatalf("enable: %s", env.Error)
	}
	info, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("marker missing after consent: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("marker mode = %v", info.Mode().Perm())
	}
	raw, _ := os.ReadFile(marker)
	if string(raw) != "1\n" {
		t.Fatalf("marker content = %q", raw)
	}

	// Disabling removes the marker and every pending crash file.
	pendingDir := crashPendingDir(dataDir)
	if err := os.MkdirAll(pendingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(pendingDir, "pending-1.txt")
	if err := os.WriteFile(pending, []byte("crash"), 0o600); err != nil {
		t.Fatal(err)
	}
	if env := callM68(t, r, "settings.update", map[string]any{"desktop": map[string]any{"crash_reports_enabled": false}}); !env.OK {
		t.Fatalf("disable: %s", env.Error)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("marker not removed: %v", err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("pending crash file not removed: %v", err)
	}

	// Re-enabling, then a fresh router start, re-syncs the marker from settings.
	if env := callM68(t, r, "settings.update", map[string]any{"desktop": map[string]any{"crash_reports_enabled": true}}); !env.OK {
		t.Fatalf("re-enable: %s", env.Error)
	}
	r.Stop()
	r2 := start()
	t.Cleanup(r2.Stop)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("start did not sync the marker: %v", err)
	}
}

func TestM68DesktopSettingsTypes(t *testing.T) {
	t.Parallel()
	s := config.DefaultSettings().Desktop
	if s.UpdateChannel != "stable" || s.CrashReportsEnabled || s.UpdateCheckEnabled {
		t.Fatalf("unexpected defaults: %+v", s)
	}
}
