package daemon

import (
	"context"
	"errors"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// Core M42: cross-device library inventory transport.
//
// The daemon stores the inventory in the Tier 1 self-group event stream; these
// wrappers keep the error unwrapped so the caller can distinguish an older
// daemon (codes.Unimplemented) from a real failure.

// PublishLibraryInventoryState publishes this device's bounded inventory.
func (c *Client) PublishLibraryInventoryState(ctx context.Context, state *pbv1.LibraryInventoryStateV1) (*pbv1.PublishLibraryInventoryStateResponse, error) {
	if state == nil {
		return nil, errors.New("library inventory state is required")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.PublishLibraryInventoryState(ctx, &pbv1.PublishLibraryInventoryStateRequest{State: state})
}

// GetLibraryInventoryState returns the latest inventory per device.
func (c *Client) GetLibraryInventoryState(ctx context.Context, maxAgeDays uint32) (*pbv1.GetLibraryInventoryStateResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.GetLibraryInventoryState(ctx, &pbv1.GetLibraryInventoryStateRequest{MaxAgeDays: maxAgeDays})
}
