package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func m26_2ValidPeerID(t *testing.T) string {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pid, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatalf("peer id: %v", err)
	}
	return pid.String()
}

// minimalTorrentBytes is a valid bencoded .torrent payload the client parser accepts.
func minimalTorrentBytes() []byte {
	return append([]byte("d4:infod6:lengthi12345e4:name8:test.mp36:pieces20:"),
		append([]byte(strings.Repeat("a", 20)), []byte("ee")...)...)
}

// minimalTorrentBytesWithHash returns the fixture and its real v1 info hash so
// M26.7 client-side verification can be exercised truthfully.
func minimalTorrentBytesWithHash(t *testing.T) ([]byte, string) {
	t.Helper()
	raw := minimalTorrentBytes()
	v1, _, err := resolvers.TorrentInfoHashes(raw)
	if err != nil || v1 == "" {
		t.Fatalf("fixture hashes: %q/%v", v1, err)
	}
	return raw, v1
}

func callM26_2Request(t *testing.T, router *Router, store *configStoreAlias, body map[string]any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp := router.handleDebridSourceRequest(context.Background(), store, raw)
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
		Code string         `json:"code"`
	}
	if err := json.Unmarshal(resp, &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, string(resp))
	}
	if !env.OK {
		t.Fatalf("request failed code=%s: %s", env.Code, string(resp))
	}
	return env.Data
}

// configStoreAlias keeps the test helper signature readable.
type configStoreAlias = config.SettingsStore

func TestM26_2RequestForwardsUserMetainfo(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	torrentPath := filepath.Join(t.TempDir(), "dead.torrent")
	payload, hash := minimalTorrentBytesWithHash(t)
	if err := os.WriteFile(torrentPath, payload, 0o600); err != nil {
		t.Fatalf("write torrent: %v", err)
	}
	data := callM26_2Request(t, router, store, map[string]any{
		"peer_id":       m26_2ValidPeerID(t),
		"info_hash":     hash,
		"file_index":    0,
		"metainfo_path": torrentPath,
	})
	req, _ := data["request"].(map[string]any)
	if req["has_metainfo"] != true {
		t.Fatalf("request DTO has_metainfo = %v", req["has_metainfo"])
	}
	if len(mock.requestReqs) != 1 {
		t.Fatalf("request RPC calls = %d", len(mock.requestReqs))
	}
	if string(mock.requestReqs[0].GetMetainfo()) != string(payload) {
		t.Fatalf("metainfo bytes were not forwarded")
	}
	serialized, _ := json.Marshal(data)
	if strings.Contains(string(serialized), torrentPath) {
		t.Fatalf("local metainfo path leaked into the DTO: %s", serialized)
	}
}

func TestM26_2RequestFetchesIndexerMetainfo(t *testing.T) {
	t.Parallel()
	payload, hash := minimalTorrentBytesWithHash(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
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
	if len(mock.requestReqs[0].GetMetainfo()) == 0 {
		t.Fatal("indexer download_url metainfo was not forwarded")
	}
}

func TestM26_2InvalidUserMetainfoRejected(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	raw, _ := json.Marshal(map[string]any{
		"peer_id":       m26_2ValidPeerID(t),
		"info_hash":     strings.Repeat("c", 40),
		"file_index":    0,
		"metainfo_path": filepath.Join(t.TempDir(), "missing.torrent"),
	})
	resp := router.handleDebridSourceRequest(context.Background(), store, raw)
	var env struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(resp, &env); err != nil || env.OK || env.Code != "invalid_metainfo" {
		t.Fatalf("invalid metainfo response = %s", string(resp))
	}
	if len(mock.requestReqs) != 0 {
		t.Fatal("invalid user metainfo must not reach the daemon")
	}
	// Oversized files are rejected before the RPC as well.
	big := filepath.Join(t.TempDir(), "big.torrent")
	if err := os.WriteFile(big, make([]byte, 2<<20+1), 0o600); err != nil {
		t.Fatalf("write big: %v", err)
	}
	raw, _ = json.Marshal(map[string]any{
		"peer_id":       m26_2ValidPeerID(t),
		"info_hash":     strings.Repeat("c", 40),
		"file_index":    0,
		"metainfo_path": big,
	})
	resp = router.handleDebridSourceRequest(context.Background(), store, raw)
	if err := json.Unmarshal(resp, &env); err != nil || env.OK {
		t.Fatalf("oversize metainfo response = %s", string(resp))
	}
}

func TestM26_2MetainfoDirSetting(t *testing.T) {
	t.Parallel()
	mgr, store, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	router := m26RouterFor(mgr, store)
	dir := filepath.Join(t.TempDir(), "metainfo")
	raw, _ := json.Marshal(map[string]any{"path": dir})
	resp := router.handleDebridSourceMetainfoDirSet(context.Background(), store, raw)
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(resp, &env); err != nil || !env.OK {
		t.Fatalf("set metainfo dir: %s", string(resp))
	}
	if got := store.Get().DebridSource.MetainfoDir; got != dir {
		t.Fatalf("stored metainfo dir = %q", got)
	}
	if got, _ := env.Data["metainfo_dir"].(string); got != dir {
		t.Fatalf("status metainfo_dir = %q", got)
	}
	// Relative paths are rejected.
	raw, _ = json.Marshal(map[string]any{"path": "relative/dir"})
	resp = router.handleDebridSourceMetainfoDirSet(context.Background(), store, raw)
	if err := json.Unmarshal(resp, &env); err != nil || env.OK {
		t.Fatalf("relative metainfo dir accepted: %s", string(resp))
	}
}
