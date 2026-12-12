package debuglog

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

const RedactedPlaceholder = "[REDACTED]"

var (
	querySecretRe = regexp.MustCompile(
		`(?i)([?&](?:apikey|api_key|jackett_apikey|token|access_token|auth|password|pass|passphrase|secret|api_secret|session_key|session|sig|key|policy|signature|x-amz-signature|x-amz-credential|x-amz-security-token|key-pair-id)=)([^&\s"'\]]+)`,
	)
	kvSecretRe = regexp.MustCompile(
		`(?i)(\b(?:apikey|api_key|jackett_apikey|api_secret|listenbrainz_token|lastfm_api_key|lastfm_api_secret|lastfm_session_key|theaudiodb_api_key|fanarttv_api_key|debrid_token|api_token|token|password|passphrase|recovery_passphrase|secret|mnemonic|pairing_uri|session_key|data_b64|private_key|x-amz-signature|x-amz-credential|x-amz-security-token|key-pair-id)\b\s*[:=]\s*)(?:"([^"]*)"|'([^']*)'|([^\s,;}\]]+))`,
	)
	jsonSecretRe = regexp.MustCompile(
		`(?i)("(?:apikey|api_key|jackett_apikey|api_secret|listenbrainz_token|lastfm_api_key|lastfm_api_secret|lastfm_session_key|theaudiodb_api_key|fanarttv_api_key|debrid_token|api_token|token|password|passphrase|recovery_passphrase|secret|mnemonic|pairing_uri|session_key|data_b64|private_key|x-amz-signature|x-amz-credential|x-amz-security-token|key-pair-id|https_url|http_headers|share|shares)"\s*:\s*)"([^"]*)"`,
	)
	bearerRe     = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]+)`)
	pairingURIRe = regexp.MustCompile(`(?i)peerpolis://pair[^\s"'\]]*`)
	shamirRe     = regexp.MustCompile(`(?i)\b(?:pp-share|shamir|share\d+)[-_][A-Za-z0-9._+/=-]{8,}\b`)
)

// IsSensitiveKey reports whether an attribute, query parameter, or JSON key
// could carry credentials, API keys, tokens, mnemonics, or recovery shares.
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	switch k {
	case "apikey", "api_key", "jackett_apikey", "api_secret", "token", "access_token",
		"refresh_token", "password", "pass", "passphrase", "recovery_passphrase",
		"secret", "mnemonic", "shamir", "share", "shares", "pairing_uri",
		"session_key", "authorization", "cookie", "set-cookie", "x-api-key",
		"data_b64", "private_key", "recovery_key", "seed", "seed_phrase",
		"listenbrainz_token", "lastfm_api_key", "lastfm_api_secret", "lastfm_session_key",
		"theaudiodb_api_key", "fanarttv_api_key", "acoustid_api_key", "debrid_token",
		"api_token", "x-amz-signature", "x-amz-credential", "x-amz-security-token",
		"key-pair-id", "https_url", "http_headers", "stream_url", "download_url",
		"magnet_uri", "trackers", "tracker_url", "tracker_urls",
		"candidate_id", "local_path", "file_path", "user_agent", "binary_path", "ffmpeg_path",
		"yt_dlp_url", "googlevideo_url":
		return true
	}
	for _, needle := range []string{
		"apikey", "api_key", "api_secret", "password", "passphrase",
		"secret", "token", "mnemonic", "shamir", "pairing_uri",
		"session_key", "private_key", "authorization", "data_b64",
	} {
		if strings.Contains(k, needle) {
			return true
		}
	}
	return false
}

// IsSensitiveCommand reports whether a CoreBridge RPC carries sensitive payloads
// whose request or response body must never be recorded verbatim.
func IsSensitiveCommand(cmd string) bool {
	c := strings.ToLower(strings.TrimSpace(cmd))
	switch {
	case strings.HasPrefix(c, "identity."):
		return true
	case strings.HasPrefix(c, "scrobble."):
		return true
	case c == "settings.get" || c == "settings.update":
		return true
	case strings.HasPrefix(c, "addons."):
		return true
	case strings.HasPrefix(c, "youtube."):
		// UI M38: YouTube Music searches, binary paths, config, and stream metadata are sensitive.
		return true
	case strings.HasPrefix(c, "debrid."):
		return true
	case strings.HasPrefix(c, "globalShares."):
		return true
	case strings.HasPrefix(c, "storage."):
		return true
	case strings.HasPrefix(c, "trackers."):
		return true
	case strings.HasPrefix(c, "search.history."):
		return true
	case strings.HasPrefix(c, "playback.state."):
		// UI M56: the session payload carries queue titles/artists and a local
		// cover_path; debug traces and exports must never retain it.
		return true
	case strings.HasPrefix(c, "continuity."):
		// UI M71: the continuity payloads carry device names, queue titles and
		// artists; debug traces and exports must never retain them.
		return true
	case strings.HasPrefix(c, "remote."):
		// UI M70: remote playback payloads carry device/controller names and the
		// now-playing title/artist; debug traces and exports must never retain them.
		return true
	case strings.HasPrefix(c, "library.playlists.import"):
		// UI M57: the import payload carries a local_path and the file's
		// artist/title entries; debug traces and exports must never retain it.
		return true
	case strings.HasPrefix(c, "library.import."):
		// UI M69: provider import payloads carry a local_path and external
		// artist/title rows; the whole family is redacted verbatim.
		return true
	case c == "library.playlists.export" || c == "library.playlists.exportsave":
		// UI M69: an exported playlist carries user titles/artists and the save
		// command carries a local path; neither may reach a debug export.
		return true
	case c == "catalog.search":
		// UI M30: search text is user data; debug payloads must not retain it.
		return true
	case c == "clipboard.tracker":
		return true
	case strings.HasPrefix(c, "transfers.close"):
		return true
	case strings.HasPrefix(c, "diagnostics.bundle."):
		// UI M68: the preview/save payloads carry the whole diagnostics bundle,
		// which must never be retained in command traces or exports.
		return true
	case strings.HasPrefix(c, "transfers.list"), strings.HasPrefix(c, "transfers.peers"):
		// UI M61.1: these payloads carry local album/artist identity alongside
		// info hashes, so debug traces must never retain them verbatim.
		return true
	default:
		return false
	}
}

// SanitizeURL returns a copy of rawURL with credentials and secret query
// parameters replaced by [REDACTED].
func SanitizeURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return SanitizeText(trimmed)
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			u.User = url.UserPassword(u.User.Username(), RedactedPlaceholder)
		}
	}
	if u.RawQuery != "" {
		q := u.Query()
		modified := false
		for k := range q {
			if IsSensitiveKey(k) || strings.EqualFold(k, "key") || strings.EqualFold(k, "auth") || strings.EqualFold(k, "sig") {
				q.Set(k, RedactedPlaceholder)
				modified = true
			}
		}
		if modified {
			u.RawQuery = q.Encode()
		}
	}
	return SanitizeText(u.String())
}

// SanitizeProviderURL collapses a provider/CDN link to scheme://host/[REDACTED].
// Debrid links routinely carry the credential in the path, which SanitizeURL cannot
// distinguish from a normal path segment.
func SanitizeProviderURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return SanitizeText(trimmed)
	}
	return u.Scheme + "://" + u.Host + "/[REDACTED]"
}

// SanitizeText scrubs known secret patterns (query secrets, tokens, mnemonics,
// Shamir shares, pairing URIs, and key=value pairs) from arbitrary text.
func SanitizeText(s string) string {
	if s == "" {
		return ""
	}
	out := pairingURIRe.ReplaceAllString(s, "peerpolis://pair?[REDACTED]")
	out = querySecretRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = jsonSecretRe.ReplaceAllString(out, `${1}"`+RedactedPlaceholder+`"`)
	out = kvSecretRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = bearerRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = shamirRe.ReplaceAllString(out, RedactedPlaceholder)
	return out
}

// SanitizeAny recursively redacts sensitive keys and text values inside
// arbitrary JSON-compatible data structures.
func SanitizeAny(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return SanitizeText(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if IsSensitiveKey(k) {
				if strVal, ok := val.(string); ok && strings.TrimSpace(strVal) == "" {
					out[k] = ""
				} else {
					out[k] = RedactedPlaceholder
				}
				continue
			}
			out[k] = SanitizeAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = SanitizeAny(item)
		}
		return out
	default:
		return v
	}
}

// SanitizeJSONBytes parses raw JSON (when valid), recursively redacts sensitive
// keys and patterns, compacts it, and truncates to maxLen runes.
func SanitizeJSONBytes(raw []byte, maxLen int) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return ""
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
		sanitized := SanitizeAny(parsed)
		if encoded, err := json.Marshal(sanitized); err == nil {
			return truncateRunes(string(encoded), maxLen)
		}
	}
	return truncateRunes(SanitizeText(trimmed), maxLen)
}

// SummarizeValue marshals v to JSON (best effort), redacts secrets, and truncates to maxLen.
func SummarizeValue(v any, maxLen int) string {
	if v == nil {
		return ""
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return truncateRunes(SanitizeText(err.Error()), maxLen)
	}
	return SanitizeJSONBytes(raw, maxLen)
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}
