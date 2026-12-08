package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestRouterLibraryOverviewEmptySlicesAndOffline(t *testing.T) {
	t.Parallel()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	raw := router.Call(context.Background(), "library.overview", []byte(`{}`))
	s := string(raw)
	for _, field := range []string{`"liked_songs":[]`, `"liked_keys":[]`, `"playlists":[]`, `"saved_albums":[]`, `"followed_artists":[]`} {
		if !strings.Contains(s, field) {
			t.Fatalf("expected non-null empty array %s in response: %s", field, s)
		}
	}

	var env struct {
		OK   bool                    `json:"ok"`
		Data LibraryOverviewResponse `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("library.overview failed: %s (err=%v)", s, err)
	}
	if env.Data.SectionLimit != defaultLibraryOverviewSectionLimit {
		t.Fatalf("SectionLimit = %d, want %d", env.Data.SectionLimit, defaultLibraryOverviewSectionLimit)
	}
	if env.Data.DaemonConnected {
		t.Fatalf("DaemonConnected = true, want false when daemon is disabled")
	}
	if env.Data.Counts != (LibraryOverviewSectionCounts{}) {
		t.Fatalf("unexpected non-zero counts on empty library: %+v", env.Data.Counts)
	}
}

func TestRouterLibraryOverviewOrderingLimitsFilteringAndMetadataFallback(t *testing.T) {
	t.Parallel()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	router.libraryStore.WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	// Seed liked songs with deterministic timestamps, including a legacy row missing title/tier.
	if _, _, err := router.libraryStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID:    "rec-1",
		Title:            "One More Time",
		ArtistMBID:       "art-1",
		ArtistName:       "Daft Punk",
		AlbumMBID:        "alb-1",
		AlbumTitle:       "Discovery",
		DurationMS:       320000,
		AvailabilityTier: "cached",
	}); err != nil {
		t.Fatalf("ToggleLikedSong 1: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID:    "rec-2",
		Title:            "Aerodynamic",
		ArtistName:       "Daft Punk",
		AlbumTitle:       "Discovery",
		DurationMS:       212000,
		AvailabilityTier: "local",
	}); err != nil {
		t.Fatalf("ToggleLikedSong 2: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID: "rec-3",
		Title:         "Digital Love",
		ArtistName:    "Daft Punk",
		AlbumTitle:    "Discovery",
		DurationMS:    301000,
	}); err != nil {
		t.Fatalf("ToggleLikedSong 3: %v", err)
	}

	// Simulate an old/corrupt liked_songs row with blank title and blank availability_tier.
	if _, err := router.db.SQL().ExecContext(ctx,
		`INSERT INTO liked_songs (track_key, recording_mbid, title, artist_mbid, artist_name, album_mbid, album_title, duration_ms, cover_path, availability_tier, metadata_json, liked_at_unix)
		 VALUES ('rec-legacy', 'rec-legacy', '', '', 'Mystery Artist', '', '', 180000, '', '', '{}', ?)`,
		now.Add(10*time.Second).Unix(),
	); err != nil {
		t.Fatalf("insert legacy liked row: %v", err)
	}

	// Seed playlists, albums, artists.
	if _, err := router.libraryStore.CreatePlaylist(ctx, "Roadtrip", "Daft mix"); err != nil {
		t.Fatalf("CreatePlaylist 1: %v", err)
	}
	if _, err := router.libraryStore.CreatePlaylist(ctx, "Late Night", "Ambient"); err != nil {
		t.Fatalf("CreatePlaylist 2: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleSavedAlbum(ctx, library.SavedAlbum{
		ReleaseGroupMBID: "alb-1",
		Title:            "Discovery",
		ArtistName:       "Daft Punk",
	}); err != nil {
		t.Fatalf("ToggleSavedAlbum 1: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleSavedAlbum(ctx, library.SavedAlbum{
		ReleaseGroupMBID: "alb-2",
		Title:            "Homework",
		ArtistName:       "Daft Punk",
	}); err != nil {
		t.Fatalf("ToggleSavedAlbum 2: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleFollowedArtist(ctx, library.FollowedArtist{
		MBID: "art-1",
		Name: "Daft Punk",
	}); err != nil {
		t.Fatalf("ToggleFollowedArtist 1: %v", err)
	}
	if _, _, err := router.libraryStore.ToggleFollowedArtist(ctx, library.FollowedArtist{
		MBID: "art-2",
		Name: "Justice",
	}); err != nil {
		t.Fatalf("ToggleFollowedArtist 2: %v", err)
	}

	// Verify library.liked.list sanitizes empty title / availability_tier.
	rawLiked := router.Call(ctx, "library.liked.list", []byte(`{"limit":10}`))
	var likedEnv struct {
		OK   bool              `json:"ok"`
		Data LikedListResponse `json:"data"`
	}
	if err := json.Unmarshal(rawLiked, &likedEnv); err != nil || !likedEnv.OK {
		t.Fatalf("library.liked.list failed: %s", string(rawLiked))
	}
	if len(likedEnv.Data.Tracks) != 4 {
		t.Fatalf("liked tracks len = %d, want 4", len(likedEnv.Data.Tracks))
	}
	if likedEnv.Data.Tracks[0].Title != "rec-legacy" || likedEnv.Data.Tracks[0].AvailabilityTier != "unknown" {
		t.Fatalf("expected sanitized legacy row fallback, got %+v", likedEnv.Data.Tracks[0])
	}

	// Verify section_limit bounds slices while counts preserve totals, and ordering is newest-first.
	rawOverview := router.Call(ctx, "library.overview", []byte(`{"section_limit":2}`))
	var ovEnv struct {
		OK   bool                    `json:"ok"`
		Data LibraryOverviewResponse `json:"data"`
	}
	if err := json.Unmarshal(rawOverview, &ovEnv); err != nil || !ovEnv.OK {
		t.Fatalf("library.overview failed: %s", string(rawOverview))
	}
	ov := ovEnv.Data
	if ov.SectionLimit != 2 {
		t.Fatalf("SectionLimit = %d, want 2", ov.SectionLimit)
	}
	if ov.Counts.LikedSongs != 4 || ov.Counts.Playlists != 2 || ov.Counts.SavedAlbums != 2 || ov.Counts.FollowedArtists != 2 {
		t.Fatalf("unexpected counts: %+v", ov.Counts)
	}
	if len(ov.LikedSongs) != 2 || len(ov.Playlists) != 2 || len(ov.SavedAlbums) != 2 || len(ov.FollowedArtists) != 2 {
		t.Fatalf("unexpected bounded slice lengths: liked=%d pl=%d alb=%d art=%d",
			len(ov.LikedSongs), len(ov.Playlists), len(ov.SavedAlbums), len(ov.FollowedArtists))
	}
	if ov.LikedSongs[0].TrackKey != "rec-legacy" || ov.LikedSongs[1].Title != "Digital Love" {
		t.Fatalf("unexpected liked order: %+v", ov.LikedSongs)
	}
	if ov.Playlists[0].Name != "Late Night" || ov.SavedAlbums[0].Title != "Homework" || ov.FollowedArtists[0].Name != "Justice" {
		t.Fatalf("unexpected newest-first ordering across sections: pl=%+v alb=%+v art=%+v",
			ov.Playlists[0], ov.SavedAlbums[0], ov.FollowedArtists[0])
	}

	// Verify clamping above 200 and query filtering + daemonConnected probe.
	router.daemonConnectedFn = func() bool { return true }
	rawFiltered := router.Call(ctx, "library.overview", []byte(`{"query":"Discovery","section_limit":999}`))
	var filtEnv struct {
		OK   bool                    `json:"ok"`
		Data LibraryOverviewResponse `json:"data"`
	}
	if err := json.Unmarshal(rawFiltered, &filtEnv); err != nil || !filtEnv.OK {
		t.Fatalf("library.overview filtered failed: %s", string(rawFiltered))
	}
	if filtEnv.Data.SectionLimit != maxLibraryOverviewSectionLimit {
		t.Fatalf("SectionLimit = %d, want clamped %d", filtEnv.Data.SectionLimit, maxLibraryOverviewSectionLimit)
	}
	if !filtEnv.Data.DaemonConnected {
		t.Fatalf("DaemonConnected = false, want true")
	}
	if filtEnv.Data.Counts.LikedSongs != 3 || filtEnv.Data.Counts.SavedAlbums != 1 {
		t.Fatalf("unexpected filtered counts: %+v", filtEnv.Data.Counts)
	}
	if filtEnv.Data.Counts.Playlists != 0 || filtEnv.Data.Counts.FollowedArtists != 0 {
		t.Fatalf("expected 0 matching playlists/artists for Discovery query, got %+v", filtEnv.Data.Counts)
	}

	// Invalid JSON returns error envelope.
	rawBad := router.Call(ctx, "library.overview", []byte(`{"section_limit":"bad"}`))
	var badEnv Envelope
	if err := json.Unmarshal(rawBad, &badEnv); err != nil || badEnv.OK {
		t.Fatalf("expected error on invalid request, got: %s", string(rawBad))
	}
}
