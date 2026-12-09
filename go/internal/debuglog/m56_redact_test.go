package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestM56PlaybackStateCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"playback.state.get", "playback.state.save", "playback.state.clear",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to be a sensitive command", cmd)
		}
	}
}

func TestM56PlaybackStatePayloadsAreFullyRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretTitle = "Secret Session Title"
	const secretPath = "/home/secret/artwork/cover.jpg"
	body := json.RawMessage(`{"tracks_included":true,"state":{"schema_version":1,"queue_kind":"context",` +
		`"context_tracks":[{"title":"` + secretTitle + `","cover_path":"` + secretPath + `"}]}}`)
	mgr.RecordCommand("playback.state.save", 4*time.Millisecond, true, "", body,
		map[string]any{"saved": true, "context_count": 1, "state": map[string]any{"title": secretTitle}})
	mgr.RecordCommand("playback.state.get", time.Millisecond, true, "",
		json.RawMessage(`{}`),
		map[string]any{"present": true, "state": map[string]any{"title": secretTitle, "cover_path": secretPath}})

	cmds := mgr.Commands(0)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
	for _, c := range cmds {
		if c.RequestSummary != "[REDACTED PAYLOAD]" || c.ResponseSummary != "[REDACTED PAYLOAD]" {
			t.Fatalf("%s must use full payload redaction, got req=%q resp=%q",
				c.Command, c.RequestSummary, c.ResponseSummary)
		}
	}

	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leak := range []string{secretTitle, secretPath, "Secret Session"} {
		if strings.Contains(exp.SnapshotText, leak) {
			t.Fatalf("debug export leaked %q", leak)
		}
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{secretTitle, secretPath} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("debug disk log leaked %q", leak)
			}
		}
	}
}
