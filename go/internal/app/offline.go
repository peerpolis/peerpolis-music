package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// OfflineDismissRequest is the offline.dismiss payload. It removes one
// terminal offline progress snapshot from the in-memory telemetry surface
// without touching offline pins, files, download sessions, or history.
type OfflineDismissRequest struct {
	ScopeType string `json:"scope_type,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
	TrackKey  string `json:"track_key,omitempty"`
}

// offlineDismissTerminalStates are the only scope states a progress card may
// dismiss. Active/paused downloads must be finished or canceled first so the
// Downloads surface never hides a live job.
var offlineDismissTerminalStates = map[string]bool{
	"done":     true,
	"partial":  true,
	"error":    true,
	"canceled": true,
}

// handleOfflineDismiss implements the Go-first dismissal path for terminal
// album/track/playlist/liked progress snapshots.
func (r *Router) handleOfflineDismiss(mgr *library.OfflinePinManager, hub *transferTelemetryHub, reqJSON []byte) []byte {
	if hub == nil {
		return EncodeErrorCode("internal", errors.New("Offline progress is not initialized."))
	}
	var req OfflineDismissRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid offline.dismiss request: %w", err))
	}
	scopeType, err := normalizeScopeForCancel(strings.ToLower(strings.TrimSpace(req.ScopeType)))
	if err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported offline scope_type."))
	}
	scopeID := strings.TrimSpace(req.ScopeID)
	trackKey := strings.TrimSpace(req.TrackKey)
	scopeKey := library.OfflineScopeKey(scopeType, scopeID, trackKey)
	if scopeKey == "" {
		return EncodeErrorCode("invalid_argument", errors.New("offline.dismiss requires a scope."))
	}
	activeID := scopeID
	if activeID == "" && scopeType == library.OfflineScopeTrack {
		activeID = trackKey
	}
	if mgr != nil && mgr.ScopeActive(scopeType, activeID) {
		return EncodeErrorCode("not_terminal", errors.New("Finish or cancel the download before dismissing it."))
	}
	ev, ok := hub.OfflineSnapshot(scopeKey)
	if !ok {
		return EncodeOK(map[string]any{
			"dismissed": false, "already_dismissed": true, "scope_key": scopeKey,
		})
	}
	if !offlineDismissTerminalStates[ev.ScopeState] {
		return EncodeErrorCode("not_terminal", errors.New("Finish or cancel the download before dismissing it."))
	}
	removed, dismissed := hub.DismissOfflineScope(scopeKey)
	if !dismissed {
		return EncodeOK(map[string]any{
			"dismissed": false, "already_dismissed": true, "scope_key": scopeKey,
		})
	}
	_ = r.Emit("offline.updated", map[string]any{
		"action": "dismiss", "scope_key": scopeKey,
		"scope_type": scopeType, "scope_id": scopeID,
		"state": removed.ScopeState,
	})
	return EncodeOK(map[string]any{
		"dismissed": true, "scope_key": scopeKey,
	})
}

func (r *Router) handleOfflineCancel(ctx context.Context, mgr *library.OfflinePinManager, store *library.OfflinePinStore, reqJSON []byte) []byte {
	if mgr == nil || store == nil {
		return EncodeError(errors.New("offline pin manager is not initialized"))
	}
	var req OfflineCancelRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid offline.cancel request: %w", err))
	}
	if _, err := normalizeScopeForCancel(req.ScopeType); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	res := r.cancelOfflineScope(ctx, req)
	if reason, _ := res["reason"].(string); reason == "invalid_argument" {
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported offline scope_type."))
	}
	return EncodeOK(res)
}

func normalizeScopeForCancel(raw string) (string, error) {
	switch raw {
	case library.OfflineScopeTrack, library.OfflineScopeAlbum, library.OfflineScopePlaylist, library.OfflineScopeLiked:
		return raw, nil
	default:
		return "", errors.New("unsupported offline scope_type")
	}
}
