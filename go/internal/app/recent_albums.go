package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	defaultRecentAlbumsRequestLimit = 12
	maxRecentAlbumsRequestLimit     = 50
)

// RecentAlbumsRequest is the optional payload for library.history.recentAlbums.
type RecentAlbumsRequest struct {
	Limit int `json:"limit,omitempty"`
}

// RecentAlbumsResponse is the payload returned by library.history.recentAlbums.
type RecentAlbumsResponse struct {
	Albums []library.RecentAlbumEntry `json:"albums"`
}

func (r *Router) handleLibraryHistoryRecentAlbums(
	ctx context.Context,
	libStore *library.LibraryStore,
	db *library.DB,
	paths config.Paths,
	agg *metadata.MetadataAggregator,
	reqJSON []byte,
) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}

	var req RecentAlbumsRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.history.recentAlbums request: %w", err))
		}
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultRecentAlbumsRequestLimit
	} else if limit > maxRecentAlbumsRequestLimit {
		limit = maxRecentAlbumsRequestLimit
	}

	albums, err := libStore.ListRecentAlbums(ctx, limit)
	if err != nil {
		return EncodeError(fmt.Errorf("library.history.recentAlbums: %w", err))
	}
	if albums == nil {
		albums = make([]library.RecentAlbumEntry, 0)
	}
	if len(albums) > 0 {
		enrichRecentAlbumsLocal(ctx, libStore, db, paths, agg, albums)
	}
	return EncodeOK(RecentAlbumsResponse{Albums: albums})
}

type savedAlbumIndex struct {
	byKey  map[string]library.SavedAlbum
	byName map[string]library.SavedAlbum
}

func buildSavedAlbumIndex(ctx context.Context, libStore *library.LibraryStore) savedAlbumIndex {
	idx := savedAlbumIndex{
		byKey:  make(map[string]library.SavedAlbum),
		byName: make(map[string]library.SavedAlbum),
	}
	if libStore == nil {
		return idx
	}
	saved, err := libStore.ListSavedAlbums(ctx)
	if err != nil {
		return idx
	}
	for _, sa := range saved {
		if k := strings.TrimSpace(sa.AlbumKey); k != "" {
			if _, ok := idx.byKey[k]; !ok {
				idx.byKey[k] = sa
			}
		}
		if rg := strings.TrimSpace(sa.ReleaseGroupMBID); rg != "" {
			if _, ok := idx.byKey[rg]; !ok {
				idx.byKey[rg] = sa
			}
		}
		if nameKey := recentAlbumNameKey(sa.ArtistName, sa.Title); nameKey != "" {
			if _, ok := idx.byName[nameKey]; !ok {
				idx.byName[nameKey] = sa
			}
		}
	}
	return idx
}

func (idx savedAlbumIndex) lookup(entry library.RecentAlbumEntry) (library.SavedAlbum, bool) {
	for _, k := range []string{entry.AlbumKey, entry.ReleaseGroupMBID, entry.AlbumMBID} {
		trimmed := strings.TrimSpace(k)
		if trimmed == "" {
			continue
		}
		if sa, ok := idx.byKey[trimmed]; ok {
			return sa, true
		}
	}
	if nameKey := recentAlbumNameKey(entry.ArtistName, entry.Title); nameKey != "" {
		if sa, ok := idx.byName[nameKey]; ok {
			return sa, true
		}
	}
	return library.SavedAlbum{}, false
}

func enrichRecentAlbumsLocal(
	ctx context.Context,
	libStore *library.LibraryStore,
	db *library.DB,
	paths config.Paths,
	agg *metadata.MetadataAggregator,
	albums []library.RecentAlbumEntry,
) {
	savedIdx := buildSavedAlbumIndex(ctx, libStore)

	var metaCache *library.MetadataCache
	if db != nil {
		metaCache = library.NewMetadataCache(db)
	}

	var mb *metadata.MusicBrainzClient
	if agg != nil {
		mb = agg.MusicBrainzClient()
	}
	if mb == nil {
		mb = metadata.NewMusicBrainzClient("", "", nil, nil)
	}

	for i := range albums {
		e := &albums[i]

		if sa, ok := savedIdx.lookup(*e); ok {
			if e.CoverPath == "" && strings.TrimSpace(sa.CoverThumbPath) != "" {
				e.CoverPath = strings.TrimSpace(sa.CoverThumbPath)
			}
			if (e.AccentHex == "" || strings.EqualFold(e.AccentHex, metadata.DefaultAccentHex)) && strings.TrimSpace(sa.AccentHex) != "" {
				e.AccentHex = strings.TrimSpace(sa.AccentHex)
			}
			if e.ReleaseDate == "" && strings.TrimSpace(sa.ReleaseDate) != "" {
				e.ReleaseDate = strings.TrimSpace(sa.ReleaseDate)
			}
			if e.ReleaseType == "" && strings.TrimSpace(sa.ReleaseType) != "" {
				e.ReleaseType = strings.TrimSpace(sa.ReleaseType)
			}
			if e.ArtistMBID == "" && strings.TrimSpace(sa.ArtistMBID) != "" {
				e.ArtistMBID = strings.TrimSpace(sa.ArtistMBID)
			}
			if e.ArtistName == "" && strings.TrimSpace(sa.ArtistName) != "" {
				e.ArtistName = strings.TrimSpace(sa.ArtistName)
			}
		}

		mbid := firstNonEmpty(e.ReleaseGroupMBID, e.AlbumMBID)
		isRemoteMBID := mbid != "" && !strings.HasPrefix(mbid, "local:") && !strings.HasPrefix(mbid, "album:")

		var preferredReleaseID string
		if isRemoteMBID && metaCache != nil {
			preferredReleaseID = enrichFromMBCache(ctx, metaCache, mbid, e)
		}

		if e.CoverPath == "" && isRemoteMBID && strings.TrimSpace(paths.ArtworkDir) != "" {
			e.CoverPath = findCachedAlbumCover(paths.ArtworkDir, mb, mbid, preferredReleaseID)
		}

		if e.CoverPath != "" && (e.AccentHex == "" || strings.EqualFold(e.AccentHex, metadata.DefaultAccentHex)) {
			if extracted := extractAccentFromDisk(e.CoverPath); extracted != "" {
				e.AccentHex = extracted
			}
		}

		if strings.TrimSpace(e.AccentHex) == "" {
			e.AccentHex = metadata.DefaultAccentHex
		}
		e.EntityType = "album"
	}
}

type mbCacheArtistCredit struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
	Artist     *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}

type mbCacheReleaseSummary struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Date   string `json:"date"`
}

type mbCacheReleaseGroup struct {
	ID               string                  `json:"id"`
	Title            string                  `json:"title"`
	PrimaryType      string                  `json:"primary-type"`
	SecondaryTypes   []string                `json:"secondary-types"`
	FirstReleaseDate string                  `json:"first-release-date"`
	ArtistCredit     []mbCacheArtistCredit   `json:"artist-credit"`
	Releases         []mbCacheReleaseSummary `json:"releases"`
}

type mbCacheRelease struct {
	ID           string                `json:"id"`
	Title        string                `json:"title"`
	Date         string                `json:"date"`
	ArtistCredit []mbCacheArtistCredit `json:"artist-credit"`
	ReleaseGroup *mbCacheReleaseGroup  `json:"release-group"`
}

func enrichFromMBCache(ctx context.Context, metaCache *library.MetadataCache, mbid string, entry *library.RecentAlbumEntry) string {
	var preferredReleaseID string

	if cached, found, err := metaCache.Get(ctx, "mb:release-group:"+mbid); err == nil && found && strings.TrimSpace(cached.PayloadJSON) != "" {
		var rg mbCacheReleaseGroup
		if json.Unmarshal([]byte(cached.PayloadJSON), &rg) == nil {
			if entry.ReleaseDate == "" {
				entry.ReleaseDate = strings.TrimSpace(rg.FirstReleaseDate)
			}
			if entry.ReleaseType == "" && (strings.TrimSpace(rg.PrimaryType) != "" || len(rg.SecondaryTypes) > 0) {
				entry.ReleaseType = categorizeCacheReleaseType(rg.PrimaryType, rg.SecondaryTypes)
			}
			aMBID, aName := parseCacheArtistCredit(rg.ArtistCredit)
			if entry.ArtistMBID == "" && aMBID != "" {
				entry.ArtistMBID = aMBID
			}
			if entry.ArtistName == "" && aName != "" {
				entry.ArtistName = aName
			}
			if (entry.Title == "" || entry.Title == mbid) && strings.TrimSpace(rg.Title) != "" {
				entry.Title = strings.TrimSpace(rg.Title)
			}
			preferredReleaseID = pickPreferredCacheRelease(rg.Releases)
		}
	}

	releaseIDs := make([]string, 0, 2)
	releaseIDs = append(releaseIDs, mbid)
	if preferredReleaseID != "" && preferredReleaseID != mbid {
		releaseIDs = append(releaseIDs, preferredReleaseID)
	}

	for _, relID := range releaseIDs {
		cached, found, err := metaCache.Get(ctx, "mb:release:"+relID)
		if err != nil || !found || strings.TrimSpace(cached.PayloadJSON) == "" {
			continue
		}
		var rel mbCacheRelease
		if json.Unmarshal([]byte(cached.PayloadJSON), &rel) != nil {
			continue
		}
		if entry.ReleaseDate == "" {
			var rgDate string
			if rel.ReleaseGroup != nil {
				rgDate = rel.ReleaseGroup.FirstReleaseDate
			}
			entry.ReleaseDate = firstNonEmpty(rel.Date, rgDate)
		}
		if entry.ReleaseType == "" && rel.ReleaseGroup != nil &&
			(strings.TrimSpace(rel.ReleaseGroup.PrimaryType) != "" || len(rel.ReleaseGroup.SecondaryTypes) > 0) {
			entry.ReleaseType = categorizeCacheReleaseType(rel.ReleaseGroup.PrimaryType, rel.ReleaseGroup.SecondaryTypes)
		}
		aMBID, aName := parseCacheArtistCredit(rel.ArtistCredit)
		if entry.ArtistMBID == "" && aMBID != "" {
			entry.ArtistMBID = aMBID
		}
		if entry.ArtistName == "" && aName != "" {
			entry.ArtistName = aName
		}
		if (entry.Title == "" || entry.Title == mbid) && strings.TrimSpace(rel.Title) != "" {
			entry.Title = strings.TrimSpace(rel.Title)
		}
	}

	return preferredReleaseID
}

func findCachedAlbumCover(artworkDir string, mb *metadata.MusicBrainzClient, mbid, preferredReleaseID string) string {
	candidates := []string{
		mb.CoverArtURL("release-group", mbid, 500),
		mb.CoverArtURL("release-group", mbid, 250),
	}
	if preferredReleaseID != "" {
		candidates = append(candidates,
			mb.CoverArtURL("release", preferredReleaseID, 500),
			mb.CoverArtURL("release", preferredReleaseID, 250),
		)
	}
	if preferredReleaseID != mbid {
		candidates = append(candidates,
			mb.CoverArtURL("release", mbid, 500),
			mb.CoverArtURL("release", mbid, 250),
		)
	}
	for _, rawURL := range candidates {
		if p := cachedArtworkPath(artworkDir, rawURL); p != "" {
			return p
		}
	}
	return ""
}

func cachedArtworkPath(artworkDir, rawURL string) string {
	trimmedDir := strings.TrimSpace(artworkDir)
	trimmedURL := strings.TrimSpace(rawURL)
	if trimmedDir == "" || trimmedURL == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(trimmedURL))
	key := hex.EncodeToString(sum[:16])
	for _, ext := range []string{".jpg", ".png"} {
		candidate := filepath.Join(trimmedDir, key+ext)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return candidate
		}
	}
	return ""
}

func extractAccentFromDisk(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	info, err := os.Stat(trimmed)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return ""
	}
	f, err := os.Open(trimmed)
	if err != nil {
		return ""
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return ""
	}
	return metadata.ExtractAccentHex(img)
}

func recentAlbumNameKey(artistName, title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return ""
	}
	return "album:" + strings.ToLower(strings.TrimSpace(artistName)) + "|" + t
}

func categorizeCacheReleaseType(primary string, secondary []string) string {
	for _, s := range secondary {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "live":
			return metadata.ReleaseTypeLive
		case "compilation":
			return metadata.ReleaseTypeCompilation
		}
	}
	switch strings.ToLower(strings.TrimSpace(primary)) {
	case "single":
		return metadata.ReleaseTypeSingle
	case "ep":
		return metadata.ReleaseTypeEP
	default:
		return metadata.ReleaseTypeAlbum
	}
}

func pickPreferredCacheRelease(releases []mbCacheReleaseSummary) string {
	if len(releases) == 0 {
		return ""
	}
	sorted := make([]mbCacheReleaseSummary, len(releases))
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
	return strings.TrimSpace(sorted[0].ID)
}

func parseCacheArtistCredit(credits []mbCacheArtistCredit) (string, string) {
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
	return strings.TrimSpace(mbid), strings.TrimSpace(b.String())
}
