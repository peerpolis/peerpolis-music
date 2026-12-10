package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// --- helpers ----------------------------------------------------------------

func startM21Router(t *testing.T) *Router {
	t.Helper()
	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel: "error", ConfigDir: filepath.Join(base, "config"),
		CacheDir: filepath.Join(base, "cache"), DisableDaemon: true,
	}, func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(func() { router.Stop() })
	return router
}

func m21Tracks(n int) []library.OfflineTrackSpec {
	out := make([]library.OfflineTrackSpec, 0, n)
	for i := 1; i <= n; i++ {
		key := fmt.Sprintf("rec-%02d", i)
		out = append(out, library.OfflineTrackSpec{
			TrackKey: key, RecordingMBID: key, Title: fmt.Sprintf("Track %d", i),
			ArtistName: "Artist", AlbumTitle: "Album",
		})
	}
	return out
}

func m21TrackKeys(tracks []library.OfflineTrackSpec) []string {
	out := make([]string, 0, len(tracks))
	for _, spec := range tracks {
		out = append(out, spec.TrackKey)
	}
	return out
}

func m21CandidateMap(keys []string, hash string) map[string]resolvers.StreamCandidate {
	out := make(map[string]resolvers.StreamCandidate, len(keys))
	for _, key := range keys {
		out[key] = resolvers.StreamCandidate{
			CandidateID: "cand-" + key, Tier: resolvers.TierExternal,
			InfoHash: hash, Visibility: "PUBLIC", FileName: key + ".flac",
		}
	}
	return out
}

func m21ExternalSource(sourceID, hash, release string, keys []string, matched, total int) resolvers.AlbumSource {
	return resolvers.AlbumSource{
		SourceID: sourceID, ReleaseTitle: release, Tier: resolvers.TierExternal,
		Visibility: "PUBLIC", InfoHash: hash, MatchedTracks: matched, TotalTracks: total,
		Percent: 100, CoverageComplete: matched == total, Downloadable: true,
		TrackCandidates: m21CandidateMap(keys, hash),
	}
}

func m21GroupSource(sourceID, groupID, visibility, release string, keys []string, hash string) resolvers.AlbumSource {
	if strings.TrimSpace(hash) == "" {
		hash = strings.Repeat("e", 40)
	}
	cands := make(map[string]resolvers.StreamCandidate, len(keys))
	for _, key := range keys {
		cands[key] = resolvers.StreamCandidate{
			CandidateID: sourceID + "-" + key, Tier: resolvers.TierLocal, GroupID: groupID,
			Visibility: visibility, InfoHash: hash, FileName: key + ".flac",
		}
	}
	return resolvers.AlbumSource{
		SourceID: sourceID, ReleaseTitle: release, Tier: resolvers.TierLocal,
		GroupID: groupID, Visibility: visibility, MatchedTracks: len(keys), TotalTracks: len(keys),
		Percent: 100, CoverageComplete: true, Downloadable: true, TrackCandidates: cands,
	}
}

func m21OpenFile(_ context.Context, _ resolvers.StreamCandidate, spec library.OfflineTrackSpec) (string, error) {
	return "file:///tmp/" + spec.TrackKey, nil
}

func m21TargetSourceKeys(plan library.AlbumWarmPlan) map[string]struct{} {
	out := make(map[string]struct{}, len(plan.Targets))
	for _, target := range plan.Targets {
		out[target.SourceKey] = struct{}{}
	}
	return out
}

func m21WaitTerminalJob(t *testing.T, store *library.AlbumCacheStore, albumKey string) library.AlbumCacheJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok, err := store.GetJob(context.Background(), albumKey)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if ok && (job.State == library.AlbumCacheStateDone || job.State == library.AlbumCacheStateError ||
			job.State == library.AlbumCacheStateCanceled) {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("job %q did not reach a terminal state", albumKey)
	return library.AlbumCacheJob{}
}

// --- A1 ---------------------------------------------------------------------

func TestM21PlannerPrefersExactPlayedExternalSource(t *testing.T) {
	tracks := m21Tracks(12)
	keys := m21TrackKeys(tracks)
	hashA := strings.Repeat("a", 40)
	hashB := strings.Repeat("b", 40)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21ExternalSource("src_1", hashA, "Played Release", keys, 6, 12),
		m21ExternalSource("src_2", hashB, "Complete Release", keys, 12, 12),
	}}
	var resolveCalls int
	planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
			resolveCalls++
			return result, nil
		},
		open:            m21OpenFile,
		includeExternal: func() bool { return true },
	})
	plan, err := planner.PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
		AlbumKey: "alb-1", AlbumMBID: "alb-1", ArtistName: "Artist", AlbumTitle: "Album",
		Tracks: tracks, Hint: library.AlbumSourceHint{InfoHash: hashA},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want 1", resolveCalls)
	}
	wantKey := "external:" + hashA
	if plan.SourceKey != wantKey {
		t.Fatalf("plan source key = %q, want %q", plan.SourceKey, wantKey)
	}
	if len(plan.Targets) != len(tracks) {
		t.Fatalf("targets = %d, want %d (same source for all album tracks)", len(plan.Targets), len(tracks))
	}
	sourceKeys := m21TargetSourceKeys(plan)
	if len(sourceKeys) != 1 {
		t.Fatalf("target source keys = %v, want exactly one", sourceKeys)
	}
	for _, target := range plan.Targets {
		if target.SourceKey != wantKey || target.InfoHash != hashA {
			t.Fatalf("target = %+v, want source %q hash %q", target, wantKey, hashA)
		}
	}
	if len(plan.Unmatched) != 0 {
		t.Fatalf("unmatched = %v", plan.Unmatched)
	}
}

// --- A2 ---------------------------------------------------------------------

func TestM21PlannerMergesGroupPlaneByGroupAndVisibility(t *testing.T) {
	tracks := m21Tracks(3)
	keys := m21TrackKeys(tracks)
	// The resolver emits Tier 1-3 group sources per file; the planner must merge them.
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21GroupSource("src_1", "grp-1", "PRIVATE", "Group Album", keys[0:1], ""),
		m21GroupSource("src_2", "grp-1", "PRIVATE", "Group Album", keys[1:2], ""),
		m21GroupSource("src_3", "grp-1", "PRIVATE", "Group Album", keys[2:3], ""),
	}}
	var resolveCalls int
	planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
			resolveCalls++
			return result, nil
		},
		open:            m21OpenFile,
		includeExternal: func() bool { return false },
	})
	plan, err := planner.PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
		AlbumKey: "alb-2", AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want 1", resolveCalls)
	}
	wantKey := "group:grp-1|PRIVATE"
	if plan.SourceKey != wantKey {
		t.Fatalf("plan source key = %q, want %q", plan.SourceKey, wantKey)
	}
	if len(plan.Targets) != len(tracks) {
		t.Fatalf("targets = %d, want %d", len(plan.Targets), len(tracks))
	}
	for _, target := range plan.Targets {
		if target.SourceKey != wantKey {
			t.Fatalf("target source key = %q, want the merged group %q", target.SourceKey, wantKey)
		}
	}
	if len(plan.Unmatched) != 0 {
		t.Fatalf("unmatched = %v", plan.Unmatched)
	}
}

func TestM21PlannerDoesNotMergeDistinctGroupsAndPrefersHintRip(t *testing.T) {
	tracks := m21Tracks(3)
	keys := m21TrackKeys(tracks)
	hashA := strings.Repeat("a", 40)
	hashC := strings.Repeat("c", 40)
	hashD := strings.Repeat("d", 40)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21GroupSource("src_a", "grp-1", "PUBLIC", "Release A", keys, hashA),
		m21GroupSource("src_c", "grp-1", "PUBLIC", "Release C", keys, hashC),
		m21GroupSource("src_d", "grp-2", "PUBLIC", "Release D", keys, hashD),
	}}
	newPlanner := func() *albumCacheSourcePlanner {
		return newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
			resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
				return result, nil
			},
			open:            m21OpenFile,
			includeExternal: func() bool { return false },
		})
	}
	plan, err := newPlanner().PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
		AlbumKey: "alb-2b", AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
		Hint: library.AlbumSourceHint{InfoHash: hashA, GroupID: "grp-1"},
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.SourceKey != "group:grp-1|PUBLIC" {
		t.Fatalf("plan source key = %q, want group:grp-1|PUBLIC", plan.SourceKey)
	}
	if len(plan.Targets) != len(tracks) {
		t.Fatalf("targets = %d, want %d", len(plan.Targets), len(tracks))
	}
	for _, target := range plan.Targets {
		if target.SourceKey != "group:grp-1|PUBLIC" {
			t.Fatalf("distinct groups were merged: target source key = %q", target.SourceKey)
		}
		if target.InfoHash != hashA {
			t.Fatalf("target info hash = %q, want the captured rip %q", target.InfoHash, hashA)
		}
	}
}

// --- A3 ---------------------------------------------------------------------

func TestM21PlannerFallsBackToBestCoverageWithoutHint(t *testing.T) {
	tracks := m21Tracks(12)
	keys := m21TrackKeys(tracks)
	hashA := strings.Repeat("a", 40)
	hashB := strings.Repeat("b", 40)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21ExternalSource("src_1", hashA, "Partial Release", keys[:6], 6, 12),
		m21ExternalSource("src_2", hashB, "Complete Release", keys, 12, 12),
	}}
	var resolveCalls int
	planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
			resolveCalls++
			return result, nil
		},
		open:            m21OpenFile,
		includeExternal: func() bool { return true },
	})
	plan, err := planner.PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
		AlbumKey: "alb-3", AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want 1", resolveCalls)
	}
	if plan.SourceKey != "external:"+hashB {
		t.Fatalf("plan source key = %q, want best coverage source", plan.SourceKey)
	}
	if len(plan.Targets) != len(tracks) {
		t.Fatalf("targets = %d, want %d", len(plan.Targets), len(tracks))
	}
	if sourceKeys := m21TargetSourceKeys(plan); len(sourceKeys) != 1 {
		t.Fatalf("target source keys = %v, want one", sourceKeys)
	}
}

// --- A4 ---------------------------------------------------------------------

func TestM21HistoryHintPersistenceAndDedupe(t *testing.T) {
	router := startM21Router(t)
	// Stop the album-cache worker: this test must never touch the network.
	router.albumCache.Stop()
	if _, err := router.settingsStore.Mutate(func(settings *config.Settings) error {
		settings.Playback.AlbumAutoCache = true
		return nil
	}); err != nil {
		t.Fatalf("enable auto cache: %v", err)
	}

	hint := map[string]any{
		"info_hash":     strings.Repeat("A", 40),
		"info_hash_v2":  strings.Repeat("B", 64),
		"pieces_root":   strings.Repeat("C", 64),
		"group_id":      "grp-1",
		"visibility":    "private",
		"tier":          2,
		"release_title": "Release One",
	}
	record := func(payload map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		env := router.Call(context.Background(), "library.history.record", raw)
		var out struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(env, &out); err != nil || !out.OK {
			t.Fatalf("library.history.record failed: %s", string(env))
		}
	}
	record(map[string]any{
		"recording_mbid": "rec-1", "title": "One", "artist_name": "Artist",
		"album_mbid": "alb-1", "album_title": "Album", "source": hint,
	})

	store := router.albumCache.Store()
	albumKey := library.CanonicalAlbumKey("alb-1", "Artist", "Album")
	job, ok, err := store.GetJob(context.Background(), albumKey)
	if err != nil || !ok {
		t.Fatalf("auto job was not created: ok=%v err=%v", ok, err)
	}
	if job.Origin != library.AlbumCacheOriginAuto {
		t.Fatalf("origin = %q, want auto", job.Origin)
	}
	if job.SourceInfoHash != strings.Repeat("a", 40) || job.SourceInfoHashV2 != strings.Repeat("b", 64) ||
		job.SourcePiecesRoot != strings.Repeat("c", 64) || job.SourceGroupID != "grp-1" ||
		job.SourceVisibility != "PRIVATE" || job.SourceTier != 2 || job.SourceRelease != "Release One" {
		t.Fatalf("persisted hint = %+v", job)
	}

	// A second play of another track must not create a second job nor restart a done job.
	if err := store.SetJobState(context.Background(), albumKey, library.AlbumCacheStateDone, ""); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	record(map[string]any{
		"recording_mbid": "rec-2", "title": "Two", "artist_name": "Artist",
		"album_mbid": "alb-1", "album_title": "Album", "source": hint,
	})
	jobs, err := store.ListJobs(context.Background(), albumKey)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %d err=%v, want one", len(jobs), err)
	}
	if jobs[0].State != library.AlbumCacheStateDone {
		t.Fatalf("done job was restarted: %+v", jobs[0])
	}

	// A malformed hint is ignored and never fails history recording.
	record(map[string]any{
		"recording_mbid": "rec-3", "title": "Three", "artist_name": "Artist",
		"album_mbid": "alb-2", "album_title": "Album Two",
		"source": map[string]any{"info_hash": 42, "tier": map[string]any{"bad": true}},
	})
	malformedKey := library.CanonicalAlbumKey("alb-2", "Artist", "Album Two")
	malformedJob, ok, err := store.GetJob(context.Background(), malformedKey)
	if err != nil || !ok {
		t.Fatalf("malformed-hint job missing: ok=%v err=%v", ok, err)
	}
	if malformedJob.Origin != library.AlbumCacheOriginAuto || malformedJob.SourceInfoHash != "" ||
		malformedJob.SourceGroupID != "" || malformedJob.SourceRelease != "" {
		t.Fatalf("malformed hint was not ignored: %+v", malformedJob)
	}
}

// --- A5 ---------------------------------------------------------------------

func TestM21AlbumCacheExternalGateNegatives(t *testing.T) {
	cases := []struct {
		name      string
		daemon    bool
		supported bool
		offline   bool
		metered   bool
		prefetch  bool
		mode      string
		want      bool
	}{
		{name: "allowed", daemon: true, supported: true, prefetch: true, mode: "auto", want: true},
		{name: "ask mode", daemon: true, supported: true, prefetch: true, mode: "ask", want: false},
		{name: "prefetch tier4 disabled", daemon: true, supported: true, prefetch: false, mode: "auto", want: false},
		{name: "metered", daemon: true, supported: true, metered: true, prefetch: true, mode: "auto", want: false},
		{name: "offline", daemon: true, supported: true, offline: true, prefetch: true, mode: "auto", want: false},
		{name: "daemon disconnected", daemon: false, supported: false, prefetch: true, mode: "auto", want: false},
		{name: "external unsupported", daemon: true, supported: false, prefetch: true, mode: "auto", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := albumCacheExternalAllowed(tc.daemon, tc.supported, tc.offline, tc.metered, tc.prefetch, tc.mode); got != tc.want {
				t.Fatalf("gate = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestM21PlannerPassesExternalGateToResolve(t *testing.T) {
	tracks := m21Tracks(1)
	keys := m21TrackKeys(tracks)
	hash := strings.Repeat("a", 40)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21ExternalSource("src_1", hash, "Release", keys, 1, 1),
	}}
	for _, include := range []bool{false, true} {
		var got []bool
		planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
			resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, includeExternal bool) (resolvers.AlbumSourcesResult, error) {
				got = append(got, includeExternal)
				return result, nil
			},
			open:            m21OpenFile,
			includeExternal: func() bool { return include },
		})
		if _, err := planner.PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
			AlbumKey: "alb-5", AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
		}); err != nil {
			t.Fatalf("plan: %v", err)
		}
		if len(got) != 1 || got[0] != include {
			t.Fatalf("resolve IncludeExternal = %v, want [%v]", got, include)
		}
	}
}

// --- A6 ---------------------------------------------------------------------

func TestM21StatusAndEventSourcePrivacy(t *testing.T) {
	router := startM21Router(t)
	router.albumCache.Stop()
	store := router.albumCache.Store()
	ctx := context.Background()
	albumKey := "alb-6"
	infoHash := strings.Repeat("d", 40)
	if _, _, err := store.EnqueueAuto(ctx, library.AlbumCacheJob{
		AlbumKey: albumKey, AlbumMBID: albumKey, ArtistName: "Artist", AlbumTitle: "Album Six",
	}, library.AlbumSourceHint{InfoHash: infoHash}); err != nil {
		t.Fatalf("enqueue auto: %v", err)
	}
	if err := store.SetJobSourceResolved(ctx, albumKey, library.AlbumWarmPlan{
		InfoHash: infoHash, SourceRelease: "Release Six", SourceTier: 4,
		SourceVisibility: "PUBLIC", Mixed: true,
	}); err != nil {
		t.Fatalf("set source resolved: %v", err)
	}
	env := router.Call(ctx, "cache.album.status", []byte(`{"album_key":"`+albumKey+`"}`))
	var out struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(env, &out); err != nil || !out.OK {
		t.Fatalf("cache.album.status: %s", string(env))
	}
	statusJSON, _ := json.Marshal(out.Data)
	statusText := string(statusJSON)
	for _, want := range []string{`"source_release":"Release Six"`, `"source_tier":4`, `"source_visibility":"PUBLIC"`, `"source_mixed":true`, `"origin":"auto"`} {
		if !strings.Contains(statusText, want) {
			t.Fatalf("status missing %s: %s", want, statusText)
		}
	}
	for _, secret := range []string{infoHash, "info_hash", "pieces_root", "group_id"} {
		if strings.Contains(statusText, secret) {
			t.Fatalf("status leaked %q: %s", secret, statusText)
		}
	}

	// The event payload exposes the same projection and never the identity fields.
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "event.db"))
	if err != nil {
		t.Fatalf("open event db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tracks := m21Tracks(2)
	keys := m21TrackKeys(tracks)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21ExternalSource("src_evt", infoHash, "Release Six", keys, 2, 2),
	}}
	planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
			return result, nil
		},
		open:            m21OpenFile,
		includeExternal: func() bool { return true },
	})
	var eventsMu sync.Mutex
	var events []map[string]any
	mgr := library.NewAlbumCacheManager(library.NewAlbumCacheStore(db), nil).
		WithEnabled(func() bool { return true }).
		WithPolicy(func() (bool, bool) { return false, false }).
		WithSourcePlanner(planner).
		WithEmitter(func(_ string, payload any) {
			if event, ok := payload.(map[string]any); ok {
				eventsMu.Lock()
				events = append(events, event)
				eventsMu.Unlock()
			}
		})
	mgr.Start(ctx)
	defer mgr.Stop()
	store2 := mgr.Store()
	if _, _, err := store2.EnqueueAuto(ctx, library.AlbumCacheJob{
		AlbumKey: "alb-6-event", AlbumMBID: "alb-6-event", ArtistName: "Artist", AlbumTitle: "Album Six",
	}, library.AlbumSourceHint{InfoHash: infoHash}); err != nil {
		t.Fatalf("enqueue event job: %v", err)
	}
	if err := store2.AddTracks(ctx, "alb-6-event", tracks); err != nil {
		t.Fatalf("add tracks: %v", err)
	}
	mgr.Kick()
	m21WaitTerminalJob(t, store2, "alb-6-event")

	eventsMu.Lock()
	captured := append([]map[string]any(nil), events...)
	eventsMu.Unlock()
	var doneEvent map[string]any
	for _, event := range captured {
		if event["state"] == library.AlbumCacheStateDone {
			doneEvent = event
		}
	}
	if doneEvent == nil {
		t.Fatalf("no done event captured: %+v", captured)
	}
	if doneEvent["source_release"] != "Release Six" || doneEvent["source_tier"] != 4 ||
		doneEvent["source_visibility"] != "PUBLIC" || doneEvent["source_mixed"] != false ||
		doneEvent["origin"] != library.AlbumCacheOriginAuto {
		t.Fatalf("event source projection = %+v", doneEvent)
	}
	eventJSON, _ := json.Marshal(doneEvent)
	for _, secret := range []string{infoHash, "source_info_hash", "source_pieces_root", "source_group_id"} {
		if strings.Contains(string(eventJSON), secret) {
			t.Fatalf("event leaked %q: %s", secret, string(eventJSON))
		}
	}
}

// --- A7 ---------------------------------------------------------------------

func TestM21PlannerUsesAtMostOneSecondaryForUnmatched(t *testing.T) {
	tracks := m21Tracks(4)
	keys := m21TrackKeys(tracks)
	hashA := strings.Repeat("a", 40)
	hashB := strings.Repeat("b", 40)
	hashC := strings.Repeat("c", 40)
	result := resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{
		m21ExternalSource("src_primary", hashA, "Primary", keys[:2], 2, 4),
		m21ExternalSource("src_secondary", hashB, "Secondary", keys[2:3], 1, 4),
		m21ExternalSource("src_third", hashC, "Third", keys[3:4], 1, 4),
	}}
	var resolveCalls int
	planner := newAlbumCacheSourcePlanner(albumCacheSourcePlannerDeps{
		resolve: func(_ context.Context, _, _, _, _ string, _ []metadata.TrackMeta, _ bool) (resolvers.AlbumSourcesResult, error) {
			resolveCalls++
			return result, nil
		},
		open:            m21OpenFile,
		includeExternal: func() bool { return true },
	})
	plan, err := planner.PlanAlbumWarm(context.Background(), library.AlbumWarmPlanRequest{
		AlbumKey: "alb-7", AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
	})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want exactly 1", resolveCalls)
	}
	if !plan.Mixed {
		t.Fatal("plan.Mixed = false, want true after using a secondary source")
	}
	if got := len(plan.Targets); got != 3 {
		t.Fatalf("targets = %d, want 3", got)
	}
	if target, ok := plan.Targets[keys[2]]; !ok || target.SourceKey != "external:"+hashB {
		t.Fatalf("secondary target = %+v ok=%v", target, ok)
	}
	if len(plan.Unmatched) != 1 || plan.Unmatched[0] != keys[3] {
		t.Fatalf("unmatched = %v, want [%s] (at most one secondary)", plan.Unmatched, keys[3])
	}
}

// --- planner isolation ------------------------------------------------------

func TestM21AlbumWarmResolverCacheIsReadOnlyForPlanner(t *testing.T) {
	router := startM21Router(t)
	ctx := context.Background()
	tracks := []metadata.TrackMeta{{RecordingMBID: "rec-cache", Title: "Cache", ArtistName: "Artist", AlbumTitle: "Album"}}
	albumKey := "alb-cache"
	if _, _, err := resolveAlbumSourcesForCache(ctx, router.albumSources, router.sourceSessions,
		albumKey, "Album", "Artist", tracks, false, false, false, defaultSourceBudgetPlan()); err != nil {
		t.Fatalf("planner read-only resolve: %v", err)
	}
	cacheKey := albumSourcesResultCacheKey(albumKey, false, len(tracks))
	if _, ok := router.sourceSessions.GetCached(cacheKey); ok {
		t.Fatal("planner resolve wrote the shared album-source result cache")
	}
	if _, _, err := resolveAlbumSourcesForCache(ctx, router.albumSources, router.sourceSessions,
		albumKey, "Album", "Artist", tracks, false, false, true, defaultSourceBudgetPlan()); err != nil {
		t.Fatalf("handler resolve: %v", err)
	}
	if _, ok := router.sourceSessions.GetCached(cacheKey); !ok {
		t.Fatal("handler resolve did not populate the shared album-source result cache")
	}
}
