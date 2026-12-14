package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/casttest"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M66 command-layer tests. The daemon is faked and the renderer is the
// hermetic casttest fake: no gRPC, no UDP, no media bytes.

const m66ContentID = "sha256:abababababababababababababababababababababababababababababababab"

func m66Item(t *testing.T, contentID, title, artist string) *pbv1.LibraryItemInfo {
	t.Helper()
	sum := sha256.Sum256([]byte("library-item|" + contentID))
	return &pbv1.LibraryItemInfo{
		ItemId:    "itm_" + hex.EncodeToString(sum[:12]),
		ContentId: contentID,
		Title:     title,
		Artist:    artist,
		Album:     "Test Album",
		MimeType:  "audio/flac",
		SizeBytes: 4_200_000,
		State:     "present",
	}
}

type fakeCastDaemon struct {
	connected bool
	info      *pbv1.MediaServerStatus
	infoErr   error

	items      map[string]*pbv1.LibraryItemInfo
	resolveErr error
	resolved   []*pbv1.LibraryKey

	manifestErr   error
	manifestPages []*pbv1.ExportLibraryManifestResponse
	manifestCalls int

	streamPath  string
	streamErr   error
	streamCalls []*pbv1.RegisterCastStreamRequest
}

func (f *fakeCastDaemon) IsConnected() bool { return f.connected }

func (f *fakeCastDaemon) GetMediaServerInfo(context.Context) (*pbv1.GetMediaServerInfoResponse, error) {
	if f.infoErr != nil {
		return nil, f.infoErr
	}
	return &pbv1.GetMediaServerInfoResponse{Status: f.info}, nil
}

func (f *fakeCastDaemon) ResolveLibraryPath(_ context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	f.resolved = append(f.resolved, key)
	if f.resolveErr != nil {
		return nil, f.resolveErr
	}
	if item := f.items[key.GetContentId()]; item != nil {
		return &pbv1.ResolveLibraryPathResponse{Found: true, Item: item}, nil
	}
	return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
}

func (f *fakeCastDaemon) RegisterCastStream(_ context.Context, req *pbv1.RegisterCastStreamRequest) (*pbv1.RegisterCastStreamResponse, error) {
	f.streamCalls = append(f.streamCalls, req)
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	path := f.streamPath
	if path == "" {
		path = "/cast/test-token"
	}
	return &pbv1.RegisterCastStreamResponse{Path: path, ExpiresAtUnix: time.Now().Add(time.Hour).Unix()}, nil
}

func (f *fakeCastDaemon) ExportLibraryManifest(context.Context, *pbv1.ExportLibraryManifestRequest) (*pbv1.ExportLibraryManifestResponse, error) {
	f.manifestCalls++
	if f.manifestErr != nil {
		return nil, f.manifestErr
	}
	if len(f.manifestPages) == 0 {
		return &pbv1.ExportLibraryManifestResponse{}, nil
	}
	page := f.manifestPages[0]
	f.manifestPages = f.manifestPages[1:]
	return page, nil
}

func m66MediaServer(t *testing.T, mediaStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/dlna/desc.xml", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<root/>"))
	})
	mux.HandleFunc("/media/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(mediaStatus)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("audio"))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type m66EventSink struct {
	mu          sync.Mutex
	states      []map[string]any
	deviceLists [][]castDeviceView
}

func (s *m66EventSink) emit(eventType string, payload any) {
	body, ok := payload.(map[string]any)
	if !ok {
		return
	}
	switch eventType {
	case "cast.state":
		s.mu.Lock()
		s.states = append(s.states, body)
		s.mu.Unlock()
	case "cast.devices":
		devices, ok := body["devices"].([]castDeviceView)
		if !ok {
			return
		}
		s.mu.Lock()
		s.deviceLists = append(s.deviceLists, devices)
		s.mu.Unlock()
	}
}

func (s *m66EventSink) waitDevices(t *testing.T, want int, timeout time.Duration) []castDeviceView {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		for _, list := range s.deviceLists {
			if len(list) >= want {
				out := append([]castDeviceView(nil), list...)
				s.mu.Unlock()
				return out
			}
		}
		s.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("device list with %d entries never arrived", want)
	return nil
}

func (s *m66EventSink) waitState(t *testing.T, want string, timeout time.Duration) map[string]any {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		for _, state := range s.states {
			if state["state"] == want {
				s.mu.Unlock()
				return state
			}
		}
		s.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Fatalf("state %q never arrived; saw %v", want, s.states)
	return nil
}

type m66Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func callM66(t *testing.T, r *Router, method string, req any) m66Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal: %v", method, err)
	}
	out := r.Call(context.Background(), method, raw)
	var env m66Envelope
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("%s: decode %s: %v", method, string(out), err)
	}
	if !env.OK {
		t.Fatalf("%s: failed: %s (%s)", method, env.Error, env.Code)
	}
	return env
}

func decodeM66[T any](t *testing.T, env m66Envelope, label string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("%s: decode data: %v", label, err)
	}
	return out
}

func newM66Router(t *testing.T, fake castRPCClient, searcher cast.Searcher) (*Router, *castManager, *m66EventSink) {
	t.Helper()
	sink := &m66EventSink{}
	mgr := newCastManager(fake, nil, nil, sink.emit)
	// Hermetic discovery: never browse the real LAN from a test.
	mgr.mdns = &fakeCastMDNS{}
	if searcher != nil {
		mgr.searcher = searcher
	}
	r := &Router{castMgr: mgr, started: true, ctx: context.Background()}
	t.Cleanup(func() { mgr.Close() })
	return r, mgr, sink
}

func m66FakeDaemon(serverURL string) *fakeCastDaemon {
	return &fakeCastDaemon{
		connected: true,
		info: &pbv1.MediaServerStatus{
			Enabled:     true,
			Bind:        "0.0.0.0:17424",
			LanUrls:     []string{serverURL},
			DlnaEnabled: true,
			DisplayName: "PeerPolis (test)",
		},
		items: map[string]*pbv1.LibraryItemInfo{},
	}
}

func m66Track() map[string]any {
	return map[string]any{
		"title":       "Song A",
		"artist_name": "Artist A",
		"album_title": "Test Album",
		"duration_ms": 240_000,
		"content_id":  m66ContentID,
	}
}

// TestM66CastHandoffKeepsPosition proves the wire order, the exact media URL
// built from the media-server status and the preserved playhead.
func TestM66CastHandoffKeepsPosition(t *testing.T) {
	t.Parallel()
	renderer := casttest.NewRenderer()
	defer renderer.Close()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	searcher := &casttest.Searcher{}
	searcher.Add(renderer.SSDPResponse())
	r, mgr, _ := newM66Router(t, fake, searcher)

	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if len(discovered.Devices) != 1 {
		t.Fatalf("devices = %+v", discovered.Devices)
	}
	device := discovered.Devices[0]
	if device.UDN != renderer.UDN() || device.Name != renderer.Name() {
		t.Fatalf("device = %+v", device)
	}

	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
		Title     string `json:"title"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": device.UDN,
		"track":      m66Track(),
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("prepare = %+v", prepared)
	}

	started := decodeM66[struct {
		Started    bool   `json:"started"`
		DeviceName string `json:"device_name"`
		PositionMS int64  `json:"position_ms"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   device.UDN,
		"position_ms":  87_400,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatalf("start = %+v", started)
	}

	expectedURL := media.URL + "/media/tr" + strings.TrimPrefix(fake.items[m66ContentID].GetItemId(), "itm_")
	if got := renderer.URI(); got != expectedURL {
		t.Fatalf("renderer URI = %q, want %q", got, expectedURL)
	}
	actions := renderer.Actions()
	want := []string{"SetAVTransportURI", "Seek", "Play", "GetTransportInfo"}
	if len(actions) < len(want) {
		t.Fatalf("actions = %v", actions)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("actions = %v, want prefix %v", actions, want)
		}
	}
	seek, ok := renderer.Find("Seek")
	if !ok || seek.Args["Target"] != "00:01:27" || seek.Args["Unit"] != "REL_TIME" {
		t.Fatalf("seek = %+v (ok=%v)", seek, ok)
	}
	setURI, _ := renderer.Find("SetAVTransportURI")
	if !strings.Contains(setURI.Args["CurrentURIMetaData"], "object.item.audioItem.musicTrack") {
		t.Fatalf("DIDL missing class: %q", setURI.Args["CurrentURIMetaData"])
	}
	if !strings.Contains(setURI.Args["CurrentURIMetaData"], "<dc:title>Song A</dc:title>") {
		t.Fatalf("DIDL missing title: %q", setURI.Args["CurrentURIMetaData"])
	}
	if !strings.Contains(setURI.Args["CurrentURIMetaData"], "<upnp:artist>Artist A</upnp:artist>") {
		t.Fatalf("DIDL missing artist: %q", setURI.Args["CurrentURIMetaData"])
	}

	status := decodeM66[castStatusResponse](t, callM66(t, r, "cast.status", map[string]any{}), "status")
	if status.Session.State != cast.StateActive || status.Session.PositionMS != 87_400 {
		t.Fatalf("status = %+v", status.Session)
	}

	stopped := decodeM66[struct {
		Stopped        bool  `json:"stopped"`
		LastPositionMS int64 `json:"last_position_ms"`
	}](t, callM66(t, r, "cast.stop", map[string]any{"reason": "user"}), "stop")
	if !stopped.Stopped {
		t.Fatalf("stop = %+v", stopped)
	}
	// The renderer only tracks whole seconds, so REL_TIME floors 87.4 s to 87 s.
	if diff := stopped.LastPositionMS - 87_400; diff < -1000 || diff > 1000 {
		t.Fatalf("stop position = %d, want ~87400", stopped.LastPositionMS)
	}
	if _, ok := renderer.Find("Stop"); !ok {
		t.Fatalf("renderer was never stopped: %v", renderer.Actions())
	}
	if mgr.dlna.Active() {
		t.Fatal("session still active after stop")
	}
}

// TestM66CastFailureFallsBackLocally proves that every prepare/start failure is
// reported with the captured fallback position and never leaves a renderer
// playing.
func TestM66CastFailureFallsBackLocally(t *testing.T) {
	t.Parallel()

	t.Run("track not in library", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		defer renderer.Close()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		r, _, _ := newM66Router(t, fake, searcher)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			Castable bool   `json:"castable"`
			Reason   string `json:"reason"`
			Message  string `json:"message"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		if prepared.Castable || prepared.Reason != "track_not_in_library" {
			t.Fatalf("prepare = %+v", prepared)
		}
		if prepared.Message != castCopyNotLibrary {
			t.Fatalf("message = %q", prepared.Message)
		}
		if len(renderer.Actions()) != 0 {
			t.Fatalf("renderer was contacted: %v", renderer.Actions())
		}
	})

	t.Run("media url not served", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		defer renderer.Close()
		media := m66MediaServer(t, http.StatusNotFound)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		r, _, _ := newM66Router(t, fake, searcher)
		callM66(t, r, "cast.discover", map[string]any{})
		prepared := decodeM66[struct {
			Castable bool   `json:"castable"`
			Reason   string `json:"reason"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{"track": m66Track()}), "prepare")
		if prepared.Castable || prepared.Reason != "media_not_found" {
			t.Fatalf("prepare = %+v", prepared)
		}
		if len(renderer.Actions()) != 0 {
			t.Fatalf("renderer was contacted: %v", renderer.Actions())
		}
	})

	t.Run("seek rejected", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		defer renderer.Close()
		renderer.SetMode(casttest.Mode{RejectSeek: true})
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		r, _, _ := newM66Router(t, fake, searcher)
		discovered := decodeM66[struct {
			Devices []castDeviceView `json:"devices"`
		}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": discovered.Devices[0].UDN,
			"track":      m66Track(),
		}), "prepare")
		started := decodeM66[struct {
			Started            bool   `json:"started"`
			Code               string `json:"code"`
			FallbackPositionMS int64  `json:"fallback_position_ms"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"device_udn":   discovered.Devices[0].UDN,
			"position_ms":  87_400,
			"local_paused": true,
		}), "start")
		if started.Started || started.Code != "renderer_rejected_seek" {
			t.Fatalf("start = %+v", started)
		}
		if started.FallbackPositionMS != 87_400 {
			t.Fatalf("fallback = %d", started.FallbackPositionMS)
		}
		if _, ok := renderer.Find("Stop"); !ok {
			t.Fatalf("rollback never stopped the renderer: %v", renderer.Actions())
		}
	})

	t.Run("renderer vanishes", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		r, mgr, sink := newM66Router(t, fake, searcher)
		mgr.dlna.(*cast.Session).SetPollInterval(20 * time.Millisecond)
		discovered := decodeM66[struct {
			Devices []castDeviceView `json:"devices"`
		}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
		prepared := decodeM66[struct {
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": discovered.Devices[0].UDN,
			"track":      m66Track(),
		}), "prepare")
		callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prepared.PrepareID,
			"device_udn":   discovered.Devices[0].UDN,
			"position_ms":  87_400,
			"local_paused": true,
		})
		renderer.Vanish()
		lost := sink.waitState(t, "lost", 3*time.Second)
		if lost["error_code"] != "renderer_lost" {
			t.Fatalf("lost = %+v", lost)
		}
		if fallback, _ := lost["fallback_position_ms"].(int64); fallback <= 0 {
			t.Fatalf("fallback = %v", lost["fallback_position_ms"])
		}
	})
}

// TestM66NoDuplicatePlayback proves the three-level single-owner invariant.
func TestM66NoDuplicatePlayback(t *testing.T) {
	t.Parallel()
	renderer := casttest.NewRenderer()
	defer renderer.Close()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	searcher := &casttest.Searcher{}
	searcher.Add(renderer.SSDPResponse())
	r, _, _ := newM66Router(t, fake, searcher)
	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	udn := discovered.Devices[0].UDN

	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": udn, "track": m66Track()}), "prepare")

	// (a) The request-level guard: no local pause, no renderer call.
	refused := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   udn,
		"position_ms":  1_000,
		"local_paused": false,
	}), "start")
	if refused.Started || refused.Code != "local_playing" {
		t.Fatalf("refused = %+v", refused)
	}
	if len(renderer.Actions()) != 0 {
		t.Fatalf("renderer contacted before local pause: %v", renderer.Actions())
	}

	// The same token must still be usable: the guard runs before consumption.
	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   udn,
		"position_ms":  1_000,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("start failed")
	}

	// (b) Session-level guard: starting on a *different* renderer while active
	// is refused with already_casting (never plays on two devices at once).
	other := casttest.NewRenderer()
	defer other.Close()
	otherUDN := "uuid:5f0a0d2e-1111-4a2b-9c3d-000000000002"
	otherDev := other.Device()
	otherDev.UDN = otherUDN
	otherDev.Name = "Bedroom Speaker"
	r.castMgr.mu.Lock()
	r.castMgr.devices = append(r.castMgr.devices, otherDev)
	r.castMgr.mu.Unlock()
	otherPrep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": otherUDN, "track": m66Track()}), "prepare other")
	again := decodeM66[struct {
		Started bool   `json:"started"`
		Code    string `json:"code"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   otherPrep.PrepareID,
		"device_udn":   otherUDN,
		"position_ms":  2_000,
		"local_paused": true,
	}), "start other")
	if again.Started || again.Code != "already_casting" {
		t.Fatalf("second device start = %+v, want already_casting", again)
	}
	if len(other.Actions()) != 0 {
		t.Fatalf("second renderer was contacted while first was active: %v", other.Actions())
	}
	if renderer.PlayCount() != 1 {
		t.Fatalf("Play count = %d, want 1", renderer.PlayCount())
	}
	if n := countAction(renderer.Actions(), "SetAVTransportURI"); n != 1 {
		t.Fatalf("SetAVTransportURI count = %d, want 1", n)
	}

	// (c) One media URL per prepare.
	setURI, _ := renderer.Find("SetAVTransportURI")
	if !strings.HasPrefix(setURI.Args["CurrentURI"], media.URL+"/media/tr") {
		t.Fatalf("URI = %q", setURI.Args["CurrentURI"])
	}

	// (d) UI M66.11: same-device track switch cleanly stops old AVTransport and
	// loads the replacement without requiring a separate cast.stop("queue").
	replacePrep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{"device_udn": udn, "track": m66Track()}), "prepare replace")
	replaced := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   replacePrep.PrepareID,
		"device_udn":   udn,
		"position_ms":  0,
		"local_paused": true,
	}), "start replace")
	if !replaced.Started {
		t.Fatal("same-device DLNA replacement failed")
	}
	if n := countAction(renderer.Actions(), "Stop"); n < 1 {
		t.Fatalf("expected Stop before DLNA replacement, actions=%v", renderer.Actions())
	}
}

func countAction(actions []string, want string) int {
	n := 0
	for _, action := range actions {
		if action == want {
			n++
		}
	}
	return n
}

// TestM66DiscoveryAndCapabilityGate is the table over G1..G8.
func TestM66DiscoveryAndCapabilityGate(t *testing.T) {
	t.Parallel()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	cases := []struct {
		name    string
		fake    *fakeCastDaemon
		reason  string
		message string
	}{
		{
			name:    "daemon disconnected",
			fake:    &fakeCastDaemon{connected: false},
			reason:  "not_connected",
			message: castCopyNotConnected,
		},
		{
			name:    "daemon too old",
			fake:    &fakeCastDaemon{connected: true, infoErr: daemon.ErrMediaServerUnsupported},
			reason:  "unsupported_daemon",
			message: castCopyOldDaemon,
		},
		{
			name:    "media server disabled",
			fake:    &fakeCastDaemon{connected: true, info: &pbv1.MediaServerStatus{Enabled: false}},
			reason:  "media_server_disabled",
			message: castCopyDisabled,
		},
		{
			name: "loopback only",
			fake: &fakeCastDaemon{connected: true, info: &pbv1.MediaServerStatus{
				Enabled: true, LanUrls: nil, DlnaEnabled: true,
			}},
			reason:  "media_server_loopback",
			message: castCopyLoopback,
		},
		{
			name: "server unreachable",
			fake: &fakeCastDaemon{connected: true, info: &pbv1.MediaServerStatus{
				Enabled: true, LanUrls: []string{closedURL}, DlnaEnabled: true,
			}},
			reason: "media_server_unreachable",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			searcher := &casttest.Searcher{}
			r, _, _ := newM66Router(t, tc.fake, searcher)
			env := callM66(t, r, "cast.discover", map[string]any{})
			var payload struct {
				Capability castGate         `json:"capability"`
				Devices    []castDeviceView `json:"devices"`
			}
			if err := json.Unmarshal(env.Data, &payload); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if payload.Capability.Supported {
				t.Fatalf("gate unexpectedly supported: %+v", payload.Capability)
			}
			if payload.Capability.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", payload.Capability.Reason, tc.reason)
			}
			if tc.message != "" && payload.Capability.Message != tc.message {
				t.Fatalf("message = %q, want %q", payload.Capability.Message, tc.message)
			}
			if len(payload.Devices) != 0 {
				t.Fatalf("devices returned while gated: %+v", payload.Devices)
			}
			if len(searcher.WindowsSeen()) != 0 {
				t.Fatalf("discovery ran behind a failed gate")
			}
		})
	}

	t.Run("duplicate UDN deduped", func(t *testing.T) {
		t.Parallel()
		renderer := casttest.NewRenderer()
		defer renderer.Close()
		media := m66MediaServer(t, http.StatusOK)
		fake := m66FakeDaemon(media.URL)
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		duplicate := renderer.SSDPResponse()
		duplicate.Location = renderer.Server.URL + "/desc.xml"
		searcher.Add(duplicate)
		r, _, _ := newM66Router(t, fake, searcher)
		discovered := decodeM66[struct {
			Devices []castDeviceView `json:"devices"`
		}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
		if len(discovered.Devices) != 1 {
			t.Fatalf("devices = %+v", discovered.Devices)
		}
	})
}

// TestM66CastEndsAtTrackEnd proves end-of-track ends the session instead of
// leaving a stale "casting" state.
func TestM66CastEndsAtTrackEnd(t *testing.T) {
	t.Parallel()
	renderer := casttest.NewRenderer()
	defer renderer.Close()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	searcher := &casttest.Searcher{}
	searcher.Add(renderer.SSDPResponse())
	r, mgr, sink := newM66Router(t, fake, searcher)
	mgr.dlna.(*cast.Session).SetPollInterval(20 * time.Millisecond)
	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": discovered.Devices[0].UDN,
		"track":      m66Track(),
	}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   discovered.Devices[0].UDN,
		"position_ms":  10_000,
		"local_paused": true,
	})
	renderer.SetPosition(239_000)
	renderer.SetTransportState("STOPPED")
	ended := sink.waitState(t, "ended", 3*time.Second)
	if ended["ended_reason"] != cast.EndedTrackEnd {
		t.Fatalf("ended = %+v", ended)
	}
	if mgr.dlna.Active() {
		t.Fatal("session still active after track end")
	}
}

// TestM66RendererLostFallsBack proves the lost path reports a fallback position.
func TestM66RendererLostFallsBack(t *testing.T) {
	t.Parallel()
	renderer := casttest.NewRenderer()
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Song A", "Artist A")
	searcher := &casttest.Searcher{}
	searcher.Add(renderer.SSDPResponse())
	r, mgr, sink := newM66Router(t, fake, searcher)
	mgr.dlna.(*cast.Session).SetPollInterval(20 * time.Millisecond)
	discovered := decodeM66[struct {
		Devices []castDeviceView `json:"devices"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	prepared := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": discovered.Devices[0].UDN,
		"track":      m66Track(),
	}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"device_udn":   discovered.Devices[0].UDN,
		"position_ms":  42_000,
		"local_paused": true,
	})
	renderer.Vanish()
	lost := sink.waitState(t, "lost", 3*time.Second)
	if lost["error_code"] != "renderer_lost" {
		t.Fatalf("lost = %+v", lost)
	}
}
