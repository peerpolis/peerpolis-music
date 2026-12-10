package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type downloadTab string

const (
	downloadTabActive    downloadTab = "active"
	downloadTabCompleted downloadTab = "completed"
	downloadTabFailed    downloadTab = "failed"
	downloadTabExclude   downloadTab = "exclude"
)

type downloadRowSource string

const (
	downloadSourceSession   downloadRowSource = "session"
	downloadSourceLiveScope downloadRowSource = "live_scope"
	downloadSourceCloudJob  downloadRowSource = "cloud_job"
	downloadSourceArchive   downloadRowSource = "archive_job"
	downloadSourceYouTube   downloadRowSource = "youtube_job"
	downloadSourceAutoCache downloadRowSource = "auto_cache"
	downloadSourceTransfer  downloadRowSource = "transfer"
	downloadSourceLegacyPin downloadRowSource = "legacy_pin"
)

const cloudTrackListUnavailableReason = "Track list unavailable for this cache job."

// classifyDownloadRow maps every row source and raw state to its canonical
// Downloads tab so lists, stats, and badges share one truth.
func classifyDownloadRow(source downloadRowSource, state string, completedTracks int, handoffState string, sourceKind string) downloadTab {
	norm := strings.ToLower(strings.TrimSpace(state))
	handoff := strings.ToLower(strings.TrimSpace(handoffState))
	kind := strings.ToLower(strings.TrimSpace(sourceKind))

	switch source {
	case downloadSourceSession:
		switch norm {
		case "active", "paused":
			return downloadTabActive
		case "completed", "partial":
			return downloadTabCompleted
		case "canceled":
			if completedTracks > 0 {
				return downloadTabCompleted
			}
			return downloadTabFailed
		case "failed", "interrupted":
			return downloadTabFailed
		default:
			return downloadTabExclude
		}
	case downloadSourceLiveScope:
		switch norm {
		case "starting", "resolving", "downloading", "finalizing", "paused":
			return downloadTabActive
		default:
			return downloadTabExclude
		}
	case downloadSourceCloudJob:
		switch norm {
		case library.DebridCloudQueued, library.DebridCloudDownloading:
			return downloadTabActive
		case library.DebridCloudReady:
			switch handoff {
			case library.DebridCloudHandoffQueued, library.DebridCloudHandoffRunning:
				return downloadTabActive
			case library.DebridCloudHandoffError, library.DebridCloudHandoffCanceled:
				return downloadTabFailed
			default:
				return downloadTabCompleted
			}
		case library.DebridCloudError, library.DebridCloudCanceled:
			return downloadTabFailed
		default:
			return downloadTabExclude
		}
	case downloadSourceArchive:
		norm = strings.TrimPrefix(norm, "archive_job_state_")
		switch norm {
		case "queued", "resolving", "fetching", "verifying", "extracting", "importing":
			return downloadTabActive
		case "completed", "partial", "seeding":
			return downloadTabCompleted
		case "failed", "canceled", "interrupted":
			return downloadTabFailed
		default:
			return downloadTabExclude
		}
	case downloadSourceYouTube:
		norm = strings.TrimPrefix(norm, "youtube_job_state_")
		switch norm {
		case "queued", "running":
			return downloadTabActive
		case "ready", "partial":
			return downloadTabCompleted
		case "error", "canceled", "interrupted":
			return downloadTabFailed
		default:
			return downloadTabExclude
		}
	case downloadSourceAutoCache:
		switch norm {
		case library.AlbumCacheStateQueued, library.AlbumCacheStateRunning:
			return downloadTabActive
		default:
			return downloadTabExclude
		}
	case downloadSourceTransfer:
		if kind != "external_torrent" && kind != "debrid_hybrid" {
			return downloadTabExclude
		}
		switch norm {
		case "queued", "resolving", "buffering", "downloading", "streaming":
			return downloadTabActive
		default:
			return downloadTabExclude
		}
	case downloadSourceLegacyPin:
		if completedTracks > 0 {
			return downloadTabCompleted
		}
		return downloadTabFailed
	default:
		return downloadTabExclude
	}
}

// rowAvailableOffline reports whether the row's bytes are already local, so it
// must never be presented as an active transfer (UI M62). Explicit
// available_offline wins; otherwise a row whose tracks are all completed is local.
func rowAvailableOffline(row map[string]any) bool {
	if row == nil {
		return false
	}
	if explicit, ok := row["available_offline"].(bool); ok {
		return explicit
	}
	total, completed := intValue(row["total_tracks"]), intValue(row["completed_tracks"])
	return total > 0 && completed >= total
}

// effectiveDownloadTab moves an offline-available row out of Active. It is the
// single rule lists, counts and badges must share.
func effectiveDownloadTab(tab downloadTab, row map[string]any) downloadTab {
	if tab == downloadTabActive && rowAvailableOffline(row) {
		return downloadTabCompleted
	}
	return tab
}

func effectiveCloudScopeKey(job library.DebridCloudJob) string {
	if sk := strings.TrimSpace(job.HandoffScopeKey); sk != "" {
		return sk
	}
	if job.HandoffState != "" && job.HandoffState != library.DebridCloudHandoffNone {
		if mbid := strings.TrimSpace(job.AlbumMBID); mbid != "" {
			return "album:" + mbid
		}
		return "track:" + job.JobID
	}
	return ""
}

type projectedDownloads struct {
	Active    []map[string]any
	Completed []map[string]any
	Failed    []map[string]any
	Counts    library.DownloadCounts
}

func (r *Router) projectDownloads(ctx context.Context) (projectedDownloads, error) {
	out := projectedDownloads{
		Active:    make([]map[string]any, 0),
		Completed: make([]map[string]any, 0),
		Failed:    make([]map[string]any, 0),
		Counts:    library.DownloadCounts{States: map[string]int{}},
	}
	if r == nil || r.downloadsStore == nil {
		return out, nil
	}

	pinByTrack := map[string]library.OfflinePin{}
	if r.offlineStore != nil {
		if pins, err := r.offlineStore.ListPins(ctx, "", "", ""); err == nil {
			for _, p := range pins {
				pinByTrack[p.TrackKey] = p
			}
		}
	}

	activeScopes := map[string]bool{}
	completedScopes := map[string]bool{}
	failedScopes := map[string]bool{}
	completedSessionIDs := map[string]bool{}
	seenTransfers := map[string]bool{}
	sessionCloudJobsByTab := map[downloadTab]map[string]bool{
		downloadTabActive:    {},
		downloadTabCompleted: {},
		downloadTabFailed:    {},
	}

	for _, tab := range []string{"active", "completed", "failed"} {
		sessions, _, err := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: tab, Limit: 500})
		if err != nil {
			return out, err
		}
		for i := range sessions {
			s := &sessions[i]
			out.Counts.States[s.State]++
			for _, id := range s.TransferIDs {
				if id != "" {
					seenTransfers[id] = true
				}
			}
			items, _ := r.downloadsStore.ListItems(ctx, s.SessionID, 0, 20)
			row := r.downloadRow(ctx, s, items, false, pinByTrack)
			target := effectiveDownloadTab(classifyDownloadRow(downloadSourceSession, s.State, s.CompletedTracks, "", ""), row)
			switch target {
			case downloadTabActive:
				activeScopes[s.ScopeKey] = true
				if s.CloudJobID != "" {
					sessionCloudJobsByTab[downloadTabActive][s.CloudJobID] = true
				}
				out.Active = append(out.Active, row)
			case downloadTabCompleted:
				completedScopes[s.ScopeKey] = true
				failedScopes[s.ScopeKey] = true
				completedSessionIDs[s.SessionID] = true
				if s.CloudJobID != "" {
					sessionCloudJobsByTab[downloadTabCompleted][s.CloudJobID] = true
				}
				out.Completed = append(out.Completed, row)
			case downloadTabFailed:
				failedScopes[s.ScopeKey] = true
				if s.CloudJobID != "" {
					sessionCloudJobsByTab[downloadTabFailed][s.CloudJobID] = true
				}
				out.Failed = append(out.Failed, row)
			}
		}
	}

	if r.telemetry != nil {
		for _, ev := range r.telemetry.OfflineScopes() {
			if activeScopes[ev.ScopeKey] {
				continue
			}
			liveRow := map[string]any{
				"download_id": "live:" + ev.ScopeKey, "scope_type": ev.ScopeType,
				"scope_id": ev.ScopeID, "scope_key": ev.ScopeKey, "kind": "download",
				"title": ev.Title, "state": ev.ScopeState, "total_tracks": ev.TotalTracks,
				"completed_tracks": ev.CompletedTracks, "failed_tracks": ev.FailedTracks,
				"progress": ev, "live_percent": ev.Percent, "updated_at": ev.UpdatedAtMS / 1000,
				"actions": map[string]any{"cancel": true, "pause": ev.ScopeType != "track", "resume": ev.ScopeState == "paused"},
				"items":   []map[string]any{},
			}
			target := effectiveDownloadTab(classifyDownloadRow(downloadSourceLiveScope, ev.ScopeState, ev.CompletedTracks, "", ""), liveRow)
			if target == downloadTabActive {
				activeScopes[ev.ScopeKey] = true
				out.Active = append(out.Active, liveRow)
			} else if target == downloadTabCompleted {
				completedScopes[ev.ScopeKey] = true
				out.Completed = append(out.Completed, liveRow)
			}
		}
	}

	if legacyRows, err := r.allLegacyDownloadRows(ctx); err == nil {
		for _, row := range legacyRows {
			sk, _ := row["scope_key"].(string)
			completed := intValue(row["completed_tracks"])
			switch effectiveDownloadTab(classifyDownloadRow(downloadSourceLegacyPin, stringValue(row["state"]), completed, "", ""), row) {
			case downloadTabCompleted:
				if sk != "" {
					completedScopes[sk] = true
					failedScopes[sk] = true
				}
				out.Completed = append(out.Completed, row)
			case downloadTabFailed:
				if sk != "" && completedScopes[sk] {
					continue
				}
				if sk != "" {
					failedScopes[sk] = true
				}
				out.Failed = append(out.Failed, row)
			}
		}
	}

	activeHandoffHashes := map[string]bool{}
	if r.debridCloud != nil {
		if jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: 200}); err == nil {
			for _, job := range jobs {
				for _, tid := range job.OpenTransferIDs {
					if tid != "" {
						seenTransfers[tid] = true
					}
				}
				if job.Status == library.DebridCloudReady && job.HandoffState == library.DebridCloudHandoffRunning {
					if h := strings.ToLower(strings.TrimSpace(job.InfoHash)); h != "" {
						activeHandoffHashes[h] = true
					}
				}
			}
			for _, job := range jobs {
				target := classifyDownloadRow(downloadSourceCloudJob, job.Status, 0, job.HandoffState, "")
				if target == downloadTabExclude {
					continue
				}
				out.Counts.States["cloud_"+job.Status]++
				if sessionCloudJobsByTab[target][job.JobID] {
					continue
				}
				scopeKey := effectiveCloudScopeKey(job)
				switch target {
				case downloadTabActive:
					if scopeKey != "" && activeScopes[scopeKey] {
						continue
					}
					row, _ := r.buildCloudDownloadRow(ctx, job)
					out.Active = append(out.Active, row)
				case downloadTabCompleted:
					if job.HandoffState == library.DebridCloudHandoffDone && scopeKey != "" && completedScopes[scopeKey] {
						continue
					}
					row, mapping := r.buildCloudDownloadRow(ctx, job)
					if mapping != nil && mapping.SourceDownloadID != "" && completedSessionIDs[mapping.SourceDownloadID] {
						continue
					}
					out.Completed = append(out.Completed, row)
				case downloadTabFailed:
					if scopeKey != "" && failedScopes[scopeKey] {
						continue
					}
					row, _ := r.buildCloudDownloadRow(ctx, job)
					out.Failed = append(out.Failed, row)
				}
			}
		}
	}

	for _, row := range r.archiveDownloadRows(ctx) {
		state := stringValue(row["state"])
		switch classifyDownloadRow(downloadSourceArchive, state, intValue(row["completed_tracks"]), "", "") {
		case downloadTabActive:
			out.Active = append(out.Active, row)
		case downloadTabCompleted:
			out.Completed = append(out.Completed, row)
		case downloadTabFailed:
			out.Failed = append(out.Failed, row)
		}
	}

	for _, row := range r.youtubeDownloadRows(ctx) {
		state := stringValue(row["state"])
		switch classifyDownloadRow(downloadSourceYouTube, state, intValue(row["completed_tracks"]), "", "") {
		case downloadTabActive:
			out.Active = append(out.Active, row)
		case downloadTabCompleted:
			out.Completed = append(out.Completed, row)
		case downloadTabFailed:
			out.Failed = append(out.Failed, row)
		}
	}

	for _, row := range r.autoCacheRows(ctx) {
		if classifyDownloadRow(downloadSourceAutoCache, stringValue(row["state"]), 0, "", "") == downloadTabActive {
			out.Active = append(out.Active, row)
		}
	}

	for _, row := range r.standaloneTransferRows(seenTransfers, activeHandoffHashes) {
		if classifyDownloadRow(downloadSourceTransfer, stringValue(row["state"]), 0, "", stringValue(row["source_kind"])) == downloadTabActive {
			out.Active = append(out.Active, row)
		}
	}

	out.Counts.ActiveTab = len(out.Active)
	out.Counts.CompletedTab = len(out.Completed)
	out.Counts.FailedTab = len(out.Failed)
	for _, row := range out.Active {
		switch stringValue(row["kind"]) {
		case "cloud_cache":
			out.Counts.CloudCache++
		case "auto_cache":
			out.Counts.AutoCache++
		case "transfer":
			out.Counts.Transfers++
		}
	}
	return out, nil
}

func (r *Router) buildCloudDownloadRow(ctx context.Context, job library.DebridCloudJob) (map[string]any, *library.DebridContentMap) {
	allItems, mapping, unavailableReason := r.resolveCloudTracks(ctx, job)
	preview := allItems
	if len(preview) > 20 {
		preview = preview[:20]
	}

	completed, unmatched, failed := 0, 0, 0
	var bytesTotal, bytesDone int64
	for _, it := range allItems {
		st := stringValue(it["state"])
		switch st {
		case "ready":
			completed++
		case "unmatched":
			unmatched++
		case "failed":
			failed++
		}
		bytesTotal += int64Value(it["bytes_total"])
		bytesDone += int64Value(it["bytes_done"])
	}

	albumMBID := strings.TrimSpace(job.AlbumMBID)
	artistName := strings.TrimSpace(job.ArtistName)
	mapState := ""
	if mapping != nil {
		if albumMBID == "" {
			albumMBID = strings.TrimSpace(mapping.AlbumMBID)
		}
		if artistName == "" {
			artistName = strings.TrimSpace(mapping.ArtistName)
		}
		mapState = mapping.State
	}

	providerName := r.cloudProviderDisplayName(job.ProviderID)
	subtitle := firstNonEmpty(artistName, providerName)
	target := classifyDownloadRow(downloadSourceCloudJob, job.Status, 0, job.HandoffState, "")
	isActive := target == downloadTabActive

	finishedAt := job.ReadyAt
	if finishedAt == 0 {
		finishedAt = job.TerminalAt
	}

	row := map[string]any{
		"download_id":          "cloud:" + job.JobID,
		"scope_key":            "cloud:" + job.JobID,
		"kind":                 "cloud_cache",
		"title":                firstNonEmpty(job.AlbumTitle, job.InfoHash),
		"subtitle":             subtitle,
		"album_mbid":           albumMBID,
		"artist_name":          artistName,
		"state":                job.Status,
		"source_kind":          "cloud",
		"source_tier":          4,
		"source_provider_name": providerName,
		"cloud_job_id":         job.JobID,
		"wait_reason":          job.WaitReason,
		"handoff_state":        job.HandoffState,
		"handoff_error_code":   job.HandoffErrorCode,
		"progress_percent":     job.ProgressPercent,
		"total_tracks":         len(allItems),
		"completed_tracks":     completed,
		"unmatched_tracks":     unmatched,
		"failed_tracks":        failed,
		"bytes_done":           bytesDone,
		"bytes_total":          bytesTotal,
		"error_code":           job.ErrorCode,
		"error_text":           sanitizeJobError(job.ErrorText),
		"debrid_map_id":        job.MappingID,
		"debrid_map_state":     mapState,
		"created_at":           job.CreatedAt,
		"updated_at":           job.UpdatedAt,
		"finished_at":          finishedAt,
		"items":                preview,
		"actions": map[string]any{
			"cancel":          isActive,
			"pause":           false,
			"resume":          false,
			"retry":           false,
			"verify":          false,
			"remove":          !isActive,
			"cache_on_debrid": false,
			"open_album":      albumMBID != "",
		},
	}
	if unavailableReason != "" {
		row["track_list_unavailable"] = true
		row["track_list_reason"] = unavailableReason
	}
	return row, mapping
}

func (r *Router) cloudProviderDisplayName(providerID string) string {
	id := strings.TrimSpace(providerID)
	if id == "" {
		return ""
	}
	if r != nil && r.settingsStore != nil {
		for _, p := range r.settingsStore.Get().Debrid.Providers {
			if p.ID == id && strings.TrimSpace(p.Name) != "" {
				return strings.TrimSpace(p.Name)
			}
		}
	}
	return id
}

// resolveCloudTracks resolves the track list for a Debrid cloud job from the M32
// content mapping first, then job.Tracklist+SelectedFiles, then SelectedFiles.
func (r *Router) resolveCloudTracks(ctx context.Context, job library.DebridCloudJob) ([]map[string]any, *library.DebridContentMap, string) {
	var mapping *library.DebridContentMap
	if r != nil && r.debridContentStore != nil {
		if strings.TrimSpace(job.MappingID) != "" {
			if m, ok, err := r.debridContentStore.Get(ctx, job.MappingID); err == nil && ok {
				mapping = &m
			}
		}
		if mapping == nil || len(mapping.Files) == 0 {
			albumKey := firstNonEmpty(job.AlbumKey, albumKeyFor(job.AlbumMBID, job.ArtistName, job.AlbumTitle))
			if albumKey != "" && albumKey != "album:|" {
				if m, ok, err := r.debridContentStore.LatestByAlbum(ctx, albumKey); err == nil && ok &&
					strings.EqualFold(m.InfoHash, job.InfoHash) && len(m.Files) > 0 {
					mapping = &m
				}
			}
		}
		if mapping == nil || len(mapping.Files) == 0 {
			if m, ok, err := r.debridContentStore.LatestByProviderHash(ctx, job.ProviderID, job.InfoHash); err == nil && ok && len(m.Files) > 0 {
				mapping = &m
			}
		}
	}

	providerLabel := firstNonEmpty(r.cloudProviderDisplayName(job.ProviderID), "Debrid")
	if mapping != nil && len(mapping.Files) > 0 {
		out := make([]map[string]any, 0, len(mapping.Files))
		for _, f := range mapping.Files {
			matched := f.FileIndex >= 0 && f.State != library.DebridContentFileUnmatched
			out = append(out, cloudTrackItemDTO(
				f.TrackKey, f.RecordingMBID, f.Title,
				firstNonEmpty(f.ArtistName, job.ArtistName),
				firstNonEmpty(f.AlbumTitle, job.AlbumTitle),
				f.DiscNumber, f.TrackNumber, f.FileIndex, f.FilePath, f.SizeBytes,
				matched, true, job, providerLabel,
			))
		}
		return out, mapping, ""
	}

	if len(job.Tracklist) > 0 {
		entries := make([]resolvers.DebridFileEntry, 0, len(job.SelectedFiles))
		for _, f := range job.SelectedFiles {
			entries = append(entries, resolvers.DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
		}
		matchedByKey := make(map[string]resolvers.CloudTrackFile, len(job.Tracklist))
		if len(entries) > 0 {
			for _, m := range resolvers.MatchDebridJobTracks(job, entries) {
				k := library.CanonicalTrackKey(m.Track.RecordingMBID, m.Track.ArtistName, m.Track.Title)
				matchedByKey[k] = m
			}
		}
		inspected := len(entries) > 0 || job.Status == library.DebridCloudReady
		out := make([]map[string]any, 0, len(job.Tracklist))
		for _, tr := range job.Tracklist {
			tk := library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
			m, ok := matchedByKey[tk]
			fileIdx := int32(-1)
			filePath := ""
			var sizeBytes uint64
			if ok {
				fileIdx = m.File.Index
				filePath = m.File.Path
				sizeBytes = m.File.SizeBytes
			}
			out = append(out, cloudTrackItemDTO(
				tk, tr.RecordingMBID, tr.Title,
				firstNonEmpty(tr.ArtistName, job.ArtistName),
				firstNonEmpty(tr.AlbumTitle, job.AlbumTitle),
				tr.DiscNumber, tr.TrackNumber, fileIdx, filePath, sizeBytes,
				ok, inspected, job, providerLabel,
			))
		}
		return out, mapping, ""
	}

	if len(job.SelectedFiles) > 0 {
		out := make([]map[string]any, 0, len(job.SelectedFiles))
		for _, f := range job.SelectedFiles {
			title := strings.TrimSpace(filepath.Base(strings.ReplaceAll(f.Path, "\\", "/")))
			if title == "" || title == "." {
				title = fmt.Sprintf("File %d", f.Index)
			}
			tk := library.CanonicalTrackKey("", job.ArtistName, title)
			out = append(out, cloudTrackItemDTO(
				tk, "", title, job.ArtistName, job.AlbumTitle,
				0, 0, f.Index, f.Path, f.SizeBytes,
				true, true, job, providerLabel,
			))
		}
		return out, mapping, ""
	}

	return nil, mapping, cloudTrackListUnavailableReason
}

func cloudTrackItemDTO(
	trackKey, recordingMBID, title, artistName, albumTitle string,
	discNo, trackNo int, fileIndex int32, filePath string, sizeBytes uint64,
	matched, inspected bool, job library.DebridCloudJob, providerLabel string,
) map[string]any {
	state := "queued"
	percent := 0
	errCode := ""
	errText := ""

	switch {
	case inspected && !matched:
		state = "unmatched"
		percent = -1
		errCode = "unmatched"
		errText = "Not included in the selected release."
	case job.Status == library.DebridCloudReady:
		state = "ready"
		percent = 100
	case job.Status == library.DebridCloudDownloading:
		state = "downloading"
		percent = job.ProgressPercent
	case job.Status == library.DebridCloudQueued:
		state = "queued"
		percent = 0
	case job.Status == library.DebridCloudError:
		state = "failed"
		percent = -1
		errCode = job.ErrorCode
		errText = sanitizeJobError(job.ErrorText)
	case job.Status == library.DebridCloudCanceled:
		state = "canceled"
		percent = -1
	}

	bytesTotal := int64(sizeBytes)
	bytesDone := int64(0)
	if bytesTotal > 0 {
		switch state {
		case "ready":
			bytesDone = bytesTotal
		case "downloading":
			bytesDone = bytesTotal * int64(job.ProgressPercent) / 100
		}
	}
	verState := "unverified"
	if state == "ready" && fileIndex >= 0 {
		verState = "verified"
	}

	return map[string]any{
		"track_key":          trackKey,
		"recording_mbid":     recordingMBID,
		"title":              title,
		"artist_name":        artistName,
		"album_title":        albumTitle,
		"disc_number":        discNo,
		"track_number":       trackNo,
		"state":              state,
		"percent":            percent,
		"bytes_done":         bytesDone,
		"bytes_total":        bytesTotal,
		"error_code":         errCode,
		"error_text":         errText,
		"local_path":         "",
		"verification_state": verState,
		"source_tier":        4,
		"source_label":       providerLabel,
		"file_index":         fileIndex,
		"file_path":          filePath,
		"size_bytes":         sizeBytes,
	}
}

func filterDownloadRows(rows []map[string]any, kind, query string) []map[string]any {
	k := strings.ToLower(strings.TrimSpace(kind))
	q := strings.ToLower(strings.TrimSpace(query))
	if len(q) > 256 {
		q = q[:256]
	}
	if k == "" && q == "" {
		return rows
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if k != "" && strings.ToLower(stringValue(row["kind"])) != k {
			continue
		}
		if q != "" {
			haystack := strings.ToLower(strings.Join([]string{
				stringValue(row["title"]),
				stringValue(row["subtitle"]),
				stringValue(row["artist_name"]),
				stringValue(row["album_mbid"]),
				stringValue(row["source_provider_name"]),
			}, " "))
			if !strings.Contains(haystack, q) {
				continue
			}
		}
		out = append(out, row)
	}
	return out
}

func sortDownloadRows(rows []map[string]any, sortKey string) {
	if len(rows) < 2 {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(sortKey))
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch mode {
		case "date_asc":
			ta, tb := rowSortTime(a), rowSortTime(b)
			if ta != tb {
				return ta < tb
			}
		case "size_desc":
			sa, sb := int64Value(a["bytes_total"]), int64Value(b["bytes_total"])
			if sa != sb {
				return sa > sb
			}
		case "size_asc":
			sa, sb := int64Value(a["bytes_total"]), int64Value(b["bytes_total"])
			if sa != sb {
				return sa < sb
			}
		case "title_asc":
			ta, tb := strings.ToLower(stringValue(a["title"])), strings.ToLower(stringValue(b["title"]))
			if ta != tb {
				return ta < tb
			}
		case "title_desc":
			ta, tb := strings.ToLower(stringValue(a["title"])), strings.ToLower(stringValue(b["title"]))
			if ta != tb {
				return ta > tb
			}
		default: // date_desc
			ta, tb := rowSortTime(a), rowSortTime(b)
			if ta != tb {
				return ta > tb
			}
		}
		return stringValue(a["download_id"]) < stringValue(b["download_id"])
	})
}

func rowSortTime(row map[string]any) int64 {
	if v := int64Value(row["finished_at"]); v > 0 {
		return v
	}
	if v := int64Value(row["updated_at"]); v > 0 {
		return v
	}
	return int64Value(row["created_at"])
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func intValue(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func int64Value(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case uint64:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}
