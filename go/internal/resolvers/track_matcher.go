package resolvers

import (
	"errors"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	// MinTrackMatchScore is the minimum total confidence score (out of 100) required
	// for TrackMatcher to accept a file inside a multi-file album/discography torrent.
	MinTrackMatchScore = 40.0
	// MinTrackTitleScore prevents unrelated files with coincidentally matching track
	// numbers from false-matching when a track title is provided.
	MinTrackTitleScore = 18.0
)

// ErrNoTrackMatch is returned when no audio file in the torrent meets confidence thresholds.
var ErrNoTrackMatch = errors.New("no matching audio file found in torrent")

var (
	allowedAudioExtensions = map[string]string{
		".flac": "FLAC",
		".opus": "OPUS",
		".ogg":  "OGG",
		".mp3":  "MP3",
		".m4a":  "M4A",
		".aac":  "AAC",
		".alac": "ALAC",
		".wav":  "WAV",
		".aiff": "AIFF",
		".aif":  "AIFF",
		".wv":   "WV",
		".ape":  "APE",
		".dsf":  "DSF",
		".dff":  "DFF",
	}

	reDiscTrackPrefix      = regexp.MustCompile(`^(?:(?:cd|disc|disk|d)\s*)?(\d{1,2})\s*[-._]\s*(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	reTrackPrefix          = regexp.MustCompile(`^(?:[\(\[]\s*)?(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	rePureDiscTrack        = regexp.MustCompile(`^(?:(?:cd|disc|disk|d)\s*)?(\d{1,2})[-._](\d{1,3})$`)
	rePureTrack            = regexp.MustCompile(`^(\d{1,3})$`)
	reFolderDisc           = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:cd|disc|disk)\s*0*(\d{1,2})(?:$|[^a-z0-9])`)
	reDiscFolderOnly       = regexp.MustCompile(`(?i)^(?:cd|disc|disk)\s*0*\d{1,2}$`)
	reGenericAudioFolder   = regexp.MustCompile(`(?i)^(?:flac|mp3(?:\s*320(?:k(?:bps)?)?)?|opus|ogg|m4a|aac|wav|alac|wv|ape|lossless|web(?:\s+flac)?|cd|vinyl|audio|tracks|music|scans?|covers?|artwork|24\s*bit(?:\s*[-/]\s*\d+\s*khz)?|16\s*bit(?:\s*[-/]\s*\d+\s*khz)?|16[-_]44|24[-_]96|24[-_]48)$`)
	reBracketedTags        = regexp.MustCompile(`\s*[\[\{][^\]\}]*[\]\}]\s*`)
	reLeadingFolderIndexYr = regexp.MustCompile(`^(?:\d{1,2}\s*[-._]\s*)?(?:[\(\[]?\s*(?:19|20)\d{2}\s*[\)\]]?)(?:\s*[-._]\s*|\s+)`)
	reLeadingFolderPlainNo = regexp.MustCompile(`^0*(\d{1,2})\s*(?:[-._\)]+\s*|\s+)(.+)$`)
	reTrailingYearParen    = regexp.MustCompile(`\s*\(\s*(?:19|20)\d{2}\s*\)\s*$`)
	reTrailingReleaseParen = regexp.MustCompile(`(?i)\s*\(\s*(?:(?:\d{4}\s+)?remaster(?:ed)?(?:\s+version)?|deluxe(?:\s+edition)?|super\s+deluxe(?:\s+edition)?|expanded(?:\s+edition)?|special(?:\s+edition)?|anniversary(?:\s+edition)?|\d+(?:st|nd|rd|th)\s+anniversary(?:\s+edition)?|bonus\s+track(?:s)?(?:\s+edition|\s+version)?|(?:feat\.?|ft\.?|featuring|with)\s+[^\)]+|album\s+version|single\s+version|radio\s+edit|explicit|clean|mono|stereo|acoustic|demo|flac|mp3|320k(?:bps)?|24\s*bit|16\s*bit|web|cd|vinyl|japan|uk|us|eu)\s*\)\s*$`)
	reTrailingDashNoise    = regexp.MustCompile(`(?i)\s*[-–—]\s*(?:(?:\d{4}\s+)?remaster(?:ed)?(?:\s+\d{4})?|mono|stereo|radio\s+edit|album\s+version|single\s+version|(?:feat\.?|ft\.?|featuring)\s+.+)$`)
	reRomanToken           = regexp.MustCompile(`\b(part|pt|vol|volume|act|chapter|no)\.?\s+(i|ii|iii|iv|v|vi|vii|viii|ix|x)\b|\b(ii|iii|iv|v|vi|vii|viii|ix|x)$`)
)

// TrackMatcher selects the best matching audio file inside multi-file album or discography torrents.
type TrackMatcher struct {
	MinConfidence float64
}

// NewTrackMatcher creates a TrackMatcher with default confidence thresholds.
func NewTrackMatcher() *TrackMatcher {
	return &TrackMatcher{
		MinConfidence: MinTrackMatchScore,
	}
}

// Match scores pbv1.ExternalTorrentFile entries against track using qualityProfile.
func (m *TrackMatcher) Match(files []*pbv1.ExternalTorrentFile, track metadata.TrackMeta, qualityProfile string) (TrackMatchResult, error) {
	best, _, err := m.MatchDetailed(files, track, qualityProfile, 0)
	return best, err
}

// MatchDetailed scores pbv1.ExternalTorrentFile entries against track and also
// returns the topN highest-scoring audio files for diagnostic traces.
func (m *TrackMatcher) MatchDetailed(files []*pbv1.ExternalTorrentFile, track metadata.TrackMeta, qualityProfile string, topN int) (TrackMatchResult, []TrackMatchResult, error) {
	converted := make([]TorrentFile, 0, len(files))
	for _, f := range files {
		if f == nil {
			continue
		}
		converted = append(converted, TorrentFile{
			FileIndex: f.GetFileIndex(),
			Path:      f.GetPath(),
			SizeBytes: f.GetSizeBytes(),
		})
	}
	return m.MatchFilesDetailed(converted, track, qualityProfile, topN)
}

// MatchFiles scores pure-Go TorrentFile entries against track using qualityProfile.
func (m *TrackMatcher) MatchFiles(files []TorrentFile, track metadata.TrackMeta, qualityProfile string) (TrackMatchResult, error) {
	best, _, err := m.MatchFilesDetailed(files, track, qualityProfile, 0)
	return best, err
}

// MatchFilesDetailed scores pure-Go TorrentFile entries against track and returns
// the winning match (or ErrNoTrackMatch) alongside up to topN top-scored audio files.
func (m *TrackMatcher) MatchFilesDetailed(files []TorrentFile, track metadata.TrackMeta, qualityProfile string, topN int) (TrackMatchResult, []TrackMatchResult, error) {
	if len(files) == 0 {
		return TrackMatchResult{}, nil, ErrNoTrackMatch
	}
	minScore := m.MinConfidence
	if minScore <= 0 {
		minScore = MinTrackMatchScore
	}
	profile := normalizeQuality(qualityProfile)
	wantTitle := normalizeText(track.Title)

	var (
		best    TrackMatchResult
		hasBest bool
		scored  []TrackMatchResult
	)
	if topN > 0 {
		scored = make([]TrackMatchResult, 0, len(files))
	}

	for _, f := range files {
		cleanPath := strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")
		if cleanPath == "" {
			continue
		}
		ext := strings.ToLower(path.Ext(cleanPath))
		codec, isAudio := allowedAudioExtensions[ext]
		if !isAudio {
			continue
		}

		res := scoreTorrentAudioFile(cleanPath, f.FileIndex, f.SizeBytes, codec, track, profile)
		if topN > 0 {
			scored = append(scored, res)
		}
		if res.Score < minScore {
			continue
		}
		if wantTitle != "" && res.Breakdown.TitleScore < MinTrackTitleScore {
			continue
		}

		if !hasBest || isBetterTrackMatch(res, best, profile) {
			best = res
			hasBest = true
		}
	}

	if topN > 0 && len(scored) > 0 {
		sort.SliceStable(scored, func(i, j int) bool {
			return isBetterTrackMatch(scored[i], scored[j], profile)
		})
		if len(scored) > topN {
			scored = scored[:topN]
		}
	}

	if !hasBest {
		return TrackMatchResult{}, scored, ErrNoTrackMatch
	}
	return best, scored, nil
}

func scoreTorrentAudioFile(cleanPath string, fileIndex int32, sizeBytes uint64, codec string, track metadata.TrackMeta, profile string) TrackMatchResult {
	baseName := path.Base(cleanPath)
	stem := strings.TrimSuffix(baseName, path.Ext(baseName))
	dirSegments := extractDirSegments(cleanPath)

	fileDisc, fileTrack, cleanedTitle := parseTrackPrefix(stem)
	afterArtist := stripLeadingArtistPrefix(cleanedTitle, track.ArtistName)
	if afterArtist != cleanedTitle {
		cleanedTitle = afterArtist
		// Also strip optional leading album prefix in "Artist - Album - 03 - Track" naming.
		cleanedTitle = stripLeadingEntityPrefix(cleanedTitle, track.AlbumTitle)
		if fileTrack == 0 {
			if d2, t2, rem2 := parseTrackPrefix(cleanedTitle); t2 > 0 && rem2 != "" {
				if fileDisc == 0 {
					fileDisc = d2
				}
				fileTrack = t2
				cleanedTitle = stripLeadingArtistPrefix(rem2, track.ArtistName)
			}
		}
	}
	if fileDisc == 0 {
		for i := 0; i < len(dirSegments) && i < 2; i++ {
			if d := parseDiscFromFolder(dirSegments[i]); d > 0 {
				fileDisc = d
				break
			}
		}
	}

	// 1. Normalized title similarity (symmetric noise stripping): up to +50 pts.
	titleScore := scoreTitleSimilarity(track.Title, cleanedTitle, 50)
	if altScore := scoreTitleSimilarity(track.Title, stem, 50); altScore > titleScore {
		titleScore = altScore
	}
	wantStripped := stripTitleReleaseNoise(track.Title)
	candStripped := stripTitleReleaseNoise(cleanedTitle)
	if candStripped != "" && candStripped != cleanedTitle {
		if altScore := scoreTitleSimilarity(track.Title, candStripped, 48.5); altScore > titleScore {
			titleScore = altScore
		}
	}
	if wantStripped != "" && (wantStripped != track.Title || candStripped != cleanedTitle) {
		targetCand := candStripped
		if targetCand == "" {
			targetCand = cleanedTitle
		}
		if altScore := scoreTitleSimilarity(wantStripped, targetCand, 48.5); altScore > titleScore {
			titleScore = altScore
		}
	}

	// 2. Track number prefix match (with multi-disc & DTT awareness): up to +25 pts.
	trackScore := 0.0
	discPenalty := 0.0
	if track.TrackNumber > 0 && fileTrack > 0 {
		if fileTrack == track.TrackNumber {
			if track.DiscNumber > 0 && fileDisc > 0 {
				if fileDisc == track.DiscNumber {
					trackScore = 25
				} else {
					discPenalty = -10
				}
			} else if track.DiscNumber > 1 && fileDisc == 0 {
				trackScore = 18
			} else {
				trackScore = 25
			}
		} else if track.DiscNumber > 0 && track.TrackNumber < 100 && fileTrack == track.DiscNumber*100+track.TrackNumber && (fileDisc == 0 || fileDisc == track.DiscNumber) {
			// Supports 3-digit disc+track prefixes such as 203 (or CD2/203) for Disc 2 Track 3.
			trackScore = 25
		}
	}

	// 3. Ancestor directory / album name similarity: up to +15 pts.
	// Walks all ancestor directories (skipping pure disc/format folders) and takes the best
	// match so deeply nested discography roots never penalize the album parent folder.
	albumScore := 0.0
	if strings.TrimSpace(track.AlbumTitle) != "" {
		for _, dirCandidate := range dirSegments {
			if isIgnoredAlbumFolder(dirCandidate) {
				continue
			}
			if s := stringMatchScore(track.AlbumTitle, dirCandidate, 15); s > albumScore {
				albumScore = s
			}
			cleanedDir := cleanAlbumFolderName(dirCandidate, track.ArtistName)
			if cleanedDir != "" && cleanedDir != dirCandidate {
				if s := stringMatchScore(track.AlbumTitle, cleanedDir, 15); s > albumScore {
					albumScore = s
				}
			}
		}
	}

	// 4. Preferred codec tie-breaker aligned with quality_profile: up to +10 pts.
	codecScore := scoreCodecTieBreaker(profile, codec)

	total := math.Round((titleScore+trackScore+albumScore+codecScore+discPenalty)*10) / 10
	return TrackMatchResult{
		FileIndex: fileIndex,
		Path:      cleanPath,
		SizeBytes: sizeBytes,
		Codec:     codec,
		Score:     total,
		Breakdown: TrackMatchBreakdown{
			TitleScore:  math.Round(titleScore*10) / 10,
			TrackScore:  trackScore,
			AlbumScore:  math.Round(albumScore*10) / 10,
			CodecScore:  codecScore,
			DiscPenalty: discPenalty,
		},
	}
}

func scoreTitleSimilarity(wantTitle, gotTitle string, maxPoints float64) float64 {
	a := normalizeComparableTitle(wantTitle)
	b := normalizeComparableTitle(gotTitle)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return maxPoints
	}

	base := stringMatchScore(a, b, maxPoints)

	// Add normalized Levenshtein fallback for minor spelling differences or glued tokens.
	dist := levenshteinDistance([]rune(a), []rune(b))
	maxLen := max(len([]rune(a)), len([]rune(b)))
	if maxLen > 0 {
		sim := 1.0 - float64(dist)/float64(maxLen)
		if sim >= 0.65 {
			editScore := maxPoints * sim * 0.92
			if editScore > base {
				base = editScore
			}
		}
	}
	return min(base, maxPoints)
}

func normalizeComparableTitle(raw string) string {
	s := strings.ReplaceAll(raw, "&", " and ")
	s = strings.ReplaceAll(s, "'n'", " and ")
	s = normalizeText(s)
	if s == "" {
		return ""
	}
	s = reRomanToken.ReplaceAllStringFunc(s, func(tok string) string {
		parts := strings.Fields(tok)
		if len(parts) == 1 {
			if n := romanToArabic(parts[0]); n != "" {
				return n
			}
			return tok
		}
		if len(parts) == 2 {
			prefix := parts[0]
			if prefix == "part" || prefix == "pt" {
				prefix = "part"
			}
			if n := romanToArabic(parts[1]); n != "" {
				return prefix + " " + n
			}
		}
		return tok
	})
	return s
}

func romanToArabic(r string) string {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "i":
		return "1"
	case "ii":
		return "2"
	case "iii":
		return "3"
	case "iv":
		return "4"
	case "v":
		return "5"
	case "vi":
		return "6"
	case "vii":
		return "7"
	case "viii":
		return "8"
	case "ix":
		return "9"
	case "x":
		return "10"
	default:
		return ""
	}
}

func parseTrackPrefix(stem string) (discNum int, trackNum int, remainder string) {
	trimmed := strings.TrimSpace(stem)
	if trimmed == "" {
		return 0, 0, ""
	}
	if m := reDiscTrackPrefix.FindStringSubmatch(trimmed); len(m) == 4 {
		d, _ := strconv.Atoi(m[1])
		t, _ := strconv.Atoi(m[2])
		return d, t, strings.TrimSpace(m[3])
	}
	if m := reTrackPrefix.FindStringSubmatch(trimmed); len(m) == 3 {
		t, _ := strconv.Atoi(m[1])
		return 0, t, strings.TrimSpace(m[2])
	}
	if m := rePureDiscTrack.FindStringSubmatch(trimmed); len(m) == 3 {
		d, _ := strconv.Atoi(m[1])
		t, _ := strconv.Atoi(m[2])
		return d, t, ""
	}
	if m := rePureTrack.FindStringSubmatch(trimmed); len(m) == 2 {
		t, _ := strconv.Atoi(m[1])
		return 0, t, ""
	}
	return 0, 0, trimmed
}

func parseDiscFromFolder(folder string) int {
	if m := reFolderDisc.FindStringSubmatch(strings.TrimSpace(folder)); len(m) == 2 {
		d, _ := strconv.Atoi(m[1])
		return d
	}
	return 0
}

// extractDirSegments returns all non-empty ancestor directory names from innermost (parent)
// to outermost (torrent root).
func extractDirSegments(cleanPath string) []string {
	dir := path.Dir(cleanPath)
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	rawParts := strings.Split(strings.Trim(dir, "/"), "/")
	out := make([]string, 0, len(rawParts))
	for i := len(rawParts) - 1; i >= 0; i-- {
		seg := strings.TrimSpace(rawParts[i])
		if seg != "" && seg != "." {
			out = append(out, seg)
		}
	}
	return out
}

func isIgnoredAlbumFolder(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return true
	}
	return reDiscFolderOnly.MatchString(trimmed) || reGenericAudioFolder.MatchString(trimmed)
}

func cleanAlbumFolderName(dir, artistName string) string {
	s := strings.TrimSpace(dir)
	if s == "" {
		return ""
	}
	s = strings.TrimSpace(reBracketedTags.ReplaceAllString(s, " "))
	s = strings.TrimSpace(reLeadingFolderIndexYr.ReplaceAllString(s, ""))
	s = stripLeadingPlainFolderOrdinal(s)
	s = stripLeadingArtistPrefix(s, artistName)
	s = strings.TrimSpace(reLeadingFolderIndexYr.ReplaceAllString(s, ""))
	s = stripLeadingPlainFolderOrdinal(s)
	for i := 0; i < 3; i++ {
		next := strings.TrimSpace(reTrailingReleaseParen.ReplaceAllString(s, ""))
		next = strings.TrimSpace(reTrailingYearParen.ReplaceAllString(next, ""))
		next = strings.TrimSpace(reTrailingDashNoise.ReplaceAllString(next, ""))
		if next == s {
			break
		}
		s = next
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return dir
	}
	return s
}

func stripLeadingPlainFolderOrdinal(s string) string {
	if m := reLeadingFolderPlainNo.FindStringSubmatch(s); len(m) == 3 {
		rest := strings.TrimSpace(m[2])
		if rest != "" {
			return rest
		}
	}
	return s
}

func stripTitleReleaseNoise(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return ""
	}
	s = strings.TrimSpace(reBracketedTags.ReplaceAllString(s, " "))
	for i := 0; i < 3; i++ {
		next := strings.TrimSpace(reTrailingReleaseParen.ReplaceAllString(s, ""))
		next = strings.TrimSpace(reTrailingDashNoise.ReplaceAllString(next, ""))
		if next == s {
			break
		}
		s = next
	}
	return strings.TrimSpace(s)
}

func stripLeadingArtistPrefix(candidateTitle, artistName string) string {
	return stripLeadingEntityPrefix(candidateTitle, artistName)
}

func stripLeadingEntityPrefix(candidateTitle, entityName string) string {
	normEntity := normalizeText(entityName)
	if normEntity == "" {
		return candidateTitle
	}
	for _, sep := range []string{" - ", " – ", " — ", "_-_"} {
		parts := strings.SplitN(candidateTitle, sep, 2)
		if len(parts) == 2 && normalizeText(parts[0]) == normEntity && strings.TrimSpace(parts[1]) != "" {
			return strings.TrimSpace(parts[1])
		}
	}
	return candidateTitle
}

func scoreCodecTieBreaker(profile, codec string) float64 {
	c := strings.ToLower(strings.TrimSpace(codec))
	switch profile {
	case QualityBalanced:
		switch c {
		case "opus", "ogg":
			return 10
		case "mp3", "m4a", "aac":
			return 8
		case "flac", "wav", "alac", "aiff":
			return 5
		default:
			return 2
		}
	case QualityFastest:
		switch c {
		case "opus", "ogg", "mp3", "m4a", "aac":
			return 9
		case "flac", "wav", "alac", "aiff":
			return 4
		default:
			return 2
		}
	default: // QualityLossless
		switch c {
		case "flac", "wav", "alac", "aiff":
			return 10
		case "opus", "ogg":
			return 6
		case "m4a", "aac":
			return 4
		case "mp3":
			return 3
		default:
			return 1
		}
	}
}

func isBetterTrackMatch(a, b TrackMatchResult, profile string) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	if a.Breakdown.TitleScore != b.Breakdown.TitleScore {
		return a.Breakdown.TitleScore > b.Breakdown.TitleScore
	}
	if a.SizeBytes != b.SizeBytes {
		if profile == QualityFastest {
			return a.SizeBytes < b.SizeBytes
		}
		return a.SizeBytes > b.SizeBytes
	}
	return a.FileIndex < b.FileIndex
}

func levenshteinDistance(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
