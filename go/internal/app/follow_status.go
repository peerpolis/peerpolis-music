package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// FollowedArtistStatusRequest resolves follow state from a navigation-known
// artist identity without loading full metadata.
type FollowedArtistStatusRequest struct {
	MBID string `json:"mbid,omitempty"`
	Name string `json:"name,omitempty"`
}

// FollowedArtistStatusResponse reports whether the identity is followed.
type FollowedArtistStatusResponse struct {
	Followed  bool   `json:"followed"`
	ArtistKey string `json:"artist_key"`
	Name      string `json:"name,omitempty"`
}

func (r *Router) handleLibraryFollowedArtistsStatus(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req FollowedArtistStatusRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.followedArtists.status request: %w", err))
		}
	}
	followed, key, name, err := libStore.FollowedArtistStatus(ctx, req.MBID, req.Name)
	if err != nil {
		return EncodeError(fmt.Errorf("library.followedArtists.status: %w", err))
	}
	return EncodeOK(FollowedArtistStatusResponse{Followed: followed, ArtistKey: key, Name: name})
}
