package daemon

import (
	"context"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// AddGlobalShareMount registers a global shared folder.
func (c *Client) AddGlobalShareMount(ctx context.Context, req *pbv1.AddGlobalShareMountRequest) (*pbv1.AddGlobalShareMountResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.AddGlobalShareMountRequest{}
	}
	resp, err := svc.AddGlobalShareMount(ctx, req)
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureGlobalShares)
	}
	return resp, nil
}

// ListGlobalShareMounts returns global shares and their per-group materialization states.
func (c *Client) ListGlobalShareMounts(ctx context.Context, req *pbv1.ListGlobalShareMountsRequest) (*pbv1.ListGlobalShareMountsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.ListGlobalShareMountsRequest{}
	}
	resp, err := svc.ListGlobalShareMounts(ctx, req)
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureGlobalShares)
	}
	return resp, nil
}

// RemoveGlobalShareMount removes a global share and optionally revokes its manifests.
func (c *Client) RemoveGlobalShareMount(ctx context.Context, req *pbv1.RemoveGlobalShareMountRequest) (*pbv1.RemoveGlobalShareMountResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.RemoveGlobalShareMountRequest{}
	}
	resp, err := svc.RemoveGlobalShareMount(ctx, req)
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureGlobalShares)
	}
	return resp, nil
}

// SetGroupShareOverride applies ENABLE/DISABLE/CLEAR for one group.
func (c *Client) SetGroupShareOverride(ctx context.Context, req *pbv1.SetGroupShareOverrideRequest) (*pbv1.SetGroupShareOverrideResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.SetGroupShareOverrideRequest{}
	}
	resp, err := svc.SetGroupShareOverride(ctx, req)
	if err != nil {
		return nil, c.mapCapabilityError(err, FeatureGlobalShares)
	}
	return resp, nil
}

func (c *Client) mapCapabilityError(err error, feature Feature) error {
	if err == nil {
		return nil
	}
	if status.Code(err) == codes.Unimplemented {
		st := c.Status()
		return &FeatureUnsupportedError{Feature: feature, DaemonVersion: st.Version, DaemonAddr: st.GRPCAddr}
	}
	return err
}

// FormatShareMountOrigin strips the protobuf prefix.
func FormatShareMountOrigin(o pbv1.ShareMountOrigin) string {
	return strings.TrimPrefix(o.String(), "SHARE_MOUNT_ORIGIN_")
}

// FormatGlobalShareState strips the protobuf prefix.
func FormatGlobalShareState(s pbv1.GlobalShareMaterializationState) string {
	return strings.TrimPrefix(s.String(), "GLOBAL_SHARE_MATERIALIZATION_STATE_")
}

// FormatGlobalShareExclusionReason strips the protobuf prefix.
func FormatGlobalShareExclusionReason(r pbv1.GlobalShareExclusionReason) string {
	return strings.TrimPrefix(r.String(), "GLOBAL_SHARE_EXCLUSION_REASON_")
}

// FormatStoragePathKind strips the protobuf prefix.
func FormatStoragePathKind(k pbv1.StoragePathKind) string {
	return strings.TrimPrefix(k.String(), "STORAGE_PATH_KIND_")
}
