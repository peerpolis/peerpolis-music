package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

func TestM47YouTubePerTrackAlbumSourcePinAndLiveProgress(t *testing.T) {
	tmp := t.TempDir()
	srv := newM38FakeCoreServer(tmp)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()

	var evMu sync.Mutex
	var events []library.OfflineProgressEvent
	r := NewRouter(Config{
		DataDir:    filepath.Join(tmp, "data"),
		ConfigDir:  filepath.Join(tmp, "config"),
		CacheDir:   filepath.Join(tmp, "cache"),
		DaemonAddr: lis.Addr().String(),
		LogLevel:   "error",
	}, func(eventType, payloadJSON string) {
		if eventType != "offline.progress" {
			return
		}
		var ev library.OfflineProgressEvent
		if err := json.Unmarshal([]byte(payloadJSON), &ev); err == nil {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		}
	})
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

	cand1 := resolvers.StreamCandidate{
		CandidateID:    "yt:dQw4w9WgXcQ",
		Tier:           resolvers.TierExternal,
		ProviderID:     "youtube_music",
		ProviderKind:   resolvers.ProviderKindYouTubeMusic,
		ProviderName:   "YouTube Music",
		Delivery:       resolvers.DeliveryYouTubeMusic,
		YouTubeVideoID: "dQw4w9WgXcQ",
	}
	cand2 := resolvers.StreamCandidate{
		CandidateID:    "yt:aBc98765432",
		Tier:           resolvers.TierExternal,
		ProviderID:     "youtube_music",
		ProviderKind:   resolvers.ProviderKindYouTubeMusic,
		ProviderName:   "YouTube Music",
		Delivery:       resolvers.DeliveryYouTubeMusic,
		YouTubeVideoID: "aBc98765432",
	}

	albumMBID := "alb-yt-m47"
	srcID := "src_yt_dQw4w9WgXcQ"
	tracksMeta := []metadata.TrackMeta{
		{RecordingMBID: "rec-yt-1", Title: "First Track", ArtistName: "Artist M47", AlbumTitle: "Per-Track YT Album"},
		{RecordingMBID: "rec-yt-2", Title: "Second Track", ArtistName: "Artist M47", AlbumTitle: "Per-Track YT Album"},
	}
	sess, err := r.sourceSessions.Create(
		albumKeyFor(albumMBID, "Artist M47", "Per-Track YT Album"),
		albumMBID,
		"tok-m47",
		tracksMeta,
		resolvers.AlbumSourcesResult{
			Sources: []resolvers.AlbumSource{{
				SourceID:         srcID,
				SourceKey:        "ext:yt:tracks:artistm47|pertrackytalbum",
				ReleaseTitle:     "Artist M47 - Per-Track YT Album (YouTube tracks)",
				Tier:             resolvers.TierExternal,
				ProviderID:       "youtube_music",
				ProviderKind:     resolvers.ProviderKindYouTubeMusic,
				ProviderName:     "YouTube Music",
				Delivery:         resolvers.DeliveryYouTubeMusic,
				YouTubeAlbumID:   "", // Per-track fallback source has no playlist ID.
				YouTubeVideoID:   "dQw4w9WgXcQ",
				MatchedTracks:    2,
				TotalTracks:      2,
				Percent:          100,
				CoverageComplete: true,
				Downloadable:     true,
				TrackCandidates: map[string]resolvers.StreamCandidate{
					"rec-yt-1": cand1,
					"rec-yt-2": cand2,
				},
			}},
		},
	)
	if err != nil {
		t.Fatalf("sourceSessions.Create: %v", err)
	}

	resp := callM38(t, r, "offline.pin", map[string]any{
		"scope_type":        "album",
		"scope_id":          albumMBID,
		"album_source_id":   srcID,
		"source_session_id": sess.ID,
		"tracks": []map[string]any{
			{
				"recording_mbid": "rec-yt-1",
				"title":          "First Track",
				"artist_name":    "Artist M47",
				"album_title":    "Per-Track YT Album",
			},
			{
				"recording_mbid": "rec-yt-2",
				"title":          "Second Track",
				"artist_name":    "Artist M47",
				"album_title":    "Per-Track YT Album",
			},
		},
	})
	dlID, _ := resp["download_id"].(string)
	if dlID == "" || srv.startCalls.Load() != 1 {
		t.Fatalf("expected youtube album download started cleanly, resp=%+v startCalls=%d", resp, srv.startCalls.Load())
	}

	evMu.Lock()
	if len(events) == 0 {
		evMu.Unlock()
		t.Fatal("expected initial offline.progress event")
	}
	initEv := events[0]
	evMu.Unlock()
	if initEv.ScopeState != "downloading" || initEv.TotalTracks != 2 || len(initEv.Tracks) != 2 {
		t.Fatalf("unexpected initial offline.progress: %+v", initEv)
	}

	jobID := dlID[len("youtube:"):]
	r.onYouTubeJobEvent(&pbv1.YouTubeJobEvent{
		JobId: jobID,
		Job: &pbv1.YouTubeJob{
			JobId:      jobID,
			TargetKind: "album",
			TargetId:   "tracks-test",
			PinKind:    library.PinKindDeliberate,
			State:      pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_RUNNING,
		},
		Files: []*pbv1.YouTubeJobFile{
			{
				VideoId:   "dQw4w9WgXcQ",
				Title:     "First Track",
				State:     "imported",
				SizeBytes: 1000,
				BytesDone: 1000,
				ContentId: "sha256:yt1",
				RelPath:   "Artist M47/Per-Track YT Album/01 - First Track.opus",
				AbsPath:   "/tmp/01.opus",
				PinId:     "pin-yt-1",
			},
			{
				VideoId:   "aBc98765432",
				Title:     "Second Track",
				State:     "downloading",
				SizeBytes: 2000,
				BytesDone: 1000,
			},
		},
	})

	// Second event: second track finishes as daemon-side library duplicate ("duplicate").
	r.onYouTubeJobEvent(&pbv1.YouTubeJobEvent{
		JobId: jobID,
		Job: &pbv1.YouTubeJob{
			JobId:      jobID,
			TargetKind: "album",
			TargetId:   "tracks-test",
			PinKind:    library.PinKindDeliberate,
			State:      pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY,
		},
		Files: []*pbv1.YouTubeJobFile{
			{
				VideoId:   "dQw4w9WgXcQ",
				Title:     "First Track",
				State:     "imported",
				SizeBytes: 1000,
				BytesDone: 1000,
				ContentId: "sha256:yt1",
				RelPath:   "Artist M47/Per-Track YT Album/01 - First Track.opus",
				AbsPath:   "/tmp/01.opus",
				PinId:     "pin-yt-1",
			},
			{
				VideoId:   "aBc98765432",
				Title:     "Second Track",
				State:     "duplicate",
				SizeBytes: 2000,
				BytesDone: 2000,
				ContentId: "sha256:yt2",
				RelPath:   "Artist M47/Per-Track YT Album/02 - Second Track.opus",
				AbsPath:   "/tmp/02.opus",
				PinId:     "pin-yt-2",
			},
		},
	})

	evMu.Lock()
	lastEv := events[len(events)-1]
	evMu.Unlock()
	if lastEv.ScopeState != "done" || lastEv.CompletedTracks != 2 || lastEv.Percent != 100 {
		t.Fatalf("expected final done/100%% progress event, got %+v", lastEv)
	}

	ctx := context.Background()
	for _, tk := range []string{"rec-yt-1", "rec-yt-2"} {
		pin, ok, err := r.offlineStore.GetPin(ctx, library.OfflineScopeAlbum, albumMBID, tk)
		if err != nil || !ok || pin.Status != library.OfflineStatusPinned || pin.RecordingMBID != tk {
			b, _ := json.Marshal(pin)
			t.Fatalf("expected pinned album track %s, ok=%v err=%v pin=%s", tk, ok, err, string(b))
		}
	}
}
