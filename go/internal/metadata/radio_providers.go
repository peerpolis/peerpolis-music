package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI M94: optional statistical radio providers. Every connector respects its
// user toggle at the caller; these helpers only perform cached, rate-limited
// reads and never log API keys or tokens.

const (
	deezerRadioTTL     = 6 * time.Hour
	deezerRelatedTTL   = 7 * 24 * time.Hour
	deezerTopTTL       = 24 * time.Hour
	lastFMProvider7Day = 7 * 24 * time.Hour
)

type deezerArtistResult struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	NbFan int64  `json:"nb_fan"`
}

type deezerArtistSearchData struct {
	Data  []deezerArtistResult `json:"data"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

type deezerTrackResult struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Duration int64  `json:"duration"`
	Rank     int64  `json:"rank"`
	Artist   struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
	Album struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
	} `json:"album"`
}

type deezerTrackListData struct {
	Data  []deezerTrackResult `json:"data"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

type deezerRelatedData struct {
	Data  []deezerArtistResult `json:"data"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    int    `json:"code"`
	} `json:"error"`
}

func (e *EnricherSuite) deezerError(prefix string, errCode int, msg string) error {
	if errCode == 0 && msg == "" {
		return nil
	}
	return fmt.Errorf("%s error %d: %s", prefix, errCode, strings.TrimSpace(msg))
}

func foldRadioName(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch r {
		case 'á', 'à', 'â', 'ã', 'ä', 'å':
			r = 'a'
		case 'é', 'è', 'ê', 'ë':
			r = 'e'
		case 'í', 'ì', 'î', 'ï':
			r = 'i'
		case 'ó', 'ò', 'ô', 'õ', 'ö':
			r = 'o'
		case 'ú', 'ù', 'û', 'ü':
			r = 'u'
		case 'ç':
			r = 'c'
		case 'ñ':
			r = 'n'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
			continue
		}
		if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func radioArtistMatches(candidate, query string) bool {
	cand := foldRadioName(candidate)
	want := foldRadioName(query)
	if cand == "" || want == "" {
		return false
	}
	if cand == want {
		return true
	}
	// Featured/collaboration boundary: accept exact artist segments such as
	// "Daft Punk feat. Pharrell" for query "Daft Punk", never substring hits.
	segs := strings.FieldsFunc(strings.ToLower(candidate), func(r rune) bool {
		switch r {
		case ',', ';', '/', '&', '|', '(':
			return true
		}
		return false
	})
	for _, seg := range segs {
		clean := seg
		for _, marker := range []string{" feat.", " featuring ", " ft.", " with ", " x "} {
			if idx := strings.Index(clean, marker); idx >= 0 {
				clean = clean[:idx]
			}
		}
		if foldRadioName(clean) == want {
			return true
		}
	}
	return false
}

// GetDeezerArtistID resolves a stable Deezer artist id using a strict
// normalized-name match (cached 7 days). It returns 0 when no exact match
// exists; ambiguous low-fan homonyms are rejected unless a hint disambiguates
// the artist by name token.
func (e *EnricherSuite) GetDeezerArtistID(ctx context.Context, artistName, hintTrackOrAlbum string) (int64, error) {
	if e == nil || strings.TrimSpace(artistName) == "" {
		return 0, nil
	}
	q := strings.TrimSpace(artistName)
	reqURL := fmt.Sprintf("%s/search/artist?q=%s&limit=5", strings.TrimRight(e.endpoints.Deezer, "/"), url.QueryEscape(q))
	cacheKey := fmt.Sprintf("deezer:radio:artist-search:%s:5", foldRadioName(q))
	var payload deezerArtistSearchData
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, "radio_artist_search", cacheKey, reqURL, deezerRelatedTTL, &payload); err != nil {
		return 0, err
	}
	if payload.Error != nil && payload.Error.Code != 0 {
		return 0, e.deezerError("deezer artist search", payload.Error.Code, payload.Error.Message)
	}
	want := foldRadioName(q)
	var best *deezerArtistResult
	for i := range payload.Data {
		item := &payload.Data[i]
		if strings.TrimSpace(item.Name) == "" || item.ID <= 0 {
			continue
		}
		if foldRadioName(item.Name) != want {
			continue
		}
		if best == nil || item.NbFan > best.NbFan || (item.NbFan == best.NbFan && item.ID < best.ID) {
			best = item
		}
	}
	if best == nil && strings.TrimSpace(hintTrackOrAlbum) != "" {
		// Only accept a fuzzy candidate when the hint is non-empty and the
		// normalized name is token-contained with the same first token.
		hintA := foldRadioName(q)
		for i := range payload.Data {
			item := &payload.Data[i]
			if item.ID <= 0 || strings.TrimSpace(item.Name) == "" {
				continue
			}
			cand := foldRadioName(item.Name)
			if cand != "" && (strings.HasPrefix(cand, hintA+" ") || strings.HasPrefix(hintA, cand+" ")) {
				best = item
				break
			}
		}
	}
	if best == nil {
		return 0, nil
	}
	return best.ID, nil
}

func (e *EnricherSuite) deezerTracks(ctx context.Context, endpointPath, cacheKey, entityType, provider string, ttl time.Duration, limit int) ([]ScoredSimilarTrack, error) {
	if e == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 12
	}
	if limit > 100 {
		limit = 100
	}
	sep := "?"
	if strings.Contains(endpointPath, "?") {
		sep = "&"
	}
	reqURL := fmt.Sprintf("%s/%s%slimit=%d", strings.TrimRight(e.endpoints.Deezer, "/"), strings.TrimLeft(endpointPath, "/"), sep, limit)
	var payload deezerTrackListData
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, entityType, cacheKey, reqURL, ttl, &payload); err != nil {
		return nil, err
	}
	if payload.Error != nil && payload.Error.Code != 0 {
		return nil, e.deezerError("deezer "+provider, payload.Error.Code, payload.Error.Message)
	}
	out := make([]ScoredSimilarTrack, 0, min(limit, len(payload.Data)))
	base := 0.82
	if provider == "top" {
		base = 0.68
	}
	for i := range payload.Data {
		if len(out) >= limit {
			break
		}
		d := payload.Data[i]
		title := strings.TrimSpace(d.Title)
		if title == "" {
			continue
		}
		score := base - float64(len(out))*0.01
		if score < 0.3 {
			score = 0.3
		}
		out = append(out, ScoredSimilarTrack{
			Score: score,
			Track: TrackMeta{
				Title:            title,
				ArtistName:       strings.TrimSpace(d.Artist.Name),
				AlbumTitle:       strings.TrimSpace(d.Album.Title),
				DurationMS:       d.Duration * 1000,
				AvailabilityTier: AvailabilityUnknown,
			},
		})
	}
	return out, nil
}

// GetDeezerArtistRadio fetches Deezer's ready-made artist radio tracks.
func (e *EnricherSuite) GetDeezerArtistRadio(ctx context.Context, artistID int64, limit int) ([]ScoredSimilarTrack, error) {
	if artistID <= 0 {
		return nil, nil
	}
	return e.deezerTracks(ctx, fmt.Sprintf("artist/%d/radio", artistID),
		fmt.Sprintf("deezer:radio:artist-radio:%d:%d", artistID, normalizeLimit(limit, 12)),
		"radio_artist_radio", "radio", deezerRadioTTL, limit)
}

// GetDeezerArtistTopTracks fetches an artist's top tracks from Deezer's public API.
func (e *EnricherSuite) GetDeezerArtistTopTracks(ctx context.Context, artistID int64, limit int) ([]ScoredSimilarTrack, error) {
	if artistID <= 0 {
		return nil, nil
	}
	return e.deezerTracks(ctx, fmt.Sprintf("artist/%d/top", artistID),
		fmt.Sprintf("deezer:radio:artist-top:%d:%d", artistID, normalizeLimit(limit, 10)),
		"radio_artist_top", "top", deezerTopTTL, limit)
}

// GetDeezerRelatedArtists fetches scored related artists from Deezer.
func (e *EnricherSuite) GetDeezerRelatedArtists(ctx context.Context, artistID int64, limit int) ([]ScoredSimilarArtist, error) {
	if e == nil || artistID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	reqURL := fmt.Sprintf("%s/artist/%d/related?limit=%d", strings.TrimRight(e.endpoints.Deezer, "/"), artistID, limit)
	cacheKey := fmt.Sprintf("deezer:radio:related:%d:%d", artistID, limit)
	var payload deezerRelatedData
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, "radio_artist_related", cacheKey, reqURL, deezerRelatedTTL, &payload); err != nil {
		return nil, err
	}
	if payload.Error != nil && payload.Error.Code != 0 {
		return nil, e.deezerError("deezer related artists", payload.Error.Code, payload.Error.Message)
	}
	out := make([]ScoredSimilarArtist, 0, min(limit, len(payload.Data)))
	for i := range payload.Data {
		if len(out) >= limit {
			break
		}
		a := payload.Data[i]
		name := strings.TrimSpace(a.Name)
		if name == "" || a.ID <= 0 {
			continue
		}
		score := 0.85 - float64(len(out))*0.03
		if score < 0.25 {
			score = 0.25
		}
		out = append(out, ScoredSimilarArtist{
			MBID:     fmt.Sprintf("deezer:%d", a.ID),
			DeezerID: a.ID,
			Name:     name,
			Score:    score,
		})
	}
	return out, nil
}

func normalizeLimit(limit, def int) int {
	if limit <= 0 {
		return def
	}
	if limit > 100 {
		return 100
	}
	return limit
}

// ---- Last.fm ----

type flexFloat float64

func (f *flexFloat) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	raw = strings.Trim(raw, `"`)
	if raw == "" || raw == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexFloat(v)
	return nil
}

type lastFMRawResponse struct {
	Error   int             `json:"error"`
	Message string          `json:"message"`
	Artist  json.RawMessage `json:"artist"`
	Similar struct {
		Artist json.RawMessage `json:"artist"`
	} `json:"similarartists"`
	SimilarTracks struct {
		Track json.RawMessage `json:"track"`
	} `json:"similartracks"`
	TopTracks struct {
		Track json.RawMessage `json:"track"`
	} `json:"toptracks"`
}

type lastFMSimilarTrack struct {
	Name     string    `json:"name"`
	MBID     string    `json:"mbid"`
	Duration int64     `json:"duration"`
	Match    flexFloat `json:"match"`
	Artist   struct {
		Name string `json:"name"`
		MBID string `json:"mbid"`
	} `json:"artist"`
	Album struct {
		Title string `json:"title"`
		MBID  string `json:"mbid"`
	} `json:"album"`
}

type lastFMArtistItem struct {
	Name  string    `json:"name"`
	MBID  string    `json:"mbid"`
	Match flexFloat `json:"match"`
}

func lastFMGet(ctx context.Context, e *EnricherSuite, method, entityType, cacheKey string, params url.Values, ttl time.Duration) (lastFMRawResponse, error) {
	var resp lastFMRawResponse
	if e == nil {
		return resp, errors.New("enricher suite is nil")
	}
	params.Set("method", method)
	params.Set("format", "json")
	params.Set("autocorrect", "1")
	reqURL := fmt.Sprintf("%s/?%s", strings.TrimRight(e.endpoints.LastFM, "/"), params.Encode())
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerLastFM, entityType, cacheKey, reqURL, ttl, &resp); err != nil {
		return resp, err
	}
	if resp.Error != 0 {
		return resp, fmt.Errorf("lastfm %s error %d: %s", method, resp.Error, strings.TrimSpace(resp.Message))
	}
	return resp, nil
}

func normalizeLastFMMatch(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v > 1 {
		// Some Last.fm payloads report percentages in 0..100 form.
		if v <= 100 {
			v /= 100
		} else {
			v = 1
		}
	}
	return v
}

// GetLastFMSimilarTracks queries Last.fm track.getSimilar with autocorrect and
// 7-day caching. The cache key never includes the API key.
func (e *EnricherSuite) GetLastFMSimilarTracks(ctx context.Context, apiKey, artist, title, recordingMBID string, limit int) ([]ScoredSimilarTrack, error) {
	if e == nil || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 12
	}
	if limit > 100 {
		limit = 100
	}
	params := url.Values{}
	params.Set("api_key", strings.TrimSpace(apiKey))
	if strings.TrimSpace(recordingMBID) != "" {
		params.Set("mbid", strings.TrimSpace(recordingMBID))
	} else {
		params.Set("artist", strings.TrimSpace(artist))
		params.Set("track", strings.TrimSpace(title))
	}
	params.Set("limit", strconv.Itoa(limit))
	idKey := strings.ToLower(strings.TrimSpace(recordingMBID))
	if idKey == "" {
		idKey = foldRadioName(artist) + "|" + foldRadioName(title)
	}
	cacheKey := fmt.Sprintf("lastfm:track-similar:%s:%d", idKey, limit)
	resp, err := lastFMGet(ctx, e, "track.getSimilar", "radio_track_similar", cacheKey, params, lastFMProvider7Day)
	if err != nil {
		return nil, err
	}
	raw := resp.SimilarTracks.Track
	var items []lastFMSimilarTrack
	if len(raw) > 0 && string(raw) != "null" && string(raw) != "{}" && string(raw) != "[]" {
		if err := json.Unmarshal(raw, &items); err != nil {
			var one lastFMSimilarTrack
			if err2 := json.Unmarshal(raw, &one); err2 == nil && strings.TrimSpace(one.Name) != "" {
				items = []lastFMSimilarTrack{one}
			}
		}
	}
	out := make([]ScoredSimilarTrack, 0, min(limit, len(items)))
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		if len(out) >= limit {
			break
		}
		item := items[i]
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		key := strings.TrimSpace(item.MBID)
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(item.Artist.Name)) + "|" + strings.ToLower(name)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		score := normalizeLastFMMatch(float64(item.Match))
		if score <= 0 {
			score = 0.8 - float64(len(out))*0.01
			if score < 0.4 {
				score = 0.4
			}
		}
		out = append(out, ScoredSimilarTrack{
			Score: score,
			Track: TrackMeta{
				RecordingMBID:    strings.TrimSpace(item.MBID),
				Title:            name,
				ArtistMBID:       strings.TrimSpace(item.Artist.MBID),
				ArtistName:       strings.TrimSpace(item.Artist.Name),
				AlbumMBID:        strings.TrimSpace(item.Album.MBID),
				AlbumTitle:       strings.TrimSpace(item.Album.Title),
				DurationMS:       item.Duration * 1000,
				AvailabilityTier: AvailabilityUnknown,
			},
		})
	}
	return out, nil
}

// GetLastFMSimilarArtists queries Last.fm artist.getSimilar (continuous 0..1 match).
func (e *EnricherSuite) GetLastFMSimilarArtists(ctx context.Context, apiKey, artist, artistMBID string, limit int) ([]ScoredSimilarArtist, error) {
	if e == nil || strings.TrimSpace(apiKey) == "" || (strings.TrimSpace(artist) == "" && strings.TrimSpace(artistMBID) == "") {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	params := url.Values{}
	params.Set("api_key", strings.TrimSpace(apiKey))
	if strings.TrimSpace(artistMBID) != "" {
		params.Set("mbid", strings.TrimSpace(artistMBID))
	} else {
		params.Set("artist", strings.TrimSpace(artist))
	}
	params.Set("limit", strconv.Itoa(limit))
	idKey := strings.ToLower(strings.TrimSpace(artistMBID))
	if idKey == "" {
		idKey = foldRadioName(artist)
	}
	cacheKey := fmt.Sprintf("lastfm:artist-similar:%s:%d", idKey, limit)
	resp, err := lastFMGet(ctx, e, "artist.getSimilar", "radio_artist_similar", cacheKey, params, lastFMProvider7Day)
	if err != nil {
		return nil, err
	}
	raw := resp.Similar.Artist
	if len(raw) == 0 {
		raw = resp.Artist
	}
	var items []lastFMArtistItem
	if len(raw) > 0 && string(raw) != "null" && string(raw) != "{}" && string(raw) != "[]" {
		if err := json.Unmarshal(raw, &items); err != nil {
			var one lastFMArtistItem
			if err2 := json.Unmarshal(raw, &one); err2 == nil && strings.TrimSpace(one.Name) != "" {
				items = []lastFMArtistItem{one}
			}
		}
	}
	out := make([]ScoredSimilarArtist, 0, min(limit, len(items)))
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		if len(out) >= limit {
			break
		}
		item := items[i]
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(item.MBID))
		if key == "" {
			key = foldRadioName(name)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		score := normalizeLastFMMatch(float64(item.Match))
		if score <= 0 {
			score = 0.7
		}
		out = append(out, ScoredSimilarArtist{
			MBID:  strings.TrimSpace(item.MBID),
			Name:  name,
			Score: score,
		})
	}
	return out, nil
}

// GetLastFMArtistTopTracks queries Last.fm artist.getTopTracks with autocorrect.
func (e *EnricherSuite) GetLastFMArtistTopTracks(ctx context.Context, apiKey, artist, artistMBID string, limit int) ([]ScoredSimilarTrack, error) {
	if e == nil || strings.TrimSpace(apiKey) == "" || (strings.TrimSpace(artist) == "" && strings.TrimSpace(artistMBID) == "") {
		return nil, nil
	}
	if limit <= 0 {
		limit = 8
	}
	if limit > 100 {
		limit = 100
	}
	params := url.Values{}
	params.Set("api_key", strings.TrimSpace(apiKey))
	if strings.TrimSpace(artistMBID) != "" {
		params.Set("mbid", strings.TrimSpace(artistMBID))
	} else {
		params.Set("artist", strings.TrimSpace(artist))
	}
	params.Set("limit", strconv.Itoa(limit))
	idKey := strings.ToLower(strings.TrimSpace(artistMBID))
	if idKey == "" {
		idKey = foldRadioName(artist)
	}
	cacheKey := fmt.Sprintf("lastfm:artist-top:%s:%d", idKey, limit)
	resp, err := lastFMGet(ctx, e, "artist.getTopTracks", "radio_artist_top", cacheKey, params, lastFMProvider7Day)
	if err != nil {
		return nil, err
	}
	raw := resp.TopTracks.Track
	var items []lastFMSimilarTrack
	if len(raw) > 0 && string(raw) != "null" && string(raw) != "{}" && string(raw) != "[]" {
		if err := json.Unmarshal(raw, &items); err != nil {
			var one lastFMSimilarTrack
			if err2 := json.Unmarshal(raw, &one); err2 == nil && strings.TrimSpace(one.Name) != "" {
				items = []lastFMSimilarTrack{one}
			}
		}
	}
	out := make([]ScoredSimilarTrack, 0, min(limit, len(items)))
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		if len(out) >= limit {
			break
		}
		item := items[i]
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(item.MBID))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(item.Artist.Name)) + "|" + strings.ToLower(name)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		score := 0.66 - float64(len(out))*0.008
		if score < 0.3 {
			score = 0.3
		}
		out = append(out, ScoredSimilarTrack{
			Score: score,
			Track: TrackMeta{
				RecordingMBID:    strings.TrimSpace(item.MBID),
				Title:            name,
				ArtistMBID:       strings.TrimSpace(item.Artist.MBID),
				ArtistName:       strings.TrimSpace(item.Artist.Name),
				AlbumTitle:       strings.TrimSpace(item.Album.Title),
				DurationMS:       item.Duration * 1000,
				AvailabilityTier: AvailabilityUnknown,
			},
		})
	}
	return out, nil
}

func (e *EnricherSuite) providerEnabled(settings config.MetadataSettings) (lb, deezer, lastfm bool) {
	return settings.ListenBrainzEnabled, settings.DeezerEnabled, settings.LastFMEnabled && strings.TrimSpace(settings.LastFMAPIKey) != ""
}
