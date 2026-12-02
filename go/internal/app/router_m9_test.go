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

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type mockM9RouterDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu          sync.Mutex
	localPeerID string
	localUserID string
	groups      map[string]*pbv1.GroupSummary
	sessions    map[string]*pbv1.SessionState
	watchChans  map[string][]chan *pbv1.WatchGroupSessionEvent
	searchHits  []*pbv1.SearchHit
}

func newMockM9RouterDaemon() *mockM9RouterDaemon {
	return &mockM9RouterDaemon{
		localPeerID: "12D3KooWHostAlice",
		localUserID: "user-alice",
		groups: map[string]*pbv1.GroupSummary{
			"grp-self": {
				GroupId: "grp-self",
				Name:    "Self Sync",
				Tier:    pbv1.GroupTier_GROUP_TIER_SELF,
			},
			"grp-party": {
				GroupId:                "grp-party",
				Name:                   "Late Night Vinyl",
				Tier:                   pbv1.GroupTier_GROUP_TIER_PRIVATE,
				DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			},
		},
		sessions:   make(map[string]*pbv1.SessionState),
		watchChans: make(map[string][]chan *pbv1.WatchGroupSessionEvent),
		searchHits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-party",
				GroupName:       "Late Night Vinyl",
				PiecesRootHex:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				FileName:        "01 - One More Time.flac",
				MimeType:        "audio/flac",
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				StreamUrl:       "http://127.0.0.1:17420/stream/grp-party/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Tags: map[string]string{
					"title":  "One More Time",
					"artist": "Daft Punk",
					"album":  "Discovery",
				},
			},
		},
	}
}

func (m *mockM9RouterDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.9.0-router-m9",
		UserId:            m.localUserID,
		NodePeerId:        m.localPeerID,
		DeviceName:        "Alice Workstation",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockM9RouterDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockM9RouterDaemon) GetGroup(_ context.Context, req *pbv1.GetGroupRequest) (*pbv1.GetGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.groups[req.GetGroupId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "group not found")
	}
	return &pbv1.GetGroupResponse{Group: proto.Clone(g).(*pbv1.GroupSummary)}, nil
}

func (m *mockM9RouterDaemon) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.GroupSummary, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, proto.Clone(g).(*pbv1.GroupSummary))
	}
	return &pbv1.ListGroupsResponse{Groups: out}, nil
}

func (m *mockM9RouterDaemon) ListShareMounts(context.Context, *pbv1.ListSharesRequest) (*pbv1.ListSharesResponse, error) {
	return &pbv1.ListSharesResponse{}, nil
}

func (m *mockM9RouterDaemon) ListStorageLeases(context.Context, *pbv1.ListPoolLeasesRequest) (*pbv1.ListPoolLeasesResponse, error) {
	return &pbv1.ListPoolLeasesResponse{}, nil
}

func (m *mockM9RouterDaemon) Search(_ context.Context, _ *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.SearchHit, 0, len(m.searchHits))
	for _, h := range m.searchHits {
		out = append(out, proto.Clone(h).(*pbv1.SearchHit))
	}
	return &pbv1.SearchResponse{Hits: out}, nil
}

func (m *mockM9RouterDaemon) JoinGroupSession(_ context.Context, req *pbv1.JoinGroupSessionRequest) (*pbv1.JoinGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	nowMS := time.Now().UTC().UnixMilli()
	disp := req.GetDisplayName()
	if disp == "" {
		disp = "Alice Workstation"
	}
	st := &pbv1.SessionState{
		SessionId:       "session:" + gid,
		GroupId:         gid,
		HostPeerId:      m.localPeerID,
		Version:         1,
		UpdatedAtMs:     nowMS,
		ReferenceWallMs: nowMS,
		Participants: []*pbv1.SessionParticipant{
			{UserId: m.localUserID, PeerId: m.localPeerID, DisplayName: disp, LastSeenMs: nowMS},
			{UserId: "user-bob", PeerId: "12D3KooWBobListener", DisplayName: "Bob", LastSeenMs: nowMS},
		},
	}
	m.sessions[gid] = st
	return &pbv1.JoinGroupSessionResponse{State: proto.Clone(st).(*pbv1.SessionState)}, nil
}

func (m *mockM9RouterDaemon) LeaveGroupSession(_ context.Context, req *pbv1.LeaveGroupSessionRequest) (*pbv1.LeaveGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	_, existed := m.sessions[gid]
	delete(m.sessions, gid)
	return &pbv1.LeaveGroupSessionResponse{GroupId: gid, Left: existed}, nil
}

func (m *mockM9RouterDaemon) GetGroupSession(_ context.Context, req *pbv1.GetGroupSessionRequest) (*pbv1.GetGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.GetGroupId() != "" {
		st, ok := m.sessions[req.GetGroupId()]
		if !ok {
			return &pbv1.GetGroupSessionResponse{Active: false}, nil
		}
		cp := proto.Clone(st).(*pbv1.SessionState)
		return &pbv1.GetGroupSessionResponse{Active: true, State: cp, ActiveSessions: []*pbv1.SessionState{cp}}, nil
	}
	var all []*pbv1.SessionState
	for _, st := range m.sessions {
		all = append(all, proto.Clone(st).(*pbv1.SessionState))
	}
	return &pbv1.GetGroupSessionResponse{Active: len(all) > 0, ActiveSessions: all}, nil
}

func (m *mockM9RouterDaemon) SendSessionCommand(_ context.Context, req *pbv1.SendSessionCommandRequest) (*pbv1.SendSessionCommandResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	st, ok := m.sessions[gid]
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "not joined")
	}
	cmd := req.GetCommand()
	nowMS := time.Now().UTC().UnixMilli()
	var evKind pbv1.SessionEventKind

	switch cmd.GetType() {
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY:
		st.IsPlaying = true
		if cmd.GetPositionMs() > 0 {
			st.ReferencePosMs = cmd.GetPositionMs()
		}
		st.ReferenceWallMs = nowMS
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PAUSE:
		st.IsPlaying = false
		if cmd.GetPositionMs() > 0 {
			st.ReferencePosMs = cmd.GetPositionMs()
		}
		st.ReferenceWallMs = nowMS
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SEEK:
		st.ReferencePosMs = cmd.GetPositionMs()
		st.ReferenceWallMs = nowMS
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK:
		st.ActiveTrack = proto.Clone(cmd.GetTrack()).(*pbv1.SessionTrackRef)
		st.ReferencePosMs = cmd.GetPositionMs()
		st.ReferenceWallMs = nowMS
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_ADD:
		st.Queue = append(st.Queue, proto.Clone(cmd.GetTrack()).(*pbv1.SessionTrackRef))
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_REMOVE:
		idx := int(cmd.GetQueueIndex())
		if idx < 0 || idx >= len(st.Queue) {
			return nil, status.Error(codes.InvalidArgument, "queue_index out of range")
		}
		st.Queue = append(st.Queue[:idx], st.Queue[idx+1:]...)
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_REORDER:
		from := int(cmd.GetQueueIndex())
		to := int(cmd.GetTargetIndex())
		if from < 0 || from >= len(st.Queue) || to < 0 || to >= len(st.Queue) {
			return nil, status.Error(codes.InvalidArgument, "reorder out of range")
		}
		item := st.Queue[from]
		st.Queue = append(st.Queue[:from], st.Queue[from+1:]...)
		st.Queue = append(st.Queue[:to], append([]*pbv1.SessionTrackRef{item}, st.Queue[to:]...)...)
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_NEXT:
		if len(st.Queue) == 0 {
			st.ActiveTrack = nil
			st.IsPlaying = false
		} else {
			st.ActiveTrack = st.Queue[0]
			st.Queue = st.Queue[1:]
		}
		st.ReferencePosMs = 0
		st.ReferenceWallMs = nowMS
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_STATE_UPDATED
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_REACTION:
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_REACTION
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_TRANSFER_HOST:
		st.HostPeerId = cmd.GetTargetHostPeerId()
		st.Version++
		evKind = pbv1.SessionEventKind_SESSION_EVENT_KIND_HOST_CHANGED
	}
	st.UpdatedAtMs = nowMS
	snap := proto.Clone(st).(*pbv1.SessionState)

	ev := &pbv1.WatchGroupSessionEvent{
		Kind:        evKind,
		GroupId:     gid,
		TimestampMs: nowMS,
		State:       snap,
		Command:     proto.Clone(cmd).(*pbv1.SessionCommand),
		ActorPeerId: m.localPeerID,
		ActorUserId: m.localUserID,
	}
	for _, ch := range m.watchChans[gid] {
		select {
		case ch <- ev:
		default:
		}
	}
	return &pbv1.SendSessionCommandResponse{State: snap}, nil
}

func (m *mockM9RouterDaemon) WatchGroupSession(req *pbv1.WatchGroupSessionRequest, stream grpc.ServerStreamingServer[pbv1.WatchGroupSessionEvent]) error {
	gid := req.GetGroupId()
	ch := make(chan *pbv1.WatchGroupSessionEvent, 64)
	m.mu.Lock()
	m.watchChans[gid] = append(m.watchChans[gid], ch)
	m.mu.Unlock()

	for {
		select {
		case <-stream.Context().Done():
			return nil
		case ev := <-ch:
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

func TestRouterMilestone9PartyCommandsPermissionsAndZeroSQLitePersistence(t *testing.T) {
	mockSrv := newMockM9RouterDaemon()
	sockPath := filepath.Join(t.TempDir(), "m9-router.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	grpcSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(grpcSrv, mockSrv)
	go func() { _ = grpcSrv.Serve(lis) }()
	defer func() {
		grpcSrv.Stop()
		_ = lis.Close()
	}()

	var (
		evMu          sync.Mutex
		eventCount    = make(map[string]int)
		lastPartyJSON string
	)
	tmpDir := t.TempDir()
	router := NewRouter(Config{
		LogLevel:   "warn",
		ConfigDir:  filepath.Join(tmpDir, "cfg"),
		CacheDir:   filepath.Join(tmpDir, "cache"),
		DataDir:    filepath.Join(tmpDir, "data"),
		PluginsDir: filepath.Join(tmpDir, "plugins"),
		DaemonAddr: "unix://" + sockPath,
	}, func(eventType, payloadJSON string) {
		evMu.Lock()
		eventCount[eventType]++
		if eventType == "party.state" {
			lastPartyJSON = payloadJSON
		}
		evMu.Unlock()
	})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer router.Stop()

	// Wait until daemon client connects
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if router.daemonClient != nil && router.daemonClient.IsConnected() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if router.daemonClient == nil || !router.daemonClient.IsConnected() {
		t.Fatal("router daemon client failed to connect")
	}

	// Capture SQLite table list before party activity
	listTables := func() []string {
		rows, qErr := router.db.SQL().QueryContext(context.Background(), `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
		if qErr != nil {
			t.Fatalf("query sqlite_master: %v", qErr)
		}
		defer rows.Close()
		var names []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatalf("scan table: %v", err)
			}
			names = append(names, n)
		}
		return names
	}
	tablesBefore := listTables()

	call := func(method string, payload any) (Envelope, map[string]any) {
		var raw []byte
		if payload != nil {
			b, mErr := json.Marshal(payload)
			if mErr != nil {
				t.Fatalf("marshal %s: %v", method, mErr)
			}
			raw = b
		}
		respBytes := router.Call(context.Background(), method, raw)
		var env Envelope
		if uErr := json.Unmarshal(respBytes, &env); uErr != nil {
			t.Fatalf("unmarshal %s envelope: %v", method, uErr)
		}
		var dataMap map[string]any
		if env.Data != nil {
			b, _ := json.Marshal(env.Data)
			_ = json.Unmarshal(b, &dataMap)
		}
		return env, dataMap
	}

	// 1. party.status before join -> active: false
	env, data := call("party.status", map[string]any{})
	if !env.OK || data["active"] != false {
		t.Fatalf("expected inactive status, got env=%+v data=%+v", env, data)
	}

	// 2. party.join on Tier 0 SELF group -> rejected cleanly
	env, _ = call("party.join", map[string]any{"group_id": "grp-self"})
	if env.OK {
		t.Fatal("expected party.join on GROUP_TIER_SELF to fail")
	}

	// 3. party.join on private group -> succeeds
	env, data = call("party.join", map[string]any{"group_id": "grp-party", "display_name": "Alice"})
	if !env.OK || data["active"] != true || data["group_name"] != "Late Night Vinyl" || data["is_local_host"] != true {
		t.Fatalf("party.join unexpected response: env=%+v data=%+v", env, data)
	}

	// 4. party.setTrack (catalog track gets enriched with pieces_root + auto-resolved stream_url!)
	env, _ = call("party.setTrack", map[string]any{
		"track": map[string]any{
			"title":       "One More Time",
			"artist_name": "Daft Punk",
			"album_title": "Discovery",
			"duration_ms": 320000,
		},
	})
	if !env.OK {
		t.Fatalf("party.setTrack failed: %+v", env)
	}

	// Wait for auto-resolved stream_url in party.state / party.status
	var resolvedURL string
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, st := call("party.status", map[string]any{})
		if at, ok := st["active_track"].(map[string]any); ok {
			if u, ok := at["stream_url"].(string); ok && u != "" {
				resolvedURL = u
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(resolvedURL, "http://127.0.0.1:17420/stream/grp-party/") {
		t.Fatalf("expected auto-resolved loopback stream_url, got %q", resolvedURL)
	}

	// 5. party.play, party.seek, party.pause
	if env, _ = call("party.play", map[string]any{"position_ms": 12000}); !env.OK {
		t.Fatalf("party.play failed: %+v", env)
	}
	if env, _ = call("party.seek", map[string]any{"position_ms": 45000}); !env.OK {
		t.Fatalf("party.seek failed: %+v", env)
	}
	if env, _ = call("party.pause", map[string]any{}); !env.OK {
		t.Fatalf("party.pause failed: %+v", env)
	}

	// 6. Collaborative queue: add 2 tracks, reorder, remove, next
	prHex := hex.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	if env, _ = call("party.queue.add", map[string]any{
		"title":           "Track A",
		"artist":          "Artist A",
		"pieces_root_hex": prHex,
	}); !env.OK {
		t.Fatalf("party.queue.add 1 failed: %+v", env)
	}
	if env, _ = call("party.queue.add", map[string]any{
		"title":  "Track B",
		"artist": "Artist B",
	}); !env.OK {
		t.Fatalf("party.queue.add 2 failed: %+v", env)
	}
	if env, data = call("party.queue.reorder", map[string]any{"queue_index": 0, "target_index": 1}); !env.OK {
		t.Fatalf("party.queue.reorder failed: %+v", env)
	}
	q := data["queue"].([]any)
	if len(q) != 2 || q[0].(map[string]any)["title"] != "Track B" {
		t.Fatalf("expected Track B first after reorder, got %+v", q)
	}
	if env, data = call("party.queue.remove", map[string]any{"queue_index": 1}); !env.OK {
		t.Fatalf("party.queue.remove failed: %+v", env)
	}
	if len(data["queue"].([]any)) != 1 {
		t.Fatalf("expected 1 item after remove, got %d", len(data["queue"].([]any)))
	}
	if env, data = call("party.queue.next", map[string]any{}); !env.OK {
		t.Fatalf("party.queue.next failed: %+v", env)
	}
	if data["active_track"].(map[string]any)["title"] != "Track B" {
		t.Fatalf("expected Track B active after queue.next, got %+v", data["active_track"])
	}

	// 7. party.react (empty rejected; valid sanitized & delivered)
	if env, _ = call("party.react", map[string]any{"emoji": "   ", "text": "\x00\x07"}); env.OK {
		t.Fatal("expected empty/control-only reaction to fail")
	}
	if env, _ = call("party.react", map[string]any{"emoji": "🔥", "text": "great drop!"}); !env.OK {
		t.Fatalf("party.react failed: %+v", env)
	}

	// 8. party.transferHost -> Bob becomes host -> Alice blocked from host-only commands, still allowed collaborative queue/react
	if env, data = call("party.transferHost", map[string]any{"target_peer_id": "12D3KooWBobListener"}); !env.OK {
		t.Fatalf("party.transferHost failed: %+v", env)
	}
	if data["is_local_host"] != false || data["host_peer_id"] != "12D3KooWBobListener" {
		t.Fatalf("expected Bob to be host after transfer, got %+v", data)
	}
	if env, _ = call("party.play", map[string]any{}); env.OK {
		t.Fatal("expected non-host party.play to be rejected")
	}
	if env, _ = call("party.queue.add", map[string]any{"title": "Follower Track", "artist": "Guest"}); !env.OK {
		t.Fatalf("expected non-host collaborative party.queue.add to succeed, got %+v", env)
	}
	if env, _ = call("party.react", map[string]any{"emoji": "👏"}); !env.OK {
		t.Fatalf("expected non-host party.react to succeed, got %+v", env)
	}

	// 9. party.leave cleans up session
	if env, data = call("party.leave", map[string]any{}); !env.OK || data["active"] != false || data["left"] != true {
		t.Fatalf("party.leave failed: env=%+v data=%+v", env, data)
	}

	// 10. Confirm ZERO SQLite tables were added for ephemeral party state/reactions
	tablesAfter := listTables()
	if strings.Join(tablesBefore, ",") != strings.Join(tablesAfter, ",") {
		t.Fatalf("unexpected SQLite schema change from party ops: before=%v after=%v", tablesBefore, tablesAfter)
	}

	evMu.Lock()
	if eventCount["party.state"] == 0 || eventCount["party.ended"] == 0 || lastPartyJSON == "" {
		t.Fatalf("expected party push events emitted, got counts=%v", eventCount)
	}
	evMu.Unlock()
}
