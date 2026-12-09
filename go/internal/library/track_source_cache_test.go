package library

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTestTrackSourceCache(t *testing.T, start time.Time) (*TrackSourceCache, *time.Time, func()) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "music.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	now := start
	cache := NewTrackSourceCache(db).WithClock(func() time.Time { return now })
	return cache, &now, func() { _ = db.Close() }
}

func TestTrackSourceCacheUpsertLookupRedactionAndTTL(t *testing.T) {
	start := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cache, now, cleanup := openTestTrackSourceCache(t, start)
	defer cleanup()
	ctx := context.Background()

	err := cache.UpsertBatch(ctx, []TrackSourceEntry{
		{
			TrackKey:             TrackSourceCanonicalKey("mbid-track-1", "M83", "Midnight City"),
			NormKey:              TrackSourceNormalizedKey("M83", "Midnight City"),
			RecordingMBID:        "mbid-track-1",
			AlbumMBID:            "mbid-album-1",
			SourceKind:           "youtube_music",
			SourceKey:            "yt:ATVOffic001",
			ProviderID:           "youtube_music",
			ProviderKind:         "youtube_music",
			ProviderName:         "YouTube Music",
			Delivery:             "youtube_music",
			YouTubeVideoID:       "ATVOffic001",
			YouTubeAlbumID:       "MPREb_HurryUp123",
			YouTubeVideoType:     "atv",
			YouTubeOfficialAlbum: true,
			ReleaseTitle:         "https://secret-signed.example/stream?token=leaked", // must be redacted
			Score:                98,
		},
		{
			TrackKey:         TrackSourceCanonicalKey("mbid-track-1", "M83", "Midnight City"),
			NormKey:          TrackSourceNormalizedKey("M83", "Midnight City"),
			RecordingMBID:    "mbid-track-1",
			SourceKind:       "debrid_cached",
			SourceKey:        "debrid:rd1:deadbeef:0",
			ProviderID:       "rd1",
			ProviderKind:     "debrid",
			ProviderName:     "RealDebrid",
			Delivery:         "debrid",
			DebridProviderID: "rd1",
			InfoHash:         "DEADBEEF",
			FileIndex:        0,
			Codec:            "FLAC",
			Score:            99,
		},
	})
	if err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}

	// 1. Lookup by MBID returns both sorted by score, with secret URL redacted.
	got, err := cache.LookupTrack(ctx, "mbid-track-1", "", "")
	if err != nil {
		t.Fatalf("LookupTrack(mbid): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(got), got)
	}
	for _, e := range got {
		if e.SourceKind == "youtube_music" {
			if e.ReleaseTitle != "" {
				t.Fatalf("expected secret URL redacted from ReleaseTitle, got %q", e.ReleaseTitle)
			}
			if e.YouTubeVideoType != "atv" || !e.YouTubeOfficialAlbum {
				t.Fatalf("unexpected YouTube M24 flags persisted: %+v", e)
			}
		}
	}

	// 2. Lookup by normalized (artist, title) without MBID still hits!
	gotNorm, err := cache.LookupTrack(ctx, "", "M83", "Midnight City")
	if err != nil {
		t.Fatalf("LookupTrack(norm): %v", err)
	}
	if len(gotNorm) != 2 {
		t.Fatalf("expected normalized fallback hit with 2 entries, got %d", len(gotNorm))
	}

	// 3. Advance clock past Debrid 6h TTL (7h), before YouTube 14d TTL -> only YouTube survives!
	*now = now.Add(7 * time.Hour)
	gotAfter7h, err := cache.LookupTrack(ctx, "mbid-track-1", "M83", "Midnight City")
	if err != nil {
		t.Fatalf("LookupTrack after 7h: %v", err)
	}
	if len(gotAfter7h) != 1 || gotAfter7h[0].SourceKind != "youtube_music" {
		t.Fatalf("expected Debrid expired after 7h leaving youtube_music, got %+v", gotAfter7h)
	}

	// 4. Advance clock past 14d YouTube TTL -> cache empty.
	*now = start.Add(15 * 24 * time.Hour)
	gotAfter15d, err := cache.LookupTrack(ctx, "mbid-track-1", "M83", "Midnight City")
	if err != nil {
		t.Fatalf("LookupTrack after 15d: %v", err)
	}
	if len(gotAfter15d) != 0 {
		t.Fatalf("expected all entries expired after 15d, got %+v", gotAfter15d)
	}
}

func TestTrackSourceCacheFailureEvictionAndRecovery(t *testing.T) {
	start := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cache, _, cleanup := openTestTrackSourceCache(t, start)
	defer cleanup()
	ctx := context.Background()

	tk := TrackSourceCanonicalKey("rec-9", "Daft Punk", "One More Time")
	if err := cache.UpsertBatch(ctx, []TrackSourceEntry{
		{
			TrackKey:       tk,
			NormKey:        TrackSourceNormalizedKey("Daft Punk", "One More Time"),
			RecordingMBID:  "rec-9",
			SourceKind:     "youtube_music",
			SourceKey:      "yt:DaftTrack01",
			YouTubeVideoID: "DaftTrack01",
			Score:          95,
		},
	}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}

	// First non-immediate failure increments fail_count to 1 (still usable).
	if err := cache.MarkFailed(ctx, tk, "yt:DaftTrack01", false); err != nil {
		t.Fatalf("MarkFailed 1: %v", err)
	}
	entries, err := cache.LookupTrack(ctx, "rec-9", "Daft Punk", "One More Time")
	if err != nil || len(entries) != 1 || entries[0].FailCount != 1 {
		t.Fatalf("expected fail_count=1 still returned, got len=%d entries=%+v err=%v", len(entries), entries, err)
	}

	// Success resets fail_count to 0.
	if err := cache.MarkSucceeded(ctx, tk, "yt:DaftTrack01"); err != nil {
		t.Fatalf("MarkSucceeded: %v", err)
	}
	entries, err = cache.LookupTrack(ctx, "rec-9", "Daft Punk", "One More Time")
	if err != nil || len(entries) != 1 || entries[0].FailCount != 0 {
		t.Fatalf("expected fail_count reset to 0, got %+v err=%v", entries, err)
	}

	// Immediate eviction deletes right away.
	if err := cache.MarkFailed(ctx, tk, "yt:DaftTrack01", true); err != nil {
		t.Fatalf("MarkFailed immediate: %v", err)
	}
	entries, err = cache.LookupTrack(ctx, "rec-9", "Daft Punk", "One More Time")
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected evicted after immediate failure, got %+v err=%v", entries, err)
	}
}

func TestTrackSourceCacheStatsAndInvalidateByFilter(t *testing.T) {
	start := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	cache, _, cleanup := openTestTrackSourceCache(t, start)
	defer cleanup()
	ctx := context.Background()

	if err := cache.UpsertBatch(ctx, []TrackSourceEntry{
		{
			TrackKey:       TrackSourceCanonicalKey("r1", "Artist", "One"),
			NormKey:        TrackSourceNormalizedKey("Artist", "One"),
			SourceKind:     "youtube_music",
			SourceKey:      "yt:vid1",
			ProviderID:     "youtube_music",
			ProviderName:   "YouTube Music",
			YouTubeVideoID: "vid1",
		},
		{
			TrackKey:          TrackSourceCanonicalKey("r2", "Artist", "Two"),
			NormKey:           TrackSourceNormalizedKey("Artist", "Two"),
			SourceKind:        "archive",
			SourceKey:         "archive:item1:two.flac",
			ProviderID:        "archive_org",
			ProviderName:      "Internet Archive",
			ArchiveIdentifier: "item1",
			ArchiveFileName:   "two.flac",
		},
	}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}

	st, err := cache.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.TotalEntries != 2 || st.BySourceKind["youtube_music"] != 1 || st.BySourceKind["archive"] != 1 || len(st.ByProvider) != 2 {
		t.Fatalf("unexpected stats: %+v", st)
	}

	deleted, err := cache.InvalidateByFilter(ctx, "youtube_music", "")
	if err != nil || deleted != 1 {
		t.Fatalf("InvalidateByFilter youtube_music deleted=%d err=%v", deleted, err)
	}
	st2, err := cache.Stats(ctx)
	if err != nil || st2.TotalEntries != 1 || st2.BySourceKind["archive"] != 1 {
		t.Fatalf("unexpected stats after clear: %+v err=%v", st2, err)
	}
}
