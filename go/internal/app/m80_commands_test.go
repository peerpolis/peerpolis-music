package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// UI Milestone 80 command tests: tag page navigation, entity chips, limits and
// injection safety. Every command is client-local; the daemon stays disabled.

type m80Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM80Router(t *testing.T, emitter func(string, string)) *Router {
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
	if emitter == nil {
		emitter = func(string, string) {}
	}
	router := NewRouter(cfg, emitter)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(router.Stop)
	return router
}

func callM80(t *testing.T, r *Router, method string, req any) m80Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var env m80Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

func decodeM80[T any](t *testing.T, env m80Envelope, method string) T {
	t.Helper()
	if !env.OK {
		t.Fatalf("%s failed: %s (%s)", method, env.Error, env.Code)
	}
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("%s: decode data: %v", method, err)
	}
	return out
}

func seedM80RouterData(t *testing.T, r *Router) {
	t.Helper()
	ctx := context.Background()
	statements := []struct {
		query string
		args  []any
	}{
		{
			`INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix)
			 VALUES ('mb:artist:artist-1', 'musicbrainz', 'artist', ?, '', '', 1000, 0)`,
			[]any{`{"id":"artist-1","name":"Blue Train","genres":[{"name":"Jazz Fusion","count":7}],"tags":[{"name":"ignored","count":9}]}`},
		},
		{
			`INSERT INTO followed_artists (artist_key, mbid, name, disambiguation, country, avatar_local_path, accent_hex, followed_at_unix)
			 VALUES ('artist-1', 'artist-1', 'Blue Train', '', 'GB', '', '#336699', 1000)`,
			nil,
		},
		{
			`INSERT INTO saved_albums (album_key, release_group_mbid, title, artist_mbid, artist_name,
			     release_type, release_date, cover_thumb_path, accent_hex, saved_at_unix)
			 VALUES ('rg-1', 'rg-1', 'Kind of Blue', 'artist-1', 'Blue Train', 'Album', '1959-08-17', '', '#336699', 1000)`,
			nil,
		},
		{
			`INSERT INTO liked_songs (track_key, recording_mbid, title, artist_mbid, artist_name,
			     album_mbid, album_title, duration_ms, cover_path, availability_tier, metadata_json, liked_at_unix)
			 VALUES ('track-1', 'rec-1', 'So What', 'artist-1', 'Blue Train', 'rg-1', 'Kind of Blue',
			     545000, '', 'local', '{"genres":["JAZZ_FUSION"]}', 1000)`,
			nil,
		},
	}
	for _, statement := range statements {
		if _, err := r.db.SQL().ExecContext(ctx, statement.query, statement.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func rebuildM80Router(t *testing.T, r *Router) library.HashtagRebuildReport {
	t.Helper()
	var last library.HashtagRebuildReport
	for i := 0; i < 20; i++ {
		env := callM80(t, r, "library.hashtags.rebuild", map[string]any{"limit": 100})
		last = decodeM80[library.HashtagRebuildReport](t, env, "library.hashtags.rebuild")
		if last.Done {
			return last
		}
	}
	t.Fatalf("rebuild did not finish: %+v", last)
	return last
}

func TestM80TagPageNavigation(t *testing.T) {
	var events []string
	router := startM80Router(t, func(eventType, _ string) { events = append(events, eventType) })
	seedM80RouterData(t, router)

	statusEnv := callM80(t, router, "library.hashtags.status", map[string]any{})
	status := decodeM80[library.HashtagStatus](t, statusEnv, "library.hashtags.status")
	if status.Built || !status.Stale {
		t.Fatalf("fresh index must be stale: %+v", status)
	}

	report := rebuildM80Router(t, router)
	if report.Entities < 3 {
		t.Fatalf("expected indexed entities, got %+v", report)
	}
	if !containsM80(events, "hashtags.indexed") {
		t.Fatalf("rebuild must emit hashtags.indexed, got %v", events)
	}
	status = decodeM80[library.HashtagStatus](t, callM80(t, router, "library.hashtags.status", map[string]any{}), "library.hashtags.status")
	if !status.Built || status.Stale || status.Tags == 0 {
		t.Fatalf("unexpected status after rebuild: %+v", status)
	}

	// The tag page is navigable: every row carries an id an entity page can open.
	pageEnv := callM80(t, router, "library.hashtags.page", map[string]any{"tag": "Jazz-Fusion"})
	page := decodeM80[library.HashtagPage](t, pageEnv, "library.hashtags.page")
	if page.Tag.Key != "jazzfusion" || page.Tag.Label != "Jazz Fusion" || !page.Tag.Known {
		t.Fatalf("unexpected tag identity: %+v", page.Tag)
	}
	if len(page.Artists) != 1 || page.Artists[0].MBID != "artist-1" || page.Artists[0].Name != "Blue Train" {
		t.Fatalf("artist group must be navigable: %+v", page.Artists)
	}
	if len(page.Albums) != 1 || page.Albums[0].ReleaseGroupMBID != "rg-1" || page.Albums[0].Title != "Kind of Blue" {
		t.Fatalf("album group must be navigable: %+v", page.Albums)
	}
	if len(page.Tracks) != 1 || page.Tracks[0].TrackKey != "track-1" || page.Tracks[0].RecordingMBID != "rec-1" {
		t.Fatalf("track group must be navigable: %+v", page.Tracks)
	}
	if page.Tracks[0].AlbumMBID != "rg-1" || page.Tracks[0].ArtistMBID != "artist-1" {
		t.Fatalf("track row lost its navigation ids: %+v", page.Tracks[0])
	}

	// Same canonical page for other spellings; unknown tags are an empty page.
	for _, spelling := range []string{"#jazz fusion", "JAZZFUSION", "jazz_fusion"} {
		alt := decodeM80[library.HashtagPage](t, callM80(t, router, "library.hashtags.page",
			map[string]any{"tag": spelling}), "library.hashtags.page")
		if alt.Tag.Key != page.Tag.Key || alt.Tag.TotalCount != page.Tag.TotalCount {
			t.Fatalf("Page(%q) resolved differently: %+v", spelling, alt.Tag)
		}
	}
	unknown := decodeM80[library.HashtagPage](t, callM80(t, router, "library.hashtags.page",
		map[string]any{"tag": "No Such Tag"}), "library.hashtags.page")
	if unknown.Tag.Known || len(unknown.Artists)+len(unknown.Albums)+len(unknown.Tracks) != 0 {
		t.Fatalf("unknown tag must be an empty page: %+v", unknown)
	}

	// Kind filtering returns only the requested group.
	onlyTracks := decodeM80[library.HashtagPage](t, callM80(t, router, "library.hashtags.page",
		map[string]any{"tag": "jazzfusion", "kinds": []string{"track"}}), "library.hashtags.page")
	if len(onlyTracks.Artists) != 0 || len(onlyTracks.Albums) != 0 || len(onlyTracks.Tracks) != 1 {
		t.Fatalf("kinds filter leaked groups: %+v", onlyTracks)
	}

	// Chips for the entities on an artist/album/track page.
	chipsEnv := callM80(t, router, "library.hashtags.forEntities", map[string]any{
		"entities": []map[string]any{
			{"kind": "artist", "id": "artist-1"},
			{"kind": "album", "id": "rg-1"},
			{"kind": "track", "id": "track-1"},
			{"kind": "track", "id": "not-in-library", "artist_mbid": "artist-1", "title": "Ghost", "artist_name": "Blue Train"},
		},
	})
	chips := decodeM80[struct {
		Entities []library.HashtagEntityTags `json:"entities"`
	}](t, chipsEnv, "library.hashtags.forEntities")
	if len(chips.Entities) != 4 {
		t.Fatalf("expected four chip answers, got %+v", chips.Entities)
	}
	for _, entity := range chips.Entities {
		if len(entity.Hashtags) == 0 || entity.Hashtags[0].Key != "jazzfusion" {
			t.Fatalf("unexpected chips for %s/%s: %+v", entity.Kind, entity.ID, entity.Hashtags)
		}
	}

	// Pagination and list ordering.
	listEnv := callM80(t, router, "library.hashtags.list", map[string]any{"limit": 1, "sort": "alpha"})
	list := decodeM80[struct {
		Tags   []library.HashtagSummary `json:"tags"`
		Total  int                      `json:"total"`
		Limit  int                      `json:"limit"`
		Offset int                      `json:"offset"`
		Sort   string                   `json:"sort"`
	}](t, listEnv, "library.hashtags.list")
	if len(list.Tags) != 1 || list.Total != 1 || list.Limit != 1 || list.Sort != "alpha" {
		t.Fatalf("unexpected list payload: %+v", list)
	}
	if list.Tags[0].Key != "jazzfusion" || list.Tags[0].TotalCount == 0 {
		t.Fatalf("unexpected list row: %+v", list.Tags[0])
	}
}

func TestM80HashtagInvalidTagAndLimits(t *testing.T) {
	router := startM80Router(t, nil)
	seedM80RouterData(t, router)
	rebuildM80Router(t, router)

	for _, invalid := range []string{"", "#", "a", "%", "_", "\u202e"} {
		env := callM80(t, router, "library.hashtags.page", map[string]any{"tag": invalid})
		if env.OK || env.Code != "invalid_tag" {
			t.Fatalf("tag %q must be invalid_tag, got ok=%v code=%q error=%q", invalid, env.OK, env.Code, env.Error)
		}
	}
	if env := callM80(t, router, "library.hashtags.page", map[string]any{}); env.Code != "invalid_tag" {
		t.Fatalf("missing tag must be invalid_tag, got %+v", env)
	}
	if env := callM80(t, router, "library.hashtags.page", map[string]any{"tag": "jazz", "kinds": []string{"playlist"}}); env.Code != "invalid_argument" {
		t.Fatalf("unknown kind must be invalid_argument, got %+v", env)
	}

	// Limits are clamped in the response, not trusted from the caller.
	page := decodeM80[library.HashtagPage](t, callM80(t, router, "library.hashtags.page",
		map[string]any{"tag": "jazzfusion", "limit": 9999, "offset": -7}), "library.hashtags.page")
	if page.Limit != library.HashtagMaxPageLimit || page.Offset != 0 {
		t.Fatalf("page limits not clamped: limit=%d offset=%d", page.Limit, page.Offset)
	}
	list := decodeM80[struct {
		Limit int `json:"limit"`
	}](t, callM80(t, router, "library.hashtags.list", map[string]any{"limit": 9999}), "library.hashtags.list")
	if list.Limit != library.HashtagMaxListLimit {
		t.Fatalf("list limit not clamped: %d", list.Limit)
	}

	// A batch larger than the cap is rejected, not silently truncated.
	entities := make([]map[string]any, 0, library.HashtagMaxEntityBatch+1)
	for i := 0; i <= library.HashtagMaxEntityBatch; i++ {
		entities = append(entities, map[string]any{"kind": "track", "id": "track-" + strings.Repeat("x", i+1)})
	}
	if env := callM80(t, router, "library.hashtags.forEntities", map[string]any{"entities": entities}); env.Code != "invalid_argument" {
		t.Fatalf("entity batch over the cap must fail, got %+v", env)
	}
	if env := callM80(t, router, "library.hashtags.forEntities", map[string]any{"entities": []map[string]any{
		{"kind": "track", "id": "track-1", "title": strings.Repeat("x", 600)},
	}}); env.Code != "invalid_argument" {
		t.Fatalf("over-long entity field must fail, got %+v", env)
	}
}

func TestM80HashtagInjectionAttemptsStayParameterized(t *testing.T) {
	router := startM80Router(t, nil)
	seedM80RouterData(t, router)
	rebuildM80Router(t, router)

	hostile := []string{
		"jazz'); DROP TABLE hashtags;--",
		"jazz' OR 1=1 --",
		"%",
		"_",
		"jazz%fusion",
		strings.Repeat("z", 4000),
	}
	for _, tag := range hostile {
		env := callM80(t, router, "library.hashtags.page", map[string]any{"tag": tag})
		if !env.OK && env.Code != "invalid_tag" {
			t.Fatalf("tag %q returned an unexpected error: %+v", tag, env)
		}
	}
	var tables int
	if err := router.db.SQL().QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN
		    ('hashtags', 'hashtag_links', 'hashtag_entity_refs', 'hashtag_dirty', 'hashtag_index_state')`,
	).Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 5 {
		t.Fatalf("hashtag index tables were damaged, found %d of 5", tables)
	}

	// The page for the valid prefix is unaffected by hostile input.
	page := decodeM80[library.HashtagPage](t, callM80(t, router, "library.hashtags.page",
		map[string]any{"tag": "jazzfusion"}), "library.hashtags.page")
	if !page.Tag.Known || page.Tag.TotalCount == 0 {
		t.Fatalf("index lost data after injection attempts: %+v", page.Tag)
	}
}

func TestM80HashtagLocalWritesRefreshChips(t *testing.T) {
	router := startM80Router(t, nil)
	seedM80RouterData(t, router)
	rebuildM80Router(t, router)

	// A newly liked local track with a curated-style local genre must appear in
	// the chips without a full rebuild, because the write path queues the entity.
	if _, err := router.db.SQL().ExecContext(context.Background(),
		`INSERT INTO liked_songs (track_key, recording_mbid, title, artist_mbid, artist_name,
		     album_mbid, album_title, duration_ms, cover_path, availability_tier, metadata_json, liked_at_unix)
		 VALUES ('track-2', 'rec-2', 'Blue in Green', 'artist-1', 'Blue Train', 'rg-1', 'Kind of Blue',
		     337000, '', 'local', '{"genres":["modal jazz"]}', 2000)`); err != nil {
		t.Fatalf("seed track: %v", err)
	}
	if _, err := router.db.SQL().ExecContext(context.Background(),
		`INSERT INTO hashtag_dirty (entity_kind, entity_id, queued_at_unix) VALUES ('track', 'track-2', 2000)`); err != nil {
		t.Fatalf("queue track: %v", err)
	}
	chips := decodeM80[struct {
		Entities []library.HashtagEntityTags `json:"entities"`
	}](t, callM80(t, router, "library.hashtags.forEntities", map[string]any{
		"entities": []map[string]any{{"kind": "track", "id": "track-2"}},
	}), "library.hashtags.forEntities")
	if len(chips.Entities) != 1 || len(chips.Entities[0].Hashtags) == 0 {
		t.Fatalf("new local track must expose its tag, got %+v", chips)
	}
	found := false
	for _, tag := range chips.Entities[0].Hashtags {
		if tag.Key == "modaljazz" && tag.Label == "modal jazz" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected modaljazz chip, got %+v", chips.Entities[0].Hashtags)
	}
}

func containsM80(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
