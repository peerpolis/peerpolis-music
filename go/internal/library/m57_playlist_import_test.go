package library

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func openM57Store(t *testing.T) (*LibraryStore, *DB) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m57.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewLibraryStore(db), db
}

func writeM57File(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func planM57(t *testing.T, store *LibraryStore, cache *TrackSourceCache, path, name string) *ImportPlan {
	t.Helper()
	plan, err := PlanPlaylistImport(context.Background(), store, cache, PlaylistImportRequest{
		LocalPath: path,
		Name:      name,
	})
	if err != nil {
		t.Fatalf("PlanPlaylistImport: %v", err)
	}
	return plan
}

func importErrorCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	var importErr *ImportError
	if !errors.As(err, &importErr) {
		t.Fatalf("expected *ImportError, got %T: %v", err, err)
	}
	return importErr.Code
}

func TestM57ParseOwnM3UExportRoundTrip(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	playlist, err := store.CreatePlaylist(ctx, "Road Trip", "")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	tracks := []LibraryTrack{
		{RecordingMBID: "rec-1", Title: "Song - Live", ArtistName: "Artist", DurationMS: 245000},
		{Title: "Unknown Length", ArtistName: "Someone"},
		{RecordingMBID: "rec-3", Title: "Third", ArtistName: "Other", DurationMS: 61000},
	}
	for _, track := range tracks {
		if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, track); err != nil {
			t.Fatalf("AddTrackToPlaylist: %v", err)
		}
	}
	export, err := store.ExportPlaylist(ctx, playlist.ID, "m3u")
	if err != nil {
		t.Fatalf("ExportPlaylist: %v", err)
	}

	parsed, err := ParsePlaylistBytes([]byte(export.Content), "m3u", "road.m3u8", "fallback")
	if err != nil {
		t.Fatalf("ParsePlaylistBytes: %v", err)
	}
	if parsed.SuggestedName != "Road Trip" {
		t.Fatalf("suggested name = %q", parsed.SuggestedName)
	}
	if len(parsed.Entries) != len(tracks) {
		t.Fatalf("entries = %d, want %d", len(parsed.Entries), len(tracks))
	}
	wantKeys := []string{
		"rec-1",
		CanonicalTrackKey("", "Someone", "Unknown Length"),
		"rec-3",
	}
	for i, entry := range parsed.Entries {
		if entry.TrackKey != wantKeys[i] {
			t.Fatalf("entry %d key = %q, want %q", i, entry.TrackKey, wantKeys[i])
		}
	}
	if parsed.Entries[0].DurationMS != 245000 {
		t.Fatalf("entry 0 duration = %d", parsed.Entries[0].DurationMS)
	}
	if parsed.Entries[1].DurationMS != 0 {
		t.Fatalf("entry 1 duration = %d, want 0", parsed.Entries[1].DurationMS)
	}
	if parsed.Entries[0].Artist != "Artist" || parsed.Entries[0].Title != "Song - Live" {
		t.Fatalf("entry 0 display split = %q / %q", parsed.Entries[0].Artist, parsed.Entries[0].Title)
	}
}

func TestM57ParseExtinfDashAmbiguity(t *testing.T) {
	t.Parallel()
	fixture := "\uFEFF#EXTM3U\r\n" +
		"#PLAYLIST:Road Trip\r\n" +
		"#EXTGRP:Rock\r\n" +
		"\r\n" +
		"#EXTINF:123.9,Artist - Song - Live\r\n" +
		"C:\\Music\\01 - Artist - Song - Live.flac\r\n" +
		"#EXTINF:-1,AC/DC - Back in Black\r\n" +
		"peerpolis://track/rec-9\r\n" +
		"#EXTINF:60,Artist - Song, Part 2\r\n" +
		"relative/song.flac\r\n" +
		"#EXTINF:10,No Location\r\n"
	parsed, err := ParsePlaylistBytes([]byte(fixture), "auto", "list.m3u8", "fallback")
	if err != nil {
		t.Fatalf("ParsePlaylistBytes: %v", err)
	}
	if parsed.SuggestedName != "Road Trip" {
		t.Fatalf("suggested name = %q", parsed.SuggestedName)
	}
	if len(parsed.Entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(parsed.Entries))
	}
	first := parsed.Entries[0]
	if first.Artist != "Artist" || first.Title != "Song - Live" {
		t.Fatalf("dash split = %q / %q", first.Artist, first.Title)
	}
	if first.DurationMS != 123000 {
		t.Fatalf("decimal duration = %d, want 123000", first.DurationMS)
	}
	if parsed.Entries[1].Artist != "AC/DC" || parsed.Entries[1].Title != "Back in Black" {
		t.Fatalf("slash split = %q / %q", parsed.Entries[1].Artist, parsed.Entries[1].Title)
	}
	if parsed.Entries[1].DurationMS != 0 {
		t.Fatalf("negative duration = %d, want 0", parsed.Entries[1].DurationMS)
	}
	if parsed.Entries[2].Title != "Song, Part 2" {
		t.Fatalf("comma display = %q", parsed.Entries[2].Title)
	}
	if parsed.Entries[3].Reason != "missing_location" {
		t.Fatalf("missing location reason = %q", parsed.Entries[3].Reason)
	}

	stem, err := ParsePlaylistBytes([]byte("C:\\Music\\01 - Artist - Title.mp3\n"), "auto", "plain.m3u", "")
	if err != nil {
		t.Fatalf("stem parse: %v", err)
	}
	if stem.Entries[0].Display != "Artist - Title" {
		t.Fatalf("path stem = %q", stem.Entries[0].Display)
	}
}

func TestM57RejectBinaryAndOversizedFiles(t *testing.T) {
	t.Parallel()
	if _, err := ParsePlaylistFile(filepath.Join(t.TempDir(), "missing.m3u"), "auto"); importErrorCode(t, err) != "file_not_found" {
		t.Fatalf("missing file code = %q", importErrorCode(t, err))
	}
	if _, err := ParsePlaylistFile(t.TempDir(), "auto"); importErrorCode(t, err) != "is_directory" {
		t.Fatalf("directory code = %q", importErrorCode(t, err))
	}
	empty := writeM57File(t, "empty.m3u", "")
	if _, err := ParsePlaylistFile(empty, "auto"); importErrorCode(t, err) != "empty_file" {
		t.Fatalf("empty code = %q", importErrorCode(t, err))
	}

	large := filepath.Join(t.TempDir(), "large.m3u")
	f, err := os.Create(large)
	if err != nil {
		t.Fatalf("create large: %v", err)
	}
	if err := f.Truncate(PlaylistImportMaxFileBytes + 1); err != nil {
		t.Fatalf("truncate large: %v", err)
	}
	_ = f.Close()
	if _, err := ParsePlaylistFile(large, "auto"); importErrorCode(t, err) != "file_too_large" {
		t.Fatalf("oversized code = %q", importErrorCode(t, err))
	}

	var tooMany strings.Builder
	tooMany.WriteString("#EXTM3U\n")
	for i := 0; i <= PlaylistImportMaxEntries; i++ {
		fmt.Fprintf(&tooMany, "#EXTINF:1,Artist - Song %d\n", i)
		fmt.Fprintf(&tooMany, "peerpolis://track/track:artist|song %d\n", i)
	}
	if _, err := ParsePlaylistBytes([]byte(tooMany.String()), "m3u", "big.m3u8", ""); importErrorCode(t, err) != "too_many_entries" {
		t.Fatalf("too-many code = %q", importErrorCode(t, err))
	}

	if _, err := ParsePlaylistBytes([]byte("#EXTM3U\n\x00binary\n"), "m3u", "x.m3u8", ""); importErrorCode(t, err) != "binary_file" {
		t.Fatalf("binary code = %q", importErrorCode(t, err))
	}
	if _, err := ParsePlaylistBytes([]byte{0xff, 0xfe, 'a'}, "auto", "x.m3u8", ""); importErrorCode(t, err) != "invalid_encoding" {
		t.Fatalf("encoding code = %q", importErrorCode(t, err))
	}
	if _, err := ParsePlaylistBytes([]byte("hello world without a playlist shape"), "auto", "x.txt", ""); importErrorCode(t, err) != "unknown_format" {
		t.Fatalf("unknown format code = %q", importErrorCode(t, err))
	}
}

func TestM57ParseJSONExportAndGenericArray(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	playlist, err := store.CreatePlaylist(ctx, "Road Trip", "")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, LibraryTrack{
		RecordingMBID: "rec-1", Title: "Song", ArtistName: "Artist",
		AlbumMBID: "alb-1", AlbumTitle: "Album", DurationMS: 123456,
	}); err != nil {
		t.Fatalf("AddTrackToPlaylist: %v", err)
	}
	export, err := store.ExportPlaylist(ctx, playlist.ID, "json")
	if err != nil {
		t.Fatalf("ExportPlaylist: %v", err)
	}
	parsed, err := ParsePlaylistBytes([]byte(export.Content), "auto", "road.json", "fallback")
	if err != nil {
		t.Fatalf("parse export json: %v", err)
	}
	if parsed.SuggestedName != "Road Trip" {
		t.Fatalf("suggested name = %q", parsed.SuggestedName)
	}
	if len(parsed.Entries) != 1 {
		t.Fatalf("entries = %d", len(parsed.Entries))
	}
	entry := parsed.Entries[0]
	if entry.TrackKey != "rec-1" || entry.RecordingMBID != "rec-1" || entry.AlbumTitle != "Album" || entry.DurationMS != 123456 {
		t.Fatalf("json entry = %#v", entry)
	}

	generic := `[{"artist":"A","title":"T","album_title":"Al","duration_ms":1000,"unknown":"ignored"}]`
	parsed, err = ParsePlaylistBytes([]byte(generic), "auto", "list.json", "")
	if err != nil {
		t.Fatalf("generic array: %v", err)
	}
	if len(parsed.Entries) != 1 || parsed.Entries[0].Artist != "A" || parsed.Entries[0].Title != "T" || parsed.Entries[0].DurationMS != 1000 {
		t.Fatalf("generic entry = %#v", parsed.Entries)
	}

	cases := []struct {
		name string
		body string
		code string
	}{
		{"invalid", `{"version":1,"tracks":[`, "invalid_json"},
		{"version", `{"version":2,"tracks":[]}`, "unsupported_version"},
		{"shape", `{"tracks":[]}`, "unrecognized_json_shape"},
		{"type", `[{"title":5}]`, "invalid_json"},
		{"prose", `{"hello":"world"}`, "unrecognized_json_shape"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParsePlaylistBytes([]byte(tc.body), "auto", "x.json", "")
			if got := importErrorCode(t, err); got != tc.code {
				t.Fatalf("code = %q, want %q", got, tc.code)
			}
		})
	}
	if parsed, err := ParsePlaylistBytes([]byte(`{"version":1,"tracks":[]}`), "json", "x.json", "fallback"); err != nil || len(parsed.Entries) != 0 {
		t.Fatalf("empty tracks = %#v, %v", parsed, err)
	}
}

func TestM57MatchTierOrderAndNormalizationParity(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	cache := NewTrackSourceCache(store.db)
	ctx := context.Background()

	likedMBID := "11111111111111111111111111111111"
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{
		RecordingMBID: likedMBID, Title: "Jóga", ArtistName: "Björk", AlbumTitle: "Homogenic", DurationMS: 300000,
	}); err != nil {
		t.Fatalf("ToggleLikedSong: %v", err)
	}
	playlist, err := store.CreatePlaylist(ctx, "Local", "")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, LibraryTrack{
		Title: "Song (Live)", ArtistName: "Artist", AlbumMBID: "alb-live", DurationMS: 200000,
	}); err != nil {
		t.Fatalf("AddTrackToPlaylist: %v", err)
	}
	liveKey := CanonicalTrackKey("", "Artist", "Song (Live)")
	if err := cache.UpsertBatch(ctx, []TrackSourceEntry{{
		TrackKey:   liveKey,
		NormKey:    TrackSourceNormalizedKey("Artist", "Song Live"),
		SourceKind: "youtube_music",
		SourceKey:  "vid-live",
	}}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}
	cacheOnlyKey := "22222222222222222222222222222222"
	if err := cache.UpsertBatch(ctx, []TrackSourceEntry{{
		TrackKey:   cacheOnlyKey,
		NormKey:    TrackSourceNormalizedKey("Cache Only", "Track"),
		SourceKind: "youtube_music",
		SourceKey:  "vid-cache",
	}}); err != nil {
		t.Fatalf("UpsertBatch cache-only: %v", err)
	}

	t.Run("t1 local key", func(t *testing.T) {
		content := "#EXTM3U\n#EXTINF:300,Björk - Jóga\npeerpolis://track/" + likedMBID + "\n"
		plan := planM57(t, store, cache, writeM57File(t, "t1.m3u8", content), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierPeerpolisKey {
			t.Fatalf("t1 plan = %#v", plan.Entries)
		}
		if plan.AddTracks[0].Title != "Jóga" || plan.AddTracks[0].AlbumTitle != "Homogenic" {
			t.Fatalf("t1 enrichment = %#v", plan.AddTracks[0])
		}
	})

	t.Run("t3 unicode case folding", func(t *testing.T) {
		content := "#EXTM3U\n#EXTINF:300,björk - jóga\npeerpolis://track/track:unknown|value\n"
		plan := planM57(t, store, cache, writeM57File(t, "t3.m3u8", content), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierMetadata {
			t.Fatalf("t3 plan = %#v", plan.Entries)
		}
		if plan.AddTracks[0].TrackKey != likedMBID {
			t.Fatalf("t3 key = %q, want %q", plan.AddTracks[0].TrackKey, likedMBID)
		}
	})

	t.Run("t4 cache bridge", func(t *testing.T) {
		content := "#EXTM3U\n#EXTINF:200,Artist - Song Live\npeerpolis://track/track:artist|song live\n"
		plan := planM57(t, store, cache, writeM57File(t, "t4.m3u8", content), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierCache {
			t.Fatalf("t4 plan = %#v", plan.Entries)
		}
		if plan.AddTracks[0].TrackKey != liveKey || plan.AddTracks[0].Title != "Song (Live)" {
			t.Fatalf("t4 enrichment = %#v (want key %q)", plan.AddTracks[0], liveKey)
		}
	})

	t.Run("t4 cache-only identity", func(t *testing.T) {
		content := "#EXTM3U\n#EXTINF:100,Cache Only - Track\npeerpolis://track/track:cache only|track\n"
		plan := planM57(t, store, cache, writeM57File(t, "t4b.m3u8", content), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierCache || plan.IdentityOnly != 1 {
			t.Fatalf("t4b plan = %#v identity=%d", plan.Entries, plan.IdentityOnly)
		}
		if plan.AddTracks[0].TrackKey != cacheOnlyKey {
			t.Fatalf("t4b key = %q", plan.AddTracks[0].TrackKey)
		}
	})

	t.Run("t1 non-local key", func(t *testing.T) {
		content := "#EXTM3U\n#EXTINF:10,Foo - Bar\npeerpolis://track/track:foo|bar\n"
		plan := planM57(t, store, cache, writeM57File(t, "t1b.m3u8", content), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierPeerpolisKey || plan.IdentityOnly != 1 {
			t.Fatalf("t1b plan = %#v identity=%d", plan.Entries, plan.IdentityOnly)
		}
	})

	t.Run("t2 mbid beats conflicting key", func(t *testing.T) {
		body := fmt.Sprintf(`{"version":1,"tracks":[{"track_key":"track:other|x","recording_mbid":%q,"title":"Wrong","artist_name":"Nobody"}]}`, likedMBID)
		plan := planM57(t, store, cache, writeM57File(t, "t2.json", body), "Target")
		if len(plan.AddTracks) != 1 || plan.Entries[0].MatchTier != ImportTierMBID {
			t.Fatalf("t2 plan = %#v", plan.Entries)
		}
		if plan.AddTracks[0].TrackKey != likedMBID || plan.AddTracks[0].Title != "Jóga" {
			t.Fatalf("t2 track = %#v", plan.AddTracks[0])
		}
	})
}

func TestM57UnmatchedNeverInventsMetadata(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	ctx := context.Background()
	path := writeM57File(t, "nothing.m3u8", "#EXTM3U\n#EXTINF:10,Unknown - Nothing\n/nowhere/Unknown - Nothing.flac\n")
	plan := planM57(t, store, nil, path, "Brand New")
	if len(plan.AddTracks) != 0 || plan.Unmatched != 1 {
		t.Fatalf("plan = %#v", plan)
	}
	if plan.Entries[0].Action != ImportActionUnmatched || plan.Entries[0].Reason != "no_local_match" {
		t.Fatalf("entry = %#v", plan.Entries[0])
	}
	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: "Brand New"}, plan.AddTracks)
	if err != nil {
		t.Fatalf("ImportPlaylistTracks: %v", err)
	}
	if write.Added != 0 || write.PlaylistCreated {
		t.Fatalf("write = %#v", write)
	}
	var playlists, tracks int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playlists`).Scan(&playlists); err != nil {
		t.Fatalf("count playlists: %v", err)
	}
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playlist_tracks`).Scan(&tracks); err != nil {
		t.Fatalf("count tracks: %v", err)
	}
	if playlists != 0 || tracks != 0 {
		t.Fatalf("persisted playlists=%d tracks=%d", playlists, tracks)
	}
}

func TestM57MatchIndexCapAndDegradation(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{
			Title: fmt.Sprintf("Song %d", i), ArtistName: "Artist",
		}); err != nil {
			t.Fatalf("ToggleLikedSong: %v", err)
		}
	}
	index, err := buildImportIndex(ctx, store, 2)
	if err != nil {
		t.Fatalf("buildImportIndex: %v", err)
	}
	if !index.limited {
		t.Fatal("expected the index to report the cap")
	}
	if len(index.refs) > 2 {
		t.Fatalf("indexed %d tracks, cap 2", len(index.refs))
	}
}

func TestM57LookupTrackForMatchDoesNotTouchLastUsedAt(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cache, now, cleanup := openTestTrackSourceCache(t, start)
	defer cleanup()
	ctx := context.Background()
	if err := cache.UpsertBatch(ctx, []TrackSourceEntry{{
		TrackKey:   CanonicalTrackKey("", "Artist", "Title"),
		NormKey:    TrackSourceNormalizedKey("Artist", "Title"),
		SourceKind: "youtube_music",
		SourceKey:  "vid-1",
	}}); err != nil {
		t.Fatalf("UpsertBatch: %v", err)
	}
	*now = start.Add(time.Hour)
	if _, err := cache.LookupTrack(ctx, "", "Artist", "Title"); err != nil {
		t.Fatalf("LookupTrack: %v", err)
	}
	var afterLookup int64
	if err := cache.db.SQL().QueryRow(`SELECT last_used_at FROM track_source_cache LIMIT 1`).Scan(&afterLookup); err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if afterLookup != start.Add(time.Hour).Unix() {
		t.Fatalf("LookupTrack did not touch: %d", afterLookup)
	}
	*now = start.Add(2 * time.Hour)
	if _, err := cache.LookupTrackForMatch(ctx, "", "Artist", "Title"); err != nil {
		t.Fatalf("LookupTrackForMatch: %v", err)
	}
	var afterMatch int64
	if err := cache.db.SQL().QueryRow(`SELECT last_used_at FROM track_source_cache LIMIT 1`).Scan(&afterMatch); err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if afterMatch != afterLookup {
		t.Fatalf("LookupTrackForMatch touched last_used_at: %d -> %d", afterLookup, afterMatch)
	}
}

func TestM57ImportDedupeIdempotenceAndPositions(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	playlist, err := store.CreatePlaylist(ctx, "Target", "")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	existing := LibraryTrack{Title: "Existing", ArtistName: "Artist", DurationMS: 1000}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, existing); err != nil {
		t.Fatalf("AddTrackToPlaylist: %v", err)
	}
	newTrack := LibraryTrack{Title: "New", ArtistName: "Artist", DurationMS: 2000}

	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{PlaylistID: playlist.ID},
		[]LibraryTrack{existing, newTrack, newTrack})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if write.Added != 1 || write.DuplicatesInPlaylist != 1 {
		t.Fatalf("first write = %#v", write)
	}
	afterFirst, err := store.GetPlaylist(ctx, playlist.ID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	write, err = store.ImportPlaylistTracks(ctx, PlaylistImportTarget{PlaylistID: playlist.ID}, []LibraryTrack{newTrack})
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if write.Added != 0 || write.DuplicatesInPlaylist != 1 {
		t.Fatalf("second write = %#v", write)
	}
	afterSecond, err := store.GetPlaylist(ctx, playlist.ID)
	if err != nil {
		t.Fatalf("GetPlaylist second: %v", err)
	}
	if afterSecond.UpdatedAtUnix != afterFirst.UpdatedAtUnix || afterSecond.TrackCount != afterFirst.TrackCount {
		t.Fatalf("idempotence broke: %#v -> %#v", afterFirst, afterSecond)
	}
	tracks, err := store.GetPlaylistTracks(ctx, playlist.ID)
	if err != nil {
		t.Fatalf("GetPlaylistTracks: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("tracks = %d, want 2", len(tracks))
	}
	for i, track := range tracks {
		if track.Position != i {
			t.Fatalf("position %d = %d", i, track.Position)
		}
	}

	other, err := store.CreatePlaylist(ctx, "Other", "")
	if err != nil {
		t.Fatalf("CreatePlaylist other: %v", err)
	}
	if _, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{PlaylistID: other.ID}, []LibraryTrack{newTrack}); err != nil {
		t.Fatalf("import into other: %v", err)
	}
	firstTracks, err := store.GetPlaylistTracks(ctx, playlist.ID)
	if err != nil {
		t.Fatalf("GetPlaylistTracks first: %v", err)
	}
	if len(firstTracks) != 2 {
		t.Fatalf("first playlist changed: %d tracks", len(firstTracks))
	}
}

func TestM57ImportPartialFailureRollback(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	ctx := context.Background()
	if _, err := db.SQL().Exec(`CREATE TRIGGER m57_fail_import BEFORE INSERT ON playlist_tracks BEGIN SELECT RAISE(ABORT, 'boom'); END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	_, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: "Will Fail"}, []LibraryTrack{
		{Title: "One", ArtistName: "Artist"},
		{Title: "Two", ArtistName: "Artist"},
	})
	if err == nil {
		t.Fatal("expected the injected failure")
	}
	var playlists, tracks int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playlists`).Scan(&playlists); err != nil {
		t.Fatalf("count playlists: %v", err)
	}
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playlist_tracks`).Scan(&tracks); err != nil {
		t.Fatalf("count tracks: %v", err)
	}
	if playlists != 0 || tracks != 0 {
		t.Fatalf("rollback failed: playlists=%d tracks=%d", playlists, tracks)
	}
}

func TestM57ImportFastPathDeadline(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	// The deadline is a hang guard, not a performance assertion: under the full
	// -race -tags embedded_node suite the 2000 inserts can exceed a tight budget on
	// a loaded host (observed repeatedly in CI-sized runs), which says nothing about
	// the fast path being broken.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var content strings.Builder
	content.WriteString("#EXTM3U\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&content, "#EXTINF:1,Artist - Song %d\n", i)
		fmt.Fprintf(&content, "peerpolis://track/track:artist|song %d\n", i)
	}
	path := writeM57File(t, "bulk.m3u8", content.String())
	plan, err := PlanPlaylistImport(ctx, store, nil, PlaylistImportRequest{LocalPath: path, Name: "Bulk"})
	if err != nil {
		t.Fatalf("PlanPlaylistImport: %v", err)
	}
	if len(plan.AddTracks) != 2000 {
		t.Fatalf("planned %d tracks", len(plan.AddTracks))
	}
	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: plan.TargetName}, plan.AddTracks)
	if err != nil {
		t.Fatalf("ImportPlaylistTracks: %v", err)
	}
	if write.Added != 2000 {
		t.Fatalf("added = %d", write.Added)
	}
	tracks, err := store.GetPlaylistTracks(ctx, write.PlaylistID)
	if err != nil {
		t.Fatalf("GetPlaylistTracks: %v", err)
	}
	if len(tracks) != 2000 || tracks[0].Position != 0 || tracks[1999].Position != 1999 {
		t.Fatalf("positions = %d/%d, count %d", tracks[0].Position, tracks[1999].Position, len(tracks))
	}
}

func TestM57ImporterSourceHasNoNetworkOrDaemonImports(t *testing.T) {
	t.Parallel()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	banned := []string{
		"net", "net/http", "net/url", "google.golang.org/grpc",
		"github.com/peerpolis/peerpolis-music/go/internal/daemon",
		"github.com/peerpolis/peerpolis-music/go/internal/metadata",
		"github.com/peerpolis/peerpolis-music/go/internal/resolvers",
	}
	for _, name := range []string{"playlist_import.go", "playlist_import_match.go", "playlist_import_store.go"} {
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range parsed.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			for _, b := range banned {
				if importPath == b {
					t.Fatalf("%s imports forbidden package %q", name, importPath)
				}
			}
		}
	}
}
