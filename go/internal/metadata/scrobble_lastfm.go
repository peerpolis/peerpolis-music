package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Last.fm API error codes that drive state transitions (see the official
// track.scrobble/auth.getSession documentation).
const (
	lastFMErrAuthFailed       = 4  // invalid authentication token / no permission
	lastFMErrInvalidSession   = 9  // session key no longer valid -> re-authenticate
	lastFMErrInvalidAPIKey    = 10 // the application credential is not valid
	lastFMErrServiceOffline   = 11 // transient
	lastFMErrInvalidSignature = 13 // wrong api_secret / signing bug
	lastFMErrTokenUnauth      = 14 // the user has not authorized the token yet (keep polling)
	lastFMErrTokenExpired     = 15 // token lifetime elapsed
	lastFMErrTemporary        = 16 // transient
	lastFMErrSuspendedAPIKey  = 26 // the application credential was suspended
	lastFMErrRateLimited      = 29 // per-IP rate limit
)

// lastFMError is a structured Last.fm API error.
type lastFMError struct {
	Code    int
	Message string
}

func (e *lastFMError) Error() string {
	if e == nil {
		return "last.fm error"
	}
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		return fmt.Sprintf("last.fm error %d", e.Code)
	}
	return fmt.Sprintf("last.fm error %d: %s", e.Code, msg)
}

// lastFMErrorCode extracts the API code from err when it is a Last.fm error.
func lastFMErrorCode(err error) (int, bool) {
	var lfmErr *lastFMError
	if errors.As(err, &lfmErr) {
		return lfmErr.Code, true
	}
	return 0, false
}

// IsLastFMTransient reports whether an API code should be retried with backoff.
func IsLastFMTransient(code int) bool {
	switch code {
	case lastFMErrServiceOffline, lastFMErrTemporary, lastFMErrRateLimited, lastFMErrTokenUnauth:
		return true
	default:
		return false
	}
}

// IsLastFMSessionExpired reports whether the user must re-authorize.
func IsLastFMSessionExpired(code int) bool {
	return code == lastFMErrInvalidSession || code == lastFMErrAuthFailed
}

// IsLastFMCredentialDead reports whether the application credential itself is
// unusable and retrying would only burn quota.
func IsLastFMCredentialDead(code int) bool {
	return code == lastFMErrInvalidAPIKey || code == lastFMErrSuspendedAPIKey || code == lastFMErrInvalidSignature
}

// postLastFMSigned POSTs form parameters signed with the Last.fm API signature.
// A last.fm-level error is returned as *lastFMError; transport errors are returned
// wrapped. The response body is returned even when the API reported an error so
// callers can inspect per-row outcomes.
func postLastFMSigned(ctx context.Context, http *RateLimitedHTTPClient, baseURL string, params map[string]string, apiSecret string) ([]byte, error) {
	if http == nil {
		return nil, errors.New("scrobble http client is not initialized")
	}
	signature := ComputeLastFMSignature(params, apiSecret)
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	form.Set("api_sig", signature)
	form.Set("format", "json")

	resp, err := http.Post(ctx, strings.TrimRight(baseURL, "/")+"/", "application/x-www-form-urlencoded", []byte(form.Encode()), nil)
	if err != nil {
		return nil, err
	}
	var apiErr struct {
		Error   int    `json:"error"`
		Message string `json:"message"`
	}
	if len(resp.Body) > 0 && json.Unmarshal(resp.Body, &apiErr) == nil && apiErr.Error != 0 {
		return resp.Body, &lastFMError{Code: apiErr.Error, Message: strings.TrimSpace(apiErr.Message)}
	}
	return resp.Body, nil
}

// lastFMBatchRow is one entry of a batched track.scrobble request.
type lastFMBatchRow struct {
	Artist        string
	Track         string
	Album         string
	RecordingMBID string
	DurationMS    int64
	ListenedAt    int64
}

// buildLastFMBatchParams builds the array-notation parameters for up to
// maxLastFMScrobblesPerBatch rows. Last.fm requires ASCII sorting of parameter
// names for the signature, which ComputeLastFMSignature already applies because
// it sorts the literal keys ("artist[10]" before "artist[1]").
func buildLastFMBatchParams(rows []lastFMBatchRow, apiKey, sessionKey string) map[string]string {
	params := map[string]string{
		"method":  "track.scrobble",
		"api_key": strings.TrimSpace(apiKey),
		"sk":      strings.TrimSpace(sessionKey),
	}
	for i, row := range rows {
		idx := strconv.Itoa(i)
		params["artist["+idx+"]"] = strings.TrimSpace(row.Artist)
		params["track["+idx+"]"] = strings.TrimSpace(row.Track)
		params["timestamp["+idx+"]"] = strconv.FormatInt(row.ListenedAt, 10)
		if album := strings.TrimSpace(row.Album); album != "" {
			params["album["+idx+"]"] = album
		}
		if mbid := strings.TrimSpace(row.RecordingMBID); mbid != "" {
			params["mbid["+idx+"]"] = mbid
		}
		if row.DurationMS > 0 {
			params["duration["+idx+"]"] = strconv.FormatInt(row.DurationMS/1000, 10)
		}
	}
	return params
}

// lastFMBatchOutcome is the per-row result of a batched scrobble submission.
type lastFMBatchOutcome struct {
	// Ignored holds the Last.fm ignoredMessage code per row index (0 = accepted).
	Ignored []int
	// Accepted and IgnoredCount are the aggregate counters Last.fm reported.
	Accepted     int
	IgnoredCount int
}

// parseLastFMBatchResponse extracts per-row ignored codes from a track.scrobble
// response. Missing rows are treated as accepted: the request itself succeeded, so
// assuming failure would duplicate scrobbles on retry.
func parseLastFMBatchResponse(body []byte, rowCount int) lastFMBatchOutcome {
	outcome := lastFMBatchOutcome{Ignored: make([]int, rowCount)}
	var payload struct {
		Scrobbles struct {
			Attr struct {
				Accepted json.Number `json:"accepted"`
				Ignored  json.Number `json:"ignored"`
			} `json:"@attr"`
			Scrobble []struct {
				IgnoredMessage struct {
					Code json.Number `json:"code"`
					Text string      `json:"#text"`
				} `json:"ignoredMessage"`
			} `json:"scrobble"`
		} `json:"scrobbles"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return outcome
	}
	if n, err := payload.Scrobbles.Attr.Accepted.Int64(); err == nil {
		outcome.Accepted = int(n)
	}
	if n, err := payload.Scrobbles.Attr.Ignored.Int64(); err == nil {
		outcome.IgnoredCount = int(n)
	}
	for i, row := range payload.Scrobbles.Scrobble {
		if i >= rowCount {
			break
		}
		if n, err := row.IgnoredMessage.Code.Int64(); err == nil {
			outcome.Ignored[i] = int(n)
		}
	}
	return outcome
}

// LastFMIgnoredReason maps an ignoredMessage code to a stable, user-safe reason.
func LastFMIgnoredReason(code int) string {
	switch code {
	case 1:
		return "artist_ignored"
	case 2:
		return "track_ignored"
	case 3:
		return "timestamp_too_old"
	case 4:
		return "timestamp_too_new"
	case 5:
		return "daily_scrobble_limit"
	default:
		return "ignored"
	}
}

// sortedParamNames is a small helper used by tests to assert ASCII ordering of
// batched parameter names.
func sortedParamNames(params map[string]string) []string {
	names := make([]string, 0, len(params))
	for name := range params {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
