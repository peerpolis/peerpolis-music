package resolvers

import (
	"context"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM15WarmFirstUsesPinnedBeforeExternal(t *testing.T) {
	resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, "lossless")
	pm := NewPrefetchManager(resolver, nil)
	resolver.SetPrefetchManager(pm)
	track := metadata.TrackMeta{RecordingMBID: "rec-warm", Title: "Warm", ArtistName: "A"}
	key := prefetchTrackKey(track)
	idx := int32(2)
	entry := &prefetchEntry{
		token: 7, trackKey: key, albumKey: "rg-warm",
		request: PrefetchRequest{NextTrack: track},
		candidate: &StreamCandidate{CandidateID: "warm-c", Tier: TierExternal, FileIndex: &idx,
			MagnetURI: "magnet:?xt=urn:btih:abcdefabcdefabcdefabcdefabcdefabcdefabcd"},
		state: "resolved", openedAt: time.Now(), cancel: func() {},
	}
	pm.mu.Lock()
	pm.entries[7] = entry
	pm.mu.Unlock()

	opts := ResolveOptions{WarmFirst: true}
	res, err := resolver.Resolve(context.Background(), track, opts)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.ExternalQueried {
		t.Fatal("warm-first must skip the external fan-out")
	}
	if res.Best == nil || res.Best.CandidateID != "warm-c" {
		t.Fatalf("best = %+v want warm-c", res.Best)
	}
	if res.Prefetch == nil || res.Prefetch.CandidateID != "warm-c" {
		t.Fatalf("prefetch = %+v", res.Prefetch)
	}
}

func TestM15ExplicitExternalFalseIsNotOverriddenByWarm(t *testing.T) {
	resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, "lossless")
	pm := NewPrefetchManager(resolver, nil)
	resolver.SetPrefetchManager(pm)
	track := metadata.TrackMeta{RecordingMBID: "rec-explicit", Title: "Explicit", ArtistName: "A"}
	key := prefetchTrackKey(track)
	entry := &prefetchEntry{
		token: 8, trackKey: key, albumKey: "rg-explicit",
		request:   PrefetchRequest{NextTrack: track},
		candidate: &StreamCandidate{CandidateID: "warm-e", Tier: TierExternal},
		state:     "resolved", openedAt: time.Now(), cancel: func() {},
	}
	pm.mu.Lock()
	pm.entries[8] = entry
	pm.mu.Unlock()
	no := false
	res, err := resolver.Resolve(context.Background(), track, ResolveOptions{IncludeExternal: &no})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Best != nil && res.Best.CandidateID == "warm-e" {
		t.Fatal("explicit include_external=false must not be overridden by a warm Tier4 candidate")
	}
}

func TestM15PrefetchedOpenShortCircuit(t *testing.T) {
	resolver := NewStreamResolver(nil, "lossless")
	pm := NewPrefetchManager(resolver, nil)
	resolver.SetPrefetchManager(pm)
	track := metadata.TrackMeta{RecordingMBID: "rec-open", Title: "Open", ArtistName: "A"}
	key := prefetchTrackKey(track)
	idx := int32(3)
	live := &prefetchEntry{
		token: 9, trackKey: key, albumKey: "rg-open",
		request: PrefetchRequest{NextTrack: track},
		candidate: &StreamCandidate{CandidateID: "open-c", Tier: TierExternal, StreamURL: "http://127.0.0.1/stream/open",
			FileIndex: &idx},
		state: "ready", ready: true, openedAt: time.Now(), cancel: func() {},
	}
	pm.mu.Lock()
	pm.entries[9] = live
	pm.mu.Unlock()
	candidate := StreamCandidate{CandidateID: "open-c", Tier: TierExternal, StreamURL: "http://attacker.invalid/x",
		FileIndex: &idx, Prefetched: true}
	res, err := resolver.OpenBestCandidate(context.Background(), []StreamCandidate{candidate}, track, "", 1)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if res.Candidate.StreamURL != "http://127.0.0.1/stream/open" {
		t.Fatalf("short-circuit returned %q; must use the live registry URL", res.Candidate.StreamURL)
	}
}

// Keep pbv1 imported for future transfer assertions in this file.
var _ = pbv1.TransferStatus{}
