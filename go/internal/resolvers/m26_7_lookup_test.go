package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func m267TorznabXML(title, infoHash, downloadURL, magnetURL string) string {
	var enclosure, magnetAttr string
	if downloadURL != "" {
		enclosure = fmt.Sprintf(`<enclosure url="%s" length="1" type="application/x-bittorrent"/>`, downloadURL)
	}
	if magnetURL != "" {
		magnetAttr = fmt.Sprintf(`<torznab:attr name="magneturl" value="%s"/>`, magnetURL)
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>fixture</title><item>
<title>%s</title>%s%s<torznab:attr name="infohash" value="%s"/>
</item></channel></rss>`, title, enclosure, magnetAttr, infoHash)
}

func m267EmptyRSS() string {
	return `<?xml version="1.0"?><rss version="2.0"><channel><title>fixture</title></channel></rss>`
}

func TestM26_7TorznabSearchInfoHashMatch(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("torznab-match")
	hash, _ := m267TorrentHashes(t, raw)
	var query map[string]string
	var mu sync.Mutex
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(raw)
		case strings.HasPrefix(r.URL.Path, "/torznab"):
			mu.Lock()
			query = map[string]string{}
			for k := range r.URL.Query() {
				query[k] = r.URL.Query().Get(k)
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(m267TorznabXML("Release", hash, srv.URL+"/dl/1", "")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "tz-1", Name: "Fixture", BaseURL: srv.URL + "/torznab", APIKey: "k", Categories: "3000", Enabled: true,
	}, srv.Client(), "test-agent")
	result, err := resolver.SearchInfoHash(context.Background(), hash, "")
	if err != nil {
		t.Fatalf("SearchInfoHash: %v", err)
	}
	if len(result.Candidates) != 1 || result.Queries != 1 {
		t.Fatalf("result = %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if query["t"] != "search" || query["q"] != hash || query["apikey"] != "k" {
		t.Fatalf("query = %+v", query)
	}
	if _, hasCat := query["cat"]; hasCat {
		t.Fatalf("hash probe must not send cat: %+v", query)
	}
}

func TestM26_7TorznabSearchInfoHashMagnetOnly(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("magnet-only")
	hash, _ := m267TorrentHashes(t, raw)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(m267TorznabXML("Release", hash, "", "magnet:?xt=urn:btih:"+hash)))
	}))
	defer srv.Close()
	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "tz", Name: "Fixture", BaseURL: srv.URL, Categories: "3000", Enabled: true,
	}, srv.Client(), "test-agent")
	result, err := resolver.SearchInfoHash(context.Background(), hash, "")
	if err != nil {
		t.Fatalf("SearchInfoHash: %v", err)
	}
	if len(result.Candidates) != 0 || result.Queries != 1 {
		t.Fatalf("magnet-only result = %+v", result)
	}
}

func TestM26_7TorznabSearchInfoHashTitleHint(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("title-hint")
	hash, _ := m267TorrentHashes(t, raw)
	var queries []string
	var mu sync.Mutex
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/dl/") {
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(raw)
			return
		}
		q := r.URL.Query().Get("q")
		mu.Lock()
		queries = append(queries, q)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/rss+xml")
		if q == "Release Title" {
			_, _ = w.Write([]byte(m267TorznabXML("Release Title", hash, srv.URL+"/dl/1", "")))
			return
		}
		_, _ = w.Write([]byte(m267EmptyRSS()))
	}))
	defer srv.Close()
	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "tz", Name: "Fixture", BaseURL: srv.URL, Categories: "3000", Enabled: true,
	}, srv.Client(), "test-agent")
	result, err := resolver.SearchInfoHash(context.Background(), hash, "Release Title")
	if err != nil {
		t.Fatalf("SearchInfoHash: %v", err)
	}
	if result.Queries != 2 || len(result.Candidates) != 1 {
		t.Fatalf("result = %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 2 || queries[0] != hash || queries[1] != "Release Title" {
		t.Fatalf("queries = %+v", queries)
	}
}

func TestM26_7TorznabSearchInfoHashNoTitleHint(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("no-hint")
	hash, _ := m267TorrentHashes(t, raw)
	var requests int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(m267EmptyRSS()))
	}))
	defer srv.Close()
	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "tz", Name: "Fixture", BaseURL: srv.URL, Categories: "3000", Enabled: true,
	}, srv.Client(), "test-agent")
	result, err := resolver.SearchInfoHash(context.Background(), hash, "")
	if err != nil {
		t.Fatalf("SearchInfoHash: %v", err)
	}
	if result.Queries != 1 || len(result.Candidates) != 0 {
		t.Fatalf("result = %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 1 {
		t.Fatalf("requests = %d", requests)
	}
}

func TestM26_7TorznabSearchInfoHashRateLimited(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("a", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID: "tz", Name: "Fixture", BaseURL: srv.URL, Categories: "3000", Enabled: true,
	}, srv.Client(), "test-agent")
	_, err := resolver.SearchInfoHash(context.Background(), hash, "")
	var httpErr *ProviderHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusTooManyRequests {
		t.Fatalf("err = %v", err)
	}
}

// --- lookup engine fakes ---------------------------------------------------

type m267FakeSearchProvider struct {
	mu      sync.Mutex
	id      string
	calls   int
	result  InfoHashSearchResult
	err     error
	block   chan struct{}
	respect bool
}

func (p *m267FakeSearchProvider) ID() string    { return p.id }
func (p *m267FakeSearchProvider) Kind() string  { return ProviderKindTorznab }
func (p *m267FakeSearchProvider) Name() string  { return p.id }
func (p *m267FakeSearchProvider) Priority() int { return 0 }
func (p *m267FakeSearchProvider) Resolve(context.Context, metadata.TrackMeta, ResolveOptions) ([]StreamCandidate, error) {
	return nil, nil
}
func (p *m267FakeSearchProvider) SearchInfoHash(ctx context.Context, _, _ string) (InfoHashSearchResult, error) {
	p.mu.Lock()
	p.calls++
	block := p.block
	p.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			if p.respect {
				return InfoHashSearchResult{}, ctx.Err()
			}
		}
	}
	return p.result, p.err
}
func (p *m267FakeSearchProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type m267StaticLoader struct {
	providers []ExternalResolver
}

func (l *m267StaticLoader) LoadExternalResolvers(context.Context) ([]ExternalResolver, error) {
	return l.providers, nil
}

func m267TorrentServer(t *testing.T, raw []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestM26_7LookupIndexerMatch(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("lookup-match")
	hash, _ := m267TorrentHashes(t, raw)
	srv := m267TorrentServer(t, raw)
	provider := &m267FakeSearchProvider{id: "tz", result: InfoHashSearchResult{
		Candidates: []InfoHashCandidate{{DownloadURL: srv.URL + "/dl/1"}}, Queries: 1,
	}}
	cache := NewMetaInfoCache(t.TempDir())
	lookup := NewMetaInfoLookup(cache, &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	result := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if result.Category != MetaInfoCategoryMatch || len(result.Bytes) == 0 {
		t.Fatalf("result = %+v", result)
	}
	if got := cache.Get(hash); string(got) != string(raw) {
		t.Fatal("match was not written to the cache")
	}
}

func TestM26_7LookupMismatch(t *testing.T) {
	t.Parallel()
	good := m267V1Torrent("good")
	hash, _ := m267TorrentHashes(t, good)
	other := m267V1Torrent("other")
	srv := m267TorrentServer(t, other)
	provider := &m267FakeSearchProvider{id: "tz", result: InfoHashSearchResult{
		Candidates: []InfoHashCandidate{{DownloadURL: srv.URL + "/dl/1"}}, Queries: 1,
	}}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	result := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if result.Category != MetaInfoCategoryMismatch || len(result.Bytes) != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestM26_7LookupNoMatchAndNegativeCache(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("b", 40)
	provider := &m267FakeSearchProvider{id: "tz", result: InfoHashSearchResult{Queries: 1}}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	first := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if first.Category != MetaInfoCategoryNoMatch {
		t.Fatalf("first = %+v", first)
	}
	second := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if second.Category != MetaInfoCategoryNoMatch {
		t.Fatalf("second = %+v", second)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (negative cache)", provider.callCount())
	}
}

func TestM26_7LookupRateLimited(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("c", 40)
	provider := &m267FakeSearchProvider{id: "tz", err: &ProviderHTTPError{Status: http.StatusTooManyRequests, Err: errors.New("slow down")}}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	result := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if result.Category != MetaInfoCategoryRateLimited {
		t.Fatalf("result = %+v", result)
	}
	_ = lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
}

func TestM26_7LookupDeadline(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("d", 40)
	provider := &m267FakeSearchProvider{id: "tz", block: make(chan struct{}), respect: true}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	result := lookup.LookupIndexers(ctx, MetaInfoLookupRequest{InfoHash: hash})
	if result.Category != MetaInfoCategoryTimeout {
		t.Fatalf("result = %+v", result)
	}
}

func TestM26_7LookupSingleFlight(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("single-flight")
	hash, _ := m267TorrentHashes(t, raw)
	srv := m267TorrentServer(t, raw)
	provider := &m267FakeSearchProvider{
		id:      "tz",
		result:  InfoHashSearchResult{Candidates: []InfoHashCandidate{{DownloadURL: srv.URL + "/dl/1"}}, Queries: 1},
		block:   make(chan struct{}),
		respect: true,
	}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	type outcome struct{ result MetaInfoResult }
	results := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			results <- outcome{lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	if provider.callCount() != 1 {
		t.Fatalf("provider calls while blocked = %d, want 1", provider.callCount())
	}
	close(provider.block)
	for i := 0; i < 2; i++ {
		select {
		case got := <-results:
			if got.result.Category != MetaInfoCategoryMatch {
				t.Fatalf("result = %+v", got.result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("single-flight waiter did not return")
		}
	}
}

func TestM26_7LookupFolderShortCircuits(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("folder-hit")
	hash, _ := m267TorrentHashes(t, raw)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hash+".torrent"), raw, 0o600); err != nil {
		t.Fatalf("write folder: %v", err)
	}
	provider := &m267FakeSearchProvider{id: "tz"}
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	got := lookup.ResolveLocal(hash, dir)
	if string(got) != string(raw) {
		t.Fatalf("ResolveLocal returned wrong bytes")
	}
	if provider.callCount() != 0 {
		t.Fatal("folder hit reached the provider")
	}
}

func TestM26_7LookupCacheShortCircuits(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("cache-hit")
	hash, _ := m267TorrentHashes(t, raw)
	cache := NewMetaInfoCache(t.TempDir())
	if _, ok := cache.Put(raw, hash); !ok {
		t.Fatal("seed cache failed")
	}
	provider := &m267FakeSearchProvider{id: "tz"}
	lookup := NewMetaInfoLookup(cache, &m267StaticLoader{providers: []ExternalResolver{provider}}, nil)
	result := lookup.LookupIndexers(context.Background(), MetaInfoLookupRequest{InfoHash: hash})
	if result.Category != MetaInfoCategoryMatch || provider.callCount() != 0 {
		t.Fatalf("result = %+v calls=%d", result, provider.callCount())
	}
}

func TestM26_7LookupBudgetWindow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), nil, nil)
	lookup.now = func() time.Time { return now }
	if !lookup.takeRequests(metaInfoLookupGlobalRequestsPerMin) {
		t.Fatal("full budget refused")
	}
	if lookup.takeRequests(1) {
		t.Fatal("budget exceeded without waiting")
	}
	now = now.Add(61 * time.Second)
	if !lookup.takeRequests(1) {
		t.Fatal("window did not slide")
	}
}

func TestM26_7LookupProviderInterval(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	lookup := NewMetaInfoLookup(NewMetaInfoCache(t.TempDir()), nil, nil)
	lookup.now = func() time.Time { return now }
	if !lookup.providerAllowed("tz") {
		t.Fatal("first provider use refused")
	}
	if lookup.providerAllowed("tz") {
		t.Fatal("provider interval not enforced")
	}
	now = now.Add(3 * time.Second)
	if !lookup.providerAllowed("tz") {
		t.Fatal("provider not allowed after interval")
	}
}

func TestM26_7DownloadRedirectGuard(t *testing.T) {
	t.Parallel()
	raw := m267V1Torrent("redirect-guard")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, srv.URL+"/torrent", http.StatusFound)
		case "/metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(raw)
		}
	}))
	t.Cleanup(srv.Close)

	got, err := FetchTorrentFileBytes(context.Background(), srv.Client(), srv.URL+"/start")
	if err != nil || string(got) != string(raw) {
		t.Fatalf("valid same-host redirect: %v", err)
	}
	if _, err := FetchTorrentFileBytes(context.Background(), srv.Client(), srv.URL+"/metadata"); err == nil {
		t.Fatal("redirect to a link-local metadata address was followed")
	}
}
