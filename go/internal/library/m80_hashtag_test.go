package library

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// UI Milestone 80 domain tests: deterministic extraction, dedupe, precedence,
// query safety, pagination, resumable rebuild and index maintenance.

func openM80Store(t *testing.T) (*HashtagStore, *DB) {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "m80.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewHashtagStore(db), db
}

func seedM80ArtistCache(t *testing.T, db *DB, mbid string, payload string) {
	t.Helper()
	if _, err := db.SQL().ExecContext(context.Background(),
		`INSERT INTO metadata_cache (cache_key, provider, entity_type, payload_json, etag, last_modified, fetched_at_unix, expires_at_unix)
		 VALUES (?, 'musicbrainz', 'artist', ?, '', '', 1000, 0)`,
		"mb:artist:"+mbid, payload,
	); err != nil {
		t.Fatalf("seed artist cache: %v", err)
	}
}

func seedM80LikedTrack(t *testing.T, db *DB, trackKey, recordingMBID, title, artistMBID, artistName, albumMBID, albumTitle, metadataJSON string) {
	t.Helper()
	if _, err := db.SQL().ExecContext(context.Background(),
		`INSERT INTO liked_songs (track_key, recording_mbid, title, artist_mbid, artist_name,
		    album_mbid, album_title, duration_ms, cover_path, availability_tier, metadata_json, liked_at_unix)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 180000, '', 'local', ?, 1000)`,
		trackKey, recordingMBID, title, artistMBID, artistName, albumMBID, albumTitle, metadataJSON,
	); err != nil {
		t.Fatalf("seed liked track: %v", err)
	}
}

func seedM80SavedAlbum(t *testing.T, db *DB, albumKey, rgMBID, title, artistMBID, artistName string) {
	t.Helper()
	if _, err := db.SQL().ExecContext(context.Background(),
		`INSERT INTO saved_albums (album_key, release_group_mbid, title, artist_mbid, artist_name,
		    release_type, release_date, cover_thumb_path, accent_hex, saved_at_unix)
		 VALUES (?, ?, ?, ?, ?, 'Album', '1999-05-01', '', '#336699', 1000)`,
		albumKey, rgMBID, title, artistMBID, artistName,
	); err != nil {
		t.Fatalf("seed saved album: %v", err)
	}
}

func seedM80FollowedArtist(t *testing.T, db *DB, artistKey, mbid, name string) {
	t.Helper()
	if _, err := db.SQL().ExecContext(context.Background(),
		`INSERT INTO followed_artists (artist_key, mbid, name, disambiguation, country, avatar_local_path, accent_hex, followed_at_unix)
		 VALUES (?, ?, ?, '', 'GB', '', '#336699', 1000)`,
		artistKey, mbid, name,
	); err != nil {
		t.Fatalf("seed followed artist: %v", err)
	}
}

func rebuildM80All(t *testing.T, store *HashtagStore) HashtagRebuildReport {
	t.Helper()
	var last HashtagRebuildReport
	for i := 0; i < 50; i++ {
		report, err := store.Rebuild(context.Background(), 100, false)
		if err != nil {
			t.Fatalf("rebuild: %v", err)
		}
		last = report
		if report.Done {
			return report
		}
	}
	t.Fatalf("rebuild did not finish: %+v", last)
	return last
}

func TestM80HashtagNormalization(t *testing.T) {
	cases := []struct {
		raw   string
		key   string
		label string
	}{
		{"Jazz Fusion", "jazzfusion", "Jazz Fusion"},
		{"jazz-fusion", "jazzfusion", "jazz-fusion"},
		{"#JazzFusion", "jazzfusion", "JazzFusion"},
		{"JAZZ_FUSION", "jazzfusion", "JAZZ_FUSION"},
		{"  ##Jazz   Fusion  ", "jazzfusion", "Jazz Fusion"},
		{"Café", "cafe", "Café"},
		{"R&B", "rb", "R&B"},
		{"Hip-Hop", "hiphop", "Hip-Hop"},
		{"AC/DC", "acdc", "AC/DC"},
		{"Музыка", "музыка", "Музыка"},
	}
	for _, tc := range cases {
		key, err := HashtagKey(tc.raw)
		if err != nil {
			t.Fatalf("HashtagKey(%q): %v", tc.raw, err)
		}
		if key != tc.key {
			t.Fatalf("HashtagKey(%q) = %q, want %q", tc.raw, key, tc.key)
		}
		label, err := SanitizeHashtagLabel(tc.raw)
		if err != nil {
			t.Fatalf("SanitizeHashtagLabel(%q): %v", tc.raw, err)
		}
		if label != tc.label {
			t.Fatalf("SanitizeHashtagLabel(%q) = %q, want %q", tc.raw, label, tc.label)
		}
	}

	invalid := []string{
		"",
		"#",
		"a",
		"..",
		strings.Repeat("x", 49),
		"\u202eabc",
		"jazz\x00fusion",
		"jazz\nfusion",
		strings.Repeat("x", 200),
	}
	for _, raw := range invalid {
		if _, err := HashtagKey(raw); err == nil {
			t.Fatalf("HashtagKey(%q) unexpectedly succeeded", raw)
		}
	}
}

func TestM80HashtagExtractionAndQuery(t *testing.T) {
	ctx := context.Background()
	store, db := openM80Store(t)

	seedM80ArtistCache(t, db, "artist-1",
		`{"id":"artist-1","name":"Blue Train","genres":[{"name":"Jazz Fusion","count":7},{"name":"Fusion","count":2}],"tags":[{"name":"ignored-tag","count":9}]}`)
	seedM80ArtistCache(t, db, "artist-2",
		`{"id":"artist-2","name":"Second Artist","genres":[],"tags":[{"name":"jazz-fusion","count":3}]}`)
	seedM80FollowedArtist(t, db, "artist-1", "artist-1", "Blue Train")
	seedM80SavedAlbum(t, db, "rg-1", "rg-1", "Kind of Blue", "artist-1", "Blue Train")
	seedM80LikedTrack(t, db, "track-1", "rec-1", "So What", "artist-1", "Blue Train", "rg-1", "Kind of Blue",
		`{"genres":["JAZZ_FUSION"]}`)
	seedM80LikedTrack(t, db, "track-2", "rec-2", "Freddie Freeloader", "artist-2", "Second Artist", "rg-2", "Second Album", `{}`)

	report := rebuildM80All(t, store)
	if report.Entities < 5 {
		t.Fatalf("expected artist+album+track entities, got %+v", report)
	}

	page, err := store.Page(ctx, "Jazz Fusion", nil, 50, 0)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if page.Tag.Key != "jazzfusion" || page.Tag.Label != "Jazz Fusion" {
		t.Fatalf("unexpected tag identity: %+v", page.Tag)
	}
	if !page.Tag.Known || page.Tag.ArtistCount != 2 || page.Tag.AlbumCount != 2 || page.Tag.TrackCount != 2 {
		t.Fatalf("unexpected counts: %+v", page.Tag)
	}
	if len(page.Artists) != 2 || len(page.Albums) != 2 || len(page.Tracks) != 2 {
		t.Fatalf("unexpected page rows: %+v", page)
	}
	if page.Artists[0].Name != "Blue Train" || page.Artists[1].Name != "Second Artist" {
		t.Fatalf("artists must be sorted by title: %+v", page.Artists)
	}
	for _, track := range page.Tracks {
		if track.TrackKey == "" || track.Title == "" || track.ArtistName == "" {
			t.Fatalf("track rows must be navigable: %+v", track)
		}
	}
	for _, album := range page.Albums {
		if album.ReleaseGroupMBID == "" || album.Title == "" {
			t.Fatalf("album rows must be navigable: %+v", album)
		}
	}

	// Any spelling resolves to the same page.
	for _, spelling := range []string{"#jazz-fusion", "JAZZFUSION", "jazz fusion"} {
		alt, err := store.Page(ctx, spelling, nil, 50, 0)
		if err != nil {
			t.Fatalf("Page(%q): %v", spelling, err)
		}
		if alt.Tag.Key != page.Tag.Key || alt.Tag.TotalCount != page.Tag.TotalCount {
			t.Fatalf("Page(%q) resolved differently: %+v", spelling, alt.Tag)
		}
	}

	// local_meta wins over the MusicBrainz genre for track-1, and both collapse
	// into a single link per entity.
	var source string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT source FROM hashtag_links WHERE tag_key = 'jazzfusion' AND entity_kind = 'track' AND entity_id = 'track-1'`,
	).Scan(&source); err != nil {
		t.Fatalf("query track link: %v", err)
	}
	if source != hashtagSourceLocalMeta {
		t.Fatalf("track link source = %q, want %q", source, hashtagSourceLocalMeta)
	}
	var links int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_links WHERE tag_key = 'jazzfusion' AND entity_kind = 'track' AND entity_id = 'track-1'`,
	).Scan(&links); err != nil {
		t.Fatalf("count track links: %v", err)
	}
	if links != 1 {
		t.Fatalf("expected one deduped link, got %d", links)
	}

	// Chips are ordered deterministically and capped.
	chips, err := store.HashtagsForEntities(ctx, []HashtagEntityQuery{
		{Kind: HashtagKindTrack, ID: "track-1"},
		{Kind: HashtagKindArtist, ID: "artist-1"},
		{Kind: HashtagKindAlbum, ID: "rg-1"},
	}, 12)
	if err != nil {
		t.Fatalf("HashtagsForEntities: %v", err)
	}
	if len(chips) != 3 {
		t.Fatalf("expected three chip answers, got %+v", chips)
	}
	for _, chip := range chips {
		if len(chip.Hashtags) == 0 || chip.Hashtags[0].Key != "jazzfusion" {
			t.Fatalf("unexpected chips for %s: %+v", chip.ID, chip)
		}
	}

	// List vocabulary: totals, kinds and deterministic order.
	summaries, total, err := store.ListHashtags(ctx, "", 40, 0, HashtagSortCount)
	if err != nil {
		t.Fatalf("ListHashtags: %v", err)
	}
	if total != 2 {
		t.Fatalf("expected two tags (jazzfusion, fusion), got %d: %+v", total, summaries)
	}
	if summaries[0].Key != "jazzfusion" || summaries[0].TotalCount != 6 {
		t.Fatalf("unexpected first tag: %+v", summaries[0])
	}
	if summaries[1].Key != "fusion" || summaries[1].TotalCount != 3 {
		t.Fatalf("unexpected second tag: %+v", summaries[1])
	}

	// Pagination.
	first, _, err := store.ListHashtags(ctx, "", 1, 0, HashtagSortAlpha)
	if err != nil || len(first) != 1 || first[0].Key != "fusion" {
		t.Fatalf("alpha pagination: %v %+v", err, first)
	}
	pageLimited, err := store.Page(ctx, "jazzfusion", []string{HashtagKindTrack}, 1, 0)
	if err != nil {
		t.Fatalf("Page limit: %v", err)
	}
	if len(pageLimited.Tracks) != 1 || !pageLimited.Truncated.Tracks {
		t.Fatalf("expected truncated track page, got %+v", pageLimited)
	}
	if len(pageLimited.Artists) != 0 || len(pageLimited.Albums) != 0 {
		t.Fatalf("kinds filter leaked other groups: %+v", pageLimited)
	}

	// Unknown but valid tag is an empty page, not an error.
	unknown, err := store.Page(ctx, "No Such Tag", nil, 50, 0)
	if err != nil {
		t.Fatalf("unknown tag page: %v", err)
	}
	if unknown.Tag.Known || unknown.Tag.TotalCount != 0 {
		t.Fatalf("unknown tag must be known=false: %+v", unknown.Tag)
	}
	if len(unknown.Artists)+len(unknown.Albums)+len(unknown.Tracks) != 0 {
		t.Fatalf("unknown tag must be empty: %+v", unknown)
	}

	// Invalid tags are rejected, not normalized into a wildcard.
	for _, invalid := range []string{"", "#", "a", "%", "_", "\u202e"} {
		if _, err := store.Page(ctx, invalid, nil, 50, 0); err == nil {
			t.Fatalf("Page(%q) unexpectedly succeeded", invalid)
		}
	}

	// Curated links are reserved and survive re-derivation from other sources.
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO hashtags (tag_key, label, updated_at_unix) VALUES ('curatedonly', 'Curated Only', 1000)`); err != nil {
		t.Fatalf("seed curated tag: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO hashtag_links (tag_key, entity_kind, entity_id, source, weight, updated_at_unix)
		 VALUES ('curatedonly', 'artist', 'artist-1', 'curated', 100, 1000)`); err != nil {
		t.Fatalf("seed curated link: %v", err)
	}
	if _, err := store.HashtagsForEntities(ctx, []HashtagEntityQuery{{Kind: HashtagKindArtist, ID: "artist-1"}}, 12); err != nil {
		t.Fatalf("re-derive artist: %v", err)
	}
	var curated int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_links WHERE tag_key = 'curatedonly' AND entity_kind = 'artist' AND entity_id = 'artist-1'`,
	).Scan(&curated); err != nil {
		t.Fatalf("count curated link: %v", err)
	}
	if curated != 1 {
		t.Fatalf("curated link was removed by derivation")
	}
}

func TestM80HashtagIndexMaintenance(t *testing.T) {
	ctx := context.Background()
	store, db := openM80Store(t)

	seedM80ArtistCache(t, db, "artist-1", `{"name":"Blue Train","genres":[{"name":"Jazz","count":4}]}`)
	seedM80LikedTrack(t, db, "track-1", "rec-1", "So What", "artist-1", "Blue Train", "rg-1", "Kind of Blue", `{}`)

	// Resumable batches.
	report, err := store.Rebuild(ctx, 1, false)
	if err != nil {
		t.Fatalf("rebuild 1: %v", err)
	}
	if report.Done || report.Processed != 1 {
		t.Fatalf("expected a partial batch, got %+v", report)
	}
	report = rebuildM80All(t, store)
	if !report.Done || report.Remaining != 0 {
		t.Fatalf("expected finished rebuild, got %+v", report)
	}

	// Idempotent: a second full pass changes nothing.
	if _, err := db.SQL().ExecContext(ctx, `UPDATE hashtag_index_state SET value = '' WHERE state_key = 'fingerprint'`); err != nil {
		t.Fatalf("force stale: %v", err)
	}
	second := rebuildM80All(t, store)
	if second.Derived != 0 || second.LinksRemoved != 0 {
		t.Fatalf("rebuild must be idempotent, got %+v", second)
	}

	// Status is clean and complete.
	status, err := store.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Built || status.Building || status.Stale || status.Entities != 3 || status.Tags != 1 {
		t.Fatalf("unexpected status: %+v", status)
	}

	// A local write queues the entity and the next read drains it.
	if _, err := store.db.SQL().ExecContext(ctx,
		`INSERT INTO hashtag_dirty (entity_kind, entity_id, queued_at_unix) VALUES ('track', 'track-1', 1000)`,
	); err != nil {
		t.Fatalf("seed dirty: %v", err)
	}
	status, err = store.Status(ctx)
	if err != nil || !status.Stale || status.Dirty != 1 {
		t.Fatalf("expected stale status with dirty row, got %+v (err=%v)", status, err)
	}
	if _, err := store.Page(ctx, "jazz", nil, 50, 0); err != nil {
		t.Fatalf("page with dirty row: %v", err)
	}
	status, err = store.Status(ctx)
	if err != nil || status.Dirty != 0 {
		t.Fatalf("page must drain the dirty queue, got %+v (err=%v)", status, err)
	}

	// A missing source preserves previously derived links.
	if _, err := db.SQL().ExecContext(ctx,
		`DELETE FROM metadata_cache WHERE cache_key = 'mb:artist:artist-1'`); err != nil {
		t.Fatalf("drop cache: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO hashtag_dirty (entity_kind, entity_id, queued_at_unix) VALUES ('artist', 'artist-1', 1001)`); err != nil {
		t.Fatalf("dirty artist: %v", err)
	}
	if _, err := store.Rebuild(ctx, 10, false); err != nil {
		t.Fatalf("rebuild after cache loss: %v", err)
	}
	var preserved int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM hashtag_links WHERE tag_key = 'jazz' AND entity_kind = 'artist' AND entity_id = 'artist-1'`,
	).Scan(&preserved); err != nil {
		t.Fatalf("count preserved link: %v", err)
	}
	if preserved != 1 {
		t.Fatalf("a missing metadata source must not erase indexed tags")
	}

	// Reset clears derived data and lets a rebuild start over.
	resetReport, err := store.Rebuild(ctx, 100, true)
	if err != nil {
		t.Fatalf("reset rebuild: %v", err)
	}
	if !resetReport.Done && resetReport.Remaining != 0 {
		// The reset build may need another batch; finish it.
		rebuildM80All(t, store)
	}
	status, err = store.Status(ctx)
	if err != nil {
		t.Fatalf("status after reset: %v", err)
	}
	if status.Tags != 0 || status.Links != 0 {
		t.Fatalf("reset must clear the derived index, got %+v", status)
	}
}

func TestM80HashtagIndexMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m80-migration.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO liked_songs (track_key, recording_mbid, title, artist_mbid, artist_name,
		    album_mbid, album_title, duration_ms, cover_path, availability_tier, metadata_json, liked_at_unix)
		 VALUES ('track-m', '', 'T', 'artist-m', 'A', '', '', 0, '', 'local', '{}', 1)`); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	_ = db.Close()

	db2, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db2.Close()
	for _, table := range []string{"hashtags", "hashtag_entity_refs", "hashtag_links", "hashtag_dirty", "hashtag_index_state"} {
		var name string
		if err := db2.SQL().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err != nil {
			t.Fatalf("missing table %q: %v", table, err)
		}
	}
	var count int
	if err := db2.SQL().QueryRowContext(ctx, `SELECT COUNT(*) FROM liked_songs`).Scan(&count); err != nil {
		t.Fatalf("count liked rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("migration must preserve existing rows, got %d", count)
	}

	entries, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	found := false
	for _, entry := range entries {
		if entry.Name() == "029_hashtag_navigation.sql" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing 029_hashtag_navigation.sql")
	}
}

func TestM80HashtagQueryIsParameterizedAndBounded(t *testing.T) {
	ctx := context.Background()
	store, db := openM80Store(t)

	hostile := []string{
		"jazz'); DROP TABLE hashtags;--",
		"jazz' OR 1=1 --",
		"%",
		"_",
		"jazz%fusion",
		strings.Repeat("z", 5000),
	}
	for _, tag := range hostile {
		if _, err := store.Page(ctx, tag, nil, 50, 0); err != nil && !strings.Contains(err.Error(), "hashtag") {
			t.Fatalf("Page(%q) returned an unexpected error: %v", tag, err)
		}
	}
	var tables int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN
		    ('hashtags', 'hashtag_links', 'hashtag_entity_refs', 'hashtag_dirty', 'hashtag_index_state')`,
	).Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 5 {
		t.Fatalf("hashtag tables were damaged, found %d of 5", tables)
	}

	// A hostile tag name is normalized into a safe key and never widens the query.
	seedM80ArtistCache(t, db, "artist-injection",
		`{"name":"Injection","genres":[{"name":"jazz'); DROP TABLE hashtags;--","count":1}]}`)
	seedM80FollowedArtist(t, db, "artist-injection", "artist-injection", "Injection")
	if _, err := store.HashtagsForEntities(ctx, []HashtagEntityQuery{{Kind: HashtagKindArtist, ID: "artist-injection"}}, 12); err != nil {
		t.Fatalf("index hostile label: %v", err)
	}
	var key string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT tag_key FROM hashtag_links WHERE entity_kind = 'artist' AND entity_id = 'artist-injection'`).Scan(&key); err != nil {
		t.Fatalf("read hostile key: %v", err)
	}
	if strings.ContainsAny(key, "');%_") {
		t.Fatalf("normalized key still carries SQL metacharacters: %q", key)
	}

	// Limits are clamped by the store, not trusted from the caller.
	page, err := store.Page(ctx, key, nil, 100000, -5)
	if err != nil {
		t.Fatalf("clamped page: %v", err)
	}
	if page.Limit != HashtagMaxPageLimit || page.Offset != 0 {
		t.Fatalf("page limits were not clamped: %+v", page.Limit)
	}
}

func TestM80HashtagQueryPlanUsesIndexes(t *testing.T) {
	store, db := openM80Store(t)
	rows, err := db.SQL().QueryContext(context.Background(),
		`EXPLAIN QUERY PLAN
		 SELECT e.entity_id FROM hashtag_links l
		   JOIN hashtag_entity_refs e ON e.entity_kind = l.entity_kind AND e.entity_id = l.entity_id
		  WHERE l.tag_key = 'jazzfusion' AND l.entity_kind = 'track'
		  ORDER BY e.title COLLATE NOCASE LIMIT 50`)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		plan.WriteString(detail)
		plan.WriteString("\n")
	}
	text := plan.String()
	if !strings.Contains(text, "autoindex_hashtag_links") && !strings.Contains(text, "idx_hashtag_links") {
		t.Fatalf("tag page query does not use a hashtag link index:\n%s", text)
	}
	if strings.Contains(text, "SCAN hashtag_links") {
		t.Fatalf("tag page query scans all links:\n%s", text)
	}
	_ = store
}

func TestM80HashtagLabelIsStable(t *testing.T) {
	ctx := context.Background()
	store, db := openM80Store(t)
	seedM80ArtistCache(t, db, "artist-a", `{"name":"A","genres":[{"name":"jazz fusion","count":1}]}`)
	seedM80ArtistCache(t, db, "artist-b", `{"name":"B","genres":[{"name":"Jazz Fusion","count":1}]}`)
	seedM80FollowedArtist(t, db, "artist-a", "artist-a", "A")
	seedM80FollowedArtist(t, db, "artist-b", "artist-b", "B")

	if _, err := store.HashtagsForEntities(ctx, []HashtagEntityQuery{{Kind: HashtagKindArtist, ID: "artist-a"}}, 12); err != nil {
		t.Fatalf("index a: %v", err)
	}
	var label string
	if err := db.SQL().QueryRowContext(ctx, `SELECT label FROM hashtags WHERE tag_key = 'jazzfusion'`).Scan(&label); err != nil {
		t.Fatalf("label a: %v", err)
	}
	if label != "jazz fusion" {
		t.Fatalf("first label = %q", label)
	}
	if _, err := store.HashtagsForEntities(ctx, []HashtagEntityQuery{{Kind: HashtagKindArtist, ID: "artist-b"}}, 12); err != nil {
		t.Fatalf("index b: %v", err)
	}
	if err := db.SQL().QueryRowContext(ctx, `SELECT label FROM hashtags WHERE tag_key = 'jazzfusion'`).Scan(&label); err != nil {
		t.Fatalf("label b: %v", err)
	}
	if label != "Jazz Fusion" {
		t.Fatalf("canonical label must prefer the capitalized variant, got %q", label)
	}
}

func TestM80HashtagStoreJSONShape(t *testing.T) {
	page := HashtagPage{
		Tag:     HashtagSummary{Key: "jazzfusion", Label: "Jazz Fusion", Known: true},
		Artists: []HashtagArtist{}, Albums: []HashtagAlbum{}, Tracks: []HashtagTrack{},
		Limit: 50, Offset: 0,
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, needle := range []string{`"tag"`, `"artists"`, `"albums"`, `"tracks"`, `"truncated"`, `"indexing"`} {
		if !strings.Contains(string(raw), needle) {
			t.Fatalf("page JSON is missing %s: %s", needle, raw)
		}
	}
}
