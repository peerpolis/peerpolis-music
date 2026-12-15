package resolvers

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	defaultProviderTimeout      = 25 * time.Second
	defaultInspectTimeout       = 20000 // ms
	defaultInspectRPCTimeout    = 25 * time.Second
	defaultOpenFallbackMaxTries = 3
)

type traceCollectorKey struct{}

type resolverTraceCollector struct {
	mu             sync.Mutex
	steps          []debuglog.ResolverQueryStep
	discarded      int
	discardSamples []string
}

func withTraceCollector(ctx context.Context) (context.Context, *resolverTraceCollector) {
	tc := &resolverTraceCollector{}
	return context.WithValue(ctx, traceCollectorKey{}, tc), tc
}

func appendTraceQueryStep(ctx context.Context, step debuglog.ResolverQueryStep) {
	if ctx == nil {
		return
	}
	tc, ok := ctx.Value(traceCollectorKey{}).(*resolverTraceCollector)
	if !ok || tc == nil {
		return
	}
	tc.mu.Lock()
	tc.steps = append(tc.steps, step)
	tc.discarded += step.DiscardedItems
	for _, s := range step.DiscardSamples {
		if len(tc.discardSamples) >= 12 {
			break
		}
		tc.discardSamples = append(tc.discardSamples, s)
	}
	tc.mu.Unlock()
}

func appendTraceDiscard(ctx context.Context, reason string) {
	if ctx == nil || strings.TrimSpace(reason) == "" {
		return
	}
	tc, ok := ctx.Value(traceCollectorKey{}).(*resolverTraceCollector)
	if !ok || tc == nil {
		return
	}
	tc.mu.Lock()
	tc.discarded++
	if len(tc.discardSamples) < 12 {
		tc.discardSamples = append(tc.discardSamples, reason)
	}
	tc.mu.Unlock()
}

// DaemonClient defines the narrow peerpolisd RPC surface required by the Tier 1-3 resolver.
type DaemonClient interface {
	IsConnected() bool
	Status() daemon.DaemonStatus
	ListGroups(ctx context.Context) ([]*pbv1.GroupSummary, error)
	ListShareMounts(ctx context.Context, groupID string) (*pbv1.ListSharesResponse, error)
	ListStorageLeases(ctx context.Context, groupID string) (*pbv1.ListPoolLeasesResponse, error)
	Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error)
	GetSwarmHealth(ctx context.Context, groupID, infoHashV2Hex string) (*pbv1.SwarmStatus, error)
	BuildStreamURL(hitStreamURL, groupID, piecesRootHex string) string
}

// DaemonLibraryLookup is an optional sub-interface implemented by daemon.Client
// allowing fast local library pin lookup without invoking networked Search RPCs.
type DaemonLibraryLookup interface {
	SupportsLibrary() bool
	ListLibraryPins(ctx context.Context, kind, cursor string, limit uint32) (*pbv1.ListLibraryPinsResponse, error)
	ResolveLibraryPath(ctx context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error)
}

// StoreProviderLoader dynamically constructs active Tier 4 providers from library.AddonsStore.
type StoreProviderLoader struct {
	store      *library.AddonsStore
	httpClient *http.Client
	userAgent  string
	logger     *slog.Logger
	metaCache  *MetaInfoCache
}

// NewStoreProviderLoader creates an ExternalProviderLoader backed by store.
func NewStoreProviderLoader(store *library.AddonsStore, httpClient *http.Client, userAgent string) *StoreProviderLoader {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultProviderTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent()
	}
	return &StoreProviderLoader{
		store:      store,
		httpClient: httpClient,
		userAgent:  userAgent,
		logger:     slog.Default(),
	}
}

// WithLogger attaches a structured logger to providers constructed by the loader.
func (l *StoreProviderLoader) WithLogger(logger *slog.Logger) *StoreProviderLoader {
	if logger != nil {
		l.logger = logger
	}
	return l
}

// WithMetaInfoCache attaches the client metainfo cache so providers write
// resolved .torrent bytes through (UI M26.7).
func (l *StoreProviderLoader) WithMetaInfoCache(cache *MetaInfoCache) *StoreProviderLoader {
	if l != nil {
		l.metaCache = cache
	}
	return l
}

// LoadExternalResolvers builds all enabled Tier 4 resolvers ordered by configured priority.
func (l *StoreProviderLoader) LoadExternalResolvers(ctx context.Context) ([]ExternalResolver, error) {
	if l == nil || l.store == nil {
		return nil, nil
	}
	snap, err := l.store.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ExternalResolver, 0, len(snap.Providers))
	for _, a := range snap.HTTPAddons {
		if a.Enabled {
			out = append(out, NewHTTPAddonResolver(a, l.httpClient, l.userAgent))
		}
	}
	for _, t := range snap.TorznabIndexers {
		if t.Enabled {
			out = append(out, NewTorznabResolver(t, l.httpClient, l.userAgent).WithLogger(l.logger).WithMetaInfoCache(l.metaCache))
		}
	}
	for _, p := range snap.SubprocessPlugins {
		if p.Enabled && p.Available {
			out = append(out, NewSubprocessPluginResolver(p))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority() != out[j].Priority() {
			return out[i].Priority() < out[j].Priority()
		}
		return out[i].ID() < out[j].ID()
	})
	return out, nil
}

// StreamResolver orchestrates 4-tier resolution across PeerPolis (Tiers 1-3) and
// user-configured External Addons / Torznab / Local Subprocess Plugins (Tier 4).
type StreamResolver struct {
	daemon         DaemonClient
	externalBridge ExternalTorrentBridge
	archiveBridge  ArchiveBridge
	youtubeBridge  YouTubeBridge
	matcher        *TrackMatcher

	mu                    sync.RWMutex
	logger                *slog.Logger
	debugMgr              *debuglog.Manager
	downloadHTTPClient    *http.Client
	userAgent             string
	defaultQuality        string
	preferPeerPolisGroups bool
	sourceOrder           []string
	minTorrentSeeders     int
	externalFallbackMode  string
	providerLoader        ExternalProviderLoader
	externalResolvers     []ExternalResolver
	offlinePins           OfflinePinLookup
	trackSourceCache      *library.TrackSourceCache
	affinityStore         SourceAffinityStore
	albumTracksLookup     func(ctx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta
	cacheMu               sync.Mutex
	expandInFlight        map[string]bool
	expandedAt            map[string]time.Time
	expandWG              sync.WaitGroup
	debrid                *DebridService
	prefetch              *PrefetchManager
	metaInfoCache         *MetaInfoCache
	trackerProvider       ManagedTrackerProvider
	trackerObserver       TrackerObserver
	trackerInjection      bool
	trackerInspectLearn   string
	trackerInspectEpochMS int64
	networkPolicyActive   bool
	networkState          config.NetworkState
	networkCfg            config.NetworkSettings
}

// NewStreamResolver constructs a 4-tier StreamResolver backed by daemonClient.
// If daemonClient also implements ExternalTorrentBridge, it is automatically wired for Tier 4 opens.
func NewStreamResolver(daemonClient DaemonClient, defaultQuality string) *StreamResolver {
	r := &StreamResolver{
		daemon:                daemonClient,
		matcher:               NewTrackMatcher(),
		logger:                slog.Default(),
		userAgent:             defaultUserAgent(),
		defaultQuality:        normalizeQuality(defaultQuality),
		preferPeerPolisGroups: true,
		sourceOrder:           DefaultSourceOrder(),
		expandInFlight:        make(map[string]bool),
		expandedAt:            make(map[string]time.Time),
		minTorrentSeeders:     config.DefaultWeakTorrentMinSeeders,
		externalFallbackMode:  FallbackAuto,
	}
	if bridge, ok := daemonClient.(ExternalTorrentBridge); ok {
		r.externalBridge = bridge
	}
	// Register the archive and YouTube resolvers whenever the daemon type
	// exposes the RPCs. Capability probing finishes asynchronously after
	// NewStreamResolver, so the resolver re-checks SupportsArchive/SupportsYouTube
	// on every call.
	if bridge, ok := daemonClient.(ArchiveBridge); ok {
		r.archiveBridge = bridge
		r.externalResolvers = append(r.externalResolvers, NewArchiveResolver(bridge))
	}
	if bridge, ok := daemonClient.(YouTubeBridge); ok {
		r.youtubeBridge = bridge
		r.externalResolvers = append(r.externalResolvers, NewYouTubeResolver(bridge))
	}
	return r
}

// SetLogger attaches a structured logger to StreamResolver.
func (r *StreamResolver) SetLogger(logger *slog.Logger) {
	if logger == nil {
		return
	}
	r.mu.Lock()
	r.logger = logger
	r.mu.Unlock()
}

// SetDebugManager attaches the unified Debug Mode manager for resolver/playback trace capture.
func (r *StreamResolver) SetDebugManager(mgr *debuglog.Manager) {
	r.mu.Lock()
	r.debugMgr = mgr
	r.mu.Unlock()
}

func (r *StreamResolver) debugManager() *debuglog.Manager {
	r.mu.RLock()
	mgr := r.debugMgr
	r.mu.RUnlock()
	return mgr
}

// SetDownloadHTTPClient configures the HTTP client and User-Agent used for lazy download_url resolution.
func (r *StreamResolver) SetDownloadHTTPClient(client *http.Client, userAgent string) {
	r.mu.Lock()
	r.downloadHTTPClient = client
	if strings.TrimSpace(userAgent) != "" {
		r.userAgent = strings.TrimSpace(userAgent)
	}
	r.mu.Unlock()
}

func (r *StreamResolver) log() *slog.Logger {
	r.mu.RLock()
	l := r.logger
	r.mu.RUnlock()
	if l != nil {
		return l
	}
	return slog.Default()
}

// SetExternalBridge configures the ExternalTorrentBridge used by OpenCandidate for Tier 4 streams.
func (r *StreamResolver) SetExternalBridge(bridge ExternalTorrentBridge) {
	r.mu.Lock()
	r.externalBridge = bridge
	r.mu.Unlock()
}

// SetDebridRegistry attaches the Debrid provider registry used to enrich Tier 4 candidates.
func (r *StreamResolver) SetDebridRegistry(reg *DebridProviderRegistry) {
	r.mu.Lock()
	svc := r.debrid
	r.mu.Unlock()
	if svc == nil {
		svc = NewDebridService(r.externalBridge, r.matcher)
		svc.SetLogger(r.log())
		r.mu.Lock()
		r.debrid = svc
		r.mu.Unlock()
	}
	svc.SetRegistry(reg)
}

// SetDebridPreferences toggles Debrid enrichment and its ranking promotion.
func (r *StreamResolver) SetDebridPreferences(enabled, preferDebridOverSwarm bool) {
	r.mu.Lock()
	svc := r.debrid
	if svc == nil {
		svc = NewDebridService(r.externalBridge, r.matcher)
		r.debrid = svc
	}
	r.mu.Unlock()
	svc.SetEnabled(enabled)
	svc.SetPreferDebrid(preferDebridOverSwarm)
}

// DebridService exposes the service for wiring the availability cache and invalidation.
func (r *StreamResolver) DebridService() *DebridService {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.debrid == nil {
		r.debrid = NewDebridService(r.externalBridge, r.matcher)
	}
	return r.debrid
}

// SetPrefetchManager attaches the warm registry used to pin prefetched candidates.
// InvalidatePrefetched drops all live warm entries for a track after a prefetched
// candidate failed to open, so retries perform a normal resolve instead of pinning a
// bad URL for the TTL.
func (r *StreamResolver) InvalidatePrefetched(trackKey string) int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	pm := r.prefetch
	r.mu.RUnlock()
	if pm == nil {
		return 0
	}
	return pm.InvalidateTrack(trackKey)
}

func (r *StreamResolver) SetPrefetchManager(pm *PrefetchManager) {
	r.mu.Lock()
	r.prefetch = pm
	r.mu.Unlock()
}

// SetMetaInfoCache attaches the client hash-named metainfo cache so lazy
// download_url resolution writes verified .torrent bytes through (UI M26.7).
func (r *StreamResolver) SetMetaInfoCache(cache *MetaInfoCache) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.metaInfoCache = cache
	r.mu.Unlock()
}

func (r *StreamResolver) metaInfoCacheSnapshot() *MetaInfoCache {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.metaInfoCache
}

// SetTrackerProvider attaches the managed tracker read seam. Attaching a
// provider does not enable injection: the resolver stays gated until
// SetTrackerInjectionEnabled(true), which only the app may do once the
// connected daemon reports the core group-merge guard capability.
func (r *StreamResolver) SetTrackerProvider(provider ManagedTrackerProvider) {
	r.mu.Lock()
	r.trackerProvider = provider
	r.mu.Unlock()
}

// SetTrackerObserver attaches the passive observation sink used by Resolve and
// OpenBestCandidate. Observation is independent of injection and always on.
func (r *StreamResolver) SetTrackerObserver(observer TrackerObserver) {
	r.mu.Lock()
	r.trackerObserver = observer
	r.mu.Unlock()
}

// SetTrackerInjectionEnabled toggles managed-tracker injection. Default false
// (gated). The app enables it only for a guard-capable daemon in Option B.
func (r *StreamResolver) SetTrackerInjectionEnabled(enabled bool) {
	r.mu.Lock()
	r.trackerInjection = enabled
	r.mu.Unlock()
}

// TrackerInjectionMode reports "gated" or "active" for trackers.usage.
func (r *StreamResolver) TrackerInjectionMode() string {
	r.mu.RLock()
	enabled := r.trackerInjection
	r.mu.RUnlock()
	if enabled {
		return TrackerInjectionActive
	}
	return TrackerInjectionGated
}

// TrackerInspectLearning reports the inferred inspect Trackers-field support.
func (r *StreamResolver) TrackerInspectLearning() string {
	r.mu.RLock()
	learning := r.trackerInspectLearn
	r.mu.RUnlock()
	if learning == "" {
		return inspectLearningUnknown
	}
	return learning
}

// ResetTrackerInspectLearning forgets the inferred state (daemon reconnect or
// address change).
func (r *StreamResolver) ResetTrackerInspectLearning() {
	r.mu.Lock()
	r.trackerInspectLearn = inspectLearningUnknown
	r.trackerInspectEpochMS = 0
	r.mu.Unlock()
}

// SyncTrackerInspectEpoch resets the inferred inspect state when the daemon
// capability probe epoch changes, so a restart/upgrade at the same address does
// not keep a stale supported/unsupported note. A zero epoch (older daemon that
// does not report a probe time) is ignored; reconnects call the explicit reset.
func (r *StreamResolver) SyncTrackerInspectEpoch(probedAtUnixMS int64) {
	if probedAtUnixMS <= 0 {
		return
	}
	r.mu.Lock()
	if r.trackerInspectEpochMS != probedAtUnixMS {
		r.trackerInspectLearn = inspectLearningUnknown
		r.trackerInspectEpochMS = probedAtUnixMS
	}
	r.mu.Unlock()
}

func (r *StreamResolver) trackerObserverSnapshot() TrackerObserver {
	r.mu.RLock()
	observer := r.trackerObserver
	r.mu.RUnlock()
	return observer
}

// buildRequestTrackers returns the request-local tracker list: source-first,
// managed public second, strict combined cap, or the source untouched when
// injection is gated, background-disabled, providerless, empty, or failing.
// The source slice is never mutated.
func (r *StreamResolver) buildRequestTrackers(ctx context.Context, source []string) ([]string, []string) {
	r.mu.RLock()
	provider := r.trackerProvider
	enabled := r.trackerInjection
	r.mu.RUnlock()
	if !enabled || provider == nil || managedTrackersDisabled(ctx) {
		return source, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, trackerProviderLookupTimeout)
	managed, err := provider.EnabledOpenTrackers(lookupCtx, trackerMaxRequestTrackers)
	cancel()
	if err != nil {
		r.log().Warn("managed tracker lookup failed", "error", err)
		return source, nil
	}
	if len(managed) == 0 {
		return source, nil
	}
	merged, added := mergeManagedTrackers(source, managed)
	return merged, added
}

// NetworkSnapshot reports the effective offline/metered state for prefetch gating.
func (r *StreamResolver) NetworkSnapshot() (offline bool, metered bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.networkPolicyActive {
		return false, false
	}
	dec := config.EvaluateNetworkPolicy(r.networkState, r.networkCfg, r.defaultQuality)
	return dec.EffectiveOffline, config.NormalizeConnectionType(r.networkState.ConnectionType) == config.ConnMetered
}

// SetExternalProviderLoader attaches a dynamic provider source (e.g., library.AddonsStore).
func (r *StreamResolver) SetExternalProviderLoader(loader ExternalProviderLoader) {
	r.mu.Lock()
	r.providerLoader = loader
	r.mu.Unlock()
}

// SetDefaultQuality updates the default audio quality profile ("lossless", "balanced", "fastest").
func (r *StreamResolver) SetDefaultQuality(profile string) {
	r.mu.Lock()
	r.defaultQuality = normalizeQuality(profile)
	r.mu.Unlock()
}

// SetPreferences atomically updates quality profile, PeerPolis preference, and external fallback mode.
func (r *StreamResolver) SetPreferences(qualityProfile string, preferPeerPolisGroups bool, externalFallbackMode string) {
	r.mu.Lock()
	r.defaultQuality = normalizeQuality(qualityProfile)
	r.preferPeerPolisGroups = preferPeerPolisGroups
	r.externalFallbackMode = normalizeFallbackMode(externalFallbackMode)
	r.mu.Unlock()
}

// SetSourceOrder updates the persisted remote source priority order.
func (r *StreamResolver) SetSourceOrder(order []string) {
	r.mu.Lock()
	r.sourceOrder = NormalizeSourceOrder(order)
	r.mu.Unlock()
}

// SetMinTorrentSeeders updates the minimum seeder threshold below which an
// uncached torrent is treated as weak (triggering configured fallback).
func (r *StreamResolver) SetMinTorrentSeeders(minSeeders int) {
	r.mu.Lock()
	r.minTorrentSeeders = NormalizeMinTorrentSeeders(minSeeders)
	r.mu.Unlock()
}

// SetYouTubeBridge sets/replaces the Core M20.3 YouTubeBridge and ensures a
// YouTubeResolver is registered when bridge is non-nil.
func (r *StreamResolver) SetYouTubeBridge(bridge YouTubeBridge) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.youtubeBridge = bridge
	for i, p := range r.externalResolvers {
		if p != nil && p.Kind() == ProviderKindYouTubeMusic {
			if bridge == nil {
				r.externalResolvers = append(r.externalResolvers[:i], r.externalResolvers[i+1:]...)
			} else {
				r.externalResolvers[i] = NewYouTubeResolver(bridge)
			}
			return
		}
	}
	if bridge != nil {
		r.externalResolvers = append(r.externalResolvers, NewYouTubeResolver(bridge))
	}
}

// RankingPolicy returns the effective SourceRankingPolicy for optional resolve overrides.
func (r *StreamResolver) RankingPolicy(opts ResolveOptions) SourceRankingPolicy {
	r.mu.RLock()
	_, quality := r.effectiveNetworkPolicyLocked()
	preferPeerPolis := r.preferPeerPolisGroups
	sourceOrder := append([]string(nil), r.sourceOrder...)
	debridSvc := r.debrid
	r.mu.RUnlock()

	if strings.TrimSpace(opts.QualityProfile) != "" {
		quality = normalizeQuality(opts.QualityProfile)
	}
	if opts.PreferPeerPolisGroups != nil {
		preferPeerPolis = *opts.PreferPeerPolisGroups
	}
	if len(opts.SourceOrder) > 0 {
		sourceOrder = opts.SourceOrder
	}
	preferDebrid := false
	if debridSvc != nil {
		preferDebrid = debridSvc.PreferDebrid()
	} else {
		preferDebrid = true
	}
	return SourceRankingPolicy{
		SourceOrder:           NormalizeSourceOrder(sourceOrder),
		QualityProfile:        quality,
		PreferPeerPolisGroups: preferPeerPolis,
		PreferDebridOverSwarm: preferDebrid,
	}
}

// SetOfflinePinLookup attaches the SQLite offline_pins lookup for zero-network Tier 1 playback.
func (r *StreamResolver) SetOfflinePinLookup(lookup OfflinePinLookup) {
	r.mu.Lock()
	r.offlinePins = lookup
	r.mu.Unlock()
}

// SetNetworkPolicy attaches live NetworkState and persisted NetworkSettings so StreamResolver
// automatically switches Wi-Fi vs. metered quality profiles and enforces offline mode.
func (r *StreamResolver) SetNetworkPolicy(state config.NetworkState, netCfg config.NetworkSettings) {
	r.mu.Lock()
	r.networkPolicyActive = true
	r.networkState = state
	r.networkCfg = netCfg
	r.mu.Unlock()
}

func (r *StreamResolver) effectiveNetworkPolicyLocked() (effectiveOffline bool, effectiveQuality string) {
	if !r.networkPolicyActive {
		return false, r.defaultQuality
	}
	dec := config.EvaluateNetworkPolicy(r.networkState, r.networkCfg, r.defaultQuality)
	return dec.EffectiveOffline, normalizeQuality(dec.EffectiveQualityProfile)
}

// RegisterExternalResolver registers a static Tier 4 provider (used by unit tests or extensions).
func (r *StreamResolver) RegisterExternalResolver(ext ExternalResolver) {
	if ext == nil {
		return
	}
	r.mu.Lock()
	r.externalResolvers = append(r.externalResolvers, ext)
	r.mu.Unlock()
}

// candidateLocalPlayable reports whether a Tier 1-3 candidate can start playback
// now (UI Milestone 29): it must have a stream URL and either a local copy, a
// complete swarm, or at least one connected seeder. Merely existing is not enough.
func candidateLocalPlayable(candidate StreamCandidate) bool {
	if candidate.Tier <= 0 || candidate.Tier >= TierExternal {
		return false
	}
	if strings.TrimSpace(candidate.StreamURL) == "" {
		return false
	}
	return candidate.IsLocal || candidate.Complete || candidate.Seeders > 0
}

// Resolve finds and ranks playable streams across Tiers 1-4 according to preferences.
func (r *StreamResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) (ResolveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	startedAt := time.Now()
	progress := opts.Progress

	r.mu.RLock()
	effectiveOffline, quality := r.effectiveNetworkPolicyLocked()
	preferPeerPolis := r.preferPeerPolisGroups
	sourceOrder := append([]string(nil), r.sourceOrder...)
	minSeeders := r.minTorrentSeeders
	fallbackMode := r.externalFallbackMode
	bridge := r.externalBridge
	offlinePins := r.offlinePins
	r.mu.RUnlock()

	if strings.TrimSpace(opts.QualityProfile) != "" {
		quality = normalizeQuality(opts.QualityProfile)
	}
	if opts.PreferPeerPolisGroups != nil {
		preferPeerPolis = *opts.PreferPeerPolisGroups
	}
	if len(opts.SourceOrder) > 0 {
		sourceOrder = opts.SourceOrder
	}
	sourceOrder = NormalizeSourceOrder(sourceOrder)
	if opts.MinTorrentSeeders > 0 {
		minSeeders = opts.MinTorrentSeeders
	}
	minSeeders = NormalizeMinTorrentSeeders(minSeeders)
	if strings.TrimSpace(opts.ExternalFallbackMode) != "" {
		fallbackMode = normalizeFallbackMode(opts.ExternalFallbackMode)
	}
	maxCandidates := opts.MaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = 20
	}

	preferDebrid := true
	if r.debrid != nil {
		preferDebrid = r.debrid.PreferDebrid()
	}
	policy := SourceRankingPolicy{
		SourceOrder:           sourceOrder,
		QualityProfile:        quality,
		PreferPeerPolisGroups: preferPeerPolis,
		PreferDebridOverSwarm: preferDebrid,
		AllowWeakTorrents:     opts.AllowWeakTorrents,
	}
	res := ResolveResult{
		Candidates:              make([]StreamCandidate, 0),
		OfflineMode:             effectiveOffline,
		EffectiveQualityProfile: quality,
		SourceOrderApplied:      append([]string(nil), policy.SourceOrder...),
		OrderingSummary:         DescribeSourceOrder(policy),
	}

	var candidates []StreamCandidate
	preferredSatisfied := false
	if strings.TrimSpace(opts.PreferredPinID) != "" || strings.TrimSpace(opts.PreferredContentID) != "" {
		if preferredCand, ok := r.resolvePreferredOfflineCandidateForTrack(ctx, offlinePins, opts, track); ok {
			candidates = append(candidates, preferredCand)
			preferredSatisfied = true
		}
	}
	if !preferredSatisfied {
		if pinnedCand, ok := r.resolveOfflinePinnedCandidateForTrack(ctx, offlinePins, track); ok {
			candidates = append(candidates, pinnedCand)
		}
	}

	daemonConnected := r.daemon != nil && r.daemon.IsConnected()
	res.DaemonConnected = daemonConnected
	res.ExternalSupportsLiveOpen = !effectiveOffline && daemonConnected && bridge != nil && bridge.SupportsExternalStreams()

	if !preferredSatisfied && daemonConnected && strings.TrimSpace(opts.PreferredContentID) != "" {
		if libCand, ok := r.resolveDaemonLocalLibraryCandidate(ctx, track, opts.PreferredContentID); ok {
			candidates = append(candidates, libCand)
			preferredSatisfied = true
		}
	}
	if len(candidates) == 0 && daemonConnected && (effectiveOffline || (opts.IncludeExternal == nil && !opts.ForceYouTube)) {
		if libCand, ok := r.resolveDaemonLocalLibraryCandidate(ctx, track, ""); ok {
			candidates = append(candidates, libCand)
		}
	}

	if effectiveOffline {
		// In offline mode, strictly resolve only local/pinned Tier 1 files and skip all remote/external queries.
		if len(candidates) == 0 && daemonConnected {
			if ppCandidates, err := r.resolvePeerPolisTiers(ctx, track, opts, quality); err == nil {
				for _, c := range ppCandidates {
					if c.Tier == TierLocal && c.IsLocal {
						candidates = append(candidates, c)
					}
				}
			}
		}
		offlinePolicy := policy
		offlinePolicy.PreferDebridOverSwarm = false
		RankCandidatesWithPolicy(candidates, offlinePolicy)
		if len(candidates) > maxCandidates {
			candidates = candidates[:maxCandidates]
		}
		res.Candidates = candidates
		if len(candidates) > 0 {
			best := candidates[0]
			res.Best = &best
		} else {
			res.Warning = "Offline mode active; track is not pinned for offline playback."
		}
		if progress != nil {
			progress(ResolveProgress{
				Phase:             ResolvePhaseLocal,
				Candidates:        append([]StreamCandidate(nil), candidates...),
				ExternalPhase:     "skipped",
				ExternalAvailable: false,
				LocalPlayable:     len(candidates) > 0,
				ElapsedMS:         time.Since(startedAt).Milliseconds(),
			})
		}
		res.Complete = true
		res.TimingsMS = map[string]int64{
			"local": time.Since(startedAt).Milliseconds(),
			"total": time.Since(startedAt).Milliseconds(),
		}
		return res, nil
	}

	// UI M40: Instant local playback fast-path. When playing normally (IncludeExternal == nil
	// and ForceYouTube == false) and a verified Tier 1 local file already exists on disk
	// (offline pin, remote mirror file, or co-located daemon library pin/auto-cache),
	// return immediately without stalling on networked daemon.Search or external addons.
	if opts.IncludeExternal == nil && !opts.ForceYouTube && hasPlayableLocalCandidate(candidates) {
		RankCandidatesWithPolicy(candidates, policy)
		if len(candidates) > maxCandidates {
			candidates = candidates[:maxCandidates]
		}
		res.Candidates = candidates
		if len(candidates) > 0 {
			best := candidates[0]
			res.Best = &best
		}
		res.LocalPlayable = true
		res.ExternalMode = fallbackMode
		res.ExternalAutoDecision = "skipped_local_playable"
		res.Complete = true
		if progress != nil {
			progress(ResolveProgress{
				Phase:             ResolvePhaseLocal,
				Candidates:        append([]StreamCandidate(nil), candidates...),
				ExternalPhase:     "skipped",
				ExternalAvailable: false,
				LocalPlayable:     true,
				ElapsedMS:         time.Since(startedAt).Milliseconds(),
			})
		}
		res.TimingsMS = map[string]int64{
			"local": time.Since(startedAt).Milliseconds(),
			"total": time.Since(startedAt).Milliseconds(),
		}
		return res, nil
	}

	// M14: passive tracker observation is per resolver flow, created after the
	// offline early branch and flushed once after all candidates are collected.
	observer := r.trackerObserverSnapshot()
	recorderCtx, _ := withTrackerRecorder(ctx, observer)
	defer flushTrackerRecorder(recorderCtx, r.log())

	providers, loadErr := r.activeExternalResolvers(ctx)
	if loadErr != nil {
		res.ProviderErrors = append(res.ProviderErrors, ProviderError{
			ProviderID:   "store",
			ProviderKind: "registry",
			ProviderName: "Addons Registry",
			Error:        loadErr.Error(),
		})
	}
	availCount := 0
	for _, p := range providers {
		if r.providerAvailable(p) {
			availCount++
		}
	}
	res.ExternalAvailable = availCount > 0

	// UI M50: Unified Track Source Cache fast-path. When playing normally without
	// overriding external providers or bypassing the cache, reuse previously
	// resolved container locators (YouTube Music official albums, Archive.org
	// items, Debrid cached torrents, BitTorrent files, PeerPolis group items)
	// before performing network/provider fan-out.
	if opts.IncludeExternal == nil && !opts.ForceYouTube && !opts.BypassTrackSourceCache {
		if cachedCands, hit := r.lookupTrackSourceCache(ctx, track, policy, daemonConnected, maxCandidates); hit {
			res.Candidates = cachedCands
			best := cachedCands[0]
			res.Best = &best
			res.TrackSourceCacheHit = true
			res.ExternalQueried = false
			res.ExternalMode = fallbackMode
			res.ExternalAutoDecision = "skipped_track_source_cache_hit"
			res.Complete = true
			if progress != nil {
				progress(ResolveProgress{
					Phase:             ResolvePhaseExternalDone,
					Candidates:        append([]StreamCandidate(nil), cachedCands...),
					ExternalPhase:     "done",
					ExternalAvailable: res.ExternalAvailable,
					ExternalQueried:   false,
					ElapsedMS:         time.Since(startedAt).Milliseconds(),
				})
			}
			res.TimingsMS = map[string]int64{
				"local": time.Since(startedAt).Milliseconds(),
				"cache": time.Since(startedAt).Milliseconds(),
				"total": time.Since(startedAt).Milliseconds(),
			}
			return res, nil
		}
	}

	if daemonConnected {
		ppCandidates, err := r.resolvePeerPolisTiers(ctx, track, opts, quality)
		if err != nil {
			if len(candidates) == 0 {
				if ctx.Err() != nil {
					res.Complete = false
					res.Warning = "Source search timed out; showing partial results."
					if progress != nil {
						progress(ResolveProgress{
							Phase:     ResolvePhaseTimeout,
							ElapsedMS: time.Since(startedAt).Milliseconds(),
						})
					}
					return res, nil
				}
				return res, err
			}
			res.Warning = err.Error()
		} else {
			candidates = append(candidates, ppCandidates...)
		}
	} else if len(candidates) == 0 {
		res.Warning = "peerpolisd is offline; start peerpolisd or check Settings to stream audio."
	}

	// UI M15: user playback may consume a live warm candidate before the Tier 4
	// fan-out. Album warmup is resolve-only, so this is the only path that makes
	// the cached provider work visible at Play time.
	var warmFirst *StreamCandidate
	if opts.WarmFirst && !effectiveOffline && r.prefetch != nil {
		if pinned, ok := r.prefetch.Pinned(prefetchTrackKey(track)); ok && pinned != nil {
			cp := *pinned
			warmFirst = &cp
			if warm, found := r.prefetch.WarmForTrack(prefetchTrackKey(track)); found {
				res.Prefetch = &warm
			}
		}
	}

	// UI Milestone 29 (D3) & UI M38 (D2): "usable" means a Tier 1-3 candidate
	// that can start now with sufficient seeders, not merely one that exists.
	// A weak group hit (0-1 seeders) does not suppress fallback resolution.
	localPlayable := false
	for _, candidate := range candidates {
		if usable, _ := IsCandidateUsable(candidate, minSeeders); usable {
			localPlayable = true
			break
		}
	}
	res.LocalPlayable = localPlayable
	res.ExternalMode = fallbackMode

	shouldQueryExternal := false
	externalDecision := "unavailable"
	if res.ExternalAvailable {
		switch {
		case opts.ForceYouTube:
			shouldQueryExternal = true
			externalDecision = "forced_youtube"
		case opts.IncludeExternal != nil:
			shouldQueryExternal = *opts.IncludeExternal
			externalDecision = "explicit"
		case !daemonConnected:
			// When peerpolisd is offline and external wasn't explicitly forced, skip Tier 4 auto-query.
			externalDecision = "offline"
		case warmFirst != nil:
			externalDecision = "warm_dedupe"
		case fallbackMode == FallbackAuto:
			if !localPlayable {
				shouldQueryExternal = true
				externalDecision = "queried_local_unplayable"
			} else {
				externalDecision = "skipped_local_playable"
			}
		default: // FallbackAsk
			if !localPlayable {
				res.ExternalFallbackNeeded = true
				externalDecision = "prompted_ask"
			} else {
				externalDecision = "skipped_local_playable"
			}
		}
	}
	res.ExternalAutoDecision = externalDecision
	if warmFirst != nil && !opts.ForceYouTube {
		shouldQueryExternal = false
		res.ExternalFallbackNeeded = false
	}

	localElapsedMS := time.Since(startedAt).Milliseconds()
	if progress != nil {
		externalPhase := "skipped"
		if shouldQueryExternal {
			externalPhase = "pending"
		}
		progress(ResolveProgress{
			Phase:             ResolvePhaseLocal,
			Candidates:        append([]StreamCandidate(nil), candidates...),
			ExternalPhase:     externalPhase,
			ExternalAvailable: res.ExternalAvailable,
			LocalPlayable:     localPlayable,
			ProvidersTotal:    availCount,
			ElapsedMS:         localElapsedMS,
		})
	}

	resolveStart := time.Now()
	traceCtx, tc := withTraceCollector(recorderCtx)

	peerPolisCount := len(candidates)
	externalCount := 0
	var providersElapsedMS, debridElapsedMS int64
	if shouldQueryExternal {
		res.ExternalQueried = true
		// UI Milestone 63 (D1): one search window. Every enabled provider —
		// YouTube Music included — starts at the same instant; the configured
		// source order ranks the answer afterwards and never decides who is asked.
		batchCands, batchErrs, firstCandidateMS := r.queryExternalProvidersBatch(traceCtx, providers, track, opts, quality, false)
		res.ProviderErrors = append(res.ProviderErrors, batchErrs...)
		externalCount += len(batchCands)
		candidates = append(candidates, batchCands...)
		res.FirstCandidateMS = firstCandidateMS
		if r.debrid != nil {
			candidates = r.debrid.Enrich(ctx, candidates)
		}
		providersElapsedMS = time.Since(startedAt).Milliseconds()
		debridElapsedMS = providersElapsedMS

		// YouTube capability comes from the same window. A disabled capability
		// populates the hint without a noisy provider error.
		if ytProvider := youtubeProviderFrom(providers); ytProvider != nil && r.providerAvailable(ytProvider) {
			res.YouTubeQueried = true
			filtered := res.ProviderErrors[:0]
			for _, pe := range res.ProviderErrors {
				if pe.ProviderKind == ProviderKindYouTubeMusic {
					state, hint := extractYouTubeCapabilityFromError(traceCtx, ytProvider, pe.Error)
					if state != "" {
						res.YouTubeCapabilityState = state
						res.YouTubeCapabilityHint = hint
					}
					if state == "disabled" {
						continue
					}
				}
				filtered = append(filtered, pe)
			}
			res.ProviderErrors = filtered
			if res.YouTubeCapabilityState == "" {
				res.YouTubeCapabilityState = "ready"
			}
		}
		if progress != nil {
			progress(ResolveProgress{
				Phase:           ResolvePhaseExternalDone,
				ExternalPhase:   "done",
				ExternalQueried: true,
				ProvidersTotal:  availCount,
				ProvidersDone:   availCount,
				ProvidersFailed: len(res.ProviderErrors),
			})
		}
	} else {
		res.StopReason = ResolveStopSkipped
		providersElapsedMS = time.Since(startedAt).Milliseconds()
		debridElapsedMS = providersElapsedMS
	}

	// Record every TierExternal candidate's source trackers (origin magnet)
	// before the candidate list is truncated. Group/pool candidates are never
	// observed here: only TierExternal crosses the public swarm plane.
	for i := range candidates {
		cand := &candidates[i]
		if cand.Tier != TierExternal {
			continue
		}
		infoHash := normalizeInfoHash(cand.InfoHash)
		if infoHash == "" {
			infoHash = extractInfoHashFromMagnet(cand.MagnetURI)
		}
		recordTrackers(recorderCtx, trackerOriginMagnet, infoHash, cand.Trackers)
	}

	candidates = deduplicateExternalCandidatesKeepLocal(candidates)
	anyUsable, weakOnly := AnnotateCandidateUsability(candidates, minSeeders)
	res.WeakFallbackOnly = weakOnly && !anyUsable && !opts.AllowWeakTorrents

	RankCandidatesWithPolicy(candidates, policy)
	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}
	rankElapsedMS := time.Since(startedAt).Milliseconds()

	res.Candidates = candidates
	if len(candidates) > 0 {
		best := candidates[0]
		res.Best = &best
	}
	// UI Milestone 29 & 38: when the local phase has no candidate that can start now
	// and external was just queried, prefer the first usable candidate (or fallback
	// external result if only weak candidates remain).
	if !localPlayable && res.ExternalQueried {
		for i := range res.Candidates {
			candidate := res.Candidates[i]
			if candidate.Usable || (candidate.Tier == TierExternal && !res.WeakFallbackOnly) || candidateLocalPlayable(candidate) {
				best := candidate
				res.Best = &best
				break
			}
		}
	}
	if warmFirst != nil {
		best := *warmFirst
		if warmFirst.Tier >= TierExternal && strings.TrimSpace(warmFirst.StreamURL) == "" {
			for i := range res.Candidates {
				cand := res.Candidates[i]
				if cand.Tier < TierExternal && strings.TrimSpace(cand.StreamURL) != "" {
					best = cand
					break
				}
			}
		}
		// Keep the warm candidate available to the audio controller as a fallback,
		// without duplicating an identical candidate.
		found := false
		for i := range res.Candidates {
			if res.Candidates[i].CandidateID == warmFirst.CandidateID {
				found = true
				break
			}
		}
		if !found {
			res.Candidates = append(res.Candidates, *warmFirst)
		}
		res.Best = &best
	} else if r.prefetch != nil && opts.IncludeExternal == nil {
		// Internal/prefetch flows keep the historical late override, but an explicit
		// include_external choice must never be overridden by a warm Tier 4 candidate.
		if warmCandidate, ok := r.prefetch.Pinned(prefetchTrackKey(track)); ok && warmCandidate != nil {
			res.Best = warmCandidate
			if warm, found := r.prefetch.WarmForTrack(prefetchTrackKey(track)); found {
				res.Prefetch = &warm
			}
		}
	}
	if len(candidates) == 0 && len(res.ProviderErrors) > 0 && res.Warning == "" {
		res.Warning = fmt.Sprintf("No PeerPolis sources found; external addon error (%s): %s",
			res.ProviderErrors[0].ProviderName, res.ProviderErrors[0].Error)
	}
	// UI Milestone 63 (D3): the direct-playback fallback is the highest-ranked
	// usable YouTube Music candidate from the same window (any YouTube candidate
	// when none is usable). The play handler may hedge to it inside the silence
	// deadline; a skipped pass has no fallback.
	for i := range res.Candidates {
		cand := res.Candidates[i]
		if ClassifyCandidateSourceKind(cand) != SourceKindYouTubeMusic || strings.TrimSpace(cand.YouTubeVideoID) == "" {
			continue
		}
		if cand.Usable {
			fallback := cand
			res.Fallback = &fallback
			break
		}
		if res.Fallback == nil {
			fallback := cand
			res.Fallback = &fallback
		}
	}
	if anyUsable && res.FirstCandidateMS > 0 {
		res.FirstPlayableMS = res.FirstCandidateMS
	}
	r.recordResolvedTrackSources(ctx, track, res.Candidates)

	if mgr := r.debugManager(); mgr != nil {
		topSummary := make([]string, 0, min(len(res.Candidates), 5))
		for i := 0; i < len(res.Candidates) && i < 5; i++ {
			c := res.Candidates[i]
			label := firstNonEmpty(c.ReleaseTitle, c.FileName, c.SourceLabel)
			topSummary = append(topSummary, fmt.Sprintf("[%s rel=%d score=%.1f seeds=%d] %s",
				c.ProviderName, c.RelevanceTier, c.Score, c.Seeders, label))
		}
		tc.mu.Lock()
		stepsCopy := append([]debuglog.ResolverQueryStep(nil), tc.steps...)
		discardedCount := tc.discarded
		discardSamples := append([]string(nil), tc.discardSamples...)
		tc.mu.Unlock()

		outcome := "ok"
		finalErr := ""
		if len(res.Candidates) == 0 {
			outcome = "empty"
			if len(res.ProviderErrors) > 0 {
				outcome = "error"
				finalErr = res.ProviderErrors[0].Error
			} else if res.Warning != "" {
				finalErr = res.Warning
			}
		}
		mgr.RecordTrace(debuglog.ResolverTrace{
			TrackID:             track.RecordingMBID,
			Artist:              track.ArtistName,
			Album:               track.AlbumTitle,
			Title:               track.Title,
			DurationMS:          track.DurationMS,
			Trigger:             "resolve",
			TotalDurationMS:     time.Since(resolveStart).Milliseconds(),
			QuerySteps:          stepsCopy,
			KeptCandidates:      len(res.Candidates),
			DiscardedCandidates: discardedCount,
			DiscardSamples:      discardSamples,
			TopCandidates:       topSummary,
			FinalOutcome:        outcome,
			FinalError:          finalErr,
		})
	}

	r.log().Info("stream resolve completed",
		"artist", track.ArtistName,
		"album", track.AlbumTitle,
		"title", track.Title,
		"daemon_connected", daemonConnected,
		"peerpolis_candidates", peerPolisCount,
		"external_available", res.ExternalAvailable,
		"external_queried", res.ExternalQueried,
		"external_fallback_needed", res.ExternalFallbackNeeded,
		"external_candidates", externalCount,
		"total_candidates", len(res.Candidates),
		"provider_errors", len(res.ProviderErrors),
	)
	totalElapsedMS := time.Since(startedAt).Milliseconds()
	res.TimingsMS = map[string]int64{
		"local":     localElapsedMS,
		"providers": providersElapsedMS,
		"debrid":    debridElapsedMS,
		"rank":      rankElapsedMS,
		"total":     totalElapsedMS,
	}
	res.Complete = true
	if res.StopReason == "" {
		res.StopReason = ResolveStopComplete
	}
	if ctx.Err() != nil {
		res.Complete = false
		if errors.Is(ctx.Err(), context.Canceled) {
			res.StopReason = ResolveStopCanceled
		} else {
			res.StopReason = ResolveStopDeadline
		}
		if res.Warning == "" {
			res.Warning = "Source search timed out; showing partial results."
		}
		if progress != nil {
			phase := ResolvePhaseCanceled
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				phase = ResolvePhaseTimeout
			}
			progress(ResolveProgress{
				Phase:     phase,
				ElapsedMS: time.Since(startedAt).Milliseconds(),
			})
		}
	}
	return res, nil
}

// OpenCandidate opens a single resolved candidate for playback.
// For Tiers 1-3 it validates and returns the direct loopback stream_url.
// For Tier 4 it runs InspectExternalTorrent (when file_index is unknown) -> TrackMatcher -> OpenExternalPublicStream
// strictly over peerpolisd's publicClient (NoUpload=false, reciprocal seeding).
func (r *StreamResolver) OpenCandidate(ctx context.Context, candidate StreamCandidate, track metadata.TrackMeta, qualityOverride string) (OpenCandidateResult, error) {
	return r.OpenBestCandidate(ctx, []StreamCandidate{candidate}, track, qualityOverride, 1)
}

// OpenBestCandidate attempts to open up to maxAttempts relevant candidates in order,
// automatically falling back to the next candidate on retriable per-torrent failures
// (such as BEP 9 inspect timeouts or TrackMatcher ErrNoTrackMatch) while failing fast
// on daemon-wide errors (offline, disconnected, or ErrExternalStreamsUnsupported).
func (r *StreamResolver) OpenBestCandidate(
	ctx context.Context,
	candidates []StreamCandidate,
	track metadata.TrackMeta,
	qualityOverride string,
	maxAttempts int,
) (OpenCandidateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(candidates) == 0 {
		return OpenCandidateResult{}, errors.New("no stream candidates provided")
	}
	if maxAttempts <= 0 {
		maxAttempts = defaultOpenFallbackMaxTries
	}
	if maxAttempts > 5 {
		maxAttempts = 5
	}

	// M14: one recorder for the whole attempt queue, so a tracker echoed by
	// several attempts is observed once, and one flush at the end.
	observer := r.trackerObserverSnapshot()
	recorderCtx, _ := withTrackerRecorder(ctx, observer)
	defer flushTrackerRecorder(recorderCtx, r.log())
	ctx = recorderCtx

	// Deduplicate candidate list while preserving caller order.
	queue := make([]StreamCandidate, 0, min(len(candidates), maxAttempts))
	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		key := candidateAttemptKey(c)
		if key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		queue = append(queue, c)
		if len(queue) >= maxAttempts {
			break
		}
	}

	start := time.Now()
	attempts := make([]debuglog.OpenAttemptTrace, 0, len(queue))
	var attemptErrs []string
	var lastErr error

	for idx, cand := range queue {
		attemptNum := idx + 1
		res, attemptTrace, err := r.openSingleCandidate(ctx, cand, track, qualityOverride, attemptNum)
		attempts = append(attempts, attemptTrace)
		if err == nil {
			r.markTrackSourceOutcome(track, cand, true, false)
			res.AttemptedCount = attemptNum
			if mgr := r.debugManager(); mgr != nil {
				mgr.RecordTrace(debuglog.ResolverTrace{
					TrackID:         track.RecordingMBID,
					Artist:          track.ArtistName,
					Album:           track.AlbumTitle,
					Title:           track.Title,
					DurationMS:      track.DurationMS,
					Trigger:         "open",
					TotalDurationMS: time.Since(start).Milliseconds(),
					KeptCandidates:  len(queue),
					OpenAttempts:    attempts,
					FinalOutcome:    "ok",
				})
			}
			return res, nil
		}

		lastErr = err
		r.markTrackSourceOutcome(track, cand, false, len(queue) == 1 || isNonRetriableOpenError(err))
		label := firstNonEmpty(cand.ReleaseTitle, cand.FileName, cand.ProviderName, cand.CandidateID)
		attemptErrs = append(attemptErrs, fmt.Sprintf("[%d/%d %s] %v", attemptNum, len(queue), label, err))

		if len(queue) == 1 || isNonRetriableOpenError(err) {
			break
		}
		r.log().Warn("stream open attempt failed; trying next relevant candidate",
			"attempt", attemptNum,
			"total_attempts", len(queue),
			"provider", cand.ProviderName,
			"release", label,
			"error", err,
		)
	}

	finalErr := lastErr
	if len(attempts) > 1 {
		// Keep the error chain intact (%w) so callers can still classify the final
		// failure (no-cache, pending, unsupported) while retaining the attempt summary.
		finalErr = fmt.Errorf("failed to open stream after %d attempts: %s: %w",
			len(attempts), strings.Join(attemptErrs, "; "), lastErr)
	}

	if mgr := r.debugManager(); mgr != nil {
		mgr.RecordTrace(debuglog.ResolverTrace{
			TrackID:         track.RecordingMBID,
			Artist:          track.ArtistName,
			Album:           track.AlbumTitle,
			Title:           track.Title,
			DurationMS:      track.DurationMS,
			Trigger:         "open",
			TotalDurationMS: time.Since(start).Milliseconds(),
			KeptCandidates:  len(queue),
			OpenAttempts:    attempts,
			FinalOutcome:    "error",
			FinalError:      finalErr.Error(),
		})
	}
	return OpenCandidateResult{}, finalErr
}

func candidateAttemptKey(c StreamCandidate) string {
	if c.CandidateID != "" {
		return c.CandidateID
	}
	ih := normalizeInfoHash(c.InfoHash)
	if ih == "" {
		ih = strings.TrimSpace(c.MagnetURI)
	}
	if ih == "" {
		ih = strings.TrimSpace(c.DownloadURL)
	}
	if ih == "" {
		return strings.TrimSpace(c.StreamURL)
	}
	fileIdx := int32(-1)
	if c.FileIndex != nil {
		fileIdx = *c.FileIndex
	}
	return fmt.Sprintf("%s|%d", ih, fileIdx)
}

func isNonRetriableOpenError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, daemon.ErrExternalStreamsUnsupported) ||
		errors.Is(err, daemon.ErrNotConnected) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, ErrDebridCloudPending) ||
		errors.Is(err, ErrDebridFileUnavailable) ||
		errors.Is(err, ErrDebridCloudFileUnmapped) ||
		errors.Is(err, ErrDebridCloudSizeUnknown) ||
		errors.Is(err, ErrDebridCloudUnsupported) {
		return true
	}
	lower := strings.ToLower(err.Error())
	if _, ok := daemon.IsFeatureUnsupported(err); ok {
		return true
	}
	return strings.Contains(lower, "does not yet expose external public stream rpcs") ||
		strings.Contains(lower, "offline mode active")
}

func (r *StreamResolver) openSingleCandidate(
	ctx context.Context,
	candidate StreamCandidate,
	track metadata.TrackMeta,
	qualityOverride string,
	attemptNum int,
) (OpenCandidateResult, debuglog.OpenAttemptTrace, error) {
	trace := debuglog.OpenAttemptTrace{
		Attempt:         attemptNum,
		AddonName:       candidate.ProviderName,
		ReleaseTitle:    firstNonEmpty(candidate.ReleaseTitle, candidate.FileName, candidate.SourceLabel),
		Tier:            firstNonEmpty(candidate.AvailabilityTier, fmt.Sprintf("tier-%d", candidate.Tier)),
		RelevanceTier:   candidate.RelevanceTier,
		RelevanceScore:  candidate.RelevanceScore,
		RelevanceReason: candidate.RelevanceReason,
	}

	// UI M15: a next-track prefetched candidate that already has a daemon stream URL
	// can be returned without a second inspect/open. Return the live registry copy,
	// never the client-echoed URL, and never while offline.
	if candidate.Prefetched && candidate.CandidateID != "" && strings.TrimSpace(candidate.StreamURL) != "" && r.prefetch != nil {
		r.mu.RLock()
		effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
		r.mu.RUnlock()
		if !effectiveOffline {
			trackKey := prefetchTrackKey(track)
			if pin, ok := r.prefetch.Pinned(trackKey); ok && pin != nil && pin.CandidateID == candidate.CandidateID && strings.TrimSpace(pin.StreamURL) != "" {
				cp := *pin
				cp.Prefetched = true
				trace.StreamURL = cp.StreamURL
				trace.OK = true
				return OpenCandidateResult{Candidate: cp}, trace, nil
			}
		}
	}

	if candidate.Tier > 0 && candidate.Tier < TierExternal {
		if strings.TrimSpace(candidate.StreamURL) == "" {
			err := errors.New("peerpolis candidate missing stream_url")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		r.mu.RLock()
		effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
		r.mu.RUnlock()
		if effectiveOffline && candidate.Tier != TierLocal {
			err := errors.New("offline mode active: remote stream playback is disabled")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		trace.StreamURL = candidate.StreamURL
		trace.OK = true
		return OpenCandidateResult{Candidate: candidate}, trace, nil
	}

	// Core M20 archive playback: open the daemon loopback Range proxy. The
	// upstream archive URL never reaches the client.
	if candidate.Delivery == DeliveryArchive {
		r.mu.RLock()
		archive := r.archiveBridge
		effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
		r.mu.RUnlock()
		if effectiveOffline {
			err := errors.New("offline mode active: archive stream playback is disabled")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		if archive == nil || !archive.SupportsArchive() {
			err := daemon.ErrExternalStreamsUnsupported
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		if candidate.ArchiveIdentifier == "" || candidate.ArchiveFileName == "" {
			err := errors.New("archive candidate is missing identifier/file name")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		resp, aerr := archive.OpenArchiveStream(ctx, &pbv1.OpenArchiveStreamRequest{
			Identifier: candidate.ArchiveIdentifier, FileName: candidate.ArchiveFileName,
			Transport: archiveTransportPB(candidate.ArchiveTransport), Seed: true,
		})
		if aerr != nil {
			trace.Error = aerr.Error()
			return OpenCandidateResult{}, trace, aerr
		}
		urlStr := strings.TrimSpace(resp.GetStreamUrl())
		if !isLoopbackHTTPURL(urlStr) {
			err := errors.New("archive stream URL is not a loopback HTTP URL")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		candidate.StreamURL = urlStr
		candidate.SizeBytes = resp.GetSizeBytes()
		if resp.GetMimeType() != "" {
			candidate.MimeType = resp.GetMimeType()
		}
		candidate.FileName = resp.GetFileName()
		candidate.ArchiveSeedable = resp.GetSeedable()
		applyAudioQuality(&candidate, AudioQualityInfo{
			Codec:        strings.ToUpper(strings.TrimSpace(resp.GetCodec())),
			BitrateKbps:  int(resp.GetBitrateKbps()),
			SampleRateHz: int(resp.GetSampleRateHz()),
			BitDepth:     int(resp.GetBitDepth()),
			Channels:     int(resp.GetChannels()),
			Probed:       resp.GetSampleRateHz() > 0 || resp.GetBitDepth() > 0 || resp.GetBitrateKbps() > 0 || strings.TrimSpace(resp.GetCodec()) != "",
		})
		candidate.Tier = TierExternal
		trace.StreamURL = urlStr
		trace.OK = true
		return OpenCandidateResult{Candidate: candidate}, trace, nil
	}

	// Core M20.3 YouTube Music playback: open the daemon loopback Range proxy.
	// Upstream YouTube/CDN URLs never cross the gRPC boundary.
	if candidate.Delivery == DeliveryYouTubeMusic {
		r.mu.RLock()
		yt := r.youtubeBridge
		effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
		r.mu.RUnlock()
		if effectiveOffline {
			err := errors.New("offline mode active: YouTube Music stream playback is disabled")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		if yt == nil || !yt.SupportsYouTube() {
			err := &daemon.FeatureUnsupportedError{Feature: daemon.FeatureYouTube}
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		if strings.TrimSpace(candidate.YouTubeVideoID) == "" {
			err := errors.New("youtube candidate is missing video_id")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		resp, yterr := yt.OpenYouTubeStream(ctx, &pbv1.OpenYouTubeStreamRequest{
			VideoId: candidate.YouTubeVideoID,
			MetadataHint: &pbv1.YouTubeTrackHint{
				VideoId:     candidate.YouTubeVideoID,
				Title:       firstNonEmpty(candidate.YouTubeTitle, track.Title),
				Artist:      track.ArtistName,
				AlbumArtist: track.ArtistName,
				Album:       track.AlbumTitle,
				TrackNo:     uint32(max(track.TrackNumber, 0)),
				DiscNo:      uint32(max(track.DiscNumber, 0)),
				DurationMs:  uint64(maxInt64(firstNonZeroInt64(candidate.YouTubeDurationMS, track.DurationMS), 0)),
			},
			TriggerAutoCache: false,
		})
		if yterr != nil {
			mapped := MapYouTubeGRPCError(yterr)
			trace.Error = mapped.Error()
			return OpenCandidateResult{}, trace, mapped
		}
		urlStr := strings.TrimSpace(resp.GetStreamUrl())
		if !isLoopbackHTTPURL(urlStr) {
			err := errors.New("youtube stream URL is not a loopback HTTP URL")
			trace.Error = err.Error()
			return OpenCandidateResult{}, trace, err
		}
		candidate.StreamURL = urlStr
		candidate.SizeBytes = resp.GetSizeBytes()
		if resp.GetMimeType() != "" {
			candidate.MimeType = resp.GetMimeType()
		}
		candidate.YouTubeExpiresAtUnixMS = resp.GetExpiresAtMs()
		if resp.GetServedFromLibrary() {
			candidate.SourceLabel = "YouTube Music (Library)"
			candidate.Complete = true
		}
		applyAudioQuality(&candidate, AudioQualityInfo{
			Codec:        strings.ToUpper(strings.TrimSpace(resp.GetCodec())),
			BitrateKbps:  int(resp.GetBitrateKbps()),
			SampleRateHz: int(resp.GetSampleRateHz()),
			BitDepth:     int(resp.GetBitDepth()),
			Channels:     int(resp.GetChannels()),
			Probed:       resp.GetSampleRateHz() > 0 || resp.GetBitDepth() > 0 || resp.GetBitrateKbps() > 0 || strings.TrimSpace(resp.GetCodec()) != "",
		})
		candidate.Tier = TierExternal
		trace.StreamURL = urlStr
		trace.OK = true
		return OpenCandidateResult{Candidate: candidate}, trace, nil
	}

	// Tier 4 external public torrent streaming via peerpolisd.
	r.mu.RLock()
	bridge := r.externalBridge
	dlClient := r.downloadHTTPClient
	ua := r.userAgent
	metaCache := r.metaInfoCache
	effectiveOffline, quality := r.effectiveNetworkPolicyLocked()
	r.mu.RUnlock()
	if effectiveOffline {
		err := errors.New("offline mode active: external stream playback is disabled")
		trace.Error = err.Error()
		return OpenCandidateResult{}, trace, err
	}
	if strings.TrimSpace(qualityOverride) != "" {
		quality = normalizeQuality(qualityOverride)
	}

	if candidate.Delivery == DeliveryDebrid {
		r.mu.RLock()
		debridSvc := r.debrid
		r.mu.RUnlock()
		if debridSvc != nil {
			// Seed the recorder with the source trackers first, then build the
			// request-local merged list for the inspect/open RPCs. The Debrid
			// service restores the source-only list on the returned candidate.
			sourceTrackers := append([]string(nil), candidate.Trackers...)
			seedHash := normalizeInfoHash(candidate.InfoHash)
			if seedHash == "" {
				seedHash = extractInfoHashFromMagnet(candidate.MagnetURI)
			}
			recordTrackers(ctx, trackerOriginMagnet, seedHash, sourceTrackers)
			requestTrackers, injectedURLs := r.buildRequestTrackers(ctx, sourceTrackers)
			injected := len(injectedURLs)
			ignoreTrackerURLs(ctx, injectedURLs)
			debridCandidate := candidate
			debridCandidate.Trackers = requestTrackers
			debridCtx := withDebridSourceTrackers(ctx, sourceTrackers)
			result, derr := debridSvc.OpenCandidate(debridCtx, debridCandidate, track, quality)
			if derr != nil {
				trace.Error = derr.Error()
				return OpenCandidateResult{}, trace, derr
			}
			result.Candidate.Trackers = append([]string(nil), sourceTrackers...)
			result.Candidate.InjectedTrackers = injected
			trace.StreamURL = result.Candidate.StreamURL
			trace.OK = true
			return result, trace, nil
		}
	}

	if bridge == nil || !bridge.SupportsExternalStreams() {
		err := daemon.ErrExternalStreamsUnsupported
		trace.Error = err.Error()
		return OpenCandidateResult{}, trace, err
	}
	if r.daemon != nil && !r.daemon.IsConnected() {
		trace.Error = daemon.ErrNotConnected.Error()
		return OpenCandidateResult{}, trace, daemon.ErrNotConnected
	}

	infoHash := normalizeInfoHash(candidate.InfoHash)
	if infoHash == "" && candidate.MagnetURI != "" {
		infoHash = extractInfoHashFromMagnet(candidate.MagnetURI)
	}
	v2Hash := normalizeInfoHash(candidate.InfoHashV2Hex)
	magnet := strings.TrimSpace(candidate.MagnetURI)
	if magnet == "" && infoHash == "" && strings.TrimSpace(candidate.DownloadURL) != "" {
		resolved, err := resolveDownloadURL(ctx, dlClient, ua, candidate.DownloadURL, firstNonEmpty(candidate.ReleaseTitle, track.Title))
		if err != nil {
			r.log().Warn("lazy download_url resolution failed",
				"provider", candidate.ProviderName,
				"url", redactURLForLog(candidate.DownloadURL),
				"error", err,
			)
			outErr := fmt.Errorf("resolve download URL: %w", err)
			trace.Error = outErr.Error()
			return OpenCandidateResult{}, trace, outErr
		}
		// Record resolved metainfo/magnet trackers before merging so .torrent
		// announce entries keep metainfo provenance and a flow never counts twice.
		recordResolvedDownloadTrackers(ctx, resolved)
		if metaCache != nil && len(resolved.TorrentBytes) > 0 {
			metaCache.Put(resolved.TorrentBytes, resolved.InfoHash)
		}
		magnet = resolved.MagnetURI
		infoHash = resolved.InfoHash
		if resolved.InfoHashV2Hex != "" {
			v2Hash = resolved.InfoHashV2Hex
			candidate.InfoHashV2Hex = resolved.InfoHashV2Hex
		}
		candidate.Trackers = dedupNonEmptyStrings(append(append([]string(nil), candidate.Trackers...), resolved.Trackers...))
		candidate.MagnetURI = magnet
		candidate.InfoHash = infoHash
		r.log().Info("resolved lazy download_url for candidate",
			"provider", candidate.ProviderName,
			"method", resolved.Method,
			"info_hash", infoHash,
			"trackers", len(candidate.Trackers),
		)
	}

	// M14 ordering: lazy download resolution has already happened; seed the
	// recorder with the full source list, then (only when injection is active and
	// this is not a background flow) read the provider and build a request-local
	// list. The caller's candidate tracker slice is never mutated.
	sourceTrackers := append([]string(nil), candidate.Trackers...)
	seedHash := infoHash
	if seedHash == "" {
		seedHash = extractInfoHashFromMagnet(magnet)
	}
	seedTrackers := sourceTrackers
	if len(seedTrackers) == 0 && magnet != "" {
		seedTrackers = collectTrackers(nil, nil, magnet)
	}
	recordTrackers(ctx, trackerOriginMagnet, seedHash, seedTrackers)
	requestTrackers, injectedURLs := r.buildRequestTrackers(ctx, sourceTrackers)
	injected := len(injectedURLs)
	ignoreTrackerURLs(ctx, injectedURLs)

	if magnet == "" && (infoHash != "" || v2Hash != "") {
		v1 := infoHash
		if len(v1) == 64 {
			if v2Hash == "" {
				v2Hash = v1
			}
			v1 = ""
		}
		magnet = buildHybridMagnetURI(v1, v2Hash, firstNonEmpty(candidate.ReleaseTitle, track.Title), requestTrackers)
	}
	if magnet == "" && infoHash == "" {
		err := errors.New("external stream candidate requires magnet_uri, info_hash, or download_url")
		trace.Error = err.Error()
		return OpenCandidateResult{}, trace, err
	}
	trace.MagnetSummary = fmt.Sprintf("hash=%s trackers=%d", infoHash, len(requestTrackers))

	var (
		selectedIndex   int32 = -1
		torrentName     string
		matchedFilePath string
		matchedScore    float64
	)

	if candidate.FileIndex != nil && *candidate.FileIndex >= 0 {
		selectedIndex = *candidate.FileIndex
		matchedFilePath = candidate.FileName
		trace.SelectedFile = matchedFilePath
	} else {
		inspectStart := time.Now()
		inspectCtx, inspectCancel := context.WithTimeout(ctx, defaultInspectRPCTimeout)
		inspectResp, err := bridge.InspectExternalTorrent(inspectCtx, &pbv1.InspectExternalTorrentRequest{
			MagnetUri: magnet,
			InfoHash:  infoHash,
			Trackers:  requestTrackers,
			TimeoutMs: defaultInspectTimeout,
		})
		inspectCancel()
		trace.InspectMS = time.Since(inspectStart).Milliseconds()
		if err != nil {
			r.log().Warn("inspect external torrent failed",
				"provider", candidate.ProviderName,
				"info_hash", infoHash,
				"duration_ms", trace.InspectMS,
				"error", err,
			)
			outErr := fmt.Errorf("inspect external torrent: %w", err)
			trace.Error = outErr.Error()
			return OpenCandidateResult{}, trace, outErr
		}
		torrentName = inspectResp.GetTorrentName()
		trace.InspectFiles = len(inspectResp.GetFiles())
		if ih := normalizeInfoHash(inspectResp.GetInfoHash()); ih != "" {
			infoHash = ih
		}
		// M14: record the inspect echo and infer whether this daemon honors the
		// Trackers field, keyed to the current capability-probe epoch.
		recordInspectTrackers(ctx, infoHash, inspectResp.GetTrackers())
		r.noteTrackerInspectResult(requestTrackers, inspectResp.GetTrackers())

		matchRes, topScored, err := r.matcher.MatchDetailed(inspectResp.GetFiles(), track, quality, 5)
		if len(topScored) > 0 {
			trace.TopMatches = make([]debuglog.TrackMatchScore, 0, len(topScored))
			for _, tm := range topScored {
				trace.TopMatches = append(trace.TopMatches, debuglog.TrackMatchScore{
					FileIndex: int(tm.FileIndex),
					Path:      tm.Path,
					Score:     tm.Score,
					SizeBytes: int64(tm.SizeBytes),
					Format:    tm.Codec,
				})
			}
		}
		if err != nil {
			r.log().Warn("external torrent track match failed",
				"provider", candidate.ProviderName,
				"info_hash", infoHash,
				"torrent_name", torrentName,
				"total_files", len(inspectResp.GetFiles()),
				"track_title", track.Title,
				"album_title", track.AlbumTitle,
				"error", err,
			)
			outErr := fmt.Errorf("match track in torrent %q: %w", torrentName, err)
			trace.Error = outErr.Error()
			return OpenCandidateResult{}, trace, outErr
		}
		selectedIndex = matchRes.FileIndex
		matchedFilePath = matchRes.Path
		matchedScore = matchRes.Score
		trace.SelectedFile = fmt.Sprintf("#%d %s (score=%.1f)", matchRes.FileIndex, matchRes.Path, matchRes.Score)
		if candidate.Codec == "" {
			candidate.Codec = matchRes.Codec
		}
		if candidate.SizeBytes == 0 {
			candidate.SizeBytes = matchRes.SizeBytes
		}
		r.log().Info("external torrent track matched",
			"provider", candidate.ProviderName,
			"info_hash", infoHash,
			"torrent_name", torrentName,
			"total_files", len(inspectResp.GetFiles()),
			"matched_index", matchRes.FileIndex,
			"matched_path", matchRes.Path,
			"matched_score", matchRes.Score,
			"codec", matchRes.Codec,
		)
	}

	openStart := time.Now()
	openResp, err := bridge.OpenExternalPublicStream(ctx, &pbv1.OpenExternalPublicStreamRequest{
		MagnetUri:          magnet,
		InfoHash:           infoHash,
		Trackers:           requestTrackers,
		FileIndex:          selectedIndex,
		AllowedFileIndices: append([]int32(nil), candidate.AllowedFileIndices...),
		Provenance:         provenanceHintForCandidate(candidate),
	})
	trace.OpenMS = time.Since(openStart).Milliseconds()
	if err != nil {
		outErr := fmt.Errorf("open external public stream: %w", err)
		trace.Error = outErr.Error()
		return OpenCandidateResult{}, trace, outErr
	}
	if openResp == nil || strings.TrimSpace(openResp.GetStreamUrl()) == "" {
		err := errors.New("peerpolisd returned empty stream_url for external torrent")
		trace.Error = err.Error()
		return OpenCandidateResult{}, trace, err
	}

	idxCopy := openResp.GetFileIndex()
	updated := candidate
	// Managed URLs are request-local only: the returned ABI payload stays
	// source-only and only exposes the injected count.
	updated.Trackers = append([]string(nil), sourceTrackers...)
	updated.InjectedTrackers = injected
	updated.Tier = TierExternal
	updated.AvailabilityTier = metadata.AvailabilityExternal
	updated.Visibility = "PUBLIC_OPEN"
	if strings.TrimSpace(updated.Delivery) == "" {
		updated.Delivery = DeliverySwarm
	}
	updated.StreamURL = openResp.GetStreamUrl()
	updated.FileIndex = &idxCopy
	updated.RequiresInspect = false
	if ih := normalizeInfoHash(openResp.GetInfoHash()); ih != "" {
		updated.InfoHash = ih
	} else {
		updated.InfoHash = infoHash
	}
	if fp := strings.TrimSpace(openResp.GetFilePath()); fp != "" {
		matchedFilePath = fp
		updated.FileName = filepath.Base(fp)
	}
	if openResp.GetSizeBytes() > 0 {
		updated.SizeBytes = openResp.GetSizeBytes()
	}
	if mime := strings.TrimSpace(openResp.GetMimeType()); mime != "" {
		updated.MimeType = mime
	}
	if updated.Codec == "" {
		inferredCodec, _ := inferCodecAndBitrateFromText(updated.FileName + " " + updated.MimeType)
		updated.Codec = inferredCodec
	}
	if stats := openResp.GetSwarmStats(); stats != nil {
		updated.Seeders = int(stats.GetSeeders())
		updated.Leechers = int(stats.GetLeechers())
		updated.ActivePeers = int(stats.GetPeers())
		if updated.ActivePeers == 0 {
			updated.ActivePeers = updated.Seeders + updated.Leechers
		}
	}
	if updated.CandidateID == "" {
		updated.CandidateID = buildExternalCandidateID(updated)
	}

	trace.StreamURL = updated.StreamURL
	trace.OK = true

	r.log().Info("external public stream opened",
		"provider", updated.ProviderName,
		"info_hash", updated.InfoHash,
		"file_index", idxCopy,
		"file_path", matchedFilePath,
		"seeders", updated.Seeders,
		"peers", updated.ActivePeers,
		"injected", injected,
		"open_ms", trace.OpenMS,
	)

	return OpenCandidateResult{
		Candidate:       updated,
		TorrentName:     torrentName,
		MatchedFilePath: matchedFilePath,
		MatchedScore:    matchedScore,
	}, trace, nil
}

// TestExternalProviders runs a diagnostic query against enabled external providers (or one specific providerID).
func (r *StreamResolver) TestExternalProviders(ctx context.Context, track metadata.TrackMeta, providerID string) ([]ProviderTestResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	providers, err := r.activeExternalResolvers(ctx)
	if err != nil {
		return nil, err
	}
	targetID := strings.TrimSpace(providerID)
	selected := make([]ExternalResolver, 0, len(providers))
	for _, p := range providers {
		if !r.providerAvailable(p) {
			continue
		}
		if targetID == "" || p.ID() == targetID {
			selected = append(selected, p)
		}
	}
	if targetID != "" && len(selected) == 0 {
		return nil, fmt.Errorf("enabled provider %q not found", targetID)
	}

	r.mu.RLock()
	quality := r.defaultQuality
	r.mu.RUnlock()

	results := make([]ProviderTestResult, len(selected))
	var wg sync.WaitGroup
	for i, prov := range selected {
		wg.Add(1)
		go func(idx int, p ExternalResolver) {
			defer wg.Done()
			start := time.Now()
			provCtx, cancel := context.WithTimeout(ctx, defaultProviderTimeout)
			defer cancel()

			cands, qErr := safeInvokeExternalResolver(provCtx, p, track, ResolveOptions{
				QualityProfile:  quality,
				ProviderTimeout: defaultProviderTimeout,
			})
			kept := make([]StreamCandidate, 0, len(cands))
			for j := range cands {
				if cands[j].ProviderKind == "" {
					cands[j].ProviderKind = p.Kind()
				}
				if !applyExternalRelevanceGate(provCtx, r.log(), track, &cands[j]) {
					continue
				}
				cands[j].Score = scoreExternalCandidate(track, cands[j], quality)
				kept = append(kept, cands[j])
			}
			sort.SliceStable(kept, func(a, b int) bool {
				if kept[a].RelevanceTier != kept[b].RelevanceTier {
					return kept[a].RelevanceTier > kept[b].RelevanceTier
				}
				if kept[a].Score != kept[b].Score {
					return kept[a].Score > kept[b].Score
				}
				return kept[a].Seeders > kept[b].Seeders
			})
			res := ProviderTestResult{
				ProviderID:   p.ID(),
				ProviderKind: p.Kind(),
				ProviderName: p.Name(),
				DurationMS:   time.Since(start).Milliseconds(),
				Candidates:   kept,
			}
			if res.Candidates == nil {
				res.Candidates = make([]StreamCandidate, 0)
			}
			if qErr != nil {
				res.Error = qErr.Error()
			}
			results[idx] = res
		}(i, prov)
	}
	wg.Wait()
	return results, nil
}

func (r *StreamResolver) activeExternalResolvers(ctx context.Context) ([]ExternalResolver, error) {
	r.mu.RLock()
	loader := r.providerLoader
	staticCopy := append([]ExternalResolver(nil), r.externalResolvers...)
	r.mu.RUnlock()

	var loaded []ExternalResolver
	var loadErr error
	if loader != nil {
		loaded, loadErr = loader.LoadExternalResolvers(ctx)
	}

	combined := make([]ExternalResolver, 0, len(loaded)+len(staticCopy))
	combined = append(combined, loaded...)
	combined = append(combined, staticCopy...)
	sort.SliceStable(combined, func(i, j int) bool {
		if combined[i].Priority() != combined[j].Priority() {
			return combined[i].Priority() < combined[j].Priority()
		}
		return combined[i].ID() < combined[j].ID()
	})
	return combined, loadErr
}

func (r *StreamResolver) providerAvailable(p ExternalResolver) bool {
	if p == nil {
		return false
	}
	if p.Kind() == ProviderKindArchive {
		r.mu.RLock()
		bridge := r.archiveBridge
		r.mu.RUnlock()
		return bridge != nil && bridge.SupportsArchive()
	}
	if p.Kind() == ProviderKindYouTubeMusic {
		r.mu.RLock()
		bridge := r.youtubeBridge
		r.mu.RUnlock()
		return bridge != nil && bridge.SupportsYouTube()
	}
	return true
}

func (r *StreamResolver) queryExternalProviders(
	ctx context.Context,
	providers []ExternalResolver,
	track metadata.TrackMeta,
	opts ResolveOptions,
	quality string,
) ([]StreamCandidate, []ProviderError) {
	cands, errs, _ := r.queryExternalProvidersBatch(ctx, providers, track, opts, quality, true)
	return cands, errs
}

// providerFanOutConcurrency bounds how many provider calls run at once inside a
// single search window. It is a safety rail (the measured corpus has three
// enabled providers), never a gate: a provider beyond the cap starts as soon as
// a slot frees and is reported as skipped only if the window expires first.
const providerFanOutConcurrency = 6

// youtubeProviderFrom returns the registered YouTube Music provider, if any.
func youtubeProviderFrom(providers []ExternalResolver) ExternalResolver {
	for _, p := range providers {
		if p != nil && p.Kind() == ProviderKindYouTubeMusic {
			return p
		}
	}
	return nil
}

// archiveProviderFrom returns the registered Internet Archive provider, if any.
func archiveProviderFrom(providers []ExternalResolver) ExternalResolver {
	for _, p := range providers {
		if p != nil && p.Kind() == ProviderKindArchive {
			return p
		}
	}
	return nil
}

// queryExternalProvidersBatch starts every given provider in the same window and
// waits for all of them. UI M63: callers pass the full provider list (YouTube
// included) so source priority never decides who is consulted. The third return
// value is the earliest completion time (ms from the window start) of a provider
// that produced at least one candidate, or 0.
func (r *StreamResolver) queryExternalProvidersBatch(
	ctx context.Context,
	providers []ExternalResolver,
	track metadata.TrackMeta,
	opts ResolveOptions,
	quality string,
	emitDone bool,
) ([]StreamCandidate, []ProviderError, int64) {
	timeout := opts.ProviderTimeout
	if timeout <= 0 {
		timeout = defaultProviderTimeout
	}
	windowStart := time.Now()
	var firstCandidateMS int64

	type providerBatch struct {
		candidates []StreamCandidate
		err        *ProviderError
	}
	allowedKinds := make(map[string]struct{}, len(opts.OnlyProviderKinds))
	for _, kind := range opts.OnlyProviderKinds {
		allowedKinds[kind] = struct{}{}
	}
	batches := make([]providerBatch, len(providers))
	sem := make(chan struct{}, providerFanOutConcurrency)
	seen := make(map[string]struct{}, len(providers))

	var wg sync.WaitGroup
	for i, prov := range providers {
		if prov == nil {
			continue
		}
		if _, dup := seen[prov.ID()]; dup {
			continue
		}
		if len(allowedKinds) > 0 {
			if _, ok := allowedKinds[prov.Kind()]; !ok {
				continue
			}
		}
		seen[prov.ID()] = struct{}{}
		if !r.providerAvailable(prov) {
			if opts.Progress != nil {
				opts.Progress(ResolveProgress{
					Phase: ResolvePhaseProvider,
					Provider: &ProviderProgress{
						ID: prov.ID(), Kind: prov.Kind(), Name: prov.Name(),
						Priority: prov.Priority(), State: "skipped",
					},
					ExternalPhase:   "running",
					ExternalQueried: true,
					ProvidersTotal:  len(providers),
				})
			}
			continue
		}
		wg.Add(1)
		go func(idx int, p ExternalResolver) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			providerStart := time.Now()
			provTimeout := timeout
			provCtx, cancel := context.WithTimeout(ctx, provTimeout)
			defer cancel()

			cands, err := safeInvokeExternalResolver(provCtx, p, track, ResolveOptions{
				QualityProfile:  quality,
				ProviderTimeout: provTimeout,
			})
			if err != nil {
				status := 0
				var httpErr *ProviderHTTPError
				if errors.As(err, &httpErr) && httpErr != nil {
					status = httpErr.Status
				}
				var ytCapErr *YouTubeCapabilityError
				isDisabledYT := errors.As(err, &ytCapErr) && ytCapErr != nil && ytCapErr.State == "disabled"
				batches[idx].err = &ProviderError{
					ProviderID:   p.ID(),
					ProviderKind: p.Kind(),
					ProviderName: p.Name(),
					Error:        err.Error(),
					HTTPStatus:   status,
				}
				if opts.Progress != nil {
					state, code := "error", "failed"
					if isDisabledYT {
						state, code = "skipped", "disabled"
					} else if errors.Is(provCtx.Err(), context.DeadlineExceeded) {
						state, code = "timeout", "timeout"
					}
					opts.Progress(ResolveProgress{
						Phase: ResolvePhaseProvider,
						Provider: &ProviderProgress{
							ID: p.ID(), Kind: p.Kind(), Name: p.Name(), Priority: p.Priority(),
							State: state, ErrorCode: code,
							ElapsedMS: time.Since(providerStart).Milliseconds(),
						},
						ExternalPhase:   "running",
						ExternalQueried: true,
						ProvidersTotal:  len(providers),
					})
				}
				return
			}
			kept := make([]StreamCandidate, 0, len(cands))
			for j := range cands {
				cands[j].Tier = TierExternal
				cands[j].AvailabilityTier = metadata.AvailabilityExternal
				if cands[j].Visibility == "" {
					cands[j].Visibility = "PUBLIC_OPEN"
				}
				if cands[j].ProviderID == "" {
					cands[j].ProviderID = p.ID()
				}
				if cands[j].ProviderKind == "" {
					cands[j].ProviderKind = p.Kind()
				}
				if cands[j].ProviderName == "" {
					cands[j].ProviderName = p.Name()
				}
				if cands[j].ProviderPriority == 0 {
					cands[j].ProviderPriority = p.Priority()
				}
				if !applyExternalRelevanceGate(provCtx, r.log(), track, &cands[j]) {
					continue
				}
				cands[j].InfoHash = normalizeInfoHash(cands[j].InfoHash)
				if cands[j].InfoHash == "" && cands[j].MagnetURI != "" {
					cands[j].InfoHash = extractInfoHashFromMagnet(cands[j].MagnetURI)
				}
				if cands[j].CandidateID == "" {
					cands[j].CandidateID = buildExternalCandidateID(cands[j])
				}
				cands[j].Score = scoreExternalCandidate(track, cands[j], quality)
				kept = append(kept, cands[j])
			}
			batches[idx].candidates = kept
			if len(kept) > 0 {
				elapsed := time.Since(windowStart).Milliseconds()
				for {
					cur := atomic.LoadInt64(&firstCandidateMS)
					if cur > 0 && cur <= elapsed {
						break
					}
					if atomic.CompareAndSwapInt64(&firstCandidateMS, cur, elapsed) {
						break
					}
				}
			}
			if opts.Progress != nil {
				opts.Progress(ResolveProgress{
					Phase: ResolvePhaseProvider,
					Provider: &ProviderProgress{
						ID: p.ID(), Kind: p.Kind(), Name: p.Name(), Priority: p.Priority(),
						State: "ok", Candidates: len(kept),
						ElapsedMS: time.Since(providerStart).Milliseconds(),
					},
					Candidates:      kept,
					ExternalPhase:   "running",
					ExternalQueried: true,
					ProvidersTotal:  len(providers),
				})
			}
		}(i, prov)
	}
	wg.Wait()

	var (
		rawAll []StreamCandidate
		errs   []ProviderError
	)
	for _, b := range batches {
		if b.err != nil {
			errs = append(errs, *b.err)
		}
		rawAll = append(rawAll, b.candidates...)
	}
	if opts.Progress != nil && emitDone {
		done, failed := 0, 0
		for _, b := range batches {
			done++
			if b.err != nil {
				failed++
			}
		}
		opts.Progress(ResolveProgress{
			Phase:           ResolvePhaseExternalDone,
			ExternalPhase:   "done",
			ExternalQueried: true,
			ProvidersTotal:  len(providers),
			ProvidersDone:   done,
			ProvidersFailed: failed,
		})
	}

	return deduplicateExternalCandidates(rawAll), errs, atomic.LoadInt64(&firstCandidateMS)
}

func safeInvokeExternalResolver(ctx context.Context, p ExternalResolver, track metadata.TrackMeta, opts ResolveOptions) (cands []StreamCandidate, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("provider %s panicked: %v", p.Name(), rec)
		}
	}()
	return p.Resolve(ctx, track, opts)
}

func extractYouTubeCapabilityFromError(ctx context.Context, ytProvider ExternalResolver, errText string) (string, string) {
	if ytr, ok := ytProvider.(*YouTubeResolver); ok && ytr != nil {
		state, hint := ytr.ProbeState(ctx)
		if state != "" {
			return state, firstNonEmpty(hint, SanitizeYouTubeErrorText(errText))
		}
	}
	ce := MapYouTubeGRPCError(errors.New(errText))
	if ce != nil {
		return ce.State, ce.Msg
	}
	return "", ""
}

func deduplicateExternalCandidatesKeepLocal(in []StreamCandidate) []StreamCandidate {
	if len(in) <= 1 {
		return in
	}
	locals := make([]StreamCandidate, 0, len(in))
	exts := make([]StreamCandidate, 0, len(in))
	for _, c := range in {
		if c.Tier < TierExternal {
			locals = append(locals, c)
		} else {
			exts = append(exts, c)
		}
	}
	return append(locals, deduplicateExternalCandidates(exts)...)
}

func firstNonZeroInt64(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

func deduplicateExternalCandidates(in []StreamCandidate) []StreamCandidate {
	if len(in) <= 1 {
		return in
	}
	byKey := make(map[string]int, len(in))
	out := make([]StreamCandidate, 0, len(in))

	for _, c := range in {
		dedupHash := normalizeInfoHash(c.InfoHash)
		if dedupHash == "" && strings.TrimSpace(c.ArchiveIdentifier) != "" {
			dedupHash = "archive:" + strings.TrimSpace(c.ArchiveIdentifier) + ":" + strings.TrimSpace(c.ArchiveFileName)
		}
		if dedupHash == "" && strings.TrimSpace(c.YouTubeVideoID) != "" {
			dedupHash = "youtube:" + strings.TrimSpace(c.YouTubeVideoID)
		}
		if dedupHash == "" {
			dedupHash = strings.TrimSpace(c.MagnetURI)
		}
		if dedupHash == "" {
			dedupHash = strings.TrimSpace(c.DownloadURL)
		}
		if dedupHash == "" && strings.TrimSpace(c.CandidateID) != "" {
			dedupHash = "cid:" + strings.TrimSpace(c.CandidateID)
		}
		fileIdx := int32(-1)
		if c.FileIndex != nil {
			fileIdx = *c.FileIndex
		}
		key := fmt.Sprintf("%s|%d", dedupHash, fileIdx)

		existingPos, exists := byKey[key]
		if !exists {
			byKey[key] = len(out)
			out = append(out, c)
			continue
		}

		// Merge trackers and keep the stronger / higher-priority candidate.
		mergedTrackers := dedupNonEmptyStrings(append(append([]string(nil), out[existingPos].Trackers...), c.Trackers...))
		existing := out[existingPos]
		replace := false
		if c.Seeders > existing.Seeders {
			replace = true
		} else if c.Seeders == existing.Seeders && c.Score > existing.Score {
			replace = true
		} else if c.Seeders == existing.Seeders && c.Score == existing.Score && c.ProviderPriority < existing.ProviderPriority {
			replace = true
		}

		if replace {
			copyMissingCandidateQuality(&c, &existing)
			if c.SizeBytes == 0 {
				c.SizeBytes = existing.SizeBytes
			}
			c.Trackers = mergedTrackers
			out[existingPos] = c
		} else {
			copyMissingCandidateQuality(&existing, &c)
			if existing.SizeBytes == 0 {
				existing.SizeBytes = c.SizeBytes
			}
			existing.Trackers = mergedTrackers
			out[existingPos] = existing
		}
	}
	return out
}

func applyExternalRelevanceGate(ctx context.Context, logger *slog.Logger, track metadata.TrackMeta, c *StreamCandidate) bool {
	if c == nil {
		return false
	}
	if c.RelevanceTier > 0 {
		return true
	}
	combinedTitle := strings.TrimSpace(c.ReleaseTitle + " " + c.FileName)
	if combinedTitle == "" && c.ProviderKind != ProviderKindTorznab {
		// Allow unlabeled non-Torznab direct/addon stream stubs when no release title is present.
		c.RelevanceTier = RelevancePartialArtist
		c.RelevanceScore = 60
		c.RelevanceReason = "unlabeled external provider stream"
		return true
	}
	eval := EvaluateCandidateRelevance(track, combinedTitle)
	if !eval.Accepted {
		appendTraceDiscard(ctx, fmt.Sprintf("[%s] %s", c.ProviderName, eval.Reason))
		if logger != nil {
			logger.Debug("external candidate discarded by relevance gate",
				"provider", c.ProviderName,
				"title", combinedTitle,
				"seeders", c.Seeders,
				"reason", eval.Reason,
			)
		}
		return false
	}
	c.RelevanceTier = eval.Tier
	c.RelevanceScore = eval.Score
	c.RelevanceReason = eval.Reason
	return true
}

func scoreExternalCandidate(track metadata.TrackMeta, c StreamCandidate, profile string) float64 {
	relScore := c.RelevanceScore
	if c.RelevanceTier == 0 {
		combinedTitle := strings.TrimSpace(c.ReleaseTitle + " " + c.FileName)
		if combinedTitle == "" && c.ProviderKind != ProviderKindTorznab {
			relScore = 60
		} else {
			eval := EvaluateCandidateRelevance(track, combinedTitle)
			relScore = eval.Score
		}
	}
	score := float64(relScore)

	// Pre-resolved file index avoids an extra BEP 9 inspection round-trip.
	if c.FileIndex != nil && *c.FileIndex >= 0 {
		score += 6
	}

	score += qualityBonus(profile, c.Codec, c.BitrateKbps, c.Seeders, false)

	// Logarithmic seeder health boost for external public swarms.
	if c.Seeders > 0 {
		score += math.Min(18, math.Log2(float64(c.Seeders)+1)*3.0)
	}

	// Small tie-breaker favoring higher configured provider priority (lower number = higher priority).
	if c.ProviderPriority > 0 {
		score += math.Max(0, 3.0-float64(c.ProviderPriority-1)*0.25)
	}

	return math.Round(score*10) / 10
}

func isDiscographyReleaseTitle(normRelease string) bool {
	for _, kw := range []string{"discography", "discografia", "complete", "anthology", "collection"} {
		if strings.Contains(normRelease, kw) {
			return true
		}
	}
	return false
}

func rankCandidates(candidates []StreamCandidate, preferPeerPolis, preferDebrid bool) {
	policy := DefaultSourceRankingPolicy()
	policy.PreferPeerPolisGroups = preferPeerPolis
	policy.PreferDebridOverSwarm = preferDebrid
	RankCandidatesWithPolicy(candidates, policy)
}

func (r *StreamResolver) resolvePeerPolisTiers(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions, quality string) ([]StreamCandidate, error) {
	localGroupID, localPiecesRoot, isDirectLocal := parseLocalTrackID(track.RecordingMBID)

	groups, _ := r.daemon.ListGroups(ctx)
	groupByID := make(map[string]*pbv1.GroupSummary, len(groups))
	for _, g := range groups {
		if g != nil && g.GetGroupId() != "" {
			groupByID[g.GetGroupId()] = g
		}
	}

	localInfoHashes, localPiecesRoots := r.collectLocalInventory(ctx)
	localUserID := r.daemon.Status().UserID

	hits, err := r.queryDaemonHits(ctx, track, localGroupID, isDirectLocal, opts.PreferredGroupIDs)
	if err != nil {
		return nil, err
	}

	seenStreamKey := make(map[string]struct{})
	candidates := make([]StreamCandidate, 0, len(hits))
	for _, hit := range hits {
		if hit == nil || !isAudioHit(hit) {
			continue
		}

		dedupKey := hit.GetGroupId() + "|" + hit.GetPiecesRootHex() + "|" + hit.GetFileName()
		if _, dup := seenStreamKey[dedupKey]; dup {
			continue
		}
		seenStreamKey[dedupKey] = struct{}{}

		var matchScore float64
		if isDirectLocal && hit.GetGroupId() == localGroupID && hit.GetPiecesRootHex() == localPiecesRoot {
			matchScore = 1000
		} else {
			matchScore = scoreTrackMatch(track, hit)
			if matchScore < 35 {
				continue
			}
		}

		streamURL := r.daemon.BuildStreamURL(hit.GetStreamUrl(), hit.GetGroupId(), hit.GetPiecesRootHex())
		if streamURL == "" {
			continue
		}

		group := groupByID[hit.GetGroupId()]
		groupName := strings.TrimSpace(hit.GetGroupName())
		if groupName == "" && group != nil {
			groupName = group.GetName()
		}

		var swarm *pbv1.SwarmStatus
		if hit.GetInfoHashV2Hex() != "" && hit.GetGroupId() != "" {
			if st, sErr := r.daemon.GetSwarmHealth(ctx, hit.GetGroupId(), hit.GetInfoHashV2Hex()); sErr == nil {
				swarm = st
			}
		}

		isLocal := false
		if !hit.GetRemote() {
			if localPiecesRoots[hit.GetPiecesRootHex()] || localInfoHashes[hit.GetInfoHashV2Hex()] {
				isLocal = true
			} else if localUserID != "" && hit.GetOwnerUserId() == localUserID {
				isLocal = true
			} else if swarm != nil && (swarm.GetComplete() || swarm.GetIsSeeding()) {
				isLocal = true
			}
		}

		tier, availTier, sourceLabel := classifyTier(isLocal, group, hit)
		visibility := resolveVisibility(hit, group, swarm)
		hitQuality := inferQualityFromHit(hit)
		codec, bitrateKbps := hitQuality.Codec, hitQuality.BitrateKbps

		seeders := 0
		activePeers := 0
		leechers := 0
		complete := isLocal
		if swarm != nil {
			seeders = int(swarm.GetConnectedSeeders())
			activePeers = int(swarm.GetActivePeers())
			if activePeers > seeders {
				leechers = activePeers - seeders
			}
			if swarm.GetComplete() {
				complete = true
			}
		}
		if isLocal && seeders == 0 {
			seeders = 1
		}

		totalScore := matchScore + qualityBonus(quality, codec, bitrateKbps, seeders, complete)
		providerName := groupName
		if providerName == "" {
			providerName = sourceLabel
		}
		var rgPtr *library.ReplayGainRecord
		if rg, ok := library.ParseReplayGainTags(hit.GetTags()); ok {
			rg.TrackKey = library.CanonicalReplayGainKey(track.RecordingMBID, hit.GetPiecesRootHex(), track.ArtistName, track.Title)
			rgCopy := rg
			rgPtr = &rgCopy
		}
		candidates = append(candidates, StreamCandidate{
			CandidateID:      fmt.Sprintf("pp:%s:%s", hit.GetGroupId(), hit.GetPiecesRootHex()),
			Tier:             tier,
			AvailabilityTier: availTier,
			SourceLabel:      sourceLabel,
			ProviderID:       hit.GetGroupId(),
			ProviderKind:     ProviderKindPeerPolis,
			ProviderName:     providerName,
			Delivery:         DeliveryPeerPolis,
			GroupID:          hit.GetGroupId(),
			GroupName:        groupName,
			Visibility:       visibility,
			InfoHash:         normalizeInfoHash(firstNonEmpty(hit.GetInfoHashV2Hex(), hit.GetInfoHashV1Hex())),
			InfoHashV2Hex:    hit.GetInfoHashV2Hex(),
			PiecesRoot:       hit.GetPiecesRootHex(),
			StreamURL:        streamURL,
			FileName:         hit.GetFileName(),
			MimeType:         hit.GetMimeType(),
			Codec:            codec,
			BitrateKbps:      bitrateKbps,
			SampleRateHz:     hitQuality.SampleRateHz,
			BitDepth:         hitQuality.BitDepth,
			Channels:         hitQuality.Channels,
			QualityProbed:    hitQuality.Probed,
			SizeBytes:        hit.GetSizeBytes(),
			Seeders:          seeders,
			Leechers:         leechers,
			ActivePeers:      activePeers,
			Complete:         complete,
			IsLocal:          isLocal,
			ReplayGain:       rgPtr,
			Score:            math.Round(totalScore*10) / 10,
		})
	}

	// Direct PeerPolis track fallback (e.g., Push Channel releases played via local:track:<group_id>:<pieces_root_hex>
	// even if FTS5 title search returned zero hits).
	if len(candidates) == 0 && isDirectLocal {
		if streamURL := r.daemon.BuildStreamURL("", localGroupID, localPiecesRoot); streamURL != "" {
			group := groupByID[localGroupID]
			groupName := localGroupID
			if group != nil && strings.TrimSpace(group.GetName()) != "" {
				groupName = group.GetName()
			}
			isLocal := localPiecesRoots[localPiecesRoot]
			tier, availTier, sourceLabel := classifyTier(isLocal, group, nil)
			visibility := resolveVisibility(nil, group, nil)
			codec, bitrateKbps := inferCodecAndBitrateFromText(track.Title)
			seeders := 0
			if isLocal {
				seeders = 1
			}
			candidates = append(candidates, StreamCandidate{
				CandidateID:      fmt.Sprintf("pp:%s:%s", localGroupID, localPiecesRoot),
				Tier:             tier,
				AvailabilityTier: availTier,
				SourceLabel:      sourceLabel,
				ProviderID:       localGroupID,
				ProviderKind:     ProviderKindPeerPolis,
				ProviderName:     groupName,
				Delivery:         DeliveryPeerPolis,
				GroupID:          localGroupID,
				GroupName:        groupName,
				Visibility:       visibility,
				PiecesRoot:       localPiecesRoot,
				StreamURL:        streamURL,
				FileName:         track.Title,
				Codec:            codec,
				BitrateKbps:      bitrateKbps,
				Seeders:          seeders,
				Complete:         isLocal,
				IsLocal:          isLocal,
				Score:            1000,
			})
		}
	}

	return candidates, nil
}

// AnnotateTracks populates AvailabilityTier on catalog TrackMeta slices using offline pins and PeerPolis search hits.
func (r *StreamResolver) AnnotateTracks(ctx context.Context, tracks []metadata.TrackMeta) {
	if len(tracks) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.RLock()
	offlinePins := r.offlinePins
	effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
	r.mu.RUnlock()

	if offlinePins != nil {
		for i := range tracks {
			if _, ok := resolveOfflinePinnedCandidate(ctx, offlinePins, tracks[i]); ok {
				tracks[i].AvailabilityTier = metadata.AvailabilityLocal
			}
		}
	}

	if effectiveOffline || r.daemon == nil || !r.daemon.IsConnected() {
		return
	}

	groups, _ := r.daemon.ListGroups(ctx)
	groupByID := make(map[string]*pbv1.GroupSummary, len(groups))
	for _, g := range groups {
		if g != nil && g.GetGroupId() != "" {
			groupByID[g.GetGroupId()] = g
		}
	}
	localInfoHashes, localPiecesRoots := r.collectLocalInventory(ctx)
	localUserID := r.daemon.Status().UserID

	querySet := make(map[string]struct{})
	for _, tr := range tracks {
		if tr.AvailabilityTier != "" && tr.AvailabilityTier != metadata.AvailabilityUnknown {
			continue
		}
		q := strings.TrimSpace(tr.ArtistName)
		if q == "" {
			q = strings.TrimSpace(tr.Title)
		}
		if q != "" {
			querySet[q] = struct{}{}
		}
		if len(querySet) >= 3 {
			break
		}
	}

	var allHits []*pbv1.SearchHit
	for q := range querySet {
		if ctx.Err() != nil {
			return
		}
		hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
			Query:          q,
			MimeTypePrefix: "audio/",
			Limit:          50,
		})
		if err == nil {
			allHits = append(allHits, hits...)
		}
	}
	if len(allHits) == 0 {
		return
	}

	for i := range tracks {
		bestRank := availabilityPriority(tracks[i].AvailabilityTier)
		bestTier := tracks[i].AvailabilityTier
		if bestTier == "" {
			bestTier = metadata.AvailabilityUnknown
		}
		for _, hit := range allHits {
			if hit == nil || !isAudioHit(hit) {
				continue
			}
			if scoreTrackMatch(tracks[i], hit) < 40 {
				continue
			}
			isLocal := !hit.GetRemote() && (localPiecesRoots[hit.GetPiecesRootHex()] ||
				localInfoHashes[hit.GetInfoHashV2Hex()] ||
				(localUserID != "" && hit.GetOwnerUserId() == localUserID))
			_, avail, _ := classifyTier(isLocal, groupByID[hit.GetGroupId()], hit)
			if p := availabilityPriority(avail); p > bestRank {
				bestRank = p
				bestTier = avail
			}
		}
		tracks[i].AvailabilityTier = bestTier
	}
}

func (r *StreamResolver) queryDaemonHits(ctx context.Context, track metadata.TrackMeta, localGroupID string, isDirectLocal bool, preferredGroups []string) ([]*pbv1.SearchHit, error) {
	if isDirectLocal {
		q := strings.TrimSpace(track.Title)
		hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
			Query:          q,
			GroupIds:       []string{localGroupID},
			MimeTypePrefix: "audio/",
			Limit:          40,
		})
		if err != nil {
			return nil, err
		}
		if len(hits) > 0 {
			return hits, nil
		}
	}

	primaryQuery := strings.TrimSpace(strings.TrimSpace(track.ArtistName) + " " + strings.TrimSpace(track.Title))
	if primaryQuery == "" {
		primaryQuery = strings.TrimSpace(track.Title)
	}
	if primaryQuery == "" {
		return nil, nil
	}

	hits, err := r.daemon.Search(ctx, &pbv1.SearchRequest{
		Query:          primaryQuery,
		GroupIds:       preferredGroups,
		MimeTypePrefix: "audio/",
		Limit:          40,
	})
	if err != nil {
		return nil, err
	}
	if len(hits) > 0 || strings.TrimSpace(track.Title) == "" || strings.TrimSpace(track.Title) == primaryQuery {
		return hits, nil
	}

	return r.daemon.Search(ctx, &pbv1.SearchRequest{
		Query:          strings.TrimSpace(track.Title),
		GroupIds:       preferredGroups,
		MimeTypePrefix: "audio/",
		Limit:          40,
	})
}

func (r *StreamResolver) collectLocalInventory(ctx context.Context) (infoHashes map[string]bool, piecesRoots map[string]bool) {
	infoHashes = make(map[string]bool)
	piecesRoots = make(map[string]bool)

	if mountsResp, err := r.daemon.ListShareMounts(ctx, ""); err == nil && mountsResp != nil {
		for _, m := range mountsResp.GetMounts() {
			if m != nil && m.GetInfoHashV2Hex() != "" {
				infoHashes[m.GetInfoHashV2Hex()] = true
			}
		}
	}
	if leasesResp, err := r.daemon.ListStorageLeases(ctx, ""); err == nil && leasesResp != nil {
		for _, l := range leasesResp.GetLeases() {
			if l == nil {
				continue
			}
			if l.GetInfoHashV2Hex() != "" {
				infoHashes[l.GetInfoHashV2Hex()] = true
			}
			if l.GetPiecesRootHex() != "" {
				piecesRoots[l.GetPiecesRootHex()] = true
			}
		}
	}
	return infoHashes, piecesRoots
}

func classifyTier(isLocal bool, group *pbv1.GroupSummary, hit *pbv1.SearchHit) (int, string, string) {
	if isLocal {
		return TierLocal, metadata.AvailabilityLocal, "Local / Pool"
	}
	if group != nil {
		switch group.GetTier() {
		case pbv1.GroupTier_GROUP_TIER_SELF, pbv1.GroupTier_GROUP_TIER_DYADIC, pbv1.GroupTier_GROUP_TIER_PRIVATE:
			return TierPrivateGroup, metadata.AvailabilityPrivateGroup, "Private Group"
		case pbv1.GroupTier_GROUP_TIER_PUBLIC:
			return TierPublicGroup, metadata.AvailabilityPublicGroup, "Public Group"
		}
	}
	if hit.GetRemote() || hit.GetSwarmVisibility() == pbv1.SwarmVisibility_SWARM_VISIBILITY_PUBLIC_OPEN {
		return TierPublicGroup, metadata.AvailabilityPublicGroup, "Public Group"
	}
	return TierPrivateGroup, metadata.AvailabilityPrivateGroup, "Private Group"
}

func resolveVisibility(hit *pbv1.SearchHit, group *pbv1.GroupSummary, swarm *pbv1.SwarmStatus) string {
	if swarm != nil {
		if s := daemon.FormatSwarmVisibility(swarm.GetSwarmVisibility()); s != "" {
			return s
		}
	}
	if s := daemon.FormatSwarmVisibility(hit.GetSwarmVisibility()); s != "" {
		return s
	}
	if group != nil {
		if s := daemon.FormatSwarmVisibility(group.GetDefaultSwarmVisibility()); s != "" {
			return s
		}
		if group.GetTier() == pbv1.GroupTier_GROUP_TIER_PUBLIC {
			return "PUBLIC_OPEN"
		}
	}
	return "ISOLATED"
}

func scoreTrackMatch(track metadata.TrackMeta, hit *pbv1.SearchHit) float64 {
	tags := hit.GetTags()
	hitTitle := strings.TrimSpace(tags["title"])
	if hitTitle == "" {
		hitTitle = stripTrackNumberPrefix(strings.TrimSuffix(hit.GetFileName(), filepath.Ext(hit.GetFileName())))
	}
	hitArtist := strings.TrimSpace(tags["artist"])
	hitAlbum := strings.TrimSpace(tags["album"])
	if hitAlbum == "" {
		dir := filepath.Base(filepath.Dir(hit.GetRelativePath()))
		if dir != "." && dir != "/" {
			hitAlbum = dir
		}
	}

	titleScore := stringMatchScore(track.Title, hitTitle, 60)
	if titleScore < 20 {
		return 0
	}

	score := titleScore

	normTrackArtist := normalizeText(track.ArtistName)
	normHitArtist := normalizeText(hitArtist)
	if normTrackArtist != "" {
		if normHitArtist != "" {
			artScore := stringMatchScore(track.ArtistName, hitArtist, 30)
			if artScore == 0 {
				score -= 25
			} else {
				score += artScore
			}
		} else {
			pathNorm := normalizeText(hit.GetRelativePath() + " " + hit.GetFileName())
			if strings.Contains(pathNorm, normTrackArtist) {
				score += 18
			}
		}
	}

	if strings.TrimSpace(track.AlbumTitle) != "" && hitAlbum != "" {
		score += stringMatchScore(track.AlbumTitle, hitAlbum, 15)
	}

	if track.DurationMS > 0 {
		if hitDurMS := parseDurationTagMS(tags); hitDurMS > 0 {
			diff := math.Abs(float64(track.DurationMS - hitDurMS))
			switch {
			case diff <= 2000:
				score += 20
			case diff <= 5000:
				score += 10
			case diff > 30000:
				score -= 20
			}
		}
	}

	return score
}

func stringMatchScore(want, got string, maxPoints float64) float64 {
	a := normalizeText(want)
	b := normalizeText(got)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return maxPoints
	}
	if strings.Contains(b, a) || strings.Contains(a, b) {
		shorter := float64(min(len(a), len(b)))
		longer := float64(max(len(a), len(b)))
		ratio := shorter / longer
		return maxPoints * (0.65 + 0.30*ratio)
	}

	tokensA := strings.Fields(a)
	tokensB := strings.Fields(b)
	if len(tokensA) == 0 || len(tokensB) == 0 {
		return 0
	}
	setB := make(map[string]struct{}, len(tokensB))
	for _, t := range tokensB {
		setB[t] = struct{}{}
	}
	common := 0
	seenA := make(map[string]struct{}, len(tokensA))
	for _, t := range tokensA {
		if _, dup := seenA[t]; dup {
			continue
		}
		seenA[t] = struct{}{}
		if _, ok := setB[t]; ok {
			common++
		}
	}
	union := len(seenA) + len(setB) - common
	if union <= 0 || common == 0 {
		return 0
	}
	return maxPoints * (float64(common) / float64(union)) * 0.85
}

func normalizeText(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, trimmed)
	if err != nil {
		folded = trimmed
	}
	folded = strings.ToLower(folded)

	var b strings.Builder
	prevSpace := false
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func stripTrackNumberPrefix(name string) string {
	s := strings.TrimSpace(name)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9') {
		i++
	}
	if i == 0 {
		return s
	}
	rest := strings.TrimSpace(s[i:])
	rest = strings.TrimLeft(rest, ".-_ ")
	if rest == "" {
		return s
	}
	return rest
}

func parseDurationTagMS(tags map[string]string) int64 {
	if len(tags) == 0 {
		return 0
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(tags["duration_ms"]), 10, 64); err == nil && v > 0 {
		return v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(tags["duration_sec"]), 64); err == nil && v > 0 {
		return int64(v * 1000)
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(tags["duration"]), 64); err == nil && v > 0 {
		if v > 10000 {
			return int64(v)
		}
		return int64(v * 1000)
	}
	return 0
}

func inferCodecAndBitrate(hit *pbv1.SearchHit) (string, int) {
	tags := hit.GetTags()
	codec := strings.ToLower(strings.TrimSpace(tags["codec"]))
	if codec == "" {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(hit.GetFileName()), "."))
		switch ext {
		case "flac", "opus", "ogg", "mp3", "m4a", "aac", "wav", "alac":
			codec = ext
		}
	}
	if codec == "" {
		mime := strings.ToLower(hit.GetMimeType())
		switch {
		case strings.Contains(mime, "flac"):
			codec = "flac"
		case strings.Contains(mime, "opus"):
			codec = "opus"
		case strings.Contains(mime, "ogg"):
			codec = "ogg"
		case strings.Contains(mime, "mpeg"), strings.Contains(mime, "mp3"):
			codec = "mp3"
		case strings.Contains(mime, "mp4"), strings.Contains(mime, "aac"):
			codec = "aac"
		case strings.Contains(mime, "wav"):
			codec = "wav"
		}
	}

	bitrate, _ := strconv.Atoi(strings.TrimSpace(tags["bitrate_kbps"]))
	if bitrate == 0 {
		if bps, err := strconv.Atoi(strings.TrimSpace(tags["bitrate"])); err == nil && bps > 0 {
			if bps > 10000 {
				bitrate = bps / 1000
			} else {
				bitrate = bps
			}
		}
	}
	return strings.ToUpper(codec), bitrate
}

func inferQualityFromHit(hit *pbv1.SearchHit) AudioQualityInfo {
	codec, bitrate := inferCodecAndBitrate(hit)
	tags := hit.GetTags()
	info := AudioQualityInfo{
		Codec:       codec,
		BitrateKbps: bitrate,
	}
	if sr, err := strconv.Atoi(strings.TrimSpace(tags["sample_rate_hz"])); err == nil && sr > 0 {
		info.SampleRateHz = sr
	}
	if bd, err := strconv.Atoi(strings.TrimSpace(tags["bit_depth"])); err == nil && bd > 0 {
		info.BitDepth = bd
	}
	if ch, err := strconv.Atoi(strings.TrimSpace(tags["channels"])); err == nil && ch > 0 {
		info.Channels = ch
	}
	if hit != nil {
		if c := strings.ToUpper(strings.TrimSpace(hit.GetCodec())); c != "" {
			info.Codec = c
			info.Probed = true
		}
		if br := int(hit.GetBitrateKbps()); br > 0 {
			info.BitrateKbps = br
			info.Probed = true
		}
		if sr := int(hit.GetSampleRateHz()); sr > 0 {
			info.SampleRateHz = sr
			info.Probed = true
		}
		if bd := int(hit.GetBitDepth()); bd > 0 {
			info.BitDepth = bd
			info.Probed = true
		}
		if ch := int(hit.GetChannels()); ch > 0 {
			info.Channels = ch
			info.Probed = true
		}
	}
	return info
}

func qualityBonus(profile, codec string, bitrateKbps, seeders int, complete bool) float64 {
	c := strings.ToLower(codec)
	isLossless := c == "flac" || c == "wav" || c == "alac"
	switch profile {
	case QualityBalanced:
		switch {
		case c == "opus" || c == "ogg":
			return 12
		case c == "mp3" || c == "aac" || c == "m4a":
			if bitrateKbps >= 256 {
				return 11
			}
			return 8
		case isLossless:
			return 9
		default:
			return 4
		}
	case QualityFastest:
		bonus := float64(min(seeders, 20))
		if complete {
			bonus += 10
		}
		return bonus
	default: // QualityLossless
		switch {
		case isLossless:
			return 15
		case c == "opus" || c == "ogg":
			return 9
		case c == "mp3" || c == "aac" || c == "m4a":
			return 5
		default:
			return 2
		}
	}
}

func isAudioHit(hit *pbv1.SearchHit) bool {
	mime := strings.ToLower(strings.TrimSpace(hit.GetMimeType()))
	if strings.HasPrefix(mime, "audio/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(hit.GetFileName())) {
	case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".aac", ".wav", ".alac":
		return true
	}
	return mime == "" && len(hit.GetTags()) > 0
}

func parseLocalTrackID(id string) (groupID, piecesRoot string, ok bool) {
	if !strings.HasPrefix(id, "local:track:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(id, "local:track:")
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func normalizeQuality(profile string) string {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case QualityBalanced:
		return QualityBalanced
	case QualityFastest:
		return QualityFastest
	default:
		return QualityLossless
	}
}

func normalizeFallbackMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case FallbackAsk:
		return FallbackAsk
	default:
		return FallbackAuto
	}
}

func availabilityPriority(tier string) int {
	switch tier {
	case metadata.AvailabilityLocal:
		return 4
	case metadata.AvailabilityPrivateGroup:
		return 3
	case metadata.AvailabilityPublicGroup:
		return 2
	case metadata.AvailabilityExternal:
		return 1
	default:
		return 0
	}
}

func resolveOfflinePinnedCandidate(ctx context.Context, lookup OfflinePinLookup, track metadata.TrackMeta) (StreamCandidate, bool) {
	if lookup == nil {
		return StreamCandidate{}, false
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	pin, found, err := lookup.FindPinnedTrack(ctx, trackKey, track.RecordingMBID, track.ArtistName, track.Title)
	if err != nil || !found || pin == nil {
		return StreamCandidate{}, false
	}
	return offlineCandidateFromPin(pin)
}

// resolvePreferredOfflineCandidate honors an explicit local-version choice. It
// only consults identities the core already owns (pin id / content id); a stale
// or missing choice falls back to normal ranking.
func resolvePreferredOfflineCandidate(ctx context.Context, lookup OfflinePinLookup, opts ResolveOptions, track metadata.TrackMeta) (StreamCandidate, bool) {
	preferred, ok := lookup.(PreferredOfflinePinLookup)
	if !ok {
		return StreamCandidate{}, false
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	if id := strings.TrimSpace(opts.PreferredPinID); id != "" {
		pin, found, err := preferred.FindPinnedTrackByID(ctx, id)
		if err == nil && found && pin != nil {
			if cand, built := offlineCandidateFromPin(pin); built {
				return cand, true
			}
		}
	}
	if cid := strings.TrimSpace(opts.PreferredContentID); cid != "" {
		pin, found, err := preferred.FindPinnedTrackByContentID(ctx, cid, trackKey, track.RecordingMBID, track.ArtistName, track.Title)
		if err == nil && found && pin != nil {
			if cand, built := offlineCandidateFromPin(pin); built {
				return cand, true
			}
		}
	}
	return StreamCandidate{}, false
}

func offlineCandidateFromPin(pin *library.OfflinePin) (StreamCandidate, bool) {
	if pin == nil || strings.TrimSpace(pin.LocalPath) == "" {
		return StreamCandidate{}, false
	}
	info, statErr := os.Stat(pin.LocalPath)
	if statErr != nil || info.IsDir() || info.Size() <= 0 {
		return StreamCandidate{}, false
	}
	absPath, absErr := filepath.Abs(pin.LocalPath)
	if absErr != nil {
		absPath = pin.LocalPath
	}
	fileURL := (&url.URL{
		Scheme: "file",
		Path:   filepath.ToSlash(absPath),
	}).String()
	baseName := filepath.Base(absPath)
	localQuality := ProbeLocalAudioFile(absPath)
	storedQuality := library.OfflineAudioQuality{
		Codec: pin.Codec, BitrateKbps: pin.BitrateKbps, SampleRateHz: pin.SampleRateHz,
		BitDepth: pin.BitDepth, Channels: pin.Channels,
		Probed: pin.Codec != "" || pin.BitrateKbps > 0 || pin.SampleRateHz > 0 || pin.BitDepth > 0,
	}
	mergedQuality := library.MergeOfflineAudioQuality(storedQuality, library.OfflineAudioQuality{
		Codec: localQuality.Codec, BitrateKbps: localQuality.BitrateKbps,
		SampleRateHz: localQuality.SampleRateHz, BitDepth: localQuality.BitDepth,
		Channels: localQuality.Channels, Probed: localQuality.Probed,
	})
	cand := StreamCandidate{
		CandidateID:      "offline:" + pin.PinID,
		Tier:             TierLocal,
		AvailabilityTier: metadata.AvailabilityLocal,
		ProviderID:       pin.PinID,
		GroupID:          pin.GroupID,
		GroupName:        pin.OriginGroupName,
		Visibility:       "ISOLATED",
		ContentID:        strings.TrimSpace(pin.ContentID),
		PiecesRoot:       pin.PiecesRoot,
		StreamURL:        fileURL,
		FileName:         baseName,
		ReleaseTitle:     pin.OriginReleaseTitle,
		Codec:            mergedQuality.Codec,
		BitrateKbps:      mergedQuality.BitrateKbps,
		SampleRateHz:     mergedQuality.SampleRateHz,
		BitDepth:         mergedQuality.BitDepth,
		Channels:         mergedQuality.Channels,
		QualityProbed:    mergedQuality.Probed,
		SizeBytes:        uint64(info.Size()),
		Seeders:          1,
		Complete:         true,
		IsLocal:          true,
		Score:            1200,
	}
	prov := provenanceFromPin(pin)
	if prov.ProviderKind != "" || prov.ProviderName != "" {
		applyProvenanceToCandidate(&cand, prov)
	} else {
		applyUnknownPinProvenance(&cand, "offline_pin")
	}
	return cand, true
}

func hasPlayableLocalCandidate(candidates []StreamCandidate) bool {
	for _, c := range candidates {
		if c.Tier == TierLocal && c.IsLocal && c.Complete && strings.HasPrefix(strings.TrimSpace(c.StreamURL), "file://") {
			return true
		}
	}
	return false
}

func normalizeFastPathToken(raw string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, strings.ToLower(strings.TrimSpace(raw)))
	if err != nil {
		folded = strings.ToLower(strings.TrimSpace(raw))
	}
	return strings.Join(strings.Fields(folded), " ")
}

func (r *StreamResolver) resolveDaemonLocalLibraryCandidate(ctx context.Context, track metadata.TrackMeta, preferredContentID string) (StreamCandidate, bool) {
	if r == nil || r.daemon == nil {
		return StreamCandidate{}, false
	}
	libLookup, ok := r.daemon.(DaemonLibraryLookup)
	if !ok || !libLookup.SupportsLibrary() {
		return StreamCandidate{}, false
	}
	wantTitle := normalizeFastPathToken(track.Title)
	if wantTitle == "" {
		return StreamCandidate{}, false
	}
	wantArtist := normalizeFastPathToken(track.ArtistName)

	pinsResp, err := libLookup.ListLibraryPins(ctx, "", "", 500)
	if err != nil || pinsResp == nil {
		return StreamCandidate{}, false
	}
	preferred := strings.TrimSpace(preferredContentID)
	for _, pin := range pinsResp.GetPins() {
		if pin == nil || pin.GetItem() == nil {
			continue
		}
		it := pin.GetItem()
		if !strings.EqualFold(strings.TrimSpace(it.GetState()), "present") || it.GetSizeBytes() == 0 {
			continue
		}
		if preferred != "" && !strings.EqualFold(strings.TrimSpace(it.GetContentId()), preferred) {
			continue
		}
		itTitle := normalizeFastPathToken(it.GetTitle())
		if preferred == "" && (itTitle == "" || itTitle != wantTitle) {
			continue
		}
		if preferred == "" && wantArtist != "" {
			itArtist := normalizeFastPathToken(it.GetArtist())
			itAlbumArtist := normalizeFastPathToken(it.GetAlbumArtist())
			if itArtist != "" && itArtist != wantArtist && itAlbumArtist != wantArtist &&
				!strings.Contains(itArtist, wantArtist) && !strings.Contains(wantArtist, itArtist) {
				continue
			}
		}
		pathResp, pErr := libLookup.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: it.GetContentId()})
		if pErr != nil || pathResp == nil || !pathResp.GetFound() {
			continue
		}
		absPath := strings.TrimSpace(pathResp.GetAbsPath())
		if absPath == "" {
			continue
		}
		info, statErr := os.Stat(absPath)
		if statErr != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		if cleanAbs, absErr := filepath.Abs(absPath); absErr == nil {
			absPath = cleanAbs
		}
		fileURL := (&url.URL{
			Scheme: "file",
			Path:   filepath.ToSlash(absPath),
		}).String()
		baseName := filepath.Base(absPath)
		localQuality := ProbeLocalAudioFile(absPath)
		if localQuality.Codec == "" && it.GetMimeType() != "" {
			c, br := inferCodecAndBitrate(&pbv1.SearchHit{FileName: baseName, MimeType: it.GetMimeType()})
			localQuality.Codec = c
			if localQuality.BitrateKbps == 0 {
				localQuality.BitrateKbps = br
			}
		}
		if c := strings.ToUpper(strings.TrimSpace(it.GetCodec())); c != "" {
			localQuality.Codec = c
			localQuality.Probed = true
		}
		if br := int(it.GetBitrateKbps()); br > 0 {
			localQuality.BitrateKbps = br
			localQuality.Probed = true
		}
		if sr := int(it.GetSampleRateHz()); sr > 0 {
			localQuality.SampleRateHz = sr
			localQuality.Probed = true
		}
		if bd := int(it.GetBitDepth()); bd > 0 {
			localQuality.BitDepth = bd
			localQuality.Probed = true
		}
		if ch := int(it.GetChannels()); ch > 0 {
			localQuality.Channels = ch
			localQuality.Probed = true
		}
		label := "Local Library"
		if pin.GetPinKind() == "auto_cache" || pin.GetPinKind() == "prefetch" {
			label = "Local Cache"
		}
		daemonInfo := library.ProvenanceFromDaemonItem(it)
		cand := StreamCandidate{
			CandidateID:      "daemonlib:" + pin.GetPinId(),
			Tier:             TierLocal,
			AvailabilityTier: metadata.AvailabilityLocal,
			SourceLabel:      label,
			ProviderID:       pin.GetPinId(),
			ContentID:        strings.TrimSpace(it.GetContentId()),
			PiecesRoot:       hex.EncodeToString(it.GetPiecesRoot()),
			StreamURL:        fileURL,
			FileName:         baseName,
			MimeType:         strings.TrimSpace(it.GetMimeType()),
			Codec:            localQuality.Codec,
			BitrateKbps:      localQuality.BitrateKbps,
			SampleRateHz:     localQuality.SampleRateHz,
			BitDepth:         localQuality.BitDepth,
			Channels:         localQuality.Channels,
			QualityProbed:    localQuality.Probed,
			SizeBytes:        uint64(info.Size()),
			Seeders:          1,
			Complete:         true,
			IsLocal:          true,
			SeedingActive:    it.GetSeedingActive(),
			UploadedBytes:    it.GetUploadedBytes(),
			SeedLinksCount:   it.GetSeedLinksCount(),
			Score:            1180,
		}
		if daemonInfo.Provenance.ProviderKind != "" || daemonInfo.Provenance.ProviderName != "" {
			applyProvenanceToCandidate(&cand, daemonInfo.Provenance)
		} else {
			applyUnknownPinProvenance(&cand, "daemon_library")
		}
		return cand, true
	}
	return StreamCandidate{}, false
}
