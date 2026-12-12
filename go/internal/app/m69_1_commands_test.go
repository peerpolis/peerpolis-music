package app

import (
	"context"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type m69_1Preview struct {
	Source    string `json:"source"`
	Playlists []struct {
		Detected int `json:"detected"`
		WouldAdd int `json:"would_add"`
		Entries  []struct {
			Index     int    `json:"index"`
			Action    string `json:"action"`
			MatchTier string `json:"match_tier"`
		} `json:"entries"`
	} `json:"playlists"`
}

func TestM69_1ProviderCommandPreviewAndApply(t *testing.T) {
	router, _ := startM57Router(t, Config{})
	ctx := context.Background()
	store := router.libraryStore
	_, key, err := store.ToggleLikedSong(ctx, library.LibraryTrack{Title: "Local Song", ArtistName: "Local Artist"})
	if err != nil {
		t.Fatalf("like: %v", err)
	}
	if router.trackSourceCache == nil {
		t.Fatal("router cache is not initialized")
	}
	if err := router.trackSourceCache.UpsertBatch(ctx, []library.TrackSourceEntry{{
		TrackKey:       key,
		SourceKind:     "youtube_music",
		SourceKey:      "yt:vid-provider",
		ProviderID:     "vid-provider",
		YouTubeVideoID: "vid-provider",
	}}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	path := writeM69AppFile(t, "Road Trip.csv",
		"Video ID,Playlist Video Creation Timestamp\nvid-provider,2026-07-06T07:37:02+00:00\n")

	preview := decodeM57[m69_1Preview](t, "library.import.preview", callM57(t, router, "library.import.preview", map[string]any{
		"local_path": path, "entity": "playlists", "all": false, "playlist_index": 0,
	}))
	if preview.Source != "youtube_music" || len(preview.Playlists) != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	item := preview.Playlists[0]
	if item.Detected != 1 || item.WouldAdd != 1 {
		t.Fatalf("preview counts = detected %d would_add %d", item.Detected, item.WouldAdd)
	}
	if len(item.Entries) != 1 || item.Entries[0].MatchTier != library.ImportTierProvider {
		t.Fatalf("preview entries = %+v", item.Entries)
	}

	apply := decodeM57[m69ApplyResponse](t, "library.import.apply", callM57(t, router, "library.import.apply", map[string]any{
		"local_path": path, "entity": "playlists", "playlist_indices": []int{0},
	}))
	if len(apply.Results) != 1 || apply.Results[0].Added != 1 || apply.Results[0].PlaylistID == "" {
		t.Fatalf("apply = %+v", apply.Results)
	}
	tracks, err := store.GetPlaylistTracks(ctx, apply.Results[0].PlaylistID)
	if err != nil || len(tracks) != 1 || tracks[0].Title != "Local Song" {
		t.Fatalf("tracks = %+v err=%v", tracks, err)
	}
}
