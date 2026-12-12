package library

import (
	"context"
	"fmt"
	"strings"
)

const (
	defaultRecentAlbumsLimit = 12
	maxRecentAlbumsLimit     = 50
)

// RecentAlbumEntry represents a deduplicated recently played album aggregated
// from play_history, preserving newest playback metadata and coalescing
// identity/artwork fields from older plays of the same album.
type RecentAlbumEntry struct {
	AlbumKey         string `json:"album_key"`
	ReleaseGroupMBID string `json:"release_group_mbid,omitempty"`
	AlbumMBID        string `json:"album_mbid,omitempty"`
	EntityType       string `json:"entity_type"` // always "album"
	Title            string `json:"title"`
	ArtistMBID       string `json:"artist_mbid,omitempty"`
	ArtistName       string `json:"artist_name"`
	CoverPath        string `json:"cover_path,omitempty"`
	AccentHex        string `json:"accent_hex"`
	ReleaseDate      string `json:"release_date,omitempty"`
	ReleaseType      string `json:"release_type,omitempty"`
	SourceGroupID    string `json:"source_group_id,omitempty"`
	SwarmVisibility  string `json:"swarm_visibility,omitempty"`
	LastTrackTitle   string `json:"last_track_title,omitempty"`
	PlayedAtUnix     int64  `json:"played_at_unix"`
}

type recentAlbumRow struct {
	albumMBID       string
	albumTitle      string
	artistMBID      string
	artistName      string
	coverPath       string
	sourceGroupID   string
	swarmVisibility string
	trackTitle      string
	playedAtUnix    int64
}

// ListRecentAlbums returns recently played albums ordered newest-first,
// deduplicated by canonical album key and normalized artist+title while
// coalescing missing metadata from older plays of the same album.
func (s *LibraryStore) ListRecentAlbums(ctx context.Context, limit int) ([]RecentAlbumEntry, error) {
	if s == nil || s.db == nil {
		return make([]RecentAlbumEntry, 0), nil
	}
	ctx = defaultCtx(ctx)
	if limit <= 0 {
		limit = defaultRecentAlbumsLimit
	}
	if limit > maxRecentAlbumsLimit {
		limit = maxRecentAlbumsLimit
	}

	batchSize := max(limit*10, 100)
	out := make([]RecentAlbumEntry, 0, limit)
	byPrimary := make(map[string]int, limit)
	byName := make(map[string]int, limit)
	hidden, err := s.recentAlbumHiddenKeys(ctx)
	if err != nil {
		return nil, err
	}

	for offset := 0; ; offset += batchSize {
		batch, err := s.fetchRecentAlbumBatch(ctx, batchSize, offset)
		if err != nil {
			return nil, err
		}
		for _, row := range batch {
			albumMBID := strings.TrimSpace(row.albumMBID)
			albumTitle := strings.TrimSpace(row.albumTitle)
			if albumMBID == "" && albumTitle == "" {
				continue
			}
			artistMBID := strings.TrimSpace(row.artistMBID)
			artistName := strings.TrimSpace(row.artistName)
			coverPath := strings.TrimSpace(row.coverPath)
			sourceGroupID := strings.TrimSpace(row.sourceGroupID)
			swarmVisibility := strings.TrimSpace(row.swarmVisibility)
			trackTitle := strings.TrimSpace(row.trackTitle)

			primaryKey := CanonicalAlbumKey(albumMBID, artistName, albumTitle)
			if _, isHidden := hidden[primaryKey]; isHidden {
				continue
			}
			nameKey := ""
			if albumTitle != "" {
				nameKey = normalizedAlbumNameKey(artistName, albumTitle)
			}

			idx := -1
			if existing, ok := byPrimary[primaryKey]; ok {
				idx = existing
			} else if nameKey != "" {
				if existing, ok := byName[nameKey]; ok {
					idx = existing
				}
			}

			if idx >= 0 {
				coalesceRecentAlbumEntry(
					&out[idx],
					idx,
					byPrimary,
					byName,
					albumMBID,
					albumTitle,
					artistMBID,
					artistName,
					coverPath,
					sourceGroupID,
					swarmVisibility,
				)
				continue
			}

			if len(out) >= limit {
				// Continue scanning the remainder of this batch only to coalesce
				// metadata onto already-collected albums.
				continue
			}

			newIdx := len(out)
			out = append(out, RecentAlbumEntry{
				AlbumKey:         primaryKey,
				ReleaseGroupMBID: albumMBID,
				AlbumMBID:        albumMBID,
				EntityType:       "album",
				Title:            firstNonEmpty(albumTitle, albumMBID),
				ArtistMBID:       artistMBID,
				ArtistName:       artistName,
				CoverPath:        coverPath,
				AccentHex:        "#1DB954",
				SourceGroupID:    sourceGroupID,
				SwarmVisibility:  swarmVisibility,
				LastTrackTitle:   trackTitle,
				PlayedAtUnix:     row.playedAtUnix,
			})
			byPrimary[primaryKey] = newIdx
			if nameKey != "" {
				byName[nameKey] = newIdx
			}
		}

		if len(out) >= limit || len(batch) < batchSize {
			break
		}
	}

	return out, nil
}

func (s *LibraryStore) fetchRecentAlbumBatch(ctx context.Context, limit, offset int) ([]recentAlbumRow, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT album_mbid, album_title, artist_mbid, artist_name,
		        cover_path, source_group_id, swarm_visibility,
		        title, played_at_unix
		 FROM play_history
		 ORDER BY played_at_unix DESC, id DESC
		 LIMIT ? OFFSET ?`,
		limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("list recent albums: %w", err)
	}
	defer rows.Close()

	batch := make([]recentAlbumRow, 0, min(limit, 100))
	for rows.Next() {
		var r recentAlbumRow
		if err := rows.Scan(
			&r.albumMBID,
			&r.albumTitle,
			&r.artistMBID,
			&r.artistName,
			&r.coverPath,
			&r.sourceGroupID,
			&r.swarmVisibility,
			&r.trackTitle,
			&r.playedAtUnix,
		); err != nil {
			return nil, fmt.Errorf("scan recent album row: %w", err)
		}
		batch = append(batch, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent albums: %w", err)
	}
	return batch, nil
}

func coalesceRecentAlbumEntry(
	entry *RecentAlbumEntry,
	idx int,
	byPrimary map[string]int,
	byName map[string]int,
	albumMBID string,
	albumTitle string,
	artistMBID string,
	artistName string,
	coverPath string,
	sourceGroupID string,
	swarmVisibility string,
) {
	if entry.AlbumMBID == "" && albumMBID != "" {
		entry.AlbumMBID = albumMBID
		if entry.ReleaseGroupMBID == "" {
			entry.ReleaseGroupMBID = albumMBID
		}
		entry.AlbumKey = albumMBID
		byPrimary[albumMBID] = idx
	} else if entry.ReleaseGroupMBID == "" && albumMBID != "" {
		entry.ReleaseGroupMBID = albumMBID
	}
	if (entry.Title == "" || (entry.AlbumMBID != "" && entry.Title == entry.AlbumMBID)) && albumTitle != "" {
		entry.Title = albumTitle
	}
	if entry.ArtistMBID == "" && artistMBID != "" {
		entry.ArtistMBID = artistMBID
	}
	if entry.ArtistName == "" && artistName != "" {
		entry.ArtistName = artistName
	}
	if entry.CoverPath == "" && coverPath != "" {
		entry.CoverPath = coverPath
	}
	if entry.SourceGroupID == "" && sourceGroupID != "" {
		entry.SourceGroupID = sourceGroupID
	}
	if entry.SwarmVisibility == "" && swarmVisibility != "" {
		entry.SwarmVisibility = swarmVisibility
	}
	if entry.Title != "" {
		if key := normalizedAlbumNameKey(entry.ArtistName, entry.Title); key != "" {
			if _, ok := byName[key]; !ok {
				byName[key] = idx
			}
		}
	}
}

func normalizedAlbumNameKey(artistName, albumTitle string) string {
	return "album:" + strings.ToLower(strings.TrimSpace(artistName)) + "|" + strings.ToLower(strings.TrimSpace(albumTitle))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
