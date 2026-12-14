package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	casttest "github.com/peerpolis/peerpolis-music/go/internal/cast/casttest"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func m6612ValidJPEG() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
}

func m6612ValidPNG() []byte {
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0x00, 0x00, 0x00, 0x0D, 'I', 'H', 'D', 'R'}
}

type m6612FakeDaemon struct {
	*fakeCastDaemon
	artPath           string
	rejectWhenArtSent bool
	failOnce          bool
}

func (f *m6612FakeDaemon) RegisterCastStream(ctx context.Context, req *pbv1.RegisterCastStreamRequest) (*pbv1.RegisterCastStreamResponse, error) {
	f.streamCalls = append(f.streamCalls, req)
	if f.rejectWhenArtSent && len(req.GetArtBytes()) > 0 {
		return nil, errors.New("rpc error: code = InvalidArgument desc = unknown art fields")
	}
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	path := f.streamPath
	if path == "" {
		path = "/cast/stream-token-m6612"
	}
	resp := &pbv1.RegisterCastStreamResponse{
		Path:          path,
		ExpiresAtUnix: time.Now().Add(time.Hour).Unix(),
	}
	if len(req.GetArtBytes()) > 0 && f.artPath != "" {
		resp.ArtPath = f.artPath
	}
	return resp, nil
}

func TestM66_12NonLibraryCastRegistersArtAndAccurateMime(t *testing.T) {
	t.Parallel()

	t.Run("tier2_non_library_registers_art_and_accurate_mime", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		baseFake := m66FakeDaemon(media.URL)
		fake := &m6612FakeDaemon{
			fakeCastDaemon: baseFake,
			artPath:        "/cast-art/art-tok-9999",
		}
		artDir := t.TempDir()
		coverPath := filepath.Join(artDir, "album-cover.jpg")
		if err := os.WriteFile(coverPath, m6612ValidJPEG(), 0o600); err != nil {
			t.Fatalf("write cover: %v", err)
		}

		// Also create an untrusted outside file and a symlink escape to verify rejection.
		outsideDir := t.TempDir()
		outsideCover := filepath.Join(outsideDir, "secret.jpg")
		if err := os.WriteFile(outsideCover, m6612ValidJPEG(), 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		escapeLink := filepath.Join(artDir, "escape.jpg")
		if err := os.Symlink(outsideCover, escapeLink); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		svgPath := filepath.Join(artDir, "notimage.svg")
		if err := os.WriteFile(svgPath, []byte("<svg></svg>"), 0o600); err != nil {
			t.Fatalf("write svg: %v", err)
		}

		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
		mgr.setArtworkDir(artDir)
		callM66(t, r, "cast.discover", map[string]any{})

		// 1. Valid cover inside ArtworkDir + codec=opus (empty content_type) -> audio/ogg + /cast-art/...
		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": m661ChromecastID,
			"track": map[string]any{
				"title":        "Stream Track",
				"artist_name":  "Stream Artist",
				"album_title":  "Stream Album",
				"album_artist": "Stream Album Artist",
				"track_number": 7,
				"cover_path":   coverPath,
				"codec":        "opus",
				"stream_url":   "http://127.0.0.1:17420/stream/yt/abc",
				"duration_ms":  210_000,
			},
		}), "prepare")
		if !prep.Castable || prep.PrepareID == "" {
			t.Fatalf("prepare = %+v", prep)
		}
		if len(fake.streamCalls) != 1 {
			t.Fatalf("RegisterCastStream calls = %d, want 1", len(fake.streamCalls))
		}
		gotReq := fake.streamCalls[0]
		if gotReq.GetContentType() != "audio/ogg" {
			t.Fatalf("RegisterCastStream content_type = %q, want audio/ogg", gotReq.GetContentType())
		}
		if gotReq.GetArtMime() != "image/jpeg" || len(gotReq.GetArtBytes()) == 0 {
			t.Fatalf("RegisterCastStream art = mime:%q len:%d", gotReq.GetArtMime(), len(gotReq.GetArtBytes()))
		}

		started := decodeM66[struct {
			Started bool `json:"started"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep.PrepareID,
			"device_udn":   m661ChromecastID,
			"position_ms":  0,
			"local_paused": true,
		}), "start")
		if !started.Started {
			t.Fatal("start failed")
		}
		if conn.ContentType() != "audio/ogg" {
			t.Fatalf("LOAD contentType = %q, want audio/ogg", conn.ContentType())
		}
		meta := conn.Metadata()
		if meta["albumName"] != "Stream Album" || meta["albumArtist"] != "Stream Album Artist" {
			t.Fatalf("LOAD metadata = %+v", meta)
		}
		if tn, _ := meta["trackNumber"].(float64); int(tn) != 7 {
			t.Fatalf("LOAD trackNumber = %v, want 7", meta["trackNumber"])
		}
		images, _ := meta["images"].([]any)
		if len(images) != 1 {
			t.Fatalf("LOAD images = %+v, want 1", meta["images"])
		}
		img0, _ := images[0].(map[string]any)
		wantArtURL := media.URL + "/cast-art/art-tok-9999"
		if img0["url"] != wantArtURL {
			t.Fatalf("LOAD images[0].url = %v, want %q", img0["url"], wantArtURL)
		}

		// 2. Untrusted paths (outside dir, symlink escape, SVG) must be rejected for art while audio still casts!
		for _, badCover := range []string{outsideCover, escapeLink, svgPath} {
			before := len(fake.streamCalls)
			badPrep := decodeM66[struct {
				Castable bool `json:"castable"`
			}](t, callM66(t, r, "cast.prepare", map[string]any{
				"device_udn": m661ChromecastID,
				"track": map[string]any{
					"title":      "Safe Audio",
					"cover_path": badCover,
					"codec":      "flac",
					"stream_url": "http://127.0.0.1:17420/stream/yt/safe",
				},
			}), "prepare bad cover")
			if !badPrep.Castable {
				t.Fatalf("bad cover %q must not block audio casting", badCover)
			}
			call := fake.streamCalls[before]
			if len(call.GetArtBytes()) != 0 || call.GetArtMime() != "" {
				t.Fatalf("bad cover %q leaked art bytes (%d) to daemon", badCover, len(call.GetArtBytes()))
			}
		}
	})

	t.Run("tier1_library_probes_art_endpoint_and_dlna_emits_albumArtURI", func(t *testing.T) {
		t.Parallel()
		mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/media/tr") || strings.HasPrefix(r.URL.Path, "/art/tr") {
				w.Header().Set("Content-Type", "image/jpeg")
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer mediaSrv.Close()

		renderer := casttest.NewRenderer()
		defer renderer.Close()
		fake := m66FakeDaemon(mediaSrv.URL)
		item := m66Item(t, m66ContentID, "Library Song", "Library Artist")
		item.AlbumArtist = "Album Artist X"
		item.TrackNo = 5
		item.MimeType = ""
		item.Codec = "flac"
		fake.items[m66ContentID] = item
		searcher := &casttest.Searcher{}
		searcher.Add(renderer.SSDPResponse())
		r, _, _ := newM66Router(t, fake, searcher)
		discovered := decodeM66[struct {
			Devices []castDeviceView `json:"devices"`
		}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
		udn := discovered.Devices[0].UDN

		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": udn,
			"track":      m66Track(),
		}), "prepare")
		if !prep.Castable {
			t.Fatal("tier1 prepare failed")
		}
		started := decodeM66[struct {
			Started bool `json:"started"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep.PrepareID,
			"device_udn":   udn,
			"position_ms":  0,
			"local_paused": true,
		}), "start")
		if !started.Started {
			t.Fatal("tier1 start failed")
		}
		setURI, ok := renderer.Find("SetAVTransportURI")
		if !ok {
			t.Fatal("SetAVTransportURI not called")
		}
		metaXML := setURI.Args["CurrentURIMetaData"]
		wantObjID := "tr" + strings.TrimPrefix(item.GetItemId(), "itm_")
		if !strings.Contains(metaXML, "<upnp:albumArtURI>"+mediaSrv.URL+"/art/"+wantObjID+"</upnp:albumArtURI>") {
			t.Fatalf("DLNA DIDL missing /art/<objectID>:\n%s", metaXML)
		}
		if !strings.Contains(metaXML, "<upnp:originalTrackNumber>5</upnp:originalTrackNumber>") {
			t.Fatalf("DLNA DIDL missing track number:\n%s", metaXML)
		}
		if !strings.Contains(metaXML, `protocolInfo="http-get:*:audio/flac:*"`) {
			t.Fatalf("DLNA DIDL missing inferred audio/flac MIME:\n%s", metaXML)
		}
	})

	t.Run("tier3_local_feeder_registers_client_art_with_cors", func(t *testing.T) {
		t.Parallel()
		pinDir := t.TempDir()
		audioFile := filepath.Join(pinDir, "offline.flac")
		if err := os.WriteFile(audioFile, []byte("fLaC"+strings.Repeat("a", 128)), 0o600); err != nil {
			t.Fatalf("write flac: %v", err)
		}
		artDir := t.TempDir()
		coverPath := filepath.Join(artDir, "offline-cover.png")
		if err := os.WriteFile(coverPath, m6612ValidPNG(), 0o600); err != nil {
			t.Fatalf("write png: %v", err)
		}

		fake := &fakeCastDaemon{connected: false}
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
		mgr.setArtworkDir(artDir)
		mgr.localSrv.SetLANIPsForTest(func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
		})
		mgr.setLocalLibrary(&stubM6612LocalLib{
			file: &castLocalFile{
				AbsPath:   audioFile,
				Title:     "Offline Song",
				Artist:    "Offline Artist",
				Album:     "Offline Album",
				SizeBytes: 132,
				Roots:     []string{pinDir},
			},
		})
		callM66(t, r, "cast.discover", map[string]any{})
		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": m661ChromecastID,
			"track": map[string]any{
				"title":        "Offline Song",
				"artist_name":  "Offline Artist",
				"album_title":  "Offline Album",
				"album_artist": "Offline Album Artist",
				"track_number": 2,
				"cover_path":   coverPath,
			},
		}), "prepare tier3")
		if !prep.Castable {
			t.Fatalf("tier3 prepare failed: %+v", prep)
		}
		started := decodeM66[struct {
			Started bool `json:"started"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep.PrepareID,
			"device_udn":   m661ChromecastID,
			"position_ms":  0,
			"local_paused": true,
		}), "start tier3")
		if !started.Started {
			t.Fatal("tier3 start failed")
		}
		if conn.ContentType() != "audio/flac" {
			t.Fatalf("tier3 contentType = %q, want audio/flac", conn.ContentType())
		}
		meta := conn.Metadata()
		images, _ := meta["images"].([]any)
		if len(images) != 1 {
			t.Fatalf("tier3 images = %+v, want 1", meta["images"])
		}
		img0, _ := images[0].(map[string]any)
		artURL, _ := img0["url"].(string)
		if !strings.Contains(artURL, "/client-art/") {
			t.Fatalf("tier3 artURL = %q, want /client-art/<token>", artURL)
		}
	})
}

type stubM6612LocalLib struct {
	file *castLocalFile
}

func (s *stubM6612LocalLib) HasLocalMedia(context.Context) bool { return s.file != nil }
func (s *stubM6612LocalLib) FindForTrack(context.Context, castTrackRequest) (*castLocalFile, bool) {
	return s.file, s.file != nil
}

func TestM66_12OldDaemonDegradesWithoutArtPath(t *testing.T) {
	t.Parallel()

	t.Run("tier2_empty_art_path_casts_audio_cleanly", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := &m6612FakeDaemon{
			fakeCastDaemon: m66FakeDaemon(media.URL),
			artPath:        "", // Old daemon < Core M34.4 ignores art fields and returns empty ArtPath.
		}
		artDir := t.TempDir()
		coverPath := filepath.Join(artDir, "old.jpg")
		_ = os.WriteFile(coverPath, m6612ValidJPEG(), 0o600)

		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
		mgr.setArtworkDir(artDir)
		callM66(t, r, "cast.discover", map[string]any{})

		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": m661ChromecastID,
			"track": map[string]any{
				"title":      "Old Daemon Track",
				"cover_path": coverPath,
				"codec":      "mp3",
				"stream_url": "http://127.0.0.1:17420/stream/yt/old",
			},
		}), "prepare")
		if !prep.Castable {
			t.Fatal("prepare failed on old daemon with empty art_path")
		}
		started := decodeM66[struct {
			Started bool `json:"started"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep.PrepareID,
			"device_udn":   m661ChromecastID,
			"position_ms":  0,
			"local_paused": true,
		}), "start")
		if !started.Started {
			t.Fatal("start failed on old daemon")
		}
		if imgs, exists := conn.Metadata()["images"]; exists && imgs != nil {
			t.Fatalf("old daemon empty art_path must omit images, got %+v", imgs)
		}
	})

	t.Run("tier2_reject_art_retries_once_without_art", func(t *testing.T) {
		t.Parallel()
		media := m66MediaServer(t, http.StatusOK)
		fake := &m6612FakeDaemon{
			fakeCastDaemon:    m66FakeDaemon(media.URL),
			rejectWhenArtSent: true,
		}
		artDir := t.TempDir()
		coverPath := filepath.Join(artDir, "retry.jpg")
		_ = os.WriteFile(coverPath, m6612ValidJPEG(), 0o600)

		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
		mgr.setArtworkDir(artDir)
		callM66(t, r, "cast.discover", map[string]any{})

		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": m661ChromecastID,
			"track": map[string]any{
				"title":      "Retry Track",
				"cover_path": coverPath,
				"stream_url": "http://127.0.0.1:17420/stream/yt/retry",
			},
		}), "prepare")
		if !prep.Castable {
			t.Fatal("prepare did not retry without art_bytes")
		}
		if len(fake.streamCalls) != 2 {
			t.Fatalf("RegisterCastStream calls = %d, want 2 (1 with art, 1 retry without)", len(fake.streamCalls))
		}
		if len(fake.streamCalls[1].GetArtBytes()) != 0 {
			t.Fatal("second retry call still carried art_bytes")
		}
	})

	t.Run("tier1_art_404_omits_broken_url_and_casts_audio", func(t *testing.T) {
		t.Parallel()
		mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/media/tr") {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer mediaSrv.Close()

		fake := m66FakeDaemon(mediaSrv.URL)
		fake.items[m66ContentID] = m66Item(t, m66ContentID, "No Art Track", "Artist")
		mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
		conn := chromecasttest.NewFakeConn()
		r, _, _, _ := m661Router(t, fake, nil, mdns, conn)
		callM66(t, r, "cast.discover", map[string]any{})

		prep := decodeM66[struct {
			Castable  bool   `json:"castable"`
			PrepareID string `json:"prepare_id"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"device_udn": m661ChromecastID,
			"track":      m66Track(),
		}), "prepare")
		if !prep.Castable {
			t.Fatal("tier1 prepare failed when /art/ returned 404")
		}
		started := decodeM66[struct {
			Started bool `json:"started"`
		}](t, callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep.PrepareID,
			"device_udn":   m661ChromecastID,
			"position_ms":  0,
			"local_paused": true,
		}), "start")
		if !started.Started {
			t.Fatal("tier1 start failed when /art/ returned 404")
		}
		if imgs, exists := conn.Metadata()["images"]; exists && imgs != nil {
			t.Fatalf("404 /art/ must omit images, got %+v", imgs)
		}
	})
}

func TestM66_12CastDiagnosticsRedactsURLsAndPaths(t *testing.T) {
	t.Parallel()
	media := m66MediaServer(t, http.StatusOK)
	baseFake := m66FakeDaemon(media.URL)
	baseFake.streamPath = "/cast/secretstreamtoken123"
	fake := &m6612FakeDaemon{
		fakeCastDaemon: baseFake,
		artPath:        "/cast-art/secretarttoken456",
	}
	artDir := t.TempDir()
	coverPath := filepath.Join(artDir, "super-secret-cover-filename.jpg")
	if err := os.WriteFile(coverPath, m6612ValidJPEG(), 0o600); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	dev := m661ChromecastDevice()
	dev.Name = "Secret Living Room TV"
	mdns := &fakeCastMDNS{devices: []cast.Device{dev}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, session, _ := m661Router(t, fake, nil, mdns, conn)
	mgr.setArtworkDir(artDir)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	store, err := config.NewSettingsStore(settingsPath)
	if err != nil {
		t.Fatalf("settings store: %v", err)
	}
	mgr.settings = store
	r.settingsStore = store

	// Discover and start a Tier 2 cast with cover art, then trigger a LOAD_FAILED code 104
	// so session diagnostics captures last_error_code & last_detailed_error_code.
	callM66(t, r, "cast.discover", map[string]any{})
	prep := decodeM66[struct {
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": dev.UDN,
		"track": map[string]any{
			"title":      "Diag Track",
			"cover_path": coverPath,
			"stream_url": "http://127.0.0.1:17420/stream/yt/secretstream",
		},
	}), "prepare")
	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prep.PrepareID,
		"device_udn":   dev.UDN,
		"position_ms":  0,
		"local_paused": true,
	})
	conn.LoadFailedCode = 104
	conn.LoadFailedReason = "MEDIA_ERROR"
	_ = session.Load(context.Background(), cast.StartRequest{
		Device:      dev,
		Track:       cast.Track{Title: "Failing Track"},
		MediaURL:    media.URL + "/cast/secretstreamtoken123",
		LocalPaused: true,
	})

	// 1. Check diagnostics.get (offline daemon client path still populates cast diagnostics).
	diagRaw := r.handleDiagnosticsGet(context.Background(), nil, nil)
	var diagEnv struct {
		OK   bool           `json:"ok"`
		Data DiagnosticsDTO `json:"data"`
	}
	if err := json.Unmarshal(diagRaw, &diagEnv); err != nil || !diagEnv.OK {
		t.Fatalf("diagnostics.get failed: %s", string(diagRaw))
	}
	if diagEnv.Data.Cast == nil {
		t.Fatal("diagnostics.get missing cast section")
	}
	if !diagEnv.Data.Cast.ChromecastEnabled || !diagEnv.Data.Cast.Supported {
		t.Fatalf("cast diag = %+v", diagEnv.Data.Cast)
	}
	if diagEnv.Data.Cast.Discovery.ChromecastCount != 1 {
		t.Fatalf("chromecast_count = %d, want 1", diagEnv.Data.Cast.Discovery.ChromecastCount)
	}
	if diagEnv.Data.Cast.MediaServer.DaemonPort <= 0 {
		t.Fatalf("daemon_port = %d, want > 0", diagEnv.Data.Cast.MediaServer.DaemonPort)
	}
	if diagEnv.Data.Cast.Session.LastDetailedErrorCode != 104 {
		t.Fatalf("last_detailed_error_code = %d, want 104", diagEnv.Data.Cast.Session.LastDetailedErrorCode)
	}
	if diagEnv.Data.Cast.Session.LastErrorCode == "" {
		t.Fatalf("last_error_code empty: %+v", diagEnv.Data.Cast.Session)
	}

	// 2. Check diagnostics.bundle.preview includes cast diagnostics and leaks zero sensitive strings.
	bundleRaw := r.handleDiagnosticsBundlePreview(store, nil)
	var bundleEnv struct {
		OK   bool                  `json:"ok"`
		Data bundlePreviewResponse `json:"data"`
	}
	if err := json.Unmarshal(bundleRaw, &bundleEnv); err != nil || !bundleEnv.OK {
		t.Fatalf("diagnostics.bundle.preview failed: %s", string(bundleRaw))
	}
	if !strings.Contains(bundleEnv.Data.Text, `"cast"`) {
		t.Fatalf("bundle preview missing cast section:\n%s", bundleEnv.Data.Text)
	}

	// Verify strict redaction across both diagnostics.get cast JSON and bundle preview text.
	castOnlyBytes, _ := json.Marshal(diagEnv.Data.Cast)
	for _, surface := range []struct {
		name string
		text string
	}{
		{"diagnostics.get.cast", string(castOnlyBytes)},
		{"diagnostics.bundle.preview", bundleEnv.Data.Text},
	} {
		for _, forbidden := range []string{
			"http://",
			"https://",
			"file://",
			"/cast/",
			"/cast-art/",
			"/client-cast/",
			"/client-art/",
			"/media/",
			"/art/",
			"secretstreamtoken123",
			"secretarttoken456",
			"super-secret-cover-filename",
			artDir,
			dev.UDN,
			dev.Name,
			dev.IP,
		} {
			if strings.Contains(surface.text, forbidden) {
				t.Fatalf("%s leaked forbidden substring %q:\n%s", surface.name, forbidden, surface.text)
			}
		}
	}
	_ = library.OfflineStatusPinned // keep package import parity if needed
}
