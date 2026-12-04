package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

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
