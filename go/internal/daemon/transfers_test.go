package daemon

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type transferMockServer struct {
	pbv1.UnimplementedDaemonServiceServer
	sent bool
}

func (m *transferMockServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.10.0-dev"}, nil
}

func (m *transferMockServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.10.0-dev"}, nil
}

func (m *transferMockServer) GetTransferStatus(context.Context, *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error) {
	return &pbv1.GetTransferStatusResponse{Transfers: []*pbv1.TransferStatus{{
		TransferId: "seed-transfer", InfoHash: "abc", FileIndex: 1, State: pbv1.TransferState_TRANSFER_STATE_BUFFERING,
	}}}, nil
}

func (m *transferMockServer) WatchTransfers(_ *pbv1.WatchTransfersRequest, stream pbv1.DaemonService_WatchTransfersServer) error {
	if !m.sent {
		m.sent = true
		_ = stream.Send(&pbv1.TransferStatusEvent{
			Kind: pbv1.TransferEventKind_TRANSFER_EVENT_KIND_STATE_CHANGED,
			Status: &pbv1.TransferStatus{
				TransferId: "seed-transfer", InfoHash: "abc", FileIndex: 1,
				State:      pbv1.TransferState_TRANSFER_STATE_STREAMING,
				TotalBytes: 10 << 20, BufferReadyBytes: 5 << 20,
			},
		})
	}
	<-stream.Context().Done()
	return nil
}

func TestTransferWatcherSeedsAndForwardsEvents(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &transferMockServer{})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	defer func() { _ = client.Close() }()

	var mu sync.Mutex
	var eventTypes []string
	watcher := NewTransferWatcher(client, nil, func(eventType string, _ any) {
		mu.Lock()
		eventTypes = append(eventTypes, eventType)
		mu.Unlock()
	})
	watcher.Start(ctx)
	defer watcher.Stop()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, ok := watcher.StatusFor("seed-transfer"); ok && st.GetState() == pbv1.TransferState_TRANSFER_STATE_STREAMING {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	st, ok := watcher.StatusFor("seed-transfer")
	if !ok || st.GetState() != pbv1.TransferState_TRANSFER_STATE_STREAMING {
		t.Fatalf("transfer snapshot missing/streaming: %+v ok=%v", st, ok)
	}
	if len(watcher.Snapshot("")) == 0 {
		t.Fatal("snapshot should contain the transfer")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(eventTypes) == 0 || eventTypes[0] != "debrid.transfer.updated" {
		t.Fatalf("unexpected events: %v", eventTypes)
	}
}

func (m *transferMockServer) CloseTransfer(_ context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error) {
	return &pbv1.CloseTransferResponse{InfoHash: req.GetInfoHash(), ClosedTransferIds: []string{"external:abc:1"}, ClosedCount: 1}, nil
}

type noCloseMock struct {
	pbv1.UnimplementedDaemonServiceServer
}

func (m *noCloseMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.9.0"}, nil
}

func (m *noCloseMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.9.0"}, nil
}

func TestCloseTransferWrapperSuccessAndUnsupported(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &transferMockServer{})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	client := NewClient(ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	defer func() { _ = client.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !client.IsConnected() {
		time.Sleep(20 * time.Millisecond)
	}
	if !client.IsConnected() {
		t.Fatal("client did not connect")
	}
	resp, err := client.CloseTransfer(ctx, &pbv1.CloseTransferRequest{InfoHash: "abc"})
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	if resp.GetClosedCount() != 1 || resp.GetInfoHash() != "abc" {
		t.Fatalf("resp = %+v", resp)
	}

	// A daemon that does not implement CloseTransfer must surface the sentinel.
	lis2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen2: %v", err)
	}
	gSrv2 := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv2, &noCloseMock{})
	go func() { _ = gSrv2.Serve(lis2) }()
	defer gSrv2.Stop()
	old := NewClient(ClientOptions{GRPCAddr: lis2.Addr().String(), InitialBackoff: 20 * time.Millisecond})
	old.Start(ctx)
	defer func() { _ = old.Close() }()
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !old.IsConnected() {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := old.CloseTransfer(ctx, &pbv1.CloseTransferRequest{InfoHash: "abc"}); !errors.Is(err, ErrCloseTransferUnsupported) {
		t.Fatalf("unsupported err = %v", err)
	}
}
