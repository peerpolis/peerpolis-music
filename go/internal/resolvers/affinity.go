package resolvers

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// ResolveAffinityCandidate builds one candidate for the next track from the
// source that is already playing, without any provider search. A nil result
// means the source has no matching next file (the caller may fall back).
func (r *StreamResolver) ResolveAffinityCandidate(ctx context.Context, track metadata.TrackMeta, affinity *SourceAffinity) (*StreamCandidate, error) {
	if r == nil || affinity == nil {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(affinity.Kind)) {
	case "archive":
		return r.affinityArchiveCandidate(ctx, track, affinity)
	case "public_swarm", "torrent", "peerpolis_group", "debrid_cached", "debrid":
		return r.affinityTorrentCandidate(ctx, track, affinity)
	default:
		return nil, nil
	}
}

func (r *StreamResolver) affinityTorrentCandidate(ctx context.Context, track metadata.TrackMeta, affinity *SourceAffinity) (*StreamCandidate, error) {
	if r.externalBridge == nil || !r.externalBridge.SupportsExternalStreams() {
		return nil, nil
	}
	infoHash := strings.TrimSpace(affinity.InfoHash)
	magnet := strings.TrimSpace(affinity.MagnetURI)
	if infoHash == "" && magnet == "" {
		return nil, nil
	}
	inspectCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resp, err := r.externalBridge.InspectExternalTorrent(inspectCtx, &pbv1.InspectExternalTorrentRequest{
		MagnetUri: magnet, InfoHash: infoHash, TimeoutMs: 8000, AudioOnly: true,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || len(resp.GetFiles()) == 0 {
		return nil, nil
	}
	r.mu.RLock()
	quality := r.defaultQuality
	r.mu.RUnlock()
	match, merr := NewTrackMatcher().Match(resp.GetFiles(), track, quality)
	if merr != nil || match.FileIndex < 0 || match.Score <= 0 {
		return nil, nil
	}
	fileIndex := match.FileIndex
	providerKind := strings.TrimSpace(affinity.ProviderKind)
	if providerKind == "" {
		providerKind = ProviderKindTorznab
	}
	delivery := DeliverySwarm
	providerName := affinity.ProviderName
	if providerName == "" {
		providerName = "PeerPolis Sources"
	}
	if strings.EqualFold(affinity.Kind, "debrid_cached") || strings.EqualFold(affinity.Kind, "debrid") {
		delivery = DeliveryDebrid
	}
	hash := strings.TrimSpace(resp.GetInfoHash())
	if hash == "" {
		hash = infoHash
	}
	candidate := &StreamCandidate{
		CandidateID:      fmt.Sprintf("affinity:%s:%d", hash, fileIndex),
		Tier:             TierExternal,
		AvailabilityTier: "tier-4",
		SourceLabel:      providerName,
		ProviderKind:     providerKind,
		ProviderName:     providerName,
		ProviderPriority: 50,
		InfoHash:         hash,
		InfoHashV2Hex:    affinity.InfoHash,
		MagnetURI:        magnet,
		Trackers:         append([]string(nil), resp.GetTrackers()...),
		FileIndex:        &fileIndex,
		FileName:         path.Base(match.Path),
		ReleaseTitle:     firstNonEmpty(affinity.ReleaseTitle, resp.GetTorrentName()),
		SizeBytes:        match.SizeBytes,
		Codec:            match.Codec,
		Delivery:         delivery,
	}
	if delivery == DeliveryDebrid {
		candidate.DebridStatus = DebridStatusCached
		candidate.DebridProviderID = affinity.DebridProviderID
		candidate.DebridProviderName = affinity.DebridProvider
	}
	return candidate, nil
}

func (r *StreamResolver) affinityArchiveCandidate(ctx context.Context, track metadata.TrackMeta, affinity *SourceAffinity) (*StreamCandidate, error) {
	if r.archiveBridge == nil || !r.archiveBridge.SupportsArchive() {
		return nil, nil
	}
	identifier := strings.TrimSpace(affinity.ArchiveID)
	if identifier == "" {
		return nil, nil
	}
	itemResp, err := r.archiveBridge.GetArchiveItem(ctx, identifier)
	if err != nil {
		return nil, err
	}
	if itemResp == nil || itemResp.GetItem() == nil ||
		itemResp.GetItem().GetRestricted() || itemResp.GetItem().GetDark() {
		return nil, nil
	}
	bestScore := -1.0
	var best *pbv1.ArchiveFile
	for _, f := range itemResp.GetFiles() {
		if !isArchiveAudioFile(f.GetName(), f.GetFormat(), f.GetMimeType()) || f.GetPrivate() || f.GetRestricted() {
			continue
		}
		score := archiveFileMatchScore(track, f)
		if score > bestScore {
			bestScore = score
			best = f
		}
	}
	if best == nil || bestScore <= 0 {
		return nil, nil
	}
	return &StreamCandidate{
		CandidateID:       "archive:" + identifier + ":" + url.PathEscape(best.GetName()),
		Tier:              TierExternal,
		AvailabilityTier:  "tier-4",
		SourceLabel:       "Internet Archive",
		ProviderID:        "archive_org",
		ProviderKind:      ProviderKindArchive,
		ProviderName:      "Internet Archive",
		ProviderPriority:  40,
		Delivery:          DeliveryArchive,
		ReleaseTitle:      itemResp.GetItem().GetTitle(),
		FileName:          best.GetName(),
		MimeType:          best.GetMimeType(),
		Codec:             archiveCodec(best.GetFormat(), best.GetName()),
		SizeBytes:         best.GetSizeBytes(),
		Complete:          best.GetSeedable(),
		ArchiveIdentifier: identifier,
		ArchiveFileName:   best.GetName(),
		ArchiveTransport:  "http_file",
		ArchiveSeedable:   best.GetSeedable(),
	}, nil
}
