package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	ScrobbleProviderListenBrainz = "listenbrainz"
	ScrobbleProviderLastFM       = "lastfm"

	ScrobbleStatusPending = "pending"
	ScrobbleStatusSent    = "sent"
	ScrobbleStatusFailed  = "failed"
)

// ScrobbleRecord represents a persisted scrobble entry in scrobble_queue.
type ScrobbleRecord struct {
	ID            int64  `json:"id"`
	Provider      string `json:"provider"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Artist        string `json:"artist"`
	Track         string `json:"track"`
	Album         string `json:"album,omitempty"`
	DurationMS    int64  `json:"duration_ms"`
	ListenedAt    int64  `json:"listened_at"`
	Attempts      int    `json:"attempts"`
	NextRetryAt   int64  `json:"next_retry_at"`
	LastError     string `json:"last_error,omitempty"`
	Status        string `json:"status"`
	// AccountTag identifies the account a row was recorded under without storing
	// the account or the session key: it is sha256(session_key)[:8]. A row is never
	// delivered to a different account (UI M79).
	AccountTag string `json:"account_tag,omitempty"`
	// IgnoreReason holds a stable reason when a provider permanently rejected a row
	// (for example "timestamp_too_old"), so the UI never says "retrying" forever.
	IgnoreReason string `json:"ignore_reason,omitempty"`
}

// ScrobbleQueueStats summarizes pending, sent, and failed scrobble queue rows.
type ScrobbleQueueStats struct {
	PendingCount int64  `json:"pending_count"`
	SentCount    int64  `json:"sent_count"`
	FailedCount  int64  `json:"failed_count"`
	LastError    string `json:"last_error,omitempty"`
}

// ScrobbleStore manages SQLite persistence for the offline-resilient scrobble_queue.
type ScrobbleStore struct {
	db  *DB
	now func() time.Time
}

// NewScrobbleStore creates a ScrobbleStore backed by db.
func NewScrobbleStore(db *DB) *ScrobbleStore {
	return &ScrobbleStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *ScrobbleStore) WithClock(fn func() time.Time) *ScrobbleStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

func normalizeScrobbleProvider(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ScrobbleProviderListenBrainz:
		return ScrobbleProviderListenBrainz, nil
	case ScrobbleProviderLastFM:
		return ScrobbleProviderLastFM, nil
	default:
		return "", fmt.Errorf("unsupported scrobble provider %q", raw)
	}
}

// Enqueue persists a pending scrobble row (idempotently ignoring exact duplicates for the same provider & timestamp).
func (s *ScrobbleStore) Enqueue(ctx context.Context, rec ScrobbleRecord) (ScrobbleRecord, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return ScrobbleRecord{}, errors.New("scrobble store is not initialized")
	}
	provider, err := normalizeScrobbleProvider(rec.Provider)
	if err != nil {
		return ScrobbleRecord{}, err
	}
	rec.Provider = provider
	rec.RecordingMBID = strings.TrimSpace(rec.RecordingMBID)
	rec.Artist = strings.TrimSpace(rec.Artist)
	rec.Track = strings.TrimSpace(rec.Track)
	rec.Album = strings.TrimSpace(rec.Album)
	if rec.Artist == "" || rec.Track == "" {
		return ScrobbleRecord{}, errors.New("scrobble requires non-empty artist and track")
	}
	if rec.ListenedAt <= 0 {
		rec.ListenedAt = s.now().UTC().Unix()
	}
	rec.Status = ScrobbleStatusPending

	// Prevent accidental duplicate enqueues for identical (provider, artist, track, listened_at).
	var existingID int64
	err = s.db.SQL().QueryRowContext(ctx,
		`SELECT id FROM scrobble_queue
		 WHERE provider = ? AND artist = ? AND track = ? AND listened_at = ?
		 LIMIT 1`,
		rec.Provider, rec.Artist, rec.Track, rec.ListenedAt,
	).Scan(&existingID)
	if err == nil && existingID > 0 {
		rec.ID = existingID
		return rec, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ScrobbleRecord{}, fmt.Errorf("check duplicate scrobble: %w", err)
	}

	res, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO scrobble_queue (
			provider, recording_mbid, artist, track, album,
			duration_ms, listened_at, attempts, next_retry_at, last_error, status, account_tag
		) VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, '', 'pending', ?)`,
		rec.Provider, rec.RecordingMBID, rec.Artist, rec.Track, rec.Album,
		rec.DurationMS, rec.ListenedAt, rec.NextRetryAt, strings.TrimSpace(rec.AccountTag),
	)
	if err != nil {
		return ScrobbleRecord{}, fmt.Errorf("enqueue scrobble: %w", err)
	}
	rec.ID, _ = res.LastInsertId()
	return rec, nil
}

// ListDuePending returns pending scrobbles whose next_retry_at <= nowUnix ordered oldest-first.
func (s *ScrobbleStore) ListDuePending(ctx context.Context, nowUnix int64, limit int) ([]ScrobbleRecord, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("scrobble store is not initialized")
	}
	if nowUnix <= 0 {
		nowUnix = s.now().UTC().Unix()
	}
	if limit <= 0 {
		limit = 50
	}

	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, provider, recording_mbid, artist, track, album,
		        duration_ms, listened_at, attempts, next_retry_at, last_error, status,
		        account_tag, ignore_reason
		 FROM scrobble_queue
		 WHERE status = 'pending' AND next_retry_at <= ?
		 ORDER BY listened_at ASC, id ASC
		 LIMIT ?`,
		nowUnix, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list due scrobbles: %w", err)
	}
	defer rows.Close()

	out := make([]ScrobbleRecord, 0)
	for rows.Next() {
		var r ScrobbleRecord
		if err := rows.Scan(
			&r.ID, &r.Provider, &r.RecordingMBID, &r.Artist, &r.Track, &r.Album,
			&r.DurationMS, &r.ListenedAt, &r.Attempts, &r.NextRetryAt, &r.LastError, &r.Status,
			&r.AccountTag, &r.IgnoreReason,
		); err != nil {
			return nil, fmt.Errorf("scan scrobble record: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkSent marks a scrobble row as delivered.
func (s *ScrobbleStore) MarkSent(ctx context.Context, id int64) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("scrobble store is not initialized")
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE scrobble_queue SET status = 'sent', last_error = '', ignore_reason = '' WHERE id = ?`,
		id,
	)
	if err != nil {
		return fmt.Errorf("mark scrobble %d sent: %w", id, err)
	}
	return nil
}

// MarkIgnored marks a row the provider permanently refused for a row-specific
// reason (for example an ignored Last.fm scrobble). The row is never retried.
func (s *ScrobbleStore) MarkIgnored(ctx context.Context, id int64, reason string) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("scrobble store is not initialized")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "ignored"
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE scrobble_queue
		 SET status = 'failed', attempts = attempts + 1, next_retry_at = 0,
		     last_error = ?, ignore_reason = ?
		 WHERE id = ?`,
		"Ignored by provider: "+reason, reason, id,
	)
	if err != nil {
		return fmt.Errorf("mark scrobble %d ignored: %w", id, err)
	}
	return nil
}

// AssignAccountTag tags every untagged pending row of a provider with tag. Rows
// are tagged lazily the first time they are delivered, which migrates a pre-M79
// queue without guessing.
func (s *ScrobbleStore) AssignAccountTag(ctx context.Context, provider, tag string) (int64, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("scrobble store is not initialized")
	}
	provider, err := normalizeScrobbleProvider(provider)
	if err != nil {
		return 0, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return 0, errors.New("account tag must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE scrobble_queue SET account_tag = ?
		 WHERE provider = ? AND status = 'pending' AND account_tag = ''`,
		tag, provider,
	)
	if err != nil {
		return 0, fmt.Errorf("assign scrobble account tag: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Purge deletes local scrobble rows. Empty provider or status mean "any".
func (s *ScrobbleStore) Purge(ctx context.Context, provider, status string) (int64, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("scrobble store is not initialized")
	}
	var (
		clauses []string
		args    []any
	)
	if strings.TrimSpace(provider) != "" {
		normalized, err := normalizeScrobbleProvider(provider)
		if err != nil {
			return 0, err
		}
		clauses = append(clauses, "provider = ?")
		args = append(args, normalized)
	}
	if strings.TrimSpace(status) != "" {
		switch strings.ToLower(strings.TrimSpace(status)) {
		case ScrobbleStatusPending, ScrobbleStatusSent, ScrobbleStatusFailed:
			clauses = append(clauses, "status = ?")
			args = append(args, strings.ToLower(strings.TrimSpace(status)))
		default:
			return 0, fmt.Errorf("unsupported scrobble status %q", status)
		}
	}
	query := "DELETE FROM scrobble_queue"
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	res, err := s.db.SQL().ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("purge scrobbles: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// RecordFailure increments attempts and schedules next retry or marks the scrobble permanently failed.
func (s *ScrobbleStore) RecordFailure(ctx context.Context, id int64, errMsg string, nextRetryAt int64, permanent bool) error {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return errors.New("scrobble store is not initialized")
	}
	status := ScrobbleStatusPending
	if permanent {
		status = ScrobbleStatusFailed
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE scrobble_queue
		 SET attempts = attempts + 1,
		     next_retry_at = ?,
		     last_error = ?,
		     status = ?
		 WHERE id = ?`,
		nextRetryAt, strings.TrimSpace(errMsg), status, id,
	)
	if err != nil {
		return fmt.Errorf("record scrobble %d failure: %w", id, err)
	}
	return nil
}

// Stats returns counts of pending, sent, and failed entries plus the latest error if any.
func (s *ScrobbleStore) Stats(ctx context.Context) (ScrobbleQueueStats, error) {
	ctx = defaultCtx(ctx)
	var st ScrobbleQueueStats
	if s == nil || s.db == nil {
		return st, errors.New("scrobble store is not initialized")
	}
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(SUM(CASE WHEN status = 'pending' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'sent' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0)
		 FROM scrobble_queue`,
	).Scan(&st.PendingCount, &st.SentCount, &st.FailedCount); err != nil {
		return st, fmt.Errorf("query scrobble queue stats: %w", err)
	}

	_ = s.db.SQL().QueryRowContext(ctx,
		`SELECT last_error FROM scrobble_queue WHERE last_error != '' ORDER BY id DESC LIMIT 1`,
	).Scan(&st.LastError)
	return st, nil
}

// PurgeSent deletes sent scrobbles older than olderThanUnix (or all sent rows if <= 0).
func (s *ScrobbleStore) PurgeSent(ctx context.Context, olderThanUnix int64) (int64, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return 0, errors.New("scrobble store is not initialized")
	}
	var (
		res sql.Result
		err error
	)
	if olderThanUnix > 0 {
		res, err = s.db.SQL().ExecContext(ctx, `DELETE FROM scrobble_queue WHERE status = 'sent' AND listened_at < ?`, olderThanUnix)
	} else {
		res, err = s.db.SQL().ExecContext(ctx, `DELETE FROM scrobble_queue WHERE status = 'sent'`)
	}
	if err != nil {
		return 0, fmt.Errorf("purge sent scrobbles: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ListFailed returns failed rows (newest first) so the UI can explain why a play
// was never delivered instead of showing a silent gap.
func (s *ScrobbleStore) ListFailed(ctx context.Context, limit int) ([]ScrobbleRecord, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("scrobble store is not initialized")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, provider, recording_mbid, artist, track, album,
		        duration_ms, listened_at, attempts, next_retry_at, last_error, status,
		        account_tag, ignore_reason
		 FROM scrobble_queue
		 WHERE status = 'failed'
		 ORDER BY id DESC
		 LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list failed scrobbles: %w", err)
	}
	defer rows.Close()
	out := make([]ScrobbleRecord, 0)
	for rows.Next() {
		var r ScrobbleRecord
		if err := rows.Scan(
			&r.ID, &r.Provider, &r.RecordingMBID, &r.Artist, &r.Track, &r.Album,
			&r.DurationMS, &r.ListenedAt, &r.Attempts, &r.NextRetryAt, &r.LastError, &r.Status,
			&r.AccountTag, &r.IgnoreReason,
		); err != nil {
			return nil, fmt.Errorf("scan failed scrobble: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
