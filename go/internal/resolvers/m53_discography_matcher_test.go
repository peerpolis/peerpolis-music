package resolvers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestMatchAlbumTracksDiscographySubtreeBijectionAndPast2000Files(t *testing.T) {
	// Build >2200 files across earlier albums so target album ("2008 - Neon Horizon")
	// sits past file index 2000, AND include decoys with identical song names inside
	// a Live album and a bigger-size 24-bit Greatest Hits anthology.
	var files []*pbv1.ExternalTorrentFile
	idx := int32(0)
	for alb := 1; alb <= 180; alb++ {
		dir := fmt.Sprintf("The Starlight Band - Discography/19%02d - Archive Vol %03d", 80+(alb%20), alb)
		for tr := 1; tr <= 12; tr++ {
			files = append(files, &pbv1.ExternalTorrentFile{
				FileIndex: idx,
				Path:      fmt.Sprintf("%s/%02d - Filler Song %d.flac", dir, tr, tr),
				SizeBytes: 15_000_000,
			})
			idx++
		}
	}

	// Conflicting decoys with larger SizeBytes in Live and Greatest Hits folders.
	decoyDirs := []string{
		"The Starlight Band - Discography/2010 - Live at Tokyo Dome [24-96]",
		"The Starlight Band - Discography/2015 - Greatest Hits [Anthology]",
	}
	for _, d := range decoyDirs {
		for tr := 1; tr <= 6; tr++ {
			files = append(files, &pbv1.ExternalTorrentFile{
				FileIndex: idx,
				Path:      fmt.Sprintf("%s/%02d - Fire and Ice.flac", d, tr),
				SizeBytes: 85_000_000,
			})
			idx++
		}
	}

	// Target studio album with tricky real-world discography variations:
	// - Leading folder ordinal without year on CD parent folder ("04. Neon Horizon")
	// - Roman numeral Part 2 vs "Pt. II", "&" vs "and"
	// - Track 3 has "- 2018 Remaster" & (feat. Guest) mismatch
	// - Multi-disc: CD2/201 (DTT code inside CD2 folder), plus sequential 06 (Disc 2 Track 2)
	// - Track 7 has divergent local filename ("07 - Pista Sete (Instrumental).flac") recovered via in-cluster ordinal Pass 2
	targetDir := "The Starlight Band - Discography/04. Neon Horizon [FLAC]"
	targetFiles := []struct {
		rel string
		sz  uint64
	}{
		{targetDir + "/CD1/01 - Fire & Ice.flac", 30_000_000},
		{targetDir + "/CD1/02 - Midnight Pt. II.flac", 28_000_000},
		{targetDir + "/CD1/03 - Echoes.flac", 31_000_000},
		{targetDir + "/CD1/04 - Same Title Twice.flac", 24_000_000},
		{targetDir + "/CD2/201 - Dawn Break.flac", 27_000_000},
		{targetDir + "/CD2/06 - Sequential Crossing.flac", 26_000_000},
		{targetDir + "/CD2/07 - Pista Sete (Bonus Alt).flac", 25_000_000},
	}
	targetStartIdx := idx
	for _, tf := range targetFiles {
		files = append(files, &pbv1.ExternalTorrentFile{
			FileIndex: idx,
			Path:      tf.rel,
			SizeBytes: tf.sz,
		})
		idx++
	}

	tracks := []metadata.TrackMeta{
		{Title: "Fire and Ice", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 1, TrackNumber: 1},
		{Title: "Midnight Part 2", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 1, TrackNumber: 2},
		{Title: "Echoes (feat. Nova) - 2018 Remaster", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 1, TrackNumber: 3},
		{Title: "Same Title Twice", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 1, TrackNumber: 4},
		{Title: "Dawn Break", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 2, TrackNumber: 1},
		{Title: "Sequential Crossing", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 2, TrackNumber: 2},
		{Title: "Track Seven Original", ArtistName: "The Starlight Band", AlbumTitle: "Neon Horizon", DiscNumber: 2, TrackNumber: 3},
	}
	// Notice in sequential multi-disc numbering: Disc 1 has 4 tracks, so Disc 2 Track 2 = seq 6!
	// And Track 7 (Disc 2 Track 3) sits at track prefix 07 == seq 7!
	outcome := MatchAlbumTracks(files, "The Starlight Band", "Neon Horizon", "The Starlight Band - Complete Discography", tracks, QualityLossless)

	if !outcome.IsDiscography {
		t.Fatalf("expected IsDiscography=true for 2000+ multi-album torrent")
	}
	if outcome.AudioFileCount != len(files) {
		t.Fatalf("AudioFileCount = %d, want %d", outcome.AudioFileCount, len(files))
	}
	if outcome.MatchedFolder != targetDir {
		t.Fatalf("MatchedFolder = %q, want %q", outcome.MatchedFolder, targetDir)
	}
	if len(outcome.Matches) != len(tracks) {
		t.Fatalf("matched %d/%d tracks (%+v)", len(outcome.Matches), len(tracks), outcome.Matches)
	}
	seenIndices := make(map[int32]bool)
	for ti := range tracks {
		m, ok := outcome.Matches[ti]
		if !ok {
			t.Fatalf("track %d (%s) unmatched", ti, tracks[ti].Title)
		}
		if m.FileIndex < targetStartIdx {
			t.Fatalf("track %d (%s) falsely matched decoy FileIndex=%d (%s) outside target album!", ti, tracks[ti].Title, m.FileIndex, m.Path)
		}
		if seenIndices[m.FileIndex] {
			t.Fatalf("duplicate FileIndex %d assigned across tracks", m.FileIndex)
		}
		seenIndices[m.FileIndex] = true
	}
	if len(outcome.AllowedFileIndices) != len(tracks) {
		t.Fatalf("AllowedFileIndices len = %d, want %d", len(outcome.AllowedFileIndices), len(tracks))
	}
}

func TestTorznabFallsBackToDiscographyWhenSpecificHitsAreDeadZeroSeeders(t *testing.T) {
	discHash := strings.Repeat("f", 40)
	deadHash := strings.Repeat("e", 40)

	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("t") == "caps" {
			_, _ = w.Write([]byte(`<caps><searching><search available="yes"/></searching></caps>`))
			return
		}
		searchTerm := strings.ToLower(strings.TrimSpace(q.Get("q")))
		mu.Lock()
		queries = append(queries, searchTerm)
		mu.Unlock()
		switch {
		case strings.Contains(searchTerm, "discography"):
			_, _ = w.Write([]byte(fmt.Sprintf(`<?xml version="1.0"?><rss><channel>
				<item><title>Blue Horizon - Complete Discography FLAC</title>
				<link>magnet:?xt=urn:btih:%s</link>
				<torznab:attr xmlns:torznab="http://torznab.com/schemas/2015/feed" name="infohash" value="%s"/>
				<torznab:attr xmlns:torznab="http://torznab.com/schemas/2015/feed" name="seeders" value="14"/></item>
			</channel></rss>`, discHash, discHash)))
		default:
			// Specific album/track searches return only a dead 0-seeder torrent.
			_, _ = w.Write([]byte(fmt.Sprintf(`<?xml version="1.0"?><rss><channel>
				<item><title>Blue Horizon - Rare Album FLAC</title>
				<link>magnet:?xt=urn:btih:%s</link>
				<torznab:attr xmlns:torznab="http://torznab.com/schemas/2015/feed" name="infohash" value="%s"/>
				<torznab:attr xmlns:torznab="http://torznab.com/schemas/2015/feed" name="seeders" value="0"/></item>
			</channel></rss>`, deadHash, deadHash)))
		}
	}))
	defer srv.Close()

	tr := NewTorznabResolver(library.TorznabIndexerRecord{
		ID:            "idx-discog",
		Name:          "Indexer",
		BaseURL:       srv.URL + "/?apikey=test",
		Enabled:       true,
		PriorityOrder: 10,
	}, srv.Client(), "peerpolis-music-test")

	cands, err := tr.Resolve(context.Background(), metadata.TrackMeta{
		ArtistName: "Blue Horizon",
		AlbumTitle: "Rare Album",
		Title:      "Opening Track",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Torznab Resolve: %v", err)
	}
	foundHealthyDiscog := false
	for _, c := range cands {
		if c.InfoHash == discHash && c.Seeders == 14 {
			foundHealthyDiscog = true
		}
	}
	if !foundHealthyDiscog {
		t.Fatalf("expected healthy seeded discography candidate %s when album results had 0 seeders; queries=%v cands=%+v", discHash, queries, cands)
	}
}

type m53Bridge struct {
	*fakeDaemonClient
	inspectReqs []*pbv1.InspectExternalTorrentRequest
	openReqs    []*pbv1.OpenExternalPublicStreamRequest
	discogFiles []*pbv1.ExternalTorrentFile
}

func (b *m53Bridge) SupportsExternalStreams() bool { return true }

func (b *m53Bridge) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.inspectReqs = append(b.inspectReqs, req)
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "Test Artist - Complete Discography",
		Files:          b.discogFiles,
		TotalFileCount: uint32(len(b.discogFiles) + 10),
		AudioFileCount: uint32(len(b.discogFiles)),
	}, nil
}

func (b *m53Bridge) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	b.openReqs = append(b.openReqs, req)
	return &pbv1.OpenExternalPublicStreamResponse{
		InfoHash:  req.GetInfoHash(),
		FileIndex: req.GetFileIndex(),
		StreamUrl: fmt.Sprintf("http://127.0.0.1:17420/stream/external/%s/%d", req.GetInfoHash(), req.GetFileIndex()),
		SizeBytes: 25_000_000,
		MimeType:  "audio/flac",
	}, nil
}

func TestAlbumSourcesRequestsAudioOnlyAndAttachesSelectiveAllowlist(t *testing.T) {
	discHash := strings.Repeat("a", 40)
	bridge := &m53Bridge{
		fakeDaemonClient: &fakeDaemonClient{
			connected: true,
			status:    daemon.DaemonStatus{Connected: true},
		},
		discogFiles: []*pbv1.ExternalTorrentFile{
			{FileIndex: 1, Path: "Test Artist - Discography/1999 - Debut/01 - Old Song.flac", SizeBytes: 20_000_000},
			{FileIndex: 2, Path: "Test Artist - Discography/1999 - Debut/02 - Old Two.flac", SizeBytes: 21_000_000},
			{FileIndex: 5, Path: "Test Artist - Discography/2003 - Target Album/01 - First Hit.flac", SizeBytes: 25_000_000},
			{FileIndex: 6, Path: "Test Artist - Discography/2003 - Target Album/02 - Second Hit.flac", SizeBytes: 24_000_000},
		},
	}

	r := NewStreamResolver(bridge, QualityLossless)
	r.SetExternalProviderLoader(staticResolversLoader{res: []ExternalResolver{
		&stubExternalResolver{
			id:   "ext-discog",
			name: "Tracker",
			kind: ProviderKindTorznab,
			cands: []StreamCandidate{{
				CandidateID:  "ext-1",
				Tier:         TierExternal,
				ProviderID:   "ext-discog",
				ProviderKind: ProviderKindTorznab,
				ProviderName: "Tracker",
				Visibility:   "PUBLIC_OPEN",
				InfoHash:     discHash,
				ReleaseTitle: "Test Artist - Complete Discography",
				Seeders:      12,
			}},
		},
	}})

	albResolver := NewAlbumSourceResolver(r)
	tracks := []metadata.TrackMeta{
		{RecordingMBID: "r1", ArtistName: "Test Artist", AlbumTitle: "Target Album", Title: "First Hit", TrackNumber: 1},
		{RecordingMBID: "r2", ArtistName: "Test Artist", AlbumTitle: "Target Album", Title: "Second Hit", TrackNumber: 2},
	}
	res, err := albResolver.Resolve(context.Background(), AlbumSourcesOptions{
		Tracks:          tracks,
		ArtistName:      "Test Artist",
		AlbumTitle:      "Target Album",
		IncludeExternal: true,
	})
	if err != nil {
		t.Fatalf("AlbumSourceResolver.Resolve: %v", err)
	}
	if len(bridge.inspectReqs) == 0 || !bridge.inspectReqs[0].GetAudioOnly() {
		t.Fatalf("expected InspectExternalTorrentRequest.AudioOnly=true, got %+v", bridge.inspectReqs)
	}
	if len(res.Sources) == 0 {
		t.Fatalf("expected non-empty sources")
	}
	src := res.Sources[0]
	if !src.IsDiscography || src.AudioFileCount != 4 || src.MatchedTracks != 2 {
		t.Fatalf("unexpected discography source metadata: %+v", src)
	}

	var openedCand StreamCandidate
	for _, c := range src.TrackCandidates {
		if len(c.AllowedFileIndices) != 2 || c.AllowedFileIndices[0] != 5 || c.AllowedFileIndices[1] != 6 {
			t.Fatalf("expected AllowedFileIndices=[5, 6] on track candidate, got %+v", c.AllowedFileIndices)
		}
		openedCand = c
	}

	if _, oerr := r.OpenCandidate(context.Background(), openedCand, tracks[0], QualityLossless); oerr != nil {
		t.Fatalf("OpenCandidate: %v", oerr)
	}
	if len(bridge.openReqs) == 0 || len(bridge.openReqs[0].GetAllowedFileIndices()) != 2 {
		t.Fatalf("expected OpenExternalPublicStreamRequest.AllowedFileIndices=[5,6], got %+v", bridge.openReqs)
	}
}

type staticResolversLoader struct {
	res []ExternalResolver
}

func (l staticResolversLoader) LoadExternalResolvers(context.Context) ([]ExternalResolver, error) {
	return l.res, nil
}
