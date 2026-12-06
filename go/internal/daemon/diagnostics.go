package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	// MinUploadCapBytesPerSec enforces PeerPolis's Public Reciprocity Principle floor (16 KiB/s)
	// whenever a non-zero upload cap is configured. 0 means unlimited.
	MinUploadCapBytesPerSec uint64 = 16 * 1024

	// MinutesPerDay is the number of minutes in a 24-hour day (valid minute-of-day: 0..1439).
	MinutesPerDay uint32 = 24 * 60
)

var (
	// ErrUploadFloorViolation is returned when a non-zero upload cap is below 16 KiB/s.
	ErrUploadFloorViolation = fmt.Errorf("bandwidth policy: non-zero upload_bps must be at least %d bytes/sec (16 KiB/s) to preserve reciprocity", MinUploadCapBytesPerSec)

	// ErrInvalidBandwidthWindow is returned when a schedule window has invalid weekday or minute bounds.
	ErrInvalidBandwidthWindow = errors.New("bandwidth policy: invalid schedule window")
)

// ValidateBandwidthPolicy validates global and scheduled bandwidth caps locally before RPC dispatch.
// Preserves 0 = unlimited and strictly enforces the non-zero >= 16 KiB/s upload reciprocity floor.
// Supports overnight wrap-around schedule windows where start_minute > end_minute (e.g. 23:00-06:00).
func ValidateBandwidthPolicy(p *pbv1.BandwidthPolicy) error {
	if p == nil {
		return errors.New("bandwidth policy must not be nil")
	}
	if p.GetUploadBps() > 0 && p.GetUploadBps() < MinUploadCapBytesPerSec {
		return fmt.Errorf("%w: global upload_bps=%d", ErrUploadFloorViolation, p.GetUploadBps())
	}
	for i, w := range p.GetSchedules() {
		if w == nil {
			return fmt.Errorf("%w: schedule[%d] is nil", ErrInvalidBandwidthWindow, i)
		}
		if w.GetStartMinute() >= MinutesPerDay || w.GetEndMinute() >= MinutesPerDay {
			return fmt.Errorf("%w: schedule[%d] start_minute (%d) and end_minute (%d) must be in [0, 1439]",
				ErrInvalidBandwidthWindow, i, w.GetStartMinute(), w.GetEndMinute())
		}
		if w.GetStartMinute() == w.GetEndMinute() {
			return fmt.Errorf("%w: schedule[%d] start_minute and end_minute must differ (%d)",
				ErrInvalidBandwidthWindow, i, w.GetStartMinute())
		}
		for _, d := range w.GetDaysOfWeek() {
			if d > 6 {
				return fmt.Errorf("%w: schedule[%d] invalid day_of_week %d (expected 0=Sun..6=Sat)",
					ErrInvalidBandwidthWindow, i, d)
			}
		}
		if w.GetUploadBps() > 0 && w.GetUploadBps() < MinUploadCapBytesPerSec {
			return fmt.Errorf("%w: schedule[%d] upload_bps=%d", ErrUploadFloorViolation, i, w.GetUploadBps())
		}
	}
	return nil
}

// GetBandwidthPolicy fetches the active bandwidth governance policy and effective caps from peerpolisd.
func (c *Client) GetBandwidthPolicy(ctx context.Context) (*pbv1.BandwidthPolicy, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.GetBandwidthPolicy(ctx, &pbv1.GetBandwidthPolicyRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetPolicy(), nil
}

// SetBandwidthPolicy validates and updates the bandwidth governance policy on peerpolisd.
func (c *Client) SetBandwidthPolicy(ctx context.Context, policy *pbv1.BandwidthPolicy) (*pbv1.BandwidthPolicy, error) {
	if err := ValidateBandwidthPolicy(policy); err != nil {
		return nil, err
	}
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.SetBandwidthPolicy(ctx, &pbv1.SetBandwidthPolicyRequest{
		Policy: policy,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetPolicy(), nil
}

const (
	// DefaultConnectionsLimit / MaxConnectionsLimit mirror the Core M17 contract.
	DefaultConnectionsLimit uint32 = 50
	MaxConnectionsLimit     uint32 = 200
	// DefaultTrackersLimit / MaxTrackersLimit mirror the Core M17 contract.
	DefaultTrackersLimit uint32 = 100
	MaxTrackersLimit     uint32 = 500
)

// DiagnosticsPageRequest is the client-owned pagination request for
// diagnostics.get. Zero limits ask for the daemon defaults.
type DiagnosticsPageRequest struct {
	ConnectionsOffset uint32
	ConnectionsLimit  uint32
	TrackersOffset    uint32
	TrackersLimit     uint32
}

// NormalizeDiagnosticsPageRequest applies the documented defaults and clamps.
// Offsets are passed through verbatim; an offset past the end is a valid page
// that the daemon answers with empty slices and intact totals.
func NormalizeDiagnosticsPageRequest(req DiagnosticsPageRequest) DiagnosticsPageRequest {
	if req.ConnectionsLimit == 0 {
		req.ConnectionsLimit = DefaultConnectionsLimit
	}
	if req.ConnectionsLimit > MaxConnectionsLimit {
		req.ConnectionsLimit = MaxConnectionsLimit
	}
	if req.TrackersLimit == 0 {
		req.TrackersLimit = DefaultTrackersLimit
	}
	if req.TrackersLimit > MaxTrackersLimit {
		req.TrackersLimit = MaxTrackersLimit
	}
	return req
}

// GetDiagnosticsPage fetches live diagnostics with bounded connection/tracker
// pagination. Zero limits use the daemon defaults (50/100), clamped to
// [1..200]/[1..500].
func (c *Client) GetDiagnosticsPage(ctx context.Context, req DiagnosticsPageRequest) (*pbv1.GetDiagnosticsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	req = NormalizeDiagnosticsPageRequest(req)
	return svc.GetDiagnostics(ctx, &pbv1.GetDiagnosticsRequest{
		ConnectionsOffset: req.ConnectionsOffset,
		ConnectionsLimit:  req.ConnectionsLimit,
		TrackersOffset:    req.TrackersOffset,
		TrackersLimit:     req.TrackersLimit,
	})
}

// GetDiagnostics preserves the pre-M25 signature for existing callers.
func (c *Client) GetDiagnostics(ctx context.Context) (*pbv1.GetDiagnosticsResponse, error) {
	return c.GetDiagnosticsPage(ctx, DiagnosticsPageRequest{})
}

// RunStorageGC triggers a storage garbage collection pass on peerpolisd.
func (c *Client) RunStorageGC(ctx context.Context, dryRun bool) (*pbv1.RunStorageGCResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.RunStorageGC(ctx, &pbv1.RunStorageGCRequest{
		DryRun: dryRun,
	})
}

// RunIntegrityAudit triggers a storage chunk integrity audit (with optional auto-repair) on peerpolisd.
func (c *Client) RunIntegrityAudit(ctx context.Context, groupID string, skipRepair bool) (*pbv1.RunIntegrityAuditResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.RunIntegrityAudit(ctx, &pbv1.RunIntegrityAuditRequest{
		GroupId:    strings.TrimSpace(groupID),
		SkipRepair: skipRepair,
	})
}

// RunPortReachabilityTest asks peerpolisd to run the Core M16.1 bounded
// reachability self-test. Precondition outcomes (disabled, cgnat, no_mapping,
// no_peer, cooldown, unsupported) are returned as data on the result; only
// transport and request errors surface as errors. transports empty asks the
// daemon to select every currently mapped, testable endpoint; timeoutMS 0 uses
// the daemon default.
func (c *Client) RunPortReachabilityTest(ctx context.Context, transports []pbv1.PortReachabilityTransport, timeoutMS uint32) (*pbv1.PortReachabilityTestResult, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.RunPortReachabilityTest(ctx, &pbv1.RunPortReachabilityTestRequest{
		Transports: transports,
		TimeoutMs:  timeoutMS,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetResult(), nil
}

// FormatNATReachability maps pbv1.NATReachability to a canonical badge string.
func FormatNATReachability(r pbv1.NATReachability) string {
	switch r {
	case pbv1.NATReachability_NAT_REACHABILITY_PUBLIC:
		return "PUBLIC"
	case pbv1.NATReachability_NAT_REACHABILITY_PRIVATE:
		return "PRIVATE"
	case pbv1.NATReachability_NAT_REACHABILITY_RELAYED:
		return "RELAYED"
	default:
		return "UNKNOWN"
	}
}

// FormatInternetReachability maps pbv1.InternetReachability to the snake_case
// vocabulary consumed by the Diagnostics port-mapping card. "unreachable" is a
// client-side presentation state: the mirrored Core M16 enum has no member for it.
func FormatInternetReachability(r pbv1.InternetReachability) string {
	switch r {
	case pbv1.InternetReachability_INTERNET_REACHABILITY_REACHABLE_DIRECT:
		return "reachable_direct"
	case pbv1.InternetReachability_INTERNET_REACHABILITY_MAPPED_UNVERIFIED:
		return "mapped_unverified"
	case pbv1.InternetReachability_INTERNET_REACHABILITY_RELAYED_ONLY:
		return "relayed_only"
	case pbv1.InternetReachability_INTERNET_REACHABILITY_CGNAT_SUSPECTED:
		return "cgnat_suspected"
	default:
		return "unknown"
	}
}

// FormatPortMappingMode maps pbv1.PortMappingMode to a snake_case mode string.
func FormatPortMappingMode(m pbv1.PortMappingMode) string {
	switch m {
	case pbv1.PortMappingMode_PORT_MAPPING_MODE_AUTO:
		return "auto"
	case pbv1.PortMappingMode_PORT_MAPPING_MODE_UPNP:
		return "upnp"
	case pbv1.PortMappingMode_PORT_MAPPING_MODE_NATPMP:
		return "natpmp"
	case pbv1.PortMappingMode_PORT_MAPPING_MODE_OFF:
		return "off"
	default:
		return "unknown"
	}
}

// FormatPortMappingProtocol maps pbv1.PortMappingProtocol to a snake_case
// protocol string. "none" is reserved for a future explicit no-gateway state.
func FormatPortMappingProtocol(p pbv1.PortMappingProtocol) string {
	switch p {
	case pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_UPNP:
		return "upnp"
	case pbv1.PortMappingProtocol_PORT_MAPPING_PROTOCOL_NATPMP:
		return "natpmp"
	default:
		return "unknown"
	}
}

// FormatPortMappingState maps pbv1.PortMappingState to the client vocabulary.
// PARTIAL is presented as "degraded"; UNAVAILABLE means no gateway could be
// engaged and is presented as "error" so the UI can surface the reason.
func FormatPortMappingState(s pbv1.PortMappingState) string {
	switch s {
	case pbv1.PortMappingState_PORT_MAPPING_STATE_DISABLED:
		return "disabled"
	case pbv1.PortMappingState_PORT_MAPPING_STATE_DISCOVERING:
		return "discovering"
	case pbv1.PortMappingState_PORT_MAPPING_STATE_ACTIVE:
		return "active"
	case pbv1.PortMappingState_PORT_MAPPING_STATE_PARTIAL:
		return "degraded"
	case pbv1.PortMappingState_PORT_MAPPING_STATE_UNAVAILABLE,
		pbv1.PortMappingState_PORT_MAPPING_STATE_ERROR:
		return "error"
	default:
		return "unknown"
	}
}

// FormatPortMappingEntryState maps a single lease state to the client
// vocabulary. CONFLICT is surfaced as "error" because the port could not be
// reserved for this transport.
func FormatPortMappingEntryState(s pbv1.PortMappingEntryState) string {
	switch s {
	case pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_PENDING:
		return "pending"
	case pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_ACTIVE:
		return "active"
	case pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_CONFLICT,
		pbv1.PortMappingEntryState_PORT_MAPPING_ENTRY_STATE_ERROR:
		return "error"
	default:
		return "unknown"
	}
}

// FormatPeerConnectionDirection maps the connection direction enum.
func FormatPeerConnectionDirection(d pbv1.PeerConnectionDirection) string {
	switch d {
	case pbv1.PeerConnectionDirection_PEER_CONNECTION_DIRECTION_INBOUND:
		return "inbound"
	case pbv1.PeerConnectionDirection_PEER_CONNECTION_DIRECTION_OUTBOUND:
		return "outbound"
	default:
		return "unknown"
	}
}

// FormatPeerTransport maps the transport enum.
func FormatPeerTransport(t pbv1.PeerTransport) string {
	switch t {
	case pbv1.PeerTransport_PEER_TRANSPORT_TCP:
		return "tcp"
	case pbv1.PeerTransport_PEER_TRANSPORT_QUIC:
		return "quic"
	case pbv1.PeerTransport_PEER_TRANSPORT_WEBTRANSPORT:
		return "webtransport"
	case pbv1.PeerTransport_PEER_TRANSPORT_OTHER:
		return "other"
	default:
		return "unknown"
	}
}

// FormatPeerDiscoverySource maps the discovery source enum.
func FormatPeerDiscoverySource(s pbv1.PeerDiscoverySource) string {
	switch s {
	case pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_INBOUND:
		return "inbound"
	case pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_MDNS:
		return "mdns"
	case pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_DHT:
		return "dht"
	case pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_PRIVATE_PEX:
		return "private_pex"
	case pbv1.PeerDiscoverySource_PEER_DISCOVERY_SOURCE_MANUAL:
		return "manual"
	default:
		return "unknown"
	}
}

// FormatTrackerProtocol maps the tracker protocol enum.
func FormatTrackerProtocol(p pbv1.TrackerProtocol) string {
	switch p {
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_HTTP:
		return "http"
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_HTTPS:
		return "https"
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_UDP:
		return "udp"
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_WS:
		return "ws"
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_WSS:
		return "wss"
	case pbv1.TrackerProtocol_TRACKER_PROTOCOL_OTHER:
		return "other"
	default:
		return "unknown"
	}
}

// FormatTrackerOrigin maps the tracker origin enum.
func FormatTrackerOrigin(o pbv1.TrackerOrigin) string {
	switch o {
	case pbv1.TrackerOrigin_TRACKER_ORIGIN_METAINFO:
		return "metainfo"
	case pbv1.TrackerOrigin_TRACKER_ORIGIN_MAGNET:
		return "magnet"
	case pbv1.TrackerOrigin_TRACKER_ORIGIN_REQUEST:
		return "request"
	case pbv1.TrackerOrigin_TRACKER_ORIGIN_CONFIG:
		return "config"
	default:
		return "unknown"
	}
}

// FormatTrackerState maps the tracker state enum.
func FormatTrackerState(s pbv1.TrackerState) string {
	switch s {
	case pbv1.TrackerState_TRACKER_STATE_ACTIVE:
		return "active"
	case pbv1.TrackerState_TRACKER_STATE_IDLE:
		return "idle"
	case pbv1.TrackerState_TRACKER_STATE_ERROR:
		return "error"
	case pbv1.TrackerState_TRACKER_STATE_DISABLED:
		return "disabled"
	default:
		return "unknown"
	}
}

// FormatPortReachabilityVerdict maps the Core M16.1 verdict enum to the stable
// snake_case vocabulary consumed by the Diagnostics card. UNSPECIFIED and any
// future/unknown member become "unknown" so the UI never guesses a state.
func FormatPortReachabilityVerdict(v pbv1.PortReachabilityVerdict) string {
	switch v {
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_OPEN:
		return "open"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_CLOSED:
		return "closed"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_CGNAT:
		return "cgnat"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_TIMEOUT:
		return "timeout"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_NO_PEER:
		return "no_peer"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_COOLDOWN:
		return "cooldown"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_DISABLED:
		return "disabled"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_NO_MAPPING:
		return "no_mapping"
	case pbv1.PortReachabilityVerdict_PORT_REACHABILITY_VERDICT_UNSUPPORTED:
		return "unsupported"
	default:
		return "unknown"
	}
}

// FormatPortReachabilityTransport maps the tested transport enum to the stable
// snake_case vocabulary; the UI localizes the label.
func FormatPortReachabilityTransport(t pbv1.PortReachabilityTransport) string {
	switch t {
	case pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_LIBP2P_TCP:
		return "libp2p_tcp"
	case pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_LIBP2P_QUIC:
		return "libp2p_quic"
	case pbv1.PortReachabilityTransport_PORT_REACHABILITY_TRANSPORT_PUBLIC_BT_TCP:
		return "public_bt_tcp"
	default:
		return "unknown"
	}
}

// FormatPortReachabilityTargetState maps a per-target outcome to the stable
// snake_case vocabulary.
func FormatPortReachabilityTargetState(s pbv1.PortReachabilityTargetState) string {
	switch s {
	case pbv1.PortReachabilityTargetState_PORT_REACHABILITY_TARGET_STATE_OPEN:
		return "open"
	case pbv1.PortReachabilityTargetState_PORT_REACHABILITY_TARGET_STATE_CLOSED:
		return "closed"
	case pbv1.PortReachabilityTargetState_PORT_REACHABILITY_TARGET_STATE_TIMEOUT:
		return "timeout"
	case pbv1.PortReachabilityTargetState_PORT_REACHABILITY_TARGET_STATE_UNSUPPORTED:
		return "unsupported"
	default:
		return "unknown"
	}
}
