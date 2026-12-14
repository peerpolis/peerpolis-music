package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultPairingTTLSeconds int64 = 300
	maxPairingTTLSeconds     int64 = 1800
	bip39ExpectedWordCount         = 24
)

// ==========================================
// UI Milestone 8 JSON Request / Response DTOs
// ==========================================

type IdentityPairingCreateRequest struct {
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
}

type IdentityPairingJoinRequest struct {
	PairingURI string `json:"pairing_uri"`
	DeviceName string `json:"device_name,omitempty"`
}

type IdentityPairingConfirmRequest struct {
	SessionID   string `json:"session_id"`
	Accept      bool   `json:"accept"`
	ExpectedSAS string `json:"expected_sas,omitempty"`
}

type IdentityPairingStatusRequest struct {
	SessionID string `json:"session_id"`
}

type PairingSessionDTO struct {
	SessionID        string `json:"session_id"`
	Role             string `json:"role"`
	State            string `json:"state"`
	PairingURI       string `json:"pairing_uri,omitempty"`
	QRASCII          string `json:"qr_ascii,omitempty"`
	QRPNGDataURI     string `json:"qr_png_data_uri,omitempty"`
	SASNumeric       string `json:"sas_numeric,omitempty"`
	SASWords         string `json:"sas_words,omitempty"`
	LocalDeviceName  string `json:"local_device_name,omitempty"`
	PeerDeviceName   string `json:"peer_device_name,omitempty"`
	PeerDeviceID     string `json:"peer_device_id,omitempty"`
	ExpiresAt        int64  `json:"expires_at,omitempty"`
	Error            string `json:"error,omitempty"`
	IssuedDeviceID   string `json:"issued_device_id,omitempty"`
	IssuedDeviceName string `json:"issued_device_name,omitempty"`
	IssuedAt         int64  `json:"issued_at,omitempty"`
}

type IdentityDevicesListRequest struct {
	IncludeRevoked bool `json:"include_revoked,omitempty"`
}

type DeviceRecordDTO struct {
	DeviceID        string `json:"device_id"`
	UserID          string `json:"user_id"`
	DeviceName      string `json:"device_name"`
	NodePubKeyHex   string `json:"node_pub_key_hex,omitempty"`
	DevicePubKeyHex string `json:"device_pub_key_hex,omitempty"`
	Status          string `json:"status"`
	IssuedAt        int64  `json:"issued_at"`
	ExpiresAt       int64  `json:"expires_at,omitempty"`
	RevokedAt       int64  `json:"revoked_at,omitempty"`
	IsCurrent       bool   `json:"is_current"`
}

type IdentityDeviceRevokeRequest struct {
	DeviceID string `json:"device_id"`
	Reason   string `json:"reason,omitempty"`
}

type IdentityRecoverMnemonicRequest struct {
	Mnemonic   string `json:"mnemonic"`
	DeviceName string `json:"device_name,omitempty"`
}

type IdentityCreateSocialSharesRequest struct {
	Threshold          uint32   `json:"threshold"`
	CustodianUserIDs   []string `json:"custodian_user_ids"`
	CustodianAddrs     []string `json:"custodian_addrs,omitempty"`
	RecoveryPassphrase string   `json:"recovery_passphrase,omitempty"`
}

type SocialShareSummaryDTO struct {
	CustodianUserID string `json:"custodian_user_id"`
	ShareIndex      uint32 `json:"share_index"`
	Threshold       uint32 `json:"threshold"`
	TotalShares     uint32 `json:"total_shares"`
	CreatedAt       int64  `json:"created_at"`
	Delivered       bool   `json:"delivered"`
}

type IdentityRecoverSocialSharesRequest struct {
	OwnerUserID        string   `json:"owner_user_id,omitempty"`
	RecoveryID         string   `json:"recovery_id,omitempty"`
	CustodianAddrs     []string `json:"custodian_addrs,omitempty"`
	SharePayloads      []string `json:"share_payloads,omitempty"`
	RecoveryPassphrase string   `json:"recovery_passphrase,omitempty"`
	DeviceName         string   `json:"device_name,omitempty"`
}

type BandwidthWindowDTO struct {
	DaysOfWeek  []uint32 `json:"days_of_week"`
	StartMinute uint32   `json:"start_minute"`
	EndMinute   uint32   `json:"end_minute"`
	StartHHMM   string   `json:"start_hhmm"`
	EndHHMM     string   `json:"end_hhmm"`
	Overnight   bool     `json:"overnight"`
	UseUTC      bool     `json:"use_utc"`
	UploadBps   uint64   `json:"upload_bps"`
	DownloadBps uint64   `json:"download_bps"`
	Label       string   `json:"label,omitempty"`
}

type BandwidthPolicyDTO struct {
	UploadBps            uint64               `json:"upload_bps"`
	DownloadBps          uint64               `json:"download_bps"`
	Schedules            []BandwidthWindowDTO `json:"schedules"`
	EffectiveUploadBps   uint64               `json:"effective_upload_bps"`
	EffectiveDownloadBps uint64               `json:"effective_download_bps"`
	ActiveWindowLabel    string               `json:"active_window_label"`
	UpdatedAt            int64                `json:"updated_at"`
}

type BandwidthWindowInput struct {
	DaysOfWeek  []uint32 `json:"days_of_week"`
	StartMinute *uint32  `json:"start_minute,omitempty"`
	EndMinute   *uint32  `json:"end_minute,omitempty"`
	StartHHMM   string   `json:"start_hhmm,omitempty"`
	EndHHMM     string   `json:"end_hhmm,omitempty"`
	UseUTC      bool     `json:"use_utc,omitempty"`
	UploadBps   uint64   `json:"upload_bps"`
	DownloadBps uint64   `json:"download_bps"`
	Label       string   `json:"label,omitempty"`
}

type BandwidthPolicyInput struct {
	UploadBps   uint64                 `json:"upload_bps"`
	DownloadBps uint64                 `json:"download_bps"`
	Schedules   []BandwidthWindowInput `json:"schedules,omitempty"`
}

type BandwidthSetRequest struct {
	Policy      *BandwidthPolicyInput  `json:"policy,omitempty"`
	UploadBps   uint64                 `json:"upload_bps,omitempty"`
	DownloadBps uint64                 `json:"download_bps,omitempty"`
	Schedules   []BandwidthWindowInput `json:"schedules,omitempty"`
}

type SwarmBottleneckDTO struct {
	GroupID          string `json:"group_id"`
	InfoHashV2Hex    string `json:"info_hash_v2_hex"`
	SwarmVisibility  string `json:"swarm_visibility"`
	ClientPlane      string `json:"client_plane"`
	ActivePeers      uint32 `json:"active_peers"`
	ConnectedSeeders uint32 `json:"connected_seeders"`
	UploadRateBps    uint64 `json:"upload_rate_bps"`
	DownloadRateBps  uint64 `json:"download_rate_bps"`
	BytesUploaded    uint64 `json:"bytes_uploaded"`
	BytesDownloaded  uint64 `json:"bytes_downloaded"`
	TotalBytes       uint64 `json:"total_bytes"`
	CompletedBytes   uint64 `json:"completed_bytes"`
	Bottleneck       string `json:"bottleneck"`
	DisplayTitle     string `json:"display_title,omitempty"`
	DisplayArtist    string `json:"display_artist,omitempty"`
	DisplayAlbum     string `json:"display_album,omitempty"`
}

// toSwarmBottleneckDTO projects one Core M40 diagnostic summary. The display
// fields are display-only hints; they never identify an album for navigation.
func toSwarmBottleneckDTO(sw *pbv1.SwarmBottleneckSummary) SwarmBottleneckDTO {
	if sw == nil {
		return SwarmBottleneckDTO{}
	}
	return SwarmBottleneckDTO{
		GroupID:          sw.GetGroupId(),
		InfoHashV2Hex:    sw.GetInfoHashV2Hex(),
		SwarmVisibility:  daemon.FormatSwarmVisibility(sw.GetSwarmVisibility()),
		ClientPlane:      sw.GetClientPlane(),
		ActivePeers:      sw.GetActivePeers(),
		ConnectedSeeders: sw.GetConnectedSeeders(),
		UploadRateBps:    sw.GetUploadRateBps(),
		DownloadRateBps:  sw.GetDownloadRateBps(),
		BytesUploaded:    sw.GetBytesUploaded(),
		BytesDownloaded:  sw.GetBytesDownloaded(),
		TotalBytes:       sw.GetTotalBytes(),
		CompletedBytes:   sw.GetCompletedBytes(),
		Bottleneck:       sw.GetBottleneck(),
		DisplayTitle:     sw.GetDisplayTitle(),
		DisplayArtist:    sw.GetDisplayArtist(),
		DisplayAlbum:     sw.GetDisplayAlbum(),
	}
}

// PortMappingEntryDTO is one UPnP/NAT-PMP lease. lease_seconds is the remaining
// lease computed from the daemon's absolute lease_expires_at; 0 means unknown or
// already expired.
type PortMappingEntryDTO struct {
	Transport    string `json:"transport"`
	Purpose      string `json:"purpose"`
	InternalPort uint32 `json:"internal_port"`
	ExternalPort uint32 `json:"external_port"`
	LeaseSeconds int64  `json:"lease_seconds"`
	State        string `json:"state"`
	Attempts     uint32 `json:"attempts"`
	LastError    string `json:"last_error"`
}

// PortMappingDTO is the client-owned projection of PortMappingStatus (Core M16).
// Mappings is always non-nil so QML can rely on .length.
type PortMappingDTO struct {
	Enabled        bool                  `json:"enabled"`
	Mode           string                `json:"mode"`
	Protocol       string                `json:"protocol"`
	State          string                `json:"state"`
	ExternalIP     string                `json:"external_ip"`
	CGNATSuspected bool                  `json:"cgnat_suspected"`
	DisabledReason string                `json:"disabled_reason"`
	RenewalsTotal  uint64                `json:"renewals_total"`
	FailuresTotal  uint64                `json:"failures_total"`
	AttemptCount   uint32                `json:"attempt_count"`
	LastSuccessAt  int64                 `json:"last_success_at"`
	LastError      string                `json:"last_error"`
	UpdatedAt      int64                 `json:"updated_at"`
	Mappings       []PortMappingEntryDTO `json:"mappings"`
}

// ReachabilityTargetDTO is one tested mapped endpoint from the Core M16.1
// port reachability self-test.
type ReachabilityTargetDTO struct {
	Transport    string `json:"transport"`
	Purpose      string `json:"purpose"`
	InternalPort uint32 `json:"internal_port"`
	ExternalPort uint32 `json:"external_port"`
	ExternalIP   string `json:"external_ip"`
	State        string `json:"state"`
	Evidence     string `json:"evidence"`
	LatencyMS    uint64 `json:"latency_ms"`
	ErrorCode    string `json:"error_code"`
	MappingState string `json:"mapping_state"`
}

// ReachabilityTestResultDTO is the client-owned projection of
// PortReachabilityTestResult (Core M16.1). Targets is always non-nil so QML can
// rely on .length. The full prober peer id is deliberately not projected: only
// the server-computed short display form reaches the UI.
type ReachabilityTestResultDTO struct {
	Verdict           string                  `json:"verdict"`
	Targets           []ReachabilityTargetDTO `json:"targets"`
	ExternalIP        string                  `json:"external_ip"`
	TestedAt          int64                   `json:"tested_at"`
	ValidUntil        int64                   `json:"valid_until"`
	ElapsedMS         uint64                  `json:"elapsed_ms"`
	ProberPeerIDShort string                  `json:"prober_peer_id_short"`
	ErrorCode         string                  `json:"error_code"`
	RemediationKey    string                  `json:"remediation_key"`
	RetryAfterSeconds uint32                  `json:"retry_after_seconds"`
	MappingState      string                  `json:"mapping_state"`
	Stale             bool                    `json:"stale"`
	TargetsTruncated  bool                    `json:"targets_truncated"`
	// Executed is true when a prober dialogue ran (open/closed/timeout), so the
	// last result is stored evidence; precondition verdicts are attempts only.
	Executed bool `json:"executed"`
}

// ConnectionDTO is one live peer connection from Core M17 telemetry.
type ConnectionDTO struct {
	PeerID          string   `json:"peer_id"`
	PeerIDShort     string   `json:"peer_id_short"`
	UserID          string   `json:"user_id"`
	Direction       string   `json:"direction"`
	Transport       string   `json:"transport"`
	Relayed         bool     `json:"relayed"`
	Limited         bool     `json:"limited"`
	RemoteAddr      string   `json:"remote_addr"`
	OpenedAt        int64    `json:"opened_at"`
	LastActivityAt  int64    `json:"last_activity_at"`
	Protocols       []string `json:"protocols"`
	ActiveStreams   uint32   `json:"active_streams"`
	BytesIn         uint64   `json:"bytes_in"`
	BytesOut        uint64   `json:"bytes_out"`
	RateInBps       uint64   `json:"rate_in_bps"`
	RateOutBps      uint64   `json:"rate_out_bps"`
	DiscoverySource string   `json:"discovery_source"`
}

type ProtocolConnectionCounterDTO struct {
	Protocol    string `json:"protocol"`
	Connections uint32 `json:"connections"`
	Inbound     uint32 `json:"inbound"`
	Outbound    uint32 `json:"outbound"`
}

type PlaneConnectionCounterDTO struct {
	Plane            string `json:"plane"`
	ActivePeers      uint32 `json:"active_peers"`
	ConnectedSeeders uint32 `json:"connected_seeders"`
	BytesUploaded    uint64 `json:"bytes_uploaded"`
	BytesDownloaded  uint64 `json:"bytes_downloaded"`
}

type DiscoverySourceCounterDTO struct {
	Source string `json:"source"`
	Peers  uint32 `json:"peers"`
}

// ConnectionSummaryDTO aggregates the loaded page. Slices are always non-nil.
type ConnectionSummaryDTO struct {
	Total         uint32                         `json:"total"`
	Inbound       uint32                         `json:"inbound"`
	Outbound      uint32                         `json:"outbound"`
	Relayed       uint32                         `json:"relayed"`
	BytesInTotal  uint64                         `json:"bytes_in_total"`
	BytesOutTotal uint64                         `json:"bytes_out_total"`
	ByProtocol    []ProtocolConnectionCounterDTO `json:"by_protocol"`
	ByPlane       []PlaneConnectionCounterDTO    `json:"by_plane"`
	ByDiscovery   []DiscoverySourceCounterDTO    `json:"by_discovery"`
}

// TrackerDTO is one sanitized tracker row from Core M17 telemetry. tracker_host
// is rebuilt from scheme+host so paths, query strings and passkeys never reach QML.
type TrackerDTO struct {
	InfoHashHex          string `json:"info_hash_hex"`
	TrackerID            string `json:"tracker_id"`
	TrackerHost          string `json:"tracker_host"`
	Protocol             string `json:"protocol"`
	Tier                 uint32 `json:"tier"`
	Origin               string `json:"origin"`
	State                string `json:"state"`
	LastResultAt         int64  `json:"last_result_at"`
	LastError            string `json:"last_error"`
	NextAnnounceEstimate int64  `json:"next_announce_estimate"`
	SwarmSeeders         uint32 `json:"swarm_seeders"`
	SwarmPeers           uint32 `json:"swarm_peers"`
	Private              bool   `json:"private"`
	Injected             bool   `json:"injected"`
}

type TrackerStateCountDTO struct {
	State string `json:"state"`
	Count uint32 `json:"count"`
}

type DiagnosticsDTO struct {
	DaemonConnected       bool           `json:"daemon_connected"`
	NATReachability       string         `json:"nat_reachability"`
	InternetReachability  string         `json:"internet_reachability"`
	InternetReachable     bool           `json:"internet_reachable"`
	NATReachabilityForced bool           `json:"nat_reachability_forced"`
	PortMapping           PortMappingDTO `json:"port_mapping"`
	// Core M16.1 port reachability self-test projection.
	ReachabilityTestSupported       bool                          `json:"reachability_test_supported"`
	ReachabilityTestActionEnabled   bool                          `json:"reachability_test_action_enabled"`
	ReachabilityTestDisabledCode    string                        `json:"reachability_test_disabled_code,omitempty"`
	ReachabilityTestDisabledMessage string                        `json:"reachability_test_disabled_message,omitempty"`
	LastReachabilityTest            *ReachabilityTestResultDTO    `json:"last_reachability_test"`
	NetworkDiagnosticsState         string                        `json:"network_diagnostics_state"`
	Connections                     []ConnectionDTO               `json:"connections"`
	ConnectionsTotal                uint32                        `json:"connections_total"`
	ConnectionsLimit                uint32                        `json:"connections_limit"`
	ConnectionSummary               ConnectionSummaryDTO          `json:"connections_summary"`
	Trackers                        []TrackerDTO                  `json:"trackers"`
	TrackersTotal                   uint32                        `json:"trackers_total"`
	TrackersLimit                   uint32                        `json:"trackers_limit"`
	TrackerStates                   []TrackerStateCountDTO        `json:"tracker_states"`
	ActiveRelayAddrs                []string                      `json:"active_relay_addrs"`
	DCUtRUpgradesTotal              uint64                        `json:"dcutr_upgrades_total"`
	DHTRoutingTableSize             uint32                        `json:"dht_routing_table_size"`
	DHTAvgLookupMS                  float64                       `json:"dht_avg_lookup_ms"`
	UltrapeerHitRate                float64                       `json:"ultrapeer_hit_rate"`
	UltrapeerHitRatePct             float64                       `json:"ultrapeer_hit_rate_pct"`
	StreamCacheBytes                uint64                        `json:"stream_cache_bytes"`
	GroupPoolBytes                  uint64                        `json:"group_pool_bytes"`
	LastGCAt                        int64                         `json:"last_gc_at"`
	LastGCReclaimedBytes            uint64                        `json:"last_gc_reclaimed_bytes"`
	LastAuditAt                     int64                         `json:"last_audit_at"`
	LastAuditCorruptedChunks        uint64                        `json:"last_audit_corrupted_chunks"`
	LastAuditRepairedChunks         uint64                        `json:"last_audit_repaired_chunks"`
	ActiveSwarms                    []SwarmBottleneckDTO          `json:"active_swarms"`
	BandwidthPolicy                 BandwidthPolicyDTO            `json:"bandwidth_policy"`
	HeadlessSeedbox                 bool                          `json:"headless_seedbox"`
	MetricsAddr                     string                        `json:"metrics_addr,omitempty"`
	Debrid                          *DebridDiagnosticsDTO         `json:"debrid,omitempty"`
	LibraryPromotionSupported       bool                          `json:"library_promotion_supported"`
	LibraryPromotion                *LibraryPromotionTelemetryDTO `json:"library_promotion,omitempty"`
	YouTube                         *YouTubeDiagnosticsDTO        `json:"youtube,omitempty"`
	Cast                            *CastDiagnosticsDTO           `json:"cast,omitempty"`
}

// YouTubeDiagnosticsDTO projects Core M20.3 YouTubeTelemetry for Diagnostics.
type YouTubeDiagnosticsDTO struct {
	Enabled              bool   `json:"enabled"`
	CapabilityState      string `json:"capability_state"`
	YtDlpVersion         string `json:"yt_dlp_version,omitempty"`
	FFmpegAvailable      bool   `json:"ffmpeg_available"`
	ActiveJobs           uint64 `json:"active_jobs"`
	QueuedJobs           uint64 `json:"queued_jobs"`
	SearchesTotal        uint64 `json:"searches_total"`
	SearchFailuresTotal  uint64 `json:"search_failures_total"`
	DownloadsReadyTotal  uint64 `json:"downloads_ready_total"`
	DownloadsErrorTotal  uint64 `json:"downloads_error_total"`
	BytesDownloaded      uint64 `json:"bytes_downloaded"`
	RateLimitedTotal     uint64 `json:"rate_limited_total"`
	StreamRefreshesTotal uint64 `json:"stream_refreshes_total"`
}

// ReasonCountDTO projects one bounded skip or failure reason counter from Core M19.4.
type ReasonCountDTO struct {
	Reason string `json:"reason"`
	Count  uint64 `json:"count"`
}

// LibraryPromotionTelemetryDTO projects Core M19.4 LibraryPromotionTelemetry in snake_case JSON.
type LibraryPromotionTelemetryDTO struct {
	AutoPromote                     bool             `json:"auto_promote"`
	AutoPromoteOrigins              []string         `json:"auto_promote_origins"`
	AutoPromoteMaxFileBytes         uint64           `json:"auto_promote_max_file_bytes"`
	AutoPromoteMaxAlbumBytes        uint64           `json:"auto_promote_max_album_bytes"`
	AutoPromoteMaxTotalBytes        uint64           `json:"auto_promote_max_total_bytes"`
	AutoPromoteMinFreeBytes         uint64           `json:"auto_promote_min_free_bytes"`
	AutoPromoteMinFreePercent       uint64           `json:"auto_promote_min_free_percent"`
	AutoPromotePinKind              string           `json:"auto_promote_pin_kind"`
	PromotedItemsTotal              uint64           `json:"promoted_items_total"`
	PromotedBytesTotal              uint64           `json:"promoted_bytes_total"`
	DuplicateItemsTotal             uint64           `json:"duplicate_items_total"`
	PreflightDedupeHitsTotal        uint64           `json:"preflight_dedupe_hits_total"`
	PreflightDedupeBytesTotal       uint64           `json:"preflight_dedupe_bytes_total"`
	SkippedItemsTotal               uint64           `json:"skipped_items_total"`
	DeferredItemsTotal              uint64           `json:"deferred_items_total"`
	FailedItemsTotal                uint64           `json:"failed_items_total"`
	EvictionsTotal                  uint64           `json:"evictions_total"`
	EvictedBytesTotal               uint64           `json:"evicted_bytes_total"`
	SkipsByReason                   []ReasonCountDTO `json:"skips_by_reason"`
	FailuresByReason                []ReasonCountDTO `json:"failures_by_reason"`
	LibraryItems                    uint64           `json:"library_items"`
	LibraryBytes                    uint64           `json:"library_bytes"`
	LibraryDedupeHits               uint64           `json:"library_dedupe_hits"`
	LibraryDuplicatesPreventedBytes uint64           `json:"library_duplicates_prevented_bytes"`
	LibraryAutoCachePins            uint64           `json:"library_auto_cache_pins"`
}

type DiagnosticsRunGCRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// DiagnosticsGetRequest is the optional pagination payload for diagnostics.get.
// Unknown keys are ignored by validateOptionalObject; zero limits use defaults.
type DiagnosticsGetRequest struct {
	ConnectionsOffset uint32 `json:"connections_offset,omitempty"`
	ConnectionsLimit  uint32 `json:"connections_limit,omitempty"`
	TrackersOffset    uint32 `json:"trackers_offset,omitempty"`
	TrackersLimit     uint32 `json:"trackers_limit,omitempty"`
}

type DiagnosticsRunAuditRequest struct {
	GroupID    string `json:"group_id,omitempty"`
	SkipRepair bool   `json:"skip_repair,omitempty"`
}

// ==========================================
// Pairing & Device Management Handlers
// ==========================================

func (r *Router) handleIdentityPairingCreate(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityPairingCreateRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid identity.pairing.create request: %w", err))
		}
	}
	ttl := req.TTLSeconds
	if ttl == 0 {
		ttl = defaultPairingTTLSeconds
	}
	if ttl < 0 || ttl > maxPairingTTLSeconds {
		return EncodeError(fmt.Errorf("identity.pairing.create: ttl_seconds must be between 1 and %d", maxPairingTTLSeconds))
	}

	sess, err := client.CreatePairingSession(ctx, ttl, req.DeviceName)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.pairing.create: %w", err))
	}
	return EncodeOK(map[string]any{
		"session": toPairingSessionDTO(sess),
	})
}

func (r *Router) handleIdentityPairingJoin(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityPairingJoinRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(errors.New("invalid identity.pairing.join request payload"))
	}
	uri := strings.TrimSpace(req.PairingURI)
	if uri == "" {
		return EncodeError(errors.New("identity.pairing.join: pairing_uri is required"))
	}
	sess, err := client.JoinPairingSession(ctx, uri, req.DeviceName)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.pairing.join: %w", err))
	}
	return EncodeOK(map[string]any{
		"session": toPairingSessionDTO(sess),
	})
}

func (r *Router) handleIdentityPairingConfirm(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityPairingConfirmRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid identity.pairing.confirm request: %w", err))
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return EncodeError(errors.New("identity.pairing.confirm: session_id is required"))
	}
	sess, err := client.ConfirmPairingSAS(ctx, sessionID, req.Accept, req.ExpectedSAS)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.pairing.confirm: %w", err))
	}
	dto := toPairingSessionDTO(sess)
	if req.Accept && dto.State == "COMPLETED" {
		_ = r.Emit("identity.devices.updated", map[string]any{
			"action": "paired",
		})
	}
	return EncodeOK(map[string]any{
		"session": dto,
	})
}

func (r *Router) handleIdentityPairingStatus(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityPairingStatusRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid identity.pairing.status request: %w", err))
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return EncodeError(errors.New("identity.pairing.status: session_id is required"))
	}
	sess, err := client.GetPairingSession(ctx, sessionID)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.pairing.status: %w", err))
	}
	return EncodeOK(map[string]any{
		"session": toPairingSessionDTO(sess),
	})
}

func (r *Router) handleIdentityDevicesList(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	var req IdentityDevicesListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid identity.devices.list request: %w", err))
		}
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(map[string]any{
			"daemon_connected": false,
			"devices":          []DeviceRecordDTO{},
		})
	}
	devices, err := client.ListDevices(ctx, req.IncludeRevoked)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.devices.list: %w", err))
	}
	st := client.Status()
	out := make([]DeviceRecordDTO, 0, len(devices))
	for _, d := range devices {
		if d == nil {
			continue
		}
		isCurrent := (st.NodePeerID != "" && d.GetDeviceId() == st.NodePeerID) ||
			(st.DeviceName != "" && d.GetDeviceName() == st.DeviceName && d.GetStatus() == pbv1.DeviceStatus_DEVICE_STATUS_ACTIVE && len(devices) == 1)
		out = append(out, DeviceRecordDTO{
			DeviceID:        d.GetDeviceId(),
			UserID:          d.GetUserId(),
			DeviceName:      d.GetDeviceName(),
			NodePubKeyHex:   hex.EncodeToString(d.GetNodePubKey()),
			DevicePubKeyHex: hex.EncodeToString(d.GetDevicePubKey()),
			Status:          daemon.FormatDeviceStatus(d.GetStatus()),
			IssuedAt:        d.GetIssuedAt(),
			ExpiresAt:       d.GetExpiresAt(),
			RevokedAt:       d.GetRevokedAt(),
			IsCurrent:       isCurrent,
		})
	}
	return EncodeOK(map[string]any{
		"daemon_connected": true,
		"devices":          out,
	})
}

func (r *Router) handleIdentityDevicesRevoke(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityDeviceRevokeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid identity.devices.revoke request: %w", err))
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" {
		return EncodeError(errors.New("identity.devices.revoke: device_id is required"))
	}
	resp, err := client.RevokeDevice(ctx, deviceID, req.Reason)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.devices.revoke: %w", err))
	}
	var revID string
	var revokedAt int64
	if rev := resp.GetRevocation(); rev != nil {
		revID = rev.GetRevocationId()
		revokedAt = rev.GetRevokedAt()
	}
	_ = r.Emit("identity.devices.updated", map[string]any{
		"action":          "revoked",
		"device_id":       deviceID,
		"groups_notified": resp.GetGroupsNotified(),
		"groups_rotated":  resp.GetGroupsRotated(),
	})
	return EncodeOK(map[string]any{
		"device_id":       deviceID,
		"revocation_id":   revID,
		"revoked_at":      revokedAt,
		"groups_notified": resp.GetGroupsNotified(),
		"groups_rotated":  resp.GetGroupsRotated(),
	})
}

// ==========================================
// Identity Recovery Handlers (BIP-39 & Shamir Social Recovery)
// ==========================================

func (r *Router) handleIdentityRecoveryExportMnemonic(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "identity.recovery.exportMnemonic"); err != nil {
		return EncodeError(err)
	}
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	resp, err := client.ExportMnemonic(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.recovery.exportMnemonic: %w", err))
	}
	mnemonic := strings.TrimSpace(resp.GetMnemonic())
	words := strings.Fields(mnemonic)
	return EncodeOK(map[string]any{
		"user_id":    resp.GetUserId(),
		"mnemonic":   mnemonic,
		"words":      words,
		"word_count": len(words),
	})
}

func (r *Router) handleIdentityRecoveryRecoverMnemonic(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityRecoverMnemonicRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(errors.New("invalid identity.recovery.recoverMnemonic request payload"))
	}
	canonicalMnemonic, err := validateBIP39Format(req.Mnemonic)
	if err != nil {
		return EncodeError(fmt.Errorf("identity.recovery.recoverMnemonic: %w", err))
	}
	resp, err := client.RecoverFromMnemonic(ctx, canonicalMnemonic, req.DeviceName)
	if err != nil {
		return EncodeError(errors.New("identity.recovery.recoverMnemonic: daemon rejected recovery phrase"))
	}
	var devName string
	var issuedAt int64
	if cert := resp.GetDeviceCertificate(); cert != nil {
		devName = cert.GetDeviceName()
		issuedAt = cert.GetIssuedAt()
	}
	return EncodeOK(map[string]any{
		"user_id":     resp.GetUserId(),
		"device_id":   resp.GetDeviceId(),
		"device_name": devName,
		"issued_at":   issuedAt,
	})
}

func (r *Router) handleIdentityRecoveryCreateSocialShares(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityCreateSocialSharesRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(errors.New("invalid identity.recovery.createSocialShares request payload"))
	}
	custodianIDs := dedupeTrimmedStrings(req.CustodianUserIDs)
	custodianAddrs := dedupeTrimmedStrings(req.CustodianAddrs)
	if req.Threshold < 2 {
		return EncodeError(errors.New("identity.recovery.createSocialShares: threshold M must be at least 2"))
	}
	if len(custodianIDs) < int(req.Threshold) {
		return EncodeError(fmt.Errorf("identity.recovery.createSocialShares: threshold M (%d) cannot exceed selected custodians N (%d)", req.Threshold, len(custodianIDs)))
	}
	if len(custodianIDs) > 255 {
		return EncodeError(errors.New("identity.recovery.createSocialShares: custodian count N cannot exceed 255"))
	}

	resp, err := client.CreateSocialRecoveryShares(ctx, &pbv1.CreateSocialRecoverySharesRequest{
		Threshold:          req.Threshold,
		CustodianUserIds:   custodianIDs,
		CustodianAddrs:     custodianAddrs,
		RecoveryPassphrase: req.RecoveryPassphrase,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("identity.recovery.createSocialShares: %w", err))
	}

	deliveredSet := make(map[string]struct{}, len(resp.GetDeliveredCustodians()))
	for _, cid := range resp.GetDeliveredCustodians() {
		deliveredSet[cid] = struct{}{}
	}
	shares := make([]SocialShareSummaryDTO, 0, len(resp.GetShares()))
	for _, sh := range resp.GetShares() {
		if sh == nil {
			continue
		}
		_, delivered := deliveredSet[sh.GetCustodianUserId()]
		shares = append(shares, SocialShareSummaryDTO{
			CustodianUserID: sh.GetCustodianUserId(),
			ShareIndex:      sh.GetShareIndex(),
			Threshold:       sh.GetThreshold(),
			TotalShares:     sh.GetTotalShares(),
			CreatedAt:       sh.GetCreatedAt(),
			Delivered:       delivered,
		})
	}
	deliveredList := append([]string(nil), resp.GetDeliveredCustodians()...)
	if deliveredList == nil {
		deliveredList = []string{}
	}
	return EncodeOK(map[string]any{
		"recovery_id":          resp.GetRecoveryId(),
		"owner_user_id":        resp.GetOwnerUserId(),
		"threshold":            resp.GetThreshold(),
		"total_shares":         resp.GetTotalShares(),
		"delivered_custodians": deliveredList,
		"shares":               shares,
	})
}

func (r *Router) handleIdentityRecoveryRecoverSocialShares(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req IdentityRecoverSocialSharesRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(errors.New("invalid identity.recovery.recoverSocialShares request payload"))
	}

	custodianAddrs := dedupeTrimmedStrings(req.CustodianAddrs)
	payloads := make([][]byte, 0, len(req.SharePayloads))
	for i, raw := range req.SharePayloads {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		decoded, err := decodeSharePayloadString(trimmed)
		if err != nil {
			return EncodeError(fmt.Errorf("identity.recovery.recoverSocialShares: invalid share payload encoding at index %d", i))
		}
		payloads = append(payloads, decoded)
	}
	if len(custodianAddrs) == 0 && len(payloads) == 0 {
		return EncodeError(errors.New("identity.recovery.recoverSocialShares: provide at least one custodian_addr or share_payload"))
	}
	ownerUID := strings.TrimSpace(req.OwnerUserID)
	if len(custodianAddrs) > 0 && len(payloads) == 0 && ownerUID == "" {
		return EncodeError(errors.New("identity.recovery.recoverSocialShares: owner_user_id is required when fetching shares from custodians"))
	}

	resp, err := client.RecoverFromSocialShares(ctx, &pbv1.RecoverFromSocialSharesRequest{
		OwnerUserId:        ownerUID,
		RecoveryId:         strings.TrimSpace(req.RecoveryID),
		CustodianAddrs:     custodianAddrs,
		SharePayloads:      payloads,
		RecoveryPassphrase: req.RecoveryPassphrase,
		DeviceName:         strings.TrimSpace(req.DeviceName),
	})
	if err != nil {
		return EncodeError(errors.New("identity.recovery.recoverSocialShares: failed to reconstruct identity from provided shares"))
	}
	var devName string
	if cert := resp.GetDeviceCertificate(); cert != nil {
		devName = cert.GetDeviceName()
	}
	return EncodeOK(map[string]any{
		"user_id":     resp.GetUserId(),
		"device_id":   resp.GetDeviceId(),
		"device_name": devName,
		"shares_used": resp.GetSharesUsed(),
	})
}

// ==========================================
// Bandwidth Governance & Diagnostics Handlers
// ==========================================

func (r *Router) handleNetworkBandwidthGet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "network.bandwidth.get"); err != nil {
		return EncodeError(err)
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(map[string]any{
			"daemon_connected":     false,
			"min_upload_floor_bps": daemon.MinUploadCapBytesPerSec,
			"policy":               toBandwidthPolicyDTO(nil),
		})
	}
	pol, err := client.GetBandwidthPolicy(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("network.bandwidth.get: %w", err))
	}
	return EncodeOK(map[string]any{
		"daemon_connected":     true,
		"min_upload_floor_bps": daemon.MinUploadCapBytesPerSec,
		"policy":               toBandwidthPolicyDTO(pol),
	})
}

func (r *Router) handleNetworkBandwidthSet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req BandwidthSetRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid network.bandwidth.set request: %w", err))
	}

	input := BandwidthPolicyInput{
		UploadBps:   req.UploadBps,
		DownloadBps: req.DownloadBps,
		Schedules:   req.Schedules,
	}
	if req.Policy != nil {
		input = *req.Policy
	}

	pbPolicy, err := buildBandwidthPolicyProto(input)
	if err != nil {
		return EncodeError(fmt.Errorf("network.bandwidth.set: %w", err))
	}
	if err := daemon.ValidateBandwidthPolicy(pbPolicy); err != nil {
		return EncodeError(fmt.Errorf("network.bandwidth.set: %w", err))
	}

	updated, err := client.SetBandwidthPolicy(ctx, pbPolicy)
	if err != nil {
		return EncodeError(fmt.Errorf("network.bandwidth.set: %w", err))
	}
	dto := toBandwidthPolicyDTO(updated)
	_ = r.Emit("bandwidth.updated", dto)
	return EncodeOK(map[string]any{
		"daemon_connected":     true,
		"min_upload_floor_bps": daemon.MinUploadCapBytesPerSec,
		"policy":               dto,
	})
}

func (r *Router) handleDiagnosticsGet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "diagnostics.get"); err != nil {
		return EncodeError(err)
	}
	var req DiagnosticsGetRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid diagnostics.get request: %w", err))
		}
	}
	pageReq := daemon.NormalizeDiagnosticsPageRequest(daemon.DiagnosticsPageRequest{
		ConnectionsOffset: req.ConnectionsOffset,
		ConnectionsLimit:  req.ConnectionsLimit,
		TrackersOffset:    req.TrackersOffset,
		TrackersLimit:     req.TrackersLimit,
	})
	debridSection := r.collectDebridDiagnostics(ctx)
	var castSection *CastDiagnosticsDTO
	if mgr := r.castManagerOrNil(); mgr != nil {
		castSection = mgr.diagnosticsSnapshot(ctx)
	}
	if client == nil || !client.IsConnected() {
		return EncodeOK(DiagnosticsDTO{
			DaemonConnected:                 false,
			NATReachability:                 "UNKNOWN",
			InternetReachability:            "unknown",
			InternetReachable:               false,
			NATReachabilityForced:           false,
			PortMapping:                     toPortMappingDTO(nil, time.Now().Unix()),
			ReachabilityTestSupported:       false,
			ReachabilityTestActionEnabled:   false,
			ReachabilityTestDisabledCode:    "offline",
			ReachabilityTestDisabledMessage: reachabilityTestDisabledMessage("offline"),
			LastReachabilityTest:            nil,
			NetworkDiagnosticsState:         "unsupported",
			Connections:                     []ConnectionDTO{},
			ConnectionSummary:               emptyConnectionSummaryDTO(),
			Trackers:                        []TrackerDTO{},
			TrackerStates:                   []TrackerStateCountDTO{},
			ActiveRelayAddrs:                []string{},
			ActiveSwarms:                    []SwarmBottleneckDTO{},
			BandwidthPolicy:                 toBandwidthPolicyDTO(nil),
			Debrid:                          &debridSection,
			LibraryPromotionSupported:       false,
			LibraryPromotion:                nil,
			Cast:                            castSection,
		})
	}
	resp, err := client.GetDiagnosticsPage(ctx, pageReq)
	if err != nil {
		return EncodeError(fmt.Errorf("diagnostics.get: %w", err))
	}

	relays := append([]string(nil), resp.GetActiveRelayAddrs()...)
	if relays == nil {
		relays = []string{}
	}
	swarms := make([]SwarmBottleneckDTO, 0, len(resp.GetActiveSwarms()))
	for _, sw := range resp.GetActiveSwarms() {
		if sw == nil {
			continue
		}
		swarms = append(swarms, toSwarmBottleneckDTO(sw))
	}

	hitRate := resp.GetUltrapeerHitRate()
	now := time.Now().Unix()
	reachabilitySupported := resp.GetReachabilityTestSupported()
	reachabilityEnabled, reachabilityDisabledCode := reachabilityTestGate(
		reachabilitySupported, resp.GetPortMapping(), resp.GetNatReachabilityForced(),
	)
	networkState := "empty"
	if !client.SupportsFeature(ctx, daemon.FeatureNetworkDiagnostics) {
		networkState = "unsupported"
	} else if resp.GetConnectionsTotal() > 0 || resp.GetTrackersTotal() > 0 {
		networkState = "ok"
	}
	libPromotion := toLibraryPromotionDTO(resp.GetLibraryPromotion())
	var ytDiag *YouTubeDiagnosticsDTO
	if yt := resp.GetYoutube(); yt != nil {
		ytDiag = &YouTubeDiagnosticsDTO{
			Enabled:              yt.GetEnabled(),
			CapabilityState:      yt.GetCapabilityState(),
			YtDlpVersion:         yt.GetYtDlpVersion(),
			FFmpegAvailable:      yt.GetFfmpegAvailable(),
			ActiveJobs:           yt.GetActiveJobs(),
			QueuedJobs:           yt.GetQueuedJobs(),
			SearchesTotal:        yt.GetSearchesTotal(),
			SearchFailuresTotal:  yt.GetSearchFailuresTotal(),
			DownloadsReadyTotal:  yt.GetDownloadsReadyTotal(),
			DownloadsErrorTotal:  yt.GetDownloadsErrorTotal(),
			BytesDownloaded:      yt.GetBytesDownloaded(),
			RateLimitedTotal:     yt.GetRateLimitedTotal(),
			StreamRefreshesTotal: yt.GetStreamRefreshesTotal(),
		}
	}
	return EncodeOK(DiagnosticsDTO{
		DaemonConnected:                 true,
		NATReachability:                 daemon.FormatNATReachability(resp.GetNatReachability()),
		InternetReachability:            daemon.FormatInternetReachability(resp.GetInternetReachability()),
		InternetReachable:               resp.GetInternetReachable(),
		NATReachabilityForced:           resp.GetNatReachabilityForced(),
		PortMapping:                     toPortMappingDTO(resp.GetPortMapping(), now),
		ReachabilityTestSupported:       reachabilitySupported,
		ReachabilityTestActionEnabled:   reachabilityEnabled,
		ReachabilityTestDisabledCode:    reachabilityDisabledCode,
		ReachabilityTestDisabledMessage: reachabilityTestDisabledMessage(reachabilityDisabledCode),
		LastReachabilityTest:            toReachabilityTestResultDTO(resp.GetLastReachabilityTest(), now),
		NetworkDiagnosticsState:         networkState,
		Connections:                     toConnectionsDTO(resp.GetConnections()),
		ConnectionsTotal:                resp.GetConnectionsTotal(),
		ConnectionsLimit:                resp.GetConnectionsLimit(),
		ConnectionSummary:               toConnectionSummaryDTO(resp.GetConnectionSummary()),
		Trackers:                        toTrackersDTO(resp.GetTrackers()),
		TrackersTotal:                   resp.GetTrackersTotal(),
		TrackersLimit:                   resp.GetTrackersLimit(),
		TrackerStates:                   deriveTrackerStates(resp.GetTrackers()),
		ActiveRelayAddrs:                relays,
		DCUtRUpgradesTotal:              resp.GetDcutrUpgradesTotal(),
		DHTRoutingTableSize:             resp.GetDhtRoutingTableSize(),
		DHTAvgLookupMS:                  resp.GetDhtAvgLookupMs(),
		UltrapeerHitRate:                hitRate,
		UltrapeerHitRatePct:             hitRate * 100.0,
		StreamCacheBytes:                resp.GetStreamCacheBytes(),
		GroupPoolBytes:                  resp.GetGroupPoolBytes(),
		LastGCAt:                        resp.GetLastGcAt(),
		LastGCReclaimedBytes:            resp.GetLastGcReclaimedBytes(),
		LastAuditAt:                     resp.GetLastAuditAt(),
		LastAuditCorruptedChunks:        resp.GetLastAuditCorruptedChunks(),
		LastAuditRepairedChunks:         resp.GetLastAuditRepairedChunks(),
		ActiveSwarms:                    swarms,
		BandwidthPolicy:                 toBandwidthPolicyDTO(resp.GetBandwidthPolicy()),
		HeadlessSeedbox:                 resp.GetHeadlessSeedbox(),
		MetricsAddr:                     resp.GetMetricsAddr(),
		Debrid:                          &debridSection,
		LibraryPromotionSupported:       libPromotion != nil,
		LibraryPromotion:                libPromotion,
		YouTube:                         ytDiag,
		Cast:                            castSection,
	})
}

func (r *Router) handleDiagnosticsRunGC(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req DiagnosticsRunGCRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid diagnostics.runGC request: %w", err))
		}
	}
	resp, err := client.RunStorageGC(ctx, req.DryRun)
	if err != nil {
		return EncodeError(fmt.Errorf("diagnostics.runGC: %w", err))
	}
	return EncodeOK(map[string]any{
		"completed_at":       resp.GetCompletedAt(),
		"reclaimed_bytes":    resp.GetReclaimedBytes(),
		"reclaimed_files":    resp.GetReclaimedFiles(),
		"stream_cache_bytes": resp.GetStreamCacheBytes(),
		"group_pool_bytes":   resp.GetGroupPoolBytes(),
		"dry_run":            req.DryRun,
	})
}

func (r *Router) handleDiagnosticsRunAudit(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req DiagnosticsRunAuditRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid diagnostics.runAudit request: %w", err))
		}
	}
	resp, err := client.RunIntegrityAudit(ctx, req.GroupID, req.SkipRepair)
	if err != nil {
		return EncodeError(fmt.Errorf("diagnostics.runAudit: %w", err))
	}
	return EncodeOK(map[string]any{
		"completed_at":        resp.GetCompletedAt(),
		"group_id":            strings.TrimSpace(req.GroupID),
		"skip_repair":         req.SkipRepair,
		"files_checked":       resp.GetFilesChecked(),
		"chunks_checked":      resp.GetChunksChecked(),
		"corrupted_chunks":    resp.GetCorruptedChunks(),
		"repaired_chunks":     resp.GetRepairedChunks(),
		"unrepairable_chunks": resp.GetUnrepairableChunks(),
	})
}

// reachabilityTestCallTimeout bounds the local RPC so a hung daemon cannot pin
// a worker thread and a quitting app cannot wait indefinitely. It must exceed
// the Core M16.1 hard timeout (15 s) so the daemon can return its own timeout
// verdict as data; the caller deadline only covers an unresponsive daemon.
const reachabilityTestCallTimeout = 20 * time.Second

// DiagnosticsReachabilityTestRequest is the optional payload for
// diagnostics.runReachabilityTest. The v1 UI sends {} (daemon default
// transports and timeout); an explicit timeout is validated defensively.
type DiagnosticsReachabilityTestRequest struct {
	TimeoutMS uint32 `json:"timeout_ms,omitempty"`
}

// handleDiagnosticsRunReachabilityTest dispatches the Core M16.1 one-shot
// port reachability self-test. Precondition verdicts are data (OK envelope with
// a result); only transport/request failures are errors, and Unimplemented is
// surfaced with a stable "unsupported" code so the UI can render the upgrade
// copy without probing.
func (r *Router) handleDiagnosticsRunReachabilityTest(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req DiagnosticsReachabilityTestRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid diagnostics.runReachabilityTest request: %w", err))
		}
	}
	if req.TimeoutMS != 0 && (req.TimeoutMS < 1000 || req.TimeoutMS > 15000) {
		return EncodeError(fmt.Errorf("diagnostics.runReachabilityTest: timeout_ms must be 0 or in [1000, 15000]"))
	}
	callCtx, cancel := context.WithTimeout(ctx, reachabilityTestCallTimeout)
	defer cancel()
	result, err := client.RunPortReachabilityTest(callCtx, nil, req.TimeoutMS)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return EncodeErrorCode("unsupported", fmt.Errorf("diagnostics.runReachabilityTest: %w", err))
		}
		return EncodeError(fmt.Errorf("diagnostics.runReachabilityTest: %w", err))
	}
	return EncodeOK(toReachabilityTestResultDTO(result, time.Now().Unix()))
}

// reachabilityTestDisabledMessage is the single source of the disabled-action
// copy rendered by the Diagnostics card. Empty code means the action is enabled.
func reachabilityTestDisabledMessage(code string) string {
	switch code {
	case "offline":
		return "peerpolisd is offline. Connect the daemon to test reachability."
	case "unsupported":
		return "This peerpolisd build cannot run the external reachability test. Upgrade peerpolisd to a build with the Core M16.1 reachability self-test."
	case "disabled_off":
		return "Port mapping is set to off. Enable port mapping ([network] port_mapping = auto, upnp or natpmp), then test reachability."
	case "disabled_nat":
		return "The daemon is running with --disable-nat. Restart peerpolisd without that flag to test reachability."
	case "disabled_forced_private":
		return "Reachability is forced private by configuration; the external test is intentionally disabled."
	default:
		return ""
	}
}

// ==========================================
// Conversion & Validation Helpers
// ==========================================

func toPairingSessionDTO(s *pbv1.PairingSessionInfo) PairingSessionDTO {
	if s == nil {
		return PairingSessionDTO{State: "UNSPECIFIED"}
	}
	dto := PairingSessionDTO{
		SessionID:       s.GetSessionId(),
		Role:            s.GetRole(),
		State:           daemon.FormatPairingSessionState(s.GetState()),
		PairingURI:      s.GetPairingUri(),
		QRASCII:         s.GetQrAscii(),
		SASNumeric:      s.GetSasNumeric(),
		SASWords:        s.GetSasWords(),
		LocalDeviceName: s.GetLocalDeviceName(),
		PeerDeviceName:  s.GetPeerDeviceName(),
		PeerDeviceID:    s.GetPeerDeviceId(),
		ExpiresAt:       s.GetExpiresAt(),
		Error:           s.GetError(),
	}
	if cert := s.GetIssuedCertificate(); cert != nil {
		dto.IssuedDeviceID = cert.GetDeviceId()
		dto.IssuedDeviceName = cert.GetDeviceName()
		dto.IssuedAt = cert.GetIssuedAt()
	}
	if uri := strings.TrimSpace(s.GetPairingUri()); uri != "" {
		if dataURI, err := daemon.EncodeQRPNGDataURI(uri, daemon.DefaultQRModulePixels); err == nil {
			dto.QRPNGDataURI = dataURI
		}
	}
	return dto
}

func validateBIP39Format(raw string) (string, error) {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(raw)))
	if len(words) != bip39ExpectedWordCount {
		return "", fmt.Errorf("mnemonic must contain exactly %d words (got %d)", bip39ExpectedWordCount, len(words))
	}
	for i, w := range words {
		for j := 0; j < len(w); j++ {
			ch := w[j]
			if ch < 'a' || ch > 'z' {
				return "", fmt.Errorf("invalid character in mnemonic word #%d", i+1)
			}
		}
	}
	return strings.Join(words, " "), nil
}

func decodeSharePayloadString(trimmed string) ([]byte, error) {
	if strings.HasPrefix(trimmed, "{") {
		if !json.Valid([]byte(trimmed)) {
			return nil, errors.New("invalid json share payload")
		}
		return []byte(trimmed), nil
	}
	if raw, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil && len(raw) > 0 {
		return raw, nil
	}
	if raw, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(raw) > 0 {
		return raw, nil
	}
	return nil, errors.New("unsupported share payload encoding")
}

func dedupeTrimmedStrings(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		t := strings.TrimSpace(it)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func formatMinuteOfDay(m uint32) string {
	if m >= daemon.MinutesPerDay {
		m = m % daemon.MinutesPerDay
	}
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func parseHHMM(raw string) (uint32, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("time %q must use HH:MM format", raw)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return 0, fmt.Errorf("invalid hour in %q (expected 00..23)", raw)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid minute in %q (expected 00..59)", raw)
	}
	return uint32(h*60 + m), nil
}

func buildBandwidthPolicyProto(input BandwidthPolicyInput) (*pbv1.BandwidthPolicy, error) {
	pbSchedules := make([]*pbv1.BandwidthWindow, 0, len(input.Schedules))
	for i, w := range input.Schedules {
		var startMin, endMin uint32
		if w.StartMinute != nil {
			startMin = *w.StartMinute
		} else if strings.TrimSpace(w.StartHHMM) != "" {
			parsed, err := parseHHMM(w.StartHHMM)
			if err != nil {
				return nil, fmt.Errorf("schedule[%d] start_hhmm: %w", i, err)
			}
			startMin = parsed
		} else {
			return nil, fmt.Errorf("schedule[%d]: start_minute or start_hhmm is required", i)
		}

		if w.EndMinute != nil {
			endMin = *w.EndMinute
		} else if strings.TrimSpace(w.EndHHMM) != "" {
			parsed, err := parseHHMM(w.EndHHMM)
			if err != nil {
				return nil, fmt.Errorf("schedule[%d] end_hhmm: %w", i, err)
			}
			endMin = parsed
		} else {
			return nil, fmt.Errorf("schedule[%d]: end_minute or end_hhmm is required", i)
		}

		days := append([]uint32(nil), w.DaysOfWeek...)
		pbSchedules = append(pbSchedules, &pbv1.BandwidthWindow{
			DaysOfWeek:  days,
			StartMinute: startMin,
			EndMinute:   endMin,
			UseUtc:      w.UseUTC,
			UploadBps:   w.UploadBps,
			DownloadBps: w.DownloadBps,
			Label:       strings.TrimSpace(w.Label),
		})
	}
	return &pbv1.BandwidthPolicy{
		UploadBps:   input.UploadBps,
		DownloadBps: input.DownloadBps,
		Schedules:   pbSchedules,
	}, nil
}

func toBandwidthPolicyDTO(p *pbv1.BandwidthPolicy) BandwidthPolicyDTO {
	if p == nil {
		return BandwidthPolicyDTO{
			Schedules:         []BandwidthWindowDTO{},
			ActiveWindowLabel: "global",
		}
	}
	schedules := make([]BandwidthWindowDTO, 0, len(p.GetSchedules()))
	for _, w := range p.GetSchedules() {
		if w == nil {
			continue
		}
		days := append([]uint32(nil), w.GetDaysOfWeek()...)
		if days == nil {
			days = []uint32{}
		}
		schedules = append(schedules, BandwidthWindowDTO{
			DaysOfWeek:  days,
			StartMinute: w.GetStartMinute(),
			EndMinute:   w.GetEndMinute(),
			StartHHMM:   formatMinuteOfDay(w.GetStartMinute()),
			EndHHMM:     formatMinuteOfDay(w.GetEndMinute()),
			Overnight:   w.GetStartMinute() > w.GetEndMinute(),
			UseUTC:      w.GetUseUtc(),
			UploadBps:   w.GetUploadBps(),
			DownloadBps: w.GetDownloadBps(),
			Label:       w.GetLabel(),
		})
	}
	activeLabel := strings.TrimSpace(p.GetActiveWindowLabel())
	if activeLabel == "" {
		activeLabel = "global"
	}
	return BandwidthPolicyDTO{
		UploadBps:            p.GetUploadBps(),
		DownloadBps:          p.GetDownloadBps(),
		Schedules:            schedules,
		EffectiveUploadBps:   p.GetEffectiveUploadBps(),
		EffectiveDownloadBps: p.GetEffectiveDownloadBps(),
		ActiveWindowLabel:    activeLabel,
		UpdatedAt:            p.GetUpdatedAt(),
	}
}

const maxDiagnosticErrorRunes = 120

var (
	// diagnosticURLRE strips any URL-shaped token, including its query string, so
	// a gateway control URL with an embedded passkey can never reach the UI.
	diagnosticURLRE = regexp.MustCompile(`(?i)\b(?:https?|udp|wss?|ftp)://[^\s"'<>]+`)
	// diagnosticSecretRE strips credential-bearing key/value pairs that appear
	// outside a URL (e.g. a tracker passkey echoed in an error body).
	diagnosticSecretRE = regexp.MustCompile(`(?i)\b(passkey|pass_key|token|auth|key|sig|signature|secret)=([^\s&"'<>]+)`)
)

// sanitizeDiagnosticText makes a daemon error safe to display: one line, no
// URL/query string/passkey, at most maxDiagnosticErrorRunes characters. It is
// defensive re-sanitization; the daemon already guarantees short fixed tokens.
func sanitizeDiagnosticText(raw string) string {
	text := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if text == "" {
		return ""
	}
	text = diagnosticURLRE.ReplaceAllString(text, "[redacted-url]")
	text = diagnosticSecretRE.ReplaceAllString(text, "[redacted]")
	runes := []rune(text)
	if len(runes) > maxDiagnosticErrorRunes {
		text = string(runes[:maxDiagnosticErrorRunes])
	}
	return strings.TrimSpace(text)
}

// toPortMappingDTO projects the Core M16 port-mapping status into the JSON
// contract consumed by PortMappingCard.qml. A nil status keeps every key present
// with an empty mappings slice.
func toPortMappingDTO(p *pbv1.PortMappingStatus, nowUnix int64) PortMappingDTO {
	if p == nil {
		return PortMappingDTO{
			Mode:     "unknown",
			Protocol: "unknown",
			State:    "unknown",
			Mappings: []PortMappingEntryDTO{},
		}
	}
	mappings := make([]PortMappingEntryDTO, 0, len(p.GetMappings()))
	for _, m := range p.GetMappings() {
		if m == nil {
			continue
		}
		mappings = append(mappings, toPortMappingEntryDTO(m, nowUnix))
	}
	return PortMappingDTO{
		Enabled:        p.GetEnabled(),
		Mode:           daemon.FormatPortMappingMode(p.GetMode()),
		Protocol:       daemon.FormatPortMappingProtocol(p.GetProtocol()),
		State:          daemon.FormatPortMappingState(p.GetState()),
		ExternalIP:     strings.TrimSpace(p.GetExternalIp()),
		CGNATSuspected: p.GetCgnatSuspected(),
		DisabledReason: sanitizeDiagnosticText(p.GetDisabledReason()),
		RenewalsTotal:  p.GetRenewalsTotal(),
		FailuresTotal:  p.GetFailuresTotal(),
		AttemptCount:   p.GetAttemptCount(),
		LastSuccessAt:  p.GetLastSuccessAt(),
		LastError:      sanitizeDiagnosticText(p.GetLastError()),
		UpdatedAt:      p.GetUpdatedAt(),
		Mappings:       mappings,
	}
}

func toPortMappingEntryDTO(m *pbv1.PortMappingInfo, nowUnix int64) PortMappingEntryDTO {
	var leaseSeconds int64
	if expiresAt := m.GetLeaseExpiresAt(); expiresAt > nowUnix {
		leaseSeconds = expiresAt - nowUnix
	}
	return PortMappingEntryDTO{
		Transport:    strings.ToLower(strings.TrimSpace(m.GetTransport())),
		Purpose:      strings.ToLower(strings.TrimSpace(m.GetPurpose())),
		InternalPort: m.GetInternalPort(),
		ExternalPort: m.GetExternalPort(),
		LeaseSeconds: leaseSeconds,
		State:        daemon.FormatPortMappingEntryState(m.GetState()),
		Attempts:     m.GetAttemptCount(),
		LastError:    sanitizeDiagnosticText(m.GetLastError()),
	}
}

func toConnectionsDTO(in []*pbv1.PeerConnectionInfo) []ConnectionDTO {
	out := make([]ConnectionDTO, 0, len(in))
	for _, c := range in {
		if c == nil {
			continue
		}
		out = append(out, toConnectionDTO(c))
	}
	return out
}

func toConnectionDTO(c *pbv1.PeerConnectionInfo) ConnectionDTO {
	peerID := strings.TrimSpace(c.GetPeerId())
	short := strings.TrimSpace(c.GetPeerIdShort())
	if short == "" && len(peerID) > 8 {
		short = peerID[:8]
	}
	protocols := append([]string(nil), c.GetProtocols()...)
	if protocols == nil {
		protocols = []string{}
	}
	return ConnectionDTO{
		PeerID:          peerID,
		PeerIDShort:     short,
		UserID:          strings.TrimSpace(c.GetUserId()),
		Direction:       daemon.FormatPeerConnectionDirection(c.GetDirection()),
		Transport:       daemon.FormatPeerTransport(c.GetTransport()),
		Relayed:         c.GetRelayed(),
		Limited:         c.GetLimited(),
		RemoteAddr:      strings.TrimSpace(c.GetRemoteAddr()),
		OpenedAt:        c.GetOpenedAt(),
		LastActivityAt:  c.GetLastActivityAt(),
		Protocols:       protocols,
		ActiveStreams:   c.GetActiveStreams(),
		BytesIn:         c.GetBytesIn(),
		BytesOut:        c.GetBytesOut(),
		RateInBps:       c.GetRateInBps(),
		RateOutBps:      c.GetRateOutBps(),
		DiscoverySource: daemon.FormatPeerDiscoverySource(c.GetDiscoverySource()),
	}
}

func emptyConnectionSummaryDTO() ConnectionSummaryDTO {
	return ConnectionSummaryDTO{
		ByProtocol:  []ProtocolConnectionCounterDTO{},
		ByPlane:     []PlaneConnectionCounterDTO{},
		ByDiscovery: []DiscoverySourceCounterDTO{},
	}
}

func toConnectionSummaryDTO(s *pbv1.ConnectionSummary) ConnectionSummaryDTO {
	if s == nil {
		return emptyConnectionSummaryDTO()
	}
	byProtocol := make([]ProtocolConnectionCounterDTO, 0, len(s.GetByProtocol()))
	for _, p := range s.GetByProtocol() {
		if p == nil {
			continue
		}
		byProtocol = append(byProtocol, ProtocolConnectionCounterDTO{
			Protocol:    strings.TrimSpace(p.GetProtocol()),
			Connections: p.GetConnections(),
			Inbound:     p.GetInbound(),
			Outbound:    p.GetOutbound(),
		})
	}
	byPlane := make([]PlaneConnectionCounterDTO, 0, len(s.GetByPlane()))
	for _, p := range s.GetByPlane() {
		if p == nil {
			continue
		}
		byPlane = append(byPlane, PlaneConnectionCounterDTO{
			Plane:            strings.TrimSpace(p.GetPlane()),
			ActivePeers:      p.GetActivePeers(),
			ConnectedSeeders: p.GetConnectedSeeders(),
			BytesUploaded:    p.GetBytesUploaded(),
			BytesDownloaded:  p.GetBytesDownloaded(),
		})
	}
	byDiscovery := make([]DiscoverySourceCounterDTO, 0, len(s.GetByDiscovery()))
	for _, d := range s.GetByDiscovery() {
		if d == nil {
			continue
		}
		byDiscovery = append(byDiscovery, DiscoverySourceCounterDTO{
			Source: daemon.FormatPeerDiscoverySource(d.GetSource()),
			Peers:  d.GetPeers(),
		})
	}
	return ConnectionSummaryDTO{
		Total:         s.GetTotal(),
		Inbound:       s.GetInbound(),
		Outbound:      s.GetOutbound(),
		Relayed:       s.GetRelayed(),
		BytesInTotal:  s.GetBytesInTotal(),
		BytesOutTotal: s.GetBytesOutTotal(),
		ByProtocol:    byProtocol,
		ByPlane:       byPlane,
		ByDiscovery:   byDiscovery,
	}
}

func toTrackersDTO(in []*pbv1.TrackerStatusInfo) []TrackerDTO {
	out := make([]TrackerDTO, 0, len(in))
	for _, t := range in {
		if t == nil {
			continue
		}
		out = append(out, toTrackerDTO(t))
	}
	return out
}

func toTrackerDTO(t *pbv1.TrackerStatusInfo) TrackerDTO {
	return TrackerDTO{
		InfoHashHex:          strings.ToLower(strings.TrimSpace(t.GetInfoHashHex())),
		TrackerID:            strings.TrimSpace(t.GetTrackerId()),
		TrackerHost:          sanitizeTrackerHost(t.GetTrackerHost()),
		Protocol:             daemon.FormatTrackerProtocol(t.GetProtocol()),
		Tier:                 t.GetTier(),
		Origin:               daemon.FormatTrackerOrigin(t.GetOrigin()),
		State:                daemon.FormatTrackerState(t.GetState()),
		LastResultAt:         t.GetLastResultAt(),
		LastError:            sanitizeDiagnosticText(t.GetLastError()),
		NextAnnounceEstimate: t.GetNextAnnounceEstimate(),
		SwarmSeeders:         t.GetSwarmSeeders(),
		SwarmPeers:           t.GetSwarmPeers(),
		Private:              t.GetPrivate(),
		Injected:             t.GetInjected(),
	}
}

// deriveTrackerStates counts the loaded page. Core M17 exposes no server-side
// per-state totals, so these counts must never be presented as swarm-wide counts.
func deriveTrackerStates(trackers []*pbv1.TrackerStatusInfo) []TrackerStateCountDTO {
	counts := map[string]uint32{
		"active":   0,
		"idle":     0,
		"error":    0,
		"disabled": 0,
	}
	for _, t := range trackers {
		if t == nil {
			continue
		}
		state := daemon.FormatTrackerState(t.GetState())
		if _, ok := counts[state]; ok {
			counts[state]++
		}
	}
	order := []string{"active", "idle", "error", "disabled"}
	out := make([]TrackerStateCountDTO, 0, len(order))
	for _, state := range order {
		out = append(out, TrackerStateCountDTO{State: state, Count: counts[state]})
	}
	return out
}

// sanitizeTrackerHost rebuilds a tracker URL from scheme+host only. Paths,
// userinfo, query strings and passkeys are discarded defensively even though
// peerpolisd already redacts credential-bearing hosts.
func sanitizeTrackerHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		// peerpolisd documents the credential-bearing form as "https://[redacted]",
		// which is not a valid URL host literal. Preserve that display-only form.
		if scheme, authority, ok := splitSchemeAndAuthority(trimmed); ok && strings.EqualFold(authority, "[redacted]") {
			return scheme + "://[redacted]"
		}
		return sanitizeDiagnosticText(trimmed)
	}
	return parsed.Scheme + "://" + parsed.Host
}

func splitSchemeAndAuthority(raw string) (string, string, bool) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" || rest == "" {
		return "", "", false
	}
	authority := rest
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	return scheme, authority, authority != ""
}

// reachabilityTestGate decides whether the Core M16.1 action is enabled from
// the no-side-effect diagnostics support flag plus the M16 configuration gates.
// It never calls the RPC (the probe is side-effecting and cooldown-bound).
func reachabilityTestGate(supported bool, portMapping *pbv1.PortMappingStatus, natForced bool) (bool, string) {
	if !supported {
		return false, "unsupported"
	}
	if portMapping != nil {
		switch strings.TrimSpace(portMapping.GetDisabledReason()) {
		case "off":
			return false, "disabled_off"
		case "nat_disabled":
			return false, "disabled_nat"
		case "forced_private":
			return false, "disabled_forced_private"
		}
	}
	if natForced {
		return false, "disabled_forced_private"
	}
	if portMapping != nil && !portMapping.GetEnabled() {
		return false, "disabled_off"
	}
	return true, ""
}

// toReachabilityTargetDTO projects one tested endpoint. Text is bounded and
// lowercased; the vocabulary is the landed Core M16.1 one.
func toReachabilityTargetDTO(t *pbv1.PortReachabilityTargetResult) ReachabilityTargetDTO {
	if t == nil {
		return ReachabilityTargetDTO{Transport: "unknown", State: "unknown", MappingState: "unknown"}
	}
	return ReachabilityTargetDTO{
		Transport:    daemon.FormatPortReachabilityTransport(t.GetTransport()),
		Purpose:      strings.ToLower(strings.TrimSpace(t.GetPurpose())),
		InternalPort: t.GetInternalPort(),
		ExternalPort: t.GetExternalPort(),
		ExternalIP:   strings.TrimSpace(t.GetExternalIp()),
		State:        daemon.FormatPortReachabilityTargetState(t.GetState()),
		Evidence:     strings.ToLower(strings.TrimSpace(t.GetEvidence())),
		LatencyMS:    t.GetLatencyMs(),
		ErrorCode:    sanitizeDiagnosticText(t.GetErrorCode()),
		MappingState: daemon.FormatPortMappingEntryState(t.GetMappingState()),
	}
}

// toReachabilityTestResultDTO projects the Core M16.1 result into the stable
// client JSON shape. A nil result stays nil (the UI has no evidence to render).
// Staleness is the daemon's flag, defensively recomputed from valid_until so a
// stale result can never be rendered as current.
func toReachabilityTestResultDTO(p *pbv1.PortReachabilityTestResult, nowUnix int64) *ReachabilityTestResultDTO {
	if p == nil {
		return nil
	}
	targets := make([]ReachabilityTargetDTO, 0, len(p.GetTargets()))
	for _, t := range p.GetTargets() {
		if t == nil {
			continue
		}
		targets = append(targets, toReachabilityTargetDTO(t))
	}
	validUntil := p.GetValidUntil()
	stale := p.GetStale()
	if !stale && validUntil > 0 && nowUnix >= validUntil {
		stale = true
	}
	verdict := daemon.FormatPortReachabilityVerdict(p.GetVerdict())
	return &ReachabilityTestResultDTO{
		Verdict:           verdict,
		Targets:           targets,
		ExternalIP:        strings.TrimSpace(p.GetExternalIp()),
		TestedAt:          p.GetTestedAt(),
		ValidUntil:        validUntil,
		ElapsedMS:         p.GetElapsedMs(),
		ProberPeerIDShort: strings.TrimSpace(p.GetProberPeerIdShort()),
		ErrorCode:         sanitizeDiagnosticText(p.GetErrorCode()),
		RemediationKey:    sanitizeDiagnosticText(p.GetRemediationKey()),
		RetryAfterSeconds: p.GetRetryAfterSeconds(),
		MappingState:      daemon.FormatPortMappingState(p.GetMappingState()),
		Stale:             stale,
		TargetsTruncated:  p.GetTargetsTruncated(),
		Executed:          verdict == "open" || verdict == "closed" || verdict == "timeout",
	}
}

func toReasonCountsDTO(in []*pbv1.ReasonCount) []ReasonCountDTO {
	out := make([]ReasonCountDTO, 0, len(in))
	for _, rc := range in {
		if rc == nil {
			continue
		}
		out = append(out, ReasonCountDTO{
			Reason: strings.TrimSpace(rc.GetReason()),
			Count:  rc.GetCount(),
		})
	}
	return out
}

func toLibraryPromotionDTO(t *pbv1.LibraryPromotionTelemetry) *LibraryPromotionTelemetryDTO {
	if t == nil {
		return nil
	}
	return &LibraryPromotionTelemetryDTO{
		AutoPromote:                     t.GetAutoPromote(),
		AutoPromoteOrigins:              canonicalizeLibraryOrigins(t.GetAutoPromoteOrigins()),
		AutoPromoteMaxFileBytes:         t.GetAutoPromoteMaxFileBytes(),
		AutoPromoteMaxAlbumBytes:        t.GetAutoPromoteMaxAlbumBytes(),
		AutoPromoteMaxTotalBytes:        t.GetAutoPromoteMaxTotalBytes(),
		AutoPromoteMinFreeBytes:         t.GetAutoPromoteMinFreeBytes(),
		AutoPromoteMinFreePercent:       t.GetAutoPromoteMinFreePercent(),
		AutoPromotePinKind:              strings.ToLower(strings.TrimSpace(t.GetAutoPromotePinKind())),
		PromotedItemsTotal:              t.GetPromotedItemsTotal(),
		PromotedBytesTotal:              t.GetPromotedBytesTotal(),
		DuplicateItemsTotal:             t.GetDuplicateItemsTotal(),
		PreflightDedupeHitsTotal:        t.GetPreflightDedupeHitsTotal(),
		PreflightDedupeBytesTotal:       t.GetPreflightDedupeBytesTotal(),
		SkippedItemsTotal:               t.GetSkippedItemsTotal(),
		DeferredItemsTotal:              t.GetDeferredItemsTotal(),
		FailedItemsTotal:                t.GetFailedItemsTotal(),
		EvictionsTotal:                  t.GetEvictionsTotal(),
		EvictedBytesTotal:               t.GetEvictedBytesTotal(),
		SkipsByReason:                   toReasonCountsDTO(t.GetSkipsByReason()),
		FailuresByReason:                toReasonCountsDTO(t.GetFailuresByReason()),
		LibraryItems:                    t.GetLibraryItems(),
		LibraryBytes:                    t.GetLibraryBytes(),
		LibraryDedupeHits:               t.GetLibraryDedupeHits(),
		LibraryDuplicatesPreventedBytes: t.GetLibraryDuplicatesPreventedBytes(),
		LibraryAutoCachePins:            t.GetLibraryAutoCachePins(),
	}
}
