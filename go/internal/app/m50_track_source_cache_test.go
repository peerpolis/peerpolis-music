package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type m50FailingYouTubeServer struct {
	*m38FakeCoreServer
	failVideoID string
}

func (s *m50FailingYouTubeServer) OpenYouTubeStream(ctx context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	if req.GetVideoId() == s.failVideoID {
		return nil, status.Error(codes.NotFound, "video unavailable")
	}
	return s.m38FakeCoreServer.OpenYouTubeStream(ctx, req)
}

func TestM50RouterCachedCandidateFailureFallsBackToLiveOpen(t *testing.T) {
	tmp := t.TempDir()
	srv := &m50FailingYouTubeServer{
		m38FakeCoreServer: newM38FakeCoreServer(tmp),
		failVideoID:       "DeadVideo99",
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()

	r := NewRouter(Config{
		DataDir:    filepath.Join(tmp, "data"),
		ConfigDir:  filepath.Join(tmp, "config"),
		CacheDir:   filepath.Join(tmp, "cache"),
		DaemonAddr: lis.Addr().String(),
		LogLevel:   "error",
	}, nil)
	if _, err := r.Start(context.Background()); err != nil {
		gSrv.Stop()
		t.Fatalf("router.Start failed: %v", err)
	}
	defer func() {
		r.Stop()
		gSrv.Stop()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsYouTube() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.daemonClient == nil || !r.daemonClient.SupportsYouTube() {
		t.Fatal("daemon client never discovered FeatureYouTube")
	}
	r.daemonConnectedFn = func() bool { return true }

	ctx := context.Background()
	track := metadata.TrackMeta{
		RecordingMBID: "rec-m50-fallback",
		ArtistName:    "The Nighthawks",
		AlbumTitle:    "Nightfall",
		Title:         "Midnight Echoes",
		DurationMS:    210_000,
	}

	// Seed a stale cached YouTube Music entry ("DeadVideo99") that fails OpenYouTubeStream,
	// forcing retryOpenAfterCacheMiss to evict it, re-resolve live, and open "dQw4w9WgXcQ".
	err = r.trackSourceCache.UpsertBatch(ctx, []library.TrackSourceEntry{
		{
			TrackKey:         library.TrackSourceCanonicalKey(track.RecordingMBID, track.ArtistName, track.Title),
			NormKey:          library.TrackSourceNormalizedKey(track.ArtistName, track.Title),
			RecordingMBID:    track.RecordingMBID,
			SourceKind:       resolvers.SourceKindYouTubeMusic,
			SourceKey:        "yt:DeadVideo99",
			ProviderID:       "youtube_music",
			ProviderKind:     resolvers.ProviderKindYouTubeMusic,
			ProviderName:     "YouTube Music",
			Delivery:         resolvers.DeliveryYouTubeMusic,
			YouTubeVideoID:   "DeadVideo99",
			YouTubeVideoType: "atv",
			Score:            99,
		},
	})
	if err != nil {
		t.Fatalf("seed TrackSourceCache: %v", err)
	}

	res, err := r.resolver.Resolve(ctx, track, resolvers.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve cached: %v", err)
	}
	if !res.TrackSourceCacheHit || res.Best == nil || res.Best.YouTubeVideoID != "DeadVideo99" {
		t.Fatalf("expected stale cache hit first, got %+v", res)
	}

	// stream.openCandidate on the stale cached candidate must fail, auto-invalidate the
	// cache entry, re-resolve live with BypassTrackSourceCache=true, and succeed!
	openReq, _ := json.Marshal(StreamOpenCandidateRequest{
		Candidate: *res.Best,
		Track:     track,
	})
	rawResp := r.Call(ctx, "stream.openCandidate", openReq)
	var envelope struct {
		OK   bool                          `json:"ok"`
		Data resolvers.OpenCandidateResult `json:"data"`
		Err  string                        `json:"error"`
	}
	if uerr := json.Unmarshal(rawResp, &envelope); uerr != nil || !envelope.OK {
		t.Fatalf("expected retryOpenAfterCacheMiss to recover stream open, got raw=%s err=%v", string(rawResp), uerr)
	}
	if envelope.Data.Candidate.StreamURL == "" || envelope.Data.Candidate.YouTubeVideoID == "" || envelope.Data.Candidate.YouTubeVideoID == "DeadVideo99" {
		t.Fatalf("expected live recovered YouTube StreamURL, got %+v", envelope.Data.Candidate)
	}
	// Verify the failed stale entry was evicted from SQLite.
	entriesAfter, err := r.trackSourceCache.LookupTrack(ctx, track.RecordingMBID, track.ArtistName, track.Title)
	if err != nil {
		t.Fatalf("LookupTrack after fallback: %v", err)
	}
	for _, e := range entriesAfter {
		if e.YouTubeVideoID == "DeadVideo99" {
			t.Fatalf("expected stale failing video evicted from TrackSourceCache, still found: %+v", e)
		}
	}
}
