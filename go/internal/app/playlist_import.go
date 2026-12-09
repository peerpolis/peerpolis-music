package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 57: playlist import command.
//
// Client-local by contract: parsing, matching and persistence live in
// go/internal/library; this handler only validates the envelope, maps typed
// import errors to stable codes and emits one library.updated event when
// something changed. It never touches the daemon, the metadata aggregator, a
// resolver or the network.

type playlistImportRequest struct {
	LocalPath  string `json:"local_path"`
	PlaylistID string `json:"playlist_id"`
	Name       string `json:"name"`
	Format     string `json:"format"`
	DryRun     bool   `json:"dry_run"`
}

type playlistImportEntry struct {
	Index     int    `json:"index"`
	Display   string `json:"display"`
	Artist    string `json:"artist"`
	Title     string `json:"title"`
	Action    string `json:"action"`
	MatchTier string `json:"match_tier,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type playlistImportUnmatchedEntry struct {
	Index   int    `json:"index"`
	Display string `json:"display"`
	Reason  string `json:"reason"`
}

type playlistImportResponse struct {
	DryRun               bool                           `json:"dry_run"`
	Format               string                         `json:"format"`
	DetectedEntries      int                            `json:"detected_entries"`
	Matched              int                            `json:"matched"`
	WouldAdd             int                            `json:"would_add"`
	Added                int                            `json:"added"`
	Duplicates           int                            `json:"duplicates"`
	DuplicatesInFile     int                            `json:"duplicates_in_file"`
	DuplicatesInPlaylist int                            `json:"duplicates_in_playlist"`
	Unmatched            int                            `json:"unmatched"`
	IdentityOnly         int                            `json:"identity_only"`
	PlaylistID           string                         `json:"playlist_id"`
	PlaylistCreated      bool                           `json:"playlist_created"`
	SuggestedName        string                         `json:"suggested_name,omitempty"`
	MatchingLimited      bool                           `json:"matching_limited"`
	EntriesTruncated     bool                           `json:"entries_truncated"`
	Entries              []playlistImportEntry          `json:"entries"`
	UnmatchedEntries     []playlistImportUnmatchedEntry `json:"unmatched_entries"`
	Warnings             []string                       `json:"warnings"`
}

func (r *Router) handleLibraryPlaylistsImport(ctx context.Context, libStore *library.LibraryStore, cache *library.TrackSourceCache, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeErrorCode("internal", errors.New("The import failed unexpectedly. Nothing was changed."))
	}
	if len(reqJSON) > library.PlaylistImportMaxRequestBytes {
		return EncodeErrorCode("invalid_argument", errors.New("The import request is invalid. Choose a playlist file and a destination and try again."))
	}
	var req playlistImportRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("The import request is invalid. Choose a playlist file and a destination and try again."))
		}
	}

	plan, err := library.PlanPlaylistImport(ctx, libStore, cache, library.PlaylistImportRequest{
		LocalPath:     req.LocalPath,
		Format:        req.Format,
		PlaylistID:    req.PlaylistID,
		Name:          req.Name,
		AllowNoTarget: req.DryRun,
	})
	if err != nil {
		return encodePlaylistImportError(err)
	}

	resp := playlistImportResponse{
		DryRun:               req.DryRun,
		Format:               plan.Format,
		DetectedEntries:      plan.Detected,
		WouldAdd:             plan.WouldAdd(),
		DuplicatesInFile:     plan.DuplicatesInFile,
		DuplicatesInPlaylist: plan.DuplicatesInPlaylist,
		Unmatched:            plan.Unmatched,
		IdentityOnly:         plan.IdentityOnly,
		PlaylistID:           req.PlaylistID,
		SuggestedName:        plan.SuggestedName,
		MatchingLimited:      plan.MatchingLimited,
		EntriesTruncated:     plan.EntriesTruncated,
		Entries:              projectImportEntries(plan.Entries),
		UnmatchedEntries:     projectUnmatchedEntries(plan.UnmatchedEntries),
		Warnings:             plan.Warnings,
	}
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}
	resp.Duplicates = resp.DuplicatesInFile + resp.DuplicatesInPlaylist
	resp.Matched = resp.WouldAdd + resp.Duplicates
	if req.DryRun {
		return EncodeOK(resp)
	}

	write, err := libStore.ImportPlaylistTracks(ctx, library.PlaylistImportTarget{
		PlaylistID: req.PlaylistID,
		NewName:    plan.TargetName,
	}, plan.AddTracks)
	if err != nil {
		return encodePlaylistImportError(err)
	}

	resp.Added = write.Added
	resp.WouldAdd = 0
	resp.SuggestedName = ""
	resp.PlaylistID = write.PlaylistID
	resp.PlaylistCreated = write.PlaylistCreated
	resp.DuplicatesInPlaylist = plan.DuplicatesInPlaylist + write.DuplicatesInPlaylist
	resp.Duplicates = resp.DuplicatesInFile + resp.DuplicatesInPlaylist
	resp.Matched = resp.Added + resp.Duplicates
	if resp.PlaylistID == "" {
		resp.PlaylistID = req.PlaylistID
	}
	if write.Added > 0 || write.PlaylistCreated {
		_ = r.Emit("library.updated", map[string]any{
			"section":     "playlists",
			"playlist_id": write.PlaylistID,
			"action":      "import",
			"added":       write.Added,
		})
	}
	return EncodeOK(resp)
}

func encodePlaylistImportError(err error) []byte {
	var importErr *library.ImportError
	if errors.As(err, &importErr) {
		return EncodeErrorCode(importErr.Code, importErr)
	}
	return EncodeErrorCode("store_error", errors.New("We couldn't save the imported tracks. Nothing was changed; try again."))
}

func projectImportEntries(entries []library.ImportEntryResult) []playlistImportEntry {
	out := make([]playlistImportEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, playlistImportEntry{
			Index:     entry.Index,
			Display:   entry.Display,
			Artist:    entry.Artist,
			Title:     entry.Title,
			Action:    entry.Action,
			MatchTier: entry.MatchTier,
			Reason:    entry.Reason,
		})
	}
	return out
}

func projectUnmatchedEntries(entries []library.ImportUnmatchedEntry) []playlistImportUnmatchedEntry {
	out := make([]playlistImportUnmatchedEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, playlistImportUnmatchedEntry{
			Index:   entry.Index,
			Display: entry.Display,
			Reason:  entry.Reason,
		})
	}
	return out
}
