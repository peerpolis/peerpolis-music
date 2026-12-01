//go:build !android && !embedded_node

package embedded

import (
	"context"
	"log/slog"
)

// Supported reports whether this build includes the embeddable peerpolis/pkg/node runtime.
func Supported() bool {
	return false
}

// Controller is a zero-overhead desktop stub ensuring standard desktop builds never bundle
// anacrolix/torrent, go-libp2p, or a duplicate BitTorrent engine.
type Controller struct{}

// NewController returns a stub embedded-node controller.
func NewController(_ *slog.Logger) *Controller {
	return &Controller{}
}

// Start always returns ErrNotSupported in standard desktop builds.
func (c *Controller) Start(_ context.Context, _ Config) (Status, error) {
	return Status{
		Supported: false,
		Running:   false,
		LastError: ErrNotSupported.Error(),
	}, ErrNotSupported
}

// Stop is a safe no-op in standard desktop builds.
func (c *Controller) Stop(_ context.Context) error {
	return nil
}

// Status reports that embedded node mode is unsupported and not running.
func (c *Controller) Status() Status {
	return Status{
		Supported: false,
		Running:   false,
	}
}

// GRPCAddr returns an empty string in standard desktop builds.
func (c *Controller) GRPCAddr() string {
	return ""
}

// StreamBaseURL returns an empty string in standard desktop builds.
func (c *Controller) StreamBaseURL() string {
	return ""
}
