package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M28 archive.org proxy commands. All archive provider work happens in Core
// M20/M20.1; this layer only validates UI input, forwards typed RPCs and maps
// responses into stable JSON for QML. No archive network or job engine exists
// in the client.

type archiveSearchRequest struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

type archiveItemRequest struct {
	Identifier string `json:"identifier"`
}

type archivePlanRequest struct {
	Identifier string   `json:"identifier"`
	FileNames  []string `json:"file_names,omitempty"`
	Formats    []string `json:"formats,omitempty"`
	Quality    string   `json:"quality,omitempty"`
}

type archiveOpenRequest struct {
	Identifier string `json:"identifier"`
	FileName   string `json:"file_name"`
	Transport  string `json:"transport,omitempty"`
	Seed       bool   `json:"seed,omitempty"`
}

type archiveDownloadRequest struct {
	Identifier string   `json:"identifier"`
	FileNames  []string `json:"file_names,omitempty"`
	Formats    []string `json:"formats,omitempty"`
	Quality    string   `json:"quality,omitempty"`
	Transport  string   `json:"transport,omitempty"`
	PinKind    string   `json:"pin_kind,omitempty"`
	Seed       bool     `json:"seed,omitempty"`
	MaxBytes   uint64   `json:"max_bytes,omitempty"`
}

type archiveJobsRequest struct {
	State  string `json:"state,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type archiveJobRequest struct {
	JobID string `json:"job_id"`
}

type archiveConfigSetRequest struct {
	Config *pbv1.ArchiveConfig `json:"config"`
}

func (r *Router) archiveCapability(daemonClient *daemon.Client) (bool, string) {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return false, "Connect to peerpolisd to use Internet Archive."
	}
	if !daemonClient.SupportsArchive() {
		caps := daemonClient.Capabilities()
		return false, daemon.FeatureMessageForVersion(daemon.FeatureArchive, caps.DaemonVersion)
	}
	return true, ""
}

func (r *Router) handleArchiveStatus(_ context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	_ = reqJSON
	supported, message := r.archiveCapability(daemonClient)
	out := map[string]any{"supported": supported, "message": message, "config": nil}
	if supported {
		cfg, err := daemonClient.GetArchiveConfig(context.Background())
		if err != nil {
			return EncodeError(err)
		}
		out["config"] = archiveConfigMap(cfg.GetConfig())
		out["config_path"] = cfg.GetConfigPath()
	}
	return EncodeOK(out)
}

func (r *Router) handleArchiveSearch(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveSearchRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	if strings.TrimSpace(req.Query) == "" {
		return EncodeErrorCode("invalid_argument", errString("archive.search: query is required"))
	}
	if req.Limit <= 0 || req.Limit > 100 {
		req.Limit = 20
	}
	resp, err := daemonClient.SearchArchive(ctx, &pbv1.SearchArchiveRequest{
		Query: req.Query, Cursor: req.Cursor, Limit: uint32(req.Limit),
	})
	if err != nil {
		return EncodeError(err)
	}
	items := make([]map[string]any, 0, len(resp.GetItems()))
	for _, it := range resp.GetItems() {
		items = append(items, archiveSearchItemMap(it))
	}
	return EncodeOK(map[string]any{
		"items": items, "next_cursor": resp.GetNextCursor(), "total": resp.GetTotal(), "warning": resp.GetWarning(),
	})
}

func (r *Router) handleArchiveItem(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveItemRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.GetArchiveItem(ctx, strings.TrimSpace(req.Identifier))
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{
		"item": archiveItemMap(resp.GetItem()), "files": archiveFilesMap(resp.GetFiles()),
	})
}

func (r *Router) handleArchivePlan(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archivePlanRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.PlanArchiveItem(ctx, &pbv1.PlanArchiveItemRequest{
		Identifier: strings.TrimSpace(req.Identifier), FileNames: req.FileNames,
		Formats: req.Formats, Quality: req.Quality,
	})
	if err != nil {
		return EncodeError(err)
	}
	options := make([]map[string]any, 0, len(resp.GetOptions()))
	for _, o := range resp.GetOptions() {
		options = append(options, archiveTransportMap(o))
	}
	return EncodeOK(map[string]any{"options": options, "recommended": archiveTransportMap(resp.GetRecommended())})
}

func (r *Router) handleArchiveOpenStream(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveOpenRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.OpenArchiveStream(ctx, &pbv1.OpenArchiveStreamRequest{
		Identifier: strings.TrimSpace(req.Identifier), FileName: req.FileName,
		Transport: archiveTransportFromString(req.Transport), Seed: req.Seed,
	})
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{
		"stream_url": resp.GetStreamUrl(), "transfer_id": resp.GetTransferId(), "job_id": resp.GetJobId(),
		"transport": strings.ToLower(resp.GetTransport().String()), "size_bytes": resp.GetSizeBytes(),
		"mime_type": resp.GetMimeType(), "file_name": resp.GetFileName(), "seedable": resp.GetSeedable(),
	})
}

func (r *Router) handleArchiveDownload(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveDownloadRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.StartArchiveDownload(ctx, &pbv1.StartArchiveDownloadRequest{
		Identifier: strings.TrimSpace(req.Identifier), FileNames: req.FileNames, Formats: req.Formats,
		Quality: req.Quality, Transport: archiveTransportFromString(req.Transport), PinKind: req.PinKind,
		Seed: req.Seed, MaxBytes: req.MaxBytes,
	})
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"job_id": resp.GetJobId(), "job": archiveJobMap(resp.GetJob())})
}

func (r *Router) handleArchiveJobs(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveJobsRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.ListArchiveJobs(ctx, &pbv1.ListArchiveJobsRequest{
		State: req.State, Limit: uint32(req.Limit), Offset: uint32(req.Offset),
	})
	if err != nil {
		return EncodeError(err)
	}
	jobs := make([]map[string]any, 0, len(resp.GetJobs()))
	for _, j := range resp.GetJobs() {
		jobs = append(jobs, archiveJobMap(j))
	}
	return EncodeOK(map[string]any{"jobs": jobs, "total": resp.GetTotal()})
}

func (r *Router) handleArchiveJob(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveJobRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.GetArchiveJob(ctx, strings.TrimSpace(req.JobID))
	if err != nil {
		return EncodeError(err)
	}
	files := make([]map[string]any, 0, len(resp.GetFiles()))
	for _, f := range resp.GetFiles() {
		files = append(files, archiveJobFileMap(f))
	}
	return EncodeOK(map[string]any{"job": archiveJobMap(resp.GetJob()), "files": files})
}

func (r *Router) handleArchiveCancel(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveJobRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.CancelArchiveJob(ctx, strings.TrimSpace(req.JobID))
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"canceled": resp.GetCanceled()})
}

func (r *Router) handleArchiveRetry(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveJobRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.RetryArchiveJob(ctx, strings.TrimSpace(req.JobID))
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"job_id": resp.GetJobId(), "job": archiveJobMap(resp.GetJob())})
}

func (r *Router) handleArchiveRemove(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req struct {
		JobID      string   `json:"job_id,omitempty"`
		Identifier string   `json:"identifier,omitempty"`
		PinIDs     []string `json:"pin_ids,omitempty"`
		ContentIDs []string `json:"content_ids,omitempty"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	resp, err := daemonClient.RemoveArchiveDownload(ctx, &pbv1.RemoveArchiveDownloadRequest{
		JobId: req.JobID, Identifier: req.Identifier, PinIds: req.PinIDs, ContentIds: req.ContentIDs,
	})
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"removed_pins": resp.GetRemovedPins(), "removed_files": resp.GetRemovedFiles()})
}

func (r *Router) handleArchiveGetConfig(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	_ = reqJSON
	cfg, err := daemonClient.GetArchiveConfig(ctx)
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"config": archiveConfigMap(cfg.GetConfig()), "config_path": cfg.GetConfigPath()})
}

func (r *Router) handleArchiveSetConfig(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	var req archiveConfigSetRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	if req.Config == nil {
		return EncodeError(errString("archive.config.set: config is required"))
	}
	resp, err := daemonClient.SetArchiveConfig(ctx, req.Config)
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{"config": archiveConfigMap(resp.GetConfig())})
}

func archiveSearchItemMap(it *pbv1.ArchiveSearchItem) map[string]any {
	if it == nil {
		return nil
	}
	return map[string]any{
		"identifier": it.GetIdentifier(), "title": it.GetTitle(), "creator": it.GetCreator(),
		"year": it.GetYear(), "mediatype": it.GetMediatype(), "collections": it.GetCollections(),
		"formats": it.GetFormats(), "item_size": it.GetItemSize(), "files_count": it.GetFilesCount(),
		"has_torrent": it.GetHasTorrent(), "restricted": it.GetRestricted(), "dark": it.GetDark(),
	}
}

func archiveItemMap(it *pbv1.ArchiveItem) map[string]any {
	if it == nil {
		return nil
	}
	return map[string]any{
		"identifier": it.GetIdentifier(), "title": it.GetTitle(), "creator": it.GetCreator(),
		"year": it.GetYear(), "mediatype": it.GetMediatype(), "collections": it.GetCollections(),
		"formats": it.GetFormats(), "item_size": it.GetItemSize(), "files_count": it.GetFilesCount(),
		"licence_url": it.GetLicenceUrl(), "rights": it.GetRights(), "public_date": it.GetPublicDate(),
		"watch_url": it.GetWatchUrl(), "restricted": it.GetRestricted(), "dark": it.GetDark(),
		"torrent": map[string]any{
			"available": it.GetTorrent().GetAvailable(), "valid": it.GetTorrent().GetValid(),
			"stale": it.GetTorrent().GetStale(), "info_hash": it.GetTorrent().GetInfoHash(),
			"trackers": it.GetTorrent().GetTrackers(), "webseeds": it.GetTorrent().GetWebseeds(),
			"file_count": it.GetTorrent().GetFileCount(), "total_bytes": it.GetTorrent().GetTotalBytes(),
		},
		"zip": map[string]any{
			"available": it.GetZip().GetAvailable(), "formats": it.GetZip().GetFormats(), "kind": it.GetZip().GetKind(),
		},
	}
}

func archiveFilesMap(files []*pbv1.ArchiveFile) []map[string]any {
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]any{
			"name": f.GetName(), "format": f.GetFormat(), "mime_type": f.GetMimeType(),
			"size_bytes": f.GetSizeBytes(), "source": f.GetSource(), "original": f.GetOriginal(),
			"private": f.GetPrivate(), "restricted": f.GetRestricted(), "md5": f.GetMd5(),
			"sha1": f.GetSha1(), "crc32": f.GetCrc32(), "title": f.GetTitle(), "artist": f.GetArtist(),
			"album": f.GetAlbum(), "album_artist": f.GetAlbumArtist(), "track_no": f.GetTrackNo(),
			"disc_no": f.GetDiscNo(), "year": f.GetYear(), "duration_ms": f.GetDurationMs(),
			"torrent_file_index": f.GetTorrentFileIndex(), "seedable": f.GetSeedable(),
			"seedability_reason": f.GetSeedabilityReason(),
		})
	}
	return out
}

func archiveTransportMap(o *pbv1.ArchiveTransportOption) map[string]any {
	if o == nil {
		return nil
	}
	return map[string]any{
		"kind": strings.ToLower(o.GetKind().String()), "label": o.GetLabel(), "formats": o.GetFormats(),
		"quality": o.GetQuality(), "selected_bytes": o.GetSelectedBytes(), "estimated_bytes": o.GetEstimatedBytes(),
		"boundary_bytes": o.GetBoundaryBytes(), "file_count": o.GetFileCount(), "seedable": o.GetSeedable(),
		"requires_public_swarm": o.GetRequiresPublicSwarm(), "recommended": o.GetRecommended(),
		"fallback": o.GetFallback(), "reason": o.GetReason(),
	}
}

func archiveJobMap(j *pbv1.ArchiveJob) map[string]any {
	if j == nil {
		return nil
	}
	return map[string]any{
		"job_id": j.GetJobId(), "identifier": j.GetIdentifier(), "transport": strings.ToLower(j.GetTransport().String()),
		"pin_kind": j.GetPinKind(), "state": strings.ToLower(j.GetState().String()), "total_bytes": j.GetTotalBytes(),
		"bytes_done": j.GetBytesDone(), "file_count": j.GetFileCount(), "completed_count": j.GetCompletedCount(),
		"failed_count": j.GetFailedCount(), "seed_state": j.GetSeedState(), "seed_bytes": j.GetSeedBytes(),
		"error_code": j.GetErrorCode(), "error_text": j.GetErrorText(), "created_at_ms": j.GetCreatedAtMs(),
		"updated_at_ms": j.GetUpdatedAtMs(), "finished_at_ms": j.GetFinishedAtMs(),
	}
}

func archiveJobFileMap(f *pbv1.ArchiveJobFile) map[string]any {
	return map[string]any{
		"file_name": f.GetFileName(), "state": f.GetState(), "format": f.GetFormat(),
		"size_bytes": f.GetSizeBytes(), "bytes_done": f.GetBytesDone(), "content_id": f.GetContentId(),
		"rel_path": f.GetRelPath(), "abs_path": f.GetAbsPath(), "pin_id": f.GetPinId(),
		"seedable": f.GetSeedable(), "seedability_reason": f.GetSeedabilityReason(),
		"seed_state": f.GetSeedState(), "error_code": f.GetErrorCode(), "error_text": f.GetErrorText(),
		"torrent_file_index": f.GetTorrentFileIndex(),
	}
}

func archiveConfigMap(c *pbv1.ArchiveConfig) map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{
		"enabled": c.GetEnabled(), "default_transport": c.GetDefaultTransport(), "http_fallback": c.GetHttpFallback(),
		"seed_torrent_default": c.GetSeedTorrentDefault(), "seed_http_matched": c.GetSeedHttpMatched(),
		"max_concurrent_jobs": c.GetMaxConcurrentJobs(), "max_concurrent_downloads": c.GetMaxConcurrentDownloads(),
		"max_file_bytes": c.GetMaxFileBytes(), "max_album_bytes": c.GetMaxAlbumBytes(),
		"auto_cache_enabled": c.GetAutoCacheEnabled(), "auto_cache_max_total_bytes": c.GetAutoCacheMaxTotalBytes(),
		"auto_cache_max_album_bytes": c.GetAutoCacheMaxAlbumBytes(), "auto_cache_prompt_over_bytes": c.GetAutoCachePromptOverBytes(),
		"cache_max_bytes": c.GetCacheMaxBytes(), "cache_ttl_seconds": c.GetCacheTtlSeconds(),
		"request_timeout_seconds": c.GetRequestTimeoutSeconds(), "user_agent": c.GetUserAgent(),
		"http_policy_mode": c.GetHttpPolicyMode(), "http_allowlist": c.GetHttpAllowlist(),
		"http_denylist": c.GetHttpDenylist(), "http_allow_private": c.GetHttpAllowPrivate(),
		"http_allow_loopback": c.GetHttpAllowLoopback(),
	}
}

func archiveTransportFromString(raw string) pbv1.ArchiveTransportKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "torrent":
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_TORRENT
	case "http_file":
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_HTTP_FILE
	case "http_zip":
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_HTTP_ZIP
	default:
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_UNSPECIFIED
	}
}

type errString string

func (e errString) Error() string { return string(e) }
