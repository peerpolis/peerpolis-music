package library

import (
	"context"
	"path/filepath"
	"testing"
)

func seedRecentAlbums(t *testing.T, db *DB) {
	t.Helper()
	now := int64(1_800_000_000)
	_, err := db.SQL().ExecContext(context.Background(), `
		INSERT INTO play_history (track_key, recording_mbid, title, artist_mbid, artist_name, album_mbid, album_title,
		                          duration_ms, cover_path, availability_tier, source_group_id, swarm_visibility, metadata_json, played_at_unix)
		VALUES (?, '', ?, '', ?, ?, ?, 1000, '', 'unknown', '', '', '{}', ?)`,
		"tk-1", "Song One", "Artist", "album-1", "First Album", now)
	if err != nil {
		t.Fatalf("seed first album: %v", err)
	}
	_, err = db.SQL().ExecContext(context.Background(), `
		INSERT INTO play_history (track_key, recording_mbid, title, artist_mbid, artist_name, album_mbid, album_title,
		                          duration_ms, cover_path, availability_tier, source_group_id, swarm_visibility, metadata_json, played_at_unix)
		VALUES (?, '', ?, '', ?, ?, ?, 1000, '', 'unknown', '', '', '{}', ?)`,
		"tk-2", "Song Two", "Artist", "album-2", "Second Album", now-60)
	if err != nil {
		t.Fatalf("seed second album: %v", err)
	}
}

func TestM83RecentlyPlayedRemovalHidesItem(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedRecentAlbums(t, db)
	store := NewLibraryStore(db)

	albums, err := store.ListRecentAlbums(ctx, 10)
	if err != nil || len(albums) != 2 {
		t.Fatalf("recent albums = %d, err=%v", len(albums), err)
	}
	target := albums[0]
	if err := store.HideRecentAlbum(ctx, target.AlbumKey); err != nil {
		t.Fatalf("hide: %v", err)
	}
	albums, err = store.ListRecentAlbums(ctx, 10)
	if err != nil || len(albums) != 1 {
		t.Fatalf("after hide = %d, err=%v", len(albums), err)
	}
	if albums[0].AlbumKey == target.AlbumKey {
		t.Fatal("hidden album still listed")
	}
	if err := store.RestoreRecentAlbum(ctx, target.AlbumKey); err != nil {
		t.Fatalf("restore: %v", err)
	}
	albums, err = store.ListRecentAlbums(ctx, 10)
	if err != nil || len(albums) != 2 {
		t.Fatalf("after restore = %d, err=%v", len(albums), err)
	}
}

func TestM83RemovalSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	seedRecentAlbums(t, db)
	store := NewLibraryStore(db)
	albums, err := store.ListRecentAlbums(ctx, 10)
	if err != nil || len(albums) == 0 {
		t.Fatalf("recent albums: %d err=%v", len(albums), err)
	}
	key := albums[0].AlbumKey
	if err := store.HideRecentAlbum(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	albums, err = NewLibraryStore(reopened).ListRecentAlbums(ctx, 10)
	if err != nil || len(albums) != 1 {
		t.Fatalf("after reopen = %d, err=%v", len(albums), err)
	}
}
