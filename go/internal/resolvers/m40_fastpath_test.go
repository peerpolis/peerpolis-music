package resolvers

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m40CountingDaemon struct {
	*fakeDaemonClient
	searchCalls atomic.Int32
	pins        []*pbv1.LibraryPinInfo
	paths       map[string]string
}

func (m *m40CountingDaemon) Search(ctx context.Context, req *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	m.searchCalls.Add(1)
	return m.fakeDaemonClient.Search(ctx, req)
}

func (m *m40CountingDaemon) SupportsLibrary() bool { return true }

func (m *m40CountingDaemon) ListLibraryPins(context.Context, string, string, uint32) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: m.pins}, nil
}

func (m *m40CountingDaemon) ResolveLibraryPath(_ context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	if key == nil {
		return &pbv1.ResolveLibraryPathResponse{}, nil
	}
	p, ok := m.paths[key.GetContentId()]
	if !ok {
		return &pbv1.ResolveLibraryPathResponse{}, nil
	}
	return &pbv1.ResolveLibraryPathResponse{Found: true, AbsPath: p}, nil
}

type m40StubOfflinePins struct {
	pin *library.OfflinePin
}

func (s *m40StubOfflinePins) FindPinnedTrack(context.Context, string, string, string, string) (*library.OfflinePin, bool, error) {
	if s.pin == nil {
		return nil, false, nil
	}
	return s.pin, true, nil
}

type m40CountingExternalProvider struct {
	calls atomic.Int32
}

func (p *m40CountingExternalProvider) ID() string    { return "m40-ext" }
func (p *m40CountingExternalProvider) Kind() string  { return ProviderKindHTTPAddon }
func (p *m40CountingExternalProvider) Name() string  { return "M40 Ext" }
func (p *m40CountingExternalProvider) Priority() int { return 1 }
func (p *m40CountingExternalProvider) Resolve(context.Context, metadata.TrackMeta, ResolveOptions) ([]StreamCandidate, error) {
	p.calls.Add(1)
	return []StreamCandidate{{CandidateID: "ext-1", Delivery: DeliveryArchive, StreamURL: "http://example.com/1.flac"}}, nil
}

func TestM40PlayFastPathSkipsRemoteSearchForOfflinePinAndDaemonLibraryCache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmpDir := t.TempDir()

	pinnedPath := filepath.Join(tmpDir, "pinned.flac")
	cachedPath := filepath.Join(tmpDir, "cached.opus")
	if err := os.WriteFile(pinnedPath, []byte("fLaC-fake-audio-bytes"), 0o644); err != nil {
		t.Fatalf("write pinned: %v", err)
	}
	if err := os.WriteFile(cachedPath, []byte("OggS-fake-audio-bytes"), 0o644); err != nil {
		t.Fatalf("write cached: %v", err)
	}

	d := &m40CountingDaemon{
		fakeDaemonClient: &fakeDaemonClient{
			connected: true,
			status:    daemon.DaemonStatus{Connected: true, UserID: "u-m40"},
		},
		pins: []*pbv1.LibraryPinInfo{{
			PinId:   "libpin-1",
			PinKind: "auto_cache",
			Item: &pbv1.LibraryItemInfo{
				ContentId: "sha256:cached",
				Title:     "Cached Track",
				Artist:    "Cached Artist",
				MimeType:  "audio/opus",
				SizeBytes: 21,
				State:     "present",
			},
		}},
		paths: map[string]string{
			"sha256:cached": cachedPath,
		},
	}

	ext := &m40CountingExternalProvider{}
	resolver := NewStreamResolver(d, QualityLossless)
	resolver.RegisterExternalResolver(ext)
	resolver.SetOfflinePinLookup(&m40StubOfflinePins{
		pin: &library.OfflinePin{
			PinID:      "off-1",
			LocalPath:  pinnedPath,
			PiecesRoot: "pr-off-1",
		},
	})

	// 1. Play (IncludeExternal == nil) with client offline pin -> zero daemon.Search, zero external calls.
	pinnedTrack := metadata.TrackMeta{RecordingMBID: "rec-off", Title: "Pinned Track", ArtistName: "Pinned Artist"}
	resPinned, err := resolver.Resolve(ctx, pinnedTrack, ResolveOptions{WarmFirst: true})
	if err != nil {
		t.Fatalf("Resolve pinned: %v", err)
	}
	if resPinned.Best == nil || resPinned.Best.Tier != TierLocal || d.searchCalls.Load() != 0 || ext.calls.Load() != 0 {
		t.Fatalf("expected instant TierLocal fast-path with 0 search/ext calls, got best=%+v search=%d ext=%d",
			resPinned.Best, d.searchCalls.Load(), ext.calls.Load())
	}

	// 2. Play with daemon library auto_cache (when offline_pins doesn't hold it) -> zero daemon.Search, zero external calls.
	resolver.SetOfflinePinLookup(nil)
	cachedTrack := metadata.TrackMeta{RecordingMBID: "rec-cache", Title: "Cached Track", ArtistName: "Cached Artist"}
	resCached, err := resolver.Resolve(ctx, cachedTrack, ResolveOptions{WarmFirst: true})
	if err != nil {
		t.Fatalf("Resolve cached: %v", err)
	}
	if resCached.Best == nil || resCached.Best.Tier != TierLocal || resCached.Best.ProviderKind != "daemon_library" ||
		d.searchCalls.Load() != 0 || ext.calls.Load() != 0 {
		t.Fatalf("expected daemon library fast-path with 0 search/ext calls, got best=%+v search=%d ext=%d",
			resCached.Best, d.searchCalls.Load(), ext.calls.Load())
	}

	// 3. Explicit Sources view lookup (IncludeExternal != nil) still queries daemon.Search for group peers.
	incExt := false
	if _, err := resolver.Resolve(ctx, cachedTrack, ResolveOptions{IncludeExternal: &incExt}); err != nil {
		t.Fatalf("Resolve Sources lookup: %v", err)
	}
	if d.searchCalls.Load() == 0 || ext.calls.Load() != 0 {
		t.Fatalf("expected Sources include_external=false to query daemon.Search, got search=%d ext=%d",
			d.searchCalls.Load(), ext.calls.Load())
	}
}
