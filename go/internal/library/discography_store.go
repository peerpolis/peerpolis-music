package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DiscographyScopeCurrentAlbum    = "current_album"
	DiscographyScopeFullDiscography = "full_discography"
)

// NormalizeDiscographyScope returns DiscographyScopeFullDiscography when
// explicitly requested, and defaults all other inputs to DiscographyScopeCurrentAlbum.
func NormalizeDiscographyScope(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DiscographyScopeFullDiscography:
		return DiscographyScopeFullDiscography
	default:
		return DiscographyScopeCurrentAlbum
	}
}

// DiscographyBatch records a multi-album release mapping across an artist's catalog.
type DiscographyBatch struct {
	BatchID       string `json:"batch_id"`
	InfoHash      string `json:"info_hash"`
	InfoHashV2    string `json:"info_hash_v2,omitempty"`
	SourceKey     string `json:"source_key,omitempty"`
	ReleaseTitle  string `json:"release_title"`
	ArtistMBID    string `json:"artist_mbid,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	DownloadScope string `json:"download_scope"`
	TotalClusters int    `json:"total_clusters"`
	MappedAlbums  int    `json:"mapped_albums"`
	MappedTracks  int    `json:"mapped_tracks"`
	Status        string `json:"status"`
	CreatedAtUnix int64  `json:"created_at_unix"`
	UpdatedAtUnix int64  `json:"updated_at_unix"`
}

// DiscographyAlbumLink records one discovered catalog album linked to a discography batch.
type DiscographyAlbumLink struct {
	BatchID       string `json:"batch_id"`
	AlbumMBID     string `json:"album_mbid,omitempty"`
	AlbumKey      string `json:"album_key"`
	AlbumTitle    string `json:"album_title"`
	ArtistMBID    string `json:"artist_mbid,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	MatchedFolder string `json:"matched_folder,omitempty"`
	MatchedTracks int    `json:"matched_tracks"`
	TotalTracks   int    `json:"total_tracks"`
	DownloadID    string `json:"download_id,omitempty"`
	State         string `json:"state"`
	UpdatedAtUnix int64  `json:"updated_at_unix"`
}

// DiscographyStore persists discography mapping batches and per-album download links.
type DiscographyStore struct {
	db  *DB
	now func() time.Time
}

// NewDiscographyStore constructs a DiscographyStore backed by db.
func NewDiscographyStore(db *DB) *DiscographyStore {
	return &DiscographyStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock used for timestamps (for deterministic tests).
func (s *DiscographyStore) WithClock(fn func() time.Time) *DiscographyStore {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

func newDiscographyBatchID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("discog_%d", time.Now().UTC().UnixNano())
	}
	return "discog_" + hex.EncodeToString(b[:])
}

// SaveBatch persists a discography batch and its album links transactionally.
func (s *DiscographyStore) SaveBatch(ctx context.Context, batch DiscographyBatch, links []DiscographyAlbumLink) (DiscographyBatch, error) {
	if s == nil || s.db == nil {
		return DiscographyBatch{}, errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now().Unix()
	if strings.TrimSpace(batch.BatchID) == "" {
		batch.BatchID = newDiscographyBatchID()
	}
	batch.InfoHash = strings.ToLower(strings.TrimSpace(batch.InfoHash))
	batch.InfoHashV2 = strings.ToLower(strings.TrimSpace(batch.InfoHashV2))
	batch.DownloadScope = NormalizeDiscographyScope(batch.DownloadScope)
	if strings.TrimSpace(batch.Status) == "" {
		batch.Status = "mapped"
	}
	if batch.CreatedAtUnix == 0 {
		batch.CreatedAtUnix = now
	}
	batch.UpdatedAtUnix = now
	if batch.MappedAlbums == 0 && len(links) > 0 {
		batch.MappedAlbums = len(links)
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return DiscographyBatch{}, fmt.Errorf("discography save begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO discography_batches (
			batch_id, info_hash, info_hash_v2, source_key, release_title,
			artist_mbid, artist_name, download_scope, total_clusters,
			mapped_albums, mapped_tracks, status, created_at_unix, updated_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(batch_id) DO UPDATE SET
			info_hash       = excluded.info_hash,
			info_hash_v2    = excluded.info_hash_v2,
			source_key      = excluded.source_key,
			release_title   = excluded.release_title,
			artist_mbid     = excluded.artist_mbid,
			artist_name     = excluded.artist_name,
			download_scope  = excluded.download_scope,
			total_clusters  = excluded.total_clusters,
			mapped_albums   = excluded.mapped_albums,
			mapped_tracks   = excluded.mapped_tracks,
			status          = excluded.status,
			updated_at_unix = excluded.updated_at_unix
	`, batch.BatchID, batch.InfoHash, batch.InfoHashV2, batch.SourceKey, batch.ReleaseTitle,
		batch.ArtistMBID, batch.ArtistName, batch.DownloadScope, batch.TotalClusters,
		batch.MappedAlbums, batch.MappedTracks, batch.Status, batch.CreatedAtUnix, batch.UpdatedAtUnix)
	if err != nil {
		return DiscographyBatch{}, fmt.Errorf("discography upsert batch: %w", err)
	}

	for _, ln := range links {
		albumKey := strings.TrimSpace(ln.AlbumKey)
		if albumKey == "" {
			albumKey = CanonicalAlbumKey(ln.AlbumMBID, ln.ArtistName, ln.AlbumTitle)
		}
		if albumKey == "" || albumKey == "album:|" {
			continue
		}
		state := strings.TrimSpace(ln.State)
		if state == "" {
			state = "mapped"
		}
		updatedAt := ln.UpdatedAtUnix
		if updatedAt == 0 {
			updatedAt = now
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO discography_album_links (
				batch_id, album_mbid, album_key, album_title, artist_mbid, artist_name,
				matched_folder, matched_tracks, total_tracks, download_id, state, updated_at_unix
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(batch_id, album_key) DO UPDATE SET
				album_mbid      = CASE WHEN excluded.album_mbid != '' THEN excluded.album_mbid ELSE discography_album_links.album_mbid END,
				album_title     = excluded.album_title,
				artist_mbid     = CASE WHEN excluded.artist_mbid != '' THEN excluded.artist_mbid ELSE discography_album_links.artist_mbid END,
				artist_name     = excluded.artist_name,
				matched_folder  = excluded.matched_folder,
				matched_tracks  = excluded.matched_tracks,
				total_tracks    = excluded.total_tracks,
				download_id     = CASE WHEN excluded.download_id != '' THEN excluded.download_id ELSE discography_album_links.download_id END,
				state           = excluded.state,
				updated_at_unix = excluded.updated_at_unix
		`, batch.BatchID, strings.TrimSpace(ln.AlbumMBID), albumKey, ln.AlbumTitle,
			strings.TrimSpace(ln.ArtistMBID), ln.ArtistName, ln.MatchedFolder,
			ln.MatchedTracks, ln.TotalTracks, strings.TrimSpace(ln.DownloadID), state, updatedAt)
		if err != nil {
			return DiscographyBatch{}, fmt.Errorf("discography upsert link %s: %w", albumKey, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return DiscographyBatch{}, fmt.Errorf("discography save commit: %w", err)
	}
	return batch, nil
}

// GetBatch returns the stored batch and its ordered album links.
func (s *DiscographyStore) GetBatch(ctx context.Context, batchID string) (*DiscographyBatch, []DiscographyAlbumLink, error) {
	if s == nil || s.db == nil {
		return nil, nil, errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	id := strings.TrimSpace(batchID)
	if id == "" {
		return nil, nil, errors.New("batch_id is required")
	}
	var b DiscographyBatch
	err := s.db.SQL().QueryRowContext(ctx, `
		SELECT batch_id, info_hash, info_hash_v2, source_key, release_title,
		       artist_mbid, artist_name, download_scope, total_clusters,
		       mapped_albums, mapped_tracks, status, created_at_unix, updated_at_unix
		FROM discography_batches
		WHERE batch_id = ?
	`, id).Scan(
		&b.BatchID, &b.InfoHash, &b.InfoHashV2, &b.SourceKey, &b.ReleaseTitle,
		&b.ArtistMBID, &b.ArtistName, &b.DownloadScope, &b.TotalClusters,
		&b.MappedAlbums, &b.MappedTracks, &b.Status, &b.CreatedAtUnix, &b.UpdatedAtUnix,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, sql.ErrNoRows
		}
		return nil, nil, fmt.Errorf("discography get batch: %w", err)
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT batch_id, album_mbid, album_key, album_title, artist_mbid, artist_name,
		       matched_folder, matched_tracks, total_tracks, download_id, state, updated_at_unix
		FROM discography_album_links
		WHERE batch_id = ?
		ORDER BY matched_folder ASC, album_title ASC
	`, id)
	if err != nil {
		return nil, nil, fmt.Errorf("discography list links: %w", err)
	}
	defer rows.Close()

	var links []DiscographyAlbumLink
	for rows.Next() {
		var ln DiscographyAlbumLink
		if err := rows.Scan(
			&ln.BatchID, &ln.AlbumMBID, &ln.AlbumKey, &ln.AlbumTitle, &ln.ArtistMBID, &ln.ArtistName,
			&ln.MatchedFolder, &ln.MatchedTracks, &ln.TotalTracks, &ln.DownloadID, &ln.State, &ln.UpdatedAtUnix,
		); err != nil {
			return nil, nil, fmt.Errorf("discography scan link: %w", err)
		}
		links = append(links, ln)
	}
	return &b, links, rows.Err()
}

// UpdateAlbumLinkState updates download_id and state for one linked album row.
func (s *DiscographyStore) UpdateAlbumLinkState(ctx context.Context, batchID, albumKey, downloadID, state string) error {
	if s == nil || s.db == nil {
		return errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now().Unix()
	_, err := s.db.SQL().ExecContext(ctx, `
		UPDATE discography_album_links
		SET download_id = CASE WHEN ? != '' THEN ? ELSE download_id END,
		    state = ?,
		    updated_at_unix = ?
		WHERE batch_id = ? AND album_key = ?
	`, strings.TrimSpace(downloadID), strings.TrimSpace(downloadID), strings.TrimSpace(state), now,
		strings.TrimSpace(batchID), strings.TrimSpace(albumKey))
	if err != nil {
		return fmt.Errorf("discography update link state: %w", err)
	}
	return nil
}

// UpdateBatchStatus updates the status and updated_at_unix for a batch.
func (s *DiscographyStore) UpdateBatchStatus(ctx context.Context, batchID, status string) error {
	if s == nil || s.db == nil {
		return errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := s.now().Unix()
	_, err := s.db.SQL().ExecContext(ctx, `
		UPDATE discography_batches
		SET status = ?, updated_at_unix = ?
		WHERE batch_id = ?
	`, strings.TrimSpace(status), now, strings.TrimSpace(batchID))
	if err != nil {
		return fmt.Errorf("discography update batch status: %w", err)
	}
	return nil
}

// ListBatchesByInfoHash returns stored batches matching a normalized info_hash.
func (s *DiscographyStore) ListBatchesByInfoHash(ctx context.Context, infoHash string, limit int) ([]DiscographyBatch, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT batch_id, info_hash, info_hash_v2, source_key, release_title,
		       artist_mbid, artist_name, download_scope, total_clusters,
		       mapped_albums, mapped_tracks, status, created_at_unix, updated_at_unix
		FROM discography_batches
		WHERE info_hash = ?
		ORDER BY updated_at_unix DESC
		LIMIT ?
	`, strings.ToLower(strings.TrimSpace(infoHash)), limit)
	if err != nil {
		return nil, fmt.Errorf("discography list by info_hash: %w", err)
	}
	defer rows.Close()
	var out []DiscographyBatch
	for rows.Next() {
		var b DiscographyBatch
		if err := rows.Scan(
			&b.BatchID, &b.InfoHash, &b.InfoHashV2, &b.SourceKey, &b.ReleaseTitle,
			&b.ArtistMBID, &b.ArtistName, &b.DownloadScope, &b.TotalClusters,
			&b.MappedAlbums, &b.MappedTracks, &b.Status, &b.CreatedAtUnix, &b.UpdatedAtUnix,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ListBatches lists stored discography batches ordered newest-updated first.
func (s *DiscographyStore) ListBatches(ctx context.Context, status string, limit int) ([]DiscographyBatch, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 {
		limit = 50
	}
	st := strings.ToLower(strings.TrimSpace(status))
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT batch_id, info_hash, info_hash_v2, source_key, release_title,
		       artist_mbid, artist_name, download_scope, total_clusters,
		       mapped_albums, mapped_tracks, status, created_at_unix, updated_at_unix
		FROM discography_batches
		WHERE (? = '' OR status = ?)
		ORDER BY updated_at_unix DESC
		LIMIT ?
	`, st, st, limit)
	if err != nil {
		return nil, fmt.Errorf("discography list batches: %w", err)
	}
	defer rows.Close()
	var out []DiscographyBatch
	for rows.Next() {
		var b DiscographyBatch
		if err := rows.Scan(
			&b.BatchID, &b.InfoHash, &b.InfoHashV2, &b.SourceKey, &b.ReleaseTitle,
			&b.ArtistMBID, &b.ArtistName, &b.DownloadScope, &b.TotalClusters,
			&b.MappedAlbums, &b.MappedTracks, &b.Status, &b.CreatedAtUnix, &b.UpdatedAtUnix,
		); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteFinishedBatches removes non-active batches (completed, partial, failed, mapped)
// and their linked album rows from local discography history.
func (s *DiscographyStore) DeleteFinishedBatches(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil {
		return 0, errors.New("discography store is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		DELETE FROM discography_album_links
		WHERE batch_id IN (
			SELECT batch_id FROM discography_batches WHERE status != 'downloading'
		)
	`)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM discography_batches WHERE status != 'downloading'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// ListCachedReleaseGroupIDs reads locally cached MusicBrainz release-group IDs
// from metadata_cache without performing any network calls.
func (s *DiscographyStore) ListCachedReleaseGroupIDs(ctx context.Context, limit int) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT cache_key
		FROM metadata_cache
		WHERE cache_key LIKE 'mb:release-group:%'
		ORDER BY fetched_at_unix DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("discography list cached release groups: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if id := strings.TrimPrefix(strings.TrimSpace(key), "mb:release-group:"); id != "" {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// ListCachedAlbumPayloads reads locally cached album JSON payloads from
// metadata_cache without performing any network calls.
func (s *DiscographyStore) ListCachedAlbumPayloads(ctx context.Context, limit int) ([]json.RawMessage, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT payload_json
		FROM metadata_cache
		WHERE entity_type = 'album'
		  AND payload_json != ''
		ORDER BY fetched_at_unix DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("discography list cached albums: %w", err)
	}
	defer rows.Close()
	var out []json.RawMessage
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if strings.TrimSpace(raw) != "" {
			out = append(out, json.RawMessage(raw))
		}
	}
	return out, rows.Err()
}
