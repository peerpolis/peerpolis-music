package daemon

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 71: the continuity capability probe is authoritative. An older
// daemon must be detected over the wire (not by comparing version strings) and
// the wrapper must refuse to call the RPC once the probe has marked it missing.

type m71CapsMock struct {
	pbv1.UnimplementedDaemonServiceServer
	mode    int // 0 = ok, 1 = unimplemented, 2 = invalid argument
	version string
	calls   int
}

func (m *m71CapsMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: m.version}, nil
}

func (m *m71CapsMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: m.version, UserId: "user", DeviceName: "Laptop"}, nil
}

func (m *m71CapsMock) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *m71CapsMock) GetContinuityState(context.Context, *pbv1.GetContinuityStateRequest) (*pbv1.GetContinuityStateResponse, error) {
	m.calls++
	switch m.mode {
	case 1:
		return nil, status.Error(codes.Unimplemented, "unknown method")
	case 2:
		return nil, status.Error(codes.InvalidArgument, "max_age_days out of range")
	default:
		return &pbv1.GetContinuityStateResponse{States: []*pbv1.ContinuityStateV1{{DeviceId: "dev-laptop", DeviceName: "Laptop", UpdatedAtMs: time.Now().UnixMilli()}}}, nil
	}
}

func (m *m71CapsMock) PublishContinuityState(context.Context, *pbv1.PublishContinuityStateRequest) (*pbv1.PublishContinuityStateResponse, error) {
	if m.mode == 1 {
		return nil, status.Error(codes.Unimplemented, "unknown method")
	}
	return &pbv1.PublishContinuityStateResponse{Revision: 1, UpdatedAtMs: time.Now().UnixMilli()}, nil
}

func startM71CapsClient(t *testing.T, mock *m71CapsMock) *Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(server, mock)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second})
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
	t.Fatal("daemon client never connected/probed")
	return nil
}

func m71FeatureUnsupported(err error) bool {
	feature, ok := IsFeatureUnsupported(err)
	return ok && feature == FeatureContinuity
}

func TestM71ContinuityCapabilityProbe(t *testing.T) {
	t.Run("supported", func(t *testing.T) {
		mock := &m71CapsMock{version: "0.56.1"}
		client := startM71CapsClient(t, mock)
		if !client.SupportsContinuity() {
			t.Fatalf("continuity must be supported, features=%+v", client.Capabilities().Features)
		}
		if msg := client.Status().CapabilityMessages[string(FeatureContinuity)]; msg != "" {
			t.Fatalf("supported feature must have empty copy, got %q", msg)
		}
		if _, present := client.Capabilities().Features[FeatureContinuity]; !present {
			t.Fatalf("feature entry missing from the snapshot")
		}
		states, err := client.GetContinuity(context.Background(), 30)
		if err != nil {
			t.Fatalf("GetContinuity: %v", err)
		}
		if len(states) != 1 || states[0].GetDeviceId() != "dev-laptop" {
			t.Fatalf("states: %+v", states)
		}
	})

	t.Run("unimplemented_is_gated_with_version_hint", func(t *testing.T) {
		mock := &m71CapsMock{version: "0.54.0", mode: 1}
		client := startM71CapsClient(t, mock)
		if client.SupportsContinuity() {
			t.Fatalf("unimplemented daemon must be unsupported")
		}
		message := client.Status().CapabilityMessages[string(FeatureContinuity)]
		if !strings.Contains(message, "0.55.0") {
			t.Fatalf("copy must name the minimum version, got %q", message)
		}
		if client.Status().Compatibility.State != CompatStateLimited && client.Status().Compatibility.State != CompatStateUnknown {
			t.Logf("compatibility state: %+v", client.Status().Compatibility)
		}
		before := mock.calls
		if _, err := client.GetContinuity(context.Background(), 30); !m71FeatureUnsupported(err) {
			t.Fatalf("expected a continuity capability error, got %v", err)
		}
		if _, err := client.PublishContinuity(context.Background(), &pbv1.ContinuityStateV1{}); !m71FeatureUnsupported(err) {
			t.Fatalf("publish must be gated, got %v", err)
		}
		if mock.calls != before {
			t.Fatalf("gated calls must not reach the daemon, got %d extra", mock.calls-before)
		}
	})

	t.Run("invalid_argument_proves_the_rpc_exists", func(t *testing.T) {
		mock := &m71CapsMock{version: "0.55.0", mode: 2}
		client := startM71CapsClient(t, mock)
		if !client.SupportsContinuity() {
			t.Fatalf("a non-Unimplemented status must prove the RPC exists")
		}
	})
}
