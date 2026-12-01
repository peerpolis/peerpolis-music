package embedded

import (
	"errors"
	"log/slog"
)

// ErrNotSupported is returned when embedded peerpolis/pkg/node support is not compiled
// into the current binary (standard desktop builds without -tags embedded_node or android).
var ErrNotSupported = errors.New("embedded peerpolis node is not enabled in this build")

// Config configures the lifecycle of an in-process peerpolis/pkg/node instance.
type Config struct {
	// DataDir is the directory for embedded node SQLite DB, keys, manifests, and caches.
	DataDir string

	// GRPCAddr overrides the loopback gRPC address (defaults to "127.0.0.1:0").
	GRPCAddr string

	// HTTPStreamAddr overrides the loopback HTTP Range streaming proxy address (defaults to "127.0.0.1:0").
	HTTPStreamAddr string

	// P2PAddrs optionally overrides libp2p listen multiaddrs.
	P2PAddrs []string

	// PrivateDirectAddr optionally overrides the direct SwarmAuthToken TCP listener address.
	PrivateDirectAddr string

	// PublicListenAddr optionally overrides the public BitTorrent client listen address.
	PublicListenAddr string

	// DeviceName sets the name embedded in generated DeviceCertificates.
	DeviceName string

	// Passphrase unlocks/encrypts user.key.enc inside DataDir.
	Passphrase string

	// DisableNetwork disables external mDNS/DHT/NAT/public BitTorrent discovery and pins
	// all listeners to loopback ephemeral ports (for offline/hermetic testing).
	DisableNetwork bool

	// Logger overrides the structured logger used by the embedded node.
	Logger *slog.Logger
}

// Status is the JSON-serializable runtime snapshot of the embedded node controller.
type Status struct {
	Supported     bool     `json:"supported"`
	Running       bool     `json:"running"`
	DataDir       string   `json:"data_dir,omitempty"`
	GRPCAddr      string   `json:"grpc_addr,omitempty"`
	StreamBaseURL string   `json:"http_stream_base_url,omitempty"`
	UserID        string   `json:"user_id,omitempty"`
	PeerID        string   `json:"peer_id,omitempty"`
	P2PAddrs      []string `json:"p2p_addrs,omitempty"`
	LastError     string   `json:"last_error,omitempty"`
}
