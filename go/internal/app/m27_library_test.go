package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m27LibraryMock struct {
	pbv1.UnimplementedDaemonServiceServer
	mu sync.Mutex

	libraryRoot   string
	canonicalPath string
	resolveFound  bool
	badCanonical  bool
	pinKind       string
	pinnedKeys    []*pbv1.LibraryKey
	unpinnedIDs   []string
	scanCalls     int
	importCalls   int
	imports       int
}

func (m *m27LibraryMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.19.0"}, nil
}

func (m *m27LibraryMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.19.0", UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m27LibraryMock) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{
		LibraryDir: m.libraryRoot, ActiveLibraryDir: m.libraryRoot,
		FreeBytes: 1 << 30, MarkerState: "ok",
	}, nil
}

func (m *m27LibraryMock) GetLibraryStats(context.Context, *pbv1.GetLibraryStatsRequest) (*pbv1.GetLibraryStatsResponse, error) {
	return &pbv1.GetLibraryStatsResponse{
		LibraryDir: m.libraryRoot, Items: 2, Bytes: 100, DedupeHits: 1,
		DuplicatesPreventedBytes: 50, Missing: 0, PinsDeliberate: 1, PinsAutoCache: 1,
	}, nil
}

func (m *m27LibraryMock) PinLibraryItems(_ context.Context, req *pbv1.PinLibraryItemsRequest) (*pbv1.PinLibraryItemsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pinKind = req.GetPinKind()
	m.pinnedKeys = append(m.pinnedKeys, req.GetKeys()...)
	if m.canonicalPath == "" {
		return &pbv1.PinLibraryItemsResponse{Results: []*pbv1.PinLibraryItem{{Ok: false, Error: "content not present in library"}}}, nil
	}
	item := &pbv1.LibraryItemInfo{
		ItemId: "itm-1", ContentId: "sha256:" + strings.Repeat("a", 64),
		RelPath: "Artist/Album [2020]/01 - Track.flac", SizeBytes: 42,
		State: "present", Title: "Track", Artist: "Artist", Album: "Album", TrackNo: 1,
	}
	return &pbv1.PinLibraryItemsResponse{Results: []*pbv1.PinLibraryItem{{
		Ok: true, PinId: "dp-1", Item: item, AbsPath: m.canonicalPath, Action: "existing",
	}}}, nil
}

func (m *m27LibraryMock) UnpinLibraryItems(_ context.Context, req *pbv1.UnpinLibraryItemsRequest) (*pbv1.UnpinLibraryItemsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unpinnedIDs = append(m.unpinnedIDs, req.GetPinIds()...)
	return &pbv1.UnpinLibraryItemsResponse{Removed: uint32(len(req.GetPinIds()))}, nil
}

func (m *m27LibraryMock) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: []*pbv1.LibraryPinInfo{{
		PinId: "dp-1", ContentId: "sha256:" + strings.Repeat("a", 64), PinKind: "auto_cache",
		Item: &pbv1.LibraryItemInfo{RelPath: "A/B/01.flac", State: "present", SizeBytes: 1},
	}}}, nil
}

func (m *m27LibraryMock) ResolveLibraryPath(_ context.Context, req *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	if !m.resolveFound {
		return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
	}
	return &pbv1.ResolveLibraryPathResponse{
		Found: true, AbsPath: m.canonicalPath,
		Item: &pbv1.LibraryItemInfo{
			ContentId: req.GetKey().GetContentId(), RelPath: "A/B/01.flac", State: "present", SizeBytes: 42,
		},
	}, nil
}

func (m *m27LibraryMock) ScanLibraryRoot(_ context.Context, req *pbv1.ScanLibraryRootRequest) (*pbv1.ScanLibraryRootResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scanCalls++
	return &pbv1.ScanLibraryRootResponse{Scanned: 3, Reattached: 1, Missing: 1, Orphans: 0}, nil
}

func (m *m27LibraryMock) ImportLibraryLegacy(_ context.Context, req *pbv1.ImportLibraryLegacyRequest) (*pbv1.ImportLibraryLegacyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.importCalls++
	results := make([]*pbv1.ImportLibraryLegacyResult, 0, len(req.GetEntries()))
	for _, entry := range req.GetEntries() {
		data, err := os.ReadFile(entry.GetPath())
		if err != nil {
			results = append(results, &pbv1.ImportLibraryLegacyResult{PinId: entry.GetPinId(), Status: "rejected", Error: err.Error()})
			continue
		}
		sum := sha256.Sum256(data)
		contentID := "sha256:" + hex.EncodeToString(sum[:])
		status := "imported"
		canonical := m.canonicalPath
		if m.badCanonical {
			canonical = filepath.Join(m.libraryRoot, "does-not-exist.flac")
		}
		if canonical == "" {
			canonical = filepath.Join(m.libraryRoot, "Artist", "Album", filepath.Base(entry.GetPath()))
		}
		if info, statErr := os.Stat(canonical); statErr == nil && info.Size() == int64(len(data)) {
			status = "duplicate"
		} else if !m.badCanonical {
			if mkErr := os.MkdirAll(filepath.Dir(canonical), 0o750); mkErr == nil {
				_ = os.WriteFile(canonical, data, 0o640)
			}
		}
		m.imports++
		results = append(results, &pbv1.ImportLibraryLegacyResult{
			PinId: entry.GetPinId(), Status: status, AbsPath: canonical,
			Item: &pbv1.LibraryItemInfo{
				ContentId: contentID, RelPath: "Artist/Album/" + filepath.Base(canonical),
				SizeBytes: uint64(len(data)), State: "present", Title: entry.GetTitle(),
			},
		})
	}
	return &pbv1.ImportLibraryLegacyResponse{Results: results}, nil
}

func startM27Mock(t *testing.T, mock *m27LibraryMock) *daemon.Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)
	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			return client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("client never connected/probed")
	return nil
}

type m27FakeResolver struct {
	source *library.OfflineResolvedSource
}

func (f *m27FakeResolver) ResolveOfflineSource(context.Context, library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
	return f.source, nil
}

func newM27Fixture(t *testing.T) (*library.DB, *library.OfflinePinStore, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := library.Open(context.Background(), filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, library.NewOfflinePinStore(db), filepath.Join(dir, "offline")
}

func countRegularFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

// TestM27PinUsesDaemonPathAndCopiesNothing proves a user pin resolves to the
// daemon canonical path and writes no file under the legacy offline root.
func TestM27PinUsesDaemonPathAndCopiesNothing(t *testing.T) {
	_, store, offlineDir := newM27Fixture(t)
	canonical := filepath.Join(t.TempDir(), "library", "Artist", "Album [2020]", "01 - Track.flac")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, []byte("daemon-owned bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	mock := &m27LibraryMock{libraryRoot: filepath.Dir(filepath.Dir(canonical)), canonicalPath: canonical}
	client := startM27Mock(t, mock)
	resolver := &m27FakeResolver{source: &library.OfflineResolvedSource{
		Tier: 1, GroupID: "g1", PiecesRoot: strings.Repeat("b", 64), SizeBytes: 18,
	}}
	mgr := library.NewOfflinePinManager(store, offlineDir, resolver, nil, nil).
		WithLibraryPinner(newDaemonLibraryPinner(client))

	res, err := mgr.PinItems(context.Background(), library.OfflineScopeTrack, "track-key",
		[]library.OfflinePinItem{{Spec: library.OfflineTrackSpec{TrackKey: "track-key", Title: "Track", ArtistName: "Artist"}}})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	if res.PinnedCount != 1 || len(res.Pins) != 1 || res.Pins[0].Status != library.OfflineStatusPinned {
		t.Fatalf("result = %+v", res)
	}
	if res.Pins[0].LocalPath != canonical {
		t.Fatalf("local path = %q, want canonical %q", res.Pins[0].LocalPath, canonical)
	}
	if got := res.Pins[0].PinKind; got != library.PinKindDeliberate {
		t.Fatalf("pin kind = %q", got)
	}
	if got := countRegularFiles(t, offlineDir); got != 0 {
		t.Fatalf("client offline copy created %d files, want 0", got)
	}
	pin, ok, err := store.FindPinnedTrack(context.Background(), "track-key", "", "Artist", "Track")
	if err != nil || !ok || pin == nil {
		t.Fatalf("find pin: ok=%v err=%v", ok, err)
	}
	if pin.DaemonPinID != "dp-1" || pin.ContentID == "" || pin.RelPath == "" {
		t.Fatalf("pin library fields = %+v", pin)
	}
}

// TestM27LegacyMigrationOrderAndIdempotency proves the import journal imports,
// verifies, and deletes only after confirmation, and that a second run is a no-op.
func TestM27LegacyMigrationOrderAndIdempotency(t *testing.T) {
	db, pins, offlineDir := newM27Fixture(t)
	if err := os.MkdirAll(offlineDir, 0o750); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(offlineDir, "legacy.flac")
	if err := os.WriteFile(legacy, []byte("legacy bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	pin, err := pins.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "track-key", TrackKey: "track-key",
		Title: "Track", Artist: "Artist", Album: "Album", LocalPath: legacy, RootPath: offlineDir,
		Status: library.OfflineStatusPinned, SizeBytes: 12, PinKind: library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatal(err)
	}
	canonical := filepath.Join(t.TempDir(), "library", "Artist", "Album", "01 - Track.flac")
	mock := &m27LibraryMock{libraryRoot: filepath.Dir(filepath.Dir(canonical)), canonicalPath: canonical}
	client := startM27Mock(t, mock)
	migrator := library.NewLegacyMigrator(library.NewLibraryMigrationStore(db), pins, offlineDir, &daemonLegacyImporter{client: client})

	if _, err := migrator.Scan(context.Background()); err != nil {
		t.Fatalf("scan: %v", err)
	}
	res, err := migrator.ImportBatch(context.Background(), 10)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Processed != 1 || res.Imported != 1 {
		t.Fatalf("import result = %+v", res)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy file deleted before confirmation: %v", err)
	}
	if _, err := os.Stat(canonical); err != nil {
		t.Fatalf("canonical file missing: %v", err)
	}
	if _, err := migrator.Cleanup(context.Background(), false); err == nil {
		t.Fatal("cleanup without confirmation must fail")
	}
	clean, err := migrator.Cleanup(context.Background(), true)
	if err != nil || clean.Deleted != 1 {
		t.Fatalf("cleanup = %+v err=%v", clean, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy duplicate still exists: %v", err)
	}
	again, err := migrator.ImportBatch(context.Background(), 10)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if again.Processed != 0 {
		t.Fatalf("second run processed %d rows, want 0", again.Processed)
	}
	stats, err := library.NewLibraryMigrationStore(db).Stats(context.Background())
	if err != nil || stats.Deleted != 1 {
		t.Fatalf("migration stats = %+v err=%v", stats, err)
	}
	_ = pin
}

// TestM27NoUnsafeDeletion keeps the local file when the daemon canonical copy
// fails verification.
func TestM27NoUnsafeDeletion(t *testing.T) {
	db, pins, offlineDir := newM27Fixture(t)
	if err := os.MkdirAll(offlineDir, 0o750); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(offlineDir, "unsafe.flac")
	if err := os.WriteFile(legacy, []byte("unsafe bytes"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := pins.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "unsafe", TrackKey: "unsafe",
		Title: "Unsafe", LocalPath: legacy, RootPath: offlineDir,
		Status: library.OfflineStatusPinned, SizeBytes: 12,
	}); err != nil {
		t.Fatal(err)
	}
	mock := &m27LibraryMock{libraryRoot: t.TempDir(), canonicalPath: filepath.Join(t.TempDir(), "missing.flac"), badCanonical: true}
	client := startM27Mock(t, mock)
	migrator := library.NewLegacyMigrator(library.NewLibraryMigrationStore(db), pins, offlineDir, &daemonLegacyImporter{client: client})
	if _, err := migrator.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.ImportBatch(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	clean, err := migrator.Cleanup(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Deleted != 0 {
		t.Fatalf("deleted %d files despite failed verification", clean.Deleted)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy file was deleted unsafely: %v", err)
	}
}

func unwrapEncodeData(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("response has no data object: %+v", out)
	}
	return data
}

// TestM27PinKindsFiltering proves downloads rows carry the truthful pin kind.
func TestM27PinKindsFiltering(t *testing.T) {
	db, pins, _ := newM27Fixture(t)
	ctx := context.Background()
	for _, kind := range []string{library.PinKindDeliberate, library.PinKindAutoCache, library.PinKindPrefetch} {
		if _, err := pins.UpsertPin(ctx, library.OfflinePin{
			ScopeType: library.OfflineScopeAlbum, ScopeID: "album-1", TrackKey: "tk-" + kind,
			Title: kind, Status: library.OfflineStatusPinned, PinKind: kind, LocalPath: "/tmp/x-" + kind,
		}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := pins.ListPins(ctx, library.OfflineScopeAlbum, "album-1", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.PinKind] = true
	}
	for _, kind := range []string{library.PinKindDeliberate, library.PinKindAutoCache, library.PinKindPrefetch} {
		if !seen[kind] {
			t.Fatalf("pin kind %q missing from list: %+v", kind, rows)
		}
	}
	r := &Router{offlineStore: pins, downloadsStore: library.NewDownloadSessionStore(db)}
	legacyRows, err := r.legacyDownloadRows(ctx, "completed", "", "")
	if err != nil {
		t.Fatalf("legacy rows: %v", err)
	}
	if len(legacyRows) == 0 {
		t.Fatal("no legacy rows")
	}
	if kind, _ := legacyRows[0]["pin_kind"].(string); kind == "" {
		t.Fatalf("row has no pin_kind: %+v", legacyRows[0])
	}
}

// TestM27MissingStateActions covers daemon scan, missing resolve, and library
// config/stats command wiring.
func TestM27MissingStateActions(t *testing.T) {
	mock := &m27LibraryMock{libraryRoot: t.TempDir(), resolveFound: false}
	client := startM27Mock(t, mock)
	pinner := newDaemonLibraryPinner(client)
	item, err := pinner.ResolveOfflineLibraryItem(context.Background(), "sha256:"+strings.Repeat("c", 64))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if item == nil || item.State != "missing" {
		t.Fatalf("resolve missing = %+v", item)
	}
	r := &Router{daemonClient: client}
	var out map[string]any
	if err := json.Unmarshal(r.handleLibraryScan(context.Background(), []byte(`{"dry_run":false}`)), &out); err != nil {
		t.Fatalf("scan response: %v", err)
	}
	out = unwrapEncodeData(t, out)
	if mock.scanCalls != 1 {
		t.Fatalf("scan calls = %d", mock.scanCalls)
	}
	if err := json.Unmarshal(r.handleLibraryConfig(context.Background()), &out); err != nil {
		t.Fatalf("config response: %v", err)
	}
	out = unwrapEncodeData(t, out)
	if out["supported"] != true {
		t.Fatalf("library config not supported: %+v", out)
	}
	if err := json.Unmarshal(r.handleLibraryPins(context.Background(), []byte(`{"pin_kind":"auto_cache"}`)), &out); err != nil {
		t.Fatalf("pins response: %v", err)
	}
	out = unwrapEncodeData(t, out)
	pins, _ := out["pins"].([]any)
	if len(pins) != 1 {
		t.Fatalf("pins = %+v", out)
	}
}
