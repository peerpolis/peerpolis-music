package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

const (
	trackerTestPublicURL  = "https://tracker.example.org/announce"
	trackerTestPrivateURL = "https://user:SUPERSECRET@private.example.org/announce/PASSKEYVALUE"
	trackerTestLocalURL   = "http://127.0.0.1:6969/announce"
	trackerTestInfoHash   = "0123456789abcdef0123456789abcdef01234567"
)

type trackerCapturedEvent struct {
	Name    string
	Payload string
}

type trackerTestHarness struct {
	router   *Router
	deps     trackerDeps
	store    *library.TrackerStore
	settings *config.SettingsStore
	runtime  *trackerRuntime
	resolver *resolvers.StreamResolver

	mu     sync.Mutex
	events []trackerCapturedEvent
}

func (h *trackerTestHarness) captureEvents() []trackerCapturedEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]trackerCapturedEvent, len(h.events))
	copy(out, h.events)
	return out
}

func (h *trackerTestHarness) lastEvent(t *testing.T) trackerCapturedEvent {
	t.Helper()
	events := h.captureEvents()
	if len(events) == 0 {
		t.Fatal("expected a captured event")
	}
	return events[len(events)-1]
}

func newTrackerTestHarness(t *testing.T) *trackerTestHarness {
	t.Helper()
	tmp := t.TempDir()
	settingsStore, err := config.NewSettingsStore(filepath.Join(tmp, "settings.json"))
	if err != nil {
		t.Fatalf("settings store: %v", err)
	}
	db, err := library.Open(context.Background(), filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	store := library.NewTrackerStore(db)
	h := &trackerTestHarness{store: store, settings: settingsStore}
	router := &Router{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), started: true}
	router.emitter = func(eventType, payloadJSON string) {
		h.mu.Lock()
		h.events = append(h.events, trackerCapturedEvent{Name: eventType, Payload: payloadJSON})
		h.mu.Unlock()
	}
	runtime := newTrackerRuntime(store, settingsStore, func(eventType string, payload any) {
		router.Emit(eventType, payload)
	}, router.logger)
	resolver := resolvers.NewStreamResolver(nil, "lossless")
	resolver.SetTrackerProvider(runtime)
	resolver.SetTrackerObserver(runtime)
	resolver.SetTrackerInjectionEnabled(false)

	h.router = router
	h.runtime = runtime
	h.resolver = resolver
	h.deps = trackerDeps{
		store:    store,
		settings: settingsStore,
		runtime:  runtime,
		resolver: resolver,
		daemon:   nil,
	}
	return h
}

type trackerTestEnvelope struct {
	OK    bool            `json:"ok"`
	Code  string          `json:"code"`
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

func decodeTrackerEnvelope(t *testing.T, raw []byte) trackerTestEnvelope {
	t.Helper()
	var env trackerTestEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope %s: %v", string(raw), err)
	}
	return env
}

func decodeTrackerData[T any](t *testing.T, env trackerTestEnvelope) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode data %s: %v", string(env.Data), err)
	}
	return out
}

func (h *trackerTestHarness) addPublic(t *testing.T, url string, enabled bool) library.AddResult {
	t.Helper()
	res, err := h.store.AddManual(context.Background(), url, enabled)
	if err != nil {
		t.Fatalf("AddManual(%q): %v", url, err)
	}
	return res
}

func (h *trackerTestHarness) listRecords(t *testing.T, includePrivate bool) []library.TrackerRecord {
	t.Helper()
	records, _, err := h.store.List(context.Background(), includePrivate)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return records
}

func TestTrackerListEmptyShapeAndSettings(t *testing.T) {
	h := newTrackerTestHarness(t)

	env := decodeTrackerEnvelope(t, h.router.handleTrackersList(context.Background(), h.deps, nil))
	if !env.OK {
		t.Fatalf("trackers.list failed: %+v", env)
	}
	data := decodeTrackerData[map[string]any](t, env)
	records, ok := data["trackers"].([]any)
	if !ok || len(records) != 0 {
		t.Fatalf("expected empty trackers array, got %+v", data["trackers"])
	}
	counts := data["counts"].(map[string]any)
	if counts["max_records"].(float64) != 256 || counts["max_enabled"].(float64) != 32 {
		t.Fatalf("unexpected caps: %+v", counts)
	}
	settings := data["settings"].(map[string]any)
	if settings["use_managed_trackers"] != true || settings["auto_enable_discovered"] != false {
		t.Fatalf("unexpected tracker settings projection: %+v", settings)
	}
	if len(settings) != 2 {
		t.Fatalf("settings projection must carry only the two booleans: %+v", settings)
	}
}

func TestTrackersAddRemoveToggleHandlers(t *testing.T) {
	h := newTrackerTestHarness(t)

	addEnv := decodeTrackerEnvelope(t, h.router.handleTrackersAdd(context.Background(), h.deps,
		[]byte(`{"url":"`+trackerTestPublicURL+`","enabled":false}`)))
	if !addEnv.OK {
		t.Fatalf("trackers.add failed: %+v", addEnv)
	}
	addData := decodeTrackerData[TrackerAddResponse](t, addEnv)
	if !addData.Created || addData.Enabled || addData.CapReached {
		t.Fatalf("unexpected add result: %+v", addData)
	}
	if addData.Tracker.ID == "" || addData.Tracker.DisplayURL == "" {
		t.Fatalf("add response missing tracker identity: %+v", addData.Tracker)
	}
	event := h.lastEvent(t)
	if event.Name != "trackers.updated" || !strings.Contains(event.Payload, `"action":"add"`) {
		t.Fatalf("unexpected add event: %+v", event)
	}
	if strings.Contains(event.Payload, "tracker.example.org") || strings.Contains(event.Payload, "announce") {
		t.Fatalf("trackers.updated leaked a URL: %s", event.Payload)
	}

	dupeEnv := decodeTrackerEnvelope(t, h.router.handleTrackersAdd(context.Background(), h.deps,
		[]byte(`{"url":"`+trackerTestPublicURL+`"}`)))
	dupeData := decodeTrackerData[TrackerAddResponse](t, dupeEnv)
	if !dupeEnv.OK || dupeData.Created || !dupeData.Enabled {
		t.Fatalf("expected promoted existing tracker, got %+v", dupeData)
	}

	toggleEnv := decodeTrackerEnvelope(t, h.router.handleTrackersToggle(context.Background(), h.deps,
		[]byte(`{"id":"`+addData.Tracker.ID+`","enabled":true}`)))
	if !toggleEnv.OK {
		t.Fatalf("trackers.toggle failed: %+v", toggleEnv)
	}
	toggleData := decodeTrackerData[TrackerToggleResponse](t, toggleEnv)
	if !toggleData.Tracker.Enabled || toggleData.Counts.Enabled != 1 {
		t.Fatalf("unexpected toggle result: %+v", toggleData)
	}
	if event := h.lastEvent(t); !strings.Contains(event.Payload, `"action":"toggle"`) {
		t.Fatalf("unexpected toggle event: %s", event.Payload)
	}

	removeEnv := decodeTrackerEnvelope(t, h.router.handleTrackersRemove(context.Background(), h.deps,
		[]byte(`{"id":"`+addData.Tracker.ID+`"}`)))
	if !removeEnv.OK {
		t.Fatalf("trackers.remove failed: %+v", removeEnv)
	}
	removeData := decodeTrackerData[TrackerRemoveResponse](t, removeEnv)
	if !removeData.Removed || removeData.ID != addData.Tracker.ID || removeData.Counts.Total != 0 {
		t.Fatalf("unexpected remove result: %+v", removeData)
	}
	if event := h.lastEvent(t); !strings.Contains(event.Payload, `"action":"remove"`) {
		t.Fatalf("unexpected remove event: %s", event.Payload)
	}
}

func TestTrackerHandlerErrorCodesAndNoURLEcho(t *testing.T) {
	h := newTrackerTestHarness(t)
	ctx := context.Background()

	cases := []struct {
		name    string
		run     func() []byte
		code    string
		message string
	}{
		{
			name: "empty add",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{"url":"   "}`))
			},
			code: "tracker_url_empty",
		},
		{
			name: "invalid add",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{"url":"not a url"}`))
			},
			code: "tracker_url_invalid",
		},
		{
			name: "unsupported scheme",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{"url":"ws://tracker.example.org/announce"}`))
			},
			code: "tracker_scheme_unsupported",
		},
		{
			name: "private add",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{"url":"`+trackerTestPrivateURL+`"}`))
			},
			code: "tracker_private_forbidden",
		},
		{
			name: "local add",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{"url":"`+trackerTestLocalURL+`"}`))
			},
			code: "tracker_local_forbidden",
		},
		{
			name: "toggle missing enabled",
			run: func() []byte {
				return h.router.handleTrackersToggle(ctx, h.deps, []byte(`{"id":"abc"}`))
			},
			code: "invalid_argument",
		},
		{
			name: "toggle missing id",
			run: func() []byte {
				return h.router.handleTrackersToggle(ctx, h.deps, []byte(`{"enabled":true}`))
			},
			code: "invalid_argument",
		},
		{
			name: "toggle unknown id",
			run: func() []byte {
				return h.router.handleTrackersToggle(ctx, h.deps, []byte(`{"id":"deadbeef","enabled":true}`))
			},
			code: "tracker_not_found",
		},
		{
			name: "remove missing id",
			run: func() []byte {
				return h.router.handleTrackersRemove(ctx, h.deps, nil)
			},
			code: "invalid_argument",
		},
		{
			name: "enable all bad scope",
			run: func() []byte {
				return h.router.handleTrackersEnableAll(ctx, h.deps, []byte(`{"scope":"all"}`))
			},
			code: "invalid_argument",
		},
		{
			name: "import empty",
			run: func() []byte {
				return h.router.handleTrackersImport(ctx, h.deps, []byte(`{"text":"  "}`))
			},
			code: "tracker_import_empty",
		},
		{
			name: "bad json",
			run: func() []byte {
				return h.router.handleTrackersAdd(ctx, h.deps, []byte(`{`))
			},
			code: "invalid_argument",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.run()
			env := decodeTrackerEnvelope(t, raw)
			if env.OK || env.Code != tc.code {
				t.Fatalf("code = %q ok=%v want %q (%s)", env.Code, env.OK, tc.code, env.Error)
			}
			for _, leak := range []string{"SUPERSECRET", "PASSKEYVALUE", "private.example.org", "tracker.example.org", "127.0.0.1"} {
				if strings.Contains(env.Error, leak) || strings.Contains(string(raw), leak) {
					t.Fatalf("response leaked %q: %s", leak, raw)
				}
			}
		})
	}
}

func TestSettingsUpdateTrackerPreferences(t *testing.T) {
	h := newTrackerTestHarness(t)
	router := testRouter()
	raw := router.handleSettingsUpdate(h.settings, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		[]byte(`{"trackers":{"use_managed_trackers":false,"auto_enable_discovered":true}}`))
	env := decodeTrackerEnvelope(t, raw)
	if !env.OK {
		t.Fatalf("settings.update trackers failed: %+v", env)
	}
	prefs := h.settings.Get().Trackers
	if prefs.UseManagedTrackers || !prefs.AutoEnableDiscovered {
		t.Fatalf("tracker preferences not persisted: %+v", prefs)
	}

	listEnv := decodeTrackerEnvelope(t, h.router.handleTrackersList(context.Background(), h.deps, nil))
	listData := decodeTrackerData[TrackerListResponse](t, listEnv)
	if listData.Settings.UseManagedTrackers || !listData.Settings.AutoEnableDiscovered {
		t.Fatalf("trackers.list did not reflect updated preferences: %+v", listData.Settings)
	}

	usageEnv := decodeTrackerEnvelope(t, h.router.handleTrackersUsage(context.Background(), h.deps, nil))
	usage := decodeTrackerData[TrackerUsageResponse](t, usageEnv)
	if usage.UseManagedTrackers || !usage.AutoEnableDiscovered {
		t.Fatalf("trackers.usage did not reflect updated preferences: %+v", usage)
	}
}

func TestTrackersImportCountsAndPrivateContainment(t *testing.T) {
	h := newTrackerTestHarness(t)

	text := strings.Join([]string{
		trackerTestPublicURL,
		trackerTestPrivateURL,
		trackerTestLocalURL,
		"not-a-tracker-url",
		"magnet:?xt=urn:btih:" + trackerTestInfoHash + "&tr=" + trackerTestPublicURL,
	}, "\n")

	env := decodeTrackerEnvelope(t, h.router.handleTrackersImport(context.Background(), h.deps,
		[]byte(`{"text":`+mustJSON(t, text)+`}`)))
	if !env.OK {
		t.Fatalf("trackers.import failed: %+v", env)
	}
	data := decodeTrackerData[TrackerImportResponse](t, env)
	if data.Imported != 1 {
		t.Fatalf("imported = %d, want 1 (%+v)", data.Imported, data)
	}
	if data.PrivateSkipped != 1 || data.LocalSkipped != 1 || data.InvalidSkipped != 1 {
		t.Fatalf("unexpected parse counts: %+v", data)
	}
	if data.Counts.Total != 1 {
		t.Fatalf("store total = %d, want 1", data.Counts.Total)
	}
	for _, leak := range []string{"SUPERSECRET", "PASSKEYVALUE", "private.example.org"} {
		if strings.Contains(string(env.Data), leak) {
			t.Fatalf("import response leaked %q: %s", leak, env.Data)
		}
	}

	records := h.listRecords(t, true)
	if len(records) != 1 || records[0].Private {
		t.Fatalf("expected exactly one open imported record, got %+v", records)
	}

	event := h.lastEvent(t)
	if !strings.Contains(event.Payload, `"action":"import"`) {
		t.Fatalf("unexpected import event: %s", event.Payload)
	}
	if strings.Contains(event.Payload, "SUPERSECRET") || strings.Contains(event.Payload, "tracker.example.org") {
		t.Fatalf("import event leaked a URL: %s", event.Payload)
	}
}

func TestTrackersScanEnableAllAndUsageShapes(t *testing.T) {
	h := newTrackerTestHarness(t)
	ctx := context.Background()

	// Learn two public rows disabled (auto-enable off) plus one private row.
	if err := h.runtime.ObserveTrackers(ctx, []library.TrackerSighting{
		{URL: "https://learned-one.example.org/announce", Origin: "magnet"},
		{URL: "https://learned-two.example.org/announce", Origin: "inspect"},
		{URL: trackerTestPrivateURL, Origin: "metainfo", InfoHash: trackerTestInfoHash},
	}); err != nil {
		t.Fatalf("ObserveTrackers: %v", err)
	}
	learn := h.lastEvent(t)
	if !strings.Contains(learn.Payload, `"action":"learn"`) || !strings.Contains(learn.Payload, `"private_added":1`) {
		t.Fatalf("unexpected learn event: %s", learn.Payload)
	}
	if strings.Contains(learn.Payload, "learned-one") || strings.Contains(learn.Payload, "SUPERSECRET") {
		t.Fatalf("learn event leaked a URL: %s", learn.Payload)
	}

	scanEnv := decodeTrackerEnvelope(t, h.router.handleTrackersScan(ctx, h.deps, nil))
	if !scanEnv.OK {
		t.Fatalf("trackers.scan failed: %+v", scanEnv)
	}
	scan := decodeTrackerData[library.ScanSummary](t, scanEnv)
	if scan.Found != 2 || scan.Total != 3 || scan.Private != 1 || scan.Local != 0 {
		t.Fatalf("unexpected scan summary: %+v", scan)
	}
	if scan.ScannedAtUnix == 0 {
		t.Fatalf("scan summary missing scanned_at_unix: %+v", scan)
	}

	enableEnv := decodeTrackerEnvelope(t, h.router.handleTrackersEnableAll(ctx, h.deps, []byte(`{"scope":"discovered_open"}`)))
	if !enableEnv.OK {
		t.Fatalf("trackers.enableAll failed: %+v", enableEnv)
	}
	enable := decodeTrackerData[TrackerEnableAllResponse](t, enableEnv)
	if enable.Enabled != 2 || enable.Counts.Enabled != 2 {
		t.Fatalf("unexpected enable-all result: %+v", enable)
	}
	if event := h.lastEvent(t); !strings.Contains(event.Payload, `"action":"enable_all"`) {
		t.Fatalf("unexpected enable_all event: %s", event.Payload)
	}

	usageEnv := decodeTrackerEnvelope(t, h.router.handleTrackersUsage(ctx, h.deps, nil))
	if !usageEnv.OK {
		t.Fatalf("trackers.usage failed: %+v", usageEnv)
	}
	usage := decodeTrackerData[TrackerUsageResponse](t, usageEnv)
	if usage.Total != 3 || usage.Private != 1 || usage.EnabledOpen != 2 {
		t.Fatalf("unexpected usage counts: %+v", usage)
	}
	if usage.EnabledLimit != library.TrackerMaxEnabled {
		t.Fatalf("enabled_limit = %d", usage.EnabledLimit)
	}
	if usage.InspectionMode() != resolvers.TrackerInjectionGated {
		t.Fatalf("injection_mode = %q, want gated while disconnected", usage.InjectionMode)
	}
	if usage.InjectionReason != "group_isolation" || usage.InspectLearning != "unknown" {
		t.Fatalf("unexpected gated usage state: %+v", usage)
	}
}

// InspectionMode is a test-only alias for clarity in assertions.
func (u TrackerUsageResponse) InspectionMode() string { return u.InjectionMode }

func TestClipboardTrackerPublicPrivateLocal(t *testing.T) {
	h := newTrackerTestHarness(t)
	ctx := context.Background()
	added := h.addPublic(t, trackerTestPublicURL, true)

	clipEnv := decodeTrackerEnvelope(t, h.router.handleClipboardTracker(ctx, h.deps,
		[]byte(`{"id":"`+added.Tracker.ID+`"}`)))
	if !clipEnv.OK {
		t.Fatalf("clipboard.tracker failed: %+v", clipEnv)
	}
	clip := decodeTrackerData[map[string]string](t, clipEnv)
	if clip["text"] != added.Tracker.URL || clip["label"] != "tracker URL" {
		t.Fatalf("unexpected clipboard payload: %+v", clip)
	}

	// Private rows can only be learned from an infohash-bearing sighting.
	if err := h.runtime.ObserveTrackers(ctx, []library.TrackerSighting{{
		URL: trackerTestPrivateURL, Origin: "metainfo", InfoHash: trackerTestInfoHash,
	}}); err != nil {
		t.Fatalf("observe private: %v", err)
	}
	var privateRec, localRec *library.TrackerRecord
	records := h.listRecords(t, true)
	for i := range records {
		switch {
		case records[i].Private:
			privateRec = &records[i]
		case records[i].Local:
			localRec = &records[i]
		}
	}
	if privateRec == nil {
		t.Fatal("expected a private tracker record")
	}
	privEnv := decodeTrackerEnvelope(t, h.router.handleClipboardTracker(ctx, h.deps,
		[]byte(`{"id":"`+privateRec.ID+`"}`)))
	if privEnv.OK || privEnv.Code != "tracker_private" {
		t.Fatalf("private clipboard code = %q ok=%v", privEnv.Code, privEnv.OK)
	}
	if strings.Contains(string(privEnv.Data), "SUPERSECRET") || strings.Contains(privEnv.Error, "SUPERSECRET") {
		t.Fatalf("private clipboard leaked a secret: %+v", privEnv)
	}

	// A stale non-public row is rejected for copy as well.
	if err := h.runtime.ObserveTrackers(ctx, []library.TrackerSighting{{
		URL: trackerTestLocalURL, Origin: "magnet",
	}}); err != nil {
		t.Fatalf("observe local: %v", err)
	}
	records = h.listRecords(t, true)
	for i := range records {
		if records[i].Local {
			localRec = &records[i]
		}
	}
	if localRec == nil {
		t.Fatal("expected a local tracker record")
	}
	localEnv := decodeTrackerEnvelope(t, h.router.handleClipboardTracker(ctx, h.deps,
		[]byte(`{"id":"`+localRec.ID+`"}`)))
	if localEnv.OK || localEnv.Code != "tracker_local" {
		t.Fatalf("local clipboard code = %q ok=%v", localEnv.Code, localEnv.OK)
	}

	notFound := decodeTrackerEnvelope(t, h.router.handleClipboardTracker(ctx, h.deps, []byte(`{"id":"nope"}`)))
	if notFound.OK || notFound.Code != "tracker_not_found" {
		t.Fatalf("unknown clipboard code = %q ok=%v", notFound.Code, notFound.OK)
	}
}

func TestTrackerRuntimeGatedAndPublicOnly(t *testing.T) {
	h := newTrackerTestHarness(t)
	ctx := context.Background()

	h.addPublic(t, trackerTestPublicURL, true)
	if _, err := h.store.ObserveTrackers(ctx, []library.TrackerSighting{{
		URL: trackerTestLocalURL, Origin: "magnet",
	}}, false); err != nil {
		t.Fatalf("observe local: %v", err)
	}

	// Gated: never reads the store.
	urls, err := h.runtime.EnabledOpenTrackers(ctx, 32)
	if err != nil {
		t.Fatalf("gated provider: %v", err)
	}
	if len(urls) != 0 {
		t.Fatalf("gated provider returned URLs: %+v", urls)
	}

	// Active + master off: still no URLs.
	h.runtime.SetInjectionEnabled(true)
	if _, err := h.settings.Mutate(func(next *config.Settings) error {
		next.Trackers.UseManagedTrackers = false
		return nil
	}); err != nil {
		t.Fatalf("disable managed trackers: %v", err)
	}
	urls, err = h.runtime.EnabledOpenTrackers(ctx, 32)
	if err != nil || len(urls) != 0 {
		t.Fatalf("master-off provider = %+v, %v", urls, err)
	}

	// Active + master on: only enabled public rows.
	if _, err := h.settings.Mutate(func(next *config.Settings) error {
		next.Trackers.UseManagedTrackers = true
		return nil
	}); err != nil {
		t.Fatalf("enable managed trackers: %v", err)
	}
	urls, err = h.runtime.EnabledOpenTrackers(ctx, 32)
	if err != nil {
		t.Fatalf("active provider: %v", err)
	}
	if len(urls) != 1 || urls[0] != trackerTestPublicURL {
		t.Fatalf("active provider = %+v, want the one public URL", urls)
	}
}

// trackerTestDaemon is a minimal peerpolisd surface for the app-level daemon
// status/gating tests: only Ping and GetNodeStatus are meaningful; the rest stay
// Unimplemented so the capability probe reports unsupported.
type trackerTestDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu    sync.Mutex
	guard bool
}

func (m *trackerTestDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.10.0-test", UptimeSeconds: 5}, nil
}

func (m *trackerTestDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetNodeStatusResponse{
		Version:                "0.10.0-test",
		TrackerGroupMergeGuard: m.guard,
	}, nil
}

func (m *trackerTestDaemon) setGuard(guard bool) {
	m.mu.Lock()
	m.guard = guard
	m.mu.Unlock()
}

func startTrackerTestDaemon(t *testing.T, guard bool) (*daemon.Client, *trackerTestDaemon) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	mock := &trackerTestDaemon{guard: guard}
	pbv1.RegisterDaemonServiceServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() { srv.Stop() })

	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:       lis.Addr().String(),
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.Status().Connected {
			return client, mock
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("daemon client did not connect")
	return nil, nil
}

func TestTrackerInjectionGatingFromDaemonGuard(t *testing.T) {
	h := newTrackerTestHarness(t)
	client, mock := startTrackerTestDaemon(t, true)
	h.deps.daemon = client

	// daemon.status handler enables injection only with the guard.
	env := decodeTrackerEnvelope(t, h.router.handleDaemonStatus(client, h.deps, nil))
	if !env.OK {
		t.Fatalf("daemon.status failed: %+v", env)
	}
	if h.resolver.TrackerInjectionMode() != resolvers.TrackerInjectionActive {
		t.Fatalf("resolver mode = %q, want active with guard", h.resolver.TrackerInjectionMode())
	}
	if !h.runtime.InjectionEnabled() {
		t.Fatal("runtime must be enabled with the guard")
	}

	usageEnv := decodeTrackerEnvelope(t, h.router.handleTrackersUsage(context.Background(), h.deps, nil))
	usage := decodeTrackerData[TrackerUsageResponse](t, usageEnv)
	if usage.InjectionMode != resolvers.TrackerInjectionActive || usage.InjectionReason != "" {
		t.Fatalf("usage mode = %q reason=%q, want active/no reason", usage.InjectionMode, usage.InjectionReason)
	}

	// Dropping the guard gates the resolver on the next status refresh.
	mock.setGuard(false)
	if _, err := client.GetNodeStatus(context.Background()); err != nil {
		t.Fatalf("refresh status: %v", err)
	}
	env = decodeTrackerEnvelope(t, h.router.handleDaemonStatus(client, h.deps, nil))
	if !env.OK {
		t.Fatalf("daemon.status failed: %+v", env)
	}
	if h.resolver.TrackerInjectionMode() != resolvers.TrackerInjectionGated || h.runtime.InjectionEnabled() {
		t.Fatalf("expected gated after guard removal, got %q enabled=%v",
			h.resolver.TrackerInjectionMode(), h.runtime.InjectionEnabled())
	}
	usageEnv = decodeTrackerEnvelope(t, h.router.handleTrackersUsage(context.Background(), h.deps, nil))
	usage = decodeTrackerData[TrackerUsageResponse](t, usageEnv)
	if usage.InjectionMode != resolvers.TrackerInjectionGated || usage.InjectionReason != "group_isolation" {
		t.Fatalf("usage mode = %q reason=%q, want gated/group_isolation", usage.InjectionMode, usage.InjectionReason)
	}
}

func TestTrackerReconnectResetsInspectLearning(t *testing.T) {
	h := newTrackerTestHarness(t)
	client, _ := startTrackerTestDaemon(t, true)
	h.deps.daemon = client

	_ = h.router.handleDaemonStatus(client, h.deps, nil)
	if h.resolver.TrackerInjectionMode() != resolvers.TrackerInjectionActive {
		t.Fatalf("expected active before reconnect, got %q", h.resolver.TrackerInjectionMode())
	}
	env := decodeTrackerEnvelope(t, h.router.handleDaemonReconnect(context.Background(), client, h.settings, h.resolver, h.runtime, []byte(`{}`)))
	if !env.OK {
		t.Fatalf("daemon.reconnect failed: %+v", env)
	}
	if h.resolver.TrackerInspectLearning() != "unknown" {
		t.Fatalf("inspect learning = %q, want unknown after reconnect", h.resolver.TrackerInspectLearning())
	}
	// A fresh status from the guard-capable daemon re-enables injection; the reset
	// is not a permanent gate. The reconnect is asynchronous, so wait for it.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !client.Status().Connected {
		time.Sleep(15 * time.Millisecond)
	}
	if !client.Status().Connected {
		t.Fatal("daemon client did not reconnect")
	}
	_ = h.router.handleDaemonStatus(client, h.deps, nil)
	if h.resolver.TrackerInjectionMode() != resolvers.TrackerInjectionActive || !h.runtime.InjectionEnabled() {
		t.Fatalf("injection did not re-activate from a fresh guard status (mode=%q enabled=%v)",
			h.resolver.TrackerInjectionMode(), h.runtime.InjectionEnabled())
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}
