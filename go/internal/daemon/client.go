package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// ErrNotConnected is returned by RPC wrappers when peerpolisd is currently unreachable.
var ErrNotConnected = errors.New("peerpolisd is not connected")

// ErrExternalStreamsUnsupported is returned when an older peerpolisd does not implement
// InspectExternalTorrent / OpenExternalPublicStream.
var ErrExternalStreamsUnsupported = errors.New("peerpolisd does not yet expose external public stream RPCs")

// Client manages the pure-Go gRPC connection to peerpolisd with non-blocking
// exponential-backoff reconnect and a background WatchEvents stream pump.
type Client struct {
	mu                    sync.RWMutex
	grpcAddr              string
	streamBaseURLOverride string
	initialBackoff        time.Duration
	maxBackoff            time.Duration
	dialCheckTimeout      time.Duration
	swarmPollIntervalMS   uint32
	onEvent               EventHandler
	logger                *slog.Logger

	conn          *grpc.ClientConn
	svc           pbv1.DaemonServiceClient
	status        DaemonStatus
	started       bool
	closed        bool
	loopCtx       context.Context
	loopCancel    context.CancelFunc
	sessionCancel context.CancelFunc
	reconnectCh   chan struct{}
	wg            sync.WaitGroup
}

// NewClient constructs a new PeerPolis daemon gRPC client without blocking on network I/O.
func NewClient(opts ClientOptions) *Client {
	addr := strings.TrimSpace(opts.GRPCAddr)
	if addr == "" {
		addr = config.DefaultDaemonGRPCAddr()
	}
	override := strings.TrimRight(strings.TrimSpace(opts.StreamBaseURLOverride), "/")

	initBackoff := opts.InitialBackoff
	if initBackoff <= 0 {
		initBackoff = 500 * time.Millisecond
	}
	maxBackoff := opts.MaxBackoff
	if maxBackoff < initBackoff {
		maxBackoff = 15 * time.Second
	}
	dialTimeout := opts.DialCheckTimeout
	if dialTimeout <= 0 {
		dialTimeout = 3 * time.Second
	}
	pollMS := opts.SwarmPollIntervalMS
	if pollMS == 0 {
		pollMS = 1500
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Client{
		grpcAddr:              addr,
		streamBaseURLOverride: override,
		initialBackoff:        initBackoff,
		maxBackoff:            maxBackoff,
		dialCheckTimeout:      dialTimeout,
		swarmPollIntervalMS:   pollMS,
		onEvent:               opts.OnEvent,
		logger:                logger,
		reconnectCh:           make(chan struct{}, 1),
		status: DaemonStatus{
			State:                 StateDisconnected,
			Connected:             false,
			GRPCAddr:              addr,
			StreamBaseURLOverride: override,
			UpdatedAtUnixMS:       time.Now().UTC().UnixMilli(),
		},
	}
}

// Start launches the non-blocking background connection and WatchEvents lifecycle loop.
func (c *Client) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return
	}
	loopCtx, loopCancel := context.WithCancel(ctx)
	c.loopCtx = loopCtx
	c.loopCancel = loopCancel
	c.started = true
	c.wg.Add(1)
	c.mu.Unlock()

	go c.lifecycleLoop(loopCtx)
}

// Close cancels the background loop, closes the active gRPC connection, and waits for clean shutdown.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	loopCancel := c.loopCancel
	sessionCancel := c.sessionCancel
	c.sessionCancel = nil
	c.mu.Unlock()

	if sessionCancel != nil {
		sessionCancel()
	}
	if loopCancel != nil {
		loopCancel()
	}

	c.wg.Wait()

	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.svc = nil
	c.status.State = StateDisconnected
	c.status.Connected = false
	c.status.UpdatedAtUnixMS = time.Now().UTC().UnixMilli()
	c.mu.Unlock()

	if conn != nil {
		return conn.Close()
	}
	return nil
}

// Reconnect updates the target address/stream override (when provided) and wakes
// the background reconnect loop immediately without blocking the caller.
func (c *Client) Reconnect(grpcAddr, streamBaseURLOverride string) DaemonStatus {
	c.mu.Lock()
	if trimmed := strings.TrimSpace(grpcAddr); trimmed != "" {
		c.grpcAddr = trimmed
	} else if c.grpcAddr == "" {
		c.grpcAddr = config.DefaultDaemonGRPCAddr()
	}
	c.streamBaseURLOverride = strings.TrimRight(strings.TrimSpace(streamBaseURLOverride), "/")
	c.status.GRPCAddr = c.grpcAddr
	c.status.StreamBaseURLOverride = c.streamBaseURLOverride
	sessionCancel := c.sessionCancel
	snap := c.status
	c.mu.Unlock()

	if sessionCancel != nil {
		sessionCancel()
	}
	select {
	case c.reconnectCh <- struct{}{}:
	default:
	}

	return snap
}

// UpdateConfig updates the gRPC address and optional stream base URL override,
// triggering a reconnect only when the gRPC address actually changed.
func (c *Client) UpdateConfig(grpcAddr, streamBaseURLOverride string) {
	resolvedAddr := strings.TrimSpace(grpcAddr)
	if resolvedAddr == "" {
		resolvedAddr = config.DefaultDaemonGRPCAddr()
	}
	resolvedOverride := strings.TrimRight(strings.TrimSpace(streamBaseURLOverride), "/")

	c.mu.Lock()
	addrChanged := c.grpcAddr != resolvedAddr
	c.grpcAddr = resolvedAddr
	c.streamBaseURLOverride = resolvedOverride
	c.status.GRPCAddr = resolvedAddr
	c.status.StreamBaseURLOverride = resolvedOverride
	sessionCancel := c.sessionCancel
	c.mu.Unlock()

	if addrChanged {
		if sessionCancel != nil {
			sessionCancel()
		}
		select {
		case c.reconnectCh <- struct{}{}:
		default:
		}
	}
}

// Status returns a thread-safe snapshot of the current daemon connection status.
func (c *Client) Status() DaemonStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

// IsConnected reports whether the gRPC connection to peerpolisd is currently healthy.
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status.Connected && c.svc != nil
}

// BuildStreamURL returns a playable loopback HTTP Range URL for a SearchHit.
// If hitStreamURL is provided by peerpolisd and no override is set, it is returned directly;
// if StreamBaseURLOverride is configured, its scheme/host/base replaces the origin.
func (c *Client) BuildStreamURL(hitStreamURL, groupID, piecesRootHex string) string {
	c.mu.RLock()
	override := c.streamBaseURLOverride
	discovered := strings.TrimRight(strings.TrimSpace(c.status.StreamBaseURL), "/")
	c.mu.RUnlock()

	trimmedHit := strings.TrimSpace(hitStreamURL)
	if override != "" {
		if trimmedHit != "" {
			if parsed, err := url.Parse(trimmedHit); err == nil && parsed.Path != "" {
				return override + parsed.EscapedPath()
			}
		}
		if groupID != "" && piecesRootHex != "" {
			return fmt.Sprintf("%s/stream/%s/%s", override, url.PathEscape(groupID), url.PathEscape(piecesRootHex))
		}
		return trimmedHit
	}

	if trimmedHit != "" {
		return trimmedHit
	}
	if groupID == "" || piecesRootHex == "" {
		return ""
	}
	base := discovered
	if base == "" {
		base = config.DefaultStreamHTTPBaseURL
	}
	return fmt.Sprintf("%s/stream/%s/%s", base, url.PathEscape(groupID), url.PathEscape(piecesRootHex))
}

func (c *Client) activeService() (pbv1.DaemonServiceClient, error) {
	c.mu.RLock()
	svc := c.svc
	connected := c.status.Connected
	c.mu.RUnlock()
	if !connected || svc == nil {
		return nil, ErrNotConnected
	}
	return svc, nil
}

// Ping executes the DaemonService.Ping RPC.
func (c *Client) Ping(ctx context.Context) (*pbv1.PingResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.Ping(ctx, &pbv1.PingRequest{})
}

// GetNodeStatus executes DaemonService.GetNodeStatus and refreshes cached status metadata.
func (c *Client) GetNodeStatus(ctx context.Context) (*pbv1.GetNodeStatusResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetNodeStatus(ctx, &pbv1.GetNodeStatusRequest{})
	if err != nil {
		return nil, err
	}
	c.applyNodeStatus(resp)
	return resp, nil
}

// ListGroups executes DaemonService.ListGroups.
func (c *Client) ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListGroups(ctx, &pbv1.ListGroupsRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetGroups(), nil
}

// ListShareMounts executes DaemonService.ListShareMounts for a group (or all groups if groupID is empty).
func (c *Client) ListShareMounts(ctx context.Context, groupID string) (*pbv1.ListSharesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.ListShareMounts(ctx, &pbv1.ListSharesRequest{GroupId: groupID})
}

// ListStorageLeases executes DaemonService.ListStorageLeases for a group (lease_type = -1 for all).
func (c *Client) ListStorageLeases(ctx context.Context, groupID string) (*pbv1.ListPoolLeasesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.ListStorageLeases(ctx, &pbv1.ListPoolLeasesRequest{
		GroupId:   groupID,
		LeaseType: -1,
	})
}

// Search executes DaemonService.Search across joined groups and Public Group.
func (c *Client) Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.SearchRequest{}
	}
	resp, err := svc.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.GetHits(), nil
}

// GetSwarmHealth executes DaemonService.GetSwarmHealth for a specific torrent in a group.
func (c *Client) GetSwarmHealth(ctx context.Context, groupID, infoHashV2Hex string) (*pbv1.SwarmStatus, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetSwarmHealth(ctx, &pbv1.GetSwarmStatusRequest{
		GroupId:       groupID,
		InfoHashV2Hex: infoHashV2Hex,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetStatus(), nil
}

// SupportsExternalStreams reports that this client build includes the
// InspectExternalTorrent and OpenExternalPublicStream gRPC wrappers.
func (c *Client) SupportsExternalStreams() bool {
	return true
}

// RewriteStreamURL replaces the scheme/host of rawURL with StreamBaseURLOverride when configured.
func (c *Client) RewriteStreamURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	c.mu.RLock()
	override := c.streamBaseURLOverride
	c.mu.RUnlock()
	if override == "" {
		return trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Path == "" {
		return trimmed
	}
	out := override + parsed.EscapedPath()
	if parsed.RawQuery != "" {
		out += "?" + parsed.RawQuery
	}
	return out
}

// InspectExternalTorrent executes DaemonService.InspectExternalTorrent on peerpolisd's
// public BitTorrent client (NoUpload=false) to retrieve BEP 9 torrent file listings.
func (c *Client) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.InspectExternalTorrentRequest{}
	}
	resp, err := svc.InspectExternalTorrent(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, fmt.Errorf("%w: %v", ErrExternalStreamsUnsupported, err)
		}
		return nil, err
	}
	return resp, nil
}

// OpenExternalPublicStream executes DaemonService.OpenExternalPublicStream on peerpolisd's
// public BitTorrent client (NoUpload=false) and returns a playable loopback HTTP Range URL.
func (c *Client) OpenExternalPublicStream(ctx context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.OpenExternalPublicStreamRequest{}
	}
	resp, err := svc.OpenExternalPublicStream(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, fmt.Errorf("%w: %v", ErrExternalStreamsUnsupported, err)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned empty OpenExternalPublicStream response")
	}
	streamURL := strings.TrimSpace(resp.GetStreamUrl())
	if streamURL == "" && strings.TrimSpace(resp.GetInfoHash()) != "" {
		c.mu.RLock()
		base := c.streamBaseURLOverride
		if base == "" {
			base = strings.TrimRight(strings.TrimSpace(c.status.StreamBaseURL), "/")
		}
		c.mu.RUnlock()
		if base == "" {
			base = config.DefaultStreamHTTPBaseURL
		}
		streamURL = fmt.Sprintf("%s/stream/external/%s/%d", base, url.PathEscape(resp.GetInfoHash()), resp.GetFileIndex())
	} else {
		streamURL = c.RewriteStreamURL(streamURL)
	}
	resp.StreamUrl = streamURL
	return resp, nil
}

func (c *Client) lifecycleLoop(loopCtx context.Context) {
	defer c.wg.Done()

	backoff := c.initialBackoff
	firstAttempt := true

	for {
		if loopCtx.Err() != nil {
			return
		}

		// Drain any pending reconnect signal before starting a fresh attempt.
		select {
		case <-c.reconnectCh:
		default:
		}

		c.mu.RLock()
		rawAddr := c.grpcAddr
		c.mu.RUnlock()

		nextState := StateReconnecting
		if firstAttempt {
			nextState = StateConnecting
			firstAttempt = false
		}
		c.setDisconnectedStatus(nextState, rawAddr, "")

		sessionCtx, sessionCancel := context.WithCancel(loopCtx)
		c.mu.Lock()
		c.sessionCancel = sessionCancel
		c.mu.Unlock()

		target := normalizeGRPCTarget(rawAddr)
		conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			sessionCancel()
			c.setDisconnectedStatus(StateReconnecting, rawAddr, fmt.Sprintf("dial %s: %v", rawAddr, err))
			if !c.waitBackoff(loopCtx, backoff) {
				return
			}
			backoff = min(backoff*2, c.maxBackoff)
			continue
		}

		svc := pbv1.NewDaemonServiceClient(conn)
		checkCtx, checkCancel := context.WithTimeout(sessionCtx, c.dialCheckTimeout)
		nodeStatus, statusErr := svc.GetNodeStatus(checkCtx, &pbv1.GetNodeStatusRequest{})
		var pingResp *pbv1.PingResponse
		if statusErr != nil && status.Code(statusErr) == codes.Unimplemented {
			pingResp, statusErr = svc.Ping(checkCtx, &pbv1.PingRequest{})
		}
		checkCancel()

		if statusErr != nil {
			_ = conn.Close()
			sessionCancel()
			if loopCtx.Err() != nil {
				return
			}
			// If Reconnect() cancelled sessionCtx, retry immediately with reset backoff.
			if sessionCtx.Err() != nil {
				backoff = c.initialBackoff
				continue
			}
			c.setDisconnectedStatus(StateReconnecting, rawAddr, statusErr.Error())
			if !c.waitBackoff(loopCtx, backoff) {
				return
			}
			backoff = min(backoff*2, c.maxBackoff)
			continue
		}

		// Connected successfully.
		backoff = c.initialBackoff
		c.setConnectedStatus(conn, svc, rawAddr, nodeStatus, pingResp)
		c.logger.Info("connected to peerpolisd",
			"addr", rawAddr,
			"version", c.Status().Version,
			"stream_base_url", c.Status().StreamBaseURL,
		)

		watchErr := c.watchLoop(sessionCtx, svc)

		// Tear down the dead/replaced session before reconnecting.
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
			c.svc = nil
		}
		c.sessionCancel = nil
		c.mu.Unlock()
		sessionCancel()
		_ = conn.Close()

		if loopCtx.Err() != nil {
			return
		}

		if watchErr != nil && sessionCtx.Err() == nil {
			c.setDisconnectedStatus(StateReconnecting, rawAddr, watchErr.Error())
			if !c.waitBackoff(loopCtx, backoff) {
				return
			}
			backoff = min(backoff*2, c.maxBackoff)
		}
	}
}

func (c *Client) watchLoop(ctx context.Context, svc pbv1.DaemonServiceClient) error {
	stream, err := svc.WatchEvents(ctx, &pbv1.WatchEventsRequest{
		IncludeSwarmProgress: true,
		SwarmPollIntervalMs:  c.swarmPollIntervalMS,
	})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return c.pollLoop(ctx, svc)
		}
		return err
	}

	for {
		ev, err := stream.Recv()
		if err != nil {
			if status.Code(err) == codes.Unimplemented {
				return c.pollLoop(ctx, svc)
			}
			if errors.Is(err, io.EOF) {
				return errors.New("peerpolisd WatchEvents stream closed")
			}
			return err
		}
		c.emit("daemon.event", watchEventToPayload(ev))
	}
}

func (c *Client) pollLoop(ctx context.Context, svc pbv1.DaemonServiceClient) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			checkCtx, cancel := context.WithTimeout(ctx, c.dialCheckTimeout)
			resp, err := svc.GetNodeStatus(checkCtx, &pbv1.GetNodeStatusRequest{})
			if err != nil && status.Code(err) == codes.Unimplemented {
				_, err = svc.Ping(checkCtx, &pbv1.PingRequest{})
			}
			cancel()
			if err != nil {
				return err
			}
			if resp != nil {
				c.applyNodeStatus(resp)
			}
		}
	}
}

func (c *Client) waitBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-c.reconnectCh:
		return true
	case <-timer.C:
		return true
	}
}

func (c *Client) setConnectedStatus(conn *grpc.ClientConn, svc pbv1.DaemonServiceClient, addr string, ns *pbv1.GetNodeStatusResponse, ping *pbv1.PingResponse) {
	c.mu.Lock()
	c.conn = conn
	c.svc = svc
	st := DaemonStatus{
		State:                 StateConnected,
		Connected:             true,
		GRPCAddr:              addr,
		StreamBaseURL:         config.DefaultStreamHTTPBaseURL,
		StreamBaseURLOverride: c.streamBaseURLOverride,
		UpdatedAtUnixMS:       time.Now().UTC().UnixMilli(),
	}
	if ns != nil {
		st.Version = ns.GetVersion()
		st.UptimeSeconds = ns.GetUptimeSeconds()
		st.UserID = ns.GetUserId()
		st.NodePeerID = ns.GetNodePeerId()
		st.DeviceName = ns.GetDeviceName()
		if base := strings.TrimRight(strings.TrimSpace(ns.GetHttpStreamBaseUrl()), "/"); base != "" {
			st.StreamBaseURL = base
		}
		st.GroupCount = ns.GetGroupCount()
		st.ActivePrivateSwarms = ns.GetActivePrivateSwarms()
		st.ActivePublicSwarms = ns.GetActivePublicSwarms()
	} else if ping != nil {
		st.Version = ping.GetVersion()
		st.UptimeSeconds = ping.GetUptimeSeconds()
	}
	c.status = st
	c.mu.Unlock()

	c.emit("daemon.status", st)
}

func (c *Client) applyNodeStatus(ns *pbv1.GetNodeStatusResponse) {
	if ns == nil {
		return
	}
	c.mu.Lock()
	c.status.Version = ns.GetVersion()
	c.status.UptimeSeconds = ns.GetUptimeSeconds()
	c.status.UserID = ns.GetUserId()
	c.status.NodePeerID = ns.GetNodePeerId()
	c.status.DeviceName = ns.GetDeviceName()
	if base := strings.TrimRight(strings.TrimSpace(ns.GetHttpStreamBaseUrl()), "/"); base != "" {
		c.status.StreamBaseURL = base
	}
	c.status.GroupCount = ns.GetGroupCount()
	c.status.ActivePrivateSwarms = ns.GetActivePrivateSwarms()
	c.status.ActivePublicSwarms = ns.GetActivePublicSwarms()
	c.status.UpdatedAtUnixMS = time.Now().UTC().UnixMilli()
	c.mu.Unlock()
}

func (c *Client) setDisconnectedStatus(state, addr, lastErr string) {
	c.mu.Lock()
	c.status = DaemonStatus{
		State:                 state,
		Connected:             false,
		GRPCAddr:              addr,
		StreamBaseURLOverride: c.streamBaseURLOverride,
		LastError:             lastErr,
		UpdatedAtUnixMS:       time.Now().UTC().UnixMilli(),
	}
	st := c.status
	c.mu.Unlock()

	c.emit("daemon.status", st)
}

func (c *Client) emit(eventType string, payload any) {
	if c.onEvent != nil {
		c.onEvent(eventType, payload)
	}
}

func normalizeGRPCTarget(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		trimmed = config.DefaultDaemonGRPCAddr()
	}
	switch {
	case strings.HasPrefix(trimmed, "unix://"):
		return trimmed
	case strings.HasPrefix(trimmed, "unix:"):
		return "unix://" + strings.TrimPrefix(trimmed, "unix:")
	case strings.HasPrefix(trimmed, "/"):
		return "unix://" + trimmed
	case strings.Contains(trimmed, "://"):
		return trimmed
	default:
		return "passthrough:///" + trimmed
	}
}
