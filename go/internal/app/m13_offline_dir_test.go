package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type fakeOfflineDirGuard struct {
	daemonPaths []string
	mounts      []string
	err         error
}

func (g *fakeOfflineDirGuard) DaemonStoragePaths(context.Context) ([]string, error) {
	return g.daemonPaths, g.err
}

func (g *fakeOfflineDirGuard) ShareMountPaths(context.Context) ([]string, error) {
	return g.mounts, g.err
}

type offlineDirEnvelope struct {
	OK    bool           `json:"ok"`
	Code  string         `json:"code"`
	Error string         `json:"error"`
	Data  map[string]any `json:"data"`
}

func decodeOfflineDirEnvelope(t *testing.T, raw []byte) offlineDirEnvelope {
	t.Helper()
	var env offlineDirEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope %s: %v", string(raw), err)
	}
	return env
}

func newOfflineDirTestDeps(t *testing.T, guard offlineDirGuard) (offlineDirDeps, *config.SettingsStore) {
	t.Helper()
	tmp := t.TempDir()
	paths := config.Paths{
		ConfigDir:          filepath.Join(tmp, "config"),
		CacheDir:           filepath.Join(tmp, "cache"),
		ArtworkDir:         filepath.Join(tmp, "cache", "artwork"),
		DataDir:            filepath.Join(tmp, "data"),
		PluginsDir:         filepath.Join(tmp, "data", "plugins"),
		OfflineDir:         filepath.Join(tmp, "data", "offline"),
		Tier0SyncDir:       filepath.Join(tmp, "data", "tier0-sync"),
		SharedPlaylistsDir: filepath.Join(tmp, "data", "shared-playlists"),
		LogsDir:            filepath.Join(tmp, "data", "logs"),
		SettingsFile:       filepath.Join(tmp, "config", "settings.json"),
	}
	store, err := config.NewSettingsStore(paths.SettingsFile)
	if err != nil {
		t.Fatalf("settings store: %v", err)
	}
	db, err := library.Open(context.Background(), filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	pinStore := library.NewOfflinePinStore(db)
	mgr := library.NewOfflinePinManager(pinStore, paths.OfflineDir, nil, nil, func(string, any) {})
	return offlineDirDeps{settings: store, mgr: mgr, store: pinStore, paths: paths, guard: guard}, store
}

func testRouter() *Router {
	return &Router{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestOfflineValidateDirErrorCodes(t *testing.T) {
	tmp := t.TempDir()
	guard := &fakeOfflineDirGuard{
		daemonPaths: []string{filepath.Join(tmp, "daemon-pool")},
		mounts:      []string{filepath.Join(tmp, "share-mount")},
	}
	deps, _ := newOfflineDirTestDeps(t, guard)
	if err := os.MkdirAll(deps.paths.CacheDir, 0o755); err != nil {
		t.Fatalf("mkdir cache: %v", err)
	}
	filePath := filepath.Join(tmp, "a-file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cases := []struct {
		name string
		body string
		code string
	}{
		{"relative", `{"path":"Downloads"}`, "dir_not_absolute"},
		{"tilde", `{"path":"~/Music"}`, "dir_not_supported"},
		{"root", `{"path":"/"}`, "dir_is_root"},
		{"file", `{"path":"` + filePath + `"}`, "dir_is_file"},
		{"missing", `{"path":"` + filepath.Join(tmp, "gone") + `","create_if_missing":false}`, "dir_missing"},
		{"inside-cache", `{"path":"` + filepath.Join(deps.paths.CacheDir, "downloads") + `"}`, "dir_inside_managed"},
		{"data-root", `{"path":"` + deps.paths.DataDir + `"}`, "dir_inside_managed"},
		{"daemon-pool", `{"path":"` + filepath.Join(tmp, "daemon-pool", "music") + `"}`, "dir_inside_daemon_storage"},
		{"share-mount", `{"path":"` + filepath.Join(tmp, "share-mount", "music") + `"}`, "dir_inside_share_mount"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineValidateDir(deps, []byte(tc.body)))
			if env.OK {
				t.Fatalf("expected failure for %s, got ok", tc.name)
			}
			if env.Code != tc.code {
				t.Fatalf("code = %q, want %q (%s)", env.Code, tc.code, env.Error)
			}
		})
	}
}

func TestOfflineValidateDirRejectsSymlinkIntoManagedDir(t *testing.T) {
	deps, _ := newOfflineDirTestDeps(t, nil)
	if err := os.MkdirAll(deps.paths.CacheDir, 0o755); err != nil {
		t.Fatalf("mkdir cache: %v", err)
	}
	link := filepath.Join(deps.paths.DataDir, "link-to-cache")
	if err := os.MkdirAll(deps.paths.DataDir, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := os.Symlink(deps.paths.CacheDir, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineValidateDir(deps, []byte(`{"path":"`+filepath.Join(link, "downloads")+`"}`)))
	if env.OK || env.Code != "dir_inside_managed" {
		t.Fatalf("symlinked cache path accepted: ok=%v code=%q", env.OK, env.Code)
	}
}

func TestOfflineValidateDirDegradesWhenDaemonOffline(t *testing.T) {
	deps, _ := newOfflineDirTestDeps(t, &fakeOfflineDirGuard{err: errOfflineDirGuardUnavailable})
	target := filepath.Join(t.TempDir(), "client-offline")
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineValidateDir(deps, []byte(`{"path":"`+target+`"}`)))
	if !env.OK {
		t.Fatalf("expected degraded success, got %s", env.Error)
	}
	warnings, _ := env.Data["warnings"].([]any)
	if len(warnings) == 0 {
		t.Fatalf("expected a daemon-offline warning, got %+v", env.Data["warnings"])
	}
	if env.Data["valid"] != true {
		t.Fatalf("valid = %v", env.Data["valid"])
	}
	if env.Data["space_supported"] == nil {
		t.Fatal("space_supported missing from validate response")
	}
}

func TestOfflineSetDirPersistsAndApplies(t *testing.T) {
	deps, store := newOfflineDirTestDeps(t, nil)
	target := filepath.Join(t.TempDir(), "downloads")
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineSetDir(deps, []byte(`{"path":"`+target+`"}`)))
	if !env.OK {
		t.Fatalf("setDir failed: %s", env.Error)
	}
	clean := filepath.Clean(target)
	if got := store.Get().Offline.Dir; got != clean {
		t.Fatalf("persisted dir = %q, want %q", got, clean)
	}
	if got := deps.mgr.OfflineDir(); got != clean {
		t.Fatalf("manager dir = %q, want %q", got, clean)
	}
	if env.Data["applied"] != true {
		t.Fatalf("applied = %v", env.Data["applied"])
	}
	if _, err := os.Stat(clean); err != nil {
		t.Fatalf("target not created: %v", err)
	}
}

func TestOfflineSetDirLeavesStateUnchangedOnFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission test is meaningless as root")
	}
	deps, store := newOfflineDirTestDeps(t, nil)
	readonly := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(readonly, 0o500); err != nil {
		t.Fatalf("mkdir readonly: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readonly, 0o700) })
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineSetDir(deps, []byte(`{"path":"`+readonly+`"}`)))
	if env.OK || env.Code != "dir_not_writable" {
		t.Fatalf("expected dir_not_writable, got ok=%v code=%q", env.OK, env.Code)
	}
	if got := store.Get().Offline.Dir; got != "" {
		t.Fatalf("settings changed to %q after failure", got)
	}
	if got := deps.mgr.OfflineDir(); got != filepath.Clean(deps.paths.OfflineDir) {
		t.Fatalf("manager dir changed to %q after failure", got)
	}
}

func TestOfflineResetDirRestoresDefault(t *testing.T) {
	deps, store := newOfflineDirTestDeps(t, nil)
	target := filepath.Join(t.TempDir(), "downloads")
	if env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineSetDir(deps, []byte(`{"path":"`+target+`"}`))); !env.OK {
		t.Fatalf("setDir failed: %s", env.Error)
	}
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineResetDir(deps))
	if !env.OK {
		t.Fatalf("resetDir failed: %s", env.Error)
	}
	if got := store.Get().Offline.Dir; got != "" {
		t.Fatalf("override after reset = %q, want empty", got)
	}
	if got := deps.mgr.OfflineDir(); got != filepath.Clean(deps.paths.OfflineDir) {
		t.Fatalf("manager dir after reset = %q", got)
	}
}

func TestSettingsUpdateCannotChangeOfflineDir(t *testing.T) {
	_, store := newOfflineDirTestDeps(t, nil)
	r := testRouter()
	raw := r.handleSettingsUpdate(store, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		[]byte(`{"offline":{"dir":"/tmp/evil"},"playback":{"quality_profile":"balanced"}}`))
	env := decodeOfflineDirEnvelope(t, raw)
	if !env.OK {
		t.Fatalf("settings.update failed: %s", env.Error)
	}
	if got := store.Get().Offline.Dir; got != "" {
		t.Fatalf("settings.update wrote offline.dir = %q", got)
	}
	if got := store.Get().Playback.QualityProfile; got != "balanced" {
		t.Fatalf("quality profile = %q, want balanced", got)
	}
}

func TestOfflineStatsReportsEffectiveDirectory(t *testing.T) {
	deps, store := newOfflineDirTestDeps(t, nil)
	target := filepath.Join(t.TempDir(), "downloads")
	if env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineSetDir(deps, []byte(`{"path":"`+target+`"}`))); !env.OK {
		t.Fatalf("setDir failed: %s", env.Error)
	}
	raw := testRouter().handleOfflineStats(context.Background(), deps.store, deps.mgr, store, nil, deps.paths, []byte(`{}`))
	env := decodeOfflineDirEnvelope(t, raw)
	if !env.OK {
		t.Fatalf("stats failed: %s", env.Error)
	}
	if got := env.Data["offline_dir"]; got != filepath.Clean(target) {
		t.Fatalf("offline_dir = %v, want %s", got, target)
	}
	if got := env.Data["default_offline_dir"]; got != filepath.Clean(deps.paths.OfflineDir) {
		t.Fatalf("default_offline_dir = %v", got)
	}
	for _, key := range []string{"pins_outside_dir", "pins_outside_bytes", "dir_exists", "dir_writable", "active_downloads"} {
		if _, ok := env.Data[key]; !ok {
			t.Fatalf("stats response missing %q", key)
		}
	}
}
