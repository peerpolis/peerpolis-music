package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// UI Milestone 65: user-owned track ratings (0 = unrated, 1..5 = stars).
// Ratings are device-local in M65; they are not part of the Tier-0 sync export.

const (
	TrackRatingMin = 0
	TrackRatingMax = 5
)

// SetTrackRating stores (or clears) one track rating and returns the stored value.
func (s *LibraryStore) SetTrackRating(ctx context.Context, trackKey string, rating int) (int, error) {
	ctx = defaultCtx(ctx)
	key := strings.TrimSpace(trackKey)
	if key == "" {
		return 0, errors.New("track_key must not be empty")
	}
	if rating < TrackRatingMin || rating > TrackRatingMax {
		return 0, fmt.Errorf("rating must be between %d and %d", TrackRatingMin, TrackRatingMax)
	}
	nowUnix := s.now().UTC().Unix()
	if _, err := s.db.SQL().ExecContext(ctx,
		`INSERT INTO track_ratings (track_key, rating, updated_at_unix)
		 VALUES (?, ?, ?)
		 ON CONFLICT(track_key) DO UPDATE SET
		     rating = excluded.rating,
		     updated_at_unix = excluded.updated_at_unix`,
		key, rating, nowUnix,
	); err != nil {
		return 0, fmt.Errorf("set track rating: %w", err)
	}
	return rating, nil
}

// GetTrackRating returns 0 when the track has no rating row.
func (s *LibraryStore) GetTrackRating(ctx context.Context, trackKey string) (int, error) {
	ctx = defaultCtx(ctx)
	key := strings.TrimSpace(trackKey)
	if key == "" {
		return 0, errors.New("track_key must not be empty")
	}
	var rating int
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT rating FROM track_ratings WHERE track_key = ? LIMIT 1`, key,
	).Scan(&rating)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("get track rating: %w", err)
	}
	if rating < TrackRatingMin || rating > TrackRatingMax {
		// A damaged row must never leak an impossible star count into the UI.
		return 0, nil
	}
	return rating, nil
}
