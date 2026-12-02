package debuglog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecretRedaction(t *testing.T) {
	t.Parallel()

	rawURL := "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api?t=search&q=Nirvana+Nevermind&apikey=SUPER_SECRET_KEY_123&token=tok999"
	cleanURL := SanitizeURL(rawURL)
	if strings.Contains(cleanURL, "SUPER_SECRET_KEY_123") || strings.Contains(cleanURL, "tok999") {
		t.Fatalf("SanitizeURL leaked secret: %q", cleanURL)
	}
	if !strings.Contains(cleanURL, "Nirvana") {
		t.Fatalf("SanitizeURL stripped search query unexpectedly: %q", cleanURL)
	}

	rawText := `{"jackett_apikey":"jk_secret_88","mnemonic":"alpha beta gamma delta","password":"hunter2","pairing_uri":"peerpolis://pair?code=abc123&secret=xyz","share":"pp-share-abcdefgh123456"}`
	cleanText := SanitizeText(rawText)
	for _, secret := range []string{"jk_secret_88", "alpha beta gamma delta", "hunter2", "code=abc123", "pp-share-abcdefgh123456"} {
		if strings.Contains(cleanText, secret) {
			t.Fatalf("SanitizeText leaked %q in %q", secret, cleanText)
		}
	}

	rawJSON := []byte(`{"apikey":"k1","nested":{"jackett_apikey":"k2","token":"t3","safe":"ok"},"shares":["s1","s2"]}`)
	cleanJSON := SanitizeJSONBytes(rawJSON, 500)
	for _, secret := range []string{"k1", "k2", "t3", "s1", "s2"} {
		if strings.Contains(cleanJSON, secret) {
			t.Fatalf("SanitizeJSONBytes leaked %q in %q", secret, cleanJSON)
		}
	}
	if !strings.Contains(cleanJSON, `"safe":"ok"`) {
		t.Fatalf("SanitizeJSONBytes unexpectedly modified safe field: %q", cleanJSON)
	}
}

func TestManagerRingBuffersRedactionAndRotation(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "logs", "peerpolis-music-debug.log")
	var stderrBuf bytes.Buffer
	var extraBuf bytes.Buffer

	mgr := NewManager(Options{
		Enabled:          true,
		LogFilePath:      logPath,
		MaxFileSizeBytes: 512, // small threshold to test rotation
		LogCapacity:      5,
		CommandCapacity:  3,
		TraceCapacity:    2,
		Stderr:           &stderrBuf,
		ExtraHandler:     slog.NewTextHandler(&extraBuf, &slog.HandlerOptions{Level: slog.LevelDebug}),
	})
	t.Cleanup(func() { _ = mgr.Close() })

	logger := mgr.Logger()
	for i := 0; i < 12; i++ {
		logger.Debug("torznab query executed",
			"idx", i,
			"apikey", "LEAK_API_KEY_999",
			"mnemonic", "secret twelve words here",
			"url", "http://127.0.0.1:9117/api?t=search&apikey=URL_SECRET_777&q=Nirvana",
		)
	}

	// Verify ring buffer bound (capacity 5).
	logs := mgr.Logs(LogFilter{})
	if len(logs) != 5 {
		t.Fatalf("expected 5 buffered logs, got %d", len(logs))
	}
	for _, entry := range logs {
		raw, _ := json.Marshal(entry)
		s := string(raw)
		for _, leak := range []string{"LEAK_API_KEY_999", "secret twelve words here", "URL_SECRET_777"} {
			if strings.Contains(s, leak) {
				t.Fatalf("log entry leaked secret %q: %s", leak, s)
			}
		}
	}

	// Verify extra handler received redacted records only.
	for _, leak := range []string{"LEAK_API_KEY_999", "secret twelve words here", "URL_SECRET_777"} {
		if strings.Contains(extraBuf.String(), leak) {
			t.Fatalf("extra handler leaked secret %q: %s", leak, extraBuf.String())
		}
	}

	// Verify file exists with 0600 permissions, rotated to .1, and contains no secrets.
	fi, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat debug log file: %v", err)
	}
	if mode := fi.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected 0600 permissions on log file, got %o", mode)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated backup file %s.1 to exist: %v", logPath, err)
	}
	diskData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	backupData, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("read backup log file: %v", err)
	}
	combinedDisk := string(diskData) + "\n" + string(backupData)
	for _, leak := range []string{"LEAK_API_KEY_999", "secret twelve words here", "URL_SECRET_777"} {
		if strings.Contains(combinedDisk, leak) {
			t.Fatalf("disk log file leaked secret %q", leak)
		}
	}

	// Verify command ring buffer bound (capacity 3) and identity redaction.
	for i := 0; i < 5; i++ {
		mgr.RecordCommand(fmt.Sprintf("catalog.search.%d", i), 12*time.Millisecond, true, "", json.RawMessage(`{"q":"nirvana","token":"tok_secret"}`), map[string]any{"count": i})
	}
	mgr.RecordCommand("identity.create", 5*time.Millisecond, true, "", json.RawMessage(`{"passphrase":"super-secret-passphrase"}`), map[string]any{"mnemonic": "word1 word2 word3"})
	cmds := mgr.Commands(0)
	if len(cmds) != 3 {
		t.Fatalf("expected 3 buffered commands, got %d", len(cmds))
	}
	if cmds[0].Command != "identity.create" {
		t.Fatalf("expected newest command first (identity.create), got %q", cmds[0].Command)
	}
	if strings.Contains(cmds[0].RequestSummary+cmds[0].ResponseSummary, "super-secret-passphrase") ||
		strings.Contains(cmds[0].RequestSummary+cmds[0].ResponseSummary, "word1 word2 word3") {
		t.Fatalf("identity command leaked secrets: req=%q resp=%q", cmds[0].RequestSummary, cmds[0].ResponseSummary)
	}

	// Verify trace ring buffer bound (capacity 2) and URL sanitization.
	for i := 0; i < 4; i++ {
		mgr.RecordTrace(ResolverTrace{
			ID:      fmt.Sprintf("tr-%d", i),
			Artist:  "Nirvana",
			Title:   "Smells Like Teen Spirit",
			Trigger: "resolve",
			QuerySteps: []ResolverQueryStep{{
				AddonName: "Local Jackett",
				URL:       "http://127.0.0.1:9117/api?t=search&q=Nirvana&apikey=TRACE_KEY_555",
			}},
			FinalOutcome: "ok",
		})
	}
	traces := mgr.Traces(0)
	if len(traces) != 2 {
		t.Fatalf("expected 2 buffered traces, got %d", len(traces))
	}
	if strings.Contains(traces[0].QuerySteps[0].URL, "TRACE_KEY_555") {
		t.Fatalf("trace URL leaked apikey: %q", traces[0].QuerySteps[0].URL)
	}

	// Verify export writes 0600 snapshot file cleanly.
	exp, err := mgr.Export(true)
	if err != nil {
		t.Fatalf("Export(true): %v", err)
	}
	if exp.ExportPath == "" {
		t.Fatal("expected non-empty ExportPath")
	}
	expInfo, err := os.Stat(exp.ExportPath)
	if err != nil {
		t.Fatalf("stat export file: %v", err)
	}
	if mode := expInfo.Mode().Perm(); mode != 0o600 {
		t.Fatalf("expected 0600 permissions on snapshot file, got %o", mode)
	}
	if strings.Contains(exp.SnapshotText, "TRACE_KEY_555") || strings.Contains(exp.SnapshotText, "LEAK_API_KEY_999") {
		t.Fatalf("snapshot leaked secrets")
	}

	// Verify Clear empties in-memory rings.
	mgr.Clear()
	st := mgr.Status()
	if st.LogCount != 0 || st.CommandCount != 0 || st.TraceCount != 0 {
		t.Fatalf("expected zero counts after Clear, got %+v", st)
	}
}
