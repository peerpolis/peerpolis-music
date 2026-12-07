package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M26.6 Go slice: group-scoped discovery selector projection and the
// full-state write path that must never clear, duplicate or silently drop group
// selections.

type m26_6Envelope struct {
	OK    bool            `json:"ok"`
	Code  string          `json:"code"`
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

func m26_6Decode(t *testing.T, raw []byte) m26_6Envelope {
	t.Helper()
	var env m26_6Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, string(raw))
	}
	return env
}

func m26_6DiscoveryResponse(groups []string, advertise []string, discover bool) *pbv1.GetDebridSourceDiscoveryConfigResponse {
	return &pbv1.GetDebridSourceDiscoveryConfigResponse{
		DiscoverGlobal:  discover,
		DiscoveryGroups: groups,
		AdvertiseGroups: advertise,
	}
}

func m26_6Group(id, name string, tier pbv1.GroupTier) *pbv1.GroupSummary {
	return &pbv1.GroupSummary{
		GroupId:         id,
		Name:            name,
		Tier:            tier,
		MemberCount:     2,
		ActivePeerCount: 1,
	}
}

// m26_6ConfigBody is the minimum valid debrid.source.config.set payload.
func m26_6ConfigBody(policy string) []byte {
	body, _ := json.Marshal(map[string]any{"config": map[string]any{
		"enabled": true, "policy": policy, "allowlist": []string{"user-a"},
		"max_file_bytes": 1 << 30, "max_concurrent_fills": 3, "queue_size": 8,
		"requests_per_minute": 3, "max_requests_per_day": 40, "daily_budget_bytes": 1 << 31,
		"daily_max_fills": 10, "retention_seconds": 3600, "max_cache_bytes": 1 << 30,
		"fill_timeout_seconds": 600, "verification_grace_seconds": 300,
		"history_retention_seconds": 604800, "history_max_entries": 2000,
	}})
	return body
}

func m26_6DiscoveryBody(t *testing.T, discover, advertise bool, discoveryGroups, advertiseGroups any) []byte {
	t.Helper()
	payload := map[string]any{"discover_global": discover, "advertise_global": advertise}
	if discoveryGroups != nil {
		payload["discovery_groups"] = discoveryGroups
	}
	if advertiseGroups != nil {
		payload["advertise_groups"] = advertiseGroups
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal discovery body: %v", err)
	}
	return body
}

// G1: the global-toggle defect — an omitted array must keep the current list.
func TestM26_6DiscoverySetPreservesOmittedGroupLists(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.23.0",
		discoveryCfg:     m26_6DiscoveryResponse([]string{"group-a"}, []string{"group-b"}, true),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		[]byte(`{"discover_global":false,"advertise_global":true}`))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	if len(mock.discoverySetReqs) != 1 {
		t.Fatalf("set requests = %d, want 1", len(mock.discoverySetReqs))
	}
	req := mock.discoverySetReqs[0]
	if !reflect.DeepEqual(req.GetDiscoveryGroups(), []string{"group-a"}) {
		t.Fatalf("discovery groups = %v, want [group-a] (global toggle must preserve)", req.GetDiscoveryGroups())
	}
	if !reflect.DeepEqual(req.GetAdvertiseGroups(), []string{"group-b"}) {
		t.Fatalf("advertise groups = %v, want [group-b]", req.GetAdvertiseGroups())
	}
	if req.GetDiscoverGlobal() || !req.GetAdvertiseGlobal() {
		t.Fatalf("flags = discover:%v advertise:%v", req.GetDiscoverGlobal(), req.GetAdvertiseGlobal())
	}
	status := mgr.status(context.Background())
	if !reflect.DeepEqual(status.DiscoveryGroups, []string{"group-a"}) || !reflect.DeepEqual(status.AdvertiseGroups, []string{"group-b"}) {
		t.Fatalf("status lost group lists: %+v", status)
	}
}

// G2: explicit arrays are normalized (trim, drop empty, dedupe) before the RPC.
func TestM26_6DiscoverySetSendsFullStateDeduped(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, true, false, []string{"a", " a ", "b", ""}, []string{"c"}))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	req := mock.discoverySetReqs[0]
	if !reflect.DeepEqual(req.GetDiscoveryGroups(), []string{"a", "b"}) {
		t.Fatalf("discovery groups = %v, want [a b]", req.GetDiscoveryGroups())
	}
	if !reflect.DeepEqual(req.GetAdvertiseGroups(), []string{"c"}) {
		t.Fatalf("advertise groups = %v, want [c]", req.GetAdvertiseGroups())
	}
}

// G3: unknown IDs are not filtered by membership — never silently dropped.
func TestM26_6DiscoverySetPassesStaleIDs(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, false, []string{"known", "unknown"}, []string{"unknown"}))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	req := mock.discoverySetReqs[0]
	if !reflect.DeepEqual(req.GetDiscoveryGroups(), []string{"known", "unknown"}) {
		t.Fatalf("discovery groups = %v, want stale ID preserved", req.GetDiscoveryGroups())
	}
	status := mgr.status(context.Background())
	if !reflect.DeepEqual(status.DiscoveryGroups, []string{"known", "unknown"}) {
		t.Fatalf("status = %v", status.DiscoveryGroups)
	}
}

// G4: more than 32 groups per list is rejected before the daemon call.
func TestM26_6DiscoverySetRejectsOversizeLists(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	ids := make([]string, 33)
	for i := range ids {
		ids[i] = fmt.Sprintf("group-%02d", i)
	}
	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, false, ids, nil))
	env := m26_6Decode(t, raw)
	if env.OK {
		t.Fatalf("oversize list accepted: %s", string(raw))
	}
	if env.Code != "invalid_argument" || !strings.Contains(env.Error, "32") {
		t.Fatalf("oversize code/error = %q/%q", env.Code, env.Error)
	}
	if len(mock.discoverySetReqs) != 0 {
		t.Fatalf("oversize list reached the daemon: %+v", mock.discoverySetReqs)
	}
}

// G5: saving policy/limits must not wipe the persisted discovery lists.
func TestM26_6ConfigSetPreservesLiveDiscovery(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		configEnabled:    true,
		discoveryEnabled: true,
		version:          "0.23.0",
		discoveryCfg:     m26_6DiscoveryResponse([]string{"group-a"}, []string{"group-b"}, true),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceConfigSet(context.Background(), m26_6ConfigBody("allowlist"))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("config set failed: %s", string(raw))
	}
	if len(mock.setConfigReqs) != 1 {
		t.Fatalf("config set requests = %d", len(mock.setConfigReqs))
	}
	sent := mock.setConfigReqs[0].GetConfig()
	if sent.GetPolicy() != "allowlist" {
		t.Fatalf("policy = %q", sent.GetPolicy())
	}
	if !sent.GetDiscoverGlobal() {
		t.Fatal("live discover flag was not injected")
	}
	if !reflect.DeepEqual(sent.GetDiscoveryGroups(), []string{"group-a"}) ||
		!reflect.DeepEqual(sent.GetAdvertiseGroups(), []string{"group-b"}) {
		t.Fatalf("discovery lists not injected: %+v", sent)
	}
}

// G6: a discovery save while a policy change awaits restart must re-apply the
// pending policy with the newly applied discovery fields.
func TestM26_6DiscoverySetReappliesPendingSourceConfig(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{configEnabled: true, discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	if env := m26_6Decode(t, router.handleDebridSourceConfigSet(context.Background(), m26_6ConfigBody("allowlist"))); !env.OK {
		t.Fatalf("config set failed")
	}
	if len(mock.setConfigReqs) != 1 {
		t.Fatalf("config set requests = %d", len(mock.setConfigReqs))
	}
	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, true, []string{"group-new"}, []string{"group-announce"}))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	if len(mock.setConfigReqs) != 2 {
		t.Fatalf("config set requests = %d, want 2 (pending config re-applied)", len(mock.setConfigReqs))
	}
	reapplied := mock.setConfigReqs[1].GetConfig()
	if reapplied.GetPolicy() != "allowlist" {
		t.Fatalf("re-applied policy = %q, want allowlist", reapplied.GetPolicy())
	}
	if !reflect.DeepEqual(reapplied.GetDiscoveryGroups(), []string{"group-new"}) ||
		!reflect.DeepEqual(reapplied.GetAdvertiseGroups(), []string{"group-announce"}) {
		t.Fatalf("re-applied discovery = %v/%v", reapplied.GetDiscoveryGroups(), reapplied.GetAdvertiseGroups())
	}
}

// G7: config_restart_required becomes false once the daemon runs the pending
// config (the flag must not be sticky).
func TestM26_6ConfigRestartFlagClearsWhenRunningMatchesPending(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{configEnabled: true, discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	if env := m26_6Decode(t, router.handleDebridSourceConfigSet(context.Background(), m26_6ConfigBody("allowlist"))); !env.OK {
		t.Fatalf("config set failed")
	}
	if status := mgr.status(context.Background()); !status.ConfigRestartRequired {
		t.Fatal("config_restart_required must be true while the change is pending")
	}
	// The daemon restart now runs the previously pending config.
	mock.mu.Lock()
	mock.configResp = mock.setConfigReqs[0].GetConfig()
	mock.mu.Unlock()
	if cfg := mgr.refreshSourceConfig(context.Background(), true); cfg == nil {
		t.Fatal("refresh source config returned nil")
	}
	status := mgr.status(context.Background())
	if status.ConfigRestartRequired {
		t.Fatalf("sticky config_restart_required after running config matched pending: %+v", status)
	}
	mgr.mu.Lock()
	pending := mgr.pendingSourceConfig
	mgr.mu.Unlock()
	if pending != nil {
		t.Fatalf("pending config was not cleared: %+v", pending)
	}
}

// G8: the status returned after a save reflects the applied state, not the
// stale discovery cache.
func TestM26_6DiscoverySaveRefreshesStatusCache(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	// Warm the cache with an empty selection first.
	if status := mgr.status(context.Background()); !status.DiscoveryLoaded {
		t.Fatalf("warm status not loaded: %+v", status)
	}
	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, false, []string{"group-a"}, []string{"group-b"}))
	if env := m26_6Decode(t, raw); !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	status := mgr.status(context.Background())
	if !status.DiscoveryLoaded {
		t.Fatalf("status not loaded after save: %+v", status)
	}
	if !reflect.DeepEqual(status.DiscoveryGroups, []string{"group-a"}) ||
		!reflect.DeepEqual(status.AdvertiseGroups, []string{"group-b"}) {
		t.Fatalf("status after save is stale: %+v", status)
	}
}

// G9: offline status keeps the last known selection read-only.
func TestM26_6StatusOfflineKeepsCachedDiscoverySelection(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.23.0",
		discoveryCfg:     m26_6DiscoveryResponse([]string{"group-a"}, []string{"group-b"}, true),
	}
	mgr, _, _ := newM26SourceTestManager(t, mock)
	warm := mgr.status(context.Background())
	if !warm.DiscoveryLoaded || !warm.DiscoveryEditable {
		t.Fatalf("warm status = %+v", warm)
	}
	if err := mgr.client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	status := mgr.status(context.Background())
	if status.DaemonConnected {
		t.Fatal("daemon still reported connected")
	}
	if status.DiscoveryEditable {
		t.Fatal("offline discovery must not be editable")
	}
	if !status.DiscoveryLoaded {
		t.Fatalf("offline status lost the cached selection: %+v", status)
	}
	if !reflect.DeepEqual(status.DiscoveryGroups, []string{"group-a"}) ||
		!reflect.DeepEqual(status.AdvertiseGroups, []string{"group-b"}) || !status.DiscoverGlobal {
		t.Fatalf("offline status selection = %+v", status)
	}
	if status.GroupDiscoveryReason != discoveryGroupReasonOffline {
		t.Fatalf("offline reason = %q", status.GroupDiscoveryReason)
	}
}

// G10: eligibility, reason codes, ordering and duplicate names keyed by ID.
func TestM26_6GroupDiscoveryOptionsEligibilityAndOrder(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.23.0",
		groups: []*pbv1.GroupSummary{
			m26_6Group("gid-self", "My devices", pbv1.GroupTier_GROUP_TIER_SELF),
			m26_6Group("gid-dyadic", "Band Practice", pbv1.GroupTier_GROUP_TIER_DYADIC),
			m26_6Group("gid-private-a", "Same", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-private-a2", "Same", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-private-b", "Studio", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-public", "Open swarm", pbv1.GroupTier_GROUP_TIER_PUBLIC),
			m26_6Group("gid-unknown", "Future tier", pbv1.GroupTier(99)),
		},
		discoveryCfg: m26_6DiscoveryResponse([]string{"gid-private-a"}, []string{"gid-dyadic"}, true),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoveryGroups(context.Background(), nil)
	env := m26_6Decode(t, raw)
	if !env.OK {
		t.Fatalf("groups projection failed: %s", string(raw))
	}
	var options discoveryGroupOptionsDTO
	if err := json.Unmarshal(env.Data, &options); err != nil {
		t.Fatalf("decode options: %v", err)
	}
	if !options.Supported || !options.Editable || !options.DaemonConnected || options.MaxGroups != 32 {
		t.Fatalf("options flags = %+v", options)
	}
	wantOrder := []string{"gid-dyadic", "gid-private-a", "gid-private-a2", "gid-private-b", "gid-self", "gid-public", "gid-unknown"}
	gotOrder := make([]string, 0, len(options.Groups))
	for _, row := range options.Groups {
		gotOrder = append(gotOrder, row.GroupID)
	}
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("row order = %v, want %v", gotOrder, wantOrder)
	}
	byID := make(map[string]discoveryGroupOptionDTO, len(options.Groups))
	for _, row := range options.Groups {
		byID[row.GroupID] = row
	}
	for _, id := range []string{"gid-dyadic", "gid-private-a", "gid-private-a2", "gid-private-b"} {
		if !byID[id].Eligible || byID[id].ReasonCode != "" {
			t.Fatalf("eligible row %s = %+v", id, byID[id])
		}
	}
	reasons := map[string]string{
		"gid-self":    "SELF_TIER",
		"gid-public":  "PUBLIC_TIER",
		"gid-unknown": "UNKNOWN_TIER",
	}
	for id, want := range reasons {
		if byID[id].Eligible || byID[id].ReasonCode != want {
			t.Fatalf("ineligible row %s = %+v (want reason %s)", id, byID[id], want)
		}
	}
	if !byID["gid-private-a"].DiscoverSelected || byID["gid-private-a"].AdvertiseSelected {
		t.Fatalf("selection flags = %+v", byID["gid-private-a"])
	}
	if !byID["gid-dyadic"].AdvertiseSelected || byID["gid-dyadic"].DiscoverSelected {
		t.Fatalf("selection flags = %+v", byID["gid-dyadic"])
	}
	if !reflect.DeepEqual(options.DiscoverIDs, []string{"gid-private-a"}) || !reflect.DeepEqual(options.AdvertiseIDs, []string{"gid-dyadic"}) {
		t.Fatalf("ids = %v / %v", options.DiscoverIDs, options.AdvertiseIDs)
	}
	wantCounts := discoveryGroupCountsDTO{Discover: 1, Advertise: 1, Eligible: 4, Ineligible: 3, Stale: 0}
	if options.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", options.Counts, wantCounts)
	}
	if len(options.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", options.Warnings)
	}
}

// G11: stale IDs in one or both lists become stale rows with exact counts.
func TestM26_6GroupDiscoveryOptionsStaleAndCounts(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.23.0",
		groups: []*pbv1.GroupSummary{
			m26_6Group("gid-a", "Band Practice", pbv1.GroupTier_GROUP_TIER_DYADIC),
			m26_6Group("gid-pub", "Open swarm", pbv1.GroupTier_GROUP_TIER_PUBLIC),
		},
		discoveryCfg: m26_6DiscoveryResponse(
			[]string{"gid-a", "legacy-1", "gid-pub"},
			[]string{"legacy-1", "legacy-2"}, true),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	raw := router.handleDebridSourceDiscoveryGroups(context.Background(), []byte(`{}`))
	env := m26_6Decode(t, raw)
	if !env.OK {
		t.Fatalf("groups projection failed: %s", string(raw))
	}
	var options discoveryGroupOptionsDTO
	if err := json.Unmarshal(env.Data, &options); err != nil {
		t.Fatalf("decode options: %v", err)
	}
	if len(options.StaleGroups) != 2 {
		t.Fatalf("stale rows = %+v", options.StaleGroups)
	}
	if options.StaleGroups[0].GroupID != "legacy-1" || !options.StaleGroups[0].DiscoverSelected || !options.StaleGroups[0].AdvertiseSelected {
		t.Fatalf("stale row 0 = %+v", options.StaleGroups[0])
	}
	if options.StaleGroups[1].GroupID != "legacy-2" || options.StaleGroups[1].DiscoverSelected || !options.StaleGroups[1].AdvertiseSelected {
		t.Fatalf("stale row 1 = %+v", options.StaleGroups[1])
	}
	wantCounts := discoveryGroupCountsDTO{Discover: 3, Advertise: 2, Eligible: 1, Ineligible: 1, Stale: 2}
	if options.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", options.Counts, wantCounts)
	}
	joinedWarnings := strings.Join(options.Warnings, " | ")
	if !strings.Contains(joinedWarnings, "not in your group list") || !strings.Contains(joinedWarnings, "cannot use group-scoped discovery") {
		t.Fatalf("warnings = %v", options.Warnings)
	}
	// The request object is strict: unknown fields are rejected.
	raw = router.handleDebridSourceDiscoveryGroups(context.Background(), []byte(`{"bogus":true}`))
	if env := m26_6Decode(t, raw); env.OK || env.Code != "invalid_argument" {
		t.Fatalf("unknown request field accepted: %s", string(raw))
	}
}

// G12: Core M18.4 version gate drives group_discovery_supported/reason.
func TestM26_6GroupDiscoveryVersionGate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		version          string
		discoveryEnabled bool
		supported        bool
		reason           string
	}{
		{"m18_3", "0.22.0", true, false, discoveryGroupReasonTooOld},
		{"m18_4", "0.23.0", true, true, ""},
		{"dev", "0.28.0+dev", true, true, ""},
		{"unknown", "custom-build", true, false, discoveryGroupReasonVersionUnknown},
		{"no_discovery_rpc", "0.28.0", false, false, discoveryGroupReasonUnsupported},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &m26SourceMockServer{
				discoveryEnabled: tc.discoveryEnabled,
				version:          tc.version,
				discoveryCfg:     &pbv1.GetDebridSourceDiscoveryConfigResponse{},
			}
			mgr, _, _ := newM26SourceTestManager(t, mock)
			status := mgr.status(context.Background())
			if status.GroupDiscoverySupported != tc.supported {
				t.Fatalf("supported = %v, want %v (status %+v)", status.GroupDiscoverySupported, tc.supported, status)
			}
			if status.GroupDiscoveryReason != tc.reason {
				t.Fatalf("reason = %q, want %q", status.GroupDiscoveryReason, tc.reason)
			}
		})
	}
}

// G13: offline daemon is rejected before any groups.list call.
func TestM26_6GroupDiscoveryOptionsRejectsWhenOffline(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{discoveryEnabled: true, version: "0.23.0"}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	if err := mgr.client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	raw := router.handleDebridSourceDiscoveryGroups(context.Background(), nil)
	env := m26_6Decode(t, raw)
	if env.OK || env.Code != "source_unavailable" {
		t.Fatalf("offline projection = %s", string(raw))
	}
	mock.mu.Lock()
	hits := mock.listGroupsHits
	mock.mu.Unlock()
	if hits != 0 {
		t.Fatalf("groups.list was called while offline (%d)", hits)
	}
}

// G14: an M18.3 daemon is unsupported even though the discovery RPC answers.
func TestM26_6GroupDiscoveryOptionsUnsupported(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.22.0",
		discoveryCfg:     &pbv1.GetDebridSourceDiscoveryConfigResponse{},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	raw := router.handleDebridSourceDiscoveryGroups(context.Background(), nil)
	env := m26_6Decode(t, raw)
	if env.OK || env.Code != "unsupported" {
		t.Fatalf("M18.3 projection = %s", string(raw))
	}
	if !strings.Contains(env.Error, "0.23.0") {
		t.Fatalf("unsupported copy = %q", env.Error)
	}
	mock.mu.Lock()
	hits := mock.listGroupsHits
	mock.mu.Unlock()
	if hits != 0 {
		t.Fatalf("groups.list was called for an unsupported daemon (%d)", hits)
	}
}
