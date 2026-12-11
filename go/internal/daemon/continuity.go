package daemon

import (
	"context"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 71: thin wrappers over the Core M37.1 continuity RPCs.
//
// The daemon owns device identity and the 60 s throttle; these wrappers only
// carry the bounded state and translate a missing RPC into the shared
// FeatureUnsupportedError so the command layer can render the capability gate
// instead of an empty device list.

func continuityUnsupported(client *Client) error {
	st := client.Status()
	return &FeatureUnsupportedError{
		Feature:       FeatureContinuity,
		DaemonVersion: st.Version,
		DaemonAddr:    st.GRPCAddr,
	}
}

// PublishContinuity publishes this device's bounded continuity state. The
// daemon overwrites device_id/device_name/updated_at_ms/revision, so callers
// must never rely on the values they sent.
func (c *Client) PublishContinuity(ctx context.Context, state *pbv1.ContinuityStateV1) (*pbv1.PublishContinuityStateResponse, error) {
	if c == nil {
		return nil, ErrNotConnected
	}
	if !c.SupportsContinuity() {
		return nil, continuityUnsupported(c)
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.PublishContinuityState(ctx, &pbv1.PublishContinuityStateRequest{State: state})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, continuityUnsupported(c)
		}
		return nil, err
	}
	return resp, nil
}

// GetContinuity returns the latest state per device, newest first. maxAgeDays
// is clamped by the daemon (30-day default, 365-day maximum); pass 0 for the
// default. Revoked devices are omitted by the daemon.
func (c *Client) GetContinuity(ctx context.Context, maxAgeDays uint32) ([]*pbv1.ContinuityStateV1, error) {
	if c == nil {
		return nil, ErrNotConnected
	}
	if !c.SupportsContinuity() {
		return nil, continuityUnsupported(c)
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetContinuityState(ctx, &pbv1.GetContinuityStateRequest{MaxAgeDays: maxAgeDays})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, continuityUnsupported(c)
		}
		return nil, err
	}
	return resp.GetStates(), nil
}
