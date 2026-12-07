package app

import (
	"context"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// debridMappingRef annotates an album source with its UI M32 mapping identity.
type debridMappingRef struct {
	MapID      string
	State      string
	ProviderID string
	CheckedAt  int64
}

// injectCachedDebridSources appends one synthetic Debrid source per fresh cached
// mapping that the normal album scan did not discover. It also returns the
// hash -> mapping reference used to annotate sources that do exist.
func (r *Router) injectCachedDebridSources(ctx context.Context, albumKey string, tracks []metadata.TrackMeta, res resolvers.AlbumSourcesResult) (resolvers.AlbumSourcesResult, map[string]debridMappingRef) {
	refs := map[string]debridMappingRef{}
	if r == nil || r.debridContentStore == nil || strings.TrimSpace(albumKey) == "" || len(tracks) == 0 {
		return res, refs
	}
	freshSince := time.Now().UTC().Add(-library.DebridContentCachedTTL).Unix()
	mappings, err := r.debridContentStore.ListCachedByAlbum(ctx, albumKey, freshSince)
	if err != nil || len(mappings) == 0 {
		return res, refs
	}
	sources := append([]resolvers.AlbumSource(nil), res.Sources...)
	present := make(map[string]bool, len(sources))
	for _, src := range sources {
		if hash := strings.ToLower(strings.TrimSpace(src.InfoHash)); hash != "" {
			present[hash] = true
		}
	}
	requested := make(map[string]struct{}, len(tracks))
	for _, tr := range tracks {
		requested[library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)] = struct{}{}
	}
	for _, mapping := range mappings {
		hash := strings.ToLower(strings.TrimSpace(mapping.InfoHash))
		if hash == "" {
			continue
		}
		if present[hash] {
			refs[hash] = debridMappingRef{
				MapID: mapping.MapID, State: mapping.State,
				ProviderID: mapping.ProviderID, CheckedAt: mapping.CheckedAt,
			}
			continue
		}
		candidates := make(map[string]resolvers.StreamCandidate, len(mapping.Files))
		for _, f := range mapping.Files {
			if f.FileIndex < 0 {
				continue
			}
			idx := f.FileIndex
			candidates[f.TrackKey] = resolvers.StreamCandidate{
				CandidateID:      "map:" + mapping.MapID + ":" + f.TrackKey,
				Tier:             resolvers.TierExternal,
				AvailabilityTier: metadata.AvailabilityExternal,
				SourceLabel:      "Debrid",
				Visibility:       "PUBLIC_OPEN",
				InfoHash:         hash,
				InfoHashV2Hex:    mapping.InfoHashV2,
				FileIndex:        &idx,
				FileName:         f.FilePath,
				SizeBytes:        f.SizeBytes,
				ReleaseTitle:     mapping.ReleaseTitle,
				DebridProviderID: mapping.ProviderID,
				DebridStatus:     resolvers.DebridStatusCached,
				Delivery:         resolvers.DeliveryDebrid,
			}
		}
		if len(candidates) == 0 {
			continue
		}
		matched := 0
		for key := range requested {
			if _, ok := candidates[key]; ok {
				matched++
			}
		}
		if matched == 0 {
			continue
		}
		percent := matched * 100 / len(tracks)
		providerName := mapping.ProviderID
		for _, p := range r.resolversProviders() {
			if p.ID() == mapping.ProviderID {
				providerName = p.Name()
				break
			}
		}
		sources = append(sources, resolvers.AlbumSource{
			SourceID:         "map_" + mapping.MapID,
			SourceKey:        "debrid_map:" + mapping.MapID,
			ReleaseTitle:     firstNonEmpty(mapping.ReleaseTitle, mapping.AlbumTitle, "Debrid copy"),
			Tier:             resolvers.TierExternal,
			AvailabilityTier: metadata.AvailabilityExternal,
			Visibility:       "PUBLIC_OPEN",
			ProviderID:       mapping.ProviderID,
			ProviderName:     providerName,
			InfoHash:         hash,
			InfoHashV2:       mapping.InfoHashV2,
			Delivery:         resolvers.DeliveryDebrid,
			MatchedTracks:    matched,
			TotalTracks:      len(tracks),
			Percent:          percent,
			CoverageComplete: matched == len(tracks),
			DebridStatus:     resolvers.DebridStatusCached,
			DebridProviderID: mapping.ProviderID,
			DebridProvider:   providerName,
			Downloadable:     true,
			TrackCandidates:  candidates,
		})
		present[hash] = true
		refs[hash] = debridMappingRef{
			MapID: mapping.MapID, State: mapping.State,
			ProviderID: mapping.ProviderID, CheckedAt: mapping.CheckedAt,
		}
	}
	if len(sources) > len(res.Sources) {
		res.Sources = sources
	}
	return res, refs
}
