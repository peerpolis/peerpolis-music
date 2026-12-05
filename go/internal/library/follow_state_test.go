package library

import (
	"context"
	"path/filepath"
	"testing"
)

func newFollowTestStore(t *testing.T) (*LibraryStore, context.Context) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "follow.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewLibraryStore(db), ctx
}

func TestFollowStateKeyPrecedence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		key, mbid, name, want string
	}{
		{"artist-key", "mbid", "Name", "artist-key"},
		{"", "mbid", "Name", "mbid"},
		{"", "", "Daft Punk", "artist:daft punk"},
		{"", "", "  ", ""},
	}
	for _, tc := range cases {
		if got := ArtistFollowKey(tc.key, tc.mbid, tc.name); got != tc.want {
			t.Fatalf("ArtistFollowKey(%q,%q,%q) = %q, want %q", tc.key, tc.mbid, tc.name, got, tc.want)
		}
	}
}

func TestFollowStateNameFallbackAndStatus(t *testing.T) {
	t.Parallel()
	store, ctx := newFollowTestStore(t)
	followed, key, err := store.ToggleFollowedArtist(ctx, FollowedArtist{MBID: "mbid-1"})
	if err != nil || !followed || key != "mbid-1" {
		t.Fatalf("toggle = followed=%v key=%q err=%v", followed, key, err)
	}
	artists, err := store.ListFollowedArtists(ctx)
	if err != nil || len(artists) != 1 || artists[0].Name != "mbid-1" {
		t.Fatalf("expected display-name fallback to the mbid, got %+v err=%v", artists, err)
	}
	ok, statusKey, name, err := store.FollowedArtistStatus(ctx, "mbid-1", "")
	if err != nil || !ok || statusKey != "mbid-1" || name != "mbid-1" {
		t.Fatalf("status = %v %q %q %v", ok, statusKey, name, err)
	}
	// Name-only identity uses the artist: fallback key.
	followed, key, err = store.ToggleFollowedArtist(ctx, FollowedArtist{Name: "Name Only"})
	if err != nil || !followed || key != "artist:name only" {
		t.Fatalf("name-only toggle = %v %q %v", followed, key, err)
	}
	if ok, err := store.IsArtistFollowed(ctx, "", "Name Only"); err != nil || !ok {
		t.Fatalf("IsArtistFollowed(name-only) = %v, %v", ok, err)
	}
	if _, _, err := store.ToggleFollowedArtist(ctx, FollowedArtist{}); err == nil {
		t.Fatalf("expected an error for an empty identity")
	}
}

func TestFollowStateLegacySymbolRowCompatibility(t *testing.T) {
	t.Parallel()
	store, ctx := newFollowTestStore(t)
	// Simulate a pre-M23 row for a symbol-only local artist.
	followed, legacyKey, err := store.ToggleFollowedArtist(ctx, FollowedArtist{
		MBID: "local:artist:unknown",
		Name: "@",
	})
	if err != nil || !followed || legacyKey != "local:artist:unknown" {
		t.Fatalf("seed legacy row = %v %q %v", followed, legacyKey, err)
	}
	// A new navigation id resolves through the bounded name match.
	ok, key, name, err := store.FollowedArtistStatus(ctx, "local:artist:sym-40", "@")
	if err != nil || !ok || key != "local:artist:unknown" || name != "@" {
		t.Fatalf("legacy status = %v %q %q %v", ok, key, name, err)
	}
	// Toggling from the new id unfollows the legacy row instead of duplicating it.
	followed, removedKey, err := store.ToggleFollowedArtist(ctx, FollowedArtist{
		MBID: "local:artist:sym-40",
		Name: "@",
	})
	if err != nil || followed || removedKey != "local:artist:unknown" {
		t.Fatalf("legacy unfollow = %v %q %v", followed, removedKey, err)
	}
	artists, err := store.ListFollowedArtists(ctx)
	if err != nil || len(artists) != 0 {
		t.Fatalf("expected no duplicate/ghost follow rows, got %+v err=%v", artists, err)
	}
}
