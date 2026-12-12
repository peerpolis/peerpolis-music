package daemon

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 70: hermetic client-side tests for the remote player stream.

type m70Handler struct {
	commands chan RemoteCommand
	requests chan RemoteConsentRequest
	leases   chan RemoteLease
}

func newM70Handler() *m70Handler {
	return &m70Handler{
		commands: make(chan RemoteCommand, 8),
		requests: make(chan RemoteConsentRequest, 8),
		leases:   make(chan RemoteLease, 8),
	}
}

func (h *m70Handler) OnRemoteCommand(cmd RemoteCommand)               { h.commands <- cmd }
func (h *m70Handler) OnRemoteConsentRequest(req RemoteConsentRequest) { h.requests <- req }
func (h *m70Handler) OnRemoteLease(lease RemoteLease)                 { h.leases <- lease }

type m70MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	feature bool

	mu     sync.Mutex
	stream pbv1.DaemonService_AttachRemotePlayerServer

	hellos chan *pbv1.RemotePlayerHello
	events chan *pbv1.RemotePlayerEvent
}

func newM70MockDaemon(feature bool) *m70MockDaemon {
	return &m70MockDaemon{
		feature: feature,
		hellos:  make(chan *pbv1.RemotePlayerHello, 4),
		events:  make(chan *pbv1.RemotePlayerEvent, 32),
	}
}

func (s *m70MockDaemon) reportedVersion() string {
	return "0.58.0"
}

func (s *m70MockDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: s.reportedVersion()}, nil
}

func (s *m70MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           s.reportedVersion(),
		UserId:            "user",
		DeviceName:        "Desktop",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (s *m70MockDaemon) GetRemoteControlInfo(context.Context, *pbv1.GetRemoteControlInfoRequest) (*pbv1.GetRemoteControlInfoResponse, error) {
	return &pbv1.GetRemoteControlInfoResponse{Status: &pbv1.RemoteControlStatus{
		Enabled:    true,
		Bind:       "127.0.0.1:17425",
		LanUrls:    []string{"http://192.0.2.10:17425"},
		LanExposed: true,
	}}, nil
}

func (s *m70MockDaemon) GetIdentity(context.Context, *pbv1.GetIdentityRequest) (*pbv1.GetIdentityResponse, error) {
	return &pbv1.GetIdentityResponse{
		UserId: "user",
		DeviceCertificate: &pbv1.DeviceCertificate{
			DeviceId:   "dev-living",
			DeviceName: "Living room",
		},
	}, nil
}

func (s *m70MockDaemon) ListRemotePlayers(context.Context, *pbv1.ListRemotePlayersRequest) (*pbv1.ListRemotePlayersResponse, error) {
	if !s.feature {
		return nil, status.Error(codes.Unimplemented, "remote players are not implemented")
	}
	return &pbv1.ListRemotePlayersResponse{Enabled: true}, nil
}

func (s *m70MockDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream pbv1.DaemonService_WatchEventsServer) error {
	<-stream.Context().Done()
	return nil
}

func (s *m70MockDaemon) AttachRemotePlayer(stream pbv1.DaemonService_AttachRemotePlayerServer) error {
	if !s.feature {
		return status.Error(codes.Unimplemented, "remote players are not implemented")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	hello := first.GetHello()
	if hello == nil {
		return status.Error(codes.InvalidArgument, "hello required")
	}
	s.mu.Lock()
	s.stream = stream
	s.mu.Unlock()
	// Send the ack before publishing the hello: the test may push a directive as
	// soon as it sees the hello, and the client must have consumed the ack first.
	if err := stream.Send(&pbv1.RemotePlayerDirective{Body: &pbv1.RemotePlayerDirective_HelloAck{HelloAck: &pbv1.RemotePlayerHelloAck{
		PlayerId:            hello.GetDeviceId(),
		ProtocolVersion:     1,
		HeartbeatIntervalMs: 100,
		LeaseTtlMs:          20000,
		MaxCommandTtlMs:     60000,
	}}}); err != nil {
		return err
	}
	s.hellos <- hello
	for {
		ev, recvErr := stream.Recv()
		if recvErr != nil {
			return nil
		}
		s.events <- ev
	}
}

func (s *m70MockDaemon) send(t *testing.T, d *pbv1.RemotePlayerDirective) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stream == nil {
		t.Fatal("player stream is not attached")
	}
	if err := s.stream.Send(d); err != nil {
		t.Fatalf("send directive: %v", err)
	}
}

func (s *m70MockDaemon) waitEvent(t *testing.T, match func(*pbv1.RemotePlayerEvent) bool) *pbv1.RemotePlayerEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-s.events:
			if match(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out waiting for a player event")
			return nil
		}
	}
}

func startM70Daemon(t *testing.T, feature bool) (*m70MockDaemon, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	mock := newM70MockDaemon(feature)
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)
	return mock, lis.Addr().String()
}

func startM70Client(t *testing.T, addr string, handler *m70Handler) *Client {
	t.Helper()
	client := NewClient(ClientOptions{GRPCAddr: addr, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	client.SetRemotePlayerEnabled(true)
	client.SetRemotePlayerHandler(handler)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() {
			return client
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("client did not connect")
	return nil
}

func TestM70AttachPlayerRegistersCapabilities(t *testing.T) {
	mock, addr := startM70Daemon(t, true)
	handler := newM70Handler()
	client := startM70Client(t, addr, handler)

	select {
	case hello := <-mock.hellos:
		if hello.GetDeviceId() != "dev-living" || hello.GetDeviceName() != "Living room" {
			t.Fatalf("hello identity = %v", hello)
		}
		if hello.GetProtocolVersion() != 1 || len(hello.GetCapabilities()) != len(RemotePlayerCapabilities) {
			t.Fatalf("hello caps = %v", hello)
		}
		if !client.SupportsFeature(context.Background(), FeatureRemotePlayer) {
			t.Fatal("remote_player capability not detected")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("client never sent a hello")
	}
}

func TestM70ConsentPromptAndGrant(t *testing.T) {
	mock, addr := startM70Daemon(t, true)
	handler := newM70Handler()
	client := startM70Client(t, addr, handler)
	select {
	case <-mock.hellos:
	case <-time.After(3 * time.Second):
		t.Fatal("client never sent a hello")
	}

	mock.send(t, &pbv1.RemotePlayerDirective{Body: &pbv1.RemotePlayerDirective_ConsentRequest{ConsentRequest: &pbv1.RemoteConsentRequest{
		RequestId:         "req-1",
		ControllerTokenId: "tok-1",
		ControllerLabel:   "Henrique's phone",
		Scopes:            []string{"transport", "volume"},
		ExpiresAtMs:       time.Now().Add(time.Minute).UnixMilli(),
	}}})
	select {
	case req := <-handler.requests:
		if req.RequestID != "req-1" || req.ControllerLabel != "Henrique's phone" || len(req.Scopes) != 2 {
			t.Fatalf("consent request = %+v", req)
		}
		client.DecideRemoteConsent(req.RequestID, true, req.Scopes)
	case <-time.After(3 * time.Second):
		t.Fatal("consent request never reached the handler")
	}
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		decision := ev.GetConsentDecision()
		return decision != nil && decision.GetGranted() && decision.GetRequestId() == "req-1"
	})

	client.SetRemotePlayerGrants([]RemoteConsentGrant{{
		TokenID:   "tok-1",
		Label:     "Henrique's phone",
		Scopes:    []string{"transport", "volume"},
		GrantedAt: time.Now(),
		ExpiresAt: time.Now().Add(90 * 24 * time.Hour),
	}})
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		state := ev.GetConsent()
		return state != nil && len(state.GetGrants()) == 1 && state.GetGrants()[0].GetControllerTokenId() == "tok-1"
	})

	mock.send(t, &pbv1.RemotePlayerDirective{Body: &pbv1.RemotePlayerDirective_Command{Command: &pbv1.RemotePlayerCommand{
		CommandId:         "cmd-1",
		PlayerId:          "dev-living",
		ControllerTokenId: "tok-1",
		ControllerLabel:   "Henrique's phone",
		Action:            "pause",
		IssuedAtMs:        time.Now().UnixMilli(),
		ExpiresAtMs:       time.Now().Add(10 * time.Second).UnixMilli(),
	}}})
	select {
	case cmd := <-handler.commands:
		if cmd.CommandID != "cmd-1" || cmd.Action != "pause" || cmd.ControllerLabel != "Henrique's phone" {
			t.Fatalf("command = %+v", cmd)
		}
		client.CompleteRemoteCommand(cmd.CommandID, "applied", "")
	case <-time.After(3 * time.Second):
		t.Fatal("command never reached the handler")
	}
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		ack := ev.GetAck()
		return ack != nil && ack.GetCommandId() == "cmd-1" && ack.GetStatus() == "applied"
	})

	mock.send(t, &pbv1.RemotePlayerDirective{Body: &pbv1.RemotePlayerDirective_Lease{Lease: &pbv1.RemotePlaybackLease{
		ControllerTokenId: "tok-1",
		ControllerLabel:   "Henrique's phone",
		ExpiresAtMs:       time.Now().Add(20 * time.Second).UnixMilli(),
	}}})
	select {
	case lease := <-handler.leases:
		if !lease.Active || lease.Label != "Henrique's phone" {
			t.Fatalf("lease = %+v", lease)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lease never reached the handler")
	}
}

func TestM70OldDaemonCapabilityGate(t *testing.T) {
	mock, addr := startM70Daemon(t, false)
	handler := newM70Handler()
	client := startM70Client(t, addr, handler)

	if client.SupportsFeature(context.Background(), FeatureRemotePlayer) {
		t.Fatal("remote_player must be unsupported when ListRemotePlayers is Unimplemented")
	}
	select {
	case <-mock.hellos:
		t.Fatal("client attached a player to a daemon without the feature")
	case <-time.After(300 * time.Millisecond):
	}
	message := FeatureMessageForVersion(FeatureRemotePlayer, "0.57.1")
	if !strings.Contains(message, "0.58.0") || !strings.Contains(message, "Core M38") {
		t.Fatalf("capability copy = %q", message)
	}
}

func TestM70CommandExecutionAcks(t *testing.T) {
	mock, addr := startM70Daemon(t, true)
	handler := newM70Handler()
	client := startM70Client(t, addr, handler)
	select {
	case <-mock.hellos:
	case <-time.After(3 * time.Second):
		t.Fatal("client never sent a hello")
	}
	send := func(commandID, action string) {
		mock.send(t, &pbv1.RemotePlayerDirective{Body: &pbv1.RemotePlayerDirective_Command{Command: &pbv1.RemotePlayerCommand{
			CommandId:         commandID,
			PlayerId:          "dev-living",
			ControllerTokenId: "tok-1",
			ControllerLabel:   "Henrique's phone",
			Action:            action,
			IssuedAtMs:        time.Now().UnixMilli(),
			ExpiresAtMs:       time.Now().Add(10 * time.Second).UnixMilli(),
		}}})
	}
	send("cmd-apply", "pause")
	select {
	case cmd := <-handler.commands:
		client.CompleteRemoteCommand(cmd.CommandID, "applied", "")
	case <-time.After(3 * time.Second):
		t.Fatal("applied command never reached the handler")
	}
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		ack := ev.GetAck()
		return ack != nil && ack.GetCommandId() == "cmd-apply" && ack.GetStatus() == "applied"
	})

	send("cmd-reject", "next")
	select {
	case cmd := <-handler.commands:
		client.CompleteRemoteCommand(cmd.CommandID, "rejected", "cast_active")
	case <-time.After(3 * time.Second):
		t.Fatal("rejected command never reached the handler")
	}
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		ack := ev.GetAck()
		return ack != nil && ack.GetCommandId() == "cmd-reject" &&
			ack.GetStatus() == "rejected" && ack.GetErrorCode() == "cast_active"
	})
}

func TestM70OwnerPreemptsController(t *testing.T) {
	mock, addr := startM70Daemon(t, true)
	client := startM70Client(t, addr, newM70Handler())
	select {
	case <-mock.hellos:
	case <-time.After(3 * time.Second):
		t.Fatal("client never sent a hello")
	}
	// The client installs its outbox before the first heartbeat; waiting for that
	// heartbeat proves the hello ack was processed and the outbox is ready.
	mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool { return ev.GetHeartbeat() != nil })
	client.SendRemoteOwnerInput("pause")
	ev := mock.waitEvent(t, func(ev *pbv1.RemotePlayerEvent) bool {
		return ev.GetOwnerInput() != nil
	})
	if ev.GetOwnerInput().GetAction() != "pause" {
		t.Fatalf("owner input action = %q", ev.GetOwnerInput().GetAction())
	}
}
