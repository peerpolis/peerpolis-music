package resolvers

import (
	"context"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	TierLocal        = 1
	TierPrivateGroup = 2
	TierPublicGroup  = 3
	TierExternal     = 4 // Reserved for UI Milestone 3 external addons/plugins
)

const (
	QualityLossless = "lossless"
	QualityBalanced = "balanced"
	QualityFastest  = "fastest"
)

// StreamCandidate represents a single playable audio stream resolved across Tiers 1-3
// (and Tier 4 external plugins in UI Milestone 3).
type StreamCandidate struct {
	Tier             int     `json:"tier"`
	AvailabilityTier string  `json:"availability_tier"`
	SourceLabel      string  `json:"source_label"`
	GroupID          string  `json:"group_id,omitempty"`
	GroupName        string  `json:"group_name,omitempty"`
	Visibility       string  `json:"visibility"`
	InfoHashV2Hex    string  `json:"info_hash_v2_hex,omitempty"`
	PiecesRoot       string  `json:"pieces_root,omitempty"`
	StreamURL        string  `json:"stream_url"`
	FileName         string  `json:"file_name,omitempty"`
	MimeType         string  `json:"mime_type,omitempty"`
	Codec            string  `json:"codec,omitempty"`
	BitrateKbps      int     `json:"bitrate_kbps,omitempty"`
	SizeBytes        uint64  `json:"size_bytes,omitempty"`
	Seeders          int     `json:"seeders"`
	ActivePeers      int     `json:"active_peers"`
	Complete         bool    `json:"complete"`
	IsLocal          bool    `json:"is_local"`
	Score            float64 `json:"score"`
}

// ResolveOptions tunes stream ranking and candidate limits.
type ResolveOptions struct {
	QualityProfile    string   `json:"quality_profile,omitempty"` // "lossless", "balanced", "fastest"
	PreferredGroupIDs []string `json:"preferred_group_ids,omitempty"`
	MaxCandidates     int      `json:"max_candidates,omitempty"`
}

// ResolveResult is the structured payload returned by stream.resolve.
type ResolveResult struct {
	Best            *StreamCandidate  `json:"best,omitempty"`
	Candidates      []StreamCandidate `json:"candidates"`
	DaemonConnected bool              `json:"daemon_connected"`
	Warning         string            `json:"warning,omitempty"`
}

// ExternalResolver is the clean Tier 4 extension point implemented in UI Milestone 3
// (Stremio HTTP addons, Torznab indexers, and local subprocess search plugins).
// No Tier 4 providers are wired in UI Milestone 2.
type ExternalResolver interface {
	Name() string
	Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) ([]StreamCandidate, error)
}
