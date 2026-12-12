package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI M83: hide/restore a Recently Played album without touching play_history.
func (r *Router) handleRecentlyPlayedRemove(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	return r.handleRecentlyPlayedHidden(ctx, libStore, reqJSON, true)
}

func (r *Router) handleRecentlyPlayedRestore(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	return r.handleRecentlyPlayedHidden(ctx, libStore, reqJSON, false)
}

func (r *Router) handleRecentlyPlayedHidden(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte, hide bool) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req struct {
		AlbumKey string `json:"album_key"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	key := strings.TrimSpace(req.AlbumKey)
	if key == "" {
		return EncodeErrorCode("invalid_argument", errors.New("album_key is required"))
	}
	var err error
	if hide {
		err = libStore.HideRecentAlbum(ctx, key)
	} else {
		err = libStore.RestoreRecentAlbum(ctx, key)
	}
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"album_key": key, "hidden": hide})
}
