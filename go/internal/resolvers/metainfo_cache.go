package resolvers

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Client-local, content-addressed metainfo cache (UI M26.7).
//
// A .torrent is immutable for a given info hash, so entries never expire: a
// verified blob can be replayed for free. The cache is bounded by entry count
// and total bytes and evicts the oldest entries (directory mtime order) on
// write. It stores public torrent metadata only; paths and hashes are never
// exposed in DTOs or logs.
const (
	MetaInfoCacheMaxEntries    = 1024
	MetaInfoCacheMaxBytes      = 64 << 20
	MetaInfoCacheMaxEntryBytes = MaxSourceMetainfoBytes

	metaInfoCacheDirMode  = 0o700
	metaInfoCacheFileMode = 0o600
	metaInfoCacheEvictPct = 90
)

// MetaInfoCache is a hash-named .torrent store under one directory.
type MetaInfoCache struct {
	mu  sync.Mutex
	dir string
}

// NewMetaInfoCache creates a cache rooted at dir (created lazily).
func NewMetaInfoCache(dir string) *MetaInfoCache {
	return &MetaInfoCache{dir: strings.TrimSpace(dir)}
}

// Dir reports the configured cache root (may be empty when disabled).
func (c *MetaInfoCache) Dir() string {
	if c == nil {
		return ""
	}
	return c.dir
}

// Put verifies raw against expectedV1 (when non-empty) and stores it under its
// v1 info hash. It refuses v2-only torrents because this client can only serve
// v1 source fills. Returns the stored v1 hash and ok.
func (c *MetaInfoCache) Put(raw []byte, expectedV1 string) (string, bool) {
	if c == nil || c.dir == "" || len(raw) == 0 || len(raw) > MetaInfoCacheMaxEntryBytes {
		return "", false
	}
	expected := normalizeInfoHash(expectedV1)
	v1, _, err := torrentInfoHashes(raw)
	if err != nil || v1 == "" {
		return "", false
	}
	if expected != "" && !strings.EqualFold(expected, v1) {
		return "", false
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(c.dir, metaInfoCacheDirMode); err != nil {
		return "", false
	}
	tmp, err := os.CreateTemp(c.dir, ".tmp-*")
	if err != nil {
		return "", false
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(metaInfoCacheFileMode); err != nil {
		cleanup()
		return "", false
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return "", false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", false
	}
	if err := os.Rename(tmpName, c.entryPathLocked(v1)); err != nil {
		_ = os.Remove(tmpName)
		return "", false
	}
	c.pruneLocked()
	return v1, true
}

// Get returns verified metainfo bytes for infoHash, or nil. Corrupt, tampered,
// oversized or symlinked entries are removed and treated as a miss.
func (c *MetaInfoCache) Get(infoHash string) []byte {
	if c == nil || c.dir == "" {
		return nil
	}
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	filePath := c.entryPathLocked(hash)
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MetaInfoCacheMaxEntryBytes {
		return nil
	}
	raw, err := os.ReadFile(filePath)
	if err != nil || len(raw) == 0 || len(raw) > MetaInfoCacheMaxEntryBytes {
		_ = os.Remove(filePath)
		return nil
	}
	if _, _, verr := VerifyTorrentMetainfo(raw, hash); verr != nil {
		_ = os.Remove(filePath)
		return nil
	}
	return raw
}

// Remove deletes one entry (used by tests and corrupt-entry cleanup).
func (c *MetaInfoCache) Remove(infoHash string) {
	if c == nil || c.dir == "" {
		return
	}
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = os.Remove(c.entryPathLocked(hash))
}

func (c *MetaInfoCache) entryPathLocked(hash string) string {
	return filepath.Join(c.dir, hash+".torrent")
}

type metaInfoCacheEntry struct {
	path    string
	size    int64
	modTime time.Time
}

// pruneLocked enforces both caps, evicting oldest entries until at most 90 % of
// each cap remains. It is called only on write and tolerated to be O(n).
func (c *MetaInfoCache) pruneLocked() {
	dirEntries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	entries := make([]metaInfoCacheEntry, 0, len(dirEntries))
	var total int64
	for _, entry := range dirEntries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".torrent") {
			if strings.HasPrefix(name, ".tmp-") {
				if info, ierr := entry.Info(); ierr == nil && time.Since(info.ModTime()) > time.Hour {
					_ = os.Remove(filepath.Join(c.dir, name))
				}
			}
			continue
		}
		info, ierr := entry.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		entries = append(entries, metaInfoCacheEntry{
			path:    filepath.Join(c.dir, name),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		total += info.Size()
	}
	if len(entries) <= MetaInfoCacheMaxEntries && total <= MetaInfoCacheMaxBytes {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})
	targetEntries := MetaInfoCacheMaxEntries * metaInfoCacheEvictPct / 100
	targetBytes := int64(MetaInfoCacheMaxBytes) * metaInfoCacheEvictPct / 100
	remaining := len(entries)
	for _, entry := range entries {
		if remaining <= targetEntries && total <= targetBytes {
			break
		}
		if err := os.Remove(entry.path); err != nil {
			continue
		}
		total -= entry.size
		remaining--
	}
}
