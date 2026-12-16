package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	providerMusicBrainz = "musicbrainz"
	mbSearchTTL         = 7 * 24 * time.Hour
	mbEntityTTL         = 14 * 24 * time.Hour
)

// MusicBrainzClient queries MusicBrainz API v2 and builds Cover Art Archive URLs.
type MusicBrainzClient struct {
	baseURL    string
	caaBaseURL string
	http       *RateLimitedHTTPClient
	cache      *library.MetadataCache
}

// NewMusicBrainzClient constructs a MusicBrainz + CAA client with injectable base URLs.
func NewMusicBrainzClient(baseURL, caaBaseURL string, httpClient *RateLimitedHTTPClient, cache *library.MetadataCache) *MusicBrainzClient {
	def := DefaultEndpoints()
	if strings.TrimSpace(baseURL) == "" {
		baseURL = def.MusicBrainz
	}
	if strings.TrimSpace(caaBaseURL) == "" {
		caaBaseURL = def.CoverArtArchive
	}
	return &MusicBrainzClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		caaBaseURL: strings.TrimRight(caaBaseURL, "/"),
		http:       httpClient,
		cache:      cache,
	}
}

// CoverArtURL constructs a Cover Art Archive front cover URL for a release or release-group.
// Supported sizes are 250, 500, 1200 (or <=0 for original full size).
func (m *MusicBrainzClient) CoverArtURL(entityType, mbid string, size int) string {
	id := strings.TrimSpace(mbid)
	if id == "" {
		return ""
	}
	et := strings.TrimSpace(entityType)
	if et == "" {
		et = "release-group"
	}
	if size == 250 || size == 500 || size == 1200 {
		return fmt.Sprintf("%s/%s/%s/front-%d", m.caaBaseURL, et, url.PathEscape(id), size)
	}
	return fmt.Sprintf("%s/%s/%s/front", m.caaBaseURL, et, url.PathEscape(id))
}

// SearchArtists searches MusicBrainz artists by query string. The query form is
// chosen by the Go-owned SearchQueryPlan; callers still pass raw user text.
func (m *MusicBrainzClient) SearchArtists(ctx context.Context, query string, limit int) ([]ArtistSummary, error) {
	return m.searchArtists(ctx, BuildSearchQueryPlan(query), limit)
}

func (m *MusicBrainzClient) searchArtists(ctx context.Context, plan SearchQueryPlan, limit int) ([]ArtistSummary, error) {
	primary := plan.MBQuery(MBEntityArtist)
	if primary == "" {
		return nil, nil
	}
	out, err := m.queryArtists(ctx, primary, limit, plan.VariantTTL(mbSearchTTL))
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	fallback := plan.MBArtistFallback()
	if fallback == "" || fallback == primary {
		return out, nil
	}
	extra, fbErr := m.queryArtists(ctx, fallback, limit, plan.VariantTTL(mbSearchTTL))
	if fbErr != nil {
		return nil, fbErr
	}
	return mergeUniqueArtists(out, extra), nil
}

func (m *MusicBrainzClient) queryArtists(ctx context.Context, lucene string, limit int, ttl time.Duration) ([]ArtistSummary, error) {
	if limit <= 0 {
		limit = 10
	}
	reqURL := fmt.Sprintf("%s/artist?query=%s&limit=%d&fmt=json", m.baseURL, url.QueryEscape(lucene), limit)
	cacheKey := fmt.Sprintf("mb:search:artist:%s:%d", strings.ToLower(lucene), limit)

	var payload mbArtistSearchResponse
	if err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "search_artist", cacheKey, reqURL, ttl, &payload); err != nil {
		return nil, err
	}

	out := make([]ArtistSummary, 0, len(payload.Artists))
	for _, a := range payload.Artists {
		if a.ID == "" || a.Name == "" {
			continue
		}
		out = append(out, ArtistSummary{
			MBID:           a.ID,
			Name:           a.Name,
			Disambiguation: a.Disambiguation,
			Country:        a.Country,
			AccentHex:      DefaultAccentHex,
		})
	}
	return out, nil
}

// SearchReleaseGroups searches MusicBrainz release-groups (albums, singles, EPs).
func (m *MusicBrainzClient) SearchReleaseGroups(ctx context.Context, query string, limit int) ([]AlbumMeta, error) {
	return m.searchReleaseGroups(ctx, BuildSearchQueryPlan(query), limit)
}

func (m *MusicBrainzClient) searchReleaseGroups(ctx context.Context, plan SearchQueryPlan, limit int) ([]AlbumMeta, error) {
	primary := plan.MBQuery(MBEntityReleaseGroup)
	if primary == "" {
		return nil, nil
	}
	return m.queryReleaseGroups(ctx, primary, limit, plan.VariantTTL(mbSearchTTL))
}

func (m *MusicBrainzClient) queryReleaseGroups(ctx context.Context, lucene string, limit int, ttl time.Duration) ([]AlbumMeta, error) {
	if limit <= 0 {
		limit = 10
	}
	reqURL := fmt.Sprintf("%s/release-group?query=%s&limit=%d&fmt=json", m.baseURL, url.QueryEscape(lucene), limit)
	cacheKey := fmt.Sprintf("mb:search:release-group:%s:%d", strings.ToLower(lucene), limit)

	var payload mbReleaseGroupSearchResponse
	if err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "search_album", cacheKey, reqURL, ttl, &payload); err != nil {
		return nil, err
	}

	out := make([]AlbumMeta, 0, len(payload.ReleaseGroups))
	for _, rg := range payload.ReleaseGroups {
		if rg.ID == "" || rg.Title == "" {
			continue
		}
		artistMBID, artistName := parseArtistCredit(rg.ArtistCredit)
		out = append(out, AlbumMeta{
			ReleaseGroupMBID: rg.ID,
			Title:            rg.Title,
			ArtistMBID:       artistMBID,
			ArtistName:       artistName,
			ReleaseType:      categorizeReleaseType(rg.PrimaryType, rg.SecondaryTypes),
			ReleaseDate:      rg.FirstReleaseDate,
			AccentHex:        DefaultAccentHex,
		})
	}
	return out, nil
}

// DiscoverReleaseGroupsByGenre fetches notable official albums matching a MusicBrainz genre tag.
func (m *MusicBrainzClient) DiscoverReleaseGroupsByGenre(ctx context.Context, genre string, limit int) ([]FreshRelease, error) {
	if limit <= 0 {
		limit = 12
	}
	safeGenre := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(genre)), `"`, "")
	if safeGenre == "" {
		safeGenre = "rock"
	}
	lucene := fmt.Sprintf(`tag:%q AND primarytype:album`, safeGenre)
	albums, err := m.queryReleaseGroups(ctx, lucene, limit, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return albumsToFreshReleases(albums), nil
}

// DiscoverReleaseGroupsByDecade fetches notable albums originally released in a given decade (e.g. 1990 for 1990-1999).
func (m *MusicBrainzClient) DiscoverReleaseGroupsByDecade(ctx context.Context, decade int, limit int) ([]FreshRelease, error) {
	if limit <= 0 {
		limit = 12
	}
	if decade < 1950 || decade > 2029 {
		decade = 1990
	}
	start := (decade / 10) * 10
	end := start + 9
	lucene := fmt.Sprintf(`firstreleasedate:[%d-01-01 TO %d-12-31] AND primarytype:album`, start, end)
	albums, err := m.queryReleaseGroups(ctx, lucene, limit, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return albumsToFreshReleases(albums), nil
}

func albumsToFreshReleases(albums []AlbumMeta) []FreshRelease {
	out := make([]FreshRelease, 0, len(albums))
	seen := make(map[string]struct{}, len(albums))
	for _, a := range albums {
		id := strings.TrimSpace(a.ReleaseGroupMBID)
		if id == "" || strings.TrimSpace(a.Title) == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, FreshRelease{
			ReleaseGroupMBID: id,
			Title:            strings.TrimSpace(a.Title),
			ArtistMBID:       strings.TrimSpace(a.ArtistMBID),
			ArtistName:       strings.TrimSpace(a.ArtistName),
			ReleaseDate:      strings.TrimSpace(a.ReleaseDate),
		})
	}
	return out
}

// SearchRecordings searches MusicBrainz recordings (tracks).
func (m *MusicBrainzClient) SearchRecordings(ctx context.Context, query string, limit int) ([]TrackMeta, error) {
	return m.searchRecordings(ctx, BuildSearchQueryPlan(query), limit)
}

func (m *MusicBrainzClient) searchRecordings(ctx context.Context, plan SearchQueryPlan, limit int) ([]TrackMeta, error) {
	primary := plan.MBQuery(MBEntityRecording)
	if primary == "" {
		return nil, nil
	}
	return m.queryRecordings(ctx, primary, limit, plan.VariantTTL(mbSearchTTL))
}

func (m *MusicBrainzClient) queryRecordings(ctx context.Context, lucene string, limit int, ttl time.Duration) ([]TrackMeta, error) {
	if limit <= 0 {
		limit = 10
	}
	reqURL := fmt.Sprintf("%s/recording?query=%s&limit=%d&fmt=json", m.baseURL, url.QueryEscape(lucene), limit)
	cacheKey := fmt.Sprintf("mb:search:recording:%s:%d", strings.ToLower(lucene), limit)

	var payload mbRecordingSearchResponse
	if err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "search_track", cacheKey, reqURL, ttl, &payload); err != nil {
		return nil, err
	}

	out := make([]TrackMeta, 0, len(payload.Recordings))
	for _, rec := range payload.Recordings {
		if rec.ID == "" || rec.Title == "" {
			continue
		}
		artistMBID, artistName := parseArtistCredit(rec.ArtistCredit)
		var albumMBID, albumTitle string
		if len(rec.Releases) > 0 {
			rel := rec.Releases[0]
			albumTitle = rel.Title
			if rel.ReleaseGroup != nil && rel.ReleaseGroup.ID != "" {
				albumMBID = rel.ReleaseGroup.ID
			} else {
				albumMBID = rel.ID
			}
		}
		var isrc string
		if len(rec.ISRCs) > 0 {
			isrc = rec.ISRCs[0]
		}
		out = append(out, TrackMeta{
			RecordingMBID:    rec.ID,
			ISRC:             isrc,
			Title:            rec.Title,
			ArtistMBID:       artistMBID,
			ArtistName:       artistName,
			AlbumMBID:        albumMBID,
			AlbumTitle:       albumTitle,
			DurationMS:       rec.Length,
			AvailabilityTier: AvailabilityUnknown,
		})
	}
	return out, nil
}

// GetArtist fetches canonical artist metadata and categorized discography by MBID.
func (m *MusicBrainzClient) GetArtist(ctx context.Context, mbid string) (*ArtistMeta, error) {
	id := strings.TrimSpace(mbid)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}

	reqURL := fmt.Sprintf("%s/artist/%s?inc=release-groups+genres+tags+url-rels&fmt=json", m.baseURL, url.PathEscape(id))
	cacheKey := fmt.Sprintf("mb:artist:%s", id)

	var payload mbArtistDetail
	if err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "artist", cacheKey, reqURL, mbEntityTTL, &payload); err != nil {
		return nil, err
	}

	artist := &ArtistMeta{
		MBID:           payload.ID,
		Name:           payload.Name,
		SortName:       payload.SortName,
		Disambiguation: payload.Disambiguation,
		Country:        payload.Country,
		Genres:         extractGenres(payload.Genres, payload.Tags),
		AccentHex:      DefaultAccentHex,
	}

	seenRG := make(map[string]struct{}, len(payload.ReleaseGroups))
	for _, rg := range payload.ReleaseGroups {
		if rg.ID == "" || rg.Title == "" {
			continue
		}
		if _, dup := seenRG[rg.ID]; dup {
			continue
		}
		seenRG[rg.ID] = struct{}{}

		relType := categorizeReleaseType(rg.PrimaryType, rg.SecondaryTypes)
		album := AlbumMeta{
			ReleaseGroupMBID: rg.ID,
			Title:            rg.Title,
			ArtistMBID:       artist.MBID,
			ArtistName:       artist.Name,
			ReleaseType:      relType,
			ReleaseDate:      rg.FirstReleaseDate,
			AccentHex:        DefaultAccentHex,
		}

		switch relType {
		case ReleaseTypeLive:
			artist.LiveAlbums = append(artist.LiveAlbums, album)
		case ReleaseTypeCompilation:
			artist.Compilations = append(artist.Compilations, album)
		case ReleaseTypeSingle, ReleaseTypeEP:
			artist.SinglesAndEPs = append(artist.SinglesAndEPs, album)
		default:
			artist.Albums = append(artist.Albums, album)
		}
	}

	sortAlbumsNewestFirst(artist.Albums)
	sortAlbumsNewestFirst(artist.SinglesAndEPs)
	sortAlbumsNewestFirst(artist.Compilations)
	sortAlbumsNewestFirst(artist.LiveAlbums)

	return artist, nil
}

// GetAlbum fetches a release-group (or direct release MBID) and resolves its preferred release tracklist.
func (m *MusicBrainzClient) GetAlbum(ctx context.Context, mbid string) (*AlbumMeta, error) {
	return m.GetAlbumWithProgress(ctx, mbid, nil)
}

// GetAlbumWithProgress behaves like GetAlbum but optionally invokes
// onReleaseGroup as soon as the release-group header is known and the release
// tracklist is not cached yet, so progressive views can paint the header before
// waiting on the MusicBrainz 1 req/sec rate limit (UI M96).
func (m *MusicBrainzClient) GetAlbumWithProgress(ctx context.Context, mbid string, onReleaseGroup func(*AlbumMeta)) (*AlbumMeta, error) {
	id := strings.TrimSpace(mbid)
	if id == "" {
		return nil, errors.New("album mbid must not be empty")
	}

	rgURL := fmt.Sprintf("%s/release-group/%s?inc=artists+releases&fmt=json", m.baseURL, url.PathEscape(id))
	rgCacheKey := fmt.Sprintf("mb:release-group:%s", id)

	var rg mbReleaseGroupDetail
	err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "release_group", rgCacheKey, rgURL, mbEntityTTL, &rg)
	if err != nil {
		// Allow direct Release MBID lookup if the caller passed a Release instead of a ReleaseGroup.
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) && statusErr.StatusCode == 404 {
			return m.getReleaseAsAlbum(ctx, id, nil)
		}
		return nil, err
	}

	artistMBID, artistName := parseArtistCredit(rg.ArtistCredit)
	album := &AlbumMeta{
		ReleaseGroupMBID: rg.ID,
		Title:            rg.Title,
		ArtistMBID:       artistMBID,
		ArtistName:       artistName,
		ReleaseType:      categorizeReleaseType(rg.PrimaryType, rg.SecondaryTypes),
		ReleaseDate:      rg.FirstReleaseDate,
		AccentHex:        DefaultAccentHex,
	}

	preferred := pickPreferredRelease(rg.Releases)
	if preferred == "" {
		return album, nil
	}

	if onReleaseGroup != nil {
		releaseCached := false
		if m.cache != nil {
			if entry, found, getErr := m.cache.Get(ctx, fmt.Sprintf("mb:release:%s", preferred)); getErr == nil && found && entry != nil && !entry.Expired {
				releaseCached = true
			}
		}
		if !releaseCached {
			header := *album
			onReleaseGroup(&header)
		}
	}

	return m.getReleaseAsAlbum(ctx, preferred, album)
}

func (m *MusicBrainzClient) getReleaseAsAlbum(ctx context.Context, releaseMBID string, base *AlbumMeta) (*AlbumMeta, error) {
	relURL := fmt.Sprintf("%s/release/%s?inc=recordings+artists+labels+isrcs+release-groups&fmt=json", m.baseURL, url.PathEscape(releaseMBID))
	relCacheKey := fmt.Sprintf("mb:release:%s", releaseMBID)

	var rel mbReleaseDetail
	if err := fetchCachedJSON(ctx, m.http, m.cache, providerMusicBrainz, "release", relCacheKey, relURL, mbEntityTTL, &rel); err != nil {
		if base != nil {
			return base, nil
		}
		return nil, err
	}

	album := base
	if album == nil {
		artistMBID, artistName := parseArtistCredit(rel.ArtistCredit)
		rgID := releaseMBID
		relType := ReleaseTypeAlbum
		if rel.ReleaseGroup != nil {
			if rel.ReleaseGroup.ID != "" {
				rgID = rel.ReleaseGroup.ID
			}
			relType = categorizeReleaseType(rel.ReleaseGroup.PrimaryType, rel.ReleaseGroup.SecondaryTypes)
		}
		album = &AlbumMeta{
			ReleaseGroupMBID: rgID,
			Title:            rel.Title,
			ArtistMBID:       artistMBID,
			ArtistName:       artistName,
			ReleaseType:      relType,
			ReleaseDate:      rel.Date,
			AccentHex:        DefaultAccentHex,
		}
	}

	album.PreferredReleaseMBID = rel.ID
	if album.ReleaseDate == "" {
		album.ReleaseDate = rel.Date
	}
	if album.ArtistName == "" {
		album.ArtistMBID, album.ArtistName = parseArtistCredit(rel.ArtistCredit)
	}
	for _, li := range rel.LabelInfo {
		if li.Label != nil && strings.TrimSpace(li.Label.Name) != "" {
			album.Label = strings.TrimSpace(li.Label.Name)
			break
		}
	}

	var totalDuration int64
	tracks := make([]TrackMeta, 0)
	for mediaIdx, medium := range rel.Media {
		discNum := medium.Position
		if discNum <= 0 {
			discNum = mediaIdx + 1
		}
		for trackIdx, tr := range medium.Tracks {
			trackNum := tr.Position
			if trackNum <= 0 {
				trackNum = trackIdx + 1
			}
			recID := tr.ID
			title := tr.Title
			dur := tr.Length
			var isrc string
			if tr.Recording != nil {
				if tr.Recording.ID != "" {
					recID = tr.Recording.ID
				}
				if title == "" {
					title = tr.Recording.Title
				}
				if dur <= 0 {
					dur = tr.Recording.Length
				}
				if len(tr.Recording.ISRCs) > 0 {
					isrc = tr.Recording.ISRCs[0]
				}
			}

			tArtistMBID, tArtistName := parseArtistCredit(tr.ArtistCredit)
			if tArtistName == "" && tr.Recording != nil {
				tArtistMBID, tArtistName = parseArtistCredit(tr.Recording.ArtistCredit)
			}
			if tArtistName == "" {
				tArtistMBID = album.ArtistMBID
				tArtistName = album.ArtistName
			}

			tracks = append(tracks, TrackMeta{
				RecordingMBID:    recID,
				ISRC:             isrc,
				Title:            title,
				ArtistMBID:       tArtistMBID,
				ArtistName:       tArtistName,
				AlbumMBID:        album.ReleaseGroupMBID,
				AlbumTitle:       album.Title,
				DiscNumber:       discNum,
				TrackNumber:      trackNum,
				DurationMS:       dur,
				AvailabilityTier: AvailabilityUnknown,
			})
			totalDuration += dur
		}
	}

	album.Tracks = tracks
	album.TrackCount = len(tracks)
	album.TotalDurationMS = totalDuration
	return album, nil
}

func categorizeReleaseType(primary string, secondary []string) string {
	for _, s := range secondary {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "live":
			return ReleaseTypeLive
		case "compilation":
			return ReleaseTypeCompilation
		}
	}
	switch strings.ToLower(strings.TrimSpace(primary)) {
	case "single":
		return ReleaseTypeSingle
	case "ep":
		return ReleaseTypeEP
	default:
		return ReleaseTypeAlbum
	}
}

func sortAlbumsNewestFirst(albums []AlbumMeta) {
	sort.SliceStable(albums, func(i, j int) bool {
		if albums[i].ReleaseDate != albums[j].ReleaseDate {
			return albums[i].ReleaseDate > albums[j].ReleaseDate
		}
		return strings.ToLower(albums[i].Title) < strings.ToLower(albums[j].Title)
	})
}

func pickPreferredRelease(releases []mbReleaseSummary) string {
	if len(releases) == 0 {
		return ""
	}
	sorted := make([]mbReleaseSummary, len(releases))
	copy(sorted, releases)
	sort.SliceStable(sorted, func(i, j int) bool {
		iOfficial := strings.EqualFold(sorted[i].Status, "Official")
		jOfficial := strings.EqualFold(sorted[j].Status, "Official")
		if iOfficial != jOfficial {
			return iOfficial
		}
		if sorted[i].Date != sorted[j].Date {
			if sorted[i].Date == "" {
				return false
			}
			if sorted[j].Date == "" {
				return true
			}
			return sorted[i].Date < sorted[j].Date
		}
		return sorted[i].ID < sorted[j].ID
	})
	return sorted[0].ID
}

func parseArtistCredit(credits []mbArtistCredit) (string, string) {
	if len(credits) == 0 {
		return "", ""
	}
	var mbid string
	var b strings.Builder
	for _, c := range credits {
		name := c.Name
		if name == "" && c.Artist != nil {
			name = c.Artist.Name
		}
		if mbid == "" && c.Artist != nil && c.Artist.ID != "" {
			mbid = c.Artist.ID
		}
		b.WriteString(name)
		b.WriteString(c.JoinPhrase)
	}
	return mbid, strings.TrimSpace(b.String())
}

func extractGenres(genres, tags []mbTag) []string {
	src := genres
	if len(src) == 0 {
		src = tags
	}
	if len(src) == 0 {
		return nil
	}
	sorted := make([]mbTag, len(src))
	copy(sorted, src)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Count != sorted[j].Count {
			return sorted[i].Count > sorted[j].Count
		}
		return sorted[i].Name < sorted[j].Name
	})
	seen := make(map[string]struct{}, len(sorted))
	out := make([]string, 0, min(6, len(sorted)))
	for _, t := range sorted {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, name)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

// fetchCachedJSON reads SQLite cache, performs conditional ETag/If-Modified-Since revalidation,
// and falls back to stale cached payloads if the upstream is temporarily unavailable.
func fetchCachedJSON(
	ctx context.Context,
	httpClient *RateLimitedHTTPClient,
	cache *library.MetadataCache,
	provider, entityType, cacheKey, reqURL string,
	ttl time.Duration,
	out any,
) error {
	var stale *library.CacheEntry
	if cache != nil {
		entry, found, err := cache.Get(ctx, cacheKey)
		if err == nil && found {
			if !entry.Expired {
				if unmarshalErr := json.Unmarshal([]byte(entry.PayloadJSON), out); unmarshalErr == nil {
					return nil
				}
			} else {
				stale = entry
			}
		}
	}

	if httpClient == nil {
		if stale != nil {
			return json.Unmarshal([]byte(stale.PayloadJSON), out)
		}
		return errors.New("http client is nil")
	}

	opts := RequestOptions{Accept: "application/json"}
	if stale != nil {
		opts.ETag = stale.ETag
		opts.LastModified = stale.LastModified
	}

	resp, err := httpClient.Get(ctx, reqURL, opts)
	if err != nil {
		if stale != nil && ctx.Err() == nil {
			if unmarshalErr := json.Unmarshal([]byte(stale.PayloadJSON), out); unmarshalErr == nil {
				return nil
			}
		}
		return err
	}

	if resp.NotModified && stale != nil {
		if cache != nil {
			_ = cache.Touch(ctx, cacheKey, resp.ETag, resp.LastModified, ttl)
		}
		return json.Unmarshal([]byte(stale.PayloadJSON), out)
	}

	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("decode %s response from %s: %w", provider, redactRawURLForError(reqURL), err)
	}

	if cache != nil {
		_ = cache.Set(ctx, library.CacheEntry{
			Key:          cacheKey,
			Provider:     provider,
			EntityType:   entityType,
			PayloadJSON:  string(resp.Body),
			ETag:         resp.ETag,
			LastModified: resp.LastModified,
		}, ttl)
	}

	return nil
}

// MusicBrainz API v2 wire types

type mbTag struct {
	Count int    `json:"count"`
	Name  string `json:"name"`
}

type mbArtistRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type mbArtistCredit struct {
	Name       string       `json:"name"`
	JoinPhrase string       `json:"joinphrase"`
	Artist     *mbArtistRef `json:"artist"`
}

type mbArtistSearchItem struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	SortName       string `json:"sort-name"`
	Disambiguation string `json:"disambiguation"`
	Country        string `json:"country"`
}

type mbArtistSearchResponse struct {
	Artists []mbArtistSearchItem `json:"artists"`
}

type mbReleaseGroupItem struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	PrimaryType      string           `json:"primary-type"`
	SecondaryTypes   []string         `json:"secondary-types"`
	FirstReleaseDate string           `json:"first-release-date"`
	ArtistCredit     []mbArtistCredit `json:"artist-credit"`
}

type mbReleaseGroupSearchResponse struct {
	ReleaseGroups []mbReleaseGroupItem `json:"release-groups"`
}

type mbRecordingReleaseRef struct {
	ID           string              `json:"id"`
	Title        string              `json:"title"`
	ReleaseGroup *mbReleaseGroupItem `json:"release-group"`
}

type mbRecordingItem struct {
	ID           string                  `json:"id"`
	Title        string                  `json:"title"`
	Length       int64                   `json:"length"`
	ISRCs        []string                `json:"isrcs"`
	ArtistCredit []mbArtistCredit        `json:"artist-credit"`
	Releases     []mbRecordingReleaseRef `json:"releases"`
}

type mbRecordingSearchResponse struct {
	Recordings []mbRecordingItem `json:"recordings"`
}

type mbArtistDetail struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	SortName       string               `json:"sort-name"`
	Disambiguation string               `json:"disambiguation"`
	Country        string               `json:"country"`
	Genres         []mbTag              `json:"genres"`
	Tags           []mbTag              `json:"tags"`
	ReleaseGroups  []mbReleaseGroupItem `json:"release-groups"`
}

type mbReleaseSummary struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Date   string `json:"date"`
}

type mbReleaseGroupDetail struct {
	ID               string             `json:"id"`
	Title            string             `json:"title"`
	PrimaryType      string             `json:"primary-type"`
	SecondaryTypes   []string           `json:"secondary-types"`
	FirstReleaseDate string             `json:"first-release-date"`
	ArtistCredit     []mbArtistCredit   `json:"artist-credit"`
	Releases         []mbReleaseSummary `json:"releases"`
}

type mbLabelInfo struct {
	Label *struct {
		Name string `json:"name"`
	} `json:"label"`
}

type mbMediumTrack struct {
	ID           string           `json:"id"`
	Position     int              `json:"position"`
	Title        string           `json:"title"`
	Length       int64            `json:"length"`
	ArtistCredit []mbArtistCredit `json:"artist-credit"`
	Recording    *mbRecordingItem `json:"recording"`
}

type mbMedium struct {
	Position int             `json:"position"`
	Tracks   []mbMediumTrack `json:"tracks"`
}

type mbReleaseDetail struct {
	ID           string              `json:"id"`
	Title        string              `json:"title"`
	Date         string              `json:"date"`
	ArtistCredit []mbArtistCredit    `json:"artist-credit"`
	ReleaseGroup *mbReleaseGroupItem `json:"release-group"`
	LabelInfo    []mbLabelInfo       `json:"label-info"`
	Media        []mbMedium          `json:"media"`
}
