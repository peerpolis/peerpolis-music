//go:build android || embedded_node

package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/embedded"
)

func TestRouterMilestone5EmbeddedModeConnectsDaemonStatus(t *testing.T) {
	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:               "error",
		ConfigDir:              filepath.Join(base, "config"),
		CacheDir:               filepath.Join(base, "cache"),
		DataDir:                filepath.Join(base, "data"),
		PluginsDir:             filepath.Join(base, "plugins"),
		OfflineMode:            true,
		EmbeddedMode:           true,
		EmbeddedDataDir:        filepath.Join(base, "embedded-node"),
		EmbeddedGRPCAddr:       "127.0.0.1:0",
		EmbeddedHTTPStreamAddr: "127.0.0.1:0",
		EmbeddedDeviceName:     "router-embedded-test",
		EmbeddedPassphrase:     "router-embedded-pass",
		EmbeddedDisableNetwork: true,
	}, nil)

	startRes, err := router.Start(context.Background())
	if err != nil {
		t.Fatalf("router.Start(embedded): %v", err)
	}
	defer router.Stop()

	if !startRes.EmbeddedSupported || !startRes.EmbeddedRunning {
		t.Fatalf("expected embedded supported+running in StartResult, got %+v", startRes)
	}

	rawEmb := router.Call(context.Background(), "embedded.status", nil)
	var embEnv struct {
		OK    bool            `json:"ok"`
		Data  embedded.Status `json:"data"`
		Error string          `json:"error"`
	}
	if err := json.Unmarshal(rawEmb, &embEnv); err != nil || !embEnv.OK {
		t.Fatalf("embedded.status unexpected: %s (err=%v)", string(rawEmb), err)
	}
	if !embEnv.Data.Supported || !embEnv.Data.Running || embEnv.Data.GRPCAddr == "" || !strings.HasPrefix(embEnv.Data.StreamBaseURL, "http://127.0.0.1:") {
		t.Fatalf("unexpected embedded.status payload: %+v", embEnv.Data)
	}

	// Wait until daemon.status reports connected to the in-process embedded node.
	deadline := time.Now().Add(5 * time.Second)
	var lastStatus daemon.DaemonStatus
	for time.Now().Before(deadline) {
		rawStatus := router.Call(context.Background(), "daemon.status", nil)
		var stEnv struct {
			OK   bool                `json:"ok"`
			Data daemon.DaemonStatus `json:"data"`
		}
		if err := json.Unmarshal(rawStatus, &stEnv); err == nil && stEnv.OK {
			lastStatus = stEnv.Data
			if stEnv.Data.Connected {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}

	if !lastStatus.Connected {
		t.Fatalf("daemon.status did not connect to embedded node: %+v", lastStatus)
	}
	if lastStatus.GRPCAddr != embEnv.Data.GRPCAddr {
		t.Fatalf("daemon.status grpc_addr = %q, want %q", lastStatus.GRPCAddr, embEnv.Data.GRPCAddr)
	}
	if lastStatus.StreamBaseURL != embEnv.Data.StreamBaseURL {
		t.Fatalf("daemon.status http_stream_base_url = %q, want %q", lastStatus.StreamBaseURL, embEnv.Data.StreamBaseURL)
	}

	// Verify groups.list succeeds live against the embedded node (returns auto-ensured Tier 0 self group).
	rawGroups := router.Call(context.Background(), "groups.list", nil)
	if !strings.Contains(string(rawGroups), `"ok":true`) || !strings.Contains(string(rawGroups), `"GROUP_TIER_SELF"`) {
		t.Fatalf("expected groups.list against embedded node to return Tier 0 self group, got: %s", string(rawGroups))
	}

	// Verify embedded.stop works cleanly on demand.
	rawStop := router.Call(context.Background(), "embedded.stop", nil)
	var stopEnv struct {
		OK   bool            `json:"ok"`
		Data embedded.Status `json:"data"`
	}
	if err := json.Unmarshal(rawStop, &stopEnv); err != nil || !stopEnv.OK || stopEnv.Data.Running {
		t.Fatalf("embedded.stop unexpected: %s (err=%v)", string(rawStop), err)
	}
}
