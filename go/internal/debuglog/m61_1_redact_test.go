package debuglog

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// UI M61.1: transfers.list and transfers.peers now carry local album/artist
// identity alongside info hashes, so debug traces must redact them verbatim.
func TestM61_1TransferPayloadsAreRedacted(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"transfers.list", "transfers.peers"} {
		if !IsSensitiveCommand(command) {
			t.Fatalf("%s must be sensitive after UI M61.1", command)
		}
	}

	logPath := filepath.Join(t.TempDir(), "logs", "peerpolis-music-debug.log")
	mgr := NewManager(Options{Enabled: true, LogFilePath: logPath, CommandCapacity: 8})
	t.Cleanup(func() { _ = mgr.Close() })

	const secretTitle = "Private Seeded Album"
	const secretArtist = "Private Seeded Artist"
	const secretHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	mgr.RecordCommand("transfers.list", 2*time.Millisecond, true, "",
		json.RawMessage(`{"tab":"active"}`),
		map[string]any{"rows": []any{map[string]any{
			"title": secretTitle, "artist_name": secretArtist, "info_hash_v2_hex": secretHash,
		}}})
	mgr.RecordCommand("transfers.peers", time.Millisecond, true, "",
		json.RawMessage(`{"group_id":"grp","info_hash_v2_hex":"`+secretHash+`"}`),
		map[string]any{"peers": []any{}})

	commands := mgr.Commands(0)
	if len(commands) != 2 {
		t.Fatalf("commands = %d, want 2", len(commands))
	}
	for _, trace := range commands {
		if trace.RequestSummary != "[REDACTED PAYLOAD]" || trace.ResponseSummary != "[REDACTED PAYLOAD]" {
			t.Fatalf("%s not fully redacted: req=%q resp=%q",
				trace.Command, trace.RequestSummary, trace.ResponseSummary)
		}
	}
}
