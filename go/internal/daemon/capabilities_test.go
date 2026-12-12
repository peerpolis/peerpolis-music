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

type capsMockServer struct {
	pbv1.UnimplementedDaemonServiceServer
	version       string
	unimplemented map[string]bool
	openRequests  []*pbv1.OpenDebridPublicStreamRequest
}

func (s *capsMockServer) reportedVersion() string {
	if s.version != "" {
		return s.version
	}
	return "0.10.0-dev"
}

func (s *capsMockServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: s.reportedVersion()}, nil
}

func (s *capsMockServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: s.reportedVersion(), UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (s *capsMockServer) InspectExternalTorrent(context.Context, *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	if s.unimplemented["external"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return nil, status.Error(codes.InvalidArgument, "magnet_uri or info_hash is required")
}

func (s *capsMockServer) GetTransferStatus(context.Context, *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error) {
	if s.unimplemented["transfers"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return &pbv1.GetTransferStatusResponse{}, nil
}

func (s *capsMockServer) OpenDebridPublicStream(_ context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	s.openRequests = append(s.openRequests, req)
	if s.unimplemented["debrid"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return nil, status.Error(codes.InvalidArgument, "https_url is required")
}

func (s *capsMockServer) ListGlobalShareMounts(context.Context, *pbv1.ListGlobalShareMountsRequest) (*pbv1.ListGlobalShareMountsResponse, error) {
	if s.unimplemented["global_shares"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return &pbv1.ListGlobalShareMountsResponse{}, nil
}

func (s *capsMockServer) GetStorageConfig(context.Context, *pbv1.GetStorageConfigRequest) (*pbv1.GetStorageConfigResponse, error) {
	if s.unimplemented["storage"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	return &pbv1.GetStorageConfigResponse{StoreUuid: "store"}, nil
}

func (s *capsMockServer) GetDebridSourceInfo(context.Context, *pbv1.GetDebridSourceInfoRequest) (*pbv1.GetDebridSourceInfoResponse, error) {
	if s.unimplemented["debrid_source"] {
		return nil, status.Error(codes.Unimplemented, "not implemented")
	}
	// A Core M18 daemon answers this RPC even while the role is disabled; that is
	// exactly the signal the capability probe needs.
	return &pbv1.GetDebridSourceInfoResponse{Enabled: false, Policy: "off"}, nil
}

func TestCapabilitiesProbeMapsUnimplementedCachedAndReset(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	mock := &capsMockServer{unimplemented: map[string]bool{"storage": true}}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	defer func() { _ = client.Close() }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	caps := client.Capabilities()
	if !caps.Probed {
		t.Fatal("capabilities were never probed")
	}
	if !caps.Supports(FeatureExternalStreams) || !caps.Supports(FeatureTransfers) || !caps.Supports(FeatureDebrid) || !caps.Supports(FeatureGlobalShares) {
		t.Fatalf("expected supported features, got %+v", caps.Features)
	}
	if caps.Supports(FeatureStorageConfig) {
		t.Fatal("storage_config should be unsupported when the daemon returns Unimplemented")
	}
	if !client.SupportsExternalStreams() {
		t.Fatal("cached SupportsExternalStreams should be true")
	}
	if len(mock.openRequests) == 0 {
		t.Fatal("debrid probe was not sent")
	}
	for _, req := range mock.openRequests {
		if strings.TrimSpace(req.GetHttpsUrl()) != "" || strings.TrimSpace(req.GetInfoHash()) != "" {
			t.Fatal("debrid probe must not carry an https_url or info hash")
		}
	}

	client.setDisconnectedStatus(StateDisconnected, lis.Addr().String(), "test disconnect")
	if client.SupportsExternalStreams() {
		t.Fatal("disconnect must reset the capability cache")
	}
	if client.Capabilities().Probed {
		t.Fatal("disconnect must clear the probed flag")
	}
	if client.Status().Compatibility.State != CompatStateDisconnected {
		t.Fatalf("disconnect must reset compatibility state, got %+v", client.Status().Compatibility)
	}
}

func TestCapabilitiesCompatibilityProbePrecedenceAndHints(t *testing.T) {
	t.Run("legacy_0_10_0_dev_probes_authoritative_generic_copy", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		mock := &capsMockServer{
			version:       "0.10.0-dev",
			unimplemented: map[string]bool{"storage": true},
		}
		gSrv := grpc.NewServer()
		pbv1.RegisterDaemonServiceServer(gSrv, mock)
		go func() { _ = gSrv.Serve(lis) }()
		defer gSrv.Stop()

		client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client.Start(ctx)
		defer func() { _ = client.Close() }()

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if client.IsConnected() && client.Capabilities().Probed {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}

		st := client.Status()
		if !st.Capabilities.Supports(FeatureGlobalShares) {
			t.Fatal("probe true must win even when daemon reports legacy 0.10.0-dev")
		}
		if st.CapabilityMessages[string(FeatureGlobalShares)] != "" {
			t.Fatalf("supported feature must have empty message, got %q", st.CapabilityMessages[string(FeatureGlobalShares)])
		}
		if strings.Contains(st.CapabilityMessages[string(FeatureStorageConfig)], "Connected peerpolisd reports") {
			t.Fatalf("legacy 0.10.0-dev must keep generic copy without version hint, got %q", st.CapabilityMessages[string(FeatureStorageConfig)])
		}
		if st.Compatibility.State != CompatStateLegacy || !st.Compatibility.Legacy {
			t.Fatalf("expected legacy compatibility state, got %+v", st.Compatibility)
		}
	})

	t.Run("known_old_version_adds_upgrade_hint", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		mock := &capsMockServer{
			version:       "0.11.0",
			unimplemented: map[string]bool{"global_shares": true, "storage": true},
		}
		gSrv := grpc.NewServer()
		pbv1.RegisterDaemonServiceServer(gSrv, mock)
		go func() { _ = gSrv.Serve(lis) }()
		defer gSrv.Stop()

		client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client.Start(ctx)
		defer func() { _ = client.Close() }()

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if client.IsConnected() && client.Capabilities().Probed {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}

		st := client.Status()
		// Core M38 appends remote_player, so the 0.11.0 daemon is missing nine features.
		if st.Compatibility.State != CompatStateLimited || len(st.Compatibility.MissingFeatures) != 9 {
			t.Fatalf("expected limited compatibility with 9 missing features, got %+v", st.Compatibility)
		}
		if !strings.Contains(st.CapabilityMessages[string(FeatureGlobalShares)], "requires peerpolisd 0.12.0 or newer") {
			t.Fatalf("expected version upgrade hint for 0.11.0 global_shares, got %q", st.CapabilityMessages[string(FeatureGlobalShares)])
		}
		if st.CapabilityMessages[string(FeatureDebrid)] != "" {
			t.Fatalf("supported debrid feature must have empty message, got %q", st.CapabilityMessages[string(FeatureDebrid)])
		}
	})
}
