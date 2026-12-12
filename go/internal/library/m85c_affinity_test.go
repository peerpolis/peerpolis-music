package library

import (
	"context"
	"path/filepath"
	"testing"
)

func TestM85CTrackAffinitySurvivesCache(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	store := NewLibraryStore(db)
	if err := store.SetTrackSourceAffinity(ctx, "artist|title", `{"kind":"youtube_music","youtube_album_id":"MPREb"}`); err != nil {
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
	raw, ok, err := NewLibraryStore(reopened).TrackSourceAffinity(ctx, "artist|title")
	if err != nil || !ok || raw == "" {
		t.Fatalf("affinity after reopen = %q ok=%v err=%v", raw, ok, err)
	}
}
