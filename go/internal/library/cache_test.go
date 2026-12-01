package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSQLiteWALAndMetadataCacheLifecycle(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "metadata.db")

	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open sqlite failed: %v", err)
	}
	defer db.Close()

	var journalMode string
	if err := db.SQL().QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := db.SQL().QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cache := NewMetadataCache(db).WithClock(func() time.Time { return now })

	// Cache miss
	if _, found, err := cache.Get(ctx, "mb:artist:1"); err != nil || found {
		t.Fatalf("expected cache miss, got found=%v err=%v", found, err)
	}

	// Store finite TTL entry + permanent entry (ttl = 0)
	if err := cache.Set(ctx, CacheEntry{
		Key:          "mb:artist:1",
		Provider:     "musicbrainz",
		EntityType:   "artist",
		PayloadJSON:  `{"id":"1","name":"Miles Davis"}`,
		ETag:         `"etag-v1"`,
		LastModified: "Mon, 30 Nov 2026 12:00:00 GMT",
	}, time.Hour); err != nil {
		t.Fatalf("Set mb entry: %v", err)
	}

	if err := cache.Set(ctx, CacheEntry{
		Key:         "lrclib:mbid:rec-1",
		Provider:    "lrclib",
		EntityType:  "lyrics",
		PayloadJSON: `{"plain_text":"hello"}`,
	}, 0); err != nil {
		t.Fatalf("Set lrclib entry: %v", err)
	}

	// Fresh cache hit
	got, found, err := cache.Get(ctx, "mb:artist:1")
	if err != nil || !found {
		t.Fatalf("expected hit, found=%v err=%v", found, err)
	}
	if got.Expired || got.ETag != `"etag-v1"` || !strings.Contains(got.PayloadJSON, "Miles Davis") {
		t.Fatalf("unexpected fresh entry: %+v", got)
	}

	// Advance clock past 1 hour: musicbrainz expires, permanent lrclib does not
	now = now.Add(2 * time.Hour)

	expiredEntry, found, err := cache.Get(ctx, "mb:artist:1")
	if err != nil || !found || !expiredEntry.Expired {
		t.Fatalf("expected expired hit for revalidation, got found=%v entry=%+v err=%v", found, expiredEntry, err)
	}

	permEntry, found, err := cache.Get(ctx, "lrclib:mbid:rec-1")
	if err != nil || !found || permEntry.Expired {
		t.Fatalf("expected permanent lrclib entry never expired, got found=%v entry=%+v err=%v", found, permEntry, err)
	}

	stats, err := cache.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.TotalEntries != 2 || stats.ExpiredEntries != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.ProviderCounts["musicbrainz"] != 1 || stats.ProviderCounts["lrclib"] != 1 {
		t.Fatalf("unexpected provider counts: %+v", stats.ProviderCounts)
	}
	if stats.DBSizeBytes <= 0 {
		t.Fatalf("expected positive DBSizeBytes, got %d", stats.DBSizeBytes)
	}

	// Touch refreshes expiration on 304 Not Modified
	if err := cache.Touch(ctx, "mb:artist:1", `"etag-v2"`, "", time.Hour); err != nil {
		t.Fatalf("Touch failed: %v", err)
	}
	refreshed, found, err := cache.Get(ctx, "mb:artist:1")
	if err != nil || !found || refreshed.Expired || refreshed.ETag != `"etag-v2"` {
		t.Fatalf("expected refreshed entry, got %+v err=%v", refreshed, err)
	}

	// Clear all entries
	cleared, err := cache.Clear(ctx, "")
	if err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if cleared != 2 {
		t.Fatalf("cleared = %d, want 2", cleared)
	}

	afterStats, err := cache.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats after clear failed: %v", err)
	}
	if afterStats.TotalEntries != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", afterStats.TotalEntries)
	}
}
