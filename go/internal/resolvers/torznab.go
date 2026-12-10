package resolvers

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const (
	defaultTorznabTimeout               = 12 * time.Second
	perTorznabQueryTimeout              = 10 * time.Second
	maxTorznabBodyBytes                 = 4 << 20 // 4 MiB
	defaultTorznabMusicCat              = "3000,3040"
	maxTorznabDownloadResolvesPerQuery  = 8
	maxTorznabDownloadResolvesTotal     = 12
	maxTorznabDownloadConcurrency       = 4
	maxTorznabVariantSearchSteps        = 3
	torznabSatisfactorySeededCandidates = 3
	torznabLogBodyPrefixMaxChars        = 240
	torznabLogBodyScanWindow            = 2048
)

var (
	errTorznabHTMLResponse   = errors.New("torznab endpoint returned HTML instead of XML — check base URL and API key")
	errTorznabJSONResponse   = errors.New("torznab endpoint returned JSON instead of XML — for Jackett use .../api/v2.0/indexers/all/results/torznab/api")
	reJackettJSONResultsPath = regexp.MustCompile(`(?i)^(.*/api/v2\.0/indexers/[^/]+/results)/?$`)
	reTorznabBodySecret      = regexp.MustCompile(`(?i)((?:jackett_)?api_?key|passkey|token|secret)(["']?\s*(?:=|%3d|:)\s*["']?)([^&"'<>\s;,}]+)`)
	reTorznabEditionSuffix   = regexp.MustCompile(`(?i)\s*[\(\[]\s*(?:(?:\d{4}\s+)?remaster(?:ed)?|deluxe(?:\s+edition)?|super\s+deluxe(?:\s+edition)?|expanded(?:\s+edition)?|special(?:\s+edition)?|anniversary(?:\s+edition)?|\d+(?:st|nd|rd|th)\s+anniversary(?:\s+edition)?|bonus\s+track(?:s)?(?:\s+version|\s+edition)?|collector'?s\s+edition|explicit|clean)\s*[\)\]]\s*$`)
	reTorznabSpaceReplacer   = strings.NewReplacer(
		"\u2019", "'",
		"\u2018", "'",
		"\u00b4", "'",
		"\u201c", `"`,
		"\u201d", `"`,
		"\u2013", "-",
		"\u2014", "-",
	)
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
	logger     *slog.Logger
	cache      *MetaInfoCache
}

// NewTorznabResolver constructs a native Go encoding/xml Torznab resolver.
func NewTorznabResolver(rec library.TorznabIndexerRecord, httpClient *http.Client, userAgent string) *TorznabResolver {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTorznabTimeout}
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent()
	}
	return &TorznabResolver{
		record:     rec,
		httpClient: httpClient,
		userAgent:  userAgent,
		logger:     slog.Default(),
	}
}

// WithLogger attaches a structured logger to the Torznab resolver.
func (r *TorznabResolver) WithLogger(logger *slog.Logger) *TorznabResolver {
	if logger != nil {
		r.logger = logger
	}
	return r
}

// WithMetaInfoCache attaches the client metainfo cache so resolved .torrent
// bytes are written through (UI M26.7). The cache is optional.
func (r *TorznabResolver) WithMetaInfoCache(cache *MetaInfoCache) *TorznabResolver {
	if r != nil {
		r.cache = cache
	}
	return r
}

func (r *TorznabResolver) log() *slog.Logger {
	if r != nil && r.logger != nil {
		return r.logger
	}
	return slog.Default()
}

// torznabStepTimeout bounds one Torznab request by the configured per-query
// cap, the provider timeout and the caller's remaining context deadline. The
// small slack keeps the HTTP request strictly inside the enclosing phase, so a
// Torznab default can never outlive an album or track budget (UI M60, D7).
func torznabStepTimeout(ctx context.Context, providerTimeout time.Duration) time.Duration {
	limit := perTorznabQueryTimeout
	if providerTimeout > 0 && providerTimeout < limit {
		limit = providerTimeout
	}
	if ctx != nil {
		if deadline, ok := ctx.Deadline(); ok {
			if rem := time.Until(deadline); rem > 0 && rem < limit {
				limit = rem
			}
		}
	}
	if limit > 150*time.Millisecond {
		limit -= 100 * time.Millisecond
	} else if limit > 0 {
		limit /= 2
	}
	return limit
}

func (r *TorznabResolver) ID() string    { return r.record.ID }
func (r *TorznabResolver) Kind() string  { return ProviderKindTorznab }
func (r *TorznabResolver) Name() string  { return r.record.Name }
func (r *TorznabResolver) Priority() int { return r.record.PriorityOrder }

// NormalizeTorznabConfig validates and normalizes a Torznab base URL and API key.
// Repeated trailing slashes are collapsed (preserving a single trailing slash if present),
// stale query params (t, q, cat, artist, album, apikey) are stripped cleanly without
// case-variant duplication, and an apikey embedded in the URL is extracted when apiKey is empty.
func NormalizeTorznabConfig(rawBaseURL, apiKey string) (string, string, error) {
	parsed, err := validateHTTPURL(rawBaseURL)
	if err != nil {
		return "", "", err
	}

	u := *parsed
	u.Fragment = ""
	for strings.Contains(u.Path, "//") {
		u.Path = strings.ReplaceAll(u.Path, "//", "/")
		u.RawPath = ""
	}
	if strings.HasSuffix(strings.ToLower(u.Path), "/api/") {
		u.Path = strings.TrimSuffix(u.Path, "/")
		u.RawPath = ""
	}
	rewrittenJackettJSON := false
	if m := reJackettJSONResultsPath.FindStringSubmatch(u.Path); len(m) == 2 {
		// Jackett's /api/v2.0/indexers/<id>/results endpoint returns JSON and ignores Torznab
		// query params; automatically upgrade it to Jackett's Torznab XML endpoint.
		u.Path = m[1] + "/torznab/api"
		u.RawPath = ""
		rewrittenJackettJSON = true
	}

	effectiveKey := strings.TrimSpace(apiKey)
	origQuery := u.Query()
	cleanQuery := url.Values{}
	for k, vals := range origQuery {
		lower := strings.ToLower(strings.TrimSpace(k))
		switch lower {
		case "apikey":
			if effectiveKey == "" && len(vals) > 0 {
				effectiveKey = strings.TrimSpace(vals[0])
			}
		case "t", "q", "cat", "artist", "album":
			// Strip stale query params so live queries never duplicate them.
		case "query", "category[]", "tracker[]":
			if !rewrittenJackettJSON {
				for _, v := range vals {
					cleanQuery.Add(k, v)
				}
			}
		default:
			for _, v := range vals {
				cleanQuery.Add(k, v)
			}
		}
	}
	u.RawQuery = cleanQuery.Encode()
	return u.String(), effectiveKey, nil
}

// Resolve executes an album & discography-aware multi-query Torznab cascade
// using explicit non-empty q= search terms (never empty-q t=music feeds),
// enforcing strict relevance filtering before resolving /dl/ redirects or .torrent files.
func (r *TorznabResolver) Resolve(ctx context.Context, track metadata.TrackMeta, opts ResolveOptions) ([]StreamCandidate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	normURLStr, effectiveAPIKey, err := NormalizeTorznabConfig(r.record.BaseURL, r.record.APIKey)
	if err != nil {
		return nil, fmt.Errorf("torznab %q invalid base URL: %w", r.record.Name, err)
	}
	if rawParsed, parseErr := url.Parse(strings.TrimSpace(r.record.BaseURL)); parseErr == nil {
		rawPath := rawParsed.Path
		for strings.Contains(rawPath, "//") {
			rawPath = strings.ReplaceAll(rawPath, "//", "/")
		}
		if reJackettJSONResultsPath.MatchString(rawPath) {
			r.log().Info("normalized jackett json results url to torznab endpoint",
				"indexer", r.record.Name,
				"from_url", redactURLForLog(r.record.BaseURL),
				"to_url", redactURLForLog(normURLStr),
			)
		}
	}
	baseURL, err := url.Parse(normURLStr)
	if err != nil {
		return nil, fmt.Errorf("torznab %q invalid normalized URL: %w", r.record.Name, err)
	}

	cats := strings.TrimSpace(r.record.Categories)
	if cats == "" {
		cats = defaultTorznabMusicCat
	}

	artist := cleanTorznabTerm(track.ArtistName)
	album := cleanTorznabAlbumTerm(track.AlbumTitle)
	title := cleanTorznabTerm(track.Title)
	if artist == "" && album == "" && title == "" {
		return nil, nil
	}

	// M23: external indexers cannot rank punctuation-only terms, so the display
	// artist term is only used when it still has a letter/digit after
	// normalization. The display term itself is never rewritten: only the extra
	// name-like safe variant uses the normalized form.
	artistPlan := metadata.BuildSearchQueryPlan(artist)
	safeArtist := metadata.NormalizeSearchTerm(artist)
	artistIndexable := safeArtist != ""
	artistTerm := ""
	if artistIndexable {
		artistTerm = artist
	}
	isNormalArtist := artistPlan.Class == metadata.SearchQueryNormal
	isNameLikeArtist := artistPlan.Class == metadata.SearchQueryNameLike

	var (
		allCandidates      []StreamCandidate
		seenSearchQueries  = make(map[string]bool)
		seenDownloadURLs   = make(map[string]bool)
		remainingDLBudget  = maxTorznabDownloadResolvesTotal
		firstNonFatalError error
		variantSearchSteps int
	)

	runStep := func(queryType string, params url.Values, catOverride string, includeCat bool, relaxedCat bool) (fatalErr error) {
		if ctx.Err() != nil {
			if len(allCandidates) > 0 {
				return nil
			}
			return ctx.Err()
		}

		// Hard guard: never execute a Torznab query without an explicit non-empty q= term.
		if strings.TrimSpace(params.Get("q")) == "" {
			r.log().Debug("torznab query skipped due to empty q parameter",
				"indexer", r.record.Name,
				"query_type", queryType,
			)
			return nil
		}

		if includeCat && strings.TrimSpace(catOverride) != "" {
			params.Set("cat", strings.TrimSpace(catOverride))
		} else {
			params.Del("cat")
		}
		if effectiveAPIKey != "" {
			params.Set("apikey", effectiveAPIKey)
		}

		cands, dlUsed, statusCode, errCode, qErr := r.executeQuery(
			ctx,
			baseURL,
			queryType,
			params,
			track,
			seenDownloadURLs,
			min(maxTorznabDownloadResolvesPerQuery, remainingDLBudget),
			opts.ProviderTimeout,
		)
		remainingDLBudget = max(0, remainingDLBudget-dlUsed)

		if qErr != nil {
			// Relaxed category fallback retries treat HTTP 400 / unsupported params as non-fatal.
			if relaxedCat && (statusCode == http.StatusBadRequest || isTorznabUnsupportedError(errCode)) {
				return nil
			}
			if isTorznabFatalError(statusCode, errCode, qErr) {
				if len(allCandidates) > 0 {
					r.log().Warn("torznab fallback query failed after prior hits; keeping existing candidates",
						"indexer", r.record.Name,
						"query_type", queryType,
						"error", qErr,
					)
					return nil
				}
				return qErr
			}
			if !relaxedCat && !isTorznabUnsupportedError(errCode) && firstNonFatalError == nil {
				firstNonFatalError = qErr
			}
			return nil
		}

		if len(cands) > 0 {
			allCandidates = deduplicateExternalCandidates(append(allCandidates, cands...))
		}
		return nil
	}

	runSearchStep := func(queryType, q, catOverride string, includeCat, relaxedCat bool) error {
		trimmedQ := strings.TrimSpace(q)
		if trimmedQ == "" {
			return nil
		}
		catKey := ""
		if includeCat {
			catKey = strings.TrimSpace(catOverride)
		}
		normKey := strings.ToLower(trimmedQ) + "|" + catKey
		if seenSearchQueries[normKey] {
			return nil
		}
		seenSearchQueries[normKey] = true

		params := url.Values{}
		params.Set("t", "search")
		params.Set("q", trimmedQ)
		return runStep(queryType, params, catOverride, includeCat, relaxedCat)
	}

	// runCascadeStep executes one album/track/safe-variant search. The variant cap
	// only applies to non-normal classes; the normal cascade is never re-counted
	// and must stay byte-identical to the pre-M23 behavior.
	runCascadeStep := func(queryType, q string) error {
		if strings.TrimSpace(q) == "" {
			return nil
		}
		if !isNormalArtist && variantSearchSteps >= maxTorznabVariantSearchSteps {
			r.log().Debug("torznab variant search cap reached",
				"indexer", r.record.Name,
				"query_type", queryType,
				"search_class", artistPlan.Class,
			)
			return nil
		}
		if err := runSearchStep(queryType, q, cats, true, false); err != nil {
			return err
		}
		variantSearchSteps++
		return nil
	}

	// Step 1: Album search via t=search&q=<artist> <album> (primary real-world Jackett hit path).
	// Symbol-only artists are not indexable, so the album term is used alone.
	if album != "" {
		albumQ := joinSpaceNonEmpty(artistTerm, album)
		if err := runCascadeStep("search_album", albumQ); err != nil {
			return nil, err
		}
	}

	// Step 2: Track / single search via t=search&q=<artist> <title>.
	if title != "" && countSeededCandidates(allCandidates) < torznabSatisfactorySeededCandidates {
		trackQ := joinSpaceNonEmpty(artistTerm, title)
		if err := runCascadeStep("search_track", trackQ); err != nil {
			return nil, err
		}
	}

	// Step 3 (M23): exactly one punctuation-safe album-or-title variant for
	// name-like artists (e.g. AC/DC -> "AC DC"). Only added when the normalized
	// artist term differs from the display name and has at least two characters;
	// a one-letter safe term such as C++ -> "C" is rejected as over-broad.
	// Never added for normal or symbol-only classes.
	if isNameLikeArtist && artistIndexable && len(allCandidates) == 0 &&
		safeArtist != strings.TrimSpace(artist) && utf8.RuneCountInString(safeArtist) >= 2 {
		safeTarget := album
		if safeTarget == "" {
			safeTarget = title
		}
		if err := runCascadeStep("search_safe_variant", joinSpaceNonEmpty(safeArtist, safeTarget)); err != nil {
			return nil, err
		}
	}

	// Steps 4/5: discography and bare-artist fallbacks are only meaningful for
	// normal (indexable, multi-token or plain-word) artist names. They are
	// skipped entirely for symbol-only and name-like classes.
	if isNormalArtist {
		// Step 4: Discography fallback when no seeded candidates exist and artist is known.
		if countSeededCandidates(allCandidates) == 0 && artist != "" {
			if err := runSearchStep("search_discography", artist+" discography", cats, true, false); err != nil {
				return nil, err
			}
		}

		// Step 5: Broad artist fallback (catches non-English discographies / complete collections).
		if countSeededCandidates(allCandidates) == 0 && artist != "" {
			if err := runSearchStep("search_artist", artist, cats, true, false); err != nil {
				return nil, err
			}
		}
	}

	// Step 6: Category-relaxation fallback ONLY when primary configured-category queries returned
	// zero relevant candidates (some Jackett indexers fail or return empty on multi-category cat=3000,3040).
	if len(allCandidates) == 0 && firstNonFatalError == nil {
		var primaryQ string
		if isNormalArtist {
			// Pre-M23 derivation, preserved byte-for-byte for the normal cascade.
			primaryQ = joinSpaceNonEmpty(artist, album)
			if primaryQ == "" {
				primaryQ = joinSpaceNonEmpty(artist, title)
			}
			if primaryQ == "" {
				primaryQ = artist
			}
		} else {
			// Derive the relaxed primary term from the available indexable terms.
			primaryQ = album
			if primaryQ == "" {
				primaryQ = title
			}
			if primaryQ == "" && artistIndexable {
				primaryQ = safeArtist
			}
		}
		if primaryQ != "" {
			if cats != "3000" {
				if err := runSearchStep("search_relaxed_cat3000", primaryQ, "3000", true, true); err != nil {
					return nil, err
				}
			}
			if len(allCandidates) == 0 {
				if err := runSearchStep("search_relaxed_nocat", primaryQ, "", false, true); err != nil {
					return nil, err
				}
			}
		}
	}

	if len(allCandidates) == 0 && firstNonFatalError != nil {
		return nil, firstNonFatalError
	}
	return allCandidates, nil
}

type parsedTorznabItem struct {
	candidate   StreamCandidate
	downloadURL string
	hasDirect   bool
}

func (r *TorznabResolver) executeQuery(
	ctx context.Context,
	baseURL *url.URL,
	queryType string,
	params url.Values,
	track metadata.TrackMeta,
	seenDownloadURLs map[string]bool,
	maxDownloadResolves int,
	providerTimeout time.Duration,
) ([]StreamCandidate, int, int, string, error) {
	start := time.Now()
	u := *baseURL
	merged := u.Query()
	for k, vals := range params {
		if len(vals) > 0 {
			merged.Set(k, vals[0])
		}
	}
	u.RawQuery = merged.Encode()

	queryLabel := firstNonEmpty(params.Get("q"), joinSpaceNonEmpty(params.Get("artist"), params.Get("album")))
	redactedURL := redactURLForLog(u.String())

	stepTrace := debuglog.ResolverQueryStep{
		AddonID:    r.record.ID,
		AddonName:  r.record.Name,
		QueryLabel: queryType + ": " + queryLabel,
		URL:        debuglog.SanitizeURL(u.String()),
	}
	recordStep := func() {
		stepTrace.DurationMS = time.Since(start).Milliseconds()
		appendTraceQueryStep(ctx, stepTrace)
	}

	if strings.TrimSpace(params.Get("q")) == "" {
		stepTrace.Error = "refused empty q parameter"
		recordStep()
		return nil, 0, 0, "", errors.New("torznab query refused: empty q parameter")
	}

	stepTimeout := torznabStepTimeout(ctx, providerTimeout)
	reqCtx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		stepTrace.Error = err.Error()
		recordStep()
		return nil, 0, 0, "", fmt.Errorf("build torznab request: %w", err)
	}
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml")
	req.Header.Set("User-Agent", r.userAgent)

	resp, err := r.httpClient.Do(req)
	if err != nil {
		r.log().Warn("torznab query failed",
			"indexer", r.record.Name,
			"query_type", queryType,
			"query", queryLabel,
			"url", redactedURL,
			"duration_ms", time.Since(start).Milliseconds(),
			"error", err,
		)
		stepTrace.Error = err.Error()
		recordStep()
		return nil, 0, 0, "", fmt.Errorf("torznab %s request failed: %w", r.record.Name, err)
	}
	defer resp.Body.Close()
	stepTrace.HTTPStatus = resp.StatusCode

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		r.log().Warn("torznab query http error",
			"indexer", r.record.Name,
			"query_type", queryType,
			"query", queryLabel,
			"url", redactedURL,
			"http_status", resp.StatusCode,
			"duration_ms", time.Since(start).Milliseconds(),
		)
		stepTrace.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		recordStep()
		return nil, 0, resp.StatusCode, "", &ProviderHTTPError{Status: resp.StatusCode, Err: fmt.Errorf("torznab %s returned HTTP %d", r.record.Name, resp.StatusCode)}
	}

	body, err := readBoundedBody(resp.Body, maxTorznabBodyBytes)
	if err != nil {
		stepTrace.Error = err.Error()
		recordStep()
		return nil, 0, resp.StatusCode, "", fmt.Errorf("read torznab %s response: %w", r.record.Name, err)
	}

	parsedResp, parseErr := parseTorznabResponse(resp.Header.Get("Content-Type"), body)
	if parseErr != nil {
		stepTrace.Error = parseErr.Error()
		recordStep()
		bodyPrefix := redactTorznabBodyPrefix(body, torznabLogBodyPrefixMaxChars, params.Get("apikey"))
		switch parsedResp.nonXMLKind {
		case "html_response":
			r.log().Warn("torznab endpoint returned html instead of xml",
				"indexer", r.record.Name,
				"query_type", queryType,
				"url", redactedURL,
				"http_status", resp.StatusCode,
				"content_type", resp.Header.Get("Content-Type"),
				"body_prefix", bodyPrefix,
				"duration_ms", time.Since(start).Milliseconds(),
			)
			return nil, 0, resp.StatusCode, "html_response", fmt.Errorf("torznab %s: %w", r.record.Name, parseErr)
		case "json_response":
			r.log().Warn("torznab endpoint returned json instead of xml",
				"indexer", r.record.Name,
				"query_type", queryType,
				"url", redactedURL,
				"http_status", resp.StatusCode,
				"content_type", resp.Header.Get("Content-Type"),
				"body_prefix", bodyPrefix,
				"duration_ms", time.Since(start).Milliseconds(),
			)
			return nil, 0, resp.StatusCode, "json_response", fmt.Errorf("torznab %s: %w", r.record.Name, parseErr)
		case "non_xml_response":
			r.log().Warn("torznab endpoint returned non-xml response",
				"indexer", r.record.Name,
				"query_type", queryType,
				"url", redactedURL,
				"http_status", resp.StatusCode,
				"content_type", resp.Header.Get("Content-Type"),
				"body_prefix", bodyPrefix,
				"duration_ms", time.Since(start).Milliseconds(),
			)
			return nil, 0, resp.StatusCode, "non_xml_response", fmt.Errorf("torznab %s: %w", r.record.Name, parseErr)
		default:
			r.log().Warn("torznab xml parse error",
				"indexer", r.record.Name,
				"query_type", queryType,
				"url", redactedURL,
				"http_status", resp.StatusCode,
				"content_type", resp.Header.Get("Content-Type"),
				"body_prefix", bodyPrefix,
				"duration_ms", time.Since(start).Milliseconds(),
				"error", parseErr,
			)
			return nil, 0, resp.StatusCode, "xml_parse", fmt.Errorf("parse torznab %s xml: %w", r.record.Name, parseErr)
		}
	}
	if parsedResp.apiErr != nil {
		apiErr := parsedResp.apiErr
		stepTrace.Error = fmt.Sprintf("torznab error %s: %s", apiErr.Code, apiErr.Description)
		recordStep()
		r.log().Info("torznab query returned api error",
			"indexer", r.record.Name,
			"query_type", queryType,
			"query", queryLabel,
			"url", redactedURL,
			"http_status", resp.StatusCode,
			"torznab_code", apiErr.Code,
			"description", apiErr.Description,
			"duration_ms", time.Since(start).Milliseconds(),
		)
		apiErrWrapped := error(fmt.Errorf("torznab %s error %s: %s", r.record.Name, apiErr.Code, apiErr.Description))
		if code, parseErr := strconv.Atoi(strings.TrimSpace(apiErr.Code)); parseErr == nil && (code == 429 || code == 503) {
			apiErrWrapped = &ProviderHTTPError{Status: code, Err: apiErrWrapped}
		}
		return nil, 0, resp.StatusCode, apiErr.Code, apiErrWrapped
	}
	feed := parsedResp.feed
	stepTrace.RawItems = len(feed.Channel.Items)

	inlineCandidates := make([]StreamCandidate, 0, len(feed.Channel.Items))
	pendingDownloads := make([]parsedTorznabItem, 0)
	discardedCount := 0
	var discardSamples []string

	for _, item := range feed.Channel.Items {
		parsed, ok := r.parseRSSItem(item)
		if !ok {
			discardedCount++
			if len(discardSamples) < 8 {
				discardSamples = append(discardSamples, fmt.Sprintf("%q: missing magnet/infohash/download URL", strings.TrimSpace(item.Title)))
			}
			continue
		}

		// Hard relevance gate BEFORE spending /dl/ HTTP budget or returning candidates to UI.
		eval := EvaluateCandidateRelevance(track, parsed.candidate.ReleaseTitle)
		if !eval.Accepted {
			discardedCount++
			if len(discardSamples) < 8 {
				discardSamples = append(discardSamples, eval.Reason)
			}
			r.log().Debug("torznab candidate discarded by relevance gate",
				"indexer", r.record.Name,
				"query_type", queryType,
				"title", parsed.candidate.ReleaseTitle,
				"seeders", parsed.candidate.Seeders,
				"reason", eval.Reason,
			)
			continue
		}
		parsed.candidate.RelevanceTier = eval.Tier
		parsed.candidate.RelevanceScore = eval.Score
		parsed.candidate.RelevanceReason = eval.Reason

		if parsed.hasDirect {
			inlineCandidates = append(inlineCandidates, parsed.candidate)
		} else if parsed.downloadURL != "" {
			if seenDownloadURLs[parsed.downloadURL] {
				continue
			}
			seenDownloadURLs[parsed.downloadURL] = true
			pendingDownloads = append(pendingDownloads, parsed)
		}
	}

	resolvedFromDL, attemptedDL, failedDL := r.resolvePendingDownloads(ctx, pendingDownloads, track, maxDownloadResolves)
	combined := deduplicateExternalCandidates(append(inlineCandidates, resolvedFromDL...))

	stepTrace.KeptItems = len(combined)
	stepTrace.DiscardedItems = discardedCount
	stepTrace.DiscardSamples = discardSamples
	stepTrace.DLFetched = len(resolvedFromDL)
	stepTrace.DLFailed = failedDL
	recordStep()

	r.log().Info("torznab query completed",
		"indexer", r.record.Name,
		"query_type", queryType,
		"query", queryLabel,
		"url", redactedURL,
		"http_status", resp.StatusCode,
		"rss_items", len(feed.Channel.Items),
		"kept_candidates", len(combined),
		"discarded_items", discardedCount,
		"inline_candidates", len(inlineCandidates),
		"download_links", len(pendingDownloads),
		"dl_resolved", len(resolvedFromDL),
		"dl_failed", failedDL,
		"duration_ms", time.Since(start).Milliseconds(),
	)

	return combined, attemptedDL, resp.StatusCode, "", nil
}

func (r *TorznabResolver) resolvePendingDownloads(
	ctx context.Context,
	pending []parsedTorznabItem,
	track metadata.TrackMeta,
	limit int,
) ([]StreamCandidate, int, int) {
	if len(pending) == 0 || limit <= 0 || ctx.Err() != nil {
		return nil, 0, 0
	}

	sort.SliceStable(pending, func(i, j int) bool {
		if pending[i].candidate.RelevanceTier != pending[j].candidate.RelevanceTier {
			return pending[i].candidate.RelevanceTier > pending[j].candidate.RelevanceTier
		}
		si := scorePendingDownloadItem(track, pending[i].candidate)
		sj := scorePendingDownloadItem(track, pending[j].candidate)
		if si != sj {
			return si > sj
		}
		return pending[i].candidate.Seeders > pending[j].candidate.Seeders
	})

	if len(pending) > limit {
		pending = pending[:limit]
	}

	type dlOutcome struct {
		cand   StreamCandidate
		ok     bool
		method string
	}
	outcomes := make([]dlOutcome, len(pending))
	sem := make(chan struct{}, maxTorznabDownloadConcurrency)
	var wg sync.WaitGroup

	for i, item := range pending {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(idx int, pItem parsedTorznabItem) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			resolved, err := resolveDownloadURL(ctx, r.httpClient, r.userAgent, pItem.downloadURL, pItem.candidate.ReleaseTitle)
			if err != nil {
				r.log().Debug("torznab download url resolution skipped",
					"indexer", r.record.Name,
					"title", pItem.candidate.ReleaseTitle,
					"url", redactURLForLog(pItem.downloadURL),
					"error", err,
				)
				return
			}
			// M14: record .torrent announce list / magnet redirect trackers with
			// their source origin before they are merged into the candidate.
			recordResolvedDownloadTrackers(ctx, resolved)
			if r.cache != nil && len(resolved.TorrentBytes) > 0 {
				r.cache.Put(resolved.TorrentBytes, resolved.InfoHash)
			}

			cand := pItem.candidate
			cand.InfoHash = resolved.InfoHash
			if resolved.InfoHashV2Hex != "" {
				cand.InfoHashV2Hex = resolved.InfoHashV2Hex
			}
			cand.MagnetURI = resolved.MagnetURI
			cand.Trackers = dedupNonEmptyStrings(append(cand.Trackers, resolved.Trackers...))
			if cand.ReleaseTitle == "" {
				cand.ReleaseTitle = resolved.DisplayName
			}
			cand.DownloadURL = pItem.downloadURL
			cand.CandidateID = buildExternalCandidateID(cand)

			r.log().Debug("torznab resolved download url",
				"indexer", r.record.Name,
				"title", cand.ReleaseTitle,
				"url", redactURLForLog(pItem.downloadURL),
				"method", resolved.Method,
				"info_hash", cand.InfoHash,
				"trackers", len(cand.Trackers),
			)
			outcomes[idx] = dlOutcome{cand: cand, ok: true, method: resolved.Method}
		}(i, item)
	}
	wg.Wait()

	var (
		out               []StreamCandidate
		viaMagnetRedirect int
		viaTorrentFile    int
		failed            int
	)
	for _, o := range outcomes {
		if !o.ok {
			failed++
			continue
		}
		out = append(out, o.cand)
		switch o.method {
		case "redirect_magnet":
			viaMagnetRedirect++
		case "torrent_file":
			viaTorrentFile++
		}
	}

	r.log().Info("torznab download resolution completed",
		"indexer", r.record.Name,
		"attempted", len(pending),
		"resolved", len(out),
		"failed", failed,
		"via_magnet_redirect", viaMagnetRedirect,
		"via_torrent_file", viaTorrentFile,
	)

	return out, len(pending), failed
}

func (r *TorznabResolver) parseRSSItem(item torznabItem) (parsedTorznabItem, bool) {
	attrs := make(map[string]string)
	attrCategories := make([]string, 0, 2)
	for _, a := range append(append([]torznabAttr(nil), item.Attrs...), item.OtherAttrs...) {
		k := strings.ToLower(strings.TrimSpace(a.Name))
		v := strings.TrimSpace(a.Value)
		if k == "" {
			continue
		}
		if k == "category" && v != "" {
			attrCategories = append(attrCategories, v)
		}
		if v == "" {
			continue
		}
		if _, exists := attrs[k]; !exists || k == "magneturl" || k == "infohash" {
			attrs[k] = v
		}
	}

	magnet := firstMagnetURI(
		attrs["magneturl"],
		item.Enclosure.URL,
		item.Link,
		item.GUID,
	)

	var v1Hash, v2Hash string
	if ih := normalizeInfoHash(attrs["infohash"]); isValidInfoHash(ih) {
		if len(ih) == 64 {
			v2Hash = ih
		} else {
			v1Hash = ih
		}
	}
	if magnet != "" {
		if m := reBTIHHex.FindStringSubmatch(magnet); len(m) == 2 && v1Hash == "" {
			v1Hash = strings.ToLower(m[1])
		} else if m := reBTIHB32.FindStringSubmatch(magnet); len(m) == 2 && v1Hash == "" {
			v1Hash = normalizeInfoHash(m[1])
		}
		if m := reBTMHHex.FindStringSubmatch(magnet); len(m) == 2 && v2Hash == "" {
			v2Hash = strings.ToLower(m[1])
		}
	}
	if v1Hash == "" && v2Hash == "" {
		if guidHash := extractInfoHashFromGUID(item.GUID); guidHash != "" {
			if len(guidHash) == 64 {
				v2Hash = guidHash
			} else {
				v1Hash = guidHash
			}
		}
	}

	infoHash := v1Hash
	if infoHash == "" {
		infoHash = v2Hash
	}

	downloadURL := ""
	if infoHash == "" && magnet == "" {
		downloadURL = firstDownloadHTTPURL(item.Enclosure.URL, item.Link, item.GUID)
		if downloadURL == "" {
			return parsedTorznabItem{}, false
		}
	}

	trackers := collectTrackers(nil, nil, magnet)
	if magnet == "" && infoHash != "" {
		magnet = buildHybridMagnetURI(v1Hash, v2Hash, item.Title, trackers)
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
	hint := ParseQualityHintsFromText(strings.TrimSpace(item.Title + " " + attrs["codec"] + " " + attrs["format"]))
	codec, bitrate := hint.Codec, hint.BitrateKbps
	if codec == "" && (sliceContains(attrCategories, "3040") || sliceContains(item.Category, "3040")) {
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
		Delivery:         DeliverySwarm,
		Visibility:       "PUBLIC_OPEN",
		InfoHash:         infoHash,
		InfoHashV2Hex:    v2Hash,
		MagnetURI:        magnet,
		DownloadURL:      downloadURL,
		Trackers:         trackers,
		ReleaseTitle:     strings.TrimSpace(item.Title),
		Codec:            codec,
		BitrateKbps:      bitrate,
		SampleRateHz:     hint.SampleRateHz,
		BitDepth:         hint.BitDepth,
		Channels:         hint.Channels,
		QualityProbed:    false,
		SizeBytes:        sizeBytes,
		Seeders:          max(0, seeders),
		Leechers:         max(0, leechers),
		ActivePeers:      max(0, peers),
		RequiresInspect:  true,
	}
	cand.CandidateID = buildExternalCandidateID(cand)

	return parsedTorznabItem{
		candidate:   cand,
		downloadURL: downloadURL,
		hasDirect:   infoHash != "" || magnet != "",
	}, true
}

func firstMagnetURI(values ...string) string {
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(strings.ToLower(trimmed), "magnet:?") {
			return trimmed
		}
	}
	return ""
}

func extractInfoHashFromGUID(guid string) string {
	trimmed := strings.TrimSpace(guid)
	if trimmed == "" {
		return ""
	}
	if h := extractInfoHashFromMagnet(trimmed); isValidInfoHash(h) {
		return h
	}
	if isValidInfoHash(trimmed) {
		return normalizeInfoHash(trimmed)
	}
	return ""
}

func firstDownloadHTTPURL(enclosureURL, linkURL, guidURL string) string {
	for _, raw := range []string{enclosureURL, linkURL} {
		if _, err := validateHTTPURL(raw); err == nil {
			return strings.TrimSpace(raw)
		}
	}
	trimmedGUID := strings.TrimSpace(guidURL)
	if _, err := validateHTTPURL(trimmedGUID); err == nil {
		lower := strings.ToLower(trimmedGUID)
		if strings.Contains(lower, "/dl/") || strings.Contains(lower, ".torrent") || strings.Contains(lower, "download") {
			return trimmedGUID
		}
	}
	return ""
}

func scorePendingDownloadItem(track metadata.TrackMeta, c StreamCandidate) float64 {
	score := scoreExternalCandidate(track, c, QualityLossless)
	if c.Seeders == 0 {
		score -= 10
	}
	return score
}

func countSeededCandidates(candidates []StreamCandidate) int {
	n := 0
	for _, c := range candidates {
		if c.Seeders > 0 {
			n++
		}
	}
	return n
}

func isTorznabUnsupportedError(code string) bool {
	switch strings.TrimSpace(code) {
	case "200", "201", "202", "203":
		return true
	default:
		return false
	}
}

// SearchInfoHash performs a narrowly scoped Torznab lookup for one info hash
// (UI M26.7). It is deliberately separate from the album/track cascade: it
// sends t=search&q=<40-hex hash> (no category filter), keeps only items whose
// advertised infohash matches, and returns their HTTP .torrent URLs. When the
// hash query yields nothing and a title hint is supplied (only for the indexer
// that produced the candidate), exactly one additional title query is issued
// with the configured categories; its results are still hash-filtered. The
// method never returns StreamCandidates and never logs the URL, title or body.
func (r *TorznabResolver) SearchInfoHash(ctx context.Context, infoHash, titleHint string) (InfoHashSearchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var out InfoHashSearchResult
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 || !isValidInfoHash(hash) {
		return out, errors.New("torznab info-hash lookup: invalid info hash")
	}
	normURL, apiKey, err := NormalizeTorznabConfig(r.record.BaseURL, r.record.APIKey)
	if err != nil {
		return out, fmt.Errorf("torznab %q invalid base URL: %w", r.record.Name, err)
	}
	baseURL, err := url.Parse(normURL)
	if err != nil {
		return out, fmt.Errorf("torznab %q invalid normalized URL: %w", r.record.Name, err)
	}

	hashCandidates, err := r.searchInfoHashQuery(ctx, baseURL, apiKey, hash, hash, false)
	out.Queries = 1
	if err != nil {
		return out, err
	}
	out.Candidates = append(out.Candidates, hashCandidates...)
	if len(out.Candidates) > 0 {
		return out, nil
	}
	hint := cleanTorznabTerm(strings.TrimSpace(titleHint))
	if hint == "" {
		return out, nil
	}
	titleCandidates, terr := r.searchInfoHashQuery(ctx, baseURL, apiKey, hash, hint, true)
	out.Queries = 2
	if terr != nil {
		return out, terr
	}
	out.Candidates = append(out.Candidates, titleCandidates...)
	return out, nil
}

// searchInfoHashQuery issues one Torznab search and returns matching download
// URLs. The infohash filter is the only acceptance criterion.
func (r *TorznabResolver) searchInfoHashQuery(
	ctx context.Context,
	baseURL *url.URL,
	apiKey, infoHash, query string,
	withCategories bool,
) ([]InfoHashCandidate, error) {
	u := *baseURL
	params := u.Query()
	params.Set("t", "search")
	params.Set("q", query)
	if withCategories {
		cats := strings.TrimSpace(r.record.Categories)
		if cats == "" {
			cats = defaultTorznabMusicCat
		}
		params.Set("cat", cats)
	} else {
		params.Del("cat")
	}
	if apiKey != "" {
		params.Set("apikey", apiKey)
	}
	u.RawQuery = params.Encode()

	start := time.Now()
	reqCtx, cancel := context.WithTimeout(ctx, torznabStepTimeout(ctx, 0))
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build torznab info-hash request: %w", err)
	}
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml")
	req.Header.Set("User-Agent", r.userAgent)

	resp, err := r.httpClient.Do(req)
	if err != nil {
		r.log().Debug("torznab info-hash query failed",
			"indexer", r.record.Name,
			"query_kind", boolString(withCategories, "title", "hash"),
			"error", err,
			"duration_ms", time.Since(start).Milliseconds(),
		)
		return nil, fmt.Errorf("torznab %s info-hash request failed: %w", r.record.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, &ProviderHTTPError{Status: resp.StatusCode, Err: fmt.Errorf("torznab %s returned HTTP %d", r.record.Name, resp.StatusCode)}
	}
	body, readErr := readBoundedBody(resp.Body, maxTorznabBodyBytes)
	if readErr != nil {
		return nil, fmt.Errorf("read torznab %s info-hash response: %w", r.record.Name, readErr)
	}
	parsed, parseErr := parseTorznabResponse(resp.Header.Get("Content-Type"), body)
	if parseErr != nil {
		return nil, fmt.Errorf("parse torznab %s info-hash response: %w", r.record.Name, parseErr)
	}
	if parsed.apiErr != nil {
		wrapped := fmt.Errorf("torznab %s error %s: %s", r.record.Name, parsed.apiErr.Code, parsed.apiErr.Description)
		if code, convErr := strconv.Atoi(strings.TrimSpace(parsed.apiErr.Code)); convErr == nil && (code == 429 || code == 503) {
			return nil, &ProviderHTTPError{Status: code, Err: wrapped}
		}
		return nil, wrapped
	}

	out := make([]InfoHashCandidate, 0, 2)
	seenURLs := make(map[string]struct{}, 2)
	for _, item := range parsed.feed.Channel.Items {
		pItem, ok := r.parseRSSItem(item)
		if !ok {
			continue
		}
		if !strings.EqualFold(normalizeInfoHash(pItem.candidate.InfoHash), infoHash) {
			continue
		}
		downloadURL := firstDownloadHTTPURL(item.Enclosure.URL, item.Link, item.GUID)
		if downloadURL == "" {
			// Magnet-only result: no .torrent bytes can be produced.
			continue
		}
		if _, dup := seenURLs[downloadURL]; dup {
			continue
		}
		seenURLs[downloadURL] = struct{}{}
		out = append(out, InfoHashCandidate{
			DownloadURL:  downloadURL,
			ReleaseTitle: strings.TrimSpace(pItem.candidate.ReleaseTitle),
		})
		if len(out) >= 2 {
			break
		}
	}
	r.log().Debug("torznab info-hash query completed",
		"indexer", r.record.Name,
		"query_kind", boolString(withCategories, "title", "hash"),
		"http_status", resp.StatusCode,
		"items", len(parsed.feed.Channel.Items),
		"candidates", len(out),
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return out, nil
}

func boolString(cond bool, whenTrue, whenFalse string) string {
	if cond {
		return whenTrue
	}
	return whenFalse
}

func isTorznabFatalError(statusCode int, torznabCode string, err error) bool {
	if err == nil {
		return false
	}
	switch torznabCode {
	case "xml_parse", "html_response", "json_response", "non_xml_response":
		return true
	}
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode >= 500 {
		return true
	}
	trimmedCode := strings.TrimSpace(torznabCode)
	if len(trimmedCode) == 3 && trimmedCode[0] == '1' {
		// Torznab 1xx codes are authentication/account errors.
		return true
	}
	return statusCode == 0 && trimmedCode == ""
}

func cleanTorznabTerm(s string) string {
	replaced := reTorznabSpaceReplacer.Replace(strings.TrimSpace(s))
	return strings.Join(strings.Fields(replaced), " ")
}

func cleanTorznabAlbumTerm(album string) string {
	cleaned := cleanTorznabTerm(album)
	if cleaned == "" {
		return ""
	}
	stripped := strings.TrimSpace(reTorznabEditionSuffix.ReplaceAllString(cleaned, ""))
	if stripped != "" {
		return stripped
	}
	return cleaned
}

func joinSpaceNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, " ")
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

type torznabParsedResponse struct {
	feed       torznabRSS
	apiErr     *torznabErrorXML
	nonXMLKind string
}

func parseTorznabResponse(contentType string, body []byte) (torznabParsedResponse, error) {
	if isHTMLTorznabResponse(contentType, body) {
		return torznabParsedResponse{nonXMLKind: "html_response"}, errTorznabHTMLResponse
	}
	if isJSONTorznabResponse(contentType, body) {
		return torznabParsedResponse{nonXMLKind: "json_response"}, errTorznabJSONResponse
	}
	if trimmed := bytes.TrimSpace(stripUTF8BOM(body)); len(trimmed) > 0 && trimmed[0] != '<' {
		return torznabParsedResponse{nonXMLKind: "non_xml_response"}, fmt.Errorf(
			"torznab endpoint returned non-XML response (content-type %q) — check base URL and API key",
			strings.TrimSpace(contentType),
		)
	}

	sanitized := sanitizeTorznabXML(body)

	var apiErr torznabErrorXML
	if err := decodeTorznabXMLValue(sanitized, &apiErr); err == nil &&
		strings.EqualFold(apiErr.XMLName.Local, "error") &&
		(apiErr.Code != "" || apiErr.Description != "") {
		return torznabParsedResponse{apiErr: &apiErr}, nil
	}

	var feed torznabRSS
	if err := decodeTorznabXMLValue(sanitized, &feed); err != nil {
		return torznabParsedResponse{}, err
	}
	return torznabParsedResponse{feed: feed}, nil
}

func isJSONTorznabResponse(contentType string, body []byte) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(ct, "application/json") ||
		strings.Contains(ct, "text/json") ||
		strings.Contains(ct, "+json") {
		return true
	}
	trimmed := bytes.TrimSpace(stripUTF8BOM(body))
	if len(trimmed) == 0 {
		return false
	}
	return trimmed[0] == '{' || trimmed[0] == '['
}

func decodeTorznabXMLValue(sanitized []byte, dst any) error {
	dec := xml.NewDecoder(bytes.NewReader(sanitized))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	return dec.Decode(dst)
}

func stripUTF8BOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

func isHTMLTorznabResponse(contentType string, body []byte) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml+xml") {
		return true
	}
	trimmed := bytes.TrimSpace(stripUTF8BOM(body))
	if len(trimmed) == 0 {
		return false
	}
	prefix := trimmed
	if len(prefix) > 512 {
		prefix = prefix[:512]
	}
	lower := strings.ToLower(string(prefix))
	if strings.HasPrefix(lower, "<!doctype html") ||
		strings.HasPrefix(lower, "<html") ||
		strings.HasPrefix(lower, "<head") ||
		strings.HasPrefix(lower, "<body") {
		return true
	}
	if strings.HasPrefix(lower, "<?xml") &&
		(strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html")) {
		return true
	}
	return false
}

func redactTorznabBodyPrefix(body []byte, maxLen int, extraSecrets ...string) string {
	if maxLen <= 0 {
		maxLen = torznabLogBodyPrefixMaxChars
	}
	trimmed := bytes.TrimSpace(stripUTF8BOM(body))
	if len(trimmed) == 0 {
		return ""
	}
	window := trimmed
	if len(window) > torznabLogBodyScanWindow {
		window = window[:torznabLogBodyScanWindow]
	}
	redacted := reTorznabBodySecret.ReplaceAllString(string(window), "${1}${2}REDACTED")
	for _, secret := range extraSecrets {
		if s := strings.TrimSpace(secret); len(s) >= 4 {
			redacted = strings.ReplaceAll(redacted, s, "REDACTED")
		}
	}
	compact := strings.Join(strings.Fields(redacted), " ")
	if len(compact) <= maxLen {
		return compact
	}
	var b strings.Builder
	b.Grow(maxLen + 3)
	n := 0
	for _, r := range compact {
		rl := len(string(r))
		if n+rl > maxLen {
			break
		}
		b.WriteRune(r)
		n += rl
	}
	b.WriteString("...")
	return b.String()
}

// sanitizeTorznabXML escapes bare '&' characters outside valid XML/HTML entities
// and <![CDATA[...]]> sections so Jackett download URLs containing unescaped query
// separators (&path=...&file=...) parse cleanly without mangling parameters.
func sanitizeTorznabXML(raw []byte) []byte {
	data := stripUTF8BOM(raw)
	if bytes.IndexByte(data, '&') == -1 {
		return data
	}

	out := make([]byte, 0, len(data)+32)
	for i := 0; i < len(data); {
		if data[i] == '<' && bytes.HasPrefix(data[i:], []byte("<![CDATA[")) {
			end := bytes.Index(data[i+9:], []byte("]]>"))
			if end < 0 {
				out = append(out, data[i:]...)
				break
			}
			next := i + 9 + end + 3
			out = append(out, data[i:next]...)
			i = next
			continue
		}

		if data[i] != '&' {
			out = append(out, data[i])
			i++
			continue
		}

		if isValidXMLEntityPrefix(data[i:]) {
			out = append(out, '&')
			i++
			continue
		}

		out = append(out, "&amp;"...)
		i++
	}
	return out
}

func isValidXMLEntityPrefix(s []byte) bool {
	if len(s) < 3 || s[0] != '&' {
		return false
	}
	limit := min(len(s), 16)
	semiRel := bytes.IndexByte(s[1:limit], ';')
	if semiRel <= 0 {
		return false
	}
	name := s[1 : 1+semiRel]

	if name[0] == '#' {
		if len(name) < 2 {
			return false
		}
		if name[1] == 'x' {
			if len(name) < 3 {
				return false
			}
			for _, b := range name[2:] {
				if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
					return false
				}
			}
			return true
		}
		for _, b := range name[1:] {
			if b < '0' || b > '9' {
				return false
			}
		}
		return true
	}

	switch string(name) {
	case "amp", "lt", "gt", "quot", "apos":
		return true
	}
	_, ok := xml.HTMLEntity[string(name)]
	return ok
}
