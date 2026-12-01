package daemon

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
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
		Version:             m.version,
		UptimeSeconds:       120,
		UserId:              "user-local-1",
		NodePeerId:          "12D3KooWTestPeer",
		DeviceName:          "workstation",
		HttpStreamBaseUrl:   m.streamBase,
		GroupCount:          uint32(len(m.groups)),
		ActivePrivateSwarms: 1,
		ActivePublicSwarms:  2,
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
	client.UpdateConfig("unix://"+sockPath, "http://127.0.0.1:19999")
	if gotURL := client.BuildStreamURL("http://127.0.0.1:17420/stream/grp-priv/abcdef01", "grp-priv", "abcdef01"); gotURL != "http://127.0.0.1:19999/stream/grp-priv/abcdef01" {
		t.Fatalf("BuildStreamURL override = %q", gotURL)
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

	mock.mu.Lock()
	watches := mock.watchCount
	mock.mu.Unlock()
	if watches < 2 {
		t.Fatalf("expected WatchEvents to re-subscribe on reconnect, got watchCount=%d", watches)
	}
}
