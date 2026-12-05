package config

import (
	"strings"
	"testing"
)

// TestM26DebridSourceSettingsDefaults pins the conservative defaults: owner
// contribution is off, no peers, two concurrency slots.
func TestM26DebridSourceSettingsDefaults(t *testing.T) {
	s := DefaultSettings()
	if s.DebridSource.OwnerClientEnabled {
		t.Fatal("owner client consent must default to false")
	}
	if s.DebridSource.OwnerMaxConcurrentFills != DefaultDebridSourceConcurrency {
		t.Fatalf("concurrency = %d, want %d", s.DebridSource.OwnerMaxConcurrentFills, DefaultDebridSourceConcurrency)
	}
	if len(s.DebridSource.RequesterPeers) != 0 {
		t.Fatalf("requester peers = %d, want 0", len(s.DebridSource.RequesterPeers))
	}
}

// TestM26DebridSourceNormalize bounds user input and drops unusable peers
// without failing startup.
func TestM26DebridSourceNormalize(t *testing.T) {
	longLabel := strings.Repeat("x", DebridSourcePeerLabelMax+20)
	s := DefaultSettings()
	s.DebridSource.OwnerMaxConcurrentFills = 99
	s.DebridSource.RequestTimeoutMS = 99_999_999
	s.DebridSource.RequesterPeers = []DebridSourcePeer{
		{ID: "a", Label: longLabel, PeerID: " 12D3KooWabc ", Multiaddr: " /ip4/203.0.113.7/tcp/4001/p2p/12D3KooWabc "},
		{ID: "b", PeerID: "12D3KooWabc"},            // duplicate peer id
		{ID: "c", PeerID: ""},                       // unusable
		{ID: "d", PeerID: strings.Repeat("z", 200)}, // too long
	}
	got := normalizeSettings(s)
	if got.DebridSource.OwnerMaxConcurrentFills != DebridSourceConcurrencyMax {
		t.Fatalf("concurrency = %d, want clamp %d", got.DebridSource.OwnerMaxConcurrentFills, DebridSourceConcurrencyMax)
	}
	if got.DebridSource.RequestTimeoutMS != DebridSourceRequestTimeoutMax {
		t.Fatalf("timeout = %d, want clamp %d", got.DebridSource.RequestTimeoutMS, DebridSourceRequestTimeoutMax)
	}
	if len(got.DebridSource.RequesterPeers) != 1 {
		t.Fatalf("peers = %d, want 1: %+v", len(got.DebridSource.RequesterPeers), got.DebridSource.RequesterPeers)
	}
	peer := got.DebridSource.RequesterPeers[0]
	if peer.PeerID != "12D3KooWabc" {
		t.Fatalf("peer id not trimmed: %q", peer.PeerID)
	}
	if peer.Multiaddr != "/ip4/203.0.113.7/tcp/4001/p2p/12D3KooWabc" {
		t.Fatalf("multiaddr not trimmed: %q", peer.Multiaddr)
	}
	if len([]rune(peer.Label)) > DebridSourcePeerLabelMax {
		t.Fatalf("label not truncated: %d runes", len([]rune(peer.Label)))
	}
}

// TestM26DebridSourceNormalizeCapsPeerList bounds the manual list size.
func TestM26DebridSourceNormalizeCapsPeerList(t *testing.T) {
	s := DefaultSettings()
	for i := 0; i < DebridSourceMaxPeers+5; i++ {
		s.DebridSource.RequesterPeers = append(s.DebridSource.RequesterPeers, DebridSourcePeer{
			ID:     "p",
			PeerID: "peer-" + strings.Repeat("a", i+1),
		})
	}
	got := normalizeSettings(s)
	if len(got.DebridSource.RequesterPeers) != DebridSourceMaxPeers {
		t.Fatalf("peers = %d, want cap %d", len(got.DebridSource.RequesterPeers), DebridSourceMaxPeers)
	}
}

// TestM26DebridSourceRedaction ensures peer addresses never reach shared logs.
func TestM26DebridSourceRedaction(t *testing.T) {
	s := DefaultSettings()
	s.DebridSource.RequesterPeers = []DebridSourcePeer{{
		ID:        "p1",
		Label:     "Living room",
		PeerID:    "12D3KooWsecretpeer",
		Multiaddr: "/ip4/203.0.113.7/tcp/4001/p2p/12D3KooWsecretpeer",
	}}
	red := s.RedactedForLog()
	peer := red.DebridSource.RequesterPeers[0]
	if strings.Contains(peer.PeerID, "secretpeer") || peer.PeerID != "[REDACTED]" {
		t.Fatalf("peer id not redacted: %q", peer.PeerID)
	}
	if strings.Contains(peer.Multiaddr, "203.0.113.7") || peer.Multiaddr != "[REDACTED]" {
		t.Fatalf("multiaddr not redacted: %q", peer.Multiaddr)
	}
}

// TestM26SourceServeProjection keeps the per-provider opt-in visible while the
// token stays write-only.
func TestM26SourceServeProjection(t *testing.T) {
	s := DefaultSettings()
	s.Debrid.Providers = []DebridProviderSettings{{
		ID: "rd", Kind: "realdebrid", Name: "RD", Enabled: true, Token: "supersecret-token", SourceServe: true,
	}}
	s = normalizeSettings(s)
	payload := SettingsBridgePayload(s)
	debrid, _ := payload["debrid"].(map[string]any)
	providers, _ := debrid["providers"].([]any)
	if len(providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(providers))
	}
	p, _ := providers[0].(map[string]any)
	if p["source_serve"] != true {
		t.Fatalf("source_serve must be projected, got %v", p["source_serve"])
	}
	if _, hasToken := p["token"]; hasToken {
		t.Fatal("raw token must never reach the bridge payload")
	}
	if p["token_set"] != true {
		t.Fatalf("token_set = %v, want true", p["token_set"])
	}
	src, _ := payload["debrid_source"].(map[string]any)
	if src == nil {
		t.Fatal("debrid_source missing from bridge payload")
	}
	if src["owner_client_enabled"] != false {
		t.Fatalf("owner_client_enabled = %v, want false", src["owner_client_enabled"])
	}
}
