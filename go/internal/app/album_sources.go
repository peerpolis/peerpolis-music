package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// AlbumSourcesResolveRequest is the album.sources.resolve payload.
type AlbumSourcesResolveRequest struct {
	AlbumMBID           string               `json:"album_mbid,omitempty"`
	AlbumTitle          string               `json:"album_title,omitempty"`
	ArtistName          string               `json:"artist_name,omitempty"`
	ArtistMBID          string               `json:"artist_mbid,omitempty"`
	ClientToken         string               `json:"client_token,omitempty"`
	AlbumTrackCount     int                  `json:"album_track_count,omitempty"`
	Tracks              []metadata.TrackMeta `json:"tracks"`
	IncludeExternal     *bool                `json:"include_external,omitempty"`
	ForceRefresh        bool                 `json:"force_refresh,omitempty"`
	IncludeCandidateIDs bool                 `json:"include_candidate_ids,omitempty"`
}

type AlbumSourcesCancelRequest struct {
	AlbumMBID   string `json:"album_mbid,omitempty"`
	AlbumTitle  string `json:"album_title,omitempty"`
	ArtistName  string `json:"artist_name,omitempty"`
	ClientToken string `json:"client_token,omitempty"`
}

type AlbumSourcesQueryBudget struct {
	ProviderQueriesUsed  int `json:"provider_queries_used"`
	ProviderQueriesLimit int `json:"provider_queries_limit"`
	InspectCallsUsed     int `json:"inspect_calls_used"`
	InspectCallsLimit    int `json:"inspect_calls_limit"`
}

type AlbumSourceCoverage struct {
	MatchedTracks int  `json:"matched_tracks"`
	TotalTracks   int  `json:"total_tracks"`
	Percent       int  `json:"percent"`
	Complete      bool `json:"complete"`
	Provisional   bool `json:"provisional,omitempty"`
}

type AlbumSourceDTO struct {
	SourceID               string                     `json:"source_id"`
	SourceKey              string                     `json:"source_key,omitempty"`
	InspectState           string                     `json:"inspect_state,omitempty"`
	Rank                   int                        `json:"rank"`
	ReleaseTitle           string                     `json:"release_title"`
	Tier                   int                        `json:"tier"`
	AvailabilityTier       string                     `json:"availability_tier,omitempty"`
	Visibility             string                     `json:"visibility,omitempty"`
	GroupID                string                     `json:"group_id,omitempty"`
	GroupName              string                     `json:"group_name,omitempty"`
	ProviderID             string                     `json:"provider_id,omitempty"`
	ProviderKind           string                     `json:"provider_kind,omitempty"`
	ProviderName           string                     `json:"provider_name,omitempty"`
	InfoHash               string                     `json:"info_hash,omitempty"`
	InfoHashV2             string                     `json:"info_hash_v2,omitempty"`
	ArchiveIdentifier      string                     `json:"archive_identifier,omitempty"`
	YouTubeAlbumID         string                     `json:"youtube_album_id,omitempty"`
	YouTubeVideoID         string                     `json:"youtube_video_id,omitempty"`
	YouTubeTrackCount      int                        `json:"youtube_track_count,omitempty"`
	IsDiscography          bool                       `json:"is_discography,omitempty"`
	AudioFileCount         int                        `json:"audio_file_count,omitempty"`
	MatchedFolder          string                     `json:"matched_folder,omitempty"`
	Delivery               string                     `json:"delivery,omitempty"`
	Codec                  string                     `json:"codec,omitempty"`
	Quality                string                     `json:"quality,omitempty"`
	SizeBytes              uint64                     `json:"size_bytes,omitempty"`
	Seeders                int                        `json:"seeders"`
	Coverage               AlbumSourceCoverage        `json:"coverage"`
	UnmatchedCount         int                        `json:"unmatched_count"`
	UnmatchedTracks        []resolvers.UnmatchedTrack `json:"unmatched_tracks,omitempty"`
	DebridStatus           string                     `json:"debrid_status,omitempty"`
	DebridProviderID       string                     `json:"debrid_provider_id,omitempty"`
	DebridProviderName     string                     `json:"debrid_provider_name,omitempty"`
	DebridCloudStatus      string                     `json:"debrid_cloud_status,omitempty"`
	DebridCloudJobID       string                     `json:"debrid_cloud_job_id,omitempty"`
	DebridMappingID        string                     `json:"debrid_mapping_id,omitempty"`
	DebridMappingState     string                     `json:"debrid_mapping_state,omitempty"`
	DebridStateSource      string                     `json:"debrid_state_source,omitempty"`
	DebridCheckReason      string                     `json:"debrid_check_reason,omitempty"`
	DebridCheckedAtUnixMS  int64                      `json:"debrid_checked_at_unix_ms,omitempty"`
	DebridCloudProgressPct int                        `json:"debrid_cloud_progress_pct,omitempty"`
	Downloadable           bool                       `json:"downloadable"`
	RequiresDebridCache    bool                       `json:"requires_debrid_cache"`
	DownloadDisabledText   string                     `json:"download_disabled_reason,omitempty"`
	TrackCandidateIDs      map[string]string          `json:"track_candidate_ids,omitempty"`
}

// AlbumSourcesDebridCheck describes the post-render availability job that was scheduled for
// this response. It is additive and absent when no check can run (no client token, no
// checkable provider, or every row already answered by a mapping/cloud job).
type AlbumSourcesDebridCheck struct {
	Scheduled bool `json:"scheduled"`
	Rows      int  `json:"rows"`
	Hashes    int  `json:"hashes"`
	Providers int  `json:"providers"`
	BudgetMS  int  `json:"budget_ms"`
}

type AlbumSourcesResolveResponse struct {
	SessionID                  string                    `json:"session_id"`
	AlbumMBID                  string                    `json:"album_mbid,omitempty"`
	AlbumKey                   string                    `json:"album_key"`
	ClientToken                string                    `json:"client_token,omitempty"`
	State                      string                    `json:"state"`
	Cached                     bool                      `json:"cached"`
	TotalTracks                int                       `json:"total_tracks"`
	ExpiresAtMS                int64                     `json:"expires_at_unix_ms"`
	ExpiresInMS                int64                     `json:"expires_in_ms"`
	ServerTimeMS               int64                     `json:"server_time_ms"`
	TierMix                    map[string]int            `json:"tier_mix"`
	QueryBudget                AlbumSourcesQueryBudget   `json:"query_budget"`
	Sources                    []AlbumSourceDTO          `json:"sources"`
	Warnings                   []string                  `json:"warnings,omitempty"`
	ProviderErrors             []resolvers.ProviderError `json:"provider_errors,omitempty"`
	DaemonConnected            bool                      `json:"daemon_connected"`
	ExternalMode               string                    `json:"external_mode"`
	ExternalRequested          bool                      `json:"external_requested"`
	ExternalIncluded           bool                      `json:"external_included"`
	ExternalProvidersAvailable int                       `json:"external_providers_available"`
	DebridEnabled              bool                      `json:"debrid_enabled"`
	DebridProvidersAvailable   int                       `json:"debrid_providers_available"`
	DebridCheck                *AlbumSourcesDebridCheck  `json:"debrid_check,omitempty"`
	SourceOrderApplied         []string                  `json:"source_order_applied,omitempty"`
	OrderingSummary            string                    `json:"ordering_summary,omitempty"`
	EmptyReason                string                    `json:"empty_reason,omitempty"`
	EmptyExplanation           string                    `json:"empty_explanation,omitempty"`
	Complete                   bool                      `json:"complete"`
	TimingsMS                  map[string]int64          `json:"timings_ms,omitempty"`
	YouTubeQueried             bool                      `json:"youtube_queried,omitempty"`
	YouTubeCapabilityState     string                    `json:"youtube_capability_state,omitempty"`
	YouTubeCapabilityHint      string                    `json:"youtube_capability_hint,omitempty"`
}

type albumSourcesInflight struct {
	cancel context.CancelFunc
}

func (r *Router) handleAlbumSourcesResolve(ctx context.Context, reqJSON []byte) []byte {
	startedAt := time.Now()
	if r.albumSources == nil || r.sourceSessions == nil {
		return EncodeError(errors.New("album source resolver is not initialized"))
	}
	var req AlbumSourcesResolveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid album.sources.resolve request."))
	}
	albumTitle := strings.TrimSpace(req.AlbumTitle)
	artistName := strings.TrimSpace(req.ArtistName)
	tracks := append([]metadata.TrackMeta(nil), req.Tracks...)
	if len(tracks) > 100 {
		tracks = tracks[:100]
	}
	for i := range tracks {
		if strings.TrimSpace(tracks[i].AlbumTitle) == "" {
			tracks[i].AlbumTitle = albumTitle
		}
		if strings.TrimSpace(tracks[i].ArtistName) == "" {
			tracks[i].ArtistName = artistName
		}
	}
	if len(tracks) == 0 {
		return EncodeErrorCode("invalid_argument", errors.New("album.sources.resolve requires at least one track."))
	}
	if strings.TrimSpace(req.AlbumMBID) == "" && albumTitle == "" {
		return EncodeErrorCode("invalid_argument", errors.New("album.sources.resolve requires album_mbid or album_title."))
	}
	albumKey := albumKeyFor(req.AlbumMBID, artistName, albumTitle)
	if albumKey == "" {
		return EncodeErrorCode("invalid_argument", errors.New("album.sources.resolve requires album_mbid or album_title."))
	}

	include := true
	if req.IncludeExternal != nil {
		include = *req.IncludeExternal
	} else if r.settingsStore != nil {
		cur := r.settingsStore.Get()
		if strings.EqualFold(strings.TrimSpace(cur.Playback.ExternalFallbackMode), "ask") {
			include = false
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	inflightKey := albumKey + "|" + strings.TrimSpace(req.ClientToken)
	if r.albumSourcesInflight != nil {
		r.albumSourcesInflightMu.Lock()
		r.albumSourcesInflight[inflightKey] = &albumSourcesInflight{cancel: cancel}
		r.albumSourcesInflightMu.Unlock()
	}
	defer func() {
		cancel()
		if r.albumSourcesInflight != nil {
			r.albumSourcesInflightMu.Lock()
			delete(r.albumSourcesInflight, inflightKey)
			r.albumSourcesInflightMu.Unlock()
		}
	}()

	cap := r.albumDebridCapability(strings.TrimSpace(req.ClientToken) != "")
	var progressEmitter *albumSourcesProgressEmitter
	if strings.TrimSpace(req.ClientToken) != "" {
		progressEmitter = newAlbumSourcesProgressEmitter(req.ClientToken, r.Emit, func(src resolvers.AlbumSource) AlbumSourceDTO {
			dtos := mapAlbumSources(r, []resolvers.AlbumSource{src}, false, nil, cap)
			if len(dtos) > 0 {
				return dtos[0]
			}
			return AlbumSourceDTO{SourceKey: src.SourceKey, InspectState: src.InspectState}
		})
	}
	var progressArgs []func(resolvers.AlbumSourcesProgress)
	if progressEmitter != nil {
		progressArgs = append(progressArgs, progressEmitter.handle)
	}
	res, cached, err := resolveAlbumSourcesForCache(runCtx, r.albumSources, r.sourceSessions,
		albumKey, albumTitle, artistName, tracks, include, req.ForceRefresh, true, progressArgs...)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return EncodeOK(map[string]any{"state": "canceled", "canceled": true, "album_key": albumKey})
		}
		return EncodeErrorCode("album_sources_failed", errors.New("Could not resolve album sources."))
	}

	res, mappingRefs := r.injectCachedDebridSources(runCtx, albumKey, tracks, res)
	policy := r.currentSourceRankingPolicy()
	resolvers.SortAlbumSourcesPreservingIDs(res.Sources, policy)
	sess, err := r.sourceSessions.Create(albumKey, req.AlbumMBID, req.ClientToken, tracks, res)
	if err != nil {
		return EncodeErrorCode("session_error", errors.New("Could not create a source session."))
	}
	sess.ArtistMBID = strings.TrimSpace(req.ArtistMBID)
	if sess.ArtistMBID == "" && len(tracks) > 0 {
		sess.ArtistMBID = strings.TrimSpace(tracks[0].ArtistMBID)
	}
	sess.ArtistName = strings.TrimSpace(artistName)
	r.launchOpportunisticDiscographyMapping(res.Sources, sess.ArtistMBID, sess.ArtistName)
	now := time.Now().UTC()
	out := AlbumSourcesResolveResponse{
		SessionID: sess.ID, AlbumMBID: req.AlbumMBID, AlbumKey: albumKey,
		ClientToken: req.ClientToken, TotalTracks: len(tracks), Cached: cached,
		ExpiresAtMS: sess.ExpiresAt.UnixMilli(), ExpiresInMS: sess.ExpiresAt.Sub(now).Milliseconds(),
		ServerTimeMS: now.UnixMilli(), TierMix: res.TierMix,
		QueryBudget: AlbumSourcesQueryBudget{
			ProviderQueriesUsed: res.ProviderQueries, ProviderQueriesLimit: 8,
			InspectCallsUsed: res.InspectCalls, InspectCallsLimit: 8,
		},
		Warnings: res.Warnings, ProviderErrors: res.ProviderErrors,
		Sources:                    mapAlbumSources(r, res.Sources, req.IncludeCandidateIDs, mappingRefs, cap),
		DaemonConnected:            r.isDaemonConnected(),
		ExternalMode:               r.externalFallbackMode(),
		ExternalRequested:          req.IncludeExternal != nil,
		ExternalIncluded:           include,
		ExternalProvidersAvailable: res.ExternalProviderCount,
		DebridEnabled:              r.debridEnabled(),
		DebridProvidersAvailable:   res.DebridProviderCount,
		SourceOrderApplied:         append([]string(nil), policy.SourceOrder...),
		OrderingSummary:            resolvers.DescribeSourceOrder(policy),
		Complete:                   res.Complete,
		TimingsMS:                  res.TimingsMS,
		YouTubeQueried:             res.YouTubeQueried,
		YouTubeCapabilityState:     res.YouTubeCapabilityState,
		YouTubeCapabilityHint:      res.YouTubeCapabilityHint,
	}
	applyAlbumDebridFinalStates(out.Sources, cap, req.ForceRefresh)
	SortAlbumSourcesDTOs(out.Sources, policy)
	plan := r.planAlbumDebridCheck(albumKey, req.ClientToken, req.ForceRefresh, out.Sources, mappingRefs, cap, policy, progressEmitter)
	if plan != nil {
		plan.sessionID = sess.ID
		plan.artistName = artistName
		plan.albumTitle = albumTitle
		plan.tracks = append([]metadata.TrackMeta(nil), tracks...)
		plan.includeExternal = include
		plan.alreadyQueriedYouTube = res.YouTubeQueried
		if r.settingsStore != nil {
			plan.minSeeders = r.settingsStore.Get().Playback.WeakTorrentMinSeeders
		}
		out.DebridCheck = plan.summary()
	}
	out.State = albumSourcesState(out.Sources)
	if len(out.Sources) == 0 {
		out.EmptyReason, out.EmptyExplanation = explainEmptyAlbumSources(albumSourcesEmptyInput{
			DaemonConnected:    out.DaemonConnected,
			ExternalMode:       out.ExternalMode,
			ExternalRequested:  out.ExternalRequested,
			ExternalIncluded:   out.ExternalIncluded,
			ExternalProviders:  out.ExternalProvidersAvailable,
			ProviderQueries:    res.ProviderQueries,
			ProviderQueryLimit: 8,
			InspectCalls:       res.InspectCalls,
			InspectCallLimit:   8,
			ProviderErrorCount: len(res.ProviderErrors),
			SourceCount:        len(out.Sources),
			TrackCount:         len(tracks),
		})
	}
	r.logAlbumSourcesResolve(albumSourcesLogInput{
		AlbumMBIDPresent:   strings.TrimSpace(req.AlbumMBID) != "",
		AlbumTitlePresent:  albumTitle != "",
		ArtistPresent:      artistName != "",
		TrackCount:         len(tracks),
		IncludeRequested:   req.IncludeExternal != nil,
		IncludeEffective:   include,
		ExternalMode:       out.ExternalMode,
		ProvidersAvailable: out.ExternalProvidersAvailable,
		ForceRefresh:       req.ForceRefresh,
		Cached:             cached,
		State:              out.State,
		SourceCount:        len(out.Sources),
		ProviderErrorCount: len(res.ProviderErrors),
		EmptyReason:        out.EmptyReason,
		StartedAt:          startedAt,
	})
	resp := EncodeOK(out)
	if plan != nil {
		base := r.ctx
		if base == nil {
			base = context.Background()
		}
		checkCtx, checkCancel := context.WithTimeout(base, albumDebridJobBudget)
		r.registerDebridInflight(plan.key, checkCancel)
		go r.runAlbumDebridCheck(checkCtx, plan, checkCancel)
	}
	return resp
}

// albumSourcesResultCacheKey builds the shared album-source result cache key. The
// external flag and the album track count are part of the key: a cached result is only
// reused for a compatible ask. The interactive handler is the only cache writer; the
// background warm planner reuses this cache read-only.
func albumSourcesResultCacheKey(albumKey string, includeExternal bool, trackCount int) string {
	cacheKey := albumKey + "|ext="
	if includeExternal {
		cacheKey += "1"
	} else {
		cacheKey += "0"
	}
	return cacheKey + "|tracks=" + strconv.Itoa(trackCount)
}

// resolveAlbumSourcesForCache resolves one album-source pass, reusing the shared result
// cache when compatible. writeCache must only be true for the interactive
// album.sources.resolve handler; the warm planner is strictly read-only so background
// work can never evict or replace the result the user is looking at.
func resolveAlbumSourcesForCache(
	ctx context.Context,
	resolver *resolvers.AlbumSourceResolver,
	sessions *sourceSessionStore,
	albumKey, albumTitle, artistName string,
	tracks []metadata.TrackMeta,
	includeExternal, forceRefresh, writeCache bool,
	progress ...func(resolvers.AlbumSourcesProgress),
) (resolvers.AlbumSourcesResult, bool, error) {
	if resolver == nil || sessions == nil {
		return resolvers.AlbumSourcesResult{}, false, errors.New("album source resolver is not initialized")
	}
	cacheKey := albumSourcesResultCacheKey(albumKey, includeExternal, len(tracks))
	if !forceRefresh {
		if res, ok := sessions.GetCached(cacheKey); ok {
			res.Complete = true
			return res, true, nil
		}
	}
	var progressFn func(resolvers.AlbumSourcesProgress)
	if len(progress) > 0 {
		progressFn = progress[0]
	}
	options := resolvers.AlbumSourcesOptions{
		Tracks: tracks, AlbumKey: albumKey, AlbumTitle: albumTitle, ArtistName: artistName,
		IncludeExternal: includeExternal, Quality: "", Progress: progressFn,
	}
	if writeCache {
		// Interactive dialog budgets; the background warm planner keeps 45 s.
		options.TotalTimeout = 25 * time.Second
		options.ProviderTimeout = 8 * time.Second
		options.InspectTimeout = 8 * time.Second
	}
	res, err := resolver.Resolve(ctx, options)
	if err != nil {
		return resolvers.AlbumSourcesResult{}, false, err
	}
	if writeCache {
		sessions.PutCached(cacheKey, res)
	}
	return res, false, nil
}

func albumSourcesState(sources []AlbumSourceDTO) string {
	if len(sources) == 0 {
		return "empty"
	}
	best := 0
	for _, s := range sources {
		if s.Downloadable && s.Coverage.Percent > best {
			best = s.Coverage.Percent
		}
	}
	if best >= 100 {
		return "ready"
	}
	return "partial"
}

func mapAlbumSources(r *Router, sources []resolvers.AlbumSource, includeIDs bool, mappingRefs map[string]debridMappingRef, cap albumDebridCapability) []AlbumSourceDTO {
	out := make([]AlbumSourceDTO, 0, len(sources))
	cloud := r.cloudJobsByHash()
	for i, src := range sources {
		dto := AlbumSourceDTO{
			SourceID: src.SourceID, SourceKey: src.SourceKey, InspectState: src.InspectState,
			Rank: i + 1, ReleaseTitle: src.ReleaseTitle,
			Tier: src.Tier, AvailabilityTier: src.AvailabilityTier, Visibility: src.Visibility,
			GroupID: src.GroupID, GroupName: src.GroupName,
			ProviderID: src.ProviderID, ProviderKind: src.ProviderKind, ProviderName: src.ProviderName,
			InfoHash: src.InfoHash, InfoHashV2: src.InfoHashV2, ArchiveIdentifier: src.ArchiveIdentifier,
			YouTubeAlbumID: src.YouTubeAlbumID, YouTubeVideoID: src.YouTubeVideoID, YouTubeTrackCount: src.YouTubeTrackCount,
			IsDiscography: src.IsDiscography, AudioFileCount: src.AudioFileCount, MatchedFolder: src.MatchedFolder,
			Delivery: src.Delivery,
			Codec: src.Codec, Quality: src.Quality, SizeBytes: src.SizeBytes, Seeders: src.Seeders,
			Coverage: AlbumSourceCoverage{
				MatchedTracks: src.MatchedTracks, TotalTracks: src.TotalTracks,
				Percent: src.Percent, Complete: src.CoverageComplete,
				Provisional: src.InspectState == "pending",
			},
			UnmatchedCount: src.UnmatchedCount, UnmatchedTracks: src.Unmatched,
			DebridStatus: src.DebridStatus, DebridProviderID: src.DebridProviderID,
			DebridProviderName: src.DebridProvider, Downloadable: src.Downloadable,
			RequiresDebridCache: src.RequiresDebrid, DownloadDisabledText: src.DisabledReason,
		}
		if ref, ok := mappingRefs[strings.ToLower(strings.TrimSpace(src.InfoHash))]; ok {
			dto.DebridMappingID = ref.MapID
			dto.DebridMappingState = ref.State
			if dto.DebridProviderID == "" && ref.ProviderID != "" {
				dto.DebridProviderID = ref.ProviderID
				dto.DebridProviderName = cap.providerName(ref.ProviderID)
			}
			if ref.CheckedAt > 0 {
				dto.DebridCheckedAtUnixMS = ref.CheckedAt * 1000
			}
		}
		if job, ok := cloud[strings.ToLower(src.InfoHash)]; ok {
			dto.DebridCloudStatus = job.Status
			dto.DebridCloudJobID = job.JobID
			dto.DebridCloudProgressPct = job.ProgressPercent
			if job.Status == library.DebridCloudReady {
				dto.Downloadable = true
				dto.RequiresDebridCache = false
				dto.DownloadDisabledText = ""
			}
		}
		applyAlbumDebridCapabilityState(&dto, cap)
		if includeIDs {
			ids := make(map[string]string, len(src.TrackCandidates))
			for k, c := range src.TrackCandidates {
				if c.CandidateID != "" {
					ids[k] = c.CandidateID
				}
			}
			dto.TrackCandidateIDs = ids
		}
		out = append(out, dto)
	}
	return out
}

func (r *Router) cloudJobsByHash() map[string]library.DebridCloudJob {
	out := map[string]library.DebridCloudJob{}
	if r.debridCloud == nil {
		return out
	}
	jobs, err := r.debridCloud.ListJobs(context.Background(), library.DebridCloudJobFilter{Limit: 200})
	if err != nil {
		return out
	}
	for _, j := range jobs {
		hash := strings.ToLower(strings.TrimSpace(j.InfoHash))
		if hash == "" {
			continue
		}
		if old, ok := out[hash]; !ok || cloudJobRank(j.Status) < cloudJobRank(old.Status) {
			out[hash] = j
		}
	}
	return out
}

func cloudJobRank(state string) int {
	switch state {
	case library.DebridCloudReady:
		return 0
	case library.DebridCloudDownloading:
		return 1
	case library.DebridCloudQueued:
		return 2
	default:
		return 3
	}
}

func (r *Router) handleAlbumSourcesCancel(reqJSON []byte) []byte {
	var req AlbumSourcesCancelRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid album.sources.cancel request."))
	}
	albumKey := albumKeyFor(req.AlbumMBID, req.ArtistName, req.AlbumTitle)
	key := albumKey + "|" + strings.TrimSpace(req.ClientToken)
	if r.albumSourcesInflight == nil {
		return EncodeOK(map[string]any{"canceled": false})
	}
	r.albumSourcesInflightMu.Lock()
	ent := r.albumSourcesInflight[key]
	r.albumSourcesInflightMu.Unlock()
	debridCanceled := r.cancelDebridInflight(key)
	if ent != nil {
		ent.cancel()
		return EncodeOK(map[string]any{"canceled": true, "album_key": albumKey, "debrid_canceled": debridCanceled})
	}
	return EncodeOK(map[string]any{"canceled": debridCanceled, "album_key": albumKey, "debrid_canceled": debridCanceled})
}
