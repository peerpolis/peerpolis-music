package resolvers

import (
	"errors"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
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
		".wav":  "WAV",
	}

	reDiscTrackPrefix = regexp.MustCompile(`^(?:(?:cd|disc|disk|d)\s*)?(\d{1,2})\s*[-._]\s*(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	reTrackPrefix     = regexp.MustCompile(`^(\d{1,3})(?:\s*[-._)\]]\s*|\s+)(.+)$`)
	rePureDiscTrack   = regexp.MustCompile(`^(?:(?:cd|disc|disk|d)\s*)?(\d{1,2})[-._](\d{1,3})$`)
	rePureTrack       = regexp.MustCompile(`^(\d{1,3})$`)
	reFolderDisc      = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:cd|disc|disk)\s*0*(\d{1,2})(?:$|[^a-z0-9])`)
	reDiscFolderOnly  = regexp.MustCompile(`(?i)^(?:cd|disc|disk)\s*0*\d{1,2}$`)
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
	return m.MatchFiles(converted, track, qualityProfile)
}

// MatchFiles scores pure-Go TorrentFile entries against track using qualityProfile.
func (m *TrackMatcher) MatchFiles(files []TorrentFile, track metadata.TrackMeta, qualityProfile string) (TrackMatchResult, error) {
	if len(files) == 0 {
		return TrackMatchResult{}, ErrNoTrackMatch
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
	)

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

	if !hasBest {
		return TrackMatchResult{}, ErrNoTrackMatch
	}
	return best, nil
}

func scoreTorrentAudioFile(cleanPath string, fileIndex int32, sizeBytes uint64, codec string, track metadata.TrackMeta, profile string) TrackMatchResult {
	baseName := path.Base(cleanPath)
	stem := strings.TrimSuffix(baseName, path.Ext(baseName))
	parentDir, grandparentDir := extractAncestorDirs(cleanPath)

	fileDisc, fileTrack, cleanedTitle := parseTrackPrefix(stem)
	if fileDisc == 0 {
		fileDisc = parseDiscFromFolder(parentDir)
	}
	cleanedTitle = stripLeadingArtistPrefix(cleanedTitle, track.ArtistName)

	// 1. Normalized title similarity: up to +50 pts.
	titleScore := scoreTitleSimilarity(track.Title, cleanedTitle, 50)
	if altScore := scoreTitleSimilarity(track.Title, stem, 50); altScore > titleScore {
		titleScore = altScore
	}

	// 2. Track number prefix match (with multi-disc awareness): up to +25 pts.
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
		}
	}

	// 3. Parent directory / album name similarity: up to +15 pts.
	albumScore := 0.0
	if strings.TrimSpace(track.AlbumTitle) != "" {
		for _, dirCandidate := range []string{parentDir, grandparentDir} {
			if dirCandidate == "" || reDiscFolderOnly.MatchString(strings.TrimSpace(dirCandidate)) {
				continue
			}
			if s := stringMatchScore(track.AlbumTitle, dirCandidate, 15); s > albumScore {
				albumScore = s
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
	a := normalizeText(wantTitle)
	b := normalizeText(gotTitle)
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

func extractAncestorDirs(cleanPath string) (parent string, grandparent string) {
	dir := path.Dir(cleanPath)
	if dir == "." || dir == "/" || dir == "" {
		return "", ""
	}
	parent = path.Base(dir)
	gp := path.Dir(dir)
	if gp != "." && gp != "/" && gp != "" {
		grandparent = path.Base(gp)
	}
	return parent, grandparent
}

func stripLeadingArtistPrefix(candidateTitle, artistName string) string {
	normArtist := normalizeText(artistName)
	if normArtist == "" {
		return candidateTitle
	}
	for _, sep := range []string{" - ", " – ", " — ", "_-_"} {
		parts := strings.SplitN(candidateTitle, sep, 2)
		if len(parts) == 2 && normalizeText(parts[0]) == normArtist && strings.TrimSpace(parts[1]) != "" {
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
		case "mp3", "m4a":
			return 8
		case "flac", "wav":
			return 5
		default:
			return 2
		}
	case QualityFastest:
		switch c {
		case "opus", "ogg", "mp3", "m4a":
			return 9
		case "flac", "wav":
			return 4
		default:
			return 2
		}
	default: // QualityLossless
		switch c {
		case "flac", "wav":
			return 10
		case "opus", "ogg":
			return 6
		case "m4a":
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
