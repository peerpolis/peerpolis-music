package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type OfflineCancelRequest struct {
	ScopeType string `json:"scope_type"`
	ScopeID   string `json:"scope_id"`
}

func (r *Router) handleOfflineCancel(ctx context.Context, mgr *library.OfflinePinManager, store *library.OfflinePinStore, reqJSON []byte) []byte {
	if mgr == nil || store == nil {
		return EncodeError(errors.New("offline pin manager is not initialized"))
	}
	var req OfflineCancelRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid offline.cancel request: %w", err))
	}
	scopeType := req.ScopeType
	scopeID := req.ScopeID
	scopeKey := library.OfflineScopeKey(scopeType, scopeID, "")
	active := mgr.Cancel(scopeType, scopeID)
	if !active {
		norm, err := normalizeScopeForCancel(scopeType)
		if err != nil {
			return EncodeErrorCode("invalid_argument", err)
		}
		sid := scopeID
		if sid == "" && norm == library.OfflineScopeLiked {
			sid = library.OfflineScopeLiked
		}
		canceledRows, _ := store.MarkScopeCanceled(ctx, norm, sid)
		if canceledRows == 0 {
			return EncodeOK(map[string]any{
				"canceled": false, "reason": "not_running", "scope_key": scopeKey,
			})
		}
		scopeKey = library.OfflineScopeKey(norm, sid, "")
		_ = r.Emit("offline.progress", library.OfflineProgressEvent{
			ScopeKey: scopeKey, ScopeType: norm, ScopeID: sid,
			ScopeState: "canceled", CanceledTracks: canceledRows,
			ProgressText: "", Tracks: []library.OfflineTrackProgress{},
			UpdatedAtMS: time.Now().UTC().UnixMilli(),
		})
	}
	stats, _ := store.Stats(ctx)
	_ = r.Emit("offline.updated", map[string]any{
		"action": "cancel", "scope_key": scopeKey, "scope_type": scopeType,
		"scope_id": scopeID, "canceled": true, "stats": stats,
		"message": "Download canceled.",
	})
	return EncodeOK(map[string]any{
		"canceled": true, "scope_key": scopeKey, "stats": stats,
		"message": "Download canceled.",
	})
}

func normalizeScopeForCancel(raw string) (string, error) {
	switch raw {
	case library.OfflineScopeTrack, library.OfflineScopeAlbum, library.OfflineScopePlaylist, library.OfflineScopeLiked:
		return raw, nil
	default:
		return "", errors.New("unsupported offline scope_type")
	}
}
