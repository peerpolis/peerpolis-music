package library

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func openTestLibraryStore(t *testing.T, start time.Time) (*LibraryStore, func()) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "music.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	now := start
	store := NewLibraryStore(db).WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})
	return store, func() { _ = db.Close() }
}

func TestListRecentAlbumsNilAndEmpty(t *testing.T) {
	t.Parallel()

	var nilStore *LibraryStore
	got, err := nilStore.ListRecentAlbums(context.Background(), 12)
	if err != nil {
		t.Fatalf("nil store returned error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", got)
	}

	store, cleanup := openTestLibraryStore(t, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	defer cleanup()

	got, err = store.ListRecentAlbums(context.Background(), 0)
	if err != nil {
		t.Fatalf("empty db returned error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty slice on empty db, got %#v", got)
	}
}

func TestListRecentAlbumsDeduplicationAndOrdering(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, cleanup := openTestLibraryStore(t, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	defer cleanup()

	// 5 tracks from Album A
	for i := 1; i <= 5; i++ {
		if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
			LibraryTrack: LibraryTrack{
				RecordingMBID: fmt.Sprintf("rec-a-%d", i),
				Title:         fmt.Sprintf("A Track %d", i),
				ArtistMBID:    "art-a",
				ArtistName:    "Artist A",
				AlbumMBID:     "rg-a",
				AlbumTitle:    "Album A",
			},
		}); err != nil {
			t.Fatalf("record A track %d: %v", i, err)
		}
	}

	// 3 tracks from Album B
	var newestB PlayHistoryEntry
	for i := 1; i <= 3; i++ {
		var err error
		newestB, err = store.RecordPlay(ctx, PlayHistoryEntry{
			LibraryTrack: LibraryTrack{
				RecordingMBID: fmt.Sprintf("rec-b-%d", i),
				Title:         fmt.Sprintf("B Track %d", i),
				ArtistMBID:    "art-b",
				ArtistName:    "Artist B",
				AlbumMBID:     "rg-b",
				AlbumTitle:    "Album B",
			},
		})
		if err != nil {
			t.Fatalf("record B track %d: %v", i, err)
		}
	}

	// 1 more track from Album A (makes Album A newest again)
	newestA, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-a-6",
			Title:         "A Encore",
			ArtistMBID:    "art-a",
			ArtistName:    "Artist A",
			AlbumMBID:     "rg-a",
			AlbumTitle:    "Album A",
		},
	})
	if err != nil {
		t.Fatalf("record A encore: %v", err)
	}

	albums, err := store.ListRecentAlbums(ctx, 12)
	if err != nil {
		t.Fatalf("ListRecentAlbums: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected 2 albums, got %d (%+v)", len(albums), albums)
	}
	if albums[0].AlbumKey != "rg-a" || albums[0].Title != "Album A" ||
		albums[0].PlayedAtUnix != newestA.PlayedAtUnix || albums[0].LastTrackTitle != "A Encore" {
		t.Fatalf("unexpected first album: %+v (newestA=%+v)", albums[0], newestA)
	}
	if albums[1].AlbumKey != "rg-b" || albums[1].Title != "Album B" ||
		albums[1].PlayedAtUnix != newestB.PlayedAtUnix || albums[1].LastTrackTitle != "B Track 3" {
		t.Fatalf("unexpected second album: %+v (newestB=%+v)", albums[1], newestB)
	}
}

func TestListRecentAlbumsPaginationAcrossBatches(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, cleanup := openTestLibraryStore(t, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	defer cleanup()

	// Play Album Y oldest, then 120 tracks of Album X so batchSize=100 (limit=5)
	// must fetch across multiple batches to discover Album Y.
	if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-y-1",
			Title:         "Y Track",
			ArtistName:    "Artist Y",
			AlbumMBID:     "rg-y",
			AlbumTitle:    "Album Y",
		},
	}); err != nil {
		t.Fatalf("record Y: %v", err)
	}

	for i := 1; i <= 120; i++ {
		if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
			LibraryTrack: LibraryTrack{
				RecordingMBID: fmt.Sprintf("rec-x-%d", i),
				Title:         fmt.Sprintf("X Track %d", i),
				ArtistName:    "Artist X",
				AlbumMBID:     "rg-x",
				AlbumTitle:    "Album X",
			},
		}); err != nil {
			t.Fatalf("record X %d: %v", i, err)
		}
	}

	albums, err := store.ListRecentAlbums(ctx, 5)
	if err != nil {
		t.Fatalf("ListRecentAlbums: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected [Album X, Album Y] (len 2), got %d (%+v)", len(albums), albums)
	}
	if albums[0].Title != "Album X" || albums[1].Title != "Album Y" {
		t.Fatalf("unexpected album order: %+v", albums)
	}
}

func TestListRecentAlbumsCoalescesMixedMBIDAndCoverMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, cleanup := openTestLibraryStore(t, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	defer cleanup()

	// Case 1: older play has MBID, artist MBID, cover path, swarm info; newest has empty album_mbid.
	if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-1a",
			Title:         "Track 1 Old",
			ArtistMBID:    "art-1",
			ArtistName:    "Daft Punk",
			AlbumMBID:     "rg-1",
			AlbumTitle:    "Discovery",
			CoverPath:     "/tmp/discovery.jpg",
		},
		SourceGroupID:   "grp-1",
		SwarmVisibility: "PUBLIC_OPEN",
	}); err != nil {
		t.Fatalf("record case 1 old: %v", err)
	}
	newest1, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-1b",
			Title:         "Track 1 New",
			ArtistName:    "daft punk",
			AlbumMBID:     "",
			AlbumTitle:    "discovery",
		},
	})
	if err != nil {
		t.Fatalf("record case 1 new: %v", err)
	}

	// Case 2: older play has empty album_mbid + cover_path; newest has album_mbid="rg-2" without cover_path.
	if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-2a",
			Title:         "Track 2 Old",
			ArtistMBID:    "art-2",
			ArtistName:    "Justice",
			AlbumMBID:     "",
			AlbumTitle:    "Cross",
			CoverPath:     "/tmp/cross.jpg",
		},
	}); err != nil {
		t.Fatalf("record case 2 old: %v", err)
	}
	newest2, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-2b",
			Title:         "Track 2 New",
			ArtistName:    "Justice",
			AlbumMBID:     "rg-2",
			AlbumTitle:    "Cross",
		},
	})
	if err != nil {
		t.Fatalf("record case 2 new: %v", err)
	}

	albums, err := store.ListRecentAlbums(ctx, 10)
	if err != nil {
		t.Fatalf("ListRecentAlbums: %v", err)
	}
	if len(albums) != 2 {
		t.Fatalf("expected 2 coalesced albums, got %d (%+v)", len(albums), albums)
	}

	// newest2 was played after newest1.
	a2 := albums[0]
	if a2.AlbumMBID != "rg-2" || a2.AlbumKey != "rg-2" || a2.CoverPath != "/tmp/cross.jpg" ||
		a2.ArtistMBID != "art-2" || a2.PlayedAtUnix != newest2.PlayedAtUnix || a2.LastTrackTitle != "Track 2 New" {
		t.Fatalf("unexpected coalesced album 2: %+v", a2)
	}

	a1 := albums[1]
	if a1.AlbumMBID != "rg-1" || a1.ReleaseGroupMBID != "rg-1" || a1.AlbumKey != "rg-1" ||
		a1.CoverPath != "/tmp/discovery.jpg" || a1.ArtistMBID != "art-1" ||
		a1.SourceGroupID != "grp-1" || a1.SwarmVisibility != "PUBLIC_OPEN" ||
		a1.PlayedAtUnix != newest1.PlayedAtUnix || a1.LastTrackTitle != "Track 1 New" {
		t.Fatalf("unexpected coalesced album 1: %+v", a1)
	}
}

func TestListRecentAlbumsOmitsTracksWithoutAlbumAndPreservesListPlayHistory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, cleanup := openTestLibraryStore(t, time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC))
	defer cleanup()

	if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-no-album",
			Title:         "Loose Single",
			ArtistName:    "Solo Artist",
		},
	}); err != nil {
		t.Fatalf("record loose single: %v", err)
	}
	if _, err := store.RecordPlay(ctx, PlayHistoryEntry{
		LibraryTrack: LibraryTrack{
			RecordingMBID: "rec-with-album",
			Title:         "Album Cut",
			ArtistName:    "Band",
			AlbumMBID:     "rg-band",
			AlbumTitle:    "LP1",
		},
	}); err != nil {
		t.Fatalf("record album cut: %v", err)
	}

	albums, err := store.ListRecentAlbums(ctx, 12)
	if err != nil {
		t.Fatalf("ListRecentAlbums: %v", err)
	}
	if len(albums) != 1 || albums[0].AlbumKey != "rg-band" {
		t.Fatalf("expected only rg-band, got %+v", albums)
	}

	// ListPlayHistory must remain completely unchanged and still return both tracks.
	hist, err := store.ListPlayHistory(ctx, 10, true)
	if err != nil {
		t.Fatalf("ListPlayHistory: %v", err)
	}
	if len(hist) != 2 || hist[0].RecordingMBID != "rec-with-album" || hist[1].RecordingMBID != "rec-no-album" {
		t.Fatalf("unexpected ListPlayHistory result: %+v", hist)
	}
}
