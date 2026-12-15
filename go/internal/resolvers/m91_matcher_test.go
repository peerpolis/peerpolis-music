package resolvers

import (
	"fmt"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func m91Files(paths ...string) []*pbv1.ExternalTorrentFile {
	out := make([]*pbv1.ExternalTorrentFile, 0, len(paths))
	for i, p := range paths {
		out = append(out, &pbv1.ExternalTorrentFile{
			FileIndex: int32(i),
			Path:      p,
			SizeBytes: 24_000_000,
		})
	}
	return out
}

func m91AssertAllMatchedBijective(t *testing.T, outcome AlbumMatchOutcome, tracks []metadata.TrackMeta, wantPaths []string) {
	t.Helper()
	if len(outcome.Matches) != len(tracks) {
		t.Fatalf("matched %d/%d tracks (%+v)", len(outcome.Matches), len(tracks), outcome.Matches)
	}
	seen := map[int32]bool{}
	for i := range tracks {
		m, ok := outcome.Matches[i]
		if !ok {
			t.Fatalf("track %d (%q) unmatched", i, tracks[i].Title)
		}
		if seen[m.FileIndex] {
			t.Fatalf("duplicate FileIndex %d assigned across tracks", m.FileIndex)
		}
		seen[m.FileIndex] = true
		if len(wantPaths) == len(tracks) && m.Path != wantPaths[i] {
			t.Fatalf("track %d (%q) matched %q, want %q", i, tracks[i].Title, m.Path, wantPaths[i])
		}
	}
}

func TestM91TrackMatcherRealWorldAlbumHeuristics(t *testing.T) {
	t.Run("root-level albumScore uses torrentName and releaseTitle", func(t *testing.T) {
		tracks := []metadata.TrackMeta{
			{Title: "Opening", ArtistName: "The Artist", AlbumTitle: "Neon Sky", TrackNumber: 1},
			{Title: "Second Wind", ArtistName: "The Artist", AlbumTitle: "Neon Sky", TrackNumber: 2},
			{Title: "Final Light", ArtistName: "The Artist", AlbumTitle: "Neon Sky", TrackNumber: 3},
		}
		files := m91Files(
			"01 - Opening.flac",
			"02 - Second Wind.flac",
			"03 - Final Light.flac",
		)
		outcome := MatchAlbumTracksWithTorrentName(files, "The Artist", "Neon Sky", "The Artist - Neon Sky [FLAC]", "The Artist - Neon Sky", tracks, QualityLossless)
		m91AssertAllMatchedBijective(t, outcome, tracks, nil)

		res := scoreTorrentAudioFileContext("01 - Opening.flac", 0, 24_000_000, "FLAC", tracks[0], QualityLossless, trackScoreContext{
			AlbumContextNames: []string{"The Artist - Neon Sky [FLAC]", "The Artist - Neon Sky"},
		})
		if res.Breakdown.AlbumScore <= 0 {
			t.Fatalf("root-level file lost albumScore: %+v", res.Breakdown)
		}
	})

	t.Run("contractions apostrophes ampersand and medley separators", func(t *testing.T) {
		tracks := []metadata.TrackMeta{
			{Title: "Don't Stop Me Now", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1},
			{Title: "Rock 'n' Roll Star", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2},
			{Title: "It's Time", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 3},
			{Title: "Fire & Ice", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 4},
			{Title: "Part One / Part Two", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 5},
		}
		files := m91Files(
			"Artist - Album/01 - Dont Stop Me Now.flac",
			"Artist - Album/02 - Rock and Roll Star.flac",
			"Artist - Album/03 - Its Time.flac",
			"Artist - Album/04 - Fire and Ice.flac",
			"Artist - Album/05 - Part One.flac",
		)
		outcome := MatchAlbumTracksWithTorrentName(files, "Artist", "Album", "Artist - Album", "Artist - Album", tracks, QualityLossless)
		m91AssertAllMatchedBijective(t, outcome, tracks, nil)
	})

	t.Run("vinyl side prefixes map to cluster-local sequential order", func(t *testing.T) {
		tracks := []metadata.TrackMeta{
			{Title: "Alpha", ArtistName: "Artist", AlbumTitle: "Wax", TrackNumber: 1},
			{Title: "Beta", ArtistName: "Artist", AlbumTitle: "Wax", TrackNumber: 2},
			{Title: "Gamma", ArtistName: "Artist", AlbumTitle: "Wax", TrackNumber: 3},
			{Title: "Delta", ArtistName: "Artist", AlbumTitle: "Wax", TrackNumber: 4},
		}
		files := m91Files(
			"Artist - Wax/A1 - Alpha.flac",
			"Artist - Wax/A2 - Beta.flac",
			"Artist - Wax/B1 - Gamma.flac",
			"Artist - Wax/B2 - Delta.flac",
		)
		outcome := MatchAlbumTracksWithTorrentName(files, "Artist", "Wax", "Artist - Wax [FLAC]", "Artist - Wax", tracks, QualityLossless)
		m91AssertAllMatchedBijective(t, outcome, tracks, []string{
			"Artist - Wax/A1 - Alpha.flac",
			"Artist - Wax/A2 - Beta.flac",
			"Artist - Wax/B1 - Gamma.flac",
			"Artist - Wax/B2 - Delta.flac",
		})
	})

	t.Run("deluxe edition 22 files for 15-track standard album", func(t *testing.T) {
		tracks := make([]metadata.TrackMeta, 15)
		paths := make([]string, 0, 22)
		wantPaths := make([]string, 15)
		for i := 1; i <= 15; i++ {
			tracks[i-1] = metadata.TrackMeta{
				Title: fmt.Sprintf("Standard Song %02d", i), ArtistName: "Artist",
				AlbumTitle: "Night Drive", TrackNumber: i,
			}
			filename := fmt.Sprintf("%02d - Standard Song %02d.flac", i, i)
			if i == 12 {
				// Translated/localised filename: recovered by ordinal Pass 2.
				filename = fmt.Sprintf("%02d - Pista Doze.flac", i)
			}
			path := "Artist - Night Drive (Deluxe Edition) [FLAC]/" + filename
			paths = append(paths, path)
			wantPaths[i-1] = path
		}
		for i := 16; i <= 22; i++ {
			paths = append(paths, fmt.Sprintf("Artist - Night Drive (Deluxe Edition) [FLAC]/%02d - Bonus Track %02d.flac", i, i))
		}
		outcome := MatchAlbumTracksWithTorrentName(
			m91Files(paths...), "Artist", "Night Drive",
			"Artist - Night Drive (Deluxe Edition) [FLAC]", "Artist - Night Drive (Deluxe Edition)",
			tracks, QualityLossless,
		)
		m91AssertAllMatchedBijective(t, outcome, tracks, wantPaths)
	})

	t.Run("flat MusicBrainz numbering matches multi-disc CD1 CD2 torrent", func(t *testing.T) {
		tracks := make([]metadata.TrackMeta, 15)
		paths := make([]string, 0, 15)
		wantPaths := make([]string, 15)
		for i := 1; i <= 15; i++ {
			tracks[i-1] = metadata.TrackMeta{
				Title: fmt.Sprintf("Song %02d", i), ArtistName: "Artist",
				AlbumTitle: "Double Disc", TrackNumber: i,
			}
			var path string
			if i <= 8 {
				path = fmt.Sprintf("Artist - Double Disc/CD1/%02d - Song %02d.flac", i, i)
			} else {
				local := i - 8
				title := fmt.Sprintf("Song %02d", i)
				if i == 9 {
					// Localised title forces bi-directional sequential numbering.
					title = "Pista Nove"
				}
				path = fmt.Sprintf("Artist - Double Disc/CD2/%02d - %s.flac", local, title)
			}
			paths = append(paths, path)
			wantPaths[i-1] = path
		}
		outcome := MatchAlbumTracksWithTorrentName(
			m91Files(paths...), "Artist", "Double Disc",
			"Artist - Double Disc [FLAC]", "Artist - Double Disc",
			tracks, QualityLossless,
		)
		m91AssertAllMatchedBijective(t, outcome, tracks, wantPaths)
	})

	t.Run("minor typos parenthetical noise remaster subtitle and separators", func(t *testing.T) {
		tracks := []metadata.TrackMeta{
			{Title: "Song (2011 Remaster)", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1},
			{Title: "Midnight Echo (Live)", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2},
			{Title: "Song Title (Subtitle)", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 3},
			{Title: "Title (feat. Guest)", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 4},
			{Title: "Tight Hyphen", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 5},
			{Title: "Underscore Song", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 6},
		}
		files := m91Files(
			"Artist - Album/01_Artist_Song.flac",
			"Artist - Album/02_Artist_Midnigh_Echo.flac",
			"Artist - Album/03_Artist_Song_Title.flac",
			"Artist - Album/04-Artist-Title.flac",
			"Artist - Album/Artist-05-Tight-Hyphen.flac",
			"Artist - Album/Artist_-_06_-_Underscore_Song.flac",
		)
		outcome := MatchAlbumTracksWithTorrentName(files, "Artist", "Album", "Artist - Album", "Artist - Album", tracks, QualityLossless)
		m91AssertAllMatchedBijective(t, outcome, tracks, nil)
	})

	t.Run("exact-cardinality non-Latin Track 01 positional recovery", func(t *testing.T) {
		tracks := []metadata.TrackMeta{
			{Title: "東京の夜", ArtistName: "Artist", AlbumTitle: "Far Away", TrackNumber: 1},
			{Title: "さくら", ArtistName: "Artist", AlbumTitle: "Far Away", TrackNumber: 2},
			{Title: "星の光", ArtistName: "Artist", AlbumTitle: "Far Away", TrackNumber: 3},
			{Title: "雨の音", ArtistName: "Artist", AlbumTitle: "Far Away", TrackNumber: 4},
			{Title: "風の歌", ArtistName: "Artist", AlbumTitle: "Far Away", TrackNumber: 5},
		}
		paths := []string{
			"Artist - Far Away/Track 01 - Opening.flac",
			"Artist - Far Away/Tr. 02 - Morning.flac",
			"Artist - Far Away/Track 03 - Noon.flac",
			"Artist - Far Away/Track 04 - Evening.flac",
			"Artist - Far Away/Track 05 - Midnight.flac",
		}
		outcome := MatchAlbumTracksWithTorrentName(m91Files(paths...), "Artist", "Far Away", "Artist - Far Away [FLAC]", "Artist - Far Away", tracks, QualityLossless)
		m91AssertAllMatchedBijective(t, outcome, tracks, paths)
	})

	t.Run("different album by same artist never false-matches", func(t *testing.T) {
		tracks := make([]metadata.TrackMeta, 10)
		paths := make([]string, 0, 10)
		for i := 1; i <= 10; i++ {
			tracks[i-1] = metadata.TrackMeta{
				Title: fmt.Sprintf("Target Song %02d", i), ArtistName: "Same Artist",
				AlbumTitle: "Neon Sky", TrackNumber: i,
			}
			paths = append(paths, fmt.Sprintf("Same Artist - Other Album/%02d - Different Tune %02d.flac", i, i))
		}
		outcome := MatchAlbumTracksWithTorrentName(
			m91Files(paths...), "Same Artist", "Neon Sky",
			"Same Artist - Other Album [FLAC]", "Same Artist - Other Album",
			tracks, QualityLossless,
		)
		if len(outcome.Matches) != 0 {
			t.Fatalf("wrong album by same artist false-matched %d tracks: %+v", len(outcome.Matches), outcome.Matches)
		}
	})

	t.Run("compilation greatest hits never triggers positional recovery", func(t *testing.T) {
		tracks := make([]metadata.TrackMeta, 10)
		paths := make([]string, 0, 10)
		for i := 1; i <= 10; i++ {
			tracks[i-1] = metadata.TrackMeta{
				Title: fmt.Sprintf("Album Song %02d", i), ArtistName: "Artist",
				AlbumTitle: "Neon Sky", TrackNumber: i,
			}
			paths = append(paths, fmt.Sprintf("Artist - Greatest Hits/%02d - Hits Collection %02d.flac", i, i))
		}
		outcome := MatchAlbumTracksWithTorrentName(
			m91Files(paths...), "Artist", "Neon Sky",
			"Artist - Neon Sky - Greatest Hits", "Artist - Neon Sky - Greatest Hits",
			tracks, QualityLossless,
		)
		if len(outcome.Matches) != 0 {
			t.Fatalf("greatest hits compilation false-matched %d tracks: %+v", len(outcome.Matches), outcome.Matches)
		}
	})
}
