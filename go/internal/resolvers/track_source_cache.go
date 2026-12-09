package resolvers

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const containerExpandCooldown = 10 * time.Minute

// SetTrackSourceCache attaches the durable per-track container locator cache (UI M50).
func (r *StreamResolver) SetTrackSourceCache(cache *library.TrackSourceCache) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.trackSourceCache = cache
	r.mu.Unlock()
}

// SetAlbumTracksLookup attaches a local album-tracklist lookup function so
// single-track plays on Archive.org or multi-file torrents can match and cache
// sibling album tracks opportunistically without repeating container searches.
func (r *StreamResolver) SetAlbumTracksLookup(fn func(ctx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.albumTracksLookup = fn
	r.mu.Unlock()
}

// TrackSourceCache returns the attached cache, or nil if disabled/unset.
func (r *StreamResolver) TrackSourceCache() *library.TrackSourceCache {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	cache := r.trackSourceCache
	r.mu.RUnlock()
	return cache
}

// WaitTrackSourceExpansion waits for any background container sibling
// expansion goroutines to finish (used cleanly by tests and shutdown hooks).
func (r *StreamResolver) WaitTrackSourceExpansion() {
	if r == nil {
		return
	}
	r.expandWG.Wait()
}

func (r *StreamResolver) albumTracksLookupSnapshot() func(ctx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta {
	r.mu.RLock()
	fn := r.albumTracksLookup
	r.mu.RUnlock()
	return fn
}

func buildCacheSourceKey(c StreamCandidate) string {
	kind := ClassifyCandidateSourceKind(c)
	switch kind {
	case SourceKindYouTubeMusic:
		if id := strings.TrimSpace(c.YouTubeVideoID); id != "" {
			return "yt:" + id
		}
	case SourceKindArchive:
		if id := strings.TrimSpace(c.ArchiveIdentifier); id != "" && strings.TrimSpace(c.ArchiveFileName) != "" {
			return "archive:" + id + ":" + strings.TrimSpace(c.ArchiveFileName)
		}
	case SourceKindDebridCached:
		if ih := normalizeInfoHash(c.InfoHash); ih != "" && c.FileIndex != nil {
			pid := strings.TrimSpace(c.DebridProviderID)
			return fmt.Sprintf("debrid:%s:%s:%d", pid, ih, *c.FileIndex)
		}
	case SourceKindPublicSwarm:
		if ih := normalizeInfoHash(c.InfoHash); ih != "" && c.FileIndex != nil {
			return fmt.Sprintf("swarm:%s:%d", ih, *c.FileIndex)
		}
	case SourceKindPeerPolisGroup:
		if c.GroupID != "" && normalizeInfoHash(c.InfoHash) != "" {
			idx := int32(-1)
			if c.FileIndex != nil {
				idx = *c.FileIndex
			}
			return fmt.Sprintf("pool:%s:%s:%d", strings.TrimSpace(c.GroupID), normalizeInfoHash(c.InfoHash), idx)
		}
	}
	return ""
}

func trackSourceEntryFromCandidate(track metadata.TrackMeta, albumKey string, cand StreamCandidate) (library.TrackSourceEntry, bool) {
	kind := ClassifyCandidateSourceKind(cand)
	if kind == SourceKindLocal {
		return library.TrackSourceEntry{}, false
	}
	sourceKey := buildCacheSourceKey(cand)
	if sourceKey == "" {
		return library.TrackSourceEntry{}, false
	}
	trackKey := library.TrackSourceCanonicalKey(track.RecordingMBID, track.ArtistName, track.Title)
	normKey := library.TrackSourceNormalizedKey(track.ArtistName, track.Title)
	if trackKey == "" {
		return library.TrackSourceEntry{}, false
	}

	fileIdx := int32(-1)
	if cand.FileIndex != nil {
		fileIdx = *cand.FileIndex
	}
	if (kind == SourceKindDebridCached || kind == SourceKindPublicSwarm) && fileIdx < 0 {
		// Require concrete track->file resolution before caching torrent/debrid entries.
		return library.TrackSourceEntry{}, false
	}

	return library.TrackSourceEntry{
		TrackKey:             trackKey,
		NormKey:              normKey,
		RecordingMBID:        strings.TrimSpace(track.RecordingMBID),
		AlbumKey:             albumKey,
		AlbumMBID:            strings.TrimSpace(track.AlbumMBID),
		SourceKind:           kind,
		SourceKey:            sourceKey,
		ProviderID:           strings.TrimSpace(cand.ProviderID),
		ProviderKind:         strings.TrimSpace(cand.ProviderKind),
		ProviderName:         strings.TrimSpace(cand.ProviderName),
		Delivery:             strings.TrimSpace(cand.Delivery),
		Tier:                 cand.Tier,
		Visibility:           strings.TrimSpace(cand.Visibility),
		GroupID:              strings.TrimSpace(cand.GroupID),
		GroupName:            strings.TrimSpace(cand.GroupName),
		YouTubeVideoID:       strings.TrimSpace(cand.YouTubeVideoID),
		YouTubeAlbumID:       strings.TrimSpace(cand.YouTubeAlbumID),
		YouTubeVideoType:     strings.TrimSpace(cand.YouTubeVideoType),
		YouTubeOfficialAlbum: cand.YouTubeOfficialAlbum,
		ArchiveIdentifier:    strings.TrimSpace(cand.ArchiveIdentifier),
		ArchiveFileName:      strings.TrimSpace(cand.ArchiveFileName),
		ArchiveTransport:     strings.TrimSpace(cand.ArchiveTransport),
		ArchiveSeedable:      cand.ArchiveSeedable,
		InfoHash:             normalizeInfoHash(cand.InfoHash),
		InfoHashV2:           strings.ToLower(strings.TrimSpace(cand.InfoHashV2Hex)),
		PiecesRoot:           strings.ToLower(strings.TrimSpace(cand.PiecesRoot)),
		FileIndex:            fileIdx,
		FileName:             strings.TrimSpace(cand.FileName),
		ReleaseTitle:         strings.TrimSpace(cand.ReleaseTitle),
		DebridProviderID:     strings.TrimSpace(cand.DebridProviderID),
		DebridProviderName:   strings.TrimSpace(cand.DebridProviderName),
		DebridProviderKind:   strings.TrimSpace(cand.DebridProviderKind),
		Codec:                strings.TrimSpace(cand.Codec),
		MimeType:             strings.TrimSpace(cand.MimeType),
		BitrateKbps:          cand.BitrateKbps,
		SampleRateHz:         cand.SampleRateHz,
		BitDepth:             cand.BitDepth,
		Channels:             cand.Channels,
		QualityProbed:        cand.QualityProbed,
		SizeBytes:            cand.SizeBytes,
		Seeders:              cand.Seeders,
		Score:                cand.Score,
	}, true
}

func candidateFromTrackSourceEntry(e library.TrackSourceEntry) StreamCandidate {
	cand := StreamCandidate{
		CandidateID:          "cache:" + e.SourceKey,
		Tier:                 e.Tier,
		AvailabilityTier:     metadata.AvailabilityExternal,
		SourceLabel:          firstNonEmpty(e.ProviderName, e.GroupName, "Cached Source"),
		ProviderID:           e.ProviderID,
		ProviderKind:         e.ProviderKind,
		ProviderName:         e.ProviderName,
		Delivery:             e.Delivery,
		Visibility:           e.Visibility,
		GroupID:              e.GroupID,
		GroupName:            e.GroupName,
		InfoHash:             e.InfoHash,
		InfoHashV2Hex:        e.InfoHashV2,
		PiecesRoot:           e.PiecesRoot,
		FileName:             e.FileName,
		ReleaseTitle:         e.ReleaseTitle,
		Codec:                e.Codec,
		MimeType:             e.MimeType,
		BitrateKbps:          e.BitrateKbps,
		SampleRateHz:         e.SampleRateHz,
		BitDepth:             e.BitDepth,
		Channels:             e.Channels,
		QualityProbed:        e.QualityProbed,
		SizeBytes:            e.SizeBytes,
		Seeders:              e.Seeders,
		Score:                e.Score,
		DebridProviderID:     e.DebridProviderID,
		DebridProviderName:   e.DebridProviderName,
		DebridProviderKind:   e.DebridProviderKind,
		ArchiveIdentifier:    e.ArchiveIdentifier,
		ArchiveFileName:      e.ArchiveFileName,
		ArchiveTransport:     e.ArchiveTransport,
		ArchiveSeedable:      e.ArchiveSeedable,
		YouTubeVideoID:       e.YouTubeVideoID,
		YouTubeAlbumID:       e.YouTubeAlbumID,
		YouTubeVideoType:     e.YouTubeVideoType,
		YouTubeOfficialAlbum: e.YouTubeOfficialAlbum,
		Usable:               true,
		UsabilityState:       UsabilityStateUsable,
		SourceCacheHit:       true,
		SourceCacheKey:       e.SourceKey,
	}
	if cand.Tier == 0 {
		cand.Tier = TierExternal
	}
	if e.FileIndex >= 0 {
		idx := e.FileIndex
		cand.FileIndex = &idx
	}
	switch e.SourceKind {
	case SourceKindPeerPolisGroup:
		if cand.Tier == TierExternal {
			cand.Tier = TierPrivateGroup
		}
		if cand.Visibility == "PUBLIC_OPEN" {
			cand.Tier = TierPublicGroup
			cand.AvailabilityTier = metadata.AvailabilityPublicGroup
		} else {
			cand.AvailabilityTier = metadata.AvailabilityPrivateGroup
		}
		if cand.Delivery == "" {
			cand.Delivery = DeliveryPeerPolis
		}
	case SourceKindDebridCached:
		cand.DebridStatus = DebridStatusCached
		if cand.Delivery == "" {
			cand.Delivery = DeliveryDebrid
		}
	case SourceKindArchive:
		if cand.Delivery == "" {
			cand.Delivery = DeliveryArchive
		}
	case SourceKindYouTubeMusic:
		if cand.Delivery == "" {
			cand.Delivery = DeliveryYouTubeMusic
		}
		if cand.ProviderID == "" {
			cand.ProviderID = "youtube_music"
		}
		if cand.ProviderKind == "" {
			cand.ProviderKind = ProviderKindYouTubeMusic
		}
		if cand.ProviderName == "" {
			cand.ProviderName = "YouTube Music"
		}
		if cand.Visibility == "" {
			cand.Visibility = "PUBLIC_OPEN"
		}
	}
	return cand
}

func (r *StreamResolver) cachedEntryAvailableNow(e library.TrackSourceEntry, daemonConnected bool) bool {
	switch e.SourceKind {
	case SourceKindYouTubeMusic:
		return r.youtubeBridge != nil && r.youtubeBridge.SupportsYouTube() && e.YouTubeVideoID != ""
	case SourceKindArchive:
		return r.archiveBridge != nil && r.archiveBridge.SupportsArchive() && e.ArchiveIdentifier != "" && e.ArchiveFileName != ""
	case SourceKindDebridCached:
		if r.debrid == nil || len(r.debrid.providers()) == 0 || e.InfoHash == "" || e.FileIndex < 0 {
			return false
		}
		if strings.TrimSpace(e.DebridProviderID) != "" {
			for _, p := range r.debrid.providers() {
				if p.ID() == e.DebridProviderID {
					return true
				}
			}
			return false
		}
		return true
	case SourceKindPeerPolisGroup:
		return daemonConnected && e.InfoHash != ""
	case SourceKindPublicSwarm:
		r.mu.RLock()
		bridge := r.externalBridge
		r.mu.RUnlock()
		return daemonConnected && bridge != nil && bridge.SupportsExternalStreams() && e.InfoHash != "" && e.FileIndex >= 0
	default:
		return false
	}
}

func (r *StreamResolver) lookupTrackSourceCache(
	ctx context.Context,
	track metadata.TrackMeta,
	policy SourceRankingPolicy,
	daemonConnected bool,
	maxCandidates int,
) ([]StreamCandidate, bool) {
	cache := r.TrackSourceCache()
	if cache == nil {
		return nil, false
	}
	entries, err := cache.LookupTrack(ctx, track.RecordingMBID, track.ArtistName, track.Title)
	if err != nil || len(entries) == 0 {
		return nil, false
	}
	cands := make([]StreamCandidate, 0, len(entries))
	for _, e := range entries {
		if !r.cachedEntryAvailableNow(e, daemonConnected) {
			continue
		}
		cands = append(cands, candidateFromTrackSourceEntry(e))
	}
	if len(cands) == 0 {
		return nil, false
	}
	RankCandidatesWithPolicy(cands, policy)
	if maxCandidates > 0 && len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}
	return cands, true
}

func (r *StreamResolver) markTrackSourceOutcome(track metadata.TrackMeta, cand StreamCandidate, succeeded bool, immediate bool) {
	cache := r.TrackSourceCache()
	if cache == nil {
		return
	}
	sourceKey := strings.TrimSpace(cand.SourceCacheKey)
	if sourceKey == "" {
		sourceKey = buildCacheSourceKey(cand)
	}
	if sourceKey == "" {
		return
	}
	trackKey := library.TrackSourceCanonicalKey(track.RecordingMBID, track.ArtistName, track.Title)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if succeeded {
		_ = cache.MarkSucceeded(ctx, trackKey, sourceKey)
		return
	}
	_ = cache.MarkFailed(ctx, trackKey, sourceKey, immediate)
}

// RecordAlbumTrackSources batch-caches resolved per-track container locators
// learned from an album source search across YouTube Music, Archive.org, Debrid,
// BitTorrent swarms, and PeerPolis groups.
func (r *StreamResolver) RecordAlbumTrackSources(
	ctx context.Context,
	albumMBID string,
	albumKey string,
	tracks []metadata.TrackMeta,
	sources []AlbumSource,
) {
	cache := r.TrackSourceCache()
	if cache == nil || len(tracks) == 0 || len(sources) == 0 {
		return
	}
	trackByKey := make(map[string]metadata.TrackMeta, len(tracks))
	for _, tr := range tracks {
		if strings.TrimSpace(albumMBID) != "" && strings.TrimSpace(tr.AlbumMBID) == "" {
			tr.AlbumMBID = albumMBID
		}
		trackByKey[albumTrackKey(tr)] = tr
	}

	entries := make([]library.TrackSourceEntry, 0, len(tracks))
	for _, src := range sources {
		if len(src.TrackCandidates) == 0 {
			continue
		}
		for tKey, cand := range src.TrackCandidates {
			tr, ok := trackByKey[tKey]
			if !ok {
				continue
			}
			// Ensure archive/debrid/youtube container attributes propagate cleanly.
			if cand.YouTubeAlbumID == "" && src.YouTubeAlbumID != "" {
				cand.YouTubeAlbumID = src.YouTubeAlbumID
			}
			if strings.TrimSpace(cand.ArchiveIdentifier) == "" && strings.TrimSpace(src.ArchiveIdentifier) != "" {
				cand.ArchiveIdentifier = src.ArchiveIdentifier
			}
			if e, valid := trackSourceEntryFromCandidate(tr, albumKey, cand); valid {
				entries = append(entries, e)
			}
		}
	}
	if len(entries) > 0 {
		_ = cache.UpsertBatch(ctx, entries)
	}
}

// RecordDebridContentMapSources populates TrackSourceCache entries from an
// already-verified DebridContentMap whose torrent is cached.
func (r *StreamResolver) RecordDebridContentMapSources(ctx context.Context, m *library.DebridContentMap) {
	cache := r.TrackSourceCache()
	if cache == nil || m == nil || m.State != library.DebridContentCached || len(m.Files) == 0 {
		return
	}
	entries := make([]library.TrackSourceEntry, 0, len(m.Files))
	for _, f := range m.Files {
		if f.FileIndex < 0 {
			continue
		}
		tr := metadata.TrackMeta{
			RecordingMBID: f.RecordingMBID,
			ArtistName:    firstNonEmpty(f.ArtistName, m.ArtistName),
			AlbumMBID:     m.AlbumMBID,
			AlbumTitle:    firstNonEmpty(f.AlbumTitle, m.AlbumTitle),
			Title:         f.Title,
		}
		idx := f.FileIndex
		cand := StreamCandidate{
			Tier:             TierExternal,
			AvailabilityTier: metadata.AvailabilityExternal,
			Delivery:         DeliveryDebrid,
			DebridProviderID: m.ProviderID,
			DebridStatus:     DebridStatusCached,
			InfoHash:         m.InfoHash,
			InfoHashV2Hex:    m.InfoHashV2,
			FileIndex:        &idx,
			FileName:         f.FilePath,
			ReleaseTitle:     m.ReleaseTitle,
			SizeBytes:        f.SizeBytes,
			Score:            85,
		}
		if e, ok := trackSourceEntryFromCandidate(tr, m.AlbumKey, cand); ok {
			entries = append(entries, e)
		}
	}
	if len(entries) > 0 {
		_ = cache.UpsertBatch(ctx, entries)
	}
}

func (r *StreamResolver) recordResolvedTrackSources(ctx context.Context, track metadata.TrackMeta, candidates []StreamCandidate) {
	cache := r.TrackSourceCache()
	if cache == nil || len(candidates) == 0 {
		return
	}
	entries := make([]library.TrackSourceEntry, 0, min(len(candidates), 4))
	var expandCandidates []StreamCandidate
	seenKinds := make(map[string]bool, 4)

	for _, c := range candidates {
		if c.SourceCacheHit {
			continue
		}
		kind := ClassifyCandidateSourceKind(c)
		if kind == SourceKindLocal {
			continue
		}
		e, ok := trackSourceEntryFromCandidate(track, "", c)
		if !ok {
			continue
		}
		if !seenKinds[kind] {
			seenKinds[kind] = true
			entries = append(entries, e)
			expandCandidates = append(expandCandidates, c)
		}
	}
	if len(entries) > 0 {
		_ = cache.UpsertBatch(ctx, entries)
	}
	for _, c := range expandCandidates {
		r.maybeExpandContainerSiblingsAsync(track, c)
	}
}

func (r *StreamResolver) tryBeginContainerExpand(key string) bool {
	if r == nil || key == "" {
		return false
	}
	now := time.Now()
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	if r.expandInFlight[key] {
		return false
	}
	if ts, ok := r.expandedAt[key]; ok && now.Sub(ts) < containerExpandCooldown {
		return false
	}
	r.expandInFlight[key] = true
	return true
}

func (r *StreamResolver) finishContainerExpand(key string, succeeded bool) {
	r.cacheMu.Lock()
	delete(r.expandInFlight, key)
	if succeeded {
		r.expandedAt[key] = time.Now()
	}
	r.cacheMu.Unlock()
}

func (r *StreamResolver) maybeExpandContainerSiblingsAsync(track metadata.TrackMeta, cand StreamCandidate) {
	if r.TrackSourceCache() == nil {
		return
	}
	switch {
	case strings.TrimSpace(cand.YouTubeAlbumID) != "" && r.youtubeBridge != nil && r.youtubeBridge.SupportsYouTube():
		albumID := strings.TrimSpace(cand.YouTubeAlbumID)
		key := "yt_album:" + albumID
		if !r.tryBeginContainerExpand(key) {
			return
		}
		r.expandWG.Add(1)
		go func() {
			defer r.expandWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			ok := r.expandYouTubeAlbumContainer(ctx, track, albumID)
			r.finishContainerExpand(key, ok)
		}()

	case strings.TrimSpace(cand.ArchiveIdentifier) != "" && r.archiveBridge != nil && r.archiveBridge.SupportsArchive():
		ident := strings.TrimSpace(cand.ArchiveIdentifier)
		key := "archive:" + ident
		lookup := r.albumTracksLookupSnapshot()
		if lookup == nil || !r.tryBeginContainerExpand(key) {
			return
		}
		r.expandWG.Add(1)
		go func() {
			defer r.expandWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			ok := r.expandArchiveContainer(ctx, lookup, track, ident)
			r.finishContainerExpand(key, ok)
		}()

	case cand.Tier == TierExternal && normalizeInfoHash(cand.InfoHash) != "":
		ih := normalizeInfoHash(cand.InfoHash)
		r.mu.RLock()
		bridge := r.externalBridge
		r.mu.RUnlock()
		lookup := r.albumTracksLookupSnapshot()
		if bridge == nil || !bridge.SupportsExternalStreams() || lookup == nil {
			return
		}
		key := "torrent:" + ih
		if !r.tryBeginContainerExpand(key) {
			return
		}
		r.expandWG.Add(1)
		go func() {
			defer r.expandWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			ok := r.expandTorrentContainer(ctx, bridge, lookup, track, cand)
			r.finishContainerExpand(key, ok)
		}()
	}
}

func (r *StreamResolver) expandYouTubeAlbumContainer(ctx context.Context, seedTrack metadata.TrackMeta, albumID string) bool {
	cache := r.TrackSourceCache()
	if cache == nil || r.youtubeBridge == nil {
		return false
	}
	resp, err := r.youtubeBridge.GetYouTubeAlbum(ctx, &pbv1.GetYouTubeAlbumRequest{AlbumId: albumID})
	if err != nil || resp == nil || resp.GetAlbum() == nil {
		return false
	}
	alb := resp.GetAlbum()
	var siblingMeta []metadata.TrackMeta
	if lookup := r.albumTracksLookupSnapshot(); lookup != nil {
		siblingMeta = lookup(ctx, seedTrack.AlbumMBID, firstNonEmpty(alb.GetArtist(), seedTrack.ArtistName), firstNonEmpty(alb.GetTitle(), seedTrack.AlbumTitle))
	}

	isOfficialAlbum := strings.HasPrefix(albumID, "MPREb_") || strings.HasPrefix(albumID, "OLAK")
	entries := make([]library.TrackSourceEntry, 0, len(alb.GetTracks()))
	for _, ytTrack := range alb.GetTracks() {
		if ytTrack == nil || strings.TrimSpace(ytTrack.GetVideoId()) == "" {
			continue
		}
		trMeta := metadata.TrackMeta{
			ArtistName: firstNonEmpty(ytTrack.GetArtist(), alb.GetArtist(), seedTrack.ArtistName),
			AlbumMBID:  seedTrack.AlbumMBID,
			AlbumTitle: firstNonEmpty(ytTrack.GetAlbum(), alb.GetTitle(), seedTrack.AlbumTitle),
			Title:      ytTrack.GetTitle(),
			DurationMS: int64(ytTrack.GetDurationMs()),
		}
		// Match against known album tracks so RecordingMBID & AlbumMBID also index cleanly.
		for _, candMeta := range siblingMeta {
			if library.TrackSourceNormalizedKey(candMeta.ArtistName, candMeta.Title) == library.TrackSourceNormalizedKey(trMeta.ArtistName, trMeta.Title) ||
				library.TrackSourceNormalizedKey("", candMeta.Title) == library.TrackSourceNormalizedKey("", trMeta.Title) {
				trMeta.RecordingMBID = candMeta.RecordingMBID
				if candMeta.AlbumMBID != "" {
					trMeta.AlbumMBID = candMeta.AlbumMBID
				}
				if candMeta.ArtistName != "" {
					trMeta.ArtistName = candMeta.ArtistName
				}
				break
			}
		}
		sc := MapYouTubeCandidateToStream(trMeta, ytTrack)
		sc.YouTubeAlbumID = albumID
		if isOfficialAlbum {
			sc.YouTubeOfficialAlbum = true
			if sc.YouTubeVideoType == "" {
				sc.YouTubeVideoType = "atv"
			}
		}
		if e, ok := trackSourceEntryFromCandidate(trMeta, "", sc); ok {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return false
	}
	return cache.UpsertBatch(ctx, entries) == nil
}

func (r *StreamResolver) expandArchiveContainer(
	ctx context.Context,
	lookup func(ctx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta,
	seedTrack metadata.TrackMeta,
	identifier string,
) bool {
	cache := r.TrackSourceCache()
	if cache == nil || r.archiveBridge == nil {
		return false
	}
	siblings := lookup(ctx, seedTrack.AlbumMBID, seedTrack.ArtistName, seedTrack.AlbumTitle)
	if len(siblings) < 2 {
		return false
	}
	itemResp, err := r.archiveBridge.GetArchiveItem(ctx, identifier)
	if err != nil || itemResp == nil || itemResp.GetItem().GetRestricted() || itemResp.GetItem().GetDark() {
		return false
	}

	entries := make([]library.TrackSourceEntry, 0, len(siblings))
	for _, tr := range siblings {
		var bestFile *pbv1.ArchiveFile
		var bestScore float64
		for _, f := range itemResp.GetFiles() {
			if !isArchiveAudioFile(f.GetName(), f.GetFormat(), f.GetMimeType()) || f.GetPrivate() || f.GetRestricted() {
				continue
			}
			score := archiveFileMatchScore(tr, f)
			if score > bestScore {
				bestScore = score
				bestFile = f
			}
		}
		if bestFile == nil || bestScore <= 0 {
			continue
		}
		sc := StreamCandidate{
			CandidateID:       "archive:" + identifier + ":" + url.PathEscape(bestFile.GetName()),
			Tier:              TierExternal,
			AvailabilityTier:  metadata.AvailabilityExternal,
			SourceLabel:       "Internet Archive",
			ProviderID:        "archive_org",
			ProviderKind:      ProviderKindArchive,
			ProviderName:      "Internet Archive",
			Delivery:          DeliveryArchive,
			ReleaseTitle:      itemResp.GetItem().GetTitle(),
			FileName:          bestFile.GetName(),
			MimeType:          bestFile.GetMimeType(),
			Codec:             archiveCodec(bestFile.GetFormat(), bestFile.GetName()),
			SizeBytes:         bestFile.GetSizeBytes(),
			Complete:          bestFile.GetSeedable(),
			ArchiveIdentifier: identifier,
			ArchiveFileName:   bestFile.GetName(),
			ArchiveTransport:  "http_file",
			ArchiveSeedable:   bestFile.GetSeedable(),
			Score:             bestScore,
		}
		if e, ok := trackSourceEntryFromCandidate(tr, "", sc); ok {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return false
	}
	return cache.UpsertBatch(ctx, entries) == nil
}

func (r *StreamResolver) expandTorrentContainer(
	ctx context.Context,
	bridge ExternalTorrentBridge,
	lookup func(ctx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta,
	seedTrack metadata.TrackMeta,
	cand StreamCandidate,
) bool {
	cache := r.TrackSourceCache()
	if cache == nil || r.matcher == nil {
		return false
	}
	siblings := lookup(ctx, seedTrack.AlbumMBID, seedTrack.ArtistName, seedTrack.AlbumTitle)
	if len(siblings) < 2 {
		return false
	}
	inspectResp, err := bridge.InspectExternalTorrent(ctx, &pbv1.InspectExternalTorrentRequest{
		InfoHash:   normalizeInfoHash(cand.InfoHash),
		MagnetUri:  cand.MagnetURI,
		TimeoutMs:  defaultInspectTimeout,
	})
	if err != nil || inspectResp == nil || len(inspectResp.GetFiles()) < 2 {
		return false
	}

	r.mu.RLock()
	quality := r.defaultQuality
	r.mu.RUnlock()

	entries := make([]library.TrackSourceEntry, 0, len(siblings))
	for _, tr := range siblings {
		match, _, mErr := r.matcher.MatchDetailed(inspectResp.GetFiles(), tr, quality, 0)
		if mErr != nil || match.FileIndex < 0 {
			continue
		}
		idx := match.FileIndex
		sc := cand
		sc.FileIndex = &idx
		sc.FileName = match.Path
		sc.Codec = match.Codec
		sc.SizeBytes = match.SizeBytes
		sc.Score = match.Score
		if e, ok := trackSourceEntryFromCandidate(tr, "", sc); ok {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return false
	}
	return cache.UpsertBatch(ctx, entries) == nil
}
