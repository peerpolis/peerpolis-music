package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type m11MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu sync.Mutex

	overrideCalls    []*pbv1.SetGroupShareOverrideRequest
	removeMountCalls int
	removeGlobalReqs []*pbv1.RemoveGlobalShareMountRequest
	addGlobalReqs    []*pbv1.AddGlobalShareMountRequest
	setStorageReqs   []*pbv1.SetStorageConfigRequest
}

func (m *m11MockDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.10.0-dev"}, nil
}

func (m *m11MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.10.0-dev", UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m11MockDaemon) InspectExternalTorrent(context.Context, *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return nil, status.Error(codes.InvalidArgument, "magnet_uri or info_hash is required")
}

func (m *m11MockDaemon) GetTransferStatus(context.Context, *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error) {
	return &pbv1.GetTransferStatusResponse{}, nil
}

func (m *m11MockDaemon) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	return &pbv1.ListGroupsResponse{Groups: []*pbv1.GroupSummary{
		{GroupId: "grp-self", Name: "Me", Tier: pbv1.GroupTier_GROUP_TIER_SELF},
		{GroupId: "grp-priv", Name: "Friends", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE},
	}}, nil
}

func (m *m11MockDaemon) GetGroup(_ context.Context, req *pbv1.GetGroupRequest) (*pbv1.GetGroupResponse, error) {
	switch req.GetGroupId() {
	case "grp-self":
		return &pbv1.GetGroupResponse{Group: &pbv1.GroupSummary{GroupId: "grp-self", Name: "Me", Tier: pbv1.GroupTier_GROUP_TIER_SELF}}, nil
	case "grp-priv":
		return &pbv1.GetGroupResponse{Group: &pbv1.GroupSummary{GroupId: "grp-priv", Name: "Friends", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE}}, nil
	default:
		return nil, status.Error(codes.NotFound, "not found")
	}
}

func (m *m11MockDaemon) ListShares(_ context.Context, req *pbv1.ListSharesRequest) (*pbv1.ListSharesResponse, error) {
	mounts := []*pbv1.ShareMountInfo{
		{MountId: "m-derived", GroupId: "grp-priv", LocalPath: "/music/shared", Origin: pbv1.ShareMountOrigin_SHARE_MOUNT_ORIGIN_GLOBAL, GlobalShareId: "gsh-1"},
		{MountId: "m-explicit", GroupId: "grp-priv", LocalPath: "/music/explicit", Origin: pbv1.ShareMountOrigin_SHARE_MOUNT_ORIGIN_EXPLICIT},
	}
	if g := req.GetGroupId(); g != "" {
		filtered := mounts[:0]
		for _, mount := range mounts {
			if mount.GetGroupId() == g {
				filtered = append(filtered, mount)
			}
		}
		mounts = filtered
	}
	return &pbv1.ListSharesResponse{Mounts: mounts}, nil
}

func (m *m11MockDaemon) RemoveShareMount(context.Context, *pbv1.RemoveShareMountRequest) (*pbv1.RemoveShareMountResponse, error) {
	m.mu.Lock()
	m.removeMountCalls++
	m.mu.Unlock()
	return &pbv1.RemoveShareMountResponse{RemovedMount: &pbv1.ShareMountInfo{MountId: "m-explicit"}, ManifestRevoked: true}, nil
}

func (m *m11MockDaemon) ListGlobalShareMounts(context.Context, *pbv1.ListGlobalShareMountsRequest) (*pbv1.ListGlobalShareMountsResponse, error) {
	return &pbv1.ListGlobalShareMountsResponse{
		Shares: []*pbv1.GlobalShareMountInfo{{
			GlobalShareId: "gsh-1", LocalPath: "/music/shared", Title: "Shared", ActiveGroupCount: 1, PendingGroupCount: 1,
		}},
		Groups: []*pbv1.GlobalShareGroupState{
			{GlobalShareId: "gsh-1", GroupId: "grp-priv", GroupName: "Friends", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE,
				Enabled: true, State: pbv1.GlobalShareMaterializationState_GLOBAL_SHARE_MATERIALIZATION_STATE_ACTIVE,
				ExclusionReason: pbv1.GlobalShareExclusionReason_GLOBAL_SHARE_EXCLUSION_REASON_NONE},
			{GlobalShareId: "gsh-1", GroupId: "grp-self", GroupName: "Me", Tier: pbv1.GroupTier_GROUP_TIER_SELF,
				Enabled: false, State: pbv1.GlobalShareMaterializationState_GLOBAL_SHARE_MATERIALIZATION_STATE_EXCLUDED,
				ExclusionReason: pbv1.GlobalShareExclusionReason_GLOBAL_SHARE_EXCLUSION_REASON_TIER_SELF},
		},
	}, nil
}

func (m *m11MockDaemon) AddGlobalShareMount(_ context.Context, req *pbv1.AddGlobalShareMountRequest) (*pbv1.AddGlobalShareMountResponse, error) {
	m.mu.Lock()
	m.addGlobalReqs = append(m.addGlobalReqs, req)
	m.mu.Unlock()
	share := &pbv1.GlobalShareMountInfo{GlobalShareId: "gsh-1", LocalPath: req.GetLocalPath(), Title: req.GetTitle()}
	if req.GetPreviewOnly() {
		return &pbv1.AddGlobalShareMountResponse{
			Share: share, Persisted: false,
			Groups: []*pbv1.GlobalShareGroupState{{
				GlobalShareId: "gsh-1", GroupId: "grp-priv", GroupName: "Friends",
				Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE, Enabled: true,
				State:           pbv1.GlobalShareMaterializationState_GLOBAL_SHARE_MATERIALIZATION_STATE_PENDING,
				ExclusionReason: pbv1.GlobalShareExclusionReason_GLOBAL_SHARE_EXCLUSION_REASON_NONE,
			}},
		}, nil
	}
	return &pbv1.AddGlobalShareMountResponse{
		Share: share, Persisted: true,
		Groups: []*pbv1.GlobalShareGroupState{{
			GlobalShareId: "gsh-1", GroupId: "grp-priv", GroupName: "Friends",
			Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE, Enabled: true,
			State:           pbv1.GlobalShareMaterializationState_GLOBAL_SHARE_MATERIALIZATION_STATE_ACTIVE,
			ExclusionReason: pbv1.GlobalShareExclusionReason_GLOBAL_SHARE_EXCLUSION_REASON_NONE,
		}},
	}, nil
}

func (m *m11MockDaemon) RemoveGlobalShareMount(_ context.Context, req *pbv1.RemoveGlobalShareMountRequest) (*pbv1.RemoveGlobalShareMountResponse, error) {
	m.mu.Lock()
	m.removeGlobalReqs = append(m.removeGlobalReqs, req)
	m.mu.Unlock()
	return &pbv1.RemoveGlobalShareMountResponse{
		RemovedShare:      &pbv1.GlobalShareMountInfo{GlobalShareId: req.GetGlobalShareId()},
		RevokedGroupCount: 1,
	}, nil
}

func (m *m11MockDaemon) SetGroupShareOverride(_ context.Context, req *pbv1.SetGroupShareOverrideRequest) (*pbv1.SetGroupShareOverrideResponse, error) {
	m.mu.Lock()
	m.overrideCalls = append(m.overrideCalls, req)
	m.mu.Unlock()
	return &pbv1.SetGroupShareOverrideResponse{
		Group: &pbv1.GlobalShareGroupState{
			GlobalShareId: req.GetGlobalShareId(), GroupId: req.GetGroupId(), Enabled: true,
			Overridden: true, State: pbv1.GlobalShareMaterializationState_GLOBAL_SHARE_MATERIALIZATION_STATE_ACTIVE,
			ExclusionReason: pbv1.GlobalShareExclusionReason_GLOBAL_SHARE_EXCLUSION_REASON_NONE,
		},
		ManifestPublished: true,
	}, nil
}

func (m *m11MockDaemon) GetStorageConfig(context.Context, *pbv1.GetStorageConfigRequest) (*pbv1.GetStorageConfigResponse, error) {
	pool := &pbv1.StoragePathInfo{Kind: pbv1.StoragePathKind_STORAGE_PATH_KIND_POOL_DIR, Path: "/data/pool", Exists: true, Writable: true, Managed: true, FreeBytes: 100, TotalBytes: 200}
	cache := &pbv1.StoragePathInfo{Kind: pbv1.StoragePathKind_STORAGE_PATH_KIND_CACHE_DIR, Path: "/data/cache", Exists: true, Writable: true, Managed: true}
	data := &pbv1.StoragePathInfo{Kind: pbv1.StoragePathKind_STORAGE_PATH_KIND_DATA_DIR, Path: "/data", Exists: true, Writable: true, Managed: true}
	manifests := &pbv1.StoragePathInfo{Kind: pbv1.StoragePathKind_STORAGE_PATH_KIND_MANIFESTS_DIR, Path: "/data/manifests", Exists: true, Writable: true, Managed: true}
	return &pbv1.GetStorageConfigResponse{
		Data: data, Pool: pool, Cache: cache, Manifests: manifests,
		ConfigPath: "/etc/peerpolis.toml", ActivePoolDir: "/data/pool", ActiveCacheDir: "/data/cache",
		ConfiguredPoolDir: "/data/pool", ConfiguredCacheDir: "/data/cache",
		DataDirReadOnly: true, StoreUuid: "store-1",
	}, nil
}

func (m *m11MockDaemon) SetStorageConfig(_ context.Context, req *pbv1.SetStorageConfigRequest) (*pbv1.SetStorageConfigResponse, error) {
	m.mu.Lock()
	m.setStorageReqs = append(m.setStorageReqs, req)
	m.mu.Unlock()
	cfg, _ := m.GetStorageConfig(context.Background(), &pbv1.GetStorageConfigRequest{})
	if req.GetPoolDir() != "" {
		cfg.ConfiguredPoolDir = req.GetPoolDir()
		cfg.RestartRequired = true
	}
	return &pbv1.SetStorageConfigResponse{Config: cfg, Persisted: !req.GetValidateOnly()}, nil
}

func startM11Router(t *testing.T, mock pbv1.DaemonServiceServer) (*Router, string, func()) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel: "error", ConfigDir: filepath.Join(base, "config"),
		CacheDir: filepath.Join(base, "cache"), DaemonAddr: lis.Addr().String(),
	}, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw := router.Call(context.Background(), "daemon.status", nil)
		var env struct {
			OK   bool `json:"ok"`
			Data struct {
				Connected    bool `json:"connected"`
				Capabilities struct {
					Probed bool `json:"probed"`
				} `json:"capabilities"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err == nil && env.OK && env.Data.Connected && env.Data.Capabilities.Probed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cleanup := func() {
		router.Stop()
		gSrv.Stop()
	}
	return router, base, cleanup
}

func callEnvelope(t *testing.T, router *Router, method string, req string) (bool, map[string]any, string, string) {
	t.Helper()
	raw := router.Call(context.Background(), method, []byte(req))
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("%s: invalid envelope %s: %v", method, string(raw), err)
	}
	return env.OK, env.Data, env.Error, env.Code
}

func TestM11DebridProviderCommandsTokenMaskingAndAlbumCommands(t *testing.T) {
	base := t.TempDir()
	var eventsMu sync.Mutex
	var events []string
	router := NewRouter(Config{
		LogLevel: "error", ConfigDir: filepath.Join(base, "config"), CacheDir: filepath.Join(base, "cache"), DisableDaemon: true,
	}, func(eventType, payload string) {
		eventsMu.Lock()
		events = append(events, eventType+":"+payload)
		eventsMu.Unlock()
	})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer router.Stop()

	ok, data, errMsg, _ := callEnvelope(t, router, "debrid.providers.save", `{"kind":"realdebrid","name":"RD","token":"SUPERSECRETTOKEN123","enabled":true}`)
	if !ok {
		t.Fatalf("save failed: %s", errMsg)
	}
	provider := data["provider"].(map[string]any)
	id, _ := provider["id"].(string)
	if id == "" || provider["token_set"] != true {
		t.Fatalf("unexpected provider projection: %+v", provider)
	}
	if strings.Contains(strings.Join([]string{errMsg}, ""), "SUPERSECRET") {
		t.Fatal("token leaked in error")
	}

	ok, data, _, _ = callEnvelope(t, router, "debrid.providers.list", `{}`)
	if !ok {
		t.Fatal("list failed")
	}
	listRaw, _ := json.Marshal(data)
	if strings.Contains(string(listRaw), "SUPERSECRET") {
		t.Fatalf("token leaked in list: %s", string(listRaw))
	}

	ok, _, _, _ = callEnvelope(t, router, "debrid.providers.toggle", `{"id":"`+id+`","enabled":false}`)
	if !ok {
		t.Fatal("toggle failed")
	}
	ok, _, _, _ = callEnvelope(t, router, "debrid.providers.reorder", `{"ids":["`+id+`"]}`)
	if !ok {
		t.Fatal("reorder failed")
	}

	ok, data, _, _ = callEnvelope(t, router, "cache.album", `{"album_mbid":"mbid-1","artist_name":"A","album_title":"B","tracks":[{"track_key":"t1","title":"One"}]}`)
	if !ok || data["queued"].(float64) != 1 {
		t.Fatalf("cache.album: %+v", data)
	}
	ok, data, _, _ = callEnvelope(t, router, "cache.album.status", `{}`)
	if !ok {
		t.Fatal("cache.album.status failed")
	}
	if _, exists := data["items"]; !exists {
		t.Fatalf("status missing items: %+v", data)
	}

	ok, data, _, _ = callEnvelope(t, router, "stream.prefetch", `{"request_token":1,"track":{"recording_mbid":"r1","title":"A"},"next_track":{"recording_mbid":"r2","title":"B"},"queue_kind":"party"}`)
	if !ok || data["accepted"] != false || data["reason"] != "queue_excluded" {
		t.Fatalf("prefetch party: %+v", data)
	}

	eventsMu.Lock()
	joined := strings.Join(events, "\n")
	eventsMu.Unlock()
	if strings.Contains(joined, "SUPERSECRET") {
		t.Fatal("token leaked through events")
	}
}

func TestM11GlobalSharesStorageAndDerivedMountGuards(t *testing.T) {
	mock := &m11MockDaemon{}
	router, _, cleanup := startM11Router(t, mock)
	defer cleanup()

	ok, data, errMsg, _ := callEnvelope(t, router, "globalShares.preview", `{"local_path":"/music/shared","title":"Shared"}`)
	if !ok || data["persisted"] != false || data["preview"] != true {
		t.Fatalf("preview: ok=%v data=%+v err=%s", ok, data, errMsg)
	}
	groups := data["groups"].([]any)
	state := groups[0].(map[string]any)
	if state["state"] != "PENDING" {
		t.Fatalf("preview state must be PENDING, got %+v", state)
	}

	ok, data, _, _ = callEnvelope(t, router, "globalShares.add", `{"local_path":"/music/shared","title":"Shared","skip_materialization":false}`)
	if !ok || data["persisted"] != true {
		t.Fatalf("add: %+v", data)
	}

	ok, _, _, code := callEnvelope(t, router, "globalShares.setOverride", `{"global_share_id":"gsh-1","group_id":"grp-self","action":"ENABLE"}`)
	if ok || code != "tier_self_override_forbidden" {
		t.Fatalf("SELF override should be rejected, got ok=%v code=%s", ok, code)
	}
	mock.mu.Lock()
	if len(mock.overrideCalls) != 0 {
		mock.mu.Unlock()
		t.Fatal("SELF override reached the daemon")
	}
	mock.mu.Unlock()

	ok, _, _, _ = callEnvelope(t, router, "globalShares.setOverride", `{"global_share_id":"gsh-1","group_id":"grp-priv","action":"ENABLE"}`)
	if !ok {
		t.Fatal("private override failed")
	}

	ok, data, _, _ = callEnvelope(t, router, "globalShares.remove", `{"global_share_id":"gsh-1"}`)
	if !ok || data["revoked_group_count"].(float64) != 1 {
		t.Fatalf("remove: %+v", data)
	}
	mock.mu.Lock()
	if len(mock.removeGlobalReqs) != 1 || mock.removeGlobalReqs[0].GetKeepManifests() {
		mock.mu.Unlock()
		t.Fatal("remove must default keep_manifests=false")
	}
	mock.mu.Unlock()

	// Derived mount: shares.remove must be rejected before the RPC.
	ok, _, _, code = callEnvelope(t, router, "shares.remove", `{"group_id":"grp-priv","mount_id":"m-derived","revoke_manifest":true}`)
	if ok || code != "derived_mount" {
		t.Fatalf("derived removal: ok=%v code=%s", ok, code)
	}
	mock.mu.Lock()
	if mock.removeMountCalls != 0 {
		mock.mu.Unlock()
		t.Fatal("derived removal reached RemoveShareMount")
	}
	mock.mu.Unlock()

	ok, _, _, _ = callEnvelope(t, router, "shares.remove", `{"group_id":"grp-priv","mount_id":"m-explicit","revoke_manifest":true}`)
	if !ok {
		t.Fatal("explicit removal failed")
	}

	ok, data, _, _ = callEnvelope(t, router, "storage.get", `{}`)
	if !ok || data["mutation_allowed"] != true || data["local_daemon"] != true {
		t.Fatalf("storage.get: %+v", data)
	}
	ok, data, _, _ = callEnvelope(t, router, "storage.validate", `{"pool_dir":"/data/newpool","create_if_missing":true}`)
	if !ok || data["persisted"] != false {
		t.Fatalf("storage.validate: %+v", data)
	}
	mock.mu.Lock()
	if len(mock.setStorageReqs) != 1 || !mock.setStorageReqs[0].GetValidateOnly() {
		mock.mu.Unlock()
		t.Fatal("validate must set validate_only")
	}
	mock.mu.Unlock()

	ok, _, _, code = callEnvelope(t, router, "storage.set", `{"pool_dir":"/data/newpool","reset_pool_dir":true}`)
	if ok || code != "invalid_argument" {
		t.Fatalf("reset+path must be rejected: ok=%v code=%s", ok, code)
	}
	ok, data, _, _ = callEnvelope(t, router, "storage.set", `{"pool_dir":"/data/newpool","create_if_missing":true}`)
	if !ok || data["persisted"] != true {
		t.Fatalf("storage.set: %+v", data)
	}
}

type m11UnsupportedMock struct {
	pbv1.UnimplementedDaemonServiceServer
}

func (m *m11UnsupportedMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.9.0-old"}, nil
}

func (m *m11UnsupportedMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.9.0-old", UserId: "user"}, nil
}

func TestM11UnsupportedDaemonCapabilitiesAndCodes(t *testing.T) {
	router, _, cleanup := startM11Router(t, &m11UnsupportedMock{})
	defer cleanup()

	ok, data, _, _ := callEnvelope(t, router, "debrid.providers.list", `{}`)
	if !ok || data["supported"] != false {
		t.Fatalf("debrid list on old daemon: %+v", data)
	}
	ok, _, _, code := callEnvelope(t, router, "storage.get", `{}`)
	if ok || code != "unsupported_daemon" {
		t.Fatalf("storage.get on old daemon: ok=%v code=%s", ok, code)
	}
	ok, _, _, code = callEnvelope(t, router, "globalShares.list", `{}`)
	if ok || code != "unsupported_daemon" {
		t.Fatalf("globalShares.list on old daemon: ok=%v code=%s", ok, code)
	}
	ok, data, _, _ = callEnvelope(t, router, "stream.prefetch", `{"request_token":2,"track":{"recording_mbid":"r1","title":"A"},"next_track":{"recording_mbid":"r2","title":"B"},"queue_kind":"context"}`)
	if !ok || data["accepted"] != true {
		t.Fatalf("prefetch of Tier 1-3 must still be accepted on an old daemon: %+v", data)
	}
}
