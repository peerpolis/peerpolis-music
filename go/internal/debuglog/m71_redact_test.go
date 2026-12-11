package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestM71ContinuityCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"continuity.publish", "continuity.list", "continuity.continue", "continuity.setNeverAsk",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to be a sensitive command", cmd)
		}
	}
}

func TestM71ContinuityPayloadsAreFullyRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretDevice = "Laptop of Someone"
	const secretTitle = "Secret Continuity Title"
	const secretPath = "/home/secret/library/song.flac"
	const secretID = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	publishBody := json.RawMessage(`{"playing":true,"position_ms":91000,"current":{"title":"` + secretTitle + `","artist_name":"` + secretDevice + `","pieces_root":"` + secretID + `"}}`)
	mgr.RecordCommand("continuity.publish", 3*time.Millisecond, true, "", publishBody,
		map[string]any{"published": true, "queue_count": 1})

	listBody := json.RawMessage(`{"max_age_days":30}`)
	mgr.RecordCommand("continuity.list", 2*time.Millisecond, true, "", listBody,
		map[string]any{"devices": []map[string]any{{"device_name": secretDevice, "track": map[string]any{"title": secretTitle}}}})

	continueBody := json.RawMessage(`{"device_id":"dev-laptop"}`)
	mgr.RecordCommand("continuity.continue", 4*time.Millisecond, true, "", continueBody,
		map[string]any{"device_name": secretDevice, "session": map[string]any{"context_tracks": []map[string]any{{"title": secretTitle, "cover_path": secretPath}}}})

	cmds := mgr.Commands(0)
	if len(cmds) != 3 {
		t.Fatalf("expected 3 commands, got %d", len(cmds))
	}
	for _, command := range cmds {
		if command.RequestSummary != "[REDACTED PAYLOAD]" || command.ResponseSummary != "[REDACTED PAYLOAD]" {
			t.Fatalf("%s must use full payload redaction, got req=%q resp=%q",
				command.Command, command.RequestSummary, command.ResponseSummary)
		}
	}

	exported, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leak := range []string{secretTitle, secretDevice, secretPath, secretID} {
		if strings.Contains(exported.SnapshotText, leak) {
			t.Fatalf("debug export leaked %q", leak)
		}
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{secretTitle, secretDevice, secretPath} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("debug log leaked %q", leak)
			}
		}
	}
}
