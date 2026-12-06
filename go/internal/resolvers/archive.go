package resolvers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"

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
	score := 0.0
	if fileTitle != "" && fileTitle == title {
		score += 100
	} else if strings.Contains(fileTitle, title) || strings.Contains(title, fileTitle) {
		score += 60
	}
	if fileName == title {
		score += 90
	} else if strings.Contains(fileName, title) {
		score += 45
	}
	album := normalizeArchiveToken(track.AlbumTitle)
	if album != "" && strings.Contains(normalizeArchiveToken(f.GetAlbum()), album) {
		score += 20
	}
	artist := normalizeArchiveToken(firstNonEmptyString(track.ArtistName))
	if artist != "" && strings.Contains(normalizeArchiveToken(f.GetArtist()), artist) {
		score += 15
	}
	if score > 0 && track.DurationMS > 0 && f.GetDurationMs() > 0 {
		delta := track.DurationMS - int64(f.GetDurationMs())
		if delta < 0 {
			delta = -delta
		}
		if delta <= 3000 {
			score += 40
		} else if delta <= 10000 {
			score += 15
		}
	}
	return score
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

func normalizeArchiveToken(raw string) string {
	var b strings.Builder
	lastSpace := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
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
