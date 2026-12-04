package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type fakeWarmSink struct {
	mu       sync.Mutex
	subs     []fakeWarmSub
	states   map[string]resolvers.PrefetchWarm
	canceled []uint64
}

type fakeWarmSub struct {
	albumKey string
	trackKey string
	token    uint64
	policy   string
}

func newFakeWarmSink() *fakeWarmSink {
	return &fakeWarmSink{states: make(map[string]resolvers.PrefetchWarm)}
}

func (f *fakeWarmSink) SubmitAlbumTrack(albumKey string, track metadata.TrackMeta, token uint64, policy string) (resolvers.PrefetchWarm, bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	f.subs = append(f.subs, fakeWarmSub{albumKey: albumKey, trackKey: key, token: token, policy: policy})
	warm := resolvers.PrefetchWarm{TrackKey: key, State: "warming", WarmState: "warming", QueueKind: "album"}
	f.states[key] = warm
	return warm, true, ""
}

func (f *fakeWarmSink) Cancel(token uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, token)
	return true
}

func (f *fakeWarmSink) WarmForTrack(trackKey string) (resolvers.PrefetchWarm, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.states[trackKey]
	return w, ok
}

func (f *fakeWarmSink) setState(trackKey, state string, ready bool, tier int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[trackKey] = resolvers.PrefetchWarm{
		TrackKey: trackKey, State: state, WarmState: state, Ready: ready, Tier: tier, QueueKind: "album",
	}
}

func (f *fakeWarmSink) subsSnapshot() []fakeWarmSub {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeWarmSub(nil), f.subs...)
}

type warmupHarness struct {
	manager  *albumWarmupManager
	sink     *fakeWarmSink
	settings *config.SettingsStore
	emitMu   sync.Mutex
	snaps    []AlbumWarmupSnapshot
	now      time.Time
}

func newWarmupHarness(t *testing.T, store *library.AlbumWarmupStore) *warmupHarness {
	t.Helper()
	settings, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if _, err := settings.Mutate(func(s *config.Settings) error {
		s.Playback.WarmOnAlbumView = true
		s.Playback.PrefetchEnabled = true
		s.Playback.PrefetchTier4 = true
		s.Playback.ExternalFallbackMode = config.ExternalFallbackAuto
		return nil
	}); err != nil {
		t.Fatalf("settings mutate: %v", err)
	}
	resolver := resolvers.NewStreamResolver(nil, "lossless")
	sink := newFakeWarmSink()
	h := &warmupHarness{sink: sink, settings: settings, now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	h.manager = newAlbumWarmupManager(albumWarmupDeps{
		prefetch:        sink,
		store:           store,
		settings:        settings,
		resolver:        resolver,
		daemonConnected: func() bool { return true },
		emit: func(_ string, payload any) {
			if snap, ok := payload.(AlbumWarmupSnapshot); ok {
				h.emitMu.Lock()
				h.snaps = append(h.snaps, snap)
				h.emitMu.Unlock()
			}
		},
		now: func() time.Time { return h.now },
	})
	return h
}

func warmRequest(token string, tracks int) AlbumWarmupRequest {
	req := AlbumWarmupRequest{AlbumMBID: "rg-m15", AlbumTitle: "M15 Album", ArtistName: "Artist", ClientToken: token, AlbumTrackCount: tracks}
	for i := 0; i < tracks; i++ {
		req.Tracks = append(req.Tracks, metadata.TrackMeta{
			RecordingMBID: "rec-" + string(rune('a'+i)),
			Title:         "Track",
			ArtistName:    "Artist",
			AlbumMBID:     "rg-m15",
		})
	}
	return req
}

func TestM15WarmupResolveOnlyAggregation(t *testing.T) {
	h := newWarmupHarness(t, nil)
	snap := h.manager.start(warmRequest("w1", 3))
	if !snap.Accepted || snap.TargetTracks != 3 {
		t.Fatalf("start = %+v", snap)
	}
	subs := h.sink.subsSnapshot()
	if len(subs) != 2 {
		t.Fatalf("in-flight submissions = %d want 2", len(subs))
	}
	if subs[0].policy != resolvers.PrefetchExternalAuto {
		t.Fatalf("policy = %q want auto", subs[0].policy)
	}
	keys := []string{"rec-a", "rec-b", "rec-c"}
	for i, key := range keys {
		h.sink.setState(key, "ready", true, 3)
		var token uint64
		for _, sub := range h.sink.subsSnapshot() {
			if sub.trackKey == key {
				token = sub.token
			}
		}
		h.manager.OnPrefetchUpdate(resolvers.PrefetchUpdate{RequestToken: token, TrackKey: key, WarmState: "ready", Ready: true, QueueKind: "album"})
		if i == 0 && len(h.sink.subsSnapshot()) != 3 {
			t.Fatalf("after first terminal, submissions = %d want 3", len(h.sink.subsSnapshot()))
		}
	}
	h.emitMu.Lock()
	last := h.snaps[len(h.snaps)-1]
	h.emitMu.Unlock()
	if last.State != "ready" || last.ReadyTracks != 3 || last.ResolvedTracks != 3 {
		t.Fatalf("last snapshot = %+v", last)
	}
}

func TestM15WarmupPartialTier4(t *testing.T) {
	h := newWarmupHarness(t, nil)
	h.manager.start(warmRequest("w2", 2))
	for _, key := range []string{"rec-a", "rec-b"} {
		h.sink.setState(key, "resolved", false, 4)
		h.manager.OnPrefetchUpdate(resolvers.PrefetchUpdate{TrackKey: key, WarmState: "resolved", QueueKind: "album"})
	}
	h.emitMu.Lock()
	last := h.snaps[len(h.snaps)-1]
	h.emitMu.Unlock()
	if last.State != "partial" || last.ReadyTracks != 0 || last.ResolvedTracks != 2 {
		t.Fatalf("last = %+v", last)
	}
	if last.TierMix["4"] != 2 {
		t.Fatalf("tier mix = %+v", last.TierMix)
	}
}

func TestM15WarmupBudgetAndCancelTombstone(t *testing.T) {
	h := newWarmupHarness(t, nil)
	if snap := h.manager.start(warmRequest("a", 3)); !snap.Accepted {
		t.Fatalf("A rejected: %+v", snap)
	}
	h.manager.cancelSession("warmup-1", "left")
	h.now = h.now.Add(2 * time.Second)
	if snap := h.manager.start(warmRequest("b", 3)); !snap.Accepted {
		t.Fatalf("B rejected: %+v", snap)
	}
	// 6 track starts were consumed in this minute.
	h.manager.cancelSession("warmup-2", "left")
	h.now = h.now.Add(2 * time.Second)
	h.manager.mu.Lock()
	h.manager.trackStarts = []time.Time{h.now, h.now, h.now, h.now, h.now, h.now}
	h.manager.mu.Unlock()
	if snap := h.manager.start(warmRequest("c", 3)); snap.Accepted || snap.Reason != "budget" {
		t.Fatalf("C = %+v want budget", snap)
	}
	// Cancel tombstone: cancel before start, then the same token is rejected.
	cancelRaw, _ := json.Marshal(AlbumWarmupCancelRequest{AlbumMBID: "rg-m15", ClientToken: "z"})
	_ = h.manager.handleCancel(cancelRaw)
	h.now = h.now.Add(2 * time.Second)
	if snap := h.manager.start(warmRequest("z", 1)); snap.Accepted || snap.Reason != "canceled" {
		t.Fatalf("tombstoned start = %+v", snap)
	}
}

func TestM15WarmupMinIntervalWithStore(t *testing.T) {
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "m15.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	defer db.Close()
	h := newWarmupHarness(t, library.NewAlbumWarmupStore(db))
	if snap := h.manager.start(warmRequest("i1", 1)); !snap.Accepted {
		t.Fatalf("first = %+v", snap)
	}
	h.manager.cancelSession("warmup-1", "left")
	h.now = h.now.Add(2 * time.Second)
	if snap := h.manager.start(warmRequest("i2", 1)); snap.Accepted || snap.Reason != "min_interval" {
		t.Fatalf("second = %+v want min_interval", snap)
	}
	h.now = h.now.Add(11 * time.Minute)
	h.now = h.now.Add(2 * time.Second)
	if snap := h.manager.start(warmRequest("i3", 1)); !snap.Accepted {
		t.Fatalf("after interval = %+v", snap)
	}
}

func TestM15WarmupLocalOnlyAndBackoffPolicy(t *testing.T) {
	h := newWarmupHarness(t, nil)
	req := warmRequest("l1", 1)
	req.Tracks[0].AvailabilityTier = metadata.AvailabilityLocal
	if snap := h.manager.start(req); snap.Accepted || snap.Reason != "local_only" {
		t.Fatalf("local = %+v", snap)
	}
	h.manager.OnProviderPressure(resolvers.ProviderPressure{HTTPStatus: 429})
	h.now = h.now.Add(2 * time.Second)
	h.manager.start(warmRequest("p1", 1))
	subs := h.sink.subsSnapshot()
	if len(subs) == 0 || subs[len(subs)-1].policy != resolvers.PrefetchExternalNever {
		t.Fatalf("backoff policy = %+v", subs)
	}
}
