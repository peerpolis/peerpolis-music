package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

const (
	progressiveArtistCeiling = 15 * time.Second
	progressiveAlbumCeiling  = 12 * time.Second
)

// TrackPatch is a lightweight availability update keyed by recording MBID.
type TrackPatch struct {
	RecordingMBID    string `json:"recording_mbid"`
	TrackKey         string `json:"track_key"`
	AvailabilityTier string `json:"availability_tier"`
}

// ArtistPatch is the payload emitted for catalog.artist.patch events (UI M96).
type ArtistPatch struct {
	MBID               string          `json:"mbid"`
	ViewToken          string          `json:"view_token"`
	Section            string          `json:"section"`
	PopularTracks      []TrackMeta     `json:"popular_tracks,omitempty"`
	Tracks             []TrackPatch    `json:"tracks,omitempty"`
	Bio                string          `json:"bio,omitempty"`
	AvatarLocalPath    string          `json:"avatar_local_path,omitempty"`
	BannerLocalPath    string          `json:"banner_local_path,omitempty"`
	AccentHex          string          `json:"accent_hex,omitempty"`
	SimilarArtists     []ArtistSummary `json:"similar_artists,omitempty"`
	SimilarArtistMBIDs []string        `json:"similar_artist_mbids,omitempty"`
	TargetMBID         string          `json:"target_mbid,omitempty"`
	Name               string          `json:"name,omitempty"`
	Bucket             string          `json:"bucket,omitempty"`
	ReleaseGroupMBID   string          `json:"release_group_mbid,omitempty"`
	CoverThumbPath     string          `json:"cover_thumb_path,omitempty"`
	Enriching          *bool           `json:"enriching,omitempty"`
}

// AlbumPatch is the payload emitted for catalog.album.patch events (UI M96).
type AlbumPatch struct {
	MBID             string       `json:"mbid"`
	ReleaseGroupMBID string       `json:"release_group_mbid"`
	ViewToken        string       `json:"view_token"`
	Section          string       `json:"section"`
	Title            string       `json:"title,omitempty"`
	ArtistMBID       string       `json:"artist_mbid,omitempty"`
	ArtistName       string       `json:"artist_name,omitempty"`
	ReleaseType      string       `json:"release_type,omitempty"`
	ReleaseDate      string       `json:"release_date,omitempty"`
	CoverFullPath    string       `json:"cover_full_path,omitempty"`
	CoverThumbPath   string       `json:"cover_thumb_path,omitempty"`
	AccentHex        string       `json:"accent_hex,omitempty"`
	Tracks           []TrackPatch `json:"tracks,omitempty"`
	Enriching        *bool        `json:"enriching,omitempty"`
}

func boolPointer(v bool) *bool { return &v }

func closedDoneChannel() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func (a *MetadataAggregator) hasAvailabilityAnnotator() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.availabilityAnnotator != nil
}

func availabilityPatches(tracks []TrackMeta) []TrackPatch {
	out := make([]TrackPatch, 0, len(tracks))
	for _, tr := range tracks {
		key := strings.TrimSpace(tr.RecordingMBID)
		if key == "" {
			continue
		}
		out = append(out, TrackPatch{
			RecordingMBID:    tr.RecordingMBID,
			TrackKey:         key,
			AvailabilityTier: tr.AvailabilityTier,
		})
	}
	return out
}

// GetArtistStage1 returns canonical MusicBrainz artist metadata and the full
// categorized discography with any already disk-cached covers/portraits attached
// (zero network calls for artwork, ListenBrainz, or enrichers). UI M96.
func (a *MetadataAggregator) GetArtistStage1(ctx context.Context, mbid string) (*ArtistMeta, error) {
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

	if a.artwork != nil {
		avatarURL, bannerURL := a.cachedArtistEnrichmentURLs(ctx, settings, artist.MBID, artist.Name)
		if avatarURL != "" {
			if localPath, accent, ok := a.artwork.LookupCached(avatarURL); ok {
				artist.AvatarLocalPath = localPath
				if artist.AccentHex == "" || artist.AccentHex == DefaultAccentHex {
					artist.AccentHex = accent
				}
			}
		}
		if bannerURL != "" {
			if localPath, accent, ok := a.artwork.LookupCached(bannerURL); ok {
				artist.BannerLocalPath = localPath
				if accent != "" {
					artist.AccentHex = accent
				}
			}
		}
		if settings.CoverArtArchiveEnabled && a.mb != nil {
			a.attachCachedAlbumCovers(artist.Albums, 250)
			a.attachCachedAlbumCovers(artist.SinglesAndEPs, 250)
			a.attachCachedAlbumCovers(artist.Compilations, 250)
			a.attachCachedAlbumCovers(artist.LiveAlbums, 250)
		}
	}

	return artist, nil
}

func (a *MetadataAggregator) attachCachedAlbumCovers(albums []AlbumMeta, size int) {
	if a.artwork == nil || a.mb == nil {
		return
	}
	for i := range albums {
		if albums[i].CoverThumbPath != "" || albums[i].ReleaseGroupMBID == "" {
			continue
		}
		url := a.mb.CoverArtURL("release-group", albums[i].ReleaseGroupMBID, size)
		if localPath, accent, ok := a.artwork.LookupCached(url); ok {
			albums[i].CoverThumbPath = localPath
			albums[i].AccentHex = accent
		}
	}
}

func (a *MetadataAggregator) cachedArtistEnrichmentURLs(ctx context.Context, settings config.MetadataSettings, mbid, artistName string) (avatarURL, bannerURL string) {
	if a.enrichers != nil {
		avatarURL = a.enrichers.LookupCachedArtistPortraitURL(ctx, settings, mbid, artistName)
	}
	if a.cache == nil || strings.TrimSpace(mbid) == "" {
		return avatarURL, bannerURL
	}
	if settings.TheAudioDBEnabled && strings.TrimSpace(settings.TheAudioDBAPIKey) != "" {
		if entry, found, err := a.cache.Get(ctx, "tadb:artist:"+mbid); err == nil && found && entry != nil && !entry.Expired {
			var resp theAudioDBResponse
			if json.Unmarshal([]byte(entry.PayloadJSON), &resp) == nil && len(resp.Artists) > 0 {
				item := resp.Artists[0]
				if avatarURL == "" {
					avatarURL = strings.TrimSpace(item.ArtistThumb)
				}
				bannerURL = firstNonEmpty(item.ArtistFanart, item.ArtistBanner, item.ArtistFanart2)
			}
		}
	}
	if settings.FanartTVEnabled && strings.TrimSpace(settings.FanartTVAPIKey) != "" {
		if entry, found, err := a.cache.Get(ctx, "fanart:artist:"+mbid); err == nil && found && entry != nil && !entry.Expired {
			var resp fanartTVResponse
			if json.Unmarshal([]byte(entry.PayloadJSON), &resp) == nil {
				var av, bn string
				if len(resp.ArtistThumb) > 0 {
					av = strings.TrimSpace(resp.ArtistThumb[0].URL)
				}
				if len(resp.ArtistBackground) > 0 {
					bn = strings.TrimSpace(resp.ArtistBackground[0].URL)
				} else if len(resp.MusicBanner) > 0 {
					bn = strings.TrimSpace(resp.MusicBanner[0].URL)
				}
				if avatarURL == "" {
					avatarURL = av
				}
				if bannerURL == "" {
					bannerURL = bn
				}
			}
		}
	}
	return avatarURL, bannerURL
}

// EnrichArtistProgressive streams background enrichment patches for an artist
// already returned by GetArtistStage1 (UI M96). It blocks until all workers
// finish, the parent context is canceled, or the 15 s ceiling expires.
func (a *MetadataAggregator) EnrichArtistProgressive(ctx context.Context, artist *ArtistMeta, viewToken string, emit func(ArtistPatch)) {
	if ctx == nil {
		ctx = context.Background()
	}
	if artist == nil || emit == nil {
		return
	}
	base := *artist
	base.Albums = append([]AlbumMeta(nil), artist.Albums...)
	base.SinglesAndEPs = append([]AlbumMeta(nil), artist.SinglesAndEPs...)
	base.Compilations = append([]AlbumMeta(nil), artist.Compilations...)
	base.LiveAlbums = append([]AlbumMeta(nil), artist.LiveAlbums...)
	settings := a.Settings()

	runCtx, cancel := context.WithTimeout(ctx, progressiveArtistCeiling)
	defer cancel()

	emitPatch := func(patch ArtistPatch) {
		if ctx.Err() != nil {
			return
		}
		patch.MBID = base.MBID
		patch.ViewToken = viewToken
		emit(patch)
	}

	type sharedState struct {
		mu               sync.Mutex
		avatarSet        bool
		accentSet        bool
		firstCoverPath   string
		firstCoverAccent string
	}
	state := &sharedState{
		avatarSet: base.AvatarLocalPath != "",
		accentSet: base.AccentHex != "" && base.AccentHex != DefaultAccentHex,
	}

	var (
		enrichMu   sync.Mutex
		enrichVal  ArtistEnrichment
		enrichDone = make(chan struct{})
	)

	var wg sync.WaitGroup

	// Goroutine A: ListenBrainz popular tracks + availability annotation.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !settings.ListenBrainzEnabled || a.lb == nil {
			return
		}
		tracks, err := a.lb.GetArtistPopularTracks(runCtx, base.MBID, base.Name, 10)
		if err != nil || len(tracks) == 0 || runCtx.Err() != nil || ctx.Err() != nil {
			return
		}
		emitPatch(ArtistPatch{
			Section:       "popular_tracks",
			PopularTracks: append([]TrackMeta(nil), tracks...),
		})
		a.annotateAvailability(runCtx, tracks)
		if runCtx.Err() != nil || ctx.Err() != nil {
			return
		}
		patches := availabilityPatches(tracks)
		if len(patches) > 0 {
			emitPatch(ArtistPatch{
				Section: "popular_availability",
				Tracks:  patches,
			})
		}
	}()

	// Goroutine B: parallel provider enrichment + banner/avatar download.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var enr ArtistEnrichment
		if a.enrichers != nil {
			enr = a.enrichers.EnrichArtist(runCtx, settings, base.MBID, base.Name)
		}
		enrichMu.Lock()
		enrichVal = enr
		enrichMu.Unlock()
		close(enrichDone)

		var (
			bannerPath, bannerAccent string
			avatarPath, avatarAccent string
			mediaWG                  sync.WaitGroup
		)
		if a.artwork != nil {
			if enr.BannerURL != "" {
				mediaWG.Add(1)
				go func() {
					defer mediaWG.Done()
					if localPath, accent, err := a.artwork.Ensure(runCtx, enr.BannerURL); err == nil && runCtx.Err() == nil {
						bannerPath, bannerAccent = localPath, accent
					}
				}()
			}
			if enr.AvatarURL != "" {
				mediaWG.Add(1)
				go func() {
					defer mediaWG.Done()
					if localPath, accent, err := a.artwork.Ensure(runCtx, enr.AvatarURL); err == nil && runCtx.Err() == nil {
						avatarPath, avatarAccent = localPath, accent
					}
				}()
			}
		}
		mediaWG.Wait()
		if runCtx.Err() != nil || ctx.Err() != nil {
			return
		}

		patch := ArtistPatch{Section: "enrichment"}
		if enr.Bio != "" {
			patch.Bio = enr.Bio
		}
		if bannerPath != "" {
			patch.BannerLocalPath = bannerPath
		}
		if avatarPath != "" {
			patch.AvatarLocalPath = avatarPath
		}
		accent := ""
		switch {
		case bannerPath != "":
			accent = bannerAccent
		case avatarPath != "":
			accent = avatarAccent
		}
		if patch.AvatarLocalPath == "" && settings.CoverArtArchiveEnabled {
			// Fall back to an already cached album cover when no artist portrait exists.
			for _, bucket := range [][]AlbumMeta{base.Albums, base.SinglesAndEPs, base.Compilations, base.LiveAlbums} {
				for _, alb := range bucket {
					if alb.CoverThumbPath != "" {
						patch.AvatarLocalPath = alb.CoverThumbPath
						if accent == "" && alb.AccentHex != "" && alb.AccentHex != DefaultAccentHex {
							accent = alb.AccentHex
						}
						break
					}
				}
				if patch.AvatarLocalPath != "" {
					break
				}
			}
		}
		if accent != "" {
			patch.AccentHex = accent
		}
		if patch.Bio != "" || patch.AvatarLocalPath != "" || patch.BannerLocalPath != "" || patch.AccentHex != "" {
			state.mu.Lock()
			if patch.AvatarLocalPath != "" {
				state.avatarSet = true
			}
			if patch.AccentHex != "" {
				state.accentSet = true
			}
			state.mu.Unlock()
			emitPatch(patch)
		}
	}()

	// Goroutine C: similar artists + their circular portraits.
	wg.Add(1)
	go func() {
		defer wg.Done()
		var lbSimilar []ArtistSummary
		if settings.ListenBrainzEnabled && a.lb != nil {
			if similar, err := a.lb.GetSimilarArtists(runCtx, base.MBID, 10); err == nil {
				lbSimilar = similar
			}
		}
		var lastFMSimilar []ArtistSummary
		if len(lbSimilar) == 0 {
			select {
			case <-enrichDone:
			case <-runCtx.Done():
				return
			}
			enrichMu.Lock()
			lastFMSimilar = enrichVal.SimilarArtists
			enrichMu.Unlock()
		} else {
			select {
			case <-enrichDone:
				enrichMu.Lock()
				lastFMSimilar = enrichVal.SimilarArtists
				enrichMu.Unlock()
			default:
			}
		}

		merged := mergeUniqueArtists(lbSimilar, lastFMSimilar)
		if len(merged) == 0 {
			return
		}
		if len(merged) > 10 {
			merged = merged[:10]
		}
		if a.artwork != nil {
			for i := range merged {
				var url string
				if a.enrichers != nil {
					url = a.enrichers.LookupCachedArtistPortraitURL(runCtx, settings, merged[i].MBID, merged[i].Name)
				}
				if url == "" {
					continue
				}
				if localPath, accent, ok := a.artwork.LookupCached(url); ok {
					merged[i].AvatarLocalPath = localPath
					merged[i].AccentHex = accent
				}
			}
		}
		if runCtx.Err() != nil || ctx.Err() != nil {
			return
		}
		mbids := make([]string, 0, len(merged))
		for _, s := range merged {
			if s.MBID != "" {
				mbids = append(mbids, s.MBID)
			}
		}
		emitPatch(ArtistPatch{
			Section:            "similar_artists",
			SimilarArtists:     merged,
			SimilarArtistMBIDs: mbids,
		})

		sem := make(chan struct{}, 4)
		var portraitWG sync.WaitGroup
	targetsLoop:
		for i := range merged {
			s := merged[i]
			if s.AvatarLocalPath != "" || (s.Name == "" && s.MBID == "") {
				continue
			}
			if runCtx.Err() != nil || ctx.Err() != nil {
				break
			}
			select {
			case sem <- struct{}{}:
			case <-runCtx.Done():
				break targetsLoop
			}
			portraitWG.Add(1)
			go func(target ArtistSummary) {
				defer portraitWG.Done()
				defer func() { <-sem }()
				if a.enrichers == nil || a.artwork == nil {
					return
				}
				url, err := a.enrichers.ResolveArtistPortraitURL(runCtx, settings, target.MBID, target.Name)
				if err != nil || strings.TrimSpace(url) == "" {
					return
				}
				localPath, accent, err := a.artwork.Ensure(runCtx, url)
				if err != nil || localPath == "" || runCtx.Err() != nil || ctx.Err() != nil {
					return
				}
				emitPatch(ArtistPatch{
					Section:         "similar_artist_avatar",
					TargetMBID:      target.MBID,
					Name:            target.Name,
					AvatarLocalPath: localPath,
					AccentHex:       accent,
				})
			}(s)
		}
		portraitWG.Wait()
	}()

	// Goroutine D: prioritized discography covers (albums first, then hidden buckets).
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !settings.CoverArtArchiveEnabled || a.artwork == nil || a.mb == nil {
			return
		}
		type bucketSpec struct {
			key    string
			albums []AlbumMeta
			limit  int
		}
		specs := []bucketSpec{
			{key: "albums", albums: base.Albums, limit: 12},
			{key: "singles", albums: base.SinglesAndEPs, limit: 6},
			{key: "compilations", albums: base.Compilations, limit: 4},
			{key: "live", albums: base.LiveAlbums, limit: 4},
		}
		for _, spec := range specs {
			if runCtx.Err() != nil || ctx.Err() != nil {
				return
			}
			tasks := make([]string, 0, spec.limit)
			for i := 0; i < len(spec.albums) && len(tasks) < spec.limit; i++ {
				alb := spec.albums[i]
				if alb.ReleaseGroupMBID == "" || alb.CoverThumbPath != "" {
					continue
				}
				tasks = append(tasks, alb.ReleaseGroupMBID)
			}
			if len(tasks) == 0 {
				continue
			}
			sem := make(chan struct{}, 6)
			var bucketWG sync.WaitGroup
			bucketKey := spec.key
		tasksLoop:
			for _, albumMBID := range tasks {
				if runCtx.Err() != nil || ctx.Err() != nil {
					break
				}
				select {
				case sem <- struct{}{}:
				case <-runCtx.Done():
					break tasksLoop
				}
				bucketWG.Add(1)
				go func(targetMBID string) {
					defer bucketWG.Done()
					defer func() { <-sem }()
					url := a.mb.CoverArtURL("release-group", targetMBID, 250)
					localPath, accent, err := a.artwork.Ensure(runCtx, url)
					if err != nil || localPath == "" || runCtx.Err() != nil || ctx.Err() != nil {
						return
					}
					state.mu.Lock()
					if state.firstCoverPath == "" {
						state.firstCoverPath = localPath
						state.firstCoverAccent = accent
					}
					state.mu.Unlock()
					emitPatch(ArtistPatch{
						Section:          "album_cover",
						Bucket:           bucketKey,
						ReleaseGroupMBID: targetMBID,
						CoverThumbPath:   localPath,
						AccentHex:        accent,
					})
				}(albumMBID)
			}
			bucketWG.Wait()
		}
	}()

	wg.Wait()

	if ctx.Err() != nil {
		return
	}

	// Album cover fallback for ambient accent/avatar when no artist portrait exists.
	state.mu.Lock()
	fbPatch := ArtistPatch{Section: "enrichment"}
	if !state.avatarSet && state.firstCoverPath != "" {
		fbPatch.AvatarLocalPath = state.firstCoverPath
		state.avatarSet = true
	}
	if !state.accentSet && state.firstCoverAccent != "" {
		fbPatch.AccentHex = state.firstCoverAccent
		state.accentSet = true
	}
	state.mu.Unlock()
	if fbPatch.AvatarLocalPath != "" || fbPatch.AccentHex != "" {
		emitPatch(fbPatch)
	}

	emitPatch(ArtistPatch{Section: "done", Enriching: boolPointer(false)})
}

type albumCoverFetchResult struct {
	ok     bool
	path   string
	accent string
}

// GetAlbumProgressive fetches full album metadata and a full tracklist without
// waiting for Cover Art Archive downloads or availability annotation (UI M96).
// A 500px cover download starts immediately in parallel with MusicBrainz; an
// early header patch is emitted while the release tracklist is still cold, and
// cover/availability/done patches stream via emit after this function returns.
// The returned channel closes when all background work has finished.
func (a *MetadataAggregator) GetAlbumProgressive(ctx context.Context, mbid, viewToken string, emit func(AlbumPatch)) (*AlbumMeta, <-chan struct{}, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		emit = func(AlbumPatch) {}
	}
	id := strings.TrimSpace(mbid)
	if id == "" {
		return nil, closedDoneChannel(), errors.New("album mbid must not be empty")
	}

	if strings.HasPrefix(id, "local:") {
		if localAlbum, err := a.getLocalFallback().GetLocalAlbum(ctx, id); err == nil && localAlbum != nil {
			return localAlbum, closedDoneChannel(), nil
		}
		return nil, closedDoneChannel(), fmt.Errorf("local album not found: %s", id)
	}

	settings := a.Settings()
	if !settings.MusicBrainzEnabled || a.isOffline() {
		if localAlbum, err := a.getLocalFallback().GetLocalAlbum(ctx, id); err == nil && localAlbum != nil {
			return localAlbum, closedDoneChannel(), nil
		}
		if a.isOffline() {
			return nil, closedDoneChannel(), errors.New("offline mode active and album is not available locally")
		}
		return nil, closedDoneChannel(), errors.New("MusicBrainz metadata provider is disabled")
	}

	bgCtx, bgCancel := context.WithCancel(ctx)
	var workWG sync.WaitGroup
	prefetchDone := make(chan albumCoverFetchResult, 1)
	prefetchLaunched := false
	prefetchConsumed := false
	var prefetchRes albumCoverFetchResult

	if settings.CoverArtArchiveEnabled && a.artwork != nil && a.mb != nil {
		prefetchURL := a.mb.CoverArtURL("release-group", id, 500)
		if _, _, cached := a.artwork.LookupCached(prefetchURL); !cached && prefetchURL != "" {
			prefetchLaunched = true
			workWG.Add(1)
			go func() {
				defer workWG.Done()
				res := albumCoverFetchResult{}
				if path, accent, err := a.artwork.Ensure(bgCtx, prefetchURL); err == nil && path != "" && bgCtx.Err() == nil {
					res.ok = true
					res.path = path
					res.accent = accent
				}
				prefetchDone <- res
			}()
		}
	}

	album, err := a.mb.GetAlbumWithProgress(ctx, id, func(base *AlbumMeta) {
		if base == nil {
			return
		}
		rgID := base.ReleaseGroupMBID
		if rgID == "" {
			rgID = id
		}
		emit(AlbumPatch{
			MBID:             id,
			ReleaseGroupMBID: rgID,
			ViewToken:        viewToken,
			Section:          "header",
			Title:            base.Title,
			ArtistMBID:       base.ArtistMBID,
			ArtistName:       base.ArtistName,
			ReleaseType:      base.ReleaseType,
			ReleaseDate:      base.ReleaseDate,
		})
	})
	if err != nil {
		bgCancel()
		if prefetchLaunched && !prefetchConsumed {
			<-prefetchDone
		}
		if localAlbum, fbErr := a.getLocalFallback().GetLocalAlbum(ctx, id); fbErr == nil && localAlbum != nil {
			return localAlbum, closedDoneChannel(), nil
		}
		return nil, closedDoneChannel(), err
	}

	rgID := album.ReleaseGroupMBID
	if rgID == "" {
		rgID = id
	}
	coverID := rgID
	caaActive := settings.CoverArtArchiveEnabled && a.artwork != nil && a.mb != nil
	coverFullReady := false
	if caaActive {
		if prefetchLaunched && !prefetchConsumed {
			select {
			case res := <-prefetchDone:
				prefetchRes = res
				prefetchConsumed = true
			default:
			}
		}
		if prefetchConsumed && prefetchRes.ok {
			album.CoverFullPath = prefetchRes.path
			album.CoverThumbPath = prefetchRes.path
			album.AccentHex = prefetchRes.accent
			coverFullReady = true
		}
		if !coverFullReady {
			fullURLs := []string{a.mb.CoverArtURL("release-group", coverID, 500)}
			if album.PreferredReleaseMBID != "" && album.PreferredReleaseMBID != coverID {
				fullURLs = append(fullURLs, a.mb.CoverArtURL("release", album.PreferredReleaseMBID, 500))
			}
			for _, url := range fullURLs {
				if path, accent, ok := a.artwork.LookupCached(url); ok {
					album.CoverFullPath = path
					album.CoverThumbPath = path
					album.AccentHex = accent
					coverFullReady = true
					break
				}
			}
		}
		if !coverFullReady {
			thumbURLs := []string{a.mb.CoverArtURL("release-group", coverID, 250)}
			if album.PreferredReleaseMBID != "" && album.PreferredReleaseMBID != coverID {
				thumbURLs = append(thumbURLs, a.mb.CoverArtURL("release", album.PreferredReleaseMBID, 250))
			}
			for _, url := range thumbURLs {
				if path, accent, ok := a.artwork.LookupCached(url); ok {
					album.CoverThumbPath = path
					if album.AccentHex == "" || album.AccentHex == DefaultAccentHex {
						album.AccentHex = accent
					}
					break
				}
			}
		}
		if album.CoverThumbPath != "" {
			for i := range album.Tracks {
				album.Tracks[i].CoverPath = album.CoverThumbPath
			}
		}
	}

	needAvail := len(album.Tracks) > 0 && a.hasAvailabilityAnnotator()
	needCover := false
	if caaActive && !coverFullReady {
		if prefetchConsumed {
			needCover = album.PreferredReleaseMBID != "" && album.PreferredReleaseMBID != coverID
		} else {
			needCover = true
		}
	}
	enriching := needCover || needAvail

	done := make(chan struct{})
	if !enriching {
		bgCancel()
		close(done)
		return album, done, nil
	}

	preferredReleaseMBID := album.PreferredReleaseMBID
	tracksCopy := append([]TrackMeta(nil), album.Tracks...)

	if needCover {
		workWG.Add(1)
		go func() {
			defer workWG.Done()
			if bgCtx.Err() != nil {
				return
			}
			res := prefetchRes
			if prefetchLaunched && !prefetchConsumed {
				select {
				case res = <-prefetchDone:
				case <-bgCtx.Done():
					return
				}
			}
			if res.ok && bgCtx.Err() == nil {
				emit(AlbumPatch{
					MBID:             id,
					ReleaseGroupMBID: rgID,
					ViewToken:        viewToken,
					Section:          "cover",
					CoverFullPath:    res.path,
					CoverThumbPath:   res.path,
					AccentHex:        res.accent,
				})
				return
			}
			if !prefetchLaunched && bgCtx.Err() == nil {
				url := a.mb.CoverArtURL("release-group", coverID, 500)
				if path, accent, err := a.artwork.Ensure(bgCtx, url); err == nil && path != "" && bgCtx.Err() == nil {
					emit(AlbumPatch{
						MBID:             id,
						ReleaseGroupMBID: rgID,
						ViewToken:        viewToken,
						Section:          "cover",
						CoverFullPath:    path,
						CoverThumbPath:   path,
						AccentHex:        accent,
					})
				}
				return
			}
			if preferredReleaseMBID != "" && preferredReleaseMBID != coverID && bgCtx.Err() == nil {
				url := a.mb.CoverArtURL("release", preferredReleaseMBID, 500)
				if path, accent, err := a.artwork.Ensure(bgCtx, url); err == nil && path != "" && bgCtx.Err() == nil {
					emit(AlbumPatch{
						MBID:             id,
						ReleaseGroupMBID: rgID,
						ViewToken:        viewToken,
						Section:          "cover",
						CoverFullPath:    path,
						CoverThumbPath:   path,
						AccentHex:        accent,
					})
				}
			}
		}()
	}

	if needAvail {
		workWG.Add(1)
		go func() {
			defer workWG.Done()
			if bgCtx.Err() != nil {
				return
			}
			a.annotateAvailability(bgCtx, tracksCopy)
			if bgCtx.Err() != nil || ctx.Err() != nil {
				return
			}
			patches := availabilityPatches(tracksCopy)
			if len(patches) > 0 {
				emit(AlbumPatch{
					MBID:             id,
					ReleaseGroupMBID: rgID,
					ViewToken:        viewToken,
					Section:          "availability",
					Tracks:           patches,
				})
			}
		}()
	}

	ceiling := progressiveAlbumCeiling
	go func() {
		waitCh := make(chan struct{})
		go func() {
			workWG.Wait()
			close(waitCh)
		}()
		select {
		case <-waitCh:
		case <-time.After(ceiling):
			bgCancel()
			<-waitCh
		}
		if ctx.Err() == nil {
			emit(AlbumPatch{
				MBID:             id,
				ReleaseGroupMBID: rgID,
				ViewToken:        viewToken,
				Section:          "done",
				Enriching:        boolPointer(false),
			})
		}
		close(done)
	}()

	return album, done, nil
}
