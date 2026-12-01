package resolvers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

// TestHelperProcess acts as a hermetic local search plugin executable re-invoked via os.Args[0].
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}

	mode := "ok"
	for i, arg := range os.Args {
		if arg == "--" && i+1 < len(os.Args) {
			mode = os.Args[i+1]
			break
		}
	}

	switch mode {
	case "ok":
		rawIn, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintln(os.Stderr, "read stdin failed:", err)
			os.Exit(2)
		}
		var q SubprocessPluginQuery
		if err := json.Unmarshal(rawIn, &q); err != nil {
			fmt.Fprintln(os.Stderr, "decode query failed:", err)
			os.Exit(3)
		}
		out := []map[string]any{
			{
				"title":        fmt.Sprintf("%s - %s (FLAC)", q.Artist, q.Title),
				"info_hash":    "cccccccccccccccccccccccccccccccccccccccc",
				"codec":        "FLAC",
				"seeders":      27,
				"leechers":     2,
				"size_bytes":   35000000,
				"file_index":   1,
				"file_name":    "02 - " + q.Title + ".flac",
				"bitrate_kbps": 960,
			},
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "simulated upstream plugin failure")
		os.Exit(1)
	case "badjson":
		fmt.Fprint(os.Stdout, "{not-valid-json")
		os.Exit(0)
	case "sleep":
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "oversized":
		fmt.Fprint(os.Stdout, strings.Repeat("A", 4096))
		os.Exit(0)
	default:
		os.Exit(4)
	}
}

func setupHelperPlugin(t *testing.T, pluginsRoot, id, mode string, timeoutMS int) library.SubprocessPluginRecord {
	t.Helper()
	pluginDir := filepath.Join(pluginsRoot, id)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("mkdir plugin dir: %v", err)
	}
	binLink := filepath.Join(pluginDir, "helper-plugin")
	if err := os.Symlink(os.Args[0], binLink); err != nil {
		t.Fatalf("symlink test binary: %v", err)
	}
	manifest := SubprocessPluginManifest{
		ID:          id,
		Name:        "Helper Plugin " + mode,
		Version:     "1.0.0",
		Description: "Hermetic test plugin",
		Executable:  "helper-plugin",
		Args:        []string{"-test.run=^TestHelperProcess$", "--", mode},
		TimeoutMS:   timeoutMS,
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), raw, 0o600); err != nil {
		t.Fatalf("write plugin.json: %v", err)
	}
	return library.SubprocessPluginRecord{
		ID:            id,
		Name:          manifest.Name,
		Version:       manifest.Version,
		PluginDir:     pluginDir,
		Executable:    manifest.Executable,
		Args:          manifest.Args,
		TimeoutMS:     timeoutMS,
		PriorityOrder: 3,
		Enabled:       true,
		Available:     true,
	}
}

func TestScanSubprocessPluginsValidAndSecurityRejections(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	setupHelperPlugin(t, root, "good-plugin", "ok", 5000)

	// Plugin with path traversal executable must be rejected into warnings.
	badDir := filepath.Join(root, "evil-traversal")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatalf("mkdir bad plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "plugin.json"), []byte(`{"id":"evil","name":"Evil","executable":"../../bin/sh"}`), 0o600); err != nil {
		t.Fatalf("write evil manifest: %v", err)
	}

	// Plugin with absolute executable path must be rejected into warnings.
	absDir := filepath.Join(root, "evil-abs")
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		t.Fatalf("mkdir abs plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(absDir, "plugin.json"), []byte(`{"id":"evil-abs","name":"EvilAbs","executable":"/bin/sh"}`), 0o600); err != nil {
		t.Fatalf("write abs manifest: %v", err)
	}

	records, warnings, err := ScanSubprocessPlugins(root)
	if err != nil {
		t.Fatalf("ScanSubprocessPlugins failed: %v", err)
	}
	if len(records) != 1 || records[0].ID != "good-plugin" {
		t.Fatalf("expected 1 valid scanned plugin, got %+v", records)
	}
	if len(warnings) != 2 {
		t.Fatalf("expected 2 security warnings for bad manifests, got %v", warnings)
	}
}

func TestSubprocessPluginExecutionErrorsAndTimeoutKill(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	track := metadata.TrackMeta{
		RecordingMBID: "rec-sub-1",
		Title:         "Aerodynamic",
		ArtistName:    "Daft Punk",
		AlbumTitle:    "Discovery",
		TrackNumber:   2,
	}

	// 1. Valid JSON stdin -> stdout
	okRec := setupHelperPlugin(t, root, "ok-plugin", "ok", 5000)
	okRes := NewSubprocessPluginResolver(okRec).WithExtraEnv("GO_WANT_HELPER_PROCESS=1")
	cands, err := okRes.Resolve(context.Background(), track, ResolveOptions{QualityProfile: QualityLossless})
	if err != nil || len(cands) != 1 {
		t.Fatalf("valid subprocess plugin failed: cands=%+v err=%v", cands, err)
	}
	if cands[0].InfoHash != "cccccccccccccccccccccccccccccccccccccccc" || cands[0].Seeders != 27 || cands[0].FileIndex == nil || *cands[0].FileIndex != 1 || !strings.Contains(cands[0].ReleaseTitle, "Aerodynamic") {
		t.Fatalf("unexpected subprocess candidate: %+v", cands[0])
	}

	// 2. Non-zero exit isolated with stderr message
	failRec := setupHelperPlugin(t, root, "fail-plugin", "fail", 5000)
	failRes := NewSubprocessPluginResolver(failRec).WithExtraEnv("GO_WANT_HELPER_PROCESS=1")
	if _, err := failRes.Resolve(context.Background(), track, ResolveOptions{}); err == nil || !strings.Contains(err.Error(), "simulated upstream plugin failure") {
		t.Fatalf("expected non-zero exit stderr error, got %v", err)
	}

	// 3. Malformed JSON stdout fails cleanly
	badRec := setupHelperPlugin(t, root, "badjson-plugin", "badjson", 5000)
	badRes := NewSubprocessPluginResolver(badRec).WithExtraEnv("GO_WANT_HELPER_PROCESS=1")
	if _, err := badRes.Resolve(context.Background(), track, ResolveOptions{}); err == nil {
		t.Fatal("expected error for malformed plugin JSON")
	}

	// 4. Oversized stdout rejected cleanly
	overRec := setupHelperPlugin(t, root, "oversized-plugin", "oversized", 5000)
	overRes := NewSubprocessPluginResolver(overRec).WithExtraEnv("GO_WANT_HELPER_PROCESS=1").WithMaxStdoutBytes(1024)
	if _, err := overRes.Resolve(context.Background(), track, ResolveOptions{}); err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("expected stdout cap error, got %v", err)
	}

	// 5. Strict timeout kills hung subprocess cleanly
	slowRec := setupHelperPlugin(t, root, "slow-plugin", "sleep", 500)
	slowRes := NewSubprocessPluginResolver(slowRec).WithExtraEnv("GO_WANT_HELPER_PROCESS=1")
	start := time.Now()
	_, err = slowRes.Resolve(context.Background(), track, ResolveOptions{ProviderTimeout: 150 * time.Millisecond})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected prompt subprocess timeout kill, took %s", elapsed)
	}
}
