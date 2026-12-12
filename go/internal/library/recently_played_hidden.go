package library

import (
	"context"
	"strings"
	"time"
)

// UI M83: hide an album from Recently Played without deleting play history.
// The canonical album key is the same key returned by ListRecentAlbums.

func (s *LibraryStore) recentAlbumHiddenKeys(ctx context.Context) (map[string]struct{}, error) {
	if s == nil || s.db == nil {
		return map[string]struct{}{}, nil
	}
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT album_key FROM recently_played_hidden`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if trimmed := strings.TrimSpace(key); trimmed != "" {
			out[trimmed] = struct{}{}
		}
	}
	return out, rows.Err()
}

// HideRecentAlbum excludes albumKey from Recently Played from now on.
func (s *LibraryStore) HideRecentAlbum(ctx context.Context, albumKey string) error {
	key := strings.TrimSpace(albumKey)
	if s == nil || s.db == nil || key == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO recently_played_hidden(album_key, hidden_at_unix) VALUES(?, ?)
		 ON CONFLICT(album_key) DO UPDATE SET hidden_at_unix = excluded.hidden_at_unix`,
		key, time.Now().Unix())
	return err
}

// RestoreRecentAlbum reverses HideRecentAlbum.
func (s *LibraryStore) RestoreRecentAlbum(ctx context.Context, albumKey string) error {
	key := strings.TrimSpace(albumKey)
	if s == nil || s.db == nil || key == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx, `DELETE FROM recently_played_hidden WHERE album_key = ?`, key)
	return err
}
