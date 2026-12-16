package resolvers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Debrid provider errors are categories, never raw URLs or response bodies.
var (
	ErrDebridAuth        = errors.New("debrid provider rejected the credentials")
	ErrDebridRateLimited = errors.New("debrid provider rate limited the request")
	ErrDebridUnavailable = errors.New("debrid provider is unavailable")
	ErrDebridNoCache     = errors.New("debrid provider has no cached copy")
	// ErrDebridInstantCheckUnsupported reports that the provider permanently
	// disabled its instant-availability endpoint (Real-Debrid answers HTTP 403
	// "disabled_endpoint", error code 37). The provider stays fully usable
	// for magnet submit / link resolve; only the instant check is gone, so
	// callers must keep the torrent eligible for Debrid download.
	ErrDebridInstantCheckUnsupported = errors.New("debrid provider does not support instant availability checks")
)

// DebridFileEntry is one file reported by a provider.
type DebridFileEntry struct {
	Index     int32  `json:"file_index"`
	Path      string `json:"path"`
	SizeBytes uint64 `json:"size_bytes"`
	// ProviderFileID is the provider's own opaque file identifier when it differs
	// from the canonical 0-based torrent Index (Real-Debrid uses 1-based ids).
	// Internal only: it is never persisted or emitted.
	ProviderFileID int64 `json:"-"`
}

// DebridAvailability is a provider's instant-cache answer for one torrent.
type DebridAvailability struct {
	Cached bool
	Files  []DebridFileEntry
}

// DebridAccount is the optional account information returned by a provider.
type DebridAccount struct {
	Label         string
	Plan          string
	ExpiresAtUnix int64
}

// DebridLinkRequest identifies the exact file to mint a direct link for.
type DebridLinkRequest struct {
	InfoHashV1 string
	InfoHashV2 string
	MagnetURI  string
	FilePath   string
	SizeBytes  uint64
	FileIndex  int32
}

// DebridLink is a direct provider URL plus required headers. URL is a secret.
type DebridLink struct {
	URL       string
	Headers   map[string]string
	SizeBytes uint64
	MimeType  string
}

// DebridProvider is the neutral adapter contract. Implementations must never log tokens,
// direct links or response bodies.
type DebridProvider interface {
	ID() string
	Kind() string
	Name() string
	Priority() int
	SupportsInstantCheck() bool
	SupportsPerFileLink() bool
	CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error)
	ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error)
	TestAccount(ctx context.Context) (DebridAccount, error)
}

// DebridProviderConfig is the runtime configuration of one provider.
type DebridProviderConfig struct {
	ID        string
	Kind      string
	Name      string
	BaseURL   string
	Token     string
	Priority  int
	UserAgent string
	Metrics   *DebridMetrics
}

// DebridProviderRegistry holds the enabled providers in priority order.
type DebridProviderRegistry struct {
	providers []DebridProvider
}

// NewDebridProviderRegistry builds a registry from configs, skipping invalid/disabled entries.
func NewDebridProviderRegistry(cfgs []DebridProviderConfig) (*DebridProviderRegistry, error) {
	providers := make([]DebridProvider, 0, len(cfgs))
	for _, cfg := range cfgs {
		p, err := NewDebridProvider(cfg)
		if err != nil {
			return nil, err
		}
		if p != nil {
			providers = append(providers, p)
		}
	}
	sort.SliceStable(providers, func(i, j int) bool {
		if providers[i].Priority() != providers[j].Priority() {
			return providers[i].Priority() < providers[j].Priority()
		}
		return providers[i].ID() < providers[j].ID()
	})
	return &DebridProviderRegistry{providers: providers}, nil
}

// Empty reports whether no provider is configured.
func (r *DebridProviderRegistry) Empty() bool {
	return r == nil || len(r.providers) == 0
}

// Providers returns a copy of the ordered provider slice.
func (r *DebridProviderRegistry) Providers() []DebridProvider {
	if r == nil {
		return nil
	}
	out := make([]DebridProvider, len(r.providers))
	copy(out, r.providers)
	return out
}

// NewDebridProvider constructs the adapter for a supported kind.
func NewDebridProvider(cfg DebridProviderConfig) (DebridProvider, error) {
	kind := strings.ToLower(strings.TrimSpace(cfg.Kind))
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = defaultUserAgent()
	}
	switch kind {
	case "realdebrid":
		if base == "" {
			base = "https://api.real-debrid.com/rest/1.0"
		}
		return newRealDebridProvider(cfg, base, ua)
	case "torbox":
		if base == "" {
			base = "https://api.torbox.app/v1/api"
		}
		return newTorBoxProvider(cfg, base, ua)
	case "alldebrid":
		if base == "" {
			base = "https://api.alldebrid.com/v4"
		}
		return newAllDebridProvider(cfg, base, ua)
	case "generic":
		if base == "" {
			return nil, errors.New("generic debrid provider requires base_url")
		}
		return newGenericDebridProvider(cfg, base, ua)
	default:
		return nil, fmt.Errorf("unsupported debrid provider kind %q", cfg.Kind)
	}
}

// ValidateProviderBaseURL enforces the same scheme/authority policy as the daemon.
func ValidateProviderBaseURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return errors.New("invalid characters in provider base_url")
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return errors.New("provider base_url must be absolute")
	}
	if u.User != nil {
		return errors.New("provider base_url must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("provider base_url must not contain a query or fragment")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return nil
	}
	if scheme == "http" && allowLoopbackProviderHTTP() && isLoopbackURLHost(u.Hostname()) {
		return nil
	}
	return errors.New("provider base_url must use https (loopback http is test-only)")
}

func allowLoopbackProviderHTTP() bool {
	return strings.TrimSpace(os.Getenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID")) == "1"
}

func isLoopbackURLHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(host)), "127.")
}

// debridRateLimiter enforces ~1 req/s with burst 2 per provider.
type debridRateLimiter struct {
	mu       sync.Mutex
	next     time.Time
	interval time.Duration
}

func newDebridRateLimiter() *debridRateLimiter {
	return &debridRateLimiter{interval: time.Second}
}

func (l *debridRateLimiter) wait(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	now := time.Now()
	slot := l.next
	if slot.Before(now) {
		slot = now
	}
	l.next = slot.Add(l.interval)
	l.mu.Unlock()
	if d := time.Until(slot); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}

// debridHTTP is a shared sanitized HTTP helper.
type debridHTTP struct {
	client     *http.Client
	base       string
	token      string
	agent      string
	providerID string
	limiter    *debridRateLimiter
	metrics    *DebridMetrics
}

func newDebridHTTP(client *http.Client, base, token, agent, providerID string, metrics *DebridMetrics) *debridHTTP {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	clientCopy := *client
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many provider redirects")
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("provider redirect to a different host rejected")
		}
		return nil
	}
	return &debridHTTP{
		client: &clientCopy, base: base, token: token, agent: agent,
		providerID: providerID, limiter: newDebridRateLimiter(), metrics: metrics,
	}
}

// do performs a request with Bearer auth and maps status codes to categories.
// The returned error never contains the URL, token, headers or response body.
func (h *debridHTTP) do(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	started := time.Now()
	data, _, err := h.doStatus(ctx, method, path, form)
	if h.metrics != nil {
		h.metrics.RecordAPI(h.providerID, time.Since(started), err)
	}
	return data, err
}

// doDetailed additionally reports the HTTP status code. A 403 response is
// returned to the caller (body included, no error) so endpoint-level
// classification — Real-Debrid's disabled instantAvailability endpoint — is
// the caller's decision instead of a blanket auth failure.
func (h *debridHTTP) doDetailed(ctx context.Context, method, path string, form url.Values) ([]byte, int, error) {
	started := time.Now()
	data, status, err := h.doStatus(ctx, method, path, form)
	if h.metrics != nil {
		h.metrics.RecordAPI(h.providerID, time.Since(started), err)
	}
	if status == http.StatusForbidden {
		return data, status, nil
	}
	return data, status, err
}

func (h *debridHTTP) doStatus(ctx context.Context, method, path string, form url.Values) ([]byte, int, error) {
	if err := h.limiter.wait(ctx); err != nil {
		return nil, 0, err
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, body)
	if err != nil {
		return nil, 0, ErrDebridUnavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", h.agent)
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, ErrDebridUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, resp.StatusCode, ErrDebridAuth
	case resp.StatusCode == http.StatusForbidden:
		// The body distinguishes a disabled endpoint from bad credentials.
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if readErr != nil {
			return nil, resp.StatusCode, ErrDebridAuth
		}
		return data, resp.StatusCode, ErrDebridAuth
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, resp.StatusCode, ErrDebridRateLimited
	case resp.StatusCode == http.StatusNotFound:
		return nil, resp.StatusCode, ErrDebridNoCache
	case resp.StatusCode >= 500:
		return nil, resp.StatusCode, ErrDebridUnavailable
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, resp.StatusCode, ErrDebridUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, ErrDebridUnavailable
	}
	return data, resp.StatusCode, nil
}

func decodeJSON(data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return ErrDebridUnavailable
	}
	return nil
}

// ---------------------------------------------------------------------------
// Real-Debrid
// ---------------------------------------------------------------------------

type realDebridProvider struct {
	cfg                DebridProviderConfig
	http               *debridHTTP
	instantUnsupported atomic.Bool
}

func newRealDebridProvider(cfg DebridProviderConfig, base, agent string) (DebridProvider, error) {
	if err := ValidateProviderBaseURL(base); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, nil
	}
	return &realDebridProvider{cfg: cfg, http: newDebridHTTP(nil, base, cfg.Token, agent, cfg.ID, cfg.Metrics)}, nil
}

func (p *realDebridProvider) ID() string    { return p.cfg.ID }
func (p *realDebridProvider) Kind() string  { return "realdebrid" }
func (p *realDebridProvider) Name() string  { return p.cfg.Name }
func (p *realDebridProvider) Priority() int { return p.cfg.Priority }

// SupportsInstantCheck flips to false for the rest of the session once
// Real-Debrid's permanently disabled endpoint has been observed, so repeated
// album opens stop spending budget on it (UI M92).
func (p *realDebridProvider) SupportsInstantCheck() bool { return !p.instantUnsupported.Load() }
func (p *realDebridProvider) SupportsPerFileLink() bool  { return true }

func (p *realDebridProvider) TestAccount(ctx context.Context) (DebridAccount, error) {
	data, err := p.http.do(ctx, http.MethodGet, "/user", nil)
	if err != nil {
		return DebridAccount{}, err
	}
	var out struct {
		Username   string `json:"username"`
		Email      string `json:"email"`
		Type       string `json:"type"`
		Expiration string `json:"expiration"`
	}
	if err := decodeJSON(data, &out); err != nil {
		return DebridAccount{}, err
	}
	label := strings.TrimSpace(out.Username)
	if label == "" {
		label = strings.TrimSpace(out.Email)
	}
	exp, _ := time.Parse(time.RFC3339, strings.TrimSpace(out.Expiration))
	acc := DebridAccount{Label: label, Plan: strings.TrimSpace(out.Type)}
	if !exp.IsZero() {
		acc.ExpiresAtUnix = exp.Unix()
	}
	return acc, nil
}

func (p *realDebridProvider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	cleaned := cleanHashes(hashes)
	if len(cleaned) == 0 {
		return out, nil
	}
	// UI M92: Real-Debrid permanently disabled /torrents/instantAvailability
	// (HTTP 403 "disabled_endpoint", error code 37). Detect it once, cache the
	// capability for the session, and short-circuit every later check instead
	// of hammering the dead endpoint per album open.
	if p.instantUnsupported.Load() {
		return out, ErrDebridInstantCheckUnsupported
	}
	// Real-Debrid accepts slash-separated hashes on the path; fall back to one by one.
	path := "/torrents/instantAvailability/" + strings.Join(cleaned, "/")
	data, status, err := p.http.doDetailed(ctx, http.MethodGet, path, nil)
	if status == http.StatusForbidden {
		if realDebridInstantDisabled(data) {
			p.instantUnsupported.Store(true)
			return out, ErrDebridInstantCheckUnsupported
		}
		return out, ErrDebridAuth
	}
	if err != nil {
		return out, err
	}
	var parsed map[string]json.RawMessage
	if err := decodeJSON(data, &parsed); err != nil {
		return out, err
	}
	for _, h := range cleaned {
		raw, ok := parsed[h]
		if !ok {
			raw = parsed[strings.ToLower(h)]
		}
		cached := false
		if ok && len(raw) > 2 {
			trimmed := strings.TrimSpace(string(raw))
			cached = trimmed != "{}" && trimmed != "null" && trimmed != "[]"
		}
		out[h] = DebridAvailability{Cached: cached}
	}
	return out, nil
}

// realDebridInstantDisabled classifies the 403 body of Real-Debrid's retired
// instantAvailability endpoint: {"error":"disabled_endpoint","error_code":37}.
func realDebridInstantDisabled(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	var payload struct {
		Error     string `json:"error"`
		ErrorCode int    `json:"error_code"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(payload.Error), "disabled_endpoint") || payload.ErrorCode == 37
}

func (p *realDebridProvider) ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" && req.InfoHashV1 != "" {
		magnet = "magnet:?xt=urn:btih:" + strings.ToLower(req.InfoHashV1)
	}
	if magnet == "" {
		return DebridLink{}, errors.New("real-debrid needs a magnet or v1 info hash")
	}
	data, err := p.http.do(ctx, http.MethodPost, "/torrents/addMagnet", url.Values{"magnet": {magnet}})
	if err != nil {
		return DebridLink{}, err
	}
	var added struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(data, &added); err != nil || strings.TrimSpace(added.ID) == "" {
		return DebridLink{}, ErrDebridUnavailable
	}
	defer func() {
		_, _ = p.http.do(context.Background(), http.MethodDelete, "/torrents/delete/"+url.PathEscape(added.ID), nil)
	}()

	var info struct {
		Status string `json:"status"`
		Files  []struct {
			ID    int32  `json:"id"`
			Path  string `json:"path"`
			Bytes uint64 `json:"bytes"`
		} `json:"files"`
		Links []string `json:"links"`
	}
	fileID := int32(0)
	deadline := time.Now().Add(25 * time.Second)
	for {
		if err := p.sleep(ctx, 700*time.Millisecond); err != nil {
			return DebridLink{}, err
		}
		data, err := p.http.do(ctx, http.MethodGet, "/torrents/info/"+url.PathEscape(added.ID), nil)
		if err != nil {
			return DebridLink{}, err
		}
		info = struct {
			Status string `json:"status"`
			Files  []struct {
				ID    int32  `json:"id"`
				Path  string `json:"path"`
				Bytes uint64 `json:"bytes"`
			} `json:"files"`
			Links []string `json:"links"`
		}{}
		if err := decodeJSON(data, &info); err != nil {
			return DebridLink{}, err
		}
		for _, f := range info.Files {
			if providerFileMatches(f.Path, f.Bytes, req) {
				fileID = f.ID
				break
			}
		}
		if fileID > 0 {
			break
		}
		if time.Now().After(deadline) {
			return DebridLink{}, ErrDebridNoCache
		}
	}
	if _, err := p.http.do(ctx, http.MethodPost, "/torrents/selectFiles/"+url.PathEscape(added.ID), url.Values{"files": {strconv.Itoa(int(fileID))}}); err != nil {
		return DebridLink{}, err
	}
	// Wait for the selected file link to appear.
	var link string
	deadline = time.Now().Add(25 * time.Second)
	for {
		if err := p.sleep(ctx, 700*time.Millisecond); err != nil {
			return DebridLink{}, err
		}
		data, err := p.http.do(ctx, http.MethodGet, "/torrents/info/"+url.PathEscape(added.ID), nil)
		if err != nil {
			return DebridLink{}, err
		}
		var cur struct {
			Links []string `json:"links"`
		}
		if err := decodeJSON(data, &cur); err != nil {
			return DebridLink{}, err
		}
		if len(cur.Links) > 0 && strings.TrimSpace(cur.Links[0]) != "" {
			link = strings.TrimSpace(cur.Links[0])
			break
		}
		if time.Now().After(deadline) {
			return DebridLink{}, ErrDebridUnavailable
		}
	}
	data, err = p.http.do(ctx, http.MethodPost, "/unrestrict/link", url.Values{"link": {link}})
	if err != nil {
		return DebridLink{}, err
	}
	var unlocked struct {
		Download string `json:"download"`
		MimeType string `json:"mimeType"`
		FileSize uint64 `json:"filesize"`
	}
	if err := decodeJSON(data, &unlocked); err != nil || strings.TrimSpace(unlocked.Download) == "" {
		return DebridLink{}, ErrDebridUnavailable
	}
	return DebridLink{URL: unlocked.Download, SizeBytes: unlocked.FileSize, MimeType: unlocked.MimeType}, nil
}

func (p *realDebridProvider) sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ---------------------------------------------------------------------------
// TorBox
// ---------------------------------------------------------------------------

type torBoxProvider struct {
	cfg  DebridProviderConfig
	http *debridHTTP
}

func newTorBoxProvider(cfg DebridProviderConfig, base, agent string) (DebridProvider, error) {
	if err := ValidateProviderBaseURL(base); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, nil
	}
	return &torBoxProvider{cfg: cfg, http: newDebridHTTP(nil, base, cfg.Token, agent, cfg.ID, cfg.Metrics)}, nil
}

func (p *torBoxProvider) ID() string                 { return p.cfg.ID }
func (p *torBoxProvider) Kind() string               { return "torbox" }
func (p *torBoxProvider) Name() string               { return p.cfg.Name }
func (p *torBoxProvider) Priority() int              { return p.cfg.Priority }
func (p *torBoxProvider) SupportsInstantCheck() bool { return true }
func (p *torBoxProvider) SupportsPerFileLink() bool  { return true }

func (p *torBoxProvider) TestAccount(ctx context.Context) (DebridAccount, error) {
	data, err := p.http.do(ctx, http.MethodGet, "/user/me", nil)
	if err != nil {
		return DebridAccount{}, err
	}
	var out struct {
		Data struct {
			Email   string `json:"email"`
			Plan    int    `json:"plan"`
			Premium int64  `json:"premium_expires_at"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &out); err != nil {
		return DebridAccount{}, err
	}
	return DebridAccount{Label: strings.TrimSpace(out.Data.Email), Plan: strconv.Itoa(out.Data.Plan), ExpiresAtUnix: out.Data.Premium}, nil
}

func (p *torBoxProvider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	cleaned := cleanHashes(hashes)
	if len(cleaned) == 0 {
		return out, nil
	}
	path := "/torrents/checkcached?format=list&hash=" + url.QueryEscape(strings.Join(cleaned, ","))
	data, err := p.http.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return out, err
	}
	// Accept both {"data":[...]} and {"data":{hash:...}} shapes.
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := decodeJSON(data, &envelope); err != nil {
		return out, err
	}
	cached := strings.TrimSpace(string(envelope.Data)) != "" && strings.TrimSpace(string(envelope.Data)) != "null" && strings.TrimSpace(string(envelope.Data)) != "[]" && strings.TrimSpace(string(envelope.Data)) != "{}"
	for _, h := range cleaned {
		out[h] = DebridAvailability{Cached: cached}
	}
	return out, nil
}

func (p *torBoxProvider) ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" && req.InfoHashV1 != "" {
		magnet = "magnet:?xt=urn:btih:" + strings.ToLower(req.InfoHashV1)
	}
	if magnet == "" {
		return DebridLink{}, errors.New("torbox needs a magnet or v1 info hash")
	}
	data, err := p.http.do(ctx, http.MethodPost, "/torrents/createtorrent", url.Values{"magnet": {magnet}})
	if err != nil {
		return DebridLink{}, err
	}
	var created struct {
		Data struct {
			TorrentID int64 `json:"torrent_id"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &created); err != nil || created.Data.TorrentID == 0 {
		return DebridLink{}, ErrDebridUnavailable
	}
	deadline := time.Now().Add(25 * time.Second)
	fileID := int64(0)
	for {
		if err := sleepCtx(ctx, 700*time.Millisecond); err != nil {
			return DebridLink{}, err
		}
		data, err := p.http.do(ctx, http.MethodGet, "/torrents/mylist?id="+strconv.FormatInt(created.Data.TorrentID, 10), nil)
		if err != nil {
			return DebridLink{}, err
		}
		var listing struct {
			Data struct {
				Files []struct {
					ID   int64  `json:"id"`
					Name string `json:"name"`
					Size uint64 `json:"size"`
				} `json:"files"`
			} `json:"data"`
		}
		if err := decodeJSON(data, &listing); err != nil {
			return DebridLink{}, err
		}
		for _, f := range listing.Data.Files {
			if providerFileMatches(f.Name, f.Size, req) {
				fileID = f.ID
				break
			}
		}
		if fileID > 0 {
			break
		}
		if time.Now().After(deadline) {
			return DebridLink{}, ErrDebridNoCache
		}
	}
	path := "/torrents/requestdl?token=" + url.QueryEscape(p.cfg.Token) +
		"&torrent_id=" + strconv.FormatInt(created.Data.TorrentID, 10) +
		"&file_id=" + strconv.FormatInt(fileID, 10)
	data, err = p.http.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return DebridLink{}, err
	}
	link := strings.TrimSpace(string(data))
	var envelope struct {
		Data string `json:"data"`
	}
	if strings.HasPrefix(link, "{") {
		if err := json.Unmarshal(data, &envelope); err == nil && strings.TrimSpace(envelope.Data) != "" {
			link = strings.TrimSpace(envelope.Data)
		}
	}
	if link == "" || strings.ContainsAny(link, "\r\n") {
		return DebridLink{}, ErrDebridUnavailable
	}
	return DebridLink{URL: link, SizeBytes: req.SizeBytes}, nil
}

// ---------------------------------------------------------------------------
// AllDebrid
// ---------------------------------------------------------------------------

type allDebridProvider struct {
	cfg  DebridProviderConfig
	http *debridHTTP
}

func newAllDebridProvider(cfg DebridProviderConfig, base, agent string) (DebridProvider, error) {
	if err := ValidateProviderBaseURL(base); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, nil
	}
	return &allDebridProvider{cfg: cfg, http: newDebridHTTP(nil, base, cfg.Token, agent, cfg.ID, cfg.Metrics)}, nil
}

func (p *allDebridProvider) ID() string                 { return p.cfg.ID }
func (p *allDebridProvider) Kind() string               { return "alldebrid" }
func (p *allDebridProvider) Name() string               { return p.cfg.Name }
func (p *allDebridProvider) Priority() int              { return p.cfg.Priority }
func (p *allDebridProvider) SupportsInstantCheck() bool { return true }
func (p *allDebridProvider) SupportsPerFileLink() bool  { return true }

func (p *allDebridProvider) TestAccount(ctx context.Context) (DebridAccount, error) {
	data, err := p.http.do(ctx, http.MethodGet, "/user", nil)
	if err != nil {
		return DebridAccount{}, err
	}
	var out struct {
		Data struct {
			User struct {
				Username string `json:"username"`
				Email    string `json:"email"`
			} `json:"user"`
			IsPremium    bool  `json:"isPremium"`
			PremiumUntil int64 `json:"premiumUntil"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &out); err != nil {
		return DebridAccount{}, err
	}
	label := strings.TrimSpace(out.Data.User.Username)
	if label == "" {
		label = strings.TrimSpace(out.Data.User.Email)
	}
	plan := ""
	if out.Data.IsPremium {
		plan = "premium"
	}
	return DebridAccount{Label: label, Plan: plan, ExpiresAtUnix: out.Data.PremiumUntil}, nil
}

func (p *allDebridProvider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	cleaned := cleanHashes(hashes)
	if len(cleaned) == 0 {
		return out, nil
	}
	form := url.Values{}
	for _, h := range cleaned {
		form.Add("magnets[]", h)
	}
	data, err := p.http.do(ctx, http.MethodPost, "/magnet/instant", form)
	if err != nil {
		return out, err
	}
	var parsed struct {
		Data struct {
			Magnets []struct {
				Hash    string `json:"hash"`
				Instant bool   `json:"instant"`
				Files   []struct {
					Name string `json:"n"`
					Size uint64 `json:"s"`
				} `json:"files"`
			} `json:"magnets"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &parsed); err != nil {
		return out, err
	}
	for _, m := range parsed.Data.Magnets {
		h := strings.ToLower(strings.TrimSpace(m.Hash))
		if h == "" {
			continue
		}
		files := make([]DebridFileEntry, 0, len(m.Files))
		for i, f := range m.Files {
			files = append(files, DebridFileEntry{Index: int32(i), Path: f.Name, SizeBytes: f.Size})
		}
		out[h] = DebridAvailability{Cached: m.Instant, Files: files}
	}
	for _, h := range cleaned {
		if _, ok := out[h]; !ok {
			out[h] = DebridAvailability{}
		}
	}
	return out, nil
}

func (p *allDebridProvider) ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" && req.InfoHashV1 != "" {
		magnet = "magnet:?xt=urn:btih:" + strings.ToLower(req.InfoHashV1)
	}
	if magnet == "" {
		return DebridLink{}, errors.New("alldebrid needs a magnet or v1 info hash")
	}
	data, err := p.http.do(ctx, http.MethodPost, "/magnet/upload", url.Values{"magnets[]": {magnet}})
	if err != nil {
		return DebridLink{}, err
	}
	var uploaded struct {
		Data struct {
			Magnets []struct {
				ID   int64  `json:"id"`
				Hash string `json:"hash"`
			} `json:"magnets"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &uploaded); err != nil || len(uploaded.Data.Magnets) == 0 {
		return DebridLink{}, ErrDebridUnavailable
	}
	id := uploaded.Data.Magnets[0].ID
	if id == 0 {
		return DebridLink{}, ErrDebridUnavailable
	}
	deadline := time.Now().Add(25 * time.Second)
	var link string
	for {
		if err := sleepCtx(ctx, 800*time.Millisecond); err != nil {
			return DebridLink{}, err
		}
		data, err := p.http.do(ctx, http.MethodGet, "/magnet/status?id="+strconv.FormatInt(id, 10), nil)
		if err != nil {
			return DebridLink{}, err
		}
		var status struct {
			Data struct {
				Magnets struct {
					Status string `json:"status"`
					Files  []struct {
						Name string `json:"n"`
						Size uint64 `json:"s"`
						Link string `json:"l"`
					} `json:"files"`
				} `json:"magnets"`
			} `json:"data"`
		}
		if err := decodeJSON(data, &status); err != nil {
			return DebridLink{}, err
		}
		for _, f := range status.Data.Magnets.Files {
			if providerFileMatches(f.Name, f.Size, req) && strings.TrimSpace(f.Link) != "" {
				link = strings.TrimSpace(f.Link)
				break
			}
		}
		if link != "" {
			break
		}
		if time.Now().After(deadline) {
			return DebridLink{}, ErrDebridNoCache
		}
	}
	data, err = p.http.do(ctx, http.MethodPost, "/link/unlock", url.Values{"link": {link}})
	if err != nil {
		return DebridLink{}, err
	}
	var unlocked struct {
		Data struct {
			Link string `json:"link"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &unlocked); err != nil || strings.TrimSpace(unlocked.Data.Link) == "" {
		return DebridLink{}, ErrDebridUnavailable
	}
	return DebridLink{URL: unlocked.Data.Link, SizeBytes: req.SizeBytes}, nil
}

// ---------------------------------------------------------------------------
// Generic compatible adapter (our documented simple contract)
// ---------------------------------------------------------------------------

type genericDebridProvider struct {
	cfg  DebridProviderConfig
	http *debridHTTP
}

func newGenericDebridProvider(cfg DebridProviderConfig, base, agent string) (DebridProvider, error) {
	if err := ValidateProviderBaseURL(base); err != nil {
		return nil, err
	}
	return &genericDebridProvider{cfg: cfg, http: newDebridHTTP(nil, base, cfg.Token, agent, cfg.ID, cfg.Metrics)}, nil
}

func (p *genericDebridProvider) ID() string                 { return p.cfg.ID }
func (p *genericDebridProvider) Kind() string               { return "generic" }
func (p *genericDebridProvider) Name() string               { return p.cfg.Name }
func (p *genericDebridProvider) Priority() int              { return p.cfg.Priority }
func (p *genericDebridProvider) SupportsInstantCheck() bool { return true }
func (p *genericDebridProvider) SupportsPerFileLink() bool  { return true }

func (p *genericDebridProvider) TestAccount(ctx context.Context) (DebridAccount, error) {
	data, err := p.http.do(ctx, http.MethodGet, "/account", nil)
	if err != nil {
		return DebridAccount{}, err
	}
	var out struct {
		Label   string `json:"label"`
		Plan    string `json:"plan"`
		Expires int64  `json:"expires_at_unix"`
	}
	if err := decodeJSON(data, &out); err != nil {
		return DebridAccount{}, err
	}
	return DebridAccount{Label: out.Label, Plan: out.Plan, ExpiresAtUnix: out.Expires}, nil
}

func (p *genericDebridProvider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	cleaned := cleanHashes(hashes)
	if len(cleaned) == 0 {
		return out, nil
	}
	data, err := p.http.do(ctx, http.MethodGet, "/availability?hashes="+url.QueryEscape(strings.Join(cleaned, ",")), nil)
	if err != nil {
		return out, err
	}
	var parsed struct {
		Results map[string]struct {
			Cached bool `json:"cached"`
			Files  []struct {
				Index int32  `json:"index"`
				Path  string `json:"path"`
				Size  uint64 `json:"size"`
			} `json:"files"`
		} `json:"results"`
	}
	if err := decodeJSON(data, &parsed); err != nil {
		return out, err
	}
	for h, r := range parsed.Results {
		files := make([]DebridFileEntry, 0, len(r.Files))
		for _, f := range r.Files {
			files = append(files, DebridFileEntry{Index: f.Index, Path: f.Path, SizeBytes: f.Size})
		}
		out[strings.ToLower(h)] = DebridAvailability{Cached: r.Cached, Files: files}
	}
	return out, nil
}

func (p *genericDebridProvider) ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error) {
	payload := map[string]any{
		"info_hash":  req.InfoHashV1,
		"magnet_uri": req.MagnetURI,
		"file_path":  req.FilePath,
		"size_bytes": req.SizeBytes,
		"file_index": req.FileIndex,
	}
	raw, _ := json.Marshal(payload)
	if err := p.http.limiter.wait(ctx); err != nil {
		return DebridLink{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.http.base+"/resolve", strings.NewReader(string(raw)))
	if err != nil {
		return DebridLink{}, ErrDebridUnavailable
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", p.http.agent)
	if p.http.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.http.token)
	}
	resp, err := p.http.client.Do(httpReq)
	if err != nil {
		return DebridLink{}, ErrDebridUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return DebridLink{}, ErrDebridAuth
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return DebridLink{}, ErrDebridRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return DebridLink{}, ErrDebridUnavailable
	}
	var out struct {
		URL       string            `json:"url"`
		Headers   map[string]string `json:"headers"`
		SizeBytes uint64            `json:"size_bytes"`
		MimeType  string            `json:"mime_type"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || strings.TrimSpace(out.URL) == "" {
		return DebridLink{}, ErrDebridUnavailable
	}
	return DebridLink{URL: out.URL, Headers: out.Headers, SizeBytes: out.SizeBytes, MimeType: out.MimeType}, nil
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

func cleanHashes(hashes []string) []string {
	seen := make(map[string]struct{}, len(hashes))
	out := make([]string, 0, len(hashes))
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if len(h) != 40 {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

// providerFileMatches compares by normalized path suffix and exact size when known.
func providerFileMatches(path string, size uint64, req DebridLinkRequest) bool {
	if strings.TrimSpace(req.FilePath) == "" {
		return false
	}
	base := normalizedBaseName(req.FilePath)
	if normalizedBaseName(path) != base {
		return false
	}
	if req.SizeBytes > 0 && size > 0 && size != req.SizeBytes {
		return false
	}
	return true
}

func normalizedBaseName(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		path = path[i+1:]
	}
	path = strings.ToLower(strings.TrimSpace(path))
	path = strings.ReplaceAll(path, " ", "")
	return path
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
