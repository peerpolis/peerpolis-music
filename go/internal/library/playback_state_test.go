package library

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// UI Milestone 56 store tests. Hermetic: every database lives in t.TempDir().

func m56OpenDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func m56Track(title string) PlaybackTrack {
	return PlaybackTrack{
		"track_key":      "track:" + strings.ToLower(title),
		"recording_mbid": "rec-" + title,
		"title":          title,
		"artist_name":    "Artist " + title,
		"artist_mbid":    "artist-" + title,
		"album_title":    "Album " + title,
		"album_mbid":     "album-" + title,
		"duration_ms":    int64(180000),
		"cover_path":     "/tmp/artwork/" + title + ".jpg",
	}
}

func m56Session(order []int, cursor, current int, positionMS int64) PlaybackSession {
	contextTracks := make([]PlaybackTrack, len(order))
	for i := range order {
		contextTracks[i] = m56Track(fmt.Sprintf("T%d", i))
	}
	manual := []PlaybackTrack{m56Track("ManualOne"), m56Track("ManualTwo")}
	return PlaybackSession{
		SchemaVersion: PlaybackStateSchemaVersion,
		QueueKind:     PlaybackStateQueueKindContext,
		Shuffle:       true,
		RepeatMode:    "all",
		OrderCursor:   cursor,
		PlayOrder:     order,
		CurrentIndex:  current,
		PositionMS:    positionMS,
		ContextTracks: contextTracks,
		ManualQueue:   manual,
	}
}

func m56RowIDs(t *testing.T, db *DB) []int64 {
	t.Helper()
	rows, err := db.SQL().Query(
		`SELECT rowid FROM playback_state_tracks ORDER BY list_kind, position`)
	if err != nil {
		t.Fatalf("query rowids: %v", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan rowid: %v", err)
		}
		out = append(out, id)
	}
	return out
}

func m56StoredHash(t *testing.T, db *DB) string {
	t.Helper()
	var hash string
	if err := db.SQL().QueryRow(`SELECT tracks_hash FROM playback_state WHERE id = 1`).Scan(&hash); err != nil {
		t.Fatalf("read hash: %v", err)
	}
	return hash
}

func m56Describe(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func TestM56PlaybackStateStoreRoundTripCapsAndSchema(t *testing.T) {
	ctx := context.Background()

	t.Run("empty", func(t *testing.T) {
		store := NewPlaybackStateStore(m56OpenDB(t))
		_, present, reason, err := store.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if present || reason != "none" {
			t.Fatalf("empty store: present=%v reason=%q", present, reason)
		}
	})

	t.Run("round trip", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		session := m56Session([]int{3, 0, 6, 1, 5, 2, 4}, 2, 6, 151000)
		result, err := store.Save(ctx, session, true)
		if err != nil {
			t.Fatalf("save: %v", err)
		}
		if !result.Saved || result.ContextCount != 7 || result.ManualCount != 2 {
			t.Fatalf("unexpected result: %+v", result)
		}
		loaded, present, reason, err := store.Get(ctx)
		if err != nil || !present || reason != "" {
			t.Fatalf("get after save: present=%v reason=%q err=%v", present, reason, err)
		}
		if got, want := m56Describe(loaded.ContextTracks), m56Describe(session.ContextTracks); got != want {
			t.Fatalf("context mismatch:\n got %s\nwant %s", got, want)
		}
		if got, want := m56Describe(loaded.ManualQueue), m56Describe(session.ManualQueue); got != want {
			t.Fatalf("manual mismatch:\n got %s\nwant %s", got, want)
		}
		if !playbackStateEqualInts(loaded.PlayOrder, session.PlayOrder) {
			t.Fatalf("order mismatch: got %v want %v", loaded.PlayOrder, session.PlayOrder)
		}
		if loaded.OrderCursor != 2 || loaded.CurrentIndex != 6 || loaded.PositionMS != 151000 {
			t.Fatalf("cursor/current/position mismatch: %+v", loaded)
		}
		if !loaded.Shuffle || loaded.RepeatMode != "all" || loaded.QueueKind != PlaybackStateQueueKindContext {
			t.Fatalf("flags mismatch: %+v", loaded)
		}
	})

	t.Run("position only save keeps items", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		session := m56Session([]int{1, 0, 2}, 1, 0, 5000)
		if _, err := store.Save(ctx, session, true); err != nil {
			t.Fatalf("first save: %v", err)
		}
		beforeIDs := m56RowIDs(t, db)
		beforeHash := m56StoredHash(t, db)
		for i := 1; i <= 3; i++ {
			session.PositionMS = int64(i * 5000)
			if _, err := store.Save(ctx, session, false); err != nil {
				t.Fatalf("scalars-only save %d: %v", i, err)
			}
		}
		afterIDs := m56RowIDs(t, db)
		if len(beforeIDs) != len(afterIDs) {
			t.Fatalf("item row count changed: %d -> %d", len(beforeIDs), len(afterIDs))
		}
		for i := range beforeIDs {
			if beforeIDs[i] != afterIDs[i] {
				t.Fatalf("item rowid changed at %d: %d -> %d", i, beforeIDs[i], afterIDs[i])
			}
		}
		if got := m56StoredHash(t, db); got != beforeHash {
			t.Fatalf("item hash changed on scalars-only save")
		}
		loaded, present, _, err := store.Get(ctx)
		if err != nil || !present {
			t.Fatalf("get: %v present=%v", err, present)
		}
		if loaded.PositionMS != 15000 {
			t.Fatalf("position not updated: %d", loaded.PositionMS)
		}
	})

	t.Run("missing items", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		session := m56Session([]int{0, 1}, 0, 0, 0)
		if _, err := store.Save(ctx, session, true); err != nil {
			t.Fatalf("save: %v", err)
		}
		if _, err := db.SQL().Exec(`DELETE FROM playback_state_tracks`); err != nil {
			t.Fatalf("delete items: %v", err)
		}
		session.PositionMS = 1000
		if _, err := store.Save(ctx, session, false); PlaybackStateErrorCode(err) != PlaybackStateCodeMissingItems {
			t.Fatalf("expected missing_items, got %v", err)
		}
		if store.LastError() != PlaybackStateCodeMissingItems {
			t.Fatalf("LastError = %q", store.LastError())
		}
	})

	t.Run("caps trim and keep current", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		const total = 2500
		tracks := make([]PlaybackTrack, total)
		order := make([]int, total)
		for i := 0; i < total; i++ {
			tracks[i] = m56Track(fmt.Sprintf("T%d", i))
			order[i] = i
		}
		manual := make([]PlaybackTrack, PlaybackStateMaxManualQueue+25)
		for i := range manual {
			manual[i] = m56Track(fmt.Sprintf("M%d", i))
		}
		session := PlaybackSession{
			SchemaVersion: PlaybackStateSchemaVersion,
			QueueKind:     PlaybackStateQueueKindContext,
			Shuffle:       false,
			RepeatMode:    "off",
			OrderCursor:   1200,
			PlayOrder:     order,
			CurrentIndex:  1200,
			PositionMS:    42000,
			ContextTracks: tracks,
			ManualQueue:   manual,
		}
		result, err := store.Save(ctx, session, true)
		if err != nil {
			t.Fatalf("save oversize: %v", err)
		}
		if result.ContextCount != PlaybackStateMaxContextTracks {
			t.Fatalf("context count = %d", result.ContextCount)
		}
		if result.ManualCount != PlaybackStateMaxManualQueue {
			t.Fatalf("manual count = %d", result.ManualCount)
		}
		if result.DroppedContext != total-PlaybackStateMaxContextTracks {
			t.Fatalf("dropped context = %d", result.DroppedContext)
		}
		if result.DroppedManual != 25 {
			t.Fatalf("dropped manual = %d", result.DroppedManual)
		}
		loaded, present, reason, err := store.Get(ctx)
		if err != nil || !present || reason != "" {
			t.Fatalf("get: present=%v reason=%q err=%v", present, reason, err)
		}
		if len(loaded.ContextTracks) != PlaybackStateMaxContextTracks {
			t.Fatalf("loaded context = %d", len(loaded.ContextTracks))
		}
		if !playbackStateValidOrder(loaded.PlayOrder, len(loaded.ContextTracks)) {
			t.Fatalf("trimmed order is not a permutation")
		}
		if loaded.OrderCursor < 0 || loaded.OrderCursor >= len(loaded.PlayOrder) {
			t.Fatalf("cursor out of range: %d", loaded.OrderCursor)
		}
		if loaded.PlayOrder[loaded.OrderCursor] != loaded.CurrentIndex {
			t.Fatalf("cursor/current inconsistent after trim")
		}
		wantTitle := "T1200"
		if got := loaded.ContextTracks[loaded.CurrentIndex]["title"]; got != wantTitle {
			t.Fatalf("current track changed by trim: %v (want %s)", got, wantTitle)
		}
		if len(loaded.ManualQueue) != PlaybackStateMaxManualQueue {
			t.Fatalf("loaded manual = %d", len(loaded.ManualQueue))
		}
	})

	t.Run("save rejects unknown schema", func(t *testing.T) {
		store := NewPlaybackStateStore(m56OpenDB(t))
		session := m56Session([]int{0}, 0, 0, 0)
		session.SchemaVersion = 2
		if _, err := store.Save(ctx, session, true); PlaybackStateErrorCode(err) != PlaybackStateCodeUnsupportedSchema {
			t.Fatalf("expected unsupported_schema, got %v", err)
		}
		if _, present, _, err := store.Get(ctx); err != nil || present {
			t.Fatalf("store should stay empty: present=%v err=%v", present, err)
		}
	})

	t.Run("invalid order and cursor", func(t *testing.T) {
		store := NewPlaybackStateStore(m56OpenDB(t))
		bad := m56Session([]int{0, 0, 2}, 0, 0, 0)
		if _, err := store.Save(ctx, bad, true); PlaybackStateErrorCode(err) != PlaybackStateCodeInvalidOrder {
			t.Fatalf("expected invalid_order, got %v", err)
		}
		bad = m56Session([]int{0, 1, 2}, 1, 0, 0)
		if _, err := store.Save(ctx, bad, true); PlaybackStateErrorCode(err) != PlaybackStateCodeInconsistentCursor {
			t.Fatalf("expected inconsistent_cursor, got %v", err)
		}
		if _, present, _, err := store.Get(ctx); err != nil || present {
			t.Fatalf("rejected writes must not persist: present=%v err=%v", present, err)
		}
	})

	t.Run("stored corrupt row is cleared", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		if _, err := store.Save(ctx, m56Session([]int{0, 1}, 0, 0, 0), true); err != nil {
			t.Fatalf("save: %v", err)
		}
		if _, err := db.SQL().Exec(`UPDATE playback_state_order SET context_index = 9 WHERE order_index = 0`); err != nil {
			t.Fatalf("corrupt order: %v", err)
		}
		_, present, reason, err := store.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if present || reason != "corrupt" {
			t.Fatalf("expected corrupt, got present=%v reason=%q", present, reason)
		}
		var count int
		if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playback_state`).Scan(&count); err != nil {
			t.Fatalf("count: %v", err)
		}
		if count != 0 {
			t.Fatalf("corrupt row not cleared: %d", count)
		}
	})

	t.Run("stored corrupt json is cleared", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		if _, err := store.Save(ctx, m56Session([]int{0, 1}, 0, 0, 0), true); err != nil {
			t.Fatalf("save: %v", err)
		}
		if _, err := db.SQL().Exec(`UPDATE playback_state_tracks SET track_json = '{not json' WHERE position = 0`); err != nil {
			t.Fatalf("corrupt payload: %v", err)
		}
		_, present, reason, err := store.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if present || reason != "corrupt" {
			t.Fatalf("expected corrupt, got present=%v reason=%q", present, reason)
		}
	})

	t.Run("future schema is kept", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		if _, err := store.Save(ctx, m56Session([]int{0, 1}, 0, 0, 0), true); err != nil {
			t.Fatalf("save: %v", err)
		}
		if _, err := db.SQL().Exec(`UPDATE playback_state SET schema_version = 2`); err != nil {
			t.Fatalf("bump schema: %v", err)
		}
		_, present, reason, err := store.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if present || reason != "unsupported_schema" {
			t.Fatalf("expected unsupported_schema, got present=%v reason=%q", present, reason)
		}
		var count int
		if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM playback_state`).Scan(&count); err != nil {
			t.Fatalf("count: %v", err)
		}
		if count != 1 {
			t.Fatalf("future row must be kept, count=%d", count)
		}
	})

	t.Run("expiry", func(t *testing.T) {
		db := m56OpenDB(t)
		base := time.Unix(1_800_000_000, 0).UTC()
		store := NewPlaybackStateStore(db).WithClock(func() time.Time { return base })
		if _, err := store.Save(ctx, m56Session([]int{0}, 0, 0, 0), true); err != nil {
			t.Fatalf("save: %v", err)
		}
		store.WithClock(func() time.Time { return base.Add(time.Duration(PlaybackStateMaxAgeSec+60) * time.Second) })
		_, present, reason, err := store.Get(ctx)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if present || reason != "expired" {
			t.Fatalf("expected expired, got present=%v reason=%q", present, reason)
		}
	})

	t.Run("database failure", func(t *testing.T) {
		db, err := Open(context.Background(), filepath.Join(t.TempDir(), "metadata.db"))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		store := NewPlaybackStateStore(db)
		if err := db.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if _, err := store.Save(ctx, m56Session([]int{0}, 0, 0, 0), true); err == nil {
			t.Fatalf("expected save to fail on a closed database")
		}
		if store.LastError() != PlaybackStateCodeDBError {
			t.Fatalf("LastError = %q", store.LastError())
		}
	})

	t.Run("clear is idempotent", func(t *testing.T) {
		db := m56OpenDB(t)
		store := NewPlaybackStateStore(db)
		if _, err := store.Save(ctx, m56Session([]int{0, 1}, 0, 0, 0), true); err != nil {
			t.Fatalf("save: %v", err)
		}
		cleared, err := store.Clear(ctx)
		if err != nil || cleared == 0 {
			t.Fatalf("clear: %d %v", cleared, err)
		}
		cleared, err = store.Clear(ctx)
		if err != nil || cleared != 0 {
			t.Fatalf("second clear: %d %v", cleared, err)
		}
		if _, present, reason, _ := store.Get(ctx); present || reason != "none" {
			t.Fatalf("after clear: present=%v reason=%q", present, reason)
		}
	})
}

func TestM56PlaybackStateSanitizeDropsEverySensitiveKey(t *testing.T) {
	sensitive := map[string]any{
		"stream_url":        "http://127.0.0.1:17420/stream/secret?token=abc",
		"magnet_uri":        "magnet:?xt=urn:btih:deadbeef",
		"magnet":            "magnet:?xt=urn:btih:deadbeef",
		"download_url":      "https://example.invalid/x",
		"torrent_url":       "https://example.invalid/t",
		"trackers":          []any{"udp://tracker.invalid:1337"},
		"tracker_urls":      []any{"udp://tracker.invalid:1337"},
		"tokens":            "abc",
		"stream_token":      "abc",
		"access_token":      "abc",
		"group_id":          "group-secret",
		"relative_path":     "private/album/01.flac",
		"info_hash_v2_hex":  "aa11",
		"pieces_root_hex":   "bb22",
		"mime_type":         "audio/flac",
		"size_bytes":        float64(42),
		"cover_thumb_path":  "/tmp/thumb.jpg",
		"availability_tier": "group",
		"explicit":          true,
		"isrc":              "US1234567890",
		"disc_number":       float64(1),
		"track_number":      float64(2),
		"liked_at_unix":     float64(123),
	}
	raw := map[string]any{
		"title":       "  Keep Me  ",
		"artist_name": "Artist",
		"duration_ms": float64(181000),
		"cover_path":  "/tmp/artwork/x.jpg",
	}
	for key, value := range sensitive {
		raw[key] = value
	}
	track, ok := NormalizePlaybackTrack(raw)
	if !ok {
		t.Fatalf("expected the track to survive normalization")
	}
	encoded, err := json.Marshal(track)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for key := range sensitive {
		if strings.Contains(string(encoded), `"`+key+`"`) {
			t.Fatalf("sensitive key %q leaked into the stored track: %s", key, encoded)
		}
	}
	if track["title"] != "Keep Me" {
		t.Fatalf("title normalization failed: %v", track["title"])
	}
	for _, key := range []string{"artist_name", "duration_ms", "cover_path"} {
		if _, ok := track[key]; !ok {
			t.Fatalf("allowlisted key %q was dropped", key)
		}
	}

	// A payload whose only useful field is a stream URL has no title and is dropped.
	if _, ok := NormalizePlaybackTrack(map[string]any{"stream_url": "http://x", "magnet": "m"}); ok {
		t.Fatalf("titleless item must be dropped")
	}

	// The same guarantee holds end to end: what SQLite stores never contains them.
	db := m56OpenDB(t)
	store := NewPlaybackStateStore(db)
	session := m56Session([]int{0}, 0, 0, 0)
	session.ContextTracks = []PlaybackTrack{PlaybackTrack(raw)}
	if _, err := store.Save(context.Background(), session, true); err != nil {
		t.Fatalf("save: %v", err)
	}
	var stored string
	if err := db.SQL().QueryRow(
		`SELECT track_json FROM playback_state_tracks WHERE list_kind = 'context' AND position = 0`).Scan(&stored); err != nil {
		t.Fatalf("read stored track: %v", err)
	}
	for key := range sensitive {
		if strings.Contains(stored, `"`+key+`"`) {
			t.Fatalf("sensitive key %q reached SQLite: %s", key, stored)
		}
	}
}

func TestM56PlaybackStatePositionOnlySaveKeepsItems(t *testing.T) {
	ctx := context.Background()
	db := m56OpenDB(t)
	store := NewPlaybackStateStore(db)
	session := m56Session([]int{2, 0, 1}, 2, 1, 0)
	if _, err := store.Save(ctx, session, true); err != nil {
		t.Fatalf("save: %v", err)
	}
	ids := m56RowIDs(t, db)
	hash := m56StoredHash(t, db)
	session.OrderCursor = 1
	session.CurrentIndex = 0
	session.PositionMS = 90000
	if _, err := store.Save(ctx, session, false); err != nil {
		t.Fatalf("scalars-only save: %v", err)
	}
	if got := m56RowIDs(t, db); len(got) != len(ids) || got[0] != ids[0] || got[len(got)-1] != ids[len(ids)-1] {
		t.Fatalf("item rows were rewritten: %v -> %v", ids, got)
	}
	if m56StoredHash(t, db) != hash {
		t.Fatalf("item hash changed")
	}
	loaded, _, _, err := store.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if loaded.OrderCursor != 1 || loaded.CurrentIndex != 0 || loaded.PositionMS != 90000 {
		t.Fatalf("scalars not updated: %+v", loaded)
	}
}
