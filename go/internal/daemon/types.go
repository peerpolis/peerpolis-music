package daemon

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	StateDisconnected = "disconnected"
	StateConnecting   = "connecting"
	StateConnected    = "connected"
	StateReconnecting = "reconnecting"
)

// EventHandler delivers live daemon connection status and WatchEvents payloads.
type EventHandler func(eventType string, payload any)

// ClientOptions configures the PeerPolis daemon gRPC client.
type ClientOptions struct {
	GRPCAddr              string
	StreamBaseURLOverride string
	Discoverer            func() []string
	ContextDialer         func(context.Context, string) (net.Conn, error)
	InitialBackoff        time.Duration
	MaxBackoff            time.Duration
	DialCheckTimeout      time.Duration
	SwarmPollIntervalMS   uint32
	OnEvent               EventHandler
	Logger                *slog.Logger
}

// DaemonStatus is the JSON-serializable live status of the peerpolisd connection.
type DaemonStatus struct {
	State                 string `json:"state"`
	Connected             bool   `json:"connected"`
	GRPCAddr              string `json:"grpc_addr"`
	StreamBaseURL         string `json:"http_stream_base_url,omitempty"`
	StreamBaseURLOverride string `json:"stream_base_url_override,omitempty"`
	Version               string `json:"version,omitempty"`
	UptimeSeconds         int64  `json:"uptime_seconds,omitempty"`
	UserID                string `json:"user_id,omitempty"`
	NodePeerID            string `json:"node_peer_id,omitempty"`
	DeviceName            string `json:"device_name,omitempty"`
	GroupCount            uint32 `json:"group_count"`
	ActivePrivateSwarms   uint32 `json:"active_private_swarms"`
	ActivePublicSwarms    uint32 `json:"active_public_swarms"`
	// TrackerGroupMergeGuard reports that the connected peerpolisd applies
	// request-supplied trackers only when it creates a new external swarm, so a
	// managed-tracker request cannot merge into an existing group-owned torrent.
	TrackerGroupMergeGuard bool                `json:"tracker_group_merge_guard"`
	LastError              string              `json:"last_error,omitempty"`
	UpdatedAtUnixMS        int64               `json:"updated_at_unix_ms"`
	Capabilities           Capabilities        `json:"capabilities"`
	CapabilityMessages     map[string]string   `json:"capability_messages,omitempty"`
	Compatibility          DaemonCompatibility `json:"compatibility"`
	// RemoteControl is the Core M35 console status (UI M70 reads it to decide
	// whether a player may attach). Nil when the daemon predates it.
	RemoteControl *RemoteControlStatus `json:"remote_control,omitempty"`
}

// RemoteControlStatus is the redacted console status exposed by GetNodeStatus.
type RemoteControlStatus struct {
	Enabled             bool     `json:"enabled"`
	Bind                string   `json:"bind,omitempty"`
	LANURLs             []string `json:"lan_urls,omitempty"`
	TLSEnabled          bool     `json:"tls_enabled"`
	LANExposed          bool     `json:"lan_exposed"`
	PlayersOnline       uint32   `json:"players_online"`
	PlayerCommandsTotal uint64   `json:"player_commands_total"`
}

// GroupEventSummary is the JSON projection of a WatchEvent group_event.
type GroupEventSummary struct {
	EventID      string `json:"event_id"`
	GroupID      string `json:"group_id"`
	EventType    string `json:"event_type"`
	AuthorUserID string `json:"author_user_id"`
	Timestamp    int64  `json:"timestamp"`
	IsHead       bool   `json:"is_head"`
}

// ChannelReleaseSummary is the JSON projection of a WatchEvent channel_release.
type ChannelReleaseSummary struct {
	ReleaseID            string `json:"release_id"`
	ChannelID            string `json:"channel_id"`
	GroupID              string `json:"group_id"`
	SequenceNumber       uint64 `json:"sequence_number"`
	Title                string `json:"title,omitempty"`
	ReleaseNotes         string `json:"release_notes,omitempty"`
	RequestProactiveSeed bool   `json:"request_proactive_seed"`
	SwarmVisibility      string `json:"swarm_visibility,omitempty"`
	MaintainerPubKeyHex  string `json:"maintainer_pub_key_hex,omitempty"`
	FileCount            int    `json:"file_count,omitempty"`
	ExpiresAt            int64  `json:"expires_at,omitempty"`
	PublishedAt          int64  `json:"published_at"`
}

// SwarmStatusSummary is the JSON projection of pbv1.SwarmStatus.
type SwarmStatusSummary struct {
	GroupID          string `json:"group_id"`
	InfoHashV2Hex    string `json:"info_hash_v2_hex"`
	InfoHashV1Hex    string `json:"info_hash_v1_hex,omitempty"`
	SwarmVisibility  string `json:"swarm_visibility"`
	ClientPlane      string `json:"client_plane"`
	TotalBytes       uint64 `json:"total_bytes"`
	CompletedBytes   uint64 `json:"completed_bytes"`
	ActivePeers      uint32 `json:"active_peers"`
	ConnectedSeeders uint32 `json:"connected_seeders"`
	IsSeeding        bool   `json:"is_seeding"`
	Complete         bool   `json:"complete"`
	BytesUploaded    uint64 `json:"bytes_uploaded"`
	BytesDownloaded  uint64 `json:"bytes_downloaded"`
}

// WatchEventPayload is emitted as the "daemon.event" push event payload.
type WatchEventPayload struct {
	Kind           string                 `json:"kind"`
	EventType      string                 `json:"event_type,omitempty"`
	GroupID        string                 `json:"group_id,omitempty"`
	Timestamp      int64                  `json:"timestamp"`
	StreamURLs     []string               `json:"stream_urls,omitempty"`
	GroupEvent     *GroupEventSummary     `json:"group_event,omitempty"`
	ChannelRelease *ChannelReleaseSummary `json:"channel_release,omitempty"`
	SwarmStatus    *SwarmStatusSummary    `json:"swarm_status,omitempty"`
}

// Storage lease_type integer codes from PeerPolis core storage_leases schema.
const (
	LeaseTypeUserPin         uint32 = 0
	LeaseTypeProactivePool   uint32 = 1
	LeaseTypeRedundancyHeal  uint32 = 2
	LeaseTypeChannelAutoSeed uint32 = 3
	LeaseTypeSelfBackup      uint32 = 4
)

// FormatSwarmVisibility maps pbv1.SwarmVisibility to its canonical badge string.
func FormatSwarmVisibility(v pbv1.SwarmVisibility) string {
	switch v {
	case pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED:
		return "ISOLATED"
	case pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL:
		return "HYBRID_RECIPROCAL"
	case pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN:
		return "PUBLIC_OPEN"
	default:
		return ""
	}
}

// ParseSwarmVisibility parses canonical badge strings or proto enum names into pbv1.SwarmVisibility.
func ParseSwarmVisibility(raw string) (pbv1.SwarmVisibility, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "":
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED, nil
	case "ISOLATED", "SWARM_VISIBILITY_ISOLATED":
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED, nil
	case "HYBRID_RECIPROCAL", "HYBRID", "SWARM_VISIBILITY_HYBRID_RECIPROCAL":
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL, nil
	case "PUBLIC_OPEN", "PUBLIC", "SWARM_VISIBILITY_PUBLIC_OPEN":
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN, nil
	default:
		return pbv1.SwarmVisibility_SWARM_VISIBILITY_UNSPECIFIED, fmt.Errorf("unsupported swarm visibility %q", raw)
	}
}

// FormatGroupTier maps pbv1.GroupTier to its canonical proto enum name.
func FormatGroupTier(t pbv1.GroupTier) string {
	switch t {
	case pbv1.GroupTier_GROUP_TIER_SELF:
		return "GROUP_TIER_SELF"
	case pbv1.GroupTier_GROUP_TIER_DYADIC:
		return "GROUP_TIER_DYADIC"
	case pbv1.GroupTier_GROUP_TIER_PRIVATE:
		return "GROUP_TIER_PRIVATE"
	case pbv1.GroupTier_GROUP_TIER_PUBLIC:
		return "GROUP_TIER_PUBLIC"
	default:
		return "GROUP_TIER_UNSPECIFIED"
	}
}

// GroupTierLabel maps pbv1.GroupTier to a concise UI display label.
func GroupTierLabel(t pbv1.GroupTier) string {
	switch t {
	case pbv1.GroupTier_GROUP_TIER_SELF:
		return "Self / Tier 0"
	case pbv1.GroupTier_GROUP_TIER_DYADIC:
		return "Dyadic / Tier 1"
	case pbv1.GroupTier_GROUP_TIER_PRIVATE:
		return "Private / Tier N"
	case pbv1.GroupTier_GROUP_TIER_PUBLIC:
		return "Public"
	default:
		return "Unknown"
	}
}

// ParseGroupTier parses proto enum names or short aliases into pbv1.GroupTier.
func ParseGroupTier(raw string) (pbv1.GroupTier, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "GROUP_TIER_SELF", "SELF", "TIER_0", "TIER0":
		return pbv1.GroupTier_GROUP_TIER_SELF, nil
	case "GROUP_TIER_DYADIC", "DYADIC", "TIER_1", "TIER1":
		return pbv1.GroupTier_GROUP_TIER_DYADIC, nil
	case "GROUP_TIER_PRIVATE", "PRIVATE", "TIER_N", "TIERN":
		return pbv1.GroupTier_GROUP_TIER_PRIVATE, nil
	case "GROUP_TIER_PUBLIC", "PUBLIC":
		return pbv1.GroupTier_GROUP_TIER_PUBLIC, nil
	default:
		return pbv1.GroupTier_GROUP_TIER_UNSPECIFIED, fmt.Errorf("unsupported group tier %q", raw)
	}
}

// FormatGroupRole maps pbv1.GroupRole to a readable role badge string.
func FormatGroupRole(r pbv1.GroupRole) string {
	switch r {
	case pbv1.GroupRole_GROUP_ROLE_ADMIN:
		return "ADMIN"
	case pbv1.GroupRole_GROUP_ROLE_PUBLISHER:
		return "PUBLISHER"
	case pbv1.GroupRole_GROUP_ROLE_MEMBER:
		return "MEMBER"
	default:
		return "UNSPECIFIED"
	}
}

// FormatRatioPolicy maps pbv1.RatioPolicy to its canonical label.
func FormatRatioPolicy(p pbv1.RatioPolicy) string {
	switch p {
	case pbv1.RatioPolicy_RATIO_POLICY_FREELEECH:
		return "FREELEECH"
	case pbv1.RatioPolicy_RATIO_POLICY_SOFT_RECIPROCITY:
		return "SOFT_RECIPROCITY"
	case pbv1.RatioPolicy_RATIO_POLICY_STRICT_RATIO:
		return "STRICT_RATIO"
	default:
		return "FREELEECH"
	}
}

// FormatPoolEvictionPolicy maps pbv1.PoolEvictionPolicy to its canonical label.
func FormatPoolEvictionPolicy(p pbv1.PoolEvictionPolicy) string {
	switch p {
	case pbv1.PoolEvictionPolicy_POOL_EVICTION_TTL_THEN_LRU:
		return "TTL_THEN_LRU"
	case pbv1.PoolEvictionPolicy_POOL_EVICTION_TTL_THEN_OLDEST:
		return "TTL_THEN_OLDEST"
	case pbv1.PoolEvictionPolicy_POOL_EVICTION_LOWEST_DEMAND:
		return "LOWEST_DEMAND"
	default:
		return "TTL_THEN_LRU"
	}
}

// FormatLeaseType maps StorageLeaseInfo.lease_type uint32 values to canonical PeerPolis lease labels.
func FormatLeaseType(leaseType uint32) string {
	switch leaseType {
	case LeaseTypeUserPin:
		return "USER_PIN"
	case LeaseTypeProactivePool:
		return "PROACTIVE_POOL"
	case LeaseTypeRedundancyHeal:
		return "REDUNDANCY_HEAL"
	case LeaseTypeChannelAutoSeed:
		return "CHANNEL_AUTO_SEED"
	case LeaseTypeSelfBackup:
		return "SELF_BACKUP"
	default:
		return fmt.Sprintf("UNKNOWN_%d", leaseType)
	}
}

// ParseLeaseType parses an optional string lease type filter into ListPoolLeasesRequest.lease_type (-1 for all).
func ParseLeaseType(raw string) (int32, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", "ALL", "-1":
		return -1, nil
	case "USER_PIN", "0":
		return int32(LeaseTypeUserPin), nil
	case "PROACTIVE_POOL", "1":
		return int32(LeaseTypeProactivePool), nil
	case "REDUNDANCY_HEAL", "2":
		return int32(LeaseTypeRedundancyHeal), nil
	case "CHANNEL_AUTO_SEED", "3":
		return int32(LeaseTypeChannelAutoSeed), nil
	case "SELF_BACKUP", "4":
		return int32(LeaseTypeSelfBackup), nil
	default:
		return -1, fmt.Errorf("unsupported storage lease type %q", raw)
	}
}

func watchEventToPayload(ev *pbv1.WatchEvent) WatchEventPayload {
	if ev == nil {
		return WatchEventPayload{Kind: "unspecified"}
	}
	payload := WatchEventPayload{
		GroupID:    ev.GetGroupId(),
		Timestamp:  ev.GetTimestamp(),
		StreamURLs: append([]string(nil), ev.GetStreamUrls()...),
	}
	switch ev.GetKind() {
	case pbv1.WatchEventKind_WATCH_EVENT_KIND_GROUP_EVENT:
		payload.Kind = "group_event"
	case pbv1.WatchEventKind_WATCH_EVENT_KIND_CHANNEL_RELEASE:
		payload.Kind = "channel_release"
		payload.EventType = "CHANNEL_RELEASE"
	case pbv1.WatchEventKind_WATCH_EVENT_KIND_SWARM_PROGRESS:
		payload.Kind = "swarm_progress"
		payload.EventType = "SWARM_PROGRESS"
	default:
		payload.Kind = "unspecified"
	}

	if ge := ev.GetGroupEvent(); ge != nil {
		rec := &GroupEventSummary{
			AuthorUserID: ge.GetAuthorUserId(),
			IsHead:       ge.GetIsHead(),
		}
		if inner := ge.GetEvent(); inner != nil {
			rec.EventID = inner.GetEventId()
			rec.GroupID = inner.GetGroupId()
			rec.EventType = inner.GetEventType()
			rec.Timestamp = inner.GetTimestamp()
			if rec.EventType != "" {
				payload.EventType = rec.EventType
			}
		}
		payload.GroupEvent = rec
	}

	if cr := ev.GetChannelRelease(); cr != nil {
		rel := &ChannelReleaseSummary{
			GroupID:   cr.GetGroupId(),
			ExpiresAt: cr.GetExpiresAt(),
		}
		if inner := cr.GetRelease(); inner != nil {
			rel.ReleaseID = inner.GetReleaseId()
			rel.ChannelID = inner.GetChannelId()
			rel.SequenceNumber = inner.GetSequenceNumber()
			rel.ReleaseNotes = inner.GetReleaseNotes()
			rel.RequestProactiveSeed = inner.GetRequestProactiveSeed()
			rel.PublishedAt = inner.GetPublishedAt()
			if len(inner.GetMaintainerPubKey()) > 0 {
				rel.MaintainerPubKeyHex = hex.EncodeToString(inner.GetMaintainerPubKey())
			}
			if m := inner.GetManifest(); m != nil {
				rel.Title = m.GetTitle()
				rel.SwarmVisibility = FormatSwarmVisibility(m.GetSwarmVisibility())
				rel.FileCount = len(m.GetFiles())
			}
		}
		if payload.EventType == "" {
			payload.EventType = "CHANNEL_RELEASE"
		}
		payload.ChannelRelease = rel
	}

	if sw := ev.GetSwarmStatus(); sw != nil {
		payload.SwarmStatus = &SwarmStatusSummary{
			GroupID:          sw.GetGroupId(),
			InfoHashV2Hex:    sw.GetInfoHashV2Hex(),
			InfoHashV1Hex:    sw.GetInfoHashV1Hex(),
			SwarmVisibility:  FormatSwarmVisibility(sw.GetSwarmVisibility()),
			ClientPlane:      sw.GetClientPlane(),
			TotalBytes:       sw.GetTotalBytes(),
			CompletedBytes:   sw.GetCompletedBytes(),
			ActivePeers:      sw.GetActivePeers(),
			ConnectedSeeders: sw.GetConnectedSeeders(),
			IsSeeding:        sw.GetIsSeeding(),
			Complete:         sw.GetComplete(),
			BytesUploaded:    sw.GetBytesUploaded(),
			BytesDownloaded:  sw.GetBytesDownloaded(),
		}
	}

	return payload
}
