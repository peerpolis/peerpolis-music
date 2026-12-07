package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type m26SourceMockServer struct {
	pbv1.UnimplementedDaemonServiceServer
	mu sync.Mutex

	version string

	info        *pbv1.GetDebridSourceInfoResponse
	status      *pbv1.GetDebridSourceStatusResponse
	requestID   string
	requestEr   error
	requestReqs []*pbv1.RequestDebridSourceRequest

	inspectResp *pbv1.InspectExternalTorrentResponse
	openResp    *pbv1.OpenDebridPublicStreamResponse

	cancelResp *pbv1.CancelDebridSourceResponse
	cancelErr  error
	cancelReqs []*pbv1.CancelDebridSourceRequest
	listResp   *pbv1.ListDebridSourceRequestsResponse
	listErr    error
	listReqs   []*pbv1.ListDebridSourceRequestsRequest

	configEnabled bool
	configResp    *pbv1.DebridSourceConfig
	configErr     error
	setConfigResp *pbv1.SetDebridSourceConfigResponse
	setConfigErr  error
	setConfigReqs []*pbv1.SetDebridSourceConfigRequest

	discoveryEnabled bool
	discoveryCfg     *pbv1.GetDebridSourceDiscoveryConfigResponse
	discoveredPeers  []*pbv1.DiscoveredSourcePeer
	discoverySetReqs []*pbv1.SetDebridSourceDiscoveryConfigRequest
	// UI M26.6.1 Core M18.4.2 channel fixtures: Get reports discoveryChannels;
	// Set swaps to discoveryChannelsAfterSet when provided so a save test can
	// observe the post-apply runtime state.
	discoveryChannels         []*pbv1.DebridSourceGroupChannel
	discoveryChannelsAfterSet []*pbv1.DebridSourceGroupChannel
	grantResp                 *pbv1.CreateSourcePeerGrantResponse
	importResp                *pbv1.ImportSourcePeerGrantResponse

	// UI M26.6 joined-group projection fixture and call counter.
	groups         []*pbv1.GroupSummary
	listGroupsHits int
	listGroupsErr  error

	reports  []*pbv1.ReportDebridSourceFillRequest
	closes   []*pbv1.CloseTransferRequest
	openReqs []*pbv1.OpenDebridPublicStreamRequest
	infoHits int
}

func (m *m26SourceMockServer) reportedVersion() string {
	if m.version != "" {
		return m.version
	}
	return "0.18.0"
}

func (m *m26SourceMockServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: m.reportedVersion()}, nil
}

func (m *m26SourceMockServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: m.reportedVersion(), UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m26SourceMockServer) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inspectResp == nil {
		return nil, status.Error(codes.InvalidArgument, "magnet_uri or info_hash is required")
	}
	return m.inspectResp, nil
}

func (m *m26SourceMockServer) GetTransferStatus(context.Context, *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error) {
	return &pbv1.GetTransferStatusResponse{}, nil
}

func (m *m26SourceMockServer) OpenDebridPublicStream(_ context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openReqs = append(m.openReqs, req)
	if m.openResp == nil {
		return nil, status.Error(codes.InvalidArgument, "https_url is required")
	}
	return m.openResp, nil
}

func (m *m26SourceMockServer) ListGlobalShareMounts(context.Context, *pbv1.ListGlobalShareMountsRequest) (*pbv1.ListGlobalShareMountsResponse, error) {
	return &pbv1.ListGlobalShareMountsResponse{}, nil
}

func (m *m26SourceMockServer) GetStorageConfig(context.Context, *pbv1.GetStorageConfigRequest) (*pbv1.GetStorageConfigResponse, error) {
	return &pbv1.GetStorageConfigResponse{StoreUuid: "store", ConfigPath: "/etc/peerpolis/config.toml"}, nil
}

func (m *m26SourceMockServer) GetDebridSourceInfo(context.Context, *pbv1.GetDebridSourceInfoRequest) (*pbv1.GetDebridSourceInfoResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.infoHits++
	if m.info == nil {
		return &pbv1.GetDebridSourceInfoResponse{Enabled: true, Policy: "open", BudgetBytesToday: 100, MaxFillsToday: 10}, nil
	}
	return m.info, nil
}

func (m *m26SourceMockServer) RequestDebridSource(_ context.Context, req *pbv1.RequestDebridSourceRequest) (*pbv1.RequestDebridSourceResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requestReqs = append(m.requestReqs, req)
	if m.requestEr != nil {
		return nil, m.requestEr
	}
	id := m.requestID
	if id == "" {
		id = "sr_test_1"
	}
	return &pbv1.RequestDebridSourceResponse{RequestId: id, State: pbv1.DebridSourceState_DEBRID_SOURCE_STATE_QUEUED}, nil
}

func (m *m26SourceMockServer) GetDebridSourceConfig(context.Context, *pbv1.GetDebridSourceConfigRequest) (*pbv1.GetDebridSourceConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.configEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	if m.configErr != nil {
		return nil, m.configErr
	}
	cfg := m.configResp
	if cfg == nil {
		cfg = &pbv1.DebridSourceConfig{
			Enabled: true, Policy: "open", MaxFileBytes: 1 << 30, MaxConcurrentFills: 2,
			QueueSize: 8, RequestsPerMinute: 3, MaxRequestsPerDay: 40, DailyBudgetBytes: 1 << 31,
			DailyMaxFills: 10, RetentionSeconds: 3600, MaxCacheBytes: 1 << 30,
			FillTimeoutSeconds: 600, VerificationGraceSeconds: 300,
			HistoryRetentionSeconds: 604800, HistoryMaxEntries: 2000,
		}
	}
	return &pbv1.GetDebridSourceConfigResponse{Config: cfg, ConfigPath: "/etc/peerpolis/config.toml"}, nil
}

func (m *m26SourceMockServer) SetDebridSourceConfig(_ context.Context, req *pbv1.SetDebridSourceConfigRequest) (*pbv1.SetDebridSourceConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setConfigReqs = append(m.setConfigReqs, req)
	if m.setConfigErr != nil {
		return nil, m.setConfigErr
	}
	if m.setConfigResp != nil {
		return m.setConfigResp, nil
	}
	return &pbv1.SetDebridSourceConfigResponse{
		Config: req.GetConfig(), RestartRequired: true,
		Warnings: []string{"restart peerpolisd to apply"},
	}, nil
}

func (m *m26SourceMockServer) GetDebridSourceDiscoveryConfig(context.Context, *pbv1.GetDebridSourceDiscoveryConfigRequest) (*pbv1.GetDebridSourceDiscoveryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.discoveryEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	base := m.discoveryCfg
	if base == nil {
		base = &pbv1.GetDebridSourceDiscoveryConfigResponse{Warnings: []string{"global discovery is opt-in"}}
	}
	channels := append([]*pbv1.DebridSourceGroupChannel{}, m.discoveryChannels...)
	if len(m.discoveryChannels) == 0 {
		channels = append(channels, base.GetGroupChannels()...)
	}
	return &pbv1.GetDebridSourceDiscoveryConfigResponse{
		DiscoverGlobal:  base.GetDiscoverGlobal(),
		AdvertiseGlobal: base.GetAdvertiseGlobal(),
		DiscoveryGroups: append([]string(nil), base.GetDiscoveryGroups()...),
		AdvertiseGroups: append([]string(nil), base.GetAdvertiseGroups()...),
		Warnings:        append([]string(nil), base.GetWarnings()...),
		GroupChannels:   channels,
	}, nil
}

func (m *m26SourceMockServer) SetDebridSourceDiscoveryConfig(_ context.Context, req *pbv1.SetDebridSourceDiscoveryConfigRequest) (*pbv1.SetDebridSourceDiscoveryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.discoveryEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	m.discoverySetReqs = append(m.discoverySetReqs, req)
	if m.discoveryChannelsAfterSet != nil {
		m.discoveryChannels = m.discoveryChannelsAfterSet
	}
	return &pbv1.SetDebridSourceDiscoveryConfigResponse{
		DiscoverGlobal: req.GetDiscoverGlobal(), AdvertiseGlobal: req.GetAdvertiseGlobal(),
		DiscoveryGroups: append([]string(nil), req.GetDiscoveryGroups()...),
		AdvertiseGroups: append([]string(nil), req.GetAdvertiseGroups()...),
		GroupChannels:   append([]*pbv1.DebridSourceGroupChannel{}, m.discoveryChannels...),
		Warnings:        []string{"warning"},
	}, nil
}

func (m *m26SourceMockServer) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listGroupsHits++
	if m.listGroupsErr != nil {
		return nil, m.listGroupsErr
	}
	return &pbv1.ListGroupsResponse{Groups: m.groups}, nil
}

func (m *m26SourceMockServer) ListDiscoveredSourcePeers(context.Context, *pbv1.ListDiscoveredSourcePeersRequest) (*pbv1.ListDiscoveredSourcePeersResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.discoveryEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return &pbv1.ListDiscoveredSourcePeersResponse{Peers: m.discoveredPeers}, nil
}

func (m *m26SourceMockServer) CreateSourcePeerGrant(context.Context, *pbv1.CreateSourcePeerGrantRequest) (*pbv1.CreateSourcePeerGrantResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.discoveryEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	if m.grantResp != nil {
		return m.grantResp, nil
	}
	return &pbv1.CreateSourcePeerGrantResponse{Grant: "signed-grant", ExpiresAtMs: 1}, nil
}

func (m *m26SourceMockServer) ImportSourcePeerGrant(context.Context, *pbv1.ImportSourcePeerGrantRequest) (*pbv1.ImportSourcePeerGrantResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.discoveryEnabled {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	if m.importResp != nil {
		return m.importResp, nil
	}
	return &pbv1.ImportSourcePeerGrantResponse{Peer: &pbv1.DiscoveredSourcePeer{PeerId: "12D3KooWgrant", Verified: true}}, nil
}

func (m *m26SourceMockServer) CancelDebridSource(_ context.Context, req *pbv1.CancelDebridSourceRequest) (*pbv1.CancelDebridSourceResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelReqs = append(m.cancelReqs, req)
	if m.cancelErr != nil {
		return nil, m.cancelErr
	}
	if m.cancelResp != nil {
		return m.cancelResp, nil
	}
	return &pbv1.CancelDebridSourceResponse{}, nil
}

func (m *m26SourceMockServer) ListDebridSourceRequests(_ context.Context, req *pbv1.ListDebridSourceRequestsRequest) (*pbv1.ListDebridSourceRequestsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listReqs = append(m.listReqs, req)
	if m.listErr != nil {
		return nil, m.listErr
	}
	if m.listResp != nil {
		return m.listResp, nil
	}
	return &pbv1.ListDebridSourceRequestsResponse{}, nil
}

func (m *m26SourceMockServer) GetDebridSourceStatus(context.Context, *pbv1.GetDebridSourceStatusRequest) (*pbv1.GetDebridSourceStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status == nil {
		return nil, status.Error(codes.NotFound, "debrid source request not found")
	}
	return m.status, nil
}

func (m *m26SourceMockServer) ReportDebridSourceFill(_ context.Context, req *pbv1.ReportDebridSourceFillRequest) (*pbv1.ReportDebridSourceFillResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reports = append(m.reports, req)
	return &pbv1.ReportDebridSourceFillResponse{}, nil
}

func (m *m26SourceMockServer) CloseTransfer(_ context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closes = append(m.closes, req)
	return &pbv1.CloseTransferResponse{}, nil
}

func startM26SourceMock(t *testing.T, mock *m26SourceMockServer) *daemon.Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)

	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:         lis.Addr().String(),
		InitialBackoff:   20 * time.Millisecond,
		DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			return client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("client never connected/probed")
	return nil
}

func newM26SourceTestManager(t *testing.T, mock *m26SourceMockServer) (*debridSourceManager, *config.SettingsStore, *[]map[string]any) {
	t.Helper()
	store, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("settings store: %v", err)
	}
	client := startM26SourceMock(t, mock)
	var eventsMu sync.Mutex
	events := make([]map[string]any, 0, 8)
	mgr := newDebridSourceManager(client, store, nil, func(eventType string, payload any) {
		if payloadMap, ok := payload.(map[string]any); ok {
			eventsMu.Lock()
			events = append(events, map[string]any{"type": eventType, "payload": payloadMap})
			eventsMu.Unlock()
		}
	})
	return mgr, store, &events
}

func m26RouterFor(mgr *debridSourceManager, store *config.SettingsStore) *Router {
	return &Router{debridSource: mgr, settingsStore: store}
}

// TestM26SourceStatusDefaults covers the conservative defaults and capability
// projection before any consent is given.
func TestM26SourceStatusDefaults(t *testing.T) {
	t.Parallel()
	mgr, store, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	status := mgr.status(context.Background())
	if !status.Supported || !status.Probed || !status.DaemonConnected {
		t.Fatalf("status = %+v", status)
	}
	if status.OwnerClientEnabled {
		t.Fatal("owner consent must default off")
	}
	if status.MaxConcurrentFills != config.DefaultDebridSourceConcurrency {
		t.Fatalf("max concurrency = %d", status.MaxConcurrentFills)
	}
	if len(status.Peers) != 0 || len(status.Requests) != 0 || len(status.Activity) != 0 {
		t.Fatalf("unexpected defaults: %+v", status)
	}
	if status.ConfigPath != "/etc/peerpolis/config.toml" {
		t.Fatalf("config path = %q", status.ConfigPath)
	}
	_ = store
}

// TestM26SourcePrivacyValidation covers peer ID and multiaddr validation.
func TestM26SourcePrivacyValidation(t *testing.T) {
	t.Parallel()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	pid, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatalf("peer id: %v", err)
	}
	valid := pid.String()

	if id, _, err := validateSourcePeerAddress(valid, ""); err != nil || id != valid {
		t.Fatalf("valid peer rejected: %q %v", id, err)
	}
	if _, _, err := validateSourcePeerAddress("not-a-peer", ""); err == nil {
		t.Fatal("invalid peer ID accepted")
	}
	publicMa := "/ip4/203.0.113.7/tcp/4001/p2p/" + valid
	if _, _, err := validateSourcePeerAddress(valid, publicMa); err != nil {
		t.Fatalf("public multiaddr rejected: %v", err)
	}
	privateMa := "/ip4/192.168.1.5/tcp/4001/p2p/" + valid
	if _, _, err := validateSourcePeerAddress(valid, privateMa); err == nil {
		t.Fatal("private multiaddr accepted")
	}
	loopbackMa := "/ip4/127.0.0.1/tcp/4001/p2p/" + valid
	if _, _, err := validateSourcePeerAddress(valid, loopbackMa); err == nil {
		t.Fatal("loopback multiaddr accepted")
	}
	if _, _, err := validateSourcePeerAddress(valid, "/ip4/203.0.113.7/tcp/4001"); err == nil {
		t.Fatal("multiaddr without /p2p accepted")
	}
}

// TestM26SourceRequestFlow submits a request, polls it to VERIFIED and builds a
// play candidate with x.pe hints and no secret.
func TestM26SourceRequestFlow(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		status: &pbv1.GetDebridSourceStatusResponse{
			RequestId:     "sr_test_1",
			State:         pbv1.DebridSourceState_DEBRID_SOURCE_STATE_VERIFIED,
			VerifiedBytes: 2222,
			SwarmHints:    []string{"203.0.113.9:51413", "127.0.0.1:1"},
			UpdatedAtMs:   time.Now().UnixMilli(),
		},
	}
	mgr, store, events := newM26SourceTestManager(t, mock)
	r := m26RouterFor(mgr, store)
	priv, _, _ := crypto.GenerateEd25519Key(rand.Reader)
	pid, _ := peer.IDFromPrivateKey(priv)

	body, _ := json.Marshal(map[string]any{
		"peer_id":       pid.String(),
		"info_hash":     strings.Repeat("a", 40),
		"file_index":    2,
		"expected_size": 2222,
		"candidate":     map[string]any{"info_hash": strings.Repeat("a", 40), "trackers": []string{"udp://tracker.example:80"}},
		"track":         map[string]any{"title": "Song", "artist_name": "Artist"},
	})
	raw := r.handleDebridSourceRequest(context.Background(), store, body)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("request failed: %s", string(raw))
	}
	mgr.mu.Lock()
	req := mgr.requests["sr_test_1"]
	mgr.mu.Unlock()
	if req == nil || req.State != "QUEUED" {
		t.Fatalf("request not stored: %+v", req)
	}

	// Poll once with the verified status.
	snapshot := *req
	mock.mu.Lock()
	mock.status.RequestId = "sr_test_1"
	mock.mu.Unlock()
	mgr.pollRequest(context.Background(), &snapshot)
	mgr.mu.Lock()
	req = mgr.requests["sr_test_1"]
	mgr.mu.Unlock()
	if req.State != "VERIFIED" || req.VerifiedBytes != 2222 {
		t.Fatalf("request state = %+v", req)
	}
	dto := mgr.requestDTO(req)
	play := dto.PlayCandidate
	if play == nil {
		t.Fatal("play candidate missing for verified request")
	}
	magnet, _ := play["magnet_uri"].(string)
	if !strings.Contains(magnet, "urn:btih:"+strings.Repeat("a", 40)) {
		t.Fatalf("magnet = %q", magnet)
	}
	if !strings.Contains(magnet, "x.pe=203.0.113.9%3A51413") {
		t.Fatalf("public hint missing from magnet: %q", magnet)
	}
	if strings.Contains(magnet, "127.0.0.1") {
		t.Fatalf("loopback hint not filtered: %q", magnet)
	}
	rawCandidate, _ := json.Marshal(play)
	for _, forbidden := range []string{"https://", "http://", "authorization", "token"} {
		if strings.Contains(strings.ToLower(string(rawCandidate)), forbidden) {
			t.Fatalf("play candidate leaks %q: %s", forbidden, rawCandidate)
		}
	}
	if len(*events) == 0 {
		t.Fatal("no source event emitted")
	}
}

// TestM26SourceVerifiedNeverDowngraded proves a late FAILED status cannot
// overwrite VERIFIED (Core M18 has no post-verified heartbeat).
func TestM26SourceVerifiedNeverDowngraded(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	_ = store
	now := time.Now().UTC()
	mgr.mu.Lock()
	mgr.requests["sr-1"] = &debridSourceRequest{
		RequestID: "sr-1", InfoHash: strings.Repeat("a", 40), FileIndex: 2,
		State: "VERIFIED", CreatedAt: now, UpdatedAt: now,
	}
	mgr.requestIDs = []string{"sr-1"}
	mgr.mu.Unlock()
	mgr.applyStatus("sr-1", pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED, 0, nil, "TIMEOUT", true, "")
	mgr.mu.Lock()
	state := mgr.requests["sr-1"].State
	mgr.mu.Unlock()
	if state != "VERIFIED" {
		t.Fatalf("state = %q, want VERIFIED", state)
	}
}

// TestM26SourceRequestErrorMapping pins submission error copy.
func TestM26SourceRequestErrorMapping(t *testing.T) {
	t.Parallel()
	code, copyText := debridSourceRequestError(status.Error(codes.PermissionDenied, "request debrid source: POLICY_DENIED"))
	if code != "policy_denied" || !strings.Contains(copyText, "allowlist") {
		t.Fatalf("policy mapping = %q %q", code, copyText)
	}
	code, copyText = debridSourceRequestError(status.Error(codes.Internal, "source: dial peer: no route"))
	if code != "source_unreachable" || strings.Contains(copyText, "dial") {
		t.Fatalf("internal mapping = %q %q", code, copyText)
	}
	code, _ = debridSourceRequestError(status.Error(codes.ResourceExhausted, "request debrid source: BUDGET_EXHAUSTED"))
	if code != "budget_exhausted" {
		t.Fatalf("budget mapping = %q", code)
	}
}

// TestM26SourceRevocationClosesTransfers proves revocation closes handed-off
// transfers and cancels pending fills.
func TestM26SourceRevocationClosesTransfers(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	r := m26RouterFor(mgr, store)
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.DebridSource.OwnerClientEnabled = true
		return nil
	}); err != nil {
		t.Fatalf("mutate: %v", err)
	}
	cancelled := false
	mgr.mu.Lock()
	mgr.fillCancels["sr-2"] = func() { cancelled = true }
	mgr.fillXfers["sr-2"] = "debrid:abc:0"
	mgr.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"enabled": false})
	raw := r.handleDebridSourceConsentSet(context.Background(), store, body)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("consent off failed: %s", string(raw))
	}
	if !cancelled {
		t.Fatal("pending fill context was not cancelled")
	}
	mock.mu.Lock()
	closes := append([]*pbv1.CloseTransferRequest(nil), mock.closes...)
	mock.mu.Unlock()
	if len(closes) != 1 || closes[0].GetTransferId() != "debrid:abc:0" {
		t.Fatalf("close requests = %+v", closes)
	}
	if store.Get().DebridSource.OwnerClientEnabled {
		t.Fatal("consent did not persist off")
	}
}

// TestM26SourceActivityRetention bounds the owner activity ring and drops
// identifiers per the privacy rules.
func TestM26SourceActivityRetention(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{}
	mgr, _, _ := newM26SourceTestManager(t, mock)
	now := time.Now().UTC()
	mgr.now = func() time.Time { return now }
	for i := 0; i < 60; i++ {
		mgr.mu.Lock()
		mgr.activity = append([]*debridSourceActivity{{
			RequestID: "r", InfoHash: "h", State: "handed_off",
			RequesterUserID: "u", RequesterPeerID: "p", At: now.Add(-time.Duration(i) * time.Minute),
			Completed: true,
		}}, mgr.activity...)
		if len(mgr.activity) > sourceActivityMax {
			mgr.activity = mgr.activity[:sourceActivityMax]
		}
		mgr.mu.Unlock()
	}
	dto := mgr.activityDTO()
	if len(dto) > sourceActivityMax {
		t.Fatalf("activity = %d, want <= %d", len(dto), sourceActivityMax)
	}
	if dto[0].RequesterPeerID != "" {
		t.Fatal("terminal peer ID must be dropped")
	}
	if len(dto) >= sourceCompletedUserIDs && dto[sourceCompletedUserIDs].RequesterUserID != "" {
		t.Fatal("user ID retention beyond the completed window must be empty")
	}
}

// TestM26SourceBudgetWarning covers the 80% warning threshold.
func TestM26SourceBudgetWarning(t *testing.T) {
	t.Parallel()
	if !budgetNearLimit(&pbv1.GetDebridSourceInfoResponse{BytesFetchedToday: 80, BudgetBytesToday: 100}) {
		t.Fatal("80% bytes must warn")
	}
	if !budgetNearLimit(&pbv1.GetDebridSourceInfoResponse{FillsToday: 8, MaxFillsToday: 10}) {
		t.Fatal("80% fills must warn")
	}
	if budgetNearLimit(&pbv1.GetDebridSourceInfoResponse{BytesFetchedToday: 10, BudgetBytesToday: 100}) {
		t.Fatal("10% must not warn")
	}
}

// TestM26SourcePeersPersistence covers list add/remove through the router.
func TestM26SourcePeersPersistence(t *testing.T) {
	t.Parallel()
	mgr, store, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	r := m26RouterFor(mgr, store)
	priv, _, _ := crypto.GenerateEd25519Key(rand.Reader)
	pid, _ := peer.IDFromPrivateKey(priv)
	body, _ := json.Marshal(map[string]any{"label": "Box", "peer_id": pid.String()})
	raw := r.handleDebridSourcePeerSave(context.Background(), store, body)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("peer save failed: %s", string(raw))
	}
	peers := store.Get().DebridSource.RequesterPeers
	if len(peers) != 1 || peers[0].PeerID != pid.String() {
		t.Fatalf("peers = %+v", peers)
	}
	body, _ = json.Marshal(map[string]any{"id": peers[0].ID})
	raw = r.handleDebridSourcePeerRemove(context.Background(), store, body)
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("peer remove failed: %s", string(raw))
	}
	if len(store.Get().DebridSource.RequesterPeers) != 0 {
		t.Fatal("peer not removed")
	}
}

// TestM26SourceRequestRejectsV2Only ensures the requester action stays honest
// for v2-only candidates.
func TestM26SourceRequestRejectsV2Only(t *testing.T) {
	t.Parallel()
	mgr, store, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	r := m26RouterFor(mgr, store)
	body, _ := json.Marshal(map[string]any{
		"peer_id": "12D3KooWnotreal", "info_hash": strings.Repeat("b", 64), "file_index": 0,
	})
	raw := r.handleDebridSourceRequest(context.Background(), store, body)
	if !strings.Contains(string(raw), "v2_only_unsupported") {
		t.Fatalf("v2-only request not rejected: %s", string(raw))
	}
	_ = errors.New
}

// TestM26ProviderEditPreservesSourceServe ensures editing a provider token/name
// does not silently revoke the per-account source opt-in.
func TestM26ProviderEditPreservesSourceServe(t *testing.T) {
	t.Parallel()
	store, err := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	if _, err := store.Mutate(func(s *config.Settings) error {
		s.Debrid.Providers = []config.DebridProviderSettings{{
			ID: "rd_main", Kind: "realdebrid", Name: "RD", Enabled: true,
			Token: "token-12345678", SourceServe: true, PriorityOrder: 10,
		}}
		return nil
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	r := &Router{settingsStore: store, logger: nil}
	body, _ := json.Marshal(map[string]any{
		"id": "rd_main", "kind": "realdebrid", "name": "RD renamed", "enabled": true,
	})
	raw := r.handleDebridProvidersSave(context.Background(), store, nil, body)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("save failed: %s", string(raw))
	}
	providers := store.Get().Debrid.Providers
	if len(providers) != 1 || !providers[0].SourceServe || providers[0].Name != "RD renamed" {
		t.Fatalf("providers = %+v", providers)
	}
}
