package resolvers

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m19FakeCloudProvider struct {
	id            string
	submitCalls   int
	resolveCalls  int
	cloudLinkCall int
	status        DebridCloudPhase
	progress      int
	files         []DebridFileEntry
	linkURL       string
	submitErr     error
	lastSubmitted []DebridFileEntry
}

func (p *m19FakeCloudProvider) ID() string                 { return p.id }
func (p *m19FakeCloudProvider) Kind() string               { return "generic" }
func (p *m19FakeCloudProvider) Name() string               { return "Fake" }
func (p *m19FakeCloudProvider) Priority() int              { return 10 }
func (p *m19FakeCloudProvider) SupportsInstantCheck() bool { return true }
func (p *m19FakeCloudProvider) SupportsPerFileLink() bool  { return true }
func (p *m19FakeCloudProvider) SupportsCloudCache() bool   { return true }

func (p *m19FakeCloudProvider) CheckAvailability(ctx context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := make(map[string]DebridAvailability, len(hashes))
	for _, h := range hashes {
		out[h] = DebridAvailability{Cached: false}
	}
	return out, nil
}

func (p *m19FakeCloudProvider) ResolveLink(ctx context.Context, req DebridLinkRequest) (DebridLink, error) {
	p.resolveCalls++
	return DebridLink{URL: "https://cdn.example/legacy.flac", SizeBytes: req.SizeBytes}, nil
}

func (p *m19FakeCloudProvider) TestAccount(ctx context.Context) (DebridAccount, error) {
	return DebridAccount{Label: "fake"}, nil
}

func (p *m19FakeCloudProvider) SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	p.submitCalls++
	p.lastSubmitted = append([]DebridFileEntry(nil), req.AudioFiles...)
	if p.submitErr != nil {
		return CloudTorrentStatus{}, p.submitErr
	}
	return CloudTorrentStatus{ProviderID: p.id, TorrentID: "remote-1", InfoHash: req.InfoHashV1, Phase: CloudPhaseQueued, Files: req.AudioFiles}, nil
}

func (p *m19FakeCloudProvider) GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	return CloudTorrentStatus{ProviderID: p.id, TorrentID: ref.TorrentID, InfoHash: ref.InfoHash, Phase: p.status, ProgressPercent: p.progress, Files: p.files}, nil
}

func (p *m19FakeCloudProvider) ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error) {
	return []CloudTorrentStatus{{
		ProviderID: p.id, TorrentID: "remote-1", InfoHash: strings.Repeat("a", 40),
		Phase: p.status, ProgressPercent: p.progress, Files: p.files,
	}}, nil
}

func (p *m19FakeCloudProvider) DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error {
	return nil
}

func (p *m19FakeCloudProvider) ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	p.cloudLinkCall++
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, f := range req.Files {
		out = append(out, CloudFileLink{
			FileIndex: f.Index, Path: f.Path, SizeBytes: f.SizeBytes,
			URL: p.linkURL, MimeType: "audio/flac",
		})
	}
	return out, nil
}

type m19FakeBridge struct {
	inspectCalls int
	debridOpens  int
	files        []*pbv1.ExternalTorrentFile
	streamURL    string
}

func (b *m19FakeBridge) SupportsExternalStreams() bool { return true }
func (b *m19FakeBridge) InspectExternalTorrent(ctx context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.inspectCalls++
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash: req.GetInfoHash(), TorrentName: "Album", Files: b.files,
	}, nil
}
func (b *m19FakeBridge) OpenExternalPublicStream(ctx context.Context, req *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, errors.New("not used")
}
func (b *m19FakeBridge) SupportsDebridStreams() bool { return true }
func (b *m19FakeBridge) OpenDebridPublicStream(ctx context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	b.debridOpens++
	return &pbv1.OpenDebridPublicStreamResponse{
		TransferId: "debrid:" + req.GetInfoHash() + ":2", InfoHash: req.GetInfoHash(),
		FileIndex: req.GetFileIndex(), FilePath: req.GetFilePath(), SizeBytes: req.GetSizeBytes(),
		StreamUrl: b.streamURL, MimeType: "audio/flac",
	}, nil
}

func m19OpenStore(t *testing.T) *library.DebridCloudJobStore {
	t.Helper()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "m19-resolvers.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Unix(1_730_000_000, 0).UTC()
	return library.NewDebridCloudJobStore(db).WithClock(func() time.Time { return now })
}

func m19Registry(t *testing.T, providers ...DebridProvider) *DebridProviderRegistry {
	t.Helper()
	return &DebridProviderRegistry{providers: providers}
}

type m19FakeSink struct{ calls int }

func (s *m19FakeSink) HandoffReady(ctx context.Context, req CloudHandoffRequest) (CloudHandoffResult, error) {
	s.calls++
	return CloudHandoffResult{TransferIDs: []string{"debrid:" + req.Job.InfoHash + ":2"}, PinnedTracks: len(req.Matched), AlbumScopeID: "album:x"}, nil
}

func m19Manager(t *testing.T, store *library.DebridCloudJobStore, providers []DebridProvider, inspect func(context.Context, CloudInspectRequest) (CloudInspectResult, error)) *DebridCloudManager {
	t.Helper()
	mgr := NewDebridCloudManager(DebridCloudDeps{
		Store:     store,
		Providers: func() []DebridProvider { return providers },
		Settings: func() DebridCloudRuntime {
			return DebridCloudRuntime{Enabled: true, Mode: "manual", MaxConcurrentJobs: 2, PerProviderCap: 1}
		},
		Metrics: NewDebridMetrics(),
		Logger:  nil,
		Inspect: inspect,
		Now:     func() time.Time { return time.Unix(1_730_000_000, 0).UTC() },
		Rand:    func() float64 { return 0.5 },
		Handoff: &m19FakeSink{},
	})
	mgr.SetRegistry(m19Registry(t, providers...))
	return mgr
}

func m19CreateJob(t *testing.T, store *library.DebridCloudJobStore, providerID string, auto bool) library.DebridCloudJob {
	t.Helper()
	job, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("a", 40),
		Status: library.DebridCloudQueued, AutoDownloadAfterCache: auto,
		SelectedFiles: []library.DebridCloudFile{{Index: 2, Path: "Album/02.flac", SizeBytes: 1000}},
		Tracklist:     []library.DebridCloudTrack{{Title: "Track", ArtistName: "Artist", TrackNumber: 2}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return job
}

func TestM19ManagerOfflineKeepsQueued(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseDownloading}
	job := m19CreateJob(t, store, "p1", false)
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)
	mgr.Tick(context.Background())
	got, err := store.Get(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != library.DebridCloudQueued || got.WaitReason != "daemon_offline" {
		t.Fatalf("expected queued/daemon_offline, got %s/%s", got.Status, got.WaitReason)
	}
	if provider.submitCalls != 0 {
		t.Fatalf("offline manager must not call the provider")
	}
}

func TestM19ManagerGlobalCap(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseDownloading}
	// Two providers so the per-provider cap does not mask the global cap.
	provider2 := &m19FakeCloudProvider{id: "p2", status: CloudPhaseDownloading}
	jobA := m19CreateJob(t, store, "p1", false)
	jobB, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: "p2", InfoHash: strings.Repeat("b", 40), Status: library.DebridCloudQueued,
		SelectedFiles: []library.DebridCloudFile{{Index: 1, Path: "Album/01.flac", SizeBytes: 1000}},
	})
	if err != nil {
		t.Fatalf("create b: %v", err)
	}
	mgr := m19Manager(t, store, []DebridProvider{provider, provider2}, func(ctx context.Context, req CloudInspectRequest) (CloudInspectResult, error) {
		return CloudInspectResult{InfoHash: req.InfoHash, Files: []DebridFileEntry{{Index: 2, Path: "Album/02.flac", SizeBytes: 1000}, {Index: 1, Path: "Album/01.flac", SizeBytes: 1000}}}, nil
	})
	mgr.mu.Lock()
	mgr.registry = m19Registry(t, provider, provider2)
	mgr.mu.Unlock()
	// Lower the global cap to 1 for this test.
	deps := mgr.deps
	deps.Settings = func() DebridCloudRuntime {
		return DebridCloudRuntime{Enabled: true, Mode: "manual", MaxConcurrentJobs: 1, PerProviderCap: 1}
	}
	mgr.deps = deps
	mgr.Tick(context.Background())
	gotA, _ := store.Get(context.Background(), jobA.JobID)
	gotB, _ := store.Get(context.Background(), jobB.JobID)
	downloading := 0
	for _, j := range []library.DebridCloudJob{gotA, gotB} {
		if j.Status == library.DebridCloudDownloading {
			downloading++
		}
	}
	if downloading != 1 {
		t.Fatalf("global cap 1: expected one downloading, got %d", downloading)
	}
}

func TestM19ManagerReadyMarksReadyAndQueuesHandoff(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseReady, progress: 100,
		files: []DebridFileEntry{{Index: 2, Path: "Album/02.flac", SizeBytes: 1000}}}
	job := m19CreateJob(t, store, "p1", true)
	// Pretend it was already submitted so the tick polls instead of re-submitting.
	if err := store.MarkSubmitted(context.Background(), job.JobID, "remote-1", 10, 1,
		[]library.DebridCloudFile{{Index: 2, Path: "Album/02.flac", SizeBytes: 1000}}); err != nil {
		t.Fatalf("mark submitted: %v", err)
	}
	// Move the store clock past the poll backoff scheduled by MarkSubmitted.
	store.WithClock(func() time.Time { return time.Unix(1_730_000_100, 0).UTC() })
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)
	mgr.Tick(context.Background())
	got, err := store.Get(context.Background(), job.JobID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != library.DebridCloudReady {
		t.Fatalf("expected ready, got %s", got.Status)
	}
	if got.HandoffState != library.DebridCloudHandoffQueued {
		t.Fatalf("expected handoff queued, got %s", got.HandoffState)
	}
}

func TestM19ReadyJobSkipsResolveLink(t *testing.T) {
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseReady, linkURL: "https://cdn.example/02.flac"}
	hash := strings.Repeat("c", 40)
	job, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: "p1", InfoHash: hash, Status: library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{{Index: 2, Path: "Album/02 - Track.flac", SizeBytes: 1000}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_ = job
	if found, ok, err := store.FindActiveByHash(context.Background(), hash); err != nil || !ok {
		t.Fatalf("ready job lookup failed: ok=%v err=%v found=%+v", ok, err, found)
	}
	bridge := &m19FakeBridge{
		files:     []*pbv1.ExternalTorrentFile{{FileIndex: 2, Path: "Album/02 - Track.flac", SizeBytes: 1000}},
		streamURL: "http://127.0.0.1:9000/stream/external/" + hash + "/2",
	}
	svc := NewDebridService(bridge, NewTrackMatcher())
	svc.SetRegistry(m19Registry(t, provider))
	svc.SetCloudJobs(store)
	candidate := StreamCandidate{
		CandidateID: "cand-1", Tier: TierExternal, InfoHash: hash,
		DebridProviderID: "p1", DebridStatus: DebridStatusCached,
	}
	_, err = svc.OpenCandidate(context.Background(), candidate, metadata.TrackMeta{
		Title: "Track", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2,
	}, "lossless")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if provider.resolveCalls != 0 {
		t.Fatalf("ready job must not call ResolveLink (calls=%d)", provider.resolveCalls)
	}
	if provider.cloudLinkCall != 1 || bridge.debridOpens != 1 {
		t.Fatalf("expected one cloud link + one debrid open, got %d/%d", provider.cloudLinkCall, bridge.debridOpens)
	}
}

func TestM19DebridCloudErrorsAreCategorized(t *testing.T) {
	if !errors.Is(ErrDebridCloudPending, ErrDebridCloudPending) {
		t.Fatalf("sentinel")
	}
	if !errors.Is(&DebridCloudPendingError{JobID: "x", Status: "downloading"}, ErrDebridCloudPending) {
		t.Fatalf("pending error must classify")
	}
	if !errors.Is(&DebridCloudFileUnavailableError{JobID: "x"}, ErrDebridFileUnavailable) {
		t.Fatalf("file unavailable must classify")
	}
}

func TestM19StatusLiveCheckRateLimited(t *testing.T) {
	store := m19OpenStore(t)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseDownloading, progress: 10}
	job, _, err := store.Create(context.Background(), library.DebridCloudJob{
		ProviderID: "p1", InfoHash: strings.Repeat("f", 40), Status: library.DebridCloudDownloading,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.MarkSubmitted(context.Background(), job.JobID, "remote-1", 10, 1, nil); err != nil {
		t.Fatalf("mark: %v", err)
	}
	mgr := m19Manager(t, store, []DebridProvider{provider}, nil)
	if _, err := mgr.Status(context.Background(), job.JobID, true); err != nil {
		t.Fatalf("first live status: %v", err)
	}
	if _, err := mgr.Status(context.Background(), job.JobID, true); !errors.Is(err, ErrCloudStatusRateLimited()) {
		t.Fatalf("second live status must be rate limited, got %v", err)
	}
}
