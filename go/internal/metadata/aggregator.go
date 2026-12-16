package metadata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// AggregatorOptions configures a MetadataAggregator instance.
type AggregatorOptions struct {
	Version               string
	Endpoints             Endpoints
	Settings              config.MetadataSettings
	HomeDiscover          config.HomeDiscoverSettings
	Cache                 *library.MetadataCache
	Artwork               *ArtworkCache
	HTTPClient            *RateLimitedHTTPClient
	LocalFallback         LocalCatalogFallback
	KnownEntities         KnownEntitySource
	AvailabilityAnnotator AvailabilityAnnotator
	OfflineMode           bool
	Logger                *slog.Logger
}

// ClearCacheResult reports how many metadata rows and artwork files were removed.
type ClearCacheResult struct {
	ClearedMetadataEntries int64 `json:"cleared_metadata_entries"`
	ClearedArtworkFiles    int64 `json:"cleared_artwork_files"`
}

// MetadataAggregator is the unified facade coordinating SQLite cache lookups,
// rate-limited metadata providers, artwork/color extraction, and local tag fallback.
type MetadataAggregator struct {
	mu           sync.RWMutex
	settings     config.MetadataSettings
	homeDiscover config.HomeDiscoverSettings
	offline      bool

	logger                *slog.Logger
	cache                 *library.MetadataCache
	artwork               *ArtworkCache
	http                  *RateLimitedHTTPClient
	mb                    *MusicBrainzClient
	lb                    *ListenBrainzClient
	lrc                   *LRCLIBClient
	enrichers             *EnricherSuite
	localFallback         LocalCatalogFallback
	knownEntities         KnownEntitySource
	availabilityAnnotator AvailabilityAnnotator
}

// NewAggregator creates a MetadataAggregator wired to the given cache, artwork dir, and endpoints.
func NewAggregator(opts AggregatorOptions) *MetadataAggregator {
	endpoints := opts.Endpoints.MergeDefaults()
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = NewRateLimitedHTTPClient(opts.Version, nil)
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	fb := opts.LocalFallback
	if fb == nil {
		fb = NoopLocalFallback{}
	}
	hd := opts.HomeDiscover
	if hd == (config.HomeDiscoverSettings{}) {
		// Legacy unit callers that omit HomeDiscover keep FreshReleasesEnabled.
		hd = config.HomeDiscoverSettings{
			FreshReleasesEnabled: true,
			SelectedGenre:        config.DefaultHomeGenre,
			SelectedDecade:       config.DefaultHomeDecade,
		}
	} else {
		hd.SelectedGenre = config.NormalizeHomeGenre(hd.SelectedGenre)
		hd.SelectedDecade = config.NormalizeHomeDecade(hd.SelectedDecade)
	}

	if opts.Artwork != nil && opts.Cache != nil {
		opts.Artwork.WithNegativeCache(opts.Cache)
	}
	return &MetadataAggregator{
		settings:              opts.Settings,
		homeDiscover:          hd,
		offline:               opts.OfflineMode,
		logger:                logger,
		cache:                 opts.Cache,
		artwork:               opts.Artwork,
		http:                  httpClient,
		mb:                    NewMusicBrainzClient(endpoints.MusicBrainz, endpoints.CoverArtArchive, httpClient, opts.Cache),
		lb:                    NewListenBrainzClient(endpoints.ListenBrainz, httpClient, opts.Cache).WithLabsBaseURL(endpoints.ListenBrainzLabs),
		lrc:                   NewLRCLIBClient(endpoints.LRCLIB, httpClient, opts.Cache),
		enrichers:             NewEnricherSuite(endpoints, httpClient, opts.Cache),
		localFallback:         fb,
		knownEntities:         opts.KnownEntities,
		availabilityAnnotator: opts.AvailabilityAnnotator,
	}
}

// UpdateSettings updates active provider toggles and API keys atomically.
func (a *MetadataAggregator) UpdateSettings(s config.MetadataSettings) {
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
}

// Settings returns a snapshot of the active metadata settings.
func (a *MetadataAggregator) Settings() config.MetadataSettings {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings
}

// UpdateHomeDiscover updates the configurable Home discovery shelf settings atomically.
func (a *MetadataAggregator) UpdateHomeDiscover(hd config.HomeDiscoverSettings) {
	hd.SelectedGenre = config.NormalizeHomeGenre(hd.SelectedGenre)
	hd.SelectedDecade = config.NormalizeHomeDecade(hd.SelectedDecade)
	a.mu.Lock()
	a.homeDiscover = hd
	a.mu.Unlock()
}

// HomeDiscover returns a snapshot of the Home discovery shelf configuration.
func (a *MetadataAggregator) HomeDiscover() config.HomeDiscoverSettings {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.homeDiscover
}

// SetLocalFallback attaches a PeerPolis local tag fallback provider (used in UI Milestone 2).
func (a *MetadataAggregator) SetLocalFallback(fb LocalCatalogFallback) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if fb == nil {
		a.localFallback = NoopLocalFallback{}
		return
	}
	a.localFallback = fb
}

// SetKnownEntities attaches a local library matcher used for symbol-only queries.
func (a *MetadataAggregator) SetKnownEntities(src KnownEntitySource) {
	a.mu.Lock()
	a.knownEntities = src
	a.mu.Unlock()
}

func (a *MetadataAggregator) getKnownEntities() KnownEntitySource {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.knownEntities
}

// SetAvailabilityAnnotator attaches a PeerPolis availability annotator for TrackMeta pills.
func (a *MetadataAggregator) SetAvailabilityAnnotator(ann AvailabilityAnnotator) {
	a.mu.Lock()
	a.availabilityAnnotator = ann
	a.mu.Unlock()
}

func (a *MetadataAggregator) annotateAvailability(ctx context.Context, tracks []TrackMeta) {
	if len(tracks) == 0 {
		return
	}
	a.mu.RLock()
	ann := a.availabilityAnnotator
	a.mu.RUnlock()
	if ann == nil {
		return
	}
	annCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	ann.AnnotateTracks(annCtx, tracks)
}

func (a *MetadataAggregator) getLocalFallback() LocalCatalogFallback {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.localFallback
}

func (a *MetadataAggregator) isOffline() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.offline
}

// SetOfflineMode dynamically toggles offline mode on the metadata aggregator.
func (a *MetadataAggregator) SetOfflineMode(offline bool) {
	a.mu.Lock()
	a.offline = offline
	a.mu.Unlock()
}

// IsOffline reports whether remote metadata lookups are currently paused.
func (a *MetadataAggregator) IsOffline() bool {
	return a.isOffline()
}

// ListenBrainzClient exposes the underlying ListenBrainz client for Auto-Radio.
func (a *MetadataAggregator) ListenBrainzClient() *ListenBrainzClient {
	return a.lb
}

// MusicBrainzClient exposes the underlying MusicBrainz client for Auto-Radio.
func (a *MetadataAggregator) MusicBrainzClient() *MusicBrainzClient {
	return a.mb
}

// HTTPClient exposes the shared rate-limited HTTP client.
func (a *MetadataAggregator) HTTPClient() *RateLimitedHTTPClient {
	return a.http
}

// HomeRequestOptions overrides genre/decade filters for a single catalog.home query.
type HomeRequestOptions struct {
	Genre  string `json:"genre,omitempty"`
	Decade int    `json:"decade,omitempty"`
}

// GetHome builds configurable discovery shelves for HomeView (with graceful offline handling).
func (a *MetadataAggregator) GetHome(ctx context.Context) (HomeFeed, error) {
	return a.GetHomeWithOptions(ctx, nil)
}

// GetHomeWithOptions builds discovery shelves using persisted preferences plus optional filter overrides.
func (a *MetadataAggregator) GetHomeWithOptions(ctx context.Context, opts *HomeRequestOptions) (HomeFeed, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	settings := a.Settings()
	hd := a.HomeDiscover()
	if opts != nil {
		if strings.TrimSpace(opts.Genre) != "" {
			hd.SelectedGenre = config.NormalizeHomeGenre(opts.Genre)
		}
		if opts.Decade > 0 {
			hd.SelectedDecade = config.NormalizeHomeDecade(opts.Decade)
		}
	}
	feed := HomeFeed{
		Shelves:       make([]HomeShelf, 0),
		Config:        hd,
		Offline:       a.isOffline(),
		UpdatedAtUnix: time.Now().UTC().Unix(),
	}

	if a.isOffline() {
		feed.Warnings = append(feed.Warnings, "Offline mode active; remote discovery shelves are paused.")
		return feed, nil
	}

	appendShelf := func(id, title, subtitle string, releases []FreshRelease, err error, providerLabel string) bool {
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			feed.Warnings = append(feed.Warnings, fmt.Sprintf("%s discovery unavailable: %v", providerLabel, err))
			return true
		}
		if len(releases) == 0 {
			return true
		}
		items := make([]HomeItem, len(releases))
		for i, r := range releases {
			items[i] = HomeItem{
				EntityType:  "album",
				ID:          r.ReleaseGroupMBID,
				Title:       r.Title,
				Subtitle:    r.ArtistName,
				ArtistMBID:  r.ArtistMBID,
				AccentHex:   DefaultAccentHex,
				ReleaseDate: r.ReleaseDate,
			}
		}
		if settings.CoverArtArchiveEnabled && a.artwork != nil {
			a.populateHomeItemCovers(ctx, releases, items, 8)
		}
		feed.Shelves = append(feed.Shelves, HomeShelf{
			ID:       id,
			Title:    title,
			Subtitle: subtitle,
			Items:    items,
		})
		return true
	}

	if hd.PopularAllTimeEnabled && settings.ListenBrainzEnabled {
		releases, err := a.lb.GetSitewidePopularReleases(ctx, "all_time", 12)
		if !appendShelf("popular-all-time", "Popular Albums (All-Time)", "Most-listened albums on ListenBrainz", releases, err, "ListenBrainz") {
			return feed, ctx.Err()
		}
	}
	if hd.PopularMonthEnabled && settings.ListenBrainzEnabled {
		releases, err := a.lb.GetSitewidePopularReleases(ctx, "this_month", 12)
		if !appendShelf("popular-month", "Popular This Month", "Top albums over the last 30 days on ListenBrainz", releases, err, "ListenBrainz") {
			return feed, ctx.Err()
		}
	}
	if hd.PopularByGenreEnabled && settings.MusicBrainzEnabled {
		genre := config.NormalizeHomeGenre(hd.SelectedGenre)
		releases, err := a.mb.DiscoverReleaseGroupsByGenre(ctx, genre, 12)
		if !appendShelf(
			"popular-genre",
			fmt.Sprintf("Popular in %s", formatGenreTitle(genre)),
			fmt.Sprintf("Notable official albums tagged %q on MusicBrainz", genre),
			releases, err, "MusicBrainz",
		) {
			return feed, ctx.Err()
		}
	}
	if hd.PopularByDecadeEnabled && settings.MusicBrainzEnabled {
		decade := config.NormalizeHomeDecade(hd.SelectedDecade)
		releases, err := a.mb.DiscoverReleaseGroupsByDecade(ctx, decade, 12)
		if !appendShelf(
			"popular-decade",
			fmt.Sprintf("Popular in the %ds", decade),
			fmt.Sprintf("Official albums released between %d and %d", decade, decade+9),
			releases, err, "MusicBrainz",
		) {
			return feed, ctx.Err()
		}
	}
	if hd.FreshReleasesEnabled && settings.ListenBrainzEnabled {
		releases, err := a.lb.GetFreshReleases(ctx, 12)
		if !appendShelf("listenbrainz-fresh", "Fresh Community Releases", "Recent albums & singles surfaced by ListenBrainz", releases, err, "ListenBrainz") {
			return feed, ctx.Err()
		}
	}

	return feed, nil
}

func formatGenreTitle(genre string) string {
	words := strings.Fields(genre)
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// Search performs categorized catalog search across MusicBrainz, optional Deezer enricher,
// and the local PeerPolis fallback hook.
func (a *MetadataAggregator) Search(ctx context.Context, query, filter string, limit int) (SearchResults, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	q := strings.TrimSpace(query)
	normFilter := NormalizeSearchFilter(filter)
	limit = ClampSearchLimit(limit)

	res := SearchResults{
		Query:   q,
		Filter:  normFilter,
		Tracks:  make([]TrackMeta, 0),
		Artists: make([]ArtistSummary, 0),
		Albums:  make([]AlbumMeta, 0),
	}
	if q == "" {
		return res, nil
	}

	settings := a.Settings()
	plan := BuildSearchQueryPlan(q)

	wantArtists := normFilter == "all" || normFilter == "artists"
	wantAlbums := normFilter == "all" || normFilter == "albums"
	wantTracks := normFilter == "all" || normFilter == "tracks"

	// Always include PeerPolis local tag fallback (synthesizes virtual entities for private/unreleased content).
	if localRes, err := a.getLocalFallback().SearchLocal(ctx, q, limit); err == nil {
		if wantArtists {
			res.Artists = append(res.Artists, localRes.Artists...)
		}
		if wantAlbums {
			res.Albums = append(res.Albums, localRes.Albums...)
		}
		if wantTracks {
			res.Tracks = append(res.Tracks, localRes.Tracks...)
		}
	}

	// The core FTS tokenizer drops punctuation-only terms, so known library
	// entities are the only local source for symbol-only queries.
	if plan.Class == SearchQuerySymbolOnly {
		if known := a.getKnownEntities(); known != nil {
			if artists, err := known.MatchKnownArtists(ctx, q, 10); err == nil && wantArtists {
				res.Artists = mergeUniqueArtists(res.Artists, artists)
			}
			if albums, err := known.MatchKnownAlbums(ctx, q, 10); err == nil && wantAlbums {
				res.Albums = mergeUniqueAlbums(res.Albums, albums)
			}
		}
	}

	if a.isOffline() {
		res.Degraded = true
		for _, category := range searchFilterCategories(normFilter) {
			res.AddDegradedCategory(category)
		}
		res.Warnings = append(res.Warnings, "Offline mode active; showing local catalog matches only.")
		res.TopResult = computeTopResult(q, res)
		return res, nil
	}

	if plan.Class == SearchQuerySymbolOnly {
		res.Warnings = appendWarningUnique(res.Warnings, "Symbol-only names can't be matched in your local files; showing online catalog and saved-library matches.")
	}

	// Optional Deezer quick-search runs concurrently to enrich artist portraits without blocking MB.
	var (
		deezerMu      sync.Mutex
		deezerRes     DeezerQuickSearchResult
		deezerDone    = make(chan struct{})
		deezerEnabled = settings.DeezerEnabled && wantArtists && plan.Class != SearchQuerySymbolOnly
	)
	if deezerEnabled {
		go func() {
			defer close(deezerDone)
			if r, err := a.enrichers.QuickSearchDeezer(ctx, settings, q, min(6, limit)); err == nil {
				deezerMu.Lock()
				deezerRes = r
				deezerMu.Unlock()
			}
		}()
	} else {
		close(deezerDone)
	}

	if settings.MusicBrainzEnabled {
		if wantArtists {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			artists, err := a.mb.searchArtists(ctx, plan, limit)
			if err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				res.Degraded = true
				res.AddDegradedCategory("artists")
				res.Warnings = append(res.Warnings, fmt.Sprintf("MusicBrainz artist search failed: %v", err))
			} else {
				res.Artists = mergeUniqueArtists(res.Artists, artists)
			}
		}
		if wantAlbums {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			albums, err := a.mb.searchReleaseGroups(ctx, plan, limit)
			if err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				res.Degraded = true
				res.AddDegradedCategory("albums")
				res.Warnings = append(res.Warnings, fmt.Sprintf("MusicBrainz album search failed: %v", err))
			} else {
				res.Albums = mergeUniqueAlbums(res.Albums, albums)
			}
		}
		if wantTracks {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			tracks, err := a.mb.searchRecordings(ctx, plan, limit)
			if err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				res.Degraded = true
				res.AddDegradedCategory("tracks")
				res.Warnings = append(res.Warnings, fmt.Sprintf("MusicBrainz track search failed: %v", err))
			} else {
				res.Tracks = mergeUniqueTracks(res.Tracks, tracks)
			}
		}
	}

	<-deezerDone
	if deezerEnabled && a.artwork != nil {
		deezerMu.Lock()
		portraits := deezerRes.ArtistPortraits
		deezerMu.Unlock()
		for i := range res.Artists {
			if res.Artists[i].AvatarLocalPath != "" {
				continue
			}
			if portraitURL, ok := portraits[strings.ToLower(res.Artists[i].Name)]; ok {
				if localPath, accent, err := a.artwork.Ensure(ctx, portraitURL); err == nil {
					res.Artists[i].AvatarLocalPath = localPath
					res.Artists[i].AccentHex = accent
				}
			}
		}
	}

	if settings.CoverArtArchiveEnabled && a.artwork != nil && len(res.Albums) > 0 {
		a.populateAlbumCovers(ctx, res.Albums, min(6, len(res.Albums)), 250)
	}

	a.annotateAvailability(ctx, res.Tracks)

	res.TopResult = computeTopResult(q, res)
	return res, nil
}

// GetArtist fetches canonical artist metadata, discography, popular tracks, related artists,
// optional bio/banner enrichments, and local cached artwork + AccentHex.
func (a *MetadataAggregator) GetArtist(ctx context.Context, mbid string) (*ArtistMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id := strings.TrimSpace(mbid)
	if id == "" {
		return nil, errors.New("artist mbid must not be empty")
	}

	if strings.HasPrefix(id, "local:") {
		if localArtist, err := a.getLocalFallback().GetLocalArtist(ctx, id); err == nil && localArtist != nil {
			return localArtist, nil
		}
		return nil, fmt.Errorf("local artist not found: %s", id)
	}

	settings := a.Settings()
	if !settings.MusicBrainzEnabled || a.isOffline() {
		if localArtist, err := a.getLocalFallback().GetLocalArtist(ctx, id); err == nil && localArtist != nil {
			return localArtist, nil
		}
		if a.isOffline() {
			return nil, errors.New("offline mode active and artist is not available locally")
		}
		return nil, errors.New("MusicBrainz metadata provider is disabled")
	}

	artist, err := a.mb.GetArtist(ctx, id)
	if err != nil {
		if localArtist, fbErr := a.getLocalFallback().GetLocalArtist(ctx, id); fbErr == nil && localArtist != nil {
			return localArtist, nil
		}
		return nil, err
	}

	// Enrich concurrently from ListenBrainz + enabled optional enrichers.
	var (
		wg         sync.WaitGroup
		popTracks  []TrackMeta
		lbSimilar  []ArtistSummary
		enrichment ArtistEnrichment
		enrichMu   sync.Mutex
	)

	if settings.ListenBrainzEnabled {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if tracks, err := a.lb.GetArtistPopularTracks(ctx, artist.MBID, artist.Name, 10); err == nil {
				enrichMu.Lock()
				popTracks = tracks
				enrichMu.Unlock()
			}
		}()
		go func() {
			defer wg.Done()
			if similar, err := a.lb.GetSimilarArtists(ctx, artist.MBID, 10); err == nil {
				enrichMu.Lock()
				lbSimilar = similar
				enrichMu.Unlock()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		enr := a.enrichers.EnrichArtist(ctx, settings, artist.MBID, artist.Name)
		enrichMu.Lock()
		enrichment = enr
		enrichMu.Unlock()
	}()

	wg.Wait()

	if len(popTracks) > 0 {
		artist.PopularTracks = popTracks
	}
	if enrichment.Bio != "" {
		artist.Bio = enrichment.Bio
	}

	similarMerged := mergeUniqueArtists(lbSimilar, enrichment.SimilarArtists)
	artist.SimilarArtists = similarMerged
	artist.SimilarArtistMBIDs = make([]string, 0, len(similarMerged))
	for _, s := range similarMerged {
		if s.MBID != "" {
			artist.SimilarArtistMBIDs = append(artist.SimilarArtistMBIDs, s.MBID)
		}
	}

	if a.artwork != nil {
		if enrichment.BannerURL != "" {
			if localPath, accent, err := a.artwork.Ensure(ctx, enrichment.BannerURL); err == nil {
				artist.BannerLocalPath = localPath
				artist.AccentHex = accent
			}
		}
		if enrichment.AvatarURL != "" {
			if localPath, accent, err := a.artwork.Ensure(ctx, enrichment.AvatarURL); err == nil {
				artist.AvatarLocalPath = localPath
				if artist.BannerLocalPath == "" {
					artist.AccentHex = accent
				}
			}
		}

		if settings.CoverArtArchiveEnabled {
			a.populateAlbumCovers(ctx, artist.Albums, min(8, len(artist.Albums)), 250)
			a.populateAlbumCovers(ctx, artist.SinglesAndEPs, min(4, len(artist.SinglesAndEPs)), 250)
			a.populateAlbumCovers(ctx, artist.Compilations, min(4, len(artist.Compilations)), 250)
			a.populateAlbumCovers(ctx, artist.LiveAlbums, min(4, len(artist.LiveAlbums)), 250)

			// Fall back to the first album's artwork for ambient AccentHex and avatar if absent.
			if artist.AccentHex == DefaultAccentHex || artist.AvatarLocalPath == "" {
				for _, bucket := range [][]AlbumMeta{artist.Albums, artist.SinglesAndEPs, artist.Compilations, artist.LiveAlbums} {
					for _, alb := range bucket {
						if alb.CoverThumbPath != "" {
							if artist.AvatarLocalPath == "" {
								artist.AvatarLocalPath = alb.CoverThumbPath
							}
							if artist.AccentHex == DefaultAccentHex && alb.AccentHex != "" {
								artist.AccentHex = alb.AccentHex
							}
							break
						}
					}
					if artist.AvatarLocalPath != "" {
						break
					}
				}
			}
		}
	}

	a.annotateAvailability(ctx, artist.PopularTracks)

	return artist, nil
}

// GetAlbum fetches canonical album details, numbered tracklist, high-res cover art, and AccentHex.
func (a *MetadataAggregator) GetAlbum(ctx context.Context, mbid string) (*AlbumMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id := strings.TrimSpace(mbid)
	if id == "" {
		return nil, errors.New("album mbid must not be empty")
	}

	if strings.HasPrefix(id, "local:") {
		if localAlbum, err := a.getLocalFallback().GetLocalAlbum(ctx, id); err == nil && localAlbum != nil {
			return localAlbum, nil
		}
		return nil, fmt.Errorf("local album not found: %s", id)
	}

	settings := a.Settings()
	if !settings.MusicBrainzEnabled || a.isOffline() {
		if localAlbum, err := a.getLocalFallback().GetLocalAlbum(ctx, id); err == nil && localAlbum != nil {
			return localAlbum, nil
		}
		if a.isOffline() {
			return nil, errors.New("offline mode active and album is not available locally")
		}
		return nil, errors.New("MusicBrainz metadata provider is disabled")
	}

	album, err := a.mb.GetAlbum(ctx, id)
	if err != nil {
		if localAlbum, fbErr := a.getLocalFallback().GetLocalAlbum(ctx, id); fbErr == nil && localAlbum != nil {
			return localAlbum, nil
		}
		return nil, err
	}

	if settings.CoverArtArchiveEnabled && a.artwork != nil {
		entityType := "release-group"
		coverID := album.ReleaseGroupMBID
		if coverID == "" {
			entityType = "release"
			coverID = album.PreferredReleaseMBID
		}

		// Try 500px for high-res header + 250px thumbnail (falling back to release MBID if RG lacks front art).
		fullURL := a.mb.CoverArtURL(entityType, coverID, 500)
		if fullPath, accent, err := a.artwork.Ensure(ctx, fullURL); err == nil {
			album.CoverFullPath = fullPath
			album.CoverThumbPath = fullPath
			album.AccentHex = accent
		} else if album.PreferredReleaseMBID != "" && album.PreferredReleaseMBID != coverID {
			relURL := a.mb.CoverArtURL("release", album.PreferredReleaseMBID, 500)
			if fullPath, accent, err2 := a.artwork.Ensure(ctx, relURL); err2 == nil {
				album.CoverFullPath = fullPath
				album.CoverThumbPath = fullPath
				album.AccentHex = accent
			}
		}

		if album.CoverThumbPath != "" {
			for i := range album.Tracks {
				album.Tracks[i].CoverPath = album.CoverThumbPath
			}
		}
	}

	a.annotateAvailability(ctx, album.Tracks)

	return album, nil
}

// GetLyrics fetches time-synced or plain lyrics via LRCLIB (cached permanently in SQLite).
func (a *MetadataAggregator) GetLyrics(ctx context.Context, query LyricsQuery) (*LyricsData, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !a.Settings().LRCLIBEnabled {
		return nil, ErrLyricsProviderDisabled
	}
	return a.lrc.GetLyrics(ctx, query)
}

// CacheStats returns combined SQLite metadata cache and local artwork cache statistics.
func (a *MetadataAggregator) CacheStats(ctx context.Context) (CacheStatsSummary, error) {
	summary := CacheStatsSummary{
		ProviderCounts: make(map[string]int64),
	}
	if a.cache != nil {
		dbStats, err := a.cache.Stats(ctx)
		if err != nil {
			return summary, err
		}
		summary.MetadataEntries = dbStats.TotalEntries
		summary.ExpiredEntries = dbStats.ExpiredEntries
		summary.ProviderCounts = dbStats.ProviderCounts
		summary.MetadataDBBytes = dbStats.DBSizeBytes
	}
	if a.artwork != nil {
		artStats, err := a.artwork.Stats()
		if err != nil {
			return summary, err
		}
		summary.ArtworkFiles = artStats.FileCount
		summary.ArtworkBytes = artStats.TotalBytes
	}
	summary.TotalBytes = summary.MetadataDBBytes + summary.ArtworkBytes
	return summary, nil
}

// ClearCache clears SQLite metadata cache, local artwork cache, or both ("all"/"").
func (a *MetadataAggregator) ClearCache(ctx context.Context, target string) (ClearCacheResult, error) {
	var res ClearCacheResult
	mode := strings.ToLower(strings.TrimSpace(target))
	if mode == "" {
		mode = "all"
	}

	if (mode == "all" || mode == "metadata") && a.cache != nil {
		cleared, err := a.cache.Clear(ctx, "")
		if err != nil {
			return res, err
		}
		res.ClearedMetadataEntries = cleared
	}
	if (mode == "all" || mode == "artwork") && a.artwork != nil {
		cleared, err := a.artwork.Clear()
		if err != nil {
			return res, err
		}
		res.ClearedArtworkFiles = cleared
	}
	return res, nil
}

func (a *MetadataAggregator) populateAlbumCovers(ctx context.Context, albums []AlbumMeta, maxCount int, size int) {
	limit := min(maxCount, len(albums))
	if limit <= 0 {
		return
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		if albums[i].CoverThumbPath != "" || albums[i].ReleaseGroupMBID == "" {
			continue
		}
		idx := i
		coverURL := a.mb.CoverArtURL("release-group", albums[idx].ReleaseGroupMBID, size)
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if localPath, accent, err := a.artwork.Ensure(ctx, coverURL); err == nil {
				albums[idx].CoverThumbPath = localPath
				albums[idx].AccentHex = accent
			}
		}()
	}
	wg.Wait()
}

func (a *MetadataAggregator) populateHomeItemCovers(ctx context.Context, releases []FreshRelease, items []HomeItem, maxCount int) {
	limit := min(maxCount, len(releases))
	if limit <= 0 {
		return
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		idx := i
		var coverURL string
		if releases[idx].CAAReleaseMBID != "" {
			coverURL = a.mb.CoverArtURL("release", releases[idx].CAAReleaseMBID, 250)
		} else if releases[idx].ReleaseGroupMBID != "" {
			coverURL = a.mb.CoverArtURL("release-group", releases[idx].ReleaseGroupMBID, 250)
		}
		if coverURL == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if localPath, accent, err := a.artwork.Ensure(ctx, coverURL); err == nil {
				items[idx].CoverPath = localPath
				items[idx].AccentHex = accent
			}
		}()
	}
	wg.Wait()
}

// NormalizeSearchFilter maps UI/search filter spellings onto the canonical
// category keys ("all", "tracks", "artists", "albums"). Inputs "", "Artist",
// " ARTISTS ", and "song" therefore map deterministically, and the router plus
// the aggregated response echo use exactly the same keys as the QML layer.
func NormalizeSearchFilter(filter string) string {
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "tracks", "track", "songs", "song":
		return "tracks"
	case "artists", "artist":
		return "artists"
	case "albums", "album":
		return "albums"
	default:
		return "all"
	}
}

// ClampSearchLimit applies the shared search limit bounds so the router cache
// key and the aggregator agree on the effective limit for a request.
func ClampSearchLimit(limit int) int {
	if limit <= 0 {
		return 10
	}
	if limit > 30 {
		return 30
	}
	return limit
}

// appendWarningUnique appends msg unless an identical warning is already present.
func appendWarningUnique(warnings []string, msg string) []string {
	for _, existing := range warnings {
		if existing == msg {
			return warnings
		}
	}
	return append(warnings, msg)
}

// searchFilterCategories returns the canonical categories selected by a
// normalized filter, in the stable order used for DegradedCategories.
func searchFilterCategories(normFilter string) []string {
	switch normFilter {
	case "artists":
		return []string{"artists"}
	case "albums":
		return []string{"albums"}
	case "tracks":
		return []string{"tracks"}
	default:
		return []string{"artists", "albums", "tracks"}
	}
}

func computeTopResult(query string, res SearchResults) *TopResult {
	q := strings.ToLower(strings.TrimSpace(query))

	// Exact title/name match takes priority across Artists -> Albums -> Tracks.
	for _, a := range res.Artists {
		if strings.ToLower(strings.TrimSpace(a.Name)) == q {
			return &TopResult{
				EntityType: "artist",
				ID:         a.MBID,
				Title:      a.Name,
				Subtitle:   "Artist",
				ArtistMBID: a.MBID,
				CoverPath:  a.AvatarLocalPath,
				AccentHex:  nonEmptyHex(a.AccentHex),
			}
		}
	}
	for _, alb := range res.Albums {
		if strings.ToLower(strings.TrimSpace(alb.Title)) == q {
			return &TopResult{
				EntityType: "album",
				ID:         alb.ReleaseGroupMBID,
				Title:      alb.Title,
				Subtitle:   alb.ArtistName,
				ArtistMBID: alb.ArtistMBID,
				AlbumMBID:  alb.ReleaseGroupMBID,
				CoverPath:  alb.CoverThumbPath,
				AccentHex:  nonEmptyHex(alb.AccentHex),
			}
		}
	}
	for _, tr := range res.Tracks {
		if strings.ToLower(strings.TrimSpace(tr.Title)) == q {
			return &TopResult{
				EntityType: "track",
				ID:         tr.RecordingMBID,
				Title:      tr.Title,
				Subtitle:   tr.ArtistName,
				ArtistMBID: tr.ArtistMBID,
				AlbumMBID:  tr.AlbumMBID,
				CoverPath:  tr.CoverPath,
				AccentHex:  DefaultAccentHex,
			}
		}
	}

	// Fallback to first available artist, album, or track.
	if len(res.Artists) > 0 {
		a := res.Artists[0]
		return &TopResult{
			EntityType: "artist",
			ID:         a.MBID,
			Title:      a.Name,
			Subtitle:   "Artist",
			ArtistMBID: a.MBID,
			CoverPath:  a.AvatarLocalPath,
			AccentHex:  nonEmptyHex(a.AccentHex),
		}
	}
	if len(res.Albums) > 0 {
		alb := res.Albums[0]
		return &TopResult{
			EntityType: "album",
			ID:         alb.ReleaseGroupMBID,
			Title:      alb.Title,
			Subtitle:   alb.ArtistName,
			ArtistMBID: alb.ArtistMBID,
			AlbumMBID:  alb.ReleaseGroupMBID,
			CoverPath:  alb.CoverThumbPath,
			AccentHex:  nonEmptyHex(alb.AccentHex),
		}
	}
	if len(res.Tracks) > 0 {
		tr := res.Tracks[0]
		return &TopResult{
			EntityType: "track",
			ID:         tr.RecordingMBID,
			Title:      tr.Title,
			Subtitle:   tr.ArtistName,
			ArtistMBID: tr.ArtistMBID,
			AlbumMBID:  tr.AlbumMBID,
			CoverPath:  tr.CoverPath,
			AccentHex:  DefaultAccentHex,
		}
	}
	return nil
}

func nonEmptyHex(hex string) string {
	if strings.TrimSpace(hex) == "" {
		return DefaultAccentHex
	}
	return hex
}

func mergeUniqueArtists(base, extra []ArtistSummary) []ArtistSummary {
	out := make([]ArtistSummary, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, list := range [][]ArtistSummary{base, extra} {
		for _, a := range list {
			key := strings.ToLower(strings.TrimSpace(a.MBID))
			if key == "" {
				key = "name:" + strings.ToLower(strings.TrimSpace(a.Name))
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, a)
		}
	}
	return out
}

func mergeUniqueAlbums(base, extra []AlbumMeta) []AlbumMeta {
	out := make([]AlbumMeta, 0, len(base)+len(extra))
	seen := make(map[string]struct{}, len(base)+len(extra))
	for _, list := range [][]AlbumMeta{base, extra} {
		for _, alb := range list {
			key := strings.ToLower(strings.TrimSpace(alb.ReleaseGroupMBID))
			if key == "" {
				key = "title:" + strings.ToLower(strings.TrimSpace(alb.Title))
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, alb)
		}
	}
	return out
}

func mergeUniqueTracks(base, extra []TrackMeta) []TrackMeta {
	out := make([]TrackMeta, 0, len(base)+len(extra))
	idxByKey := make(map[string]int, len(base)+len(extra))
	for _, list := range [][]TrackMeta{base, extra} {
		for _, tr := range list {
			key := strings.ToLower(strings.TrimSpace(tr.RecordingMBID))
			if key == "" {
				key = "track:" + strings.ToLower(strings.TrimSpace(tr.ArtistName+"|"+tr.Title))
			}
			if idx, dup := idxByKey[key]; dup {
				if availRank(tr.AvailabilityTier) > availRank(out[idx].AvailabilityTier) {
					out[idx].AvailabilityTier = tr.AvailabilityTier
				}
				continue
			}
			idxByKey[key] = len(out)
			out = append(out, tr)
		}
	}
	return out
}

func availRank(tier string) int {
	switch tier {
	case AvailabilityLocal:
		return 4
	case AvailabilityPrivateGroup:
		return 3
	case AvailabilityPublicGroup:
		return 2
	case AvailabilityExternal:
		return 1
	default:
		return 0
	}
}
