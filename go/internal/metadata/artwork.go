package metadata

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// DefaultAccentHex is the fallback Spotify-inspired ambient accent color when artwork is unavailable.
const DefaultAccentHex = "#1DB954"

const (
	// artworkNegativeTTL bounds how long a permanent artwork miss (404/410 or
	// undecodable bytes) is remembered before retrying the network.
	artworkNegativeTTL = 24 * time.Hour
	// artworkFetchTimeout caps a single artwork download so one stalled CDN node
	// cannot hold a progressive worker slot for the full HTTP client timeout.
	artworkFetchTimeout = 6 * time.Second
	// maxArtworkNegativeEntries bounds the in-memory negative cache.
	maxArtworkNegativeEntries = 4096
)

// ErrArtworkNotFound is returned when artwork is known to be permanently
// missing (negative-cached 404/410 or invalid image bytes).
var ErrArtworkNotFound = errors.New("artwork not found")

// ArtworkStats reports disk usage for the local artwork cache directory.
type ArtworkStats struct {
	FileCount  int64 `json:"file_count"`
	TotalBytes int64 `json:"total_bytes"`
}

// ArtworkCache downloads artwork to disk and extracts pure-Go dominant ambient hex colors.
type ArtworkCache struct {
	dir    string
	client *RateLimitedHTTPClient

	accentMu    sync.RWMutex
	accentCache map[string]string

	fetchMu sync.Mutex
	locks   map[string]*sync.Mutex

	negMu     sync.Mutex
	negCache  map[string]time.Time
	metaCache *library.MetadataCache
}

// NewArtworkCache creates a disk-backed artwork cache in dir.
func NewArtworkCache(dir string, client *RateLimitedHTTPClient) *ArtworkCache {
	return &ArtworkCache{
		dir:         filepath.Clean(dir),
		client:      client,
		accentCache: make(map[string]string),
		locks:       make(map[string]*sync.Mutex),
		negCache:    make(map[string]time.Time),
	}
}

// WithNegativeCache attaches a persistent MetadataCache used to remember
// permanent artwork misses (UI M96). Returns the receiver for chaining.
func (a *ArtworkCache) WithNegativeCache(cache *library.MetadataCache) *ArtworkCache {
	if a == nil {
		return a
	}
	a.negMu.Lock()
	a.metaCache = cache
	a.negMu.Unlock()
	return a
}

// LookupCached checks the local artwork directory for rawURL without making any
// HTTP request. It returns the cached path and dominant accent color when present.
func (a *ArtworkCache) LookupCached(rawURL string) (localPath, accentHex string, ok bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", DefaultAccentHex, false
	}
	if a == nil || a.dir == "" {
		return "", DefaultAccentHex, false
	}
	key := hashKey(trimmed)
	existing := a.findExisting(key)
	if existing == "" {
		return "", DefaultAccentHex, false
	}
	return existing, a.ExtractAccentHexFromFile(existing), true
}

func (a *ArtworkCache) negativeCached(ctx context.Context, key string) bool {
	if a == nil {
		return false
	}
	now := time.Now()
	a.negMu.Lock()
	if expiresAt, ok := a.negCache[key]; ok {
		if now.Before(expiresAt) {
			a.negMu.Unlock()
			return true
		}
		delete(a.negCache, key)
	}
	metaCache := a.metaCache
	a.negMu.Unlock()

	if metaCache != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		entry, found, err := metaCache.Get(ctx, "artwork:miss:"+key)
		if err == nil && found && entry != nil && !entry.Expired {
			a.negMu.Lock()
			if a.negCache == nil {
				a.negCache = make(map[string]time.Time)
			}
			if len(a.negCache) >= maxArtworkNegativeEntries {
				a.negCache = make(map[string]time.Time)
			}
			a.negCache[key] = now.Add(artworkNegativeTTL)
			a.negMu.Unlock()
			return true
		}
	}
	return false
}

func (a *ArtworkCache) recordNegative(ctx context.Context, key string) {
	if a == nil {
		return
	}
	now := time.Now()
	a.negMu.Lock()
	if a.negCache == nil {
		a.negCache = make(map[string]time.Time)
	}
	if len(a.negCache) >= maxArtworkNegativeEntries {
		for k, exp := range a.negCache {
			if !now.Before(exp) {
				delete(a.negCache, k)
			}
		}
		if len(a.negCache) >= maxArtworkNegativeEntries {
			a.negCache = make(map[string]time.Time)
		}
	}
	a.negCache[key] = now.Add(artworkNegativeTTL)
	metaCache := a.metaCache
	a.negMu.Unlock()

	if metaCache != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		_ = metaCache.Set(ctx, library.CacheEntry{
			Key:         "artwork:miss:" + key,
			Provider:    "artwork",
			EntityType:  "artwork_miss",
			PayloadJSON: "{}",
		}, artworkNegativeTTL)
	}
}

func (a *ArtworkCache) clearNegative(key string) {
	if a == nil {
		return
	}
	a.negMu.Lock()
	delete(a.negCache, key)
	a.negMu.Unlock()
}

// Dir returns the artwork cache directory path.
func (a *ArtworkCache) Dir() string {
	return a.dir
}

// Ensure guarantees the image at rawURL is cached locally on disk and returns
// its absolute local path along with the extracted dominant AccentHex.
func (a *ArtworkCache) Ensure(ctx context.Context, rawURL string) (string, string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", DefaultAccentHex, nil
	}
	if a == nil || a.dir == "" {
		return "", DefaultAccentHex, errors.New("artwork cache is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	key := hashKey(trimmed)
	keyLock := a.lockFor(key)
	keyLock.Lock()
	defer keyLock.Unlock()

	if existing := a.findExisting(key); existing != "" {
		return existing, a.ExtractAccentHexFromFile(existing), nil
	}

	if a.negativeCached(ctx, key) {
		return "", DefaultAccentHex, ErrArtworkNotFound
	}

	if a.client == nil {
		return "", DefaultAccentHex, errors.New("artwork http client is nil")
	}

	fetchCtx, cancelFetch := context.WithTimeout(ctx, artworkFetchTimeout)
	defer cancelFetch()

	resp, err := a.client.Get(fetchCtx, trimmed, RequestOptions{
		Accept: "image/jpeg, image/png, image/*",
	})
	if err != nil {
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) && (statusErr.StatusCode == http.StatusNotFound || statusErr.StatusCode == http.StatusGone) {
			a.recordNegative(ctx, key)
			return "", DefaultAccentHex, fmt.Errorf("%w: %v", ErrArtworkNotFound, err)
		}
		// Transient transport errors, timeouts, 429 and 5xx are never
		// negative-cached so a later visit can retry cleanly.
		return "", DefaultAccentHex, fmt.Errorf("download artwork %q: %w", trimmed, err)
	}
	if len(resp.Body) == 0 {
		a.recordNegative(ctx, key)
		return "", DefaultAccentHex, fmt.Errorf("%w: empty artwork response", ErrArtworkNotFound)
	}

	img, format, err := image.Decode(bytes.NewReader(resp.Body))
	if err != nil {
		a.recordNegative(ctx, key)
		return "", DefaultAccentHex, fmt.Errorf("%w: decode artwork: %v", ErrArtworkNotFound, err)
	}

	ext := ".jpg"
	if strings.EqualFold(format, "png") {
		ext = ".png"
	}

	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		return "", DefaultAccentHex, fmt.Errorf("create artwork dir: %w", err)
	}

	targetPath := filepath.Join(a.dir, key+ext)
	tmpFile, err := os.CreateTemp(a.dir, "art-*.tmp")
	if err != nil {
		return "", DefaultAccentHex, fmt.Errorf("create temp artwork file: %w", err)
	}
	tmpPath := tmpFile.Name()

	if _, err := tmpFile.Write(resp.Body); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", DefaultAccentHex, fmt.Errorf("write artwork file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", DefaultAccentHex, fmt.Errorf("close artwork file: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", DefaultAccentHex, fmt.Errorf("move artwork file into cache: %w", err)
	}

	accent := ExtractAccentHex(img)
	a.accentMu.Lock()
	a.accentCache[targetPath] = accent
	a.accentMu.Unlock()
	a.clearNegative(key)

	return targetPath, accent, nil
}

// ExtractAccentHexFromFile loads an image from disk and computes its dominant AccentHex.
func (a *ArtworkCache) ExtractAccentHexFromFile(path string) string {
	if strings.TrimSpace(path) == "" {
		return DefaultAccentHex
	}
	if a != nil {
		a.accentMu.RLock()
		if cached, ok := a.accentCache[path]; ok {
			a.accentMu.RUnlock()
			return cached
		}
		a.accentMu.RUnlock()
	}

	f, err := os.Open(path)
	if err != nil {
		return DefaultAccentHex
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return DefaultAccentHex
	}

	accent := ExtractAccentHex(img)
	if a != nil {
		a.accentMu.Lock()
		a.accentCache[path] = accent
		a.accentMu.Unlock()
	}
	return accent
}

// ExtractAccentHex computes a deterministic, Spotify-friendly dominant ambient hex color
// from an image using saturation- and luminance-weighted RGB quantization.
func ExtractAccentHex(img image.Image) string {
	if img == nil {
		return DefaultAccentHex
	}
	bounds := img.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w <= 0 || h <= 0 {
		return DefaultAccentHex
	}

	const sampleGrid = 48
	stepX := max(1, w/sampleGrid)
	stepY := max(1, h/sampleGrid)

	type bucket struct {
		weight float64
		rSum   float64
		gSum   float64
		bSum   float64
		count  int
	}

	buckets := make(map[uint32]*bucket, 64)
	var (
		totalR, totalG, totalB float64
		totalCount             int
	)

	for y := bounds.Min.Y; y < bounds.Max.Y; y += stepY {
		for x := bounds.Min.X; x < bounds.Max.X; x += stepX {
			r16, g16, b16, a16 := img.At(x, y).RGBA()
			if a16 < 0x8000 {
				continue
			}
			r := float64(r16>>8) / 255.0
			g := float64(g16>>8) / 255.0
			b := float64(b16>>8) / 255.0

			totalR += r
			totalG += g
			totalB += b
			totalCount++

			maxC := math.Max(r, math.Max(g, b))
			minC := math.Min(r, math.Min(g, b))
			delta := maxC - minC
			lum := (maxC + minC) / 2.0

			var sat float64
			if delta > 0 {
				denom := 1.0 - math.Abs(2.0*lum-1.0)
				if denom > 0 {
					sat = delta / denom
				}
			}

			// Prefer vibrant, mid-luminance colors so ambient headers look rich on dark UI.
			lumWeight := 1.0 - math.Abs(lum-0.48)*1.7
			if lumWeight < 0.08 {
				lumWeight = 0.08
			}
			satWeight := 0.2 + sat*sat*2.2
			weight := lumWeight * satWeight

			// Quantize to 4 bits per channel (16x16x16 bins).
			rq := uint32(r16>>12) & 0xF
			gq := uint32(g16>>12) & 0xF
			bq := uint32(b16>>12) & 0xF
			key := (rq << 8) | (gq << 4) | bq

			bk := buckets[key]
			if bk == nil {
				bk = &bucket{}
				buckets[key] = bk
			}
			bk.weight += weight
			bk.rSum += r
			bk.gSum += g
			bk.bSum += b
			bk.count++
		}
	}

	if totalCount == 0 {
		return DefaultAccentHex
	}

	var best *bucket
	var bestKey uint32
	for k, bk := range buckets {
		if best == nil || bk.weight > best.weight || (bk.weight == best.weight && k < bestKey) {
			best = bk
			bestKey = k
		}
	}

	var outR, outG, outB float64
	if best != nil && best.count > 0 {
		outR = best.rSum / float64(best.count)
		outG = best.gSum / float64(best.count)
		outB = best.bSum / float64(best.count)
	} else {
		outR = totalR / float64(totalCount)
		outG = totalG / float64(totalCount)
		outB = totalB / float64(totalCount)
	}

	// Keep the resulting ambient color visible against #121212 canvas (lift near-black slightly).
	if outR < 0.12 && outG < 0.12 && outB < 0.12 {
		outR += 0.10
		outG += 0.10
		outB += 0.10
	}

	return fmt.Sprintf("#%02X%02X%02X",
		clampByte(outR*255.0),
		clampByte(outG*255.0),
		clampByte(outB*255.0),
	)
}

// Stats returns the number of cached artwork files and total disk bytes.
func (a *ArtworkCache) Stats() (ArtworkStats, error) {
	var stats ArtworkStats
	if a == nil || a.dir == "" {
		return stats, nil
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return stats, nil
		}
		return stats, fmt.Errorf("read artwork cache dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		stats.FileCount++
		stats.TotalBytes += info.Size()
	}
	return stats, nil
}

// Clear removes all cached artwork files from disk and clears in-memory accent cache.
func (a *ArtworkCache) Clear() (int64, error) {
	if a == nil || a.dir == "" {
		return 0, nil
	}

	a.accentMu.Lock()
	a.accentCache = make(map[string]string)
	a.accentMu.Unlock()

	a.negMu.Lock()
	a.negCache = make(map[string]time.Time)
	a.negMu.Unlock()

	entries, err := os.ReadDir(a.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("read artwork cache dir: %w", err)
	}

	var removed int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(a.dir, entry.Name())); err == nil {
			removed++
		}
	}
	return removed, nil
}

func (a *ArtworkCache) findExisting(key string) string {
	for _, ext := range []string{".jpg", ".png"} {
		candidate := filepath.Join(a.dir, key+ext)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return candidate
		}
	}
	return ""
}

func (a *ArtworkCache) lockFor(key string) *sync.Mutex {
	a.fetchMu.Lock()
	defer a.fetchMu.Unlock()
	l, ok := a.locks[key]
	if !ok {
		l = &sync.Mutex{}
		a.locks[key] = l
	}
	return l
}

func hashKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}
