package app

import (
	"context"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// recordPlanContent captures the non-secret content identity of one downloaded
// track. Group/isolated and archive content is never eligible for provider
// warming, even when it has an info hash.
func recordPlanContent(plan *offlinePinPlan, spec library.OfflineTrackSpec, cand resolvers.StreamCandidate) {
	if plan == nil || plan.Content == nil {
		return
	}
	key := canonicalSpecKey(spec)
	hash := strings.ToLower(strings.TrimSpace(cand.InfoHash))
	if key == "" || len(hash) != 40 {
		return
	}
	if cand.Tier < resolvers.TierExternal {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(cand.Visibility), "PUBLIC_OPEN") {
		return
	}
	if cand.Delivery == resolvers.DeliveryArchive || cand.Delivery == resolvers.DeliveryYouTubeMusic {
		return
	}
	idx := int32(-1)
	if cand.FileIndex != nil {
		idx = *cand.FileIndex
	}
	plan.Content[key] = offlinePinContent{
		TrackKey: key, RecordingMBID: spec.RecordingMBID, Title: spec.Title,
		ArtistName: spec.ArtistName, AlbumTitle: spec.AlbumTitle,
		InfoHash: hash, InfoHashV2: strings.ToLower(strings.TrimSpace(cand.InfoHashV2Hex)),
		FileIndex: idx, FileName: strings.TrimSpace(cand.FileName), SizeBytes: cand.SizeBytes,
		Tier: cand.Tier, Visibility: cand.Visibility, Delivery: cand.Delivery,
		ReleaseTitle: firstNonEmpty(cand.ReleaseTitle, spec.AlbumTitle),
	}
}

type debridMappingGroup struct {
	albumKey     string
	albumMBID    string
	albumTitle   string
	artistName   string
	releaseTitle string
	infoHash     string
	infoHashV2   string
	files        []library.DebridContentFile
}

// recordCompletedDownloadMapping persists the album <-> Debrid content mapping
// for a completed/partial local download. It performs no network I/O; the warm
// coordinator decides later whether the provider may be asked to cache it.
func (r *Router) recordCompletedDownloadMapping(ctx context.Context, sess *library.DownloadSession, plan *offlinePinPlan, tracks []library.DownloadSessionTrack, state string, completed int) {
	if r == nil || r.debridContentStore == nil || sess == nil || plan == nil {
		return
	}
	if state != "completed" && state != "partial" {
		return
	}
	if completed <= 0 || len(plan.Content) == 0 {
		return
	}
	providerID := r.warmProviderFor(plan.Source.DebridProviderID)
	groups := make(map[string]*debridMappingGroup, 2)
	for _, tr := range tracks {
		if tr.State != "pinned" {
			continue
		}
		content, ok := plan.Content[tr.TrackKey]
		if !ok {
			continue
		}
		albumKey := ""
		if sess.ScopeType == library.OfflineScopeAlbum {
			albumKey = plan.Source.AlbumKey
			if albumKey == "" {
				albumKey = albumKeyFor(sess.AlbumMBID, sess.ArtistName, sess.Title)
			}
		} else {
			albumKey = library.CanonicalAlbumKey("", tr.ArtistName, tr.AlbumTitle)
		}
		if albumKey == "" || albumKey == "album:|" {
			continue
		}
		groupKey := albumKey + "|" + content.InfoHash
		group := groups[groupKey]
		if group == nil {
			group = &debridMappingGroup{
				albumKey:     albumKey,
				albumMBID:    sess.AlbumMBID,
				albumTitle:   firstNonEmpty(content.AlbumTitle, sess.Title),
				artistName:   firstNonEmpty(content.ArtistName, sess.ArtistName),
				releaseTitle: firstNonEmpty(content.ReleaseTitle, sess.SourceRelease),
				infoHash:     content.InfoHash,
				infoHashV2:   content.InfoHashV2,
			}
			groups[groupKey] = group
		}
		group.files = append(group.files, library.DebridContentFile{
			TrackKey:      tr.TrackKey,
			RecordingMBID: firstNonEmpty(tr.RecordingMBID, content.RecordingMBID),
			Title:         firstNonEmpty(tr.Title, content.Title),
			ArtistName:    firstNonEmpty(tr.ArtistName, content.ArtistName),
			AlbumTitle:    firstNonEmpty(tr.AlbumTitle, content.AlbumTitle),
			FileIndex:     content.FileIndex,
			FilePath:      content.FileName,
			SizeBytes:     content.SizeBytes,
			State:         library.DebridContentFileMapped,
		})
	}
	if len(groups) == 0 {
		return
	}
	sourceHadDebrid := plan.Source.Delivery == resolvers.DeliveryDebrid ||
		plan.Source.DebridStatus == resolvers.DebridStatusCached
	for _, group := range groups {
		mapping, err := r.debridContentStore.UpsertFromDownload(ctx, library.DebridContentMappingInput{
			AlbumKey: group.albumKey, AlbumMBID: group.albumMBID,
			AlbumTitle: group.albumTitle, ArtistName: group.artistName,
			ReleaseTitle: group.releaseTitle, ProviderID: providerID,
			InfoHash: group.infoHash, InfoHashV2: group.infoHashV2,
			SourceDownloadID: sess.SessionID, Files: group.files,
		})
		if err != nil {
			r.logger.Warn("debrid mapping: persist failed", "album_key", group.albumKey, "error", err)
			continue
		}
		if sourceHadDebrid && providerID != "" && providerID == plan.Source.DebridProviderID {
			_ = r.debridContentStore.SetState(ctx, mapping.MapID, library.DebridContentCached, "", nowUnix())
		}
		if r.debridWarm != nil {
			r.debridWarm.Enqueue(mapping.MapID)
		}
	}
}

// warmProviderFor chooses the provider a mapping should be recorded for. It
// never returns a provider that is not configured and cloud-capable. An empty
// result records a content-only mapping (Debrid disabled or no provider yet).
func (r *Router) warmProviderFor(sourceProviderID string) string {
	if r == nil || r.settingsStore == nil {
		return ""
	}
	settings := r.settingsStore.Get()
	if !settings.Debrid.Enabled {
		return ""
	}
	cloud := config.NormalizeCloud(settings.Debrid.Cloud)
	capable := r.cloudCapableProviderIDs()
	if len(capable) == 0 {
		return ""
	}
	sourceProviderID = strings.TrimSpace(sourceProviderID)
	preferred := ""
	if sourceProviderID != "" && containsProviderID(capable, sourceProviderID) {
		preferred = sourceProviderID
	}
	if cloud.CacheDownloadedTorrents {
		if preferred != "" && config.CloudWarmAllowed(cloud, preferred) {
			return preferred
		}
		for _, id := range cloud.CacheProviderIDs {
			if containsProviderID(capable, id) {
				return id
			}
		}
	}
	if preferred != "" {
		return preferred
	}
	return capable[0]
}
