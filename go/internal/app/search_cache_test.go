package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// Hermetic MusicBrainz search fixtures for the router cache/single-flight tests.
const (
	searchTestArtistsJSON = `{"artists":[{"id":"art-1","name":"Daft Punk","country":"FR"}]}`
	searchTestAlbumsJSON  = `{"release-groups":[{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1"}}]}]}`
	searchTestTracksJSON  = `{"recordings":[{"id":"rec-1","title":"One More Time","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1"}}]}]}`
)

// searchProviderCounts counts provider HTTP hits per category.
type searchProviderCounts struct {
	artists atomic.Int64
	albums  atomic.Int64
	tracks  atomic.Int64
}

func (c *searchProviderCounts) total() int64 {
	return c.artists.Load() + c.albums.Load() + c.tracks.Load()
}

type searchTestServerOptions struct {
	// gate may block a request; returning true means the gate fully handled it.
	gate func(w http.ResponseWriter, r *http.Request) bool
	// fail makes the fixture answer HTTP 500 for the request.
	fail func(r *http.Request) bool
}

type searchTestServer struct {
	server *httptest.Server
	counts *searchProviderCounts
}

func newSearchTestServer(t *testing.T, opts searchTestServerOptions) *searchTestServer {
	t.Helper()
	counts := &searchProviderCounts{}
	serve := func(w http.ResponseWriter, r *http.Request, payload string) {
		if opts.fail != nil && opts.fail(r) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if opts.gate != nil && opts.gate(w, r) {
			return
		}
		_, _ = w.Write([]byte(payload))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mb/artist":
			counts.artists.Add(1)
			serve(w, r, searchTestArtistsJSON)
		case "/mb/release-group":
			counts.albums.Add(1)
			serve(w, r, searchTestAlbumsJSON)
		case "/mb/recording":
			counts.tracks.Add(1)
			serve(w, r, searchTestTracksJSON)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return &searchTestServer{server: srv, counts: counts}
}

// newSearchCacheTestRouter starts a real Router wired to the hermetic fixture.
func newSearchCacheTestRouter(t *testing.T, srv *searchTestServer) *Router {
	t.Helper()
	cfg := isolatedConfig(t, metadata.Endpoints{
		MusicBrainz:     srv.server.URL + "/mb",
		CoverArtArchive: srv.server.URL + "/caa",
		ListenBrainz:    srv.server.URL + "/lb",
		LRCLIB:          srv.server.URL + "/lrc",
	})
	router := NewRouter(cfg, func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router start: %v", err)
	}
	t.Cleanup(router.Stop)
	return router
}

type searchCallOutcome struct {
	OK     bool
	Error  string
	Result metadata.SearchResults
}

func callSearchRaw(router *Router, reqJSON string) searchCallOutcome {
	resp := router.Call(context.Background(), "catalog.search", []byte(reqJSON))
	var env struct {
		OK    bool                   `json:"ok"`
		Error string                 `json:"error,omitempty"`
		Data  metadata.SearchResults `json:"data,omitempty"`
	}
	if err := json.Unmarshal(resp, &env); err != nil {
		return searchCallOutcome{Error: fmt.Sprintf("decode response: %v (%s)", err, string(resp))}
	}
	return searchCallOutcome{OK: env.OK, Error: env.Error, Result: env.Data}
}

func requireSearchOK(t *testing.T, label string, out searchCallOutcome) metadata.SearchResults {
	t.Helper()
	if !out.OK {
		t.Fatalf("%s failed: %s", label, out.Error)
	}
	if out.Error != "" {
		t.Fatalf("%s returned an error: %s", label, out.Error)
	}
	return out.Result
}

// fakeSearchClock is the deterministic clock injected through Router.searchNow.
type fakeSearchClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeSearchClock(start time.Time) *fakeSearchClock {
	return &fakeSearchClock{now: start}
}

func (c *fakeSearchClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeSearchClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func installSearchClock(t *testing.T, router *Router, clock *fakeSearchClock) {
	t.Helper()
	router.searchMu.Lock()
	router.searchNow = clock.Now
	router.searchMu.Unlock()
}

func searchCacheLen(router *Router) int {
	router.searchMu.Lock()
	defer router.searchMu.Unlock()
	return len(router.searchCache)
}

func searchCacheHasKey(router *Router, req SearchRequest) bool {
	key := newSearchCacheKey(req)
	router.searchMu.Lock()
	defer router.searchMu.Unlock()
	_, ok := router.searchCache[key]
	return ok
}

func waitFor(t *testing.T, label string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}

// TestSearchCacheSameQueryFilterSwitchDoesNotCancel proves that switching the
// category filter on the same query leaves the in-flight All search running (and
// cached) instead of killing it the way a different query does.
func TestSearchCacheSameQueryFilterSwitchDoesNotCancel(t *testing.T) {
	gateCh := make(chan struct{})
	arrived := make(chan struct{}, 8)
	srv := newSearchTestServer(t, searchTestServerOptions{
		gate: func(_ http.ResponseWriter, r *http.Request) bool {
			if r.URL.Query().Get("query") != "slow-switch" {
				return false
			}
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return true
			case <-gateCh:
				return false
			}
		},
	})
	router := newSearchCacheTestRouter(t, srv)

	allCh := make(chan searchCallOutcome, 1)
	go func() {
		allCh <- callSearchRaw(router, `{"query":"slow-switch","filter":"all","limit":10}`)
	}()
	// The All search is now blocked in the providers on its first MB category.
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("All search never reached the provider")
	}

	artistsCh := make(chan searchCallOutcome, 1)
	go func() {
		artistsCh <- callSearchRaw(router, `{"query":"slow-switch","filter":"artists","limit":10}`)
	}()
	// Wait until the Artists provider request is also in flight; this proves the
	// filter switch did not wait for/cancel the in-flight All search.
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatalf("expected both same-query providers in flight; artist hits=%d album hits=%d track hits=%d",
			srv.counts.artists.Load(), srv.counts.albums.Load(), srv.counts.tracks.Load())
	}
	close(gateCh)

	all := requireSearchOK(t, "All search (same-query filter switch)", <-allCh)
	artists := requireSearchOK(t, "Artists search (same-query filter switch)", <-artistsCh)
	if len(all.Artists) != 1 || all.Artists[0].MBID != "art-1" {
		t.Fatalf("All search lost its artist slice: %+v", all.Artists)
	}
	if !reflect.DeepEqual(all.Artists, artists.Artists) {
		t.Fatalf("same-query filter switch returned a different artist slice: all=%+v artists=%+v", all.Artists, artists.Artists)
	}

	// The completed All search must be cached: an identical follow-up call makes
	// no provider request at all.
	before := srv.counts.total()
	cached := requireSearchOK(t, "cached All search", callSearchRaw(router, `{"query":"slow-switch","filter":"all","limit":10}`))
	if after := srv.counts.total(); after != before {
		t.Fatalf("cached follow-up made %d provider calls, want 0", after-before)
	}
	if !reflect.DeepEqual(cached, all) {
		t.Fatalf("cached result differs from the original: cached=%+v all=%+v", cached, all)
	}
}

// TestSearchCacheSingleFlight proves that two concurrent identical searches
// share one provider call and return identical results.
func TestSearchCacheSingleFlight(t *testing.T) {
	gateCh := make(chan struct{})
	arrived := make(chan struct{}, 4)
	srv := newSearchTestServer(t, searchTestServerOptions{
		gate: func(_ http.ResponseWriter, r *http.Request) bool {
			if r.URL.Query().Get("query") != "single-flight" {
				return false
			}
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return true
			case <-gateCh:
				return false
			}
		},
	})
	router := newSearchCacheTestRouter(t, srv)

	leaderCh := make(chan searchCallOutcome, 1)
	go func() {
		leaderCh <- callSearchRaw(router, `{"query":"single-flight","filter":"artists","limit":10}`)
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("leader search never reached the provider")
	}

	followerCh := make(chan searchCallOutcome, 1)
	go func() {
		followerCh <- callSearchRaw(router, `{"query":"single-flight","filter":"artists","limit":10}`)
	}()

	key := newSearchCacheKey(SearchRequest{Query: "single-flight", Filter: "artists", Limit: 10})
	waitFor(t, "follower to join the in-flight leader", 5*time.Second, func() bool {
		router.searchMu.Lock()
		defer router.searchMu.Unlock()
		flight := router.searchFlights[key]
		return flight != nil && flight.waiters == 1
	})

	close(gateCh)
	leader := requireSearchOK(t, "leader search", <-leaderCh)
	follower := requireSearchOK(t, "follower search", <-followerCh)
	if !reflect.DeepEqual(leader.Artists, follower.Artists) {
		t.Fatalf("single-flight responses differ: leader=%+v follower=%+v", leader.Artists, follower.Artists)
	}
	if got := srv.counts.artists.Load(); got != 1 {
		t.Fatalf("provider artist hits = %d, want 1 (duplicate must join the leader)", got)
	}

	// A later identical call is served from the result cache.
	cached := requireSearchOK(t, "cached search", callSearchRaw(router, `{"query":"single-flight","filter":"artists","limit":10}`))
	if got := srv.counts.artists.Load(); got != 1 {
		t.Fatalf("cached follow-up raised provider hits to %d, want 1", got)
	}
	if !reflect.DeepEqual(cached.Artists, leader.Artists) {
		t.Fatalf("cached result differs: cached=%+v leader=%+v", cached.Artists, leader.Artists)
	}
}

// TestSearchCacheTTLAndInvalidation covers the injectable clock TTLs (60s
// success, 10s degraded), the LRU bound, and invalidation on settings.update,
// cache.clear (metadata), daemon.reconnect and Router.Stop.
func TestSearchCacheTTLAndInvalidation(t *testing.T) {
	clock := newFakeSearchClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	srv := newSearchTestServer(t, searchTestServerOptions{
		fail: func(r *http.Request) bool {
			return r.URL.Path == "/mb/recording" && r.URL.Query().Get("query") == "degraded-ttl"
		},
	})
	router := newSearchCacheTestRouter(t, srv)
	installSearchClock(t, router, clock)

	// --- TTL: successful results live 60s -------------------------------------------------
	first := requireSearchOK(t, "ttl prime", callSearchRaw(router, `{"query":"ttl-query","filter":"tracks","limit":10}`))
	if first.Degraded {
		t.Fatalf("healthy search degraded: %+v", first)
	}
	if got := srv.counts.tracks.Load(); got != 1 {
		t.Fatalf("prime provider hits = %d, want 1", got)
	}
	clock.Advance(30 * time.Second)

	// Drop the provider-level SQLite cache directly (without invalidating the
	// router cache) so a router cache miss becomes observable via the hit count.
	router.mu.RLock()
	agg := router.aggregator
	router.mu.RUnlock()
	if agg == nil {
		t.Fatal("aggregator is not initialized")
	}
	if _, err := agg.ClearCache(context.Background(), "metadata"); err != nil {
		t.Fatalf("clear provider cache: %v", err)
	}

	hit := requireSearchOK(t, "ttl hit at +30s", callSearchRaw(router, `{"query":"ttl-query","filter":"tracks","limit":10}`))
	if !reflect.DeepEqual(hit, first) {
		t.Fatalf("cache hit returned a different result: %+v", hit)
	}
	if got := srv.counts.tracks.Load(); got != 1 {
		t.Fatalf("cache hit at +30s made a provider call (hits=%d)", got)
	}
	clock.Advance(31 * time.Second) // now +61s > 60s TTL

	expired := requireSearchOK(t, "ttl expiry at +61s", callSearchRaw(router, `{"query":"ttl-query","filter":"tracks","limit":10}`))
	if !reflect.DeepEqual(expired, first) {
		t.Fatalf("refetched result differs: %+v", expired)
	}
	if got := srv.counts.tracks.Load(); got != 2 {
		t.Fatalf("expired entry was not refetched (provider hits=%d, want 2)", got)
	}
	refetchedAgain := requireSearchOK(t, "ttl re-hit", callSearchRaw(router, `{"query":"ttl-query","filter":"tracks","limit":10}`))
	_ = refetchedAgain
	if got := srv.counts.tracks.Load(); got != 2 {
		t.Fatalf("refetched entry was not cached (provider hits=%d, want 2)", got)
	}

	// --- TTL: degraded results live only 10s ----------------------------------------------
	degraded := requireSearchOK(t, "degraded prime", callSearchRaw(router, `{"query":"degraded-ttl","filter":"tracks","limit":10}`))
	if !degraded.Degraded || !reflect.DeepEqual(degraded.DegradedCategories, []string{"tracks"}) {
		t.Fatalf("expected a degraded tracks response, got %+v", degraded)
	}
	baseHits := srv.counts.tracks.Load()
	clock.Advance(9 * time.Second)
	requireSearchOK(t, "degraded cache hit at +9s", callSearchRaw(router, `{"query":"degraded-ttl","filter":"tracks","limit":10}`))
	if got := srv.counts.tracks.Load(); got != baseHits {
		t.Fatalf("degraded cache hit at +9s made a provider call (hits=%d, want %d)", got, baseHits)
	}
	clock.Advance(2 * time.Second) // +11s > 10s degraded TTL
	retried := requireSearchOK(t, "degraded retry at +11s", callSearchRaw(router, `{"query":"degraded-ttl","filter":"tracks","limit":10}`))
	if !retried.Degraded {
		t.Fatalf("expected the retried response to stay degraded, got %+v", retried)
	}
	if got := srv.counts.tracks.Load(); got != baseHits+1 {
		t.Fatalf("degraded entry was not retried after 10s (hits=%d, want %d)", got, baseHits+1)
	}

	// --- invalidation on settings.update / cache.clear / daemon.reconnect -----------------
	invalidate := func(t *testing.T, cmd, body, query string) {
		t.Helper()
		reqJSON := fmt.Sprintf(`{"query":%q,"filter":"tracks","limit":10}`, query)
		requireSearchOK(t, "prime "+query, callSearchRaw(router, reqJSON))
		keyReq := SearchRequest{Query: query, Filter: "tracks", Limit: 10}
		if !searchCacheHasKey(router, keyReq) {
			t.Fatalf("%s: search result was not cached before invalidation", cmd)
		}
		var resp struct {
			OK    bool   `json:"ok"`
			Error string `json:"error,omitempty"`
		}
		if err := json.Unmarshal(router.Call(context.Background(), cmd, []byte(body)), &resp); err != nil || !resp.OK {
			t.Fatalf("%s failed: err=%v response=%+v", cmd, err, resp)
		}
		if searchCacheHasKey(router, keyReq) {
			t.Fatalf("%s did not invalidate the cached search result", cmd)
		}
		// The command must not break subsequent searches.
		requireSearchOK(t, "search after "+cmd, callSearchRaw(router, reqJSON))
	}
	invalidate(t, "settings.update", `{}`, "inv-settings")
	invalidate(t, "cache.clear", `{"target":"metadata"}`, "inv-cache")
	invalidate(t, "daemon.reconnect", `{}`, "inv-reconnect")
	// An artwork-only cache clear must keep search results (only metadata/all do).
	artworkReq := `{"query":"inv-artwork","filter":"tracks","limit":10}`
	requireSearchOK(t, "prime inv-artwork", callSearchRaw(router, artworkReq))
	if err := json.Unmarshal(router.Call(context.Background(), "cache.clear", []byte(`{"target":"artwork"}`)), &struct {
		OK bool `json:"ok"`
	}{}); err != nil {
		t.Fatalf("cache.clear artwork: %v", err)
	}
	if !searchCacheHasKey(router, SearchRequest{Query: "inv-artwork", Filter: "tracks", Limit: 10}) {
		t.Fatal("cache.clear artwork must not invalidate search results")
	}

	// --- LRU bound ------------------------------------------------------------------------
	for i := 0; i < 33; i++ {
		requireSearchOK(t, fmt.Sprintf("lru query %d", i), callSearchRaw(router, fmt.Sprintf(`{"query":"lru-%d","filter":"tracks","limit":10}`, i)))
	}
	if got := searchCacheLen(router); got != searchCacheMaxEntries {
		t.Fatalf("search cache holds %d entries, want the LRU bound %d", got, searchCacheMaxEntries)
	}
	if searchCacheHasKey(router, SearchRequest{Query: "lru-0", Filter: "tracks", Limit: 10}) {
		t.Fatal("oldest cache entry was not evicted by the LRU bound")
	}
	if !searchCacheHasKey(router, SearchRequest{Query: "lru-32", Filter: "tracks", Limit: 10}) {
		t.Fatal("newest cache entry is missing")
	}

	// --- Router.Stop clears the cache -----------------------------------------------------
	router.Stop()
	if got := searchCacheLen(router); got != 0 {
		t.Fatalf("Router.Stop left %d search cache entries, want 0", got)
	}
}
