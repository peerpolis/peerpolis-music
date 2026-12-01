package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// CacheEntry represents a cached provider response stored in SQLite.
type CacheEntry struct {
	Key          string
	Provider     string
	EntityType   string
	PayloadJSON  string
	ETag         string
	LastModified string
	FetchedAt    time.Time
	ExpiresAt    time.Time // Zero means permanent cache (no expiration).
	Expired      bool
}

// CacheStats summarizes SQLite metadata cache storage and counts.
type CacheStats struct {
	TotalEntries   int64            `json:"total_entries"`
	ExpiredEntries int64            `json:"expired_entries"`
	ProviderCounts map[string]int64 `json:"provider_counts"`
	DBSizeBytes    int64            `json:"db_size_bytes"`
}

// MetadataCache provides persistent TTL-aware storage for external metadata responses.
type MetadataCache struct {
	db  *DB
	now func() time.Time
}

// NewMetadataCache creates a MetadataCache backed by db.
func NewMetadataCache(db *DB) *MetadataCache {
	return &MetadataCache{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock function (for deterministic unit tests).
func (c *MetadataCache) WithClock(fn func() time.Time) *MetadataCache {
	if fn != nil {
		c.now = fn
	}
	return c
}

// Get fetches an entry by key. Expired entries are still returned with Expired=true
// so callers can perform ETag/If-Modified-Since revalidation or offline fallback.
func (c *MetadataCache) Get(ctx context.Context, key string) (*CacheEntry, bool, error) {
	if c == nil || c.db == nil {
		return nil, false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		entry         CacheEntry
		fetchedAtUnix int64
		expiresAtUnix int64
	)
	err := c.db.SQL().QueryRowContext(
		ctx,
		`SELECT cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix
		 FROM metadata_cache
		 WHERE cache_key = ?`,
		key,
	).Scan(
		&entry.Key,
		&entry.Provider,
		&entry.EntityType,
		&entry.PayloadJSON,
		&entry.ETag,
		&entry.LastModified,
		&fetchedAtUnix,
		&expiresAtUnix,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get metadata cache %q: %w", key, err)
	}

	entry.FetchedAt = time.Unix(fetchedAtUnix, 0).UTC()
	if expiresAtUnix > 0 {
		entry.ExpiresAt = time.Unix(expiresAtUnix, 0).UTC()
		entry.Expired = c.now().UTC().Unix() >= expiresAtUnix
	}

	return &entry, true, nil
}

// Set inserts or updates a metadata cache entry.
// A non-positive ttl stores a permanent entry (expires_at_unix = 0).
func (c *MetadataCache) Set(ctx context.Context, entry CacheEntry, ttl time.Duration) error {
	if c == nil || c.db == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(entry.Key) == "" {
		return errors.New("cache key must not be empty")
	}

	now := c.now().UTC()
	var expiresAtUnix int64
	if ttl > 0 {
		expiresAtUnix = now.Add(ttl).Unix()
	}

	_, err := c.db.SQL().ExecContext(
		ctx,
		`INSERT INTO metadata_cache (
			cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(cache_key) DO UPDATE SET
			provider = excluded.provider,
			entity_type = excluded.entity_type,
			payload_json = excluded.payload_json,
			etag = excluded.etag,
			last_modified = excluded.last_modified,
			fetched_at_unix = excluded.fetched_at_unix,
			expires_at_unix = excluded.expires_at_unix`,
		entry.Key,
		entry.Provider,
		entry.EntityType,
		entry.PayloadJSON,
		entry.ETag,
		entry.LastModified,
		now.Unix(),
		expiresAtUnix,
	)
	if err != nil {
		return fmt.Errorf("set metadata cache %q: %w", entry.Key, err)
	}
	return nil
}

// Touch refreshes an existing entry's fetched/expiration timestamps and optional validator headers.
func (c *MetadataCache) Touch(ctx context.Context, key, etag, lastModified string, ttl time.Duration) error {
	if c == nil || c.db == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	now := c.now().UTC()
	var expiresAtUnix int64
	if ttl > 0 {
		expiresAtUnix = now.Add(ttl).Unix()
	}

	_, err := c.db.SQL().ExecContext(
		ctx,
		`UPDATE metadata_cache
		 SET fetched_at_unix = ?,
		     expires_at_unix = ?,
		     etag = CASE WHEN ? != '' THEN ? ELSE etag END,
		     last_modified = CASE WHEN ? != '' THEN ? ELSE last_modified END
		 WHERE cache_key = ?`,
		now.Unix(),
		expiresAtUnix,
		etag, etag,
		lastModified, lastModified,
		key,
	)
	if err != nil {
		return fmt.Errorf("touch metadata cache %q: %w", key, err)
	}
	return nil
}

// DeleteExpired removes all expired entries (permanent entries with expires_at_unix = 0 are preserved).
func (c *MetadataCache) DeleteExpired(ctx context.Context) (int64, error) {
	if c == nil || c.db == nil {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	res, err := c.db.SQL().ExecContext(
		ctx,
		`DELETE FROM metadata_cache WHERE expires_at_unix > 0 AND expires_at_unix <= ?`,
		c.now().UTC().Unix(),
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired metadata cache entries: %w", err)
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

// Clear removes all metadata cache entries, or only those belonging to provider when non-empty.
func (c *MetadataCache) Clear(ctx context.Context, provider string) (int64, error) {
	if c == nil || c.db == nil {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		res sql.Result
		err error
	)
	if trimmed := strings.TrimSpace(provider); trimmed != "" {
		res, err = c.db.SQL().ExecContext(ctx, `DELETE FROM metadata_cache WHERE provider = ?`, trimmed)
	} else {
		res, err = c.db.SQL().ExecContext(ctx, `DELETE FROM metadata_cache`)
	}
	if err != nil {
		return 0, fmt.Errorf("clear metadata cache: %w", err)
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

// Stats returns entry counts and SQLite file disk usage.
func (c *MetadataCache) Stats(ctx context.Context) (CacheStats, error) {
	stats := CacheStats{
		ProviderCounts: make(map[string]int64),
	}
	if c == nil || c.db == nil {
		return stats, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	nowUnix := c.now().UTC().Unix()
	if err := c.db.SQL().QueryRowContext(
		ctx,
		`SELECT
			COUNT(1),
			COALESCE(SUM(CASE WHEN expires_at_unix > 0 AND expires_at_unix <= ? THEN 1 ELSE 0 END), 0)
		 FROM metadata_cache`,
		nowUnix,
	).Scan(&stats.TotalEntries, &stats.ExpiredEntries); err != nil {
		return stats, fmt.Errorf("query metadata cache stats: %w", err)
	}

	rows, err := c.db.SQL().QueryContext(
		ctx,
		`SELECT provider, COUNT(1) FROM metadata_cache GROUP BY provider`,
	)
	if err != nil {
		return stats, fmt.Errorf("query metadata cache provider stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var provider string
		var count int64
		if err := rows.Scan(&provider, &count); err != nil {
			return stats, fmt.Errorf("scan provider cache stats: %w", err)
		}
		stats.ProviderCounts[provider] = count
	}
	if err := rows.Err(); err != nil {
		return stats, fmt.Errorf("iterate provider cache stats: %w", err)
	}

	stats.DBSizeBytes = dbFileSizeBytes(c.db.Path())
	return stats, nil
}

func dbFileSizeBytes(basePath string) int64 {
	if basePath == "" || basePath == ":memory:" {
		return 0
	}
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(basePath + suffix); err == nil {
			total += info.Size()
		}
	}
	return total
}
