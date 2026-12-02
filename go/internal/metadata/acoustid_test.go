package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAcoustIDHelperProcess acts as a hermetic zero-dependency mock `fpcalc` binary
// invoked via exec.CommandContext(os.Args[0], "-test.run=TestAcoustIDHelperProcess", "--", "-json", filePath).
func TestAcoustIDHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_FPCALC_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(args) {
		os.Exit(2)
	}
	fpArgs := args[idx+1:]
	targetFile := fpArgs[len(fpArgs)-1]
	base := filepath.Base(targetFile)

	switch {
	case strings.Contains(base, "corrupt"):
		fmt.Fprintln(os.Stderr, "ERROR: failed to decode audio stream")
		os.Exit(1)
	case strings.Contains(base, "slow"):
		time.Sleep(3 * time.Second)
		os.Exit(0)
	default:
		out, _ := json.Marshal(map[string]any{
			"duration":    320.4,
			"fingerprint": "AQAA-fake-fp-" + base,
		})
		fmt.Println(string(out))
		os.Exit(0)
	}
}

func TestAcoustIDStatusWhenFpcalcMissing(t *testing.T) {
	client := NewAcoustIDClient("http://127.0.0.1:1/v2/lookup", "", "", nil).
		WithLookPath(func(string) (string, error) {
			return "", errors.New("executable file not found in $PATH")
		})

	st := client.Status()
	if st.Available {
		t.Fatalf("expected available=false when fpcalc is missing, got %+v", st)
	}
	if st.Message == "" {
		t.Fatalf("expected helpful installation message when fpcalc is missing")
	}

	res, err := client.ScanFolder(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("ScanFolder should degrade gracefully when fpcalc missing, got err: %v", err)
	}
	if res.Available || res.Message == "" {
		t.Fatalf("expected available=false and helpful message, got %+v", res)
	}
}

func TestAcoustIDScanFolderAndTimeout(t *testing.T) {
	ctx := context.Background()

	// Mock AcoustID /v2/lookup API returning multiple results to verify best-confidence selection.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.FormValue("client") != "test-acoustid-key" {
			http.Error(w, "invalid key", http.StatusUnauthorized)
			return
		}
		fp := r.FormValue("fingerprint")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(fp, "track1.flac") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"results": []map[string]any{
					{
						"id":    "aid-low",
						"score": 0.62,
						"recordings": []map[string]any{
							{"id": "rec-low", "title": "Wrong Match", "duration": 300},
						},
					},
					{
						"id":    "aid-best",
						"score": 0.96,
						"recordings": []map[string]any{
							{
								"id":       "rec-one-more-time",
								"title":    "One More Time",
								"duration": 320,
								"artists":  []map[string]any{{"id": "art-daft", "name": "Daft Punk"}},
								"releasegroups": []map[string]any{
									{"id": "rg-discovery", "title": "Discovery"},
								},
							},
						},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "ok",
			"results": []any{},
		})
	}))
	defer srv.Close()

	httpClient := NewRateLimitedHTTPClient("test", srv.Client())
	httpClient.SetHostInterval(srv.Listener.Addr().String(), time.Millisecond)

	client := NewAcoustIDClient(srv.URL+"/v2/lookup", "test-acoustid-key", "", httpClient).
		WithFpcalcCommand(
			os.Args[0],
			[]string{"-test.run=TestAcoustIDHelperProcess", "--"},
			[]string{"GO_WANT_FPCALC_HELPER=1"},
		)

	st := client.Status()
	if !st.Available || !st.APIKeyConfigured {
		t.Fatalf("expected available=true and api_key_configured=true, got %+v", st)
	}

	dir := t.TempDir()
	for _, name := range []string{"01-track1.flac", "02-unmatched.mp3", "03-corrupt.opus", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stub"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	scanRes, err := client.ScanFolder(ctx, dir)
	if err != nil {
		t.Fatalf("ScanFolder failed: %v", err)
	}
	if !scanRes.Available || scanRes.TotalFiles != 3 {
		t.Fatalf("expected 3 audio files scanned (notes.txt ignored), got %+v", scanRes)
	}
	if scanRes.MatchedCount != 1 || scanRes.ErrorCount != 1 {
		t.Fatalf("expected matched=1 error=1, got matched=%d error=%d files=%+v", scanRes.MatchedCount, scanRes.ErrorCount, scanRes.Files)
	}

	first := scanRes.Files[0]
	if !first.Matched || first.RecordingMBID != "rec-one-more-time" || first.ArtistName != "Daft Punk" || first.AlbumTitle != "Discovery" {
		t.Fatalf("unexpected best AcoustID match: %+v", first)
	}
	if first.Confidence < 0.95 {
		t.Fatalf("expected confidence >= 0.95, got %f", first.Confidence)
	}

	// Verify per-file timeout terminates hung fpcalc cleanly.
	slowFile := filepath.Join(dir, "04-slow.flac")
	if err := os.WriteFile(slowFile, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write slow file: %v", err)
	}
	client.WithPerFileTimeout(150 * time.Millisecond)
	if _, _, err := client.FingerprintFile(ctx, slowFile); err == nil {
		t.Fatalf("expected timeout error for slow fpcalc subprocess")
	}
}
