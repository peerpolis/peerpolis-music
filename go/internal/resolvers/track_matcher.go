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
	reTrackWordPrefix      = regexp.MustCompile(`(?i)^(?:track|tr)\.?\s*(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	reVinylSidePrefix      = regexp.MustCompile(`(?i)^([a-d])(\d{1,2})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	reTrackPrefix          = regexp.MustCompile(`^(?:[\(\[]\s*)?(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	rePureDiscTrack        = regexp.MustCompile(`^(?:(?:cd|disc|disk|d)\s*)?(\d{1,2})[-._](\d{1,3})$`)
	rePureTrack            = regexp.MustCompile(`^(\d{1,3})$`)
	rePureVinylSide        = regexp.MustCompile(`(?i)^([a-d])(\d{1,2})$`)
	reFolderDisc           = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:cd|disc|disk)\s*0*(\d{1,2})(?:$|[^a-z0-9])`)
	reDiscFolderOnly       = regexp.MustCompile(`(?i)^(?:cd|disc|disk)\s*0*\d{1,2}$`)
	reGenericAudioFolder   = regexp.MustCompile(`(?i)^(?:flac|mp3(?:\s*320(?:k(?:bps)?)?)?|opus|ogg|m4a|aac|wav|alac|wv|ape|lossless|web(?:\s+flac)?|cd|vinyl|audio|tracks|music|scans?|covers?|artwork|24\s*bit(?:\s*[-/]\s*\d+\s*khz)?|16\s*bit(?:\s*[-/]\s*\d+\s*khz)?|16[-_]44|24[-_]96|24[-_]48)$`)
	reBracketedTags        = regexp.MustCompile(`\s*[\[\{][^\]\}]*[\]\}]\s*`)
	reLeadingFolderIndexYr = regexp.MustCompile(`^(?:\d{1,2}\s*[-._]\s*)?(?:[\(\[]?\s*(?:19|20)\d{2}\s*[\)\]]?)(?:\s*[-._]\s*|\s+)`)
	reLeadingFolderPlainNo = regexp.MustCompile(`^0*(\d{1,2})\s*(?:[-._\)]+\s*|\s+)(.+)$`)
	reTrailingYearParen    = regexp.MustCompile(`\s*\(\s*(?:19|20)\d{2}\s*\)\s*$`)
	reTrailingReleaseParen = regexp.MustCompile(`(?i)\s*\(\s*(?:(?:\d{4}\s+)?remaster(?:ed)?(?:\s+version)?|deluxe(?:\s+edition)?|super\s+deluxe(?:\s+edition)?|expanded(?:\s+edition)?|special(?:\s+edition)?|anniversary(?:\s+edition)?|\d+(?:st|nd|rd|th)\s+anniversary(?:\s+edition)?|bonus(?:\s+(?:track(?:s)?|edition|version))?|live(?:\s+(?:at|in|from)\b[^\)]*)?|(?:[^\)]*\s)?(?:mix|version|edit)|instrumental|reprise|from\s+[^\)]+|(?:feat\.?|ft\.?|featuring|with)\s+[^\)]+|album\s+version|single\s+version|radio\s+edit|explicit|clean|mono|stereo|acoustic|demo|flac|mp3|320k(?:bps)?|24\s*bit|16\s*bit|web|cd|vinyl|japan|uk|us|eu)\s*\)\s*$`)
	reTrailingDashNoise    = regexp.MustCompile(`(?i)\s*[-–—]\s*(?:(?:\d{4}\s+)?remaster(?:ed)?(?:\s+\d{4})?|mono|stereo|radio\s+edit|album\s+version|single\s+version|live(?:\s+(?:at|in|from)\b.*)?|instrumental|reprise|bonus(?:\s+track(?:s)?)?|(?:[^-–—]*\s)?(?:mix|version|edit)|from\s+.+|(?:feat\.?|ft\.?|featuring|with)\s+.+)$`)
	reRomanToken           = regexp.MustCompile(`\b(part|pt|vol|volume|act|chapter|no)\.?\s+(i|ii|iii|iv|v|vi|vii|viii|ix|x|xi|xii|xiii|xiv|xv|xvi|xvii|xviii|xix|xx)\b|\b(ii|iii|iv|v|vi|vii|viii|ix|x|xi|xii|xiii|xiv|xv|xvi|xvii|xviii|xix|xx)$`)
	reMedleySlash          = regexp.MustCompile(`\s+/\s+`)
	reApostropheNAnd       = regexp.MustCompile("(?i)['’`]n['’`]")
	reApostropheN          = regexp.MustCompile("(?i)['’`]n\\b")
	reTagParensOrBrackets  = regexp.MustCompile(`[\(\[\{]([^\)\]\}]*)[\)\]\}]`)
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

type trackScoreContext struct {
	AlbumContextNames []string
	MBSeqPos          int
	HasFilePos        bool
	FileDisc          int
	FileTrack         int
	FileSeqPos        int
	IsVinyl           bool
	VinylSeqPos       int
}

func scoreTorrentAudioFile(cleanPath string, fileIndex int32, sizeBytes uint64, codec string, track metadata.TrackMeta, profile string) TrackMatchResult {
	return scoreTorrentAudioFileContext(cleanPath, fileIndex, sizeBytes, codec, track, profile, trackScoreContext{})
}

func scoreTorrentAudioFileContext(cleanPath string, fileIndex int32, sizeBytes uint64, codec string, track metadata.TrackMeta, profile string, ctx trackScoreContext) TrackMatchResult {
	baseName := path.Base(cleanPath)
	stem := strings.TrimSuffix(baseName, path.Ext(baseName))
	dirSegments := extractDirSegments(cleanPath)

	fileDisc, fileTrack, cleanedTitle := parseStemTrackInfo(stem, track.ArtistName, track.AlbumTitle, dirSegments)
	if ctx.HasFilePos {
		fileDisc = ctx.FileDisc
		fileTrack = ctx.FileTrack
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
	if titleScore > 0 {
		if bonus := editionTagBonus(track.Title, cleanedTitle); bonus > 0 {
			titleScore = min(50.0, titleScore+bonus)
		}
	}

	// 2. Track number prefix match (with multi-disc, vinyl, DTT & sequential awareness): up to +25 pts.
	trackScore := 0.0
	discPenalty := 0.0
	if ctx.IsVinyl {
		targetSeq := ctx.MBSeqPos
		if targetSeq <= 0 {
			targetSeq = track.TrackNumber
		}
		if targetSeq > 0 && ctx.VinylSeqPos > 0 && ctx.VinylSeqPos == targetSeq {
			trackScore = 25
		}
	} else if track.TrackNumber > 0 && fileTrack > 0 {
		switch {
		case fileTrack == track.TrackNumber:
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
		case track.DiscNumber > 0 && track.TrackNumber < 100 && fileTrack == track.DiscNumber*100+track.TrackNumber && (fileDisc == 0 || fileDisc == track.DiscNumber):
			// Supports 3-digit disc+track prefixes such as 203 (or CD2/203) for Disc 2 Track 3.
			trackScore = 25
		}
	}
	if !ctx.IsVinyl && trackScore == 0 && ctx.MBSeqPos > 0 && ctx.FileSeqPos > 0 && ctx.FileSeqPos == ctx.MBSeqPos {
		// Bi-directional multi-disc <-> flat numbering recovery (Disc 2 Track 1 == track 09).
		trackScore = 22
		discPenalty = 0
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
		// Root-level files have no album directory in their path. Score the
		// requested album title against the torrent name / release title so they
		// do not systematically lose the 15 album-context points.
		if len(dirSegments) == 0 {
			for _, name := range ctx.AlbumContextNames {
				if strings.TrimSpace(name) == "" {
					continue
				}
				if s := stringMatchScore(track.AlbumTitle, name, 15); s > albumScore {
					albumScore = s
				}
				if cleaned := cleanAlbumFolderName(name, track.ArtistName); cleaned != "" && cleaned != name {
					if s := stringMatchScore(track.AlbumTitle, cleaned, 15); s > albumScore {
						albumScore = s
					}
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
	rawWant := strings.TrimSpace(wantTitle)
	rawGot := strings.TrimSpace(gotTitle)
	if rawWant == "" || rawGot == "" {
		return 0
	}
	best := scoreTitleRawPair(rawWant, rawGot, maxPoints)
	wantParts := splitMedleyTitle(rawWant)
	gotParts := splitMedleyTitle(rawGot)
	switch {
	case len(wantParts) > 0 && len(gotParts) == 0:
		for _, part := range wantParts {
			if s := scoreTitleRawPair(part, rawGot, maxPoints); s > best {
				best = s
			}
		}
	case len(gotParts) > 0 && len(wantParts) == 0:
		for _, part := range gotParts {
			if s := scoreTitleRawPair(rawWant, part, maxPoints); s > best {
				best = s
			}
		}
	case len(wantParts) > 0 && len(gotParts) > 0:
		for _, wp := range wantParts {
			for _, gp := range gotParts {
				if s := scoreTitleRawPair(wp, gp, maxPoints); s > best {
					best = s
				}
			}
		}
	}
	return min(best, maxPoints)
}

func scoreTitleRawPair(wantTitle, gotTitle string, maxPoints float64) float64 {
	rawWant := strings.TrimSpace(wantTitle)
	rawGot := strings.TrimSpace(gotTitle)
	if rawWant == "" || rawGot == "" {
		return 0
	}
	if strings.EqualFold(rawWant, rawGot) {
		return maxPoints
	}
	wantVariants := normalizeTitleVariants(rawWant)
	gotVariants := normalizeTitleVariants(rawGot)
	best := 0.0
	for _, a := range wantVariants {
		for _, b := range gotVariants {
			if s := scoreNormalizedTitlePair(a, b, maxPoints); s > best {
				best = s
			}
		}
	}
	return best
}

func scoreNormalizedTitlePair(a, b string, maxPoints float64) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return maxPoints
	}
	base := stringMatchScore(a, b, maxPoints)
	tokensA := uniqueTitleTokens(a)
	tokensB := uniqueTitleTokens(b)
	if len(tokensA) == 0 || len(tokensB) == 0 {
		return base
	}
	usedB := make([]bool, len(tokensB))
	matchedWeight := 0.0
	matchedContent := 0
	contentMatchedWeight := 0.0
	for _, ta := range tokensA {
		bestIdx := -1
		bestSim := 0.0
		for j, tb := range tokensB {
			if usedB[j] {
				continue
			}
			if sim := tokenFuzzySimilarity(ta, tb); sim > bestSim {
				bestSim = sim
				bestIdx = j
			}
		}
		if bestIdx < 0 || bestSim <= 0 {
			continue
		}
		usedB[bestIdx] = true
		matchedWeight += bestSim
		if isContentToken(ta) && isContentToken(tokensB[bestIdx]) {
			matchedContent++
			contentMatchedWeight += bestSim
		}
	}
	maxCount := max(len(tokensA), len(tokensB))
	if maxCount > 0 {
		if tokenScore := maxPoints * matchedWeight / float64(maxCount); tokenScore > base {
			base = tokenScore
		}
	}
	contentA := countContentTokens(tokensA)
	contentB := countContentTokens(tokensB)
	contentDenom := max(contentA, contentB)
	if contentDenom > 0 {
		// Stop-word tolerance: once two content tokens match, extra stop words
		// (the, and, a, of, ...) must not drag the score below the match budget.
		if matchedContent >= 2 || (contentA > 0 && contentB > 0 && matchedContent == contentA && matchedContent == contentB) {
			if contentScore := maxPoints * contentMatchedWeight / float64(contentDenom); contentScore > base {
				base = contentScore
			}
		}
	}
	return min(base, maxPoints)
}

var titleStopWords = map[string]struct{}{
	"the": {}, "a": {}, "an": {}, "of": {}, "and": {}, "in": {}, "on": {},
	"to": {}, "for": {}, "at": {}, "by": {}, "with": {}, "from": {}, "is": {},
	"it": {}, "its": {}, "my": {}, "me": {}, "you": {}, "your": {}, "feat": {},
	"ft": {}, "featuring": {}, "vs": {}, "vol": {}, "volume": {}, "pt": {}, "part": {},
}

func uniqueTitleTokens(s string) []string {
	fields := strings.Fields(s)
	out := make([]string, 0, len(fields))
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func isContentToken(tok string) bool {
	if tok == "" {
		return false
	}
	_, stop := titleStopWords[tok]
	return !stop
}

func countContentTokens(tokens []string) int {
	n := 0
	for _, tok := range tokens {
		if isContentToken(tok) {
			n++
		}
	}
	return n
}

func tokenFuzzySimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) < 4 || len(rb) < 4 {
		return 0
	}
	maxLen := max(len(ra), len(rb))
	if maxLen == 0 {
		return 0
	}
	sim := 1.0 - float64(levenshteinDistance(ra, rb))/float64(maxLen)
	if sim >= 0.78 {
		return sim
	}
	return 0
}

func splitMedleyTitle(raw string) []string {
	if !reMedleySlash.MatchString(raw) {
		return nil
	}
	parts := reMedleySlash.Split(strings.TrimSpace(raw), -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

func normalizeComparableTitle(raw string) string {
	return normalizeTitleVariant(raw, true)
}

func normalizeTitleVariants(raw string) []string {
	elided := normalizeTitleVariant(raw, true)
	legacy := normalizeTitleVariant(raw, false)
	if legacy == elided {
		return []string{elided}
	}
	return []string{elided, legacy}
}

func normalizeTitleVariant(raw string, elideApostrophes bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "’", "'")
	s = strings.ReplaceAll(s, "`", "'")
	s = reApostropheNAnd.ReplaceAllString(s, " and ")
	s = reApostropheN.ReplaceAllString(s, " and ")
	s = strings.ReplaceAll(s, "&", " and ")
	s = strings.ReplaceAll(s, "+", " and ")
	s = strings.ReplaceAll(s, "/", " ")
	if elideApostrophes {
		s = strings.ReplaceAll(s, "'", "")
	}
	s = normalizeText(s)
	if s == "" {
		return ""
	}
	return convertRomanTitleTokens(s)
}

func convertRomanTitleTokens(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	for i := 0; i < len(fields); i++ {
		if i+1 < len(fields) && isRomanPrefixWord(fields[i]) {
			if arabic := romanToArabic(fields[i+1]); arabic != "" {
				fields[i+1] = arabic
				i++
				continue
			}
		}
		if i == len(fields)-1 {
			if arabic := romanToArabic(fields[i]); arabic != "" {
				fields[i] = arabic
			}
		}
	}
	return strings.Join(fields, " ")
}

func isRomanPrefixWord(tok string) bool {
	switch tok {
	case "part", "pt", "vol", "volume", "act", "chapter", "no", "movement", "mvmt", "side":
		return true
	}
	return false
}

func romanToArabic(r string) string {
	table := map[string]string{
		"i": "1", "ii": "2", "iii": "3", "iv": "4", "v": "5",
		"vi": "6", "vii": "7", "viii": "8", "ix": "9", "x": "10",
		"xi": "11", "xii": "12", "xiii": "13", "xiv": "14", "xv": "15",
		"xvi": "16", "xvii": "17", "xviii": "18", "xix": "19", "xx": "20",
	}
	return table[strings.ToLower(strings.TrimSpace(r))]
}

func parseStemTrackInfo(stem, artistName, albumTitle string, dirSegments []string) (discNum int, trackNum int, remainder string) {
	trimmed := strings.TrimSpace(stem)
	if trimmed == "" {
		return 0, 0, ""
	}
	discNum, trackNum, remainder = parseTrackPrefix(trimmed)
	afterArtist := stripLeadingArtistPrefix(remainder, artistName)
	if afterArtist != remainder {
		remainder = afterArtist
		// Also strip optional leading album prefix in "Artist - Album - 03 - Track" naming.
		remainder = stripLeadingEntityPrefix(remainder, albumTitle)
		if trackNum == 0 {
			if d2, t2, rem2 := parseTrackPrefix(remainder); t2 > 0 && rem2 != "" {
				if discNum == 0 {
					discNum = d2
				}
				trackNum = t2
				remainder = stripLeadingArtistPrefix(rem2, artistName)
			}
		}
	}
	if discNum == 0 {
		for i := 0; i < len(dirSegments) && i < 2; i++ {
			if d := parseDiscFromFolder(dirSegments[i]); d > 0 {
				discNum = d
				break
			}
		}
	}
	return discNum, trackNum, remainder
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
	if m := reTrackWordPrefix.FindStringSubmatch(trimmed); len(m) == 3 {
		t, _ := strconv.Atoi(m[1])
		return 0, t, strings.TrimSpace(m[2])
	}
	if m := reVinylSidePrefix.FindStringSubmatch(trimmed); len(m) == 4 {
		return vinylSideNumber(m[1]), atoiSafe(m[2]), strings.TrimSpace(m[3])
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
	if m := rePureVinylSide.FindStringSubmatch(trimmed); len(m) == 3 {
		return vinylSideNumber(m[1]), atoiSafe(m[2]), ""
	}
	return 0, 0, trimmed
}

func parseVinylPrefix(stem string) (side int, trackNum int, remainder string, ok bool) {
	trimmed := strings.TrimSpace(stem)
	if trimmed == "" {
		return 0, 0, "", false
	}
	if m := reVinylSidePrefix.FindStringSubmatch(trimmed); len(m) == 4 {
		return vinylSideNumber(m[1]), atoiSafe(m[2]), strings.TrimSpace(m[3]), true
	}
	if m := rePureVinylSide.FindStringSubmatch(trimmed); len(m) == 3 {
		return vinylSideNumber(m[1]), atoiSafe(m[2]), "", true
	}
	return 0, 0, "", false
}

func vinylSideNumber(letter string) int {
	switch strings.ToLower(strings.TrimSpace(letter)) {
	case "a":
		return 1
	case "b":
		return 2
	case "c":
		return 3
	case "d":
		return 4
	default:
		return 0
	}
}

func atoiSafe(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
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
	for i := 0; i < 4; i++ {
		prev := s
		s = strings.TrimSpace(reBracketedTags.ReplaceAllString(s, " "))
		s = strings.TrimSpace(reTrailingReleaseParen.ReplaceAllString(s, ""))
		s = strings.TrimSpace(reTrailingDashNoise.ReplaceAllString(s, ""))
		s = strings.TrimSpace(reTrailingYearParen.ReplaceAllString(s, ""))
		if s == prev {
			break
		}
	}
	return strings.TrimSpace(s)
}

func editionTagBonus(wantTitle, gotTitle string) float64 {
	wantTags := extractEditionTags(wantTitle)
	if len(wantTags) == 0 {
		return 0
	}
	gotTags := extractEditionTags(gotTitle)
	if len(gotTags) == 0 {
		return 0
	}
	for tag := range wantTags {
		if gotTags[tag] {
			return 2
		}
	}
	return 0
}

func extractEditionTags(raw string) map[string]bool {
	out := map[string]bool{}
	for _, m := range reTagParensOrBrackets.FindAllStringSubmatch(raw, -1) {
		if len(m) < 2 {
			continue
		}
		tag := normalizeComparableTitle(m[1])
		if tag != "" {
			out[tag] = true
		}
	}
	if dash := reTrailingDashNoise.FindString(raw); dash != "" {
		tag := normalizeComparableTitle(strings.Trim(dash, " -–—"))
		if tag != "" {
			out[tag] = true
		}
	}
	return out
}

func stripLeadingArtistPrefix(candidateTitle, artistName string) string {
	return stripLeadingEntityPrefix(candidateTitle, artistName)
}

func stripLeadingEntityPrefix(candidateTitle, entityName string) string {
	normEntity := normalizeComparableTitle(entityName)
	if normEntity == "" {
		return candidateTitle
	}
	for _, sep := range []string{" - ", " – ", " — ", "_-_", " -", "- ", "-", "_"} {
		parts := strings.SplitN(candidateTitle, sep, 2)
		if len(parts) == 2 && normalizeComparableTitle(parts[0]) == normEntity && strings.TrimSpace(parts[1]) != "" {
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
