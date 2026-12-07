package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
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
	if req.Tab == "" {
		req.Tab = "active"
	}
	sessions, counts, err := r.downloadsStore.List(ctx, library.DownloadSessionFilter{
		Tab: req.Tab, Kind: req.Kind, Query: req.Query, Sort: req.Sort,
		Limit: req.Limit, Offset: req.Offset,
	})
	if err != nil {
		return EncodeErrorCode("store_error", errors.New("Could not load downloads."))
	}
	pinByTrack := map[string]library.OfflinePin{}
	if pins, perr := r.offlineStore.ListPins(ctx, "", "", ""); perr == nil {
		for _, p := range pins {
			pinByTrack[p.TrackKey] = p
		}
	}
	rows := make([]map[string]any, 0, len(sessions)+8)
	seenScopes := map[string]bool{}
	seenTransfers := map[string]bool{}
	for i := range sessions {
		s := &sessions[i]
		seenScopes[s.ScopeKey] = true
		items, _ := r.downloadsStore.ListItems(ctx, s.SessionID, 0, 20)
		rows = append(rows, r.downloadRow(ctx, s, items, false, pinByTrack))
		if s.State == "active" || s.State == "paused" {
			for _, id := range s.TransferIDs {
				seenTransfers[id] = true
			}
		}
	}
	if req.Tab == "active" || req.Tab == "" {
		if r.telemetry != nil {
			for _, ev := range r.telemetry.OfflineScopes() {
				if seenScopes[ev.ScopeKey] || ev.ScopeState == "done" || ev.ScopeState == "canceled" || ev.ScopeState == "error" {
					continue
				}
				seenScopes[ev.ScopeKey] = true
				rows = append(rows, map[string]any{
					"download_id": "live:" + ev.ScopeKey, "scope_type": ev.ScopeType,
					"scope_id": ev.ScopeID, "scope_key": ev.ScopeKey, "kind": "download",
					"title": ev.Title, "state": ev.ScopeState, "total_tracks": ev.TotalTracks,
					"completed_tracks": ev.CompletedTracks, "failed_tracks": ev.FailedTracks,
					"progress": ev, "live_percent": ev.Percent,
					"actions": map[string]any{"cancel": true, "pause": ev.ScopeType != "track", "resume": ev.ScopeState == "paused"},
					"items":   []map[string]any{},
				})
			}
		}
		for _, row := range r.cloudDownloadRows(ctx, seenScopes, seenTransfers) {
			rows = append(rows, row)
		}
		for _, row := range r.archiveDownloadRows(ctx) {
			rows = append(rows, row)
		}
		for _, row := range r.autoCacheRows(ctx) {
			rows = append(rows, row)
		}
		for _, row := range r.standaloneTransferRows(seenTransfers) {
			rows = append(rows, row)
		}
	}
	if req.Tab == "completed" || req.Tab == "failed" {
		legacy, _ := r.legacyDownloadRows(ctx, req.Tab, req.Kind, req.Query)
		rows = append(rows, legacy...)
	}
	stats, _ := r.offlineStore.Stats(ctx)
	dir := r.effectiveOfflineDir()
	free, total, ok := library.DiskSpace(dir)
	storage := map[string]any{
		"offline_dir": dir, "used_bytes": stats.TotalBytes, "free_bytes": free,
		"total_bytes": total, "space_supported": ok, "pins_outside_dir": 0,
	}
	if outside, bytesOut, err := r.offlineStore.StatsForDir(ctx, dir); err == nil {
		storage["pins_outside_dir"] = outside
		storage["pins_outside_bytes"] = bytesOut
	}
	return EncodeOK(map[string]any{
		"rows": rows, "counts": counts, "storage": storage,
		"bandwidth":               map[string]any{"download_bps": r.aggregateBPS(), "speed_text": ""},
		"missing_check_truncated": false,
	})
}

func (r *Router) downloadRow(ctx context.Context, s *library.DownloadSession, items []library.DownloadSessionTrack, legacy bool, pins map[string]library.OfflinePin) map[string]any {
	itemsOut := make([]map[string]any, 0, len(items))
	rowKind := ""
	rowCanonical := ""
	rowState := ""
	for _, tr := range items {
		pinKind, canonical, libState, relPath := "", "", "", ""
		if p, ok := pins[tr.TrackKey]; ok {
			pinKind = p.PinKind
			if p.ContentID != "" {
				canonical = tr.LocalPath
				libState = p.LibraryState
				relPath = p.RelPath
			}
		}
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
			"library_rel_path": relPath,
		})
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
		"debrid_map_id": debridMapID, "debrid_map_state": debridMapState,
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
		state := strings.ToLower(job.GetState().String())
		progress := 0.0
		if job.GetTotalBytes() > 0 {
			progress = float64(job.GetBytesDone()) / float64(job.GetTotalBytes())
		}
		actions := map[string]any{
			"cancel": state != "completed" && state != "failed" && state != "canceled" && state != "interrupted",
			"retry":  state == "failed" || state == "canceled" || state == "interrupted" || state == "partial",
			"remove": state != "queued" && state != "resolving" && state != "fetching",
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
			"actions": actions,
		})
	}
	return out
}

func (r *Router) cloudDownloadRows(ctx context.Context, seenScopes, seenTransfers map[string]bool) []map[string]any {
	if r.debridCloud == nil {
		return nil
	}
	jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: 100})
	if err != nil {
		return nil
	}
	out := make([]map[string]any, 0)
	for _, job := range jobs {
		if job.Status != library.DebridCloudQueued && job.Status != library.DebridCloudDownloading && job.Status != library.DebridCloudReady {
			continue
		}
		if job.HandoffScopeKey != "" && seenScopes[job.HandoffScopeKey] {
			continue
		}
		for _, id := range job.OpenTransferIDs {
			seenTransfers[id] = true
		}
		items := r.cloudMappingItems(ctx, job)
		out = append(out, map[string]any{
			"download_id": "cloud:" + job.JobID, "scope_key": "cloud:" + job.JobID,
			"kind": "cloud_cache", "title": job.AlbumTitle, "subtitle": job.ProviderID,
			"state": job.Status, "progress_percent": job.ProgressPercent,
			"bytes_total": 0, "source_provider_name": job.ProviderID,
			"cloud_job_id": job.JobID, "wait_reason": job.WaitReason,
			"error_code": job.ErrorCode, "error_text": job.ErrorText,
			"debrid_map_id": job.MappingID, "debrid_map_state": "",
			"actions": map[string]any{"cancel": job.Status != library.DebridCloudReady, "remove": job.Status == library.DebridCloudReady || job.Status == library.DebridCloudError, "open_album": job.AlbumMBID != ""},
			"items":   items,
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
			"kind": "auto_cache", "title": job.AlbumKey, "state": job.State,
			"progress_percent": library.OfflinePercent(job.BytesDone, job.BytesTotal),
			"actions":          map[string]any{"cancel": true}, "items": []map[string]any{},
		})
	}
	return out
}

func (r *Router) standaloneTransferRows(seenTransfers map[string]bool) []map[string]any {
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
		out = append(out, map[string]any{
			"download_id": "transfer:" + row.TransferID, "scope_key": "transfer:" + row.TransferID,
			"kind": "transfer", "title": row.Title, "state": row.State,
			"progress_percent": row.ProgressPercent, "transfer_id": row.TransferID,
			"source_kind": row.SourceKind, "actions": map[string]any{"cancel": true},
			"items": []map[string]any{},
		})
	}
	return out
}

func (r *Router) legacyDownloadRows(ctx context.Context, tab, kind, query string) ([]map[string]any, error) {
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
		if kind != "" && kind != st {
			continue
		}
		pins, _ := r.offlineStore.ListPins(ctx, st, sid, "")
		completed := 0
		for _, p := range pins {
			if p.Status == library.OfflineStatusPinned {
				completed++
			}
		}
		state := "completed"
		if completed == 0 {
			state = "failed"
		}
		if tab == "completed" && state != "completed" {
			continue
		}
		if tab == "failed" && state == "completed" {
			continue
		}
		title, artist := legacyTitle(pins, sid)
		if q := strings.ToLower(strings.TrimSpace(query)); q != "" && !strings.Contains(strings.ToLower(title+" "+artist), q) {
			continue
		}
		items := make([]map[string]any, 0, len(pins))
		rowKind := ""
		rowCanonical := ""
		rowState := ""
		for _, p := range pins {
			if rowKind == "" && p.PinKind != "" {
				rowKind = p.PinKind
			}
			if rowCanonical == "" && p.ContentID != "" {
				rowCanonical = p.LocalPath
				rowState = p.LibraryState
			}
			items = append(items, map[string]any{
				"track_key": p.TrackKey, "title": p.Title, "artist_name": p.Artist,
				"state": p.Status, "percent": 100, "local_path": p.LocalPath,
				"bytes_done": p.SizeBytes, "bytes_total": p.SizeBytes,
				"verification_state": "unverified",
				"pin_kind":           p.PinKind, "canonical_path": p.LocalPath,
				"library_state": p.LibraryState, "library_rel_path": p.RelPath,
			})
		}
		out = append(out, map[string]any{
			"download_id": "legacy:" + key, "scope_key": key, "scope_type": st,
			"scope_id": sid, "kind": st, "title": title, "subtitle": artist,
			"state": state, "legacy": true, "total_tracks": len(pins),
			"completed_tracks": completed, "bytes_total": legacyBytes(pins),
			"pin_kind": rowKind, "canonical_path": rowCanonical, "library_state": rowState,
			"actions": map[string]any{"verify": true, "remove": true, "retry": false},
			"items":   items,
		})
	}
	return out, nil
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
	items, total, legacy, err := r.downloadItemsFor(ctx, req.DownloadID, req.Offset, req.Limit, req.State)
	if err != nil {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	return EncodeOK(map[string]any{"download_id": req.DownloadID, "items": items, "total": total, "legacy": legacy})
}

func (r *Router) downloadItemsFor(ctx context.Context, id string, offset, limit int, state string) ([]map[string]any, int, bool, error) {
	if strings.HasPrefix(id, "legacy:") {
		key := strings.TrimPrefix(id, "legacy:")
		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			return nil, 0, true, errors.New("bad legacy id")
		}
		pins, err := r.offlineStore.ListPins(ctx, parts[0], parts[1], "")
		if err != nil {
			return nil, 0, true, err
		}
		out := make([]map[string]any, 0, len(pins))
		for _, p := range pins {
			if state != "" && p.Status != state {
				continue
			}
			out = append(out, map[string]any{
				"track_key": p.TrackKey, "title": p.Title, "artist_name": p.Artist,
				"state": p.Status, "percent": 100, "local_path": p.LocalPath,
				"bytes_done": p.SizeBytes, "bytes_total": p.SizeBytes,
			})
		}
		return paginateMaps(out, offset, limit), len(out), true, nil
	}
	tracks, err := r.downloadsStore.ListItems(ctx, id, offset, limit)
	if err != nil {
		return nil, 0, false, err
	}
	all, _ := r.downloadsStore.ListItems(ctx, id, 0, 10000)
	out := make([]map[string]any, 0, len(tracks))
	for _, tr := range tracks {
		if state != "" && tr.State != state {
			continue
		}
		out = append(out, map[string]any{
			"track_key": tr.TrackKey, "title": tr.Title, "artist_name": tr.ArtistName,
			"state": tr.State, "percent": tr.Percent, "bytes_done": tr.BytesDone,
			"bytes_total": tr.BytesTotal, "error_code": tr.ErrorCode, "error_text": tr.ErrorText,
			"local_path": tr.LocalPath, "verification_state": tr.VerificationState,
			"source_tier": tr.SourceTier, "source_label": tr.SourceLabel,
		})
	}
	return out, len(all), false, nil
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
	counts, _ := r.downloadsStore.Counts(ctx)
	cloud := len(r.cloudDownloadRows(ctx, map[string]bool{}, map[string]bool{}))
	auto := len(r.autoCacheRows(ctx))
	transfers := len(r.standaloneTransferRows(map[string]bool{}))
	counts.CloudCache, counts.AutoCache, counts.Transfers = cloud, auto, transfers
	stats, _ := r.offlineStore.Stats(ctx)
	dir := r.effectiveOfflineDir()
	free, total, ok := library.DiskSpace(dir)
	return EncodeOK(map[string]any{
		"counts": counts,
		"storage": map[string]any{
			"offline_dir": dir, "used_bytes": stats.TotalBytes, "free_bytes": free,
			"total_bytes": total, "space_supported": ok,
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
	for i := range tracks {
		tr := &tracks[i]
		// Milestone 27: canonical daemon items are verified through the daemon,
		// not by checking the legacy offline directory.
		if p, ok := pinByTrack[tr.TrackKey]; ok && p.ContentID != "" {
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
	sess, ok, _ := r.downloadsStore.Get(ctx, req.DownloadID)
	if !ok {
		return EncodeErrorCode("not_found", errors.New("Download not found."))
	}
	if sess.State == "active" || sess.State == "paused" {
		return EncodeErrorCode("busy", errors.New("A download is already running."))
	}
	tracks, _ := r.downloadsStore.ListItems(ctx, sess.SessionID, 0, 10000)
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
	go func() {
		res, err := r.offlineMgr.PinItemsWithOptions(runCtx, sess.ScopeType, sess.ScopeID, newPlan.Items, library.OfflinePinOptions{
			ExpectedTotalTracks: sess.TotalTracks, CompletedBaseline: pinned,
		})
		if err != nil {
			_ = r.downloadsStore.SetState(context.Background(), newSess.SessionID, "failed", "internal", "Retry failed.", nowUnix())
			return
		}
		r.finalizeDownloadSession(context.Background(), newSess, newPlan, res)
	}()
	return EncodeOK(map[string]any{
		"started": true, "download_id": newSess.SessionID, "mode": mode,
		"deferred": false, "remaining": remaining,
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
	if req.Action != "skip" {
		return EncodeErrorCode("invalid_argument", errors.New("Unsupported action."))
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

// cloudMappingItems projects mapping file rows as a real track list for Debrid
// downloads (the UI M36 dependency).
func (r *Router) cloudMappingItems(ctx context.Context, job library.DebridCloudJob) []map[string]any {
	out := make([]map[string]any, 0, 4)
	if r.debridContentStore == nil || job.MappingID == "" {
		return out
	}
	mapping, ok, err := r.debridContentStore.Get(ctx, job.MappingID)
	if err != nil || !ok {
		return out
	}
	for _, f := range mapping.Files {
		state := "pending"
		if f.FileIndex >= 0 && (mapping.State == library.DebridContentCached || job.Status == library.DebridCloudReady) {
			state = "pinned"
		}
		out = append(out, map[string]any{
			"track_key": f.TrackKey, "title": f.Title, "artist_name": f.ArtistName,
			"state": state, "percent": func() int {
				if state == "pinned" {
					return 100
				}
				return -1
			}(),
			"file_index": f.FileIndex, "size_bytes": f.SizeBytes,
		})
	}
	return out
}
