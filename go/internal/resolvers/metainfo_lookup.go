package resolvers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// UI M26.7 bounded infohash → metainfo lookup.
//
// The lookup only uses sources the user already configured: the dual-use
// hash-named metadata folder, the client's auto-cache, and enabled Torznab
// indexers via the existing provider loader. Every returned blob has been
// parsed and verified against the requested v1 info hash. Local audit
// categories must never be forwarded to the daemon; callers map them to
// METAINFO_UNAVAILABLE.
const (
	MetaInfoLookupOwnerTimeout     = 15 * time.Second
	MetaInfoLookupRequesterTimeout = 10 * time.Second

	metaInfoLookupProviderTimeout        = 7 * time.Second
	metaInfoLookupDownloadTimeout        = 3 * time.Second
	metaInfoLookupMaxProviders           = 2
	metaInfoLookupMaxCandidates          = 2
	metaInfoLookupProviderInterval       = 2 * time.Second
	metaInfoLookupGlobalRequestsPerMin   = 20
	metaInfoLookupNegativeMaxEntries     = 256
	metaInfoLookupNegativeNoMatchTTL     = 10 * time.Minute
	metaInfoLookupNegativeRateLimitTTL   = 2 * time.Minute
	metaInfoLookupNegativeFetchFailTTL   = 5 * time.Minute
	metaInfoLookupNegativeMismatchTTL    = 30 * time.Minute
	metaInfoLookupNegativeUnavailableTTL = 2 * time.Minute
)

// Local lookup audit categories (debug-log only, never sent to peerpolisd).
const (
	MetaInfoCategoryMatch            = "MATCH"
	MetaInfoCategoryNoMatch          = "NO_MATCH"
	MetaInfoCategoryIndexerDisabled  = "INDEXER_DISABLED"
	MetaInfoCategoryRateLimited      = "RATE_LIMITED"
	MetaInfoCategoryMismatch         = "MISMATCH"
	MetaInfoCategoryTooLarge         = "TOO_LARGE"
	MetaInfoCategoryFetchFailed      = "FETCH_FAILED"
	MetaInfoCategoryTimeout          = "TIMEOUT"
	MetaInfoCategoryInvalidHash      = "INVALID_HASH"
	MetaInfoCategoryProviderDisabled = "PROVIDER_UNAVAILABLE"
)

// InfoHashCandidate is one indexer result whose advertised infohash matched.
type InfoHashCandidate struct {
	DownloadURL  string
	ReleaseTitle string
}

// InfoHashSearchResult reports the matching candidates and how many Torznab
// queries were spent (used for the lookup's global request budget).
type InfoHashSearchResult struct {
	Candidates []InfoHashCandidate
	Queries    int
}

// InfoHashSearchProvider is implemented by providers that can express an
// infohash query. Only the Torznab resolver implements it today.
type InfoHashSearchProvider interface {
	SearchInfoHash(ctx context.Context, infoHash, titleHint string) (InfoHashSearchResult, error)
}

// MetaInfoLookupRequest describes one indexer lookup. Callers resolve the
// setting/offline gate; the lookup only sees the resulting boolean.
type MetaInfoLookupRequest struct {
	InfoHash         string
	TitleHint        string
	OriginProviderID string
}

// MetaInfoResult is the outcome of one lookup. Bytes is non-nil only for
// MetaInfoCategoryMatch; Category is always a local audit code.
type MetaInfoResult struct {
	Bytes    []byte
	Origin   string
	Category string
}

type metaInfoNegativeEntry struct {
	category string
	until    time.Time
}

type metaInfoLookupCall struct {
	done   chan struct{}
	result MetaInfoResult
}

// MetaInfoLookup owns the local read chain and the bounded indexer probe.
type MetaInfoLookup struct {
	cache  *MetaInfoCache
	loader ExternalProviderLoader
	logger *slog.Logger
	now    func() time.Time
	client *http.Client

	mu           sync.Mutex
	negative     map[string]metaInfoNegativeEntry
	lastProvider map[string]time.Time
	window       []time.Time
	inflight     map[string]*metaInfoLookupCall
}

// NewMetaInfoLookup constructs a lookup. cache and loader may be nil for tests.
func NewMetaInfoLookup(cache *MetaInfoCache, loader ExternalProviderLoader, logger *slog.Logger) *MetaInfoLookup {
	if logger == nil {
		logger = slog.Default()
	}
	if cache == nil {
		cache = NewMetaInfoCache("")
	}
	return &MetaInfoLookup{
		cache:        cache,
		loader:       loader,
		logger:       logger,
		now:          func() time.Time { return time.Now().UTC() },
		client:       &http.Client{Timeout: metaInfoLookupDownloadTimeout},
		negative:     make(map[string]metaInfoNegativeEntry),
		lastProvider: make(map[string]time.Time),
		inflight:     make(map[string]*metaInfoLookupCall),
	}
}

// WithClock overrides the clock for deterministic tests.
func (l *MetaInfoLookup) WithClock(fn func() time.Time) *MetaInfoLookup {
	if l != nil && fn != nil {
		l.now = fn
	}
	return l
}

// Cache exposes the content-addressed store for callers that verify their own
// blobs (user file, event metainfo).
func (l *MetaInfoLookup) Cache() *MetaInfoCache {
	if l == nil {
		return nil
	}
	return l.cache
}

// ResolveLocal returns verified bytes from the hash-named folder then the
// cache. A folder hit is written through to the cache. The folder path is
// never logged or returned.
func (l *MetaInfoLookup) ResolveLocal(infoHash, dir string) []byte {
	if l == nil {
		return nil
	}
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return nil
	}
	if folder := strings.TrimSpace(dir); folder != "" {
		filePath := filepath.Join(folder, hash+".torrent")
		if info, lstatErr := os.Lstat(filePath); lstatErr == nil &&
			info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= MetaInfoCacheMaxEntryBytes {
			if raw, readErr := os.ReadFile(filePath); readErr == nil &&
				len(raw) > 0 && len(raw) <= MetaInfoCacheMaxEntryBytes {
				if _, _, verr := VerifyTorrentMetainfo(raw, hash); verr == nil {
					l.cache.Put(raw, hash)
					return raw
				}
			}
		}
	}
	return l.cache.Get(hash)
}

// HasEnabledIndexers reports whether at least one enabled provider implements
// the hash-search surface.
func (l *MetaInfoLookup) HasEnabledIndexers(ctx context.Context) bool {
	if l == nil || l.loader == nil {
		return false
	}
	providers, err := l.loader.LoadExternalResolvers(ctx)
	if err != nil {
		return false
	}
	for _, provider := range providers {
		if provider == nil || provider.Kind() != ProviderKindTorznab {
			continue
		}
		if _, ok := provider.(InfoHashSearchProvider); ok {
			return true
		}
	}
	return false
}

// LookupIndexers runs the bounded indexer probe for one hash. It is
// single-flighted per hash and never returns unverified bytes.
func (l *MetaInfoLookup) LookupIndexers(ctx context.Context, req MetaInfoLookupRequest) MetaInfoResult {
	if l == nil {
		return MetaInfoResult{Category: MetaInfoCategoryIndexerDisabled}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	hash := normalizeInfoHash(req.InfoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return MetaInfoResult{Category: MetaInfoCategoryInvalidHash}
	}
	if cached := l.cache.Get(hash); cached != nil {
		return MetaInfoResult{Bytes: cached, Origin: "cache", Category: MetaInfoCategoryMatch}
	}
	if category, ok := l.negativeGet(hash); ok {
		return MetaInfoResult{Category: category}
	}

	l.mu.Lock()
	if call, ok := l.inflight[hash]; ok {
		l.mu.Unlock()
		select {
		case <-call.done:
			return call.result
		case <-ctx.Done():
			return MetaInfoResult{Category: MetaInfoCategoryTimeout}
		}
	}
	call := &metaInfoLookupCall{done: make(chan struct{})}
	l.inflight[hash] = call
	l.mu.Unlock()

	result := l.executeIndexerLookup(ctx, hash, req)

	l.mu.Lock()
	call.result = result
	close(call.done)
	delete(l.inflight, hash)
	l.mu.Unlock()
	return result
}

func (l *MetaInfoLookup) executeIndexerLookup(ctx context.Context, hash string, req MetaInfoLookupRequest) MetaInfoResult {
	if l.loader == nil {
		return MetaInfoResult{Category: MetaInfoCategoryIndexerDisabled}
	}
	resolvers, err := l.loader.LoadExternalResolvers(ctx)
	if err != nil {
		l.log().Debug("metainfo lookup provider load failed", "error", err)
		return MetaInfoResult{Category: MetaInfoCategoryFetchFailed}
	}
	originID := strings.TrimSpace(req.OriginProviderID)
	var originProvider InfoHashSearchProvider
	others := make([]InfoHashSearchProvider, 0, metaInfoLookupMaxProviders)
	otherIDs := make([]string, 0, metaInfoLookupMaxProviders)
	for _, provider := range resolvers {
		if provider == nil || provider.Kind() != ProviderKindTorznab {
			continue
		}
		searchProvider, ok := provider.(InfoHashSearchProvider)
		if !ok {
			continue
		}
		if originProvider == nil && originID != "" && provider.ID() == originID {
			originProvider = searchProvider
			continue
		}
		others = append(others, searchProvider)
		otherIDs = append(otherIDs, provider.ID())
	}
	candidates := others
	ids := otherIDs
	if originProvider != nil {
		candidates = append([]InfoHashSearchProvider{originProvider}, others...)
		ids = append([]string{originID}, otherIDs...)
	}
	if len(candidates) == 0 {
		return MetaInfoResult{Category: MetaInfoCategoryIndexerDisabled}
	}
	if len(candidates) > metaInfoLookupMaxProviders {
		candidates = candidates[:metaInfoLookupMaxProviders]
		ids = ids[:metaInfoLookupMaxProviders]
	}

	attempted := false
	rateLimited := false
	mismatched := false
	lastCategory := ""
	for index, provider := range candidates {
		if ctx.Err() != nil {
			lastCategory = MetaInfoCategoryTimeout
			break
		}
		providerID := ids[index]
		if !l.providerAllowed(providerID) || !l.takeRequests(1) {
			rateLimited = true
			continue
		}
		attempted = true
		providerCtx, cancel := context.WithTimeout(ctx, metaInfoLookupProviderTimeout)
		hint := ""
		if originID != "" && providerID == originID {
			hint = req.TitleHint
		}
		searchStart := l.now()
		result, searchErr := provider.SearchInfoHash(providerCtx, hash, hint)
		cancel()
		if result.Queries > 1 {
			l.takeRequests(result.Queries - 1)
		}
		if searchErr != nil {
			lastCategory = metaInfoCategoryForSearchError(searchErr)
			if lastCategory == MetaInfoCategoryRateLimited {
				rateLimited = true
			}
			l.log().Debug("metainfo indexer search failed",
				"provider_id", providerID,
				"category", lastCategory,
				"duration_ms", l.now().Sub(searchStart).Milliseconds(),
			)
			continue
		}
		for _, candidate := range result.Candidates {
			if len(candidate.DownloadURL) == 0 {
				continue
			}
			if !l.takeRequests(1) {
				rateLimited = true
				break
			}
			fetchCtx, fetchCancel := context.WithTimeout(ctx, metaInfoLookupDownloadTimeout)
			raw, fetchErr := FetchTorrentFileBytes(fetchCtx, l.client, candidate.DownloadURL)
			fetchCancel()
			if fetchErr != nil {
				lastCategory = MetaInfoCategoryFetchFailed
				l.log().Debug("metainfo candidate download failed",
					"provider_id", providerID,
					"category", lastCategory,
				)
				continue
			}
			v1, _, verifyErr := VerifyTorrentMetainfo(raw, hash)
			if verifyErr != nil {
				if errors.Is(verifyErr, ErrMetainfoTooLarge) {
					lastCategory = MetaInfoCategoryTooLarge
				} else if errors.Is(verifyErr, ErrMetainfoMismatch) {
					lastCategory = MetaInfoCategoryMismatch
					mismatched = true
				} else {
					lastCategory = MetaInfoCategoryFetchFailed
				}
				l.log().Debug("metainfo candidate rejected",
					"provider_id", providerID,
					"category", lastCategory,
				)
				continue
			}
			l.cache.Put(raw, v1)
			l.negativeDelete(hash)
			return MetaInfoResult{Bytes: raw, Origin: "indexer:" + providerID, Category: MetaInfoCategoryMatch}
		}
	}

	category := MetaInfoCategoryNoMatch
	switch {
	case !attempted && rateLimited:
		category = MetaInfoCategoryRateLimited
	case lastCategory != "":
		category = lastCategory
	case mismatched:
		category = MetaInfoCategoryMismatch
	}
	if category == MetaInfoCategoryMatch {
		category = MetaInfoCategoryNoMatch
	}
	l.negativePut(hash, category)
	return MetaInfoResult{Category: category}
}

func metaInfoCategoryForSearchError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return MetaInfoCategoryTimeout
	}
	var httpErr *ProviderHTTPError
	if errors.As(err, &httpErr) && (httpErr.Status == http.StatusTooManyRequests || httpErr.Status == http.StatusServiceUnavailable) {
		return MetaInfoCategoryRateLimited
	}
	return MetaInfoCategoryFetchFailed
}

// providerAllowed enforces the per-provider minimum interval without waiting.
func (l *MetaInfoLookup) providerAllowed(providerID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if last, ok := l.lastProvider[providerID]; ok && now.Sub(last) < metaInfoLookupProviderInterval {
		return false
	}
	l.lastProvider[providerID] = now
	return true
}

// takeRequests consumes n slots from the global sliding window, or returns
// false when the budget is exhausted (the caller skips the request).
func (l *MetaInfoLookup) takeRequests(n int) bool {
	if n <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-time.Minute)
	kept := l.window[:0]
	for _, at := range l.window {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	l.window = kept
	if len(l.window)+n > metaInfoLookupGlobalRequestsPerMin {
		return false
	}
	for i := 0; i < n; i++ {
		l.window = append(l.window, now)
	}
	return true
}

func (l *MetaInfoLookup) negativeGet(hash string) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.negative[hash]
	if !ok {
		return "", false
	}
	if !l.now().Before(entry.until) {
		delete(l.negative, hash)
		return "", false
	}
	return entry.category, true
}

func (l *MetaInfoLookup) negativePut(hash, category string) {
	ttl := metaInfoLookupNegativeTTL(category)
	if ttl <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.negative) >= metaInfoLookupNegativeMaxEntries {
		now := l.now()
		for key, entry := range l.negative {
			if !now.Before(entry.until) {
				delete(l.negative, key)
			}
		}
		if len(l.negative) >= metaInfoLookupNegativeMaxEntries {
			var oldestKey string
			var oldest time.Time
			for key, entry := range l.negative {
				if oldestKey == "" || entry.until.Before(oldest) {
					oldestKey, oldest = key, entry.until
				}
			}
			if oldestKey != "" {
				delete(l.negative, oldestKey)
			}
		}
	}
	l.negative[hash] = metaInfoNegativeEntry{category: category, until: l.now().Add(ttl)}
}

func (l *MetaInfoLookup) negativeDelete(hash string) {
	l.mu.Lock()
	delete(l.negative, hash)
	l.mu.Unlock()
}

func metaInfoLookupNegativeTTL(category string) time.Duration {
	switch category {
	case MetaInfoCategoryNoMatch:
		return metaInfoLookupNegativeNoMatchTTL
	case MetaInfoCategoryRateLimited, MetaInfoCategoryTimeout:
		return metaInfoLookupNegativeRateLimitTTL
	case MetaInfoCategoryMismatch:
		return metaInfoLookupNegativeMismatchTTL
	case MetaInfoCategoryFetchFailed, MetaInfoCategoryTooLarge:
		return metaInfoLookupNegativeFetchFailTTL
	case MetaInfoCategoryProviderDisabled:
		return metaInfoLookupNegativeUnavailableTTL
	default:
		return 0
	}
}

func (l *MetaInfoLookup) log() *slog.Logger {
	if l != nil && l.logger != nil {
		return l.logger
	}
	return slog.Default()
}
