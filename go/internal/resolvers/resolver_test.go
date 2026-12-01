package resolvers

import (
	"context"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
)

type fakeDaemonClient struct {
	connected   bool
	status      daemon.DaemonStatus
	groups      []*pbv1.GroupSummary
	mounts      *pbv1.ListSharesResponse
	leases      *pbv1.ListPoolLeasesResponse
	hits        []*pbv1.SearchHit
	swarmHealth map[string]*pbv1.SwarmStatus
}

func (f *fakeDaemonClient) IsConnected() bool           { return f.connected }
func (f *fakeDaemonClient) Status() daemon.DaemonStatus { return f.status }
func (f *fakeDaemonClient) ListGroups(context.Context) ([]*pbv1.GroupSummary, error) {
	return f.groups, nil
}
func (f *fakeDaemonClient) ListShareMounts(context.Context, string) (*pbv1.ListSharesResponse, error) {
	return f.mounts, nil
}
func (f *fakeDaemonClient) ListStorageLeases(context.Context, string) (*pbv1.ListPoolLeasesResponse, error) {
	return f.leases, nil
}
func (f *fakeDaemonClient) Search(context.Context, *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	return f.hits, nil
}
func (f *fakeDaemonClient) GetSwarmHealth(_ context.Context, groupID, ihv2 string) (*pbv1.SwarmStatus, error) {
	if f.swarmHealth != nil {
		if st, ok := f.swarmHealth[groupID+"|"+ihv2]; ok {
			return st, nil
		}
	}
	return nil, nil
}
func (f *fakeDaemonClient) BuildStreamURL(hitURL, groupID, piecesRoot string) string {
	if hitURL != "" {
		return hitURL
	}
	return "http://127.0.0.1:17420/stream/" + groupID + "/" + piecesRoot
}

func TestStreamResolverStrictTierPriorityAndNormalization(t *testing.T) {
	t.Parallel()

	fake := &fakeDaemonClient{
		connected: true,
		status:    daemon.DaemonStatus{Connected: true, UserID: "me-user"},
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-priv", Name: "Studio Friends", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE, DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
			{GroupId: "grp-pub", Name: "PeerPolis Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC, DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN},
		},
		leases: &pbv1.ListPoolLeasesResponse{
			Leases: []*pbv1.StorageLeaseInfo{
				{GroupId: "grp-priv", InfoHashV2Hex: "ih-local", PiecesRootHex: "pr-local"},
			},
		},
		hits: []*pbv1.SearchHit{
			// Tier 3 Public hit with high seed count
			{
				GroupId:         "grp-pub",
				GroupName:       "PeerPolis Public",
				InfoHashV2Hex:   "ih-pub",
				PiecesRootHex:   "pr-pub",
				FileName:        "01 - Café del Mar.flac",
				MimeType:        "audio/flac",
				SizeBytes:       35000000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN,
				Remote:          true,
				Tags: map[string]string{
					"artist":      "Energy 52",
					"album":       "Cafe Del Mar",
					"title":       "Café del Mar!",
					"duration_ms": "230000",
				},
			},
			// Tier 2 Private Group hit (not on local disk)
			{
				GroupId:         "grp-priv",
				GroupName:       "Studio Friends",
				InfoHashV2Hex:   "ih-priv",
				PiecesRootHex:   "pr-priv",
				FileName:        "01 - Cafe del Mar.opus",
				MimeType:        "audio/opus",
				SizeBytes:       8000000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				OwnerUserId:     "other-friend",
				Tags: map[string]string{
					"artist":      "Energy 52",
					"album":       "Cafe Del Mar",
					"title":       "Cafe del Mar",
					"duration_ms": "231000",
				},
			},
			// Tier 1 Local Pool hit (present in leases)
			{
				GroupId:         "grp-priv",
				GroupName:       "Studio Friends",
				InfoHashV2Hex:   "ih-local",
				PiecesRootHex:   "pr-local",
				FileName:        "01 - Cafe del Mar.mp3",
				MimeType:        "audio/mpeg",
				SizeBytes:       7000000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				OwnerUserId:     "other-friend",
				Tags: map[string]string{
					"artist":      "Energy 52",
					"album":       "Cafe Del Mar",
					"title":       "Cafe del Mar",
					"duration_ms": "230500",
				},
			},
			// Unrelated track that must be rejected
			{
				GroupId:       "grp-pub",
				PiecesRootHex: "pr-other",
				FileName:      "09 - Completely Different Song.flac",
				MimeType:      "audio/flac",
				Tags: map[string]string{
					"artist": "Someone Else",
					"title":  "Completely Different Song",
				},
			},
		},
		swarmHealth: map[string]*pbv1.SwarmStatus{
			"grp-pub|ih-pub": {
				GroupId:          "grp-pub",
				InfoHashV2Hex:    "ih-pub",
				SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN,
				ConnectedSeeders: 42,
				ActivePeers:      50,
			},
			"grp-priv|ih-priv": {
				GroupId:          "grp-priv",
				InfoHashV2Hex:    "ih-priv",
				SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				ConnectedSeeders: 3,
				ActivePeers:      4,
			},
		},
	}

	resolver := NewStreamResolver(fake, QualityLossless)
	res, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Cafe del Mar",
		ArtistName: "Energy 52",
		AlbumTitle: "Cafe del Mar",
		DurationMS: 230000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if !res.DaemonConnected || len(res.Candidates) != 3 {
		t.Fatalf("expected 3 ranked candidates, got %+v", res)
	}
	// Strict Tier 1 > Tier 2 > Tier 3 regardless of Tier 3 having 42 seeders and FLAC.
	if res.Candidates[0].Tier != TierLocal || res.Candidates[0].PiecesRoot != "pr-local" {
		t.Fatalf("expected Tier 1 local candidate first, got %+v", res.Candidates[0])
	}
	if res.Candidates[1].Tier != TierPrivateGroup || res.Candidates[1].PiecesRoot != "pr-priv" || res.Candidates[1].Visibility != "ISOLATED" {
		t.Fatalf("expected Tier 2 private candidate second, got %+v", res.Candidates[1])
	}
	if res.Candidates[2].Tier != TierPublicGroup || res.Candidates[2].PiecesRoot != "pr-pub" || res.Candidates[2].Visibility != "PUBLIC_OPEN" || res.Candidates[2].Seeders != 42 {
		t.Fatalf("expected Tier 3 public candidate third, got %+v", res.Candidates[2])
	}
	if res.Best == nil || res.Best.PiecesRoot != "pr-local" {
		t.Fatalf("expected Best to point to Tier 1 candidate, got %+v", res.Best)
	}
}

func TestStreamResolverDurationProximityAndEmptyOrOffline(t *testing.T) {
	t.Parallel()

	// Offline daemon returns graceful empty result with warning.
	offline := NewStreamResolver(&fakeDaemonClient{connected: false}, QualityLossless)
	offRes, err := offline.Resolve(context.Background(), metadata.TrackMeta{Title: "Song", ArtistName: "Artist"}, ResolveOptions{})
	if err != nil || offRes.DaemonConnected || len(offRes.Candidates) != 0 || offRes.Warning == "" {
		t.Fatalf("unexpected offline result: %+v err=%v", offRes, err)
	}

	// Duration proximity breaks tie between exact-length version and long extended remix.
	fake := &fakeDaemonClient{
		connected: true,
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-pub", Name: "Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC},
		},
		hits: []*pbv1.SearchHit{
			{
				GroupId:       "grp-pub",
				PiecesRootHex: "pr-long",
				FileName:      "Around the World.flac",
				MimeType:      "audio/flac",
				Tags:          map[string]string{"artist": "Daft Punk", "title": "Around the World", "duration_ms": "540000"},
			},
			{
				GroupId:       "grp-pub",
				PiecesRootHex: "pr-exact",
				FileName:      "Around the World.flac",
				MimeType:      "audio/flac",
				Tags:          map[string]string{"artist": "Daft Punk", "title": "Around the World", "duration_ms": "429000"},
			},
		},
	}

	resolver := NewStreamResolver(fake, QualityLossless)
	res, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Around the World",
		ArtistName: "Daft Punk",
		DurationMS: 429500,
	}, ResolveOptions{})
	if err != nil || res.Best == nil || res.Best.PiecesRoot != "pr-exact" {
		t.Fatalf("expected exact-duration candidate to rank first, got %+v err=%v", res, err)
	}

	// No peer hosts requested track -> graceful empty result without error.
	emptyRes, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Nonexistent Track XYZ",
		ArtistName: "Nobody",
	}, ResolveOptions{})
	if err != nil || len(emptyRes.Candidates) != 0 || emptyRes.Best != nil {
		t.Fatalf("expected empty candidate result, got %+v err=%v", emptyRes, err)
	}
}
