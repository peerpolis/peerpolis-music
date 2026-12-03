package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newOfflineTestManager(t *testing.T, root string, resolver OfflineSourceResolver) (*OfflinePinManager, *OfflinePinStore) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, root, resolver, nil, func(string, any) {})
	return mgr, store
}

func writeAudioFixture(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fLaC-fixture-audio-bytes"), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", path, err)
	}
	return path
}

func fileResolver(sources map[string]*OfflineResolvedSource) *mockOfflineResolver {
	return &mockOfflineResolver{sources: sources}
}

func TestProbeOfflineDirValidation(t *testing.T) {
	tmp := t.TempDir()
	existing := filepath.Join(tmp, "existing")
	if err := os.MkdirAll(existing, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	filePath := filepath.Join(tmp, "a-file")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	cases := []struct {
		name   string
		path   string
		want   error
		create bool
	}{
		{"relative", "Downloads", ErrOfflineDirNotAbsolute, true},
		{"tilde", "~/Music", ErrOfflineDirExpanded, true},
		{"env", "$HOME/Music", ErrOfflineDirExpanded, true},
		{"root", string(filepath.Separator), ErrOfflineDirIsRoot, true},
		{"file", filePath, ErrOfflineDirIsFile, true},
		{"missing", filepath.Join(tmp, "nope"), ErrOfflineDirMissing, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := ProbeOfflineDir(tc.path, tc.create)
			if probe.Error == nil || !errors.Is(probe.Error, tc.want) {
				t.Fatalf("ProbeOfflineDir(%q) error = %v, want %v", tc.path, probe.Error, tc.want)
			}
		})
	}

	created := ProbeOfflineDir(filepath.Join(tmp, "created", "nested"), true)
	if created.Error != nil {
		t.Fatalf("create probe: %v", created.Error)
	}
	if !created.Created || !created.Exists || !created.Writable {
		t.Fatalf("expected created+exists+writable, got %+v", created)
	}
	info, err := os.Stat(created.CleanedPath)
	if err != nil {
		t.Fatalf("stat created: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("created dir mode = %o, want 700", perm)
	}

	before, _ := os.Stat(existing)
	probe := ProbeOfflineDir(existing, true)
	if probe.Error != nil {
		t.Fatalf("existing probe: %v", probe.Error)
	}
	after, err := os.Stat(existing)
	if err != nil {
		t.Fatalf("stat existing: %v", err)
	}
	if before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("existing dir mode changed from %o to %o", before.Mode().Perm(), after.Mode().Perm())
	}
}

func TestSetOfflineDirAffectsOnlyNewPins(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	srcA := writeAudioFixture(t, srcDir, "a.flac")
	srcB := writeAudioFixture(t, srcDir, "b.flac")
	rootA := filepath.Join(tmp, "root-a")
	rootB := filepath.Join(tmp, "root-b")

	resolver := fileResolver(map[string]*OfflineResolvedSource{
		"rec-a": {Tier: 1, StreamURL: "file://" + filepath.ToSlash(srcA), FileName: "a.flac", SizeBytes: 24},
		"rec-b": {Tier: 1, StreamURL: "file://" + filepath.ToSlash(srcB), FileName: "b.flac", SizeBytes: 24},
	})
	mgr, store := newOfflineTestManager(t, rootA, resolver)

	resA, err := mgr.PinTracks(ctx, OfflineScopeTrack, "t-a", []OfflineTrackSpec{
		{TrackKey: "track:a", RecordingMBID: "rec-a", Title: "A", ArtistName: "Artist"},
	})
	if err != nil || resA.PinnedCount != 1 {
		t.Fatalf("pin A: err=%v pinned=%d", err, resA.PinnedCount)
	}

	if err := mgr.SetOfflineDir(rootB); err != nil {
		t.Fatalf("SetOfflineDir: %v", err)
	}
	resB, err := mgr.PinTracks(ctx, OfflineScopeTrack, "t-b", []OfflineTrackSpec{
		{TrackKey: "track:b", RecordingMBID: "rec-b", Title: "B", ArtistName: "Artist"},
	})
	if err != nil || resB.PinnedCount != 1 {
		t.Fatalf("pin B: err=%v pinned=%d", err, resB.PinnedCount)
	}

	pins, err := store.ListPins(ctx, "", "", OfflineStatusPinned)
	if err != nil {
		t.Fatalf("list pins: %v", err)
	}
	if len(pins) != 2 {
		t.Fatalf("pins = %d, want 2", len(pins))
	}
	roots := map[string]string{}
	for _, p := range pins {
		roots[p.TrackKey] = p.RootPath
		if !isPathWithinDir(p.RootPath, p.LocalPath) {
			t.Fatalf("pin %s local_path %q not inside recorded root %q", p.TrackKey, p.LocalPath, p.RootPath)
		}
	}
	if filepath.Clean(roots["track:a"]) != filepath.Clean(rootA) {
		t.Fatalf("track:a root = %q, want %q", roots["track:a"], rootA)
	}
	if filepath.Clean(roots["track:b"]) != filepath.Clean(rootB) {
		t.Fatalf("track:b root = %q, want %q", roots["track:b"], rootB)
	}
}

type blockingResolver struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
	src     *OfflineResolvedSource
}

func (b *blockingResolver) ResolveOfflineSource(_ context.Context, _ OfflineTrackSpec) (*OfflineResolvedSource, error) {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return b.src, nil
}

func TestSetOfflineDirDuringActivePinUsesSnapshot(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	src := writeAudioFixture(t, filepath.Join(tmp, "src"), "in-flight.flac")
	rootA := filepath.Join(tmp, "root-a")
	rootB := filepath.Join(tmp, "root-b")
	resolver := &blockingResolver{
		started: make(chan struct{}),
		release: make(chan struct{}),
		src:     &OfflineResolvedSource{Tier: 1, StreamURL: "file://" + filepath.ToSlash(src), FileName: "in-flight.flac", SizeBytes: 24},
	}
	mgr, _ := newOfflineTestManager(t, rootA, resolver)

	done := make(chan PinResult, 1)
	go func() {
		res, _ := mgr.PinTracks(ctx, OfflineScopeTrack, "t-live", []OfflineTrackSpec{
			{TrackKey: "track:live", RecordingMBID: "rec-live", Title: "Live", ArtistName: "Artist"},
		})
		done <- res
	}()

	select {
	case <-resolver.started:
	case <-time.After(5 * time.Second):
		t.Fatal("resolver never started")
	}
	if err := mgr.SetOfflineDir(rootB); err != nil {
		t.Fatalf("SetOfflineDir: %v", err)
	}
	close(resolver.release)

	var res PinResult
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pin did not finish")
	}
	if res.PinnedCount != 1 || len(res.Pins) != 1 {
		t.Fatalf("pin result = %+v", res)
	}
	got := res.Pins[0].LocalPath
	if !isPathWithinDir(rootA, got) {
		t.Fatalf("in-flight pin landed at %q, want inside %q", got, rootA)
	}
	if mgr.OfflineDir() != filepath.Clean(rootB) {
		t.Fatalf("manager root = %q, want %q", mgr.OfflineDir(), rootB)
	}
}

func TestUnpinUsesRecordedRoot(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	src := writeAudioFixture(t, filepath.Join(tmp, "src"), "a.flac")
	rootA := filepath.Join(tmp, "root-a")
	rootB := filepath.Join(tmp, "root-b")
	resolver := fileResolver(map[string]*OfflineResolvedSource{
		"rec-a": {Tier: 1, StreamURL: "file://" + filepath.ToSlash(src), FileName: "a.flac", SizeBytes: 24},
	})
	mgr, store := newOfflineTestManager(t, rootA, resolver)

	if _, err := mgr.PinTracks(ctx, OfflineScopeTrack, "t-a", []OfflineTrackSpec{
		{TrackKey: "track:a", RecordingMBID: "rec-a", Title: "A", ArtistName: "Artist"},
	}); err != nil {
		t.Fatalf("pin: %v", err)
	}
	pins, _ := store.ListPins(ctx, "", "", OfflineStatusPinned)
	if len(pins) != 1 {
		t.Fatalf("pins = %d", len(pins))
	}
	pinnedPath := pins[0].LocalPath
	if err := mgr.SetOfflineDir(rootB); err != nil {
		t.Fatalf("swap: %v", err)
	}
	res, err := mgr.Unpin(ctx, "", OfflineScopeTrack, "t-a", "")
	if err != nil {
		t.Fatalf("unpin: %v", err)
	}
	if res.RemovedFiles != 1 {
		t.Fatalf("removed_files = %d, want 1", res.RemovedFiles)
	}
	if _, statErr := os.Stat(pinnedPath); !os.IsNotExist(statErr) {
		t.Fatalf("file %q still exists after unpin", pinnedPath)
	}
}

func TestUnpinRefusesForgedOrOutsideRows(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root-a")
	mgr, store := newOfflineTestManager(t, root, fileResolver(nil))

	victim := filepath.Join(tmp, "victim.txt")
	if err := os.WriteFile(victim, []byte("important"), 0o600); err != nil {
		t.Fatalf("write victim: %v", err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: "forged", TrackKey: "track:forged",
		Title: "Forged", Artist: "Attacker", LocalPath: victim, RootPath: tmp,
		Status: OfflineStatusPinned,
	}); err != nil {
		t.Fatalf("upsert forged: %v", err)
	}
	res, err := mgr.Unpin(ctx, "", OfflineScopeTrack, "forged", "")
	if err != nil {
		t.Fatalf("unpin forged: %v", err)
	}
	if res.RemovedFiles != 0 {
		t.Fatalf("forged row removed %d files", res.RemovedFiles)
	}
	if _, statErr := os.Stat(victim); statErr != nil {
		t.Fatalf("forged row deleted %q: %v", victim, statErr)
	}

	// A correctly named managed file that lives outside its recorded root must
	// also survive: containment is per pin, not global.
	otherRoot := filepath.Join(tmp, "other-root")
	if err := os.MkdirAll(otherRoot, 0o755); err != nil {
		t.Fatalf("mkdir other: %v", err)
	}
	outside := filepath.Join(otherRoot, offlineSafeFilename("track:outside")+".flac")
	if err := os.WriteFile(outside, []byte("audio"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: "outside", TrackKey: "track:outside",
		Title: "Outside", Artist: "Artist", LocalPath: outside, RootPath: root,
		Status: OfflineStatusPinned,
	}); err != nil {
		t.Fatalf("upsert outside: %v", err)
	}
	res, err = mgr.Unpin(ctx, "", OfflineScopeTrack, "outside", "")
	if err != nil {
		t.Fatalf("unpin outside: %v", err)
	}
	if res.RemovedFiles != 0 {
		t.Fatalf("outside row removed %d files", res.RemovedFiles)
	}
	if _, statErr := os.Stat(outside); statErr != nil {
		t.Fatalf("outside row deleted %q: %v", outside, statErr)
	}
}

func TestUnpinLegacyRowUsesDefaultRoot(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "legacy-root")
	mgr, store := newOfflineTestManager(t, root, fileResolver(nil))
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}
	legacy := filepath.Join(root, offlineSafeFilename("track:legacy")+".flac")
	if err := os.WriteFile(legacy, []byte("audio"), 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: "legacy", TrackKey: "track:legacy",
		Title: "Legacy", Artist: "Artist", LocalPath: legacy, RootPath: "",
		Status: OfflineStatusPinned,
	}); err != nil {
		t.Fatalf("upsert legacy: %v", err)
	}
	res, err := mgr.Unpin(ctx, "", OfflineScopeTrack, "legacy", "")
	if err != nil {
		t.Fatalf("unpin legacy: %v", err)
	}
	if res.RemovedFiles != 1 {
		t.Fatalf("legacy removed_files = %d, want 1", res.RemovedFiles)
	}
}

func TestOfflineStatsForDirAfterRootChange(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	src := writeAudioFixture(t, filepath.Join(tmp, "src"), "a.flac")
	rootA := filepath.Join(tmp, "root-a")
	rootB := filepath.Join(tmp, "root-b")
	resolver := fileResolver(map[string]*OfflineResolvedSource{
		"rec-a": {Tier: 1, StreamURL: "file://" + filepath.ToSlash(src), FileName: "a.flac", SizeBytes: 24},
	})
	mgr, store := newOfflineTestManager(t, rootA, resolver)
	if _, err := mgr.PinTracks(ctx, OfflineScopeTrack, "t-a", []OfflineTrackSpec{
		{TrackKey: "track:a", RecordingMBID: "rec-a", Title: "A", ArtistName: "Artist"},
	}); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if err := mgr.SetOfflineDir(rootB); err != nil {
		t.Fatalf("swap: %v", err)
	}
	outside, bytes, err := store.StatsForDir(ctx, rootB)
	if err != nil {
		t.Fatalf("stats for dir: %v", err)
	}
	if outside != 1 || bytes <= 0 {
		t.Fatalf("outside=%d bytes=%d, want 1 and >0", outside, bytes)
	}
	if inside, _, _ := store.StatsForDir(ctx, rootA); inside != 0 {
		t.Fatalf("root A outside count = %d, want 0", inside)
	}
}

func TestMigration008AddsRootPathAndPreservesRows(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "music.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	store := NewOfflinePinStore(db)
	if _, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-1", TrackKey: "track:one",
		Title: "One", Artist: "Artist", Status: OfflineStatusPending,
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	db2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	rows, err := db2.SQL().QueryContext(ctx, `PRAGMA table_info(offline_pins)`)
	if err != nil {
		t.Fatalf("pragma: %v", err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("scan pragma: %v", err)
		}
		if strings.EqualFold(name, "root_path") {
			found = true
		}
	}
	if !found {
		t.Fatal("offline_pins is missing root_path after migration 008")
	}
	pins, err := NewOfflinePinStore(db2).ListPins(ctx, "", "", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(pins) != 1 || pins[0].TrackKey != "track:one" {
		t.Fatalf("pins after reopen = %+v", pins)
	}
	if pins[0].RootPath != "" {
		t.Fatalf("legacy row root_path = %q, want empty", pins[0].RootPath)
	}
}

func TestSetOfflineDirRejectsEmptyRoot(t *testing.T) {
	mgr, _ := newOfflineTestManager(t, filepath.Join(t.TempDir(), "root"), fileResolver(nil))
	for _, bad := range []string{"", "   ", "."} {
		if err := mgr.SetOfflineDir(bad); err == nil {
			t.Fatalf("SetOfflineDir(%q) = nil, want error", bad)
		}
	}
}
