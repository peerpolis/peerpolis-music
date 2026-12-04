package resolvers

import (
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestAlbumSourcesGroupPlaneAndCoverage(t *testing.T) {
	groupCand := StreamCandidate{CandidateID: "g1", Tier: 2, Visibility: "ISOLATED", GroupID: "grp", ReleaseTitle: "Album"}
	extCand := StreamCandidate{CandidateID: "e1", Tier: 4, Visibility: "PUBLIC_OPEN", InfoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ReleaseTitle: "Album"}
	if albumReleaseKey(groupCand) == albumReleaseKey(extCand) {
		t.Fatal("group and external planes must not share a release key")
	}
	tracks := []metadata.TrackMeta{
		{RecordingMBID: "rec-1", Title: "One", ArtistName: "A"},
		{RecordingMBID: "rec-2", Title: "Two", ArtistName: "A"},
		{RecordingMBID: "rec-3", Title: "Three", ArtistName: "A"},
	}
	g := &albumGroup{primary: groupCand, cands: []StreamCandidate{groupCand}, covers: map[string]bool{
		"rec-1": true, "rec-2": true,
	}, trackCands: map[string]StreamCandidate{
		"rec-1": groupCand, "rec-2": groupCand,
	}}
	src := g.toSource(tracks)
	if src.MatchedTracks != 2 || src.Percent != 66 || src.UnmatchedCount != 1 || src.CoverageComplete {
		t.Fatalf("src=%+v", src)
	}
	if len(src.Unmatched) != 1 || src.Unmatched[0].TrackKey != "rec-3" {
		t.Fatalf("unmatched=%+v", src.Unmatched)
	}
}

func TestAlbumSourcesRankingPrefersCoverage(t *testing.T) {
	s := []AlbumSource{
		{SourceID: "a", Downloadable: true, Percent: 50, Tier: 1, ReleaseTitle: "A"},
		{SourceID: "b", Downloadable: true, Percent: 100, Tier: 4, ReleaseTitle: "B"},
	}
	sortAlbumSources(s)
	if s[0].ReleaseTitle != "B" || s[0].SourceID != "src_1" {
		t.Fatalf("rank=%+v", s)
	}
}
