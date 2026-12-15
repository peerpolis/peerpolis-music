package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	AlbumCacheStateQueued   = "queued"
	AlbumCacheStateRunning  = "running"
	AlbumCacheStateDone     = "done"
	AlbumCacheStateError    = "error"
	AlbumCacheStateCanceled = "canceled"

	AlbumTrackStateQueued        = "queued"
	AlbumTrackStateWarming       = "warming"
	AlbumTrackStateWarmed        = "warmed"
	AlbumTrackStateSkippedPinned = "skipped_pinned"
	AlbumTrackStateError         = "error"
	AlbumTrackStateCanceled      = "canceled"

	AlbumCacheOriginAuto   = "auto"
	AlbumCacheOriginManual = "manual"

	// AlbumCacheAutoDisabledError is the stable terminal reason recorded when an
	// auto-origin job starts while playback.album_auto_cache is disabled.
	AlbumCacheAutoDisabledError = "auto_cache_disabled"

	// albumCacheRetryCooldownSeconds bounds how often a failed/canceled auto job is
	// re-queued by repeated plays, limiting provider and network retry pressure.
	albumCacheRetryCooldownSeconds = 600
	// albumCacheMaxConsecutiveFailures trips the per-job source breaker.
	albumCacheMaxConsecutiveFailures = 3
)

// AlbumCacheTrack is one queued track inside an album auto-cache job.
type AlbumCacheTrack struct {
	AlbumKey   string `json:"album_key"`
	TrackKey   string `json:"track_key"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	TrackNo    int    `json:"track_no"`
	State      string `json:"state"`
	BytesDone  int64  `json:"bytes_done"`
	BytesTotal int64  `json:"bytes_total"`
	LastError  string `json:"last_error"`
	UpdatedAt  int64  `json:"updated_at"`
}

// AlbumCacheJob is one album auto-cache request.
type AlbumCacheJob struct {
	AlbumKey        string `json:"album_key"`
	AlbumMBID       string `json:"album_mbid"`
	ArtistName      string `json:"artist_name"`
	AlbumTitle      string `json:"album_title"`
	State           string `json:"state"`
	TotalTracks     int    `json:"total_tracks"`
	CompletedTracks int    `json:"completed_tracks"`
	FailedTracks    int    `json:"failed_tracks"`
	BytesDone       int64  `json:"bytes_done"`
	BytesTotal      int64  `json:"bytes_total"`
	EnqueuedAt      int64  `json:"enqueued_at"`
	UpdatedAt       int64  `json:"updated_at"`
	ExpiresAt       int64  `json:"expires_at"`
	LastError       string `json:"last_error"`
	Origin          string `json:"origin"`

	// Source identity is internal state: it is persisted for the coherent warm planner
	// but never projected into status/events (privacy: no hashes/root/group in payloads).
	SourceInfoHash   string `json:"-"`
	SourceInfoHashV2 string `json:"-"`
	SourcePiecesRoot string `json:"-"`
	SourceGroupID    string `json:"-"`

	SourceVisibility   string `json:"source_visibility"`
	SourceTier         int    `json:"source_tier"`
	SourceRelease      string `json:"source_release"`
	SourceMixed        bool   `json:"source_mixed"`
	SourceProviderKind string `json:"source_provider_kind,omitempty"`
	SourceExternalID   string `json:"source_external_id,omitempty"`
}

// SourceHint returns the persisted playback source hint for this job.
func (j AlbumCacheJob) SourceHint() AlbumSourceHint {
	return NormalizeAlbumSourceHint(AlbumSourceHint{
		InfoHash:     j.SourceInfoHash,
		InfoHashV2:   j.SourceInfoHashV2,
		PiecesRoot:   j.SourcePiecesRoot,
		GroupID:      j.SourceGroupID,
		Visibility:   j.SourceVisibility,
		Tier:         j.SourceTier,
		ReleaseTitle: j.SourceRelease,
		ProviderKind: j.SourceProviderKind,
		ExternalID:   j.SourceExternalID,
	})
}

// AlbumCacheStore persists album auto-cache jobs and tracks.
type AlbumCacheStore struct {
	db  *DB
	now func() time.Time
}

// NewAlbumCacheStore creates the store backed by db.
func NewAlbumCacheStore(db *DB) *AlbumCacheStore {
	return &AlbumCacheStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock overrides the clock for deterministic tests.
func (s *AlbumCacheStore) WithClock(fn func() time.Time) *AlbumCacheStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// Enqueue inserts or refreshes a job and its tracks. Existing terminal rows are reset to queued
// only when the caller explicitly re-enqueues.
func (s *AlbumCacheStore) Enqueue(ctx context.Context, job AlbumCacheJob, tracks []OfflineTrackSpec) (bool, error) {
	if s == nil || s.db == nil {
		return false, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	job.AlbumKey = strings.TrimSpace(job.AlbumKey)
	if job.AlbumKey == "" {
		return false, errors.New("album_key is required")
	}
	now := s.now().Unix()
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin album cache tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM album_cache_jobs WHERE album_key = ?`, job.AlbumKey).Scan(&exists); err != nil {
		return false, fmt.Errorf("check album cache job: %w", err)
	}
	if exists > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE album_cache_jobs
			SET state = ?, album_mbid = CASE WHEN ? <> '' THEN ? ELSE album_mbid END,
			    artist_name = CASE WHEN ? <> '' THEN ? ELSE artist_name END,
			    album_title = CASE WHEN ? <> '' THEN ? ELSE album_title END,
			    updated_at = ?, expires_at = ?, last_error = '',
			    origin = ?, source_info_hash = '', source_info_hash_v2 = '',
			    source_pieces_root = '', source_group_id = '', source_visibility = '',
			    source_tier = 0, source_release = '', source_mixed = 0,
			    source_provider_kind = '', source_external_id = ''
			WHERE album_key = ?`,
			AlbumCacheStateQueued, job.AlbumMBID, job.AlbumMBID, job.ArtistName, job.ArtistName,
			job.AlbumTitle, job.AlbumTitle, now, now+7*86400, AlbumCacheOriginManual, job.AlbumKey); err != nil {
			return false, fmt.Errorf("requeue album cache job: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO album_cache_jobs
				(album_key, album_mbid, artist_name, album_title, state, enqueued_at, updated_at, expires_at, origin)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			job.AlbumKey, job.AlbumMBID, job.ArtistName, job.AlbumTitle, AlbumCacheStateQueued, now, now, now+7*86400,
			AlbumCacheOriginManual); err != nil {
			return false, fmt.Errorf("insert album cache job: %w", err)
		}
	}
	for _, tr := range tracks {
		spec := normalizeOfflineTrackSpec(tr)
		if spec.TrackKey == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO album_cache_tracks (album_key, track_key, title, artist, state, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(album_key, track_key) DO UPDATE SET
				title = excluded.title, artist = excluded.artist`,
			job.AlbumKey, spec.TrackKey, spec.Title, spec.ArtistName, AlbumTrackStateQueued, now); err != nil {
			return false, fmt.Errorf("upsert album cache track: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE album_cache_jobs SET total_tracks = (SELECT COUNT(1) FROM album_cache_tracks WHERE album_key = ?)
		WHERE album_key = ?`, job.AlbumKey, job.AlbumKey); err != nil {
		return false, fmt.Errorf("refresh album track count: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit album cache enqueue: %w", err)
	}
	return exists == 0, nil
}

// EnqueueAuto inserts or re-queues an auto-origin album cache job race-safely.
//
// The state machine keeps exactly one job per album and never restarts queued,
// running, or done jobs. Failed/canceled jobs are re-queued after a retry cooldown
// (except an auto-cache-disabled terminal reason, which retries immediately) and
// only their failed/canceled tracks become queued again. The stored job origin is
// preserved so manual rows keep the legacy per-track warm path.
func (s *AlbumCacheStore) EnqueueAuto(ctx context.Context, job AlbumCacheJob, hint AlbumSourceHint) (created, requeued bool, err error) {
	if s == nil || s.db == nil {
		return false, false, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	hint = NormalizeAlbumSourceHint(hint)
	created, requeued, err = s.enqueueAutoOnce(ctx, job, hint)
	if err != nil && isSQLiteBusyError(err) {
		// One bounded retry after the connection busy timeout: a contended play event
		// must not be silently dropped.
		return s.enqueueAutoOnce(ctx, job, hint)
	}
	return created, requeued, err
}

func (s *AlbumCacheStore) enqueueAutoOnce(ctx context.Context, job AlbumCacheJob, hint AlbumSourceHint) (bool, bool, error) {
	job.AlbumKey = strings.TrimSpace(job.AlbumKey)
	if job.AlbumKey == "" {
		return false, false, errors.New("album_key is required")
	}
	now := s.now().Unix()
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return false, false, fmt.Errorf("begin album auto-cache tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO album_cache_jobs
			(album_key, album_mbid, artist_name, album_title, state, enqueued_at, updated_at, expires_at,
			 origin, source_info_hash, source_info_hash_v2, source_pieces_root, source_group_id,
			 source_visibility, source_tier, source_release, source_mixed, source_provider_kind, source_external_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(album_key) DO NOTHING`,
		job.AlbumKey, strings.TrimSpace(job.AlbumMBID), strings.TrimSpace(job.ArtistName),
		strings.TrimSpace(job.AlbumTitle), AlbumCacheStateQueued, now, now, now+7*86400,
		AlbumCacheOriginAuto, hint.InfoHash, hint.InfoHashV2, hint.PiecesRoot, hint.GroupID,
		hint.Visibility, hint.Tier, hint.ReleaseTitle, 0, hint.ProviderKind, hint.ExternalID)
	if err != nil {
		return false, false, fmt.Errorf("insert album auto-cache job: %w", err)
	}
	if inserted, _ := res.RowsAffected(); inserted == 1 {
		if err := tx.Commit(); err != nil {
			return false, false, fmt.Errorf("commit album auto-cache insert: %w", err)
		}
		return true, false, nil
	}

	var (
		state   string
		origin  string
		updated int64
		lastErr string
		stored  AlbumSourceHint
	)
	if err := tx.QueryRowContext(ctx, `
		SELECT state, origin, updated_at, last_error, source_info_hash, source_info_hash_v2,
		       source_pieces_root, source_group_id, source_visibility, source_tier, source_release,
		       source_provider_kind, source_external_id
		FROM album_cache_jobs WHERE album_key = ?`, job.AlbumKey).
		Scan(&state, &origin, &updated, &lastErr, &stored.InfoHash, &stored.InfoHashV2,
			&stored.PiecesRoot, &stored.GroupID, &stored.Visibility, &stored.Tier, &stored.ReleaseTitle,
			&stored.ProviderKind, &stored.ExternalID); err != nil {
		return false, false, fmt.Errorf("load album auto-cache job: %w", err)
	}
	stored = NormalizeAlbumSourceHint(stored)
	if strings.TrimSpace(origin) == "" {
		origin = AlbumCacheOriginAuto
	}
	requeued := false

	switch state {
	case AlbumCacheStateQueued:
		// A queued job keeps its track rows; only a missing hint is filled in.
		if stored.IsEmpty() && hint.HasIdentity() {
			if _, err := tx.ExecContext(ctx, `
				UPDATE album_cache_jobs
				SET source_info_hash = ?, source_info_hash_v2 = ?, source_pieces_root = ?,
				    source_group_id = ?, source_visibility = ?, source_tier = ?, source_release = ?,
				    source_provider_kind = ?, source_external_id = ?
				WHERE album_key = ?`,
				hint.InfoHash, hint.InfoHashV2, hint.PiecesRoot, hint.GroupID, hint.Visibility,
				hint.Tier, hint.ReleaseTitle, hint.ProviderKind, hint.ExternalID, job.AlbumKey); err != nil {
				return false, false, fmt.Errorf("fill album auto-cache hint: %w", err)
			}
		}
	case AlbumCacheStateRunning, AlbumCacheStateDone:
		// A running job keeps its source snapshot; a done job must never restart.
	case AlbumCacheStateError, AlbumCacheStateCanceled:
		retryAllowed := strings.TrimSpace(lastErr) == AlbumCacheAutoDisabledError ||
			now-updated >= albumCacheRetryCooldownSeconds
		if !retryAllowed {
			break
		}
		hintToWrite := stored
		if hint.HasIdentity() {
			hintToWrite = hint
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE album_cache_jobs
			SET state = ?, origin = ?, source_info_hash = ?, source_info_hash_v2 = ?,
			    source_pieces_root = ?, source_group_id = ?, source_visibility = ?,
			    source_tier = ?, source_release = ?, source_mixed = 0,
			    source_provider_kind = ?, source_external_id = ?,
			    last_error = '', enqueued_at = ?, updated_at = ?
			WHERE album_key = ?`,
			AlbumCacheStateQueued, origin, hintToWrite.InfoHash, hintToWrite.InfoHashV2,
			hintToWrite.PiecesRoot, hintToWrite.GroupID, hintToWrite.Visibility,
			hintToWrite.Tier, hintToWrite.ReleaseTitle, hintToWrite.ProviderKind, hintToWrite.ExternalID,
			now, now, job.AlbumKey); err != nil {
			return false, false, fmt.Errorf("requeue album auto-cache job: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE album_cache_tracks SET state = ?, last_error = '', updated_at = ?
			WHERE album_key = ? AND state IN (?, ?)`,
			AlbumTrackStateQueued, now, job.AlbumKey, AlbumTrackStateError, AlbumTrackStateCanceled); err != nil {
			return false, false, fmt.Errorf("requeue album auto-cache tracks: %w", err)
		}
		requeued = true
	default:
		return false, false, fmt.Errorf("unknown album cache job state %q", state)
	}
	if err := tx.Commit(); err != nil {
		return false, false, fmt.Errorf("commit album auto-cache enqueue: %w", err)
	}
	return false, requeued, nil
}

func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_busy") || strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked")
}

// Tracks returns the queued tracks for a job in track order.
func (s *AlbumCacheStore) Tracks(ctx context.Context, albumKey string) ([]AlbumCacheTrack, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, `
		SELECT album_key, track_key, title, artist, track_no, state, bytes_done, bytes_total, last_error, updated_at
		FROM album_cache_tracks WHERE album_key = ? ORDER BY track_no ASC, track_key ASC`, strings.TrimSpace(albumKey))
	if err != nil {
		return nil, fmt.Errorf("list album cache tracks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AlbumCacheTrack
	for rows.Next() {
		var t AlbumCacheTrack
		if err := rows.Scan(&t.AlbumKey, &t.TrackKey, &t.Title, &t.Artist, &t.TrackNo, &t.State, &t.BytesDone, &t.BytesTotal, &t.LastError, &t.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan album cache track: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NextQueuedJob returns the oldest queued job.
func (s *AlbumCacheStore) NextQueuedJob(ctx context.Context) (AlbumCacheJob, bool, error) {
	if s == nil || s.db == nil {
		return AlbumCacheJob{}, false, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT `+albumCacheJobColumns+`
		FROM album_cache_jobs WHERE state = ? ORDER BY enqueued_at ASC LIMIT 1`, AlbumCacheStateQueued)
	job, err := scanAlbumCacheJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AlbumCacheJob{}, false, nil
	}
	if err != nil {
		return AlbumCacheJob{}, false, fmt.Errorf("next album cache job: %w", err)
	}
	return job, true, nil
}

// GetJob returns one job.
func (s *AlbumCacheStore) GetJob(ctx context.Context, albumKey string) (AlbumCacheJob, bool, error) {
	if s == nil || s.db == nil {
		return AlbumCacheJob{}, false, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT `+albumCacheJobColumns+`
		FROM album_cache_jobs WHERE album_key = ?`, strings.TrimSpace(albumKey))
	job, err := scanAlbumCacheJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return AlbumCacheJob{}, false, nil
	}
	if err != nil {
		return AlbumCacheJob{}, false, fmt.Errorf("get album cache job: %w", err)
	}
	return job, true, nil
}

// ListJobs returns jobs newest-first, optionally for one album.
func (s *AlbumCacheStore) ListJobs(ctx context.Context, albumKey string) ([]AlbumCacheJob, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	query := `SELECT ` + albumCacheJobColumns + `
		FROM album_cache_jobs`
	args := []any{}
	if strings.TrimSpace(albumKey) != "" {
		query += ` WHERE album_key = ?`
		args = append(args, strings.TrimSpace(albumKey))
	}
	query += ` ORDER BY updated_at DESC, album_key ASC`
	rows, err := s.db.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list album cache jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AlbumCacheJob
	for rows.Next() {
		job, err := scanAlbumCacheJob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan album cache job: %w", err)
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

// ListRecentSourceJobs returns the most recently updated jobs that carry a v2
// source info hash. UI M61.1 uses it to build the bounded Transfers upload
// identity index; expired jobs are skipped and the query is LIMITed.
func (s *AlbumCacheStore) ListRecentSourceJobs(ctx context.Context, limit int) ([]AlbumCacheJob, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("album cache store is not initialized")
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, `SELECT `+albumCacheJobColumns+`
		FROM album_cache_jobs
		WHERE source_info_hash_v2 != ''
		  AND (expires_at = 0 OR expires_at > ?)
		ORDER BY updated_at DESC, album_key ASC
		LIMIT ?`, s.now().Unix(), limit)
	if err != nil {
		return nil, fmt.Errorf("list recent album cache source jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]AlbumCacheJob, 0, limit)
	for rows.Next() {
		job, err := scanAlbumCacheJob(rows)
		if err != nil {
			return nil, fmt.Errorf("scan recent album cache source job: %w", err)
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

const albumCacheJobColumns = `album_key, album_mbid, artist_name, album_title, state, total_tracks,
	completed_tracks, failed_tracks, bytes_done, bytes_total, enqueued_at, updated_at, expires_at, last_error,
	origin, source_info_hash, source_info_hash_v2, source_pieces_root, source_group_id,
	source_visibility, source_tier, source_release, source_mixed, source_provider_kind, source_external_id`

// albumCacheJobScanner is satisfied by both *sql.Row and *sql.Rows.
type albumCacheJobScanner interface {
	Scan(dest ...any) error
}

func scanAlbumCacheJob(scanner albumCacheJobScanner) (AlbumCacheJob, error) {
	var job AlbumCacheJob
	var mixed int
	err := scanner.Scan(&job.AlbumKey, &job.AlbumMBID, &job.ArtistName, &job.AlbumTitle, &job.State,
		&job.TotalTracks, &job.CompletedTracks, &job.FailedTracks, &job.BytesDone, &job.BytesTotal,
		&job.EnqueuedAt, &job.UpdatedAt, &job.ExpiresAt, &job.LastError,
		&job.Origin, &job.SourceInfoHash, &job.SourceInfoHashV2, &job.SourcePiecesRoot, &job.SourceGroupID,
		&job.SourceVisibility, &job.SourceTier, &job.SourceRelease, &mixed,
		&job.SourceProviderKind, &job.SourceExternalID)
	job.SourceMixed = mixed != 0
	return job, err
}

// SetJobState updates the job state and error.
func (s *AlbumCacheStore) SetJobState(ctx context.Context, albumKey, state, lastErr string) error {
	if s == nil || s.db == nil {
		return errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE album_cache_jobs SET state = ?, last_error = ?, updated_at = ? WHERE album_key = ?`,
		normalizeAlbumJobState(state), strings.TrimSpace(lastErr), s.now().Unix(), strings.TrimSpace(albumKey))
	return err
}

// SetJobSourceResolved persists the logical source chosen by the warm planner on the
// durable job row (projection fields only; the stored hint hashes are left untouched
// except for the resolved primary info hash).
func (s *AlbumCacheStore) SetJobSourceResolved(ctx context.Context, albumKey string, plan AlbumWarmPlan) error {
	if s == nil || s.db == nil {
		return errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	mixed := 0
	if plan.Mixed {
		mixed = 1
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE album_cache_jobs
		SET source_info_hash = CASE WHEN ? <> '' THEN ? ELSE source_info_hash END,
		    source_visibility = ?, source_tier = ?, source_release = ?, source_mixed = ?,
		    updated_at = ?
		WHERE album_key = ?`,
		strings.ToLower(strings.TrimSpace(plan.InfoHash)), strings.ToLower(strings.TrimSpace(plan.InfoHash)),
		strings.TrimSpace(plan.SourceVisibility), plan.SourceTier, strings.TrimSpace(plan.SourceRelease),
		mixed, s.now().Unix(), strings.TrimSpace(albumKey))
	return err
}

// SetTrackState updates one track row.
func (s *AlbumCacheStore) SetTrackState(ctx context.Context, albumKey, trackKey, state string, bytesDone, bytesTotal int64, lastErr string) error {
	if s == nil || s.db == nil {
		return errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE album_cache_tracks
		SET state = ?, bytes_done = ?, bytes_total = ?, last_error = ?, updated_at = ?
		WHERE album_key = ? AND track_key = ?`,
		normalizeAlbumTrackState(state), bytesDone, bytesTotal, strings.TrimSpace(lastErr),
		s.now().Unix(), strings.TrimSpace(albumKey), strings.TrimSpace(trackKey))
	if err != nil {
		return err
	}
	return s.refreshJobProgress(ctx, albumKey)
}

// AddTracks inserts tracks discovered by the worker (album MBID tracklist).
func (s *AlbumCacheStore) AddTracks(ctx context.Context, albumKey string, tracks []OfflineTrackSpec) error {
	if s == nil || s.db == nil {
		return errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now().Unix()
	added := 0
	for i, tr := range tracks {
		spec := normalizeOfflineTrackSpec(tr)
		if spec.TrackKey == "" {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO album_cache_tracks (album_key, track_key, title, artist, track_no, state, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(album_key, track_key) DO NOTHING`,
			albumKey, spec.TrackKey, spec.Title, spec.ArtistName, i+1, AlbumTrackStateQueued, now)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE album_cache_jobs SET total_tracks = (SELECT COUNT(1) FROM album_cache_tracks WHERE album_key = ?),
			updated_at = ? WHERE album_key = ?`, albumKey, now, albumKey); err != nil {
		return err
	}
	_ = added
	return tx.Commit()
}

func (s *AlbumCacheStore) refreshJobProgress(ctx context.Context, albumKey string) error {
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE album_cache_jobs SET
			total_tracks = (SELECT COUNT(1) FROM album_cache_tracks WHERE album_key = ?),
			completed_tracks = (SELECT COUNT(1) FROM album_cache_tracks WHERE album_key = ? AND state = ?),
			failed_tracks = (SELECT COUNT(1) FROM album_cache_tracks WHERE album_key = ? AND state = ?),
			bytes_done = (SELECT COALESCE(SUM(bytes_done), 0) FROM album_cache_tracks WHERE album_key = ?),
			bytes_total = (SELECT COALESCE(SUM(bytes_total), 0) FROM album_cache_tracks WHERE album_key = ?),
			updated_at = ?
		WHERE album_key = ?`,
		albumKey, albumKey, AlbumTrackStateWarmed, albumKey, AlbumTrackStateError,
		albumKey, albumKey, s.now().Unix(), albumKey)
	return err
}

// Cancel marks a job canceled and its pending tracks canceled.
func (s *AlbumCacheStore) Cancel(ctx context.Context, albumKey string) error {
	if s == nil || s.db == nil {
		return errors.New("album cache store is not initialized")
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	if _, err := s.db.sqlDB.ExecContext(ctx, `UPDATE album_cache_jobs SET state = ?, updated_at = ? WHERE album_key = ?`, AlbumCacheStateCanceled, now, albumKey); err != nil {
		return err
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE album_cache_tracks SET state = ?, updated_at = ?
		WHERE album_key = ? AND state IN (?, ?)`,
		AlbumTrackStateCanceled, now, albumKey, AlbumTrackStateQueued, AlbumTrackStateWarming)
	return err
}

// ResetInterrupted marks crashed running jobs back to queued.
func (s *AlbumCacheStore) ResetInterrupted(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	ctx = defaultCtx(ctx)
	if _, err := s.db.sqlDB.ExecContext(ctx, `UPDATE album_cache_jobs SET state = ? WHERE state = ?`, AlbumCacheStateQueued, AlbumCacheStateRunning); err != nil {
		return err
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `UPDATE album_cache_tracks SET state = ? WHERE state = ?`, AlbumTrackStateQueued, AlbumTrackStateWarming)
	return err
}

// Sweep removes completed jobs older than 24h and expired job rows.
func (s *AlbumCacheStore) Sweep(ctx context.Context) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	res, err := s.db.sqlDB.ExecContext(ctx, `
		DELETE FROM album_cache_jobs
		WHERE (state = ? AND updated_at < ?) OR (expires_at > 0 AND expires_at < ?)`,
		AlbumCacheStateDone, now-86400, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func normalizeAlbumJobState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AlbumCacheStateRunning, AlbumCacheStateDone, AlbumCacheStateError, AlbumCacheStateCanceled:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return AlbumCacheStateQueued
	}
}

func normalizeAlbumTrackState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AlbumTrackStateWarming, AlbumTrackStateWarmed, AlbumTrackStateSkippedPinned, AlbumTrackStateError, AlbumTrackStateCanceled:
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return AlbumTrackStateQueued
	}
}

func normalizeOfflineTrackSpec(tr OfflineTrackSpec) OfflineTrackSpec {
	tr.TrackKey = strings.TrimSpace(tr.TrackKey)
	tr.RecordingMBID = strings.TrimSpace(tr.RecordingMBID)
	tr.Title = strings.TrimSpace(tr.Title)
	tr.ArtistName = strings.TrimSpace(tr.ArtistName)
	tr.AlbumTitle = strings.TrimSpace(tr.AlbumTitle)
	if tr.TrackKey == "" {
		tr.TrackKey = CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
	}
	return tr
}

// AlbumWarmSource resolves a playable loopback URL for one track.
type AlbumWarmSource interface {
	ResolveWarmURL(ctx context.Context, track OfflineTrackSpec) (string, error)
}

// AlbumTracklistProvider resolves canonical album tracks by MusicBrainz release-group MBID.
type AlbumTracklistProvider interface {
	AlbumTracks(ctx context.Context, albumMBID string) ([]OfflineTrackSpec, error)
}

// AlbumCacheManager runs the durable album auto-cache queue with one worker.
type AlbumCacheManager struct {
	store       *AlbumCacheStore
	warmer      AlbumWarmSource
	tracklists  AlbumTracklistProvider
	planner     AlbumWarmPlanner
	isPinned    func(ctx context.Context, spec OfflineTrackSpec) (bool, error)
	policy      func() (offline bool, metered bool)
	pinBusy     func() bool
	albumActive func(albumKey, albumMBID string) bool
	emit        func(eventType string, payload any)
	httpClient  *http.Client
	enabled     func() bool

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	sources map[string]albumCacheEventSource
	wake    chan struct{}
	ctx     context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup
}

// NewAlbumCacheManager creates the manager; Start must be called.
func NewAlbumCacheManager(store *AlbumCacheStore, warmer AlbumWarmSource) *AlbumCacheManager {
	return &AlbumCacheManager{
		store:      store,
		warmer:     warmer,
		cancels:    make(map[string]context.CancelFunc),
		sources:    make(map[string]albumCacheEventSource),
		wake:       make(chan struct{}, 1),
		httpClient: &http.Client{Timeout: 0},
	}
}

// WithTracklists sets the canonical tracklist provider.
func (m *AlbumCacheManager) WithTracklists(p AlbumTracklistProvider) *AlbumCacheManager {
	m.tracklists = p
	return m
}

// WithSourcePlanner sets the coherent album warm planner used for auto-origin jobs.
// Manual jobs and managers without a planner keep the legacy per-track warm path.
func (m *AlbumCacheManager) WithSourcePlanner(p AlbumWarmPlanner) *AlbumCacheManager {
	m.planner = p
	return m
}

// WithPinLookup sets the offline pin check.
func (m *AlbumCacheManager) WithPinLookup(fn func(ctx context.Context, spec OfflineTrackSpec) (bool, error)) *AlbumCacheManager {
	m.isPinned = fn
	return m
}

// WithPolicy sets the network policy provider.
func (m *AlbumCacheManager) WithPolicy(fn func() (offline bool, metered bool)) *AlbumCacheManager {
	m.policy = fn
	return m
}

// WithPinPriority sets a callback that reports whether user pinning is active.
func (m *AlbumCacheManager) WithPinPriority(fn func() bool) *AlbumCacheManager {
	m.pinBusy = fn
	return m
}

// WithAlbumActiveCheck sets a callback that reports whether an explicit user
// album download is currently active for the album (UI M88 D7). Auto-cache
// defers cleanly before planning or touching any track while it returns true.
func (m *AlbumCacheManager) WithAlbumActiveCheck(fn func(albumKey, albumMBID string) bool) *AlbumCacheManager {
	m.albumActive = fn
	return m
}

// WithEmitter sets the push-event emitter.
func (m *AlbumCacheManager) WithEmitter(fn func(string, any)) *AlbumCacheManager {
	m.emit = fn
	return m
}

// WithEnabled sets a live enabled predicate (playback.album_auto_cache).
func (m *AlbumCacheManager) WithEnabled(fn func() bool) *AlbumCacheManager {
	m.enabled = fn
	return m
}

// WithHTTPClient overrides the warm-reading HTTP client (tests).
func (m *AlbumCacheManager) WithHTTPClient(c *http.Client) *AlbumCacheManager {
	if c != nil {
		m.httpClient = c
	}
	return m
}

// Start launches the worker and crash recovery.
func (m *AlbumCacheManager) Start(ctx context.Context) {
	if m == nil || m.store == nil {
		return
	}
	m.mu.Lock()
	if m.stop != nil {
		m.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.ctx = runCtx
	m.stop = cancel
	m.wg.Add(1)
	m.mu.Unlock()
	_ = m.store.ResetInterrupted(runCtx)
	_, _ = m.store.Sweep(runCtx)
	go m.loop(runCtx)
}

// Stop cancels the worker.
func (m *AlbumCacheManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	cancel := m.stop
	m.stop = nil
	for key, c := range m.cancels {
		c()
		delete(m.cancels, key)
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()
}

// Kick wakes the worker (after an enqueue).
func (m *AlbumCacheManager) Kick() {
	if m == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *AlbumCacheManager) loop(ctx context.Context) {
	defer m.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		}
		for {
			job, ok, err := m.store.NextQueuedJob(ctx)
			if err != nil || !ok {
				break
			}
			m.runJob(ctx, job)
		}
	}
}

func (m *AlbumCacheManager) albumDownloadActive(job AlbumCacheJob) bool {
	if m == nil {
		return false
	}
	if m.albumActive != nil && m.albumActive(job.AlbumKey, job.AlbumMBID) {
		return true
	}
	if m.pinBusy != nil && m.pinBusy() {
		return true
	}
	return false
}

func (m *AlbumCacheManager) deferForUserDownload(ctx context.Context, albumKey string) {
	_ = m.store.SetJobState(ctx, albumKey, AlbumCacheStateQueued, "deferred_user_download")
	m.emitUpdate(albumKey, "deferred", "deferred_user_download", 0, 0)
	sleepContext(ctx, 250*time.Millisecond)
}

func (m *AlbumCacheManager) runJob(ctx context.Context, job AlbumCacheJob) {
	if m.policy != nil {
		offline, metered := m.policy()
		if offline {
			_ = m.store.SetJobState(ctx, job.AlbumKey, AlbumCacheStateQueued, "offline")
			m.emitUpdate(job.AlbumKey, "deferred", "offline", 0, 0)
			sleepContext(ctx, 20*time.Second)
			return
		}
		if metered {
			_ = m.store.SetJobState(ctx, job.AlbumKey, AlbumCacheStateQueued, "deferred_metered")
			m.emitUpdate(job.AlbumKey, "deferred", "deferred_metered", 0, 0)
			sleepContext(ctx, 20*time.Second)
			return
		}
	}

	// UI M21 (C5): the enabled policy is checked at job start for auto jobs only.
	// A disabled auto job performs no track work and never blocks the single worker;
	// a later play re-queues it through EnqueueAuto. Manual jobs are never gated.
	if job.Origin == AlbumCacheOriginAuto && m.enabled != nil && !m.enabled() {
		_ = m.store.SetJobState(ctx, job.AlbumKey, AlbumCacheStateError, AlbumCacheAutoDisabledError)
		m.emitUpdate(job.AlbumKey, AlbumCacheStateError, AlbumCacheAutoDisabledError, 0, 0)
		return
	}

	// UI M88 D7: never plan or start work while an explicit user album download
	// (offline pin, YouTube, or Debrid cloud) or a user pin is active.
	if m.albumDownloadActive(job) {
		m.deferForUserDownload(ctx, job.AlbumKey)
		return
	}

	jobCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.cancels[job.AlbumKey] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.cancels, job.AlbumKey)
		m.mu.Unlock()
	}()

	m.setEventSource(job.AlbumKey, albumCacheEventSource{
		Origin: job.Origin, Release: job.SourceRelease, Tier: job.SourceTier,
		Visibility: job.SourceVisibility, Mixed: job.SourceMixed,
	})
	defer m.clearEventSource(job.AlbumKey)

	_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateRunning, "")
	m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)

	tracks, err := m.store.Tracks(jobCtx, job.AlbumKey)
	var providedSpecs []OfflineTrackSpec
	if err == nil && len(tracks) == 0 && strings.TrimSpace(job.AlbumMBID) != "" && m.tracklists != nil {
		mbidCtx, mbidCancel := context.WithTimeout(jobCtx, 10*time.Second)
		providedSpecs, err = m.tracklists.AlbumTracks(mbidCtx, job.AlbumMBID)
		mbidCancel()
		if err != nil {
			_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateError, "tracklist unavailable")
			m.emitUpdate(job.AlbumKey, AlbumCacheStateError, "tracklist unavailable", 0, 0)
			return
		}
		_ = m.store.AddTracks(jobCtx, job.AlbumKey, providedSpecs)
		tracks, err = m.store.Tracks(jobCtx, job.AlbumKey)
	}
	if err != nil || len(tracks) == 0 {
		_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateError, "no tracks")
		m.emitUpdate(job.AlbumKey, AlbumCacheStateError, "no tracks", 0, 0)
		return
	}
	specs := albumCacheWarmSpecs(providedSpecs, tracks, job)

	// UI M88 D7: re-check right before PlanAlbumWarm because a user download may
	// have started while the tracklist was being fetched.
	if m.albumDownloadActive(job) {
		m.deferForUserDownload(jobCtx, job.AlbumKey)
		return
	}

	// The coherent planner is used only for auto-origin jobs. Manual jobs keep the
	// legacy per-track warm path; auto jobs never fall back to it.
	var plan *AlbumWarmPlan
	if m.planner != nil && job.Origin == AlbumCacheOriginAuto {
		planned, perr := m.planner.PlanAlbumWarm(jobCtx, AlbumWarmPlanRequest{
			AlbumKey: job.AlbumKey, AlbumMBID: job.AlbumMBID, ArtistName: job.ArtistName,
			AlbumTitle: job.AlbumTitle, Tracks: specs, Hint: job.SourceHint(),
		})
		if perr != nil {
			if jobCtx.Err() != nil {
				// Canceled: never overwrite the canceled state with an error.
				return
			}
			reason := "source_resolve_failed"
			if errors.Is(perr, ErrAlbumWarmNoSource) {
				reason = "no_source"
			}
			_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateError, reason)
			m.emitUpdate(job.AlbumKey, AlbumCacheStateError, reason, 0, 0)
			return
		}
		plan = &planned
		if serr := m.store.SetJobSourceResolved(jobCtx, job.AlbumKey, planned); serr == nil {
			m.setEventSource(job.AlbumKey, albumCacheEventSource{
				Origin: job.Origin, Release: planned.SourceRelease, Tier: planned.SourceTier,
				Visibility: planned.SourceVisibility, Mixed: planned.Mixed,
			})
		}
		m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
	}

	failed := 0
	unmatched := 0
	sourceFailed := false
	consecutive := 0
	for idx := 0; idx < len(tracks); idx++ {
		tr := tracks[idx]
		if jobCtx.Err() != nil {
			return
		}
		if tr.State != AlbumTrackStateQueued {
			continue
		}
		if m.albumDownloadActive(job) {
			m.deferForUserDownload(jobCtx, job.AlbumKey)
			return
		}
		if m.policy != nil {
			offline, metered := m.policy()
			if offline || metered {
				_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateQueued, "deferred")
				m.emitUpdate(job.AlbumKey, "deferred", "deferred", 0, 0)
				sleepContext(ctx, 20*time.Second)
				return
			}
		}
		spec := albumCacheTrackSpec(tr, job)
		if m.isPinned != nil {
			if pinned, _ := m.isPinned(jobCtx, spec); pinned {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateSkippedPinned, 0, 0, "")
				m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
				continue
			}
		}

		if plan == nil {
			// Legacy per-track warm path (manual jobs or no planner configured).
			if m.warmer == nil {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, "no warmer")
				failed++
				continue
			}
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarming, 0, 0, "")
			urlStr, rerr := m.warmer.ResolveWarmURL(jobCtx, spec)
			if rerr != nil {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, "resolve failed")
				failed++
				continue
			}
			if isLocalWarmURL(urlStr) {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarmed, 0, 0, "")
				continue
			}
			var written int64
			werr := m.warmURL(jobCtx, urlStr, func(n int64) {
				written = n
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarming, n, 0, "")
				m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", n, 0)
			})
			if werr != nil {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, written, 0, "warm failed")
				failed++
				continue
			}
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarmed, written, written, "")
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", written, written)
			continue
		}

		target, ok := plan.Targets[tr.TrackKey]
		if !ok || target.Open == nil {
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, "unmatched")
			unmatched++
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
			continue
		}
		_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarming, 0, 0, "")
		m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
		// Milestone 27: album auto-cache pins content in the daemon's unified
		// library when available; the HTTP warm path is only a fallback for an
		// older/unsupported daemon.
		if target.Pin != nil {
			if item, pinErr := target.Pin(jobCtx, spec, OfflineScopeAlbum, job.AlbumKey); pinErr == nil && item != nil && item.State != "missing" {
				size := item.SizeBytes
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarmed, size, size, "")
				m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", size, size)
				consecutive = 0
				continue
			}
		}
		src, oerr := target.Open(jobCtx, spec)
		if oerr != nil {
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, "open_failed")
			failed++
			consecutive++
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
			if consecutive >= albumCacheMaxConsecutiveFailures {
				m.failRemainingTracks(jobCtx, job.AlbumKey, tracks[idx+1:], "source_failed")
				sourceFailed = true
				break
			}
			continue
		}
		urlStr := ""
		if src != nil {
			urlStr = strings.TrimSpace(src.StreamURL)
		}
		if urlStr != "" && !isLocalWarmURL(urlStr) && !IsLoopbackStreamURL(urlStr) {
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, "unsafe_url")
			failed++
			consecutive++
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
			if consecutive >= albumCacheMaxConsecutiveFailures {
				m.failRemainingTracks(jobCtx, job.AlbumKey, tracks[idx+1:], "source_failed")
				sourceFailed = true
				break
			}
			continue
		}
		if isLocalWarmURL(urlStr) {
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarmed, 0, 0, "")
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
			consecutive = 0
			continue
		}
		var written int64
		werr := m.warmURL(jobCtx, urlStr, func(n int64) {
			written = n
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarming, n, 0, "")
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", n, 0)
		})
		if werr != nil {
			_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateError, written, 0, "warm_failed")
			failed++
			consecutive++
			m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", written, 0)
			if consecutive >= albumCacheMaxConsecutiveFailures {
				m.failRemainingTracks(jobCtx, job.AlbumKey, tracks[idx+1:], "source_failed")
				sourceFailed = true
				break
			}
			continue
		}
		_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateWarmed, written, written, "")
		m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", written, written)
		consecutive = 0
	}

	finalState := AlbumCacheStateDone
	lastErr := ""
	switch {
	case sourceFailed:
		finalState = AlbumCacheStateError
		lastErr = "source_failed"
	case failed > 0:
		finalState = AlbumCacheStateError
		lastErr = "some tracks failed"
	case unmatched > 0:
		finalState = AlbumCacheStateError
		lastErr = "unmatched_tracks"
	}
	_ = m.store.SetJobState(jobCtx, job.AlbumKey, finalState, lastErr)
	m.emitUpdate(job.AlbumKey, finalState, lastErr, 0, 0)
}

// albumCacheTrackSpec synthesizes an OfflineTrackSpec from a persisted track row.
func albumCacheTrackSpec(tr AlbumCacheTrack, job AlbumCacheJob) OfflineTrackSpec {
	spec := OfflineTrackSpec{
		TrackKey: strings.TrimSpace(tr.TrackKey), Title: tr.Title, ArtistName: tr.Artist,
		AlbumTitle: job.AlbumTitle,
	}
	if isUUIDShape(spec.TrackKey) {
		spec.RecordingMBID = spec.TrackKey
	}
	return spec
}

// albumCacheWarmSpecs keeps the in-memory canonical tracklist (when the worker just
// fetched it) aligned with the persisted track rows, without an extra metadata call.
func albumCacheWarmSpecs(provided []OfflineTrackSpec, tracks []AlbumCacheTrack, job AlbumCacheJob) []OfflineTrackSpec {
	byKey := make(map[string]OfflineTrackSpec, len(provided))
	order := make([]string, 0, len(provided))
	for _, spec := range provided {
		spec = normalizeOfflineTrackSpec(spec)
		if spec.TrackKey == "" {
			continue
		}
		if spec.AlbumTitle == "" {
			spec.AlbumTitle = job.AlbumTitle
		}
		if _, ok := byKey[spec.TrackKey]; !ok {
			order = append(order, spec.TrackKey)
		}
		byKey[spec.TrackKey] = spec
	}
	seen := make(map[string]bool, len(tracks))
	out := make([]OfflineTrackSpec, 0, len(tracks)+len(order))
	for _, tr := range tracks {
		key := strings.TrimSpace(tr.TrackKey)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if spec, ok := byKey[key]; ok {
			out = append(out, spec)
			continue
		}
		out = append(out, albumCacheTrackSpec(tr, job))
	}
	for _, key := range order {
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, byKey[key])
	}
	return out
}

// failRemainingTracks marks still-queued tracks of an aborted plan with a stable code.
func (m *AlbumCacheManager) failRemainingTracks(ctx context.Context, albumKey string, remaining []AlbumCacheTrack, code string) {
	for _, tr := range remaining {
		if tr.State != AlbumTrackStateQueued {
			continue
		}
		_ = m.store.SetTrackState(ctx, albumKey, tr.TrackKey, AlbumTrackStateError, 0, 0, code)
	}
}

func isLocalWarmURL(raw string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	return u.Scheme == "file" || u.Scheme == ""
}

// warmURL reads a loopback stream to EOF at a low rate (~1.5 MiB/s) so album caching
// cannot starve user playback. Progress is reported at most every MiB.
func (m *AlbumCacheManager) warmURL(ctx context.Context, rawURL string, onProgress func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("warm stream status %d", resp.StatusCode)
	}

	const chunk = 32 * 1024
	const rateBytesPerSec = 1536 * 1024
	start := time.Now()
	var total int64
	lastReport := int64(0)
	buf := make([]byte, chunk)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			if total-lastReport >= 1<<20 {
				lastReport = total
				if onProgress != nil {
					onProgress(total)
				}
			}
			// Throttle to the target rate without allocating timers per chunk.
			expected := time.Duration(float64(total) / float64(rateBytesPerSec) * float64(time.Second))
			if elapsed := time.Since(start); expected > elapsed {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(expected - elapsed):
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				if onProgress != nil {
					onProgress(total)
				}
				return nil
			}
			return rerr
		}
	}
}

func sleepContext(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// albumCacheEventSource is the privacy-safe source projection carried by cache.album.updated.
// It deliberately omits hashes, pieces root and group id.
type albumCacheEventSource struct {
	Origin     string
	Release    string
	Tier       int
	Visibility string
	Mixed      bool
}

func (m *AlbumCacheManager) setEventSource(albumKey string, src albumCacheEventSource) {
	m.mu.Lock()
	if m.sources == nil {
		m.sources = make(map[string]albumCacheEventSource)
	}
	m.sources[albumKey] = src
	m.mu.Unlock()
}

func (m *AlbumCacheManager) clearEventSource(albumKey string) {
	m.mu.Lock()
	delete(m.sources, albumKey)
	m.mu.Unlock()
}

func (m *AlbumCacheManager) emitUpdate(albumKey, state, lastErr string, bytesDone, bytesTotal int64) {
	if m.emit == nil {
		return
	}
	payload := map[string]any{
		"album_key":   albumKey,
		"state":       state,
		"last_error":  lastErr,
		"bytes_done":  bytesDone,
		"bytes_total": bytesTotal,
	}
	m.mu.Lock()
	src, ok := m.sources[albumKey]
	m.mu.Unlock()
	if ok {
		payload["origin"] = src.Origin
		payload["source_release"] = src.Release
		payload["source_tier"] = src.Tier
		payload["source_visibility"] = src.Visibility
		payload["source_mixed"] = src.Mixed
	}
	m.emit("cache.album.updated", payload)
}

// StatusItem is the JSON projection for cache.album.status.
type AlbumCacheStatusItem struct {
	AlbumKey         string `json:"album_key"`
	State            string `json:"state"`
	TotalTracks      int    `json:"total_tracks"`
	CompletedTracks  int    `json:"completed_tracks"`
	FailedTracks     int    `json:"failed_tracks"`
	BytesDone        int64  `json:"bytes_done"`
	BytesTotal       int64  `json:"bytes_total"`
	LastError        string `json:"last_error"`
	UpdatedAt        int64  `json:"updated_at_unix"`
	Origin           string `json:"origin"`
	SourceRelease    string `json:"source_release"`
	SourceTier       int    `json:"source_tier"`
	SourceVisibility string `json:"source_visibility"`
	SourceMixed      bool   `json:"source_mixed"`
}

// Status returns jobs as JSON items.
func (m *AlbumCacheManager) Status(ctx context.Context, albumKey string) ([]AlbumCacheStatusItem, error) {
	if m == nil || m.store == nil {
		return nil, nil
	}
	jobs, err := m.store.ListJobs(ctx, albumKey)
	if err != nil {
		return nil, err
	}
	out := make([]AlbumCacheStatusItem, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, AlbumCacheStatusItem{
			AlbumKey: j.AlbumKey, State: j.State, TotalTracks: j.TotalTracks,
			CompletedTracks: j.CompletedTracks, FailedTracks: j.FailedTracks,
			BytesDone: j.BytesDone, BytesTotal: j.BytesTotal, LastError: j.LastError, UpdatedAt: j.UpdatedAt,
			Origin: j.Origin, SourceRelease: j.SourceRelease, SourceTier: j.SourceTier,
			SourceVisibility: j.SourceVisibility, SourceMixed: j.SourceMixed,
		})
	}
	return out, nil
}

// RecentSourceJobs exposes the bounded recent source rows for the Transfers
// upload identity index (UI M61.1). It never returns status payloads.
func (m *AlbumCacheManager) RecentSourceJobs(ctx context.Context, limit int) ([]AlbumCacheJob, error) {
	if m == nil || m.store == nil {
		return nil, nil
	}
	return m.store.ListRecentSourceJobs(ctx, limit)
}

// Cancel cancels a running job and marks it canceled.
func (m *AlbumCacheManager) Cancel(ctx context.Context, albumKey string) error {
	if m == nil || m.store == nil {
		return errors.New("album cache manager is not initialized")
	}
	m.mu.Lock()
	if cancel, ok := m.cancels[albumKey]; ok {
		cancel()
		delete(m.cancels, albumKey)
	}
	m.mu.Unlock()
	return m.store.Cancel(ctx, albumKey)
}

// Enqueue is a convenience wrapper that stores a job and wakes the worker.
func (m *AlbumCacheManager) Enqueue(ctx context.Context, job AlbumCacheJob, tracks []OfflineTrackSpec) (bool, error) {
	if m == nil || m.store == nil {
		return false, errors.New("album cache manager is not initialized")
	}
	created, err := m.store.Enqueue(ctx, job, tracks)
	if err != nil {
		return false, err
	}
	m.Kick()
	return created, nil
}

// EnqueueAuto stores or re-queues an auto-origin job and only kicks the worker when
// the job was created or actually re-queued (dedupe/cooldown no-ops never wake it).
func (m *AlbumCacheManager) EnqueueAuto(ctx context.Context, job AlbumCacheJob, hint AlbumSourceHint) (created, requeued bool, err error) {
	if m == nil || m.store == nil {
		return false, false, errors.New("album cache manager is not initialized")
	}
	created, requeued, err = m.store.EnqueueAuto(ctx, job, hint)
	if err != nil {
		return false, false, err
	}
	if created || requeued {
		m.Kick()
	}
	return created, requeued, nil
}

// Store exposes the store (tests).
func (m *AlbumCacheManager) Store() *AlbumCacheStore { return m.store }
