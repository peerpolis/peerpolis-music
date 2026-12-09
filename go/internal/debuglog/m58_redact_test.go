package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// UI M58: the cloud cache submission now carries torrent file scopes. The whole
// debrid family must stay fully redacted so a provider request never lands in a
// debug log or export.
func TestM58DebridScopeCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"debrid.cloud.submit", "debrid.cloud.list", "debrid.cloud.status"} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("%s must be sensitive", cmd)
		}
	}
}

func TestM58DebridScopePayloadsAreRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretAlbum = "Private Album Title"
	const secretFile = "Private/01 - Secret Track.flac"
	body := json.RawMessage(`{"info_hash":"` + strings.Repeat("a", 40) +
		`","album_title":"` + secretAlbum + `","files":[{"index":3,"path":"` + secretFile + `"}]}`)
	mgr.RecordCommand("debrid.cloud.submit", 4*time.Millisecond, true, "",
		body, map[string]any{
			"job":               map[string]any{"job_id": "j1", "album_title": secretAlbum},
			"scope":             "files",
			"scope_files_count": 1,
		})

	cmds := mgr.Commands(0)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	if cmds[0].RequestSummary != "[REDACTED PAYLOAD]" || cmds[0].ResponseSummary != "[REDACTED PAYLOAD]" {
		t.Fatalf("debrid cache submit must use full payload redaction, got req=%q resp=%q",
			cmds[0].RequestSummary, cmds[0].ResponseSummary)
	}

	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leak := range []string{secretAlbum, secretFile, "Secret Track"} {
		if strings.Contains(exp.SnapshotText, leak) {
			t.Fatalf("debug export leaked %q", leak)
		}
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{secretAlbum, secretFile, "Secret Track"} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("debug disk log leaked %q", leak)
			}
		}
	}
}
