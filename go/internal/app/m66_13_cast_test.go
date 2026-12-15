package app

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestM66_13ColdTVLaunchWithinExtendedBudget(t *testing.T) {
	t.Parallel()

	if castConnectTimeout < 30*time.Second {
		t.Fatalf("castConnectTimeout = %v, want >= 30s for cold TV launch", castConnectTimeout)
	}
	if castChromecastStartTimeout < 45*time.Second {
		t.Fatalf("castChromecastStartTimeout = %v, want >= 45s for cold TV start", castChromecastStartTimeout)
	}
	if castChromecastWarmStartTimeout < 25*time.Second {
		t.Fatalf("castChromecastWarmStartTimeout = %v, want >= 25s for warm TV start", castChromecastWarmStartTimeout)
	}

	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	conn.DialFailCount = 1
	conn.LaunchDelay = 100 * time.Millisecond
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
	mgr.chrome.(*chromecast.Session).SetTimeouts(80*time.Millisecond, 250*time.Millisecond)

	callM66(t, r, "cast.discover", map[string]any{})
	prep := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": m661ChromecastID,
		"track": map[string]any{
			"title":          "Cold TV Song",
			"artist_name":    "Artist",
			"album_title":    "Album",
			"duration_ms":    240000,
			"recording_mbid": "mbid-cold-tv",
			"stream_url":     "http://127.0.0.1:17420/stream/cold-tv",
		},
	}), "prepare cold tv")
	if !prep.Castable {
		t.Fatalf("prepare failed: %+v", prep)
	}

	rawStart := callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prep.PrepareID,
		"device_udn":   m661ChromecastID,
		"position_ms":  5000,
		"local_paused": true,
	})
	started := decodeM66[struct {
		Started    bool   `json:"started"`
		DeviceName string `json:"device_name"`
		PositionMS int64  `json:"position_ms"`
		DurationMS int64  `json:"duration_ms"`
		Transport  string `json:"transport"`
		Code       string `json:"code"`
	}](t, rawStart, "start cold tv")
	if !started.Started {
		t.Fatalf("cold TV start failed: %+v", started)
	}
	if started.DurationMS <= 0 {
		t.Fatalf("cast.start response missing duration_ms: %+v", started)
	}
	if started.Transport == "" {
		t.Fatalf("cast.start response missing transport: %+v", started)
	}
}

func TestM66_13CastLogsLifecycleAndRedactsSecrets(t *testing.T) {
	t.Parallel()

	artDir := t.TempDir()
	secretCover := filepath.Join(artDir, "super-secret-album-art-name.jpg")
	if err := os.WriteFile(secretCover, m6612ValidJPEG(), 0o600); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	logBuf := &syncLogBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	media := m66MediaServer(t, http.StatusOK)
	fake := &m6612FakeDaemon{
		fakeCastDaemon: m66FakeDaemon(media.URL),
		artPath:        "/cast-art/secret-art-token-999",
	}
	fake.streamPath = "/cast/secret-stream-token-888"
	fake.resolveErr = context.DeadlineExceeded
	fake.manifestErr = context.DeadlineExceeded

	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()

	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
	mgr.logger = logger
	mgr.chrome.(*chromecast.Session).SetLogger(logger)
	mgr.setArtworkDir(artDir)

	callM66(t, r, "cast.discover", map[string]any{})
	callM66(t, r, "cast.connect", map[string]any{"device_udn": m661ChromecastID})

	prep := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": m661ChromecastID,
		"track": map[string]any{
			"title":       "Log Test Track",
			"artist_name": "Artist",
			"album_title": "Album",
			"cover_path":  secretCover,
			"duration_ms": 210000,
			"stream_url":  "http://127.0.0.1:17420/stream/secret-local-token-777",
			"codec":       "flac",
		},
	}), "prepare log test")
	if !prep.Castable {
		t.Fatalf("prepare failed")
	}

	callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prep.PrepareID,
		"device_udn":   m661ChromecastID,
		"position_ms":  0,
		"local_paused": true,
	})
	callM66(t, r, "cast.transport", map[string]any{"action": "pause"})
	callM66(t, r, "cast.stop", map[string]any{"reason": "user"})

	// Also exercise a LOAD_FAILED error path and confirm it is logged without leaks.
	conn.LoadFailedCode = 104
	prep2 := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"device_udn": m661ChromecastID,
		"track": map[string]any{
			"title":       "Fail Track",
			"artist_name": "Artist",
			"duration_ms": 180000,
			"stream_url":  "http://127.0.0.1:17420/stream/secret-local-token-666",
		},
	}), "prepare fail track")
	if prep2.Castable {
		_ = callM66(t, r, "cast.start", map[string]any{
			"prepare_id":   prep2.PrepareID,
			"device_udn":   m661ChromecastID,
			"position_ms":  0,
			"local_paused": true,
		})
	}

	logs := logBuf.String()
	for _, want := range []string{
		"cast.connect",
		"cast.prepare",
		"cast.start",
		"cast.transport",
		"cast.stop",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected structured cast log containing %q; got logs:\n%s", want, logs)
		}
	}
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
		"secret-art-token",
		"secret-stream-token",
		"secret-local-token",
		"super-secret-album-art-name",
		artDir,
		prep.PrepareID,
	} {
		if forbidden != "" && strings.Contains(logs, forbidden) {
			t.Fatalf("cast logs leaked sensitive value %q:\n%s", forbidden, logs)
		}
	}
}
