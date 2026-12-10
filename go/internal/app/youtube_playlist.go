package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 59.1: YouTube Music public playlist import.
//
// The core resolves a public playlist through Core M29. This package converts
// those ordered items into the same ImportEntry shape used by UI M57, then
// reuses library.PlanPlaylistEntries and LibraryStore.ImportPlaylistTracks.
// Resolution never starts a download, opens a stream, or pins anything.

const (
	youtubePlaylistDefaultLimit = 50
	youtubePlaylistMaxLimit     = 200
	youtubePlaylistMaxRequest   = 8 << 20
	youtubePlaylistMaxSource    = 2048
	youtubePlaylistMaxCursor    = 1024
)

const (
	youtubePlaylistUnsupportedCopy = "Update PeerPolis Core to import YouTube Music playlists."
	youtubePlaylistInvalidCopy     = "That doesn't look like a YouTube Music playlist link."
	youtubePlaylistDisabledCopy    = "YouTube Music is disabled in Settings → Addons."
	youtubePlaylistBinaryCopy      = "Install yt-dlp to import YouTube Music playlists."
	youtubePlaylistRestrictedCopy  = "YouTube requires sign-in or an age check for this playlist."
	youtubePlaylistUnavailableCopy = "That playlist is private or no longer exists."
	youtubePlaylistUpstreamCopy    = "YouTube Music didn't answer. Try again."
	youtubePlaylistEmptyCopy       = "That playlist has no tracks to import."
	youtubePlaylistNoMatchesCopy   = "None of these tracks could be matched in your library."
)

type youtubePlaylistItem struct {
	VideoID    string `json:"video_id"`
	Title      string `json:"title"`
	Channel    string `json:"channel"`
	DurationMS int64  `json:"duration_ms"`
	Position   int    `json:"position"`
}

type youtubePlaylistRequest struct {
	// PlaylistID is the public YouTube Music playlist URL or bare PL id. Source
	// and URL are accepted aliases for clients that use a clearer field name.
	PlaylistID string `json:"playlist_id"`
	Source     string `json:"source"`
	URL        string `json:"url"`
	Cursor     string `json:"cursor"`
	Limit      uint32 `json:"limit"`
	// TargetPlaylistID and Name are the UI M57 destination fields. They are
	// deliberately separate from the YouTube source id above.
	TargetPlaylistID string                `json:"target_playlist_id"`
	Name             string                `json:"name"`
	Title            string                `json:"title"`
	Channel          string                `json:"channel"`
	Items            []youtubePlaylistItem `json:"items"`
	DryRun           bool                  `json:"dry_run"`
}

func (r youtubePlaylistRequest) sourceID() string {
	for _, candidate := range []string{r.PlaylistID, r.Source, r.URL} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	return ""
}

type youtubePlaylistResponse struct {
	PlaylistID           string                         `json:"playlist_id"`
	SourcePlaylistID     string                         `json:"source_playlist_id"`
	Title                string                         `json:"title"`
	Channel              string                         `json:"channel"`
	Total                int                            `json:"total"`
	Cursor               string                         `json:"cursor,omitempty"`
	NextCursor           string                         `json:"next_cursor,omitempty"`
	Truncated            bool                           `json:"truncated"`
	DetectedEntries      int                            `json:"detected_entries"`
	Matched              int                            `json:"matched"`
	WouldAdd             int                            `json:"would_add"`
	Added                int                            `json:"added"`
	Duplicates           int                            `json:"duplicates"`
	DuplicatesInFile     int                            `json:"duplicates_in_file"`
	DuplicatesInPlaylist int                            `json:"duplicates_in_playlist"`
	Unmatched            int                            `json:"unmatched"`
	IdentityOnly         int                            `json:"identity_only"`
	PlaylistCreated      bool                           `json:"playlist_created"`
	SuggestedName        string                         `json:"suggested_name,omitempty"`
	MatchingLimited      bool                           `json:"matching_limited"`
	EntriesTruncated     bool                           `json:"entries_truncated"`
	Entries              []playlistImportEntry          `json:"entries"`
	UnmatchedEntries     []playlistImportUnmatchedEntry `json:"unmatched_entries"`
	Items                []youtubePlaylistItem          `json:"items,omitempty"`
	Warnings             []string                       `json:"warnings"`
}

type youtubeResolvedPlaylist struct {
	PlaylistID string
	Title      string
	Channel    string
	Items      []*pbv1.YouTubePlaylistItem
	NextCursor string
	Total      uint32
	Truncated  bool
}

func (r *Router) handleYouTubePlaylistCapability(ctx context.Context, daemonClient *daemon.Client) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeOK(map[string]any{
			"supported": false,
			"connected": false,
			"state":     "unavailable",
			"message":   "Connect to peerpolisd to import YouTube Music playlists.",
		})
	}

	resp, err := daemonClient.GetYouTubeSession(ctx, nil)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported || status.Code(err) == codes.Unimplemented {
			return EncodeOK(map[string]any{
				"supported": false,
				"connected": true,
				"state":     "unsupported",
				"message":   youtubePlaylistUnsupportedCopy,
			})
		}
		return EncodeOK(map[string]any{
			"supported": true,
			"connected": true,
			"state":     "unknown",
			"message":   "YouTube Music session diagnostics are unavailable right now.",
		})
	}
	if resp == nil {
		resp = &pbv1.GetYouTubeSessionResponse{}
	}
	return EncodeOK(map[string]any{
		"supported":          true,
		"connected":          true,
		"state":              strings.TrimSpace(resp.GetState()),
		"reason":             sanitizeYouTubeSessionText(resp.GetReason()),
		"binary_state":       strings.TrimSpace(resp.GetBinaryState()),
		"binary_version":     strings.TrimSpace(resp.GetBinaryVersion()),
		"youtube_music_api":  resp.GetYoutubeMusicApi(),
		"cookies_configured": resp.GetCookiesConfigured(),
		"cookies_present":    resp.GetCookiesPresent(),
		"enabled":            resp.GetEnabled(),
		"renewal_hint":       sanitizeYouTubeSessionText(resp.GetRenewalHint()),
		"checked_at_unix":    resp.GetCheckedAtUnix(),
	})
}

func (r *Router) handleYouTubePlaylistResolve(ctx context.Context, libStore *library.LibraryStore, cache *library.TrackSourceCache, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeErrorCode("internal", errors.New("The import failed unexpectedly. Nothing was changed."))
	}
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	req, envErr := decodeYouTubePlaylistRequest(reqJSON)
	if envErr != nil {
		return envErr
	}
	source := req.sourceID()
	if source == "" || len([]rune(source)) > youtubePlaylistMaxSource {
		return EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
	}
	limit := youtubePlaylistPageLimit(req.Limit)
	resolved, err := resolveYouTubePlaylistPage(ctx, daemonClient, source, req.Cursor, limit, limit)
	if err != nil {
		return r.encodeYouTubePlaylistError(ctx, daemonClient, err)
	}
	if len(resolved.Items) == 0 {
		return EncodeErrorCode("empty_playlist", errors.New(youtubePlaylistEmptyCopy))
	}

	entries := youtubeItemsToImportEntries(resolved.Items)
	plan, err := library.PlanPlaylistEntries(ctx, libStore, cache, entries, library.PlaylistImportRequest{AllowNoTarget: true})
	if err != nil {
		return encodePlaylistImportError(err)
	}
	title := library.SanitizePlaylistImportName(resolved.Title)
	plan.SuggestedName = title

	resp := youtubePlaylistPreviewResponse(req, resolved, plan)
	return EncodeOK(resp)
}

func (r *Router) handleYouTubePlaylistImport(ctx context.Context, libStore *library.LibraryStore, cache *library.TrackSourceCache, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeErrorCode("internal", errors.New("The import failed unexpectedly. Nothing was changed."))
	}
	req, envErr := decodeYouTubePlaylistRequest(reqJSON)
	if envErr != nil {
		return envErr
	}
	if req.DryRun {
		if daemonClient == nil || !daemonClient.IsConnected() {
			return EncodeError(daemon.ErrNotConnected)
		}
		return r.handleYouTubePlaylistResolve(ctx, libStore, cache, daemonClient, reqJSON)
	}
	if len(req.Items) == 0 && (daemonClient == nil || !daemonClient.IsConnected()) {
		return EncodeError(daemon.ErrNotConnected)
	}
	source := req.sourceID()
	if source == "" || len([]rune(source)) > youtubePlaylistMaxSource {
		return EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
	}

	title := library.SanitizePlaylistImportName(req.Title)
	channel := sanitizeYouTubePlaylistText(req.Channel, library.PlaylistImportMaxFieldRunes)
	var entries []library.ImportEntry
	if len(req.Items) > 0 {
		if len(req.Items) > library.PlaylistImportMaxEntries {
			return EncodeErrorCode("invalid_argument", errors.New("That playlist has too many entries to import (the limit is 5,000)."))
		}
		entries = youtubeRequestItemsToImportEntries(req.Items)
	} else {
		resolved, err := resolveYouTubePlaylistPage(ctx, daemonClient, source, "", youtubePlaylistMaxLimit, library.PlaylistImportMaxEntries)
		if err != nil {
			return r.encodeYouTubePlaylistError(ctx, daemonClient, err)
		}
		if len(resolved.Items) == 0 {
			return EncodeErrorCode("empty_playlist", errors.New(youtubePlaylistEmptyCopy))
		}
		entries = youtubeItemsToImportEntries(resolved.Items)
		if title == "" {
			title = library.SanitizePlaylistImportName(resolved.Title)
		}
		if channel == "" {
			channel = sanitizeYouTubePlaylistText(resolved.Channel, library.PlaylistImportMaxFieldRunes)
		}
	}
	if len(entries) == 0 {
		return EncodeErrorCode("empty_playlist", errors.New(youtubePlaylistEmptyCopy))
	}
	if len(entries) > library.PlaylistImportMaxEntries {
		return EncodeErrorCode("invalid_argument", errors.New("That playlist has too many entries to import (the limit is 5,000)."))
	}

	targetID := strings.TrimSpace(req.TargetPlaylistID)
	targetName := strings.TrimSpace(req.Name)
	if targetID == "" && targetName == "" {
		if title != "" {
			targetName = title
		} else {
			targetName = "YouTube Music playlist"
		}
	}

	plan, err := library.PlanPlaylistEntries(ctx, libStore, cache, entries, library.PlaylistImportRequest{
		PlaylistID: targetID,
		Name:       targetName,
	})
	if err != nil {
		return encodePlaylistImportError(err)
	}
	if plan.SuggestedName == "" {
		plan.SuggestedName = title
	}
	if plan.WouldAdd() == 0 && plan.DuplicatesInFile+plan.DuplicatesInPlaylist == 0 && plan.Unmatched > 0 {
		return EncodeErrorCode("no_matches", errors.New(youtubePlaylistNoMatchesCopy))
	}

	write, err := libStore.ImportPlaylistTracks(ctx, library.PlaylistImportTarget{
		PlaylistID: targetID,
		NewName:    plan.TargetName,
	}, plan.AddTracks)
	if err != nil {
		return encodePlaylistImportError(err)
	}

	resp := youtubePlaylistCommitResponse(req, plan, write, title, channel)
	if write.Added > 0 || write.PlaylistCreated {
		_ = r.Emit("library.updated", map[string]any{
			"section":     "playlists",
			"playlist_id": write.PlaylistID,
			"action":      "import",
			"source":      "youtube",
			"added":       write.Added,
		})
	}
	return EncodeOK(resp)
}

func decodeYouTubePlaylistRequest(reqJSON []byte) (youtubePlaylistRequest, []byte) {
	if len(reqJSON) > youtubePlaylistMaxRequest {
		return youtubePlaylistRequest{}, EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
	}
	var req youtubePlaylistRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return youtubePlaylistRequest{}, EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
		}
	}
	req.PlaylistID = strings.TrimSpace(req.PlaylistID)
	req.Source = strings.TrimSpace(req.Source)
	req.URL = strings.TrimSpace(req.URL)
	req.Cursor = strings.TrimSpace(req.Cursor)
	req.TargetPlaylistID = strings.TrimSpace(req.TargetPlaylistID)
	req.Name = strings.TrimSpace(req.Name)
	req.Title = sanitizeYouTubePlaylistText(req.Title, library.PlaylistImportMaxFieldRunes)
	req.Channel = sanitizeYouTubePlaylistText(req.Channel, library.PlaylistImportMaxFieldRunes)
	if len([]rune(req.Cursor)) > youtubePlaylistMaxCursor {
		return youtubePlaylistRequest{}, EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
	}
	return req, nil
}

func youtubePlaylistPageLimit(raw uint32) int {
	if raw == 0 {
		return youtubePlaylistDefaultLimit
	}
	limit := int(raw)
	if limit > youtubePlaylistMaxLimit {
		return youtubePlaylistMaxLimit
	}
	return limit
}

// resolveYouTubePlaylistPage fills up to maxItems ordered items starting at
// cursor, using at most 200 items per RPC. It stops on an empty page, an
// exhausted cursor, a repeated cursor, the item budget, or ctx cancellation.
func resolveYouTubePlaylistPage(ctx context.Context, daemonClient *daemon.Client, source, cursor string, pageLimit, maxItems int) (*youtubeResolvedPlaylist, error) {
	if daemonClient == nil {
		return nil, daemon.ErrNotConnected
	}
	if pageLimit <= 0 || pageLimit > youtubePlaylistMaxLimit {
		pageLimit = youtubePlaylistDefaultLimit
	}
	if maxItems <= 0 {
		maxItems = pageLimit
	}
	out := &youtubeResolvedPlaylist{PlaylistID: strings.TrimSpace(source)}
	next := strings.TrimSpace(cursor)
	seen := make(map[string]struct{})

	for len(out.Items) < maxItems {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		remaining := maxItems - len(out.Items)
		limit := pageLimit
		if remaining < limit {
			limit = remaining
		}
		if limit > youtubePlaylistMaxLimit {
			limit = youtubePlaylistMaxLimit
		}
		resp, err := daemonClient.ResolveYouTubePlaylist(ctx, &pbv1.ResolveYouTubePlaylistRequest{
			PlaylistId: out.PlaylistID,
			Cursor:     next,
			Limit:      uint32(limit),
		})
		if err != nil {
			return nil, err
		}
		if resp == nil {
			break
		}
		if id := strings.TrimSpace(resp.GetPlaylistId()); id != "" {
			out.PlaylistID = id
		}
		if title := strings.TrimSpace(resp.GetTitle()); title != "" {
			out.Title = title
		}
		if channel := strings.TrimSpace(resp.GetChannel()); channel != "" {
			out.Channel = channel
		}
		if resp.GetTotal() > out.Total {
			out.Total = resp.GetTotal()
		}
		if resp.GetTruncated() {
			out.Truncated = true
		}
		page := resp.GetItems()
		for _, item := range page {
			if item == nil {
				continue
			}
			out.Items = append(out.Items, item)
			if len(out.Items) >= maxItems {
				out.Truncated = true
				break
			}
		}
		next = strings.TrimSpace(resp.GetNextCursor())
		out.NextCursor = next
		if len(out.Items) >= maxItems {
			out.Truncated = true
			break
		}
		if next == "" || len(page) == 0 {
			break
		}
		if _, repeated := seen[next]; repeated {
			break
		}
		seen[next] = struct{}{}
	}
	return out, nil
}

func youtubeItemsToImportEntries(items []*pbv1.YouTubePlaylistItem) []library.ImportEntry {
	entries := make([]library.ImportEntry, 0, len(items))
	for index, item := range items {
		if item == nil {
			continue
		}
		title := sanitizeYouTubePlaylistText(item.GetTitle(), library.PlaylistImportMaxFieldRunes)
		channel := sanitizeYouTubePlaylistText(item.GetChannel(), library.PlaylistImportMaxFieldRunes)
		entries = append(entries, library.ImportEntry{
			Index:      index,
			Display:    youtubePlaylistDisplay(title, channel),
			Artist:     channel,
			Title:      title,
			DurationMS: youtubeDurationMillis(item.GetDurationMs()),
			SourceKind: "youtube",
		})
	}
	return entries
}

func youtubeRequestItemsToImportEntries(items []youtubePlaylistItem) []library.ImportEntry {
	entries := make([]library.ImportEntry, 0, len(items))
	for index, item := range items {
		title := sanitizeYouTubePlaylistText(item.Title, library.PlaylistImportMaxFieldRunes)
		channel := sanitizeYouTubePlaylistText(item.Channel, library.PlaylistImportMaxFieldRunes)
		duration := item.DurationMS
		if duration < 0 {
			duration = 0
		}
		entries = append(entries, library.ImportEntry{
			Index:      index,
			Display:    youtubePlaylistDisplay(title, channel),
			Artist:     channel,
			Title:      title,
			DurationMS: duration,
			SourceKind: "youtube",
		})
	}
	return entries
}

func youtubePlaylistDisplay(title, channel string) string {
	switch {
	case title != "" && channel != "":
		return title + " — " + channel
	case title != "":
		return title
	case channel != "":
		return channel
	default:
		return "Untitled"
	}
}

func youtubeDurationMillis(raw uint64) int64 {
	if raw > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(raw)
}

func sanitizeYouTubePlaylistText(raw string, maxRunes int) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, value)
	value = strings.Join(strings.Fields(value), " ")
	if maxRunes > 0 {
		runes := []rune(value)
		if len(runes) > maxRunes {
			value = string(runes[:maxRunes])
		}
	}
	return strings.TrimSpace(value)
}

func sanitizeYouTubeSessionText(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	return sanitizeYouTubePlaylistText(resolvers.SanitizeYouTubeErrorText(value), library.PlaylistImportMaxFieldRunes)
}

func youtubePlaylistPreviewResponse(req youtubePlaylistRequest, resolved *youtubeResolvedPlaylist, plan *library.ImportPlan) youtubePlaylistResponse {
	items := make([]youtubePlaylistItem, 0, len(resolved.Items))
	for _, item := range resolved.Items {
		if item == nil {
			continue
		}
		items = append(items, youtubePlaylistItem{
			VideoID:    strings.TrimSpace(item.GetVideoId()),
			Title:      sanitizeYouTubePlaylistText(item.GetTitle(), library.PlaylistImportMaxFieldRunes),
			Channel:    sanitizeYouTubePlaylistText(item.GetChannel(), library.PlaylistImportMaxFieldRunes),
			DurationMS: youtubeDurationMillis(item.GetDurationMs()),
			Position:   int(item.GetPosition()),
		})
	}
	resp := youtubePlaylistResponse{
		PlaylistID:           resolved.PlaylistID,
		SourcePlaylistID:     resolved.PlaylistID,
		Title:                library.SanitizePlaylistImportName(resolved.Title),
		Channel:              sanitizeYouTubePlaylistText(resolved.Channel, library.PlaylistImportMaxFieldRunes),
		Total:                int(resolved.Total),
		Cursor:               req.Cursor,
		NextCursor:           resolved.NextCursor,
		Truncated:            resolved.Truncated,
		DetectedEntries:      plan.Detected,
		Matched:              plan.WouldAdd() + plan.DuplicatesInFile + plan.DuplicatesInPlaylist,
		WouldAdd:             plan.WouldAdd(),
		DuplicatesInFile:     plan.DuplicatesInFile,
		DuplicatesInPlaylist: plan.DuplicatesInPlaylist,
		Unmatched:            plan.Unmatched,
		IdentityOnly:         plan.IdentityOnly,
		SuggestedName:        plan.SuggestedName,
		MatchingLimited:      plan.MatchingLimited,
		EntriesTruncated:     plan.EntriesTruncated,
		Entries:              projectImportEntries(plan.Entries),
		UnmatchedEntries:     projectUnmatchedEntries(plan.UnmatchedEntries),
		Items:                items,
		Warnings:             plan.Warnings,
	}
	resp.Duplicates = resp.DuplicatesInFile + resp.DuplicatesInPlaylist
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}
	return resp
}

func youtubePlaylistCommitResponse(req youtubePlaylistRequest, plan *library.ImportPlan, write library.PlaylistImportWriteResult, title, channel string) youtubePlaylistResponse {
	resp := youtubePlaylistResponse{
		PlaylistID:           write.PlaylistID,
		SourcePlaylistID:     strings.TrimSpace(req.sourceID()),
		Title:                title,
		Channel:              channel,
		DetectedEntries:      plan.Detected,
		DuplicatesInFile:     plan.DuplicatesInFile,
		DuplicatesInPlaylist: plan.DuplicatesInPlaylist + write.DuplicatesInPlaylist,
		Unmatched:            plan.Unmatched,
		IdentityOnly:         plan.IdentityOnly,
		PlaylistCreated:      write.PlaylistCreated,
		MatchingLimited:      plan.MatchingLimited,
		EntriesTruncated:     plan.EntriesTruncated,
		Entries:              projectImportEntries(plan.Entries),
		UnmatchedEntries:     projectUnmatchedEntries(plan.UnmatchedEntries),
		Warnings:             plan.Warnings,
	}
	if resp.PlaylistID == "" {
		resp.PlaylistID = strings.TrimSpace(req.TargetPlaylistID)
	}
	resp.Added = write.Added
	resp.Duplicates = resp.DuplicatesInFile + resp.DuplicatesInPlaylist
	resp.Matched = resp.Added + resp.Duplicates
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}
	return resp
}

func (r *Router) encodeYouTubePlaylistError(ctx context.Context, daemonClient *daemon.Client, err error) []byte {
	var importErr *library.ImportError
	if errors.As(err, &importErr) {
		return EncodeErrorCode(importErr.Code, importErr)
	}
	if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
		return EncodeErrorCode("unsupported", errors.New(youtubePlaylistUnsupportedCopy))
	}
	switch status.Code(err) {
	case codes.Unimplemented:
		return EncodeErrorCode("unsupported", errors.New(youtubePlaylistUnsupportedCopy))
	case codes.InvalidArgument:
		return EncodeErrorCode("invalid_argument", errors.New(youtubePlaylistInvalidCopy))
	case codes.PermissionDenied:
		return EncodeErrorCode("youtube_restricted", errors.New(youtubePlaylistRestrictedCopy))
	case codes.NotFound:
		return EncodeErrorCode("playlist_unavailable", errors.New(youtubePlaylistUnavailableCopy))
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
		return EncodeErrorCode("upstream_unavailable", errors.New(youtubePlaylistUpstreamCopy))
	case codes.FailedPrecondition:
		if code, copy := youtubePlaylistPreconditionError(ctx, daemonClient); code != "" {
			return EncodeErrorCode(code, errors.New(copy))
		}
		return EncodeErrorCode("upstream_unavailable", errors.New(youtubePlaylistUpstreamCopy))
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return EncodeErrorCode("upstream_unavailable", errors.New(youtubePlaylistUpstreamCopy))
	}
	return EncodeErrorCode("upstream_unavailable", errors.New(youtubePlaylistUpstreamCopy))
}

func youtubePlaylistPreconditionError(ctx context.Context, daemonClient *daemon.Client) (string, string) {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return "youtube_binary_missing", youtubePlaylistBinaryCopy
	}
	resp, err := daemonClient.ProbeYouTube(ctx, &pbv1.ProbeYouTubeRequest{})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return "unsupported", youtubePlaylistUnsupportedCopy
		}
		return "upstream_unavailable", youtubePlaylistUpstreamCopy
	}
	switch resolvers.YouTubeCapabilityStateString(resp.GetState()) {
	case "disabled":
		return "youtube_disabled", youtubePlaylistDisabledCopy
	case "missing", "invalid_binary", "outdated":
		return "youtube_binary_missing", youtubePlaylistBinaryCopy
	default:
		return "upstream_unavailable", youtubePlaylistUpstreamCopy
	}
}
