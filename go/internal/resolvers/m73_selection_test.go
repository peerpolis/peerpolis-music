package resolvers

import "testing"

// A 1-seeder public torrent must not outrank a usable YouTube stream, even under
// a lossless quality profile with public_swarm earlier in the source order.
func TestWeakOneSeederTorrentDefersToYouTube(t *testing.T) {
	youtube := StreamCandidate{
		ProviderKind: ProviderKindYouTubeMusic, ProviderName: "YouTube Music",
		CandidateID: "yt", ReleaseTitle: "To -.", FileName: "To -.opus",
		YouTubeVideoID: "vid", Codec: "OPUS", BitrateKbps: 160,
	}
	torrent := StreamCandidate{
		ProviderKind: ProviderKindTorznab, ProviderName: "Local Jackett",
		CandidateID: "torrent", ReleaseTitle: "Glass Prism - To -.",
		Codec: "FLAC", BitrateKbps: 900, Seeders: 1,
		UsabilityState: UsabilityStateWeak,
	}
	candidates := []StreamCandidate{torrent, youtube}
	RankCandidatesWithPolicy(candidates, SourceRankingPolicy{
		QualityProfile: QualityLossless,
		SourceOrder:    []string{SourceKindPublicSwarm, SourceKindYouTubeMusic},
	})
	if candidates[0].CandidateID != "yt" {
		t.Fatalf("ranking = %s first, want YouTube", candidates[0].CandidateID)
	}
}
