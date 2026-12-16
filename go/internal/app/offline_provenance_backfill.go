package app

import (
	"context"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 89: best-effort non-destructive startup backfill for existing
// offline_pins rows whose origin provenance is empty. It matches durable
// track_source_affinity, download_sessions and connected Core M44 library
// item provenance, and never fails startup on partial matches.
func (r *Router) backfillOfflinePinProvenance(ctx context.Context, offlineStore *library.OfflinePinStore,
	daemonClient *daemon.Client) {
	if r == nil || offlineStore == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	backfillCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	lookup := func(ctx context.Context) map[string]library.DaemonLibraryProvenance {
		if daemonClient == nil || !daemonClient.IsConnected() || !daemonClient.SupportsLibrary() {
			return nil
		}
		resp, err := daemonClient.ListLibraryPins(ctx, "", "", 500)
		if err != nil || resp == nil {
			return nil
		}
		out := make(map[string]library.DaemonLibraryProvenance)
		for _, pin := range resp.GetPins() {
			if pin == nil || pin.GetItem() == nil {
				continue
			}
			it := pin.GetItem()
			cid := strings.ToLower(strings.TrimSpace(it.GetContentId()))
			if cid == "" {
				continue
			}
			out[cid] = library.ProvenanceFromDaemonItem(it)
		}
		return out
	}
	_ = offlineStore.BackfillProvenance(backfillCtx, lookup)
}
