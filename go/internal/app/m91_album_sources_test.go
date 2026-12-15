package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m91AppBridge struct {
	files []*pbv1.ExternalTorrentFile
}

func (b *m91AppBridge) SupportsExternalStreams() bool { return true }

func (b *m91AppBridge) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	files := append([]*pbv1.ExternalTorrentFile(nil), b.files...)
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "Artist - Album",
		Files:          files,
		TotalFileCount: uint32(len(files)),
		AudioFileCount: uint32(len(files)),
	}, nil
}

func (b *m91AppBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func TestM91DebridUnknownNeverWipesDisabledReasonAndSeededNotCachedRemainsDownloadable(t *testing.T) {
	r := &Router{}
	now := time.Now().UTC()

	t.Run("unknown and rate limited preserve inspection disable reason", func(t *testing.T) {
		for _, status := range []string{resolvers.DebridStatusUnknown, resolvers.DebridStatusRateLimited} {
			reason := "File list not inspected yet. Click Inspect Files to check tracks."
			dto := AlbumSourceDTO{
				InspectState:         "uninspected",
				Downloadable:         false,
				DownloadDisabledText: reason,
				DebridStatus:         resolvers.DebridStatusChecking,
				Seeders:              15,
				Coverage:             AlbumSourceCoverage{MatchedTracks: 0, TotalTracks: 15},
			}
			r.setDebridResult(&dto, status, "", "", "", "no_answer", now)
			if dto.Downloadable {
				t.Fatalf("%s made an uninspected row downloadable: %+v", status, dto)
			}
			if dto.DownloadDisabledText != reason || dto.DownloadDisabledText == "" {
				t.Fatalf("%s erased inspection reason: %+v", status, dto)
			}
		}
	})

	t.Run("unknown restores only a previous debrid not_cached constraint", func(t *testing.T) {
		dto := AlbumSourceDTO{
			InspectState:         "inspected",
			Downloadable:         false,
			DownloadDisabledText: debridNotCachedZeroSeedersReason,
			DebridStatus:         resolvers.DebridStatusNotCached,
			Seeders:              0,
			Coverage:             AlbumSourceCoverage{MatchedTracks: 3, TotalTracks: 3},
		}
		r.setDebridResult(&dto, resolvers.DebridStatusUnknown, "", "", "", "no_answer", now)
		if !dto.Downloadable || dto.DownloadDisabledText != "" || dto.RequiresDebridCache {
			t.Fatalf("unknown did not restore previous not_cached row: %+v", dto)
		}
	})

	t.Run("seeded not_cached inspected row stays downloadable via swarm", func(t *testing.T) {
		dto := AlbumSourceDTO{
			InspectState: "inspected",
			Downloadable: false,
			DebridStatus: resolvers.DebridStatusChecking,
			Seeders:      12,
			Coverage:     AlbumSourceCoverage{MatchedTracks: 3, TotalTracks: 3},
		}
		r.setDebridResult(&dto, resolvers.DebridStatusNotCached, "", "", "", "all_negative", now)
		if !dto.Downloadable || dto.RequiresDebridCache {
			t.Fatalf("seeded not_cached row must remain downloadable: %+v", dto)
		}
		if dto.Delivery != resolvers.DeliverySwarm {
			t.Fatalf("seeded not_cached delivery = %q, want swarm", dto.Delivery)
		}
		if dto.DebridStatus != resolvers.DebridStatusNotCached {
			t.Fatalf("debrid status = %q, want not_cached (cache action must stay available)", dto.DebridStatus)
		}
		if dto.DownloadDisabledText != "" {
			t.Fatalf("seeded not_cached disabled text = %q, want empty", dto.DownloadDisabledText)
		}
	})

	t.Run("zero-seeder not_cached row requires debrid cache", func(t *testing.T) {
		dto := AlbumSourceDTO{
			InspectState: "inspected",
			Downloadable: false,
			DebridStatus: resolvers.DebridStatusChecking,
			Seeders:      0,
			Coverage:     AlbumSourceCoverage{MatchedTracks: 3, TotalTracks: 3},
		}
		r.setDebridResult(&dto, resolvers.DebridStatusNotCached, "", "", "", "all_negative", now)
		if dto.Downloadable || !dto.RequiresDebridCache {
			t.Fatalf("zero-seeder not_cached row flags: %+v", dto)
		}
		if dto.DownloadDisabledText == "" {
			t.Fatalf("zero-seeder not_cached reason missing: %+v", dto)
		}
	})
}

func m91InspectTracks() []metadata.TrackMeta {
	return []metadata.TrackMeta{
		{RecordingMBID: "m91-rec-1", Title: "Track One", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1},
		{RecordingMBID: "m91-rec-2", Title: "Track Two", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2},
		{RecordingMBID: "m91-rec-3", Title: "Track Three", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 3},
	}
}

func m91UninspectedSource(hash string, track metadata.TrackMeta) resolvers.AlbumSource {
	provisional := resolvers.StreamCandidate{
		CandidateID: "m91-provisional", Tier: resolvers.TierExternal,
		Visibility: "PUBLIC_OPEN", InfoHash: hash,
		ProviderID: "m91", ProviderName: "M91", InfoHashV2Hex: "",
		ReleaseTitle: "Artist - Album [FLAC]", Seeders: 5, Codec: "FLAC",
	}
	return resolvers.AlbumSource{
		SourceID: "src_ext", SourceKey: "external:hash:" + hash,
		InspectState: "uninspected", ReleaseTitle: "Artist - Album [FLAC]",
		Tier: resolvers.TierExternal, AvailabilityTier: metadata.AvailabilityExternal, Visibility: "PUBLIC_OPEN",
		ProviderID: "m91", ProviderName: "M91", InfoHash: hash,
		Seeders: 5, Codec: "FLAC", Quality: "lossless",
		MatchedTracks: 1, TotalTracks: 3, Percent: 33, CoverageComplete: false, UnmatchedCount: 2,
		Downloadable: false, DisabledReason: "File list not inspected yet. Click Inspect Files to check tracks.",
		TrackCandidates: map[string]resolvers.StreamCandidate{
			library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title): provisional,
		},
	}
}

func TestM91OnDemandInspectUpdatesLiveSessionAndClearsFakeProvisionalMatch(t *testing.T) {
	r, _ := startM35Router(t)
	tracks := m91InspectTracks()

	// 1. On-demand inspect of an uninspected row flips it to inspected/downloadable
	// and replaces the provisional representative match with all matched tracks.
	hash := strings.Repeat("a", 40)
	r.resolver.SetExternalBridge(&m91AppBridge{files: []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "01 - Track One.flac", SizeBytes: 24_000_000},
		{FileIndex: 1, Path: "02 - Track Two.flac", SizeBytes: 22_000_000},
		{FileIndex: 2, Path: "03 - Track Three.flac", SizeBytes: 20_000_000},
	}})
	source := m91UninspectedSource(hash, tracks[0])
	res := resolvers.AlbumSourcesResult{
		Sources:  []resolvers.AlbumSource{source},
		Complete: true,
		TierMix:  map[string]int{"4": 1},
	}
	sess, err := r.sourceSessions.Create("alb-m91", "alb-m91", "", tracks, res)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	ok, data, msg := m35MethodCall(r, "album.sources.inspect", map[string]any{
		"session_id": sess.ID,
		"source_id":  "src_ext",
	})
	if !ok {
		t.Fatalf("album.sources.inspect failed: %s", msg)
	}
	if got, _ := data["session_id"].(string); got != sess.ID {
		t.Fatalf("response session_id = %q, want %q", got, sess.ID)
	}
	updated, _ := data["source"].(map[string]any)
	if updated == nil {
		t.Fatalf("response source missing: %+v", data)
	}
	if updated["inspect_state"] != "inspected" || updated["downloadable"] != true {
		t.Fatalf("updated source flags: %+v", updated)
	}
	coverage, _ := updated["coverage"].(map[string]any)
	if coverage == nil || int(coverage["matched_tracks"].(float64)) != 3 || int(coverage["total_tracks"].(float64)) != 3 {
		t.Fatalf("updated coverage = %+v", updated["coverage"])
	}
	if updated["download_disabled_reason"] != nil && updated["download_disabled_reason"] != "" {
		t.Fatalf("updated source still has disabled reason: %+v", updated["download_disabled_reason"])
	}
	liveSess, err := r.sourceSessions.Get(sess.ID)
	if err != nil {
		t.Fatalf("live session lookup: %v", err)
	}
	liveSource, ok := liveSess.SourceByID("src_ext")
	if !ok {
		t.Fatal("live session lost source after inspect")
	}
	if liveSource.InspectState != "inspected" || liveSource.MatchedTracks != 3 || !liveSource.Downloadable || liveSource.DisabledReason != "" {
		t.Fatalf("live session source not updated: %+v", liveSource)
	}
	if len(liveSource.TrackCandidates) != 3 {
		t.Fatalf("live TrackCandidates = %d, want 3", len(liveSource.TrackCandidates))
	}
	for i, tr := range tracks {
		key := library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
		cand, ok := liveSource.TrackCandidates[key]
		if !ok || cand.FileIndex == nil || *cand.FileIndex != int32(i) {
			t.Fatalf("track %d candidate = %+v (ok=%v), want FileIndex %d", i, cand, ok, i)
		}
	}

	// 2. A single-file album image (one large audio file) clears the provisional
	// "1/15" match, reports MatchedTracks=0 and sets SingleFileImage with reason.
	hash2 := strings.Repeat("b", 40)
	r.resolver.SetExternalBridge(&m91AppBridge{files: []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "Album.flac", SizeBytes: 80_000_000},
	}})
	source2 := m91UninspectedSource(hash2, tracks[0])
	sess2, err := r.sourceSessions.Create("alb-m91-single", "alb-m91-single", "", tracks, resolvers.AlbumSourcesResult{
		Sources: []resolvers.AlbumSource{source2}, Complete: true, TierMix: map[string]int{"4": 1},
	})
	if err != nil {
		t.Fatalf("create single-file session: %v", err)
	}
	ok, data, msg = m35MethodCall(r, "album.sources.inspect", map[string]any{
		"session_id": sess2.ID,
		"source_id":  "src_ext",
	})
	if !ok {
		t.Fatalf("single-file album.sources.inspect failed: %s", msg)
	}
	updated2, _ := data["source"].(map[string]any)
	if updated2 == nil {
		t.Fatalf("single-file response source missing: %+v", data)
	}
	if updated2["inspect_state"] != "inspected" {
		t.Fatalf("single-file inspect_state = %v, want inspected", updated2["inspect_state"])
	}
	if updated2["single_file_image"] != true || updated2["downloadable"] != false {
		t.Fatalf("single-file image flags: %+v", updated2)
	}
	coverage2, _ := updated2["coverage"].(map[string]any)
	if coverage2 == nil || int(coverage2["matched_tracks"].(float64)) != 0 {
		t.Fatalf("single-file coverage = %+v, want matched_tracks=0 (provisional cleared)", updated2["coverage"])
	}
	reason2, _ := updated2["download_disabled_reason"].(string)
	if !strings.Contains(reason2, "Single-file album image") || strings.TrimSpace(reason2) == "" {
		t.Fatalf("single-file disabled reason = %q", reason2)
	}
	liveSess2, err := r.sourceSessions.Get(sess2.ID)
	if err != nil {
		t.Fatalf("live single-file session lookup: %v", err)
	}
	liveSource2, ok := liveSess2.SourceByID("src_ext")
	if !ok {
		t.Fatal("live session lost single-file source")
	}
	if liveSource2.MatchedTracks != 0 || len(liveSource2.TrackCandidates) != 0 || !liveSource2.SingleFileImage || liveSource2.Downloadable {
		t.Fatalf("live single-file source not updated: %+v", liveSource2)
	}
}
