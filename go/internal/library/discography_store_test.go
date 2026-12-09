package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiscographyStoreSaveGetUpdateAndScopeNormalize(t *testing.T) {
	if got := NormalizeDiscographyScope(""); got != DiscographyScopeCurrentAlbum {
		t.Fatalf("empty scope = %q, want %q", got, DiscographyScopeCurrentAlbum)
	}
	if got := NormalizeDiscographyScope("current_album"); got != DiscographyScopeCurrentAlbum {
		t.Fatalf("current_album = %q", got)
	}
	if got := NormalizeDiscographyScope("FULL_DISCOGRAPHY"); got != DiscographyScopeFullDiscography {
		t.Fatalf("FULL_DISCOGRAPHY = %q", got)
	}

	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	store := NewDiscographyStore(db).WithClock(func() time.Time { return now })

	saved, err := store.SaveBatch(ctx, DiscographyBatch{
		InfoHash:      "ABCDEF0123456789ABCDEF0123456789ABCDEF01",
		SourceKey:     "external:hash:abcdef0123456789abcdef0123456789abcdef01",
		ReleaseTitle:  "Artist - Complete Discography",
		ArtistMBID:    "artist-mbid-1",
		ArtistName:    "Test Artist",
		DownloadScope: DiscographyScopeFullDiscography,
		TotalClusters: 5,
		MappedAlbums:  2,
		MappedTracks:  18,
		Status:        "downloading",
	}, []DiscographyAlbumLink{
		{
			AlbumMBID:     "alb-mbid-1",
			AlbumKey:      CanonicalAlbumKey("alb-mbid-1", "Test Artist", "Debut"),
			AlbumTitle:    "Debut",
			ArtistMBID:    "artist-mbid-1",
			ArtistName:    "Test Artist",
			MatchedFolder: "Discog/1999 - Debut",
			MatchedTracks: 9,
			TotalTracks:   9,
			State:         "queued",
		},
		{
			AlbumMBID:     "alb-mbid-2",
			AlbumKey:      CanonicalAlbumKey("alb-mbid-2", "Test Artist", "Second"),
			AlbumTitle:    "Second",
			ArtistMBID:    "artist-mbid-1",
			ArtistName:    "Test Artist",
			MatchedFolder: "Discog/2001 - Second",
			MatchedTracks: 9,
			TotalTracks:   10,
			State:         "queued",
		},
	})
	if err != nil {
		t.Fatalf("SaveBatch: %v", err)
	}
	if saved.BatchID == "" || saved.InfoHash != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Fatalf("unexpected saved batch: %+v", saved)
	}

	if err := store.UpdateAlbumLinkState(ctx, saved.BatchID, CanonicalAlbumKey("alb-mbid-1", "Test Artist", "Debut"), "dl-001", "completed"); err != nil {
		t.Fatalf("UpdateAlbumLinkState: %v", err)
	}
	if err := store.UpdateBatchStatus(ctx, saved.BatchID, "completed"); err != nil {
		t.Fatalf("UpdateBatchStatus: %v", err)
	}

	gotBatch, gotLinks, err := store.GetBatch(ctx, saved.BatchID)
	if err != nil {
		t.Fatalf("GetBatch: %v", err)
	}
	if gotBatch.Status != "completed" || len(gotLinks) != 2 {
		t.Fatalf("gotBatch=%+v len(links)=%d", gotBatch, len(gotLinks))
	}
	if gotLinks[0].DownloadID != "dl-001" || gotLinks[0].State != "completed" {
		t.Fatalf("expected updated link 0 state=completed dl-001, got %+v", gotLinks[0])
	}

	byHash, err := store.ListBatchesByInfoHash(ctx, "ABCDEF0123456789ABCDEF0123456789ABCDEF01", 5)
	if err != nil || len(byHash) != 1 {
		t.Fatalf("ListBatchesByInfoHash err=%v len=%d", err, len(byHash))
	}

	// ListBatches and DeleteFinishedBatches preserve active 'downloading' batches while cleaning finished ones.
	_, err = store.SaveBatch(ctx, DiscographyBatch{
		InfoHash:      strings.Repeat("e", 40),
		ReleaseTitle:  "Active Discography",
		ArtistName:    "Active Artist",
		DownloadScope: DiscographyScopeFullDiscography,
		Status:        "downloading",
	}, []DiscographyAlbumLink{{
		AlbumTitle: "Active Album",
		ArtistName: "Active Artist",
		AlbumKey:   CanonicalAlbumKey("", "Active Artist", "Active Album"),
		State:      "downloading",
	}})
	if err != nil {
		t.Fatalf("SaveBatch active: %v", err)
	}
	allBatches, err := store.ListBatches(ctx, "", 20)
	if err != nil || len(allBatches) != 2 {
		t.Fatalf("ListBatches expected 2, err=%v got=%d", err, len(allBatches))
	}
	deleted, err := store.DeleteFinishedBatches(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteFinishedBatches expected 1, got deleted=%d err=%v", deleted, err)
	}
	rem, err := store.ListBatches(ctx, "", 20)
	if err != nil || len(rem) != 1 || rem[0].Status != "downloading" {
		t.Fatalf("expected active downloading batch preserved, got=%+v err=%v", rem, err)
	}
}
