package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestM69ImportAndExportCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, command := range []string{
		"library.import.preview",
		"library.import.apply",
		"library.playlists.export",
		"library.playlists.exportSave",
	} {
		if !IsSensitiveCommand(command) {
			t.Fatalf("%s must be sensitive", command)
		}
	}
}

func TestM69ImportPayloadsAreRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretPath = "/home/secret/Takeout/Playlist1.json"
	const secretTrack = "Private Song"
	const secretArtist = "Private Artist"
	body := json.RawMessage(`{"local_path":"` + secretPath + `","entity":"playlists"}`)
	mgr.RecordCommand("library.import.apply", 3*time.Millisecond, true, "", body,
		map[string]any{
			"results": []any{
				map[string]any{"name": "Road Trip", "added": 2, "track": secretTrack, "artist": secretArtist},
			},
			"content": "#EXTM3U\n#EXTINF:1," + secretArtist + " - " + secretTrack + "\n",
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
	for _, leak := range []string{secretPath, secretTrack, secretArtist, "Playlist1"} {
		if strings.Contains(exp.SnapshotText, leak) {
			t.Fatalf("debug export leaked %q", leak)
		}
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		for _, leak := range []string{secretPath, secretTrack, secretArtist} {
			if strings.Contains(string(data), leak) {
				t.Fatalf("debug disk log leaked %q", leak)
			}
		}
	}
}

func TestM69ExportSavePayloadIsRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })
	const target = "/home/secret/Desktop/Road_Trip.m3u8"
	mgr.RecordCommand("library.playlists.exportSave", time.Millisecond, true, "",
		json.RawMessage(`{"playlist_id":"p1","path":"`+target+`"}`),
		map[string]any{"playlist_id": "p1", "filename": "Road_Trip.m3u8", "bytes": 10})
	cmds := mgr.Commands(0)
	if len(cmds) != 1 || cmds[0].RequestSummary != "[REDACTED PAYLOAD]" {
		t.Fatalf("exportSave request not redacted: %+v", cmds)
	}
	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if strings.Contains(exp.SnapshotText, target) || strings.Contains(exp.SnapshotText, "/home/secret") {
		t.Fatalf("debug export leaked the save path")
	}
}
