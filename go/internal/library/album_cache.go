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
			    updated_at = ?, expires_at = ?, last_error = ''
			WHERE album_key = ?`,
			AlbumCacheStateQueued, job.AlbumMBID, job.AlbumMBID, job.ArtistName, job.ArtistName,
			job.AlbumTitle, job.AlbumTitle, now, now+7*86400, job.AlbumKey); err != nil {
			return false, fmt.Errorf("requeue album cache job: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO album_cache_jobs
				(album_key, album_mbid, artist_name, album_title, state, enqueued_at, updated_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			job.AlbumKey, job.AlbumMBID, job.ArtistName, job.AlbumTitle, AlbumCacheStateQueued, now, now, now+7*86400); err != nil {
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
		SELECT album_key, album_mbid, artist_name, album_title, state, total_tracks,
		       completed_tracks, failed_tracks, bytes_done, bytes_total, enqueued_at, updated_at, expires_at, last_error
		FROM album_cache_jobs WHERE state = ? ORDER BY enqueued_at ASC LIMIT 1`, AlbumCacheStateQueued)
	var job AlbumCacheJob
	err := row.Scan(&job.AlbumKey, &job.AlbumMBID, &job.ArtistName, &job.AlbumTitle, &job.State,
		&job.TotalTracks, &job.CompletedTracks, &job.FailedTracks, &job.BytesDone, &job.BytesTotal,
		&job.EnqueuedAt, &job.UpdatedAt, &job.ExpiresAt, &job.LastError)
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
		SELECT album_key, album_mbid, artist_name, album_title, state, total_tracks,
		       completed_tracks, failed_tracks, bytes_done, bytes_total, enqueued_at, updated_at, expires_at, last_error
		FROM album_cache_jobs WHERE album_key = ?`, strings.TrimSpace(albumKey))
	var job AlbumCacheJob
	err := row.Scan(&job.AlbumKey, &job.AlbumMBID, &job.ArtistName, &job.AlbumTitle, &job.State,
		&job.TotalTracks, &job.CompletedTracks, &job.FailedTracks, &job.BytesDone, &job.BytesTotal,
		&job.EnqueuedAt, &job.UpdatedAt, &job.ExpiresAt, &job.LastError)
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
	query := `SELECT album_key, album_mbid, artist_name, album_title, state, total_tracks,
	       completed_tracks, failed_tracks, bytes_done, bytes_total, enqueued_at, updated_at, expires_at, last_error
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
		var job AlbumCacheJob
		if err := rows.Scan(&job.AlbumKey, &job.AlbumMBID, &job.ArtistName, &job.AlbumTitle, &job.State,
			&job.TotalTracks, &job.CompletedTracks, &job.FailedTracks, &job.BytesDone, &job.BytesTotal,
			&job.EnqueuedAt, &job.UpdatedAt, &job.ExpiresAt, &job.LastError); err != nil {
			return nil, fmt.Errorf("scan album cache job: %w", err)
		}
		out = append(out, job)
	}
	return out, rows.Err()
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
	store      *AlbumCacheStore
	warmer     AlbumWarmSource
	tracklists AlbumTracklistProvider
	isPinned   func(ctx context.Context, spec OfflineTrackSpec) (bool, error)
	policy     func() (offline bool, metered bool)
	pinBusy    func() bool
	emit       func(eventType string, payload any)
	httpClient *http.Client
	enabled    func() bool

	mu      sync.Mutex
	cancels map[string]context.CancelFunc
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
		wake:       make(chan struct{}, 1),
		httpClient: &http.Client{Timeout: 0},
	}
}

// WithTracklists sets the canonical tracklist provider.
func (m *AlbumCacheManager) WithTracklists(p AlbumTracklistProvider) *AlbumCacheManager {
	m.tracklists = p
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

	_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateRunning, "")
	m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)

	tracks, err := m.store.Tracks(jobCtx, job.AlbumKey)
	if err == nil && len(tracks) == 0 && strings.TrimSpace(job.AlbumMBID) != "" && m.tracklists != nil {
		mbidCtx, mbidCancel := context.WithTimeout(jobCtx, 10*time.Second)
		specs, terr := m.tracklists.AlbumTracks(mbidCtx, job.AlbumMBID)
		mbidCancel()
		if terr != nil {
			_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateError, "tracklist unavailable")
			m.emitUpdate(job.AlbumKey, AlbumCacheStateError, "tracklist unavailable", 0, 0)
			return
		}
		_ = m.store.AddTracks(jobCtx, job.AlbumKey, specs)
		tracks, err = m.store.Tracks(jobCtx, job.AlbumKey)
	}
	if err != nil || len(tracks) == 0 {
		_ = m.store.SetJobState(jobCtx, job.AlbumKey, AlbumCacheStateError, "no tracks")
		m.emitUpdate(job.AlbumKey, AlbumCacheStateError, "no tracks", 0, 0)
		return
	}

	failed := 0
	for _, tr := range tracks {
		if jobCtx.Err() != nil {
			return
		}
		if tr.State != AlbumTrackStateQueued {
			continue
		}
		if m.pinBusy != nil {
			for m.pinBusy() && jobCtx.Err() == nil {
				sleepContext(jobCtx, 500*time.Millisecond)
			}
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
		spec := OfflineTrackSpec{
			TrackKey: tr.TrackKey, Title: tr.Title, ArtistName: tr.Artist,
			AlbumTitle: job.AlbumTitle,
		}
		if m.isPinned != nil {
			if pinned, _ := m.isPinned(jobCtx, spec); pinned {
				_ = m.store.SetTrackState(jobCtx, job.AlbumKey, tr.TrackKey, AlbumTrackStateSkippedPinned, 0, 0, "")
				m.emitUpdate(job.AlbumKey, AlbumCacheStateRunning, "", 0, 0)
				continue
			}
		}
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
	}

	finalState := AlbumCacheStateDone
	lastErr := ""
	if failed > 0 {
		finalState = AlbumCacheStateError
		lastErr = "some tracks failed"
	}
	_ = m.store.SetJobState(jobCtx, job.AlbumKey, finalState, lastErr)
	m.emitUpdate(job.AlbumKey, finalState, lastErr, 0, 0)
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

func (m *AlbumCacheManager) emitUpdate(albumKey, state, lastErr string, bytesDone, bytesTotal int64) {
	if m.emit == nil {
		return
	}
	m.emit("cache.album.updated", map[string]any{
		"album_key":   albumKey,
		"state":       state,
		"last_error":  lastErr,
		"bytes_done":  bytesDone,
		"bytes_total": bytesTotal,
	})
}

// StatusItem is the JSON projection for cache.album.status.
type AlbumCacheStatusItem struct {
	AlbumKey        string `json:"album_key"`
	State           string `json:"state"`
	TotalTracks     int    `json:"total_tracks"`
	CompletedTracks int    `json:"completed_tracks"`
	FailedTracks    int    `json:"failed_tracks"`
	BytesDone       int64  `json:"bytes_done"`
	BytesTotal      int64  `json:"bytes_total"`
	LastError       string `json:"last_error"`
	UpdatedAt       int64  `json:"updated_at_unix"`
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
		})
	}
	return out, nil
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

// Store exposes the store (tests).
func (m *AlbumCacheManager) Store() *AlbumCacheStore { return m.store }
