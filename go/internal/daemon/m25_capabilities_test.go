package daemon

import (
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// m25CapsMockServer reports a Core M17 version. echoLimit controls whether the
// GetDiagnostics response echoes the requested effective limit, which is the
// capability-first signal the client requires.
type m25CapsMockServer struct {
	capsMockServer
	echoLimit            bool
	diagErr              error
	diagCalls            int32
	lastConnectionsLimit uint32
	lastTrackersLimit    uint32
}

func (m *m25CapsMockServer) GetDiagnostics(_ context.Context, req *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	atomic.AddInt32(&m.diagCalls, 1)
	atomic.StoreUint32(&m.lastConnectionsLimit, req.GetConnectionsLimit())
	atomic.StoreUint32(&m.lastTrackersLimit, req.GetTrackersLimit())
	if m.diagErr != nil {
		return nil, m.diagErr
	}
	resp := &pbv1.GetDiagnosticsResponse{}
	if m.echoLimit {
		resp.ConnectionsLimit = req.GetConnectionsLimit()
		resp.TrackersLimit = req.GetTrackersLimit()
	}
	return resp, nil
}

func startM25CapsClient(t *testing.T, mock *m25CapsMockServer) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)

	client := NewClient(ClientOptions{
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
	t.Fatal("capabilities were never probed")
	return nil
}

// TestM25NetworkDiagnosticsFeatureContract pins the additive capability copy,
// minimum version and stable AllFeatures ordering.
func TestM25NetworkDiagnosticsFeatureContract(t *testing.T) {
	t.Parallel()

	index := -1
	for i, feature := range AllFeatures {
		if feature == FeatureNetworkDiagnostics {
			index = i
		}
	}
	if index == -1 {
		t.Fatal("network_diagnostics must be registered in AllFeatures")
	}
	// Core M18 appends debrid_source, UI M27 appends library, UI M28 appends
	// Core M18 appends debrid_source, UI M27 appends library, UI M28 appends
	// archive, UI M38 appends youtube, UI M67 appends library_curation, UI M71
	// appends continuity and UI M70 appends remote_player after this feature;
	// M25's entry stays eighth-to-last.
	if index != len(AllFeatures)-8 {
		t.Fatalf("network_diagnostics must stay eighth-to-last for stable ordering, got index %d", index)
	}

	message := FeatureDisabledMessage(FeatureNetworkDiagnostics)
	for _, want := range []string{"0.17.0", "NAT reachability", "port mapping", "swarm diagnostics"} {
		if !strings.Contains(message, want) {
			t.Fatalf("disabled message missing %q: %q", want, message)
		}
	}

	minVersion, ok := FeatureMinimumVersion(FeatureNetworkDiagnostics)
	if !ok || minVersion.String() != "0.17.0" {
		t.Fatalf("network_diagnostics minimum version = %v (ok=%v), want 0.17.0", minVersion, ok)
	}

	capabilities := Capabilities{
		Probed:        true,
		DaemonVersion: "0.16.0",
		Features:      map[Feature]bool{},
	}
	oldMessage := capabilities.Messages()[string(FeatureNetworkDiagnostics)]
	if !strings.Contains(oldMessage, "requires peerpolisd 0.17.0 or newer") {
		t.Fatalf("expected version upgrade hint for 0.16.0, got %q", oldMessage)
	}

	legacy := Capabilities{
		Probed:        true,
		DaemonVersion: "0.10.0-dev",
		Features:      map[Feature]bool{},
	}
	if got := legacy.Messages()[string(FeatureNetworkDiagnostics)]; strings.Contains(got, "Connected peerpolisd reports") {
		t.Fatalf("legacy sentinel must not produce a version hint, got %q", got)
	}
}

// TestM25NetworkDiagnosticsProbeCapabilityFirst proves that support is decided
// by the effective-limit echo, never by the reported version:
//   - an M17 daemon that echoes the requested limit is supported;
//   - an M16 daemon (or any daemon that ignores the fields) reports 0 and is
//     unsupported even when it claims version 0.17.0;
//   - Unimplemented and ambiguous transport failures are unsupported.
func TestM25NetworkDiagnosticsProbeCapabilityFirst(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		version   string
		echoLimit bool
		diagErr   error
		want      bool
	}{
		{name: "m17_echoes_effective_limit", version: "0.17.0", echoLimit: true, want: true},
		{name: "m16_ignores_fields_zero_limit", version: "0.16.0", echoLimit: false, want: false},
		{name: "m17_without_limit_echo_uses_version_fallback", version: "0.17.0", echoLimit: false, want: true},
		{name: "ambiguous_transport_error", version: "0.17.0", diagErr: status.Error(codes.Unavailable, "transport closing"), want: false},
		{name: "unimplemented_diagnostics", version: "0.17.0", diagErr: status.Error(codes.Unimplemented, "not implemented"), want: false},
		{name: "invalid_argument_is_not_support", version: "0.17.0", diagErr: status.Error(codes.InvalidArgument, "bad request"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &m25CapsMockServer{echoLimit: tc.echoLimit, diagErr: tc.diagErr}
			mock.version = tc.version
			client := startM25CapsClient(t, mock)

			st := client.Status()
			if got := st.Capabilities.Supports(FeatureNetworkDiagnostics); got != tc.want {
				t.Fatalf("network_diagnostics supported = %v, want %v (features=%+v)", got, tc.want, st.Capabilities.Features)
			}
			message := st.CapabilityMessages[string(FeatureNetworkDiagnostics)]
			if tc.want && message != "" {
				t.Fatalf("supported feature must have empty message, got %q", message)
			}
			if !tc.want && message == "" {
				t.Fatal("unsupported feature must expose the upgrade copy")
			}
			if calls := atomic.LoadInt32(&mock.diagCalls); calls == 0 {
				t.Fatal("network_diagnostics probe never issued GetDiagnostics")
			}
			if st.Capabilities.Supports(FeatureExternalStreams) != true {
				t.Fatal("control feature external_streams should remain supported")
			}
		})
	}
}

// TestM25NetworkDiagnosticsProbeRequest pins the minimal probe payload: one
// connection, no offsets, no tracker page.
func TestM25NetworkDiagnosticsProbeRequest(t *testing.T) {
	t.Parallel()

	mock := &m25CapsMockServer{echoLimit: true}
	mock.version = "0.17.0"
	_ = startM25CapsClient(t, mock)
	if got := atomic.LoadInt32(&mock.diagCalls); got < 1 {
		t.Fatalf("probe did not call GetDiagnostics")
	}
	if got := atomic.LoadUint32(&mock.lastConnectionsLimit); got != 1 {
		t.Fatalf("probe connections_limit = %d, want 1", got)
	}
	if got := atomic.LoadUint32(&mock.lastTrackersLimit); got != 0 {
		t.Fatalf("probe trackers_limit = %d, want 0", got)
	}
}
