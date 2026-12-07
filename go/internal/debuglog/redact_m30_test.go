package debuglog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSearchHistoryCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"search.history.list", "search.history.record", "search.history.remove",
		"search.history.clear", "search.history.setEnabled", "catalog.search",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to be a sensitive command", cmd)
		}
	}
}

func TestSearchHistoryPayloadsAreFullyRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 16})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretQuery = "Björk secret query"
	mgr.RecordCommand("search.history.record", 2*time.Millisecond, true, "",
		json.RawMessage(`{"query":"`+secretQuery+`","generation":3}`),
		map[string]any{"recorded": true, "entry": map[string]any{"query": secretQuery}, "generation": 4})
	mgr.RecordCommand("search.history.list", time.Millisecond, true, "",
		json.RawMessage(`{}`),
		map[string]any{"entries": []any{map[string]any{"query": secretQuery}}})

	cmds := mgr.Commands(0)
	if len(cmds) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(cmds))
	}
	for _, c := range cmds {
		if c.RequestSummary != "[REDACTED PAYLOAD]" || c.ResponseSummary != "[REDACTED PAYLOAD]" {
			t.Fatalf("%s must use full payload redaction, got req=%q resp=%q",
				c.Command, c.RequestSummary, c.ResponseSummary)
		}
		if strings.Contains(c.RequestSummary, secretQuery) || strings.Contains(c.ResponseSummary, secretQuery) {
			t.Fatalf("%s leaked the query", c.Command)
		}
	}

	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if strings.Contains(exp.SnapshotText, secretQuery) || strings.Contains(exp.SnapshotText, "Björk") {
		t.Fatal("debug export leaked a recent-search query")
	}
	if data, readErr := os.ReadFile(logPath); readErr == nil {
		if strings.Contains(string(data), secretQuery) || strings.Contains(string(data), "Björk") {
			t.Fatal("debug disk log leaked a recent-search query")
		}
	}
}

func TestCatalogSearchPayloadIsRedacted(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretQuery = "Nirvana Nevermind secret"
	mgr.RecordCommand("catalog.search", 3*time.Millisecond, true, "",
		json.RawMessage(`{"q":"`+secretQuery+`"}`),
		map[string]any{"tracks": []any{map[string]any{"title": secretQuery}}})

	cmds := mgr.Commands(0)
	if len(cmds) != 1 {
		t.Fatalf("expected 1 command, got %d", len(cmds))
	}
	if cmds[0].RequestSummary != "[REDACTED PAYLOAD]" || cmds[0].ResponseSummary != "[REDACTED PAYLOAD]" {
		t.Fatalf("catalog.search must be fully redacted, got req=%q resp=%q",
			cmds[0].RequestSummary, cmds[0].ResponseSummary)
	}
	exp, err := mgr.Export(false)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if strings.Contains(exp.SnapshotText, secretQuery) {
		t.Fatal("debug export leaked catalog.search query text")
	}
}
