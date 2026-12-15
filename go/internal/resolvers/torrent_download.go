package resolvers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	defaultDownloadResolveTimeout = 5 * time.Second
	maxTorrentFileBytes           = 4 << 20 // 4 MiB
	maxDownloadRedirects          = 6
	maxBencodeDepth               = 64
)

type resolvedDownload struct {
	MagnetURI     string
	InfoHash      string
	InfoHashV2Hex string
	Trackers      []string
	DisplayName   string
	Method        string // "redirect_magnet" or "torrent_file"
	// TorrentBytes holds the raw bencoded .torrent when the response was one.
	// It is never serialized/logged and is bounded by maxTorrentFileBytes.
	TorrentBytes []byte
}

// resolveDownloadURL fetches a Jackett/Torznab HTTP download URL (e.g. /dl/...),
// handling 301/302 Location: magnet:... redirects manually without letting net/http
// fail on the magnet scheme, and parsing raw bencoded .torrent responses in pure Go.
func resolveDownloadURL(ctx context.Context, baseClient *http.Client, userAgent, downloadURL, fallbackName string) (resolvedDownload, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := validateHTTPURL(downloadURL); err != nil {
		return resolvedDownload{}, fmt.Errorf("invalid download URL: %w", err)
	}
	initialHost := ""
	if parsedInitial, parseErr := url.Parse(strings.TrimSpace(downloadURL)); parseErr == nil {
		initialHost = parsedInitial.Hostname()
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = defaultUserAgent()
	}

	dlCtx, cancel := context.WithTimeout(ctx, defaultDownloadResolveTimeout)
	defer cancel()

	client := cloneHTTPClientNoRedirect(baseClient)
	currentURL := strings.TrimSpace(downloadURL)

	for hop := 0; hop <= maxDownloadRedirects; hop++ {
		req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, currentURL, nil)
		if err != nil {
			return resolvedDownload{}, fmt.Errorf("build download request: %w", err)
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/x-bittorrent, application/octet-stream, */*")

		resp, err := client.Do(req)
		if err != nil {
			return resolvedDownload{}, fmt.Errorf("fetch download URL: %w", err)
		}

		if isRedirectStatus(resp.StatusCode) {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()

			if loc == "" {
				return resolvedDownload{}, fmt.Errorf("redirect HTTP %d missing Location header", resp.StatusCode)
			}
			if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
				return parseResolvedMagnet(loc, fallbackName)
			}
			nextURL, err := req.URL.Parse(loc)
			if err != nil {
				return resolvedDownload{}, fmt.Errorf("invalid redirect location: %w", err)
			}
			scheme := strings.ToLower(nextURL.Scheme)
			if scheme != "http" && scheme != "https" {
				return resolvedDownload{}, fmt.Errorf("unsupported redirect scheme %q", nextURL.Scheme)
			}
			if err := validateDownloadRedirectHop(initialHost, nextURL); err != nil {
				return resolvedDownload{}, err
			}
			currentURL = nextURL.String()
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			return resolvedDownload{}, fmt.Errorf("download endpoint returned HTTP %d", resp.StatusCode)
		}

		body, readErr := readBoundedBody(resp.Body, maxTorrentFileBytes)
		_ = resp.Body.Close()
		if readErr != nil {
			return resolvedDownload{}, fmt.Errorf("read download response: %w", readErr)
		}

		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			return resolvedDownload{}, errors.New("empty download response")
		}
		if len(trimmed) >= len("magnet:?") && strings.EqualFold(string(trimmed[:len("magnet:?")]), "magnet:?") {
			return parseResolvedMagnet(string(trimmed), fallbackName)
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "bittorrent") || body[0] == 'd' {
			res, err := parseTorrentMetainfo(body, fallbackName)
			if err != nil {
				return resolvedDownload{}, err
			}
			res.TorrentBytes = append([]byte(nil), body...)
			return res, nil
		}

		return resolvedDownload{}, fmt.Errorf("response (content-type %q) is not a magnet redirect or bencoded .torrent file", resp.Header.Get("Content-Type"))
	}

	return resolvedDownload{}, fmt.Errorf("exceeded %d redirects resolving download URL", maxDownloadRedirects)
}

// validateDownloadRedirectHop refuses redirects that would turn a user-configured
// indexer download URL into an SSRF probe of the local host or cloud metadata.
// Loopback/private targets remain allowed only when the configured URL was
// already local (for example a local Jackett/Prowlarr endpoint).
func validateDownloadRedirectHop(initialHost string, next *url.URL) error {
	if next == nil {
		return errors.New("redirect missing target")
	}
	host := strings.TrimSpace(next.Hostname())
	if host == "" {
		return errors.New("redirect missing host")
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		// DNS names are resolved by the transport; only literal-IP hardening is
		// possible here without a custom dialer.
		return nil
	}
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return errors.New("download redirect points at a non-public address")
	}
	if ip.IsLoopback() || ip.IsPrivate() {
		if !isLocalDownloadHost(initialHost) {
			return errors.New("download redirect points at a private address")
		}
	}
	return nil
}

func isLocalDownloadHost(host string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(host))
	if trimmed == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(trimmed, "[]"))
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

// MaxSourceMetainfoBytes is the Core M18.1 cap for hash-verified metainfo. The
// client never sends a larger blob to the daemon.
const MaxSourceMetainfoBytes = 2 << 20

// Sentinel errors for client-side metainfo verification. Callers map them to
// local audit categories, never to a requester-visible reason code.
var (
	ErrMetainfoTooLarge = errors.New("torrent metainfo is too large")
	ErrMetainfoInvalid  = errors.New("invalid torrent metainfo")
	ErrMetainfoMismatch = errors.New("torrent metainfo does not match the requested info hash")
)

// torrentInfoHashes parses raw .torrent bytes and returns the v1 (SHA-1) and v2
// (SHA-256) info hashes it can compute. At least one is always non-empty for a
// parseable torrent.
func torrentInfoHashes(raw []byte) (v1, v2 string, err error) {
	if len(raw) == 0 {
		return "", "", fmt.Errorf("%w: empty input", ErrMetainfoInvalid)
	}
	if len(raw) > MaxSourceMetainfoBytes {
		return "", "", ErrMetainfoTooLarge
	}
	res, perr := parseTorrentMetainfo(raw, "")
	if perr != nil {
		return "", "", fmt.Errorf("%w: %v", ErrMetainfoInvalid, perr)
	}
	if res.InfoHash == "" && res.InfoHashV2Hex == "" {
		return "", "", fmt.Errorf("%w: no info hash", ErrMetainfoInvalid)
	}
	primary := strings.ToLower(res.InfoHash)
	v2 = strings.ToLower(res.InfoHashV2Hex)
	v1 = primary
	if len(v1) == 64 {
		// parseTorrentMetainfo falls back to the v2 hash as the primary hash for
		// v2-only torrents; keep v1 empty so callers cannot mistake it for v1.
		if v2 == "" {
			v2 = v1
		}
		v1 = ""
	}
	return v1, v2, nil
}

// TorrentInfoHashes exposes the parsed v1/v2 info hashes for callers that only
// need the hashes (tests, cache inspection). It is not a verification helper.
func TorrentInfoHashes(raw []byte) (v1, v2 string, err error) {
	return torrentInfoHashes(raw)
}

// VerifyTorrentMetainfo parses raw .torrent bytes and checks them against the
// requested info hash (40-hex v1 or 64-hex v2). It returns the normalised v1/v2
// hashes so callers can cache under the v1 key. The blob is never forwarded on
// error; peerpolisd's own verification remains the authority.
func VerifyTorrentMetainfo(raw []byte, infoHash string) (v1, v2 string, err error) {
	hash := normalizeInfoHash(infoHash)
	if len(hash) != 40 && len(hash) != 64 {
		return "", "", fmt.Errorf("%w: invalid info hash length", ErrMetainfoInvalid)
	}
	if !isValidInfoHash(hash) {
		return "", "", fmt.Errorf("%w: invalid info hash", ErrMetainfoInvalid)
	}
	v1, v2, err = torrentInfoHashes(raw)
	if err != nil {
		return "", "", err
	}
	if len(hash) == 40 {
		if v1 == "" || !strings.EqualFold(v1, hash) {
			return v1, v2, ErrMetainfoMismatch
		}
		return v1, v2, nil
	}
	if v2 == "" || !strings.EqualFold(v2, hash) {
		return v1, v2, ErrMetainfoMismatch
	}
	return v1, v2, nil
}

// FetchTorrentFileBytes fetches a candidate/indexer download URL and returns the
// raw bencoded .torrent bytes. A magnet redirect (no torrent file) yields an
// error; callers fall back to a hash-only request. URLs and bodies are never
// logged. The result is bounded by MaxSourceMetainfoBytes.
func FetchTorrentFileBytes(ctx context.Context, client *http.Client, downloadURL string) ([]byte, error) {
	if strings.TrimSpace(downloadURL) == "" {
		return nil, errors.New("empty download URL")
	}
	res, err := resolveDownloadURL(ctx, client, "", downloadURL, "")
	if err != nil {
		return nil, err
	}
	if len(res.TorrentBytes) == 0 {
		return nil, errors.New("download URL did not return torrent metadata")
	}
	if len(res.TorrentBytes) > MaxSourceMetainfoBytes {
		return nil, errors.New("torrent metadata is too large")
	}
	return res.TorrentBytes, nil
}

func cloneHTTPClientNoRedirect(baseClient *http.Client) *http.Client {
	cloned := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if baseClient != nil {
		cloned.Transport = baseClient.Transport
		cloned.Jar = baseClient.Jar
	}
	return cloned
}

func isRedirectStatus(code int) bool {
	switch code {
	case http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func parseResolvedMagnet(rawMagnet, fallbackName string) (resolvedDownload, error) {
	cleaned := strings.TrimSpace(rawMagnet)
	if !strings.HasPrefix(strings.ToLower(cleaned), "magnet:") {
		return resolvedDownload{}, errors.New("not a magnet URI")
	}
	// Some Jackett indexers emit unescaped spaces in Location: magnet:?...&dn=... headers.
	sanitized := strings.ReplaceAll(cleaned, " ", "%20")

	var v1Hash, v2Hash string
	if m := reBTIHHex.FindStringSubmatch(cleaned); len(m) == 2 {
		v1Hash = strings.ToLower(m[1])
	} else if m := reBTIHB32.FindStringSubmatch(cleaned); len(m) == 2 {
		v1Hash = normalizeInfoHash(m[1])
	}
	if m := reBTMHHex.FindStringSubmatch(cleaned); len(m) == 2 {
		v2Hash = strings.ToLower(m[1])
	}

	primaryHash := v1Hash
	if primaryHash == "" {
		primaryHash = v2Hash
	}
	if primaryHash == "" {
		return resolvedDownload{}, errors.New("magnet redirect missing valid btih or btmh infohash")
	}

	trackers := collectTrackers(nil, nil, sanitized)
	displayName := strings.TrimSpace(fallbackName)
	if parsed, err := url.Parse(sanitized); err == nil {
		if dn := strings.TrimSpace(parsed.Query().Get("dn")); dn != "" {
			displayName = dn
		}
	}

	// Ensure magnet URI has normalized infohash/encoding if original had raw spaces.
	magnetURI := sanitized
	if _, err := url.Parse(magnetURI); err != nil {
		magnetURI = buildHybridMagnetURI(v1Hash, v2Hash, displayName, trackers)
	}

	return resolvedDownload{
		MagnetURI:     magnetURI,
		InfoHash:      primaryHash,
		InfoHashV2Hex: v2Hash,
		Trackers:      trackers,
		DisplayName:   displayName,
		Method:        "redirect_magnet",
	}, nil
}

// parseTorrentMetainfo parses a raw bencoded .torrent payload in pure Go,
// hashing the exact raw byte slice of the "info" dictionary to compute SHA-1 (v1)
// and/or SHA-256 (v2) infohashes and extracting announce/announce-list trackers.
func parseTorrentMetainfo(raw []byte, fallbackName string) (resolvedDownload, error) {
	res, _, err := parseTorrentMetainfoDetails(raw, fallbackName)
	return res, err
}

func parseTorrentMetainfoDetails(raw []byte, fallbackName string) (resolvedDownload, parsedInfoMeta, error) {
	if len(raw) < 2 || raw[0] != 'd' {
		return resolvedDownload{}, parsedInfoMeta{}, errors.New("invalid .torrent file: expected bencoded dictionary")
	}

	p := &bencodeParser{data: raw}
	p.pos = 1 // consume opening 'd'

	var (
		trackers    []string
		infoStart   = -1
		infoEnd     = -1
		infoMeta    parsedInfoMeta
		hasPieces   bool
		hasFileTree bool
		metaVersion int64
	)

	for {
		if p.pos >= len(p.data) {
			return resolvedDownload{}, parsedInfoMeta{}, errors.New("invalid .torrent file: unexpected EOF in root dictionary")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			break
		}

		keyBytes, err := p.readString()
		if err != nil {
			return resolvedDownload{}, parsedInfoMeta{}, fmt.Errorf("invalid .torrent root key: %w", err)
		}
		key := string(keyBytes)

		switch key {
		case "announce":
			val, err := p.readString()
			if err != nil {
				return resolvedDownload{}, parsedInfoMeta{}, fmt.Errorf("invalid .torrent announce: %w", err)
			}
			if tr := strings.TrimSpace(string(val)); tr != "" {
				trackers = append(trackers, tr)
			}
		case "announce-list":
			listTrackers, err := p.readAnnounceList()
			if err != nil {
				return resolvedDownload{}, parsedInfoMeta{}, fmt.Errorf("invalid .torrent announce-list: %w", err)
			}
			trackers = append(trackers, listTrackers...)
		case "info":
			infoStart = p.pos
			infoMeta, err = p.readInfoDict()
			if err != nil {
				return resolvedDownload{}, parsedInfoMeta{}, fmt.Errorf("invalid .torrent info dictionary: %w", err)
			}
			infoEnd = p.pos
			hasPieces = infoMeta.hasPieces
			hasFileTree = infoMeta.hasFileTree
			metaVersion = infoMeta.metaVersion
		default:
			if err := p.skipValue(0); err != nil {
				return resolvedDownload{}, parsedInfoMeta{}, fmt.Errorf("invalid .torrent field %q: %w", key, err)
			}
		}
	}

	if infoStart < 0 || infoEnd <= infoStart || infoEnd > len(raw) {
		return resolvedDownload{}, parsedInfoMeta{}, errors.New("invalid .torrent file: missing info dictionary")
	}

	rawInfo := raw[infoStart:infoEnd]
	hasV1 := hasPieces
	hasV2 := metaVersion == 2 || hasFileTree
	if !hasV1 && !hasV2 {
		hasV1 = true
	}

	var v1Hex, v2Hex string
	if hasV1 {
		sum := sha1.Sum(rawInfo)
		v1Hex = hex.EncodeToString(sum[:])
	}
	if hasV2 {
		sum := sha256.Sum256(rawInfo)
		v2Hex = hex.EncodeToString(sum[:])
	}

	primaryHash := v1Hex
	if primaryHash == "" {
		primaryHash = v2Hex
	}
	cleanTrackers := dedupNonEmptyStrings(trackers)
	displayName := firstNonEmpty(infoMeta.nameUTF8, infoMeta.name, fallbackName)
	magnet := buildHybridMagnetURI(v1Hex, v2Hex, displayName, cleanTrackers)

	return resolvedDownload{
		MagnetURI:     magnet,
		InfoHash:      primaryHash,
		InfoHashV2Hex: v2Hex,
		Trackers:      cleanTrackers,
		DisplayName:   displayName,
		Method:        "torrent_file",
	}, infoMeta, nil
}

type parsedTorrentFile struct {
	length   int64
	path     []string
	pathUTF8 []string
	attr     string
}

type parsedInfoMeta struct {
	name        string
	nameUTF8    string
	hasPieces   bool
	hasFileTree bool
	metaVersion int64
	length      int64
	hasLength   bool
	files       []parsedTorrentFile
}

// ParseTorrentFileList is the pure-Go zero-network fallback used when the
// daemon is unavailable or rejects a verified local metainfo blob. It mirrors
// the daemon's AudioOnly response: audio files keep their canonical zero-based
// file_index, counts are reported before filtering, and padding files are
// skipped. It also reports whether the metainfo contains a sibling .cue file.
func ParseTorrentFileList(raw []byte, expectedHash string) (*pbv1.InspectExternalTorrentResponse, bool, error) {
	if len(raw) == 0 {
		return nil, false, ErrMetainfoInvalid
	}
	if len(raw) > MaxSourceMetainfoBytes {
		return nil, false, ErrMetainfoTooLarge
	}
	if _, _, err := VerifyTorrentMetainfo(raw, expectedHash); err != nil {
		return nil, false, err
	}
	res, meta, err := parseTorrentMetainfoDetails(raw, "")
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrMetainfoInvalid, err)
	}
	type fullFile struct {
		index int32
		path  string
		size  uint64
	}
	all := make([]fullFile, 0, len(meta.files)+1)
	if len(meta.files) == 0 {
		name := firstNonEmpty(meta.nameUTF8, meta.name, res.DisplayName)
		if name != "" && meta.hasLength {
			all = append(all, fullFile{index: 0, path: path.Clean(name), size: uint64(max(meta.length, int64(0)))})
		}
	} else {
		for i, f := range meta.files {
			if strings.Contains(f.attr, "p") {
				continue
			}
			parts := f.pathUTF8
			if len(parts) == 0 {
				parts = f.path
			}
			if len(parts) == 0 {
				continue
			}
			cleanParts := make([]string, 0, len(parts))
			for _, seg := range parts {
				seg = strings.TrimSpace(seg)
				if seg == "" || seg == "." || seg == ".." {
					continue
				}
				cleanParts = append(cleanParts, seg)
			}
			if len(cleanParts) == 0 {
				continue
			}
			all = append(all, fullFile{
				index: int32(i),
				path:  strings.Join(cleanParts, "/"),
				size:  uint64(max(f.length, int64(0))),
			})
		}
	}
	total := len(all)
	audio := make([]*pbv1.ExternalTorrentFile, 0, total)
	hasCue := false
	for _, f := range all {
		if strings.EqualFold(path.Ext(f.path), ".cue") {
			hasCue = true
		}
		if _, ok := allowedAudioExtensions[strings.ToLower(path.Ext(f.path))]; !ok {
			continue
		}
		audio = append(audio, &pbv1.ExternalTorrentFile{
			FileIndex: f.index,
			Path:      f.path,
			SizeBytes: f.size,
		})
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       res.InfoHash,
		TorrentName:    firstNonEmpty(meta.nameUTF8, meta.name, res.DisplayName),
		Files:          audio,
		TotalFileCount: uint32(total),
		AudioFileCount: uint32(len(audio)),
	}, hasCue, nil
}

func TorrentMetainfoHasCue(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	_, meta, err := parseTorrentMetainfoDetails(raw, "")
	if err != nil {
		return false
	}
	for _, f := range meta.files {
		parts := f.pathUTF8
		if len(parts) == 0 {
			parts = f.path
		}
		if len(parts) == 0 {
			continue
		}
		if strings.EqualFold(path.Ext(parts[len(parts)-1]), ".cue") {
			return true
		}
	}
	return false
}

type bencodeParser struct {
	data []byte
	pos  int
}

func (p *bencodeParser) readString() ([]byte, error) {
	if p.pos >= len(p.data) {
		return nil, errors.New("unexpected EOF reading string length")
	}
	if p.data[p.pos] < '0' || p.data[p.pos] > '9' {
		return nil, fmt.Errorf("expected string length digit at offset %d", p.pos)
	}
	colon := bytes.IndexByte(p.data[p.pos:], ':')
	if colon <= 0 {
		return nil, fmt.Errorf("missing colon in byte string at offset %d", p.pos)
	}
	lenStr := string(p.data[p.pos : p.pos+colon])
	strLen, err := strconv.Atoi(lenStr)
	if err != nil || strLen < 0 {
		return nil, fmt.Errorf("invalid string length %q", lenStr)
	}
	start := p.pos + colon + 1
	end := start + strLen
	if end < start || end > len(p.data) {
		return nil, fmt.Errorf("byte string length %d exceeds input bounds", strLen)
	}
	p.pos = end
	return p.data[start:end], nil
}

func (p *bencodeParser) readInt() (int64, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'i' {
		return 0, fmt.Errorf("expected integer 'i' at offset %d", p.pos)
	}
	end := bytes.IndexByte(p.data[p.pos+1:], 'e')
	if end <= 0 {
		return 0, fmt.Errorf("unterminated integer at offset %d", p.pos)
	}
	rawNum := string(p.data[p.pos+1 : p.pos+1+end])
	val, err := strconv.ParseInt(rawNum, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid bencode integer %q: %w", rawNum, err)
	}
	p.pos = p.pos + 1 + end + 1
	return val, nil
}

func (p *bencodeParser) readAnnounceList() ([]string, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'l' {
		return nil, p.skipValue(0)
	}
	p.pos++ // consume 'l'
	var out []string
	for {
		if p.pos >= len(p.data) {
			return nil, errors.New("unterminated announce-list")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			return out, nil
		}
		if p.data[p.pos] == 'l' {
			p.pos++ // consume inner tier 'l'
			for {
				if p.pos >= len(p.data) {
					return nil, errors.New("unterminated announce-list tier")
				}
				if p.data[p.pos] == 'e' {
					p.pos++
					break
				}
				if p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
					b, err := p.readString()
					if err != nil {
						return nil, err
					}
					if tr := strings.TrimSpace(string(b)); tr != "" {
						out = append(out, tr)
					}
				} else if err := p.skipValue(1); err != nil {
					return nil, err
				}
			}
		} else if p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			// Be tolerant of flat announce-list encodings.
			b, err := p.readString()
			if err != nil {
				return nil, err
			}
			if tr := strings.TrimSpace(string(b)); tr != "" {
				out = append(out, tr)
			}
		} else if err := p.skipValue(1); err != nil {
			return nil, err
		}
	}
}

func (p *bencodeParser) readInfoDict() (parsedInfoMeta, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'd' {
		return parsedInfoMeta{}, fmt.Errorf("expected info dictionary at offset %d", p.pos)
	}
	p.pos++ // consume 'd'

	var meta parsedInfoMeta
	for {
		if p.pos >= len(p.data) {
			return parsedInfoMeta{}, errors.New("unexpected EOF in info dictionary")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			return meta, nil
		}

		keyBytes, err := p.readString()
		if err != nil {
			return parsedInfoMeta{}, err
		}
		key := string(keyBytes)

		switch key {
		case "name":
			if p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
				val, err := p.readString()
				if err != nil {
					return parsedInfoMeta{}, err
				}
				meta.name = strings.TrimSpace(string(val))
			} else if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		case "name.utf-8":
			if p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
				val, err := p.readString()
				if err != nil {
					return parsedInfoMeta{}, err
				}
				meta.nameUTF8 = strings.TrimSpace(string(val))
			} else if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		case "length":
			if p.pos < len(p.data) && p.data[p.pos] == 'i' {
				v, err := p.readInt()
				if err != nil {
					return parsedInfoMeta{}, err
				}
				meta.length = v
				meta.hasLength = true
			} else if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		case "files":
			files, err := p.readTorrentFilesList()
			if err != nil {
				return parsedInfoMeta{}, err
			}
			meta.files = files
		case "pieces":
			meta.hasPieces = true
			if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		case "file tree":
			meta.hasFileTree = true
			if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		case "meta version":
			if p.pos < len(p.data) && p.data[p.pos] == 'i' {
				v, err := p.readInt()
				if err != nil {
					return parsedInfoMeta{}, err
				}
				meta.metaVersion = v
			} else if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		default:
			if err := p.skipValue(1); err != nil {
				return parsedInfoMeta{}, err
			}
		}
	}
}

func (p *bencodeParser) readTorrentFilesList() ([]parsedTorrentFile, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'l' {
		return nil, p.skipValue(1)
	}
	p.pos++
	out := make([]parsedTorrentFile, 0)
	for {
		if p.pos >= len(p.data) {
			return nil, errors.New("unterminated files list")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			return out, nil
		}
		if p.data[p.pos] != 'd' {
			if err := p.skipValue(1); err != nil {
				return nil, err
			}
			continue
		}
		file, err := p.readTorrentFileDict()
		if err != nil {
			return nil, err
		}
		out = append(out, file)
	}
}

func (p *bencodeParser) readTorrentFileDict() (parsedTorrentFile, error) {
	p.pos++ // consume 'd'
	var file parsedTorrentFile
	for {
		if p.pos >= len(p.data) {
			return parsedTorrentFile{}, errors.New("unexpected EOF in file dictionary")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			return file, nil
		}
		keyBytes, err := p.readString()
		if err != nil {
			return parsedTorrentFile{}, err
		}
		switch string(keyBytes) {
		case "length":
			if p.pos < len(p.data) && p.data[p.pos] == 'i' {
				v, err := p.readInt()
				if err != nil {
					return parsedTorrentFile{}, err
				}
				file.length = v
			} else if err := p.skipValue(1); err != nil {
				return parsedTorrentFile{}, err
			}
		case "path":
			parts, err := p.readStringList()
			if err != nil {
				return parsedTorrentFile{}, err
			}
			file.path = parts
		case "path.utf-8":
			parts, err := p.readStringList()
			if err != nil {
				return parsedTorrentFile{}, err
			}
			file.pathUTF8 = parts
		case "attr":
			if p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
				val, err := p.readString()
				if err != nil {
					return parsedTorrentFile{}, err
				}
				file.attr = string(val)
			} else if err := p.skipValue(1); err != nil {
				return parsedTorrentFile{}, err
			}
		default:
			if err := p.skipValue(1); err != nil {
				return parsedTorrentFile{}, err
			}
		}
	}
}

func (p *bencodeParser) readStringList() ([]string, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'l' {
		return nil, p.skipValue(1)
	}
	p.pos++
	out := make([]string, 0)
	for {
		if p.pos >= len(p.data) {
			return nil, errors.New("unterminated string list")
		}
		if p.data[p.pos] == 'e' {
			p.pos++
			return out, nil
		}
		if p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			b, err := p.readString()
			if err != nil {
				return nil, err
			}
			out = append(out, string(b))
			continue
		}
		if err := p.skipValue(1); err != nil {
			return nil, err
		}
	}
}

func (p *bencodeParser) skipValue(depth int) error {
	if depth > maxBencodeDepth {
		return errors.New("bencode nesting depth exceeded")
	}
	if p.pos >= len(p.data) {
		return errors.New("unexpected EOF in bencode value")
	}
	switch p.data[p.pos] {
	case 'i':
		_, err := p.readInt()
		return err
	case 'l':
		p.pos++
		for {
			if p.pos >= len(p.data) {
				return errors.New("unterminated bencode list")
			}
			if p.data[p.pos] == 'e' {
				p.pos++
				return nil
			}
			if err := p.skipValue(depth + 1); err != nil {
				return err
			}
		}
	case 'd':
		p.pos++
		for {
			if p.pos >= len(p.data) {
				return errors.New("unterminated bencode dictionary")
			}
			if p.data[p.pos] == 'e' {
				p.pos++
				return nil
			}
			if _, err := p.readString(); err != nil {
				return err
			}
			if err := p.skipValue(depth + 1); err != nil {
				return err
			}
		}
	default:
		if p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			_, err := p.readString()
			return err
		}
		return fmt.Errorf("unexpected bencode token %q at offset %d", p.data[p.pos], p.pos)
	}
}

// redactURLForLog masks API keys, tokens, passkeys, and credentials in URLs before logging.
func redactURLForLog(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "[invalid-url]"
	}
	if parsed.User != nil {
		if _, hasPass := parsed.User.Password(); hasPass {
			parsed.User = url.UserPassword(parsed.User.Username(), "REDACTED")
		}
	}
	q := parsed.Query()
	changed := false
	for k := range q {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "key") ||
			strings.Contains(lower, "token") ||
			strings.Contains(lower, "pass") ||
			strings.Contains(lower, "secret") ||
			strings.Contains(lower, "auth") {
			q.Set(k, "REDACTED")
			changed = true
		}
	}
	if changed {
		parsed.RawQuery = q.Encode()
	}
	return parsed.String()
}
