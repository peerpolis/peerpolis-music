package daemon

import (
	"log/slog"
	"time"

	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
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
	LastError             string `json:"last_error,omitempty"`
	UpdatedAtUnixMS       int64  `json:"updated_at_unix_ms"`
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
	ReleaseID      string `json:"release_id"`
	ChannelID      string `json:"channel_id"`
	GroupID        string `json:"group_id"`
	SequenceNumber uint64 `json:"sequence_number"`
	Title          string `json:"title,omitempty"`
	ReleaseNotes   string `json:"release_notes,omitempty"`
	PublishedAt    int64  `json:"published_at"`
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
	GroupID        string                 `json:"group_id,omitempty"`
	Timestamp      int64                  `json:"timestamp"`
	StreamURLs     []string               `json:"stream_urls,omitempty"`
	GroupEvent     *GroupEventSummary     `json:"group_event,omitempty"`
	ChannelRelease *ChannelReleaseSummary `json:"channel_release,omitempty"`
	SwarmStatus    *SwarmStatusSummary    `json:"swarm_status,omitempty"`
}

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
	case pbv1.WatchEventKind_WATCH_EVENT_KIND_SWARM_PROGRESS:
		payload.Kind = "swarm_progress"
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
		}
		payload.GroupEvent = rec
	}

	if cr := ev.GetChannelRelease(); cr != nil {
		rel := &ChannelReleaseSummary{
			GroupID: cr.GetGroupId(),
		}
		if inner := cr.GetRelease(); inner != nil {
			rel.ReleaseID = inner.GetReleaseId()
			rel.ChannelID = inner.GetChannelId()
			rel.SequenceNumber = inner.GetSequenceNumber()
			rel.ReleaseNotes = inner.GetReleaseNotes()
			rel.PublishedAt = inner.GetPublishedAt()
			if m := inner.GetManifest(); m != nil {
				rel.Title = m.GetTitle()
			}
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
