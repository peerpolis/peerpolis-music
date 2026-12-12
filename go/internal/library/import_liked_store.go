package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 69: one-transaction bulk liked-songs import.
//
// Unlike ToggleLikedSong, this path only adds: an existing row (same track_key
// or same non-empty recording_mbid) is a duplicate and is left untouched.

// LikedImportResult reports what a liked-songs import changed.
type LikedImportResult struct {
	Added      int
	Duplicates int
	Skipped    map[string]int
}

// ImportLikedSongs inserts normalized liked rows in one transaction.
func (s *LibraryStore) ImportLikedSongs(ctx context.Context, tracks []LibraryTrack) (LikedImportResult, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return LikedImportResult{}, errors.New("library store is not initialized")
	}
	result := LikedImportResult{Skipped: map[string]int{}}

	clean := make([]LibraryTrack, 0, len(tracks))
	for _, candidate := range tracks {
		norm, err := normalizeLibraryTrack(candidate)
		if err != nil || strings.TrimSpace(norm.Title) == "" {
			result.Skipped["missing_title"]++
			continue
		}
		clean = append(clean, norm)
	}
	if len(clean) == 0 {
		return result, nil
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return LikedImportResult{}, fmt.Errorf("begin liked import tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	check, err := tx.PrepareContext(ctx,
		`SELECT track_key FROM liked_songs WHERE track_key = ? OR (? != '' AND recording_mbid = ?) LIMIT 1`)
	if err != nil {
		return LikedImportResult{}, fmt.Errorf("prepare liked lookup: %w", err)
	}
	defer func() { _ = check.Close() }()
	insert, err := tx.PrepareContext(ctx,
		`INSERT INTO liked_songs (
			track_key, recording_mbid, title, artist_mbid, artist_name,
			album_mbid, album_title, duration_ms, cover_path, availability_tier,
			metadata_json, liked_at_unix
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(track_key) DO NOTHING`)
	if err != nil {
		return LikedImportResult{}, fmt.Errorf("prepare liked insert: %w", err)
	}
	defer func() { _ = insert.Close() }()

	nowUnix := s.now().UTC().Unix()
	for _, track := range clean {
		var existingKey string
		lookupErr := check.QueryRowContext(ctx,
			track.TrackKey, track.RecordingMBID, track.RecordingMBID).Scan(&existingKey)
		if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
			return LikedImportResult{}, fmt.Errorf("check liked import: %w", lookupErr)
		}
		if lookupErr == nil && strings.TrimSpace(existingKey) != "" {
			result.Duplicates++
			continue
		}
		metaBytes, _ := json.Marshal(track)
		execResult, insertErr := insert.ExecContext(ctx,
			track.TrackKey, track.RecordingMBID, track.Title, track.ArtistMBID, track.ArtistName,
			track.AlbumMBID, track.AlbumTitle, track.DurationMS, track.CoverPath, track.AvailabilityTier,
			string(metaBytes), nowUnix,
		)
		if insertErr != nil {
			return LikedImportResult{}, fmt.Errorf("insert liked import: %w", insertErr)
		}
		if affected, _ := execResult.RowsAffected(); affected == 0 {
			result.Duplicates++
			continue
		}
		_ = s.clearOlderTombstone(ctx, tx, TombstoneLikedSong, track.TrackKey, nowUnix)
		result.Added++
	}
	if err := tx.Commit(); err != nil {
		return LikedImportResult{}, fmt.Errorf("commit liked import: %w", err)
	}
	return result, nil
}
