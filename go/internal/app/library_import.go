package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 69: migration & interop commands.
//
// Client-local by contract: detection, parsing, matching and persistence live in
// go/internal/library; these handlers validate the envelope, map typed import
// errors to stable codes and project deterministic preview/apply payloads. No
// daemon, resolver or network call is made here.

type importPreviewRequest struct {
	LocalPath        string `json:"local_path"`
	Source           string `json:"source"`
	Entity           string `json:"entity"`
	All              *bool  `json:"all"`
	PlaylistIndex    *int   `json:"playlist_index"`
	TargetPlaylistID string `json:"target_playlist_id"`
	Name             string `json:"name"`
}

const (
	importEntityAuto      = "auto"
	importEntityLiked     = "liked"
	importEntityPlaylists = "playlists"

	importStatusOK           = "ok"
	importStatusFailed       = "failed"
	importStatusNotAttempted = "not_attempted"
)

type importSkip struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type importLikedPreview struct {
	Detected     int          `json:"detected"`
	Matched      int          `json:"matched"`
	New          int          `json:"new"`
	Duplicates   int          `json:"duplicates"`
	IdentityOnly int          `json:"identity_only"`
	Skipped      []importSkip `json:"skipped"`
}

type importPlaylistPreview struct {
	Index                int                            `json:"index"`
	ExternalID           string                         `json:"external_id"`
	Name                 string                         `json:"name"`
	MappedPlaylistID     string                         `json:"mapped_playlist_id,omitempty"`
	MappedPlaylistName   string                         `json:"mapped_playlist_name,omitempty"`
	Detected             int                            `json:"detected"`
	Matched              int                            `json:"matched"`
	WouldAdd             int                            `json:"would_add"`
	DuplicatesInFile     int                            `json:"duplicates_in_file"`
	DuplicatesInPlaylist int                            `json:"duplicates_in_playlist"`
	Unmatched            int                            `json:"unmatched"`
	IdentityOnly         int                            `json:"identity_only"`
	MatchingLimited      bool                           `json:"matching_limited"`
	Fingerprint          string                         `json:"fingerprint"`
	Warnings             []string                       `json:"warnings"`
	Entries              []playlistImportEntry          `json:"entries,omitempty"`
	UnmatchedEntries     []playlistImportUnmatchedEntry `json:"unmatched_entries,omitempty"`
}

type importTotals struct {
	Detected             int `json:"detected"`
	Matched              int `json:"matched"`
	WouldAdd             int `json:"would_add"`
	DuplicatesInFile     int `json:"duplicates_in_file"`
	DuplicatesInPlaylist int `json:"duplicates_in_playlist"`
	Unmatched            int `json:"unmatched"`
	IdentityOnly         int `json:"identity_only"`
	Skipped              int `json:"skipped"`
}

type importPreviewResponse struct {
	Source            string                   `json:"source"`
	Format            string                   `json:"format"`
	Files             []library.ImportFileInfo `json:"files"`
	Liked             *importLikedPreview      `json:"liked,omitempty"`
	Playlists         []importPlaylistPreview  `json:"playlists"`
	Totals            importTotals             `json:"totals"`
	SourceFingerprint string                   `json:"source_fingerprint"`
	Warnings          []string                 `json:"warnings"`
}

func (r *Router) handleLibraryImportPreview(ctx context.Context, libStore *library.LibraryStore, cache *library.TrackSourceCache, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeErrorCode("internal", errors.New("The import failed unexpectedly. Nothing was changed."))
	}
	if len(reqJSON) > library.PlaylistImportMaxRequestBytes {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}
	var req importPreviewRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
		}
	}
	entity := strings.ToLower(strings.TrimSpace(req.Entity))
	if entity == "" {
		entity = importEntityAuto
	}
	if entity != importEntityAuto && entity != importEntityLiked && entity != importEntityPlaylists {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}
	all := true
	if req.All != nil {
		all = *req.All
	}
	index := -1
	if req.PlaylistIndex != nil {
		index = *req.PlaylistIndex
	}
	if index >= 0 {
		all = false
	}

	parsed, err := library.ParseImportSource(req.LocalPath)
	if err != nil {
		return encodePlaylistImportError(err)
	}
	if !all && (index < 0 || index >= len(parsed.Playlists)) {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}

	resp := importPreviewResponse{
		Source:            parsed.Source,
		Format:            parsed.Format,
		Files:             parsed.Files,
		Playlists:         []importPlaylistPreview{},
		SourceFingerprint: parsed.Fingerprint,
		Warnings:          parsed.Warnings,
	}
	if resp.Files == nil {
		resp.Files = []library.ImportFileInfo{}
	}
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}

	if entity == importEntityAuto || entity == importEntityLiked {
		if len(parsed.LikedEntries) > 0 || len(parsed.LikedSkipped) > 0 {
			plan, planErr := library.PlanLikedImport(ctx, libStore, cache, parsed.Format, parsed.LikedEntries)
			if planErr != nil {
				return encodePlaylistImportError(planErr)
			}
			newRows := plan.WouldAdd() - plan.IdentityOnly
			if newRows < 0 {
				newRows = 0
			}
			resp.Liked = &importLikedPreview{
				Detected:     plan.Detected,
				Matched:      plan.Matched,
				New:          newRows,
				Duplicates:   plan.Duplicates,
				IdentityOnly: plan.IdentityOnly,
				Skipped:      projectImportSkips(plan.Skipped),
			}
			resp.Totals.Detected += plan.Detected
			resp.Totals.Matched += plan.Matched
			resp.Totals.WouldAdd += plan.WouldAdd()
			resp.Totals.Unmatched += 0
			resp.Totals.IdentityOnly += plan.IdentityOnly
			resp.Totals.Skipped += sumImportSkips(plan.Skipped)
		}
	}

	if entity == importEntityAuto || entity == importEntityPlaylists {
		for i, playlist := range parsed.Playlists {
			if !all && i != index {
				continue
			}
			link, mapped, linkErr := libStore.LookupPlaylistImport(ctx, parsed.Source, playlist.ExternalID)
			if linkErr != nil {
				return EncodeErrorCode("store_error", errors.New("We couldn't read the import history. Nothing was changed; try again."))
			}
			targetID := strings.TrimSpace(req.TargetPlaylistID)
			if targetID == "" && mapped {
				targetID = link.PlaylistID
			}
			plan, planErr := library.PlanExternalPlaylistEntries(ctx, libStore, cache, parsed.Source, playlist.Entries, library.PlaylistImportRequest{
				PlaylistID:    targetID,
				AllowNoTarget: targetID == "",
			})
			if planErr != nil {
				return encodePlaylistImportError(planErr)
			}
			item := importPlaylistPreview{
				Index:                i,
				ExternalID:           playlist.ExternalID,
				Name:                 playlist.Name,
				MappedPlaylistID:     link.PlaylistID,
				MappedPlaylistName:   link.PlaylistName,
				Detected:             plan.Detected,
				Matched:              plan.WouldAdd() + plan.DuplicatesInFile + plan.DuplicatesInPlaylist,
				WouldAdd:             plan.WouldAdd(),
				DuplicatesInFile:     plan.DuplicatesInFile,
				DuplicatesInPlaylist: plan.DuplicatesInPlaylist,
				Unmatched:            plan.Unmatched,
				IdentityOnly:         plan.IdentityOnly,
				MatchingLimited:      plan.MatchingLimited,
				Fingerprint:          playlist.Fingerprint,
				Warnings:             plan.Warnings,
			}
			if item.Warnings == nil {
				item.Warnings = []string{}
			}
			if !all {
				item.Entries = projectImportEntries(plan.Entries)
				item.UnmatchedEntries = projectUnmatchedEntries(plan.UnmatchedEntries)
			}
			resp.Playlists = append(resp.Playlists, item)
			resp.Totals.Detected += plan.Detected
			resp.Totals.Matched += item.Matched
			resp.Totals.WouldAdd += plan.WouldAdd()
			resp.Totals.DuplicatesInFile += plan.DuplicatesInFile
			resp.Totals.DuplicatesInPlaylist += plan.DuplicatesInPlaylist
			resp.Totals.Unmatched += plan.Unmatched
			resp.Totals.IdentityOnly += plan.IdentityOnly
			resp.Totals.Skipped += sumImportSkips(playlist.Skipped)
		}
	}
	return EncodeOK(resp)
}

type importApplyRequest struct {
	LocalPath                 string `json:"local_path"`
	Source                    string `json:"source"`
	Entity                    string `json:"entity"`
	PlaylistIndices           []int  `json:"playlist_indices"`
	TargetPlaylistID          string `json:"target_playlist_id"`
	Name                      string `json:"name"`
	ExpectedSourceFingerprint string `json:"expected_source_fingerprint"`
	DryRun                    bool   `json:"dry_run"`
}

type importApplyResult struct {
	Index                int    `json:"index"`
	Name                 string `json:"name"`
	PlaylistID           string `json:"playlist_id,omitempty"`
	PlaylistCreated      bool   `json:"playlist_created"`
	AlreadyMapped        bool   `json:"already_mapped"`
	Detected             int    `json:"detected"`
	Added                int    `json:"added"`
	DuplicatesInFile     int    `json:"duplicates_in_file"`
	DuplicatesInPlaylist int    `json:"duplicates_in_playlist"`
	Unmatched            int    `json:"unmatched"`
	IdentityOnly         int    `json:"identity_only"`
	Status               string `json:"status"`
	Fingerprint          string `json:"fingerprint,omitempty"`
	ErrorCode            string `json:"error_code,omitempty"`
}

type importLikedApply struct {
	Detected     int          `json:"detected"`
	Matched      int          `json:"matched"`
	Added        int          `json:"added"`
	Duplicates   int          `json:"duplicates"`
	IdentityOnly int          `json:"identity_only"`
	Skipped      []importSkip `json:"skipped"`
}

type importApplyResponse struct {
	Source    string              `json:"source"`
	Entity    string              `json:"entity"`
	DryRun    bool                `json:"dry_run"`
	Liked     *importLikedApply   `json:"liked,omitempty"`
	Results   []importApplyResult `json:"results"`
	Failed    []importApplyResult `json:"failed"`
	Totals    importTotals        `json:"totals"`
	Warnings  []string            `json:"warnings"`
	Cancelled bool                `json:"cancelled"`
}

func (r *Router) handleLibraryImportApply(ctx context.Context, libStore *library.LibraryStore, cache *library.TrackSourceCache, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeErrorCode("internal", errors.New("The import failed unexpectedly. Nothing was changed."))
	}
	if len(reqJSON) > library.PlaylistImportMaxRequestBytes {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}
	var req importApplyRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
		}
	}
	entity := strings.ToLower(strings.TrimSpace(req.Entity))
	if entity != importEntityLiked && entity != importEntityPlaylists {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}
	if req.DryRun {
		return EncodeErrorCode("invalid_argument", errors.New("Preview the import before applying it."))
	}
	parsed, err := library.ParseImportSource(req.LocalPath)
	if err != nil {
		return encodePlaylistImportError(err)
	}
	if expected := strings.TrimSpace(req.ExpectedSourceFingerprint); expected != "" && expected != parsed.Fingerprint {
		return EncodeErrorCode("file_changed", errors.New("That file changed since the preview. Preview it again before importing."))
	}
	resp := importApplyResponse{
		Source:   parsed.Source,
		Entity:   entity,
		Results:  []importApplyResult{},
		Failed:   []importApplyResult{},
		Warnings: parsed.Warnings,
	}
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}

	if entity == importEntityLiked {
		plan, planErr := library.PlanLikedImport(ctx, libStore, cache, parsed.Format, parsed.LikedEntries)
		if planErr != nil {
			return encodePlaylistImportError(planErr)
		}
		write, writeErr := libStore.ImportLikedSongs(ctx, plan.AddTracks)
		if writeErr != nil {
			return EncodeErrorCode("store_error", errors.New("We couldn't save the imported liked songs. Nothing was changed; try again."))
		}
		resp.Liked = &importLikedApply{
			Detected:     plan.Detected,
			Matched:      plan.Matched,
			Added:        write.Added,
			Duplicates:   plan.Duplicates + write.Duplicates,
			IdentityOnly: plan.IdentityOnly,
			Skipped:      projectImportSkips(plan.Skipped),
		}
		resp.Totals.Detected = plan.Detected
		resp.Totals.Matched = plan.Matched
		resp.Totals.WouldAdd = write.Added
		resp.Totals.IdentityOnly = plan.IdentityOnly
		resp.Totals.Skipped = sumImportSkips(plan.Skipped)
		if write.Added > 0 {
			_ = r.Emit("library.updated", map[string]any{
				"section": "liked",
				"action":  "import",
				"source":  parsed.Source,
				"added":   write.Added,
			})
		}
		return EncodeOK(resp)
	}

	indices, indexErr := normalizeImportIndices(req.PlaylistIndices, len(parsed.Playlists))
	if indexErr != nil {
		return EncodeErrorCode("invalid_argument", importInvalidRequestCopy())
	}
	if strings.TrimSpace(req.TargetPlaylistID) != "" && len(indices) != 1 {
		return EncodeErrorCode("invalid_target", errors.New("Choose one playlist when importing into an existing playlist."))
	}

	stop := false
	for _, i := range indices {
		playlist := parsed.Playlists[i]
		result := importApplyResult{
			Index:       i,
			Name:        playlist.Name,
			Fingerprint: playlist.Fingerprint,
			Status:      importStatusOK,
		}
		if stop {
			result.Status = importStatusNotAttempted
			resp.Results = append(resp.Results, result)
			continue
		}
		link, mapped, linkErr := libStore.LookupPlaylistImport(ctx, parsed.Source, playlist.ExternalID)
		if linkErr != nil {
			result.Status = importStatusFailed
			result.ErrorCode = "store_error"
			resp.Failed = append(resp.Failed, result)
			stop = true
			resp.Results = append(resp.Results, result)
			continue
		}
		targetID := strings.TrimSpace(req.TargetPlaylistID)
		explicitTarget := targetID != ""
		if targetID == "" && mapped {
			targetID = link.PlaylistID
		}
		name := ""
		if targetID == "" {
			name = library.SanitizePlaylistImportName(req.Name)
			if name == "" {
				name = playlist.Name
			}
			if name == "" {
				name = "Imported playlist"
			}
		}
		plan, planErr := library.PlanExternalPlaylistEntries(ctx, libStore, cache, parsed.Source, playlist.Entries, library.PlaylistImportRequest{
			PlaylistID:    targetID,
			Name:          name,
			AllowNoTarget: true,
		})
		if planErr != nil {
			code, message := playlistImportErrorFields(planErr)
			result.Status = importStatusFailed
			result.ErrorCode = code
			_ = message
			resp.Failed = append(resp.Failed, result)
			resp.Results = append(resp.Results, result)
			if importErrorIsFatal(code) {
				stop = true
			}
			continue
		}
		result.Detected = plan.Detected
		result.DuplicatesInFile = plan.DuplicatesInFile
		result.Unmatched = plan.Unmatched
		result.IdentityOnly = plan.IdentityOnly
		result.AlreadyMapped = mapped && targetID == link.PlaylistID && !explicitTarget
		if targetID == "" && plan.WouldAdd() == 0 {
			// Nothing to write and no existing playlist: report it honestly
			// instead of creating an empty playlist or a mapping.
			result.Added = 0
			result.DuplicatesInPlaylist = plan.DuplicatesInPlaylist
			resp.Results = append(resp.Results, result)
			resp.Totals.Detected += plan.Detected
			resp.Totals.Unmatched += plan.Unmatched
			resp.Totals.IdentityOnly += plan.IdentityOnly
			continue
		}
		prov := library.PlaylistImportProvenance{
			Source:       parsed.Source,
			ExternalID:   playlist.ExternalID,
			SourceName:   playlist.Name,
			Fingerprint:  playlist.Fingerprint,
			Detected:     plan.Detected,
			Duplicates:   plan.DuplicatesInFile + plan.DuplicatesInPlaylist,
			Unmatched:    plan.Unmatched,
			IdentityOnly: plan.IdentityOnly,
		}
		write, writeErr := libStore.ImportPlaylistTracksRecorded(ctx,
			library.PlaylistImportTarget{PlaylistID: targetID, NewName: name},
			plan.AddTracks, prov)
		if writeErr != nil {
			code, _ := playlistImportErrorFields(writeErr)
			result.Status = importStatusFailed
			result.ErrorCode = code
			resp.Failed = append(resp.Failed, result)
			resp.Results = append(resp.Results, result)
			if importErrorIsFatal(code) {
				stop = true
			}
			continue
		}
		result.PlaylistID = write.PlaylistID
		result.PlaylistCreated = write.PlaylistCreated
		result.Added = write.Added
		result.DuplicatesInPlaylist = plan.DuplicatesInPlaylist + write.DuplicatesInPlaylist
		resp.Results = append(resp.Results, result)
		resp.Totals.Detected += plan.Detected
		resp.Totals.Matched += plan.WouldAdd() + plan.DuplicatesInFile + plan.DuplicatesInPlaylist
		resp.Totals.WouldAdd += write.Added
		resp.Totals.DuplicatesInFile += plan.DuplicatesInFile
		resp.Totals.DuplicatesInPlaylist += result.DuplicatesInPlaylist
		resp.Totals.Unmatched += plan.Unmatched
		resp.Totals.IdentityOnly += plan.IdentityOnly
		if write.Added > 0 || write.PlaylistCreated {
			_ = r.Emit("library.updated", map[string]any{
				"section":     "playlists",
				"playlist_id": write.PlaylistID,
				"action":      "import",
				"source":      parsed.Source,
				"added":       write.Added,
			})
		}
	}
	return EncodeOK(resp)
}

func normalizeImportIndices(raw []int, total int) ([]int, error) {
	if len(raw) == 0 {
		return nil, errors.New("at least one playlist index is required")
	}
	if len(raw) > library.ImportMaxApplyBatch {
		return nil, errors.New("too many playlists in one batch")
	}
	seen := make(map[int]struct{}, len(raw))
	out := make([]int, 0, len(raw))
	for _, index := range raw {
		if index < 0 || index >= total {
			return nil, errors.New("playlist index out of range")
		}
		if _, duplicate := seen[index]; duplicate {
			continue
		}
		seen[index] = struct{}{}
		out = append(out, index)
	}
	if len(out) == 0 {
		return nil, errors.New("at least one playlist index is required")
	}
	return out, nil
}

func projectImportSkips(counts map[string]int) []importSkip {
	if len(counts) == 0 {
		return []importSkip{}
	}
	keys := make([]string, 0, len(counts))
	for reason := range counts {
		keys = append(keys, reason)
	}
	sort.Strings(keys)
	out := make([]importSkip, 0, len(keys))
	for _, reason := range keys {
		out = append(out, importSkip{Reason: reason, Count: counts[reason]})
	}
	return out
}

func sumImportSkips(counts map[string]int) int {
	total := 0
	for _, count := range counts {
		total += count
	}
	return total
}

func importInvalidRequestCopy() error {
	return errors.New("The import request is invalid. Choose an export file and try again.")
}

func playlistImportErrorFields(err error) (string, string) {
	var importErr *library.ImportError
	if errors.As(err, &importErr) {
		return importErr.Code, importErr.Message
	}
	return "store_error", "We couldn't save the imported tracks. Nothing was changed for this playlist; try again."
}

func importErrorIsFatal(code string) bool {
	switch code {
	case "store_error", "permission_denied", "file_changed", "unsafe_path", "invalid_argument", "invalid_target":
		return true
	}
	return false
}
