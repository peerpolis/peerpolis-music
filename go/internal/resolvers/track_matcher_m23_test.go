package resolvers

import (
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// M23 TrackMatcher regression: a symbol-only artist name normalizes to an empty
// string, which must leave filename title matching untouched (no crash and no
// match regression). TrackMatcher itself is unchanged in M23.
func TestSymbolQueryTrackMatcher(t *testing.T) {
	t.Parallel()

	matcher := NewTrackMatcher()
	files := []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "Album/01 - Title.flac", SizeBytes: 30000000},
		{FileIndex: 1, Path: "Album/02 - Another Song.flac", SizeBytes: 28000000},
	}

	got, err := matcher.Match(files, metadata.TrackMeta{
		Title:       "Title",
		ArtistName:  "@",
		AlbumTitle:  "Album",
		TrackNumber: 1,
	}, QualityLossless)
	if err != nil {
		t.Fatalf("TrackMatcher.Match with symbol-only artist failed: %v", err)
	}
	if got.FileIndex != 0 || got.Codec != "FLAC" {
		t.Fatalf("TrackMatcher.Match = (idx=%d, codec=%s, score=%.1f), want (idx=0, codec=FLAC)",
			got.FileIndex, got.Codec, got.Score)
	}
	if got.Breakdown.TitleScore < MinTrackTitleScore {
		t.Fatalf("TrackMatcher title score %.1f below MinTrackTitleScore %.1f", got.Breakdown.TitleScore, MinTrackTitleScore)
	}
}
