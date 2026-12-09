package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m54FakeCoreServer struct {
	*m38FakeCoreServer
	httpBaseURL string
	files       []*pbv1.ExternalTorrentFile

	mu       sync.Mutex
	openReqs []*pbv1.OpenExternalPublicStreamRequest
}

func (s *m54FakeCoreServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.42.0",
		UserId:            "node-m54",
		HttpStreamBaseUrl: s.httpBaseURL,
	}, nil
}

func (s *m54FakeCoreServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.42.0"}, nil
}

func (s *m54FakeCoreServer) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "Aurora Band - Complete Discography",
		Files:          s.files,
		TotalFileCount: uint32(len(s.files)),
		AudioFileCount: uint32(len(s.files)),
	}, nil
}

func (s *m54FakeCoreServer) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	s.mu.Lock()
	s.openReqs = append(s.openReqs, req)
	s.mu.Unlock()
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  req.GetInfoHash(),
		FileIndex: req.GetFileIndex(),
		StreamUrl: fmt.Sprintf("%s/audio/%d.flac", s.httpBaseURL, req.GetFileIndex()),
		SizeBytes: 64,
		MimeType:  "audio/flac",
	}, nil
}

type m54ExtLoader struct {
	res []resolvers.ExternalResolver
}

func (l *m54ExtLoader) LoadExternalResolvers(context.Context) ([]resolvers.ExternalResolver, error) {
	return l.res, nil
}

type m54ExtResolver struct {
	hash string
}

func (e *m54ExtResolver) ID() string    { return "ext-m54" }
func (e *m54ExtResolver) Kind() string  { return resolvers.ProviderKindTorznab }
func (e *m54ExtResolver) Name() string  { return "Discog Tracker" }
func (e *m54ExtResolver) Priority() int { return 10 }
func (e *m54ExtResolver) Resolve(context.Context, metadata.TrackMeta, resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return []resolvers.StreamCandidate{{
		CandidateID:  "m54-cand-1",
		Tier:         resolvers.TierExternal,
		ProviderID:   e.ID(),
		ProviderKind: e.Kind(),
		ProviderName: e.Name(),
		Delivery:     resolvers.DeliverySwarm,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     e.hash,
		ReleaseTitle: "Aurora Band - Complete Discography",
		Seeders:      15,
	}}, nil
}

func TestM54DiscographyCurrentAlbumOnlyVsFullDiscography(t *testing.T) {
	tmp := t.TempDir()
	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fLaC\x00\x00\x00\x22TESTFLACPAYLOADBYTES0123456789ABCDEF"))
	}))
	defer audioSrv.Close()

	mbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/ws/2/artist/art-m54"):
			_, _ = w.Write([]byte(`{
				"id":"art-m54",
				"name":"Aurora Band",
				"release-groups":[
					{"id":"alb-debut","title":"Debut Album","primary-type":"Album","first-release-date":"2001-03-10"},
					{"id":"alb-second","title":"Second Dawn","primary-type":"Album","first-release-date":"2004-08-20"}
				]
			}`))
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/alb-debut"):
			_, _ = w.Write([]byte(`{
				"id":"alb-debut",
				"title":"Debut Album",
				"primary-type":"Album",
				"first-release-date":"2001-03-10",
				"artist-credit":[{"name":"Aurora Band","artist":{"id":"art-m54","name":"Aurora Band"}}],
				"releases":[{"id":"rel-debut","status":"Official","country":"US","date":"2001-03-10"}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/ws/2/release/rel-debut"):
			_, _ = w.Write([]byte(`{
				"id":"rel-debut",
				"title":"Debut Album",
				"date":"2001-03-10",
				"artist-credit":[{"name":"Aurora Band","artist":{"id":"art-m54","name":"Aurora Band"}}],
				"release-group":{"id":"alb-debut","title":"Debut Album","primary-type":"Album"},
				"media":[{"position":1,"tracks":[
					{"position":1,"number":"1","title":"Morning Sky","length":180000,"recording":{"id":"rec-d1","title":"Morning Sky","length":180000}},
					{"position":2,"number":"2","title":"River Flow","length":190000,"recording":{"id":"rec-d2","title":"River Flow","length":190000}}
				]}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/alb-second"):
			_, _ = w.Write([]byte(`{
				"id":"alb-second",
				"title":"Second Dawn",
				"primary-type":"Album",
				"first-release-date":"2004-08-20",
				"artist-credit":[{"name":"Aurora Band","artist":{"id":"art-m54","name":"Aurora Band"}}],
				"releases":[{"id":"rel-second","status":"Official","country":"US","date":"2004-08-20"}]
			}`))
		case strings.HasPrefix(r.URL.Path, "/ws/2/release/rel-second"):
			_, _ = w.Write([]byte(`{
				"id":"rel-second",
				"title":"Second Dawn",
				"date":"2004-08-20",
				"artist-credit":[{"name":"Aurora Band","artist":{"id":"art-m54","name":"Aurora Band"}}],
				"release-group":{"id":"alb-second","title":"Second Dawn","primary-type":"Album"},
				"media":[{"position":1,"tracks":[
					{"position":1,"number":"1","title":"Golden Hour","length":200000,"recording":{"id":"rec-s1","title":"Golden Hour","length":200000}},
					{"position":2,"number":"2","title":"Nightfall","length":210000,"recording":{"id":"rec-s2","title":"Nightfall","length":210000}}
				]}]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mbSrv.Close()

	discHash := strings.Repeat("b", 40)
	coreSrv := &m54FakeCoreServer{
		m38FakeCoreServer: newM38FakeCoreServer(tmp),
		httpBaseURL:       audioSrv.URL,
		files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 1, Path: "Aurora Band - Discography/2001 - Debut Album/01 - Morning Sky.flac", SizeBytes: 64},
			{FileIndex: 2, Path: "Aurora Band - Discography/2001 - Debut Album/02 - River Flow.flac", SizeBytes: 64},
			{FileIndex: 3, Path: "Aurora Band - Discography/2004 - Second Dawn/01 - Golden Hour.flac", SizeBytes: 64},
			{FileIndex: 4, Path: "Aurora Band - Discography/2004 - Second Dawn/02 - Nightfall.flac", SizeBytes: 64},
		},
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, coreSrv)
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
		t.Fatalf("router.Start: %v", err)
	}
	defer func() {
		r.Stop()
		gSrv.Stop()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	r.daemonConnectedFn = func() bool { return true }
	r.resolver.SetExternalProviderLoader(&m54ExtLoader{res: []resolvers.ExternalResolver{
		&m54ExtResolver{hash: discHash},
	}})
	r.aggregator = metadata.NewAggregator(metadata.AggregatorOptions{
		Version:    "test",
		Endpoints:  metadata.Endpoints{MusicBrainz: mbSrv.URL + "/ws/2"},
		Settings:   config.DefaultSettings().Metadata,
		Cache:      library.NewMetadataCache(r.db),
		HTTPClient: metadata.NewRateLimitedHTTPClient("test", mbSrv.Client()),
	})

	debutTracks := []map[string]any{
		{"recording_mbid": "rec-d1", "title": "Morning Sky", "artist_name": "Aurora Band", "artist_mbid": "art-m54", "album_title": "Debut Album", "track_number": 1, "disc_number": 1},
		{"recording_mbid": "rec-d2", "title": "River Flow", "artist_name": "Aurora Band", "artist_mbid": "art-m54", "album_title": "Debut Album", "track_number": 2, "disc_number": 1},
	}

	albRes := callM38(t, r, "album.sources.resolve", map[string]any{
		"album_mbid":       "alb-debut",
		"artist_mbid":      "art-m54",
		"artist_name":      "Aurora Band",
		"album_title":      "Debut Album",
		"tracks":           debutTracks,
		"include_external": true,
	})
	srcs, _ := albRes["sources"].([]any)
	if len(srcs) == 0 {
		t.Fatalf("expected album sources, got %+v", albRes)
	}
	firstSrc := srcs[0].(map[string]any)
	if firstSrc["is_discography"] != true || firstSrc["audio_file_count"] != float64(4) {
		t.Fatalf("expected is_discography=true audio_file_count=4, got %+v", firstSrc)
	}
	srcID := firstSrc["source_id"].(string)
	sessID := albRes["session_id"].(string)

	// Case 1: default download_scope="current_album" -> opens strictly [1, 2] allowlist.
	pinCurrent := callM38(t, r, "offline.pin", map[string]any{
		"scope_type":        "album",
		"scope_id":          "alb-debut",
		"source_session_id": sessID,
		"album_source_id":   srcID,
		"download_scope":    "current_album",
		"tracks":            debutTracks,
	})
	if pinCurrent["discography_batch_id"] != nil && pinCurrent["discography_batch_id"] != "" {
		t.Fatalf("current_album must not create full discography batch, got %+v", pinCurrent)
	}
	coreSrv.mu.Lock()
	if len(coreSrv.openReqs) != 2 {
		t.Fatalf("expected 2 OpenExternalPublicStream calls for Debut Album, got %d", len(coreSrv.openReqs))
	}
	for _, req := range coreSrv.openReqs {
		if req.GetFileIndex() != 1 && req.GetFileIndex() != 2 {
			t.Fatalf("current_album opened sibling discography file %d", req.GetFileIndex())
		}
		if len(req.GetAllowedFileIndices()) != 2 || req.GetAllowedFileIndices()[0] != 1 || req.GetAllowedFileIndices()[1] != 2 {
			t.Fatalf("unexpected allowlist %v on file %d", req.GetAllowedFileIndices(), req.GetFileIndex())
		}
	}
	coreSrv.openReqs = nil
	coreSrv.mu.Unlock()

	// Case 2: download_scope="full_discography" -> discovers Second Dawn via MusicBrainz,
	// populates TrackSourceCache for Second Dawn, and downloads Second Dawn with allowlist [3, 4].
	pinFull := callM38(t, r, "offline.pin", map[string]any{
		"scope_type":        "album",
		"scope_id":          "alb-debut",
		"source_session_id": sessID,
		"album_source_id":   srcID,
		"download_scope":    "full_discography",
		"tracks":            debutTracks,
	})
	batchID, _ := pinFull["discography_batch_id"].(string)
	if batchID == "" || pinFull["discography_mapped_albums"] != float64(2) || pinFull["discography_mapped_tracks"] != float64(4) {
		t.Fatalf("unexpected full_discography offline.pin response: %+v", pinFull)
	}

	r.WaitDiscographyTasks()

	// TrackSourceCache should now resolve Second Dawn track directly.
	cachedHits, err := r.trackSourceCache.LookupTrack(context.Background(), "rec-s2", "Aurora Band", "Nightfall")
	if err != nil || len(cachedHits) != 1 || cachedHits[0].FileIndex != 4 {
		t.Fatalf("expected TrackSourceCache hit for sibling track rec-s2 file_index=4, err=%v hits=%+v", err, cachedHits)
	}

	// Sibling album (Second Dawn) should have opened strictly indices 3 and 4 with [3, 4] allowlist.
	coreSrv.mu.Lock()
	if len(coreSrv.openReqs) != 2 {
		t.Fatalf("expected 2 OpenExternalPublicStream calls for sibling Second Dawn, got %d", len(coreSrv.openReqs))
	}
	for _, req := range coreSrv.openReqs {
		if req.GetFileIndex() != 3 && req.GetFileIndex() != 4 {
			t.Fatalf("sibling album opened unexpected file %d", req.GetFileIndex())
		}
		if len(req.GetAllowedFileIndices()) != 2 || req.GetAllowedFileIndices()[0] != 3 || req.GetAllowedFileIndices()[1] != 4 {
			t.Fatalf("unexpected sibling allowlist %v", req.GetAllowedFileIndices())
		}
	}
	coreSrv.mu.Unlock()

	// Verify discography.status returns completed batch + both album links.
	stResp := callM38(t, r, "discography.status", map[string]any{"batch_id": batchID})
	batchObj, _ := stResp["batch"].(map[string]any)
	linksArr, _ := stResp["links"].([]any)
	if batchObj == nil || batchObj["status"] != "completed" || len(linksArr) != 2 {
		t.Fatalf("unexpected discography.status response: %+v", stResp)
	}
}
