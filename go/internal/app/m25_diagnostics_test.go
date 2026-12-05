package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// mockM25Daemon serves the Core M17 diagnostics contract. With m17=false it
// emulates an M16 daemon: it ignores the unknown pagination fields and never
// echoes an effective limit, so the capability probe must report unsupported.
type mockM25Daemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu          sync.Mutex
	diagnostics *pbv1.GetDiagnosticsResponse
	diagErr     error
	m17         bool
	requests    []*pbv1.GetDiagnosticsRequest
}

func (m *mockM25Daemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	version := "0.17.0"
	if !m.m17 {
		version = "0.16.0"
	}
	return &pbv1.GetNodeStatusResponse{
		Version:           version,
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

func (m *mockM25Daemon) GetDiagnostics(_ context.Context, req *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	m.mu.Lock()
	m.requests = append(m.requests, proto.Clone(req).(*pbv1.GetDiagnosticsRequest))
	diagErr := m.diagErr
	m17 := m.m17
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
	if m17 {
		if req.GetConnectionsLimit() > 0 {
			base.ConnectionsLimit = req.GetConnectionsLimit()
		}
		if req.GetTrackersLimit() > 0 {
			base.TrackersLimit = req.GetTrackersLimit()
		}
	} else {
		base.ConnectionsLimit = 0
		base.TrackersLimit = 0
	}
	return base, nil
}

func (m *mockM25Daemon) lastRequest(t *testing.T) *pbv1.GetDiagnosticsRequest {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		t.Fatal("no GetDiagnostics request was recorded")
	}
	return m.requests[len(m.requests)-1]
}

type m25Harness struct {
	router *Router
	mock   *mockM25Daemon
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
	waitM25Probed(t, router, mock.m17)

	return &m25Harness{
		router: router,
		mock:   mock,
		clean: func() {
			router.Stop()
			gSrv.Stop()
		},
	}
}

func waitM25Probed(t *testing.T, router *Router, wantNetwork bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		raw := string(router.Call(context.Background(), "daemon.status", nil))
		last = raw
		var env struct {
			OK   bool `json:"ok"`
			Data struct {
				Capabilities struct {
					Probed   bool            `json:"probed"`
					Features map[string]bool `json:"features"`
				} `json:"capabilities"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(raw), &env) == nil && env.Data.Capabilities.Probed {
			if env.Data.Capabilities.Features["network_diagnostics"] == wantNetwork {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("network_diagnostics capability never reached %v; last status: %s", wantNetwork, last)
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

func m25Map(t *testing.T, value any, label string) map[string]any {
	t.Helper()
	out, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s = %T, want object", label, value)
	}
	return out
}

func m25List(t *testing.T, value any, label string) []any {
	t.Helper()
	out, ok := value.([]any)
	if !ok {
		t.Fatalf("%s = %T, want array", label, value)
	}
	return out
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

func m25M17ProtoFixture(now int64) *pbv1.GetDiagnosticsResponse {
	resp := m25DiagnosticsProtoFixture(now)
	resp.Connections = []*pbv1.PeerConnectionInfo{
		{
			PeerId:          "12D3KooWInboundRelayPeerAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			PeerIdShort:     "12D3KooW",
			UserId:          "",
			Direction:       pbv1.PeerConnectionDirection_PEER_CONNECTION_DIRECTION_INBOUND,
			Transport:       pbv1.PeerTransport_PEER_TRANSPORT_QUIC,
			Relayed:         true,
			Limited:         false,
			RemoteAddr:      "/ip4/198.51.100.7/udp/4001/quic-v1/p2p/12D3KooWRelay/p2p-circuit",
			OpenedAt:        1700000200,
			LastActivityAt:  1700000250,
			Protocols:       []string{"/peerpolis/sync/1.0.0"},
			ActiveStreams:   2,
			BytesIn:         1048576,
			BytesOut:        524288,
			RateInBps:       2048,
			RateOutBps:      1024,
			DiscoverySource: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_INBOUND,
		},
		{
			PeerId:          "12D3KooWOutboundTcpPeerBBBBBBBBBBBBBBBBBBBBBBBBBBBB",
			PeerIdShort:     "12D3KooW",
			UserId:          "user-bob",
			Direction:       pbv1.PeerConnectionDirection_PEER_CONNECTION_DIRECTION_OUTBOUND,
			Transport:       pbv1.PeerTransport_PEER_TRANSPORT_TCP,
			Relayed:         false,
			RemoteAddr:      "/ip4/203.0.113.9/tcp/4001",
			OpenedAt:        1700000300,
			LastActivityAt:  1700000350,
			Protocols:       []string{"/peerpolis/sync/1.0.0", "/peerpolis/catalog/1.0.0"},
			ActiveStreams:   1,
			BytesIn:         2097152,
			BytesOut:        1048576,
			RateInBps:       4096,
			RateOutBps:      2048,
			DiscoverySource: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_DHT,
		},
		{
			PeerId:          "12D3KooWOutboundWebTransportPeerCCCCCCCCCCCCCCCCCCCC",
			PeerIdShort:     "12D3KooW",
			UserId:          "",
			Direction:       pbv1.PeerConnectionDirection_PEER_CONNECTION_DIRECTION_OUTBOUND,
			Transport:       pbv1.PeerTransport_PEER_TRANSPORT_WEBTRANSPORT,
			Relayed:         false,
			Limited:         true,
			RemoteAddr:      "/ip4/198.51.100.22/udp/443/quic-v1/webtransport",
			OpenedAt:        1700000400,
			LastActivityAt:  1700000450,
			Protocols:       []string{"/peerpolis/sync/1.0.0"},
			ActiveStreams:   4,
			BytesIn:         524288,
			BytesOut:        262144,
			RateInBps:       1024,
			RateOutBps:      512,
			DiscoverySource: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_MDNS,
		},
	}
	resp.ConnectionsTotal = 3
	resp.ConnectionSummary = &pbv1.ConnectionSummary{
		Total:         3,
		Inbound:       1,
		Outbound:      2,
		Relayed:       1,
		BytesInTotal:  3670016,
		BytesOutTotal: 1835008,
		ByProtocol: []*pbv1.ProtocolConnectionCounter{
			{Protocol: "/peerpolis/sync/1.0.0", Connections: 3, Inbound: 1, Outbound: 2},
			{Protocol: "/peerpolis/catalog/1.0.0", Connections: 1, Inbound: 0, Outbound: 1},
		},
		ByPlane: []*pbv1.PlaneConnectionCounter{
			{Plane: "private", ActivePeers: 2, ConnectedSeeders: 1, BytesUploaded: 1048576, BytesDownloaded: 2097152},
			{Plane: "public", ActivePeers: 1, ConnectedSeeders: 1, BytesUploaded: 786432, BytesDownloaded: 1572864},
		},
		ByDiscovery: []*pbv1.DiscoverySourceCounter{
			{Source: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_INBOUND, Peers: 1},
			{Source: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_DHT, Peers: 1},
			{Source: pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_MDNS, Peers: 1},
		},
	}
	resp.Trackers = []*pbv1.TrackerStatusInfo{
		{
			InfoHashHex:          "0123456789ABCDEF0123456789ABCDEF01234567",
			TrackerId:            "a1b2c3d4e5f60718",
			TrackerHost:          "https://tracker.example:443",
			Protocol:             pbv1.TrackerProtocol_TRACKER_PROTOCOL_HTTPS,
			Tier:                 0,
			Origin:               pbv1.TrackerOrigin_TRACKER_ORIGIN_METAINFO,
			State:                pbv1.TrackerState_TRACKER_STATE_ACTIVE,
			LastResultAt:         1700000500,
			NextAnnounceEstimate: 1700002300,
			SwarmSeeders:         10,
			SwarmPeers:           20,
		},
		{
			InfoHashHex:  "89abcdef0123456789abcdef0123456789abcdef",
			TrackerId:    "0f1e2d3c4b5a6978",
			TrackerHost:  "https://tracker.example:443/announce?passkey=SECRET_M25_TRACKER&event=started",
			Protocol:     pbv1.TrackerProtocol_TRACKER_PROTOCOL_HTTPS,
			Tier:         1,
			Origin:       pbv1.TrackerOrigin_TRACKER_ORIGIN_MAGNET,
			State:        pbv1.TrackerState_TRACKER_STATE_ERROR,
			LastResultAt: 1700000600,
			LastError:    "timeout\nhttps://tracker.example/announce?passkey=SECRET_M25_TRACKER",
			SwarmSeeders: 0,
			SwarmPeers:   0,
		},
		{
			InfoHashHex: "fedcba9876543210fedcba9876543210fedcba98",
			TrackerId:   "8877665544332211",
			TrackerHost: "https://[redacted]",
			Protocol:    pbv1.TrackerProtocol_TRACKER_PROTOCOL_HTTPS,
			Tier:        2,
			Origin:      pbv1.TrackerOrigin_TRACKER_ORIGIN_CONFIG,
			State:       pbv1.TrackerState_TRACKER_STATE_DISABLED,
			LastError:   "unsupported",
			Private:     true,
			Injected:    true,
		},
	}
	resp.TrackersTotal = 3
	return resp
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
	if data["internet_reachable"] != true || data["nat_reachability_forced"] != true {
		t.Fatalf("unexpected connectivity booleans: %+v", data)
	}

	portMapping := m25Map(t, data["port_mapping"], "port_mapping")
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

	mappings := m25List(t, portMapping["mappings"], "port_mapping.mappings")
	if len(mappings) != 2 {
		t.Fatalf("mappings length = %d, want 2", len(mappings))
	}
	first := m25Map(t, mappings[0], "mappings[0]")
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
	second := m25Map(t, mappings[1], "mappings[1]")
	if second["state"] != "error" || second["lease_seconds"].(float64) != 0 {
		t.Fatalf("unexpected conflict row: %+v", second)
	}

	for label, text := range map[string]string{
		"port_mapping.last_error": portMapping["last_error"].(string),
		"mappings[1].last_error":  second["last_error"].(string),
	} {
		if strings.Contains(text, "\n") || strings.Contains(text, "http://") ||
			strings.Contains(strings.ToLower(text), "passkey") || strings.Contains(text, "SECRET_M25") {
			t.Fatalf("%s leaked a URL, passkey or newline: %q", label, text)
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
		t.Fatalf("diagnostics JSON leaked a gateway URL or passkey")
	}
}

func TestM25ConnectionsAndSummaryMapping(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	mock := &mockM25Daemon{diagnostics: m25M17ProtoFixture(now), m17: true}
	h := startM25Router(t, mock)
	defer h.clean()

	ok, data, errText := h.call(t, "diagnostics.get", nil)
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	if data["network_diagnostics_state"] != "ok" {
		t.Fatalf("network_diagnostics_state = %v, want ok", data["network_diagnostics_state"])
	}
	if data["connections_total"].(float64) != 3 || data["trackers_total"].(float64) != 3 {
		t.Fatalf("unexpected totals: %+v", data)
	}
	if data["connections_limit"].(float64) != 50 || data["trackers_limit"].(float64) != 100 {
		t.Fatalf("unexpected effective limits: connections=%v trackers=%v", data["connections_limit"], data["trackers_limit"])
	}

	connections := m25List(t, data["connections"], "connections")
	if len(connections) != 3 {
		t.Fatalf("connections length = %d, want 3", len(connections))
	}
	first := m25Map(t, connections[0], "connections[0]")
	for key, want := range map[string]any{
		"peer_id":          "12D3KooWInboundRelayPeerAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"peer_id_short":    "12D3KooW",
		"user_id":          "",
		"direction":        "inbound",
		"transport":        "quic",
		"relayed":          true,
		"limited":          false,
		"remote_addr":      "/ip4/198.51.100.7/udp/4001/quic-v1/p2p/12D3KooWRelay/p2p-circuit",
		"opened_at":        float64(1700000200),
		"last_activity_at": float64(1700000250),
		"active_streams":   float64(2),
		"bytes_in":         float64(1048576),
		"bytes_out":        float64(524288),
		"rate_in_bps":      float64(2048),
		"rate_out_bps":     float64(1024),
		"discovery_source": "inbound",
	} {
		if got := first[key]; got != want {
			t.Fatalf("connections[0].%s = %v, want %v", key, got, want)
		}
	}
	protocols := m25List(t, first["protocols"], "connections[0].protocols")
	if len(protocols) != 1 || protocols[0] != "/peerpolis/sync/1.0.0" {
		t.Fatalf("connections[0].protocols = %v", protocols)
	}

	if direction := m25Map(t, connections[2], "connections[2]")["direction"]; direction != "outbound" {
		t.Fatalf("connections[2].direction = %v", direction)
	}
	limited := m25Map(t, connections[2], "connections[2]")["limited"]
	if limited != true {
		t.Fatalf("connections[2].limited = %v, want true", limited)
	}
	if transport := m25Map(t, connections[2], "connections[2]")["transport"]; transport != "webtransport" {
		t.Fatalf("connections[2].transport = %v", transport)
	}

	summary := m25Map(t, data["connections_summary"], "connections_summary")
	for key, want := range map[string]any{
		"total":           float64(3),
		"inbound":         float64(1),
		"outbound":        float64(2),
		"relayed":         float64(1),
		"bytes_in_total":  float64(3670016),
		"bytes_out_total": float64(1835008),
	} {
		if got := summary[key]; got != want {
			t.Fatalf("connections_summary.%s = %v, want %v", key, got, want)
		}
	}
	byProtocol := m25List(t, summary["by_protocol"], "connections_summary.by_protocol")
	if len(byProtocol) != 2 || m25Map(t, byProtocol[0], "by_protocol[0]")["protocol"] != "/peerpolis/sync/1.0.0" {
		t.Fatalf("unexpected by_protocol: %v", byProtocol)
	}
	byPlane := m25List(t, summary["by_plane"], "connections_summary.by_plane")
	if len(byPlane) != 2 || m25Map(t, byPlane[0], "by_plane[0]")["plane"] != "private" {
		t.Fatalf("unexpected by_plane: %v", byPlane)
	}
	byDiscovery := m25List(t, summary["by_discovery"], "connections_summary.by_discovery")
	if len(byDiscovery) != 3 || m25Map(t, byDiscovery[2], "by_discovery[2]")["source"] != "mdns" {
		t.Fatalf("unexpected by_discovery: %v", byDiscovery)
	}
}

func TestM25TrackersMappingAndRedaction(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	mock := &mockM25Daemon{diagnostics: m25M17ProtoFixture(now), m17: true}
	h := startM25Router(t, mock)
	defer h.clean()

	ok, data, errText := h.call(t, "diagnostics.get", nil)
	if !ok {
		t.Fatalf("diagnostics.get: %s", errText)
	}
	trackers := m25List(t, data["trackers"], "trackers")
	if len(trackers) != 3 {
		t.Fatalf("trackers length = %d, want 3", len(trackers))
	}
	first := m25Map(t, trackers[0], "trackers[0]")
	if first["info_hash_hex"] != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("info_hash_hex = %v, want lowercase", first["info_hash_hex"])
	}
	if first["tracker_host"] != "https://tracker.example:443" {
		t.Fatalf("tracker_host = %v", first["tracker_host"])
	}
	if first["origin"] != "metainfo" || first["state"] != "active" || first["protocol"] != "https" {
		t.Fatalf("unexpected tracker enums: %+v", first)
	}

	second := m25Map(t, trackers[1], "trackers[1]")
	if second["tracker_host"] != "https://tracker.example:443" {
		t.Fatalf("tracker host was not sanitized: %v", second["tracker_host"])
	}
	if !strings.Contains(second["last_error"].(string), "timeout") {
		t.Fatalf("last_error = %v", second["last_error"])
	}
	third := m25Map(t, trackers[2], "trackers[2]")
	if third["private"] != true || third["injected"] != true || third["tracker_host"] != "https://[redacted]" {
		t.Fatalf("unexpected private tracker: %+v", third)
	}
	if third["next_announce_estimate"].(float64) != 0 {
		t.Fatalf("next_announce_estimate = %v, want 0/unknown", third["next_announce_estimate"])
	}

	states := m25List(t, data["tracker_states"], "tracker_states")
	wantStates := map[string]float64{"active": 1, "idle": 0, "error": 1, "disabled": 1}
	if len(states) != 4 {
		t.Fatalf("tracker_states length = %d, want 4", len(states))
	}
	for _, raw := range states {
		entry := m25Map(t, raw, "tracker_states entry")
		state := entry["state"].(string)
		if entry["count"].(float64) != wantStates[state] {
			t.Fatalf("tracker_states[%s] = %v, want %v", state, entry["count"], wantStates[state])
		}
	}

	blob, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal diagnostics: %v", err)
	}
	if strings.Contains(string(blob), "SECRET_M25") || strings.Contains(string(blob), "passkey") {
		t.Fatalf("tracker JSON leaked a passkey")
	}
}

func TestM25PaginationRequestPassthrough(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	mock := &mockM25Daemon{diagnostics: m25M17ProtoFixture(now), m17: true}
	h := startM25Router(t, mock)
	defer h.clean()

	cases := []struct {
		name        string
		payload     map[string]any
		wantConnOff uint32
		wantConnLim uint32
		wantTrkOff  uint32
		wantTrkLim  uint32
	}{
		{"zero_limits_use_defaults", map[string]any{"connections_offset": 10, "trackers_offset": 5}, 10, 50, 5, 100},
		{"explicit_values_pass_through", map[string]any{"connections_offset": 2, "connections_limit": 25, "trackers_offset": 7, "trackers_limit": 75}, 2, 25, 7, 75},
		{"above_max_clamps", map[string]any{"connections_limit": 999, "trackers_limit": 9999}, 0, 200, 0, 500},
		{"minimum_limits_pass_through", map[string]any{"connections_limit": 1, "trackers_limit": 1}, 0, 1, 0, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, data, errText := h.call(t, "diagnostics.get", tc.payload)
			if !ok {
				t.Fatalf("diagnostics.get: %s", errText)
			}
			req := mock.lastRequest(t)
			if req.GetConnectionsOffset() != tc.wantConnOff || req.GetConnectionsLimit() != tc.wantConnLim ||
				req.GetTrackersOffset() != tc.wantTrkOff || req.GetTrackersLimit() != tc.wantTrkLim {
				t.Fatalf("request = %+v, want offsets (%d,%d) limits (%d,%d)",
					req, tc.wantConnOff, tc.wantTrkOff, tc.wantConnLim, tc.wantTrkLim)
			}
			if data["connections_limit"].(float64) != float64(tc.wantConnLim) ||
				data["trackers_limit"].(float64) != float64(tc.wantTrkLim) {
				t.Fatalf("response limits = %v/%v, want %d/%d",
					data["connections_limit"], data["trackers_limit"], tc.wantConnLim, tc.wantTrkLim)
			}
		})
	}

	// An offset past the end yields empty arrays with intact totals, never null.
	mock.mu.Lock()
	mock.diagnostics.Connections = nil
	mock.diagnostics.Trackers = nil
	mock.mu.Unlock()
	ok, data, errText := h.call(t, "diagnostics.get", map[string]any{"connections_offset": 999, "trackers_offset": 999})
	if !ok {
		t.Fatalf("past-end diagnostics.get: %s", errText)
	}
	if len(m25List(t, data["connections"], "connections")) != 0 || len(m25List(t, data["trackers"], "trackers")) != 0 {
		t.Fatalf("past-end page must be empty: %+v", data)
	}
	if data["connections_total"].(float64) != 3 || data["trackers_total"].(float64) != 3 {
		t.Fatalf("past-end totals must stay intact: %+v", data)
	}
	blob, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{`"connections":[]`, `"trackers":[]`} {
		if !strings.Contains(string(blob), want) {
			t.Fatalf("JSON missing %s: %s", want, blob)
		}
	}
	if m25Map(t, data["connections_summary"], "connections_summary")["total"].(float64) != 3 {
		t.Fatalf("past-end summary must keep the full connection totals: %+v", data["connections_summary"])
	}
}

func TestM25NetworkDiagnosticsState(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	t.Run("unsupported_on_m16_daemon", func(t *testing.T) {
		mock := &mockM25Daemon{diagnostics: m25DiagnosticsProtoFixture(now), m17: false}
		h := startM25Router(t, mock)
		defer h.clean()
		ok, data, errText := h.call(t, "diagnostics.get", nil)
		if !ok {
			t.Fatalf("diagnostics.get: %s", errText)
		}
		if data["network_diagnostics_state"] != "unsupported" {
			t.Fatalf("state = %v, want unsupported", data["network_diagnostics_state"])
		}
		if len(m25List(t, data["connections"], "connections")) != 0 || len(m25List(t, data["trackers"], "trackers")) != 0 {
			t.Fatalf("unsupported daemon must return empty telemetry arrays")
		}
	})

	t.Run("empty_when_supported_and_no_telemetry", func(t *testing.T) {
		empty := &pbv1.GetDiagnosticsResponse{}
		mock := &mockM25Daemon{diagnostics: empty, m17: true}
		h := startM25Router(t, mock)
		defer h.clean()
		ok, data, errText := h.call(t, "diagnostics.get", nil)
		if !ok {
			t.Fatalf("diagnostics.get: %s", errText)
		}
		if data["network_diagnostics_state"] != "empty" {
			t.Fatalf("state = %v, want empty", data["network_diagnostics_state"])
		}
	})

	t.Run("ok_when_telemetry_exists", func(t *testing.T) {
		mock := &mockM25Daemon{diagnostics: m25M17ProtoFixture(now), m17: true}
		h := startM25Router(t, mock)
		defer h.clean()
		ok, data, errText := h.call(t, "diagnostics.get", nil)
		if !ok {
			t.Fatalf("diagnostics.get: %s", errText)
		}
		if data["network_diagnostics_state"] != "ok" {
			t.Fatalf("state = %v, want ok", data["network_diagnostics_state"])
		}
	})

	t.Run("error_on_rpc_failure", func(t *testing.T) {
		mock := &mockM25Daemon{diagErr: status.Error(codes.Internal, "diagnostics backend unavailable")}
		h := startM25Router(t, mock)
		defer h.clean()
		ok, data, errText := h.call(t, "diagnostics.get", nil)
		if ok {
			t.Fatalf("diagnostics.get must fail when the RPC fails: %+v", data)
		}
		if !strings.Contains(errText, "diagnostics.get") {
			t.Fatalf("error must identify the command, got %q", errText)
		}
		if data != nil {
			t.Fatalf("failed diagnostics must not fabricate partial data: %+v", data)
		}
	})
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
	if out.Data["internet_reachability"] != "unknown" || out.Data["network_diagnostics_state"] != "unsupported" {
		t.Fatalf("offline state: %+v", out.Data)
	}
	portMapping := m25Map(t, out.Data["port_mapping"], "port_mapping")
	if portMapping["state"] != "unknown" || portMapping["mode"] != "unknown" || portMapping["protocol"] != "unknown" {
		t.Fatalf("offline port_mapping enums: %+v", portMapping)
	}
	if mappings, ok := portMapping["mappings"].([]any); !ok || len(mappings) != 0 {
		t.Fatalf("offline mappings must be an empty array, got %#v", portMapping["mappings"])
	}
	summary := m25Map(t, out.Data["connections_summary"], "connections_summary")
	for _, key := range []string{"by_protocol", "by_plane", "by_discovery"} {
		if values, ok := summary[key].([]any); !ok || len(values) != 0 {
			t.Fatalf("offline summary.%s must be an empty array, got %#v", key, summary[key])
		}
	}
	if connections, ok := out.Data["connections"].([]any); !ok || len(connections) != 0 {
		t.Fatalf("offline connections must be an empty array, got %#v", out.Data["connections"])
	}
	if trackers, ok := out.Data["trackers"].([]any); !ok || len(trackers) != 0 {
		t.Fatalf("offline trackers must be an empty array, got %#v", out.Data["trackers"])
	}
	if states, ok := out.Data["tracker_states"].([]any); !ok || len(states) != 0 {
		t.Fatalf("offline tracker_states must be an empty array, got %#v", out.Data["tracker_states"])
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
