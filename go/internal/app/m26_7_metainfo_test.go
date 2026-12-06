package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type m267AppProvider struct {
	mu     sync.Mutex
	calls  int
	result resolvers.InfoHashSearchResult
	err    error
}

func (p *m267AppProvider) ID() string    { return "tz-fixture" }
func (p *m267AppProvider) Kind() string  { return resolvers.ProviderKindTorznab }
func (p *m267AppProvider) Name() string  { return "Fixture" }
func (p *m267AppProvider) Priority() int { return 0 }
func (p *m267AppProvider) Resolve(context.Context, metadata.TrackMeta, resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return nil, nil
}
func (p *m267AppProvider) SearchInfoHash(context.Context, string, string) (resolvers.InfoHashSearchResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	return p.result, p.err
}
func (p *m267AppProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type m267AppLoader struct{ providers []resolvers.ExternalResolver }

func (l *m267AppLoader) LoadExternalResolvers(context.Context) ([]resolvers.ExternalResolver, error) {
	return l.providers, nil
}

func m267AppTORRENT(t *testing.T) ([]byte, string) {
	t.Helper()
	return minimalTorrentBytesWithHash(t)
}

// m267OtherTorrentBytes is a valid torrent with a different info hash.
func m267OtherTorrentBytes() []byte {
	return append([]byte("d4:infod6:lengthi54321e4:name9:other.mp36:pieces20:"),
		append([]byte(strings.Repeat("b", 20)), []byte("ee")...)...)
}

func m267TorrentHTTPServer(t *testing.T, raw []byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func m267AttachLookup(t *testing.T, router *Router, provider *m267AppProvider) *resolvers.MetaInfoLookup {
	t.Helper()
	cache := resolvers.NewMetaInfoCache(t.TempDir())
	lookup := resolvers.NewMetaInfoLookup(cache, &m267AppLoader{providers: []resolvers.ExternalResolver{provider}}, nil)
	router.metainfoCache = cache
	router.metainfoLookup = lookup
	return lookup
}

func m267RequestErrorCode(t *testing.T, router *Router, store *config.SettingsStore, body map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp := router.handleDebridSourceRequest(context.Background(), store, raw)
	var env struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(resp, &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, string(resp))
	}
	if env.OK {
		return ""
	}
	return env.Code
}

func TestM26_7RequestIndexerLookupAttachesMetainfo(t *testing.T) {
	t.Parallel()
	raw, hash := m267AppTORRENT(t)
	srv := m267TorrentHTTPServer(t, raw)
	provider := &m267AppProvider{result: resolvers.InfoHashSearchResult{
		Candidates: []resolvers.InfoHashCandidate{{DownloadURL: srv.URL + "/dl/1"}}, Queries: 1,
	}}
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	m267AttachLookup(t, router, provider)

	callM26_2Request(t, router, store, map[string]any{
		"peer_id":    m26_2ValidPeerID(t),
		"info_hash":  hash,
		"file_index": 0,
		"candidate": map[string]any{
			"provider_kind": resolvers.ProviderKindTorznab,
			"provider_id":   "tz-fixture",
			"release_title": "Fixture Release",
		},
	})
	if len(mock.requestReqs) != 1 {
		t.Fatalf("request RPC calls = %d", len(mock.requestReqs))
	}
	if string(mock.requestReqs[0].GetMetainfo()) != string(raw) {
		t.Fatal("verified indexer metainfo was not forwarded")
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d", provider.callCount())
	}
}

func TestM26_7RequestRejectsMismatchedUserTorrent(t *testing.T) {
	t.Parallel()
	_, hash := m267AppTORRENT(t)
	other := m267OtherTorrentBytes()
	otherPath := filepath.Join(t.TempDir(), "wrong.torrent")
	if err := os.WriteFile(otherPath, other, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	code := m267RequestErrorCode(t, router, store, map[string]any{
		"peer_id":       m26_2ValidPeerID(t),
		"info_hash":     hash,
		"file_index":    0,
		"metainfo_path": otherPath,
	})
	if code != "invalid_metainfo" {
		t.Fatalf("code = %q", code)
	}
	if len(mock.requestReqs) != 0 {
		t.Fatal("mismatched user torrent reached the daemon")
	}
}

func TestM26_7RequestDiscardsMismatchedDownloadURL(t *testing.T) {
	t.Parallel()
	_, hash := m267AppTORRENT(t)
	other := m267OtherTorrentBytes()
	srv := m267TorrentHTTPServer(t, other)
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	callM26_2Request(t, router, store, map[string]any{
		"peer_id":    m26_2ValidPeerID(t),
		"info_hash":  hash,
		"file_index": 0,
		"candidate":  map[string]any{"download_url": srv.URL},
	})
	if len(mock.requestReqs) != 1 {
		t.Fatalf("request RPC calls = %d", len(mock.requestReqs))
	}
	if len(mock.requestReqs[0].GetMetainfo()) != 0 {
		t.Fatal("mismatched download_url bytes were forwarded")
	}
}

func TestM26_7RequestUsesMetadataFolder(t *testing.T) {
	t.Parallel()
	raw, hash := m267AppTORRENT(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hash+".torrent"), raw, 0o600); err != nil {
		t.Fatalf("write folder: %v", err)
	}
	provider := &m267AppProvider{}
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	m267AttachLookup(t, router, provider)
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.DebridSource.MetainfoDir = dir
		return nil
	}); err != nil {
		t.Fatalf("settings: %v", err)
	}
	callM26_2Request(t, router, store, map[string]any{
		"peer_id":    m26_2ValidPeerID(t),
		"info_hash":  hash,
		"file_index": 0,
	})
	if len(mock.requestReqs) != 1 || string(mock.requestReqs[0].GetMetainfo()) != string(raw) {
		t.Fatal("requester metadata folder was not used")
	}
	if provider.callCount() != 0 {
		t.Fatal("folder hit reached the indexer")
	}
}

func TestM26_7RequestOfflineSkipsIndexers(t *testing.T) {
	t.Parallel()
	_, hash := m267AppTORRENT(t)
	provider := &m267AppProvider{}
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	m267AttachLookup(t, router, provider)
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.Network.OfflineModeForced = true
		return nil
	}); err != nil {
		t.Fatalf("settings: %v", err)
	}
	callM26_2Request(t, router, store, map[string]any{
		"peer_id":    m26_2ValidPeerID(t),
		"info_hash":  hash,
		"file_index": 0,
	})
	if len(mock.requestReqs) != 1 {
		t.Fatalf("request RPC calls = %d", len(mock.requestReqs))
	}
	if provider.callCount() != 0 {
		t.Fatal("offline request reached an indexer")
	}
}

func TestM26_7IndexerLookupSettingDefaultAndCommand(t *testing.T) {
	t.Parallel()
	if !config.DefaultSettings().DebridSource.IndexerMetainfoLookup {
		t.Fatal("indexer metainfo lookup must default on")
	}
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	raw, _ := json.Marshal(map[string]any{"enabled": false})
	resp := router.handleDebridSourceIndexerLookupSet(context.Background(), store, raw)
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(resp, &env); err != nil || !env.OK {
		t.Fatalf("command failed: %s (%v)", string(resp), err)
	}
	if store.Get().DebridSource.IndexerMetainfoLookup {
		t.Fatal("setting was not persisted")
	}
	if env.Data["indexer_lookup_enabled"] != false {
		t.Fatalf("status projection = %v", env.Data["indexer_lookup_enabled"])
	}
	bad, _ := json.Marshal(map[string]any{"enabled": "yes"})
	badResp := router.handleDebridSourceIndexerLookupSet(context.Background(), store, bad)
	var badEnv struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	_ = json.Unmarshal(badResp, &badEnv)
	if badEnv.OK || badEnv.Code != "invalid_argument" {
		t.Fatalf("invalid body response = %s", string(badResp))
	}
}
