package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// debridCloudScopeMessage is the user-facing copy for each selection error code.
// scope_conflict takes the album title of the job that already owns the torrent.
func debridCloudScopeMessage(code string) string {
	switch code {
	case "scope_conflict":
		return "This torrent is already cached on Debrid for \"%s\"."
	case "scope_unresolved":
		return "This album's files could not be resolved from the source. Refresh the sources and try again."
	case "source_expired":
		return "The source selection expired. Refresh the album sources and try again."
	case "scope_required":
		return "This release holds more than one album. Choose the album's files or cache the full discography explicitly."
	case "single_file_image":
		return "This release is a single-file album image (CUE/FLAC); individual tracks are not split."
	case "no_album_in_discography":
		return "This discography does not contain this album's tracks. Pick another source or choose Full Discography."
	default:
		return "The Debrid file selection is invalid."
	}
}

// resolveDebridCloudScope turns the request's selection into the concrete torrent
// file set to cache (or a deferred provider-resolved album scope). It returns the
// files, the scope source for the response ("files", "candidates", "all",
// "session" or "provider_resolve"), the persisted scope mode, and a stable error
// code ("" on success).
//
// An unscoped request is rejected: selecting every audio file of a discography is
// never inferred. The mapping_id path resolves its scope from the client-local
// content map before reaching this helper.
func (r *Router) resolveDebridCloudScope(req DebridCloudSubmitRequest) ([]library.DebridCloudFile, string, string, string) {
	if len(req.Files) > 0 {
		if len(req.Files) > resolvers.MaxCloudScopeFiles {
			return nil, "", "", "invalid_argument"
		}
		out := make([]library.DebridCloudFile, 0, len(req.Files))
		for _, f := range req.Files {
			if f.Index < 0 {
				return nil, "", "", "invalid_argument"
			}
			out = append(out, library.DebridCloudFile{
				Index: f.Index, Path: strings.TrimSpace(f.Path), SizeBytes: f.SizeBytes,
			})
		}
		return out, "files", library.DebridCloudScopeExplicit, ""
	}
	if len(req.TrackCandidateIDs) > 0 {
		if r.candidateCache == nil {
			return nil, "", "", "scope_unresolved"
		}
		if len(req.TrackCandidateIDs) > resolvers.MaxCloudScopeFiles {
			return nil, "", "", "invalid_argument"
		}
		wantHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
		keys := make([]string, 0, len(req.TrackCandidateIDs))
		for key := range req.TrackCandidateIDs {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make([]library.DebridCloudFile, 0, len(keys))
		seen := make(map[int32]bool, len(keys))
		for _, key := range keys {
			id := strings.TrimSpace(req.TrackCandidateIDs[key])
			if id == "" {
				continue
			}
			cand, err := r.candidateCache.Get(id, key)
			if err != nil {
				// The DTO keys are advisory; a mismatch only means the cached entry
				// was stored under a different canonical key. The info hash below is
				// the authoritative check.
				cand, err = r.candidateCache.Get(id, "")
			}
			if err != nil {
				return nil, "", "", "scope_unresolved"
			}
			if cand.FileIndex == nil || *cand.FileIndex < 0 {
				return nil, "", "", "scope_unresolved"
			}
			if wantHash != "" && cand.InfoHash != "" && !strings.EqualFold(cand.InfoHash, wantHash) {
				return nil, "", "", "scope_unresolved"
			}
			idx := *cand.FileIndex
			if seen[idx] {
				continue
			}
			seen[idx] = true
			out = append(out, library.DebridCloudFile{
				Index: idx, Path: strings.TrimSpace(cand.FileName), SizeBytes: cand.SizeBytes,
			})
		}
		if len(out) == 0 {
			return nil, "", "", "scope_unresolved"
		}
		return out, "candidates", library.DebridCloudScopeExplicit, ""
	}
	if req.CacheAll {
		return nil, "all", library.DebridCloudScopeAll, ""
	}
	// UI M92: the dialog knows the live (session_id, source_id) pair even when
	// album.sources.resolve did not serialize track_candidate_ids. UI M92.1: a
	// valid live v1 torrent source whose file list was not inspected yet (or
	// failed local BEP 9) is no longer a dead end — resolve from the zero-network
	// local cache when present, otherwise defer to the provider's own file list.
	if strings.TrimSpace(req.SourceSessionID) != "" && strings.TrimSpace(req.AlbumSourceID) != "" {
		sess, err := r.sourceSessions.Get(strings.TrimSpace(req.SourceSessionID))
		if err != nil {
			if errors.Is(err, errSourceSessionExpired) {
				return nil, "", "", "source_expired"
			}
			return nil, "", "", "scope_unresolved"
		}
		src, ok := sess.SourceByID(strings.TrimSpace(req.AlbumSourceID))
		if !ok {
			return nil, "", "", "scope_unresolved"
		}
		wantHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
		if wantHash != "" && strings.TrimSpace(src.InfoHash) != "" && !strings.EqualFold(strings.TrimSpace(src.InfoHash), wantHash) {
			// Partial-merge source-id collision (e.g. a reused "src_54"): fall
			// back to the source that actually carries the requested hash.
			byHash, found := sess.SourceByHash(wantHash)
			if !found {
				return nil, "", "", "scope_unresolved"
			}
			src = byHash
		}
		if src.SingleFileImage {
			return nil, "", "", "single_file_image"
		}
		out := make([]library.DebridCloudFile, 0, len(src.TrackCandidates))
		seen := make(map[int32]bool, len(src.TrackCandidates))
		for _, cand := range src.TrackCandidates {
			if cand.FileIndex == nil || *cand.FileIndex < 0 || seen[*cand.FileIndex] {
				continue
			}
			if wantHash != "" && cand.InfoHash != "" && !strings.EqualFold(cand.InfoHash, wantHash) {
				continue
			}
			seen[*cand.FileIndex] = true
			out = append(out, library.DebridCloudFile{
				Index: *cand.FileIndex, Path: strings.TrimSpace(cand.FileName), SizeBytes: cand.SizeBytes,
			})
		}
		if len(out) > 0 {
			if len(out) > resolvers.MaxCloudScopeFiles {
				return nil, "", "", "invalid_argument"
			}
			// Deterministic order regardless of map iteration.
			sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
			return out, "session", library.DebridCloudScopeExplicit, ""
		}
		if len(wantHash) != 40 {
			return nil, "", "", "scope_unresolved"
		}
		tracks := debridCloudScopeTracks(req, sess)
		artist := strings.TrimSpace(req.ArtistName)
		album := strings.TrimSpace(req.AlbumTitle)
		if artist == "" && len(tracks) > 0 {
			artist = strings.TrimSpace(tracks[0].ArtistName)
		}
		if album == "" && len(tracks) > 0 {
			album = strings.TrimSpace(tracks[0].AlbumTitle)
		}
		// Zero-network local-cache fast path: the source's file list may already
		// be cached (memory / InspectCache / MetaInfoCache) even though this row
		// was not inspected during the album pass.
		if r.albumSources != nil {
			if files, torrentName, _, ok := r.albumSources.CachedInspectFiles(wantHash); ok && len(files) > 0 {
				resolved, rerr := resolvers.ResolveAlbumCloudFiles(files, torrentName, src.ReleaseTitle, artist, album, tracks)
				if rerr == nil && len(resolved) > 0 {
					if len(resolved) > resolvers.MaxCloudScopeFiles {
						return nil, "", "", "invalid_argument"
					}
					out := make([]library.DebridCloudFile, 0, len(resolved))
					for _, f := range resolved {
						out = append(out, library.DebridCloudFile{
							Index: f.Index, Path: strings.TrimSpace(f.Path), SizeBytes: f.SizeBytes,
						})
					}
					sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
					return out, "session", library.DebridCloudScopeExplicit, ""
				}
				if errors.Is(rerr, resolvers.ErrCloudNoAlbumInDiscography) {
					return nil, "", "", "no_album_in_discography"
				}
			}
		}
		// Deferred provider-side resolution: the scheduler matches the album
		// against the provider's own server-side file list.
		if len(tracks) == 0 {
			return nil, "", "", "scope_unresolved"
		}
		return nil, "provider_resolve", library.DebridCloudScopeMatchAlbum, ""
	}
	return nil, "", "", "scope_required"
}

// debridCloudScopeTracks returns the requested tracklist, falling back to the
// live source session's tracks when the request omitted them (UI M92.1).
func debridCloudScopeTracks(req DebridCloudSubmitRequest, sess *sourceSession) []library.DebridCloudTrack {
	out := make([]library.DebridCloudTrack, 0, len(req.Tracks)+8)
	if len(req.Tracks) > 0 {
		for _, t := range req.Tracks {
			out = append(out, library.DebridCloudTrack{
				RecordingMBID: strings.TrimSpace(t.RecordingMBID), Title: strings.TrimSpace(t.Title),
				ArtistName: strings.TrimSpace(t.ArtistName), AlbumTitle: strings.TrimSpace(t.AlbumTitle),
				TrackNumber: t.TrackNumber, DiscNumber: t.DiscNumber, DurationMS: t.DurationMS,
			})
		}
		return out
	}
	if sess != nil {
		for _, tr := range sess.Tracks {
			out = append(out, library.DebridCloudTrack{
				RecordingMBID: tr.RecordingMBID, Title: tr.Title, ArtistName: tr.ArtistName,
				AlbumTitle: tr.AlbumTitle, TrackNumber: tr.TrackNumber, DiscNumber: tr.DiscNumber,
				DurationMS: tr.DurationMS,
			})
		}
	}
	return out
}

// DebridCloudSubmitRequest is the debrid.cloud.submit payload. There is deliberately
// no magnet field: the server rebuilds it from the validated hashes.
type DebridCloudSubmitRequest struct {
	ProviderID             string                    `json:"provider_id,omitempty"`
	InfoHash               string                    `json:"info_hash"`
	InfoHashV2             string                    `json:"info_hash_v2,omitempty"`
	AlbumMBID              string                    `json:"album_mbid,omitempty"`
	AlbumTitle             string                    `json:"album_title,omitempty"`
	ArtistName             string                    `json:"artist_name,omitempty"`
	Tracks                 []DebridCloudTrackRequest `json:"tracks,omitempty"`
	AutoDownloadAfterCache bool                      `json:"auto_download_after_cache,omitempty"`
	// UI M58: exactly one of Files / TrackCandidateIDs scopes the provider-side
	// selection, unless CacheAll states the explicit intent to cache every audio
	// file in the torrent. An unscoped submit is rejected, never widened.
	Files             []DebridCloudFileRequest `json:"files,omitempty"`
	TrackCandidateIDs map[string]string        `json:"track_candidate_ids,omitempty"`
	CacheAll          bool                     `json:"cache_all,omitempty"`
	// UI M92: the live album source session pins the exact matched file set
	// when Files / TrackCandidateIDs are absent. Additive: older payloads keep
	// working and the scope is never silently widened to cache_all.
	SourceSessionID string `json:"source_session_id,omitempty"`
	AlbumSourceID   string `json:"album_source_id,omitempty"`
	// MappingID selects the UI M32 per-download warm action. When present the
	// server derives provider/hash/tracklist from the client-local mapping and
	// the payload's hash/tracks are ignored.
	MappingID string `json:"mapping_id,omitempty"`
}

// DebridCloudFileRequest is one explicitly scoped torrent file. Index is the
// canonical torrent file_index; path/size are used only for display and for the
// provider-side basename+size fallback match.
type DebridCloudFileRequest struct {
	Index     int32  `json:"index"`
	Path      string `json:"path,omitempty"`
	SizeBytes uint64 `json:"size_bytes,omitempty"`
}

type DebridCloudTrackRequest struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	AlbumTitle    string `json:"album_title,omitempty"`
	TrackNumber   int    `json:"track_number,omitempty"`
	DiscNumber    int    `json:"disc_number,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

type DebridCloudListRequest struct {
	Status     []string `json:"status,omitempty"`
	ProviderID string   `json:"provider_id,omitempty"`
	Limit      int      `json:"limit,omitempty"`
	Offset     int      `json:"offset,omitempty"`
}

type DebridCloudStatusRequest struct {
	JobID      string `json:"job_id,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
	InfoHash   string `json:"info_hash,omitempty"`
	Live       bool   `json:"live,omitempty"`
}

type DebridCloudJobRequest struct {
	JobID string `json:"job_id"`
}

type DebridCloudSettingsRequest struct {
	Mode                   string `json:"mode,omitempty"`
	MaxConcurrentJobs      int    `json:"max_concurrent_jobs,omitempty"`
	PerProviderCap         int    `json:"per_provider_cap,omitempty"`
	AutoDownloadAfterCache *bool  `json:"auto_download_after_cache,omitempty"`
	// UI M32: automatic warm consent. The provider list is the explicit
	// per-provider boundary.
	CacheDownloadedTorrents *bool     `json:"cache_downloaded_torrents,omitempty"`
	CacheProviderIDs        *[]string `json:"cache_provider_ids,omitempty"`
}

func (r *Router) handleDebridCloudSubmit(ctx context.Context, reqJSON []byte) []byte {
	if r.debridCloud == nil || r.settingsStore == nil {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
	}
	var req DebridCloudSubmitRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.cloud.submit request."))
	}
	if strings.TrimSpace(req.MappingID) != "" {
		settings := r.settingsStore.Get()
		if !settings.Debrid.Enabled {
			return EncodeErrorCode("cloud_disabled", errors.New("Debrid is disabled."))
		}
		if r.debridWarm == nil {
			return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
		}
		job, created, werr := r.debridWarm.SubmitManual(ctx, req.MappingID)
		if werr == nil {
			r.syncActiveDebridCloudJob(job)
		}
		if werr != nil {
			switch {
			case errors.Is(werr, errWarmAlreadyCached):
				return EncodeErrorCode("already_cached", errors.New("This content is already cached on Debrid."))
			case errors.Is(werr, errWarmDisabled):
				return EncodeErrorCode("cloud_disabled", errors.New("Debrid is disabled."))
			case errors.Is(werr, errWarmNoProvider):
				return EncodeErrorCode("no_provider", errors.New("No Debrid provider can cache this content."))
			case errors.Is(werr, errWarmNoFileScope):
				return EncodeErrorCode("scope_required", errors.New("This download has no recorded file mapping, so it cannot be cached selectively."))
			case errors.Is(werr, errWarmQueueFull), errors.Is(werr, resolvers.ErrCloudQueueFull()):
				return EncodeErrorCode("queue_full", errors.New("The Debrid queue is full. Try again later."))
			}
			return EncodeErrorCode(debridErrorCode(werr), errors.New("Could not cache this content on Debrid."))
		}
		return r.encodeCloudSubmitOK(ctx, job, created, settings, "mapping")
	}
	if len(req.Tracks) > 100 {
		return EncodeErrorCode("invalid_argument", errors.New("Too many tracks (max 100)."))
	}
	tracks := make([]library.DebridCloudTrack, 0, len(req.Tracks))
	for _, t := range req.Tracks {
		title := strings.TrimSpace(t.Title)
		if title == "" || len(title) > 512 {
			return EncodeErrorCode("invalid_argument", errors.New("Every track needs a title (max 512 bytes)."))
		}
		tracks = append(tracks, library.DebridCloudTrack{
			RecordingMBID: strings.TrimSpace(t.RecordingMBID), Title: title,
			ArtistName: strings.TrimSpace(t.ArtistName), AlbumTitle: strings.TrimSpace(t.AlbumTitle),
			TrackNumber: t.TrackNumber, DiscNumber: t.DiscNumber, DurationMS: t.DurationMS,
		})
	}
	if len(req.InfoHashV2) > 0 && len(req.InfoHashV2) != 64 {
		return EncodeErrorCode("invalid_argument", errors.New("info_hash_v2 must be 64 hex characters."))
	}
	settings := r.settingsStore.Get()
	if !settings.Debrid.Enabled {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid is disabled."))
	}
	scope, scopeSource, scopeMode, scopeCode := r.resolveDebridCloudScope(req)
	if scopeCode != "" {
		return EncodeErrorCode(scopeCode, errors.New(debridCloudScopeMessage(scopeCode)))
	}
	if scopeMode == library.DebridCloudScopeMatchAlbum && len(tracks) == 0 && r.sourceSessions != nil {
		// UI M92.1: a deferred album scope needs the tracklist to match the
		// provider's server-side file list; copy the live session's tracks when
		// the request omitted them.
		if sess, err := r.sourceSessions.Get(strings.TrimSpace(req.SourceSessionID)); err == nil && sess != nil {
			tracks = debridCloudScopeTracks(DebridCloudSubmitRequest{}, sess)
		}
	}
	job, created, err := r.debridCloud.Submit(ctx, resolvers.CloudSubmitJobRequest{
		ProviderID: req.ProviderID, InfoHash: req.InfoHash, InfoHashV2: req.InfoHashV2,
		AlbumMBID: req.AlbumMBID, AlbumTitle: req.AlbumTitle, ArtistName: req.ArtistName,
		Tracks: tracks, AutoDownloadAfterCache: req.AutoDownloadAfterCache,
		ScopeFiles: scope, CacheAll: req.CacheAll, ScopeMode: scopeMode,
	})
	if err != nil {
		if errors.Is(err, resolvers.ErrCloudScopeRequired()) {
			return EncodeErrorCode("scope_required", errors.New(debridCloudScopeMessage("scope_required")))
		}
		if conflict, ok := resolvers.AsCloudScopeConflict(err); ok {
			return EncodeErrorCode("scope_conflict", fmt.Errorf(debridCloudScopeMessage("scope_conflict"), conflict.AlbumTitle))
		}
		return r.debridCloudErrorEnvelope(err)
	}
	r.syncActiveDebridCloudJob(job)
	return r.encodeCloudSubmitOK(ctx, job, created, settings, scopeSource)
}

func (r *Router) encodeCloudSubmitOK(ctx context.Context, job library.DebridCloudJob, created bool, settings config.Settings, scope string) []byte {
	other := make([]map[string]any, 0, 2)
	if jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{Limit: 50}); err == nil {
		for _, j := range jobs {
			if j.JobID != job.JobID && j.InfoHash == job.InfoHash {
				other = append(other, map[string]any{"provider_id": j.ProviderID, "status": j.Status})
			}
		}
	}
	return EncodeOK(map[string]any{
		"job":                 r.cloudJobDTOWithQueue(job),
		"deduplicated":        !created,
		"other_provider_jobs": other,
		"mode":                settings.Debrid.Cloud.Mode,
		"scope":               scope,
		"scope_files_count":   len(job.SelectedFiles),
	})
}

func (r *Router) handleDebridCloudList(ctx context.Context, reqJSON []byte) []byte {
	if r.debridCloud == nil {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
	}
	var req DebridCloudListRequest
	if trimmed := bytesTrim(reqJSON); len(trimmed) > 0 {
		if err := jsonUnmarshalStrict(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.cloud.list request."))
		}
	}
	for _, st := range req.Status {
		switch st {
		case library.DebridCloudQueued, library.DebridCloudDownloading, library.DebridCloudReady,
			library.DebridCloudError, library.DebridCloudCanceled:
		default:
			return EncodeErrorCode("invalid_argument", fmt.Errorf("unknown status %q", st))
		}
	}
	jobs, err := r.debridCloud.ListJobs(ctx, library.DebridCloudJobFilter{
		Statuses: req.Status, ProviderID: req.ProviderID, Limit: req.Limit, Offset: req.Offset,
	})
	if err != nil {
		return EncodeErrorCode("store_error", errors.New("Could not load Debrid jobs."))
	}
	settings := r.settingsStore.Get()
	counts := library.DebridCloudCounts{}
	if r.debridCloudStore != nil {
		if c, err := r.debridCloudStore.Counts(ctx); err == nil {
			counts = c
		}
	}
	out := make([]DebridCloudJobDTO, 0, len(jobs))
	slotsFull := r.cloudSlotsFull(ctx, settings.Debrid.Cloud)
	for _, j := range jobs {
		r.syncActiveDebridCloudJob(j)
		dto := r.cloudJobDTOWithQueue(j)
		if slotsFull && j.Status == library.DebridCloudQueued && dto.WaitReason == "" {
			dto.WaitReason = "slot"
		}
		out = append(out, dto)
	}
	return EncodeOK(map[string]any{
		"jobs": out, "counts": counts,
		"slots":            r.cloudSlotsDTO(ctx, settings.Debrid.Cloud),
		"limits":           cloudLimitsDTO(),
		"daemon_connected": r.daemonClient != nil && r.daemonClient.IsConnected(),
	})
}

func (r *Router) handleDebridCloudStatus(ctx context.Context, reqJSON []byte) []byte {
	if r.debridCloud == nil {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
	}
	var req DebridCloudStatusRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.cloud.status request."))
	}
	jobID := strings.TrimSpace(req.JobID)
	if jobID == "" && req.ProviderID != "" && req.InfoHash != "" {
		job, ok, err := r.debridCloudJobByProviderHash(ctx, req.ProviderID, req.InfoHash)
		if err != nil {
			return EncodeErrorCode("store_error", errors.New("Could not load Debrid jobs."))
		}
		if !ok {
			return EncodeErrorCode("job_not_found", errors.New("Debrid job not found."))
		}
		jobID = job.JobID
	}
	if jobID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id or provider_id+info_hash is required."))
	}
	res, err := r.debridCloud.Status(ctx, jobID, req.Live)
	if err != nil {
		return r.debridCloudErrorEnvelope(err)
	}
	r.syncActiveDebridCloudJob(res.Job)
	return EncodeOK(map[string]any{
		"job": r.cloudJobDTOWithQueue(res.Job), "provider_status": res.ProviderStatus,
		"live_checked": res.LiveChecked,
	})
}

func (r *Router) handleDebridCloudCancel(ctx context.Context, reqJSON []byte) []byte {
	if r.debridCloud == nil {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
	}
	var req DebridCloudJobRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required."))
	}
	res, err := r.debridCloud.Cancel(ctx, req.JobID)
	if err != nil {
		return r.debridCloudErrorEnvelope(err)
	}
	if r.activeDownloads != nil {
		r.activeDownloads.UnregisterScope("debrid_cloud:" + strings.TrimSpace(res.JobID))
		r.activeDownloads.UnregisterByJobID(res.JobID)
	}
	return EncodeOK(map[string]any{
		"job_id": res.JobID, "canceled": true,
		"remote_deleted": res.RemoteDeleted, "remote_delete_error": res.RemoteDeleteError,
		"closed_transfers": res.ClosedTransfers, "shared_transfers_retained": res.SharedTransfersRetained,
		"warnings": res.Warnings,
	})
}

func (r *Router) handleDebridCloudDelete(ctx context.Context, reqJSON []byte) []byte {
	if r.debridCloud == nil {
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid cloud caching is not available."))
	}
	var req DebridCloudJobRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil || strings.TrimSpace(req.JobID) == "" {
		return EncodeErrorCode("invalid_argument", errors.New("job_id is required."))
	}
	res, err := r.debridCloud.Delete(ctx, req.JobID)
	if err != nil {
		return r.debridCloudErrorEnvelope(err)
	}
	if r.activeDownloads != nil {
		r.activeDownloads.UnregisterScope("debrid_cloud:" + strings.TrimSpace(res.JobID))
		r.activeDownloads.UnregisterByJobID(res.JobID)
	}
	return EncodeOK(map[string]any{
		"job_id": res.JobID, "deleted": true,
		"remote_deleted": res.RemoteDeleted, "remote_delete_error": res.RemoteDeleteError,
	})
}

func (r *Router) handleDebridCloudSettingsGet(reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "debrid.cloud.settings"); err != nil {
		return EncodeError(err)
	}
	if r.settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	settings := r.settingsStore.Get()
	return EncodeOK(r.cloudSettingsDTO(settings))
}

func (r *Router) handleDebridCloudSettingsSet(reqJSON []byte) []byte {
	if r.settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req DebridCloudSettingsRequest
	if err := jsonUnmarshalStrict(bytesTrim(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid debrid.cloud.settings.set request."))
	}
	if strings.TrimSpace(req.Mode) != "" {
		mode := strings.ToLower(strings.TrimSpace(req.Mode))
		if mode != config.DebridCloudModeManual && mode != config.DebridCloudModeAuto {
			return EncodeErrorCode("invalid_argument", errors.New("mode must be manual or auto."))
		}
	}
	var warmIDs []string
	if req.CacheProviderIDs != nil {
		warmIDs = config.NormalizeCloudProviderIDs(*req.CacheProviderIDs)
		capable := r.cloudCapableProviderIDs()
		for _, id := range warmIDs {
			if !containsProviderID(capable, id) {
				return EncodeErrorCode("invalid_argument", errors.New("One of the selected providers cannot cache on Debrid."))
			}
		}
	}
	updated, err := r.settingsStore.Mutate(func(next *config.Settings) error {
		cloud := next.Debrid.Cloud
		if strings.TrimSpace(req.Mode) != "" {
			cloud.Mode = config.NormalizedCloudMode(req.Mode)
		}
		if req.MaxConcurrentJobs > 0 {
			cloud.MaxConcurrentJobs = req.MaxConcurrentJobs
		}
		if req.PerProviderCap > 0 {
			cloud.PerProviderCap = req.PerProviderCap
		}
		if req.AutoDownloadAfterCache != nil {
			cloud.AutoDownloadAfterCache = *req.AutoDownloadAfterCache
		}
		if req.CacheDownloadedTorrents != nil {
			cloud.CacheDownloadedTorrents = *req.CacheDownloadedTorrents
		}
		if req.CacheProviderIDs != nil {
			cloud.CacheProviderIDs = append([]string(nil), warmIDs...)
		}
		next.Debrid.Cloud = config.NormalizeCloud(cloud)
		return nil
	})
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if r.debridCloud != nil {
		r.debridCloud.Kick()
	}
	_ = r.Emit("debrid.cloud.updated", map[string]any{"event": "settings"})
	return EncodeOK(r.cloudSettingsDTO(updated))
}

func (r *Router) cloudSettingsDTO(s config.Settings) map[string]any {
	cloud := config.NormalizeCloud(s.Debrid.Cloud)
	capable := make([]string, 0, len(s.Debrid.Providers))
	for _, p := range s.Debrid.Providers {
		if provider := providerByID(r.resolversProviders(), p.ID); provider != nil {
			if _, ok := resolvers.DebridCloudProviderFor(provider); ok {
				capable = append(capable, p.ID)
			}
		}
	}
	candidates := make([]map[string]any, 0, len(s.Debrid.Providers))
	for _, p := range s.Debrid.Providers {
		isCapable := containsProviderID(capable, p.ID)
		reason := ""
		if !p.Enabled {
			reason = "This provider is disabled."
		} else if !isCapable {
			reason = "This provider does not support server-side caching."
		}
		candidates = append(candidates, map[string]any{
			"provider_id": p.ID, "name": p.Name, "enabled": p.Enabled,
			"capable": isCapable, "reason": reason,
		})
	}
	return map[string]any{
		"debrid_enabled": s.Debrid.Enabled, "mode": cloud.Mode,
		"max_concurrent_jobs": cloud.MaxConcurrentJobs, "per_provider_cap": cloud.PerProviderCap,
		"auto_download_after_cache": cloud.AutoDownloadAfterCache,
		"cache_downloaded_torrents": cloud.CacheDownloadedTorrents,
		"cache_provider_ids":        cloud.CacheProviderIDs,
		"cache_candidates":          candidates,
		"limits": map[string]any{
			"max_concurrent_min": config.DebridCloudMaxConcurrentMin, "max_concurrent_max": config.DebridCloudMaxConcurrentMax,
			"per_provider_cap_min": config.DebridCloudPerProviderMin, "per_provider_cap_max": config.DebridCloudPerProviderMax,
		},
		"cloud_capable_providers": capable, "supported": true, "message": "",
	}
}

func cloudLimitsDTO() map[string]any {
	return map[string]any{
		"max_concurrent_min": config.DebridCloudMaxConcurrentMin, "max_concurrent_max": config.DebridCloudMaxConcurrentMax,
		"per_provider_cap_min": config.DebridCloudPerProviderMin, "per_provider_cap_max": config.DebridCloudPerProviderMax,
	}
}

func (r *Router) cloudSlotsDTO(ctx context.Context, cloud config.DebridCloudSettings) map[string]any {
	slots := map[string]any{"global_used": 0, "global_max": cloud.MaxConcurrentJobs, "providers": []any{}}
	if r.debridCloudStore == nil {
		return slots
	}
	counts, err := r.debridCloudStore.CountsByProvider(ctx)
	if err != nil {
		return slots
	}
	usedGlobal := 0
	providers := make([]any, 0, len(counts))
	for id, c := range counts {
		usedGlobal += c.Downloading
		providers = append(providers, map[string]any{
			"provider_id": id, "used": c.Downloading, "max": cloud.PerProviderCap,
		})
	}
	slots["global_used"] = usedGlobal
	slots["providers"] = providers
	return slots
}

func (r *Router) cloudSlotsFull(ctx context.Context, cloud config.DebridCloudSettings) bool {
	if r.debridCloudStore == nil {
		return false
	}
	counts, err := r.debridCloudStore.Counts(ctx)
	if err != nil {
		return false
	}
	return counts.Downloading >= cloud.MaxConcurrentJobs
}

func (r *Router) cloudJobDTOWithQueue(job library.DebridCloudJob) DebridCloudJobDTO {
	return r.cloudJobDTO(job)
}

func (r *Router) cloudJobDTO(job library.DebridCloudJob) DebridCloudJobDTO {
	dto := DebridCloudJobDTO{
		JobID: job.JobID, ProviderID: job.ProviderID, Origin: job.Origin,
		MappingID: job.MappingID, AlbumMBID: job.AlbumMBID,
		AlbumTitle: job.AlbumTitle, ArtistName: job.ArtistName, InfoHash: job.InfoHash,
		Status: job.Status, WaitReason: job.WaitReason, HandoffState: job.HandoffState,
		ProgressPercent: job.ProgressPercent, Seeders: job.Seeders, SpeedBps: job.SpeedBps,
		FileCount: job.FileCount, TotalTracks: len(job.Tracklist),
		AutoDownloadAfterCache: job.AutoDownloadAfterCache, ErrorCode: job.ErrorCode,
		ErrorText: sanitizeJobError(job.ErrorText), CreatedAt: job.CreatedAt,
		UpdatedAt: job.UpdatedAt, ReadyAt: job.ReadyAt,
		TransferIDs: append([]string{}, job.OpenTransferIDs...),
	}
	if r.settingsStore != nil {
		for _, p := range r.settingsStore.Get().Debrid.Providers {
			if p.ID == job.ProviderID {
				dto.ProviderName = p.Name
				break
			}
		}
	}
	entries := make([]resolvers.DebridFileEntry, 0, len(job.SelectedFiles))
	for _, f := range job.SelectedFiles {
		entries = append(entries, resolvers.DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes})
	}
	matched := resolvers.MatchDebridJobTracks(job, entries)
	dto.MatchedTracks = len(matched)
	matchedTitles := make(map[string]bool, len(matched))
	for _, m := range matched {
		matchedTitles[strings.ToLower(strings.TrimSpace(m.Track.Title))] = true
	}
	for _, t := range job.Tracklist {
		if !matchedTitles[strings.ToLower(strings.TrimSpace(t.Title))] {
			if len(dto.UnmatchedTrackTitles) >= 20 {
				break
			}
			dto.UnmatchedTrackTitles = append(dto.UnmatchedTrackTitles, t.Title)
		}
	}
	return dto
}

// sanitizeJobError strips control characters and caps length. It never carries a
// provider body, URL, header, magnet, or filesystem path.
func sanitizeJobError(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > 240 {
		out = string(runes[:240])
	}
	return out
}

func (r *Router) debridCloudErrorEnvelope(err error) []byte {
	switch {
	case err == nil:
		return EncodeErrorCode("internal", errors.New("Debrid cloud request failed."))
	case errors.Is(err, resolvers.ErrDebridCloudPending):
		return EncodeErrorCode("debrid_caching", errors.New("Caching on Debrid is in progress."))
	case errors.Is(err, resolvers.ErrDebridFileUnavailable):
		return EncodeErrorCode("debrid_file_unavailable", errors.New("This track was not part of the cached file selection."))
	case errors.Is(err, resolvers.ErrDebridCloudFileUnmapped):
		return EncodeErrorCode("cloud_file_unmapped", errors.New("The provider files do not match this torrent."))
	case errors.Is(err, resolvers.ErrDebridCloudSizeUnknown):
		return EncodeErrorCode("cloud_size_unknown", errors.New("The provider link has no verifiable size."))
	case errors.Is(err, resolvers.ErrDebridAuth):
		return EncodeErrorCode("provider_auth", errors.New("The provider rejected the stored credentials."))
	case errors.Is(err, resolvers.ErrDebridRateLimited):
		return EncodeErrorCode("provider_rate_limited", errors.New("The provider rate limited the request."))
	case errors.Is(err, resolvers.ErrDebridUnavailable):
		return EncodeErrorCode("provider_unavailable", errors.New("The provider is unavailable."))
	case errors.Is(err, resolvers.ErrDebridCloudUnsupported), errors.Is(err, resolvers.ErrDebridCloudNotFound):
		return EncodeErrorCode("cloud_unsupported", errors.New("Cloud caching is not available for this provider."))
	case errors.Is(err, resolvers.ErrCloudDisabled()):
		return EncodeErrorCode("cloud_disabled", errors.New("Debrid is disabled."))
	case errors.Is(err, resolvers.ErrCloudNoProvider()):
		return EncodeErrorCode("provider_not_found", errors.New("No cloud-capable Debrid provider is available."))
	case errors.Is(err, resolvers.ErrCloudQueueFull()):
		return EncodeErrorCode("queue_full", errors.New("The cloud cache queue is full."))
	case errors.Is(err, resolvers.ErrCloudJobActive()):
		return EncodeErrorCode("job_active", errors.New("Cancel the job before deleting it."))
	case errors.Is(err, resolvers.ErrCloudTransferActive()):
		return EncodeErrorCode("transfer_active", errors.New("A playback or download is using this cached torrent."))
	case errors.Is(err, resolvers.ErrCloudStatusRateLimited()):
		return EncodeErrorCode("rate_limited", errors.New("Wait a few seconds before checking again."))
	case errors.Is(err, resolvers.ErrCloudInvalidState()):
		return EncodeErrorCode("invalid_state", errors.New("The job is in the wrong state."))
	case errors.Is(err, resolvers.ErrCloudNoAlbumInDiscography):
		return EncodeErrorCode("no_album_in_discography", errors.New(debridCloudScopeMessage("no_album_in_discography")))
	case errors.Is(err, resolvers.ErrCloudNoAudioFiles):
		return EncodeErrorCode("no_audio_files", errors.New("The torrent contains no supported audio files."))
	case errors.Is(err, library.ErrDebridCloudJobNotFound):
		return EncodeErrorCode("job_not_found", errors.New("Debrid job not found."))
	case errors.Is(err, daemon.ErrNotConnected):
		return EncodeErrorCode("not_connected", daemon.ErrNotConnected)
	default:
		return EncodeErrorCode("internal", errors.New("Debrid cloud request failed."))
	}
}

func (r *Router) debridCloudJobByProviderHash(ctx context.Context, providerID, infoHash string) (library.DebridCloudJob, bool, error) {
	if r.debridCloudStore == nil {
		return library.DebridCloudJob{}, false, nil
	}
	return r.debridCloudStore.FindByProviderHash(ctx, providerID, infoHash)
}

// inspectForCloud adapts InspectExternalTorrent to the scheduler seam.
func inspectForCloud(ctx context.Context, client *daemon.Client, req resolvers.CloudInspectRequest) (resolvers.CloudInspectResult, error) {
	if client == nil || !client.IsConnected() {
		return resolvers.CloudInspectResult{}, daemon.ErrNotConnected
	}
	if !client.SupportsExternalStreams() {
		return resolvers.CloudInspectResult{}, daemon.ErrExternalStreamsUnsupported
	}
	timeout := req.TimeoutMS
	if timeout == 0 {
		timeout = 20000
	}
	resp, err := client.InspectExternalTorrent(ctx, &pbv1.InspectExternalTorrentRequest{
		MagnetUri: req.MagnetURI, InfoHash: req.InfoHash, TimeoutMs: timeout, AudioOnly: true,
	})
	if err != nil {
		return resolvers.CloudInspectResult{}, err
	}
	files := make([]resolvers.DebridFileEntry, 0, len(resp.GetFiles()))
	for _, f := range resp.GetFiles() {
		if f == nil {
			continue
		}
		files = append(files, resolvers.DebridFileEntry{
			Index: f.GetFileIndex(), Path: f.GetPath(), SizeBytes: f.GetSizeBytes(),
		})
	}
	return resolvers.CloudInspectResult{
		InfoHash: resp.GetInfoHash(), Name: resp.GetTorrentName(),
		Trackers: append([]string{}, resp.GetTrackers()...), Files: files,
	}, nil
}

// isTerminalTransfer reports whether a transfer state is final.
func isTerminalTransfer(state pbv1.TransferState) bool {
	switch state {
	case pbv1.TransferState_TRANSFER_STATE_COMPLETED,
		pbv1.TransferState_TRANSFER_STATE_ERROR,
		pbv1.TransferState_TRANSFER_STATE_CANCELED:
		return true
	}
	return false
}

// maybeAutoCache submits a job when auto mode is on and playback hit an uncached source.
// It is a method (not inline) so tests can exercise it without a daemon.
func (r *Router) maybeAutoCache(ctx context.Context, candidate resolvers.StreamCandidate, track metadata.TrackMeta) (string, bool) {
	if r.debridCloud == nil || r.settingsStore == nil {
		return "", false
	}
	settings := r.settingsStore.Get()
	if !settings.Debrid.Enabled || settings.Debrid.Cloud.Mode != config.DebridCloudModeAuto {
		return "", false
	}
	scope, ok := candidateCloudScope(candidate)
	if !ok {
		// Without a resolved file there is nothing honest to scope the cache to;
		// auto mode stays opportunistic and simply does not queue a job.
		return "", false
	}
	job, created, err := r.debridCloud.Submit(ctx, resolvers.CloudSubmitJobRequest{
		ProviderID: candidate.DebridProviderID, InfoHash: candidate.InfoHash,
		InfoHashV2: candidate.InfoHashV2Hex,
		AlbumMBID:  track.AlbumMBID, AlbumTitle: track.AlbumTitle, ArtistName: track.ArtistName,
		ScopeFiles: scope,
		Tracks: []library.DebridCloudTrack{{
			RecordingMBID: track.RecordingMBID, Title: track.Title, ArtistName: track.ArtistName,
			AlbumTitle: track.AlbumTitle, TrackNumber: track.TrackNumber,
			DiscNumber: track.DiscNumber, DurationMS: track.DurationMS,
		}},
		AutoDownloadAfterCache: true,
		// UI M92.1: background auto-caching stays gated by the global
		// auto_download_after_cache setting; only explicit user submits bypass it.
		Origin: library.DebridCloudOriginPlaybackAuto,
	})
	if err != nil {
		return "", false
	}
	_ = created
	return job.JobID, true
}

// candidateCloudScope derives the files a cache job may select from a resolved
// candidate: the discography album's selective file set when present, plus the
// single opened file. Path/size travel only for the single-file case; the scope
// filter matches by file_index first.
func candidateCloudScope(candidate resolvers.StreamCandidate) ([]library.DebridCloudFile, bool) {
	out := make([]library.DebridCloudFile, 0, len(candidate.AllowedFileIndices)+1)
	seen := make(map[int32]bool, len(candidate.AllowedFileIndices)+1)
	add := func(index int32, path string, size uint64) {
		if index < 0 || seen[index] {
			return
		}
		seen[index] = true
		out = append(out, library.DebridCloudFile{Index: index, Path: path, SizeBytes: size})
	}
	if candidate.FileIndex != nil {
		add(*candidate.FileIndex, strings.TrimSpace(candidate.FileName), candidate.SizeBytes)
	}
	for _, index := range candidate.AllowedFileIndices {
		add(index, "", 0)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// noCacheOrPending maps an open error to the auto/manual no-cache codes.
func (r *Router) noCacheOrPending(ctx context.Context, candidate resolvers.StreamCandidate, track metadata.TrackMeta, err error) []byte {
	switch {
	case errors.Is(err, resolvers.ErrDebridCloudPending):
		return EncodeErrorCode("debrid_caching", errors.New("Caching on Debrid is in progress."))
	case errors.Is(err, resolvers.ErrDebridFileUnavailable):
		return EncodeErrorCode("debrid_file_unavailable", errors.New("This track was not part of the cached file selection."))
	case errors.Is(err, resolvers.ErrDebridNoCache):
		if id, ok := r.maybeAutoCache(ctx, candidate, track); ok {
			return EncodeErrorCode("debrid_caching", fmt.Errorf("Queued on Debrid as job %s.", id))
		}
		return EncodeErrorCode("debrid_not_cached", errors.New("This source is not cached on Debrid yet."))
	}
	return nil
}

// cloudCapableProviderIDs lists enabled providers that can cache server-side, in
// registry priority order.
func (r *Router) cloudCapableProviderIDs() []string {
	providers := r.resolversProviders()
	out := make([]string, 0, len(providers))
	for _, p := range providers {
		if _, ok := resolvers.DebridCloudProviderFor(p); ok {
			out = append(out, p.ID())
		}
	}
	return out
}

func containsProviderID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
