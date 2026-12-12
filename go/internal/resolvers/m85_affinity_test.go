package resolvers

import "testing"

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
