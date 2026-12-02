package library

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestComputeListeningStatsPeriodsAndGenres(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	cache := NewMetadataCache(db)
	store := NewLibraryStore(db)

	fixedNow := time.Date(2026, time.June, 15, 22, 30, 0, 0, time.UTC)
	store.now = func() time.Time { return fixedNow }

	// Seed cached artist genres in metadata_cache (`mb:artist:<mbid>`).
	artistMetaA, _ := json.Marshal(map[string]any{
		"mbid":   "art-daft",
		"name":   "Daft Punk",
		"genres": []string{"Electronic", "French House"},
	})
	artistMetaB, _ := json.Marshal(map[string]any{
		"mbid":   "art-air",
		"name":   "Air",
		"genres": []string{"Downtempo", "Electronic"},
	})
	if err := cache.Set(ctx, CacheEntry{
		Key:         "mb:artist:art-daft",
		Provider:    "musicbrainz",
		EntityType:  "artist",
		PayloadJSON: string(artistMetaA),
	}, 24*time.Hour); err != nil {
		t.Fatalf("cache.Set art-daft: %v", err)
	}
	if err := cache.Set(ctx, CacheEntry{
		Key:         "mb:artist:art-air",
		Provider:    "musicbrainz",
		EntityType:  "artist",
		PayloadJSON: string(artistMetaB),
	}, 24*time.Hour); err != nil {
		t.Fatalf("cache.Set art-air: %v", err)
	}

	insertPlay := func(playedAt time.Time, recMBID, title, artMBID, artName, albMBID, albTitle string, durMS int64) {
		t.Helper()
		key := CanonicalTrackKey(recMBID, artName, title)
		_, err := db.SQL().ExecContext(ctx, `
			INSERT INTO play_history (
				track_key, recording_mbid, title, artist_mbid, artist_name,
				album_mbid, album_title, duration_ms, cover_path,
				source_group_id, swarm_visibility, metadata_json, played_at_unix
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', '', '', '{}', ?)`,
			key, recMBID, title, artMBID, artName, albMBID, albTitle, durMS, playedAt.Unix(),
		)
		if err != nil {
			t.Fatalf("insert play_history: %v", err)
		}
	}

	// Within last 7 days (hour 21 UTC x3, hour 14 UTC x1)
	insertPlay(time.Date(2026, time.June, 14, 21, 10, 0, 0, time.UTC), "rec-1", "One More Time", "art-daft", "Daft Punk", "alb-disc", "Discovery", 320_000)
	insertPlay(time.Date(2026, time.June, 14, 21, 20, 0, 0, time.UTC), "rec-1", "One More Time", "art-daft", "Daft Punk", "alb-disc", "Discovery", 320_000)
	insertPlay(time.Date(2026, time.June, 15, 21, 5, 0, 0, time.UTC), "rec-2", "Aerodynamic", "art-daft", "Daft Punk", "alb-disc", "Discovery", 210_000)
	insertPlay(time.Date(2026, time.June, 13, 14, 0, 0, 0, time.UTC), "rec-3", "La Femme d'Argent", "art-air", "Air", "alb-moon", "Moon Safari", 430_000)

	// 20 days ago (inside 30d, outside 7d)
	insertPlay(time.Date(2026, time.May, 26, 21, 15, 0, 0, time.UTC), "rec-3", "La Femme d'Argent", "art-air", "Air", "alb-moon", "Moon Safari", 430_000)

	// Earlier this year (inside year, outside 30d)
	insertPlay(time.Date(2026, time.February, 10, 9, 0, 0, 0, time.UTC), "rec-4", "Genesis", "art-justice", "Justice", "alb-cross", "Cross", 234_000)

	// Previous year (only in all)
	insertPlay(time.Date(2024, time.November, 3, 18, 0, 0, 0, time.UTC), "rec-5", "Roygbiv", "art-boc", "Boards of Canada", "alb-mhtrtc", "Music Has the Right to Children", 151_000)

	// 1. Period: 7d -> 4 plays
	s7, err := store.ComputeListeningStats(ctx, StatsPeriod7D)
	if err != nil {
		t.Fatalf("ComputeListeningStats 7d: %v", err)
	}
	if s7.TotalPlays != 4 {
		t.Fatalf("7d expected 4 plays, got %d", s7.TotalPlays)
	}
	if s7.TotalDurationMS != 320_000+320_000+210_000+430_000 {
		t.Fatalf("7d unexpected duration: %d", s7.TotalDurationMS)
	}
	if s7.UniqueArtists != 2 || s7.UniqueAlbums != 2 || s7.UniqueTracks != 3 {
		t.Fatalf("7d unique counts wrong: artists=%d albums=%d tracks=%d", s7.UniqueArtists, s7.UniqueAlbums, s7.UniqueTracks)
	}
	if s7.PeakHour != 21 {
		t.Fatalf("7d expected peak_hour=21, got %d", s7.PeakHour)
	}
	if len(s7.PeakHours) != 24 {
		t.Fatalf("expected 24 hour buckets, got %d", len(s7.PeakHours))
	}
	if len(s7.TimelineBuckets) != 7 {
		t.Fatalf("expected 7 daily timeline buckets for 7d, got %d", len(s7.TimelineBuckets))
	}
	if len(s7.TopArtists) == 0 || s7.TopArtists[0].ArtistName != "Daft Punk" || s7.TopArtists[0].PlayCount != 3 {
		t.Fatalf("unexpected 7d top artists: %+v", s7.TopArtists)
	}
	if len(s7.TopAlbums) == 0 || s7.TopAlbums[0].AlbumTitle != "Discovery" || s7.TopAlbums[0].PlayCount != 3 {
		t.Fatalf("unexpected 7d top albums: %+v", s7.TopAlbums)
	}
	if len(s7.TopTracks) == 0 || s7.TopTracks[0].Title != "One More Time" || s7.TopTracks[0].PlayCount != 2 {
		t.Fatalf("unexpected 7d top tracks: %+v", s7.TopTracks)
	}
	if len(s7.TopGenres) == 0 || s7.TopGenres[0].Genre != "Electronic" || s7.TopGenres[0].PlayCount != 4 {
		t.Fatalf("unexpected 7d top genres (expected Electronic=4): %+v", s7.TopGenres)
	}

	// 2. Period: 30d -> 5 plays
	s30, err := store.ComputeListeningStats(ctx, StatsPeriod30D)
	if err != nil {
		t.Fatalf("ComputeListeningStats 30d: %v", err)
	}
	if s30.TotalPlays != 5 || len(s30.TimelineBuckets) != 30 {
		t.Fatalf("30d unexpected plays=%d buckets=%d", s30.TotalPlays, len(s30.TimelineBuckets))
	}

	// 3. Period: year -> 6 plays, monthly buckets Jan..Jun
	sYear, err := store.ComputeListeningStats(ctx, StatsPeriodYear)
	if err != nil {
		t.Fatalf("ComputeListeningStats year: %v", err)
	}
	if sYear.TotalPlays != 6 || sYear.UniqueArtists != 3 {
		t.Fatalf("year unexpected plays=%d artists=%d", sYear.TotalPlays, sYear.UniqueArtists)
	}
	if len(sYear.TimelineBuckets) != 6 {
		t.Fatalf("year expected 6 monthly buckets (Jan..Jun 2026), got %d", len(sYear.TimelineBuckets))
	}

	// 4. Period: all -> 7 plays, 4 artists
	sAll, err := store.ComputeListeningStats(ctx, StatsPeriodAll)
	if err != nil {
		t.Fatalf("ComputeListeningStats all: %v", err)
	}
	if sAll.TotalPlays != 7 || sAll.UniqueArtists != 4 {
		t.Fatalf("all unexpected plays=%d artists=%d", sAll.TotalPlays, sAll.UniqueArtists)
	}
}
