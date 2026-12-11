package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 71 command tests. The fake daemon is a real gRPC server over
// loopback so the capability probe, the wrappers and the command handlers run
// exactly as they do in production. Nothing here touches the network or a
// metadata provider.

type m71MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu                 sync.Mutex
	version            string
	deviceName         string
	states             []*pbv1.ContinuityStateV1
	rejectContinuity   bool
	publishErr         error
	publishResponse    *pbv1.PublishContinuityStateResponse
	libraryItems       []*pbv1.LibraryItemInfo
	getCalls           int
	publishCalls       []*pbv1.ContinuityStateV1
	resolveCalls       int
	lastMaxAgeDays     uint32
	continuityRejected int
}

func (m *m71MockDaemon) reportedVersion() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.version != "" {
		return m.version
	}
	return "0.56.1"
}

func (m *m71MockDaemon) nodeDeviceName() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deviceName != "" {
		return m.deviceName
	}
	return "Desktop"
}

func (m *m71MockDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: m.reportedVersion()}, nil
}

func (m *m71MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           m.reportedVersion(),
		UserId:            "user-m71",
		NodePeerId:        "12D3KooWM71Node",
		DeviceName:        m.nodeDeviceName(),
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *m71MockDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *m71MockDaemon) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	return &pbv1.GetDiagnosticsResponse{}, nil
}

func (m *m71MockDaemon) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	// Successful probe: the unified library capability must be on for the
	// content_id/pieces_root resolution tiers to be reachable.
	return &pbv1.GetLibraryConfigResponse{LibraryDir: "/tmp/m71-lib", ActiveLibraryDir: "/tmp/m71-lib", MarkerState: "ok"}, nil
}

func (m *m71MockDaemon) ResolveLibraryPath(_ context.Context, req *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolveCalls++
	key := req.GetKey()
	for _, item := range m.libraryItems {
		if key.GetContentId() != "" && item.GetContentId() == key.GetContentId() {
			return &pbv1.ResolveLibraryPathResponse{Found: true, Item: proto.Clone(item).(*pbv1.LibraryItemInfo), AbsPath: "/home/secret/library/file.flac"}, nil
		}
		if len(key.GetPiecesRoot()) > 0 && string(item.GetPiecesRoot()) == string(key.GetPiecesRoot()) {
			return &pbv1.ResolveLibraryPathResponse{Found: true, Item: proto.Clone(item).(*pbv1.LibraryItemInfo), AbsPath: "/home/secret/library/file.flac"}, nil
		}
	}
	return &pbv1.ResolveLibraryPathResponse{}, nil
}

func (m *m71MockDaemon) GetContinuityState(_ context.Context, req *pbv1.GetContinuityStateRequest) (*pbv1.GetContinuityStateResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejectContinuity {
		m.continuityRejected++
		return nil, status.Error(codes.Unimplemented, "unknown method GetContinuityState")
	}
	m.getCalls++
	m.lastMaxAgeDays = req.GetMaxAgeDays()
	maxAgeDays := req.GetMaxAgeDays()
	if maxAgeDays == 0 {
		maxAgeDays = 30
	}
	cutoff := time.Now().UTC().Add(-time.Duration(maxAgeDays) * 24 * time.Hour).UnixMilli()
	out := make([]*pbv1.ContinuityStateV1, 0, len(m.states))
	for _, state := range m.states {
		if state.GetUpdatedAtMs() > 0 && state.GetUpdatedAtMs() < cutoff {
			continue
		}
		out = append(out, proto.Clone(state).(*pbv1.ContinuityStateV1))
	}
	return &pbv1.GetContinuityStateResponse{States: out}, nil
}

func (m *m71MockDaemon) PublishContinuityState(_ context.Context, req *pbv1.PublishContinuityStateRequest) (*pbv1.PublishContinuityStateResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rejectContinuity {
		return nil, status.Error(codes.Unimplemented, "unknown method PublishContinuityState")
	}
	if req.GetState() != nil {
		m.publishCalls = append(m.publishCalls, proto.Clone(req.GetState()).(*pbv1.ContinuityStateV1))
	}
	if m.publishErr != nil {
		return nil, m.publishErr
	}
	if m.publishResponse != nil {
		return proto.Clone(m.publishResponse).(*pbv1.PublishContinuityStateResponse), nil
	}
	return &pbv1.PublishContinuityStateResponse{Revision: 1, UpdatedAtMs: time.Now().UTC().UnixMilli()}, nil
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

type m71Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM71Router(t *testing.T, mock *m71MockDaemon) (*Router, *config.SettingsStore) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(server, mock)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:         lis.Addr().String(),
		InitialBackoff:   20 * time.Millisecond,
		DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			store, storeErr := config.NewSettingsStore(filepath.Join(t.TempDir(), "settings.json"))
			if storeErr != nil {
				t.Fatalf("settings store: %v", storeErr)
			}
			return &Router{daemonClient: client, settingsStore: store}, store
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon client never connected/probed")
	return nil, nil
}

func m71JSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return raw
}

func m71Decode(t *testing.T, raw []byte) m71Envelope {
	t.Helper()
	var env m71Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (raw=%s)", err, string(raw))
	}
	return env
}

func m71List(t *testing.T, router *Router, request any) (continuityListResponse, m71Envelope) {
	t.Helper()
	env := m71Decode(t, router.handleContinuityList(context.Background(), router.daemonClient, router.settingsStore, m71JSON(t, request)))
	if !env.OK {
		t.Fatalf("continuity.list failed: code=%q error=%q", env.Code, env.Error)
	}
	var response continuityListResponse
	if err := json.Unmarshal(env.Data, &response); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	return response, env
}

func m71Continue(t *testing.T, router *Router, deviceID string) (continuityContinueResponse, m71Envelope) {
	t.Helper()
	env := m71Decode(t, router.handleContinuityContinue(context.Background(), router.daemonClient, router.settingsStore,
		m71JSON(t, map[string]any{"device_id": deviceID})))
	if !env.OK {
		t.Fatalf("continuity.continue failed: code=%q error=%q", env.Code, env.Error)
	}
	var response continuityContinueResponse
	if err := json.Unmarshal(env.Data, &response); err != nil {
		t.Fatalf("decode continue: %v", err)
	}
	return response, env
}

func m71Publish(t *testing.T, router *Router, request any) (continuityPublishResponse, m71Envelope) {
	t.Helper()
	env := m71Decode(t, router.handleContinuityPublish(context.Background(), router.daemonClient, router.settingsStore, m71JSON(t, request)))
	if !env.OK {
		return continuityPublishResponse{}, env
	}
	var response continuityPublishResponse
	if err := json.Unmarshal(env.Data, &response); err != nil {
		t.Fatalf("decode publish: %v", err)
	}
	return response, env
}

const m71TestContentID = "sha256:1111111111111111111111111111111111111111111111111111111111111111"

func m71State(deviceID, name string, updatedAt int64, playing bool) *pbv1.ContinuityStateV1 {
	return &pbv1.ContinuityStateV1{
		DeviceId:      deviceID,
		DeviceName:    name,
		UpdatedAtMs:   updatedAt,
		Revision:      1,
		Playing:       playing,
		ContentId:     m71TestContentID,
		RecordingMbid: "mbid-" + deviceID,
		Title:         "Nightfall",
		Artist:        "Aurora Fields",
		PositionMs:    91000,
		QueueKind:     "context",
		ContextIndex:  1,
		ContextCount:  3,
		Queue: []*pbv1.ContinuityQueueItem{
			{Title: "Intro", Artist: "Aurora Fields", RecordingMbid: "mbid-intro", DurationMs: 120000},
			{Title: "Nightfall", Artist: "Aurora Fields", RecordingMbid: "mbid-" + deviceID, DurationMs: 214000},
			{Title: "Next", Artist: "Aurora Fields", RecordingMbid: "mbid-next", DurationMs: 200000},
		},
	}
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestM71ContinuityListAndFreshness(t *testing.T) {
	now := time.Now().UTC()
	mock := &m71MockDaemon{}
	laptop := m71State("dev-laptop", "Laptop", now.Add(-42*time.Second).UnixMilli(), true)
	laptop.Revision = 7
	// A duplicate device_id with an older timestamp must be ignored in favour of
	// the newest revision.
	staleDuplicate := m71State("dev-laptop", "Laptop", now.Add(-3*time.Hour).UnixMilli(), false)
	staleDuplicate.Revision = 3
	tablet := m71State("dev-tablet", "Tablet", now.Add(-7*time.Minute).UnixMilli(), true)
	tablet.Revision = 2
	self := m71State("dev-desktop", "Desktop", now.Add(-2*time.Hour).UnixMilli(), false)
	self.Revision = 9
	future := m71State("dev-future", "Future", now.Add(time.Hour).UnixMilli(), false)
	future.QueueKind = "radio"
	future.Queue = nil
	future.ContextCount = 0
	future.ContextIndex = 0
	expired := m71State("dev-expired", "Expired", now.Add(-31*24*time.Hour).UnixMilli(), false)
	mock.states = []*pbv1.ContinuityStateV1{laptop, staleDuplicate, tablet, self, future, expired}

	router, _ := startM71Router(t, mock)
	response, env := m71List(t, router, map[string]any{"max_age_days": 30})
	if !response.Supported || !response.Probed || !response.Connected {
		t.Fatalf("expected supported/probed/connected, got %+v", response)
	}
	if !response.Enabled || !response.PromptEnabled {
		t.Fatalf("expected enabled defaults, got %+v", response)
	}
	if response.SelfDeviceName != "Desktop" {
		t.Fatalf("self device name = %q", response.SelfDeviceName)
	}
	if len(response.Devices) != 4 {
		t.Fatalf("expected 4 devices (expired dropped, duplicate merged), got %d: %+v", len(response.Devices), response.Devices)
	}
	byName := map[string]continuityDeviceView{}
	for _, device := range response.Devices {
		byName[device.DeviceName] = device
	}
	if _, present := byName["Expired"]; present {
		t.Fatalf("31-day state must not be returned: %+v", byName["Expired"])
	}
	if byName["Laptop"].Revision != 7 || byName["Laptop"].State != continuityStatePlayingNow {
		t.Fatalf("laptop row: %+v", byName["Laptop"])
	}
	if byName["Tablet"].State != continuityStatePlayingStale {
		t.Fatalf("tablet must be playing_stale, got %q", byName["Tablet"].State)
	}
	if byName["Future"].AgeMS != 0 || byName["Future"].State != continuityStateRadio {
		t.Fatalf("future timestamp must clamp to age 0: %+v", byName["Future"])
	}
	if !byName["Desktop"].IsSelf {
		t.Fatalf("desktop must be marked as self: %+v", byName["Desktop"])
	}
	if response.SelfAmbiguous {
		t.Fatalf("unique names must not be ambiguous")
	}
	if response.Devices[len(response.Devices)-1].DeviceName != "Desktop" {
		t.Fatalf("self row must sort last, got %+v", response.Devices[len(response.Devices)-1])
	}
	if byName["Laptop"].IsSelf || byName["Tablet"].IsSelf {
		t.Fatalf("only the matching name may be self")
	}
	if byName["Laptop"].Queue.Count != 3 || byName["Laptop"].Queue.Index != 1 || byName["Laptop"].Queue.Kind != "context" {
		t.Fatalf("queue summary: %+v", byName["Laptop"].Queue)
	}
	if byName["Laptop"].Resolution != continuityResolutionContentID {
		t.Fatalf("resolution = %q", byName["Laptop"].Resolution)
	}
	if !byName["Laptop"].Resumable {
		t.Fatalf("laptop must be resumable")
	}
	if !response.Prompt.Allowed || response.Prompt.DeviceName != "Laptop" {
		t.Fatalf("prompt must offer the freshest other device: %+v", response.Prompt)
	}
	if response.Prompt.Track == nil || response.Prompt.Track.Title != "Nightfall" {
		t.Fatalf("prompt track: %+v", response.Prompt.Track)
	}
	for _, secret := range []string{"group_", "abs_path", "sha256:", "://"} {
		if strings.Contains(string(env.Data), secret) {
			t.Fatalf("continuity.list leaked %q: %s", secret, string(env.Data))
		}
	}

	// Two identical names must never produce a confident self label.
	ambiguousMock := &m71MockDaemon{}
	ambiguousMock.states = []*pbv1.ContinuityStateV1{
		m71State("dev-a", "Desktop", now.Add(-time.Minute).UnixMilli(), false),
		m71State("dev-b", "Desktop", now.Add(-2*time.Minute).UnixMilli(), false),
	}
	ambiguousRouter, _ := startM71Router(t, ambiguousMock)
	ambiguousResponse, _ := m71List(t, ambiguousRouter, map[string]any{})
	if !ambiguousResponse.SelfAmbiguous {
		t.Fatalf("duplicate names must set self_ambiguous")
	}
	for _, device := range ambiguousResponse.Devices {
		if device.IsSelf {
			t.Fatalf("no row may be labelled self when the name is ambiguous: %+v", device)
		}
	}
	if ambiguousResponse.Prompt.Allowed {
		t.Fatalf("ambiguous self must suppress the prompt, got %+v", ambiguousResponse.Prompt)
	}
}

func TestM71ContinueResolvesTrackAndQueue(t *testing.T) {
	now := time.Now().UTC()
	root := strings.Repeat("ab", 32)
	item := &pbv1.LibraryItemInfo{
		ContentId: m71TestContentID,
		Title:     "Nightfall",
		Artist:    "Aurora Fields",
		Album:     "Slow Light",
		State:     "present",
	}

	t.Run("content_id", func(t *testing.T) {
		mock := &m71MockDaemon{libraryItems: []*pbv1.LibraryItemInfo{item}}
		state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
		state.Title = "Nightfall (sender)"
		state.Queue = []*pbv1.ContinuityQueueItem{
			{Title: "Intro", Artist: "Aurora Fields", RecordingMbid: "mbid-intro", DurationMs: 120000},
			{Title: "Nightfall", Artist: "Aurora Fields", RecordingMbid: "mbid-dev-laptop", DurationMs: 214000},
			{Title: "Next", Artist: "Aurora Fields", RecordingMbid: "mbid-next", DurationMs: 200000},
		}
		state.ContextIndex = 1
		state.PositionMs = 91000
		mock.states = []*pbv1.ContinuityStateV1{state}

		router, _ := startM71Router(t, mock)
		resolvedBefore := mock.resolveCalls
		response, _ := m71Continue(t, router, "dev-laptop")
		if response.Resolution != continuityResolutionContentID {
			t.Fatalf("resolution = %q", response.Resolution)
		}
		if mock.resolveCalls-resolvedBefore != 1 {
			t.Fatalf("expected exactly one library lookup, got %d", mock.resolveCalls-resolvedBefore)
		}
		if response.Session == nil {
			t.Fatalf("expected a session")
		}
		if response.Session.CurrentIndex != 1 || response.Session.TotalCount != 3 {
			t.Fatalf("session index/count: %+v", response.Session)
		}
		if response.Session.PositionMS != 91000 {
			t.Fatalf("position = %d", response.Session.PositionMS)
		}
		if got := response.Session.ContextTracks[1]["title"]; got != "Nightfall" {
			t.Fatalf("current title = %v", got)
		}
		if response.Session.ContextTracks[1]["recording_mbid"] != "mbid-dev-laptop" {
			t.Fatalf("track identity: %+v", response.Session.ContextTracks[1])
		}
		if strings.Contains(mustJSONString(t, response), "/home/secret") {
			t.Fatalf("continue response leaked a local path: %s", mustJSONString(t, response))
		}
	})

	t.Run("pieces_root_after_content_id_miss", func(t *testing.T) {
		rootItem := &pbv1.LibraryItemInfo{ContentId: "sha256:" + strings.Repeat("2", 64), Title: "Nightfall", Artist: "Aurora Fields", Album: "Slow Light"}
		rootItem.PiecesRoot = mustHex(t, root)
		mock := &m71MockDaemon{libraryItems: []*pbv1.LibraryItemInfo{rootItem}}
		state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
		state.ContentId = "sha256:" + strings.Repeat("3", 64) // not in the library
		state.PiecesRoot = mustHex(t, root)
		mock.states = []*pbv1.ContinuityStateV1{state}

		router, _ := startM71Router(t, mock)
		before := mock.resolveCalls
		response, _ := m71Continue(t, router, "dev-laptop")
		if response.Resolution != continuityResolutionPieces {
			t.Fatalf("resolution = %q", response.Resolution)
		}
		if mock.resolveCalls-before != 2 {
			t.Fatalf("expected content_id then pieces_root lookups, got %d", mock.resolveCalls-before)
		}
	})

	t.Run("mbid_no_library_lookup", func(t *testing.T) {
		mock := &m71MockDaemon{}
		state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
		state.ContentId = ""
		state.PiecesRoot = nil
		mock.states = []*pbv1.ContinuityStateV1{state}

		router, _ := startM71Router(t, mock)
		before := mock.resolveCalls
		response, _ := m71Continue(t, router, "dev-laptop")
		if response.Resolution != continuityResolutionMBID {
			t.Fatalf("resolution = %q", response.Resolution)
		}
		if mock.resolveCalls != before {
			t.Fatalf("mbid tier must not hit the library, calls=%d", mock.resolveCalls-before)
		}
		if response.Session == nil || response.Session.TotalCount != 3 {
			t.Fatalf("session: %+v", response.Session)
		}
	})

	t.Run("display_metadata_defers_to_search", func(t *testing.T) {
		mock := &m71MockDaemon{}
		state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
		state.ContentId = ""
		state.PiecesRoot = nil
		state.RecordingMbid = ""
		state.ContextIndex = 0
		state.ContextCount = 0
		state.Queue = nil
		state.Title = "Nightfall"
		state.Artist = "Aurora Fields"
		mock.states = []*pbv1.ContinuityStateV1{state}

		router, _ := startM71Router(t, mock)
		response, _ := m71Continue(t, router, "dev-laptop")
		if response.Resolution != continuityResolutionDisplay || !response.DeferredSearch {
			t.Fatalf("expected deferred search, got %+v", response)
		}
		if response.SearchQuery != "Nightfall Aurora Fields" {
			t.Fatalf("search query = %q", response.SearchQuery)
		}
		if response.Session != nil {
			t.Fatalf("a display-metadata state must not produce a session")
		}
	})

	t.Run("queue_skips_dedupes_and_clamps", func(t *testing.T) {
		mock := &m71MockDaemon{libraryItems: []*pbv1.LibraryItemInfo{item}}
		state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
		state.Queue = []*pbv1.ContinuityQueueItem{
			{Title: "Nightfall", Artist: "Aurora Fields", RecordingMbid: "mbid-dev-laptop", DurationMs: 214000},
			{Title: "   ", Artist: "Aurora Fields"},
			{Title: "Nightfall", Artist: "Aurora Fields", RecordingMbid: "mbid-dev-laptop", DurationMs: 214000},
			{Title: "Next", Artist: "Aurora Fields", RecordingMbid: "mbid-next", DurationMs: 200000},
		}
		state.ContextIndex = 0
		state.ContextCount = 4
		state.PositionMs = 300000 // exceeds the current track duration
		mock.states = []*pbv1.ContinuityStateV1{state}

		router, _ := startM71Router(t, mock)
		response, _ := m71Continue(t, router, "dev-laptop")
		session := response.Session
		if session == nil {
			t.Fatalf("expected a session")
		}
		if session.TotalCount != 2 || session.CurrentIndex != 0 {
			t.Fatalf("session counts: %+v", session)
		}
		if session.SkippedCount != 1 || session.DedupedCount != 1 {
			t.Fatalf("skipped/deduped = %d/%d", session.SkippedCount, session.DedupedCount)
		}
		if session.PositionMS != 214000 {
			t.Fatalf("position must clamp to duration, got %d", session.PositionMS)
		}
	})

	t.Run("unknown_device", func(t *testing.T) {
		mock := &m71MockDaemon{}
		mock.states = []*pbv1.ContinuityStateV1{m71State("dev-laptop", "Laptop", now.UnixMilli(), false)}
		router, _ := startM71Router(t, mock)
		env := m71Decode(t, router.handleContinuityContinue(context.Background(), router.daemonClient, router.settingsStore,
			m71JSON(t, map[string]any{"device_id": "dev-missing"})))
		if env.OK || env.Code != "not_found" {
			t.Fatalf("expected not_found, got ok=%v code=%q", env.OK, env.Code)
		}
	})
}

func TestM71StaleAndUnknownStatesExplained(t *testing.T) {
	now := time.Now().UTC()
	mock := &m71MockDaemon{}
	mock.states = []*pbv1.ContinuityStateV1{
		m71State("dev-old", "Old Laptop", now.Add(-25*24*time.Hour).UnixMilli(), false),
		m71State("dev-ancient", "Ancient", now.Add(-31*24*time.Hour).UnixMilli(), false),
		m71State("dev-unknown", "Mystery", now.Add(-time.Minute).UnixMilli(), false),
		m71State("dev-radio", "Kitchen", now.Add(-time.Hour).UnixMilli(), true),
		m71State("dev-notime", "No Clock", 0, false),
	}
	// Unknown track: no title and no identity.
	unknown := mock.states[2]
	unknown.ContentId = ""
	unknown.RecordingMbid = ""
	unknown.Title = ""
	unknown.Artist = ""
	unknown.Queue = nil
	unknown.ContextCount = 0
	unknown.ContextIndex = 0
	// Radio: live queue kind, current track present.
	radio := mock.states[3]
	radio.QueueKind = "radio"
	radio.Queue = nil
	radio.ContextCount = 0
	radio.ContextIndex = 0
	// No usable timestamp.
	noTime := mock.states[4]
	noTime.UpdatedAtMs = 0

	router, _ := startM71Router(t, mock)
	response, _ := m71List(t, router, map[string]any{})
	if mock.lastMaxAgeDays != 30 {
		t.Fatalf("list must request the 30-day window, got %d", mock.lastMaxAgeDays)
	}
	byName := map[string]continuityDeviceView{}
	for _, device := range response.Devices {
		byName[device.DeviceName] = device
	}
	if _, present := byName["Ancient"]; present {
		t.Fatalf("31-day state must be dropped by the daemon window")
	}
	if byName["Old Laptop"].State != continuityStatePaused {
		t.Fatalf("25-day state state = %q", byName["Old Laptop"].State)
	}
	if response.Prompt.Allowed {
		t.Fatalf("25-hour prompt window must reject a 25-day state: %+v", response.Prompt)
	}
	if response.Prompt.Reason != "stale" && response.Prompt.Reason != "unresolvable" {
		t.Fatalf("prompt reason = %q", response.Prompt.Reason)
	}
	if byName["Mystery"].State != continuityStateUnknownTrack || byName["Mystery"].Resumable || byName["Mystery"].ResumeBlockReason != continuityBlockNoTrack {
		t.Fatalf("unknown track row: %+v", byName["Mystery"])
	}
	if byName["Kitchen"].State != continuityStateRadio || byName["Kitchen"].Resumable || byName["Kitchen"].ResumeBlockReason != continuityBlockRadio {
		t.Fatalf("radio row: %+v", byName["Kitchen"])
	}
	if byName["No Clock"].State != continuityStateUnknownTime || byName["No Clock"].AgeMS != 0 {
		t.Fatalf("unknown time row: %+v", byName["No Clock"])
	}
	for _, device := range response.Devices {
		if !device.Resumable && device.ResumeBlockReason == "" {
			t.Fatalf("non-resumable row without a reason: %+v", device)
		}
	}
	// The prompt must be suppressed for the whole set: no resumable candidate.
	if response.Prompt.Allowed {
		t.Fatalf("no candidate may be offered: %+v", response.Prompt)
	}
}

func TestM71CapabilityGateOlderDaemon(t *testing.T) {
	now := time.Now().UTC()
	older := &m71MockDaemon{version: "0.54.0", rejectContinuity: true}
	older.states = []*pbv1.ContinuityStateV1{m71State("dev-laptop", "Laptop", now.UnixMilli(), false)}
	router, store := startM71Router(t, older)
	response, env := m71List(t, router, map[string]any{})
	if response.Supported {
		t.Fatalf("0.54.0 daemon must not support continuity: %+v", response)
	}
	if response.Probed != true || response.Connected != true {
		t.Fatalf("gate must be explicit (probed/connected): %+v", response)
	}
	if !strings.Contains(response.Message, "0.55.0") {
		t.Fatalf("message must name the minimum version: %q", response.Message)
	}
	if len(response.Devices) != 0 {
		t.Fatalf("unsupported daemon must not return devices")
	}
	if response.Prompt.Allowed || response.Prompt.Reason != "unsupported" {
		t.Fatalf("prompt reason: %+v", response.Prompt)
	}
	_ = env
	if older.continuityRejected != 1 {
		t.Fatalf("expected exactly the capability probe to touch continuity, got %d", older.continuityRejected)
	}
	if older.getCalls != 0 {
		t.Fatalf("unsupported list must not call GetContinuityState, got %d", older.getCalls)
	}

	publishEnv := m71Decode(t, router.handleContinuityPublish(context.Background(), router.daemonClient, store,
		m71JSON(t, continuityPublishRequest{Playing: true, Current: &continuityTrackInput{Title: "Nightfall", RecordingMBID: "mbid-x"}, ContextTracks: []continuityTrackInput{{Title: "Nightfall", RecordingMBID: "mbid-x"}}})))
	if !publishEnv.OK {
		t.Fatalf("publish must stay silent on an old daemon: %+v", publishEnv)
	}
	var publish continuityPublishResponse
	_ = json.Unmarshal(publishEnv.Data, &publish)
	if publish.Published || publish.Reason != "unsupported" {
		t.Fatalf("publish reason: %+v", publish)
	}
	if len(older.publishCalls) != 0 {
		t.Fatalf("old daemon must not receive a publish")
	}

	// A daemon that answers the RPC is supported even when its version string is
	// older: the probe is authoritative, never the semver.
	supported := &m71MockDaemon{version: "0.54.0"}
	supported.states = []*pbv1.ContinuityStateV1{m71State("dev-laptop", "Laptop", now.UnixMilli(), false)}
	supportedRouter, _ := startM71Router(t, supported)
	supportedResponse, _ := m71List(t, supportedRouter, map[string]any{})
	if !supportedResponse.Supported {
		t.Fatalf("probe must win over the version string: %+v", supportedResponse)
	}
}

func TestM71NeverAskPersistsPerDevice(t *testing.T) {
	now := time.Now().UTC()
	mock := &m71MockDaemon{}
	mock.states = []*pbv1.ContinuityStateV1{m71State("dev-laptop", "Laptop", now.UnixMilli(), false)}
	router, store := startM71Router(t, mock)

	response, _ := m71List(t, router, map[string]any{})
	if !response.Prompt.Allowed {
		t.Fatalf("expected an eligible prompt: %+v", response.Prompt)
	}

	env := m71Decode(t, router.handleContinuitySetNeverAsk(store, m71JSON(t, map[string]any{"device_id": "dev-laptop", "never": true})))
	if !env.OK {
		t.Fatalf("setNeverAsk failed: %+v", env)
	}
	if !containsM71(store.Get().Continuity.NeverAskDeviceIDs, "dev-laptop") {
		t.Fatalf("never-ask id not persisted: %+v", store.Get().Continuity.NeverAskDeviceIDs)
	}
	after, _ := m71List(t, router, map[string]any{})
	if after.Prompt.Allowed || after.Prompt.Reason != "never_ask" {
		t.Fatalf("prompt must be suppressed: %+v", after.Prompt)
	}
	if len(after.Devices) != 1 || !after.Devices[0].Resumable {
		t.Fatalf("never-ask must not hide or disable the device: %+v", after.Devices)
	}

	env = m71Decode(t, router.handleContinuitySetNeverAsk(store, m71JSON(t, map[string]any{"device_id": "dev-laptop", "never": false})))
	if !env.OK {
		t.Fatalf("setNeverAsk(false) failed: %+v", env)
	}
	if containsM71(store.Get().Continuity.NeverAskDeviceIDs, "dev-laptop") {
		t.Fatalf("never-ask id not removed: %+v", store.Get().Continuity.NeverAskDeviceIDs)
	}
	restored, _ := m71List(t, router, map[string]any{})
	if !restored.Prompt.Allowed {
		t.Fatalf("prompt must be restored: %+v", restored.Prompt)
	}

	// The list is trimmed, deduped and bounded by the settings normalizer.
	long := strings.Repeat("x", 129)
	many := make([]string, 0, 60)
	for i := 0; i < 55; i++ {
		many = append(many, "dev-"+strings.Repeat("a", 3)+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	many = append(many, " dev-laptop ", "dev-laptop", long, "", "   ")
	normalized := config.NormalizeContinuityNeverAsk(many)
	if len(normalized) != config.ContinuityMaxNeverAsk {
		t.Fatalf("never-ask cap = %d, want %d", len(normalized), config.ContinuityMaxNeverAsk)
	}
	for _, id := range normalized {
		if id == long || strings.TrimSpace(id) != id || id == "" {
			t.Fatalf("normalizer kept an invalid id: %q", id)
		}
	}
	if count := countM71(normalized, "dev-laptop"); count != 1 {
		t.Fatalf("duplicate id count = %d", count)
	}
	env = m71Decode(t, router.handleContinuitySetNeverAsk(store, m71JSON(t, map[string]any{"device_id": long})))
	if env.OK || env.Code != "invalid_argument" {
		t.Fatalf("overlong device id must be rejected: %+v", env)
	}
}

func TestM71PublishBuildsBoundedSanitizedState(t *testing.T) {
	root := strings.Repeat("cd", 32)
	item := &pbv1.LibraryItemInfo{ContentId: "sha256:" + strings.Repeat("4", 64), Title: "Nightfall", Artist: "Aurora Fields"}
	item.PiecesRoot = mustHex(t, root)
	mock := &m71MockDaemon{libraryItems: []*pbv1.LibraryItemInfo{item}}
	router, store := startM71Router(t, mock)

	tracks := make([]continuityTrackInput, 0, 2000)
	for i := 0; i < 2000; i++ {
		tracks = append(tracks, continuityTrackInput{Title: "Track", ArtistName: "Artist", RecordingMBID: "mbid-" + string(rune('a'+i%26)) + string(rune('a'+i/26)), DurationMS: 200000})
	}
	request := continuityPublishRequest{
		Playing:       true,
		PositionMS:    100_000_000,
		QueueKind:     "context",
		ContextIndex:  1500,
		Current:       &continuityTrackInput{Title: "Nightfall", ArtistName: "Aurora Fields", RecordingMBID: "mbid-current", PiecesRoot: root, DurationMS: 214000},
		ContextTracks: tracks,
	}
	response, env := m71Publish(t, router, request)
	if !env.OK || !response.Published {
		t.Fatalf("publish failed: %+v %+v", response, env)
	}
	if response.QueueCount != continuityMaxQueueItems {
		t.Fatalf("queue_count = %d", response.QueueCount)
	}
	if response.ContextIndex != continuityWindowBefore {
		t.Fatalf("context_index = %d, want %d", response.ContextIndex, continuityWindowBefore)
	}
	if len(mock.publishCalls) != 1 {
		t.Fatalf("publish calls = %d", len(mock.publishCalls))
	}
	published := mock.publishCalls[0]
	if published.GetPositionMs() != continuityMaxPositionMS {
		t.Fatalf("position must clamp to 24h, got %d", published.GetPositionMs())
	}
	if published.GetContextCount() != continuityMaxQueueItems || published.GetContextIndex() != continuityWindowBefore {
		t.Fatalf("published context: %d/%d", published.GetContextIndex(), published.GetContextCount())
	}
	if len(published.GetQueue()) != continuityMaxQueueItems {
		t.Fatalf("published queue len = %d", len(published.GetQueue()))
	}
	if published.GetContentId() != item.GetContentId() {
		t.Fatalf("content_id not resolved from pieces_root: %q", published.GetContentId())
	}
	// A second publish with the same root must hit the cache, not the daemon.
	before := mock.resolveCalls
	m71Publish(t, router, request)
	if mock.resolveCalls != before {
		t.Fatalf("content_id cache missed: %d extra lookups", mock.resolveCalls-before)
	}
	if published.GetDeviceId() != "" {
		t.Fatalf("client must never send a device id")
	}
	for _, secret := range []string{"://", "/home/", "group_"} {
		if strings.Contains(published.String(), secret) {
			t.Fatalf("published state leaked %q: %s", secret, published.String())
		}
	}

	// Radio: no queue, no position, queue_kind radio.
	radioRequest := continuityPublishRequest{
		Playing:      true,
		PositionMS:   91000,
		QueueKind:    "radio",
		ContextIndex: 5,
		Current:      &continuityTrackInput{Title: "Station", ArtistName: "Live", RecordingMBID: "mbid-live"},
		ContextTracks: []continuityTrackInput{
			{Title: "Station", ArtistName: "Live", RecordingMBID: "mbid-live"},
		},
	}
	radioResponse, _ := m71Publish(t, router, radioRequest)
	if radioResponse.QueueCount != 0 || radioResponse.ContextIndex != 0 {
		t.Fatalf("radio response: %+v", radioResponse)
	}
	radioState := mock.publishCalls[len(mock.publishCalls)-1]
	if radioState.GetQueueKind() != "radio" || len(radioState.GetQueue()) != 0 || radioState.GetPositionMs() != 0 {
		t.Fatalf("radio state: %+v", radioState)
	}

	// An invalid pieces root is dropped while the display state still publishes.
	badRoot := continuityPublishRequest{
		Current: &continuityTrackInput{Title: "Nightfall", RecordingMBID: "mbid-badroot", PiecesRoot: "zz"},
	}
	badResponse, _ := m71Publish(t, router, badRoot)
	if !badResponse.Published {
		t.Fatalf("display-only state must still publish: %+v", badResponse)
	}
	badState := mock.publishCalls[len(mock.publishCalls)-1]
	if len(badState.GetPiecesRoot()) != 0 || badState.GetContentId() != "" {
		t.Fatalf("invalid root must be dropped: %+v", badState)
	}

	// The setting off is a silent reason, not an error.
	_, _ = store.Mutate(func(settings *config.Settings) error {
		settings.Continuity.Enabled = false
		return nil
	})
	disabled, disabledEnv := m71Publish(t, router, request)
	if !disabledEnv.OK || disabled.Published || disabled.Reason != "disabled" {
		t.Fatalf("disabled publish: %+v %+v", disabled, disabledEnv)
	}

	// A transport failure is an error envelope; a daemon-side throttle is a
	// reason with published=false.
	_, _ = store.Mutate(func(settings *config.Settings) error {
		settings.Continuity.Enabled = true
		return nil
	})
	mock.mu.Lock()
	mock.publishErr = status.Error(codes.Unavailable, "transport down")
	mock.mu.Unlock()
	_, failed := m71Publish(t, router, request)
	if failed.OK || failed.Code != "daemon_error" {
		t.Fatalf("transport failure envelope: %+v", failed)
	}
	mock.mu.Lock()
	mock.publishErr = nil
	mock.publishResponse = &pbv1.PublishContinuityStateResponse{Throttled: true, Revision: 9, UpdatedAtMs: time.Now().UnixMilli()}
	mock.mu.Unlock()
	throttled, throttledEnv := m71Publish(t, router, request)
	if !throttledEnv.OK || throttled.Published || !throttled.Throttled || throttled.Reason != "throttled" {
		t.Fatalf("throttled publish: %+v %+v", throttled, throttledEnv)
	}
}

func TestM71ListAndContinueHaveNoSecrets(t *testing.T) {
	now := time.Now().UTC()
	mock := &m71MockDaemon{}
	state := m71State("dev-laptop", "Laptop", now.UnixMilli(), false)
	state.ContentId = "sha256:" + strings.Repeat("5", 64)
	state.PiecesRoot = mustHex(t, strings.Repeat("ef", 32))
	mock.states = []*pbv1.ContinuityStateV1{state}
	router, _ := startM71Router(t, mock)

	listEnv := m71Decode(t, router.handleContinuityList(context.Background(), router.daemonClient, router.settingsStore, m71JSON(t, map[string]any{})))
	continueEnv := m71Decode(t, router.handleContinuityContinue(context.Background(), router.daemonClient, router.settingsStore,
		m71JSON(t, map[string]any{"device_id": "dev-laptop"})))
	for name, env := range map[string]m71Envelope{"list": listEnv, "continue": continueEnv} {
		if !env.OK {
			t.Fatalf("%s failed: %+v", name, env)
		}
		body := string(env.Data)
		for _, secret := range []string{"group-secret", "group_", "abs_path", "/home/", "sha256:", "://", "0f4a4f0e"} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s leaked %q: %s", name, secret, body)
			}
		}
	}
	// The device id is the action key and is expected; it must never be reused as
	// the display name.
	var list continuityListResponse
	_ = json.Unmarshal(listEnv.Data, &list)
	for _, device := range list.Devices {
		if device.DeviceName == "dev-laptop" {
			t.Fatalf("device id substituted into device_name")
		}
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func mustHex(t *testing.T, value string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(value)
	if err != nil {
		t.Fatalf("hex decode: %v", err)
	}
	return raw
}

func mustJSONString(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

func containsM71(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func countM71(values []string, want string) int {
	count := 0
	for _, value := range values {
		if value == want {
			count++
		}
	}
	return count
}
