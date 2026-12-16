package metadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

const (
	// MusicBrainzMinInterval enforces MusicBrainz's strict <= 1 req/sec rule.
	MusicBrainzMinInterval = time.Second
	// AcoustIDMinInterval enforces AcoustID's strict <= 3 req/sec rule (340ms >= 333.3ms).
	AcoustIDMinInterval  = 340 * time.Millisecond
	defaultHTTPTimeout   = 15 * time.Second
	defaultMaxRetries    = 3
	defaultBaseBackoff   = 250 * time.Millisecond
	maxResponseBodyBytes = 16 << 20 // 16 MiB safety cap
)

// DefaultUserAgent builds the mandatory descriptive User-Agent header per AGENTS.md §2.7.
func DefaultUserAgent(ver string) string {
	v := strings.TrimSpace(ver)
	if v == "" {
		v = version.Release()
	}
	return fmt.Sprintf("PeerPolisMusic/%s (+https://github.com/peerpolis/peerpolis-music)", v)
}

// RequestOptions configures conditional headers and media type preferences.
type RequestOptions struct {
	ETag         string
	LastModified string
	Accept       string
	Headers      map[string]string
}

// HTTPResponse holds the fetched payload and validator headers.
type HTTPResponse struct {
	StatusCode   int
	Body         []byte
	ETag         string
	LastModified string
	ContentType  string
	NotModified  bool
}

// HTTPStatusError represents a non-2xx/304 HTTP response.
type HTTPStatusError struct {
	StatusCode int
	URL        string
	Body       string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("http %d from %s", e.StatusCode, redactRawURLForError(e.URL))
}

// redactRawURLForError strips query strings and user-info from a URL string so
// API keys or tokens embedded in query parameters never leak into errors/logs.
func redactRawURLForError(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		if idx := strings.IndexAny(raw, "?#"); idx >= 0 {
			return raw[:idx]
		}
		return raw
	}
	return redactURLForError(u)
}

type hostLimiter struct {
	gate    chan struct{}
	lastReq time.Time
}

// RateLimitedHTTPClient enforces per-host rate limits, descriptive User-Agent,
// conditional ETag/If-Modified-Since headers, context cancellation, and 429/503 backoff.
type RateLimitedHTTPClient struct {
	httpClient  *http.Client
	userAgent   string
	maxRetries  int
	baseBackoff time.Duration
	now         func() time.Time
	// sleep waits for d or returns early when ctx is cancelled. It is injectable so
	// timing-sensitive behavior can be asserted without wall-clock races.
	sleep func(context.Context, time.Duration) error

	mu            sync.Mutex
	hostIntervals map[string]time.Duration
	limiters      map[string]*hostLimiter
}

// NewRateLimitedHTTPClient creates a client with MusicBrainz 1 req/sec enforcement enabled by default.
func NewRateLimitedHTTPClient(version string, httpClient *http.Client) *RateLimitedHTTPClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &RateLimitedHTTPClient{
		httpClient:  httpClient,
		userAgent:   DefaultUserAgent(version),
		maxRetries:  defaultMaxRetries,
		baseBackoff: defaultBaseBackoff,
		now:         time.Now,
		sleep:       sleepContext,
		hostIntervals: map[string]time.Duration{
			"musicbrainz.org":           MusicBrainzMinInterval,
			"coverartarchive.org":       100 * time.Millisecond,
			"api.listenbrainz.org":      150 * time.Millisecond,
			"labs.api.listenbrainz.org": 200 * time.Millisecond,
			"api.deezer.com":            150 * time.Millisecond,
			"ws.audioscrobbler.com":     250 * time.Millisecond,
			"lrclib.net":                100 * time.Millisecond,
			"api.acoustid.org":          AcoustIDMinInterval,
		},
		limiters: make(map[string]*hostLimiter),
	}
}

// UserAgent returns the User-Agent string applied to all outbound requests.
func (c *RateLimitedHTTPClient) UserAgent() string {
	return c.userAgent
}

// SetHostInterval configures a minimum request interval for a hostname or host:port.
func (c *RateLimitedHTTPClient) SetHostInterval(host string, interval time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(host))
	c.hostIntervals[key] = interval
}

// SetRetryPolicy overrides retry count and base exponential backoff (useful for tests).
func (c *RateLimitedHTTPClient) SetRetryPolicy(maxRetries int, baseBackoff time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if maxRetries >= 0 {
		c.maxRetries = maxRetries
	}
	if baseBackoff > 0 {
		c.baseBackoff = baseBackoff
	}
}

// Get performs a rate-limited HTTP GET request with conditional headers and retry/backoff on 429/503.
func (c *RateLimitedHTTPClient) Get(ctx context.Context, rawURL string, opts RequestOptions) (*HTTPResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse url %q: %w", redactRawURLForError(rawURL), err)
	}
	safeURL := redactURLForError(parsedURL)

	c.mu.Lock()
	maxRetries := c.maxRetries
	baseBackoff := c.baseBackoff
	c.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := c.waitSlot(ctx, parsedURL); err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, fmt.Errorf("create request %q: %w", safeURL, err)
		}
		req.Header.Set("User-Agent", c.userAgent)
		if strings.TrimSpace(opts.Accept) != "" {
			req.Header.Set("Accept", opts.Accept)
		} else {
			req.Header.Set("Accept", "application/json")
		}
		if strings.TrimSpace(opts.ETag) != "" {
			req.Header.Set("If-None-Match", opts.ETag)
		}
		if strings.TrimSpace(opts.LastModified) != "" {
			req.Header.Set("If-Modified-Since", opts.LastModified)
		}
		for k, v := range opts.Headers {
			if strings.TrimSpace(k) != "" {
				req.Header.Set(k, v)
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("http get %q: %w", safeURL, err)
			if attempt < maxRetries {
				if sleepErr := c.sleepFor(ctx, backoffDuration(baseBackoff, attempt)); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}

		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("read response body %q: %w", safeURL, readErr)
		}

		if resp.StatusCode == http.StatusNotModified {
			return &HTTPResponse{
				StatusCode:   resp.StatusCode,
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				ContentType:  resp.Header.Get("Content-Type"),
				NotModified:  true,
			}, nil
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return &HTTPResponse{
				StatusCode:   resp.StatusCode,
				Body:         body,
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				ContentType:  resp.Header.Get("Content-Type"),
			}, nil
		}

		statusErr := &HTTPStatusError{
			StatusCode: resp.StatusCode,
			URL:        safeURL,
			Body:       strings.TrimSpace(string(body)),
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < maxRetries {
			delay := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
			if delay <= 0 {
				delay = backoffDuration(baseBackoff, attempt)
			}
			if sleepErr := c.sleepFor(ctx, delay); sleepErr != nil {
				return nil, sleepErr
			}
			lastErr = statusErr
			continue
		}

		return nil, statusErr
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("http request failed after retries")
}

// Post performs a rate-limited HTTP POST request with mandatory User-Agent,
// optional headers, bounded response reading, and retry/backoff on 429/503.
// Sensitive headers/bodies are never included in returned error strings.
func (c *RateLimitedHTTPClient) Post(
	ctx context.Context,
	rawURL string,
	contentType string,
	body []byte,
	extraHeaders map[string]string,
) (*HTTPResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse url: %w", err)
	}
	safeURL := redactURLForError(parsedURL)

	c.mu.Lock()
	maxRetries := c.maxRetries
	baseBackoff := c.baseBackoff
	c.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if err := c.waitSlot(ctx, parsedURL); err != nil {
			return nil, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create post request %q: %w", safeURL, err)
		}
		req.Header.Set("User-Agent", c.userAgent)
		req.Header.Set("Accept", "application/json")
		if strings.TrimSpace(contentType) != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range extraHeaders {
			if strings.TrimSpace(k) != "" {
				req.Header.Set(k, v)
			}
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("http post %q: %w", safeURL, err)
			if attempt < maxRetries {
				if sleepErr := c.sleepFor(ctx, backoffDuration(baseBackoff, attempt)); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, lastErr
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("read response body %q: %w", safeURL, readErr)
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return &HTTPResponse{
				StatusCode:   resp.StatusCode,
				Body:         respBody,
				ETag:         resp.Header.Get("ETag"),
				LastModified: resp.Header.Get("Last-Modified"),
				ContentType:  resp.Header.Get("Content-Type"),
			}, nil
		}

		statusErr := &HTTPStatusError{
			StatusCode: resp.StatusCode,
			URL:        safeURL,
			Body:       strings.TrimSpace(string(respBody)),
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && attempt < maxRetries {
			delay := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
			if delay <= 0 {
				delay = backoffDuration(baseBackoff, attempt)
			}
			if sleepErr := c.sleepFor(ctx, delay); sleepErr != nil {
				return nil, sleepErr
			}
			lastErr = statusErr
			continue
		}

		return nil, statusErr
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("http post failed after retries")
}

func redactURLForError(u *url.URL) string {
	if u == nil {
		return ""
	}
	clone := *u
	clone.RawQuery = ""
	clone.User = nil
	return clone.String()
}

func (c *RateLimitedHTTPClient) getLimiter(u *url.URL) (*hostLimiter, time.Duration) {
	hostKey := strings.ToLower(u.Host)
	hostnameKey := strings.ToLower(u.Hostname())

	c.mu.Lock()
	defer c.mu.Unlock()

	interval, ok := c.hostIntervals[hostKey]
	if !ok {
		interval = c.hostIntervals[hostnameKey]
	}

	lim, exists := c.limiters[hostKey]
	if !exists {
		gate := make(chan struct{}, 1)
		gate <- struct{}{}
		lim = &hostLimiter{
			gate: gate,
		}
		c.limiters[hostKey] = lim
	}
	return lim, interval
}

func (c *RateLimitedHTTPClient) waitSlot(ctx context.Context, u *url.URL) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	lim, interval := c.getLimiter(u)

	// Acquire the per-host gate; cancelled callers abort immediately without touching lastReq.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-lim.gate:
	}

	if interval > 0 && !lim.lastReq.IsZero() {
		elapsed := c.now().Sub(lim.lastReq)
		if wait := interval - elapsed; wait > 0 {
			if err := c.sleepFor(ctx, wait); err != nil {
				// Release gate without advancing lastReq so active callers aren't penalized.
				lim.gate <- struct{}{}
				return err
			}
		}
	}

	lim.lastReq = c.now()
	lim.gate <- struct{}{}
	return nil
}

func backoffDuration(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = defaultBaseBackoff
	}
	d := base << attempt
	if d > 10*time.Second {
		return 10 * time.Second
	}
	return d
}

// sleepFor routes every wait through the injectable seam, falling back to the real
// context-aware sleep when a client was not built through the constructor.
func (c *RateLimitedHTTPClient) sleepFor(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
	}
	return sleepContext(ctx, d)
}

func parseRetryAfter(header string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return 0
	}
	if secs, err := strconv.Atoi(trimmed); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if ts, err := http.ParseTime(trimmed); err == nil {
		if d := ts.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
