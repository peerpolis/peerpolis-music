package resolvers

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type stubCatalogLookup struct {
	artist *metadata.ArtistMeta
	albums map[string]*metadata.AlbumMeta
	calls  []string
}

func (s *stubCatalogLookup) GetArtist(_ context.Context, _ string) (*metadata.ArtistMeta, error) {
	if s.artist == nil {
		return nil, errors.New("artist not found")
	}
	return s.artist, nil
}

func (s *stubCatalogLookup) GetAlbum(_ context.Context, mbid string) (*metadata.AlbumMeta, error) {
	s.calls = append(s.calls, mbid)
	alb, ok := s.albums[mbid]
	if !ok {
		return nil, errors.New("album not found")
	}
	return alb, nil
}

func TestMapDiscographyCatalogPopulatesTrackSourceCacheAcrossArtistAlbums(t *testing.T) {
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	cache := library.NewTrackSourceCache(db)
	r := NewStreamResolver(nil, QualityLossless)
	r.SetTrackSourceCache(cache)

	discHash := strings.Repeat("d", 40)
	files := []*pbv1.ExternalTorrentFile{
		{FileIndex: 0, Path: "Artwork/cover.jpg", SizeBytes: 120_000},
		{FileIndex: 1, Path: "Nova Pulse - Discography/2001 - First Light/01 - Dawn.flac", SizeBytes: 24_000_000},
		{FileIndex: 2, Path: "Nova Pulse - Discography/2001 - First Light/02 - Noon.flac", SizeBytes: 25_000_000},
		{FileIndex: 3, Path: "Nova Pulse - Discography/2005 - Solar Drift/01 - Orbit.flac", SizeBytes: 26_000_000},
		{FileIndex: 4, Path: "Nova Pulse - Discography/2005 - Solar Drift/02 - Eclipse.flac", SizeBytes: 27_000_000},
	}

	lookup := &stubCatalogLookup{
		artist: &metadata.ArtistMeta{
			MBID: "art-1",
			Name: "Nova Pulse",
			Albums: []metadata.AlbumMeta{
				{ReleaseGroupMBID: "alb-1", Title: "First Light", ReleaseDate: "2001-05-01"},
				{ReleaseGroupMBID: "alb-2", Title: "Solar Drift", ReleaseDate: "2005-09-12"},
				{ReleaseGroupMBID: "alb-unrelated", Title: "Unrelated Future Album", ReleaseDate: "2018-01-01"},
			},
		},
		albums: map[string]*metadata.AlbumMeta{
			"alb-1": {
				ReleaseGroupMBID: "alb-1",
				Title:            "First Light",
				ArtistName:       "Nova Pulse",
				Tracks: []metadata.TrackMeta{
					{RecordingMBID: "rec-1", Title: "Dawn", TrackNumber: 1, DiscNumber: 1},
					{RecordingMBID: "rec-2", Title: "Noon", TrackNumber: 2, DiscNumber: 1},
				},
			},
			"alb-2": {
				ReleaseGroupMBID: "alb-2",
				Title:            "Solar Drift",
				ArtistName:       "Nova Pulse",
				Tracks: []metadata.TrackMeta{
					{RecordingMBID: "rec-3", Title: "Orbit", TrackNumber: 1, DiscNumber: 1},
					{RecordingMBID: "rec-4", Title: "Eclipse", TrackNumber: 2, DiscNumber: 1},
				},
			},
			"alb-unrelated": {
				ReleaseGroupMBID: "alb-unrelated",
				Title:            "Unrelated Future Album",
				ArtistName:       "Nova Pulse",
				Tracks: []metadata.TrackMeta{
					{RecordingMBID: "rec-5", Title: "No Match Track One", TrackNumber: 1, DiscNumber: 1},
					{RecordingMBID: "rec-6", Title: "No Match Track Two", TrackNumber: 2, DiscNumber: 1},
				},
			},
		},
	}

	res, err := MapDiscographyCatalog(ctx, r, lookup, DiscographyMapRequest{
		ArtistMBID:     "art-1",
		ArtistName:     "Nova Pulse",
		QualityProfile: QualityLossless,
		Files:          files,
		Primary: StreamCandidate{
			Tier:         TierExternal,
			ProviderID:   "torznab-1",
			ProviderKind: ProviderKindTorznab,
			ProviderName: "Tracker",
			Delivery:     DeliverySwarm,
			Visibility:   "PUBLIC_OPEN",
			InfoHash:     discHash,
			ReleaseTitle: "Nova Pulse - Discography",
			Seeders:      25,
		},
	})
	if err != nil {
		t.Fatalf("MapDiscographyCatalog: %v", err)
	}
	if len(res.MappedAlbums) != 2 || res.TotalMappedTracks != 4 || res.TrackSourceEntries != 4 {
		t.Fatalf("unexpected map result: albums=%d tracks=%d entries=%d", len(res.MappedAlbums), res.TotalMappedTracks, res.TrackSourceEntries)
	}
	// Verify folder-scored albums (alb-1, alb-2) were fetched before unrelated album.
	if len(lookup.calls) < 2 || (lookup.calls[0] != "alb-1" && lookup.calls[0] != "alb-2") {
		t.Fatalf("expected folder-matched albums to be fetched first, calls=%v", lookup.calls)
	}

	// Verify TrackSourceCache can immediately resolve sibling album's track (rec-4 -> FileIndex 4).
	hits, err := cache.LookupTrack(ctx, "rec-4", "Nova Pulse", "Eclipse")
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected 1 cached entry for rec-4, err=%v hits=%+v", err, hits)
	}
	if hits[0].FileIndex != 4 || hits[0].InfoHash != discHash {
		t.Fatalf("expected file_index=4 info_hash=%s, got file_index=%d hash=%s", discHash, hits[0].FileIndex, hits[0].InfoHash)
	}
}
