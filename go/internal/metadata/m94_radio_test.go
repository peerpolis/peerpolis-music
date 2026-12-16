package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

type m94HashtagSource struct {
	tags     []library.HashtagRef
	pages    map[string][]library.HashtagTrack
	entities int
}

func (m *m94HashtagSource) HashtagsForEntities(_ context.Context, _ []library.HashtagEntityQuery, _ int) ([]library.HashtagEntityTags, error) {
	m.entities++
	return []library.HashtagEntityTags{{
		Kind:     library.HashtagKindArtist,
		ID:       "art-seed",
		Hashtags: append([]library.HashtagRef(nil), m.tags...),
	}}, nil
}

func (m *m94HashtagSource) Page(_ context.Context, rawTag string, _ []string, _, _ int) (library.HashtagPage, error) {
	key := rawTag
	return library.HashtagPage{Tag: library.HashtagSummary{Key: key, Label: key, Known: true}, Tracks: append([]library.HashtagTrack(nil), m.pages[key]...)}, nil
}

type m94YouTubeSource struct {
	calls  int
	err    error
	tracks []YouTubeAutomixTrack
}

func (m *m94YouTubeSource) ResolveAutomix(_ context.Context, _ TrackMeta, _ int) ([]YouTubeAutomixTrack, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	return append([]YouTubeAutomixTrack(nil), m.tracks...), nil
}

func m94LabsTestClient(t *testing.T, srv *httptest.Server, dbPath string) *ListenBrainzClient {
	t.Helper()
	db, err := library.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	httpClient := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	httpClient.SetHostInterval(srv.Listener.Addr().String(), time.Millisecond)
	return NewListenBrainzClient(srv.URL, httpClient, library.NewMetadataCache(db)).WithLabsBaseURL(srv.URL)
}

func TestM94ListenBrainzUsesLabsSimilarEndpointsWithAlgorithmFallback(t *testing.T) {
	var artistAlgoCalls, recordingAlgoCalls int
	var mu sync.Mutex
	var forbiddenHit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/1/similarity/") {
			forbiddenHit.Store(true)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.URL.Path {
		case "/similar-artists/json":
			if r.URL.Query().Get("artist_mbids") != "art-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			artistAlgoCalls++
			call := artistAlgoCalls
			mu.Unlock()
			if call == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`[
				{"artist_mbid":"art-2","name":"Justice","score":9000,"reference_mbid":"art-1"},
				{"artist_mbid":"art-3","name":"Phoenix","score":4500,"reference_mbid":"art-1"}
			]`))
		case "/similar-recordings/json":
			if r.URL.Query().Get("recording_mbids") != "rec-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			recordingAlgoCalls++
			call := recordingAlgoCalls
			mu.Unlock()
			if call == 1 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`[
				{"recording_mbid":"rec-2","recording_name":"Aerodynamic","artist_credit_name":"Daft Punk","release_name":"Discovery","release_mbid":"rel-1","score":800,"reference_mbid":"rec-1"},
				{"recording_mbid":"rec-3","recording_name":"Voyager","artist_credit_mbids":["art-1"],"score":400,"reference_mbid":"rec-1"}
			]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := m94LabsTestClient(t, srv, filepath.Join(t.TempDir(), "labs.db"))
	similar, err := client.GetSimilarArtistsScored(context.Background(), "art-1", 5)
	if err != nil {
		t.Fatalf("GetSimilarArtistsScored: %v", err)
	}
	if len(similar) != 2 || similar[0].MBID != "art-2" || similar[0].Name != "Justice" || similar[0].Score != 1 ||
		similar[1].Score <= 0 || similar[1].Score >= 1 {
		t.Fatalf("unexpected normalized similar artists: %+v", similar)
	}
	if similar[0].Score < similar[1].Score {
		t.Fatalf("scores must be ordered max-normalized: %+v", similar)
	}
	recs, err := client.GetSimilarRecordingsScored(context.Background(), "rec-1", 5)
	if err != nil {
		t.Fatalf("GetSimilarRecordingsScored: %v", err)
	}
	if len(recs) != 2 || recs[0].Track.Title != "Aerodynamic" || recs[0].Track.ArtistName != "Daft Punk" ||
		recs[0].Track.AlbumTitle != "Discovery" || recs[0].Score != 1 {
		t.Fatalf("unexpected similar recordings: %+v", recs)
	}
	if recs[1].Track.ArtistMBID != "art-1" {
		t.Fatalf("artist mbids not parsed: %+v", recs[1].Track)
	}
	if forbiddenHit.Load() {
		t.Fatal("ListenBrainz client called the defunct /1/similarity route")
	}
	// Cached second read should not increment algorithm calls.
	mu.Lock()
	before := artistAlgoCalls
	mu.Unlock()
	if _, err := client.GetSimilarArtists(context.Background(), "art-1", 5); err != nil {
		t.Fatalf("cached GetSimilarArtists: %v", err)
	}
	mu.Lock()
	after := artistAlgoCalls
	mu.Unlock()
	if after != before {
		t.Fatalf("expected cached Labs result, algorithm calls before=%d after=%d", before, after)
	}

	// MetadataAggregator.GetArtist must surface Labs similar artists too.
	aggSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lb/similar-artists/json":
			_, _ = w.Write([]byte(`[{"artist_mbid":"art-agg-sim","name":"Agg Similar","score":777,"reference_mbid":"art-agg"}]`))
		case "/lb/1/popularity/top-recordings-for-artist/art-agg":
			_, _ = w.Write([]byte(`[]`))
		case "/mb/artist/art-agg":
			_, _ = w.Write([]byte(`{"id":"art-agg","name":"Agg Artist"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer aggSrv.Close()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "agg.db"))
	if err != nil {
		t.Fatalf("open agg db: %v", err)
	}
	defer db.Close()
	hc := NewRateLimitedHTTPClient("0.3.0-test", aggSrv.Client())
	hc.SetHostInterval(aggSrv.Listener.Addr().String(), time.Millisecond)
	settings := config.DefaultSettings().Metadata
	settings.DeezerEnabled = false
	settings.LastFMEnabled = false
	agg := NewAggregator(AggregatorOptions{
		Version:    "0.3.0-test",
		Endpoints:  Endpoints{MusicBrainz: aggSrv.URL + "/mb", ListenBrainz: aggSrv.URL + "/lb"},
		Settings:   settings,
		Cache:      library.NewMetadataCache(db),
		HTTPClient: hc,
	})
	artist, err := agg.GetArtist(context.Background(), "art-agg")
	if err != nil {
		t.Fatalf("GetArtist: %v", err)
	}
	if len(artist.SimilarArtists) != 1 || artist.SimilarArtists[0].MBID != "art-agg-sim" {
		t.Fatalf("GetArtist similar artists = %+v", artist.SimilarArtists)
	}
}

func TestM94RadioTrackSeedUsesSimilarRecordingsAndMultiProviderFusion(t *testing.T) {
	var lbTokenAuthSeen atomic.Bool
	var lbRadioCalls atomic.Int32
	var mu sync.Mutex
	var lastFMQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/1/explore/lb-radio":
			lbRadioCalls.Add(1)
			if strings.Contains(r.URL.RawQuery, "SECRET_TOKEN") {
				t.Errorf("LB token leaked into URL query: %s", r.URL.RawQuery)
			}
			if r.Header.Get("Authorization") == "Token SECRET_TOKEN" {
				lbTokenAuthSeen.Store(true)
			}
			_, _ = w.Write([]byte(`{"payload":{"jspf":{"playlist":{"track":[{"title":"LB Radio Song","creator":"Radio Artist","album":"Radio Album","duration":200000}]}}}}`))
		case r.URL.Path == "/similar-recordings/json":
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-sim-1","recording_name":"Sim One","artist_credit_name":"Similar Artist","release_name":"Sim Album","score":500,"reference_mbid":"rec-seed"}]`))
		case r.URL.Path == "/similar-artists/json":
			_, _ = w.Write([]byte(`[{"artist_mbid":"art-sim","name":"Similar Artist","score":600,"reference_mbid":"art-seed"}]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/"):
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-top-seed","recording_name":"Seed Top","artist_name":"Seed Artist","length":180000}]`))
		case r.URL.Path == "/deezer/search/artist":
			_, _ = w.Write([]byte(`{"data":[{"id":10,"name":"Seed Artist","nb_fan":1000}]}`))
		case r.URL.Path == "/deezer/artist/10/radio":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"title":"Fusion Track","duration":200,"rank":800000,"artist":{"id":10,"name":"Fusion Artist"},"album":{"id":2,"title":"Fusion Album"}}]}`))
		case r.URL.Path == "/deezer/artist/10/top":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/deezer/artist/10/related":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/lastfm/":
			mu.Lock()
			lastFMQueries = append(lastFMQueries, r.URL.RawQuery)
			mu.Unlock()
			switch r.URL.Query().Get("method") {
			case "track.getSimilar":
				_, _ = w.Write([]byte(`{"similartracks":{"track":[{"name":"Fusion Track","duration":200,"match":"0.92","artist":{"name":"Fusion Artist"},"album":{"title":"Fusion Album"}},{"name":"Lastfm Direct","duration":210,"match":0.8,"artist":{"name":"LFM Artist"}}]}}`))
			case "artist.getSimilar":
				_, _ = w.Write([]byte(`{"similarartists":{"artist":[{"name":"LFM Neighbor","match":"0.7"}]}}`))
			case "artist.getTopTracks":
				_, _ = w.Write([]byte(`{"toptracks":{"track":[{"name":"LFM Top","duration":205,"artist":{"name":"Seed Artist"}}]}}`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "radio.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	hc := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	hc.SetHostInterval(srv.Listener.Addr().String(), time.Millisecond)
	cache := library.NewMetadataCache(db)
	lb := NewListenBrainzClient(srv.URL, hc, cache).WithLabsBaseURL(srv.URL)
	enrichers := NewEnricherSuite(Endpoints{Deezer: srv.URL + "/deezer", LastFM: srv.URL + "/lastfm"}, hc, cache)
	settings := config.MetadataSettings{
		ListenBrainzEnabled: true, DeezerEnabled: true, LastFMEnabled: true, LastFMAPIKey: "SECRET_TOKEN",
	}
	localMock := &mockRadioLocalFallback{tracks: []TrackMeta{
		{RecordingMBID: "local-unrelated", Title: "Unrelated Local", ArtistName: "Totally Other Person", AvailabilityTier: AvailabilityLocal},
		{RecordingMBID: "local-related", Title: "Seed Local Bonus", ArtistName: "Seed Artist", AvailabilityTier: AvailabilityLocal},
	}}
	gen := NewRadioGenerator(RadioOptions{
		ListenBrainz:  lb,
		LocalFallback: localMock,
		Settings:      func() config.MetadataSettings { return settings },
		Enrichers:     enrichers,
		Secrets:       NewStaticSecrets(LastFMCredentials{}, "SECRET_TOKEN"),
		IsOffline:     func() bool { return false },
	})
	batch, err := gen.StartRadio(context.Background(), RadioSeed{
		SeedType:   "track",
		ArtistMBID: "art-seed",
		ArtistName: "Seed Artist",
		Track: &TrackMeta{
			RecordingMBID: "rec-seed", Title: "Seed Song", ArtistMBID: "art-seed", ArtistName: "Seed Artist", AlbumTitle: "Seed Album",
		},
	}, 18)
	if err != nil {
		t.Fatalf("StartRadio: %v", err)
	}
	if !lbTokenAuthSeen.Load() || lbRadioCalls.Load() < 1 {
		t.Fatalf("expected authenticated LB Radio call via Authorization header, auth=%v calls=%d", lbTokenAuthSeen.Load(), lbRadioCalls.Load())
	}
	titles := map[string]TrackMeta{}
	for _, tr := range batch.Tracks {
		titles[tr.Title] = tr
		if tr.RecordingMBID == "rec-seed" || tr.Title == "Seed Song" {
			t.Fatalf("seed track leaked into radio batch: %+v", tr)
		}
		if tr.Title == "Unrelated Local" {
			t.Fatalf("unrelated local fallback leaked into radio batch: %+v", tr)
		}
	}
	for _, want := range []string{"Sim One", "Fusion Track", "Lastfm Direct", "LB Radio Song", "Seed Local Bonus"} {
		if _, ok := titles[want]; !ok {
			t.Fatalf("expected %q in fused radio batch, got %+v", want, batch.Tracks)
		}
	}
	if fusion, ok := titles["Fusion Track"]; !ok || fusion.ArtistName != "Fusion Artist" {
		t.Fatalf("fusion metadata = %+v", fusion)
	}
	providers := strings.Join(batch.ProvidersUsed, ",")
	for _, want := range []string{"listenbrainz", "deezer", "lastfm", "local"} {
		if !strings.Contains(providers, want) {
			t.Fatalf("providers_used %q missing %q", providers, want)
		}
	}
	raw, _ := json.Marshal(batch)
	if strings.Contains(string(raw), "SECRET_TOKEN") || strings.Contains(string(raw), "api_key=") {
		t.Fatalf("secret leaked into radio response: %s", string(raw))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lastFMQueries) == 0 {
		t.Fatal("expected Last.fm requests")
	}
}

func TestM94RadioGraphWalkRefillsBeyondFirstHopAndAppliesFeedback(t *testing.T) {
	var mu sync.Mutex
	var lbCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/similar-artists/json":
			id := r.URL.Query().Get("artist_mbids")
			mu.Lock()
			lbCalls++
			mu.Unlock()
			_ = id
			rows := make([]map[string]any, 0, 12)
			for i := 1; i <= 12; i++ {
				rows = append(rows, map[string]any{"artist_mbid": fmt.Sprintf("art-%d", i), "name": fmt.Sprintf("Artist %d", i), "score": 1000 - i})
			}
			_ = json.NewEncoder(w).Encode(rows)
		case "/similar-recordings/json":
			_, _ = w.Write([]byte(`[]`))
		case "/1/explore/lb-radio":
			_, _ = w.Write([]byte(`{"payload":{"jspf":{"playlist":{"track":[]}}}}`))
		default:
			if strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/") {
				id := strings.TrimPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/")
				rows := make([]map[string]any, 0, 5)
				for i := 0; i < 5; i++ {
					rows = append(rows, map[string]any{
						"recording_mbid":     fmt.Sprintf("rec-%s-%d", id, i),
						"recording_name":     fmt.Sprintf("Song %s %d", id, i),
						"release_group_mbid": fmt.Sprintf("rg-%s", id),
						"release_name":       "Album",
						"artist_name":        "Artist " + strings.TrimPrefix(id, "art-"),
						"length":             200000,
					})
				}
				_ = json.NewEncoder(w).Encode(rows)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "graph.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	hc := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	hc.SetHostInterval(srv.Listener.Addr().String(), time.Millisecond)
	lb := NewListenBrainzClient(srv.URL, hc, library.NewMetadataCache(db)).WithLabsBaseURL(srv.URL)
	settings := config.MetadataSettings{ListenBrainzEnabled: true}
	gen := NewRadioGenerator(RadioOptions{
		ListenBrainz: lb,
		Settings:     func() config.MetadataSettings { return settings },
		IsOffline:    func() bool { return false },
	})
	batch, err := gen.StartRadio(context.Background(), RadioSeed{
		SeedType: "artist", ArtistMBID: "art-seed", ArtistName: "Seed Artist",
	}, 18, RadioModeBalanced)
	if err != nil {
		t.Fatalf("StartRadio: %v", err)
	}
	if batch.Mode != RadioModeBalanced {
		t.Fatalf("mode = %q", batch.Mode)
	}
	all := make([]TrackMeta, 0, 80)
	all = append(all, batch.Tracks...)
	for i := 0; i < 3; i++ {
		next, err := gen.NextBatch(context.Background(), batch.SessionID, nil, nil, 12)
		if err != nil {
			t.Fatalf("NextBatch %d: %v", i, err)
		}
		if next.SessionID != batch.SessionID {
			t.Fatalf("session id changed: %q", next.SessionID)
		}
		all = append(all, next.Tracks...)
	}
	seen := map[string]struct{}{}
	for _, tr := range all {
		key := strings.ToLower(tr.RecordingMBID)
		if key == "" {
			key = strings.ToLower(tr.ArtistName + "|" + tr.Title)
		}
		if _, dup := seen[key]; dup {
			t.Fatalf("duplicate track across refills: %+v", tr)
		}
		seen[key] = struct{}{}
	}
	if len(seen) <= 40 {
		t.Fatalf("expected >40 unique tracks from graph-walk refills, got %d (calls=%d)", len(seen), lbCalls)
	}

	// Feedback weights + SetMode validation.
	weight, err := gen.Feedback(context.Background(), RadioFeedbackRequest{
		SessionID: batch.SessionID, ArtistName: "Artist 1", Action: RadioFeedbackSkipEarly,
	})
	if err != nil || weight < 0.49 || weight > 0.51 {
		t.Fatalf("skip_early weight = %v err=%v", weight, err)
	}
	weight, err = gen.Feedback(context.Background(), RadioFeedbackRequest{
		SessionID: batch.SessionID, ArtistName: "Artist 1", Action: RadioFeedbackLiked,
	})
	if err != nil || weight < 0.67 || weight > 0.70 {
		t.Fatalf("liked weight = %v err=%v", weight, err)
	}
	weight, err = gen.Feedback(context.Background(), RadioFeedbackRequest{
		SessionID: batch.SessionID, ArtistName: "Artist 2", Action: RadioFeedbackThumbsDown,
	})
	if err != nil || weight > 0.16 {
		t.Fatalf("thumbs_down weight = %v err=%v", weight, err)
	}
	if _, err := gen.Feedback(context.Background(), RadioFeedbackRequest{SessionID: batch.SessionID, ArtistName: "A", Action: "bogus"}); !errors.Is(err, ErrInvalidRadioInput) {
		t.Fatalf("bogus feedback err = %v", err)
	}
	if _, err := gen.SetMode(context.Background(), batch.SessionID, "bogus"); !errors.Is(err, ErrInvalidRadioInput) {
		t.Fatalf("bogus mode err = %v", err)
	}
	mode, err := gen.SetMode(context.Background(), batch.SessionID, "discovery")
	if err != nil || mode != RadioModeDiscovery {
		t.Fatalf("SetMode discovery = %q err=%v", mode, err)
	}
	if _, err := gen.NextBatch(context.Background(), batch.SessionID, nil, nil, 4, "focused"); err != nil {
		t.Fatalf("NextBatch mode override: %v", err)
	}
}

func TestM94RadioOfflineUsesHashtagCoherenceAndNeverDumpsRandomLikedSongs(t *testing.T) {
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "offline.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	libStore := library.NewLibraryStore(db)
	if _, _, err := libStore.ToggleLikedSong(ctx, library.LibraryTrack{
		RecordingMBID: "liked-random", Title: "Random Liked Song", ArtistName: "Completely Unrelated Band",
	}); err != nil {
		t.Fatalf("ToggleLikedSong: %v", err)
	}
	tags := &m94HashtagSource{
		tags: []library.HashtagRef{{Key: "jazz", Label: "Jazz", TotalCount: 2}, {Key: "fusion", Label: "Fusion", TotalCount: 1}},
		pages: map[string][]library.HashtagTrack{
			"jazz": {
				{TrackKey: "track:jazz artist|blue note", RecordingMBID: "rec-jazz-1", Title: "Blue Note", ArtistName: "Jazz Artist", AvailabilityTier: AvailabilityLocal},
				{TrackKey: "track:jazz artist|second take", RecordingMBID: "rec-jazz-2", Title: "Second Take", ArtistName: "Jazz Artist", AvailabilityTier: AvailabilityLocal},
			},
			"fusion": {
				{TrackKey: "track:jazz artist|blue note", RecordingMBID: "rec-jazz-1", Title: "Blue Note", ArtistName: "Jazz Artist", AvailabilityTier: AvailabilityLocal},
			},
		},
	}
	gen := NewRadioGenerator(RadioOptions{
		History:   libStore,
		Hashtags:  tags,
		IsOffline: func() bool { return true },
		Settings:  func() config.MetadataSettings { return config.MetadataSettings{} },
	})
	batch, err := gen.StartRadio(ctx, RadioSeed{SeedType: "artist", ArtistMBID: "art-seed", ArtistName: "Seed Artist"}, 8)
	if err != nil {
		t.Fatalf("offline StartRadio: %v", err)
	}
	if !batch.Degraded || batch.DegradedReason != RadioDegradedOfflineTag {
		t.Fatalf("degraded=%v reason=%q warning=%q", batch.Degraded, batch.DegradedReason, batch.Warning)
	}
	if !strings.Contains(batch.Warning, "Jazz") || len(batch.Tracks) == 0 {
		t.Fatalf("expected tag-coherent warning + tracks, got %+v", batch)
	}
	for _, tr := range batch.Tracks {
		if tr.Title == "Random Liked Song" {
			t.Fatal("random LikedSongs must never be queued by radio")
		}
	}
	found := false
	for _, tr := range batch.Tracks {
		if tr.Title == "Blue Note" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected Blue Note from overlap-ranked tags, got %+v", batch.Tracks)
	}

	// No matching tags -> honest degraded empty warning, never liked songs.
	emptyGen := NewRadioGenerator(RadioOptions{
		History:   libStore,
		Hashtags:  &m94HashtagSource{},
		IsOffline: func() bool { return true },
		Settings:  func() config.MetadataSettings { return config.MetadataSettings{} },
	})
	emptyBatch, err := emptyGen.StartRadio(ctx, RadioSeed{SeedType: "artist", ArtistMBID: "art-seed", ArtistName: "Seed Artist"}, 8)
	if err != nil {
		t.Fatalf("empty offline StartRadio: %v", err)
	}
	if !emptyBatch.Degraded || emptyBatch.DegradedReason != RadioDegradedNoSimilarTracks || emptyBatch.Warning == "" || len(emptyBatch.Tracks) != 0 {
		t.Fatalf("expected honest no_similar_tracks degradation, got %+v", emptyBatch)
	}
}

func TestM94RadioYouTubeAutomixProviderGatesAndPreservesVideoID(t *testing.T) {
	ctx := context.Background()
	seed := RadioSeed{
		SeedType: "track", ArtistMBID: "art-seed", ArtistName: "Seed Artist",
		Track: &TrackMeta{RecordingMBID: "rec-seed", Title: "Seed Song", ArtistName: "Seed Artist"},
	}
	disabledSettings := config.MetadataSettings{}
	yt := &m94YouTubeSource{tracks: []YouTubeAutomixTrack{{
		VideoID: "dQw4w9WgXcQ", Title: "Automix Song", Artist: "Automix Artist", Album: "Automix Album", DurationMS: 200000,
	}}}
	gen := NewRadioGenerator(RadioOptions{
		Settings:       func() config.MetadataSettings { return disabledSettings },
		YouTubeAutomix: yt,
		IsOffline:      func() bool { return false },
	})
	batch, err := gen.StartRadio(ctx, seed, 6)
	if err != nil {
		t.Fatalf("StartRadio: %v", err)
	}
	if yt.calls != 1 || len(batch.Tracks) != 1 || batch.Tracks[0].YouTubeVideoID != "dQw4w9WgXcQ" {
		t.Fatalf("automix batch = %+v calls=%d", batch, yt.calls)
	}
	if batch.Degraded || len(batch.ProvidersUsed) != 1 || batch.ProvidersUsed[0] != "youtube_automix" {
		t.Fatalf("automix metadata = %+v", batch)
	}
	if strings.Contains(batch.Warning, "http") || strings.Contains(batch.Warning, "token") {
		t.Fatalf("warning leaked URL/token: %q", batch.Warning)
	}

	// Older daemon / disabled source -> silently skipped without Degraded.
	old := &m94YouTubeSource{err: ErrYouTubeAutomixUnsupported}
	oldGen := NewRadioGenerator(RadioOptions{
		Settings:       func() config.MetadataSettings { return disabledSettings },
		YouTubeAutomix: old,
		IsOffline:      func() bool { return false },
	})
	oldBatch, err := oldGen.StartRadio(ctx, seed, 6)
	if err != nil {
		t.Fatalf("unsupported StartRadio: %v", err)
	}
	if oldBatch.Degraded || oldBatch.DegradedReason != "" || len(oldBatch.Tracks) != 0 {
		t.Fatalf("unsupported automix should skip silently without degraded: %+v", oldBatch)
	}
	if old.calls != 1 {
		t.Fatalf("automix provider call count = %d, want 1", old.calls)
	}
}

func TestM94RadioSecretRedaction(t *testing.T) {
	var calls atomic.Int32
	var sawAuth atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/1/explore/lb-radio" && strings.Contains(r.URL.RawQuery, "SECRET_LB_TOKEN") {
			t.Errorf("token leaked in LB Radio query: %s", r.URL.RawQuery)
		}
		if alias := r.Header.Get("Authorization"); alias == "Token SECRET_LB_TOKEN" {
			sawAuth.Store(true)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "secret.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	hc := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	hc.SetRetryPolicy(0, time.Millisecond)
	hc.SetHostInterval(srv.Listener.Addr().String(), time.Millisecond)
	lb := NewListenBrainzClient(srv.URL, hc, library.NewMetadataCache(db)).WithLabsBaseURL(srv.URL)

	// HTTP errors strip query secrets and never include request headers.
	_, err = hc.Get(context.Background(), srv.URL+"/x?api_key=SECRET_API_KEY&token=SECRET_LB_TOKEN",
		RequestOptions{Headers: map[string]string{"Authorization": "Token SECRET_LB_TOKEN"}})
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	if strings.Contains(err.Error(), "SECRET_API_KEY") || strings.Contains(err.Error(), "SECRET_LB_TOKEN") {
		t.Fatalf("HTTP error leaked secret/query: %v", err)
	}
	if strings.Contains(err.Error(), "?") {
		t.Fatalf("HTTP error must omit query strings: %v", err)
	}

	// Authenticated LB Radio: token only in Authorization header, never cached.
	for i := 0; i < 2; i++ {
		if _, err := lb.GetLBRadioTracks(context.Background(), "SECRET_LB_TOKEN", "art-1", "medium", 5); err == nil {
			t.Fatal("expected upstream error from 500 server")
		}
	}
	if !sawAuth.Load() {
		t.Fatal("LB Radio did not send Authorization: Token header")
	}
	if calls.Load() < 2 {
		t.Fatalf("LB Radio must not cache authenticated responses; calls=%d", calls.Load())
	}

	// Radio warnings/errors never include provider secrets.
	settings := config.MetadataSettings{
		ListenBrainzEnabled: true, DeezerEnabled: false, LastFMEnabled: true, LastFMAPIKey: "SECRET_LFM_KEY",
	}
	enr := NewEnricherSuite(Endpoints{Deezer: srv.URL + "/deezer", LastFM: srv.URL + "/lastfm"}, hc, library.NewMetadataCache(db))
	gen := NewRadioGenerator(RadioOptions{
		ListenBrainz: lb,
		Enrichers:    enr,
		Secrets:      NewStaticSecrets(LastFMCredentials{}, "SECRET_LB_TOKEN"),
		Settings:     func() config.MetadataSettings { return settings },
		IsOffline:    func() bool { return false },
	})
	batch, err := gen.StartRadio(context.Background(), RadioSeed{SeedType: "artist", ArtistMBID: "art-1", ArtistName: "Artist"}, 6)
	if err != nil {
		t.Fatalf("StartRadio: %v", err)
	}
	raw, _ := json.Marshal(batch)
	for _, secret := range []string{"SECRET_LFM_KEY", "SECRET_LB_TOKEN", "api_key=", "https://"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("radio response leaked %q: %s", secret, string(raw))
		}
	}
}

func TestM94RadioLocalSearchFiltersUnrelatedArtists(t *testing.T) {
	ctx := context.Background()
	local := &mockRadioLocalFallback{tracks: []TrackMeta{
		{RecordingMBID: "local-match", Title: "Real Match", ArtistName: "Seed Artist", AvailabilityTier: AvailabilityLocal},
		{RecordingMBID: "local-feat", Title: "Featured Match", ArtistName: "Seed Artist feat. Guest", AvailabilityTier: AvailabilityLocal},
		{RecordingMBID: "local-false", Title: "False Substring", ArtistName: "Seed Artist Tribute Band", AvailabilityTier: AvailabilityLocal},
		{RecordingMBID: "local-other", Title: "Other Artist Song", ArtistName: "Someone Else", AvailabilityTier: AvailabilityLocal},
	}}
	gen := NewRadioGenerator(RadioOptions{
		LocalFallback: local,
		Settings:      func() config.MetadataSettings { return config.MetadataSettings{} },
		IsOffline:     func() bool { return false },
	})
	batch, err := gen.StartRadio(ctx, RadioSeed{SeedType: "artist", ArtistMBID: "art-seed", ArtistName: "Seed Artist"}, 5)
	if err != nil {
		t.Fatalf("StartRadio: %v", err)
	}
	titles := map[string]bool{}
	for _, tr := range batch.Tracks {
		titles[tr.Title] = true
	}
	if !titles["Real Match"] || !titles["Featured Match"] {
		t.Fatalf("expected exact and featured artist local matches, got %+v", batch.Tracks)
	}
	if titles["False Substring"] || titles["Other Artist Song"] {
		t.Fatalf("unrelated FTS5 substring matches leaked into radio: %+v", batch.Tracks)
	}
}
