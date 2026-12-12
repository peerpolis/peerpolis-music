package resolvers

import (
	"context"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m85TorrentBridge struct {
	files []*pbv1.ExternalTorrentFile
}

func (m *m85TorrentBridge) SupportsExternalStreams() bool { return true }
func (m *m85TorrentBridge) InspectExternalTorrent(context.Context, *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	return &pbv1.InspectExternalTorrentResponse{InfoHash: "abc123", Files: m.files, Trackers: []string{"udp://t"}}, nil
}
func (m *m85TorrentBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func TestM85TorrentAffinityBuildsNextFileCandidate(t *testing.T) {
	bridge := &m85TorrentBridge{files: []*pbv1.ExternalTorrentFile{
		{FileIndex: 1, Path: "Artist/01 - First.flac", SizeBytes: 100},
		{FileIndex: 2, Path: "Artist/02 - Second.flac", SizeBytes: 200},
	}}
	r := &StreamResolver{externalBridge: bridge, defaultQuality: QualityLossless}
	cand, err := r.ResolveAffinityCandidate(context.Background(),
		metadata.TrackMeta{Title: "Second", ArtistName: "Artist", AlbumTitle: "Album"},
		&SourceAffinity{Kind: "public_swarm", InfoHash: "abc123", ProviderKind: "torznab"})
	if err != nil || cand == nil {
		t.Fatalf("candidate = %+v err=%v", cand, err)
	}
	if cand.FileIndex == nil || *cand.FileIndex != 2 {
		t.Fatalf("file index = %v", cand.FileIndex)
	}
	if cand.InfoHash != "abc123" || cand.Delivery != DeliverySwarm {
		t.Fatalf("candidate = %+v", cand)
	}
}
