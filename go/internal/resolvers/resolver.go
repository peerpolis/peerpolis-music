package resolvers

import (
	"context"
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
	"time"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	defaultProviderTimeout = 25 * time.Second
	defaultInspectTimeout  = 15000 // ms
)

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

// StoreProviderLoader dynamically constructs active Tier 4 providers from library.AddonsStore.
type StoreProviderLoader struct {
	store      *library.AddonsStore
	httpClient *http.Client
	userAgent  string
	logger     *slog.Logger
}

// NewStoreProviderLoader creates an ExternalProviderLoader backed by store.
func NewStoreProviderLoader(store *library.AddonsStore, httpClient *http.Client, userAgent string) *StoreProviderLoader {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultProviderTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgentBase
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
			out = append(out, NewTorznabResolver(t, l.httpClient, l.userAgent).WithLogger(l.logger))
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
	matcher        *TrackMatcher

	mu                    sync.RWMutex
	logger                *slog.Logger
	downloadHTTPClient    *http.Client
	userAgent             string
	defaultQuality        string
	preferPeerPolisGroups bool
	externalFallbackMode  string
	providerLoader        ExternalProviderLoader
	externalResolvers     []ExternalResolver
	offlinePins           OfflinePinLookup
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
		userAgent:             defaultUserAgentBase,
		defaultQuality:        normalizeQuality(defaultQuality),
		preferPeerPolisGroups: true,
		externalFallbackMode:  FallbackAuto,
	}
	if bridge, ok := daemonClient.(ExternalTorrentBridge); ok {
		r.externalBridge = bridge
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

// Resolve finds and ranks playable streams across Tiers 1-4 according to preferences.
func (r *StreamResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) (ResolveResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.RLock()
	effectiveOffline, quality := r.effectiveNetworkPolicyLocked()
	preferPeerPolis := r.preferPeerPolisGroups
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
	if strings.TrimSpace(opts.ExternalFallbackMode) != "" {
		fallbackMode = normalizeFallbackMode(opts.ExternalFallbackMode)
	}
	maxCandidates := opts.MaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = 20
	}

	res := ResolveResult{
		Candidates:              make([]StreamCandidate, 0),
		OfflineMode:             effectiveOffline,
		EffectiveQualityProfile: quality,
	}

	var candidates []StreamCandidate
	if pinnedCand, ok := resolveOfflinePinnedCandidate(ctx, offlinePins, track); ok {
		candidates = append(candidates, pinnedCand)
	}

	daemonConnected := r.daemon != nil && r.daemon.IsConnected()
	res.DaemonConnected = daemonConnected
	res.ExternalSupportsLiveOpen = !effectiveOffline && daemonConnected && bridge != nil && bridge.SupportsExternalStreams()

	if effectiveOffline {
		// In offline mode, strictly resolve only local/pinned Tier 1 files and skip all remote/external queries.
		if daemonConnected {
			if ppCandidates, err := r.resolvePeerPolisTiers(ctx, track, opts, quality); err == nil {
				for _, c := range ppCandidates {
					if c.Tier == TierLocal && c.IsLocal {
						candidates = append(candidates, c)
					}
				}
			}
		}
		rankCandidates(candidates, preferPeerPolis)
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
		return res, nil
	}

	providers, loadErr := r.activeExternalResolvers(ctx)
	if loadErr != nil {
		res.ProviderErrors = append(res.ProviderErrors, ProviderError{
			ProviderID:   "store",
			ProviderKind: "registry",
			ProviderName: "Addons Registry",
			Error:        loadErr.Error(),
		})
	}
	res.ExternalAvailable = len(providers) > 0

	if daemonConnected {
		ppCandidates, err := r.resolvePeerPolisTiers(ctx, track, opts, quality)
		if err != nil {
			if len(candidates) == 0 {
				return res, err
			}
			res.Warning = err.Error()
		} else {
			candidates = append(candidates, ppCandidates...)
		}
	} else if len(candidates) == 0 {
		res.Warning = "peerpolisd is offline; start peerpolisd or check Settings to stream audio."
	}

	shouldQueryExternal := false
	if res.ExternalAvailable {
		if opts.IncludeExternal != nil {
			shouldQueryExternal = *opts.IncludeExternal
		} else if !daemonConnected {
			// When peerpolisd is offline and external wasn't explicitly forced, skip Tier 4 auto-query.
			shouldQueryExternal = false
		} else if !preferPeerPolis && fallbackMode == FallbackAuto {
			shouldQueryExternal = true
		} else if len(candidates) == 0 {
			if fallbackMode == FallbackAuto {
				shouldQueryExternal = true
			} else {
				res.ExternalFallbackNeeded = true
			}
		}
	}

	peerPolisCount := len(candidates)
	externalCount := 0
	if shouldQueryExternal {
		res.ExternalQueried = true
		extCandidates, provErrors := r.queryExternalProviders(ctx, providers, track, opts, quality)
		res.ProviderErrors = append(res.ProviderErrors, provErrors...)
		externalCount = len(extCandidates)
		candidates = append(candidates, extCandidates...)
	}

	rankCandidates(candidates, preferPeerPolis)
	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}

	res.Candidates = candidates
	if len(candidates) > 0 {
		best := candidates[0]
		res.Best = &best
	} else if len(res.ProviderErrors) > 0 && res.Warning == "" {
		res.Warning = fmt.Sprintf("No PeerPolis sources found; external addon error (%s): %s",
			res.ProviderErrors[0].ProviderName, res.ProviderErrors[0].Error)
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
	return res, nil
}

// OpenCandidate opens a resolved candidate for playback.
// For Tiers 1-3 it validates and returns the direct loopback stream_url.
// For Tier 4 it runs InspectExternalTorrent (when file_index is unknown) -> TrackMatcher -> OpenExternalPublicStream
// strictly over peerpolisd's publicClient (NoUpload=false, reciprocal seeding).
func (r *StreamResolver) OpenCandidate(ctx context.Context, candidate StreamCandidate, track metadata.TrackMeta, qualityOverride string) (OpenCandidateResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	if candidate.Tier > 0 && candidate.Tier < TierExternal {
		if strings.TrimSpace(candidate.StreamURL) == "" {
			return OpenCandidateResult{}, errors.New("peerpolis candidate missing stream_url")
		}
		r.mu.RLock()
		effectiveOffline, _ := r.effectiveNetworkPolicyLocked()
		r.mu.RUnlock()
		if effectiveOffline && candidate.Tier != TierLocal {
			return OpenCandidateResult{}, errors.New("offline mode active: remote stream playback is disabled")
		}
		return OpenCandidateResult{Candidate: candidate}, nil
	}

	// Tier 4 external public torrent streaming via peerpolisd.
	r.mu.RLock()
	bridge := r.externalBridge
	dlClient := r.downloadHTTPClient
	ua := r.userAgent
	effectiveOffline, quality := r.effectiveNetworkPolicyLocked()
	r.mu.RUnlock()
	if effectiveOffline {
		return OpenCandidateResult{}, errors.New("offline mode active: external stream playback is disabled")
	}
	if strings.TrimSpace(qualityOverride) != "" {
		quality = normalizeQuality(qualityOverride)
	}

	if bridge == nil || !bridge.SupportsExternalStreams() {
		return OpenCandidateResult{}, errors.New("peerpolisd does not yet expose external public stream RPCs")
	}
	if r.daemon != nil && !r.daemon.IsConnected() {
		return OpenCandidateResult{}, daemon.ErrNotConnected
	}

	infoHash := normalizeInfoHash(candidate.InfoHash)
	if infoHash == "" && candidate.MagnetURI != "" {
		infoHash = extractInfoHashFromMagnet(candidate.MagnetURI)
	}
	magnet := strings.TrimSpace(candidate.MagnetURI)
	if magnet == "" && infoHash == "" && strings.TrimSpace(candidate.DownloadURL) != "" {
		resolved, err := resolveDownloadURL(ctx, dlClient, ua, candidate.DownloadURL, firstNonEmpty(candidate.ReleaseTitle, track.Title))
		if err != nil {
			r.log().Warn("lazy download_url resolution failed",
				"provider", candidate.ProviderName,
				"url", redactURLForLog(candidate.DownloadURL),
				"error", err,
			)
			return OpenCandidateResult{}, fmt.Errorf("resolve download URL: %w", err)
		}
		magnet = resolved.MagnetURI
		infoHash = resolved.InfoHash
		if resolved.InfoHashV2Hex != "" {
			candidate.InfoHashV2Hex = resolved.InfoHashV2Hex
		}
		candidate.Trackers = dedupNonEmptyStrings(append(candidate.Trackers, resolved.Trackers...))
		candidate.MagnetURI = magnet
		candidate.InfoHash = infoHash
		r.log().Info("resolved lazy download_url for candidate",
			"provider", candidate.ProviderName,
			"method", resolved.Method,
			"info_hash", infoHash,
			"trackers", len(candidate.Trackers),
		)
	}
	if magnet == "" && infoHash != "" {
		magnet = buildMagnetURI(infoHash, firstNonEmpty(candidate.ReleaseTitle, track.Title), candidate.Trackers)
	}
	if magnet == "" && infoHash == "" {
		return OpenCandidateResult{}, errors.New("external stream candidate requires magnet_uri, info_hash, or download_url")
	}

	var (
		selectedIndex   int32 = -1
		torrentName     string
		matchedFilePath string
		matchedScore    float64
	)

	if candidate.FileIndex != nil && *candidate.FileIndex >= 0 {
		selectedIndex = *candidate.FileIndex
		matchedFilePath = candidate.FileName
	} else {
		inspectResp, err := bridge.InspectExternalTorrent(ctx, &pbv1.InspectExternalTorrentRequest{
			MagnetUri: magnet,
			InfoHash:  infoHash,
			Trackers:  candidate.Trackers,
			TimeoutMs: defaultInspectTimeout,
		})
		if err != nil {
			r.log().Warn("inspect external torrent failed",
				"provider", candidate.ProviderName,
				"info_hash", infoHash,
				"error", err,
			)
			return OpenCandidateResult{}, fmt.Errorf("inspect external torrent: %w", err)
		}
		torrentName = inspectResp.GetTorrentName()
		if ih := normalizeInfoHash(inspectResp.GetInfoHash()); ih != "" {
			infoHash = ih
		}

		matchRes, err := r.matcher.Match(inspectResp.GetFiles(), track, quality)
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
			return OpenCandidateResult{}, fmt.Errorf("match track in torrent %q: %w", torrentName, err)
		}
		selectedIndex = matchRes.FileIndex
		matchedFilePath = matchRes.Path
		matchedScore = matchRes.Score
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

	openResp, err := bridge.OpenExternalPublicStream(ctx, &pbv1.OpenExternalPublicStreamRequest{
		MagnetUri: magnet,
		InfoHash:  infoHash,
		Trackers:  candidate.Trackers,
		FileIndex: selectedIndex,
	})
	if err != nil {
		return OpenCandidateResult{}, fmt.Errorf("open external public stream: %w", err)
	}
	if openResp == nil || strings.TrimSpace(openResp.GetStreamUrl()) == "" {
		return OpenCandidateResult{}, errors.New("peerpolisd returned empty stream_url for external torrent")
	}

	idxCopy := openResp.GetFileIndex()
	updated := candidate
	updated.Tier = TierExternal
	updated.AvailabilityTier = metadata.AvailabilityExternal
	updated.Visibility = "PUBLIC_OPEN"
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

	r.log().Info("external public stream opened",
		"provider", updated.ProviderName,
		"info_hash", updated.InfoHash,
		"file_index", idxCopy,
		"file_path", matchedFilePath,
		"seeders", updated.Seeders,
		"peers", updated.ActivePeers,
	)

	return OpenCandidateResult{
		Candidate:       updated,
		TorrentName:     torrentName,
		MatchedFilePath: matchedFilePath,
		MatchedScore:    matchedScore,
	}, nil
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
			for j := range cands {
				cands[j].Score = scoreExternalCandidate(track, cands[j], quality)
			}
			sort.SliceStable(cands, func(a, b int) bool {
				if cands[a].Score != cands[b].Score {
					return cands[a].Score > cands[b].Score
				}
				return cands[a].Seeders > cands[b].Seeders
			})
			res := ProviderTestResult{
				ProviderID:   p.ID(),
				ProviderKind: p.Kind(),
				ProviderName: p.Name(),
				DurationMS:   time.Since(start).Milliseconds(),
				Candidates:   cands,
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

func (r *StreamResolver) queryExternalProviders(
	ctx context.Context,
	providers []ExternalResolver,
	track metadata.TrackMeta,
	opts ResolveOptions,
	quality string,
) ([]StreamCandidate, []ProviderError) {
	timeout := opts.ProviderTimeout
	if timeout <= 0 {
		timeout = defaultProviderTimeout
	}

	type providerBatch struct {
		candidates []StreamCandidate
		err        *ProviderError
	}
	batches := make([]providerBatch, len(providers))

	var wg sync.WaitGroup
	for i, prov := range providers {
		wg.Add(1)
		go func(idx int, p ExternalResolver) {
			defer wg.Done()
			provCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			cands, err := safeInvokeExternalResolver(provCtx, p, track, ResolveOptions{
				QualityProfile:  quality,
				ProviderTimeout: timeout,
			})
			if err != nil {
				batches[idx].err = &ProviderError{
					ProviderID:   p.ID(),
					ProviderKind: p.Kind(),
					ProviderName: p.Name(),
					Error:        err.Error(),
				}
				return
			}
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
				cands[j].InfoHash = normalizeInfoHash(cands[j].InfoHash)
				if cands[j].InfoHash == "" && cands[j].MagnetURI != "" {
					cands[j].InfoHash = extractInfoHashFromMagnet(cands[j].MagnetURI)
				}
				if cands[j].CandidateID == "" {
					cands[j].CandidateID = buildExternalCandidateID(cands[j])
				}
				cands[j].Score = scoreExternalCandidate(track, cands[j], quality)
			}
			batches[idx].candidates = cands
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

	return deduplicateExternalCandidates(rawAll), errs
}

func safeInvokeExternalResolver(ctx context.Context, p ExternalResolver, track metadata.TrackMeta, opts ResolveOptions) (cands []StreamCandidate, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("provider %s panicked: %v", p.Name(), rec)
		}
	}()
	return p.Resolve(ctx, track, opts)
}

func deduplicateExternalCandidates(in []StreamCandidate) []StreamCandidate {
	if len(in) <= 1 {
		return in
	}
	byKey := make(map[string]int, len(in))
	out := make([]StreamCandidate, 0, len(in))

	for _, c := range in {
		dedupHash := normalizeInfoHash(c.InfoHash)
		if dedupHash == "" {
			dedupHash = strings.TrimSpace(c.MagnetURI)
		}
		if dedupHash == "" {
			dedupHash = strings.TrimSpace(c.DownloadURL)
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
			if c.Codec == "" {
				c.Codec = existing.Codec
			}
			if c.BitrateKbps == 0 {
				c.BitrateKbps = existing.BitrateKbps
			}
			if c.SizeBytes == 0 {
				c.SizeBytes = existing.SizeBytes
			}
			c.Trackers = mergedTrackers
			out[existingPos] = c
		} else {
			if existing.Codec == "" {
				existing.Codec = c.Codec
			}
			if existing.BitrateKbps == 0 {
				existing.BitrateKbps = c.BitrateKbps
			}
			if existing.SizeBytes == 0 {
				existing.SizeBytes = c.SizeBytes
			}
			existing.Trackers = mergedTrackers
			out[existingPos] = existing
		}
	}
	return out
}

func scoreExternalCandidate(track metadata.TrackMeta, c StreamCandidate, profile string) float64 {
	score := 55.0

	// Bonus when release title mentions the track, album, discography/collection, or artist.
	normRelease := normalizeText(c.ReleaseTitle + " " + c.FileName)
	if normRelease != "" {
		if normTitle := normalizeText(track.Title); normTitle != "" && strings.Contains(normRelease, normTitle) {
			score += 20
		} else if normAlbum := normalizeText(track.AlbumTitle); normAlbum != "" && strings.Contains(normRelease, normAlbum) {
			score += 15
		} else if isDiscographyReleaseTitle(normRelease) {
			score += 6
		}
		if normArtist := normalizeText(track.ArtistName); normArtist != "" && strings.Contains(normRelease, normArtist) {
			score += 10
		}
	}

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

func rankCandidates(candidates []StreamCandidate, preferPeerPolis bool) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if preferPeerPolis {
			if a.Tier != b.Tier {
				return a.Tier < b.Tier
			}
		} else {
			// Local / Donated Pool (Tier 1) always ranks ahead of network swarms for instant zero-network start.
			aLocal := a.Tier == TierLocal
			bLocal := b.Tier == TierLocal
			if aLocal != bLocal {
				return aLocal
			}
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Seeders != b.Seeders {
			return a.Seeders > b.Seeders
		}
		if a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		if a.ProviderPriority != b.ProviderPriority && a.ProviderPriority > 0 && b.ProviderPriority > 0 {
			return a.ProviderPriority < b.ProviderPriority
		}
		return a.SizeBytes > b.SizeBytes
	})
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
		codec, bitrateKbps := inferCodecAndBitrate(hit)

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
	if err != nil || !found || pin == nil || strings.TrimSpace(pin.LocalPath) == "" {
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
	codec, bitrate := inferCodecAndBitrateFromText(baseName)
	return StreamCandidate{
		CandidateID:      "offline:" + pin.PinID,
		Tier:             TierLocal,
		AvailabilityTier: metadata.AvailabilityLocal,
		SourceLabel:      "Offline Pinned",
		ProviderID:       pin.PinID,
		ProviderKind:     "offline_pin",
		ProviderName:     "Offline Library",
		GroupID:          pin.GroupID,
		Visibility:       "ISOLATED",
		PiecesRoot:       pin.PiecesRoot,
		StreamURL:        fileURL,
		FileName:         baseName,
		Codec:            codec,
		BitrateKbps:      bitrate,
		SizeBytes:        uint64(info.Size()),
		Seeders:          1,
		Complete:         true,
		IsLocal:          true,
		Score:            1200,
	}, true
}
