package daemon

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type mockDaemonServer struct {
	pbv1.UnimplementedDaemonServiceServer

	mu         sync.Mutex
	version    string
	streamBase string
	groups     []*pbv1.GroupSummary
	hits       []*pbv1.SearchHit
	events     []*pbv1.WatchEvent
	watchCount int
	guard      bool
}

func (m *mockDaemonServer) Ping(_ context.Context, _ *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.PingResponse{Version: m.version, UptimeSeconds: 42}, nil
}

func (m *mockDaemonServer) GetNodeStatus(_ context.Context, _ *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetNodeStatusResponse{
		Version:                m.version,
		UptimeSeconds:          120,
		UserId:                 "user-local-1",
		NodePeerId:             "12D3KooWTestPeer",
		DeviceName:             "workstation",
		HttpStreamBaseUrl:      m.streamBase,
		GroupCount:             uint32(len(m.groups)),
		ActivePrivateSwarms:    1,
		ActivePublicSwarms:     2,
		TrackerGroupMergeGuard: m.guard,
	}, nil
}

func (m *mockDaemonServer) ListGroups(_ context.Context, _ *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListGroupsResponse{Groups: m.groups}, nil
}

func (m *mockDaemonServer) Search(_ context.Context, req *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.SearchResponse{Hits: m.hits}, nil
}

func (m *mockDaemonServer) GetSwarmHealth(_ context.Context, req *pbv1.GetSwarmStatusRequest) (*pbv1.GetSwarmStatusResponse, error) {
	return &pbv1.GetSwarmStatusResponse{
		Status: &pbv1.SwarmStatus{
			GroupId:          req.GetGroupId(),
			InfoHashV2Hex:    req.GetInfoHashV2Hex(),
			SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			ClientPlane:      "private",
			ConnectedSeeders: 4,
			ActivePeers:      5,
			Complete:         true,
			IsSeeding:        true,
		},
	}, nil
}

func (m *mockDaemonServer) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	m.mu.Lock()
	m.watchCount++
	evs := append([]*pbv1.WatchEvent(nil), m.events...)
	m.mu.Unlock()

	for _, ev := range evs {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockDaemonServer) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	ih := req.GetInfoHash()
	if ih == "" {
		ih = "0123456789abcdef0123456789abcdef01234567"
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    ih,
		TorrentName: "Discovery (FLAC)",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "Discovery/cover.jpg", SizeBytes: 120000},
			{FileIndex: 1, Path: "Discovery/01 - One More Time.flac", SizeBytes: 38000000},
		},
	}, nil
}

func (m *mockDaemonServer) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	ih := req.GetInfoHash()
	if ih == "" {
		ih = "0123456789abcdef0123456789abcdef01234567"
	}
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  ih,
		FileIndex: req.GetFileIndex(),
		FilePath:  "Discovery/01 - One More Time.flac",
		SizeBytes: 38000000,
		MimeType:  "audio/flac",
		StreamUrl: "http://127.0.0.1:17420/stream/external/" + ih + "/1",
		SwarmStats: &pbv1.SwarmStats{
			Seeders:  18,
			Leechers: 3,
			Peers:    21,
		},
	}, nil
}

func startMockGRPC(t *testing.T, network, addr string, srv *mockDaemonServer) (*grpc.Server, net.Listener) {
	t.Helper()
	if network == "unix" {
		_ = os.Remove(addr)
	}
	lis, err := net.Listen(network, addr)
	if err != nil {
		t.Fatalf("listen %s %s: %v", network, addr, err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() {
		_ = gSrv.Serve(lis)
	}()
	return gSrv, lis
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestDaemonClientUnixSocketAndWatchEvents(t *testing.T) {
	t.Parallel()

	sockPath := filepath.Join(t.TempDir(), "peerpolis.sock")
	mock := &mockDaemonServer{
		version:    "0.5.0-test",
		streamBase: "http://127.0.0.1:17420",
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-priv", Name: "Vinyl Club", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE},
		},
		hits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-priv",
				GroupName:       "Vinyl Club",
				PiecesRootHex:   "abcdef01",
				FileName:        "01 - Track.flac",
				StreamUrl:       "http://127.0.0.1:17420/stream/grp-priv/abcdef01",
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				Tags:            map[string]string{"artist": "Daft Punk", "title": "One More Time"},
			},
		},
		events: []*pbv1.WatchEvent{
			{
				Kind:      pbv1.WatchEventKind_WATCH_EVENT_KIND_SWARM_PROGRESS,
				GroupId:   "grp-priv",
				Timestamp: 1700000000,
				SwarmStatus: &pbv1.SwarmStatus{
					GroupId:          "grp-priv",
					InfoHashV2Hex:    "ihv2-1",
					SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
					ConnectedSeeders: 7,
					ActivePeers:      9,
				},
			},
		},
	}

	gSrv, _ := startMockGRPC(t, "unix", sockPath, mock)
	defer gSrv.Stop()

	var (
		mu            sync.Mutex
		statusEvents  []DaemonStatus
		watchPayloads []WatchEventPayload
	)

	client := NewClient(ClientOptions{
		GRPCAddr:       "unix://" + sockPath,
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		OnEvent: func(eventType string, payload any) {
			mu.Lock()
			defer mu.Unlock()
			switch eventType {
			case "daemon.status":
				if st, ok := payload.(DaemonStatus); ok {
					statusEvents = append(statusEvents, st)
				}
			case "daemon.event":
				if ev, ok := payload.(WatchEventPayload); ok {
					watchPayloads = append(watchPayloads, ev)
				}
			}
		},
	})
	client.Start(context.Background())
	defer client.Close()

	waitForCondition(t, 3*time.Second, "unix daemon connection", func() bool {
		return client.IsConnected()
	})

	st := client.Status()
	if st.Version != "0.5.0-test" || st.UserID != "user-local-1" || st.StreamBaseURL != "http://127.0.0.1:17420" {
		t.Fatalf("unexpected daemon status: %+v", st)
	}

	groups, err := client.ListGroups(context.Background())
	if err != nil || len(groups) != 1 || groups[0].GetGroupId() != "grp-priv" {
		t.Fatalf("ListGroups unexpected: groups=%v err=%v", groups, err)
	}

	hits, err := client.Search(context.Background(), &pbv1.SearchRequest{Query: "One More Time", MimeTypePrefix: "audio/"})
	if err != nil || len(hits) != 1 || hits[0].GetPiecesRootHex() != "abcdef01" {
		t.Fatalf("Search unexpected: hits=%v err=%v", hits, err)
	}

	swarm, err := client.GetSwarmHealth(context.Background(), "grp-priv", "ihv2-1")
	if err != nil || !swarm.GetComplete() || swarm.GetConnectedSeeders() != 4 {
		t.Fatalf("GetSwarmHealth unexpected: swarm=%v err=%v", swarm, err)
	}

	// Verify WatchEvents push delivery.
	waitForCondition(t, 3*time.Second, "WatchEvents swarm_progress delivery", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(watchPayloads) >= 1
	})

	mu.Lock()
	gotEv := watchPayloads[0]
	gotStatuses := len(statusEvents)
	mu.Unlock()
	if gotEv.Kind != "swarm_progress" || gotEv.SwarmStatus == nil || gotEv.SwarmStatus.ConnectedSeeders != 7 {
		t.Fatalf("unexpected WatchEvent payload: %+v", gotEv)
	}
	if gotStatuses == 0 {
		t.Fatal("expected daemon.status events")
	}

	// Verify BuildStreamURL direct, fallback, and override behavior.
	if gotURL := client.BuildStreamURL("", "grp-priv", "abcdef01"); gotURL != "http://127.0.0.1:17420/stream/grp-priv/abcdef01" {
		t.Fatalf("BuildStreamURL fallback = %q", gotURL)
	}

	// Verify InspectExternalTorrent & OpenExternalPublicStream live gRPC round-trips.
	if !client.SupportsExternalStreams() {
		t.Fatal("expected SupportsExternalStreams() == true")
	}
	inspectResp, err := client.InspectExternalTorrent(context.Background(), &pbv1.InspectExternalTorrentRequest{
		InfoHash:  "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		TimeoutMs: 5000,
	})
	if err != nil || len(inspectResp.GetFiles()) != 2 || inspectResp.GetTorrentName() != "Discovery (FLAC)" {
		t.Fatalf("InspectExternalTorrent unexpected: resp=%+v err=%v", inspectResp, err)
	}
	openResp, err := client.OpenExternalPublicStream(context.Background(), &pbv1.OpenExternalPublicStreamRequest{
		InfoHash:  "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		FileIndex: 1,
	})
	if err != nil || openResp.GetStreamUrl() != "http://127.0.0.1:17420/stream/external/deadbeefdeadbeefdeadbeefdeadbeefdeadbeef/1" || openResp.GetSwarmStats().GetSeeders() != 18 {
		t.Fatalf("OpenExternalPublicStream unexpected: resp=%+v err=%v", openResp, err)
	}

	client.UpdateConfig("unix://"+sockPath, "http://127.0.0.1:19999")
	if gotURL := client.BuildStreamURL("http://127.0.0.1:17420/stream/grp-priv/abcdef01", "grp-priv", "abcdef01"); gotURL != "http://127.0.0.1:19999/stream/grp-priv/abcdef01" {
		t.Fatalf("BuildStreamURL override = %q", gotURL)
	}
	openOverrideResp, err := client.OpenExternalPublicStream(context.Background(), &pbv1.OpenExternalPublicStreamRequest{
		InfoHash:  "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		FileIndex: 1,
	})
	if err != nil || openOverrideResp.GetStreamUrl() != "http://127.0.0.1:19999/stream/external/deadbeefdeadbeefdeadbeefdeadbeefdeadbeef/1" {
		t.Fatalf("OpenExternalPublicStream override unexpected: resp=%+v err=%v", openOverrideResp, err)
	}
}

func TestDaemonClientLoopbackTCPAndReconnectAfterRestart(t *testing.T) {
	t.Parallel()

	mock := &mockDaemonServer{
		version:    "0.5.0-v1",
		streamBase: "http://127.0.0.1:17420",
		events: []*pbv1.WatchEvent{
			{
				Kind:      pbv1.WatchEventKind_WATCH_EVENT_KIND_GROUP_EVENT,
				GroupId:   "grp-1",
				Timestamp: 1700000001,
			},
		},
	}

	gSrv1, lis1 := startMockGRPC(t, "tcp", "127.0.0.1:0", mock)
	addr := lis1.Addr().String()

	client := NewClient(ClientOptions{
		GRPCAddr:         addr,
		InitialBackoff:   25 * time.Millisecond,
		MaxBackoff:       100 * time.Millisecond,
		DialCheckTimeout: 500 * time.Millisecond,
	})
	client.Start(context.Background())
	defer client.Close()

	waitForCondition(t, 3*time.Second, "initial TCP connection", func() bool {
		return client.IsConnected() && client.Status().Version == "0.5.0-v1"
	})
	waitForCondition(t, 3*time.Second, "initial WatchEvents subscription", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return mock.watchCount >= 1
	})

	// Stop server to simulate peerpolisd crash/restart.
	gSrv1.Stop()

	waitForCondition(t, 3*time.Second, "disconnect detection", func() bool {
		return !client.IsConnected()
	})

	// Restart mock server on the exact same TCP port with updated version.
	mock.mu.Lock()
	mock.version = "0.5.0-v2"
	mock.mu.Unlock()
	gSrv2, _ := startMockGRPC(t, "tcp", addr, mock)
	defer gSrv2.Stop()

	waitForCondition(t, 3*time.Second, "automatic reconnect to restarted server", func() bool {
		return client.IsConnected() && client.Status().Version == "0.5.0-v2"
	})

	waitForCondition(t, 3*time.Second, "WatchEvents re-subscription on reconnect", func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return mock.watchCount >= 2
	})
}

func TestDaemonClientAutoDiscoveryFallbackAndFailover(t *testing.T) {
	t.Parallel()

	// Allocate and immediately close a TCP port to simulate an unreachable default TCP endpoint.
	closedLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp tcp: %v", err)
	}
	closedTCPAddr := closedLis.Addr().String()
	_ = closedLis.Close()

	// Create a stale Unix socket file (bound then unlinked? No, closed while keeping file?
	// Note: Go's net.UnixListener unlinks on Close unless SetUnlinkOnClose(false).)
	sockDir, err := os.MkdirTemp("", "pp-auto-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	missingSock := filepath.Join(sockDir, "missing.sock")
	staleSock := filepath.Join(sockDir, "stale.sock")
	staleRawLis, err := net.Listen("unix", staleSock)
	if err != nil {
		t.Fatalf("listen stale unix: %v", err)
	}
	staleRawLis.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = staleRawLis.Close()

	liveSockA := filepath.Join(sockDir, "node-a.sock")
	mockA := &mockDaemonServer{
		version:    "0.6.0-node-a",
		streamBase: "http://127.0.0.1:17420",
	}
	gSrvA, _ := startMockGRPC(t, "unix", liveSockA, mockA)
	defer gSrvA.Stop()

	liveSockB := filepath.Join(sockDir, "node-b.sock")
	mockB := &mockDaemonServer{
		version:    "0.6.0-node-b",
		streamBase: "http://127.0.0.1:17429",
	}

	var (
		candMu     sync.RWMutex
		candidates = []string{
			"unix://" + missingSock,
			closedTCPAddr,
			"unix://" + staleSock,
			"unix://" + liveSockA,
		}
	)

	client := NewClient(ClientOptions{
		GRPCAddr: "", // Auto-Discovery mode
		Discoverer: func() []string {
			candMu.RLock()
			defer candMu.RUnlock()
			return append([]string(nil), candidates...)
		},
		InitialBackoff:   25 * time.Millisecond,
		MaxBackoff:       100 * time.Millisecond,
		DialCheckTimeout: 500 * time.Millisecond,
	})
	client.Start(context.Background())
	defer client.Close()

	// Must skip missing socket, closed TCP port, and stale socket quickly and connect to liveSockA.
	waitForCondition(t, 3*time.Second, "auto-discovery connection to node-a", func() bool {
		return client.IsConnected() && client.Status().Version == "0.6.0-node-a"
	})
	if gotAddr := client.Status().GRPCAddr; gotAddr != "unix://"+liveSockA {
		t.Fatalf("auto-discovered GRPCAddr = %q, want %q", gotAddr, "unix://"+liveSockA)
	}

	// Stop node-a and start node-b on a different socket; Auto-Discovery must fail over seamlessly.
	gSrvA.Stop()
	gSrvB, _ := startMockGRPC(t, "unix", liveSockB, mockB)
	defer gSrvB.Stop()

	candMu.Lock()
	candidates = []string{
		"unix://" + missingSock,
		"unix://" + liveSockB,
	}
	candMu.Unlock()

	waitForCondition(t, 3*time.Second, "auto-discovery failover to node-b", func() bool {
		return client.IsConnected() && client.Status().Version == "0.6.0-node-b"
	})
	if gotAddr := client.Status().GRPCAddr; gotAddr != "unix://"+liveSockB {
		t.Fatalf("failover GRPCAddr = %q, want %q", gotAddr, "unix://"+liveSockB)
	}
}

func TestDaemonClientSwitchFromExplicitBackToAutoDiscovery(t *testing.T) {
	t.Parallel()

	sockDir, err := os.MkdirTemp("", "pp-sw-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	unreachableSock := filepath.Join(sockDir, "does-not-exist.sock")
	liveSock := filepath.Join(sockDir, "live.sock")
	mock := &mockDaemonServer{
		version:    "0.6.0-auto",
		streamBase: "http://127.0.0.1:17420",
	}
	gSrv, _ := startMockGRPC(t, "unix", liveSock, mock)
	defer gSrv.Stop()

	client := NewClient(ClientOptions{
		GRPCAddr: "unix://" + unreachableSock, // Explicit broken address
		Discoverer: func() []string {
			return []string{"unix://" + liveSock}
		},
		InitialBackoff:   25 * time.Millisecond,
		MaxBackoff:       100 * time.Millisecond,
		DialCheckTimeout: 300 * time.Millisecond,
	})
	client.Start(context.Background())
	defer client.Close()

	// Explicit mode must NOT connect to liveSock while pinned to unreachableSock.
	time.Sleep(100 * time.Millisecond)
	if client.IsConnected() {
		t.Fatal("expected explicit mode to stay disconnected while pinned to unreachable socket")
	}

	// Clearing address back to "" switches into Auto-Discovery mode and connects immediately.
	empty := ""
	client.ReconnectMode(&empty, nil)

	waitForCondition(t, 3*time.Second, "switch back to auto-discovery", func() bool {
		return client.IsConnected() && client.Status().GRPCAddr == "unix://"+liveSock
	})
}
