//go:build android || embedded_node

package embedded

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	ppnode "github.com/peerpolis/peerpolis/pkg/node"
)

// Supported reports whether this build includes the embeddable peerpolis/pkg/node runtime.
func Supported() bool {
	return true
}

// Controller manages the lifecycle of an in-process peerpolis/pkg/node instance
// for Android and embedded_node builds.
type Controller struct {
	mu     sync.RWMutex
	logger *slog.Logger
	node   *ppnode.Node
	status Status
}

// NewController constructs a new embedded peerpolis/pkg/node controller.
func NewController(logger *slog.Logger) *Controller {
	if logger == nil {
		logger = slog.Default()
	}
	return &Controller{
		logger: logger,
		status: Status{
			Supported: true,
			Running:   false,
		},
	}
}

// Start initializes and launches the embedded peerpolis/pkg/node on loopback endpoints.
// Calling Start while already running returns the active Status without restarting.
func (c *Controller) Start(ctx context.Context, cfg Config) (Status, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.Lock()
	if c.node != nil {
		snap := c.cloneStatusLocked()
		c.mu.Unlock()
		return snap, nil
	}
	logger := cfg.Logger
	if logger == nil {
		logger = c.logger
	}
	c.mu.Unlock()

	grpcAddr := strings.TrimSpace(cfg.GRPCAddr)
	if grpcAddr == "" {
		grpcAddr = "127.0.0.1:0"
	}
	httpStreamAddr := strings.TrimSpace(cfg.HTTPStreamAddr)
	if httpStreamAddr == "" {
		httpStreamAddr = "127.0.0.1:0"
	}

	nodeCfg := ppnode.Config{
		DataDir:                strings.TrimSpace(cfg.DataDir),
		GRPCAddr:               grpcAddr,
		HTTPStreamAddr:         httpStreamAddr,
		P2PAddrs:               append([]string(nil), cfg.P2PAddrs...),
		PrivateDirectAddr:      strings.TrimSpace(cfg.PrivateDirectAddr),
		PublicListenAddr:       strings.TrimSpace(cfg.PublicListenAddr),
		DeviceName:             strings.TrimSpace(cfg.DeviceName),
		Passphrase:             cfg.Passphrase,
		DisableMDNS:            cfg.DisableNetwork,
		DisableDHT:             cfg.DisableNetwork,
		DisableNAT:             cfg.DisableNetwork,
		DisablePublicBTNetwork: cfg.DisableNetwork,
		Logger:                 logger,
	}
	if cfg.DisableNetwork {
		if len(nodeCfg.P2PAddrs) == 0 {
			nodeCfg.P2PAddrs = []string{"/ip4/127.0.0.1/tcp/0"}
		}
		if nodeCfg.PrivateDirectAddr == "" {
			nodeCfg.PrivateDirectAddr = "127.0.0.1:0"
		}
		if nodeCfg.PublicListenAddr == "" {
			nodeCfg.PublicListenAddr = "127.0.0.1:0"
		}
	}

	n, err := ppnode.New(ctx, nodeCfg)
	if err != nil {
		c.setLastError(err.Error())
		return c.Status(), fmt.Errorf("create embedded peerpolis node: %w", err)
	}

	// Pass context.Background() to n.Start so the node lifecycle is governed strictly by
	// Controller.Stop(ctx) rather than an individual RPC call's short-lived context.
	if err := n.Start(context.Background()); err != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = n.Stop(stopCtx)
		cancel()
		c.setLastError(err.Error())
		return c.Status(), fmt.Errorf("start embedded peerpolis node: %w", err)
	}

	c.mu.Lock()
	if c.node != nil {
		// Another concurrent Start won the race; tear down our duplicate node cleanly.
		snap := c.cloneStatusLocked()
		c.mu.Unlock()
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = n.Stop(stopCtx)
		cancel()
		return snap, nil
	}
	c.node = n
	c.status = Status{
		Supported:     true,
		Running:       true,
		DataDir:       nodeCfg.DataDir,
		GRPCAddr:      n.GRPCAddr(),
		StreamBaseURL: n.StreamBaseURL(),
		UserID:        n.UserID(),
		PeerID:        n.PeerID(),
		P2PAddrs:      append([]string(nil), n.P2PAddrs()...),
		LastError:     "",
	}
	snap := c.cloneStatusLocked()
	c.mu.Unlock()

	return snap, nil
}

// Stop gracefully shuts down the embedded node, draining subsystems and checkpointing SQLite.
// Stop is idempotent and safe to call multiple times.
func (c *Controller) Stop(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}

	c.mu.Lock()
	n := c.node
	c.node = nil
	c.status.Running = false
	c.status.GRPCAddr = ""
	c.status.StreamBaseURL = ""
	c.status.P2PAddrs = nil
	c.mu.Unlock()

	if n == nil {
		return nil
	}

	if err := n.Stop(ctx); err != nil {
		c.setLastError(err.Error())
		return fmt.Errorf("stop embedded peerpolis node: %w", err)
	}
	return nil
}

// Status returns a thread-safe snapshot of the embedded node status.
func (c *Controller) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cloneStatusLocked()
}

// GRPCAddr returns the active embedded node's loopback gRPC address, or empty if stopped.
func (c *Controller) GRPCAddr() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.status.Running {
		return ""
	}
	return c.status.GRPCAddr
}

// StreamBaseURL returns the active embedded node's loopback HTTP Range streaming proxy URL.
func (c *Controller) StreamBaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.status.Running {
		return ""
	}
	return c.status.StreamBaseURL
}

func (c *Controller) setLastError(msg string) {
	c.mu.Lock()
	c.status.LastError = msg
	c.mu.Unlock()
}

func (c *Controller) cloneStatusLocked() Status {
	st := c.status
	if len(c.status.P2PAddrs) > 0 {
		st.P2PAddrs = append([]string(nil), c.status.P2PAddrs...)
	}
	return st
}
