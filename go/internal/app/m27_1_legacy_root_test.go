package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 27.1 — legacy offline root retirement command tests.

// seedM27_1MigrationHistory journals one audio file and leaves the journal with
// no pending work while the folder is empty (the file was deleted before the
// import batch, so the row ends up failed). This is the realistic "complete
// migration or failed history, empty folder" state.
func seedM27_1MigrationHistory(t *testing.T, db *library.DB, store *library.OfflinePinStore, client *daemon.Client, legacyDir string) {
	t.Helper()
	if err := os.MkdirAll(legacyDir, 0o750); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	legacy := filepath.Join(legacyDir, "track.flac")
	if err := os.WriteFile(legacy, []byte("legacy bytes"), 0o640); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	migrator := library.NewLegacyMigrator(library.NewLibraryMigrationStore(db), store, legacyDir, &daemonLegacyImporter{client: client})
	if _, err := migrator.Scan(context.Background()); err != nil {
		t.Fatalf("scan legacy: %v", err)
	}
	if err := os.Remove(legacy); err != nil {
		t.Fatalf("remove legacy file: %v", err)
	}
	if _, err := migrator.ImportBatch(context.Background(), 10); err != nil {
		t.Fatalf("import legacy batch: %v", err)
	}
	stats, err := library.NewLibraryMigrationStore(db).Stats(context.Background())
	if err != nil {
		t.Fatalf("migration stats: %v", err)
	}
	if stats.Total == 0 || stats.Pending != 0 {
		t.Fatalf("seed migration stats = %+v, want total>0 and pending=0", stats)
	}
}

func newM27_1LegacyRouter(t *testing.T, db *library.DB, store *library.OfflinePinStore, legacyDir string) *Router {
	t.Helper()
	return &Router{
		paths:            config.Paths{OfflineDir: legacyDir},
		libraryMigration: library.NewLibraryMigrationStore(db),
		offlineStore:     store,
	}
}

func TestM27_1LibraryConfigReportsLegacyRoot(t *testing.T) {
	db, store, legacyDir := newM27Fixture(t)
	client := startM27Mock(t, &m27LibraryMock{libraryRoot: t.TempDir()})
	r := newM27_1LegacyRouter(t, db, store, legacyDir)
	r.daemonClient = client

	if err := os.MkdirAll(legacyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "cover.jpg"), []byte("art"), 0o640); err != nil {
		t.Fatal(err)
	}
	data := m27_1CallData(t, r.handleLibraryConfig(context.Background()))
	status, ok := data["legacy_root"].(map[string]any)
	if !ok {
		t.Fatalf("library.config has no legacy_root: %+v", data)
	}
	if status["exists"] != true || status["empty"] != false || status["removable"] != false {
		t.Fatalf("legacy_root status = %+v, want exists but not empty/removable", status)
	}
	if n, _ := status["file_count"].(float64); int(n) != 1 {
		t.Fatalf("file_count = %v, want 1", status["file_count"])
	}
}

func TestM27_1RemoveLegacyRootRequiresConfirmationAndMigration(t *testing.T) {
	db, store, legacyDir := newM27Fixture(t)
	client := startM27Mock(t, &m27LibraryMock{libraryRoot: t.TempDir()})
	r := newM27_1LegacyRouter(t, db, store, legacyDir)
	r.daemonClient = client
	ctx := context.Background()

	env := decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{}`)))
	if env.Code != "confirm_required" {
		t.Fatalf("confirm gate code = %q, want confirm_required (%s)", env.Code, string(env.Error))
	}

	if err := os.MkdirAll(legacyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	env = decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
	if env.Code != "migration_not_started" {
		t.Fatalf("no-journal code = %q, want migration_not_started (%s)", env.Code, env.Error)
	}

	// Journal with a pending row and an empty folder: import must finish first.
	legacy := filepath.Join(legacyDir, "track.flac")
	if err := os.WriteFile(legacy, []byte("bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	migrator := library.NewLegacyMigrator(library.NewLibraryMigrationStore(db), store, legacyDir, &daemonLegacyImporter{client: client})
	if _, err := migrator.Scan(ctx); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if err := os.Remove(legacy); err != nil {
		t.Fatalf("remove file: %v", err)
	}
	env = decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
	if env.Code != "migration_pending" {
		t.Fatalf("pending code = %q, want migration_pending (%s)", env.Code, env.Error)
	}
	if _, err := os.Stat(legacyDir); err != nil {
		t.Fatalf("folder removed despite pending migration: %v", err)
	}
}

func TestM27_1RemoveLegacyRootSuccessAndIdempotency(t *testing.T) {
	db, store, legacyDir := newM27Fixture(t)
	client := startM27Mock(t, &m27LibraryMock{libraryRoot: t.TempDir()})
	seedM27_1MigrationHistory(t, db, store, client, legacyDir)
	r := newM27_1LegacyRouter(t, db, store, legacyDir)
	r.daemonClient = client
	ctx := context.Background()

	env := decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true,"path":"`+legacyDir+`"}`)))
	if !env.OK {
		t.Fatalf("remove failed: code=%q err=%s", env.Code, env.Error)
	}
	if env.Data["removed"] != true || env.Data["root_removed"] != true {
		t.Fatalf("removal payload = %+v", env.Data)
	}
	if _, err := os.Stat(legacyDir); !os.IsNotExist(err) {
		t.Fatalf("legacy folder still exists: %v", err)
	}
	status, _ := env.Data["legacy_root"].(map[string]any)
	if status["exists"] != false {
		t.Fatalf("legacy_root exists after removal: %+v", status)
	}

	env = decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
	if !env.OK {
		t.Fatalf("idempotent remove failed: code=%q err=%s", env.Code, env.Error)
	}
	if env.Data["already_absent"] != true || env.Data["removed"] != false {
		t.Fatalf("idempotent payload = %+v", env.Data)
	}
}

func TestM27_1RemoveLegacyRootRefusesNonEmptyAndSymlink(t *testing.T) {
	db, store, legacyDir := newM27Fixture(t)
	client := startM27Mock(t, &m27LibraryMock{libraryRoot: t.TempDir()})
	r := newM27_1LegacyRouter(t, db, store, legacyDir)
	r.daemonClient = client
	ctx := context.Background()

	if err := os.MkdirAll(legacyDir, 0o750); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(legacyDir, "cover.jpg")
	if err := os.WriteFile(keep, []byte("art"), 0o640); err != nil {
		t.Fatal(err)
	}
	env := decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
	if env.Code != "legacy_root_not_empty" {
		t.Fatalf("non-empty code = %q, want legacy_root_not_empty (%s)", env.Code, env.Error)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("non-empty folder content was removed: %v", err)
	}

	if err := os.Remove(keep); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "legacy-link")
	if err := os.Symlink(legacyDir, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	r.paths.OfflineDir = link
	env = decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
	if env.Code != "legacy_root_symlink" {
		t.Fatalf("symlink code = %q, want legacy_root_symlink (%s)", env.Code, env.Error)
	}
}

func TestM27_1RemoveLegacyRootRequiresDaemonAndRejectsLibraryOverlap(t *testing.T) {
	ctx := context.Background()

	t.Run("daemon offline", func(t *testing.T) {
		db, store, legacyDir := newM27Fixture(t)
		client := startM27Mock(t, &m27LibraryMock{libraryRoot: t.TempDir()})
		seedM27_1MigrationHistory(t, db, store, client, legacyDir)
		r := newM27_1LegacyRouter(t, db, store, legacyDir)
		env := decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
		if env.Code != "daemon_offline" {
			t.Fatalf("code = %q, want daemon_offline (%s)", env.Code, env.Error)
		}
		if _, err := os.Stat(legacyDir); err != nil {
			t.Fatalf("folder removed without daemon ownership check: %v", err)
		}
	})

	t.Run("library overlap", func(t *testing.T) {
		db, store, legacyDir := newM27Fixture(t)
		mock := &m27LibraryMock{libraryRoot: t.TempDir()}
		client := startM27Mock(t, mock)
		seedM27_1MigrationHistory(t, db, store, client, legacyDir)
		r := newM27_1LegacyRouter(t, db, store, legacyDir)
		r.daemonClient = client
		mock.libraryRoot = legacyDir
		env := decodeOfflineDirEnvelope(t, r.handleRemoveLegacyRoot(ctx, []byte(`{"confirm":true}`)))
		if env.Code != "legacy_root_conflict" {
			t.Fatalf("code = %q, want legacy_root_conflict (%s)", env.Code, env.Error)
		}
		if _, err := os.Stat(legacyDir); err != nil {
			t.Fatalf("library root was removed: %v", err)
		}
	})
}

func TestM27_1OfflineGetDirReportsAbsentLegacyRoot(t *testing.T) {
	deps, _ := newOfflineDirTestDeps(t, nil)
	env := decodeOfflineDirEnvelope(t, testRouter().handleOfflineGetDir(deps))
	if !env.OK {
		t.Fatalf("offline.getDir failed: code=%q err=%s", env.Code, env.Error)
	}
	if env.Data["exists"] != false {
		t.Fatalf("exists = %v, want false", env.Data["exists"])
	}
	if env.Data["valid"] != true {
		t.Fatalf("valid = %v, want true (absent legacy folder is normal)", env.Data["valid"])
	}
	if errText, _ := env.Data["error"].(string); errText != "" {
		t.Fatalf("error = %q, want empty", errText)
	}
	warnings, _ := env.Data["warnings"].([]any)
	if len(warnings) == 0 {
		t.Fatalf("expected an explanatory warning, got %+v", env.Data["warnings"])
	}
}
