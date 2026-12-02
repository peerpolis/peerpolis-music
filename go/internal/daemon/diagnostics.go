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

// GetDiagnostics fetches live NAT, relay, DHT, Ultrapeer, storage hygiene, and active swarm diagnostics.
func (c *Client) GetDiagnostics(ctx context.Context) (*pbv1.GetDiagnosticsResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.GetDiagnostics(ctx, &pbv1.GetDiagnosticsRequest{})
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
