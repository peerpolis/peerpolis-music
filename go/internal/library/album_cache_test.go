package library

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestAlbumCacheEnqueueStatusCancelAndMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var versions int
	if err := db.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, "007_debrid_prefetch_album_cache.sql").Scan(&versions); err != nil {
		t.Fatalf("check migration: %v", err)
	}
	if versions != 1 {
		t.Fatal("migration 007 was not applied")
	}

	store := NewAlbumCacheStore(db)
	job := AlbumCacheJob{AlbumKey: "album-key", AlbumMBID: "mbid-1", ArtistName: "Artist", AlbumTitle: "Album"}
	created, err := store.Enqueue(ctx, job, []OfflineTrackSpec{
		{TrackKey: "t1", Title: "One", ArtistName: "Artist"},
		{TrackKey: "t2", Title: "Two", ArtistName: "Artist"},
	})
	if err != nil || !created {
		t.Fatalf("enqueue: created=%v err=%v", created, err)
	}
	if createdAgain, _ := store.Enqueue(ctx, job, nil); createdAgain {
		t.Fatal("re-enqueue should not create a second job")
	}
	tracks, err := store.Tracks(ctx, "album-key")
	if err != nil || len(tracks) != 2 {
		t.Fatalf("tracks = %d err=%v", len(tracks), err)
	}
	if err := store.SetTrackState(ctx, "album-key", "t1", AlbumTrackStateWarmed, 100, 100, ""); err != nil {
		t.Fatalf("set track state: %v", err)
	}
	if err := store.SetJobState(ctx, "album-key", AlbumCacheStateRunning, ""); err != nil {
		t.Fatalf("set job state: %v", err)
	}
	j, ok, err := store.GetJob(ctx, "album-key")
	if err != nil || !ok {
		t.Fatalf("get job: ok=%v err=%v", ok, err)
	}
	if j.CompletedTracks != 1 || j.TotalTracks != 2 {
		t.Fatalf("unexpected progress: %+v", j)
	}
	if err := store.Cancel(ctx, "album-key"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	j, _, _ = store.GetJob(ctx, "album-key")
	if j.State != AlbumCacheStateCanceled {
		t.Fatalf("state = %s, want canceled", j.State)
	}

	mgr := NewAlbumCacheManager(store, nil).WithEnabled(func() bool { return false })
	mgr.Start(ctx)
	items, err := mgr.Status(ctx, "album-key")
	if err != nil || len(items) != 1 {
		t.Fatalf("status items=%d err=%v", len(items), err)
	}
	mgr.Stop()
}

func TestAlbumCacheWorkerWarmAndPinSkip(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	store := NewAlbumCacheStore(db)
	warmer := &fakeAlbumWarmer{pinned: map[string]bool{"t2": true}}
	mgr := NewAlbumCacheManager(store, warmer).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithPinLookup(func(ctx context.Context, spec OfflineTrackSpec) (bool, error) {
			return warmer.pinned[spec.TrackKey], nil
		})
	mgr.Start(ctx)
	defer mgr.Stop()

	_, err = store.Enqueue(ctx, AlbumCacheJob{AlbumKey: "ak", AlbumTitle: "A"}, []OfflineTrackSpec{
		{TrackKey: "t1", Title: "One"},
		{TrackKey: "t2", Title: "Two"},
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	mgr.Kick()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok, _ := store.GetJob(ctx, "ak")
		if ok && (job.State == AlbumCacheStateDone || job.State == AlbumCacheStateError) {
			tracks, _ := store.Tracks(ctx, "ak")
			if len(tracks) != 2 {
				t.Fatalf("tracks = %d", len(tracks))
			}
			if tracks[0].State != AlbumTrackStateWarmed {
				t.Fatalf("t1 state = %s, want warmed", tracks[0].State)
			}
			if tracks[1].State != AlbumTrackStateSkippedPinned {
				t.Fatalf("t2 state = %s, want skipped_pinned", tracks[1].State)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("album cache job did not finish")
}

type fakeAlbumWarmer struct {
	pinned map[string]bool
}

func (f *fakeAlbumWarmer) ResolveWarmURL(_ context.Context, spec OfflineTrackSpec) (string, error) {
	return "file:///tmp/" + spec.TrackKey, nil
}
