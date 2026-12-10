package resolvers

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 60.1: bounded, crash-safe, file-backed cache for album BEP 9
// inspection results. The in-memory map only lives for 10 minutes; this store
// keeps the file list of already-inspected releases across client restarts so
// the first "Choose Source" does not pay cold metadata probing again.
//
// Stored data is inspection metadata only: infohash, torrent name, counts and
// file index/path/size. Magnets, tracker URLs, media bytes and tokens are never
// written. Every failure is a cache miss, never a resolve failure.
const (
	// InspectCacheFormatVersion is bumped whenever the JSON shape or semantics
	// change; an older/newer file is discarded and rebuilt.
	InspectCacheFormatVersion = 1

	inspectCacheFileName     = "inspect-v1.json"
	inspectCacheDirMode      = 0o700
	inspectCacheFileMode     = 0o600
	inspectCacheTempMaxAge   = time.Hour
	inspectCachePrunePercent = 90
)

// InspectCacheFile is one serializable torrent file entry.
type InspectCacheFile struct {
	Index     int32  `json:"index"`
	Path      string `json:"path"`
	SizeBytes uint64 `json:"size_bytes,omitempty"`
}

// InspectCacheEntry is one cached inspection result.
type InspectCacheEntry struct {
	InfoHash       string
	TorrentName    string
	TotalFileCount int
	AudioFileCount int
	Files          []InspectCacheFile
	InspectedAt    time.Time
}

// InspectCachePutResult explains what happened to one Put.
type InspectCachePutResult int

const (
	InspectCacheStored InspectCachePutResult = iota
	InspectCacheDisabled
	InspectCacheInvalid
	InspectCacheOversize
	InspectCacheWriteFailed
)

// InspectCacheStats is the client telemetry projection of the cache and the
// resolver counters that feed it. It is additive JSON under
// transfers.summary.inspect_cache.
type InspectCacheStats struct {
	Enabled          bool   `json:"enabled"`
	Entries          int    `json:"entries"`
	Bytes            int64  `json:"bytes"`
	Evicted          uint64 `json:"evicted"`
	SkippedOversize  uint64 `json:"skipped_oversize"`
	ColdInspections  uint64 `json:"cold_inspections"`
	CacheHits        uint64 `json:"cache_hits"`
	PersistentHits   uint64 `json:"persistent_hits"`
	OverBudget       uint64 `json:"over_budget"`
	SkippedForBudget uint64 `json:"skipped_for_budget"`
}

type inspectCacheRecord struct {
	InfoHash          string             `json:"info_hash"`
	TorrentName       string             `json:"torrent_name,omitempty"`
	TotalFileCount    int                `json:"total_file_count,omitempty"`
	AudioFileCount    int                `json:"audio_file_count,omitempty"`
	InspectedAtUnixMS int64              `json:"inspected_at_unix_ms"`
	Files             []InspectCacheFile `json:"files"`
}

type inspectCacheEnvelope struct {
	Version        int                  `json:"version"`
	DaemonIdentity string               `json:"daemon_identity"`
	SavedAtUnixMS  int64                `json:"saved_at_unix_ms"`
	Entries        []inspectCacheRecord `json:"entries"`
}

// InspectCache is a single JSON file under the client cache directory.
type InspectCache struct {
	mu sync.Mutex

	dir      string
	now      func() time.Time
	identity func() string

	maxEntries    int
	maxBytes      int64
	maxEntryBytes int64
	maxFiles      int
	ttl           time.Duration

	loaded        bool
	boundIdentity string
	entries       map[string]inspectCacheRecord
	bytes         int64
	evicted       uint64
	skippedOvers  uint64
}

// NewInspectCache creates a file cache rooted at dir. identity is evaluated
// lazily; it must return a stable string for the current daemon instance
// (version plus node/user id) or "local" when no daemon is connected.
func NewInspectCache(dir string, identity func() string) *InspectCache {
	return &InspectCache{
		dir:           strings.TrimSpace(dir),
		now:           func() time.Time { return time.Now().UTC() },
		identity:      identity,
		maxEntries:    config.DefaultAlbumInspectCacheMaxEntries,
		maxBytes:      config.DefaultAlbumInspectCacheMaxBytes,
		maxEntryBytes: config.DefaultAlbumInspectCacheMaxEntryBytes,
		maxFiles:      config.DefaultAlbumInspectCacheMaxFiles,
		ttl:           config.DefaultAlbumInspectCacheTTL,
		entries:       map[string]inspectCacheRecord{},
	}
}

// WithClock injects the clock (tests).
func (c *InspectCache) WithClock(fn func() time.Time) *InspectCache {
	if c != nil && fn != nil {
		c.now = fn
	}
	return c
}

// WithLimits overrides the policy caps (tests). Values <= 0 keep the default.
func (c *InspectCache) WithLimits(maxEntries int, maxBytes, maxEntryBytes int64, maxFiles int, ttl time.Duration) *InspectCache {
	if c == nil {
		return c
	}
	if maxEntries > 0 {
		c.maxEntries = maxEntries
	}
	if maxBytes > 0 {
		c.maxBytes = maxBytes
	}
	if maxEntryBytes > 0 {
		c.maxEntryBytes = maxEntryBytes
	}
	if c.maxEntryBytes > c.maxBytes {
		c.maxEntryBytes = c.maxBytes
	}
	if maxFiles > 0 {
		c.maxFiles = maxFiles
	}
	if ttl > 0 {
		c.ttl = ttl
	}
	return c
}

// Dir reports the configured directory ("" when disabled).
func (c *InspectCache) Dir() string {
	if c == nil {
		return ""
	}
	return c.dir
}

// Enabled reports whether a directory was configured.
func (c *InspectCache) Enabled() bool {
	return c != nil && c.dir != ""
}

// Get returns one cached inspection. A miss, expired entry, disabled cache or
// unreadable file all return (zero, false).
func (c *InspectCache) Get(infoHash string) (InspectCacheEntry, bool) {
	if c == nil || c.dir == "" {
		return InspectCacheEntry{}, false
	}
	hash := normalizeInfoHash(infoHash)
	if !isValidInfoHash(hash) {
		return InspectCacheEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ensureLoadedLocked() {
		return InspectCacheEntry{}, false
	}
	rec, ok := c.entries[hash]
	if !ok {
		return InspectCacheEntry{}, false
	}
	inspectedAt := time.UnixMilli(rec.InspectedAtUnixMS)
	if c.ttl > 0 && c.now().Sub(inspectedAt) > c.ttl {
		delete(c.entries, hash)
		c.evicted++
		return InspectCacheEntry{}, false
	}
	return rec.toEntry(), true
}

// Put stores one inspection. It is write-through and returns a stable result;
// an oversize entry stays in memory (the caller keeps using it) but is not
// persisted.
func (c *InspectCache) Put(entry InspectCacheEntry) InspectCachePutResult {
	if c == nil || c.dir == "" {
		return InspectCacheDisabled
	}
	hash := normalizeInfoHash(entry.InfoHash)
	if !isValidInfoHash(hash) || len(entry.Files) == 0 || len(entry.Files) > c.maxFiles {
		return InspectCacheInvalid
	}
	now := c.now()
	inspectedAt := entry.InspectedAt
	if inspectedAt.IsZero() || inspectedAt.After(now) {
		inspectedAt = now
	}
	rec := inspectCacheRecord{
		InfoHash:          hash,
		TorrentName:       strings.TrimSpace(entry.TorrentName),
		TotalFileCount:    entry.TotalFileCount,
		AudioFileCount:    entry.AudioFileCount,
		InspectedAtUnixMS: inspectedAt.UnixMilli(),
		Files:             append([]InspectCacheFile(nil), entry.Files...),
	}
	rawEntry, err := json.Marshal(rec)
	if err != nil {
		return InspectCacheWriteFailed
	}
	if int64(len(rawEntry)) > c.maxEntryBytes {
		c.mu.Lock()
		c.skippedOvers++
		c.mu.Unlock()
		return InspectCacheOversize
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ensureLoadedLocked() {
		return InspectCacheDisabled
	}
	c.entries[hash] = rec
	return c.saveLocked(hash)
}

// Stats returns the cache population counters. It does not count resolver
// activity (see AlbumSourceResolver.InspectCacheStats).
func (c *InspectCache) Stats() InspectCacheStats {
	if c == nil {
		return InspectCacheStats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureLoadedLocked()
	return InspectCacheStats{
		Enabled:         c.dir != "",
		Entries:         len(c.entries),
		Bytes:           c.bytes,
		Evicted:         c.evicted,
		SkippedOversize: c.skippedOvers,
	}
}

// Clear removes the cache file and every in-memory entry.
func (c *InspectCache) Clear() error {
	if c == nil || c.dir == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]inspectCacheRecord{}
	c.bytes = 0
	c.loaded = true
	c.boundIdentity = c.identityLocked()
	return removeIfExists(c.entryPathLocked())
}

func (c *InspectCache) identityLocked() string {
	if c.identity == nil {
		return ""
	}
	return strings.TrimSpace(c.identity())
}

// ensureLoadedLocked binds the cache to the current daemon identity. It returns
// false when no identity is available yet (the caller treats it as a miss and
// retries on the next call).
func (c *InspectCache) ensureLoadedLocked() bool {
	identity := c.identityLocked()
	if identity == "" {
		return false
	}
	if c.loaded && c.boundIdentity == identity {
		return true
	}
	c.entries = map[string]inspectCacheRecord{}
	c.bytes = 0
	c.loaded = false
	c.boundIdentity = identity
	c.loadLocked(identity)
	c.loaded = true
	return true
}

func (c *InspectCache) loadLocked(identity string) {
	path := c.entryPathLocked()
	c.pruneTempsLocked()
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > c.maxBytes {
		_ = os.Remove(path)
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		_ = os.Remove(path)
		return
	}
	var env inspectCacheEnvelope
	if err := json.Unmarshal(raw, &env); err != nil ||
		env.Version != InspectCacheFormatVersion ||
		strings.TrimSpace(env.DaemonIdentity) != identity {
		_ = os.Remove(path)
		return
	}
	now := c.now()
	for _, rec := range env.Entries {
		if !c.validRecordLocked(rec, now) {
			c.evicted++
			continue
		}
		c.entries[rec.InfoHash] = rec
	}
	c.pruneCountLocked()
	if encoded, ok := c.encodeLocked(); ok {
		c.bytes = int64(len(encoded))
	} else {
		c.bytes = int64(len(raw))
	}
}

func (c *InspectCache) validRecordLocked(rec inspectCacheRecord, now time.Time) bool {
	if !isValidInfoHash(rec.InfoHash) {
		return false
	}
	if len(rec.Files) == 0 || len(rec.Files) > c.maxFiles {
		return false
	}
	if rec.InspectedAtUnixMS <= 0 {
		return false
	}
	inspectedAt := time.UnixMilli(rec.InspectedAtUnixMS)
	if inspectedAt.After(now) {
		return false
	}
	if c.ttl > 0 && now.Sub(inspectedAt) > c.ttl {
		return false
	}
	for _, file := range rec.Files {
		if strings.TrimSpace(file.Path) == "" {
			return false
		}
	}
	return true
}

func (c *InspectCache) pruneCountLocked() {
	for len(c.entries) > c.maxEntries {
		if !c.evictOldestLocked() {
			return
		}
	}
}

// saveLocked encodes and atomically replaces the cache file. It prunes TTL,
// count and byte caps first; the just-added hash is dropped only when it cannot
// fit even after evicting every other entry.
func (c *InspectCache) saveLocked(newHash string) InspectCachePutResult {
	c.evictExpiredLocked()
	for len(c.entries) > c.maxEntries {
		if !c.evictOldestLocked() {
			break
		}
	}
	raw, ok := c.encodeLocked()
	if !ok {
		return InspectCacheWriteFailed
	}
	// Keep a single large entry that is still under the hard caps; apply the
	// 90 % hysteresis only when eviction is actually possible.
	byteTarget := c.maxBytes
	countTarget := c.maxEntries
	if len(c.entries) > 1 && c.maxBytes >= 1<<20 {
		byteTarget = c.maxBytes * inspectCachePrunePercent / 100
		if byteTarget < 1 {
			byteTarget = 1
		}
	}
	if len(c.entries) > 1 && c.maxEntries >= 10 {
		countTarget = c.maxEntries * inspectCachePrunePercent / 100
		if countTarget < 1 {
			countTarget = 1
		}
	}
	for (int64(len(raw)) > byteTarget || len(c.entries) > countTarget) && len(c.entries) > 1 {
		removed := c.evictOldestLocked()
		if !removed {
			break
		}
		raw, ok = c.encodeLocked()
		if !ok {
			return InspectCacheWriteFailed
		}
	}
	result := InspectCacheStored
	if int64(len(raw)) > c.maxBytes {
		// The new entry alone (or the remaining set) cannot fit. Drop the new
		// entry so the cache remains valid and report oversize.
		if _, exists := c.entries[newHash]; exists {
			delete(c.entries, newHash)
			c.skippedOvers++
			result = InspectCacheOversize
		}
		raw, ok = c.encodeLocked()
		if !ok {
			return InspectCacheWriteFailed
		}
		if int64(len(raw)) > c.maxBytes {
			// A single residual entry from an older/larger policy cannot fit.
			// Reset to an empty valid cache rather than persist an oversized one.
			c.entries = map[string]inspectCacheRecord{}
			result = InspectCacheOversize
			raw, ok = c.encodeLocked()
			if !ok {
				return InspectCacheWriteFailed
			}
		}
	}
	if !c.writeLocked(raw) {
		return InspectCacheWriteFailed
	}
	c.bytes = int64(len(raw))
	return result
}

func (c *InspectCache) encodeLocked() ([]byte, bool) {
	hashes := make([]string, 0, len(c.entries))
	for hash := range c.entries {
		hashes = append(hashes, hash)
	}
	sort.Strings(hashes)
	records := make([]inspectCacheRecord, 0, len(hashes))
	for _, hash := range hashes {
		records = append(records, c.entries[hash])
	}
	env := inspectCacheEnvelope{
		Version:        InspectCacheFormatVersion,
		DaemonIdentity: c.boundIdentity,
		SavedAtUnixMS:  c.now().UnixMilli(),
		Entries:        records,
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, false
	}
	return raw, true
}

func (c *InspectCache) writeLocked(raw []byte) bool {
	if err := os.MkdirAll(c.dir, inspectCacheDirMode); err != nil {
		return false
	}
	tmp, err := os.CreateTemp(c.dir, ".tmp-*")
	if err != nil {
		return false
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(inspectCacheFileMode); err != nil {
		cleanup()
		return false
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return false
	}
	if err := os.Rename(tmpName, c.entryPathLocked()); err != nil {
		_ = os.Remove(tmpName)
		return false
	}
	return true
}

func (c *InspectCache) pruneTempsLocked() {
	dirEntries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".tmp-") {
			continue
		}
		if info, ierr := entry.Info(); ierr == nil && c.now().Sub(info.ModTime()) > inspectCacheTempMaxAge {
			_ = os.Remove(filepath.Join(c.dir, entry.Name()))
		}
	}
}

func (c *InspectCache) evictExpiredLocked() {
	if c.ttl <= 0 {
		return
	}
	now := c.now()
	for hash, rec := range c.entries {
		if now.Sub(time.UnixMilli(rec.InspectedAtUnixMS)) > c.ttl {
			delete(c.entries, hash)
			c.evicted++
		}
	}
}

func (c *InspectCache) evictOldestLocked() bool {
	var oldestHash string
	var oldest int64
	for hash, rec := range c.entries {
		if oldestHash == "" || rec.InspectedAtUnixMS < oldest ||
			(rec.InspectedAtUnixMS == oldest && hash < oldestHash) {
			oldestHash = hash
			oldest = rec.InspectedAtUnixMS
		}
	}
	if oldestHash == "" {
		return false
	}
	delete(c.entries, oldestHash)
	c.evicted++
	return true
}

func (c *InspectCache) entryPathLocked() string {
	return filepath.Join(c.dir, inspectCacheFileName)
}

func (r inspectCacheRecord) toEntry() InspectCacheEntry {
	files := append([]InspectCacheFile(nil), r.Files...)
	return InspectCacheEntry{
		InfoHash:       r.InfoHash,
		TorrentName:    r.TorrentName,
		TotalFileCount: r.TotalFileCount,
		AudioFileCount: r.AudioFileCount,
		Files:          files,
		InspectedAt:    time.UnixMilli(r.InspectedAtUnixMS),
	}
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", filepath.Base(path), err)
	}
	return nil
}

func inspectCacheFilesFromProto(files []*pbv1.ExternalTorrentFile) []InspectCacheFile {
	out := make([]InspectCacheFile, 0, len(files))
	for _, file := range files {
		if file == nil || strings.TrimSpace(file.GetPath()) == "" {
			continue
		}
		out = append(out, InspectCacheFile{
			Index:     file.GetFileIndex(),
			Path:      file.GetPath(),
			SizeBytes: file.GetSizeBytes(),
		})
	}
	return out
}

func inspectCacheFilesToProto(files []InspectCacheFile) []*pbv1.ExternalTorrentFile {
	out := make([]*pbv1.ExternalTorrentFile, 0, len(files))
	for _, file := range files {
		out = append(out, &pbv1.ExternalTorrentFile{
			FileIndex: file.Index,
			Path:      file.Path,
			SizeBytes: file.SizeBytes,
		})
	}
	return out
}
