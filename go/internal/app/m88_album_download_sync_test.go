package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m88FakeCoreServer struct {
	*m38FakeCoreServer

	mu             sync.Mutex
	audioBaseURL   string
	payloadLen     int
	openExtByIndex map[int32]int
	ytOpens        []*pbv1.OpenYouTubeStreamRequest
	ytDisabled     atomic.Bool
}

func newM88FakeCoreServer(tempDir string) *m88FakeCoreServer {
	return &m88FakeCoreServer{
		m38FakeCoreServer: newM38FakeCoreServer(tempDir),
		openExtByIndex:    make(map[int32]int),
	}
}

func (s *m88FakeCoreServer) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    req.GetInfoHash(),
		TorrentName: "M88 Album",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "01 - Cloud One.ogg", SizeBytes: 1024},
			{FileIndex: 1, Path: "02 - Cloud Two.ogg", SizeBytes: 1024},
		},
	}, nil
}

func (s *m88FakeCoreServer) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	idx := req.GetFileIndex()
	s.mu.Lock()
	s.openExtByIndex[idx]++
	base := s.audioBaseURL
	size := s.payloadLen
	s.mu.Unlock()
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  req.GetInfoHash(),
		FileIndex: idx,
		FilePath:  "album/" + strconv.Itoa(int(idx)) + ".ogg",
		SizeBytes: uint64(size),
		MimeType:  "audio/ogg",
		StreamUrl: base + "/" + strconv.Itoa(int(idx)),
		SwarmStats: &pbv1.SwarmStats{
			Seeders: 5, Leechers: 0, Peers: 5,
		},
	}, nil
}

func (s *m88FakeCoreServer) openExtCount(idx int32) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openExtByIndex[idx]
}

func (s *m88FakeCoreServer) OpenYouTubeStream(ctx context.Context, req *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	s.mu.Lock()
	s.ytOpens = append(s.ytOpens, &pbv1.OpenYouTubeStreamRequest{
		VideoId:          req.GetVideoId(),
		MetadataHint:     req.GetMetadataHint(),
		TriggerAutoCache: req.GetTriggerAutoCache(),
	})
	s.mu.Unlock()
	return s.m38FakeCoreServer.OpenYouTubeStream(ctx, req)
}

func (s *m88FakeCoreServer) ytOpenRequests() []*pbv1.OpenYouTubeStreamRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*pbv1.OpenYouTubeStreamRequest, len(s.ytOpens))
	copy(out, s.ytOpens)
	return out
}

func (s *m88FakeCoreServer) SearchYouTube(ctx context.Context, req *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	if s.ytDisabled.Load() {
		return &pbv1.SearchYouTubeResponse{}, nil
	}
	return s.m38FakeCoreServer.SearchYouTube(ctx, req)
}

func startM88Router(t *testing.T) (*Router, *m88FakeCoreServer, func()) {
	t.Helper()
	tmp := t.TempDir()
	srv := newM88FakeCoreServer(tmp)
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
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsYouTube() && r.daemonClient.SupportsExternalStreams() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsYouTube() || !r.daemonClient.SupportsExternalStreams() {
		r.Stop()
		gSrv.Stop()
		t.Fatal("daemon client never discovered connected capabilities")
	}
	r.daemonConnectedFn = func() bool { return true }
	cleanup := func() {
		r.Stop()
		gSrv.Stop()
	}
	return r, srv, cleanup
}

func m88Envelope(t *testing.T, raw []byte) (bool, map[string]any, string) {
	t.Helper()
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, string(raw))
	}
	return env.OK, env.Data, firstNonEmpty(env.Code, env.Error)
}

func m88Call(t *testing.T, r *Router, method string, payload any) (bool, map[string]any, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	return m88Envelope(t, r.Call(context.Background(), method, raw))
}

func m88AudioPayload(n int) []byte {
	buf := bytes.Repeat([]byte("ogg-audio-"), n/10+1)
	buf = buf[:n]
	copy(buf, "OggS")
	return buf
}

func m88Int32Ptr(v int32) *int32 { return &v }

type m88CountingProvider struct {
	calls atomic.Int32
}

func (p *m88CountingProvider) ID() string    { return "m88-counting" }
func (p *m88CountingProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m88CountingProvider) Name() string  { return "M88 Counting" }
func (p *m88CountingProvider) Priority() int { return 1 }
func (p *m88CountingProvider) Resolve(context.Context, metadata.TrackMeta, resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	p.calls.Add(1)
	return nil, nil
}

func m88AlbumTracks(albumMBID, artist, album string) []metadata.TrackMeta {
	return []metadata.TrackMeta{
		{RecordingMBID: "rec-m88-1", Title: "One", ArtistName: artist, AlbumMBID: albumMBID, AlbumTitle: album, TrackNumber: 1, DurationMS: 180000},
		{RecordingMBID: "rec-m88-2", Title: "Two", ArtistName: artist, AlbumMBID: albumMBID, AlbumTitle: album, TrackNumber: 2, DurationMS: 190000},
		{RecordingMBID: "rec-m88-3", Title: "Three", ArtistName: artist, AlbumMBID: albumMBID, AlbumTitle: album, TrackNumber: 3, DurationMS: 200000},
	}
}

func m88PinTrackPayload(tracks []metadata.TrackMeta) []map[string]any {
	out := make([]map[string]any, 0, len(tracks))
	for _, tr := range tracks {
		out = append(out, map[string]any{
			"recording_mbid": tr.RecordingMBID,
			"title":          tr.Title,
			"artist_name":    tr.ArtistName,
			"album_title":    tr.AlbumTitle,
			"duration_ms":    tr.DurationMS,
		})
	}
	return out
}

// TestM88PlayWhileAlbumDownloadingAttachesToSameSource proves Choose Sources
// album playback attaches to the exact active transfer for Track 1 and reuses
// the single-flight opener for pending Track 3 with zero external searches.
func TestM88PlayWhileAlbumDownloadingAttachesToSameSource(t *testing.T) {
	r, coreSrv, cleanup := startM88Router(t)
	defer cleanup()

	payload := m88AudioPayload(32768)
	startedTrack1 := make(chan struct{}, 1)
	releaseTrack1 := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseTrack1) }) }
	defer release()

	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		idx := strings.TrimPrefix(req.URL.Path, "/")
		w.Header().Set("Content-Type", "audio/ogg")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if idx == "0" {
			_, _ = w.Write(payload[:1024])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case startedTrack1 <- struct{}{}:
			default:
			}
			select {
			case <-releaseTrack1:
			case <-req.Context().Done():
				return
			}
			_, _ = w.Write(payload[1024:])
			return
		}
		_, _ = w.Write(payload)
	}))
	defer audioSrv.Close()
	coreSrv.mu.Lock()
	coreSrv.audioBaseURL = audioSrv.URL
	coreSrv.payloadLen = len(payload)
	coreSrv.mu.Unlock()

	artist := "M88 Artist"
	album := "M88 Album"
	albumMBID := "alb-m88-attach"
	hash := strings.Repeat("a", 40)
	tracks := m88AlbumTracks(albumMBID, artist, album)
	cands := map[string]resolvers.StreamCandidate{}
	for i, tr := range tracks {
		idx := int32(i)
		cands[tr.RecordingMBID] = resolvers.StreamCandidate{
			CandidateID: "m88-cand-" + tr.RecordingMBID,
			Tier:        resolvers.TierExternal,
			Visibility:  "PUBLIC_OPEN",
			InfoHash:    hash,
			FileIndex:   m88Int32Ptr(idx),
			FileName:    tr.Title + ".ogg",
			SizeBytes:   uint64(len(payload)),
			Delivery:    resolvers.DeliverySwarm,
			Seeders:     8,
			Codec:       "OGG",
		}
	}
	sess, err := r.sourceSessions.Create(albumKeyFor(albumMBID, "", album), albumMBID, "tok-m88", tracks,
		resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
			SourceID: "src_m88", ReleaseTitle: "M88 Album (OGG)", Tier: resolvers.TierExternal,
			Visibility: "PUBLIC_OPEN", InfoHash: hash, MatchedTracks: 3, TotalTracks: 3,
			Percent: 100, CoverageComplete: true, Downloadable: true, TrackCandidates: cands,
		}}})
	if err != nil {
		t.Fatalf("source session: %v", err)
	}

	provider := &m88CountingProvider{}
	r.resolver.RegisterExternalResolver(provider)

	pinDone := make(chan []byte, 1)
	go func() {
		raw, _ := json.Marshal(map[string]any{
			"scope_type": "album", "scope_id": albumMBID,
			"source_session_id": sess.ID, "album_source_id": "src_m88",
			"tracks": m88PinTrackPayload(tracks),
		})
		pinDone <- r.Call(context.Background(), "offline.pin", raw)
	}()

	select {
	case <-startedTrack1:
	case <-time.After(5 * time.Second):
		t.Fatal("album download never started Track 1 HTTP transfer")
	}
	// Wait until the registry has observed Track 1's opened source.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if entry, ok := r.activeDownloads.LookupTrack(tracks[0]); ok && entry.StreamURL != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if entry, ok := r.activeDownloads.LookupTrack(tracks[0]); !ok || entry.StreamURL != audioSrv.URL+"/0" {
		t.Fatalf("active Track 1 entry not registered with stream URL: ok=%v entry=%+v", ok, entry)
	}

	// Track 1 (currently downloading) attaches directly to the same source.
	ok, data, msg := m88Call(t, r, "stream.resolve", map[string]any{"track": tracks[0]})
	if !ok {
		t.Fatalf("stream.resolve Track 1 failed: %s", msg)
	}
	best, _ := data["best"].(map[string]any)
	if best == nil || best["active_album_download"] != true {
		t.Fatalf("Track 1 best did not attach to active album download: %+v", data)
	}
	if best["stream_url"] != audioSrv.URL+"/0" {
		t.Fatalf("Track 1 stream_url = %v, want %s", best["stream_url"], audioSrv.URL+"/0")
	}
	if best["transfer_id"] != "external:"+hash+":0" {
		t.Fatalf("Track 1 transfer_id = %v, want external:%s:0", best["transfer_id"], hash)
	}
	if provider.calls.Load() != 0 {
		t.Fatalf("active attach ran %d external provider searches, want 0", provider.calls.Load())
	}
	if got := coreSrv.openExtCount(0); got != 1 {
		t.Fatalf("Track 1 open count = %d, want 1 (no duplicate open)", got)
	}

	// Track 3 is pending in the same album job: Play invokes the single-flight
	// opener bound to the chosen album source immediately.
	ok, data3, msg := m88Call(t, r, "stream.resolve", map[string]any{"track": tracks[2]})
	if !ok {
		t.Fatalf("stream.resolve Track 3 failed: %s", msg)
	}
	best3, _ := data3["best"].(map[string]any)
	if best3 == nil || best3["active_album_download"] != true || best3["stream_url"] != audioSrv.URL+"/2" {
		t.Fatalf("Track 3 did not attach to chosen album source: %+v", data3)
	}
	if provider.calls.Load() != 0 {
		t.Fatalf("pending Track 3 attach ran external searches: %d", provider.calls.Load())
	}
	if got := coreSrv.openExtCount(2); got != 1 {
		t.Fatalf("Track 3 opener count = %d, want 1", got)
	}

	// Opening the attached candidate must pass through without re-opening.
	openRaw, _ := json.Marshal(map[string]any{"candidate": best3, "track": tracks[2]})
	ok, openData, msg := m88Envelope(t, r.Call(context.Background(), "stream.openCandidate", openRaw))
	if !ok {
		t.Fatalf("openCandidate active candidate failed: %s", msg)
	}
	openedCand, _ := openData["candidate"].(map[string]any)
	if openedCand == nil || openedCand["stream_url"] != audioSrv.URL+"/2" {
		t.Fatalf("openCandidate returned unexpected candidate: %+v", openData)
	}
	if got := coreSrv.openExtCount(2); got != 1 {
		t.Fatalf("openCandidate re-opened active candidate: open count = %d, want 1", got)
	}

	// Let the album worker finish: when it reaches Track 3 it must reuse the
	// already-opened source from the single-flight opener (no second open).
	release()
	select {
	case raw := <-pinDone:
		ok, pinData, msg := m88Envelope(t, raw)
		if !ok {
			t.Fatalf("offline.pin failed: %s", msg)
		}
		if got, _ := pinData["pinned_count"].(float64); int(got) != 3 {
			t.Fatalf("pinned_count = %v, want 3 (%+v)", pinData["pinned_count"], pinData)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("album download did not finish after releasing Track 1")
	}
	if got := coreSrv.openExtCount(2); got != 1 {
		t.Fatalf("album worker re-opened Track 3 instead of reusing single-flight source (count=%d)", got)
	}
	if provider.calls.Load() != 0 {
		t.Fatalf("album download/play triggered external provider searches: %d", provider.calls.Load())
	}
}

func TestM88SlowAlbumDownloadFallsBackToEphemeralYouTubePreview(t *testing.T) {
	r, coreSrv, cleanup := startM88Router(t)
	defer cleanup()

	payload := m88AudioPayload(32768)
	started := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()

	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-releaseCh:
		case <-req.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "audio/ogg")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer audioSrv.Close()
	coreSrv.mu.Lock()
	coreSrv.audioBaseURL = audioSrv.URL
	coreSrv.payloadLen = len(payload)
	coreSrv.mu.Unlock()

	artist := "M88 Slow Artist"
	album := "M88 Slow Album"
	albumMBID := "alb-m88-slow"
	hash := strings.Repeat("b", 40)
	tracks := m88AlbumTracks(albumMBID, artist, album)
	idx0 := int32(0)
	sess, err := r.sourceSessions.Create(albumKeyFor(albumMBID, "", album), albumMBID, "tok-slow", tracks,
		resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
			SourceID: "src_slow", ReleaseTitle: "Slow Album", Tier: resolvers.TierExternal,
			Visibility: "PUBLIC_OPEN", InfoHash: hash, MatchedTracks: 3, TotalTracks: 3,
			Percent: 100, CoverageComplete: true, Downloadable: true,
			TrackCandidates: map[string]resolvers.StreamCandidate{
				"rec-m88-1": {
					CandidateID: "slow-1", Tier: resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
					InfoHash: hash, FileIndex: &idx0, FileName: "one.ogg", SizeBytes: uint64(len(payload)),
					Delivery: resolvers.DeliverySwarm, Seeders: 3, Codec: "OGG",
				},
			},
		}}})
	if err != nil {
		t.Fatalf("source session: %v", err)
	}

	// Keep the user's stalled album download running in the background.
	pinDone := make(chan []byte, 1)
	go func() {
		raw, _ := json.Marshal(map[string]any{
			"scope_type": "album", "scope_id": albumMBID,
			"source_session_id": sess.ID, "album_source_id": "src_slow",
			"tracks": m88PinTrackPayload(tracks[:1]),
		})
		pinDone <- r.Call(context.Background(), "offline.pin", raw)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("stalled album download never started HTTP request")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if entry, ok := r.activeDownloads.LookupTrack(tracks[0]); ok && entry.StartedAt.IsZero() == false && entry.StreamURL != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Seed the chosen album source affinity + enable auto-cache; the temporary
	// preview must never overwrite affinity or enqueue an album auto-cache job.
	if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
		s.Playback.AlbumAutoCache = true
		return nil
	}); err != nil {
		t.Fatalf("enable auto-cache: %v", err)
	}
	affinityKey := resolvers.TrackAffinityKey(tracks[0])
	origAffinity := `{"kind":"public_swarm","info_hash":"` + hash + `"}`
	if err := r.libraryStore.SetTrackSourceAffinity(context.Background(), affinityKey, origAffinity); err != nil {
		t.Fatalf("seed affinity: %v", err)
	}
	pinsBefore, _ := r.offlineStore.ListPins(context.Background(), "", "", "")

	// Deterministic slow thresholds: elapsed >= 1ms, < 1 MiB done, < 1 MiB/s.
	r.activeDownloads.SlowMinElapsed = time.Millisecond
	r.activeDownloads.SlowMinBufferedBytes = 1 << 20
	r.activeDownloads.SlowMinBytesPerSec = 1 << 20
	time.Sleep(10 * time.Millisecond)

	ok, data, msg := m88Call(t, r, "stream.resolve", map[string]any{"track": tracks[0]})
	if !ok {
		t.Fatalf("slow stream.resolve failed: %s", msg)
	}
	best, _ := data["best"].(map[string]any)
	if best == nil || best["temporary_preview"] != true {
		t.Fatalf("slow active download did not return temporary preview: %+v", data)
	}
	if best["temporary_preview_reason"] != "slow_album_download" {
		t.Fatalf("temporary_preview_reason = %v, want slow_album_download", best["temporary_preview_reason"])
	}
	if best["stream_url"] == "" || best["delivery"] != resolvers.DeliveryYouTubeMusic {
		t.Fatalf("temporary preview candidate malformed: %+v", best)
	}
	opens := coreSrv.ytOpenRequests()
	if len(opens) != 1 {
		t.Fatalf("YouTube OpenYouTubeStream calls = %d, want 1", len(opens))
	}
	if opens[len(opens)-1].GetTriggerAutoCache() {
		t.Fatal("temporary preview must open YouTube stream with TriggerAutoCache=false")
	}
	if coreSrv.startCalls.Load() != 0 {
		t.Fatalf("temporary preview triggered StartYouTubeDownload (count=%d)", coreSrv.startCalls.Load())
	}

	// The active high-quality album download keeps running untouched.
	if !r.offlineMgr.ScopeActive(library.OfflineScopeAlbum, albumMBID) {
		t.Fatal("temporary preview canceled/paused the active album download")
	}
	if !r.activeDownloads.HasActiveAlbum(albumKeyFor(albumMBID, "", album), albumMBID) {
		t.Fatal("active album registration disappeared after temporary preview")
	}
	if entry, ok := r.activeDownloads.LookupTrack(tracks[0]); !ok || entry.StreamURL != audioSrv.URL+"/0" {
		t.Fatalf("active album source changed after temporary preview: ok=%v entry=%+v", ok, entry)
	}
	pinsAfter, _ := r.offlineStore.ListPins(context.Background(), "", "", "")
	if len(pinsAfter) != len(pinsBefore) {
		t.Fatalf("temporary preview mutated offline_pins: before=%d after=%d", len(pinsBefore), len(pinsAfter))
	}
	for _, pin := range pinsAfter {
		if pin.Status == library.OfflineStatusPinned {
			t.Fatalf("offline pin unexpectedly marked pinned: %+v", pin)
		}
	}

	// Opening the temporary preview candidate must not overwrite source affinity.
	openRaw, _ := json.Marshal(map[string]any{"candidate": best, "track": tracks[0]})
	if ok, openData, openMsg := m88Envelope(t, r.Call(context.Background(), "stream.openCandidate", openRaw)); !ok {
		t.Fatalf("openCandidate temporary preview failed: %s (%+v)", openMsg, openData)
	}
	if gotAffinity, ok, err := r.libraryStore.TrackSourceAffinity(context.Background(), affinityKey); err != nil || !ok || gotAffinity != origAffinity {
		t.Fatalf("track_source_affinity overwritten: ok=%v err=%v value=%q", ok, err, gotAffinity)
	}

	// History record marked as temporary preview must not enqueue auto-cache.
	histRaw, _ := json.Marshal(map[string]any{
		"recording_mbid": tracks[0].RecordingMBID, "title": tracks[0].Title,
		"artist_name": tracks[0].ArtistName, "album_mbid": albumMBID, "album_title": album,
		"temporary_preview": true,
	})
	if ok, histData, histMsg := m88Envelope(t, r.Call(context.Background(), "library.history.record", histRaw)); !ok {
		t.Fatalf("library.history.record failed: %s (%+v)", histMsg, histData)
	}
	albumKey := library.CanonicalAlbumKey(albumMBID, artist, album)
	if _, ok, err := r.albumCache.Store().GetJob(context.Background(), albumKey); err != nil || ok {
		t.Fatalf("temporary preview enqueued album auto-cache: ok=%v err=%v", ok, err)
	}

	// Explicit startup-stall fallback flag also produces a temporary preview.
	ok, fallbackData, msg := m88Call(t, r, "stream.resolve", map[string]any{
		"track": tracks[0], "temporary_preview_fallback": true,
	})
	if !ok {
		t.Fatalf("temporary_preview_fallback resolve failed: %s", msg)
	}
	fbBest, _ := fallbackData["best"].(map[string]any)
	if fbBest == nil || fbBest["temporary_preview"] != true {
		t.Fatalf("explicit fallback did not return temporary preview: %+v", fallbackData)
	}

	// YouTube unavailable: gracefully remain attached to the active album download.
	coreSrv.ytDisabled.Store(true)
	ok, unavailableData, msg := m88Call(t, r, "stream.resolve", map[string]any{"track": tracks[0]})
	if !ok {
		t.Fatalf("resolve with unavailable YouTube failed: %s", msg)
	}
	uBest, _ := unavailableData["best"].(map[string]any)
	if uBest == nil || uBest["active_album_download"] != true || uBest["stream_url"] != audioSrv.URL+"/0" {
		t.Fatalf("unavailable YouTube did not fall back to active album candidate: %+v", unavailableData)
	}

	// Cancel/download cleanup leaves no goroutine stuck.
	_ = r.Call(context.Background(), "offline.cancel", []byte(`{"scope_type":"album","scope_id":"`+albumMBID+`"}`))
	release()
	select {
	case <-pinDone:
	case <-time.After(5 * time.Second):
		t.Fatal("offline.pin did not return after cancel")
	}
}

type m88CountingPlanner struct {
	calls atomic.Int32
}

func (p *m88CountingPlanner) PlanAlbumWarm(_ context.Context, req library.AlbumWarmPlanRequest) (library.AlbumWarmPlan, error) {
	p.calls.Add(1)
	plan := library.AlbumWarmPlan{Targets: map[string]library.AlbumWarmTarget{}}
	for _, tr := range req.Tracks {
		plan.Targets[tr.TrackKey] = library.AlbumWarmTarget{
			TrackKey: tr.TrackKey, SourceKey: "test",
			Open: func(_ context.Context, spec library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
				return &library.OfflineResolvedSource{StreamURL: "file:///tmp/" + spec.TrackKey}, nil
			},
		}
	}
	return plan, nil
}

func TestM88AlbumAutoCacheAndWarmupSkipActiveUserAlbumDownload(t *testing.T) {
	t.Run("offline pin engine", func(t *testing.T) {
		r, coreSrv, cleanup := startM88Router(t)
		defer cleanup()
		if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
			s.Playback.AlbumAutoCache = true
			s.Playback.WarmOnAlbumView = true
			s.Playback.PrefetchEnabled = true
			s.Playback.PrefetchTier4 = true
			return nil
		}); err != nil {
			t.Fatalf("settings mutate: %v", err)
		}

		payload := m88AudioPayload(16384)
		started := make(chan struct{}, 1)
		releaseCh := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
		defer release()
		audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-releaseCh:
			case <-req.Context().Done():
				return
			}
			_, _ = w.Write(payload)
		}))
		defer audioSrv.Close()
		coreSrv.mu.Lock()
		coreSrv.audioBaseURL = audioSrv.URL
		coreSrv.payloadLen = len(payload)
		coreSrv.mu.Unlock()

		albumMBID := "alb-m88-auto-offline"
		artist := "M88 Auto Artist"
		album := "M88 Auto Album"
		hash := strings.Repeat("c", 40)
		tracks := m88AlbumTracks(albumMBID, artist, album)
		idx0 := int32(0)
		sess, err := r.sourceSessions.Create(albumKeyFor(albumMBID, "", album), albumMBID, "tok-auto", tracks[:1],
			resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
				SourceID: "src_auto", ReleaseTitle: album, Tier: resolvers.TierExternal,
				Visibility: "PUBLIC_OPEN", InfoHash: hash, MatchedTracks: 1, TotalTracks: 1,
				Percent: 100, CoverageComplete: true, Downloadable: true,
				TrackCandidates: map[string]resolvers.StreamCandidate{
					tracks[0].RecordingMBID: {
						CandidateID: "auto-1", Tier: resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
						InfoHash: hash, FileIndex: &idx0, FileName: "one.ogg", SizeBytes: uint64(len(payload)),
						Delivery: resolvers.DeliverySwarm, Seeders: 3, Codec: "OGG",
					},
				},
			}}})
		if err != nil {
			t.Fatalf("source session: %v", err)
		}
		pinDone := make(chan []byte, 1)
		go func() {
			raw, _ := json.Marshal(map[string]any{
				"scope_type": "album", "scope_id": albumMBID,
				"source_session_id": sess.ID, "album_source_id": "src_auto",
				"tracks": m88PinTrackPayload(tracks[:1]),
			})
			pinDone <- r.Call(context.Background(), "offline.pin", raw)
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("offline album download did not start")
		}
		deadline := time.Now().Add(3 * time.Second)
		albumKey := library.CanonicalAlbumKey(albumMBID, artist, album)
		for time.Now().Before(deadline) {
			if r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) && r.offlineMgr.ScopeActive(library.OfflineScopeAlbum, albumMBID) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) || !r.offlineMgr.ScopeActive(library.OfflineScopeAlbum, albumMBID) {
			t.Fatal("active offline album download not registered")
		}
		if !r.activeDownloads.HasAnyUserDownload() {
			t.Fatal("HasAnyUserDownload = false during active offline album download")
		}

		histRaw, _ := json.Marshal(map[string]any{
			"recording_mbid": tracks[0].RecordingMBID, "title": tracks[0].Title,
			"artist_name": artist, "album_mbid": albumMBID, "album_title": album,
		})
		if ok, _, msg := m88Envelope(t, r.Call(context.Background(), "library.history.record", histRaw)); !ok {
			t.Fatalf("history.record failed: %s", msg)
		}
		if _, ok, err := r.albumCache.Store().GetJob(context.Background(), albumKey); err != nil || ok {
			t.Fatalf("enqueueAlbumAutoCache created a competing job: ok=%v err=%v", ok, err)
		}

		// AlbumCacheManager runJob must defer before PlanAlbumWarm while the user download is active.
		db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "cache.db"))
		if err != nil {
			t.Fatalf("open cache db: %v", err)
		}
		defer db.Close()
		store := library.NewAlbumCacheStore(db)
		planner := &m88CountingPlanner{}
		mgr := library.NewAlbumCacheManager(store, nil).
			WithEnabled(func() bool { return true }).
			WithPolicy(func() (bool, bool) { return false, false }).
			WithSourcePlanner(planner).
			WithPinPriority(r.offlineMgr.Busy).
			WithAlbumActiveCheck(r.activeDownloads.HasActiveAlbum)
		mgr.Start(context.Background())
		defer mgr.Stop()
		if _, _, err := store.EnqueueAuto(context.Background(), library.AlbumCacheJob{
			AlbumKey: albumKey, AlbumMBID: albumMBID, ArtistName: artist, AlbumTitle: album,
		}, library.AlbumSourceHint{InfoHash: hash}); err != nil {
			t.Fatalf("enqueue auto: %v", err)
		}
		if err := store.AddTracks(context.Background(), albumKey, []library.OfflineTrackSpec{{TrackKey: tracks[0].RecordingMBID, Title: tracks[0].Title, ArtistName: artist}}); err != nil {
			t.Fatalf("add tracks: %v", err)
		}
		mgr.Kick()
		deadline = time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if job, ok, _ := store.GetJob(context.Background(), albumKey); ok && job.LastError == "deferred_user_download" {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if job, ok, _ := store.GetJob(context.Background(), albumKey); !ok || job.LastError != "deferred_user_download" {
			t.Fatalf("album cache job not deferred for user download: ok=%v job=%+v", ok, job)
		}
		if planner.calls.Load() != 0 {
			t.Fatalf("PlanAlbumWarm was invoked %d times during active user album download", planner.calls.Load())
		}

		// album.warmup skips the active album instead of launching background resolves.
		ok, warmData, msg := m88Call(t, r, "album.warmup", map[string]any{
			"album_mbid": albumMBID, "album_title": album, "artist_name": artist,
			"client_token": "warm-m88", "album_track_count": 1,
			"tracks": []map[string]any{{"recording_mbid": tracks[0].RecordingMBID, "title": tracks[0].Title, "artist_name": artist, "album_mbid": albumMBID}},
		})
		if !ok {
			t.Fatalf("album.warmup failed: %s", msg)
		}
		if accepted, _ := warmData["accepted"].(bool); accepted || warmData["reason"] != "user_download" {
			t.Fatalf("album.warmup was not skipped for active download: %+v", warmData)
		}

		_ = r.Call(context.Background(), "offline.cancel", []byte(`{"scope_type":"album","scope_id":"`+albumMBID+`"}`))
		release()
		select {
		case <-pinDone:
		case <-time.After(5 * time.Second):
			t.Fatal("offline pin did not return after cancel")
		}
	})

	t.Run("youtube album engine", func(t *testing.T) {
		r, coreSrv, cleanup := startM88Router(t)
		defer cleanup()
		if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
			s.Playback.AlbumAutoCache = true
			s.Playback.WarmOnAlbumView = true
			s.Playback.PrefetchEnabled = true
			return nil
		}); err != nil {
			t.Fatalf("settings mutate: %v", err)
		}
		albumMBID := "alb-m88-auto-youtube"
		artist := "M88 YT Artist"
		album := "M88 YT Album"
		tracks := m88AlbumTracks(albumMBID, artist, album)[:2]
		cands := map[string]resolvers.StreamCandidate{
			"rec-m88-1": {CandidateID: "yt:yt-t1", Tier: resolvers.TierExternal, ProviderKind: resolvers.ProviderKindYouTubeMusic, ProviderName: "YouTube Music", Delivery: resolvers.DeliveryYouTubeMusic, YouTubeVideoID: "yt-t1"},
			"rec-m88-2": {CandidateID: "yt:yt-t2", Tier: resolvers.TierExternal, ProviderKind: resolvers.ProviderKindYouTubeMusic, ProviderName: "YouTube Music", Delivery: resolvers.DeliveryYouTubeMusic, YouTubeVideoID: "yt-t2"},
		}
		sess, err := r.sourceSessions.Create(albumKeyFor(albumMBID, "", album), albumMBID, "tok-yt-auto", tracks,
			resolvers.AlbumSourcesResult{Sources: []resolvers.AlbumSource{{
				SourceID: "src_yt_auto", ReleaseTitle: album, Tier: resolvers.TierExternal,
				ProviderID: "youtube_music", ProviderKind: resolvers.ProviderKindYouTubeMusic,
				ProviderName: "YouTube Music", Delivery: resolvers.DeliveryYouTubeMusic,
				YouTubeAlbumID: "MPREb_m88", MatchedTracks: 2, TotalTracks: 2, Percent: 100,
				CoverageComplete: true, Downloadable: true, TrackCandidates: cands,
			}}})
		if err != nil {
			t.Fatalf("source session: %v", err)
		}
		ok, pinData, msg := m88Call(t, r, "offline.pin", map[string]any{
			"scope_type": "album", "scope_id": albumMBID,
			"source_session_id": sess.ID, "album_source_id": "src_yt_auto",
			"tracks": m88PinTrackPayload(tracks),
		})
		if !ok {
			t.Fatalf("youtube offline.pin failed: %s", msg)
		}
		dlID, _ := pinData["download_id"].(string)
		if !strings.HasPrefix(dlID, "youtube:") {
			t.Fatalf("download_id = %q, want youtube: prefix", dlID)
		}
		albumKey := library.CanonicalAlbumKey(albumMBID, artist, album)
		if !r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) {
			t.Fatal("active YouTube album download not registered")
		}
		histRaw, _ := json.Marshal(map[string]any{
			"recording_mbid": tracks[0].RecordingMBID, "title": tracks[0].Title,
			"artist_name": artist, "album_mbid": albumMBID, "album_title": album,
		})
		if ok, _, msg := m88Envelope(t, r.Call(context.Background(), "library.history.record", histRaw)); !ok {
			t.Fatalf("history.record failed: %s", msg)
		}
		if _, ok, err := r.albumCache.Store().GetJob(context.Background(), albumKey); err != nil || ok {
			t.Fatalf("active YouTube album enqueued auto-cache: ok=%v err=%v", ok, err)
		}
		ok, warmData, msg := m88Call(t, r, "album.warmup", map[string]any{
			"album_mbid": albumMBID, "album_title": album, "artist_name": artist,
			"client_token": "warm-yt-m88", "album_track_count": 2,
			"tracks": []map[string]any{
				{"recording_mbid": tracks[0].RecordingMBID, "title": tracks[0].Title, "artist_name": artist, "album_mbid": albumMBID},
				{"recording_mbid": tracks[1].RecordingMBID, "title": tracks[1].Title, "artist_name": artist, "album_mbid": albumMBID},
			},
		})
		if !ok {
			t.Fatalf("album.warmup failed: %s", msg)
		}
		if accepted, _ := warmData["accepted"].(bool); accepted || warmData["reason"] != "user_download" {
			t.Fatalf("album.warmup not skipped for YouTube download: %+v", warmData)
		}
		jobID := strings.TrimPrefix(dlID, "youtube:")
		r.onYouTubeJobEvent(&pbv1.YouTubeJobEvent{
			JobId: jobID,
			Job: &pbv1.YouTubeJob{
				JobId: jobID, TargetKind: "album", TargetId: "MPREb_m88",
				PinKind: library.PinKindDeliberate, State: pbv1.YouTubeJobState_YOUTUBE_JOB_STATE_READY,
			},
		})
		if r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) {
			t.Fatal("terminal YouTube job did not unregister active album download")
		}
		_ = coreSrv
	})

	t.Run("debrid cloud album engine", func(t *testing.T) {
		r, _, cleanup := startM88Router(t)
		defer cleanup()
		if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
			s.Playback.AlbumAutoCache = true
			s.Playback.WarmOnAlbumView = true
			s.Playback.PrefetchEnabled = true
			return nil
		}); err != nil {
			t.Fatalf("settings mutate: %v", err)
		}
		t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
		providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/cloud/torrents":
				_ = json.NewEncoder(w).Encode(map[string]any{"torrent_id": "remote-m88", "status": "queued"})
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/cloud/torrents/"):
				_ = json.NewEncoder(w).Encode(map[string]any{"torrent_id": "remote-m88", "status": "queued"})
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/cloud/torrents/"):
				w.WriteHeader(http.StatusNoContent)
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"torrents": []any{}, "results": map[string]any{}})
			}
		}))
		defer providerSrv.Close()
		ok, provData, msg := m88Call(t, r, "debrid.providers.save", map[string]any{
			"kind": "generic", "name": "M88 Fake Debrid", "base_url": providerSrv.URL, "token": "test-token",
		})
		if !ok {
			t.Fatalf("save debrid provider: %s", msg)
		}
		provider, _ := provData["provider"].(map[string]any)
		providerID, _ := provider["id"].(string)
		if providerID == "" {
			t.Fatalf("provider id missing: %+v", provData)
		}
		albumMBID := "alb-m88-auto-debrid"
		artist := "M88 Cloud Artist"
		album := "M88 Cloud Album"
		hash := strings.Repeat("d", 40)
		ok, submitData, msg := m88Call(t, r, "debrid.cloud.submit", map[string]any{
			"provider_id": providerID, "info_hash": hash,
			"album_mbid": albumMBID, "album_title": album, "artist_name": artist,
			"cache_all": true,
			"tracks": []map[string]any{
				{"recording_mbid": "rec-m88-c1", "title": "Cloud One", "artist_name": artist, "album_title": album, "track_number": 1},
				{"recording_mbid": "rec-m88-c2", "title": "Cloud Two", "artist_name": artist, "album_title": album, "track_number": 2},
			},
		})
		if !ok {
			t.Fatalf("debrid.cloud.submit failed: %s", msg)
		}
		jobMap, _ := submitData["job"].(map[string]any)
		jobID, _ := jobMap["job_id"].(string)
		albumKey := library.CanonicalAlbumKey(albumMBID, artist, album)
		if !r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) {
			t.Fatalf("active Debrid cloud album job not registered: data=%+v", submitData)
		}
		histRaw, _ := json.Marshal(map[string]any{
			"recording_mbid": "rec-m88-c1", "title": "Cloud One",
			"artist_name": artist, "album_mbid": albumMBID, "album_title": album,
		})
		if ok, _, msg := m88Envelope(t, r.Call(context.Background(), "library.history.record", histRaw)); !ok {
			t.Fatalf("history.record failed: %s", msg)
		}
		activeAfter := r.activeDownloads.HasActiveAlbum(albumKey, albumMBID)
		if _, ok, err := r.albumCache.Store().GetJob(context.Background(), albumKey); err != nil || ok {
			job, _, _ := r.albumCache.Store().GetJob(context.Background(), albumKey)
			storedJob, _ := r.debridCloudStore.Get(context.Background(), jobID)
			t.Fatalf("active Debrid cloud album enqueued auto-cache: ok=%v err=%v albumKey=%q activeAfter=%v storedJob=%+v cacheJob=%+v", ok, err, albumKey, activeAfter, storedJob, job)
		}
		ok, warmData, msg := m88Call(t, r, "album.warmup", map[string]any{
			"album_mbid": albumMBID, "album_title": album, "artist_name": artist,
			"client_token": "warm-cloud-m88", "album_track_count": 1,
			"tracks": []map[string]any{{"recording_mbid": "rec-m88-c1", "title": "Cloud One", "artist_name": artist, "album_mbid": albumMBID}},
		})
		if !ok {
			t.Fatalf("album.warmup failed: %s", msg)
		}
		if accepted, _ := warmData["accepted"].(bool); accepted || warmData["reason"] != "user_download" {
			t.Fatalf("album.warmup not skipped for Debrid cloud job: %+v", warmData)
		}
		if jobID != "" {
			ok, _, msg := m88Call(t, r, "debrid.cloud.cancel", map[string]any{"job_id": jobID})
			if !ok {
				t.Fatalf("debrid.cloud.cancel failed: %s", msg)
			}
			if r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) {
				t.Fatal("canceling Debrid cloud job did not unregister active album")
			}
		}
	})
}
