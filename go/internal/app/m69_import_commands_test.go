package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type m69PreviewResponse struct {
	Source            string `json:"source"`
	Format            string `json:"format"`
	SourceFingerprint string `json:"source_fingerprint"`
	Liked             *struct {
		Detected     int `json:"detected"`
		Matched      int `json:"matched"`
		New          int `json:"new"`
		Duplicates   int `json:"duplicates"`
		IdentityOnly int `json:"identity_only"`
	} `json:"liked"`
	Playlists []struct {
		Index                int    `json:"index"`
		ExternalID           string `json:"external_id"`
		Name                 string `json:"name"`
		MappedPlaylistID     string `json:"mapped_playlist_id"`
		Detected             int    `json:"detected"`
		Matched              int    `json:"matched"`
		WouldAdd             int    `json:"would_add"`
		DuplicatesInFile     int    `json:"duplicates_in_file"`
		DuplicatesInPlaylist int    `json:"duplicates_in_playlist"`
		Unmatched            int    `json:"unmatched"`
		Fingerprint          string `json:"fingerprint"`
	} `json:"playlists"`
	Totals struct {
		Detected  int `json:"detected"`
		WouldAdd  int `json:"would_add"`
		Unmatched int `json:"unmatched"`
	} `json:"totals"`
}

type m69ApplyResponse struct {
	Source string `json:"source"`
	Entity string `json:"entity"`
	Liked  *struct {
		Detected   int `json:"detected"`
		Added      int `json:"added"`
		Duplicates int `json:"duplicates"`
	} `json:"liked"`
	Results []struct {
		Index                int    `json:"index"`
		Name                 string `json:"name"`
		PlaylistID           string `json:"playlist_id"`
		PlaylistCreated      bool   `json:"playlist_created"`
		AlreadyMapped        bool   `json:"already_mapped"`
		Detected             int    `json:"detected"`
		Added                int    `json:"added"`
		DuplicatesInPlaylist int    `json:"duplicates_in_playlist"`
		Status               string `json:"status"`
		ErrorCode            string `json:"error_code"`
	} `json:"results"`
	Totals struct {
		Added     int `json:"would_add"`
		Unmatched int `json:"unmatched"`
	} `json:"totals"`
}

func writeM69AppFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func m69SpotifyDoc(items ...string) string {
	return `{"playlists":[{"name":"RR","lastModifiedDate":"2025-07-31","collaborators":[],"items":[` +
		strings.Join(items, ",") + `]}]}`
}

func m69Item(title string) string {
	return `{"track":{"trackName":"` + title + `","artistName":"Artist","albumName":"Album","trackUri":"spotify:track:` + title + `"},"episode":null,"audiobook":null,"localTrack":null}`
}

func TestM69ImportPreviewAndApplyCommandContract(t *testing.T) {
	router, _ := startM57Router(t, Config{})
	ctx := context.Background()
	store := router.libraryStore
	if _, _, err := store.ToggleLikedSong(ctx, library.LibraryTrack{Title: "One", ArtistName: "Artist"}); err != nil {
		t.Fatalf("like: %v", err)
	}
	pool, err := store.CreatePlaylist(ctx, "Pool", "")
	if err != nil {
		t.Fatalf("create pool: %v", err)
	}
	if _, err := store.AddTrackToPlaylist(ctx, pool.ID, library.LibraryTrack{Title: "Two", ArtistName: "Artist"}); err != nil {
		t.Fatalf("add pool track: %v", err)
	}
	path := writeM69AppFile(t, "Playlist1.json", m69SpotifyDoc(m69Item("One"), m69Item("Two"), m69Item("Nobody")))

	preview := decodeM57[m69PreviewResponse](t, "library.import.preview", callM57(t, router, "library.import.preview", map[string]any{
		"local_path": path, "entity": "auto", "all": true,
	}))
	if preview.Source != "spotify" || len(preview.Playlists) != 1 {
		t.Fatalf("preview source=%q playlists=%d", preview.Source, len(preview.Playlists))
	}
	if preview.Playlists[0].Detected != 3 || preview.Playlists[0].WouldAdd != 2 ||
		preview.Playlists[0].DuplicatesInPlaylist != 0 || preview.Playlists[0].Unmatched != 1 {
		t.Fatalf("preview playlist = %+v", preview.Playlists[0])
	}
	if preview.SourceFingerprint == "" || preview.Playlists[0].Fingerprint == "" {
		t.Fatal("fingerprints are empty")
	}

	apply := decodeM57[m69ApplyResponse](t, "library.import.apply", callM57(t, router, "library.import.apply", map[string]any{
		"local_path": path, "entity": "playlists", "playlist_indices": []int{0},
		"expected_source_fingerprint": preview.SourceFingerprint,
	}))
	if len(apply.Results) != 1 || apply.Results[0].Added != 2 || !apply.Results[0].PlaylistCreated {
		t.Fatalf("apply results = %+v", apply.Results)
	}
	playlistID := apply.Results[0].PlaylistID
	if playlistID == "" {
		t.Fatal("apply returned no playlist id")
	}

	secondPreview := decodeM57[m69PreviewResponse](t, "library.import.preview", callM57(t, router, "library.import.preview", map[string]any{
		"local_path": path, "entity": "playlists", "all": true,
	}))
	if secondPreview.Playlists[0].MappedPlaylistID != playlistID {
		t.Fatalf("mapped playlist = %q, want %q", secondPreview.Playlists[0].MappedPlaylistID, playlistID)
	}
	if secondPreview.Playlists[0].WouldAdd != 0 || secondPreview.Playlists[0].DuplicatesInPlaylist != 2 {
		t.Fatalf("second preview = %+v", secondPreview.Playlists[0])
	}
	secondApply := decodeM57[m69ApplyResponse](t, "library.import.apply", callM57(t, router, "library.import.apply", map[string]any{
		"local_path": path, "entity": "playlists", "playlist_indices": []int{0},
	}))
	if secondApply.Results[0].Added != 0 || !secondApply.Results[0].AlreadyMapped {
		t.Fatalf("second apply = %+v", secondApply.Results[0])
	}
	playlists, err := store.ListPlaylists(ctx)
	if err != nil || len(playlists) != 2 {
		t.Fatalf("playlists=%d err=%v", len(playlists), err)
	}

	exportPath := filepath.Join(t.TempDir(), "saved.m3u8")
	rawExport := router.Call(ctx, "library.playlists.exportSave", []byte(`{"playlist_id":"`+playlistID+`","format":"m3u","path":"`+exportPath+`"}`))
	var exportEnv m57Envelope
	if err := json.Unmarshal(rawExport, &exportEnv); err != nil || !exportEnv.OK {
		t.Fatalf("exportSave failed: %s", string(rawExport))
	}
	if strings.Contains(string(rawExport), filepath.Dir(exportPath)) {
		t.Fatalf("exportSave echoed the absolute path: %s", string(rawExport))
	}
	saved, err := os.ReadFile(exportPath)
	if err != nil || !strings.HasPrefix(string(saved), "#EXTM3U\n") {
		t.Fatalf("saved export: %v %q", err, string(saved))
	}
	if strings.Contains(string(saved), "cover_path") {
		t.Fatalf("saved export contains cover_path: %s", string(saved))
	}

	// A changed file is rejected before any write.
	changedPath := writeM69AppFile(t, "Playlist2.json", m69SpotifyDoc(m69Item("One")))
	env := callM57(t, router, "library.import.apply", map[string]any{
		"local_path": changedPath, "entity": "playlists", "playlist_indices": []int{0},
		"expected_source_fingerprint": "sha256:deadbeef",
	})
	if env.OK || env.Code != "file_changed" {
		t.Fatalf("file_changed got ok=%v code=%q", env.OK, env.Code)
	}
}

func TestM69LikedApplyCommand(t *testing.T) {
	router, _ := startM57Router(t, Config{})
	path := writeM69AppFile(t, "YourLibrary.json",
		`{"tracks":[{"artist":"Ghost","album":"Album","track":"Song","uri":"spotify:track:g"}]}`)
	first := decodeM57[m69ApplyResponse](t, "library.import.apply", callM57(t, router, "library.import.apply", map[string]any{
		"local_path": path, "entity": "liked",
	}))
	if first.Liked == nil || first.Liked.Added != 1 || first.Liked.Detected != 1 {
		t.Fatalf("liked apply = %+v", first.Liked)
	}
	second := decodeM57[m69ApplyResponse](t, "library.import.apply", callM57(t, router, "library.import.apply", map[string]any{
		"local_path": path, "entity": "liked",
	}))
	if second.Liked == nil || second.Liked.Added != 0 || second.Liked.Duplicates != 1 {
		t.Fatalf("second liked apply = %+v", second.Liked)
	}
}

func TestM69ExportSaveCommandContract(t *testing.T) {
	router, _ := startM57Router(t, Config{})
	ctx := context.Background()
	playlist, err := router.libraryStore.CreatePlaylist(ctx, "Saved", "")
	if err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	dir := t.TempDir()
	existing := filepath.Join(dir, "exists.m3u8")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write existing: %v", err)
	}
	check := func(body map[string]any, wantCode string) {
		t.Helper()
		env := callM57(t, router, "library.playlists.exportSave", body)
		if env.OK || env.Code != wantCode {
			t.Fatalf("exportSave code=%q want %q error=%q", env.Code, wantCode, env.Error)
		}
	}
	check(map[string]any{"playlist_id": playlist.ID, "format": "m3u", "path": existing}, "file_exists")
	check(map[string]any{"playlist_id": playlist.ID, "format": "m3u", "path": dir}, "unsafe_path")
	check(map[string]any{"playlist_id": playlist.ID, "format": "m3u", "path": "/"}, "unsafe_path")
	check(map[string]any{"playlist_id": playlist.ID, "format": "m3u", "path": "relative.m3u8"}, "unsafe_path")
	check(map[string]any{"playlist_id": "missing", "format": "m3u", "path": filepath.Join(dir, "ok.m3u8")}, "playlist_not_found")

	if os.Geteuid() != 0 {
		readOnly := filepath.Join(t.TempDir(), "readonly")
		if err := os.MkdirAll(readOnly, 0o555); err != nil {
			t.Fatalf("mkdir readonly: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
		check(map[string]any{"playlist_id": playlist.ID, "format": "m3u", "path": filepath.Join(readOnly, "x.m3u8")}, "save_failed")
	}
}

func TestM69ImportErrorsDoNotLeakPaths(t *testing.T) {
	router, _ := startM57Router(t, Config{})
	dir := t.TempDir()
	secret := filepath.Join(dir, "private", "export.json")
	env := callM57(t, router, "library.import.preview", map[string]any{"local_path": secret})
	if env.OK {
		t.Fatal("missing file was accepted")
	}
	payload := env.Error
	if strings.Contains(payload, dir) || strings.Contains(payload, "private") {
		t.Fatalf("error leaked a path: %q", payload)
	}
	bad := writeM69AppFile(t, "bad.json", `{"hello":"world"}`)
	env = callM57(t, router, "library.import.preview", map[string]any{"local_path": bad})
	if env.OK || env.Code != "unsupported_source" {
		t.Fatalf("unsupported export code=%q", env.Code)
	}
	env = callM57(t, router, "library.import.apply", map[string]any{
		"local_path": bad, "entity": "playlists", "playlist_indices": []int{0},
	})
	if env.OK {
		t.Fatal("apply accepted an unsupported export")
	}
}
