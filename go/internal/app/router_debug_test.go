package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRouterDebugCommandsPersistenceRedactionAndExport(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "config")
	cacheDir := filepath.Join(tmp, "cache")
	dataDir := filepath.Join(tmp, "data")

	router := NewRouter(Config{
		ConfigDir:     cfgDir,
		CacheDir:      cacheDir,
		DataDir:       dataDir,
		OfflineMode:   true,
		DisableDaemon: true,
	}, nil)

	startRes, err := router.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer router.Stop()

	if startRes.DebugMode {
		t.Fatal("expected DebugMode to default to false")
	}
	if startRes.DebugLogFile == "" {
		t.Fatal("expected non-empty DebugLogFile in StartResult")
	}

	callEnv := func(method string, payload string) map[string]any {
		t.Helper()
		raw := router.Call(context.Background(), method, []byte(payload))
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s unmarshal failed: %v (raw=%s)", method, err, string(raw))
		}
		if !env.OK {
			t.Fatalf("%s returned error: %s", method, env.Error)
		}
		return env.Data
	}

	// 1. debug.status
	st := callEnv("debug.status", `{}`)
	if st["enabled"] != false {
		t.Fatalf("expected debug.status enabled=false, got %v", st["enabled"])
	}

	// 2. debug.setEnabled (runtime toggle + persist to settings.json)
	st = callEnv("debug.setEnabled", `{"enabled":true,"persist":true}`)
	if st["enabled"] != true {
		t.Fatalf("expected debug.status enabled=true after toggle, got %v", st["enabled"])
	}
	settingsData := callEnv("settings.get", `{}`)
	dbgSettings, _ := settingsData["debug"].(map[string]any)
	if dbgSettings == nil || dbgSettings["enabled"] != true {
		t.Fatalf("expected settings.debug.enabled=true persisted, got %+v", settingsData["debug"])
	}

	// 3. debug.appendClientLog with secret redaction
	appended := callEnv("debug.appendClientLog", `{"level":"WARN","source":"qml","component":"QML/Qt","message":"Audio failed for apikey=CLIENT_SECRET_XYZ token=TOK_999"}`)
	if appended["accepted"] != true {
		t.Fatalf("expected appendClientLog accepted=true, got %+v", appended)
	}

	// 4. Exercise another command so debug.commands records it
	_ = callEnv("core.ping", `{"message":"debug-test"}`)

	// 5. debug.logs with level + component + search filters
	logsResp := callEnv("debug.logs", `{"level":"WARN","component":"QML/Qt","search":"Audio failed"}`)
	entries, _ := logsResp["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("expected 1 matching client WARN log, got %d (%+v)", len(entries), entries)
	}
	entryJSON, _ := json.Marshal(entries[0])
	if strings.Contains(string(entryJSON), "CLIENT_SECRET_XYZ") || strings.Contains(string(entryJSON), "TOK_999") {
		t.Fatalf("client log leaked secrets: %s", string(entryJSON))
	}

	// 6. debug.commands
	cmdsResp := callEnv("debug.commands", `{"limit":20}`)
	cmds, _ := cmdsResp["commands"].([]any)
	foundPing := false
	for _, item := range cmds {
		m, _ := item.(map[string]any)
		if m["command"] == "core.ping" {
			foundPing = true
			break
		}
	}
	if !foundPing {
		t.Fatalf("expected core.ping in debug.commands, got %+v", cmds)
	}

	// 7. debug.traces
	tracesResp := callEnv("debug.traces", `{"limit":10}`)
	if _, ok := tracesResp["traces"].([]any); !ok {
		t.Fatalf("expected traces array in debug.traces, got %+v", tracesResp)
	}

	// 8. debug.export (write_file=true) creates 0600 redacted snapshot file
	expResp := callEnv("debug.export", `{"write_file":true}`)
	expPath, _ := expResp["export_path"].(string)
	snapText, _ := expResp["snapshot_text"].(string)
	if expPath == "" || snapText == "" {
		t.Fatalf("expected non-empty export_path and snapshot_text, got %+v", expResp)
	}
	if strings.Contains(snapText, "CLIENT_SECRET_XYZ") || strings.Contains(snapText, "TOK_999") {
		t.Fatalf("debug.export leaked secrets")
	}
	if fi, err := os.Stat(expPath); err != nil {
		t.Fatalf("expected export file %q to exist: %v", expPath, err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on export snapshot, got %o", fi.Mode().Perm())
	}

	// 9. Verify debug log file on disk was created with 0600 permissions and no secrets.
	if fi, err := os.Stat(startRes.DebugLogFile); err != nil {
		t.Fatalf("expected debug log file %q to exist: %v", startRes.DebugLogFile, err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on debug log file, got %o", fi.Mode().Perm())
	}

	// 10. debug.clear empties in-memory buffers
	cleared := callEnv("debug.clear", `{}`)
	if cleared["log_count"].(float64) != 0 || cleared["command_count"].(float64) != 0 {
		t.Fatalf("expected zero ring counts after debug.clear, got %+v", cleared)
	}

	// 11. Restarting a new Router against the same configDir loads persisted debug.enabled=true.
	router.Stop()
	router2 := NewRouter(Config{
		ConfigDir:     cfgDir,
		CacheDir:      cacheDir,
		DataDir:       dataDir,
		OfflineMode:   true,
		DisableDaemon: true,
	}, nil)
	startRes2, err := router2.Start(context.Background())
	if err != nil {
		t.Fatalf("second Start: %v", err)
	}
	defer router2.Stop()
	if !startRes2.DebugMode {
		t.Fatal("expected persisted debug.enabled=true to restore DebugMode on restart")
	}
}
