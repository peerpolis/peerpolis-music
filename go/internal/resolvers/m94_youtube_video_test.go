package resolvers

import (
	"context"
	"errors"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m94YouTubeBridge struct {
	searchCalls int
}

func (b *m94YouTubeBridge) SupportsYouTube() bool { return true }
func (b *m94YouTubeBridge) ProbeYouTube(context.Context, *pbv1.ProbeYouTubeRequest) (*pbv1.ProbeYouTubeResponse, error) {
	return &pbv1.ProbeYouTubeResponse{Enabled: true}, nil
}
func (b *m94YouTubeBridge) SearchYouTube(context.Context, *pbv1.SearchYouTubeRequest) (*pbv1.SearchYouTubeResponse, error) {
	b.searchCalls++
	return nil, errors.New("search must not be called for explicit video id")
}
func (b *m94YouTubeBridge) GetYouTubeAlbum(context.Context, *pbv1.GetYouTubeAlbumRequest) (*pbv1.GetYouTubeAlbumResponse, error) {
	return &pbv1.GetYouTubeAlbumResponse{}, nil
}
func (b *m94YouTubeBridge) OpenYouTubeStream(context.Context, *pbv1.OpenYouTubeStreamRequest) (*pbv1.OpenYouTubeStreamResponse, error) {
	return &pbv1.OpenYouTubeStreamResponse{}, nil
}

func TestM94ResolverPrefersExplicitYouTubeVideoID(t *testing.T) {
	bridge := &m94YouTubeBridge{}
	resolver := NewYouTubeResolver(bridge)
	track := metadata.TrackMeta{
		Title:          "Automix Song",
		ArtistName:     "Automix Artist",
		AlbumTitle:     "Automix Album",
		DurationMS:     200000,
		YouTubeVideoID: "dQw4w9WgXcQ",
	}
	cands, err := resolver.Resolve(context.Background(), track, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if bridge.searchCalls != 0 {
		t.Fatalf("SearchYouTube calls = %d, want 0", bridge.searchCalls)
	}
	if len(cands) != 1 || cands[0].YouTubeVideoID != "dQw4w9WgXcQ" || cands[0].Delivery != DeliveryYouTubeMusic {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
}
