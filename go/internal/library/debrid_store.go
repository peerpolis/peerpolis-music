package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DebridAvailabilityRecord caches a provider's instant-availability answer.
// It never stores tokens, links or headers.
type DebridAvailabilityRecord struct {
	ProviderID string
	InfoHash   string
	FileIndex  int32
	Available  bool
	SizeBytes  uint64
	CheckedAt  int64
	ExpiresAt  int64
}

// DebridAvailabilityStore persists provider availability answers in SQLite.
type DebridAvailabilityStore struct {
	db  *DB
	now func() time.Time
}

// NewDebridAvailabilityStore creates the store backed by db.
func NewDebridAvailabilityStore(db *DB) *DebridAvailabilityStore {
	return &DebridAvailabilityStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock overrides the clock for deterministic tests.
func (s *DebridAvailabilityStore) WithClock(fn func() time.Time) *DebridAvailabilityStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// Get returns a cached record when present and not expired.
func (s *DebridAvailabilityStore) Get(ctx context.Context, providerID, infoHash string, fileIndex int32) (DebridAvailabilityRecord, bool, error) {
	if s == nil || s.db == nil {
		return DebridAvailabilityRecord{}, false, errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	providerID = strings.TrimSpace(providerID)
	infoHash = strings.ToLower(strings.TrimSpace(infoHash))
	if providerID == "" || infoHash == "" {
		return DebridAvailabilityRecord{}, false, errors.New("provider_id and info_hash are required")
	}
	row := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT provider_id, info_hash, file_index, available, size_bytes, checked_at, expires_at
		FROM debrid_availability
		WHERE provider_id = ? AND info_hash = ? AND file_index = ?`,
		providerID, infoHash, fileIndex)
	var rec DebridAvailabilityRecord
	var available int
	if err := row.Scan(&rec.ProviderID, &rec.InfoHash, &rec.FileIndex, &available, &rec.SizeBytes, &rec.CheckedAt, &rec.ExpiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridAvailabilityRecord{}, false, nil
		}
		return DebridAvailabilityRecord{}, false, fmt.Errorf("get debrid availability: %w", err)
	}
	if rec.ExpiresAt > 0 && rec.ExpiresAt <= s.now().Unix() {
		return DebridAvailabilityRecord{}, false, nil
	}
	rec.Available = available != 0
	return rec, true, nil
}

// Put upserts a cached record.
func (s *DebridAvailabilityStore) Put(ctx context.Context, rec DebridAvailabilityRecord) error {
	if s == nil || s.db == nil {
		return errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	rec.ProviderID = strings.TrimSpace(rec.ProviderID)
	rec.InfoHash = strings.ToLower(strings.TrimSpace(rec.InfoHash))
	if rec.ProviderID == "" || rec.InfoHash == "" {
		return errors.New("provider_id and info_hash are required")
	}
	if rec.CheckedAt == 0 {
		rec.CheckedAt = s.now().Unix()
	}
	available := 0
	if rec.Available {
		available = 1
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		INSERT INTO debrid_availability
			(provider_id, info_hash, file_index, available, size_bytes, checked_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider_id, info_hash, file_index) DO UPDATE SET
			available = excluded.available,
			size_bytes = excluded.size_bytes,
			checked_at = excluded.checked_at,
			expires_at = excluded.expires_at`,
		rec.ProviderID, rec.InfoHash, rec.FileIndex, available, rec.SizeBytes, rec.CheckedAt, rec.ExpiresAt)
	if err != nil {
		return fmt.Errorf("put debrid availability: %w", err)
	}
	return nil
}

// DeleteProvider removes every cached answer for one provider (token/account change).
func (s *DebridAvailabilityStore) DeleteProvider(ctx context.Context, providerID string) error {
	if s == nil || s.db == nil {
		return errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `DELETE FROM debrid_availability WHERE provider_id = ?`, strings.TrimSpace(providerID))
	if err != nil {
		return fmt.Errorf("delete provider availability: %w", err)
	}
	return nil
}

// Sweep removes expired rows and returns the count.
func (s *DebridAvailabilityStore) Sweep(ctx context.Context) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	res, err := s.db.sqlDB.ExecContext(ctx, `DELETE FROM debrid_availability WHERE expires_at > 0 AND expires_at <= ?`, s.now().Unix())
	if err != nil {
		return 0, fmt.Errorf("sweep debrid availability: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Count returns the hash-level cache entry count (file_index = -1) and how many of
// those rows are expired as of the store clock. providerID == "" counts all providers.
func (s *DebridAvailabilityStore) Count(ctx context.Context, providerID string) (entries, expired int, err error) {
	if s == nil || s.db == nil {
		return 0, 0, errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	query := `SELECT COUNT(1), COALESCE(SUM(CASE WHEN expires_at > 0 AND expires_at <= ? THEN 1 ELSE 0 END), 0)
		FROM debrid_availability WHERE file_index = -1`
	args := []any{s.now().Unix()}
	if p := strings.TrimSpace(providerID); p != "" {
		query += " AND provider_id = ?"
		args = append(args, p)
	}
	if err := s.db.sqlDB.QueryRowContext(ctx, query, args...).Scan(&entries, &expired); err != nil {
		return 0, 0, fmt.Errorf("count debrid availability: %w", err)
	}
	return entries, expired, nil
}

// CountByProvider returns hash-level entry counts grouped by provider.
func (s *DebridAvailabilityStore) CountByProvider(ctx context.Context) (map[string]int, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, `
		SELECT provider_id, COUNT(1) FROM debrid_availability WHERE file_index = -1
		GROUP BY provider_id`)
	if err != nil {
		return nil, fmt.Errorf("count debrid availability by provider: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]int)
	for rows.Next() {
		var providerID string
		var n int
		if err := rows.Scan(&providerID, &n); err != nil {
			return nil, err
		}
		out[providerID] = n
	}
	return out, rows.Err()
}

// ClearAll removes every cached answer, or only one provider's when providerID is set.
func (s *DebridAvailabilityStore) ClearAll(ctx context.Context, providerID string) (int, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("debrid availability store is not initialized")
	}
	ctx = defaultCtx(ctx)
	query := `DELETE FROM debrid_availability`
	args := []any{}
	if p := strings.TrimSpace(providerID); p != "" {
		query += ` WHERE provider_id = ?`
		args = append(args, p)
	}
	res, err := s.db.sqlDB.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("clear debrid availability: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
