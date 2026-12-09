package resolvers

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func openTestResolverSourceCache(t *testing.T) *library.TrackSourceCache {
	t.Helper()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("library.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return library.NewTrackSourceCache(db)
}

func TestYouTubeOfficialATVRankingAndSiblingAlbumContainerCaching(t *testing.T) {
	ctx := context.Background()
	cache := openTestResolverSourceCache(t)

	d := newM38MockDaemon(true)
	// Live search returns both a UGC upload and an official ATV album track with MPREb_ album ID.
	d.searchResp = &pbv1.SearchYouTubeResponse{
		Candidates: []*pbv1.YouTubeCandidate{
			{
				VideoId:         "UgcLive9999",
				Title:           "Intro (Live)",
				Artist:          "Random Bootleg",
				AlbumId:         "",
				DurationMs:      320_000,
				IsOfficialMusic: false,
				VideoType:       "ugc",
				MatchScore:      0.91,
			},
			{
				VideoId:         "AtvIntro001",
				Title:           "Intro",
				Artist:          "M83",
				Album:           "Hurry Up, We're Dreaming",
				AlbumId:         "MPREb_HurryUp123",
				DurationMs:      322_000,
				IsOfficialMusic: true,
				VideoType:       "atv",
				OfficialAlbum:   true,
				MatchScore:      0.90,
			},
		},
	}
	// Official album browse returns the complete tracklist (including Track 2!).
	d.albumResp = &pbv1.GetYouTubeAlbumResponse{
		Album: &pbv1.YouTubeAlbum{
			AlbumId: "MPREb_HurryUp123",
			Title:   "Hurry Up, We're Dreaming",
			Artist:  "M83",
			Tracks: []*pbv1.YouTubeCandidate{
				{
					VideoId:         "AtvIntro001",
					Title:           "Intro",
					Artist:          "M83",
					Album:           "Hurry Up, We're Dreaming",
					AlbumId:         "MPREb_HurryUp123",
					TrackNo:         1,
					DurationMs:      322_000,
					IsOfficialMusic: true,
					VideoType:       "atv",
					OfficialAlbum:   true,
				},
				{
					VideoId:         "AtvMidCit02",
					Title:           "Midnight City",
					Artist:          "M83",
					Album:           "Hurry Up, We're Dreaming",
					AlbumId:         "MPREb_HurryUp123",
					TrackNo:         2,
					DurationMs:      243_000,
					IsOfficialMusic: true,
					VideoType:       "atv",
					OfficialAlbum:   true,
				},
			},
		},
	}

	r := NewStreamResolver(d, QualityLossless)
	r.SetTrackSourceCache(cache)
	r.SetSourceOrder([]string{SourceKindYouTubeMusic})

	// 1. Resolve Track 1 ("Intro") -> queries YouTube once, ranks ATV above UGC, and triggers
	// asynchronous sibling container expansion for MPREb_HurryUp123.
	res1, err := r.Resolve(ctx, metadata.TrackMeta{
		RecordingMBID: "mbid-intro",
		ArtistName:    "M83",
		AlbumTitle:    "Hurry Up, We're Dreaming",
		AlbumMBID:     "mbid-hurryup",
		Title:         "Intro",
		DurationMS:    322_000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve Track 1: %v", err)
	}
	if res1.Best == nil || res1.Best.YouTubeVideoID != "AtvIntro001" || res1.Best.YouTubeVideoType != "atv" {
		t.Fatalf("expected official ATV AtvIntro001 top candidate even with slightly lower base match score, got %+v", res1.Best)
	}
	if d.searchCalls.Load() != 1 {
		t.Fatalf("expected 1 search call on Track 1, got %d", d.searchCalls.Load())
	}

	r.WaitTrackSourceExpansion()
	if d.albumCalls.Load() != 1 {
		t.Fatalf("expected 1 GetYouTubeAlbum expansion call, got %d", d.albumCalls.Load())
	}

	// 2. Switching to Track 2 ("Midnight City") MUST hit TrackSourceCache with ZERO SearchYouTube calls!
	res2, err := r.Resolve(ctx, metadata.TrackMeta{
		ArtistName: "M83",
		AlbumTitle: "Hurry Up, We're Dreaming",
		Title:      "Midnight City",
		DurationMS: 243_000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve Track 2: %v", err)
	}
	if !res2.TrackSourceCacheHit || res2.Best == nil || !res2.Best.SourceCacheHit {
		t.Fatalf("expected TrackSourceCacheHit=true on Track 2, got %+v", res2)
	}
	if res2.Best.YouTubeVideoID != "AtvMidCit02" {
		t.Fatalf("expected cached VideoID AtvMidCit02 from album container, got %+v", res2.Best)
	}
	if d.searchCalls.Load() != 1 {
		t.Fatalf("expected zero additional YouTube search calls on Track 2, got total %d", d.searchCalls.Load())
	}

	// 3. Open failure on cached candidate invalidates the stale cache entry immediately.
	d.openErr = context.DeadlineExceeded
	if _, oerr := r.OpenCandidate(ctx, *res2.Best, metadata.TrackMeta{ArtistName: "M83", Title: "Midnight City"}, QualityLossless); oerr == nil {
		t.Fatalf("expected OpenCandidate error when openErr set")
	}
	d.openErr = nil
	resAfterFail, err := r.Resolve(ctx, metadata.TrackMeta{
		ArtistName: "M83",
		Title:      "Midnight City",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve after eviction: %v", err)
	}
	if resAfterFail.TrackSourceCacheHit {
		t.Fatalf("expected stale cached candidate evicted on failed open")
	}

	// 4. BypassTrackSourceCache=true skips active cached entries and hits live search.
	r.WaitTrackSourceExpansion()
	beforeBypassCalls := d.searchCalls.Load()
	resBypass, err := r.Resolve(ctx, metadata.TrackMeta{
		ArtistName: "M83",
		Title:      "Midnight City",
	}, ResolveOptions{BypassTrackSourceCache: true})
	if err != nil {
		t.Fatalf("Resolve Bypass: %v", err)
	}
	if resBypass.TrackSourceCacheHit {
		t.Fatalf("expected BypassTrackSourceCache=true to skip cache hit flag")
	}
	if d.searchCalls.Load() != beforeBypassCalls+1 {
		t.Fatalf("expected search call increment after bypass, got before=%d after=%d", beforeBypassCalls, d.searchCalls.Load())
	}
}
