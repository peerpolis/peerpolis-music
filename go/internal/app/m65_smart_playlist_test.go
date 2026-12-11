package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// UI Milestone 65 command tests. All commands are client-local: the router runs
// with the daemon disabled and every test uses a temp SQLite database.

type m65Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM65Router(t *testing.T) *Router {
	t.Helper()
	base := t.TempDir()
	cfg := Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
		Endpoints:     metadata.Endpoints{},
	}
	router := NewRouter(cfg, func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(router.Stop)
	// Deterministic "now" for day-window rules.
	fixed := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	router.libraryStore.WithClock(func() time.Time { return fixed })
	return router
}

func callM65(t *testing.T, r *Router, method string, req any) m65Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var env m65Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

func decodeM65[T any](t *testing.T, method string, env m65Envelope) T {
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

func m65Like(t *testing.T, r *Router, key, title, artistMBID, artist, albumMBID, album, tier string, likedAt time.Time) {
	t.Helper()
	if _, _, err := r.libraryStore.ToggleLikedSong(context.Background(), library.LibraryTrack{
		TrackKey:         key,
		Title:            title,
		ArtistMBID:       artistMBID,
		ArtistName:       artist,
		AlbumMBID:        albumMBID,
		AlbumTitle:       album,
		AvailabilityTier: tier,
		DurationMS:       180000,
	}); err != nil {
		t.Fatalf("like %s: %v", key, err)
	}
}

func m65CacheArtist(t *testing.T, r *Router, artistMBID string, genres ...string) {
	t.Helper()
	items := make([]map[string]any, 0, len(genres))
	for _, genre := range genres {
		items = append(items, map[string]any{"name": genre, "count": 1})
	}
	payload, _ := json.Marshal(map[string]any{"genres": items})
	now := time.Now().UTC().Unix()
	if _, err := r.db.SQL().ExecContext(context.Background(),
		`INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix)
		 VALUES (?, 'musicbrainz', 'artist', ?, '', '', ?, ?)
		 ON CONFLICT(cache_key) DO UPDATE SET payload_json = excluded.payload_json, expires_at_unix = excluded.expires_at_unix`,
		"mb:artist:"+artistMBID, string(payload), now, now+3600,
	); err != nil {
		t.Fatalf("cache artist %s: %v", artistMBID, err)
	}
}

func m65CacheReleaseYear(t *testing.T, r *Router, albumMBID, date string) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"first-release-date": date})
	now := time.Now().UTC().Unix()
	if _, err := r.db.SQL().ExecContext(context.Background(),
		`INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix)
		 VALUES (?, 'musicbrainz', 'release_group', ?, '', '', ?, ?)
		 ON CONFLICT(cache_key) DO UPDATE SET payload_json = excluded.payload_json, expires_at_unix = excluded.expires_at_unix`,
		"mb:release-group:"+albumMBID, string(payload), now, now+3600,
	); err != nil {
		t.Fatalf("cache release group %s: %v", albumMBID, err)
	}
}

func m65RecordPlay(t *testing.T, r *Router, key, title, artist string, playedAt time.Time) {
	t.Helper()
	// RecordPlay stamps s.now(); seed an explicit historical play instead.
	if _, err := r.db.SQL().ExecContext(context.Background(),
		`INSERT INTO play_history (track_key, title, artist_name, played_at_unix)
		 VALUES (?, ?, ?, ?)`,
		key, title, artist, playedAt.Unix(),
	); err != nil {
		t.Fatalf("record play %s: %v", key, err)
	}
}

func m65SmartRules(rules ...library.SmartRule) library.SmartRules {
	return library.SmartRules{V: 1, Match: "all", Limit: 50, Sort: "added_desc", Rules: rules}
}

type m65PlaylistTracks struct {
	Playlist library.PlaylistSummary `json:"playlist"`
	Tracks   []library.PlaylistTrack `json:"tracks"`
	Smart    *struct {
		Preview library.SmartPreview `json:"preview"`
		Rules   library.SmartRules   `json:"rules"`
	} `json:"smart"`
}

func TestM65SmartPlaylistRulesAndPreview(t *testing.T) {
	router := startM65Router(t)
	ctx := context.Background()

	m65CacheArtist(t, router, "art-jazz", "Jazz", "Bebop")
	m65CacheArtist(t, router, "art-rock", "Rock")
	m65CacheReleaseYear(t, router, "alb-1", "1995-03-01")
	m65CacheReleaseYear(t, router, "alb-2", "1998-07-01")
	m65CacheReleaseYear(t, router, "alb-3", "2010-01-01")

	m65Like(t, router, "k1", "Blue in Green", "art-jazz", "Miles", "alb-1", "Kind of Blue", "local", time.Now())
	m65Like(t, router, "k2", "So What", "art-jazz", "Miles", "alb-2", "Kind of Blue", "external", time.Now())
	m65Like(t, router, "k3", "Paranoid Android", "art-rock", "Radiohead", "alb-3", "OK Computer", "unknown", time.Now())
	m65Like(t, router, "k4", "Mystery", "", "Unknown", "", "", "unknown", time.Now())

	for _, key := range []string{"k1", "k2"} {
		if _, err := router.libraryStore.SetTrackRating(ctx, key, 5); err != nil {
			t.Fatalf("rate %s: %v", key, err)
		}
	}
	if _, err := router.libraryStore.SetTrackRating(ctx, "k3", 4); err != nil {
		t.Fatalf("rate k3: %v", err)
	}
	// k1 was played 100 days ago; k2/k3/k4 never played.
	m65RecordPlay(t, router, "k1", "Blue in Green", "Miles", time.Now().AddDate(0, 0, -100))

	folder := decodeM65[library.PlaylistFolder](t, "library.folders.create",
		callM65(t, router, "library.folders.create", map[string]any{"name": "Late night"}))

	rules := m65SmartRules(
		library.SmartRule{Field: "genre", Op: "eq", Value: "jazz"},
		library.SmartRule{Field: "year", Op: "between", Min: 1990, Max: 1999},
		library.SmartRule{Field: "rating", Op: "gte", Value: 5},
		library.SmartRule{Field: "last_played", Op: "older_than_days", Days: 30},
	)
	// UI clients send numbers; the DSL accepts both numbers and strings.
	rules.Rules[2].Value = 5

	preview := decodeM65[library.SmartPreview](t, "library.playlists.smart.preview",
		callM65(t, router, "library.playlists.smart.preview", map[string]any{"rules": rules}))
	if preview.Total != 4 {
		t.Fatalf("preview total = %d, want 4", preview.Total)
	}
	if preview.Matched != 1 {
		t.Fatalf("preview matched = %d, want 1 (only k1 is old enough)", preview.Matched)
	}
	if len(preview.Rules) != 4 {
		t.Fatalf("preview rules = %d, want 4", len(preview.Rules))
	}
	if preview.Rules[0].Matched != 2 || preview.Rules[0].Unknown != 1 {
		t.Fatalf("genre rule explanation = %+v, want matched 2 unknown 1", preview.Rules[0])
	}
	if preview.Rules[2].Unknown != 0 {
		t.Fatalf("rating unknown = %d, want 0 (unrated is a value)", preview.Rules[2].Unknown)
	}
	if preview.Rules[3].Unknown != 3 {
		t.Fatalf("last-played unknown = %d, want 3 never-played tracks", preview.Rules[3].Unknown)
	}

	created := decodeM65[library.PlaylistSummary](t, "library.playlists.smart.create",
		callM65(t, router, "library.playlists.smart.create", map[string]any{
			"name":        "Late-night jazz",
			"description": "Five stars, not played in 30 days",
			"folder_id":   folder.ID,
			"rules":       rules,
		}))
	if created.Kind != library.PlaylistKindSmart || created.FolderID != folder.ID {
		t.Fatalf("created smart playlist = %+v", created)
	}

	opened := decodeM65[m65PlaylistTracks](t, "library.playlists.tracks",
		callM65(t, router, "library.playlists.tracks", map[string]any{"playlist_id": created.ID}))
	if opened.Playlist.Kind != library.PlaylistKindSmart {
		t.Fatalf("opened kind = %q", opened.Playlist.Kind)
	}
	if opened.Playlist.TrackCount != 1 || len(opened.Tracks) != 1 {
		t.Fatalf("opened count=%d tracks=%d, want 1/1", opened.Playlist.TrackCount, len(opened.Tracks))
	}
	if opened.Tracks[0].TrackKey != "k1" || opened.Tracks[0].Rating != 5 {
		t.Fatalf("opened track = %+v, want k1 rated 5", opened.Tracks[0])
	}
	if opened.Smart == nil || opened.Smart.Preview.Matched != 1 {
		t.Fatalf("smart info missing or wrong: %+v", opened.Smart)
	}

	var stored int
	if err := router.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?`, created.ID,
	).Scan(&stored); err != nil {
		t.Fatalf("count smart tracks: %v", err)
	}
	if stored != 0 {
		t.Fatalf("smart playlist wrote %d playlist_tracks rows, want 0", stored)
	}

	// Creating a standard playlist row must never be possible on a smart id.
	guard := callM65(t, router, "library.playlists.addTrack", map[string]any{
		"playlist_id": created.ID,
		"track":       map[string]any{"track_key": "k1", "title": "Blue in Green", "artist_name": "Miles"},
	})
	if guard.OK || guard.Code != "playlist_not_static" {
		t.Fatalf("addTrack guard = ok=%v code=%q", guard.OK, guard.Code)
	}

	// Validator matrix: each unsupported shape fails closed with a stable code.
	cases := []struct {
		name string
		req  map[string]any
		want string
	}{
		{"unknown field", map[string]any{"rules": m65SmartRules(library.SmartRule{Field: "bpm", Op: "eq", Value: 120})}, "unsupported_rule"},
		{"wrong operator", map[string]any{"rules": m65SmartRules(library.SmartRule{Field: "genre", Op: "contains", Values: []string{"jazz"}})}, "unsupported_rule"},
		{"rating out of range", map[string]any{"rules": m65SmartRules(library.SmartRule{Field: "rating", Op: "gte", Value: 7})}, "invalid_rule"},
		{"nine rules", map[string]any{"rules": m65SmartRules(makeNineRules()...)}, "rule_too_complex"},
	}
	for _, tc := range cases {
		env := callM65(t, router, "library.playlists.smart.preview", tc.req)
		if env.OK || env.Code != tc.want {
			t.Fatalf("%s: ok=%v code=%q want %q", tc.name, env.OK, env.Code, tc.want)
		}
	}

	// Folder cycle guard and delete-to-root semantics.
	a := decodeM65[library.PlaylistFolder](t, "library.folders.create",
		callM65(t, router, "library.folders.create", map[string]any{"name": "A"}))
	b := decodeM65[library.PlaylistFolder](t, "library.folders.create",
		callM65(t, router, "library.folders.create", map[string]any{"name": "B", "parent_id": a.ID}))
	cycle := callM65(t, router, "library.folders.move", map[string]any{"folder_id": a.ID, "parent_id": b.ID})
	if cycle.OK || cycle.Code != "folder_cycle" {
		t.Fatalf("folder cycle = ok=%v code=%q", cycle.OK, cycle.Code)
	}
	if env := callM65(t, router, "library.folders.delete", map[string]any{"folder_id": folder.ID}); !env.OK {
		t.Fatalf("delete folder: %s", env.Error)
	}
	moved := decodeM65[m65PlaylistTracks](t, "library.playlists.tracks",
		callM65(t, router, "library.playlists.tracks", map[string]any{"playlist_id": created.ID}))
	if moved.Playlist.FolderID != "" {
		t.Fatalf("playlist folder after delete = %q, want root", moved.Playlist.FolderID)
	}

	// Export evaluates the smart playlist instead of exporting an empty snapshot.
	export := decodeM65[struct {
		Content string `json:"content"`
	}](t, "library.playlists.export", callM65(t, router, "library.playlists.export", map[string]any{
		"playlist_id": created.ID,
		"format":      "m3u",
	}))
	if !strings.Contains(export.Content, "k1") {
		t.Fatalf("smart export missing k1: %q", export.Content)
	}
}

func makeNineRules() []library.SmartRule {
	out := make([]library.SmartRule, 9)
	for i := range out {
		out[i] = library.SmartRule{Field: "genre", Op: "eq", Value: "jazz"}
	}
	return out
}

func TestM65SmartPlaylistUpdatesOnLibraryChange(t *testing.T) {
	router := startM65Router(t)
	ctx := context.Background()

	m65CacheArtist(t, router, "art-jazz", "Jazz")
	m65CacheReleaseYear(t, router, "alb-1", "1995-03-01")
	m65Like(t, router, "k1", "Blue in Green", "art-jazz", "Miles", "alb-1", "Kind of Blue", "local", time.Now())
	if _, err := router.libraryStore.SetTrackRating(ctx, "k1", 5); err != nil {
		t.Fatalf("rate k1: %v", err)
	}

	created := decodeM65[library.PlaylistSummary](t, "library.playlists.smart.create",
		callM65(t, router, "library.playlists.smart.create", map[string]any{
			"name": "Jazz fives",
			"rules": m65SmartRules(
				library.SmartRule{Field: "genre", Op: "eq", Value: "jazz"},
				library.SmartRule{Field: "rating", Op: "gte", Value: 5},
			),
		}))

	open := func() m65PlaylistTracks {
		return decodeM65[m65PlaylistTracks](t, "library.playlists.tracks",
			callM65(t, router, "library.playlists.tracks", map[string]any{"playlist_id": created.ID}))
	}

	first := open()
	if first.Playlist.TrackCount != 1 {
		t.Fatalf("first open count = %d, want 1", first.Playlist.TrackCount)
	}
	updatedBefore := first.Playlist.UpdatedAtUnix

	m65CacheArtist(t, router, "art-jazz-2", "Jazz")
	m65CacheReleaseYear(t, router, "alb-2", "2001-01-01")
	m65Like(t, router, "k2", "Naima", "art-jazz-2", "Coltrane", "alb-2", "Giant Steps", "local", time.Now())
	if _, err := router.libraryStore.SetTrackRating(ctx, "k2", 5); err != nil {
		t.Fatalf("rate k2: %v", err)
	}

	second := open()
	if second.Playlist.TrackCount != 2 || len(second.Tracks) != 2 {
		t.Fatalf("after library change count=%d tracks=%d, want 2/2", second.Playlist.TrackCount, len(second.Tracks))
	}
	if second.Playlist.UpdatedAtUnix != updatedBefore {
		t.Fatalf("playlist updated_at changed on evaluation: %d -> %d", updatedBefore, second.Playlist.UpdatedAtUnix)
	}
	var stored int
	if err := router.db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?`, created.ID,
	).Scan(&stored); err != nil {
		t.Fatalf("count smart tracks: %v", err)
	}
	if stored != 0 {
		t.Fatalf("smart playlist wrote %d rows, want 0", stored)
	}

	// Un-liking removes the track from the universe without touching the rules.
	if _, _, err := router.libraryStore.ToggleLikedSong(ctx, library.LibraryTrack{
		TrackKey: "k1", Title: "Blue in Green", ArtistName: "Miles",
	}); err != nil {
		t.Fatalf("unlike k1: %v", err)
	}
	third := open()
	if third.Playlist.TrackCount != 1 || len(third.Tracks) != 1 || third.Tracks[0].TrackKey != "k2" {
		t.Fatalf("after unlike count=%d tracks=%+v, want only k2", third.Playlist.TrackCount, third.Tracks)
	}
}

func TestM65QueueReorderPlayNextSave(t *testing.T) {
	router := startM65Router(t)

	folder := decodeM65[library.PlaylistFolder](t, "library.folders.create",
		callM65(t, router, "library.folders.create", map[string]any{"name": "Queue"}))

	snapshot := []map[string]any{
		{"track_key": "t1", "title": "One", "artist_name": "Artist"},
		{"track_key": "t2", "title": "Two", "artist_name": "Artist"},
		{"track_key": "t3", "title": "Three", "artist_name": "Artist"},
	}
	saved := decodeM65[struct {
		PlaylistID      string `json:"playlist_id"`
		PlaylistCreated bool   `json:"playlist_created"`
		Added           int    `json:"added"`
	}](t, "playback.queue.saveAsPlaylist", callM65(t, router, "playback.queue.saveAsPlaylist", map[string]any{
		"name":      "Queue — 2026-12-11 12:00",
		"folder_id": folder.ID,
		"tracks":    snapshot,
	}))
	if !saved.PlaylistCreated || saved.Added != 3 || saved.PlaylistID == "" {
		t.Fatalf("save queue = %+v", saved)
	}

	opened := decodeM65[m65PlaylistTracks](t, "library.playlists.tracks",
		callM65(t, router, "library.playlists.tracks", map[string]any{"playlist_id": saved.PlaylistID}))
	if len(opened.Tracks) != 3 {
		t.Fatalf("saved tracks = %d, want 3", len(opened.Tracks))
	}
	order := []string{opened.Tracks[0].TrackKey, opened.Tracks[1].TrackKey, opened.Tracks[2].TrackKey}
	if strings.Join(order, ",") != "t1,t2,t3" {
		t.Fatalf("saved order = %v, want t1,t2,t3", order)
	}
	if opened.Playlist.FolderID != folder.ID {
		t.Fatalf("saved folder = %q, want %q", opened.Playlist.FolderID, folder.ID)
	}

	empty := callM65(t, router, "playback.queue.saveAsPlaylist", map[string]any{"name": "Empty", "tracks": []any{}})
	if empty.OK || empty.Code != "queue_empty" {
		t.Fatalf("empty queue = ok=%v code=%q", empty.OK, empty.Code)
	}
	badFolder := callM65(t, router, "playback.queue.saveAsPlaylist", map[string]any{
		"name": "Nope", "folder_id": "missing", "tracks": snapshot,
	})
	if badFolder.OK || badFolder.Code != "folder_not_found" {
		t.Fatalf("bad folder = ok=%v code=%q", badFolder.OK, badFolder.Code)
	}

	tooMany := make([]map[string]any, 0, saveQueueMaxTracks+1)
	for i := 0; i <= saveQueueMaxTracks; i++ {
		tooMany = append(tooMany, map[string]any{"track_key": "x", "title": "x"})
	}
	over := callM65(t, router, "playback.queue.saveAsPlaylist", map[string]any{"name": "Huge", "tracks": tooMany})
	if over.OK || over.Code != "invalid_argument" {
		t.Fatalf("oversized queue = ok=%v code=%q", over.OK, over.Code)
	}
}

func TestM65QueueRestoresAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.db")

	db, err := library.Open(ctx, path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := library.NewPlaybackStateStore(db)
	session := library.PlaybackSession{
		SchemaVersion: library.PlaybackStateSchemaVersion,
		QueueKind:     library.PlaybackStateQueueKindContext,
		OrderCursor:   0,
		PlayOrder:     []int{0},
		CurrentIndex:  0,
		PositionMS:    42000,
		ContextTracks: []library.PlaybackTrack{
			{"track_key": "now", "title": "Now", "artist_name": "Artist"},
		},
		ManualQueue: []library.PlaybackTrack{
			{"track_key": "a", "title": "A", "artist_name": "Artist"},
			{"track_key": "b", "title": "B", "artist_name": "Artist"},
			{"track_key": "c", "title": "C", "artist_name": "Artist"},
		},
	}
	if _, err := store.Save(ctx, session, true); err != nil {
		t.Fatalf("save initial session: %v", err)
	}

	// A drag reorder (C to the top) is a pure list mutation; persist the result.
	session.ManualQueue = []library.PlaybackTrack{
		{"track_key": "c", "title": "C", "artist_name": "Artist"},
		{"track_key": "a", "title": "A", "artist_name": "Artist"},
		{"track_key": "b", "title": "B", "artist_name": "Artist"},
	}
	if _, err := store.Save(ctx, session, true); err != nil {
		t.Fatalf("save reordered session: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	reopened, err := library.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer reopened.Close()
	restored, present, reason, err := library.NewPlaybackStateStore(reopened).Get(ctx)
	if err != nil || !present || reason != "" {
		t.Fatalf("restore: present=%v reason=%q err=%v", present, reason, err)
	}
	if len(restored.ManualQueue) != 3 {
		t.Fatalf("restored manual queue = %d, want 3", len(restored.ManualQueue))
	}
	var keys []string
	for _, track := range restored.ManualQueue {
		keys = append(keys, strings.TrimSpace(fmt.Sprint(track["track_key"])))
	}
	if strings.Join(keys, ",") != "c,a,b" {
		t.Fatalf("restored order = %v, want c,a,b", keys)
	}
	if restored.PositionMS != 42000 || restored.CurrentIndex != 0 {
		t.Fatalf("restored cursor/position = %d/%d", restored.CurrentIndex, restored.PositionMS)
	}
}
