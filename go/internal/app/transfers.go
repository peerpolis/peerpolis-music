package app

import (
	"context"
)

func (r *Router) handleTransfersSummary(ctx context.Context, hub *transferTelemetryHub) []byte {
	if hub == nil {
		return EncodeOK(telemetrySnapshot{Rows: []telemetryRow{}, ActiveDownloads: 0})
	}
	return EncodeOK(hub.Snapshot(ctx))
}
