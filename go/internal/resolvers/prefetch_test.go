package resolvers

import (
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func newTestPrefetchManager() *PrefetchManager {
	resolver := NewStreamResolver(nil, "lossless")
	return NewPrefetchManager(resolver, nil)
}

func TestPrefetchRefusalMatrixAndDuplicate(t *testing.T) {
	m := newTestPrefetchManager()
	track := metadata.TrackMeta{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"}
	next := metadata.TrackMeta{RecordingMBID: "rec-2", Title: "Two", ArtistName: "Artist"}

	if _, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 1, Track: track, NextTrack: next, QueueKind: "party"}); accepted || reason != "queue_excluded" {
		t.Fatalf("party: accepted=%v reason=%q", accepted, reason)
	}
	if _, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 2, Track: track, NextTrack: track, QueueKind: "context"}); accepted || reason != "same_track" {
		t.Fatalf("same track: accepted=%v reason=%q", accepted, reason)
	}

	m.SetPreferences(PrefetchPreferences{Enabled: false, Tier4Enabled: true})
	if _, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 3, Track: track, NextTrack: next, QueueKind: "context"}); accepted || reason != "disabled" {
		t.Fatalf("disabled: accepted=%v reason=%q", accepted, reason)
	}
	m.SetPreferences(PrefetchPreferences{Enabled: true, Tier4Enabled: true})

	// Pre-seed an entry to exercise duplicate suppression deterministically.
	m.mu.Lock()
	m.entries[99] = &prefetchEntry{token: 99, trackKey: prefetchTrackKey(next), state: "ready"}
	m.mu.Unlock()
	if _, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 4, Track: track, NextTrack: next, QueueKind: "context"}); accepted || reason != "duplicate" {
		t.Fatalf("duplicate: accepted=%v reason=%q", accepted, reason)
	}
}

func TestPrefetchPinnedAndTransferReadiness(t *testing.T) {
	m := newTestPrefetchManager()
	track := metadata.TrackMeta{RecordingMBID: "rec-2", Title: "Two", ArtistName: "Artist"}
	key := prefetchTrackKey(track)
	idx := int32(3)
	candidate := &StreamCandidate{CandidateID: "c1", Tier: 4, Delivery: DeliverySwarm, InfoHash: "abc", FileIndex: &idx, StreamURL: "http://127.0.0.1/stream"}
	entry := &prefetchEntry{
		token: 7, trackKey: key, candidate: candidate, infoHash: "abc", fileIndex: 3,
		state: "warming", openedAt: time.Now(),
	}
	m.mu.Lock()
	m.entries[7] = entry
	m.mu.Unlock()

	pinned, ok := m.Pinned(key)
	if !ok || !pinned.Prefetched || pinned.CandidateID != "c1" {
		t.Fatalf("Pinned = %+v ok=%v", pinned, ok)
	}
	if _, found := m.WarmForTrack(key); !found {
		t.Fatal("WarmForTrack should find the entry")
	}

	m.OnTransferStatus("STATE_CHANGED", &pbv1.TransferStatus{
		TransferId: "transfer-1", InfoHash: "abc", FileIndex: 3,
		State: pbv1.TransferState_TRANSFER_STATE_BUFFERING, TotalBytes: 10 << 20, BufferReadyBytes: 3 << 20,
	})
	warm, ok := m.WarmForToken(7)
	if !ok || !warm.Ready || warm.TransferID != "transfer-1" {
		t.Fatalf("warm readiness = %+v ok=%v", warm, ok)
	}
}

func TestPrefetchCancelRemovesEntry(t *testing.T) {
	m := newTestPrefetchManager()
	m.mu.Lock()
	m.entries[1] = &prefetchEntry{token: 1, trackKey: "k", state: "ready", cancel: func() {}}
	m.mu.Unlock()
	if !m.Cancel(1) {
		t.Fatal("Cancel should report an entry")
	}
	if _, found := m.WarmForToken(1); found {
		t.Fatal("entry should be removed")
	}
	if m.Cancel(1) {
		t.Fatal("second Cancel should be false")
	}
}

func TestPrefetchSubmitIsAsynchronous(t *testing.T) {
	m := newTestPrefetchManager()
	track := metadata.TrackMeta{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"}
	next := metadata.TrackMeta{RecordingMBID: "rec-2", Title: "Two", ArtistName: "Artist"}
	warm, accepted, reason := m.Submit(PrefetchRequest{RequestToken: 5, Track: track, NextTrack: next, QueueKind: "context"})
	if !accepted || reason != "" {
		t.Fatalf("accepted=%v reason=%q", accepted, reason)
	}
	if warm.WarmState != "opening" || warm.TrackKey != prefetchTrackKey(next) {
		t.Fatalf("initial warm = %+v", warm)
	}
	m.CancelAll()
}
