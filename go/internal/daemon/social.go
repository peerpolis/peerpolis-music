package daemon

import (
	"context"
	"errors"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// CreateGroup executes DaemonService.CreateGroup.
func (c *Client) CreateGroup(ctx context.Context, req *pbv1.CreateGroupRequest) (*pbv1.CreateGroupResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.CreateGroupRequest{}
	}
	return svc.CreateGroup(ctx, req)
}

// GetGroup executes DaemonService.GetGroup.
func (c *Client) GetGroup(ctx context.Context, groupID string) (*pbv1.GetGroupResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	return svc.GetGroup(ctx, &pbv1.GetGroupRequest{GroupId: id})
}

// CreateInvite executes DaemonService.CreateInvite.
func (c *Client) CreateInvite(ctx context.Context, groupID string, ttlSeconds int64) (*pbv1.CreateInviteResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	return svc.CreateInvite(ctx, &pbv1.CreateInviteRequest{
		GroupId:    id,
		TtlSeconds: ttlSeconds,
	})
}

// JoinGroup executes DaemonService.JoinGroup.
func (c *Client) JoinGroup(ctx context.Context, req *pbv1.JoinGroupRequest) (*pbv1.JoinGroupResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		req = &pbv1.JoinGroupRequest{}
	}
	return svc.JoinGroup(ctx, req)
}

// ListGroupMembers executes DaemonService.ListGroupMembers.
func (c *Client) ListGroupMembers(ctx context.Context, groupID string) ([]*pbv1.GroupMemberInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	resp, err := svc.ListGroupMembers(ctx, &pbv1.ListGroupMembersRequest{GroupId: id})
	if err != nil {
		return nil, err
	}
	return resp.GetMembers(), nil
}

// RotateGroupKey executes DaemonService.RotateGroupKey.
func (c *Client) RotateGroupKey(ctx context.Context, groupID, revokedUserID string) (*pbv1.RotateGroupKeyResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	return svc.RotateGroupKey(ctx, &pbv1.RotateGroupKeyRequest{
		GroupId:       id,
		RevokedUserId: strings.TrimSpace(revokedUserID),
	})
}

// UpdateGroupPoolCap executes DaemonService.UpdateGroupPoolCap, falling back to SetGroupPoolCap
// if connected to an older daemon revision.
func (c *Client) UpdateGroupPoolCap(ctx context.Context, groupID string, capBytes uint64) (*pbv1.SetGroupPoolCapResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	req := &pbv1.SetGroupPoolCapRequest{
		GroupId:           id,
		LocalPoolCapBytes: capBytes,
	}
	resp, err := svc.UpdateGroupPoolCap(ctx, req)
	if err != nil && status.Code(err) == codes.Unimplemented {
		return svc.SetGroupPoolCap(ctx, req)
	}
	return resp, err
}

// AddShareMount executes DaemonService.AddShareMount, falling back to AddShare if needed.
func (c *Client) AddShareMount(ctx context.Context, req *pbv1.AddShareRequest) (*pbv1.AddShareResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("add share request must not be nil")
	}
	resp, err := svc.AddShareMount(ctx, req)
	if err != nil && status.Code(err) == codes.Unimplemented {
		return svc.AddShare(ctx, req)
	}
	return resp, err
}

// RemoveShareMount executes DaemonService.RemoveShareMount.
func (c *Client) RemoveShareMount(ctx context.Context, req *pbv1.RemoveShareMountRequest) (*pbv1.RemoveShareMountResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("remove share request must not be nil")
	}
	return svc.RemoveShareMount(ctx, req)
}

// DownloadContent executes DaemonService.DownloadContent.
func (c *Client) DownloadContent(ctx context.Context, req *pbv1.DownloadContentRequest) (*pbv1.DownloadContentResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("download content request must not be nil")
	}
	return svc.DownloadContent(ctx, req)
}

// GetContractStatus executes DaemonService.GetContractStatus.
func (c *Client) GetContractStatus(ctx context.Context, groupID string) (*pbv1.GetContractStatusResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	return svc.GetContractStatus(ctx, &pbv1.GetContractStatusRequest{GroupId: id})
}

// ListStorageLeasesByType executes DaemonService.ListStorageLeases (falling back to ListPoolLeases)
// filtered by groupID and leaseType (-1 for all types).
func (c *Client) ListStorageLeasesByType(ctx context.Context, groupID string, leaseType int32) (*pbv1.ListPoolLeasesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	req := &pbv1.ListPoolLeasesRequest{
		GroupId:   strings.TrimSpace(groupID),
		LeaseType: leaseType,
	}
	resp, err := svc.ListStorageLeases(ctx, req)
	if err != nil && status.Code(err) == codes.Unimplemented {
		return svc.ListPoolLeases(ctx, req)
	}
	return resp, err
}

// GetPeerAccounting executes DaemonService.GetPeerAccounting.
func (c *Client) GetPeerAccounting(ctx context.Context, groupID, userID string) ([]*pbv1.PeerAccountingInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(groupID)
	if id == "" {
		return nil, errors.New("group_id must not be empty")
	}
	resp, err := svc.GetPeerAccounting(ctx, &pbv1.GetPeerAccountingRequest{
		GroupId: id,
		UserId:  strings.TrimSpace(userID),
	})
	if err != nil {
		return nil, err
	}
	return resp.GetRecords(), nil
}

// CreateChannel executes DaemonService.CreateChannel.
func (c *Client) CreateChannel(ctx context.Context, req *pbv1.CreateChannelRequest) (*pbv1.CreateChannelResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("create channel request must not be nil")
	}
	return svc.CreateChannel(ctx, req)
}

// ListChannels executes DaemonService.ListChannels (empty groupID returns channels across all joined groups).
func (c *Client) ListChannels(ctx context.Context, groupID string) ([]*pbv1.ChannelInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListChannels(ctx, &pbv1.ListChannelsRequest{GroupId: strings.TrimSpace(groupID)})
	if err != nil {
		return nil, err
	}
	return resp.GetChannels(), nil
}

// PublishChannelRelease executes DaemonService.PublishChannelRelease.
func (c *Client) PublishChannelRelease(ctx context.Context, req *pbv1.PublishChannelReleaseRequest) (*pbv1.PublishChannelReleaseResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("publish channel release request must not be nil")
	}
	return svc.PublishChannelRelease(ctx, req)
}

// ListChannelReleases executes DaemonService.ListChannelReleases.
func (c *Client) ListChannelReleases(ctx context.Context, channelID string, limit uint32) ([]*pbv1.ChannelReleaseInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(channelID)
	if id == "" {
		return nil, errors.New("channel_id must not be empty")
	}
	resp, err := svc.ListChannelReleases(ctx, &pbv1.ListChannelReleasesRequest{
		ChannelId: id,
		Limit:     limit,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetReleases(), nil
}

// SetChannelSubscription executes DaemonService.SetChannelSubscription.
func (c *Client) SetChannelSubscription(ctx context.Context, channelID string, subscribed, autoSeed bool) (*pbv1.SetChannelSubscriptionResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(channelID)
	if id == "" {
		return nil, errors.New("channel_id must not be empty")
	}
	return svc.SetChannelSubscription(ctx, &pbv1.SetChannelSubscriptionRequest{
		ChannelId:  id,
		Subscribed: subscribed,
		AutoSeed:   autoSeed,
	})
}
