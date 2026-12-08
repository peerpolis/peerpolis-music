package app

import (
	"context"
	"encoding/json"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type m37MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu         sync.Mutex
	version    string
	cfg        *pbv1.GetLibraryConfigResponse
	cfgErr     error
	setResp    *pbv1.SetLibraryConfigResponse
	setErr     error
	setCalls   int
	lastSetReq *pbv1.SetLibraryConfigRequest
	diagResp   *pbv1.GetDiagnosticsResponse
}

func (m *m37MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	m.mu.Lock()
	ver := m.version
	m.mu.Unlock()
	if ver == "" {
		ver = "0.32.0"
	}
	return &pbv1.GetNodeStatusResponse{
		Version:           ver,
		UserId:            "user-m37",
		NodePeerId:        "12D3KooWM37AppNode",
		DeviceName:        "m37-box",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *m37MockDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *m37MockDaemon) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfgErr != nil {
		return nil, m.cfgErr
	}
	if m.cfg != nil {
		return proto.Clone(m.cfg).(*pbv1.GetLibraryConfigResponse), nil
	}
	return &pbv1.GetLibraryConfigResponse{
		LibraryDir:       "/tmp/m37-lib",
		ActiveLibraryDir: "/tmp/m37-lib",
		FreeBytes:        50 << 30,
		MarkerState:      "ok",
	}, nil
}

func (m *m37MockDaemon) GetLibraryStats(context.Context, *pbv1.GetLibraryStatsRequest) (*pbv1.GetLibraryStatsResponse, error) {
	return &pbv1.GetLibraryStatsResponse{
		LibraryDir: "/tmp/m37-lib",
		Items:      12,
		Bytes:      1024,
	}, nil
}

func (m *m37MockDaemon) SetLibraryConfig(_ context.Context, req *pbv1.SetLibraryConfigRequest) (*pbv1.SetLibraryConfigResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setCalls++
	m.lastSetReq = proto.Clone(req).(*pbv1.SetLibraryConfigRequest)
	if m.setErr != nil {
		return nil, m.setErr
	}
	if m.setResp != nil {
		return proto.Clone(m.setResp).(*pbv1.SetLibraryConfigResponse), nil
	}
	baseCfg := &pbv1.GetLibraryConfigResponse{
		LibraryDir:               "/tmp/m37-lib",
		ActiveLibraryDir:         "/tmp/m37-lib",
		MarkerState:              "ok",
		AutoCacheBudgetAuthority: "library",
		PolicyRestartRequired:    false,
	}
	if m.cfg != nil {
		baseCfg = proto.Clone(m.cfg).(*pbv1.GetLibraryConfigResponse)
	}
	if req.GetLibraryDir() != "" {
		baseCfg.LibraryDir = req.GetLibraryDir()
		baseCfg.RestartRequired = baseCfg.LibraryDir != baseCfg.ActiveLibraryDir
	}
	if req.GetPolicy() != nil {
		p := proto.Clone(req.GetPolicy()).(*pbv1.LibraryPromotionPolicy)
		baseCfg.Policy = p
		baseCfg.AutoPromote = p.GetAutoPromote()
		baseCfg.AutoPromoteOrigins = append([]string(nil), p.GetAutoPromoteOrigins()...)
		baseCfg.AutoPromoteMaxFileBytes = p.GetAutoPromoteMaxFileBytes()
		baseCfg.AutoPromoteMaxAlbumBytes = p.GetAutoPromoteMaxAlbumBytes()
		baseCfg.AutoPromoteMaxTotalBytes = p.GetAutoPromoteMaxTotalBytes()
		baseCfg.AutoPromoteMinFreeBytes = p.GetAutoPromoteMinFreeBytes()
		baseCfg.AutoPromoteMinFreePercent = p.GetAutoPromoteMinFreePercent()
		baseCfg.AutoPromotePinKind = p.GetAutoPromotePinKind()
		baseCfg.AutoCacheMaxTotalBytes = p.GetAutoPromoteMaxTotalBytes()
		baseCfg.AutoCacheBudgetAuthority = "library"
	}
	m.cfg = baseCfg
	return &pbv1.SetLibraryConfigResponse{
		Config:    proto.Clone(baseCfg).(*pbv1.GetLibraryConfigResponse),
		Persisted: true,
		Warnings:  []string{},
	}, nil
}

func (m *m37MockDaemon) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.diagResp != nil {
		return proto.Clone(m.diagResp).(*pbv1.GetDiagnosticsResponse), nil
	}
	return &pbv1.GetDiagnosticsResponse{}, nil
}

func startM37Router(t *testing.T, mock *m37MockDaemon) (*Router, *daemon.Client) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)

	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:         lis.Addr().String(),
		InitialBackoff:   20 * time.Millisecond,
		DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			r := &Router{daemonClient: client}
			return r, client
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon client never connected/probed")
	return nil, nil
}

func decodeM37Envelope(t *testing.T, raw []byte) (bool, map[string]any, string, string) {
	t.Helper()
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v (raw=%s)", err, string(raw))
	}
	return env.OK, env.Data, env.Code, env.Error
}

func TestM37LibraryConfigPolicyCapabilitiesAndProjection(t *testing.T) {
	ctx := context.Background()

	// 1. Disconnected router: policy_supported=false, policy=nil, zero budget, no policy_message.
	disconnectedRouter := &Router{}
	ok, data, _, _ := decodeM37Envelope(t, disconnectedRouter.handleLibraryConfig(ctx))
	if !ok {
		t.Fatalf("disconnected library.config failed")
	}
	if data["connected"] != false || data["supported"] != false || data["policy_supported"] != false {
		t.Fatalf("unexpected disconnected flags: %+v", data)
	}
	if data["policy"] != nil {
		t.Fatalf("expected nil policy when disconnected, got %#v", data["policy"])
	}
	if _, hasMsg := data["policy_message"]; hasMsg {
		t.Fatalf("did not expect policy_message when !supported, got %v", data["policy_message"])
	}

	// 2. Daemon < 0.31.0 (0.30.0): supported=true, policy_supported=false, no fabricated policy, informative policy_message.
	oldMock := &m37MockDaemon{version: "0.30.0"}
	oldRouter, _ := startM37Router(t, oldMock)
	ok, data, _, _ = decodeM37Envelope(t, oldRouter.handleLibraryConfig(ctx))
	if !ok || data["supported"] != true || data["policy_supported"] != false {
		t.Fatalf("expected supported=true policy_supported=false on 0.30.0, got %+v", data)
	}
	if data["policy"] != nil || data["auto_cache_budget_authority"] != "" || data["policy_restart_required"] != false {
		t.Fatalf("unexpected policy fields on 0.30.0: %+v", data)
	}
	wantMsg := "Auto-promotion policy controls require peerpolisd 0.31.0 or newer (connected peerpolisd reports 0.30.0)."
	if data["policy_message"] != wantMsg {
		t.Fatalf("policy_message = %q, want %q", data["policy_message"], wantMsg)
	}

	// 3. Legacy sentinel 0.10.0-dev: policy_message omits version comparison claim.
	legacyMock := &m37MockDaemon{version: "0.10.0-dev"}
	legacyRouter, _ := startM37Router(t, legacyMock)
	ok, data, _, _ = decodeM37Envelope(t, legacyRouter.handleLibraryConfig(ctx))
	if !ok || data["policy_supported"] != false {
		t.Fatalf("expected policy_supported=false on legacy daemon, got %+v", data)
	}
	if data["policy_message"] != "Auto-promotion policy controls require peerpolisd 0.31.0 or newer." {
		t.Fatalf("unexpected legacy policy_message: %q", data["policy_message"])
	}

	// 4. Daemon 0.31.0+ with structured Policy and canonicalized origins.
	newMock := &m37MockDaemon{
		version: "0.31.0",
		cfg: &pbv1.GetLibraryConfigResponse{
			LibraryDir:       "/var/lib/pp",
			ActiveLibraryDir: "/var/lib/pp",
			FreeBytes:        100 << 30,
			MarkerState:      "ok",
			Policy: &pbv1.LibraryPromotionPolicy{
				AutoPromote:               true,
				AutoPromoteOrigins:        []string{" External ", "DEBRID", "debrid"},
				AutoPromoteMaxFileBytes:   256 << 20,
				AutoPromoteMaxAlbumBytes:  2 << 30,
				AutoPromoteMaxTotalBytes:  20 << 30,
				AutoPromoteMinFreeBytes:   5 << 30,
				AutoPromoteMinFreePercent: 15,
				AutoPromotePinKind:        "AUTO_CACHE",
			},
			AutoCacheMaxTotalBytes:   20 << 30,
			AutoCacheBudgetAuthority: "library",
			PolicyRestartRequired:    true,
		},
	}
	newRouter, _ := startM37Router(t, newMock)
	ok, data, _, _ = decodeM37Envelope(t, newRouter.handleLibraryConfig(ctx))
	if !ok || data["policy_supported"] != true {
		t.Fatalf("expected policy_supported=true on 0.31.0, got %+v", data)
	}
	if _, hasMsg := data["policy_message"]; hasMsg {
		t.Fatalf("did not expect policy_message when supported: %v", data["policy_message"])
	}
	pol, ok := data["policy"].(map[string]any)
	if !ok {
		t.Fatalf("expected policy object, got %#v", data["policy"])
	}
	if !reflect.DeepEqual(pol["auto_promote_origins"], []any{"debrid", "external"}) {
		t.Fatalf("auto_promote_origins = %#v, want [debrid external]", pol["auto_promote_origins"])
	}
	if pol["auto_promote_pin_kind"] != "auto_cache" {
		t.Fatalf("auto_promote_pin_kind = %v", pol["auto_promote_pin_kind"])
	}
	if data["auto_cache_budget_authority"] != "library" || data["policy_restart_required"] != true {
		t.Fatalf("budget authority / restart mismatch: %+v", data)
	}
	if uint64(data["auto_cache_max_total_bytes"].(float64)) != 20<<30 {
		t.Fatalf("auto_cache_max_total_bytes = %v", data["auto_cache_max_total_bytes"])
	}

	// 5. Daemon 0.31.0 with nil Policy falls back to scalar fields & empty origins become [].
	scalarMock := &m37MockDaemon{
		version: "0.31.2",
		cfg: &pbv1.GetLibraryConfigResponse{
			LibraryDir:                "/var/lib/pp",
			ActiveLibraryDir:          "/var/lib/pp",
			MarkerState:               "ok",
			AutoPromote:               false,
			AutoPromoteOrigins:        nil,
			AutoPromoteMaxFileBytes:   100 << 20,
			AutoPromoteMaxAlbumBytes:  500 << 20,
			AutoPromoteMaxTotalBytes:  4 << 30,
			AutoPromoteMinFreeBytes:   1 << 30,
			AutoPromoteMinFreePercent: 5,
			AutoPromotePinKind:        "auto_cache",
			AutoCacheBudgetAuthority:  "library",
		},
	}
	scalarRouter, _ := startM37Router(t, scalarMock)
	ok, data, _, _ = decodeM37Envelope(t, scalarRouter.handleLibraryConfig(ctx))
	if !ok || data["policy_supported"] != true {
		t.Fatalf("expected scalar fallback policy_supported=true, got %+v", data)
	}
	pol = data["policy"].(map[string]any)
	origins, ok := pol["auto_promote_origins"].([]any)
	if !ok || len(origins) != 0 {
		t.Fatalf("expected empty non-nil origins slice [], got %#v", pol["auto_promote_origins"])
	}
	// auto_cache_max_total_bytes falls back to auto_promote_max_total_bytes when 0.
	if uint64(data["auto_cache_max_total_bytes"].(float64)) != 4<<30 {
		t.Fatalf("fallback auto_cache_max_total_bytes = %v, want %d", data["auto_cache_max_total_bytes"], 4<<30)
	}
}

func TestM37LibrarySetConfigValidationAndModes(t *testing.T) {
	ctx := context.Background()
	mock := &m37MockDaemon{version: "0.32.0"}
	r, _ := startM37Router(t, mock)

	invalidCases := []struct {
		name string
		body string
	}{
		{"empty_object", `{}`},
		{"blank_dir_nil_policy", `{"library_dir":"   "}`},
		{"relative_dir", `{"library_dir":"relative/path"}`},
		{"unknown_origin", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid","torrent"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"empty_origins_when_enabled", `{"policy":{"auto_promote":true,"auto_promote_origins":[" "],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"invalid_pin_kind", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5,"auto_promote_pin_kind":"deliberate"}}`},
		{"zero_max_file", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":0,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"zero_max_album", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":0,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"zero_max_total", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":0,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"zero_min_free_bytes", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":0,"auto_promote_min_free_percent":5}}`},
		{"min_free_pct_zero", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":0}}`},
		{"min_free_pct_51", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":51}}`},
		{"file_gt_album", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":25,"auto_promote_max_album_bytes":20,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
		{"album_gt_total", `{"policy":{"auto_promote":true,"auto_promote_origins":["debrid"],"auto_promote_max_file_bytes":10,"auto_promote_max_album_bytes":35,"auto_promote_max_total_bytes":30,"auto_promote_min_free_bytes":40,"auto_promote_min_free_percent":5}}`},
	}

	for _, tc := range invalidCases {
		ok, _, code, msg := decodeM37Envelope(t, r.handleLibrarySetConfig(ctx, []byte(tc.body)))
		if ok || code != "invalid_argument" {
			t.Fatalf("%s: got ok=%v code=%q msg=%q, want invalid_argument", tc.name, ok, code, msg)
		}
	}
	mock.mu.Lock()
	callsAfterInvalid := mock.setCalls
	mock.mu.Unlock()
	if callsAfterInvalid != 0 {
		t.Fatalf("expected 0 RPC calls for invalid inputs, got %d", callsAfterInvalid)
	}

	// Valid policy-only with auto_promote=false and empty origins -> normalized to ["debrid", "external"] and default pin_kind="auto_cache".
	policyOnly := `{"policy":{"auto_promote":false,"auto_promote_origins":[],"auto_promote_max_file_bytes":100,"auto_promote_max_album_bytes":200,"auto_promote_max_total_bytes":1000,"auto_promote_min_free_bytes":500,"auto_promote_min_free_percent":10}}`
	ok, data, code, msg := decodeM37Envelope(t, r.handleLibrarySetConfig(ctx, []byte(policyOnly)))
	if !ok {
		t.Fatalf("policy-only update failed: %s: %s", code, msg)
	}
	if data["policy_supported"] != true || data["auto_cache_budget_authority"] != "library" {
		t.Fatalf("unexpected policy-only projection: %+v", data)
	}
	mock.mu.Lock()
	req := mock.lastSetReq
	mock.mu.Unlock()
	if req.GetLibraryDir() != "" || req.GetAcceptRelocation() {
		t.Fatalf("policy-only should not relocate: dir=%q accept=%v", req.GetLibraryDir(), req.GetAcceptRelocation())
	}
	if !reflect.DeepEqual(req.GetPolicy().GetAutoPromoteOrigins(), []string{"debrid", "external"}) {
		t.Fatalf("expected disabled empty origins to normalize to [debrid external], got %v", req.GetPolicy().GetAutoPromoteOrigins())
	}
	if req.GetPolicy().GetAutoPromotePinKind() != "auto_cache" {
		t.Fatalf("expected defaulted pin_kind=auto_cache, got %q", req.GetPolicy().GetAutoPromotePinKind())
	}

	// Valid dir-only update.
	ok, data, code, msg = decodeM37Envelope(t, r.handleLibrarySetConfig(ctx, []byte(`{"library_dir":"/var/music-next"}`)))
	if !ok {
		t.Fatalf("dir-only update failed: %s: %s", code, msg)
	}
	if data["library_dir"] != "/var/music-next" || data["restart_required"] != true {
		t.Fatalf("dir-only response = %+v", data)
	}
	mock.mu.Lock()
	req = mock.lastSetReq
	mock.mu.Unlock()
	if req.GetLibraryDir() != "/var/music-next" || !req.GetAcceptRelocation() || req.GetPolicy() != nil {
		t.Fatalf("dir-only RPC mismatch: %+v", req)
	}

	// Valid combined update with unsorted/mixed-case origins.
	combined := `{"library_dir":"/var/music-combined","policy":{"auto_promote":true,"auto_promote_origins":["External","debrid","external"],"auto_promote_max_file_bytes":500,"auto_promote_max_album_bytes":1000,"auto_promote_max_total_bytes":5000,"auto_promote_min_free_bytes":1024,"auto_promote_min_free_percent":50,"auto_promote_pin_kind":" AUTO_CACHE "}}`
	ok, data, code, msg = decodeM37Envelope(t, r.handleLibrarySetConfig(ctx, []byte(combined)))
	if !ok {
		t.Fatalf("combined update failed: %s: %s", code, msg)
	}
	pol := data["policy"].(map[string]any)
	if !reflect.DeepEqual(pol["auto_promote_origins"], []any{"debrid", "external"}) {
		t.Fatalf("combined origins = %#v", pol["auto_promote_origins"])
	}
	if uint64(data["auto_cache_max_total_bytes"].(float64)) != 5000 {
		t.Fatalf("combined auto_cache_max_total_bytes = %v", data["auto_cache_max_total_bytes"])
	}
}

func TestM37DiagnosticsLibraryPromotionProjection(t *testing.T) {
	ctx := context.Background()

	// 1. Disconnected: library_promotion_supported=false and library_promotion omitted.
	rOffline := &Router{}
	ok, data, _, _ := decodeM37Envelope(t, rOffline.handleDiagnosticsGet(ctx, nil, []byte(`{}`)))
	if !ok {
		t.Fatalf("offline diagnostics.get failed")
	}
	if data["library_promotion_supported"] != false {
		t.Fatalf("expected library_promotion_supported=false offline, got %v", data["library_promotion_supported"])
	}
	if _, exists := data["library_promotion"]; exists {
		t.Fatalf("expected library_promotion omitted offline, got %#v", data["library_promotion"])
	}

	// 2. Connected < 0.32.0 with nil LibraryPromotion: no fabricated zeros.
	oldMock := &m37MockDaemon{version: "0.31.0", diagResp: &pbv1.GetDiagnosticsResponse{}}
	rOld, clientOld := startM37Router(t, oldMock)
	ok, data, _, _ = decodeM37Envelope(t, rOld.handleDiagnosticsGet(ctx, clientOld, []byte(`{}`)))
	if !ok {
		t.Fatalf("0.31.0 diagnostics.get failed")
	}
	if data["library_promotion_supported"] != false {
		t.Fatalf("expected library_promotion_supported=false when telemetry nil, got %v", data["library_promotion_supported"])
	}
	if _, exists := data["library_promotion"]; exists {
		t.Fatalf("expected library_promotion omitted when nil, got %#v", data["library_promotion"])
	}

	// 3. Connected 0.32.0 with populated LibraryPromotion telemetry and empty reason/origin slices.
	emptySlicesMock := &m37MockDaemon{
		version: "0.32.0",
		diagResp: &pbv1.GetDiagnosticsResponse{
			LibraryPromotion: &pbv1.LibraryPromotionTelemetry{
				AutoPromote:                     false,
				AutoPromoteOrigins:              nil,
				AutoPromoteMaxFileBytes:         1,
				AutoPromoteMaxAlbumBytes:        2,
				AutoPromoteMaxTotalBytes:        3,
				AutoPromoteMinFreeBytes:         4,
				AutoPromoteMinFreePercent:       5,
				AutoPromotePinKind:              "auto_cache",
				PromotedItemsTotal:              10,
				PromotedBytesTotal:              20,
				DuplicateItemsTotal:             30,
				PreflightDedupeHitsTotal:        40,
				PreflightDedupeBytesTotal:       50,
				SkippedItemsTotal:               60,
				DeferredItemsTotal:              70,
				FailedItemsTotal:                80,
				EvictionsTotal:                  90,
				EvictedBytesTotal:               100,
				SkipsByReason:                   nil,
				FailuresByReason:                nil,
				LibraryItems:                    110,
				LibraryBytes:                    120,
				LibraryDedupeHits:               130,
				LibraryDuplicatesPreventedBytes: 140,
				LibraryAutoCachePins:            150,
			},
		},
	}
	rEmpty, clientEmpty := startM37Router(t, emptySlicesMock)
	ok, data, _, _ = decodeM37Envelope(t, rEmpty.handleDiagnosticsGet(ctx, clientEmpty, []byte(`{}`)))
	if !ok || data["library_promotion_supported"] != true {
		t.Fatalf("expected library_promotion_supported=true, got %+v", data)
	}
	lp, ok := data["library_promotion"].(map[string]any)
	if !ok {
		t.Fatalf("expected library_promotion map, got %#v", data["library_promotion"])
	}
	for _, sliceKey := range []string{"auto_promote_origins", "skips_by_reason", "failures_by_reason"} {
		arr, isArr := lp[sliceKey].([]any)
		if !isArr || len(arr) != 0 {
			t.Fatalf("%s expected empty JSON array [], got %#v", sliceKey, lp[sliceKey])
		}
	}
	if uint64(lp["library_auto_cache_pins"].(float64)) != 150 || uint64(lp["preflight_dedupe_bytes_total"].(float64)) != 50 {
		t.Fatalf("unexpected telemetry counters: %+v", lp)
	}

	// 4. Connected 0.32.0 with populated skips_by_reason and failures_by_reason.
	emptySlicesMock.mu.Lock()
	emptySlicesMock.diagResp.LibraryPromotion.AutoPromoteOrigins = []string{"debrid", "external"}
	emptySlicesMock.diagResp.LibraryPromotion.SkipsByReason = []*pbv1.ReasonCount{
		{Reason: "low_disk", Count: 3},
	}
	emptySlicesMock.diagResp.LibraryPromotion.FailuresByReason = []*pbv1.ReasonCount{
		{Reason: "io_error", Count: 2},
	}
	emptySlicesMock.mu.Unlock()
	ok, data, _, _ = decodeM37Envelope(t, rEmpty.handleDiagnosticsGet(ctx, clientEmpty, []byte(`{}`)))
	if !ok {
		t.Fatalf("populated diagnostics.get failed")
	}
	lp = data["library_promotion"].(map[string]any)
	skips := lp["skips_by_reason"].([]any)
	fails := lp["failures_by_reason"].([]any)
	if len(skips) != 1 || skips[0].(map[string]any)["reason"] != "low_disk" || uint64(skips[0].(map[string]any)["count"].(float64)) != 3 {
		t.Fatalf("skips_by_reason = %#v", skips)
	}
	if len(fails) != 1 || fails[0].(map[string]any)["reason"] != "io_error" || uint64(fails[0].(map[string]any)["count"].(float64)) != 2 {
		t.Fatalf("failures_by_reason = %#v", fails)
	}
}
