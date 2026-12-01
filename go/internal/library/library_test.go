package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSequentialMigrationOnExistingM1DBAndLibraryCRUD(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "music.db")

	// Simulate an existing Milestone 1 DB containing only 001_metadata_cache.sql + cached row.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	m1SQL, err := migrationsFS.ReadFile("migrations/001_metadata_cache.sql")
	if err != nil {
		t.Fatalf("read 001 migration: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at_unix INTEGER NOT NULL);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, string(m1SQL)); err != nil {
		t.Fatalf("exec 001 migration: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at_unix) VALUES ('001_metadata_cache.sql', 1700000000);`); err != nil {
		t.Fatalf("record 001 migration: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, fetched_at_unix, expires_at_unix) VALUES ('mb:artist:1', 'musicbrainz', 'artist', '{}', 1700000000, 0);`); err != nil {
		t.Fatalf("seed M1 cache row: %v", err)
	}
	_ = rawDB.Close()

	// Re-open with library.Open -> must seamlessly apply 002_user_library.sql while preserving M1 data.
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	defer db.Close()

	cache := NewMetadataCache(db)
	if _, found, err := cache.Get(ctx, "mb:artist:1"); err != nil || !found {
		t.Fatalf("expected M1 cache row preserved after M2 migration, found=%v err=%v", found, err)
	}

	now := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	store := NewLibraryStore(db).WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	// 1. Liked Songs toggle, filter, check by MBID and non-MBID track key.
	t1 := LibraryTrack{
		RecordingMBID: "rec-1",
		Title:         "One More Time",
		ArtistMBID:    "art-1",
		ArtistName:    "Daft Punk",
		AlbumMBID:     "rg-1",
		AlbumTitle:    "Discovery",
		DurationMS:    320000,
	}
	t2 := LibraryTrack{
		Title:      "Unreleased Demo",
		ArtistName: "Local Indie",
		DurationMS: 185000,
	}

	liked, key1, err := store.ToggleLikedSong(ctx, t1)
	if err != nil || !liked || key1 != "rec-1" {
		t.Fatalf("ToggleLikedSong t1: liked=%v key=%q err=%v", liked, key1, err)
	}
	liked, key2, err := store.ToggleLikedSong(ctx, t2)
	if err != nil || !liked || !strings.HasPrefix(key2, "track:") {
		t.Fatalf("ToggleLikedSong t2: liked=%v key=%q err=%v", liked, key2, err)
	}

	if ok, err := store.IsTrackLiked(ctx, "rec-1"); err != nil || !ok {
		t.Fatalf("expected rec-1 liked, ok=%v err=%v", ok, err)
	}
	if ok, err := store.IsTrackLiked(ctx, key2); err != nil || !ok {
		t.Fatalf("expected non-MBID track liked, ok=%v err=%v", ok, err)
	}

	filtered, err := store.ListLikedSongs(ctx, "indie", 50, 0)
	if err != nil || len(filtered) != 1 || filtered[0].Title != "Unreleased Demo" {
		t.Fatalf("ListLikedSongs filter unexpected: %+v err=%v", filtered, err)
	}

	// Clearing metadata cache MUST NOT affect liked songs.
	if _, err := cache.Clear(ctx, ""); err != nil {
		t.Fatalf("cache.Clear: %v", err)
	}
	allLiked, err := store.ListLikedSongs(ctx, "", 50, 0)
	if err != nil || len(allLiked) != 2 {
		t.Fatalf("expected 2 liked songs preserved after cache.Clear, got %d err=%v", len(allLiked), err)
	}

	// Toggle off t1.
	liked, _, err = store.ToggleLikedSong(ctx, t1)
	if err != nil || liked {
		t.Fatalf("expected t1 unliked, liked=%v err=%v", liked, err)
	}

	// 2. Playlists CRUD + Add/Remove/Reorder + M3U/JSON Export.
	pl, err := store.CreatePlaylist(ctx, "Late Night FLAC", "Lossless chill")
	if err != nil || pl.ID == "" || pl.Name != "Late Night FLAC" {
		t.Fatalf("CreatePlaylist failed: %+v err=%v", pl, err)
	}
	pl, err = store.RenamePlaylist(ctx, pl.ID, "Midnight Vinyl", "Updated desc")
	if err != nil || pl.Name != "Midnight Vinyl" || pl.Description != "Updated desc" {
		t.Fatalf("RenamePlaylist failed: %+v err=%v", pl, err)
	}

	t3 := LibraryTrack{RecordingMBID: "rec-3", Title: "Aerodynamic", ArtistName: "Daft Punk", DurationMS: 212000}
	pt1, err := store.AddTrackToPlaylist(ctx, pl.ID, t1)
	if err != nil || pt1.Position != 0 {
		t.Fatalf("AddTrackToPlaylist 1: %+v err=%v", pt1, err)
	}
	pt2, err := store.AddTrackToPlaylist(ctx, pl.ID, t2)
	if err != nil || pt2.Position != 1 {
		t.Fatalf("AddTrackToPlaylist 2: %+v err=%v", pt2, err)
	}
	pt3, err := store.AddTrackToPlaylist(ctx, pl.ID, t3)
	if err != nil || pt3.Position != 2 {
		t.Fatalf("AddTrackToPlaylist 3: %+v err=%v", pt3, err)
	}

	// Move index 2 ("Aerodynamic") to index 0.
	reordered, err := store.ReorderPlaylistTrack(ctx, pl.ID, 2, 0)
	if err != nil || len(reordered) != 3 {
		t.Fatalf("ReorderPlaylistTrack failed: %+v err=%v", reordered, err)
	}
	if reordered[0].Title != "Aerodynamic" || reordered[1].Title != "One More Time" || reordered[2].Title != "Unreleased Demo" {
		t.Fatalf("unexpected reorder sequence: %+v", reordered)
	}

	// Remove middle track ("One More Time") and verify contiguous positions 0, 1.
	afterRemove, err := store.RemoveTrackFromPlaylist(ctx, pl.ID, reordered[1].EntryID, -1)
	if err != nil || len(afterRemove) != 2 || afterRemove[0].Position != 0 || afterRemove[1].Position != 1 {
		t.Fatalf("RemoveTrackFromPlaylist unexpected: %+v err=%v", afterRemove, err)
	}

	// Export M3U & JSON.
	m3uExp, err := store.ExportPlaylist(ctx, pl.ID, "m3u")
	if err != nil || !strings.Contains(m3uExp.Content, "#EXTM3U") || !strings.Contains(m3uExp.Content, "Daft Punk - Aerodynamic") {
		t.Fatalf("ExportPlaylist m3u unexpected: %+v err=%v", m3uExp, err)
	}
	jsonExp, err := store.ExportPlaylist(ctx, pl.ID, "json")
	if err != nil {
		t.Fatalf("ExportPlaylist json failed: %v", err)
	}
	var parsedExport struct {
		Playlist PlaylistSummary `json:"playlist"`
		Tracks   []PlaylistTrack `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(jsonExp.Content), &parsedExport); err != nil || len(parsedExport.Tracks) != 2 {
		t.Fatalf("ExportPlaylist json invalid: %s err=%v", jsonExp.Content, err)
	}

	// Delete playlist cascades playlist_tracks.
	if err := store.DeletePlaylist(ctx, pl.ID); err != nil {
		t.Fatalf("DeletePlaylist failed: %v", err)
	}
	remainingTracks, err := store.GetPlaylistTracks(ctx, pl.ID)
	if err != nil || len(remainingTracks) != 0 {
		t.Fatalf("expected cascaded delete of playlist_tracks, got %d err=%v", len(remainingTracks), err)
	}

	// 3. Saved Albums & Followed Artists.
	saved, _, err := store.ToggleSavedAlbum(ctx, SavedAlbum{
		ReleaseGroupMBID: "rg-1",
		Title:            "Discovery",
		ArtistMBID:       "art-1",
		ArtistName:       "Daft Punk",
		ReleaseDate:      "2001-03-12",
	})
	if err != nil || !saved {
		t.Fatalf("ToggleSavedAlbum failed: saved=%v err=%v", saved, err)
	}
	albums, err := store.ListSavedAlbums(ctx)
	if err != nil || len(albums) != 1 || albums[0].Title != "Discovery" {
		t.Fatalf("ListSavedAlbums unexpected: %+v err=%v", albums, err)
	}

	followed, _, err := store.ToggleFollowedArtist(ctx, FollowedArtist{
		MBID: "art-1",
		Name: "Daft Punk",
	})
	if err != nil || !followed {
		t.Fatalf("ToggleFollowedArtist failed: followed=%v err=%v", followed, err)
	}
	artists, err := store.ListFollowedArtists(ctx)
	if err != nil || len(artists) != 1 || artists[0].Name != "Daft Punk" {
		t.Fatalf("ListFollowedArtists unexpected: %+v err=%v", artists, err)
	}

	// 4. Play History newest-first ordering + deduplication.
	_, err = store.RecordPlay(ctx, PlayHistoryEntry{LibraryTrack: t1, SourceGroupID: "grp-1", SwarmVisibility: "ISOLATED"})
	if err != nil {
		t.Fatalf("RecordPlay 1: %v", err)
	}
	_, err = store.RecordPlay(ctx, PlayHistoryEntry{LibraryTrack: t3, SourceGroupID: "grp-1", SwarmVisibility: "ISOLATED"})
	if err != nil {
		t.Fatalf("RecordPlay 2: %v", err)
	}
	_, err = store.RecordPlay(ctx, PlayHistoryEntry{LibraryTrack: t1, SourceGroupID: "grp-2", SwarmVisibility: "PUBLIC_OPEN"})
	if err != nil {
		t.Fatalf("RecordPlay 3: %v", err)
	}

	rawHist, err := store.ListPlayHistory(ctx, 10, false)
	if err != nil || len(rawHist) != 3 || rawHist[0].Title != "One More Time" || rawHist[1].Title != "Aerodynamic" {
		t.Fatalf("ListPlayHistory raw unexpected: %+v err=%v", rawHist, err)
	}
	dedupHist, err := store.ListPlayHistory(ctx, 10, true)
	if err != nil || len(dedupHist) != 2 || dedupHist[0].Title != "One More Time" || dedupHist[1].Title != "Aerodynamic" {
		t.Fatalf("ListPlayHistory dedup unexpected: %+v err=%v", dedupHist, err)
	}
}
