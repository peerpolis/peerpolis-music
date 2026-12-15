package resolvers

import (
	"context"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	TierLocal        = 1
	TierPrivateGroup = 2
	TierPublicGroup  = 3
	TierExternal     = 4
)

const (
	QualityLossless = "lossless"
	QualityBalanced = "balanced"
	QualityFastest  = "fastest"
)

const (
	FallbackAuto = "auto"
	FallbackAsk  = "ask"
)

const (
	ProviderKindPeerPolis        = "peerpolis"
	ProviderKindHTTPAddon        = "http_addon"
	ProviderKindTorznab          = "torznab"
	ProviderKindSubprocessPlugin = "subprocess_plugin"
	ProviderKindArchive          = "archive_org"
	ProviderKindYouTubeMusic     = "youtube_music"
)

const (
	// DeliveryPeerPolis marks a Tier 1-3 candidate delivered by peerpolisd.
	DeliveryPeerPolis = "peerpolis"
	// DeliverySwarm marks a Tier 4 candidate delivered by the public swarm.
	DeliverySwarm = "swarm"
	// DeliveryDebrid marks a Tier 4 candidate delivered by a Debrid provider.
	DeliveryDebrid = "debrid"
	// DeliveryArchive marks a Tier 4 candidate delivered by Core M20's archive
	// provider; playback opens Core's loopback proxy, never a direct archive URL.
	DeliveryArchive = "archive"
	// DeliveryYouTubeMusic marks a Tier 4 candidate delivered by Core M20.3's
	// YouTube Music provider; playback opens Core's loopback proxy.
	DeliveryYouTubeMusic = "youtube_music"
)

const (
	UsabilityStateUsable = "usable"
	UsabilityStateWeak   = "weak"
)

const (
	DebridStatusCached    = "cached"
	DebridStatusNotCached = "not_cached"
	// DebridStatusUnchecked is a legacy value kept for compatibility with older
	// payloads. UI M33 never emits it and renders it as unknown.
	DebridStatusUnchecked = "unchecked"
	// DebridStatusChecking is the initial state of an album source whose
	// availability is resolved after the list renders (UI M33).
	DebridStatusChecking = "checking"
	// DebridStatusUnknown means no provider gave a usable answer (timeout,
	// auth/transport error, partial answer, or a provider that was not asked).
	// It is never a promise that the content is missing.
	DebridStatusUnknown = "unknown"
	// DebridStatusRateLimited means every provider that was asked refused with a
	// rate limit. The content state is unknown.
	DebridStatusRateLimited = "rate_limited"
	// DebridStatusUnavailable means the release structurally cannot be checked
	// with the configured providers (no provider, unsupported provider, Debrid
	// disabled, v2-only hash).
	DebridStatusUnavailable = "unavailable"
)

// StreamCandidate represents a single audio stream candidate resolved across Tiers 1-4.
type StreamCandidate struct {
	CandidateID      string   `json:"candidate_id"`
	Tier             int      `json:"tier"`
	AvailabilityTier string   `json:"availability_tier"`
	SourceLabel      string   `json:"source_label"`
	ProviderID       string   `json:"provider_id,omitempty"`
	ProviderKind     string   `json:"provider_kind,omitempty"`
	ProviderName     string   `json:"provider_name,omitempty"`
	ProviderPriority int      `json:"provider_priority,omitempty"`
	GroupID          string   `json:"group_id,omitempty"`
	GroupName        string   `json:"group_name,omitempty"`
	Visibility       string   `json:"visibility"`
	InfoHash         string   `json:"info_hash,omitempty"`
	InfoHashV2Hex    string   `json:"info_hash_v2_hex,omitempty"`
	ContentID        string   `json:"content_id,omitempty"`
	PiecesRoot       string   `json:"pieces_root,omitempty"`
	MagnetURI        string   `json:"magnet_uri,omitempty"`
	DownloadURL      string   `json:"download_url,omitempty"`
	Trackers         []string `json:"trackers,omitempty"`
	// AllowedFileIndices (UI M53 / Core M27) carries the selective current-album
	// file allowlist inside a multi-album discography torrent.
	AllowedFileIndices []int32 `json:"allowed_file_indices,omitempty"`
	// InjectedTrackers is the number of managed tracker URLs that survived the
	// strict request cap for this open. Trackers itself stays source-only.
	InjectedTrackers   int                       `json:"injected_trackers,omitempty"`
	FileIndex          *int32                    `json:"file_index,omitempty"`
	StreamURL          string                    `json:"stream_url,omitempty"`
	ReleaseTitle       string                    `json:"release_title,omitempty"`
	FileName           string                    `json:"file_name,omitempty"`
	MimeType           string                    `json:"mime_type,omitempty"`
	Codec              string                    `json:"codec,omitempty"`
	BitrateKbps        int                       `json:"bitrate_kbps,omitempty"`
	SampleRateHz       int                       `json:"sample_rate_hz,omitempty"`
	BitDepth           int                       `json:"bit_depth,omitempty"`
	Channels           int                       `json:"channels,omitempty"`
	QualityProbed      bool                      `json:"quality_probed,omitempty"`
	SizeBytes          uint64                    `json:"size_bytes,omitempty"`
	Seeders            int                       `json:"seeders"`
	Leechers           int                       `json:"leechers"`
	ActivePeers        int                       `json:"active_peers"`
	Complete           bool                      `json:"complete"`
	IsLocal            bool                      `json:"is_local"`
	RequiresInspect    bool                      `json:"requires_inspect,omitempty"`
	ReplayGain         *library.ReplayGainRecord `json:"replaygain,omitempty"`
	RelevanceTier      int                       `json:"relevance_tier,omitempty"`
	RelevanceScore     int                       `json:"relevance_score,omitempty"`
	RelevanceReason    string                    `json:"relevance_reason,omitempty"`
	Score              float64                   `json:"score"`
	Delivery           string                    `json:"delivery,omitempty"`
	DebridProviderID   string                    `json:"debrid_provider_id,omitempty"`
	DebridProviderName string                    `json:"debrid_provider_name,omitempty"`
	DebridProviderKind string                    `json:"debrid_provider_kind,omitempty"`
	DebridStatus       string                    `json:"debrid_status,omitempty"`
	// DebridCloudStatus is the live server-side cache job state for this hash, if any:
	// queued | downloading | ready. It is independent of DebridStatus (instant cache).
	DebridCloudStatus      string `json:"debrid_cloud_status,omitempty"`
	DebridCloudProgressPct int    `json:"debrid_cloud_progress_pct,omitempty"`
	Prefetched             bool   `json:"prefetched,omitempty"`
	// Archive metadata (Client UI M28.1). The direct upstream URL is never
	// stored in the candidate; playback calls Core OpenArchiveStream.
	ArchiveIdentifier string `json:"archive_identifier,omitempty"`
	ArchiveFileName   string `json:"archive_file_name,omitempty"`
	ArchiveTransport  string `json:"archive_transport,omitempty"`
	ArchiveSeedable   bool   `json:"archive_seedable,omitempty"`
	// YouTube Music metadata (Client UI M38 / M50). The upstream CDN URL never leaves
	// core; playback opens Core's loopback HTTP stream via OpenYouTubeStream.
	YouTubeVideoID         string `json:"youtube_video_id,omitempty"`
	YouTubeAlbumID         string `json:"youtube_album_id,omitempty"`
	YouTubeTitle           string `json:"youtube_title,omitempty"`
	YouTubeDurationMS      int64  `json:"youtube_duration_ms,omitempty"`
	YouTubeExpiresAtUnixMS int64  `json:"youtube_expires_at_unix_ms,omitempty"`
	YouTubeVideoType       string `json:"youtube_video_type,omitempty"`
	YouTubeOfficialAlbum   bool   `json:"youtube_official_album,omitempty"`
	// Unified Track Source Cache provenance (UI M50).
	SourceCacheHit  bool   `json:"source_cache_hit,omitempty"`
	SourceCacheKey  string `json:"source_cache_key,omitempty"`
	Usable          bool   `json:"usable,omitempty"`
	UsabilityState  string `json:"usability_state,omitempty"`
	UsabilityReason string `json:"usability_reason,omitempty"`
	// UI Milestone 88: active album download attach and ephemeral preview flags.
	ActiveAlbumDownload    bool   `json:"active_album_download,omitempty"`
	SameSourceAsDownload   bool   `json:"same_source_as_download,omitempty"`
	TransferID             string `json:"transfer_id,omitempty"`
	TemporaryPreview       bool   `json:"temporary_preview,omitempty"`
	TemporaryPreviewReason string `json:"temporary_preview_reason,omitempty"`
	// UI Milestone 89: reciprocal seeding state attached to local/library
	// candidates when Core M44 reports it.
	SeedingActive  bool   `json:"seeding_active,omitempty"`
	UploadedBytes  uint64 `json:"uploaded_bytes,omitempty"`
	SeedLinksCount uint32 `json:"seed_links_count,omitempty"`

	// HTTPSURL and HTTPHeaders are secrets: never serialized, logged or persisted.
	HTTPSURL    string            `json:"-"`
	HTTPHeaders map[string]string `json:"-"`
}

// ProviderError records an isolated per-provider failure during Tier 4 fan-out.
type ProviderError struct {
	ProviderID   string `json:"provider_id"`
	ProviderKind string `json:"provider_kind"`
	ProviderName string `json:"provider_name"`
	Error        string `json:"error"`
	HTTPStatus   int    `json:"http_status,omitempty"`
}

// ProviderHTTPError carries a numeric HTTP status from one Tier 4 provider.
// Provider clients wrap non-2xx responses in this type so the prefetch scheduler can
// apply 429/503 backoff without parsing free-form error text.
type ProviderHTTPError struct {
	Status int
	Err    error
}

func (e *ProviderHTTPError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "provider HTTP error"
}

func (e *ProviderHTTPError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ProviderTestResult captures diagnostic output for a single provider during addons.test.
type ProviderTestResult struct {
	ProviderID   string            `json:"provider_id"`
	ProviderKind string            `json:"provider_kind"`
	ProviderName string            `json:"provider_name"`
	DurationMS   int64             `json:"duration_ms"`
	Candidates   []StreamCandidate `json:"candidates"`
	Error        string            `json:"error,omitempty"`
}

// ResolveOptions tunes stream ranking, fallback behavior, and candidate limits.
type ResolveOptions struct {
	QualityProfile        string   `json:"quality_profile,omitempty"` // "lossless", "balanced", "fastest"
	PreferredGroupIDs     []string `json:"preferred_group_ids,omitempty"`
	MaxCandidates         int      `json:"max_candidates,omitempty"`
	IncludeExternal       *bool    `json:"include_external,omitempty"`
	PreferPeerPolisGroups *bool    `json:"prefer_peerpolis_groups,omitempty"`
	SourceOrder           []string `json:"source_order,omitempty"`
	MinTorrentSeeders     int      `json:"min_torrent_seeders,omitempty"`
	AllowWeakTorrents     bool     `json:"allow_weak_torrents,omitempty"`
	ForceYouTube          bool     `json:"force_youtube,omitempty"`
	// TemporaryPreviewFallback requests an ephemeral YouTube Music preview when
	// playback attached to an active album download stalls at startup (UI M88).
	TemporaryPreviewFallback bool `json:"temporary_preview_fallback,omitempty"`
	// OnlyProviderKinds restricts the external fan-out to these provider kinds
	// (used by source-affinity prefetch so it never searches other sources).
	OnlyProviderKinds      []string      `json:"only_provider_kinds,omitempty"`
	BypassTrackSourceCache bool          `json:"bypass_track_source_cache,omitempty"`
	ExternalFallbackMode   string        `json:"external_fallback_mode,omitempty"` // "auto" or "ask"
	ProviderTimeout        time.Duration `json:"-"`
	// WarmFirst consumes a live prefetched candidate before the Tier 4 fan-out.
	// Internal only: never accepted from JSON.
	WarmFirst bool `json:"-"`
	// Progress receives additive phase events for the interactive stream.resolve
	// handler. Nil for background callers (prefetch, album warmup, tests).
	Progress func(ResolveProgress) `json:"-"`
	// PreferredPinID/PreferredContentID honor an explicit local-version choice
	// made in the file inspector (UI M75.1). Empty means normal ranking.
	PreferredPinID     string `json:"preferred_pin_id,omitempty"`
	PreferredContentID string `json:"preferred_content_id,omitempty"`
}

// ResolvePhase identifies one progressive phase of a stream resolve.
type ResolvePhase string

const (
	ResolvePhaseLocal        ResolvePhase = "local"
	ResolvePhaseProvider     ResolvePhase = "provider"
	ResolvePhaseExternalDone ResolvePhase = "external_done"
	ResolvePhaseCanceled     ResolvePhase = "canceled"
	ResolvePhaseTimeout      ResolvePhase = "timeout"
)

// ProviderProgress describes one external provider inside a progress event.
type ProviderProgress struct {
	ID         string `json:"id"`
	Kind       string `json:"kind,omitempty"`
	Name       string `json:"name,omitempty"`
	Priority   int    `json:"priority,omitempty"`
	State      string `json:"state"` // ok | error | timeout | skipped
	Candidates int    `json:"candidate_count"`
	ErrorCode  string `json:"error_code,omitempty"` // timeout | unavailable | failed
	ElapsedMS  int64  `json:"elapsed_ms"`
}

// ResolveProgress is one additive event emitted while Resolve is running. The
// app layer adds the resolve token, sequence and counts; the resolver only
// reports what it has found so far.
type ResolveProgress struct {
	Phase             ResolvePhase
	Provider          *ProviderProgress
	Candidates        []StreamCandidate
	ExternalPhase     string // pending | running | done | skipped
	ExternalAvailable bool
	ExternalQueried   bool
	LocalPlayable     bool
	ProvidersTotal    int
	ProvidersDone     int
	ProvidersFailed   int
	ElapsedMS         int64
}

// ResolveResult is the structured payload returned by stream.resolve.
type ResolveResult struct {
	Best                   *StreamCandidate  `json:"best,omitempty"`
	Candidates             []StreamCandidate `json:"candidates"`
	DaemonConnected        bool              `json:"daemon_connected"`
	ExternalAvailable      bool              `json:"external_available"`
	ExternalQueried        bool              `json:"external_queried"`
	ExternalFallbackNeeded bool              `json:"external_fallback_needed"`
	// UI Milestone 29: the effective external-fallback mode and whether the local
	// phase produced a candidate that can start now. The client uses these to gate
	// its one-shot post-failure external phase without re-reading settings.
	ExternalMode             string          `json:"external_mode,omitempty"`
	LocalPlayable            bool            `json:"local_playable"`
	ExternalAutoDecision     string          `json:"external_auto_decision,omitempty"`
	ExternalSupportsLiveOpen bool            `json:"external_supports_live_open"`
	OfflineMode              bool            `json:"offline_mode,omitempty"`
	EffectiveQualityProfile  string          `json:"effective_quality_profile,omitempty"`
	SourceOrderApplied       []string        `json:"source_order_applied,omitempty"`
	OrderingSummary          string          `json:"ordering_summary,omitempty"`
	ProviderErrors           []ProviderError `json:"provider_errors,omitempty"`
	Warning                  string          `json:"warning,omitempty"`
	Prefetch                 *PrefetchWarm   `json:"prefetch,omitempty"`
	// UI Milestone 35: progressive resolve correlation and completion state.
	ResolveToken string `json:"resolve_token,omitempty"`
	Complete     bool   `json:"complete"`
	// UI Milestone 60: partial/timeout truth for the interactive track budget.
	Partial                bool             `json:"partial,omitempty"`
	TimedOut               bool             `json:"timed_out,omitempty"`
	DeadlineMS             int64            `json:"deadline_ms,omitempty"`
	TimingsMS              map[string]int64 `json:"timings_ms,omitempty"`
	YouTubeQueried         bool             `json:"youtube_queried,omitempty"`
	YouTubeCapabilityState string           `json:"youtube_capability_state,omitempty"`
	YouTubeCapabilityHint  string           `json:"youtube_capability_hint,omitempty"`
	WeakFallbackOnly       bool             `json:"weak_fallback_only,omitempty"`
	TrackSourceCacheHit    bool             `json:"track_source_cache_hit,omitempty"`
	// UI Milestone 63: one search window across every enabled provider. Fallback
	// is the highest-ranked usable YouTube Music candidate from that window and is
	// what the play path may hedge to; StopReason explains why the pass ended.
	Fallback         *StreamCandidate `json:"fallback,omitempty"`
	StopReason       string           `json:"stop_reason,omitempty"`
	MaxSilenceMS     int64            `json:"max_silence_ms,omitempty"`
	FirstCandidateMS int64            `json:"first_candidate_ms,omitempty"`
	FirstPlayableMS  int64            `json:"first_playable_ms,omitempty"`
}

// UI Milestone 63 stop reasons. The client never derives playback state from
// "complete": an early answer is not a timeout, and a skipped pass is not a
// failure.
const (
	ResolveStopComplete = "complete"
	ResolveStopSkipped  = "skipped"
	ResolveStopDeadline = "deadline"
	ResolveStopCanceled = "canceled"
)

// OfflinePinLookup abstracts SQLite offline_pins lookup for Tier 1 zero-network playback.
type OfflinePinLookup interface {
	FindPinnedTrack(ctx context.Context, trackKey, recordingMBID, artist, title string) (*library.OfflinePin, bool, error)
}

// PreferredOfflinePinLookup is the optional seam used when the user explicitly
// chose one local version of a track. The reference was produced by the core, so
// it is an identity, never a path.
type PreferredOfflinePinLookup interface {
	FindPinnedTrackByID(ctx context.Context, pinID string) (*library.OfflinePin, bool, error)
	FindPinnedTrackByContentID(ctx context.Context, contentID, trackKey, recordingMBID, artist, title string) (*library.OfflinePin, bool, error)
}

// ManagedTrackerProvider is the narrow read seam for enabled managed trackers.
// The app-side adapter reads live tracker settings, so preference changes take
// effect without another resolver setter. It must return only public, enabled,
// user-approved trackers (never private or non-public hosts).
type ManagedTrackerProvider interface {
	EnabledOpenTrackers(ctx context.Context, limit int) ([]string, error)
}

// TrackerObserver receives one deduplicated observation batch per resolver flow.
// Origins are derived from where the sighting was resolved (magnet, metainfo,
// inspect). The observer must never log or echo the raw URLs.
type TrackerObserver interface {
	ObserveTrackers(ctx context.Context, sightings []library.TrackerSighting) error
}

// OpenCandidateResult is returned by stream.openCandidate once a stream URL is ready.
type OpenCandidateResult struct {
	Candidate       StreamCandidate `json:"candidate"`
	TorrentName     string          `json:"torrent_name,omitempty"`
	MatchedFilePath string          `json:"matched_file_path,omitempty"`
	MatchedScore    float64         `json:"matched_score,omitempty"`
	AttemptedCount  int             `json:"attempted_count,omitempty"`
	// UI Milestone 63: true when the direct-playback fallback won the hedge race.
	HedgeUsed   bool   `json:"hedge_used,omitempty"`
	HedgeReason string `json:"hedge_reason,omitempty"`
}

// ExternalTorrentBridge abstracts peerpolisd's external public BitTorrent RPCs
// (strictly publicClient with NoUpload=false) so StreamResolver stays 100% mock-testable.
type ExternalTorrentBridge interface {
	SupportsExternalStreams() bool
	InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error)
	OpenExternalPublicStream(ctx context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error)
}

// ArchiveBridge is implemented by daemon.Client for Core M20 archive search and
// loopback stream opening. Optional so existing mocks keep compiling.
type ArchiveBridge interface {
	SupportsArchive() bool
	SearchArchive(ctx context.Context, req *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error)
	GetArchiveItem(ctx context.Context, identifier string) (*pbv1.GetArchiveItemResponse, error)
	OpenArchiveStream(ctx context.Context, req *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error)
}

// YouTubeBridge is implemented by daemon.Client for Core M20.3 YouTube Music
// search, album lookup, and loopback stream opening. Optional so existing
// mocks keep compiling.
type YouTubeBridge interface {
	SupportsYouTube() bool
	ProbeYouTube(ctx context.Context, req *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error)
	SearchYouTube(ctx context.Context, req *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error)
	GetYouTubeAlbum(ctx context.Context, req *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error)
	OpenYouTubeStream(ctx context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error)
}

// DebridStreamBridge is implemented by daemon.Client for Debrid-to-swarm handoff.
// It is optional so existing ExternalTorrentBridge mocks keep compiling.
type DebridStreamBridge interface {
	SupportsDebridStreams() bool
	OpenDebridPublicStream(ctx context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error)
}

// ExternalResolver represents a single configured Tier 4 stream provider
// (Stremio HTTP addon, Torznab indexer, or local subprocess search plugin).
type ExternalResolver interface {
	ID() string
	Kind() string
	Name() string
	Priority() int
	Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) ([]StreamCandidate, error)
}

// ExternalProviderLoader dynamically constructs active Tier 4 providers from persisted config.
type ExternalProviderLoader interface {
	LoadExternalResolvers(ctx context.Context) ([]ExternalResolver, error)
}

// TorrentFile is a pure-Go representation of a file inside a multi-file external torrent.
type TorrentFile struct {
	FileIndex int32  `json:"file_index"`
	Path      string `json:"path"`
	SizeBytes uint64 `json:"size_bytes"`
}

// TrackMatchBreakdown explains the score components assigned by TrackMatcher.
type TrackMatchBreakdown struct {
	TitleScore  float64 `json:"title_score"`
	TrackScore  float64 `json:"track_score"`
	AlbumScore  float64 `json:"album_score"`
	CodecScore  float64 `json:"codec_score"`
	DiscPenalty float64 `json:"disc_penalty,omitempty"`
}

// TrackMatchResult is the winning audio file selected by TrackMatcher.
type TrackMatchResult struct {
	FileIndex int32               `json:"file_index"`
	Path      string              `json:"path"`
	SizeBytes uint64              `json:"size_bytes"`
	Codec     string              `json:"codec"`
	Score     float64             `json:"score"`
	Breakdown TrackMatchBreakdown `json:"breakdown"`
}
