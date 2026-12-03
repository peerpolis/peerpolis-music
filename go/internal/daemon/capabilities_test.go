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
	unimplemented map[string]bool
	openRequests  []*pbv1.OpenDebridPublicStreamRequest
}

func (s *capsMockServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.10.0-dev"}, nil
}

func (s *capsMockServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.10.0-dev", UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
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
}
