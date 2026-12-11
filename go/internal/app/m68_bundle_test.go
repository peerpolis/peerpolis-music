package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
)

func m68BundleDTO() *DiagnosticsDTO {
	return &DiagnosticsDTO{
		DaemonConnected:      true,
		NATReachability:      "reachable",
		InternetReachability: "reachable",
		PortMapping: PortMappingDTO{
			Enabled:    true,
			Mode:       "upnp",
			Protocol:   "tcp",
			State:      "mapped",
			ExternalIP: "203.0.113.9",
			Mappings:   []PortMappingEntryDTO{{InternalPort: 17421, ExternalPort: 17421}},
		},
		ConnectionsTotal: 3,
		ConnectionsLimit: 200,
		Connections: []ConnectionDTO{{
			PeerID: "peer-secret-id", PeerIDShort: "peer-sec", UserID: "user-secret-id",
			RemoteAddr: "10.0.0.5:54321", Transport: "tcp", Direction: "outbound",
		}},
		ConnectionSummary: ConnectionSummaryDTO{
			Total: 3, Inbound: 1, Outbound: 2, Relayed: 0,
			ByProtocol: []ProtocolConnectionCounterDTO{{Protocol: "tcp", Connections: 2}, {Protocol: "quic", Connections: 1}},
		},
		TrackersTotal:       1,
		TrackerStates:       []TrackerStateCountDTO{{State: "ok", Count: 1}},
		Trackers:            []TrackerDTO{{TrackerHost: "private.example", LastError: "passkey=SECRET-TRACKER"}},
		DHTRoutingTableSize: 120,
		DHTAvgLookupMS:      42.5,
		StreamCacheBytes:    2048,
		GroupPoolBytes:      4096,
		ActiveSwarms: []SwarmBottleneckDTO{{
			GroupID: "group-secret-id", InfoHashV2Hex: "abcdef0123456789", ActivePeers: 2,
			ConnectedSeeders: 1, UploadRateBps: 10, DownloadRateBps: 20,
		}},
		Debrid: &DebridDiagnosticsDTO{
			Enabled: true, Configured: true,
			Providers: []DebridProviderHealthDTO{{ProviderID: "provider-secret", Kind: "realdebrid", Name: "me@example.com", AccountLabel: "acct-secret", Reachable: true}},
		},
		YouTube: &YouTubeDiagnosticsDTO{Enabled: true, CapabilityState: "ready", ActiveJobs: 0, SearchFailuresTotal: 1},
	}
}

func m68BundleLogs() []debuglog.LogEntry {
	return []debuglog.LogEntry{
		{Seq: 1, Timestamp: "2026-12-11T14:59:00Z", Level: "WARN", Source: "qml", Component: "QML/Qt",
			Message: "failed to open /home/alice/Music/private.flac token=SECRET-LOG https://tracker.example/announce?passkey=SECRET-URL"},
		{Seq: 2, Timestamp: "2026-12-11T14:59:01Z", Level: "INFO", Source: "go", Component: "App", Message: "playback started"},
	}
}

type m68BundlePreview struct {
	Text        string `json:"text"`
	SHA256      string `json:"sha256"`
	Bytes       int    `json:"bytes"`
	DefaultPath string `json:"default_path"`
	Truncated   bool   `json:"truncated"`
}

func previewM68Bundle(t *testing.T, r *Router) m68BundlePreview {
	t.Helper()
	env := callM68(t, r, "diagnostics.bundle.preview", map[string]any{"client": map[string]any{
		"qt_version": "6.8.3", "os": "Ubuntu 24.04", "session": "wayland", "desktop": "GNOME", "package": "system",
	}})
	return decodeM68[m68BundlePreview](t, "diagnostics.bundle.preview", env)
}

func TestM68DiagnosticsBundleRedacted(t *testing.T) {
	t.Parallel()
	r, _ := startM68Router(t)
	r.desktopNow = m68FixedNow
	r.bundleDiagnosticsOverride = m68BundleDTO()
	r.bundleLogs = m68BundleLogs

	// Seed secrets in settings that must never reach the bundle.
	get := decodeM68[map[string]any](t, "settings.get", callM68(t, r, "settings.get", nil))
	_ = get
	if env := callM68(t, r, "settings.update", map[string]any{
		"metadata": map[string]any{"lastfm_api_key": "LASTFM-SECRET", "theaudiodb_api_key": "AUDIODB-SECRET"},
		"mirror":   map[string]any{"dir": "/home/alice/private-mirror"},
	}); !env.OK {
		t.Fatalf("settings.update: %s", env.Error)
	}

	preview := previewM68Bundle(t, r)
	if len(preview.SHA256) != 64 || !isLowerHex(preview.SHA256) {
		t.Fatalf("bad digest %q", preview.SHA256)
	}
	if preview.Bytes != len(preview.Text) || !strings.HasSuffix(preview.Text, "\n") {
		t.Fatalf("bytes=%d text=%d", preview.Bytes, len(preview.Text))
	}
	for _, secret := range []string{
		"peer-secret-id", "user-secret-id", "10.0.0.5", "203.0.113.9", "private.example",
		"group-secret-id", "abcdef0123456789", "me@example.com", "acct-secret", "provider-secret",
		"/home/alice", "SECRET-LOG", "SECRET-URL", "SECRET-TRACKER", "LASTFM-SECRET", "AUDIODB-SECRET",
		"private-mirror", "passkey", "tracker.example",
	} {
		if strings.Contains(preview.Text, secret) {
			t.Fatalf("bundle leaked %q:\n%s", secret, preview.Text)
		}
	}
	for _, marker := range []string{"[redacted-path]", "[redacted-ip]", "tracker-"} {
		if !strings.Contains(preview.Text, marker) {
			t.Fatalf("bundle is missing %q:\n%s", marker, preview.Text)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(preview.Text), &parsed); err != nil {
		t.Fatalf("bundle is not JSON: %v", err)
	}
	integrity, _ := parsed["integrity"].(map[string]any)
	if integrity["algorithm"] != "sha256" || integrity["digest"] != preview.SHA256 {
		t.Fatalf("integrity mismatch: %+v", integrity)
	}
	daemon, _ := parsed["daemon"].(map[string]any)
	connections, _ := daemon["connections"].(map[string]any)
	if _, ok := connections["connections"]; ok {
		t.Fatal("per-connection rows must not be present")
	}

	// Deterministic: same inputs and clock produce byte-identical output.
	second := previewM68Bundle(t, r)
	if second.Text != preview.Text || second.SHA256 != preview.SHA256 {
		t.Fatal("bundle is not deterministic for fixed inputs")
	}
}

func TestM68DiagnosticsBundleSizeCaps(t *testing.T) {
	t.Parallel()
	r, _ := startM68Router(t)
	r.desktopNow = m68FixedNow
	r.bundleDiagnosticsOverride = m68BundleDTO()
	message := strings.Repeat("x", 1000)
	logs := make([]debuglog.LogEntry, 0, 2000)
	for i := 0; i < 2000; i++ {
		logs = append(logs, debuglog.LogEntry{Seq: int64(i + 1), Timestamp: "2026-12-11T14:59:00Z", Level: "INFO", Source: "go", Component: "App", Message: message})
	}
	r.bundleLogs = func() []debuglog.LogEntry { return logs }
	preview := previewM68Bundle(t, r)
	if len(preview.Text) > bundleMaxBytes {
		t.Fatalf("bundle is %d bytes, cap is %d", len(preview.Text), bundleMaxBytes)
	}
	if !preview.Truncated {
		t.Fatal("expected truncated=true")
	}
	var parsed struct {
		Logs bundleLogs `json:"logs"`
	}
	if err := json.Unmarshal([]byte(preview.Text), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Logs.Included > bundleMaxLogEntries || parsed.Logs.Dropped == 0 {
		t.Fatalf("log caps not applied: %+v", parsed.Logs)
	}
	for _, entry := range parsed.Logs.Entries {
		if len([]rune(entry.Message)) > bundleMaxLogLineRunes {
			t.Fatalf("log line exceeds the rune cap: %d", len([]rune(entry.Message)))
		}
	}
}

func TestM68DiagnosticsBundlePathSafety(t *testing.T) {
	t.Parallel()
	r, base := startM68Router(t)
	r.desktopNow = m68FixedNow
	r.bundleDiagnosticsOverride = m68BundleDTO()
	r.bundleLogs = m68BundleLogs
	preview := previewM68Bundle(t, r)

	save := func(path string) m68Envelope {
		return callM68(t, r, "diagnostics.bundle.save", map[string]any{"sha256": preview.SHA256, "path": path})
	}
	if env := save("relative.json"); env.OK || env.Code != "unsafe_path" {
		t.Fatalf("relative path accepted: %+v", env)
	}
	if env := save(filepath.Join(base, "missing", "bundle.json")); env.OK || env.Code != "unsafe_path" {
		t.Fatalf("missing parent accepted: %+v", env)
	}
	target := filepath.Join(base, "target.json")
	if err := os.WriteFile(target, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if env := save(link); env.OK || env.Code != "unsafe_path" {
		t.Fatalf("symlink target accepted: %+v", env)
	}
	realDir := filepath.Join(base, "real-dir")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link-dir")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if env := save(filepath.Join(linkDir, "bundle.json")); env.OK || env.Code != "unsafe_path" {
		t.Fatalf("symlink parent accepted: %+v", env)
	}
	if env := save(filepath.Join(base, "bundle.json")); !env.OK {
		t.Fatalf("valid save failed: %s", env.Error)
	}
	written, err := os.ReadFile(filepath.Join(base, "bundle.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != preview.Text {
		t.Fatal("saved text differs from the preview")
	}
	info, err := os.Stat(filepath.Join(base, "bundle.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved file mode = %v, err=%v", info.Mode().Perm(), err)
	}

	if env := callM68(t, r, "diagnostics.bundle.save", map[string]any{"sha256": strings.Repeat("0", 64), "path": filepath.Join(base, "x.json")}); env.OK || env.Code != "preview_expired" {
		t.Fatalf("digest mismatch accepted: %+v", env)
	}
	r.desktopNow = func() time.Time { return m68FixedNow().Add(bundlePreviewTTL + time.Minute) }
	if env := save(filepath.Join(base, "later.json")); env.OK || env.Code != "preview_expired" {
		t.Fatalf("expired preview accepted: %+v", env)
	}
}

func TestM68BundlePreviewRequiresValidRequest(t *testing.T) {
	t.Parallel()
	r, _ := startM68Router(t)
	env := callM68(t, r, "diagnostics.bundle.preview", map[string]any{"client": "not-an-object"})
	if env.OK {
		t.Fatal("invalid client accepted")
	}
	if env := callM68(t, r, "diagnostics.bundle.save", map[string]any{"sha256": "zz"}); env.OK {
		t.Fatal("invalid digest accepted")
	}
}
