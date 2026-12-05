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

// m25CapsMockServer reports a Core M17 version while serving only the mirrored
// Core M16 diagnostics contract. It proves the client cannot claim the
// connection/tracker capability until the pagination-limit echo is mirrored.
type m25CapsMockServer struct {
	capsMockServer
	diagErr   error
	diagCalls int32
}

func (m *m25CapsMockServer) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	atomic.AddInt32(&m.diagCalls, 1)
	if m.diagErr != nil {
		return nil, m.diagErr
	}
	return &pbv1.GetDiagnosticsResponse{}, nil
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
	if index != len(AllFeatures)-1 {
		t.Fatalf("network_diagnostics must be appended last for stable ordering, got index %d", index)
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

// TestM25NetworkDiagnosticsProbeNeverClaimsSupport pins the blocking ground
// truth: while the client mirror is Core M16 only, neither a successful
// GetDiagnostics call nor any transport failure may flip the feature to
// supported. The capability-first pagination-limit probe lands with Core M17.
func TestM25NetworkDiagnosticsProbeNeverClaimsSupport(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		diagErr error
	}{
		{name: "m17_version_successful_m16_response"},
		{name: "ambiguous_transport_error", diagErr: status.Error(codes.Unavailable, "transport closing")},
		{name: "unimplemented_diagnostics", diagErr: status.Error(codes.Unimplemented, "not implemented")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &m25CapsMockServer{diagErr: tc.diagErr}
			mock.version = "0.17.0"
			client := startM25CapsClient(t, mock)

			st := client.Status()
			if st.Capabilities.Supports(FeatureNetworkDiagnostics) {
				t.Fatal("network_diagnostics must stay unsupported until the Core M17 contract is mirrored")
			}
			if st.CapabilityMessages[string(FeatureNetworkDiagnostics)] == "" {
				t.Fatal("unsupported feature must expose the upgrade copy")
			}
			// The probe must not issue an unmodeled diagnostics RPC: the
			// capability-first probe is enabled only with the mirrored M17
			// contract.
			if calls := atomic.LoadInt32(&mock.diagCalls); calls != 0 {
				t.Fatalf("network_diagnostics probe issued %d diagnostics RPC(s)", calls)
			}
		})
	}
}
