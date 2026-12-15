package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DownloadSession is one user-visible download attempt.
type DownloadSession struct {
	SessionID         string                 `json:"download_id"`
	ScopeType         string                 `json:"scope_type"`
	ScopeID           string                 `json:"scope_id"`
	ScopeKey          string                 `json:"scope_key"`
	Kind              string                 `json:"kind"`
	Title             string                 `json:"title"`
	Subtitle          string                 `json:"subtitle,omitempty"`
	AlbumMBID         string                 `json:"album_mbid,omitempty"`
	ArtistName        string                 `json:"artist_name,omitempty"`
	SourceKind        string                 `json:"source_kind"`
	State             string                 `json:"state"`
	SourceTier        int                    `json:"source_tier"`
	SourceVisibility  string                 `json:"source_visibility,omitempty"`
	SourceProvider    string                 `json:"source_provider_name,omitempty"`
	SourceRelease     string                 `json:"source_release_title,omitempty"`
	SourceCodec       string                 `json:"source_codec,omitempty"`
	SourceQuality     string                 `json:"source_quality,omitempty"`
	MixedSources      bool                   `json:"mixed_sources"`
	AttemptCount      int                    `json:"attempt_count"`
	CloudJobID        string                 `json:"cloud_job_id,omitempty"`
	TotalTracks       int                    `json:"total_tracks"`
	CompletedTracks   int                    `json:"completed_tracks"`
	FailedTracks      int                    `json:"failed_tracks"`
	CanceledTracks    int                    `json:"canceled_tracks"`
	UnmatchedTracks   int                    `json:"unmatched_tracks"`
	PendingTracks     int                    `json:"pending_tracks"`
	BytesDone         int64                  `json:"bytes_done"`
	BytesTotal        int64                  `json:"bytes_total"`
	OfflineDir        string                 `json:"offline_dir,omitempty"`
	ErrorCode         string                 `json:"error_code,omitempty"`
	ErrorText         string                 `json:"error_text,omitempty"`
	VerificationState string                 `json:"verification_state"`
	MissingCount      int                    `json:"missing_count"`
	VerifiedAt        int64                  `json:"verified_at,omitempty"`
	TransferIDs       []string               `json:"transfer_ids,omitempty"`
	StartedAt         int64                  `json:"started_at"`
	FinishedAt        int64                  `json:"finished_at,omitempty"`
	UpdatedAt         int64                  `json:"updated_at"`
	Legacy            bool                   `json:"legacy,omitempty"`
	Tracks            []DownloadSessionTrack `json:"tracks,omitempty"`
}

// DownloadSessionTrack is one track's durable outcome/verification snapshot.
type DownloadSessionTrack struct {
	SessionID         string `json:"-"`
	Ordinal           int    `json:"ordinal"`
	TrackKey          string `json:"track_key"`
	RecordingMBID     string `json:"recording_mbid,omitempty"`
	Title             string `json:"title"`
	ArtistName        string `json:"artist_name,omitempty"`
	AlbumTitle        string `json:"album_title,omitempty"`
	DurationMS        int64  `json:"duration_ms,omitempty"`
	State             string `json:"state"`
	Percent           int    `json:"percent"`
	BytesDone         int64  `json:"bytes_done"`
	BytesTotal        int64  `json:"bytes_total"`
	ErrorCode         string `json:"error_code,omitempty"`
	ErrorText         string `json:"error_text,omitempty"`
	LocalPath         string `json:"local_path,omitempty"`
	FileSize          int64  `json:"file_size,omitempty"`
	FileMTime         int64  `json:"file_mtime,omitempty"`
	VerificationState string `json:"verification_state"`
	SourceTier        int    `json:"source_tier"`
	SourceLabel       string `json:"source_label,omitempty"`
	UpdatedAt         int64  `json:"updated_at,omitempty"`
}

type DownloadSessionFilter struct {
	Tab    string
	Kind   string
	Query  string
	Sort   string
	Limit  int
	Offset int
}

type DownloadCounts struct {
	ActiveTab    int            `json:"active_tab"`
	CompletedTab int            `json:"completed_tab"`
	FailedTab    int            `json:"failed_tab"`
	States       map[string]int `json:"states"`
	CloudCache   int            `json:"cloud_cache"`
	AutoCache    int            `json:"auto_cache"`
	Transfers    int            `json:"transfers"`
}

type DownloadSessionStore struct {
	db  *DB
	now func() time.Time
}

func NewDownloadSessionStore(db *DB) *DownloadSessionStore {
	return &DownloadSessionStore{db: db, now: func() time.Time { return time.Now().UTC() }}
}

func (s *DownloadSessionStore) WithClock(fn func() time.Time) *DownloadSessionStore {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

var errDownloadSessionNotFound = errors.New("download session not found")

func (s *DownloadSessionStore) Create(ctx context.Context, in DownloadSession) (DownloadSession, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return DownloadSession{}, errors.New("download session store is not initialized")
	}
	now := s.now().UTC().Unix()
	in.SessionID = strings.TrimSpace(in.SessionID)
	if in.SessionID == "" {
		in.SessionID = "dl_" + newUUID()
	}
	in.ScopeKey = strings.TrimSpace(in.ScopeKey)
	if in.ScopeKey == "" {
		in.ScopeKey = OfflineScopeKey(in.ScopeType, in.ScopeID, "")
	}
	if in.Kind == "" {
		in.Kind = in.ScopeType
	}
	if in.State == "" {
		in.State = "active"
	}
	if in.SourceKind == "" {
		in.SourceKind = "user"
	}
	if in.VerificationState == "" {
		in.VerificationState = "unverified"
	}
	if in.AttemptCount <= 0 {
		var prev int
		_ = s.db.SQL().QueryRowContext(ctx,
			`SELECT COALESCE(MAX(attempt_count), 0) FROM download_sessions WHERE scope_key = ?`,
			in.ScopeKey).Scan(&prev)
		in.AttemptCount = prev + 1
	}
	if in.StartedAt <= 0 {
		in.StartedAt = now
	}
	in.UpdatedAt = now
	transfers, _ := json.Marshal(in.TransferIDs)
	_, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO download_sessions (
			session_id, scope_type, scope_id, scope_key, kind, title, subtitle,
			album_mbid, artist_name, source_kind, state, source_tier, source_visibility,
			source_provider_name, source_release_title, source_codec, source_quality,
			mixed_sources, attempt_count, cloud_job_id, total_tracks, completed_tracks,
			failed_tracks, canceled_tracks, unmatched_tracks, pending_tracks,
			bytes_done, bytes_total, offline_dir, error_code, error_text,
			verification_state, missing_count, verified_at, transfer_ids_json,
			started_at, finished_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.SessionID, in.ScopeType, in.ScopeID, in.ScopeKey, in.Kind, in.Title, in.Subtitle,
		in.AlbumMBID, in.ArtistName, in.SourceKind, in.State, in.SourceTier, in.SourceVisibility,
		in.SourceProvider, in.SourceRelease, in.SourceCodec, in.SourceQuality,
		boolInt(in.MixedSources), in.AttemptCount, in.CloudJobID, in.TotalTracks, in.CompletedTracks,
		in.FailedTracks, in.CanceledTracks, in.UnmatchedTracks, in.PendingTracks,
		in.BytesDone, in.BytesTotal, in.OfflineDir, in.ErrorCode, in.ErrorText,
		in.VerificationState, in.MissingCount, in.VerifiedAt, string(transfers),
		in.StartedAt, in.FinishedAt, in.UpdatedAt)
	if err != nil {
		return DownloadSession{}, fmt.Errorf("create download session: %w", err)
	}
	got, ok, err := s.Get(ctx, in.SessionID)
	if err != nil {
		return DownloadSession{}, err
	}
	if !ok {
		return DownloadSession{}, errDownloadSessionNotFound
	}
	return got, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (s *DownloadSessionStore) ReplaceTracks(ctx context.Context, sessionID string, tracks []DownloadSessionTrack) error {
	ctx = defaultCtx(ctx)
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM download_session_tracks WHERE session_id = ?`, sessionID); err != nil {
		return err
	}
	now := s.now().UTC().Unix()
	for i := range tracks {
		tr := &tracks[i]
		if tr.TrackKey == "" {
			tr.TrackKey = CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
		}
		if tr.State == "" {
			tr.State = "pending"
		}
		if tr.Percent == 0 && tr.State == "pending" {
			tr.Percent = -1
		}
		if tr.VerificationState == "" {
			tr.VerificationState = "unverified"
		}
		if tr.UpdatedAt <= 0 {
			tr.UpdatedAt = now
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO download_session_tracks (
				session_id, ordinal, track_key, recording_mbid, title, artist_name,
				album_title, duration_ms, state, percent, bytes_done, bytes_total,
				error_code, error_text, local_path, file_size, file_mtime,
				verification_state, source_tier, source_label, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sessionID, tr.Ordinal, tr.TrackKey, tr.RecordingMBID, tr.Title, tr.ArtistName,
			tr.AlbumTitle, tr.DurationMS, tr.State, tr.Percent, tr.BytesDone, tr.BytesTotal,
			tr.ErrorCode, tr.ErrorText, tr.LocalPath, tr.FileSize, tr.FileMTime,
			tr.VerificationState, tr.SourceTier, tr.SourceLabel, tr.UpdatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *DownloadSessionStore) UpdateProgress(ctx context.Context, sessionID string, completed, failed, unmatched, pending int, bytesDone, bytesTotal int64) error {
	ctx = defaultCtx(ctx)
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE download_sessions SET completed_tracks = ?, failed_tracks = ?,
			unmatched_tracks = ?, pending_tracks = ?, bytes_done = ?, bytes_total = ?,
			updated_at = ? WHERE session_id = ?`,
		completed, failed, unmatched, pending, bytesDone, bytesTotal,
		s.now().UTC().Unix(), sessionID)
	return err
}

func (s *DownloadSessionStore) SetState(ctx context.Context, sessionID, state, errorCode, errorText string, finishedAt int64) error {
	ctx = defaultCtx(ctx)
	now := s.now().UTC().Unix()
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE download_sessions SET state = ?, error_code = ?, error_text = ?,
			finished_at = CASE WHEN ? > 0 THEN ? ELSE finished_at END,
			updated_at = ? WHERE session_id = ?`,
		state, errorCode, errorText, finishedAt, finishedAt, now, sessionID)
	return err
}

func (s *DownloadSessionStore) SetVerification(ctx context.Context, sessionID, state string, missing int, verifiedAt int64, tracks []DownloadSessionTrack) error {
	ctx = defaultCtx(ctx)
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`UPDATE download_sessions SET verification_state = ?, missing_count = ?,
			verified_at = ?, updated_at = ? WHERE session_id = ?`,
		state, missing, verifiedAt, s.now().UTC().Unix(), sessionID); err != nil {
		return err
	}
	for i := range tracks {
		tr := &tracks[i]
		if tr.TrackKey == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE download_session_tracks SET verification_state = ?, file_size = ?,
				file_mtime = ?, local_path = CASE WHEN ? != '' THEN ? ELSE local_path END,
				updated_at = ? WHERE session_id = ? AND track_key = ?`,
			tr.VerificationState, tr.FileSize, tr.FileMTime, tr.LocalPath, tr.LocalPath,
			s.now().UTC().Unix(), sessionID, tr.TrackKey); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *DownloadSessionStore) Get(ctx context.Context, sessionID string) (DownloadSession, bool, error) {
	ctx = defaultCtx(ctx)
	var d DownloadSession
	var mixed, transfers int
	var rawTransfers string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT session_id, scope_type, scope_id, scope_key, kind, title, subtitle,
			album_mbid, artist_name, source_kind, state, source_tier, source_visibility,
			source_provider_name, source_release_title, source_codec, source_quality,
			mixed_sources, attempt_count, cloud_job_id, total_tracks, completed_tracks,
			failed_tracks, canceled_tracks, unmatched_tracks, pending_tracks,
			bytes_done, bytes_total, offline_dir, error_code, error_text,
			verification_state, missing_count, verified_at, transfer_ids_json,
			started_at, finished_at, updated_at
		 FROM download_sessions WHERE session_id = ?`, sessionID).Scan(
		&d.SessionID, &d.ScopeType, &d.ScopeID, &d.ScopeKey, &d.Kind, &d.Title, &d.Subtitle,
		&d.AlbumMBID, &d.ArtistName, &d.SourceKind, &d.State, &d.SourceTier, &d.SourceVisibility,
		&d.SourceProvider, &d.SourceRelease, &d.SourceCodec, &d.SourceQuality,
		&mixed, &d.AttemptCount, &d.CloudJobID, &d.TotalTracks, &d.CompletedTracks,
		&d.FailedTracks, &d.CanceledTracks, &d.UnmatchedTracks, &d.PendingTracks,
		&d.BytesDone, &d.BytesTotal, &d.OfflineDir, &d.ErrorCode, &d.ErrorText,
		&d.VerificationState, &d.MissingCount, &d.VerifiedAt, &rawTransfers,
		&d.StartedAt, &d.FinishedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadSession{}, false, nil
	}
	if err != nil {
		return DownloadSession{}, false, err
	}
	d.MixedSources = mixed != 0
	_ = json.Unmarshal([]byte(rawTransfers), &d.TransferIDs)
	_ = transfers
	tracks, err := s.ListItems(ctx, sessionID, 0, 10000)
	if err == nil {
		d.Tracks = tracks
	}
	return d, true, nil
}

func (s *DownloadSessionStore) FindActiveByScope(ctx context.Context, scopeKey string) (DownloadSession, bool, error) {
	ctx = defaultCtx(ctx)
	var id string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT session_id FROM download_sessions WHERE scope_key = ? AND state IN ('active','paused') LIMIT 1`,
		scopeKey).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadSession{}, false, nil
	}
	if err != nil {
		return DownloadSession{}, false, err
	}
	return s.Get(ctx, id)
}

func (s *DownloadSessionStore) FindLatestByScope(ctx context.Context, scopeKey string) (DownloadSession, bool, error) {
	ctx = defaultCtx(ctx)
	var id string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT session_id FROM download_sessions WHERE scope_key = ? ORDER BY updated_at DESC, started_at DESC LIMIT 1`,
		scopeKey).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return DownloadSession{}, false, nil
	}
	if err != nil {
		return DownloadSession{}, false, err
	}
	return s.Get(ctx, id)
}

func (s *DownloadSessionStore) List(ctx context.Context, f DownloadSessionFilter) ([]DownloadSession, DownloadCounts, error) {
	ctx = defaultCtx(ctx)
	if f.Limit <= 0 {
		f.Limit = 20
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where, args := downloadWhere(f)
	query := downloadSelectSQL(f.Tab, where)
	query += downloadOrderSQL(f.Sort) + ` LIMIT ? OFFSET ?`
	args = append(args, f.Limit, f.Offset)
	rows, err := s.db.SQL().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, DownloadCounts{}, fmt.Errorf("list download sessions: %w", err)
	}
	defer rows.Close()
	out := make([]DownloadSession, 0)
	for rows.Next() {
		d, err := scanDownloadSession(rows)
		if err != nil {
			return nil, DownloadCounts{}, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, DownloadCounts{}, err
	}
	_ = rows.Close()
	counts, err := s.Counts(ctx)
	if err != nil {
		return nil, DownloadCounts{}, err
	}
	return out, counts, nil
}

func downloadWhere(f DownloadSessionFilter) (string, []any) {
	var clauses []string
	var args []any
	switch strings.ToLower(strings.TrimSpace(f.Tab)) {
	case "completed":
		clauses = append(clauses, `(state IN ('completed','partial') OR (state = 'canceled' AND completed_tracks > 0))`)
	case "failed":
		clauses = append(clauses, `state IN ('failed','canceled','interrupted') AND completed_tracks = 0`)
		clauses = append(clauses, `NOT EXISTS (SELECT 1 FROM download_sessions ok WHERE ok.scope_key = download_sessions.scope_key AND (ok.state IN ('completed','partial') OR (ok.state = 'canceled' AND ok.completed_tracks > 0)))`)
	default:
		clauses = append(clauses, `state IN ('active','paused')`)
	}
	if k := strings.TrimSpace(f.Kind); k != "" {
		clauses = append(clauses, `kind = ?`)
		args = append(args, k)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		if len(q) > 256 {
			q = q[:256]
		}
		like := "%" + strings.ToLower(q) + "%"
		clauses = append(clauses, `(LOWER(title) LIKE ? OR LOWER(subtitle) LIKE ? OR LOWER(artist_name) LIKE ? OR LOWER(album_mbid) LIKE ?)`)
		args = append(args, like, like, like, like)
	}
	return strings.Join(clauses, " AND "), args
}

func downloadSelectSQL(tab, where string) string {
	base := `SELECT session_id, scope_type, scope_id, scope_key, kind, title, subtitle,
		album_mbid, artist_name, source_kind, state, source_tier, source_visibility,
		source_provider_name, source_release_title, source_codec, source_quality,
		mixed_sources, attempt_count, cloud_job_id, total_tracks, completed_tracks,
		failed_tracks, canceled_tracks, unmatched_tracks, pending_tracks,
		bytes_done, bytes_total, offline_dir, error_code, error_text,
		verification_state, missing_count, verified_at, transfer_ids_json,
		started_at, finished_at, updated_at FROM download_sessions WHERE ` + where
	if strings.EqualFold(tab, "completed") {
		base = `SELECT session_id, scope_type, scope_id, scope_key, kind, title, subtitle,
			album_mbid, artist_name, source_kind, state, source_tier, source_visibility,
			source_provider_name, source_release_title, source_codec, source_quality,
			mixed_sources, attempt_count, cloud_job_id, total_tracks, completed_tracks,
			failed_tracks, canceled_tracks, unmatched_tracks, pending_tracks,
			bytes_done, bytes_total, offline_dir, error_code, error_text,
			verification_state, missing_count, verified_at, transfer_ids_json,
			started_at, finished_at, updated_at FROM (
				SELECT ds.*, ROW_NUMBER() OVER (
					PARTITION BY ds.scope_key
					ORDER BY CASE ds.state WHEN 'completed' THEN 0 WHEN 'partial' THEN 1 ELSE 2 END,
					         ds.finished_at DESC, ds.updated_at DESC) AS rn
				FROM download_sessions ds
				WHERE (ds.state IN ('completed','partial') OR (ds.state = 'canceled' AND ds.completed_tracks > 0))
			) download_sessions WHERE rn = 1 AND ` + where
	}
	return base
}

func downloadOrderSQL(sort string) string {
	switch strings.ToLower(strings.TrimSpace(sort)) {
	case "date_asc":
		return ` ORDER BY COALESCE(finished_at, updated_at) ASC`
	case "size_desc":
		return ` ORDER BY bytes_total DESC, COALESCE(finished_at, updated_at) DESC`
	case "size_asc":
		return ` ORDER BY bytes_total ASC, COALESCE(finished_at, updated_at) DESC`
	case "title_asc":
		return ` ORDER BY title COLLATE NOCASE ASC`
	case "title_desc":
		return ` ORDER BY title COLLATE NOCASE DESC`
	default:
		return ` ORDER BY COALESCE(finished_at, updated_at) DESC`
	}
}

type downloadScanner interface {
	Scan(dest ...any) error
}

func scanDownloadSession(row downloadScanner) (DownloadSession, error) {
	var d DownloadSession
	var mixed int
	var rawTransfers string
	err := row.Scan(
		&d.SessionID, &d.ScopeType, &d.ScopeID, &d.ScopeKey, &d.Kind, &d.Title, &d.Subtitle,
		&d.AlbumMBID, &d.ArtistName, &d.SourceKind, &d.State, &d.SourceTier, &d.SourceVisibility,
		&d.SourceProvider, &d.SourceRelease, &d.SourceCodec, &d.SourceQuality,
		&mixed, &d.AttemptCount, &d.CloudJobID, &d.TotalTracks, &d.CompletedTracks,
		&d.FailedTracks, &d.CanceledTracks, &d.UnmatchedTracks, &d.PendingTracks,
		&d.BytesDone, &d.BytesTotal, &d.OfflineDir, &d.ErrorCode, &d.ErrorText,
		&d.VerificationState, &d.MissingCount, &d.VerifiedAt, &rawTransfers,
		&d.StartedAt, &d.FinishedAt, &d.UpdatedAt)
	if err != nil {
		return DownloadSession{}, err
	}
	d.MixedSources = mixed != 0
	_ = json.Unmarshal([]byte(rawTransfers), &d.TransferIDs)
	return d, nil
}

func (s *DownloadSessionStore) ListItems(ctx context.Context, sessionID string, offset, limit int) ([]DownloadSessionTrack, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT session_id, ordinal, track_key, recording_mbid, title, artist_name,
			album_title, duration_ms, state, percent, bytes_done, bytes_total,
			error_code, error_text, local_path, file_size, file_mtime,
			verification_state, source_tier, source_label, updated_at
		 FROM download_session_tracks WHERE session_id = ? ORDER BY ordinal LIMIT ? OFFSET ?`,
		sessionID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DownloadSessionTrack, 0)
	for rows.Next() {
		var tr DownloadSessionTrack
		if err := rows.Scan(&tr.SessionID, &tr.Ordinal, &tr.TrackKey, &tr.RecordingMBID,
			&tr.Title, &tr.ArtistName, &tr.AlbumTitle, &tr.DurationMS, &tr.State,
			&tr.Percent, &tr.BytesDone, &tr.BytesTotal, &tr.ErrorCode, &tr.ErrorText,
			&tr.LocalPath, &tr.FileSize, &tr.FileMTime, &tr.VerificationState,
			&tr.SourceTier, &tr.SourceLabel, &tr.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, tr)
	}
	return out, rows.Err()
}

func (s *DownloadSessionStore) Counts(ctx context.Context) (DownloadCounts, error) {
	ctx = defaultCtx(ctx)
	c := DownloadCounts{States: map[string]int{}}
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT state, COUNT(1) FROM download_sessions GROUP BY state`)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			_ = rows.Close()
			return c, err
		}
		c.States[state] = n
		switch state {
		case "active", "paused":
			c.ActiveTab += n
		case "completed", "partial":
			c.CompletedTab += n
		case "canceled":
			c.CompletedTab += n
		case "failed", "interrupted":
			c.FailedTab += n
		}
	}
	_ = rows.Close()
	// Keep counts consistent with the tab visibility filters.
	var completed int
	_ = s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM (
			SELECT scope_key, ROW_NUMBER() OVER (
				PARTITION BY scope_key ORDER BY CASE state WHEN 'completed' THEN 0 WHEN 'partial' THEN 1 ELSE 2 END,
				finished_at DESC) rn
			FROM download_sessions
			WHERE state IN ('completed','partial') OR (state = 'canceled' AND completed_tracks > 0)
		) WHERE rn = 1`).Scan(&completed)
	c.CompletedTab = completed
	var failed int
	_ = s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM download_sessions d
		 WHERE d.state IN ('failed','canceled','interrupted') AND d.completed_tracks = 0
		   AND NOT EXISTS (SELECT 1 FROM download_sessions ok WHERE ok.scope_key = d.scope_key
		     AND (ok.state IN ('completed','partial') OR (ok.state = 'canceled' AND ok.completed_tracks > 0)))`).Scan(&failed)
	c.FailedTab = failed
	return c, nil
}

func (s *DownloadSessionStore) MarkActiveInterrupted(ctx context.Context) (int, error) {
	ctx = defaultCtx(ctx)
	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE download_sessions SET state = 'interrupted', error_code = 'interrupted',
			error_text = 'Download was interrupted.', finished_at = ?, updated_at = ?
		 WHERE state = 'active'`, s.now().UTC().Unix(), s.now().UTC().Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *DownloadSessionStore) DeleteTerminal(ctx context.Context, ids []string) (int, error) {
	ctx = defaultCtx(ctx)
	if len(ids) == 0 {
		return 0, nil
	}
	ph := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || strings.HasPrefix(id, "legacy:") {
			continue
		}
		ph = append(ph, "?")
		args = append(args, id)
	}
	if len(ph) == 0 {
		return 0, nil
	}
	res, err := s.db.SQL().ExecContext(ctx,
		`DELETE FROM download_sessions WHERE session_id IN (`+strings.Join(ph, ",")+`)
		 AND state NOT IN ('active','paused')`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *DownloadSessionStore) DeleteTerminalByScope(ctx context.Context, scopeKey string) (int, error) {
	ctx = defaultCtx(ctx)
	res, err := s.db.SQL().ExecContext(ctx,
		`DELETE FROM download_sessions WHERE scope_key = ? AND state NOT IN ('active','paused')`, scopeKey)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *DownloadSessionStore) PruneTerminal(ctx context.Context, beforeUnix int64, keepLatest int) (int, error) {
	ctx = defaultCtx(ctx)
	if keepLatest <= 0 {
		keepLatest = 200
	}
	args := []any{}
	query := `DELETE FROM download_sessions WHERE state NOT IN ('active','paused')`
	if beforeUnix > 0 {
		query += ` AND finished_at > 0 AND finished_at < ?`
		args = append(args, beforeUnix)
	}
	res, err := s.db.SQL().ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	res2, err := s.db.SQL().ExecContext(ctx,
		`DELETE FROM download_sessions WHERE state NOT IN ('active','paused')
		 AND session_id NOT IN (
			SELECT session_id FROM download_sessions WHERE state NOT IN ('active','paused')
			ORDER BY COALESCE(finished_at, updated_at) DESC LIMIT ?)`, keepLatest)
	if err == nil {
		n2, _ := res2.RowsAffected()
		n += n2
	}
	return int(n), nil
}

// ScopesWithPinsWithoutFinishedSession returns scopes that have pinned tracks but
// no completed/partial terminal attempt (legacy rows that must stay visible).
// DownloadSourceAttemptRow is one per-session aggregate of durable download
// outcomes used by library.sources.stats. It contains no paths, URLs, hashes
// or tokens.
type DownloadSourceAttemptRow struct {
	ProviderName  string
	ReleaseTitle  string
	SourceCodec   string
	SourceQuality string
	SourceTier    int
	Visibility    string
	TransferIDs   string
	TrackLabel    string
	Successes     int
	Failures      int
}

// SourceAttemptRows returns one aggregate row per terminal download session.
func (s *DownloadSessionStore) SourceAttemptRows(ctx context.Context) ([]DownloadSourceAttemptRow, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return nil, errors.New("download session store is not initialized")
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT COALESCE(s.source_provider_name, ''), COALESCE(s.source_release_title, ''),
		        COALESCE(s.source_codec, ''), COALESCE(s.source_quality, ''),
		        COALESCE(s.source_tier, 0), COALESCE(s.source_visibility, ''),
		        COALESCE(s.transfer_ids_json, '[]'), COALESCE(MIN(t.source_label), ''),
		        COALESCE(SUM(CASE WHEN t.state = 'pinned' THEN 1 ELSE 0 END), 0),
		        COALESCE(SUM(CASE WHEN t.state IN ('failed', 'canceled', 'unmatched') THEN 1 ELSE 0 END), 0),
		        COUNT(t.track_key), COALESCE(s.completed_tracks, 0), COALESCE(s.failed_tracks, 0)
		 FROM download_sessions s
		 LEFT JOIN download_session_tracks t ON t.session_id = s.session_id
		 WHERE s.state IN ('completed', 'partial', 'failed', 'canceled')
		 GROUP BY s.session_id
		 ORDER BY COALESCE(NULLIF(s.finished_at, 0), s.updated_at) DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("query download source attempts: %w", err)
	}
	defer rows.Close()
	out := make([]DownloadSourceAttemptRow, 0)
	for rows.Next() {
		var row DownloadSourceAttemptRow
		var trackRows, completed, failed int
		if err := rows.Scan(&row.ProviderName, &row.ReleaseTitle, &row.SourceCodec,
			&row.SourceQuality, &row.SourceTier, &row.Visibility, &row.TransferIDs,
			&row.TrackLabel, &row.Successes, &row.Failures, &trackRows, &completed, &failed); err != nil {
			return nil, err
		}
		if trackRows == 0 {
			row.Successes = completed
			row.Failures = failed
		}
		if row.Successes == 0 && row.Failures == 0 {
			continue
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *DownloadSessionStore) ScopesWithPinsWithoutFinishedSession(ctx context.Context) ([]string, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT DISTINCT scope_type, scope_id FROM offline_pins WHERE status = 'pinned' AND local_path != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	scopes := make([]string, 0)
	for rows.Next() {
		var st, sid string
		if err := rows.Scan(&st, &sid); err != nil {
			return nil, err
		}
		scopes = append(scopes, OfflineScopeKey(st, sid, ""))
	}
	_ = rows.Close()
	out := make([]string, 0, len(scopes))
	for _, key := range scopes {
		var n int
		_ = s.db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM download_sessions WHERE scope_key = ?
			 AND (state IN ('completed','partial') OR (state = 'canceled' AND completed_tracks > 0))`, key).Scan(&n)
		if n == 0 {
			out = append(out, key)
		}
	}
	return out, nil
}

func (s *DownloadSessionStore) UpdateTransferIDs(ctx context.Context, sessionID string, ids []string) error {
	ctx = defaultCtx(ctx)
	raw, _ := json.Marshal(ids)
	_, err := s.db.SQL().ExecContext(ctx,
		`UPDATE download_sessions SET transfer_ids_json = ?, updated_at = ? WHERE session_id = ?`,
		string(raw), s.now().UTC().Unix(), sessionID)
	return err
}

func (s *DownloadSessionStore) SetHandoffSuppressed(ctx context.Context, sessionID string) error {
	return s.SetState(ctx, sessionID, "canceled", "handoff_suppressed", "Cloud handoff suppressed.", s.now().UTC().Unix())
}

func parseDownloadNumber(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
