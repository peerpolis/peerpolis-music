package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockSocialRouterDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu            sync.Mutex
	groups        map[string]*pbv1.GroupSummary
	contracts     map[string]*pbv1.GroupContract
	members       map[string][]*pbv1.GroupMemberInfo
	mounts        map[string][]*pbv1.ShareMountInfo
	leases        map[string][]*pbv1.StorageLeaseInfo
	accounting    map[string][]*pbv1.PeerAccountingInfo
	channels      map[string]*pbv1.ChannelInfo
	releases      map[string][]*pbv1.ChannelReleaseInfo
	addShareCalls int
	publishCalls  int
}

func newMockSocialRouterDaemon() *mockSocialRouterDaemon {
	d := &mockSocialRouterDaemon{
		groups:     make(map[string]*pbv1.GroupSummary),
		contracts:  make(map[string]*pbv1.GroupContract),
		members:    make(map[string][]*pbv1.GroupMemberInfo),
		mounts:     make(map[string][]*pbv1.ShareMountInfo),
		leases:     make(map[string][]*pbv1.StorageLeaseInfo),
		accounting: make(map[string][]*pbv1.PeerAccountingInfo),
		channels:   make(map[string]*pbv1.ChannelInfo),
		releases:   make(map[string][]*pbv1.ChannelReleaseInfo),
	}

	// Seed 4 canonical groups covering every tier & bridge governance combination:
	// 1. grp-self (Tier 0, permanently ISOLATED)
	d.groups["grp-self"] = &pbv1.GroupSummary{
		GroupId:                "grp-self",
		Name:                   "My Devices",
		Tier:                   pbv1.GroupTier_GROUP_TIER_SELF,
		KeyEpoch:               1,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}
	d.contracts["grp-self"] = &pbv1.GroupContract{
		ContractId:             "ctr-self",
		GroupId:                "grp-self",
		Version:                1,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}

	// 2. grp-locked (Private, allow_public_swarm_bridge=false)
	d.groups["grp-locked"] = &pbv1.GroupSummary{
		GroupId:                "grp-locked",
		Name:                   "Family Vault",
		Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
		KeyEpoch:               1,
		LocalPoolCapBytes:      4 * 1024 * 1024 * 1024,
		MemberCount:            3,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}
	d.contracts["grp-locked"] = &pbv1.GroupContract{
		ContractId:             "ctr-locked",
		GroupId:                "grp-locked",
		Version:                1,
		ProactiveSeedTarget:    3,
		TargetRedundancyFactor: 2,
		RatioPolicy:            pbv1.RatioPolicy_RATIO_POLICY_FREELEECH,
		AllowPublicSwarmBridge: false,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}
	d.members["grp-locked"] = []*pbv1.GroupMemberInfo{
		{UserId: "user-alice", DisplayName: "Alice", Role: pbv1.GroupRole_GROUP_ROLE_ADMIN, ContractAccepted: true, Online: true},
	}
	d.leases["grp-locked"] = []*pbv1.StorageLeaseInfo{
		{LeaseId: "lease-1", GroupId: "grp-locked", LeaseType: 1, SizeBytes: 25000000, LocalDiskPath: "/pool/drop1", ServeCount: 4},
	}
	d.accounting["grp-locked"] = []*pbv1.PeerAccountingInfo{
		{GroupId: "grp-locked", UserId: "user-alice", BytesUploaded: 1000000, BytesDownloaded: 500000, GbHoursSeeded: 24.5, MissedAudits: 0, DownloadAllowed: true},
	}

	// 3. grp-open (Private, allow_public_swarm_bridge=true)
	d.groups["grp-open"] = &pbv1.GroupSummary{
		GroupId:                "grp-open",
		Name:                   "Indie Vinyl Club",
		Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
		KeyEpoch:               1,
		LocalPoolCapBytes:      8 * 1024 * 1024 * 1024,
		MemberCount:            12,
		AllowPublicSwarmBridge: true,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL,
	}
	d.contracts["grp-open"] = &pbv1.GroupContract{
		ContractId:             "ctr-open",
		GroupId:                "grp-open",
		Version:                1,
		ProactiveSeedTarget:    5,
		TargetRedundancyFactor: 3,
		RatioPolicy:            pbv1.RatioPolicy_RATIO_POLICY_SOFT_RECIPROCITY,
		AllowPublicSwarmBridge: true,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL,
	}

	// 4. grp-open-2 (Second Private group with allow_public_swarm_bridge=true)
	d.groups["grp-open-2"] = &pbv1.GroupSummary{
		GroupId:                "grp-open-2",
		Name:                   "Lossless Collective",
		Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
		KeyEpoch:               1,
		AllowPublicSwarmBridge: true,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}
	d.contracts["grp-open-2"] = &pbv1.GroupContract{
		ContractId:             "ctr-open-2",
		GroupId:                "grp-open-2",
		Version:                1,
		AllowPublicSwarmBridge: true,
		DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
	}

	// Seed 3 channels:
	// - ch-mixed: bound to BOTH grp-open (bridge=true) and grp-locked (bridge=false) -> MUST lock to ISOLATED!
	d.channels["ch-mixed"] = &pbv1.ChannelInfo{
		Channel: &pbv1.Channel{
			ChannelId:     "ch-mixed",
			Name:          "Mixed Governance Radio",
			BoundGroupIds: []string{"grp-open", "grp-locked"},
			Version:       1,
		},
		Subscribed:     true,
		AutoSeed:       true,
		LatestSequence: 2,
	}
	// - ch-bridged: bound to grp-open + grp-open-2 (both bridge=true) -> permits HYBRID_RECIPROCAL.
	d.channels["ch-bridged"] = &pbv1.ChannelInfo{
		Channel: &pbv1.Channel{
			ChannelId:     "ch-bridged",
			Name:          "Bridged Collective Releases",
			BoundGroupIds: []string{"grp-open", "grp-open-2"},
			Version:       1,
		},
		Subscribed:     true,
		AutoSeed:       false,
		LatestSequence: 1,
	}
	// - ch-unsub: unsubscribed channel -> MUST NOT appear in channels.recentReleases!
	d.channels["ch-unsub"] = &pbv1.ChannelInfo{
		Channel: &pbv1.Channel{
			ChannelId:     "ch-unsub",
			Name:          "Unsubscribed Feed",
			BoundGroupIds: []string{"grp-open"},
			Version:       1,
		},
		Subscribed:     false,
		AutoSeed:       false,
		LatestSequence: 1,
	}

	// Seed releases with distinct timestamps to prove reverse-chronological sorting in channels.recentReleases.
	d.releases["ch-mixed"] = []*pbv1.ChannelReleaseInfo{
		{
			GroupId: "grp-locked",
			Release: &pbv1.ChannelReleaseEvent{
				ReleaseId:      "rel-oldest",
				ChannelId:      "ch-mixed",
				SequenceNumber: 1,
				PublishedAt:    1700001000,
				Manifest: &pbv1.ContentManifest{
					Title:           "Oldest Drop",
					SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
					Files: []*pbv1.FileEntry{
						{RelativePath: "01 - Dawn.flac", MimeType: "audio/flac", PiecesRoot: []byte{0x11, 0x22}, SizeBytes: 12000000, Tags: map[string]string{"title": "Dawn", "artist": "Artist A"}},
					},
				},
			},
		},
		{
			GroupId: "grp-locked",
			Release: &pbv1.ChannelReleaseEvent{
				ReleaseId:      "rel-newest",
				ChannelId:      "ch-mixed",
				SequenceNumber: 2,
				PublishedAt:    1700003000,
				Manifest: &pbv1.ContentManifest{
					Title:           "Newest Drop",
					SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
					Files: []*pbv1.FileEntry{
						{RelativePath: "01 - Dusk.flac", MimeType: "audio/flac", PiecesRoot: []byte{0x33, 0x44}, SizeBytes: 14000000, Tags: map[string]string{"title": "Dusk", "artist": "Artist C"}},
					},
				},
			},
		},
	}
	d.releases["ch-bridged"] = []*pbv1.ChannelReleaseInfo{
		{
			GroupId: "grp-open",
			Release: &pbv1.ChannelReleaseEvent{
				ReleaseId:      "rel-middle",
				ChannelId:      "ch-bridged",
				SequenceNumber: 1,
				PublishedAt:    1700002000,
				Manifest: &pbv1.ContentManifest{
					Title:           "Middle Drop",
					SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL,
					Files: []*pbv1.FileEntry{
						{RelativePath: "01 - Noon.flac", MimeType: "audio/flac", PiecesRoot: []byte{0x55, 0x66}, SizeBytes: 13000000, Tags: map[string]string{"title": "Noon", "artist": "Artist B"}},
					},
				},
			},
		},
	}
	d.releases["ch-unsub"] = []*pbv1.ChannelReleaseInfo{
		{
			GroupId: "grp-open",
			Release: &pbv1.ChannelReleaseEvent{
				ReleaseId:      "rel-ignored-unsub",
				ChannelId:      "ch-unsub",
				SequenceNumber: 1,
				PublishedAt:    1700009999,
				Manifest: &pbv1.ContentManifest{
					Title:           "Should Not Appear",
					SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				},
			},
		},
	}

	return d
}

func (m *mockSocialRouterDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.6.0-router-social",
		UserId:            "user-alice",
		NodePeerId:        "12D3KooWAlice",
		DeviceName:        "workstation",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
		GroupCount:        uint32(len(m.groups)),
	}, nil
}

func (m *mockSocialRouterDaemon) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.GroupSummary, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, g)
	}
	return &pbv1.ListGroupsResponse{Groups: out}, nil
}

func (m *mockSocialRouterDaemon) GetGroup(_ context.Context, req *pbv1.GetGroupRequest) (*pbv1.GetGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.groups[req.GetGroupId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &pbv1.GetGroupResponse{Group: g, Contract: m.contracts[req.GetGroupId()]}, nil
}

func (m *mockSocialRouterDaemon) CreateGroup(_ context.Context, req *pbv1.CreateGroupRequest) (*pbv1.CreateGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := "grp-created-" + strings.ToLower(strings.ReplaceAll(req.GetName(), " ", "-"))
	g := &pbv1.GroupSummary{
		GroupId:                id,
		Name:                   req.GetName(),
		Tier:                   req.GetTier(),
		KeyEpoch:               1,
		LocalPoolCapBytes:      req.GetLocalPoolCapBytes(),
		AllowPublicSwarmBridge: req.GetAllowPublicSwarmBridge(),
		DefaultSwarmVisibility: req.GetDefaultSwarmVisibility(),
	}
	m.groups[id] = g
	return &pbv1.CreateGroupResponse{Group: g}, nil
}

func (m *mockSocialRouterDaemon) CreateInvite(_ context.Context, req *pbv1.CreateInviteRequest) (*pbv1.CreateInviteResponse, error) {
	return &pbv1.CreateInviteResponse{InviteToken: "invite-" + req.GetGroupId(), ExpiresAt: 1700099999}, nil
}

func (m *mockSocialRouterDaemon) JoinGroup(_ context.Context, _ *pbv1.JoinGroupRequest) (*pbv1.JoinGroupResponse, error) {
	return &pbv1.JoinGroupResponse{Group: &pbv1.GroupSummary{GroupId: "grp-new-join", Name: "Joined", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE}}, nil
}

func (m *mockSocialRouterDaemon) ListGroupMembers(_ context.Context, req *pbv1.ListGroupMembersRequest) (*pbv1.ListGroupMembersResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListGroupMembersResponse{Members: m.members[req.GetGroupId()]}, nil
}

func (m *mockSocialRouterDaemon) RotateGroupKey(_ context.Context, req *pbv1.RotateGroupKeyRequest) (*pbv1.RotateGroupKeyResponse, error) {
	return &pbv1.RotateGroupKeyResponse{GroupId: req.GetGroupId(), NewKeyEpoch: 2, RecipientsSealed: 3}, nil
}

func (m *mockSocialRouterDaemon) UpdateGroupPoolCap(_ context.Context, req *pbv1.SetGroupPoolCapRequest) (*pbv1.SetGroupPoolCapResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g := m.groups[req.GetGroupId()]
	if g != nil {
		g.LocalPoolCapBytes = req.GetLocalPoolCapBytes()
	}
	return &pbv1.SetGroupPoolCapResponse{Group: g, ReclaimedBytes: 1024}, nil
}

func (m *mockSocialRouterDaemon) GetContractStatus(_ context.Context, req *pbv1.GetContractStatusRequest) (*pbv1.GetContractStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetContractStatusResponse{
		GroupId:           req.GetGroupId(),
		Contract:          m.contracts[req.GetGroupId()],
		LocalPoolCapBytes: 4 * 1024 * 1024 * 1024,
		PoolUsedBytes:     25000000,
		LeaseCount:        uint32(len(m.leases[req.GetGroupId()])),
		PeerAccounting:    m.accounting[req.GetGroupId()],
	}, nil
}

func (m *mockSocialRouterDaemon) ListStorageLeases(_ context.Context, req *pbv1.ListPoolLeasesRequest) (*pbv1.ListPoolLeasesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListPoolLeasesResponse{Leases: m.leases[req.GetGroupId()], TotalPoolBytes: 25000000}, nil
}

func (m *mockSocialRouterDaemon) GetPeerAccounting(_ context.Context, req *pbv1.GetPeerAccountingRequest) (*pbv1.GetPeerAccountingResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetPeerAccountingResponse{Records: m.accounting[req.GetGroupId()]}, nil
}

func (m *mockSocialRouterDaemon) AddShareMount(_ context.Context, req *pbv1.AddShareRequest) (*pbv1.AddShareResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addShareCalls++
	mt := &pbv1.ShareMountInfo{
		MountId:              "mnt-" + req.GetGroupId(),
		GroupId:              req.GetGroupId(),
		LocalPath:            req.GetLocalPath(),
		SwarmVisibility:      req.GetSwarmVisibility(),
		RequestProactiveSeed: req.GetRequestProactiveSeed(),
		InfoHashV2Hex:        "deadbeef",
	}
	m.mounts[req.GetGroupId()] = append(m.mounts[req.GetGroupId()], mt)
	return &pbv1.AddShareResponse{Mount: mt}, nil
}

func (m *mockSocialRouterDaemon) ListShareMounts(_ context.Context, req *pbv1.ListSharesRequest) (*pbv1.ListSharesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListSharesResponse{Mounts: m.mounts[req.GetGroupId()]}, nil
}

func (m *mockSocialRouterDaemon) RemoveShareMount(_ context.Context, req *pbv1.RemoveShareMountRequest) (*pbv1.RemoveShareMountResponse, error) {
	return &pbv1.RemoveShareMountResponse{
		RemovedMount:    &pbv1.ShareMountInfo{MountId: req.GetMountId(), GroupId: req.GetGroupId()},
		ManifestRevoked: req.GetRevokeManifest(),
	}, nil
}

func (m *mockSocialRouterDaemon) ListChannels(_ context.Context, req *pbv1.ListChannelsRequest) (*pbv1.ListChannelsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.ChannelInfo, 0, len(m.channels))
	for _, ch := range m.channels {
		if req.GetGroupId() != "" {
			matched := false
			for _, gid := range ch.GetChannel().GetBoundGroupIds() {
				if gid == req.GetGroupId() {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, ch)
	}
	return &pbv1.ListChannelsResponse{Channels: out}, nil
}

func (m *mockSocialRouterDaemon) CreateChannel(_ context.Context, req *pbv1.CreateChannelRequest) (*pbv1.CreateChannelResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch := &pbv1.ChannelInfo{
		Channel: &pbv1.Channel{
			ChannelId:         "ch-created",
			Name:              req.GetName(),
			Description:       req.GetDescription(),
			BoundGroupIds:     req.GetBoundGroupIds(),
			MaintainerPubKeys: req.GetMaintainerPubKeys(),
			Version:           1,
		},
		Subscribed: true,
	}
	m.channels[ch.Channel.ChannelId] = ch
	return &pbv1.CreateChannelResponse{Channel: ch}, nil
}

func (m *mockSocialRouterDaemon) ListChannelReleases(_ context.Context, req *pbv1.ListChannelReleasesRequest) (*pbv1.ListChannelReleasesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ListChannelReleasesResponse{Releases: m.releases[req.GetChannelId()]}, nil
}

func (m *mockSocialRouterDaemon) SetChannelSubscription(_ context.Context, req *pbv1.SetChannelSubscriptionRequest) (*pbv1.SetChannelSubscriptionResponse, error) {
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

func (m *mockSocialRouterDaemon) PublishChannelRelease(_ context.Context, req *pbv1.PublishChannelReleaseRequest) (*pbv1.PublishChannelReleaseResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publishCalls++
	rel := &pbv1.ChannelReleaseEvent{
		ReleaseId:            "rel-pub-1",
		ChannelId:            req.GetChannelId(),
		SequenceNumber:       3,
		ReleaseNotes:         req.GetReleaseNotes(),
		RequestProactiveSeed: req.GetRequestProactiveSeed(),
		PublishedAt:          1700004000,
		Manifest: &pbv1.ContentManifest{
			Title:           "Published Album",
			SwarmVisibility: req.GetSwarmVisibility(),
		},
	}
	return &pbv1.PublishChannelReleaseResponse{Release: rel}, nil
}

func (m *mockSocialRouterDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func TestRouterMilestone4SocialGovernanceChannelsAndTier0Sync(t *testing.T) {
	t.Parallel()

	mockD := newMockSocialRouterDaemon()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mockD)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		DataDir:     filepath.Join(base, "data"),
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// Wait until connected to mock peerpolisd.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(router.Call(context.Background(), "daemon.status", nil)), `"connected":true`) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	ctx := context.Background()

	// 1. Groups & Contracts commands round-trip
	if raw := router.Call(ctx, "groups.list", nil); !strings.Contains(string(raw), `"grp-locked"`) || !strings.Contains(string(raw), `"grp-self"`) {
		t.Fatalf("groups.list unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.get", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"proactive_seed_target":3`) {
		t.Fatalf("groups.get unexpected: %s", string(raw))
	}
	// groups.create rejects GROUP_TIER_SELF with allow_public_swarm_bridge=true
	if raw := router.Call(ctx, "groups.create", []byte(`{"name":"Bad Self","tier":"GROUP_TIER_SELF","allow_public_swarm_bridge":true}`)); !strings.Contains(string(raw), `"ok":false`) {
		t.Fatalf("expected groups.create to reject SELF with bridge=true, got: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.create", []byte(`{"name":"Jazz Friends","tier":"GROUP_TIER_PRIVATE","allow_public_swarm_bridge":false,"default_swarm_visibility":"ISOLATED"}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("groups.create valid failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.invite", []byte(`{"group_id":"grp-locked","ttl_seconds":3600}`)); !strings.Contains(string(raw), `"invite-grp-locked"`) {
		t.Fatalf("groups.invite unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.join", []byte(`{"invite_token":"tok-123"}`)); !strings.Contains(string(raw), `"grp-new-join"`) {
		t.Fatalf("groups.join unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.members", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"ADMIN"`) {
		t.Fatalf("groups.members unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.rotateKey", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"new_key_epoch":2`) {
		t.Fatalf("groups.rotateKey unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.setPoolCap", []byte(`{"group_id":"grp-locked","local_pool_cap_bytes":10737418240}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("groups.setPoolCap unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.contractStatus", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"pool_used_bytes":25000000`) {
		t.Fatalf("groups.contractStatus unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.leases", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"PROACTIVE_POOL"`) {
		t.Fatalf("groups.leases unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "groups.accounting", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"gb_hours_seeded":24.5`) {
		t.Fatalf("groups.accounting unexpected: %s", string(raw))
	}

	// 2. ASSERTION #1: GROUP_TIER_SELF and allow_public_swarm_bridge==false reject HYBRID_RECIPROCAL / PUBLIC_OPEN shares!
	for _, tc := range []struct {
		groupID string
		vis     string
	}{
		{"grp-self", "HYBRID_RECIPROCAL"},
		{"grp-self", "PUBLIC_OPEN"},
		{"grp-locked", "HYBRID_RECIPROCAL"},
		{"grp-locked", "PUBLIC_OPEN"},
		{"grp-open", "PUBLIC_OPEN"},
	} {
		raw := router.Call(ctx, "shares.add", []byte(`{"group_id":"`+tc.groupID+`","local_path":"/tmp/music","swarm_visibility":"`+tc.vis+`"}`))
		var env Envelope
		if err := json.Unmarshal(raw, &env); err != nil || env.OK {
			t.Fatalf("expected shares.add to REJECT %s on %s, got: %s", tc.vis, tc.groupID, string(raw))
		}
	}
	mockD.mu.Lock()
	if mockD.addShareCalls != 0 {
		t.Fatalf("expected 0 daemon AddShareMount RPCs for rejected visibilities, got %d", mockD.addShareCalls)
	}
	mockD.mu.Unlock()

	// Valid ISOLATED share on grp-locked and HYBRID_RECIPROCAL on grp-open succeed.
	if raw := router.Call(ctx, "shares.add", []byte(`{"group_id":"grp-locked","local_path":"/tmp/family","swarm_visibility":"ISOLATED"}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("shares.add ISOLATED failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "shares.add", []byte(`{"group_id":"grp-open","local_path":"/tmp/vinyl","swarm_visibility":"HYBRID_RECIPROCAL","request_proactive_seed":true}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("shares.add HYBRID_RECIPROCAL on open-bridge group failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "shares.list", []byte(`{"group_id":"grp-locked"}`)); !strings.Contains(string(raw), `"/tmp/family"`) {
		t.Fatalf("shares.list unexpected: %s", string(raw))
	}
	if raw := router.Call(ctx, "shares.remove", []byte(`{"group_id":"grp-locked","mount_id":"mnt-grp-locked","revoke_manifest":true}`)); !strings.Contains(string(raw), `"manifest_revoked":true`) {
		t.Fatalf("shares.remove unexpected: %s", string(raw))
	}

	// 3. ASSERTION #2: Multi-group channel bound to one open-bridge group and one locked group
	// MUST report locked ISOLATED and REJECT HYBRID_RECIPROCAL releases!
	rawChList := router.Call(ctx, "channels.list", nil)
	var chListEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			Channels []ChannelDTO `json:"channels"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawChList, &chListEnv); err != nil || !chListEnv.OK {
		t.Fatalf("channels.list failed: %s", string(rawChList))
	}
	for _, ch := range chListEnv.Data.Channels {
		if ch.ChannelID == "ch-mixed" {
			if !ch.VisibilityLocked || len(ch.AllowedVisibilities) != 1 || ch.AllowedVisibilities[0] != "ISOLATED" {
				t.Fatalf("expected ch-mixed locked strictly to [ISOLATED], got locked=%v allowed=%v", ch.VisibilityLocked, ch.AllowedVisibilities)
			}
		}
		if ch.ChannelID == "ch-bridged" {
			if ch.VisibilityLocked || len(ch.AllowedVisibilities) != 2 {
				t.Fatalf("expected ch-bridged to allow ISOLATED + HYBRID_RECIPROCAL, got locked=%v allowed=%v", ch.VisibilityLocked, ch.AllowedVisibilities)
			}
		}
	}

	// Reject HYBRID_RECIPROCAL & PUBLIC_OPEN on ch-mixed BEFORE calling daemon RPC!
	for _, badVis := range []string{"HYBRID_RECIPROCAL", "PUBLIC_OPEN"} {
		rawPub := router.Call(ctx, "channels.publishRelease", []byte(`{"channel_id":"ch-mixed","local_path":"/tmp/rel","swarm_visibility":"`+badVis+`"}`))
		var env Envelope
		if err := json.Unmarshal(rawPub, &env); err != nil || env.OK {
			t.Fatalf("expected channels.publishRelease to REJECT %s on mixed channel ch-mixed, got: %s", badVis, string(rawPub))
		}
	}
	mockD.mu.Lock()
	if mockD.publishCalls != 0 {
		t.Fatalf("expected 0 daemon PublishChannelRelease RPCs for rejected visibilities, got %d", mockD.publishCalls)
	}
	mockD.mu.Unlock()

	// Succeed for ISOLATED on ch-mixed and HYBRID_RECIPROCAL on ch-bridged!
	if raw := router.Call(ctx, "channels.publishRelease", []byte(`{"channel_id":"ch-mixed","local_path":"/tmp/rel","swarm_visibility":"ISOLATED","request_proactive_seed":true}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("channels.publishRelease ISOLATED on ch-mixed failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "channels.publishRelease", []byte(`{"channel_id":"ch-bridged","local_path":"/tmp/rel","swarm_visibility":"HYBRID_RECIPROCAL"}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("channels.publishRelease HYBRID_RECIPROCAL on ch-bridged failed: %s", string(raw))
	}

	if raw := router.Call(ctx, "channels.create", []byte(`{"name":"Synth Lab","bound_group_ids":["grp-open"],"maintainer_pub_keys":["0011223344556677"]}`)); !strings.Contains(string(raw), `"ch-created"`) {
		t.Fatalf("channels.create failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "channels.subscribe", []byte(`{"channel_id":"ch-bridged","subscribed":true,"auto_seed":true}`)); !strings.Contains(string(raw), `"auto_seed":true`) {
		t.Fatalf("channels.subscribe failed: %s", string(raw))
	}
	if raw := router.Call(ctx, "channels.releases", []byte(`{"channel_id":"ch-mixed","limit":10}`)); !strings.Contains(string(raw), `"Newest Drop"`) {
		t.Fatalf("channels.releases failed: %s", string(raw))
	}

	// 4. ASSERTION #3: channels.recentReleases aggregates ONLY subscribed channels in reverse chronological order!
	rawRecent := router.Call(ctx, "channels.recentReleases", []byte(`{"limit":10}`))
	var recentEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			Releases               []ChannelReleaseDTO `json:"releases"`
			SubscribedChannelCount int                 `json:"subscribed_channel_count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawRecent, &recentEnv); err != nil || !recentEnv.OK {
		t.Fatalf("channels.recentReleases failed: %s", string(rawRecent))
	}
	if len(recentEnv.Data.Releases) != 3 {
		t.Fatalf("expected exactly 3 subscribed releases (excluding ch-unsub), got %d: %+v", len(recentEnv.Data.Releases), recentEnv.Data.Releases)
	}
	ids := []string{recentEnv.Data.Releases[0].ReleaseID, recentEnv.Data.Releases[1].ReleaseID, recentEnv.Data.Releases[2].ReleaseID}
	if ids[0] != "rel-newest" || ids[1] != "rel-middle" || ids[2] != "rel-oldest" {
		t.Fatalf("expected reverse-chronological order [rel-newest, rel-middle, rel-oldest], got %v", ids)
	}
	if len(recentEnv.Data.Releases[0].Tracks) != 1 || !strings.Contains(recentEnv.Data.Releases[0].Tracks[0].StreamURL, "/stream/grp-locked/3344") {
		t.Fatalf("expected playable release tracks with stream_url, got %+v", recentEnv.Data.Releases[0].Tracks)
	}

	// 5. Tier 0 Sync & Share Playlist to Group
	rawPl := router.Call(ctx, "library.playlists.create", []byte(`{"name":"Sync Mix","description":"Cross-device"}`))
	var plEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawPl, &plEnv); err != nil || !plEnv.OK || plEnv.Data.ID == "" {
		t.Fatalf("create playlist failed: %s", string(rawPl))
	}
	_ = router.Call(ctx, "library.playlists.addTrack", []byte(`{"playlist_id":"`+plEnv.Data.ID+`","track":{"recording_mbid":"rec-1","title":"One More Time","artist_name":"Daft Punk"}}`))

	rawSyncRun := router.Call(ctx, "library.sync.run", nil)
	if !strings.Contains(string(rawSyncRun), `"ok":true`) || !strings.Contains(string(rawSyncRun), `"mounted":true`) || !strings.Contains(string(rawSyncRun), `"grp-self"`) {
		t.Fatalf("library.sync.run unexpected: %s", string(rawSyncRun))
	}
	if _, err := os.Stat(filepath.Join(base, "data", "tier0-sync", "index.json")); err != nil {
		t.Fatalf("expected exported tier0-sync/index.json: %v", err)
	}
	if raw := router.Call(ctx, "library.sync.status", nil); !strings.Contains(string(raw), `"self_group_id":"grp-self"`) {
		t.Fatalf("library.sync.status unexpected: %s", string(raw))
	}

	// Share playlist to locked group rejects HYBRID_RECIPROCAL, accepts ISOLATED.
	if raw := router.Call(ctx, "library.playlists.shareToGroup", []byte(`{"playlist_id":"`+plEnv.Data.ID+`","group_id":"grp-locked","swarm_visibility":"HYBRID_RECIPROCAL"}`)); !strings.Contains(string(raw), `"ok":false`) {
		t.Fatalf("expected shareToGroup to reject HYBRID_RECIPROCAL on locked group, got: %s", string(raw))
	}
	if raw := router.Call(ctx, "library.playlists.shareToGroup", []byte(`{"playlist_id":"`+plEnv.Data.ID+`","group_id":"grp-locked","swarm_visibility":"ISOLATED"}`)); !strings.Contains(string(raw), `"ok":true`) || !strings.Contains(string(raw), `playlist.json`) {
		t.Fatalf("expected shareToGroup ISOLATED to succeed, got: %s", string(raw))
	}
}
