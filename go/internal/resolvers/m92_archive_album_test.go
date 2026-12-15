package resolvers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 92: the album-level Internet Archive pass must run in its own
// parallel goroutine (never starved behind Torznab's 8-call budget), match the
// full album tracklist including accented titles, prefer lossless originals
// over derivative formats under the "highest" profile, and survive the top-20
// cap even against a flood of Torznab results.

const (
	m92AlbumArtist = "Milton Nascimento"
	m92AlbumTitle  = "Coração Vagabundo"
	m92ArchiveItem = "m92-album-item"
	m92TributeItem = "m92-tribute-item"
)

var m92AlbumTracks = []string{
	"Travessia",
	"Coração Vagabundo",
	"Saídas e Bandeiras",
	"Para Lennon e McCartney",
	"Cravo e Canela",
	"Rio de Janeiro",
	"Outono",
	"Canoa, Canoa",
	"Além do Paraíso",
	"Tristesse",
	"Pai Grande",
	"Avenida Paulista",
	"Nada Será Como Antes",
	"Clube da Esquina nº 2",
	"Circo Marimbondo",
}

// m92ArchiveDaemon implements DaemonClient, ExternalTorrentBridge and
// ArchiveBridge so NewStreamResolver wires the ArchiveResolver, the album
// pass and inspection.
type m92ArchiveDaemon struct {
	mu          sync.Mutex
	queries     []string
	fetchedIDs  []string
	inspectReqs int
}

func (d *m92ArchiveDaemon) IsConnected() bool           { return true }
func (d *m92ArchiveDaemon) Status() daemon.DaemonStatus { return daemon.DaemonStatus{} }
func (d *m92ArchiveDaemon) ListGroups(context.Context) ([]*pbv1.GroupSummary, error) {
	return nil, nil
}
func (d *m92ArchiveDaemon) ListShareMounts(context.Context, string) (*pbv1.ListSharesResponse, error) {
	return nil, nil
}
func (d *m92ArchiveDaemon) ListStorageLeases(context.Context, string) (*pbv1.ListPoolLeasesResponse, error) {
	return nil, nil
}
func (d *m92ArchiveDaemon) Search(context.Context, *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	return nil, nil
}
func (d *m92ArchiveDaemon) GetSwarmHealth(context.Context, string, string) (*pbv1.SwarmStatus, error) {
	return nil, nil
}
func (d *m92ArchiveDaemon) BuildStreamURL(streamURL, groupID, piecesRootHex string) string {
	return streamURL
}

func (d *m92ArchiveDaemon) SupportsExternalStreams() bool { return true }

func (d *m92ArchiveDaemon) SupportsArchive() bool { return true }

func (d *m92ArchiveDaemon) SearchArchive(_ context.Context, req *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	d.mu.Lock()
	d.queries = append(d.queries, req.GetQuery())
	d.mu.Unlock()
	// Every query returns the same candidate pool: the real album, a tribute
	// decoy, and restricted/dark items that must never be fetched.
	return &pbv1.SearchArchiveResponse{
		Items: []*pbv1.ArchiveSearchItem{
			{Identifier: m92ArchiveItem, Title: m92AlbumArtist + " - " + m92AlbumTitle, Creator: m92AlbumArtist, Mediatype: "audio"},
			{Identifier: m92TributeItem, Title: "Tribute to " + m92AlbumTitle, Creator: "Various Artists", Mediatype: "audio"},
			{Identifier: "m92-restricted-item", Title: m92AlbumTitle, Creator: m92AlbumArtist, Mediatype: "audio", Restricted: true},
			{Identifier: "m92-dark-item", Title: m92AlbumTitle, Creator: m92AlbumArtist, Mediatype: "audio", Dark: true},
		},
	}, nil
}

func (d *m92ArchiveDaemon) GetArchiveItem(_ context.Context, identifier string) (*pbv1.GetArchiveItemResponse, error) {
	d.mu.Lock()
	d.fetchedIDs = append(d.fetchedIDs, identifier)
	d.mu.Unlock()
	switch identifier {
	case m92ArchiveItem:
		return &pbv1.GetArchiveItemResponse{
			Item:  &pbv1.ArchiveItem{Identifier: m92ArchiveItem, Title: m92AlbumArtist + " - " + m92AlbumTitle, Creator: m92AlbumArtist, Mediatype: "audio"},
			Files: m92ArchiveAlbumFiles(),
		}, nil
	case m92TributeItem:
		files := make([]*pbv1.ArchiveFile, 0, len(m92AlbumTracks))
		for i := range m92AlbumTracks {
			files = append(files, &pbv1.ArchiveFile{
				Name:       fmt.Sprintf("%02d - Tribute Jam %02d.mp3", i+1, i+1),
				Format:     "MP3",
				MimeType:   "audio/mpeg",
				SizeBytes:  4_000_000,
				Source:     "derivative",
				Title:      fmt.Sprintf("Tribute Jam %02d", i+1),
				TrackNo:    uint32(i + 1),
				DurationMs: 200_000,
			})
		}
		return &pbv1.GetArchiveItemResponse{
			Item:  &pbv1.ArchiveItem{Identifier: m92TributeItem, Title: "Tribute to " + m92AlbumTitle, Creator: "Various Artists", Mediatype: "audio"},
			Files: files,
		}, nil
	default:
		return &pbv1.GetArchiveItemResponse{}, nil
	}
}

func (d *m92ArchiveDaemon) OpenArchiveStream(context.Context, *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error) {
	return &pbv1.OpenArchiveStreamResponse{}, nil
}

// m92ArchiveAlbumFiles builds the 15-track album as FLAC originals plus MP3
// derivatives of the same logical tracks, a private file and non-audio files.
// Two originals carry cryptic names so the ID3 title/track_no synthesis is
// exercised.
func m92ArchiveAlbumFiles() []*pbv1.ArchiveFile {
	files := make([]*pbv1.ArchiveFile, 0, len(m92AlbumTracks)*2+4)
	for i, title := range m92AlbumTracks {
		name := fmt.Sprintf("%02d - %s.flac", i+1, title)
		if i == 4 || i == 13 {
			// Cryptic originals: only the ID3 metadata identifies the track.
			name = fmt.Sprintf("%02d.flac", i+1)
		}
		files = append(files, &pbv1.ArchiveFile{
			Name:       name,
			Format:     "Flac",
			MimeType:   "audio/flac",
			SizeBytes:  40_000_000,
			Source:     "original",
			Title:      title,
			Artist:     m92AlbumArtist,
			Album:      m92AlbumTitle,
			TrackNo:    uint32(i + 1),
			DurationMs: 240_000,
			Seedable:   true,
		})
	}
	for i, title := range m92AlbumTracks {
		files = append(files, &pbv1.ArchiveFile{
			Name:       fmt.Sprintf("%02d - %s_64kb.mp3", i+1, title),
			Format:     "MP3",
			MimeType:   "audio/mpeg",
			SizeBytes:  4_000_000,
			Source:     "derivative",
			Original:   fmt.Sprintf("%02d - %s.flac", i+1, title),
			Title:      title,
			Artist:     m92AlbumArtist,
			Album:      m92AlbumTitle,
			TrackNo:    uint32(i + 1),
			DurationMs: 240_000,
		})
	}
	files = append(files,
		&pbv1.ArchiveFile{Name: "cover.jpg", Format: "JPEG", MimeType: "image/jpeg", SizeBytes: 300_000},
		&pbv1.ArchiveFile{Name: "liner-notes.pdf", Format: "Text", MimeType: "application/pdf", SizeBytes: 90_000},
		&pbv1.ArchiveFile{Name: "secret.flac", Format: "Flac", MimeType: "audio/flac", SizeBytes: 900_000, Private: true},
	)
	return files
}

func (d *m92ArchiveDaemon) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	d.mu.Lock()
	d.inspectReqs++
	d.mu.Unlock()
	files := make([]*pbv1.ExternalTorrentFile, 0, len(m92AlbumTracks))
	for i, title := range m92AlbumTracks {
		files = append(files, &pbv1.ExternalTorrentFile{
			FileIndex: int32(i), Path: fmt.Sprintf("%s/%02d - %s.flac", m92AlbumTitle, i+1, title), SizeBytes: 40_000_000,
		})
	}
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash: req.GetInfoHash(), TorrentName: m92AlbumArtist + " - " + m92AlbumTitle,
		Files: files, TotalFileCount: uint32(len(files)), AudioFileCount: uint32(len(files)),
	}, nil
}

func (d *m92ArchiveDaemon) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return &pbv1.OpenExternalPublicStreamResponse{}, nil
}

// m92TorznabProvider is one of ten indexers whose combined call demand (10)
// exceeds albumSourceMaxProviderCalls = 8, the exact budget pressure that
// starved the old per-track Archive path.
type m92TorznabProvider struct {
	id       string
	priority int
	cands    int
}

func (p *m92TorznabProvider) ID() string    { return p.id }
func (p *m92TorznabProvider) Kind() string  { return ProviderKindTorznab }
func (p *m92TorznabProvider) Name() string  { return "M92 Indexer " + p.id }
func (p *m92TorznabProvider) Priority() int { return p.priority }

func (p *m92TorznabProvider) Resolve(_ context.Context, _ metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	out := make([]StreamCandidate, 0, p.cands)
	for i := 0; i < p.cands; i++ {
		hash := fmt.Sprintf("%036x%03d1", p.priority, i)
		out = append(out, StreamCandidate{
			CandidateID:   fmt.Sprintf("m92-%s-%d", p.id, i),
			Tier:          TierExternal,
			Visibility:    "PUBLIC_OPEN",
			InfoHash:      hash,
			ProviderID:    p.id,
			ProviderKind:  ProviderKindTorznab,
			ProviderName:  "M92 Indexer " + p.id,
			ReleaseTitle:  m92AlbumArtist + " - " + m92AlbumTitle + " [FLAC]",
			Seeders:       30 + p.priority,
			Codec:         "FLAC",
			RelevanceTier: RelevanceExactAlbumTrack,
			SourceLabel:   "External",
		})
	}
	return out, nil
}

func m92AlbumTrackMeta() []metadata.TrackMeta {
	tracks := make([]metadata.TrackMeta, 0, len(m92AlbumTracks))
	for i, title := range m92AlbumTracks {
		tracks = append(tracks, metadata.TrackMeta{
			RecordingMBID: fmt.Sprintf("m92-rec-%02d", i+1),
			Title:         title,
			ArtistName:    m92AlbumArtist,
			AlbumTitle:    m92AlbumTitle,
			TrackNumber:   i + 1,
			DurationMS:    240_000,
		})
	}
	return tracks
}

func TestM92ArchiveAlbumSourcesMatchesFullTracklistAndNeverStarvesBehindTorznab(t *testing.T) {
	daemon := &m92ArchiveDaemon{}
	stream := NewStreamResolver(daemon, QualityLossless)
	torznabTotal := 0
	for i := 1; i <= 10; i++ {
		cands := 3
		if i > 5 {
			cands = 2
		}
		torznabTotal += cands
		stream.RegisterExternalResolver(&m92TorznabProvider{id: fmt.Sprintf("tz%02d", i), priority: i, cands: cands})
	}
	if torznabTotal != 25 {
		t.Fatalf("fixture must produce 25 Torznab torrents, got %d", torznabTotal)
	}
	resolver := NewAlbumSourceResolver(stream)

	tracks := m92AlbumTrackMeta()
	res, err := resolver.Resolve(context.Background(), AlbumSourcesOptions{
		Tracks:               tracks,
		AlbumTitle:           m92AlbumTitle,
		ArtistName:           m92AlbumArtist,
		IncludeExternal:      true,
		SkipLocal:            true,
		Quality:              "highest",
		TotalTimeout:         15 * time.Second,
		ProviderTimeout:      3 * time.Second,
		ProviderPhaseTimeout: 6 * time.Second,
		InspectTimeout:       2 * time.Second,
		InspectConcurrency:   4,
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	// The dedicated pass must run despite 10 Torznab providers exhausting the
	// 8-call provider budget.
	if !res.ArchiveQueried {
		t.Fatal("album-level Internet Archive pass never ran (starved behind Torznab)")
	}
	daemon.mu.Lock()
	queries := append([]string(nil), daemon.queries...)
	fetched := append([]string(nil), daemon.fetchedIDs...)
	daemon.mu.Unlock()
	if len(queries) == 0 || len(queries) > archiveAlbumMaxQueries {
		t.Fatalf("archive queries = %d, want 1..3", len(queries))
	}
	wantFirst := `title:"` + m92AlbumTitle + `" AND creator:"` + m92AlbumArtist + `" AND mediatype:audio`
	if queries[0] != wantFirst {
		t.Fatalf("first query = %q, want %q", queries[0], wantFirst)
	}
	if len(fetched) > archiveAlbumMaxItems {
		t.Fatalf("archive item fetches = %d, want <= %d", len(fetched), archiveAlbumMaxItems)
	}
	for _, id := range fetched {
		if id == "m92-restricted-item" || id == "m92-dark-item" {
			t.Fatalf("restricted/dark item %q must never be fetched", id)
		}
	}

	var archiveSrc *AlbumSource
	torznabRows := 0
	for i := range res.Sources {
		src := &res.Sources[i]
		if isArchiveAlbumSource(*src) {
			if archiveSrc == nil {
				archiveSrc = src
			}
			continue
		}
		torznabRows++
	}
	if archiveSrc == nil {
		t.Fatal("no Internet Archive source survived the top-20 cap alongside 25 Torznab results")
	}
	if torznabRows != albumSourceMaxSources-1 {
		t.Fatalf("torznab rows = %d, want %d (cap must stay at 20)", torznabRows, albumSourceMaxSources-1)
	}

	// Full-tracklist match with accented titles and ID3 synthesis.
	if archiveSrc.MatchedTracks != len(tracks) || archiveSrc.TotalTracks != len(tracks) || archiveSrc.Percent != 100 {
		t.Fatalf("archive coverage = %d/%d (%d%%), want 15/15 (100%%)",
			archiveSrc.MatchedTracks, archiveSrc.TotalTracks, archiveSrc.Percent)
	}
	if archiveSrc.InspectState != "ready" || !archiveSrc.Downloadable || archiveSrc.Delivery != DeliveryArchive {
		t.Fatalf("archive row state = %q downloadable=%v delivery=%q, want ready/true/archive",
			archiveSrc.InspectState, archiveSrc.Downloadable, archiveSrc.Delivery)
	}
	if archiveSrc.ProviderKind != ProviderKindArchive || archiveSrc.ProviderName != "Internet Archive" ||
		archiveSrc.ArchiveIdentifier != m92ArchiveItem || archiveSrc.Tier != TierExternal {
		t.Fatalf("archive row identity wrong: %+v", archiveSrc)
	}
	if archiveSrc.Codec != "FLAC" || archiveSrc.Quality != "lossless" {
		t.Fatalf("archive codec/quality = %q/%q, want FLAC/lossless (originals preferred under highest)", archiveSrc.Codec, archiveSrc.Quality)
	}
	if len(archiveSrc.TrackCandidates) != len(tracks) {
		t.Fatalf("archive track candidates = %d, want %d", len(archiveSrc.TrackCandidates), len(tracks))
	}
	for i, tr := range tracks {
		cand, ok := archiveSrc.TrackCandidates[albumTrackKey(tr)]
		if !ok {
			t.Fatalf("track %d (%q) has no archive candidate", i+1, tr.Title)
		}
		if !strings.EqualFold(cand.Codec, "flac") {
			t.Fatalf("track %d candidate codec = %q, want flac original (not the mp3 derivative)", i+1, cand.Codec)
		}
		if cand.Delivery != DeliveryArchive || cand.ArchiveIdentifier != m92ArchiveItem || cand.CandidateID == "" {
			t.Fatalf("track %d candidate malformed: %+v", i+1, cand)
		}
	}
	// The cryptic originals keep their real file names on the candidate.
	cryptic := archiveSrc.TrackCandidates[albumTrackKey(tracks[4])]
	if cryptic.FileName != "05.flac" {
		t.Fatalf("cryptic original file name = %q, want 05.flac", cryptic.FileName)
	}
	if archiveSrc.SizeBytes == 0 {
		t.Fatal("archive source must carry a non-zero total size")
	}

	// The tribute decoy must never become a source.
	for i := range res.Sources {
		if res.Sources[i].ArchiveIdentifier == m92TributeItem {
			t.Fatal("unrelated tribute album was admitted as a source (false positive)")
		}
	}
}

// TestM92PreserveArchiveSourceInCap proves the top-20 safety net directly: a
// ranked list whose Archive entry sits past the cap must keep it by swapping
// out the lowest-ranked plain torrent row.
func TestM92PreserveArchiveSourceInCap(t *testing.T) {
	tracks := m92AlbumTrackMeta()
	sources := make([]AlbumSource, 0, albumSourceMaxSources+2)
	for i := 0; i < albumSourceMaxSources; i++ {
		sources = append(sources, AlbumSource{
			SourceID: fmt.Sprintf("src_tz_%02d", i), SourceKey: fmt.Sprintf("external:hash:%032x", i),
			Tier: TierExternal, MatchedTracks: 15, TotalTracks: 15, Percent: 100,
			ReleaseTitle: "Torznab Flood", Seeders: 50, Downloadable: true,
		})
	}
	archive := AlbumSource{
		SourceID: "src_archive_x", SourceKey: "external:archive:x", Tier: TierExternal,
		ProviderKind: ProviderKindArchive, Delivery: DeliveryArchive, ArchiveIdentifier: "x",
		MatchedTracks: 15, TotalTracks: len(tracks), Percent: 100, Downloadable: true,
	}
	sources = append(sources, archive)

	trimmed := preserveArchiveSourceInCap(sources, albumSourceMaxSources)
	if len(trimmed) != albumSourceMaxSources {
		t.Fatalf("trimmed length = %d, want %d", len(trimmed), albumSourceMaxSources)
	}
	found := false
	for _, src := range trimmed {
		if src.SourceID == archive.SourceID && src.MatchedTracks >= 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("matched Internet Archive source was dropped by the top-20 cap")
	}

	// An Archive row already inside the cap stays untouched (no swap).
	withArchiveFirst := append([]AlbumSource{archive}, sources...)
	kept := preserveArchiveSourceInCap(withArchiveFirst, albumSourceMaxSources)
	if len(kept) != albumSourceMaxSources || kept[0].SourceID != archive.SourceID {
		t.Fatalf("in-cap archive row must be preserved in place, got %d rows", len(kept))
	}

	// Zero-match Archive rows must NOT evict a torrent row.
	zero := archive
	zero.SourceID = "src_archive_zero"
	zero.MatchedTracks = 0
	tail := append(append([]AlbumSource(nil), sources...), zero)
	trimmedZero := preserveArchiveSourceInCap(tail, albumSourceMaxSources)
	for _, src := range trimmedZero {
		if src.SourceID == zero.SourceID {
			t.Fatal("zero-match archive row must not be preserved by the cap")
		}
	}
}
