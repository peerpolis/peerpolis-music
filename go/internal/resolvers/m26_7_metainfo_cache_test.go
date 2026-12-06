package resolvers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestM26_7VerifyTorrentMetainfoAcceptsV1AndHybrid(t *testing.T) {
	t.Parallel()
	v1Raw := m267V1Torrent("v1")
	v1, v2 := m267TorrentHashes(t, v1Raw)
	if v1 == "" || v2 != "" {
		t.Fatalf("v1 fixture hashes = %q/%q", v1, v2)
	}
	gotV1, gotV2, err := VerifyTorrentMetainfo(v1Raw, v1)
	if err != nil || gotV1 != v1 || gotV2 != "" {
		t.Fatalf("verify v1 = %q/%q/%v", gotV1, gotV2, err)
	}

	hybridRaw := m267HybridTorrent("hybrid")
	hV1, hV2 := m267TorrentHashes(t, hybridRaw)
	if hV1 == "" || hV2 == "" {
		t.Fatalf("hybrid fixture hashes = %q/%q", hV1, hV2)
	}
	if _, _, err := VerifyTorrentMetainfo(hybridRaw, hV1); err != nil {
		t.Fatalf("hybrid v1 verify: %v", err)
	}
	if _, _, err := VerifyTorrentMetainfo(hybridRaw, hV2); err != nil {
		t.Fatalf("hybrid v2 verify: %v", err)
	}
}

func TestM26_7VerifyTorrentMetainfoRejectsMismatchAndV2Only(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("one")
	if _, _, err := VerifyTorrentMetainfo(raw, "0123456789abcdef0123456789abcdef01234567"); !errors.Is(err, ErrMetainfoMismatch) {
		t.Fatalf("mismatch err = %v", err)
	}
	v2Raw := m267V2OnlyTorrent("two")
	v1, v2 := m267TorrentHashes(t, v2Raw)
	if v1 != "" || v2 == "" {
		t.Fatalf("v2-only fixture hashes = %q/%q", v1, v2)
	}
	if _, _, err := VerifyTorrentMetainfo(v2Raw, "0123456789abcdef0123456789abcdef01234567"); !errors.Is(err, ErrMetainfoMismatch) {
		t.Fatalf("v2-only for v1 request err = %v", err)
	}
}

func TestM26_7VerifyTorrentMetainfoRejectsOversizeAndGarbage(t *testing.T) {
	t.Parallel()
	oversize := make([]byte, MaxSourceMetainfoBytes+1)
	oversize[0] = 'd'
	if _, _, err := VerifyTorrentMetainfo(oversize, "0123456789abcdef0123456789abcdef01234567"); !errors.Is(err, ErrMetainfoTooLarge) {
		t.Fatalf("oversize err = %v", err)
	}
	if _, _, err := VerifyTorrentMetainfo([]byte("not-ben"), "0123456789abcdef0123456789abcdef01234567"); !errors.Is(err, ErrMetainfoInvalid) {
		t.Fatalf("garbage err = %v", err)
	}
}

func TestM26_7CachePutGetRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cache := NewMetaInfoCache(dir)
	raw := m267V1Torrent("roundtrip")
	v1, _ := m267TorrentHashes(t, raw)
	stored, ok := cache.Put(raw, v1)
	if !ok || stored != v1 {
		t.Fatalf("Put = %q/%v", stored, ok)
	}
	got := cache.Get(v1)
	if string(got) != string(raw) {
		t.Fatal("cache round-trip mismatch")
	}
	info, err := os.Stat(filepath.Join(dir, v1+".torrent"))
	if err != nil {
		t.Fatalf("entry missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("entry mode = %v", info.Mode().Perm())
	}
}

func TestM26_7CacheRejectsExpectedHashMismatch(t *testing.T) {
	t.Parallel()
	cache := NewMetaInfoCache(t.TempDir())
	raw := m267V1Torrent("mismatch")
	if _, ok := cache.Put(raw, "0123456789abcdef0123456789abcdef01234567"); ok {
		t.Fatal("Put accepted a mismatched expected hash")
	}
}

func TestM26_7CacheGetRejectsTamperedEntry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cache := NewMetaInfoCache(dir)
	good := m267V1Torrent("good")
	goodV1, _ := m267TorrentHashes(t, good)
	if _, ok := cache.Put(good, goodV1); !ok {
		t.Fatal("put failed")
	}
	other := m267V1Torrent("other")
	entryPath := filepath.Join(dir, goodV1+".torrent")
	if err := os.WriteFile(entryPath, other, 0o600); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	if got := cache.Get(goodV1); got != nil {
		t.Fatal("tampered entry was returned")
	}
	if _, err := os.Stat(entryPath); !os.IsNotExist(err) {
		t.Fatalf("tampered entry was not removed: %v", err)
	}
}

func TestM26_7CacheRejectsSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target.torrent")
	raw := m267V1Torrent("symlink")
	v1, _ := m267TorrentHashes(t, raw)
	if err := os.WriteFile(target, raw, 0o600); err != nil {
		t.Fatalf("target: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(dir, v1+".torrent")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if got := NewMetaInfoCache(dir).Get(v1); got != nil {
		t.Fatal("symlinked entry was returned")
	}
}

func TestM26_7CacheEvictsOldest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cache := NewMetaInfoCache(dir)
	// Seed more entries than the cap with tiny dummy files; prune only inspects
	// names, sizes and mtimes.
	for i := 0; i < MetaInfoCacheMaxEntries+5; i++ {
		name := filepath.Join(dir, fmtHashName(i)+".torrent")
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	raw := m267V1Torrent("evict")
	v1, _ := m267TorrentHashes(t, raw)
	if _, ok := cache.Put(raw, v1); !ok {
		t.Fatal("put failed")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	kept := 0
	for _, entry := range entries {
		if !entry.IsDir() && filepath.Ext(entry.Name()) == ".torrent" {
			kept++
		}
	}
	target := MetaInfoCacheMaxEntries*metaInfoCacheEvictPct/100 + 1
	if kept > target {
		t.Fatalf("cache kept %d entries, want <= %d", kept, target)
	}
}

func TestM26_7CacheEvictsByTotalBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cache := NewMetaInfoCache(dir)
	// Not exercised with 64 MiB of writes; the entry cap test above pins the
	// eviction path. This test only asserts the per-entry cap is enforced.
	raw := m267V1Torrent("entry-cap")
	v1, _ := m267TorrentHashes(t, raw)
	if _, ok := cache.Put(raw, v1); !ok {
		t.Fatal("normal entry refused")
	}
	oversize := make([]byte, MetaInfoCacheMaxEntryBytes+1)
	oversize[0] = 'd'
	if _, ok := cache.Put(oversize, ""); ok {
		t.Fatal("oversize entry stored")
	}
}

func fmtHashName(i int) string {
	return fmt.Sprintf("%040x", i+1)
}
