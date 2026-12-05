package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM26_4DiscoveryStatusSetAndGrants(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		discoveredPeers: []*pbv1.DiscoveredSourcePeer{
			{PeerId: "12D3KooWdisc", UserId: "u-disc", Addresses: []string{"/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWdisc"},
				Scope: pbv1.DebridSourceAdScope_DEBRID_SOURCE_AD_SCOPE_GLOBAL, ExpiresAtMs: 1, Verified: true},
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	status := mgr.status(context.Background())
	if !status.DiscoveryEditable {
		t.Fatal("discovery not editable")
	}
	if len(status.DiscoveredPeers) != 1 || status.DiscoveredPeers[0].PeerID != "12D3KooWdisc" {
		t.Fatalf("discovered peers = %+v", status.DiscoveredPeers)
	}
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoverySet(context.Background(), []byte(`{"discover_global":true,"advertise_global":false}`))
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("discovery set = %s", string(raw))
	}
	if len(mock.discoverySetReqs) != 1 || !mock.discoverySetReqs[0].GetDiscoverGlobal() {
		t.Fatalf("set requests = %+v", mock.discoverySetReqs)
	}

	raw = router.handleDebridSourceGrantCreate(context.Background(), nil)
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK || env.Data["grant"] != "signed-grant" {
		t.Fatalf("grant create = %s", string(raw))
	}
	raw = router.handleDebridSourceGrantImport(context.Background(), []byte(`{"grant":"signed-grant"}`))
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("grant import = %s", string(raw))
	}
	// Empty grant rejected before the daemon call.
	raw = router.handleDebridSourceGrantImport(context.Background(), []byte(`{"grant":"  "}`))
	var failed struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(raw, &failed); err != nil || failed.OK || failed.Code != "invalid_argument" {
		t.Fatalf("empty grant = %s", string(raw))
	}
}

func TestM26_4DiscoveredPeerTrustUsesManualList(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	body, _ := json.Marshal(map[string]any{
		"label": "Discovered", "peer_id": "12D3KooWdisc",
		"multiaddr": "/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWdisc",
	})
	raw := router.handleDebridSourcePeerSave(context.Background(), store, body)
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("trust save = %s", string(raw))
	}
	peers := store.Get().DebridSource.RequesterPeers
	if len(peers) != 1 || peers[0].PeerID != "12D3KooWdisc" {
		t.Fatalf("peers = %+v", peers)
	}
}
