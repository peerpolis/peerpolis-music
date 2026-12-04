package library

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newM19CloudStore(t *testing.T) *DebridCloudJobStore {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "m19.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Unix(1_730_000_000, 0).UTC()
	return NewDebridCloudJobStore(db).WithClock(func() time.Time { return now })
}

func m19Job(providerID, hash string) DebridCloudJob {
	return DebridCloudJob{
		ProviderID: providerID, InfoHash: hash, InfoHashV2: strings.Repeat("ab", 32),
		AlbumMBID: "album-1", AlbumTitle: "Discovery", ArtistName: "Daft Punk",
		Status:        DebridCloudQueued,
		SelectedFiles: []DebridCloudFile{{Index: 2, Path: "Album/02 - Track.flac", SizeBytes: 1000}},
		Tracklist:     []DebridCloudTrack{{Title: "Track", ArtistName: "Daft Punk", TrackNumber: 2}},
	}
}

func TestM19Migration011ShapeAndDedupe(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m19.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = '011_debrid_cloud_jobs.sql'`).Scan(&version); err != nil {
		t.Fatalf("schema_migrations: %v", err)
	}
	if version != 1 {
		t.Fatalf("migration 011 not applied")
	}
	var tables int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name IN ('debrid_cloud_jobs','debrid_stats')`).Scan(&tables); err != nil {
		t.Fatalf("tables: %v", err)
	}
	if tables != 2 {
		t.Fatalf("expected 2 tables, got %d", tables)
	}
	var indexes int
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='index' AND name LIKE 'idx_debrid_cloud_jobs_%'`).Scan(&indexes); err != nil {
		t.Fatalf("indexes: %v", err)
	}
	if indexes < 4 {
		t.Fatalf("expected >=4 indexes, got %d", indexes)
	}

	store := NewDebridCloudJobStore(db)
	job := m19Job("p1", strings.Repeat("a", 40))
	first, created, err := store.Create(ctx, job)
	if err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	second, created, err := store.Create(ctx, job)
	if err != nil || created {
		t.Fatalf("dedupe: created=%v err=%v", created, err)
	}
	if first.JobID != second.JobID {
		t.Fatalf("dedupe returned a different job")
	}
	if second.InfoHashV2 != strings.Repeat("ab", 32) {
		t.Fatalf("info_hash_v2 not round-tripped: %q", second.InfoHashV2)
	}
	if len(second.SelectedFiles) != 1 || second.SelectedFiles[0].Index != 2 {
		t.Fatalf("selected files lost: %+v", second.SelectedFiles)
	}
}

func TestM19ClaimQueuedIsAtomic(t *testing.T) {
	ctx := context.Background()
	store := newM19CloudStore(t)
	job := m19Job("p1", strings.Repeat("b", 40))
	if _, _, err := store.Create(ctx, job); err != nil {
		t.Fatalf("create: %v", err)
	}
	var wg sync.WaitGroup
	var claims int
	var mu sync.Mutex
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := store.ClaimQueued(ctx, "p1")
			if err == nil && ok {
				mu.Lock()
				claims++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if claims != 1 {
		t.Fatalf("expected exactly one claim, got %d", claims)
	}
}

func TestM19TerminalIdempotentAndStatusConstraints(t *testing.T) {
	ctx := context.Background()
	store := newM19CloudStore(t)
	job, _, err := store.Create(ctx, m19Job("p1", strings.Repeat("c", 40)))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.SetStatus(ctx, job.JobID, DebridCloudError, "provider_auth", "nope"); err != nil {
		t.Fatalf("terminal: %v", err)
	}
	got, err := store.Get(ctx, job.JobID)
	if err != nil || got.TerminalAt == 0 {
		t.Fatalf("terminal_at not set: %+v err=%v", got, err)
	}
	first := got.TerminalAt
	if err := store.SetStatus(ctx, job.JobID, DebridCloudError, "provider_auth", "nope"); err != nil {
		t.Fatalf("second terminal: %v", err)
	}
	got, _ = store.Get(ctx, job.JobID)
	if got.TerminalAt != first {
		t.Fatalf("terminal_at moved: %d != %d", got.TerminalAt, first)
	}
	if _, err := store.db.sqlDB.ExecContext(ctx,
		`INSERT INTO debrid_cloud_jobs (job_id, provider_id, info_hash, status) VALUES ('x','p','`+strings.Repeat("d", 40)+`','bogus')`); err == nil {
		t.Fatalf("CHECK constraint accepted bogus status")
	}
}

func TestM19FindActiveAndListByHash(t *testing.T) {
	ctx := context.Background()
	store := newM19CloudStore(t)
	hash := strings.Repeat("e", 40)
	downloading, _, err := store.Create(ctx, m19Job("p1", hash))
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	if err := store.SetStatus(ctx, downloading.JobID, DebridCloudDownloading, "", ""); err != nil {
		t.Fatalf("status: %v", err)
	}
	readyJob := m19Job("p2", hash)
	ready, _, err := store.Create(ctx, readyJob)
	if err != nil {
		t.Fatalf("create p2: %v", err)
	}
	if err := store.SetStatus(ctx, ready.JobID, DebridCloudReady, "", ""); err != nil {
		t.Fatalf("status ready: %v", err)
	}
	active, ok, err := store.FindActiveByHash(ctx, hash)
	if err != nil || !ok || active.JobID != ready.JobID {
		t.Fatalf("FindActiveByHash should prefer ready: %+v ok=%v err=%v", active, ok, err)
	}
	other, err := store.HasOtherActiveHash(ctx, hash, ready.JobID)
	if err != nil || !other {
		t.Fatalf("HasOtherActiveHash: %v %v", other, err)
	}
	list, err := store.ListByHash(ctx, hash)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListByHash: %d %v", len(list), err)
	}
	counts, err := store.Counts(ctx)
	if err != nil || counts.Ready != 1 || counts.Downloading != 1 {
		t.Fatalf("counts: %+v %v", counts, err)
	}
}

func TestM19DebridAvailabilityCountAndClear(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m19-avail.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	now := time.Unix(1_730_000_000, 0).UTC()
	store := NewDebridAvailabilityStore(db).WithClock(func() time.Time { return now })
	for i := 0; i < 3; i++ {
		if err := store.Put(ctx, DebridAvailabilityRecord{
			ProviderID: "p1", InfoHash: strings.Repeat("f", 40), FileIndex: -1,
			Available: true, CheckedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix(),
		}); err != nil {
			t.Fatalf("put: %v", err)
		}
	}
	entries, expired, err := store.Count(ctx, "")
	if err != nil {
		t.Fatalf("count: entries=%d expired=%d err=%v", entries, expired, err)
	}
	if entries != 1 || expired != 0 {
		t.Fatalf("expected one hash-level row, got entries=%d expired=%d", entries, expired)
	}
	cleared, err := store.ClearAll(ctx, "")
	if err != nil || cleared != 1 {
		t.Fatalf("clear: %d %v", cleared, err)
	}
	entries, _, _ = store.Count(ctx, "")
	if entries != 0 {
		t.Fatalf("entries after clear: %d", entries)
	}
}

func TestM19StatsAdditiveAndPersistent(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m19-stats.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	store := NewDebridStatsStore(db)
	row := DebridStatsRow{ScopeKey: "global", AvailabilityChecks: 2, AvailabilityHits: 1, StreamsOpened: 1}
	if err := store.AddDebridStats(ctx, []DebridStatsRow{row}); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := store.AddDebridStats(ctx, []DebridStatsRow{row}); err != nil {
		t.Fatalf("add2: %v", err)
	}
	rows, err := store.LoadDebridStats(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("load: %v %v", rows, err)
	}
	if rows[0].AvailabilityChecks != 4 || rows[0].AvailabilityHits != 2 || rows[0].StreamsOpened != 2 {
		t.Fatalf("not additive: %+v", rows[0])
	}
}
