package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// GetStorageConfig reports daemon storage roots, usage and ownership.
func (c *Client) GetStorageConfig(ctx context.Context) (*pbv1.GetStorageConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetStorageConfig(ctx, &pbv1.GetStorageConfigRequest{})
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureStorageConfig)
	}
	return resp, nil
}

// SetStorageConfig validates and optionally persists new pool/cache roots.
func (c *Client) SetStorageConfig(ctx context.Context, req *pbv1.SetStorageConfigRequest) (*pbv1.SetStorageConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.SetStorageConfigRequest{}
	}
	resp, err := svc.SetStorageConfig(ctx, req)
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureStorageConfig)
	}
	return resp, nil
}
