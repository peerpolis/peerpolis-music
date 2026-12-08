package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

func TestM34SettingsRoundTripAndStreamResolveOrdering(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	// Default settings expose canonical source_order.
	gotSettings, code := h.call(t, "settings.get", map[string]any{})
	if code != "" {
		t.Fatalf("settings.get: %s", code)
	}
	pb, _ := gotSettings["playback"].(map[string]any)
	rawOrder, _ := pb["source_order"].([]any)
	if len(rawOrder) != 5 || rawOrder[0] != config.SourceKindArchive || rawOrder[1] != config.SourceKindDebridCached || rawOrder[4] != config.SourceKindYouTubeMusic {
		t.Fatalf("default playback.source_order = %v", rawOrder)
	}

	// Update source_order via settings.update (youtube_music appended last when omitted).
	updated, code := h.call(t, "settings.update", map[string]any{
		"playback": map[string]any{
			"source_order": []string{"public_swarm", "peerpolis_groups", "debrid_cached", "archive"},
		},
	})
	if code != "" {
		t.Fatalf("settings.update: %s", code)
	}
	upPB, _ := updated["playback"].(map[string]any)
	upOrder, _ := upPB["source_order"].([]any)
	if len(upOrder) != 5 || upOrder[0] != config.SourceKindPublicSwarm || upOrder[3] != config.SourceKindArchive || upOrder[4] != config.SourceKindYouTubeMusic {
		t.Fatalf("updated playback.source_order = %v", upOrder)
	}

	// stream.resolve reflects the active source_order and ordering_summary.
	res, code := h.call(t, "stream.resolve", map[string]any{
		"track": map[string]any{
			"title":       "Song",
			"artist_name": "Artist",
		},
	})
	if code != "" {
		t.Fatalf("stream.resolve: %s", code)
	}
	applied, _ := res["source_order_applied"].([]any)
	if len(applied) != 5 || applied[0] != config.SourceKindPublicSwarm || applied[4] != config.SourceKindYouTubeMusic {
		t.Fatalf("stream.resolve source_order_applied = %v", applied)
	}
	summary, _ := res["ordering_summary"].(string)
	if !strings.Contains(summary, "Public Swarm → PeerPolis Groups") {
		t.Fatalf("stream.resolve ordering_summary = %q", summary)
	}
}

func TestM34AlbumSourcesCachedSessionReRanksOnSettingsChange(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	arcSrc := resolvers.AlbumSource{
		SourceID: "src_arc", SourceKey: "external:archive:ia-1", Tier: resolvers.TierExternal,
		AvailabilityTier: metadata.AvailabilityExternal, Visibility: "PUBLIC_OPEN",
		ProviderKind: resolvers.ProviderKindArchive, Delivery: resolvers.DeliveryArchive,
		ArchiveIdentifier: "ia-1", ReleaseTitle: "Archive Release", Codec: "FLAC", Quality: "lossless",
		MatchedTracks: 1, TotalTracks: 1, Percent: 100, CoverageComplete: true, Downloadable: true,
	}
	grpSrc := resolvers.AlbumSource{
		SourceID: "src_grp", SourceKey: "group:pp:isolated:g1:album", Tier: resolvers.TierPrivateGroup,
		AvailabilityTier: metadata.AvailabilityPrivateGroup, Visibility: "ISOLATED", GroupID: "g1",
		ReleaseTitle: "Group Release", Codec: "FLAC", Quality: "lossless",
		MatchedTracks: 1, TotalTracks: 1, Percent: 100, CoverageComplete: true, Downloadable: true,
	}
	h.seed(t, grpSrc, arcSrc)

	// 1. Default order puts Internet Archive ahead of PeerPolis Groups.
	data1 := h.resolve(t, "m34-cache-1", false)
	sources1, _ := data1["sources"].([]any)
	if len(sources1) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources1))
	}
	first1, _ := sources1[0].(map[string]any)
	if first1["source_key"] != arcSrc.SourceKey {
		t.Fatalf("default first source = %v, want %s", first1["source_key"], arcSrc.SourceKey)
	}
	if summary, _ := data1["ordering_summary"].(string); !strings.Contains(summary, "Internet Archive → Debrid Cached") {
		t.Fatalf("ordering_summary = %q", summary)
	}

	// 2. Flip source_order to put PeerPolis Groups first; cached album session must re-rank immediately.
	_, code := h.call(t, "settings.update", map[string]any{
		"playback": map[string]any{
			"source_order": []string{"peerpolis_groups", "debrid_cached", "archive", "public_swarm"},
		},
	})
	if code != "" {
		t.Fatalf("settings.update: %s", code)
	}
	data2 := h.resolve(t, "m34-cache-2", false)
	if data2["cached"] != true {
		t.Fatalf("expected cached=true, got %v", data2["cached"])
	}
	sources2, _ := data2["sources"].([]any)
	first2, _ := sources2[0].(map[string]any)
	if first2["source_key"] != grpSrc.SourceKey || first2["rank"] != float64(1) {
		t.Fatalf("re-ranked cached first source = %+v, want %s rank 1", first2, grpSrc.SourceKey)
	}
	if summary, _ := data2["ordering_summary"].(string); !strings.Contains(summary, "PeerPolis Groups → Debrid Cached") {
		t.Fatalf("updated ordering_summary = %q", summary)
	}
}

func TestM34DebridPostRenderReRanksAndEmitsRankedKeys(t *testing.T) {
	h := startM33Router(t)
	defer h.clean()

	hash := strings.Repeat("b", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/availability":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": map[string]any{
					hash: map[string]any{
						"cached": true,
						"files":  []map[string]any{{"index": 0, "path": "01 - One.flac", "size": 1000}},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	h.saveProvider(t, srv)

	grpSrc := resolvers.AlbumSource{
		SourceID: "src_grp", SourceKey: "group:pp:isolated:g1:album", Tier: resolvers.TierPrivateGroup,
		AvailabilityTier: metadata.AvailabilityPrivateGroup, Visibility: "ISOLATED", GroupID: "g1",
		ReleaseTitle: "Group Release", Codec: "FLAC", Quality: "lossless", Seeders: 5,
		MatchedTracks: 1, TotalTracks: 1, Percent: 100, CoverageComplete: true, Downloadable: true,
	}
	extSrc := m33ExternalSource(hash) // starts unchecked/checking -> public_swarm initially
	h.seed(t, extSrc, grpSrc)

	// Default order: archive -> debrid_cached -> peerpolis_groups -> public_swarm.
	// Initially extSrc is checking (classified as public_swarm), so grpSrc ranks #1 and extSrc #2.
	data := h.resolve(t, "m34-debrid-rerank", false)
	sources, _ := data["sources"].([]any)
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	firstInitial, _ := sources[0].(map[string]any)
	if firstInitial["source_key"] != grpSrc.SourceKey {
		t.Fatalf("initial rank 1 = %v, want group release %s", firstInitial["source_key"], grpSrc.SourceKey)
	}

	// Drain until phase="debrid" reports the cached update with ranked_keys promoting extSrc ahead of grpSrc.
	deadline := time.After(4 * time.Second)
	var promotedEvent map[string]any
	for promotedEvent == nil {
		select {
		case ev := <-h.events:
			if ev.typ != "album.sources.progress" {
				continue
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(ev.payload), &payload); err != nil {
				t.Fatalf("decode event: %v", err)
			}
			if payload["phase"] != "debrid" {
				continue
			}
			if keys, _ := payload["ranked_keys"].([]any); len(keys) == 2 && keys[0] == extSrc.SourceKey {
				promotedEvent = payload
			}
		case <-deadline:
			t.Fatal("timed out waiting for debrid event with promoted ranked_keys")
		}
	}

	rankedKeys, _ := promotedEvent["ranked_keys"].([]any)
	if rankedKeys[0] != extSrc.SourceKey || rankedKeys[1] != grpSrc.SourceKey {
		t.Fatalf("ranked_keys = %v, want [%s, %s]", rankedKeys, extSrc.SourceKey, grpSrc.SourceKey)
	}
	evSources, _ := promotedEvent["sources"].([]any)
	if len(evSources) != 1 {
		t.Fatalf("expected 1 updated row in debrid event, got %d", len(evSources))
	}
	promotedRow, _ := evSources[0].(map[string]any)
	if promotedRow["source_key"] != extSrc.SourceKey || promotedRow["rank"] != float64(1) {
		t.Fatalf("promoted row = %+v, want source_key=%s rank=1", promotedRow, extSrc.SourceKey)
	}
	if ctxErr := context.Background().Err(); ctxErr != nil {
		t.Fatal(ctxErr)
	}
}
