package resolvers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// UI Milestone 60, D7: the Torznab per-request timeout is bounded by — never
// equal to — the enclosing phase, and by the caller's remaining deadline.
func TestM60TorznabTimeoutBoundedByBudget(t *testing.T) {
	if got := torznabStepTimeout(context.Background(), 5*time.Second); got >= 5*time.Second {
		t.Fatalf("torznab timeout with a 5s budget = %v, must be strictly below", got)
	}
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer shortCancel()
	if got := torznabStepTimeout(shortCtx, 5*time.Second); got >= 400*time.Millisecond {
		t.Fatalf("torznab timeout = %v, must stay below the caller deadline (400ms)", got)
	}
	if got := torznabStepTimeout(context.Background(), 0); got > perTorznabQueryTimeout {
		t.Fatalf("torznab fallback timeout = %v, must not exceed the per-query default", got)
	}

	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer server.Close()

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "m60-torznab", Name: "M60 Torznab", BaseURL: server.URL + "/torznab",
		APIKey: "k", Categories: "3000", Enabled: true, PriorityOrder: 1,
	}, server.Client(), "m60-test-agent")

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := resolver.Resolve(ctx, metadata.TrackMeta{
		ArtistName: "M60 Artist", AlbumTitle: "M60 Album", Title: "M60 Track",
	}, ResolveOptions{ProviderTimeout: 250 * time.Millisecond})
	elapsed := time.Since(start)

	if atomic.LoadInt32(&requests) == 0 {
		t.Fatal("torznab resolver never issued a request")
	}
	if elapsed > 900*time.Millisecond {
		t.Fatalf("torznab resolve took %v, far beyond the 600ms budget", elapsed)
	}
	if err == nil {
		t.Fatal("torznab resolve against a sleeping endpoint must fail/cancel, not succeed")
	}
}
