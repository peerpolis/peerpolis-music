package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// WaitDiscographyTasks waits for all background discography mapping and
// sibling-album download tasks to complete. Primarily used in hermetic tests.
func (r *Router) WaitDiscographyTasks() {
	if r == nil {
		return
	}
	r.discographyWG.Wait()
}

func representativeCandidateForAlbumSource(src resolvers.AlbumSource) resolvers.StreamCandidate {
	for _, c := range src.TrackCandidates {
		if c.CandidateID != "" {
			if src.DebridStatus == resolvers.DebridStatusCached {
				c.DebridStatus = resolvers.DebridStatusCached
				c.DebridProviderID = src.DebridProviderID
				c.DebridProviderName = src.DebridProvider
				c.Delivery = resolvers.DeliveryDebrid
			}
			c.AllowedFileIndices = nil
			return c
		}
	}
	delivery := src.Delivery
	if src.DebridStatus == resolvers.DebridStatusCached {
		delivery = resolvers.DeliveryDebrid
	}
	return resolvers.StreamCandidate{
		Tier:               src.Tier,
		AvailabilityTier:   src.AvailabilityTier,
		Visibility:         src.Visibility,
		GroupID:            src.GroupID,
		GroupName:          src.GroupName,
		ProviderID:         src.ProviderID,
		ProviderKind:       src.ProviderKind,
		ProviderName:       src.ProviderName,
		InfoHash:           src.InfoHash,
		InfoHashV2Hex:      src.InfoHashV2,
		Delivery:           delivery,
		ReleaseTitle:       src.ReleaseTitle,
		Codec:              src.Codec,
		Seeders:            src.Seeders,
		DebridStatus:       src.DebridStatus,
		DebridProviderID:   src.DebridProviderID,
		DebridProviderName: src.DebridProvider,
	}
}

func (r *Router) loadCachedAlbumsForDiscography(ctx context.Context) []metadata.AlbumMeta {
	if r == nil || r.discographyStore == nil || r.db == nil {
		return nil
	}
	var out []metadata.AlbumMeta
	seen := make(map[string]bool)
	if rgIDs, err := r.discographyStore.ListCachedReleaseGroupIDs(ctx, 200); err == nil && len(rgIDs) > 0 {
		mbCacheOnly := metadata.NewMusicBrainzClient("", "", nil, library.NewMetadataCache(r.db))
		for _, id := range rgIDs {
			if ctx.Err() != nil {
				break
			}
			alb, err := mbCacheOnly.GetAlbum(ctx, id)
			if err != nil || alb == nil || len(alb.Tracks) == 0 {
				continue
			}
			seen[alb.ReleaseGroupMBID] = true
			out = append(out, *alb)
		}
	}
	if raws, err := r.discographyStore.ListCachedAlbumPayloads(ctx, 100); err == nil {
		for _, raw := range raws {
			var alb metadata.AlbumMeta
			if err := json.Unmarshal(raw, &alb); err != nil {
				continue
			}
			if len(alb.Tracks) == 0 || strings.TrimSpace(alb.Title) == "" || seen[alb.ReleaseGroupMBID] {
				continue
			}
			seen[alb.ReleaseGroupMBID] = true
			out = append(out, alb)
		}
	}
	return out
}

func (r *Router) discographyQualityProfile() string {
	if r != nil && r.settingsStore != nil {
		if q := strings.TrimSpace(r.settingsStore.Get().Playback.QualityProfile); q != "" {
			return q
		}
	}
	return resolvers.QualityLossless
}

func (r *Router) launchOpportunisticDiscographyMapping(sources []resolvers.AlbumSource, artistMBID, artistName string) {
	if r == nil || r.resolver == nil || r.discographyStore == nil || len(sources) == 0 {
		return
	}
	var targets []resolvers.AlbumSource
	for _, src := range sources {
		if src.IsDiscography && len(src.DiscographyFiles) > 0 {
			targets = append(targets, src)
		}
	}
	if len(targets) == 0 {
		return
	}
	r.mu.RLock()
	bgCtx := r.ctx
	r.mu.RUnlock()
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	r.discographyWG.Add(1)
	go func() {
		defer r.discographyWG.Done()
		if bgCtx.Err() != nil {
			return
		}
		cachedAlbums := r.loadCachedAlbumsForDiscography(bgCtx)
		if len(cachedAlbums) == 0 {
			return
		}
		quality := r.discographyQualityProfile()
		for _, src := range targets {
			if bgCtx.Err() != nil {
				return
			}
			_, _ = resolvers.MapDiscographyCatalog(bgCtx, r.resolver, nil, resolvers.DiscographyMapRequest{
				ArtistMBID:     artistMBID,
				ArtistName:     artistName,
				Primary:        representativeCandidateForAlbumSource(src),
				QualityProfile: quality,
				Files:          src.DiscographyFiles,
				CachedAlbums:   cachedAlbums,
				CachedOnly:     true,
			})
		}
	}()
}

func (r *Router) prepareFullDiscographyBatch(
	ctx context.Context,
	sess *sourceSession,
	source resolvers.AlbumSource,
	currentAlbumKey string,
	specs []library.OfflineTrackSpec,
) (*library.DiscographyBatch, []resolvers.DiscographyMappedAlbum, error) {
	if r == nil || r.discographyStore == nil || r.resolver == nil {
		return nil, nil, nil
	}
	artistMBID := ""
	artistName := ""
	if sess != nil {
		artistMBID = strings.TrimSpace(sess.ArtistMBID)
		artistName = strings.TrimSpace(sess.ArtistName)
		if artistName == "" && len(sess.Tracks) > 0 {
			artistName = strings.TrimSpace(sess.Tracks[0].ArtistName)
		}
		if artistMBID == "" && len(sess.Tracks) > 0 {
			artistMBID = strings.TrimSpace(sess.Tracks[0].ArtistMBID)
		}
	}
	if artistName == "" && len(specs) > 0 {
		artistName = strings.TrimSpace(specs[0].ArtistName)
	}

	files := source.DiscographyFiles
	if len(files) == 0 && strings.TrimSpace(source.InfoHash) != "" && r.daemonClient != nil && r.daemonClient.SupportsExternalStreams() {
		resp, err := r.daemonClient.InspectExternalTorrent(ctx, &pbv1.InspectExternalTorrentRequest{
			InfoHash:  source.InfoHash,
			AudioOnly: true,
		})
		if err == nil && resp != nil {
			files = resp.GetFiles()
		}
	}
	if len(files) == 0 {
		return nil, nil, nil
	}

	cachedAlbums := r.loadCachedAlbumsForDiscography(ctx)
	mapRes, err := resolvers.MapDiscographyCatalog(ctx, r.resolver, r.aggregator, resolvers.DiscographyMapRequest{
		ArtistMBID:     artistMBID,
		ArtistName:     artistName,
		Primary:        representativeCandidateForAlbumSource(source),
		QualityProfile: r.discographyQualityProfile(),
		Files:          files,
		CachedAlbums:   cachedAlbums,
	})
	if err != nil {
		return nil, nil, err
	}

	links := make([]library.DiscographyAlbumLink, 0, len(mapRes.MappedAlbums))
	for _, ma := range mapRes.MappedAlbums {
		state := "queued"
		if ma.AlbumKey == currentAlbumKey || (sess != nil && sess.AlbumMBID != "" && ma.Album.ReleaseGroupMBID == sess.AlbumMBID) {
			state = "downloading"
		}
		links = append(links, library.DiscographyAlbumLink{
			AlbumMBID:     ma.Album.ReleaseGroupMBID,
			AlbumKey:      ma.AlbumKey,
			AlbumTitle:    ma.Album.Title,
			ArtistMBID:    firstNonEmpty(ma.Album.ArtistMBID, artistMBID),
			ArtistName:    firstNonEmpty(ma.Album.ArtistName, artistName),
			MatchedFolder: ma.Outcome.MatchedFolder,
			MatchedTracks: len(ma.TrackCandidates),
			TotalTracks:   len(ma.Album.Tracks),
			State:         state,
		})
	}

	batchStatus := "downloading"
	if len(links) <= 1 {
		batchStatus = "mapped"
	}
	saved, err := r.discographyStore.SaveBatch(ctx, library.DiscographyBatch{
		InfoHash:      source.InfoHash,
		InfoHashV2:    source.InfoHashV2,
		SourceKey:     source.SourceKey,
		ReleaseTitle:  source.ReleaseTitle,
		ArtistMBID:    firstNonEmpty(mapRes.ArtistMBID, artistMBID),
		ArtistName:    firstNonEmpty(mapRes.ArtistName, artistName),
		DownloadScope: library.DiscographyScopeFullDiscography,
		TotalClusters: len(mapRes.Clusters),
		MappedAlbums:  len(links),
		MappedTracks:  mapRes.TotalMappedTracks,
		Status:        batchStatus,
	}, links)
	if err != nil {
		return nil, nil, err
	}
	return &saved, mapRes.MappedAlbums, nil
}

func (r *Router) launchFullDiscographySiblingDownloads(
	mgr *library.OfflinePinManager,
	resolver *resolvers.StreamResolver,
	libStore *library.LibraryStore,
	batch library.DiscographyBatch,
	currentScopeID string,
	currentAlbumKey string,
	source resolvers.AlbumSource,
	mapped []resolvers.DiscographyMappedAlbum,
) {
	if r == nil || mgr == nil || len(mapped) == 0 {
		return
	}
	r.mu.RLock()
	bgCtx := r.ctx
	r.mu.RUnlock()
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	r.discographyWG.Add(1)
	go func() {
		defer r.discographyWG.Done()
		anyFailed := false
		anyCompleted := false

		for _, alb := range mapped {
			if bgCtx.Err() != nil {
				break
			}
			if alb.AlbumKey == currentAlbumKey || (strings.TrimSpace(currentScopeID) != "" && strings.TrimSpace(alb.Album.ReleaseGroupMBID) == strings.TrimSpace(currentScopeID)) {
				continue
			}
			scopeID := firstNonEmpty(alb.Album.ReleaseGroupMBID, alb.AlbumKey)
			if scopeID == "" {
				continue
			}

			specs := make([]library.OfflineTrackSpec, 0, len(alb.Album.Tracks))
			var items []library.OfflinePinItem
			var unmatched []library.OfflineTrackSpec
			baseline := 0
			content := make(map[string]offlinePinContent, len(alb.TrackCandidates))

			for _, tr := range alb.Album.Tracks {
				spec := library.OfflineTrackSpec{
					TrackKey:      library.CanonicalTrackKey(tr.RecordingMBID, firstNonEmpty(tr.ArtistName, alb.Album.ArtistName, batch.ArtistName), tr.Title),
					RecordingMBID: strings.TrimSpace(tr.RecordingMBID),
					Title:         strings.TrimSpace(tr.Title),
					ArtistName:    firstNonEmpty(tr.ArtistName, alb.Album.ArtistName, batch.ArtistName),
					AlbumTitle:    firstNonEmpty(tr.AlbumTitle, alb.Album.Title),
					DurationMS:    tr.DurationMS,
				}
				specs = append(specs, spec)
				key := canonicalSpecKey(spec)

				if r.offlineStore != nil {
					if pin, found, err := r.offlineStore.GetPin(bgCtx, library.OfflineScopeAlbum, scopeID, key); err == nil && found && pin.Status == library.OfflineStatusPinned && strings.TrimSpace(pin.LocalPath) != "" && !pinMissingFromLibrary(pin) {
						baseline++
						continue
					}
				}

				cand, ok := alb.TrackCandidates[key]
				if !ok || cand.CandidateID == "" {
					unmatched = append(unmatched, spec)
					continue
				}
				if source.DebridStatus == resolvers.DebridStatusCached {
					cand.DebridStatus = resolvers.DebridStatusCached
					cand.DebridProviderID = source.DebridProviderID
					cand.DebridProviderName = source.DebridProvider
					cand.Delivery = resolvers.DeliveryDebrid
				}
				items = append(items, library.OfflinePinItem{
					Spec:   spec,
					Opener: r.openerForCandidate(resolver, cand, spec),
				})
				content[key] = offlinePinContent{
					TrackKey: key, RecordingMBID: spec.RecordingMBID, Title: spec.Title,
					ArtistName: spec.ArtistName, AlbumTitle: spec.AlbumTitle,
					InfoHash: source.InfoHash, InfoHashV2: source.InfoHashV2,
					Tier: source.Tier, Visibility: source.Visibility, Delivery: cand.Delivery,
					ReleaseTitle: source.ReleaseTitle,
				}
			}

			if len(items) == 0 {
				if r.discographyStore != nil {
					_ = r.discographyStore.UpdateAlbumLinkState(bgCtx, batch.BatchID, alb.AlbumKey, "", "completed")
				}
				anyCompleted = true
				continue
			}

			if r.discographyStore != nil {
				_ = r.discographyStore.UpdateAlbumLinkState(bgCtx, batch.BatchID, alb.AlbumKey, "", "downloading")
			}

			plan := &offlinePinPlan{
				Specs:     specs,
				Items:     items,
				Unmatched: unmatched,
				Total:     len(specs),
				Baseline:  baseline,
				Content:   content,
				Source: offlinePinSourceInfo{
					SourceID: source.SourceID, AlbumKey: alb.AlbumKey, ReleaseTitle: source.ReleaseTitle,
					Visibility: source.Visibility, Tier: source.Tier, Provider: source.ProviderName,
					ProviderKind: source.ProviderKind, ProviderName: source.ProviderName,
					InfoHash: source.InfoHash, InfoHashV2: source.InfoHashV2,
					DebridStatus: source.DebridStatus, DebridProviderID: source.DebridProviderID,
					DebridProviderName: source.DebridProvider,
					Delivery:           source.Delivery, GroupID: source.GroupID, GroupName: source.GroupName,
				},
				MatchedCount: len(items),
			}
			title, subtitle := downloadSessionTitle(bgCtx, libStore, library.OfflineScopeAlbum, scopeID, specs)
			if strings.TrimSpace(title) == "" {
				title = alb.Album.Title
			}
			if strings.TrimSpace(subtitle) == "" {
				subtitle = firstNonEmpty(alb.Album.ArtistName, batch.ArtistName)
			}
			sess, _ := r.createDownloadSession(bgCtx, OfflinePinRequest{
				ScopeType: library.OfflineScopeAlbum,
				ScopeID:   scopeID,
			}, plan, title, subtitle)

			pinCtx := bgCtx
			downloadID := ""
			if sess != nil {
				downloadID = sess.SessionID
				pinCtx = withParentDownloadSession(bgCtx, sess.SessionID)
			}

			res, err := mgr.PinItemsWithOptions(pinCtx, library.OfflineScopeAlbum, scopeID, items, library.OfflinePinOptions{
				ExpectedTotalTracks: len(specs),
				CompletedBaseline:   baseline,
				UnmatchedTracks:     len(unmatched),
			})
			linkState := "completed"
			if err != nil {
				linkState = "failed"
				anyFailed = true
				if sess != nil {
					r.finalizeDownloadSession(bgCtx, sess, plan, library.PinResult{Message: "Download failed."})
				}
			} else {
				if sess != nil {
					r.finalizeDownloadSession(bgCtx, sess, plan, res)
				}
				if res.ErrorCount > 0 || len(unmatched) > 0 {
					linkState = "partial"
				}
				anyCompleted = true
			}
			if r.discographyStore != nil {
				_ = r.discographyStore.UpdateAlbumLinkState(bgCtx, batch.BatchID, alb.AlbumKey, downloadID, linkState)
			}
			_ = r.Emit("discography.updated", map[string]any{
				"batch_id":    batch.BatchID,
				"album_mbid":  alb.Album.ReleaseGroupMBID,
				"album_key":   alb.AlbumKey,
				"album_title": alb.Album.Title,
				"download_id": downloadID,
				"state":       linkState,
			})
		}

		finalStatus := "completed"
		if anyFailed && anyCompleted {
			finalStatus = "partial"
		} else if anyFailed && !anyCompleted {
			finalStatus = "failed"
		} else if bgCtx.Err() != nil {
			finalStatus = "partial"
		}
		if r.discographyStore != nil {
			_ = r.discographyStore.UpdateBatchStatus(bgCtx, batch.BatchID, finalStatus)
		}
		_ = r.Emit("discography.updated", map[string]any{
			"batch_id": batch.BatchID,
			"status":   finalStatus,
			"phase":    "complete",
		})
	}()
}

type discographyStatusRequest struct {
	BatchID  string `json:"batch_id,omitempty"`
	InfoHash string `json:"info_hash,omitempty"`
}

func (r *Router) handleDiscographyStatus(ctx context.Context, reqJSON []byte) []byte {
	if r == nil || r.discographyStore == nil {
		return EncodeErrorCode("unavailable", errors.New("Discography store is not initialized."))
	}
	var req discographyStatusRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid discography.status request: %w", err))
		}
	}
	if strings.TrimSpace(req.BatchID) != "" {
		batch, links, err := r.discographyStore.GetBatch(ctx, req.BatchID)
		if err != nil {
			return EncodeErrorCode("not_found", err)
		}
		return EncodeOK(map[string]any{
			"batch": batch,
			"links": links,
		})
	}
	if strings.TrimSpace(req.InfoHash) != "" {
		batches, err := r.discographyStore.ListBatchesByInfoHash(ctx, req.InfoHash, 20)
		if err != nil {
			return EncodeErrorCode("internal", err)
		}
		return EncodeOK(map[string]any{
			"batches": batches,
		})
	}
	return EncodeErrorCode("invalid_argument", errors.New("discography.status requires batch_id or info_hash."))
}

type discographyListRequest struct {
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func discographyBatchCounts(batches []library.DiscographyBatch) map[string]int {
	counts := map[string]int{
		"total":       len(batches),
		"downloading": 0,
		"completed":   0,
		"partial":     0,
		"failed":      0,
		"mapped":      0,
	}
	for _, b := range batches {
		switch strings.ToLower(strings.TrimSpace(b.Status)) {
		case "downloading":
			counts["downloading"]++
		case "completed":
			counts["completed"]++
		case "partial":
			counts["partial"]++
		case "failed":
			counts["failed"]++
		default:
			counts["mapped"]++
		}
	}
	return counts
}

func (r *Router) handleDiscographyList(ctx context.Context, reqJSON []byte) []byte {
	if r == nil || r.discographyStore == nil {
		return EncodeErrorCode("unavailable", errors.New("Discography store is not initialized."))
	}
	var req discographyListRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid discography.list request: %w", err))
		}
	}
	allBatches, err := r.discographyStore.ListBatches(ctx, "", 100)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	if allBatches == nil {
		allBatches = []library.DiscographyBatch{}
	}
	counts := discographyBatchCounts(allBatches)
	filtered := allBatches
	if st := strings.ToLower(strings.TrimSpace(req.Status)); st != "" {
		filtered = make([]library.DiscographyBatch, 0, len(allBatches))
		for _, b := range allBatches {
			if strings.ToLower(strings.TrimSpace(b.Status)) == st {
				filtered = append(filtered, b)
			}
		}
	}
	if req.Limit > 0 && len(filtered) > req.Limit {
		filtered = filtered[:req.Limit]
	}
	return EncodeOK(map[string]any{
		"batches": filtered,
		"counts":  counts,
	})
}

func (r *Router) handleDiscographyClearFinished(ctx context.Context) []byte {
	if r == nil || r.discographyStore == nil {
		return EncodeErrorCode("unavailable", errors.New("Discography store is not initialized."))
	}
	deleted, err := r.discographyStore.DeleteFinishedBatches(ctx)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	rem, err := r.discographyStore.ListBatches(ctx, "", 100)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	if rem == nil {
		rem = []library.DiscographyBatch{}
	}
	_ = r.Emit("discography.updated", map[string]any{
		"phase":   "cleared",
		"deleted": deleted,
	})
	return EncodeOK(map[string]any{
		"deleted": deleted,
		"batches": rem,
		"counts":  discographyBatchCounts(rem),
	})
}

type trackSourceCacheClearRequest struct {
	SourceKind string `json:"source_kind,omitempty"`
	ProviderID string `json:"provider_id,omitempty"`
}

func (r *Router) handleTrackSourceCacheStats(ctx context.Context) []byte {
	if r == nil || r.trackSourceCache == nil {
		return EncodeOK(map[string]any{
			"stats": library.TrackSourceStats{BySourceKind: map[string]int{}},
		})
	}
	stats, err := r.trackSourceCache.Stats(ctx)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	return EncodeOK(map[string]any{
		"stats": stats,
	})
}

func (r *Router) handleTrackSourceCacheClear(ctx context.Context, reqJSON []byte) []byte {
	if r == nil || r.trackSourceCache == nil {
		return EncodeErrorCode("unavailable", errors.New("Track source cache is not initialized."))
	}
	var req trackSourceCacheClearRequest
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid cache.trackSources.clear request: %w", err))
		}
	}
	deleted, err := r.trackSourceCache.InvalidateByFilter(ctx, req.SourceKind, req.ProviderID)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	stats, err := r.trackSourceCache.Stats(ctx)
	if err != nil {
		return EncodeErrorCode("internal", err)
	}
	return EncodeOK(map[string]any{
		"deleted": deleted,
		"stats":   stats,
	})
}
