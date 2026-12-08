package daemon

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestCompatLibraryPolicyMinVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.30.0", false, true},
		{"0.30.9", false, true},
		{"0.31.0", true, true},
		{"0.31.0+dev", true, true},
		{"v0.31.4", true, true},
		{"0.32.0", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"unparseable", false, false},
	}
	for _, tc := range cases {
		supported, known := LibraryPolicyVersionSupported(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("LibraryPolicyVersionSupported(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}

func TestCompatLibraryPromotionTelemetryMinVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.30.0", false, true},
		{"0.31.0", false, true},
		{"0.31.5+dev", false, true},
		{"0.32.0", true, true},
		{"0.32.0+dev", true, true},
		{"v0.33.1", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"garbage", false, false},
	}
	for _, tc := range cases {
		supported, known := LibraryPromotionTelemetryVersionSupported(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("LibraryPromotionTelemetryVersionSupported(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}

type m37LibraryDaemonMock struct {
	pbv1.UnimplementedDaemonServiceServer

	mu       sync.Mutex
	requests []*pbv1.SetLibraryConfigRequest
	err      error
}

func (m *m37LibraryDaemonMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.32.0",
		UserId:            "user-m37",
		NodePeerId:        "12D3KooWM37Node",
		DeviceName:        "m37-box",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *m37LibraryDaemonMock) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *m37LibraryDaemonMock) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{
		LibraryDir:       "/tmp/lib",
		ActiveLibraryDir: "/tmp/lib",
		MarkerState:      "ok",
	}, nil
}

func (m *m37LibraryDaemonMock) SetLibraryConfig(_ context.Context, req *pbv1.SetLibraryConfigRequest) (*pbv1.SetLibraryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, proto.Clone(req).(*pbv1.SetLibraryConfigRequest))
	if m.err != nil {
		return nil, m.err
	}
	dir := req.GetLibraryDir()
	if dir == "" {
		dir = "/tmp/lib"
	}
	return &pbv1.SetLibraryConfigResponse{
		Persisted: true,
		Config: &pbv1.GetLibraryConfigResponse{
			LibraryDir:               dir,
			ActiveLibraryDir:         "/tmp/lib",
			MarkerState:              "ok",
			Policy:                   proto.Clone(req.GetPolicy()).(*pbv1.LibraryPromotionPolicy),
			AutoCacheBudgetAuthority: "library",
			AutoCacheMaxTotalBytes:   req.GetPolicy().GetAutoPromoteMaxTotalBytes(),
			PolicyRestartRequired:    false,
		},
	}, nil
}

func (m *m37LibraryDaemonMock) lastRequest(t *testing.T) *pbv1.SetLibraryConfigRequest {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.requests) == 0 {
		t.Fatal("expected at least one SetLibraryConfig request")
	}
	return m.requests[len(m.requests)-1]
}

func startM37DaemonClient(t *testing.T, mock *m37LibraryDaemonMock) *Client {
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
	t.Fatal("daemon client never connected and probed")
	return nil
}

func TestUpdateLibraryConfigModesAndSetLibraryConfigCompat(t *testing.T) {
	mock := &m37LibraryDaemonMock{}
	client := startM37DaemonClient(t, mock)
	ctx := context.Background()

	policy := &pbv1.LibraryPromotionPolicy{
		AutoPromote:               true,
		AutoPromoteOrigins:        []string{"debrid", "external"},
		AutoPromoteMaxFileBytes:   128 << 20,
		AutoPromoteMaxAlbumBytes:  512 << 20,
		AutoPromoteMaxTotalBytes:  10 << 30,
		AutoPromoteMinFreeBytes:   2 << 30,
		AutoPromoteMinFreePercent: 10,
		AutoPromotePinKind:        "auto_cache",
	}

	// 1. Policy-only update sets AcceptRelocation=false and sends Policy.
	resp, err := client.UpdateLibraryConfig(ctx, LibraryConfigUpdate{Policy: policy})
	if err != nil {
		t.Fatalf("UpdateLibraryConfig policy-only: %v", err)
	}
	if !resp.GetPersisted() {
		t.Fatalf("expected persisted=true")
	}
	req := mock.lastRequest(t)
	if req.GetLibraryDir() != "" || req.GetAcceptRelocation() {
		t.Fatalf("policy-only request had dir=%q accept=%v", req.GetLibraryDir(), req.GetAcceptRelocation())
	}
	if !proto.Equal(req.GetPolicy(), policy) {
		t.Fatalf("policy mismatch: got %+v want %+v", req.GetPolicy(), policy)
	}

	// 2. Dir-only update trims whitespace, sets AcceptRelocation=true, nil Policy.
	if _, err := client.UpdateLibraryConfig(ctx, LibraryConfigUpdate{LibraryDir: "  /mnt/music-lib  "}); err != nil {
		t.Fatalf("UpdateLibraryConfig dir-only: %v", err)
	}
	req = mock.lastRequest(t)
	if req.GetLibraryDir() != "/mnt/music-lib" || !req.GetAcceptRelocation() || req.GetPolicy() != nil {
		t.Fatalf("dir-only request mismatch: %+v", req)
	}

	// 3. Combined update sets both dir (with AcceptRelocation=true) and Policy.
	if _, err := client.UpdateLibraryConfig(ctx, LibraryConfigUpdate{LibraryDir: "/mnt/combined", Policy: policy}); err != nil {
		t.Fatalf("UpdateLibraryConfig combined: %v", err)
	}
	req = mock.lastRequest(t)
	if req.GetLibraryDir() != "/mnt/combined" || !req.GetAcceptRelocation() || !proto.Equal(req.GetPolicy(), policy) {
		t.Fatalf("combined request mismatch: %+v", req)
	}

	// 4. Legacy SetLibraryConfig delegates cleanly with AcceptRelocation=true.
	if _, err := client.SetLibraryConfig(ctx, "/mnt/legacy-set"); err != nil {
		t.Fatalf("SetLibraryConfig: %v", err)
	}
	req = mock.lastRequest(t)
	if req.GetLibraryDir() != "/mnt/legacy-set" || !req.GetAcceptRelocation() || req.GetPolicy() != nil {
		t.Fatalf("SetLibraryConfig request mismatch: %+v", req)
	}

	// 5. Unimplemented maps through libraryError to FeatureUnsupportedError.
	mock.mu.Lock()
	mock.err = status.Error(codes.Unimplemented, "unsupported")
	mock.mu.Unlock()
	if _, err := client.UpdateLibraryConfig(ctx, LibraryConfigUpdate{Policy: policy}); err == nil {
		t.Fatal("expected error on Unimplemented")
	} else if _, ok := IsFeatureUnsupported(err); !ok {
		t.Fatalf("expected FeatureUnsupportedError, got %T (%v)", err, err)
	}
}
