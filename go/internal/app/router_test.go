package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type capturedEvent struct {
	eventType   string
	payloadJSON string
}

func isolatedConfig(t *testing.T, endpoints metadata.Endpoints) Config {
	t.Helper()
	base := t.TempDir()
	return Config{
		LogLevel:      "debug",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		PluginsDir:    filepath.Join(base, "plugins"),
		DisableDaemon: true,
		Endpoints:     endpoints,
	}
}

func TestRouterPingAndVersion(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		events []capturedEvent
	)

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), func(eventType, payloadJSON string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, capturedEvent{eventType: eventType, payloadJSON: payloadJSON})
	})

	startRes, err := router.Start(context.Background())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	if startRes.App != AppName || startRes.Version != version.Version || startRes.ABIVersion != ABIVersion {
		t.Fatalf("unexpected start result: %+v", startRes)
	}

	rawPing := router.Call(context.Background(), "core.ping", []byte(`{"message":"hello","emit_event":true}`))
	var pingEnv struct {
		OK    bool       `json:"ok"`
		Data  PingResult `json:"data"`
		Error string     `json:"error"`
	}
	if err := json.Unmarshal(rawPing, &pingEnv); err != nil {
		t.Fatalf("unmarshal ping response: %v (raw=%s)", err, string(rawPing))
	}
	if !pingEnv.OK || !pingEnv.Data.Pong || pingEnv.Data.Message != "hello" || pingEnv.Data.Version != version.Version {
		t.Fatalf("unexpected ping envelope: %+v", pingEnv)
	}

	mu.Lock()
	if len(events) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 emitted event, got %d", len(events))
	}
	gotEvent := events[0]
	mu.Unlock()

	if gotEvent.eventType != "core.pong" {
		t.Fatalf("expected core.pong event, got %q", gotEvent.eventType)
	}

	rawVer := router.Call(context.Background(), "core.version", nil)
	var verEnv struct {
		OK    bool          `json:"ok"`
		Data  VersionResult `json:"data"`
		Error string        `json:"error"`
	}
	if err := json.Unmarshal(rawVer, &verEnv); err != nil {
		t.Fatalf("unmarshal version response: %v", err)
	}
	if !verEnv.OK || verEnv.Data.App != AppName || verEnv.Data.Version != version.Version || verEnv.Data.GoVersion == "" {
		t.Fatalf("unexpected version envelope: %+v", verEnv)
	}
}

func TestRouterErrorHandlingAndLifecycle(t *testing.T) {
	t.Parallel()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)

	// Calling before Start returns error envelope.
	raw := router.Call(context.Background(), "core.ping", nil)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error before start, got %+v", env)
	}

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Double Start fails.
	if _, err := router.Start(context.Background()); err == nil {
		t.Fatal("expected error on double Start")
	}

	// Unknown method returns error envelope.
	raw = router.Call(context.Background(), "catalog.nonexistent", []byte(`{}`))
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal unknown method envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error for unknown method, got %+v", env)
	}

	// Invalid JSON payload returns error envelope.
	raw = router.Call(context.Background(), "core.ping", []byte(`{not-json`))
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal invalid json envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error for invalid json, got %+v", env)
	}

	router.Stop()
	router.Stop()

	// Calling after Stop returns error envelope.
	raw = router.Call(context.Background(), "core.ping", nil)
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal post-stop envelope: %v", err)
	}
	if env.OK {
		t.Fatalf("expected error after Stop, got %+v", env)
	}
}

func TestRouterConcurrentCallsAndEvents(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		count int
	)
	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), func(eventType, _ string) {
		if eventType == "core.pong" {
			mu.Lock()
			count++
			mu.Unlock()
		}
	})

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			raw := router.Call(context.Background(), "core.ping", []byte(`{"emit_event":true}`))
			var env Envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Errorf("unmarshal concurrent ping: %v", err)
				return
			}
			if !env.OK {
				t.Errorf("concurrent ping failed: %s", env.Error)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	got := count
	mu.Unlock()
	if got != workers {
		t.Fatalf("expected %d core.pong events, got %d", workers, got)
	}
}

func TestRouterMilestone1CatalogSettingsAndCacheEndToEnd(t *testing.T) {
	t.Parallel()

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 50, G: 180, B: 90, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode synthetic png: %v", err)
	}

	slowGate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") == "slow-query" {
			select {
			case <-r.Context().Done():
				return
			case <-slowGate:
			}
		}
		switch r.URL.Path {
		case "/lb/1/explore/fresh-releases/":
			_, _ = w.Write([]byte(`{"payload":{"releases":[{"release_mbid":"rel-1","release_group_mbid":"rg-1","release_name":"Discovery","artist_credit_name":"Daft Punk","artist_mbids":["art-1"],"release_date":"2026-11-15","caa_release_mbid":"rel-1"}]}}`))
		case "/lb/1/stats/sitewide/release-groups":
			_, _ = w.Write([]byte(`{"payload":{"release_groups":[{"release_group_mbid":"rg-1","release_group_name":"Discovery","artist_name":"Daft Punk","artist_mbids":["art-1"],"caa_release_mbid":"rel-1","listen_count":42000}]}}`))
		case "/mb/artist":
			_, _ = w.Write([]byte(`{"artists":[{"id":"art-1","name":"Daft Punk","country":"FR"}]}`))
		case "/mb/release-group":
			_, _ = w.Write([]byte(`{"release-groups":[{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}]}]}`))
		case "/mb/recording":
			_, _ = w.Write([]byte(`{"recordings":[{"id":"rec-1","title":"One More Time","length":320000,"artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}]}]}`))
		case "/mb/artist/art-1":
			_, _ = w.Write([]byte(`{"id":"art-1","name":"Daft Punk","country":"FR","release-groups":[{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12"}]}`))
		case "/lb/1/popularity/top-recordings-for-artist/art-1":
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-1","recording_name":"One More Time","release_group_mbid":"rg-1","release_name":"Discovery","length":320000}]`))
		case "/lb/similar-artists/json":
			_, _ = w.Write([]byte(`[{"artist_mbid":"art-2","name":"Justice","score":9500,"reference_mbid":"art-1"}]`))
		case "/mb/release-group/rg-1":
			_, _ = w.Write([]byte(`{"id":"rg-1","title":"Discovery","primary-type":"Album","first-release-date":"2001-03-12","artist-credit":[{"name":"Daft Punk","artist":{"id":"art-1","name":"Daft Punk"}}],"releases":[{"id":"rel-1","status":"Official","date":"2001-03-12"}]}`))
		case "/mb/release/rel-1":
			_, _ = w.Write([]byte(`{"id":"rel-1","title":"Discovery","date":"2001-03-12","label-info":[{"label":{"name":"Virgin"}}],"media":[{"position":1,"tracks":[{"id":"t-1","position":1,"title":"One More Time","length":320000,"recording":{"id":"rec-1","title":"One More Time","length":320000}}]}]}`))
		case "/lrc/get":
			_, _ = w.Write([]byte(`{"id":1,"trackName":"One More Time","artistName":"Daft Punk","syncedLyrics":"[00:02.00]One more time","plainLyrics":"One more time","instrumental":false}`))
		case "/caa/release/rel-1/front-250", "/caa/release-group/rg-1/front-250", "/caa/release-group/rg-1/front-500":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBuf.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer func() {
		close(slowGate)
		srv.Close()
	}()

	var (
		mu             sync.Mutex
		settingsEvents int
	)
	cfg := isolatedConfig(t, metadata.Endpoints{
		MusicBrainz:     srv.URL + "/mb",
		CoverArtArchive: srv.URL + "/caa",
		ListenBrainz:    srv.URL + "/lb",
		LRCLIB:          srv.URL + "/lrc",
	})
	router := NewRouter(cfg, func(eventType, _ string) {
		if eventType == "settings.updated" {
			mu.Lock()
			settingsEvents++
			mu.Unlock()
		}
	})
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// 1. catalog.home
	rawHome := router.Call(context.Background(), "catalog.home", []byte(`{}`))
	var homeEnv struct {
		OK   bool              `json:"ok"`
		Data metadata.HomeFeed `json:"data"`
	}
	if err := json.Unmarshal(rawHome, &homeEnv); err != nil || !homeEnv.OK || len(homeEnv.Data.Shelves) < 1 {
		t.Fatalf("catalog.home unexpected: %s (err=%v)", string(rawHome), err)
	}

	// 2. catalog.search
	rawSearch := router.Call(context.Background(), "catalog.search", []byte(`{"query":"Daft Punk","filter":"all","limit":5}`))
	var searchEnv struct {
		OK   bool                   `json:"ok"`
		Data metadata.SearchResults `json:"data"`
	}
	if err := json.Unmarshal(rawSearch, &searchEnv); err != nil || !searchEnv.OK || len(searchEnv.Data.Artists) != 1 || len(searchEnv.Data.Albums) != 1 || len(searchEnv.Data.Tracks) != 1 {
		t.Fatalf("catalog.search unexpected: %s (err=%v)", string(rawSearch), err)
	}

	// 3. Superseded search cancels previous slow search immediately
	slowErrCh := make(chan string, 1)
	go func() {
		resp := router.Call(context.Background(), "catalog.search", []byte(`{"query":"slow-query","filter":"artists"}`))
		var e Envelope
		_ = json.Unmarshal(resp, &e)
		slowErrCh <- e.Error
	}()
	time.Sleep(40 * time.Millisecond)
	rawFast := router.Call(context.Background(), "catalog.search", []byte(`{"query":"Daft Punk","filter":"artists"}`))
	var fastEnv Envelope
	if err := json.Unmarshal(rawFast, &fastEnv); err != nil || !fastEnv.OK {
		t.Fatalf("fast superseding search failed: %s", string(rawFast))
	}
	select {
	case errMsg := <-slowErrCh:
		if !strings.Contains(errMsg, "canceled") {
			t.Fatalf("expected superseded search to cancel, got error %q", errMsg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for superseded search cancellation")
	}

	// 4. catalog.artist
	rawArtist := router.Call(context.Background(), "catalog.artist", []byte(`{"mbid":"art-1"}`))
	var artistEnv struct {
		OK   bool                `json:"ok"`
		Data metadata.ArtistMeta `json:"data"`
	}
	if err := json.Unmarshal(rawArtist, &artistEnv); err != nil || !artistEnv.OK || artistEnv.Data.Name != "Daft Punk" || len(artistEnv.Data.SimilarArtists) != 1 {
		t.Fatalf("catalog.artist unexpected: %s", string(rawArtist))
	}

	// 5. catalog.album
	rawAlbum := router.Call(context.Background(), "catalog.album", []byte(`{"mbid":"rg-1"}`))
	var albumEnv struct {
		OK   bool               `json:"ok"`
		Data metadata.AlbumMeta `json:"data"`
	}
	if err := json.Unmarshal(rawAlbum, &albumEnv); err != nil || !albumEnv.OK || albumEnv.Data.Title != "Discovery" || len(albumEnv.Data.Tracks) != 1 {
		t.Fatalf("catalog.album unexpected: %s", string(rawAlbum))
	}

	// 6. catalog.lyrics
	rawLyrics := router.Call(context.Background(), "catalog.lyrics", []byte(`{"recording_mbid":"rec-1","artist_name":"Daft Punk","track_name":"One More Time"}`))
	var lyricsEnv struct {
		OK   bool                `json:"ok"`
		Data metadata.LyricsData `json:"data"`
	}
	if err := json.Unmarshal(rawLyrics, &lyricsEnv); err != nil || !lyricsEnv.OK || len(lyricsEnv.Data.SyncedLines) != 1 {
		t.Fatalf("catalog.lyrics unexpected: %s", string(rawLyrics))
	}

	// 7. settings.get & settings.update
	rawGetSettings := router.Call(context.Background(), "settings.get", nil)
	var settingsEnv struct {
		OK   bool            `json:"ok"`
		Data config.Settings `json:"data"`
	}
	if err := json.Unmarshal(rawGetSettings, &settingsEnv); err != nil || !settingsEnv.OK || !settingsEnv.Data.Metadata.MusicBrainzEnabled {
		t.Fatalf("settings.get unexpected: %s", string(rawGetSettings))
	}

	rawUpdateSettings := router.Call(context.Background(), "settings.update", []byte(`{"metadata":{"deezer_enabled":true,"lastfm_enabled":true,"lastfm_api_key":"demo-key"}}`))
	var updatedEnv struct {
		OK   bool            `json:"ok"`
		Data config.Settings `json:"data"`
	}
	if err := json.Unmarshal(rawUpdateSettings, &updatedEnv); err != nil || !updatedEnv.OK || !updatedEnv.Data.Metadata.DeezerEnabled || updatedEnv.Data.Metadata.LastFMAPIKey != "demo-key" {
		t.Fatalf("settings.update unexpected: %s", string(rawUpdateSettings))
	}
	mu.Lock()
	gotEvents := settingsEvents
	mu.Unlock()
	if gotEvents != 1 {
		t.Fatalf("expected 1 settings.updated event, got %d", gotEvents)
	}

	// 8. cache.stats & cache.clear
	rawStats := router.Call(context.Background(), "cache.stats", nil)
	var statsEnv struct {
		OK   bool                       `json:"ok"`
		Data metadata.CacheStatsSummary `json:"data"`
	}
	if err := json.Unmarshal(rawStats, &statsEnv); err != nil || !statsEnv.OK || statsEnv.Data.MetadataEntries == 0 || statsEnv.Data.ArtworkFiles == 0 {
		t.Fatalf("cache.stats unexpected: %s", string(rawStats))
	}

	rawClear := router.Call(context.Background(), "cache.clear", []byte(`{"target":"all"}`))
	var clearEnv struct {
		OK   bool               `json:"ok"`
		Data ClearCacheResponse `json:"data"`
	}
	if err := json.Unmarshal(rawClear, &clearEnv); err != nil || !clearEnv.OK || clearEnv.Data.Stats.MetadataEntries != 0 || clearEnv.Data.Stats.ArtworkFiles != 0 {
		t.Fatalf("cache.clear unexpected: %s", string(rawClear))
	}
}

type mockRouterDaemon struct {
	pbv1.UnimplementedDaemonServiceServer
}

func (m *mockRouterDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.5.0-router-test",
		UserId:            "user-router-1",
		NodePeerId:        "12D3KooWRouter",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
		GroupCount:        2,
	}, nil
}

func (m *mockRouterDaemon) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	return &pbv1.ListGroupsResponse{
		Groups: []*pbv1.GroupSummary{
			{GroupId: "grp-priv", Name: "Close Friends", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE, DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED},
			{GroupId: "grp-pub", Name: "Public", Tier: pbv1.GroupTier_GROUP_TIER_PUBLIC, DefaultSwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN},
		},
	}, nil
}

func (m *mockRouterDaemon) Search(_ context.Context, _ *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	return &pbv1.SearchResponse{
		Hits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-priv",
				GroupName:       "Close Friends",
				InfoHashV2Hex:   "ih-priv-1",
				PiecesRootHex:   "pr-priv-1",
				FileName:        "01 - One More Time.flac",
				MimeType:        "audio/flac",
				SizeBytes:       34000000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				StreamUrl:       "http://127.0.0.1:17420/stream/grp-priv/pr-priv-1",
				Tags: map[string]string{
					"artist":      "Daft Punk",
					"album":       "Discovery",
					"title":       "One More Time",
					"duration_ms": "320000",
				},
			},
		},
	}, nil
}

func (m *mockRouterDaemon) GetSwarmHealth(_ context.Context, req *pbv1.GetSwarmStatusRequest) (*pbv1.GetSwarmStatusResponse, error) {
	return &pbv1.GetSwarmStatusResponse{
		Status: &pbv1.SwarmStatus{
			GroupId:          req.GetGroupId(),
			InfoHashV2Hex:    req.GetInfoHashV2Hex(),
			SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			ConnectedSeeders: 3,
			ActivePeers:      4,
		},
	}, nil
}

func (m *mockRouterDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockRouterDaemon) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	ih := req.GetInfoHash()
	if ih == "" {
		ih = "1234567890abcdef1234567890abcdef12345678"
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    ih,
		TorrentName: "Discovery (FLAC)",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "Discovery/cover.jpg", SizeBytes: 120000},
			{FileIndex: 1, Path: "Discovery/03 - Digital Love.flac", SizeBytes: 34500000},
		},
	}, nil
}

func (m *mockRouterDaemon) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	ih := req.GetInfoHash()
	if ih == "" {
		ih = "1234567890abcdef1234567890abcdef12345678"
	}
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  ih,
		FileIndex: req.GetFileIndex(),
		FilePath:  "Discovery/03 - Digital Love.flac",
		SizeBytes: 34500000,
		MimeType:  "audio/flac",
		StreamUrl: "http://127.0.0.1:17420/stream/external/" + ih + "/1",
		SwarmStats: &pbv1.SwarmStats{
			Seeders:  44,
			Leechers: 6,
			Peers:    50,
		},
	}, nil
}

func TestRouterMilestone2DaemonStreamResolveAndLibraryCommands(t *testing.T) {
	t.Parallel()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &mockRouterDaemon{})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, nil)

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// Wait until daemon.status reports connected.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw := router.Call(context.Background(), "daemon.status", nil)
		var stEnv struct {
			OK   bool                `json:"ok"`
			Data daemon.DaemonStatus `json:"data"`
		}
		if err := json.Unmarshal(raw, &stEnv); err == nil && stEnv.OK && stEnv.Data.Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	rawStatus := router.Call(context.Background(), "daemon.status", nil)
	var stEnv struct {
		OK   bool                `json:"ok"`
		Data daemon.DaemonStatus `json:"data"`
	}
	if err := json.Unmarshal(rawStatus, &stEnv); err != nil || !stEnv.OK || !stEnv.Data.Connected || stEnv.Data.Version != "0.5.0-router-test" {
		t.Fatalf("daemon.status unexpected: %s", string(rawStatus))
	}

	// stream.resolve resolves candidate via peerpolisd.
	rawResolve := router.Call(context.Background(), "stream.resolve", []byte(`{"track":{"recording_mbid":"rec-1","title":"One More Time","artist_name":"Daft Punk","album_title":"Discovery","duration_ms":320000}}`))
	var resEnv struct {
		OK   bool                    `json:"ok"`
		Data resolvers.ResolveResult `json:"data"`
	}
	if err := json.Unmarshal(rawResolve, &resEnv); err != nil || !resEnv.OK || resEnv.Data.Best == nil || resEnv.Data.Best.StreamURL != "http://127.0.0.1:17420/stream/grp-priv/pr-priv-1" {
		t.Fatalf("stream.resolve unexpected: %s", string(rawResolve))
	}

	// daemon.reconnect returns ok immediately.
	rawReconn := router.Call(context.Background(), "daemon.reconnect", []byte(`{}`))
	var reconnEnv Envelope
	if err := json.Unmarshal(rawReconn, &reconnEnv); err != nil || !reconnEnv.OK {
		t.Fatalf("daemon.reconnect unexpected: %s", string(rawReconn))
	}

	// library.liked.toggle + library.liked.list
	rawLike := router.Call(context.Background(), "library.liked.toggle", []byte(`{"recording_mbid":"rec-1","title":"One More Time","artist_name":"Daft Punk","duration_ms":320000}`))
	var likeEnv struct {
		OK   bool                `json:"ok"`
		Data ToggleLikedResponse `json:"data"`
	}
	if err := json.Unmarshal(rawLike, &likeEnv); err != nil || !likeEnv.OK || !likeEnv.Data.Liked {
		t.Fatalf("library.liked.toggle unexpected: %s", string(rawLike))
	}

	rawLikedList := router.Call(context.Background(), "library.liked.list", []byte(`{}`))
	var likedListEnv struct {
		OK   bool              `json:"ok"`
		Data LikedListResponse `json:"data"`
	}
	if err := json.Unmarshal(rawLikedList, &likedListEnv); err != nil || !likedListEnv.OK || len(likedListEnv.Data.Tracks) != 1 {
		t.Fatalf("library.liked.list unexpected: %s", string(rawLikedList))
	}

	// library.playlists.* full lifecycle
	rawCreate := router.Call(context.Background(), "library.playlists.create", []byte(`{"name":"Favorites","description":"Best tracks"}`))
	var plEnv struct {
		OK   bool                    `json:"ok"`
		Data library.PlaylistSummary `json:"data"`
	}
	if err := json.Unmarshal(rawCreate, &plEnv); err != nil || !plEnv.OK || plEnv.Data.ID == "" {
		t.Fatalf("library.playlists.create unexpected: %s", string(rawCreate))
	}
	plID := plEnv.Data.ID

	if raw := router.Call(context.Background(), "library.playlists.rename", []byte(`{"playlist_id":"`+plID+`","name":"Top FLAC"}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.playlists.rename failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.playlists.addTrack", []byte(`{"playlist_id":"`+plID+`","track":{"recording_mbid":"rec-1","title":"One More Time","artist_name":"Daft Punk","duration_ms":320000}}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.playlists.addTrack 1 failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.playlists.addTrack", []byte(`{"playlist_id":"`+plID+`","track":{"recording_mbid":"rec-2","title":"Aerodynamic","artist_name":"Daft Punk","duration_ms":212000}}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.playlists.addTrack 2 failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.playlists.reorder", []byte(`{"playlist_id":"`+plID+`","from_index":1,"to_index":0}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.playlists.reorder failed: %s", string(raw))
	}
	rawTracks := router.Call(context.Background(), "library.playlists.tracks", []byte(`{"playlist_id":"`+plID+`"}`))
	var tracksEnv struct {
		OK   bool                   `json:"ok"`
		Data PlaylistTracksResponse `json:"data"`
	}
	if err := json.Unmarshal(rawTracks, &tracksEnv); err != nil || !tracksEnv.OK || len(tracksEnv.Data.Tracks) != 2 || tracksEnv.Data.Tracks[0].Title != "Aerodynamic" {
		t.Fatalf("library.playlists.tracks unexpected: %s", string(rawTracks))
	}
	rawExport := router.Call(context.Background(), "library.playlists.export", []byte(`{"playlist_id":"`+plID+`","format":"m3u"}`))
	if !strings.Contains(string(rawExport), "#EXTM3U") {
		t.Fatalf("library.playlists.export unexpected: %s", string(rawExport))
	}
	if raw := router.Call(context.Background(), "library.playlists.removeTrack", []byte(`{"playlist_id":"`+plID+`","position":0}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.playlists.removeTrack failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.playlists.list", nil); !strings.Contains(string(raw), `"Top FLAC"`) {
		t.Fatalf("library.playlists.list unexpected: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.playlists.delete", []byte(`{"playlist_id":"`+plID+`"}`)); !strings.Contains(string(raw), `"deleted":true`) {
		t.Fatalf("library.playlists.delete failed: %s", string(raw))
	}

	// Saved albums, followed artists, play history
	if raw := router.Call(context.Background(), "library.savedAlbums.toggle", []byte(`{"release_group_mbid":"rg-1","title":"Discovery","artist_name":"Daft Punk"}`)); !strings.Contains(string(raw), `"saved":true`) {
		t.Fatalf("library.savedAlbums.toggle failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.savedAlbums.list", nil); !strings.Contains(string(raw), `"Discovery"`) {
		t.Fatalf("library.savedAlbums.list failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.followedArtists.toggle", []byte(`{"mbid":"art-1","name":"Daft Punk"}`)); !strings.Contains(string(raw), `"followed":true`) {
		t.Fatalf("library.followedArtists.toggle failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.followedArtists.list", nil); !strings.Contains(string(raw), `"Daft Punk"`) {
		t.Fatalf("library.followedArtists.list failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.history.record", []byte(`{"recording_mbid":"rec-1","title":"One More Time","artist_name":"Daft Punk","source_group_id":"grp-priv","swarm_visibility":"ISOLATED"}`)); !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("library.history.record failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "library.history.list", []byte(`{"limit":10}`)); !strings.Contains(string(raw), `"One More Time"`) {
		t.Fatalf("library.history.list failed: %s", string(raw))
	}
}

func TestRouterMilestone3ExternalAddonsStreamResolveAndOpenCandidate(t *testing.T) {
	t.Parallel()

	// Local mock peerpolisd supporting InspectExternalTorrent & OpenExternalPublicStream.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &mockRouterDaemon{})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	// Local mock Stremio HTTP addon + Torznab XML endpoint.
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/stremio/manifest.json":
			_, _ = w.Write([]byte(`{
				"id": "org.local.stremio-music",
				"name": "Local Music Addon",
				"version": "1.0.0",
				"description": "Offline test Stremio addon",
				"types": ["track"],
				"resources": ["stream"],
				"idPrefixes": ["mbid:", "query:"]
			}`))
		case strings.HasPrefix(r.URL.Path, "/stremio/stream/track/"):
			_, _ = w.Write([]byte(`{
				"streams": [
					{
						"title": "Daft Punk - Discovery (FLAC)",
						"infoHash": "1234567890abcdef1234567890abcdef12345678",
						"codec": "FLAC",
						"seeders": 44,
						"leechers": 6,
						"sizeBytes": 345000000
					}
				]
			}`))
		case r.URL.Path == "/torznab":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Mock Jackett</title>
    <item>
      <title>Daft Punk - Discovery [MP3 320kbps]</title>
      <torznab:attr name="seeders" value="22"/>
      <torznab:attr name="peers" value="25"/>
      <torznab:attr name="size" value="120000000"/>
      <torznab:attr name="infohash" value="abcdefabcdefabcdefabcdefabcdefabcdefabcd"/>
    </item>
  </channel>
</rss>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer extSrv.Close()

	base := t.TempDir()
	pluginsDir := filepath.Join(base, "plugins")
	samplePluginDir := filepath.Join(pluginsDir, "sample-local")
	if err := os.MkdirAll(samplePluginDir, 0o755); err != nil {
		t.Fatalf("mkdir sample plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(samplePluginDir, "run.sh"), []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil {
		t.Fatalf("write run.sh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(samplePluginDir, "plugin.json"), []byte(`{"id":"sample-local","name":"Sample Local Plugin","version":"0.1.0","executable":"run.sh"}`), 0o600); err != nil {
		t.Fatalf("write plugin.json: %v", err)
	}

	router := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		PluginsDir:  pluginsDir,
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, nil)

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	// Wait until mock peerpolisd connects.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw := router.Call(context.Background(), "daemon.status", nil)
		if strings.Contains(string(raw), `"connected":true`) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 1. addons.list confirms zero preinstalled HTTP/Torznab trackers and detects scanned local plugin.
	rawList := router.Call(context.Background(), "addons.list", nil)
	var listEnv struct {
		OK   bool               `json:"ok"`
		Data AddonsListResponse `json:"data"`
	}
	if err := json.Unmarshal(rawList, &listEnv); err != nil || !listEnv.OK || len(listEnv.Data.HTTPAddons) != 0 || len(listEnv.Data.TorznabIndexers) != 0 || len(listEnv.Data.SubprocessPlugins) != 1 {
		t.Fatalf("addons.list initial unexpected: %s", string(rawList))
	}

	// 2. addons.http.install
	rawInstall := router.Call(context.Background(), "addons.http.install", []byte(`{"manifest_url":"`+extSrv.URL+`/stremio/manifest.json"}`))
	if !strings.Contains(string(rawInstall), `"ok":true`) || !strings.Contains(string(rawInstall), `"org.local.stremio-music"`) {
		t.Fatalf("addons.http.install failed: %s", string(rawInstall))
	}

	// 3. addons.torznab.add
	rawTZ := router.Call(context.Background(), "addons.torznab.add", []byte(`{"name":"Mock Jackett","base_url":"`+extSrv.URL+`/torznab","api_key":"k123"}`))
	var tzEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			Indexer library.TorznabIndexerRecord `json:"indexer"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawTZ, &tzEnv); err != nil || !tzEnv.OK || tzEnv.Data.Indexer.ID == "" {
		t.Fatalf("addons.torznab.add failed: %s", string(rawTZ))
	}
	tzID := tzEnv.Data.Indexer.ID

	// 4. addons.plugins.scan & toggle
	rawScan := router.Call(context.Background(), "addons.plugins.scan", []byte(`{}`))
	if !strings.Contains(string(rawScan), `"sample-local"`) {
		t.Fatalf("addons.plugins.scan failed: %s", string(rawScan))
	}
	if raw := router.Call(context.Background(), "addons.plugins.toggle", []byte(`{"id":"sample-local","enabled":false}`)); !strings.Contains(string(raw), `"enabled":false`) {
		t.Fatalf("addons.plugins.toggle failed: %s", string(raw))
	}

	// 5. addons.reorder (move torznab up)
	rawReorder := router.Call(context.Background(), "addons.reorder", []byte(`{"kind":"torznab","id":"`+tzID+`","direction":"up"}`))
	if !strings.Contains(string(rawReorder), `"ok":true`) {
		t.Fatalf("addons.reorder failed: %s", string(rawReorder))
	}

	// 6. addons.test queries enabled HTTP addon + Torznab indexer offline
	rawTest := router.Call(context.Background(), "addons.test", []byte(`{"artist":"Daft Punk","title":"Digital Love","album":"Discovery"}`))
	var testEnv struct {
		OK   bool               `json:"ok"`
		Data AddonsTestResponse `json:"data"`
	}
	if err := json.Unmarshal(rawTest, &testEnv); err != nil || !testEnv.OK || len(testEnv.Data.Results) != 2 {
		t.Fatalf("addons.test unexpected: %s", string(rawTest))
	}

	// 7. settings.update -> Ask First fallback mode
	rawUpd := router.Call(context.Background(), "settings.update", []byte(`{"playback":{"prefer_peerpolis_groups":true,"quality_profile":"lossless","external_fallback_mode":"ask"}}`))
	if !strings.Contains(string(rawUpd), `"external_fallback_mode":"ask"`) {
		t.Fatalf("settings.update fallback mode failed: %s", string(rawUpd))
	}

	// 8. stream.resolve on a track absent from PeerPolis groups triggers external_fallback_needed=true in Ask First mode
	rawAsk := router.Call(context.Background(), "stream.resolve", []byte(`{"track":{"recording_mbid":"rec-dl-3","title":"Digital Love","artist_name":"Daft Punk","album_title":"Discovery","track_number":3}}`))
	var askResEnv struct {
		OK   bool                    `json:"ok"`
		Data resolvers.ResolveResult `json:"data"`
	}
	if err := json.Unmarshal(rawAsk, &askResEnv); err != nil || !askResEnv.OK || !askResEnv.Data.ExternalFallbackNeeded || askResEnv.Data.ExternalQueried {
		t.Fatalf("expected Ask First external_fallback_needed=true: %s", string(rawAsk))
	}

	// 9. stream.resolve with include_external=true returns Tier 4 FLAC + MP3 candidates
	rawExt := router.Call(context.Background(), "stream.resolve", []byte(`{"track":{"recording_mbid":"rec-dl-3","title":"Digital Love","artist_name":"Daft Punk","album_title":"Discovery","track_number":3},"include_external":true}`))
	var extResEnv struct {
		OK   bool                    `json:"ok"`
		Data resolvers.ResolveResult `json:"data"`
	}
	if err := json.Unmarshal(rawExt, &extResEnv); err != nil || !extResEnv.OK || extResEnv.Data.Best == nil || len(extResEnv.Data.Candidates) != 2 {
		t.Fatalf("expected 2 Tier 4 candidates: %s", string(rawExt))
	}
	if extResEnv.Data.Best.Codec != "FLAC" || !extResEnv.Data.Best.RequiresInspect {
		t.Fatalf("expected FLAC candidate needing inspection first, got %+v", extResEnv.Data.Best)
	}

	// 10. stream.openCandidate executes InspectExternalTorrent -> TrackMatcher -> OpenExternalPublicStream
	openPayload, _ := json.Marshal(StreamOpenCandidateRequest{
		Candidate: *extResEnv.Data.Best,
		Track: metadata.TrackMeta{
			RecordingMBID: "rec-dl-3",
			Title:         "Digital Love",
			ArtistName:    "Daft Punk",
			AlbumTitle:    "Discovery",
			TrackNumber:   3,
		},
	})
	rawOpen := router.Call(context.Background(), "stream.openCandidate", openPayload)
	var openEnv struct {
		OK   bool                          `json:"ok"`
		Data resolvers.OpenCandidateResult `json:"data"`
	}
	if err := json.Unmarshal(rawOpen, &openEnv); err != nil || !openEnv.OK ||
		openEnv.Data.Candidate.StreamURL != "http://127.0.0.1:17420/stream/external/1234567890abcdef1234567890abcdef12345678/1" ||
		openEnv.Data.Candidate.Visibility != "PUBLIC_OPEN" ||
		openEnv.Data.Candidate.Seeders != 44 ||
		openEnv.Data.Candidate.Leechers != 6 {
		t.Fatalf("stream.openCandidate unexpected: %s", string(rawOpen))
	}

	// 11. Toggle & Remove HTTP addon and Torznab indexer
	if raw := router.Call(context.Background(), "addons.http.toggle", []byte(`{"id":"org.local.stremio-music","enabled":false}`)); !strings.Contains(string(raw), `"enabled":false`) {
		t.Fatalf("addons.http.toggle failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "addons.torznab.toggle", []byte(`{"id":"`+tzID+`","enabled":false}`)); !strings.Contains(string(raw), `"enabled":false`) {
		t.Fatalf("addons.torznab.toggle failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "addons.http.remove", []byte(`{"id":"org.local.stremio-music"}`)); !strings.Contains(string(raw), `"removed":true`) {
		t.Fatalf("addons.http.remove failed: %s", string(raw))
	}
	if raw := router.Call(context.Background(), "addons.torznab.remove", []byte(`{"id":"`+tzID+`"}`)); !strings.Contains(string(raw), `"removed":true`) {
		t.Fatalf("addons.torznab.remove failed: %s", string(raw))
	}
}

func TestRouterEnvDaemonOverrideAndHermeticOfflineMode(t *testing.T) {
	sockDir, err := os.MkdirTemp("", "pp-rtr-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	sockPath := filepath.Join(sockDir, "peerpolis.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &mockRouterDaemon{})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	t.Setenv("PEERPOLIS_GRPC_ADDR", "unix://"+sockPath)

	// 1. OfflineMode without explicit DaemonAddr must remain hermetic and ignore PEERPOLIS_GRPC_ADDR.
	offlineBase := t.TempDir()
	offlineRouter := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(offlineBase, "config"),
		CacheDir:    filepath.Join(offlineBase, "cache"),
		OfflineMode: true,
	}, nil)
	if _, err := offlineRouter.Start(context.Background()); err != nil {
		t.Fatalf("offlineRouter.Start failed: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	rawOffline := offlineRouter.Call(context.Background(), "daemon.status", nil)
	if strings.Contains(string(rawOffline), `"connected":true`) {
		t.Fatalf("expected offline router to stay disconnected even when PEERPOLIS_GRPC_ADDR is set: %s", string(rawOffline))
	}
	offlineRouter.Stop()

	// 2. Normal startup automatically picks up PEERPOLIS_GRPC_ADDR and connects.
	onlineBase := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(onlineBase, "config"),
		CacheDir:    filepath.Join(onlineBase, "cache"),
		OfflineMode: false,
	}, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router.Start failed: %v", err)
	}
	defer router.Stop()

	deadline := time.Now().Add(3 * time.Second)
	connected := false
	for time.Now().Before(deadline) {
		raw := router.Call(context.Background(), "daemon.status", nil)
		if strings.Contains(string(raw), `"connected":true`) && strings.Contains(string(raw), "unix://"+sockPath) {
			connected = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !connected {
		t.Fatalf("router did not connect via PEERPOLIS_GRPC_ADDR: %s", string(router.Call(context.Background(), "daemon.status", nil)))
	}
}

type emptyPeerPolisDaemon struct {
	pbv1.UnimplementedDaemonServiceServer
	wantHash string
}

func (m *emptyPeerPolisDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.5.0-empty-pp",
		UserId:            "user-empty-pp",
		NodePeerId:        "12D3KooWEmpty",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *emptyPeerPolisDaemon) ListGroups(context.Context, *pbv1.ListGroupsRequest) (*pbv1.ListGroupsResponse, error) {
	return &pbv1.ListGroupsResponse{}, nil
}

func (m *emptyPeerPolisDaemon) Search(context.Context, *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	return &pbv1.SearchResponse{}, nil
}

func (m *emptyPeerPolisDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *emptyPeerPolisDaemon) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:    req.GetInfoHash(),
		TorrentName: "Artist - Complete Discography [FLAC]",
		Files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "Artist - Discography/1995 - Album Name/cover.jpg", SizeBytes: 120000},
			{FileIndex: 1, Path: "Artist - Discography/2005 - Other Album/CD1/03. Track Name.flac", SizeBytes: 28000000},
			{FileIndex: 2, Path: "Artist - Discography/1995 - Album Name/CD1/03. Track Name.flac", SizeBytes: 34000000},
		},
	}, nil
}

func (m *emptyPeerPolisDaemon) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  req.GetInfoHash(),
		FileIndex: req.GetFileIndex(),
		FilePath:  "Artist - Discography/1995 - Album Name/CD1/03. Track Name.flac",
		SizeBytes: 34000000,
		MimeType:  "audio/flac",
		StreamUrl: "http://127.0.0.1:17420/stream/external/" + req.GetInfoHash() + "/2",
		SwarmStats: &pbv1.SwarmStats{
			Seeders:  27,
			Leechers: 3,
			Peers:    30,
		},
	}, nil
}

func TestRouterPlayFlowAutoFallbackJackettDownloadRedirectAndNestedDiscography(t *testing.T) {
	t.Parallel()

	const expectedHash = "9999999999999999999999999999999999999999"

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, &emptyPeerPolisDaemon{wantHash: expectedHash})
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	var jackettSrv *httptest.Server
	jackettSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.0/indexers/all/results/torznab/":
			q := r.URL.Query()
			w.Header().Set("Content-Type", "application/rss+xml")
			if q.Get("t") == "music" {
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Jackett</title></channel></rss>`))
				return
			}
			if q.Get("t") == "search" && strings.EqualFold(q.Get("q"), "Artist Album Name") {
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Jackett All</title>
    <item>
      <title>Artist - Complete Discography [FLAC]</title>
      <link>` + jackettSrv.URL + `/dl/123?jackett_apikey=test-key</link>
      <torznab:attr name="category" value="3040"/>
      <torznab:attr name="seeders" value="27"/>
      <torznab:attr name="peers" value="30"/>
      <torznab:attr name="size" value="2400000000"/>
    </item>
  </channel>
</rss>`))
				return
			}
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Jackett</title></channel></rss>`))
		case "/dl/123":
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+expectedHash+"&dn=Artist+Discography&tr=http%3A%2F%2Ftracker.local%2Fannounce")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer jackettSrv.Close()

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "warn",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(router.Call(context.Background(), "daemon.status", nil)), `"connected":true`) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Configure Jackett Torznab indexer via addons.torznab.add (same shape as AddonsView).
	rawAdd := router.Call(context.Background(), "addons.torznab.add", []byte(`{"name":"Local Jackett","base_url":"`+jackettSrv.URL+`/api/v2.0/indexers/all/results/torznab/","api_key":"test-key","categories":"3000,3040"}`))
	if !strings.Contains(string(rawAdd), `"ok":true`) {
		t.Fatalf("addons.torznab.add failed: %s", string(rawAdd))
	}

	// Default external_fallback_mode is "auto": Play invokes stream.resolve WITHOUT include_external.
	rawResolve := router.Call(context.Background(), "stream.resolve", []byte(`{"track":{"recording_mbid":"rec-nested-3","title":"Track Name","artist_name":"Artist","album_title":"Album Name","track_number":3,"disc_number":1}}`))
	var resEnv struct {
		OK   bool                    `json:"ok"`
		Data resolvers.ResolveResult `json:"data"`
	}
	if err := json.Unmarshal(rawResolve, &resEnv); err != nil || !resEnv.OK {
		t.Fatalf("stream.resolve failed: %s (err=%v)", string(rawResolve), err)
	}
	if !resEnv.Data.ExternalQueried || resEnv.Data.Best == nil || resEnv.Data.Best.Tier != resolvers.TierExternal || resEnv.Data.Best.InfoHash != expectedHash {
		t.Fatalf("expected auto Tier 4 Jackett candidate as Best, got: %s", string(rawResolve))
	}

	// Open the returned best candidate -> InspectExternalTorrent -> TrackMatcher selects index 2 -> OpenExternalPublicStream.
	openPayload, _ := json.Marshal(StreamOpenCandidateRequest{
		Candidate: *resEnv.Data.Best,
		Track: metadata.TrackMeta{
			RecordingMBID: "rec-nested-3",
			Title:         "Track Name",
			ArtistName:    "Artist",
			AlbumTitle:    "Album Name",
			TrackNumber:   3,
			DiscNumber:    1,
		},
	})
	rawOpen := router.Call(context.Background(), "stream.openCandidate", openPayload)
	var openEnv struct {
		OK   bool                          `json:"ok"`
		Data resolvers.OpenCandidateResult `json:"data"`
	}
	if err := json.Unmarshal(rawOpen, &openEnv); err != nil || !openEnv.OK {
		t.Fatalf("stream.openCandidate failed: %s (err=%v)", string(rawOpen), err)
	}
	if openEnv.Data.Candidate.StreamURL != "http://127.0.0.1:17420/stream/external/"+expectedHash+"/2" ||
		openEnv.Data.Candidate.FileIndex == nil || *openEnv.Data.Candidate.FileIndex != 2 {
		t.Fatalf("unexpected openCandidate result: %+v", openEnv.Data)
	}
}
