package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func (r *Router) activeRegistryNow() time.Time {
	if r != nil && r.activeDownloads != nil && r.activeDownloads.Now != nil {
		return r.activeDownloads.Now()
	}
	return time.Now().UTC()
}

func (r *Router) hasCompletedOfflinePin(ctx context.Context, track metadata.TrackMeta) bool {
	if r == nil || r.offlineStore == nil {
		return false
	}
	key := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	pin, ok, err := r.offlineStore.FindPinnedTrack(ctx, key, track.RecordingMBID, track.ArtistName, track.Title)
	if err != nil || !ok || pin == nil {
		return false
	}
	return pin.Status == library.OfflineStatusPinned && strings.TrimSpace(pin.LocalPath) != "" && !pinMissingFromLibrary(*pin)
}

func (r *Router) temporaryPreviewResult(
	ctx context.Context,
	resolver *resolvers.StreamResolver,
	track metadata.TrackMeta,
	token string,
	budgets sourceBudgetPlan,
	startedAt time.Time,
) (*resolvers.ResolveResult, error) {
	if resolver == nil {
		return nil, resolvers.ErrTemporaryPreviewUnavailable
	}
	cand, err := resolver.ResolveTemporaryYouTubePreview(ctx, track)
	if err != nil || cand == nil {
		return nil, resolvers.ErrTemporaryPreviewUnavailable
	}
	best := *cand
	res := &resolvers.ResolveResult{
		Best:                   &best,
		Candidates:             []resolvers.StreamCandidate{best},
		ExternalAvailable:      true,
		ExternalQueried:        false,
		Complete:               true,
		StopReason:             resolvers.ResolveStopComplete,
		ResolveToken:           token,
		MaxSilenceMS:           budgets.MaxSilence.Milliseconds(),
		YouTubeQueried:         true,
		YouTubeCapabilityState: "ready",
		LocalPlayable:          true,
		TimingsMS: map[string]int64{
			"local": time.Since(startedAt).Milliseconds(),
			"total": time.Since(startedAt).Milliseconds(),
		},
	}
	res.DeadlineMS = budgets.TrackTotal.Milliseconds()
	return res, nil
}

func (r *Router) attachActiveAlbumDownloadResult(
	ctx context.Context,
	track metadata.TrackMeta,
	entry *ActiveTrackDownload,
	token string,
	budgets sourceBudgetPlan,
	startedAt time.Time,
) (*resolvers.ResolveResult, error) {
	if entry == nil {
		return nil, library.ErrOfflineNoSource
	}
	if strings.TrimSpace(entry.StreamURL) == "" && entry.Opener != nil {
		spec := library.OfflineTrackSpec{
			TrackKey:      entry.TrackKey,
			RecordingMBID: entry.RecordingMBID,
			Title:         entry.Title,
			ArtistName:    entry.ArtistName,
			AlbumTitle:    entry.AlbumTitle,
		}
		src, err := entry.Opener(ctx, spec)
		if err != nil {
			return nil, err
		}
		if src != nil {
			if strings.TrimSpace(entry.StreamURL) == "" {
				entry.StreamURL = strings.TrimSpace(src.StreamURL)
			}
			if strings.TrimSpace(entry.TransferID) == "" {
				entry.TransferID = strings.TrimSpace(src.TransferID)
			}
			if strings.TrimSpace(entry.ContentID) == "" {
				entry.ContentID = strings.TrimSpace(src.ContentID)
			}
			if strings.TrimSpace(entry.PiecesRoot) == "" {
				entry.PiecesRoot = strings.TrimSpace(src.PiecesRoot)
			}
			if strings.TrimSpace(entry.MimeType) == "" {
				entry.MimeType = strings.TrimSpace(src.MimeType)
			}
			if strings.TrimSpace(entry.Codec) == "" {
				entry.Codec = strings.ToUpper(strings.TrimSpace(src.Codec))
			}
			if strings.TrimSpace(entry.FileName) == "" {
				entry.FileName = strings.TrimSpace(src.FileName)
			}
			if entry.SizeBytes == 0 {
				entry.SizeBytes = src.SizeBytes
			}
			if entry.Tier <= 0 {
				entry.Tier = src.Tier
			}
		}
		// Pull the freshest snapshot after the single-flight opener completed so
		// we return the same updated source metadata.
		if latest, ok := r.activeDownloads.LookupTrack(track); ok && latest != nil {
			entry = latest
		}
	}
	if strings.TrimSpace(entry.StreamURL) == "" {
		return nil, library.ErrOfflineNoSource
	}
	if !r.isTrustedStreamURL(entry.StreamURL) {
		return nil, library.ErrOfflineUnsafeURL
	}
	tier := entry.Tier
	if tier <= 0 {
		tier = resolvers.TierExternal
	}
	availability := metadata.AvailabilityExternal
	if tier == resolvers.TierLocal {
		availability = metadata.AvailabilityLocal
	}
	visibility := strings.TrimSpace(entry.Visibility)
	if visibility == "" {
		visibility = "PUBLIC_OPEN"
	}
	label := strings.TrimSpace(entry.ReleaseTitle)
	if label == "" {
		label = "Album download"
	}
	providerKind := strings.TrimSpace(entry.ProviderKind)
	providerName := strings.TrimSpace(entry.ProviderName)
	delivery := strings.TrimSpace(entry.Delivery)
	if providerKind == "" {
		switch {
		case strings.EqualFold(delivery, resolvers.DeliveryYouTubeMusic) || entry.SourceIsYouTube:
			providerKind, delivery = "youtube_music", resolvers.DeliveryYouTubeMusic
		case entry.DebridProviderName != "" || strings.EqualFold(delivery, resolvers.DeliveryDebrid):
			providerKind, delivery = "debrid", resolvers.DeliveryDebrid
		case strings.EqualFold(delivery, resolvers.DeliveryArchive):
			providerKind = "archive_org"
		case entry.InfoHash != "" || entry.InfoHashV2 != "":
			providerKind, delivery = "torznab", resolvers.DeliverySwarm
		default:
			providerKind = "album_download"
		}
	}
	if providerName == "" || library.IsGenericProvenanceName(providerName) {
		switch providerKind {
		case "youtube_music":
			providerName = "YouTube Music"
		case "archive_org":
			providerName = "Internet Archive"
		case "debrid":
			providerName = firstNonEmpty(entry.DebridProviderName, "Debrid")
		case "peerpolis":
			providerName = firstNonEmpty(entry.GroupID, "PeerPolis Group")
		default:
			providerName = label
		}
	}
	releaseTitle := strings.TrimSpace(entry.ReleaseTitle)
	cand := resolvers.StreamCandidate{
		CandidateID:          "active-album:" + entry.ScopeKey + ":" + entry.TrackKey,
		Tier:                 tier,
		AvailabilityTier:     availability,
		SourceLabel:          label,
		ProviderKind:         providerKind,
		ProviderName:         providerName,
		Delivery:             delivery,
		DebridProviderName:   entry.DebridProviderName,
		GroupID:              entry.GroupID,
		GroupName:            firstNonEmpty(entry.GroupID, entry.GroupName),
		Visibility:           visibility,
		InfoHash:             entry.InfoHash,
		InfoHashV2Hex:        entry.InfoHashV2,
		ContentID:            entry.ContentID,
		PiecesRoot:           entry.PiecesRoot,
		FileIndex:            activeFileIndexPtr(entry.FileIndex),
		StreamURL:            strings.TrimSpace(entry.StreamURL),
		ReleaseTitle:         releaseTitle,
		FileName:             entry.FileName,
		MimeType:             entry.MimeType,
		Codec:                entry.Codec,
		SizeBytes:            entry.SizeBytes,
		Complete:             false,
		ActiveAlbumDownload:  true,
		SameSourceAsDownload: true,
		TransferID:           entry.TransferID,
		Score:                100,
	}
	best := cand
	res := &resolvers.ResolveResult{
		Best:                    &best,
		Candidates:              []resolvers.StreamCandidate{cand},
		LocalPlayable:           true,
		ExternalAvailable:       false,
		ExternalQueried:         false,
		ExternalAutoDecision:    "skipped_active_album_download",
		Complete:                true,
		StopReason:              resolvers.ResolveStopComplete,
		ResolveToken:            token,
		MaxSilenceMS:            budgets.MaxSilence.Milliseconds(),
		DeadlineMS:              budgets.TrackTotal.Milliseconds(),
		EffectiveQualityProfile: "",
		TimingsMS: map[string]int64{
			"local": time.Since(startedAt).Milliseconds(),
			"total": time.Since(startedAt).Milliseconds(),
		},
	}
	return res, nil
}

func activeFileIndexPtr(index int) *int32 {
	if index < 0 {
		return nil
	}
	v := int32(index)
	return &v
}

// handleActiveAlbumDownloadResolve implements the UI M88 resolution precedence
// before external search: slow active download -> ephemeral YouTube preview
// (fallback: attach), otherwise attach directly to the active album source.
func (r *Router) handleActiveAlbumDownloadResolve(
	ctx context.Context,
	resolver *resolvers.StreamResolver,
	track metadata.TrackMeta,
	trackKey string,
	opts resolvers.ResolveOptions,
	token string,
	budgets sourceBudgetPlan,
) []byte {
	if r == nil || r.activeDownloads == nil || resolver == nil {
		return nil
	}
	startedAt := time.Now()
	if r.hasCompletedOfflinePin(ctx, track) {
		return nil
	}
	entry, hasEntry := r.activeDownloads.LookupTrack(track)
	now := r.activeRegistryNow()
	slow := hasEntry && entry != nil && !entry.SourceIsYouTube && r.activeDownloads.IsTrackDownloadSlow(entry, now)
	wantPreview := opts.TemporaryPreviewFallback || slow
	if wantPreview && (!hasEntry || (entry != nil && !entry.SourceIsYouTube)) {
		if previewRes, err := r.temporaryPreviewResult(ctx, resolver, track, token, budgets, startedAt); err == nil && previewRes != nil {
			if r.candidateCache != nil && trackKey != "" {
				r.candidateCache.Put(*previewRes.Best, trackKey)
			}
			return EncodeOK(previewRes)
		}
		// YouTube disabled/unavailable: fall through and attach to the active
		// album download candidate so playback never dead-ends.
	}
	if !hasEntry || entry == nil {
		return nil
	}
	if opts.IncludeExternal != nil || opts.ForceYouTube {
		return nil
	}
	if r.hasCompletedOfflinePin(ctx, track) {
		return nil
	}
	attachRes, err := r.attachActiveAlbumDownloadResult(ctx, track, entry, token, budgets, startedAt)
	if err != nil || attachRes == nil {
		return nil
	}
	if r.candidateCache != nil && trackKey != "" {
		r.candidateCache.Put(*attachRes.Best, trackKey)
	}
	return EncodeOK(attachRes)
}

// registerActiveOfflineAlbumDownload registers a user-initiated album offline
// pin job and returns wrapped items plus a cleanup func. Non-album scopes are
// returned unchanged.
func (r *Router) registerActiveOfflineAlbumDownload(
	scopeType, scopeID string,
	specs []library.OfflineTrackSpec,
	items []library.OfflinePinItem,
	source offlinePinSourceInfo,
) ([]library.OfflinePinItem, func()) {
	if r == nil || r.activeDownloads == nil ||
		strings.ToLower(strings.TrimSpace(scopeType)) != library.OfflineScopeAlbum ||
		strings.TrimSpace(scopeID) == "" {
		return items, func() {}
	}
	artist := ""
	album := ""
	for _, spec := range specs {
		if artist == "" {
			artist = strings.TrimSpace(spec.ArtistName)
		}
		if album == "" {
			album = strings.TrimSpace(spec.AlbumTitle)
		}
		if artist != "" && album != "" {
			break
		}
	}
	for _, item := range items {
		if artist == "" {
			artist = strings.TrimSpace(item.Spec.ArtistName)
		}
		if album == "" {
			album = strings.TrimSpace(item.Spec.AlbumTitle)
		}
	}
	albumKey := strings.TrimSpace(source.AlbumKey)
	if albumKey == "" {
		albumKey = library.CanonicalAlbumKey(scopeID, artist, album)
	}
	scopeKey := library.OfflineScopeKey(library.OfflineScopeAlbum, scopeID, "")
	sourceIsYouTube := strings.EqualFold(strings.TrimSpace(source.Delivery), resolvers.DeliveryYouTubeMusic)
	wrapped := r.activeDownloads.RegisterAlbum(ActiveAlbumDownload{
		AlbumKey:           albumKey,
		AlbumMBID:          strings.TrimSpace(scopeID),
		ScopeKey:           scopeKey,
		ScopeType:          library.OfflineScopeAlbum,
		ScopeID:            strings.TrimSpace(scopeID),
		ArtistName:         artist,
		AlbumTitle:         album,
		Engine:             ActiveDownloadEngineOfflinePin,
		SourceIsYouTube:    sourceIsYouTube,
		InfoHash:           strings.TrimSpace(source.InfoHash),
		InfoHashV2:         strings.TrimSpace(source.InfoHashV2),
		Visibility:         strings.TrimSpace(source.Visibility),
		ReleaseTitle:       strings.TrimSpace(source.ReleaseTitle),
		Tier:               source.Tier,
		ProviderKind:       strings.TrimSpace(source.ProviderKind),
		ProviderName:       firstNonEmpty(source.ProviderName, source.Provider),
		Delivery:           strings.TrimSpace(source.Delivery),
		DebridProviderName: firstNonEmpty(source.DebridProviderName, source.DebridProviderID),
	}, items)
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			r.activeDownloads.UnregisterScope(scopeKey)
		})
	}
	return wrapped, cleanup
}

func (r *Router) syncActiveDebridCloudJob(job library.DebridCloudJob) {
	if r == nil || r.activeDownloads == nil {
		return
	}
	jobID := strings.TrimSpace(job.JobID)
	if jobID == "" {
		return
	}
	scopeKey := "debrid_cloud:" + jobID
	status := strings.ToLower(strings.TrimSpace(job.Status))
	handoff := strings.ToLower(strings.TrimSpace(job.HandoffState))
	active := strings.TrimSpace(job.AlbumMBID) != "" &&
		(status == library.DebridCloudQueued || status == library.DebridCloudDownloading ||
			(status == library.DebridCloudReady &&
				(handoff == library.DebridCloudHandoffQueued || handoff == library.DebridCloudHandoffRunning)))
	if !active {
		r.activeDownloads.UnregisterScope(scopeKey)
		return
	}
	if r.activeDownloads.ScopeRegistered(scopeKey) {
		return
	}
	albumKey := strings.TrimSpace(job.AlbumKey)
	if albumKey == "" {
		albumKey = library.CanonicalAlbumKey(job.AlbumMBID, job.ArtistName, job.AlbumTitle)
	}
	r.activeDownloads.RegisterDebridCloudAlbum(ActiveAlbumDownload{
		AlbumKey:           albumKey,
		AlbumMBID:          strings.TrimSpace(job.AlbumMBID),
		ScopeKey:           scopeKey,
		ScopeType:          library.OfflineScopeAlbum,
		ScopeID:            strings.TrimSpace(job.AlbumMBID),
		ArtistName:         job.ArtistName,
		AlbumTitle:         job.AlbumTitle,
		JobID:              jobID,
		InfoHash:           strings.TrimSpace(job.InfoHash),
		InfoHashV2:         strings.TrimSpace(job.InfoHashV2),
		ProviderKind:       "debrid",
		ProviderName:       firstNonEmpty(job.ProviderID, "Debrid"),
		Delivery:           "debrid",
		DebridProviderName: strings.TrimSpace(job.ProviderID),
	}, job.Tracklist)
}

func (r *Router) onDebridCloudEvent(payload any) {
	if r == nil {
		return
	}
	event := ""
	jobID := ""
	switch v := payload.(type) {
	case map[string]any:
		event, _ = v["event"].(string)
		jobID, _ = v["job_id"].(string)
	case map[string]string:
		event = v["event"]
		jobID = v["job_id"]
	}
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return
	}
	store := r.debridCloudStore
	if store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		job, err := store.Get(ctx, jobID)
		cancel()
		if err == nil {
			r.syncActiveDebridCloudJob(job)
			return
		}
	}
	switch strings.ToLower(strings.TrimSpace(event)) {
	case "error", "canceled", "deleted", "handoff":
		if r.activeDownloads != nil {
			r.activeDownloads.UnregisterScope("debrid_cloud:" + jobID)
		}
	}
}
