package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// UI Milestone 57 command tests. Client-local by contract: the router runs with
// the daemon disabled and the tests assert that the import never reaches the
// network and never leaks the local path.

type m57Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM57Router(t *testing.T, cfg Config) (*Router, *int32) {
	t.Helper()
	base := t.TempDir()
	cfg.LogLevel = "error"
	cfg.ConfigDir = filepath.Join(base, "config")
	cfg.CacheDir = filepath.Join(base, "cache")
	cfg.DataDir = filepath.Join(base, "data")
	cfg.DisableDaemon = true
	var events int32
	r := NewRouter(cfg, func(string, string) { atomic.AddInt32(&events, 1) })
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, &events
}

func callM57(t *testing.T, r *Router, method string, req any) m57Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var env m57Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

func decodeM57[T any](t *testing.T, method string, env m57Envelope) T {
	t.Helper()
	if !env.OK {
		t.Fatalf("%s: ok=false code=%q error=%q", method, env.Code, env.Error)
	}
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("%s: decode data: %v", method, err)
	}
	return out
}

type m57ImportResponse struct {
	DryRun               bool   `json:"dry_run"`
	Format               string `json:"format"`
	DetectedEntries      int    `json:"detected_entries"`
	Matched              int    `json:"matched"`
	WouldAdd             int    `json:"would_add"`
	Added                int    `json:"added"`
	Duplicates           int    `json:"duplicates"`
	DuplicatesInFile     int    `json:"duplicates_in_file"`
	DuplicatesInPlaylist int    `json:"duplicates_in_playlist"`
	Unmatched            int    `json:"unmatched"`
	IdentityOnly         int    `json:"identity_only"`
	PlaylistID           string `json:"playlist_id"`
	PlaylistCreated      bool   `json:"playlist_created"`
	SuggestedName        string `json:"suggested_name"`
	MatchingLimited      bool   `json:"matching_limited"`
	Entries              []struct {
		Display   string `json:"display"`
		Action    string `json:"action"`
		MatchTier string `json:"match_tier"`
		Reason    string `json:"reason"`
	} `json:"entries"`
	UnmatchedEntries []struct {
		Display string `json:"display"`
		Reason  string `json:"reason"`
	} `json:"unmatched_entries"`
	Warnings []string `json:"warnings"`
}

func writeM57Playlist(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write playlist: %v", err)
	}
	return path
}

func TestM57ImportCommandContract(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	ctx := context.Background()

	if _, _, err := router.libraryStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID: "11111111111111111111111111111111",
		Title:         "Known Song",
		ArtistName:    "Known Artist",
		AlbumTitle:    "Known Album",
		DurationMS:    180000,
	}); err != nil {
		t.Fatalf("ToggleLikedSong: %v", err)
	}

	content := "#EXTM3U\n#PLAYLIST:Road Trip\n" +
		"#EXTINF:180,Known Artist - Known Song\npeerpolis://track/11111111111111111111111111111111\n" +
		"#EXTINF:180,Known Artist - Known Song\npeerpolis://track/11111111111111111111111111111111\n" +
		"#EXTINF:10,Unknown - Nothing\n/nowhere/Unknown - Nothing.flac\n"
	path := writeM57Playlist(t, "road.m3u8", content)

	preview := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       "Road Trip Import",
		"dry_run":    true,
	}))
	if !preview.DryRun || preview.WouldAdd != 1 || preview.DuplicatesInFile != 1 || preview.Unmatched != 1 {
		t.Fatalf("preview = %#v", preview)
	}
	if preview.SuggestedName != "Road Trip" {
		t.Fatalf("suggested = %q", preview.SuggestedName)
	}
	if playlists, err := router.libraryStore.ListPlaylists(ctx); err != nil || len(playlists) != 0 {
		t.Fatalf("dry run wrote playlists: %v %v", playlists, err)
	}

	targetless := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"dry_run":    true,
	}))
	if !targetless.DryRun || targetless.WouldAdd != 1 || targetless.SuggestedName != "Road Trip" {
		t.Fatalf("targetless preview = %#v", targetless)
	}
	if targetless.PlaylistID != "" {
		t.Fatalf("targetless preview returned a playlist id: %q", targetless.PlaylistID)
	}

	commit := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       "Road Trip Import",
		"dry_run":    false,
	}))
	if commit.Added != 1 || !commit.PlaylistCreated || commit.PlaylistID == "" {
		t.Fatalf("commit = %#v", commit)
	}
	if commit.Matched != 2 || commit.Duplicates != 1 || commit.Unmatched != 1 {
		t.Fatalf("commit counts = %#v", commit)
	}
	if commit.DetectedEntries != commit.Added+commit.Duplicates+commit.Unmatched {
		t.Fatalf("count invariant broken: %#v", commit)
	}
	tracks, err := router.libraryStore.GetPlaylistTracks(ctx, commit.PlaylistID)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("tracks = %#v, %v", tracks, err)
	}
	before, err := router.libraryStore.GetPlaylist(ctx, commit.PlaylistID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}

	second := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path":  path,
		"playlist_id": commit.PlaylistID,
		"dry_run":     false,
	}))
	if second.Added != 0 || second.PlaylistCreated || second.Duplicates == 0 {
		t.Fatalf("re-import = %#v", second)
	}
	after, err := router.libraryStore.GetPlaylist(ctx, commit.PlaylistID)
	if err != nil {
		t.Fatalf("GetPlaylist after: %v", err)
	}
	if after.UpdatedAtUnix != before.UpdatedAtUnix || after.TrackCount != before.TrackCount {
		t.Fatalf("re-import changed the playlist: %#v -> %#v", before, after)
	}

	missing := callM57(t, router, "library.playlists.import", map[string]any{
		"local_path":  path,
		"playlist_id": "does-not-exist",
	})
	if missing.OK || missing.Code != "playlist_not_found" {
		t.Fatalf("missing target = %#v", missing)
	}
}

func TestM57ImportNoNetworkForFileURLs(t *testing.T) {
	t.Parallel()
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	router, _ := startM57Router(t, Config{
		OfflineMode: false,
		Endpoints: metadata.Endpoints{
			MusicBrainz:     server.URL,
			CoverArtArchive: server.URL,
			ListenBrainz:    server.URL,
			LRCLIB:          server.URL,
			TheAudioDB:      server.URL,
			FanartTV:        server.URL,
			LastFM:          server.URL,
			Deezer:          server.URL,
			AcoustID:        server.URL,
		},
	})
	path := writeM57Playlist(t, "urls.m3u8", "#EXTM3U\n"+
		"#EXTINF:1,http://example.invalid/display?token=display-secret\n"+
		"#PLAYLIST:http://example.invalid/name?token=name-secret\n"+
		"http://example.invalid/stream?token=secret\n"+
		"https://example.invalid/two\n"+
		"magnet:?xt=urn:btih:deadbeef\n"+
		"ftp://example.invalid/file.flac\n"+
		"file:///home/user/music.flac\n")

	before := requests.Load()
	resp := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       "URLs",
		"dry_run":    true,
	}))
	after := requests.Load()
	if after != before {
		t.Fatalf("import made %d network requests", after-before)
	}
	if resp.Unmatched != 5 || resp.WouldAdd != 0 {
		t.Fatalf("url-only preview = %#v", resp)
	}
	for _, entry := range resp.UnmatchedEntries {
		if entry.Reason != "url_not_fetched" {
			t.Fatalf("unmatched reason = %q", entry.Reason)
		}
		if strings.Contains(entry.Display, "secret") || strings.Contains(entry.Display, "http") {
			t.Fatalf("unmatched sample echoed a URL: %q", entry.Display)
		}
	}
	for _, entry := range resp.Entries {
		if entry.Action != "unmatched" || entry.Reason != "url_not_fetched" {
			t.Fatalf("entry = %#v", entry)
		}
		if strings.Contains(entry.Display, "secret") || strings.Contains(entry.Display, "http") {
			t.Fatalf("entry preview echoed a URL: %q", entry.Display)
		}
	}
	if resp.SuggestedName != "" && strings.Contains(resp.SuggestedName, "http") {
		t.Fatalf("suggested name echoed a URL: %q", resp.SuggestedName)
	}
}

func TestM57ImportCommandRejectsUnknownAndOversizedPayloads(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	path := writeM57Playlist(t, "ok.m3u8", "#EXTM3U\n#EXTINF:1,A - B\n/nowhere/A - B.flac\n")

	cases := []struct {
		name string
		req  map[string]any
		code string
	}{
		{"missing path", map[string]any{"name": "X"}, "invalid_argument"},
		{"both targets", map[string]any{"local_path": path, "name": "X", "playlist_id": "Y"}, "invalid_target"},
		{"no target", map[string]any{"local_path": path}, "invalid_target"},
		{"content uri", map[string]any{"local_path": "content://media/1", "name": "X"}, "unsupported_path"},
		{"relative path", map[string]any{"local_path": "relative.m3u", "name": "X"}, "unsupported_path"},
		{"bad format", map[string]any{"local_path": path, "name": "X", "format": "xml"}, "invalid_argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := callM57(t, router, "library.playlists.import", tc.req)
			if env.OK || env.Code != tc.code {
				t.Fatalf("code = %q error=%q, want %q", env.Code, env.Error, tc.code)
			}
		})
	}

	huge := strings.Repeat("x", library.PlaylistImportMaxRequestBytes+1024)
	env := callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       huge,
	})
	if env.OK || env.Code != "invalid_argument" {
		t.Fatalf("oversized request = %q %q", env.Code, env.Error)
	}

	unknown := callM57(t, router, "library.playlists.importNope", map[string]any{})
	if unknown.OK || !strings.Contains(unknown.Error, "unknown method: library.playlists.importNope") {
		t.Fatalf("unknown method = %#v", unknown)
	}
}

func TestM57ImportErrorsDoNotLeakPaths(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	dir := t.TempDir()
	missing := filepath.Join(dir, "secret-name.m3u8")
	env := callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": missing,
		"name":       "X",
		"dry_run":    true,
	})
	if env.OK || env.Code != "file_not_found" {
		t.Fatalf("missing file = %#v", env)
	}
	if strings.Contains(env.Error, dir) || strings.Contains(env.Error, "secret-name") {
		t.Fatalf("error leaked the path: %q", env.Error)
	}
}

func TestM57ImportEmitsEventOnlyWhenChanged(t *testing.T) {
	t.Parallel()
	router, events := startM57Router(t, Config{OfflineMode: true})
	path := writeM57Playlist(t, "one.m3u8", "#EXTM3U\n#EXTINF:1,A - B\n/nowhere/A - B.flac\n")
	if resp := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       "Empty",
		"dry_run":    false,
	})); resp.Added != 0 || resp.PlaylistCreated {
		t.Fatalf("all-unmatched commit = %#v", resp)
	}
	if got := atomic.LoadInt32(events); got != 0 {
		t.Fatalf("all-unmatched import emitted %d events", got)
	}

	content := fmt.Sprintf("#EXTM3U\n#EXTINF:1,A - B\npeerpolis://track/track:a|b\n")
	path = writeM57Playlist(t, "two.m3u8", content)
	if resp := decodeM57[m57ImportResponse](t, "library.playlists.import", callM57(t, router, "library.playlists.import", map[string]any{
		"local_path": path,
		"name":       "One",
		"dry_run":    false,
	})); resp.Added != 1 {
		t.Fatalf("identity-only commit = %#v", resp)
	}
	if got := atomic.LoadInt32(events); got != 1 {
		t.Fatalf("expected exactly one library.updated event, got %d", got)
	}
}
