package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 33: per-source Debrid availability, resolved after the album rows render.
//
// The check is one bounded job per (album_key, client_token). It is started only after the
// album.sources.resolve response has been produced, it emits album.sources.progress events
// with phase="debrid", and it is cancelled by album.sources.cancel. Nothing here runs on the
// request path, and a timeout can never be reported as not_cached.
const (
	// Fallbacks for callers that have no Router budget plan (tests/direct use).
	albumDebridJobBudget      = 6 * time.Second
	albumDebridProviderBudget = 2 * time.Second
	albumDebridMaxProviders   = 3
	albumDebridMaxHashes      = 20
	albumDebridStateTTL       = 30 * time.Minute
	albumDebridStateMax       = 512

	debridNotCachedReason            = "This Debrid source is not cached yet."
	debridNotCachedZeroSeedersReason = "Not cached on Debrid and has 0 torrent seeders. Cache on Debrid to download."
)

// albumDebridCapability is the per-request snapshot of what the UI may promise.
type albumDebridCapability struct {
	Enabled       bool
	Promise       bool // a client token is present, so a check may run and update rows
	HasProviders  bool // any configured provider, even without instant-check support
	ProviderIDs   []string
	ProviderNames map[string]string
}

func (c albumDebridCapability) canCheckProvider(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	for _, pid := range c.ProviderIDs {
		if pid == id {
			return true
		}
	}
	return false
}

func (c albumDebridCapability) providerName(id string) string {
	return c.ProviderNames[strings.TrimSpace(id)]
}

// albumDebridCapability snapshots the Debrid settings and the checkable provider order.
func (r *Router) albumDebridCapability(promise bool) albumDebridCapability {
	cap := albumDebridCapability{Promise: promise, Enabled: r.debridEnabled()}
	if r == nil || r.resolver == nil {
		return cap
	}
	svc := r.resolver.DebridService()
	if svc == nil {
		return cap
	}
	cap.ProviderNames = make(map[string]string)
	for _, p := range svc.RegistryProviders() {
		cap.HasProviders = true
		cap.ProviderNames[p.ID()] = p.Name()
	}
	for _, p := range svc.CheckableProviders() {
		cap.ProviderIDs = append(cap.ProviderIDs, p.ID())
	}
	return cap
}

// albumDebridState is the terminal answer the download path needs. It is keyed by album and
// hash so a row that became cached after render still downloads through Debrid.
type albumDebridState struct {
	Status       string
	ProviderID   string
	ProviderName string
	CheckedAt    time.Time
}

type debridStateCache struct {
	mu    sync.RWMutex
	byKey map[string]albumDebridState
}

func newDebridStateCache() *debridStateCache {
	return &debridStateCache{byKey: make(map[string]albumDebridState)}
}

func debridStateKey(albumKey, hash string) string {
	return strings.ToLower(strings.TrimSpace(albumKey)) + "|" + strings.ToLower(strings.TrimSpace(hash))
}

func (c *debridStateCache) put(albumKey, hash string, st albumDebridState) {
	if c == nil || strings.TrimSpace(albumKey) == "" || len(hash) != 40 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.byKey) >= albumDebridStateMax {
		c.byKey = make(map[string]albumDebridState)
	}
	c.byKey[debridStateKey(albumKey, hash)] = st
}

func (c *debridStateCache) get(albumKey, hash string) (albumDebridState, bool) {
	if c == nil || strings.TrimSpace(albumKey) == "" || len(hash) != 40 {
		return albumDebridState{}, false
	}
	key := debridStateKey(albumKey, hash)
	c.mu.RLock()
	st, ok := c.byKey[key]
	c.mu.RUnlock()
	if !ok {
		return albumDebridState{}, false
	}
	if st.CheckedAt.IsZero() || time.Since(st.CheckedAt) > albumDebridStateTTL {
		c.mu.Lock()
		delete(c.byKey, key)
		c.mu.Unlock()
		return albumDebridState{}, false
	}
	return st, true
}

// applyAlbumDebridCapabilityState sets the state a progress row may carry before the check
// runs. Cloud jobs and fresh mappings are filled by applyAlbumDebridFinalStates instead.
func applyAlbumDebridCapabilityState(dto *AlbumSourceDTO, cap albumDebridCapability) {
	if dto == nil || dto.Tier < 4 || dto.Delivery == resolvers.DeliveryArchive || dto.Delivery == resolvers.DeliveryYouTubeMusic {
		return
	}
	// A pre-populated answer (for example the M32 synthetic mapping source) wins.
	if dto.DebridStatus != "" {
		return
	}
	if dto.DebridCloudStatus != "" || dto.DebridMappingState == library.DebridContentCached {
		return
	}
	dto.DebridStatus, dto.DebridCheckReason = albumDebridInitialState(dto, cap)
}

// albumDebridInitialState returns the state for a row that is not already answered by a cloud
// job or a fresh mapping.
func albumDebridInitialState(dto *AlbumSourceDTO, cap albumDebridCapability) (string, string) {
	if !cap.Promise {
		return "", ""
	}
	if !cap.Enabled {
		return resolvers.DebridStatusUnavailable, "disabled"
	}
	if len(dto.InfoHash) != 40 {
		if len(dto.InfoHashV2) == 64 {
			return resolvers.DebridStatusUnavailable, "v2_only"
		}
		return resolvers.DebridStatusUnavailable, "no_v1_hash"
	}
	if len(cap.ProviderIDs) == 0 {
		if cap.HasProviders {
			return resolvers.DebridStatusUnavailable, "provider_unsupported"
		}
		return resolvers.DebridStatusUnavailable, "no_provider"
	}
	return resolvers.DebridStatusChecking, ""
}

// applyAlbumDebridFinalStates applies cloud/mapping precedence and the initial state to the
// final response rows. force re-checks mapping rows instead of trusting the mapping.
func applyAlbumDebridFinalStates(dtos []AlbumSourceDTO, cap albumDebridCapability, force bool) {
	for i := range dtos {
		dto := &dtos[i]
		if dto.Tier < 4 || dto.Delivery == resolvers.DeliveryArchive || dto.Delivery == resolvers.DeliveryYouTubeMusic {
			continue
		}
		switch dto.DebridCloudStatus {
		case library.DebridCloudReady:
			dto.DebridStatus = resolvers.DebridStatusCached
			dto.DebridStateSource = "cloud"
			dto.RequiresDebridCache = false
			if !albumInspectionBlocksDownload(*dto) {
				dto.DownloadDisabledText = ""
			}
			continue
		case library.DebridCloudQueued, library.DebridCloudDownloading:
			dto.DebridStatus = ""
			dto.DebridStateSource = "cloud"
			continue
		}
		if dto.DebridMappingState == library.DebridContentCached {
			if !force && cap.canCheckProvider(dto.DebridProviderID) {
				dto.DebridStatus = resolvers.DebridStatusCached
				dto.DebridStateSource = "mapping"
				dto.RequiresDebridCache = false
				if !albumInspectionBlocksDownload(*dto) {
					dto.DownloadDisabledText = ""
				}
				continue
			}
			// Forced refresh, or the mapping provider is gone: re-check this row.
			dto.DebridStatus, dto.DebridCheckReason = albumDebridInitialState(dto, cap)
			dto.DebridStateSource = ""
			continue
		}
		// A pre-populated non-mapping answer (for example a caller-supplied fixture) wins.
		if dto.DebridStatus != "" && dto.DebridStatus != resolvers.DebridStatusChecking {
			continue
		}
		dto.DebridStatus, dto.DebridCheckReason = albumDebridInitialState(dto, cap)
	}
}

// albumDebridCheckItem is one row scheduled for the post-render check.
type albumDebridCheckItem struct {
	SourceKey string
	Hash      string
}

type albumDebridPlan struct {
	albumKey              string
	token                 string
	force                 bool
	cap                   albumDebridCapability
	policy                resolvers.SourceRankingPolicy
	items                 []albumDebridCheckItem
	hashes                []string
	mappings              map[string]debridMappingRef
	dtos                  []AlbumSourceDTO
	emitter               *albumSourcesProgressEmitter
	key                   string
	sessionID             string
	artistName            string
	albumTitle            string
	tracks                []metadata.TrackMeta
	includeExternal       bool
	minSeeders            int
	alreadyQueriedYouTube bool
	budget                time.Duration
	providerBudget        time.Duration
}

func (r *Router) currentSourceRankingPolicy() resolvers.SourceRankingPolicy {
	if r != nil && r.resolver != nil {
		return r.resolver.RankingPolicy(resolvers.ResolveOptions{})
	}
	policy := resolvers.DefaultSourceRankingPolicy()
	if r != nil && r.settingsStore != nil {
		cur := r.settingsStore.Get()
		policy.SourceOrder = resolvers.NormalizeSourceOrder(cur.Playback.SourceOrder)
		policy.QualityProfile = cur.Playback.QualityProfile
		policy.PreferPeerPolisGroups = cur.Playback.PreferPeerPolisGroups
		policy.PreferDebridOverSwarm = cur.Playback.PreferDebridOverSwarm
	}
	return policy
}

// SortAlbumSourcesDTOs sorts AlbumSourceDTO rows using the shared Go ranking
// policy and updates Rank (1-based) while preserving SourceID for session lookup.
func SortAlbumSourcesDTOs(dtos []AlbumSourceDTO, policy resolvers.SourceRankingPolicy) {
	classify := func(d AlbumSourceDTO) string {
		return resolvers.ClassifySourceFields(
			d.Tier,
			false,
			d.Delivery,
			d.ProviderKind,
			d.ArchiveIdentifier,
			d.DebridStatus,
			d.DebridCloudStatus,
		)
	}
	sort.SliceStable(dtos, func(i, j int) bool {
		a, b := dtos[i], dtos[j]
		return resolvers.CompareAlbumSourceFields(
			policy,
			a.Downloadable, a.Coverage.Percent, a.Tier, classify(a), a.Quality, a.Codec, a.Seeders, a.ReleaseTitle, a.SourceKey,
			b.Downloadable, b.Coverage.Percent, b.Tier, classify(b), b.Quality, b.Codec, b.Seeders, b.ReleaseTitle, b.SourceKey,
		)
	})
	for i := range dtos {
		dtos[i].Rank = i + 1
	}
}

func rebuildPlanHashIndex(dtos []AlbumSourceDTO) map[string][]int {
	byHash := make(map[string][]int, len(dtos))
	for i := range dtos {
		hash := strings.ToLower(strings.TrimSpace(dtos[i].InfoHash))
		if hash != "" {
			byHash[hash] = append(byHash[hash], i)
		}
	}
	return byHash
}

func dtoSourceKeys(dtos []AlbumSourceDTO) []string {
	keys := make([]string, 0, len(dtos))
	for _, dto := range dtos {
		if dto.SourceKey != "" {
			keys = append(keys, dto.SourceKey)
		}
	}
	return keys
}

func collectRowsForHashes(dtos []AlbumSourceDTO, hashes map[string]bool) []AlbumSourceDTO {
	if len(hashes) == 0 {
		return nil
	}
	rows := make([]AlbumSourceDTO, 0, len(hashes))
	for _, dto := range dtos {
		hash := strings.ToLower(strings.TrimSpace(dto.InfoHash))
		if hashes[hash] {
			rows = append(rows, dto)
		}
	}
	return rows
}

func (p *albumDebridPlan) summary() *AlbumSourcesDebridCheck {
	if p == nil {
		return nil
	}
	providers := len(p.cap.ProviderIDs)
	if providers > albumDebridMaxProviders {
		providers = albumDebridMaxProviders
	}
	budget := p.budget
	if budget <= 0 {
		budget = albumDebridJobBudget
	}
	return &AlbumSourcesDebridCheck{
		Scheduled: true, Rows: len(p.items), Hashes: len(p.hashes),
		Providers: providers, BudgetMS: int(budget / time.Millisecond),
	}
}

// planAlbumDebridCheck selects the rows to check and marks overflow rows explicitly. It also
// snapshots the DTOs so the job never races with the response serialization.
func (r *Router) planAlbumDebridCheck(albumKey, token string, force bool, dtos []AlbumSourceDTO, mappings map[string]debridMappingRef, cap albumDebridCapability, policy resolvers.SourceRankingPolicy, emitter *albumSourcesProgressEmitter) *albumDebridPlan {
	if strings.TrimSpace(token) == "" || emitter == nil || !cap.Promise || len(cap.ProviderIDs) == 0 {
		return nil
	}
	debridBudgets := r.sourceBudgets()
	plan := &albumDebridPlan{
		albumKey: albumKey, token: token, force: force, cap: cap, policy: policy,
		budget: debridBudgets.DebridJob, providerBudget: debridBudgets.DebridProvider,
		mappings: mappings, emitter: emitter, key: albumKey + "|" + token,
	}
	seen := make(map[string]bool)
	for i := range dtos {
		dto := &dtos[i]
		if dto.DebridStatus != resolvers.DebridStatusChecking {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(dto.InfoHash))
		if len(hash) != 40 {
			dto.DebridStatus = resolvers.DebridStatusUnavailable
			dto.DebridCheckReason = "no_v1_hash"
			continue
		}
		if !seen[hash] && len(plan.hashes) >= albumDebridMaxHashes {
			dto.DebridStatus = resolvers.DebridStatusUnknown
			dto.DebridCheckReason = "batch_limit"
			continue
		}
		if !seen[hash] {
			seen[hash] = true
			plan.hashes = append(plan.hashes, hash)
		}
		plan.items = append(plan.items, albumDebridCheckItem{SourceKey: dto.SourceKey, Hash: hash})
	}
	if len(plan.items) == 0 {
		return nil
	}
	plan.dtos = append([]AlbumSourceDTO(nil), dtos...)
	return plan
}

type albumDebridLedger struct {
	positive           *resolvers.DebridAnswer
	positiveProviderID string
	negatives          int
	noAnswer           int
	rateLimited        int
	// UI M92: providers whose instant check is permanently unsupported
	// (Real-Debrid's disabled endpoint). They are neither negatives nor
	// no-answers: the row reports provider_unsupported and stays eligible
	// for the Debrid download path.
	unsupported int
}

// runAlbumDebridCheck performs the bounded post-render availability check and emits
// phase="debrid" row updates. It never runs on the request path.
func (r *Router) runAlbumDebridCheck(ctx context.Context, plan *albumDebridPlan, cancel context.CancelFunc) {
	if plan == nil {
		return
	}
	defer cancel()
	defer r.unregisterDebridInflight(plan.key)
	defer func() { r.emitDebridAudit(plan, ctx.Err()) }()

	svc := r.debridService()
	if svc == nil {
		return
	}
	providers := plan.cap.ProviderIDs
	if len(providers) > albumDebridMaxProviders {
		providers = providers[:albumDebridMaxProviders]
	}
	if len(providers) == 0 {
		return
	}

	byHash := rebuildPlanHashIndex(plan.dtos)
	ledgers := make(map[string]*albumDebridLedger, len(plan.hashes))
	pending := make(map[string]bool, len(plan.hashes))
	for _, h := range plan.hashes {
		ledgers[h] = &albumDebridLedger{}
		pending[h] = true
	}

	providersDone := 0
	for _, providerID := range providers {
		if ctx.Err() != nil {
			return
		}
		if len(pending) == 0 {
			break
		}
		hashes := make([]string, 0, len(pending))
		for h := range pending {
			hashes = append(hashes, h)
		}
		sort.Strings(hashes)
		providerBudget := plan.providerBudget
		if providerBudget <= 0 {
			providerBudget = albumDebridProviderBudget
		}
		callCtx, callCancel := context.WithTimeout(ctx, providerBudget)
		answers, err := svc.CheckProviderAnswers(callCtx, providerID, hashes, plan.force)
		callCancel()
		providersDone++
		unsupportedProvider := err != nil && errors.Is(err, resolvers.ErrDebridInstantCheckUnsupported)

		positives := make([]string, 0, len(hashes))
		for _, h := range hashes {
			led := ledgers[h]
			if av, ok := answers[h]; ok {
				if av.Cached {
					if led.positive == nil {
						answer := av
						led.positive = &answer
						led.positiveProviderID = providerID
						positives = append(positives, h)
					}
				} else {
					led.negatives++
				}
				continue
			}
			if errors.Is(err, resolvers.ErrDebridRateLimited) {
				led.rateLimited++
			} else if unsupportedProvider {
				led.unsupported++
			} else {
				led.noAnswer++
			}
		}
		// Emit positive answers immediately; the user sees cached rows without waiting for
		// the remaining providers, re-ranked according to source_order.
		changedHashes := make(map[string]bool, len(positives))
		for _, h := range positives {
			r.applyDebridCached(plan, h, ledgers[h], byHash[h])
			changedHashes[h] = true
			delete(pending, h)
		}
		if len(changedHashes) > 0 && ctx.Err() == nil {
			SortAlbumSourcesDTOs(plan.dtos, plan.policy)
			byHash = rebuildPlanHashIndex(plan.dtos)
			rows := collectRowsForHashes(plan.dtos, changedHashes)
			plan.emitter.emitDebrid(rows, dtoSourceKeys(plan.dtos), providersDone, len(providers), false)
		}
	}
	// Providers that never settled (budget/cancel/error) are no-answers, never negatives.
	notAsked := len(providers) - providersDone
	if notAsked > 0 {
		for h := range pending {
			ledgers[h].noAnswer += notAsked
		}
	}

	if ctx.Err() != nil {
		return
	}

	terminalHashes := make(map[string]bool, len(pending))
	for _, h := range plan.hashes {
		if !pending[h] {
			continue
		}
		status, reason := albumDebridFinalStatus(ledgers[h], len(providers))
		r.applyDebridTerminal(ctx, plan, h, status, reason, byHash[h])
		terminalHashes[h] = true
	}
	SortAlbumSourcesDTOs(plan.dtos, plan.policy)
	rows := collectRowsForHashes(plan.dtos, terminalHashes)
	ytRows := r.maybeRunPostDebridYouTube(ctx, plan)
	if len(ytRows) > 0 {
		SortAlbumSourcesDTOs(plan.dtos, plan.policy)
		rows = append(rows, ytRows...)
	}
	plan.emitter.emitDebrid(rows, dtoSourceKeys(plan.dtos), providersDone, len(providers), true)
}

func (r *Router) shouldTriggerPostDebridYouTube(plan *albumDebridPlan) bool {
	if r == nil || plan == nil || plan.alreadyQueriedYouTube || !plan.includeExternal {
		return false
	}
	if r.daemonClient == nil || !r.daemonClient.SupportsYouTube() {
		return false
	}
	ytPos := resolvers.YouTubeOrderIndex(plan.policy.SourceOrder)
	rankMap := make(map[string]int, len(plan.policy.SourceOrder))
	for i, k := range plan.policy.SourceOrder {
		rankMap[k] = i
	}
	minSeeders := resolvers.NormalizeMinTorrentSeeders(plan.minSeeders)
	for _, dto := range plan.dtos {
		kind := resolvers.ClassifySourceFields(dto.Tier, false, dto.Delivery, dto.ProviderKind, dto.ArchiveIdentifier, dto.DebridStatus, dto.DebridCloudStatus)
		if kind == resolvers.SourceKindYouTubeMusic {
			return false
		}
		if kind != resolvers.SourceKindLocal {
			rk, ok := rankMap[kind]
			if !ok || rk >= ytPos {
				continue
			}
		}
		usable := false
		switch kind {
		case resolvers.SourceKindLocal, resolvers.SourceKindArchive, resolvers.SourceKindDebridCached:
			usable = dto.Downloadable
		case resolvers.SourceKindPeerPolisGroup, resolvers.SourceKindPublicSwarm:
			usable = dto.Downloadable && (dto.Seeders >= minSeeders || strings.EqualFold(dto.DebridStatus, resolvers.DebridStatusCached) || strings.EqualFold(dto.DebridCloudStatus, library.DebridCloudReady))
		}
		if usable {
			return false
		}
	}
	return len(plan.tracks) > 0
}

func (r *Router) maybeRunPostDebridYouTube(ctx context.Context, plan *albumDebridPlan) []AlbumSourceDTO {
	if !r.shouldTriggerPostDebridYouTube(plan) {
		return nil
	}
	ytSources, ce, err := resolvers.ResolveYouTubeAlbumSources(ctx, r.daemonClient, plan.artistName, plan.albumTitle, plan.tracks)
	if err != nil || len(ytSources) == 0 {
		_ = ce
		return nil
	}
	var addedSources []resolvers.AlbumSource
	if r.sourceSessions != nil && plan.sessionID != "" {
		addedSources = r.sourceSessions.AppendSources(plan.sessionID, ytSources)
	}
	if len(addedSources) == 0 {
		addedSources = ytSources
	}
	dtos := mapAlbumSources(r, addedSources, false, nil, albumDebridCapability{})
	plan.dtos = append(plan.dtos, dtos...)
	return dtos
}

// albumDebridFinalStatus applies the complete-negative rule. Providers whose
// instant check is permanently unsupported are excluded from the denominator:
// with only such providers configured the row reports unavailable +
// provider_unsupported (UI M92, Real-Debrid) while staying Debrid-eligible.
func albumDebridFinalStatus(led *albumDebridLedger, providerCount int) (string, string) {
	answerable := providerCount - led.unsupported
	switch {
	case led.positive != nil:
		return resolvers.DebridStatusCached, ""
	case answerable > 0 && led.negatives == answerable:
		return resolvers.DebridStatusNotCached, "all_negative"
	case led.rateLimited > 0 && led.noAnswer == 0 && led.negatives == 0:
		return resolvers.DebridStatusRateLimited, "rate_limited"
	case led.unsupported > 0 && led.negatives == 0 && led.rateLimited == 0:
		return resolvers.DebridStatusUnavailable, "provider_unsupported"
	default:
		return resolvers.DebridStatusUnknown, "no_answer"
	}
}

func (r *Router) applyDebridCached(plan *albumDebridPlan, hash string, led *albumDebridLedger, indexes []int) []AlbumSourceDTO {
	if led == nil || led.positive == nil {
		return nil
	}
	providerName := plan.cap.providerName(led.positiveProviderID)
	if providerName == "" {
		providerName = led.positiveProviderID
	}
	stateSource := strings.TrimSpace(led.positive.Source)
	if stateSource == "" {
		stateSource = "provider"
	}
	checkedAt := led.positive.CheckedAt
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}
	r.debridStates.put(plan.albumKey, hash, albumDebridState{
		Status: resolvers.DebridStatusCached, ProviderID: led.positiveProviderID,
		ProviderName: providerName, CheckedAt: checkedAt,
	})
	rows := make([]AlbumSourceDTO, 0, len(indexes))
	for _, idx := range indexes {
		dto := plan.dtos[idx]
		r.setDebridResult(&dto, resolvers.DebridStatusCached, led.positiveProviderID, providerName, stateSource, "", checkedAt)
		plan.dtos[idx] = dto
		rows = append(rows, dto)
	}
	return rows
}

func (r *Router) applyDebridTerminal(ctx context.Context, plan *albumDebridPlan, hash, status, reason string, indexes []int) []AlbumSourceDTO {
	rows := make([]AlbumSourceDTO, 0, len(indexes))
	checkedAt := time.Now().UTC()
	for _, idx := range indexes {
		dto := plan.dtos[idx]
		r.setDebridResult(&dto, status, "", "", "", reason, checkedAt)
		if status == resolvers.DebridStatusNotCached && plan.force && r.debridContentStore != nil {
			if ref, ok := plan.mappings[dto.SourceKey]; ok && ref.ProviderID != "" {
				if err := r.debridContentStore.MarkHashUnavailable(ctx, ref.ProviderID, hash, "availability_miss"); err == nil {
					dto.DebridMappingState = library.DebridContentStale
				}
			}
		}
		plan.dtos[idx] = dto
		rows = append(rows, dto)
	}
	return rows
}

func albumInspectionBlocksDownload(dto AlbumSourceDTO) bool {
	if dto.SingleFileImage {
		return true
	}
	switch dto.InspectState {
	case "pending", "uninspected", "failed":
		return true
	case "inspected":
		return dto.Coverage.MatchedTracks == 0
	}
	return false
}

func isDebridDisabledReason(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed == debridNotCachedReason || trimmed == debridNotCachedZeroSeedersReason
}

func isInspectionDisabledReason(text string) bool {
	switch strings.TrimSpace(text) {
	case "",
		"Available when the source search finishes.",
		"File list not inspected yet. Click Inspect Files to check tracks.",
		"Could not read torrent file list (no peers responded). Retry Inspect Files.",
		"Could not read torrent file list (daemon disconnected).",
		"Single-file album image (CUE/FLAC); individual tracks are not split.",
		"No audio files in this release matched the album tracklist.":
		return true
	}
	return false
}

func (r *Router) setDebridResult(dto *AlbumSourceDTO, status, providerID, providerName, stateSource, reason string, checkedAt time.Time) {
	if dto == nil {
		return
	}
	prev := dto.DebridStatus
	dto.DebridStatus = status
	dto.DebridProviderID = providerID
	dto.DebridProviderName = providerName
	dto.DebridStateSource = stateSource
	dto.DebridCheckReason = reason
	dto.DebridCheckedAtUnixMS = checkedAt.UnixMilli()
	switch status {
	case resolvers.DebridStatusCached:
		dto.RequiresDebridCache = false
		if albumInspectionBlocksDownload(*dto) {
			return
		}
		dto.Delivery = resolvers.DeliveryDebrid
		if prev == resolvers.DebridStatusNotCached || isDebridDisabledReason(dto.DownloadDisabledText) {
			dto.Downloadable = true
			dto.DownloadDisabledText = ""
		}
	case resolvers.DebridStatusNotCached:
		switch {
		case albumInspectionBlocksDownload(*dto):
			// Keep the truthful inspection/coverage disable reason intact; a
			// Debrid cache result cannot fix an uninspected/failed/unsplittable row.
			dto.Downloadable = false
			dto.RequiresDebridCache = dto.Seeders <= 0
		case dto.Seeders <= 0:
			dto.Downloadable = false
			dto.RequiresDebridCache = true
			dto.DownloadDisabledText = debridNotCachedZeroSeedersReason
		case dto.InspectState == "inspected" && dto.Coverage.MatchedTracks > 0 && !dto.SingleFileImage:
			// A seeded public swarm stays directly downloadable via BitTorrent
			// while DebridStatus stays not_cached so the UI still offers caching.
			dto.Downloadable = true
			dto.RequiresDebridCache = false
			dto.Delivery = resolvers.DeliverySwarm
			dto.DownloadDisabledText = ""
		default:
			// Seeded but not inspected/covered: never erase the inspection or
			// coverage disable reason with a misleading zero-seeder message.
			dto.RequiresDebridCache = true
		}
	case resolvers.DebridStatusUnknown, resolvers.DebridStatusRateLimited:
		dto.RequiresDebridCache = false
		if prev == resolvers.DebridStatusNotCached && !albumInspectionBlocksDownload(*dto) && !isInspectionDisabledReason(dto.DownloadDisabledText) {
			dto.Downloadable = true
			dto.DownloadDisabledText = ""
		}
	}
}

func (r *Router) debridService() *resolvers.DebridService {
	if r == nil || r.resolver == nil {
		return nil
	}
	return r.resolver.DebridService()
}

func (r *Router) registerDebridInflight(key string, cancel context.CancelFunc) {
	if r == nil || key == "" {
		return
	}
	r.albumDebridInflightMu.Lock()
	if r.albumDebridInflight == nil {
		r.albumDebridInflight = make(map[string]context.CancelFunc)
	}
	r.albumDebridInflight[key] = cancel
	r.albumDebridInflightMu.Unlock()
}

func (r *Router) unregisterDebridInflight(key string) {
	if r == nil || key == "" {
		return
	}
	r.albumDebridInflightMu.Lock()
	delete(r.albumDebridInflight, key)
	r.albumDebridInflightMu.Unlock()
}

func (r *Router) cancelDebridInflight(key string) bool {
	if r == nil || key == "" {
		return false
	}
	r.albumDebridInflightMu.Lock()
	cancel := r.albumDebridInflight[key]
	r.albumDebridInflightMu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (r *Router) emitDebridAudit(plan *albumDebridPlan, ctxErr error) {
	if r == nil || plan == nil || r.logger == nil {
		return
	}
	r.logger.Debug("album debrid check finished",
		"album_key", plan.albumKey,
		"rows", len(plan.items),
		"hashes", len(plan.hashes),
		"canceled", ctxErr != nil,
	)
}
