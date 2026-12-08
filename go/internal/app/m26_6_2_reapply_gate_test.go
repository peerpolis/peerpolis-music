package app

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// UI M26.6.2: Version-gate the pending [source] policy re-apply workaround in
// handleDebridSourceDiscoverySet so daemons >= 0.29.0 (Core M18.4.1) avoid
// redundant SetDebridSourceConfig writes while legacy/unknown daemons keep it.

func TestM26_6_2DiscoverySetReapplyVersionGate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		version        string
		wantConfigReqs int
	}{
		{name: "legacy_0_23_0", version: "0.23.0", wantConfigReqs: 2},
		{name: "legacy_0_28_0", version: "0.28.0", wantConfigReqs: 2},
		{name: "legacy_0_28_9", version: "0.28.9", wantConfigReqs: 2},
		{name: "unknown_string", version: "unknown", wantConfigReqs: 2},
		{name: "unknown_blank", version: " ", wantConfigReqs: 2},
		{name: "modern_0_29_0", version: "0.29.0", wantConfigReqs: 1},
		{name: "modern_0_29_0_dev", version: "0.29.0+dev", wantConfigReqs: 1},
		{name: "modern_0_30_0", version: "0.30.0", wantConfigReqs: 1},
		{name: "modern_0_33_0", version: "0.33.0", wantConfigReqs: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &m26SourceMockServer{
				configEnabled:    true,
				discoveryEnabled: true,
				version:          tc.version,
			}
			mgr, store, _ := newM26SourceTestManager(t, mock)
			router := m26RouterFor(mgr, store)
			ctx := context.Background()

			if env := m26_6Decode(t, router.handleDebridSourceConfigSet(ctx, m26_6ConfigBody("allowlist"))); !env.OK {
				t.Fatalf("config set failed: %s", string(env.Data))
			}
			if len(mock.setConfigReqs) != 1 {
				t.Fatalf("initial SetDebridSourceConfig count = %d, want 1", len(mock.setConfigReqs))
			}

			raw := router.handleDebridSourceDiscoverySet(ctx,
				m26_6DiscoveryBody(t, false, true, []string{"group-new"}, []string{"group-announce"}))
			env := m26_6Decode(t, raw)
			if !env.OK {
				t.Fatalf("discovery set failed: %s", string(raw))
			}

			if len(mock.setConfigReqs) != tc.wantConfigReqs {
				t.Fatalf("version %q: SetDebridSourceConfig count = %d, want %d",
					tc.version, len(mock.setConfigReqs), tc.wantConfigReqs)
			}

			if tc.wantConfigReqs == 2 {
				reapplied := mock.setConfigReqs[1].GetConfig()
				if reapplied.GetPolicy() != "allowlist" {
					t.Fatalf("re-applied policy = %q, want allowlist", reapplied.GetPolicy())
				}
				if !reflect.DeepEqual(reapplied.GetDiscoveryGroups(), []string{"group-new"}) ||
					!reflect.DeepEqual(reapplied.GetAdvertiseGroups(), []string{"group-announce"}) {
					t.Fatalf("re-applied discovery = %v/%v", reapplied.GetDiscoveryGroups(), reapplied.GetAdvertiseGroups())
				}
			}

			var respData struct {
				Status debridSourceStatusDTO `json:"status"`
			}
			if err := json.Unmarshal(env.Data, &respData); err != nil {
				t.Fatalf("decode discovery set response: %v", err)
			}
			if !respData.Status.ConfigRestartRequired {
				t.Fatalf("response status.config_restart_required = false, want true")
			}

			// Verify status stays config_restart_required = true until restart.
			status := mgr.status(ctx)
			if !status.ConfigRestartRequired {
				t.Fatalf("mgr.status().ConfigRestartRequired = false, want true")
			}

			// Simulate daemon restart running the pending policy (even with the new
			// discovery fields): refreshSourceConfig clears ConfigRestartRequired.
			mock.mu.Lock()
			mock.configResp = mock.setConfigReqs[0].GetConfig()
			mock.mu.Unlock()
			if cfg := mgr.refreshSourceConfig(ctx, true); cfg == nil {
				t.Fatal("refreshSourceConfig returned nil")
			}
			status = mgr.status(ctx)
			if status.ConfigRestartRequired {
				t.Fatalf("config_restart_required stayed true after daemon running config matched pending: %+v", status)
			}
		})
	}
}
