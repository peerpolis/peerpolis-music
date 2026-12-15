package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type parentDownloadSessionCtxKey struct{}

func withParentDownloadSession(ctx context.Context, sessionID string) context.Context {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, parentDownloadSessionCtxKey{}, sessionID)
}

func parentDownloadSessionFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(parentDownloadSessionCtxKey{}).(string)
	return strings.TrimSpace(v)
}

func youtubeCapabilitiesUnsupportedMessage(daemonClient *daemon.Client) string {
	if daemonClient == nil {
		return "Daemon is not connected."
	}
	caps := daemonClient.Capabilities()
	return daemon.FeatureMessageForVersion(daemon.FeatureYouTube, caps.DaemonVersion)
}

func youtubeJobStateString(s pbv1.YouTubeJobState) string {
	raw := strings.ToLower(strings.TrimSpace(s.String()))
	raw = strings.TrimPrefix(raw, "youtube_job_state_")
	if raw == "" || raw == "unspecified" {
		return "unknown"
	}
	return raw
}

func youtubeCapabilityMap(resp *pbv1.ProbeYouTubeResponse) map[string]any {
	if resp == nil {
		return map[string]any{
			"supported": false,
			"enabled":   false,
			"state":     "unavailable",
		}
	}
	state := resolvers.YouTubeCapabilityStateString(resp.GetState())
	return map[string]any{
		"supported":             true,
		"enabled":               resp.GetEnabled(),
		"state":                 state,
		"yt_dlp_version":        resp.GetYtDlpVersion(),
		"yt_dlp_source":         resp.GetYtDlpSource(),
		"ffmpeg_available":      resp.GetFfmpegAvailable(),
		"ffmpeg_version":        resp.GetFfmpegVersion(),
		"min_supported_version": resp.GetMinSupportedVersion(),
		"upgrade_recommended":   resp.GetUpgradeRecommended(),
		"message":               resolvers.SanitizeYouTubeErrorText(resp.GetMessage()),
	}
}

func youtubeJobMap(j *pbv1.YouTubeJob) map[string]any {
	if j == nil {
		return map[string]any{}
	}
	return map[string]any{
		"job_id":          j.GetJobId(),
		"download_id":     "youtube:" + j.GetJobId(),
		"target_kind":     j.GetTargetKind(),
		"target_id":       j.GetTargetId(),
		"format_pref":     j.GetFormatPref(),
		"pin_kind":        j.GetPinKind(),
		"state":           youtubeJobStateString(j.GetState()),
		"phase":           j.GetPhase(),
		"total_bytes":     j.GetTotalBytes(),
		"bytes_done":      j.GetBytesDone(),
		"file_count":      j.GetFileCount(),
		"completed_count": j.GetCompletedCount(),
		"failed_count":    j.GetFailedCount(),
		"seed_state":      j.GetSeedState(),
		"error_code":      j.GetErrorCode(),
		"error_text":      resolvers.SanitizeYouTubeErrorText(j.GetErrorText()),
		"created_at_ms":   j.GetCreatedAtMs(),
		"updated_at_ms":   j.GetUpdatedAtMs(),
		"finished_at_ms":  j.GetFinishedAtMs(),
	}
}

func youtubeConfigMap(cfg *pbv1.YouTubeConfig, cfgPath string, warnings []string) map[string]any {
	if cfg == nil {
		cfg = &pbv1.YouTubeConfig{}
	}
	return map[string]any{
		"enabled":                      cfg.GetEnabled(),
		"binary_path":                  cfg.GetBinaryPath(),
		"ffmpeg_path":                  cfg.GetFfmpegPath(),
		"allow_system_path":            cfg.GetAllowSystemPath(),
		"auto_install":                 cfg.GetAutoInstall(),
		"preferred_format":             cfg.GetPreferredFormat(),
		"allow_remux":                  cfg.GetAllowRemux(),
		"max_concurrent_jobs":          cfg.GetMaxConcurrentJobs(),
		"max_concurrent_searches":      cfg.GetMaxConcurrentSearches(),
		"search_limit":                 cfg.GetSearchLimit(),
		"search_timeout_seconds":       cfg.GetSearchTimeoutSeconds(),
		"download_timeout_seconds":     cfg.GetDownloadTimeoutSeconds(),
		"max_file_bytes":               cfg.GetMaxFileBytes(),
		"max_album_bytes":              cfg.GetMaxAlbumBytes(),
		"auto_cache_enabled":           cfg.GetAutoCacheEnabled(),
		"auto_cache_max_album_bytes":   cfg.GetAutoCacheMaxAlbumBytes(),
		"auto_cache_prompt_over_bytes": cfg.GetAutoCachePromptOverBytes(),
		"auto_cache_max_total_bytes":   cfg.GetAutoCacheMaxTotalBytes(),
		"stream_proxy_enabled":         cfg.GetStreamProxyEnabled(),
		"stream_url_ttl_seconds":       cfg.GetStreamUrlTtlSeconds(),
		"rate_limit_per_minute":        cfg.GetRateLimitPerMinute(),
		"user_agent":                   cfg.GetUserAgent(),
		"config_path":                  cfgPath,
		"warnings":                     warnings,
	}
}

func (r *Router) handleYouTubeProbe(ctx context.Context, daemonClient *daemon.Client, _ []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeOK(map[string]any{
			"supported": false,
			"enabled":   false,
			"state":     "unavailable",
			"message":   youtubeCapabilitiesUnsupportedMessage(daemonClient),
		})
	}
	resp, err := daemonClient.ProbeYouTube(ctx, &pbv1.ProbeYouTubeRequest{})
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	return EncodeOK(youtubeCapabilityMap(resp))
}

func (r *Router) handleYouTubeInstall(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(daemonClient)))
	}
	var req struct {
		Upgrade       bool `json:"upgrade,omitempty"`
		AllowUpgrade  bool `json:"allow_upgrade,omitempty"`
		IncludeFFmpeg bool `json:"include_ffmpeg,omitempty"`
	}
	if len(reqJSON) > 0 {
		if err := json.Unmarshal(reqJSON, &req); err != nil {
			return EncodeError(err)
		}
	}
	upgrade := req.Upgrade || req.AllowUpgrade
	resp, err := daemonClient.InstallYouTubeBinary(ctx, &pbv1.InstallYouTubeBinaryRequest{
		Upgrade:       upgrade,
		IncludeFfmpeg: req.IncludeFFmpeg,
	})
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	if r.sourceSessions != nil {
		r.sourceSessions.Clear()
	}
	r.invalidateSearchCache()
	source := ""
	if strings.TrimSpace(resp.GetBinaryPath()) != "" {
		source = "managed"
	}
	payload := map[string]any{
		"supported":        true,
		"state":            resolvers.YouTubeCapabilityStateString(resp.GetState()),
		"yt_dlp_version":   resp.GetYtDlpVersion(),
		"yt_dlp_source":    source,
		"binary_path":      resp.GetBinaryPath(),
		"ffmpeg_available": resp.GetFfmpegAvailable(),
		"message":          resolvers.SanitizeYouTubeErrorText(resp.GetMessage()),
	}
	_ = r.Emit("youtube.capability.updated", payload)
	return EncodeOK(payload)
}

func (r *Router) handleYouTubeConfigGet(ctx context.Context, daemonClient *daemon.Client, _ []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(daemonClient)))
	}
	resp, err := daemonClient.GetYouTubeConfig(ctx)
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	return EncodeOK(youtubeConfigMap(resp.GetConfig(), resp.GetConfigPath(), resp.GetWarnings()))
}

func (r *Router) handleYouTubeConfigSet(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(daemonClient)))
	}
	curResp, err := daemonClient.GetYouTubeConfig(ctx)
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	cfg := curResp.GetConfig()
	if cfg == nil {
		cfg = &pbv1.YouTubeConfig{}
	}
	var patch map[string]any
	if err := json.Unmarshal(reqJSON, &patch); err != nil {
		return EncodeError(err)
	}
	if nested, ok := patch["config"].(map[string]any); ok {
		for k, v := range nested {
			if _, exists := patch[k]; !exists {
				patch[k] = v
			}
		}
	}
	if v, ok := patch["enabled"].(bool); ok {
		cfg.Enabled = v
	}
	if v, ok := patch["binary_path"].(string); ok {
		cfg.BinaryPath = strings.TrimSpace(v)
	}
	if v, ok := patch["ffmpeg_path"].(string); ok {
		cfg.FfmpegPath = strings.TrimSpace(v)
	}
	if v, ok := patch["allow_system_path"].(bool); ok {
		cfg.AllowSystemPath = v
	}
	if v, ok := patch["auto_install"].(bool); ok {
		cfg.AutoInstall = v
	}
	var prevFormat string
	if cfg != nil {
		prevFormat = strings.ToLower(strings.TrimSpace(cfg.GetPreferredFormat()))
	}
	if v, ok := patch["preferred_format"].(string); ok && strings.TrimSpace(v) != "" {
		normalized := strings.ToLower(strings.TrimSpace(v))
		switch normalized {
		case "opus", "m4a", "m4a_or_opus", "bestaudio":
			cfg.PreferredFormat = normalized
		default:
			return EncodeErrorCode("invalid_argument", fmt.Errorf("unsupported YouTube preferred_format %q (use opus or m4a)", v))
		}
	}
	if v, ok := patch["allow_remux"].(bool); ok {
		cfg.AllowRemux = v
	}
	if v, ok := patch["auto_cache_enabled"].(bool); ok {
		cfg.AutoCacheEnabled = v
	}
	if v, ok := patch["auto_cache_max_album_bytes"].(float64); ok && v >= 0 {
		cfg.AutoCacheMaxAlbumBytes = uint64(v)
	}
	if v, ok := patch["rate_limit_per_minute"].(float64); ok && v >= 0 {
		cfg.RateLimitPerMinute = uint32(v)
	}
	setResp, err := daemonClient.SetYouTubeConfig(ctx, cfg)
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	if r.sourceSessions != nil {
		r.sourceSessions.Clear()
	}
	if r.trackSourceCache != nil && prevFormat != strings.ToLower(strings.TrimSpace(cfg.GetPreferredFormat())) {
		_ = r.trackSourceCache.InvalidateAll(ctx)
	}
	r.invalidateSearchCache()
	out := youtubeConfigMap(setResp.GetConfig(), curResp.GetConfigPath(), setResp.GetWarnings())
	_ = r.Emit("youtube.capability.updated", out)
	return EncodeOK(out)
}

type youtubeDownloadStartRequest struct {
	VideoID       string           `json:"video_id,omitempty"`
	AlbumID       string           `json:"album_id,omitempty"`
	TrackVideoIDs []string         `json:"track_video_ids,omitempty"`
	FormatPref    string           `json:"format_pref,omitempty"`
	PinKind       string           `json:"pin_kind,omitempty"`
	Seed          bool             `json:"seed,omitempty"`
	MaxBytes      uint64           `json:"max_bytes,omitempty"`
	Title         string           `json:"title,omitempty"`
	ArtistName    string           `json:"artist_name,omitempty"`
	AlbumTitle    string           `json:"album_title,omitempty"`
	AlbumMBID     string           `json:"album_mbid,omitempty"`
	ScopeType     string           `json:"scope_type,omitempty"`
	ScopeID       string           `json:"scope_id,omitempty"`
	TrackKey      string           `json:"track_key,omitempty"`
	MetadataHints []map[string]any `json:"metadata_hints,omitempty"`
}

func resolveYouTubeFormatPref(ctx context.Context, client *daemon.Client, explicit string) string {
	if trimmed := strings.ToLower(strings.TrimSpace(explicit)); trimmed != "" {
		return trimmed
	}
	if client != nil && client.IsConnected() && client.SupportsYouTube() {
		if resp, err := client.GetYouTubeConfig(ctx); err == nil && resp != nil && resp.GetConfig() != nil {
			if pref := strings.ToLower(strings.TrimSpace(resp.GetConfig().GetPreferredFormat())); pref != "" {
				return pref
			}
		}
	}
	return "opus"
}

func (r *Router) handleYouTubeDownloadStart(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(daemonClient)))
	}
	var req youtubeDownloadStartRequest
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	hints := make([]*pbv1.YouTubeTrackHint, 0, len(req.MetadataHints))
	for _, m := range req.MetadataHints {
		hints = append(hints, &pbv1.YouTubeTrackHint{
			VideoId:     stringValue(m["video_id"]),
			Title:       stringValue(m["title"]),
			Artist:      stringValue(m["artist"]),
			AlbumArtist: stringValue(m["album_artist"]),
			Album:       stringValue(m["album"]),
			TrackNo:     uint32(max(intValue(m["track_no"]), 0)),
			DiscNo:      uint32(max(intValue(m["disc_no"]), 0)),
		})
	}
	pinKind := library.NormalizePinKind(req.PinKind)
	resp, err := daemonClient.StartYouTubeDownload(ctx, &pbv1.StartYouTubeDownloadRequest{
		VideoId:       strings.TrimSpace(req.VideoID),
		AlbumId:       strings.TrimSpace(req.AlbumID),
		TrackVideoIds: req.TrackVideoIDs,
		FormatPref:    resolveYouTubeFormatPref(ctx, daemonClient, req.FormatPref),
		PinKind:       pinKind,
		Seed:          req.Seed,
		MaxBytes:      req.MaxBytes,
		MetadataHints: hints,
	})
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeError(err)
	}
	if r.ytMetaStore != nil && resp.GetJobId() != "" {
		targetKind := "track"
		if strings.TrimSpace(req.AlbumID) != "" || len(req.TrackVideoIDs) > 1 {
			targetKind = "album"
		}
		_ = r.ytMetaStore.Upsert(ctx, library.YouTubeJobMeta{
			JobID:           resp.GetJobId(),
			TargetKind:      targetKind,
			VideoID:         strings.TrimSpace(req.VideoID),
			AlbumID:         strings.TrimSpace(req.AlbumID),
			ParentAlbumMBID: strings.TrimSpace(req.AlbumMBID),
			PinKind:         pinKind,
			Title:           firstNonEmpty(strings.TrimSpace(req.Title), strings.TrimSpace(req.AlbumTitle)),
			ArtistName:      strings.TrimSpace(req.ArtistName),
			AlbumTitle:      strings.TrimSpace(req.AlbumTitle),
			ScopeType:       strings.TrimSpace(req.ScopeType),
			ScopeID:         strings.TrimSpace(req.ScopeID),
			TrackKey:        strings.TrimSpace(req.TrackKey),
		})
	}
	_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + resp.GetJobId(), "action": "start"})
	return EncodeOK(map[string]any{
		"job_id":       resp.GetJobId(),
		"download_id":  "youtube:" + resp.GetJobId(),
		"job":          youtubeJobMap(resp.GetJob()),
		"deduplicated": resp.GetDeduplicated(),
	})
}

func (r *Router) handleYouTubeJobs(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !daemonClient.SupportsYouTube() {
		return EncodeOK(map[string]any{"jobs": []map[string]any{}, "total": 0})
	}
	var req struct {
		State  string `json:"state,omitempty"`
		Limit  uint32 `json:"limit,omitempty"`
		Offset uint32 `json:"offset,omitempty"`
	}
	if len(reqJSON) > 0 {
		_ = json.Unmarshal(reqJSON, &req)
	}
	resp, err := daemonClient.ListYouTubeJobs(ctx, &pbv1.ListYouTubeJobsRequest{
		State: req.State, Limit: req.Limit, Offset: req.Offset,
	})
	if err != nil {
		return EncodeError(err)
	}
	out := make([]map[string]any, 0, len(resp.GetJobs()))
	for _, j := range resp.GetJobs() {
		out = append(out, youtubeJobMap(j))
	}
	return EncodeOK(map[string]any{"jobs": out, "total": resp.GetTotal()})
}

func (r *Router) handleYouTubeJob(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required"))
	}
	resp, err := daemonClient.GetYouTubeJob(ctx, strings.TrimSpace(req.JobID))
	if err != nil {
		return EncodeError(err)
	}
	files := make([]map[string]any, 0, len(resp.GetFiles()))
	for _, f := range resp.GetFiles() {
		files = append(files, map[string]any{
			"video_id":   f.GetVideoId(),
			"title":      f.GetTitle(),
			"state":      f.GetState(),
			"format":     f.GetFormat(),
			"mime_type":  f.GetMimeType(),
			"size_bytes": f.GetSizeBytes(),
			"bytes_done": f.GetBytesDone(),
			"content_id": f.GetContentId(),
			"rel_path":   f.GetRelPath(),
			"abs_path":   f.GetAbsPath(),
			"pin_id":     f.GetPinId(),
			"seed_state": f.GetSeedState(),
			"error_code": f.GetErrorCode(),
			"error_text": resolvers.SanitizeYouTubeErrorText(f.GetErrorText()),
		})
	}
	return EncodeOK(map[string]any{"job": youtubeJobMap(resp.GetJob()), "files": files})
}

func (r *Router) handleYouTubeJobCancel(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required"))
	}
	jobID := strings.TrimPrefix(strings.TrimSpace(req.JobID), "youtube:")
	resp, err := daemonClient.CancelYouTubeJob(ctx, jobID)
	if err != nil {
		return EncodeError(err)
	}
	_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + jobID, "action": "cancel"})
	return EncodeOK(map[string]any{"canceled": resp.GetCanceled(), "job_id": jobID})
}

func (r *Router) handleYouTubeJobRetry(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required"))
	}
	jobID := strings.TrimPrefix(strings.TrimSpace(req.JobID), "youtube:")
	resp, err := daemonClient.RetryYouTubeJob(ctx, jobID)
	if err != nil {
		return EncodeError(err)
	}
	_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + resp.GetJobId(), "action": "retry"})
	return EncodeOK(map[string]any{
		"job_id":      resp.GetJobId(),
		"download_id": "youtube:" + resp.GetJobId(),
		"job":         youtubeJobMap(resp.GetJob()),
	})
}

func (r *Router) handleYouTubeDownloadRemove(ctx context.Context, daemonClient *daemon.Client, reqJSON []byte) []byte {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	var req struct {
		JobID      string   `json:"job_id"`
		PinIDs     []string `json:"pin_ids,omitempty"`
		ContentIDs []string `json:"content_ids,omitempty"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required"))
	}
	jobID := strings.TrimPrefix(strings.TrimSpace(req.JobID), "youtube:")
	resp, err := r.removeYouTubeDownloadAndPins(ctx, daemonClient, jobID, req.PinIDs, req.ContentIDs)
	if err != nil {
		return EncodeError(err)
	}
	return EncodeOK(map[string]any{
		"removed_pins":  resp.GetRemovedPins(),
		"removed_files": resp.GetRemovedFiles(),
	})
}

func (r *Router) removeYouTubeDownloadAndPins(
	ctx context.Context,
	daemonClient *daemon.Client,
	jobID string,
	pinIDs, contentIDs []string,
) (*pbv1.RemoveYouTubeDownloadResponse, error) {
	if daemonClient == nil || !daemonClient.IsConnected() {
		return nil, daemon.ErrNotConnected
	}
	// Collect pin IDs / content IDs from the job if available so mirror + offline_pins clean up cleanly.
	var jobFiles []*pbv1.YouTubeJobFile
	if jr, err := daemonClient.GetYouTubeJob(ctx, jobID); err == nil && jr != nil {
		jobFiles = jr.GetFiles()
	}
	resp, err := daemonClient.RemoveYouTubeDownload(ctx, &pbv1.RemoveYouTubeDownloadRequest{
		JobId:      jobID,
		PinIds:     pinIDs,
		ContentIds: contentIDs,
	})
	if err != nil {
		return nil, err
	}
	if r.offlineStore != nil {
		for _, f := range jobFiles {
			if f == nil {
				continue
			}
			if cid := strings.TrimSpace(f.GetContentId()); cid != "" {
				if pins, perr := r.offlineStore.ListPins(ctx, "", "", ""); perr == nil {
					for _, p := range pins {
						if p.ContentID == cid || (f.GetPinId() != "" && p.DaemonPinID == f.GetPinId()) {
							_, _, _ = r.offlineStore.DeletePins(ctx, p.PinID, "", "", "")
							if r.mirrorStore != nil && cid != "" {
								_ = r.mirrorStore.DeleteItem(ctx, cid)
							}
						}
					}
				}
			}
		}
	}
	if r.ytMetaStore != nil {
		_ = r.ytMetaStore.Delete(ctx, jobID)
	}
	if r.activeDownloads != nil {
		r.activeDownloads.UnregisterByJobID(jobID)
	}
	_ = r.Emit("downloads.updated", map[string]any{"download_id": "youtube:" + jobID, "action": "remove", "state": "removed"})
	if r.availability != nil {
		r.availability.emitUpdated(nil, []string{"youtube:" + jobID}, "youtube_remove", r.availability.Revision())
	}
	return resp, nil
}

// startAndWaitYouTubeTrackPin downloads a single YouTube Music track via Core
// M20.3 and waits until its job finishes or ctx is canceled.
func startAndWaitYouTubeTrackPin(
	ctx context.Context,
	client *daemon.Client,
	metaStore *library.YouTubeMetaStore,
	spec library.OfflineTrackSpec,
	videoID, formatPref, pinKind, scopeType, scopeID, parentSessionID string,
) (*library.OfflineLibraryItem, error) {
	if client == nil || !client.IsConnected() || !client.SupportsYouTube() {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return nil, errors.New("youtube video_id is required")
	}
	pinKind = library.NormalizePinKind(pinKind)
	localDaemon := client.LocalDaemon()

	startResp, err := client.StartYouTubeDownload(ctx, &pbv1.StartYouTubeDownloadRequest{
		VideoId:    videoID,
		FormatPref: resolveYouTubeFormatPref(ctx, client, formatPref),
		PinKind:    pinKind,
		Seed:       false,
		MetadataHints: []*pbv1.YouTubeTrackHint{{
			VideoId:     videoID,
			Title:       spec.Title,
			Artist:      spec.ArtistName,
			AlbumArtist: spec.ArtistName,
			Album:       spec.AlbumTitle,
			DurationMs:  uint64(maxInt64Value(spec.DurationMS, 0)),
		}},
	})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return nil, library.ErrOfflineLibraryUnavailable
		}
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return nil, errors.New(ce.Msg)
		}
		return nil, err
	}
	jobID := strings.TrimSpace(startResp.GetJobId())
	if jobID == "" {
		return nil, errors.New("youtube download returned empty job_id")
	}
	if metaStore != nil {
		_ = metaStore.Upsert(ctx, library.YouTubeJobMeta{
			JobID:           jobID,
			TargetKind:      "track",
			VideoID:         videoID,
			PinKind:         pinKind,
			Title:           spec.Title,
			ArtistName:      spec.ArtistName,
			AlbumTitle:      spec.AlbumTitle,
			ScopeType:       scopeType,
			ScopeID:         scopeID,
			TrackKey:        library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title),
			ParentSessionID: parentSessionID,
		})
	}

	pollInterval := 250 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		jr, gerr := client.GetYouTubeJob(ctx, jobID)
		if gerr != nil {
			return nil, gerr
		}
		job := jr.GetJob()
		for _, f := range jr.GetFiles() {
			if f == nil || f.GetVideoId() != videoID {
				continue
			}
			if strings.EqualFold(f.GetState(), "imported") || (job != nil && job.GetState() == pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY && f.GetContentId() != "") {
				absPath := strings.TrimSpace(f.GetAbsPath())
				if !localDaemon {
					absPath = ""
				}
				return &library.OfflineLibraryItem{
					PinID:        strings.TrimSpace(f.GetPinId()),
					ContentID:    strings.TrimSpace(f.GetContentId()),
					AbsPath:      absPath,
					RelPath:      strings.TrimSpace(f.GetRelPath()),
					State:        "present",
					SizeBytes:    int64(f.GetSizeBytes()),
					Artist:       spec.ArtistName,
					Album:        spec.AlbumTitle,
					Title:        spec.Title,
					RemoteDaemon: !localDaemon,
				}, nil
			}
			if strings.EqualFold(f.GetState(), "error") || strings.EqualFold(f.GetState(), "canceled") {
				return nil, errors.New(resolvers.SanitizeYouTubeErrorText(firstNonEmpty(f.GetErrorText(), "YouTube track download failed")))
			}
		}
		if job != nil {
			switch job.GetState() {
			case pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_ERROR, pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_CANCELED, pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_INTERRUPTED:
				return nil, errors.New(resolvers.SanitizeYouTubeErrorText(firstNonEmpty(job.GetErrorText(), "YouTube download "+youtubeJobStateString(job.GetState()))))
			case pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY, pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_PARTIAL:
				if len(jr.GetFiles()) > 0 && jr.GetFiles()[0].GetContentId() != "" {
					f := jr.GetFiles()[0]
					absPath := strings.TrimSpace(f.GetAbsPath())
					if !localDaemon {
						absPath = ""
					}
					return &library.OfflineLibraryItem{
						PinID:        strings.TrimSpace(f.GetPinId()),
						ContentID:    strings.TrimSpace(f.GetContentId()),
						AbsPath:      absPath,
						RelPath:      strings.TrimSpace(f.GetRelPath()),
						State:        "present",
						SizeBytes:    int64(f.GetSizeBytes()),
						Artist:       spec.ArtistName,
						Album:        spec.AlbumTitle,
						Title:        spec.Title,
						RemoteDaemon: !localDaemon,
					}, nil
				}
				return nil, errors.New("YouTube download finished without an imported library item")
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func (r *Router) pinYouTubeAlbumCacheTrack(
	ctx context.Context,
	candidate resolvers.StreamCandidate,
	spec library.OfflineTrackSpec,
	scopeType, scopeID string,
) (*library.OfflineLibraryItem, error) {
	item, err := startAndWaitYouTubeTrackPin(
		ctx, r.daemonClient, r.ytMetaStore, spec, candidate.YouTubeVideoID,
		"", library.PinKindAutoCache, scopeType, scopeID, "auto:"+scopeID,
	)
	if err != nil {
		return nil, err
	}
	tk := canonicalSpecKey(spec)
	if r.isRemoteMirrorMode() && r.mirrorMgr != nil {
		// Remote-daemon mode: open loopback Range stream and materialize locally into mirror.
		openResp, oerr := r.daemonClient.OpenYouTubeStream(ctx, &pbv1.OpenYouTubeStreamRequest{
			VideoId: candidate.YouTubeVideoID,
			MetadataHint: &pbv1.YouTubeTrackHint{
				VideoId: candidate.YouTubeVideoID, Title: spec.Title, Artist: spec.ArtistName,
				AlbumArtist: spec.ArtistName, Album: spec.AlbumTitle,
			},
			TriggerAutoCache: false,
		})
		if oerr != nil {
			return nil, oerr
		}
		full := library.OfflineResolvedSource{
			Tier:               candidate.Tier,
			StreamURL:          openResp.GetStreamUrl(),
			FileName:           candidate.FileName,
			SizeBytes:          openResp.GetSizeBytes(),
			YouTubeVideoID:     candidate.YouTubeVideoID,
			ProviderKind:       "youtube_music",
			ProviderName:       "YouTube Music",
			Delivery:           "youtube_music",
			SourceLabel:        "YouTube Music",
			ContentID:          candidate.ContentID,
			ReleaseTitle:       spec.AlbumTitle,
			DebridProviderName: candidate.DebridProviderName,
		}
		return r.materializeAlbumCacheMirrorTrack(ctx, spec, full, item, scopeType, scopeID)
	}
	if r.offlineStore != nil && item != nil {
		quality := library.MergeOfflineAudioQuality(library.OfflineAudioQuality{
			Codec: item.Codec, BitrateKbps: item.BitrateKbps, SampleRateHz: item.SampleRateHz,
			BitDepth: item.BitDepth, Channels: item.Channels,
		}, library.ProbeAudioFile(item.AbsPath))
		pin, _ := r.offlineStore.UpsertPin(ctx, library.OfflinePin{
			ScopeType:          scopeType,
			ScopeID:            scopeID,
			TrackKey:           tk,
			RecordingMBID:      spec.RecordingMBID,
			Title:              firstNonEmpty(item.Title, spec.Title),
			Artist:             firstNonEmpty(item.Artist, spec.ArtistName),
			Album:              firstNonEmpty(item.Album, spec.AlbumTitle),
			LocalPath:          item.AbsPath,
			SizeBytes:          item.SizeBytes,
			Status:             library.OfflineStatusPinned,
			PinKind:            library.PinKindAutoCache,
			DaemonPinID:        item.PinID,
			ContentID:          item.ContentID,
			RelPath:            item.RelPath,
			LibraryState:       "present",
			OriginProviderKind: "youtube_music",
			OriginProviderName: "YouTube Music",
			OriginDelivery:     "youtube_music",
			OriginSourceLabel:  "YouTube Music",
			OriginReleaseTitle: firstNonEmpty(spec.AlbumTitle, spec.Title),
			Codec:              quality.Codec,
			BitrateKbps:        quality.BitrateKbps,
			SampleRateHz:       quality.SampleRateHz,
			BitDepth:           quality.BitDepth,
			Channels:           quality.Channels,
		})
		if r.availability != nil && pin.TrackKey != "" {
			if st, ok := availabilityStateForPinKind(pin.PinKind); ok {
				r.availability.emitUpdated([]localAvailabilityEntry{availabilityEntryFromPin(pin, st, availabilityReasonLibraryPin)}, nil, "youtube_auto_cache", r.availability.Revision())
			}
		}
	}
	return item, nil
}

func (r *Router) startYouTubeAlbumOfflineDownload(
	ctx context.Context,
	req OfflinePinRequest,
	plan *offlinePinPlan,
	specs []library.OfflineTrackSpec,
	libStore *library.LibraryStore,
) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(r.daemonClient)))
	}
	videoIDs := make([]string, 0, len(specs))
	hints := make([]*pbv1.YouTubeTrackHint, 0, len(specs))
	videoSpecs := make(map[string]library.OfflineTrackSpec, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		tk := canonicalSpecKey(spec)
		cand, ok := plan.YouTubeCandidates[tk]
		if !ok || strings.TrimSpace(cand.YouTubeVideoID) == "" {
			continue
		}
		vid := strings.TrimSpace(cand.YouTubeVideoID)
		if !seen[vid] {
			seen[vid] = true
			videoIDs = append(videoIDs, vid)
			videoSpecs[vid] = spec
		}
		hints = append(hints, &pbv1.YouTubeTrackHint{
			VideoId:     vid,
			Title:       spec.Title,
			Artist:      spec.ArtistName,
			AlbumArtist: spec.ArtistName,
			Album:       spec.AlbumTitle,
			DurationMs:  uint64(maxInt64Value(spec.DurationMS, 0)),
		})
	}
	if len(videoIDs) == 0 {
		return EncodeErrorCode("source_not_found", errors.New("No YouTube Music tracks available in this source."))
	}
	albumID := strings.TrimSpace(plan.Source.YouTubeAlbumID)
	singleVideoID := ""
	if albumID == "" && len(videoIDs) == 1 {
		singleVideoID = videoIDs[0]
	}
	resp, err := r.daemonClient.StartYouTubeDownload(ctx, &pbv1.StartYouTubeDownloadRequest{
		VideoId:       singleVideoID,
		AlbumId:       albumID,
		TrackVideoIds: videoIDs,
		FormatPref:    resolveYouTubeFormatPref(ctx, r.daemonClient, ""),
		PinKind:       library.PinKindDeliberate,
		Seed:          false,
		MetadataHints: hints,
	})
	if err != nil {
		if ce := resolvers.MapYouTubeGRPCError(err); ce != nil {
			return EncodeErrorCode(ce.Code, errors.New(ce.Msg))
		}
		return EncodeErrorCode("internal", err)
	}
	title, subtitle := downloadSessionTitle(ctx, libStore, library.OfflineScopeAlbum, req.ScopeID, specs)
	if title == "" {
		title = firstNonEmpty(plan.Source.ReleaseTitle, req.ScopeID)
	}
	artistName := subtitle
	if artistName == "" && len(specs) > 0 {
		artistName = specs[0].ArtistName
	}
	albumTitle := firstAlbumTitle(specs)
	if albumTitle == "" {
		albumTitle = title
	}
	if r.ytMetaStore != nil && resp.GetJobId() != "" {
		_ = r.ytMetaStore.Upsert(ctx, library.YouTubeJobMeta{
			JobID:           resp.GetJobId(),
			TargetKind:      "album",
			AlbumID:         albumID,
			ParentAlbumMBID: strings.TrimSpace(req.ScopeID),
			PinKind:         library.PinKindDeliberate,
			Title:           title,
			ArtistName:      artistName,
			AlbumTitle:      albumTitle,
			ScopeType:       library.OfflineScopeAlbum,
			ScopeID:         strings.TrimSpace(req.ScopeID),
		})
	}
	if resp.GetJobId() != "" {
		r.rememberYouTubeAlbumJobSpecs(resp.GetJobId(), videoSpecs)
	}
	scopeKey := library.OfflineScopeKey(library.OfflineScopeAlbum, req.ScopeID, "")
	if resp.GetJobId() != "" && r.activeDownloads != nil {
		openers := make(map[string]library.OfflineSourceOpener)
		if r.resolver != nil {
			for _, spec := range specs {
				tk := canonicalSpecKey(spec)
				if cand, ok := plan.YouTubeCandidates[tk]; ok && strings.TrimSpace(cand.YouTubeVideoID) != "" {
					openers[tk] = r.openerForCandidate(r.resolver, cand, spec)
				}
			}
		}
		albumKey := library.CanonicalAlbumKey(req.ScopeID, artistName, albumTitle)
		r.activeDownloads.RegisterYouTubeAlbum(ActiveAlbumDownload{
			AlbumKey: albumKey, AlbumMBID: strings.TrimSpace(req.ScopeID),
			ScopeKey: scopeKey, ScopeType: library.OfflineScopeAlbum,
			ScopeID: strings.TrimSpace(req.ScopeID), ArtistName: artistName,
			AlbumTitle: albumTitle, JobID: resp.GetJobId(),
			ProviderKind: "youtube_music", ProviderName: "YouTube Music", Delivery: "youtube_music",
		}, specs, openers)
	}
	r.telemetry.ClearOfflineDismissed(scopeKey)
	r.emitInitialYouTubeAlbumProgress(ctx, scopeKey, req.ScopeID, title, specs, plan)

	downloadID := "youtube:" + resp.GetJobId()
	_ = r.Emit("downloads.updated", map[string]any{"download_id": downloadID, "action": "start"})
	_ = r.Emit("offline.updated", map[string]any{
		"action":      "pin",
		"scope_key":   scopeKey,
		"scope_type":  library.OfflineScopeAlbum,
		"scope_id":    req.ScopeID,
		"download_id": downloadID,
		"message":     "Started YouTube Music album download.",
	})
	return EncodeOK(OfflinePinResponse{
		PinResult: library.PinResult{
			ScopeType:   library.OfflineScopeAlbum,
			ScopeID:     req.ScopeID,
			ScopeKey:    scopeKey,
			PinnedCount: len(videoIDs),
			Message:     "Downloading album via YouTube Music.",
		},
		DownloadID:      downloadID,
		Partial:         len(plan.Unmatched) > 0,
		MatchedTracks:   len(videoIDs),
		TotalTracks:     plan.Total,
		UnmatchedTracks: plan.Unmatched,
	})
}

func (r *Router) onYouTubeJobEvent(ev *pbv1.YouTubeJobEvent) {
	if r == nil || ev == nil {
		return
	}
	job := ev.GetJob()
	jobID := firstNonEmpty(ev.GetJobId(), job.GetJobId())
	if jobID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var meta library.YouTubeJobMeta
	if r.ytMetaStore != nil {
		meta, _, _ = r.ytMetaStore.Get(ctx, jobID)
	}
	pinKind := library.NormalizePinKind(firstNonEmpty(meta.PinKind, job.GetPinKind()))
	scopeType := firstNonEmpty(meta.ScopeType, func() string {
		if meta.ParentAlbumMBID != "" || job.GetTargetKind() == "album" {
			return library.OfflineScopeAlbum
		}
		return library.OfflineScopeTrack
	}())
	scopeID := firstNonEmpty(meta.ScopeID, meta.ParentAlbumMBID, job.GetTargetId())
	specMap := r.youtubeAlbumJobSpecs(jobID)

	upserts := make([]localAvailabilityEntry, 0, len(ev.GetFiles()))
	reconcileScopes := make([]string, 0, 4)
	for _, f := range ev.GetFiles() {
		if f == nil || !isYouTubeFileReadyState(f.GetState()) || strings.TrimSpace(f.GetContentId()) == "" {
			continue
		}
		spec, hasSpec := specMap[strings.TrimSpace(f.GetVideoId())]
		artist := firstNonEmpty(spec.ArtistName, meta.ArtistName)
		album := firstNonEmpty(spec.AlbumTitle, meta.AlbumTitle)
		title := firstNonEmpty(spec.Title, f.GetTitle(), meta.Title)
		recordingMBID := ""
		tk := meta.TrackKey
		if hasSpec {
			tk = canonicalSpecKey(spec)
			recordingMBID = strings.TrimSpace(spec.RecordingMBID)
		} else if tk == "" || job.GetTargetKind() == "album" {
			tk = library.CanonicalTrackKey("", artist, title)
		}
		localPath := strings.TrimSpace(f.GetAbsPath())
		if r.isRemoteMirrorMode() && r.mirrorMgr != nil && r.daemonClient != nil && r.daemonClient.IsConnected() {
			localPath = ""
			if mItem, mFound, _ := r.mirrorStore.GetItem(ctx, f.GetContentId()); mFound && mItem != nil && mItem.State == library.MirrorStatePresent && mItem.LocalPath != "" {
				localPath = mItem.LocalPath
			} else if openResp, oerr := r.daemonClient.OpenYouTubeStream(ctx, &pbv1.OpenYouTubeStreamRequest{
				VideoId:          f.GetVideoId(),
				TriggerAutoCache: false,
			}); oerr == nil && strings.TrimSpace(openResp.GetStreamUrl()) != "" {
				if matItem, _, matErr := r.mirrorMgr.Materialize(ctx, library.MirrorMaterializeRequest{
					ContentID:     f.GetContentId(),
					RelPath:       f.GetRelPath(),
					StreamURL:     openResp.GetStreamUrl(),
					ExpectedBytes: int64(f.GetSizeBytes()),
					PinKind:       pinKind,
					ScopeType:     scopeType,
					ScopeID:       scopeID,
					TrackKey:      tk,
					DaemonPinID:   f.GetPinId(),
					Artist:        artist,
					Album:         album,
					Title:         title,
					Ext:           inferAlbumCacheAudioExt(f.GetRelPath(), "."+firstNonEmpty(f.GetFormat(), "opus")),
				}); matErr == nil && matItem != nil {
					localPath = matItem.LocalPath
				}
			}
		}
		if r.offlineStore != nil {
			quality := library.MergeOfflineAudioQuality(library.OfflineAudioQuality{
				Codec: youtubeFormatCodec(f.GetFormat()),
			}, library.ProbeAudioFile(localPath))
			pin, perr := r.offlineStore.UpsertPin(ctx, library.OfflinePin{
				ScopeType:          scopeType,
				ScopeID:            scopeID,
				TrackKey:           tk,
				RecordingMBID:      recordingMBID,
				Title:              title,
				Artist:             artist,
				Album:              album,
				LocalPath:          localPath,
				SizeBytes:          int64(f.GetSizeBytes()),
				Status:             library.OfflineStatusPinned,
				PinKind:            pinKind,
				DaemonPinID:        f.GetPinId(),
				ContentID:          f.GetContentId(),
				RelPath:            f.GetRelPath(),
				LibraryState:       "present",
				OriginProviderKind: "youtube_music",
				OriginProviderName: "YouTube Music",
				OriginDelivery:     "youtube_music",
				OriginSourceLabel:  "YouTube Music",
				OriginReleaseTitle: firstNonEmpty(album, title),
				Codec:              quality.Codec,
				BitrateKbps:        quality.BitrateKbps,
				SampleRateHz:       quality.SampleRateHz,
				BitDepth:           quality.BitDepth,
				Channels:           quality.Channels,
			})
			if perr == nil {
				if affected, _ := r.offlineStore.ReconcilePinnedMatchingRows(ctx, pin); len(affected) > 0 {
					reconcileScopes = append(reconcileScopes, affected...)
				}
				if st, ok := availabilityStateForPinKind(pin.PinKind); ok {
					upserts = append(upserts, availabilityEntryFromPin(pin, st, availabilityReasonLibraryPin))
				}
			}
		}
	}

	if len(upserts) > 0 {
		if r.availability != nil {
			r.availability.emitUpdated(upserts, nil, "youtube_sync", r.availability.Revision())
		}
		if scopeKey := library.OfflineScopeKey(scopeType, scopeID, ""); scopeKey != "" {
			reconcileScopes = append(reconcileScopes, scopeKey)
		}
		r.reconcileRetainedOfflineScopes(ctx, reconcileScopes...)
	}
	if scopeType == library.OfflineScopeAlbum && strings.TrimSpace(scopeID) != "" {
		r.updateYouTubeAlbumOfflineProgress(job, ev.GetFiles(), meta, scopeID, specMap)
		if r.activeDownloads != nil {
			scopeKey := library.OfflineScopeKey(library.OfflineScopeAlbum, scopeID, "")
			for _, f := range ev.GetFiles() {
				if f == nil {
					continue
				}
				tk := ""
				if spec, ok := specMap[strings.TrimSpace(f.GetVideoId())]; ok {
					tk = canonicalSpecKey(spec)
				} else if strings.TrimSpace(f.GetTitle()) != "" {
					tk = library.CanonicalTrackKey("", meta.ArtistName, firstNonEmpty(f.GetTitle(), meta.Title))
				}
				if tk == "" {
					continue
				}
				st := "pending"
				if isYouTubeFileReadyState(f.GetState()) {
					st = "pinned"
				} else if f.GetBytesDone() > 0 || strings.EqualFold(f.GetState(), "downloading") {
					st = "downloading"
				}
				r.activeDownloads.UpdateTrackState(scopeKey, tk, st, nil, int64(f.GetBytesDone()), int64(f.GetSizeBytes()))
			}
		}
	}
	if isYouTubeTerminalJobState(job.GetState()) {
		if r.activeDownloads != nil {
			if scopeType == library.OfflineScopeAlbum && strings.TrimSpace(scopeID) != "" {
				r.activeDownloads.UnregisterScope(library.OfflineScopeKey(library.OfflineScopeAlbum, scopeID, ""))
			}
			r.activeDownloads.UnregisterByJobID(jobID)
		}
		r.forgetYouTubeAlbumJobSpecs(jobID)
	}
	if meta.ParentSessionID == "" {
		_ = r.Emit("downloads.updated", map[string]any{
			"download_id": "youtube:" + jobID,
			"state":       youtubeJobStateString(job.GetState()),
			"action":      "progress",
		})
	}
}

func youtubeFormatCodec(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "opus", "webm":
		return "OPUS"
	case "m4a", "mp4", "aac":
		return "M4A"
	case "mp3":
		return "MP3"
	case "flac":
		return "FLAC"
	default:
		return strings.ToUpper(strings.TrimSpace(format))
	}
}

func isYouTubeFileReadyState(state string) bool {
	return strings.EqualFold(state, "imported") || strings.EqualFold(state, "duplicate")
}

func isYouTubeTerminalJobState(state pbv1.YouTubeJobState) bool {
	switch state {
	case pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY,
		pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_PARTIAL,
		pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_ERROR,
		pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_CANCELED:
		return true
	default:
		return false
	}
}

func (r *Router) rememberYouTubeAlbumJobSpecs(jobID string, specs map[string]library.OfflineTrackSpec) {
	if r == nil || strings.TrimSpace(jobID) == "" || len(specs) == 0 {
		return
	}
	cp := make(map[string]library.OfflineTrackSpec, len(specs))
	for k, v := range specs {
		cp[k] = v
	}
	r.ytAlbumSpecsMu.Lock()
	if r.ytAlbumSpecs == nil {
		r.ytAlbumSpecs = make(map[string]map[string]library.OfflineTrackSpec)
	}
	r.ytAlbumSpecs[jobID] = cp
	r.ytAlbumSpecsMu.Unlock()
}

func (r *Router) youtubeAlbumJobSpecs(jobID string) map[string]library.OfflineTrackSpec {
	if r == nil || strings.TrimSpace(jobID) == "" {
		return nil
	}
	r.ytAlbumSpecsMu.Lock()
	defer r.ytAlbumSpecsMu.Unlock()
	src := r.ytAlbumSpecs[jobID]
	if len(src) == 0 {
		return nil
	}
	cp := make(map[string]library.OfflineTrackSpec, len(src))
	for k, v := range src {
		cp[k] = v
	}
	return cp
}

func (r *Router) forgetYouTubeAlbumJobSpecs(jobID string) {
	if r == nil || strings.TrimSpace(jobID) == "" {
		return
	}
	r.ytAlbumSpecsMu.Lock()
	delete(r.ytAlbumSpecs, jobID)
	r.ytAlbumSpecsMu.Unlock()
}

func (r *Router) emitInitialYouTubeAlbumProgress(
	ctx context.Context,
	scopeKey, scopeID, title string,
	specs []library.OfflineTrackSpec,
	plan *offlinePinPlan,
) {
	if r == nil || r.telemetry == nil || scopeKey == "" || len(specs) == 0 {
		return
	}
	tracks := make([]library.OfflineTrackProgress, 0, len(specs))
	for _, spec := range specs {
		tk := canonicalSpecKey(spec)
		tr := library.OfflineTrackProgress{
			TrackKey:    tk,
			Title:       spec.Title,
			Percent:     -1,
			SourceTier:  resolvers.TierExternal,
			SourceLabel: "YouTube Music",
		}
		if r.offlineStore != nil {
			if pin, ok, _ := r.offlineStore.GetPin(ctx, library.OfflineScopeAlbum, scopeID, tk); ok &&
				pin.Status == library.OfflineStatusPinned &&
				strings.TrimSpace(pin.LocalPath) != "" &&
				!pinMissingFromLibrary(pin) {
				tr.Status = library.OfflineStatusPinned
				tr.Phase = "skipped_pinned"
				tr.Percent = 100
				tr.BytesDone = pin.SizeBytes
				tr.TotalBytes = pin.SizeBytes
				tracks = append(tracks, tr)
				continue
			}
		}
		if cand, ok := plan.YouTubeCandidates[tk]; ok && strings.TrimSpace(cand.YouTubeVideoID) != "" {
			tr.Status = library.OfflineStatusPending
			tr.Phase = "pending"
		} else {
			tr.Status = library.OfflineStatusError
			tr.Phase = "no_source"
			tr.ErrorCode = "no_source"
			tr.ErrorText = "No downloadable source found."
		}
		tracks = append(tracks, tr)
	}
	ev := finalizeYouTubeAlbumProgressEvent(library.OfflineProgressEvent{
		ScopeKey:    scopeKey,
		ScopeType:   library.OfflineScopeAlbum,
		ScopeID:     scopeID,
		Title:       title,
		Tracks:      tracks,
		TotalTracks: len(tracks),
		UpdatedAtMS: time.Now().UTC().UnixMilli(),
	})
	if enriched, forward := r.telemetry.OnOffline(ev); forward {
		_ = r.Emit("offline.progress", enriched)
	}
}

func (r *Router) updateYouTubeAlbumOfflineProgress(
	job *pbv1.YouTubeJob,
	files []*pbv1.YouTubeJobFile,
	meta library.YouTubeJobMeta,
	scopeID string,
	specMap map[string]library.OfflineTrackSpec,
) {
	if r == nil || r.telemetry == nil || strings.TrimSpace(scopeID) == "" {
		return
	}
	scopeKey := library.OfflineScopeKey(library.OfflineScopeAlbum, scopeID, "")
	r.telemetry.mu.Lock()
	ev, ok := r.telemetry.offlineScopes[scopeKey]
	r.telemetry.mu.Unlock()
	if !ok {
		if len(specMap) == 0 && len(files) == 0 {
			return
		}
		tracks := make([]library.OfflineTrackProgress, 0, max(len(specMap), len(files)))
		seen := make(map[string]bool, len(files))
		for _, spec := range specMap {
			tk := canonicalSpecKey(spec)
			if seen[tk] {
				continue
			}
			seen[tk] = true
			tracks = append(tracks, library.OfflineTrackProgress{
				TrackKey:    tk,
				Title:       spec.Title,
				Status:      library.OfflineStatusPending,
				Phase:       "pending",
				Percent:     -1,
				SourceTier:  resolvers.TierExternal,
				SourceLabel: "YouTube Music",
			})
		}
		for _, f := range files {
			if f == nil {
				continue
			}
			tk := library.CanonicalTrackKey("", meta.ArtistName, f.GetTitle())
			if spec, found := specMap[strings.TrimSpace(f.GetVideoId())]; found {
				tk = canonicalSpecKey(spec)
			}
			if seen[tk] {
				continue
			}
			seen[tk] = true
			tracks = append(tracks, library.OfflineTrackProgress{
				TrackKey:    tk,
				Title:       f.GetTitle(),
				Status:      library.OfflineStatusPending,
				Phase:       "pending",
				Percent:     -1,
				SourceTier:  resolvers.TierExternal,
				SourceLabel: "YouTube Music",
			})
		}
		ev = library.OfflineProgressEvent{
			ScopeKey:    scopeKey,
			ScopeType:   library.OfflineScopeAlbum,
			ScopeID:     scopeID,
			Title:       firstNonEmpty(meta.Title, meta.AlbumTitle, scopeID),
			Tracks:      tracks,
			TotalTracks: len(tracks),
		}
	}

	idxByKey := make(map[string]int, len(ev.Tracks))
	idxByTitle := make(map[string]int, len(ev.Tracks))
	for i, tr := range ev.Tracks {
		idxByKey[tr.TrackKey] = i
		if norm := strings.ToLower(strings.TrimSpace(tr.Title)); norm != "" {
			idxByTitle[norm] = i
		}
	}

	for _, f := range files {
		if f == nil {
			continue
		}
		idx := -1
		if spec, found := specMap[strings.TrimSpace(f.GetVideoId())]; found {
			if pos, ok := idxByKey[canonicalSpecKey(spec)]; ok {
				idx = pos
			}
		}
		if idx < 0 {
			if pos, ok := idxByTitle[strings.ToLower(strings.TrimSpace(f.GetTitle()))]; ok {
				idx = pos
			}
		}
		if idx < 0 {
			continue
		}
		tr := &ev.Tracks[idx]
		st := strings.ToLower(strings.TrimSpace(f.GetState()))
		switch {
		case isYouTubeFileReadyState(st):
			tr.Status = library.OfflineStatusPinned
			tr.Phase = "pinned"
			tr.Percent = 100
			sz := int64(maxInt64Value(int64(f.GetSizeBytes()), int64(f.GetBytesDone())))
			tr.BytesDone = sz
			tr.TotalBytes = sz
			tr.ErrorCode = ""
			tr.ErrorText = ""
		case st == "downloading" || st == "verifying" || st == "importing":
			tr.Status = library.OfflineStatusDownloading
			tr.Phase = st
			tr.BytesDone = int64(f.GetBytesDone())
			tr.TotalBytes = int64(f.GetSizeBytes())
			tr.Percent = library.OfflinePercent(tr.BytesDone, tr.TotalBytes)
			tr.ErrorCode = ""
			tr.ErrorText = ""
		case st == "failed":
			tr.Status = library.OfflineStatusError
			tr.Phase = "failed"
			tr.Percent = -1
			tr.ErrorCode = firstNonEmpty(strings.TrimSpace(f.GetErrorCode()), "failed")
			tr.ErrorText = resolvers.SanitizeYouTubeErrorText(firstNonEmpty(f.GetErrorText(), job.GetErrorText()))
		case st == "canceled":
			tr.Status = library.OfflineStatusError
			tr.Phase = "canceled"
			tr.Percent = -1
			tr.ErrorCode = "canceled"
			tr.ErrorText = "Canceled."
		case st == "pending":
			if tr.Status != library.OfflineStatusPinned {
				tr.Status = library.OfflineStatusPending
				tr.Phase = "pending"
				tr.Percent = -1
			}
		}
	}

	if job != nil && isYouTubeTerminalJobState(job.GetState()) {
		errMsg := resolvers.SanitizeYouTubeErrorText(job.GetErrorText())
		errCode := firstNonEmpty(strings.TrimSpace(job.GetErrorCode()), "failed")
		for i := range ev.Tracks {
			tr := &ev.Tracks[i]
			if tr.Status == library.OfflineStatusPinned || tr.Status == library.OfflineStatusError {
				continue
			}
			if job.GetState() == pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_CANCELED {
				tr.Status = library.OfflineStatusError
				tr.Phase = "canceled"
				tr.ErrorCode = "canceled"
				tr.ErrorText = "Canceled."
				tr.Percent = -1
			} else if job.GetState() == pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_ERROR {
				tr.Status = library.OfflineStatusError
				tr.Phase = "failed"
				tr.ErrorCode = errCode
				tr.ErrorText = errMsg
				tr.Percent = -1
			}
		}
		if job.GetState() == pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_ERROR && ev.ErrorText == "" {
			ev.ErrorCode = errCode
			ev.ErrorText = errMsg
		}
	}

	nowMS := time.Now().UTC().UnixMilli()
	if nowMS <= ev.UpdatedAtMS {
		nowMS = ev.UpdatedAtMS + 1
	}
	ev.UpdatedAtMS = nowMS
	ev = finalizeYouTubeAlbumProgressEvent(ev)
	if enriched, forward := r.telemetry.OnOffline(ev); forward {
		_ = r.Emit("offline.progress", enriched)
	}
}

func finalizeYouTubeAlbumProgressEvent(ev library.OfflineProgressEvent) library.OfflineProgressEvent {
	var completed, failed, canceled, pending int
	var bytesDone, totalBytes int64
	var activeTrack library.OfflineTrackProgress
	haveActive := false

	for _, tr := range ev.Tracks {
		bytesDone += tr.BytesDone
		totalBytes += tr.TotalBytes
		switch tr.Status {
		case library.OfflineStatusPinned:
			completed++
		case library.OfflineStatusError:
			if tr.Phase == "canceled" || tr.ErrorCode == "canceled" {
				canceled++
			} else {
				failed++
			}
		default:
			pending++
			if !haveActive || tr.Status == library.OfflineStatusDownloading {
				activeTrack = tr
				haveActive = true
			}
		}
	}

	total := max(ev.TotalTracks, len(ev.Tracks))
	ev.TotalTracks = total
	ev.CompletedTracks = completed
	ev.FailedTracks = failed
	ev.CanceledTracks = canceled
	ev.BytesDone = bytesDone
	ev.TotalBytes = totalBytes
	ev.ScopeState = library.OfflineScopeState(total, completed, failed, canceled, pending)
	if pending > 0 && completed < total {
		ev.Phase = "downloading"
		ev.Status = library.OfflineStatusDownloading
		if haveActive {
			ev.TrackKey = activeTrack.TrackKey
			ev.TrackPercent = activeTrack.Percent
			ev.TrackProgressText = library.OfflineTrackProgressText(activeTrack.Percent)
		}
		doneSteps := completed * 100
		if haveActive && activeTrack.Percent > 0 {
			doneSteps += activeTrack.Percent
		}
		ev.Percent = library.OfflinePercent(int64(doneSteps), int64(max(total, 1)*100))
	} else {
		ev.TrackPercent = 100
		ev.TrackProgressText = library.OfflineTrackProgressText(100)
		switch ev.ScopeState {
		case "done":
			ev.Phase = "done"
			ev.Status = library.OfflineStatusPinned
			ev.Percent = 100
			ev.ErrorCode = ""
			ev.ErrorText = ""
		case "partial":
			ev.Phase = "done"
			ev.Status = library.OfflineStatusError
			ev.Percent = library.OfflinePercent(int64(completed), int64(total))
		case "canceled":
			ev.Phase = "canceled"
			ev.Status = library.OfflineStatusError
			ev.Percent = -1
		default:
			ev.Phase = "failed"
			ev.Status = library.OfflineStatusError
			ev.Percent = -1
		}
	}
	ev.ProgressText = library.OfflineProgressText(completed, total, ev.Percent)
	return ev
}

func maxInt64Value(v, floor int64) int64 {
	if v > floor {
		return v
	}
	return floor
}

func (r *Router) verifyYouTubeDownload(ctx context.Context, jobID string) []byte {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() {
		return EncodeError(daemon.ErrNotConnected)
	}
	if !r.daemonClient.SupportsYouTube() {
		return EncodeErrorCode("unsupported", errors.New(youtubeCapabilitiesUnsupportedMessage(r.daemonClient)))
	}
	resp, err := r.daemonClient.GetYouTubeJob(ctx, jobID)
	if err != nil {
		return EncodeError(err)
	}
	missing := make([]map[string]any, 0)
	unverified := 0
	daemonChecked := false
	mirrorSet := r.mirrorContentSet(ctx)
	mirrorDir := r.effectiveMirrorDir()

	for _, f := range resp.GetFiles() {
		if f == nil || strings.TrimSpace(f.GetContentId()) == "" {
			continue
		}
		cid := strings.TrimSpace(f.GetContentId())
		if r.isRemoteMirrorMode() || mirrorSet[cid] {
			localPath := ""
			expectedSize := int64(f.GetSizeBytes())
			if r.mirrorStore != nil {
				if mItem, mFound, _ := r.mirrorStore.GetItem(ctx, cid); mFound && mItem != nil {
					localPath = mItem.LocalPath
					if mItem.SizeBytes > 0 {
						expectedSize = mItem.SizeBytes
					}
				}
			}
			if localPath == "" || (mirrorDir != "" && !library.PathWithinDir(mirrorDir, localPath)) {
				missing = append(missing, map[string]any{"video_id": f.GetVideoId(), "title": f.GetTitle(), "reason": "missing_in_mirror"})
				continue
			}
			_, diskState := verifyMirrorFileOnDisk(ctx, localPath, cid, expectedSize)
			if diskState != library.MirrorStatePresent {
				missing = append(missing, map[string]any{"video_id": f.GetVideoId(), "title": f.GetTitle(), "reason": "mirror_" + diskState})
			}
			continue
		}
		if !r.daemonClient.SupportsLibrary() {
			unverified++
			continue
		}
		daemonChecked = true
		lResp, lErr := r.daemonClient.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: cid})
		if lErr != nil {
			unverified++
			continue
		}
		if lResp == nil || !lResp.GetFound() {
			missing = append(missing, map[string]any{"video_id": f.GetVideoId(), "title": f.GetTitle(), "reason": "missing_in_library"})
		}
	}
	state := "verified"
	if len(missing) > 0 {
		state = "missing"
	} else if unverified > 0 {
		state = "unverified"
	}
	return EncodeOK(map[string]any{
		"download_id":        "youtube:" + jobID,
		"verification_state": state,
		"missing_count":      len(missing),
		"missing":            missing,
		"checked_at":         nowUnix(),
		"daemon_checked":     daemonChecked,
	})
}

// youtubeDownloadRows projects Core M20.3 YouTube Music download jobs into the
// transfers.list multi-source row shape, enriching titles/artists/scope from
// client youtube_job_meta and suppressing child per-track jobs created under a
// mixed DownloadSession.
func (r *Router) youtubeDownloadRows(ctx context.Context) []map[string]any {
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsYouTube() {
		return nil
	}
	resp, err := r.daemonClient.ListYouTubeJobs(ctx, &pbv1.ListYouTubeJobsRequest{Limit: 100})
	if err != nil {
		return nil
	}
	metaMap := map[string]library.YouTubeJobMeta{}
	if r.ytMetaStore != nil {
		if m, merr := r.ytMetaStore.MapAll(ctx); merr == nil {
			metaMap = m
		}
	}
	out := make([]map[string]any, 0, len(resp.GetJobs()))
	for _, job := range resp.GetJobs() {
		if job == nil || strings.TrimSpace(job.GetJobId()) == "" {
			continue
		}
		meta := metaMap[job.GetJobId()]
		if strings.TrimSpace(meta.ParentSessionID) != "" {
			// Child single-track job tracked inside a unified DownloadSession or AlbumCacheJob.
			continue
		}
		state := youtubeJobStateString(job.GetState())
		progress := 0.0
		if job.GetTotalBytes() > 0 {
			progress = float64(job.GetBytesDone()) / float64(job.GetTotalBytes())
		} else if job.GetFileCount() > 0 {
			progress = float64(job.GetCompletedCount()) / float64(job.GetFileCount())
		}
		title := firstNonEmpty(meta.Title, meta.AlbumTitle, job.GetTargetId())
		if title == "" {
			title = "YouTube Music Download"
		}
		subtitle := firstNonEmpty(meta.ArtistName, job.GetFormatPref())
		scopeType := firstNonEmpty(meta.ScopeType, func() string {
			if job.GetTargetKind() == "album" {
				return library.OfflineScopeAlbum
			}
			return library.OfflineScopeTrack
		}())
		scopeID := firstNonEmpty(meta.ScopeID, meta.ParentAlbumMBID, job.GetTargetId())
		actions := map[string]any{
			"cancel": state == "queued" || state == "running",
			"retry":  state == "error" || state == "canceled" || state == "interrupted" || state == "partial",
			"remove": state != "queued" && state != "running",
			"verify": state == "ready" || state == "partial",
		}
		ytPinKind := ""
		if job.GetCompletedCount() > 0 || state == "ready" || state == "completed" || state == "partial" {
			ytPinKind = firstNonEmpty(meta.PinKind, job.GetPinKind())
		}
		out = append(out, map[string]any{
			"download_id":          "youtube:" + job.GetJobId(),
			"scope_type":           scopeType,
			"scope_id":             scopeID,
			"scope_key":            "youtube:" + job.GetJobId(),
			"kind":                 "youtube",
			"title":                title,
			"subtitle":             subtitle,
			"album_mbid":           meta.ParentAlbumMBID,
			"artist_name":          meta.ArtistName,
			"state":                state,
			"source_kind":          "youtube_music",
			"source_label":         "YouTube Music",
			"source_tier":          4,
			"source_provider_name": "YouTube Music",
			"target_kind":          job.GetTargetKind(),
			"target_id":            job.GetTargetId(),
			"total_tracks":         job.GetFileCount(),
			"completed_tracks":     job.GetCompletedCount(),
			"failed_tracks":        job.GetFailedCount(),
			"bytes_done":           job.GetBytesDone(),
			"bytes_total":          job.GetTotalBytes(),
			"progress_percent":     progress * 100,
			"seed_state":           job.GetSeedState(),
			"pin_kind":             ytPinKind,
			"error_code":           job.GetErrorCode(),
			"error_text":           resolvers.SanitizeYouTubeErrorText(job.GetErrorText()),
			"items":                []map[string]any{},
			"created_at":           job.GetCreatedAtMs() / 1000,
			"updated_at":           job.GetUpdatedAtMs() / 1000,
			"finished_at":          job.GetFinishedAtMs() / 1000,
			"actions":              actions,
		})
	}
	return out
}
