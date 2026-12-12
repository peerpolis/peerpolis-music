package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/version"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 70: the client side of the Core M38 remote player stream.
//
// The player attaches to the daemon it is already connected to, announces its
// capabilities, state and consent grants, heartbeats every few seconds, reports
// local owner input and forwards consented commands to the app layer. Nothing
// here executes playback: the app emits the command to Qt and calls
// CompleteRemoteCommand with the truthful result.

const (
	remotePlayerProtocolVersion = 1
	remotePlayerHeartbeat       = 5 * time.Second
	remotePlayerMaxTextBytes    = 256
	remotePlayerMaxConsent      = 16
	remotePlayerStreamTimeout   = 5 * time.Second
)

// RemotePlayerCapabilities is the fixed capability set this client supports.
var RemotePlayerCapabilities = []string{"play", "pause", "play_pause", "next", "prev", "seek", "set_volume"}

// RemoteConsentGrant is one controller the local user allowed.
type RemoteConsentGrant struct {
	TokenID   string    `json:"token_id"`
	Label     string    `json:"label"`
	Scopes    []string  `json:"scopes"`
	GrantedAt time.Time `json:"granted_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// RemotePlayerState is the bounded now-playing snapshot reported to the daemon.
type RemotePlayerState struct {
	Playing    bool   `json:"playing"`
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Volume     uint32 `json:"volume"`
	Revision   uint64 `json:"revision"`
}

// RemoteCommand is one command received from the daemon.
type RemoteCommand struct {
	CommandID       string `json:"command_id"`
	Action          string `json:"action"`
	PositionMS      int64  `json:"position_ms,omitempty"`
	Volume          uint32 `json:"volume,omitempty"`
	ControllerLabel string `json:"controller_label,omitempty"`
	ExpiresAtMS     int64  `json:"expires_at_ms,omitempty"`
}

// RemoteConsentRequest is one pending consent prompt.
type RemoteConsentRequest struct {
	RequestID       string   `json:"request_id"`
	ControllerToken string   `json:"controller_token_id"`
	ControllerLabel string   `json:"controller_label"`
	Scopes          []string `json:"scopes"`
	ExpiresAtMS     int64    `json:"expires_at_ms"`
}

// RemoteLease is the daemon-reported controller lease.
type RemoteLease struct {
	Active      bool   `json:"active"`
	Label       string `json:"label,omitempty"`
	OwnerActive bool   `json:"owner_active"`
}

// RemotePlayerHandler receives stream events on the daemon client goroutine. It
// must not block: the app emits events and returns.
type RemotePlayerHandler interface {
	OnRemoteCommand(RemoteCommand)
	OnRemoteConsentRequest(RemoteConsentRequest)
	OnRemoteLease(RemoteLease)
}

type remotePlayerRuntime struct {
	mu      sync.Mutex
	enabled bool
	name    string
	grants  []RemoteConsentGrant
	state   RemotePlayerState
	handler RemotePlayerHandler
	outbox  chan *pbv1.RemotePlayerEvent
	cancel  context.CancelFunc
}

// SetRemotePlayerHandler installs the app-side event sink.
func (c *Client) SetRemotePlayerHandler(h RemotePlayerHandler) {
	if c == nil {
		return
	}
	c.remotePlayer.mu.Lock()
	c.remotePlayer.handler = h
	c.remotePlayer.mu.Unlock()
}

// RemotePlayerEnabled reports whether the local master switch allows control.
func (c *Client) RemotePlayerEnabled() bool {
	if c == nil {
		return false
	}
	c.remotePlayer.mu.Lock()
	defer c.remotePlayer.mu.Unlock()
	return c.remotePlayer.enabled
}

// SetRemotePlayerEnabled flips the local master switch. Detaching and
// re-attaching uses a fresh daemon session, so the change applies immediately.
func (c *Client) SetRemotePlayerEnabled(enabled bool) {
	if c == nil {
		return
	}
	c.remotePlayer.mu.Lock()
	changed := c.remotePlayer.enabled != enabled
	c.remotePlayer.enabled = enabled
	cancel := c.remotePlayer.cancel
	c.remotePlayer.mu.Unlock()
	if !changed {
		return
	}
	if !enabled && cancel != nil {
		cancel()
	}
	if c.IsConnected() {
		c.ReconnectMode(nil, nil)
	}
}

// SetRemotePlayerName stores the device label reported in the hello.
func (c *Client) SetRemotePlayerName(name string) {
	if c == nil {
		return
	}
	c.remotePlayer.mu.Lock()
	c.remotePlayer.name = strings.TrimSpace(name)
	c.remotePlayer.mu.Unlock()
}

// SetRemotePlayerGrants replaces the local consent list and announces it.
func (c *Client) SetRemotePlayerGrants(grants []RemoteConsentGrant) {
	if c == nil {
		return
	}
	c.remotePlayer.mu.Lock()
	c.remotePlayer.grants = append([]RemoteConsentGrant(nil), grants...)
	c.remotePlayer.mu.Unlock()
	c.pushRemoteEvent(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_Consent{Consent: c.consentStateProto()}})
}

// SetRemotePlayerState stores the latest playback snapshot for heartbeats.
func (c *Client) SetRemotePlayerState(state RemotePlayerState) {
	if c == nil {
		return
	}
	c.remotePlayer.mu.Lock()
	c.remotePlayer.state = state
	c.remotePlayer.mu.Unlock()
}

// SendRemoteOwnerInput tells the daemon that the local user took control.
func (c *Client) SendRemoteOwnerInput(action string) {
	if c == nil {
		return
	}
	if !c.RemotePlayerEnabled() {
		return
	}
	c.pushRemoteEvent(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_OwnerInput{OwnerInput: &pbv1.RemotePlayerOwnerInput{
		Action: strings.TrimSpace(action),
		AtMs:   time.Now().UnixMilli(),
	}}})
}

// CompleteRemoteCommand sends the terminal ack for one command.
func (c *Client) CompleteRemoteCommand(commandID, status, errorCode string) {
	if c == nil || commandID == "" {
		return
	}
	if status == "" {
		status = "rejected"
	}
	c.pushRemoteEvent(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_Ack{Ack: &pbv1.RemotePlayerCommandAck{
		CommandId: commandID,
		Status:    status,
		ErrorCode: errorCode,
		State:     c.remoteStateProto(),
	}}})
}

// DecideRemoteConsent answers one consent prompt.
func (c *Client) DecideRemoteConsent(requestID string, granted bool, scopes []string) {
	if c == nil || requestID == "" {
		return
	}
	reason := "denied_by_user"
	if granted {
		reason = ""
	}
	c.pushRemoteEvent(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_ConsentDecision{ConsentDecision: &pbv1.RemoteConsentDecision{
		RequestId: requestID,
		Granted:   granted,
		Scopes:    append([]string(nil), scopes...),
		Reason:    reason,
	}}})
}

func (c *Client) pushRemoteEvent(ev *pbv1.RemotePlayerEvent) bool {
	if c == nil || ev == nil {
		return false
	}
	c.remotePlayer.mu.Lock()
	outbox := c.remotePlayer.outbox
	c.remotePlayer.mu.Unlock()
	if outbox == nil {
		return false
	}
	select {
	case outbox <- ev:
		return true
	default:
		return false
	}
}

func (c *Client) remotePlayerHandler() RemotePlayerHandler {
	c.remotePlayer.mu.Lock()
	defer c.remotePlayer.mu.Unlock()
	return c.remotePlayer.handler
}

func (c *Client) remoteStateProto() *pbv1.RemotePlayerState {
	c.remotePlayer.mu.Lock()
	st := c.remotePlayer.state
	c.remotePlayer.mu.Unlock()
	return &pbv1.RemotePlayerState{
		Playing:    st.Playing,
		Title:      truncateRemoteText(st.Title),
		Artist:     truncateRemoteText(st.Artist),
		PositionMs: clampRemoteInt(st.PositionMS, 0, 86_400_000),
		DurationMs: clampRemoteInt(st.DurationMS, 0, 86_400_000),
		Volume:     clampRemoteVolume(st.Volume),
		Revision:   st.Revision,
		AsOfMs:     time.Now().UnixMilli(),
	}
}

func (c *Client) consentStateProto() *pbv1.RemotePlayerConsentState {
	c.remotePlayer.mu.Lock()
	grants := append([]RemoteConsentGrant(nil), c.remotePlayer.grants...)
	c.remotePlayer.mu.Unlock()
	out := make([]*pbv1.RemoteConsentGrant, 0, len(grants))
	for _, g := range grants {
		out = append(out, &pbv1.RemoteConsentGrant{
			ControllerTokenId: g.TokenID,
			Scopes:            append([]string(nil), g.Scopes...),
			GrantedAtMs:       g.GrantedAt.UnixMilli(),
			ExpiresAtMs:       grantExpiryMS(g.ExpiresAt),
		})
	}
	return &pbv1.RemotePlayerConsentState{Grants: out}
}

func grantExpiryMS(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// refreshRemoteControlStatus reads the redacted Core M35 console status once per
// connection. GetNodeStatus does not carry it; GetRemoteControlInfo does, and it
// also reports enabled=false when the console is off.
func (c *Client) refreshRemoteControlStatus(ctx context.Context, svc pbv1.DaemonServiceClient) {
	if c == nil || svc == nil {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := svc.GetRemoteControlInfo(callCtx, &pbv1.GetRemoteControlInfoRequest{})
	if err != nil {
		return
	}
	st := resp.GetStatus()
	if st == nil {
		return
	}
	c.mu.Lock()
	c.status.RemoteControl = &RemoteControlStatus{
		Enabled:             st.GetEnabled(),
		Bind:                st.GetBind(),
		LANURLs:             append([]string(nil), st.GetLanUrls()...),
		TLSEnabled:          st.GetTlsEnabled(),
		LANExposed:          st.GetLanExposed(),
		PlayersOnline:       st.GetPlayersOnline(),
		PlayerCommandsTotal: st.GetPlayerCommandsTotal(),
	}
	c.mu.Unlock()
}

func (c *Client) remotePlayerWanted() bool {
	if c == nil || !c.RemotePlayerEnabled() {
		return false
	}
	st := c.Status()
	if st.RemoteControl == nil || !st.RemoteControl.Enabled {
		return false
	}
	return c.SupportsFeature(context.Background(), FeatureRemotePlayer)
}

// remotePlayerLoop keeps one stream attachment alive for the daemon session.
func (c *Client) remotePlayerLoop(ctx context.Context, svc pbv1.DaemonServiceClient) error {
	if !c.remotePlayerWanted() {
		return nil
	}
	for {
		err := c.remotePlayerSession(ctx, svc)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil || !c.remotePlayerWanted() {
			return err
		}
		if status.Code(err) == codes.Unimplemented || status.Code(err) == codes.FailedPrecondition {
			c.logger.Debug("remote player stream unavailable", "error", err)
			return nil
		}
		c.logger.Warn("remote player stream lost", "error", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) remotePlayerSession(ctx context.Context, svc pbv1.DaemonServiceClient) error {
	idCtx, cancel := context.WithTimeout(ctx, remotePlayerStreamTimeout)
	deviceID, certName, err := c.deviceIdentity(idCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("remote player identity: %w", err)
	}
	if deviceID == "" {
		return errors.New("remote player: empty device id")
	}
	name := certName
	c.remotePlayer.mu.Lock()
	if c.remotePlayer.name != "" {
		name = c.remotePlayer.name
	}
	c.remotePlayer.mu.Unlock()
	if name == "" {
		name = c.Status().DeviceName
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	stream, err := svc.AttachRemotePlayer(streamCtx)
	if err != nil {
		streamCancel()
		return err
	}
	defer streamCancel()
	if err := stream.Send(c.remoteHello(deviceID, name)); err != nil {
		return err
	}
	ack, err := stream.Recv()
	if err != nil {
		return err
	}
	helloAck := ack.GetHelloAck()
	if helloAck == nil {
		return errors.New("remote player: unexpected first directive")
	}
	heartbeat := time.Duration(helloAck.GetHeartbeatIntervalMs()) * time.Millisecond
	if heartbeat <= 0 {
		heartbeat = remotePlayerHeartbeat
	}

	outbox := make(chan *pbv1.RemotePlayerEvent, 16)
	c.remotePlayer.mu.Lock()
	c.remotePlayer.outbox = outbox
	c.remotePlayer.cancel = streamCancel
	c.remotePlayer.mu.Unlock()
	defer func() {
		c.remotePlayer.mu.Lock()
		if c.remotePlayer.outbox == outbox {
			c.remotePlayer.outbox = nil
			c.remotePlayer.cancel = nil
		}
		c.remotePlayer.mu.Unlock()
	}()

	if err := stream.Send(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_Heartbeat{Heartbeat: &pbv1.RemotePlayerHeartbeat{State: c.remoteStateProto()}}}); err != nil {
		return err
	}

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		ticker := time.NewTicker(heartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case ev := <-outbox:
				if err := stream.Send(ev); err != nil {
					return
				}
			case <-ticker.C:
				if !c.RemotePlayerEnabled() {
					continue
				}
				if err := stream.Send(&pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_Heartbeat{Heartbeat: &pbv1.RemotePlayerHeartbeat{State: c.remoteStateProto()}}}); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		streamCancel()
		<-writerDone
	}()

	for {
		directive, recvErr := stream.Recv()
		if recvErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return recvErr
		}
		c.handleRemoteDirective(directive)
	}
}

func (c *Client) remoteHello(deviceID, name string) *pbv1.RemotePlayerEvent {
	return &pbv1.RemotePlayerEvent{Body: &pbv1.RemotePlayerEvent_Hello{Hello: &pbv1.RemotePlayerHello{
		DeviceId:        deviceID,
		DeviceName:      truncateRemoteText(name),
		AppVersion:      version.Release(),
		ProtocolVersion: remotePlayerProtocolVersion,
		Capabilities:    append([]string(nil), RemotePlayerCapabilities...),
		State:           c.remoteStateProto(),
		Grants:          c.consentStateProto().GetGrants(),
	}}}
}

func (c *Client) handleRemoteDirective(d *pbv1.RemotePlayerDirective) {
	if d == nil {
		return
	}
	switch body := d.GetBody().(type) {
	case *pbv1.RemotePlayerDirective_Command:
		cmd := body.Command
		if cmd == nil {
			return
		}
		if !c.RemotePlayerEnabled() {
			c.CompleteRemoteCommand(cmd.GetCommandId(), "rejected", "disabled")
			return
		}
		if cmd.GetExpiresAtMs() > 0 && time.Now().UnixMilli() > cmd.GetExpiresAtMs() {
			c.CompleteRemoteCommand(cmd.GetCommandId(), "expired", "expired")
			return
		}
		handler := c.remotePlayerHandler()
		if handler == nil {
			c.CompleteRemoteCommand(cmd.GetCommandId(), "rejected", "no_handler")
			return
		}
		handler.OnRemoteCommand(RemoteCommand{
			CommandID:       cmd.GetCommandId(),
			Action:          cmd.GetAction(),
			PositionMS:      cmd.GetPositionMs(),
			Volume:          cmd.GetVolume(),
			ControllerLabel: cmd.GetControllerLabel(),
			ExpiresAtMS:     cmd.GetExpiresAtMs(),
		})
	case *pbv1.RemotePlayerDirective_ConsentRequest:
		req := body.ConsentRequest
		if req == nil {
			return
		}
		if !c.RemotePlayerEnabled() {
			c.DecideRemoteConsent(req.GetRequestId(), false, nil)
			return
		}
		if handler := c.remotePlayerHandler(); handler != nil {
			handler.OnRemoteConsentRequest(RemoteConsentRequest{
				RequestID:       req.GetRequestId(),
				ControllerToken: req.GetControllerTokenId(),
				ControllerLabel: req.GetControllerLabel(),
				Scopes:          append([]string(nil), req.GetScopes()...),
				ExpiresAtMS:     req.GetExpiresAtMs(),
			})
		}
	case *pbv1.RemotePlayerDirective_ConsentRevoked:
		if body.ConsentRevoked == nil {
			return
		}
		c.removeRemoteGrant(body.ConsentRevoked.GetControllerTokenId())
	case *pbv1.RemotePlayerDirective_Lease:
		lease := body.Lease
		if lease == nil {
			lease = &pbv1.RemotePlaybackLease{}
		}
		info := RemoteLease{
			Active:      lease.GetControllerTokenId() != "",
			Label:       lease.GetControllerLabel(),
			OwnerActive: lease.GetOwnerActive(),
		}
		if handler := c.remotePlayerHandler(); handler != nil {
			handler.OnRemoteLease(info)
		}
	}
}

func (c *Client) removeRemoteGrant(tokenID string) {
	if tokenID == "" {
		return
	}
	c.remotePlayer.mu.Lock()
	out := c.remotePlayer.grants[:0]
	for _, g := range c.remotePlayer.grants {
		if g.TokenID != tokenID {
			out = append(out, g)
		}
	}
	c.remotePlayer.grants = out
	c.remotePlayer.mu.Unlock()
}

func truncateRemoteText(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= remotePlayerMaxTextBytes {
		return s
	}
	return strings.ToValidUTF8(s[:remotePlayerMaxTextBytes], "")
}

func clampRemoteInt(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampRemoteVolume(v uint32) uint32 {
	if v > 100 {
		return 100
	}
	return v
}
