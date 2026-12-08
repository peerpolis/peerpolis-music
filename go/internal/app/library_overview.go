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

const (
	defaultLibraryOverviewSectionLimit = 20
	maxLibraryOverviewSectionLimit     = 200
)

// LibraryOverviewRequest is the optional request payload for library.overview.
type LibraryOverviewRequest struct {
	Query        string `json:"query,omitempty"`
	SectionLimit int    `json:"section_limit,omitempty"`
}

// LibraryOverviewSectionCounts reports total matching counts across all four library sections.
type LibraryOverviewSectionCounts struct {
	LikedSongs      int `json:"liked_songs"`
	Playlists       int `json:"playlists"`
	SavedAlbums     int `json:"saved_albums"`
	FollowedArtists int `json:"followed_artists"`
}

// LibraryOverviewResponse returns bounded snapshots and counts for Your Library's "All" tab.
type LibraryOverviewResponse struct {
	LikedSongs      []library.LikedSong          `json:"liked_songs"`
	LikedKeys       []string                     `json:"liked_keys"`
	Playlists       []library.PlaylistSummary    `json:"playlists"`
	SavedAlbums     []library.SavedAlbum         `json:"saved_albums"`
	FollowedArtists []library.FollowedArtist     `json:"followed_artists"`
	Counts          LibraryOverviewSectionCounts `json:"counts"`
	SectionLimit    int                          `json:"section_limit"`
	DaemonConnected bool                         `json:"daemon_connected"`
}

func clampLibraryOverviewLimit(limit int) int {
	if limit <= 0 {
		return defaultLibraryOverviewSectionLimit
	}
	if limit > maxLibraryOverviewSectionLimit {
		return maxLibraryOverviewSectionLimit
	}
	return limit
}

func filterAndBound[T any](items []T, limit int, match func(T) bool) ([]T, int) {
	matched := make([]T, 0, len(items))
	for _, it := range items {
		if match == nil || match(it) {
			matched = append(matched, it)
		}
	}
	total := len(matched)
	if total > limit {
		matched = matched[:limit]
	}
	if matched == nil {
		matched = make([]T, 0)
	}
	return matched, total
}

func (r *Router) handleLibraryOverview(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.overview"); err != nil {
		return EncodeError(err)
	}
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}

	var req LibraryOverviewRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.overview request: %w", err))
		}
	}

	limit := clampLibraryOverviewLimit(req.SectionLimit)
	query := strings.TrimSpace(req.Query)
	lowerQ := strings.ToLower(query)

	likedSongs, err := libStore.ListLikedSongs(ctx, query, limit, 0)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview liked_songs: %w", err))
	}
	if likedSongs == nil {
		likedSongs = make([]library.LikedSong, 0)
	}
	likedTotal, err := libStore.CountLikedSongs(ctx, query)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview liked_songs count: %w", err))
	}

	likedKeys, err := libStore.LikedTrackKeys(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview liked_keys: %w", err))
	}
	if likedKeys == nil {
		likedKeys = make([]string, 0)
	}

	allPlaylists, err := libStore.ListPlaylists(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview playlists: %w", err))
	}
	playlists, playlistsTotal := filterAndBound(allPlaylists, limit, func(p library.PlaylistSummary) bool {
		if lowerQ == "" {
			return true
		}
		return strings.Contains(strings.ToLower(p.Name), lowerQ) ||
			strings.Contains(strings.ToLower(p.Description), lowerQ)
	})

	allAlbums, err := libStore.ListSavedAlbums(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview saved_albums: %w", err))
	}
	savedAlbums, albumsTotal := filterAndBound(allAlbums, limit, func(a library.SavedAlbum) bool {
		if lowerQ == "" {
			return true
		}
		return strings.Contains(strings.ToLower(a.Title), lowerQ) ||
			strings.Contains(strings.ToLower(a.ArtistName), lowerQ)
	})

	allArtists, err := libStore.ListFollowedArtists(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.overview followed_artists: %w", err))
	}
	followedArtists, artistsTotal := filterAndBound(allArtists, limit, func(a library.FollowedArtist) bool {
		if lowerQ == "" {
			return true
		}
		return strings.Contains(strings.ToLower(a.Name), lowerQ) ||
			strings.Contains(strings.ToLower(a.Disambiguation), lowerQ)
	})

	return EncodeOK(LibraryOverviewResponse{
		LikedSongs:      likedSongs,
		LikedKeys:       likedKeys,
		Playlists:       playlists,
		SavedAlbums:     savedAlbums,
		FollowedArtists: followedArtists,
		Counts: LibraryOverviewSectionCounts{
			LikedSongs:      likedTotal,
			Playlists:       playlistsTotal,
			SavedAlbums:     albumsTotal,
			FollowedArtists: artistsTotal,
		},
		SectionLimit:    limit,
		DaemonConnected: r.isDaemonConnected(),
	})
}
