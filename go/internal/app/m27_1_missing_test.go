package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 27.1 — missing-state projection, observation refresh, and
// explicit re-pin/retry tests.

func m27_1UpsertPin(t *testing.T, store *library.OfflinePinStore, pin library.OfflinePin) library.OfflinePin {
	t.Helper()
	if pin.Status == "" {
		pin.Status = library.OfflineStatusPinned
	}
	if pin.PinKind == "" {
		pin.PinKind = library.PinKindDeliberate
	}
	out, err := store.UpsertPin(context.Background(), pin)
	if err != nil {
		t.Fatalf("upsert pin: %v", err)
	}
	return out
}

func m27_1CallData(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode response %s: %v", string(raw), err)
	}
	return unwrapEncodeData(t, env)
}

func m27_1Projection(t *testing.T, data map[string]any) (count int, keys, scopes map[string]any) {
	t.Helper()
	proj, ok := data["missing_pinned"].(map[string]any)
	if !ok {
		t.Fatalf("response has no missing_pinned projection: %+v", data)
	}
	if n, ok := proj["count"].(float64); ok {
		count = int(n)
	}
	keys, _ = proj["keys"].(map[string]any)
	scopes, _ = proj["scopes"].(map[string]any)
	return count, keys, scopes
}

// TestM27_1OfflineListProjectsMissingPins proves the projection reports only
// deliberate, pinned, explicitly-missing rows and emits the keys AlbumView
// actually looks up.
func TestM27_1OfflineListProjectsMissingPins(t *testing.T) {
	_, store, _ := newM27Fixture(t)
	ctx := context.Background()

	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: "/library/dead/01.flac", ContentID: "sha256:aaa", LibraryState: "missing",
	})
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "rec-2", TrackKey: "rec-2",
		RecordingMBID: "rec-2", Title: "Two", Artist: "Artist", Album: "Album",
		LocalPath: "/library/dead/02.flac", ContentID: "sha256:bbb", LibraryState: "missing",
	})
	// Excluded: evictable cache must never raise the missing banner.
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-cache",
		RecordingMBID: "rec-cache", Title: "Cache", Artist: "Artist", Album: "Album",
		PinKind: library.PinKindAutoCache, LibraryState: "missing",
	})
	// Excluded: never observed.
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-unobserved",
		RecordingMBID: "rec-unobserved", Title: "Unobserved", Artist: "Artist",
		LibraryState: "",
	})
	// Excluded: not pinned.
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-error",
		RecordingMBID: "rec-error", Title: "Error", Artist: "Artist",
		Status: library.OfflineStatusError, LibraryState: "missing",
	})

	r := &Router{offlineStore: store}
	data := m27_1CallData(t, r.handleOfflineList(ctx, store, []byte("{}")))
	count, keys, scopes := m27_1Projection(t, data)
	if count != 2 {
		t.Fatalf("missing count = %d, want 2 (payload=%+v)", count, data["missing_pinned"])
	}
	for _, key := range []string{"album:rg-1", "rec-1", "rec-2"} {
		if keys[key] != true {
			t.Fatalf("missing keys missing %q: %+v", key, keys)
		}
	}
	for _, key := range []string{"rec-cache", "rec-unobserved", "rec-error"} {
		if keys[key] == true {
			t.Fatalf("excluded pin surfaced as missing: %q (%+v)", key, keys)
		}
	}
	if n, _ := scopes["album:rg-1"].(float64); int(n) != 1 {
		t.Fatalf("album scope count = %v, want 1 (%+v)", scopes["album:rg-1"], scopes)
	}
	if n, _ := scopes["track:rec-2"].(float64); int(n) != 1 {
		t.Fatalf("track scope count = %v, want 1 (%+v)", scopes["track:rec-2"], scopes)
	}
}

// TestM27_1LibraryScanRefreshesPinHealth proves a reattaching scan clears the
// stored missing observation before the shell is told to refetch.
func TestM27_1LibraryScanRefreshesPinHealth(t *testing.T) {
	_, store, _ := newM27Fixture(t)
	ctx := context.Background()
	canonical := filepath.Join(t.TempDir(), "library", "Artist", "Album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, []byte("canonical"), 0o640); err != nil {
		t.Fatal(err)
	}
	mock := &m27LibraryMock{libraryRoot: filepath.Dir(filepath.Dir(canonical)), canonicalPath: canonical, resolveFound: true}
	client := startM27Mock(t, mock)

	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: canonical, ContentID: "sha256:aaa", LibraryState: "missing",
	})

	r := &Router{daemonClient: client, offlineStore: store}
	data := m27_1CallData(t, r.handleLibraryScan(ctx, []byte(`{"dry_run":false}`)))
	if checked, _ := data["pin_health_checked"].(float64); int(checked) < 1 {
		t.Fatalf("scan did not re-observe pin health: %+v", data)
	}
	if missing, _ := data["pin_health_missing"].(float64); int(missing) != 0 {
		t.Fatalf("scan reported %v missing pins, want 0: %+v", data["pin_health_missing"], data)
	}
	pins, err := store.ListPins(ctx, library.OfflineScopeAlbum, "rg-1", "")
	if err != nil || len(pins) != 1 {
		t.Fatalf("list pins: %v %+v", err, pins)
	}
	if pins[0].LibraryState != "present" {
		t.Fatalf("pin library_state = %q, want present", pins[0].LibraryState)
	}
	// The next projection must be empty so the banner clears.
	data = m27_1CallData(t, r.handleOfflineList(ctx, store, []byte("{}")))
	if count, keys, _ := m27_1Projection(t, data); count != 0 || keys["album:rg-1"] == true {
		t.Fatalf("projection did not clear after scan: %+v", data["missing_pinned"])
	}
}

// TestM27_1DownloadsVerifyDoesNotFalselyMarkMissing proves a verify without a
// reachable daemon never records a missing library state.
func TestM27_1DownloadsVerifyDoesNotFalselyMarkMissing(t *testing.T) {
	db, store, _ := newM27Fixture(t)
	ctx := context.Background()
	downloads := library.NewDownloadSessionStore(db)
	sess, err := downloads.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", ScopeKey: "album:rg-1",
		Kind: "album", Title: "Album", State: "completed", TotalTracks: 1,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := downloads.ReplaceTracks(ctx, sess.SessionID, []library.DownloadSessionTrack{{
		Ordinal: 0, TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One", State: "pinned",
		VerificationState: "unverified",
	}}); err != nil {
		t.Fatalf("replace tracks: %v", err)
	}
	pin := m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: "/library/present.flac", ContentID: "sha256:aaa", LibraryState: "present",
	})

	r := &Router{offlineStore: store, downloadsStore: downloads}
	data := m27_1CallData(t, r.handleDownloadsVerify(ctx, []byte(`{"download_id":"`+sess.SessionID+`"}`)))
	if data["verification_state"] != "unverified" {
		t.Fatalf("verification_state = %v, want unverified (daemon unavailable)", data["verification_state"])
	}
	if n, _ := data["missing_count"].(float64); int(n) != 0 {
		t.Fatalf("missing_count = %v, want 0", data["missing_count"])
	}
	if data["daemon_checked"] != false {
		t.Fatalf("daemon_checked = %v, want false", data["daemon_checked"])
	}
	pins, _ := store.ListPins(ctx, library.OfflineScopeAlbum, "rg-1", "")
	if len(pins) != 1 || pins[0].LibraryState != "present" {
		t.Fatalf("verify mutated pin health while daemon was unavailable: %+v", pins)
	}
	_ = pin
}

// TestM27_1SessionMarksMissingPinPending proves a re-pin session does not count
// a missing canonical file as already pinned.
func TestM27_1SessionMarksMissingPinPending(t *testing.T) {
	db, store, _ := newM27Fixture(t)
	ctx := context.Background()
	downloads := library.NewDownloadSessionStore(db)
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-missing",
		RecordingMBID: "rec-missing", Title: "Missing", Artist: "Artist",
		LocalPath: "/library/dead.flac", ContentID: "sha256:aaa", LibraryState: "missing",
	})
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-present",
		RecordingMBID: "rec-present", Title: "Present", Artist: "Artist",
		LocalPath: "/library/present.flac", ContentID: "sha256:bbb", LibraryState: "present",
	})
	r := &Router{offlineStore: store, downloadsStore: downloads}
	plan := &offlinePinPlan{
		Total: 2,
		Specs: []library.OfflineTrackSpec{
			{TrackKey: "rec-missing", RecordingMBID: "rec-missing", Title: "Missing", ArtistName: "Artist"},
			{TrackKey: "rec-present", RecordingMBID: "rec-present", Title: "Present", ArtistName: "Artist"},
		},
	}
	sess, _ := r.createDownloadSession(ctx, OfflinePinRequest{ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1"}, plan, "Album", "Artist")
	if sess == nil {
		t.Fatal("createDownloadSession returned nil")
	}
	tracks, err := downloads.ListItems(ctx, sess.SessionID, 0, 10)
	if err != nil || len(tracks) != 2 {
		t.Fatalf("list items: %v %+v", err, tracks)
	}
	states := map[string]string{}
	for _, tr := range tracks {
		states[tr.TrackKey] = tr.State
	}
	if states["rec-missing"] != "pending" {
		t.Fatalf("missing pin session state = %q, want pending", states["rec-missing"])
	}
	if states["rec-present"] != "pinned" {
		t.Fatalf("present pin session state = %q, want pinned", states["rec-present"])
	}
}

type m27_1FakePinner struct {
	mu    sync.Mutex
	calls int
	path  string
}

func (f *m27_1FakePinner) PinOfflineTrack(context.Context, library.OfflineTrackSpec, library.OfflineResolvedSource, string, string, string) (*library.OfflineLibraryItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return &library.OfflineLibraryItem{
		PinID: "dp-1", ContentID: "sha256:ccc", AbsPath: f.path,
		RelPath: "Artist/Album/01.flac", State: "present", SizeBytes: 12,
	}, nil
}

func (f *m27_1FakePinner) UnpinOfflineTracks(context.Context, []string, []string) error {
	return nil
}

func (f *m27_1FakePinner) ResolveOfflineLibraryItem(context.Context, string) (*library.OfflineLibraryItem, error) {
	return nil, nil
}

func (f *m27_1FakePinner) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type m27_1FakeResolver struct {
	src *library.OfflineResolvedSource
}

func (f *m27_1FakeResolver) ResolveOfflineSource(context.Context, library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
	return f.src, nil
}

// TestM27_1DownloadRetrySelectsMissingLibraryPins proves retry mode "missing"
// selects a pinned row whose canonical file is gone and re-pins it.
func TestM27_1DownloadRetrySelectsMissingLibraryPins(t *testing.T) {
	db, store, _ := newM27Fixture(t)
	ctx := context.Background()
	downloads := library.NewDownloadSessionStore(db)
	sess, err := downloads.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", ScopeKey: "album:rg-1",
		Kind: "album", Title: "Album", State: "completed", TotalTracks: 1,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := downloads.ReplaceTracks(ctx, sess.SessionID, []library.DownloadSessionTrack{{
		Ordinal: 0, TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One",
		State: "pinned", VerificationState: "unverified",
	}}); err != nil {
		t.Fatalf("replace tracks: %v", err)
	}
	m27_1UpsertPin(t, store, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "rg-1", TrackKey: "rec-1",
		RecordingMBID: "rec-1", Title: "One", Artist: "Artist", Album: "Album",
		LocalPath: "/library/dead.flac", ContentID: "sha256:aaa", LibraryState: "missing",
	})
	pinner := &m27_1FakePinner{path: filepath.Join(t.TempDir(), "library", "01.flac")}
	if err := os.MkdirAll(filepath.Dir(pinner.path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pinner.path, []byte("canonical"), 0o640); err != nil {
		t.Fatal(err)
	}
	mgr := library.NewOfflinePinManager(store, t.TempDir(), &m27_1FakeResolver{src: &library.OfflineResolvedSource{
		Tier: 1, GroupID: "g1", PiecesRoot: "pieces", SizeBytes: 12,
	}}, nil, nil).WithLibraryPinner(pinner)
	r := &Router{offlineStore: store, downloadsStore: downloads, offlineMgr: mgr}
	data := m27_1CallData(t, r.handleDownloadRetry(ctx, []byte(`{"download_id":"`+sess.SessionID+`","mode":"missing"}`)))
	if data["started"] != true {
		t.Fatalf("retry did not start: %+v", data)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && pinner.callCount() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if pinner.callCount() == 0 {
		t.Fatal("retry did not re-pin the missing library item")
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pins, _ := store.ListPins(ctx, library.OfflineScopeAlbum, "rg-1", "")
		if len(pins) == 1 && pins[0].LibraryState == "present" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	pins, _ := store.ListPins(ctx, library.OfflineScopeAlbum, "rg-1", "")
	t.Fatalf("missing pin was not refreshed after retry: %+v", pins)
}
