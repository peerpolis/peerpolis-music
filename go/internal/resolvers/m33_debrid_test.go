package resolvers

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 33 resolver tests: availability truth and the album path.

type m33Provider struct {
	id       string
	priority int
	cached   bool
	err      error
	delay    time.Duration
	answers  map[string]DebridAvailability
	calls    atomic.Int32
}

func (p *m33Provider) ID() string                 { return p.id }
func (p *m33Provider) Kind() string               { return "generic" }
func (p *m33Provider) Name() string               { return "Provider " + p.id }
func (p *m33Provider) Priority() int              { return p.priority }
func (p *m33Provider) SupportsInstantCheck() bool { return true }
func (p *m33Provider) SupportsPerFileLink() bool  { return true }

func (p *m33Provider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	p.calls.Add(1)
	if p.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(p.delay):
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	if p.answers != nil {
		out := make(map[string]DebridAvailability, len(p.answers))
		for h, av := range p.answers {
			out[h] = av
		}
		return out, nil
	}
	out := make(map[string]DebridAvailability, len(hashes))
	for _, h := range hashes {
		out[h] = DebridAvailability{Cached: p.cached}
	}
	return out, nil
}

func (p *m33Provider) ResolveLink(context.Context, DebridLinkRequest) (DebridLink, error) {
	return DebridLink{}, ErrDebridNoCache
}

func (p *m33Provider) TestAccount(context.Context) (DebridAccount, error) {
	return DebridAccount{Label: "ok"}, nil
}

func m33Service(t *testing.T, providers ...DebridProvider) *DebridService {
	t.Helper()
	svc := NewDebridService(nil, NewTrackMatcher())
	svc.SetRegistry(&DebridProviderRegistry{providers: providers})
	return svc
}

func m33Candidates(hash string) []StreamCandidate {
	return []StreamCandidate{{Tier: TierExternal, CandidateID: "cand-" + hash, InfoHash: hash}}
}

func TestDebridEnrichTimeoutIsUnknownNotNotCached(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("a", 40)
	svc := m33Service(t, &m33Provider{id: "slow", priority: 1, delay: 3 * time.Second})

	enriched := svc.Enrich(context.Background(), m33Candidates(hash))
	if got := enriched[0].DebridStatus; got != DebridStatusUnknown {
		t.Fatalf("timeout status = %q, want unknown", got)
	}
}

func TestDebridEnrichNegativeRequiresEveryProvider(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("b", 40)

	t.Run("one negative plus a timeout is unknown", func(t *testing.T) {
		t.Parallel()
		svc := m33Service(t,
			&m33Provider{id: "p1", priority: 1},
			&m33Provider{id: "p2", priority: 2, delay: 3 * time.Second},
		)
		enriched := svc.Enrich(context.Background(), m33Candidates(hash))
		if got := enriched[0].DebridStatus; got != DebridStatusUnknown {
			t.Fatalf("status = %q, want unknown", got)
		}
	})

	t.Run("positive wins over a negative", func(t *testing.T) {
		t.Parallel()
		svc := m33Service(t,
			&m33Provider{id: "p1", priority: 1},
			&m33Provider{id: "p2", priority: 2, cached: true},
		)
		enriched := svc.Enrich(context.Background(), m33Candidates(hash))
		if enriched[0].DebridStatus != DebridStatusCached || enriched[0].DebridProviderID != "p2" {
			t.Fatalf("status = %q provider = %q", enriched[0].DebridStatus, enriched[0].DebridProviderID)
		}
	})

	t.Run("every provider negative is not_cached", func(t *testing.T) {
		t.Parallel()
		svc := m33Service(t,
			&m33Provider{id: "p1", priority: 1},
			&m33Provider{id: "p2", priority: 2},
		)
		enriched := svc.Enrich(context.Background(), m33Candidates(hash))
		if got := enriched[0].DebridStatus; got != DebridStatusNotCached {
			t.Fatalf("status = %q, want not_cached", got)
		}
	})
}

func TestDebridEnrichRateLimitedOnlyWhenEveryAnswerIs429(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("c", 40)

	t.Run("only a rate limit", func(t *testing.T) {
		t.Parallel()
		svc := m33Service(t, &m33Provider{id: "p1", priority: 1, err: ErrDebridRateLimited})
		enriched := svc.Enrich(context.Background(), m33Candidates(hash))
		if got := enriched[0].DebridStatus; got != DebridStatusRateLimited {
			t.Fatalf("status = %q, want rate_limited", got)
		}
	})

	t.Run("rate limit mixed with a negative is unknown", func(t *testing.T) {
		t.Parallel()
		svc := m33Service(t,
			&m33Provider{id: "p1", priority: 1, err: ErrDebridRateLimited},
			&m33Provider{id: "p2", priority: 2},
		)
		enriched := svc.Enrich(context.Background(), m33Candidates(hash))
		if got := enriched[0].DebridStatus; got != DebridStatusUnknown {
			t.Fatalf("status = %q, want unknown", got)
		}
	})
}

func TestDebridEnrichPartialAnswerIsNotNegative(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("d", 40)
	svc := m33Service(t, &m33Provider{
		id: "p1", priority: 1,
		answers: map[string]DebridAvailability{strings.Repeat("e", 40): {Cached: false}},
	})
	enriched := svc.Enrich(context.Background(), m33Candidates(hash))
	if got := enriched[0].DebridStatus; got != DebridStatusUnknown {
		t.Fatalf("partial answer status = %q, want unknown", got)
	}
}

func TestDebridCheckProviderAnswersForceBypassesCache(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("f", 40)
	provider := &m33Provider{id: "p1", priority: 1, cached: true}
	svc := m33Service(t, provider)

	first, err := svc.CheckProviderAnswers(context.Background(), "p1", []string{hash}, false)
	if err != nil || !first[hash].Cached {
		t.Fatalf("first answer = %+v err=%v", first, err)
	}
	if first[hash].Source != "provider" {
		t.Fatalf("first source = %q", first[hash].Source)
	}

	provider.cached = false
	cached, err := svc.CheckProviderAnswers(context.Background(), "p1", []string{hash}, false)
	if err != nil || !cached[hash].Cached {
		t.Fatalf("memory answer = %+v err=%v", cached, err)
	}
	if cached[hash].Source != "memory" {
		t.Fatalf("memory source = %q", cached[hash].Source)
	}
	if calls := provider.calls.Load(); calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}

	fresh, err := svc.CheckProviderAnswers(context.Background(), "p1", []string{hash}, true)
	if err != nil {
		t.Fatalf("forced answer: %v", err)
	}
	if fresh[hash].Cached {
		t.Fatalf("forced answer should be live: %+v", fresh[hash])
	}
	if calls := provider.calls.Load(); calls != 2 {
		t.Fatalf("provider calls = %d, want 2", calls)
	}
}

func TestAlbumGroupPrimaryDebridReachesSource(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("9", 40)
	primary := StreamCandidate{
		Tier: TierExternal, InfoHash: hash, ReleaseTitle: "Album",
		DebridStatus: DebridStatusCached, Delivery: DeliveryDebrid,
		DebridProviderID: "p1", DebridProviderName: "Provider p1",
	}
	g := &albumGroup{
		key: "external:hash:" + hash, plane: "external", primary: primary,
		cands:  []StreamCandidate{{Tier: TierExternal, InfoHash: hash}},
		covers: map[string]bool{"rec-1": true},
		trackCands: map[string]StreamCandidate{
			"rec-1": primary,
		},
		inspected: true,
	}
	src := g.toSource([]metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One", ArtistName: "A"}})
	if src.DebridStatus != DebridStatusCached || src.Delivery != DeliveryDebrid || src.DebridProviderID != "p1" {
		t.Fatalf("source debrid = %q delivery = %q provider = %q", src.DebridStatus, src.Delivery, src.DebridProviderID)
	}
}

type m33ExternalResolver struct{}

func (m33ExternalResolver) ID() string    { return "m33-addon" }
func (m33ExternalResolver) Kind() string  { return "http_addon" }
func (m33ExternalResolver) Name() string  { return "M33 Addon" }
func (m33ExternalResolver) Priority() int { return 1 }
func (m33ExternalResolver) Resolve(context.Context, metadata.TrackMeta, ResolveOptions) ([]StreamCandidate, error) {
	hash := strings.Repeat("7", 40)
	return []StreamCandidate{{
		CandidateID: "ext-m33", Tier: TierExternal, Visibility: "PUBLIC_OPEN",
		InfoHash: hash, MagnetURI: "magnet:?xt=urn:btih:" + hash,
		ReleaseTitle: "Album", FileName: "01 - One.flac", Seeders: 12,
	}}, nil
}

func TestAlbumSourcesResolveDoesNotCallDebridAvailability(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("7", 40)
	stream := NewStreamResolver(&fakeDaemonClient{connected: true}, "lossless")
	stream.SetExternalBridge(&mockExternalBridge{
		supported: true,
		inspectResp: &pbv1.InspectExternalTorrentResponse{
			InfoHash: hash,
			Files:    []*pbv1.ExternalTorrentFile{{FileIndex: 0, Path: "01 - One.flac", SizeBytes: 1000}},
		},
	})
	stream.SetExternalProviderLoader(&staticExternalLoader{resolvers: []ExternalResolver{m33ExternalResolver{}}})
	provider := &m33Provider{id: "p1", priority: 1, cached: true}
	stream.SetDebridRegistry(&DebridProviderRegistry{providers: []DebridProvider{provider}})

	album := NewAlbumSourceResolver(stream)
	res, err := album.Resolve(context.Background(), AlbumSourcesOptions{
		Tracks:          []metadata.TrackMeta{{RecordingMBID: "rec-1", Title: "One", ArtistName: "A", AlbumTitle: "Album"}},
		AlbumTitle:      "Album",
		ArtistName:      "A",
		IncludeExternal: true,
		TotalTimeout:    5 * time.Second,
		ProviderTimeout: 2 * time.Second,
		InspectTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	found := false
	for _, src := range res.Sources {
		if src.Tier >= TierExternal && strings.EqualFold(src.InfoHash, hash) {
			found = true
		}
	}
	if !found {
		t.Fatalf("external source missing: %+v", res.Sources)
	}
	if calls := provider.calls.Load(); calls != 0 {
		t.Fatalf("album resolve called availability %d times", calls)
	}
}
