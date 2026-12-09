package resolvers

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

var (
	reLiveOrCompFolder = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:live(?:\s+at|\s+in|\s+from)?|ao\s+vivo|en\s+vivo|in\s+concert|unplugged|bootleg|greatest\s+hits|best\s+of|anthology|essentials|b[- ]?sides|rarities|demo(?:s)?)(?:$|[^a-z0-9])`)
	reYearInFolder     = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
)

// DiscographyCluster groups audio files belonging to one album root folder inside a torrent.
type DiscographyCluster struct {
	DirPath    string
	FolderName string
	YearHint   int
	Files      []TorrentFile
	TotalBytes uint64
}

// AlbumMatchOutcome holds the bijective 1-to-1 album assignment results and
// discography telemetry for an inspected external torrent.
type AlbumMatchOutcome struct {
	Matches            map[int]TrackMatchResult
	AllowedFileIndices []int32
	MatchedFolder      string
	IsDiscography      bool
	AudioFileCount     int
	Clusters           []DiscographyCluster
}

// IsAlbumAudioPath checks whether cleanPath has a supported audio extension and returns its codec label.
func IsAlbumAudioPath(cleanPath string) (string, bool) {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(strings.ReplaceAll(cleanPath, "\\", "/"))))
	codec, ok := allowedAudioExtensions[ext]
	return codec, ok
}

// ExtractDiscographyClusters groups audio files by their logical album folder
// (collapsing nested disc/codec leaf folders like CD1, Disc 2, FLAC onto their parent).
func ExtractDiscographyClusters(files []TorrentFile) []DiscographyCluster {
	byDir := make(map[string]*DiscographyCluster)
	for _, f := range files {
		clean := strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")
		if _, ok := IsAlbumAudioPath(clean); !ok {
			continue
		}
		dir := discographyAlbumDir(clean)
		cl := byDir[dir]
		if cl == nil {
			folderName := dir
			if dir != "" && dir != "." {
				folderName = path.Base(dir)
			}
			cl = &DiscographyCluster{
				DirPath:    dir,
				FolderName: folderName,
				YearHint:   parseYearHint(folderName),
			}
			byDir[dir] = cl
		}
		nf := f
		nf.Path = clean
		cl.Files = append(cl.Files, nf)
		cl.TotalBytes += f.SizeBytes
	}

	out := make([]DiscographyCluster, 0, len(byDir))
	for _, cl := range byDir {
		out = append(out, *cl)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DirPath < out[j].DirPath })
	return out
}

func discographyAlbumDir(cleanPath string) string {
	dir := path.Dir(cleanPath)
	for dir != "." && dir != "/" && dir != "" {
		base := path.Base(dir)
		if !isIgnoredAlbumFolder(base) {
			return dir
		}
		parent := path.Dir(dir)
		if parent == dir || parent == "." || parent == "/" || parent == "" {
			return dir
		}
		dir = parent
	}
	return dir
}

func parseYearHint(raw string) int {
	m := reYearInFolder.FindStringSubmatch(raw)
	if len(m) != 2 {
		return 0
	}
	var y int
	for _, r := range m[1] {
		y = y*10 + int(r-'0')
	}
	return y
}

// DetectDiscography identifies whether an inspected file tree represents a multi-album
// discography or artist box set relative to the target album.
func DetectDiscography(releaseTitle string, clusters []DiscographyCluster, audioCount, albumTrackCount int) bool {
	multiTrackClusters := 0
	for _, cl := range clusters {
		if len(cl.Files) >= 2 {
			multiTrackClusters++
		}
	}
	if multiTrackClusters >= 2 || len(clusters) >= 3 {
		return true
	}
	lower := strings.ToLower(releaseTitle)
	for _, kw := range []string{"discography", "discografia", "complete", "anthology", "box set", "collection"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if albumTrackCount > 0 && audioCount >= albumTrackCount*2+4 && audioCount >= 24 {
		return true
	}
	return false
}

// MatchAlbumTracks performs two-phase subtree clustering + 1-to-1 bijective track assignment
// over inspected torrent files for a target album tracklist.
func MatchAlbumTracks(
	rawFiles []*pbv1.ExternalTorrentFile,
	albumArtist string,
	albumTitle string,
	releaseTitle string,
	tracks []metadata.TrackMeta,
	qualityProfile string,
) AlbumMatchOutcome {
	out := AlbumMatchOutcome{
		Matches: make(map[int]TrackMatchResult, len(tracks)),
	}
	if len(rawFiles) == 0 || len(tracks) == 0 {
		return out
	}

	audioFiles := make([]TorrentFile, 0, len(rawFiles))
	fileCluster := make(map[int32]string, len(rawFiles))
	for _, rf := range rawFiles {
		if rf == nil {
			continue
		}
		clean := strings.ReplaceAll(strings.TrimSpace(rf.GetPath()), "\\", "/")
		if _, ok := IsAlbumAudioPath(clean); !ok {
			continue
		}
		tf := TorrentFile{
			FileIndex: rf.GetFileIndex(),
			Path:      clean,
			SizeBytes: rf.GetSizeBytes(),
		}
		audioFiles = append(audioFiles, tf)
		fileCluster[tf.FileIndex] = discographyAlbumDir(clean)
	}

	out.AudioFileCount = len(audioFiles)
	if len(audioFiles) == 0 {
		return out
	}

	clusters := ExtractDiscographyClusters(audioFiles)
	out.Clusters = clusters
	out.IsDiscography = DetectDiscography(releaseTitle, clusters, len(audioFiles), len(tracks))
	profile := normalizeQuality(qualityProfile)

	// Normalize album artist/title onto tracks and compute sequential multi-disc offsets.
	normTracks := make([]metadata.TrackMeta, len(tracks))
	seqPos := make([]int, len(tracks))
	discCounts := make(map[int]int)
	for i, tr := range tracks {
		if strings.TrimSpace(tr.ArtistName) == "" {
			tr.ArtistName = albumArtist
		}
		if strings.TrimSpace(tr.AlbumTitle) == "" {
			tr.AlbumTitle = albumTitle
		}
		normTracks[i] = tr
		disc := max(tr.DiscNumber, 1)
		if tr.TrackNumber > discCounts[disc] {
			discCounts[disc] = tr.TrackNumber
		}
	}
	for i, tr := range normTracks {
		if tr.TrackNumber <= 0 {
			continue
		}
		disc := max(tr.DiscNumber, 1)
		offset := 0
		for d := 1; d < disc; d++ {
			offset += discCounts[d]
		}
		seqPos[i] = offset + tr.TrackNumber
	}

	wantLiveOrComp := reLiveOrCompFolder.MatchString(albumTitle)
	var winnerDir string
	var winnerFolderScore float64
	var winnerCluster *DiscographyCluster

	if len(clusters) >= 2 && strings.TrimSpace(albumTitle) != "" {
		winnerCluster, winnerFolderScore = selectWinningDiscographyCluster(clusters, albumArtist, albumTitle, normTracks, wantLiveOrComp)
		if winnerCluster != nil {
			winnerDir = winnerCluster.DirPath
			out.MatchedFolder = winnerDir
		}
	} else if len(clusters) == 1 {
		winnerCluster = &clusters[0]
		winnerDir = clusters[0].DirPath
		out.MatchedFolder = winnerDir
	}

	type edge struct {
		trackIdx    int
		res         TrackMatchResult
		sameCluster bool
		albumAff    float64
	}

	edges := make([]edge, 0, len(normTracks)*2)
	for ti, tr := range normTracks {
		wantTitle := normalizeComparableTitle(tr.Title)
		for _, f := range audioFiles {
			codec, _ := IsAlbumAudioPath(f.Path)
			res := scoreTorrentAudioFile(f.Path, f.FileIndex, f.SizeBytes, codec, tr, profile)

			// Multi-disc sequential numbering fallback (e.g. Track 13 == Disc 2 Track 1).
			if res.Breakdown.TrackScore == 0 && seqPos[ti] > 0 {
				stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
				_, fileTrack, _ := parseTrackPrefix(stem)
				if fileTrack == seqPos[ti] {
					res.Breakdown.TrackScore = 22
					res.Score += 22
				}
			}

			cdir := fileCluster[f.FileIndex]
			sameCluster := winnerDir == "" || cdir == winnerDir
			clusterDelta := 0.0
			if winnerDir != "" {
				if sameCluster {
					clusterDelta += 25
				} else {
					clusterDelta -= 25
				}
			}
			if out.IsDiscography && !wantLiveOrComp && reLiveOrCompFolder.MatchString(cdir) && winnerDir != cdir {
				clusterDelta -= 20
			}
			res.Score += clusterDelta

			if res.Score < MinTrackMatchScore {
				continue
			}
			if wantTitle != "" && res.Breakdown.TitleScore < MinTrackTitleScore {
				continue
			}
			edges = append(edges, edge{
				trackIdx:    ti,
				res:         res,
				sameCluster: sameCluster,
				albumAff:    res.Breakdown.AlbumScore,
			})
		}
	}

	// Pass 1: 1-to-1 greedy bipartite assignment (prevents two tracks claiming the same FileIndex).
	sort.SliceStable(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.sameCluster != b.sameCluster && winnerDir != "" {
			return a.sameCluster
		}
		if a.res.Score != b.res.Score {
			return a.res.Score > b.res.Score
		}
		if a.albumAff != b.albumAff {
			return a.albumAff > b.albumAff
		}
		return isBetterTrackMatch(a.res, b.res, profile)
	})

	usedFiles := make(map[int32]bool, len(normTracks))
	for _, e := range edges {
		if _, done := out.Matches[e.trackIdx]; done || usedFiles[e.res.FileIndex] {
			continue
		}
		out.Matches[e.trackIdx] = e.res
		usedFiles[e.res.FileIndex] = true
	}

	// Pass 2: Safe in-cluster ordinal track-number recovery when the winning album folder
	// is clearly established and unused files remain inside that exact folder.
	if winnerCluster != nil && (len(out.Matches) >= max(2, len(normTracks)/2) || winnerFolderScore >= 30) &&
		len(winnerCluster.Files) <= len(normTracks)+4 {
		type numberedFile struct {
			file    TorrentFile
			disc    int
			trackNo int
			codec   string
		}
		unusedClusterFiles := make([]numberedFile, 0, len(winnerCluster.Files))
		for _, f := range winnerCluster.Files {
			if usedFiles[f.FileIndex] {
				continue
			}
			stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
			fd, ft, _ := parseTrackPrefix(stem)
			if fd == 0 {
				for _, seg := range extractDirSegments(f.Path) {
					if d := parseDiscFromFolder(seg); d > 0 {
						fd = d
						break
					}
				}
			}
			codec, _ := IsAlbumAudioPath(f.Path)
			unusedClusterFiles = append(unusedClusterFiles, numberedFile{
				file: f, disc: fd, trackNo: ft, codec: codec,
			})
		}
		if len(unusedClusterFiles) > 0 {
			for ti, tr := range normTracks {
				if _, done := out.Matches[ti]; done || tr.TrackNumber <= 0 {
					continue
				}
				var pick *numberedFile
				var pickScore float64
				for idx := range unusedClusterFiles {
					nf := &unusedClusterFiles[idx]
					if usedFiles[nf.file.FileIndex] {
						continue
					}
					trackHit := false
					switch {
					case nf.trackNo == tr.TrackNumber && (nf.disc == 0 || tr.DiscNumber == 0 || nf.disc == tr.DiscNumber):
						trackHit = true
					case seqPos[ti] > 0 && nf.trackNo == seqPos[ti]:
						trackHit = true
					case tr.DiscNumber > 0 && tr.TrackNumber < 100 && nf.trackNo == tr.DiscNumber*100+tr.TrackNumber:
						trackHit = true
					}
					if !trackHit {
						continue
					}
					sc := scoreCodecTieBreaker(profile, nf.codec) + 50
					if pick == nil || sc > pickScore {
						pick = nf
						pickScore = sc
					}
				}
				if pick != nil {
					out.Matches[ti] = TrackMatchResult{
						FileIndex: pick.file.FileIndex,
						Path:      pick.file.Path,
						SizeBytes: pick.file.SizeBytes,
						Codec:     pick.codec,
						Score:     pickScore,
					}
					usedFiles[pick.file.FileIndex] = true
				}
			}
		}
	}

	out.AllowedFileIndices = make([]int32, 0, len(out.Matches))
	for _, m := range out.Matches {
		out.AllowedFileIndices = append(out.AllowedFileIndices, m.FileIndex)
	}
	sort.Slice(out.AllowedFileIndices, func(i, j int) bool {
		return out.AllowedFileIndices[i] < out.AllowedFileIndices[j]
	})
	return out
}

func selectWinningDiscographyCluster(
	clusters []DiscographyCluster,
	albumArtist string,
	albumTitle string,
	tracks []metadata.TrackMeta,
	wantLiveOrComp bool,
) (*DiscographyCluster, float64) {
	var best *DiscographyCluster
	var bestTotal float64
	var bestFolderScore float64

	for i := range clusters {
		cl := &clusters[i]
		if len(cl.Files) == 0 {
			continue
		}
		cleanedFolder := cleanAlbumFolderName(cl.FolderName, albumArtist)
		fScore := max(
			stringMatchScore(albumTitle, cleanedFolder, 45),
			stringMatchScore(albumTitle, cl.FolderName, 45),
		)

		// Probe how many distinct track titles find a strong hit inside this cluster.
		titleHits := 0
		titleSum := 0.0
		for _, tr := range tracks {
			wantStripped := stripTitleReleaseNoise(tr.Title)
			bestT := 0.0
			for _, f := range cl.Files {
				stem := strings.TrimSuffix(path.Base(f.Path), path.Ext(f.Path))
				_, _, cleaned := parseTrackPrefix(stem)
				cleaned = stripLeadingArtistPrefix(cleaned, albumArtist)
				s := max(
					scoreTitleSimilarity(tr.Title, cleaned, 40),
					scoreTitleSimilarity(wantStripped, stripTitleReleaseNoise(cleaned), 40),
				)
				if s > bestT {
					bestT = s
				}
			}
			if bestT >= 22 {
				titleHits++
				titleSum += bestT
			}
		}
		hitRatio := float64(titleHits) / float64(max(len(tracks), 1))
		cardScore := 0.0
		if len(cl.Files) >= len(tracks)/2 && len(cl.Files) <= len(tracks)+5 {
			cardScore = 10
		}
		penalty := 0.0
		if !wantLiveOrComp && reLiveOrCompFolder.MatchString(cl.FolderName) {
			penalty = -18
		}
		total := fScore + hitRatio*45 + cardScore + penalty
		if best == nil || total > bestTotal || (total == bestTotal && titleSum > 0) {
			best = cl
			bestTotal = total
			bestFolderScore = fScore
		}
	}
	if best == nil || bestTotal < 28 {
		return nil, 0
	}
	return best, bestFolderScore
}
