package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// YouTubeJobMeta stores client-side UI attribution for a Core M20.3 YouTube
// download job (album/track metadata, Downloads parent session deduplication,
// and offline availability pin scope linkage).
type YouTubeJobMeta struct {
	JobID           string `json:"job_id"`
	TargetKind      string `json:"target_kind"`
	VideoID         string `json:"video_id"`
	AlbumID         string `json:"album_id"`
	ParentAlbumMBID string `json:"parent_album_mbid"`
	ParentAlbumKey  string `json:"parent_album_key"`
	ParentSessionID string `json:"parent_session_id"`
	PinKind         string `json:"pin_kind"`
	Title           string `json:"title"`
	ArtistName      string `json:"artist_name"`
	AlbumTitle      string `json:"album_title"`
	ScopeType       string `json:"scope_type"`
	ScopeID         string `json:"scope_id"`
	TrackKey        string `json:"track_key"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// YouTubeMetaStore persists client metadata for daemon YouTube download jobs.
type YouTubeMetaStore struct {
	db *DB
}

// NewYouTubeMetaStore returns a new YouTubeMetaStore backed by db.
func NewYouTubeMetaStore(db *DB) *YouTubeMetaStore {
	return &YouTubeMetaStore{db: db}
}

func (s *YouTubeMetaStore) Upsert(ctx context.Context, meta YouTubeJobMeta) error {
	if s == nil || s.db == nil {
		return nil
	}
	meta.JobID = strings.TrimSpace(meta.JobID)
	if meta.JobID == "" {
		return errors.New("job_id is required")
	}
	now := time.Now().UTC().Unix()
	if meta.CreatedAt == 0 {
		meta.CreatedAt = now
	}
	meta.UpdatedAt = now
	if meta.TargetKind == "" {
		if strings.TrimSpace(meta.AlbumID) != "" {
			meta.TargetKind = "album"
		} else {
			meta.TargetKind = "track"
		}
	}
	if meta.PinKind == "" {
		meta.PinKind = PinKindDeliberate
	}

	_, err := s.db.sqlDB.ExecContext(ctx, `
		INSERT INTO youtube_job_meta (
			job_id, target_kind, video_id, album_id, parent_album_mbid, parent_album_key,
			parent_session_id, pin_kind, title, artist_name, album_title,
			scope_type, scope_id, track_key, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(job_id) DO UPDATE SET
			target_kind = CASE WHEN excluded.target_kind <> '' THEN excluded.target_kind ELSE youtube_job_meta.target_kind END,
			video_id = CASE WHEN excluded.video_id <> '' THEN excluded.video_id ELSE youtube_job_meta.video_id END,
			album_id = CASE WHEN excluded.album_id <> '' THEN excluded.album_id ELSE youtube_job_meta.album_id END,
			parent_album_mbid = CASE WHEN excluded.parent_album_mbid <> '' THEN excluded.parent_album_mbid ELSE youtube_job_meta.parent_album_mbid END,
			parent_album_key = CASE WHEN excluded.parent_album_key <> '' THEN excluded.parent_album_key ELSE youtube_job_meta.parent_album_key END,
			parent_session_id = CASE WHEN excluded.parent_session_id <> '' THEN excluded.parent_session_id ELSE youtube_job_meta.parent_session_id END,
			pin_kind = CASE WHEN excluded.pin_kind <> '' THEN excluded.pin_kind ELSE youtube_job_meta.pin_kind END,
			title = CASE WHEN excluded.title <> '' THEN excluded.title ELSE youtube_job_meta.title END,
			artist_name = CASE WHEN excluded.artist_name <> '' THEN excluded.artist_name ELSE youtube_job_meta.artist_name END,
			album_title = CASE WHEN excluded.album_title <> '' THEN excluded.album_title ELSE youtube_job_meta.album_title END,
			scope_type = CASE WHEN excluded.scope_type <> '' THEN excluded.scope_type ELSE youtube_job_meta.scope_type END,
			scope_id = CASE WHEN excluded.scope_id <> '' THEN excluded.scope_id ELSE youtube_job_meta.scope_id END,
			track_key = CASE WHEN excluded.track_key <> '' THEN excluded.track_key ELSE youtube_job_meta.track_key END,
			updated_at = excluded.updated_at`,
		meta.JobID, meta.TargetKind, strings.TrimSpace(meta.VideoID), strings.TrimSpace(meta.AlbumID),
		strings.TrimSpace(meta.ParentAlbumMBID), strings.TrimSpace(meta.ParentAlbumKey),
		strings.TrimSpace(meta.ParentSessionID), strings.TrimSpace(meta.PinKind),
		strings.TrimSpace(meta.Title), strings.TrimSpace(meta.ArtistName), strings.TrimSpace(meta.AlbumTitle),
		strings.TrimSpace(meta.ScopeType), strings.TrimSpace(meta.ScopeID), strings.TrimSpace(meta.TrackKey),
		meta.CreatedAt, meta.UpdatedAt)
	return err
}

func (s *YouTubeMetaStore) Get(ctx context.Context, jobID string) (YouTubeJobMeta, bool, error) {
	if s == nil || s.db == nil || strings.TrimSpace(jobID) == "" {
		return YouTubeJobMeta{}, false, nil
	}
	var out YouTubeJobMeta
	err := s.db.sqlDB.QueryRowContext(ctx, `
		SELECT job_id, target_kind, video_id, album_id, parent_album_mbid, parent_album_key,
		       parent_session_id, pin_kind, title, artist_name, album_title,
		       scope_type, scope_id, track_key, created_at, updated_at
		FROM youtube_job_meta WHERE job_id = ?`, strings.TrimSpace(jobID)).Scan(
		&out.JobID, &out.TargetKind, &out.VideoID, &out.AlbumID, &out.ParentAlbumMBID, &out.ParentAlbumKey,
		&out.ParentSessionID, &out.PinKind, &out.Title, &out.ArtistName, &out.AlbumTitle,
		&out.ScopeType, &out.ScopeID, &out.TrackKey, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return YouTubeJobMeta{}, false, nil
		}
		return YouTubeJobMeta{}, false, err
	}
	return out, true, nil
}

func (s *YouTubeMetaStore) MapAll(ctx context.Context) (map[string]YouTubeJobMeta, error) {
	out := make(map[string]YouTubeJobMeta)
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.sqlDB.QueryContext(ctx, `
		SELECT job_id, target_kind, video_id, album_id, parent_album_mbid, parent_album_key,
		       parent_session_id, pin_kind, title, artist_name, album_title,
		       scope_type, scope_id, track_key, created_at, updated_at
		FROM youtube_job_meta`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var m YouTubeJobMeta
		if err := rows.Scan(
			&m.JobID, &m.TargetKind, &m.VideoID, &m.AlbumID, &m.ParentAlbumMBID, &m.ParentAlbumKey,
			&m.ParentSessionID, &m.PinKind, &m.Title, &m.ArtistName, &m.AlbumTitle,
			&m.ScopeType, &m.ScopeID, &m.TrackKey, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return out, err
		}
		out[m.JobID] = m
	}
	return out, rows.Err()
}

func (s *YouTubeMetaStore) Delete(ctx context.Context, jobID string) error {
	if s == nil || s.db == nil || strings.TrimSpace(jobID) == "" {
		return nil
	}
	_, err := s.db.sqlDB.ExecContext(ctx, `DELETE FROM youtube_job_meta WHERE job_id = ?`, strings.TrimSpace(jobID))
	return err
}
