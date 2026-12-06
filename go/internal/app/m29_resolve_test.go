package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 29: interactive stream.resolve budget and the additive policy
// projection consumed by the C++ second-phase fallback.

type m29BudgetProvider struct {
	mu       sync.Mutex
	timeouts []time.Duration
}

func (p *m29BudgetProvider) ID() string    { return "m29-budget-provider" }
func (p *m29BudgetProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m29BudgetProvider) Name() string  { return "M29 Budget Provider" }
func (p *m29BudgetProvider) Priority() int { return 1 }
func (p *m29BudgetProvider) Resolve(_ context.Context, _ metadata.TrackMeta, opts resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	p.mu.Lock()
	p.timeouts = append(p.timeouts, opts.ProviderTimeout)
	p.mu.Unlock()
	return nil, nil
}

func (p *m29BudgetProvider) lastTimeout() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.timeouts) == 0 {
		return 0
	}
	return p.timeouts[len(p.timeouts)-1]
}

func TestM29InteractiveResolveBudgetIsBounded(t *testing.T) {
	r, _ := startM22Router(t)
	provider := &m29BudgetProvider{}
	r.resolver.RegisterExternalResolver(provider)
	includeExternal := true

	ok, data, errMsg := m22Call(t, r, "stream.resolve", map[string]any{
		"track": map[string]any{
			"recording_mbid": "rec-m29-budget",
			"title":          "Budget Track",
			"artist_name":    "Budget Artist",
		},
		"include_external": true,
	})
	if !ok {
		t.Fatalf("stream.resolve failed: %s", errMsg)
	}
	if got := provider.lastTimeout(); got != interactiveExternalBudget {
		t.Fatalf("interactive provider timeout = %v, want %v", got, interactiveExternalBudget)
	}
	if interactiveExternalBudget >= 25*time.Second {
		t.Fatalf("interactive budget must be shorter than the background timeout, got %v", interactiveExternalBudget)
	}
	if mode, _ := data["external_mode"].(string); mode != resolvers.FallbackAuto {
		t.Fatalf("external_mode = %q, want auto", mode)
	}
	if queried, _ := data["external_queried"].(bool); !queried {
		t.Fatalf("explicit include_external must query the provider: %+v", data)
	}

	// Non-interactive resolver callers keep the longer background budget.
	if _, err := r.resolver.Resolve(context.Background(), metadata.TrackMeta{
		RecordingMBID: "rec-m29-background", Title: "Background", ArtistName: "Artist",
	}, resolvers.ResolveOptions{IncludeExternal: &includeExternal}); err != nil {
		t.Fatalf("direct Resolve failed: %v", err)
	}
	if got := provider.lastTimeout(); got != 25*time.Second {
		t.Fatalf("background provider timeout = %v, want 25s", got)
	}
}
