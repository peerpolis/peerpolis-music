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

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 75.1: cross-device inventory and per-version actions.

type m75_1Mock struct {
	pbv1.UnimplementedDaemonServiceServer
	mu sync.Mutex

	peer        *pbv1.LibraryInventoryStateV1
	unsupported bool
	published   []*pbv1.LibraryInventoryStateV1
	deviceName  string
}

func (m *m75_1Mock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.62.0"}, nil
}

func (m *m75_1Mock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	name := m.deviceName
	if name == "" {
		name = "test-device"
	}
	return &pbv1.GetNodeStatusResponse{Version: "0.62.0", UserId: "user", DeviceName: name}, nil
}

func (m *m75_1Mock) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{LibraryDir: "/tmp/library", ActiveLibraryDir: "/tmp/library", FreeBytes: 1 << 30, MarkerState: "ok"}, nil
}

func (m *m75_1Mock) GetLibraryStats(context.Context, *pbv1.GetLibraryStatsRequest) (*pbv1.GetLibraryStatsResponse, error) {
	return &pbv1.GetLibraryStatsResponse{Items: 1, Bytes: 10, PinsDeliberate: 1}, nil
}

func (m *m75_1Mock) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{}, nil
}

func (m *m75_1Mock) PublishLibraryInventoryState(_ context.Context, req *pbv1.PublishLibraryInventoryStateRequest) (*pbv1.PublishLibraryInventoryStateResponse, error) {
	if m.unsupported {
		return nil, status.Error(codes.Unimplemented, "unsupported")
	}
	m.mu.Lock()
	m.published = append(m.published, req.GetState())
	m.mu.Unlock()
	return &pbv1.PublishLibraryInventoryStateResponse{Revision: uint64(len(m.published)), UpdatedAtMs: time.Now().UnixMilli()}, nil
}

func (m *m75_1Mock) GetLibraryInventoryState(context.Context, *pbv1.GetLibraryInventoryStateRequest) (*pbv1.GetLibraryInventoryStateResponse, error) {
	if m.unsupported {
		return nil, status.Error(codes.Unimplemented, "unsupported")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.peer == nil {
		return &pbv1.GetLibraryInventoryStateResponse{}, nil
	}
	return &pbv1.GetLibraryInventoryStateResponse{States: []*pbv1.LibraryInventoryStateV1{m.peer}}, nil
}

func (m *m75_1Mock) publishedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.published)
}

func startM75_1Mock(t *testing.T, mock *m75_1Mock) *daemon.Client {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			return client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("client never connected/probed")
	return nil
}

func m75_1PeerState() *pbv1.LibraryInventoryStateV1 {
	return &pbv1.LibraryInventoryStateV1{
		DeviceId:    "peer-device-id-secret",
		DeviceName:  "Studio laptop",
		Revision:    3,
		UpdatedAtMs: time.Now().UnixMilli(),
		TotalTracks: 1,
		TotalBytes:  4200,
		Entries: []*pbv1.LibraryInventoryEntryV1{{
			TrackKey:       "track:artist|song",
			RecordingMbid:  "11111111-1111-1111-1111-111111111111",
			Title:          "Song",
			Artist:         "Artist",
			Album:          "Album",
			SizeBytes:      4200,
			Codec:          "FLAC",
			SampleRateHz:   96_000,
			BitDepth:       24,
			Channels:       2,
			PinKind:        "deliberate",
			VersionCount:   1,
			VerifiedAtUnix: time.Now().Unix(),
		}},
	}
}

func TestM75_1PeerInventoryRequiresNoDeviceID(t *testing.T) {
	mock := &m75_1Mock{peer: m75_1PeerState()}
	client := startM75_1Mock(t, mock)
	base := t.TempDir()
	db, err := library.Open(context.Background(), filepath.Join(base, "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	r := &Router{offlineStore: library.NewOfflinePinStore(db), daemonClient: client}

	data, raw := m75_1Invoke(t, r.handleLibraryOfflineInventory, map[string]any{"device": "self"})
	devices, _ := data["devices"].([]any)
	var peerRef string
	for _, rawDevice := range devices {
		device, _ := rawDevice.(map[string]any)
		if device["kind"] == "peer_device" {
			peerRef, _ = device["device_ref"].(string)
			if device["label"] != "Studio laptop" {
				t.Fatalf("peer label = %v", device["label"])
			}
		}
	}
	if peerRef == "" {
		t.Fatalf("peer device missing from inventory: %v", devices)
	}
	if strings.Contains(raw, "peer-device-id-secret") || strings.Contains(raw, "device_id") {
		t.Fatalf("payload leaked a device id: %s", raw)
	}

	peerData, peerRaw := m75_1Invoke(t, r.handleLibraryOfflineInventory, map[string]any{"device": peerRef})
	items, _ := peerData["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("peer items = %v", items)
	}
	item, _ := items[0].(map[string]any)
	if item["state"] != "available_on_device" || item["origin"] != "peer_device" ||
		item["title"] != "Song" || item["pin_kind"] != "deliberate" {
		t.Fatalf("peer item = %v", item)
	}
	for _, needle := range []string{"peer-device-id-secret", "/home", "/tmp", "sha256:", "file://", "http://"} {
		if strings.Contains(peerRaw, needle) {
			t.Fatalf("peer payload leaked %q: %s", needle, peerRaw)
		}
	}
}

func TestM75_1PublishInventoryIsBoundedAndSanitized(t *testing.T) {
	mock := &m75_1Mock{}
	client := startM75_1Mock(t, mock)
	base := t.TempDir()
	db, err := library.Open(context.Background(), filepath.Join(base, "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	store := library.NewOfflinePinStore(db)
	if _, err := store.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "track:a", TrackKey: "track:a",
		Title: "Alpha", Artist: "Artist", Album: "Album", Status: library.OfflineStatusPinned,
		PinKind: library.PinKindDeliberate, LibraryState: "present", SizeBytes: 42,
	}); err != nil {
		t.Fatal(err)
	}
	r := &Router{offlineStore: store, daemonClient: client}
	r.publishOfflineInventory(context.Background())
	if mock.publishedCount() == 0 {
		t.Fatal("inventory was not published")
	}
	mock.mu.Lock()
	state := mock.published[len(mock.published)-1]
	mock.mu.Unlock()
	if len(state.GetEntries()) != 1 || state.GetEntries()[0].GetTitle() != "Alpha" ||
		state.GetTotalTracks() != 1 || state.GetTotalBytes() != 42 {
		t.Fatalf("published state = %+v", state)
	}
	// A second identical publish inside the heartbeat window must be skipped.
	before := mock.publishedCount()
	r.publishOfflineInventory(context.Background())
	if mock.publishedCount() != before {
		t.Fatal("unchanged inventory republished inside the heartbeat window")
	}
}

func TestM75_1UnsupportedDaemonDegrades(t *testing.T) {
	mock := &m75_1Mock{unsupported: true}
	client := startM75_1Mock(t, mock)
	base := t.TempDir()
	db, err := library.Open(context.Background(), filepath.Join(base, "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	r := &Router{offlineStore: library.NewOfflinePinStore(db), daemonClient: client}
	r.publishOfflineInventory(context.Background())
	data, _ := m75_1Invoke(t, r.handleLibraryOfflineInventory, map[string]any{"device": "self"})
	devices, _ := data["devices"].([]any)
	if len(devices) != 1 {
		t.Fatalf("unsupported daemon must not add peer devices: %v", devices)
	}
	if code := m75_1InvokeErr(t, r.handleLibraryOfflineInventory, map[string]any{"device": "d_deadbeef"}); code != "unsupported" {
		t.Fatalf("unknown device code = %q", code)
	}
}

func TestM75_1RemoveLocalFileRequiresConfirmAndDeletesPin(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "version.flac")
	if err := os.WriteFile(path, m75FlacBytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	trackKey := "track:remove"
	pin := m75SeedPin(t, r, library.OfflineScopeTrack, trackKey, trackKey, "Remove",
		library.PinKindDeliberate, "present", "sha256:"+strings.Repeat("7", 64), path, 64)

	data, _ := m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Remove"})
	files, _ := data["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("expected one file, got %v", files)
	}
	file, _ := files[0].(map[string]any)
	fileID, _ := file["file_id"].(string)

	if code := m75CallErr(t, r, "library.files.remove", map[string]any{
		"file_id": fileID, "track_key": trackKey, "title": "Remove",
	}); code != "confirm_required" {
		t.Fatalf("missing confirm code = %q", code)
	}
	removed, raw := m75Call(t, r, "library.files.remove", map[string]any{
		"file_id": fileID, "track_key": trackKey, "title": "Remove",
		"active_candidate_id": "offline:" + pin.PinID, "confirm": true,
	})
	if removed["removed"] != true || removed["active_removed"] != true {
		t.Fatalf("remove result = %v", removed)
	}
	if remaining, _ := removed["remaining_files"].(float64); remaining != 0 {
		t.Fatalf("remaining_files = %v, want 0", removed["remaining_files"])
	}
	if strings.Contains(raw, path) || strings.Contains(raw, dir) {
		t.Fatalf("remove response leaked a path: %s", raw)
	}
	// The pin row is gone, so the inspector no longer lists it.
	after, _ := m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Remove"})
	afterFiles, _ := after["files"].([]any)
	if len(afterFiles) != 0 {
		t.Fatalf("removed pin still listed: %v", afterFiles)
	}
}

func TestM75_1RefusesToRemoveLibraryManagedFile(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "mirrored.opus")
	if err := os.WriteFile(path, []byte("mirror-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	trackKey := "track:mirror-only"
	m75SeedMirror(t, r, trackKey, "sha256:"+strings.Repeat("8", 64), path, 15)
	data, _ := m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Title " + trackKey})
	files, _ := data["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("expected mirror file, got %v", files)
	}
	fileID, _ := files[0].(map[string]any)["file_id"].(string)
	if code := m75CallErr(t, r, "library.files.remove", map[string]any{
		"file_id": fileID, "track_key": trackKey, "title": "Title " + trackKey, "confirm": true,
	}); code != "unsupported" {
		t.Fatalf("managed file removal code = %q", code)
	}
}

func TestM75_1PreferredVersionWinsResolution(t *testing.T) {
	r := startM75Router(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "first.flac")
	second := filepath.Join(dir, "second.flac")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, m75FlacBytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	trackKey := "track:preferred"
	pinFirst := m75SeedPin(t, r, library.OfflineScopeTrack, trackKey, trackKey, "Preferred",
		library.PinKindDeliberate, "present", "sha256:"+strings.Repeat("a", 64), first, 64)
	pinSecond := m75SeedPin(t, r, library.OfflineScopeAlbum, "album:p", trackKey, "Preferred",
		library.PinKindAutoCache, "present", "sha256:"+strings.Repeat("b", 64), second, 64)
	_ = pinFirst

	data, _ := m75Call(t, r, "library.files.track", map[string]any{"track_key": trackKey, "title": "Preferred"})
	files, _ := data["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("expected two versions, got %v", files)
	}
	var secondFileID string
	for _, raw := range files {
		file, _ := raw.(map[string]any)
		if file["pin_kind"] == library.PinKindAutoCache {
			secondFileID, _ = file["file_id"].(string)
		}
	}
	if secondFileID == "" {
		t.Fatalf("auto-cache file missing: %v", files)
	}

	resolved, _ := m75Call(t, r, "stream.resolve", map[string]any{
		"track": map[string]any{
			"title":             "Preferred",
			"artist_name":       "Artist " + trackKey,
			"preferred_file_id": secondFileID,
		},
		"include_external": false,
	})
	candidates, _ := resolved["candidates"].([]any)
	if len(candidates) == 0 {
		t.Fatalf("no candidates: %v", resolved)
	}
	top, _ := candidates[0].(map[string]any)
	if top["candidate_id"] != "offline:"+pinSecond.PinID {
		t.Fatalf("preferred version not first: %v", top)
	}
}

func m75_1Invoke(t *testing.T, fn func(context.Context, []byte) []byte, payload any) (map[string]any, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := fn(context.Background(), raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("decode: %v (%s)", err, string(envBytes))
	}
	if !env.OK {
		t.Fatalf("handler failed (%s): %s", env.Code, env.Error)
	}
	return env.Data, string(envBytes)
}

func m75_1InvokeErr(t *testing.T, fn func(context.Context, []byte) []byte, payload any) string {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := fn(context.Background(), raw)
	var env struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if env.OK {
		t.Fatal("handler unexpectedly succeeded")
	}
	return env.Code
}
