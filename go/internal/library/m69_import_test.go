package library

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeM69File(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func writeM69Zip(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	names := make([]string, 0, len(files))
	for member := range files {
		names = append(names, member)
	}
	for _, member := range names {
		entry, err := writer.Create(member)
		if err != nil {
			t.Fatalf("zip create %s: %v", member, err)
		}
		if _, err := entry.Write([]byte(files[member])); err != nil {
			t.Fatalf("zip write %s: %v", member, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	return path
}

func mustPlanM69(t *testing.T, store *LibraryStore, source string, entries []ImportEntry, req PlaylistImportRequest) *ImportPlan {
	t.Helper()
	plan, err := PlanExternalPlaylistEntries(context.Background(), store, nil, source, entries, req)
	if err != nil {
		t.Fatalf("PlanExternalPlaylistEntries: %v", err)
	}
	return plan
}

func m69PlaylistJSON(playlists []string) string {
	return `{"playlists":[` + strings.Join(playlists, ",") + `]}`
}

func m69SpotifyPlaylist(name string, items ...string) string {
	return `{"name":"` + name + `","lastModifiedDate":"2025-07-31","collaborators":[],"items":[` + strings.Join(items, ",") + `]}`
}

func m69SpotifyItem(artist, title, album, uri string) string {
	return fmt.Sprintf(`{"track":{"trackName":%q,"artistName":%q,"albumName":%q,"trackUri":%q},"episode":null,"audiobook":null,"localTrack":null,"addedDate":"2024-08-17"}`,
		title, artist, album, uri)
}

func TestM69SpotifyExportImportPreview(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "Neon Pill", ArtistName: "Cage The Elephant"}); err != nil {
		t.Fatalf("like: %v", err)
	}
	playlist, err := store.CreatePlaylist(ctx, "Hits", "")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, LibraryTrack{Title: "Kids with Guns", ArtistName: "Gorillaz"}); err != nil {
		t.Fatalf("add playlist track: %v", err)
	}

	doc := m69PlaylistJSON([]string{
		m69SpotifyPlaylist("RR",
			m69SpotifyItem("Cage The Elephant", "Neon Pill", "Neon Pill", "spotify:track:a"),
			m69SpotifyItem("Gorillaz", "Kids with Guns", "Demon Days", "spotify:track:b"),
			`{"track":null,"episode":null,"audiobook":null,"localTrack":null}`,
			`{"track":{"trackName":"Local Song","artistName":"Me","albumName":"","trackUri":"spotify:local:abc"},"episode":null,"audiobook":null,"localTrack":null}`,
			`{"track":{"trackName":"Podcast","artistName":"Host","albumName":"","trackUri":"spotify:track:p"},"episode":{"name":"Ep"},"audiobook":null,"localTrack":null}`,
			m69SpotifyItem("Cage The Elephant", "Neon Pill", "Neon Pill", "spotify:track:a"),
			m69SpotifyItem("Nobody", "Unknown Song", "Nowhere", "spotify:track:z"),
		),
		m69SpotifyPlaylist("Chill", m69SpotifyItem("Nobody", "Another", "Nowhere", "spotify:track:q")),
	})
	path := writeM69File(t, "Playlist1.json", doc)
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("ParseImportSource: %v", err)
	}
	if parsed.Source != "spotify" || len(parsed.Playlists) != 2 {
		t.Fatalf("source=%q playlists=%d", parsed.Source, len(parsed.Playlists))
	}
	first := parsed.Playlists[0]
	if len(first.Entries) != 4 {
		t.Fatalf("first playlist entries = %d, want 4", len(first.Entries))
	}
	if first.Skipped["podcast_episode"] != 1 || first.Skipped["local_file"] != 1 || first.Skipped["unavailable_item"] != 1 {
		t.Fatalf("skip counts = %#v", first.Skipped)
	}
	plan := mustPlanM69(t, store, "spotify", first.Entries, PlaylistImportRequest{AllowNoTarget: true})
	if plan.Detected != 4 || plan.WouldAdd() != 2 || plan.DuplicatesInFile != 1 || plan.Unmatched != 1 {
		t.Fatalf("plan = detected %d add %d dup %d unmatched %d", plan.Detected, plan.WouldAdd(), plan.DuplicatesInFile, plan.Unmatched)
	}
	if plan.IdentityOnly != 0 {
		t.Fatalf("identity_only = %d, want 0", plan.IdentityOnly)
	}
	second := mustPlanM69(t, store, "spotify", parsed.Playlists[1].Entries, PlaylistImportRequest{AllowNoTarget: true})
	if second.WouldAdd() != 0 || second.Unmatched != 1 {
		t.Fatalf("second plan add=%d unmatched=%d", second.WouldAdd(), second.Unmatched)
	}
}

func TestM69YouTubeMusicExportImportPreview(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "Drop Dead", ArtistName: "Olivia Rodrigo"}); err != nil {
		t.Fatalf("like: %v", err)
	}
	playlist, err := store.CreatePlaylist(ctx, "Hits", "")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, LibraryTrack{Title: "Daisies", ArtistName: "Justin Bieber"}); err != nil {
		t.Fatalf("add playlist track: %v", err)
	}

	libraryCSV := "Video ID,Song Title,Album Title,Artist Name 1\n" +
		"v1,drop dead,you seem pretty sad for a girl so in love,Olivia Rodrigo\n" +
		"v2,DAISIES,SWAG,Justin Bieber\n" +
		"v3,DtMF,DeBÍ TiRAR MáS FOToS,Bad Bunny\n"
	roadTrip := "Video ID,Playlist Video Creation Timestamp\n" +
		"v1,2026-07-06T07:37:02+00:00\n" +
		"v2,2026-07-06T07:37:03+00:00\n" +
		"v9,2026-07-06T07:37:04+00:00\n" +
		"v1,2026-07-06T07:37:05+00:00\n"
	empty := "Video ID,Playlist Video Creation Timestamp\n" +
		"v9,2026-07-06T07:37:06+00:00\n"
	path := writeM69Zip(t, "takeout.zip", map[string]string{
		"YouTube and YouTube Music/music (library and uploads)/music library songs.csv": libraryCSV,
		"YouTube and YouTube Music/playlists/Road Trip.csv":                             roadTrip,
		"YouTube and YouTube Music/playlists/Empty.csv":                                 empty,
	})
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("ParseImportSource: %v", err)
	}
	if parsed.Source != "youtube_music" || len(parsed.Playlists) != 2 {
		t.Fatalf("source=%q playlists=%d", parsed.Source, len(parsed.Playlists))
	}
	if len(parsed.LikedEntries) != 3 {
		t.Fatalf("liked entries = %d, want 3", len(parsed.LikedEntries))
	}
	byName := map[string]ImportPlaylist{}
	for _, playlist := range parsed.Playlists {
		byName[playlist.Name] = playlist
	}
	first := byName["Road Trip"]
	if len(first.Entries) != 4 {
		t.Fatalf("first playlist name=%q entries=%d", first.Name, len(first.Entries))
	}
	if first.Skipped["metadata_missing"] != 0 {
		t.Fatalf("metadata_missing skip = %d, want 0 (rows are provider-id candidates)", first.Skipped["metadata_missing"])
	}
	plan := mustPlanM69(t, store, "youtube_music", first.Entries, PlaylistImportRequest{AllowNoTarget: true})
	if plan.WouldAdd() != 2 || plan.DuplicatesInFile != 1 || plan.Unmatched != 1 {
		t.Fatalf("plan add=%d dup=%d unmatched=%d", plan.WouldAdd(), plan.DuplicatesInFile, plan.Unmatched)
	}
	second := byName["Empty"]
	if len(second.Entries) != 1 || second.Entries[0].MetadataMissing != true {
		t.Fatalf("empty playlist entries=%d %+v", len(second.Entries), second.Entries)
	}
	secondPlan := mustPlanM69(t, store, "youtube_music", second.Entries, PlaylistImportRequest{AllowNoTarget: true})
	if secondPlan.Unmatched != 1 || secondPlan.UnmatchedEntries[0].Reason != "metadata_missing" {
		t.Fatalf("empty playlist plan = unmatched %d samples %+v", secondPlan.Unmatched, secondPlan.UnmatchedEntries)
	}
}

func TestM69PlaylistExportRoundTrip(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	playlist, err := store.CreatePlaylist(ctx, "Road Trip\nInjected", "")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	tracks := []LibraryTrack{
		{RecordingMBID: "0123456789abcdef0123456789abcdef", Title: "Song - Live", ArtistName: "Artist", AlbumTitle: "Album", DurationMS: 245000, CoverPath: "/home/u/art.jpg"},
		{Title: "Unknown Length", ArtistName: "Someone"},
		{Title: "Café — Día", ArtistName: "Niño", DurationMS: 61000, CoverPath: "/home/u/art2.jpg"},
	}
	for _, track := range tracks {
		if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, track); err != nil {
			t.Fatalf("add track: %v", err)
		}
	}

	m3u, err := store.ExportPlaylist(ctx, playlist.ID, "m3u")
	if err != nil {
		t.Fatalf("export m3u: %v", err)
	}
	if !strings.HasPrefix(m3u.Content, "#EXTM3U\n") {
		t.Fatalf("m3u head = %q", m3u.Content[:20])
	}
	if strings.Contains(m3u.Content, "\r") {
		t.Fatal("m3u contains CR")
	}
	if strings.Contains(m3u.Content, "Injected\npeerpolis") {
		t.Fatalf("m3u name injected a line: %q", m3u.Content)
	}
	if got := strings.Count(m3u.Content, "#EXTINF:"); got != len(tracks) {
		t.Fatalf("EXTINF count = %d, want %d", got, len(tracks))
	}
	if strings.Contains(m3u.Content, "/home/") || strings.Contains(m3u.Content, "cover") {
		t.Fatalf("m3u leaked a path: %q", m3u.Content)
	}

	jsonExport, err := store.ExportPlaylist(ctx, playlist.ID, "json")
	if err != nil {
		t.Fatalf("export json: %v", err)
	}
	if strings.Contains(jsonExport.Content, "cover_path") || strings.Contains(jsonExport.Content, "/home/") {
		t.Fatalf("json leaked cover_path: %s", jsonExport.Content)
	}
	var doc struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(jsonExport.Content), &doc); err != nil || doc.Version != 1 {
		t.Fatalf("json version: %v %d", err, doc.Version)
	}

	parsed, err := ParsePlaylistBytes([]byte(jsonExport.Content), "json", "export.json", "fallback")
	if err != nil {
		t.Fatalf("parse exported json: %v", err)
	}
	if len(parsed.Entries) != len(tracks) {
		t.Fatalf("round-trip entries = %d, want %d", len(parsed.Entries), len(tracks))
	}

	plan := mustPlanM69(t, store, "peerpolis_json", parsed.Entries, PlaylistImportRequest{Name: "Imported Copy"})
	if plan.WouldAdd() != len(tracks) {
		t.Fatalf("round-trip would_add = %d, want %d (unmatched %d)", plan.WouldAdd(), len(tracks), plan.Unmatched)
	}
	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: "Imported Copy"}, plan.AddTracks)
	if err != nil || write.Added != len(tracks) {
		t.Fatalf("import copy added=%d err=%v", write.Added, err)
	}
	again := mustPlanM69(t, store, "peerpolis_json", parsed.Entries, PlaylistImportRequest{PlaylistID: write.PlaylistID})
	if again.WouldAdd() != 0 || again.DuplicatesInPlaylist != len(tracks) {
		t.Fatalf("second import add=%d dup=%d", again.WouldAdd(), again.DuplicatesInPlaylist)
	}

	// A self-contained export still reconstructs its rows when the original
	// library is gone: identity keys make the entries addable, not matchable.
	if err := store.DeletePlaylist(ctx, playlist.ID); err != nil {
		t.Fatalf("delete original: %v", err)
	}
	if err := store.DeletePlaylist(ctx, write.PlaylistID); err != nil {
		t.Fatalf("delete copy: %v", err)
	}
	emptyPlan := mustPlanM69(t, store, "peerpolis_json", parsed.Entries, PlaylistImportRequest{Name: "Restored"})
	if emptyPlan.WouldAdd() != len(tracks) || emptyPlan.IdentityOnly != len(tracks) {
		t.Fatalf("restore add=%d identity=%d", emptyPlan.WouldAdd(), emptyPlan.IdentityOnly)
	}
}

func TestM69ImportIsIdempotent(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "One", ArtistName: "Artist"}); err != nil {
		t.Fatalf("like: %v", err)
	}
	playlist, err := store.CreatePlaylist(ctx, "Pool", "")
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, playlist.ID, LibraryTrack{Title: "Two", ArtistName: "Artist"}); err != nil {
		t.Fatalf("add pool track: %v", err)
	}
	doc := m69PlaylistJSON([]string{
		m69SpotifyPlaylist("RR",
			m69SpotifyItem("Artist", "One", "Album", "spotify:track:1"),
			m69SpotifyItem("Artist", "Two", "Album", "spotify:track:2"),
		),
	})
	path := writeM69File(t, "Playlist1.json", doc)
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	source := parsed.Playlists[0]

	plan := mustPlanM69(t, store, "spotify", source.Entries, PlaylistImportRequest{Name: "RR"})
	prov := PlaylistImportProvenance{
		Source: "spotify", ExternalID: source.ExternalID, SourceName: source.Name,
		Fingerprint: source.Fingerprint, Detected: plan.Detected,
		Duplicates: plan.DuplicatesInFile, Unmatched: plan.Unmatched, IdentityOnly: plan.IdentityOnly,
	}
	write, err := store.ImportPlaylistTracksRecorded(ctx, PlaylistImportTarget{NewName: "RR"}, plan.AddTracks, prov)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if write.Added != 2 || !write.PlaylistCreated {
		t.Fatalf("first import added=%d created=%v", write.Added, write.PlaylistCreated)
	}
	link, found, err := store.LookupPlaylistImport(ctx, "spotify", source.ExternalID)
	if err != nil || !found || link.PlaylistID != write.PlaylistID {
		t.Fatalf("mapping found=%v link=%+v err=%v", found, link, err)
	}

	second := mustPlanM69(t, store, "spotify", source.Entries, PlaylistImportRequest{PlaylistID: link.PlaylistID})
	prov.Detected = second.Detected
	prov.Duplicates = second.DuplicatesInFile + second.DuplicatesInPlaylist
	prov.Unmatched = second.Unmatched
	write2, err := store.ImportPlaylistTracksRecorded(ctx, PlaylistImportTarget{PlaylistID: link.PlaylistID}, second.AddTracks, prov)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if write2.Added != 0 || second.DuplicatesInPlaylist != 2 {
		t.Fatalf("second import added=%d dup=%d", write2.Added, second.DuplicatesInPlaylist)
	}
	playlists, err := store.ListPlaylists(ctx)
	if err != nil {
		t.Fatalf("list playlists: %v", err)
	}
	if len(playlists) != 2 {
		t.Fatalf("playlist count = %d, want 2 (pool + RR)", len(playlists))
	}
	tracks, err := store.GetPlaylistTracks(ctx, link.PlaylistID)
	if err != nil || len(tracks) != 2 || tracks[0].Position != 0 || tracks[1].Position != 1 {
		t.Fatalf("tracks=%d err=%v", len(tracks), err)
	}
	var mappings int
	if err := store.db.SQL().QueryRowContext(ctx, `SELECT COUNT(1) FROM playlist_imports`).Scan(&mappings); err != nil {
		t.Fatalf("count mappings: %v", err)
	}
	if mappings != 1 {
		t.Fatalf("mapping rows = %d, want 1", mappings)
	}
	var duplicateEntries, addedEntries int
	if err := store.db.SQL().QueryRowContext(ctx,
		`SELECT duplicate_entries, added_entries FROM playlist_imports LIMIT 1`).Scan(&duplicateEntries, &addedEntries); err != nil {
		t.Fatalf("read provenance counters: %v", err)
	}
	if duplicateEntries != 2 || addedEntries != 0 {
		t.Fatalf("provenance duplicates=%d added=%d, want 2/0", duplicateEntries, addedEntries)
	}
}

func TestM69ImportProvenanceCascade(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	if _, _, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "One", ArtistName: "Artist"}); err != nil {
		t.Fatalf("like: %v", err)
	}
	doc := m69PlaylistJSON([]string{m69SpotifyPlaylist("RR", m69SpotifyItem("Artist", "One", "Album", "spotify:track:1"))})
	path := writeM69File(t, "Playlist1.json", doc)
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	source := parsed.Playlists[0]
	plan := mustPlanM69(t, store, "spotify", source.Entries, PlaylistImportRequest{Name: "RR"})
	prov := PlaylistImportProvenance{
		Source: "spotify", ExternalID: source.ExternalID, SourceName: source.Name,
		Fingerprint: source.Fingerprint, Detected: plan.Detected,
	}
	write, err := store.ImportPlaylistTracksRecorded(ctx, PlaylistImportTarget{NewName: "RR"}, plan.AddTracks, prov)
	if err != nil || write.Added != 1 {
		t.Fatalf("import: added=%d err=%v", write.Added, err)
	}
	if err := store.DeletePlaylist(ctx, write.PlaylistID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, found, err := store.LookupPlaylistImport(ctx, "spotify", source.ExternalID); err != nil || found {
		t.Fatalf("mapping survived cascade: found=%v err=%v", found, err)
	}
	plan2 := mustPlanM69(t, store, "spotify", source.Entries, PlaylistImportRequest{Name: "RR"})
	write2, err := store.ImportPlaylistTracksRecorded(ctx, PlaylistImportTarget{NewName: "RR"}, plan2.AddTracks, prov)
	if err != nil || !write2.PlaylistCreated || write2.Added != 1 {
		t.Fatalf("reimport created=%v added=%d err=%v", write2.PlaylistCreated, write2.Added, err)
	}
}

func TestM69UnmatchedReviewSample(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	entries := make([]ImportEntry, 0, 250)
	for i := 0; i < 250; i++ {
		entries = append(entries, ImportEntry{
			Index: i, Artist: "Nobody", Title: fmt.Sprintf("Unknown %d", i),
			Display: fmt.Sprintf("Nobody - Unknown %d", i), SourceKind: "spotify",
		})
	}
	plan := mustPlanM69(t, store, "spotify", entries, PlaylistImportRequest{AllowNoTarget: true})
	if plan.Unmatched != 250 || len(plan.UnmatchedEntries) != 200 {
		t.Fatalf("unmatched=%d samples=%d", plan.Unmatched, len(plan.UnmatchedEntries))
	}
	for i, sample := range plan.UnmatchedEntries {
		if sample.Index != i {
			t.Fatalf("sample %d index = %d", i, sample.Index)
		}
		if sample.Reason != "no_local_match" {
			t.Fatalf("sample %d reason = %q", i, sample.Reason)
		}
	}
	if len(plan.Entries) != 50 || !plan.EntriesTruncated {
		t.Fatalf("preview entries=%d truncated=%v", len(plan.Entries), plan.EntriesTruncated)
	}
}

func TestM69LikedFirstUnlocksPlaylistMatchesOnEmptyLibrary(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	liked := `{"tracks":[{"artist":"Ghost","album":"Album","track":"Song","uri":"spotify:track:g"}]}`
	playlists := m69PlaylistJSON([]string{m69SpotifyPlaylist("Later", m69SpotifyItem("Ghost", "Song", "Album", "spotify:track:g"))})
	likedPath := writeM69File(t, "YourLibrary.json", liked)
	playlistPath := writeM69File(t, "Playlist1.json", playlists)
	likedParsed, err := ParseImportSource(likedPath)
	if err != nil {
		t.Fatalf("parse liked: %v", err)
	}
	playlistParsed, err := ParseImportSource(playlistPath)
	if err != nil {
		t.Fatalf("parse playlists: %v", err)
	}
	before := mustPlanM69(t, store, "spotify", playlistParsed.Playlists[0].Entries, PlaylistImportRequest{AllowNoTarget: true})
	if before.WouldAdd() != 0 || before.Unmatched != 1 {
		t.Fatalf("empty library add=%d unmatched=%d", before.WouldAdd(), before.Unmatched)
	}
	likedPlan, err := PlanLikedImport(ctx, store, nil, "spotify", likedParsed.LikedEntries)
	if err != nil {
		t.Fatalf("plan liked: %v", err)
	}
	if likedPlan.IdentityOnly != 1 || likedPlan.WouldAdd() != 1 {
		t.Fatalf("liked plan identity=%d add=%d", likedPlan.IdentityOnly, likedPlan.WouldAdd())
	}
	if write, err := store.ImportLikedSongs(ctx, likedPlan.AddTracks); err != nil || write.Added != 1 {
		t.Fatalf("import liked added=%d err=%v", write.Added, err)
	}
	after := mustPlanM69(t, store, "spotify", playlistParsed.Playlists[0].Entries, PlaylistImportRequest{AllowNoTarget: true})
	if after.WouldAdd() != 1 || after.Unmatched != 0 {
		t.Fatalf("after likes add=%d unmatched=%d", after.WouldAdd(), after.Unmatched)
	}
}

func TestM69ImportNeverInventsMetadata(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	ctx := context.Background()
	playlists := m69PlaylistJSON([]string{m69SpotifyPlaylist("Unknowns", m69SpotifyItem("Nobody", "Nothing", "Nowhere", ""))})
	path := writeM69File(t, "Playlist1.json", playlists)
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	plan := mustPlanM69(t, store, "spotify", parsed.Playlists[0].Entries, PlaylistImportRequest{Name: "Unknowns"})
	if plan.WouldAdd() != 0 {
		t.Fatalf("would_add = %d", plan.WouldAdd())
	}
	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: "Unknowns"}, plan.AddTracks)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if write.Added != 0 || write.PlaylistCreated {
		t.Fatalf("empty playlist created=%v added=%d", write.PlaylistCreated, write.Added)
	}
	playlistsAfter, _ := store.ListPlaylists(ctx)
	if len(playlistsAfter) != 0 {
		t.Fatalf("playlists = %d, want 0", len(playlistsAfter))
	}

	liked := `{"tracks":[{"artist":"Nobody","album":"Nowhere","track":"Nothing","uri":"spotify:track:n"}]}`
	likedPath := writeM69File(t, "YourLibrary.json", liked)
	likedParsed, err := ParseImportSource(likedPath)
	if err != nil {
		t.Fatalf("parse liked: %v", err)
	}
	likedPlan, err := PlanLikedImport(ctx, store, nil, "spotify", likedParsed.LikedEntries)
	if err != nil {
		t.Fatalf("plan liked: %v", err)
	}
	if likedPlan.IdentityOnly != 1 || len(likedPlan.AddTracks) != 1 {
		t.Fatalf("liked identity=%d add=%d", likedPlan.IdentityOnly, len(likedPlan.AddTracks))
	}
	if _, err := store.ImportLikedSongs(ctx, likedPlan.AddTracks); err != nil {
		t.Fatalf("import liked: %v", err)
	}
	likedRows, err := store.ListLikedSongs(ctx, "", 10, 0)
	if err != nil || len(likedRows) != 1 {
		t.Fatalf("liked rows=%d err=%v", len(likedRows), err)
	}
	if likedRows[0].RecordingMBID != "" || likedRows[0].TrackKey != "track:nobody|nothing" {
		t.Fatalf("invented identity: %+v", likedRows[0].LibraryTrack)
	}
}

func TestM69TakeoutZipSafety(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "evil.csv")
	libraryCSV := "Video ID,Song Title,Album Title,Artist Name 1\nv1,Song,Album,Artist\n"
	path := writeM69Zip(t, "takeout.zip", map[string]string{
		"../../evil.csv":     "Video ID,Song Title,Album Title,Artist Name 1\nv9,Bad,Album,Artist\n",
		"/absolute.csv":      "Video ID,Song Title,Album Title,Artist Name 1\nv8,Bad,Album,Artist\n",
		"nested/archive.zip": "not a zip",
		"library.csv":        libraryCSV,
	})
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Source != "youtube_music" || len(parsed.LikedEntries) != 1 {
		t.Fatalf("source=%q liked=%d", parsed.Source, len(parsed.LikedEntries))
	}
	foundUnsafe := false
	for _, warning := range parsed.Warnings {
		if warning == "unsafe_member" {
			foundUnsafe = true
		}
	}
	if !foundUnsafe {
		t.Fatalf("warnings = %v", parsed.Warnings)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("archive extraction wrote outside the temp dir")
	}
}

func TestM69RejectsUnknownExports(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"unknown.json": `{"hello":"world"}`,
		"unknown.txt":  "just some prose\nwith lines\n",
		"unknown.csv":  "title,artist,album,duration,playlistName,trackId\na,b,c,1,d,e\n",
		"empty.json":   "",
		"invalid.json": `{"playlists": [`,
	}
	for name, content := range cases {
		path := writeM69File(t, name, content)
		if _, err := ParseImportSource(path); err == nil {
			t.Fatalf("%s was accepted", name)
		} else if _, ok := err.(*ImportError); !ok {
			t.Fatalf("%s error type = %T", name, err)
		}
	}
}

func TestM69ImportCSVAndEntryCaps(t *testing.T) {
	t.Parallel()
	var playlists []string
	for i := 0; i < ImportMaxPlaylists+1; i++ {
		playlists = append(playlists, m69SpotifyPlaylist(fmt.Sprintf("P%d", i)))
	}
	path := writeM69File(t, "Playlist1.json", m69PlaylistJSON(playlists))
	if _, err := ParseImportSource(path); err == nil {
		t.Fatal("201 playlists were accepted")
	}

	// A row wider than the column cap must be rejected.
	wide := make([]string, ImportMaxCSVColumns+1)
	for i := range wide {
		wide[i] = "x"
	}
	csvPath := writeM69File(t, "wide.csv", "a,b,c\n"+strings.Join(wide, ",")+"\n")
	if _, err := ParseImportSource(csvPath); err == nil {
		t.Fatal("oversized CSV columns were accepted")
	}
}

func TestM69ImportAdaptersHaveNoNetworkOrDaemonImports(t *testing.T) {
	t.Parallel()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	banned := []string{
		"net", "net/http", "net/url", "google.golang.org/grpc",
		"github.com/peerpolis/peerpolis-music/go/internal/daemon",
		"github.com/peerpolis/peerpolis-music/go/internal/metadata",
		"github.com/peerpolis/peerpolis-music/go/internal/resolvers",
	}
	files := []string{
		"import_adapters.go", "import_spotify.go", "import_youtube_takeout.go",
		"import_zip.go", "import_plan.go", "import_liked_store.go", "import_provenance_store.go",
	}
	for _, name := range files {
		data, readErr := os.ReadFile(filepath.Join(dir, name))
		if readErr != nil {
			t.Fatalf("read %s: %v", name, readErr)
		}
		for _, forbidden := range banned {
			if bytes.Contains(data, []byte(`"`+forbidden+`"`)) {
				t.Fatalf("%s imports forbidden package %q", name, forbidden)
			}
		}
	}
}
