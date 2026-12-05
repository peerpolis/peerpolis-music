package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// mockM25Daemon serves the mirrored Core M16 diagnostics contract. Connection
// and tracker fields (Core M17) are intentionally absent: UI M25 Phase 1 must
// not depend on an unmirrored contract.
type mockM25Daemon struct {
	pbv1.UnimplementedDaemonServiceServer

	diagnostics *pbv1.GetDiagnosticsResponse
	diagErr     error
}

func (m *mockM25Daemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.16.0",
		UserId:            "user-m25",
		NodePeerId:        "12D3KooWM25Node",
		DeviceName:        "m25-box",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockM25Daemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockM25Daemon) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	if m.diagErr != nil {
		return nil, m.diagErr
	}
	return m.diagnostics, nil
}

type m25Harness struct {
	router *Router
	clean  func()
}

func startM25Router(t *testing.T, mock *mockM25Daemon) *m25Harness {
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
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	return &m25Harness{
		router: router,
		clean: func() {
			router.Stop()
			gSrv.Stop()
		},
	}
}

func (h *m25Harness) call(t *testing.T, method string, payload any) (bool, map[string]any, string) {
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
	}
	if err := json.Unmarshal(envelope, &out); err != nil {
		t.Fatalf("%s: decode envelope: %v (%s)", method, err, string(envelope))
	}
	return out.OK, out.Data, out.Error
}

func m25DiagnosticsProtoFixture(now int64) *pbv1.GetDiagnosticsResponse {
	return &pbv1.GetDiagnosticsResponse{
		NatReachability:       pbv1.NATReachability_NAT_REACHABILITY_PUBLIC,
		InternetReachability:  pbv1.InternetReachability_INTERNET_REACHABILITY_MAPPED_UNVERIFIED,
		InternetReachable:     true,
		NatReachabilityForced: true,
		ActiveRelayAddrs:      []string{},
		ActiveSwarms:          []*pbv1.SwarmBottleneckSummary{},
		PortMapping: &pbv1.PortMappingStatus{
			Enabled:       true,
			Mode:          pbv1.PortMappingMode_PORT_MAPPING_MODE_AUTO,
			Protocol:      pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_UPNP,
			State:         pbv1.PortMappingState_PORT_MAPPING_STATE_ACTIVE,
			ExternalIp:    "203.0.113.7",
			RenewalsTotal: 12,
			FailuresTotal: 2,
			AttemptCount:  14,
			LastSuccessAt: 1700000000,
			UpdatedAt:     1700000100,
			LastError:     "upnp: gateway returned 500 at\nhttp://192.0.2.1:5000/control?passkey=SECRET_M25_TOP&service=WANIPConn1",
			Mappings: []*pbv1.PortMappingInfo{
				{
					Protocol:       pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_UPNP,
					Transport:      "TCP",
					Purpose:        "libp2p_tcp",
					InternalPort:   4001,
					ExternalPort:   41001,
					LeaseExpiresAt: now + 3600,
					State:          pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_ACTIVE,
					AttemptCount:   1,
					UpdatedAt:      now,
				},
				{
					Protocol:       pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_UPNP,
					Transport:      "udp",
					Purpose:        "libp2p_quic",
					InternalPort:   4001,
					ExternalPort:   41002,
					LeaseExpiresAt: 0,
					State:          pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_CONFLICT,
					AttemptCount:   3,
					LastError:      "port 41002 already leased to 192.0.2.9\npasskey=SECRET_M25_ENTRY",
					UpdatedAt:      now,
				},
			},
		},
	}
}

func TestM25PortMappingMapping(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	mock := &mockM25Daemon{diagnostics: m25DiagnosticsProtoFixture(now)}
	h := startM25Router(t, mock)
	defer h.clean()

	ok, data, errText := h.call(t, "diagnostics.get", nil)
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}

	if got, want := data["nat_reachability"], "PUBLIC"; got != want {
		t.Fatalf("nat_reachability = %v, want %v", got, want)
	}
	if got, want := data["internet_reachability"], "mapped_unverified"; got != want {
		t.Fatalf("internet_reachability = %v, want %v", got, want)
	}
	if got := data["internet_reachable"]; got != true {
		t.Fatalf("internet_reachable = %v, want true", got)
	}
	if got := data["nat_reachability_forced"]; got != true {
		t.Fatalf("nat_reachability_forced = %v, want true", got)
	}

	portMapping, ok := data["port_mapping"].(map[string]any)
	if !ok {
		t.Fatalf("port_mapping missing or wrong type: %T", data["port_mapping"])
	}
	for key, want := range map[string]any{
		"enabled":         true,
		"mode":            "auto",
		"protocol":        "upnp",
		"state":           "active",
		"external_ip":     "203.0.113.7",
		"cgnat_suspected": false,
		"disabled_reason": "",
		"renewals_total":  float64(12),
		"failures_total":  float64(2),
		"attempt_count":   float64(14),
		"last_success_at": float64(1700000000),
		"updated_at":      float64(1700000100),
	} {
		if got := portMapping[key]; got != want {
			t.Fatalf("port_mapping.%s = %v (%T), want %v (%T)", key, got, got, want, want)
		}
	}

	mappings, ok := portMapping["mappings"].([]any)
	if !ok || len(mappings) != 2 {
		t.Fatalf("port_mapping.mappings = %v, want 2 entries", portMapping["mappings"])
	}
	first := mappings[0].(map[string]any)
	for key, want := range map[string]any{
		"transport":     "tcp",
		"purpose":       "libp2p_tcp",
		"internal_port": float64(4001),
		"external_port": float64(41001),
		"state":         "active",
		"attempts":      float64(1),
		"last_error":    "",
	} {
		if got := first[key]; got != want {
			t.Fatalf("mappings[0].%s = %v, want %v", key, got, want)
		}
	}
	lease, _ := first["lease_seconds"].(float64)
	if lease < 3500 || lease > 3600 {
		t.Fatalf("mappings[0].lease_seconds = %v, want remaining lease in [3500,3600]", lease)
	}
	second := mappings[1].(map[string]any)
	if got, want := second["state"], "error"; got != want {
		t.Fatalf("mappings[1].state = %v, want conflict mapped to %v", got, want)
	}
	if got := second["lease_seconds"].(float64); got != 0 {
		t.Fatalf("expired mapping lease_seconds = %v, want 0", got)
	}

	// Defensive redaction: no URL, query string, passkey, or embedded newline
	// may reach QML.
	topError, _ := portMapping["last_error"].(string)
	entryError, _ := second["last_error"].(string)
	for label, text := range map[string]string{"port_mapping.last_error": topError, "mappings[1].last_error": entryError} {
		if strings.Contains(text, "\n") {
			t.Fatalf("%s kept a newline: %q", label, text)
		}
		if strings.Contains(text, "http://") || strings.Contains(text, "SECRET_M25") || strings.Contains(strings.ToLower(text), "passkey") {
			t.Fatalf("%s leaked a URL or passkey: %q", label, text)
		}
		if utf8.RuneCountInString(text) > maxDiagnosticErrorRunes {
			t.Fatalf("%s length = %d, want <= %d", label, utf8.RuneCountInString(text), maxDiagnosticErrorRunes)
		}
	}

	blob, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal diagnostics: %v", err)
	}
	if strings.Contains(string(blob), "SECRET_M25") || strings.Contains(string(blob), "192.0.2.1:5000/control") {
		t.Fatalf("diagnostics JSON leaked a gateway URL or passkey: %s", blob)
	}
}

func TestM25ConnectivityFields(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	mock := &mockM25Daemon{diagnostics: m25DiagnosticsProtoFixture(now)}
	h := startM25Router(t, mock)
	defer h.clean()

	ok, data, errText := h.call(t, "diagnostics.get", nil)
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	if data["internet_reachability"] != "mapped_unverified" || data["internet_reachable"] != true {
		t.Fatalf("unexpected connectivity projection: %+v", data)
	}
	if data["port_mapping"] == nil {
		t.Fatal("port_mapping must always be present")
	}
}

func TestM25OfflineShortCircuit(t *testing.T) {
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
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal(envelope, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.OK {
		t.Fatalf("offline diagnostics.get must succeed: %s", out.Error)
	}
	if out.Data["daemon_connected"] != false {
		t.Fatalf("daemon_connected = %v, want false", out.Data["daemon_connected"])
	}
	if out.Data["internet_reachability"] != "unknown" || out.Data["internet_reachable"] != false || out.Data["nat_reachability_forced"] != false {
		t.Fatalf("offline connectivity fields: %+v", out.Data)
	}
	portMapping, ok := out.Data["port_mapping"].(map[string]any)
	if !ok {
		t.Fatalf("offline port_mapping missing: %+v", out.Data)
	}
	if portMapping["state"] != "unknown" || portMapping["mode"] != "unknown" || portMapping["protocol"] != "unknown" {
		t.Fatalf("offline port_mapping enums: %+v", portMapping)
	}
	if mappings, ok := portMapping["mappings"].([]any); !ok || len(mappings) != 0 {
		t.Fatalf("offline mappings must be an empty array, got %#v", portMapping["mappings"])
	}
	if _, err := json.Marshal(out.Data); err != nil {
		t.Fatalf("offline diagnostics must marshal: %v", err)
	}
}

func TestM25DiagnosticsError(t *testing.T) {
	t.Parallel()

	mock := &mockM25Daemon{diagErr: status.Error(codes.Internal, "diagnostics backend unavailable")}
	h := startM25Router(t, mock)
	defer h.clean()

	ok, data, errText := h.call(t, "diagnostics.get", nil)
	if ok {
		t.Fatalf("diagnostics.get must fail when the daemon RPC fails: %+v", data)
	}
	if !strings.Contains(errText, "diagnostics.get") {
		t.Fatalf("error must identify the command, got %q", errText)
	}
	if data != nil {
		t.Fatalf("failed diagnostics must not fabricate partial data: %+v", data)
	}
}

func TestM25FixtureRedactionProbe(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "..", "ui", "tests", "fixtures", "m25_diagnostics.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read M25 fixture: %v", err)
	}
	var fixture struct {
		RedactionProbe struct {
			RawError string `json:"raw_error"`
		} `json:"redaction_probe"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode M25 fixture: %v", err)
	}
	if !strings.Contains(fixture.RedactionProbe.RawError, "passkey=") {
		t.Fatalf("fixture must contain a passkey-bearing redaction probe, got %q", fixture.RedactionProbe.RawError)
	}
	sanitized := sanitizeDiagnosticText(fixture.RedactionProbe.RawError)
	if strings.Contains(strings.ToLower(sanitized), "passkey") || strings.Contains(sanitized, "SECRET_M25") {
		t.Fatalf("sanitizer kept a passkey: %q", sanitized)
	}
	if strings.Contains(sanitized, "http://") || strings.Contains(sanitized, "\n") {
		t.Fatalf("sanitizer kept a URL or newline: %q", sanitized)
	}
	if utf8.RuneCountInString(sanitized) > maxDiagnosticErrorRunes {
		t.Fatalf("sanitized probe length = %d, want <= %d", utf8.RuneCountInString(sanitized), maxDiagnosticErrorRunes)
	}
}
