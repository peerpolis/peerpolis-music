package library

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// OfflineScopeKey returns the stable UI key for a pin scope.
func OfflineScopeKey(scopeType, scopeID, trackKey string) string {
	st := strings.ToLower(strings.TrimSpace(scopeType))
	sid := strings.TrimSpace(scopeID)
	tk := strings.TrimSpace(trackKey)
	if st == OfflineScopeTrack && sid == "" {
		sid = tk
	}
	if st == OfflineScopeLiked && sid == "" {
		sid = OfflineScopeLiked
	}
	if st == "" {
		return ""
	}
	return st + ":" + sid
}

// OfflineScopeState derives the aggregate state of a scope snapshot.
func OfflineScopeState(total, completed, failed, canceled, pending int) string {
	switch {
	case total == 0:
		return "error"
	case canceled > 0 && completed == 0:
		return "canceled"
	case completed == total:
		return "done"
	case completed > 0 && failed+canceled > 0:
		return "partial"
	case failed+canceled > 0 && completed == 0:
		return "error"
	case pending > 0:
		return "downloading"
	default:
		return "downloading"
	}
}

// OfflinePercent clamps a byte/track percentage; -1 means unknown.
func OfflinePercent(done, total int64) int {
	if total <= 0 {
		if done > 0 {
			return -1
		}
		return 0
	}
	p := int(done * 100 / total)
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// OfflineProgressText formats the canonical progress copy.
func OfflineProgressText(completed, total, percent int) string {
	if total <= 0 {
		return ""
	}
	if percent < 0 {
		return fmt.Sprintf("%d/%d", completed, total)
	}
	return fmt.Sprintf("%d/%d • %d%%", completed, total, percent)
}

// OfflineTrackProgressText formats a track badge value.
func OfflineTrackProgressText(percent int) string {
	if percent < 0 {
		return "…"
	}
	return fmt.Sprintf("%d%%", percent)
}

// IsLoopbackStreamURL reports whether a download URL is local enough to be trusted.
func IsLoopbackStreamURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "file":
		return true
	case "http", "https":
		host := strings.ToLower(u.Hostname())
		return host == "127.0.0.1" || host == "::1" || host == "localhost" ||
			strings.HasPrefix(host, "127.")
	default:
		return false
	}
}

// OfflineErrorInfo maps a low-level error to a stable code and sanitized user copy.
// The raw error is never returned.
func OfflineErrorInfo(err error) (code, text string) {
	switch {
	case err == nil:
		return "", ""
	case errors.Is(err, context.Canceled), errors.Is(err, ErrOfflineCanceled):
		return "canceled", "Download canceled."
	case errors.Is(err, ErrOfflineNoSource):
		return "no_source", "No downloadable source found."
	case errors.Is(err, ErrOfflineTier4Disabled):
		return "tier4_unavailable", "This peerpolisd build cannot stream external sources."
	case errors.Is(err, ErrOfflineDebridFailed):
		return "debrid_unavailable", "Debrid source is unavailable. Check Addons."
	case errors.Is(err, ErrOfflineUnsafeURL):
		return "unsafe_url", "This source is not a local peerpolisd stream."
	case errors.Is(err, os.ErrPermission):
		return "permission", "Cannot write to the offline music folder."
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "network", "Network error while downloading."
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "offline mode"):
		return "offline_mode", "Offline mode is on. Turn it off to download."
	case strings.Contains(msg, "not connected"), strings.Contains(msg, "daemon"):
		return "daemon_offline", "peerpolisd is not connected."
	case strings.Contains(msg, "permission"), strings.Contains(msg, "read-only file system"):
		return "permission", "Cannot write to the offline music folder."
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "connection"), strings.Contains(msg, "http"):
		return "network", "Network error while downloading."
	}
	return "unknown", "Download failed."
}

func offlineDBErrorText(err error) string {
	code, text := OfflineErrorInfo(err)
	if code == "" {
		return ""
	}
	if text == "" {
		return code
	}
	return code + ": " + text
}

// SanitizeStoredOfflineError keeps already-sanitized codes and maps legacy raw text
// to safe copy without exposing the original value.
func SanitizeStoredOfflineError(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if i := strings.Index(trimmed, ":"); i > 0 {
		code := trimmed[:i]
		switch code {
		case "canceled", "no_source", "tier4_unavailable", "debrid_unavailable",
			"unsafe_url", "offline_mode", "daemon_offline", "network", "permission", "unknown",
			"candidate_expired", "candidate_mismatch":
			return trimmed
		}
	}
	_, text := OfflineErrorInfo(errors.New(trimmed))
	if text == "" {
		return "Download failed."
	}
	return text
}
