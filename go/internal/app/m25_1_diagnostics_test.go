package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// mockM251Daemon serves the landed Core M16.1 contract. It records every
// reachability call, its request and its context deadline so the app tests can
// pin the client-side dispatch contract.
type mockM251Daemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu                sync.Mutex
	diagnostics       *pbv1.GetDiagnosticsResponse
	diagErr           error
	reachResult       *pbv1.PortReachabilityTestResult
	reachErr          error
	reachCalls        int
	lastReachReq      *pbv1.RunPortReachabilityTestRequest
	lastReachDeadline time.Time
	blockReach        bool
}

func (m *mockM251Daemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.27.0",
		UserId:            "user-m251",
		NodePeerId:        "12D3KooWM251Node",
		DeviceName:        "m251-box",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockM251Daemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockM251Daemon) GetDiagnostics(_ context.Context, req *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	m.mu.Lock()
	diagErr := m.diagErr
	var base *pbv1.GetDiagnosticsResponse
	if m.diagnostics != nil {
		base = proto.Clone(m.diagnostics).(*pbv1.GetDiagnosticsResponse)
	}
	m.mu.Unlock()
	if diagErr != nil {
		return nil, diagErr
	}
	if base == nil {
		base = &pbv1.GetDiagnosticsResponse{}
	}
	// Echo the requested effective limits so the Core M17 capability probe takes
	// the capability-first path instead of the version fallback.
	if req.GetConnectionsLimit() > 0 {
		base.ConnectionsLimit = req.GetConnectionsLimit()
	}
	if req.GetTrackersLimit() > 0 {
		base.TrackersLimit = req.GetTrackersLimit()
	}
	return base, nil
}

func (m *mockM251Daemon) RunPortReachabilityTest(ctx context.Context, req *pbv1.RunPortReachabilityTestRequest) (*pbv1.RunPortReachabilityTestResponse, error) {
	m.mu.Lock()
	m.reachCalls++
	m.lastReachReq = proto.Clone(req).(*pbv1.RunPortReachabilityTestRequest)
	if deadline, ok := ctx.Deadline(); ok {
		m.lastReachDeadline = deadline
	}
	result := m.reachResult
	reachErr := m.reachErr
	block := m.blockReach
	m.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	if reachErr != nil {
		return nil, reachErr
	}
	return &pbv1.RunPortReachabilityTestResponse{Result: result}, nil
}

type m251Harness struct {
	router *Router
	mock   *mockM251Daemon
	clean  func()
}

func startM251Router(t *testing.T, mock *mockM251Daemon) *m251Harness {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "error",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		DataDir:     filepath.Join(base, "data"),
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		gSrv.Stop()
		t.Fatalf("router.Start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(router.Call(context.Background(), "daemon.status", nil)), `"connected":true`) {
			return &m251Harness{
				router: router,
				mock:   mock,
				clean: func() {
					router.Stop()
					gSrv.Stop()
				},
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	router.Stop()
	gSrv.Stop()
	t.Fatal("router never connected to the fake daemon")
	return nil
}

func (h *m251Harness) call(t *testing.T, method string, payload any) (bool, map[string]any, string, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		var err error
		raw, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", method, err)
		}
	}
	envelope := h.router.Call(context.Background(), method, raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(envelope, &out); err != nil {
		t.Fatalf("%s: decode envelope: %v (%s)", method, err, string(envelope))
	}
	return out.OK, out.Data, out.Error, out.Code
}

func openResult() *pbv1.PortReachabilityTestResult {
	now := time.Now().Unix()
	return &pbv1.PortReachabilityTestResult{
		Verdict:           pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_OPEN,
		ExternalIp:        "203.0.113.7",
		TestedAt:          now,
		ValidUntil:        now + 300,
		ElapsedMs:         1200,
		ProberPeerId:      "12D3KooWM251ProberFullIdentity",
		ProberPeerIdShort: "12D3KooW",
		RemediationKey:    "none",
		MappingState:      pbv1.PortMappingState_PORT_MAPPING_STATE_ACTIVE,
		Targets: []*pbv1.PortReachabilityTargetResult{{
			Transport:    pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_LIBP2P_TCP,
			Purpose:      "libp2p",
			InternalPort: 4001,
			ExternalPort: 41001,
			ExternalIp:   "203.0.113.7",
			State:        pbv1.PortReachabilityTargetState_PORT_REACHABILITY_TARGET_STATE_OPEN,
			Evidence:     "libp2p_handshake",
			LatencyMs:    41,
			MappingState: pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_ACTIVE,
		}},
	}
}

func supportedDiagnostics() *pbv1.GetDiagnosticsResponse {
	return &pbv1.GetDiagnosticsResponse{
		InternetReachability:      pbv1.InternetReachability_INTERNET_REACHABILITY_MAPPED_UNVERIFIED,
		InternetReachable:         false,
		ReachabilityTestSupported: true,
		PortMapping: &pbv1.PortMappingStatus{
			Enabled:    true,
			Mode:       pbv1.PortMappingMode_PORT_MAPPING_MODE_AUTO,
			Protocol:   pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_UPNP,
			State:      pbv1.PortMappingState_PORT_MAPPING_STATE_ACTIVE,
			ExternalIp: "203.0.113.7",
		},
	}
}

// TestM251ReachabilityActionReturnsOpenWithEvidence is the milestone's
// failing-first test: the command does not exist until the Go slice lands.
func TestM251ReachabilityActionReturnsOpenWithEvidence(t *testing.T) {
	t.Parallel()

	mock := &mockM251Daemon{diagnostics: supportedDiagnostics(), reachResult: openResult()}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, data, errText, _ := h.call(t, "diagnostics.runReachabilityTest", map[string]any{})
	if !ok {
		t.Fatalf("diagnostics.runReachabilityTest failed: %s", errText)
	}
	if data["verdict"] != "open" {
		t.Fatalf("verdict = %v, want open", data["verdict"])
	}
	if data["stale"] != false || data["tested_at"].(float64) <= 0 {
		t.Fatalf("result freshness = %v / %v", data["stale"], data["tested_at"])
	}
	targets, okTargets := data["targets"].([]any)
	if !okTargets || len(targets) != 1 {
		t.Fatalf("targets = %#v, want one row", data["targets"])
	}
	target := m25Map(t, targets[0], "targets[0]")
	for key, want := range map[string]any{
		"transport":     "libp2p_tcp",
		"purpose":       "libp2p",
		"internal_port": float64(4001),
		"external_port": float64(41001),
		"state":         "open",
		"evidence":      "libp2p_handshake",
		"latency_ms":    float64(41),
		"mapping_state": "active",
	} {
		if target[key] != want {
			t.Fatalf("targets[0].%s = %#v, want %#v", key, target[key], want)
		}
	}
	if data["prober_peer_id_short"] != "12D3KooW" {
		t.Fatalf("prober_peer_id_short = %v", data["prober_peer_id_short"])
	}
	if _, present := data["prober_peer_id"]; present {
		t.Fatal("full prober peer id must never be projected to the client")
	}

	mock.mu.Lock()
	calls := mock.reachCalls
	lastReq := mock.lastReachReq
	deadline := mock.lastReachDeadline
	mock.mu.Unlock()
	if calls != 1 {
		t.Fatalf("daemon RunPortReachabilityTest calls = %d, want 1", calls)
	}
	if len(lastReq.GetTransports()) != 0 || lastReq.GetTimeoutMs() != 0 {
		t.Fatalf("request = %+v, want default transports/timeout", lastReq)
	}
	if deadline.IsZero() || time.Until(deadline) > 20*time.Second || time.Until(deadline) <= 0 {
		t.Fatalf("call deadline = %v, want a future deadline within 20s", deadline)
	}

	// The probe must not rewrite the M16 conservative reachability inference.
	ok, diag, errText, _ := h.call(t, "diagnostics.get", map[string]any{})
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	if diag["internet_reachability"] != "mapped_unverified" || diag["internet_reachable"] != false {
		t.Fatalf("internet reachability changed: %v / %v", diag["internet_reachability"], diag["internet_reachable"])
	}
}

func TestM251ReachabilityResultProjection(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	result := openResult()
	result.Verdict = pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_CGNAT
	result.ErrorCode = "cgnat_external_ip"
	result.RemediationKey = "cgnat"
	result.ValidUntil = now - 10 // expired: the client must defensively mark it stale
	diag := supportedDiagnostics()
	diag.LastReachabilityTest = result

	mock := &mockM251Daemon{diagnostics: diag}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, data, errText, _ := h.call(t, "diagnostics.get", map[string]any{})
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	if data["reachability_test_supported"] != true || data["reachability_test_action_enabled"] != true {
		t.Fatalf("gate = %v / %v", data["reachability_test_supported"], data["reachability_test_action_enabled"])
	}
	stored := m25Map(t, data["last_reachability_test"], "last_reachability_test")
	for key, want := range map[string]any{
		"verdict":         "cgnat",
		"error_code":      "cgnat_external_ip",
		"remediation_key": "cgnat",
		"external_ip":     "203.0.113.7",
		"stale":           true,
		"elapsed_ms":      float64(1200),
	} {
		if stored[key] != want {
			t.Fatalf("last_reachability_test.%s = %#v, want %#v", key, stored[key], want)
		}
	}
	// Unknown verdict enums must never be projected as a success state.
	if mapped := stored["mapping_state"]; mapped != "active" {
		t.Fatalf("mapping_state = %v", mapped)
	}
}

func TestM251ReachabilityUnknownEnums(t *testing.T) {
	t.Parallel()

	diag := supportedDiagnostics()
	diag.LastReachabilityTest = &pbv1.PortReachabilityTestResult{
		Verdict:  pbv1.PortReachabilityVerdict(99),
		TestedAt: time.Now().Unix(),
		Targets: []*pbv1.PortReachabilityTargetResult{{
			Transport: pbv1.PortReachabilityTransport(42),
			State:     pbv1.PortReachabilityTargetState(42),
		}},
	}
	mock := &mockM251Daemon{diagnostics: diag}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, data, errText, _ := h.call(t, "diagnostics.get", map[string]any{})
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	stored := m25Map(t, data["last_reachability_test"], "last_reachability_test")
	if stored["verdict"] != "unknown" {
		t.Fatalf("unknown verdict = %v, want unknown", stored["verdict"])
	}
	target := m25Map(t, m25List(t, stored["targets"], "targets")[0], "targets[0]")
	if target["transport"] != "unknown" || target["state"] != "unknown" {
		t.Fatalf("unknown target enums = %v / %v", target["transport"], target["state"])
	}
}

func TestM251ReachabilityActionGate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		mutate    func(*pbv1.GetDiagnosticsResponse)
		enabled   bool
		wantCode  string
		wantMatch string
	}{
		{
			name:      "unsupported",
			mutate:    func(d *pbv1.GetDiagnosticsResponse) { d.ReachabilityTestSupported = false },
			enabled:   false,
			wantCode:  "unsupported",
			wantMatch: "Upgrade peerpolisd",
		},
		{
			name: "disabled_off",
			mutate: func(d *pbv1.GetDiagnosticsResponse) {
				d.PortMapping.DisabledReason = "off"
			},
			enabled:   false,
			wantCode:  "disabled_off",
			wantMatch: "port_mapping",
		},
		{
			name: "disabled_nat",
			mutate: func(d *pbv1.GetDiagnosticsResponse) {
				d.PortMapping.DisabledReason = "nat_disabled"
			},
			enabled:   false,
			wantCode:  "disabled_nat",
			wantMatch: "--disable-nat",
		},
		{
			name: "disabled_forced_private",
			mutate: func(d *pbv1.GetDiagnosticsResponse) {
				d.PortMapping.DisabledReason = "forced_private"
			},
			enabled:   false,
			wantCode:  "disabled_forced_private",
			wantMatch: "forced private",
		},
		{
			name: "forced_flag_without_reason",
			mutate: func(d *pbv1.GetDiagnosticsResponse) {
				d.NatReachabilityForced = true
			},
			enabled:   false,
			wantCode:  "disabled_forced_private",
			wantMatch: "forced private",
		},
		{
			name:    "enabled",
			mutate:  func(*pbv1.GetDiagnosticsResponse) {},
			enabled: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diag := supportedDiagnostics()
			tc.mutate(diag)
			mock := &mockM251Daemon{diagnostics: diag}
			h := startM251Router(t, mock)
			defer h.clean()

			ok, data, errText, _ := h.call(t, "diagnostics.get", map[string]any{})
			if !ok {
				t.Fatalf("diagnostics.get: %s", errText)
			}
			if data["reachability_test_action_enabled"] != tc.enabled {
				t.Fatalf("action_enabled = %v, want %v", data["reachability_test_action_enabled"], tc.enabled)
			}
			if tc.wantCode != "" {
				if data["reachability_test_disabled_code"] != tc.wantCode {
					t.Fatalf("disabled_code = %v, want %v", data["reachability_test_disabled_code"], tc.wantCode)
				}
				message, _ := data["reachability_test_disabled_message"].(string)
				if !strings.Contains(message, tc.wantMatch) {
					t.Fatalf("disabled_message %q does not contain %q", message, tc.wantMatch)
				}
			}
			mock.mu.Lock()
			calls := mock.reachCalls
			mock.mu.Unlock()
			if calls != 0 {
				t.Fatalf("gated projection must not call the side-effecting RPC; calls=%d", calls)
			}
		})
	}
}

func TestM251ReachabilityUnimplementedDowngrade(t *testing.T) {
	t.Parallel()

	mock := &mockM251Daemon{
		diagnostics: supportedDiagnostics(),
		reachErr:    status.Error(codes.Unimplemented, "method RunPortReachabilityTest not implemented"),
	}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, _, errText, code := h.call(t, "diagnostics.runReachabilityTest", map[string]any{})
	if ok {
		t.Fatal("Unimplemented must not produce a success envelope")
	}
	if code != "unsupported" {
		t.Fatalf("code = %q, want unsupported", code)
	}
	if !strings.Contains(errText, "diagnostics.runReachabilityTest") {
		t.Fatalf("error = %q", errText)
	}
	mock.mu.Lock()
	calls := mock.reachCalls
	mock.mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls = %d, want exactly 1 (no retry)", calls)
	}
}

func TestM251ReachabilityInvalidTimeout(t *testing.T) {
	t.Parallel()

	mock := &mockM251Daemon{diagnostics: supportedDiagnostics(), reachResult: openResult()}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, _, errText, _ := h.call(t, "diagnostics.runReachabilityTest", map[string]any{"timeout_ms": 999})
	if ok || !strings.Contains(errText, "timeout_ms") {
		t.Fatalf("invalid timeout: ok=%v err=%q", ok, errText)
	}
	mock.mu.Lock()
	calls := mock.reachCalls
	mock.mu.Unlock()
	if calls != 0 {
		t.Fatal("invalid request must not reach the daemon")
	}
}

func TestM251ReachabilityCancellation(t *testing.T) {
	t.Parallel()

	mock := &mockM251Daemon{diagnostics: supportedDiagnostics(), blockReach: true}
	h := startM251Router(t, mock)
	defer h.clean()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	envelope := h.router.Call(ctx, "diagnostics.runReachabilityTest", nil)
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(envelope, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.OK {
		t.Fatal("cancelled call must fail")
	}
	if !strings.Contains(out.Error, "diagnostics.runReachabilityTest") {
		t.Fatalf("error = %q", out.Error)
	}
}

func TestM251ReachabilityOffline(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
	}, func(string, string) {})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer router.Stop()

	envelope := router.Call(context.Background(), "diagnostics.get", nil)
	var out struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(envelope, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.OK {
		t.Fatalf("offline diagnostics.get must succeed")
	}
	if out.Data["reachability_test_supported"] != false || out.Data["reachability_test_action_enabled"] != false {
		t.Fatalf("offline gate = %v / %v", out.Data["reachability_test_supported"], out.Data["reachability_test_action_enabled"])
	}
	if out.Data["reachability_test_disabled_code"] != "offline" {
		t.Fatalf("offline disabled_code = %v", out.Data["reachability_test_disabled_code"])
	}
	if out.Data["last_reachability_test"] != nil {
		t.Fatalf("offline last result = %v, want null", out.Data["last_reachability_test"])
	}

	fail := router.Call(context.Background(), "diagnostics.runReachabilityTest", nil)
	var failed struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(fail, &failed); err != nil {
		t.Fatalf("decode action: %v", err)
	}
	if failed.OK || failed.Error == "" {
		t.Fatalf("offline action must fail: %+v", failed)
	}
}

func TestM251ReachabilityRedaction(t *testing.T) {
	t.Parallel()

	diag := supportedDiagnostics()
	diag.LastReachabilityTest = &pbv1.PortReachabilityTestResult{
		Verdict:        pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_CLOSED,
		TestedAt:       time.Now().Unix(),
		ErrorCode:      "dial_refused\nhttp://evil.example/passkey=SECRET_M251",
		RemediationKey: "enable_upnp_natpmp",
	}
	mock := &mockM251Daemon{diagnostics: diag}
	h := startM251Router(t, mock)
	defer h.clean()

	ok, data, errText, _ := h.call(t, "diagnostics.get", map[string]any{})
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	stored := m25Map(t, data["last_reachability_test"], "last_reachability_test")
	code, _ := stored["error_code"].(string)
	if strings.Contains(code, "\n") || strings.Contains(code, "SECRET_M251") || strings.Contains(code, "http://") {
		t.Fatalf("error_code was not sanitized: %q", code)
	}
	raw := string(h.router.Call(context.Background(), "diagnostics.get", nil))
	if strings.Contains(raw, "SECRET_M251") || strings.Contains(raw, `\n`) {
		t.Fatalf("diagnostics JSON leaked hostile text: %s", raw)
	}
}
