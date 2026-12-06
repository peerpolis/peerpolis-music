package app

import (
	"context"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 27.1: missing-state projection for the unified library.
//
// A pin's `library_state` is the last observation the client has of the
// daemon-owned canonical file: "present" or "missing" (empty means never
// observed; legacy client-side copies never carry a canonical state).
//
// The projection is deliberately conservative:
//   - only pinned rows are candidates,
//   - only deliberate pins count (auto-cache/prefetch are evictable cache and a
//     missing cache entry is not a data-loss event),
//   - only an explicit "missing" observation counts; an unobserved row must not
//     raise the banner.
const offlinePinHealthCheckLimit = 500

// projectMissingPinned derives the QML-consumable missing map from pin rows.
//
// `keys` contains the track key, the recording MBID and the `album:<scope_id>`
// scope key so it can be consumed directly by AlbumView's existing lookup
// (album MBID, "album:"+album MBID, canonical track key). `scopes` carries
// per-scope counts for the banner copy.
func projectMissingPinned(pins []library.OfflinePin) map[string]any {
	keys := make(map[string]bool)
	scopes := make(map[string]int)
	count := 0
	for _, pin := range pins {
		if pin.Status != library.OfflineStatusPinned {
			continue
		}
		if library.NormalizePinKind(pin.PinKind) != library.PinKindDeliberate {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(pin.LibraryState), "missing") {
			continue
		}
		count++
		if key := strings.TrimSpace(pin.TrackKey); key != "" {
			keys[key] = true
		}
		if mbid := strings.TrimSpace(pin.RecordingMBID); mbid != "" {
			keys[mbid] = true
		}
		scopeType := strings.ToLower(strings.TrimSpace(pin.ScopeType))
		scopeID := strings.TrimSpace(pin.ScopeID)
		if scopeType == library.OfflineScopeAlbum && scopeID != "" {
			keys["album:"+scopeID] = true
		}
		if scopeType != "" {
			scopes[scopeType+":"+scopeID]++
		}
	}
	return map[string]any{
		"count":  count,
		"keys":   keys,
		"scopes": scopes,
	}
}

// refreshOfflinePinLibraryHealth re-observes the daemon state of canonical
// pinned items and persists it so the next offline.list projection reflects
// reality (used after a library scan, which can reattach moved files).
//
// It never invents a missing state: RPC errors leave the stored observation
// untouched. Returns the number of rows checked and observed missing.
func (r *Router) refreshOfflinePinLibraryHealth(ctx context.Context) (checked, missing int) {
	if r == nil || r.offlineStore == nil || r.daemonClient == nil ||
		!r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return 0, 0
	}
	pins, err := r.offlineStore.ListPins(ctx, "", "", library.OfflineStatusPinned)
	if err != nil {
		return 0, 0
	}
	for _, pin := range pins {
		if checked >= offlinePinHealthCheckLimit {
			break
		}
		contentID := strings.TrimSpace(pin.ContentID)
		if contentID == "" {
			continue
		}
		checked++
		resp, err := r.daemonClient.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: contentID})
		if err != nil {
			// Keep the previous observation; an RPC failure is not a missing answer.
			continue
		}
		state := "missing"
		if resp != nil && resp.GetFound() {
			state = "present"
			if item := resp.GetItem(); item != nil && strings.EqualFold(strings.TrimSpace(item.GetState()), "missing") {
				state = "missing"
			}
		}
		if state == "missing" {
			missing++
		}
		if strings.EqualFold(strings.TrimSpace(pin.LibraryState), state) {
			continue
		}
		_ = r.offlineStore.SetPinLibraryHealth(ctx, pin.PinID, state)
	}
	return checked, missing
}

// pinMissingFromLibrary reports whether a pinned row was last observed missing
// in the daemon library. Used by the pin planner/manager to stop treating a
// dead canonical path as an already-downloaded item.
func pinMissingFromLibrary(pin library.OfflinePin) bool {
	return pin.Status == library.OfflineStatusPinned &&
		strings.EqualFold(strings.TrimSpace(pin.LibraryState), "missing")
}
