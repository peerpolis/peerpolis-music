package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrackerCommandsAreSensitive(t *testing.T) {
	t.Parallel()

	for _, cmd := range []string{
		"trackers.list", "trackers.add", "trackers.remove", "trackers.toggle",
		"trackers.scan", "trackers.enableAll", "trackers.import", "trackers.usage",
		"clipboard.tracker",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to be a sensitive command", cmd)
		}
	}
	for _, cmd := range []string{"clipboard.track", "stream.openCandidate", "catalog.artist"} {
		if IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to stay non-sensitive for tracker redaction", cmd)
		}
	}

	for _, key := range []string{"tracker_url", "tracker_urls", "TRACKER_URL", "trackers"} {
		if !IsSensitiveKey(key) {
			t.Fatalf("expected key %q to be sensitive", key)
		}
	}
}

func TestTrackerCommandPayloadsAreFullyRedacted(t *testing.T) {
	t.Parallel()

	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{
		Enabled:         true,
		LogFilePath:     logPath,
		CommandCapacity: 16,
	})
	t.Cleanup(func() { _ = mgr.Close() })

	secretURL := "https://user:SUPERSECRET@tracker.invalid/announce/PASSKEY?pid=QUERYSECRET"
	reqRaw := json.RawMessage(`{"url":"` + secretURL + `","enabled":true}`)
	resp := map[string]any{
		"tracker": map[string]any{"url": secretURL, "display_url": "tracker.invalid", "host": "tracker.invalid"},
		"created": true,
	}

	mgr.RecordCommand("trackers.add", 4*time.Millisecond, true, "", reqRaw, resp)
	mgr.RecordCommand("trackers.list", 2*time.Millisecond, true, "", json.RawMessage(`{}`), resp)
	mgr.RecordCommand("clipboard.tracker", 1*time.Millisecond, true, "", json.RawMessage(`{"id":"abc"}`), map[string]any{"text": secretURL, "label": "tracker URL"})
	mgr.RecordCommand("trackers.import", 3*time.Millisecond, false, "The tracker request is invalid.", json.RawMessage(`{"text":"`+secretURL+`"}`), nil)

	cmds := mgr.Commands(0)
	if len(cmds) != 4 {
		t.Fatalf("expected 4 recorded commands, got %d", len(cmds))
	}
	for _, c := range cmds {
		if c.RequestSummary != "[REDACTED PAYLOAD]" || c.ResponseSummary != "[REDACTED PAYLOAD]" {
			t.Fatalf("%s must use full payload redaction, got req=%q resp=%q", c.Command, c.RequestSummary, c.ResponseSummary)
		}
		for _, leak := range []string{"SUPERSECRET", "PASSKEY", "QUERYSECRET", "tracker.invalid", "/announce"} {
			if strings.Contains(c.RequestSummary, leak) || strings.Contains(c.ResponseSummary, leak) {
				t.Fatalf("%s leaked %q: req=%q resp=%q", c.Command, leak, c.RequestSummary, c.ResponseSummary)
			}
		}
	}

	// Non-sensitive commands still get sanitized summaries rather than a blanket
	// "[REDACTED PAYLOAD]" so the RPC view stays useful.
	mgr.RecordCommand("catalog.artist", time.Millisecond, true, "", json.RawMessage(`{"mbid":"abc"}`), map[string]any{"name": "Artist"})
	artist := mgr.Commands(1)[0]
	if artist.Command != "catalog.artist" {
		t.Fatalf("expected catalog.artist newest, got %q", artist.Command)
	}
	if artist.RequestSummary == "[REDACTED PAYLOAD]" {
		t.Fatal("non-sensitive command should keep a sanitized summary")
	}

	// The export snapshot is Debug Mode's shareable artifact: it must not leak
	// tracker request/response payloads either.
	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leak := range []string{"SUPERSECRET", "PASSKEY", "QUERYSECRET", "tracker.invalid"} {
		if strings.Contains(exp.SnapshotText, leak) {
			t.Fatalf("export snapshot leaked %q", leak)
		}
	}

	// Disk log lines are command-only, but verify the URL never reaches them.
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{"SUPERSECRET", "PASSKEY", "tracker.invalid"} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("disk log leaked %q", leak)
			}
		}
	}
}
