package resolvers

import (
	"fmt"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	SourceKindLocal          = "local"
	SourceKindArchive        = config.SourceKindArchive
	SourceKindDebridCached   = config.SourceKindDebridCached
	SourceKindPeerPolisGroup = config.SourceKindPeerPolisGroup
	SourceKindPublicSwarm    = config.SourceKindPublicSwarm
	SourceKindYouTubeMusic   = config.SourceKindYouTubeMusic
)

// SourceRankingPolicy controls deterministic ranking across both track
// stream candidates and album releases.
type SourceRankingPolicy struct {
	SourceOrder           []string `json:"source_order"`
	QualityProfile        string   `json:"quality_profile"` // "lossless" | "balanced" | "fastest"
	PreferPeerPolisGroups bool     `json:"prefer_peerpolis_groups"`
	PreferDebridOverSwarm bool     `json:"prefer_debrid_over_swarm"`
	AllowWeakTorrents     bool     `json:"allow_weak_torrents,omitempty"`
}

// DefaultSourceOrder returns the default remote source priority order.
func DefaultSourceOrder() []string {
	return config.DefaultSourceOrder()
}

// NormalizeSourceOrder canonicalizes a remote source priority list.
func NormalizeSourceOrder(order []string) []string {
	return config.NormalizeSourceOrder(order)
}

// DefaultSourceRankingPolicy returns the out-of-the-box ranking policy.
func DefaultSourceRankingPolicy() SourceRankingPolicy {
	return SourceRankingPolicy{
		SourceOrder:           DefaultSourceOrder(),
		QualityProfile:        QualityLossless,
		PreferPeerPolisGroups: true,
		PreferDebridOverSwarm: true,
	}
}

func normalizeRankingPolicy(policy SourceRankingPolicy) SourceRankingPolicy {
	policy.SourceOrder = NormalizeSourceOrder(policy.SourceOrder)
	policy.QualityProfile = normalizeQuality(policy.QualityProfile)
	return policy
}

// ClassifySourceFields maps raw source fields to one of the canonical source
// kinds: local, archive, debrid_cached, peerpolis_groups, public_swarm, or youtube_music.
func ClassifySourceFields(tier int, isLocal bool, delivery, providerKind, archiveID, debridStatus, debridCloudStatus string) string {
	if tier == TierLocal || isLocal {
		return SourceKindLocal
	}
	if tier == TierPrivateGroup || tier == TierPublicGroup {
		return SourceKindPeerPolisGroup
	}
	if strings.EqualFold(strings.TrimSpace(delivery), DeliveryYouTubeMusic) ||
		strings.EqualFold(strings.TrimSpace(providerKind), ProviderKindYouTubeMusic) {
		return SourceKindYouTubeMusic
	}
	if strings.EqualFold(strings.TrimSpace(delivery), DeliveryArchive) ||
		strings.EqualFold(strings.TrimSpace(providerKind), ProviderKindArchive) ||
		strings.TrimSpace(archiveID) != "" {
		return SourceKindArchive
	}
	if strings.EqualFold(strings.TrimSpace(delivery), DeliveryDebrid) ||
		strings.EqualFold(strings.TrimSpace(debridStatus), DebridStatusCached) ||
		strings.EqualFold(strings.TrimSpace(debridCloudStatus), library.DebridCloudReady) {
		return SourceKindDebridCached
	}
	return SourceKindPublicSwarm
}

// ClassifyCandidateSourceKind classifies a track StreamCandidate into its canonical source kind.
func ClassifyCandidateSourceKind(c StreamCandidate) string {
	if strings.TrimSpace(c.YouTubeVideoID) != "" && c.Tier != TierLocal && !c.IsLocal {
		return SourceKindYouTubeMusic
	}
	return ClassifySourceFields(
		c.Tier,
		c.IsLocal,
		c.Delivery,
		c.ProviderKind,
		c.ArchiveIdentifier,
		c.DebridStatus,
		c.DebridCloudStatus,
	)
}

// ClassifyAlbumSourceKind classifies an AlbumSource into its canonical source kind.
func ClassifyAlbumSourceKind(s AlbumSource) string {
	if (strings.TrimSpace(s.YouTubeAlbumID) != "" || strings.TrimSpace(s.YouTubeVideoID) != "") && s.Tier != TierLocal {
		return SourceKindYouTubeMusic
	}
	return ClassifySourceFields(
		s.Tier,
		false,
		s.Delivery,
		s.ProviderKind,
		s.ArchiveIdentifier,
		s.DebridStatus,
		"",
	)
}

func sourceKindDisplayName(kind string) string {
	switch kind {
	case SourceKindLocal:
		return "Local"
	case SourceKindArchive:
		return "Internet Archive"
	case SourceKindDebridCached:
		return "Debrid Cached"
	case SourceKindPeerPolisGroup:
		return "PeerPolis Groups"
	case SourceKindPublicSwarm:
		return "Public Swarm"
	case SourceKindYouTubeMusic:
		return "YouTube Music"
	default:
		return kind
	}
}

func qualityProfileDisplayName(profile string) string {
	switch normalizeQuality(profile) {
	case QualityBalanced:
		return "Balanced"
	case QualityFastest:
		return "Fastest Start"
	default:
		return "Lossless First"
	}
}

// DescribeSourceOrder returns a concise human-readable summary of the active
// source ordering and quality tie-breaker.
func DescribeSourceOrder(policy SourceRankingPolicy) string {
	policy = normalizeRankingPolicy(policy)
	parts := make([]string, 0, 1+len(policy.SourceOrder))
	parts = append(parts, sourceKindDisplayName(SourceKindLocal))
	for _, kind := range policy.SourceOrder {
		parts = append(parts, sourceKindDisplayName(kind))
	}
	return fmt.Sprintf("%s (%s)", strings.Join(parts, " → "), qualityProfileDisplayName(policy.QualityProfile))
}

func buildSourceKindRankMap(policy SourceRankingPolicy) map[string]int {
	order := NormalizeSourceOrder(policy.SourceOrder)
	ranks := make(map[string]int, len(order)+1)
	ranks[SourceKindLocal] = 0
	for i, kind := range order {
		ranks[kind] = i + 1
	}
	swarmRank := ranks[SourceKindPublicSwarm]
	if !policy.PreferPeerPolisGroups && ranks[SourceKindPeerPolisGroup] < swarmRank {
		ranks[SourceKindPeerPolisGroup] = swarmRank
	}
	if !policy.PreferDebridOverSwarm && ranks[SourceKindDebridCached] < swarmRank {
		ranks[SourceKindDebridCached] = swarmRank
	}
	return ranks
}

func sourceKindRank(ranks map[string]int, kind string) int {
	if r, ok := ranks[kind]; ok {
		return r
	}
	return len(ranks) + 1
}

// isBarelySeededPublicTorrent reports a public-swarm candidate with at most one
// seeder that is not Debrid-cached (a cache hit is instantly playable).
func isBarelySeededPublicTorrent(c StreamCandidate) bool {
	if ClassifyCandidateSourceKind(c) != SourceKindPublicSwarm {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(c.DebridStatus), DebridStatusCached) {
		return false
	}
	return c.Seeders <= 1
}

func isFastCandidateDelivery(c StreamCandidate) bool {
	kind := ClassifyCandidateSourceKind(c)
	return kind == SourceKindLocal || kind == SourceKindArchive || kind == SourceKindDebridCached || kind == SourceKindYouTubeMusic
}

func compareQualityTier(profile string, aLossless, bLossless bool, aScore, bScore float64, aSeeds, bSeeds int, aFast, bFast bool) (less bool, decided bool) {
	switch normalizeQuality(profile) {
	case QualityBalanced:
		if aScore != bScore {
			return aScore > bScore, true
		}
		if aSeeds != bSeeds {
			return aSeeds > bSeeds, true
		}
		if aLossless != bLossless {
			return aLossless, true
		}
	case QualityFastest:
		if aFast != bFast {
			return aFast, true
		}
		if aSeeds != bSeeds {
			return aSeeds > bSeeds, true
		}
		if aScore != bScore {
			return aScore > bScore, true
		}
		if aLossless != bLossless {
			return aLossless, true
		}
	default: // QualityLossless
		if aLossless != bLossless {
			return aLossless, true
		}
		if aScore != bScore {
			return aScore > bScore, true
		}
		if aSeeds != bSeeds {
			return aSeeds > bSeeds, true
		}
	}
	return false, false
}

// RankCandidatesWithPolicy sorts track stream candidates deterministically
// according to the supplied SourceRankingPolicy.
func RankCandidatesWithPolicy(candidates []StreamCandidate, policy SourceRankingPolicy) {
	policy = normalizeRankingPolicy(policy)
	ranks := buildSourceKindRankMap(policy)

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]

		// 1. Local / on-disk sources always rank first.
		aLocal := ClassifyCandidateSourceKind(a) == SourceKindLocal
		bLocal := ClassifyCandidateSourceKind(b) == SourceKindLocal
		if aLocal != bLocal {
			return aLocal
		}

		// 1a. A 1-seeder public torrent must never outrank a usable YouTube Music
		// stream just because it is lossless or earlier in source_order: it is
		// effectively unplayable, while YouTube starts immediately. This is
		// independent of the configured weak-torrent threshold so an old or
		// custom threshold cannot resurrect the bad choice.
		if !policy.AllowWeakTorrents {
			aYT := ClassifyCandidateSourceKind(a) == SourceKindYouTubeMusic
			bYT := ClassifyCandidateSourceKind(b) == SourceKindYouTubeMusic
			// Only override when the torrent is actually weak for this policy
			// (a custom min_seeders=1 makes one seeder usable on purpose).
			aBarely := isBarelySeededPublicTorrent(a) && a.UsabilityState == UsabilityStateWeak
			bBarely := isBarelySeededPublicTorrent(b) && b.UsabilityState == UsabilityStateWeak
			if aYT && bBarely {
				return true
			}
			if bYT && aBarely {
				return false
			}
		}

		// 1b. Usable candidates rank ahead of weak (0-1 seeder uncached) torrents
		// unless the user explicitly requested "play anyway".
		if !policy.AllowWeakTorrents {
			aWeak := a.UsabilityState == UsabilityStateWeak
			bWeak := b.UsabilityState == UsabilityStateWeak
			if aWeak != bWeak {
				return !aWeak
			}
		}

		// 2. Among external sources, higher relevance tier always wins.
		if a.Tier == TierExternal && b.Tier == TierExternal && a.RelevanceTier != b.RelevanceTier {
			return a.RelevanceTier > b.RelevanceTier
		}

		// 3. Configured source-kind priority order.
		aKind := ClassifyCandidateSourceKind(a)
		bKind := ClassifyCandidateSourceKind(b)
		aKindRank := sourceKindRank(ranks, aKind)
		bKindRank := sourceKindRank(ranks, bKind)
		if aKindRank != bKindRank {
			return aKindRank < bKindRank
		}

		// Within PeerPolis Groups, Private Group (Tier 2) > Public Group (Tier 3).
		if aKind == SourceKindPeerPolisGroup && bKind == SourceKindPeerPolisGroup && a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		// Within YouTube Music, prefer official Art Tracks (atv) and official albums over OMV/UGC.
		if aKind == SourceKindYouTubeMusic && bKind == SourceKindYouTubeMusic {
			if avt, bvt := youtubeVideoTypeRank(a.YouTubeVideoType), youtubeVideoTypeRank(b.YouTubeVideoType); avt != bvt {
				return avt > bvt
			}
			if a.YouTubeOfficialAlbum != b.YouTubeOfficialAlbum {
				return a.YouTubeOfficialAlbum
			}
		}

		// 4. QualityProfile tie-breaker.
		if less, ok := compareQualityTier(
			policy.QualityProfile,
			isLosslessCodec(a.Codec),
			isLosslessCodec(b.Codec),
			a.Score,
			b.Score,
			a.Seeders,
			b.Seeders,
			isFastCandidateDelivery(a),
			isFastCandidateDelivery(b),
		); ok {
			return less
		}

		// 5. Score, Seeders, Tier, ProviderPriority, SizeBytes, CandidateID.
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Seeders != b.Seeders {
			return a.Seeders > b.Seeders
		}
		if a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		if a.ProviderPriority != b.ProviderPriority && a.ProviderPriority > 0 && b.ProviderPriority > 0 {
			return a.ProviderPriority < b.ProviderPriority
		}
		if a.SizeBytes != b.SizeBytes {
			return a.SizeBytes > b.SizeBytes
		}
		return a.CandidateID < b.CandidateID
	})
}

func isAlbumSourceLossless(quality, codec string) bool {
	return strings.EqualFold(strings.TrimSpace(quality), QualityLossless) || isLosslessCodec(codec)
}

// CompareAlbumSourceFields implements the shared deterministic album-source
// comparator used by both resolvers.AlbumSource and app.AlbumSourceDTO.
func CompareAlbumSourceFields(
	policy SourceRankingPolicy,
	aDownloadable bool, aPercent int, aTier int, aKind string, aQuality, aCodec string, aSeeders int, aTitle, aKey string,
	bDownloadable bool, bPercent int, bTier int, bKind string, bQuality, bCodec string, bSeeders int, bTitle, bKey string,
) bool {
	policy = normalizeRankingPolicy(policy)
	ranks := buildSourceKindRankMap(policy)

	// 1. Actionable / downloadable sources before blocked/pending ones.
	if aDownloadable != bDownloadable {
		return aDownloadable
	}
	// 2. Higher album track coverage percentage first.
	if aPercent != bPercent {
		return aPercent > bPercent
	}
	// 3. Local / on-disk sources first.
	aLocal := aKind == SourceKindLocal
	bLocal := bKind == SourceKindLocal
	if aLocal != bLocal {
		return aLocal
	}
	// 4. Configured source-kind priority order.
	aKindRank := sourceKindRank(ranks, aKind)
	bKindRank := sourceKindRank(ranks, bKind)
	if aKindRank != bKindRank {
		return aKindRank < bKindRank
	}
	// Within PeerPolis Groups, Private Group (Tier 2) precedes Public Group (Tier 3).
	if aKind == SourceKindPeerPolisGroup && bKind == SourceKindPeerPolisGroup && aTier != bTier {
		return aTier < bTier
	}
	// 5. QualityProfile tie-breaker.
	aLossless := isAlbumSourceLossless(aQuality, aCodec)
	bLossless := isAlbumSourceLossless(bQuality, bCodec)
	aFast := aKind == SourceKindLocal || aKind == SourceKindArchive || aKind == SourceKindDebridCached || aKind == SourceKindYouTubeMusic
	bFast := bKind == SourceKindLocal || bKind == SourceKindArchive || bKind == SourceKindDebridCached || bKind == SourceKindYouTubeMusic
	if less, ok := compareQualityTier(
		policy.QualityProfile,
		aLossless, bLossless,
		0, 0,
		aSeeders, bSeeders,
		aFast, bFast,
	); ok {
		return less
	}
	// 6. Seeders desc -> Tier asc -> ReleaseTitle asc -> SourceKey asc.
	if aSeeders != bSeeders {
		return aSeeders > bSeeders
	}
	if aTier != bTier {
		return aTier < bTier
	}
	if aTitle != bTitle {
		return aTitle < bTitle
	}
	return aKey < bKey
}

// SortAlbumSourcesWithPolicy sorts album releases deterministically according
// to policy and reassigns sequential src_<n> SourceIDs (preserving map_* IDs).
func SortAlbumSourcesWithPolicy(sources []AlbumSource, policy SourceRankingPolicy) {
	SortAlbumSourcesPreservingIDs(sources, policy)
	for i := range sources {
		if !strings.HasPrefix(sources[i].SourceID, "map_") {
			sources[i].SourceID = fmt.Sprintf("src_%d", i+1)
		}
	}
}

// SortAlbumSourcesPreservingIDs sorts album releases deterministically without
// overwriting existing non-empty SourceIDs (only filling empty IDs).
func SortAlbumSourcesPreservingIDs(sources []AlbumSource, policy SourceRankingPolicy) {
	policy = normalizeRankingPolicy(policy)
	sort.SliceStable(sources, func(i, j int) bool {
		a, b := sources[i], sources[j]
		return CompareAlbumSourceFields(
			policy,
			a.Downloadable, a.Percent, a.Tier, ClassifyAlbumSourceKind(a), a.Quality, a.Codec, a.Seeders, a.ReleaseTitle, a.SourceKey,
			b.Downloadable, b.Percent, b.Tier, ClassifyAlbumSourceKind(b), b.Quality, b.Codec, b.Seeders, b.ReleaseTitle, b.SourceKey,
		)
	})
	for i := range sources {
		if strings.TrimSpace(sources[i].SourceID) == "" {
			sources[i].SourceID = fmt.Sprintf("src_%d", i+1)
		}
	}
}

func youtubeVideoTypeRank(vt string) int {
	switch strings.ToLower(strings.TrimSpace(vt)) {
	case "atv":
		return 3
	case "omv":
		return 2
	default:
		return 1
	}
}
