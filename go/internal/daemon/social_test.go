package daemon

import (
	"context"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockSocialDaemonServer struct {
	pbv1.UnimplementedDaemonServiceServer

	mu                    sync.Mutex
	groups                map[string]*pbv1.GroupSummary
	contracts             map[string]*pbv1.GroupContract
	members               map[string][]*pbv1.GroupMemberInfo
	mounts                map[string][]*pbv1.ShareMountInfo
	leases                map[string][]*pbv1.StorageLeaseInfo
	accounting            map[string][]*pbv1.PeerAccountingInfo
	channels              map[string]*pbv1.ChannelInfo
	releases              map[string][]*pbv1.ChannelReleaseInfo
	watchEvents           []*pbv1.WatchEvent
	unimplUpdatePoolAlias bool
}

func newMockSocialDaemonServer() *mockSocialDaemonServer {
	return &mockSocialDaemonServer{
		groups:     make(map[string]*pbv1.GroupSummary),
		contracts:  make(map[string]*pbv1.GroupContract),
		members:    make(map[string][]*pbv1.GroupMemberInfo),
		mounts:     make(map[string][]*pbv1.ShareMountInfo),
		leases:     make(map[string][]*pbv1.StorageLeaseInfo),
		accounting: make(map[string][]*pbv1.PeerAccountingInfo),
		channels:   make(map[string]*pbv1.ChannelInfo),
		releases:   make(map[string][]*pbv1.ChannelReleaseInfo),
	}
}

func (m *mockSocialDaemonServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.6.0-social-test",
		UserId:            "user-alice",
		NodePeerId:        "12D3KooWAliceNode",
		DeviceName:        "alice-laptop",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockSocialDaemonServer) CreateGroup(_ context.Context, req *pbv1.CreateGroupRequest) (*pbv1.CreateGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := "grp-" + req.GetName()
	g := &pbv1.GroupSummary{
		GroupId:                id,
		Name:                   req.GetName(),
		Tier:                   req.GetTier(),
		KeyEpoch:               1,
		LocalPoolCapBytes:      req.GetLocalPoolCapBytes(),
		MemberCount:            1,
		AllowPublicSwarmBridge: req.GetAllowPublicSwarmBridge(),
		DefaultSwarmVisibility: req.GetDefaultSwarmVisibility(),
		CreatedAt:              1700000100,
	}
	m.groups[id] = g
	m.contracts[id] = &pbv1.GroupContract{
		ContractId:             "ctr-" + id,
		GroupId:                id,
		Version:                1,
		ProactiveSeedTarget:    5,
		TargetRedundancyFactor: 3,
		RatioPolicy:            pbv1.RatioPolicy_RATIO_POLICY_SOFT_RECIPROCITY,
		EvictionPolicy:         pbv1.PoolEvictionPolicy_POOL_EVICTION_TTL_THEN_LRU,
		AllowPublicSwarmBridge: req.GetAllowPublicSwarmBridge(),
		DefaultSwarmVisibility: req.GetDefaultSwarmVisibility(),
		EnableStorageAudits:    true,
		MaxMissedAudits:        3,
	}
	return &pbv1.CreateGroupResponse{Group: g}, nil
}

func (m *mockSocialDaemonServer) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.GroupSummary, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, g)
	}
	return &pbv1.ListGroupsResponse{Groups: out}, nil
}

func (m *mockSocialDaemonServer) GetGroup(_ context.Context, req *pbv1.GetGroupRequest) (*pbv1.GetGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.groups[req.GetGroupId()]
	if !ok {
		return nil, status.Errorf(codes.NotFound, "group %q not found", req.GetGroupId())
	}
	return &pbv1.GetGroupResponse{
		Group:    g,
		Contract: m.contracts[req.GetGroupId()],
	}, nil
}

func (m *mockSocialDaemonServer) CreateInvite(_ context.Context, req *pbv1.CreateInviteRequest) (*pbv1.CreateInviteResponse, error) {
	return &pbv1.CreateInviteResponse{
		InviteToken: "pp-inv-" + req.GetGroupId(),
		ExpiresAt:   1700086400,
	}, nil
}

func (m *mockSocialDaemonServer) JoinGroup(_ context.Context, req *pbv1.JoinGroupRequest) (*pbv1.JoinGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := &pbv1.GroupSummary{
		GroupId:                "grp-joined",
		Name:                   "Joined Circle",
		Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
		KeyEpoch:               2,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}
	if req.GetPublicGroup() {
		g.GroupId = "grp-public"
		g.Name = "PeerPolis Public"
		g.Tier = pbv1.GroupTier_GROUP_TIER_PUBLIC
		g.DefaultSwarmVisibility = pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN
	}
	m.groups[g.GroupId] = g
	return &pbv1.JoinGroupResponse{Group: g}, nil
}

func (m *mockSocialDaemonServer) ListGroupMembers(_ context.Context, req *pbv1.ListGroupMembersRequest) (*pbv1.ListGroupMembersResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListGroupMembersResponse{Members: m.members[req.GetGroupId()]}, nil
}

func (m *mockSocialDaemonServer) RotateGroupKey(_ context.Context, req *pbv1.RotateGroupKeyRequest) (*pbv1.RotateGroupKeyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.groups[req.GetGroupId()]
	var nextEpoch uint64 = 2
	if g != nil {
		g.KeyEpoch++
		nextEpoch = g.KeyEpoch
	}
	return &pbv1.RotateGroupKeyResponse{
		GroupId:          req.GetGroupId(),
		NewKeyEpoch:      nextEpoch,
		RecipientsSealed: 3,
	}, nil
}

func (m *mockSocialDaemonServer) UpdateGroupPoolCap(ctx context.Context, req *pbv1.SetGroupPoolCapRequest) (*pbv1.SetGroupPoolCapResponse, error) {
	m.mu.Lock()
	unimpl := m.unimplUpdatePoolAlias
	m.mu.Unlock()
	if unimpl {
		return nil, status.Error(codes.Unimplemented, "UpdateGroupPoolCap unimplemented")
	}
	return m.SetGroupPoolCap(ctx, req)
}

func (m *mockSocialDaemonServer) SetGroupPoolCap(_ context.Context, req *pbv1.SetGroupPoolCapRequest) (*pbv1.SetGroupPoolCapResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.groups[req.GetGroupId()]
	if g == nil {
		return nil, status.Error(codes.NotFound, "group not found")
	}
	var reclaimed uint64
	if req.GetLocalPoolCapBytes() < g.LocalPoolCapBytes {
		reclaimed = g.LocalPoolCapBytes - req.GetLocalPoolCapBytes()
	}
	g.LocalPoolCapBytes = req.GetLocalPoolCapBytes()
	return &pbv1.SetGroupPoolCapResponse{
		Group:          g,
		ReclaimedBytes: reclaimed,
	}, nil
}

func (m *mockSocialDaemonServer) AddShareMount(_ context.Context, req *pbv1.AddShareRequest) (*pbv1.AddShareResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt := &pbv1.ShareMountInfo{
		MountId:              "mnt-1",
		LocalPath:            req.GetLocalPath(),
		GroupId:              req.GetGroupId(),
		RequestProactiveSeed: req.GetRequestProactiveSeed(),
		SwarmVisibility:      req.GetSwarmVisibility(),
		InfoHashV2Hex:        "aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899",
		LastIndexedAt:        1700000200,
	}
	m.mounts[req.GetGroupId()] = append(m.mounts[req.GetGroupId()], mt)
	return &pbv1.AddShareResponse{Mount: mt}, nil
}

func (m *mockSocialDaemonServer) ListShareMounts(_ context.Context, req *pbv1.ListSharesRequest) (*pbv1.ListSharesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListSharesResponse{Mounts: m.mounts[req.GetGroupId()]}, nil
}

func (m *mockSocialDaemonServer) RemoveShareMount(_ context.Context, req *pbv1.RemoveShareMountRequest) (*pbv1.RemoveShareMountResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.mounts[req.GetGroupId()]
	var removed *pbv1.ShareMountInfo
	kept := make([]*pbv1.ShareMountInfo, 0, len(list))
	for _, mt := range list {
		if mt.GetMountId() == req.GetMountId() || (req.GetLocalPath() != "" && mt.GetLocalPath() == req.GetLocalPath()) {
			removed = mt
			continue
		}
		kept = append(kept, mt)
	}
	m.mounts[req.GetGroupId()] = kept
	return &pbv1.RemoveShareMountResponse{
		RemovedMount:    removed,
		ManifestRevoked: req.GetRevokeManifest(),
	}, nil
}

func (m *mockSocialDaemonServer) DownloadContent(_ context.Context, req *pbv1.DownloadContentRequest) (*pbv1.DownloadContentResponse, error) {
	return &pbv1.DownloadContentResponse{
		Status: &pbv1.SwarmStatus{
			GroupId:       req.GetGroupId(),
			InfoHashV2Hex: req.GetInfoHashV2Hex(),
			Complete:      true,
		},
	}, nil
}

func (m *mockSocialDaemonServer) GetContractStatus(_ context.Context, req *pbv1.GetContractStatusRequest) (*pbv1.GetContractStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.groups[req.GetGroupId()]
	var capBytes uint64
	if g != nil {
		capBytes = g.GetLocalPoolCapBytes()
	}
	return &pbv1.GetContractStatusResponse{
		GroupId:           req.GetGroupId(),
		Contract:          m.contracts[req.GetGroupId()],
		LocalPoolCapBytes: capBytes,
		PoolUsedBytes:     512 * 1024 * 1024,
		LeaseCount:        uint32(len(m.leases[req.GetGroupId()])),
		PeerAccounting:    m.accounting[req.GetGroupId()],
	}, nil
}

func (m *mockSocialDaemonServer) ListStorageLeases(_ context.Context, req *pbv1.ListPoolLeasesRequest) (*pbv1.ListPoolLeasesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all := m.leases[req.GetGroupId()]
	filtered := make([]*pbv1.StorageLeaseInfo, 0, len(all))
	var total uint64
	for _, l := range all {
		if req.GetLeaseType() >= 0 && int32(l.GetLeaseType()) != req.GetLeaseType() {
			continue
		}
		filtered = append(filtered, l)
		total += l.GetSizeBytes()
	}
	return &pbv1.ListPoolLeasesResponse{Leases: filtered, TotalPoolBytes: total}, nil
}

func (m *mockSocialDaemonServer) GetPeerAccounting(_ context.Context, req *pbv1.GetPeerAccountingRequest) (*pbv1.GetPeerAccountingResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetPeerAccountingResponse{Records: m.accounting[req.GetGroupId()]}, nil
}

func (m *mockSocialDaemonServer) CreateChannel(_ context.Context, req *pbv1.CreateChannelRequest) (*pbv1.CreateChannelResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := &pbv1.ChannelInfo{
		Channel: &pbv1.Channel{
			ChannelId:         "ch-1",
			Name:              req.GetName(),
			Description:       req.GetDescription(),
			BoundGroupIds:     append([]string(nil), req.GetBoundGroupIds()...),
			MaintainerPubKeys: req.GetMaintainerPubKeys(),
			Version:           1,
		},
		Subscribed:     true,
		AutoSeed:       false,
		LatestSequence: 0,
	}
	m.channels[ch.Channel.ChannelId] = ch
	return &pbv1.CreateChannelResponse{Channel: ch}, nil
}

func (m *mockSocialDaemonServer) ListChannels(_ context.Context, _ *pbv1.ListChannelsRequest) (*pbv1.ListChannelsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.ChannelInfo, 0, len(m.channels))
	for _, ch := range m.channels {
		out = append(out, ch)
	}
	return &pbv1.ListChannelsResponse{Channels: out}, nil
}

func (m *mockSocialDaemonServer) PublishChannelRelease(_ context.Context, req *pbv1.PublishChannelReleaseRequest) (*pbv1.PublishChannelReleaseResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rel := &pbv1.ChannelReleaseEvent{
		ReleaseId:            "rel-1",
		ChannelId:            req.GetChannelId(),
		SequenceNumber:       1,
		ReleaseNotes:         req.GetReleaseNotes(),
		RequestProactiveSeed: req.GetRequestProactiveSeed(),
		PublishedAt:          1700001000,
		MaintainerPubKey:     []byte{0xde, 0xad, 0xbe, 0xef},
		Manifest: &pbv1.ContentManifest{
			ManifestId:      "mf-rel-1",
			Title:           "Ambient Sessions Vol. 1",
			SwarmVisibility: req.GetSwarmVisibility(),
			TotalSizeBytes:  42000000,
			Files: []*pbv1.FileEntry{
				{
					RelativePath: "01 - Drift.flac",
					SizeBytes:    42000000,
					PiecesRoot:   []byte{0x01, 0x02, 0x03, 0x04},
					MimeType:     "audio/flac",
					Tags:         map[string]string{"artist": "Synth Club", "title": "Drift", "duration_ms": "240000"},
				},
			},
		},
	}
	info := &pbv1.ChannelReleaseInfo{Release: rel, GroupId: "grp-VinylClub", ExpiresAt: 1700500000}
	m.releases[req.GetChannelId()] = append(m.releases[req.GetChannelId()], info)
	if ch := m.channels[req.GetChannelId()]; ch != nil {
		ch.LatestSequence = 1
	}
	return &pbv1.PublishChannelReleaseResponse{Release: rel}, nil
}

func (m *mockSocialDaemonServer) ListChannelReleases(_ context.Context, req *pbv1.ListChannelReleasesRequest) (*pbv1.ListChannelReleasesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListChannelReleasesResponse{Releases: m.releases[req.GetChannelId()]}, nil
}

func (m *mockSocialDaemonServer) SetChannelSubscription(_ context.Context, req *pbv1.SetChannelSubscriptionRequest) (*pbv1.SetChannelSubscriptionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := m.channels[req.GetChannelId()]
	if ch == nil {
		return nil, status.Error(codes.NotFound, "channel not found")
	}
	ch.Subscribed = req.GetSubscribed()
	ch.AutoSeed = req.GetAutoSeed()
	return &pbv1.SetChannelSubscriptionResponse{Channel: ch}, nil
}

func (m *mockSocialDaemonServer) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	m.mu.Lock()
	evs := append([]*pbv1.WatchEvent(nil), m.watchEvents...)
	m.mu.Unlock()
	for _, ev := range evs {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}
	<-stream.Context().Done()
	return stream.Context().Err()
}

func TestSocialRPCWrappersAndWatchEventsPropagation(t *testing.T) {
	t.Parallel()

	srv := newMockSocialDaemonServer()
	srv.watchEvents = []*pbv1.WatchEvent{
		{
			Kind:      pbv1.WatchEventKind_WATCH_EVENT_KIND_CHANNEL_RELEASE,
			GroupId:   "grp-VinylClub",
			Timestamp: 1700001001,
			StreamUrls: []string{
				"http://127.0.0.1:17420/stream/grp-VinylClub/01020304",
			},
			ChannelRelease: &pbv1.ChannelReleaseInfo{
				GroupId:   "grp-VinylClub",
				ExpiresAt: 1700500000,
				Release: &pbv1.ChannelReleaseEvent{
					ReleaseId:            "rel-push-1",
					ChannelId:            "ch-1",
					SequenceNumber:       2,
					ReleaseNotes:         "Live push notification",
					RequestProactiveSeed: true,
					PublishedAt:          1700001001,
					MaintainerPubKey:     []byte{0xaa, 0xbb},
					Manifest: &pbv1.ContentManifest{
						Title:           "Fresh Drop",
						SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
						Files:           []*pbv1.FileEntry{{RelativePath: "01.flac"}},
					},
				},
			},
		},
		{
			Kind:      pbv1.WatchEventKind_WATCH_EVENT_KIND_GROUP_EVENT,
			GroupId:   "grp-VinylClub",
			Timestamp: 1700001002,
			GroupEvent: &pbv1.GroupEventRecord{
				AuthorUserId: "user-alice",
				IsHead:       true,
				Event: &pbv1.GroupEvent{
					EventId:   "ev-contract-1",
					GroupId:   "grp-VinylClub",
					EventType: "CONTRACT_UPDATE",
					Timestamp: 1700001002,
				},
			},
		},
		{
			Kind:      pbv1.WatchEventKind_WATCH_EVENT_KIND_GROUP_EVENT,
			GroupId:   "grp-VinylClub",
			Timestamp: 1700001003,
			GroupEvent: &pbv1.GroupEventRecord{
				AuthorUserId: "user-bob",
				IsHead:       true,
				Event: &pbv1.GroupEvent{
					EventId:   "ev-member-1",
					GroupId:   "grp-VinylClub",
					EventType: "MEMBER_UPDATE",
					Timestamp: 1700001003,
				},
			},
		},
	}

	sockPath := filepath.Join(t.TempDir(), "social.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	var (
		evMu   sync.Mutex
		events []WatchEventPayload
	)
	client := NewClient(ClientOptions{
		GRPCAddr:       "unix://" + sockPath,
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		OnEvent: func(eventType string, payload any) {
			if eventType == "daemon.event" {
				if we, ok := payload.(WatchEventPayload); ok {
					evMu.Lock()
					events = append(events, we)
					evMu.Unlock()
				}
			}
		},
	})
	client.Start(context.Background())
	defer client.Close()

	waitForCondition(t, 3*time.Second, "social daemon connect", func() bool { return client.IsConnected() })

	ctx := context.Background()

	// 1. Groups & Membership RPCs
	createResp, err := client.CreateGroup(ctx, &pbv1.CreateGroupRequest{
		Name:                   "VinylClub",
		Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
		LocalPoolCapBytes:      4 * 1024 * 1024 * 1024,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	})
	if err != nil || createResp.GetGroup().GetGroupId() != "grp-VinylClub" {
		t.Fatalf("CreateGroup unexpected: resp=%+v err=%v", createResp, err)
	}
	grpID := createResp.GetGroup().GetGroupId()

	srv.mu.Lock()
	srv.members[grpID] = []*pbv1.GroupMemberInfo{
		{UserId: "user-alice", DisplayName: "Alice", Role: pbv1.GroupRole_GROUP_ROLE_ADMIN, ContractAccepted: true, Online: true},
	}
	srv.leases[grpID] = []*pbv1.StorageLeaseInfo{
		{LeaseId: "l-1", GroupId: grpID, LeaseType: LeaseTypeProactivePool, SizeBytes: 128000, LocalDiskPath: "/pool/a"},
		{LeaseId: "l-2", GroupId: grpID, LeaseType: LeaseTypeChannelAutoSeed, SizeBytes: 256000, LocalDiskPath: "/pool/b"},
	}
	srv.accounting[grpID] = []*pbv1.PeerAccountingInfo{
		{GroupId: grpID, UserId: "user-alice", BytesUploaded: 900000, BytesDownloaded: 300000, GbHoursSeeded: 14.5, MissedAudits: 0, DownloadAllowed: true},
	}
	srv.mu.Unlock()

	getResp, err := client.GetGroup(ctx, grpID)
	if err != nil || getResp.GetContract().GetProactiveSeedTarget() != 5 {
		t.Fatalf("GetGroup unexpected: resp=%+v err=%v", getResp, err)
	}

	invResp, err := client.CreateInvite(ctx, grpID, 3600)
	if err != nil || invResp.GetInviteToken() != "pp-inv-"+grpID {
		t.Fatalf("CreateInvite unexpected: resp=%+v err=%v", invResp, err)
	}

	joinResp, err := client.JoinGroup(ctx, &pbv1.JoinGroupRequest{InviteToken: "tok-xyz"})
	if err != nil || joinResp.GetGroup().GetGroupId() != "grp-joined" {
		t.Fatalf("JoinGroup unexpected: resp=%+v err=%v", joinResp, err)
	}

	members, err := client.ListGroupMembers(ctx, grpID)
	if err != nil || len(members) != 1 || members[0].GetRole() != pbv1.GroupRole_GROUP_ROLE_ADMIN {
		t.Fatalf("ListGroupMembers unexpected: members=%+v err=%v", members, err)
	}

	rotResp, err := client.RotateGroupKey(ctx, grpID, "")
	if err != nil || rotResp.GetNewKeyEpoch() != 2 || rotResp.GetRecipientsSealed() != 3 {
		t.Fatalf("RotateGroupKey unexpected: resp=%+v err=%v", rotResp, err)
	}

	// Test UpdateGroupPoolCap directly AND fallback to SetGroupPoolCap when unimplemented.
	capResp, err := client.UpdateGroupPoolCap(ctx, grpID, 2*1024*1024*1024)
	if err != nil || capResp.GetReclaimedBytes() != 2*1024*1024*1024 {
		t.Fatalf("UpdateGroupPoolCap unexpected: resp=%+v err=%v", capResp, err)
	}
	srv.mu.Lock()
	srv.unimplUpdatePoolAlias = true
	srv.mu.Unlock()
	capRespFallback, err := client.UpdateGroupPoolCap(ctx, grpID, 3*1024*1024*1024)
	if err != nil || capRespFallback.GetGroup().GetLocalPoolCapBytes() != 3*1024*1024*1024 {
		t.Fatalf("UpdateGroupPoolCap fallback unexpected: resp=%+v err=%v", capRespFallback, err)
	}

	// 2. ShareMounts & DownloadContent RPCs
	addShare, err := client.AddShareMount(ctx, &pbv1.AddShareRequest{
		GroupId:              grpID,
		LocalPath:            "/music/vinyl",
		SwarmVisibility:      pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
		RequestProactiveSeed: true,
	})
	if err != nil || addShare.GetMount().GetMountId() != "mnt-1" {
		t.Fatalf("AddShareMount unexpected: resp=%+v err=%v", addShare, err)
	}
	listShares, err := client.ListShareMounts(ctx, grpID)
	if err != nil || len(listShares.GetMounts()) != 1 {
		t.Fatalf("ListShareMounts unexpected: resp=%+v err=%v", listShares, err)
	}
	remShare, err := client.RemoveShareMount(ctx, &pbv1.RemoveShareMountRequest{
		GroupId:        grpID,
		MountId:        "mnt-1",
		RevokeManifest: true,
	})
	if err != nil || !remShare.GetManifestRevoked() {
		t.Fatalf("RemoveShareMount unexpected: resp=%+v err=%v", remShare, err)
	}
	dlResp, err := client.DownloadContent(ctx, &pbv1.DownloadContentRequest{
		GroupId:       grpID,
		InfoHashV2Hex: "aabbcc",
		DestDir:       t.TempDir(),
		Wait:          true,
	})
	if err != nil || !dlResp.GetStatus().GetComplete() {
		t.Fatalf("DownloadContent unexpected: resp=%+v err=%v", dlResp, err)
	}

	// 3. Contracts, Leases & PeerAccounting RPCs
	ctrStatus, err := client.GetContractStatus(ctx, grpID)
	if err != nil || ctrStatus.GetLeaseCount() != 2 || len(ctrStatus.GetPeerAccounting()) != 1 {
		t.Fatalf("GetContractStatus unexpected: resp=%+v err=%v", ctrStatus, err)
	}
	allLeases, err := client.ListStorageLeases(ctx, grpID)
	if err != nil || len(allLeases.GetLeases()) != 2 {
		t.Fatalf("ListStorageLeases unexpected: resp=%+v err=%v", allLeases, err)
	}
	autoSeedLeases, err := client.ListStorageLeasesByType(ctx, grpID, int32(LeaseTypeChannelAutoSeed))
	if err != nil || len(autoSeedLeases.GetLeases()) != 1 || FormatLeaseType(autoSeedLeases.GetLeases()[0].GetLeaseType()) != "CHANNEL_AUTO_SEED" {
		t.Fatalf("ListStorageLeasesByType unexpected: resp=%+v err=%v", autoSeedLeases, err)
	}
	acct, err := client.GetPeerAccounting(ctx, grpID, "")
	if err != nil || len(acct) != 1 || acct[0].GetGbHoursSeeded() != 14.5 {
		t.Fatalf("GetPeerAccounting unexpected: acct=%+v err=%v", acct, err)
	}

	// 4. Channels RPCs
	chCreate, err := client.CreateChannel(ctx, &pbv1.CreateChannelRequest{
		Name:          "Ambient Drops",
		Description:   "Weekly FLAC releases",
		BoundGroupIds: []string{grpID},
	})
	if err != nil || chCreate.GetChannel().GetChannel().GetChannelId() != "ch-1" {
		t.Fatalf("CreateChannel unexpected: resp=%+v err=%v", chCreate, err)
	}
	chList, err := client.ListChannels(ctx, grpID)
	if err != nil || len(chList) != 1 {
		t.Fatalf("ListChannels unexpected: list=%+v err=%v", chList, err)
	}
	subResp, err := client.SetChannelSubscription(ctx, "ch-1", true, true)
	if err != nil || !subResp.GetChannel().GetSubscribed() || !subResp.GetChannel().GetAutoSeed() {
		t.Fatalf("SetChannelSubscription unexpected: resp=%+v err=%v", subResp, err)
	}
	pubResp, err := client.PublishChannelRelease(ctx, &pbv1.PublishChannelReleaseRequest{
		ChannelId:            "ch-1",
		LocalPath:            "/music/drop1",
		ReleaseNotes:         "24-bit FLAC",
		RequestProactiveSeed: true,
		SwarmVisibility:      pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	})
	if err != nil || pubResp.GetRelease().GetReleaseId() != "rel-1" {
		t.Fatalf("PublishChannelRelease unexpected: resp=%+v err=%v", pubResp, err)
	}
	rels, err := client.ListChannelReleases(ctx, "ch-1", 10)
	if err != nil || len(rels) != 1 || rels[0].GetRelease().GetManifest().GetTitle() != "Ambient Sessions Vol. 1" {
		t.Fatalf("ListChannelReleases unexpected: rels=%+v err=%v", rels, err)
	}

	// 5. WatchEvents propagation verification (CHANNEL_RELEASE + CONTRACT_UPDATE + MEMBER_UPDATE)
	waitForCondition(t, 3*time.Second, "WatchEvents social notifications", func() bool {
		evMu.Lock()
		defer evMu.Unlock()
		return len(events) >= 3
	})

	evMu.Lock()
	got := append([]WatchEventPayload(nil), events...)
	evMu.Unlock()

	if got[0].Kind != "channel_release" || got[0].EventType != "CHANNEL_RELEASE" || got[0].ChannelRelease == nil || got[0].ChannelRelease.Title != "Fresh Drop" || got[0].ChannelRelease.FileCount != 1 {
		t.Fatalf("unexpected WatchEvent[0]: %+v", got[0])
	}
	if got[1].EventType != "CONTRACT_UPDATE" || got[2].EventType != "MEMBER_UPDATE" {
		t.Fatalf("unexpected group event types: %+v / %+v", got[1], got[2])
	}
}
