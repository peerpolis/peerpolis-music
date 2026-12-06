package daemon

import (
	"context"
	"net"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type mockReachabilityDaemon struct {
	pbv1.UnimplementedDaemonServiceServer
	request *pbv1.RunPortReachabilityTestRequest
	result  *pbv1.PortReachabilityTestResult
}

func (m *mockReachabilityDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.27.0", NodePeerId: "12D3KooWM251"}, nil
}

func (m *mockReachabilityDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockReachabilityDaemon) RunPortReachabilityTest(_ context.Context, req *pbv1.RunPortReachabilityTestRequest) (*pbv1.RunPortReachabilityTestResponse, error) {
	m.request = req
	return &pbv1.RunPortReachabilityTestResponse{Result: m.result}, nil
}

func TestRunPortReachabilityTestPassesRequestAndResult(t *testing.T) {
	t.Parallel()

	srv := &mockReachabilityDaemon{
		result: &pbv1.PortReachabilityTestResult{
			Verdict:           pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_OPEN,
			ProberPeerIdShort: "12D3KooW",
		},
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	client := NewClient(ClientOptions{
		GRPCAddr:       lis.Addr().String(),
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
	})
	client.Start(context.Background())
	defer client.Close()
	waitForCondition(t, 3*time.Second, "reachability mock daemon connect", func() bool { return client.IsConnected() })

	transports := []pbv1.PortReachabilityTransport{
		pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_LIBP2P_TCP,
		pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_PUBLIC_BT_TCP,
	}
	result, err := client.RunPortReachabilityTest(context.Background(), transports, 12000)
	if err != nil {
		t.Fatalf("RunPortReachabilityTest: %v", err)
	}
	if result.GetVerdict() != pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_OPEN ||
		result.GetProberPeerIdShort() != "12D3KooW" {
		t.Fatalf("result = %+v", result)
	}
	if got := srv.request.GetTransports(); len(got) != 2 ||
		got[0] != pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_LIBP2P_TCP ||
		got[1] != pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_PUBLIC_BT_TCP {
		t.Fatalf("request transports = %v", got)
	}
	if srv.request.GetTimeoutMs() != 12000 {
		t.Fatalf("request timeout_ms = %d", srv.request.GetTimeoutMs())
	}
}
