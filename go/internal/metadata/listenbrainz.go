package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	providerListenBrainz = "listenbrainz"
	listenBrainzTTL      = 24 * time.Hour
)

// ListenBrainzClient queries ListenBrainz public endpoints for artist popularity,
// similar artists, and community fresh releases discovery shelves.
type ListenBrainzClient struct {
	baseURL string
	http    *RateLimitedHTTPClient
	cache   *library.MetadataCache
}

// NewListenBrainzClient creates a ListenBrainz client with injectable base URL.
func NewListenBrainzClient(baseURL string, httpClient *RateLimitedHTTPClient, cache *library.MetadataCache) *ListenBrainzClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultEndpoints().ListenBrainz
	}
	return &ListenBrainzClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    httpClient,
		cache:   cache,
	}
}

// GetArtistPopularTracks fetches the top recordings for an artist MBID.
func (l *ListenBrainzClient) GetArtistPopularTracks(ctx context.Context, artistMBID, fallbackArtistName string, limit int) ([]TrackMeta, error) {
	id := strings.TrimSpace(artistMBID)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}
	if limit <= 0 {
		limit = 10
	}

	reqURL := fmt.Sprintf("%s/1/popularity/top-recordings-for-artist/%s", l.baseURL, url.PathEscape(id))
	cacheKey := fmt.Sprintf("lb:artist-popular:%s", id)

	var raw json.RawMessage
	if err := fetchCachedJSON(ctx, l.http, l.cache, providerListenBrainz, "artist_popular", cacheKey, reqURL, listenBrainzTTL, &raw); err != nil {
		return nil, err
	}

	var rows []lbPopularRecording
	if err := json.Unmarshal(raw, &rows); err != nil {
		var wrapped struct {
			Recordings []lbPopularRecording `json:"recordings"`
		}
		if err2 := json.Unmarshal(raw, &wrapped); err2 != nil {
			return nil, fmt.Errorf("parse listenbrainz top recordings: %w", err)
		}
		rows = wrapped.Recordings
	}

	out := make([]TrackMeta, 0, min(limit, len(rows)))
	for idx, row := range rows {
		if len(out) >= limit {
			break
		}
		title := strings.TrimSpace(row.RecordingName)
		if title == "" {
			continue
		}
		artistName := strings.TrimSpace(row.ArtistName)
		if artistName == "" {
			artistName = fallbackArtistName
		}
		albumMBID := row.ReleaseGroupMBID
		if albumMBID == "" {
			albumMBID = row.ReleaseMBID
		}
		out = append(out, TrackMeta{
			RecordingMBID:    row.RecordingMBID,
			Title:            title,
			ArtistMBID:       id,
			ArtistName:       artistName,
			AlbumMBID:        albumMBID,
			AlbumTitle:       strings.TrimSpace(row.ReleaseName),
			TrackNumber:      idx + 1,
			DurationMS:       row.Length,
			AvailabilityTier: AvailabilityUnknown,
		})
	}
	return out, nil
}

// GetSimilarArtists fetches related artists anchored by MBID from ListenBrainz.
func (l *ListenBrainzClient) GetSimilarArtists(ctx context.Context, artistMBID string, limit int) ([]ArtistSummary, error) {
	id := strings.TrimSpace(artistMBID)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}
	if limit <= 0 {
		limit = 10
	}

	reqURL := fmt.Sprintf("%s/1/similarity/artist/%s", l.baseURL, url.PathEscape(id))
	cacheKey := fmt.Sprintf("lb:artist-similar:%s", id)

	var raw json.RawMessage
	if err := fetchCachedJSON(ctx, l.http, l.cache, providerListenBrainz, "artist_similar", cacheKey, reqURL, listenBrainzTTL, &raw); err != nil {
		return nil, err
	}

	var rows []lbSimilarArtist
	if err := json.Unmarshal(raw, &rows); err != nil {
		var wrapped struct {
			Artists        []lbSimilarArtist `json:"artists"`
			SimilarArtists []lbSimilarArtist `json:"similar_artists"`
		}
		if err2 := json.Unmarshal(raw, &wrapped); err2 != nil {
			return nil, fmt.Errorf("parse listenbrainz similar artists: %w", err)
		}
		if len(wrapped.SimilarArtists) > 0 {
			rows = wrapped.SimilarArtists
		} else {
			rows = wrapped.Artists
		}
	}

	out := make([]ArtistSummary, 0, min(limit, len(rows)))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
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
		out = append(out, ArtistSummary{
			MBID:      mbid,
			Name:      name,
			AccentHex: DefaultAccentHex,
		})
	}
	return out, nil
}

// FreshRelease is a community-trending release returned by ListenBrainz explore/fresh-releases.
type FreshRelease struct {
	ReleaseGroupMBID string
	ReleaseMBID      string
	Title            string
	ArtistMBID       string
	ArtistName       string
	ReleaseDate      string
	CAAReleaseMBID   string
}

// GetFreshReleases fetches community fresh releases for the Home discovery shelf.
func (l *ListenBrainzClient) GetFreshReleases(ctx context.Context, limit int) ([]FreshRelease, error) {
	if limit <= 0 {
		limit = 12
	}

	reqURL := fmt.Sprintf("%s/1/explore/fresh-releases/?days=14&sort=release_date&past=true&future=false", l.baseURL)
	cacheKey := "lb:explore:fresh-releases"

	var resp lbFreshReleasesResponse
	if err := fetchCachedJSON(ctx, l.http, l.cache, providerListenBrainz, "fresh_releases", cacheKey, reqURL, listenBrainzTTL, &resp); err != nil {
		return nil, err
	}

	releases := resp.Payload.Releases
	if len(releases) == 0 {
		releases = resp.Releases
	}

	out := make([]FreshRelease, 0, min(limit, len(releases)))
	seen := make(map[string]struct{}, len(releases))
	for _, r := range releases {
		if len(out) >= limit {
			break
		}
		id := strings.TrimSpace(r.ReleaseGroupMBID)
		if id == "" {
			id = strings.TrimSpace(r.ReleaseMBID)
		}
		title := strings.TrimSpace(r.ReleaseName)
		if id == "" || title == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}

		var artistMBID string
		if len(r.ArtistMBIDs) > 0 {
			artistMBID = strings.TrimSpace(r.ArtistMBIDs[0])
		}
		caaRel := strings.TrimSpace(r.CAAReleaseMBID)
		if caaRel == "" {
			caaRel = strings.TrimSpace(r.ReleaseMBID)
		}

		out = append(out, FreshRelease{
			ReleaseGroupMBID: id,
			ReleaseMBID:      strings.TrimSpace(r.ReleaseMBID),
			Title:            title,
			ArtistMBID:       artistMBID,
			ArtistName:       strings.TrimSpace(r.ArtistCreditName),
			ReleaseDate:      strings.TrimSpace(r.ReleaseDate),
			CAAReleaseMBID:   caaRel,
		})
	}
	return out, nil
}

type lbPopularRecording struct {
	RecordingMBID    string `json:"recording_mbid"`
	RecordingName    string `json:"recording_name"`
	ReleaseMBID      string `json:"release_mbid"`
	ReleaseGroupMBID string `json:"release_group_mbid"`
	ReleaseName      string `json:"release_name"`
	ArtistName       string `json:"artist_name"`
	Length           int64  `json:"length"`
	TotalListenCount int64  `json:"total_listen_count"`
}

type lbSimilarArtist struct {
	ArtistMBID string  `json:"artist_mbid"`
	Name       string  `json:"name"`
	Score      float64 `json:"score"`
}

type lbFreshRelease struct {
	ReleaseMBID      string   `json:"release_mbid"`
	ReleaseGroupMBID string   `json:"release_group_mbid"`
	ReleaseName      string   `json:"release_name"`
	ArtistCreditName string   `json:"artist_credit_name"`
	ArtistMBIDs      []string `json:"artist_mbids"`
	ReleaseDate      string   `json:"release_date"`
	CAAReleaseMBID   string   `json:"caa_release_mbid"`
}

type lbFreshReleasesResponse struct {
	Payload struct {
		Releases []lbFreshRelease `json:"releases"`
	} `json:"payload"`
	Releases []lbFreshRelease `json:"releases"`
}

// GetSitewidePopularReleases fetches top sitewide release groups from ListenBrainz
// for the requested interval ("all_time" or "this_month").
func (l *ListenBrainzClient) GetSitewidePopularReleases(ctx context.Context, rangeKey string, limit int) ([]FreshRelease, error) {
	if limit <= 0 {
		limit = 12
	}
	normRange := strings.ToLower(strings.TrimSpace(rangeKey))
	switch normRange {
	case "all_time", "this_month", "month", "this_week", "year", "this_year":
	default:
		normRange = "this_month"
	}

	reqURL := fmt.Sprintf("%s/1/stats/sitewide/release-groups?range=%s&count=%d", l.baseURL, url.QueryEscape(normRange), limit)
	cacheKey := fmt.Sprintf("lb:stats:sitewide:release-groups:%s:%d", normRange, limit)

	var resp lbSitewideReleaseGroupsResponse
	if err := fetchCachedJSON(ctx, l.http, l.cache, providerListenBrainz, "popular_releases", cacheKey, reqURL, listenBrainzTTL, &resp); err != nil {
		return nil, err
	}

	rows := resp.Payload.ReleaseGroups
	if len(rows) == 0 {
		rows = resp.ReleaseGroups
	}

	out := make([]FreshRelease, 0, min(limit, len(rows)))
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		if len(out) >= limit {
			break
		}
		id := strings.TrimSpace(r.ReleaseGroupMBID)
		title := strings.TrimSpace(r.ReleaseGroupName)
		if id == "" || title == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		artistMBID := ""
		if len(r.ArtistMBIDs) > 0 {
			artistMBID = strings.TrimSpace(r.ArtistMBIDs[0])
		}
		out = append(out, FreshRelease{
			ReleaseGroupMBID: id,
			ReleaseMBID:      strings.TrimSpace(r.CAAReleaseMBID),
			Title:            title,
			ArtistMBID:       artistMBID,
			ArtistName:       strings.TrimSpace(r.ArtistName),
			CAAReleaseMBID:   strings.TrimSpace(r.CAAReleaseMBID),
		})
	}
	return out, nil
}

type lbSitewideReleaseGroup struct {
	ReleaseGroupMBID string   `json:"release_group_mbid"`
	ReleaseGroupName string   `json:"release_group_name"`
	ArtistName       string   `json:"artist_name"`
	ArtistMBIDs      []string `json:"artist_mbids"`
	ListenCount      int64    `json:"listen_count"`
	CAAReleaseMBID   string   `json:"caa_release_mbid"`
}

type lbSitewideReleaseGroupsResponse struct {
	Payload struct {
		ReleaseGroups []lbSitewideReleaseGroup `json:"release_groups"`
	} `json:"payload"`
	ReleaseGroups []lbSitewideReleaseGroup `json:"release_groups"`
}
