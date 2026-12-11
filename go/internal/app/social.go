package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ==========================================
// JSON Request / Response DTOs (UI Milestone 4)
// ==========================================

type GroupSummaryDTO struct {
	GroupID                string   `json:"group_id"`
	Name                   string   `json:"name"`
	Tier                   string   `json:"tier"`
	TierLabel              string   `json:"tier_label"`
	KeyEpoch               uint64   `json:"key_epoch"`
	LocalPoolCapBytes      uint64   `json:"local_pool_cap_bytes"`
	MemberCount            uint32   `json:"member_count"`
	EventCount             uint32   `json:"event_count"`
	ActivePeerCount        uint32   `json:"active_peer_count"`
	CreatedAt              int64    `json:"created_at"`
	AllowPublicSwarmBridge bool     `json:"allow_public_swarm_bridge"`
	DefaultSwarmVisibility string   `json:"default_swarm_visibility"`
	AllowedVisibilities    []string `json:"allowed_visibilities"`
	VisibilityLocked       bool     `json:"visibility_locked_isolated"`
	VisibilityLockReason   string   `json:"visibility_lock_reason,omitempty"`
}

type GroupContractDTO struct {
	ContractID                  string  `json:"contract_id"`
	GroupID                     string  `json:"group_id"`
	Version                     uint64  `json:"version"`
	EffectiveAt                 int64   `json:"effective_at"`
	MinPoolStorageBytes         uint64  `json:"min_pool_storage_bytes"`
	AllowProactivePush          bool    `json:"allow_proactive_push"`
	ProactiveSeedTarget         uint32  `json:"proactive_seed_target"`
	MaxProactivePushBytes       uint64  `json:"max_proactive_push_bytes"`
	TargetRedundancyFactor      uint32  `json:"target_redundancy_factor"`
	RedundancyWindowHours       uint32  `json:"redundancy_window_hours"`
	RatioPolicy                 string  `json:"ratio_policy"`
	MinRatioRequired            float32 `json:"min_ratio_required"`
	PoolStorageCreditWeight     float32 `json:"pool_storage_credit_weight"`
	DefaultRetentionSeconds     uint64  `json:"default_retention_seconds"`
	MaxPooledReleasesPerChannel uint32  `json:"max_pooled_releases_per_channel"`
	EvictionPolicy              string  `json:"eviction_policy"`
	EnableStorageAudits         bool    `json:"enable_storage_audits"`
	AuditIntervalSeconds        uint32  `json:"audit_interval_seconds"`
	MaxMissedAudits             uint32  `json:"max_missed_audits"`
	AllowPublicSwarmBridge      bool    `json:"allow_public_swarm_bridge"`
	DefaultSwarmVisibility      string  `json:"default_swarm_visibility"`
}

type GroupMemberDTO struct {
	UserID           string `json:"user_id"`
	UserPubKeyHex    string `json:"user_pub_key_hex,omitempty"`
	DisplayName      string `json:"display_name"`
	Role             string `json:"role"`
	ContractAccepted bool   `json:"contract_accepted"`
	JoinedAt         int64  `json:"joined_at"`
	Online           bool   `json:"online"`
}

type PeerAccountingDTO struct {
	GroupID         string  `json:"group_id"`
	UserID          string  `json:"user_id"`
	BytesUploaded   uint64  `json:"bytes_uploaded"`
	BytesDownloaded uint64  `json:"bytes_downloaded"`
	GBHoursSeeded   float64 `json:"gb_hours_seeded"`
	MissedAudits    uint32  `json:"missed_audits"`
	CreditRevoked   bool    `json:"credit_revoked"`
	EffectiveRatio  float64 `json:"effective_ratio"`
	DownloadAllowed bool    `json:"download_allowed"`
	UpdatedAt       int64   `json:"updated_at"`
}

type StorageLeaseDTO struct {
	LeaseID        string `json:"lease_id"`
	GroupID        string `json:"group_id"`
	InfoHashV2Hex  string `json:"info_hash_v2_hex"`
	PiecesRootHex  string `json:"pieces_root_hex"`
	LeaseType      uint32 `json:"lease_type"`
	LeaseTypeLabel string `json:"lease_type_label"`
	SizeBytes      uint64 `json:"size_bytes"`
	LocalDiskPath  string `json:"local_disk_path"`
	CreatedAt      int64  `json:"created_at"`
	ExpiresAt      int64  `json:"expires_at"`
	LastServedAt   int64  `json:"last_served_at"`
	ChannelID      string `json:"channel_id,omitempty"`
	ServeCount     uint64 `json:"serve_count"`
}

type ShareMountDTO struct {
	MountID              string `json:"mount_id"`
	LocalPath            string `json:"local_path"`
	GroupID              string `json:"group_id"`
	RequestProactiveSeed bool   `json:"request_proactive_seed"`
	SwarmVisibility      string `json:"swarm_visibility"`
	InfoHashV2Hex        string `json:"info_hash_v2_hex"`
	InfoHashV1Hex        string `json:"info_hash_v1_hex,omitempty"`
	LastIndexedAt        int64  `json:"last_indexed_at"`
	Origin               string `json:"origin,omitempty"`
	GlobalShareID        string `json:"global_share_id,omitempty"`
}

type CatalogManifestSummaryDTO struct {
	ManifestID      string `json:"manifest_id"`
	GroupID         string `json:"group_id"`
	OwnerUserID     string `json:"owner_user_id"`
	InfoHashV2Hex   string `json:"info_hash_v2_hex"`
	InfoHashV1Hex   string `json:"info_hash_v1_hex,omitempty"`
	SwarmVisibility string `json:"swarm_visibility"`
	FileCount       uint32 `json:"file_count"`
	TotalSizeBytes  uint64 `json:"total_size_bytes"`
	CreatedAt       int64  `json:"created_at"`
}

type BoundGroupBriefDTO struct {
	GroupID                string `json:"group_id"`
	Name                   string `json:"name"`
	Tier                   string `json:"tier"`
	TierLabel              string `json:"tier_label"`
	AllowPublicSwarmBridge bool   `json:"allow_public_swarm_bridge"`
}

type ChannelDTO struct {
	ChannelID            string               `json:"channel_id"`
	Name                 string               `json:"name"`
	Description          string               `json:"description,omitempty"`
	BoundGroupIDs        []string             `json:"bound_group_ids"`
	BoundGroups          []BoundGroupBriefDTO `json:"bound_groups"`
	MaintainerPubKeysHex []string             `json:"maintainer_pub_keys"`
	Version              uint64               `json:"version"`
	Subscribed           bool                 `json:"subscribed"`
	AutoSeed             bool                 `json:"auto_seed"`
	LatestSequence       uint64               `json:"latest_sequence"`
	AllowedVisibilities  []string             `json:"allowed_visibilities"`
	VisibilityLocked     bool                 `json:"visibility_locked_isolated"`
	VisibilityLockReason string               `json:"visibility_lock_reason,omitempty"`
}

type ChannelReleaseTrackDTO struct {
	RecordingMBID    string `json:"recording_mbid"`
	TrackKey         string `json:"track_key"`
	Title            string `json:"title"`
	ArtistName       string `json:"artist_name"`
	AlbumTitle       string `json:"album_title,omitempty"`
	DiscNumber       int    `json:"disc_number"`
	TrackNumber      int    `json:"track_number"`
	DurationMS       int64  `json:"duration_ms"`
	AvailabilityTier string `json:"availability_tier"`
	GroupID          string `json:"group_id"`
	PiecesRootHex    string `json:"pieces_root_hex,omitempty"`
	InfoHashV2Hex    string `json:"info_hash_v2_hex,omitempty"`
	RelativePath     string `json:"relative_path"`
	MimeType         string `json:"mime_type,omitempty"`
	SizeBytes        uint64 `json:"size_bytes"`
	SwarmVisibility  string `json:"swarm_visibility"`
	StreamURL        string `json:"stream_url,omitempty"`
}

type ChannelReleaseDTO struct {
	ReleaseID            string                   `json:"release_id"`
	ChannelID            string                   `json:"channel_id"`
	ChannelName          string                   `json:"channel_name,omitempty"`
	GroupID              string                   `json:"group_id"`
	GroupName            string                   `json:"group_name,omitempty"`
	SequenceNumber       uint64                   `json:"sequence_number"`
	Title                string                   `json:"title"`
	ReleaseNotes         string                   `json:"release_notes,omitempty"`
	RequestProactiveSeed bool                     `json:"request_proactive_seed"`
	PublishedAt          int64                    `json:"published_at"`
	ExpiresAt            int64                    `json:"expires_at,omitempty"`
	MaintainerPubKeyHex  string                   `json:"maintainer_pub_key_hex,omitempty"`
	MaintainerLabel      string                   `json:"maintainer_label,omitempty"`
	SwarmVisibility      string                   `json:"swarm_visibility"`
	InfoHashV2Hex        string                   `json:"info_hash_v2_hex,omitempty"`
	TotalSizeBytes       uint64                   `json:"total_size_bytes"`
	FileCount            int                      `json:"file_count"`
	TrackCount           int                      `json:"track_count"`
	Tracks               []ChannelReleaseTrackDTO `json:"tracks"`
}

type GroupIDRequest struct {
	GroupID string `json:"group_id"`
}

type GroupsCreateRequest struct {
	Name                   string `json:"name"`
	Tier                   string `json:"tier"`
	LocalPoolCapBytes      uint64 `json:"local_pool_cap_bytes,omitempty"`
	AllowPublicSwarmBridge bool   `json:"allow_public_swarm_bridge,omitempty"`
	DefaultSwarmVisibility string `json:"default_swarm_visibility,omitempty"`
}

type GroupsInviteRequest struct {
	GroupID    string `json:"group_id"`
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
}

type GroupsJoinRequest struct {
	InviteToken    string   `json:"invite_token,omitempty"`
	PublicGroup    bool     `json:"public_group,omitempty"`
	BootstrapAddrs []string `json:"bootstrap_addrs,omitempty"`
}

type GroupsRotateKeyRequest struct {
	GroupID       string `json:"group_id"`
	RevokedUserID string `json:"revoked_user_id,omitempty"`
}

type GroupsSetPoolCapRequest struct {
	GroupID           string `json:"group_id"`
	LocalPoolCapBytes uint64 `json:"local_pool_cap_bytes"`
}

type GroupsLeasesRequest struct {
	GroupID   string `json:"group_id,omitempty"`
	LeaseType string `json:"lease_type,omitempty"`
}

type GroupsAccountingRequest struct {
	GroupID string `json:"group_id"`
	UserID  string `json:"user_id,omitempty"`
}

type SharesListRequest struct {
	GroupID string `json:"group_id,omitempty"`
}

type SharesAddRequest struct {
	GroupID              string   `json:"group_id"`
	LocalPath            string   `json:"local_path"`
	Title                string   `json:"title,omitempty"`
	SwarmVisibility      string   `json:"swarm_visibility,omitempty"`
	PublicTrackers       []string `json:"public_trackers,omitempty"`
	GenerateHybrid       bool     `json:"generate_hybrid,omitempty"`
	RequestProactiveSeed bool     `json:"request_proactive_seed,omitempty"`
	Force                bool     `json:"force,omitempty"`
}

type SharesRemoveRequest struct {
	GroupID        string `json:"group_id"`
	MountID        string `json:"mount_id,omitempty"`
	LocalPath      string `json:"local_path,omitempty"`
	RevokeManifest bool   `json:"revoke_manifest,omitempty"`
}

type ChannelsListRequest struct {
	GroupID string `json:"group_id,omitempty"`
}

type ChannelsCreateRequest struct {
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	BoundGroupIDs     []string `json:"bound_group_ids"`
	MaintainerPubKeys []string `json:"maintainer_pub_keys,omitempty"`
}

type ChannelsReleasesRequest struct {
	ChannelID string `json:"channel_id"`
	Limit     uint32 `json:"limit,omitempty"`
}

type ChannelsSubscribeRequest struct {
	ChannelID  string `json:"channel_id"`
	Subscribed bool   `json:"subscribed"`
	AutoSeed   bool   `json:"auto_seed"`
	Force      bool   `json:"force,omitempty"`
}

type ChannelsPublishReleaseRequest struct {
	ChannelID            string `json:"channel_id"`
	LocalPath            string `json:"local_path"`
	ReleaseNotes         string `json:"release_notes,omitempty"`
	RequestProactiveSeed bool   `json:"request_proactive_seed,omitempty"`
	SwarmVisibility      string `json:"swarm_visibility,omitempty"`
	Force                bool   `json:"force,omitempty"`
}

type ChannelsRecentReleasesRequest struct {
	Limit uint32 `json:"limit,omitempty"`
}

type LibrarySyncRunRequest struct {
	Force bool `json:"force,omitempty"`
}

type PlaylistShareToGroupRequest struct {
	PlaylistID           string `json:"playlist_id"`
	GroupID              string `json:"group_id,omitempty"`
	ChannelID            string `json:"channel_id,omitempty"`
	SwarmVisibility      string `json:"swarm_visibility,omitempty"`
	RequestProactiveSeed bool   `json:"request_proactive_seed,omitempty"`
	ReleaseNotes         string `json:"release_notes,omitempty"`
	Force                bool   `json:"force,omitempty"`
}

// ==========================================
// Defense-in-Depth Visibility Governance
// ==========================================

func effectiveGroupAllowBridge(group *pbv1.GroupSummary, contract *pbv1.GroupContract) bool {
	if group != nil && group.GetTier() == pbv1.GroupTier_GROUP_TIER_SELF {
		return false
	}
	if contract != nil {
		return contract.GetAllowPublicSwarmBridge()
	}
	if group != nil {
		return group.GetAllowPublicSwarmBridge()
	}
	return false
}

// allowedVisibilitiesForGroup computes the strict set of permissible SwarmVisibility modes
// for a single group according to PeerPolis governance rules.
func allowedVisibilitiesForGroup(group *pbv1.GroupSummary, contract *pbv1.GroupContract) ([]string, bool, string) {
	if group == nil {
		return []string{"ISOLATED"}, true, "Group details unavailable; locked to ISOLATED."
	}
	switch group.GetTier() {
	case pbv1.GroupTier_GROUP_TIER_SELF:
		return []string{"ISOLATED"}, true, "Self-Group (Tier 0) is permanently ISOLATED and cannot bridge to public swarms."
	case pbv1.GroupTier_GROUP_TIER_PUBLIC:
		return []string{"PUBLIC_OPEN", "ISOLATED"}, false, ""
	case pbv1.GroupTier_GROUP_TIER_DYADIC, pbv1.GroupTier_GROUP_TIER_PRIVATE:
		if effectiveGroupAllowBridge(group, contract) {
			return []string{"ISOLATED", "HYBRID_RECIPROCAL"}, false, ""
		}
		return []string{"ISOLATED"}, true, "Group contract locks swarm visibility to ISOLATED (allow_public_swarm_bridge is false)."
	default:
		return []string{"ISOLATED"}, true, "Unspecified group tier; locked to ISOLATED."
	}
}

// allowedVisibilitiesForChannel computes the strict intersection of permissible SwarmVisibility
// modes across ALL bound groups of a channel. Any GROUP_TIER_SELF group, any group with
// allow_public_swarm_bridge=false, or any unresolved bound group locks the channel to ISOLATED.
func allowedVisibilitiesForChannel(boundGroupIDs []string, groupMap map[string]*pbv1.GroupSummary, contractMap map[string]*pbv1.GroupContract) ([]string, bool, string) {
	if len(boundGroupIDs) == 0 {
		return []string{"ISOLATED"}, true, "Channel has no bound groups; locked to ISOLATED."
	}

	var (
		lockingGroups []string
		allPublic     = true
	)
	for _, gid := range boundGroupIDs {
		g := groupMap[gid]
		if g == nil {
			allPublic = false
			lockingGroups = append(lockingGroups, gid+" (unresolved)")
			continue
		}
		label := strings.TrimSpace(g.GetName())
		if label == "" {
			label = gid
		}
		switch g.GetTier() {
		case pbv1.GroupTier_GROUP_TIER_SELF:
			allPublic = false
			lockingGroups = append(lockingGroups, label+" (Tier 0 Self)")
		case pbv1.GroupTier_GROUP_TIER_PUBLIC:
			// Public group supports public/hybrid/isolated.
		case pbv1.GroupTier_GROUP_TIER_DYADIC, pbv1.GroupTier_GROUP_TIER_PRIVATE:
			allPublic = false
			if !effectiveGroupAllowBridge(g, contractMap[gid]) {
				lockingGroups = append(lockingGroups, label+" (bridge locked)")
			}
		default:
			allPublic = false
			lockingGroups = append(lockingGroups, label+" (unspecified tier)")
		}
	}

	if len(lockingGroups) > 0 {
		return []string{"ISOLATED"}, true, "Locked to ISOLATED because bound group(s) disallow public bridging: " + strings.Join(lockingGroups, ", ")
	}
	if allPublic {
		return []string{"PUBLIC_OPEN", "ISOLATED"}, false, ""
	}
	return []string{"ISOLATED", "HYBRID_RECIPROCAL"}, false, ""
}

func visibilityAllowed(vis pbv1.SwarmVisibility, allowed []string) bool {
	label := daemon.FormatSwarmVisibility(vis)
	if label == "" {
		return false
	}
	for _, candidate := range allowed {
		if candidate == label {
			return true
		}
	}
	return false
}

func defaultVisibilityForGroup(group *pbv1.GroupSummary, contract *pbv1.GroupContract) pbv1.SwarmVisibility {
	allowed, _, _ := allowedVisibilitiesForGroup(group, contract)
	if contract != nil && visibilityAllowed(contract.GetDefaultSwarmVisibility(), allowed) {
		return contract.GetDefaultSwarmVisibility()
	}
	if group != nil && visibilityAllowed(group.GetDefaultSwarmVisibility(), allowed) {
		return group.GetDefaultSwarmVisibility()
	}
	if group != nil && group.GetTier() == pbv1.GroupTier_GROUP_TIER_PUBLIC {
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN
	}
	return pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED
}

func fetchGroupPolicy(ctx context.Context, client *daemon.Client, groupID string) (*pbv1.GroupSummary, *pbv1.GroupContract, error) {
	resp, err := client.GetGroup(ctx, groupID)
	if err == nil && resp != nil && resp.GetGroup() != nil {
		return resp.GetGroup(), resp.GetContract(), nil
	}
	// Fallback to ListGroups if GetGroup is unimplemented on an older daemon.
	if err != nil && status.Code(err) != codes.Unimplemented {
		return nil, nil, err
	}
	groups, listErr := client.ListGroups(ctx)
	if listErr != nil {
		return nil, nil, listErr
	}
	for _, g := range groups {
		if g != nil && g.GetGroupId() == groupID {
			return g, nil, nil
		}
	}
	return nil, nil, fmt.Errorf("group %q not found", groupID)
}

func fetchAllGroupPolicies(ctx context.Context, client *daemon.Client) (map[string]*pbv1.GroupSummary, map[string]*pbv1.GroupContract) {
	groupMap := make(map[string]*pbv1.GroupSummary)
	contractMap := make(map[string]*pbv1.GroupContract)
	groups, err := client.ListGroups(ctx)
	if err != nil {
		return groupMap, contractMap
	}
	for _, g := range groups {
		if g == nil || g.GetGroupId() == "" {
			continue
		}
		groupMap[g.GetGroupId()] = g
		if detail, dErr := client.GetGroup(ctx, g.GetGroupId()); dErr == nil && detail != nil {
			if detail.GetGroup() != nil {
				groupMap[g.GetGroupId()] = detail.GetGroup()
			}
			if detail.GetContract() != nil {
				contractMap[g.GetGroupId()] = detail.GetContract()
			}
		}
	}
	return groupMap, contractMap
}

// ==========================================
// Groups & Contracts Handlers
// ==========================================

func (r *Router) handleGroupsList(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "groups.list"); err != nil {
		return EncodeError(err)
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(map[string]any{
			"groups":           []GroupSummaryDTO{},
			"daemon_connected": false,
		})
	}
	groups, err := client.ListGroups(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.list: %w", err))
	}
	out := make([]GroupSummaryDTO, 0, len(groups))
	for _, g := range groups {
		if g == nil {
			continue
		}
		out = append(out, toGroupSummaryDTO(g, nil))
	}
	sort.SliceStable(out, func(i, j int) bool {
		ti := tierSortOrder(out[i].Tier)
		tj := tierSortOrder(out[j].Tier)
		if ti != tj {
			return ti < tj
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return EncodeOK(map[string]any{
		"groups":           out,
		"daemon_connected": true,
	})
}

func (r *Router) handleGroupsGet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.get request: %w", err))
	}
	group, contract, err := fetchGroupPolicy(ctx, client, strings.TrimSpace(req.GroupID))
	if err != nil {
		return EncodeError(fmt.Errorf("groups.get: %w", err))
	}
	return EncodeOK(map[string]any{
		"group":    toGroupSummaryDTO(group, contract),
		"contract": toGroupContractDTO(contract),
	})
}

func (r *Router) handleGroupsCreate(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsCreateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.create request: %w", err))
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return EncodeError(errors.New("groups.create requires a non-empty group name"))
	}
	tier, err := daemon.ParseGroupTier(req.Tier)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.create: %w", err))
	}
	defVis, err := daemon.ParseSwarmVisibility(req.DefaultSwarmVisibility)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.create: %w", err))
	}

	allowBridge := req.AllowPublicSwarmBridge
	switch tier {
	case pbv1.GroupTier_GROUP_TIER_SELF:
		if allowBridge {
			return EncodeError(errors.New("groups.create: GROUP_TIER_SELF cannot enable allow_public_swarm_bridge (permanently ISOLATED)"))
		}
		if defVis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
			defVis = pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED
		}
		if defVis != pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED {
			return EncodeError(fmt.Errorf("groups.create: GROUP_TIER_SELF only permits SWARM_VISIBILITY_ISOLATED, got %s", daemon.FormatSwarmVisibility(defVis)))
		}
	case pbv1.GroupTier_GROUP_TIER_DYADIC, pbv1.GroupTier_GROUP_TIER_PRIVATE:
		if defVis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
			defVis = pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED
		}
		if defVis == pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN {
			return EncodeError(errors.New("groups.create: PUBLIC_OPEN visibility is only valid for GROUP_TIER_PUBLIC"))
		}
		if !allowBridge && defVis != pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED {
			return EncodeError(errors.New("groups.create: HYBRID_RECIPROCAL requires allow_public_swarm_bridge=true"))
		}
	case pbv1.GroupTier_GROUP_TIER_PUBLIC:
		if defVis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
			defVis = pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN
		}
	}

	resp, err := client.CreateGroup(ctx, &pbv1.CreateGroupRequest{
		Name:                   name,
		Tier:                   tier,
		LocalPoolCapBytes:      req.LocalPoolCapBytes,
		AllowPublicSwarmBridge: allowBridge,
		DefaultSwarmVisibility: defVis,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("groups.create: %w", err))
	}
	dto := toGroupSummaryDTO(resp.GetGroup(), nil)
	_ = r.Emit("groups.updated", map[string]any{"action": "create", "group_id": dto.GroupID})
	return EncodeOK(map[string]any{"group": dto})
}

func (r *Router) handleGroupsInvite(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsInviteRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.invite request: %w", err))
	}
	ttl := req.TTLSeconds
	if ttl <= 0 {
		ttl = 86400 // 24 hours default
	}
	resp, err := client.CreateInvite(ctx, req.GroupID, ttl)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.invite: %w", err))
	}
	return EncodeOK(map[string]any{
		"group_id":     strings.TrimSpace(req.GroupID),
		"invite_token": resp.GetInviteToken(),
		"expires_at":   resp.GetExpiresAt(),
	})
}

func (r *Router) handleGroupsJoin(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsJoinRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.join request: %w", err))
	}
	token := strings.TrimSpace(req.InviteToken)
	if !req.PublicGroup && token == "" {
		return EncodeError(errors.New("groups.join requires an invite_token or public_group=true"))
	}
	resp, err := client.JoinGroup(ctx, &pbv1.JoinGroupRequest{
		InviteToken:    token,
		PublicGroup:    req.PublicGroup,
		BootstrapAddrs: cleanNonEmptyStrings(req.BootstrapAddrs),
	})
	if err != nil {
		return EncodeError(fmt.Errorf("groups.join: %w", err))
	}
	dto := toGroupSummaryDTO(resp.GetGroup(), nil)
	_ = r.Emit("groups.updated", map[string]any{"action": "join", "group_id": dto.GroupID})
	return EncodeOK(map[string]any{"group": dto})
}

func (r *Router) handleGroupsMembers(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.members request: %w", err))
	}
	members, err := client.ListGroupMembers(ctx, req.GroupID)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.members: %w", err))
	}
	out := make([]GroupMemberDTO, 0, len(members))
	for _, m := range members {
		if m == nil {
			continue
		}
		display := strings.TrimSpace(m.GetDisplayName())
		if display == "" {
			display = m.GetUserId()
		}
		out = append(out, GroupMemberDTO{
			UserID:           m.GetUserId(),
			UserPubKeyHex:    hex.EncodeToString(m.GetUserPubKey()),
			DisplayName:      display,
			Role:             daemon.FormatGroupRole(m.GetRole()),
			ContractAccepted: m.GetContractAccepted(),
			JoinedAt:         m.GetJoinedAt(),
			Online:           m.GetOnline(),
		})
	}
	return EncodeOK(map[string]any{
		"group_id": strings.TrimSpace(req.GroupID),
		"members":  out,
	})
}

func (r *Router) handleGroupsRotateKey(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsRotateKeyRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.rotateKey request: %w", err))
	}
	resp, err := client.RotateGroupKey(ctx, req.GroupID, req.RevokedUserID)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.rotateKey: %w", err))
	}
	_ = r.Emit("groups.updated", map[string]any{"action": "rotate_key", "group_id": resp.GetGroupId(), "new_key_epoch": resp.GetNewKeyEpoch()})
	return EncodeOK(map[string]any{
		"group_id":          resp.GetGroupId(),
		"new_key_epoch":     resp.GetNewKeyEpoch(),
		"recipients_sealed": resp.GetRecipientsSealed(),
	})
}

func (r *Router) handleGroupsSetPoolCap(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsSetPoolCapRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.setPoolCap request: %w", err))
	}
	resp, err := client.UpdateGroupPoolCap(ctx, req.GroupID, req.LocalPoolCapBytes)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.setPoolCap: %w", err))
	}
	dto := toGroupSummaryDTO(resp.GetGroup(), nil)
	_ = r.Emit("groups.updated", map[string]any{"action": "pool_cap", "group_id": dto.GroupID})
	return EncodeOK(map[string]any{
		"group":           dto,
		"reclaimed_bytes": resp.GetReclaimedBytes(),
	})
}

func (r *Router) handleGroupsContractStatus(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.contractStatus request: %w", err))
	}
	resp, err := client.GetContractStatus(ctx, req.GroupID)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.contractStatus: %w", err))
	}
	acct := make([]PeerAccountingDTO, 0, len(resp.GetPeerAccounting()))
	for _, rec := range resp.GetPeerAccounting() {
		if rec != nil {
			acct = append(acct, toPeerAccountingDTO(rec))
		}
	}
	return EncodeOK(map[string]any{
		"group_id":             resp.GetGroupId(),
		"contract":             toGroupContractDTO(resp.GetContract()),
		"local_pool_cap_bytes": resp.GetLocalPoolCapBytes(),
		"pool_used_bytes":      resp.GetPoolUsedBytes(),
		"lease_count":          resp.GetLeaseCount(),
		"peer_accounting":      acct,
	})
}

func (r *Router) handleGroupsLeases(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsLeasesRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid groups.leases request: %w", err))
		}
	}
	leaseTypeFilter, err := daemon.ParseLeaseType(req.LeaseType)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.leases: %w", err))
	}
	resp, err := client.ListStorageLeasesByType(ctx, req.GroupID, leaseTypeFilter)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.leases: %w", err))
	}
	leases := make([]StorageLeaseDTO, 0, len(resp.GetLeases()))
	for _, l := range resp.GetLeases() {
		if l == nil {
			continue
		}
		leases = append(leases, StorageLeaseDTO{
			LeaseID:        l.GetLeaseId(),
			GroupID:        l.GetGroupId(),
			InfoHashV2Hex:  l.GetInfoHashV2Hex(),
			PiecesRootHex:  l.GetPiecesRootHex(),
			LeaseType:      l.GetLeaseType(),
			LeaseTypeLabel: daemon.FormatLeaseType(l.GetLeaseType()),
			SizeBytes:      l.GetSizeBytes(),
			LocalDiskPath:  l.GetLocalDiskPath(),
			CreatedAt:      l.GetCreatedAt(),
			ExpiresAt:      l.GetExpiresAt(),
			LastServedAt:   l.GetLastServedAt(),
			ChannelID:      l.GetChannelId(),
			ServeCount:     l.GetServeCount(),
		})
	}
	return EncodeOK(map[string]any{
		"group_id":         strings.TrimSpace(req.GroupID),
		"total_pool_bytes": resp.GetTotalPoolBytes(),
		"leases":           leases,
	})
}

func (r *Router) handleGroupsAccounting(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req GroupsAccountingRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid groups.accounting request: %w", err))
	}
	records, err := client.GetPeerAccounting(ctx, req.GroupID, req.UserID)
	if err != nil {
		return EncodeError(fmt.Errorf("groups.accounting: %w", err))
	}
	out := make([]PeerAccountingDTO, 0, len(records))
	for _, rec := range records {
		if rec != nil {
			out = append(out, toPeerAccountingDTO(rec))
		}
	}
	return EncodeOK(map[string]any{
		"group_id": strings.TrimSpace(req.GroupID),
		"records":  out,
	})
}

// ==========================================
// ShareMounts Handlers
// ==========================================

func (r *Router) handleSharesList(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req SharesListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid shares.list request: %w", err))
		}
	}
	resp, err := client.ListShareMounts(ctx, req.GroupID)
	if err != nil {
		return EncodeError(fmt.Errorf("shares.list: %w", err))
	}
	mounts := make([]ShareMountDTO, 0, len(resp.GetMounts()))
	for _, m := range resp.GetMounts() {
		if m != nil {
			mounts = append(mounts, toShareMountDTO(m))
		}
	}
	manifests := make([]CatalogManifestSummaryDTO, 0, len(resp.GetManifests()))
	for _, mf := range resp.GetManifests() {
		if mf == nil {
			continue
		}
		manifests = append(manifests, CatalogManifestSummaryDTO{
			ManifestID:      mf.GetManifestId(),
			GroupID:         mf.GetGroupId(),
			OwnerUserID:     mf.GetOwnerUserId(),
			InfoHashV2Hex:   mf.GetInfoHashV2Hex(),
			InfoHashV1Hex:   mf.GetInfoHashV1Hex(),
			SwarmVisibility: daemon.FormatSwarmVisibility(mf.GetSwarmVisibility()),
			FileCount:       mf.GetFileCount(),
			TotalSizeBytes:  mf.GetTotalSizeBytes(),
			CreatedAt:       mf.GetCreatedAt(),
		})
	}
	return EncodeOK(map[string]any{
		"group_id":  strings.TrimSpace(req.GroupID),
		"mounts":    mounts,
		"manifests": manifests,
	})
}

func (r *Router) handleSharesAdd(
	ctx context.Context,
	client *daemon.Client,
	settingsStore *config.SettingsStore,
	netTracker *config.NetworkStateTracker,
	reqJSON []byte,
) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req SharesAddRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid shares.add request: %w", err))
	}
	groupID := strings.TrimSpace(req.GroupID)
	localPath := strings.TrimSpace(req.LocalPath)
	if groupID == "" || localPath == "" {
		return EncodeError(errors.New("shares.add requires group_id and local_path"))
	}

	// Defense-in-depth visibility governance validation in Go before invoking AddShareMount.
	group, contract, err := fetchGroupPolicy(ctx, client, groupID)
	if err != nil {
		return EncodeError(fmt.Errorf("shares.add policy check: %w", err))
	}
	vis, err := daemon.ParseSwarmVisibility(req.SwarmVisibility)
	if err != nil {
		return EncodeError(fmt.Errorf("shares.add: %w", err))
	}
	if vis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
		vis = defaultVisibilityForGroup(group, contract)
	}
	allowed, _, lockReason := allowedVisibilitiesForGroup(group, contract)
	if !visibilityAllowed(vis, allowed) {
		msg := fmt.Sprintf("shares.add rejected visibility %s for group %q (allowed: %s)",
			daemon.FormatSwarmVisibility(vis), group.GetName(), strings.Join(allowed, ", "))
		if lockReason != "" {
			msg += ": " + lockReason
		}
		return EncodeError(errors.New(msg))
	}

	var trackers []string
	generateHybrid := req.GenerateHybrid
	if vis == pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED {
		// Strictly strip trackers and disable hybrid v1+v2 for ISOLATED mounts.
		trackers = nil
		generateHybrid = false
	} else {
		trackers = cleanNonEmptyStrings(req.PublicTrackers)
	}

	proactiveSeed := req.RequestProactiveSeed
	var (
		proactiveDeferred bool
		deferReason       string
	)
	if proactiveSeed && !req.Force {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		if !dec.ProactiveSeedingAllowed {
			proactiveSeed = false
			proactiveDeferred = true
			deferReason = dec.ProactiveSeedingReason
		}
	}

	resp, err := client.AddShareMount(ctx, &pbv1.AddShareRequest{
		GroupId:              groupID,
		LocalPath:            localPath,
		Title:                strings.TrimSpace(req.Title),
		SwarmVisibility:      vis,
		PublicTrackers:       trackers,
		GenerateHybrid:       generateHybrid,
		RequestProactiveSeed: proactiveSeed,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("shares.add: %w", err))
	}
	_ = r.Emit("groups.updated", map[string]any{"action": "share_add", "group_id": groupID})
	out := map[string]any{
		"mount": toShareMountDTO(resp.GetMount()),
	}
	if proactiveDeferred {
		out["proactive_seed_deferred"] = true
		out["defer_reason"] = deferReason
	}
	return EncodeOK(out)
}

func (r *Router) handleSharesRemove(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req SharesRemoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid shares.remove request: %w", err))
	}
	groupID := strings.TrimSpace(req.GroupID)
	mountID := strings.TrimSpace(req.MountID)
	localPath := strings.TrimSpace(req.LocalPath)
	if groupID == "" || (mountID == "" && localPath == "") {
		return EncodeError(errors.New("shares.remove requires group_id and either mount_id or local_path"))
	}
	// A derived (global-origin) mount must not be removed through shares.remove: removing the
	// global share affects every group. The guard matches the daemon's own rejection.
	if listed, lerr := client.ListShareMounts(ctx, groupID); lerr == nil {
		for _, m := range listed.GetMounts() {
			match := (mountID != "" && m.GetMountId() == mountID) || (localPath != "" && m.GetLocalPath() == localPath)
			if !match {
				continue
			}
			if m.GetOrigin() == pbv1.ShareMountOrigin_SHARE_MOUNT_ORIGIN_GLOBAL || strings.TrimSpace(m.GetGlobalShareId()) != "" {
				return EncodeErrorCode("derived_mount", errors.New("this mount comes from a global shared folder; disable it for this group with a share override or remove the global folder"))
			}
			break
		}
	}
	resp, err := client.RemoveShareMount(ctx, &pbv1.RemoveShareMountRequest{
		GroupId:        groupID,
		MountId:        mountID,
		LocalPath:      localPath,
		RevokeManifest: req.RevokeManifest,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("shares.remove: %w", err))
	}
	_ = r.Emit("groups.updated", map[string]any{"action": "share_remove", "group_id": groupID})
	return EncodeOK(map[string]any{
		"removed_mount":    toShareMountDTO(resp.GetRemovedMount()),
		"manifest_revoked": resp.GetManifestRevoked(),
	})
}

// ==========================================
// Push Channels Handlers
// ==========================================

func (r *Router) handleChannelsList(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	var req ChannelsListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid channels.list request: %w", err))
		}
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(map[string]any{
			"channels":         []ChannelDTO{},
			"daemon_connected": false,
		})
	}
	channels, err := client.ListChannels(ctx, req.GroupID)
	if err != nil {
		return EncodeError(fmt.Errorf("channels.list: %w", err))
	}
	groupMap, contractMap := fetchAllGroupPolicies(ctx, client)
	out := make([]ChannelDTO, 0, len(channels))
	for _, ch := range channels {
		if ch == nil || ch.GetChannel() == nil {
			continue
		}
		out = append(out, toChannelDTO(ch, groupMap, contractMap))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Subscribed != out[j].Subscribed {
			return out[i].Subscribed
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return EncodeOK(map[string]any{
		"channels":         out,
		"daemon_connected": true,
	})
}

func (r *Router) handleChannelsCreate(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req ChannelsCreateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid channels.create request: %w", err))
	}
	name := strings.TrimSpace(req.Name)
	boundIDs := cleanNonEmptyStrings(req.BoundGroupIDs)
	if name == "" || len(boundIDs) == 0 {
		return EncodeError(errors.New("channels.create requires a non-empty name and at least one bound_group_id"))
	}

	pubKeys := make([][]byte, 0, len(req.MaintainerPubKeys))
	for _, rawKey := range req.MaintainerPubKeys {
		trimmed := strings.TrimSpace(rawKey)
		if trimmed == "" {
			continue
		}
		decoded, err := decodePubKeyBytes(trimmed)
		if err != nil {
			return EncodeError(fmt.Errorf("channels.create invalid maintainer_pub_key %q: %w", trimmed, err))
		}
		pubKeys = append(pubKeys, decoded)
	}

	resp, err := client.CreateChannel(ctx, &pbv1.CreateChannelRequest{
		Name:              name,
		Description:       strings.TrimSpace(req.Description),
		BoundGroupIds:     boundIDs,
		MaintainerPubKeys: pubKeys,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("channels.create: %w", err))
	}
	groupMap, contractMap := fetchAllGroupPolicies(ctx, client)
	dto := toChannelDTO(resp.GetChannel(), groupMap, contractMap)
	_ = r.Emit("channels.updated", map[string]any{"action": "create", "channel_id": dto.ChannelID})
	return EncodeOK(map[string]any{"channel": dto})
}

func (r *Router) handleChannelsReleases(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req ChannelsReleasesRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid channels.releases request: %w", err))
	}
	chID := strings.TrimSpace(req.ChannelID)
	if chID == "" {
		return EncodeError(errors.New("channels.releases requires channel_id"))
	}
	limit := req.Limit
	if limit == 0 {
		limit = 50
	}
	releases, err := client.ListChannelReleases(ctx, chID, limit)
	if err != nil {
		return EncodeError(fmt.Errorf("channels.releases: %w", err))
	}

	groupNames := make(map[string]string)
	if groups, gErr := client.ListGroups(ctx); gErr == nil {
		for _, g := range groups {
			if g != nil && g.GetGroupId() != "" {
				groupNames[g.GetGroupId()] = g.GetName()
			}
		}
	}
	channelName := ""
	if channels, cErr := client.ListChannels(ctx, ""); cErr == nil {
		for _, ch := range channels {
			if ch != nil && ch.GetChannel() != nil && ch.GetChannel().GetChannelId() == chID {
				channelName = ch.GetChannel().GetName()
				break
			}
		}
	}

	out := make([]ChannelReleaseDTO, 0, len(releases))
	for _, rel := range releases {
		if rel == nil || rel.GetRelease() == nil {
			continue
		}
		out = append(out, toChannelReleaseDTO(client, rel, channelName, groupNames[rel.GetGroupId()]))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PublishedAt != out[j].PublishedAt {
			return out[i].PublishedAt > out[j].PublishedAt
		}
		return out[i].SequenceNumber > out[j].SequenceNumber
	})
	return EncodeOK(map[string]any{
		"channel_id": chID,
		"releases":   out,
	})
}

func (r *Router) handleChannelsSubscribe(
	ctx context.Context,
	client *daemon.Client,
	settingsStore *config.SettingsStore,
	netTracker *config.NetworkStateTracker,
	reqJSON []byte,
) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req ChannelsSubscribeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid channels.subscribe request: %w", err))
	}
	chID := strings.TrimSpace(req.ChannelID)
	if chID == "" {
		return EncodeError(errors.New("channels.subscribe requires channel_id"))
	}
	subscribed := req.Subscribed
	autoSeed := req.AutoSeed
	// Auto-Seed Supporter Mode requires active subscription.
	if autoSeed && !subscribed {
		subscribed = true
	}
	if autoSeed && !req.Force {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		if !dec.ProactiveSeedingAllowed {
			return EncodeOK(map[string]any{
				"deferred":     true,
				"defer_reason": dec.ProactiveSeedingReason,
				"warning":      "Proactive Auto-Seed Supporter Mode deferred by network policy (" + dec.ProactiveSeedingReason + "). Pass force=true to override.",
			})
		}
	}
	resp, err := client.SetChannelSubscription(ctx, chID, subscribed, autoSeed)
	if err != nil {
		return EncodeError(fmt.Errorf("channels.subscribe: %w", err))
	}
	groupMap, contractMap := fetchAllGroupPolicies(ctx, client)
	dto := toChannelDTO(resp.GetChannel(), groupMap, contractMap)
	_ = r.Emit("channels.updated", map[string]any{"action": "subscribe", "channel_id": chID, "subscribed": subscribed, "auto_seed": autoSeed})
	return EncodeOK(map[string]any{"channel": dto})
}

func (r *Router) handleChannelsPublishRelease(
	ctx context.Context,
	client *daemon.Client,
	settingsStore *config.SettingsStore,
	netTracker *config.NetworkStateTracker,
	reqJSON []byte,
) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req ChannelsPublishReleaseRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid channels.publishRelease request: %w", err))
	}
	chID := strings.TrimSpace(req.ChannelID)
	localPath := strings.TrimSpace(req.LocalPath)
	if chID == "" || localPath == "" {
		return EncodeError(errors.New("channels.publishRelease requires channel_id and local_path"))
	}

	vis, err := daemon.ParseSwarmVisibility(req.SwarmVisibility)
	if err != nil {
		return EncodeError(fmt.Errorf("channels.publishRelease: %w", err))
	}

	// Defense-in-depth multi-group visibility governance check BEFORE invoking PublishChannelRelease.
	chInfo, err := findChannelByID(ctx, client, chID)
	if err != nil {
		return EncodeError(fmt.Errorf("channels.publishRelease: %w", err))
	}
	groupMap, contractMap := fetchAllGroupPolicies(ctx, client)
	allowed, _, lockReason := allowedVisibilitiesForChannel(chInfo.GetChannel().GetBoundGroupIds(), groupMap, contractMap)
	if vis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
		if visibilityAllowed(pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN, allowed) {
			vis = pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN
		} else {
			vis = pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED
		}
	}
	if !visibilityAllowed(vis, allowed) {
		msg := fmt.Sprintf("channels.publishRelease rejected visibility %s for channel %q (allowed: %s)",
			daemon.FormatSwarmVisibility(vis), chInfo.GetChannel().GetName(), strings.Join(allowed, ", "))
		if lockReason != "" {
			msg += ": " + lockReason
		}
		return EncodeError(errors.New(msg))
	}

	proactiveSeed := req.RequestProactiveSeed
	var (
		proactiveDeferred bool
		deferReason       string
	)
	if proactiveSeed && !req.Force {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		if !dec.ProactiveSeedingAllowed {
			proactiveSeed = false
			proactiveDeferred = true
			deferReason = dec.ProactiveSeedingReason
		}
	}

	resp, err := client.PublishChannelRelease(ctx, &pbv1.PublishChannelReleaseRequest{
		ChannelId:            chID,
		LocalPath:            localPath,
		ReleaseNotes:         strings.TrimSpace(req.ReleaseNotes),
		RequestProactiveSeed: proactiveSeed,
		SwarmVisibility:      vis,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("channels.publishRelease: %w", err))
	}

	primaryGroupID := ""
	if ids := chInfo.GetChannel().GetBoundGroupIds(); len(ids) > 0 {
		primaryGroupID = ids[0]
	}
	groupName := ""
	if g := groupMap[primaryGroupID]; g != nil {
		groupName = g.GetName()
	}
	dto := toChannelReleaseDTO(client, &pbv1.ChannelReleaseInfo{
		Release: resp.GetRelease(),
		GroupId: primaryGroupID,
	}, chInfo.GetChannel().GetName(), groupName)
	_ = r.Emit("channels.updated", map[string]any{"action": "publish_release", "channel_id": chID, "release_id": dto.ReleaseID})
	out := map[string]any{"release": dto}
	if proactiveDeferred {
		out["proactive_seed_deferred"] = true
		out["defer_reason"] = deferReason
	}
	return EncodeOK(out)
}

func (r *Router) handleChannelsRecentReleases(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	var req ChannelsRecentReleasesRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid channels.recentReleases request: %w", err))
		}
	}
	limit := int(req.Limit)
	if limit <= 0 {
		limit = 20
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(map[string]any{
			"releases":                 []ChannelReleaseDTO{},
			"subscribed_channel_count": 0,
			"daemon_connected":         false,
		})
	}

	channels, err := client.ListChannels(ctx, "")
	if err != nil {
		return EncodeError(fmt.Errorf("channels.recentReleases: %w", err))
	}

	groupNames := make(map[string]string)
	if groups, gErr := client.ListGroups(ctx); gErr == nil {
		for _, g := range groups {
			if g != nil && g.GetGroupId() != "" {
				groupNames[g.GetGroupId()] = g.GetName()
			}
		}
	}

	subscribedCount := 0
	seenReleases := make(map[string]struct{})
	aggregated := make([]ChannelReleaseDTO, 0)

	for _, ch := range channels {
		if ch == nil || ch.GetChannel() == nil || !ch.GetSubscribed() {
			continue
		}
		subscribedCount++
		chID := ch.GetChannel().GetChannelId()
		chName := ch.GetChannel().GetName()
		rels, relErr := client.ListChannelReleases(ctx, chID, uint32(limit))
		if relErr != nil {
			continue
		}
		for _, rel := range rels {
			if rel == nil || rel.GetRelease() == nil {
				continue
			}
			relID := rel.GetRelease().GetReleaseId()
			if relID != "" {
				if _, dup := seenReleases[relID]; dup {
					continue
				}
				seenReleases[relID] = struct{}{}
			}
			aggregated = append(aggregated, toChannelReleaseDTO(client, rel, chName, groupNames[rel.GetGroupId()]))
		}
	}

	sort.SliceStable(aggregated, func(i, j int) bool {
		if aggregated[i].PublishedAt != aggregated[j].PublishedAt {
			return aggregated[i].PublishedAt > aggregated[j].PublishedAt
		}
		if aggregated[i].SequenceNumber != aggregated[j].SequenceNumber {
			return aggregated[i].SequenceNumber > aggregated[j].SequenceNumber
		}
		return aggregated[i].ReleaseID < aggregated[j].ReleaseID
	})
	if len(aggregated) > limit {
		aggregated = aggregated[:limit]
	}

	return EncodeOK(map[string]any{
		"releases":                 aggregated,
		"subscribed_channel_count": subscribedCount,
		"daemon_connected":         true,
	})
}

// ==========================================
// Tier 0 Sync & Share Playlist to Group Handlers
// ==========================================

func (r *Router) handleLibrarySyncStatus(ctx context.Context, syncMgr *library.Tier0SyncManager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.sync.status"); err != nil {
		return EncodeError(err)
	}
	if syncMgr == nil {
		return EncodeError(errors.New("tier 0 sync manager is not initialized"))
	}
	st, err := syncMgr.Status(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.sync.status: %w", err))
	}
	return EncodeOK(st)
}

func (r *Router) handleLibrarySyncRun(ctx context.Context, syncMgr *library.Tier0SyncManager, reqJSON []byte) []byte {
	var req LibrarySyncRunRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.sync.run request: %w", err))
		}
	}
	if syncMgr == nil {
		return EncodeError(errors.New("tier 0 sync manager is not initialized"))
	}
	res, err := syncMgr.RunSyncWithOptions(ctx, req.Force)
	if err != nil {
		return EncodeError(fmt.Errorf("library.sync.run: %w", err))
	}
	if res.Merge.TotalChangesApplied > 0 {
		_ = r.Emit("library.updated", map[string]any{"section": "tier0_sync", "merged_changes": res.Merge.TotalChangesApplied})
	}
	_ = r.Emit("library.sync.updated", res.Status)
	return EncodeOK(res)
}

func (r *Router) handleLibraryPlaylistsShareToGroup(
	ctx context.Context,
	libStore *library.LibraryStore,
	client *daemon.Client,
	settingsStore *config.SettingsStore,
	netTracker *config.NetworkStateTracker,
	paths config.Paths,
	reqJSON []byte,
) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req PlaylistShareToGroupRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.shareToGroup request: %w", err))
	}
	playlistID := strings.TrimSpace(req.PlaylistID)
	groupID := strings.TrimSpace(req.GroupID)
	channelID := strings.TrimSpace(req.ChannelID)
	if playlistID == "" {
		return EncodeError(errors.New("library.playlists.shareToGroup requires playlist_id"))
	}
	if groupID == "" && channelID == "" {
		return EncodeError(errors.New("library.playlists.shareToGroup requires group_id or channel_id"))
	}
	if playlist, err := libStore.GetPlaylist(ctx, playlistID); err == nil && playlist.Kind == library.PlaylistKindSmart {
		return EncodeErrorCode("smart_not_shareable", errors.New("Smart playlists update automatically. Save a copy as a playlist, then share it."))
	}

	vis, err := daemon.ParseSwarmVisibility(req.SwarmVisibility)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.shareToGroup: %w", err))
	}

	proactiveSeed := req.RequestProactiveSeed
	if proactiveSeed && !req.Force {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		if !dec.ProactiveSeedingAllowed {
			proactiveSeed = false
		}
	}

	// Validate visibility governance BEFORE writing or mounting/publishing anything.
	if channelID != "" {
		chInfo, chErr := findChannelByID(ctx, client, channelID)
		if chErr != nil {
			return EncodeError(fmt.Errorf("library.playlists.shareToGroup: %w", chErr))
		}
		groupMap, contractMap := fetchAllGroupPolicies(ctx, client)
		allowed, _, lockReason := allowedVisibilitiesForChannel(chInfo.GetChannel().GetBoundGroupIds(), groupMap, contractMap)
		if vis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
			vis = pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED
		}
		if !visibilityAllowed(vis, allowed) {
			return EncodeError(fmt.Errorf("library.playlists.shareToGroup rejected visibility %s for channel %q: %s",
				daemon.FormatSwarmVisibility(vis), chInfo.GetChannel().GetName(), lockReason))
		}

		exported, expErr := libStore.ExportShareablePlaylistManifest(ctx, playlistID, paths.SharedPlaylistsDir)
		if expErr != nil {
			return EncodeError(fmt.Errorf("library.playlists.shareToGroup export: %w", expErr))
		}
		notes := strings.TrimSpace(req.ReleaseNotes)
		if notes == "" {
			notes = fmt.Sprintf("Playlist: %s (%d tracks)", exported.Playlist.Name, exported.TrackCount)
		}
		pubResp, pubErr := client.PublishChannelRelease(ctx, &pbv1.PublishChannelReleaseRequest{
			ChannelId:            channelID,
			LocalPath:            exported.Directory,
			ReleaseNotes:         notes,
			RequestProactiveSeed: proactiveSeed,
			SwarmVisibility:      vis,
		})
		if pubErr != nil {
			return EncodeError(fmt.Errorf("library.playlists.shareToGroup publish: %w", pubErr))
		}
		_ = r.Emit("channels.updated", map[string]any{"action": "playlist_shared", "channel_id": channelID})
		return EncodeOK(map[string]any{
			"playlist":         exported.Playlist,
			"manifest_path":    exported.ManifestPath,
			"directory":        exported.Directory,
			"channel_id":       channelID,
			"swarm_visibility": daemon.FormatSwarmVisibility(vis),
			"release_id":       pubResp.GetRelease().GetReleaseId(),
		})
	}

	group, contract, gErr := fetchGroupPolicy(ctx, client, groupID)
	if gErr != nil {
		return EncodeError(fmt.Errorf("library.playlists.shareToGroup: %w", gErr))
	}
	if vis == pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED {
		vis = defaultVisibilityForGroup(group, contract)
	}
	allowed, _, lockReason := allowedVisibilitiesForGroup(group, contract)
	if !visibilityAllowed(vis, allowed) {
		return EncodeError(fmt.Errorf("library.playlists.shareToGroup rejected visibility %s for group %q: %s",
			daemon.FormatSwarmVisibility(vis), group.GetName(), lockReason))
	}

	exported, expErr := libStore.ExportShareablePlaylistManifest(ctx, playlistID, paths.SharedPlaylistsDir)
	if expErr != nil {
		return EncodeError(fmt.Errorf("library.playlists.shareToGroup export: %w", expErr))
	}
	addResp, addErr := client.AddShareMount(ctx, &pbv1.AddShareRequest{
		GroupId:              groupID,
		LocalPath:            exported.Directory,
		Title:                "Playlist: " + exported.Playlist.Name,
		SwarmVisibility:      vis,
		PublicTrackers:       nil,
		GenerateHybrid:       false,
		RequestProactiveSeed: proactiveSeed,
	})
	if addErr != nil {
		return EncodeError(fmt.Errorf("library.playlists.shareToGroup mount: %w", addErr))
	}
	_ = r.Emit("groups.updated", map[string]any{"action": "playlist_shared", "group_id": groupID})
	return EncodeOK(map[string]any{
		"playlist":         exported.Playlist,
		"manifest_path":    exported.ManifestPath,
		"directory":        exported.Directory,
		"group_id":         groupID,
		"swarm_visibility": daemon.FormatSwarmVisibility(vis),
		"mount":            toShareMountDTO(addResp.GetMount()),
	})
}

// ==========================================
// Conversion & Helper Functions
// ==========================================

func findChannelByID(ctx context.Context, client *daemon.Client, channelID string) (*pbv1.ChannelInfo, error) {
	channels, err := client.ListChannels(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, ch := range channels {
		if ch != nil && ch.GetChannel() != nil && ch.GetChannel().GetChannelId() == channelID {
			return ch, nil
		}
	}
	return nil, fmt.Errorf("channel %q not found", channelID)
}

func toGroupSummaryDTO(g *pbv1.GroupSummary, contract *pbv1.GroupContract) GroupSummaryDTO {
	if g == nil {
		return GroupSummaryDTO{}
	}
	allowed, locked, reason := allowedVisibilitiesForGroup(g, contract)
	allowBridge := effectiveGroupAllowBridge(g, contract)
	defVis := daemon.FormatSwarmVisibility(g.GetDefaultSwarmVisibility())
	if contract != nil {
		if cv := daemon.FormatSwarmVisibility(contract.GetDefaultSwarmVisibility()); cv != "" {
			defVis = cv
		}
	}
	if defVis == "" {
		if g.GetTier() == pbv1.GroupTier_GROUP_TIER_PUBLIC {
			defVis = "PUBLIC_OPEN"
		} else {
			defVis = "ISOLATED"
		}
	}
	return GroupSummaryDTO{
		GroupID:                g.GetGroupId(),
		Name:                   g.GetName(),
		Tier:                   daemon.FormatGroupTier(g.GetTier()),
		TierLabel:              daemon.GroupTierLabel(g.GetTier()),
		KeyEpoch:               g.GetKeyEpoch(),
		LocalPoolCapBytes:      g.GetLocalPoolCapBytes(),
		MemberCount:            g.GetMemberCount(),
		EventCount:             g.GetEventCount(),
		ActivePeerCount:        g.GetActivePeerCount(),
		CreatedAt:              g.GetCreatedAt(),
		AllowPublicSwarmBridge: allowBridge,
		DefaultSwarmVisibility: defVis,
		AllowedVisibilities:    allowed,
		VisibilityLocked:       locked,
		VisibilityLockReason:   reason,
	}
}

func toGroupContractDTO(c *pbv1.GroupContract) *GroupContractDTO {
	if c == nil {
		return nil
	}
	return &GroupContractDTO{
		ContractID:                  c.GetContractId(),
		GroupID:                     c.GetGroupId(),
		Version:                     c.GetVersion(),
		EffectiveAt:                 c.GetEffectiveAt(),
		MinPoolStorageBytes:         c.GetMinPoolStorageBytes(),
		AllowProactivePush:          c.GetAllowProactivePush(),
		ProactiveSeedTarget:         c.GetProactiveSeedTarget(),
		MaxProactivePushBytes:       c.GetMaxProactivePushBytes(),
		TargetRedundancyFactor:      c.GetTargetRedundancyFactor(),
		RedundancyWindowHours:       c.GetRedundancyWindowHours(),
		RatioPolicy:                 daemon.FormatRatioPolicy(c.GetRatioPolicy()),
		MinRatioRequired:            c.GetMinRatioRequired(),
		PoolStorageCreditWeight:     c.GetPoolStorageCreditWeight(),
		DefaultRetentionSeconds:     c.GetDefaultRetentionSeconds(),
		MaxPooledReleasesPerChannel: c.GetMaxPooledReleasesPerChannel(),
		EvictionPolicy:              daemon.FormatPoolEvictionPolicy(c.GetEvictionPolicy()),
		EnableStorageAudits:         c.GetEnableStorageAudits(),
		AuditIntervalSeconds:        c.GetAuditIntervalSeconds(),
		MaxMissedAudits:             c.GetMaxMissedAudits(),
		AllowPublicSwarmBridge:      c.GetAllowPublicSwarmBridge(),
		DefaultSwarmVisibility:      daemon.FormatSwarmVisibility(c.GetDefaultSwarmVisibility()),
	}
}

func toPeerAccountingDTO(rec *pbv1.PeerAccountingInfo) PeerAccountingDTO {
	return PeerAccountingDTO{
		GroupID:         rec.GetGroupId(),
		UserID:          rec.GetUserId(),
		BytesUploaded:   rec.GetBytesUploaded(),
		BytesDownloaded: rec.GetBytesDownloaded(),
		GBHoursSeeded:   rec.GetGbHoursSeeded(),
		MissedAudits:    rec.GetMissedAudits(),
		CreditRevoked:   rec.GetCreditRevoked(),
		EffectiveRatio:  rec.GetEffectiveRatio(),
		DownloadAllowed: rec.GetDownloadAllowed(),
		UpdatedAt:       rec.GetUpdatedAt(),
	}
}

func toShareMountDTO(m *pbv1.ShareMountInfo) ShareMountDTO {
	if m == nil {
		return ShareMountDTO{}
	}
	return ShareMountDTO{
		MountID:              m.GetMountId(),
		LocalPath:            m.GetLocalPath(),
		GroupID:              m.GetGroupId(),
		RequestProactiveSeed: m.GetRequestProactiveSeed(),
		SwarmVisibility:      daemon.FormatSwarmVisibility(m.GetSwarmVisibility()),
		InfoHashV2Hex:        m.GetInfoHashV2Hex(),
		InfoHashV1Hex:        m.GetInfoHashV1Hex(),
		LastIndexedAt:        m.GetLastIndexedAt(),
		Origin:               daemon.FormatShareMountOrigin(m.GetOrigin()),
		GlobalShareID:        m.GetGlobalShareId(),
	}
}

func toChannelDTO(ch *pbv1.ChannelInfo, groupMap map[string]*pbv1.GroupSummary, contractMap map[string]*pbv1.GroupContract) ChannelDTO {
	inner := ch.GetChannel()
	if inner == nil {
		return ChannelDTO{}
	}
	boundIDs := append([]string(nil), inner.GetBoundGroupIds()...)
	boundBriefs := make([]BoundGroupBriefDTO, 0, len(boundIDs))
	for _, gid := range boundIDs {
		if g := groupMap[gid]; g != nil {
			boundBriefs = append(boundBriefs, BoundGroupBriefDTO{
				GroupID:                gid,
				Name:                   g.GetName(),
				Tier:                   daemon.FormatGroupTier(g.GetTier()),
				TierLabel:              daemon.GroupTierLabel(g.GetTier()),
				AllowPublicSwarmBridge: effectiveGroupAllowBridge(g, contractMap[gid]),
			})
		} else {
			boundBriefs = append(boundBriefs, BoundGroupBriefDTO{
				GroupID:                gid,
				Name:                   gid,
				Tier:                   "GROUP_TIER_UNSPECIFIED",
				TierLabel:              "Unknown",
				AllowPublicSwarmBridge: false,
			})
		}
	}
	maintainers := make([]string, 0, len(inner.GetMaintainerPubKeys()))
	for _, pk := range inner.GetMaintainerPubKeys() {
		if len(pk) > 0 {
			maintainers = append(maintainers, hex.EncodeToString(pk))
		}
	}
	allowed, locked, reason := allowedVisibilitiesForChannel(boundIDs, groupMap, contractMap)
	return ChannelDTO{
		ChannelID:            inner.GetChannelId(),
		Name:                 inner.GetName(),
		Description:          inner.GetDescription(),
		BoundGroupIDs:        boundIDs,
		BoundGroups:          boundBriefs,
		MaintainerPubKeysHex: maintainers,
		Version:              inner.GetVersion(),
		Subscribed:           ch.GetSubscribed(),
		AutoSeed:             ch.GetAutoSeed(),
		LatestSequence:       ch.GetLatestSequence(),
		AllowedVisibilities:  allowed,
		VisibilityLocked:     locked,
		VisibilityLockReason: reason,
	}
}

func toChannelReleaseDTO(client *daemon.Client, info *pbv1.ChannelReleaseInfo, channelName, groupName string) ChannelReleaseDTO {
	rel := info.GetRelease()
	if rel == nil {
		return ChannelReleaseDTO{}
	}
	manifest := rel.GetManifest()
	groupID := info.GetGroupId()
	maintHex := hex.EncodeToString(rel.GetMaintainerPubKey())
	maintLabel := maintHex
	if len(maintLabel) > 12 {
		maintLabel = maintLabel[:12] + "…"
	}

	dto := ChannelReleaseDTO{
		ReleaseID:            rel.GetReleaseId(),
		ChannelID:            rel.GetChannelId(),
		ChannelName:          channelName,
		GroupID:              groupID,
		GroupName:            groupName,
		SequenceNumber:       rel.GetSequenceNumber(),
		ReleaseNotes:         rel.GetReleaseNotes(),
		RequestProactiveSeed: rel.GetRequestProactiveSeed(),
		PublishedAt:          rel.GetPublishedAt(),
		ExpiresAt:            info.GetExpiresAt(),
		MaintainerPubKeyHex:  maintHex,
		MaintainerLabel:      maintLabel,
		Tracks:               make([]ChannelReleaseTrackDTO, 0),
	}

	if manifest != nil {
		dto.Title = manifest.GetTitle()
		dto.SwarmVisibility = daemon.FormatSwarmVisibility(manifest.GetSwarmVisibility())
		dto.InfoHashV2Hex = hex.EncodeToString(manifest.GetInfoHashV2())
		dto.TotalSizeBytes = manifest.GetTotalSizeBytes()
		dto.FileCount = len(manifest.GetFiles())

		availTier := metadata.AvailabilityPrivateGroup
		if dto.SwarmVisibility == "PUBLIC_OPEN" {
			availTier = metadata.AvailabilityPublicGroup
		}

		for idx, fe := range manifest.GetFiles() {
			if fe == nil || !isAudioFileEntry(fe) {
				continue
			}
			piecesRootHex := hex.EncodeToString(fe.GetPiecesRoot())
			tags := fe.GetTags()

			title := strings.TrimSpace(tags["title"])
			if title == "" {
				base := filepath.Base(fe.GetRelativePath())
				title = strings.TrimSuffix(base, filepath.Ext(base))
			}
			artist := strings.TrimSpace(tags["artist"])
			if artist == "" {
				artist = channelName
				if artist == "" {
					artist = "Unknown Artist"
				}
			}
			album := strings.TrimSpace(tags["album"])
			if album == "" {
				album = manifest.GetTitle()
			}
			trackNum, _ := strconv.Atoi(strings.Split(strings.TrimSpace(tags["track"]), "/")[0])
			if trackNum <= 0 {
				trackNum = idx + 1
			}
			discNum, _ := strconv.Atoi(strings.Split(strings.TrimSpace(tags["disc"]), "/")[0])
			if discNum <= 0 {
				discNum = 1
			}
			durMS, _ := strconv.ParseInt(strings.TrimSpace(tags["duration_ms"]), 10, 64)

			recID := strings.TrimSpace(tags["recording_mbid"])
			if recID == "" && groupID != "" && piecesRootHex != "" {
				recID = "local:track:" + groupID + ":" + piecesRootHex
			}
			streamURL := ""
			if client != nil && groupID != "" && piecesRootHex != "" {
				streamURL = client.BuildStreamURL("", groupID, piecesRootHex)
			}

			dto.Tracks = append(dto.Tracks, ChannelReleaseTrackDTO{
				RecordingMBID:    recID,
				TrackKey:         library.CanonicalTrackKey(recID, artist, title),
				Title:            title,
				ArtistName:       artist,
				AlbumTitle:       album,
				DiscNumber:       discNum,
				TrackNumber:      trackNum,
				DurationMS:       durMS,
				AvailabilityTier: availTier,
				GroupID:          groupID,
				PiecesRootHex:    piecesRootHex,
				InfoHashV2Hex:    dto.InfoHashV2Hex,
				RelativePath:     fe.GetRelativePath(),
				MimeType:         fe.GetMimeType(),
				SizeBytes:        fe.GetSizeBytes(),
				SwarmVisibility:  dto.SwarmVisibility,
				StreamURL:        streamURL,
			})
		}

		sort.SliceStable(dto.Tracks, func(i, j int) bool {
			if dto.Tracks[i].DiscNumber != dto.Tracks[j].DiscNumber {
				return dto.Tracks[i].DiscNumber < dto.Tracks[j].DiscNumber
			}
			if dto.Tracks[i].TrackNumber != dto.Tracks[j].TrackNumber {
				return dto.Tracks[i].TrackNumber < dto.Tracks[j].TrackNumber
			}
			return dto.Tracks[i].RelativePath < dto.Tracks[j].RelativePath
		})
		dto.TrackCount = len(dto.Tracks)
	}
	if dto.Title == "" {
		dto.Title = fmt.Sprintf("Release #%d", dto.SequenceNumber)
	}
	return dto
}

func isAudioFileEntry(fe *pbv1.FileEntry) bool {
	if fe == nil {
		return false
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(fe.GetMimeType())), "audio/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(fe.GetRelativePath())) {
	case ".flac", ".mp3", ".opus", ".ogg", ".oga", ".m4a", ".aac", ".wav", ".wv", ".alac", ".aiff":
		return true
	default:
		return false
	}
}

func decodePubKeyBytes(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty public key")
	}
	if b, err := hex.DecodeString(trimmed); err == nil && len(b) > 0 {
		return b, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) > 0 {
			return b, nil
		}
	}
	return nil, errors.New("expected hex or base64 encoded Ed25519 public key")
}

func cleanNonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func tierSortOrder(tier string) int {
	switch tier {
	case "GROUP_TIER_SELF":
		return 0
	case "GROUP_TIER_DYADIC":
		return 1
	case "GROUP_TIER_PRIVATE":
		return 2
	case "GROUP_TIER_PUBLIC":
		return 3
	default:
		return 4
	}
}
