package resolvers

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

const (
	defaultHTTPAddonTimeout = 8 * time.Second
	maxHTTPAddonBodyBytes   = 2 << 20 // 2 MiB
)

func defaultUserAgent() string {
	return metadata.DefaultUserAgent(version.Release())
}

var (
	reBTIHHex  = regexp.MustCompile(`(?i)urn:btih:([a-f0-9]{40})`)
	reBTIHB32  = regexp.MustCompile(`(?i)urn:btih:([a-z2-7]{32})`)
	reBTMHHex  = regexp.MustCompile(`(?i)urn:btmh:1220([a-f0-9]{64})`)
	reBitrateK = regexp.MustCompile(`(?i)\b(320|256|192|160|128|96)\s*k(?:bps)?\b`)
)

// HTTPAddonManifest describes a validated Stremio-style manifest.json payload.
type HTTPAddonManifest struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Types       []string `json:"types,omitempty"`
	IDPrefixes  []string `json:"id_prefixes,omitempty"`
	BaseURL     string   `json:"base_url"`
	ManifestURL string   `json:"manifest_url"`
	RawJSON     string   `json:"raw_json,omitempty"`
}

type rawStremioManifest struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description"`
	Types       []string          `json:"types"`
	IDPrefixes  []string          `json:"idPrefixes"`
	Resources   []json.RawMessage `json:"resources"`
}

type rawStremioResourceObj struct {
	Name       string   `json:"name"`
	Types      []string `json:"types"`
	IDPrefixes []string `json:"idPrefixes"`
}

type rawStremioStreamResponse struct {
	Streams []rawStremioStream `json:"streams"`
}

type rawStremioStream struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	InfoHash    string   `json:"infoHash"`
	InfoHashAlt string   `json:"info_hash"`
	Magnet      string   `json:"magnet"`
	MagnetURI   string   `json:"magnet_uri"`
	URL         string   `json:"url"`
	FileIdx     *int32   `json:"fileIdx"`
	FileIndex   *int32   `json:"file_index"`
	Codec       string   `json:"codec"`
	BitrateKbps int      `json:"bitrateKbps"`
	BitrateAlt  int      `json:"bitrate_kbps"`
	Seeders     int      `json:"seeders"`
	Leechers    int      `json:"leechers"`
	SizeBytes   uint64   `json:"sizeBytes"`
	SizeAlt     uint64   `json:"size_bytes"`
	Sources     []string `json:"sources"`
	Trackers    []string `json:"trackers"`
	FileName    string   `json:"filename"`
}

// FetchHTTPAddonManifest downloads and validates a Stremio-style manifest.json.
func FetchHTTPAddonManifest(ctx context.Context, httpClient *http.Client, userAgent, manifestURL string) (HTTPAddonManifest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	parsedURL, err := validateHTTPURL(manifestURL)
	if err != nil {
		return HTTPAddonManifest{}, fmt.Errorf("invalid manifest URL: %w", err)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPAddonTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return HTTPAddonManifest{}, fmt.Errorf("create manifest request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)

	resp, err := httpClient.Do(req)
	if err != nil {
		return HTTPAddonManifest{}, fmt.Errorf("fetch manifest: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return HTTPAddonManifest{}, fmt.Errorf("manifest endpoint returned HTTP %d", resp.StatusCode)
	}

	body, err := readBoundedBody(resp.Body, maxHTTPAddonBodyBytes)
	if err != nil {
		return HTTPAddonManifest{}, fmt.Errorf("read manifest body: %w", err)
	}

	var raw rawStremioManifest
	if err := json.Unmarshal(body, &raw); err != nil {
		return HTTPAddonManifest{}, fmt.Errorf("parse manifest json: %w", err)
	}

	raw.ID = strings.TrimSpace(raw.ID)
	raw.Name = strings.TrimSpace(raw.Name)
	raw.Version = strings.TrimSpace(raw.Version)
	if raw.ID == "" || raw.Name == "" {
		return HTTPAddonManifest{}, errors.New("manifest.json must specify non-empty id and name")
	}

	hasStreamResource := false
	prefixes := append([]string(nil), raw.IDPrefixes...)
	for _, resRaw := range raw.Resources {
		var strRes string
		if err := json.Unmarshal(resRaw, &strRes); err == nil {
			if strings.EqualFold(strings.TrimSpace(strRes), "stream") {
				hasStreamResource = true
			}
			continue
		}
		var objRes rawStremioResourceObj
		if err := json.Unmarshal(resRaw, &objRes); err == nil {
			if strings.EqualFold(strings.TrimSpace(objRes.Name), "stream") {
				hasStreamResource = true
				prefixes = append(prefixes, objRes.IDPrefixes...)
			}
		}
	}
	if !hasStreamResource {
		return HTTPAddonManifest{}, errors.New("manifest.json does not advertise the required \"stream\" resource")
	}

	baseURL := deriveAddonBaseURL(parsedURL)
	return HTTPAddonManifest{
		ID:          raw.ID,
		Name:        raw.Name,
		Version:     raw.Version,
		Description: strings.TrimSpace(raw.Description),
		Types:       raw.Types,
		IDPrefixes:  dedupNonEmptyStrings(prefixes),
		BaseURL:     baseURL,
		ManifestURL: parsedURL.String(),
		RawJSON:     string(body),
	}, nil
}

// HTTPAddonResolver queries a user-installed Stremio-style HTTP JSON addon.
type HTTPAddonResolver struct {
	record     library.HTTPAddonRecord
	httpClient *http.Client
	userAgent  string
}

// NewHTTPAddonResolver constructs a Tier 4 HTTP addon resolver from a persisted record.
func NewHTTPAddonResolver(rec library.HTTPAddonRecord, httpClient *http.Client, userAgent string) *HTTPAddonResolver {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPAddonTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent()
	}
	return &HTTPAddonResolver{
		record:     rec,
		httpClient: httpClient,
		userAgent:  userAgent,
	}
}

func (r *HTTPAddonResolver) ID() string    { return r.record.ID }
func (r *HTTPAddonResolver) Kind() string  { return ProviderKindHTTPAddon }
func (r *HTTPAddonResolver) Name() string  { return r.record.Name }
func (r *HTTPAddonResolver) Priority() int { return r.record.PriorityOrder }

// Resolve queries GET <base_url>/stream/track/<id>.json using mbid:, isrc:, or query: prefixes.
func (r *HTTPAddonResolver) Resolve(ctx context.Context, track metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lookupIDs := buildAddonLookupIDs(track, r.record.IDPrefixes)
	if len(lookupIDs) == 0 {
		return nil, nil
	}

	base := strings.TrimRight(strings.TrimSpace(r.record.BaseURL), "/")
	if _, err := validateHTTPURL(base); err != nil {
		return nil, fmt.Errorf("addon %q invalid base URL: %w", r.record.Name, err)
	}

	var lastErr error
	for _, lookupID := range lookupIDs {
		endpoint := fmt.Sprintf("%s/stream/track/%s.json", base, url.PathEscape(lookupID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("build addon request: %w", err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", r.userAgent)

		resp, err := r.httpClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("query %s: %w", r.record.Name, err)
			continue
		}

		body, readErr := readBoundedBody(resp.Body, maxHTTPAddonBodyBytes)
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = &ProviderHTTPError{Status: resp.StatusCode, Err: fmt.Errorf("addon %s returned HTTP %d", r.record.Name, resp.StatusCode)}
			continue
		}
		if readErr != nil {
			lastErr = fmt.Errorf("read addon %s response: %w", r.record.Name, readErr)
			continue
		}

		var parsed rawStremioStreamResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("parse addon %s json: %w", r.record.Name, err)
		}

		candidates := r.convertStreams(parsed.Streams)
		if len(candidates) > 0 {
			return candidates, nil
		}
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

func (r *HTTPAddonResolver) convertStreams(streams []rawStremioStream) []StreamCandidate {
	out := make([]StreamCandidate, 0, len(streams))
	for _, st := range streams {
		magnet := firstNonEmpty(st.Magnet, st.MagnetURI)
		if magnet == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(st.URL)), "magnet:?") {
			magnet = strings.TrimSpace(st.URL)
		}
		infoHash := normalizeInfoHash(firstNonEmpty(st.InfoHash, st.InfoHashAlt))
		if infoHash == "" && magnet != "" {
			infoHash = extractInfoHashFromMagnet(magnet)
		}
		if infoHash == "" && magnet == "" {
			continue
		}

		trackers := collectTrackers(st.Trackers, st.Sources, magnet)
		if magnet == "" && infoHash != "" {
			magnet = buildMagnetURI(infoHash, firstNonEmpty(st.Title, st.Name), trackers)
		}

		fileIdx := st.FileIdx
		if fileIdx == nil {
			fileIdx = st.FileIndex
		}

		labelText := strings.TrimSpace(strings.Join([]string{st.Name, st.Title, st.Description, st.FileName}, " "))
		codec := strings.ToUpper(strings.TrimSpace(st.Codec))
		bitrate := st.BitrateKbps
		if bitrate == 0 {
			bitrate = st.BitrateAlt
		}
		inferredCodec, inferredBitrate := inferCodecAndBitrateFromText(labelText)
		if codec == "" {
			codec = inferredCodec
		}
		if bitrate == 0 {
			bitrate = inferredBitrate
		}

		sizeBytes := st.SizeBytes
		if sizeBytes == 0 {
			sizeBytes = st.SizeAlt
		}

		releaseTitle := firstNonEmpty(st.Title, st.Name, st.FileName)
		cand := StreamCandidate{
			Tier:             TierExternal,
			AvailabilityTier: metadata.AvailabilityExternal,
			SourceLabel:      "External Addon",
			ProviderID:       r.record.ID,
			ProviderKind:     ProviderKindHTTPAddon,
			ProviderName:     r.record.Name,
			ProviderPriority: r.record.PriorityOrder,
			Visibility:       "PUBLIC_OPEN",
			InfoHash:         infoHash,
			MagnetURI:        magnet,
			Trackers:         trackers,
			FileIndex:        cloneInt32Ptr(fileIdx),
			ReleaseTitle:     releaseTitle,
			FileName:         strings.TrimSpace(st.FileName),
			Codec:            codec,
			BitrateKbps:      bitrate,
			SizeBytes:        sizeBytes,
			Seeders:          max(0, st.Seeders),
			Leechers:         max(0, st.Leechers),
			ActivePeers:      max(0, st.Seeders) + max(0, st.Leechers),
			RequiresInspect:  fileIdx == nil || *fileIdx < 0,
		}
		cand.CandidateID = buildExternalCandidateID(cand)
		out = append(out, cand)
	}
	return out
}

func buildAddonLookupIDs(track metadata.TrackMeta, allowedPrefixes []string) []string {
	var all []string
	mbid := strings.TrimSpace(track.RecordingMBID)
	if mbid != "" && !strings.HasPrefix(mbid, "local:") {
		all = append(all, "mbid:"+mbid)
	}
	if isrc := strings.TrimSpace(track.ISRC); isrc != "" {
		all = append(all, "isrc:"+isrc)
	}
	// M23: raw query first, then at most one normalized query variant for
	// symbol-only / name-like artists. Normal artists keep the raw query only.
	for _, queryText := range buildTrackQueryVariants(track) {
		all = append(all, "query:"+queryText)
	}
	if len(allowedPrefixes) == 0 {
		return all
	}
	var filtered []string
	for _, id := range all {
		for _, pref := range allowedPrefixes {
			if strings.HasPrefix(id, pref) {
				filtered = append(filtered, id)
				break
			}
		}
	}
	// Honor the manifest's declared IDPrefixes strictly: when no available ID
	// matches a declared prefix, the addon cannot answer this track at all.
	return filtered
}

// buildTrackQueryVariants returns the ordered addon query texts for a track: the
// historical raw "artist - title" string first, then (only for symbol-only or
// name-like artist names) at most one normalized indexer-safe variant. Normal
// artists return only the raw query so existing addon behavior is unchanged.
func buildTrackQueryVariants(track metadata.TrackMeta) []string {
	var variants []string
	addVariant := func(candidate string) {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "" {
			return
		}
		for _, existing := range variants {
			if existing == trimmed {
				return
			}
		}
		variants = append(variants, trimmed)
	}

	addVariant(buildTrackQueryString(track))

	artist := strings.TrimSpace(track.ArtistName)
	if artist == "" {
		return variants
	}
	plan := metadata.BuildSearchQueryPlan(artist)
	if plan.Class != metadata.SearchQuerySymbolOnly && plan.Class != metadata.SearchQueryNameLike {
		return variants
	}

	title := strings.TrimSpace(track.Title)
	album := strings.TrimSpace(track.AlbumTitle)
	safeArtist := metadata.NormalizeSearchTerm(artist)
	var normalized string
	if utf8.RuneCountInString(safeArtist) >= 2 && title != "" {
		normalized = safeArtist + " - " + title
	} else if title != "" {
		normalized = title
	} else {
		normalized = album
	}
	addVariant(normalized)
	return variants
}

func buildTrackQueryString(track metadata.TrackMeta) string {
	artist := strings.TrimSpace(track.ArtistName)
	title := strings.TrimSpace(track.Title)
	switch {
	case artist != "" && title != "":
		return artist + " - " + title
	case title != "":
		return title
	case artist != "":
		return artist
	default:
		return strings.TrimSpace(track.AlbumTitle)
	}
}

func deriveAddonBaseURL(manifestURL *url.URL) string {
	cloned := *manifestURL
	cloned.RawQuery = ""
	cloned.Fragment = ""
	p := strings.TrimSuffix(cloned.Path, "/manifest.json")
	p = strings.TrimRight(p, "/")
	cloned.Path = p
	return strings.TrimRight(cloned.String(), "/")
}

func validateHTTPURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("URL must not be empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("unsupported URL scheme %q (expected http or https)", parsed.Scheme)
	}
	if parsed.Host == "" {
		return nil, errors.New("URL host must not be empty")
	}
	return parsed, nil
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(r, limit+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeded %d byte limit", limit)
	}
	return data, nil
}

func normalizeInfoHash(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "urn:btih:")
	s = strings.TrimPrefix(s, "urn:btmh:1220")
	s = strings.TrimSpace(s)
	if len(s) == 32 {
		if decoded, err := base32.StdEncoding.DecodeString(strings.ToUpper(s)); err == nil && len(decoded) == 20 {
			return hex.EncodeToString(decoded)
		}
	}
	return s
}

func isValidInfoHash(raw string) bool {
	h := normalizeInfoHash(raw)
	if len(h) != 40 && len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

func extractInfoHashFromMagnet(magnet string) string {
	if m := reBTIHHex.FindStringSubmatch(magnet); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	if m := reBTMHHex.FindStringSubmatch(magnet); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	if m := reBTIHB32.FindStringSubmatch(magnet); len(m) == 2 {
		return normalizeInfoHash(m[1])
	}
	return ""
}

func collectTrackers(explicit, sources []string, magnet string) []string {
	var trackers []string
	for _, tr := range explicit {
		if t := strings.TrimSpace(tr); t != "" {
			trackers = append(trackers, t)
		}
	}
	for _, src := range sources {
		s := strings.TrimSpace(src)
		if strings.HasPrefix(strings.ToLower(s), "tracker:") {
			if t := strings.TrimSpace(s[len("tracker:"):]); t != "" {
				trackers = append(trackers, t)
			}
		}
	}
	if parsed, err := url.Parse(magnet); err == nil {
		for _, tr := range parsed.Query()["tr"] {
			if t := strings.TrimSpace(tr); t != "" {
				trackers = append(trackers, t)
			}
		}
	}
	return dedupNonEmptyStrings(trackers)
}

func buildMagnetURI(infoHash, displayName string, trackers []string) string {
	if infoHash == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("magnet:?xt=")
	if len(infoHash) == 64 {
		b.WriteString("urn:btmh:1220")
	} else {
		b.WriteString("urn:btih:")
	}
	b.WriteString(infoHash)
	if dn := strings.TrimSpace(displayName); dn != "" {
		b.WriteString("&dn=")
		b.WriteString(url.QueryEscape(dn))
	}
	for _, tr := range trackers {
		b.WriteString("&tr=")
		b.WriteString(url.QueryEscape(tr))
	}
	return b.String()
}

func buildHybridMagnetURI(v1Hash, v2Hash, displayName string, trackers []string) string {
	v1 := normalizeInfoHash(v1Hash)
	v2 := normalizeInfoHash(v2Hash)
	if v1 == "" && v2 == "" {
		return ""
	}
	if v1 == "" {
		return buildMagnetURI(v2, displayName, trackers)
	}
	if v2 == "" {
		return buildMagnetURI(v1, displayName, trackers)
	}
	var b strings.Builder
	b.WriteString("magnet:?xt=urn:btih:")
	b.WriteString(v1)
	b.WriteString("&xt=urn:btmh:1220")
	b.WriteString(v2)
	if dn := strings.TrimSpace(displayName); dn != "" {
		b.WriteString("&dn=")
		b.WriteString(url.QueryEscape(dn))
	}
	for _, tr := range trackers {
		b.WriteString("&tr=")
		b.WriteString(url.QueryEscape(tr))
	}
	return b.String()
}

func inferCodecAndBitrateFromText(text string) (string, int) {
	lower := strings.ToLower(text)
	codec := ""
	switch {
	case strings.Contains(lower, "flac") || strings.Contains(lower, "24bit") || strings.Contains(lower, "lossless"):
		codec = "FLAC"
	case strings.Contains(lower, "opus"):
		codec = "OPUS"
	case strings.Contains(lower, "ogg") || strings.Contains(lower, "vorbis"):
		codec = "OGG"
	case strings.Contains(lower, "wav"):
		codec = "WAV"
	case strings.Contains(lower, "m4a") || strings.Contains(lower, "aac"):
		codec = "M4A"
	case strings.Contains(lower, "mp3") || strings.Contains(lower, "v0") || strings.Contains(lower, "320"):
		codec = "MP3"
	}

	bitrate := 0
	if m := reBitrateK.FindStringSubmatch(lower); len(m) == 2 {
		bitrate, _ = strconv.Atoi(m[1])
	} else if strings.Contains(lower, "v0") && codec == "MP3" {
		bitrate = 245
	}
	return codec, bitrate
}

func buildExternalCandidateID(c StreamCandidate) string {
	idx := int32(-1)
	if c.FileIndex != nil {
		idx = *c.FileIndex
	}
	key := c.InfoHash
	if key == "" {
		key = c.MagnetURI
	}
	if key == "" {
		key = c.DownloadURL
	}
	return fmt.Sprintf("ext:%s:%s:%d", c.ProviderID, key, idx)
}

func cloneInt32Ptr(p *int32) *int32 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func dedupNonEmptyStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
