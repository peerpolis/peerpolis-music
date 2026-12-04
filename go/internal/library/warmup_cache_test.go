package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestM15WarmupCacheHashOnly(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "warmup.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	var version int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '010_album_warmup.sql'`).Scan(&version); err != nil {
		t.Fatalf("migration: %v", err)
	}
	if version != 1 {
		t.Fatalf("010 not applied: %d", version)
	}
	hash := AlbumWarmupHash("rg-123")
	if len(hash) != 64 || strings.Contains(hash, "rg-123") {
		t.Fatalf("hash = %q", hash)
	}
	store := NewAlbumWarmupStore(db)
	rec := AlbumWarmupRecord{AlbumKeyHash: hash, State: AlbumWarmupStateWarming, LastAttemptAt: 100, TargetTracks: 3, AlbumTracks: 10}
	if err := store.Upsert(ctx, rec); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, ok, err := store.Get(ctx, hash)
	if err != nil || !ok {
		t.Fatalf("get: %+v ok=%v err=%v", got, ok, err)
	}
	if got.TargetTracks != 3 || got.AlbumTracks != 10 {
		t.Fatalf("record = %+v", got)
	}
	cols := []string{}
	rows, err := db.SQL().QueryContext(ctx, `PRAGMA table_info(album_warmup)`)
	if err != nil {
		t.Fatalf("pragma: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan: %v", err)
		}
		cols = append(cols, name)
	}
	for _, banned := range []string{"album_key", "album_mbid", "title", "artist", "url", "infohash", "magnet"} {
		for _, col := range cols {
			if col == banned {
				t.Fatalf("sensitive column %q present in album_warmup", banned)
			}
		}
	}
	if _, err := store.DeleteBefore(ctx, 101); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok, _ := store.Get(ctx, hash); ok {
		t.Fatal("row should be pruned")
	}
}

func TestM15IsSavedAndFollowedLookups(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	store := NewLibraryStore(db)
	if _, _, err := store.ToggleSavedAlbum(ctx, SavedAlbum{ReleaseGroupMBID: "rg-saved", Title: "T", ArtistName: "A"}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if ok, err := store.IsAlbumSaved(ctx, "rg-saved", "A", "T"); err != nil || !ok {
		t.Fatalf("saved = %v err=%v", ok, err)
	}
	if ok, err := store.IsAlbumSaved(ctx, "rg-other", "A", "T"); err != nil || ok {
		t.Fatalf("other saved = %v err=%v", ok, err)
	}
	if _, _, err := store.ToggleFollowedArtist(ctx, FollowedArtist{MBID: "artist-saved", Name: "A"}); err != nil {
		t.Fatalf("follow: %v", err)
	}
	if ok, err := store.IsArtistFollowed(ctx, "artist-saved", "A"); err != nil || !ok {
		t.Fatalf("followed = %v err=%v", ok, err)
	}
}
