package resolvers

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	defaultTorznabTimeout  = 8 * time.Second
	maxTorznabBodyBytes    = 4 << 20 // 4 MiB
	defaultTorznabMusicCat = "3000,3040"
)

type torznabRSS struct {
	XMLName xml.Name       `xml:"rss"`
	Channel torznabChannel `xml:"channel"`
}

type torznabChannel struct {
	Title string        `xml:"title"`
	Items []torznabItem `xml:"item"`
}

type torznabItem struct {
	Title      string           `xml:"title"`
	Link       string           `xml:"link"`
	GUID       string           `xml:"guid"`
	Size       string           `xml:"size"`
	Category   []string         `xml:"category"`
	Enclosure  torznabEnclosure `xml:"enclosure"`
	Attrs      []torznabAttr    `xml:"attr"`
	OtherAttrs []torznabAttr    `xml:"http://torznab.com/schemas/2015/feed attr"`
}

type torznabEnclosure struct {
	URL    string `xml:"url,attr"`
	Length string `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type torznabAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type torznabErrorXML struct {
	XMLName     xml.Name `xml:"error"`
	Code        string   `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

// TorznabResolver queries a user-configured Torznab XML endpoint (Jackett / Prowlarr).
type TorznabResolver struct {
	record     library.TorznabIndexerRecord
	httpClient *http.Client
	userAgent  string
}

// NewTorznabResolver constructs a native Go encoding/xml Torznab resolver.
func NewTorznabResolver(rec library.TorznabIndexerRecord, httpClient *http.Client, userAgent string) *TorznabResolver {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTorznabTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgentBase
	}
	return &TorznabResolver{
		record:     rec,
		httpClient: httpClient,
		userAgent:  userAgent,
	}
}

func (r *TorznabResolver) ID() string    { return r.record.ID }
func (r *TorznabResolver) Kind() string  { return ProviderKindTorznab }
func (r *TorznabResolver) Name() string  { return r.record.Name }
func (r *TorznabResolver) Priority() int { return r.record.PriorityOrder }

// Resolve queries ?t=music&artist=...&album=...&q=... (categories 3000/3040) on the Torznab indexer.
func (r *TorznabResolver) Resolve(ctx context.Context, track metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	baseURL, err := validateHTTPURL(r.record.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("torznab %q invalid base URL: %w", r.record.Name, err)
	}

	cats := strings.TrimSpace(r.record.Categories)
	if cats == "" {
		cats = defaultTorznabMusicCat
	}

	musicParams := url.Values{}
	musicParams.Set("t", "music")
	musicParams.Set("cat", cats)
	if r.record.APIKey != "" {
		musicParams.Set("apikey", r.record.APIKey)
	}
	if artist := strings.TrimSpace(track.ArtistName); artist != "" {
		musicParams.Set("artist", artist)
	}
	if album := strings.TrimSpace(track.AlbumTitle); album != "" {
		musicParams.Set("album", album)
	}
	q := strings.TrimSpace(track.Title)
	if q == "" {
		q = buildTrackQueryString(track)
	}
	if q != "" {
		musicParams.Set("q", q)
	}

	candidates, errCode, err := r.executeQuery(ctx, baseURL, musicParams)
	if err == nil && len(candidates) > 0 {
		return candidates, nil
	}

	// Fallback to standard t=search when an indexer does not support t=music (code 202)
	// or returned zero results for structured music parameters.
	if (err == nil && len(candidates) == 0) || errCode == "202" {
		fallbackQ := buildTrackQueryString(track)
		if fallbackQ != "" {
			searchParams := url.Values{}
			searchParams.Set("t", "search")
			searchParams.Set("cat", cats)
			if r.record.APIKey != "" {
				searchParams.Set("apikey", r.record.APIKey)
			}
			searchParams.Set("q", fallbackQ)
			if fbCandidates, _, fbErr := r.executeQuery(ctx, baseURL, searchParams); fbErr == nil {
				return fbCandidates, nil
			} else if err == nil {
				return nil, fbErr
			}
		}
	}

	return candidates, err
}

func (r *TorznabResolver) executeQuery(ctx context.Context, baseURL *url.URL, params url.Values) ([]StreamCandidate, string, error) {
	u := *baseURL
	merged := u.Query()
	for k, vals := range params {
		if len(vals) > 0 {
			merged.Set(k, vals[0])
		}
	}
	u.RawQuery = merged.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("build torznab request: %w", err)
	}
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml")
	req.Header.Set("User-Agent", r.userAgent)

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("torznab %s request failed: %w", r.record.Name, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("torznab %s returned HTTP %d", r.record.Name, resp.StatusCode)
	}

	body, err := readBoundedBody(resp.Body, maxTorznabBodyBytes)
	if err != nil {
		return nil, "", fmt.Errorf("read torznab %s response: %w", r.record.Name, err)
	}

	var apiErr torznabErrorXML
	if xml.Unmarshal(body, &apiErr) == nil && apiErr.XMLName.Local == "error" && (apiErr.Code != "" || apiErr.Description != "") {
		return nil, apiErr.Code, fmt.Errorf("torznab %s error %s: %s", r.record.Name, apiErr.Code, apiErr.Description)
	}

	var feed torznabRSS
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, "", fmt.Errorf("parse torznab %s xml: %w", r.record.Name, err)
	}

	candidates := make([]StreamCandidate, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		if cand, ok := r.itemToCandidate(item); ok {
			candidates = append(candidates, cand)
		}
	}
	return candidates, "", nil
}

func (r *TorznabResolver) itemToCandidate(item torznabItem) (StreamCandidate, bool) {
	attrs := make(map[string]string)
	for _, a := range append(append([]torznabAttr(nil), item.Attrs...), item.OtherAttrs...) {
		k := strings.ToLower(strings.TrimSpace(a.Name))
		if k != "" {
			if _, exists := attrs[k]; !exists || k == "magneturl" || k == "infohash" {
				attrs[k] = strings.TrimSpace(a.Value)
			}
		}
	}

	magnet := attrs["magneturl"]
	if magnet == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.Link)), "magnet:?") {
		magnet = strings.TrimSpace(item.Link)
	}
	if magnet == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(item.Enclosure.URL)), "magnet:?") {
		magnet = strings.TrimSpace(item.Enclosure.URL)
	}

	infoHash := normalizeInfoHash(attrs["infohash"])
	if infoHash == "" && magnet != "" {
		infoHash = extractInfoHashFromMagnet(magnet)
	}
	if infoHash == "" && magnet == "" {
		return StreamCandidate{}, false
	}

	trackers := collectTrackers(nil, nil, magnet)
	if magnet == "" && infoHash != "" {
		magnet = buildMagnetURI(infoHash, item.Title, trackers)
	}

	seeders, _ := strconv.Atoi(attrs["seeders"])
	peers, _ := strconv.Atoi(attrs["peers"])
	leechers, _ := strconv.Atoi(attrs["leechers"])
	if leechers == 0 && peers > seeders {
		leechers = peers - seeders
	}
	if peers < seeders+leechers {
		peers = seeders + leechers
	}

	sizeBytes := parseUint64Attr(firstNonEmpty(attrs["size"], item.Size, item.Enclosure.Length))
	codec, bitrate := inferCodecAndBitrateFromText(strings.TrimSpace(item.Title + " " + attrs["codec"] + " " + attrs["format"]))
	if codec == "" && (attrs["category"] == "3040" || sliceContains(item.Category, "3040")) {
		codec = "FLAC"
	}

	cand := StreamCandidate{
		Tier:             TierExternal,
		AvailabilityTier: metadata.AvailabilityExternal,
		SourceLabel:      "Torznab Indexer",
		ProviderID:       r.record.ID,
		ProviderKind:     ProviderKindTorznab,
		ProviderName:     r.record.Name,
		ProviderPriority: r.record.PriorityOrder,
		Visibility:       "PUBLIC_OPEN",
		InfoHash:         infoHash,
		MagnetURI:        magnet,
		Trackers:         trackers,
		ReleaseTitle:     strings.TrimSpace(item.Title),
		Codec:            codec,
		BitrateKbps:      bitrate,
		SizeBytes:        sizeBytes,
		Seeders:          max(0, seeders),
		Leechers:         max(0, leechers),
		ActivePeers:      max(0, peers),
		RequiresInspect:  true,
	}
	cand.CandidateID = buildExternalCandidateID(cand)
	return cand, true
}

func parseUint64Attr(s string) uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func sliceContains(items []string, target string) bool {
	for _, it := range items {
		if strings.TrimSpace(it) == target {
			return true
		}
	}
	return false
}
