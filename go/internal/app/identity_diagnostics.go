package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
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

type DiagnosticsDTO struct {
	DaemonConnected          bool                  `json:"daemon_connected"`
	NATReachability          string                `json:"nat_reachability"`
	InternetReachability     string                `json:"internet_reachability"`
	InternetReachable        bool                  `json:"internet_reachable"`
	NATReachabilityForced    bool                  `json:"nat_reachability_forced"`
	PortMapping              PortMappingDTO        `json:"port_mapping"`
	ActiveRelayAddrs         []string              `json:"active_relay_addrs"`
	DCUtRUpgradesTotal       uint64                `json:"dcutr_upgrades_total"`
	DHTRoutingTableSize      uint32                `json:"dht_routing_table_size"`
	DHTAvgLookupMS           float64               `json:"dht_avg_lookup_ms"`
	UltrapeerHitRate         float64               `json:"ultrapeer_hit_rate"`
	UltrapeerHitRatePct      float64               `json:"ultrapeer_hit_rate_pct"`
	StreamCacheBytes         uint64                `json:"stream_cache_bytes"`
	GroupPoolBytes           uint64                `json:"group_pool_bytes"`
	LastGCAt                 int64                 `json:"last_gc_at"`
	LastGCReclaimedBytes     uint64                `json:"last_gc_reclaimed_bytes"`
	LastAuditAt              int64                 `json:"last_audit_at"`
	LastAuditCorruptedChunks uint64                `json:"last_audit_corrupted_chunks"`
	LastAuditRepairedChunks  uint64                `json:"last_audit_repaired_chunks"`
	ActiveSwarms             []SwarmBottleneckDTO  `json:"active_swarms"`
	BandwidthPolicy          BandwidthPolicyDTO    `json:"bandwidth_policy"`
	HeadlessSeedbox          bool                  `json:"headless_seedbox"`
	MetricsAddr              string                `json:"metrics_addr,omitempty"`
	Debrid                   *DebridDiagnosticsDTO `json:"debrid,omitempty"`
}

type DiagnosticsRunGCRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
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
	debridSection := r.collectDebridDiagnostics(ctx)
	if client == nil || !client.IsConnected() {
		return EncodeOK(DiagnosticsDTO{
			DaemonConnected:       false,
			NATReachability:       "UNKNOWN",
			InternetReachability:  "unknown",
			InternetReachable:     false,
			NATReachabilityForced: false,
			PortMapping:           toPortMappingDTO(nil, time.Now().Unix()),
			ActiveRelayAddrs:      []string{},
			ActiveSwarms:          []SwarmBottleneckDTO{},
			BandwidthPolicy:       toBandwidthPolicyDTO(nil),
			Debrid:                &debridSection,
		})
	}
	resp, err := client.GetDiagnostics(ctx)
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
		swarms = append(swarms, SwarmBottleneckDTO{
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
		})
	}

	hitRate := resp.GetUltrapeerHitRate()
	now := time.Now().Unix()
	return EncodeOK(DiagnosticsDTO{
		DaemonConnected:          true,
		NATReachability:          daemon.FormatNATReachability(resp.GetNatReachability()),
		InternetReachability:     daemon.FormatInternetReachability(resp.GetInternetReachability()),
		InternetReachable:        resp.GetInternetReachable(),
		NATReachabilityForced:    resp.GetNatReachabilityForced(),
		PortMapping:              toPortMappingDTO(resp.GetPortMapping(), now),
		ActiveRelayAddrs:         relays,
		DCUtRUpgradesTotal:       resp.GetDcutrUpgradesTotal(),
		DHTRoutingTableSize:      resp.GetDhtRoutingTableSize(),
		DHTAvgLookupMS:           resp.GetDhtAvgLookupMs(),
		UltrapeerHitRate:         hitRate,
		UltrapeerHitRatePct:      hitRate * 100.0,
		StreamCacheBytes:         resp.GetStreamCacheBytes(),
		GroupPoolBytes:           resp.GetGroupPoolBytes(),
		LastGCAt:                 resp.GetLastGcAt(),
		LastGCReclaimedBytes:     resp.GetLastGcReclaimedBytes(),
		LastAuditAt:              resp.GetLastAuditAt(),
		LastAuditCorruptedChunks: resp.GetLastAuditCorruptedChunks(),
		LastAuditRepairedChunks:  resp.GetLastAuditRepairedChunks(),
		ActiveSwarms:             swarms,
		BandwidthPolicy:          toBandwidthPolicyDTO(resp.GetBandwidthPolicy()),
		HeadlessSeedbox:          resp.GetHeadlessSeedbox(),
		MetricsAddr:              resp.GetMetricsAddr(),
		Debrid:                   &debridSection,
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
