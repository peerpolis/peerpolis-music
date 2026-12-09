package resolvers

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const defaultDiscographyMaxAlbumFetch = 40

// ArtistCatalogLookup provides canonical artist discography and album tracklist
// lookups without tying the resolver package to MetadataAggregator's concrete type.
type ArtistCatalogLookup interface {
	GetArtist(ctx context.Context, mbid string) (*metadata.ArtistMeta, error)
	GetAlbum(ctx context.Context, mbid string) (*metadata.AlbumMeta, error)
}

// DiscographyMapRequest describes an inspected multi-album release to map
// across an artist's canonical catalog and the local TrackSourceCache.
type DiscographyMapRequest struct {
	ArtistMBID       string
	ArtistName       string
	Primary          StreamCandidate
	QualityProfile   string
	Files            []*pbv1.ExternalTorrentFile
	CachedAlbums     []metadata.AlbumMeta
	CachedOnly       bool
	MaxAlbumsToFetch int
}

// DiscographyMappedAlbum holds the bijective file allowlist and per-track
// stream candidates resolved for one canonical album inside a discography.
type DiscographyMappedAlbum struct {
	Album           metadata.AlbumMeta
	AlbumKey        string
	Outcome         AlbumMatchOutcome
	TrackCandidates map[string]StreamCandidate
}

// DiscographyMapResult summarizes all artist albums matched against an
// inspected discography and how many entries were written to TrackSourceCache.
type DiscographyMapResult struct {
	ArtistMBID         string
	ArtistName         string
	Clusters           []DiscographyCluster
	MappedAlbums       []DiscographyMappedAlbum
	TotalMappedTracks  int
	TrackSourceEntries int
}

func filterAudioProtoFiles(raw []*pbv1.ExternalTorrentFile) []*pbv1.ExternalTorrentFile {
	if len(raw) == 0 {
		return nil
	}
	out := make([]*pbv1.ExternalTorrentFile, 0, len(raw))
	for _, rf := range raw {
		if rf == nil {
			continue
		}
		if _, ok := IsAlbumAudioPath(rf.GetPath()); ok {
			out = append(out, rf)
		}
	}
	return out
}

func toTorrentFiles(raw []*pbv1.ExternalTorrentFile) []TorrentFile {
	out := make([]TorrentFile, 0, len(raw))
	for _, rf := range raw {
		if rf == nil {
			continue
		}
		clean := strings.ReplaceAll(strings.TrimSpace(rf.GetPath()), "\\", "/")
		if _, ok := IsAlbumAudioPath(clean); !ok {
			continue
		}
		out = append(out, TorrentFile{
			FileIndex: rf.GetFileIndex(),
			Path:      clean,
			SizeBytes: rf.GetSizeBytes(),
		})
	}
	return out
}

type scoredCatalogAlbum struct {
	album       metadata.AlbumMeta
	folderScore int
	kindOrder   int // 0=studio, 1=live, 2=single/ep, 3=compilation
}

func discogSignificantTokens(norm string) map[string]bool {
	out := make(map[string]bool)
	for _, tok := range strings.Fields(norm) {
		if len(tok) <= 2 {
			continue
		}
		out[tok] = true
	}
	return out
}

func scoreCatalogAlbumAgainstClusters(alb metadata.AlbumMeta, clusters []DiscographyCluster) int {
	normTitle := normalizeComparableTitle(stripTitleReleaseNoise(alb.Title))
	if normTitle == "" {
		return 0
	}
	albYear := parseAlbumYear(alb.ReleaseDate)
	albTokens := discogSignificantTokens(normTitle)
	best := 0
	for _, cl := range clusters {
		cleanFolder := normalizeComparableTitle(stripTitleReleaseNoise(cl.FolderName))
		if cleanFolder == "" {
			continue
		}
		s := 0
		if strings.Contains(cleanFolder, normTitle) {
			s += 100
		} else if len(albTokens) > 0 {
			folderTokens := discogSignificantTokens(cleanFolder)
			matched := 0
			for tok := range albTokens {
				if folderTokens[tok] {
					matched++
				}
			}
			if matched > 0 {
				s += matched * 80 / len(albTokens)
			}
		}
		if s > 0 && albYear > 0 && cl.YearHint > 0 && albYear == cl.YearHint {
			s += 25
		}
		if s > best {
			best = s
		}
	}
	return best
}

func parseAlbumYear(firstReleaseDate string) int {
	trimmed := strings.TrimSpace(firstReleaseDate)
	if len(trimmed) < 4 {
		return 0
	}
	y, err := strconv.Atoi(trimmed[:4])
	if err != nil || y < 1900 || y > 2100 {
		return 0
	}
	return y
}

func clusterMatchesAlbumTitle(folderPath, albumTitle string) bool {
	if strings.TrimSpace(folderPath) == "" || strings.TrimSpace(albumTitle) == "" {
		return false
	}
	return scoreCatalogAlbumAgainstClusters(metadata.AlbumMeta{Title: albumTitle}, []DiscographyCluster{{
		FolderName: folderPath,
	}}) >= 60
}

func dedupeAndRankCatalogAlbums(
	artist *metadata.ArtistMeta,
	cached []metadata.AlbumMeta,
	clusters []DiscographyCluster,
) ([]metadata.AlbumMeta, []metadata.AlbumMeta) {
	seenID := make(map[string]bool)
	seenTitle := make(map[string]bool)
	var preloaded []metadata.AlbumMeta
	var toFetch []scoredCatalogAlbum

	addPreloaded := func(alb metadata.AlbumMeta) {
		mbid := strings.TrimSpace(alb.ReleaseGroupMBID)
		nt := normalizeComparableTitle(stripTitleReleaseNoise(alb.Title))
		if mbid != "" && seenID[mbid] {
			return
		}
		if mbid == "" && (nt == "" || seenTitle[nt]) {
			return
		}
		if mbid != "" {
			seenID[mbid] = true
		}
		if nt != "" {
			seenTitle[nt] = true
		}
		preloaded = append(preloaded, alb)
	}

	addFetchable := func(alb metadata.AlbumMeta, kindOrder int) {
		mbid := strings.TrimSpace(alb.ReleaseGroupMBID)
		nt := normalizeComparableTitle(stripTitleReleaseNoise(alb.Title))
		if mbid == "" || seenID[mbid] {
			return
		}
		seenID[mbid] = true
		if nt != "" {
			seenTitle[nt] = true
		}
		if len(alb.Tracks) > 0 {
			preloaded = append(preloaded, alb)
			return
		}
		toFetch = append(toFetch, scoredCatalogAlbum{
			album:       alb,
			folderScore: scoreCatalogAlbumAgainstClusters(alb, clusters),
			kindOrder:   kindOrder,
		})
	}

	for _, alb := range cached {
		if len(alb.Tracks) > 0 {
			addPreloaded(alb)
		}
	}
	if artist != nil {
		for _, alb := range artist.Albums {
			addFetchable(alb, 0)
		}
		for _, alb := range artist.LiveAlbums {
			addFetchable(alb, 1)
		}
		for _, alb := range artist.SinglesAndEPs {
			addFetchable(alb, 2)
		}
		for _, alb := range artist.Compilations {
			addFetchable(alb, 3)
		}
	}

	sort.SliceStable(toFetch, func(i, j int) bool {
		if (toFetch[i].folderScore > 0) != (toFetch[j].folderScore > 0) {
			return toFetch[i].folderScore > toFetch[j].folderScore
		}
		if toFetch[i].folderScore != toFetch[j].folderScore {
			return toFetch[i].folderScore > toFetch[j].folderScore
		}
		if toFetch[i].kindOrder != toFetch[j].kindOrder {
			return toFetch[i].kindOrder < toFetch[j].kindOrder
		}
		return toFetch[i].album.Title < toFetch[j].album.Title
	})

	fetchOrdered := make([]metadata.AlbumMeta, 0, len(toFetch))
	for _, sc := range toFetch {
		fetchOrdered = append(fetchOrdered, sc.album)
	}
	return preloaded, fetchOrdered
}

// MapDiscographyCatalog discovers and links canonical artist albums to their
// matching audio files inside an inspected multi-album discography release, and
// batch-populates TrackSourceCache entries for every matched track so playing
// or downloading sibling albums resolves directly without redundant searches.
func MapDiscographyCatalog(
	ctx context.Context,
	resolver *StreamResolver,
	catalogLookup ArtistCatalogLookup,
	req DiscographyMapRequest,
) (*DiscographyMapResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	audioProtoFiles := filterAudioProtoFiles(req.Files)
	clusters := ExtractDiscographyClusters(toTorrentFiles(audioProtoFiles))
	res := &DiscographyMapResult{
		ArtistMBID: strings.TrimSpace(req.ArtistMBID),
		ArtistName: strings.TrimSpace(req.ArtistName),
		Clusters:   clusters,
	}
	if len(audioProtoFiles) == 0 {
		return res, nil
	}

	var artistMeta *metadata.ArtistMeta
	if !req.CachedOnly && catalogLookup != nil && res.ArtistMBID != "" {
		if got, err := catalogLookup.GetArtist(ctx, res.ArtistMBID); err == nil && got != nil {
			artistMeta = got
			if res.ArtistName == "" {
				res.ArtistName = strings.TrimSpace(got.Name)
			}
		}
	}

	preloaded, toFetch := dedupeAndRankCatalogAlbums(artistMeta, req.CachedAlbums, clusters)
	candidates := make([]metadata.AlbumMeta, 0, len(preloaded)+len(toFetch))
	candidates = append(candidates, preloaded...)

	if !req.CachedOnly && catalogLookup != nil {
		limit := req.MaxAlbumsToFetch
		if limit <= 0 {
			limit = defaultDiscographyMaxAlbumFetch
		}
		fetched := 0
		for _, item := range toFetch {
			if ctx.Err() != nil || fetched >= limit {
				break
			}
			fetched++
			alb, err := catalogLookup.GetAlbum(ctx, item.ReleaseGroupMBID)
			if err != nil || alb == nil || len(alb.Tracks) == 0 {
				continue
			}
			candidates = append(candidates, *alb)
		}
	}

	ih := normalizeInfoHash(req.Primary.InfoHash)
	ihV2 := normalizeInfoHash(req.Primary.InfoHashV2Hex)
	var cacheEntries []library.TrackSourceEntry
	seenAlbumKey := make(map[string]bool, len(candidates))

	for _, alb := range candidates {
		if len(alb.Tracks) == 0 {
			continue
		}
		artistName := firstNonEmpty(alb.ArtistName, res.ArtistName)
		albumKey := library.CanonicalAlbumKey(alb.ReleaseGroupMBID, artistName, alb.Title)
		if albumKey == "" || albumKey == "album:|" || seenAlbumKey[albumKey] {
			continue
		}
		outcome := MatchAlbumTracks(audioProtoFiles, artistName, alb.Title, req.Primary.ReleaseTitle, alb.Tracks, req.QualityProfile)
		matchedCount := len(outcome.Matches)
		if matchedCount == 0 {
			continue
		}
		if matchedCount == 1 && len(alb.Tracks) > 1 && !clusterMatchesAlbumTitle(outcome.MatchedFolder, alb.Title) {
			continue
		}
		seenAlbumKey[albumKey] = true

		trackCands := make(map[string]StreamCandidate, matchedCount)
		for ti, m := range outcome.Matches {
			tr := alb.Tracks[ti]
			if strings.TrimSpace(tr.ArtistName) == "" {
				tr.ArtistName = artistName
			}
			if strings.TrimSpace(tr.AlbumTitle) == "" {
				tr.AlbumTitle = alb.Title
			}
			if strings.TrimSpace(tr.AlbumMBID) == "" {
				tr.AlbumMBID = alb.ReleaseGroupMBID
			}
			c := req.Primary
			idx := m.FileIndex
			c.FileIndex = &idx
			if m.Path != "" {
				c.FileName = baseName(m.Path)
			}
			if m.SizeBytes > 0 {
				c.SizeBytes = m.SizeBytes
			}
			if m.Codec != "" {
				c.Codec = m.Codec
			}
			if len(outcome.AllowedFileIndices) > 0 {
				c.AllowedFileIndices = append([]int32(nil), outcome.AllowedFileIndices...)
			}
			if ihV2 != "" {
				c.InfoHashV2Hex = ihV2
			}
			if ih != "" {
				c.InfoHash = ih
			}
			if c.CandidateID == "" {
				c.CandidateID = fmt.Sprintf("discog:%s:%d", firstNonEmpty(ih, ihV2, "ext"), m.FileIndex)
			} else {
				c.CandidateID = fmt.Sprintf("%s:%d", c.CandidateID, m.FileIndex)
			}
			tKey := albumTrackKey(tr)
			trackCands[tKey] = c
			if entry, ok := trackSourceEntryFromCandidate(tr, albumKey, c); ok {
				cacheEntries = append(cacheEntries, entry)
			}
		}

		res.MappedAlbums = append(res.MappedAlbums, DiscographyMappedAlbum{
			Album:           alb,
			AlbumKey:        albumKey,
			Outcome:         outcome,
			TrackCandidates: trackCands,
		})
		res.TotalMappedTracks += len(trackCands)
	}

	if resolver != nil && len(cacheEntries) > 0 {
		if cache := resolver.TrackSourceCache(); cache != nil {
			if err := cache.UpsertBatch(ctx, cacheEntries); err == nil {
				res.TrackSourceEntries = len(cacheEntries)
			}
		}
	}
	return res, nil
}
