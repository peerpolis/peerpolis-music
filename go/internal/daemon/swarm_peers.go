package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// ListSwarmPeers reads Core M32 per-swarm peer detail. Older daemons return
// codes.Unimplemented, which callers must map to the stable "unsupported" code.
func (c *Client) ListSwarmPeers(ctx context.Context, req *pbv1.ListSwarmPeersRequest) (*pbv1.ListSwarmPeersResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ListSwarmPeersRequest{}
	}
	return svc.ListSwarmPeers(ctx, req)
}
