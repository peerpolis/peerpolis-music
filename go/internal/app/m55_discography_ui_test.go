package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestM55DiscographyListClearAndTrackSourceCacheStatsClear(t *testing.T) {
	tmp := t.TempDir()
	r := NewRouter(Config{
		DataDir:   filepath.Join(tmp, "data"),
		ConfigDir: filepath.Join(tmp, "config"),
		CacheDir:  filepath.Join(tmp, "cache"),
		LogLevel:  "error",
	}, nil)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer r.Stop()
	ctx := context.Background()

	// Seed two discography batches: one completed, one downloading.
	_, err := r.discographyStore.SaveBatch(ctx, library.DiscographyBatch{
		InfoHash:      strings.Repeat("1", 40),
		ReleaseTitle:  "Finished Discography",
		ArtistName:    "Artist One",
		DownloadScope: library.DiscographyScopeFullDiscography,
		TotalClusters: 2,
		MappedAlbums:  2,
		MappedTracks:  18,
		Status:        "completed",
	}, []library.DiscographyAlbumLink{{
		AlbumMBID:     "alb-fin-1",
		AlbumKey:      library.CanonicalAlbumKey("alb-fin-1", "Artist One", "Debut"),
		AlbumTitle:    "Debut",
		ArtistName:    "Artist One",
		MatchedTracks: 9,
		TotalTracks:   9,
		State:         "completed",
	}})
	if err != nil {
		t.Fatalf("SaveBatch finished: %v", err)
	}
	activeBatch, err := r.discographyStore.SaveBatch(ctx, library.DiscographyBatch{
		InfoHash:      strings.Repeat("2", 40),
		ReleaseTitle:  "Active Discography",
		ArtistName:    "Artist Two",
		DownloadScope: library.DiscographyScopeFullDiscography,
		TotalClusters: 3,
		MappedAlbums:  3,
		MappedTracks:  24,
		Status:        "downloading",
	}, []library.DiscographyAlbumLink{{
		AlbumMBID:     "alb-act-1",
		AlbumKey:      library.CanonicalAlbumKey("alb-act-1", "Artist Two", "Live"),
		AlbumTitle:    "Live",
		ArtistName:    "Artist Two",
		MatchedTracks: 8,
		TotalTracks:   8,
		State:         "downloading",
	}})
	if err != nil {
		t.Fatalf("SaveBatch active: %v", err)
	}

	// 1. discography.list returns both batches + counts.
	listResp := callM38(t, r, "discography.list", map[string]any{})
	batches, _ := listResp["batches"].([]any)
	counts, _ := listResp["counts"].(map[string]any)
	if len(batches) != 2 || counts["downloading"] != float64(1) || counts["completed"] != float64(1) {
		t.Fatalf("unexpected discography.list: %+v", listResp)
	}

	// 2. discography.clearFinished deletes completed batch but preserves downloading batch.
	clrResp := callM38(t, r, "discography.clearFinished", map[string]any{})
	rem, _ := clrResp["batches"].([]any)
	if clrResp["deleted"] != float64(1) || len(rem) != 1 || rem[0].(map[string]any)["batch_id"] != activeBatch.BatchID {
		t.Fatalf("unexpected discography.clearFinished: %+v", clrResp)
	}

	// 3. Seed TrackSourceCache across YouTube + Archive, verify stats & selective clear.
	if err := r.trackSourceCache.UpsertBatch(ctx, []library.TrackSourceEntry{
		{
			TrackKey:       library.TrackSourceCanonicalKey("m55-yt", "Artist", "YT Track"),
			NormKey:        library.TrackSourceNormalizedKey("Artist", "YT Track"),
			SourceKind:     "youtube_music",
			SourceKey:      "yt:m55vid1",
			ProviderID:     "youtube_music",
			ProviderName:   "YouTube Music",
			YouTubeVideoID: "m55vid1",
			ExpiresAt:      time.Now().Add(24 * time.Hour).Unix(),
		},
		{
			TrackKey:          library.TrackSourceCanonicalKey("m55-ar", "Artist", "AR Track"),
			NormKey:           library.TrackSourceNormalizedKey("Artist", "AR Track"),
			SourceKind:        "archive",
			SourceKey:         "archive:item9:ar.flac",
			ProviderID:        "archive_org",
			ProviderName:      "Internet Archive",
			ArchiveIdentifier: "item9",
			ArchiveFileName:   "ar.flac",
			ExpiresAt:         time.Now().Add(24 * time.Hour).Unix(),
		},
	}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}

	stResp := callM38(t, r, "cache.trackSources.stats", map[string]any{})
	statsMap, _ := stResp["stats"].(map[string]any)
	byKind, _ := statsMap["by_source_kind"].(map[string]any)
	if statsMap["total_entries"] != float64(2) || byKind["youtube_music"] != float64(1) || byKind["archive"] != float64(1) {
		t.Fatalf("unexpected cache.trackSources.stats: %+v", stResp)
	}

	clrYt := callM38(t, r, "cache.trackSources.clear", map[string]any{"source_kind": "youtube_music"})
	afterYt := clrYt["stats"].(map[string]any)
	if clrYt["deleted"] != float64(1) || afterYt["total_entries"] != float64(1) {
		t.Fatalf("unexpected selective youtube clear: %+v", clrYt)
	}

	clrAll := callM38(t, r, "cache.trackSources.clear", map[string]any{})
	afterAll := clrAll["stats"].(map[string]any)
	if clrAll["deleted"] != float64(1) || afterAll["total_entries"] != float64(0) {
		t.Fatalf("unexpected full clear: %+v", clrAll)
	}
}
