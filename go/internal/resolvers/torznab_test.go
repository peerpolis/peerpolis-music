package resolvers

import (
	"context"
	"net/http"
	"net/http/httptest"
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
