package library

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DebridStatsRow is one persisted lifetime telemetry scope: "global" or "provider:<id>".
// It contains counters only; no token, URL, header, magnet, tracklist, or file path.
type DebridStatsRow struct {
	ScopeKey                string
	ProviderID              string
	AvailabilityChecks      int64
	AvailabilityHits        int64
	AvailabilityMisses      int64
	AvailabilityCacheMemory int64
	AvailabilityCacheSQLite int64
	AvailabilityErrors      int64
	APICalls                int64
	APIFailures             int64
	LatencyMSSum            int64
	LatencySamples          int64
	ErrAuth                 int64
	ErrRateLimited          int64
	ErrUnavailable          int64
	ErrNoCache              int64
	ErrOther                int64
	CloudSubmitted          int64
	CloudReady              int64
	CloudFailed             int64
	CloudCanceled           int64
	CloudDeleted            int64
	StreamsOpened           int64
	HandoffFailures         int64
	BytesIngested           int64
	BytesSeededEstimated    int64
	CreatedAt               int64
	UpdatedAt               int64
}

// DebridStatsStore persists lifetime Debrid counters.
type DebridStatsStore struct {
	db  *DB
	now func() time.Time
}

// NewDebridStatsStore creates the store backed by db.
func NewDebridStatsStore(db *DB) *DebridStatsStore {
	return &DebridStatsStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock overrides the clock for deterministic tests.
func (s *DebridStatsStore) WithClock(fn func() time.Time) *DebridStatsStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

const debridStatsColumns = `scope_key, provider_id, availability_checks, availability_hits,
	availability_misses, availability_cache_memory, availability_cache_sqlite, availability_errors,
	api_calls, api_failures, latency_ms_sum, latency_samples, err_auth, err_rate_limited,
	err_unavailable, err_no_cache, err_other, cloud_submitted, cloud_ready, cloud_failed,
	cloud_canceled, cloud_deleted, streams_opened, handoff_failures, bytes_ingested,
	bytes_seeded_estimated, created_at, updated_at`

// AddDebridStats adds the supplied deltas to their scope rows, creating rows as needed.
func (s *DebridStatsStore) AddDebridStats(ctx context.Context, rows []DebridStatsRow) error {
	if s == nil || s.db == nil {
		return errors.New("debrid stats store is not initialized")
	}
	if len(rows) == 0 {
		return nil
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("add debrid stats: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, row := range rows {
		scope := strings.TrimSpace(row.ScopeKey)
		if scope == "" {
			continue
		}
		created := row.CreatedAt
		if created == 0 {
			created = now
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO debrid_stats (`+debridStatsColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(scope_key) DO UPDATE SET
				availability_checks = availability_checks + excluded.availability_checks,
				availability_hits = availability_hits + excluded.availability_hits,
				availability_misses = availability_misses + excluded.availability_misses,
				availability_cache_memory = availability_cache_memory + excluded.availability_cache_memory,
				availability_cache_sqlite = availability_cache_sqlite + excluded.availability_cache_sqlite,
				availability_errors = availability_errors + excluded.availability_errors,
				api_calls = api_calls + excluded.api_calls,
				api_failures = api_failures + excluded.api_failures,
				latency_ms_sum = latency_ms_sum + excluded.latency_ms_sum,
				latency_samples = latency_samples + excluded.latency_samples,
				err_auth = err_auth + excluded.err_auth,
				err_rate_limited = err_rate_limited + excluded.err_rate_limited,
				err_unavailable = err_unavailable + excluded.err_unavailable,
				err_no_cache = err_no_cache + excluded.err_no_cache,
				err_other = err_other + excluded.err_other,
				cloud_submitted = cloud_submitted + excluded.cloud_submitted,
				cloud_ready = cloud_ready + excluded.cloud_ready,
				cloud_failed = cloud_failed + excluded.cloud_failed,
				cloud_canceled = cloud_canceled + excluded.cloud_canceled,
				cloud_deleted = cloud_deleted + excluded.cloud_deleted,
				streams_opened = streams_opened + excluded.streams_opened,
				handoff_failures = handoff_failures + excluded.handoff_failures,
				bytes_ingested = bytes_ingested + excluded.bytes_ingested,
				bytes_seeded_estimated = bytes_seeded_estimated + excluded.bytes_seeded_estimated,
				updated_at = excluded.updated_at`,
			scope, strings.TrimSpace(row.ProviderID), row.AvailabilityChecks, row.AvailabilityHits,
			row.AvailabilityMisses, row.AvailabilityCacheMemory, row.AvailabilityCacheSQLite,
			row.AvailabilityErrors, row.APICalls, row.APIFailures, row.LatencyMSSum,
			row.LatencySamples, row.ErrAuth, row.ErrRateLimited, row.ErrUnavailable,
			row.ErrNoCache, row.ErrOther, row.CloudSubmitted, row.CloudReady, row.CloudFailed,
			row.CloudCanceled, row.CloudDeleted, row.StreamsOpened, row.HandoffFailures,
			row.BytesIngested, row.BytesSeededEstimated, created, now); err != nil {
			return fmt.Errorf("add debrid stats %q: %w", scope, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit debrid stats: %w", err)
	}
	return nil
}

// LoadDebridStats returns every persisted stats row.
func (s *DebridStatsStore) LoadDebridStats(ctx context.Context) ([]DebridStatsRow, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("debrid stats store is not initialized")
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, `SELECT `+debridStatsColumns+` FROM debrid_stats ORDER BY scope_key ASC`)
	if err != nil {
		return nil, fmt.Errorf("load debrid stats: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]DebridStatsRow, 0, 8)
	for rows.Next() {
		var r DebridStatsRow
		if err := rows.Scan(&r.ScopeKey, &r.ProviderID, &r.AvailabilityChecks, &r.AvailabilityHits,
			&r.AvailabilityMisses, &r.AvailabilityCacheMemory, &r.AvailabilityCacheSQLite,
			&r.AvailabilityErrors, &r.APICalls, &r.APIFailures, &r.LatencyMSSum,
			&r.LatencySamples, &r.ErrAuth, &r.ErrRateLimited, &r.ErrUnavailable,
			&r.ErrNoCache, &r.ErrOther, &r.CloudSubmitted, &r.CloudReady, &r.CloudFailed,
			&r.CloudCanceled, &r.CloudDeleted, &r.StreamsOpened, &r.HandoffFailures,
			&r.BytesIngested, &r.BytesSeededEstimated, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan debrid stats: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate debrid stats: %w", err)
	}
	return out, nil
}
