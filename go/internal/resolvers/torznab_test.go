package resolvers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

const sampleTorznabXML = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Local Jackett Audio</title>
    <item>
      <title>Daft Punk - Discovery (2001) [FLAC 16bit]</title>
      <size>412000000</size>
      <category>3040</category>
      <enclosure url="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&amp;dn=Discovery" length="412000000" type="application/x-bittorrent"/>
      <torznab:attr name="seeders" value="64"/>
      <torznab:attr name="peers" value="70"/>
      <torznab:attr name="size" value="412000000"/>
      <torznab:attr name="magneturl" value="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&amp;dn=Discovery&amp;tr=http%3A%2F%2Ftracker.local%2Fannounce"/>
      <torznab:attr name="infohash" value="AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"/>
    </item>
    <item>
      <title>Daft Punk - Discovery [MP3 320kbps]</title>
      <link>magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&amp;dn=DiscoveryMP3</link>
      <category>3000</category>
      <torznab:attr name="seeders" value="15"/>
      <torznab:attr name="peers" value="18"/>
      <torznab:attr name="size" value="145000000"/>
    </item>
    <item>
      <title>Ignored Item Without Magnet Or Hash</title>
      <link>http://example.invalid/download/123.torrent</link>
    </item>
  </channel>
</rss>`

func TestTorznabResolverXMLParsingAndErrors(t *testing.T) {
	t.Parallel()

	var lastQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQuery = r.URL.RawQuery
		switch r.URL.Path {
		case "/torznab":
			if r.URL.Query().Get("apikey") != "test-api-key" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = w.Write([]byte(sampleTorznabXML))
		case "/fallback":
			if r.URL.Query().Get("t") == "music" {
				_, _ = w.Write([]byte(`<?xml version="1.0"?><error code="202" description="No such function"/>`))
				return
			}
			_, _ = w.Write([]byte(sampleTorznabXML))
		case "/badxml":
			_, _ = w.Write([]byte(`<rss><channel><item><title>broken`))
		case "/err500":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:            "tz-1",
		Name:          "Local Jackett",
		BaseURL:       srv.URL + "/torznab",
		APIKey:        "test-api-key",
		Categories:    "3000,3040",
		PriorityOrder: 2,
	}, srv.Client(), "")

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Digital Love",
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) != 2 {
		t.Fatalf("expected 2 valid candidates (ignoring non-magnet item), got %d: %+v", len(cands), cands)
	}
	if cands[0].InfoHash != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || cands[0].Codec != "FLAC" || cands[0].Seeders != 64 || cands[0].Leechers != 6 || cands[0].SizeBytes != 412000000 || !cands[0].RequiresInspect || len(cands[0].Trackers) != 1 {
		t.Fatalf("unexpected first torznab candidate: %+v", cands[0])
	}
	if cands[1].InfoHash != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || cands[1].Codec != "MP3" || cands[1].BitrateKbps != 320 || cands[1].Seeders != 15 || cands[1].Leechers != 3 {
		t.Fatalf("unexpected second torznab candidate: %+v", cands[1])
	}
	if lastQuery == "" {
		t.Fatal("expected query parameters to be sent")
	}

	// Fallback from t=music error 202 to t=search
	fallbackResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:      "tz-fb",
		Name:    "Fallback Indexer",
		BaseURL: srv.URL + "/fallback",
	}, srv.Client(), "")
	fbCands, err := fallbackResolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Digital Love",
		ArtistName: "Daft Punk",
	}, ResolveOptions{})
	if err != nil || len(fbCands) != 2 {
		t.Fatalf("Torznab t=search fallback failed: cands=%+v err=%v", fbCands, err)
	}

	// HTTP 500 error handling
	errResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:      "tz-500",
		Name:    "Broken Server",
		BaseURL: srv.URL + "/err500",
	}, srv.Client(), "")
	if _, err := errResolver.Resolve(context.Background(), metadata.TrackMeta{Title: "Song"}, ResolveOptions{}); err == nil {
		t.Fatal("expected error for HTTP 500")
	}

	// Malformed XML error handling
	badXMLResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:      "tz-badxml",
		Name:    "Bad XML",
		BaseURL: srv.URL + "/badxml",
	}, srv.Client(), "")
	if _, err := badXMLResolver.Resolve(context.Background(), metadata.TrackMeta{Title: "Song"}, ResolveOptions{}); err == nil {
		t.Fatal("expected error for malformed XML")
	}
}

func bencodeBytes(b []byte) []byte {
	return append([]byte(fmt.Sprintf("%d:", len(b))), b...)
}

func bencodeStr(s string) []byte {
	return bencodeBytes([]byte(s))
}

func bencodeInt(v int64) []byte {
	return []byte(fmt.Sprintf("i%de", v))
}

func bencodeList(items ...[]byte) []byte {
	var buf bytes.Buffer
	buf.WriteByte('l')
	for _, it := range items {
		buf.Write(it)
	}
	buf.WriteByte('e')
	return buf.Bytes()
}

type bencodeKV struct {
	key string
	val []byte
}

func bencodeDict(pairs ...bencodeKV) []byte {
	var buf bytes.Buffer
	buf.WriteByte('d')
	for _, kv := range pairs {
		buf.Write(bencodeStr(kv.key))
		buf.Write(kv.val)
	}
	buf.WriteByte('e')
	return buf.Bytes()
}

func TestTorznabResolverDownloadURL302MagnetRedirect(t *testing.T) {
	t.Parallel()

	const (
		hash1 = "1111111111111111111111111111111111111111"
		hash2 = "2222222222222222222222222222222222222222"
		hash3 = "3333333333333333333333333333333333333333"
		hash4 = "4444444444444444444444444444444444444444"
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.0/indexers/all/results/torznab/":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Local Jackett</title>
    <item>
      <title>Daft Punk - Discovery (2001) [FLAC]</title>
      <link>%s/dl/123?jackett_apikey=secret-dl-key&amp;file=discovery</link>
      <torznab:attr name="category" value="3000"/>
      <torznab:attr name="category" value="3040"/>
      <torznab:attr name="seeders" value="42"/>
      <torznab:attr name="peers" value="50"/>
      <torznab:attr name="size" value="410000000"/>
    </item>
    <item>
      <title>Daft Punk - Discovery (2001) [MP3 320]</title>
      <enclosure url="%s/dl/hop1?jackett_apikey=secret-dl-key" length="140000000" type="application/x-bittorrent"/>
      <torznab:attr name="seeders" value="18"/>
    </item>
    <item>
      <title>Daft Punk - Discovery [GUID Magnet]</title>
      <guid>magnet:?xt=urn:btih:%s&amp;dn=GUIDMagnet</guid>
      <torznab:attr name="seeders" value="12"/>
    </item>
    <item>
      <title>Daft Punk - Discovery [GUID Bare Hash]</title>
      <guid>%s</guid>
      <torznab:attr name="seeders" value="9"/>
    </item>
  </channel>
</rss>`, srv.URL, srv.URL, hash3, hash4)
		case "/dl/123":
			// Deliberately include unescaped spaces in dn= to verify manual redirect handling.
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+hash1+"&dn=Daft Punk Discovery&tr=udp%3A%2F%2Ftracker.local%3A6969%2Fannounce")
			w.WriteHeader(http.StatusFound)
		case "/dl/hop1":
			w.Header().Set("Location", "/dl/hop2")
			w.WriteHeader(http.StatusMovedPermanently)
		case "/dl/hop2":
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+hash2+"&tr=http%3A%2F%2Ftracker2.local%2Fannounce")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-jackett",
		Name:       "Local Jackett",
		BaseURL:    srv.URL + "/api/v2.0/indexers/all/results/torznab/",
		APIKey:     "super-secret-api-key",
		Categories: "3000,3040",
	}, srv.Client(), "").WithLogger(logger)

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Digital Love",
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(cands) != 4 {
		t.Fatalf("expected 4 resolved candidates, got %d: %+v", len(cands), cands)
	}

	byHash := make(map[string]StreamCandidate, len(cands))
	for _, c := range cands {
		byHash[c.InfoHash] = c
	}

	c1, ok := byHash[hash1]
	if !ok {
		t.Fatalf("missing 302 magnet redirect candidate %s in %+v", hash1, cands)
	}
	if !strings.HasPrefix(c1.MagnetURI, "magnet:?xt=urn:btih:"+hash1) || len(c1.Trackers) != 1 || c1.Codec != "FLAC" || c1.Seeders != 42 || !c1.RequiresInspect {
		t.Fatalf("unexpected c1: %+v", c1)
	}
	if c2, ok := byHash[hash2]; !ok || len(c2.Trackers) != 1 || c2.Codec != "MP3" {
		t.Fatalf("unexpected multi-hop redirect candidate c2: %+v (ok=%v)", c2, ok)
	}
	if _, ok := byHash[hash3]; !ok {
		t.Fatalf("missing GUID magnet candidate %s", hash3)
	}
	if c4, ok := byHash[hash4]; !ok || !strings.HasPrefix(c4.MagnetURI, "magnet:?xt=urn:btih:"+hash4) {
		t.Fatalf("unexpected GUID bare-hash candidate c4: %+v (ok=%v)", c4, ok)
	}

	// Verify API keys are redacted from all structured logs.
	logs := logBuf.String()
	if strings.Contains(logs, "super-secret-api-key") || strings.Contains(logs, "secret-dl-key") {
		t.Fatalf("API key leaked into logs:\n%s", logs)
	}
	if !strings.Contains(logs, "REDACTED") {
		t.Fatalf("expected REDACTED marker in logs:\n%s", logs)
	}
}

func TestTorznabResolverDownloadURLBencodedTorrent(t *testing.T) {
	t.Parallel()

	// 1. Synthetic BitTorrent v1 .torrent
	infoV1 := bencodeDict(
		bencodeKV{"files", bencodeList(
			bencodeDict(
				bencodeKV{"length", bencodeInt(34000000)},
				bencodeKV{"path", bencodeList(bencodeStr("03. Digital Love.flac"))},
			),
		)},
		bencodeKV{"name", bencodeStr("Daft Punk - Discovery (2001) [FLAC]")},
		bencodeKV{"piece length", bencodeInt(262144)},
		bencodeKV{"pieces", bencodeBytes(bytes.Repeat([]byte{0xab}, 20))},
	)
	sumV1 := sha1.Sum(infoV1)
	wantV1Hex := hex.EncodeToString(sumV1[:])
	torrentV1 := bencodeDict(
		bencodeKV{"announce", bencodeStr("http://tracker1.local/announce")},
		bencodeKV{"announce-list", bencodeList(
			bencodeList(bencodeStr("http://tracker1.local/announce"), bencodeStr("udp://tracker2.local:6969/announce")),
			bencodeList(bencodeStr("http://tracker3.local/announce")),
		)},
		bencodeKV{"info", infoV1},
	)

	// 2. Synthetic BitTorrent v2 (pure v2) .torrent
	infoV2 := bencodeDict(
		bencodeKV{"file tree", bencodeDict(
			bencodeKV{"03. Digital Love.flac", bencodeDict(
				bencodeKV{"", bencodeDict(bencodeKV{"length", bencodeInt(34000000)})},
			)},
		)},
		bencodeKV{"meta version", bencodeInt(2)},
		bencodeKV{"name", bencodeStr("Discovery v2")},
		bencodeKV{"piece length", bencodeInt(262144)},
	)
	sumV2 := sha256.Sum256(infoV2)
	wantV2Hex := hex.EncodeToString(sumV2[:])
	torrentV2 := bencodeDict(
		bencodeKV{"announce", bencodeStr("http://v2tracker.local/announce")},
		bencodeKV{"info", infoV2},
	)

	// 3. Synthetic Hybrid v1+v2 .torrent
	infoHybrid := bencodeDict(
		bencodeKV{"file tree", bencodeDict()},
		bencodeKV{"meta version", bencodeInt(2)},
		bencodeKV{"name", bencodeStr("Discovery Hybrid")},
		bencodeKV{"piece length", bencodeInt(262144)},
		bencodeKV{"pieces", bencodeBytes(bytes.Repeat([]byte{0xcd}, 20))},
	)
	sumHybV1 := sha1.Sum(infoHybrid)
	wantHybV1Hex := hex.EncodeToString(sumHybV1[:])
	sumHybV2 := sha256.Sum256(infoHybrid)
	wantHybV2Hex := hex.EncodeToString(sumHybV2[:])
	torrentHybrid := bencodeDict(
		bencodeKV{"announce", bencodeStr("http://hybrid.local/announce")},
		bencodeKV{"info", infoHybrid},
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torznab":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Bencode Jackett</title>
    <item>
      <title>Daft Punk - Discovery [FLAC v1]</title>
      <link>%s/dl/v1.torrent</link>
      <torznab:attr name="seeders" value="55"/>
    </item>
    <item>
      <title>Daft Punk - Discovery [FLAC v2]</title>
      <enclosure url="%s/dl/v2.torrent" type="application/x-bittorrent" length="300000000"/>
      <torznab:attr name="seeders" value="25"/>
    </item>
    <item>
      <title>Daft Punk - Discovery [FLAC Hybrid]</title>
      <link>%s/dl/hybrid.torrent</link>
      <torznab:attr name="seeders" value="35"/>
    </item>
    <item>
      <title>Broken HTML Login Page</title>
      <link>%s/dl/html</link>
      <torznab:attr name="seeders" value="99"/>
    </item>
  </channel>
</rss>`, srv.URL, srv.URL, srv.URL, srv.URL)
		case "/dl/v1.torrent":
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(torrentV1)
		case "/dl/v2.torrent":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(torrentV2)
		case "/dl/hybrid.torrent":
			w.Header().Set("Content-Type", "application/x-bittorrent")
			_, _ = w.Write(torrentHybrid)
		case "/dl/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>Login required</body></html>"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:      "tz-bencode",
		Name:    "Bencode Jackett",
		BaseURL: srv.URL + "/torznab",
	}, srv.Client(), "")

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Digital Love",
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("expected 3 valid .torrent candidates (skipping HTML page), got %d: %+v", len(cands), cands)
	}

	byHash := make(map[string]StreamCandidate, len(cands))
	for _, c := range cands {
		byHash[c.InfoHash] = c
	}

	cV1, ok := byHash[wantV1Hex]
	if !ok {
		t.Fatalf("expected v1 infohash %s, got %+v", wantV1Hex, cands)
	}
	if len(cV1.Trackers) != 3 || !strings.Contains(cV1.MagnetURI, "urn:btih:"+wantV1Hex) {
		t.Fatalf("unexpected v1 candidate: %+v", cV1)
	}

	cV2, ok := byHash[wantV2Hex]
	if !ok {
		t.Fatalf("expected v2 infohash %s, got %+v", wantV2Hex, cands)
	}
	if cV2.InfoHashV2Hex != wantV2Hex || !strings.Contains(cV2.MagnetURI, "urn:btmh:1220"+wantV2Hex) || len(cV2.Trackers) != 1 {
		t.Fatalf("unexpected v2 candidate: %+v", cV2)
	}

	cHyb, ok := byHash[wantHybV1Hex]
	if !ok {
		t.Fatalf("expected hybrid v1 infohash %s, got %+v", wantHybV1Hex, cands)
	}
	if cHyb.InfoHashV2Hex != wantHybV2Hex ||
		!strings.Contains(cHyb.MagnetURI, "urn:btih:"+wantHybV1Hex) ||
		!strings.Contains(cHyb.MagnetURI, "urn:btmh:1220"+wantHybV2Hex) {
		t.Fatalf("unexpected hybrid candidate: %+v", cHyb)
	}
}

func TestTorznabResolverAlbumAndDiscographyFallbackCascade(t *testing.T) {
	t.Parallel()

	const (
		albumHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		discHash  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		broadHash = "cccccccccccccccccccccccccccccccccccccccc"
	)

	var (
		mu      sync.Mutex
		queries []string
	)
	emptyRSS := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Empty</title></channel></rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		queries = append(queries, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()

		// Verify apikey is never duplicated.
		if len(q["apikey"]) != 1 || q.Get("apikey") != "clean-key" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if q.Get("cat") != "3000,3040" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/rss+xml")
		switch r.URL.Path {
		case "/album-fallback/":
			if q.Get("t") == "music" {
				_, _ = w.Write([]byte(emptyRSS))
				return
			}
			if q.Get("t") == "search" && q.Get("q") == "Daft Punk Discovery" {
				_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>Daft Punk - Discovery (2001) [FLAC]</title>
    <torznab:attr name="infohash" value="%s"/>
    <torznab:attr name="seeders" value="40"/>
  </item></channel>
</rss>`, albumHash)
				return
			}
			_, _ = w.Write([]byte(emptyRSS))

		case "/discography-fallback/":
			if q.Get("t") == "search" && strings.EqualFold(q.Get("q"), "Pink Floyd discography") {
				_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>Pink Floyd - Complete Discography (1967-2014) [FLAC]</title>
    <torznab:attr name="infohash" value="%s"/>
    <torznab:attr name="seeders" value="88"/>
  </item></channel>
</rss>`, discHash)
				return
			}
			_, _ = w.Write([]byte(emptyRSS))

		case "/artist-fallback/":
			if q.Get("t") == "search" && strings.EqualFold(q.Get("q"), "Radiohead") {
				_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>Radiohead - Complete Studio Works [FLAC]</title>
    <torznab:attr name="infohash" value="%s"/>
    <torznab:attr name="seeders" value="31"/>
  </item></channel>
</rss>`, broadHash)
				return
			}
			_, _ = w.Write([]byte(emptyRSS))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Base URL normalization + fallback from t=music (0 results) to t=search "Artist Album"
	//    (stripping "(Deluxe Edition)" from album name, collapsing /// and deduplicating ?APIKEY=).
	albumResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-alb",
		Name:       "Album Fallback",
		BaseURL:    srv.URL + "/album-fallback///?APIKEY=stale-key&t=caps",
		APIKey:     "clean-key",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := albumResolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Digital Love",
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery (Deluxe Edition)",
	}, ResolveOptions{})
	if err != nil || len(cands) != 1 || cands[0].InfoHash != albumHash {
		t.Fatalf("expected album fallback candidate %s, got cands=%+v err=%v", albumHash, cands, err)
	}

	// 2. Discography fallback (with apikey embedded in URL only, empty record.APIKey).
	discResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-disc",
		Name:       "Discography Fallback",
		BaseURL:    srv.URL + "/discography-fallback/?apikey=clean-key",
		Categories: "3000,3040",
	}, srv.Client(), "")

	discCands, err := discResolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Time",
		ArtistName: "Pink Floyd",
		AlbumTitle: "The Dark Side of the Moon",
	}, ResolveOptions{})
	if err != nil || len(discCands) != 1 || discCands[0].InfoHash != discHash {
		t.Fatalf("expected discography fallback candidate %s, got cands=%+v err=%v", discHash, discCands, err)
	}

	// 3. Broad artist fallback when discography query also returns 0.
	artistResolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-art",
		Name:       "Artist Fallback",
		BaseURL:    srv.URL + "/artist-fallback/",
		APIKey:     "clean-key",
		Categories: "3000,3040",
	}, srv.Client(), "")

	artCands, err := artistResolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Paranoid Android",
		ArtistName: "Radiohead",
		AlbumTitle: "OK Computer",
	}, ResolveOptions{})
	if err != nil || len(artCands) != 1 || artCands[0].InfoHash != broadHash {
		t.Fatalf("expected broad artist fallback candidate %s, got cands=%+v err=%v", broadHash, artCands, err)
	}

	// Verify NormalizeTorznabConfig preserves custom query params without duplicating apikey/t.
	normURL, effKey, err := NormalizeTorznabConfig("http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab///?apikey=abc123&t=caps&extended=1", "")
	if err != nil || effKey != "abc123" || normURL != "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/?extended=1" {
		t.Fatalf("unexpected NormalizeTorznabConfig result: url=%q key=%q err=%v", normURL, effKey, err)
	}
}

func TestSanitizeTorznabXML(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "unescaped jackett download query params",
			in:   `<link>http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&path=abc&file=Nirvana.torrent</link>`,
			want: `<link>http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&amp;path=abc&amp;file=Nirvana.torrent</link>`,
		},
		{
			name: "already escaped amp is not double escaped",
			in:   `<link>http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&amp;path=abc&amp;file=Nirvana.torrent</link>`,
			want: `<link>http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&amp;path=abc&amp;file=Nirvana.torrent</link>`,
		},
		{
			name: "preserves valid xml numeric and html entities",
			in:   `<title>Bj&ouml;rk &amp; Friends &lt;Live&gt; &quot;1&quot; &apos;99&apos; &#38; &#x26; &#x1F3B5; &ndash; FLAC</title>`,
			want: `<title>Bj&ouml;rk &amp; Friends &lt;Live&gt; &quot;1&quot; &apos;99&apos; &#38; &#x26; &#x1F3B5; &ndash; FLAC</title>`,
		},
		{
			name: "escapes unknown semicolon tokens and query semicolons",
			in:   `<link>http://127.0.0.1:9117/dl/?a=1&path;x&unknown;&&#xZZ;&#;&path=abc;def</link>`,
			want: `<link>http://127.0.0.1:9117/dl/?a=1&amp;path;x&amp;unknown;&amp;&amp;#xZZ;&amp;#;&amp;path=abc;def</link>`,
		},
		{
			name: "preserves cdata verbatim",
			in:   `<link><![CDATA[http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&path=abc&file=Nirvana.torrent]]></link>`,
			want: `<link><![CDATA[http://127.0.0.1:9117/dl/indexer/?jackett_apikey=k123&path=abc&file=Nirvana.torrent]]></link>`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := string(sanitizeTorznabXML([]byte(tc.in)))
			if got != tc.want {
				t.Fatalf("sanitizeTorznabXML mismatch:\n got: %s\nwant: %s", got, tc.want)
			}
			if strings.Contains(got, "&amp;amp;") {
				t.Fatalf("detected double-escaped ampersand in %s", got)
			}
		})
	}
}

func TestTorznabResolverUnescapedAmpersandsAndJackettPaths(t *testing.T) {
	t.Parallel()

	// Verify NormalizeTorznabConfig preserves both canonical Jackett paths and cleans redundant slashes.
	normCases := []struct {
		rawURL string
		apiKey string
		wantU  string
		wantK  string
	}{
		{
			rawURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/",
			apiKey: "k1",
			wantU:  "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/",
			wantK:  "k1",
		},
		{
			rawURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api",
			apiKey: "k2",
			wantU:  "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api",
			wantK:  "k2",
		},
		{
			rawURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab//api/?apikey=embedded-key&t=caps",
			apiKey: "",
			wantU:  "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api",
			wantK:  "embedded-key",
		},
		{
			rawURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results/",
			apiKey: "k3",
			wantU:  "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api",
			wantK:  "k3",
		},
		{
			rawURL: "http://127.0.0.1:9117/api/v2.0/indexers/all/results",
			apiKey: "k4",
			wantU:  "http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api",
			wantK:  "k4",
		},
		{
			rawURL: "http://127.0.0.1:9117/jackett/api/v2.0/indexers/tag:music/results/?apikey=k5&Query=nirvana&Category[]=3000",
			apiKey: "",
			wantU:  "http://127.0.0.1:9117/jackett/api/v2.0/indexers/tag:music/results/torznab/api",
			wantK:  "k5",
		},
	}
	for _, nc := range normCases {
		gotU, gotK, err := NormalizeTorznabConfig(nc.rawURL, nc.apiKey)
		if err != nil || gotU != nc.wantU || gotK != nc.wantK {
			t.Fatalf("NormalizeTorznabConfig(%q, %q) = (%q, %q, %v), want (%q, %q, nil)",
				nc.rawURL, nc.apiKey, gotU, gotK, err, nc.wantU, nc.wantK)
		}
	}

	const (
		hashUnescaped = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		hashEscaped   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		hashGUID      = "cccccccccccccccccccccccccccccccccccccccc"
	)

	var (
		mu            sync.Mutex
		seenFeedPaths = make(map[string]int)
		seenDLParams  = make(map[string]string)
		srv           *httptest.Server
	)

	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.0/indexers/all/results/torznab/", "/api/v2.0/indexers/all/results/torznab/api":
			mu.Lock()
			seenFeedPaths[r.URL.Path]++
			mu.Unlock()

			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			// Single-line minified Jackett RSS XML containing unescaped &path=...&file=...
			// alongside already-escaped &amp;path=... and bare '&' / HTML entity in titles.
			rawDLUnescaped := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&path=abc&file=Nirvana.torrent"
			rawDLEscaped := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&amp;path=def&amp;file=InUtero.torrent"
			rawDLGUID := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&path=ghi&file=Bleach.torrent"
			singleLineXML := fmt.Sprintf(
				`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>Local Jackett</title><item><title>Nirvana - Nevermind (1991) [FLAC]</title><link>%s</link><enclosure url="%s" length="350000000" type="application/x-bittorrent"/><torznab:attr name="seeders" value="42"/><torznab:attr name="peers" value="50"/><torznab:attr name="size" value="350000000"/></item><item><title>Nirvana - In Utero (1993) [FLAC]</title><link>%s</link><torznab:attr name="seeders" value="30"/><torznab:attr name="size" value="320000000"/></item><item><title>Nirvana & Friends &ndash; Bj&ouml;rk Tribute [FLAC]</title><guid>%s</guid><torznab:attr name="seeders" value="18"/><torznab:attr name="size" value="280000000"/></item></channel></rss>`,
				rawDLUnescaped, rawDLUnescaped, rawDLEscaped, rawDLGUID,
			)
			_, _ = w.Write([]byte(singleLineXML))

		case "/dl/indexer/":
			q := r.URL.Query()
			if q.Get("jackett_apikey") != "secret-dl-key" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			pathVal := q.Get("path")
			fileVal := q.Get("file")
			mu.Lock()
			seenDLParams[pathVal] = fileVal
			mu.Unlock()

			switch pathVal {
			case "abc":
				if fileVal != "Nirvana.torrent" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", "magnet:?xt=urn:btih:"+hashUnescaped+"&tr=udp%3A%2F%2Ftracker.local%3A6969%2Fannounce")
				w.WriteHeader(http.StatusFound)
			case "def":
				if fileVal != "InUtero.torrent" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", "magnet:?xt=urn:btih:"+hashEscaped)
				w.WriteHeader(http.StatusFound)
			case "ghi":
				if fileVal != "Bleach.torrent" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", "magnet:?xt=urn:btih:"+hashGUID)
				w.WriteHeader(http.StatusFound)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	wantUnescapedURL := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&path=abc&file=Nirvana.torrent"
	wantEscapedURL := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&path=def&file=InUtero.torrent"
	wantGUIDURL := srv.URL + "/dl/indexer/?jackett_apikey=secret-dl-key&path=ghi&file=Bleach.torrent"

	for _, suffix := range []string{
		"/api/v2.0/indexers/all/results/torznab/",
		"/api/v2.0/indexers/all/results/torznab/api",
	} {
		resolver := NewTorznabResolver(library.TorznabIndexerRecord{
			ID:         "tz-jackett-" + suffix,
			Name:       "Local Jackett",
			BaseURL:    srv.URL + suffix,
			APIKey:     "test-api-key",
			Categories: "3000,3040",
		}, srv.Client(), "")

		cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
			Title:      "Smells Like Teen Spirit",
			ArtistName: "Nirvana",
			AlbumTitle: "Nevermind",
		}, ResolveOptions{})
		if err != nil {
			t.Fatalf("Resolve(%s) failed: %v", suffix, err)
		}
		if len(cands) != 3 {
			t.Fatalf("Resolve(%s) expected 3 candidates, got %d: %+v", suffix, len(cands), cands)
		}

		byHash := make(map[string]StreamCandidate, len(cands))
		for _, c := range cands {
			byHash[c.InfoHash] = c
		}

		if c, ok := byHash[hashUnescaped]; !ok || c.DownloadURL != wantUnescapedURL {
			t.Fatalf("Resolve(%s) unescaped candidate mismatch: ok=%v got=%q want=%q", suffix, ok, c.DownloadURL, wantUnescapedURL)
		}
		if c, ok := byHash[hashEscaped]; !ok || c.DownloadURL != wantEscapedURL {
			t.Fatalf("Resolve(%s) already-escaped candidate mismatch (possible double-escape): ok=%v got=%q want=%q", suffix, ok, c.DownloadURL, wantEscapedURL)
		}
		if c, ok := byHash[hashGUID]; !ok || c.DownloadURL != wantGUIDURL || !strings.Contains(c.ReleaseTitle, "Nirvana & Friends") || !strings.Contains(c.ReleaseTitle, "Björk") {
			t.Fatalf("Resolve(%s) guid/html-entity candidate mismatch: ok=%v cand=%+v", suffix, ok, c)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if seenFeedPaths["/api/v2.0/indexers/all/results/torznab/"] == 0 {
		t.Fatal("expected request to /api/v2.0/indexers/all/results/torznab/")
	}
	if seenFeedPaths["/api/v2.0/indexers/all/results/torznab/api"] == 0 {
		t.Fatal("expected request to /api/v2.0/indexers/all/results/torznab/api")
	}
	if seenDLParams["abc"] != "Nirvana.torrent" || seenDLParams["def"] != "InUtero.torrent" || seenDLParams["ghi"] != "Bleach.torrent" {
		t.Fatalf("unexpected download query params received by server: %+v", seenDLParams)
	}
}

func TestTorznabResolverHTMLResponseErrorAndRedaction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		contentType string
		body        string
	}{
		{
			name:        "doctype html with text/html content-type",
			contentType: "text/html; charset=utf-8",
			body:        `<!DOCTYPE html><html><head><title>Jackett Login</title></head><body><a href="/api?apikey=super-secret-api-key&jackett_apikey=secret-dl-key">Sign in</a></body></html>`,
		},
		{
			name:        "html tag with text/plain content-type",
			contentType: "text/plain",
			body:        `<html><body>Login required for key super-secret-api-key (jackett_apikey=secret-dl-key)</body></html>`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu       sync.Mutex
				requests int
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests++
				mu.Unlock()
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			var logBuf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			resolver := NewTorznabResolver(library.TorznabIndexerRecord{
				ID:         "tz-html",
				Name:       "Local Jackett",
				BaseURL:    srv.URL + "/api/v2.0/indexers/all/results/torznab/",
				APIKey:     "super-secret-api-key",
				Categories: "3000,3040",
			}, srv.Client(), "").WithLogger(logger)

			_, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
				Title:      "Smells Like Teen Spirit",
				ArtistName: "Nirvana",
				AlbumTitle: "Nevermind",
			}, ResolveOptions{})
			if err == nil {
				t.Fatal("expected error for HTML response, got nil")
			}
			if !strings.Contains(err.Error(), "HTML instead of XML") {
				t.Fatalf("expected clear HTML diagnostic error, got: %v", err)
			}
			if strings.Contains(err.Error(), "XML syntax error") {
				t.Fatalf("error should not be a raw XML syntax error, got: %v", err)
			}

			mu.Lock()
			reqCount := requests
			mu.Unlock()
			if reqCount != 1 {
				t.Fatalf("expected HTML response to fail fast on 1 request, got %d requests", reqCount)
			}

			logs := logBuf.String()
			if !strings.Contains(logs, "body_prefix=") {
				t.Fatalf("expected body_prefix in structured logs:\n%s", logs)
			}
			if !strings.Contains(logs, "REDACTED") {
				t.Fatalf("expected REDACTED marker in structured logs:\n%s", logs)
			}
			if strings.Contains(logs, "super-secret-api-key") || strings.Contains(logs, "secret-dl-key") {
				t.Fatalf("API key leaked into structured logs:\n%s", logs)
			}
		})
	}
}

func TestTorznabResolverAutoUpgradesJackettJSONResultsURL(t *testing.T) {
	t.Parallel()

	const wantHash = "dddddddddddddddddddddddddddddddddddddddd"

	var (
		mu             sync.Mutex
		hitJSONPath    int
		hitTorznabPath int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.0/indexers/all/results/", "/api/v2.0/indexers/all/results":
			mu.Lock()
			hitJSONPath++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"Results":[{"Title":"Wrong JSON Endpoint"}],"Indexers":[{"Error":"at Foo.<SendAsync>d__1"}]}`))
		case "/api/v2.0/indexers/all/results/torznab/api":
			mu.Lock()
			hitTorznabPath++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="1.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>Local Jackett</title><item><title>Nirvana - Nevermind (1991) [FLAC]</title><torznab:attr name="infohash" value="%s"/><torznab:attr name="seeders" value="44"/><torznab:attr name="peers" value="50"/><torznab:attr name="size" value="350000000"/></item></channel></rss>`, wantHash)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	// Configure the exact Jackett JSON results URL that users accidentally save.
	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-jackett-json-url",
		Name:       "Local Jackett",
		BaseURL:    srv.URL + "/api/v2.0/indexers/all/results/",
		APIKey:     "super-secret-jackett-key",
		Categories: "3000,3040",
	}, srv.Client(), "").WithLogger(logger)

	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Smells Like Teen Spirit",
		ArtistName: "Nirvana",
		AlbumTitle: "Nevermind",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(cands) != 1 || cands[0].InfoHash != wantHash {
		t.Fatalf("expected upgraded Torznab candidate %s, got %+v", wantHash, cands)
	}

	mu.Lock()
	gotJSON, gotTorznab := hitJSONPath, hitTorznabPath
	mu.Unlock()
	if gotJSON != 0 {
		t.Fatalf("expected 0 requests to Jackett JSON /results/ path, got %d", gotJSON)
	}
	if gotTorznab == 0 {
		t.Fatal("expected request to upgraded /results/torznab/api path")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "normalized jackett json results url to torznab endpoint") {
		t.Fatalf("expected normalization log entry, got:\n%s", logs)
	}
	if strings.Contains(logs, "super-secret-jackett-key") {
		t.Fatalf("API key leaked into logs:\n%s", logs)
	}
}

func TestTorznabResolverJSONAndNonXMLResponseErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		contentType string
		body        string
		wantSubstr  string
	}{
		{
			name:        "json response containing SendAsync stack trace",
			contentType: "application/json; charset=utf-8",
			body:        `{"Results":[{"Title":"Unfiltered Book","Link":"http://127.0.0.1:9117/dl/?jackett_apikey=secret-dl-key&path=abc"}],"Indexers":[{"Error":"System.Exception at Foo.<SendAsync>d__1"}]}`,
			wantSubstr:  "JSON instead of XML",
		},
		{
			name:        "plain text non-xml response containing angle brackets",
			contentType: "text/plain; charset=utf-8",
			body:        `Failure in <SendAsync> for apikey=super-secret-api-key`,
			wantSubstr:  "non-XML response",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu       sync.Mutex
				requests int
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests++
				mu.Unlock()
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			var logBuf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			resolver := NewTorznabResolver(library.TorznabIndexerRecord{
				ID:         "tz-nonxml",
				Name:       "Custom Endpoint",
				BaseURL:    srv.URL + "/custom-endpoint",
				APIKey:     "super-secret-api-key",
				Categories: "3000,3040",
			}, srv.Client(), "").WithLogger(logger)

			_, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
				Title:      "Smells Like Teen Spirit",
				ArtistName: "Nirvana",
				AlbumTitle: "Nevermind",
			}, ResolveOptions{})
			if err == nil {
				t.Fatal("expected error for non-XML response, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantSubstr, err)
			}
			if strings.Contains(err.Error(), "SendAsync") {
				t.Fatalf("error should not leak raw <SendAsync> XML mismatch, got: %v", err)
			}

			mu.Lock()
			reqCount := requests
			mu.Unlock()
			if reqCount != 1 {
				t.Fatalf("expected non-XML response to fail fast on 1 request, got %d requests", reqCount)
			}

			logs := logBuf.String()
			if !strings.Contains(logs, "body_prefix=") || !strings.Contains(logs, "REDACTED") {
				t.Fatalf("expected redacted body_prefix in logs:\n%s", logs)
			}
			if strings.Contains(logs, "super-secret-api-key") || strings.Contains(logs, "secret-dl-key") {
				t.Fatalf("API key leaked into logs:\n%s", logs)
			}
		})
	}
}

func TestTorznabResolverNirvanaRelevanceFilterAndRanking(t *testing.T) {
	t.Parallel()

	const (
		nevermindHash = "1111111111111111111111111111111111111111"
		discogHash    = "2222222222222222222222222222222222222222"
	)

	var (
		mu             sync.Mutex
		observedParams []string
		emptyQCount    int
	)

	// Mirrors the live desktop Jackett feed bug where high-seeder unrelated recent uploads
	// flooded the response alongside lower-seeder exact Nirvana releases.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		observedParams = append(observedParams, r.URL.RawQuery)
		if strings.TrimSpace(q.Get("q")) == "" {
			emptyQCount++
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <title>Local Jackett</title>
    <item>
      <title>Eagles - On The Border (1974) [24bit FLAC]</title>
      <torznab:attr name="infohash" value="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"/>
      <torznab:attr name="seeders" value="540"/>
    </item>
    <item>
      <title>My Chemical Romance - The Black Parade (2006) [FLAC]</title>
      <torznab:attr name="infohash" value="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"/>
      <torznab:attr name="seeders" value="490"/>
    </item>
    <item>
      <title>LiSA - LANDER (2022) [24bit WEB FLAC]</title>
      <torznab:attr name="infohash" value="cccccccccccccccccccccccccccccccccccccccc"/>
      <torznab:attr name="seeders" value="380"/>
    </item>
    <item>
      <title>The Kinks - Lola Versus Powerman (1970) [FLAC]</title>
      <torznab:attr name="infohash" value="dddddddddddddddddddddddddddddddddddddddd"/>
      <torznab:attr name="seeders" value="310"/>
    </item>
    <item>
      <title>Kraftwerk - Trans-Europe Express (1977) [Remastered FLAC]</title>
      <torznab:attr name="infohash" value="eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"/>
      <torznab:attr name="seeders" value="620"/>
    </item>
    <item>
      <title>The Flower Kings - Look At You Now (2023) [FLAC]</title>
      <torznab:attr name="infohash" value="ffffffffffffffffffffffffffffffffffffffff"/>
      <torznab:attr name="seeders" value="275"/>
    </item>
    <item>
      <title>Nirvana - Complete Discography (1989-1994) [FLAC]</title>
      <torznab:attr name="infohash" value="%s"/>
      <torznab:attr name="seeders" value="85"/>
    </item>
    <item>
      <title>Nirvana - Nevermind (1991) [FLAC]</title>
      <torznab:attr name="infohash" value="%s"/>
      <torznab:attr name="seeders" value="14"/>
    </item>
  </channel>
</rss>`, discogHash, nevermindHash)
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:            "tz-jackett",
		Name:          "Local Jackett",
		BaseURL:       srv.URL + "/api/v2.0/indexers/all/results/torznab/",
		APIKey:        "test-key",
		Categories:    "3000,3040",
		PriorityOrder: 1,
	}, srv.Client(), "")

	fakeDaemon := &fakeDaemonClient{connected: true}
	streamResolver := NewStreamResolver(fakeDaemon, QualityLossless)
	streamResolver.RegisterExternalResolver(tz)

	res, err := streamResolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:       "Smells Like Teen Spirit",
		ArtistName:  "Nirvana",
		AlbumTitle:  "Nevermind",
		TrackNumber: 1,
		DurationMS:  301000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	mu.Lock()
	gotEmptyQ := emptyQCount
	gotParams := append([]string(nil), observedParams...)
	mu.Unlock()

	if gotEmptyQ != 0 {
		t.Fatalf("Torznab sent %d queries with empty q= (queries: %v)", gotEmptyQ, gotParams)
	}
	if len(gotParams) == 0 {
		t.Fatal("expected at least 1 Torznab search query")
	}

	// All 6 unrelated releases must be completely discarded; only the 2 Nirvana torrents survive.
	if len(res.Candidates) != 2 {
		t.Fatalf("expected exactly 2 relevant Nirvana candidates, got %d: %+v", len(res.Candidates), res.Candidates)
	}
	if res.Candidates[0].InfoHash != nevermindHash {
		t.Fatalf("expected exact album match Nevermind (%s, 14 seeds) ranked #1 ahead of higher-seeder Discography (%s, 85 seeds), got #1=%+v",
			nevermindHash, discogHash, res.Candidates[0])
	}
	if res.Candidates[1].InfoHash != discogHash {
		t.Fatalf("expected Discography (%s) ranked #2, got %+v", discogHash, res.Candidates[1])
	}
	if res.Candidates[0].RelevanceTier != RelevanceExactAlbumTrack || res.Candidates[1].RelevanceTier != RelevanceArtistCollection {
		t.Fatalf("unexpected relevance tiers: #1=%d #2=%d", res.Candidates[0].RelevanceTier, res.Candidates[1].RelevanceTier)
	}
}

func TestTorznabResolverCategoryRelaxationFallback(t *testing.T) {
	t.Parallel()

	const wantHash = "9999999999999999999999999999999999999999"
	emptyRSS := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel><title>Empty</title></channel></rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if strings.TrimSpace(q.Get("q")) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		// Simulate an indexer that returns 0 results for multi-cat 3000,3040 but returns hits for cat=3000.
		if q.Get("cat") == "3000" {
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel><item>
    <title>Nirvana - Nevermind (1991) [FLAC]</title>
    <torznab:attr name="infohash" value="%s"/>
    <torznab:attr name="seeders" value="22"/>
  </item></channel>
</rss>`, wantHash)
			return
		}
		_, _ = w.Write([]byte(emptyRSS))
	}))
	defer srv.Close()

	tz := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:         "tz-relax",
		Name:       "Strict Cat Indexer",
		BaseURL:    srv.URL + "/api",
		Categories: "3000,3040",
	}, srv.Client(), "")

	cands, err := tz.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Smells Like Teen Spirit",
		ArtistName: "Nirvana",
		AlbumTitle: "Nevermind",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if len(cands) != 1 || cands[0].InfoHash != wantHash {
		t.Fatalf("expected relaxed cat=3000 fallback candidate %s, got %+v", wantHash, cands)
	}
}
