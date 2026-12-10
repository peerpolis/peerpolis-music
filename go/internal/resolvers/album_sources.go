package resolvers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	albumSourceMaxTracks        = 100
	albumSourceMaxProviderCalls = 8
	albumSourceMaxInspect       = 8
	albumSourceMaxSources       = 20
	albumSourceInspectTimeout   = 20 * time.Second
	albumSourceTotalTimeout     = 45 * time.Second
	albumSourceMaxFiles         = 15000
)

// AlbumSourcesOptions describes one album source scan.
type AlbumSourcesOptions struct {
	Tracks            []metadata.TrackMeta
	AlbumMBID         string
	AlbumKey          string
	AlbumTitle        string
	ArtistName        string
	IncludeExternal   bool
	Quality           string
	SourceOrder       []string
	MinTorrentSeeders int
	ForceYouTube      bool
	// UI Milestone 35: interactive budgets and additive progress. Zero values
	// keep the historical background defaults (45 s total, 20 s per phase).
	TotalTimeout    time.Duration
	ProviderTimeout time.Duration
	InspectTimeout  time.Duration
	// UI Milestone 60: phase budgets and late-provider filtering. Zero values
	// keep the historical behaviour (all providers inside TotalTimeout).
	ProviderPhaseTimeout time.Duration
	LocalTimeout         time.Duration
	InspectConcurrency   int
	YouTubeReserve       time.Duration
	// OnlyProviderIDs restricts an album pass to the given provider ids (the
	// late pass after a truncated search). Empty means "all providers".
	OnlyProviderIDs []string
	// SkipLocal omits the Tier 1-3 local/group pass (late pass only).
	SkipLocal bool
	Progress  func(AlbumSourcesProgress)
}

// AlbumSourcesProgress is one incremental album-source update. Sources are
// upserts keyed by SourceKey; the client appends new keys and updates existing
// rows in place. InspectState drives the provisional coverage copy.
type AlbumSourcesProgress struct {
	Phase            string
	Sources          []AlbumSource
	Provider         *ProviderProgress
	ProvidersDone    int
	ProvidersTotal   int
	ProvidersFailed  int
	InspectDone      int
	InspectTotal     int
	ExternalQueried  bool
	Complete         bool
	ProvidersPending []string
	ElapsedMS        int64
}

// UnmatchedTrack explains why a release does not cover an album track.
type UnmatchedTrack struct {
	TrackKey string `json:"track_key"`
	Title    string `json:"title"`
	Reason   string `json:"reason"`
}

// AlbumSource is one coherent release discovered for an album.
type AlbumSource struct {
	SourceID          string                      `json:"source_id"`
	SourceKey         string                      `json:"source_key,omitempty"`
	InspectState      string                      `json:"inspect_state,omitempty"`
	ReleaseTitle      string                      `json:"release_title"`
	Tier              int                         `json:"tier"`
	AvailabilityTier  string                      `json:"availability_tier"`
	Visibility        string                      `json:"visibility"`
	GroupID           string                      `json:"group_id,omitempty"`
	GroupName         string                      `json:"group_name,omitempty"`
	ProviderID        string                      `json:"provider_id,omitempty"`
	ProviderKind      string                      `json:"provider_kind,omitempty"`
	ProviderName      string                      `json:"provider_name,omitempty"`
	InfoHash          string                      `json:"info_hash,omitempty"`
	InfoHashV2        string                      `json:"info_hash_v2,omitempty"`
	ArchiveIdentifier string                      `json:"archive_identifier,omitempty"`
	YouTubeAlbumID    string                      `json:"youtube_album_id,omitempty"`
	YouTubeVideoID    string                      `json:"youtube_video_id,omitempty"`
	YouTubeTrackCount int                         `json:"youtube_track_count,omitempty"`
	IsDiscography     bool                        `json:"is_discography,omitempty"`
	AudioFileCount    int                         `json:"audio_file_count,omitempty"`
	MatchedFolder     string                      `json:"matched_folder,omitempty"`
	Delivery          string                      `json:"delivery,omitempty"`
	Codec             string                      `json:"codec,omitempty"`
	Quality           string                      `json:"quality,omitempty"`
	BitrateKbps       int                         `json:"bitrate_kbps,omitempty"`
	SampleRateHz      int                         `json:"sample_rate_hz,omitempty"`
	BitDepth          int                         `json:"bit_depth,omitempty"`
	Channels          int                         `json:"channels,omitempty"`
	QualityProbed     bool                        `json:"quality_probed,omitempty"`
	SizeBytes         uint64                      `json:"size_bytes,omitempty"`
	Seeders           int                         `json:"seeders"`
	MatchedTracks     int                         `json:"matched_tracks"`
	TotalTracks       int                         `json:"total_tracks"`
	Percent           int                         `json:"coverage_percent"`
	CoverageComplete  bool                        `json:"coverage_complete"`
	UnmatchedCount    int                         `json:"unmatched_count"`
	Unmatched         []UnmatchedTrack            `json:"unmatched_tracks,omitempty"`
	DebridStatus      string                      `json:"debrid_status,omitempty"`
	DebridProviderID  string                      `json:"debrid_provider_id,omitempty"`
	DebridProvider    string                      `json:"debrid_provider_name,omitempty"`
	Downloadable      bool                        `json:"downloadable"`
	RequiresDebrid    bool                        `json:"requires_debrid_cache"`
	DisabledReason    string                      `json:"download_disabled_reason,omitempty"`
	TrackCandidates   map[string]StreamCandidate  `json:"-"`
	DiscographyFiles  []*pbv1.ExternalTorrentFile `json:"-"`
}

// AlbumSourcesResult is the complete scan output before session wrapping.
type AlbumSourcesResult struct {
	Sources               []AlbumSource
	Warnings              []string
	ProviderErrors        []ProviderError
	TierMix               map[string]int
	ProviderQueries       int
	InspectCalls          int
	ExternalQueried       bool
	ExternalProviderCount int
	DebridProviderCount   int
	SourceOrderApplied    []string
	OrderingSummary       string
	Complete              bool
	// UI Milestone 60: a truncated pass did not finish every provider and
	// inspection inside the budget. Partial rows are still valid.
	Truncated              bool
	ProvidersAnswered      []string
	ProvidersPending       []string
	InspectDone            int
	InspectTotal           int
	TimingsMS              map[string]int64
	YouTubeQueried         bool
	YouTubeCapabilityState string
	YouTubeCapabilityHint  string
}

type inspectCacheEntry struct {
	resp     *pbv1.InspectExternalTorrentResponse
	magnet   string
	trackers []string
	at       time.Time
}

// AlbumSourceResolver groups per-track candidates into coherent releases.
type AlbumSourceResolver struct {
	resolver *StreamResolver
	logger   *slog.Logger
	now      func() time.Time

	mu      sync.Mutex
	inspect map[string]inspectCacheEntry

	// UI Milestone 60.1: persisted inspection cache and its counters.
	inspectCache            *InspectCache
	inspectCold             atomic.Uint64
	inspectMemoryHits       atomic.Uint64
	inspectPersistentHits   atomic.Uint64
	inspectOverBudget       atomic.Uint64
	inspectSkippedForBudget atomic.Uint64
}

func NewAlbumSourceResolver(r *StreamResolver) *AlbumSourceResolver {
	return &AlbumSourceResolver{
		resolver: r,
		logger:   slog.Default(),
		now:      func() time.Time { return time.Now().UTC() },
		inspect:  make(map[string]inspectCacheEntry),
	}
}

func (a *AlbumSourceResolver) WithClock(fn func() time.Time) *AlbumSourceResolver {
	if a != nil && fn != nil {
		a.now = fn
	}
	return a
}

// WithInspectCache attaches the persisted inspection cache (UI M60.1).
func (a *AlbumSourceResolver) WithInspectCache(cache *InspectCache) *AlbumSourceResolver {
	if a != nil {
		a.inspectCache = cache
	}
	return a
}

// InspectCacheStats projects the persisted-cache population and the
// inspection counters for the client telemetry surface.
func (a *AlbumSourceResolver) InspectCacheStats() InspectCacheStats {
	if a == nil {
		return InspectCacheStats{}
	}
	stats := InspectCacheStats{}
	if a.inspectCache != nil {
		stats = a.inspectCache.Stats()
	}
	stats.Enabled = a.inspectCache != nil && a.inspectCache.Enabled()
	stats.ColdInspections = a.inspectCold.Load()
	stats.PersistentHits = a.inspectPersistentHits.Load()
	stats.CacheHits = a.inspectMemoryHits.Load() + a.inspectPersistentHits.Load()
	stats.OverBudget = a.inspectOverBudget.Load()
	stats.SkippedForBudget = a.inspectSkippedForBudget.Load()
	return stats
}

type albumTaggedCandidate struct {
	track metadata.TrackMeta
	cand  StreamCandidate
}

// buildAlbumGroups merges tagged candidates into coherent releases. Group and
// external planes are never merged, and the key becomes the stable SourceKey.
func buildAlbumGroups(taggedCands []albumTaggedCandidate) map[string]*albumGroup {
	groups := map[string]*albumGroup{}
	for _, tc := range taggedCands {
		key := albumReleaseKey(tc.cand)
		g := groups[key]
		if g == nil {
			g = &albumGroup{key: key, plane: albumPlane(tc.cand), cands: make([]StreamCandidate, 0, 4), covers: map[string]bool{}}
			groups[key] = g
		}
		g.add(tc.cand)
		trKey := albumTrackKey(tc.track)
		g.covers[trKey] = true
		if g.trackCands == nil {
			g.trackCands = map[string]StreamCandidate{}
		}
		if g.trackCands[trKey].CandidateID == "" {
			g.trackCands[trKey] = tc.cand
		}
	}
	return groups
}

// Resolve performs the album-level pass. It never opens a stream; it only
// resolves candidates, inspects external torrents and matches file lists.
func (a *AlbumSourceResolver) Resolve(ctx context.Context, opts AlbumSourcesOptions) (AlbumSourcesResult, error) {
	out := AlbumSourcesResult{TierMix: map[string]int{}}
	if a == nil || a.resolver == nil {
		return out, fmt.Errorf("album source resolver is not initialized")
	}
	ctx = WithManagedTrackersDisabled(ctx)
	totalTimeout := opts.TotalTimeout
	if totalTimeout <= 0 {
		totalTimeout = albumSourceTotalTimeout
	}
	providerTimeout := opts.ProviderTimeout
	if providerTimeout <= 0 {
		providerTimeout = 20 * time.Second
	}
	inspectTimeout := opts.InspectTimeout
	if inspectTimeout <= 0 {
		inspectTimeout = albumSourceInspectTimeout
	}
	startedAt := time.Now()
	progress := opts.Progress
	emit := func(event AlbumSourcesProgress) {
		if progress == nil {
			return
		}
		event.ElapsedMS = time.Since(startedAt).Milliseconds()
		progress(event)
	}
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	tracks := dedupeAlbumTracks(opts.Tracks, opts.AlbumTitle, opts.ArtistName)
	if len(tracks) == 0 {
		return out, fmt.Errorf("album has no tracks")
	}
	quality := strings.TrimSpace(opts.Quality)
	if quality == "" {
		_, quality = a.resolver.effectiveNetworkPolicyLocked()
	}

	var taggedCands []albumTaggedCandidate

	// Tier 1-3: daemon-local, group and pool candidates. Concurrency 2.
	incExt := false
	var mu sync.Mutex
	if !opts.SkipLocal {
		localTimeout := opts.LocalTimeout
		if localTimeout <= 0 {
			localTimeout = min(5*time.Second, totalTimeout/8)
		}
		localCtx, localCancel := context.WithTimeout(ctx, localTimeout)
		sem := make(chan struct{}, 2)
		var wg sync.WaitGroup
		for _, tr := range tracks {
			tr := tr
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-localCtx.Done():
					return
				}
				defer func() { <-sem }()
				pp, err := a.resolver.resolvePeerPolisTiers(localCtx, tr, ResolveOptions{
					IncludeExternal: &incExt, MaxCandidates: 8,
				}, quality)
				if err != nil {
					return
				}
				mu.Lock()
				for _, c := range pp {
					if c.Tier >= TierExternal {
						continue
					}
					taggedCands = append(taggedCands, albumTaggedCandidate{track: tr, cand: c})
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		localCancel()
	}
	localElapsedMS := time.Since(startedAt).Milliseconds()

	// External provider inventory is always reported so the UI can explain an
	// empty result even when external search was not requested (Ask mode) or
	// the request opted out. Loading the provider registry is local config I/O;
	// it issues no network calls.
	providers, providerListErr := a.resolver.activeExternalResolvers(ctx)
	out.ExternalProviderCount = len(providers)
	if providerListErr != nil {
		out.ProviderErrors = append(out.ProviderErrors, ProviderError{ProviderID: "store", ProviderKind: "registry", ProviderName: "Addons", Error: "Provider registry unavailable."})
	}

	// UI Milestone 35: group the local/group plane and emit it before any
	// external work. Every row carries a stable SourceKey.
	groups := buildAlbumGroups(taggedCands)
	lastEmitted := map[string]string{}
	sourceSignature := func(src AlbumSource) string {
		return fmt.Sprintf("%d|%d|%d|%t|%s", src.MatchedTracks, src.Percent, src.Seeders, src.Downloadable, src.InspectState)
	}
	changedExternalRows := func() []AlbumSource {
		rows := make([]AlbumSource, 0)
		for _, g := range groups {
			if g.plane != "external" {
				continue
			}
			src := g.toSource(tracks)
			sig := sourceSignature(src)
			if lastEmitted[src.SourceKey] == sig {
				continue
			}
			lastEmitted[src.SourceKey] = sig
			rows = append(rows, src)
		}
		return rows
	}
	localRows := make([]AlbumSource, 0)
	for _, g := range groups {
		if g.plane == "external" {
			continue
		}
		src := g.toSource(tracks)
		lastEmitted[src.SourceKey] = sourceSignature(src)
		localRows = append(localRows, src)
	}
	emit(AlbumSourcesProgress{
		Phase:          "local",
		Sources:        localRows,
		ProvidersTotal: len(providers),
	})

	// Tier 4: representative tracks only, bounded calls. Providers run in
	// parallel so one slow endpoint can never starve the others; the whole
	// phase is additionally bounded by ProviderPhaseTimeout.
	availableProviders := make([]ExternalResolver, 0, len(providers))
	for _, p := range providers {
		if a.resolver.providerAvailable(p) {
			availableProviders = append(availableProviders, p)
		}
	}
	onlyIDs := map[string]bool{}
	for _, id := range opts.OnlyProviderIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			onlyIDs[trimmed] = true
		}
	}
	if len(onlyIDs) > 0 {
		filtered := make([]ExternalResolver, 0, len(availableProviders))
		for _, p := range availableProviders {
			if onlyIDs[p.ID()] {
				filtered = append(filtered, p)
			}
		}
		availableProviders = filtered
	}
	policy := a.resolver.RankingPolicy(ResolveOptions{
		QualityProfile: quality,
		SourceOrder:    opts.SourceOrder,
	})
	minSeeders := NormalizeMinTorrentSeeders(opts.MinTorrentSeeders)
	if minSeeders <= 0 {
		a.resolver.mu.RLock()
		minSeeders = NormalizeMinTorrentSeeders(a.resolver.minTorrentSeeders)
		a.resolver.mu.RUnlock()
	}
	earlyProviders, ytProvider, lateProviders := PartitionProvidersAroundYouTube(availableProviders, policy.SourceOrder)
	ytQueryAllowed := (opts.IncludeExternal || opts.ForceYouTube) && a.resolver.youtubeBridge != nil && a.resolver.youtubeBridge.SupportsYouTube()
	if ytProvider != nil && len(onlyIDs) > 0 && !onlyIDs[ytProvider.ID()] {
		ytProvider = nil
	}
	ytSupported := ytProvider != nil && ytQueryAllowed

	providerPhase := opts.ProviderPhaseTimeout
	if providerPhase <= 0 {
		providerPhase = totalTimeout
	}
	youtubeReserve := opts.YouTubeReserve
	if youtubeReserve <= 0 {
		youtubeReserve = min(10*time.Second, totalTimeout/4)
	}
	inspectWorkers := opts.InspectConcurrency
	if inspectWorkers <= 0 {
		inspectWorkers = 1
	}
	if inspectWorkers > 4 {
		inspectWorkers = 4
	}

	providerSettled := map[string]bool{}
	providerPending := map[string]bool{}
	providersDone := 0
	providersFailed := 0
	var (
		providerMu sync.Mutex
		callsUsed  int32
	)

	remaining := func(c context.Context) time.Duration {
		if deadline, ok := c.Deadline(); ok {
			if d := time.Until(deadline); d > 0 {
				return d
			}
			return 0
		}
		return totalTimeout
	}
	reserveCalls := func(want int) int {
		if want <= 0 {
			return 0
		}
		for {
			cur := atomic.LoadInt32(&callsUsed)
			if int(cur) >= albumSourceMaxProviderCalls {
				return 0
			}
			n := want
			if int(cur)+n > albumSourceMaxProviderCalls {
				n = albumSourceMaxProviderCalls - int(cur)
			}
			if atomic.CompareAndSwapInt32(&callsUsed, cur, cur+int32(n)) {
				return n
			}
		}
	}

	runBatch := func(phaseCtx context.Context, batch []ExternalResolver) {
		if len(batch) == 0 {
			return
		}
		reps := representativeTracks(tracks)
		var wg sync.WaitGroup
		for _, p := range batch {
			if p == nil || p.Kind() == ProviderKindYouTubeMusic {
				continue
			}
			want := 1
			if p.Kind() == ProviderKindHTTPAddon || p.Kind() == ProviderKindSubprocessPlugin || p.Kind() == ProviderKindArchive {
				want = len(reps)
			}
			n := reserveCalls(want)
			if n <= 0 {
				providerMu.Lock()
				providerPending[p.ID()] = true
				providerMu.Unlock()
				continue
			}
			wg.Add(1)
			go func(p ExternalResolver, n int) {
				defer wg.Done()
				providerStart := time.Now()
				providerOK := false
				providerTimedOut := false
				for i := 0; i < n; i++ {
					if phaseCtx.Err() != nil {
						break
					}
					callTimeout := providerTimeout
					if rem := remaining(phaseCtx); rem > 0 && rem < callTimeout {
						callTimeout = rem
					}
					if callTimeout <= 0 {
						break
					}
					callCtx, callCancel := context.WithTimeout(phaseCtx, callTimeout)
					cands, err := safeInvokeExternalResolver(callCtx, p, reps[i], ResolveOptions{QualityProfile: quality, ProviderTimeout: callTimeout})
					calledOut := errors.Is(callCtx.Err(), context.DeadlineExceeded)
					callCancel()
					providerMu.Lock()
					out.ProviderQueries++
					providerMu.Unlock()
					if err != nil {
						providerMu.Lock()
						out.ProviderErrors = append(out.ProviderErrors, ProviderError{ProviderID: p.ID(), ProviderKind: p.Kind(), ProviderName: p.Name(), Error: "Provider request failed."})
						providerMu.Unlock()
						providerTimedOut = providerTimedOut || calledOut
						continue
					}
					providerOK = true
					providerMu.Lock()
					for _, c := range cands {
						if c.Tier == 0 {
							c.Tier = TierExternal
						}
						taggedCands = append(taggedCands, albumTaggedCandidate{track: reps[i], cand: c})
					}
					providerMu.Unlock()
				}
				providerMu.Lock()
				groups = buildAlbumGroups(taggedCands)
				rows := changedExternalRows()
				state, code := "ok", ""
				if !providerOK {
					state, code = "error", "failed"
					if providerTimedOut {
						state, code = "timeout", "timeout"
					}
					providersFailed++
					// A provider that timed out on its own call has not
					// answered; it is a candidate for the late pass even when
					// the enclosing phase still has time left.
					if providerTimedOut || phaseCtx.Err() != nil {
						providerPending[p.ID()] = true
					}
				}
				providersDone++
				providerSettled[p.ID()] = true
				done, failed := providersDone, providersFailed
				providerMu.Unlock()
				emit(AlbumSourcesProgress{
					Phase:           "provider",
					Sources:         rows,
					ExternalQueried: true,
					ProvidersDone:   done,
					ProvidersTotal:  len(availableProviders),
					ProvidersFailed: failed,
					Provider: &ProviderProgress{
						ID: p.ID(), Kind: p.Kind(), Name: p.Name(), Priority: p.Priority(),
						State: state, ErrorCode: code,
						ElapsedMS: time.Since(providerStart).Milliseconds(),
					},
				})
			}(p, n)
		}
		wg.Wait()
	}

	if opts.IncludeExternal && (len(earlyProviders) > 0 || ytSupported || len(lateProviders) > 0) {
		out.ExternalQueried = true
		if len(earlyProviders) > 0 {
			phaseCtx, phaseCancel := context.WithTimeout(ctx, providerPhase)
			runBatch(phaseCtx, earlyProviders)
			phaseCancel()
		}
	} else if opts.ForceYouTube && ytSupported {
		out.ExternalQueried = true
	}
	providersElapsedMS := time.Since(startedAt).Milliseconds()

	// Inspect the top external groups once each. A worker pool bounds the phase
	// and the YouTube reserve keeps Stage B from being starved by inspections.
	providerMu.Lock()
	groups = buildAlbumGroups(taggedCands)
	providerMu.Unlock()
	ordered := make([]*albumGroup, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].bestSeeders() > ordered[j].bestSeeders() })
	inspectCandidates := make([]*albumGroup, 0, len(ordered))
	for _, g := range ordered {
		if g.plane != "external" || g.primary.InfoHash == "" && g.primary.MagnetURI == "" {
			continue
		}
		if len(inspectCandidates) >= albumSourceMaxInspect {
			break
		}
		inspectCandidates = append(inspectCandidates, g)
	}
	inspectTotal := len(inspectCandidates)
	inspectBudget := remaining(ctx)
	if ytSupported {
		inspectBudget = max(0, inspectBudget-youtubeReserve)
	}
	inspectCtx, inspectCancel := context.WithTimeout(ctx, inspectBudget)
	inspectDone := 0
	var inspectIndex int32
	var inspectMu sync.Mutex
	var inspectWG sync.WaitGroup
	for w := 0; w < inspectWorkers; w++ {
		inspectWG.Add(1)
		go func() {
			defer inspectWG.Done()
			for {
				i := int(atomic.AddInt32(&inspectIndex, 1)) - 1
				if i >= len(inspectCandidates) {
					return
				}
				if inspectCtx.Err() != nil {
					return
				}
				g := inspectCandidates[i]
				perInspect := inspectTimeout
				if rem := remaining(inspectCtx); rem > 0 && rem < perInspect {
					perInspect = rem
				}
				if perInspect <= 0 {
					return
				}
				ent, err := a.inspectGroup(inspectCtx, g, perInspect)
				inspectMu.Lock()
				out.InspectCalls++
				if err != nil || ent == nil {
					g.inspectFailed = true
					out.Warnings = append(out.Warnings, "A release could not be inspected; coverage may be incomplete.")
				} else {
					outcome := MatchAlbumTracks(ent.resp.GetFiles(), opts.ArtistName, opts.AlbumTitle, g.primary.ReleaseTitle, tracks, quality)
					g.isDiscography = outcome.IsDiscography
					g.audioFileCount = outcome.AudioFileCount
					if int(ent.resp.GetAudioFileCount()) > g.audioFileCount {
						g.audioFileCount = int(ent.resp.GetAudioFileCount())
					}
					g.matchedFolder = outcome.MatchedFolder
					if g.isDiscography {
						g.discographyFiles = filterAudioProtoFiles(ent.resp.GetFiles())
					}
					for ti, match := range outcome.Matches {
						tr := tracks[ti]
						c := g.primary
						idx := match.FileIndex
						c.FileIndex = &idx
						if match.Path != "" {
							c.FileName = baseName(match.Path)
						}
						if match.SizeBytes > 0 {
							c.SizeBytes = match.SizeBytes
						}
						if match.Codec != "" {
							c.Codec = match.Codec
						}
						if g.isDiscography && len(outcome.AllowedFileIndices) > 0 {
							c.AllowedFileIndices = append([]int32(nil), outcome.AllowedFileIndices...)
						}
						g.trackCands[albumTrackKey(tr)] = c
						g.covers[albumTrackKey(tr)] = true
					}
					g.inspected = true
				}
				inspectDone++
				src := g.toSource(tracks)
				lastEmitted[src.SourceKey] = sourceSignature(src)
				done := inspectDone
				providerDone := providersDone
				providerFailed := providersFailed
				inspectMu.Unlock()
				emit(AlbumSourcesProgress{
					Phase:           "inspect",
					Sources:         []AlbumSource{src},
					InspectDone:     done,
					InspectTotal:    inspectTotal,
					ProvidersDone:   providerDone,
					ProvidersTotal:  len(availableProviders),
					ProvidersFailed: providerFailed,
					ExternalQueried: out.ExternalQueried,
				})
			}
		}()
	}
	inspectWG.Wait()
	inspectCancel()
	if inspectDone < inspectTotal {
		a.inspectSkippedForBudget.Add(uint64(inspectTotal - inspectDone))
	}
	out.InspectDone = inspectDone
	out.InspectTotal = inspectTotal
	inspectElapsedMS := time.Since(startedAt).Milliseconds()

	sources := make([]AlbumSource, 0, len(groups)+2)
	for _, g := range groups {
		src := g.toSource(tracks)
		sources = append(sources, src)
	}

	// Stage B: Conditional YouTube Music album resolution.
	// Never queried if Local or any earlier source kind in SourceOrder already
	// yielded a usable release, UNLESS opts.ForceYouTube is set.
	// When Debrid is active and weak torrents exist before youtube_music that
	// might become cached in the post-render Debrid check, YouTube is deferred
	// to app/album_sources_debrid.go rather than queried eagerly.
	if a.resolver.debrid != nil {
		out.DebridProviderCount = len(a.resolver.debrid.RegistryProviders())
	}
	hasUsableEarly := HasUsableAlbumSourceBeforeYouTube(sources, UsabilityPolicy{
		SourceOrder:       policy.SourceOrder,
		MinTorrentSeeders: minSeeders,
	})
	youtubeElapsedMS := int64(0)
	hasDebridCheckableWeak := false
	if out.DebridProviderCount > 0 && !hasUsableEarly {
		ytPos := YouTubeOrderIndex(policy.SourceOrder)
		swarmPos := -1
		debridPos := -1
		for i, k := range policy.SourceOrder {
			if k == SourceKindPublicSwarm {
				swarmPos = i
			} else if k == SourceKindDebridCached {
				debridPos = i
			}
		}
		if (debridPos >= 0 && debridPos < ytPos) || (swarmPos >= 0 && swarmPos < ytPos) {
			for _, src := range sources {
				if src.Tier >= TierExternal && src.Delivery != DeliveryArchive && len(src.InfoHash) == 40 {
					hasDebridCheckableWeak = true
					break
				}
			}
		}
	}
	if ytSupported && (opts.ForceYouTube || (!hasUsableEarly && !hasDebridCheckableWeak)) {
		ytStart := time.Now()
		ytCtx, ytCancel := context.WithTimeout(ctx, min(youtubeReserve, remaining(ctx)))
		ytSources, ce, ytErr := ResolveYouTubeAlbumSources(ytCtx, a.resolver.youtubeBridge, opts.ArtistName, opts.AlbumTitle, tracks)
		ytDeadlineHit := errors.Is(ytCtx.Err(), context.DeadlineExceeded)
		ytCancel()
		out.YouTubeQueried = true
		providersDone++
		if ytDeadlineHit {
			providerPending[ytProvider.ID()] = true
		}
		ytState, ytErrCode := "ok", ""
		if ce != nil {
			out.YouTubeCapabilityState = ce.State
			out.YouTubeCapabilityHint = ce.Msg
		} else if ytErr == nil {
			out.YouTubeCapabilityState = "ready"
		}
		if ytErr != nil && (ce == nil || ce.State != "disabled") {
			ytState, ytErrCode = "error", "failed"
			if ce != nil && ce.Code != "" {
				ytErrCode = ce.Code
			}
			providersFailed++
			out.ProviderErrors = append(out.ProviderErrors, ProviderError{
				ProviderID:   "youtube_music",
				ProviderKind: ProviderKindYouTubeMusic,
				ProviderName: "YouTube Music",
				Error:        firstNonEmpty(ce.Error(), "YouTube Music search failed."),
			})
		} else {
			sources = append(sources, ytSources...)
		}
		emit(AlbumSourcesProgress{
			Phase:           "provider",
			Sources:         ytSources,
			ExternalQueried: true,
			ProvidersDone:   providersDone,
			ProvidersTotal:  len(availableProviders),
			ProvidersFailed: providersFailed,
			Provider: &ProviderProgress{
				ID: "youtube_music", Kind: ProviderKindYouTubeMusic, Name: "YouTube Music",
				Priority: 90, State: ytState, ErrorCode: ytErrCode,
				ElapsedMS: time.Since(ytStart).Milliseconds(),
			},
		})
		youtubeElapsedMS = time.Since(ytStart).Milliseconds()
	} else if ytProvider != nil {
		_ = ytProvider
	}

	// Stage C: Late providers ordered after youtube_music run if no usable source found yet.
	if opts.IncludeExternal && len(lateProviders) > 0 && !hasUsableEarly {
		anyUsableNow := false
		for _, src := range sources {
			if ok, _ := IsAlbumSourceUsable(src, minSeeders); ok {
				anyUsableNow = true
				break
			}
		}
		if !anyUsableNow {
			latePhase := min(providerPhase/2, remaining(ctx))
			lateCtx, lateCancel := context.WithTimeout(ctx, latePhase)
			runBatch(lateCtx, lateProviders)
			lateCancel()
			sources = sources[:0]
			for _, g := range groups {
				sources = append(sources, g.toSource(tracks))
			}
		}
	}

	// UI Milestone 60: report which providers answered and which are still
	// pending so the app can run one bounded late pass for the pending set.
	providerMu.Lock()
	for _, p := range availableProviders {
		if providerPending[p.ID()] {
			out.ProvidersPending = append(out.ProvidersPending, p.ID())
		} else {
			out.ProvidersAnswered = append(out.ProvidersAnswered, p.ID())
		}
	}
	providerMu.Unlock()
	out.Truncated = len(out.ProvidersPending) > 0 || out.InspectDone < out.InspectTotal || ctx.Err() != nil

	if out.ExternalQueried {
		emit(AlbumSourcesProgress{
			Phase:           "external_done",
			ExternalQueried: true,
			ProvidersDone:   providersDone,
			ProvidersTotal:  len(availableProviders),
			ProvidersFailed: providersFailed,
		})
	}

	for _, src := range sources {
		out.TierMix[fmt.Sprintf("%d", src.Tier)]++
	}
	SortAlbumSourcesWithPolicy(sources, policy)
	if len(sources) > albumSourceMaxSources {
		sources = sources[:albumSourceMaxSources]
	}
	out.Sources = sources
	out.SourceOrderApplied = append([]string(nil), policy.SourceOrder...)
	out.OrderingSummary = DescribeSourceOrder(policy)
	albumMBID := strings.TrimSpace(opts.AlbumMBID)
	if albumMBID == "" && len(tracks) > 0 {
		albumMBID = strings.TrimSpace(tracks[0].AlbumMBID)
	}
	a.resolver.RecordAlbumTrackSources(ctx, albumMBID, opts.AlbumKey, tracks, out.Sources)
	out.Complete = ctx.Err() == nil && !out.Truncated
	totalElapsedMS := time.Since(startedAt).Milliseconds()
	out.TimingsMS = map[string]int64{
		"local":     localElapsedMS,
		"providers": providersElapsedMS,
		"inspect":   inspectElapsedMS,
		"youtube":   youtubeElapsedMS,
		"total":     totalElapsedMS,
	}
	if !out.Complete {
		out.Warnings = append(out.Warnings, "Source search timed out; showing partial results.")
		emit(AlbumSourcesProgress{
			Phase:            "timeout",
			Complete:         false,
			ProvidersDone:    providersDone,
			ProvidersTotal:   len(availableProviders),
			ProvidersFailed:  providersFailed,
			InspectDone:      inspectDone,
			InspectTotal:     inspectTotal,
			ExternalQueried:  out.ExternalQueried,
			ProvidersPending: append([]string(nil), out.ProvidersPending...),
		})
	}
	return out, nil
}

func dedupeAlbumTracks(in []metadata.TrackMeta, album, artist string) []metadata.TrackMeta {
	seen := map[string]bool{}
	out := make([]metadata.TrackMeta, 0, len(in))
	for _, tr := range in {
		if strings.TrimSpace(tr.AlbumTitle) == "" {
			tr.AlbumTitle = album
		}
		if strings.TrimSpace(tr.ArtistName) == "" {
			tr.ArtistName = artist
		}
		key := albumTrackKey(tr)
		if key == "track:|" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tr)
		if len(out) >= albumSourceMaxTracks {
			break
		}
	}
	return out
}

func representativeTracks(tracks []metadata.TrackMeta) []metadata.TrackMeta {
	if len(tracks) <= 3 {
		return tracks
	}
	return []metadata.TrackMeta{tracks[0], tracks[len(tracks)/2], tracks[len(tracks)-1]}
}

func albumTrackKey(tr metadata.TrackMeta) string {
	return library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
}

func albumPlane(c StreamCandidate) string {
	if c.Tier >= TierExternal {
		return "external"
	}
	return "group"
}

func albumReleaseKey(c StreamCandidate) string {
	if albumPlane(c) == "external" {
		if strings.TrimSpace(c.YouTubeAlbumID) != "" {
			return "external:yt:" + strings.TrimSpace(c.YouTubeAlbumID)
		}
		if strings.TrimSpace(c.YouTubeVideoID) != "" {
			return "external:ytv:" + strings.TrimSpace(c.YouTubeVideoID)
		}
		if strings.TrimSpace(c.ArchiveIdentifier) != "" {
			return "external:archive:" + strings.TrimSpace(c.ArchiveIdentifier)
		}
		hash := canonicalAlbumHash(c)
		if hash != "" {
			return "external:hash:" + hash
		}
		return "external:ext:" + strings.ToLower(c.ProviderID) + ":" + normalizeAlbumText(firstNonEmpty(c.ReleaseTitle, c.FileName))
	}
	return "group:pp:" + strings.ToLower(firstNonEmpty(c.Visibility, "UNKNOWN")) + ":" +
		strings.ToLower(c.GroupID) + ":" + normalizeAlbumText(firstNonEmpty(c.ReleaseTitle, c.FileName))
}

func canonicalAlbumHash(c StreamCandidate) string {
	if h := normalizeInfoHash(c.InfoHashV2Hex); h != "" {
		return h
	}
	if h := normalizeInfoHash(c.InfoHash); h != "" {
		return h
	}
	if c.MagnetURI != "" {
		return extractInfoHashFromMagnet(c.MagnetURI)
	}
	return ""
}

func normalizeAlbumText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", " ")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return s
}

type albumGroup struct {
	key              string
	plane            string
	primary          StreamCandidate
	cands            []StreamCandidate
	covers           map[string]bool
	trackCands       map[string]StreamCandidate
	inspected        bool
	inspectFailed    bool
	isDiscography    bool
	audioFileCount   int
	matchedFolder    string
	files            []*pbv1.ExternalTorrentFile
	discographyFiles []*pbv1.ExternalTorrentFile
}

func (g *albumGroup) ensureMaps() {
	if g.covers == nil {
		g.covers = map[string]bool{}
	}
	if g.trackCands == nil {
		g.trackCands = map[string]StreamCandidate{}
	}
}

func (g *albumGroup) add(c StreamCandidate) {
	g.ensureMaps()
	if len(g.cands) == 0 {
		g.primary = c
	} else if albumSourceTier(c) < albumSourceTier(g.primary) {
		g.primary = c
	}
	g.cands = append(g.cands, c)
}

func (g *albumGroup) bestSeeders() int {
	best := 0
	for _, c := range g.cands {
		if c.Seeders > best {
			best = c.Seeders
		}
	}
	return best
}

func (g *albumGroup) toSource(tracks []metadata.TrackMeta) AlbumSource {
	g.ensureMaps()
	total := len(tracks)
	unmatched := make([]UnmatchedTrack, 0)
	for _, tr := range tracks {
		key := albumTrackKey(tr)
		if g.covers[key] || g.trackCands[key].CandidateID != "" {
			continue
		}
		reason := "not_in_release"
		if g.inspectFailed {
			reason = "inspect_failed"
		}
		unmatched = append(unmatched, UnmatchedTrack{TrackKey: key, Title: tr.Title, Reason: reason})
	}
	matched := total - len(unmatched)
	percent := 0
	if total > 0 {
		percent = matched * 100 / total
	}
	codec := dominantCodec(g.cands)
	bitrateKbps, sampleRateHz, bitDepth, channels, qualityProbed := dominantAlbumQuality(g.primary, g.cands)
	if codec == "" && g.primary.Codec != "" {
		codec = g.primary.Codec
	}
	quality := "lossy"
	if isLosslessCodec(codec) {
		quality = "lossless"
	}
	size := uint64(0)
	for _, c := range g.cands {
		if c.SizeBytes > 0 {
			size += c.SizeBytes
		}
	}
	seeders := g.bestSeeders()
	// The representative candidate is the one a per-candidate enrichment would annotate, so it
	// participates in the best-state selection alongside the raw candidates.
	debrCands := g.cands
	if g.primary.DebridStatus != "" {
		debrCands = append(append([]StreamCandidate(nil), g.cands...), g.primary)
	}
	debr := bestDebrid(debrCands)
	inspectState := "skipped"
	if g.plane == "external" {
		switch {
		case g.inspected:
			inspectState = "inspected"
		case g.inspectFailed:
			inspectState = "failed"
		default:
			inspectState = "pending"
		}
	}
	src := AlbumSource{
		SourceID:          "src_" + fmt.Sprintf("%d", len(g.key)%997),
		SourceKey:         g.key,
		InspectState:      inspectState,
		ReleaseTitle:      firstNonEmpty(g.primary.ReleaseTitle, g.primary.FileName, g.primary.ProviderName, "Release"),
		Tier:              albumSourceTier(g.primary),
		AvailabilityTier:  g.primary.AvailabilityTier,
		Visibility:        g.primary.Visibility,
		GroupID:           g.primary.GroupID,
		GroupName:         g.primary.GroupName,
		ProviderID:        g.primary.ProviderID,
		ProviderKind:      g.primary.ProviderKind,
		ProviderName:      g.primary.ProviderName,
		InfoHash:          g.primary.InfoHash,
		InfoHashV2:        g.primary.InfoHashV2Hex,
		ArchiveIdentifier: g.primary.ArchiveIdentifier,
		IsDiscography:     g.isDiscography,
		AudioFileCount:    g.audioFileCount,
		MatchedFolder:     g.matchedFolder,
		Delivery:          g.primary.Delivery,
		Codec:             codec,
		Quality:           quality,
		BitrateKbps:       bitrateKbps,
		SampleRateHz:      sampleRateHz,
		BitDepth:          bitDepth,
		Channels:          channels,
		QualityProbed:     qualityProbed,
		SizeBytes:         size,
		Seeders:           seeders,
		MatchedTracks:     matched,
		TotalTracks:       total,
		Percent:           percent,
		CoverageComplete:  len(unmatched) == 0,
		UnmatchedCount:    len(unmatched),
		Unmatched:         truncateUnmatched(unmatched),
		DebridStatus:      debr.status,
		DebridProviderID:  debr.providerID,
		DebridProvider:    debr.providerName,
		TrackCandidates:   g.trackCands,
		DiscographyFiles:  g.discographyFiles,
	}
	src.Downloadable = src.Tier < TierExternal ||
		canonicalAlbumHash(g.primary) != "" ||
		g.primary.ArchiveIdentifier != "" ||
		(g.primary.Delivery == DeliveryYouTubeMusic && matched > 0)
	if src.Tier >= TierExternal && src.DebridStatus == DebridStatusNotCached {
		src.Downloadable = false
		src.RequiresDebrid = true
		src.DisabledReason = "This Debrid source is not cached yet."
	}
	switch inspectState {
	case "pending":
		src.Downloadable = false
		src.DisabledReason = "Available when the source search finishes."
	case "failed":
		src.Downloadable = false
		src.DisabledReason = "Release inspection failed; coverage may be incomplete."
	}
	return src
}

func truncateUnmatched(in []UnmatchedTrack) []UnmatchedTrack {
	if len(in) > 25 {
		return in[:25]
	}
	return in
}

func dominantAlbumQuality(primary StreamCandidate, cands []StreamCandidate) (bitrateKbps, sampleRateHz, bitDepth, channels int, probed bool) {
	all := make([]StreamCandidate, 0, len(cands)+1)
	if primary.CandidateID != "" || primary.ReleaseTitle != "" || primary.Codec != "" {
		all = append(all, primary)
	}
	all = append(all, cands...)
	for _, c := range all {
		if c.QualityProbed {
			probed = true
			if bitrateKbps == 0 && c.BitrateKbps > 0 {
				bitrateKbps = c.BitrateKbps
			}
			if sampleRateHz == 0 && c.SampleRateHz > 0 {
				sampleRateHz = c.SampleRateHz
			}
			if bitDepth == 0 && c.BitDepth > 0 {
				bitDepth = c.BitDepth
			}
			if channels == 0 && c.Channels > 0 {
				channels = c.Channels
			}
		}
	}
	for _, c := range all {
		if bitrateKbps == 0 && c.BitrateKbps > 0 {
			bitrateKbps = c.BitrateKbps
		}
		if sampleRateHz == 0 && c.SampleRateHz > 0 {
			sampleRateHz = c.SampleRateHz
		}
		if bitDepth == 0 && c.BitDepth > 0 {
			bitDepth = c.BitDepth
		}
		if channels == 0 && c.Channels > 0 {
			channels = c.Channels
		}
	}
	if title := strings.TrimSpace(primary.ReleaseTitle); title != "" &&
		(bitrateKbps == 0 || sampleRateHz == 0 || bitDepth == 0) {
		hint := ParseQualityHintsFromText(title)
		if bitrateKbps == 0 {
			bitrateKbps = hint.BitrateKbps
		}
		if sampleRateHz == 0 {
			sampleRateHz = hint.SampleRateHz
		}
		if bitDepth == 0 {
			bitDepth = hint.BitDepth
		}
		if channels == 0 {
			channels = hint.Channels
		}
	}
	return bitrateKbps, sampleRateHz, bitDepth, channels, probed
}

type albumDebrid struct {
	status       string
	providerID   string
	providerName string
}

func bestDebrid(cands []StreamCandidate) albumDebrid {
	best := albumDebrid{}
	rank := func(s string) int {
		switch s {
		case DebridStatusCached:
			return 0
		case DebridStatusNotCached:
			return 1
		default:
			return 2
		}
	}
	for _, c := range cands {
		if c.DebridStatus == "" {
			continue
		}
		if best.status == "" || rank(c.DebridStatus) < rank(best.status) {
			best.status = c.DebridStatus
			best.providerID = c.DebridProviderID
			best.providerName = c.DebridProviderName
		}
	}
	return best
}

func albumSourceTier(c StreamCandidate) int {
	if c.Tier > 0 {
		return c.Tier
	}
	return TierExternal
}

func dominantCodec(cands []StreamCandidate) string {
	counts := map[string]int{}
	for _, c := range cands {
		codec := strings.ToUpper(strings.TrimSpace(c.Codec))
		if codec == "" {
			continue
		}
		counts[codec]++
	}
	best := ""
	bestN := 0
	for codec, n := range counts {
		if n > bestN || (n == bestN && codec < best) {
			best, bestN = codec, n
		}
	}
	return best
}

func isLosslessCodec(codec string) bool {
	switch strings.ToUpper(strings.TrimSpace(codec)) {
	case "FLAC", "ALAC", "WAV", "AIFF", "APE":
		return true
	}
	return false
}

func sortAlbumSources(s []AlbumSource) {
	SortAlbumSourcesWithPolicy(s, DefaultSourceRankingPolicy())
}

func (a *AlbumSourceResolver) inspectGroup(ctx context.Context, g *albumGroup, timeout time.Duration) (*inspectCacheEntry, error) {
	if timeout <= 0 {
		timeout = albumSourceInspectTimeout
	}
	hash := canonicalAlbumHash(g.primary)
	if hash == "" {
		return nil, fmt.Errorf("no hash")
	}
	a.mu.Lock()
	if ent, ok := a.inspect[hash]; ok && a.now().Sub(ent.at) < 10*time.Minute {
		a.mu.Unlock()
		a.inspectMemoryHits.Add(1)
		g.files = ent.resp.GetFiles()
		return &ent, nil
	}
	a.mu.Unlock()

	// UI Milestone 60.1: a persisted hit survives restarts. It repopulates the
	// in-memory map so the 10-minute path stays a memory hit from here on.
	if a.inspectCache != nil {
		if cached, ok := a.inspectCache.Get(hash); ok {
			ent := inspectCacheEntry{
				resp: &pbv1.InspectExternalTorrentResponse{
					Files:          inspectCacheFilesToProto(cached.Files),
					InfoHash:       cached.InfoHash,
					TorrentName:    cached.TorrentName,
					TotalFileCount: uint32(cached.TotalFileCount),
					AudioFileCount: uint32(cached.AudioFileCount),
				},
				at: a.now(),
			}
			a.mu.Lock()
			a.inspect[hash] = ent
			a.mu.Unlock()
			a.inspectPersistentHits.Add(1)
			g.files = ent.resp.GetFiles()
			return &ent, nil
		}
	}

	c := g.primary
	magnet := strings.TrimSpace(c.MagnetURI)
	trackers := append([]string(nil), c.Trackers...)
	if magnet == "" && c.DownloadURL != "" && a.resolver.downloadHTTPClient != nil {
		resolved, err := resolveDownloadURL(ctx, a.resolver.downloadHTTPClient, a.resolver.userAgent, c.DownloadURL, firstNonEmpty(c.ReleaseTitle, c.FileName))
		if err != nil {
			return nil, err
		}
		if cache := a.resolver.metaInfoCacheSnapshot(); cache != nil && len(resolved.TorrentBytes) > 0 {
			cache.Put(resolved.TorrentBytes, resolved.InfoHash)
		}
		magnet = resolved.MagnetURI
		trackers = dedupNonEmptyStrings(append(trackers, resolved.Trackers...))
	}
	if magnet == "" && c.InfoHash != "" {
		magnet = buildHybridMagnetURI(c.InfoHash, c.InfoHashV2Hex, firstNonEmpty(c.ReleaseTitle, "album"), trackers)
	}
	infoHash := c.InfoHash
	inspectCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a.inspectCold.Add(1)
	resp, err := a.resolver.externalBridge.InspectExternalTorrent(inspectCtx, &pbv1.InspectExternalTorrentRequest{
		MagnetUri: magnet, InfoHash: infoHash, Trackers: trackers, TimeoutMs: uint32(timeout / time.Millisecond), AudioOnly: true,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(inspectCtx.Err(), context.DeadlineExceeded) {
			a.inspectOverBudget.Add(1)
		}
		return nil, err
	}
	files := resp.GetFiles()
	if len(files) > albumSourceMaxFiles {
		files = files[:albumSourceMaxFiles]
	}
	ent := inspectCacheEntry{resp: &pbv1.InspectExternalTorrentResponse{
		Files: files, InfoHash: resp.GetInfoHash(), TorrentName: resp.GetTorrentName(),
		TotalFileCount: resp.GetTotalFileCount(), AudioFileCount: resp.GetAudioFileCount(),
	}, magnet: magnet, trackers: trackers, at: a.now()}
	a.mu.Lock()
	a.inspect[hash] = ent
	a.mu.Unlock()
	if a.inspectCache != nil {
		_ = a.inspectCache.Put(InspectCacheEntry{
			InfoHash:       hash,
			TorrentName:    ent.resp.GetTorrentName(),
			TotalFileCount: int(ent.resp.GetTotalFileCount()),
			AudioFileCount: int(ent.resp.GetAudioFileCount()),
			Files:          inspectCacheFilesFromProto(files),
			InspectedAt:    ent.at,
		})
	}
	g.files = files
	return &ent, nil
}

func baseName(path string) string {
	path = strings.TrimSpace(path)
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}
