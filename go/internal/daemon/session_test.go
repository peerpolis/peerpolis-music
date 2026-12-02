package daemon

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type mockSessionDaemonServer struct {
	pbv1.UnimplementedDaemonServiceServer

	mu            sync.Mutex
	localPeerID   string
	localUserID   string
	groups        map[string]*pbv1.GroupSummary
	sessions      map[string]*pbv1.SessionState
	joinedOrder   []string
	leftOrder     []string
	watchStreams  map[string][]chan *pbv1.WatchGroupSessionEvent
	watchClosed   map[string]int
	activeWatchCh sync.WaitGroup
}

func newMockSessionDaemonServer() *mockSessionDaemonServer {
	return &mockSessionDaemonServer{
		localPeerID: "12D3KooWLocalHost",
		localUserID: "user-local",
		groups: map[string]*pbv1.GroupSummary{
			"grp-self": {
				GroupId: "grp-self",
				Name:    "My Own Devices",
				Tier:    pbv1.GroupTier_GROUP_TIER_SELF,
			},
			"grp-a": {
				GroupId: "grp-a",
				Name:    "Vinyl Collective",
				Tier:    pbv1.GroupTier_GROUP_TIER_PRIVATE,
			},
			"grp-b": {
				GroupId: "grp-b",
				Name:    "Jazz Club",
				Tier:    pbv1.GroupTier_GROUP_TIER_DYADIC,
			},
		},
		sessions:     make(map[string]*pbv1.SessionState),
		watchStreams: make(map[string][]chan *pbv1.WatchGroupSessionEvent),
		watchClosed:  make(map[string]int),
	}
}

func (m *mockSessionDaemonServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.9.0-session-test",
		UserId:            m.localUserID,
		NodePeerId:        m.localPeerID,
		DeviceName:        "Alice Desktop",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockSessionDaemonServer) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockSessionDaemonServer) GetGroup(_ context.Context, req *pbv1.GetGroupRequest) (*pbv1.GetGroupResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.groups[req.GetGroupId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "group not found")
	}
	return &pbv1.GetGroupResponse{Group: proto.Clone(g).(*pbv1.GroupSummary)}, nil
}

func (m *mockSessionDaemonServer) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*pbv1.GroupSummary, 0, len(m.groups))
	for _, g := range m.groups {
		out = append(out, proto.Clone(g).(*pbv1.GroupSummary))
	}
	return &pbv1.ListGroupsResponse{Groups: out}, nil
}

func (m *mockSessionDaemonServer) JoinGroupSession(_ context.Context, req *pbv1.JoinGroupSessionRequest) (*pbv1.JoinGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	m.joinedOrder = append(m.joinedOrder, gid)
	st, exists := m.sessions[gid]
	if !exists {
		disp := req.GetDisplayName()
		if disp == "" {
			disp = "Alice Desktop"
		}
		st = &pbv1.SessionState{
			SessionId:       "session:" + gid,
			GroupId:         gid,
			HostPeerId:      m.localPeerID,
			Version:         1,
			UpdatedAtMs:     1700000000000,
			IsPlaying:       false,
			ReferenceWallMs: 1700000000000,
			ReferencePosMs:  0,
			Participants: []*pbv1.SessionParticipant{
				{
					UserId:      m.localUserID,
					PeerId:      m.localPeerID,
					DisplayName: disp,
					LastSeenMs:  1700000000000,
				},
				{
					UserId:      "user-bob",
					PeerId:      "12D3KooWBobPeer",
					DisplayName: "Bob",
					LastSeenMs:  1700000000000,
				},
			},
		}
		m.sessions[gid] = st
	}
	return &pbv1.JoinGroupSessionResponse{State: proto.Clone(st).(*pbv1.SessionState)}, nil
}

func (m *mockSessionDaemonServer) LeaveGroupSession(_ context.Context, req *pbv1.LeaveGroupSessionRequest) (*pbv1.LeaveGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	m.leftOrder = append(m.leftOrder, gid)
	_, existed := m.sessions[gid]
	delete(m.sessions, gid)
	return &pbv1.LeaveGroupSessionResponse{GroupId: gid, Left: existed}, nil
}

func (m *mockSessionDaemonServer) GetGroupSession(_ context.Context, req *pbv1.GetGroupSessionRequest) (*pbv1.GetGroupSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	if gid != "" {
		st, ok := m.sessions[gid]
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

func (m *mockSessionDaemonServer) SendSessionCommand(_ context.Context, req *pbv1.SendSessionCommandRequest) (*pbv1.SendSessionCommandResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gid := req.GetGroupId()
	st, ok := m.sessions[gid]
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "not joined")
	}
	cmd := req.GetCommand()
	nowMS := cmd.GetIssuedAtMs()
	if nowMS <= 0 {
		nowMS = 1700000001000
	}
	switch cmd.GetType() {
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY:
		st.IsPlaying = true
		if cmd.GetPositionMs() > 0 {
			st.ReferencePosMs = cmd.GetPositionMs()
		}
		st.ReferenceWallMs = nowMS
		st.Version++
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PAUSE:
		st.IsPlaying = false
		if cmd.GetPositionMs() > 0 {
			st.ReferencePosMs = cmd.GetPositionMs()
		}
		st.ReferenceWallMs = nowMS
		st.Version++
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SEEK:
		st.ReferencePosMs = cmd.GetPositionMs()
		st.ReferenceWallMs = nowMS
		st.Version++
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK:
		st.ActiveTrack = proto.Clone(cmd.GetTrack()).(*pbv1.SessionTrackRef)
		st.ReferencePosMs = cmd.GetPositionMs()
		st.ReferenceWallMs = nowMS
		st.Version++
	case pbv1.SessionCommandType_SESSION_COMMAND_TYPE_TRANSFER_HOST:
		st.HostPeerId = cmd.GetTargetHostPeerId()
		st.Version++
	}
	st.UpdatedAtMs = nowMS
	return &pbv1.SendSessionCommandResponse{State: proto.Clone(st).(*pbv1.SessionState)}, nil
}

func (m *mockSessionDaemonServer) WatchGroupSession(req *pbv1.WatchGroupSessionRequest, stream grpc.ServerStreamingServer[pbv1.WatchGroupSessionEvent]) error {
	gid := req.GetGroupId()
	ch := make(chan *pbv1.WatchGroupSessionEvent, 128)
	m.mu.Lock()
	m.watchStreams[gid] = append(m.watchStreams[gid], ch)
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.watchClosed[gid]++
		m.mu.Unlock()
	}()

	for {
		select {
		case <-stream.Context().Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

func (m *mockSessionDaemonServer) pushEvent(gid string, ev *pbv1.WatchGroupSessionEvent) {
	m.mu.Lock()
	chans := append([]chan *pbv1.WatchGroupSessionEvent(nil), m.watchStreams[gid]...)
	m.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- proto.Clone(ev).(*pbv1.WatchGroupSessionEvent):
		default:
		}
	}
}

func (m *mockSessionDaemonServer) waitWatchSubscribed(t *testing.T, gid string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		n := len(m.watchStreams[gid])
		m.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for WatchGroupSession subscription on %s", gid)
}

func startMockSessionDaemon(t *testing.T, srv *mockSessionDaemonServer) (*Client, func()) {
	t.Helper()
	sockPath := filepath.Join(t.TempDir(), "session-daemon.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	grpcSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()

	client := NewClient(ClientOptions{
		GRPCAddr:         "unix://" + sockPath,
		InitialBackoff:   20 * time.Millisecond,
		MaxBackoff:       100 * time.Millisecond,
		DialCheckTimeout: 2 * time.Second,
	})
	client.Start(context.Background())

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !client.IsConnected() {
		t.Fatal("daemon client failed to connect to mock session server")
	}

	cleanup := func() {
		_ = client.Close()
		grpcSrv.Stop()
		_ = lis.Close()
	}
	return client, cleanup
}

type stubPartyStreamResolver struct {
	mu      sync.Mutex
	calls   int
	lastGID string
	lastRef *pbv1.SessionTrackRef
	fn      func(ctx context.Context, groupID string, ref *pbv1.SessionTrackRef) (*PartyResolvedStream, error)
}

func (s *stubPartyStreamResolver) ResolvePartyTrack(ctx context.Context, sessionGroupID string, track *pbv1.SessionTrackRef) (*PartyResolvedStream, error) {
	s.mu.Lock()
	s.calls++
	s.lastGID = sessionGroupID
	s.lastRef = proto.Clone(track).(*pbv1.SessionTrackRef)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, sessionGroupID, track)
	}
	return &PartyResolvedStream{
		StreamURL:  "http://127.0.0.1:17420/stream/" + sessionGroupID + "/" + hex.EncodeToString(track.GetPiecesRoot()),
		Codec:      "FLAC",
		Visibility: "ISOLATED",
		Tier:       2,
	}, nil
}

func (s *stubPartyStreamResolver) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestComputeTargetPositionMS(t *testing.T) {
	if got := ComputeTargetPositionMS(nil, 10000); got != 0 {
		t.Fatalf("nil state = %d, want 0", got)
	}

	// Playing with elapsed wall-clock delta
	st := &pbv1.SessionState{
		IsPlaying:       true,
		ReferenceWallMs: 100000,
		ReferencePosMs:  15000,
		ActiveTrack:     &pbv1.SessionTrackRef{DurationMs: 60000},
	}
	if got := ComputeTargetPositionMS(st, 102500); got != 17500 {
		t.Fatalf("playing elapsed = %d, want 17500", got)
	}

	// Clamped to track duration when elapsed exceeds duration_ms
	if got := ComputeTargetPositionMS(st, 200000); got != 60000 {
		t.Fatalf("duration clamp = %d, want 60000", got)
	}

	// Negative clock skew (nowMS < reference_wall_ms) must not jump backwards
	if got := ComputeTargetPositionMS(st, 95000); got != 15000 {
		t.Fatalf("negative skew = %d, want 15000", got)
	}

	// Paused freezes at reference_pos_ms regardless of wall clock elapsed
	st.IsPlaying = false
	if got := ComputeTargetPositionMS(st, 150000); got != 15000 {
		t.Fatalf("paused freeze = %d, want 15000", got)
	}

	// Negative reference_pos_ms clamps to 0
	st.ReferencePosMs = -500
	if got := ComputeTargetPositionMS(st, 150000); got != 0 {
		t.Fatalf("negative ref pos = %d, want 0", got)
	}
}

func TestPartySessionRejectsTierSelf(t *testing.T) {
	srv := newMockSessionDaemonServer()
	client, cleanup := startMockSessionDaemon(t, srv)
	defer cleanup()

	mgr := NewPartySessionManager(client, nil, nil, nil)
	defer mgr.Close()

	_, err := mgr.Join(context.Background(), "grp-self", "Alice")
	if !errors.Is(err, ErrPartySelfGroupUnsupported) {
		t.Fatalf("Join(grp-self) err = %v, want ErrPartySelfGroupUnsupported", err)
	}

	srv.mu.Lock()
	joinedLen := len(srv.joinedOrder)
	srv.mu.Unlock()
	if joinedLen != 0 {
		t.Fatalf("expected 0 JoinGroupSession RPCs for Tier 0 group, got %d", joinedLen)
	}
}

func TestPartySessionJoinSwitchLeaveAndZeroLeaks(t *testing.T) {
	srv := newMockSessionDaemonServer()
	client, cleanup := startMockSessionDaemon(t, srv)
	defer cleanup()

	var (
		evMu      sync.Mutex
		evTypes   []string
		lastEnded PartyEndedDTO
	)
	mgr := NewPartySessionManager(client, nil, func(eventType string, payload any) {
		evMu.Lock()
		evTypes = append(evTypes, eventType)
		if ended, ok := payload.(PartyEndedDTO); ok {
			lastEnded = ended
		}
		evMu.Unlock()
	}, nil)
	defer mgr.Close()

	// Join Group A
	stA, err := mgr.Join(context.Background(), "grp-a", "Alice")
	if err != nil {
		t.Fatalf("Join(grp-a): %v", err)
	}
	if !stA.Active || stA.GroupID != "grp-a" || stA.GroupName != "Vinyl Collective" || !stA.IsLocalHost {
		t.Fatalf("unexpected grp-a state: %+v", stA)
	}
	srv.waitWatchSubscribed(t, "grp-a")

	// Switch to Group B -> must cleanly cancel grp-a stream and leave grp-a
	stB, err := mgr.Join(context.Background(), "grp-b", "Alice")
	if err != nil {
		t.Fatalf("Join(grp-b): %v", err)
	}
	if !stB.Active || stB.GroupID != "grp-b" || stB.GroupName != "Jazz Club" {
		t.Fatalf("unexpected grp-b state: %+v", stB)
	}
	srv.waitWatchSubscribed(t, "grp-b")

	srv.mu.Lock()
	closedA := srv.watchClosed["grp-a"]
	leftOrder := append([]string(nil), srv.leftOrder...)
	srv.mu.Unlock()
	if closedA < 1 {
		t.Fatalf("expected grp-a watch stream to close cleanly on switch, got %d", closedA)
	}
	if len(leftOrder) != 1 || leftOrder[0] != "grp-a" {
		t.Fatalf("expected LeaveGroupSession(grp-a), got %v", leftOrder)
	}

	// Leave Group B -> emits party.ended & closes stream B
	leaveRes, err := mgr.Leave(context.Background())
	if err != nil {
		t.Fatalf("Leave(): %v", err)
	}
	if leaveRes.Active || !leaveRes.Left || leaveRes.GroupID != "grp-b" {
		t.Fatalf("unexpected leave result: %+v", leaveRes)
	}

	evMu.Lock()
	endedCopy := lastEnded
	evMu.Unlock()
	if endedCopy.GroupID != "grp-b" || endedCopy.Reason != "left" {
		t.Fatalf("expected party.ended for grp-b, got %+v", endedCopy)
	}

	// Status after leave reports active=false
	inactive, err := mgr.Status(context.Background())
	if err != nil || inactive.Active {
		t.Fatalf("expected inactive status after leave, got %+v err=%v", inactive, err)
	}
}

func TestPartySessionWatchEventsHostHandoffReactionsAndRingBuffer(t *testing.T) {
	srv := newMockSessionDaemonServer()
	client, cleanup := startMockSessionDaemon(t, srv)
	defer cleanup()

	var (
		mu              sync.Mutex
		hostChangedEvts []PartyHostChangedDTO
		reactionCount   atomic.Int32
		lastReaction    PartyReactionDTO
	)
	mgr := NewPartySessionManager(client, nil, func(eventType string, payload any) {
		switch eventType {
		case "party.hostChanged":
			if hc, ok := payload.(PartyHostChangedDTO); ok {
				mu.Lock()
				hostChangedEvts = append(hostChangedEvts, hc)
				mu.Unlock()
			}
		case "party.reaction":
			if rx, ok := payload.(PartyReactionDTO); ok {
				mu.Lock()
				lastReaction = rx
				mu.Unlock()
				reactionCount.Add(1)
			}
		}
	}, nil)
	defer mgr.Close()

	if _, err := mgr.Join(context.Background(), "grp-a", "Alice"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	srv.waitWatchSubscribed(t, "grp-a")

	// Push deterministic host handoff to Bob
	srv.pushEvent("grp-a", &pbv1.WatchGroupSessionEvent{
		Kind:        pbv1.SessionEventKind_SESSION_EVENT_KIND_HOST_CHANGED,
		GroupId:     "grp-a",
		TimestampMs: 1700000010000,
		ActorPeerId: "12D3KooWBobPeer",
		ActorUserId: "user-bob",
		State: &pbv1.SessionState{
			SessionId:       "session:grp-a",
			GroupId:         "grp-a",
			HostPeerId:      "12D3KooWBobPeer",
			Version:         2,
			UpdatedAtMs:     1700000010000,
			ReferenceWallMs: 1700000010000,
			Participants: []*pbv1.SessionParticipant{
				{UserId: "user-local", PeerId: "12D3KooWLocalHost", DisplayName: "Alice Desktop"},
				{UserId: "user-bob", PeerId: "12D3KooWBobPeer", DisplayName: "Bob"},
			},
		},
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(hostChangedEvts)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(hostChangedEvts) != 1 || hostChangedEvts[0].HostPeerID != "12D3KooWBobPeer" || hostChangedEvts[0].IsLocalHost {
		t.Fatalf("unexpected hostChanged events: %+v", hostChangedEvts)
	}
	mu.Unlock()

	// Non-host local node must now be blocked from host-only PLAY command
	_, err := mgr.SendCommand(context.Background(), &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY,
	})
	if !errors.Is(err, ErrPartyNotHost) {
		t.Fatalf("expected ErrPartyNotHost after handoff, got %v", err)
	}

	// Push 65 reactions (exceeding 50-item ring buffer) including control chars & >160-rune text
	longMsg := strings.Repeat("é", 200) + "\x00\x07\nhello"
	for i := 0; i < 65; i++ {
		txt := "msg"
		if i == 64 {
			txt = longMsg
		}
		srv.pushEvent("grp-a", &pbv1.WatchGroupSessionEvent{
			Kind:        pbv1.SessionEventKind_SESSION_EVENT_KIND_REACTION,
			GroupId:     "grp-a",
			TimestampMs: int64(1700000020000 + i),
			ActorPeerId: "12D3KooWBobPeer",
			ActorUserId: "user-bob",
			Command: &pbv1.SessionCommand{
				Type:          pbv1.SessionCommandType_SESSION_COMMAND_TYPE_REACTION,
				ReactionEmoji: "🔥",
				ReactionText:  txt,
			},
		})
	}

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && reactionCount.Load() < 65 {
		time.Sleep(15 * time.Millisecond)
	}
	if reactionCount.Load() != 65 {
		t.Fatalf("expected 65 delivered reaction events, got %d", reactionCount.Load())
	}

	st, err := mgr.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(st.RecentReactions) != MaxPartyReactionHistory {
		t.Fatalf("expected ring buffer capped at %d, got %d", MaxPartyReactionHistory, len(st.RecentReactions))
	}

	mu.Lock()
	rx := lastReaction
	mu.Unlock()
	if rx.SenderName != "Bob" {
		t.Fatalf("expected SenderName=Bob, got %q", rx.SenderName)
	}
	if utf8.RuneCountInString(rx.Text) > MaxReactionTextRunes {
		t.Fatalf("expected reaction text capped at %d runes, got %d", MaxReactionTextRunes, utf8.RuneCountInString(rx.Text))
	}
	if strings.ContainsAny(rx.Text, "\x00\x07\n") {
		t.Fatalf("control chars leaked into sanitized reaction text: %q", rx.Text)
	}
}

func TestPartySessionAutoResolvePriorityAndCache(t *testing.T) {
	srv := newMockSessionDaemonServer()
	client, cleanup := startMockSessionDaemon(t, srv)
	defer cleanup()

	resolver := &stubPartyStreamResolver{}
	resolvedCh := make(chan PartyStateDTO, 8)
	mgr := NewPartySessionManager(client, resolver, func(eventType string, payload any) {
		if eventType == "party.state" {
			if dto, ok := payload.(PartyStateDTO); ok && dto.ActiveTrack != nil && dto.ActiveTrack.StreamURL != "" {
				select {
				case resolvedCh <- dto:
				default:
				}
			}
		}
	}, nil)
	defer mgr.Close()

	if _, err := mgr.Join(context.Background(), "grp-a", "Alice"); err != nil {
		t.Fatalf("Join: %v", err)
	}
	srv.waitWatchSubscribed(t, "grp-a")

	piecesRoot, _ := hex.DecodeString("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	_, err := mgr.SendCommand(context.Background(), &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK,
		Track: &pbv1.SessionTrackRef{
			GroupId:    "grp-a",
			PiecesRoot: piecesRoot,
			Title:      "Digital Love",
			Artist:     "Daft Punk",
			DurationMs: 298000,
		},
	})
	if err != nil {
		t.Fatalf("SET_TRACK: %v", err)
	}

	select {
	case dto := <-resolvedCh:
		if dto.ActiveTrack == nil || !strings.Contains(dto.ActiveTrack.StreamURL, hex.EncodeToString(piecesRoot)) {
			t.Fatalf("unexpected resolved stream URL: %+v", dto.ActiveTrack)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto-resolved party track stream_url")
	}

	if resolver.callCount() != 1 {
		t.Fatalf("expected 1 resolve call, got %d", resolver.callCount())
	}

	// Play / Pause / Seek on the SAME active track must reuse cached stream (0 additional resolves)
	for _, cmd := range []*pbv1.SessionCommand{
		{Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY},
		{Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SEEK, PositionMs: 42000},
		{Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PAUSE},
	} {
		if _, err := mgr.SendCommand(context.Background(), cmd); err != nil {
			t.Fatalf("SendCommand(%v): %v", cmd.Type, err)
		}
	}
	if resolver.callCount() != 1 {
		t.Fatalf("expected cached stream reused across play/seek/pause (1 call), got %d", resolver.callCount())
	}

	// Switching to a different track triggers a fresh resolve
	piecesRoot2, _ := hex.DecodeString("fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210")
	_, err = mgr.SendCommand(context.Background(), &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK,
		Track: &pbv1.SessionTrackRef{
			GroupId:    "grp-a",
			PiecesRoot: piecesRoot2,
			Title:      "Aerodynamic",
			Artist:     "Daft Punk",
			DurationMs: 212000,
		},
	})
	if err != nil {
		t.Fatalf("SET_TRACK 2: %v", err)
	}

	select {
	case dto := <-resolvedCh:
		if dto.ActiveTrack == nil || !strings.Contains(dto.ActiveTrack.StreamURL, hex.EncodeToString(piecesRoot2)) {
			t.Fatalf("unexpected resolved stream URL for track 2: %+v", dto.ActiveTrack)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for track 2 auto-resolution")
	}
	if resolver.callCount() != 2 {
		t.Fatalf("expected 2 resolve calls after track change, got %d", resolver.callCount())
	}
}
