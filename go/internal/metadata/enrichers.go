package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	providerTheAudioDB = "theaudiodb"
	providerFanartTV   = "fanarttv"
	providerLastFM     = "lastfm"
	providerDeezer     = "deezer"

	enricher30DayTTL = 30 * 24 * time.Hour
	enricher7DayTTL  = 7 * 24 * time.Hour
	enricher24Hour   = 24 * time.Hour
)

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

// ArtistEnrichment holds optional supplemental artist metadata gathered from enabled enrichers.
type ArtistEnrichment struct {
	Bio            string
	AvatarURL      string
	BannerURL      string
	SimilarArtists []ArtistSummary
}

// EnricherSuite wraps optional, toggleable metadata enrichers (TheAudioDB, Fanart.tv, Last.fm, Deezer).
// Every enricher gracefully no-ops when disabled or unconfigured.
type EnricherSuite struct {
	endpoints Endpoints
	http      *RateLimitedHTTPClient
	cache     *library.MetadataCache
}

// NewEnricherSuite constructs the optional enricher suite with injectable endpoints.
func NewEnricherSuite(endpoints Endpoints, httpClient *RateLimitedHTTPClient, cache *library.MetadataCache) *EnricherSuite {
	return &EnricherSuite{
		endpoints: endpoints.MergeDefaults(),
		http:      httpClient,
		cache:     cache,
	}
}

const enricherProviderTimeout = 4 * time.Second

// EnrichArtist queries enabled optional enrichers for artist banner, portrait,
// bio, and similar artists concurrently, merging deterministically (UI M96).
func (e *EnricherSuite) EnrichArtist(ctx context.Context, settings config.MetadataSettings, mbid, artistName string) ArtistEnrichment {
	var result ArtistEnrichment
	if e == nil {
		return result
	}
	if ctx == nil {
		ctx = context.Background()
	}
	mbid = strings.TrimSpace(mbid)
	artistName = strings.TrimSpace(artistName)

	var (
		wg sync.WaitGroup

		tadbBio, tadbAvatar, tadbBanner string
		fanartAvatar, fanartBanner      string
		lastFMBio                       string
		lastFMSimilar                   []ArtistSummary
		deezerAvatar                    string
	)

	if settings.TheAudioDBEnabled && strings.TrimSpace(settings.TheAudioDBAPIKey) != "" && mbid != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, enricherProviderTimeout)
			defer cancel()
			if bio, avatar, banner, err := e.fetchTheAudioDB(pctx, settings.TheAudioDBAPIKey, mbid); err == nil {
				tadbBio, tadbAvatar, tadbBanner = bio, avatar, banner
			}
		}()
	}

	if settings.FanartTVEnabled && strings.TrimSpace(settings.FanartTVAPIKey) != "" && mbid != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, enricherProviderTimeout)
			defer cancel()
			if avatar, banner, err := e.fetchFanartTV(pctx, settings.FanartTVAPIKey, mbid); err == nil {
				fanartAvatar, fanartBanner = avatar, banner
			}
		}()
	}

	if settings.LastFMEnabled && strings.TrimSpace(settings.LastFMAPIKey) != "" && (mbid != "" || artistName != "") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, enricherProviderTimeout)
			defer cancel()
			if bio, similar, err := e.fetchLastFM(pctx, settings.LastFMAPIKey, mbid, artistName); err == nil {
				lastFMBio = bio
				lastFMSimilar = similar
			}
		}()
	}

	if settings.DeezerEnabled && artistName != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, enricherProviderTimeout)
			defer cancel()
			if avatar, err := e.fetchDeezerArtistPortrait(pctx, artistName); err == nil {
				deezerAvatar = avatar
			}
		}()
	}

	wg.Wait()

	// Deterministic merge order: TheAudioDB -> Fanart.tv -> Last.fm -> Deezer.
	result.Bio = firstNonEmpty(tadbBio, lastFMBio)
	result.BannerURL = firstNonEmpty(tadbBanner, fanartBanner)
	result.AvatarURL = firstNonEmpty(tadbAvatar, fanartAvatar, deezerAvatar)
	result.SimilarArtists = append(result.SimilarArtists, lastFMSimilar...)

	return result
}

// DeezerQuickSearchResult holds optional fast autocomplete metadata from Deezer public search (metadata only).
type DeezerQuickSearchResult struct {
	ArtistPortraits map[string]string // lowercase artist name -> portrait URL
	Artists         []ArtistSummary
}

// QuickSearchDeezer fetches optional read-only autocomplete & portrait URLs when DeezerEnabled is true.
func (e *EnricherSuite) QuickSearchDeezer(ctx context.Context, settings config.MetadataSettings, query string, limit int) (DeezerQuickSearchResult, error) {
	res := DeezerQuickSearchResult{
		ArtistPortraits: make(map[string]string),
	}
	if e == nil || !settings.DeezerEnabled || strings.TrimSpace(query) == "" {
		return res, nil
	}
	if limit <= 0 {
		limit = 6
	}

	q := strings.TrimSpace(query)
	reqURL := fmt.Sprintf("%s/search/artist?q=%s&limit=%d", strings.TrimRight(e.endpoints.Deezer, "/"), url.QueryEscape(q), limit)
	cacheKey := fmt.Sprintf("deezer:search:artist:%s:%d", strings.ToLower(q), limit)

	var payload deezerArtistSearchResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, "search_artist", cacheKey, reqURL, enricher24Hour, &payload); err != nil {
		return res, err
	}

	for _, item := range payload.Data {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		imgURL := firstNonEmpty(item.PictureBig, item.PictureMedium, item.PictureXL)
		if imgURL != "" {
			res.ArtistPortraits[strings.ToLower(name)] = imgURL
		}
		res.Artists = append(res.Artists, ArtistSummary{
			MBID:      fmt.Sprintf("deezer:%d", item.ID),
			Name:      name,
			AccentHex: DefaultAccentHex,
		})
	}
	return res, nil
}

func (e *EnricherSuite) fetchTheAudioDB(ctx context.Context, apiKey, mbid string) (bio, avatar, banner string, err error) {
	reqURL := fmt.Sprintf("%s/%s/artist-mb.php?i=%s",
		strings.TrimRight(e.endpoints.TheAudioDB, "/"),
		url.PathEscape(apiKey),
		url.QueryEscape(mbid),
	)
	cacheKey := fmt.Sprintf("tadb:artist:%s", mbid)

	var resp theAudioDBResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerTheAudioDB, "artist", cacheKey, reqURL, enricher30DayTTL, &resp); err != nil {
		return "", "", "", err
	}
	if len(resp.Artists) == 0 {
		return "", "", "", nil
	}
	a := resp.Artists[0]
	bio = strings.TrimSpace(a.BiographyEN)
	avatar = strings.TrimSpace(a.ArtistThumb)
	banner = firstNonEmpty(a.ArtistFanart, a.ArtistBanner, a.ArtistFanart2)
	return bio, avatar, banner, nil
}

func (e *EnricherSuite) fetchFanartTV(ctx context.Context, apiKey, mbid string) (avatar, banner string, err error) {
	reqURL := fmt.Sprintf("%s/%s?api_key=%s",
		strings.TrimRight(e.endpoints.FanartTV, "/"),
		url.PathEscape(mbid),
		url.QueryEscape(apiKey),
	)
	cacheKey := fmt.Sprintf("fanart:artist:%s", mbid)

	var resp fanartTVResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerFanartTV, "artist", cacheKey, reqURL, enricher30DayTTL, &resp); err != nil {
		return "", "", err
	}
	if len(resp.ArtistThumb) > 0 {
		avatar = strings.TrimSpace(resp.ArtistThumb[0].URL)
	}
	if len(resp.ArtistBackground) > 0 {
		banner = strings.TrimSpace(resp.ArtistBackground[0].URL)
	} else if len(resp.MusicBanner) > 0 {
		banner = strings.TrimSpace(resp.MusicBanner[0].URL)
	}
	return avatar, banner, nil
}

func (e *EnricherSuite) fetchLastFM(ctx context.Context, apiKey, mbid, artistName string) (bio string, similar []ArtistSummary, err error) {
	params := url.Values{}
	params.Set("method", "artist.getinfo")
	params.Set("api_key", apiKey)
	params.Set("format", "json")
	if strings.TrimSpace(mbid) != "" {
		params.Set("mbid", mbid)
	} else {
		params.Set("artist", artistName)
	}

	reqURL := fmt.Sprintf("%s/?%s", strings.TrimRight(e.endpoints.LastFM, "/"), params.Encode())
	cacheKey := fmt.Sprintf("lastfm:artist:%s:%s", mbid, strings.ToLower(strings.TrimSpace(artistName)))

	var resp lastFMArtistResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerLastFM, "artist", cacheKey, reqURL, enricher7DayTTL, &resp); err != nil {
		return "", nil, err
	}

	bio = stripHTML(resp.Artist.Bio.Summary)
	if bio == "" {
		bio = stripHTML(resp.Artist.Bio.Content)
	}
	for _, s := range resp.Artist.Similar.Artist {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		similar = append(similar, ArtistSummary{
			MBID:      strings.TrimSpace(s.MBID),
			Name:      name,
			AccentHex: DefaultAccentHex,
		})
	}
	return bio, similar, nil
}

func (e *EnricherSuite) fetchDeezerArtistPortrait(ctx context.Context, artistName string) (string, error) {
	q := strings.TrimSpace(artistName)
	if q == "" || e == nil {
		return "", nil
	}
	reqURL := fmt.Sprintf("%s/search/artist?q=%s&limit=3", strings.TrimRight(e.endpoints.Deezer, "/"), url.QueryEscape(q))
	cacheKey := fmt.Sprintf("deezer:portrait:v2:%s", strings.ToLower(q))

	var resp deezerArtistSearchResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, "artist_portrait", cacheKey, reqURL, enricher7DayTTL, &resp); err != nil {
		return "", err
	}
	return pickDeezerPortrait(resp, artistName), nil
}

// pickDeezerPortrait selects a portrait only when the returned candidate name
// matches the requested artist by normalized name; a single strong containment
// match is accepted, otherwise no portrait is returned to avoid homonyms.
func pickDeezerPortrait(resp deezerArtistSearchResponse, artistName string) string {
	if len(resp.Data) == 0 {
		return ""
	}
	want := foldRadioName(artistName)
	if want == "" {
		return ""
	}
	for _, item := range resp.Data {
		if foldRadioName(item.Name) == want {
			return firstNonEmpty(item.PictureBig, item.PictureMedium, item.PictureXL)
		}
	}
	if len(resp.Data) == 1 {
		cand := foldRadioName(resp.Data[0].Name)
		if cand != "" && len(want) >= 3 &&
			(strings.Contains(cand, want) || strings.Contains(want, cand)) {
			return firstNonEmpty(resp.Data[0].PictureBig, resp.Data[0].PictureMedium, resp.Data[0].PictureXL)
		}
	}
	return ""
}

// ResolveArtistPortraitURL resolves a portrait URL for a related artist while
// strictly honoring the user's provider toggles (UI M96).
func (e *EnricherSuite) ResolveArtistPortraitURL(ctx context.Context, settings config.MetadataSettings, mbid, artistName string) (string, error) {
	if e == nil {
		return "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	mbid = strings.TrimSpace(mbid)
	artistName = strings.TrimSpace(artistName)

	if settings.DeezerEnabled && artistName != "" {
		if avatar, err := e.fetchDeezerArtistPortrait(ctx, artistName); err == nil && avatar != "" {
			return avatar, nil
		}
	}
	if settings.TheAudioDBEnabled && strings.TrimSpace(settings.TheAudioDBAPIKey) != "" && mbid != "" {
		if _, avatar, _, err := e.fetchTheAudioDB(ctx, settings.TheAudioDBAPIKey, mbid); err == nil && avatar != "" {
			return avatar, nil
		}
	}
	if settings.FanartTVEnabled && strings.TrimSpace(settings.FanartTVAPIKey) != "" && mbid != "" {
		if avatar, _, err := e.fetchFanartTV(ctx, settings.FanartTVAPIKey, mbid); err == nil && avatar != "" {
			return avatar, nil
		}
	}
	return "", nil
}

// LookupCachedArtistPortraitURL returns a previously cached Deezer portrait URL
// without making any HTTP request (UI M96 Stage 1 warm path).
func (e *EnricherSuite) LookupCachedArtistPortraitURL(ctx context.Context, settings config.MetadataSettings, mbid, artistName string) string {
	if e == nil || e.cache == nil {
		return ""
	}
	q := strings.TrimSpace(artistName)
	if q == "" {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lower := strings.ToLower(q)
	keys := []string{
		"deezer:portrait:v2:" + lower,
		"deezer:portrait:" + lower,
	}
	for _, key := range keys {
		entry, found, err := e.cache.Get(ctx, key)
		if err != nil || !found || entry == nil || entry.Expired {
			continue
		}
		var resp deezerArtistSearchResponse
		if json.Unmarshal([]byte(entry.PayloadJSON), &resp) != nil {
			continue
		}
		if url := pickDeezerPortrait(resp, q); url != "" {
			return url
		}
	}
	return ""
}

func stripHTML(in string) string {
	cleaned := htmlTagRe.ReplaceAllString(in, "")
	return strings.TrimSpace(cleaned)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

type theAudioDBResponse struct {
	Artists []struct {
		BiographyEN   string `json:"strBiographyEN"`
		ArtistThumb   string `json:"strArtistThumb"`
		ArtistBanner  string `json:"strArtistBanner"`
		ArtistFanart  string `json:"strArtistFanart"`
		ArtistFanart2 string `json:"strArtistFanart2"`
	} `json:"artists"`
}

type fanartTVImage struct {
	URL string `json:"url"`
}

type fanartTVResponse struct {
	ArtistBackground []fanartTVImage `json:"artistbackground"`
	ArtistThumb      []fanartTVImage `json:"artistthumb"`
	MusicBanner      []fanartTVImage `json:"musicbanner"`
}

type lastFMArtistResponse struct {
	Artist struct {
		Name string `json:"name"`
		MBID string `json:"mbid"`
		Bio  struct {
			Summary string `json:"summary"`
			Content string `json:"content"`
		} `json:"bio"`
		Similar struct {
			Artist []struct {
				Name string `json:"name"`
				MBID string `json:"mbid"`
			} `json:"artist"`
		} `json:"similar"`
	} `json:"artist"`
}

type deezerArtistSearchResponse struct {
	Data []struct {
		ID            int64  `json:"id"`
		Name          string `json:"name"`
		PictureMedium string `json:"picture_medium"`
		PictureBig    string `json:"picture_big"`
		PictureXL     string `json:"picture_xl"`
	} `json:"data"`
}
