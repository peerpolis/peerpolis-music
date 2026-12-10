package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m38FakeCoreServer struct {
	pbv1.UnimplementedDaemonServiceServer

	probeResp     *pbv1.ProbeYouTubeResponse
	cfg           *pbv1.YouTubeConfig
	searchCalls   atomic.Int32
	openCalls     atomic.Int32
	startCalls    atomic.Int32
	jobs          map[string]*pbv1.YouTubeJob
	files         map[string][]*pbv1.YouTubeJobFile
	pins          []*pbv1.LibraryPinInfo
	tempDir       string
	lastStartPref string
}

func newM38FakeCoreServer(tempDir string) *m38FakeCoreServer {
	return &m38FakeCoreServer{
		probeResp: &pbv1.ProbeYouTubeResponse{
			Enabled:             true,
			State:               pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
			YtDlpVersion:        "2026.03.01",
			YtDlpSource:         "managed",
			FfmpegAvailable:     true,
			FfmpegVersion:       "7.1",
			MinSupportedVersion: "2025.01.01",
			Message:             "Ready",
		},
		cfg: &pbv1.YouTubeConfig{
			Enabled:            true,
			PreferredFormat:    "opus",
			AutoCacheEnabled:   true,
			RateLimitPerMinute: 30,
		},
		jobs:    make(map[string]*pbv1.YouTubeJob),
		files:   make(map[string][]*pbv1.YouTubeJobFile),
		tempDir: tempDir,
	}
}

func (m *m38FakeCoreServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.35.0"}, nil
}

func (m *m38FakeCoreServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.35.0", UserId: "node-m38", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m38FakeCoreServer) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	return &pbv1.ListGroupsResponse{}, nil
}

func (m *m38FakeCoreServer) Search(context.Context, *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	return &pbv1.SearchResponse{}, nil
}

func (m *m38FakeCoreServer) ProbeYouTube(context.Context, *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	return m.probeResp, nil
}

func (m *m38FakeCoreServer) InstallYouTubeBinary(_ context.Context, req *pbv1.InstallYouTubeBinaryRequest) (*pbv1.InstallYouTubeBinaryResponse, error) {
	m.probeResp.State = pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY
	m.probeResp.UpgradeRecommended = false
	return &pbv1.InstallYouTubeBinaryResponse{
		State:           pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
		YtDlpVersion:    "2026.04.01",
		BinaryPath:      filepath.Join(m.tempDir, "yt-dlp"),
		FfmpegAvailable: req.GetIncludeFfmpeg() || true,
		Message:         "Installed yt-dlp",
	}, nil
}

func (m *m38FakeCoreServer) GetYouTubeConfig(context.Context, *pbv1.GetYouTubeConfigRequest) (*pbv1.GetYouTubeConfigResponse, error) {
	return &pbv1.GetYouTubeConfigResponse{Config: m.cfg, ConfigPath: "/tmp/peerpolisd.toml"}, nil
}

func (m *m38FakeCoreServer) SetYouTubeConfig(_ context.Context, req *pbv1.SetYouTubeConfigRequest) (*pbv1.SetYouTubeConfigResponse, error) {
	m.cfg = req.GetConfig()
	return &pbv1.SetYouTubeConfigResponse{Config: m.cfg}, nil
}

func (m *m38FakeCoreServer) SearchYouTube(_ context.Context, req *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	m.searchCalls.Add(1)
	if req.GetKind() == pbv1.YouTubeSearchKind_YOUTUBE_SEARCH_KIND_ALBUM {
		return &pbv1.SearchYouTubeResponse{
			Candidates: []*pbv1.YouTubeCandidate{{
				VideoId:          "yt-t1",
				AlbumId:          "MPREb_test_alb",
				Title:            "Track One",
				Artist:           "Test Artist",
				Album:            "Test Album",
				TrackNo:          1,
				DurationMs:       180000,
				MatchScore:       0.95,
				IsOfficialMusic:  true,
				AvailableFormats: []string{"opus"},
			}},
		}, nil
	}
	return &pbv1.SearchYouTubeResponse{
		Candidates: []*pbv1.YouTubeCandidate{{
			VideoId:          "yt-t1",
			AlbumId:          "MPREb_test_alb",
			Title:            firstNonEmpty(req.GetTitle(), "Track One"),
			Artist:           firstNonEmpty(req.GetArtist(), "Test Artist"),
			Album:            firstNonEmpty(req.GetAlbum(), "Test Album"),
			MatchScore:       0.92,
			IsOfficialMusic:  true,
			AvailableFormats: []string{"opus"},
		}},
	}, nil
}

func (m *m38FakeCoreServer) GetYouTubeAlbum(_ context.Context, req *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error) {
	return &pbv1.GetYouTubeAlbumResponse{
		Album: &pbv1.YouTubeAlbum{
			AlbumId:    req.GetAlbumId(),
			Title:      "Test Album",
			Artist:     "Test Artist",
			TrackCount: 2,
			Tracks: []*pbv1.YouTubeCandidate{
				{VideoId: "yt-t1", AlbumId: req.GetAlbumId(), Title: "Track One", Artist: "Test Artist", Album: "Test Album", TrackNo: 1, DurationMs: 180000},
				{VideoId: "yt-t2", AlbumId: req.GetAlbumId(), Title: "Track Two", Artist: "Test Artist", Album: "Test Album", TrackNo: 2, DurationMs: 210000},
			},
		},
	}, nil
}

func (m *m38FakeCoreServer) OpenYouTubeStream(_ context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	m.openCalls.Add(1)
	return &pbv1.OpenYouTubeStreamResponse{
		StreamUrl:   "http://127.0.0.1:17420/stream/youtube/" + req.GetVideoId(),
		MimeType:    "audio/webm",
		SizeBytes:   4096,
		ExpiresAtMs: time.Now().Add(30 * time.Minute).UnixMilli(),
	}, nil
}

func (m *m38FakeCoreServer) StartYouTubeDownload(_ context.Context, req *pbv1.StartYouTubeDownloadRequest) (*pbv1.StartYouTubeDownloadResponse, error) {
	m.lastStartPref = req.GetFormatPref()
	n := m.startCalls.Add(1)
	jobID := "ytjob-" + string(rune('0'+n))
	targetKind := "track"
	targetID := req.GetVideoId()
	vids := []string{req.GetVideoId()}
	if req.GetAlbumId() != "" || len(req.GetTrackVideoIds()) > 0 {
		targetKind = "album"
		targetID = firstNonEmpty(req.GetAlbumId(), "alb")
		if len(req.GetTrackVideoIds()) > 0 {
			vids = req.GetTrackVideoIds()
		}
	}
	files := make([]*pbv1.YouTubeJobFile, 0, len(vids))
	for i, vid := range vids {
		cid := "sha256:yt_" + vid
		p := filepath.Join(m.tempDir, vid+".opus")
		_ = os.WriteFile(p, []byte("opus-data-"+vid), 0o600)
		title := "Track " + vid
		if i < len(req.GetMetadataHints()) && req.GetMetadataHints()[i].GetTitle() != "" {
			title = req.GetMetadataHints()[i].GetTitle()
		}
		f := &pbv1.YouTubeJobFile{
			VideoId:   vid,
			Title:     title,
			State:     "imported",
			Format:    "opus",
			MimeType:  "audio/webm",
			SizeBytes: 1234,
			BytesDone: 1234,
			ContentId: cid,
			RelPath:   "Test Artist/Test Album/" + vid + ".opus",
			AbsPath:   p,
			PinId:     "pin-" + vid,
		}
		files = append(files, f)
		m.pins = append(m.pins, &pbv1.LibraryPinInfo{
			PinId:     f.PinId,
			ContentId: cid,
			PinKind:   library.NormalizePinKind(req.GetPinKind()),
			Item: &pbv1.LibraryItemInfo{
				ContentId: cid,
				Artist:    "Test Artist",
				Album:     "Test Album",
				Title:     title,
				Origin:    "youtube_music",
				State:     "present",
				SizeBytes: 1234,
			},
		})
	}
	job := &pbv1.YouTubeJob{
		JobId:          jobID,
		TargetKind:     targetKind,
		TargetId:       targetID,
		FormatPref:     req.GetFormatPref(),
		PinKind:        library.NormalizePinKind(req.GetPinKind()),
		State:          pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY,
		Phase:          "imported",
		TotalBytes:     uint64(len(files) * 1234),
		BytesDone:      uint64(len(files) * 1234),
		FileCount:      uint32(len(files)),
		CompletedCount: uint32(len(files)),
		CreatedAtMs:    time.Now().UnixMilli(),
		UpdatedAtMs:    time.Now().UnixMilli(),
	}
	m.jobs[jobID] = job
	m.files[jobID] = files
	return &pbv1.StartYouTubeDownloadResponse{JobId: jobID, Job: job}, nil
}

func (m *m38FakeCoreServer) ListYouTubeJobs(context.Context, *pbv1.ListYouTubeJobsRequest) (*pbv1.ListYouTubeJobsResponse, error) {
	out := make([]*pbv1.YouTubeJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j)
	}
	return &pbv1.ListYouTubeJobsResponse{Jobs: out, Total: uint32(len(out))}, nil
}

func (m *m38FakeCoreServer) GetYouTubeJob(_ context.Context, req *pbv1.GetYouTubeJobRequest) (*pbv1.GetYouTubeJobResponse, error) {
	return &pbv1.GetYouTubeJobResponse{
		Job:   m.jobs[req.GetJobId()],
		Files: m.files[req.GetJobId()],
	}, nil
}

func (m *m38FakeCoreServer) CancelYouTubeJob(_ context.Context, req *pbv1.CancelYouTubeJobRequest) (*pbv1.CancelYouTubeJobResponse, error) {
	if j := m.jobs[req.GetJobId()]; j != nil {
		j.State = pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_CANCELED
	}
	return &pbv1.CancelYouTubeJobResponse{Canceled: true}, nil
}

func (m *m38FakeCoreServer) RetryYouTubeJob(_ context.Context, req *pbv1.RetryYouTubeJobRequest) (*pbv1.RetryYouTubeJobResponse, error) {
	if j := m.jobs[req.GetJobId()]; j != nil {
		j.State = pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY
	}
	return &pbv1.RetryYouTubeJobResponse{JobId: req.GetJobId(), Job: m.jobs[req.GetJobId()]}, nil
}

func (m *m38FakeCoreServer) RemoveYouTubeDownload(_ context.Context, req *pbv1.RemoveYouTubeDownloadRequest) (*pbv1.RemoveYouTubeDownloadResponse, error) {
	delete(m.jobs, req.GetJobId())
	delete(m.files, req.GetJobId())
	return &pbv1.RemoveYouTubeDownloadResponse{RemovedPins: 1, RemovedFiles: 1}, nil
}

func (m *m38FakeCoreServer) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: m.pins}, nil
}

func (m *m38FakeCoreServer) ResolveLibraryPath(_ context.Context, req *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	for _, files := range m.files {
		for _, f := range files {
			if f.GetContentId() == req.GetKey().GetContentId() {
				return &pbv1.ResolveLibraryPathResponse{Found: true, AbsPath: f.GetAbsPath()}, nil
			}
		}
	}
	return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
}

func (m *m38FakeCoreServer) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{LibraryDir: m.tempDir}, nil
}

func (m *m38FakeCoreServer) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	return &pbv1.GetDiagnosticsResponse{
		Youtube: &pbv1.YouTubeTelemetry{
			Enabled:             true,
			CapabilityState:     "ready",
			YtDlpVersion:        "2026.03.01",
			FfmpegAvailable:     true,
			DownloadsReadyTotal: 1,
		},
	}, nil
}

func startM38Router(t *testing.T) (*Router, *m38FakeCoreServer, func()) {
	t.Helper()
	tmp := t.TempDir()
	srv := newM38FakeCoreServer(tmp)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()

	cfg := Config{
		DataDir:    filepath.Join(tmp, "data"),
		ConfigDir:  filepath.Join(tmp, "config"),
		CacheDir:   filepath.Join(tmp, "cache"),
		DaemonAddr: lis.Addr().String(),
		LogLevel:   "error",
	}
	r := NewRouter(cfg, nil)
	if _, err := r.Start(context.Background()); err != nil {
		gSrv.Stop()
		t.Fatalf("router.Start failed: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsYouTube() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.daemonClient == nil || !r.daemonClient.SupportsYouTube() {
		r.Stop()
		gSrv.Stop()
		t.Fatal("daemon client never discovered FeatureYouTube")
	}
	return r, srv, func() {
		r.Stop()
		gSrv.Stop()
	}
}

func callM38(t *testing.T, r *Router, cmd string, payload any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(payload)
	envBytes := r.Call(context.Background(), cmd, raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil || !env.OK {
		t.Fatalf("%s failed: %s (err=%v)", cmd, string(envBytes), err)
	}
	return env.Data
}

func TestM38CapabilityConfigAndDiagnostics(t *testing.T) {
	r, srv, clean := startM38Router(t)
	defer clean()

	probe := callM38(t, r, "youtube.probe", map[string]any{})
	if probe["state"] != "ready" || probe["yt_dlp_version"] != "2026.03.01" {
		t.Fatalf("unexpected youtube.probe: %+v", probe)
	}

	inst := callM38(t, r, "youtube.install", map[string]any{"upgrade": true, "include_ffmpeg": true})
	if inst["state"] != "ready" || inst["yt_dlp_version"] != "2026.04.01" {
		t.Fatalf("unexpected youtube.install: %+v", inst)
	}

	cfg := callM38(t, r, "youtube.config.get", map[string]any{})
	if cfg["preferred_format"] != "opus" {
		t.Fatalf("unexpected youtube.config.get: %+v", cfg)
	}
	updated := callM38(t, r, "youtube.config.set", map[string]any{"preferred_format": "m4a"})
	if updated["preferred_format"] != "m4a" {
		t.Fatalf("unexpected youtube.config.set: %+v", updated)
	}
	// Starting a download without explicit format_pref must propagate configured "m4a".
	_ = callM38(t, r, "youtube.download.start", map[string]any{"video_id": "dQw4w9WgXcQ", "pin_kind": "deliberate"})
	if srv.lastStartPref != "m4a" {
		t.Fatalf("youtube.download.start FormatPref = %q, want m4a", srv.lastStartPref)
	}
	// Reject unsupported preferred_format cleanly.
	badRaw := r.Call(context.Background(), "youtube.config.set", []byte(`{"preferred_format":"flac"}`))
	if !strings.Contains(string(badRaw), `"ok":false`) {
		t.Fatalf("expected error for invalid preferred_format, got %s", string(badRaw))
	}
	// Wrapped { config: ... } payloads are also accepted cleanly for UI compatibility.
	wrapped := callM38(t, r, "youtube.config.set", map[string]any{"config": map[string]any{"enabled": false, "preferred_format": "opus"}})
	if wrapped["enabled"] != false || wrapped["preferred_format"] != "opus" {
		t.Fatalf("unexpected wrapped youtube.config.set: %+v", wrapped)
	}
	instCompat := callM38(t, r, "youtube.install", map[string]any{"allow_upgrade": true})
	if instCompat["state"] != "ready" {
		t.Fatalf("unexpected allow_upgrade youtube.install: %+v", instCompat)
	}

	diag := callM38(t, r, "diagnostics.get", map[string]any{})
	ytDiag, _ := diag["youtube"].(map[string]any)
	if ytDiag == nil || ytDiag["capability_state"] != "ready" {
		t.Fatalf("diagnostics.get missing youtube telemetry: %+v", diag)
	}
}

func TestM38AlbumDownloadParityDownloadsAndAvailability(t *testing.T) {
	r, srv, clean := startM38Router(t)
	defer clean()
	r.daemonConnectedFn = func() bool { return true }

	tracks := []map[string]any{
		{"recording_mbid": "rec-1", "title": "Track One", "artist_name": "Test Artist", "album_title": "Test Album", "track_number": 1, "duration_ms": 180000},
		{"recording_mbid": "rec-2", "title": "Track Two", "artist_name": "Test Artist", "album_title": "Test Album", "track_number": 2, "duration_ms": 210000},
	}

	// 1. Resolve album sources -> finds youtube_music source cleanly.
	albRes := callM38(t, r, "album.sources.resolve", map[string]any{
		"album_mbid":  "alb-m38",
		"artist_name": "Test Artist",
		"album_title": "Test Album",
		"tracks":      tracks,
	})
	srcs, _ := albRes["sources"].([]any)
	if len(srcs) == 0 {
		t.Fatalf("expected youtube_music album source, got %+v", albRes)
	}
	firstSrc := srcs[0].(map[string]any)
	if firstSrc["delivery"] != "youtube_music" || firstSrc["downloadable"] != true {
		t.Fatalf("first album source unexpected: %+v", firstSrc)
	}
	sessionID := firstSrc["source_id"].(string)
	albSessionID := albRes["session_id"].(string)

	// 2. Download album via offline.pin -> returns youtube:<job_id> cleanly (no duplicate DownloadSession).
	pinResp := callM38(t, r, "offline.pin", map[string]any{
		"scope_type":        "album",
		"scope_id":          "alb-m38",
		"source_session_id": albSessionID,
		"album_source_id":   sessionID,
		"tracks":            tracks,
	})
	dlID, _ := pinResp["download_id"].(string)
	if !strings.HasPrefix(dlID, "youtube:") {
		t.Fatalf("offline.pin download_id = %q, want youtube: prefix", dlID)
	}

	// 3. transfers.list shows enriched youtube:<job_id> in completed tab with source_kind=youtube_music.
	dlList := callM38(t, r, "transfers.list", map[string]any{"tab": "completed"})
	rows, _ := dlList["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("transfers.list completed count = %d, want 1 (no duplicates): %+v", len(rows), rows)
	}
	row := rows[0].(map[string]any)
	if row["download_id"] != dlID || row["source_kind"] != "youtube_music" || row["source_label"] != "YouTube Music" {
		t.Fatalf("unexpected download row: %+v", row)
	}
	if row["title"] != "Test Album" || row["artist_name"] != "Test Artist" {
		t.Fatalf("youtube_job_meta did not enrich title/artist: %+v", row)
	}

	// 4. transfers.items lists per-track files from Core GetYouTubeJob.
	itemsResp := callM38(t, r, "transfers.items", map[string]any{"download_id": dlID})
	items, _ := itemsResp["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("transfers.items len = %d, want 2: %+v", len(items), itemsResp)
	}

	// 5. transfers.verify verifies library paths for YouTube files.
	verResp := callM38(t, r, "transfers.verify", map[string]any{"download_id": dlID})
	if verResp["verification_state"] != "verified" || verResp["missing_count"] != float64(0) {
		t.Fatalf("transfers.verify unexpected: %+v", verResp)
	}

	// 6. library.availability attributes YouTube-origin daemon pins even before client pin upsert.
	avail := callM38(t, r, "library.availability", map[string]any{})
	entries, _ := avail["entries"].([]any)
	if len(entries) < 2 {
		t.Fatalf("expected >= 2 availability entries for YouTube tracks, got %+v", avail)
	}

	// 7. Mixed-session deduplication: child job with parent_session_id MUST NOT duplicate in transfers.list.
	ctx := context.Background()
	item, err := startAndWaitYouTubeTrackPin(
		ctx, r.daemonClient, r.ytMetaStore,
		library.OfflineTrackSpec{Title: "Child Track", ArtistName: "Test Artist", AlbumTitle: "Mixed Album"},
		"yt-child", "opus", library.PinKindDeliberate, "album", "alb-mixed", "sess-parent-1",
	)
	if err != nil || item == nil {
		t.Fatalf("child pin failed: %v", err)
	}
	dlList2 := callM38(t, r, "transfers.list", map[string]any{"tab": "completed"})
	if len(dlList2["rows"].([]any)) != 1 {
		t.Fatalf("child job with parent_session_id must not create extra row in transfers.list: %+v", dlList2)
	}

	// 8. transfers.removeOffline removes YouTube job + metadata.
	rmResp := callM38(t, r, "transfers.removeOffline", map[string]any{"download_id": dlID, "confirm": true})
	if rmResp["removed_pins"] != float64(1) {
		t.Fatalf("removeOffline unexpected: %+v", rmResp)
	}
	_ = srv
}

func TestM38PrefetchUsesYouTubeLoopbackWithoutAutoCache(t *testing.T) {
	r, srv, clean := startM38Router(t)
	defer clean()

	res, err := r.resolver.Resolve(context.Background(), metadata.TrackMeta{
		RecordingMBID: "rec-pf",
		Title:         "Track One",
		ArtistName:    "Test Artist",
		AlbumTitle:    "Test Album",
	}, resolvers.ResolveOptions{})
	if err != nil || res.Best == nil || res.Best.Delivery != resolvers.DeliveryYouTubeMusic {
		t.Fatalf("Resolve failed: %v res=%+v", err, res)
	}
	opened, err := r.resolver.OpenBestCandidate(context.Background(), []resolvers.StreamCandidate{*res.Best}, metadata.TrackMeta{
		Title: "Track One", ArtistName: "Test Artist", AlbumTitle: "Test Album",
	}, "", 1)
	if err != nil {
		t.Fatalf("OpenBestCandidate failed: %v", err)
	}
	if !strings.HasPrefix(opened.Candidate.StreamURL, "http://127.0.0.1:17420/stream/youtube/") {
		t.Fatalf("StreamURL = %q, want loopback URL", opened.Candidate.StreamURL)
	}
	if srv.openCalls.Load() != 1 || srv.startCalls.Load() != 0 {
		t.Fatalf("expected openCalls=1 startCalls=0, got open=%d start=%d", srv.openCalls.Load(), srv.startCalls.Load())
	}
}

type m38UsableEarlierProvider struct{}

func (p *m38UsableEarlierProvider) ID() string    { return "m38-early-http" }
func (p *m38UsableEarlierProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m38UsableEarlierProvider) Name() string  { return "Early HTTP" }
func (p *m38UsableEarlierProvider) Priority() int { return 1 }
func (p *m38UsableEarlierProvider) Resolve(_ context.Context, _ metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return []resolvers.StreamCandidate{{
		CandidateID:  "early-1",
		ProviderID:   "m38-early-http",
		ProviderKind: resolvers.ProviderKindHTTPAddon,
		ProviderName: "Early HTTP",
		ReleaseTitle: "Track One",
		FileName:     "Track One.flac",
		Delivery:     resolvers.DeliverySwarm,
		MagnetURI:    "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
		InfoHash:     "0123456789abcdef0123456789abcdef01234567",
		Seeders:      12,
		Codec:        "flac",
		BitrateKbps:  900,
	}}, nil
}

func TestM38StreamResolveForceYouTubeAndSanitizedError(t *testing.T) {
	r, srv, clean := startM38Router(t)
	defer clean()
	r.daemonConnectedFn = func() bool { return true }
	r.resolver.RegisterExternalResolver(&m38UsableEarlierProvider{})

	// 1. UI M63: a regular include_external queries YouTube in the same window as
	// every other provider; the earlier usable candidate still wins the ranking.
	beforeCalls := srv.searchCalls.Load()
	resSkip := callM38(t, r, "stream.resolve", map[string]any{
		"track":            map[string]any{"recording_mbid": "rec-fy-1", "title": "Track One", "artist_name": "Test Artist"},
		"include_external": true,
	})
	if queried, _ := resSkip["youtube_queried"].(bool); !queried || srv.searchCalls.Load() != beforeCalls+1 {
		t.Fatalf("expected YouTube queried in the same window, got %+v", resSkip)
	}
	// The earlier provider stays in the ranked list; relevance (pre-existing
	// ranking step 2) may still put the YouTube match first.
	candsSkip, _ := resSkip["candidates"].([]any)
	foundEarly := false
	for _, raw := range candsSkip {
		if m, ok := raw.(map[string]any); ok && m["candidate_id"] == "early-1" {
			foundEarly = true
		}
	}
	if !foundEarly {
		t.Fatalf("expected the earlier provider in the ranked list, got %+v", candsSkip)
	}
	fallback, _ := resSkip["fallback"].(map[string]any)
	if fallback["delivery"] != resolvers.DeliveryYouTubeMusic {
		t.Fatalf("expected the direct-playback fallback to be the YouTube candidate, got %+v", resSkip["fallback"])
	}

	// 2. force_youtube=true keeps YouTube in the result set (it is now always
	// queried, so the flag is a compatibility no-op for this path).
	resForce := callM38(t, r, "stream.resolve", map[string]any{
		"track":            map[string]any{"recording_mbid": "rec-fy-1", "title": "Track One", "artist_name": "Test Artist"},
		"include_external": true,
		"force_youtube":    true,
	})
	if queried, _ := resForce["youtube_queried"].(bool); !queried || srv.searchCalls.Load() == beforeCalls {
		t.Fatalf("expected force_youtube to query Stage B YouTube, got %+v", resForce)
	}
	cands, _ := resForce["candidates"].([]any)
	foundYT := false
	for _, raw := range cands {
		if m, ok := raw.(map[string]any); ok && m["delivery"] == resolvers.DeliveryYouTubeMusic {
			foundYT = true
		}
	}
	if !foundYT {
		t.Fatalf("expected YouTube candidate in force_youtube results, got %+v", cands)
	}
}
