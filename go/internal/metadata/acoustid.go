package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultFpcalcTimeout    = 15 * time.Second
	defaultFpcalcMaxStdout  = 1 << 20 // 1 MiB
	defaultFpcalcMaxStderr  = 64 << 10
	defaultScanFolderMaxNum = 200
)

// AcoustIDStatus describes whether fpcalc (Chromaprint) and an AcoustID API key are ready.
type AcoustIDStatus struct {
	Available        bool   `json:"available"`
	FpcalcPath       string `json:"fpcalc_path,omitempty"`
	APIKeyConfigured bool   `json:"api_key_configured"`
	Message          string `json:"message"`
}

// AcoustIDMatch represents the highest-confidence MusicBrainz recording match returned by AcoustID.
type AcoustIDMatch struct {
	AcoustID      string  `json:"acoustid,omitempty"`
	Confidence    float64 `json:"confidence"`
	RecordingMBID string  `json:"recording_mbid"`
	Title         string  `json:"title"`
	ArtistMBID    string  `json:"artist_mbid,omitempty"`
	ArtistName    string  `json:"artist_name,omitempty"`
	AlbumMBID     string  `json:"album_mbid,omitempty"`
	AlbumTitle    string  `json:"album_title,omitempty"`
	DurationSec   int     `json:"duration_sec,omitempty"`
}

// AcoustIDFileResult holds fingerprinting & lookup results for a single audio file in ScanFolder.
type AcoustIDFileResult struct {
	FilePath      string  `json:"file_path"`
	RelativePath  string  `json:"relative_path"`
	DurationSec   int     `json:"duration_sec,omitempty"`
	Fingerprinted bool    `json:"fingerprinted"`
	Matched       bool    `json:"matched"`
	RecordingMBID string  `json:"recording_mbid,omitempty"`
	Title         string  `json:"title,omitempty"`
	ArtistMBID    string  `json:"artist_mbid,omitempty"`
	ArtistName    string  `json:"artist_name,omitempty"`
	AlbumMBID     string  `json:"album_mbid,omitempty"`
	AlbumTitle    string  `json:"album_title,omitempty"`
	Confidence    float64 `json:"confidence,omitempty"`
	Error         string  `json:"error,omitempty"`
}

// AcoustIDScanResult is returned by ScanFolder / acoustid.scanFolder.
type AcoustIDScanResult struct {
	Available        bool                 `json:"available"`
	APIKeyConfigured bool                 `json:"api_key_configured"`
	DirPath          string               `json:"dir_path"`
	TotalFiles       int                  `json:"total_files"`
	MatchedCount     int                  `json:"matched_count"`
	ErrorCount       int                  `json:"error_count"`
	Files            []AcoustIDFileResult `json:"files"`
	Warning          string               `json:"warning,omitempty"`
	Message          string               `json:"message,omitempty"`
}

// AcoustIDClient performs zero-CGo audio fingerprinting by invoking fpcalc directly via
// exec.CommandContext and querying the AcoustID lookup API through RateLimitedHTTPClient (<= 3 req/sec).
type AcoustIDClient struct {
	mu             sync.RWMutex
	baseURL        string
	apiKey         string
	fpcalcOverride string
	fpcalcPrefix   []string // optional prefix args (used by hermetic TestHelperProcess)
	fpcalcExtraEnv []string
	http           *RateLimitedHTTPClient
	perFileTimeout time.Duration
	maxStdoutBytes int
	lookPathFn     func(file string) (string, error)
}

// NewAcoustIDClient constructs a pure-Go AcoustID client.
func NewAcoustIDClient(baseURL, apiKey, fpcalcPath string, httpClient *RateLimitedHTTPClient) *AcoustIDClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultEndpoints().AcoustID
	}
	if httpClient == nil {
		httpClient = NewRateLimitedHTTPClient("", nil)
	}
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		// Enforce <= 3 req/sec on the configured AcoustID endpoint host.
		httpClient.SetHostInterval(u.Host, AcoustIDMinInterval)
	}
	return &AcoustIDClient{
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:         strings.TrimSpace(apiKey),
		fpcalcOverride: strings.TrimSpace(fpcalcPath),
		http:           httpClient,
		perFileTimeout: defaultFpcalcTimeout,
		maxStdoutBytes: defaultFpcalcMaxStdout,
		lookPathFn:     exec.LookPath,
	}
}

// UpdateConfig atomically updates the AcoustID API key and optional fpcalc path override.
func (c *AcoustIDClient) UpdateConfig(apiKey, fpcalcPath string) {
	c.mu.Lock()
	c.apiKey = strings.TrimSpace(apiKey)
	c.fpcalcOverride = strings.TrimSpace(fpcalcPath)
	c.mu.Unlock()
}

// WithFpcalcCommand overrides the fpcalc binary, prefix args, and extra env (for hermetic TestHelperProcess tests).
func (c *AcoustIDClient) WithFpcalcCommand(bin string, prefixArgs []string, extraEnv []string) *AcoustIDClient {
	c.mu.Lock()
	c.fpcalcOverride = strings.TrimSpace(bin)
	c.fpcalcPrefix = append([]string(nil), prefixArgs...)
	c.fpcalcExtraEnv = append([]string(nil), extraEnv...)
	c.mu.Unlock()
	return c
}

// WithLookPath overrides exec.LookPath (useful for testing missing fpcalc).
func (c *AcoustIDClient) WithLookPath(fn func(string) (string, error)) *AcoustIDClient {
	c.mu.Lock()
	if fn != nil {
		c.lookPathFn = fn
	} else {
		c.lookPathFn = exec.LookPath
	}
	c.mu.Unlock()
	return c
}

// WithPerFileTimeout overrides the per-file fpcalc timeout.
func (c *AcoustIDClient) WithPerFileTimeout(d time.Duration) *AcoustIDClient {
	if d > 0 {
		c.mu.Lock()
		c.perFileTimeout = d
		c.mu.Unlock()
	}
	return c
}

// WithMaxStdoutBytes overrides the stdout cap for fpcalc.
func (c *AcoustIDClient) WithMaxStdoutBytes(limit int) *AcoustIDClient {
	if limit > 0 {
		c.mu.Lock()
		c.maxStdoutBytes = limit
		c.mu.Unlock()
	}
	return c
}

func (c *AcoustIDClient) resolveFpcalc() (string, error) {
	c.mu.RLock()
	override := c.fpcalcOverride
	lookPath := c.lookPathFn
	c.mu.RUnlock()

	if override != "" {
		info, err := os.Stat(override)
		if err != nil {
			return "", fmt.Errorf("configured fpcalc not found: %w", err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("configured fpcalc path %q is a directory", override)
		}
		return override, nil
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	found, err := lookPath("fpcalc")
	if err != nil {
		return "", err
	}
	return found, nil
}

// Status checks whether fpcalc is available and whether an API key is configured.
func (c *AcoustIDClient) Status() AcoustIDStatus {
	c.mu.RLock()
	keyConfigured := c.apiKey != ""
	c.mu.RUnlock()

	bin, err := c.resolveFpcalc()
	if err != nil {
		return AcoustIDStatus{
			Available:        false,
			APIKeyConfigured: keyConfigured,
			Message:          "fpcalc (Chromaprint) not found. Install libchromaprint-tools / chromaprint or set the fpcalc path in Settings.",
		}
	}
	msg := "fpcalc ready."
	if !keyConfigured {
		msg = "fpcalc ready. Configure a free AcoustID API key in Settings to match MusicBrainz IDs."
	}
	return AcoustIDStatus{
		Available:        true,
		FpcalcPath:       bin,
		APIKeyConfigured: keyConfigured,
		Message:          msg,
	}
}

// FingerprintFile runs `fpcalc -json <filePath>` directly via exec.CommandContext (never sh -c)
// with a strict timeout and bounded stdout reader.
func (c *AcoustIDClient) FingerprintFile(ctx context.Context, filePath string) (int, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bin, err := c.resolveFpcalc()
	if err != nil {
		return 0, "", fmt.Errorf("fpcalc unavailable: %w", err)
	}

	c.mu.RLock()
	prefixArgs := append([]string(nil), c.fpcalcPrefix...)
	extraEnv := append([]string(nil), c.fpcalcExtraEnv...)
	timeout := c.perFileTimeout
	maxStdout := c.maxStdoutBytes
	c.mu.RUnlock()

	if timeout <= 0 {
		timeout = defaultFpcalcTimeout
	}
	if maxStdout <= 0 {
		maxStdout = defaultFpcalcMaxStdout
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := make([]string, 0, len(prefixArgs)+2)
	args = append(args, prefixArgs...)
	args = append(args, "-json", filePath)

	cmd := exec.CommandContext(runCtx, bin, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}

	stdoutBuf := &acoustIDCappedBuf{limit: maxStdout}
	stderrBuf := &acoustIDCappedBuf{limit: defaultFpcalcMaxStderr}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	runErr := cmd.Run()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return 0, "", fmt.Errorf("fpcalc timed out after %s", timeout)
	}
	if runCtx.Err() != nil {
		return 0, "", runCtx.Err()
	}
	if stdoutBuf.truncated {
		return 0, "", fmt.Errorf("fpcalc stdout exceeded %d byte limit", maxStdout)
	}
	if runErr != nil {
		errMsg := strings.TrimSpace(stderrBuf.buf.String())
		if errMsg != "" {
			return 0, "", fmt.Errorf("fpcalc failed: %s", errMsg)
		}
		return 0, "", fmt.Errorf("fpcalc failed: %w", runErr)
	}

	var parsed struct {
		Duration    float64 `json:"duration"`
		Fingerprint string  `json:"fingerprint"`
	}
	raw := bytes.TrimSpace(stdoutBuf.buf.Bytes())
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, "", fmt.Errorf("parse fpcalc json: %w", err)
	}
	fp := strings.TrimSpace(parsed.Fingerprint)
	durSec := int(math.Round(parsed.Duration))
	if fp == "" || durSec <= 0 {
		return 0, "", errors.New("fpcalc returned empty fingerprint or invalid duration")
	}
	return durSec, fp, nil
}

// LookupFingerprint queries the AcoustID lookup endpoint with strict rate limiting (<= 3 req/sec).
func (c *AcoustIDClient) LookupFingerprint(ctx context.Context, durationSec int, fingerprint string) (*AcoustIDMatch, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if durationSec <= 0 || strings.TrimSpace(fingerprint) == "" {
		return nil, errors.New("duration and fingerprint are required")
	}

	c.mu.RLock()
	baseURL := c.baseURL
	apiKey := c.apiKey
	c.mu.RUnlock()

	if apiKey == "" {
		return nil, errors.New("AcoustID API key is not configured")
	}

	form := url.Values{}
	form.Set("client", apiKey)
	form.Set("meta", "recordings releasegroups compress")
	form.Set("duration", strconv.Itoa(durationSec))
	form.Set("fingerprint", strings.TrimSpace(fingerprint))
	form.Set("format", "json")

	resp, err := c.http.Post(ctx, baseURL, "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	if err != nil {
		return nil, fmt.Errorf("acoustid lookup: %w", err)
	}

	var payload acoustIDLookupResponse
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("parse acoustid lookup response: %w", err)
	}
	if strings.ToLower(strings.TrimSpace(payload.Status)) != "ok" {
		msg := strings.TrimSpace(payload.Error.Message)
		if msg == "" {
			msg = "unknown error"
		}
		return nil, fmt.Errorf("acoustid api error: %s", msg)
	}

	var best *AcoustIDMatch
	for _, res := range payload.Results {
		for _, rec := range res.Recordings {
			recID := strings.TrimSpace(rec.ID)
			if recID == "" {
				continue
			}
			var artistMBID, artistName string
			if len(rec.Artists) > 0 {
				artistMBID = strings.TrimSpace(rec.Artists[0].ID)
				artistName = strings.TrimSpace(rec.Artists[0].Name)
			}
			var albumMBID, albumTitle string
			for _, rg := range rec.ReleaseGroups {
				if strings.TrimSpace(rg.Title) != "" {
					albumMBID = strings.TrimSpace(rg.ID)
					albumTitle = strings.TrimSpace(rg.Title)
					if strings.EqualFold(rg.Type, "Album") {
						break
					}
				}
			}
			cand := &AcoustIDMatch{
				AcoustID:      strings.TrimSpace(res.ID),
				Confidence:    res.Score,
				RecordingMBID: recID,
				Title:         strings.TrimSpace(rec.Title),
				ArtistMBID:    artistMBID,
				ArtistName:    artistName,
				AlbumMBID:     albumMBID,
				AlbumTitle:    albumTitle,
				DurationSec:   int(math.Round(rec.Duration)),
			}
			if best == nil || isBetterAcoustIDMatch(cand, best) {
				best = cand
			}
		}
	}
	return best, nil
}

func isBetterAcoustIDMatch(cand, cur *AcoustIDMatch) bool {
	if cand.Confidence != cur.Confidence {
		return cand.Confidence > cur.Confidence
	}
	scoreRichness := func(m *AcoustIDMatch) int {
		s := 0
		if m.Title != "" {
			s += 2
		}
		if m.ArtistName != "" {
			s += 2
		}
		if m.AlbumTitle != "" {
			s++
		}
		return s
	}
	return scoreRichness(cand) > scoreRichness(cur)
}

// ScanFolder scans all supported audio files in dirPath to preview canonical MusicBrainz IDs
// and clean tag suggestions before publishing a ShareMount or Channel release.
func (c *AcoustIDClient) ScanFolder(ctx context.Context, dirPath string) (AcoustIDScanResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	target := strings.TrimSpace(dirPath)
	st := c.Status()
	res := AcoustIDScanResult{
		Available:        st.Available,
		APIKeyConfigured: st.APIKeyConfigured,
		DirPath:          target,
		Files:            make([]AcoustIDFileResult, 0),
		Message:          st.Message,
	}
	if !st.Available {
		return res, nil
	}
	if target == "" {
		return res, errors.New("dir_path must not be empty")
	}

	info, err := os.Stat(target)
	if err != nil {
		return res, fmt.Errorf("stat %q: %w", target, err)
	}

	var audioFiles []string
	if !info.IsDir() {
		if isAcoustIDAudioExt(filepath.Ext(target)) {
			audioFiles = append(audioFiles, target)
		}
	} else {
		_ = filepath.WalkDir(target, func(p string, d os.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			if isAcoustIDAudioExt(filepath.Ext(d.Name())) {
				audioFiles = append(audioFiles, p)
				if len(audioFiles) >= defaultScanFolderMaxNum {
					return filepath.SkipAll
				}
			}
			return nil
		})
	}
	sort.Strings(audioFiles)
	res.TotalFiles = len(audioFiles)
	if len(audioFiles) == 0 {
		res.Warning = "No supported audio files (.flac, .opus, .ogg, .mp3, .m4a, .wav) found in folder."
		return res, nil
	}

	if !st.APIKeyConfigured {
		res.Warning = "AcoustID API key is not configured in Settings; fingerprinted locally without online MBID lookup."
	}

	for _, fpath := range audioFiles {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		rel := filepath.Base(fpath)
		if info.IsDir() {
			if r, relErr := filepath.Rel(target, fpath); relErr == nil {
				rel = filepath.ToSlash(r)
			}
		}

		item := AcoustIDFileResult{
			FilePath:     fpath,
			RelativePath: rel,
		}

		durSec, fp, fpErr := c.FingerprintFile(ctx, fpath)
		if fpErr != nil {
			item.Error = fpErr.Error()
			res.ErrorCount++
			res.Files = append(res.Files, item)
			continue
		}
		item.DurationSec = durSec
		item.Fingerprinted = true

		if st.APIKeyConfigured {
			match, lErr := c.LookupFingerprint(ctx, durSec, fp)
			if lErr != nil {
				item.Error = lErr.Error()
				res.ErrorCount++
			} else if match != nil {
				item.Matched = true
				item.RecordingMBID = match.RecordingMBID
				item.Title = match.Title
				item.ArtistMBID = match.ArtistMBID
				item.ArtistName = match.ArtistName
				item.AlbumMBID = match.AlbumMBID
				item.AlbumTitle = match.AlbumTitle
				item.Confidence = match.Confidence
				res.MatchedCount++
			}
		}
		res.Files = append(res.Files, item)
	}

	return res, nil
}

func isAcoustIDAudioExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".wav":
		return true
	default:
		return false
	}
}

type acoustIDLookupResponse struct {
	Status string `json:"status"`
	Error  struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Results []struct {
		ID         string  `json:"id"`
		Score      float64 `json:"score"`
		Recordings []struct {
			ID       string  `json:"id"`
			Title    string  `json:"title"`
			Duration float64 `json:"duration"`
			Artists  []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"artists"`
			ReleaseGroups []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"releasegroups"`
		} `json:"recordings"`
	} `json:"results"`
}

type acoustIDCappedBuf struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *acoustIDCappedBuf) Write(p []byte) (int, error) {
	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		_, _ = c.buf.Write(p[:rem])
		c.truncated = true
		return len(p), nil
	}
	return c.buf.Write(p)
}
