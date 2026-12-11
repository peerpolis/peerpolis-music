package app

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

// UI Milestone 68: update check against a signed release manifest.
//
// The check is client-local and deliberately has no download or install path:
// it fetches one manifest and its detached Ed25519 signature, verifies the
// signature when a key is pinned, compares SemVer versions and returns the
// constructed download page URL. It never writes a file and never invokes an
// installer.

const (
	updateManifestURLStable = "https://github.com/peerpolis/peerpolis-music/releases/latest/download/update-manifest.json"
	updateManifestURLBeta   = "https://github.com/peerpolis/peerpolis-music/releases/download/beta/update-manifest.json"

	updateManifestMaxBytes  = 256 << 10
	updateSignatureMaxBytes = 4 << 10
	updateMaxReleases       = 200
	updateSuccessTTL        = 6 * time.Hour
	updateFailureTTL        = 5 * time.Minute
	updateForceMinInterval  = 30 * time.Second
)

var (
	errUpdateNotPublished     = errors.New("update manifest not published")
	errUpdateUnsafeRedirect   = errors.New("unsafe update redirect")
	errUpdateResponseTooLarge = errors.New("update response too large")
)

// UpdateCheckResult is the stable JSON contract consumed by Settings/About.
type UpdateCheckResult struct {
	State           string `json:"state"`
	Reason          string `json:"reason"`
	CurrentVersion  string `json:"current_version"`
	Channel         string `json:"channel"`
	LatestVersion   string `json:"latest_version"`
	SignatureStatus string `json:"signature_status"`
	DownloadPageURL string `json:"download_page_url"`
	CheckedAt       string `json:"checked_at"`
	FromCache       bool   `json:"from_cache"`
	Message         string `json:"message"`
}

type updateManifest struct {
	Schema      int             `json:"schema"`
	KeyID       string          `json:"key_id"`
	Channel     string          `json:"channel"`
	GeneratedAt string          `json:"generated_at"`
	Releases    []updateRelease `json:"releases"`
}

type updateRelease struct {
	Version    string           `json:"version"`
	Channel    string           `json:"channel"`
	Prerelease bool             `json:"prerelease"`
	ReleasedAt string           `json:"released_at"`
	Artifacts  []updateArtifact `json:"artifacts"`
}

type updateArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type updateSemver struct {
	major, minor, patch int
	pre                 []string
}

func parseUpdateSemver(raw string) (updateSemver, error) {
	var v updateSemver
	text := strings.TrimSpace(raw)
	if text == "" {
		return v, errors.New("empty version")
	}
	if i := strings.IndexByte(text, '+'); i >= 0 {
		text = text[:i]
	}
	core := text
	pre := ""
	if i := strings.IndexByte(text, '-'); i >= 0 {
		core = text[:i]
		pre = text[i+1:]
		if pre == "" {
			return v, fmt.Errorf("version %q has an empty prerelease", raw)
		}
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("version %q is not semver", raw)
	}
	nums := make([]int, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return v, fmt.Errorf("version %q has an invalid numeric component", raw)
		}
		for _, c := range part {
			if c < '0' || c > '9' {
				return v, fmt.Errorf("version %q has a non-numeric component", raw)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n > 999 {
			return v, fmt.Errorf("version %q is out of range", raw)
		}
		nums[i] = n
	}
	v.major, v.minor, v.patch = nums[0], nums[1], nums[2]
	if pre != "" {
		preParts := strings.Split(pre, ".")
		for _, p := range preParts {
			if p == "" {
				return v, fmt.Errorf("version %q has an empty prerelease identifier", raw)
			}
			for _, c := range p {
				if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && c != '-' {
					return v, fmt.Errorf("version %q has an invalid prerelease identifier", raw)
				}
			}
		}
		v.pre = preParts
	}
	return v, nil
}

func compareUpdateSemver(a, b updateSemver) int {
	if a.major != b.major {
		return sign(a.major - b.major)
	}
	if a.minor != b.minor {
		return sign(a.minor - b.minor)
	}
	if a.patch != b.patch {
		return sign(a.patch - b.patch)
	}
	if len(a.pre) == 0 && len(b.pre) == 0 {
		return 0
	}
	if len(a.pre) == 0 {
		return 1
	}
	if len(b.pre) == 0 {
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		ai, aerr := strconv.Atoi(a.pre[i])
		bi, berr := strconv.Atoi(b.pre[i])
		switch {
		case aerr == nil && berr == nil:
			if ai != bi {
				return sign(ai - bi)
			}
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if a.pre[i] != b.pre[i] {
				if a.pre[i] < b.pre[i] {
					return -1
				}
				return 1
			}
		}
	}
	return sign(len(a.pre) - len(b.pre))
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	if n > 0 {
		return 1
	}
	return 0
}

func updateManifestURL(channel string) string {
	if channel == "beta" {
		return updateManifestURLBeta
	}
	return updateManifestURLStable
}

func updateDownloadPageURL(ver string) string {
	return "https://github.com/peerpolis/peerpolis-music/releases/tag/v" + ver
}

// updateSource fetches the signed manifest bytes for a channel. Tests inject a
// deterministic fake; production uses httpsUpdateSource.
type updateSource interface {
	FetchManifest(ctx context.Context, channel string) ([]byte, error)
	FetchSignature(ctx context.Context, channel string) ([]byte, error)
}

type httpsUpdateSource struct {
	client *http.Client
}

func newHTTPSUpdateSource() *httpsUpdateSource {
	return &httpsUpdateSource{client: &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errUpdateUnsafeRedirect
			}
			if req.URL.Scheme != "https" {
				return errUpdateUnsafeRedirect
			}
			host := strings.ToLower(req.URL.Hostname())
			if host != "github.com" && !strings.HasSuffix(host, ".githubusercontent.com") {
				return errUpdateUnsafeRedirect
			}
			return nil
		},
	}}
}

func (s *httpsUpdateSource) FetchManifest(ctx context.Context, channel string) ([]byte, error) {
	return s.fetch(ctx, updateManifestURL(channel), updateManifestMaxBytes)
}

func (s *httpsUpdateSource) FetchSignature(ctx context.Context, channel string) ([]byte, error) {
	return s.fetch(ctx, updateManifestURL(channel)+".sig", updateSignatureMaxBytes)
}

func (s *httpsUpdateSource) fetch(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return nil, errUpdateUnsafeRedirect
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", metadata.DefaultUserAgent(version.Release()))
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errUpdateNotPublished
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("update endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errUpdateResponseTooLarge
	}
	return body, nil
}

type updateCacheEntry struct {
	result  UpdateCheckResult
	expires time.Time
	attempt time.Time
}

// handleUpdateCheck serves the "update.check" command. It never writes to
// disk, never downloads an artifact and never emits an event.
func (r *Router) handleUpdateCheck(store *config.SettingsStore, reqJSON []byte) []byte {
	var req struct {
		Channel string `json:"channel,omitempty"`
		Force   bool   `json:"force,omitempty"`
	}
	if err := decodeOptionalObject(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	if channel != "stable" && channel != "beta" {
		channel = "stable"
		if store != nil {
			channel = store.Get().Desktop.UpdateChannel
		}
	}
	now := time.Now
	if r.desktopNow != nil {
		now = r.desktopNow
	}
	nowTime := now()

	r.updateMu.Lock()
	if r.updateCache == nil {
		r.updateCache = make(map[string]updateCacheEntry)
	}
	if entry, ok := r.updateCache[channel]; ok {
		fresh := nowTime.Before(entry.expires)
		tooSoon := req.Force && !entry.attempt.IsZero() && nowTime.Sub(entry.attempt) < updateForceMinInterval
		if fresh && (!req.Force || tooSoon) {
			entry.result.FromCache = true
			r.updateMu.Unlock()
			return EncodeOK(entry.result)
		}
	}
	r.updateMu.Unlock()

	result, ttl := r.performUpdateCheck(channel, nowTime)
	result.FromCache = false

	r.updateMu.Lock()
	r.updateCache[channel] = updateCacheEntry{result: result, expires: nowTime.Add(ttl), attempt: nowTime}
	r.updateMu.Unlock()

	return EncodeOK(result)
}

func (r *Router) performUpdateCheck(channel string, now time.Time) (UpdateCheckResult, time.Duration) {
	result := UpdateCheckResult{
		State:           "check_failed",
		CurrentVersion:  version.Release(),
		Channel:         channel,
		SignatureStatus: "unverified",
		CheckedAt:       now.UTC().Format(time.RFC3339),
	}
	source := r.updateSource
	if source == nil {
		source = newHTTPSUpdateSource()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	rawManifest, err := source.FetchManifest(ctx, channel)
	if err != nil {
		return updateFailure(result, err), updateFailureTTL
	}
	if len(rawManifest) > updateManifestMaxBytes {
		return updateInvalidManifest(result, "manifest_too_large"), updateFailureTTL
	}
	var manifest updateManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return updateInvalidManifest(result, "manifest_json"), updateFailureTTL
	}
	if manifest.Schema != 1 {
		return updateInvalidManifest(result, "manifest_schema"), updateFailureTTL
	}

	rawSig, sigErr := source.FetchSignature(ctx, channel)
	if sigErr != nil && !errors.Is(sigErr, errUpdateNotPublished) {
		return updateFailure(result, sigErr), updateFailureTTL
	}
	keys := r.updateKeys
	if keys == nil {
		keys = releaseUpdateKeys
	}
	signatureStatus := "unverified"
	if len(rawSig) > 0 && len(keys) > 0 && manifest.KeyID != "" {
		key, ok := keys[manifest.KeyID]
		if ok {
			signatureStatus = "invalid"
			sig, decErr := decodeUpdateSignature(rawSig)
			if decErr == nil && ed25519.Verify(key, rawManifest, sig) {
				signatureStatus = "verified"
			}
		}
	}
	result.SignatureStatus = signatureStatus
	if signatureStatus == "invalid" {
		result.State = "check_failed"
		result.Reason = "invalid_signature"
		return result, updateFailureTTL
	}

	latest, relErr := selectLatestUpdateRelease(manifest, channel)
	if relErr != nil {
		return updateInvalidManifest(result, relErr.Error()), updateFailureTTL
	}
	current, curErr := parseUpdateSemver(version.Release())
	if curErr != nil {
		return updateInvalidManifest(result, "current_version"), updateFailureTTL
	}
	if latest == "" {
		result.State = "up_to_date"
		result.Reason = "current"
		return result, updateSuccessTTL
	}
	latestVersion, _ := parseUpdateSemver(latest)
	result.LatestVersion = latest
	result.DownloadPageURL = updateDownloadPageURL(latest)
	switch cmp := compareUpdateSemver(latestVersion, current); {
	case cmp <= 0:
		result.LatestVersion = ""
		result.DownloadPageURL = ""
		result.State = "up_to_date"
		result.Reason = "current"
	case signatureStatus == "verified":
		result.State = "update_available"
		result.Reason = "verified"
	default:
		result.State = "unverified"
		result.Reason = "no_pinned_key"
	}
	return result, updateSuccessTTL
}

func updateFailure(result UpdateCheckResult, err error) UpdateCheckResult {
	result.State = "check_failed"
	switch {
	case errors.Is(err, errUpdateNotPublished):
		result.Reason = "not_published"
	case errors.Is(err, errUpdateUnsafeRedirect), errors.Is(err, errUpdateResponseTooLarge):
		result.Reason = "unsafe_redirect"
	case isOfflineError(err):
		result.Reason = "offline"
	default:
		result.Reason = "http"
	}
	return result
}

func updateInvalidManifest(result UpdateCheckResult, reason string) UpdateCheckResult {
	result.State = "check_failed"
	result.Reason = "invalid_manifest"
	result.Message = reason
	return result
}

func isOfflineError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func decodeUpdateSignature(raw []byte) ([]byte, error) {
	text := strings.TrimSpace(string(raw))
	sig, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, errors.New("signature must be 64 bytes")
	}
	return sig, nil
}

// selectLatestUpdateRelease validates the channel rules and returns the
// highest offered version for the channel (empty when none is newer).
func selectLatestUpdateRelease(manifest updateManifest, channel string) (string, error) {
	if len(manifest.Releases) > updateMaxReleases {
		return "", errors.New("manifest_too_many_releases")
	}
	if manifest.Channel != "" && manifest.Channel != channel {
		return "", errors.New("manifest_channel_mismatch")
	}
	seen := make(map[string]bool, len(manifest.Releases))
	var latest string
	var latestVer updateSemver
	for _, rel := range manifest.Releases {
		ver, err := parseUpdateSemver(rel.Version)
		if err != nil {
			return "", errors.New("manifest_version")
		}
		if seen[rel.Version] {
			return "", errors.New("manifest_duplicate_version")
		}
		seen[rel.Version] = true
		switch rel.Channel {
		case "stable":
			if rel.Prerelease || len(ver.pre) > 0 {
				return "", errors.New("manifest_prerelease_on_stable")
			}
		case "beta":
			if channel != "beta" {
				return "", errors.New("manifest_beta_on_stable")
			}
			if !rel.Prerelease && len(ver.pre) > 0 {
				return "", errors.New("manifest_prerelease_flag")
			}
		default:
			return "", errors.New("manifest_release_channel")
		}
		for _, art := range rel.Artifacts {
			if len(art.SHA256) != 64 || strings.ToLower(art.SHA256) != art.SHA256 {
				return "", errors.New("manifest_artifact_sha256")
			}
			if !isLowerHex(art.SHA256) || art.Size < 0 {
				return "", errors.New("manifest_artifact")
			}
		}
		if latest == "" || compareUpdateSemver(ver, latestVer) > 0 {
			latest = rel.Version
			latestVer = ver
		}
	}
	return latest, nil
}

func isLowerHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func decodeOptionalObject(raw []byte, dst any) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid request: %w", err)
	}
	return nil
}
