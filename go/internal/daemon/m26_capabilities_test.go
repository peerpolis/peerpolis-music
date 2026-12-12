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

// m26CapsMock is a minimal Core M18 daemon: it reports a version, answers the
// source-info probe and leaves every other RPC unimplemented.
type m26CapsMock struct {
	pbv1.UnimplementedDaemonServiceServer
	version      string
	sourceErr    error
	sourceInfo   *pbv1.GetDebridSourceInfoResponse
	sourceCalls  int
	infoDisabled bool
}

func (m *m26CapsMock) reportedVersion() string {
	if m.version != "" {
		return m.version
	}
	return "0.18.0"
}

func (m *m26CapsMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: m.reportedVersion()}, nil
}

func (m *m26CapsMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: m.reportedVersion(), UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m26CapsMock) GetDebridSourceInfo(context.Context, *pbv1.GetDebridSourceInfoRequest) (*pbv1.GetDebridSourceInfoResponse, error) {
	m.sourceCalls++
	if m.sourceErr != nil {
		return nil, m.sourceErr
	}
	if m.sourceInfo != nil {
		return m.sourceInfo, nil
	}
	return &pbv1.GetDebridSourceInfoResponse{Enabled: !m.infoDisabled, Policy: "open"}, nil
}

func startM26Client(t *testing.T, mock *m26CapsMock) *Client {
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

// TestM26DebridSourceFeatureContract pins the additive capability copy, minimum
// version and stable AllFeatures ordering introduced by UI M26.
func TestM26DebridSourceFeatureContract(t *testing.T) {
	t.Parallel()

	index := -1
	for i, feature := range AllFeatures {
		if feature == FeatureDebridSource {
			index = i
		}
	}
	if index == -1 {
		t.Fatal("debrid_source must be registered in AllFeatures")
	}
	// UI M27 appends library, UI M28 appends archive, UI M38 appends youtube,
	// UI M67 appends library_curation, UI M71 appends continuity and UI M70
	// appends remote_player after debrid_source; M26's entry stays
	// seventh-to-last.
	if index != len(AllFeatures)-7 {
		t.Fatalf("debrid_source must stay seventh-to-last for stable ordering, got index %d", index)
	}

	message := FeatureDisabledMessage(FeatureDebridSource)
	for _, want := range []string{"0.18.0", "source RPCs"} {
		if !strings.Contains(message, want) {
			t.Fatalf("disabled message missing %q: %q", want, message)
		}
	}

	minVersion, ok := FeatureMinimumVersion(FeatureDebridSource)
	if !ok || minVersion.String() != "0.18.0" {
		t.Fatalf("debrid_source minimum version = %v (ok=%v), want 0.18.0", minVersion, ok)
	}

	oldMessage := Capabilities{
		Probed:        true,
		DaemonVersion: "0.17.0",
		Features:      map[Feature]bool{},
	}.Messages()[string(FeatureDebridSource)]
	if !strings.Contains(oldMessage, "requires peerpolisd 0.18.0 or newer") {
		t.Fatalf("expected version upgrade hint for 0.17.0, got %q", oldMessage)
	}

	legacy := Capabilities{
		Probed:        true,
		DaemonVersion: "0.10.0-dev",
		Features:      map[Feature]bool{},
	}
	if got := legacy.Messages()[string(FeatureDebridSource)]; strings.Contains(got, "Connected peerpolisd reports") {
		t.Fatalf("legacy sentinel must not claim a version threshold, got %q", got)
	}
}

// TestM26DebridSourceProbeStates verifies that the probe distinguishes an
// M18 daemon (supported, role maybe off) from a pre-M18 daemon and from a
// daemon that exposes the handler without a wired service.
func TestM26DebridSourceProbeStates(t *testing.T) {
	t.Parallel()

	t.Run("m18_daemon_supported_even_when_role_off", func(t *testing.T) {
		t.Parallel()
		mock := &m26CapsMock{infoDisabled: true}
		client := startM26Client(t, mock)
		if !client.Capabilities().Supports(FeatureDebridSource) {
			t.Fatalf("expected debrid_source supported, capabilities=%+v", client.Capabilities())
		}
		if client.Capabilities().Messages()[string(FeatureDebridSource)] != "" {
			t.Fatalf("supported feature must have empty message")
		}
		if mock.sourceCalls != 1 {
			t.Fatalf("probe calls = %d, want 1 per connection epoch", mock.sourceCalls)
		}
	})

	t.Run("pre_m18_unimplemented", func(t *testing.T) {
		t.Parallel()
		mock := &m26CapsMock{version: "0.17.0", sourceErr: status.Error(codes.Unimplemented, "unknown method")}
		client := startM26Client(t, mock)
		if client.Capabilities().Supports(FeatureDebridSource) {
			t.Fatal("expected debrid_source unsupported on a pre-M18 daemon")
		}
		if msg := client.Capabilities().Messages()[string(FeatureDebridSource)]; !strings.Contains(msg, "0.18.0") {
			t.Fatalf("expected upgrade hint, got %q", msg)
		}
	})

	t.Run("handler_without_service_is_unsupported", func(t *testing.T) {
		t.Parallel()
		mock := &m26CapsMock{sourceErr: status.Error(codes.FailedPrecondition, "debrid source role is not configured")}
		client := startM26Client(t, mock)
		if client.Capabilities().Supports(FeatureDebridSource) {
			t.Fatal("expected debrid_source unsupported when the role is not wired")
		}
	})
}
