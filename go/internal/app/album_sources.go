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
	SingleFileImage        bool                       `json:"single_file_image,omitempty"`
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
	// UI Milestone 60: a timeout is a distinct state, never "no sources".
	Partial                bool             `json:"partial"`
	TimedOut               bool             `json:"timed_out"`
	DeadlineMS             int64            `json:"deadline_ms"`
	LateWindowMS           int64            `json:"late_window_ms"`
	ElapsedMS              int64            `json:"elapsed_ms"`
	ProvidersAnswered      int              `json:"providers_answered"`
	ProvidersPending       []string         `json:"providers_pending,omitempty"`
	InspectDone            int              `json:"inspect_done"`
	InspectTotal           int              `json:"inspect_total"`
	TimingsMS              map[string]int64 `json:"timings_ms,omitempty"`
	YouTubeQueried         bool             `json:"youtube_queried,omitempty"`
	YouTubeCapabilityState string           `json:"youtube_capability_state,omitempty"`
	YouTubeCapabilityHint  string           `json:"youtube_capability_hint,omitempty"`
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
	budgets := r.sourceBudgets()

	runCtx, cancel := context.WithCancel(ctx)
	inflightKey := albumKey + "|" + strings.TrimSpace(req.ClientToken)
	firstPass := &albumSourcesInflight{cancel: cancel}
	r.registerAlbumSourcesInflight(inflightKey, firstPass)
	lateScheduled := false
	defer func() {
		cancel()
		if !lateScheduled {
			r.unregisterAlbumSourcesInflight(inflightKey, firstPass)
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
		progressEmitter.deadlineMS = budgets.AlbumTotal.Milliseconds()
	}
	var progressArgs []func(resolvers.AlbumSourcesProgress)
	if progressEmitter != nil {
		progressArgs = append(progressArgs, progressEmitter.handle)
	}
	res, cached, err := resolveAlbumSourcesForCache(runCtx, r.albumSources, r.sourceSessions,
		albumKey, albumTitle, artistName, tracks, include, req.ForceRefresh, true, budgets, progressArgs...)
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
	canceledPass := errors.Is(runCtx.Err(), context.Canceled)
	willLate := include && strings.TrimSpace(req.ClientToken) != "" &&
		len(res.ProvidersPending) > 0 && budgets.AlbumGrace > 0 &&
		!res.Complete && !canceledPass && progressEmitter != nil
	lateWindowMS := int64(0)
	if willLate {
		lateWindowMS = budgets.AlbumGrace.Milliseconds()
	}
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
		Partial:                    !res.Complete,
		TimedOut:                   !res.Complete && !canceledPass,
		DeadlineMS:                 budgets.AlbumTotal.Milliseconds(),
		LateWindowMS:               lateWindowMS,
		ProvidersAnswered:          len(res.ProvidersAnswered),
		ProvidersPending:           append([]string(nil), res.ProvidersPending...),
		InspectDone:                res.InspectDone,
		InspectTotal:               res.InspectTotal,
		TimingsMS:                  res.TimingsMS,
		YouTubeQueried:             res.YouTubeQueried,
		YouTubeCapabilityState:     res.YouTubeCapabilityState,
		YouTubeCapabilityHint:      res.YouTubeCapabilityHint,
	}
	// Cached replies stay byte-stable for the M22b golden fixtures; live replies
	// carry the wall-clock elapsed time.
	if !cached {
		out.ElapsedMS = time.Since(startedAt).Milliseconds()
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
	out.State = albumSourcesState(out.Sources, out.TimedOut)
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
			TimedOut:           out.TimedOut,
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
		debridBudget := budgets.DebridJob
		if debridBudget <= 0 {
			debridBudget = albumDebridJobBudget
		}
		checkCtx, checkCancel := context.WithTimeout(base, debridBudget)
		r.registerDebridInflight(plan.key, checkCancel)
		go r.runAlbumDebridCheck(checkCtx, plan, checkCancel)
	}
	if willLate && progressEmitter != nil {
		lateScheduled = true
		progressEmitter.deadlineMS = budgets.AlbumTotal.Milliseconds()
		progressEmitter.lateWindowMS = budgets.AlbumGrace.Milliseconds()
		base := r.ctx
		if base == nil {
			base = context.Background()
		}
		lateCtx, lateCancel := context.WithTimeout(base, budgets.AlbumGrace)
		lateJob := &albumSourcesInflight{cancel: lateCancel}
		r.registerAlbumSourcesInflight(inflightKey, lateJob)
		lateReq := &albumSourcesLatePass{
			budgets:             budgets,
			albumKey:            albumKey,
			albumTitle:          albumTitle,
			artistName:          artistName,
			tracks:              append([]metadata.TrackMeta(nil), tracks...),
			pending:             append([]string(nil), res.ProvidersPending...),
			sourceOrder:         append([]string(nil), policy.SourceOrder...),
			sessionID:           sess.ID,
			includeCandidateIDs: req.IncludeCandidateIDs,
			inflightKey:         inflightKey,
			job:                 lateJob,
			albumResolver:       r.albumSources,
			sessions:            r.sourceSessions,
			policy:              policy,
		}
		if r.settingsStore != nil {
			lateReq.minSeeders = r.settingsStore.Get().Playback.WeakTorrentMinSeeders
		}
		go r.runLateAlbumSourcesPass(lateCtx, lateReq, progressEmitter)
	}
	return resp
}

// registerAlbumSourcesInflight installs a resolve/late-pass cancel entry,
// cancelling an older pass for the same album token first.
func (r *Router) registerAlbumSourcesInflight(key string, job *albumSourcesInflight) {
	if r == nil || strings.TrimSpace(key) == "" || job == nil || r.albumSourcesInflight == nil {
		return
	}
	r.albumSourcesInflightMu.Lock()
	if previous := r.albumSourcesInflight[key]; previous != nil && previous.cancel != nil {
		previous.cancel()
	}
	r.albumSourcesInflight[key] = job
	r.albumSourcesInflightMu.Unlock()
}

// unregisterAlbumSourcesInflight removes the entry only when it still belongs
// to this job, so a newer pass is never deleted by an older one.
func (r *Router) unregisterAlbumSourcesInflight(key string, job *albumSourcesInflight) {
	if r == nil || strings.TrimSpace(key) == "" || job == nil || r.albumSourcesInflight == nil {
		return
	}
	r.albumSourcesInflightMu.Lock()
	if current := r.albumSourcesInflight[key]; current == job {
		delete(r.albumSourcesInflight, key)
	}
	r.albumSourcesInflightMu.Unlock()
}

// albumSourcesLatePass is the one bounded late pass for providers that did not
// answer inside the visible album budget.
type albumSourcesLatePass struct {
	budgets             sourceBudgetPlan
	albumKey            string
	albumTitle          string
	artistName          string
	tracks              []metadata.TrackMeta
	pending             []string
	sourceOrder         []string
	minSeeders          int
	sessionID           string
	includeCandidateIDs bool
	inflightKey         string
	job                 *albumSourcesInflight
	albumResolver       *resolvers.AlbumSourceResolver
	sessions            *sourceSessionStore
	policy              resolvers.SourceRankingPolicy
}

// runLateAlbumSourcesPass re-queries only the pending providers inside the
// grace window, upserts changed rows into the live session and emits
// phase="late" upserts followed by phase="late_done". It never writes the
// result cache (a late pass is partial by definition).
func (r *Router) runLateAlbumSourcesPass(ctx context.Context, req *albumSourcesLatePass, emitter *albumSourcesProgressEmitter) {
	if r == nil || req == nil || emitter == nil || req.albumResolver == nil || req.sessions == nil {
		return
	}
	defer r.unregisterAlbumSourcesInflight(req.inflightKey, req.job)
	if ctx == nil || ctx.Err() != nil {
		emitter.emitLateDone(req.pending, "canceled")
		return
	}
	forceYouTube := false
	for _, id := range req.pending {
		if id == resolvers.ProviderKindYouTubeMusic {
			forceYouTube = true
			break
		}
	}
	res, err := req.albumResolver.Resolve(ctx, resolvers.AlbumSourcesOptions{
		Tracks:               append([]metadata.TrackMeta(nil), req.tracks...),
		AlbumKey:             req.albumKey,
		AlbumTitle:           req.albumTitle,
		ArtistName:           req.artistName,
		IncludeExternal:      true,
		SourceOrder:          req.sourceOrder,
		MinTorrentSeeders:    req.minSeeders,
		TotalTimeout:         req.budgets.AlbumGrace,
		ProviderTimeout:      req.budgets.AlbumProviderCall,
		ProviderPhaseTimeout: req.budgets.AlbumGrace,
		InspectTimeout:       req.budgets.AlbumInspectCall,
		InspectConcurrency:   req.budgets.AlbumInspectConcur,
		YouTubeReserve:       minDuration(req.budgets.AlbumYouTube, req.budgets.AlbumGrace),
		OnlyProviderIDs:      append([]string(nil), req.pending...),
		SkipLocal:            true,
		ForceYouTube:         forceYouTube,
	})
	if err != nil {
		emitter.emitLateDone(req.pending, "failed")
		return
	}
	changed := req.sessions.UpsertSources(req.sessionID, res.Sources)
	if len(changed) > 0 {
		dtos := mapLateAlbumSources(changed, req.includeCandidateIDs)
		SortAlbumSourcesDTOs(dtos, req.policy)
		emitter.emitLate(dtos, dtoSourceKeys(dtos), res.InspectDone, res.InspectTotal)
	}
	errCode := ""
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		errCode = "timeout"
	} else if errors.Is(ctx.Err(), context.Canceled) {
		errCode = "canceled"
	}
	emitter.emitLateDone(res.ProvidersPending, errCode)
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
	plan sourceBudgetPlan,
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
		TotalTimeout:         plan.AlbumTotal,
		ProviderTimeout:      plan.AlbumProviderCall,
		ProviderPhaseTimeout: plan.AlbumProviderPhase,
		InspectTimeout:       plan.AlbumInspectCall,
		InspectConcurrency:   plan.AlbumInspectConcur,
		YouTubeReserve:       plan.AlbumYouTube,
		LocalTimeout:         plan.AlbumLocal,
	}
	res, err := resolver.Resolve(ctx, options)
	if err != nil {
		return resolvers.AlbumSourcesResult{}, false, err
	}
	// UI Milestone 60: a timeout or a truncated pass must never be cached as if
	// it were a complete answer.
	if writeCache && res.Complete {
		sessions.PutCached(cacheKey, res)
	}
	return res, false, nil
}

func albumSourcesState(sources []AlbumSourceDTO, timedOut bool) string {
	if len(sources) == 0 {
		if timedOut {
			return "timed_out"
		}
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
			Codec:    src.Codec, Quality: src.Quality, SizeBytes: src.SizeBytes, Seeders: src.Seeders,
			Coverage: AlbumSourceCoverage{
				MatchedTracks: src.MatchedTracks, TotalTracks: src.TotalTracks,
				Percent: src.Percent, Complete: src.CoverageComplete,
				Provisional: src.InspectState == "pending",
			},
			UnmatchedCount: src.UnmatchedCount, UnmatchedTracks: src.Unmatched,
			SingleFileImage: src.SingleFileImage,
			DebridStatus:    src.DebridStatus, DebridProviderID: src.DebridProviderID,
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
				dto.RequiresDebridCache = false
				if !albumInspectionBlocksDownload(dto) {
					dto.Downloadable = true
					dto.DownloadDisabledText = ""
				}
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

// mapLateAlbumSources maps late-pass rows without touching Router state. It is
// used by the detached late goroutine, which must not race Router.Stop.
func mapLateAlbumSources(sources []resolvers.AlbumSource, includeIDs bool) []AlbumSourceDTO {
	out := make([]AlbumSourceDTO, 0, len(sources))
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
			Codec:    src.Codec, Quality: src.Quality, SizeBytes: src.SizeBytes, Seeders: src.Seeders,
			Coverage: AlbumSourceCoverage{
				MatchedTracks: src.MatchedTracks, TotalTracks: src.TotalTracks,
				Percent: src.Percent, Complete: src.CoverageComplete,
				Provisional: src.InspectState == "pending",
			},
			UnmatchedCount: src.UnmatchedCount, UnmatchedTracks: src.Unmatched,
			SingleFileImage: src.SingleFileImage,
			DebridStatus:    src.DebridStatus, DebridProviderID: src.DebridProviderID,
			DebridProviderName: src.DebridProvider, Downloadable: src.Downloadable,
			RequiresDebridCache: src.RequiresDebrid, DownloadDisabledText: src.DisabledReason,
		}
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

// AlbumSourcesInspectRequest is the album.sources.inspect payload.
type AlbumSourcesInspectRequest struct {
	SessionID string `json:"session_id"`
	SourceID  string `json:"source_id"`
}

// AlbumSourcesInspectResponse is the album.sources.inspect result.
type AlbumSourcesInspectResponse struct {
	SessionID string         `json:"session_id"`
	Source    AlbumSourceDTO `json:"source"`
}

// UI Milestone 91: inspect one album source row on demand (MetaInfoCache first,
// else bounded BEP 9), update the live session in place and return the DTO.
func (r *Router) handleAlbumSourcesInspect(ctx context.Context, reqJSON []byte) []byte {
	if r.albumSources == nil || r.sourceSessions == nil {
		return EncodeError(errors.New("album source resolver is not initialized"))
	}
	var req AlbumSourcesInspectRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid album.sources.inspect request."))
	}
	sessionID := strings.TrimSpace(req.SessionID)
	sourceID := strings.TrimSpace(req.SourceID)
	if sessionID == "" || sourceID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid album.sources.inspect request."))
	}
	sess, err := r.sourceSessions.Get(sessionID)
	if err != nil {
		return EncodeErrorCode("session_expired", errors.New("Sources expired. Refresh before inspecting."))
	}
	source, ok := sess.SourceByID(sourceID)
	if !ok {
		return EncodeErrorCode("source_not_found", errors.New("That source is no longer available. Refresh sources."))
	}
	tracks := append([]metadata.TrackMeta(nil), sess.Tracks...)
	albumTitle := ""
	if len(tracks) > 0 {
		albumTitle = strings.TrimSpace(tracks[0].AlbumTitle)
	}
	artistName := strings.TrimSpace(sess.ArtistName)
	if artistName == "" && len(tracks) > 0 {
		artistName = strings.TrimSpace(tracks[0].ArtistName)
	}
	budgets := r.sourceBudgets()
	updated, inspectErr := r.albumSources.InspectSingleSource(ctx, source, resolvers.AlbumSourceInspectOptions{
		Tracks:     tracks,
		AlbumTitle: albumTitle,
		ArtistName: artistName,
		Timeout:    budgets.AlbumInspectCall,
	})
	stored, updateErr := r.sourceSessions.UpdateSource(sess.ID, sourceID, updated)
	if updateErr != nil {
		if errors.Is(updateErr, errSourceSessionExpired) {
			return EncodeErrorCode("session_expired", errors.New("Sources expired. Refresh before inspecting."))
		}
		return EncodeErrorCode("source_not_found", errors.New("That source is no longer available. Refresh sources."))
	}
	if inspectErr != nil && r.logger != nil {
		r.logger.Debug("album source on-demand inspect failed", "source_id", sourceID, "error", inspectErr)
	}
	cap := r.albumDebridCapability(strings.TrimSpace(sess.ClientToken) != "")
	dtos := mapAlbumSources(r, []resolvers.AlbumSource{stored}, true, nil, cap)
	applyAlbumDebridFinalStates(dtos, cap, false)
	if len(dtos) == 0 {
		return EncodeErrorCode("source_not_found", errors.New("That source is no longer available. Refresh sources."))
	}
	dto := dtos[0]
	// Re-apply a cached Debrid answer already learned after the session render.
	if st, ok := r.debridStates.get(sess.AlbumKey, stored.InfoHash); ok && st.Status == resolvers.DebridStatusCached {
		dto.DebridStatus = resolvers.DebridStatusCached
		dto.DebridProviderID = st.ProviderID
		dto.DebridProviderName = st.ProviderName
		dto.RequiresDebridCache = false
		if !albumInspectionBlocksDownload(dto) {
			dto.Downloadable = true
			dto.DownloadDisabledText = ""
			dto.Delivery = resolvers.DeliveryDebrid
		}
		if !st.CheckedAt.IsZero() {
			dto.DebridCheckedAtUnixMS = st.CheckedAt.UnixMilli()
		}
	}
	return EncodeOK(AlbumSourcesInspectResponse{SessionID: sess.ID, Source: dto})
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
