package library

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func insertM69_1CacheRow(t *testing.T, store *LibraryStore, trackKey, videoID, sourceKey string, expiresAt int64, failCount, lastUsedAt int64) {
	t.Helper()
	now := time.Now().UTC().Unix()
	_, err := store.db.SQL().ExecContext(context.Background(), `
INSERT INTO track_source_cache (
    track_key, source_kind, source_key, youtube_video_id,
    expires_at, fail_count, score, created_at, updated_at, last_used_at
) VALUES (?, 'youtube_music', ?, ?, ?, ?, 10, ?, ?, ?)`,
		trackKey, sourceKey, videoID, expiresAt, failCount, now, now, lastUsedAt)
	if err != nil {
		t.Fatalf("insert cache row: %v", err)
	}
}

func m69_1TakeoutPlaylist(t *testing.T, videoID string) *ParsedImport {
	t.Helper()
	content := "Video ID,Playlist Video Creation Timestamp\n" + videoID + ",2026-07-06T07:37:02+00:00\n"
	path := writeM69File(t, "Road Trip.csv", content)
	parsed, err := ParseImportSource(path)
	if err != nil {
		t.Fatalf("ParseImportSource: %v", err)
	}
	if len(parsed.Playlists) != 1 {
		t.Fatalf("playlists = %d", len(parsed.Playlists))
	}
	return parsed
}

func m69_1Plan(t *testing.T, store *LibraryStore, cache *TrackSourceCache, entries []ImportEntry) *ImportPlan {
	t.Helper()
	plan, err := PlanExternalPlaylistEntries(context.Background(), store, cache, "youtube_music", entries, PlaylistImportRequest{AllowNoTarget: true})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	return plan
}

func TestM69_1ProviderIDMatchesYouTubeTakeoutPlaylist(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	ctx := context.Background()
	_, localKey, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "Local Song", ArtistName: "Local Artist"})
	if err != nil {
		t.Fatalf("like: %v", err)
	}
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, localKey, "vid-1", "yt:vid-1", time.Now().Add(time.Hour).Unix(), 0, 0)

	parsed := m69_1TakeoutPlaylist(t, "vid-1")
	entry := parsed.Playlists[0].Entries[0]
	if !entry.MetadataMissing || entry.ProviderID != "vid-1" {
		t.Fatalf("entry = %+v", entry)
	}
	plan := m69_1Plan(t, store, cache, parsed.Playlists[0].Entries)
	if plan.WouldAdd() != 1 || plan.Unmatched != 0 {
		t.Fatalf("plan add=%d unmatched=%d", plan.WouldAdd(), plan.Unmatched)
	}
	if len(plan.Entries) != 1 || plan.Entries[0].MatchTier != ImportTierProvider {
		t.Fatalf("tier = %+v, want %q", plan.Entries, ImportTierProvider)
	}
	write, err := store.ImportPlaylistTracks(ctx, PlaylistImportTarget{NewName: "YT"}, plan.AddTracks)
	if err != nil || write.Added != 1 {
		t.Fatalf("import added=%d err=%v", write.Added, err)
	}
	tracks, err := store.GetPlaylistTracks(ctx, write.PlaylistID)
	if err != nil || len(tracks) != 1 || tracks[0].Title != "Local Song" || tracks[0].ArtistName != "Local Artist" {
		t.Fatalf("imported tracks = %+v err=%v", tracks, err)
	}
}

func TestM69_1ProviderIDRequiresLocalTrack(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, "track:ghost|none", "vid-2", "yt:vid-2", time.Now().Add(time.Hour).Unix(), 0, 0)
	parsed := m69_1TakeoutPlaylist(t, "vid-2")
	plan := m69_1Plan(t, store, cache, parsed.Playlists[0].Entries)
	if plan.WouldAdd() != 0 || plan.Unmatched != 1 || plan.UnmatchedEntries[0].Reason != "metadata_missing" {
		t.Fatalf("plan = add %d unmatched %d samples %+v", plan.WouldAdd(), plan.Unmatched, plan.UnmatchedEntries)
	}
}

func TestM69_1MetadataMissingIsUnmatched(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	parsed := m69_1TakeoutPlaylist(t, "vid-absent")
	plan := m69_1Plan(t, store, cache, parsed.Playlists[0].Entries)
	if plan.Detected != 1 || plan.WouldAdd() != 0 || plan.Unmatched != 1 {
		t.Fatalf("plan detected=%d add=%d unmatched=%d", plan.Detected, plan.WouldAdd(), plan.Unmatched)
	}
	if len(plan.UnmatchedEntries) != 1 || plan.UnmatchedEntries[0].Reason != "metadata_missing" {
		t.Fatalf("unmatched sample = %+v", plan.UnmatchedEntries)
	}
	if plan.UnmatchedEntries[0].Display != "(no title)" {
		t.Fatalf("sample display = %q", plan.UnmatchedEntries[0].Display)
	}
}

func TestM69_1ProviderTierPrecedence(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	ctx := context.Background()
	_, keyA, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "Song A", ArtistName: "Artist A"})
	if err != nil {
		t.Fatalf("like A: %v", err)
	}
	_, keyB, err := store.ToggleLikedSong(ctx, LibraryTrack{Title: "Song B", ArtistName: "Artist B"})
	if err != nil {
		t.Fatalf("like B: %v", err)
	}
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, keyB, "vid-b", "yt:vid-b", time.Now().Add(time.Hour).Unix(), 0, 0)
	entry := ImportEntry{
		Artist: "Artist A", Title: "Song A", Display: "Artist A - Song A",
		ProviderID: "vid-b", SourceKind: "youtube_music",
	}
	plan := m69_1Plan(t, store, cache, []ImportEntry{entry})
	if plan.WouldAdd() != 1 || len(plan.AddTracks) != 1 || plan.AddTracks[0].TrackKey != keyB {
		t.Fatalf("plan key = %+v (A=%q B=%q)", plan.AddTracks, keyA, keyB)
	}
	if plan.Entries[0].MatchTier != ImportTierProvider {
		t.Fatalf("tier = %q", plan.Entries[0].MatchTier)
	}
}

func TestM69_1SpotifyProviderIDIgnored(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, "track:ghost|none", "spotify:track:x", "yt:spotify", time.Now().Add(time.Hour).Unix(), 0, 0)
	entry := ImportEntry{ProviderID: "spotify:track:x", SourceKind: "spotify"}
	plan := m69_1Plan(t, store, cache, []ImportEntry{entry})
	if plan.WouldAdd() != 0 || plan.Unmatched != 1 {
		t.Fatalf("spotify provider id matched: add=%d unmatched=%d", plan.WouldAdd(), plan.Unmatched)
	}
}

func TestM69_1LookupYouTubeVideoIgnoresExpiredAndFailed(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, "track:a|b", "vid-expired", "yt:1", time.Now().Add(-time.Hour).Unix(), 0, 0)
	insertM69_1CacheRow(t, store, "track:a|b", "vid-failed", "yt:2", time.Now().Add(time.Hour).Unix(), 2, 0)
	for _, videoID := range []string{"vid-expired", "vid-failed"} {
		rows, err := cache.LookupYouTubeVideo(context.Background(), videoID)
		if err != nil {
			t.Fatalf("lookup %s: %v", videoID, err)
		}
		if len(rows) != 0 {
			t.Fatalf("%s returned %d rows, want 0", videoID, len(rows))
		}
	}
}

func TestM69_1LookupYouTubeVideoDedupesSources(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, "track:a|b", "vid-dup", "yt:1", time.Now().Add(time.Hour).Unix(), 0, 0)
	insertM69_1CacheRow(t, store, "track:a|c", "vid-dup", "yt:1", time.Now().Add(time.Hour).Unix(), 0, 0)
	rows, err := cache.LookupYouTubeVideo(context.Background(), "vid-dup")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
}

func TestM69_1LookupYouTubeVideoDoesNotTouchLastUsedAt(t *testing.T) {
	t.Parallel()
	store, db := openM57Store(t)
	cache := NewTrackSourceCache(db)
	insertM69_1CacheRow(t, store, "track:a|b", "vid-lru", "yt:1", time.Now().Add(time.Hour).Unix(), 0, 123)
	if _, err := cache.LookupYouTubeVideo(context.Background(), "vid-lru"); err != nil {
		t.Fatalf("lookup: %v", err)
	}
	var lastUsed int64
	if err := store.db.SQL().QueryRowContext(context.Background(),
		`SELECT last_used_at FROM track_source_cache WHERE youtube_video_id = 'vid-lru'`).Scan(&lastUsed); err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if lastUsed != 123 {
		t.Fatalf("last_used_at = %d, want 123", lastUsed)
	}
}

func TestM69_1LookupErrorIsNonFatal(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	broken := &TrackSourceCache{}
	parsed := m69_1TakeoutPlaylist(t, "vid-broken")
	plan := m69_1Plan(t, store, broken, parsed.Playlists[0].Entries)
	if plan.Unmatched != 1 || plan.UnmatchedEntries[0].Reason != "metadata_missing" {
		t.Fatalf("plan = %+v", plan.UnmatchedEntries)
	}
}

func TestM69_1MigrationNumbering(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	seen := map[string]string{}
	has025, has026 := false, false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix := strings.SplitN(entry.Name(), "_", 2)[0]
		if previous, exists := seen[prefix]; exists {
			t.Fatalf("migration number %s reused by %q and %q", prefix, previous, entry.Name())
		}
		seen[prefix] = entry.Name()
		if entry.Name() == "025_migration_interop.sql" {
			has025 = true
		}
		if entry.Name() == "026_provider_id_matching.sql" {
			has026 = true
		}
	}
	if !has025 || !has026 {
		t.Fatalf("missing renamed/new migration (025=%v 026=%v)", has025, has026)
	}
}

func TestM69_1ProviderIndexExists(t *testing.T) {
	t.Parallel()
	store, _ := openM57Store(t)
	rows, err := store.db.SQL().QueryContext(context.Background(), `PRAGMA index_list(track_source_cache)`)
	if err != nil {
		t.Fatalf("pragma: %v", err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan index: %v", err)
		}
		if name == "idx_track_source_cache_youtube_video" {
			found = true
		}
	}
	if !found {
		t.Fatal("idx_track_source_cache_youtube_video is missing")
	}
}

func TestM69_1ExistingDatabaseRerunsRenamedMigration(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/m69-1.db"
	ctx := context.Background()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = '025_migration_interop.sql'`); err != nil {
		t.Fatalf("delete 025 row: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at_unix) VALUES ('024_migration_interop.sql', 1)`); err != nil {
		t.Fatalf("insert old 024 row: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen after renamed migration: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	var count int
	if err := reopened.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type = 'table' AND name = 'playlist_imports'`).Scan(&count); err != nil {
		t.Fatalf("check table: %v", err)
	}
	if count != 1 {
		t.Fatal("playlist_imports missing after re-run")
	}
}
