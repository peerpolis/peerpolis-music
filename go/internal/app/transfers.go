package app

import (
	"context"
)

func (r *Router) handleTransfersSummary(ctx context.Context, hub *transferTelemetryHub) []byte {
	if hub == nil {
		snap := telemetrySnapshot{Rows: []telemetryRow{}, ActiveDownloads: 0}
		if r.albumWarmup != nil {
			snap.Warmup = r.albumWarmup.Counters()
		}
		return EncodeOK(snap)
	}
	snap := hub.Snapshot(ctx)
	if r.albumWarmup != nil {
		snap.Warmup = r.albumWarmup.Counters()
	}
	return EncodeOK(snap)
}
