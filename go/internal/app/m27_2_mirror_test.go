package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m27_2MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer
	mu sync.Mutex

	streamBaseURL string
	libraryRoot   string
	localAbsPath  string
	hits          []*pbv1.SearchHit
	itemsByKey    map[string]*pbv1.LibraryItemInfo
	itemsByCID    map[string]*pbv1.LibraryItemInfo
	pinKindsByCID map[string]string
	pinCalls      int
	unpinCalls    int
	lastPinKind   string
	lastScopeType string
	lastScopeID   string
}

func (m *m27_2MockDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.31.0"}, nil
}

func (m *m27_2MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.31.0",
		UserId:            "user-m27-2",
		DeviceName:        "NAS-Daemon",
		HttpStreamBaseUrl: m.streamBaseURL,
	}, nil
}

func (m *m27_2MockDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *m27_2MockDaemon) Search(context.Context, *pbv1.SearchRequest) (*pbv1.SearchResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.SearchResponse{Hits: append([]*pbv1.SearchHit(nil), m.hits...)}, nil
}

func (m *m27_2MockDaemon) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetLibraryConfigResponse{
		LibraryDir:       m.libraryRoot,
		ActiveLibraryDir: m.libraryRoot,
		FreeBytes:        10 << 30,
		MarkerState:      "ok",
	}, nil
}

func (m *m27_2MockDaemon) GetLibraryStats(context.Context, *pbv1.GetLibraryStatsRequest) (*pbv1.GetLibraryStatsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetLibraryStatsResponse{
		LibraryDir: m.libraryRoot,
		Items:      uint64(len(m.itemsByCID)),
	}, nil
}

func (m *m27_2MockDaemon) PinLibraryItems(_ context.Context, req *pbv1.PinLibraryItemsRequest) (*pbv1.PinLibraryItemsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pinCalls++
	m.lastPinKind = req.GetPinKind()
	m.lastScopeType = req.GetScopeType()
	m.lastScopeID = req.GetScopeId()

	if len(req.GetKeys()) == 0 {
		return &pbv1.PinLibraryItemsResponse{}, nil
	}
	k := req.GetKeys()[0]
	lookupKey := hex.EncodeToString(k.GetPiecesRoot())
	if lookupKey == "" && k.GetInfoHash() != "" {
		lookupKey = strings.ToLower(k.GetInfoHash())
	}
	item := m.itemsByKey[lookupKey]
	if item == nil {
		item = m.itemsByCID[k.GetContentId()]
	}
	if item == nil {
		return &pbv1.PinLibraryItemsResponse{
			Results: []*pbv1.PinLibraryItem{{Ok: false, Error: "not found"}},
		}, nil
	}
	if m.pinKindsByCID == nil {
		m.pinKindsByCID = map[string]string{}
	}
	m.pinKindsByCID[item.GetContentId()] = req.GetPinKind()
	return &pbv1.PinLibraryItemsResponse{
		Results: []*pbv1.PinLibraryItem{{
			Ok:      true,
			PinId:   "dpin-" + item.GetItemId(),
			Item:    item,
			AbsPath: m.localAbsPath,
			Action:  "existing",
		}},
	}, nil
}

func (m *m27_2MockDaemon) UnpinLibraryItems(_ context.Context, _ *pbv1.UnpinLibraryItemsRequest) (*pbv1.UnpinLibraryItemsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unpinCalls++
	return &pbv1.UnpinLibraryItemsResponse{Removed: 1}, nil
}

func (m *m27_2MockDaemon) ResolveLibraryPath(_ context.Context, req *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	item := m.itemsByCID[req.GetKey().GetContentId()]
	if item == nil {
		return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
	}
	return &pbv1.ResolveLibraryPathResponse{
		Found:   true,
		AbsPath: m.localAbsPath,
		Item:    item,
	}, nil
}

func (m *m27_2MockDaemon) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var pins []*pbv1.LibraryPinInfo
	for cid, item := range m.itemsByCID {
		pk := m.pinKindsByCID[cid]
		if pk == "" {
			pk = "deliberate"
		}
		pins = append(pins, &pbv1.LibraryPinInfo{
			PinId:     "dpin-" + item.GetItemId(),
			ContentId: cid,
			PinKind:   pk,
			Item:      item,
		})
	}
	return &pbv1.ListLibraryPinsResponse{Pins: pins}, nil
}

func sha256ContentID(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

type mirrorRoundTripper struct {
	targetHost string
	handler    http.Handler
}

func (rt *mirrorRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func newM27_2Harness(t *testing.T, daemonAddr string, mock *m27_2MockDaemon, httpHandler http.Handler) (*Router, string, func()) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)

	base := t.TempDir()
	cfgDir := filepath.Join(base, "config")
	cacheDir := filepath.Join(base, "cache")
	dataDir := filepath.Join(base, "data")
	var emittedMu sync.Mutex
	var events []string

	r := NewRouter(Config{
		LogLevel:   "error",
		ConfigDir:  cfgDir,
		CacheDir:   cacheDir,
		DataDir:    dataDir,
		DaemonAddr: daemonAddr,
	}, func(eventType, _ string) {
		emittedMu.Lock()
		events = append(events, eventType)
		emittedMu.Unlock()
	})
	if strings.HasPrefix(daemonAddr, "192.0.2.") || strings.Contains(daemonAddr, "remote-daemon") {
		r.daemonDialer = func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", lis.Addr().String())
		}
	} else {
		// Rebind daemonAddr to actual loopback listener port.
		r.cfg.DaemonAddr = lis.Addr().String()
	}

	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	if httpHandler != nil && r.mirrorMgr != nil {
		r.mirrorMgr.WithHTTPClient(&http.Client{
			Transport: &mirrorRoundTripper{handler: httpHandler},
		})
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.Capabilities().Probed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !r.daemonClient.IsConnected() || !r.daemonClient.Capabilities().Probed {
		t.Fatal("daemon client did not connect and probe capabilities")
	}

	return r, base, func() { r.Stop() }
}

func m27_2CallOK(t *testing.T, r *Router, method string, payload any) map[string]any {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := r.Call(context.Background(), method, raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("%s decode: %v (%s)", method, err, string(envBytes))
	}
	if !env.OK {
		t.Fatalf("%s failed (%s): %s", method, env.Code, env.Error)
	}
	return env.Data
}

func m27_2CallErr(t *testing.T, r *Router, method string, payload any) (string, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := r.Call(context.Background(), method, raw)
	var env struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("%s decode: %v (%s)", method, err, string(envBytes))
	}
	if env.OK {
		t.Fatalf("%s unexpectedly succeeded: %s", method, string(envBytes))
	}
	return env.Code, env.Error
}

// TestM27_2ColocatedDaemonInvariantZeroMirrorFiles verifies that when LocalDaemon() == true,
// MirrorDir is never created on startup or offline.pin, zero mirror files are created,
// and provenance is "daemon_library".
func TestM27_2ColocatedDaemonInvariantZeroMirrorFiles(t *testing.T) {
	payload := []byte("colocated-flac-audio-bytes")
	cid := sha256ContentID(payload)
	piecesHex := strings.Repeat("a", 64)
	libDir := t.TempDir()
	canonical := filepath.Join(libDir, "Daft Punk", "Discovery", "01 - One More Time.flac")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, payload, 0o640); err != nil {
		t.Fatal(err)
	}

	mock := &m27_2MockDaemon{
		streamBaseURL: "http://127.0.0.1:17420",
		libraryRoot:   libDir,
		localAbsPath:  canonical,
		hits: []*pbv1.SearchHit{{
			GroupId:         "grp-1",
			InfoHashV2Hex:   strings.Repeat("b", 64),
			PiecesRootHex:   piecesHex,
			FileName:        "01 - One More Time.flac",
			SizeBytes:       uint64(len(payload)),
			SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			StreamUrl:       "http://127.0.0.1:17420/stream/grp-1/" + piecesHex,
			Tags:            map[string]string{"artist": "Daft Punk", "album": "Discovery", "title": "One More Time"},
		}},
		itemsByKey: map[string]*pbv1.LibraryItemInfo{
			piecesHex: {
				ItemId: "itm-local", ContentId: cid,
				RelPath:   "Daft Punk/Discovery/01 - One More Time.flac",
				SizeBytes: uint64(len(payload)), State: "present",
				Artist: "Daft Punk", Album: "Discovery", Title: "One More Time", TrackNo: 1,
			},
		},
		itemsByCID: map[string]*pbv1.LibraryItemInfo{},
	}
	mock.itemsByCID[cid] = mock.itemsByKey[piecesHex]

	r, base, stop := newM27_2Harness(t, "127.0.0.1:0", mock, nil)
	defer stop()

	mirrorDir := filepath.Join(base, "data", "library-mirror")
	if _, err := os.Stat(mirrorDir); !os.IsNotExist(err) {
		t.Fatalf("co-located startup must NEVER create MirrorDir %q (err=%v)", mirrorDir, err)
	}

	status := m27_2CallOK(t, r, "library.mirror.status", nil)
	if status["local_daemon"] != true || status["mirror_active"] != false {
		t.Fatalf("unexpected co-located mirror status: %+v", status)
	}

	libCfg := m27_2CallOK(t, r, "library.config", nil)
	if libCfg["local_daemon"] != true || libCfg["mirror"] == nil {
		t.Fatalf("library.config missing local_daemon/mirror: %+v", libCfg)
	}

	pinData := m27_2CallOK(t, r, "offline.pin", map[string]any{
		"scope_type": "track",
		"scope_id":   "rec-local-1",
		"track": map[string]any{
			"recording_mbid": "rec-local-1",
			"title":          "One More Time",
			"artist_name":    "Daft Punk",
			"album_title":    "Discovery",
		},
	})
	if n, _ := pinData["pinned_count"].(float64); int(n) != 1 {
		t.Fatalf("offline.pin failed: %+v", pinData)
	}

	if _, err := os.Stat(mirrorDir); !os.IsNotExist(err) {
		t.Fatalf("co-located offline.pin must NEVER create MirrorDir %q (err=%v)", mirrorDir, err)
	}

	offList := m27_2CallOK(t, r, "offline.list", nil)
	pins, _ := offList["pins"].([]any)
	if len(pins) != 1 {
		t.Fatalf("expected 1 pin, got %+v", offList)
	}
	p0, _ := pins[0].(map[string]any)
	if p0["storage_provenance"] != "daemon_library" || p0["file_present"] != true {
		t.Fatalf("unexpected co-located pin provenance/presence: %+v", p0)
	}
	// UI M75: offline.list must never serialize a filesystem path.
	if _, leaked := p0["local_path"]; leaked {
		t.Fatalf("offline.list leaked local_path: %+v", p0)
	}
	if _, leaked := p0["root_path"]; leaked {
		t.Fatalf("offline.list leaked root_path: %+v", p0)
	}
	if _, leaked := p0["rel_path"]; leaked {
		t.Fatalf("offline.list leaked rel_path: %+v", p0)
	}

	dlList := m27_2CallOK(t, r, "transfers.list", map[string]any{"tab": "completed"})
	rows, _ := dlList["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["storage_provenance"] != "daemon_library" {
		t.Fatalf("unexpected transfers.list provenance: %+v", rows)
	}

	avail := m27_2CallOK(t, r, "library.availability", nil)
	entries, _ := avail["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["storage_provenance"] != "daemon_library" {
		t.Fatalf("unexpected library.availability provenance: %+v", entries)
	}
}

// TestM27_2RemoteMirrorPinDedupeReconcileEvictVerifyAndOfflinePlayback tests the complete
// remote-daemon mirror lifecycle end-to-end.
func TestM27_2RemoteMirrorPinDedupeReconcileEvictVerifyAndOfflinePlayback(t *testing.T) {
	track1Bytes := []byte("remote-flac-track-1-audio-payload-verified")
	track1CID := sha256ContentID(track1Bytes)
	track1Pieces := strings.Repeat("1", 64)

	track2Bytes := []byte("remote-flac-track-2-auto-cache-playing")
	track2CID := sha256ContentID(track2Bytes)

	track3Bytes := []byte("remote-flac-track-3-auto-cache-evictable")
	track3CID := sha256ContentID(track3Bytes)

	const remoteOrigin = "http://remote-daemon.lan:17420"
	httpHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream/grp-rem/" + track1Pieces:
			_, _ = w.Write(track1Bytes)
		case "/stream/grp-rem/t2":
			_, _ = w.Write(track2Bytes)
		case "/stream/grp-rem/t3":
			_, _ = w.Write(track3Bytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	mock := &m27_2MockDaemon{
		streamBaseURL: remoteOrigin,
		libraryRoot:   "/srv/nas/peerpolis-library",
		localAbsPath:  "/srv/nas/peerpolis-library/Daft Punk/Discovery/01 - One More Time.flac",
		hits: []*pbv1.SearchHit{{
			GroupId:         "grp-rem",
			InfoHashV2Hex:   strings.Repeat("2", 64),
			PiecesRootHex:   track1Pieces,
			FileName:        "01 - One More Time.flac",
			SizeBytes:       uint64(len(track1Bytes)),
			SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			StreamUrl:       remoteOrigin + "/stream/grp-rem/" + track1Pieces,
			Tags:            map[string]string{"artist": "Daft Punk", "album": "Discovery", "title": "One More Time"},
		}},
		itemsByKey: map[string]*pbv1.LibraryItemInfo{
			track1Pieces: {
				ItemId: "rem-1", ContentId: track1CID,
				RelPath:   "Daft Punk/Discovery/01 - One More Time.flac",
				SizeBytes: uint64(len(track1Bytes)), State: "present",
				Artist: "Daft Punk", Album: "Discovery", Title: "One More Time", TrackNo: 1,
			},
		},
		itemsByCID: map[string]*pbv1.LibraryItemInfo{},
	}
	mock.itemsByCID[track1CID] = mock.itemsByKey[track1Pieces]

	r, base, stop := newM27_2Harness(t, "192.0.2.10:17421", mock, httpHandler)
	defer stop()

	// 1. Verify status reports active remote mirror, min_max_bytes, and trusted/untrusted URL checks.
	status := m27_2CallOK(t, r, "library.mirror.status", nil)
	if status["local_daemon"] != false || status["mirror_active"] != true {
		t.Fatalf("expected active remote mirror, got %+v", status)
	}
	if minB, _ := status["min_max_bytes"].(float64); uint64(minB) != config.MinMirrorMaxBytes {
		t.Fatalf("unexpected min_max_bytes: %v", status["min_max_bytes"])
	}
	if !r.isTrustedStreamURL(remoteOrigin + "/stream/grp-rem/" + track1Pieces) {
		t.Fatal("expected remote daemon StreamBaseURL to be trusted")
	}
	if r.isTrustedStreamURL("https://evil.example.com/track.flac") {
		t.Fatal("expected untrusted non-daemon URL to be rejected")
	}
	if _, _, err := r.mirrorMgr.Materialize(context.Background(), library.MirrorMaterializeRequest{
		ContentID: track1CID,
		RelPath:   "Daft Punk/Discovery/01 - One More Time.flac",
		StreamURL: "https://evil.example.com/track.flac",
		ScopeType: "track",
		TrackKey:  "tk-evil",
	}); err == nil {
		t.Fatal("expected Materialize to reject untrusted URL")
	}

	// 2. Pin track in album, playlist, and liked scopes -> cross-scope dedupe (1 physical file, 3 refs).
	spec := OfflinePinTrackInput{
		RecordingMBID: "rec-rem-1",
		Title:         "One More Time",
		ArtistName:    "Daft Punk",
		AlbumTitle:    "Discovery",
	}
	m27_2CallOK(t, r, "offline.pin", map[string]any{
		"scope_type": "album",
		"scope_id":   "alb-disc",
		"tracks":     []OfflinePinTrackInput{spec},
	})
	if mock.pinCalls != 1 || mock.lastPinKind != "deliberate" {
		t.Fatalf("expected remote PinLibraryItems called once with deliberate, got calls=%d kind=%q", mock.pinCalls, mock.lastPinKind)
	}

	mirrorDir := filepath.Join(base, "data", "library-mirror")
	expectedMirrorPath := filepath.Join(mirrorDir, "Daft Punk", "Discovery", "01 - One More Time.flac")
	if gotBytes, err := os.ReadFile(expectedMirrorPath); err != nil || string(gotBytes) != string(track1Bytes) {
		t.Fatalf("expected mirrored file at %q with valid bytes, err=%v", expectedMirrorPath, err)
	}
	// Legacy offline dir must NOT be used/created in remote mirror mode!
	if _, err := os.Stat(filepath.Join(base, "data", "offline")); !os.IsNotExist(err) {
		t.Fatalf("remote mirror pin must not create legacy OfflineDir")
	}

	// Second and third scopes share the same track -> dedupe hits!
	m27_2CallOK(t, r, "offline.pin", map[string]any{
		"scope_type": "playlist",
		"scope_id":   "pl-fav",
		"tracks":     []OfflinePinTrackInput{spec},
	})
	m27_2CallOK(t, r, "offline.pin", map[string]any{
		"scope_type": "liked",
		"tracks":     []OfflinePinTrackInput{spec},
	})

	itemsResp := m27_2CallOK(t, r, "library.mirror.items", nil)
	if tot, _ := itemsResp["total"].(float64); int(tot) != 1 {
		t.Fatalf("expected 1 deduplicated mirror item across 3 scopes, got %+v", itemsResp)
	}
	stAfterDedupe := m27_2CallOK(t, r, "library.mirror.status", nil)
	statsMap, _ := stAfterDedupe["stats"].(map[string]any)
	if hits, _ := statsMap["dedupe_hits"].(float64); int(hits) < 2 {
		t.Fatalf("expected dedupe_hits >= 2, got %+v", statsMap)
	}

	// 3. Check provenance across transfers.list, transfers.items, transfers.stats, offline.list, library.availability.
	dlList := m27_2CallOK(t, r, "transfers.list", map[string]any{"tab": "completed"})
	dlRows, _ := dlList["rows"].([]any)
	if len(dlRows) < 3 {
		t.Fatalf("expected 3 download rows, got %d", len(dlRows))
	}
	var firstRow map[string]any
	for _, raw := range dlRows {
		row := raw.(map[string]any)
		if row["storage_provenance"] != "mirror" {
			t.Fatalf("expected transfers.list row storage_provenance=mirror, got %+v", row)
		}
		if row["scope_type"] == "liked" {
			firstRow = row
		}
	}
	if firstRow == nil {
		t.Fatalf("expected liked download row in %+v", dlRows)
	}
	dlID, _ := firstRow["download_id"].(string)
	dlItems := m27_2CallOK(t, r, "transfers.items", map[string]any{"download_id": dlID})
	dlItemsList, _ := dlItems["items"].([]any)
	if len(dlItemsList) != 1 || dlItemsList[0].(map[string]any)["storage_provenance"] != "mirror" {
		t.Fatalf("expected transfers.items storage_provenance=mirror, got %+v", dlItems)
	}
	dlStats := m27_2CallOK(t, r, "transfers.stats", nil)
	if dlStorage, _ := dlStats["storage"].(map[string]any); dlStorage["mirror"] == nil {
		t.Fatalf("expected transfers.stats storage.mirror, got %+v", dlStats)
	}
	avail := m27_2CallOK(t, r, "library.availability", nil)
	availEntries, _ := avail["entries"].([]any)
	if len(availEntries) != 1 || availEntries[0].(map[string]any)["storage_provenance"] != "mirror" {
		t.Fatalf("expected library.availability provenance=mirror, got %+v", avail)
	}

	// 4. Test Unpin ref-counting: removing 1 scope keeps the file on disk.
	m27_2CallOK(t, r, "offline.unpin", map[string]any{"scope_type": "playlist", "scope_id": "pl-fav"})
	if _, err := os.Stat(expectedMirrorPath); err != nil {
		t.Fatalf("mirror file deleted while other scopes still pinned it: %v", err)
	}

	// 5. Test setConfig validation (containment, min max_bytes, valid change + reset).
	if code, _ := m27_2CallErr(t, r, "library.mirror.setConfig", map[string]any{"max_bytes": 1024}); code != "invalid_argument" {
		t.Fatalf("expected invalid_argument for max_bytes < 256 MiB, got %q", code)
	}
	if code, _ := m27_2CallErr(t, r, "library.mirror.setConfig", map[string]any{"dir": "relative/path"}); code != "dir_not_absolute" {
		t.Fatalf("expected dir_not_absolute, got %q", code)
	}
	if code, _ := m27_2CallErr(t, r, "library.mirror.setConfig", map[string]any{"dir": filepath.Join(base, "cache", "sub")}); code != "dir_inside_managed" {
		t.Fatalf("expected dir_inside_managed for CacheDir overlap, got %q", code)
	}
	if code, _ := m27_2CallErr(t, r, "library.mirror.setConfig", map[string]any{"dir": filepath.Join(base, "data", "offline", "sub")}); code != "dir_overlap_offline" {
		t.Fatalf("expected dir_overlap_offline for OfflineDir overlap, got %q", code)
	}
	customMirror := filepath.Join(base, "custom-mirror")
	setResp := m27_2CallOK(t, r, "library.mirror.setConfig", map[string]any{
		"dir":       customMirror,
		"max_bytes": uint64(512 << 20),
	})
	if setResp["dir"] != customMirror || setResp["dir_override"] != customMirror {
		t.Fatalf("unexpected setConfig response: %+v", setResp)
	}
	// Reset dir back to default so existing items under mirrorDir reconcile cleanly.
	resetResp := m27_2CallOK(t, r, "library.mirror.setConfig", map[string]any{"dir": ""})
	if resetResp["dir"] != mirrorDir || resetResp["dir_override"] != "" {
		t.Fatalf("unexpected reset setConfig response: %+v", resetResp)
	}

	// 6. Materialize two auto_cache tracks while remote daemon is connected (before offline checks).
	itPlaying, _, err := r.mirrorMgr.Materialize(context.Background(), library.MirrorMaterializeRequest{
		ContentID: track2CID,
		RelPath:   "Daft Punk/Discovery/02 - Aerodynamic.flac",
		StreamURL: remoteOrigin + "/stream/grp-rem/t2",
		PinKind:   library.PinKindAutoCache,
		ScopeType: "album",
		ScopeID:   "alb-disc",
		TrackKey:  "rec-rem-2",
		Artist:    "Daft Punk",
		Album:     "Discovery",
		Title:     "Aerodynamic",
	})
	if err != nil {
		t.Fatalf("materialize track2: %v", err)
	}
	itIdle, _, err := r.mirrorMgr.Materialize(context.Background(), library.MirrorMaterializeRequest{
		ContentID: track3CID,
		RelPath:   "Daft Punk/Discovery/03 - Digital Love.flac",
		StreamURL: remoteOrigin + "/stream/grp-rem/t3",
		PinKind:   library.PinKindAutoCache,
		ScopeType: "album",
		ScopeID:   "alb-disc",
		TrackKey:  "rec-rem-3",
		Artist:    "Daft Punk",
		Album:     "Discovery",
		Title:     "Digital Love",
	})
	if err != nil {
		t.Fatalf("materialize track3: %v", err)
	}

	// 7. Test transfers.verify offline (disconnect daemon & force offline mode;
	// verify reads local mirror file directly without daemon).
	m27_2CallOK(t, r, "offline.setMode", map[string]any{"offline_mode_forced": true})
	_ = r.daemonClient.Close()

	verOK := m27_2CallOK(t, r, "transfers.verify", map[string]any{"download_id": dlID})
	if verOK["verification_state"] != "verified" || verOK["daemon_checked"] != false {
		t.Fatalf("expected offline mirror verify=verified without daemon, got %+v", verOK)
	}

	// 8. Test offline playback (stream.resolve + stream.openCandidate while disconnected & offline_mode_forced=true).
	resResp := m27_2CallOK(t, r, "stream.resolve", map[string]any{
		"track": map[string]any{
			"recording_mbid": "rec-rem-1",
			"title":          "One More Time",
			"artist_name":    "Daft Punk",
			"album_title":    "Discovery",
		},
	})
	best, _ := resResp["best"].(map[string]any)
	streamURL, _ := best["stream_url"].(string)
	if best == nil || !strings.HasPrefix(streamURL, "file://") || !strings.Contains(streamURL, "One%20More%20Time.flac") {
		t.Fatalf("expected offline stream.resolve to return mirrored file:// candidate, got %+v", resResp)
	}

	// 9. Test offline reconcile (move file inside mirrorDir -> reattached; add orphan -> reported).
	movedLocal := filepath.Join(mirrorDir, "Daft Punk", "Discovery", "01 - Moved.flac")
	if err := os.Rename(expectedMirrorPath, movedLocal); err != nil {
		t.Fatal(err)
	}
	orphanPath := filepath.Join(mirrorDir, "Orphan", "stray.flac")
	if err := os.MkdirAll(filepath.Dir(orphanPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}

	recOffline := m27_2CallOK(t, r, "library.mirror.reconcile", map[string]any{"dry_run": false, "verify_hashes": true})
	if reatt, _ := recOffline["reattached"].(float64); int(reatt) != 1 {
		t.Fatalf("expected reattached=1, got %+v", recOffline)
	}
	if orph, _ := recOffline["orphans"].(float64); int(orph) != 1 {
		t.Fatalf("expected orphans=1, got %+v", recOffline)
	}
	_ = os.Remove(orphanPath)

	// Re-verify moved file -> verified again.
	verAfterMove := m27_2CallOK(t, r, "transfers.verify", map[string]any{"download_id": dlID})
	if verAfterMove["verification_state"] != "verified" {
		t.Fatalf("expected verified after reattach, got %+v", verAfterMove)
	}

	// 10. Test eviction protecting deliberate & playing auto_cache items, while evicting idle auto_cache.

	// Open track2 via stream.openCandidate so it becomes actively playing + touched.
	m27_2CallOK(t, r, "stream.openCandidate", map[string]any{
		"candidate": map[string]any{
			"candidate_id": "offline:play-2",
			"tier":         resolvers.TierLocal,
			"stream_url":   "file://" + filepath.ToSlash(itPlaying.LocalPath),
		},
		"track": map[string]any{
			"title":       "Aerodynamic",
			"artist_name": "Daft Punk",
		},
	})

	evictRes := m27_2CallOK(t, r, "library.mirror.evict", map[string]any{"evict_all_cache": true})
	if ev, _ := evictRes["evicted_items"].(float64); int(ev) != 1 {
		t.Fatalf("expected 1 idle cache item evicted, got %+v", evictRes)
	}
	if sk, _ := evictRes["skipped_playing"].(float64); int(sk) != 1 {
		t.Fatalf("expected skipped_playing=1, got %+v", evictRes)
	}
	if pr, _ := evictRes["protected_deliberate"].(float64); int(pr) != 1 {
		t.Fatalf("expected protected_deliberate=1, got %+v", evictRes)
	}
	if _, err := os.Stat(itIdle.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("expected idle auto_cache file evicted")
	}
	if _, err := os.Stat(itPlaying.LocalPath); err != nil {
		t.Fatalf("expected actively playing auto_cache file protected: %v", err)
	}
	if _, err := os.Stat(movedLocal); err != nil {
		t.Fatalf("expected deliberate file protected: %v", err)
	}

	// 10. Test transfers.verify detects missing mirror file offline and marks pin/mirror missing.
	if err := os.Remove(movedLocal); err != nil {
		t.Fatal(err)
	}
	verMissing := m27_2CallOK(t, r, "transfers.verify", map[string]any{"download_id": dlID})
	if verMissing["verification_state"] != "missing" {
		t.Fatalf("expected verification_state=missing after deleting mirror file, got %+v", verMissing)
	}
	offAfterDelete := m27_2CallOK(t, r, "offline.list", nil)
	missProj, _ := offAfterDelete["missing_pinned"].(map[string]any)
	if cnt, _ := missProj["count"].(float64); int(cnt) < 1 {
		t.Fatalf("expected missing_pinned count >= 1 after mirror file deletion, got %+v", offAfterDelete)
	}
	_ = metadata.TrackMeta{}
}

// TestM27_2OnlineMirrorReconcileRenameAndAlbumCache verifies online daemon rel_path
// rename sync, corrupt file verification, and remote-daemon album auto_cache mirror materialization.
func TestM27_2OnlineMirrorReconcileRenameAndAlbumCache(t *testing.T) {
	track1Bytes := []byte("online-reconcile-track-1-bytes")
	track1CID := sha256ContentID(track1Bytes)
	track1Pieces := strings.Repeat("3", 64)

	track2Bytes := []byte("album-auto-cache-remote-mirror-bytes")
	track2CID := sha256ContentID(track2Bytes)
	track2Pieces := strings.Repeat("4", 64)

	const remoteOrigin = "http://remote-daemon.lan:17420"
	httpHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream/grp-on/" + track1Pieces:
			_, _ = w.Write(track1Bytes)
		case "/stream/grp-on/" + track2Pieces:
			_, _ = w.Write(track2Bytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	mock := &m27_2MockDaemon{
		streamBaseURL: remoteOrigin,
		libraryRoot:   "/srv/nas/library",
		localAbsPath:  "", // remote daemon path is non-local; client must not require abs_path
		hits: []*pbv1.SearchHit{{
			GroupId:         "grp-on",
			InfoHashV2Hex:   strings.Repeat("5", 64),
			PiecesRootHex:   track1Pieces,
			FileName:        "01 - Original.flac",
			SizeBytes:       uint64(len(track1Bytes)),
			SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
			StreamUrl:       remoteOrigin + "/stream/grp-on/" + track1Pieces,
			Tags:            map[string]string{"artist": "Artist", "album": "Album", "title": "Original"},
		}},
		itemsByKey: map[string]*pbv1.LibraryItemInfo{
			track1Pieces: {
				ItemId: "on-1", ContentId: track1CID,
				RelPath: "Artist/Album/01 - Original.flac", SizeBytes: uint64(len(track1Bytes)),
				State: "present", Artist: "Artist", Album: "Album", Title: "Original", TrackNo: 1,
			},
			track2Pieces: {
				ItemId: "on-2", ContentId: track2CID,
				RelPath: "Artist/Album/02 - AutoCached.flac", SizeBytes: uint64(len(track2Bytes)),
				State: "present", Artist: "Artist", Album: "Album", Title: "AutoCached", TrackNo: 2,
			},
		},
		itemsByCID: map[string]*pbv1.LibraryItemInfo{},
	}
	mock.itemsByCID[track1CID] = mock.itemsByKey[track1Pieces]
	mock.itemsByCID[track2CID] = mock.itemsByKey[track2Pieces]

	r, base, stop := newM27_2Harness(t, "192.0.2.10:17421", mock, httpHandler)
	defer stop()

	// Pin track 1 deliberately (verifies PinOfflineTrack works even when remote abs_path is empty).
	m27_2CallOK(t, r, "offline.pin", map[string]any{
		"scope_type": "track",
		"track": map[string]any{
			"recording_mbid": "rec-on-1",
			"title":          "Original",
			"artist_name":    "Artist",
			"album_title":    "Album",
		},
	})

	mirrorDir := filepath.Join(base, "data", "library-mirror")
	origPath := filepath.Join(mirrorDir, "Artist", "Album", "01 - Original.flac")
	if _, err := os.Stat(origPath); err != nil {
		t.Fatalf("expected original mirror path %q: %v", origPath, err)
	}

	// Update daemon item rel_path and mark track2 absent on daemon -> online reconcile renames track 1.
	mock.mu.Lock()
	mock.itemsByCID[track1CID].RelPath = "Artist/Album [Deluxe]/01 - Renamed.flac"
	mock.mu.Unlock()

	recOnline := m27_2CallOK(t, r, "library.mirror.reconcile", map[string]any{"dry_run": false, "verify_hashes": true})
	if ren, _ := recOnline["renamed_from_daemon"].(float64); int(ren) != 1 || recOnline["daemon_checked"] != true {
		t.Fatalf("expected renamed_from_daemon=1 and daemon_checked=true, got %+v", recOnline)
	}
	renamedPath := filepath.Join(mirrorDir, "Artist", "Album [Deluxe]", "01 - Renamed.flac")
	if _, err := os.Stat(renamedPath); err != nil {
		t.Fatalf("expected renamed mirror path %q: %v", renamedPath, err)
	}

	// Materialize an auto_cache track via album_cache_source helper -> stored in mirror + offline_pins as auto_cache.
	autoSpec := library.OfflineTrackSpec{
		TrackKey:      "rec-on-2",
		RecordingMBID: "rec-on-2",
		Title:         "AutoCached",
		ArtistName:    "Artist",
		AlbumTitle:    "Album",
	}
	autoSrc := library.OfflineResolvedSource{
		Tier:       resolvers.TierPrivateGroup,
		GroupID:    "grp-on",
		PiecesRoot: track2Pieces,
		StreamURL:  remoteOrigin + "/stream/grp-on/" + track2Pieces,
		FileName:   "02 - AutoCached.flac",
		SizeBytes:  uint64(len(track2Bytes)),
	}
	mock.mu.Lock()
	mock.pinKindsByCID = map[string]string{track2CID: library.PinKindAutoCache}
	mock.mu.Unlock()
	autoItem, err := r.materializeAlbumCacheMirrorTrack(context.Background(), autoSpec, autoSrc, &library.OfflineLibraryItem{
		PinID: "dpin-on-2", ContentID: track2CID, RelPath: "Artist/Album/02 - AutoCached.flac",
		SizeBytes: int64(len(track2Bytes)), State: "present", Artist: "Artist", Album: "Album", Title: "AutoCached", TrackNo: 2,
		RemoteDaemon: true,
	}, library.OfflineScopeAlbum, "alb-on")
	if err != nil {
		t.Fatalf("materializeAlbumCacheMirrorTrack: %v", err)
	}
	if _, err := os.Stat(autoItem.AbsPath); err != nil {
		t.Fatalf("expected auto_cache file in mirror: %v", err)
	}

	avail := m27_2CallOK(t, r, "library.availability", nil)
	entries, _ := avail["entries"].([]any)
	foundCached := false
	for _, raw := range entries {
		e, _ := raw.(map[string]any)
		if e["track_key"] == "rec-on-2" {
			foundCached = true
			if e["state"] != "cached" || e["storage_provenance"] != "mirror" {
				t.Fatalf("unexpected auto_cache availability entry: %+v", e)
			}
		}
	}
	if !foundCached {
		t.Fatalf("auto_cache track missing from library.availability: %+v", entries)
	}

	// Corrupt track 1 on disk -> transfers.verify reports corrupt even while offline!
	_ = r.daemonClient.Close()
	dlList := m27_2CallOK(t, r, "transfers.list", map[string]any{"tab": "completed"})
	var dlID string
	for _, rawRow := range dlList["rows"].([]any) {
		rowMap, _ := rawRow.(map[string]any)
		id, _ := rowMap["download_id"].(string)
		if rowMap["legacy"] != true && !strings.HasPrefix(id, "legacy:") {
			dlID = id
			break
		}
	}
	if dlID == "" {
		t.Fatalf("missing session download row in %+v", dlList["rows"])
	}

	badBytes := append([]byte(nil), track1Bytes...)
	badBytes[0] ^= 0xff
	if err := os.WriteFile(renamedPath, badBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	verCorrupt := m27_2CallOK(t, r, "transfers.verify", map[string]any{"download_id": dlID})
	if verCorrupt["verification_state"] != "missing" {
		t.Fatalf("expected aggregate verification_state=missing on corrupt mirror file, got %+v", verCorrupt)
	}
	missList, _ := verCorrupt["missing"].([]any)
	if len(missList) == 0 || missList[0].(map[string]any)["reason"] != "mirror_corrupt" {
		t.Fatalf("expected missing reason=mirror_corrupt, got %+v", verCorrupt)
	}
	itemsAfterCorrupt := m27_2CallOK(t, r, "transfers.items", map[string]any{"download_id": dlID})
	item0 := itemsAfterCorrupt["items"].([]any)[0].(map[string]any)
	if item0["verification_state"] != "unreadable" {
		t.Fatalf("expected item verification_state=unreadable for corrupt mirror file, got %+v", item0)
	}
	if item0["library_state"] != "missing" {
		t.Fatalf("expected item library_state=missing after corrupt verify, got %+v", item0)
	}
}
