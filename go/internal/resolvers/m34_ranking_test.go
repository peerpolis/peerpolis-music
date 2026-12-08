package resolvers

import (
	"context"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM34DefaultSourceOrderTrackAndAlbum(t *testing.T) {
	t.Parallel()

	policy := DefaultSourceRankingPolicy()

	tracks := []StreamCandidate{
		{CandidateID: "youtube", Tier: TierExternal, Delivery: DeliveryYouTubeMusic, ProviderKind: ProviderKindYouTubeMusic, YouTubeVideoID: "dQw4w9WgXcQ", RelevanceTier: 2, Codec: "OPUS", Score: 96},
		{CandidateID: "swarm", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 100, Score: 95},
		{CandidateID: "group", Tier: TierPublicGroup, Delivery: DeliveryPeerPolis, Codec: "FLAC", Seeders: 20, Score: 90},
		{CandidateID: "debrid", Tier: TierExternal, Delivery: DeliveryDebrid, DebridStatus: DebridStatusCached, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 85},
		{CandidateID: "archive", Tier: TierExternal, Delivery: DeliveryArchive, ProviderKind: ProviderKindArchive, ArchiveIdentifier: "item-1", RelevanceTier: 2, Codec: "FLAC", Score: 80},
		{CandidateID: "local", Tier: TierLocal, IsLocal: true, Codec: "MP3", Score: 60},
	}
	RankCandidatesWithPolicy(tracks, policy)
	gotTrackOrder := []string{tracks[0].CandidateID, tracks[1].CandidateID, tracks[2].CandidateID, tracks[3].CandidateID, tracks[4].CandidateID, tracks[5].CandidateID}
	wantTrackOrder := []string{"local", "archive", "debrid", "group", "swarm", "youtube"}
	for i := range wantTrackOrder {
		if gotTrackOrder[i] != wantTrackOrder[i] {
			t.Fatalf("track order = %v, want %v", gotTrackOrder, wantTrackOrder)
		}
	}

	albums := []AlbumSource{
		{SourceID: "s1", SourceKey: "ext:ytm", Tier: TierExternal, Delivery: DeliveryYouTubeMusic, ProviderKind: ProviderKindYouTubeMusic, YouTubeAlbumID: "MPREb_1", Percent: 100, Downloadable: true, Quality: "lossy", Codec: "OPUS", ReleaseTitle: "YouTube"},
		{SourceID: "s2", SourceKey: "ext:swarm", Tier: TierExternal, Delivery: DeliverySwarm, Percent: 100, Downloadable: true, Quality: "lossless", Codec: "FLAC", Seeders: 100, ReleaseTitle: "Swarm"},
		{SourceID: "s3", SourceKey: "grp:pub", Tier: TierPublicGroup, Delivery: DeliveryPeerPolis, Percent: 100, Downloadable: true, Quality: "lossless", Codec: "FLAC", Seeders: 20, ReleaseTitle: "Group"},
		{SourceID: "s4", SourceKey: "ext:deb", Tier: TierExternal, Delivery: DeliveryDebrid, DebridStatus: DebridStatusCached, Percent: 100, Downloadable: true, Quality: "lossless", Codec: "FLAC", Seeders: 10, ReleaseTitle: "Debrid"},
		{SourceID: "s5", SourceKey: "ext:arc", Tier: TierExternal, Delivery: DeliveryArchive, ProviderKind: ProviderKindArchive, ArchiveIdentifier: "ia-1", Percent: 100, Downloadable: true, Quality: "lossless", Codec: "FLAC", Seeders: 0, ReleaseTitle: "Archive"},
		{SourceID: "s6", SourceKey: "loc:1", Tier: TierLocal, Percent: 100, Downloadable: true, Quality: "lossy", Codec: "MP3", ReleaseTitle: "Local"},
	}
	SortAlbumSourcesWithPolicy(albums, policy)
	gotAlbumKeys := []string{albums[0].SourceKey, albums[1].SourceKey, albums[2].SourceKey, albums[3].SourceKey, albums[4].SourceKey, albums[5].SourceKey}
	wantAlbumKeys := []string{"loc:1", "ext:arc", "ext:deb", "grp:pub", "ext:swarm", "ext:ytm"}
	for i := range wantAlbumKeys {
		if gotAlbumKeys[i] != wantAlbumKeys[i] {
			t.Fatalf("album order = %v, want %v", gotAlbumKeys, wantAlbumKeys)
		}
		if albums[i].SourceID != "src_"+string(rune('1'+i)) {
			t.Fatalf("album[%d].SourceID = %q", i, albums[i].SourceID)
		}
	}
}

func TestM34CustomPermutationsAndInvariants(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		order     []string
		wantFirst []string
	}{
		{
			name:      "groups first then swarm then debrid then archive",
			order:     []string{SourceKindPeerPolisGroup, SourceKindPublicSwarm, SourceKindDebridCached, SourceKindArchive},
			wantFirst: []string{"local", "group", "swarm", "debrid", "archive"},
		},
		{
			name:      "debrid first then archive then swarm then groups",
			order:     []string{SourceKindDebridCached, SourceKindArchive, SourceKindPublicSwarm, SourceKindPeerPolisGroup},
			wantFirst: []string{"local", "debrid", "archive", "swarm", "group"},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			policy := DefaultSourceRankingPolicy()
			policy.SourceOrder = tc.order

			tracks := []StreamCandidate{
				{CandidateID: "swarm", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 80},
				{CandidateID: "group", Tier: TierPrivateGroup, Delivery: DeliveryPeerPolis, Codec: "FLAC", Seeders: 10, Score: 80},
				{CandidateID: "debrid", Tier: TierExternal, Delivery: DeliveryDebrid, DebridStatus: DebridStatusCached, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 80},
				{CandidateID: "archive", Tier: TierExternal, Delivery: DeliveryArchive, ProviderKind: ProviderKindArchive, ArchiveIdentifier: "ia-1", RelevanceTier: 2, Codec: "FLAC", Score: 80},
				{CandidateID: "local", Tier: TierLocal, IsLocal: true, Codec: "MP3", Score: 50},
			}
			RankCandidatesWithPolicy(tracks, policy)
			for i, want := range tc.wantFirst {
				if tracks[i].CandidateID != want {
					t.Fatalf("tracks[%d] = %q, want %q", i, tracks[i].CandidateID, want)
				}
			}
		})
	}

	// Relevance safety invariant: lower-relevance Archive/Debrid must NEVER beat higher-relevance Swarm.
	relPolicy := DefaultSourceRankingPolicy()
	relCands := []StreamCandidate{
		{CandidateID: "weak-archive", Tier: TierExternal, Delivery: DeliveryArchive, ProviderKind: ProviderKindArchive, ArchiveIdentifier: "ia-weak", RelevanceTier: 1, Score: 99},
		{CandidateID: "exact-swarm", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Score: 70},
	}
	RankCandidatesWithPolicy(relCands, relPolicy)
	if relCands[0].CandidateID != "exact-swarm" {
		t.Fatalf("higher RelevanceTier must win over source_order, got %+v", relCands)
	}

	// Album coverage & downloadability invariants.
	albumPolicy := DefaultSourceRankingPolicy()
	albumList := []AlbumSource{
		{SourceKey: "blocked-archive", Tier: TierExternal, Delivery: DeliveryArchive, ArchiveIdentifier: "ia", Percent: 100, Downloadable: false},
		{SourceKey: "partial-archive", Tier: TierExternal, Delivery: DeliveryArchive, ArchiveIdentifier: "ia2", Percent: 50, Downloadable: true},
		{SourceKey: "full-swarm", Tier: TierExternal, Delivery: DeliverySwarm, Percent: 100, Downloadable: true},
	}
	SortAlbumSourcesWithPolicy(albumList, albumPolicy)
	if albumList[0].SourceKey != "full-swarm" || albumList[1].SourceKey != "partial-archive" || albumList[2].SourceKey != "blocked-archive" {
		t.Fatalf("album invariants violated: %+v", albumList)
	}
}

func TestM34QualityProfileAndDeterministicTieBreakers(t *testing.T) {
	t.Parallel()

	// Lossless vs Fastest within the same source-kind bucket.
	candsLossless := []StreamCandidate{
		{CandidateID: "mp3-fast", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "MP3", Seeders: 500, Score: 90, SizeBytes: 100},
		{CandidateID: "flac-slow", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 5, Score: 85, SizeBytes: 500},
	}
	pLossless := DefaultSourceRankingPolicy()
	pLossless.QualityProfile = QualityLossless
	RankCandidatesWithPolicy(candsLossless, pLossless)
	if candsLossless[0].CandidateID != "flac-slow" {
		t.Fatalf("lossless profile expected flac-slow first, got %+v", candsLossless)
	}

	candsFastest := append([]StreamCandidate(nil), candsLossless...)
	pFastest := DefaultSourceRankingPolicy()
	pFastest.QualityProfile = QualityFastest
	RankCandidatesWithPolicy(candsFastest, pFastest)
	if candsFastest[0].CandidateID != "mp3-fast" {
		t.Fatalf("fastest profile expected mp3-fast first, got %+v", candsFastest)
	}

	// Deterministic tie-breakers: ProviderPriority -> SizeBytes -> CandidateID.
	ties := []StreamCandidate{
		{CandidateID: "b-small", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 80, ProviderPriority: 2, SizeBytes: 100},
		{CandidateID: "c-prio1", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 80, ProviderPriority: 1, SizeBytes: 50},
		{CandidateID: "a-tie-id", Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Codec: "FLAC", Seeders: 10, Score: 80, ProviderPriority: 2, SizeBytes: 200},
	}
	RankCandidatesWithPolicy(ties, pLossless)
	if ties[0].CandidateID != "c-prio1" || ties[1].CandidateID != "a-tie-id" || ties[2].CandidateID != "b-small" {
		t.Fatalf("deterministic tie-break failed: %+v", ties)
	}
}

func TestM34DescribeSourceOrderAndResolveMetadata(t *testing.T) {
	t.Parallel()

	policy := SourceRankingPolicy{
		SourceOrder:           []string{SourceKindDebridCached, SourceKindArchive, SourceKindPeerPolisGroup, SourceKindPublicSwarm},
		QualityProfile:        QualityFastest,
		PreferPeerPolisGroups: true,
		PreferDebridOverSwarm: true,
	}
	summary := DescribeSourceOrder(policy)
	for _, want := range []string{"Local", "Debrid Cached", "Internet Archive", "PeerPolis Groups", "Public Swarm", "YouTube Music", "Fastest Start"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("DescribeSourceOrder(%q) missing %q", summary, want)
		}
	}

	r := NewStreamResolver(nil, QualityLossless)
	r.SetSourceOrder([]string{SourceKindPublicSwarm, SourceKindArchive})
	res, err := r.Resolve(context.Background(), metadata.TrackMeta{Title: "Song", ArtistName: "Artist"}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(res.SourceOrderApplied) != 5 || res.SourceOrderApplied[0] != SourceKindPublicSwarm || res.SourceOrderApplied[1] != SourceKindArchive || res.SourceOrderApplied[4] != SourceKindYouTubeMusic {
		t.Fatalf("SourceOrderApplied = %v", res.SourceOrderApplied)
	}
	if !strings.Contains(res.OrderingSummary, "Public Swarm → Internet Archive") {
		t.Fatalf("OrderingSummary = %q", res.OrderingSummary)
	}
}
