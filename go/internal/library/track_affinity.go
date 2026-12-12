package library

import (
	"context"
	"strings"
	"time"
)

// SetTrackSourceAffinity remembers the provider/locator a track was opened
// from, even after its audio has been cached or pinned locally.
func (s *LibraryStore) SetTrackSourceAffinity(ctx context.Context, trackKey, affinityJSON string) error {
	key := strings.TrimSpace(trackKey)
	raw := strings.TrimSpace(affinityJSON)
	if s == nil || s.db == nil || key == "" || raw == "" {
		return nil
	}
	_, err := s.db.SQL().ExecContext(ctx, `
		INSERT INTO track_source_affinity(track_key, affinity_json, updated_at_unix)
		VALUES(?, ?, ?)
		ON CONFLICT(track_key) DO UPDATE SET
			affinity_json = excluded.affinity_json,
			updated_at_unix = excluded.updated_at_unix`,
		key, raw, time.Now().Unix())
	return err
}

// TrackSourceAffinity returns the stored affinity JSON for a track.
func (s *LibraryStore) TrackSourceAffinity(ctx context.Context, trackKey string) (string, bool, error) {
	key := strings.TrimSpace(trackKey)
	if s == nil || s.db == nil || key == "" {
		return "", false, nil
	}
	var raw string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT affinity_json FROM track_source_affinity WHERE track_key = ?`, key).Scan(&raw)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no rows") {
			return "", false, nil
		}
		return "", false, err
	}
	return raw, true, nil
}
