package resolvers

import (
	"context"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM85YouTubeAffinityNarrowsPrefetch(t *testing.T) {
	opts := ResolveOptions{MaxCandidates: 10}
	applyPrefetchAffinity(&opts, &SourceAffinity{Kind: "youtube_music", YouTubeAlbumID: "MPREb_x"})
	if !opts.ForceYouTube || opts.IncludeExternal == nil || !*opts.IncludeExternal {
		t.Fatalf("youtube affinity must force external: %+v", opts)
	}
	if len(opts.OnlyProviderKinds) != 1 || opts.OnlyProviderKinds[0] != ProviderKindYouTubeMusic {
		t.Fatalf("only provider kinds = %v", opts.OnlyProviderKinds)
	}
}

func TestM85LocalAffinityNeverQueriesProviders(t *testing.T) {
	opts := ResolveOptions{MaxCandidates: 10}
	applyPrefetchAffinity(&opts, &SourceAffinity{Kind: "local"})
	if opts.IncludeExternal == nil || *opts.IncludeExternal {
		t.Fatalf("local affinity must disable external: %+v", opts)
	}
	opts = ResolveOptions{MaxCandidates: 10}
	applyPrefetchAffinity(&opts, &SourceAffinity{Kind: "offline"})
	if opts.IncludeExternal == nil || *opts.IncludeExternal {
		t.Fatalf("offline affinity must disable external: %+v", opts)
	}
}

type m85MemoryAffinity struct{ raw string }

func (m *m85MemoryAffinity) SetTrackSourceAffinity(context.Context, string, string) error { return nil }
func (m *m85MemoryAffinity) TrackSourceAffinity(context.Context, string) (string, bool, error) {
	if m.raw == "" {
		return "", false, nil
	}
	return m.raw, true, nil
}

func TestM85StoredAffinityOutlivesLocalCandidate(t *testing.T) {
	r := &StreamResolver{affinityStore: &m85MemoryAffinity{raw: `{"kind":"youtube_music","youtube_album_id":"MPREb_x"}`}}
	stored := r.StoredTrackAffinity(context.Background(), metadata.TrackMeta{RecordingMBID: "rec-1", Title: "One", ArtistName: "Artist"})
	if stored == nil || stored.Kind != "youtube_music" || stored.YouTubeAlbumID != "MPREb_x" {
		t.Fatalf("stored affinity = %+v", stored)
	}
	if AffinityFromCandidate(StreamCandidate{Tier: 1, ProviderName: "Daemon Library"}) != nil {
		t.Fatal("local candidates must not overwrite a stored affinity")
	}
}
