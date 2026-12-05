package daemon

import (
	"context"
	"errors"
	"strings"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Core M18 Debrid source-peer transport wrappers. The client owns consent,
// validation, link minting and status polling; this file is intentionally a
// thin typed facade over the five local RPCs and performs no business logic.
//
// The daemon never sees a provider key, URL or account datum: the owner-side
// fill worker mints the link in this process and hands it to the loopback
// OpenDebridPublicStream RPC (daemon/debrid.go).

func unsupportedDebridSourceError(c *Client) error {
	st := c.Status()
	return &FeatureUnsupportedError{
		Feature:       FeatureDebridSource,
		DaemonVersion: st.Version,
		DaemonAddr:    st.GRPCAddr,
	}
}

// WatchDebridSourceFills opens the owner-side fill event stream.
func (c *Client) WatchDebridSourceFills(ctx context.Context, req *pbv1.WatchDebridSourceFillsRequest) (grpc.ServerStreamingClient[pbv1.DebridSourceFillEvent], error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.WatchDebridSourceFillsRequest{}
	}
	stream, err := svc.WatchDebridSourceFills(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	return stream, nil
}

// ReportDebridSourceFill reports an owner-side decline/failure with a category.
// Success is never reported through this RPC; the daemon infers it from the
// observed OpenDebridPublicStream transfer linked by (info_hash, file_index).
func (c *Client) ReportDebridSourceFill(ctx context.Context, req *pbv1.ReportDebridSourceFillRequest) (*pbv1.ReportDebridSourceFillResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ReportDebridSourceFillRequest{}
	}
	if strings.TrimSpace(req.GetRequestId()) == "" {
		return nil, errors.New("debrid source fill: request_id is required")
	}
	resp, err := svc.ReportDebridSourceFill(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return &pbv1.ReportDebridSourceFillResponse{}, nil
	}
	return resp, nil
}

// RequestDebridSource asks a known source peer to materialise one file.
func (c *Client) RequestDebridSource(ctx context.Context, req *pbv1.RequestDebridSourceRequest) (*pbv1.RequestDebridSourceResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.RequestDebridSourceRequest{}
	}
	resp, err := svc.RequestDebridSource(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil || strings.TrimSpace(resp.GetRequestId()) == "" {
		return nil, errors.New("peerpolisd returned an empty debrid source request id")
	}
	return resp, nil
}

// GetDebridSourceStatus returns the latest requester-side state for a request.
func (c *Client) GetDebridSourceStatus(ctx context.Context, req *pbv1.GetDebridSourceStatusRequest) (*pbv1.GetDebridSourceStatusResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.GetDebridSourceStatusRequest{}
	}
	if strings.TrimSpace(req.GetRequestId()) == "" {
		return nil, errors.New("debrid source status: request_id is required")
	}
	resp, err := svc.GetDebridSourceStatus(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source status")
	}
	return resp, nil
}

// GetDebridSourceInfo returns owner-role counters and policy. It succeeds on a
// Core M18 daemon even when the role is disabled (enabled=false).
func (c *Client) GetDebridSourceInfo(ctx context.Context) (*pbv1.GetDebridSourceInfoResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetDebridSourceInfo(ctx, &pbv1.GetDebridSourceInfoRequest{})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source info")
	}
	return resp, nil
}

// CancelDebridSource cancels the local requester request for an id. The
// response is built from the daemon's post-transition state and never claims a
// stop that did not happen.
func (c *Client) CancelDebridSource(ctx context.Context, req *pbv1.CancelDebridSourceRequest) (*pbv1.CancelDebridSourceResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.CancelDebridSourceRequest{}
	}
	if strings.TrimSpace(req.GetRequestId()) == "" {
		return nil, errors.New("debrid source cancel: request_id is required")
	}
	resp, err := svc.CancelDebridSource(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source cancel response")
	}
	return resp, nil
}

// ListDebridSourceRequests returns the persisted requester requests and/or
// owner fills. An older daemon returns FeatureUnsupportedError on Unimplemented.
func (c *Client) ListDebridSourceRequests(ctx context.Context, req *pbv1.ListDebridSourceRequestsRequest) (*pbv1.ListDebridSourceRequestsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ListDebridSourceRequestsRequest{}
	}
	resp, err := svc.ListDebridSourceRequests(ctx, req)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source request list")
	}
	return resp, nil
}

// SupportsDebridSource reports whether the connected daemon exposes the M18
// Debrid source-peer RPCs (probe-cached; no I/O).
func (c *Client) SupportsDebridSource() bool {
	return c.SupportsFeature(context.Background(), FeatureDebridSource)
}

// GetDebridSourceConfig returns the daemon's RUNNING [source] configuration.
func (c *Client) GetDebridSourceConfig(ctx context.Context) (*pbv1.GetDebridSourceConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetDebridSourceConfig(ctx, &pbv1.GetDebridSourceConfigRequest{})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source config")
	}
	return resp, nil
}

// SetDebridSourceConfig validates and writes the [source] table; the daemon
// reports restart_required because the role reads its policy at start.
func (c *Client) SetDebridSourceConfig(ctx context.Context, cfg *pbv1.DebridSourceConfig) (*pbv1.SetDebridSourceConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("debrid source config is required")
	}
	resp, err := svc.SetDebridSourceConfig(ctx, &pbv1.SetDebridSourceConfigRequest{Config: cfg})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty debrid source config update")
	}
	return resp, nil
}

// GetDebridSourceDiscoveryConfig returns the live signed-discovery preferences.
func (c *Client) GetDebridSourceDiscoveryConfig(ctx context.Context) (*pbv1.GetDebridSourceDiscoveryConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetDebridSourceDiscoveryConfig(ctx, &pbv1.GetDebridSourceDiscoveryConfigRequest{})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty discovery config")
	}
	return resp, nil
}

// SetDebridSourceDiscoveryConfig applies discovery preferences live.
func (c *Client) SetDebridSourceDiscoveryConfig(ctx context.Context, discoverGlobal, advertiseGlobal bool, discoveryGroups, advertiseGroups []string) (*pbv1.SetDebridSourceDiscoveryConfigResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SetDebridSourceDiscoveryConfig(ctx, &pbv1.SetDebridSourceDiscoveryConfigRequest{
		DiscoverGlobal:  discoverGlobal,
		AdvertiseGlobal: advertiseGlobal,
		DiscoveryGroups: append([]string(nil), discoveryGroups...),
		AdvertiseGroups: append([]string(nil), advertiseGroups...),
	})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("peerpolisd returned an empty discovery config update")
	}
	return resp, nil
}

// ListDiscoveredSourcePeers returns verified, unexpired signed advertisements.
func (c *Client) ListDiscoveredSourcePeers(ctx context.Context, includeGrants bool) (*pbv1.ListDiscoveredSourcePeersResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListDiscoveredSourcePeers(ctx, &pbv1.ListDiscoveredSourcePeersRequest{IncludeGrants: includeGrants})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil {
		return &pbv1.ListDiscoveredSourcePeersResponse{}, nil
	}
	return resp, nil
}

// CreateSourcePeerGrant signs an out-of-band discovery grant.
func (c *Client) CreateSourcePeerGrant(ctx context.Context, ttl time.Duration) (*pbv1.CreateSourcePeerGrantResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.CreateSourcePeerGrant(ctx, &pbv1.CreateSourcePeerGrantRequest{TtlSeconds: uint64(ttl / time.Second)})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil || strings.TrimSpace(resp.GetGrant()) == "" {
		return nil, errors.New("peerpolisd returned an empty source peer grant")
	}
	return resp, nil
}

// ImportSourcePeerGrant verifies an out-of-band grant.
func (c *Client) ImportSourcePeerGrant(ctx context.Context, grant string) (*pbv1.ImportSourcePeerGrantResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(grant) == "" {
		return nil, errors.New("source peer grant is required")
	}
	resp, err := svc.ImportSourcePeerGrant(ctx, &pbv1.ImportSourcePeerGrantRequest{Grant: strings.TrimSpace(grant)})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, unsupportedDebridSourceError(c)
		}
		return nil, err
	}
	if resp == nil || resp.GetPeer() == nil {
		return nil, errors.New("peerpolisd returned an empty imported grant")
	}
	return resp, nil
}
