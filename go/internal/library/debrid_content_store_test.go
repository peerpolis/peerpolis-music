package library

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openContentDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "m32-content.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func contentTestInput(albumKey, provider, hash string) DebridContentMappingInput {
	return DebridContentMappingInput{
		AlbumKey: albumKey, AlbumMBID: albumKey, AlbumTitle: "Album", ArtistName: "Artist",
		ReleaseTitle: "Album (FLAC)", ProviderID: provider, InfoHash: hash,
		InfoHashV2: strings.Repeat("b", 64), SourceDownloadID: "dl_1",
		Files: []DebridContentFile{
			{TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One", FileIndex: 3, FilePath: "01 - One.flac", SizeBytes: 100},
			{TrackKey: "rec-2", RecordingMBID: "rec-2", Title: "Two", FileIndex: 4, FilePath: "02 - Two.flac", SizeBytes: 200},
		},
	}
}

func TestM32Migration016CreatesMappingAndJobColumns(t *testing.T) {
	db := openContentDB(t)
	for _, table := range []string{"debrid_content_map", "debrid_content_files"} {
		var n int
		if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
	var versionCount int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version='016_debrid_content_map.sql'`).Scan(&versionCount); err != nil || versionCount != 1 {
		t.Fatalf("migration 016 not recorded: %v", err)
	}
	store := NewDebridCloudJobStore(db)
	job, _, err := store.Create(context.Background(), DebridCloudJob{
		ProviderID: "prov", InfoHash: strings.Repeat("a", 40), Status: DebridCloudQueued,
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if job.Origin != "user" || job.AlbumKey != "" || job.MappingID != "" {
		t.Fatalf("job defaults = origin %q album_key %q mapping_id %q", job.Origin, job.AlbumKey, job.MappingID)
	}
}

func TestM32UpsertFromDownloadIsIdempotent(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	hash := strings.Repeat("c", 40)

	first, err := store.UpsertFromDownload(ctx, contentTestInput("album-1", "prov", hash))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if first.State != DebridContentMapped || len(first.Files) != 2 {
		t.Fatalf("first = state %q files %d", first.State, len(first.Files))
	}
	second, err := store.UpsertFromDownload(ctx, contentTestInput("album-1", "prov", hash))
	if err != nil {
		t.Fatalf("upsert 2: %v", err)
	}
	if second.MapID != first.MapID {
		t.Fatalf("map id changed: %q vs %q", first.MapID, second.MapID)
	}
	var rows int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM debrid_content_map`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("map rows = %d (%v)", rows, err)
	}
	var files int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM debrid_content_files`).Scan(&files); err != nil || files != 2 {
		t.Fatalf("file rows = %d (%v)", files, err)
	}
}

func TestM32UpsertDoesNotDemoteCached(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	hash := strings.Repeat("d", 40)
	m, err := store.UpsertFromDownload(ctx, contentTestInput("album-2", "prov", hash))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.SetState(ctx, m.MapID, DebridContentCached, "", 1234); err != nil {
		t.Fatalf("set state: %v", err)
	}
	if _, err := store.UpsertFromDownload(ctx, contentTestInput("album-2", "prov", hash)); err != nil {
		t.Fatalf("upsert again: %v", err)
	}
	got, ok, err := store.Get(ctx, m.MapID)
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	if got.State != DebridContentCached || got.CheckedAt != 1234 {
		t.Fatalf("cached demoted: state %q checked_at %d", got.State, got.CheckedAt)
	}
}

func TestM32MappingStoresNoSecrets(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	in := contentTestInput("album-3", "prov", strings.Repeat("e", 40))
	in.ReleaseTitle = "Album (FLAC)"
	if _, err := store.UpsertFromDownload(context.Background(), in); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	rows, err := db.SQL().Query(`SELECT album_key, release_title, info_hash, info_hash_v2, map_id FROM debrid_content_map`)
	if err != nil {
		t.Fatalf("query map: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var albumKey, release, h1, h2, id string
		if err := rows.Scan(&albumKey, &release, &h1, &h2, &id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		for _, v := range []string{albumKey, release, h1, h2, id} {
			low := strings.ToLower(v)
			for _, forbidden := range []string{"http://", "https://", "magnet:", "token", "authorization", "xt=urn"} {
				if strings.Contains(low, forbidden) {
					t.Fatalf("mapping row leaked %q in %q", forbidden, v)
				}
			}
		}
	}
	files, err := db.SQL().Query(`SELECT file_path FROM debrid_content_files`)
	if err != nil {
		t.Fatalf("query files: %v", err)
	}
	defer files.Close()
	for files.Next() {
		var path string
		if err := files.Scan(&path); err != nil {
			t.Fatalf("scan path: %v", err)
		}
		if strings.HasPrefix(path, "/") || strings.Contains(path, ":\\") {
			t.Fatalf("file_path looks like a local path: %q", path)
		}
	}
}

func TestM32ListCachedByAlbumHonoursFreshness(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	hash := strings.Repeat("f", 40)
	m, err := store.UpsertFromDownload(ctx, contentTestInput("album-4", "prov", hash))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.SetState(ctx, m.MapID, DebridContentCached, "", 1000); err != nil {
		t.Fatalf("set state: %v", err)
	}
	fresh, err := store.ListCachedByAlbum(ctx, "album-4", 900)
	if err != nil || len(fresh) != 1 || len(fresh[0].Files) != 2 {
		t.Fatalf("fresh list = %d (%v)", len(fresh), err)
	}
	stale, err := store.ListCachedByAlbum(ctx, "album-4", 2000)
	if err != nil || len(stale) != 0 {
		t.Fatalf("stale list = %d (%v)", len(stale), err)
	}
}

func TestM32ResolveTrackAndSetRetry(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	hash := strings.Repeat("1", 40)
	m, err := store.UpsertFromDownload(ctx, contentTestInput("album-5", "prov", hash))
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := store.SetState(ctx, m.MapID, DebridContentCached, "", 500); err != nil {
		t.Fatalf("set state: %v", err)
	}
	gotMap, file, ok, err := store.ResolveTrack(ctx, "album-5", "rec-2")
	if err != nil || !ok {
		t.Fatalf("resolve: %v %v", ok, err)
	}
	if gotMap.MapID != m.MapID || file.FileIndex != 4 || file.FilePath != "02 - Two.flac" {
		t.Fatalf("resolved = %+v %+v", gotMap.MapID, file)
	}
	if err := store.SetRetry(ctx, m.MapID, 2, 9000, "provider_unavailable"); err != nil {
		t.Fatalf("set retry: %v", err)
	}
	due, err := store.DueForRetry(ctx, 9500, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %d (%v)", len(due), err)
	}
	none, err := store.DueForRetry(ctx, 8000, 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("not due = %d (%v)", len(none), err)
	}
}

func TestM32RecordFileHintBackfills(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	hash := strings.Repeat("2", 40)
	m, err := store.UpsertFromDownload(ctx, DebridContentMappingInput{
		AlbumKey: "album-6", ProviderID: "prov", InfoHash: hash,
		Files: []DebridContentFile{{TrackKey: "rec-9", Title: "Nine", FileIndex: -1}},
	})
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	n, err := store.RecordFileHint(ctx, DebridFileHint{
		ProviderID: "prov", InfoHash: hash, TrackKey: "rec-9", Title: "Nine",
		FileIndex: 7, FilePath: "09 - Nine.flac", SizeBytes: 999,
	})
	if err != nil || n != 1 {
		t.Fatalf("hint = %d (%v)", n, err)
	}
	got, ok, err := store.Get(ctx, m.MapID)
	if err != nil || !ok {
		t.Fatalf("get: %v %v", ok, err)
	}
	if got.Files[0].FileIndex != 7 || got.Files[0].State != DebridContentFileMatched {
		t.Fatalf("file = %+v", got.Files[0])
	}
	// Unknown hash never creates a row.
	n, err = store.RecordFileHint(ctx, DebridFileHint{ProviderID: "prov", InfoHash: strings.Repeat("3", 40), TrackKey: "x", FileIndex: 1})
	if err != nil || n != 0 {
		t.Fatalf("unknown hint = %d (%v)", n, err)
	}
}

func TestM32SweepRetention(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	fixed := time.Unix(1_000_000, 0).UTC()
	store.WithClock(func() time.Time { return fixed })
	ctx := context.Background()

	failed, err := store.UpsertFromDownload(ctx, contentTestInput("album-old-failed", "prov", strings.Repeat("4", 40)))
	if err != nil {
		t.Fatalf("upsert failed: %v", err)
	}
	if err := store.SetState(ctx, failed.MapID, DebridContentFailed, "x", 0); err != nil {
		t.Fatalf("state: %v", err)
	}
	cached, err := store.UpsertFromDownload(ctx, contentTestInput("album-old-cached", "prov", strings.Repeat("5", 40)))
	if err != nil {
		t.Fatalf("upsert cached: %v", err)
	}
	if err := store.SetState(ctx, cached.MapID, DebridContentCached, "", fixed.Unix()); err != nil {
		t.Fatalf("state: %v", err)
	}

	now := fixed.AddDate(0, 0, 40).Unix()
	if _, err := store.Sweep(ctx, now); err != nil {
		t.Fatalf("sweep 40d: %v", err)
	}
	if _, ok, _ := store.Get(ctx, failed.MapID); ok {
		t.Fatal("failed row older than 30 days was not swept")
	}
	if _, ok, _ := store.Get(ctx, cached.MapID); !ok {
		t.Fatal("fresh cached row was swept too early")
	}
	now = fixed.AddDate(0, 0, 200).Unix()
	if _, err := store.Sweep(ctx, now); err != nil {
		t.Fatalf("sweep 200d: %v", err)
	}
	if _, ok, _ := store.Get(ctx, cached.MapID); ok {
		t.Fatal("cached row older than 180 days was not swept")
	}
}

func TestM32Counts(t *testing.T) {
	db := openContentDB(t)
	store := NewDebridContentStore(db)
	ctx := context.Background()
	m1, err := store.UpsertFromDownload(ctx, contentTestInput("album-7", "prov", strings.Repeat("6", 40)))
	if err != nil {
		t.Fatalf("upsert 1: %v", err)
	}
	if err := store.SetState(ctx, m1.MapID, DebridContentCached, "", 1); err != nil {
		t.Fatalf("state 1: %v", err)
	}
	_, err = store.UpsertFromDownload(ctx, contentTestInput("album-8", "prov", strings.Repeat("7", 40)))
	if err != nil {
		t.Fatalf("upsert 2: %v", err)
	}
	counts, err := store.Counts(ctx)
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	if counts.Rows != 2 || counts.Cached != 1 || counts.Files != 4 {
		t.Fatalf("counts = %+v", counts)
	}
}
