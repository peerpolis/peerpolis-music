package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// TestM26_3SeedingStateKeepsPlayAndSurvivesFailure covers the Core M18.2
// SEEDING state: it is verified-for-copy but not terminal.
func TestM26_3SeedingStateKeepsPlayAndSurvivesFailure(t *testing.T) {
	t.Parallel()
	mgr, _, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	now := time.Now().UTC()
	mgr.mu.Lock()
	mgr.requests["sr-seed"] = &debridSourceRequest{
		RequestID: "sr-seed", InfoHash: strings.Repeat("a", 40), FileIndex: 0,
		State: "VERIFIED", CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
	}
	mgr.mu.Unlock()
	mgr.applyStatus("sr-seed", pbv1.DebridSourceState_DEBRID_SOURCE_STATE_SEEDING, 500, nil, "", false, "")
	mgr.mu.Lock()
	req := mgr.requests["sr-seed"]
	mgr.mu.Unlock()
	if req.State != "SEEDING" || req.Terminal {
		t.Fatalf("seeding state = %+v", req)
	}
	dto := mgr.requestDTO(req)
	if dto.PlayCandidate == nil {
		t.Fatal("SEEDING must keep the play candidate")
	}
	// A late requester-side failure must not overwrite a seeding fill.
	mgr.applyStatus("sr-seed", pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED, 0, nil, "TIMEOUT", true, "")
	mgr.mu.Lock()
	req = mgr.requests["sr-seed"]
	mgr.mu.Unlock()
	if req.State != "SEEDING" {
		t.Fatalf("seeding downgraded to %q", req.State)
	}
	// Owner revocation after seeding is surfaced.
	mgr.applyStatus("sr-seed", pbv1.DebridSourceState_DEBRID_SOURCE_STATE_CANCELLED, 500, nil, "", true, "STOPPED")
	mgr.mu.Lock()
	req = mgr.requests["sr-seed"]
	mgr.mu.Unlock()
	if !req.RevokedAfterVerified || req.State != "CANCELLED" {
		t.Fatalf("revocation = %+v", req)
	}
}

// TestM26_3ConfigProbeAndSetCommand covers the Core M18.2 config RPC adoption.
func TestM26_3ConfigProbeAndSetCommand(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{configEnabled: true}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	status := mgr.status(context.Background())
	if !status.ConfigEditable || status.SourceConfig == nil {
		t.Fatalf("config status = %+v", status)
	}
	if status.SourceConfig.Policy != "open" || status.SourceConfig.MaxConcurrentFills != 2 {
		t.Fatalf("source config = %+v", status.SourceConfig)
	}

	router := m26RouterFor(mgr, store)
	body, _ := json.Marshal(map[string]any{"config": map[string]any{
		"enabled": true, "policy": "allowlist", "allowlist": []string{"user-a"},
		"max_file_bytes": 1 << 30, "max_concurrent_fills": 3, "queue_size": 8,
		"requests_per_minute": 3, "max_requests_per_day": 40, "daily_budget_bytes": 1 << 31,
		"daily_max_fills": 10, "retention_seconds": 3600, "max_cache_bytes": 1 << 30,
		"fill_timeout_seconds": 600, "verification_grace_seconds": 300,
		"history_retention_seconds": 604800, "history_max_entries": 2000,
	}})
	raw := router.handleDebridSourceConfigSet(context.Background(), body)
	var env struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("set config = %s", string(raw))
	}
	if env.Data["restart_required"] != true {
		t.Fatalf("restart_required = %v", env.Data["restart_required"])
	}
	if len(mock.setConfigReqs) != 1 || mock.setConfigReqs[0].GetConfig().GetPolicy() != "allowlist" {
		t.Fatalf("daemon set requests = %+v", mock.setConfigReqs)
	}
	mgr.mu.Lock()
	restart := mgr.configRestartRequired
	mgr.mu.Unlock()
	if !restart {
		t.Fatal("manager did not record restart_required")
	}
	// Invalid input is rejected before the daemon RPC.
	bad, _ := json.Marshal(map[string]any{"config": map[string]any{"policy": "bogus"}})
	raw = router.handleDebridSourceConfigSet(context.Background(), bad)
	if err := json.Unmarshal(raw, &env); err != nil || env.OK {
		t.Fatalf("invalid config accepted: %s", string(raw))
	}
	if len(mock.setConfigReqs) != 1 {
		t.Fatal("invalid config reached the daemon")
	}
}
