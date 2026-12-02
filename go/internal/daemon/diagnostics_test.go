package daemon

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type mockDiagnosticsDaemonServer struct {
	pbv1.UnimplementedDaemonServiceServer

	mu         sync.Mutex
	policy     *pbv1.BandwidthPolicy
	setCalls   int
	gcDryRuns  []bool
	auditCalls []string
}

func newMockDiagnosticsDaemonServer() *mockDiagnosticsDaemonServer {
	return &mockDiagnosticsDaemonServer{
		policy: &pbv1.BandwidthPolicy{
			UploadBps:            0,
			DownloadBps:          0,
			EffectiveUploadBps:   0,
			EffectiveDownloadBps: 0,
			ActiveWindowLabel:    "global",
			UpdatedAt:            1700020000,
		},
	}
}

func (m *mockDiagnosticsDaemonServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.8.0-diag-test",
		UserId:            "user-alice",
		NodePeerId:        "12D3KooWDiagNode",
		DeviceName:        "diag-box",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockDiagnosticsDaemonServer) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockDiagnosticsDaemonServer) GetBandwidthPolicy(context.Context, *pbv1.GetBandwidthPolicyRequest) (*pbv1.GetBandwidthPolicyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetBandwidthPolicyResponse{Policy: proto.Clone(m.policy).(*pbv1.BandwidthPolicy)}, nil
}

func (m *mockDiagnosticsDaemonServer) SetBandwidthPolicy(_ context.Context, req *pbv1.SetBandwidthPolicyRequest) (*pbv1.SetBandwidthPolicyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setCalls++
	pol := proto.Clone(req.GetPolicy()).(*pbv1.BandwidthPolicy)
	pol.EffectiveUploadBps = pol.GetUploadBps()
	pol.EffectiveDownloadBps = pol.GetDownloadBps()
	pol.ActiveWindowLabel = "global"
	if len(pol.GetSchedules()) > 0 && pol.GetSchedules()[0].GetLabel() != "" {
		pol.ActiveWindowLabel = pol.GetSchedules()[0].GetLabel()
	}
	pol.UpdatedAt = 1700020100
	m.policy = pol
	return &pbv1.SetBandwidthPolicyResponse{Policy: proto.Clone(pol).(*pbv1.BandwidthPolicy)}, nil
}

func (m *mockDiagnosticsDaemonServer) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	m.mu.Lock()
	pol := proto.Clone(m.policy).(*pbv1.BandwidthPolicy)
	m.mu.Unlock()
	return &pbv1.GetDiagnosticsResponse{
		NatReachability:          pbv1.NATReachability_NAT_REACHABILITY_RELAYED,
		ActiveRelayAddrs:         []string{"/ip4/203.0.113.10/udp/4001/quic-v1/p2p/12D3KooWRelay1/p2p-circuit"},
		DcutrUpgradesTotal:       7,
		DhtRoutingTableSize:      48,
		DhtAvgLookupMs:           62.5,
		UltrapeerHitRate:         0.84,
		StreamCacheBytes:         128 * 1024 * 1024,
		GroupPoolBytes:           2 * 1024 * 1024 * 1024,
		LastGcAt:                 1700020010,
		LastGcReclaimedBytes:     40 * 1024 * 1024,
		LastAuditAt:              1700020020,
		LastAuditCorruptedChunks: 1,
		LastAuditRepairedChunks:  1,
		ActiveSwarms: []*pbv1.SwarmBottleneckSummary{
			{
				GroupId:          "grp-vinyl",
				InfoHashV2Hex:    "aabbccddeeff00112233445566778899",
				SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				ClientPlane:      "private",
				ActivePeers:      6,
				ConnectedSeeders: 4,
				UploadRateBps:    256000,
				DownloadRateBps:  512000,
				TotalBytes:       50000000,
				CompletedBytes:   25000000,
				Bottleneck:       "healthy",
			},
		},
		BandwidthPolicy: pol,
		HeadlessSeedbox: false,
		MetricsAddr:     "127.0.0.1:17422",
	}, nil
}

func (m *mockDiagnosticsDaemonServer) RunStorageGC(_ context.Context, req *pbv1.RunStorageGCRequest) (*pbv1.RunStorageGCResponse, error) {
	m.mu.Lock()
	m.gcDryRuns = append(m.gcDryRuns, req.GetDryRun())
	m.mu.Unlock()
	return &pbv1.RunStorageGCResponse{
		CompletedAt:      1700020500,
		ReclaimedBytes:   16 * 1024 * 1024,
		ReclaimedFiles:   5,
		StreamCacheBytes: 112 * 1024 * 1024,
		GroupPoolBytes:   2 * 1024 * 1024 * 1024,
	}, nil
}

func (m *mockDiagnosticsDaemonServer) RunIntegrityAudit(_ context.Context, req *pbv1.RunIntegrityAuditRequest) (*pbv1.RunIntegrityAuditResponse, error) {
	m.mu.Lock()
	m.auditCalls = append(m.auditCalls, req.GetGroupId())
	m.mu.Unlock()
	repaired := uint64(2)
	if req.GetSkipRepair() {
		repaired = 0
	}
	return &pbv1.RunIntegrityAuditResponse{
		CompletedAt:        1700020600,
		FilesChecked:       42,
		ChunksChecked:      1200,
		CorruptedChunks:    2,
		RepairedChunks:     repaired,
		UnrepairableChunks: 0,
	}, nil
}

func TestValidateBandwidthPolicyAndDiagnosticsRPCs(t *testing.T) {
	t.Parallel()

	srv := newMockDiagnosticsDaemonServer()
	sockPath := filepath.Join(t.TempDir(), "diag.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	client := NewClient(ClientOptions{
		GRPCAddr:       "unix://" + sockPath,
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
	})
	client.Start(context.Background())
	defer client.Close()

	waitForCondition(t, 3*time.Second, "diag mock daemon connect", func() bool { return client.IsConnected() })
	ctx := context.Background()

	// 1. Local validation rejects below-floor non-zero upload caps & invalid schedules BEFORE calling gRPC.
	for _, bad := range []*pbv1.BandwidthPolicy{
		{UploadBps: 1},
		{UploadBps: MinUploadCapBytesPerSec - 1},
		{
			UploadBps: 0,
			Schedules: []*pbv1.BandwidthWindow{
				{StartMinute: 540, EndMinute: 1080, UploadBps: 8192},
			},
		},
		{
			Schedules: []*pbv1.BandwidthWindow{
				{StartMinute: 1440, EndMinute: 360},
			},
		},
		{
			Schedules: []*pbv1.BandwidthWindow{
				{StartMinute: 600, EndMinute: 600},
			},
		},
		{
			Schedules: []*pbv1.BandwidthWindow{
				{DaysOfWeek: []uint32{7}, StartMinute: 540, EndMinute: 1080},
			},
		},
	} {
		if _, err := client.SetBandwidthPolicy(ctx, bad); err == nil {
			t.Fatalf("expected SetBandwidthPolicy to reject invalid policy %+v", bad)
		}
	}
	if err := ValidateBandwidthPolicy(&pbv1.BandwidthPolicy{UploadBps: 4096}); !errors.Is(err, ErrUploadFloorViolation) {
		t.Fatalf("expected ErrUploadFloorViolation, got %v", err)
	}
	srv.mu.Lock()
	if srv.setCalls != 0 {
		t.Fatalf("expected 0 RPC calls for rejected policies, got %d", srv.setCalls)
	}
	srv.mu.Unlock()

	// 2. Valid policies: 0 (unlimited) + non-zero >= 16 KiB/s + overnight wrap-around window (23:00-06:00).
	pol, err := client.GetBandwidthPolicy(ctx)
	if err != nil || pol.GetActiveWindowLabel() != "global" {
		t.Fatalf("GetBandwidthPolicy unexpected: %+v err=%v", pol, err)
	}
	updated, err := client.SetBandwidthPolicy(ctx, &pbv1.BandwidthPolicy{
		UploadBps:   MinUploadCapBytesPerSec,
		DownloadBps: 512 * 1024,
		Schedules: []*pbv1.BandwidthWindow{
			{
				Label:       "overnight",
				DaysOfWeek:  []uint32{0, 1, 2, 3, 4, 5, 6},
				StartMinute: 23 * 60, // 1380
				EndMinute:   6 * 60,  // 360 (wraps overnight)
				UseUtc:      false,
				UploadBps:   0, // Unlimited overnight
				DownloadBps: 0,
			},
		},
	})
	if err != nil || updated.GetUploadBps() != MinUploadCapBytesPerSec || len(updated.GetSchedules()) != 1 {
		t.Fatalf("SetBandwidthPolicy valid unexpected: %+v err=%v", updated, err)
	}

	// 3. GetDiagnostics
	diag, err := client.GetDiagnostics(ctx)
	if err != nil {
		t.Fatalf("GetDiagnostics failed: %v", err)
	}
	if FormatNATReachability(diag.GetNatReachability()) != "RELAYED" ||
		diag.GetDcutrUpgradesTotal() != 7 ||
		diag.GetDhtRoutingTableSize() != 48 ||
		len(diag.GetActiveSwarms()) != 1 {
		t.Fatalf("GetDiagnostics unexpected payload: %+v", diag)
	}

	// 4. RunStorageGC (normal + dry_run)
	gcNorm, err := client.RunStorageGC(ctx, false)
	if err != nil || gcNorm.GetReclaimedFiles() != 5 {
		t.Fatalf("RunStorageGC(false) unexpected: %+v err=%v", gcNorm, err)
	}
	gcDry, err := client.RunStorageGC(ctx, true)
	if err != nil || gcDry.GetReclaimedBytes() != 16*1024*1024 {
		t.Fatalf("RunStorageGC(true) unexpected: %+v err=%v", gcDry, err)
	}

	// 5. RunIntegrityAudit (global + filtered + skip_repair)
	auditAll, err := client.RunIntegrityAudit(ctx, "", false)
	if err != nil || auditAll.GetRepairedChunks() != 2 || auditAll.GetFilesChecked() != 42 {
		t.Fatalf("RunIntegrityAudit(all) unexpected: %+v err=%v", auditAll, err)
	}
	auditSkip, err := client.RunIntegrityAudit(ctx, "grp-vinyl", true)
	if err != nil || auditSkip.GetRepairedChunks() != 0 {
		t.Fatalf("RunIntegrityAudit(skip_repair) unexpected: %+v err=%v", auditSkip, err)
	}
}
