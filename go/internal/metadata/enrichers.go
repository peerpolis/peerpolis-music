package metadata

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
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

// EnrichArtist queries enabled optional enrichers for artist banner, portrait, bio, and similar artists.
func (e *EnricherSuite) EnrichArtist(ctx context.Context, settings config.MetadataSettings, mbid, artistName string) ArtistEnrichment {
	var result ArtistEnrichment
	if e == nil {
		return result
	}

	if settings.TheAudioDBEnabled && strings.TrimSpace(settings.TheAudioDBAPIKey) != "" && strings.TrimSpace(mbid) != "" {
		if bio, avatar, banner, err := e.fetchTheAudioDB(ctx, settings.TheAudioDBAPIKey, mbid); err == nil {
			if result.Bio == "" {
				result.Bio = bio
			}
			if result.AvatarURL == "" {
				result.AvatarURL = avatar
			}
			if result.BannerURL == "" {
				result.BannerURL = banner
			}
		}
	}

	if settings.FanartTVEnabled && strings.TrimSpace(settings.FanartTVAPIKey) != "" && strings.TrimSpace(mbid) != "" {
		if avatar, banner, err := e.fetchFanartTV(ctx, settings.FanartTVAPIKey, mbid); err == nil {
			if result.BannerURL == "" {
				result.BannerURL = banner
			}
			if result.AvatarURL == "" {
				result.AvatarURL = avatar
			}
		}
	}

	if settings.LastFMEnabled && strings.TrimSpace(settings.LastFMAPIKey) != "" && (strings.TrimSpace(mbid) != "" || strings.TrimSpace(artistName) != "") {
		if bio, similar, err := e.fetchLastFM(ctx, settings.LastFMAPIKey, mbid, artistName); err == nil {
			if result.Bio == "" {
				result.Bio = bio
			}
			if len(similar) > 0 {
				result.SimilarArtists = append(result.SimilarArtists, similar...)
			}
		}
	}

	if settings.DeezerEnabled && result.AvatarURL == "" && strings.TrimSpace(artistName) != "" {
		if avatar, err := e.fetchDeezerArtistPortrait(ctx, artistName); err == nil && avatar != "" {
			result.AvatarURL = avatar
		}
	}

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
	reqURL := fmt.Sprintf("%s/search/artist?q=%s&limit=1", strings.TrimRight(e.endpoints.Deezer, "/"), url.QueryEscape(q))
	cacheKey := fmt.Sprintf("deezer:portrait:%s", strings.ToLower(q))

	var resp deezerArtistSearchResponse
	if err := fetchCachedJSON(ctx, e.http, e.cache, providerDeezer, "artist_portrait", cacheKey, reqURL, enricher24Hour, &resp); err != nil {
		return "", err
	}
	if len(resp.Data) == 0 {
		return "", nil
	}
	a := resp.Data[0]
	return firstNonEmpty(a.PictureXL, a.PictureBig, a.PictureMedium), nil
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
