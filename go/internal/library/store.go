package library

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// LibraryTrack is the canonical track payload persisted across Liked Songs,
// Playlists, and Play History. Field JSON names match metadata.TrackMeta.
type LibraryTrack struct {
	TrackKey         string `json:"track_key"`
	RecordingMBID    string `json:"recording_mbid,omitempty"`
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	AlbumMBID        string `json:"album_mbid,omitempty"`
	AlbumTitle       string `json:"album_title,omitempty"`
	DurationMS       int64  `json:"duration_ms,omitempty"`
	CoverPath        string `json:"cover_path,omitempty"`
	AvailabilityTier string `json:"availability_tier"`
}

// LikedSong represents a track saved to Liked Songs.
type LikedSong struct {
	LibraryTrack
	LikedAtUnix int64 `json:"liked_at_unix"`
}

// PlaylistSummary describes a user-created playlist with aggregate counts.
type PlaylistSummary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	CoverPath       string `json:"cover_path,omitempty"`
	Kind            string `json:"kind"`
	FolderID        string `json:"folder_id,omitempty"`
	RulesJSON       string `json:"-"`
	TrackCount      int    `json:"track_count"`
	TotalDurationMS int64  `json:"total_duration_ms"`
	CreatedAtUnix   int64  `json:"created_at_unix"`
	UpdatedAtUnix   int64  `json:"updated_at_unix"`
}

// PlaylistTrack represents a single ordered track entry inside a playlist.
type PlaylistTrack struct {
	EntryID    int64  `json:"entry_id"`
	PlaylistID string `json:"playlist_id"`
	Position   int    `json:"position"`
	Rating     int    `json:"rating,omitempty"`
	LibraryTrack
	AddedAtUnix int64 `json:"added_at_unix"`
}

// PlaylistExport holds the serialized export output for M3U or JSON formats.
type PlaylistExport struct {
	PlaylistID   string `json:"playlist_id"`
	PlaylistName string `json:"playlist_name"`
	Format       string `json:"format"`
	Filename     string `json:"filename"`
	MimeType     string `json:"mime_type"`
	Content      string `json:"content"`
}

// SavedAlbum represents an album bookmarked in Your Library.
type SavedAlbum struct {
	AlbumKey         string `json:"album_key"`
	ReleaseGroupMBID string `json:"release_group_mbid"`
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	ReleaseType      string `json:"release_type"`
	ReleaseDate      string `json:"release_date,omitempty"`
	CoverThumbPath   string `json:"cover_thumb_path,omitempty"`
	AccentHex        string `json:"accent_hex"`
	SavedAtUnix      int64  `json:"saved_at_unix"`
}

// FollowedArtist represents an artist followed in Your Library.
type FollowedArtist struct {
	ArtistKey       string `json:"artist_key"`
	MBID            string `json:"mbid"`
	Name            string `json:"name"`
	Disambiguation  string `json:"disambiguation,omitempty"`
	Country         string `json:"country,omitempty"`
	AvatarLocalPath string `json:"avatar_local_path,omitempty"`
	AccentHex       string `json:"accent_hex"`
	FollowedAtUnix  int64  `json:"followed_at_unix"`
}

// PlayHistoryEntry represents a single playback record.
type PlayHistoryEntry struct {
	ID int64 `json:"id"`
	LibraryTrack
	SourceGroupID   string `json:"source_group_id,omitempty"`
	SwarmVisibility string `json:"swarm_visibility,omitempty"`
	PlayedAtUnix    int64  `json:"played_at_unix"`
}

// LibraryStore manages persistent Liked Songs, Playlists, Saved Albums,
// Followed Artists, and Play History in SQLite.
type LibraryStore struct {
	db  *DB
	now func() time.Time
}

// NewLibraryStore creates a LibraryStore backed by db.
func NewLibraryStore(db *DB) *LibraryStore {
	return &LibraryStore{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// WithClock overrides the clock for deterministic tests.
func (s *LibraryStore) WithClock(fn func() time.Time) *LibraryStore {
	if fn != nil {
		s.now = fn
	}
	return s
}

// CanonicalTrackKey computes a stable deduplication key for a track whether or not it has an MBID.
func CanonicalTrackKey(recordingMBID, artistName, title string) string {
	if id := strings.TrimSpace(recordingMBID); id != "" {
		return id
	}
	return "track:" + strings.ToLower(strings.TrimSpace(artistName)) + "|" + strings.ToLower(strings.TrimSpace(title))
}

// CanonicalAlbumKey computes a stable deduplication key for an album.
func CanonicalAlbumKey(albumMBID, artistName, albumTitle string) string {
	if id := strings.TrimSpace(albumMBID); id != "" {
		return id
	}
	return "album:" + strings.ToLower(strings.TrimSpace(artistName)) + "|" + strings.ToLower(strings.TrimSpace(albumTitle))
}

func normalizeLibraryTrack(t LibraryTrack) (LibraryTrack, error) {
	t.RecordingMBID = strings.TrimSpace(t.RecordingMBID)
	t.Title = strings.TrimSpace(t.Title)
	t.ArtistMBID = strings.TrimSpace(t.ArtistMBID)
	t.ArtistName = strings.TrimSpace(t.ArtistName)
	t.AlbumMBID = strings.TrimSpace(t.AlbumMBID)
	t.AlbumTitle = strings.TrimSpace(t.AlbumTitle)
	t.CoverPath = strings.TrimSpace(t.CoverPath)
	t.AvailabilityTier = strings.TrimSpace(t.AvailabilityTier)
	if t.AvailabilityTier == "" {
		t.AvailabilityTier = "unknown"
	}
	t.TrackKey = strings.TrimSpace(t.TrackKey)
	if t.TrackKey == "" {
		t.TrackKey = CanonicalTrackKey(t.RecordingMBID, t.ArtistName, t.Title)
	}
	if t.Title == "" && t.TrackKey == "track:|" {
		return t, errors.New("track title or recording_mbid is required")
	}
	if t.Title == "" {
		t.Title = t.TrackKey
	}
	return t, nil
}

func defaultCtx(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// ToggleLikedSong likes or unlikes a track and returns the new liked state and canonical track_key.
func (s *LibraryStore) ToggleLikedSong(ctx context.Context, track LibraryTrack) (bool, string, error) {
	ctx = defaultCtx(ctx)
	norm, err := normalizeLibraryTrack(track)
	if err != nil {
		return false, "", err
	}

	var existingKey string
	err = s.db.SQL().QueryRowContext(ctx,
		`SELECT track_key FROM liked_songs WHERE track_key = ? OR (? != '' AND recording_mbid = ?) LIMIT 1`,
		norm.TrackKey, norm.RecordingMBID, norm.RecordingMBID,
	).Scan(&existingKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, norm.TrackKey, fmt.Errorf("check liked song: %w", err)
	}

	nowUnix := s.now().UTC().Unix()
	if err == nil && existingKey != "" {
		if _, err := s.db.SQL().ExecContext(ctx,
			`DELETE FROM liked_songs WHERE track_key = ? OR (? != '' AND recording_mbid = ?)`,
			norm.TrackKey, norm.RecordingMBID, norm.RecordingMBID,
		); err != nil {
			return false, norm.TrackKey, fmt.Errorf("remove liked song: %w", err)
		}
		_ = s.recordTombstone(ctx, nil, TombstoneLikedSong, existingKey, nowUnix)
		s.markHashtagDirty(ctx, hashtagEntityQueriesForTrack(norm)...)
		return false, existingKey, nil
	}

	metaBytes, _ := json.Marshal(norm)
	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO liked_songs (
			track_key, recording_mbid, title, artist_mbid, artist_name,
			album_mbid, album_title, duration_ms, cover_path, availability_tier,
			metadata_json, liked_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		norm.TrackKey, norm.RecordingMBID, norm.Title, norm.ArtistMBID, norm.ArtistName,
		norm.AlbumMBID, norm.AlbumTitle, norm.DurationMS, norm.CoverPath, norm.AvailabilityTier,
		string(metaBytes), nowUnix,
	); err != nil {
		return false, norm.TrackKey, fmt.Errorf("insert liked song: %w", err)
	}
	_ = s.clearOlderTombstone(ctx, nil, TombstoneLikedSong, norm.TrackKey, nowUnix)
	s.markHashtagDirty(ctx, hashtagEntityQueriesForTrack(norm)...)
	return true, norm.TrackKey, nil
}

// IsTrackLiked reports whether a track is liked by canonical track_key or recording_mbid.
func (s *LibraryStore) IsTrackLiked(ctx context.Context, keyOrMBID string) (bool, error) {
	ctx = defaultCtx(ctx)
	key := strings.TrimSpace(keyOrMBID)
	if key == "" {
		return false, nil
	}
	var count int
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM liked_songs WHERE track_key = ? OR recording_mbid = ?`,
		key, key,
	).Scan(&count); err != nil {
		return false, fmt.Errorf("check track liked %q: %w", key, err)
	}
	return count > 0, nil
}

func sanitizeLikedSong(item *LikedSong) {
	if item == nil {
		return
	}
	item.TrackKey = strings.TrimSpace(item.TrackKey)
	item.RecordingMBID = strings.TrimSpace(item.RecordingMBID)
	item.Title = strings.TrimSpace(item.Title)
	item.ArtistMBID = strings.TrimSpace(item.ArtistMBID)
	item.ArtistName = strings.TrimSpace(item.ArtistName)
	item.AlbumMBID = strings.TrimSpace(item.AlbumMBID)
	item.AlbumTitle = strings.TrimSpace(item.AlbumTitle)
	item.CoverPath = strings.TrimSpace(item.CoverPath)
	item.AvailabilityTier = strings.TrimSpace(item.AvailabilityTier)
	if item.TrackKey == "" {
		item.TrackKey = CanonicalTrackKey(item.RecordingMBID, item.ArtistName, item.Title)
	}
	if item.Title == "" {
		item.Title = item.TrackKey
	}
	if item.AvailabilityTier == "" {
		item.AvailabilityTier = "unknown"
	}
}

// ListLikedSongs returns liked songs ordered newest-first, optionally filtered by query.
func (s *LibraryStore) ListLikedSongs(ctx context.Context, filterQuery string, limit, offset int) ([]LikedSong, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}

	q := strings.TrimSpace(filterQuery)
	var (
		rows *sql.Rows
		err  error
	)
	if q != "" {
		like := "%" + strings.ToLower(q) + "%"
		rows, err = s.db.SQL().QueryContext(ctx,
			`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
			        album_mbid, album_title, duration_ms, cover_path, availability_tier, liked_at_unix
			 FROM liked_songs
			 WHERE LOWER(title) LIKE ? OR LOWER(artist_name) LIKE ? OR LOWER(album_title) LIKE ?
			 ORDER BY liked_at_unix DESC, rowid DESC
			 LIMIT ? OFFSET ?`,
			like, like, like, limit, offset,
		)
	} else {
		rows, err = s.db.SQL().QueryContext(ctx,
			`SELECT track_key, recording_mbid, title, artist_mbid, artist_name,
			        album_mbid, album_title, duration_ms, cover_path, availability_tier, liked_at_unix
			 FROM liked_songs
			 ORDER BY liked_at_unix DESC, rowid DESC
			 LIMIT ? OFFSET ?`,
			limit, offset,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("list liked songs: %w", err)
	}
	defer rows.Close()

	out := make([]LikedSong, 0)
	for rows.Next() {
		var item LikedSong
		if err := rows.Scan(
			&item.TrackKey, &item.RecordingMBID, &item.Title, &item.ArtistMBID, &item.ArtistName,
			&item.AlbumMBID, &item.AlbumTitle, &item.DurationMS, &item.CoverPath, &item.AvailabilityTier,
			&item.LikedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan liked song: %w", err)
		}
		sanitizeLikedSong(&item)
		out = append(out, item)
	}
	return out, rows.Err()
}

// CountLikedSongs returns the number of liked songs matching filterQuery.
func (s *LibraryStore) CountLikedSongs(ctx context.Context, filterQuery string) (int, error) {
	ctx = defaultCtx(ctx)
	q := strings.TrimSpace(filterQuery)
	var count int
	if q != "" {
		like := "%" + strings.ToLower(q) + "%"
		if err := s.db.SQL().QueryRowContext(ctx,
			`SELECT COUNT(1) FROM liked_songs
			 WHERE LOWER(title) LIKE ? OR LOWER(artist_name) LIKE ? OR LOWER(album_title) LIKE ?`,
			like, like, like,
		).Scan(&count); err != nil {
			return 0, fmt.Errorf("count liked songs: %w", err)
		}
		return count, nil
	}
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM liked_songs`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count liked songs: %w", err)
	}
	return count, nil
}

// LikedTrackKeys returns all liked track_keys and non-empty recording_mbids for fast UI checks.
func (s *LibraryStore) LikedTrackKeys(ctx context.Context) ([]string, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT track_key, recording_mbid FROM liked_songs`)
	if err != nil {
		return nil, fmt.Errorf("list liked track keys: %w", err)
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	keys := make([]string, 0)
	for rows.Next() {
		var tk, mbid string
		if err := rows.Scan(&tk, &mbid); err != nil {
			return nil, err
		}
		for _, k := range []string{tk, mbid} {
			if k == "" {
				continue
			}
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
		}
	}
	return keys, rows.Err()
}

// ListPlaylists returns all user playlists ordered by most recently updated.
func (s *LibraryStore) ListPlaylists(ctx context.Context) ([]PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT p.id, p.name, p.description, p.cover_path, p.kind, COALESCE(p.folder_id, ''), p.rules_json,
		        p.created_at_unix, p.updated_at_unix,
		        COUNT(pt.id) AS track_count,
		        COALESCE(SUM(pt.duration_ms), 0) AS total_duration_ms
		 FROM playlists p
		 LEFT JOIN playlist_tracks pt ON pt.playlist_id = p.id
		 GROUP BY p.id
		 ORDER BY p.updated_at_unix DESC, p.created_at_unix DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list playlists: %w", err)
	}
	defer rows.Close()

	out := make([]PlaylistSummary, 0)
	for rows.Next() {
		var p PlaylistSummary
		if err := rows.Scan(
			&p.ID, &p.Name, &p.Description, &p.CoverPath, &p.Kind, &p.FolderID, &p.RulesJSON,
			&p.CreatedAtUnix, &p.UpdatedAtUnix,
			&p.TrackCount, &p.TotalDurationMS,
		); err != nil {
			return nil, fmt.Errorf("scan playlist: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPlaylist returns a single playlist summary by ID.
func (s *LibraryStore) GetPlaylist(ctx context.Context, playlistID string) (PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return PlaylistSummary{}, errors.New("playlist_id must not be empty")
	}
	var p PlaylistSummary
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT p.id, p.name, p.description, p.cover_path, p.kind, COALESCE(p.folder_id, ''), p.rules_json,
		        p.created_at_unix, p.updated_at_unix,
		        COUNT(pt.id) AS track_count,
		        COALESCE(SUM(pt.duration_ms), 0) AS total_duration_ms
		 FROM playlists p
		 LEFT JOIN playlist_tracks pt ON pt.playlist_id = p.id
		 WHERE p.id = ?
		 GROUP BY p.id`,
		id,
	).Scan(
		&p.ID, &p.Name, &p.Description, &p.CoverPath, &p.Kind, &p.FolderID, &p.RulesJSON,
		&p.CreatedAtUnix, &p.UpdatedAtUnix,
		&p.TrackCount, &p.TotalDurationMS,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PlaylistSummary{}, fmt.Errorf("playlist %q not found", id)
	}
	if err != nil {
		return PlaylistSummary{}, fmt.Errorf("get playlist %q: %w", id, err)
	}
	return p, nil
}

// CreatePlaylist creates a new playlist with a generated UUID.
func (s *LibraryStore) CreatePlaylist(ctx context.Context, name, description string) (PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return PlaylistSummary{}, errors.New("playlist name must not be empty")
	}
	nowUnix := s.now().UTC().Unix()
	id := newUUID()

	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO playlists (id, name, description, cover_path, created_at_unix, updated_at_unix)
		 VALUES (?, ?, ?, '', ?, ?)`,
		id, trimmedName, strings.TrimSpace(description), nowUnix, nowUnix,
	); err != nil {
		return PlaylistSummary{}, fmt.Errorf("create playlist: %w", err)
	}

	return PlaylistSummary{
		ID:            id,
		Name:          trimmedName,
		Description:   strings.TrimSpace(description),
		Kind:          PlaylistKindStatic,
		CreatedAtUnix: nowUnix,
		UpdatedAtUnix: nowUnix,
	}, nil
}

// RenamePlaylist updates a playlist's name and optional description.
func (s *LibraryStore) RenamePlaylist(ctx context.Context, playlistID, newName, description string) (PlaylistSummary, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	name := strings.TrimSpace(newName)
	if id == "" || name == "" {
		return PlaylistSummary{}, errors.New("playlist_id and name must not be empty")
	}

	res, err := s.db.SQL().ExecContext(ctx,
		`UPDATE playlists SET name = ?, description = ?, updated_at_unix = ? WHERE id = ?`,
		name, strings.TrimSpace(description), s.now().UTC().Unix(), id,
	)
	if err != nil {
		return PlaylistSummary{}, fmt.Errorf("rename playlist %q: %w", id, err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return PlaylistSummary{}, fmt.Errorf("playlist %q not found", id)
	}
	return s.GetPlaylist(ctx, id)
}

// DeletePlaylist deletes a playlist and cascades deletion of its tracks.
func (s *LibraryStore) DeletePlaylist(ctx context.Context, playlistID string) error {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return errors.New("playlist_id must not be empty")
	}
	res, err := s.db.SQL().ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete playlist %q: %w", id, err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return fmt.Errorf("playlist %q not found", id)
	}
	_ = s.recordTombstone(ctx, nil, TombstonePlaylist, id, s.now().UTC().Unix())
	return nil
}

// GetPlaylistTracks returns all tracks in a playlist ordered by ascending position.
func (s *LibraryStore) GetPlaylistTracks(ctx context.Context, playlistID string) ([]PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return nil, errors.New("playlist_id must not be empty")
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, playlist_id, position, track_key, recording_mbid, title,
		        artist_mbid, artist_name, album_mbid, album_title, duration_ms,
		        cover_path, availability_tier, added_at_unix
		 FROM playlist_tracks
		 WHERE playlist_id = ?
		 ORDER BY position ASC, id ASC`,
		id,
	)
	if err != nil {
		return nil, fmt.Errorf("get playlist tracks %q: %w", id, err)
	}
	defer rows.Close()

	out := make([]PlaylistTrack, 0)
	for rows.Next() {
		var pt PlaylistTrack
		if err := rows.Scan(
			&pt.EntryID, &pt.PlaylistID, &pt.Position, &pt.TrackKey, &pt.RecordingMBID, &pt.Title,
			&pt.ArtistMBID, &pt.ArtistName, &pt.AlbumMBID, &pt.AlbumTitle, &pt.DurationMS,
			&pt.CoverPath, &pt.AvailabilityTier, &pt.AddedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan playlist track: %w", err)
		}
		out = append(out, pt)
	}
	return out, rows.Err()
}

// AddTrackToPlaylist appends a track to the end of a playlist.
func (s *LibraryStore) AddTrackToPlaylist(ctx context.Context, playlistID string, track LibraryTrack) (PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return PlaylistTrack{}, errors.New("playlist_id must not be empty")
	}
	norm, err := normalizeLibraryTrack(track)
	if err != nil {
		return PlaylistTrack{}, err
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return PlaylistTrack{}, fmt.Errorf("begin add playlist track tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM playlists WHERE id = ?`, id).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PlaylistTrack{}, fmt.Errorf("playlist %q not found", id)
		}
		return PlaylistTrack{}, err
	}
	if kind == PlaylistKindSmart {
		return PlaylistTrack{}, smartErrorf("playlist_not_static", "This is a smart playlist. Its tracks come from its rules.")
	}

	var nextPos int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position) + 1, 0) FROM playlist_tracks WHERE playlist_id = ?`, id).Scan(&nextPos); err != nil {
		return PlaylistTrack{}, err
	}

	nowUnix := s.now().UTC().Unix()
	metaBytes, _ := json.Marshal(norm)
	res, err := tx.ExecContext(ctx,
		`INSERT INTO playlist_tracks (
			playlist_id, position, track_key, recording_mbid, title,
			artist_mbid, artist_name, album_mbid, album_title, duration_ms,
			cover_path, availability_tier, metadata_json, added_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, nextPos, norm.TrackKey, norm.RecordingMBID, norm.Title,
		norm.ArtistMBID, norm.ArtistName, norm.AlbumMBID, norm.AlbumTitle, norm.DurationMS,
		norm.CoverPath, norm.AvailabilityTier, string(metaBytes), nowUnix,
	)
	if err != nil {
		return PlaylistTrack{}, fmt.Errorf("insert playlist track: %w", err)
	}
	entryID, _ := res.LastInsertId()

	// Populate cover_path on playlist if still empty and track has artwork.
	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists
		 SET updated_at_unix = ?,
		     cover_path = CASE WHEN cover_path = '' AND ? != '' THEN ? ELSE cover_path END
		 WHERE id = ?`,
		nowUnix, norm.CoverPath, norm.CoverPath, id,
	); err != nil {
		return PlaylistTrack{}, err
	}
	_ = s.clearOlderTombstone(ctx, tx, TombstonePlaylistTrack, playlistTrackTombstoneKey(id, norm.TrackKey), nowUnix)
	for _, entry := range hashtagEntityQueriesForTrack(norm) {
		_ = markHashtagDirtyAt(ctx, tx, entry.Kind, entry.ID, nowUnix)
	}

	if err := tx.Commit(); err != nil {
		return PlaylistTrack{}, fmt.Errorf("commit add playlist track: %w", err)
	}

	return PlaylistTrack{
		EntryID:      entryID,
		PlaylistID:   id,
		Position:     nextPos,
		LibraryTrack: norm,
		AddedAtUnix:  nowUnix,
	}, nil
}

// RemoveTrackFromPlaylist removes an entry by entryID (when > 0) or position (when >= 0)
// and re-normalizes remaining track positions contiguously.
func (s *LibraryStore) RemoveTrackFromPlaylist(ctx context.Context, playlistID string, entryID int64, position int) ([]PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return nil, errors.New("playlist_id must not be empty")
	}
	smart, err := s.playlistIsSmart(ctx, id)
	if err != nil {
		return nil, err
	}
	if smart {
		return nil, smartErrorf("playlist_not_static", "This is a smart playlist. Its tracks come from its rules.")
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		res             sql.Result
		removedTrackKey string
	)
	if entryID > 0 {
		_ = tx.QueryRowContext(ctx, `SELECT track_key FROM playlist_tracks WHERE playlist_id = ? AND id = ? LIMIT 1`, id, entryID).Scan(&removedTrackKey)
		res, err = tx.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ? AND id = ?`, id, entryID)
	} else if position >= 0 {
		_ = tx.QueryRowContext(ctx, `SELECT track_key FROM playlist_tracks WHERE playlist_id = ? AND position = ? LIMIT 1`, id, position).Scan(&removedTrackKey)
		res, err = tx.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ? AND position = ?`, id, position)
	} else {
		return nil, errors.New("entry_id or non-negative position is required")
	}
	if err != nil {
		return nil, fmt.Errorf("delete playlist track: %w", err)
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return nil, errors.New("playlist track entry not found")
	}

	nowUnix := s.now().UTC().Unix()
	if removedTrackKey != "" {
		var remaining int
		_ = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ? AND track_key = ?`, id, removedTrackKey).Scan(&remaining)
		if remaining == 0 {
			_ = s.recordTombstone(ctx, tx, TombstonePlaylistTrack, playlistTrackTombstoneKey(id, removedTrackKey), nowUnix)
		}
	}

	if err := reindexPlaylistTracksTx(ctx, tx, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE playlists SET updated_at_unix = ? WHERE id = ?`, nowUnix, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPlaylistTracks(ctx, id)
}

// ReorderPlaylistTrack moves a track from fromIndex to toIndex within a playlist.
func (s *LibraryStore) ReorderPlaylistTrack(ctx context.Context, playlistID string, fromIndex, toIndex int) ([]PlaylistTrack, error) {
	ctx = defaultCtx(ctx)
	id := strings.TrimSpace(playlistID)
	if id == "" {
		return nil, errors.New("playlist_id must not be empty")
	}
	smart, err := s.playlistIsSmart(ctx, id)
	if err != nil {
		return nil, err
	}
	if smart {
		return nil, smartErrorf("playlist_not_static", "This is a smart playlist. Its tracks come from its rules.")
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT id FROM playlist_tracks WHERE playlist_id = ? ORDER BY position ASC, id ASC`, id)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var rowID int64
		if err := rows.Scan(&rowID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, rowID)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(ids) == 0 {
		return nil, errors.New("playlist has no tracks to reorder")
	}
	if fromIndex < 0 || fromIndex >= len(ids) || toIndex < 0 || toIndex >= len(ids) {
		return nil, fmt.Errorf("reorder indices out of range: from=%d to=%d len=%d", fromIndex, toIndex, len(ids))
	}

	if fromIndex != toIndex {
		moved := ids[fromIndex]
		without := append(ids[:fromIndex], ids[fromIndex+1:]...)
		reordered := make([]int64, 0, len(without)+1)
		reordered = append(reordered, without[:toIndex]...)
		reordered = append(reordered, moved)
		reordered = append(reordered, without[toIndex:]...)

		for pos, rowID := range reordered {
			if _, err := tx.ExecContext(ctx, `UPDATE playlist_tracks SET position = ? WHERE id = ?`, pos, rowID); err != nil {
				return nil, fmt.Errorf("update playlist position: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE playlists SET updated_at_unix = ? WHERE id = ?`, s.now().UTC().Unix(), id); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetPlaylistTracks(ctx, id)
}

// ExportPlaylist serializes a playlist to "m3u" or "json".
func (s *LibraryStore) ExportPlaylist(ctx context.Context, playlistID, format string) (PlaylistExport, error) {
	ctx = defaultCtx(ctx)
	playlist, err := s.GetPlaylist(ctx, playlistID)
	if err != nil {
		return PlaylistExport{}, err
	}
	var tracks []PlaylistTrack
	if playlist.Kind == PlaylistKindSmart {
		evaluated, _, smartTracks, evalErr := s.EvaluateSmartPlaylist(ctx, playlistID, 0)
		if evalErr != nil {
			return PlaylistExport{}, evalErr
		}
		playlist = evaluated
		tracks = smartTracks
	} else {
		tracks, err = s.GetPlaylistTracks(ctx, playlistID)
		if err != nil {
			return PlaylistExport{}, err
		}
	}

	// UI Milestone 69: an exported file is shareable, so it carries no local
	// filesystem path (cover_path) and no raw line breaks.
	exportPlaylist := playlist
	exportPlaylist.CoverPath = ""
	exportTracks := make([]PlaylistTrack, len(tracks))
	copy(exportTracks, tracks)
	for i := range exportTracks {
		exportTracks[i].CoverPath = ""
	}
	exportName := sanitizeExportText(playlist.Name)
	normFormat := strings.ToLower(strings.TrimSpace(format))
	if normFormat == "" {
		normFormat = "m3u"
	}

	switch normFormat {
	case "m3u", "m3u8":
		var b strings.Builder
		b.WriteString("#EXTM3U\n")
		b.WriteString("#PLAYLIST:")
		b.WriteString(exportName)
		b.WriteByte('\n')
		for _, tr := range exportTracks {
			durSec := int64(-1)
			if tr.DurationMS > 0 {
				durSec = tr.DurationMS / 1000
			}
			display := sanitizeExportText(tr.Title)
			if artist := sanitizeExportText(tr.ArtistName); artist != "" {
				if display != "" {
					display = artist + " - " + display
				} else {
					display = artist
				}
			}
			if display == "" {
				display = sanitizeExportText(tr.TrackKey)
			}
			fmt.Fprintf(&b, "#EXTINF:%d,%s\n", durSec, display)
			fmt.Fprintf(&b, "peerpolis://track/%s\n", tr.TrackKey)
		}
		return PlaylistExport{
			PlaylistID:   playlist.ID,
			PlaylistName: playlist.Name,
			Format:       "m3u",
			Filename:     NewExportFilename(playlist.Name, ".m3u8"),
			MimeType:     "audio/x-mpegurl",
			Content:      b.String(),
		}, nil

	case "json":
		doc := struct {
			Version    int             `json:"version"`
			ExportedAt int64           `json:"exported_at_unix"`
			Playlist   PlaylistSummary `json:"playlist"`
			Tracks     []PlaylistTrack `json:"tracks"`
		}{
			Version:    1,
			ExportedAt: s.now().UTC().Unix(),
			Playlist:   exportPlaylist,
			Tracks:     exportTracks,
		}
		encoded, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return PlaylistExport{}, fmt.Errorf("marshal playlist json: %w", err)
		}
		return PlaylistExport{
			PlaylistID:   playlist.ID,
			PlaylistName: playlist.Name,
			Format:       "json",
			Filename:     NewExportFilename(playlist.Name, ".json"),
			MimeType:     "application/json",
			Content:      string(encoded) + "\n",
		}, nil

	default:
		return PlaylistExport{}, fmt.Errorf("unsupported export format %q (expected m3u or json)", format)
	}
}

// ToggleSavedAlbum saves or removes an album in Your Library.
func (s *LibraryStore) ToggleSavedAlbum(ctx context.Context, album SavedAlbum) (bool, string, error) {
	ctx = defaultCtx(ctx)
	key := strings.TrimSpace(album.AlbumKey)
	if key == "" {
		key = strings.TrimSpace(album.ReleaseGroupMBID)
	}
	if key == "" {
		key = "album:" + strings.ToLower(strings.TrimSpace(album.ArtistName)) + "|" + strings.ToLower(strings.TrimSpace(album.Title))
	}
	if key == "album:|" {
		return false, "", errors.New("album release_group_mbid or title is required")
	}

	nowUnix := s.now().UTC().Unix()
	var exists int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM saved_albums WHERE album_key = ?`, key).Scan(&exists); err != nil {
		return false, key, err
	}
	if exists > 0 {
		if _, err := s.db.SQL().ExecContext(ctx, `DELETE FROM saved_albums WHERE album_key = ?`, key); err != nil {
			return false, key, err
		}
		_ = s.recordTombstone(ctx, nil, TombstoneSavedAlbum, key, nowUnix)
		s.markHashtagDirty(ctx,
			HashtagEntityQuery{Kind: HashtagKindAlbum, ID: key},
			HashtagEntityQuery{Kind: HashtagKindAlbum, ID: strings.TrimSpace(album.ReleaseGroupMBID)},
			HashtagEntityQuery{Kind: HashtagKindArtist, ID: strings.TrimSpace(album.ArtistMBID)},
		)
		return false, key, nil
	}

	releaseType := strings.TrimSpace(album.ReleaseType)
	if releaseType == "" {
		releaseType = "Album"
	}
	accent := strings.TrimSpace(album.AccentHex)
	if accent == "" {
		accent = "#1DB954"
	}
	rgMBID := strings.TrimSpace(album.ReleaseGroupMBID)
	if rgMBID == "" {
		rgMBID = key
	}

	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO saved_albums (
			album_key, release_group_mbid, title, artist_mbid, artist_name,
			release_type, release_date, cover_thumb_path, accent_hex, saved_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		key, rgMBID, strings.TrimSpace(album.Title), strings.TrimSpace(album.ArtistMBID),
		strings.TrimSpace(album.ArtistName), releaseType, strings.TrimSpace(album.ReleaseDate),
		strings.TrimSpace(album.CoverThumbPath), accent, nowUnix,
	); err != nil {
		return false, key, fmt.Errorf("save album: %w", err)
	}
	_ = s.clearOlderTombstone(ctx, nil, TombstoneSavedAlbum, key, nowUnix)
	s.markHashtagDirty(ctx,
		HashtagEntityQuery{Kind: HashtagKindAlbum, ID: rgMBID},
		HashtagEntityQuery{Kind: HashtagKindArtist, ID: strings.TrimSpace(album.ArtistMBID)},
	)
	return true, key, nil
}

// ListSavedAlbums returns saved albums ordered newest-first.
func (s *LibraryStore) ListSavedAlbums(ctx context.Context) ([]SavedAlbum, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT album_key, release_group_mbid, title, artist_mbid, artist_name,
		        release_type, release_date, cover_thumb_path, accent_hex, saved_at_unix
		 FROM saved_albums
		 ORDER BY saved_at_unix DESC, rowid DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list saved albums: %w", err)
	}
	defer rows.Close()

	out := make([]SavedAlbum, 0)
	for rows.Next() {
		var a SavedAlbum
		if err := rows.Scan(
			&a.AlbumKey, &a.ReleaseGroupMBID, &a.Title, &a.ArtistMBID, &a.ArtistName,
			&a.ReleaseType, &a.ReleaseDate, &a.CoverThumbPath, &a.AccentHex, &a.SavedAtUnix,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ArtistFollowKey resolves the canonical followed-artists key. Precedence:
// explicit artist_key, then mbid, then "artist:"+lower(name).
func ArtistFollowKey(artistKey, mbid, name string) string {
	if key := strings.TrimSpace(artistKey); key != "" {
		return key
	}
	if key := strings.TrimSpace(mbid); key != "" {
		return key
	}
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return ""
	}
	return "artist:" + strings.ToLower(trimmedName)
}

// legacySymbolFollowKey finds a pre-M23 followed row for a symbol-only local
// artist. Older clients keyed every such artist as local:artist:unknown, so the
// row is identified by its stored display name instead.
func (s *LibraryStore) legacySymbolFollowKey(ctx context.Context, mbid, name string) (string, string, bool, error) {
	trimmedName := strings.TrimSpace(name)
	trimmedMBID := strings.TrimSpace(mbid)
	if trimmedName == "" {
		return "", "", false, nil
	}
	if trimmedMBID != "" && !strings.HasPrefix(trimmedMBID, "local:artist:") {
		return "", "", false, nil
	}
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT artist_key, name FROM followed_artists
		 WHERE artist_key LIKE 'local:artist:%' AND LOWER(name) = LOWER(?)
		 LIMIT 2`, trimmedName)
	if err != nil {
		return "", "", false, fmt.Errorf("find legacy followed artist: %w", err)
	}
	defer rows.Close()
	type match struct{ key, name string }
	matches := make([]match, 0, 2)
	for rows.Next() {
		var m match
		if err := rows.Scan(&m.key, &m.name); err != nil {
			return "", "", false, err
		}
		matches = append(matches, m)
	}
	if err := rows.Err(); err != nil {
		return "", "", false, err
	}
	if len(matches) != 1 {
		return "", "", false, nil
	}
	return matches[0].key, matches[0].name, true, nil
}

// ToggleFollowedArtist follows or unfollows an artist in Your Library.
func (s *LibraryStore) ToggleFollowedArtist(ctx context.Context, artist FollowedArtist) (bool, string, error) {
	ctx = defaultCtx(ctx)
	key := ArtistFollowKey(artist.ArtistKey, artist.MBID, artist.Name)
	if key == "" {
		return false, "", errors.New("artist mbid or name is required")
	}
	displayName := strings.TrimSpace(artist.Name)
	if displayName == "" {
		displayName = key
	}

	nowUnix := s.now().UTC().Unix()
	var exists int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM followed_artists WHERE artist_key = ?`, key).Scan(&exists); err != nil {
		return false, key, err
	}
	effectiveKey := key
	if exists == 0 {
		if legacyKey, _, found, err := s.legacySymbolFollowKey(ctx, artist.MBID, artist.Name); err != nil {
			return false, key, err
		} else if found {
			// A pre-M23 row already follows this artist; a toggle means unfollow.
			exists = 1
			effectiveKey = legacyKey
		}
	}
	if exists > 0 {
		if _, err := s.db.SQL().ExecContext(ctx, `DELETE FROM followed_artists WHERE artist_key = ?`, effectiveKey); err != nil {
			return false, effectiveKey, err
		}
		_ = s.recordTombstone(ctx, nil, TombstoneFollowedArtist, effectiveKey, nowUnix)
		s.markHashtagDirty(ctx, HashtagEntityQuery{Kind: HashtagKindArtist, ID: strings.TrimSpace(artist.MBID)})
		return false, effectiveKey, nil
	}

	accent := strings.TrimSpace(artist.AccentHex)
	if accent == "" {
		accent = "#1DB954"
	}
	mbid := strings.TrimSpace(artist.MBID)
	if mbid == "" {
		mbid = key
	}

	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO followed_artists (
			artist_key, mbid, name, disambiguation, country, avatar_local_path, accent_hex, followed_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		key, mbid, displayName, strings.TrimSpace(artist.Disambiguation),
		strings.TrimSpace(artist.Country), strings.TrimSpace(artist.AvatarLocalPath),
		accent, nowUnix,
	); err != nil {
		return false, key, fmt.Errorf("follow artist: %w", err)
	}
	_ = s.clearOlderTombstone(ctx, nil, TombstoneFollowedArtist, key, nowUnix)
	s.markHashtagDirty(ctx, HashtagEntityQuery{Kind: HashtagKindArtist, ID: mbid})
	return true, key, nil
}

// FollowedArtistStatus resolves the follow state and display name for an
// artist identity without requiring full metadata.
func (s *LibraryStore) FollowedArtistStatus(ctx context.Context, mbid, name string) (bool, string, string, error) {
	if s == nil || s.db == nil {
		return false, "", "", nil
	}
	ctx = defaultCtx(ctx)
	key := ArtistFollowKey("", mbid, name)
	if key == "" {
		return false, "", "", errors.New("artist mbid or name is required")
	}
	var storedName string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT name FROM followed_artists WHERE artist_key = ?`, key).Scan(&storedName)
	switch {
	case err == nil:
		return true, key, storedName, nil
	case !errors.Is(err, sql.ErrNoRows):
		return false, key, "", fmt.Errorf("check followed artist: %w", err)
	}
	if legacyKey, legacyName, found, legacyErr := s.legacySymbolFollowKey(ctx, mbid, name); legacyErr != nil {
		return false, key, "", legacyErr
	} else if found {
		return true, legacyKey, legacyName, nil
	}
	return false, key, "", nil
}

// ListFollowedArtists returns followed artists ordered newest-first.
func (s *LibraryStore) ListFollowedArtists(ctx context.Context) ([]FollowedArtist, error) {
	ctx = defaultCtx(ctx)
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT artist_key, mbid, name, disambiguation, country, avatar_local_path, accent_hex, followed_at_unix
		 FROM followed_artists
		 ORDER BY followed_at_unix DESC, rowid DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list followed artists: %w", err)
	}
	defer rows.Close()

	out := make([]FollowedArtist, 0)
	for rows.Next() {
		var a FollowedArtist
		if err := rows.Scan(
			&a.ArtistKey, &a.MBID, &a.Name, &a.Disambiguation, &a.Country,
			&a.AvatarLocalPath, &a.AccentHex, &a.FollowedAtUnix,
		); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RecordPlay appends a track playback event to play_history.
func (s *LibraryStore) RecordPlay(ctx context.Context, entry PlayHistoryEntry) (PlayHistoryEntry, error) {
	ctx = defaultCtx(ctx)
	norm, err := normalizeLibraryTrack(entry.LibraryTrack)
	if err != nil {
		return PlayHistoryEntry{}, err
	}
	nowUnix := s.now().UTC().Unix()
	metaBytes, _ := json.Marshal(norm)

	res, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO play_history (
			track_key, recording_mbid, title, artist_mbid, artist_name,
			album_mbid, album_title, duration_ms, cover_path, availability_tier,
			source_group_id, swarm_visibility, metadata_json, played_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		norm.TrackKey, norm.RecordingMBID, norm.Title, norm.ArtistMBID, norm.ArtistName,
		norm.AlbumMBID, norm.AlbumTitle, norm.DurationMS, norm.CoverPath, norm.AvailabilityTier,
		strings.TrimSpace(entry.SourceGroupID), strings.TrimSpace(entry.SwarmVisibility),
		string(metaBytes), nowUnix,
	)
	if err != nil {
		return PlayHistoryEntry{}, fmt.Errorf("record play history: %w", err)
	}
	s.markHashtagDirty(ctx, hashtagEntityQueriesForTrack(norm)...)
	id, _ := res.LastInsertId()
	return PlayHistoryEntry{
		ID:              id,
		LibraryTrack:    norm,
		SourceGroupID:   strings.TrimSpace(entry.SourceGroupID),
		SwarmVisibility: strings.TrimSpace(entry.SwarmVisibility),
		PlayedAtUnix:    nowUnix,
	}, nil
}

// ListPlayHistory returns recently played tracks ordered newest-first.
// When deduplicate is true, only the most recent play per track_key is returned.
func (s *LibraryStore) ListPlayHistory(ctx context.Context, limit int, deduplicate bool) ([]PlayHistoryEntry, error) {
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = 20
	}
	fetchLimit := limit
	if deduplicate {
		fetchLimit = limit * 5
		if fetchLimit < 50 {
			fetchLimit = 50
		}
	}

	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT id, track_key, recording_mbid, title, artist_mbid, artist_name,
		        album_mbid, album_title, duration_ms, cover_path, availability_tier,
		        source_group_id, swarm_visibility, played_at_unix
		 FROM play_history
		 ORDER BY played_at_unix DESC, id DESC
		 LIMIT ?`,
		fetchLimit,
	)
	if err != nil {
		return nil, fmt.Errorf("list play history: %w", err)
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	out := make([]PlayHistoryEntry, 0, limit)
	for rows.Next() {
		var item PlayHistoryEntry
		if err := rows.Scan(
			&item.ID, &item.TrackKey, &item.RecordingMBID, &item.Title, &item.ArtistMBID, &item.ArtistName,
			&item.AlbumMBID, &item.AlbumTitle, &item.DurationMS, &item.CoverPath, &item.AvailabilityTier,
			&item.SourceGroupID, &item.SwarmVisibility, &item.PlayedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan play history: %w", err)
		}
		if deduplicate {
			if _, ok := seen[item.TrackKey]; ok {
				continue
			}
			seen[item.TrackKey] = struct{}{}
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

func reindexPlaylistTracksTx(ctx context.Context, tx *sql.Tx, playlistID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM playlist_tracks WHERE playlist_id = ? ORDER BY position ASC, id ASC`, playlistID)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var rowID int64
		if err := rows.Scan(&rowID); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, rowID)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for pos, rowID := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE playlist_tracks SET position = ? WHERE id = ?`, pos, rowID); err != nil {
			return err
		}
	}
	return nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func sanitizeFilename(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "playlist"
	}
	return b.String()
}

// sanitizeExportText keeps one line of user text safe for line-oriented export
// formats: control characters become spaces and runs of whitespace collapse.
func sanitizeExportText(value string) string {
	mapped := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(value))
	return strings.Join(strings.Fields(mapped), " ")
}

// NewExportFilename builds a deterministic, collision-resistant file name for
// an export. ASCII names keep their sanitized stem; names whose stem would fall
// back to "playlist" (or that contain non-ASCII/control characters) get a short
// stable hash suffix so two different names cannot collide.
func NewExportFilename(name, ext string) string {
	trimmed := strings.TrimSpace(name)
	stem := sanitizeFilename(trimmed)
	needsHash := stem == "playlist"
	if !needsHash {
		for _, r := range trimmed {
			if r > unicode.MaxASCII || unicode.IsControl(r) {
				needsHash = true
				break
			}
		}
	}
	if needsHash {
		sum := sha256.Sum256([]byte(strings.ToLower(trimmed)))
		stem += "-" + hex.EncodeToString(sum[:3])
	}
	return stem + ext
}

// IsAlbumSaved reports whether the album key is present in the saved-albums table.
// The key precedence matches ToggleSavedAlbum so catalog hydration and the toggle agree.
func (s *LibraryStore) IsAlbumSaved(ctx context.Context, releaseGroupMBID, artistName, albumTitle string) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	ctx = defaultCtx(ctx)
	key := strings.TrimSpace(releaseGroupMBID)
	if key == "" {
		key = "album:" + strings.ToLower(strings.TrimSpace(artistName)) + "|" + strings.ToLower(strings.TrimSpace(albumTitle))
	}
	if key == "album:|" {
		return false, nil
	}
	var count int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM saved_albums WHERE album_key = ?`, key).Scan(&count); err != nil {
		return false, fmt.Errorf("check saved album: %w", err)
	}
	return count > 0, nil
}

// IsArtistFollowed reports whether the artist key is present in the followed-artists table.
// The key precedence matches ToggleFollowedArtist.
func (s *LibraryStore) IsArtistFollowed(ctx context.Context, mbid, name string) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	ctx = defaultCtx(ctx)
	key := ArtistFollowKey("", mbid, name)
	if key == "" {
		return false, nil
	}
	var count int
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM followed_artists WHERE artist_key = ?`, key).Scan(&count); err != nil {
		return false, fmt.Errorf("check followed artist: %w", err)
	}
	if count > 0 {
		return true, nil
	}
	if _, _, found, err := s.legacySymbolFollowKey(ctx, mbid, name); err != nil {
		return false, err
	} else if found {
		return true, nil
	}
	return false, nil
}
