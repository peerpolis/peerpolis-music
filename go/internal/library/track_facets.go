package library

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// UI Milestone 65: lazy materialization of the smart-playlist rule inputs.
//
// Genre and release year are not first-class library columns. They live in the
// TTL-managed metadata_cache (`mb:artist:<mbid>` genres, `mb:release-group:<mbid>`
// first-release-date). Reading that cache on every evaluation would make a
// playlist silently change when the cache is pruned, so the values are copied
// once into track_genres/track_facets and refreshed at most every 24 hours.

const smartFacetRefreshIntervalSec int64 = 24 * 60 * 60

type smartFacetCandidate struct {
	TrackKey     string
	ArtistMBID   string
	AlbumMBID    string
	MetadataJSON string
}

type smartGenre struct {
	Display string
	Norm    string
}

// refreshSmartFacets copies genre/year values for stale candidate tracks. It is
// bounded by the library size and never touches the network.
func (s *LibraryStore) refreshSmartFacets(ctx context.Context, now time.Time) error {
	candidates, err := s.smartFacetCandidates(ctx)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	fresh, err := s.smartFacetFreshness(ctx)
	if err != nil {
		return err
	}
	nowUnix := now.UTC().Unix()
	stale := make([]smartFacetCandidate, 0, len(candidates))
	for _, c := range candidates {
		if refreshed, ok := fresh[c.TrackKey]; ok && nowUnix-refreshed < smartFacetRefreshIntervalSec {
			continue
		}
		stale = append(stale, c)
	}
	if len(stale) == 0 {
		return nil
	}

	cache, err := s.loadMetadataCachePayloads(ctx, stale)
	if err != nil {
		return err
	}
	savedYears, err := s.loadSavedAlbumYears(ctx, stale)
	if err != nil {
		return err
	}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin smart facet refresh: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, c := range stale {
		genres, genreSource := smartGenresForCandidate(c, cache)
		year, yearSource := smartYearForCandidate(c, cache, savedYears)

		if _, err := tx.ExecContext(ctx, `DELETE FROM track_genres WHERE track_key = ?`, c.TrackKey); err != nil {
			return fmt.Errorf("clear track genres: %w", err)
		}
		for _, g := range genres {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO track_genres (track_key, genre_norm, genre_display, source, updated_at_unix)
				 VALUES (?, ?, ?, ?, ?)`,
				c.TrackKey, g.Norm, g.Display, genreSource, nowUnix,
			); err != nil {
				return fmt.Errorf("insert track genre: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO track_facets (track_key, year, genre_source, year_source, refreshed_at_unix)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(track_key) DO UPDATE SET
			     year = excluded.year,
			     genre_source = excluded.genre_source,
			     year_source = excluded.year_source,
			     refreshed_at_unix = excluded.refreshed_at_unix`,
			c.TrackKey, year, genreSource, yearSource, nowUnix,
		); err != nil {
			return fmt.Errorf("upsert track facet: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit smart facet refresh: %w", err)
	}
	return nil
}

func (s *LibraryStore) smartFacetCandidates(ctx context.Context) ([]smartFacetCandidate, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `
		SELECT track_key,
		       MAX(artist_mbid) AS artist_mbid,
		       MAX(album_mbid) AS album_mbid,
		       MAX(CASE WHEN metadata_json <> '' AND metadata_json <> '{}' THEN metadata_json ELSE '' END) AS metadata_json
		  FROM (
		        SELECT track_key, artist_mbid, album_mbid, metadata_json FROM liked_songs
		        UNION ALL
		        SELECT track_key, artist_mbid, album_mbid, metadata_json FROM playlist_tracks
		        UNION ALL
		        SELECT track_key, artist_mbid, album_mbid, metadata_json FROM play_history
		  )
		 GROUP BY track_key`)
	if err != nil {
		return nil, fmt.Errorf("list smart facet candidates: %w", err)
	}
	defer rows.Close()

	out := make([]smartFacetCandidate, 0)
	for rows.Next() {
		var c smartFacetCandidate
		if err := rows.Scan(&c.TrackKey, &c.ArtistMBID, &c.AlbumMBID, &c.MetadataJSON); err != nil {
			return nil, fmt.Errorf("scan smart facet candidate: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *LibraryStore) smartFacetFreshness(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT track_key, refreshed_at_unix FROM track_facets`)
	if err != nil {
		return nil, fmt.Errorf("list track facet freshness: %w", err)
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var key string
		var refreshed int64
		if err := rows.Scan(&key, &refreshed); err != nil {
			return nil, fmt.Errorf("scan track facet freshness: %w", err)
		}
		out[key] = refreshed
	}
	return out, rows.Err()
}

func (s *LibraryStore) loadMetadataCachePayloads(ctx context.Context, candidates []smartFacetCandidate) (map[string]string, error) {
	keys := make([]string, 0, len(candidates)*2)
	seen := make(map[string]struct{}, len(candidates)*2)
	add := func(key string) {
		if key == "" {
			return
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	for _, c := range candidates {
		if mbid := strings.TrimSpace(c.ArtistMBID); mbid != "" {
			add("mb:artist:" + mbid)
		}
		if mbid := strings.TrimSpace(c.AlbumMBID); mbid != "" {
			add("mb:release-group:" + mbid)
		}
	}

	out := make(map[string]string, len(keys))
	const chunk = 400
	for start := 0; start < len(keys); start += chunk {
		end := start + chunk
		if end > len(keys) {
			end = len(keys)
		}
		part := keys[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		args := make([]any, len(part))
		for i, key := range part {
			args[i] = key
		}
		rows, err := s.db.SQL().QueryContext(ctx,
			`SELECT cache_key, payload_json FROM metadata_cache WHERE cache_key IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("load metadata cache payloads: %w", err)
		}
		for rows.Next() {
			var key, payload string
			if err := rows.Scan(&key, &payload); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("scan metadata cache payload: %w", err)
			}
			out[key] = payload
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("iterate metadata cache payloads: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

func (s *LibraryStore) loadSavedAlbumYears(ctx context.Context, candidates []smartFacetCandidate) (map[string]int, error) {
	ids := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		mbid := strings.TrimSpace(c.AlbumMBID)
		if mbid == "" {
			continue
		}
		if _, ok := seen[mbid]; ok {
			continue
		}
		seen[mbid] = struct{}{}
		ids = append(ids, mbid)
	}
	out := make(map[string]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = id
		}
		rows, err := s.db.SQL().QueryContext(ctx,
			`SELECT release_group_mbid, release_date FROM saved_albums
			  WHERE release_group_mbid IN (`+placeholders+`)`,
			args...,
		)
		if err != nil {
			return nil, fmt.Errorf("load saved album years: %w", err)
		}
		for rows.Next() {
			var id, date string
			if err := rows.Scan(&id, &date); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("scan saved album year: %w", err)
			}
			if year := parseReleaseYearText(date); year > 0 {
				out[id] = year
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("iterate saved album years: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

func smartGenresForCandidate(c smartFacetCandidate, cache map[string]string) ([]smartGenre, string) {
	raw := extractGenresFromMetaJSON(c.MetadataJSON)
	source := ""
	if len(raw) == 0 && strings.TrimSpace(c.ArtistMBID) != "" {
		if payload, ok := cache["mb:artist:"+strings.TrimSpace(c.ArtistMBID)]; ok {
			raw = parseArtistGenreNames(payload)
			if len(raw) > 0 {
				source = "mb:artist"
			}
		}
	} else if len(raw) > 0 {
		source = "metadata_json"
	}
	if len(raw) == 0 {
		return nil, ""
	}

	out := make([]smartGenre, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		display := strings.TrimSpace(value)
		if display == "" {
			continue
		}
		norm := strings.ToLower(display)
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, smartGenre{Display: display, Norm: norm})
		if len(out) >= 8 {
			break
		}
	}
	return out, source
}

func smartYearForCandidate(c smartFacetCandidate, cache map[string]string, savedYears map[string]int) (int, string) {
	if strings.TrimSpace(c.AlbumMBID) != "" {
		if payload, ok := cache["mb:release-group:"+strings.TrimSpace(c.AlbumMBID)]; ok {
			if year := parseReleaseYearPayload(payload); year > 0 {
				return year, "mb:release-group"
			}
		}
	}
	if year, ok := savedYears[strings.TrimSpace(c.AlbumMBID)]; ok && year > 0 {
		return year, "saved_album"
	}
	return 0, ""
}

// parseArtistGenreNames mirrors the genre shapes already parsed by stats.go.
func parseArtistGenreNames(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	var doc struct {
		Genres []struct {
			Name string `json:"name"`
		} `json:"genres"`
		Tags []struct {
			Name string `json:"name"`
		} `json:"tags"`
	}
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil
	}
	out := make([]string, 0, 8)
	for _, g := range doc.Genres {
		if name := strings.TrimSpace(g.Name); name != "" {
			out = append(out, name)
			if len(out) >= 8 {
				return out
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, t := range doc.Tags {
		if name := strings.TrimSpace(t.Name); name != "" {
			out = append(out, name)
			if len(out) >= 8 {
				return out
			}
		}
	}
	return out
}

func parseReleaseYearPayload(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return 0
	}
	var doc struct {
		FirstReleaseDate string `json:"first-release-date"`
		Date             string `json:"date"`
	}
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return 0
	}
	value := strings.TrimSpace(doc.FirstReleaseDate)
	if value == "" {
		value = strings.TrimSpace(doc.Date)
	}
	return parseReleaseYearText(value)
}

func parseReleaseYearText(value string) int {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 4 {
		return 0
	}
	year, err := strconv.Atoi(trimmed[:4])
	if err != nil || year < 1 || year > 3000 {
		return 0
	}
	return year
}
