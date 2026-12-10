package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI Milestone 59.1 command tests. The fake daemon exposes only the Core M29
// playlist RPCs used by the import; downloads and stream opens are counted so
// the tests can prove resolution has no playback side effects.

type m59FakeCore struct {
	pbv1.UnimplementedDaemonServiceServer

	mu           sync.Mutex
	resolveCalls int
	startCalls   int
	openCalls    int
	page         []*pbv1.YouTubePlaylistItem
	title        string
	channel      string
	resolveErr   error
	sessionErr   error
	probeState   pbv1.YouTubeCapabilityState
	session      *pbv1.GetYouTubeSessionResponse
}

func newM59FakeCore() *m59FakeCore {
	return &m59FakeCore{
		title:      "Road Trip",
		channel:    "Test Channel",
		probeState: pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
		session: &pbv1.GetYouTubeSessionResponse{
			State:             "ok",
			Enabled:           true,
			CookiesConfigured: false,
			YoutubeMusicApi:   true,
		},
	}
}

func (s *m59FakeCore) setPage(items ...*pbv1.YouTubePlaylistItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.page = items
}

func (s *m59FakeCore) setResolveErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveErr = err
}

func (s *m59FakeCore) setProbeState(state pbv1.YouTubeCapabilityState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeState = state
}

func (s *m59FakeCore) counts() (resolve, start, open int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveCalls, s.startCalls, s.openCalls
}

func (s *m59FakeCore) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.49.0"}, nil
}

func (s *m59FakeCore) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.49.0", UserId: "node-m59", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (s *m59FakeCore) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	return &pbv1.ListGroupsResponse{}, nil
}

func (s *m59FakeCore) ProbeYouTube(context.Context, *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &pbv1.ProbeYouTubeResponse{
		Enabled: s.probeState != pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_DISABLED,
		State:   s.probeState,
		Message: "Ready",
	}, nil
}

func (s *m59FakeCore) GetYouTubeSession(context.Context, *pbv1.GetYouTubeSessionRequest) (*pbv1.GetYouTubeSessionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionErr != nil {
		return nil, s.sessionErr
	}
	return s.session, nil
}

func (s *m59FakeCore) ResolveYouTubePlaylist(_ context.Context, req *pbv1.ResolveYouTubePlaylistRequest) (*pbv1.ResolveYouTubePlaylistResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resolveCalls++
	if s.resolveErr != nil {
		return nil, s.resolveErr
	}
	limit := int(req.GetLimit())
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	start := 0
	if req.GetCursor() != "" {
		start, _ = strconv.Atoi(req.GetCursor())
	}
	if start < 0 {
		start = 0
	}
	if start > len(s.page) {
		start = len(s.page)
	}
	end := start + limit
	if end > len(s.page) {
		end = len(s.page)
	}
	next := ""
	if end < len(s.page) {
		next = strconv.Itoa(end)
	}
	items := append([]*pbv1.YouTubePlaylistItem(nil), s.page[start:end]...)
	return &pbv1.ResolveYouTubePlaylistResponse{
		PlaylistId: "PLtest",
		Title:      s.title,
		Channel:    s.channel,
		Items:      items,
		NextCursor: next,
		Total:      uint32(len(s.page)),
	}, nil
}

func (s *m59FakeCore) StartYouTubeDownload(context.Context, *pbv1.StartYouTubeDownloadRequest) (*pbv1.StartYouTubeDownloadResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startCalls++
	return nil, status.Error(codes.FailedPrecondition, "download must not be called during playlist import")
}

func (s *m59FakeCore) OpenYouTubeStream(context.Context, *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.openCalls++
	return nil, status.Error(codes.FailedPrecondition, "stream must not be opened during playlist import")
}

type m59EventRecorder struct {
	mu     sync.Mutex
	events []string
}

func (e *m59EventRecorder) emit(eventType, _ string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.events = append(e.events, eventType)
}

func (e *m59EventRecorder) count(eventType string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, event := range e.events {
		if event == eventType {
			n++
		}
	}
	return n
}

func startM59Router(t *testing.T) (*Router, *m59FakeCore, *m59EventRecorder, func()) {
	t.Helper()
	tmp := t.TempDir()
	fake := newM59FakeCore()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcServer := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(grpcServer, fake)
	go func() { _ = grpcServer.Serve(lis) }()

	recorder := &m59EventRecorder{}
	router := NewRouter(Config{
		DataDir:    filepath.Join(tmp, "data"),
		ConfigDir:  filepath.Join(tmp, "config"),
		CacheDir:   filepath.Join(tmp, "cache"),
		DaemonAddr: lis.Addr().String(),
		LogLevel:   "error",
	}, recorder.emit)
	if _, err := router.Start(context.Background()); err != nil {
		grpcServer.Stop()
		t.Fatalf("router.Start: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if router.daemonClient != nil && router.daemonClient.IsConnected() && router.daemonClient.SupportsYouTube() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if router.daemonClient == nil || !router.daemonClient.SupportsYouTube() {
		router.Stop()
		grpcServer.Stop()
		t.Fatal("daemon client never discovered FeatureYouTube")
	}
	return router, fake, recorder, func() {
		router.Stop()
		grpcServer.Stop()
	}
}

func m59Item(title, channel string, duration uint64) *pbv1.YouTubePlaylistItem {
	return &pbv1.YouTubePlaylistItem{VideoId: "vid-" + title, Title: title, Channel: channel, DurationMs: duration}
}

func seedM59Liked(t *testing.T, router *Router, title, artist string) {
	t.Helper()
	if _, _, err := router.libraryStore.ToggleLikedSong(context.Background(), library.LibraryTrack{
		Title:      title,
		ArtistName: artist,
		DurationMS: 180000,
	}); err != nil {
		t.Fatalf("seed liked song %q: %v", title, err)
	}
}

func callM59Envelope(t *testing.T, router *Router, method string, request any) m57Envelope {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var envelope m57Envelope
	if err := json.Unmarshal(router.Call(context.Background(), method, raw), &envelope); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return envelope
}

func requireM59Code(t *testing.T, method string, envelope m57Envelope, wantCode, wantText string) {
	t.Helper()
	if envelope.OK || envelope.Code != wantCode || envelope.Error != wantText {
		t.Fatalf("%s: ok=%v code=%q error=%q, want code=%q error=%q", method, envelope.OK, envelope.Code, envelope.Error, wantCode, wantText)
	}
}

func TestM59_1YouTubePlaylistImportCapabilityGate(t *testing.T) {
	t.Parallel()
	router, fake, _, cleanup := startM59Router(t)
	defer cleanup()

	unimplemented := status.Error(codes.Unimplemented, "method ResolveYouTubePlaylist not implemented")
	fake.mu.Lock()
	fake.sessionErr = unimplemented
	fake.resolveErr = unimplemented
	fake.mu.Unlock()

	capability := callM59Envelope(t, router, "youtube.playlist.capability", map[string]any{})
	if !capability.OK {
		t.Fatalf("capability failed: %#v", capability)
	}
	var capData map[string]any
	if err := json.Unmarshal(capability.Data, &capData); err != nil {
		t.Fatalf("decode capability: %v", err)
	}
	if capData["supported"] != false || capData["message"] != youtubePlaylistUnsupportedCopy {
		t.Fatalf("capability = %#v", capData)
	}

	requireM59Code(t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
		"playlist_id": "PLtest",
	}), "unsupported", youtubePlaylistUnsupportedCopy)

	requireM59Code(t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "Old daemon import",
	}), "unsupported", youtubePlaylistUnsupportedCopy)

	_, start, open := fake.counts()
	if start != 0 || open != 0 {
		t.Fatalf("capability failure started downloads/streams: start=%d open=%d", start, open)
	}
	if playlists, err := router.libraryStore.ListPlaylists(context.Background()); err != nil || len(playlists) != 0 {
		t.Fatalf("capability failure wrote playlists: %v %v", playlists, err)
	}
}

func TestM59_1YouTubePlaylistImportPreviewAndDedupe(t *testing.T) {
	t.Parallel()
	router, fake, recorder, cleanup := startM59Router(t)
	defer cleanup()

	seedM59Liked(t, router, "Known One", "Artist A")
	seedM59Liked(t, router, "Known Two", "Artist B")
	fake.setPage(
		m59Item("Known One", "Artist A", 180000),
		m59Item("Known One", "Artist A", 180000),
		m59Item("Known Two", "Artist B", 210000),
		m59Item("Unknown", "Nobody", 90000),
	)

	preview := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
		"playlist_id": "https://music.youtube.com/playlist?list=PLtest",
		"limit":       2,
	}))
	if preview.PlaylistID != "PLtest" || preview.SuggestedName != "Road Trip" {
		t.Fatalf("preview identity = %#v", preview)
	}
	if preview.DetectedEntries != 2 || preview.WouldAdd != 1 || preview.DuplicatesInFile != 1 || preview.Unmatched != 0 {
		t.Fatalf("first page counts = %#v", preview)
	}
	if preview.NextCursor != "2" || len(preview.Items) != 2 {
		t.Fatalf("first page paging = %#v", preview)
	}
	if playlists, err := router.libraryStore.ListPlaylists(context.Background()); err != nil || len(playlists) != 0 {
		t.Fatalf("preview wrote playlists: %v %v", playlists, err)
	}

	second := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
		"playlist_id": preview.PlaylistID,
		"cursor":      preview.NextCursor,
		"limit":       2,
	}))
	if second.DetectedEntries != 2 || second.WouldAdd != 1 || second.Unmatched != 1 || second.NextCursor != "" {
		t.Fatalf("second page counts = %#v", second)
	}

	commit := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "YouTube Road Trip",
	}))
	if commit.Added != 2 || !commit.PlaylistCreated || commit.PlaylistID == "" {
		t.Fatalf("commit = %#v", commit)
	}
	if commit.DetectedEntries != 4 || commit.DuplicatesInFile != 1 || commit.Unmatched != 1 {
		t.Fatalf("commit counts = %#v", commit)
	}
	if commit.Matched != 3 || commit.Duplicates != 1 || commit.WouldAdd != 0 {
		t.Fatalf("commit totals = %#v", commit)
	}
	tracks, err := router.libraryStore.GetPlaylistTracks(context.Background(), commit.PlaylistID)
	if err != nil || len(tracks) != 2 {
		t.Fatalf("tracks = %#v, %v", tracks, err)
	}
	before, err := router.libraryStore.GetPlaylist(context.Background(), commit.PlaylistID)
	if err != nil {
		t.Fatalf("GetPlaylist: %v", err)
	}
	if recorder.count("library.updated") != 1 {
		t.Fatalf("commit events = %v", recorder.events)
	}

	secondImport := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id":        "PLtest",
		"target_playlist_id": commit.PlaylistID,
	}))
	if secondImport.Added != 0 || secondImport.PlaylistCreated || secondImport.DuplicatesInPlaylist != 2 {
		t.Fatalf("re-import = %#v", secondImport)
	}
	after, err := router.libraryStore.GetPlaylist(context.Background(), commit.PlaylistID)
	if err != nil {
		t.Fatalf("GetPlaylist after: %v", err)
	}
	if after.UpdatedAtUnix != before.UpdatedAtUnix || after.TrackCount != before.TrackCount {
		t.Fatalf("re-import changed the playlist: %#v -> %#v", before, after)
	}
	if recorder.count("library.updated") != 1 {
		t.Fatalf("re-import emitted an event: %v", recorder.events)
	}

	_, beforeItemsResolve, _ := fake.counts()
	fromItems := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "Items Only",
		"items": []map[string]any{
			{"title": "Known One", "channel": "Artist A", "duration_ms": 180000},
			{"title": "Known Two", "channel": "Artist B", "duration_ms": 210000},
		},
	}))
	_, afterItemsResolve, _ := fake.counts()
	if beforeItemsResolve != afterItemsResolve {
		t.Fatalf("items path re-resolved: before=%d after=%d", beforeItemsResolve, afterItemsResolve)
	}
	if fromItems.Added != 2 || !fromItems.PlaylistCreated {
		t.Fatalf("items import = %#v", fromItems)
	}

	playlistsBefore, _ := router.libraryStore.ListPlaylists(context.Background())
	requireM59Code(t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "No Matches",
		"items": []map[string]any{
			{"title": "Missing Song", "channel": "Nobody"},
		},
	}), "no_matches", youtubePlaylistNoMatchesCopy)
	playlistsAfter, _ := router.libraryStore.ListPlaylists(context.Background())
	if len(playlistsAfter) != len(playlistsBefore) {
		t.Fatalf("no-match import created a playlist: %d -> %d", len(playlistsBefore), len(playlistsAfter))
	}
}

func TestM59_1YouTubePlaylistImportNeverDownloads(t *testing.T) {
	t.Parallel()
	router, fake, _, cleanup := startM59Router(t)
	defer cleanup()

	seedM59Liked(t, router, "Known One", "Artist A")
	fake.setPage(m59Item("Known One", "Artist A", 180000))
	_ = decodeM57[youtubePlaylistResponse](t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
		"playlist_id": "PLtest",
	}))
	_ = decodeM57[youtubePlaylistResponse](t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "No Downloads",
	}))

	resolveCalls, startCalls, openCalls := fake.counts()
	if resolveCalls == 0 {
		t.Fatal("expected playlist resolution")
	}
	if startCalls != 0 || openCalls != 0 {
		t.Fatalf("playlist import downloaded/opened streams: start=%d open=%d", startCalls, openCalls)
	}
	pins, err := router.offlineStore.ListPins(context.Background(), "", "", "")
	if err != nil {
		t.Fatalf("ListPins: %v", err)
	}
	if len(pins) != 0 {
		t.Fatalf("playlist import pinned %d tracks", len(pins))
	}
}

func TestM59_1YouTubePlaylistPrivateAndAgeWalled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		err       error
		probe     pbv1.YouTubeCapabilityState
		wantCode  string
		wantError string
	}{
		{
			name:      "private or deleted",
			err:       status.Error(codes.NotFound, "playlist not found"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
			wantCode:  "playlist_unavailable",
			wantError: youtubePlaylistUnavailableCopy,
		},
		{
			name:      "age or consent wall",
			err:       status.Error(codes.PermissionDenied, "sign in to confirm your age"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
			wantCode:  "youtube_restricted",
			wantError: youtubePlaylistRestrictedCopy,
		},
		{
			name:      "disabled",
			err:       status.Error(codes.FailedPrecondition, "youtube disabled"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_DISABLED,
			wantCode:  "youtube_disabled",
			wantError: youtubePlaylistDisabledCopy,
		},
		{
			name:      "binary missing",
			err:       status.Error(codes.FailedPrecondition, "yt-dlp missing"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_MISSING,
			wantCode:  "youtube_binary_missing",
			wantError: youtubePlaylistBinaryCopy,
		},
		{
			name:      "invalid link",
			err:       status.Error(codes.InvalidArgument, "invalid playlist"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
			wantCode:  "invalid_argument",
			wantError: youtubePlaylistInvalidCopy,
		},
		{
			name:      "upstream unavailable",
			err:       status.Error(codes.Unavailable, "network unavailable"),
			probe:     pbv1.YouTubeCapabilityState_YOUTUBE_CAPABILITY_STATE_READY,
			wantCode:  "upstream_unavailable",
			wantError: youtubePlaylistUpstreamCopy,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, fake, _, cleanup := startM59Router(t)
			defer cleanup()
			fake.setResolveErr(tc.err)
			fake.setProbeState(tc.probe)
			requireM59Code(t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
				"playlist_id": "PLtest",
			}), tc.wantCode, tc.wantError)
		})
	}

	t.Run("empty playlist", func(t *testing.T) {
		router, fake, _, cleanup := startM59Router(t)
		defer cleanup()
		fake.setPage()
		requireM59Code(t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
			"playlist_id": "PLtest",
		}), "empty_playlist", youtubePlaylistEmptyCopy)
	})
}

func TestM59_1YouTubePlaylistRejectsOversizedItemPayload(t *testing.T) {
	t.Parallel()
	router, _, _, cleanup := startM59Router(t)
	defer cleanup()
	items := make([]map[string]any, library.PlaylistImportMaxEntries+1)
	for i := range items {
		items[i] = map[string]any{"title": fmt.Sprintf("Track %d", i), "channel": "Artist"}
	}
	requireM59Code(t, "youtube.playlist.import", callM59Envelope(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "Too Large",
		"items":       items,
	}), "invalid_argument", "That playlist has too many entries to import (the limit is 5,000).")
}

func TestM59_1YouTubePlaylistResolveRejectsUnsupportedCursor(t *testing.T) {
	t.Parallel()
	router, fake, _, cleanup := startM59Router(t)
	defer cleanup()
	fake.setResolveErr(status.Error(codes.InvalidArgument, "bad cursor"))
	requireM59Code(t, "youtube.playlist.resolve", callM59Envelope(t, router, "youtube.playlist.resolve", map[string]any{
		"playlist_id": "PLtest",
		"cursor":      strings.Repeat("c", youtubePlaylistMaxCursor+1),
	}), "invalid_argument", youtubePlaylistInvalidCopy)
}

func TestM59_1YouTubePlaylistItemsImportWithoutDaemon(t *testing.T) {
	t.Parallel()
	router, _ := startM57Router(t, Config{OfflineMode: true})
	seedM59Liked(t, router, "Known One", "Artist A")

	resp := decodeM57[youtubePlaylistResponse](t, "youtube.playlist.import", callM57(t, router, "youtube.playlist.import", map[string]any{
		"playlist_id": "PLtest",
		"name":        "Resolved Offline",
		"items": []map[string]any{
			{"title": "Known One", "channel": "Artist A", "duration_ms": 180000},
		},
	}))
	if resp.Added != 1 || !resp.PlaylistCreated {
		t.Fatalf("offline resolved-items import = %#v", resp)
	}
}
