package resolvers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

type countingExternalResolver struct {
	calls atomic.Int32
}

func (c *countingExternalResolver) ID() string    { return "ext-counter" }
func (c *countingExternalResolver) Kind() string  { return "http_addon" }
func (c *countingExternalResolver) Name() string  { return "Counting Addon" }
func (c *countingExternalResolver) Priority() int { return 1 }

func (c *countingExternalResolver) Resolve(_ context.Context, _ metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	c.calls.Add(1)
	return []StreamCandidate{{
		CandidateID: "ext-cand-1",
		Tier:        4,
		SourceLabel: "External Addon",
		Codec:       "FLAC",
		BitrateKbps: 1000,
		Seeders:     50,
		MagnetURI:   "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
	}}, nil
}

type staticExternalLoader struct {
	resolvers []ExternalResolver
}

func (s *staticExternalLoader) LoadExternalResolvers(context.Context) ([]ExternalResolver, error) {
	return s.resolvers, nil
}

func TestStreamResolverNetworkProfilesAndStrictOfflineMode(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	db, err := library.Open(ctx, filepath.Join(tmp, "net.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()
	pinStore := library.NewOfflinePinStore(db)

	// Create a pinned offline file on disk.
	offlineFile := filepath.Join(tmp, "pinned-one-more-time.flac")
	if err := os.WriteFile(offlineFile, []byte("fLaC-pinned-audio"), 0o644); err != nil {
		t.Fatalf("write offlineFile: %v", err)
	}
	if _, err := pinStore.UpsertPin(ctx, library.OfflinePin{
		PinID:         "pin-1",
		ScopeType:     library.OfflineScopeTrack,
		ScopeID:       "rec-1",
		TrackKey:      "rec-1",
		RecordingMBID: "rec-1",
		Title:         "One More Time",
		Artist:        "Daft Punk",
		Album:         "Discovery",
		LocalPath:     offlineFile,
		SizeBytes:     17,
		Status:        library.OfflineStatusPinned,
	}); err != nil {
		t.Fatalf("UpsertPin: %v", err)
	}

	// Mock daemon hosting both a FLAC lossless candidate and an OPUS balanced candidate.
	mockDaemon := &fakeDaemonClient{
		connected: true,
		status:    daemon.DaemonStatus{Connected: true, UserID: "me-user"},
		groups: []*pbv1.GroupSummary{
			{GroupId: "grp-priv", Name: "Private Crew", Tier: pbv1.GroupTier_GROUP_TIER_PRIVATE},
		},
		hits: []*pbv1.SearchHit{
			{
				GroupId:         "grp-priv",
				GroupName:       "Private Crew",
				FileName:        "Daft Punk - Aerodynamic.flac",
				MimeType:        "audio/flac",
				PiecesRootHex:   "pr-flac",
				InfoHashV2Hex:   "ih-flac",
				SizeBytes:       40_000_000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				Remote:          true,
				Tags: map[string]string{
					"artist":      "Daft Punk",
					"album":       "Discovery",
					"title":       "Aerodynamic",
					"duration_ms": "210000",
				},
			},
			{
				GroupId:         "grp-priv",
				GroupName:       "Private Crew",
				FileName:        "Daft Punk - Aerodynamic.opus",
				MimeType:        "audio/opus",
				PiecesRootHex:   "pr-opus",
				InfoHashV2Hex:   "ih-opus",
				SizeBytes:       5_000_000,
				SwarmVisibility: pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
				Remote:          true,
				Tags: map[string]string{
					"artist":      "Daft Punk",
					"album":       "Discovery",
					"title":       "Aerodynamic",
					"duration_ms": "210000",
				},
			},
		},
		// UI Milestone 29: playable local swarms keep the profile ranking path.
		swarmHealth: map[string]*pbv1.SwarmStatus{
			"grp-priv|ih-flac": {ConnectedSeeders: 3, ActivePeers: 4, Complete: true},
			"grp-priv|ih-opus": {ConnectedSeeders: 3, ActivePeers: 4, Complete: true},
		},
	}

	extProv := &countingExternalResolver{}
	resolver := NewStreamResolver(mockDaemon, "lossless")
	resolver.SetOfflinePinLookup(pinStore)
	resolver.SetExternalProviderLoader(&staticExternalLoader{resolvers: []ExternalResolver{extProv}})

	netCfg := config.DefaultSettings().Network // WiFi=lossless, Metered=balanced

	unpinnedTrack := metadata.TrackMeta{
		RecordingMBID: "rec-unpinned",
		Title:         "Aerodynamic",
		ArtistName:    "Daft Punk",
		AlbumTitle:    "Discovery",
		DurationMS:    210_000,
	}

	// 1. On Wi-Fi -> effective quality profile is "lossless" -> picks FLAC first.
	resolver.SetNetworkPolicy(config.NetworkState{ConnectionType: config.ConnWiFi, IsCharging: true}, netCfg)
	wifiRes, err := resolver.Resolve(ctx, unpinnedTrack, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve wifi: %v", err)
	}
	if wifiRes.EffectiveQualityProfile != "lossless" || wifiRes.OfflineMode {
		t.Fatalf("unexpected wifi policy flags: %+v", wifiRes)
	}
	if wifiRes.Best == nil || wifiRes.Best.Codec != "FLAC" {
		t.Fatalf("expected FLAC best candidate on Wi-Fi lossless profile, got %+v", wifiRes.Best)
	}

	// 2. Switch to Metered -> effective quality profile switches automatically to "balanced" -> picks OPUS first.
	resolver.SetNetworkPolicy(config.NetworkState{ConnectionType: config.ConnMetered, IsCharging: false}, netCfg)
	meteredRes, err := resolver.Resolve(ctx, unpinnedTrack, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve metered: %v", err)
	}
	if meteredRes.EffectiveQualityProfile != "balanced" {
		t.Fatalf("expected effective_quality_profile=balanced on metered, got %q", meteredRes.EffectiveQualityProfile)
	}
	if meteredRes.Best == nil || meteredRes.Best.Codec != "OPUS" {
		t.Fatalf("expected OPUS best candidate on Metered balanced profile, got %+v", meteredRes.Best)
	}

	// 3. Offline Mode (even with daemon offline!) -> pinned track resolves strictly to Tier 1 file:// without hitting remote/external!
	// UI Milestone 29: online auto mode may query external for weak group hits in
	// steps 1-2, so the offline assertion is a delta (no new calls from here on).
	callsBeforeOffline := extProv.calls.Load()
	mockDaemon.connected = false
	netCfgForced := netCfg
	netCfgForced.OfflineModeForced = true
	resolver.SetNetworkPolicy(config.NetworkState{ConnectionType: config.ConnWiFi, IsCharging: true}, netCfgForced)

	pinnedTrack := metadata.TrackMeta{
		RecordingMBID: "rec-1",
		Title:         "One More Time",
		ArtistName:    "Daft Punk",
		AlbumTitle:    "Discovery",
	}
	incExt := true
	offPinned, err := resolver.Resolve(ctx, pinnedTrack, ResolveOptions{IncludeExternal: &incExt})
	if err != nil {
		t.Fatalf("Resolve offline pinned: %v", err)
	}
	if !offPinned.OfflineMode || offPinned.Best == nil {
		t.Fatalf("expected offline pinned candidate, got %+v", offPinned)
	}
	if offPinned.Best.Tier != 1 || !offPinned.Best.IsLocal ||
		offPinned.Best.ProviderName != "Local Library (origin unknown)" ||
		offPinned.Best.SourceLabel == "Offline Pinned" ||
		!strings.HasPrefix(offPinned.Best.StreamURL, "file://") {
		t.Fatalf("expected Tier 1 local file:// candidate with honest origin fallback, got %+v", offPinned.Best)
	}
	if delta := extProv.calls.Load() - callsBeforeOffline; delta != 0 {
		t.Fatalf("external addon MUST NOT be queried in offline mode, got %d new calls", delta)
	}

	// 4. Unpinned track in offline mode -> skips remote/external queries and returns clean warning.
	offMiss, err := resolver.Resolve(ctx, metadata.TrackMeta{
		RecordingMBID: "rec-missing",
		Title:         "Not Pinned",
		ArtistName:    "Nobody",
	}, ResolveOptions{IncludeExternal: &incExt})
	if err != nil {
		t.Fatalf("Resolve offline miss: %v", err)
	}
	if !offMiss.OfflineMode || offMiss.Best != nil || offMiss.Warning == "" {
		t.Fatalf("expected clean offline miss with warning, got %+v", offMiss)
	}
	if delta := extProv.calls.Load() - callsBeforeOffline; delta != 0 {
		t.Fatalf("external addon MUST NOT be queried for unpinned track in offline mode, got %d new calls", delta)
	}
}

func TestTier0SyncNetworkPolicyDeferralAndForceOverride(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := library.Open(ctx, filepath.Join(tmp, "t0.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()
	libStore := library.NewLibraryStore(db)

	netCfg := config.DefaultSettings().Network // WiFiOnlyTier0Sync=true
	netCfg.ChargingOnlySync = true

	curState := config.NetworkState{ConnectionType: config.ConnMetered, IsCharging: false}

	mgr := library.NewTier0SyncManager(
		libStore,
		nil,
		filepath.Join(tmp, "sync"),
		filepath.Join(tmp, "remote"),
	).WithNetworkPolicy(func() config.NetworkPolicyDecision {
		return config.EvaluateNetworkPolicy(curState, netCfg, "lossless")
	})

	// 1. Metered -> deferred_metered
	resMetered, err := mgr.RunSync(ctx)
	if err != nil {
		t.Fatalf("RunSync metered: %v", err)
	}
	if !resMetered.Deferred || resMetered.DeferReason != config.DeferReasonMetered {
		t.Fatalf("expected deferred_metered, got %+v", resMetered)
	}

	// 2. Wi-Fi but not charging (with charging_only_sync=true) -> deferred_not_charging
	curState = config.NetworkState{ConnectionType: config.ConnWiFi, IsCharging: false}
	resNoCharge, err := mgr.RunSync(ctx)
	if err != nil {
		t.Fatalf("RunSync not charging: %v", err)
	}
	if !resNoCharge.Deferred || resNoCharge.DeferReason != config.DeferReasonNotCharging {
		t.Fatalf("expected deferred_not_charging, got %+v", resNoCharge)
	}

	// 3. Offline -> deferred offline
	curState = config.NetworkState{ConnectionType: config.ConnOffline, IsCharging: true}
	resOffline, err := mgr.RunSync(ctx)
	if err != nil {
		t.Fatalf("RunSync offline: %v", err)
	}
	if !resOffline.Deferred || resOffline.DeferReason != config.DeferReasonOffline {
		t.Fatalf("expected deferred offline, got %+v", resOffline)
	}

	// 4. Manual force=true bypasses deferral cleanly!
	resForced, err := mgr.RunSyncWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("RunSyncWithOptions force: %v", err)
	}
	if resForced.Deferred {
		t.Fatalf("expected force=true to bypass policy deferral, got %+v", resForced)
	}
}
