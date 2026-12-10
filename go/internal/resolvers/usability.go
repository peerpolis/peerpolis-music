package resolvers

import (
	"slices"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UsabilityPolicy controls source-order partitioning and minimum seeder gating
// across StreamResolver and AlbumSourceResolver.
type UsabilityPolicy struct {
	SourceOrder       []string
	MinTorrentSeeders int
	AllowWeakTorrents bool
}

// NormalizeMinTorrentSeeders normalizes the minimum seeder threshold into [1, 10],
// defaulting zero/negative inputs to config.DefaultWeakTorrentMinSeeders (2).
func NormalizeMinTorrentSeeders(minSeeders int) int {
	if minSeeders <= 0 {
		return config.DefaultWeakTorrentMinSeeders
	}
	if minSeeders > config.MaxWeakTorrentMinSeeders {
		return config.MaxWeakTorrentMinSeeders
	}
	return minSeeders
}

// NormalizeUsabilityPolicy fills defaults for order and minimum seeder count.
func NormalizeUsabilityPolicy(p UsabilityPolicy) UsabilityPolicy {
	p.SourceOrder = NormalizeSourceOrder(p.SourceOrder)
	p.MinTorrentSeeders = NormalizeMinTorrentSeeders(p.MinTorrentSeeders)
	return p
}

// IsCandidateUsable determines whether a track stream candidate is immediately
// usable according to source kind, Debrid cache state, and minimum seeders.
func IsCandidateUsable(c StreamCandidate, minSeeders int) (bool, string) {
	minSeeders = NormalizeMinTorrentSeeders(minSeeders)
	kind := ClassifyCandidateSourceKind(c)

	switch kind {
	case SourceKindLocal:
		if candidateLocalPlayable(c) {
			return true, ""
		}
		return false, "local_unplayable"
	case SourceKindArchive:
		if (strings.TrimSpace(c.ArchiveIdentifier) != "" && strings.TrimSpace(c.ArchiveFileName) != "") ||
			strings.TrimSpace(c.StreamURL) != "" {
			return true, ""
		}
		return false, "archive_incomplete"
	case SourceKindYouTubeMusic:
		if strings.TrimSpace(c.YouTubeVideoID) != "" || strings.TrimSpace(c.StreamURL) != "" {
			return true, ""
		}
		return false, "youtube_missing_id"
	case SourceKindDebridCached:
		return true, ""
	case SourceKindPeerPolisGroup:
		if c.IsLocal || c.Tier == TierLocal {
			if strings.TrimSpace(c.StreamURL) != "" {
				return true, ""
			}
			return false, "group_missing_stream"
		}
		if strings.TrimSpace(c.StreamURL) == "" {
			return false, "group_missing_stream"
		}
		if c.Seeders < minSeeders {
			return false, "weak_torrent"
		}
		return true, ""
	case SourceKindPublicSwarm:
		if strings.EqualFold(strings.TrimSpace(c.DebridStatus), DebridStatusCached) ||
			strings.EqualFold(strings.TrimSpace(c.DebridCloudStatus), library.DebridCloudReady) {
			return true, ""
		}
		if c.Seeders < minSeeders {
			return false, "weak_torrent"
		}
		return true, ""
	default:
		return c.Seeders >= minSeeders || strings.TrimSpace(c.StreamURL) != "", ""
	}
}

// IsAlbumSourceUsable determines whether an AlbumSource is usable without
// falling back to later source kinds in SourceOrder.
func IsAlbumSourceUsable(s AlbumSource, minSeeders int) (bool, string) {
	minSeeders = NormalizeMinTorrentSeeders(minSeeders)
	if !s.Downloadable {
		if strings.TrimSpace(s.DisabledReason) != "" {
			return false, s.DisabledReason
		}
		return false, "not_downloadable"
	}
	kind := ClassifyAlbumSourceKind(s)
	switch kind {
	case SourceKindLocal, SourceKindArchive, SourceKindDebridCached, SourceKindYouTubeMusic:
		return true, ""
	case SourceKindPeerPolisGroup:
		if s.Tier == TierLocal {
			return true, ""
		}
		if s.Seeders < minSeeders {
			return false, "weak_torrent"
		}
		return true, ""
	case SourceKindPublicSwarm:
		if strings.EqualFold(strings.TrimSpace(s.DebridStatus), DebridStatusCached) {
			return true, ""
		}
		if s.Seeders < minSeeders {
			return false, "weak_torrent"
		}
		return true, ""
	default:
		return s.Downloadable, ""
	}
}

// AnnotateCandidateUsability populates Usable, UsabilityState, and UsabilityReason
// on all candidates and reports whether any candidate is usable and whether all
// discovered candidates are weak torrents.
func AnnotateCandidateUsability(candidates []StreamCandidate, minSeeders int) (anyUsable bool, weakOnly bool) {
	minSeeders = NormalizeMinTorrentSeeders(minSeeders)
	for i := range candidates {
		usable, reason := IsCandidateUsable(candidates[i], minSeeders)
		candidates[i].Usable = usable
		if usable {
			candidates[i].UsabilityState = UsabilityStateUsable
			candidates[i].UsabilityReason = ""
			anyUsable = true
		} else {
			candidates[i].UsabilityState = UsabilityStateWeak
			candidates[i].UsabilityReason = reason
		}
	}
	weakOnly = len(candidates) > 0 && !anyUsable
	return anyUsable, weakOnly
}

// YouTubeOrderIndex returns the 0-based rank of youtube_music in normalized order.
func YouTubeOrderIndex(sourceOrder []string) int {
	norm := NormalizeSourceOrder(sourceOrder)
	idx := slices.Index(norm, SourceKindYouTubeMusic)
	if idx < 0 {
		return len(norm) - 1
	}
	return idx
}
