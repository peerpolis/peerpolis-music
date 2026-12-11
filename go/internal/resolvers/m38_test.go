package resolvers

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type m38MockDaemon struct {
	*fakeDaemonClient
	ytSupported      bool
	probeResp        *pbv1.ProbeYouTubeResponse
	probeErr         error
	searchResp       *pbv1.SearchYouTubeResponse
	searchErr        error
	albumResp        *pbv1.GetYouTubeAlbumResponse
	albumErr         error
	openResp         *pbv1.OpenYouTubeStreamResponse
	openErr          error
	archiveSupported bool
	archiveItems     *pbv1.SearchArchiveResponse

	searchCalls atomic.Int32
	openCalls   atomic.Int32
	albumCalls  atomic.Int32
	lastOpenReq *pbv1.OpenYouTubeStreamRequest
}

func newM38MockDaemon(connected bool) *m38MockDaemon {
	return &m38MockDaemon{
		fakeDaemonClient: &fakeDaemonClient{
			connected: connected,
			status:    daemon.DaemonStatus{Connected: connected, UserID: "node-m38"},
		},
		ytSupported: true,
	}
}

func (m *m38MockDaemon) SupportsYouTube() bool { return m.ytSupported }
func (m *m38MockDaemon) ProbeYouTube(context.Context, *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	if m.probeErr != nil {
		return nil, m.probeErr
	}
	if m.probeResp != nil {
		return m.probeResp, nil
	}
	return &pbv1.ProbeYouTubeResponse{Enabled: true, State: pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY}, nil
}
func (m *m38MockDaemon) SearchYouTube(context.Context, *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	m.searchCalls.Add(1)
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	if m.searchResp != nil {
		return m.searchResp, nil
	}
	return &pbv1.SearchYouTubeResponse{}, nil
}
func (m *m38MockDaemon) GetYouTubeAlbum(context.Context, *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error) {
	m.albumCalls.Add(1)
	if m.albumErr != nil {
		return nil, m.albumErr
	}
	if m.albumResp != nil {
		return m.albumResp, nil
	}
	return &pbv1.GetYouTubeAlbumResponse{}, nil
}
func (m *m38MockDaemon) OpenYouTubeStream(_ context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	m.openCalls.Add(1)
	m.lastOpenReq = req
	if m.openErr != nil {
		return nil, m.openErr
	}
	if m.openResp != nil {
		return m.openResp, nil
	}
	return &pbv1.OpenYouTubeStreamResponse{
		StreamUrl:   "http://127.0.0.1:17420/stream/youtube/tok-1",
		MimeType:    "audio/webm",
		SizeBytes:   2048000,
		ExpiresAtMs: 4102444800000,
	}, nil
}
func (m *m38MockDaemon) SupportsArchive() bool { return m.archiveSupported }
func (m *m38MockDaemon) SearchArchive(context.Context, *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	if m.archiveItems != nil {
		return m.archiveItems, nil
	}
	return &pbv1.SearchArchiveResponse{}, nil
}
func (m *m38MockDaemon) GetArchiveItem(context.Context, string) (*pbv1.GetArchiveItemResponse, error) {
	return &pbv1.GetArchiveItemResponse{}, nil
}
func (m *m38MockDaemon) OpenArchiveStream(context.Context, *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error) {
	return &pbv1.OpenArchiveStreamResponse{}, nil
}

type m38StaticSwarmProvider struct {
	id    string
	calls atomic.Int32
	cands []StreamCandidate
}

func (p *m38StaticSwarmProvider) ID() string    { return p.id }
func (p *m38StaticSwarmProvider) Kind() string  { return ProviderKindTorznab }
func (p *m38StaticSwarmProvider) Name() string  { return "MockTorznab" }
func (p *m38StaticSwarmProvider) Priority() int { return 20 }
func (p *m38StaticSwarmProvider) Resolve(context.Context, metadata.TrackMeta, ResolveOptions) ([]StreamCandidate, error) {
	p.calls.Add(1)
	return append([]StreamCandidate(nil), p.cands...), nil
}

func m38SampleTrack() metadata.TrackMeta {
	return metadata.TrackMeta{
		RecordingMBID: "rec-m38-1",
		Title:         "Nightcall",
		ArtistName:    "Kavinsky",
		AlbumTitle:    "OutRun",
		DurationMS:    258000,
	}
}

func TestM38UsabilityAndOrderingMatrix(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	track := m38SampleTrack()

	ytResp := &pbv1.SearchYouTubeResponse{
		Candidates: []*pbv1.YouTubeCandidate{
			{
				VideoId:          "MV_3Dpw-BRY",
				AlbumId:          "MPREb_outrun",
				Title:            "Nightcall",
				Artist:           "Kavinsky",
				Album:            "OutRun",
				DurationMs:       258000,
				IsOfficialMusic:  true,
				MatchScore:       0.94,
				AvailableFormats: []string{"opus", "m4a"},
			},
		},
	}

	// UI Milestone 63 (D1/D4): a healthy swarm no longer suppresses the YouTube
	// query. Priority ranks the answer; it never decides who is consulted.
	t.Run("healthy_swarm_still_queries_youtube_but_ranks_swarm", func(t *testing.T) {
		t.Parallel()
		d := newM38MockDaemon(true)
		d.searchResp = ytResp
		r := NewStreamResolver(d, QualityLossless)
		swarm := &m38StaticSwarmProvider{
			id: "torz-healthy",
			cands: []StreamCandidate{{
				InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
				Codec:        "FLAC",
				Seeders:      5,
				Delivery:     DeliverySwarm,
			}},
		}
		r.RegisterExternalResolver(swarm)

		res, err := r.Resolve(ctx, track, ResolveOptions{})
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if d.searchCalls.Load() != 1 {
			t.Fatalf("YouTube SearchYouTube calls = %d, want 1 (same search window)", d.searchCalls.Load())
		}
		if !res.YouTubeQueried {
			t.Fatal("YouTubeQueried = false, want true (same search window)")
		}
		if res.Best == nil || res.Best.Delivery != DeliverySwarm {
			t.Fatalf("Best = %+v, want swarm", res.Best)
		}
		if res.Fallback == nil || res.Fallback.Delivery != DeliveryYouTubeMusic ||
			res.Fallback.YouTubeVideoID != "MV_3Dpw-BRY" {
			t.Fatalf("Fallback = %+v, want the YouTube Music candidate", res.Fallback)
		}
	})

	t.Run("weak_swarm_0_or_1_seeder_triggers_youtube_and_youtube_wins", func(t *testing.T) {
		t.Parallel()
		for _, seeds := range []int{0, 1} {
			d := newM38MockDaemon(true)
			d.searchResp = ytResp
			r := NewStreamResolver(d, QualityLossless)
			swarm := &m38StaticSwarmProvider{
				id: "torz-weak",
				cands: []StreamCandidate{{
					CandidateID:  "weak-1",
					InfoHash:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
					ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
					Codec:        "FLAC",
					Seeders:      seeds,
					Delivery:     DeliverySwarm,
				}},
			}
			r.RegisterExternalResolver(swarm)

			res, err := r.Resolve(ctx, track, ResolveOptions{})
			if err != nil {
				t.Fatalf("Resolve(seeds=%d) failed: %v", seeds, err)
			}
			if d.searchCalls.Load() != 1 {
				t.Fatalf("seeds=%d: SearchYouTube calls = %d, want 1", seeds, d.searchCalls.Load())
			}
			if !res.YouTubeQueried {
				t.Fatalf("seeds=%d: YouTubeQueried = false, want true", seeds)
			}
			if res.Best == nil || res.Best.Delivery != DeliveryYouTubeMusic || res.Best.YouTubeVideoID != "MV_3Dpw-BRY" {
				t.Fatalf("seeds=%d: Best = %+v, want YouTube Music MV_3Dpw-BRY", seeds, res.Best)
			}
			foundWeak := false
			for _, c := range res.Candidates {
				if c.CandidateID == "weak-1" {
					foundWeak = true
					if c.Usable || c.UsabilityState != UsabilityStateWeak || c.UsabilityReason != "weak_torrent" {
						t.Fatalf("weak candidate annotation unexpected: %+v", c)
					}
				}
			}
			if !foundWeak {
				t.Fatalf("weak candidate hidden from Candidates: %+v", res.Candidates)
			}
		}
	})

	// UI Milestone 63: the zero-seeder Debrid-cached case still wins the ranking,
	// but YouTube is consulted in the same window instead of being skipped.
	t.Run("zero_seeder_with_debrid_cache_still_queries_youtube_but_debrid_wins", func(t *testing.T) {
		t.Parallel()
		d := newM38MockDaemon(true)
		d.searchResp = ytResp
		r := NewStreamResolver(d, QualityLossless)
		reg := &DebridProviderRegistry{providers: []DebridProvider{
			&m33Provider{
				id:       "rd1",
				priority: 1,
				cached:   true,
				answers: map[string]DebridAvailability{
					"cccccccccccccccccccccccccccccccccccccccc": {Cached: true},
				},
			},
		}}
		r.SetDebridRegistry(reg)
		r.SetDebridPreferences(true, true)

		swarm := &m38StaticSwarmProvider{
			id: "torz-0seed-debrid",
			cands: []StreamCandidate{{
				CandidateID:  "debrid-hit",
				InfoHash:     "cccccccccccccccccccccccccccccccccccccccc",
				ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
				Codec:        "FLAC",
				Seeders:      0,
				Delivery:     DeliverySwarm,
			}},
		}
		r.RegisterExternalResolver(swarm)

		res, err := r.Resolve(ctx, track, ResolveOptions{})
		if err != nil {
			t.Fatalf("Resolve failed: %v", err)
		}
		if d.searchCalls.Load() != 1 || !res.YouTubeQueried {
			t.Fatalf("YouTube must be queried in the same window, calls=%d queried=%v", d.searchCalls.Load(), res.YouTubeQueried)
		}
		if res.Best == nil || res.Best.DebridStatus != DebridStatusCached || !res.Best.Usable {
			t.Fatalf("expected Debrid-cached usable Best, got %+v", res.Best)
		}
	})

	t.Run("custom_min_seeders_and_allow_weak_override", func(t *testing.T) {
		t.Parallel()
		d := newM38MockDaemon(true)
		d.searchResp = ytResp
		r := NewStreamResolver(d, QualityLossless)
		swarm := &m38StaticSwarmProvider{
			id: "torz-1seed",
			cands: []StreamCandidate{{
				CandidateID:  "one-seed",
				InfoHash:     "dddddddddddddddddddddddddddddddddddddddd",
				ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
				Codec:        "FLAC",
				Seeders:      1,
				Delivery:     DeliverySwarm,
			}},
		}
		r.RegisterExternalResolver(swarm)

		res, err := r.Resolve(ctx, track, ResolveOptions{MinTorrentSeeders: 1})
		if err != nil {
			t.Fatalf("Resolve(min=1) failed: %v", err)
		}
		if d.searchCalls.Load() != 1 || res.Best == nil || res.Best.CandidateID != "one-seed" {
			t.Fatalf("min=1 unexpected: searchCalls=%d best=%+v", d.searchCalls.Load(), res.Best)
		}
		if !res.YouTubeQueried {
			t.Fatal("min=1: YouTube must still be consulted in the same window")
		}

		resOverride, err := r.Resolve(ctx, track, ResolveOptions{AllowWeakTorrents: true})
		if err != nil {
			t.Fatalf("Resolve(AllowWeakTorrents) failed: %v", err)
		}
		if resOverride.WeakFallbackOnly {
			t.Fatal("AllowWeakTorrents should clear WeakFallbackOnly")
		}
		if resOverride.Best == nil || resOverride.Best.CandidateID != "one-seed" {
			t.Fatalf("AllowWeakTorrents expected one-seed first per source_order, got %+v", resOverride.Best)
		}
	})

	t.Run("youtube_first_order_and_local_tier_suppression", func(t *testing.T) {
		t.Parallel()
		d := newM38MockDaemon(true)
		d.searchResp = ytResp
		r := NewStreamResolver(d, QualityLossless)
		r.SetSourceOrder([]string{SourceKindYouTubeMusic, SourceKindPublicSwarm, SourceKindArchive, SourceKindDebridCached, SourceKindPeerPolisGroup})
		swarm := &m38StaticSwarmProvider{
			id: "torz-later",
			cands: []StreamCandidate{{
				InfoHash:     "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
				ReleaseTitle: "Kavinsky - Nightcall (OutRun)",
				Codec:        "FLAC",
				Seeders:      25,
				Delivery:     DeliverySwarm,
			}},
		}
		r.RegisterExternalResolver(swarm)

		res, err := r.Resolve(ctx, track, ResolveOptions{})
		if err != nil {
			t.Fatalf("Resolve(yt-first) failed: %v", err)
		}
		if d.searchCalls.Load() != 1 || swarm.calls.Load() != 1 {
			t.Fatalf("yt-first calls: yt=%d swarm=%d, want both 1 (priority ranks, never gates)", d.searchCalls.Load(), swarm.calls.Load())
		}
		if res.Best == nil || res.Best.Delivery != DeliveryYouTubeMusic {
			t.Fatalf("Best = %+v, want YouTube", res.Best)
		}

		// Local group lease suppresses YouTube even when youtube_music is first in source_order.
		d.searchCalls.Store(0)
		d.groups = []*pbv1.GroupSummary{{GroupId: "grp-1", Name: "Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC}}
		d.hits = []*pbv1.SearchHit{{
			GroupId: "grp-1", GroupName: "Public",
			InfoHashV2Hex: "ffffffffffffffffffffffffffffffffffffffff", PiecesRootHex: "pr-loc",
			FileName: "Kavinsky - Nightcall.flac", MimeType: "audio/flac", SizeBytes: 12000000,
			Tags: map[string]string{"artist": "Kavinsky", "album": "OutRun", "title": "Nightcall", "duration_ms": "258000"},
		}}
		d.leases = &pbv1.ListPoolLeasesResponse{Leases: []*pbv1.StorageLeaseInfo{{GroupId: "grp-1", InfoHashV2Hex: "ffffffffffffffffffffffffffffffffffffffff", PiecesRootHex: "pr-loc"}}}
		resLocal, err := r.Resolve(ctx, track, ResolveOptions{})
		if err != nil {
			t.Fatalf("Resolve(local) failed: %v", err)
		}
		if d.searchCalls.Load() != 0 {
			t.Fatalf("Local Tier 1 hit must suppress YouTube even when youtube_music is first in source_order")
		}
		if resLocal.Best == nil || resLocal.Best.Tier != TierLocal {
			t.Fatalf("expected TierLocal best, got %+v", resLocal.Best)
		}
	})
}

func TestM38OpenYouTubeLoopbackAndCapabilityErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	track := m38SampleTrack()

	d := newM38MockDaemon(true)
	d.searchResp = &pbv1.SearchYouTubeResponse{
		Candidates: []*pbv1.YouTubeCandidate{{
			VideoId:    "ytVid123",
			Title:      "Nightcall",
			Artist:     "Kavinsky",
			Album:      "OutRun",
			MatchScore: 0.9,
		}},
	}
	r := NewStreamResolver(d, QualityLossless)

	res, err := r.Resolve(ctx, track, ResolveOptions{})
	if err != nil || res.Best == nil {
		t.Fatalf("Resolve failed: %v res=%+v", err, res)
	}
	opened, err := r.OpenBestCandidate(ctx, []StreamCandidate{*res.Best}, track, "", 1)
	if err != nil {
		t.Fatalf("OpenBestCandidate failed: %v", err)
	}
	if opened.Candidate.StreamURL != "http://127.0.0.1:17420/stream/youtube/tok-1" {
		t.Fatalf("StreamURL = %q, want loopback URL", opened.Candidate.StreamURL)
	}
	if d.lastOpenReq == nil || d.lastOpenReq.GetTriggerAutoCache() {
		t.Fatalf("OpenYouTubeStream TriggerAutoCache should be false (app coordinator owns policy), got %+v", d.lastOpenReq)
	}

	d.openResp = &pbv1.OpenYouTubeStreamResponse{StreamUrl: "https://evil.googlevideo.com/videoplayback"}
	if _, err := r.OpenBestCandidate(ctx, []StreamCandidate{*res.Best}, track, "", 1); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected non-loopback rejection, got %v", err)
	}

	d.searchResp = nil
	d.searchErr = status.Error(codes.FailedPrecondition, "missing yt-dlp binary")
	d.probeResp = &pbv1.ProbeYouTubeResponse{
		Enabled: true,
		State:   pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_MISSING,
		Message: "yt-dlp not installed",
	}
	resMissing, err := r.Resolve(ctx, track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve with missing binary should not abort Resolve, got %v", err)
	}
	if resMissing.YouTubeCapabilityState != "missing" {
		t.Fatalf("YouTubeCapabilityState = %q, want missing", resMissing.YouTubeCapabilityState)
	}

	d.probeResp = &pbv1.ProbeYouTubeResponse{
		Enabled: false,
		State:   pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_DISABLED,
	}
	resDisabled, err := r.Resolve(ctx, track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve disabled failed: %v", err)
	}
	if len(resDisabled.ProviderErrors) != 0 {
		t.Fatalf("disabled YouTube must not emit ProviderErrors: %+v", resDisabled.ProviderErrors)
	}
	if resDisabled.YouTubeCapabilityState != "disabled" || resDisabled.YouTubeCapabilityHint == "" {
		t.Fatalf("disabled YouTube should surface capability state/hint cleanly, got state=%q hint=%q", resDisabled.YouTubeCapabilityState, resDisabled.YouTubeCapabilityHint)
	}

	ce := MapYouTubeGRPCError(errors.New("upstream https://rr3---sn.googlevideo.com/videoplayback?sig=SECRET failed"))
	if strings.Contains(ce.Msg, "googlevideo.com") || strings.Contains(ce.Msg, "SECRET") {
		t.Fatalf("SanitizeYouTubeErrorText leaked URL: %q", ce.Msg)
	}
}

// UI M63 fix: a deadline must surface as an actionable timeout, never as the raw
// Go error text ("context deadline exceeded").
func TestM38MapYouTubeDeadlineIsFriendly(t *testing.T) {
	for _, err := range []error{
		status.Error(codes.DeadlineExceeded, "context deadline exceeded"),
		context.DeadlineExceeded,
	} {
		ce := MapYouTubeGRPCError(err)
		if ce == nil || ce.Code != "timeout" {
			t.Fatalf("deadline mapping = %+v, want code timeout", ce)
		}
		if strings.Contains(ce.Msg, "deadline exceeded") {
			t.Fatalf("raw deadline text leaked: %q", ce.Msg)
		}
	}
}
