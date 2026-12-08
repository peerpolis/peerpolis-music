package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sha256ID(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func openMirrorTestDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mirror-test.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMirrorMigration017AndStorePinKindPriority(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "music.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen db (idempotency): %v", err)
	}
	defer db.Close()

	store := NewMirrorStore(db)
	mirrorRoot := filepath.Join(tmp, "mirror")
	cid := sha256ID([]byte("track-1-audio"))
	localPath := filepath.Join(mirrorRoot, "Artist", "Album", "01.flac")

	item, err := store.UpsertItemAndRef(ctx, MirrorItem{
		ContentID:  cid,
		RelPath:    "Artist/Album/01.flac",
		MirrorRoot: mirrorRoot,
		LocalPath:  localPath,
		SizeBytes:  13,
		PinKind:    PinKindPrefetch,
		Artist:     "Artist",
		Album:      "Album",
		Title:      "Track 1",
	}, MirrorRef{
		ScopeType: OfflineScopeTrack,
		ScopeID:   "tk-1",
		TrackKey:  "tk-1",
		PinID:     "pin-prefetch",
		PinKind:   PinKindPrefetch,
	})
	if err != nil {
		t.Fatalf("UpsertItemAndRef prefetch: %v", err)
	}
	if item.PinKind != PinKindPrefetch || item.RefCount != 1 || item.DeliberateRefs != 0 {
		t.Fatalf("unexpected initial item: %+v", item)
	}

	// Add auto_cache ref -> upgrades effective pin_kind to auto_cache.
	if err := store.AddRef(ctx, MirrorRef{
		ScopeType: OfflineScopeAlbum,
		ScopeID:   "alb-1",
		TrackKey:  "tk-1",
		ContentID: cid,
		PinID:     "pin-auto",
		PinKind:   PinKindAutoCache,
	}); err != nil {
		t.Fatalf("AddRef auto_cache: %v", err)
	}
	got, ok, err := store.GetItem(ctx, cid)
	if err != nil || !ok || got.PinKind != PinKindAutoCache || got.RefCount != 2 || got.DeliberateRefs != 0 {
		t.Fatalf("expected auto_cache upgrade, got=%+v ok=%v err=%v", got, ok, err)
	}

	// Add deliberate ref -> upgrades effective pin_kind to deliberate.
	if err := store.AddRef(ctx, MirrorRef{
		ScopeType: OfflineScopePlaylist,
		ScopeID:   "pl-1",
		TrackKey:  "tk-1",
		ContentID: cid,
		PinID:     "pin-delib",
		PinKind:   PinKindDeliberate,
	}); err != nil {
		t.Fatalf("AddRef deliberate: %v", err)
	}
	got, _, _ = store.GetItem(ctx, cid)
	if got.PinKind != PinKindDeliberate || got.RefCount != 3 || got.DeliberateRefs != 1 {
		t.Fatalf("expected deliberate upgrade, got=%+v", got)
	}

	// FindPresentByTrack, GetItemByPath, GetItemByRelPath, ListRefs, ListItems.
	if byPath, found, err := store.GetItemByPath(ctx, localPath); err != nil || !found || byPath.ContentID != cid {
		t.Fatalf("GetItemByPath failed: %+v found=%v err=%v", byPath, found, err)
	}
	if byRel, found, err := store.GetItemByRelPath(ctx, mirrorRoot, "Artist/Album/01.flac"); err != nil || !found || byRel.ContentID != cid {
		t.Fatalf("GetItemByRelPath failed: %+v found=%v err=%v", byRel, found, err)
	}
	if byTrack, found, err := store.FindPresentByTrack(ctx, "tk-1", "", "Artist", "Track 1"); err != nil || !found || byTrack.ContentID != cid {
		t.Fatalf("FindPresentByTrack failed: %+v found=%v err=%v", byTrack, found, err)
	}
	refs, err := store.ListRefs(ctx, cid, "", "")
	if err != nil || len(refs) != 3 {
		t.Fatalf("ListRefs len=%d err=%v", len(refs), err)
	}
	items, err := store.ListItems(ctx, MirrorStatePresent, PinKindDeliberate)
	if err != nil || len(items) != 1 {
		t.Fatalf("ListItems len=%d err=%v", len(items), err)
	}

	// Remove deliberate ref -> downgrades to auto_cache, zeroRefs empty.
	removed, zeroItems, err := store.RemoveRefsByScopeOrPin(ctx, "pin-delib", "", "", "")
	if err != nil || removed != 1 || len(zeroItems) != 0 {
		t.Fatalf("remove deliberate ref: removed=%d zero=%+v err=%v", removed, zeroItems, err)
	}
	got, _, _ = store.GetItem(ctx, cid)
	if got.PinKind != PinKindAutoCache || got.RefCount != 2 || got.DeliberateRefs != 0 {
		t.Fatalf("expected downgrade to auto_cache, got=%+v", got)
	}

	// Remove auto_cache ref -> downgrades to prefetch.
	removed, zeroItems, err = store.RemoveRefsByScopeOrPin(ctx, "", OfflineScopeAlbum, "alb-1", "tk-1")
	if err != nil || removed != 1 || len(zeroItems) != 0 {
		t.Fatalf("remove auto_cache ref: removed=%d zero=%+v err=%v", removed, zeroItems, err)
	}
	got, _, _ = store.GetItem(ctx, cid)
	if got.PinKind != PinKindPrefetch || got.RefCount != 1 {
		t.Fatalf("expected downgrade to prefetch, got=%+v", got)
	}

	// Remove last ref -> returned in zeroItems.
	removed, zeroItems, err = store.RemoveRefsByScopeOrPin(ctx, "pin-prefetch", "", "", "")
	if err != nil || removed != 1 || len(zeroItems) != 1 || zeroItems[0].ContentID != cid || zeroItems[0].RefCount != 0 {
		t.Fatalf("remove last ref: removed=%d zero=%+v err=%v", removed, zeroItems, err)
	}
}

func TestMirrorSanitizeRelPathAndSymlinkEscape(t *testing.T) {
	badPaths := []string{
		"",
		"   ",
		"/etc/passwd",
		"\\etc\\passwd",
		"../secret.flac",
		"Artist/../secret.flac",
		"Artist/Album/..",
		"./Artist/01.flac",
		"Artist/./01.flac",
		"Artist//01.flac",
		"Artist/01.flac/",
		"C:01.flac",
		"C:/Artist/01.flac",
		"D:\\Artist\\01.flac",
		"Artist\x00/01.flac",
		"Artist\n/01.flac",
		"Artist/Album\\01.flac",
		"Artist/ /01.flac",
	}
	for _, raw := range badPaths {
		if got, err := SanitizeMirrorRelPath(raw); !errors.Is(err, ErrMirrorUnsafePath) {
			t.Fatalf("SanitizeMirrorRelPath(%q) = (%q, %v), want ErrMirrorUnsafePath", raw, got, err)
		}
	}

	goodPaths := []string{
		"Björk/Homogenic/01 - Hunter.flac",
		"坂本龍一/1996/01 - Merry Christmas Mr. Lawrence.flac",
		"Daft Punk/Discovery/01 - One More Time.opus",
	}
	for _, raw := range goodPaths {
		got, err := SanitizeMirrorRelPath(raw)
		if err != nil || got != raw {
			t.Fatalf("SanitizeMirrorRelPath(%q) = (%q, %v), want (%q, nil)", raw, got, err, raw)
		}
	}

	fb := BuildFallbackMirrorRelPath("Björk/Live", "Album\x00", "Track\\Name", 3, ".flac")
	if _, err := SanitizeMirrorRelPath(fb); err != nil {
		t.Fatalf("BuildFallbackMirrorRelPath produced invalid path %q: %v", fb, err)
	}

	// Symlink escape inside mirrorRoot must be rejected before writing anything outside mirrorRoot.
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	tmp := t.TempDir()
	mirrorRoot := filepath.Join(tmp, "mirror")
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(mirrorRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(mirrorRoot, "EvilArtist")); err != nil {
		t.Skipf("symlinks unsupported on this filesystem: %v", err)
	}

	payload := []byte("audio-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	mgr := NewMirrorManager(store, mirrorRoot, true, 10<<20)
	_, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID:     sha256ID(payload),
		RelPath:       "EvilArtist/Album/01.flac",
		StreamURL:     srv.URL + "/01.flac",
		ExpectedBytes: int64(len(payload)),
		ScopeType:     OfflineScopeTrack,
		TrackKey:      "tk-evil",
	})
	if !errors.Is(err, ErrMirrorUnsafePath) {
		t.Fatalf("expected ErrMirrorUnsafePath on symlink escape, got %v", err)
	}
	entries, _ := os.ReadDir(outsideDir)
	if len(entries) != 0 {
		t.Fatalf("symlink escape wrote files into outsideDir: %+v", entries)
	}
}

func TestMirrorTrustedStreamURLAndErrorMapping(t *testing.T) {
	if !IsTrustedStreamURL("file:///tmp/track.flac", nil) {
		t.Fatal("file:// URL should be trusted")
	}
	if !IsTrustedStreamURL("http://127.0.0.1:17420/stream/1", nil) {
		t.Fatal("loopback URL should be trusted")
	}
	if IsTrustedStreamURL("https://evil.example.com/track.flac", nil) {
		t.Fatal("arbitrary https URL without trusted origins must be rejected")
	}
	origins := []string{"http://192.168.1.40:17420", "https://nas.local"}
	if !IsTrustedStreamURL("http://192.168.1.40:17420/v1/stream/abc", origins) {
		t.Fatal("configured trusted HTTP origin should be allowed")
	}
	if !IsTrustedStreamURL("https://nas.local:443/v1/stream/abc", origins) {
		t.Fatal("configured trusted HTTPS origin with default port should be allowed")
	}
	if IsTrustedStreamURL("http://192.168.1.40:9999/v1/stream/abc", origins) {
		t.Fatal("wrong port on trusted host must be rejected")
	}
	if IsTrustedStreamURL("http://nas.local/v1/stream/abc", origins) {
		t.Fatal("wrong scheme on trusted host must be rejected")
	}

	for _, tc := range []struct {
		err  error
		code string
	}{
		{ErrMirrorDisabled, "mirror_disabled"},
		{ErrMirrorContentMismatch, "mirror_verify_failed"},
		{ErrMirrorSizeMismatch, "mirror_verify_failed"},
		{ErrMirrorBudgetExceeded, "mirror_full"},
		{ErrMirrorUnsafePath, "mirror_unsafe_path"},
	} {
		code, msg := OfflineErrorInfo(tc.err)
		if code != tc.code || msg == "" {
			t.Fatalf("OfflineErrorInfo(%v) = (%q, %q), want code %q", tc.err, code, msg, tc.code)
		}
		if SanitizeStoredOfflineError(code+": "+msg) != code+": "+msg {
			t.Fatalf("SanitizeStoredOfflineError did not preserve code %q", code)
		}
	}
}

func TestMirrorSingleCopyDedupeConcurrencyAndUnpinCleanup(t *testing.T) {
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	mirrorRoot := filepath.Join(t.TempDir(), "mirror")

	payload := []byte("fLaC-dedupe-test-audio-payload-123456")
	cid := sha256ID(payload)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(15 * time.Millisecond)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	mgr := NewMirrorManager(store, mirrorRoot, true, 10<<20)

	// Concurrent Materialize calls with the same ContentID must only download once.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
				ContentID:     cid,
				RelPath:       "Daft Punk/Discovery/01 - One More Time.flac",
				StreamURL:     srv.URL + "/one-more-time.flac",
				ExpectedBytes: int64(len(payload)),
				PinKind:       PinKindDeliberate,
				ScopeType:     OfflineScopePlaylist,
				ScopeID:       fmt.Sprintf("pl-%d", i),
				TrackKey:      "tk-omt",
				PinID:         fmt.Sprintf("pin-%d", i),
				Artist:        "Daft Punk",
				Album:         "Discovery",
				Title:         "One More Time",
			})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Materialize error: %v", err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP download across concurrent pins, got %d", hits.Load())
	}

	// Sequential pin without ContentID (post-hash dedupe) also dedupes against existing item.
	item, deduped, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		RelPath:   "Daft Punk/Discovery/01 - One More Time.flac",
		StreamURL: srv.URL + "/one-more-time.flac",
		PinKind:   PinKindDeliberate,
		ScopeType: OfflineScopeLiked,
		ScopeID:   OfflineScopeLiked,
		TrackKey:  "tk-omt",
		PinID:     "pin-liked",
	})
	if err != nil || !deduped {
		t.Fatalf("expected post-hash dedupe=true, got deduped=%v err=%v", deduped, err)
	}
	if item.RefCount != 5 {
		t.Fatalf("expected RefCount=5, got %d", item.RefCount)
	}

	stats, err := mgr.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.PresentItems != 1 || stats.RefCount != 5 || stats.SharedRefs != 4 || stats.DedupeHits < 4 {
		t.Fatalf("unexpected dedupe stats: %+v", stats)
	}

	// Unpin 4 of the 5 refs -> file remains on disk.
	for i := 0; i < 4; i++ {
		rmFiles, _, err := mgr.UnpinMirrorRefs(ctx, fmt.Sprintf("pin-%d", i), "", "", "")
		if err != nil || rmFiles != 0 {
			t.Fatalf("unpin %d: rmFiles=%d err=%v", i, rmFiles, err)
		}
	}
	if _, err := os.Stat(item.LocalPath); err != nil {
		t.Fatalf("file should remain while 1 ref exists: %v", err)
	}

	// Unpin final ref -> file deleted, empty subdirs pruned, mirrorRoot kept, DB item deleted.
	rmFiles, reclaimed, err := mgr.UnpinMirrorRefs(ctx, "pin-liked", "", "", "")
	if err != nil || rmFiles != 1 || reclaimed != int64(len(payload)) {
		t.Fatalf("final unpin: rmFiles=%d reclaimed=%d err=%v", rmFiles, reclaimed, err)
	}
	if _, err := os.Stat(item.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected file removed after final unpin")
	}
	if _, err := os.Stat(filepath.Join(mirrorRoot, "Daft Punk")); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent directory pruned")
	}
	if _, err := os.Stat(mirrorRoot); err != nil {
		t.Fatalf("mirrorRoot itself must remain: %v", err)
	}
	if _, found, _ := store.GetItem(ctx, cid); found {
		t.Fatal("expected MirrorItem row deleted after final unpin")
	}
}

func TestMirrorCollisionDisambiguationVerificationAndRange206(t *testing.T) {
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	mirrorRoot := filepath.Join(t.TempDir(), "mirror")

	data1 := []byte("first-version-of-track-audio")
	data2 := []byte("second-different-audio-bytes-here")
	cid1 := sha256ID(data1)
	cid2 := sha256ID(data2)

	// Serve data2 using HTTP 206 Partial Content split into two chunks.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/1":
			_, _ = w.Write(data1)
		case "/2":
			rangeHdr := r.Header.Get("Range")
			if rangeHdr == "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-9/%d", len(data2)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(data2[:10])
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 10-%d/%d", len(data2)-1, len(data2)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(data2[10:])
		}
	}))
	defer srv.Close()

	mgr := NewMirrorManager(store, mirrorRoot, true, 10<<20)

	// Size mismatch failure.
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID:     cid1,
		RelPath:       "Artist/Album/01.flac",
		StreamURL:     srv.URL + "/1",
		ExpectedBytes: 999,
		ScopeType:     OfflineScopeTrack,
		TrackKey:      "tk-bad-size",
	}); !errors.Is(err, ErrMirrorSizeMismatch) {
		t.Fatalf("expected ErrMirrorSizeMismatch, got %v", err)
	}

	// Content digest mismatch failure.
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID:     "sha256:" + strings.Repeat("0", 64),
		RelPath:       "Artist/Album/01.flac",
		StreamURL:     srv.URL + "/1",
		ExpectedBytes: int64(len(data1)),
		ScopeType:     OfflineScopeTrack,
		TrackKey:      "tk-bad-hash",
	}); !errors.Is(err, ErrMirrorContentMismatch) {
		t.Fatalf("expected ErrMirrorContentMismatch, got %v", err)
	}

	// Verify staging dir has no leftover temp files.
	stagingEntries, _ := os.ReadDir(filepath.Join(mirrorRoot, ".mirror-staging"))
	if len(stagingEntries) != 0 {
		t.Fatalf("expected empty staging dir after verification failures, got %+v", stagingEntries)
	}

	// Materialize item 1 and colliding item 2 (via 206 Range).
	it1, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cid1,
		RelPath:   "Artist/Album/01.flac",
		StreamURL: srv.URL + "/1",
		ScopeType: OfflineScopeTrack,
		TrackKey:  "tk-1",
	})
	if err != nil {
		t.Fatalf("Materialize 1: %v", err)
	}
	it2, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cid2,
		RelPath:   "Artist/Album/01.flac",
		StreamURL: srv.URL + "/2",
		ScopeType: OfflineScopeTrack,
		TrackKey:  "tk-2",
	})
	if err != nil {
		t.Fatalf("Materialize 2: %v", err)
	}
	shortHex := strings.TrimPrefix(cid2, "sha256:")[:8]
	wantRel2 := fmt.Sprintf("Artist/Album/01 [%s].flac", shortHex)
	if it2.RelPath != wantRel2 {
		t.Fatalf("collision RelPath = %q, want %q", it2.RelPath, wantRel2)
	}
	if it1.LocalPath == it2.LocalPath {
		t.Fatalf("colliding items must have distinct local paths: %q", it1.LocalPath)
	}
	gotBytes2, err := os.ReadFile(it2.LocalPath)
	if err != nil || string(gotBytes2) != string(data2) {
		t.Fatalf("Range 206 payload mismatch: got=%q err=%v", string(gotBytes2), err)
	}
}

func TestMirrorBoundedLRUEvictionProtectsDeliberateAndPlaying(t *testing.T) {
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	pinStore := NewOfflinePinStore(db)
	mirrorRoot := filepath.Join(t.TempDir(), "mirror")

	// 4 payloads of 40 bytes each; budget = 100 bytes (fits at most 2 items = 80 bytes).
	pDelib := []byte(strings.Repeat("D", 40))
	pActive := []byte(strings.Repeat("A", 40))
	pOld := []byte(strings.Repeat("O", 40))
	pNew := []byte(strings.Repeat("N", 40))

	cDelib := sha256ID(pDelib)
	cActive := sha256ID(pActive)
	cOld := sha256ID(pOld)
	cNew := sha256ID(pNew)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/delib":
			_, _ = w.Write(pDelib)
		case "/active":
			_, _ = w.Write(pActive)
		case "/old":
			_, _ = w.Write(pOld)
		case "/new":
			_, _ = w.Write(pNew)
		}
	}))
	defer srv.Close()

	activeSet := map[string]bool{cActive: true}
	mgr := NewMirrorManager(store, mirrorRoot, true, 120).
		WithActiveContentIDs(func() map[string]bool { return activeSet }).
		WithOfflineStore(pinStore)

	// Materialize deliberate (40B), active auto_cache (40B), and old auto_cache (40B) = 120B (at budget).
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cDelib, RelPath: "Artist/Alb/01-delib.flac", StreamURL: srv.URL + "/delib",
		PinKind: PinKindDeliberate, ScopeType: OfflineScopeAlbum, ScopeID: "alb-1", TrackKey: "tk-delib",
	}); err != nil {
		t.Fatalf("materialize delib: %v", err)
	}
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cActive, RelPath: "Artist/Alb/02-active.flac", StreamURL: srv.URL + "/active",
		PinKind: PinKindAutoCache, ScopeType: OfflineScopeAlbum, ScopeID: "alb-2", TrackKey: "tk-active",
	}); err != nil {
		t.Fatalf("materialize active: %v", err)
	}
	oldItem, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cOld, RelPath: "Artist/Alb/03-old.flac", StreamURL: srv.URL + "/old",
		PinKind: PinKindAutoCache, ScopeType: OfflineScopeAlbum, ScopeID: "alb-3", TrackKey: "tk-old",
	})
	if err != nil {
		t.Fatalf("materialize old: %v", err)
	}

	// Create matching offline_pins row for cOld so eviction also marks it missing.
	pinOld, err := pinStore.EnsurePin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-3", TrackKey: "tk-old",
		Title: "Old", Artist: "Artist", RootPath: mirrorRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = pinStore.UpdatePinState(ctx, pinOld.PinID, OfflineStatusPinned, oldItem.LocalPath, mirrorRoot, 40, "", "", "")
	_ = pinStore.SetPinLibrary(ctx, pinOld.PinID, "", cOld, oldItem.RelPath, oldItem.LocalPath, 40)

	// Materializing 40B pNew must evict cOld (protecting cDelib and cActive)!
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: cNew, RelPath: "Artist/Alb/04-new.flac", StreamURL: srv.URL + "/new",
		PinKind: PinKindPrefetch, ScopeType: OfflineScopeTrack, ScopeID: "tk-new", TrackKey: "tk-new",
	}); err != nil {
		t.Fatalf("materialize new with eviction: %v", err)
	}

	if _, err := os.Stat(oldItem.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected oldest unprotected cache item %q evicted", oldItem.LocalPath)
	}
	gotOld, _, _ := store.GetItem(ctx, cOld)
	if gotOld.State != MirrorStateEvicted {
		t.Fatalf("expected cOld state=evicted, got %q", gotOld.State)
	}
	gotPinOld, _, _ := pinStore.GetPin(ctx, OfflineScopeAlbum, "alb-3", "tk-old")
	if gotPinOld.LibraryState != "missing" || gotPinOld.LocalPath != "" {
		t.Fatalf("expected evicted offline_pin updated to missing + empty local_path, got %+v", gotPinOld)
	}

	// Now mirror has cDelib (40B, deliberate) + cActive (40B, active) + cNew (40B, prefetch) = 120B.
	// Shrink budget to 80B and try to materialize another 45B item -> only cNew (40B) is evictable,
	// leaving 80B protected + 45B = 125B > 80B -> must fail with ErrMirrorBudgetExceeded WITHOUT evicting cNew!
	mgr.SetConfig(mirrorRoot, true, 80)
	pTooBig := []byte(strings.Repeat("B", 45))
	srvTooBig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(pTooBig)
	}))
	defer srvTooBig.Close()
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: sha256ID(pTooBig), RelPath: "Artist/Alb/05-big.flac", StreamURL: srvTooBig.URL,
		PinKind: PinKindDeliberate, ScopeType: OfflineScopeTrack, TrackKey: "tk-big",
	}); !errors.Is(err, ErrMirrorBudgetExceeded) {
		t.Fatalf("expected ErrMirrorBudgetExceeded, got %v", err)
	}
	if itNew, ok, _ := store.GetItem(ctx, cNew); !ok || itNew.State != MirrorStatePresent {
		t.Fatalf("cNew should not have been needlessly evicted when budget cannot fit: %+v", itNew)
	}

	// Explicit Evict(evictAllCache=false) evicts cNew down to 80B while protecting cDelib & cActive.
	evRes, err := mgr.Evict(ctx, pinStore, false, nil)
	if err != nil {
		t.Fatalf("Evict: %v", err)
	}
	if evRes.EvictedItems != 1 || evRes.RemainingBytes != 80 {
		t.Fatalf("unexpected Evict result: %+v", evRes)
	}

	// Clear activeSet and run Evict(evictAllCache=true) -> evicts cActive, keeps cDelib!
	delete(activeSet, cActive)
	evAll, err := mgr.Evict(ctx, pinStore, true, nil)
	if err != nil {
		t.Fatalf("Evict all cache: %v", err)
	}
	if evAll.EvictedItems != 1 || evAll.RemainingBytes != 40 {
		t.Fatalf("unexpected Evict(all) result: %+v", evAll)
	}
	if itDelib, ok, _ := store.GetItem(ctx, cDelib); !ok || itDelib.State != MirrorStatePresent {
		t.Fatalf("deliberate item must NEVER be evicted: %+v", itDelib)
	}
}

type mockMirrorOnlineResolver struct {
	items map[string]*OfflineLibraryItem
}

func (r *mockMirrorOnlineResolver) PinOfflineTrack(context.Context, OfflineTrackSpec, OfflineResolvedSource, string, string, string) (*OfflineLibraryItem, error) {
	return nil, ErrOfflineLibraryUnavailable
}

func (r *mockMirrorOnlineResolver) UnpinOfflineTracks(context.Context, []string, []string) error {
	return nil
}

func (r *mockMirrorOnlineResolver) ResolveOfflineLibraryItem(_ context.Context, contentID string) (*OfflineLibraryItem, error) {
	if it, ok := r.items[contentID]; ok {
		return it, nil
	}
	return &OfflineLibraryItem{ContentID: contentID, State: "missing"}, nil
}

func TestMirrorReconcileOfflineAndOnlineSync(t *testing.T) {
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	pinStore := NewOfflinePinStore(db)
	mirrorRoot := filepath.Join(t.TempDir(), "mirror")

	bValid := []byte("valid-audio-track-content")
	bMoved := []byte("moved-audio-track-content")
	bMissing := []byte("missing-audio-track-content")
	bCorrupt := []byte("corrupt-audio-track-content")

	cValid := sha256ID(bValid)
	cMoved := sha256ID(bMoved)
	cMissing := sha256ID(bMissing)
	cCorrupt := sha256ID(bCorrupt)

	srcDir := t.TempDir()
	writeFile := func(name string, data []byte) string {
		p := filepath.Join(srcDir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return "file://" + filepath.ToSlash(p)
	}

	mgr := NewMirrorManager(store, mirrorRoot, true, 10<<20).WithOfflineStore(pinStore)

	matAndPin := func(cid, rel, srcURL, tk string, sz int64) MirrorItem {
		it, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
			ContentID: cid, RelPath: rel, StreamURL: srcURL, ExpectedBytes: sz,
			PinKind: PinKindDeliberate, ScopeType: OfflineScopeAlbum, ScopeID: "alb-rec", TrackKey: tk,
		})
		if err != nil {
			t.Fatalf("materialize %s: %v", rel, err)
		}
		pin, err := pinStore.EnsurePin(ctx, OfflinePin{
			ScopeType: OfflineScopeAlbum, ScopeID: "alb-rec", TrackKey: tk,
			Title: tk, Artist: "Artist", RootPath: mirrorRoot,
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = pinStore.UpdatePinState(ctx, pin.PinID, OfflineStatusPinned, it.LocalPath, mirrorRoot, sz, "", "", "")
		_ = pinStore.SetPinLibrary(ctx, pin.PinID, "", cid, it.RelPath, it.LocalPath, sz)
		return *it
	}

	itValid := matAndPin(cValid, "Artist/Album/01-valid.flac", writeFile("1.flac", bValid), "tk-valid", int64(len(bValid)))
	itMoved := matAndPin(cMoved, "Artist/Album/02-oldname.flac", writeFile("2.flac", bMoved), "tk-moved", int64(len(bMoved)))
	itMissing := matAndPin(cMissing, "Artist/Album/03-missing.flac", writeFile("3.flac", bMissing), "tk-missing", int64(len(bMissing)))
	itCorrupt := matAndPin(cCorrupt, "Artist/Album/04-corrupt.flac", writeFile("4.flac", bCorrupt), "tk-corrupt", int64(len(bCorrupt)))

	// Simulate local filesystem changes:
	// 1) Move itMoved locally to another path inside mirrorRoot.
	newMovedPath := filepath.Join(mirrorRoot, "Artist", "Album", "02-reattached.flac")
	if err := os.Rename(itMoved.LocalPath, newMovedPath); err != nil {
		t.Fatal(err)
	}
	// 2) Delete itMissing from disk.
	if err := os.Remove(itMissing.LocalPath); err != nil {
		t.Fatal(err)
	}
	// 3) Flip 1 byte in itCorrupt (same size, wrong SHA-256).
	badBytes := append([]byte(nil), bCorrupt...)
	badBytes[0] ^= 0xff
	if err := os.WriteFile(itCorrupt.LocalPath, badBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// 4) Add an orphan file, a hidden temp file, and a staging file.
	orphanPath := filepath.Join(mirrorRoot, "OrphanArtist", "Album", "stray.flac")
	if err := os.MkdirAll(filepath.Dir(orphanPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mirrorRoot, ".hidden.tmp"), []byte("tmp"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mirrorRoot, ".mirror-staging", "in-flight.tmp"), []byte("stage"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Phase 1: offline reconcile walk.
	offRes, err := mgr.Reconcile(ctx, MirrorReconcileOptions{
		MirrorDir:    mirrorRoot,
		OfflineStore: pinStore,
	})
	if err != nil {
		t.Fatalf("offline Reconcile: %v", err)
	}
	if offRes.Verified != 1 || offRes.Reattached != 1 || offRes.Missing != 1 || offRes.Corrupt != 1 || offRes.OrphanCount != 1 {
		t.Fatalf("unexpected offline Reconcile result: %+v", offRes)
	}
	if offRes.Orphans[0] != "OrphanArtist/Album/stray.flac" {
		t.Fatalf("unexpected orphan path: %+v", offRes.Orphans)
	}

	// Verify moved item and its offline_pins row were reattached.
	gotMoved, _, _ := store.GetItem(ctx, cMoved)
	if gotMoved.State != MirrorStatePresent || gotMoved.LocalPath != newMovedPath || gotMoved.RelPath != "Artist/Album/02-reattached.flac" {
		t.Fatalf("expected moved item reattached, got %+v", gotMoved)
	}
	pinMoved, _, _ := pinStore.GetPin(ctx, OfflineScopeAlbum, "alb-rec", "tk-moved")
	if pinMoved.LocalPath != newMovedPath || pinMoved.RelPath != "Artist/Album/02-reattached.flac" || pinMoved.LibraryState != "present" {
		t.Fatalf("expected offline_pins updated on reattach, got %+v", pinMoved)
	}

	// Verify missing item row is NOT deleted and offline_pins is marked missing.
	gotMissing, found, _ := store.GetItem(ctx, cMissing)
	if !found || gotMissing.State != MirrorStateMissing {
		t.Fatalf("expected missing row preserved with state=missing, got=%+v found=%v", gotMissing, found)
	}
	pinMissing, _, _ := pinStore.GetPin(ctx, OfflineScopeAlbum, "alb-rec", "tk-missing")
	if pinMissing.LibraryState != "missing" {
		t.Fatalf("expected missing offline_pin library_state=missing, got %+v", pinMissing)
	}

	// Verify corrupt item is marked corrupt.
	gotCorrupt, _, _ := store.GetItem(ctx, cCorrupt)
	if gotCorrupt.State != MirrorStateCorrupt {
		t.Fatalf("expected corrupt state, got %+v", gotCorrupt)
	}

	// Phase 2: online daemon sync renames itValid and reports cMoved daemon-missing WITHOUT deleting local copy.
	resolver := &mockMirrorOnlineResolver{
		items: map[string]*OfflineLibraryItem{
			cValid: {
				ContentID: cValid,
				RelPath:   "Renamed Artist/Renamed Album/01 - Valid.flac",
				State:     "present",
			},
			cMoved: {
				ContentID: cMoved,
				State:     "missing",
			},
		},
	}
	onRes, err := mgr.Reconcile(ctx, MirrorReconcileOptions{
		MirrorDir:    mirrorRoot,
		Resolver:     resolver,
		OfflineStore: pinStore,
	})
	if err != nil {
		t.Fatalf("online Reconcile: %v", err)
	}
	if onRes.RenamedFromDaemon != 1 || onRes.DaemonMissingCount != 1 || onRes.DaemonMissing[0] != cMoved {
		t.Fatalf("unexpected online Reconcile result: %+v", onRes)
	}

	wantRenamedPath := filepath.Join(mirrorRoot, "Renamed Artist", "Renamed Album", "01 - Valid.flac")
	if _, err := os.Stat(wantRenamedPath); err != nil {
		t.Fatalf("expected renamed mirror file at %q: %v", wantRenamedPath, err)
	}
	if _, err := os.Stat(itValid.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected old path %q moved away", itValid.LocalPath)
	}
	pinValid, _, _ := pinStore.GetPin(ctx, OfflineScopeAlbum, "alb-rec", "tk-valid")
	if pinValid.LocalPath != wantRenamedPath || pinValid.RelPath != "Renamed Artist/Renamed Album/01 - Valid.flac" {
		t.Fatalf("expected offline_pins updated after daemon rename, got %+v", pinValid)
	}
	// Crucial: cMoved was reported DaemonMissing, but local copy MUST NOT be deleted!
	if _, err := os.Stat(newMovedPath); err != nil {
		t.Fatalf("local mirror file for daemon-missing item must NEVER be deleted: %v", err)
	}
}

type mockRemoteMirrorPinner struct {
	mu           sync.Mutex
	pinCalls     int
	unpinCalls   int
	unpinnedIDs  []string
	remoteDaemon bool
	canonicalDir string
	itemsByKey   map[string]*OfflineLibraryItem
}

func (p *mockRemoteMirrorPinner) PinOfflineTrack(_ context.Context, spec OfflineTrackSpec, _ OfflineResolvedSource, _, _, _ string) (*OfflineLibraryItem, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pinCalls++
	if it, ok := p.itemsByKey[spec.RecordingMBID]; ok {
		copyIt := *it
		copyIt.PinID = fmt.Sprintf("dp-%d", p.pinCalls)
		return &copyIt, nil
	}
	return nil, ErrOfflineLibraryUnavailable
}

func (p *mockRemoteMirrorPinner) UnpinOfflineTracks(_ context.Context, pinIDs, _ []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unpinCalls++
	p.unpinnedIDs = append(p.unpinnedIDs, pinIDs...)
	return nil
}

func (p *mockRemoteMirrorPinner) ResolveOfflineLibraryItem(context.Context, string) (*OfflineLibraryItem, error) {
	return nil, ErrOfflineLibraryUnavailable
}

func TestOfflinePinManagerRemoteMirrorAndColocatedIsolation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. Remote-daemon mirror mode: does not pre-create legacy OfflineDir, pins via remote daemon +
	//    materializes into Artist/Album/Track mirror, dedupes across scopes, and cleans up on Unpin.
	db := openMirrorTestDB(t)
	pinStore := NewOfflinePinStore(db)
	mirrorStore := NewMirrorStore(db)

	payload := []byte("remote-daemon-flac-payload-0123456789")
	cid := sha256ID(payload)

	// Simulate a non-loopback remote daemon HTTP origin trusted via WithTrustedOrigins.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	remoteOrigin := srv.URL
	// Rewrite 127.0.0.1 -> localhost? Even better: test trusted origins directly with srv.URL
	// and also verify untrusted URL rejection!
	legacyOfflineDir := filepath.Join(tmp, "legacy-offline-never-created")
	mirrorDir := filepath.Join(tmp, "library-mirror")

	remotePinner := &mockRemoteMirrorPinner{
		remoteDaemon: true,
		itemsByKey: map[string]*OfflineLibraryItem{
			"rec-r1": {
				ContentID:    cid,
				RelPath:      "Boards of Canada/Geogaddi/01 - Ready Lets Go.flac",
				SizeBytes:    int64(len(payload)),
				State:        "present",
				RemoteDaemon: true,
			},
		},
	}

	mirrorMgr := NewMirrorManager(mirrorStore, mirrorDir, true, 10<<20).
		WithRemoteMode(func() bool { return true }).
		WithTrustedOrigins(func() []string { return []string{remoteOrigin} })

	mgr := NewOfflinePinManager(pinStore, legacyOfflineDir, &mockOfflineResolver{
		sources: map[string]*OfflineResolvedSource{
			"rec-r1": {
				Tier:      2,
				GroupID:   "grp-1",
				StreamURL: srv.URL + "/stream/r1",
				FileName:  "01.flac",
				SizeBytes: uint64(len(payload)),
			},
		},
	}, nil, nil).
		WithLibraryPinner(remotePinner).
		WithMirror(mirrorMgr)

	spec := OfflineTrackSpec{
		TrackKey:      "rec-r1",
		RecordingMBID: "rec-r1",
		Title:         "Ready Lets Go",
		ArtistName:    "Boards of Canada",
		AlbumTitle:    "Geogaddi",
	}

	resAlb, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "alb-geo", []OfflinePinItem{{Spec: spec}}, OfflinePinOptions{
		ExpectedTotalTracks: 1,
		PinKind:             PinKindDeliberate,
	})
	if err != nil {
		t.Fatalf("remote PinItemsWithOptions album: %v", err)
	}
	if resAlb.PinnedCount != 1 || len(resAlb.Pins) != 1 {
		t.Fatalf("unexpected album pin result: %+v", resAlb)
	}
	// Legacy offline dir MUST NOT be created in remote mirror mode!
	if _, statErr := os.Stat(legacyOfflineDir); !os.IsNotExist(statErr) {
		t.Fatalf("legacy OfflineDir %q must not be created in remote mirror mode", legacyOfflineDir)
	}

	wantMirrorPath := filepath.Join(mirrorDir, "Boards of Canada", "Geogaddi", "01 - Ready Lets Go.flac")
	if resAlb.Pins[0].LocalPath != wantMirrorPath {
		t.Fatalf("pin LocalPath = %q, want %q", resAlb.Pins[0].LocalPath, wantMirrorPath)
	}
	if filepath.Clean(resAlb.Pins[0].RootPath) != filepath.Clean(mirrorDir) {
		t.Fatalf("pin RootPath = %q, want %q", resAlb.Pins[0].RootPath, mirrorDir)
	}
	if resAlb.Pins[0].ContentID != cid || resAlb.Pins[0].DaemonPinID != "dp-1" || resAlb.Pins[0].LibraryState != "present" {
		t.Fatalf("unexpected remote pin metadata: %+v", resAlb.Pins[0])
	}

	// Pin same track under a playlist scope -> deduplicates without extra download.
	resPl, err := mgr.PinItemsWithOptions(ctx, OfflineScopePlaylist, "pl-chill", []OfflinePinItem{{Spec: spec}}, OfflinePinOptions{
		ExpectedTotalTracks: 1,
		PinKind:             PinKindDeliberate,
	})
	if err != nil || resPl.PinnedCount != 1 {
		t.Fatalf("remote PinItemsWithOptions playlist: %+v err=%v", resPl, err)
	}

	// Unpin album -> file stays because playlist still references it.
	unpinAlb, err := mgr.Unpin(ctx, "", OfflineScopeAlbum, "alb-geo", "")
	if err != nil || unpinAlb.RemovedPins != 1 || unpinAlb.RemovedFiles != 0 {
		t.Fatalf("unpin album: %+v err=%v", unpinAlb, err)
	}
	if _, err := os.Stat(wantMirrorPath); err != nil {
		t.Fatalf("mirror file must survive while playlist ref remains: %v", err)
	}

	// Unpin playlist -> removes file and cleans up daemon pin.
	unpinPl, err := mgr.Unpin(ctx, "", OfflineScopePlaylist, "pl-chill", "")
	if err != nil || unpinPl.RemovedPins != 1 || unpinPl.RemovedFiles != 1 || unpinPl.ReclaimedBytes != int64(len(payload)) {
		t.Fatalf("unpin playlist: %+v err=%v", unpinPl, err)
	}
	if _, err := os.Stat(wantMirrorPath); !os.IsNotExist(err) {
		t.Fatalf("mirror file should be removed after last scope unpinned")
	}
	if remotePinner.unpinCalls != 2 {
		t.Fatalf("expected 2 daemon unpin calls, got %d", remotePinner.unpinCalls)
	}

	// 2. Co-located mode (IsRemoteMode() == false): zero-copy path returns daemon AbsPath
	//    and NEVER creates mirrorDir or mirror items.
	colocatedMirrorDir := filepath.Join(tmp, "colocated-mirror-unused")
	colocatedCanonical := filepath.Join(tmp, "daemon-library", "Artist", "Album", "01.flac")
	if err := os.MkdirAll(filepath.Dir(colocatedCanonical), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(colocatedCanonical, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	colocatedMirror := NewMirrorManager(mirrorStore, colocatedMirrorDir, true, 10<<20).
		WithRemoteMode(func() bool { return false })
	colocatedPinner := &mockRemoteMirrorPinner{
		itemsByKey: map[string]*OfflineLibraryItem{
			"rec-local": {
				ContentID:    cid,
				AbsPath:      colocatedCanonical,
				RelPath:      "Artist/Album/01.flac",
				SizeBytes:    int64(len(payload)),
				State:        "present",
				RemoteDaemon: false,
			},
		},
	}
	colocatedMgr := NewOfflinePinManager(pinStore, filepath.Join(tmp, "colocated-offline"), &mockOfflineResolver{
		sources: map[string]*OfflineResolvedSource{
			"rec-local": {Tier: 1, GroupID: "grp-local", SizeBytes: uint64(len(payload))},
		},
	}, nil, nil).
		WithLibraryPinner(colocatedPinner).
		WithMirror(colocatedMirror)

	colRes, err := colocatedMgr.PinTracks(ctx, OfflineScopeTrack, "tk-local", []OfflineTrackSpec{{
		TrackKey: "tk-local", RecordingMBID: "rec-local", Title: "Local", ArtistName: "Artist",
	}})
	if err != nil || colRes.PinnedCount != 1 {
		t.Fatalf("colocated PinTracks: %+v err=%v", colRes, err)
	}
	if colRes.Pins[0].LocalPath != colocatedCanonical {
		t.Fatalf("colocated LocalPath = %q, want %q", colRes.Pins[0].LocalPath, colocatedCanonical)
	}
	if _, statErr := os.Stat(colocatedMirrorDir); !os.IsNotExist(statErr) {
		t.Fatalf("colocated mode must NEVER create MirrorDir %q", colocatedMirrorDir)
	}
	if items, _ := mirrorStore.ListItems(ctx, "", ""); len(items) != 0 {
		t.Fatalf("colocated mode must NEVER populate library_mirror_items, got %+v", items)
	}
}

func TestMirrorUntrustedRemoteURLFailsClosedWithoutLegacyFallback(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db := openMirrorTestDB(t)
	pinStore := NewOfflinePinStore(db)
	mirrorStore := NewMirrorStore(db)

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("evil"))
	}))
	defer extSrv.Close()
	// Replace loopback host with a non-loopback host in URL string so IsTrustedStreamURL rejects it.
	untrustedURL := strings.Replace(extSrv.URL, "127.0.0.1", "evil.invalid", 1)

	legacyDir := filepath.Join(tmp, "legacy-offline")
	mirrorDir := filepath.Join(tmp, "mirror")
	mirrorMgr := NewMirrorManager(mirrorStore, mirrorDir, true, 10<<20).
		WithRemoteMode(func() bool { return true }).
		WithTrustedOrigins(func() []string { return []string{"http://trusted-daemon.local:17420"} })

	mgr := NewOfflinePinManager(pinStore, legacyDir, &mockOfflineResolver{
		sources: map[string]*OfflineResolvedSource{
			"rec-bad": {Tier: 2, StreamURL: untrustedURL, FileName: "bad.flac", SizeBytes: 4},
		},
	}, nil, nil).WithMirror(mirrorMgr)

	res, err := mgr.PinTracks(ctx, OfflineScopeTrack, "tk-bad", []OfflineTrackSpec{{
		TrackKey: "tk-bad", RecordingMBID: "rec-bad", Title: "Bad", ArtistName: "Artist",
	}})
	if err != nil {
		t.Fatalf("PinTracks returned unexpected error: %v", err)
	}
	if res.ErrorCount != 1 || res.PinnedCount != 0 {
		t.Fatalf("expected 1 error and 0 pinned, got %+v", res)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].ErrorCode != "unsafe_url" {
		t.Fatalf("expected unsafe_url error code, got %+v", res.Tracks)
	}
	if _, statErr := os.Stat(legacyDir); !os.IsNotExist(statErr) {
		t.Fatalf("legacy dir %q must not be created when remote mirror fails", legacyDir)
	}
}

// Keep strconv used if needed for future range tests; verify Touch / TouchByPath determinism.
func TestMirrorStoreTouchDeterminismAndDisabledMirror(t *testing.T) {
	ctx := context.Background()
	db := openMirrorTestDB(t)
	store := NewMirrorStore(db)
	mirrorRoot := filepath.Join(t.TempDir(), "mirror")

	fixed := time.Unix(1700000000, 0).UTC()
	store.WithClock(func() time.Time { return fixed })

	p1 := filepath.Join(mirrorRoot, "A", "Alb", "1.flac")
	p2 := filepath.Join(mirrorRoot, "A", "Alb", "2.flac")
	c1 := sha256ID([]byte("one"))
	c2 := sha256ID([]byte("two"))

	if _, err := store.UpsertItemAndRef(ctx, MirrorItem{
		ContentID: c1, RelPath: "A/Alb/1.flac", MirrorRoot: mirrorRoot, LocalPath: p1,
		SizeBytes: 3, PinKind: PinKindAutoCache,
	}, MirrorRef{ScopeType: OfflineScopeTrack, ScopeID: "1", TrackKey: "1", PinKind: PinKindAutoCache}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertItemAndRef(ctx, MirrorItem{
		ContentID: c2, RelPath: "A/Alb/2.flac", MirrorRoot: mirrorRoot, LocalPath: p2,
		SizeBytes: 3, PinKind: PinKindAutoCache,
	}, MirrorRef{ScopeType: OfflineScopeTrack, ScopeID: "2", TrackKey: "2", PinKind: PinKindAutoCache}); err != nil {
		t.Fatal(err)
	}

	// Touch c1 via TouchByPath -> c2 becomes oldest LRU!
	if err := store.TouchByPath(ctx, p1); err != nil {
		t.Fatal(err)
	}
	lru, err := store.ListEvictableLRU(ctx)
	if err != nil || len(lru) != 2 {
		t.Fatalf("ListEvictableLRU: %+v err=%v", lru, err)
	}
	if lru[0].ContentID != c2 || lru[1].ContentID != c1 {
		t.Fatalf("unexpected LRU order after TouchByPath: [%s, %s], want [%s, %s]",
			lru[0].ContentID, lru[1].ContentID, c2, c1)
	}

	// Disabled mirror rejects Materialize with ErrMirrorDisabled without creating mirrorRoot.
	mgr := NewMirrorManager(store, mirrorRoot, false, 10<<20)
	if _, _, err := mgr.Materialize(ctx, MirrorMaterializeRequest{
		ContentID: c1, RelPath: "A/Alb/1.flac", StreamURL: "file://" + filepath.ToSlash(p1),
	}); !errors.Is(err, ErrMirrorDisabled) {
		t.Fatalf("expected ErrMirrorDisabled, got %v", err)
	}
	if _, statErr := os.Stat(mirrorRoot); !os.IsNotExist(statErr) {
		t.Fatalf("disabled mirror must not create %q", mirrorRoot)
	}
}
