package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// resolverOfflineAdapter bridges resolvers.StreamResolver to library.OfflineSourceResolver
// without creating an import cycle between library/ and resolvers/.
type resolverOfflineAdapter struct {
	resolver       *resolvers.StreamResolver
	trustedOrigins func() []string
}

func (a *resolverOfflineAdapter) isTrustedStreamURL(raw string) bool {
	var origins []string
	if a != nil && a.trustedOrigins != nil {
		origins = a.trustedOrigins()
	}
	return library.IsTrustedStreamURL(raw, origins)
}

func (a *resolverOfflineAdapter) ResolveOfflineSource(ctx context.Context, track library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
	if a == nil || a.resolver == nil {
		return nil, errors.New("stream resolver is not initialized")
	}
	// Offline pinning resolves/downloads in the background: never inject managed
	// trackers. Passive observation still happens.
	ctx = resolvers.WithManagedTrackersDisabled(ctx)
	incExt := true
	res, err := a.resolver.Resolve(ctx, metadata.TrackMeta{
		RecordingMBID: track.RecordingMBID,
		Title:         track.Title,
		ArtistName:    track.ArtistName,
		AlbumTitle:    track.AlbumTitle,
		DurationMS:    track.DurationMS,
	}, resolvers.ResolveOptions{
		IncludeExternal: &incExt,
		MaxCandidates:   10,
	})
	if err != nil {
		return nil, err
	}
	for _, c := range res.Candidates {
		fileIndex := -1
		if c.FileIndex != nil && *c.FileIndex >= 0 {
			fileIndex = int(*c.FileIndex)
		}
		if c.Tier <= resolvers.TierPublicGroup && a.isTrustedStreamURL(c.StreamURL) {
			return &library.OfflineResolvedSource{
				Tier:          c.Tier,
				GroupID:       c.GroupID,
				InfoHash:      c.InfoHash,
				InfoHashV2Hex: c.InfoHashV2Hex,
				PiecesRoot:    c.PiecesRoot,
				StreamURL:     c.StreamURL,
				FileName:      c.FileName,
				SizeBytes:     c.SizeBytes,
				FileIndex:     fileIndex,
				ContentID:     c.ContentID,
				MimeType:      c.MimeType,
				Codec:         c.Codec,
				ProviderKind:  c.ProviderKind, ProviderName: c.ProviderName, Delivery: c.Delivery,
				DebridProviderName: c.DebridProviderName, GroupName: c.GroupName,
				SourceLabel: c.SourceLabel, ReleaseTitle: c.ReleaseTitle,
				BitrateKbps: c.BitrateKbps, SampleRateHz: c.SampleRateHz,
				BitDepth: c.BitDepth, Channels: c.Channels, QualityProbed: c.QualityProbed,
			}, nil
		}
		if c.Tier <= resolvers.TierPublicGroup && c.StreamURL == "" && c.GroupID != "" && c.InfoHashV2Hex != "" {
			return &library.OfflineResolvedSource{
				Tier: c.Tier, GroupID: c.GroupID, InfoHash: c.InfoHash, InfoHashV2Hex: c.InfoHashV2Hex,
				PiecesRoot: c.PiecesRoot, FileName: c.FileName, SizeBytes: c.SizeBytes,
				FileIndex: fileIndex, ContentID: c.ContentID, MimeType: c.MimeType, Codec: c.Codec,
				ProviderKind: c.ProviderKind, ProviderName: c.ProviderName, Delivery: c.Delivery,
				DebridProviderName: c.DebridProviderName, GroupName: c.GroupName,
				SourceLabel: c.SourceLabel, ReleaseTitle: c.ReleaseTitle,
				BitrateKbps: c.BitrateKbps, SampleRateHz: c.SampleRateHz,
				BitDepth: c.BitDepth, Channels: c.Channels, QualityProbed: c.QualityProbed,
			}, nil
		}
		if c.Tier == resolvers.TierExternal {
			opened, openErr := a.resolver.OpenBestCandidate(ctx, []resolvers.StreamCandidate{c}, metadata.TrackMeta{
				RecordingMBID: track.RecordingMBID,
				Title:         track.Title,
				ArtistName:    track.ArtistName,
				AlbumTitle:    track.AlbumTitle,
				DurationMS:    track.DurationMS,
			}, "", 1)
			if openErr != nil {
				if errors.Is(openErr, daemon.ErrExternalStreamsUnsupported) {
					return nil, library.ErrOfflineTier4Disabled
				}
				if errors.Is(openErr, resolvers.ErrDebridUnavailable) || errors.Is(openErr, resolvers.ErrDebridNoCache) {
					return nil, library.ErrOfflineDebridFailed
				}
				return nil, openErr
			}
			oc := opened.Candidate
			if !a.isTrustedStreamURL(oc.StreamURL) {
				return nil, library.ErrOfflineUnsafeURL
			}
			ocIndex := -1
			if oc.FileIndex != nil && *oc.FileIndex >= 0 {
				ocIndex = int(*oc.FileIndex)
			}
			return &library.OfflineResolvedSource{
				Tier: oc.Tier, GroupID: oc.GroupID, InfoHash: oc.InfoHash, InfoHashV2Hex: oc.InfoHashV2Hex,
				PiecesRoot: oc.PiecesRoot, StreamURL: oc.StreamURL, FileName: oc.FileName,
				SizeBytes: oc.SizeBytes, FileIndex: ocIndex,
				ContentID: oc.ContentID, MimeType: oc.MimeType, Codec: oc.Codec,
				TransferID:   transferIDForOpenedCandidate(oc),
				ProviderKind: oc.ProviderKind, ProviderName: oc.ProviderName, Delivery: oc.Delivery,
				DebridProviderName: oc.DebridProviderName, GroupName: oc.GroupName,
				SourceLabel: oc.SourceLabel, ReleaseTitle: oc.ReleaseTitle,
				BitrateKbps: oc.BitrateKbps, SampleRateHz: oc.SampleRateHz,
				BitDepth: oc.BitDepth, Channels: oc.Channels, QualityProbed: oc.QualityProbed,
				YouTubeVideoID: oc.YouTubeVideoID, YouTubeAlbumID: oc.YouTubeAlbumID,
			}, nil
		}
	}
	if res.Warning != "" {
		return nil, errors.New(res.Warning)
	}
	return nil, library.ErrOfflineNoSource
}

// ==========================================
// UI Milestone 7 Request / Response DTOs
// ==========================================

type OfflinePinTrackInput struct {
	TrackKey      string `json:"track_key,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	Artist        string `json:"artist,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	Album         string `json:"album,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	CandidateID   string `json:"candidate_id,omitempty"`
}

func (t OfflinePinTrackInput) toSpec() library.OfflineTrackSpec {
	artist := strings.TrimSpace(t.ArtistName)
	if artist == "" {
		artist = strings.TrimSpace(t.Artist)
	}
	album := strings.TrimSpace(t.AlbumTitle)
	if album == "" {
		album = strings.TrimSpace(t.Album)
	}
	return library.OfflineTrackSpec{
		TrackKey:      strings.TrimSpace(t.TrackKey),
		RecordingMBID: strings.TrimSpace(t.RecordingMBID),
		Title:         strings.TrimSpace(t.Title),
		ArtistName:    artist,
		AlbumTitle:    album,
		DurationMS:    t.DurationMS,
	}
}

type OfflinePinRequest struct {
	ScopeType       string                 `json:"scope_type"`
	ScopeID         string                 `json:"scope_id,omitempty"`
	Track           *OfflinePinTrackInput  `json:"track,omitempty"`
	Tracks          []OfflinePinTrackInput `json:"tracks,omitempty"`
	AlbumSourceID   string                 `json:"album_source_id,omitempty"`
	SourceSessionID string                 `json:"source_session_id,omitempty"`
	FillUnmatched   bool                   `json:"fill_unmatched,omitempty"`
	DownloadScope   string                 `json:"download_scope,omitempty"`
	// UI M92: explicit delivery intent for the selected release. "" and
	// "auto" keep the historical behavior (Debrid when cached, else
	// BitTorrent); "torrent" forces the swarm even when cached; "debrid"
	// forces the Debrid handoff for every matched candidate.
	DeliveryMode string `json:"delivery_mode,omitempty"`
}

// OfflinePinResponse augments PinResult with album-source fields.
type OfflinePinResponse struct {
	library.PinResult
	DownloadID              string                     `json:"download_id,omitempty"`
	Partial                 bool                       `json:"partial,omitempty"`
	MatchedTracks           int                        `json:"matched_tracks"`
	TotalTracks             int                        `json:"total_tracks"`
	UnmatchedTracks         []library.OfflineTrackSpec `json:"unmatched_tracks,omitempty"`
	MixedSources            bool                       `json:"mixed_sources,omitempty"`
	DiscographyBatchID      string                     `json:"discography_batch_id,omitempty"`
	DiscographyMappedAlbums int                        `json:"discography_mapped_albums,omitempty"`
	DiscographyMappedTracks int                        `json:"discography_mapped_tracks,omitempty"`
}

type OfflineUnpinRequest struct {
	PinID     string `json:"pin_id,omitempty"`
	ScopeType string `json:"scope_type,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
	TrackKey  string `json:"track_key,omitempty"`
}

type OfflineListRequest struct {
	ScopeType string `json:"scope_type,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
	Status    string `json:"status,omitempty"`
}

type OfflineSetModeRequest struct {
	OfflineModeForced bool `json:"offline_mode_forced"`
}

type NetworkStateUpdateRequest struct {
	ConnectionType string `json:"connection_type,omitempty"`
	IsCharging     *bool  `json:"is_charging,omitempty"`
}

type AcoustIDScanFolderRequest struct {
	DirPath   string `json:"dir_path,omitempty"`
	LocalPath string `json:"local_path,omitempty"`
}

type ScrobbleNowPlayingRequest struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Artist        string `json:"artist,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	Track         string `json:"track,omitempty"`
	Title         string `json:"title,omitempty"`
	Album         string `json:"album,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

func (r ScrobbleNowPlayingRequest) toTrack() metadata.ScrobbleTrack {
	return metadata.ScrobbleTrack{
		RecordingMBID: strings.TrimSpace(r.RecordingMBID),
		Artist:        firstNonEmpty(r.Artist, r.ArtistName),
		Track:         firstNonEmpty(r.Track, r.Title),
		Album:         firstNonEmpty(r.Album, r.AlbumTitle),
		DurationMS:    r.DurationMS,
	}
}

type ScrobbleRecordPlayRequest struct {
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Artist        string `json:"artist,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	Track         string `json:"track,omitempty"`
	Title         string `json:"title,omitempty"`
	Album         string `json:"album,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	PlayedMS      int64  `json:"played_ms,omitempty"`
	ListenedAt    int64  `json:"listened_at,omitempty"`
}

func (r ScrobbleRecordPlayRequest) toTrack() metadata.ScrobbleTrack {
	return metadata.ScrobbleTrack{
		RecordingMBID: strings.TrimSpace(r.RecordingMBID),
		Artist:        firstNonEmpty(r.Artist, r.ArtistName),
		Track:         firstNonEmpty(r.Track, r.Title),
		Album:         firstNonEmpty(r.Album, r.AlbumTitle),
		DurationMS:    r.DurationMS,
	}
}

type RadioStartRequest struct {
	SeedType   string              `json:"seed_type,omitempty"`
	Track      *metadata.TrackMeta `json:"track,omitempty"`
	ArtistMBID string              `json:"artist_mbid,omitempty"`
	ArtistName string              `json:"artist_name,omitempty"`
	Count      int                 `json:"count,omitempty"`
	Mode       string              `json:"mode,omitempty"`
}

type RadioNextBatchRequest struct {
	SessionID        string              `json:"session_id,omitempty"`
	SeedType         string              `json:"seed_type,omitempty"`
	Track            *metadata.TrackMeta `json:"track,omitempty"`
	ArtistMBID       string              `json:"artist_mbid,omitempty"`
	ArtistName       string              `json:"artist_name,omitempty"`
	ExcludeTrackKeys []string            `json:"exclude_track_keys,omitempty"`
	Count            int                 `json:"count,omitempty"`
	Mode             string              `json:"mode,omitempty"`
}

type RadioSetModeRequest struct {
	SessionID string `json:"session_id"`
	Mode      string `json:"mode"`
}

type RadioFeedbackBodyRequest struct {
	SessionID     string `json:"session_id"`
	ArtistMBID    string `json:"artist_mbid,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Action        string `json:"action"`
}

type StatsSummaryRequest struct {
	Period string `json:"period,omitempty"`
}

// ==========================================
// Offline & Network Policy Handlers
// ==========================================

func (r *Router) currentNetworkDecision(store *config.SettingsStore, tracker *config.NetworkStateTracker) (config.NetworkState, config.NetworkPolicyDecision, bool) {
	var netState config.NetworkState
	if tracker != nil {
		netState = tracker.Get()
	} else {
		netState = config.NetworkState{ConnectionType: config.ConnWiFi, IsCharging: true}
	}
	netCfg := config.DefaultSettings().Network
	fallbackQuality := "lossless"
	if store != nil {
		cur := store.Get()
		netCfg = cur.Network
		fallbackQuality = cur.Playback.QualityProfile
	}
	dec := config.EvaluateNetworkPolicy(netState, netCfg, fallbackQuality)
	return netState, dec, netCfg.OfflineModeForced
}

func (r *Router) applyEffectiveNetworkPolicy(
	store *config.SettingsStore,
	tracker *config.NetworkStateTracker,
	resolver *resolvers.StreamResolver,
	agg *metadata.MetadataAggregator,
) (config.NetworkState, config.NetworkPolicyDecision) {
	state, dec, _ := r.currentNetworkDecision(store, tracker)
	netCfg := config.DefaultSettings().Network
	if store != nil {
		netCfg = store.Get().Network
	}
	if resolver != nil {
		resolver.SetNetworkPolicy(state, netCfg)
	}
	if agg != nil {
		agg.SetOfflineMode(r.cfg.OfflineMode || dec.EffectiveOffline)
	}
	return state, dec
}

func (r *Router) handleOfflinePin(
	ctx context.Context,
	mgr *library.OfflinePinManager,
	resolver *resolvers.StreamResolver,
	libStore *library.LibraryStore,
	agg *metadata.MetadataAggregator,
	reqJSON []byte,
) []byte {
	if mgr == nil {
		return EncodeError(errors.New("offline pin manager is not initialized"))
	}
	var req OfflinePinRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid offline.pin request: %w", err))
	}

	scopeType := strings.ToLower(strings.TrimSpace(req.ScopeType))
	if scopeType == "" {
		if req.Track != nil {
			scopeType = library.OfflineScopeTrack
		} else {
			return EncodeError(errors.New("offline.pin requires scope_type (track, album, playlist, or liked)"))
		}
	}

	specs := make([]library.OfflineTrackSpec, 0, len(req.Tracks)+1)
	candidateIDs := make(map[string]string, len(req.Tracks)+1)
	appendInput := func(in OfflinePinTrackInput) {
		spec := in.toSpec()
		specs = append(specs, spec)
		if strings.TrimSpace(in.CandidateID) != "" {
			candidateIDs[library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)] = strings.TrimSpace(in.CandidateID)
		}
	}
	if req.Track != nil {
		appendInput(*req.Track)
	}
	for _, tr := range req.Tracks {
		appendInput(tr)
	}

	// Automatically expand Liked Songs, Playlist, or Album tracks from local stores/catalog when omitted.
	if len(specs) == 0 {
		switch scopeType {
		case library.OfflineScopeLiked:
			if libStore != nil {
				liked, err := libStore.ListLikedSongs(ctx, "", 1000, 0)
				if err != nil {
					return EncodeError(fmt.Errorf("offline.pin load liked songs: %w", err))
				}
				for _, ls := range liked {
					specs = append(specs, library.OfflineTrackSpec{
						TrackKey:      ls.TrackKey,
						RecordingMBID: ls.RecordingMBID,
						Title:         ls.Title,
						ArtistName:    ls.ArtistName,
						AlbumTitle:    ls.AlbumTitle,
						DurationMS:    ls.DurationMS,
					})
				}
			}
		case library.OfflineScopePlaylist:
			if libStore != nil && strings.TrimSpace(req.ScopeID) != "" {
				plTracks, err := libStore.GetPlaylistTracks(ctx, req.ScopeID)
				if err != nil {
					return EncodeError(fmt.Errorf("offline.pin load playlist tracks: %w", err))
				}
				for _, pt := range plTracks {
					specs = append(specs, library.OfflineTrackSpec{
						TrackKey:      pt.TrackKey,
						RecordingMBID: pt.RecordingMBID,
						Title:         pt.Title,
						ArtistName:    pt.ArtistName,
						AlbumTitle:    pt.AlbumTitle,
						DurationMS:    pt.DurationMS,
					})
				}
			}
		case library.OfflineScopeAlbum:
			if agg != nil && strings.TrimSpace(req.ScopeID) != "" {
				if alb, err := agg.GetAlbum(ctx, req.ScopeID); err == nil && alb != nil {
					for _, tr := range alb.Tracks {
						specs = append(specs, library.OfflineTrackSpec{
							RecordingMBID: tr.RecordingMBID,
							Title:         tr.Title,
							ArtistName:    firstNonEmpty(tr.ArtistName, alb.ArtistName),
							AlbumTitle:    firstNonEmpty(tr.AlbumTitle, alb.Title),
							DurationMS:    tr.DurationMS,
						})
					}
				}
			}
		}
	}

	if r.downloadsStore != nil {
		if paused, ok, _ := r.downloadsStore.FindActiveByScope(ctx, library.OfflineScopeKey(scopeType, req.ScopeID, "")); ok && paused.State == "paused" {
			return EncodeErrorCode("paused_exists", errors.New("A download is paused for this album. Resume or cancel it first."))
		}
	}
	plan, code, planErr := r.buildOfflinePinPlan(ctx, req, specs, resolver, mgr, candidateIDs)
	if planErr != nil {
		return EncodeErrorCode(code, errors.New(planErr.Error()))
	}
	discogScope := library.NormalizeDiscographyScope(req.DownloadScope)
	var discogBatch *library.DiscographyBatch
	var discogMapped []resolvers.DiscographyMappedAlbum
	if scopeType == library.OfflineScopeAlbum && plan.Session != nil {
		if discogScope == library.DiscographyScopeFullDiscography &&
			(plan.ResolvedSource.IsDiscography || len(plan.ResolvedSource.DiscographyFiles) > 0 || strings.TrimSpace(plan.ResolvedSource.InfoHash) != "") {
			if batch, mapped, berr := r.prepareFullDiscographyBatch(ctx, plan.Session, plan.ResolvedSource, plan.Source.AlbumKey, specs); berr == nil && batch != nil {
				discogBatch = batch
				discogMapped = mapped
			}
		} else if plan.ResolvedSource.IsDiscography && len(plan.ResolvedSource.DiscographyFiles) > 0 {
			r.launchOpportunisticDiscographyMapping([]resolvers.AlbumSource{plan.ResolvedSource}, plan.Session.ArtistMBID, plan.Session.ArtistName)
		}
	}

	if len(plan.Items) == 0 {
		scopeKey := library.OfflineScopeKey(scopeType, req.ScopeID, "")
		r.reconcileRetainedOfflineScopes(ctx, scopeKey)
		msg := "Album is already available offline."
		if len(plan.Unmatched) > 0 {
			msg = "This release does not include any of the missing tracks."
		}
		resp := OfflinePinResponse{
			PinResult: library.PinResult{ScopeType: scopeType, ScopeID: req.ScopeID,
				ScopeKey:    scopeKey,
				PinnedCount: plan.Baseline, Message: msg},
			Partial: len(plan.Unmatched) > 0, MatchedTracks: 0,
			TotalTracks: plan.Total, UnmatchedTracks: plan.Unmatched, MixedSources: plan.Mixed,
		}
		if discogBatch != nil {
			resp.DiscographyBatchID = discogBatch.BatchID
			resp.DiscographyMappedAlbums = discogBatch.MappedAlbums
			resp.DiscographyMappedTracks = discogBatch.MappedTracks
			if r.discographyStore != nil && plan.Source.AlbumKey != "" {
				curState := "completed"
				if len(plan.Unmatched) > 0 {
					curState = "partial"
				}
				_ = r.discographyStore.UpdateAlbumLinkState(ctx, discogBatch.BatchID, plan.Source.AlbumKey, "", curState)
			}
			r.launchFullDiscographySiblingDownloads(mgr, resolver, libStore, *discogBatch, req.ScopeID, plan.Source.AlbumKey, plan.ResolvedSource, discogMapped)
		}
		return EncodeOK(resp)
	}
	if scopeType == library.OfflineScopeAlbum &&
		plan.Source.Delivery == resolvers.DeliveryYouTubeMusic &&
		!plan.Mixed &&
		len(plan.YouTubeCandidates) > 0 &&
		r.daemonClient != nil && r.daemonClient.SupportsYouTube() {
		return r.startYouTubeAlbumOfflineDownload(ctx, req, plan, specs, libStore)
	}
	title, subtitle := downloadSessionTitle(ctx, libStore, scopeType, req.ScopeID, specs)
	sess, existing := r.createDownloadSession(ctx, req, plan, title, subtitle)
	r.telemetry.ClearOfflineDismissed(library.OfflineScopeKey(scopeType, req.ScopeID, ""))
	pinCtx := ctx
	if sess != nil {
		pinCtx = withParentDownloadSession(ctx, sess.SessionID)
	}
	pinItems := plan.Items
	unregisterActive := func() {}
	if scopeType == library.OfflineScopeAlbum && !mgr.ScopeActive(scopeType, req.ScopeID) {
		plan.Items, unregisterActive = r.registerActiveOfflineAlbumDownload(scopeType, req.ScopeID, specs, plan.Items, plan.Source)
		pinItems = plan.Items
	}
	defer unregisterActive()
	res, err := mgr.PinItemsWithOptions(pinCtx, scopeType, req.ScopeID, pinItems, library.OfflinePinOptions{
		ExpectedTotalTracks: plan.Total, CompletedBaseline: plan.Baseline,
		UnmatchedTracks: len(plan.Unmatched),
	})
	if err != nil {
		if sess != nil {
			r.finalizeDownloadSession(ctx, sess, plan, library.PinResult{Canceled: false, Message: "Download failed."})
		}
		if errors.Is(err, library.ErrOfflineBusy) {
			return EncodeErrorCode("busy", errors.New("Another download is already running."))
		}
		if errors.Is(err, library.ErrOfflineUnpinBusy) {
			return EncodeErrorCode("pin_busy", errors.New("Offline scope is busy."))
		}
		code, msg := library.OfflineErrorInfo(err)
		return EncodeErrorCode(code, errors.New(msg))
	}
	if sess != nil && existing {
		_ = r.Emit("offline.updated", map[string]any{
			"action": "pin", "scope_key": res.ScopeKey, "scope_type": res.ScopeType,
			"scope_id": res.ScopeID, "canceled": res.Canceled, "message": "Download is already running.",
			"stats": res.Stats, "download_id": sess.SessionID,
		})
		return EncodeOK(OfflinePinResponse{PinResult: res, DownloadID: sess.SessionID,
			Partial: len(plan.Unmatched) > 0, MatchedTracks: plan.MatchedCount,
			TotalTracks: plan.Total, UnmatchedTracks: plan.Unmatched, MixedSources: plan.Mixed})
	}
	if sess != nil {
		r.finalizeDownloadSession(ctx, sess, plan, res)
	}
	if len(res.Pins) > 0 || scopeType != library.OfflineScopeTrack {
		r.reconcileRetainedOfflineScopes(ctx)
	}

	downloadID := ""
	if sess != nil {
		downloadID = sess.SessionID
	}
	if discogBatch != nil {
		if r.discographyStore != nil && plan.Source.AlbumKey != "" {
			curState := "completed"
			if res.ErrorCount > 0 || len(plan.Unmatched) > 0 {
				curState = "partial"
			}
			_ = r.discographyStore.UpdateAlbumLinkState(ctx, discogBatch.BatchID, plan.Source.AlbumKey, downloadID, curState)
		}
		r.launchFullDiscographySiblingDownloads(mgr, resolver, libStore, *discogBatch, req.ScopeID, plan.Source.AlbumKey, plan.ResolvedSource, discogMapped)
	}
	_ = r.Emit("offline.updated", map[string]any{
		"action": "pin", "scope_key": res.ScopeKey, "scope_type": res.ScopeType,
		"scope_id": res.ScopeID, "canceled": res.Canceled, "message": res.Message,
		"stats": res.Stats, "download_id": downloadID,
	})
	resp := OfflinePinResponse{
		PinResult: res, DownloadID: downloadID,
		Partial:       len(plan.Unmatched) > 0 || res.Paused,
		MatchedTracks: plan.MatchedCount, TotalTracks: plan.Total,
		UnmatchedTracks: plan.Unmatched, MixedSources: plan.Mixed,
	}
	if discogBatch != nil {
		resp.DiscographyBatchID = discogBatch.BatchID
		resp.DiscographyMappedAlbums = discogBatch.MappedAlbums
		resp.DiscographyMappedTracks = discogBatch.MappedTracks
	}
	return EncodeOK(resp)
}

func (r *Router) handleOfflineUnpin(ctx context.Context, mgr *library.OfflinePinManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("offline pin manager is not initialized"))
	}
	var req OfflineUnpinRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid offline.unpin request: %w", err))
	}
	res, err := mgr.Unpin(ctx, req.PinID, req.ScopeType, req.ScopeID, req.TrackKey)
	if err != nil {
		if errors.Is(err, library.ErrOfflineUnpinBusy) {
			return EncodeErrorCode("pin_busy", errors.New("Offline scope is busy."))
		}
		return EncodeErrorCode("internal", errors.New("Could not remove offline copy."))
	}
	scopeKey := library.OfflineScopeKey(req.ScopeType, req.ScopeID, req.TrackKey)
	_ = r.Emit("offline.updated", map[string]any{
		"action":        "unpin",
		"scope_key":     scopeKey,
		"removed_pins":  res.RemovedPins,
		"removed_files": res.RemovedFiles,
		"stats":         res.Stats,
		"message":       "Removed offline copy.",
	})
	return EncodeOK(res)
}

type offlinePinProjection struct {
	library.OfflinePin
	StorageProvenance string `json:"storage_provenance"`
	// FilePresent replaces the path fields that used to be serialized here:
	// QML only ever needed to know whether a playable local file exists.
	FilePresent bool `json:"file_present"`
}

func (r *Router) handleOfflineList(ctx context.Context, store *library.OfflinePinStore, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("offline pin store is not initialized"))
	}
	var req OfflineListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid offline.list request: %w", err))
		}
	}
	r.reconcileRetainedOfflineScopes(ctx)
	pins, err := store.ListPins(ctx, req.ScopeType, req.ScopeID, req.Status)
	if err != nil {
		return EncodeError(fmt.Errorf("offline.list: %w", err))
	}
	pinnedTracks, pinnedScopes, _ := store.PinnedLookupMaps(ctx)
	pinnedScopeTracks, _ := store.PinnedScopeTracks(ctx)
	mirrorSet := r.mirrorContentSet(ctx)
	projectedPins := make([]offlinePinProjection, 0, len(pins))
	for i := range pins {
		pins[i].LastError = library.SanitizeStoredOfflineError(pins[i].LastError)
		projectedPins = append(projectedPins, offlinePinProjection{
			OfflinePin:        pins[i],
			StorageProvenance: r.pinStorageProvenance(ctx, pins[i], mirrorSet),
			FilePresent:       availabilityPinFilePresent(pins[i]),
		})
	}
	stats, _ := store.Stats(ctx)
	return EncodeOK(map[string]any{
		"pins":                projectedPins,
		"pinned_track_keys":   pinnedTracks,
		"pinned_scopes":       pinnedScopes,
		"pinned_scope_tracks": pinnedScopeTracks,
		"stats":               stats,
		// UI M27.1: daemon-observed missing state of deliberate pins, consumed by
		// Main.qml/AlbumView so the "missing from library" banner reflects reality.
		"missing_pinned": projectMissingPinned(pins),
	})
}

func (r *Router) handleOfflineStats(
	ctx context.Context,
	store *library.OfflinePinStore,
	mgr *library.OfflinePinManager,
	settingsStore *config.SettingsStore,
	tracker *config.NetworkStateTracker,
	paths config.Paths,
	reqJSON []byte,
) []byte {
	if err := validateOptionalObject(reqJSON, "offline.stats"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("offline pin store is not initialized"))
	}
	stats, err := store.Stats(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("offline.stats: %w", err))
	}
	effectiveDir := paths.OfflineDir
	if settingsStore != nil {
		effectiveDir = settingsStore.Get().EffectiveOfflineDir(paths.OfflineDir)
	}
	probe := library.ProbeOfflineDir(effectiveDir, false)
	outside, outsideBytes, _ := store.StatsForDir(ctx, effectiveDir)
	active := 0
	if mgr != nil {
		active = mgr.ActiveJobs()
	}
	state, dec, forced := r.currentNetworkDecision(settingsStore, tracker)
	return EncodeOK(map[string]any{
		"total_pins":          stats.TotalPins,
		"pinned_count":        stats.PinnedCount,
		"downloading_count":   stats.DownloadingCount,
		"pending_count":       stats.PendingCount,
		"error_count":         stats.ErrorCount,
		"unique_files":        stats.UniqueFiles,
		"total_bytes":         stats.TotalBytes,
		"offline_dir":         effectiveDir,
		"default_offline_dir": paths.OfflineDir,
		"pins_outside_dir":    outside,
		"pins_outside_bytes":  outsideBytes,
		"dir_exists":          probe.Exists,
		"dir_writable":        probe.Writable,
		"active_downloads":    active,
		"offline_mode_forced": forced,
		"effective_offline":   dec.EffectiveOffline,
		"connection_type":     state.ConnectionType,
	})
}

func (r *Router) handleOfflineSetMode(
	settingsStore *config.SettingsStore,
	tracker *config.NetworkStateTracker,
	resolver *resolvers.StreamResolver,
	agg *metadata.MetadataAggregator,
	reqJSON []byte,
) []byte {
	if settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req OfflineSetModeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid offline.setMode request: %w", err))
	}

	cur := settingsStore.Get()
	cur.Network.OfflineModeForced = req.OfflineModeForced
	updated, err := settingsStore.Update(cur)
	if err != nil {
		return EncodeError(fmt.Errorf("offline.setMode persist: %w", err))
	}
	state, dec := r.applyEffectiveNetworkPolicy(settingsStore, tracker, resolver, agg)
	_ = r.Emit("settings.updated", updated)
	_ = r.Emit("network.state.updated", map[string]any{
		"state":               state,
		"policy":              dec,
		"offline_mode_forced": updated.Network.OfflineModeForced,
	})
	return EncodeOK(map[string]any{
		"offline_mode_forced": updated.Network.OfflineModeForced,
		"effective_offline":   dec.EffectiveOffline,
		"state":               state,
		"policy":              dec,
	})
}

func (r *Router) handleNetworkStateGet(
	settingsStore *config.SettingsStore,
	tracker *config.NetworkStateTracker,
	reqJSON []byte,
) []byte {
	if err := validateOptionalObject(reqJSON, "network.state.get"); err != nil {
		return EncodeError(err)
	}
	state, dec, forced := r.currentNetworkDecision(settingsStore, tracker)
	return EncodeOK(map[string]any{
		"state":               state,
		"policy":              dec,
		"offline_mode_forced": forced,
	})
}

func (r *Router) handleNetworkStateUpdate(
	ctx context.Context,
	settingsStore *config.SettingsStore,
	tracker *config.NetworkStateTracker,
	resolver *resolvers.StreamResolver,
	agg *metadata.MetadataAggregator,
	scrobbler *metadata.Scrobbler,
	reqJSON []byte,
) []byte {
	if tracker == nil {
		return EncodeError(errors.New("network state tracker is not initialized"))
	}
	var req NetworkStateUpdateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid network.state.update request: %w", err))
	}
	tracker.Update(req.ConnectionType, req.IsCharging)
	state, dec := r.applyEffectiveNetworkPolicy(settingsStore, tracker, resolver, agg)
	forced := false
	if settingsStore != nil {
		forced = settingsStore.Get().Network.OfflineModeForced
	}

	// Best-effort flush of queued offline scrobbles when network becomes online.
	if !dec.EffectiveOffline && scrobbler != nil {
		go func() {
			_, _ = scrobbler.Flush(ctx)
		}()
	}

	payload := map[string]any{
		"state":               state,
		"policy":              dec,
		"offline_mode_forced": forced,
	}
	_ = r.Emit("network.state.updated", payload)
	return EncodeOK(payload)
}

// ==========================================
// AcoustID Handlers
// ==========================================

func (r *Router) handleAcoustIDStatus(client *metadata.AcoustIDClient, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "acoustid.status"); err != nil {
		return EncodeError(err)
	}
	if client == nil {
		return EncodeError(errors.New("acoustid client is not initialized"))
	}
	return EncodeOK(client.Status())
}

func (r *Router) handleAcoustIDScanFolder(ctx context.Context, client *metadata.AcoustIDClient, reqJSON []byte) []byte {
	if client == nil {
		return EncodeError(errors.New("acoustid client is not initialized"))
	}
	var req AcoustIDScanFolderRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid acoustid.scanFolder request: %w", err))
	}
	dirPath := firstNonEmpty(req.DirPath, req.LocalPath)
	res, err := client.ScanFolder(ctx, dirPath)
	if err != nil {
		return EncodeError(fmt.Errorf("acoustid.scanFolder: %w", err))
	}
	return EncodeOK(res)
}

// ==========================================
// Scrobbling Handlers
// ==========================================

func (r *Router) handleScrobbleNowPlaying(ctx context.Context, scrobbler *metadata.Scrobbler, reqJSON []byte) []byte {
	if scrobbler == nil {
		return EncodeError(errors.New("scrobbler is not initialized"))
	}
	var req ScrobbleNowPlayingRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid scrobble.nowPlaying request: %w", err))
	}
	tr := req.toTrack()
	if tr.Artist == "" || tr.Track == "" {
		return EncodeError(errors.New("scrobble.nowPlaying requires artist and track"))
	}
	err := scrobbler.NowPlaying(ctx, tr)
	resp := map[string]any{
		"sent": err == nil,
	}
	if err != nil {
		resp["warning"] = err.Error()
	}
	return EncodeOK(resp)
}

func (r *Router) handleScrobbleRecordPlay(ctx context.Context, scrobbler *metadata.Scrobbler, reqJSON []byte) []byte {
	if scrobbler == nil {
		return EncodeError(errors.New("scrobbler is not initialized"))
	}
	var req ScrobbleRecordPlayRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid scrobble.recordPlay request: %w", err))
	}
	tr := req.toTrack()
	playedMS := req.PlayedMS
	if playedMS <= 0 {
		playedMS = tr.DurationMS
	}
	res, err := scrobbler.RecordPlay(ctx, tr, playedMS, req.ListenedAt)
	if err != nil {
		return EncodeError(fmt.Errorf("scrobble.recordPlay: %w", err))
	}
	_ = r.Emit("scrobble.updated", res.Stats)
	return EncodeOK(res)
}

func (r *Router) handleScrobbleFlush(ctx context.Context, scrobbler *metadata.Scrobbler, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "scrobble.flush"); err != nil {
		return EncodeError(err)
	}
	if scrobbler == nil {
		return EncodeError(errors.New("scrobbler is not initialized"))
	}
	res, err := scrobbler.Flush(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("scrobble.flush: %w", err))
	}
	_ = r.Emit("scrobble.updated", res.Stats)
	return EncodeOK(res)
}

func (r *Router) handleScrobbleStatus(ctx context.Context, scrobbler *metadata.Scrobbler, auth *metadata.ScrobbleAuth, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "scrobble.status"); err != nil {
		return EncodeError(err)
	}
	if scrobbler == nil {
		return EncodeError(errors.New("scrobbler is not initialized"))
	}
	st, err := scrobbler.Status(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("scrobble.status: %w", err))
	}
	// The auth service owns the credential state machine and the keyring status;
	// the scrobbler owns the queue and provider toggles. Merge both into the one
	// status surface the UI reads.
	if auth != nil {
		authStatus := auth.Status(ctx, st.LastFMEnabled)
		st.LastFM = authStatus.LastFM
		st.Keyring = authStatus.Keyring
		st.ListenBrainz = auth.ListenBrainzStatus(ctx, st.ListenBrainzEnabled)
	}
	return EncodeOK(st)
}

// ==========================================
// Auto-Radio & Local Stats Handlers
// ==========================================

func (r *Router) handleRadioStart(ctx context.Context, radio *metadata.RadioGenerator, reqJSON []byte) []byte {
	if radio == nil {
		return EncodeError(errors.New("radio generator is not initialized"))
	}
	var req RadioStartRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid radio.start request: %w", err))
	}
	batch, err := radio.StartRadio(ctx, metadata.RadioSeed{
		SeedType:   req.SeedType,
		Track:      req.Track,
		ArtistMBID: req.ArtistMBID,
		ArtistName: req.ArtistName,
	}, req.Count, req.Mode)
	if err != nil {
		return EncodeError(fmt.Errorf("radio.start: %w", err))
	}
	return EncodeOK(batch)
}

func (r *Router) handleRadioNextBatch(ctx context.Context, radio *metadata.RadioGenerator, reqJSON []byte) []byte {
	if radio == nil {
		return EncodeError(errors.New("radio generator is not initialized"))
	}
	var req RadioNextBatchRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid radio.nextBatch request: %w", err))
	}
	var seedOverride *metadata.RadioSeed
	if req.Track != nil || strings.TrimSpace(req.ArtistMBID) != "" || strings.TrimSpace(req.ArtistName) != "" {
		seedOverride = &metadata.RadioSeed{
			SeedType:   req.SeedType,
			Track:      req.Track,
			ArtistMBID: req.ArtistMBID,
			ArtistName: req.ArtistName,
		}
	}
	batch, err := radio.NextBatch(ctx, req.SessionID, seedOverride, req.ExcludeTrackKeys, req.Count, req.Mode)
	if err != nil {
		return EncodeError(fmt.Errorf("radio.nextBatch: %w", err))
	}
	return EncodeOK(batch)
}

func (r *Router) handleRadioSetMode(ctx context.Context, radio *metadata.RadioGenerator, reqJSON []byte) []byte {
	if radio == nil {
		return EncodeError(errors.New("radio generator is not initialized"))
	}
	var req RadioSetModeRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid radio.setMode request: %w", err))
	}
	if strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.Mode) == "" {
		return EncodeError(fmt.Errorf("radio.setMode: %w: session_id and mode are required", metadata.ErrInvalidRadioInput))
	}
	mode, err := radio.SetMode(ctx, req.SessionID, req.Mode)
	if err != nil {
		return EncodeError(fmt.Errorf("radio.setMode: %w", err))
	}
	return EncodeOK(map[string]any{
		"session_id": strings.TrimSpace(req.SessionID),
		"mode":       mode,
	})
}

func (r *Router) handleRadioFeedback(ctx context.Context, radio *metadata.RadioGenerator, reqJSON []byte) []byte {
	if radio == nil {
		return EncodeError(errors.New("radio generator is not initialized"))
	}
	var req RadioFeedbackBodyRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid radio.feedback request: %w", err))
	}
	weight, err := radio.Feedback(ctx, metadata.RadioFeedbackRequest{
		SessionID:     req.SessionID,
		ArtistMBID:    req.ArtistMBID,
		ArtistName:    req.ArtistName,
		RecordingMBID: req.RecordingMBID,
		Action:        req.Action,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("radio.feedback: %w", err))
	}
	return EncodeOK(map[string]any{
		"session_id":    strings.TrimSpace(req.SessionID),
		"artist_weight": weight,
		"action":        strings.ToLower(strings.TrimSpace(req.Action)),
	})
}

func (r *Router) handleStatsSummary(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req StatsSummaryRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid stats.summary request: %w", err))
		}
	}
	summary, err := libStore.ComputeListeningStats(ctx, req.Period)
	if err != nil {
		return EncodeError(fmt.Errorf("stats.summary: %w", err))
	}
	return EncodeOK(summary)
}
