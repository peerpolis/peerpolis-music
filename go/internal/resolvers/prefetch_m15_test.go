package resolvers

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM15AlbumResolveOnlyState(t *testing.T) {
	m := newTestPrefetchManager()
	entry := &prefetchEntry{
		token: 1, trackKey: "rec-1", albumKey: "rg-1",
		externalPolicy: PrefetchExternalNever, allowOpen: false,
		request: PrefetchRequest{NextTrack: metadata.TrackMeta{RecordingMBID: "rec-1", Title: "One"}},
		state:   "opening", openedAt: time.Now(), cancel: func() {},
	}
	m.finishCandidate(context.Background(), entry, StreamCandidate{CandidateID: "c1", Tier: TierExternal, InfoHash: "abc"}, nil, false, "rg-1")
	warm := warmOf(entry)
	if warm.WarmState != "resolved" || warm.Ready {
		t.Fatalf("album Tier4 should be resolved-only, got %+v", warm)
	}
}

func TestM15FailMarksFailedAndCancelEmits(t *testing.T) {
	m := newTestPrefetchManager()
	var mu sync.Mutex
	var events []PrefetchUpdate
	m.WithEmitter(func(_ string, payload any) {
		if u, ok := payload.(PrefetchUpdate); ok {
			mu.Lock()
			events = append(events, u)
			mu.Unlock()
		}
	})
	entry := &prefetchEntry{
		token: 2, trackKey: "rec-2", request: PrefetchRequest{NextTrack: metadata.TrackMeta{RecordingMBID: "rec-2", Title: "Two"}},
		state: "opening", openedAt: time.Now(), cancel: func() {},
	}
	m.mu.Lock()
	m.entries[2] = entry
	m.mu.Unlock()
	m.fail(entry, "no_candidate")
	entry.mu.Lock()
	failed := entry.failed
	entry.mu.Unlock()
	if !failed {
		t.Fatal("fail() must set failed=true so a retry is allowed")
	}
	m.Cancel(2)
	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 || events[len(events)-1].WarmState != "canceled" {
		t.Fatalf("cancel event = %+v", events)
	}
}

func TestM15PlaybackEntrySeedsFromAlbumCandidate(t *testing.T) {
	m := newTestPrefetchManager()
	track := metadata.TrackMeta{RecordingMBID: "rec-3", Title: "Three", ArtistName: "A"}
	key := prefetchTrackKey(track)
	idx := int32(0)
	album := &prefetchEntry{
		token: 3, trackKey: key, albumKey: "rg-3", externalPolicy: PrefetchExternalNever,
		request:   PrefetchRequest{NextTrack: track},
		candidate: &StreamCandidate{CandidateID: "c3", Tier: TierExternal, InfoHash: "abc", FileIndex: &idx},
		state:     "resolved", openedAt: time.Now(), cancel: func() {},
	}
	m.mu.Lock()
	m.entries[3] = album
	m.mu.Unlock()
	warm, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 30, Track: metadata.TrackMeta{RecordingMBID: "prev", Title: "Prev"}, NextTrack: track, QueueKind: "context"})
	if !accepted || reason != "" {
		t.Fatalf("submit accepted=%v reason=%q", accepted, reason)
	}
	m.mu.Lock()
	entries := len(m.entries)
	seed := m.entries[30]
	m.mu.Unlock()
	if entries != 2 {
		t.Fatalf("entries = %d want album + playback", entries)
	}
	if seed == nil {
		t.Fatal("playback entry missing")
	}
	seed.mu.Lock()
	seeded := seed.seeded
	candID := ""
	if seed.candidate != nil {
		candID = seed.candidate.CandidateID
	}
	seed.mu.Unlock()
	if !seeded || candID != "c3" {
		t.Fatalf("playback entry not seeded: seeded=%v candidate=%q", seeded, candID)
	}
	_ = warm
}

func TestM15BestEntryPrefersPlayableAndInvalidateAll(t *testing.T) {
	m := newTestPrefetchManager()
	key := "rec-4"
	idx := int32(1)
	album := &prefetchEntry{token: 4, trackKey: key, albumKey: "rg-4", candidate: &StreamCandidate{CandidateID: "c4", Tier: TierExternal, FileIndex: &idx}, state: "resolved", openedAt: time.Now(), cancel: func() {}}
	play := &prefetchEntry{token: 5, trackKey: key, candidate: &StreamCandidate{CandidateID: "c5", Tier: TierExternal, StreamURL: "http://127.0.0.1/stream", FileIndex: &idx}, state: "ready", ready: true, openedAt: time.Now(), cancel: func() {}}
	m.mu.Lock()
	m.entries[4] = album
	m.entries[5] = play
	m.mu.Unlock()
	pin, ok := m.Pinned(key)
	if !ok || pin.CandidateID != "c5" {
		t.Fatalf("Pinned = %+v ok=%v want playable c5", pin, ok)
	}
	if n := m.InvalidateTrack(key); n != 2 {
		t.Fatalf("invalidated %d want 2", n)
	}
	if _, ok := m.Pinned(key); ok {
		t.Fatal("entries should be gone")
	}
}
