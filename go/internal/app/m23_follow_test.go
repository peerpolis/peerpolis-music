package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM23FollowStatusCommand(t *testing.T) {
	t.Parallel()
	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer router.Stop()

	call := func(method, payload string) map[string]any {
		raw := router.Call(context.Background(), method, []byte(payload))
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s: unmarshal %s: %v", method, raw, err)
		}
		if !env.OK {
			t.Fatalf("%s: error %s", method, env.Error)
		}
		return env.Data
	}

	data := call("library.followedArtists.status", `{"mbid":"artist-at","name":"@"}`)
	if followed, _ := data["followed"].(bool); followed {
		t.Fatalf("expected not followed, got %+v", data)
	}
	call("library.followedArtists.toggle", `{"mbid":"artist-at","name":"@"}`)
	data = call("library.followedArtists.status", `{"mbid":"artist-at","name":"@"}`)
	if followed, _ := data["followed"].(bool); !followed {
		t.Fatalf("expected followed after toggle, got %+v", data)
	}
	if key, _ := data["artist_key"].(string); key != "artist-at" {
		t.Fatalf("unexpected artist_key %+v", data)
	}
	// Status is read-only: no library.updated events are emitted by it.
	if raw := router.Call(context.Background(), "library.followedArtists.status", []byte(`{"name":"Name Only"}`)); len(raw) == 0 {
		t.Fatalf("empty response")
	}
}

func TestM23KnownEntitySource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "known.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	store := library.NewLibraryStore(db)
	if _, _, err := store.ToggleFollowedArtist(ctx, library.FollowedArtist{MBID: "artist-at", Name: "@"}); err != nil {
		t.Fatalf("follow: %v", err)
	}
	if _, _, err := store.ToggleSavedAlbum(ctx, library.SavedAlbum{
		ReleaseGroupMBID: "rg-at",
		Title:            "Consummation",
		ArtistMBID:       "artist-at",
		ArtistName:       "@",
	}); err != nil {
		t.Fatalf("save album: %v", err)
	}
	src := newKnownEntitySource(store)
	artists, err := src.MatchKnownArtists(ctx, "@", 10)
	if err != nil || len(artists) != 1 || artists[0].MBID != "artist-at" {
		t.Fatalf("known artists = %+v err=%v", artists, err)
	}
	albums, err := src.MatchKnownAlbums(ctx, "@", 10)
	if err != nil || len(albums) != 1 || albums[0].ReleaseGroupMBID != "rg-at" {
		t.Fatalf("known albums = %+v err=%v", albums, err)
	}
	none, err := src.MatchKnownArtists(ctx, "zzz-no-match", 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("unexpected matches = %+v err=%v", none, err)
	}
}
