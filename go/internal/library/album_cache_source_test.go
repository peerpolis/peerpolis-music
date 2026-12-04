package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- test doubles -----------------------------------------------------------

type countingAlbumWarmer struct {
	calls int64
}

func (w *countingAlbumWarmer) ResolveWarmURL(_ context.Context, spec OfflineTrackSpec) (string, error) {
	atomic.AddInt64(&w.calls, 1)
	return "file:///tmp/" + spec.TrackKey, nil
}

func (w *countingAlbumWarmer) count() int64 { return atomic.LoadInt64(&w.calls) }

type fakeAlbumWarmPlanner struct {
	mu       sync.Mutex
	calls    int
	requests []AlbumWarmPlanRequest
	plan     func(AlbumWarmPlanRequest) (AlbumWarmPlan, error)
}

func (f *fakeAlbumWarmPlanner) PlanAlbumWarm(_ context.Context, req AlbumWarmPlanRequest) (AlbumWarmPlan, error) {
	f.mu.Lock()
	f.calls++
	f.requests = append(f.requests, req)
	fn := f.plan
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return defaultAlbumWarmPlan(req), nil
}

func (f *fakeAlbumWarmPlanner) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type albumEventRecorder struct {
	mu     sync.Mutex
	events []map[string]any
}

func (r *albumEventRecorder) emit(_ string, payload any) {
	event, ok := payload.(map[string]any)
	if !ok {
		return
	}
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
}

func (r *albumEventRecorder) lastForState(state string) (map[string]any, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i]["state"] == state {
			return r.events[i], true
		}
	}
	return nil, false
}

func fileAlbumWarmTarget(sourceKey, infoHash, trackKey string) AlbumWarmTarget {
	return AlbumWarmTarget{
		TrackKey: trackKey, SourceKey: sourceKey, InfoHash: infoHash,
		Open: func(_ context.Context, spec OfflineTrackSpec) (*OfflineResolvedSource, error) {
			return &OfflineResolvedSource{StreamURL: "file:///tmp/" + spec.TrackKey}, nil
		},
	}
}

func defaultAlbumWarmPlan(req AlbumWarmPlanRequest) AlbumWarmPlan {
	infoHash := strings.Repeat("b", 40)
	plan := AlbumWarmPlan{
		SourceKey: "auto:test", SourceRelease: "Test Release", SourceTier: 4,
		SourceVisibility: "PUBLIC", InfoHash: infoHash,
		Targets: make(map[string]AlbumWarmTarget, len(req.Tracks)),
	}
	for _, spec := range req.Tracks {
		plan.Targets[spec.TrackKey] = fileAlbumWarmTarget(plan.SourceKey, infoHash, spec.TrackKey)
	}
	return plan
}

// --- helpers ----------------------------------------------------------------

func openAlbumCacheTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "metadata.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func waitAlbumJobTerminal(t *testing.T, store *AlbumCacheStore, albumKey string) AlbumCacheJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok, err := store.GetJob(context.Background(), albumKey)
		if err != nil {
			t.Fatalf("get job %q: %v", albumKey, err)
		}
		if ok && (job.State == AlbumCacheStateDone || job.State == AlbumCacheStateError || job.State == AlbumCacheStateCanceled) {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("album cache job %q did not reach a terminal state", albumKey)
	return AlbumCacheJob{}
}

func waitAlbumJobCondition(t *testing.T, store *AlbumCacheStore, albumKey string, fn func(AlbumCacheJob) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok, err := store.GetJob(context.Background(), albumKey)
		if err != nil {
			t.Fatalf("get job %q: %v", albumKey, err)
		}
		if ok && fn(job) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("album cache job %q did not reach the expected condition", albumKey)
}

func albumTrackStates(t *testing.T, store *AlbumCacheStore, albumKey string) map[string]string {
	t.Helper()
	tracks, err := store.Tracks(context.Background(), albumKey)
	if err != nil {
		t.Fatalf("list tracks %q: %v", albumKey, err)
	}
	out := make(map[string]string, len(tracks))
	for _, tr := range tracks {
		out[tr.TrackKey] = tr.State
	}
	return out
}

func newAutoAlbumTestJob(albumKey string) AlbumCacheJob {
	return AlbumCacheJob{AlbumKey: albumKey, AlbumMBID: albumKey, ArtistName: "Artist", AlbumTitle: "Album"}
}

// --- G1 ---------------------------------------------------------------------

func TestAlbumCacheSourceAutoJobUsesPlannerNotLegacyWarmer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	warmer := &countingAlbumWarmer{}
	planner := &fakeAlbumWarmPlanner{}
	events := &albumEventRecorder{}
	mgr := NewAlbumCacheManager(store, warmer).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner).
		WithEmitter(events.emit)
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-g1"
	created, requeued, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{
		InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	})
	if err != nil || !created || requeued {
		t.Fatalf("enqueue auto: created=%v requeued=%v err=%v", created, requeued, err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{
		{TrackKey: "t1", Title: "One", ArtistName: "Artist"},
		{TrackKey: "t2", Title: "Two", ArtistName: "Artist"},
	}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()

	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateDone {
		t.Fatalf("job state = %q last_error=%q, want done", job.State, job.LastError)
	}
	if got := planner.callCount(); got != 1 {
		t.Fatalf("planner calls = %d, want exactly 1", got)
	}
	if got := warmer.count(); got != 0 {
		t.Fatalf("legacy warmer calls = %d, want 0 for an auto job with a planner", got)
	}
	states := albumTrackStates(t, store, albumKey)
	for _, key := range []string{"t1", "t2"} {
		if states[key] != AlbumTrackStateWarmed {
			t.Fatalf("%s state = %q, want warmed", key, states[key])
		}
	}
	job, ok, err := store.GetJob(ctx, albumKey)
	if err != nil || !ok {
		t.Fatalf("get job: ok=%v err=%v", ok, err)
	}
	if job.Origin != AlbumCacheOriginAuto {
		t.Fatalf("origin = %q, want auto", job.Origin)
	}
	if job.SourceRelease != "Test Release" || job.SourceTier != 4 || job.SourceVisibility != "PUBLIC" || job.SourceMixed {
		t.Fatalf("persisted source = %+v", job)
	}
	if job.SourceInfoHash != strings.Repeat("b", 40) {
		t.Fatalf("persisted source info hash = %q", job.SourceInfoHash)
	}

	// Status projection must expose release/tier/visibility/mixed but never hashes/root/group.
	items, err := mgr.Status(ctx, albumKey)
	if err != nil || len(items) != 1 {
		t.Fatalf("status: items=%d err=%v", len(items), err)
	}
	statusJSON, _ := json.Marshal(items)
	statusText := string(statusJSON)
	if !strings.Contains(statusText, `"source_release":"Test Release"`) || !strings.Contains(statusText, `"source_tier":4`) {
		t.Fatalf("status missing source projection: %s", statusText)
	}
	for _, secret := range []string{strings.Repeat("b", 40), "info_hash", "pieces_root", "group_id"} {
		if strings.Contains(statusText, secret) {
			t.Fatalf("status leaked %q: %s", secret, statusText)
		}
	}

	// cache.album.updated carries the same privacy-safe projection.
	event, ok := events.lastForState(AlbumCacheStateDone)
	if !ok {
		t.Fatal("no done cache.album.updated event recorded")
	}
	if event["source_release"] != "Test Release" || event["source_tier"] != 4 ||
		event["source_visibility"] != "PUBLIC" || event["source_mixed"] != false || event["origin"] != AlbumCacheOriginAuto {
		t.Fatalf("event source projection = %+v", event)
	}
	eventJSON, _ := json.Marshal(event)
	for _, secret := range []string{strings.Repeat("b", 40), "source_info_hash", "source_pieces_root", "source_group_id"} {
		if strings.Contains(string(eventJSON), secret) {
			t.Fatalf("event leaked %q: %s", secret, string(eventJSON))
		}
	}
}

// --- G2 ---------------------------------------------------------------------

func TestAlbumCacheSourcePlanSecondaryAndUnmatched(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	planner := &fakeAlbumWarmPlanner{plan: func(req AlbumWarmPlanRequest) (AlbumWarmPlan, error) {
		targets := map[string]AlbumWarmTarget{
			"t1": fileAlbumWarmTarget("external:aaaa", strings.Repeat("a", 40), "t1"),
			"t2": fileAlbumWarmTarget("external:cccc", strings.Repeat("c", 40), "t2"),
		}
		return AlbumWarmPlan{
			SourceKey: "external:aaaa", SourceRelease: "Release A", SourceTier: 4,
			SourceVisibility: "PUBLIC", InfoHash: strings.Repeat("a", 40),
			Mixed: true, Targets: targets, Unmatched: []string{"t3"},
		}, nil
	}}
	mgr := NewAlbumCacheManager(store, &countingAlbumWarmer{}).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner)
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-g2"
	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{
		{TrackKey: "t1", Title: "One"},
		{TrackKey: "t2", Title: "Two"},
		{TrackKey: "t3", Title: "Three"},
	}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()

	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateError || job.LastError != "unmatched_tracks" {
		t.Fatalf("job = state %q last_error %q, want error/unmatched_tracks", job.State, job.LastError)
	}
	if !job.SourceMixed {
		t.Fatal("source_mixed was not persisted for a mixed plan")
	}
	states := albumTrackStates(t, store, albumKey)
	if states["t1"] != AlbumTrackStateWarmed || states["t2"] != AlbumTrackStateWarmed {
		t.Fatalf("covered tracks = %+v, want warmed", states)
	}
	if states["t3"] != AlbumTrackStateError {
		t.Fatalf("unmatched track state = %q, want error", states["t3"])
	}
	tracks, _ := store.Tracks(ctx, albumKey)
	for _, tr := range tracks {
		if tr.TrackKey == "t3" && tr.LastError != "unmatched" {
			t.Fatalf("unmatched track last_error = %q", tr.LastError)
		}
	}
}

func TestAlbumCacheSourcePlanFailureReasons(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	planner := &fakeAlbumWarmPlanner{plan: func(AlbumWarmPlanRequest) (AlbumWarmPlan, error) {
		return AlbumWarmPlan{}, ErrAlbumWarmNoSource
	}}
	mgr := NewAlbumCacheManager(store, &countingAlbumWarmer{}).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner)
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-no-source"
	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()
	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateError || job.LastError != "no_source" {
		t.Fatalf("no-source job = %+v, want error/no_source", job)
	}
}

func TestAlbumCacheSourcePlanErrorDoesNotOverwriteCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	started := make(chan struct{})
	planner := &fakeAlbumWarmPlanner{plan: func(req AlbumWarmPlanRequest) (AlbumWarmPlan, error) {
		close(started)
		<-ctx.Done()
		return AlbumWarmPlan{}, ctx.Err()
	}}
	mgr := NewAlbumCacheManager(store, &countingAlbumWarmer{}).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner)
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-canceled-plan"
	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("planner was never called")
	}
	if err := mgr.Cancel(ctx, albumKey); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	cancel()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok, err := store.GetJob(context.Background(), albumKey)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if ok && job.State == AlbumCacheStateCanceled && job.LastError == "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("canceled job state was overwritten by the plan failure")
}

// --- G3 ---------------------------------------------------------------------

func TestAlbumCacheEnqueueAutoStateMachineAndCooldown(t *testing.T) {
	ctx := context.Background()
	db := openAlbumCacheTestDB(t)
	now := time.Unix(1_700_000_000, 0).UTC()
	store := NewAlbumCacheStore(db).WithClock(func() time.Time { return now })
	job := newAutoAlbumTestJob("ak")
	hash1 := strings.Repeat("1", 40)
	hash2 := strings.Repeat("2", 40)
	hash3 := strings.Repeat("3", 40)

	created, requeued, err := store.EnqueueAuto(ctx, job, AlbumSourceHint{})
	if err != nil || !created || requeued {
		t.Fatalf("first enqueue: created=%v requeued=%v err=%v", created, requeued, err)
	}
	stored, ok, _ := store.GetJob(ctx, "ak")
	if !ok || stored.Origin != AlbumCacheOriginAuto || stored.State != AlbumCacheStateQueued {
		t.Fatalf("created job = %+v ok=%v", stored, ok)
	}
	if stored.SourceInfoHash != "" {
		t.Fatalf("created job unexpectedly has hint %q", stored.SourceInfoHash)
	}

	// Queued: fill a missing hint, then never replace an existing hint.
	if created, requeued, err = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash1}); err != nil || created || requeued {
		t.Fatalf("queued fill hint: created=%v requeued=%v err=%v", created, requeued, err)
	}
	stored, _, _ = store.GetJob(ctx, "ak")
	if stored.SourceInfoHash != hash1 {
		t.Fatalf("queued hint fill = %q, want %q", stored.SourceInfoHash, hash1)
	}
	if created, requeued, _ = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash2}); created || requeued {
		t.Fatalf("queued existing hint must be a no-op: created=%v requeued=%v", created, requeued)
	}
	stored, _, _ = store.GetJob(ctx, "ak")
	if stored.SourceInfoHash != hash1 {
		t.Fatalf("queued hint was replaced: %q", stored.SourceInfoHash)
	}

	tracks := []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}, {TrackKey: "t2", Title: "Two"}, {TrackKey: "t3", Title: "Three"}}
	if err := store.AddTracks(ctx, "ak", tracks); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	if err := store.SetTrackState(ctx, "ak", "t1", AlbumTrackStateWarmed, 100, 100, ""); err != nil {
		t.Fatalf("warm t1: %v", err)
	}
	if err := store.SetTrackState(ctx, "ak", "t2", AlbumTrackStateError, 0, 0, "boom"); err != nil {
		t.Fatalf("fail t2: %v", err)
	}
	if err := store.SetTrackState(ctx, "ak", "t3", AlbumTrackStateCanceled, 0, 0, ""); err != nil {
		t.Fatalf("cancel t3: %v", err)
	}

	// Running: no-op.
	if err := store.SetJobState(ctx, "ak", AlbumCacheStateRunning, ""); err != nil {
		t.Fatalf("set running: %v", err)
	}
	if created, requeued, _ = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash2}); created || requeued {
		t.Fatalf("running job must be a no-op: created=%v requeued=%v", created, requeued)
	}
	if stored, _, _ = store.GetJob(ctx, "ak"); stored.State != AlbumCacheStateRunning {
		t.Fatalf("running job state = %q", stored.State)
	}

	// Done: no restart.
	if err := store.SetJobState(ctx, "ak", AlbumCacheStateDone, ""); err != nil {
		t.Fatalf("set done: %v", err)
	}
	if created, requeued, _ = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash2}); created || requeued {
		t.Fatalf("done job must never restart: created=%v requeued=%v", created, requeued)
	}
	if stored, _, _ = store.GetJob(ctx, "ak"); stored.State != AlbumCacheStateDone {
		t.Fatalf("done job state = %q", stored.State)
	}

	// Error within the retry cooldown: no-op.
	if err := store.SetJobState(ctx, "ak", AlbumCacheStateError, "boom"); err != nil {
		t.Fatalf("set error: %v", err)
	}
	if err := store.SetJobSourceResolved(ctx, "ak", AlbumWarmPlan{
		InfoHash: hash2, SourceRelease: "Release B", SourceTier: 4,
		SourceVisibility: "PUBLIC", Mixed: true,
	}); err != nil {
		t.Fatalf("set source resolved: %v", err)
	}
	if created, requeued, _ = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash3}); created || requeued {
		t.Fatalf("error job inside cooldown must be a no-op: created=%v requeued=%v", created, requeued)
	}
	if stored, _, _ = store.GetJob(ctx, "ak"); stored.State != AlbumCacheStateError {
		t.Fatalf("cooldown job state = %q", stored.State)
	}

	// After the cooldown: requeue only failed/canceled tracks, replace the hint and clear mixed.
	now = now.Add(albumCacheRetryCooldownSeconds * time.Second)
	created, requeued, err = store.EnqueueAuto(ctx, job, AlbumSourceHint{InfoHash: hash3})
	if err != nil || created || !requeued {
		t.Fatalf("cooldown requeue: created=%v requeued=%v err=%v", created, requeued, err)
	}
	stored, _, _ = store.GetJob(ctx, "ak")
	if stored.State != AlbumCacheStateQueued || stored.SourceInfoHash != hash3 || stored.SourceMixed {
		t.Fatalf("requeued job = %+v, want queued/new hint/no mixed", stored)
	}
	states := albumTrackStates(t, store, "ak")
	if states["t1"] != AlbumTrackStateWarmed {
		t.Fatalf("t1 state = %q, want warmed preserved", states["t1"])
	}
	if states["t2"] != AlbumTrackStateQueued || states["t3"] != AlbumTrackStateQueued {
		t.Fatalf("failed/canceled tracks were not requeued: %+v", states)
	}

	// The auto-cache-disabled terminal reason ignores the cooldown.
	now = now.Add(5 * time.Minute)
	if err := store.SetJobState(ctx, "ak", AlbumCacheStateError, AlbumCacheAutoDisabledError); err != nil {
		t.Fatalf("set disabled error: %v", err)
	}
	if created, requeued, _ = store.EnqueueAuto(ctx, job, AlbumSourceHint{}); created || !requeued {
		t.Fatalf("auto_cache_disabled must requeue immediately: created=%v requeued=%v", created, requeued)
	}
	// The stored hint is retained when the new hint carries no identity.
	stored, _, _ = store.GetJob(ctx, "ak")
	if stored.SourceInfoHash != hash3 {
		t.Fatalf("stored hint was not retained: %q", stored.SourceInfoHash)
	}

	// Manual Enqueue keeps its old semantics and clears the auto hint.
	if _, err := store.Enqueue(ctx, job, nil); err != nil {
		t.Fatalf("manual enqueue: %v", err)
	}
	stored, _, _ = store.GetJob(ctx, "ak")
	if stored.Origin != AlbumCacheOriginManual || stored.State != AlbumCacheStateQueued {
		t.Fatalf("manual job = %+v", stored)
	}
	if stored.SourceInfoHash != "" || stored.SourceRelease != "" || stored.SourceMixed {
		t.Fatalf("manual enqueue did not clear the source hint: %+v", stored)
	}
}

func TestAlbumCacheEnqueueAutoConcurrentSingleJob(t *testing.T) {
	ctx := context.Background()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	job := newAutoAlbumTestJob("ak-concurrent")
	hint := AlbumSourceHint{InfoHash: strings.Repeat("a", 40)}

	const goroutines = 16
	var wg sync.WaitGroup
	var createdCount int32
	errCh := make(chan error, goroutines)
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, _, err := store.EnqueueAuto(ctx, job, hint)
			if err != nil {
				errCh <- err
				return
			}
			if created {
				atomic.AddInt32(&createdCount, 1)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent enqueue error: %v", err)
	}
	if got := atomic.LoadInt32(&createdCount); got != 1 {
		t.Fatalf("created jobs = %d, want exactly 1", got)
	}
	jobs, err := store.ListJobs(ctx, "ak-concurrent")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %d err=%v, want one job", len(jobs), err)
	}
}

// --- G4 ---------------------------------------------------------------------

func TestAlbumCacheAutoEnabledGateSkipsResolve(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	planner := &fakeAlbumWarmPlanner{}
	warmer := &countingAlbumWarmer{}
	mgr := NewAlbumCacheManager(store, warmer).
		WithEnabled(func() bool { return false }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner)
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-g4-disabled"
	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	start := time.Now()
	mgr.Kick()
	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateError || job.LastError != AlbumCacheAutoDisabledError {
		t.Fatalf("auto disabled job = %+v, want error/auto_cache_disabled", job)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("disabled auto job took %s; it must not sleep", elapsed)
	}
	if planner.callCount() != 0 {
		t.Fatalf("planner calls = %d, want 0 while auto cache is disabled", planner.callCount())
	}
	if warmer.count() != 0 {
		t.Fatalf("legacy warmer calls = %d, want 0", warmer.count())
	}
	states := albumTrackStates(t, store, albumKey)
	if states["t1"] != AlbumTrackStateQueued {
		t.Fatalf("track state = %q, want queued (no track work)", states["t1"])
	}
}

func TestAlbumCacheManualJobIgnoresEnabledGate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	warmer := &countingAlbumWarmer{}
	mgr := NewAlbumCacheManager(store, warmer).
		WithEnabled(func() bool { return false }).
		WithPolicy(func() (bool, bool) { return false, false })
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-g4-manual"
	if _, err := store.Enqueue(ctx, newAutoAlbumTestJob(albumKey), []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}}); err != nil {
		t.Fatalf("manual enqueue: %v", err)
	}
	mgr.Kick()
	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateDone {
		t.Fatalf("manual job = %+v, want done", job)
	}
	if job.Origin != AlbumCacheOriginManual {
		t.Fatalf("manual origin = %q", job.Origin)
	}
	if warmer.count() == 0 {
		t.Fatal("manual job did not use the legacy warmer")
	}
}

func TestAlbumCachePinnedTrackSkippedInPlannerJob(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	mgr := NewAlbumCacheManager(store, &countingAlbumWarmer{}).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(&fakeAlbumWarmPlanner{}).
		WithPinLookup(func(_ context.Context, spec OfflineTrackSpec) (bool, error) {
			return spec.TrackKey == "t2", nil
		})
	mgr.Start(ctx)
	defer mgr.Stop()

	albumKey := "mbid-g4-pinned"
	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob(albumKey), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, albumKey, []OfflineTrackSpec{
		{TrackKey: "t1", Title: "One"}, {TrackKey: "t2", Title: "Two"},
	}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()
	job := waitAlbumJobTerminal(t, store, albumKey)
	if job.State != AlbumCacheStateDone {
		t.Fatalf("job = %+v, want done", job)
	}
	states := albumTrackStates(t, store, albumKey)
	if states["t1"] != AlbumTrackStateWarmed || states["t2"] != AlbumTrackStateSkippedPinned {
		t.Fatalf("track states = %+v", states)
	}
}

func TestAlbumCachePolicyDeferralCancelIsImmediate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	db := openAlbumCacheTestDB(t)
	store := NewAlbumCacheStore(db)
	mgr := NewAlbumCacheManager(store, &countingAlbumWarmer{}).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return true, false })
	mgr.Start(ctx)

	if _, _, err := store.EnqueueAuto(ctx, newAutoAlbumTestJob("mbid-g4-defer"), AlbumSourceHint{}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.AddTracks(ctx, "mbid-g4-defer", []OfflineTrackSpec{{TrackKey: "t1", Title: "One"}}); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()
	waitAlbumJobCondition(t, store, "mbid-g4-defer", func(job AlbumCacheJob) bool {
		return job.LastError == "offline"
	})
	start := time.Now()
	cancel()
	mgr.Stop()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("stopping a deferred job took %s; canceling must not wait for the 20s sleep", elapsed)
	}
}

// --- G5 ---------------------------------------------------------------------

func TestAlbumCacheMigration013SourceColumns(t *testing.T) {
	ctx := context.Background()
	db := openAlbumCacheTestDB(t)

	var applied int
	if err := db.sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, "013_album_cache_source.sql").Scan(&applied); err != nil {
		t.Fatalf("check migration: %v", err)
	}
	if applied != 1 {
		t.Fatal("migration 013_album_cache_source.sql was not applied")
	}

	columns := map[string]string{}
	rows, err := db.sqlDB.QueryContext(ctx, `PRAGMA table_info(album_cache_jobs)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	for rows.Next() {
		var (
			cid          int
			name, ctype  string
			notNull, pk  int
			defaultValue sql.NullString
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &defaultValue, &pk); err != nil {
			_ = rows.Close()
			t.Fatalf("scan table_info: %v", err)
		}
		columns[name] = defaultValue.String
	}
	_ = rows.Close()

	wantDefaults := map[string]string{
		"origin":              "'auto'",
		"source_info_hash":    "''",
		"source_info_hash_v2": "''",
		"source_pieces_root":  "''",
		"source_group_id":     "''",
		"source_visibility":   "''",
		"source_tier":         "0",
		"source_release":      "''",
		"source_mixed":        "0",
	}
	for column, want := range wantDefaults {
		got, ok := columns[column]
		if !ok {
			t.Fatalf("missing column album_cache_jobs.%s", column)
		}
		if got != want {
			t.Fatalf("column %s default = %q, want %q", column, got, want)
		}
	}

	// Rows written with only pre-013 columns remain readable with auto/empty defaults.
	if _, err := db.sqlDB.ExecContext(ctx, `
		INSERT INTO album_cache_jobs (album_key, state, enqueued_at, updated_at)
		VALUES ('legacy-row', 'queued', 1, 1)`); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	store := NewAlbumCacheStore(db)
	job, ok, err := store.GetJob(ctx, "legacy-row")
	if err != nil || !ok {
		t.Fatalf("get legacy job: ok=%v err=%v", ok, err)
	}
	if job.Origin != AlbumCacheOriginAuto {
		t.Fatalf("legacy row origin = %q, want auto", job.Origin)
	}
	if job.SourceInfoHash != "" || job.SourceInfoHashV2 != "" || job.SourcePiecesRoot != "" ||
		job.SourceGroupID != "" || job.SourceVisibility != "" || job.SourceRelease != "" ||
		job.SourceTier != 0 || job.SourceMixed {
		t.Fatalf("legacy row source defaults = %+v", job)
	}
}
