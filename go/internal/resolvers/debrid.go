package resolvers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// validateDebridLinkURL mirrors the daemon's https_url policy: https, absolute, no userinfo,
// plain http only for loopback test servers.
func validateDebridLinkURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.Host == "" {
		return errors.New("debrid provider returned a malformed link")
	}
	if u.User != nil {
		return errors.New("debrid provider link must not contain credentials")
	}
	if strings.ContainsAny(raw, "\r\n\x00") {
		return errors.New("debrid provider link contains invalid characters")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if allowLoopbackProviderHTTP() && isLoopbackURLHost(u.Hostname()) {
			return nil
		}
	}
	return errors.New("debrid provider link must use https")
}

// DebridAvailabilityCache persists provider answers (optional).
type DebridAvailabilityCache interface {
	Get(ctx context.Context, providerID, infoHash string, fileIndex int32) (library.DebridAvailabilityRecord, bool, error)
	Put(ctx context.Context, rec library.DebridAvailabilityRecord) error
	DeleteProvider(ctx context.Context, providerID string) error
	ClearAll(ctx context.Context, providerID string) (int, error)
}

type debridMemEntry struct {
	available bool
	files     []DebridFileEntry
	expiresAt time.Time
}

type debridLinkEntry struct {
	link       DebridLink
	providerID string
	expiresAt  time.Time
}

// DebridService enriches Tier 4 candidates with instant-cache information and executes handoffs.
type DebridService struct {
	bridge  ExternalTorrentBridge
	matcher *TrackMatcher
	logger  *slog.Logger

	mu           sync.RWMutex
	registry     *DebridProviderRegistry
	enabled      bool
	preferDebrid bool
	cache        DebridAvailabilityCache
	mem          map[string]debridMemEntry
	links        map[string]debridLinkEntry
	cloudJobs    DebridCloudJobs
	metrics      *DebridMetrics
	recorder     DebridContentRecorder
	cacheGen     uint64
}

// NewDebridService builds the service around an external torrent bridge.
func NewDebridService(bridge ExternalTorrentBridge, matcher *TrackMatcher) *DebridService {
	if matcher == nil {
		matcher = NewTrackMatcher()
	}
	return &DebridService{
		bridge:       bridge,
		matcher:      matcher,
		logger:       slog.Default(),
		enabled:      true,
		preferDebrid: true,
		mem:          make(map[string]debridMemEntry),
		links:        make(map[string]debridLinkEntry),
	}
}

// SetLogger sets the structured logger.
func (d *DebridService) SetLogger(l *slog.Logger) {
	if l != nil {
		d.logger = l
	}
}

// SetRegistry replaces the provider registry.
func (d *DebridService) SetRegistry(reg *DebridProviderRegistry) {
	d.mu.Lock()
	d.registry = reg
	d.mu.Unlock()
}

// SetEnabled toggles enrichment.
func (d *DebridService) SetEnabled(enabled bool) {
	d.mu.Lock()
	d.enabled = enabled
	d.mu.Unlock()
}

// SetPreferDebrid toggles ranking promotion.
func (d *DebridService) SetPreferDebrid(prefer bool) {
	d.mu.Lock()
	d.preferDebrid = prefer
	d.mu.Unlock()
}

// PreferDebrid reports the ranking preference.
func (d *DebridService) PreferDebrid() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.preferDebrid
}

// RegistryProviders returns the registry providers in priority order, even when
// enrichment is disabled; the cloud scheduler decides separately.
func (d *DebridService) RegistryProviders() []DebridProvider {
	d.mu.RLock()
	reg := d.registry
	d.mu.RUnlock()
	if reg == nil {
		return nil
	}
	return reg.Providers()
}

// SetCloudJobs attaches the cloud job lookup used by Enrich/OpenCandidate.
func (d *DebridService) SetCloudJobs(jobs DebridCloudJobs) {
	d.mu.Lock()
	d.cloudJobs = jobs
	d.mu.Unlock()
}

// SetMetrics attaches the Debrid telemetry sink.
func (d *DebridService) SetMetrics(m *DebridMetrics) {
	d.mu.Lock()
	d.metrics = m
	d.mu.Unlock()
}

// ClearAvailability drops memory and SQLite availability answers and bumps the
// cache generation so an in-flight check cannot repopulate cleared state.
func (d *DebridService) ClearAvailability(ctx context.Context, providerID string) (int, int, error) {
	d.mu.Lock()
	clearedMemory := 0
	for k := range d.mem {
		if providerID == "" || strings.HasPrefix(k, providerID+"|") {
			delete(d.mem, k)
			clearedMemory++
		}
	}
	for k, v := range d.links {
		if providerID == "" || v.providerID == providerID {
			delete(d.links, k)
		}
	}
	d.cacheGen++
	cache := d.cache
	d.mu.Unlock()
	if cache == nil {
		return clearedMemory, 0, nil
	}
	rows, err := cache.ClearAll(ctx, providerID)
	return clearedMemory, rows, err
}

// SetCache attaches the SQLite availability cache.
func (d *DebridService) SetCache(c DebridAvailabilityCache) {
	d.mu.Lock()
	d.cache = c
	d.mu.Unlock()
}

// InvalidateProvider drops memory and persistent cache entries for one provider.
func (d *DebridService) InvalidateProvider(ctx context.Context, providerID string) {
	d.mu.Lock()
	for k := range d.mem {
		if strings.HasPrefix(k, providerID+"|") {
			delete(d.mem, k)
		}
	}
	for k, v := range d.links {
		if v.providerID == providerID {
			delete(d.links, k)
		}
	}
	cache := d.cache
	d.mu.Unlock()
	if cache != nil {
		_ = cache.DeleteProvider(ctx, providerID)
	}
}

func (d *DebridService) providers() []DebridProvider {
	d.mu.RLock()
	reg := d.registry
	enabled := d.enabled
	d.mu.RUnlock()
	if !enabled || reg == nil || reg.Empty() {
		return nil
	}
	out := make([]DebridProvider, 0, len(reg.Providers()))
	for _, p := range reg.Providers() {
		if p.SupportsInstantCheck() {
			out = append(out, p)
		}
	}
	return out
}

// DebridAnswer is one provider availability answer plus where it came from.
// Source is "provider", "memory" or "sqlite"; CheckedAt is the observation time.
type DebridAnswer struct {
	Cached    bool
	Files     []DebridFileEntry
	Source    string
	CheckedAt time.Time
}

// debridLedger accumulates one hash's answers across the providers that were asked.
type debridLedger struct {
	positive           *DebridAnswer
	positivePriority   int
	positiveProviderID string
	negatives          int
	noAnswer           int
	rateLimited        int
}

// Enrich annotates Tier 4 candidates with instant-cache status. It never mints links and
// respects a 2.5s aggregate budget with 1.5s per provider. A timeout, an auth/transport error
// or a partial answer is recorded as unknown, never as not_cached: only a definitive negative
// from every configured provider can produce DebridStatusNotCached.
func (d *DebridService) Enrich(ctx context.Context, candidates []StreamCandidate) []StreamCandidate {
	providers := d.providers()
	if len(providers) == 0 || len(candidates) == 0 {
		return candidates
	}
	indexes := make([]int, 0, 4)
	hashes := make([]string, 0, 4)
	seenHash := make(map[string]struct{})
	for i := range candidates {
		if candidates[i].Tier != TierExternal {
			continue
		}
		h := strings.ToLower(strings.TrimSpace(candidates[i].InfoHash))
		if len(h) != 40 {
			if candidates[i].DebridStatus == "" {
				candidates[i].DebridStatus = DebridStatusUnchecked
			}
			continue
		}
		if _, ok := seenHash[h]; ok {
			continue
		}
		seenHash[h] = struct{}{}
		indexes = append(indexes, i)
		hashes = append(hashes, h)
		if len(hashes) >= 4 {
			break
		}
	}
	if len(hashes) == 0 {
		return candidates
	}

	budgetCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	type providerResult struct {
		providerID string
		priority   int
		answers    map[string]DebridAnswer
		err        error
	}
	results := make(chan providerResult, len(providers))
	for _, p := range providers {
		go func(p DebridProvider) {
			callCtx, callCancel := context.WithTimeout(budgetCtx, 1500*time.Millisecond)
			defer callCancel()
			answers, err := d.lookupAvailability(callCtx, p, hashes, false)
			results <- providerResult{providerID: p.ID(), priority: p.Priority(), answers: answers, err: err}
		}(p)
	}

	providerByID := make(map[string]DebridProvider, len(providers))
	for _, p := range providers {
		providerByID[p.ID()] = p
	}
	ledgers := make(map[string]*debridLedger, len(hashes))
	for _, h := range hashes {
		ledgers[h] = &debridLedger{}
	}
	answered := 0
	collect := func(res providerResult) {
		answered++
		for _, h := range hashes {
			led := ledgers[h]
			if av, ok := res.answers[h]; ok {
				if av.Cached {
					if led.positive == nil || res.priority < led.positivePriority {
						answer := av
						led.positive = &answer
						led.positivePriority = res.priority
						led.positiveProviderID = res.providerID
					}
				} else {
					led.negatives++
				}
				continue
			}
			if errors.Is(res.err, ErrDebridRateLimited) {
				led.rateLimited++
			} else {
				led.noAnswer++
			}
		}
	}
loop:
	for i := 0; i < len(providers); i++ {
		select {
		case res := <-results:
			collect(res)
		case <-budgetCtx.Done():
			break loop
		}
	}
	// A provider that never settled is a no-answer, never a negative.
	for i := answered; i < len(providers); i++ {
		for _, h := range hashes {
			ledgers[h].noAnswer++
		}
	}

	for i, idx := range indexes {
		c := &candidates[idx]
		led := ledgers[hashes[i]]
		switch {
		case led.positive != nil:
			c.DebridStatus = DebridStatusCached
			c.Delivery = DeliveryDebrid
			if provider := providerByID[led.positiveProviderID]; provider != nil {
				c.DebridProviderID = provider.ID()
				c.DebridProviderName = provider.Name()
				c.DebridProviderKind = provider.Kind()
			}
		case led.negatives == len(providers) && led.negatives > 0:
			c.DebridStatus = DebridStatusNotCached
		case led.rateLimited > 0 && led.noAnswer == 0 && led.negatives == 0:
			c.DebridStatus = DebridStatusRateLimited
		default:
			c.DebridStatus = DebridStatusUnknown
		}
	}
	d.annotateCloudStatus(ctx, candidates)
	return candidates
}

// annotateCloudStatus adds the live cloud-job state for already-selected candidates.
func (d *DebridService) annotateCloudStatus(ctx context.Context, candidates []StreamCandidate) {
	d.mu.RLock()
	jobs := d.cloudJobs
	d.mu.RUnlock()
	if jobs == nil {
		return
	}
	for i := range candidates {
		if candidates[i].Tier != TierExternal {
			continue
		}
		h := strings.ToLower(strings.TrimSpace(candidates[i].InfoHash))
		if len(h) != 40 {
			continue
		}
		job, ok, err := jobs.FindActiveByHash(ctx, h)
		if err != nil || !ok {
			continue
		}
		candidates[i].DebridCloudStatus = job.Status
		candidates[i].DebridCloudProgressPct = job.ProgressPercent
	}
}

// lookupAvailability returns per-hash answers with provenance. When force is true the cached
// reads are skipped (the provider is asked for every hash) while fresh answers are still
// written back to the memory and SQLite caches.
func (d *DebridService) lookupAvailability(ctx context.Context, p DebridProvider, hashes []string, force bool) (map[string]DebridAnswer, error) {
	out := make(map[string]DebridAnswer, len(hashes))
	missing := make([]string, 0, len(hashes))
	now := time.Now()
	metrics := d.metrics
	d.mu.RLock()
	for _, h := range hashes {
		if !force {
			if entry, ok := d.mem[p.ID()+"|"+h+"|t"]; ok && entry.expiresAt.After(now) {
				out[h] = DebridAnswer{
					Cached: entry.available, Files: entry.files, Source: "memory",
					CheckedAt: entry.expiresAt.Add(-10 * time.Minute),
				}
				if metrics != nil {
					metrics.RecordAvailability(p.ID(), "memory", entry.available, nil)
				}
				continue
			}
		}
		missing = append(missing, h)
	}
	cache := d.cache
	d.mu.RUnlock()
	if !force {
		for _, h := range missing {
			if cache == nil {
				break
			}
			if rec, ok, err := cache.Get(ctx, p.ID(), h, -1); err == nil && ok {
				out[h] = DebridAnswer{
					Cached: rec.Available, Source: "sqlite",
					CheckedAt: time.Unix(rec.CheckedAt, 0).UTC(),
				}
				if metrics != nil {
					metrics.RecordAvailability(p.ID(), "sqlite", rec.Available, nil)
				}
			}
		}
	}
	pending := make([]string, 0, len(missing))
	for _, h := range missing {
		if _, ok := out[h]; !ok {
			pending = append(pending, h)
		}
	}
	if len(pending) > 0 {
		fresh, err := p.CheckAvailability(ctx, pending)
		if metrics != nil {
			for h := range fresh {
				metrics.RecordAvailability(p.ID(), "provider", fresh[h].Cached, nil)
			}
			if err != nil {
				metrics.RecordAvailability(p.ID(), "provider", false, err)
			}
		}
		if err != nil && len(fresh) == 0 {
			return out, err
		}
		d.mu.Lock()
		for h, av := range fresh {
			out[h] = DebridAnswer{Cached: av.Cached, Files: av.Files, Source: "provider", CheckedAt: now}
			d.mem[p.ID()+"|"+h+"|t"] = debridMemEntry{available: av.Cached, files: av.Files, expiresAt: now.Add(10 * time.Minute)}
		}
		d.mu.Unlock()
		if cache != nil {
			for h, av := range fresh {
				var size uint64
				if len(av.Files) > 0 {
					size = av.Files[0].SizeBytes
				}
				_ = cache.Put(ctx, library.DebridAvailabilityRecord{
					ProviderID: p.ID(), InfoHash: h, FileIndex: -1,
					Available: av.Cached, SizeBytes: size,
					CheckedAt: now.Unix(), ExpiresAt: now.Add(30 * time.Minute).Unix(),
				})
			}
		}
	}
	return out, nil
}

// CheckProviderAnswers asks exactly one configured provider and returns per-hash answers with
// provenance. force bypasses the memory/SQLite reads (UI M33 explicit refresh).
func (d *DebridService) CheckProviderAnswers(ctx context.Context, providerID string, hashes []string, force bool) (map[string]DebridAnswer, error) {
	if d == nil {
		return nil, ErrDebridUnavailable
	}
	d.mu.RLock()
	reg := d.registry
	d.mu.RUnlock()
	if reg == nil || reg.Empty() {
		return nil, ErrDebridUnavailable
	}
	providerID = strings.TrimSpace(providerID)
	var provider DebridProvider
	for _, p := range reg.Providers() {
		if p.ID() == providerID {
			provider = p
			break
		}
	}
	if provider == nil {
		return nil, fmt.Errorf("debrid provider %q is not configured", providerID)
	}
	if !provider.SupportsInstantCheck() {
		return nil, errors.New("this Debrid provider does not support instant availability checks")
	}
	cleaned := make([]string, 0, len(hashes))
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if len(h) == 40 {
			cleaned = append(cleaned, h)
		}
	}
	if len(cleaned) == 0 {
		return map[string]DebridAnswer{}, nil
	}
	return d.lookupAvailability(ctx, provider, cleaned, force)
}

// CheckableProviders returns the instant-check-capable providers in priority order (the same
// set Enrich uses). The app layer derives the UI plan from this list.
func (d *DebridService) CheckableProviders() []DebridProvider {
	return d.providers()
}

// CheckProviderAvailability asks exactly one configured provider for instant-cache
// answers, reusing the in-memory and SQLite availability caches. It never contacts a
// provider other than the one named; UI M32 uses it as the pre-flight probe.
func (d *DebridService) CheckProviderAvailability(ctx context.Context, providerID string, hashes []string) (map[string]DebridAvailability, error) {
	answers, err := d.CheckProviderAnswers(ctx, providerID, hashes, false)
	out := make(map[string]DebridAvailability, len(answers))
	for h, av := range answers {
		out[h] = DebridAvailability{Cached: av.Cached, Files: av.Files}
	}
	return out, err
}

// fileInAlbumSelection reports whether index belongs to the candidate's selective
// album file set (UI M53/M27). Candidates without a set — an ordinary single-album
// torrent — always pass.
func fileInAlbumSelection(candidate StreamCandidate, index int) bool {
	if len(candidate.AllowedFileIndices) == 0 {
		return true
	}
	for _, allowed := range candidate.AllowedFileIndices {
		if int(allowed) == index {
			return true
		}
	}
	return false
}

// OpenCandidate executes the Debrid handoff for a candidate: inspect, exact-file match,
// provider link mint, and OpenDebridPublicStream.
func (d *DebridService) OpenCandidate(ctx context.Context, candidate StreamCandidate, track metadata.TrackMeta, quality string) (OpenCandidateResult, error) {
	d.mu.RLock()
	bridge := d.bridge
	reg := d.registry
	cache := d.links[candidate.CandidateID]
	d.mu.RUnlock()
	if bridge == nil {
		return OpenCandidateResult{}, errors.New("external torrent bridge is not configured")
	}
	if reg == nil || reg.Empty() {
		return OpenCandidateResult{}, errors.New("no debrid provider is configured")
	}
	var provider DebridProvider
	providers := reg.Providers()
	for _, p := range providers {
		if candidate.DebridProviderID == "" || p.ID() == candidate.DebridProviderID {
			provider = p
			break
		}
	}
	if provider == nil {
		return OpenCandidateResult{}, ErrDebridUnavailable
	}
	if !provider.SupportsPerFileLink() {
		return OpenCandidateResult{}, ErrDebridNoCache
	}

	infoHash := strings.ToLower(strings.TrimSpace(candidate.InfoHash))
	if len(infoHash) != 40 {
		return OpenCandidateResult{}, errors.New("debrid handoff requires a v1 info hash")
	}
	magnet := strings.TrimSpace(candidate.MagnetURI)
	if magnet == "" {
		magnet = buildHybridMagnetURI(infoHash, candidate.InfoHashV2Hex, candidate.ReleaseTitle, candidate.Trackers)
	}

	// A ready cloud job exists for this content: it owns the provider-side
	// torrent and its file selection. A queued/downloading job fails closed
	// before any inspect, so a mapped source never blocks for 20 seconds.
	var cloudJob library.DebridCloudJob
	var hasCloudJob bool
	d.mu.RLock()
	cloudJobs := d.cloudJobs
	d.mu.RUnlock()
	if cloudJobs != nil {
		job, ok, jobErr := cloudJobs.FindActiveByHash(ctx, infoHash)
		if jobErr == nil && ok {
			cloudJob, hasCloudJob = job, true
			if job.ProviderID != provider.ID() {
				if p := registryProviderByID(reg, job.ProviderID); p != nil {
					provider = p
				}
			}
			switch job.Status {
			case library.DebridCloudQueued, library.DebridCloudDownloading:
				return OpenCandidateResult{}, &DebridCloudPendingError{
					JobID: job.JobID, Status: job.Status, ProgressPercent: job.ProgressPercent,
				}
			}
		}
	}

	inspectAndMatch := func() (TrackMatchResult, string, error) {
		inspectCtx, inspectCancel := context.WithTimeout(ctx, 25*time.Second)
		inspect, err := bridge.InspectExternalTorrent(inspectCtx, &pbv1.InspectExternalTorrentRequest{
			MagnetUri: magnet, InfoHash: infoHash, Trackers: candidate.Trackers, TimeoutMs: 20000,
		})
		inspectCancel()
		if err != nil {
			return TrackMatchResult{}, "", fmt.Errorf("inspect debrid source: %w", err)
		}
		// M14: record the inspect echo with its origin before any matching failure
		// can return. The observation batch is deduplicated per flow by the recorder.
		observedHash := infoHash
		if h := normalizeInfoHash(inspect.GetInfoHash()); h != "" {
			observedHash = h
		}
		recordInspectTrackers(ctx, observedHash, inspect.GetTrackers())
		match, _, err := d.matcher.MatchDetailed(inspect.GetFiles(), track, normalizeQuality(quality), 3)
		if err != nil {
			return TrackMatchResult{}, inspect.GetTorrentName(), fmt.Errorf("match debrid file: %w", err)
		}
		return match, inspect.GetTorrentName(), nil
	}

	// UI M32 fast path: a candidate that carries a complete file hint (the
	// synthetic mapping source, or an album-source candidate inspected during
	// resolution) skips the inspect. The size check below falls back once when
	// the hint is stale or wrong.
	var match TrackMatchResult
	var torrentName string
	usedHint := false
	if candidate.FileIndex != nil && *candidate.FileIndex >= 0 &&
		strings.TrimSpace(candidate.FileName) != "" && candidate.SizeBytes > 0 &&
		fileInAlbumSelection(candidate, int(*candidate.FileIndex)) {
		match = TrackMatchResult{FileIndex: *candidate.FileIndex, Path: candidate.FileName, SizeBytes: candidate.SizeBytes}
		usedHint = true
	} else {
		m, name, err := inspectAndMatch()
		if err != nil {
			d.markContentUnavailable(ctx, provider.ID(), infoHash, "inspect_failed")
			return OpenCandidateResult{}, err
		}
		match, torrentName = m, name
	}

	mintLink := func(m TrackMatchResult) (DebridLink, error) {
		if hasCloudJob && cloudJob.Status == library.DebridCloudReady {
			return d.resolveCloudLink(ctx, provider, cloudJob, m)
		}
		if cache.link.URL != "" && cache.expiresAt.After(time.Now()) && strings.EqualFold(cache.providerID, provider.ID()) {
			return cache.link, nil
		}
		link, err := provider.ResolveLink(ctx, DebridLinkRequest{
			InfoHashV1: infoHash,
			InfoHashV2: candidate.InfoHashV2Hex,
			MagnetURI:  magnet,
			FilePath:   m.Path,
			SizeBytes:  m.SizeBytes,
			FileIndex:  m.FileIndex,
		})
		if err != nil {
			return DebridLink{}, err
		}
		d.mu.Lock()
		d.links[candidate.CandidateID] = debridLinkEntry{link: link, providerID: provider.ID(), expiresAt: time.Now().Add(5 * time.Minute)}
		d.mu.Unlock()
		return link, nil
	}

	link, err := mintLink(match)
	if err != nil && usedHint {
		if m, name, ierr := inspectAndMatch(); ierr == nil {
			match, torrentName, usedHint = m, name, false
			link, err = mintLink(match)
		}
	}
	if err != nil {
		if errors.Is(err, ErrDebridNoCache) || errors.Is(err, ErrDebridCloudNotFound) {
			d.markContentUnavailable(ctx, provider.ID(), infoHash, "provider_no_cache")
		}
		return OpenCandidateResult{}, err
	}
	if link.SizeBytes == 0 {
		link.SizeBytes = match.SizeBytes
	}
	if link.SizeBytes == 0 {
		return OpenCandidateResult{}, ErrDebridCloudSizeUnknown
	}
	if match.SizeBytes > 0 && link.SizeBytes != match.SizeBytes {
		if usedHint {
			// The cached link was minted from the stale hint; drop it before the
			// fallback re-mints from the inspected match.
			d.mu.Lock()
			delete(d.links, candidate.CandidateID)
			d.mu.Unlock()
			if m, name, ierr := inspectAndMatch(); ierr == nil {
				match, torrentName, usedHint = m, name, false
				link, err = mintLink(match)
			}
		}
		if err != nil {
			return OpenCandidateResult{}, err
		}
		if link.SizeBytes == 0 {
			link.SizeBytes = match.SizeBytes
		}
		if match.SizeBytes > 0 && link.SizeBytes != match.SizeBytes {
			return OpenCandidateResult{}, errors.New("provider link size does not match the torrent file")
		}
	}
	if strings.TrimSpace(link.URL) == "" {
		return OpenCandidateResult{}, ErrDebridUnavailable
	}
	if err := validateDebridLinkURL(link.URL); err != nil {
		return OpenCandidateResult{}, err
	}
	// UI M58: for a discography candidate the album's selective file set is
	// authoritative. Never open, cache, or promote a file outside it, even when a
	// stale hint or a provider fallback produced a different match.
	if !fileInAlbumSelection(candidate, int(match.FileIndex)) {
		d.markContentUnavailable(ctx, provider.ID(), infoHash, "album_scope_mismatch")
		return OpenCandidateResult{}, fmt.Errorf("%w: file %d", ErrDebridFileOutsideAlbum, match.FileIndex)
	}

	debridBridge, ok := bridge.(DebridStreamBridge)
	if !ok || !debridBridge.SupportsDebridStreams() {
		return OpenCandidateResult{}, errors.New("peerpolisd does not support Debrid handoff")
	}
	openResp, err := debridBridge.OpenDebridPublicStream(ctx, &pbv1.OpenDebridPublicStreamRequest{
		InfoHash:    infoHash,
		MagnetUri:   magnet,
		Trackers:    candidate.Trackers,
		FileIndex:   match.FileIndex,
		FilePath:    match.Path,
		SizeBytes:   match.SizeBytes,
		HttpsUrl:    link.URL,
		MimeType:    link.MimeType,
		HttpHeaders: link.Headers,
		Provenance:  provenanceHintForCandidate(candidate),
	})
	if err != nil {
		if errors.Is(err, ErrDebridNoCache) {
			d.markContentUnavailable(ctx, provider.ID(), infoHash, "provider_no_cache")
		}
		return OpenCandidateResult{}, err
	}
	if d.metrics != nil {
		d.metrics.RecordStreamOpened(provider.ID(), openResp.GetTransferId(), openResp.GetSizeBytes())
	}
	if hasCloudJob && cloudJobs != nil {
		if store, ok := cloudJobs.(interface {
			AddOpenTransfer(ctx context.Context, jobID, transferID string) error
		}); ok {
			_ = store.AddOpenTransfer(ctx, cloudJob.JobID, openResp.GetTransferId())
		}
	}

	out := candidate
	out.Tier = TierExternal
	out.Delivery = DeliveryDebrid
	out.AvailabilityTier = metadata.AvailabilityExternal
	out.Visibility = "PUBLIC_OPEN"
	out.StreamURL = openResp.GetStreamUrl()
	out.InfoHash = strings.ToLower(strings.TrimSpace(openResp.GetInfoHash()))
	if out.InfoHash == "" {
		out.InfoHash = infoHash
	}
	idx := openResp.GetFileIndex()
	out.FileIndex = &idx
	out.FileName = match.Path
	out.SizeBytes = openResp.GetSizeBytes()
	if out.SizeBytes == 0 {
		out.SizeBytes = match.SizeBytes
	}
	out.MimeType = openResp.GetMimeType()
	out.Complete = true
	out.DebridProviderID = provider.ID()
	out.DebridProviderName = provider.Name()
	out.DebridProviderKind = provider.Kind()
	out.HTTPSURL = ""
	out.HTTPHeaders = nil
	// The resolver passes the request-local merged list in this candidate copy.
	// Restore the source-only list (when supplied) so managed URLs never reach
	// the returned ABI payload.
	if sourceTrackers, ok := debridSourceTrackersFromContext(ctx); ok {
		out.Trackers = sourceTrackers
	}
	if stats := openResp.GetSwarmStats(); stats != nil {
		out.Seeders = int(stats.GetSeeders())
		out.Leechers = int(stats.GetLeechers())
		out.ActivePeers = int(stats.GetPeers())
	}
	d.recordFileHint(ctx, provider.ID(), infoHash, candidate.InfoHashV2Hex, track, match)
	return OpenCandidateResult{Candidate: out, TorrentName: torrentName, MatchedFilePath: match.Path, MatchedScore: match.Score}, nil
}

// DebridContentRecorder receives non-secret mapping hints learned during playback.
// The app implementation persists them in the UI M32 content mapping; resolver-only
// tests leave it nil.
type DebridContentRecorder interface {
	RecordDebridFileHint(ctx context.Context, hint library.DebridFileHint) error
	MarkDebridContentUnavailable(ctx context.Context, providerID, infoHash, reason string) error
}

// SetContentRecorder attaches the optional mapping recorder.
func (d *DebridService) SetContentRecorder(rec DebridContentRecorder) {
	d.mu.Lock()
	d.recorder = rec
	d.mu.Unlock()
}

func (d *DebridService) contentRecorder() DebridContentRecorder {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.recorder
}

func (d *DebridService) recordFileHint(ctx context.Context, providerID, infoHash, infoHashV2 string, track metadata.TrackMeta, match TrackMatchResult) {
	rec := d.contentRecorder()
	if rec == nil {
		return
	}
	_ = rec.RecordDebridFileHint(ctx, library.DebridFileHint{
		ProviderID: providerID, InfoHash: infoHash, InfoHashV2: infoHashV2,
		TrackKey:      library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title),
		RecordingMBID: track.RecordingMBID, Title: track.Title, ArtistName: track.ArtistName,
		AlbumTitle: track.AlbumTitle, FileIndex: match.FileIndex, FilePath: match.Path,
		SizeBytes: match.SizeBytes,
	})
}

func (d *DebridService) markContentUnavailable(ctx context.Context, providerID, infoHash, reason string) {
	rec := d.contentRecorder()
	if rec == nil {
		return
	}
	_ = rec.MarkDebridContentUnavailable(ctx, providerID, infoHash, reason)
}

// registryProviderByID finds a provider in the registry by id.
func registryProviderByID(reg *DebridProviderRegistry, providerID string) DebridProvider {
	if reg == nil {
		return nil
	}
	for _, p := range reg.Providers() {
		if p.ID() == providerID {
			return p
		}
	}
	return nil
}

// resolveCloudLink mints a per-file link from a ready cloud job.
func (d *DebridService) resolveCloudLink(ctx context.Context, provider DebridProvider, job library.DebridCloudJob, match TrackMatchResult) (DebridLink, error) {
	cp, ok := DebridCloudProviderFor(provider)
	if !ok {
		return DebridLink{}, ErrDebridCloudUnsupported
	}
	selected, ok := findSelectedFile(job.SelectedFiles, match)
	if !ok {
		return DebridLink{}, &DebridCloudFileUnavailableError{JobID: job.JobID, Title: match.Path}
	}
	links, err := cp.ResolveCloudFileLinks(ctx, CloudFileLinkRequest{
		Ref: CloudTorrentRef{
			ProviderID: job.ProviderID, TorrentID: job.RemoteTorrentID, InfoHash: job.InfoHash,
			AudioFiles: cloudFilesToEntries(job.SelectedFiles),
		},
		Files: []DebridFileEntry{selected},
	})
	if err != nil {
		return DebridLink{}, err
	}
	if len(links) != 1 || links[0].FileIndex != match.FileIndex {
		return DebridLink{}, ErrDebridCloudFileUnmapped
	}
	link := links[0]
	if err := validateDebridLinkURL(link.URL); err != nil {
		return DebridLink{}, err
	}
	size := link.SizeBytes
	if size == 0 {
		size = match.SizeBytes
	}
	return DebridLink{URL: link.URL, Headers: link.Headers, SizeBytes: size, MimeType: link.MimeType}, nil
}

func findSelectedFile(files []library.DebridCloudFile, match TrackMatchResult) (DebridFileEntry, bool) {
	for _, f := range files {
		if f.Index == match.FileIndex {
			return DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes}, true
		}
	}
	for _, f := range files {
		if normalizedBasename(f.Path) == normalizedBasename(match.Path) &&
			(f.SizeBytes == 0 || match.SizeBytes == 0 || f.SizeBytes == match.SizeBytes) {
			return DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.SizeBytes}, true
		}
	}
	return DebridFileEntry{}, false
}
