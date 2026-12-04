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

// Enrich annotates Tier 4 candidates with instant-cache status. It never mints links and
// respects a 2.5s aggregate budget with 1.5s per provider.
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
		answers    map[string]DebridAvailability
	}
	results := make(chan providerResult, len(providers))
	for _, p := range providers {
		go func(p DebridProvider) {
			callCtx, callCancel := context.WithTimeout(budgetCtx, 1500*time.Millisecond)
			defer callCancel()
			answers, err := d.availability(callCtx, p, hashes)
			if err != nil {
				answers = nil
			}
			results <- providerResult{providerID: p.ID(), priority: p.Priority(), answers: answers}
		}(p)
	}

	providerByID := make(map[string]DebridProvider, len(providers))
	for _, p := range providers {
		providerByID[p.ID()] = p
	}
	answered := make(map[string]DebridAvailability)
	answeredProvider := make(map[string]string)
	bestPriority := make(map[string]int)
	for i := 0; i < len(providers); i++ {
		var res providerResult
		select {
		case res = <-results:
		case <-budgetCtx.Done():
			i = len(providers)
			continue
		}
		if res.answers == nil {
			continue
		}
		for h, av := range res.answers {
			if !av.Cached {
				continue
			}
			if prev, ok := bestPriority[h]; ok && prev <= res.priority {
				continue
			}
			answered[h] = av
			bestPriority[h] = res.priority
			answeredProvider[h] = res.providerID
		}
	}

	for i, idx := range indexes {
		c := &candidates[idx]
		if _, ok := answered[hashes[i]]; !ok {
			c.DebridStatus = DebridStatusNotCached
			continue
		}
		c.DebridStatus = DebridStatusCached
		c.Delivery = DeliveryDebrid
		if provider := providerByID[answeredProvider[hashes[i]]]; provider != nil {
			c.DebridProviderID = provider.ID()
			c.DebridProviderName = provider.Name()
			c.DebridProviderKind = provider.Kind()
		}
	}
	return candidates
}

func (d *DebridService) availability(ctx context.Context, p DebridProvider, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	missing := make([]string, 0, len(hashes))
	now := time.Now()
	d.mu.RLock()
	for _, h := range hashes {
		if entry, ok := d.mem[p.ID()+"|"+h+"|t"]; ok && entry.expiresAt.After(now) {
			out[h] = DebridAvailability{Cached: entry.available, Files: entry.files}
			continue
		}
		missing = append(missing, h)
	}
	cache := d.cache
	d.mu.RUnlock()
	for _, h := range missing {
		if cache == nil {
			break
		}
		if rec, ok, err := cache.Get(ctx, p.ID(), h, -1); err == nil && ok {
			out[h] = DebridAvailability{Cached: rec.Available}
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
		if err != nil && len(fresh) == 0 {
			return out, err
		}
		d.mu.Lock()
		for h, av := range fresh {
			out[h] = av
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

	inspectCtx, inspectCancel := context.WithTimeout(ctx, 25*time.Second)
	inspect, err := bridge.InspectExternalTorrent(inspectCtx, &pbv1.InspectExternalTorrentRequest{
		MagnetUri: magnet, InfoHash: infoHash, Trackers: candidate.Trackers, TimeoutMs: 20000,
	})
	inspectCancel()
	if err != nil {
		return OpenCandidateResult{}, fmt.Errorf("inspect debrid source: %w", err)
	}
	// M14: record the inspect echo with its origin before any matching failure can
	// return. The observation batch is deduplicated per flow by the recorder.
	observedHash := infoHash
	if h := normalizeInfoHash(inspect.GetInfoHash()); h != "" {
		observedHash = h
	}
	recordInspectTrackers(ctx, observedHash, inspect.GetTrackers())
	match, _, err := d.matcher.MatchDetailed(inspect.GetFiles(), track, normalizeQuality(quality), 3)
	if err != nil {
		return OpenCandidateResult{}, fmt.Errorf("match debrid file: %w", err)
	}

	var link DebridLink
	if cache.link.URL != "" && cache.expiresAt.After(time.Now()) && strings.EqualFold(cache.providerID, provider.ID()) {
		link = cache.link
	} else {
		link, err = provider.ResolveLink(ctx, DebridLinkRequest{
			InfoHashV1: infoHash,
			InfoHashV2: candidate.InfoHashV2Hex,
			MagnetURI:  magnet,
			FilePath:   match.Path,
			SizeBytes:  match.SizeBytes,
			FileIndex:  match.FileIndex,
		})
		if err != nil {
			return OpenCandidateResult{}, err
		}
		if link.SizeBytes > 0 && match.SizeBytes > 0 && link.SizeBytes != match.SizeBytes {
			return OpenCandidateResult{}, errors.New("provider link size does not match the torrent file")
		}
		d.mu.Lock()
		d.links[candidate.CandidateID] = debridLinkEntry{link: link, providerID: provider.ID(), expiresAt: time.Now().Add(5 * time.Minute)}
		d.mu.Unlock()
	}
	if strings.TrimSpace(link.URL) == "" {
		return OpenCandidateResult{}, ErrDebridUnavailable
	}
	if err := validateDebridLinkURL(link.URL); err != nil {
		return OpenCandidateResult{}, err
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
	})
	if err != nil {
		return OpenCandidateResult{}, err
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
	return OpenCandidateResult{Candidate: out, TorrentName: inspect.GetTorrentName(), MatchedFilePath: match.Path, MatchedScore: match.Score}, nil
}
