package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// ArchiveResolver queries Core M20/M20.1's archive.org provider and maps audio
// files to the requested track. It never talks to archive.org directly and
// never receives an upstream URL; opening goes through Core's loopback proxy.
type ArchiveResolver struct {
	bridge ArchiveBridge
}

func NewArchiveResolver(bridge ArchiveBridge) *ArchiveResolver {
	return &ArchiveResolver{bridge: bridge}
}

func (a *ArchiveResolver) ID() string    { return "archive_org" }
func (a *ArchiveResolver) Kind() string  { return ProviderKindArchive }
func (a *ArchiveResolver) Name() string  { return "Internet Archive" }
func (a *ArchiveResolver) Priority() int { return 40 }

func (a *ArchiveResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) ([]StreamCandidate, error) {
	if a == nil || a.bridge == nil || !a.bridge.SupportsArchive() {
		// Older daemons are a normal capability gap, not a provider error.
		return nil, nil
	}
	items, err := a.searchItems(ctx, track)
	if err != nil {
		return nil, err
	}
	type scored struct {
		cand  StreamCandidate
		score float64
	}
	scoredCandidates := make([]scored, 0)
	for _, itemSummary := range items {
		if itemSummary.GetRestricted() || itemSummary.GetDark() {
			continue
		}
		itemResp, ierr := a.bridge.GetArchiveItem(ctx, itemSummary.GetIdentifier())
		if ierr != nil {
			continue
		}
		if itemResp.GetItem().GetRestricted() || itemResp.GetItem().GetDark() {
			continue
		}
		for _, f := range itemResp.GetFiles() {
			if !isArchiveAudioFile(f.GetName(), f.GetFormat(), f.GetMimeType()) || f.GetPrivate() || f.GetRestricted() {
				continue
			}
			score := archiveFileMatchScore(track, f)
			if score <= 0 {
				continue
			}
			scoredCandidates = append(scoredCandidates, scored{cand: StreamCandidate{
				CandidateID:       "archive:" + itemResp.GetItem().GetIdentifier() + ":" + url.PathEscape(f.GetName()),
				Tier:              TierExternal,
				AvailabilityTier:  "tier-4",
				SourceLabel:       "Internet Archive",
				ProviderID:        "archive_org",
				ProviderKind:      ProviderKindArchive,
				ProviderName:      "Internet Archive",
				ProviderPriority:  40,
				Delivery:          DeliveryArchive,
				ReleaseTitle:      itemResp.GetItem().GetTitle(),
				FileName:          f.GetName(),
				MimeType:          f.GetMimeType(),
				Codec:             archiveCodec(f.GetFormat(), f.GetName()),
				SizeBytes:         f.GetSizeBytes(),
				Complete:          f.GetSeedable(),
				ArchiveIdentifier: itemResp.GetItem().GetIdentifier(),
				ArchiveFileName:   f.GetName(),
				ArchiveTransport:  "http_file",
				ArchiveSeedable:   f.GetSeedable(),
			}, score: score})
		}
	}
	sort.SliceStable(scoredCandidates, func(i, j int) bool { return scoredCandidates[i].score > scoredCandidates[j].score })
	out := make([]StreamCandidate, 0, len(scoredCandidates))
	for _, sc := range scoredCandidates {
		out = append(out, sc.cand)
		if len(out) >= 6 {
			break
		}
	}
	return out, nil
}

// searchItems uses fielded archive queries instead of a raw artist+title blob.
// The album title query is the highest-recall path; track title and raw
// artist/album text are fallbacks for items whose metadata differs.
func (a *ArchiveResolver) searchItems(ctx context.Context, track metadata.TrackMeta) ([]*pbv1.ArchiveSearchItem, error) {
	queries := archiveSearchQueries(track)
	if len(queries) == 0 {
		return nil, errors.New("archive: empty track query")
	}
	seen := map[string]bool{}
	out := make([]*pbv1.ArchiveSearchItem, 0)
	var lastErr error
	for _, query := range queries {
		page, err := a.bridge.SearchArchive(ctx, &pbv1.SearchArchiveRequest{Query: query, Limit: 8})
		if err != nil {
			if status.Code(err) == codes.FailedPrecondition {
				return nil, nil
			}
			lastErr = err
			continue
		}
		for _, item := range page.GetItems() {
			if item == nil || item.GetIdentifier() == "" || seen[item.GetIdentifier()] {
				continue
			}
			seen[item.GetIdentifier()] = true
			out = append(out, item)
		}
		if len(out) >= 12 {
			break
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, fmt.Errorf("archive search: %w", lastErr)
	}
	return out, nil
}

func archiveSearchQueries(track metadata.TrackMeta) []string {
	album := strings.TrimSpace(track.AlbumTitle)
	artist := strings.TrimSpace(track.ArtistName)
	title := strings.TrimSpace(track.Title)
	var out []string
	add := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		for _, existing := range out {
			if existing == q {
				return
			}
		}
		out = append(out, q)
	}
	if album != "" {
		add(`title:"` + archiveQueryQuote(album) + `" AND mediatype:audio`)
		if artist != "" {
			add(`title:"` + archiveQueryQuote(album) + `" AND mediatype:audio AND creator:"` + archiveQueryQuote(artist) + `"`)
		}
		add(`title:"` + archiveQueryQuote(album) + `"`)
	}
	if title != "" {
		if artist != "" {
			add(`title:"` + archiveQueryQuote(title) + `" AND mediatype:audio AND creator:"` + archiveQueryQuote(artist) + `"`)
		}
		add(`title:"` + archiveQueryQuote(title) + `" AND mediatype:audio`)
	}
	if artist != "" && album != "" {
		add(artist + " " + album)
	}
	if artist != "" && title != "" {
		add(artist + " " + title)
	}
	if title != "" {
		add(title)
	}
	return out
}

func archiveQueryQuote(raw string) string {
	return strings.ReplaceAll(raw, `"`, ` `)
}

func archiveFileMatchScore(track metadata.TrackMeta, f *pbv1.ArchiveFile) float64 {
	title := normalizeArchiveToken(track.Title)
	if title == "" {
		return 0
	}
	fileTitle := normalizeArchiveToken(f.GetTitle())
	fileName := normalizeArchiveToken(strings.TrimSuffix(path.Base(f.GetName()), path.Ext(f.GetName())))

	titleScore := archiveTitleScore(title, fileTitle, fileName)
	if titleScore == 0 {
		return 0
	}
	if !archiveArtistCompatible(track.ArtistName, f.GetArtist(), fileTitle+" "+fileName) {
		return 0
	}
	durationScore, durationOK := archiveDurationScore(track.DurationMS, int64(f.GetDurationMs()))
	if !durationOK {
		return 0
	}

	score := titleScore + durationScore
	album := normalizeArchiveToken(track.AlbumTitle)
	fileAlbum := normalizeArchiveToken(f.GetAlbum())
	if album != "" && fileAlbum != "" && archiveTokenOverlap(album, fileAlbum) {
		score += 20
	}
	artist := normalizeArchiveToken(track.ArtistName)
	fileArtist := normalizeArchiveToken(f.GetArtist())
	if artist != "" && fileArtist != "" && archiveTokenOverlap(artist, fileArtist) {
		score += 15
	}
	return score
}

// archiveTitleScore requires a real title/filename match. Album or duration
// agreement alone must never admit a candidate: a same-named album by another
// artist is a common false positive.
func archiveTitleScore(title, fileTitle, fileName string) float64 {
	switch {
	case fileTitle != "" && fileTitle == title:
		return 100
	case fileName != "" && fileName == title:
		return 90
	case fileTitle != "" && archiveTokensContain(fileTitle, title):
		return 75
	case fileName != "" && archiveTokensContain(fileName, title):
		return 65
	default:
		return 0
	}
}

func archiveArtistCompatible(want, got, haystack string) bool {
	want = normalizeArchiveToken(want)
	got = normalizeArchiveToken(got)
	if want == "" || got == "" {
		return true
	}
	if got == "various artists" || got == "va" || got == "v a" {
		return true
	}
	if archiveTokenOverlap(want, got) {
		return true
	}
	// Compilation files often carry only the track artist in the file name.
	return archiveTokensContain(haystack, want)
}

// archiveDurationScore rejects recordings whose lengths are too different when
// both sides are known. Unknown durations are allowed only after title/artist
// agreement.
func archiveDurationScore(want, got int64) (float64, bool) {
	if want <= 0 || got <= 0 {
		return 0, true
	}
	delta := want - got
	if delta < 0 {
		delta = -delta
	}
	tolerance := int64(10000)
	if pct := want / 20; pct > tolerance {
		tolerance = pct // 5%
	}
	if tolerance > 15000 {
		tolerance = 15000
	}
	if delta > tolerance {
		return 0, false
	}
	if delta <= 3000 {
		return 40, true
	}
	if delta <= tolerance {
		return 15, true
	}
	return 0, false
}

func archiveTokensContain(haystack, needle string) bool {
	have := archiveTokenSet(haystack)
	if len(have) == 0 {
		return false
	}
	for token := range archiveTokenSet(needle) {
		if _, ok := have[token]; !ok {
			return false
		}
	}
	return true
}

func archiveTokenOverlap(a, b string) bool {
	as := archiveTokenSet(a)
	for token := range archiveTokenSet(b) {
		if _, ok := as[token]; ok {
			return true
		}
	}
	return false
}

func archiveTokenSet(raw string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, token := range strings.Fields(normalizeArchiveToken(raw)) {
		if len(token) > 1 {
			out[token] = struct{}{}
		}
	}
	return out
}

func isArchiveAudioFile(name, format, mime string) bool {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".flac", ".mp3", ".ogg", ".opus", ".m4a", ".aac", ".wav", ".alac", ".aiff", ".aif", ".wv", ".ape":
		return true
	}
	f := strings.ToLower(format + " " + mime)
	return strings.Contains(f, "flac") || strings.Contains(f, "mp3") || strings.Contains(f, "ogg") ||
		strings.Contains(f, "opus") || strings.Contains(f, "wav") || strings.Contains(f, "mpeg")
}

func archiveCodec(format, name string) string {
	raw := strings.ToLower(format)
	ext := strings.ToLower(path.Ext(name))
	switch {
	case strings.Contains(raw, "flac") || ext == ".flac":
		return "flac"
	case strings.Contains(raw, "mp3") || ext == ".mp3":
		return "mp3"
	case strings.Contains(raw, "opus") || ext == ".opus":
		return "opus"
	case strings.Contains(raw, "ogg") || strings.Contains(raw, "vorbis") || ext == ".ogg":
		return "vorbis"
	case strings.Contains(raw, "wav") || ext == ".wav":
		return "pcm"
	default:
		return ""
	}
}

// archiveFoldChain folds diacritics the same way normalizeText does: NFD,
// strip combining marks, NFC. UI M92 shares the chain so single-track and
// album-level Archive matching agree on accented and non-ASCII titles.
var archiveFoldChain = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

func foldArchiveDiacritics(raw string) string {
	folded, _, err := transform.String(archiveFoldChain, raw)
	if err != nil {
		return raw
	}
	return folded
}

// normalizeArchiveToken lowercases, NFD-folds diacritics ("Coração" ->
// "coracao") and keeps letters/digits, replacing every other rune with a
// single space. Non-Latin scripts survive as letters instead of being
// destroyed like the pre-M92 ASCII-only filter did.
func normalizeArchiveToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	folded := strings.ToLower(foldArchiveDiacritics(trimmed))
	var b strings.Builder
	lastSpace := false
	for _, r := range folded {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func nonEmpty(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func archiveTransportPB(raw string) pbv1.ArchiveTransportKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "torrent":
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_TORRENT
	case "http_zip":
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_HTTP_ZIP
	default:
		return pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_HTTP_FILE
	}
}

func isLoopbackHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}
