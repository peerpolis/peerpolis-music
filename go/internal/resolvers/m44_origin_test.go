package resolvers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestM44OpenExternalTorrentSetsSwarmDeliveryAndPreservesOrigin(t *testing.T) {
	t.Parallel()

	idx := int32(0)
	fake := &fakeDaemonClient{connected: true}
	bridge := &mockExternalBridge{
		supported: true,
		openResp: &pbv1.OpenExternalPublicStreamResponse{
			StreamUrl: "http://127.0.0.1:17420/stream/external/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/0",
			FileIndex: 0,
			InfoHash:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			FilePath:  "01 - Track.flac",
		},
	}
	res := NewStreamResolver(fake, QualityLossless)
	res.SetExternalBridge(bridge)

	opened, err := res.OpenCandidate(context.Background(), StreamCandidate{
		CandidateID:  "torznab:jackett:aaa",
		Tier:         TierExternal,
		SourceLabel:  "Torznab Indexer",
		ProviderKind: ProviderKindTorznab,
		ProviderName: "Jackett",
		InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		FileIndex:    &idx,
	}, metadata.TrackMeta{Title: "Track", ArtistName: "Artist"}, "")
	if err != nil {
		t.Fatalf("OpenCandidate returned error: %v", err)
	}
	if opened.Candidate.Delivery != DeliverySwarm {
		t.Fatalf("Delivery = %q, want %q", opened.Candidate.Delivery, DeliverySwarm)
	}
	if opened.Candidate.ProviderKind != ProviderKindTorznab || opened.Candidate.ProviderName != "Jackett" {
		t.Fatalf("origin lost: kind=%q name=%q", opened.Candidate.ProviderKind, opened.Candidate.ProviderName)
	}
}

func TestM44TorznabCandidateDefaultsToSwarmDelivery(t *testing.T) {
	t.Parallel()

	payload := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>Daft Punk - Discovery [FLAC 24bit-96kHz]</title>
      <link>magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb</link>
      <category>3040</category>
      <torznab:attr name="seeders" value="12"/>
      <torznab:attr name="peers" value="15"/>
    </item>
  </channel>
</rss>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	resolver := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:            "jackett-1",
		Name:          "Jackett",
		BaseURL:       srv.URL,
		Categories:    "3000,3040",
		PriorityOrder: 1,
	}, srv.Client(), "")
	cands, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		ArtistName: "Daft Punk",
		AlbumTitle: "Discovery",
		Title:      "One More Time",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve failed: %v", err)
	}
	if len(cands) == 0 {
		t.Fatal("expected at least one torznab candidate")
	}
	b, _ := json.Marshal(cands[0])
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	if m["delivery"] != DeliverySwarm || m["provider_kind"] != ProviderKindTorznab || m["provider_name"] != "Jackett" {
		t.Fatalf("unexpected origin fields in JSON: %v", m)
	}
}
