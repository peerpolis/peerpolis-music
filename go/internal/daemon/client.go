package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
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
// exponential-backoff reconnect, automatic local daemon discovery (when no
// explicit address is configured), and a background WatchEvents stream pump.
type Client struct {
	mu                    sync.RWMutex
	configuredAddr        string // empty => Auto-Discovery mode
	lastAutoAddr          string
	streamBaseURLOverride string
	discoverer            func() []string
	contextDialer         func(context.Context, string) (net.Conn, error)
	initialBackoff        time.Duration
	maxBackoff            time.Duration
	dialCheckTimeout      time.Duration
	swarmPollIntervalMS   uint32
	onEvent               EventHandler
	logger                *slog.Logger

	conn          *grpc.ClientConn
	svc           pbv1.DaemonServiceClient
	status        DaemonStatus
	capabilities  Capabilities
	started       bool
	closed        bool
	loopCtx       context.Context
	loopCancel    context.CancelFunc
	sessionCancel context.CancelFunc
	reconnectCh   chan struct{}
	wg            sync.WaitGroup

	// remotePlayer holds the UI M70 stream runtime (master switch, consent
	// grants, latest state, outbox). Guarded by its own mutex.
	remotePlayer remotePlayerRuntime
}

// NewClient constructs a new PeerPolis daemon gRPC client without blocking on network I/O.
// When opts.GRPCAddr is empty, the client runs in Auto-Discovery mode and probes local
// peerpolisd endpoints automatically on each connection attempt.
func NewClient(opts ClientOptions) *Client {
	configuredAddr := canonicalizeEndpoint(opts.GRPCAddr)
	override := strings.TrimRight(strings.TrimSpace(opts.StreamBaseURLOverride), "/")
	discoverer := opts.Discoverer
	if discoverer == nil {
		discoverer = DiscoverCandidates
	}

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

	initialDisplayAddr := configuredAddr
	if initialDisplayAddr == "" {
		initialDisplayAddr = config.DefaultDaemonGRPCAddr()
	}

	return &Client{
		configuredAddr:        configuredAddr,
		streamBaseURLOverride: override,
		discoverer:            discoverer,
		contextDialer:         opts.ContextDialer,
		initialBackoff:        initBackoff,
		maxBackoff:            maxBackoff,
		dialCheckTimeout:      dialTimeout,
		swarmPollIntervalMS:   pollMS,
		onEvent:               opts.OnEvent,
		logger:                logger,
		reconnectCh:           make(chan struct{}, 1),
		capabilities:          Capabilities{Features: map[Feature]bool{}},
		status: DaemonStatus{
			State:                 StateDisconnected,
			Connected:             false,
			GRPCAddr:              initialDisplayAddr,
			StreamBaseURLOverride: override,
			UpdatedAtUnixMS:       time.Now().UTC().UnixMilli(),
			Compatibility:         EvaluateCompatibility(false, "", Capabilities{}),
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
// Passing an empty grpcAddr preserves the current address or Auto-Discovery mode;
// use ReconnectMode with a non-nil pointer to explicitly switch to Auto-Discovery ("").
func (c *Client) Reconnect(grpcAddr, streamBaseURLOverride string) DaemonStatus {
	var addrPtr *string
	if trimmed := strings.TrimSpace(grpcAddr); trimmed != "" {
		addrPtr = &trimmed
	}
	return c.ReconnectMode(addrPtr, &streamBaseURLOverride)
}

// ReconnectMode optionally updates the configured gRPC address (nil preserves current
// mode/address; non-nil "" switches to Auto-Discovery; non-nil value pins that address)
// and optional stream base URL override, then triggers an immediate reconnect.
func (c *Client) ReconnectMode(grpcAddr, streamBaseURLOverride *string) DaemonStatus {
	c.mu.Lock()
	if grpcAddr != nil {
		nextAddr := canonicalizeEndpoint(*grpcAddr)
		if c.configuredAddr != nextAddr {
			c.lastAutoAddr = ""
		}
		c.configuredAddr = nextAddr
		if nextAddr != "" {
			c.status.GRPCAddr = nextAddr
		} else {
			c.status.GRPCAddr = config.DefaultDaemonGRPCAddr()
		}
	}
	if streamBaseURLOverride != nil {
		c.streamBaseURLOverride = strings.TrimRight(strings.TrimSpace(*streamBaseURLOverride), "/")
		c.status.StreamBaseURLOverride = c.streamBaseURLOverride
	}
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

// UpdateConfig updates the gRPC address (empty string enables Auto-Discovery) and
// optional stream base URL override, triggering a reconnect only when the gRPC
// address/mode actually changed.
func (c *Client) UpdateConfig(grpcAddr, streamBaseURLOverride string) {
	resolvedAddr := canonicalizeEndpoint(grpcAddr)
	resolvedOverride := strings.TrimRight(strings.TrimSpace(streamBaseURLOverride), "/")

	c.mu.Lock()
	addrChanged := c.configuredAddr != resolvedAddr
	c.configuredAddr = resolvedAddr
	if addrChanged {
		c.lastAutoAddr = ""
	}
	c.streamBaseURLOverride = resolvedOverride
	if resolvedAddr != "" {
		c.status.GRPCAddr = resolvedAddr
	} else if addrChanged {
		c.status.GRPCAddr = config.DefaultDaemonGRPCAddr()
	}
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

// TrustedStreamOrigins returns deduplicated normalized HTTP/HTTPS origins from
// StreamBaseURLOverride and (when connected or override is set) Status.StreamBaseURL.
func (c *Client) TrustedStreamOrigins() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	override := strings.TrimSpace(c.streamBaseURLOverride)
	connected := c.status.Connected
	discovered := strings.TrimSpace(c.status.StreamBaseURL)
	c.mu.RUnlock()

	var (
		out  []string
		seen = make(map[string]struct{}, 2)
	)
	add := func(raw string) {
		norm := normalizeStreamOrigin(raw)
		if norm == "" {
			return
		}
		if _, exists := seen[norm]; exists {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	if override != "" {
		add(override)
	}
	if (connected || override != "") && discovered != "" {
		add(discovered)
	}
	return out
}

// IsTrustedStreamURL reports whether rawURL is a loopback/file stream URL or matches
// one of the daemon's trusted stream origins (without importing library to avoid cycles).
func (c *Client) IsTrustedStreamURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "file":
		return true
	case "http", "https":
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "::1" || host == "localhost" || strings.HasPrefix(host, "127.") {
			return true
		}
		if u.Host == "" {
			return false
		}
		uHost := canonicalStreamOriginHost(scheme, u.Host)
		for _, origin := range c.TrustedStreamOrigins() {
			ou, oErr := url.Parse(origin)
			if oErr != nil || ou.Host == "" {
				continue
			}
			oScheme := strings.ToLower(ou.Scheme)
			if oScheme != scheme {
				continue
			}
			if strings.EqualFold(uHost, canonicalStreamOriginHost(oScheme, ou.Host)) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func normalizeStreamOrigin(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme + "://" + canonicalStreamOriginHost(scheme, u.Host)
}

func canonicalStreamOriginHost(scheme, hostPort string) string {
	h := strings.ToLower(strings.TrimSpace(hostPort))
	if scheme == "http" && strings.HasSuffix(h, ":80") {
		return strings.TrimSuffix(h, ":80")
	}
	if scheme == "https" && strings.HasSuffix(h, ":443") {
		return strings.TrimSuffix(h, ":443")
	}
	return h
}

// BuildStreamURL returns a playable HTTP Range URL for a SearchHit.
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
// GetNetworkPolicy returns the daemon's effective network policy, including the
// Core M39 address-family preference and status.
func (c *Client) GetNetworkPolicy(ctx context.Context) (*pbv1.GetNetworkPolicyResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.GetNetworkPolicy(ctx, &pbv1.GetNetworkPolicyRequest{})
}

// SetNetworkPolicy applies the live-changeable policy fields and persists a
// restart-only ip_preference change.
func (c *Client) SetNetworkPolicy(ctx context.Context, policy *pbv1.NetworkPolicy) (*pbv1.SetNetworkPolicyResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.SetNetworkPolicy(ctx, &pbv1.SetNetworkPolicyRequest{Policy: policy})
}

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

// ListShareMounts executes DaemonService.ListShareMounts (falling back to ListShares)
// for a group (or all groups if groupID is empty).
func (c *Client) ListShareMounts(ctx context.Context, groupID string) (*pbv1.ListSharesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	req := &pbv1.ListSharesRequest{GroupId: groupID}
	resp, err := svc.ListShareMounts(ctx, req)
	if err != nil && status.Code(err) == codes.Unimplemented {
		return svc.ListShares(ctx, req)
	}
	return resp, err
}

// ListStorageLeases executes DaemonService.ListStorageLeases for a group (lease_type = -1 for all).
func (c *Client) ListStorageLeases(ctx context.Context, groupID string) (*pbv1.ListPoolLeasesResponse, error) {
	return c.ListStorageLeasesByType(ctx, groupID, -1)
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
			st := c.Status()
			return nil, fmt.Errorf("%w (connected daemon version=%q at %s; rebuild/restart peerpolisd from latest main): %v",
				ErrExternalStreamsUnsupported, st.Version, st.GRPCAddr, err)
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
			st := c.Status()
			return nil, fmt.Errorf("%w (connected daemon version=%q at %s; rebuild/restart peerpolisd from latest main): %v",
				ErrExternalStreamsUnsupported, st.Version, st.GRPCAddr, err)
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
	lastLoggedErrKey := ""

	for {
		if loopCtx.Err() != nil {
			return
		}

		// Drain any pending reconnect signal before starting a fresh attempt.
		select {
		case <-c.reconnectCh:
		default:
		}

		sessionCtx, sessionCancel := context.WithCancel(loopCtx)
		c.mu.Lock()
		configuredAddr := c.configuredAddr
		lastAutoAddr := c.lastAutoAddr
		c.sessionCancel = sessionCancel
		c.mu.Unlock()

		isAuto := configuredAddr == ""
		candidates := c.resolveAttemptCandidates(configuredAddr, lastAutoAddr)
		displayAddr := configuredAddr
		if displayAddr == "" {
			if len(candidates) > 0 {
				displayAddr = candidates[0]
			} else {
				displayAddr = config.DefaultDaemonGRPCAddr()
			}
		}

		nextState := StateReconnecting
		if firstAttempt {
			nextState = StateConnecting
			firstAttempt = false
		}
		c.setDisconnectedStatus(nextState, displayAddr, "")

		connectedAddr, conn, svc, nodeStatus, pingResp, tried, attemptErr := c.tryConnectCandidates(sessionCtx, candidates, isAuto)
		if attemptErr != nil {
			c.mu.Lock()
			c.sessionCancel = nil
			c.mu.Unlock()
			sessionCancel()

			if loopCtx.Err() != nil {
				return
			}
			// If Reconnect() / UpdateConfig() cancelled sessionCtx, retry immediately with reset backoff.
			if sessionCtx.Err() != nil {
				backoff = c.initialBackoff
				lastLoggedErrKey = ""
				continue
			}

			errMsg := formatConnectError(isAuto, tried, attemptErr)
			errKey := displayAddr + "|" + strings.Join(tried, ",") + "|" + attemptErr.Error()
			if errKey != lastLoggedErrKey {
				lastLoggedErrKey = errKey
				mode := "explicit"
				if isAuto {
					mode = "auto"
				}
				c.logger.Warn("unable to connect to peerpolisd",
					"mode", mode,
					"tried", tried,
					"error", attemptErr,
				)
			}

			c.setDisconnectedStatus(StateReconnecting, displayAddr, errMsg)
			if !c.waitBackoff(loopCtx, backoff) {
				return
			}
			backoff = min(backoff*2, c.maxBackoff)
			continue
		}

		// Connected successfully.
		backoff = c.initialBackoff
		lastLoggedErrKey = ""
		if isAuto {
			c.mu.Lock()
			c.lastAutoAddr = connectedAddr
			c.mu.Unlock()
		}
		c.setConnectedStatus(conn, svc, connectedAddr, nodeStatus, pingResp)
		c.refreshRemoteControlStatus(sessionCtx, svc)
		snap := c.Status()
		mode := "explicit"
		if isAuto {
			mode = "auto"
		}
		c.logger.Info("connected to peerpolisd",
			"addr", connectedAddr,
			"mode", mode,
			"device", snap.DeviceName,
			"version", snap.Version,
			"stream_base_url", snap.StreamBaseURL,
		)

		playerDone := make(chan struct{})
		go func() {
			defer close(playerDone)
			if perr := c.remotePlayerLoop(sessionCtx, svc); perr != nil {
				c.logger.Warn("remote player stream ended", "error", perr)
			}
		}()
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
		select {
		case <-playerDone:
		case <-time.After(2 * time.Second):
			c.logger.Warn("remote player stream did not stop within 2s")
		}
		_ = conn.Close()

		if loopCtx.Err() != nil {
			return
		}

		if watchErr != nil && sessionCtx.Err() == nil {
			c.logger.Warn("lost connection to peerpolisd", "addr", connectedAddr, "error", watchErr)
			c.setDisconnectedStatus(StateReconnecting, connectedAddr, watchErr.Error())
			if !c.waitBackoff(loopCtx, backoff) {
				return
			}
			backoff = min(backoff*2, c.maxBackoff)
		}
	}
}

func (c *Client) resolveAttemptCandidates(configuredAddr, lastAutoAddr string) []string {
	if configuredAddr != "" {
		return []string{configuredAddr}
	}

	var (
		out  []string
		seen = make(map[string]struct{})
	)
	add := func(raw string) {
		canon := canonicalizeEndpoint(raw)
		if canon == "" {
			return
		}
		if _, exists := seen[canon]; exists {
			return
		}
		seen[canon] = struct{}{}
		out = append(out, canon)
	}

	if c.discoverer != nil {
		for _, cand := range c.discoverer() {
			add(cand)
		}
	}
	if lastAutoAddr != "" {
		add(lastAutoAddr)
	}
	if len(out) == 0 {
		add(config.DefaultDaemonGRPCAddr())
	}
	return out
}

func (c *Client) tryConnectCandidates(
	ctx context.Context,
	candidates []string,
	isAuto bool,
) (string, *grpc.ClientConn, pbv1.DaemonServiceClient, *pbv1.GetNodeStatusResponse, *pbv1.PingResponse, []string, error) {
	probeTimeout := c.dialCheckTimeout
	if isAuto && len(candidates) > 1 && probeTimeout > 1500*time.Millisecond {
		probeTimeout = 1500 * time.Millisecond
	}

	var (
		tried   []string
		lastErr error
	)
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return "", nil, nil, nil, nil, tried, ctx.Err()
		}

		// In multi-candidate auto mode, skip nonexistent Unix sockets without creating a gRPC channel.
		if isAuto && len(candidates) > 1 {
			if sockPath, isUnix := unixSocketPath(cand); isUnix {
				if _, statErr := os.Stat(sockPath); statErr != nil {
					lastErr = statErr
					continue
				}
			}
		}

		tried = append(tried, cand)
		conn, svc, nodeStatus, pingResp, err := c.dialAndCheck(ctx, cand, probeTimeout)
		if err == nil {
			return cand, conn, svc, nodeStatus, pingResp, tried, nil
		}
		lastErr = err
	}

	if lastErr == nil {
		lastErr = ErrNotConnected
	}
	if len(tried) == 0 {
		tried = candidates
	}
	return "", nil, nil, nil, nil, tried, lastErr
}

func (c *Client) dialAndCheck(
	ctx context.Context,
	rawAddr string,
	timeout time.Duration,
) (*grpc.ClientConn, pbv1.DaemonServiceClient, *pbv1.GetNodeStatusResponse, *pbv1.PingResponse, error) {
	target := normalizeGRPCTarget(rawAddr)
	dialOpts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(16<<20),
			grpc.MaxCallSendMsgSize(16<<20),
		),
	}
	if c.contextDialer != nil {
		dialOpts = append(dialOpts, grpc.WithContextDialer(c.contextDialer))
	}
	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("dial %s: %w", rawAddr, err)
	}

	svc := pbv1.NewDaemonServiceClient(conn)
	checkCtx, checkCancel := context.WithTimeout(ctx, timeout)
	nodeStatus, statusErr := svc.GetNodeStatus(checkCtx, &pbv1.GetNodeStatusRequest{})
	var pingResp *pbv1.PingResponse
	if statusErr != nil && status.Code(statusErr) == codes.Unimplemented {
		pingResp, statusErr = svc.Ping(checkCtx, &pbv1.PingRequest{})
	}
	checkCancel()

	if statusErr != nil {
		_ = conn.Close()
		return nil, nil, nil, nil, statusErr
	}
	return conn, svc, nodeStatus, pingResp, nil
}

func formatConnectError(isAuto bool, tried []string, lastErr error) string {
	if !isAuto || len(tried) <= 1 {
		return lastErr.Error()
	}
	return fmt.Sprintf("no reachable peerpolisd found (tried %s): %v", strings.Join(tried, ", "), lastErr)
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
		st.TrackerGroupMergeGuard = ns.GetTrackerGroupMergeGuard()
	} else if ping != nil {
		st.Version = ping.GetVersion()
		st.UptimeSeconds = ping.GetUptimeSeconds()
	}
	st.Compatibility = EvaluateCompatibility(true, st.Version, c.capabilities)
	c.status = st
	c.mu.Unlock()

	// Probe after releasing c.mu: probe RPCs re-enter Client methods that take RLock.
	c.probeCapabilities(context.Background(), svc, st.Version)
	c.emit("daemon.status", c.Status())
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
	c.status.TrackerGroupMergeGuard = ns.GetTrackerGroupMergeGuard()
	c.capabilities.DaemonVersion = c.status.Version
	c.status.Capabilities = c.capabilities
	c.status.CapabilityMessages = c.capabilities.Messages()
	c.status.Compatibility = EvaluateCompatibility(c.status.Connected, c.status.Version, c.capabilities)
	c.status.UpdatedAtUnixMS = time.Now().UTC().UnixMilli()
	c.mu.Unlock()
}

func (c *Client) setDisconnectedStatus(state, addr, lastErr string) {
	c.mu.Lock()
	c.capabilities = Capabilities{Features: map[Feature]bool{}}
	c.status = DaemonStatus{
		State:                 state,
		Connected:             false,
		GRPCAddr:              addr,
		StreamBaseURLOverride: c.streamBaseURLOverride,
		LastError:             lastErr,
		UpdatedAtUnixMS:       time.Now().UTC().UnixMilli(),
		Capabilities:          c.capabilities,
		CapabilityMessages:    c.capabilities.Messages(),
		Compatibility:         EvaluateCompatibility(false, "", c.capabilities),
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
