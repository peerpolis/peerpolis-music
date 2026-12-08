package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type DownloadsListRequest struct {
	Tab    string `json:"tab,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Query  string `json:"query,omitempty"`
	Sort   string `json:"sort,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type DownloadsItemsRequest struct {
	DownloadID string `json:"download_id"`
	Offset     int    `json:"offset,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	State      string `json:"state,omitempty"`
}

type DownloadsVerifyRequest struct {
	DownloadID string `json:"download_id"`
}

type DownloadRetryRequest struct {
	DownloadID string `json:"download_id"`
	Mode       string `json:"mode,omitempty"`
}

type DownloadTrackActionRequest struct {
	DownloadID string   `json:"download_id"`
	TrackKeys  []string `json:"track_keys,omitempty"`
	Action     string   `json:"action"`
}

type DownloadRemoveRequest struct {
	DownloadID string `json:"download_id"`
	Confirm    bool   `json:"confirm"`
}

type DownloadClearRequest struct {
	DownloadIDs []string `json:"download_ids,omitempty"`
	Tab         string   `json:"tab,omitempty"`
}

type DownloadBulkRequest struct {
	Action string `json:"action"`
}

func (r *Router) handleDownloadsList(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadsListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid downloads.list request."))
		}
	}
	tab := strings.ToLower(strings.TrimSpace(req.Tab))
	if tab == "" {
		tab = "active"
	}
	proj, err := r.projectDownloads(ctx)
	if err != nil {
		return EncodeErrorCode("store_error", errors.New("Could not load downloads."))
	}
	var rows []map[string]any
	switch tab {
	case "completed":
		rows = proj.Completed
	case "failed":
		rows = proj.Failed
	default:
		rows = proj.Active
	}
	rows = filterDownloadRows(rows, req.Kind, req.Query)
	sortDownloadRows(rows, req.Sort)
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	rows = paginateMaps(rows, req.Offset, limit)

	stats, _ := r.offlineStore.Stats(ctx)
	dir := r.effectiveOfflineDir()
	free, total, ok := library.DiskSpace(dir)
	storage := map[string]any{
		"offline_dir": dir, "used_bytes": stats.TotalBytes, "free_bytes": free,
		"total_bytes": total, "space_supported": ok, "pins_outside_dir": 0,
		"mirror": r.mirrorStatusPayload(ctx),
	}
	if outside, bytesOut, err := r.offlineStore.StatsForDir(ctx, dir); err == nil {
		storage["pins_outside_dir"] = outside
		storage["pins_outside_bytes"] = bytesOut
	}
	return EncodeOK(map[string]any{
		"rows": rows, "counts": proj.Counts, "storage": storage,
		"bandwidth":               map[string]any{"download_bps": r.aggregateBPS(), "speed_text": ""},
		"missing_check_truncated": false,
	})
}

func mergeStorageProvenance(cur, next string) string {
	rank := func(p string) int {
		switch p {
		case provenanceMirror:
			return 3
		case provenanceDaemonLibrary:
			return 2
		case provenanceLegacyOffline:
			return 1
		default:
			return 0
		}
	}
	if rank(next) > rank(cur) {
		return next
	}
	return cur
}

func isDownloadedTrackState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "pinned", "completed", "ready", "imported":
		return true
	default:
		return false
	}
}

func (r *Router) downloadRow(ctx context.Context, s *library.DownloadSession, items []library.DownloadSessionTrack, legacy bool, pins map[string]library.OfflinePin) map[string]any {
	itemsOut := make([]map[string]any, 0, len(items))
	mirrorSet := r.mirrorContentSet(ctx)
	mirrorDir := r.effectiveMirrorDir()
	rowKind := ""
	rowCanonical := ""
	rowState := ""
	rowProvenance := ""
	for _, tr := range items {
		pinKind, canonical, libState, relPath, prov := "", "", "", "", ""
		downloaded := isDownloadedTrackState(tr.State)
		if p, ok := pins[tr.TrackKey]; ok {
			prov = r.pinStorageProvenance(ctx, p, mirrorSet)
			if downloaded {
				pinKind = p.PinKind
			}
			if downloaded && p.ContentID != "" {
				canonical = firstNonEmpty(tr.LocalPath, p.LocalPath)
				libState = p.LibraryState
				relPath = p.RelPath
			}
		} else if downloaded && strings.TrimSpace(tr.LocalPath) != "" {
			if mirrorDir != "" && library.PathWithinDir(mirrorDir, tr.LocalPath) {
				prov = provenanceMirror
			} else {
				prov = provenanceLegacyOffline
			}
		}
		rowProvenance = mergeStorageProvenance(rowProvenance, prov)
		if rowKind == "" && pinKind != "" {
			rowKind = pinKind
		}
		if rowCanonical == "" && canonical != "" {
			rowCanonical = canonical
			rowState = libState
		}
		itemsOut = append(itemsOut, map[string]any{
			"track_key": tr.TrackKey, "title": tr.Title, "artist_name": tr.ArtistName,
			"state": tr.State, "percent": tr.Percent, "bytes_done": tr.BytesDone,
			"bytes_total": tr.BytesTotal, "error_code": tr.ErrorCode, "error_text": tr.ErrorText,
			"local_path": tr.LocalPath, "verification_state": tr.VerificationState,
			"source_tier": tr.SourceTier, "source_label": tr.SourceLabel,
			"pin_kind": pinKind, "canonical_path": canonical, "library_state": libState,
			"library_rel_path": relPath, "storage_provenance": prov,
		})
	}
	if rowProvenance == "" && strings.TrimSpace(s.OfflineDir) != "" && mirrorDir != "" && samePath(s.OfflineDir, mirrorDir) {
		rowProvenance = provenanceMirror
	}
	debridMapID, debridMapState, debridMapCheckedAt := "", "", int64(0)
	cacheOnDebrid := false
	if r.debridContentStore != nil {
		albumKey := albumKeyFor(s.AlbumMBID, s.ArtistName, s.Title)
		if s.ScopeType != library.OfflineScopeAlbum {
			albumKey = ""
		}
		if albumKey != "" && albumKey != "album:|" {
			if mapping, ok, err := r.debridContentStore.LatestByAlbum(ctx, albumKey); err == nil && ok {
				debridMapID, debridMapState, debridMapCheckedAt = mapping.MapID, mapping.State, mapping.CheckedAt
				cacheOnDebrid = r.canOfferDebridWarm(mapping)
			}
		}
	}
	row := map[string]any{
		"download_id": s.SessionID, "scope_type": s.ScopeType, "scope_id": s.ScopeID,
		"scope_key": s.ScopeKey, "kind": s.Kind, "title": s.Title, "subtitle": s.Subtitle,
		"album_mbid": s.AlbumMBID, "artist_name": s.ArtistName, "state": s.State,
		"source_kind": s.SourceKind, "source_tier": s.SourceTier,
		"source_visibility": s.SourceVisibility, "source_provider_name": s.SourceProvider,
		"source_release_title": s.SourceRelease, "source_codec": s.SourceCodec,
		"source_quality": s.SourceQuality, "mixed_sources": s.MixedSources,
		"attempt_count": s.AttemptCount, "cloud_job_id": s.CloudJobID,
		"total_tracks": s.TotalTracks, "completed_tracks": s.CompletedTracks,
		"failed_tracks": s.FailedTracks, "canceled_tracks": s.CanceledTracks,
		"unmatched_tracks": s.UnmatchedTracks, "pending_tracks": s.PendingTracks,
		"bytes_done": s.BytesDone, "bytes_total": s.BytesTotal,
		"verification_state": s.VerificationState, "missing_count": s.MissingCount,
		"started_at": s.StartedAt, "finished_at": s.FinishedAt, "updated_at": s.UpdatedAt,
		"legacy": legacy, "items": itemsOut,
		"pin_kind": rowKind, "canonical_path": rowCanonical, "library_state": rowState,
		"storage_provenance": rowProvenance,
		"debrid_map_id":      debridMapID, "debrid_map_state": debridMapState,
		"debrid_map_checked_at": debridMapCheckedAt,
		"actions": map[string]any{
			"cancel":          s.State == "active" || s.State == "paused",
			"pause":           s.State == "active" && s.Kind != "track" && s.SourceKind != "cloud",
			"resume":          s.State == "paused",
			"retry":           s.State == "failed" || s.State == "canceled" || s.State == "partial",
			"verify":          s.State == "completed" || s.State == "partial" || s.State == "canceled",
			"remove":          s.State != "active" && s.State != "paused",
			"cache_on_debrid": cacheOnDebrid,
		},
	}
	if (s.State == "active" || s.State == "paused") && r.telemetry != nil {
		if ev, ok := r.telemetry.OfflineSnapshot(s.ScopeKey); ok {
			row["progress"] = ev
			row["live_percent"] = ev.Percent
			row["speed_text"] = ev.SpeedText
		}
	}
	return row
}

// archiveDownloadRows projects Core M20 archive jobs into the existing
// downloads.list multi-source row shape. The daemon is authoritative; the
// client stores no archive job state.
func (r *Router) archiveDownloadRows(ctx context.Context) []map[string]any {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsArchive() {
		return nil
	}
	resp, err := r.daemonClient.ListArchiveJobs(ctx, &pbv1.ListArchiveJobsRequest{Limit: 100})
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(resp.GetJobs()))
	for _, job := range resp.GetJobs() {
		state := strings.TrimPrefix(strings.ToLower(job.GetState().String()), "archive_job_state_")
		progress := 0.0
		if job.GetTotalBytes() > 0 {
			progress = float64(job.GetBytesDone()) / float64(job.GetTotalBytes())
		}
		actions := map[string]any{
			"cancel": state != "completed" && state != "partial" && state != "seeding" && state != "failed" && state != "canceled" && state != "interrupted",
			"retry":  state == "failed" || state == "canceled" || state == "interrupted" || state == "partial",
			"remove": state != "queued" && state != "resolving" && state != "fetching" && state != "verifying" && state != "extracting" && state != "importing",
		}
		out = append(out, map[string]any{
			"download_id": "archive:" + job.GetJobId(), "scope_type": "archive_org",
			"scope_id": job.GetIdentifier(), "scope_key": "archive:" + job.GetJobId(),
			"kind": "archive", "title": job.GetIdentifier(),
			"subtitle": strings.ToLower(job.GetTransport().String()),
			"state":    state, "source_kind": "archive", "source_label": "Internet Archive",
			"source_tier": 4, "source_provider_name": "archive.org",
			"total_tracks": job.GetFileCount(), "completed_tracks": job.GetCompletedCount(),
			"failed_tracks": job.GetFailedCount(), "bytes_done": job.GetBytesDone(),
			"bytes_total": job.GetTotalBytes(), "progress_percent": progress * 100,
			"seed_state": job.GetSeedState(), "seed_bytes": job.GetSeedBytes(),
			"pin_kind": job.GetPinKind(), "error_code": job.GetErrorCode(),
			"error_text": job.GetErrorText(), "items": []map[string]any{},
			"created_at": job.GetCreatedAtMs() / 1000, "updated_at": job.GetUpdatedAtMs() / 1000,
			"finished_at": job.GetFinishedAtMs() / 1000,
			"actions":     actions,
		})
	}
	return out
}

func (r *Router) autoCacheRows(ctx context.Context) []map[string]any {
	if r.albumCache == nil {
		return nil
	}
	jobs, err := r.albumCache.Status(ctx, "")
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0)
	for _, job := range jobs {
		if job.State != library.AlbumCacheStateQueued && job.State != library.AlbumCacheStateRunning {
			continue
		}
		out = append(out, map[string]any{
			"download_id": "auto:" + job.AlbumKey, "scope_key": "auto:" + job.AlbumKey,
			"kind": "auto_cache", "title": firstNonEmpty(job.SourceRelease, job.AlbumKey),
			"state": job.State, "total_tracks": job.TotalTracks, "completed_tracks": job.CompletedTracks,
			"bytes_done": job.BytesDone, "bytes_total": job.BytesTotal,
			"updated_at":       job.UpdatedAt,
			"progress_percent": library.OfflinePercent(job.BytesDone, job.BytesTotal),
			"actions":          map[string]any{"cancel": true}, "items": []map[string]any{},
		})
	}
	return out
}

func (r *Router) standaloneTransferRows(seenTransfers, activeHandoffHashes map[string]bool) []map[string]any {
	if r.telemetry == nil {
		return nil
	}
	snap := r.telemetry.Snapshot(context.Background())
	out := make([]map[string]any, 0)
	for _, row := range snap.Rows {
		if row.Kind != "stream" || row.TransferID == "" || seenTransfers[row.TransferID] {
			continue
		}
		if row.SourceKind != "external_torrent" && row.SourceKind != "debrid_hybrid" {
			continue
		}
		if row.SourceKind == "debrid_hybrid" && activeHandoffHashes[strings.ToLower(strings.TrimSpace(row.InfoHash))] {
			continue
		}
		out = append(out, map[string]any{
			"download_id": "transfer:" + row.TransferID, "scope_key": "transfer:" + row.TransferID,
			"kind": "transfer", "title": row.Title, "state": row.State,
			"progress_percent": row.ProgressPercent, "transfer_id": row.TransferID,
			"source_kind": row.SourceKind, "updated_at": row.UpdatedAtMS / 1000,
			"actions": map[string]any{"cancel": true},
			"items":   []map[string]any{},
		})
	}
	return out
}

func (r *Router) allLegacyDownloadRows(ctx context.Context) ([]map[string]any, error) {
	scopes, err := r.downloadsStore.ScopesWithPinsWithoutFinishedSession(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for _, key := range scopes {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			continue
		}
		st, sid := parts[0], parts[1]
		pins, _ := r.offlineStore.ListPins(ctx, st, sid, "")
		completed := 0
		var updatedAt int64
		for _, p := range pins {
			if p.Status == library.OfflineStatusPinned {
				completed++
			}
			if p.PinnedAt > updatedAt {
				updatedAt = p.PinnedAt
			}
		}
		state := "completed"
		if completed == 0 {
			state = "failed"
		}
		title, artist := legacyTitle(pins, sid)
		mirrorSet := r.mirrorContentSet(ctx)
		items := make([]map[string]any, 0, len(pins))
		rowKind := ""
		rowCanonical := ""
		rowState := ""
		rowProvenance := ""
		for _, p := range pins {
			prov := r.pinStorageProvenance(ctx, p, mirrorSet)
			rowProvenance = mergeStorageProvenance(rowProvenance, prov)
			downloaded := isDownloadedTrackState(p.Status)
			trackPinKind := ""
			if downloaded {
				trackPinKind = p.PinKind
			}
			if rowKind == "" && trackPinKind != "" {
				rowKind = trackPinKind
			}
			if rowCanonical == "" && downloaded && p.ContentID != "" {
				rowCanonical = p.LocalPath
				rowState = p.LibraryState
			}
			items = append(items, map[string]any{
				"track_key": p.TrackKey, "title": p.Title, "artist_name": p.Artist,
				"state": p.Status, "percent": 100, "local_path": p.LocalPath,
				"bytes_done": p.SizeBytes, "bytes_total": p.SizeBytes,
				"verification_state": "unverified",
				"pin_kind":           trackPinKind, "canonical_path": p.LocalPath,
				"library_state": p.LibraryState, "library_rel_path": p.RelPath,
				"storage_provenance": prov,
			})
		}
		albumMBID := ""
		if st == library.OfflineScopeAlbum {
			albumMBID = sid
		}
		out = append(out, map[string]any{
			"download_id": "legacy:" + key, "scope_key": key, "scope_type": st,
			"scope_id": sid, "kind": st, "title": title, "subtitle": artist,
			"album_mbid": albumMBID, "artist_name": artist,
			"state": state, "legacy": true, "total_tracks": len(pins),
			"completed_tracks": completed, "bytes_total": legacyBytes(pins),
			"updated_at": updatedAt, "finished_at": updatedAt,
			"pin_kind": rowKind, "canonical_path": rowCanonical, "library_state": rowState,
			"storage_provenance": rowProvenance,
			"actions":            map[string]any{"verify": true, "remove": true, "retry": false, "open_album": albumMBID != ""},
			"items":              items,
		})
	}
	return out, nil
}

func (r *Router) legacyDownloadRows(ctx context.Context, tab, kind, query string) ([]map[string]any, error) {
	all, err := r.allLegacyDownloadRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(all))
	wantTab := downloadTab(strings.ToLower(strings.TrimSpace(tab)))
	for _, row := range all {
		target := classifyDownloadRow(downloadSourceLegacyPin, stringValue(row["state"]), intValue(row["completed_tracks"]), "", "")
		if wantTab != "" && target != wantTab {
			continue
		}
		out = append(out, row)
	}
	return filterDownloadRows(out, kind, query), nil
}

func legacyTitle(pins []library.OfflinePin, fallback string) (string, string) {
	for _, p := range pins {
		if p.Album != "" {
			return p.Album, p.Artist
		}
	}
	if len(pins) > 0 {
		return pins[0].Title, pins[0].Artist
	}
	return fallback, ""
}

func legacyBytes(pins []library.OfflinePin) int64 {
	var n int64
	for _, p := range pins {
		n += p.SizeBytes
	}
	return n
}

func (r *Router) handleDownloadsItems(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadsItemsRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil || strings.TrimSpace(req.DownloadID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("download_id is required."))
	}
	items, total, legacy, unavailableReason, err := r.downloadItemsFor(ctx, req.DownloadID, req.Offset, req.Limit, req.State)
	if err != nil {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	resp := map[string]any{"download_id": req.DownloadID, "items": items, "total": total, "legacy": legacy}
	if unavailableReason != "" {
		resp["track_list_unavailable"] = true
		resp["track_list_reason"] = unavailableReason
	}
	return EncodeOK(resp)
}

func (r *Router) downloadItemsFor(ctx context.Context, id string, offset, limit int, state string) ([]map[string]any, int, bool, string, error) {
	if strings.HasPrefix(id, "youtube:") {
		if r.daemonClient == nil || !r.daemonClient.IsConnected() {
			return nil, 0, false, "", daemon.ErrNotConnected
		}
		if !r.daemonClient.SupportsYouTube() {
			return nil, 0, false, "", errors.New("youtube source unsupported")
		}
		jobID := strings.TrimSpace(strings.TrimPrefix(id, "youtube:"))
		resp, err := r.daemonClient.GetYouTubeJob(ctx, jobID)
		if err != nil {
			return nil, 0, false, "", err
		}
		var meta library.YouTubeJobMeta
		if r.ytMetaStore != nil {
			meta, _, _ = r.ytMetaStore.Get(ctx, jobID)
		}
		mirrorSet := r.mirrorContentSet(ctx)
		allItems := make([]map[string]any, 0, len(resp.GetFiles()))
		for _, f := range resp.GetFiles() {
			if f == nil {
				continue
			}
			fState := strings.ToLower(strings.TrimSpace(f.GetState()))
			if state != "" && fState != state {
				continue
			}
			pct := 0.0
			if f.GetSizeBytes() > 0 {
				pct = float64(f.GetBytesDone()) * 100.0 / float64(f.GetSizeBytes())
			} else if fState == "imported" {
				pct = 100
			}
			prov := ""
			localPath := strings.TrimSpace(f.GetAbsPath())
			libState := ""
			if f.GetContentId() != "" {
				if mirrorSet[f.GetContentId()] {
					prov = provenanceMirror
				} else {
					prov = provenanceDaemonLibrary
				}
				libState = "present"
			}
			ytTrackPinKind := ""
			if isDownloadedTrackState(fState) {
				ytTrackPinKind = firstNonEmpty(meta.PinKind, resp.GetJob().GetPinKind())
			}
			tk := library.CanonicalTrackKey("", meta.ArtistName, firstNonEmpty(f.GetTitle(), meta.Title))
			allItems = append(allItems, map[string]any{
				"track_key":          tk,
				"video_id":           f.GetVideoId(),
				"title":              firstNonEmpty(f.GetTitle(), f.GetVideoId()),
				"artist_name":        meta.ArtistName,
				"state":              fState,
				"percent":            pct,
				"bytes_done":         f.GetBytesDone(),
				"bytes_total":        f.GetSizeBytes(),
				"error_code":         f.GetErrorCode(),
				"error_text":         resolvers.SanitizeYouTubeErrorText(f.GetErrorText()),
				"local_path":         localPath,
				"canonical_path":     localPath,
				"library_state":      libState,
				"library_rel_path":   f.GetRelPath(),
				"pin_kind":           ytTrackPinKind,
				"source_tier":        4,
				"source_label":       "YouTube Music",
				"storage_provenance": prov,
			})
		}
		return paginateMaps(allItems, offset, limit), len(allItems), false, "", nil
	}
	if strings.HasPrefix(id, "cloud:") || strings.HasPrefix(id, "debrid:") {
		if r.debridCloud == nil {
			return nil, 0, false, "", errors.New("debrid cloud not initialized")
		}
		jobID := strings.TrimPrefix(id, "cloud:")
		jobID = strings.TrimPrefix(jobID, "debrid:")
		job, err := r.debridCloud.Job(ctx, strings.TrimSpace(jobID))
		if err != nil {
			return nil, 0, false, "", err
		}
		allItems, _, unavailableReason := r.resolveCloudTracks(ctx, job)
		filtered := allItems
		if st := strings.TrimSpace(state); st != "" {
			filtered = make([]map[string]any, 0, len(allItems))
			for _, it := range allItems {
				if stringValue(it["state"]) == st {
					filtered = append(filtered, it)
				}
			}
		}
		return paginateMaps(filtered, offset, limit), len(filtered), false, unavailableReason, nil
	}
	if strings.HasPrefix(id, "legacy:") {
		key := strings.TrimPrefix(id, "legacy:")
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			return nil, 0, true, "", errors.New("bad legacy id")
		}
		pins, err := r.offlineStore.ListPins(ctx, parts[0], parts[1], "")
		if err != nil {
			return nil, 0, true, "", err
		}
		mirrorSet := r.mirrorContentSet(ctx)
		out := make([]map[string]any, 0, len(pins))
		for _, p := range pins {
			if state != "" && p.Status != state {
				continue
			}
			prov := r.pinStorageProvenance(ctx, p, mirrorSet)
			trackPinKind := ""
			if isDownloadedTrackState(p.Status) {
				trackPinKind = p.PinKind
			}
			out = append(out, map[string]any{
				"track_key": p.TrackKey, "title": p.Title, "artist_name": p.Artist,
				"state": p.Status, "percent": 100, "local_path": p.LocalPath,
				"bytes_done": p.SizeBytes, "bytes_total": p.SizeBytes,
				"pin_kind": trackPinKind, "canonical_path": p.LocalPath,
				"library_state": p.LibraryState, "library_rel_path": p.RelPath,
				"storage_provenance": prov,
			})
		}
		return paginateMaps(out, offset, limit), len(out), true, "", nil
	}
	tracks, err := r.downloadsStore.ListItems(ctx, id, offset, limit)
	if err != nil {
		return nil, 0, false, "", err
	}
	all, _ := r.downloadsStore.ListItems(ctx, id, 0, 10000)
	pinByTrack := map[string]library.OfflinePin{}
	if r.offlineStore != nil {
		if sess, ok, _ := r.downloadsStore.Get(ctx, id); ok {
			if pins, perr := r.offlineStore.ListPins(ctx, sess.ScopeType, sess.ScopeID, ""); perr == nil {
				for _, p := range pins {
					pinByTrack[p.TrackKey] = p
				}
			}
		}
	}
	mirrorSet := r.mirrorContentSet(ctx)
	mirrorDir := r.effectiveMirrorDir()
	out := make([]map[string]any, 0, len(tracks))
	for _, tr := range tracks {
		if state != "" && tr.State != state {
			continue
		}
		pinKind, canonical, libState, relPath, prov := "", "", "", "", ""
		downloaded := isDownloadedTrackState(tr.State)
		if p, ok := pinByTrack[tr.TrackKey]; ok {
			prov = r.pinStorageProvenance(ctx, p, mirrorSet)
			if downloaded {
				pinKind = p.PinKind
			}
			if downloaded && p.ContentID != "" {
				canonical = firstNonEmpty(tr.LocalPath, p.LocalPath)
				libState = p.LibraryState
				relPath = p.RelPath
			}
		} else if downloaded && strings.TrimSpace(tr.LocalPath) != "" {
			if mirrorDir != "" && library.PathWithinDir(mirrorDir, tr.LocalPath) {
				prov = provenanceMirror
			} else {
				prov = provenanceLegacyOffline
			}
		}
		out = append(out, map[string]any{
			"track_key": tr.TrackKey, "title": tr.Title, "artist_name": tr.ArtistName,
			"state": tr.State, "percent": tr.Percent, "bytes_done": tr.BytesDone,
			"bytes_total": tr.BytesTotal, "error_code": tr.ErrorCode, "error_text": tr.ErrorText,
			"local_path": tr.LocalPath, "verification_state": tr.VerificationState,
			"source_tier": tr.SourceTier, "source_label": tr.SourceLabel,
			"pin_kind": pinKind, "canonical_path": canonical, "library_state": libState,
			"library_rel_path": relPath, "storage_provenance": prov,
		})
	}
	return out, len(all), false, "", nil
}

func paginateMaps(in []map[string]any, offset, limit int) []map[string]any {
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if offset >= len(in) {
		return []map[string]any{}
	}
	end := offset + limit
	if end > len(in) {
		end = len(in)
	}
	return in[offset:end]
}

func (r *Router) handleDownloadsStats(ctx context.Context) []byte {
	proj, _ := r.projectDownloads(ctx)
	stats, _ := r.offlineStore.Stats(ctx)
	dir := r.effectiveOfflineDir()
	free, total, ok := library.DiskSpace(dir)
	return EncodeOK(map[string]any{
		"counts": proj.Counts,
		"storage": map[string]any{
			"offline_dir": dir, "used_bytes": stats.TotalBytes, "free_bytes": free,
			"total_bytes": total, "space_supported": ok,
			"mirror": r.mirrorStatusPayload(ctx),
		},
		"bandwidth": map[string]any{"download_bps": r.aggregateBPS()},
	})
}

func (r *Router) handleDownloadsVerify(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadsVerifyRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil || req.DownloadID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("download_id is required."))
	}
	if strings.HasPrefix(req.DownloadID, "legacy:") {
		return EncodeErrorCode("not_supported", errors.New("Legacy downloads are verified through their pins."))
	}
	if strings.HasPrefix(req.DownloadID, "youtube:") {
		return r.verifyYouTubeDownload(ctx, strings.TrimSpace(strings.TrimPrefix(req.DownloadID, "youtube:")))
	}
	sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
	if !ok {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	if sess.State == "active" || sess.State == "paused" {
		return EncodeErrorCode("download_active", errors.New("Wait for the download to finish before verifying."))
	}
	tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
	dir := r.effectiveOfflineDir()
	pinByTrack := map[string]library.OfflinePin{}
	if pins, perr := r.offlineStore.ListPins(ctx, sess.ScopeType, sess.ScopeID, ""); perr == nil {
		for _, p := range pins {
			pinByTrack[p.TrackKey] = p
		}
	}
	missing := make([]map[string]any, 0)
	unverified := 0
	daemonChecked := false
	healthUpdated := false
	mirrorUpdated := false
	mirrorSet := r.mirrorContentSet(ctx)
	mirrorDir := r.effectiveMirrorDir()
	for i := range tracks {
		tr := &tracks[i]
		if p, ok := pinByTrack[tr.TrackKey]; ok && p.ContentID != "" {
			prov := r.pinStorageProvenance(ctx, p, mirrorSet)
			isMirror := prov == provenanceMirror || (mirrorDir != "" && library.PathWithinDir(mirrorDir, firstNonEmpty(p.LocalPath, tr.LocalPath)))
			if isMirror {
				localPath := firstNonEmpty(p.LocalPath, tr.LocalPath)
				expectedSize := p.SizeBytes
				if r.mirrorStore != nil {
					if mItem, mFound, _ := r.mirrorStore.GetItem(ctx, p.ContentID); mFound && mItem != nil {
						if localPath == "" {
							localPath = mItem.LocalPath
						}
						if mItem.SizeBytes > 0 {
							expectedSize = mItem.SizeBytes
						}
					}
				}
				if localPath == "" || (mirrorDir != "" && !library.PathWithinDir(mirrorDir, localPath)) {
					_ = r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, "missing")
					if r.mirrorStore != nil {
						_ = r.mirrorStore.SetItemState(ctx, p.ContentID, library.MirrorStateMissing)
					}
					tr.VerificationState = "missing"
					tr.ErrorCode = "missing_in_mirror"
					missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "missing_in_mirror"})
					healthUpdated = true
					mirrorUpdated = true
					continue
				}
				actualSize, diskState := verifyMirrorFileOnDisk(ctx, localPath, p.ContentID, expectedSize)
				if diskState == library.MirrorStatePresent {
					if info, sErr := os.Lstat(localPath); sErr == nil {
						tr.FileMTime = info.ModTime().Unix()
					}
					tr.FileSize = actualSize
					tr.LocalPath = localPath
					tr.VerificationState = "verified"
					tr.ErrorCode = ""
					_ = r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, "present")
					if r.mirrorStore != nil {
						_ = r.mirrorStore.SetItemState(ctx, p.ContentID, library.MirrorStatePresent)
					}
					healthUpdated = true
					mirrorUpdated = true
				} else if diskState == library.MirrorStateCorrupt {
					tr.FileSize = actualSize
					tr.LocalPath = localPath
					if expectedSize > 0 && actualSize != expectedSize {
						tr.VerificationState = "size_mismatch"
					} else {
						tr.VerificationState = "unreadable"
					}
					tr.ErrorCode = "mirror_verify_failed"
					missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "mirror_corrupt"})
					_ = r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, "missing")
					if r.mirrorStore != nil {
						_ = r.mirrorStore.SetItemState(ctx, p.ContentID, library.MirrorStateCorrupt)
					}
					healthUpdated = true
					mirrorUpdated = true
				} else {
					tr.VerificationState = "missing"
					tr.ErrorCode = "missing_in_mirror"
					missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "missing_in_mirror"})
					_ = r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, "missing")
					if r.mirrorStore != nil {
						_ = r.mirrorStore.SetItemState(ctx, p.ContentID, library.MirrorStateMissing)
					}
					healthUpdated = true
					mirrorUpdated = true
				}
				continue
			}

			// Milestone 27: canonical daemon items are verified through the daemon,
			// not by checking the legacy offline directory.
			// UI M27.1: never write "missing" when the daemon could not answer
			// (disconnected, unsupported, or an RPC error). An unverified result
			// keeps the last observation instead of fabricating data loss.
			if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
				tr.VerificationState = "unverified"
				tr.ErrorCode = "daemon_unavailable"
				unverified++
				continue
			}
			daemonChecked = true
			resp, rerr := r.daemonClient.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: p.ContentID})
			if rerr != nil {
				tr.VerificationState = "unverified"
				tr.ErrorCode = "verify_failed"
				unverified++
				continue
			}
			state := "missing"
			if resp != nil && resp.GetFound() {
				state = "present"
				if item := resp.GetItem(); item != nil && item.GetSizeBytes() > 0 {
					tr.FileSize = int64(item.GetSizeBytes())
				}
				tr.LocalPath = resp.GetAbsPath()
			}
			_ = r.offlineStore.SetPinLibraryHealth(ctx, p.PinID, state)
			healthUpdated = true
			if state == "present" {
				tr.VerificationState = "verified"
			} else {
				tr.VerificationState = "missing"
				tr.ErrorCode = "missing_in_library"
				missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "missing_in_library"})
			}
			continue
		}
		if tr.LocalPath == "" {
			if tr.State == "unmatched" || tr.State == "skipped" {
				continue
			}
			tr.VerificationState = "missing"
			tr.ErrorCode = "missing_on_disk"
			missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "missing_on_disk"})
			continue
		}
		if !withinDir(dir, tr.LocalPath) {
			tr.VerificationState = "outside_offline_dir"
			missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "outside_offline_dir"})
			continue
		}
		info, err := os.Lstat(tr.LocalPath)
		if err != nil || !info.Mode().IsRegular() {
			tr.VerificationState = "unreadable"
			missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "unreadable"})
			continue
		}
		expectedSize := tr.FileSize
		expectedMTime := tr.FileMTime
		tr.FileSize = info.Size()
		tr.FileMTime = info.ModTime().Unix()
		switch {
		case expectedSize > 0 && info.Size() != expectedSize:
			tr.VerificationState = "size_mismatch"
			missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "size_mismatch"})
		case expectedMTime > 0 && info.ModTime().Unix() != expectedMTime:
			tr.VerificationState = "mtime_changed"
			missing = append(missing, map[string]any{"track_key": tr.TrackKey, "title": tr.Title, "reason": "mtime_changed"})
		default:
			tr.VerificationState = "verified"
		}
	}
	state := "verified"
	if len(missing) > 0 {
		state = "missing"
	} else if unverified > 0 {
		state = "unverified"
	}
	_ = r.downloadsStore.SetVerification(ctx, sess.SessionID, state, len(missing), nowUnix(), tracks)
	_ = r.Emit("downloads.updated", map[string]any{"download_id": sess.SessionID, "action": "verify", "state": state})
	if healthUpdated {
		// UI M27.1: pin health changed; let the shell refetch offline.list so the
		// album missing banner follows the same observation.
		_ = r.Emit("offline.updated", map[string]any{
			"action": "verify", "scope_key": sess.ScopeKey, "state": state, "missing_count": len(missing),
		})
	}
	if mirrorUpdated {
		_ = r.Emit("library.mirror.updated", map[string]any{
			"action": "verify", "download_id": sess.SessionID, "state": state, "missing_count": len(missing),
		})
	}
	return EncodeOK(map[string]any{
		"download_id": sess.SessionID, "verification_state": state,
		"missing_count": len(missing), "missing": missing, "checked_at": nowUnix(),
		"daemon_checked": daemonChecked,
	})
}

func (r *Router) handleDownloadRetry(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadRetryRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil || req.DownloadID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("download_id is required."))
	}
	if strings.HasPrefix(req.DownloadID, "legacy:") {
		return EncodeErrorCode("not_supported", errors.New("Open the album and download again."))
	}
	if strings.HasPrefix(req.DownloadID, "youtube:") {
		if r.daemonClient == nil || !r.daemonClient.IsConnected() {
			return EncodeError(daemon.ErrNotConnected)
		}
		jobID := strings.TrimSpace(strings.TrimPrefix(req.DownloadID, "youtube:"))
		resp, err := r.daemonClient.RetryYouTubeJob(ctx, jobID)
		if err != nil {
			return EncodeError(err)
		}
		_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + resp.GetJobId(), "action": "retry"})
		return EncodeOK(map[string]any{
			"started":     true,
			"download_id": "youtube:" + resp.GetJobId(),
			"job_id":      resp.GetJobId(),
		})
	}
	sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
	if !ok {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	if sess.State == "active" || sess.State == "paused" {
		return EncodeErrorCode("busy", errors.New("A download is already running."))
	}
	tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
	tracks, _ = r.reconcileSessionTracksWithPins(ctx, &sess, tracks)
	pinByTrack := map[string]library.OfflinePin{}
	if pins, perr := r.offlineStore.ListPins(ctx, sess.ScopeType, sess.ScopeID, ""); perr == nil {
		for _, p := range pins {
			pinByTrack[p.TrackKey] = p
		}
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	selected := make([]library.DownloadSessionTrack, 0)
	pinned := 0
	for _, tr := range tracks {
		pinMissing := false
		if p, ok := pinByTrack[tr.TrackKey]; ok && pinMissingFromLibrary(p) {
			pinMissing = true
		}
		if tr.State == "pinned" && !pinMissing {
			pinned++
			continue
		}
		take := false
		switch mode {
		case "all":
			take = tr.State != "pinned" || pinMissing
		case "missing":
			// UI M27.1: a pinned item whose canonical file is gone must be
			// selectable even before the session was re-verified.
			take = tr.State == "failed" || tr.State == "unmatched" || tr.VerificationState == "missing" || pinMissing
		default:
			take = tr.State == "failed"
		}
		if take && len(selected) < 25 {
			selected = append(selected, tr)
		}
	}
	if len(selected) == 0 {
		return EncodeOK(map[string]any{"started": false, "download_id": sess.SessionID, "remaining": 0})
	}
	remaining := 0
	for _, tr := range tracks {
		if tr.State != "pinned" && !containsTrack(selected, tr.TrackKey) {
			if tr.State == "failed" || tr.State == "unmatched" {
				remaining++
			}
		}
	}
	return r.launchSessionTrackRetry(ctx, sess, tracks, selected, pinned, remaining, mode)
}

func (r *Router) launchSessionTrackRetry(ctx context.Context, sess library.DownloadSession, tracks, selected []library.DownloadSessionTrack, pinned, remaining int, mode string) []byte {
	newPlan := &offlinePinPlan{Total: sess.TotalTracks, Baseline: pinned}
	r.telemetry.ClearOfflineDismissed(library.OfflineScopeKey(sess.ScopeType, sess.ScopeID, ""))
	for _, tr := range tracks {
		newPlan.Specs = append(newPlan.Specs, library.OfflineTrackSpec{
			TrackKey: tr.TrackKey, RecordingMBID: tr.RecordingMBID, Title: tr.Title,
			ArtistName: tr.ArtistName, AlbumTitle: tr.AlbumTitle, DurationMS: tr.DurationMS,
		})
	}
	for _, tr := range selected {
		newPlan.Items = append(newPlan.Items, library.OfflinePinItem{Spec: library.OfflineTrackSpec{
			TrackKey: tr.TrackKey, RecordingMBID: tr.RecordingMBID, Title: tr.Title,
			ArtistName: tr.ArtistName, AlbumTitle: tr.AlbumTitle, DurationMS: tr.DurationMS,
		}})
	}
	reqPin := OfflinePinRequest{ScopeType: sess.ScopeType, ScopeID: sess.ScopeID}
	newSess, _ := r.createDownloadSession(ctx, reqPin, newPlan, sess.Title, sess.Subtitle)
	if newSess == nil {
		return EncodeErrorCode("store_error", errors.New("Could not start retry."))
	}
	runCtx := r.ctx
	if runCtx == nil {
		runCtx = context.Background()
	}
	_ = r.Emit("downloads.updated", map[string]any{
		"download_id": newSess.SessionID, "scope_key": sess.ScopeKey, "action": "retry",
	})
	go func() {
		preserved := preservedProgressFromSessionTracks(tracks)
		res, err := r.offlineMgr.PinItemsWithOptions(runCtx, sess.ScopeType, sess.ScopeID, newPlan.Items, library.OfflinePinOptions{
			ExpectedTotalTracks: sess.TotalTracks,
			CompletedBaseline:   pinned,
			PreservedTracks:     preserved,
		})
		if err != nil {
			_ = r.downloadsStore.SetState(context.Background(), newSess.SessionID, "failed", "internal", "Retry failed.", nowUnix())
			_ = r.Emit("downloads.updated", map[string]any{
				"download_id": newSess.SessionID, "scope_key": sess.ScopeKey, "action": "finalize", "state": "failed",
			})
			return
		}
		r.finalizeDownloadSession(context.Background(), newSess, newPlan, res)
		r.reconcileRetainedOfflineScopes(context.Background())
	}()
	return EncodeOK(map[string]any{
		"started": true, "download_id": newSess.SessionID, "mode": mode,
		"deferred": false, "remaining": remaining, "retried": len(selected),
	})
}

func containsTrack(items []library.DownloadSessionTrack, key string) bool {
	for _, it := range items {
		if it.TrackKey == key {
			return true
		}
	}
	return false
}

func (r *Router) handleDownloadTrackAction(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadTrackActionRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid download track action."))
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "skip" && action != "retry" {
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported action."))
	}
	if action == "retry" {
		if strings.TrimSpace(req.DownloadID) == "" || len(req.TrackKeys) == 0 {
			return EncodeErrorCode("invalid_argument", errors.New("download_id and track_keys are required."))
		}
		if strings.HasPrefix(req.DownloadID, "legacy:") {
			return EncodeErrorCode("not_supported", errors.New("Open the album and download again."))
		}
		if strings.HasPrefix(req.DownloadID, "youtube:") {
			if r.daemonClient == nil || !r.daemonClient.IsConnected() {
				return EncodeError(daemon.ErrNotConnected)
			}
			jobID := strings.TrimSpace(strings.TrimPrefix(req.DownloadID, "youtube:"))
			resp, err := r.daemonClient.RetryYouTubeJob(ctx, jobID)
			if err != nil {
				return EncodeError(err)
			}
			_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + resp.GetJobId(), "action": "retry"})
			return EncodeOK(map[string]any{
				"started": true, "download_id": "youtube:" + resp.GetJobId(), "job_id": resp.GetJobId(), "retried": len(req.TrackKeys),
			})
		}
		sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
		if !ok {
			return EncodeErrorCode("not_found", errors.New("Download not found."))
		}
		if sess.State == "active" || sess.State == "paused" {
			return EncodeErrorCode("busy", errors.New("A download is already running."))
		}
		tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
		tracks, _ = r.reconcileSessionTracksWithPins(ctx, &sess, tracks)
		pinByTrack := map[string]library.OfflinePin{}
		if pins, perr := r.offlineStore.ListPins(ctx, sess.ScopeType, sess.ScopeID, ""); perr == nil {
			for _, p := range pins {
				pinByTrack[p.TrackKey] = p
			}
		}
		want := make(map[string]bool, len(req.TrackKeys))
		for _, k := range req.TrackKeys {
			if trimmed := strings.TrimSpace(k); trimmed != "" {
				want[trimmed] = true
			}
		}
		selected := make([]library.DownloadSessionTrack, 0, len(want))
		pinned := 0
		for _, tr := range tracks {
			pinMissing := false
			if p, hasPin := pinByTrack[tr.TrackKey]; hasPin && pinMissingFromLibrary(p) {
				pinMissing = true
			}
			if tr.State == "pinned" && !pinMissing {
				pinned++
				continue
			}
			if want[tr.TrackKey] && (tr.State == "failed" || tr.State == "canceled" || tr.State == "unmatched" || tr.VerificationState == "missing" || pinMissing) {
				selected = append(selected, tr)
			}
		}
		if len(selected) == 0 {
			return EncodeOK(map[string]any{"started": false, "download_id": sess.SessionID, "remaining": 0, "retried": 0})
		}
		remaining := 0
		for _, tr := range tracks {
			if tr.State != "pinned" && !containsTrack(selected, tr.TrackKey) && (tr.State == "failed" || tr.State == "unmatched") {
				remaining++
			}
		}
		return r.launchSessionTrackRetry(ctx, sess, tracks, selected, pinned, remaining, "track")
	}
	sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
	if !ok {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	if sess.State != "active" {
		return EncodeErrorCode("download_active", errors.New("The download is not active."))
	}
	for _, key := range req.TrackKeys {
		r.offlineMgr.SkipTrack(sess.ScopeType, sess.ScopeID, key)
	}
	return EncodeOK(map[string]any{"skipped": len(req.TrackKeys)})
}

func (r *Router) handleDownloadRemoveOffline(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadRemoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil || req.DownloadID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("download_id is required."))
	}
	if !req.Confirm {
		return EncodeErrorCode("confirm_required", errors.New("Confirm removing the offline copy."))
	}
	if strings.HasPrefix(req.DownloadID, "youtube:") {
		if r.daemonClient == nil || !r.daemonClient.IsConnected() {
			return EncodeError(daemon.ErrNotConnected)
		}
		jobID := strings.TrimSpace(strings.TrimPrefix(req.DownloadID, "youtube:"))
		resp, err := r.removeYouTubeDownloadAndPins(ctx, r.daemonClient, jobID, nil, nil)
		if err != nil {
			return EncodeError(err)
		}
		return EncodeOK(map[string]any{
			"removed_pins":    resp.GetRemovedPins(),
			"removed_files":   resp.GetRemovedFiles(),
			"reclaimed_bytes": 0,
		})
	}
	if strings.HasPrefix(req.DownloadID, "cloud:") {
		if r.debridCloud == nil {
			return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
		}
		jobID := strings.TrimSpace(strings.TrimPrefix(req.DownloadID, "cloud:"))
		res, err := r.debridCloud.Delete(ctx, jobID)
		if err != nil {
			return r.debridCloudErrorEnvelope(err)
		}
		_ = r.Emit("downloads.updated", map[string]any{"download_id": req.DownloadID, "action": "remove", "state": "removed"})
		return EncodeOK(map[string]any{
			"removed_pins": 0, "removed_files": 0, "reclaimed_bytes": 0,
			"remote_deleted": res.RemoteDeleted, "remote_delete_error": res.RemoteDeleteError,
		})
	}
	scopeType, scopeID := "", ""
	if strings.HasPrefix(req.DownloadID, "legacy:") {
		parts := strings.SplitN(strings.TrimPrefix(req.DownloadID, "legacy:"), ":", 2)
		if len(parts) == 2 {
			scopeType, scopeID = parts[0], parts[1]
		}
	} else {
		sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
		if !ok {
			return EncodeErrorCode("not_found", errors.New("Download not found."))
		}
		if sess.State == "active" || sess.State == "paused" {
			return EncodeErrorCode("pin_busy", errors.New("Cancel the download before removing its files."))
		}
		scopeType, scopeID = sess.ScopeType, sess.ScopeID
	}
	if scopeType == "" {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	res, err := r.offlineMgr.Unpin(ctx, "", scopeType, scopeID, "")
	if err != nil {
		if errors.Is(err, library.ErrOfflineUnpinBusy) {
			return EncodeErrorCode("pin_busy", errors.New("Cancel the download before removing its files."))
		}
		return EncodeErrorCode("internal", errors.New("Could not remove the offline copy."))
	}
	_, _ = r.downloadsStore.DeleteTerminalByScope(ctx, library.OfflineScopeKey(scopeType, scopeID, ""))
	_ = r.Emit("downloads.updated", map[string]any{"download_id": req.DownloadID, "action": "remove", "state": "removed"})
	return EncodeOK(map[string]any{
		"removed_pins": res.RemovedPins, "removed_files": res.RemovedFiles,
		"reclaimed_bytes": res.ReclaimedBytes, "stats": res.Stats,
	})
}

func (r *Router) handleDownloadClearHistory(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadClearRequest
	_ = json.Unmarshal(bytes.TrimSpace(reqJSON), &req)
	var n int
	if len(req.DownloadIDs) > 0 {
		n, _ = r.downloadsStore.DeleteTerminal(ctx, req.DownloadIDs)
	} else {
		ids := make([]string, 0)
		for _, tab := range []string{"completed", "failed"} {
			sessions, _, _ := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: tab, Limit: 500})
			for _, s := range sessions {
				ids = append(ids, s.SessionID)
			}
		}
		n, _ = r.downloadsStore.DeleteTerminal(ctx, ids)
	}
	_ = r.Emit("downloads.updated", map[string]any{"action": "clear_history", "cleared": n})
	return EncodeOK(map[string]any{"cleared": n})
}

func (r *Router) handleDownloadsBulk(ctx context.Context, reqJSON []byte) []byte {
	var req DownloadBulkRequest
	_ = json.Unmarshal(bytes.TrimSpace(reqJSON), &req)
	switch req.Action {
	case "clear_finished":
		sessions, _, _ := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: "completed", Limit: 500})
		ids := make([]string, 0, len(sessions))
		for _, s := range sessions {
			ids = append(ids, s.SessionID)
		}
		failed, _, _ := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: "failed", Limit: 500})
		for _, s := range failed {
			ids = append(ids, s.SessionID)
		}
		n, _ := r.downloadsStore.DeleteTerminal(ctx, ids)
		return EncodeOK(map[string]any{"cleared": n})
	case "cancel_all":
		started := make([]string, 0)
		sessions, _, _ := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: "active", Limit: 50})
		for _, s := range sessions {
			res := r.cancelOfflineScope(ctx, OfflineCancelRequest{ScopeType: s.ScopeType, ScopeID: s.ScopeID})
			if ok, _ := res["canceled"].(bool); ok {
				started = append(started, s.SessionID)
			}
		}
		if r.debridCloud != nil {
			if jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: 200}); err == nil {
				for _, job := range jobs {
					if job.Status == library.DebridCloudQueued || job.Status == library.DebridCloudDownloading {
						if _, err := r.debridCloud.Cancel(ctx, job.JobID); err == nil {
							started = append(started, "cloud:"+job.JobID)
						}
					}
				}
			}
		}
		if r.albumCache != nil {
			if jobs, err := r.albumCache.Status(ctx, ""); err == nil {
				for _, job := range jobs {
					if job.State == library.AlbumCacheStateQueued || job.State == library.AlbumCacheStateRunning {
						_ = r.albumCache.Cancel(ctx, job.AlbumKey)
						started = append(started, "auto:"+job.AlbumKey)
					}
				}
			}
		}
		if r.telemetry != nil {
			for _, row := range r.telemetry.Snapshot(ctx).Rows {
				if row.Kind == "stream" && row.TransferID != "" &&
					(row.SourceKind == "external_torrent" || row.SourceKind == "debrid_hybrid") {
					if _, _, warn := r.closeOneTransfer(ctx, row.TransferID, false); warn == "" {
						started = append(started, "transfer:"+row.TransferID)
					}
				}
			}
		}
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsYouTube() {
			if yResp, yerr := r.daemonClient.ListYouTubeJobs(ctx, &pbv1.ListYouTubeJobsRequest{Limit: 100}); yerr == nil && yResp != nil {
				for _, job := range yResp.GetJobs() {
					if job == nil {
						continue
					}
					st := youtubeJobStateString(job.GetState())
					if st == "queued" || st == "running" {
						if cResp, cerr := r.daemonClient.CancelYouTubeJob(ctx, job.GetJobId()); cerr == nil && cResp.GetCanceled() {
							started = append(started, "youtube:"+job.GetJobId())
						}
					}
				}
			}
		}
		return EncodeOK(map[string]any{"started": started})
	case "retry_all_failed":
		failed, _, _ := r.downloadsStore.List(ctx, library.DownloadSessionFilter{Tab: "failed", Limit: 50})
		started, deferred := make([]string, 0), make([]string, 0)
		for i, s := range failed {
			if i >= 2 {
				deferred = append(deferred, s.SessionID)
				continue
			}
			payload, _ := json.Marshal(map[string]any{"download_id": s.SessionID, "mode": "failed"})
			raw := r.handleDownloadRetry(ctx, payload)
			var env struct {
				OK   bool `json:"ok"`
				Data struct {
					DownloadID string `json:"download_id"`
				} `json:"data"`
			}
			if err := json.Unmarshal(raw, &env); err == nil && env.OK && env.Data.DownloadID != "" {
				started = append(started, env.Data.DownloadID)
			} else {
				deferred = append(deferred, s.SessionID)
			}
		}
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsYouTube() {
			if yResp, yerr := r.daemonClient.ListYouTubeJobs(ctx, &pbv1.ListYouTubeJobsRequest{Limit: 100}); yerr == nil && yResp != nil {
				for _, job := range yResp.GetJobs() {
					if job == nil {
						continue
					}
					st := youtubeJobStateString(job.GetState())
					if st == "error" || st == "canceled" || st == "interrupted" || st == "partial" {
						if rResp, rerr := r.daemonClient.RetryYouTubeJob(ctx, job.GetJobId()); rerr == nil && rResp.GetJobId() != "" {
							started = append(started, "youtube:"+rResp.GetJobId())
						}
					}
				}
			}
		}
		return EncodeOK(map[string]any{"started": started, "deferred": deferred})
	default:
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported bulk action."))
	}
}

func (r *Router) effectiveOfflineDir() string {
	if r.settingsStore != nil {
		return r.settingsStore.Get().EffectiveOfflineDir(r.paths.OfflineDir)
	}
	return r.paths.OfflineDir
}

func (r *Router) aggregateBPS() int64 {
	if r.telemetry == nil {
		return 0
	}
	return r.telemetry.AggregateDownloadBPS()
}

// canOfferDebridWarm reports whether the per-download warm action is available.
// The decision lives in Go; QML only renders actions.cache_on_debrid.
func (r *Router) canOfferDebridWarm(mapping library.DebridContentMap) bool {
	if r == nil || r.settingsStore == nil || r.debridWarm == nil {
		return false
	}
	if mapping.ProviderID == "" || !containsProviderID(r.cloudCapableProviderIDs(), mapping.ProviderID) {
		return false
	}
	switch mapping.State {
	case library.DebridContentMapped, library.DebridContentPending,
		library.DebridContentFailed, library.DebridContentStale:
	default:
		return false
	}
	return r.settingsStore.Get().Debrid.Enabled
}

// cloudMappingItems is kept as a narrow wrapper over resolveCloudTracks for callers/tests.
func (r *Router) cloudMappingItems(ctx context.Context, job library.DebridCloudJob) []map[string]any {
	items, _, _ := r.resolveCloudTracks(ctx, job)
	if items == nil {
		return []map[string]any{}
	}
	return items
}
