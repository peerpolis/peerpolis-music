package resolvers

import (
	"context"
	"log/slog"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeArchiveBridge struct {
	opened *pbv1.OpenArchiveStreamRequest
}

func (f *fakeArchiveBridge) SupportsArchive() bool { return true }
func (f *fakeArchiveBridge) SearchArchive(context.Context, *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	return &pbv1.SearchArchiveResponse{Items: []*pbv1.ArchiveSearchItem{{Identifier: "item-1", Title: "Album"}}}, nil
}
func (f *fakeArchiveBridge) GetArchiveItem(context.Context, string) (*pbv1.GetArchiveItemResponse, error) {
	return &pbv1.GetArchiveItemResponse{
		Item: &pbv1.ArchiveItem{Identifier: "item-1", Title: "Album", Creator: "Artist"},
		Files: []*pbv1.ArchiveFile{{
			Name: "01 - Track.flac", Format: "Flac", Title: "Track", Artist: "Artist", Album: "Album",
			SizeBytes: 42, Seedable: true, MimeType: "audio/flac",
		}},
	}, nil
}
func (f *fakeArchiveBridge) OpenArchiveStream(_ context.Context, req *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error) {
	f.opened = req
	return &pbv1.OpenArchiveStreamResponse{
		StreamUrl: "http://127.0.0.1:17420/stream/archive/abcdef0123456789abcdef0123456789",
		FileName:  req.GetFileName(), SizeBytes: 42, MimeType: "audio/flac", Seedable: true,
	}, nil
}

func TestArchiveResolverResolveAndOpenLoopback(t *testing.T) {
	bridge := &fakeArchiveBridge{}
	resolver := &StreamResolver{archiveBridge: bridge, matcher: NewTrackMatcher(), logger: slog.Default()}
	archive := NewArchiveResolver(bridge)
	cands, err := archive.Resolve(context.Background(), metadata.TrackMeta{
		Title: "Track", ArtistName: "Artist", AlbumTitle: "Album", DurationMS: 200000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(cands) == 0 || cands[0].Delivery != DeliveryArchive || cands[0].ArchiveIdentifier != "item-1" {
		t.Fatalf("candidates = %+v", cands)
	}
	res, err := resolver.OpenCandidate(context.Background(), cands[0], metadata.TrackMeta{Title: "Track"}, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if bridge.opened == nil || bridge.opened.GetIdentifier() != "item-1" {
		t.Fatalf("open request = %+v", bridge.opened)
	}
	if res.Candidate.StreamURL == "" || res.Candidate.SizeBytes != 42 {
		t.Fatalf("open result = %+v", res)
	}
}

type fakeDaemonForArchive struct {
	*fakeArchiveBridge
	supported bool
}

func (f *fakeDaemonForArchive) IsConnected() bool           { return true }
func (f *fakeDaemonForArchive) Status() daemon.DaemonStatus { return daemon.DaemonStatus{} }
func (f *fakeDaemonForArchive) ListGroups(context.Context) ([]*pbv1.GroupSummary, error) {
	return nil, nil
}
func (f *fakeDaemonForArchive) ListShareMounts(context.Context, string) (*pbv1.ListSharesResponse, error) {
	return nil, nil
}
func (f *fakeDaemonForArchive) ListStorageLeases(context.Context, string) (*pbv1.ListPoolLeasesResponse, error) {
	return nil, nil
}
func (f *fakeDaemonForArchive) Search(context.Context, *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	return nil, nil
}
func (f *fakeDaemonForArchive) GetSwarmHealth(context.Context, string, string) (*pbv1.SwarmStatus, error) {
	return nil, nil
}
func (f *fakeDaemonForArchive) BuildStreamURL(streamURL, groupID, piecesRootHex string) string {
	return streamURL
}
func (f *fakeDaemonForArchive) SupportsArchive() bool { return f.supported }

func TestNewStreamResolverRegistersArchiveBeforeProbe(t *testing.T) {
	fake := &fakeDaemonForArchive{fakeArchiveBridge: &fakeArchiveBridge{}, supported: false}
	resolver := NewStreamResolver(fake, "lossless")
	providers, err := resolver.activeExternalResolvers(context.Background())
	if err != nil {
		t.Fatalf("providers: %v", err)
	}
	found := false
	for _, p := range providers {
		if p.Kind() == ProviderKindArchive {
			found = true
		}
	}
	if !found {
		t.Fatalf("archive resolver was not registered before capability probe: %+v", providers)
	}
}

type disabledArchiveBridge struct{ fakeArchiveBridge }

func (d *disabledArchiveBridge) SearchArchive(context.Context, *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	return nil, status.Error(codes.FailedPrecondition, "archive provider is disabled")
}

func TestArchiveResolverDisabledIsSilent(t *testing.T) {
	archive := NewArchiveResolver(&disabledArchiveBridge{})
	cands, err := archive.Resolve(context.Background(), metadata.TrackMeta{Title: "Track", ArtistName: "Artist"}, ResolveOptions{})
	if err != nil || len(cands) != 0 {
		t.Fatalf("disabled archive resolve = %+v err=%v, want empty/nil", cands, err)
	}
}

func TestArchiveSearchQueriesPreferAlbumField(t *testing.T) {
	queries := archiveSearchQueries(metadata.TrackMeta{
		AlbumTitle: "Plastic Soda", ArtistName: "Jupiter Apple", Title: "Track",
	})
	if len(queries) == 0 {
		t.Fatal("no queries")
	}
	if queries[0] != `title:"Plastic Soda" AND mediatype:audio` {
		t.Fatalf("first query = %q", queries[0])
	}
	foundArtistAlbum := false
	for _, q := range queries {
		if q == `title:"Plastic Soda" AND mediatype:audio AND creator:"Jupiter Apple"` {
			foundArtistAlbum = true
		}
	}
	if !foundArtistAlbum {
		t.Fatalf("artist+album fallback missing: %+v", queries)
	}
}

type deepCutsBridge struct {
	files []*pbv1.ArchiveFile
}

func (d *deepCutsBridge) SupportsArchive() bool { return true }
func (d *deepCutsBridge) SearchArchive(context.Context, *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	return &pbv1.SearchArchiveResponse{Items: []*pbv1.ArchiveSearchItem{{Identifier: "deep-cuts-other", Title: "Deep Cuts"}}}, nil
}
func (d *deepCutsBridge) GetArchiveItem(context.Context, string) (*pbv1.GetArchiveItemResponse, error) {
	return &pbv1.GetArchiveItemResponse{
		Item:  &pbv1.ArchiveItem{Identifier: "deep-cuts-other", Title: "Deep Cuts", Creator: "The Knife"},
		Files: d.files,
	}, nil
}
func (d *deepCutsBridge) OpenArchiveStream(context.Context, *pbv1.OpenArchiveStreamRequest) (*pbv1.OpenArchiveStreamResponse, error) {
	return nil, nil
}

func TestArchiveResolverRejectsSameAlbumNameWrongArtist(t *testing.T) {
	bridge := &deepCutsBridge{files: []*pbv1.ArchiveFile{{
		Name: "Deep Cuts/01 The Knife - Heartbeats.flac", Title: "Heartbeats",
		Artist: "The Knife", Album: "Deep Cuts", DurationMs: 231830, Format: "Flac",
	}}}
	cands, err := NewArchiveResolver(bridge).Resolve(context.Background(), metadata.TrackMeta{
		Title: "Digital Love", ArtistName: "Daft Punk", AlbumTitle: "Deep Cuts", DurationMS: 224000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("same album name wrong artist produced candidates: %+v", cands)
	}
}

func TestArchiveResolverRejectsDurationMismatch(t *testing.T) {
	bridge := &deepCutsBridge{files: []*pbv1.ArchiveFile{{
		Name: "Deep Cuts/01 Digital Love.flac", Title: "Digital Love",
		Artist: "Daft Punk", Album: "Deep Cuts", DurationMs: 340000, Format: "Flac",
	}}}
	cands, err := NewArchiveResolver(bridge).Resolve(context.Background(), metadata.TrackMeta{
		Title: "Digital Love", ArtistName: "Daft Punk", AlbumTitle: "Deep Cuts", DurationMS: 224000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("duration mismatch produced candidates: %+v", cands)
	}
}

func TestArchiveResolverAcceptsCompilationArtist(t *testing.T) {
	bridge := &deepCutsBridge{files: []*pbv1.ArchiveFile{{
		Name: "Deep Cuts/01 Daft Punk - Digital Love.flac", Title: "Digital Love",
		Artist: "Various Artists", Album: "Deep Cuts", DurationMs: 224500, Format: "Flac",
	}}}
	cands, err := NewArchiveResolver(bridge).Resolve(context.Background(), metadata.TrackMeta{
		Title: "Digital Love", ArtistName: "Daft Punk", AlbumTitle: "Deep Cuts", DurationMS: 224000,
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(cands) != 1 {
		t.Fatalf("compilation candidate = %+v", cands)
	}
}
