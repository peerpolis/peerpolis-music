package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Debrid cloud job states. These are the only values persisted in debrid_cloud_jobs.status.
const (
	DebridCloudQueued      = "queued"
	DebridCloudDownloading = "downloading"
	DebridCloudReady       = "ready"
	DebridCloudError       = "error"
	DebridCloudCanceled    = "canceled"
)

// Debrid cloud job origins. User-origin jobs always claim provider slots
// before automatic ones.
const (
	DebridCloudOriginUser         = "user"
	DebridCloudOriginPlaybackAuto = "playback_auto"
	DebridCloudOriginLocalWarm    = "local_warm"
)

// Debrid cloud handoff states.
const (
	DebridCloudHandoffNone     = "none"
	DebridCloudHandoffQueued   = "queued"
	DebridCloudHandoffRunning  = "running"
	DebridCloudHandoffDone     = "done"
	DebridCloudHandoffError    = "error"
	DebridCloudHandoffCanceled = "canceled"
)

// Debrid cloud job scope modes (UI M92.1). ScopeMode records how the provider-side
// file selection is resolved; it is one of a fixed set of enum strings and never
// carries paths, URLs, magnets or credentials.
const (
	// DebridCloudScopeLegacy is a pre-M58 row (or a direct-store row): the exact
	// UI M58 fail-closed guard applies when SelectedFiles is empty.
	DebridCloudScopeLegacy = ""
	// DebridCloudScopeExplicit means SelectedFiles holds the exact files to cache.
	DebridCloudScopeExplicit = "explicit"
	// DebridCloudScopeAll means the caller explicitly chose "cache every audio file"
	// (full discography); SelectedFiles may stay empty until the provider reports
	// its file list.
	DebridCloudScopeAll = "all"
	// DebridCloudScopeMatchAlbum means the torrent is a valid user-selected source
	// whose album files are resolved by file-list matching (local cache first, then
	// the provider's own server-side file list). Never blindly caches a discography.
	DebridCloudScopeMatchAlbum = "match_album"
)

// NormalizeDebridCloudScopeMode clamps a scope mode to the known enum values.
func NormalizeDebridCloudScopeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DebridCloudScopeExplicit:
		return DebridCloudScopeExplicit
	case DebridCloudScopeAll:
		return DebridCloudScopeAll
	case DebridCloudScopeMatchAlbum:
		return DebridCloudScopeMatchAlbum
	default:
		return DebridCloudScopeLegacy
	}
}

// DebridCloudFile is one selected torrent file. Index is the TORRENT file index
// (InspectExternalTorrent), never a provider-side file id.
type DebridCloudFile struct {
	Index     int32  `json:"index"`
	Path      string `json:"path"`
	SizeBytes uint64 `json:"size_bytes"`
}

// DebridCloudTrack is a non-secret catalog snapshot used to match cached files.
type DebridCloudTrack struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	AlbumTitle    string `json:"album_title,omitempty"`
	TrackNumber   int    `json:"track_number,omitempty"`
	DiscNumber    int    `json:"disc_number,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

// DebridCloudJob is one persisted server-side cache job.
type DebridCloudJob struct {
	JobID                  string
	ProviderID             string
	Origin                 string
	AlbumKey               string
	MappingID              string
	AlbumMBID              string
	AlbumTitle             string
	ArtistName             string
	InfoHash               string
	InfoHashV2             string
	RemoteTorrentID        string
	Status                 string
	WaitReason             string
	HandoffState           string
	HandoffErrorCode       string
	HandoffScopeKey        string
	ProgressPercent        int
	Seeders                int
	SpeedBps               int64
	FileCount              int
	SelectedFiles          []DebridCloudFile
	Tracklist              []DebridCloudTrack
	AutoDownloadAfterCache bool
	// ScopeMode records how the provider-side file selection is resolved (UI M92.1):
	// "" (legacy), "explicit", "all" or "match_album".
	ScopeMode       string
	ErrorCode       string
	ErrorText       string
	Attempts        int
	PollFailures    int
	NextPollAt      int64
	LastPolledAt    int64
	LastProgressAt  int64
	OpenTransferIDs []string
	CreatedAt       int64
	UpdatedAt       int64
	ReadyAt         int64
	TerminalAt      int64
}

// DebridCloudCounts aggregates job states.
type DebridCloudCounts struct {
	Queued      int `json:"queued"`
	Downloading int `json:"downloading"`
	Ready       int `json:"ready"`
	Error       int `json:"error"`
	Canceled    int `json:"canceled"`
	Total       int `json:"total"`
}

// DebridCloudJobFilter filters job listings.
type DebridCloudJobFilter struct {
	Statuses   []string
	ProviderID string
	Limit      int
	Offset     int
}

// DebridCloudJobStore persists cloud-cache jobs. It never stores secrets.
type DebridCloudJobStore struct {
	db  *DB
	now func() time.Time
}

// NewDebridCloudJobStore creates the store backed by db.
func NewDebridCloudJobStore(db *DB) *DebridCloudJobStore {
	return &DebridCloudJobStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

// WithClock overrides the clock for deterministic tests.
func (s *DebridCloudJobStore) WithClock(fn func() time.Time) *DebridCloudJobStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

func newDebridCloudJobID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "dcj_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "dcj_" + hex.EncodeToString(raw[:])
}

func normalizeCloudHash(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func encodeCloudJSON(files []DebridCloudFile) string {
	if len(files) == 0 {
		return "[]"
	}
	b, err := json.Marshal(files)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func encodeCloudTracks(tracks []DebridCloudTrack) string {
	if len(tracks) == 0 {
		return "[]"
	}
	b, err := json.Marshal(tracks)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func encodeCloudStrings(items []string) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if t := strings.TrimSpace(it); t != "" {
			out = append(out, t)
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeCloudFiles(raw string) []DebridCloudFile {
	out := []DebridCloudFile{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []DebridCloudFile{}
	}
	return out
}

func decodeCloudTracks(raw string) []DebridCloudTrack {
	out := []DebridCloudTrack{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []DebridCloudTrack{}
	}
	return out
}

func decodeCloudStrings(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}
	return out
}

func (s *DebridCloudJobStore) ready() error {
	if s == nil || s.db == nil {
		return errors.New("debrid cloud job store is not initialized")
	}
	return nil
}

// Create inserts a job or returns the existing row for (provider_id, info_hash).
// The returned bool reports whether a new row was created.
func (s *DebridCloudJobStore) Create(ctx context.Context, job DebridCloudJob) (DebridCloudJob, bool, error) {
	if err := s.ready(); err != nil {
		return DebridCloudJob{}, false, err
	}
	ctx = defaultCtx(ctx)
	job.ProviderID = strings.TrimSpace(job.ProviderID)
	job.InfoHash = normalizeCloudHash(job.InfoHash)
	job.InfoHashV2 = normalizeCloudHash(job.InfoHashV2)
	if job.ProviderID == "" || len(job.InfoHash) != 40 {
		return DebridCloudJob{}, false, errors.New("provider_id and a 40-char info_hash are required")
	}
	if job.JobID == "" {
		job.JobID = newDebridCloudJobID()
	}
	now := s.now().Unix()
	if job.Status == "" {
		job.Status = DebridCloudQueued
	}
	if job.CreatedAt == 0 {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	if job.Origin == "" {
		job.Origin = DebridCloudOriginUser
	}
	if job.HandoffState == "" {
		job.HandoffState = DebridCloudHandoffNone
	}
	job.ScopeMode = NormalizeDebridCloudScopeMode(job.ScopeMode)
	res, err := s.db.sqlDB.ExecContext(ctx, `
		INSERT INTO debrid_cloud_jobs
			(job_id, provider_id, origin, album_key, mapping_id,
			 album_mbid, album_title, artist_name, info_hash, info_hash_v2,
			 remote_torrent_id, status, wait_reason, handoff_state, handoff_error_code, handoff_scope_key,
			 progress_percent, seeders, speed_bps, file_count, selected_files_json, tracklist_json,
			 auto_download_after_cache, error_code, error_text, attempts, poll_failures, next_poll_at,
			 last_polled_at, last_progress_at, open_transfer_ids_json, created_at, updated_at, ready_at, terminal_at,
			 scope_mode)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', 0, 0, 0, ?, ?, ?, ?, '', '', 0, 0, 0, 0, 0, '[]', ?, ?, 0, 0, ?)
		ON CONFLICT(provider_id, info_hash) DO NOTHING`,
		job.JobID, job.ProviderID, job.Origin, job.AlbumKey, job.MappingID,
		job.AlbumMBID, job.AlbumTitle, job.ArtistName,
		job.InfoHash, job.InfoHashV2, job.RemoteTorrentID, job.Status, job.WaitReason,
		job.HandoffState, job.FileCount, encodeCloudJSON(job.SelectedFiles), encodeCloudTracks(job.Tracklist),
		boolToInt(job.AutoDownloadAfterCache), job.CreatedAt, job.UpdatedAt, job.ScopeMode)
	if err != nil {
		return DebridCloudJob{}, false, fmt.Errorf("create debrid cloud job: %w", err)
	}
	created, _ := res.RowsAffected()
	existing, ok, err := s.FindByProviderHash(ctx, job.ProviderID, job.InfoHash)
	if err != nil {
		return DebridCloudJob{}, false, err
	}
	if !ok {
		return DebridCloudJob{}, false, errors.New("debrid cloud job disappeared after insert")
	}
	return existing, created > 0, nil
}

// Get returns one job by id.
func (s *DebridCloudJobStore) Get(ctx context.Context, jobID string) (DebridCloudJob, error) {
	if err := s.ready(); err != nil {
		return DebridCloudJob{}, err
	}
	ctx = defaultCtx(ctx)
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return DebridCloudJob{}, errors.New("job_id is required")
	}
	row := s.db.sqlDB.QueryRowContext(ctx, cloudJobSelect+` WHERE job_id = ?`, jobID)
	job, err := scanCloudJob(row)
	if err != nil {
		return DebridCloudJob{}, err
	}
	return job, nil
}

const cloudJobSelect = `SELECT job_id, provider_id, origin, album_key, mapping_id,
	album_mbid, album_title, artist_name,
	info_hash, info_hash_v2, remote_torrent_id, status, wait_reason, handoff_state,
	handoff_error_code, handoff_scope_key, progress_percent, seeders, speed_bps, file_count,
	selected_files_json, tracklist_json, auto_download_after_cache, error_code, error_text,
	attempts, poll_failures, next_poll_at, last_polled_at, last_progress_at,
	open_transfer_ids_json, created_at, updated_at, ready_at, terminal_at, scope_mode
	FROM debrid_cloud_jobs`

type cloudRowScanner interface {
	Scan(dest ...any) error
}

func scanCloudJob(row cloudRowScanner) (DebridCloudJob, error) {
	var job DebridCloudJob
	var selected, tracklist, transfers string
	var autoDownload int
	if err := row.Scan(
		&job.JobID, &job.ProviderID, &job.Origin, &job.AlbumKey, &job.MappingID,
		&job.AlbumMBID, &job.AlbumTitle, &job.ArtistName,
		&job.InfoHash, &job.InfoHashV2, &job.RemoteTorrentID, &job.Status, &job.WaitReason,
		&job.HandoffState, &job.HandoffErrorCode, &job.HandoffScopeKey, &job.ProgressPercent,
		&job.Seeders, &job.SpeedBps, &job.FileCount, &selected, &tracklist, &autoDownload,
		&job.ErrorCode, &job.ErrorText, &job.Attempts, &job.PollFailures, &job.NextPollAt,
		&job.LastPolledAt, &job.LastProgressAt, &transfers, &job.CreatedAt, &job.UpdatedAt,
		&job.ReadyAt, &job.TerminalAt, &job.ScopeMode,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridCloudJob{}, ErrDebridCloudJobNotFound
		}
		return DebridCloudJob{}, fmt.Errorf("scan debrid cloud job: %w", err)
	}
	job.AutoDownloadAfterCache = autoDownload != 0
	job.SelectedFiles = decodeCloudFiles(selected)
	job.Tracklist = decodeCloudTracks(tracklist)
	job.OpenTransferIDs = decodeCloudStrings(transfers)
	return job, nil
}

// ErrDebridCloudJobNotFound is returned when no job matches.
var ErrDebridCloudJobNotFound = errors.New("debrid cloud job not found")

// FindByProviderHash returns the job for one provider/hash pair.
func (s *DebridCloudJobStore) FindByProviderHash(ctx context.Context, providerID, infoHash string) (DebridCloudJob, bool, error) {
	if err := s.ready(); err != nil {
		return DebridCloudJob{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, cloudJobSelect+` WHERE provider_id = ? AND info_hash = ?`,
		strings.TrimSpace(providerID), normalizeCloudHash(infoHash))
	job, err := scanCloudJob(row)
	if err != nil {
		if errors.Is(err, ErrDebridCloudJobNotFound) {
			return DebridCloudJob{}, false, nil
		}
		return DebridCloudJob{}, false, err
	}
	return job, true, nil
}

// FindReadyByProviderHash returns the ready job for one provider/hash pair.
func (s *DebridCloudJobStore) FindReadyByProviderHash(ctx context.Context, providerID, infoHash string) (DebridCloudJob, bool, error) {
	job, ok, err := s.FindByProviderHash(ctx, providerID, infoHash)
	if err != nil || !ok || job.Status != DebridCloudReady {
		return DebridCloudJob{}, false, err
	}
	return job, true, nil
}

// FindActiveByHash returns one job for a hash, ordered ready > downloading > queued,
// newest first within a status.
func (s *DebridCloudJobStore) FindActiveByHash(ctx context.Context, infoHash string) (DebridCloudJob, bool, error) {
	if err := s.ready(); err != nil {
		return DebridCloudJob{}, false, err
	}
	ctx = defaultCtx(ctx)
	row := s.db.sqlDB.QueryRowContext(ctx, cloudJobSelect+`
		WHERE info_hash = ? AND status IN ('ready','downloading','queued')
		ORDER BY CASE status WHEN 'ready' THEN 0 WHEN 'downloading' THEN 1 ELSE 2 END,
		         updated_at DESC, job_id ASC LIMIT 1`, normalizeCloudHash(infoHash))
	job, err := scanCloudJob(row)
	if err != nil {
		if errors.Is(err, ErrDebridCloudJobNotFound) {
			return DebridCloudJob{}, false, nil
		}
		return DebridCloudJob{}, false, err
	}
	return job, true, nil
}

// ListByHash returns every job for a hash across providers and statuses.
func (s *DebridCloudJobStore) ListByHash(ctx context.Context, infoHash string) ([]DebridCloudJob, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, cloudJobSelect+`
		WHERE info_hash = ? ORDER BY created_at ASC, job_id ASC`, normalizeCloudHash(infoHash))
	if err != nil {
		return nil, fmt.Errorf("list debrid cloud jobs by hash: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanCloudJobs(rows)
}

// List returns jobs matching the filter.
func (s *DebridCloudJobStore) List(ctx context.Context, f DebridCloudJobFilter) ([]DebridCloudJob, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = defaultCtx(ctx)
	var clauses []string
	var args []any
	if p := strings.TrimSpace(f.ProviderID); p != "" {
		clauses = append(clauses, "provider_id = ?")
		args = append(args, p)
	}
	if len(f.Statuses) > 0 {
		placeholders := make([]string, 0, len(f.Statuses))
		for _, st := range f.Statuses {
			st = strings.TrimSpace(st)
			if !validCloudStatus(st) {
				return nil, fmt.Errorf("invalid status %q", st)
			}
			placeholders = append(placeholders, "?")
			args = append(args, st)
		}
		clauses = append(clauses, "status IN ("+strings.Join(placeholders, ",")+")")
	}
	query := cloudJobSelect
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query += " ORDER BY created_at DESC, job_id ASC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := s.db.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list debrid cloud jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanCloudJobs(rows)
}

func scanCloudJobs(rows *sql.Rows) ([]DebridCloudJob, error) {
	out := make([]DebridCloudJob, 0, 8)
	for rows.Next() {
		job, err := scanCloudJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate debrid cloud jobs: %w", err)
	}
	return out, nil
}

func validCloudStatus(st string) bool {
	switch st {
	case DebridCloudQueued, DebridCloudDownloading, DebridCloudReady, DebridCloudError, DebridCloudCanceled:
		return true
	}
	return false
}

// Counts returns aggregate job counts.
func (s *DebridCloudJobStore) Counts(ctx context.Context) (DebridCloudCounts, error) {
	if err := s.ready(); err != nil {
		return DebridCloudCounts{}, err
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx, `SELECT status, COUNT(1) FROM debrid_cloud_jobs GROUP BY status`)
	if err != nil {
		return DebridCloudCounts{}, fmt.Errorf("count debrid cloud jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out DebridCloudCounts
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return DebridCloudCounts{}, err
		}
		switch status {
		case DebridCloudQueued:
			out.Queued = n
		case DebridCloudDownloading:
			out.Downloading = n
		case DebridCloudReady:
			out.Ready = n
		case DebridCloudError:
			out.Error = n
		case DebridCloudCanceled:
			out.Canceled = n
		}
		out.Total += n
	}
	return out, rows.Err()
}

// CountsByProvider returns aggregate counts per provider.
func (s *DebridCloudJobStore) CountsByProvider(ctx context.Context) (map[string]DebridCloudCounts, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = defaultCtx(ctx)
	rows, err := s.db.sqlDB.QueryContext(ctx,
		`SELECT provider_id, status, COUNT(1) FROM debrid_cloud_jobs GROUP BY provider_id, status`)
	if err != nil {
		return nil, fmt.Errorf("count debrid cloud jobs by provider: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]DebridCloudCounts)
	for rows.Next() {
		var providerID, status string
		var n int
		if err := rows.Scan(&providerID, &status, &n); err != nil {
			return nil, err
		}
		c := out[providerID]
		switch status {
		case DebridCloudQueued:
			c.Queued = n
		case DebridCloudDownloading:
			c.Downloading = n
		case DebridCloudReady:
			c.Ready = n
		case DebridCloudError:
			c.Error = n
		case DebridCloudCanceled:
			c.Canceled = n
		}
		c.Total += n
		out[providerID] = c
	}
	return out, rows.Err()
}

// CountActive returns queued+downloading rows. providerID == "" means all providers.
func (s *DebridCloudJobStore) CountActive(ctx context.Context, providerID string) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	query := `SELECT COUNT(1) FROM debrid_cloud_jobs WHERE status IN ('queued','downloading')`
	args := []any{}
	if p := strings.TrimSpace(providerID); p != "" {
		query += " AND provider_id = ?"
		args = append(args, p)
	}
	var n int
	if err := s.db.sqlDB.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count active debrid cloud jobs: %w", err)
	}
	return n, nil
}

// ClaimQueued atomically moves one due queued job for providerID to downloading.
func (s *DebridCloudJobStore) ClaimQueued(ctx context.Context, providerID string) (DebridCloudJob, bool, error) {
	if err := s.ready(); err != nil {
		return DebridCloudJob{}, false, err
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	tx, err := s.db.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return DebridCloudJob{}, false, fmt.Errorf("claim debrid cloud job: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var jobID string
	err = tx.QueryRowContext(ctx, `
		SELECT job_id FROM debrid_cloud_jobs
		WHERE provider_id = ? AND status = 'queued' AND next_poll_at <= ?
		  AND wait_reason NOT IN ('provider_auth','account_expired','daemon_unsupported')
		ORDER BY CASE origin WHEN ? THEN 0 ELSE 1 END, created_at ASC, job_id ASC LIMIT 1`,
		strings.TrimSpace(providerID), now, DebridCloudOriginUser).Scan(&jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return DebridCloudJob{}, false, nil
		}
		return DebridCloudJob{}, false, fmt.Errorf("select queued debrid cloud job: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET status = 'downloading', wait_reason = '', updated_at = ?,
		       last_polled_at = ?
		WHERE job_id = ? AND status = 'queued'`, now, now, jobID)
	if err != nil {
		return DebridCloudJob{}, false, fmt.Errorf("claim debrid cloud job: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return DebridCloudJob{}, false, nil
	}
	row := tx.QueryRowContext(ctx, cloudJobSelect+` WHERE job_id = ?`, jobID)
	job, err := scanCloudJob(row)
	if err != nil {
		return DebridCloudJob{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return DebridCloudJob{}, false, fmt.Errorf("commit claim debrid cloud job: %w", err)
	}
	return job, true, nil
}

// DueDownloads returns downloading jobs whose next poll is due.
func (s *DebridCloudJobStore) DueDownloads(ctx context.Context, providerID string, now int64, limit int) ([]DebridCloudJob, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = 1
	}
	rows, err := s.db.sqlDB.QueryContext(ctx, cloudJobSelect+`
		WHERE provider_id = ? AND status = 'downloading' AND next_poll_at <= ?
		ORDER BY next_poll_at ASC, job_id ASC LIMIT ?`,
		strings.TrimSpace(providerID), now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due debrid cloud jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanCloudJobs(rows)
}

// MarkSubmitted records a successful provider submission.
func (s *DebridCloudJobStore) MarkSubmitted(ctx context.Context, jobID, remoteID string, progress int, fileCount int, files []DebridCloudFile) error {
	return s.MarkSubmittedWithPollDelay(ctx, jobID, remoteID, progress, fileCount, files, 5)
}

// MarkSubmittedWithPollDelay records a successful provider submission and schedules
// the next poll after pollDelaySeconds. A job submitted without a resolver-known
// file list (UI M92.1 "all"/"match_album") passes a short delay so the provider's
// server-side file list is resolved immediately.
func (s *DebridCloudJobStore) MarkSubmittedWithPollDelay(ctx context.Context, jobID, remoteID string, progress int, fileCount int, files []DebridCloudFile, pollDelaySeconds int64) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	if pollDelaySeconds < 0 {
		pollDelaySeconds = 0
	}
	now := s.now().Unix()
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET remote_torrent_id = ?, progress_percent = ?, file_count = ?,
		       selected_files_json = ?, poll_failures = 0, wait_reason = '', updated_at = ?,
		       next_poll_at = ?, last_progress_at = ?
		WHERE job_id = ?`, strings.TrimSpace(remoteID), clampPercent(progress), fileCount,
		encodeCloudJSON(files), now, now+pollDelaySeconds, now, strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("mark debrid cloud job submitted: %w", err)
	}
	return nil
}

// UpdateSelectedFiles persists a resolved provider-side file selection without
// resetting the submission metadata (UI M92.1 deferred album scoping).
func (s *DebridCloudJobStore) UpdateSelectedFiles(ctx context.Context, jobID string, files []DebridCloudFile) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET selected_files_json = ?, file_count = ?, updated_at = ?
		WHERE job_id = ?`, encodeCloudJSON(files), len(files), s.now().Unix(), strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("update debrid cloud selected files: %w", err)
	}
	return nil
}

// DebridCloudProgress describes a poll result update.
type DebridCloudProgress struct {
	JobID    string
	Progress int
	Seeders  int
	SpeedBps int64
	Moved    bool
	NextPoll int64
}

// UpdateProgress stores poll progress.
func (s *DebridCloudJobStore) UpdateProgress(ctx context.Context, p DebridCloudProgress) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	if p.NextPoll == 0 {
		p.NextPoll = now + 5
	}
	if p.Moved {
		_, err := s.db.sqlDB.ExecContext(ctx, `
			UPDATE debrid_cloud_jobs SET progress_percent = ?, seeders = ?, speed_bps = ?,
			       last_progress_at = ?, poll_failures = 0, wait_reason = '', next_poll_at = ?,
			       last_polled_at = ?, updated_at = ?
			WHERE job_id = ?`, clampPercent(p.Progress), p.Seeders, p.SpeedBps, now, p.NextPoll,
			now, now, strings.TrimSpace(p.JobID))
		if err != nil {
			return fmt.Errorf("update debrid cloud progress: %w", err)
		}
		return nil
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET progress_percent = ?, seeders = ?, speed_bps = ?,
		       next_poll_at = ?, last_polled_at = ?, updated_at = ?
		WHERE job_id = ?`, clampPercent(p.Progress), p.Seeders, p.SpeedBps, p.NextPoll, now, now,
		strings.TrimSpace(p.JobID))
	if err != nil {
		return fmt.Errorf("update debrid cloud progress: %w", err)
	}
	return nil
}

// SetWaitReason updates the blocker and next poll time.
func (s *DebridCloudJobStore) SetWaitReason(ctx context.Context, jobID, reason string, nextPollAt int64) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET wait_reason = ?, next_poll_at = ?, updated_at = ?
		WHERE job_id = ?`, strings.TrimSpace(reason), nextPollAt, s.now().Unix(), strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("set debrid cloud wait reason: %w", err)
	}
	return nil
}

// RecordSubmitFailure increments attempts and backs off.
func (s *DebridCloudJobStore) RecordSubmitFailure(ctx context.Context, jobID string, nextPollAt int64) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	if _, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET attempts = attempts + 1, wait_reason = 'backoff',
		       next_poll_at = ?, updated_at = ?
		WHERE job_id = ?`, nextPollAt, s.now().Unix(), strings.TrimSpace(jobID)); err != nil {
		return 0, fmt.Errorf("record debrid cloud submit failure: %w", err)
	}
	var attempts int
	if err := s.db.sqlDB.QueryRowContext(ctx,
		`SELECT attempts FROM debrid_cloud_jobs WHERE job_id = ?`, strings.TrimSpace(jobID)).Scan(&attempts); err != nil {
		return 0, fmt.Errorf("read debrid cloud attempts: %w", err)
	}
	return attempts, nil
}

// RecordPollFailure increments poll failures and backs off.
func (s *DebridCloudJobStore) RecordPollFailure(ctx context.Context, jobID string, nextPollAt int64) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	if _, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET poll_failures = poll_failures + 1, wait_reason = 'backoff',
		       next_poll_at = ?, last_polled_at = ?, updated_at = ?
		WHERE job_id = ?`, nextPollAt, s.now().Unix(), s.now().Unix(), strings.TrimSpace(jobID)); err != nil {
		return 0, fmt.Errorf("record debrid cloud poll failure: %w", err)
	}
	var failures int
	if err := s.db.sqlDB.QueryRowContext(ctx,
		`SELECT poll_failures FROM debrid_cloud_jobs WHERE job_id = ?`, strings.TrimSpace(jobID)).Scan(&failures); err != nil {
		return 0, fmt.Errorf("read debrid cloud poll failures: %w", err)
	}
	return failures, nil
}

// SetStatus updates status/error fields. Terminal statuses set terminal_at once.
func (s *DebridCloudJobStore) SetStatus(ctx context.Context, jobID, status, code, text string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if !validCloudStatus(status) {
		return fmt.Errorf("invalid debrid cloud status %q", status)
	}
	ctx = defaultCtx(ctx)
	now := s.now().Unix()
	terminal := status == DebridCloudReady || status == DebridCloudError || status == DebridCloudCanceled
	if terminal {
		_, err := s.db.sqlDB.ExecContext(ctx, `
			UPDATE debrid_cloud_jobs SET status = ?, error_code = ?, error_text = ?,
			       wait_reason = '', terminal_at = CASE WHEN terminal_at = 0 THEN ? ELSE terminal_at END,
			       updated_at = ? WHERE job_id = ?`,
			status, strings.TrimSpace(code), strings.TrimSpace(text), now, now, strings.TrimSpace(jobID))
		if err != nil {
			return fmt.Errorf("set debrid cloud status: %w", err)
		}
		return nil
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET status = ?, error_code = ?, error_text = ?, updated_at = ?
		WHERE job_id = ?`, status, strings.TrimSpace(code), strings.TrimSpace(text), now, strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("set debrid cloud status: %w", err)
	}
	return nil
}

// SetHandoff updates handoff state/code and the owned offline scope key.
func (s *DebridCloudJobStore) SetHandoff(ctx context.Context, jobID, state, code, scopeKey string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET handoff_state = ?, handoff_error_code = ?,
		       handoff_scope_key = ?, updated_at = ? WHERE job_id = ?`,
		strings.TrimSpace(state), strings.TrimSpace(code), strings.TrimSpace(scopeKey),
		s.now().Unix(), strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("set debrid cloud handoff: %w", err)
	}
	return nil
}

// AddOpenTransfer appends a transfer id to the job.
func (s *DebridCloudJobStore) AddOpenTransfer(ctx context.Context, jobID, transferID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	transferID = strings.TrimSpace(transferID)
	if transferID == "" {
		return nil
	}
	job, err := s.Get(ctx, jobID)
	if err != nil {
		return err
	}
	for _, id := range job.OpenTransferIDs {
		if id == transferID {
			return nil
		}
	}
	ids := append(append([]string{}, job.OpenTransferIDs...), transferID)
	ctx = defaultCtx(ctx)
	_, err = s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET open_transfer_ids_json = ?, updated_at = ? WHERE job_id = ?`,
		encodeCloudStrings(ids), s.now().Unix(), strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("add debrid cloud open transfer: %w", err)
	}
	return nil
}

// ClearOpenTransfers empties the recorded transfer ids.
func (s *DebridCloudJobStore) ClearOpenTransfers(ctx context.Context, jobID string) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = defaultCtx(ctx)
	_, err := s.db.sqlDB.ExecContext(ctx, `
		UPDATE debrid_cloud_jobs SET open_transfer_ids_json = '[]', updated_at = ? WHERE job_id = ?`,
		s.now().Unix(), strings.TrimSpace(jobID))
	if err != nil {
		return fmt.Errorf("clear debrid cloud open transfers: %w", err)
	}
	return nil
}

// Delete removes a job row.
func (s *DebridCloudJobStore) Delete(ctx context.Context, jobID string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	ctx = defaultCtx(ctx)
	res, err := s.db.sqlDB.ExecContext(ctx, `DELETE FROM debrid_cloud_jobs WHERE job_id = ?`, strings.TrimSpace(jobID))
	if err != nil {
		return false, fmt.Errorf("delete debrid cloud job: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// HasOtherActiveHash reports whether another non-terminal job exists for the hash.
func (s *DebridCloudJobStore) HasOtherActiveHash(ctx context.Context, infoHash, exceptJobID string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	ctx = defaultCtx(ctx)
	var n int
	err := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM debrid_cloud_jobs
		WHERE info_hash = ? AND job_id <> ? AND status IN ('queued','downloading','ready')`,
		normalizeCloudHash(infoHash), strings.TrimSpace(exceptJobID)).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check other debrid cloud job: %w", err)
	}
	return n > 0, nil
}

// SweepTerminal deletes terminal rows older than olderThan (unix seconds).
func (s *DebridCloudJobStore) SweepTerminal(ctx context.Context, olderThan int64) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = defaultCtx(ctx)
	res, err := s.db.sqlDB.ExecContext(ctx, `
		DELETE FROM debrid_cloud_jobs
		WHERE status IN ('ready','error','canceled') AND terminal_at > 0 AND terminal_at < ?
		  AND handoff_state IN ('none','done','error','canceled')`, olderThan)
	if err != nil {
		return 0, fmt.Errorf("sweep debrid cloud jobs: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// PruneOldestTerminal deletes terminal rows beyond maxRows, oldest first.
func (s *DebridCloudJobStore) PruneOldestTerminal(ctx context.Context, maxRows int) (int, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	if maxRows <= 0 {
		return 0, nil
	}
	ctx = defaultCtx(ctx)
	var total int
	if err := s.db.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM debrid_cloud_jobs`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count debrid cloud jobs: %w", err)
	}
	excess := total - maxRows
	if excess <= 0 {
		return 0, nil
	}
	res, err := s.db.sqlDB.ExecContext(ctx, `
		DELETE FROM debrid_cloud_jobs WHERE job_id IN (
			SELECT job_id FROM debrid_cloud_jobs
			WHERE status IN ('ready','error','canceled')
			ORDER BY terminal_at ASC, created_at ASC LIMIT ?)`, excess)
	if err != nil {
		return 0, fmt.Errorf("prune debrid cloud jobs: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func clampPercent(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
