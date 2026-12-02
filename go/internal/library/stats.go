package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	StatsPeriod7D   = "7d"
	StatsPeriod30D  = "30d"
	StatsPeriodYear = "year"
	StatsPeriodAll  = "all"
)

// ArtistStatItem represents one entry in the local Top Artists ranking.
type ArtistStatItem struct {
	ArtistMBID      string `json:"artist_mbid,omitempty"`
	ArtistName      string `json:"artist_name"`
	PlayCount       int64  `json:"play_count"`
	TotalDurationMS int64  `json:"total_duration_ms"`
	CoverPath       string `json:"cover_path,omitempty"`
}

// AlbumStatItem represents one entry in the local Top Albums ranking.
type AlbumStatItem struct {
	AlbumMBID       string `json:"album_mbid,omitempty"`
	AlbumTitle      string `json:"album_title"`
	ArtistMBID      string `json:"artist_mbid,omitempty"`
	ArtistName      string `json:"artist_name"`
	PlayCount       int64  `json:"play_count"`
	TotalDurationMS int64  `json:"total_duration_ms"`
	CoverPath       string `json:"cover_path,omitempty"`
}

// TrackStatItem represents one entry in the local Top Tracks ranking.
type TrackStatItem struct {
	TrackKey        string `json:"track_key"`
	RecordingMBID   string `json:"recording_mbid,omitempty"`
	Title           string `json:"title"`
	ArtistMBID      string `json:"artist_mbid,omitempty"`
	ArtistName      string `json:"artist_name"`
	AlbumMBID       string `json:"album_mbid,omitempty"`
	AlbumTitle      string `json:"album_title,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	PlayCount       int64  `json:"play_count"`
	TotalDurationMS int64  `json:"total_duration_ms"`
	CoverPath       string `json:"cover_path,omitempty"`
}

// GenreStatItem represents one entry in the local Top Genres breakdown.
type GenreStatItem struct {
	Genre           string `json:"genre"`
	PlayCount       int64  `json:"play_count"`
	TotalDurationMS int64  `json:"total_duration_ms"`
}

// TimelineBucket represents a single daily or monthly listening activity bucket.
type TimelineBucket struct {
	BucketKey  string `json:"bucket_key"`
	Label      string `json:"label"`
	PlayCount  int64  `json:"play_count"`
	DurationMS int64  `json:"duration_ms"`
}

// HourBucket represents listening activity aggregated by UTC hour-of-day (0..23).
type HourBucket struct {
	Hour       int    `json:"hour"`
	Label      string `json:"label"`
	PlayCount  int64  `json:"play_count"`
	DurationMS int64  `json:"duration_ms"`
}

// ListeningStatsSummary is the 100% local SQLite "Retrospectiva" analytics payload.
type ListeningStatsSummary struct {
	Period          string           `json:"period"`
	SinceUnix       int64            `json:"since_unix"`
	UntilUnix       int64            `json:"until_unix"`
	TotalPlays      int64            `json:"total_plays"`
	TotalDurationMS int64            `json:"total_duration_ms"`
	UniqueArtists   int64            `json:"unique_artists"`
	UniqueAlbums    int64            `json:"unique_albums"`
	UniqueTracks    int64            `json:"unique_tracks"`
	PeakHour        int              `json:"peak_hour"`
	TopArtists      []ArtistStatItem `json:"top_artists"`
	TopAlbums       []AlbumStatItem  `json:"top_albums"`
	TopTracks       []TrackStatItem  `json:"top_tracks"`
	TopGenres       []GenreStatItem  `json:"top_genres"`
	TimelineBuckets []TimelineBucket `json:"timeline_buckets"`
	PeakHours       []HourBucket     `json:"peak_hours"`
}

// NormalizeStatsPeriod canonicalizes a stats period string to 7d, 30d, year, or all.
func NormalizeStatsPeriod(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case StatsPeriod7D:
		return StatsPeriod7D
	case StatsPeriodYear, "ytd", "this_year":
		return StatsPeriodYear
	case StatsPeriodAll, "all_time":
		return StatsPeriodAll
	default:
		return StatsPeriod30D
	}
}

// ComputeListeningStats computes 100% local listening analytics over play_history and metadata_cache.
func (s *LibraryStore) ComputeListeningStats(ctx context.Context, period string) (ListeningStatsSummary, error) {
	ctx = defaultCtx(ctx)
	if s == nil || s.db == nil {
		return ListeningStatsSummary{}, errors.New("library store is not initialized")
	}

	normPeriod := NormalizeStatsPeriod(period)
	now := s.now().UTC()
	untilUnix := now.Unix()
	var sinceUnix int64
	switch normPeriod {
	case StatsPeriod7D:
		sinceUnix = now.Add(-7 * 24 * time.Hour).Unix()
	case StatsPeriod30D:
		sinceUnix = now.Add(-30 * 24 * time.Hour).Unix()
	case StatsPeriodYear:
		sinceUnix = time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
	case StatsPeriodAll:
		sinceUnix = 0
	}

	out := ListeningStatsSummary{
		Period:          normPeriod,
		SinceUnix:       sinceUnix,
		UntilUnix:       untilUnix,
		PeakHour:        -1,
		TopArtists:      make([]ArtistStatItem, 0),
		TopAlbums:       make([]AlbumStatItem, 0),
		TopTracks:       make([]TrackStatItem, 0),
		TopGenres:       make([]GenreStatItem, 0),
		TimelineBuckets: make([]TimelineBucket, 0),
		PeakHours:       make([]HourBucket, 24),
	}
	for h := 0; h < 24; h++ {
		out.PeakHours[h] = HourBucket{
			Hour:  h,
			Label: fmt.Sprintf("%02d", h),
		}
	}

	// 1. KPI Summary
	if err := s.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1),
		        COALESCE(SUM(duration_ms), 0),
		        COUNT(DISTINCT NULLIF(LOWER(TRIM(artist_name)), '')),
		        COUNT(DISTINCT NULLIF(LOWER(TRIM(album_title)), '')),
		        COUNT(DISTINCT track_key)
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ?`,
		sinceUnix, untilUnix,
	).Scan(&out.TotalPlays, &out.TotalDurationMS, &out.UniqueArtists, &out.UniqueAlbums, &out.UniqueTracks); err != nil {
		return out, fmt.Errorf("query stats summary: %w", err)
	}

	// 2. Top Artists (top 10)
	artistRows, err := s.db.SQL().QueryContext(ctx,
		`SELECT MAX(artist_mbid),
		        MIN(TRIM(artist_name)) AS display_name,
		        COUNT(1) AS plays,
		        COALESCE(SUM(duration_ms), 0) AS total_ms,
		        MAX(cover_path)
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ? AND TRIM(artist_name) != ''
		 GROUP BY LOWER(TRIM(artist_name))
		 ORDER BY plays DESC, total_ms DESC, display_name ASC
		 LIMIT 10`,
		sinceUnix, untilUnix,
	)
	if err != nil {
		return out, fmt.Errorf("query top artists: %w", err)
	}
	for artistRows.Next() {
		var item ArtistStatItem
		if err := artistRows.Scan(&item.ArtistMBID, &item.ArtistName, &item.PlayCount, &item.TotalDurationMS, &item.CoverPath); err != nil {
			_ = artistRows.Close()
			return out, err
		}
		out.TopArtists = append(out.TopArtists, item)
	}
	_ = artistRows.Close()
	if err := artistRows.Err(); err != nil {
		return out, err
	}

	// 3. Top Albums (top 10)
	albumRows, err := s.db.SQL().QueryContext(ctx,
		`SELECT MAX(album_mbid),
		        MIN(TRIM(album_title)) AS display_album,
		        MAX(artist_mbid),
		        MIN(TRIM(artist_name)) AS display_artist,
		        COUNT(1) AS plays,
		        COALESCE(SUM(duration_ms), 0) AS total_ms,
		        MAX(cover_path)
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ? AND TRIM(album_title) != ''
		 GROUP BY LOWER(TRIM(artist_name)), LOWER(TRIM(album_title))
		 ORDER BY plays DESC, total_ms DESC, display_album ASC
		 LIMIT 10`,
		sinceUnix, untilUnix,
	)
	if err != nil {
		return out, fmt.Errorf("query top albums: %w", err)
	}
	for albumRows.Next() {
		var item AlbumStatItem
		if err := albumRows.Scan(&item.AlbumMBID, &item.AlbumTitle, &item.ArtistMBID, &item.ArtistName, &item.PlayCount, &item.TotalDurationMS, &item.CoverPath); err != nil {
			_ = albumRows.Close()
			return out, err
		}
		out.TopAlbums = append(out.TopAlbums, item)
	}
	_ = albumRows.Close()
	if err := albumRows.Err(); err != nil {
		return out, err
	}

	// 4. Top Tracks (top 10)
	trackRows, err := s.db.SQL().QueryContext(ctx,
		`SELECT track_key,
		        MAX(recording_mbid),
		        MIN(TRIM(title)) AS display_title,
		        MAX(artist_mbid),
		        MIN(TRIM(artist_name)) AS display_artist,
		        MAX(album_mbid),
		        MAX(album_title),
		        MAX(duration_ms),
		        COUNT(1) AS plays,
		        COALESCE(SUM(duration_ms), 0) AS total_ms,
		        MAX(cover_path)
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ?
		 GROUP BY track_key
		 ORDER BY plays DESC, total_ms DESC, display_title ASC
		 LIMIT 10`,
		sinceUnix, untilUnix,
	)
	if err != nil {
		return out, fmt.Errorf("query top tracks: %w", err)
	}
	for trackRows.Next() {
		var item TrackStatItem
		if err := trackRows.Scan(
			&item.TrackKey, &item.RecordingMBID, &item.Title,
			&item.ArtistMBID, &item.ArtistName, &item.AlbumMBID, &item.AlbumTitle,
			&item.DurationMS, &item.PlayCount, &item.TotalDurationMS, &item.CoverPath,
		); err != nil {
			_ = trackRows.Close()
			return out, err
		}
		out.TopTracks = append(out.TopTracks, item)
	}
	_ = trackRows.Close()
	if err := trackRows.Err(); err != nil {
		return out, err
	}

	// 5. Top Genres (from play_history.metadata_json and cached MusicBrainz artist records in metadata_cache)
	if genres, gErr := s.computeTopGenres(ctx, sinceUnix, untilUnix); gErr == nil {
		out.TopGenres = genres
	}

	// 6. Timeline buckets & 24h Peak Listening Hours
	tsRows, err := s.db.SQL().QueryContext(ctx,
		`SELECT played_at_unix, duration_ms
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ?
		 ORDER BY played_at_unix ASC`,
		sinceUnix, untilUnix,
	)
	if err != nil {
		return out, fmt.Errorf("query play history timeline: %w", err)
	}

	dailyMode := normPeriod == StatsPeriod7D || normPeriod == StatsPeriod30D
	bucketMap := make(map[string]*TimelineBucket)
	var minSeenTime time.Time

	for tsRows.Next() {
		var playedAt, durMS int64
		if err := tsRows.Scan(&playedAt, &durMS); err != nil {
			_ = tsRows.Close()
			return out, err
		}
		tm := time.Unix(playedAt, 0).UTC()
		if minSeenTime.IsZero() || tm.Before(minSeenTime) {
			minSeenTime = tm
		}

		h := tm.Hour()
		out.PeakHours[h].PlayCount++
		out.PeakHours[h].DurationMS += durMS

		var bKey, bLabel string
		if dailyMode {
			bKey = tm.Format("2006-01-02")
			bLabel = tm.Format("01/02")
		} else {
			bKey = tm.Format("2006-01")
			bLabel = tm.Format("Jan 06")
		}
		b, ok := bucketMap[bKey]
		if !ok {
			b = &TimelineBucket{BucketKey: bKey, Label: bLabel}
			bucketMap[bKey] = b
		}
		b.PlayCount++
		b.DurationMS += durMS
	}
	_ = tsRows.Close()
	if err := tsRows.Err(); err != nil {
		return out, err
	}

	var maxHourPlays int64
	for h := 0; h < 24; h++ {
		if out.PeakHours[h].PlayCount > maxHourPlays {
			maxHourPlays = out.PeakHours[h].PlayCount
			out.PeakHour = h
		}
	}

	out.TimelineBuckets = buildContiguousTimeline(normPeriod, now, minSeenTime, bucketMap)
	return out, nil
}

func buildContiguousTimeline(period string, now, minSeen time.Time, counts map[string]*TimelineBucket) []TimelineBucket {
	nowDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case StatsPeriod7D, StatsPeriod30D:
		days := 7
		if period == StatsPeriod30D {
			days = 30
		}
		out := make([]TimelineBucket, 0, days)
		start := nowDay.AddDate(0, 0, -(days - 1))
		for i := 0; i < days; i++ {
			d := start.AddDate(0, 0, i)
			key := d.Format("2006-01-02")
			lbl := d.Format("01/02")
			if b, ok := counts[key]; ok {
				out = append(out, *b)
			} else {
				out = append(out, TimelineBucket{BucketKey: key, Label: lbl})
			}
		}
		return out
	case StatsPeriodYear:
		out := make([]TimelineBucket, 0, int(now.Month()))
		for m := time.January; m <= now.Month(); m++ {
			d := time.Date(now.Year(), m, 1, 0, 0, 0, 0, time.UTC)
			key := d.Format("2006-01")
			lbl := d.Format("Jan")
			if b, ok := counts[key]; ok {
				bCopy := *b
				bCopy.Label = lbl
				out = append(out, bCopy)
			} else {
				out = append(out, TimelineBucket{BucketKey: key, Label: lbl})
			}
		}
		return out
	default: // StatsPeriodAll
		if minSeen.IsZero() {
			return []TimelineBucket{}
		}
		startMonth := time.Date(minSeen.Year(), minSeen.Month(), 1, 0, 0, 0, 0, time.UTC)
		endMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		// Cap to at most 36 months for clean rendering if history spans decades.
		if minStart := endMonth.AddDate(0, -35, 0); startMonth.Before(minStart) {
			startMonth = minStart
		}
		var out []TimelineBucket
		for cur := startMonth; !cur.After(endMonth); cur = cur.AddDate(0, 1, 0) {
			key := cur.Format("2006-01")
			lbl := cur.Format("Jan 06")
			if b, ok := counts[key]; ok {
				out = append(out, *b)
			} else {
				out = append(out, TimelineBucket{BucketKey: key, Label: lbl})
			}
		}
		return out
	}
}

func (s *LibraryStore) computeTopGenres(ctx context.Context, sinceUnix, untilUnix int64) ([]GenreStatItem, error) {
	rows, err := s.db.SQL().QueryContext(ctx,
		`SELECT artist_mbid, metadata_json, COUNT(1), COALESCE(SUM(duration_ms), 0)
		 FROM play_history
		 WHERE played_at_unix >= ? AND played_at_unix <= ?
		 GROUP BY artist_mbid, metadata_json`,
		sinceUnix, untilUnix,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type aggRow struct {
		artistMBID string
		metaJSON   string
		plays      int64
		durMS      int64
	}
	var pending []aggRow
	for rows.Next() {
		var r aggRow
		if err := rows.Scan(&r.artistMBID, &r.metaJSON, &r.plays, &r.durMS); err != nil {
			return nil, err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	artistGenreCache := make(map[string][]string)
	genreTotals := make(map[string]*GenreStatItem)

	for _, r := range pending {
		genres := extractGenresFromMetaJSON(r.metaJSON)
		if len(genres) == 0 && strings.TrimSpace(r.artistMBID) != "" {
			mbid := strings.TrimSpace(r.artistMBID)
			cached, ok := artistGenreCache[mbid]
			if !ok {
				cached = s.lookupCachedArtistGenres(ctx, mbid)
				artistGenreCache[mbid] = cached
			}
			genres = cached
		}
		seenForRow := make(map[string]struct{}, len(genres))
		for _, g := range genres {
			norm := strings.ToLower(strings.TrimSpace(g))
			if norm == "" {
				continue
			}
			if _, dup := seenForRow[norm]; dup {
				continue
			}
			seenForRow[norm] = struct{}{}
			item, exists := genreTotals[norm]
			if !exists {
				item = &GenreStatItem{Genre: strings.TrimSpace(g)}
				genreTotals[norm] = item
			}
			item.PlayCount += r.plays
			item.TotalDurationMS += r.durMS
		}
	}

	out := make([]GenreStatItem, 0, len(genreTotals))
	for _, item := range genreTotals {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PlayCount != out[j].PlayCount {
			return out[i].PlayCount > out[j].PlayCount
		}
		if out[i].TotalDurationMS != out[j].TotalDurationMS {
			return out[i].TotalDurationMS > out[j].TotalDurationMS
		}
		return strings.ToLower(out[i].Genre) < strings.ToLower(out[j].Genre)
	})
	if len(out) > 12 {
		out = out[:12]
	}
	return out, nil
}

func extractGenresFromMetaJSON(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	var doc struct {
		Genre  string   `json:"genre"`
		Genres []string `json:"genres"`
	}
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil
	}
	var out []string
	if g := strings.TrimSpace(doc.Genre); g != "" {
		out = append(out, g)
	}
	for _, g := range doc.Genres {
		if tg := strings.TrimSpace(g); tg != "" {
			out = append(out, tg)
		}
	}
	return out
}

func (s *LibraryStore) lookupCachedArtistGenres(ctx context.Context, artistMBID string) []string {
	var payload string
	err := s.db.SQL().QueryRowContext(ctx,
		`SELECT payload_json FROM metadata_cache WHERE cache_key = ? LIMIT 1`,
		"mb:artist:"+artistMBID,
	).Scan(&payload)
	if err != nil || strings.TrimSpace(payload) == "" {
		return nil
	}
	var mbDoc struct {
		Genres []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"genres"`
		Tags []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"tags"`
	}
	if err := json.Unmarshal([]byte(payload), &mbDoc); err == nil {
		var out []string
		for _, g := range mbDoc.Genres {
			if name := strings.TrimSpace(g.Name); name != "" {
				out = append(out, name)
			}
			if len(out) >= 4 {
				return out
			}
		}
		for _, tg := range mbDoc.Tags {
			if name := strings.TrimSpace(tg.Name); name != "" {
				out = append(out, name)
			}
			if len(out) >= 4 {
				return out
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return extractGenresFromMetaJSON(payload)
}
