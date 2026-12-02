package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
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

type stubExternalResolver struct {
	id       string
	kind     string
	name     string
	priority int
	delay    time.Duration
	cands    []StreamCandidate
	err      error
	calls    atomic.Int32
}

func (s *stubExternalResolver) ID() string    { return s.id }
func (s *stubExternalResolver) Kind() string  { return s.kind }
func (s *stubExternalResolver) Name() string  { return s.name }
func (s *stubExternalResolver) Priority() int { return s.priority }
func (s *stubExternalResolver) Resolve(ctx context.Context, _ metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	s.calls.Add(1)
	if s.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.delay):
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	out := make([]StreamCandidate, len(s.cands))
	copy(out, s.cands)
	return out, nil
}

type mockExternalBridge struct {
	supported      bool
	inspectCalls   atomic.Int32
	openCalls      atomic.Int32
	inspectResp    *pbv1.InspectExternalTorrentResponse
	inspectErr     error
	openResp       *pbv1.OpenExternalPublicStreamResponse
	openErr        error
	lastOpenFileIx int32
}

func (m *mockExternalBridge) SupportsExternalStreams() bool { return m.supported }
func (m *mockExternalBridge) InspectExternalTorrent(_ context.Context, _ *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	m.inspectCalls.Add(1)
	if m.inspectErr != nil {
		return nil, m.inspectErr
	}
	return m.inspectResp, nil
}
func (m *mockExternalBridge) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	m.openCalls.Add(1)
	m.lastOpenFileIx = req.GetFileIndex()
	if m.openErr != nil {
		return nil, m.openErr
	}
	return m.openResp, nil
}

func TestStreamResolverFourTierRankingFallbackDedupAndFanOut(t *testing.T) {
	t.Parallel()

	fake := &fakeDaemonClient{
		connected: true,
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-pub", Name: "PeerPolis Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC},
		},
		hits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-pub",
				GroupName:       "PeerPolis Public",
				InfoHashV2Hex:   "ih-pub-mp3",
				PiecesRootHex:   "pr-pub-mp3",
				FileName:        "03 - Digital Love.mp3",
				MimeType:        "audio/mpeg",
				SizeBytes:       7000000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN,
				Remote:          true,
				Tags:            map[string]string{"artist": "Daft Punk", "album": "Discovery", "title": "Digital Love"},
			},
		},
		swarmHealth: map[string]*pbv1.SwarmStatus{
			"grp-pub|ih-pub-mp3": {ConnectedSeeders: 2, ActivePeers: 3, SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN},
		},
	}

	track := metadata.TrackMeta{
		Title:       "Digital Love",
		ArtistName:  "Daft Punk",
		AlbumTitle:  "Discovery",
		TrackNumber: 3,
	}

	addonA := &stubExternalResolver{
		id:       "addon-a",
		kind:     ProviderKindHTTPAddon,
		name:     "Addon A",
		priority: 1,
		cands: []StreamCandidate{
			{
				InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				MagnetURI:    "magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Trackers:     []string{"http://tracker1.invalid/announce"},
				ReleaseTitle: "Daft Punk - Discovery (FLAC)",
				Codec:        "FLAC",
				Seeders:      80,
				Leechers:     5,
			},
		},
	}
	// Addon B returns the exact same infoHash (should deduplicate and merge trackers) + a distinct MP3 candidate.
	addonB := &stubExternalResolver{
		id:       "addon-b",
		kind:     ProviderKindTorznab,
		name:     "Torznab B",
		priority: 2,
		cands: []StreamCandidate{
			{
				InfoHash:     "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				MagnetURI:    "magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Trackers:     []string{"http://tracker2.invalid/announce"},
				ReleaseTitle: "Daft Punk - Discovery (FLAC)",
				Codec:        "FLAC",
				Seeders:      95,
				Leechers:     4,
			},
			{
				InfoHash:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				MagnetURI:    "magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				ReleaseTitle: "Daft Punk - Discovery (MP3 320)",
				Codec:        "MP3",
				BitrateKbps:  320,
				Seeders:      120,
			},
		},
	}
	// Failing/slow provider must be isolated without blocking others.
	deadAddon := &stubExternalResolver{
		id:       "dead-addon",
		kind:     ProviderKindSubprocessPlugin,
		name:     "Dead Plugin",
		priority: 3,
		err:      errors.New("plugin crashed"),
	}
	slowAddon := &stubExternalResolver{
		id:       "slow-addon",
		kind:     ProviderKindHTTPAddon,
		name:     "Slow Addon",
		priority: 4,
		delay:    2 * time.Second,
	}

	resolver := NewStreamResolver(fake, QualityLossless)
	resolver.RegisterExternalResolver(addonA)
	resolver.RegisterExternalResolver(addonB)
	resolver.RegisterExternalResolver(deadAddon)
	resolver.RegisterExternalResolver(slowAddon)

	// 1. PreferPeerPolisGroups=true with include_external=true: PeerPolis Tier 3 still ranks above Tier 4 FLAC.
	includeExt := true
	res, err := resolver.Resolve(context.Background(), track, ResolveOptions{
		IncludeExternal: &includeExt,
		ProviderTimeout: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Resolve with include_external failed: %v", err)
	}
	if !res.ExternalAvailable || !res.ExternalQueried {
		t.Fatalf("expected external available & queried: %+v", res)
	}
	if len(res.ProviderErrors) != 2 {
		t.Fatalf("expected 2 isolated provider errors (dead + slow timeout), got %+v", res.ProviderErrors)
	}
	// 1 PeerPolis candidate + 2 deduplicated Tier 4 candidates = 3 total.
	if len(res.Candidates) != 3 {
		t.Fatalf("expected 3 deduplicated candidates, got %d: %+v", len(res.Candidates), res.Candidates)
	}
	if res.Candidates[0].Tier != TierPublicGroup {
		t.Fatalf("with PreferPeerPolisGroups=true expected Tier 3 first, got %+v", res.Candidates[0])
	}
	// Deduplicated FLAC candidate should keep 95 seeders and merged 2 trackers.
	var flacCand StreamCandidate
	for _, c := range res.Candidates {
		if c.InfoHash == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
			flacCand = c
		}
	}
	if flacCand.Seeders != 95 || len(flacCand.Trackers) != 2 {
		t.Fatalf("expected deduplicated candidate with 95 seeders and 2 merged trackers, got %+v", flacCand)
	}

	// 2. PreferPeerPolisGroups=false: high-seed Tier 4 FLAC outranks low-seed Tier 3 MP3 under lossless profile.
	preferPP := false
	resNoPref, err := resolver.Resolve(context.Background(), track, ResolveOptions{
		PreferPeerPolisGroups: &preferPP,
		IncludeExternal:       &includeExt,
		ProviderTimeout:       80 * time.Millisecond,
	})
	if err != nil || resNoPref.Best == nil || resNoPref.Best.Tier != TierExternal || resNoPref.Best.Codec != "FLAC" {
		t.Fatalf("expected Tier 4 FLAC first when PreferPeerPolisGroups=false, got best=%+v err=%v", resNoPref.Best, err)
	}

	// 3. Ask First mode when Tiers 1-3 miss: does NOT query Tier 4 until include_external=true.
	emptyDaemon := &fakeDaemonClient{connected: true}
	askResolver := NewStreamResolver(emptyDaemon, QualityLossless)
	askResolver.SetPreferences(QualityLossless, true, FallbackAsk)
	askStub := &stubExternalResolver{
		id:       "ask-addon",
		kind:     ProviderKindHTTPAddon,
		name:     "Ask Addon",
		priority: 1,
		cands:    []StreamCandidate{{InfoHash: "dddddddddddddddddddddddddddddddddddddddd", Codec: "FLAC", Seeders: 10}},
	}
	askResolver.RegisterExternalResolver(askStub)

	askRes, err := askResolver.Resolve(context.Background(), track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Ask First resolve failed: %v", err)
	}
	if !askRes.ExternalAvailable || askRes.ExternalQueried || !askRes.ExternalFallbackNeeded || askStub.calls.Load() != 0 {
		t.Fatalf("Ask First should defer Tier 4 query: res=%+v calls=%d", askRes, askStub.calls.Load())
	}

	// Auto mode queries Tier 4 automatically when Tiers 1-3 miss.
	askResolver.SetPreferences(QualityLossless, true, FallbackAuto)
	autoRes, err := askResolver.Resolve(context.Background(), track, ResolveOptions{})
	if err != nil || !autoRes.ExternalQueried || autoRes.ExternalFallbackNeeded || len(autoRes.Candidates) != 1 || askStub.calls.Load() != 1 {
		t.Fatalf("Auto fallback should query Tier 4 automatically: res=%+v calls=%d err=%v", autoRes, askStub.calls.Load(), err)
	}
}

func TestStreamResolverOpenCandidateEndToEnd(t *testing.T) {
	t.Parallel()

	fake := &fakeDaemonClient{connected: true}
	bridge := &mockExternalBridge{
		supported: true,
		inspectResp: &pbv1.InspectExternalTorrentResponse{
			InfoHash:    "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			TorrentName: "Daft Punk - Discovery (2001) FLAC",
			Files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Discovery/cover.jpg", SizeBytes: 90000},
				{FileIndex: 1, Path: "Discovery/01 - One More Time.flac", SizeBytes: 38000000},
				{FileIndex: 2, Path: "Discovery/03 - Digital Love.flac", SizeBytes: 34000000},
			},
		},
		openResp: &pbv1.OpenExternalPublicStreamResponse{
			InfoHash:  "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
			FileIndex: 2,
			FilePath:  "Discovery/03 - Digital Love.flac",
			SizeBytes: 34000000,
			MimeType:  "audio/flac",
			StreamUrl: "http://127.0.0.1:17420/stream/external/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee/2",
			SwarmStats: &pbv1.SwarmStats{
				Seeders:  33,
				Leechers: 5,
				Peers:    38,
			},
		},
	}

	resolver := NewStreamResolver(fake, QualityLossless)
	resolver.SetExternalBridge(bridge)

	track := metadata.TrackMeta{
		Title:       "Digital Love",
		ArtistName:  "Daft Punk",
		AlbumTitle:  "Discovery",
		TrackNumber: 3,
	}

	// 1. Unknown file_index triggers InspectExternalTorrent -> TrackMatcher -> OpenExternalPublicStream.
	cand := StreamCandidate{
		Tier:            TierExternal,
		ProviderID:      "addon-1",
		ProviderKind:    ProviderKindHTTPAddon,
		ProviderName:    "Test Addon",
		InfoHash:        "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		MagnetURI:       "magnet:?xt=urn:btih:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		RequiresInspect: true,
	}
	opened, err := resolver.OpenCandidate(context.Background(), cand, track, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate Tier 4 failed: %v", err)
	}
	if bridge.inspectCalls.Load() != 1 || bridge.openCalls.Load() != 1 || bridge.lastOpenFileIx != 2 {
		t.Fatalf("expected Inspect(1) + Open(1, idx=2), got inspect=%d open=%d idx=%d",
			bridge.inspectCalls.Load(), bridge.openCalls.Load(), bridge.lastOpenFileIx)
	}
	if opened.Candidate.StreamURL != "http://127.0.0.1:17420/stream/external/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee/2" ||
		opened.Candidate.Visibility != "PUBLIC_OPEN" ||
		opened.Candidate.Seeders != 33 || opened.Candidate.Leechers != 5 || opened.Candidate.RequiresInspect {
		t.Fatalf("unexpected opened candidate: %+v", opened)
	}

	// 2. Known file_index skips InspectExternalTorrent directly to OpenExternalPublicStream.
	knownIdx := int32(2)
	candKnown := cand
	candKnown.FileIndex = &knownIdx
	candKnown.RequiresInspect = false
	if _, err := resolver.OpenCandidate(context.Background(), candKnown, track, QualityLossless); err != nil {
		t.Fatalf("OpenCandidate with known file_index failed: %v", err)
	}
	if bridge.inspectCalls.Load() != 1 || bridge.openCalls.Load() != 2 {
		t.Fatalf("expected InspectExternalTorrent to be skipped when file_index is known")
	}

	// 3. Unsupported daemon returns clear capability error.
	resolver.SetExternalBridge(&mockExternalBridge{supported: false})
	if _, err := resolver.OpenCandidate(context.Background(), cand, track, QualityLossless); err == nil {
		t.Fatal("expected error when ExternalTorrentBridge is unsupported")
	}
}

func TestStreamResolverLazyDownloadURLDiscographyScoringAndProviderWarning(t *testing.T) {
	t.Parallel()

	const lazyHash = "ffffffffffffffffffffffffffffffffffffffff"
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/lazy" {
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+lazyHash+"&tr=http%3A%2F%2Ftracker.local%2Fannounce")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer dlSrv.Close()

	fake := &fakeDaemonClient{connected: true}
	bridge := &mockExternalBridge{
		supported: true,
		inspectResp: &pbv1.InspectExternalTorrentResponse{
			InfoHash:    lazyHash,
			TorrentName: "Artist - Discography",
			Files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Artist - Discography/1995 - Album Name/CD1/03. Track Name.flac", SizeBytes: 30000000},
			},
		},
		openResp: &pbv1.OpenExternalPublicStreamResponse{
			InfoHash:  lazyHash,
			FileIndex: 0,
			FilePath:  "Artist - Discography/1995 - Album Name/CD1/03. Track Name.flac",
			SizeBytes: 30000000,
			MimeType:  "audio/flac",
			StreamUrl: "http://127.0.0.1:17420/stream/external/" + lazyHash + "/0",
		},
	}

	resolver := NewStreamResolver(fake, QualityLossless)
	resolver.SetExternalBridge(bridge)
	resolver.SetDownloadHTTPClient(dlSrv.Client(), "")

	track := metadata.TrackMeta{
		Title:       "Track Name",
		ArtistName:  "Artist",
		AlbumTitle:  "Album Name",
		TrackNumber: 3,
		DiscNumber:  1,
	}

	// 1. Lazy DownloadURL resolution inside OpenCandidate.
	opened, err := resolver.OpenCandidate(context.Background(), StreamCandidate{
		Tier:            TierExternal,
		ProviderID:      "tz-1",
		ProviderKind:    ProviderKindTorznab,
		ProviderName:    "Jackett",
		DownloadURL:     dlSrv.URL + "/dl/lazy",
		ReleaseTitle:    "Artist - Discography [FLAC]",
		RequiresInspect: true,
	}, track, QualityLossless)
	if err != nil {
		t.Fatalf("lazy DownloadURL OpenCandidate failed: %v", err)
	}
	if opened.Candidate.InfoHash != lazyHash || opened.Candidate.StreamURL != "http://127.0.0.1:17420/stream/external/"+lazyHash+"/0" {
		t.Fatalf("unexpected opened lazy candidate: %+v", opened)
	}

	// 2. Discography outranks unrelated album by the same artist when exact album is absent.
	discScore := scoreExternalCandidate(track, StreamCandidate{
		ReleaseTitle: "Artist - Complete Discography [FLAC]",
		Codec:        "FLAC",
		Seeders:      20,
	}, QualityLossless)
	otherAlbumScore := scoreExternalCandidate(track, StreamCandidate{
		ReleaseTitle: "Artist - Different Album [FLAC]",
		Codec:        "FLAC",
		Seeders:      20,
	}, QualityLossless)
	if discScore <= otherAlbumScore {
		t.Fatalf("expected discography score (%.1f) > unrelated album score (%.1f)", discScore, otherAlbumScore)
	}

	// 3. When Tiers 1-3 miss and external providers error, Warning surfaces the provider failure.
	errResolver := NewStreamResolver(fake, QualityLossless)
	errResolver.RegisterExternalResolver(&stubExternalResolver{
		id:       "bad-tz",
		kind:     ProviderKindTorznab,
		name:     "Local Jackett",
		priority: 1,
		err:      errors.New("torznab Local Jackett returned HTTP 401"),
	})
	res, err := errResolver.Resolve(context.Background(), track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(res.Candidates) != 0 || len(res.ProviderErrors) != 1 || !strings.Contains(res.Warning, "Local Jackett") || !strings.Contains(res.Warning, "401") {
		t.Fatalf("expected provider error warning to surface, got res=%+v", res)
	}
}

type scriptedExternalBridge struct {
	inspectFn func(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error)
	openFn    func(ctx context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error)
	inspects  int
	opens     int
}

func (b *scriptedExternalBridge) SupportsExternalStreams() bool { return true }

func (b *scriptedExternalBridge) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.inspects++
	return b.inspectFn(ctx, req)
}

func (b *scriptedExternalBridge) OpenExternalPublicStream(ctx context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	b.opens++
	return b.openFn(ctx, req)
}

func TestStreamResolverMultiCandidateFallbackAndDebugTrace(t *testing.T) {
	t.Parallel()

	track := metadata.TrackMeta{
		Title:       "Smells Like Teen Spirit",
		ArtistName:  "Nirvana",
		AlbumTitle:  "Nevermind",
		TrackNumber: 1,
		DurationMS:  301000,
	}

	c1 := StreamCandidate{
		CandidateID:     "ext:c1",
		Tier:            TierExternal,
		ProviderName:    "Local Jackett",
		ReleaseTitle:    "Nirvana - Nevermind (Bad Torrent)",
		InfoHash:        "1111111111111111111111111111111111111111",
		RelevanceTier:   RelevanceExactAlbumTrack,
		RelevanceScore:  94,
		RelevanceReason: "exact artist + album match",
	}
	c2 := StreamCandidate{
		CandidateID:     "ext:c2",
		Tier:            TierExternal,
		ProviderName:    "Local Jackett",
		ReleaseTitle:    "Nirvana - Nevermind (1991) [FLAC]",
		InfoHash:        "2222222222222222222222222222222222222222",
		RelevanceTier:   RelevanceExactAlbumTrack,
		RelevanceScore:  94,
		RelevanceReason: "exact artist + album match",
	}
	c3 := StreamCandidate{
		CandidateID:     "ext:c3",
		Tier:            TierExternal,
		ProviderName:    "Local Jackett",
		ReleaseTitle:    "Nirvana - Complete Discography [FLAC]",
		InfoHash:        "3333333333333333333333333333333333333333",
		RelevanceTier:   RelevanceArtistCollection,
		RelevanceScore:  72,
		RelevanceReason: "artist discography/collection match",
	}

	// 1. Candidate #1 fails TrackMatcher (wrong files inside torrent) -> candidate #2 succeeds automatically.
	dbgMgr := debuglog.NewManager(debuglog.Options{Enabled: true})
	t.Cleanup(func() { _ = dbgMgr.Close() })

	bridgeFallback := &scriptedExternalBridge{
		inspectFn: func(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
			if req.GetInfoHash() == c1.InfoHash {
				return &pbv1.InspectExternalTorrentResponse{
					InfoHash:    c1.InfoHash,
					TorrentName: "Unrelated Wrong Files",
					Files: []*pbv1.ExternalTorrentFile{
						{FileIndex: 0, Path: "01 - Completely Different Song.flac", SizeBytes: 25000000},
					},
				}, nil
			}
			return &pbv1.InspectExternalTorrentResponse{
				InfoHash:    c2.InfoHash,
				TorrentName: "Nirvana - Nevermind (1991) [FLAC]",
				Files: []*pbv1.ExternalTorrentFile{
					{FileIndex: 0, Path: "01. Smells Like Teen Spirit.flac", SizeBytes: 34000000},
					{FileIndex: 1, Path: "02. In Bloom.flac", SizeBytes: 29000000},
				},
			}, nil
		},
		openFn: func(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
			return &pbv1.OpenExternalPublicStreamResponse{
				InfoHash:  req.GetInfoHash(),
				FileIndex: req.GetFileIndex(),
				FilePath:  "01. Smells Like Teen Spirit.flac",
				MimeType:  "audio/flac",
				StreamUrl: "http://127.0.0.1:17420/stream/external/" + req.GetInfoHash() + "/0",
			}, nil
		},
	}

	fake := &fakeDaemonClient{connected: true}
	r := NewStreamResolver(fake, QualityLossless)
	r.SetExternalBridge(bridgeFallback)
	r.SetDebugManager(dbgMgr)

	opened, err := r.OpenBestCandidate(context.Background(), []StreamCandidate{c1, c2, c3}, track, QualityLossless, 3)
	if err != nil {
		t.Fatalf("OpenBestCandidate expected fallback success on #2, got err: %v", err)
	}
	if opened.AttemptedCount != 2 || opened.Candidate.InfoHash != c2.InfoHash {
		t.Fatalf("expected AttemptedCount=2 and InfoHash=%s, got %+v", c2.InfoHash, opened)
	}
	if bridgeFallback.inspects != 2 || bridgeFallback.opens != 1 {
		t.Fatalf("expected 2 inspects and 1 open, got inspects=%d opens=%d", bridgeFallback.inspects, bridgeFallback.opens)
	}

	traces := dbgMgr.Traces(5)
	if len(traces) != 1 || len(traces[0].OpenAttempts) != 2 {
		t.Fatalf("expected 1 open trace with 2 attempts, got %+v", traces)
	}
	if traces[0].OpenAttempts[0].OK || !traces[0].OpenAttempts[1].OK {
		t.Fatalf("unexpected attempt outcomes in trace: %+v", traces[0].OpenAttempts)
	}

	// 2. Daemon ErrExternalStreamsUnsupported must fail fast on attempt #1 without retrying c2/c3.
	bridgeUnsupported := &scriptedExternalBridge{
		inspectFn: func(_ context.Context, _ *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
			return nil, fmt.Errorf("%w: unknown method InspectExternalTorrent", daemon.ErrExternalStreamsUnsupported)
		},
		openFn: func(_ context.Context, _ *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
			return nil, errors.New("should not be called")
		},
	}
	r.SetExternalBridge(bridgeUnsupported)
	if _, err := r.OpenBestCandidate(context.Background(), []StreamCandidate{c1, c2, c3}, track, QualityLossless, 3); err == nil {
		t.Fatal("expected error for ErrExternalStreamsUnsupported")
	}
	if bridgeUnsupported.inspects != 1 {
		t.Fatalf("expected fail-fast (1 inspect) on ErrExternalStreamsUnsupported, got %d", bridgeUnsupported.inspects)
	}

	// 3. All 3 candidates fail -> returns full un-truncated diagnostic error covering all 3 attempts.
	bridgeAllFail := &scriptedExternalBridge{
		inspectFn: func(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
			return nil, fmt.Errorf("BEP 9 metadata timeout for %s", req.GetInfoHash()[:8])
		},
		openFn: func(_ context.Context, _ *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
			return nil, errors.New("unreachable")
		},
	}
	r.SetExternalBridge(bridgeAllFail)
	_, err = r.OpenBestCandidate(context.Background(), []StreamCandidate{c1, c2, c3}, track, QualityLossless, 3)
	if err == nil {
		t.Fatal("expected combined failure error")
	}
	if bridgeAllFail.inspects != 3 {
		t.Fatalf("expected 3 attempts, got %d", bridgeAllFail.inspects)
	}
	for _, substr := range []string{"failed to open stream after 3 attempts", "[1/3", "[2/3", "[3/3", "11111111", "22222222", "33333333"} {
		if !strings.Contains(err.Error(), substr) {
			t.Fatalf("expected diagnostic error containing %q, got: %v", substr, err)
		}
	}
}
