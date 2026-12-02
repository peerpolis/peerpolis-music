package resolvers

import (
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	// RelevanceRejected marks candidates that failed the hard relevance gate.
	RelevanceRejected = 0
	// RelevancePartialArtist marks artist-only matches (e.g., different album by the same artist).
	RelevancePartialArtist = 1
	// RelevanceArtistCollection marks artist discography / greatest hits / anthology / compilation matches.
	RelevanceArtistCollection = 2
	// RelevanceExactAlbumTrack marks releases matching the requested artist + album or artist + track title.
	RelevanceExactAlbumTrack = 3
)

// RelevanceEvaluation describes whether an external torrent release title matches a target TrackMeta.
type RelevanceEvaluation struct {
	Accepted bool
	Tier     int
	Score    int
	Reason   string
}

var relevanceStopWords = map[string]struct{}{
	"the": {}, "a": {}, "an": {}, "of": {}, "and": {}, "in": {}, "on": {},
	"to": {}, "for": {}, "at": {}, "by": {}, "with": {}, "from": {},
	"feat": {}, "ft": {}, "featuring": {}, "vs": {}, "vol": {}, "volume": {},
	"pt": {}, "part": {}, "disc": {}, "disk": {}, "cd": {}, "ep": {}, "lp": {},
}

var relevanceReleaseTags = map[string]struct{}{
	"flac": {}, "mp3": {}, "opus": {}, "ogg": {}, "aac": {}, "m4a": {},
	"alac": {}, "wav": {}, "aiff": {}, "aif": {}, "dsd": {}, "dsf": {},
	"24bit": {}, "16bit": {}, "bit": {}, "khz": {}, "hz": {},
	"44": {}, "48": {}, "88": {}, "96": {}, "192": {},
	"320": {}, "320kbps": {}, "256": {}, "256kbps": {}, "192kbps": {}, "128": {}, "kbps": {},
	"v0": {}, "v2": {}, "cbr": {}, "vbr": {}, "lossless": {},
	"web": {}, "webdl": {}, "cdrip": {}, "vinyl": {}, "sacd": {}, "dvd": {}, "bluray": {},
	"remaster": {}, "remastered": {}, "deluxe": {}, "edition": {}, "expanded": {},
	"anniversary": {}, "super": {}, "bonus": {}, "explicit": {}, "clean": {},
	"reissue": {}, "rip": {}, "hires": {}, "mqa": {},
	"hdtracks": {}, "qobuz": {}, "tidal": {}, "deezer": {}, "spotify": {}, "itunes": {}, "bandcamp": {},
}

var collectionPhrases = []string{
	"discography", "discografia", "complete", "anthology", "collection",
	"greatest hits", "best of", "essentials", "box set", "boxset",
	"studio albums", "albums collection", "singles collection",
}

// EvaluateCandidateRelevance applies a strict pure-Go relevance gate and tier
// scorer comparing a torrent's release title against target TrackMeta.
func EvaluateCandidateRelevance(track metadata.TrackMeta, candidateTitle string) RelevanceEvaluation {
	rawArtist := strings.TrimSpace(track.ArtistName)
	rawAlbum := strings.TrimSpace(cleanTorznabAlbumTerm(track.AlbumTitle))
	rawTitle := strings.TrimSpace(track.Title)

	if rawArtist == "" && rawAlbum == "" && rawTitle == "" {
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevancePartialArtist,
			Score:    50,
			Reason:   "no track metadata filter specified",
		}
	}

	// Preserve any years or release-tag words that literally appear in the requested metadata.
	queryRawTokens := make(map[string]bool)
	preserveYears := make(map[string]bool)
	for _, field := range []string{rawArtist, rawAlbum, rawTitle} {
		for _, tok := range strings.Fields(normalizeText(field)) {
			queryRawTokens[tok] = true
			if isFourDigitYear(tok) {
				preserveYears[tok] = true
			}
		}
	}

	candNorm, candTokens := cleanRelevanceText(candidateTitle, preserveYears, queryRawTokens)
	if candNorm == "" || len(candTokens) == 0 {
		return RelevanceEvaluation{
			Accepted: false,
			Tier:     RelevanceRejected,
			Score:    0,
			Reason:   "empty candidate title",
		}
	}
	candSet := toTokenSet(candTokens)

	artistNorm, artistAll := cleanRelevanceText(rawArtist, preserveYears, queryRawTokens)
	artistMeaningful := filterMeaningfulTokens(artistAll)

	albumNorm, albumAll := cleanRelevanceText(rawAlbum, preserveYears, queryRawTokens)
	albumMeaningful := filterMeaningfulTokens(albumAll)

	titleNorm, titleAll := cleanRelevanceText(rawTitle, preserveYears, queryRawTokens)
	titleMeaningful := filterMeaningfulTokens(titleAll)

	// 1. Artist match check (strict whole-token / phrase match).
	hasArtist := false
	artistExact := false
	if artistNorm != "" && len(artistMeaningful) > 0 {
		artistPhrase := containsWholePhrase(candNorm, artistNorm)
		matchedArtist := countMatchingTokens(artistMeaningful, candSet)
		if artistPhrase || matchedArtist == len(artistMeaningful) {
			hasArtist = true
			artistExact = true
		} else if len(artistMeaningful) >= 3 && matchedArtist >= 2 && float64(matchedArtist)/float64(len(artistMeaningful)) >= 0.6 {
			hasArtist = true
		}
	}

	// 2. Album match check.
	hasAlbum := false
	if albumNorm != "" && len(albumMeaningful) > 0 {
		albumPhrase := containsWholePhrase(candNorm, albumNorm)
		matchedAlbum := countMatchingTokens(albumMeaningful, candSet)
		if albumPhrase || matchedAlbum == len(albumMeaningful) {
			hasAlbum = true
		} else if len(albumMeaningful) >= 3 && float64(matchedAlbum)/float64(len(albumMeaningful)) >= 0.75 {
			hasAlbum = true
		}
	}

	// 3. Track title match check.
	hasTitle := false
	if titleNorm != "" && len(titleMeaningful) > 0 {
		titlePhrase := containsWholePhrase(candNorm, titleNorm)
		matchedTitle := countMatchingTokens(titleMeaningful, candSet)
		if titlePhrase || (len(titleMeaningful) >= 2 && matchedTitle == len(titleMeaningful)) {
			hasTitle = true
		} else if len(titleMeaningful) >= 3 && float64(matchedTitle)/float64(len(titleMeaningful)) >= 0.75 {
			hasTitle = true
		}
	}

	// 4. Collection / discography check (check original normalized text before tag stripping).
	rawCandNorm := normalizeText(candidateTitle)
	isCollection := false
	for _, kw := range collectionPhrases {
		if containsWholePhrase(rawCandNorm, kw) {
			isCollection = true
			break
		}
	}

	// 5. Compilation / soundtrack exception when artist doesn't match directly:
	// allow explicit album title match (multi-word or distinctive >= 8 chars) or exact multi-word track title match.
	isCompilationMatch := false
	if !hasArtist {
		if rawArtist == "" {
			isCompilationMatch = hasAlbum || hasTitle
		} else {
			distinctiveAlbum := hasAlbum && (len(albumMeaningful) >= 2 || len(albumNorm) >= 8)
			multiWordTitle := hasTitle && len(titleMeaningful) >= 2
			isCompilationMatch = distinctiveAlbum || multiWordTitle
		}
	}

	// Hard relevance gate: discard completely unrelated releases.
	if !hasArtist && !isCompilationMatch {
		return RelevanceEvaluation{
			Accepted: false,
			Tier:     RelevanceRejected,
			Score:    0,
			Reason:   fmt.Sprintf("unrelated release %q (no match for artist %q, album %q, or track %q)", candidateTitle, rawArtist, rawAlbum, rawTitle),
		}
	}

	// Tier assignment for surviving candidates.
	if hasArtist && hasAlbum && hasTitle {
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevanceExactAlbumTrack,
			Score:    98,
			Reason:   "exact artist + album + track match",
		}
	}
	if hasArtist && hasTitle {
		score := 96
		if !artistExact {
			score = 92
		}
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevanceExactAlbumTrack,
			Score:    score,
			Reason:   "exact artist + track match",
		}
	}
	if hasArtist && hasAlbum {
		score := 94
		if !artistExact {
			score = 90
		}
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevanceExactAlbumTrack,
			Score:    score,
			Reason:   "exact artist + album match",
		}
	}
	if hasArtist && isCollection {
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevanceArtistCollection,
			Score:    72,
			Reason:   "artist discography/collection match",
		}
	}
	if !hasArtist && isCompilationMatch {
		reason := "compilation/soundtrack track match"
		if hasAlbum {
			reason = "compilation/soundtrack album match"
		}
		return RelevanceEvaluation{
			Accepted: true,
			Tier:     RelevanceArtistCollection,
			Score:    68,
			Reason:   reason,
		}
	}

	return RelevanceEvaluation{
		Accepted: true,
		Tier:     RelevancePartialArtist,
		Score:    45,
		Reason:   "artist-only match",
	}
}

func cleanRelevanceText(raw string, preserveYears, queryRawTokens map[string]bool) (string, []string) {
	norm := normalizeText(raw)
	if norm == "" {
		return "", nil
	}
	fields := strings.Fields(norm)
	kept := make([]string, 0, len(fields))
	for _, tok := range fields {
		if !queryRawTokens[tok] {
			if _, isTag := relevanceReleaseTags[tok]; isTag {
				continue
			}
			if isFourDigitYear(tok) && !preserveYears[tok] {
				continue
			}
		}
		kept = append(kept, tok)
	}
	if len(kept) == 0 {
		// Fall back to raw normalized tokens if everything was stripped.
		return norm, fields
	}
	return strings.Join(kept, " "), kept
}

func filterMeaningfulTokens(tokens []string) []string {
	if len(tokens) == 0 {
		return nil
	}
	out := make([]string, 0, len(tokens))
	seen := make(map[string]struct{}, len(tokens))
	for _, tok := range tokens {
		if _, isStop := relevanceStopWords[tok]; isStop {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}
	if len(out) == 0 {
		// Preserve original tokens for stop-word-only names (e.g., "The The").
		for _, tok := range tokens {
			if _, dup := seen[tok]; dup {
				continue
			}
			seen[tok] = struct{}{}
			out = append(out, tok)
		}
	}
	return out
}

func toTokenSet(tokens []string) map[string]struct{} {
	set := make(map[string]struct{}, len(tokens))
	for _, tok := range tokens {
		set[tok] = struct{}{}
	}
	return set
}

func countMatchingTokens(needles []string, haystack map[string]struct{}) int {
	n := 0
	for _, tok := range needles {
		if _, ok := haystack[tok]; ok {
			n++
		}
	}
	return n
}

func containsWholePhrase(haystack, phrase string) bool {
	if haystack == "" || phrase == "" {
		return false
	}
	return strings.Contains(" "+haystack+" ", " "+phrase+" ")
}

func isFourDigitYear(tok string) bool {
	if len(tok) != 4 {
		return false
	}
	if (tok[0] != '1' || tok[1] != '9') && (tok[0] != '2' || tok[1] != '0') {
		return false
	}
	return tok[2] >= '0' && tok[2] <= '9' && tok[3] >= '0' && tok[3] <= '9'
}
