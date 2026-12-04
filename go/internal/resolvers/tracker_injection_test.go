package resolvers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/protobuf/proto"
)

const injectionTestHash = "cafebabecafebabecafebabecafebabecafebabe"

var injectionTestTrack = metadata.TrackMeta{
	Title:       "Track Name",
	ArtistName:  "Test Artist",
	AlbumTitle:  "Album",
	TrackNumber: 1,
	DurationMS:  200000,
}

type fakeManagedProvider struct {
	mu    sync.Mutex
	urls  []string
	err   error
	calls int
	limit int
}

func (p *fakeManagedProvider) EnabledOpenTrackers(_ context.Context, limit int) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.limit = limit
	if p.err != nil {
		return nil, p.err
	}
	return append([]string(nil), p.urls...), nil
}

func (p *fakeManagedProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

type injectionTestBridge struct {
	mu sync.Mutex

	supported       bool
	debridSupported bool

	inspectReqs    []*pbv1.InspectExternalTorrentRequest
	openReqs       []*pbv1.OpenExternalPublicStreamRequest
	debridOpenReqs []*pbv1.OpenDebridPublicStreamRequest

	inspectResp    *pbv1.InspectExternalTorrentResponse
	openResp       *pbv1.OpenExternalPublicStreamResponse
	debridOpenResp *pbv1.OpenDebridPublicStreamResponse

	inspectErr    error
	openErr       error
	debridOpenErr error
}

func (b *injectionTestBridge) SupportsExternalStreams() bool { return b.supported }
func (b *injectionTestBridge) SupportsDebridStreams() bool   { return b.debridSupported }

func (b *injectionTestBridge) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.mu.Lock()
	b.inspectReqs = append(b.inspectReqs, proto.Clone(req).(*pbv1.InspectExternalTorrentRequest))
	resp, err := b.inspectResp, b.inspectErr
	b.mu.Unlock()
	return resp, err
}

func (b *injectionTestBridge) OpenExternalPublicStream(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	b.mu.Lock()
	b.openReqs = append(b.openReqs, proto.Clone(req).(*pbv1.OpenExternalPublicStreamRequest))
	resp, err := b.openResp, b.openErr
	b.mu.Unlock()
	return resp, err
}

func (b *injectionTestBridge) OpenDebridPublicStream(_ context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	b.mu.Lock()
	b.debridOpenReqs = append(b.debridOpenReqs, proto.Clone(req).(*pbv1.OpenDebridPublicStreamRequest))
	resp, err := b.debridOpenResp, b.debridOpenErr
	b.mu.Unlock()
	return resp, err
}

func (b *injectionTestBridge) lastInspectTrackers() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.inspectReqs) == 0 {
		return nil
	}
	return append([]string(nil), b.inspectReqs[len(b.inspectReqs)-1].GetTrackers()...)
}

func (b *injectionTestBridge) lastOpenTrackers() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.openReqs) == 0 {
		return nil
	}
	return append([]string(nil), b.openReqs[len(b.openReqs)-1].GetTrackers()...)
}

func newInjectionTestBridge() *injectionTestBridge {
	return &injectionTestBridge{
		supported: true,
		inspectResp: &pbv1.InspectExternalTorrentResponse{
			InfoHash:    injectionTestHash,
			TorrentName: "Test Artist - Album",
			Files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Album/01 - Track Name.flac", SizeBytes: 30000000},
			},
		},
		openResp: &pbv1.OpenExternalPublicStreamResponse{
			InfoHash:  injectionTestHash,
			FileIndex: 0,
			FilePath:  "Album/01 - Track Name.flac",
			MimeType:  "audio/flac",
			SizeBytes: 30000000,
			StreamUrl: "http://127.0.0.1:17420/stream/external/" + injectionTestHash + "/0",
		},
	}
}

func newInjectionResolver(bridge ExternalTorrentBridge, provider ManagedTrackerProvider, active bool) *StreamResolver {
	r := NewStreamResolver(&fakeDaemonClient{connected: true}, QualityLossless)
	r.SetExternalBridge(bridge)
	if provider != nil {
		r.SetTrackerProvider(provider)
	}
	r.SetTrackerInjectionEnabled(active)
	return r
}

func externalCandidateWithTrackers(trackers []string) StreamCandidate {
	return StreamCandidate{
		CandidateID:     "ext-injection",
		Tier:            TierExternal,
		ProviderName:    "Test Addon",
		InfoHash:        injectionTestHash,
		MagnetURI:       "magnet:?xt=urn:btih:" + injectionTestHash,
		Trackers:        append([]string(nil), trackers...),
		RelevanceTier:   4,
		RelevanceScore:  90,
		ReleaseTitle:    "Test Artist - Album (FLAC)",
		RequiresInspect: true,
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTrackerInjectionEmptyProviderLeavesRequestsByteIdentical(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	provider := &fakeManagedProvider{}
	resolver := newInjectionResolver(bridge, provider, true)

	source := []string{publicTrackerURL(1), publicTrackerURL(2)}
	cand := externalCandidateWithTrackers(source)
	opened, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("expected exactly one provider read, got %d", provider.callCount())
	}
	if got := bridge.lastInspectTrackers(); !equalStringSlices(got, source) {
		t.Fatalf("inspect request trackers = %v want %v", got, source)
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, source) {
		t.Fatalf("open request trackers = %v want %v", got, source)
	}
	if !equalStringSlices(opened.Candidate.Trackers, source) {
		t.Fatalf("returned candidate trackers = %v want %v", opened.Candidate.Trackers, source)
	}
	if opened.Candidate.InjectedTrackers != 0 {
		t.Fatalf("injected_trackers = %d want 0", opened.Candidate.InjectedTrackers)
	}
	if !equalStringSlices(cand.Trackers, source) {
		t.Fatalf("caller candidate was mutated: %v", cand.Trackers)
	}
}

func TestTrackerInjectionGatedByDefaultNeverReadsProvider(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	provider := &fakeManagedProvider{urls: []string{publicTrackerURL(90)}}
	resolver := newInjectionResolver(bridge, provider, false)

	if mode := resolver.TrackerInjectionMode(); mode != TrackerInjectionGated {
		t.Fatalf("default injection mode = %q want %q", mode, TrackerInjectionGated)
	}
	source := []string{publicTrackerURL(1)}
	if _, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	if provider.callCount() != 0 {
		t.Fatalf("gated resolver must not read the provider, got %d reads", provider.callCount())
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, source) {
		t.Fatalf("open request trackers = %v want %v", got, source)
	}

	resolver.SetTrackerInjectionEnabled(true)
	if mode := resolver.TrackerInjectionMode(); mode != TrackerInjectionActive {
		t.Fatalf("enabled injection mode = %q want %q", mode, TrackerInjectionActive)
	}
}

func TestTrackerInjectionKnownFileIndexSkipsInspect(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	managed := "http://managed.example.org/announce"
	provider := &fakeManagedProvider{urls: []string{managed}}
	resolver := newInjectionResolver(bridge, provider, true)

	source := []string{publicTrackerURL(1)}
	cand := externalCandidateWithTrackers(source)
	idx := int32(0)
	cand.FileIndex = &idx
	cand.RequiresInspect = false

	opened, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	if len(bridge.inspectReqs) != 0 {
		t.Fatalf("known file_index must skip inspect, got %d inspects", len(bridge.inspectReqs))
	}
	want := []string{publicTrackerURL(1), managed}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, want) {
		t.Fatalf("open request trackers = %v want %v", got, want)
	}
	if !equalStringSlices(opened.Candidate.Trackers, source) {
		t.Fatalf("returned candidate must stay source-only: %v", opened.Candidate.Trackers)
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}

	payload, err := json.Marshal(opened.Candidate)
	if err != nil {
		t.Fatalf("marshal candidate: %v", err)
	}
	if !strings.Contains(string(payload), `"injected_trackers":1`) {
		t.Fatalf("candidate JSON missing injected count: %s", payload)
	}
	if strings.Contains(string(payload), managed) {
		t.Fatalf("managed URL leaked into the returned candidate JSON")
	}
}

func TestTrackerInjectionStrictCapAndNoURLInLogs(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	source := makePublicTrackers(31, 600)
	managed := []string{"http://m1.example.org/announce", "http://m2.example.org/announce", "http://m3.example.org/announce"}
	provider := &fakeManagedProvider{urls: managed}
	resolver := newInjectionResolver(bridge, provider, true)

	var logs bytes.Buffer
	resolver.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))

	opened, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	got := bridge.lastOpenTrackers()
	if len(got) != trackerMaxRequestTrackers {
		t.Fatalf("strict cap: request has %d trackers want %d", len(got), trackerMaxRequestTrackers)
	}
	if got[len(got)-1] != managed[0] {
		t.Fatalf("expected only first managed URL inside the cap, got tail %v", got[len(got)-2:])
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
	if len(opened.Candidate.Trackers) != 31 {
		t.Fatalf("returned candidate must keep 31 source trackers, got %d", len(opened.Candidate.Trackers))
	}
	if strings.Contains(logs.String(), "m1.example.org") || strings.Contains(logs.String(), "m2.example.org") {
		t.Fatalf("managed tracker URL leaked into logs: %s", logs.String())
	}
}

func TestTrackerInjectionFiltersPrivateAndLocalManaged(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	observer := &recordingTrackerObserver{}
	provider := &fakeManagedProvider{urls: []string{
		"http://user:pass@tracker.example.org/announce",
		"http://tracker.example.org/announce?passkey=secret-value",
		"http://127.0.0.1:8080/announce",
		"http://192.168.1.20/announce",
		"http://managed.example.org/announce",
	}}
	resolver := newInjectionResolver(bridge, provider, true)
	resolver.SetTrackerObserver(observer)

	source := []string{publicTrackerURL(1)}
	opened, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	want := []string{publicTrackerURL(1), "http://managed.example.org/announce"}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, want) {
		t.Fatalf("open request trackers = %v want %v", got, want)
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
	for _, sighting := range observer.flatten() {
		if strings.Contains(sighting.URL, "managed.example.org") {
			t.Fatalf("managed tracker must never be observed: %+v", sighting)
		}
	}
}

func TestTrackerInjectionLazyMetainfoOrdering(t *testing.T) {
	t.Parallel()

	const (
		announceURL = "http://tracker1.example.org/announce"
		listURL     = "http://tracker2.example.org/announce"
		managedURL  = "http://managed.example.org/announce"
	)
	info := bencodeDict(
		bencodeKV{"files", bencodeList(
			bencodeDict(
				bencodeKV{"length", bencodeInt(30000000)},
				bencodeKV{"path", bencodeList(bencodeStr("Album/01 - Track Name.flac"))},
			),
		)},
		bencodeKV{"name", bencodeStr("Test Artist - Album")},
		bencodeKV{"piece length", bencodeInt(262144)},
		bencodeKV{"pieces", bencodeBytes(bytes.Repeat([]byte{0xab}, 20))},
	)
	torrent := bencodeDict(
		bencodeKV{"announce", bencodeStr(announceURL)},
		bencodeKV{"announce-list", bencodeList(
			bencodeList(bencodeStr(announceURL)),
			bencodeList(bencodeStr(listURL)),
		)},
		bencodeKV{"info", info},
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dl/torrent" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(torrent)
	}))
	defer server.Close()

	bridge := newInjectionTestBridge()
	bridge.inspectResp.InfoHash = "" // keep the lazily resolved hash
	provider := &fakeManagedProvider{urls: []string{managedURL}}
	resolver := newInjectionResolver(bridge, provider, true)
	observer := &recordingTrackerObserver{}
	resolver.SetTrackerObserver(observer)
	resolver.SetDownloadHTTPClient(server.Client(), "PeerPolisMusic/test")

	cand := StreamCandidate{
		CandidateID:   "lazy-candidate",
		Tier:          TierExternal,
		ProviderName:  "Torznab",
		ProviderKind:  ProviderKindTorznab,
		DownloadURL:   server.URL + "/dl/torrent",
		ReleaseTitle:  "Test Artist - Album (FLAC)",
		RelevanceTier: 4,
	}
	opened, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}

	if got := bridge.lastInspectTrackers(); !equalStringSlices(got, []string{announceURL, listURL, managedURL}) {
		t.Fatalf("inspect request order = %v want source-first then managed", got)
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, []string{announceURL, listURL, managedURL}) {
		t.Fatalf("open request order = %v want source-first then managed", got)
	}
	if !equalStringSlices(opened.Candidate.Trackers, []string{announceURL, listURL}) {
		t.Fatalf("returned candidate must be source-only, got %v", opened.Candidate.Trackers)
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
	origins := map[string]string{}
	for _, sighting := range observer.flatten() {
		origins[sighting.URL] = sighting.Origin
	}
	if origins[announceURL] != trackerOriginMetainfo || origins[listURL] != trackerOriginMetainfo {
		t.Fatalf("resolved .torrent announce entries must keep metainfo origin: %v", origins)
	}
	if _, found := origins[managedURL]; found {
		t.Fatal("managed URL must never be observed")
	}
}

func TestTrackerGroupCandidatesBypassInjection(t *testing.T) {
	t.Parallel()

	for _, tier := range []int{TierPrivateGroup, TierPublicGroup, TierLocal} {
		tier := tier
		t.Run(fmt.Sprintf("tier-%d", tier), func(t *testing.T) {
			bridge := newInjectionTestBridge()
			provider := &fakeManagedProvider{urls: []string{publicTrackerURL(90)}}
			resolver := newInjectionResolver(bridge, provider, true)

			cand := StreamCandidate{
				Tier:      tier,
				StreamURL: "http://127.0.0.1:17420/stream/group/pieces-root",
				Trackers:  []string{publicTrackerURL(1)},
			}
			opened, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
			if err != nil {
				t.Fatalf("OpenCandidate: %v", err)
			}
			if provider.callCount() != 0 {
				t.Fatalf("group/pool candidate must not read the managed provider")
			}
			if len(bridge.inspectReqs) != 0 || len(bridge.openReqs) != 0 {
				t.Fatalf("group/pool candidate must not touch the external bridge")
			}
			if opened.Candidate.InjectedTrackers != 0 {
				t.Fatalf("group/pool candidate injected_trackers = %d", opened.Candidate.InjectedTrackers)
			}
		})
	}
}

func TestTrackerInjectionBackgroundFlagSkipsProvider(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	managed := "http://managed.example.org/announce"
	provider := &fakeManagedProvider{urls: []string{managed}}
	resolver := newInjectionResolver(bridge, provider, true)
	source := []string{publicTrackerURL(1)}

	bgCtx := WithManagedTrackersDisabled(context.Background())
	opened, err := resolver.OpenCandidate(bgCtx, externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("background OpenCandidate: %v", err)
	}
	if provider.callCount() != 0 {
		t.Fatalf("background flow must not read the provider, got %d reads", provider.callCount())
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, source) {
		t.Fatalf("background open request trackers = %v want source %v", got, source)
	}
	if opened.Candidate.InjectedTrackers != 0 {
		t.Fatalf("background injected_trackers = %d want 0", opened.Candidate.InjectedTrackers)
	}

	// A user-initiated open still injects, proving the flag is what disabled it.
	opened, err = resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("foreground OpenCandidate: %v", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("foreground flow expected one provider read, got %d", provider.callCount())
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("foreground injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
}

func TestTrackerObservationDoubleCountAcrossFlow(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	bridge.inspectResp.Trackers = []string{publicTrackerURL(1), publicTrackerURL(2)}
	observer := &recordingTrackerObserver{}
	resolver := newInjectionResolver(bridge, nil, false)
	resolver.SetTrackerObserver(observer)

	source := []string{publicTrackerURL(1)}
	if _, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	batches := observer.snapshot()
	if len(batches) != 1 {
		t.Fatalf("expected one observation batch per flow, got %d", len(batches))
	}
	counts := map[string]int{}
	for _, sighting := range batches[0] {
		counts[sighting.URL]++
	}
	if counts[publicTrackerURL(1)] != 1 {
		t.Fatalf("tracker seen in magnet and inspect counted %d times, want 1", counts[publicTrackerURL(1)])
	}
	if counts[publicTrackerURL(2)] != 1 {
		t.Fatalf("inspect-only tracker count = %d want 1", counts[publicTrackerURL(2)])
	}
	if resolver.TrackerInspectLearning() != inspectLearningSupported {
		t.Fatalf("echoed inspect tracker should mark support, got %q", resolver.TrackerInspectLearning())
	}
}

func TestResolveObservesTierExternalCandidateTrackers(t *testing.T) {
	t.Parallel()

	observer := &recordingTrackerObserver{}
	resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, QualityLossless)
	resolver.SetTrackerObserver(observer)
	provider := &fakeManagedProvider{urls: []string{publicTrackerURL(90)}}
	resolver.SetTrackerProvider(provider)
	resolver.SetTrackerInjectionEnabled(true)
	ext := &stubExternalResolver{
		id:       "addon-observe",
		kind:     ProviderKindHTTPAddon,
		name:     "Observe Addon",
		priority: 1,
		cands: []StreamCandidate{{
			InfoHash:      injectionTestHash,
			MagnetURI:     "magnet:?xt=urn:btih:" + injectionTestHash,
			Trackers:      []string{publicTrackerURL(1)},
			ReleaseTitle:  "Test Artist - Album",
			Codec:         "FLAC",
			RelevanceTier: 4,
		}},
	}
	resolver.RegisterExternalResolver(ext)
	include := true
	if _, err := resolver.Resolve(context.Background(), injectionTestTrack, ResolveOptions{IncludeExternal: &include}); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if provider.callCount() != 0 {
		t.Fatal("Resolve must not read the managed provider")
	}
	found := false
	for _, sighting := range observer.flatten() {
		if sighting.URL == publicTrackerURL(1) && sighting.Origin == trackerOriginMagnet {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected TierExternal candidate tracker observation with magnet origin, got %+v", observer.flatten())
	}
}

func TestPrefetchBackgroundFlowDoesNotInject(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	managed := "http://managed.example.org/announce"
	provider := &fakeManagedProvider{urls: []string{managed}}
	resolver := newInjectionResolver(bridge, provider, true)
	source := publicTrackerURL(1)
	ext := &stubExternalResolver{
		id:       "addon-prefetch",
		kind:     ProviderKindHTTPAddon,
		name:     "Prefetch Addon",
		priority: 1,
		cands: []StreamCandidate{{
			InfoHash:      injectionTestHash,
			MagnetURI:     "magnet:?xt=urn:btih:" + injectionTestHash,
			Trackers:      []string{source},
			ReleaseTitle:  "Test Artist - Album",
			Codec:         "FLAC",
			RelevanceTier: 4,
		}},
	}
	resolver.RegisterExternalResolver(ext)

	mgr := NewPrefetchManager(resolver, nil)
	entry := &prefetchEntry{
		token:          77,
		trackKey:       prefetchTrackKey(injectionTestTrack),
		request:        PrefetchRequest{NextTrack: injectionTestTrack, QueueKind: "context"},
		externalPolicy: PrefetchExternalForce,
		allowOpen:      true,
		state:          "opening",
		openedAt:       time.Now(),
	}
	mgr.warm(context.Background(), entry)

	if provider.callCount() != 0 {
		t.Fatalf("prefetch must not read the managed provider, got %d reads", provider.callCount())
	}
	if len(bridge.openReqs) != 1 {
		t.Fatalf("prefetch open calls = %d want 1", len(bridge.openReqs))
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, []string{source}) {
		t.Fatalf("prefetch open request trackers = %v want source-only", got)
	}
	entry.mu.Lock()
	ready := entry.ready
	entry.mu.Unlock()
	if !ready {
		t.Fatal("prefetch entry should be warm after opening")
	}

	// The same candidate opened by the user injects as expected.
	opened, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers([]string{source}), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("foreground OpenCandidate: %v", err)
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("foreground injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
}

type fakeDebridLinkProvider struct{}

func (fakeDebridLinkProvider) ID() string                 { return "fake-link" }
func (fakeDebridLinkProvider) Kind() string               { return "generic" }
func (fakeDebridLinkProvider) Name() string               { return "Fake Link" }
func (fakeDebridLinkProvider) Priority() int              { return 1 }
func (fakeDebridLinkProvider) SupportsInstantCheck() bool { return false }
func (fakeDebridLinkProvider) SupportsPerFileLink() bool  { return true }

func (fakeDebridLinkProvider) CheckAvailability(context.Context, []string) (map[string]DebridAvailability, error) {
	return nil, nil
}

func (fakeDebridLinkProvider) ResolveLink(_ context.Context, req DebridLinkRequest) (DebridLink, error) {
	return DebridLink{URL: "https://cdn.example/d/file.flac", SizeBytes: req.SizeBytes, MimeType: "audio/flac"}, nil
}

func (fakeDebridLinkProvider) TestAccount(context.Context) (DebridAccount, error) {
	return DebridAccount{Label: "ok"}, nil
}

func TestDebridHandoffObservesInspectAndRestoresSourceOnly(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	bridge.debridSupported = true
	bridge.debridOpenResp = &pbv1.OpenDebridPublicStreamResponse{
		InfoHash:  injectionTestHash,
		FileIndex: 0,
		FilePath:  "Album/01 - Track Name.flac",
		MimeType:  "audio/flac",
		SizeBytes: 30000000,
		StreamUrl: "http://127.0.0.1:17420/stream/debrid/" + injectionTestHash + "/0",
	}
	bridge.inspectResp.Trackers = []string{publicTrackerURL(5)}

	managed := "http://managed.example.org/announce"
	provider := &fakeManagedProvider{urls: []string{managed}}
	resolver := newInjectionResolver(bridge, provider, true)
	observer := &recordingTrackerObserver{}
	resolver.SetTrackerObserver(observer)
	reg := &DebridProviderRegistry{providers: []DebridProvider{fakeDebridLinkProvider{}}}
	resolver.SetDebridRegistry(reg)

	sourceTracker := publicTrackerURL(1)
	cand := StreamCandidate{
		CandidateID:      "debrid-candidate",
		Tier:             TierExternal,
		Delivery:         DeliveryDebrid,
		ProviderName:     "Test Addon",
		InfoHash:         injectionTestHash,
		MagnetURI:        "magnet:?xt=urn:btih:" + injectionTestHash,
		Trackers:         []string{sourceTracker},
		DebridProviderID: "fake-link",
	}
	opened, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("Debrid OpenCandidate: %v", err)
	}
	wantRequest := []string{sourceTracker, managed}
	if len(bridge.inspectReqs) != 1 || !equalStringSlices(bridge.inspectReqs[0].GetTrackers(), wantRequest) {
		t.Fatalf("debrid inspect trackers = %v want %v", bridge.lastInspectTrackers(), wantRequest)
	}
	if len(bridge.debridOpenReqs) != 1 || !equalStringSlices(bridge.debridOpenReqs[0].GetTrackers(), wantRequest) {
		t.Fatalf("debrid open trackers must carry request-local merge")
	}
	if !equalStringSlices(opened.Candidate.Trackers, []string{sourceTracker}) {
		t.Fatalf("debrid returned candidate must be source-only, got %v", opened.Candidate.Trackers)
	}
	if opened.Candidate.InjectedTrackers != 1 {
		t.Fatalf("debrid injected_trackers = %d want 1", opened.Candidate.InjectedTrackers)
	}
	origins := map[string]string{}
	for _, sighting := range observer.flatten() {
		origins[sighting.URL] = sighting.Origin
	}
	if origins[publicTrackerURL(5)] != trackerOriginInspect {
		t.Fatalf("debrid inspect response trackers not observed with inspect origin: %v", origins)
	}
	if _, found := origins[managed]; found {
		t.Fatal("managed tracker must never be observed")
	}
}

func TestTrackerEmptyProviderRequestEqualsNoProvider(t *testing.T) {
	t.Parallel()

	source := []string{publicTrackerURL(1), publicTrackerURL(2)}
	cand := externalCandidateWithTrackers(source)

	baselineBridge := newInjectionTestBridge()
	baseline := newInjectionResolver(baselineBridge, nil, false)
	if _, err := baseline.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("baseline OpenCandidate: %v", err)
	}

	emptyBridge := newInjectionTestBridge()
	empty := newInjectionResolver(emptyBridge, &fakeManagedProvider{}, true)
	if _, err := empty.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("empty provider OpenCandidate: %v", err)
	}

	if len(baselineBridge.inspectReqs) != 1 || len(emptyBridge.inspectReqs) != 1 {
		t.Fatalf("inspect calls baseline=%d empty=%d", len(baselineBridge.inspectReqs), len(emptyBridge.inspectReqs))
	}
	if !proto.Equal(baselineBridge.inspectReqs[0], emptyBridge.inspectReqs[0]) {
		t.Fatalf("empty provider changed the inspect request: baseline=%v empty=%v",
			baselineBridge.inspectReqs[0], emptyBridge.inspectReqs[0])
	}
	if !proto.Equal(baselineBridge.openReqs[0], emptyBridge.openReqs[0]) {
		t.Fatalf("empty provider changed the open request: baseline=%v empty=%v",
			baselineBridge.openReqs[0], emptyBridge.openReqs[0])
	}
}

func TestTrackerProviderErrorKeepsPlaybackAndLogsCountsOnly(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	provider := &fakeManagedProvider{err: errors.New("tracker store read failed")}
	resolver := newInjectionResolver(bridge, provider, true)
	var logs bytes.Buffer
	resolver.SetLogger(slog.New(slog.NewTextHandler(&logs, nil)))

	source := []string{publicTrackerURL(1)}
	opened, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless)
	if err != nil {
		t.Fatalf("provider failure must not fail playback: %v", err)
	}
	if opened.Candidate.InjectedTrackers != 0 {
		t.Fatalf("injected_trackers = %d want 0", opened.Candidate.InjectedTrackers)
	}
	if got := bridge.lastOpenTrackers(); !equalStringSlices(got, source) {
		t.Fatalf("open request trackers = %v want %v", got, source)
	}
	if !strings.Contains(logs.String(), "managed tracker lookup failed") {
		t.Fatalf("expected count-only provider warning, logs: %s", logs.String())
	}
	if strings.Contains(logs.String(), publicTrackerURL(1)) {
		t.Fatalf("tracker URL leaked into logs: %s", logs.String())
	}
}

func TestTrackerObserverErrorDoesNotFailPlayback(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	observer := &recordingTrackerObserver{err: errors.New("tracker store write failed")}
	resolver := newInjectionResolver(bridge, nil, false)
	resolver.SetTrackerObserver(observer)

	source := []string{publicTrackerURL(1)}
	if _, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers(source), injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("observer failure must not fail playback: %v", err)
	}
	if len(observer.snapshot()) != 1 {
		t.Fatalf("observer flush calls = %d want 1", len(observer.snapshot()))
	}
}

func TestExternalProvidersDoesNotObserve(t *testing.T) {
	t.Parallel()

	observer := &recordingTrackerObserver{}
	resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, QualityLossless)
	resolver.SetTrackerObserver(observer)
	resolver.RegisterExternalResolver(&stubExternalResolver{
		id:       "addons-test",
		kind:     ProviderKindHTTPAddon,
		name:     "Addons Test",
		priority: 1,
		cands: []StreamCandidate{{
			InfoHash:      injectionTestHash,
			MagnetURI:     "magnet:?xt=urn:btih:" + injectionTestHash,
			Trackers:      []string{publicTrackerURL(1)},
			ReleaseTitle:  "Test Artist - Album",
			RelevanceTier: 4,
		}},
	})
	if _, err := resolver.TestExternalProviders(context.Background(), injectionTestTrack, ""); err != nil {
		t.Fatalf("TestExternalProviders: %v", err)
	}
	if got := observer.flatten(); len(got) != 0 {
		t.Fatalf("addons.test must not observe trackers, got %+v", got)
	}
}

func TestTrackerInjectionOfflineModeNeverReadsProvider(t *testing.T) {
	t.Parallel()

	bridge := newInjectionTestBridge()
	provider := &fakeManagedProvider{urls: []string{publicTrackerURL(90)}}
	resolver := newInjectionResolver(bridge, provider, true)
	netCfg := config.DefaultSettings().Network
	netCfg.OfflineModeForced = true
	resolver.SetNetworkPolicy(config.NetworkState{ConnectionType: config.ConnWiFi, IsCharging: true}, netCfg)

	_, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers([]string{publicTrackerURL(1)}), injectionTestTrack, QualityLossless)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "offline") {
		t.Fatalf("expected offline error, got %v", err)
	}
	if provider.callCount() != 0 {
		t.Fatalf("offline mode must not read the provider, got %d reads", provider.callCount())
	}
	if len(bridge.inspectReqs) != 0 || len(bridge.openReqs) != 0 {
		t.Fatal("offline mode must not touch the external bridge")
	}
}

// TestTrackerGroupCollisionRequiresCoreGuard pins the client contract that makes
// the daemon-side G6 guard mandatory. The resolver cannot prove group provenance;
// F1 established that the current daemon merges request trackers into an existing
// group-owned public/hybrid torrent when the infohash collides. This test:
//  1. asserts injection (when the app enables it) really puts the managed URL on
//     the external inspect/open request (the collision vector), and
//  2. simulates the pre-guard and guard-capable daemon merges to prove the group
//     tracker list is only protected by the core guard.
//
// It must not be skipped: the companion regression test lives in the core repo
// (`peerpolis/internal/data`). If the client ever stops sending managed trackers
// altogether, this test fails visibly and the contract must be re-decided.
type collisionSentinel struct {
	mu      sync.Mutex
	batches [][]string
}

func (s *collisionSentinel) record(trackers []string) {
	s.mu.Lock()
	s.batches = append(s.batches, append([]string(nil), trackers...))
	s.mu.Unlock()
}

func (s *collisionSentinel) snapshot() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]string, len(s.batches))
	for i, b := range s.batches {
		out[i] = append([]string(nil), b...)
	}
	return out
}

func TestTrackerGroupCollisionRequiresCoreGuard(t *testing.T) {
	t.Parallel()

	const groupTracker = "http://group-tracker.example.org/announce"
	managed := "http://managed.example.org/announce"
	const groupHash = "dddddddddddddddddddddddddddddddddddddddd"

	type groupSwarm struct {
		mu           sync.Mutex
		guardCapable bool
		liveTrackers []string
	}
	newSwarm := func(guardCapable bool) *groupSwarm {
		return &groupSwarm{guardCapable: guardCapable, liveTrackers: []string{groupTracker}}
	}
	contains := func(list []string, want string) bool {
		for _, item := range list {
			if item == want {
				return true
			}
		}
		return false
	}

	cand := StreamCandidate{
		CandidateID:   "collision-candidate",
		Tier:          TierExternal,
		ProviderName:  "Test Addon",
		InfoHash:      groupHash,
		MagnetURI:     "magnet:?xt=urn:btih:" + groupHash,
		Trackers:      []string{publicTrackerURL(1)},
		RelevanceTier: 4,
	}

	run := func(swarm *groupSwarm, inject bool) (*fakeManagedProvider, *collisionSentinel, error) {
		provider := &fakeManagedProvider{urls: []string{managed}}
		sentinel := &collisionSentinel{}
		bridge := &scriptedExternalBridge{
			inspectFn: func(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
				swarm.mu.Lock()
				sentinel.record(req.GetTrackers())
				if !swarm.guardCapable {
					// Pre-guard daemon behavior: external_public merges request
					// trackers into the existing group torrent spec.
					for _, tr := range req.GetTrackers() {
						if !contains(swarm.liveTrackers, tr) {
							swarm.liveTrackers = append(swarm.liveTrackers, tr)
						}
					}
				}
				swarm.mu.Unlock()
				return &pbv1.InspectExternalTorrentResponse{
					InfoHash:    groupHash,
					TorrentName: "Test Artist - Album",
					Files: []*pbv1.ExternalTorrentFile{
						{FileIndex: 0, Path: "Album/01 - Track Name.flac", SizeBytes: 30000000},
					},
				}, nil
			},
			openFn: func(_ context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
				return &pbv1.OpenExternalPublicStreamResponse{
					InfoHash:  req.GetInfoHash(),
					FileIndex: req.GetFileIndex(),
					FilePath:  "Album/01 - Track Name.flac",
					MimeType:  "audio/flac",
					StreamUrl: "http://127.0.0.1:17420/stream/external/" + groupHash + "/0",
				}, nil
			},
		}
		resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, QualityLossless)
		resolver.SetExternalBridge(bridge)
		resolver.SetTrackerProvider(provider)
		resolver.SetTrackerInjectionEnabled(inject)
		_, err := resolver.OpenCandidate(context.Background(), cand, injectionTestTrack, QualityLossless)
		return provider, sentinel, err
	}

	// 0. Gated default: no provider read, no managed URL on the wire, group safe.
	gatedSwarm := newSwarm(false)
	gatedProvider, gatedSentinel, err := run(gatedSwarm, false)
	if err != nil {
		t.Fatalf("gated OpenCandidate: %v", err)
	}
	if gatedProvider.callCount() != 0 {
		t.Fatalf("gated resolver read the provider %d times", gatedProvider.callCount())
	}
	for _, batch := range gatedSentinel.snapshot() {
		if contains(batch, managed) {
			t.Fatalf("gated resolver put a managed URL on the wire: %v", batch)
		}
	}

	// 1. Client contract: injection active sends the managed URL (collision vector).
	unguarded := newSwarm(false)
	_, unguardedSentinel, err := run(unguarded, true)
	if err != nil {
		t.Fatalf("unguarded OpenCandidate: %v", err)
	}
	unguardedSent := unguardedSentinel.snapshot()
	if len(unguardedSent) == 0 || !contains(unguardedSent[0], managed) {
		t.Fatalf("injection active must send the managed URL on inspect requests, got %v", unguardedSent)
	}

	// 2. Pre-guard daemon simulation: the request trackers reach the group torrent.
	unguarded.mu.Lock()
	groupLive := append([]string(nil), unguarded.liveTrackers...)
	unguarded.mu.Unlock()
	if !contains(groupLive, managed) {
		t.Fatalf("pre-guard simulation should show the collision; live=%v", groupLive)
	}
	if !contains(groupLive, groupTracker) {
		t.Fatalf("group tracker should still be present pre-guard; live=%v", groupLive)
	}
	t.Logf("core guard is mandatory: without it, managed request trackers merge into the group torrent")

	// 3. Guard-capable daemon simulation: the request trackers are never merged.
	guarded := newSwarm(true)
	_, guardedSentinel, err := run(guarded, true)
	if err != nil {
		t.Fatalf("guarded OpenCandidate: %v", err)
	}
	guardedSent := guardedSentinel.snapshot()
	if len(guardedSent) == 0 || !contains(guardedSent[0], managed) {
		t.Fatalf("guarded daemon should still receive request trackers for attribution, got %v", guardedSent)
	}
	guarded.mu.Lock()
	guardedLive := append([]string(nil), guarded.liveTrackers...)
	guarded.mu.Unlock()
	if contains(guardedLive, managed) {
		t.Fatalf("guard-capable daemon merged request trackers into the group torrent: %v", guardedLive)
	}
	if !contains(guardedLive, groupTracker) {
		t.Fatalf("guard must preserve the group tracker: %v", guardedLive)
	}
}

func TestTrackerInjectionInspectEchoDoesNotObserveManagedURLs(t *testing.T) {
	t.Parallel()

	managed := "http://managed-echo.example.org/announce"
	source := publicTrackerURL(9)
	bridge := newInjectionTestBridge()
	bridge.inspectResp.Trackers = []string{source, managed}
	provider := &fakeManagedProvider{urls: []string{managed}}
	observer := &recordingTrackerObserver{}
	resolver := newInjectionResolver(bridge, provider, true)
	resolver.SetTrackerObserver(observer)

	if _, err := resolver.OpenCandidate(context.Background(), externalCandidateWithTrackers([]string{source}), injectionTestTrack, QualityLossless); err != nil {
		t.Fatalf("OpenCandidate: %v", err)
	}
	for _, sighting := range observer.flatten() {
		if sighting.URL == managed {
			t.Fatalf("managed tracker echoed by inspect was observed: %+v", sighting)
		}
	}
}

func TestTrackerInspectCompatIgnoresPrivateRequestTrackers(t *testing.T) {
	t.Parallel()

	resolver := NewStreamResolver(&fakeDaemonClient{connected: true}, QualityLossless)
	resolver.noteTrackerInspectResult(
		[]string{"http://user:pass@tracker.example.org/announce"},
		nil,
	)
	if got := resolver.TrackerInspectLearning(); got != inspectLearningUnknown {
		t.Fatalf("private request trackers must not infer inspect support, got %q", got)
	}
}
