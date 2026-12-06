package resolvers

import (
	"context"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 29 auto-external policy tests (plan §4.7). Weak local/group hits
// (no local copy, incomplete swarm, zero seeders) must no longer suppress the
// automatic external fan-out in auto mode.

func m29WeakLocalDaemon() *fakeDaemonClient {
	return &fakeDaemonClient{
		connected: true,
		status:    daemon.DaemonStatus{Connected: true, UserID: "me-user"},
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-pub", Name: "PeerPolis Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC,
				DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN},
		},
		hits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-pub",
				GroupName:       "PeerPolis Public",
				InfoHashV2Hex:   "ih-weak",
				PiecesRootHex:   "pr-weak",
				FileName:        "Weak Artist - Weak Track.flac",
				MimeType:        "audio/flac",
				SizeBytes:       30_000_000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN,
				Remote:          true,
				Tags: map[string]string{
					"artist": "Weak Artist", "album": "Weak Album", "title": "Weak Track",
					"duration_ms": "200000",
				},
			},
		},
	}
}

func m29PlayableLocalDaemon() *fakeDaemonClient {
	fake := m29WeakLocalDaemon()
	fake.hits[0].Remote = false
	fake.leases = &pbv1.ListPoolLeasesResponse{Leases: []*pbv1.StorageLeaseInfo{
		{GroupId: "grp-pub", InfoHashV2Hex: "ih-weak", PiecesRootHex: "pr-weak"},
	}}
	return fake
}

func m29ExternalStub() *stubExternalResolver {
	return &stubExternalResolver{
		id: "m29-addon", kind: ProviderKindHTTPAddon, name: "M29 Addon", priority: 1,
		cands: []StreamCandidate{{InfoHash: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", Codec: "FLAC", Seeders: 12}},
	}
}

func m29WeakTrack() metadata.TrackMeta {
	return metadata.TrackMeta{
		RecordingMBID: "rec-m29", Title: "Weak Track", ArtistName: "Weak Artist",
		AlbumTitle: "Weak Album", DurationMS: 200000,
	}
}

func TestM29AutoQueriesExternalWhenOnlyWeakLocalCandidates(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29WeakLocalDaemon(), QualityLossless)
	stub := m29ExternalStub()
	resolver.RegisterExternalResolver(stub)

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !res.ExternalQueried {
		t.Fatalf("auto mode must query external when local candidates are unplayable: %+v", res)
	}
	if res.LocalPlayable {
		t.Fatalf("weak local candidate must not be reported playable: %+v", res)
	}
	if res.ExternalMode != FallbackAuto || res.ExternalAutoDecision != "queried_local_unplayable" {
		t.Fatalf("unexpected policy projection: mode=%q decision=%q", res.ExternalMode, res.ExternalAutoDecision)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("external provider calls = %d, want 1", got)
	}
	if res.Best == nil || res.Best.Tier != TierExternal {
		t.Fatalf("expected the external candidate to be available, got best=%+v", res.Best)
	}
}

func TestM29AutoKeepsFastPathForPlayableLocalCandidate(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29PlayableLocalDaemon(), QualityLossless)
	stub := m29ExternalStub()
	resolver.RegisterExternalResolver(stub)

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.ExternalQueried {
		t.Fatalf("a usable local copy must keep the fast path without external traffic: %+v", res)
	}
	if !res.LocalPlayable || res.ExternalAutoDecision != "skipped_local_playable" {
		t.Fatalf("expected local_playable fast path, got %+v", res)
	}
	if got := stub.calls.Load(); got != 0 {
		t.Fatalf("external provider calls = %d, want 0", got)
	}
}

func TestM29AskModePromptsOnWeakLocalWithoutQuerying(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29WeakLocalDaemon(), QualityLossless)
	resolver.SetPreferences(QualityLossless, true, FallbackAsk)
	stub := m29ExternalStub()
	resolver.RegisterExternalResolver(stub)

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.ExternalQueried {
		t.Fatalf("ask mode must never query automatically: %+v", res)
	}
	if !res.ExternalFallbackNeeded || res.ExternalAutoDecision != "prompted_ask" {
		t.Fatalf("ask mode must prompt when local candidates are unplayable: %+v", res)
	}
	if got := stub.calls.Load(); got != 0 {
		t.Fatalf("external provider calls = %d, want 0", got)
	}
}

func TestM29AskModeStaysQuietForPlayableLocalCandidate(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29PlayableLocalDaemon(), QualityLossless)
	resolver.SetPreferences(QualityLossless, true, FallbackAsk)
	resolver.RegisterExternalResolver(m29ExternalStub())

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.ExternalFallbackNeeded || res.ExternalQueried {
		t.Fatalf("ask mode must not prompt when a playable local candidate exists: %+v", res)
	}
}

func TestM29DisabledProvidersNeverQueried(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29WeakLocalDaemon(), QualityLossless)

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.ExternalAvailable || res.ExternalQueried || res.ExternalFallbackNeeded {
		t.Fatalf("no enabled providers must mean no query and no prompt: %+v", res)
	}
	if res.ExternalAutoDecision != "unavailable" {
		t.Fatalf("decision = %q, want unavailable", res.ExternalAutoDecision)
	}
}

func TestM29WarmCandidateDedupesExternalQuery(t *testing.T) {
	t.Parallel()
	resolver := NewStreamResolver(m29WeakLocalDaemon(), QualityLossless)
	stub := m29ExternalStub()
	resolver.RegisterExternalResolver(stub)
	prefetch := NewPrefetchManager(resolver, nil)
	resolver.SetPrefetchManager(prefetch)

	idx := int32(2)
	warmCandidate := &StreamCandidate{
		CandidateID: "warm-1", Tier: TierExternal, Delivery: DeliverySwarm,
		InfoHash: "dddddddddddddddddddddddddddddddddddddddd", FileIndex: &idx,
		StreamURL: "http://127.0.0.1:17420/stream/external/dddd/2",
	}
	key := prefetchTrackKey(m29WeakTrack())
	prefetch.mu.Lock()
	prefetch.entries[77] = &prefetchEntry{
		token: 77, trackKey: key, candidate: warmCandidate,
		infoHash: warmCandidate.InfoHash, fileIndex: 2, state: "ready", openedAt: time.Now(),
	}
	prefetch.mu.Unlock()

	res, err := resolver.Resolve(context.Background(), m29WeakTrack(), ResolveOptions{WarmFirst: true})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.ExternalQueried {
		t.Fatalf("a warm prefetched candidate must dedupe the external fan-out: %+v", res)
	}
	if res.ExternalAutoDecision != "warm_dedupe" {
		t.Fatalf("decision = %q, want warm_dedupe", res.ExternalAutoDecision)
	}
	if got := stub.calls.Load(); got != 0 {
		t.Fatalf("external provider calls = %d, want 0", got)
	}
	if res.Best == nil || res.Best.CandidateID != "warm-1" {
		t.Fatalf("expected the warm candidate as best, got %+v", res.Best)
	}
}
