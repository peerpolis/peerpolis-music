package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M26.6.1 Go slice: Core M18.4.2 per-group discovery channel state projected
// into the selector options, the discovery save response and debrid.source.status.

func m26_6_1Channel(id, state, reason string, derived, joined, advertising bool, lastPublishMS int64) *pbv1.DebridSourceGroupChannel {
	return &pbv1.DebridSourceGroupChannel{
		GroupId:       id,
		State:         state,
		Reason:        reason,
		TopicDerived:  derived,
		TopicJoined:   joined,
		Advertising:   advertising,
		LastPublishMs: lastPublishMS,
	}
}

func m26_6_1Options(t *testing.T, raw []byte) discoveryGroupOptionsDTO {
	t.Helper()
	env := m26_6Decode(t, raw)
	if !env.OK {
		t.Fatalf("groups projection failed: %s", string(raw))
	}
	var options discoveryGroupOptionsDTO
	if err := json.Unmarshal(env.Data, &options); err != nil {
		t.Fatalf("decode options: %v", err)
	}
	return options
}

// G1: (failing-first) a 0.30.0 daemon's channel list is projected verbatim and
// joined onto the selector rows with runtime counts.
func TestM26_6_1ProjectionCarriesGroupChannels(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups: []*pbv1.GroupSummary{
			m26_6Group("gid-active", "Active group", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-listening", "Listen group", pbv1.GroupTier_GROUP_TIER_DYADIC),
			m26_6Group("gid-inactive", "Idle group", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-missing", "Missing group", pbv1.GroupTier_GROUP_TIER_PRIVATE),
		},
		discoveryCfg: m26_6DiscoveryResponse(
			[]string{"gid-active", "gid-listening", "gid-inactive", "gid-missing"},
			[]string{"gid-active"}, true),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-active", "active", "", true, true, true, 1796612289000),
			m26_6_1Channel("gid-listening", "joined", "", true, true, false, 0),
			m26_6_1Channel("gid-inactive", "inactive", "topic_not_joined", true, false, false, 0),
			m26_6_1Channel("gid-missing", "unavailable", "not_joined", false, false, false, 0),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)

	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if !options.ChannelsSupported {
		t.Fatalf("channels_supported = false, want true (%+v)", options)
	}
	if options.ChannelsReason != "" {
		t.Fatalf("channels_reason = %q, want empty", options.ChannelsReason)
	}
	if options.ChannelsCheckedAtMS <= 0 {
		t.Fatalf("channels_checked_at_ms = %d, want > 0", options.ChannelsCheckedAtMS)
	}
	if len(options.GroupChannels) != 4 {
		t.Fatalf("group_channels = %+v", options.GroupChannels)
	}
	channels := make(map[string]discoveryGroupChannelDTO, len(options.GroupChannels))
	for _, ch := range options.GroupChannels {
		channels[ch.GroupID] = ch
	}
	active := channels["gid-active"]
	if active.State != "active" || active.Reason != "" || !active.TopicDerived || !active.TopicJoined ||
		!active.Advertising || active.LastPublishMS != 1796612289000 {
		t.Fatalf("active channel = %+v", active)
	}
	if channels["gid-inactive"].State != "inactive" || channels["gid-inactive"].Reason != "topic_not_joined" {
		t.Fatalf("inactive channel = %+v", channels["gid-inactive"])
	}
	if channels["gid-missing"].State != "unavailable" || channels["gid-missing"].Reason != "not_joined" {
		t.Fatalf("missing channel = %+v", channels["gid-missing"])
	}
	rows := make(map[string]discoveryGroupOptionDTO, len(options.Groups))
	for _, row := range options.Groups {
		rows[row.GroupID] = row
	}
	if rows["gid-active"].RuntimeState != "active" || !rows["gid-active"].RuntimeAdvertising ||
		rows["gid-active"].RuntimeLastPublishMS != 1796612289000 {
		t.Fatalf("active row = %+v", rows["gid-active"])
	}
	if rows["gid-listening"].RuntimeState != "joined" || rows["gid-listening"].RuntimeAdvertising {
		t.Fatalf("listening row = %+v", rows["gid-listening"])
	}
	if rows["gid-inactive"].RuntimeState != "inactive" || rows["gid-inactive"].RuntimeReason != "topic_not_joined" {
		t.Fatalf("inactive row = %+v", rows["gid-inactive"])
	}
	if rows["gid-missing"].RuntimeState != "unavailable" || rows["gid-missing"].RuntimeReason != "not_joined" {
		t.Fatalf("missing row = %+v", rows["gid-missing"])
	}
	wantCounts := discoveryRuntimeCountsDTO{Active: 1, Joined: 1, Inactive: 1, Unavailable: 1, NeedsAttention: 2}
	if options.RuntimeCounts != wantCounts {
		t.Fatalf("runtime counts = %+v, want %+v", options.RuntimeCounts, wantCounts)
	}
	joinedWarnings := strings.Join(options.Warnings, " | ")
	if !strings.Contains(joinedWarnings, "not joined by this peerpolisd") {
		t.Fatalf("missing not-joined warning: %v", options.Warnings)
	}
	if !strings.Contains(joinedWarnings, "not joined right now") {
		t.Fatalf("missing inactive warning: %v", options.Warnings)
	}
}

// G2: unknown future tokens pass through verbatim and are never normalised.
func TestM26_6_1ChannelTokensPassThrough(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-future", "Future", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse([]string{"gid-future"}, []string{"gid-future"}, false),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-future", "future_state", "future_reason", false, false, false, 0),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if len(options.GroupChannels) != 1 || options.GroupChannels[0].State != "future_state" ||
		options.GroupChannels[0].Reason != "future_reason" {
		t.Fatalf("unknown token was not preserved verbatim: %+v", options.GroupChannels)
	}
	for _, row := range options.Groups {
		if row.GroupID != "gid-future" {
			continue
		}
		if row.RuntimeState != "future_state" || row.RuntimeReason != "future_reason" {
			t.Fatalf("unknown token row = %+v", row)
		}
	}
}

// G3: only configured groups have channels; known unselected groups count as
// not_selected and never carry inferred runtime state.
func TestM26_6_1ChannelsOnlyForSelectedGroups(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups: []*pbv1.GroupSummary{
			m26_6Group("gid-sel", "Selected", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-idle", "Unselected", pbv1.GroupTier_GROUP_TIER_DYADIC),
			m26_6Group("gid-pub", "Open swarm", pbv1.GroupTier_GROUP_TIER_PUBLIC),
		},
		discoveryCfg: m26_6DiscoveryResponse([]string{"gid-sel"}, []string{"gid-sel"}, false),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-sel", "active", "", true, true, true, 1796612289000),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	rows := make(map[string]discoveryGroupOptionDTO, len(options.Groups))
	for _, row := range options.Groups {
		rows[row.GroupID] = row
	}
	if rows["gid-sel"].RuntimeState != "active" {
		t.Fatalf("selected row = %+v", rows["gid-sel"])
	}
	if rows["gid-idle"].RuntimeState != "" || rows["gid-idle"].RuntimeReason != "" {
		t.Fatalf("unselected row inferred runtime: %+v", rows["gid-idle"])
	}
	if rows["gid-pub"].Eligible || rows["gid-pub"].ReasonCode != "PUBLIC_TIER" || rows["gid-pub"].RuntimeState != "" {
		t.Fatalf("ineligible row = %+v", rows["gid-pub"])
	}
	if options.RuntimeCounts.NotSelected != 2 {
		t.Fatalf("not_selected = %d, want 2 (idle + public)", options.RuntimeCounts.NotSelected)
	}
	if options.RuntimeCounts.Active != 1 || options.RuntimeCounts.NeedsAttention != 0 {
		t.Fatalf("runtime counts = %+v", options.RuntimeCounts)
	}
}

// G4: a saved ID that groups.list does not know still carries its daemon channel.
func TestM26_6_1StaleSavedIDSharesRuntime(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-known", "Known", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg: m26_6DiscoveryResponse(
			[]string{"gid-known", "legacy-gone"}, []string{"legacy-gone"}, false),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-known", "active", "", true, true, true, 1796612289000),
			m26_6_1Channel("legacy-gone", "unavailable", "not_joined", false, false, false, 0),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if len(options.StaleGroups) != 1 {
		t.Fatalf("stale rows = %+v", options.StaleGroups)
	}
	stale := options.StaleGroups[0]
	if stale.GroupID != "legacy-gone" || stale.RuntimeState != "unavailable" || stale.RuntimeReason != "not_joined" {
		t.Fatalf("stale row runtime = %+v", stale)
	}
	if !strings.Contains(strings.Join(options.Warnings, " | "), "not in your group list") {
		t.Fatalf("stale warning missing: %v", options.Warnings)
	}
}

// G5: (failing-first) a 0.29.0 daemon has no channel state; the projection must
// say so explicitly and never infer runtime from the static selection.
func TestM26_6_1ChannelsFallbackOldDaemon(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.29.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse([]string{"gid-a"}, []string{"gid-a"}, false),
		// A real M18.4 daemon ignores these fields; the fixture proves the gate
		// discards them rather than trusting the payload.
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-a", "active", "", true, true, true, 1796612289000),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if options.ChannelsSupported {
		t.Fatalf("channels_supported = true on 0.29.0 daemon: %+v", options)
	}
	if options.ChannelsReason != discoveryGroupReasonTooOld {
		t.Fatalf("channels_reason = %q, want %q", options.ChannelsReason, discoveryGroupReasonTooOld)
	}
	if len(options.GroupChannels) != 0 {
		t.Fatalf("old daemon channels = %+v", options.GroupChannels)
	}
	for _, row := range options.Groups {
		if row.RuntimeState != "" || row.RuntimeTopicDerived || row.RuntimeTopicJoined || row.RuntimeAdvertising {
			t.Fatalf("old daemon inferred runtime: %+v", row)
		}
	}
	if !options.Supported || !options.Groups[0].DiscoverSelected || !options.Groups[0].AdvertiseSelected {
		t.Fatalf("static selection changed: %+v", options)
	}
}

// G6: an unparsable daemon version is unknown, never active.
func TestM26_6_1ChannelsVersionUnknownFallback(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "garbage",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse([]string{"gid-a"}, []string{"gid-a"}, false),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	status := mgr.status(context.Background())
	if status.GroupChannelStateSupported {
		t.Fatalf("unknown version claimed channel support: %+v", status)
	}
	if status.GroupChannelStateReason != discoveryGroupReasonVersionUnknown {
		t.Fatalf("status channel reason = %q, want %q", status.GroupChannelStateReason, discoveryGroupReasonVersionUnknown)
	}
	router := m26RouterFor(mgr, store)
	env := m26_6Decode(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if env.OK || env.Code != "unsupported" {
		t.Fatalf("unknown version projection = %s", string(env.Data))
	}
}

// G7: (failing-first) the save response carries the refreshed runtime projection
// and channels, and the cache keeps them, without a second groups.list call.
func TestM26_6_1SetResponseCarriesRefreshedOptions(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse(nil, nil, false),
		discoveryChannelsAfterSet: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-a", "active", "", true, true, true, 1796612289000),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, false, []string{"gid-a"}, []string{"gid-a"}))
	env := m26_6Decode(t, raw)
	if !env.OK {
		t.Fatalf("discovery set failed: %s", string(raw))
	}
	var data struct {
		GroupChannels []discoveryGroupChannelDTO `json:"group_channels"`
		Options       *discoveryGroupOptionsDTO  `json:"options"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode set response: %v", err)
	}
	if len(data.GroupChannels) != 1 || data.GroupChannels[0].GroupID != "gid-a" || data.GroupChannels[0].State != "active" {
		t.Fatalf("set response channels = %+v", data.GroupChannels)
	}
	if data.Options == nil {
		t.Fatalf("set response has no options: %s", string(env.Data))
	}
	if !data.Options.ChannelsSupported || len(data.Options.GroupChannels) != 1 {
		t.Fatalf("refreshed options = %+v", data.Options)
	}
	var activeRow *discoveryGroupOptionDTO
	for i := range data.Options.Groups {
		if data.Options.Groups[i].GroupID == "gid-a" {
			activeRow = &data.Options.Groups[i]
		}
	}
	if activeRow == nil || activeRow.RuntimeState != "active" || !activeRow.RuntimeAdvertising {
		t.Fatalf("refreshed row = %+v", activeRow)
	}
	if mock.listGroupsHits != 1 {
		t.Fatalf("groups.list calls = %d, want 1", mock.listGroupsHits)
	}
	status := mgr.status(context.Background())
	if !status.GroupChannelStateSupported || len(status.GroupChannels) != 1 ||
		status.GroupChannels[0].State != "active" {
		t.Fatalf("status cache lost channels: %+v", status)
	}
}

// G8: a daemon that supports channel state but reports no channels must never
// be interpreted as active.
func TestM26_6_1NeverActiveWithoutDaemon(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse([]string{"gid-a"}, []string{"gid-a"}, false),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	if !options.ChannelsSupported {
		t.Fatalf("channels_supported = false, want true")
	}
	if len(options.GroupChannels) != 0 || options.RuntimeCounts != (discoveryRuntimeCountsDTO{}) {
		t.Fatalf("empty channels produced runtime claims: %+v / %+v", options.GroupChannels, options.RuntimeCounts)
	}
	for _, row := range options.Groups {
		if row.RuntimeState != "" || row.RuntimeAdvertising {
			t.Fatalf("row inferred active without a channel: %+v", row)
		}
	}
	if !strings.Contains(strings.Join(options.Warnings, " | "), "could not have their discovery channel state checked") {
		t.Fatalf("missing uncheckable warning: %v", options.Warnings)
	}
}

// G9: runtime warnings and counts cover the non-active reasons without warning
// on a healthy active channel.
func TestM26_6_1RuntimeWarningsAndCounts(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups: []*pbv1.GroupSummary{
			m26_6Group("gid-active", "Active", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-inactive", "Idle", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-notjoined", "Gone", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-nosecret", "NoKey", pbv1.GroupTier_GROUP_TIER_PRIVATE),
			m26_6Group("gid-topic", "NoTopic", pbv1.GroupTier_GROUP_TIER_PRIVATE),
		},
		discoveryCfg: m26_6DiscoveryResponse(
			[]string{"gid-active", "gid-inactive", "gid-notjoined", "gid-nosecret", "gid-topic"},
			nil, false),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-active", "active", "", true, true, true, 1796612289000),
			m26_6_1Channel("gid-inactive", "inactive", "topic_not_joined", true, false, false, 0),
			m26_6_1Channel("gid-notjoined", "unavailable", "not_joined", false, false, false, 0),
			m26_6_1Channel("gid-nosecret", "unavailable", "no_secret", false, false, false, 0),
			m26_6_1Channel("gid-topic", "unavailable", "topic_unavailable", false, false, false, 0),
		},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	options := m26_6_1Options(t, router.handleDebridSourceDiscoveryGroups(context.Background(), nil))
	wantCounts := discoveryRuntimeCountsDTO{Active: 1, Inactive: 1, Unavailable: 3, NeedsAttention: 4}
	if options.RuntimeCounts != wantCounts {
		t.Fatalf("runtime counts = %+v, want %+v", options.RuntimeCounts, wantCounts)
	}
	joined := strings.Join(options.Warnings, " | ")
	for _, want := range []string{
		"not joined by this peerpolisd",
		"no group key material",
		"not joined right now",
		"could not have their discovery channel state checked",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing warning %q in %v", want, options.Warnings)
		}
	}
}

// G10: a projection failure after a successful save omits options, warns
// truthfully and does not fail the save.
func TestM26_6_1ProjectionFailureAfterSave(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse(nil, nil, false),
		listGroupsErr:    errors.New("groups.list failed"),
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	router := m26RouterFor(mgr, store)
	raw := router.handleDebridSourceDiscoverySet(context.Background(),
		m26_6DiscoveryBody(t, false, false, []string{"gid-a"}, nil))
	env := m26_6Decode(t, raw)
	if !env.OK {
		t.Fatalf("save must succeed despite projection failure: %s", string(raw))
	}
	var data struct {
		Options  *discoveryGroupOptionsDTO `json:"options"`
		Warnings []string                  `json:"warnings"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode set response: %v", err)
	}
	if data.Options != nil {
		t.Fatalf("options should be omitted on projection failure: %+v", data.Options)
	}
	if !strings.Contains(strings.Join(data.Warnings, " | "), "selector state could not be refreshed") {
		t.Fatalf("missing projection-failure warning: %v", data.Warnings)
	}
}

// G11: status carries live channels and keeps them marked stale offline.
func TestM26_6_1StatusCachesAndMarksChannels(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		discoveryEnabled: true,
		version:          "0.30.0",
		groups:           []*pbv1.GroupSummary{m26_6Group("gid-a", "Band", pbv1.GroupTier_GROUP_TIER_PRIVATE)},
		discoveryCfg:     m26_6DiscoveryResponse([]string{"gid-a"}, []string{"gid-a"}, false),
		discoveryChannels: []*pbv1.DebridSourceGroupChannel{
			m26_6_1Channel("gid-a", "active", "", true, true, true, 1796612289000),
		},
	}
	mgr, _, _ := newM26SourceTestManager(t, mock)
	warm := mgr.status(context.Background())
	if !warm.GroupChannelStateSupported {
		t.Fatalf("live status claimed no channel support: %+v", warm)
	}
	if warm.GroupChannelStateReason != "" {
		t.Fatalf("live status reason = %q", warm.GroupChannelStateReason)
	}
	if len(warm.GroupChannels) != 1 || warm.GroupChannels[0].State != "active" {
		t.Fatalf("live status channels = %+v", warm.GroupChannels)
	}
	if warm.GroupChannelCounts.Active != 1 {
		t.Fatalf("live status counts = %+v", warm.GroupChannelCounts)
	}
	if warm.GroupChannelsCheckedAtMS <= 0 || warm.GroupChannelsStale {
		t.Fatalf("live status timestamp/stale = %d/%v", warm.GroupChannelsCheckedAtMS, warm.GroupChannelsStale)
	}
	if err := mgr.client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	offline := mgr.status(context.Background())
	if offline.DaemonConnected {
		t.Fatal("daemon still connected")
	}
	if !offline.GroupChannelsStale {
		t.Fatalf("offline channels not marked stale: %+v", offline)
	}
	if offline.GroupChannelStateSupported {
		t.Fatalf("offline status claimed live support: %+v", offline)
	}
	if offline.GroupChannelStateReason != discoveryGroupReasonOffline {
		t.Fatalf("offline channel reason = %q", offline.GroupChannelStateReason)
	}
	if len(offline.GroupChannels) != 1 || offline.GroupChannels[0].State != "active" {
		t.Fatalf("offline status lost cached channels: %+v", offline.GroupChannels)
	}
	if offline.GroupChannelCounts.Active != 1 {
		t.Fatalf("offline status counts = %+v", offline.GroupChannelCounts)
	}
}
