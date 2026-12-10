package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (r *Router) handleTransfersSummary(ctx context.Context, hub *transferTelemetryHub) []byte {
	inspectStats := func() *resolvers.InspectCacheStats {
		r.mu.RLock()
		albumSources := r.albumSources
		r.mu.RUnlock()
		if albumSources == nil {
			return nil
		}
		stats := albumSources.InspectCacheStats()
		return &stats
	}
	if hub == nil {
		snap := telemetrySnapshot{Rows: []telemetryRow{}, ActiveDownloads: 0}
		if r.albumWarmup != nil {
			snap.Warmup = r.albumWarmup.Counters()
		}
		snap.InspectCache = inspectStats()
		return EncodeOK(snap)
	}
	snap := hub.Snapshot(ctx)
	if r.albumWarmup != nil {
		snap.Warmup = r.albumWarmup.Counters()
	}
	snap.InspectCache = inspectStats()
	return EncodeOK(snap)
}

// handleTransfersClose closes one daemon transfer (drop_cache=false).
func (r *Router) handleTransfersClose(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	}
	var req struct {
		TransferID string `json:"transfer_id,omitempty"`
		DropCache  bool   `json:"drop_cache,omitempty"`
	}
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid transfers.close request."))
	}
	if strings.TrimSpace(req.TransferID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("transfer_id is required."))
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := client.CloseTransfer(callCtx, &pbv1.CloseTransferRequest{
		TransferId: strings.TrimSpace(req.TransferID), DropCache: req.DropCache,
	})
	if err != nil {
		switch {
		case errors.Is(err, daemon.ErrCloseTransferUnsupported):
			return EncodeErrorCode("unsupported_daemon", errors.New("This peerpolisd build does not support closing transfers."))
		case status.Code(err) == codes.NotFound:
			return EncodeErrorCode("not_found", errors.New("Transfer not found."))
		default:
			return EncodeErrorCode("internal", errors.New("Could not close the transfer."))
		}
	}
	warnings := make([]string, 0, len(resp.GetWarnings()))
	for _, w := range resp.GetWarnings() {
		warnings = append(warnings, debuglog.SanitizeText(w))
	}
	return EncodeOK(map[string]any{
		"closed_transfer_ids": append([]string{}, resp.GetClosedTransferIds()...),
		"closed_count":        resp.GetClosedCount(),
		"reclaimed_bytes":     resp.GetReclaimedBytes(),
		"already_closed":      resp.GetAlreadyClosed(),
		"warnings":            warnings,
	})
}
