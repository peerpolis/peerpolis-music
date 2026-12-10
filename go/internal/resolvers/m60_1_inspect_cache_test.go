package resolvers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 60.1: persisted album inspection cache.

type m601Bridge struct {
	mu    sync.Mutex
	calls int
	files []*pbv1.ExternalTorrentFile
	block bool
}

func (b *m601Bridge) SupportsExternalStreams() bool { return true }

func (b *m601Bridge) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.mu.Lock()
	b.calls++
	block := b.block
	files := append([]*pbv1.ExternalTorrentFile(nil), b.files...)
	b.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "M60.1 Album",
		Files:          files,
		TotalFileCount: uint32(len(files)),
		AudioFileCount: uint32(len(files)),
	}, nil
}

func (b *m601Bridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func (b *m601Bridge) callCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func m601Group(hash string) *albumGroup {
	return &albumGroup{
		key:     "external:hash:" + hash,
		plane:   "external",
		primary: StreamCandidate{InfoHash: hash, ReleaseTitle: "M60.1 Album", ProviderID: "m601", ProviderName: "M60.1"},
	}
}

func m601Files() []*pbv1.ExternalTorrentFile {
	return []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "01 M60.1 Track.flac", SizeBytes: 1000},
		{FileIndex: 1, Path: "02 M60.1 Track Two.flac", SizeBytes: 1000},
	}
}

func m601Resolver(bridge ExternalTorrentBridge, cache *InspectCache) *AlbumSourceResolver {
	sr := NewStreamResolver(nil, "lossless")
	sr.SetExternalBridge(bridge)
	return NewAlbumSourceResolver(sr).WithInspectCache(cache)
}

func m601Clock(at *time.Time) func() time.Time {
	return func() time.Time { return *at }
}

func TestM60_1MetainfoCachePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1_700_000_000, 0).UTC()
	identity := func() string { return "daemon-1" }
	first := &m601Bridge{files: m601Files()}
	cache1 := NewInspectCache(dir, identity).WithClock(m601Clock(&now))
	resolver1 := m601Resolver(first, cache1)

	hash := strings.Repeat("a", 40)
	ent1, err := resolver1.inspectGroup(context.Background(), m601Group(hash), time.Second)
	if err != nil {
		t.Fatalf("first inspect: %v", err)
	}
	if len(ent1.resp.GetFiles()) != 2 || first.callCount() != 1 {
		t.Fatalf("first inspect = files:%d bridge calls:%d", len(ent1.resp.GetFiles()), first.callCount())
	}
	stats1 := resolver1.InspectCacheStats()
	if stats1.ColdInspections != 1 || stats1.PersistentHits != 0 || stats1.Entries != 1 {
		t.Fatalf("first stats = %+v", stats1)
	}

	// Simulate a client restart: new resolver and new cache instance, same dir
	// and identity, with a bridge that must never be called.
	now = now.Add(time.Hour)
	second := &m601Bridge{}
	cache2 := NewInspectCache(dir, identity).WithClock(m601Clock(&now))
	resolver2 := m601Resolver(second, cache2)
	ent2, err := resolver2.inspectGroup(context.Background(), m601Group(hash), time.Second)
	if err != nil {
		t.Fatalf("second inspect: %v", err)
	}
	if second.callCount() != 0 {
		t.Fatalf("a persisted hit called the daemon bridge %d times", second.callCount())
	}
	if len(ent2.resp.GetFiles()) != 2 || ent2.resp.GetFiles()[0].GetPath() != "01 M60.1 Track.flac" {
		t.Fatalf("persisted files = %+v", ent2.resp.GetFiles())
	}
	stats2 := resolver2.InspectCacheStats()
	if stats2.ColdInspections != 0 || stats2.PersistentHits != 1 || stats2.CacheHits != 1 {
		t.Fatalf("second stats = %+v", stats2)
	}
}

func TestM60_1MetainfoCacheBoundedAndInvalidated(t *testing.T) {
	identity := func() string { return "daemon-1" }
	now := time.Unix(1_700_000_000, 0).UTC()
	hash := func(seed byte) string { return strings.Repeat(fmt.Sprintf("%x", seed), 40) }
	entry := func(seed byte, at time.Time) InspectCacheEntry {
		return InspectCacheEntry{
			InfoHash:       hash(seed),
			TorrentName:    "Album",
			TotalFileCount: 1,
			AudioFileCount: 1,
			Files:          []InspectCacheFile{{Index: 0, Path: "01.flac", SizeBytes: 1}},
			InspectedAt:    at,
		}
	}

	t.Run("count and byte caps", func(t *testing.T) {
		dir := t.TempDir()
		cache := NewInspectCache(dir, identity).
			WithClock(m601Clock(&now)).
			WithLimits(2, 4096, 4096, 10, time.Hour)
		for i := byte(1); i <= 4; i++ {
			now = now.Add(time.Second)
			if got := cache.Put(entry(i, now)); got != InspectCacheStored {
				t.Fatalf("put %d = %v", i, got)
			}
		}
		stats := cache.Stats()
		if stats.Entries > 2 {
			t.Fatalf("entries = %d, want <= 2", stats.Entries)
		}
		if stats.Bytes > 4096 {
			t.Fatalf("bytes = %d, want <= 4096", stats.Bytes)
		}
		if _, ok := cache.Get(hash(1)); ok {
			t.Fatal("oldest entry survived the count cap")
		}
		if _, ok := cache.Get(hash(4)); !ok {
			t.Fatal("newest entry was evicted")
		}
	})

	t.Run("ttl", func(t *testing.T) {
		dir := t.TempDir()
		cache := NewInspectCache(dir, identity).
			WithClock(m601Clock(&now)).
			WithLimits(10, 1<<20, 1<<20, 10, time.Hour)
		now = now.Add(time.Second)
		if got := cache.Put(entry(1, now)); got != InspectCacheStored {
			t.Fatalf("put = %v", got)
		}
		now = now.Add(2 * time.Hour)
		if _, ok := cache.Get(hash(1)); ok {
			t.Fatal("expired entry was served")
		}
	})

	t.Run("identity invalidation", func(t *testing.T) {
		dir := t.TempDir()
		now = time.Unix(1_700_000_000, 0).UTC()
		first := NewInspectCache(dir, func() string { return "daemon-1" }).WithClock(m601Clock(&now))
		if got := first.Put(entry(1, now)); got != InspectCacheStored {
			t.Fatalf("put = %v", got)
		}
		second := NewInspectCache(dir, func() string { return "daemon-2" }).WithClock(m601Clock(&now))
		if _, ok := second.Get(hash(1)); ok {
			t.Fatal("cache from another daemon identity was served")
		}
		if got := second.Put(entry(1, now)); got != InspectCacheStored {
			t.Fatalf("rebuild put = %v", got)
		}
		if _, ok := second.Get(hash(1)); !ok {
			t.Fatal("rebuilt cache miss")
		}
	})

	t.Run("format and corruption", func(t *testing.T) {
		dir := t.TempDir()
		cache := NewInspectCache(dir, identity).WithClock(m601Clock(&now))
		path := filepath.Join(dir, inspectCacheFileName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		badVersion, _ := json.Marshal(map[string]any{
			"version":         InspectCacheFormatVersion + 1,
			"daemon_identity": "daemon-1",
			"entries":         []any{},
		})
		if err := os.WriteFile(path, badVersion, 0o600); err != nil {
			t.Fatalf("write version: %v", err)
		}
		if _, ok := cache.Get(hash(1)); ok {
			t.Fatal("future format version was served")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("future-format file was not removed")
		}
		if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
			t.Fatalf("write corrupt: %v", err)
		}
		if _, ok := cache.Get(hash(1)); ok {
			t.Fatal("corrupt cache was served")
		}
		if got := cache.Put(entry(1, now)); got != InspectCacheStored {
			t.Fatalf("rebuild after corruption = %v", got)
		}
		if _, ok := cache.Get(hash(1)); !ok {
			t.Fatal("rebuilt cache after corruption missed")
		}
	})

	t.Run("oversize entry", func(t *testing.T) {
		dir := t.TempDir()
		cache := NewInspectCache(dir, identity).
			WithClock(m601Clock(&now)).
			WithLimits(10, 1<<20, 200, 10, time.Hour)
		huge := InspectCacheEntry{
			InfoHash: hash(1), InspectedAt: now,
			Files: []InspectCacheFile{{Index: 0, Path: strings.Repeat("x", 400)}},
		}
		if got := cache.Put(huge); got != InspectCacheOversize {
			t.Fatalf("oversize put = %v, want InspectCacheOversize", got)
		}
		if stats := cache.Stats(); stats.SkippedOversize != 1 {
			t.Fatalf("skipped_oversize = %d, want 1", stats.SkippedOversize)
		}
	})
}
