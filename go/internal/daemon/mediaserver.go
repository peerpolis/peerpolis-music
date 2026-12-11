package daemon

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// ErrMediaServerUnsupported reports that the connected daemon predates Core M34
// and therefore cannot answer GetMediaServerInfo. UI M66 uses it to render the
// "requires peerpolisd 0.53.0 or newer" capability copy instead of a generic
// transport error.
var ErrMediaServerUnsupported = errors.New("daemon does not expose the media server status")

// GetMediaServerInfo returns the Core M34 opt-in media-server status.
func (c *Client) GetMediaServerInfo(ctx context.Context) (*pbv1.GetMediaServerInfoResponse, error) {
	if c == nil {
		return nil, errors.New("daemon client is not initialized")
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetMediaServerInfo(ctx, &pbv1.GetMediaServerInfoRequest{})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, ErrMediaServerUnsupported
		}
		return nil, err
	}
	if resp == nil || resp.GetStatus() == nil {
		return nil, errors.New("daemon returned an empty media server status")
	}
	return resp, nil
}
