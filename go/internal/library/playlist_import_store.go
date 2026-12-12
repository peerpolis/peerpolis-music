package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 57: transactional playlist import persistence.
//
// Unlike AddTrackToPlaylist (one transaction per track), an import validates the
// target, allocates contiguous positions and inserts every new entry inside a
// single transaction, so a failure leaves no half-written playlist.

// PlaylistImportTarget is exactly one destination: an existing playlist or a new
// playlist name.
type PlaylistImportTarget struct {
	PlaylistID string
	NewName    string
	FolderID   string
}

// PlaylistImportWriteResult reports what a commit actually changed.
type PlaylistImportWriteResult struct {
	PlaylistID           string
	PlaylistCreated      bool
	Added                int
	DuplicatesInPlaylist int
	FirstPosition        int
}

// ImportPlaylistTracks appends normalized tracks to a playlist in one
// transaction. Duplicates already present in the target are skipped. A new
// playlist is created only when at least one track is inserted.
func (s *LibraryStore) ImportPlaylistTracks(ctx context.Context, target PlaylistImportTarget, tracks []LibraryTrack) (PlaylistImportWriteResult, error) {
	return s.importPlaylistTracksTx(ctx, target, tracks, nil)
}

// importPlaylistTracksTx is the single write body shared by the M57 import and
// the M69 recorded import. When prov is non-nil the provenance row is upserted
// inside the same transaction, so a playlist can never exist without its
// source mapping (and vice versa).
func (s *LibraryStore) importPlaylistTracksTx(ctx context.Context, target PlaylistImportTarget, tracks []LibraryTrack, prov *PlaylistImportProvenance) (PlaylistImportWriteResult, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return PlaylistImportWriteResult{}, errors.New("library store is not initialized")
	}
	targetID := strings.TrimSpace(target.PlaylistID)
	targetName := strings.TrimSpace(target.NewName)
	if (targetID == "") == (targetName == "") {
		return PlaylistImportWriteResult{}, errors.New("exactly one playlist target is required")
	}

	clean := make([]LibraryTrack, 0, len(tracks))
	seen := make(map[string]struct{}, len(tracks))
	for _, candidate := range tracks {
		norm, err := normalizeLibraryTrack(candidate)
		if err != nil || strings.TrimSpace(norm.Title) == "" {
			continue
		}
		if _, duplicate := seen[norm.TrackKey]; duplicate {
			continue
		}
		seen[norm.TrackKey] = struct{}{}
		clean = append(clean, norm)
	}
	if len(clean) == 0 {
		if targetID != "" && prov != nil {
			tx, err := s.db.SQL().BeginTx(ctx, nil)
			if err != nil {
				return PlaylistImportWriteResult{}, fmt.Errorf("begin import playlist tx: %w", err)
			}
			defer func() { _ = tx.Rollback() }()
			result := PlaylistImportWriteResult{PlaylistID: targetID}
			if err := s.upsertPlaylistImportTx(ctx, tx, targetID, result, *prov); err != nil {
				return PlaylistImportWriteResult{}, err
			}
			if err := tx.Commit(); err != nil {
				return PlaylistImportWriteResult{}, fmt.Errorf("commit import playlist: %w", err)
			}
			return result, nil
		}
		return PlaylistImportWriteResult{PlaylistID: targetID}, nil
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return PlaylistImportWriteResult{}, fmt.Errorf("begin import playlist tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result := PlaylistImportWriteResult{PlaylistID: targetID}
	if targetID != "" {
		var kind string
		if err := tx.QueryRowContext(ctx, `SELECT kind FROM playlists WHERE id = ?`, targetID).Scan(&kind); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return PlaylistImportWriteResult{}, importErrorf("playlist_not_found", "That playlist no longer exists. Refresh the library and try again.")
			}
			return PlaylistImportWriteResult{}, fmt.Errorf("check import playlist: %w", err)
		}
		if kind == PlaylistKindSmart {
			return PlaylistImportWriteResult{}, importErrorf("playlist_not_static", "This is a smart playlist. Its tracks come from its rules.")
		}
	} else {
		targetID = newUUID()
		nowUnix := s.now().UTC().Unix()
		var folderArg any
		if folder := strings.TrimSpace(target.FolderID); folder != "" {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM playlist_folders WHERE id = ?`, folder).Scan(&exists); err != nil {
				return PlaylistImportWriteResult{}, fmt.Errorf("check import playlist folder: %w", err)
			}
			if exists == 0 {
				return PlaylistImportWriteResult{}, importErrorf("folder_not_found", "That folder no longer exists. Refresh and try again.")
			}
			folderArg = folder
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO playlists (id, name, description, cover_path, created_at_unix, updated_at_unix, folder_id)
			 VALUES (?, ?, '', '', ?, ?, ?)`,
			targetID, targetName, nowUnix, nowUnix, folderArg,
		); err != nil {
			return PlaylistImportWriteResult{}, fmt.Errorf("create import playlist: %w", err)
		}
		result.PlaylistID = targetID
		result.PlaylistCreated = true
	}

	existingKeys, err := playlistTrackKeysTx(ctx, tx, targetID)
	if err != nil {
		return PlaylistImportWriteResult{}, err
	}
	var nextPosition int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(position) + 1, 0) FROM playlist_tracks WHERE playlist_id = ?`, targetID,
	).Scan(&nextPosition); err != nil {
		return PlaylistImportWriteResult{}, fmt.Errorf("next import position: %w", err)
	}

	nowUnix := s.now().UTC().Unix()
	coverPath := ""
	for _, track := range clean {
		if _, duplicate := existingKeys[track.TrackKey]; duplicate {
			result.DuplicatesInPlaylist++
			continue
		}
		metaBytes, _ := json.Marshal(track)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO playlist_tracks (
				playlist_id, position, track_key, recording_mbid, title,
				artist_mbid, artist_name, album_mbid, album_title, duration_ms,
				cover_path, availability_tier, metadata_json, added_at_unix
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			targetID, nextPosition, track.TrackKey, track.RecordingMBID, track.Title,
			track.ArtistMBID, track.ArtistName, track.AlbumMBID, track.AlbumTitle, track.DurationMS,
			track.CoverPath, track.AvailabilityTier, string(metaBytes), nowUnix,
		); err != nil {
			return PlaylistImportWriteResult{}, fmt.Errorf("insert import playlist track: %w", err)
		}
		existingKeys[track.TrackKey] = struct{}{}
		_ = s.clearOlderTombstone(ctx, tx, TombstonePlaylistTrack, playlistTrackTombstoneKey(targetID, track.TrackKey), nowUnix)
		if result.Added == 0 {
			result.FirstPosition = nextPosition
		}
		if coverPath == "" && strings.TrimSpace(track.CoverPath) != "" {
			coverPath = track.CoverPath
		}
		result.Added++
		nextPosition++
	}

	if result.Added == 0 {
		// Nothing to write. A freshly created playlist must not survive empty.
		if result.PlaylistCreated {
			return PlaylistImportWriteResult{}, nil
		}
		if prov != nil {
			if err := s.upsertPlaylistImportTx(ctx, tx, result.PlaylistID, result, *prov); err != nil {
				return PlaylistImportWriteResult{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return PlaylistImportWriteResult{}, fmt.Errorf("commit import playlist: %w", err)
		}
		return result, nil
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE playlists
		 SET updated_at_unix = ?,
		     cover_path = CASE WHEN cover_path = '' AND ? != '' THEN ? ELSE cover_path END
		 WHERE id = ?`,
		nowUnix, coverPath, coverPath, targetID,
	); err != nil {
		return PlaylistImportWriteResult{}, fmt.Errorf("update import playlist: %w", err)
	}
	if prov != nil {
		if err := s.upsertPlaylistImportTx(ctx, tx, targetID, result, *prov); err != nil {
			return PlaylistImportWriteResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return PlaylistImportWriteResult{}, fmt.Errorf("commit import playlist: %w", err)
	}
	return result, nil
}

func playlistTrackKeysTx(ctx context.Context, tx *sql.Tx, playlistID string) (map[string]struct{}, error) {
	rows, err := tx.QueryContext(ctx, `SELECT track_key FROM playlist_tracks WHERE playlist_id = ?`, playlistID)
	if err != nil {
		return nil, fmt.Errorf("load import target keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	keys := make(map[string]struct{}, 64)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan import target key: %w", err)
		}
		if key = strings.TrimSpace(key); key != "" {
			keys[key] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate import target keys: %w", err)
	}
	return keys, nil
}
