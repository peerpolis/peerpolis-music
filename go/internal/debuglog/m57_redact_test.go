package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestM57ImportCommandIsSensitive(t *testing.T) {
	t.Parallel()
	if !IsSensitiveCommand("library.playlists.import") {
		t.Fatal("library.playlists.import must be sensitive")
	}
	if !IsSensitiveCommand("library.playlists.import.preview") {
		t.Fatal("the whole library.playlists.import family must be sensitive")
	}
	if !IsSensitiveKey("local_path") {
		t.Fatal("local_path must stay a sensitive key")
	}
}

func TestM57ImportPayloadsAreRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretPath = "/home/secret/Music/private-set.m3u8"
	const secretTitle = "Private Set Title"
	const secretArtist = "Private Artist"
	body := json.RawMessage(`{"local_path":"` + secretPath + `","name":"Private Set","dry_run":true}`)
	mgr.RecordCommand("library.playlists.import", 3*time.Millisecond, true, "", body,
		map[string]any{
			"suggested_name": "Private Set",
			"entries": []any{
				map[string]any{"title": secretTitle, "artist": secretArtist},
			},
		})

	cmds := mgr.Commands(0)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	if cmds[0].RequestSummary != "[REDACTED PAYLOAD]" || cmds[0].ResponseSummary != "[REDACTED PAYLOAD]" {
		t.Fatalf("import must use full payload redaction, got req=%q resp=%q",
			cmds[0].RequestSummary, cmds[0].ResponseSummary)
	}

	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, leak := range []string{secretPath, secretTitle, secretArtist, "private-set"} {
		if strings.Contains(exp.SnapshotText, leak) {
			t.Fatalf("debug export leaked %q", leak)
		}
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{secretPath, secretTitle, secretArtist} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("debug disk log leaked %q", leak)
			}
		}
	}
}
