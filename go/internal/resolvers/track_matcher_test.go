package resolvers

import (
	"errors"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestTrackMatcherTableDriven(t *testing.T) {
	t.Parallel()

	matcher := NewTrackMatcher()

	tests := []struct {
		name           string
		track          metadata.TrackMeta
		qualityProfile string
		files          []*pbv1.ExternalTorrentFile
		wantIndex      int32
		wantCodec      string
		wantErr        error
	}{
		{
			name: "multi-file album selects matching track and excludes non-audio files",
			track: metadata.TrackMeta{
				Title:       "Digital Love",
				ArtistName:  "Daft Punk",
				AlbumTitle:  "Discovery",
				TrackNumber: 3,
				DiscNumber:  1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Discovery/cover.jpg", SizeBytes: 150000},
				{FileIndex: 1, Path: "Discovery/Discovery.cue", SizeBytes: 1800},
				{FileIndex: 2, Path: "Discovery/rip.log", SizeBytes: 4200},
				{FileIndex: 3, Path: "Discovery/info.nfo", SizeBytes: 900},
				{FileIndex: 4, Path: "Discovery/01 - One More Time.flac", SizeBytes: 38000000},
				{FileIndex: 5, Path: "Discovery/02 - Aerodynamic.flac", SizeBytes: 25000000},
				{FileIndex: 6, Path: "Discovery/03 - Digital Love.flac", SizeBytes: 34000000},
			},
			wantIndex: 6,
			wantCodec: "FLAC",
		},
		{
			name: "multi-disc discography picks correct disc via CD2 folder and 2-03 prefix",
			track: metadata.TrackMeta{
				Title:       "The Wall Reprise",
				ArtistName:  "Example Band",
				AlbumTitle:  "Live Anthology",
				TrackNumber: 3,
				DiscNumber:  2,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Live Anthology/CD1/03 - The Wall Reprise.flac", SizeBytes: 30000000},
				{FileIndex: 1, Path: "Live Anthology/CD2/03 - The Wall Reprise.flac", SizeBytes: 31000000},
				{FileIndex: 2, Path: "Other Album/CD2/03 - The Wall Reprise.flac", SizeBytes: 32000000},
			},
			wantIndex: 1,
			wantCodec: "FLAC",
		},
		{
			name: "multi-disc filename prefix 1-03 vs 2-03",
			track: metadata.TrackMeta{
				Title:       "Midnight Echo",
				ArtistName:  "Synth Wave",
				AlbumTitle:  "Double LP",
				TrackNumber: 3,
				DiscNumber:  1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Double LP/2-03. Midnight Echo.flac", SizeBytes: 22000000},
				{FileIndex: 1, Path: "Double LP/1-03. Midnight Echo.flac", SizeBytes: 21000000},
			},
			wantIndex: 1,
			wantCodec: "FLAC",
		},
		{
			name: "accented and diacritic titles match normalized filename",
			track: metadata.TrackMeta{
				Title:       "Chega de Saudade",
				ArtistName:  "João Gilberto",
				AlbumTitle:  "Chega de Saudade",
				TrackNumber: 1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Joao Gilberto - Chega de Saudade/01 - João Gilberto - Chêga de Saudade!.flac", SizeBytes: 20000000},
				{FileIndex: 1, Path: "Joao Gilberto - Chega de Saudade/02 - Lobo Bobo.flac", SizeBytes: 18000000},
			},
			wantIndex: 0,
			wantCodec: "FLAC",
		},
		{
			name: "codec tie-breaker lossless prefers FLAC over MP3",
			track: metadata.TrackMeta{
				Title:       "Solaris",
				ArtistName:  "Ambient Project",
				AlbumTitle:  "Orbit",
				TrackNumber: 4,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Orbit/04 - Solaris.mp3", SizeBytes: 8500000},
				{FileIndex: 1, Path: "Orbit/04 - Solaris.opus", SizeBytes: 6200000},
				{FileIndex: 2, Path: "Orbit/04 - Solaris.flac", SizeBytes: 31000000},
			},
			wantIndex: 2,
			wantCodec: "FLAC",
		},
		{
			name: "codec tie-breaker balanced prefers Opus over FLAC and MP3",
			track: metadata.TrackMeta{
				Title:       "Solaris",
				ArtistName:  "Ambient Project",
				AlbumTitle:  "Orbit",
				TrackNumber: 4,
			},
			qualityProfile: QualityBalanced,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Orbit/04 - Solaris.flac", SizeBytes: 31000000},
				{FileIndex: 1, Path: "Orbit/04 - Solaris.mp3", SizeBytes: 8500000},
				{FileIndex: 2, Path: "Orbit/04 - Solaris.opus", SizeBytes: 6200000},
			},
			wantIndex: 2,
			wantCodec: "OPUS",
		},
		{
			name: "only non-audio files rejected",
			track: metadata.TrackMeta{
				Title:       "Cover",
				ArtistName:  "Artist",
				AlbumTitle:  "Album",
				TrackNumber: 1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Album/01 - Cover.jpg", SizeBytes: 250000},
				{FileIndex: 1, Path: "Album/01 - Cover.cue", SizeBytes: 1200},
				{FileIndex: 2, Path: "Album/01 - Cover.log", SizeBytes: 2400},
				{FileIndex: 3, Path: "Album/01 - Cover.nfo", SizeBytes: 800},
			},
			wantErr: ErrNoTrackMatch,
		},
		{
			name: "low confidence rejection even when track number and album match",
			track: metadata.TrackMeta{
				Title:       "Completely Unrelated Symphony",
				ArtistName:  "Classical Orchestra",
				AlbumTitle:  "Discovery",
				TrackNumber: 3,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Discovery/03 - Digital Love.flac", SizeBytes: 34000000},
				{FileIndex: 1, Path: "Discovery/04 - Harder Better Faster Stronger.flac", SizeBytes: 29000000},
			},
			wantErr: ErrNoTrackMatch,
		},
		{
			name: "deeply nested discography selects exact studio album and disc without root folder penalty",
			track: metadata.TrackMeta{
				Title:       "Track Name",
				ArtistName:  "Example Artist",
				AlbumTitle:  "Album Name",
				TrackNumber: 3,
				DiscNumber:  1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Example Artist - Complete Discography (1990-2020) [FLAC 16-44]/Compilations/2005 - Greatest Hits [FLAC]/CD1/03. Track Name.flac", SizeBytes: 31000000},
				{FileIndex: 1, Path: "Example Artist - Complete Discography (1990-2020) [FLAC 16-44]/Studio Albums/1995 - Album Name (Remastered) [24bit FLAC]/CD2/03. Track Name.flac", SizeBytes: 32000000},
				{FileIndex: 2, Path: "Example Artist - Complete Discography (1990-2020) [FLAC 16-44]/Studio Albums/1995 - Album Name (Remastered) [24bit FLAC]/CD1/03. Track Name.flac", SizeBytes: 30000000},
			},
			wantIndex: 2,
			wantCodec: "FLAC",
		},
		{
			name: "artist prefix before track number and intermediate FLAC folder",
			track: metadata.TrackMeta{
				Title:       "Digital Love",
				ArtistName:  "Daft Punk",
				AlbumTitle:  "Discovery",
				TrackNumber: 3,
				DiscNumber:  1,
			},
			qualityProfile: QualityLossless,
			files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Daft Punk - Discography/2001 - Discovery [WEB]/FLAC/CD1/Daft Punk - 02 - Aerodynamic.flac", SizeBytes: 25000000},
				{FileIndex: 1, Path: "Daft Punk - Discography/2001 - Discovery [WEB]/FLAC/CD1/Daft Punk - 03 - Digital Love (2011 Remaster) [FLAC].flac", SizeBytes: 34000000},
			},
			wantIndex: 1,
			wantCodec: "FLAC",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := matcher.Match(tc.files, tc.track, tc.qualityProfile)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got result=%+v err=%v", tc.wantErr, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Match failed unexpectedly: %v", err)
			}
			if got.FileIndex != tc.wantIndex || got.Codec != tc.wantCodec {
				t.Fatalf("Match = (idx=%d, codec=%s, score=%.1f, breakdown=%+v), want (idx=%d, codec=%s)",
					got.FileIndex, got.Codec, got.Score, got.Breakdown, tc.wantIndex, tc.wantCodec)
			}
		})
	}
}
