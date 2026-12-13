package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const providerLRCLIB = "lrclib"

var (
	lrcTimestampRe = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)
	lrcOffsetRe    = regexp.MustCompile(`(?i)^\[offset:\s*([+-]?\d+)\s*\]$`)
	lrcMetaTagRe   = regexp.MustCompile(`^\[[a-zA-Z]+:.*\]$`)
)

// Lyrics lookup outcomes are typed (UI Milestone 81) so the application layer
// can answer with stable error codes instead of parsing English messages.
var (
	// ErrLyricsNotFound means the provider searched successfully but has no
	// lyrics for the requested recording.
	ErrLyricsNotFound = errors.New("lyrics not found")
	// ErrLyricsProviderDisabled means lyrics lookup is turned off in settings.
	ErrLyricsProviderDisabled = errors.New("LRCLIB lyrics provider is disabled")
	// ErrLyricsUnavailable means the provider could not be reached or answered
	// with an unusable payload (offline, timeout, HTTP error, malformed body).
	ErrLyricsUnavailable = errors.New("lyrics service unavailable")
)

// LRCLIBClient fetches synced (.lrc) and plain lyrics from LRCLIB and caches permanently in SQLite.
type LRCLIBClient struct {
	baseURL string
	http    *RateLimitedHTTPClient
	cache   *library.MetadataCache
}

// NewLRCLIBClient constructs an LRCLIB client with injectable base URL.
func NewLRCLIBClient(baseURL string, httpClient *RateLimitedHTTPClient, cache *library.MetadataCache) *LRCLIBClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultEndpoints().LRCLIB
	}
	return &LRCLIBClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    httpClient,
		cache:   cache,
	}
}

// GetLyrics fetches lyrics by (artist, track, album, duration) and permanently caches the result.
func (l *LRCLIBClient) GetLyrics(ctx context.Context, query LyricsQuery) (*LyricsData, error) {
	artist := strings.TrimSpace(query.ArtistName)
	track := strings.TrimSpace(query.TrackName)
	album := strings.TrimSpace(query.AlbumName)
	if artist == "" || track == "" {
		return nil, errors.New("artist_name and track_name are required for lyrics lookup")
	}

	cacheKey := lrclibCacheKey(query)
	if l.cache != nil {
		if entry, found, err := l.cache.Get(ctx, cacheKey); err == nil && found {
			var cached LyricsData
			if err := json.Unmarshal([]byte(entry.PayloadJSON), &cached); err == nil {
				return &cached, nil
			}
		}
	}

	if l.http == nil {
		return nil, fmt.Errorf("%w: http client is nil", ErrLyricsUnavailable)
	}

	params := url.Values{}
	params.Set("artist_name", artist)
	params.Set("track_name", track)
	if album != "" {
		params.Set("album_name", album)
	}
	if query.DurationSec > 0 {
		params.Set("duration", strconv.Itoa(query.DurationSec))
	}

	getURL := fmt.Sprintf("%s/get?%s", l.baseURL, params.Encode())
	resp, err := l.http.Get(ctx, getURL, RequestOptions{Accept: "application/json"})
	var record lrclibRecord

	if err == nil {
		if unmarshalErr := json.Unmarshal(resp.Body, &record); unmarshalErr != nil {
			return nil, fmt.Errorf("%w: parse lrclib /get response: %v", ErrLyricsUnavailable, unmarshalErr)
		}
	} else {
		var statusErr *HTTPStatusError
		if !errors.As(err, &statusErr) || statusErr.StatusCode != 404 {
			return nil, fmt.Errorf("%w: %v", ErrLyricsUnavailable, err)
		}
		// Fallback to /search when exact /get returns 404.
		searchParams := url.Values{}
		searchParams.Set("artist_name", artist)
		searchParams.Set("track_name", track)
		searchURL := fmt.Sprintf("%s/search?%s", l.baseURL, searchParams.Encode())
		sResp, sErr := l.http.Get(ctx, searchURL, RequestOptions{Accept: "application/json"})
		if sErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrLyricsUnavailable, sErr)
		}
		var matches []lrclibRecord
		if unmarshalErr := json.Unmarshal(sResp.Body, &matches); unmarshalErr != nil {
			return nil, fmt.Errorf("%w: parse lrclib /search response: %v", ErrLyricsUnavailable, unmarshalErr)
		}
		if len(matches) == 0 {
			return nil, ErrLyricsNotFound
		}
		record = pickBestLRCLIBRecord(matches)
	}

	data := &LyricsData{
		RecordingMBID:  strings.TrimSpace(query.RecordingMBID),
		ArtistName:     artist,
		TrackName:      track,
		SyncedLines:    ParseLRC(record.SyncedLyrics),
		PlainText:      strings.TrimSpace(record.PlainLyrics),
		IsInstrumental: record.Instrumental,
	}

	if l.cache != nil {
		if encoded, err := json.Marshal(data); err == nil {
			// Permanent cache (ttl = 0) per SPEC.md §3.1.
			_ = l.cache.Set(ctx, library.CacheEntry{
				Key:         cacheKey,
				Provider:    providerLRCLIB,
				EntityType:  "lyrics",
				PayloadJSON: string(encoded),
			}, 0)
		}
	}

	return data, nil
}

// ParseLRC parses standard LRC synced lyrics ([mm:ss.xx] or [mm:ss.xxx]) into sorted LyricLines.
//
// A file-level [offset:+/-ms] tag shifts every timestamp no matter where it
// appears in the file (standard LRC semantics). Timestamped lines whose text is
// empty are preserved as gap markers; the UI never highlights them but uses
// their timestamps to know when a sung line ends. Non-timestamped lines and
// [ar:]/[ti:]/[al:]/[by:] metadata tags are ignored.
func ParseLRC(raw string) []LyricLine {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")

	// The offset is file-wide: collect it before parsing any timestamp so a tag
	// placed after the lyrics still shifts them (UI Milestone 81 fix).
	var offsetMS int64
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := lrcOffsetRe.FindStringSubmatch(trimmed); len(m) == 2 {
			if parsedOffset, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				offsetMS = parsedOffset
			}
		}
	}

	parsed := make([]LyricLine, 0, len(lines))

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if lrcOffsetRe.MatchString(trimmed) {
			continue
		}

		matches := lrcTimestampRe.FindAllStringSubmatch(trimmed, -1)
		if len(matches) == 0 {
			if lrcMetaTagRe.MatchString(trimmed) {
				continue
			}
			continue
		}

		text := strings.TrimSpace(lrcTimestampRe.ReplaceAllString(trimmed, ""))
		for _, m := range matches {
			mins, err1 := strconv.ParseInt(m[1], 10, 64)
			secs, err2 := strconv.ParseInt(m[2], 10, 64)
			if err1 != nil || err2 != nil {
				continue
			}
			var fracMS int64
			if frac := m[3]; frac != "" {
				switch len(frac) {
				case 1:
					v, _ := strconv.ParseInt(frac, 10, 64)
					fracMS = v * 100
				case 2:
					v, _ := strconv.ParseInt(frac, 10, 64)
					fracMS = v * 10
				default:
					v, _ := strconv.ParseInt(frac[:3], 10, 64)
					fracMS = v
				}
			}
			ts := mins*60_000 + secs*1_000 + fracMS + offsetMS
			if ts < 0 {
				ts = 0
			}
			parsed = append(parsed, LyricLine{
				TimestampMS: ts,
				Text:        text,
			})
		}
	}

	sort.SliceStable(parsed, func(i, j int) bool {
		return parsed[i].TimestampMS < parsed[j].TimestampMS
	})

	return parsed
}

func lrclibCacheKey(q LyricsQuery) string {
	if mbid := strings.TrimSpace(q.RecordingMBID); mbid != "" {
		return "lrclib:mbid:" + strings.ToLower(mbid)
	}
	return fmt.Sprintf("lrclib:track:%s|%s|%s",
		strings.ToLower(strings.TrimSpace(q.ArtistName)),
		strings.ToLower(strings.TrimSpace(q.TrackName)),
		strings.ToLower(strings.TrimSpace(q.AlbumName)),
	)
}

func pickBestLRCLIBRecord(records []lrclibRecord) lrclibRecord {
	for _, r := range records {
		if strings.TrimSpace(r.SyncedLyrics) != "" {
			return r
		}
	}
	return records[0]
}

type lrclibRecord struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}
