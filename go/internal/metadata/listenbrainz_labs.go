package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI M94: real MetaBrainz Labs statistical similarity datasets and authenticated
// ListenBrainz LB Radio. Every request uses the shared rate-limited client;
// API tokens are only ever sent in request headers and never cached/logged.

var (
	// Ordered live algorithm identifiers. The working id is cached for 24 h and
	// rotated forward on HTTP 400/404/422 when a dataset retires an algorithm.
	labsSimilarArtistAlgorithms = []string{
		"session_based_days_9000_session_300_contribution_5_threshold_15_limit_50_skip_30",
		"session_based_days_1800_session_300_contribution_3_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_75_session_300_contribution_5_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_7500_session_300_contribution_5_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_1825_session_300_contribution_3_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_7500_session_300_contribution_3_threshold_10_limit_100_filter_True_skip_30",
	}
	labsSimilarRecordingAlgorithms = []string{
		"session_based_days_9000_session_300_contribution_5_threshold_15_limit_50_skip_30",
		"session_based_days_1800_session_300_contribution_3_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_75_session_300_contribution_5_threshold_10_limit_100_filter_True_skip_30",
		"session_based_days_7500_session_300_contribution_5_threshold_10_limit_100_filter_True_skip_30",
	}

	labsAlgorithmTTL = 24 * time.Hour
)

type labsSimilarArtistRow struct {
	ArtistMBID    string  `json:"artist_mbid"`
	Name          string  `json:"name"`
	Comment       string  `json:"comment"`
	Type          string  `json:"type"`
	Score         float64 `json:"score"`
	ReferenceMBID string  `json:"reference_mbid"`
}

type labsSimilarRecordingRow struct {
	RecordingMBID     string   `json:"recording_mbid"`
	RecordingName     string   `json:"recording_name"`
	Title             string   `json:"title"`
	ArtistCreditName  string   `json:"artist_credit_name"`
	ArtistName        string   `json:"artist_name"`
	ArtistCreditMBIDs []string `json:"artist_credit_mbids"`
	ArtistMBIDs       []string `json:"artist_mbids"`
	ReleaseName       string   `json:"release_name"`
	ReleaseMBID       string   `json:"release_mbid"`
	ReleaseGroupMBID  string   `json:"release_group_mbid"`
	Length            int64    `json:"length"`
	DurationMS        int64    `json:"duration_ms"`
	Score             float64  `json:"score"`
	ReferenceMBID     string   `json:"reference_mbid"`
}

// GetSimilarArtistsScored queries the Labs similar-artists dataset with
// algorithm fallback and 24 h result caching.
func (l *ListenBrainzClient) GetSimilarArtistsScored(ctx context.Context, artistMBID string, limit int) ([]ScoredSimilarArtist, error) {
	if l == nil {
		return nil, errors.New("listenbrainz client is nil")
	}
	id := strings.TrimSpace(artistMBID)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}

	var rows []labsSimilarArtistRow
	cacheKey := fmt.Sprintf("lb:labs:similar-artists:%s", id)
	if err := l.fetchLabsDataset(ctx, "similar-artists", "artist_mbids", id, cacheKey, labsSimilarArtistAlgorithms, &rows); err != nil {
		return nil, err
	}
	rawScores := make([]float64, len(rows))
	for i := range rows {
		rawScores[i] = rows[i].Score
	}
	normScores := normalizeRawScores(rawScores, id, func(i int) string { return rows[i].ArtistMBID })

	out := make([]ScoredSimilarArtist, 0, min(limit, len(rows)))
	seen := make(map[string]struct{}, len(rows))
	for i, row := range rows {
		if len(out) >= limit {
			break
		}
		mbid := strings.TrimSpace(row.ArtistMBID)
		name := strings.TrimSpace(row.Name)
		if mbid == "" || name == "" || mbid == id {
			continue
		}
		if _, dup := seen[mbid]; dup {
			continue
		}
		seen[mbid] = struct{}{}
		out = append(out, ScoredSimilarArtist{
			MBID:  mbid,
			Name:  name,
			Score: normScores[i],
		})
	}
	return out, nil
}

// GetSimilarRecordingsScored queries the Labs similar-recordings dataset with
// algorithm fallback and 24 h result caching.
func (l *ListenBrainzClient) GetSimilarRecordingsScored(ctx context.Context, recordingMBID string, limit int) ([]ScoredSimilarTrack, error) {
	if l == nil {
		return nil, errors.New("listenbrainz client is nil")
	}
	id := strings.TrimSpace(recordingMBID)
	if id == "" {
		return nil, errors.New("recording mbid must not be empty")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}

	var rows []labsSimilarRecordingRow
	cacheKey := fmt.Sprintf("lb:labs:similar-recordings:%s", id)
	if err := l.fetchLabsDataset(ctx, "similar-recordings", "recording_mbids", id, cacheKey, labsSimilarRecordingAlgorithms, &rows); err != nil {
		return nil, err
	}
	rawScores := make([]float64, len(rows))
	for i := range rows {
		rawScores[i] = rows[i].Score
	}
	normScores := normalizeRawScores(rawScores, id, func(i int) string { return rows[i].RecordingMBID })

	out := make([]ScoredSimilarTrack, 0, min(limit, len(rows)))
	seen := make(map[string]struct{}, len(rows))
	for i, row := range rows {
		if len(out) >= limit {
			break
		}
		title := firstNonEmpty(row.RecordingName, row.Title)
		if title == "" {
			continue
		}
		mbid := strings.TrimSpace(row.RecordingMBID)
		if mbid == "" {
			mbid = strings.TrimSpace(row.ReferenceMBID)
		}
		if mbid == id {
			continue
		}
		artistName := firstNonEmpty(row.ArtistCreditName, row.ArtistName)
		artistMBID := ""
		if len(row.ArtistCreditMBIDs) > 0 {
			artistMBID = strings.TrimSpace(row.ArtistCreditMBIDs[0])
		} else if len(row.ArtistMBIDs) > 0 {
			artistMBID = strings.TrimSpace(row.ArtistMBIDs[0])
		}
		albumMBID := firstNonEmpty(row.ReleaseGroupMBID, row.ReleaseMBID)
		dur := row.Length
		if dur == 0 {
			dur = row.DurationMS
		}
		key := mbid
		if key == "" {
			key = strings.ToLower(artistName) + "|" + strings.ToLower(title)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ScoredSimilarTrack{
			Score: normScores[i],
			Track: TrackMeta{
				RecordingMBID:    mbid,
				Title:            title,
				ArtistMBID:       artistMBID,
				ArtistName:       artistName,
				AlbumMBID:        albumMBID,
				AlbumTitle:       strings.TrimSpace(row.ReleaseName),
				DurationMS:       dur,
				AvailabilityTier: AvailabilityUnknown,
			},
		})
	}
	return out, nil
}

func (l *ListenBrainzClient) fetchLabsDataset(
	ctx context.Context,
	dataset string,
	queryParam string,
	entityID string,
	resultCacheKey string,
	algorithms []string,
	out any,
) error {
	if l.http == nil {
		return errors.New("http client is nil")
	}
	if cache := l.cache; cache != nil {
		if entry, found, err := cache.Get(ctx, resultCacheKey); err == nil && found && !entry.Expired {
			if jsonErr := json.Unmarshal([]byte(entry.PayloadJSON), out); jsonErr == nil {
				return nil
			}
		}
	}
	if len(algorithms) == 0 {
		return errors.New("no listenbrainz labs algorithms configured")
	}

	algoCacheKey := "lb:labs:" + dataset + ":algo"
	workingAlgo := ""
	if l.cache != nil {
		if entry, found, err := l.cache.Get(ctx, algoCacheKey); err == nil && found && !entry.Expired {
			var meta struct {
				Algorithm string `json:"algorithm"`
			}
			if json.Unmarshal([]byte(entry.PayloadJSON), &meta) == nil {
				workingAlgo = strings.TrimSpace(meta.Algorithm)
			}
		}
	}
	ordered := make([]string, 0, len(algorithms))
	if workingAlgo != "" {
		ordered = append(ordered, workingAlgo)
	}
	for _, a := range algorithms {
		if a != workingAlgo {
			ordered = append(ordered, a)
		}
	}

	var lastErr error
	for _, algo := range ordered {
		reqURL := fmt.Sprintf("%s/%s/json?%s=%s&algorithm=%s",
			l.labsBase(), dataset, queryParam, url.QueryEscape(strings.TrimSpace(entityID)), url.QueryEscape(algo))
		resp, err := l.http.Get(ctx, reqURL, RequestOptions{Accept: "application/json"})
		if err != nil {
			lastErr = err
			var statusErr *HTTPStatusError
			if errors.As(err, &statusErr) &&
				(statusErr.StatusCode == http.StatusBadRequest ||
					statusErr.StatusCode == http.StatusNotFound ||
					statusErr.StatusCode == http.StatusUnprocessableEntity) {
				continue
			}
			return err
		}
		// Labs can return an error object (for example a retired algorithm)
		// with HTTP 200. Treat that as an algorithm miss and try the next id.
		var probe map[string]json.RawMessage
		if json.Unmarshal(resp.Body, &probe) == nil {
			if _, isError := probe["error"]; isError {
				lastErr = fmt.Errorf("%s dataset rejected algorithm", dataset)
				continue
			}
		}
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return fmt.Errorf("parse listenbrainz labs %s: %w", dataset, err)
		}
		if l.cache != nil {
			algoPayload, _ := json.Marshal(map[string]string{"algorithm": algo})
			_ = l.cache.Set(ctx, library.CacheEntry{
				Key:         algoCacheKey,
				Provider:    providerListenBrainz,
				EntityType:  "labs_" + dataset + "_algo",
				PayloadJSON: string(algoPayload),
			}, labsAlgorithmTTL)
			_ = l.cache.Set(ctx, library.CacheEntry{
				Key:         resultCacheKey,
				Provider:    providerListenBrainz,
				EntityType:  "labs_" + dataset,
				PayloadJSON: string(resp.Body),
			}, listenBrainzTTL)
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("%s dataset unavailable", dataset)
}

// normalizeRawScores converts provider-native raw scores into deterministic
// 0..1 relative scores using max-based normalization over the returned rows
// (self entries excluded). When all scores are zero it falls back to a linear
// rank decay so ordering is still meaningful.
func normalizeRawScores(raw []float64, selfID string, idAt func(int) string) []float64 {
	out := make([]float64, len(raw))
	maxScore := 0.0
	for i, v := range raw {
		if strings.TrimSpace(idAt(i)) == selfID {
			continue
		}
		if v > maxScore {
			maxScore = v
		}
	}
	if maxScore <= 0 {
		rank := 0
		for i := range raw {
			if strings.TrimSpace(idAt(i)) == selfID {
				continue
			}
			s := 1.0 - float64(rank)*0.02
			if s < 0.2 {
				s = 0.2
			}
			out[i] = s
			rank++
		}
		return out
	}
	for i, v := range raw {
		if v <= 0 {
			continue
		}
		s := v / maxScore
		if s > 1 {
			s = 1
		}
		out[i] = s
	}
	return out
}

type lbRadioTrack struct {
	Title      string          `json:"title"`
	Creator    string          `json:"creator"`
	Album      string          `json:"album"`
	Duration   int64           `json:"duration"`
	Identifier json.RawMessage `json:"identifier"`
	Extension  map[string]any  `json:"extension"`
	ArtistName string          `json:"artist_name"`
}

type lbRadioResponse struct {
	Payload struct {
		JSPF struct {
			Playlist struct {
				Track []lbRadioTrack `json:"track"`
			} `json:"playlist"`
		} `json:"jspf"`
		Playlist struct {
			Track []lbRadioTrack `json:"track"`
		} `json:"playlist"`
	} `json:"payload"`
}

// GetLBRadioTracks fetches an authenticated ListenBrainz LB Radio playlist.
// The token is sent only in the Authorization header, never in URLs/logs, and
// the response is deliberately not cached in shared SQLite tables.
func (l *ListenBrainzClient) GetLBRadioTracks(ctx context.Context, userToken, artistMBID, mode string, limit int) ([]TrackMeta, error) {
	if l == nil || l.http == nil {
		return nil, errors.New("listenbrainz client is nil")
	}
	token := strings.TrimSpace(userToken)
	if token == "" {
		return nil, errors.New("listenbrainz token is required for lb radio")
	}
	id := strings.TrimSpace(artistMBID)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	lbMode := strings.ToLower(strings.TrimSpace(mode))
	switch lbMode {
	case "easy", "medium", "hard":
	default:
		lbMode = "medium"
	}
	prompt := fmt.Sprintf("artist:(%s)", id)
	reqURL := fmt.Sprintf("%s/1/explore/lb-radio?prompt=%s&mode=%s",
		l.baseURL, url.QueryEscape(prompt), url.QueryEscape(lbMode))
	resp, err := l.http.Get(ctx, reqURL, RequestOptions{
		Accept:  "application/json",
		Headers: map[string]string{"Authorization": "Token " + token},
	})
	if err != nil {
		return nil, err
	}
	var parsed lbRadioResponse
	if err := json.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, fmt.Errorf("parse listenbrainz lb radio: %w", err)
	}
	rows := parsed.Payload.JSPF.Playlist.Track
	if len(rows) == 0 {
		rows = parsed.Payload.Playlist.Track
	}

	out := make([]TrackMeta, 0, min(limit, len(rows)))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if len(out) >= limit {
			break
		}
		title := strings.TrimSpace(firstNonEmpty(row.Title, row.ArtistName))
		if title == "" {
			continue
		}
		artist := strings.TrimSpace(row.Creator)
		recordingMBID := ""
		artistMBID := ""
		ext := map[string]any(nil)
		if row.Extension != nil {
			if raw, ok := row.Extension["https://musicbrainz.org/doc/jspf#track"].(map[string]any); ok {
				ext = raw
			}
		}
		if ext != nil {
			recordingMBID = strings.TrimSpace(anyString(ext["recording_mbid"]))
			if ids, ok := ext["artist_mbids"].([]any); ok && len(ids) > 0 {
				artistMBID = strings.TrimSpace(anyString(ids[0]))
			}
		}
		if recordingMBID == "" {
			for _, ident := range parseJSPFIdentifier(row.Identifier) {
				if strings.Contains(ident, "/recording/") {
					parts := strings.Split(strings.TrimRight(ident, "/"), "/")
					if len(parts) > 0 {
						recordingMBID = parts[len(parts)-1]
					}
				}
			}
		}
		key := recordingMBID
		if key == "" {
			key = strings.ToLower(artist) + "|" + strings.ToLower(title)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, TrackMeta{
			RecordingMBID:    recordingMBID,
			Title:            title,
			ArtistMBID:       artistMBID,
			ArtistName:       artist,
			AlbumTitle:       strings.TrimSpace(row.Album),
			DurationMS:       row.Duration,
			AvailabilityTier: AvailabilityUnknown,
		})
	}
	return out, nil
}

func parseJSPFIdentifier(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return []string{single}
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return list
	}
	return nil
}

func anyString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		if len(t) > 0 {
			return anyString(t[0])
		}
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return ""
}
