package metadata

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type mockRadioLocalFallback struct {
	tracks []TrackMeta
}

func (m *mockRadioLocalFallback) SearchLocal(_ context.Context, _ string, _ int) (SearchResults, error) {
	return SearchResults{
		Tracks: append([]TrackMeta(nil), m.tracks...),
	}, nil
}

func (m *mockRadioLocalFallback) GetLocalArtist(context.Context, string) (*ArtistMeta, error) {
	return nil, nil
}

func (m *mockRadioLocalFallback) GetLocalAlbum(context.Context, string) (*AlbumMeta, error) {
	return nil, nil
}

func TestRadioStartNextBatchInterleavingAndOfflineFallback(t *testing.T) {
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "radio.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	cache := library.NewMetadataCache(db)
	libStore := library.NewLibraryStore(db)

	// Record a recent play that MUST be excluded from Auto-Radio.
	if _, err := libStore.RecordPlay(ctx, library.PlayHistoryEntry{
		LibraryTrack: library.LibraryTrack{
			RecordingMBID: "rec-already-played",
			Title:         "Already Played Song",
			ArtistMBID:    "art-seed",
			ArtistName:    "Daft Punk",
			AlbumTitle:    "Discovery",
			DurationMS:    220_000,
		},
	}); err != nil {
		t.Fatalf("RecordPlay: %v", err)
	}

	lbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/similar-artists/json":
			_, _ = w.Write([]byte(`[
				{"artist_mbid":"art-justice","name":"Justice","score":920},
				{"artist_mbid":"art-air","name":"Air","score":850}
			]`))
		case r.URL.Path == "/similar-recordings/json":
			_, _ = w.Write([]byte(`[]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/art-seed"):
			_, _ = w.Write([]byte(`[
				{"recording_mbid":"rec-already-played","recording_name":"Already Played Song","artist_name":"Daft Punk","length":220000},
				{"recording_mbid":"rec-dp-1","recording_name":"Digital Love","artist_name":"Daft Punk","length":300000},
				{"recording_mbid":"rec-dp-2","recording_name":"Voyager","artist_name":"Daft Punk","length":227000},
				{"recording_mbid":"rec-dp-3","recording_name":"Veridis Quo","artist_name":"Daft Punk","length":344000}
			]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/art-justice"):
			_, _ = w.Write([]byte(`[
				{"recording_mbid":"rec-j-1","recording_name":"Genesis","artist_name":"Justice","length":234000},
				{"recording_mbid":"rec-j-2","recording_name":"D.A.N.C.E.","artist_name":"Justice","length":242000},
				{"recording_mbid":"rec-j-3","recording_name":"Phantom","artist_name":"Justice","length":262000}
			]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/art-air"):
			_, _ = w.Write([]byte(`[
				{"recording_mbid":"rec-a-1","recording_name":"Sexy Boy","artist_name":"Air","length":298000},
				{"recording_mbid":"rec-a-2","recording_name":"Kelly Watch the Stars","artist_name":"Air","length":226000},
				{"recording_mbid":"rec-a-3","recording_name":"Talisman","artist_name":"Air","length":256000}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lbSrv.Close()

	httpClient := NewRateLimitedHTTPClient("test", lbSrv.Client())
	httpClient.SetHostInterval(lbSrv.Listener.Addr().String(), time.Millisecond)
	lbClient := NewListenBrainzClient(lbSrv.URL, httpClient, cache).WithLabsBaseURL(lbSrv.URL)

	localMock := &mockRadioLocalFallback{
		tracks: []TrackMeta{
			{RecordingMBID: "rec-loc-1", Title: "Local Bonus", ArtistName: "Kavinsky", AvailabilityTier: AvailabilityLocal},
		},
	}

	offline := false
	gen := NewRadioGenerator(RadioOptions{
		ListenBrainz:  lbClient,
		LocalFallback: localMock,
		History:       libStore,
		Settings:      func() config.MetadataSettings { return config.MetadataSettings{ListenBrainzEnabled: true} },
		IsOffline:     func() bool { return offline },
	})

	batch1, err := gen.StartRadio(ctx, RadioSeed{
		SeedType:   "artist",
		ArtistMBID: "art-seed",
		ArtistName: "Daft Punk",
	}, 5)
	if err != nil {
		t.Fatalf("StartRadio failed: %v", err)
	}
	if batch1.SessionID == "" || batch1.SeedLabel != "Daft Punk Radio" || batch1.Mode != RadioModeBalanced {
		t.Fatalf("unexpected radio batch header: %+v", batch1)
	}
	if len(batch1.Tracks) == 0 {
		t.Fatalf("expected tracks in initial batch")
	}

	seen := make(map[string]bool)
	prevArtist := ""
	for i, tr := range batch1.Tracks {
		if tr.RecordingMBID == "rec-already-played" {
			t.Fatalf("recently played track should have been excluded from radio queue")
		}
		if tr.Title == "Local Bonus" {
			t.Fatalf("unrelated local fallback track must be filtered out: %+v", tr)
		}
		seen[tr.RecordingMBID] = true
		art := strings.ToLower(strings.TrimSpace(tr.ArtistName))
		if i > 0 && art == prevArtist {
			t.Fatalf("detected back-to-back same-artist streak at index %d (%s): %+v", i, art, batch1.Tracks)
		}
		prevArtist = art
	}

	batch2, err := gen.NextBatch(ctx, batch1.SessionID, nil, nil, 5)
	if err != nil {
		t.Fatalf("NextBatch failed: %v", err)
	}
	if len(batch2.Tracks) == 0 {
		t.Fatalf("expected non-empty NextBatch")
	}
	for _, tr := range batch2.Tracks {
		if seen[tr.RecordingMBID] {
			t.Fatalf("NextBatch repeated track already served in StartRadio: %+v", tr)
		}
	}

	// Offline fallback uses verified local matches (never unrelated LikedSongs).
	_, _, err = libStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID: "rec-liked-offline",
		Title:         "Offline Gem",
		ArtistName:    "Boards of Canada",
		DurationMS:    210_000,
	})
	if err != nil {
		t.Fatalf("ToggleLikedSong: %v", err)
	}
	localMock.tracks = append(localMock.tracks, TrackMeta{
		RecordingMBID: "rec-loc-2", Title: "Offline Local Match", ArtistName: "Daft Punk", AvailabilityTier: AvailabilityLocal,
	})
	offline = true
	offBatch, err := gen.StartRadio(ctx, RadioSeed{
		SeedType:   "artist",
		ArtistMBID: "art-seed",
		ArtistName: "Daft Punk",
	}, 5)
	if err != nil {
		t.Fatalf("StartRadio offline failed: %v", err)
	}
	if !offBatch.Degraded || len(offBatch.Tracks) == 0 {
		t.Fatalf("expected degraded offline radio batch from verified local matches, got %+v", offBatch)
	}
	for _, tr := range offBatch.Tracks {
		if tr.Title == "Offline Gem" {
			t.Fatal("offline fallback must not dump unrelated liked songs")
		}
	}
}
