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
	reLiveOrCompFolder = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:live(?:\s+at|\s+in|\s+from)?|ao\s+vivo|en\s+vivo|in\s+concert|unplugged|bootleg|greatest\s+hits|best\s+of|anthology|essentials|b[- ]?sides|rarities|demo(?:s)?|compilation|various\s+artists)(?:$|[^a-z0-9])`)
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
	return MatchAlbumTracksWithTorrentName(rawFiles, albumArtist, albumTitle, releaseTitle, "", tracks, qualityProfile)
}

// MatchAlbumTracksWithTorrentName is the additive UI M91 variant that also
// supplies the torrent's metainfo name for album-context confidence on
// single-album and root-level releases.
func MatchAlbumTracksWithTorrentName(
	rawFiles []*pbv1.ExternalTorrentFile,
	albumArtist string,
	albumTitle string,
	releaseTitle string,
	torrentName string,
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
	releaseDetectTitle := firstNonEmpty(strings.TrimSpace(torrentName), strings.TrimSpace(releaseTitle))
	out.IsDiscography = DetectDiscography(releaseDetectTitle, clusters, len(audioFiles), len(tracks))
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

	// Compute cluster-local torrent file positions once (bi-directional
	// multi-disc <-> flat numbering and vinyl side ordering).
	filePositions := make(map[int32]torrentFilePosition, len(audioFiles))
	for i := range clusters {
		for idx, pos := range computeClusterFilePositions(&clusters[i], albumArtist, albumTitle) {
			filePositions[idx] = pos
		}
	}

	wantLiveOrComp := reLiveOrCompFolder.MatchString(albumTitle)
	var winnerDir string
	var winnerFolderScore float64
	var albumConfidence float64
	var winnerCluster *DiscographyCluster

	if len(clusters) >= 2 && strings.TrimSpace(albumTitle) != "" {
		winnerCluster, winnerFolderScore = selectWinningDiscographyCluster(clusters, albumArtist, albumTitle, normTracks, wantLiveOrComp)
		albumConfidence = winnerFolderScore
		if winnerCluster != nil {
			winnerDir = winnerCluster.DirPath
			out.MatchedFolder = winnerDir
		}
	} else if len(clusters) == 1 {
		winnerCluster = &clusters[0]
		winnerDir = clusters[0].DirPath
		out.MatchedFolder = winnerDir
		albumConfidence = max(
			albumFolderScore(albumTitle, clusters[0].FolderName, albumArtist),
			albumFolderScore(albumTitle, torrentName, albumArtist),
			albumFolderScore(albumTitle, releaseTitle, albumArtist),
		)
		winnerFolderScore = max(winnerFolderScore, albumConfidence)
	}

	albumContexts := make([]string, 0, 2)
	for _, name := range []string{torrentName, releaseTitle} {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			albumContexts = append(albumContexts, trimmed)
		}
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
			pos := filePositions[f.FileIndex]
			res := scoreTorrentAudioFileContext(f.Path, f.FileIndex, f.SizeBytes, codec, tr, profile, trackScoreContext{
				AlbumContextNames: albumContexts,
				MBSeqPos:          seqPos[ti],
				HasFilePos:        pos.found,
				FileDisc:          pos.disc,
				FileTrack:         pos.track,
				FileSeqPos:        pos.seq,
				IsVinyl:           pos.vinyl,
				VinylSeqPos:       pos.vinylSeq,
			})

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

	// Pass 2: Safe in-cluster ordinal track-number recovery when the winning album
	// context is clearly established and unused files remain inside that exact folder.
	// Guards: wrong-album, compilation/greatest-hits and live decoys must never be
	// positionally recovered unless they describe the target release.
	if winnerCluster != nil {
		compilationGuard := albumContextLooksCompilation(wantLiveOrComp, winnerCluster.FolderName, torrentName, releaseTitle)
		allowPass2 := !compilationGuard &&
			(albumConfidence >= 30 || len(out.Matches) >= max(2, len(normTracks)/3)) &&
			len(winnerCluster.Files) <= len(normTracks)*2+6
		if allowPass2 {
			assignOrdinalRecovery(winnerCluster, normTracks, seqPos, filePositions, out.Matches, usedFiles, profile, albumArtist, albumTitle, true)
		}

		// Safe exact-cardinality positional recovery for confirmed albums with
		// complete monotonic 1..N (or vinyl side) numbering (e.g. transliterated
		// titles / "Track 01" rips). Same compilation/wrong-album guards apply.
		exactCardinality := !compilationGuard &&
			len(winnerCluster.Files) == len(normTracks) &&
			clusterPositionsComplete(winnerCluster, filePositions, len(normTracks)) &&
			(albumConfidence >= 35 || len(out.Matches) >= max(2, len(normTracks)/4))
		if exactCardinality {
			assignOrdinalRecovery(winnerCluster, normTracks, seqPos, filePositions, out.Matches, usedFiles, profile, albumArtist, albumTitle, false)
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

type torrentFilePosition struct {
	found    bool
	disc     int
	track    int
	seq      int
	vinyl    bool
	vinylSeq int
}

func computeClusterFilePositions(cl *DiscographyCluster, albumArtist, albumTitle string) map[int32]torrentFilePosition {
	out := make(map[int32]torrentFilePosition, len(cl.Files))
	if cl == nil || len(cl.Files) == 0 {
		return out
	}
	type rawPos struct {
		file       TorrentFile
		disc       int
		track      int
		vinyl      bool
		side       int
		vinylTrack int
	}
	raws := make([]rawPos, 0, len(cl.Files))
	for _, f := range cl.Files {
		clean := strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")
		base := path.Base(clean)
		stem := strings.TrimSuffix(base, path.Ext(base))
		dirs := extractDirSegments(clean)
		side, vtrack, _, isVinyl := parseVinylPrefix(stem)
		disc, track, _ := parseStemTrackInfo(stem, albumArtist, albumTitle, dirs)
		if disc == 0 {
			for _, seg := range dirs {
				if d := parseDiscFromFolder(seg); d > 0 {
					disc = d
					break
				}
			}
		}
		raws = append(raws, rawPos{
			file: f, disc: disc, track: track,
			vinyl: isVinyl, side: side, vinylTrack: vtrack,
		})
	}

	// Vinyl sides are locally sequential: A1..A5, B1..B5 -> 1..10.
	sideMax := map[int]int{}
	for _, r := range raws {
		if r.vinyl && r.side > 0 && r.vinylTrack > sideMax[r.side] {
			sideMax[r.side] = r.vinylTrack
		}
	}
	sideOffsets := map[int]int{}
	if len(sideMax) > 0 {
		offset := 0
		for _, side := range sortedIntKeys(sideMax) {
			sideOffsets[side] = offset
			offset += sideMax[side]
		}
	}

	// Standard per-disc offsets for multi-disc folder/numbered torrents.
	discMax := map[int]int{}
	discMin := map[int]int{}
	for _, r := range raws {
		if r.vinyl {
			continue
		}
		key := r.disc
		if key <= 0 {
			key = 1
		}
		if r.track > 0 && r.track < 100 {
			if r.track > discMax[key] {
				discMax[key] = r.track
			}
			if discMin[key] == 0 || r.track < discMin[key] {
				discMin[key] = r.track
			}
		}
	}
	for _, r := range raws {
		if r.vinyl {
			continue
		}
		key := r.disc
		if key <= 0 {
			key = 1
		}
		if discMax[key] == 0 && r.track > 0 && r.track > discMax[key] {
			discMax[key] = r.track
		}
	}
	discOffsets := map[int]int{}
	if len(discMax) > 0 {
		offset := 0
		for _, d := range sortedIntKeys(discMax) {
			discOffsets[d] = offset
			offset += discMax[d]
		}
	}

	for _, r := range raws {
		if r.vinyl {
			if r.side <= 0 || r.vinylTrack <= 0 {
				out[r.file.FileIndex] = torrentFilePosition{found: true, vinyl: true}
				continue
			}
			seq := sideOffsets[r.side] + r.vinylTrack
			out[r.file.FileIndex] = torrentFilePosition{
				found: true, disc: r.side, track: r.vinylTrack, seq: seq,
				vinyl: true, vinylSeq: seq,
			}
			continue
		}
		key := r.disc
		if key <= 0 {
			key = 1
		}
		seq := 0
		if r.track > 0 {
			offsetBefore := discOffsets[key]
			minRaw := discMin[key]
			// If the raw track numbers already continue globally past the
			// previous discs (e.g. CD2/06 following a 4-track CD1), keep them.
			if offsetBefore > 0 && minRaw > offsetBefore {
				seq = r.track
			} else {
				seq = offsetBefore + r.track
			}
		}
		out[r.file.FileIndex] = torrentFilePosition{
			found: true, disc: r.disc, track: r.track, seq: seq,
		}
	}
	return out
}

func sortedIntKeys(m map[int]int) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

func albumFolderScore(albumTitle, name, artist string) float64 {
	if strings.TrimSpace(albumTitle) == "" {
		return 0
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." {
		return 0
	}
	cleaned := cleanAlbumFolderName(trimmed, artist)
	return max(stringMatchScore(albumTitle, trimmed, 45), stringMatchScore(albumTitle, cleaned, 45))
}

func albumContextLooksCompilation(wantLiveOrComp bool, names ...string) bool {
	if wantLiveOrComp {
		return false
	}
	for _, name := range names {
		if strings.TrimSpace(name) != "" && reLiveOrCompFolder.MatchString(name) {
			return true
		}
	}
	return false
}

func clusterPositionsComplete(cl *DiscographyCluster, positions map[int32]torrentFilePosition, n int) bool {
	if cl == nil || n <= 0 || len(cl.Files) != n {
		return false
	}
	seen := make([]bool, n+1)
	vinylCount := 0
	for _, f := range cl.Files {
		pos := positions[f.FileIndex]
		if !pos.found || pos.seq <= 0 || pos.seq > n || seen[pos.seq] {
			return false
		}
		seen[pos.seq] = true
		if pos.vinyl {
			vinylCount++
		}
	}
	if vinylCount != 0 && vinylCount != n {
		return false
	}
	for i := 1; i <= n; i++ {
		if !seen[i] {
			return false
		}
	}
	return true
}

func assignOrdinalRecovery(
	winnerCluster *DiscographyCluster,
	normTracks []metadata.TrackMeta,
	seqPos []int,
	filePositions map[int32]torrentFilePosition,
	matches map[int]TrackMatchResult,
	usedFiles map[int32]bool,
	profile string,
	albumArtist, albumTitle string,
	requireOrdinalTrigger bool,
) {
	if winnerCluster == nil {
		return
	}
	type numberedFile struct {
		file  TorrentFile
		pos   torrentFilePosition
		codec string
	}
	unused := make([]numberedFile, 0, len(winnerCluster.Files))
	for _, f := range winnerCluster.Files {
		if usedFiles[f.FileIndex] {
			continue
		}
		codec, _ := IsAlbumAudioPath(f.Path)
		unused = append(unused, numberedFile{file: f, pos: filePositions[f.FileIndex], codec: codec})
	}
	if len(unused) == 0 {
		return
	}
	for ti, tr := range normTracks {
		if _, done := matches[ti]; done || tr.TrackNumber <= 0 {
			continue
		}
		wantSeq := seqPos[ti]
		var pick *numberedFile
		pickScore := 0.0
		for idx := range unused {
			nf := &unused[idx]
			if usedFiles[nf.file.FileIndex] || !nf.pos.found {
				continue
			}
			trackHit := false
			switch {
			case nf.pos.vinyl:
				trackHit = wantSeq > 0 && nf.pos.vinylSeq == wantSeq
			case wantSeq > 0 && nf.pos.seq > 0 && nf.pos.seq == wantSeq:
				trackHit = true
			case tr.DiscNumber > 0 && tr.TrackNumber < 100 && nf.pos.track == tr.DiscNumber*100+tr.TrackNumber:
				trackHit = true
			}
			if !trackHit {
				continue
			}
			sc := 50.0 + scoreCodecTieBreaker(profile, nf.codec) + albumFileTitleOverlap(tr, nf.file, albumArtist, albumTitle)*0.5
			if requireOrdinalTrigger {
				// Penalize ordinal-only matches that are far from an existing title hit
				// only via the score; the caller already gated the trigger.
			}
			if pick == nil || sc > pickScore {
				pick = nf
				pickScore = sc
			}
		}
		if pick == nil {
			continue
		}
		matches[ti] = TrackMatchResult{
			FileIndex: pick.file.FileIndex,
			Path:      pick.file.Path,
			SizeBytes: pick.file.SizeBytes,
			Codec:     pick.codec,
			Score:     pickScore,
		}
		usedFiles[pick.file.FileIndex] = true
	}
}

func albumFileTitleOverlap(tr metadata.TrackMeta, f TorrentFile, albumArtist, albumTitle string) float64 {
	clean := strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")
	base := path.Base(clean)
	stem := strings.TrimSuffix(base, path.Ext(base))
	dirs := extractDirSegments(clean)
	_, _, cleaned := parseStemTrackInfo(stem, albumArtist, albumTitle, dirs)
	wantStripped := stripTitleReleaseNoise(tr.Title)
	candStripped := stripTitleReleaseNoise(cleaned)
	return max(
		scoreTitleSimilarity(tr.Title, cleaned, 40),
		scoreTitleSimilarity(wantStripped, candStripped, 40),
	)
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
