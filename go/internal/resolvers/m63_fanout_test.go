package resolvers

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 63 (D1/D4): every enabled provider is consulted in one window,
// YouTube included, and the configured source order only ranks the answer.

type m63StaticProvider struct {
	id    string
	kind  string
	calls atomic.Int32
	cands []StreamCandidate
}

func (p *m63StaticProvider) ID() string    { return p.id }
func (p *m63StaticProvider) Kind() string  { return p.kind }
func (p *m63StaticProvider) Name() string  { return "M63 " + p.id }
func (p *m63StaticProvider) Priority() int { return 10 }
func (p *m63StaticProvider) Resolve(context.Context, metadata.TrackMeta, ResolveOptions) ([]StreamCandidate, error) {
	p.calls.Add(1)
	return append([]StreamCandidate(nil), p.cands...), nil
}

func m63YouTubeDaemon() (*m38MockDaemon, *pbv1.SearchYouTubeResponse) {
	resp := &pbv1.SearchYouTubeResponse{Candidates: []*pbv1.YouTubeCandidate{{
		VideoId:         "yt63",
		Title:           "Nightcall",
		Artist:          "Kavinsky",
		Album:           "OutRun",
		DurationMs:      258000,
		MatchScore:      0.9,
		IsOfficialMusic: true,
	}}}
	d := newM38MockDaemon(true)
	d.searchResp = resp
	return d, resp
}

func m63SwarmProvider(id string, seeders int) *m63StaticProvider {
	return &m63StaticProvider{
		id:   id,
		kind: ProviderKindTorznab,
		cands: []StreamCandidate{{
			CandidateID:  id + "-cand",
			InfoHash:     strings.Repeat("a", 40),
			ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
			Codec:        "FLAC",
			Seeders:      seeders,
			Delivery:     DeliverySwarm,
		}},
	}
}

func TestM63FanOutStartsAllEnabledProvidersIncludingYouTube(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	track := m38SampleTrack()
	d, _ := m63YouTubeDaemon()
	r := NewStreamResolver(d, QualityLossless)
	swarm := m63SwarmProvider("torz-m63", 7)
	r.RegisterExternalResolver(swarm)

	res, err := r.Resolve(ctx, track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if swarm.calls.Load() != 1 {
		t.Fatalf("torznab provider calls = %d, want 1", swarm.calls.Load())
	}
	if d.searchCalls.Load() != 1 || !res.YouTubeQueried {
		t.Fatalf("YouTube calls = %d queried=%v, want 1/true in the same window", d.searchCalls.Load(), res.YouTubeQueried)
	}
	if res.StopReason != ResolveStopComplete {
		t.Fatalf("StopReason = %q, want %q", res.StopReason, ResolveStopComplete)
	}
	if res.Fallback == nil || res.Fallback.YouTubeVideoID != "yt63" {
		t.Fatalf("Fallback = %+v, want the same-window YouTube candidate", res.Fallback)
	}
	if res.Best == nil || res.Best.Delivery != DeliverySwarm {
		t.Fatalf("Best = %+v, want the higher-priority swarm candidate", res.Best)
	}
}

func TestM63LateProviderNotGatedByOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	track := m38SampleTrack()
	d, _ := m63YouTubeDaemon()
	r := NewStreamResolver(d, QualityLossless)
	r.SetSourceOrder([]string{SourceKindYouTubeMusic, SourceKindPublicSwarm, SourceKindArchive, SourceKindDebridCached, SourceKindPeerPolisGroup})
	late := m63SwarmProvider("torz-late", 25)
	r.RegisterExternalResolver(late)

	res, err := r.Resolve(ctx, track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if late.calls.Load() != 1 {
		t.Fatalf("provider ranked after youtube_music was called %d times, want 1", late.calls.Load())
	}
	if res.Best == nil || res.Best.Delivery != DeliveryYouTubeMusic {
		t.Fatalf("Best = %+v, want YouTube (first in the configured order)", res.Best)
	}
	if res.Fallback == nil || res.Fallback.YouTubeVideoID != "yt63" {
		t.Fatalf("Fallback = %+v, want the YouTube candidate", res.Fallback)
	}
}

func TestM63PriorityPermutationDoesNotGate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	track := m38SampleTrack()
	orders := permutations([]string{
		SourceKindArchive, SourceKindDebridCached, SourceKindPeerPolisGroup, SourceKindPublicSwarm, SourceKindYouTubeMusic,
	})
	for _, order := range orders {
		d, _ := m63YouTubeDaemon()
		r := NewStreamResolver(d, QualityLossless)
		r.SetSourceOrder(order)
		p := m63SwarmProvider("torz-perm", 5)
		r.RegisterExternalResolver(p)
		if _, err := r.Resolve(ctx, track, ResolveOptions{}); err != nil {
			t.Fatalf("Resolve(order=%v) failed: %v", order, err)
		}
		if p.calls.Load() != 1 || d.searchCalls.Load() != 1 {
			t.Fatalf("order=%v: provider=%d youtube=%d, want 1/1", order, p.calls.Load(), d.searchCalls.Load())
		}
	}
}

// permutations returns every ordering of the given values (used to prove the
// consultation invariant for all 120 source-order permutations).
func permutations(values []string) [][]string {
	if len(values) <= 1 {
		return [][]string{append([]string(nil), values...)}
	}
	out := make([][]string, 0, 120)
	for i := range values {
		rest := make([]string, 0, len(values)-1)
		rest = append(rest, values[:i]...)
		rest = append(rest, values[i+1:]...)
		for _, tail := range permutations(rest) {
			out = append(out, append([]string{values[i]}, tail...))
		}
	}
	return out
}
