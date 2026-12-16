package resolvers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 92.1: end-to-end Debrid album scope resolution and zero-local-BEP9
// cloud handoff.

type m92_1Clock struct {
	mu  sync.Mutex
	now time.Time
}

func newM92_1Clock() *m92_1Clock {
	return &m92_1Clock{now: time.Unix(1_730_000_000, 0).UTC()}
}

func (c *m92_1Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *m92_1Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type m92_1CaptureSink struct {
	mu       sync.Mutex
	requests []CloudHandoffRequest
}

func (s *m92_1CaptureSink) HandoffReady(_ context.Context, req CloudHandoffRequest) (CloudHandoffResult, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	ids := make([]string, 0, len(req.Matched))
	for _, m := range req.Matched {
		ids = append(ids, "debrid:"+req.Job.InfoHash+":"+strconv.Itoa(int(m.File.Index)))
	}
	return CloudHandoffResult{TransferIDs: ids, PinnedTracks: len(req.Matched), AlbumScopeID: "album:" + req.Job.AlbumMBID}, nil
}

func (s *m92_1CaptureSink) last() (CloudHandoffRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) == 0 {
		return CloudHandoffRequest{}, false
	}
	return s.requests[len(s.requests)-1], true
}

type m92_1NoInspectBridge struct {
	inspectCalls int32
	debridOpens  int32
}

func (b *m92_1NoInspectBridge) SupportsExternalStreams() bool { return true }

func (b *m92_1NoInspectBridge) InspectExternalTorrent(context.Context, *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	atomic.AddInt32(&b.inspectCalls, 1)
	return nil, context.DeadlineExceeded
}

func (b *m92_1NoInspectBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, errors.New("not used")
}

func (b *m92_1NoInspectBridge) SupportsDebridStreams() bool { return true }

func (b *m92_1NoInspectBridge) OpenDebridPublicStream(_ context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	atomic.AddInt32(&b.debridOpens, 1)
	return &pbv1.OpenDebridPublicStreamResponse{
		TransferId: "debrid:" + req.GetInfoHash() + ":" + strconv.Itoa(int(req.GetFileIndex())),
		InfoHash:   req.GetInfoHash(), FileIndex: req.GetFileIndex(), FilePath: req.GetFilePath(),
		SizeBytes: req.GetSizeBytes(), StreamUrl: "http://127.0.0.1:9000/stream/debrid/track.flac",
		MimeType: "audio/flac",
	}, nil
}

type m92_1RDFile struct {
	id   int32
	path string
	size uint64
}

type m92_1RDState struct {
	mu              sync.Mutex
	addCalls        int
	infoCalls       int
	selectCalls     int
	selectArg       string
	deleteCalls     int
	unrestrictCalls int
	files           []m92_1RDFile
	selected        map[int32]bool
	downloaded      bool
	links           []string
	downloadByLink  map[string]string
}

func (s *m92_1RDState) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		p := r.URL.Path
		switch {
		case r.Method == http.MethodPost && p == "/torrents/addMagnet":
			s.addCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "rd-1"})
		case r.Method == http.MethodGet && p == "/torrents/info/rd-1":
			s.infoCalls++
			files := make([]map[string]any, 0, len(s.files))
			for _, f := range s.files {
				sel := 0
				if s.selected[f.id] {
					sel = 1
				}
				files = append(files, map[string]any{"id": f.id, "path": f.path, "bytes": f.size, "selected": sel})
			}
			status := "waiting_files_selection"
			progress := 0
			var links []string
			if s.downloaded {
				status = "downloaded"
				progress = 100
				links = s.links
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "rd-1", "hash": strings.Repeat("a", 40), "status": status, "progress": progress,
				"files": files, "links": links,
			})
		case r.Method == http.MethodPost && p == "/torrents/selectFiles/rd-1":
			s.selectCalls++
			_ = r.ParseForm()
			s.selectArg = r.FormValue("files")
			s.selected = map[int32]bool{}
			for _, part := range strings.Split(s.selectArg, ",") {
				id, _ := strconv.Atoi(strings.TrimSpace(part))
				s.selected[int32(id)] = true
			}
			// Simulate an instant-cached torrent: selecting files moves straight to downloaded.
			s.downloaded = true
			_, _ = w.Write([]byte("{}"))
		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/torrents/delete/"):
			s.deleteCalls++
			_, _ = w.Write([]byte("{}"))
		case r.Method == http.MethodPost && p == "/unrestrict/link":
			s.unrestrictCalls++
			_ = r.ParseForm()
			link := r.FormValue("link")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"download": s.downloadByLink[link], "mimeType": "audio/flac", "filesize": 0,
			})
		case r.Method == http.MethodGet && p == "/torrents":
			_, _ = w.Write([]byte("[]"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func m92_1NewRDProvider(t *testing.T, srv *httptest.Server) DebridProvider {
	t.Helper()
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	p, err := NewDebridProvider(DebridProviderConfig{
		ID: "rd1", Kind: "realdebrid", Name: "Real-Debrid", BaseURL: srv.URL, Token: "tok", Priority: 1,
	})
	if err != nil || p == nil {
		t.Fatalf("new realdebrid provider: %v", err)
	}
	// Keep the hermetic test fast: shorten the ~1 req/s polite limiter.
	if rdp, ok := p.(*realDebridProvider); ok {
		rdp.http.limiter.interval = time.Millisecond
	}
	return p
}

func m92_1NewManager(
	t *testing.T, store *library.DebridCloudJobStore, clock *m92_1Clock,
	providers []DebridProvider,
	inspect func(context.Context, CloudInspectRequest) (CloudInspectResult, error),
	sink CloudHandoffSink,
) *DebridCloudManager {
	t.Helper()
	mgr := NewDebridCloudManager(DebridCloudDeps{
		Store:     store,
		Providers: func() []DebridProvider { return providers },
		Settings: func() DebridCloudRuntime {
			return DebridCloudRuntime{
				Enabled: true, Mode: "manual", MaxConcurrentJobs: 4, PerProviderCap: 1,
				AutoDownloadAfterCache: false,
			}
		},
		Metrics: NewDebridMetrics(),
		Inspect: inspect,
		Now:     clock.Now,
		Rand:    func() float64 { return 0.5 },
		Handoff: sink,
	})
	mgr.SetRegistry(m19Registry(t, providers...))
	return mgr
}

func m92_1OpenStore(t *testing.T, clock *m92_1Clock) *library.DebridCloudJobStore {
	t.Helper()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "m92_1.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return library.NewDebridCloudJobStore(db).WithClock(clock.Now)
}

func TestM92_1RealDebridZeroLocalPeersEndToEnd(t *testing.T) {
	rd := &m92_1RDState{
		files: []m92_1RDFile{
			{id: 1, path: "Album/01 - One.flac", size: 100},
			{id: 2, path: "Album/02 - Two.flac", size: 200},
			{id: 3, path: "Album/cover.jpg", size: 10},
		},
		downloadByLink: map[string]string{
			"https://link.example/0": "https://cdn.example/one.flac",
			"https://link.example/1": "https://cdn.example/two.flac",
		},
	}
	rd.links = []string{"https://link.example/0", "https://link.example/1"}
	srv := httptest.NewServer(rd.handler())
	t.Cleanup(srv.Close)
	provider := m92_1NewRDProvider(t, srv)

	clock := newM92_1Clock()
	store := m92_1OpenStore(t, clock)
	var inspectCalls int32
	ctx := context.Background()
	sink := &m92_1CaptureSink{}
	mgr := m92_1NewManager(t, store, clock, []DebridProvider{provider},
		func(context.Context, CloudInspectRequest) (CloudInspectResult, error) {
			atomic.AddInt32(&inspectCalls, 1)
			return CloudInspectResult{}, context.DeadlineExceeded
		}, sink)

	hash := strings.Repeat("a", 40)
	tracks := []library.DebridCloudTrack{
		{Title: "One", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1},
		{Title: "Two", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2},
	}
	job, created, err := mgr.Submit(ctx, CloudSubmitJobRequest{
		ProviderID: "rd1", InfoHash: hash, AlbumMBID: "alb-zero-peers",
		AlbumTitle: "Album", ArtistName: "Artist", Tracks: tracks,
		AutoDownloadAfterCache: true, Origin: library.DebridCloudOriginUser,
		ScopeMode: library.DebridCloudScopeMatchAlbum,
	})
	if err != nil || !created {
		t.Fatalf("submit: created=%v err=%v", created, err)
	}
	if job.ScopeMode != library.DebridCloudScopeMatchAlbum {
		t.Fatalf("scope_mode = %q, want match_album", job.ScopeMode)
	}
	if !job.AutoDownloadAfterCache {
		t.Fatal("explicit user auto_download_after_cache=true must be persisted despite global default false")
	}

	// First tick: local BEP 9 fails, but the magnet is submitted provider-side.
	mgr.Tick(ctx)
	got, err := store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get after submit tick: %v", err)
	}
	rd.mu.Lock()
	addCalls, selectCalls := rd.addCalls, rd.selectCalls
	rd.mu.Unlock()
	if addCalls != 1 {
		t.Fatalf("addMagnet calls = %d, want 1", addCalls)
	}
	if selectCalls != 0 {
		t.Fatalf("selectFiles calls before provider file list = %d, want 0", selectCalls)
	}
	if got.RemoteTorrentID != "rd-1" {
		t.Fatalf("remote torrent id = %q, want rd-1", got.RemoteTorrentID)
	}
	if got.Status == library.DebridCloudError {
		t.Fatalf("submit failed: %s/%s", got.ErrorCode, got.ErrorText)
	}

	// Advance past the fast 2s poll: provider file list resolves, selects the
	// album files, detects instant cache readiness and auto-downloads.
	clock.Advance(3 * time.Second)
	mgr.Tick(ctx)
	got, err = store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get after poll tick: %v", err)
	}
	if got.Status != library.DebridCloudReady {
		t.Fatalf("status = %s (%s/%s), want ready", got.Status, got.ErrorCode, got.ErrorText)
	}
	if got.HandoffState != library.DebridCloudHandoffDone {
		t.Fatalf("handoff state = %s, want done", got.HandoffState)
	}
	if len(got.SelectedFiles) != 2 {
		t.Fatalf("selected files = %+v, want the 2 album audio files", got.SelectedFiles)
	}
	rd.mu.Lock()
	selectArg, selectCalls := rd.selectArg, rd.selectCalls
	rd.mu.Unlock()
	if selectCalls != 1 || selectArg != "1,2" {
		t.Fatalf("selectFiles = %d call(s) with %q, want 1 call with 1,2", selectCalls, selectArg)
	}
	if atomic.LoadInt32(&inspectCalls) != 1 {
		t.Fatalf("local inspect calls = %d, want 1 (only the bounded submit probe; no poll/handoff BEP 9)", atomic.LoadInt32(&inspectCalls))
	}
	req, ok := sink.last()
	if !ok || len(req.Matched) != 2 {
		t.Fatalf("handoff matched tracks = %d (ok=%v), want 2", len(req.Matched), ok)
	}

	// Opening each handed-off candidate through DebridService uses the ready cloud
	// job's selected files and zero local BEP 9.
	bridge := &m92_1NoInspectBridge{}
	svc := NewDebridService(bridge, NewTrackMatcher())
	svc.SetRegistry(m19Registry(t, provider))
	svc.SetCloudJobs(store)
	for _, m := range req.Matched {
		cand := CloudCandidateForJobTrack(req.Job, m, nil)
		res, oerr := svc.OpenCandidate(ctx, cand, metadata.TrackMeta{
			Title: m.Track.Title, ArtistName: m.Track.ArtistName, AlbumTitle: m.Track.AlbumTitle,
			TrackNumber: m.Track.TrackNumber,
		}, "lossless")
		if oerr != nil {
			t.Fatalf("open handed-off track %q: %v", m.Track.Title, oerr)
		}
		if res.Candidate.Delivery != DeliveryDebrid || res.Candidate.StreamURL == "" {
			t.Fatalf("opened candidate = %+v, want Debrid stream", res.Candidate)
		}
	}
	if atomic.LoadInt32(&bridge.inspectCalls) != 0 {
		t.Fatalf("handoff open performed local BEP 9 inspect %d time(s)", atomic.LoadInt32(&bridge.inspectCalls))
	}
	if atomic.LoadInt32(&bridge.debridOpens) != 2 {
		t.Fatalf("OpenDebridPublicStream calls = %d, want 2", atomic.LoadInt32(&bridge.debridOpens))
	}
	rd.mu.Lock()
	unrestrictCalls := rd.unrestrictCalls
	rd.mu.Unlock()
	if unrestrictCalls != 2 {
		t.Fatalf("unrestrict calls = %d, want 2", unrestrictCalls)
	}
}

// m92_1ScopeProvider is a deterministic fake cloud provider that reports a
// server-side file list and supports explicit file selection.
type m92_1ScopeProvider struct {
	mu              sync.Mutex
	id              string
	submitCalls     int
	lastSubmitted   []DebridFileEntry
	lastSelectAudio bool
	selectCalls     int
	selectedFiles   []DebridFileEntry
	deleteCalls     int
	providerFiles   []DebridFileEntry
	torrentName     string
}

func (p *m92_1ScopeProvider) ID() string                 { return p.id }
func (p *m92_1ScopeProvider) Kind() string               { return "generic" }
func (p *m92_1ScopeProvider) Name() string               { return "Scope Fake" }
func (p *m92_1ScopeProvider) Priority() int              { return 1 }
func (p *m92_1ScopeProvider) SupportsInstantCheck() bool { return false }
func (p *m92_1ScopeProvider) SupportsPerFileLink() bool  { return true }
func (p *m92_1ScopeProvider) SupportsCloudCache() bool   { return true }

func (p *m92_1ScopeProvider) CheckAvailability(context.Context, []string) (map[string]DebridAvailability, error) {
	return map[string]DebridAvailability{}, nil
}
func (p *m92_1ScopeProvider) ResolveLink(context.Context, DebridLinkRequest) (DebridLink, error) {
	return DebridLink{}, ErrDebridNoCache
}
func (p *m92_1ScopeProvider) TestAccount(context.Context) (DebridAccount, error) {
	return DebridAccount{Label: "scope"}, nil
}
func (p *m92_1ScopeProvider) SubmitCloudTorrent(_ context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.submitCalls++
	p.lastSubmitted = append([]DebridFileEntry(nil), req.AudioFiles...)
	p.lastSelectAudio = req.SelectAudio
	return CloudTorrentStatus{
		ProviderID: p.id, TorrentID: "scope-remote-1", InfoHash: req.InfoHashV1,
		Phase: CloudPhaseQueued, Files: req.AudioFiles,
	}, nil
}
func (p *m92_1ScopeProvider) GetCloudTorrentStatus(_ context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := CloudTorrentStatus{
		ProviderID: p.id, TorrentID: ref.TorrentID, InfoHash: ref.InfoHash,
		Name: p.torrentName, Phase: CloudPhaseQueued,
		Files: ref.AudioFiles, ProviderFiles: append([]DebridFileEntry(nil), p.providerFiles...),
		NeedsSelection: p.selectCalls == 0,
	}
	if p.selectCalls > 0 {
		out.Phase = CloudPhaseReady
		out.ProgressPercent = 100
	}
	return out, nil
}
func (p *m92_1ScopeProvider) SelectCloudTorrentFiles(_ context.Context, _ CloudTorrentRef, files []DebridFileEntry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.selectCalls++
	p.selectedFiles = append([]DebridFileEntry(nil), files...)
	return nil
}
func (p *m92_1ScopeProvider) ListCloudTorrents(context.Context) ([]CloudTorrentStatus, error) {
	return nil, nil
}
func (p *m92_1ScopeProvider) DeleteCloudTorrent(context.Context, CloudTorrentRef) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deleteCalls++
	return nil
}
func (p *m92_1ScopeProvider) ResolveCloudFileLinks(_ context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, f := range req.Files {
		out = append(out, CloudFileLink{FileIndex: f.Index, Path: f.Path, SizeBytes: f.SizeBytes, URL: "https://cdn.example/f.flac"})
	}
	return out, nil
}

func m92_1DiscographyFiles() []DebridFileEntry {
	albums := []string{"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta", "Eta", "Theta", "Iota", "Kappa",
		"Lambda", "Mu", "Nu", "Xi", "Omicron", "Pi", "Rho", "Sigma", "Tau", "Album K"}
	out := make([]DebridFileEntry, 0, len(albums)*10)
	idx := int32(0)
	for _, album := range albums {
		for i := 1; i <= 10; i++ {
			out = append(out, DebridFileEntry{
				Index:     idx,
				Path:      fmt.Sprintf("Discography/Album %s/%02d - Song %s %d.flac", album, i, album, i),
				SizeBytes: uint64(1000 + int(idx)),
			})
			idx++
		}
	}
	return out
}

func m92_1AlbumKTracks() []library.DebridCloudTrack {
	out := make([]library.DebridCloudTrack, 0, 10)
	for i := 1; i <= 10; i++ {
		out = append(out, library.DebridCloudTrack{
			Title: fmt.Sprintf("Song Album K %d", i), ArtistName: "Artist",
			AlbumTitle: "Album K", TrackNumber: i,
		})
	}
	return out
}

func TestM92_1ProviderScopeRespectsM58DiscographySafety(t *testing.T) {
	ctx := context.Background()

	t.Run("discography selects only the target album's files", func(t *testing.T) {
		clock := newM92_1Clock()
		store := m92_1OpenStore(t, clock)
		provider := &m92_1ScopeProvider{id: "scope1", providerFiles: m92_1DiscographyFiles(), torrentName: "Artist - Discography"}
		sink := &m92_1CaptureSink{}
		mgr := m92_1NewManager(t, store, clock, []DebridProvider{provider},
			func(context.Context, CloudInspectRequest) (CloudInspectResult, error) {
				return CloudInspectResult{}, context.DeadlineExceeded
			}, sink)

		job, _, err := mgr.Submit(ctx, CloudSubmitJobRequest{
			ProviderID: "scope1", InfoHash: strings.Repeat("b", 40), AlbumMBID: "alb-k",
			AlbumTitle: "Album K", ArtistName: "Artist", Tracks: m92_1AlbumKTracks(),
			AutoDownloadAfterCache: true, ScopeMode: library.DebridCloudScopeMatchAlbum,
		})
		if err != nil {
			t.Fatalf("submit: %v", err)
		}
		mgr.Tick(ctx)
		clock.Advance(3 * time.Second)
		mgr.Tick(ctx)

		got, err := store.Get(ctx, job.JobID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != library.DebridCloudReady {
			t.Fatalf("status = %s (%s/%s), want ready", got.Status, got.ErrorCode, got.ErrorText)
		}
		if len(got.SelectedFiles) != 10 {
			t.Fatalf("selected %d files, want only the 10 target-album files", len(got.SelectedFiles))
		}
		for _, f := range got.SelectedFiles {
			if !strings.Contains(f.Path, "Album Album K/") {
				t.Fatalf("selected file outside target album: %q", f.Path)
			}
		}
		provider.mu.Lock()
		selectCalls, selected := provider.selectCalls, append([]DebridFileEntry(nil), provider.selectedFiles...)
		provider.mu.Unlock()
		if selectCalls != 1 || len(selected) != 10 {
			t.Fatalf("provider selection = %d call(s), %d files; want 1 / 10", selectCalls, len(selected))
		}
		for _, f := range selected {
			if !strings.Contains(f.Path, "Album Album K/") {
				t.Fatalf("provider selected file outside target album: %q", f.Path)
			}
		}
		req, ok := sink.last()
		if !ok || len(req.Matched) != 10 {
			t.Fatalf("handoff matched tracks = %d (ok=%v), want 10", len(req.Matched), ok)
		}
	})

	t.Run("missing album in discography deletes remote torrent and fails cleanly", func(t *testing.T) {
		clock := newM92_1Clock()
		store := m92_1OpenStore(t, clock)
		provider := &m92_1ScopeProvider{id: "scope1", providerFiles: m92_1DiscographyFiles(), torrentName: "Artist - Discography"}
		sink := &m92_1CaptureSink{}
		mgr := m92_1NewManager(t, store, clock, []DebridProvider{provider},
			func(context.Context, CloudInspectRequest) (CloudInspectResult, error) {
				return CloudInspectResult{}, context.DeadlineExceeded
			}, sink)
		tracks := []library.DebridCloudTrack{
			{Title: "Nowhere One", ArtistName: "Artist", AlbumTitle: "Missing Album", TrackNumber: 1},
			{Title: "Nowhere Two", ArtistName: "Artist", AlbumTitle: "Missing Album", TrackNumber: 2},
		}
		job, _, err := mgr.Submit(ctx, CloudSubmitJobRequest{
			ProviderID: "scope1", InfoHash: strings.Repeat("c", 40), AlbumMBID: "alb-missing",
			AlbumTitle: "Missing Album", ArtistName: "Artist", Tracks: tracks,
			AutoDownloadAfterCache: true, ScopeMode: library.DebridCloudScopeMatchAlbum,
		})
		if err != nil {
			t.Fatalf("submit: %v", err)
		}
		mgr.Tick(ctx)
		clock.Advance(3 * time.Second)
		mgr.Tick(ctx)

		got, err := store.Get(ctx, job.JobID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != library.DebridCloudError || got.ErrorCode != "no_album_in_discography" {
			t.Fatalf("status/code = %s/%s, want error/no_album_in_discography", got.Status, got.ErrorCode)
		}
		if len(got.SelectedFiles) != 0 {
			t.Fatalf("no files may be selected for an absent album, got %+v", got.SelectedFiles)
		}
		provider.mu.Lock()
		selectCalls, deleteCalls := provider.selectCalls, provider.deleteCalls
		provider.mu.Unlock()
		if selectCalls != 0 {
			t.Fatalf("must never select files for an absent album (calls=%d)", selectCalls)
		}
		if deleteCalls != 1 {
			t.Fatalf("delete remote torrent calls = %d, want 1", deleteCalls)
		}
		if _, ok := sink.last(); ok {
			t.Fatal("no handoff may run for an absent album")
		}
		// The provider-level helper itself preserves the M58 invariant.
		if _, err := ResolveAlbumCloudFiles(m92_1DiscographyFiles(), "Artist - Discography", "Missing Album", "Artist", "Missing Album", tracks); !errors.Is(err, ErrCloudNoAlbumInDiscography) {
			t.Fatalf("ResolveAlbumCloudFiles error = %v, want ErrCloudNoAlbumInDiscography", err)
		}
	})
}

func TestM92_1CacheAllPersistsAndSubmitsDiscography(t *testing.T) {
	ctx := context.Background()
	clock := newM92_1Clock()
	store := m92_1OpenStore(t, clock)
	provider := &m19FakeCloudProvider{id: "p1", status: CloudPhaseQueued}
	files := make([]DebridFileEntry, 0, 40)
	for i := 0; i < 40; i++ {
		files = append(files, DebridFileEntry{
			Index: int32(i), Path: fmt.Sprintf("Discography/Album %d/%02d - Track.flac", i/10, i%10+1), SizeBytes: 1000,
		})
	}
	mgr := m92_1NewManager(t, store, clock, []DebridProvider{provider},
		func(_ context.Context, req CloudInspectRequest) (CloudInspectResult, error) {
			return CloudInspectResult{InfoHash: req.InfoHash, Name: "Artist - Discography", Files: files}, nil
		}, &m19FakeSink{})

	job, _, err := mgr.Submit(ctx, CloudSubmitJobRequest{
		ProviderID: "p1", InfoHash: strings.Repeat("d", 40), AlbumMBID: "alb-all",
		AlbumTitle: "Album A", ArtistName: "Artist",
		Tracks:   []library.DebridCloudTrack{{Title: "Track One", ArtistName: "Artist", TrackNumber: 1}},
		CacheAll: true,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if job.ScopeMode != library.DebridCloudScopeAll {
		t.Fatalf("scope_mode = %q, want all", job.ScopeMode)
	}
	persisted, err := store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if persisted.ScopeMode != library.DebridCloudScopeAll {
		t.Fatalf("persisted scope_mode = %q, want all", persisted.ScopeMode)
	}

	mgr.Tick(ctx)
	got, err := store.Get(ctx, job.JobID)
	if err != nil {
		t.Fatalf("get after tick: %v", err)
	}
	if got.Status == library.DebridCloudError {
		t.Fatalf("cache-all job must not fail: %s/%s", got.ErrorCode, got.ErrorText)
	}
	submitCalls := provider.submitCalls
	submitted := append([]DebridFileEntry(nil), provider.lastSubmitted...)
	if submitCalls != 1 {
		t.Fatalf("provider submit calls = %d, want 1", submitCalls)
	}
	if len(submitted) != 40 {
		t.Fatalf("submitted %d files, want all 40 discography audio files", len(submitted))
	}
}

func TestM92_1MultiDiscMatchProviderFileAvoidsCollision(t *testing.T) {
	files := []DebridFileEntry{
		{Index: 0, Path: "CD1/01.flac", SizeBytes: 500},
		{Index: 1, Path: "CD2/01.flac", SizeBytes: 500},
	}
	if pos, ok := matchProviderFile(DebridFileEntry{Index: 1, Path: "CD2/01.flac", SizeBytes: 500}, files); !ok || pos != 1 {
		t.Fatalf("multi-disc match = %d (ok=%v), want 1", pos, ok)
	}
	if pos, ok := matchProviderFile(DebridFileEntry{Index: 0, Path: "CD1/01.flac", SizeBytes: 500}, files); !ok || pos != 0 {
		t.Fatalf("multi-disc match CD1 = %d (ok=%v), want 0", pos, ok)
	}
	// Canonical index fallback survives path sanitization.
	if pos, ok := matchProviderFile(DebridFileEntry{Index: 1, Path: "sanitized-01.flac", SizeBytes: 500}, files); !ok || pos != 1 {
		t.Fatalf("index fallback match = %d (ok=%v), want 1", pos, ok)
	}
	// Size mismatch must never match a different file with the same basename.
	if pos, ok := matchProviderFile(DebridFileEntry{Index: 1, Path: "CD2/01.flac", SizeBytes: 999}, files); ok {
		t.Fatalf("size-mismatched request must not match (got pos %d)", pos)
	}

	// Real-Debrid link resolution must use the correct per-file link, not the
	// first file sharing the basename.
	rd := &m92_1RDState{
		files: []m92_1RDFile{
			{id: 11, path: "CD1/01.flac", size: 500},
			{id: 12, path: "CD2/01.flac", size: 500},
		},
		downloadByLink: map[string]string{
			"https://link.example/cd1": "https://cdn.example/cd1-01.flac",
			"https://link.example/cd2": "https://cdn.example/cd2-01.flac",
		},
		links:      []string{"https://link.example/cd1", "https://link.example/cd2"},
		selected:   map[int32]bool{11: true, 12: true},
		downloaded: true,
	}
	srv := httptest.NewServer(rd.handler())
	t.Cleanup(srv.Close)
	provider := m92_1NewRDProvider(t, srv)
	cp, ok := DebridCloudProviderFor(provider)
	if !ok {
		t.Fatal("realdebrid provider is not cloud capable")
	}
	links, err := cp.ResolveCloudFileLinks(context.Background(), CloudFileLinkRequest{
		Ref:   CloudTorrentRef{ProviderID: "rd1", TorrentID: "rd-1", InfoHash: strings.Repeat("a", 40)},
		Files: []DebridFileEntry{{Index: 1, Path: "CD2/01.flac", SizeBytes: 500}},
	})
	if err != nil {
		t.Fatalf("resolve multi-disc links: %v", err)
	}
	if len(links) != 1 || links[0].URL != "https://cdn.example/cd2-01.flac" || links[0].FileIndex != 1 {
		t.Fatalf("multi-disc link = %+v, want cd2 link with FileIndex 1", links)
	}

	// Provider-side selection must map the two multi-disc files to distinct RD ids.
	selector, ok := provider.(DebridCloudFileSelector)
	if !ok {
		t.Fatal("realdebrid provider must implement DebridCloudFileSelector")
	}
	rd.mu.Lock()
	rd.downloaded = false
	rd.selected = nil
	rd.selectArg = ""
	rd.mu.Unlock()
	if err := selector.SelectCloudTorrentFiles(context.Background(), CloudTorrentRef{ProviderID: "rd1", TorrentID: "rd-1"}, []DebridFileEntry{
		{Index: 0, Path: "CD1/01.flac", SizeBytes: 500},
		{Index: 1, Path: "CD2/01.flac", SizeBytes: 500},
	}); err != nil {
		t.Fatalf("select multi-disc files: %v", err)
	}
	rd.mu.Lock()
	arg := rd.selectArg
	rd.mu.Unlock()
	if arg != "11,12" {
		t.Fatalf("selectFiles arg = %q, want 11,12", arg)
	}
}

func TestM92_1SingleAlbumNumberedFilesMatchAndHandoff(t *testing.T) {
	files := []DebridFileEntry{
		{Index: 0, Path: "Random Folder/01.flac", SizeBytes: 100},
		{Index: 1, Path: "Random Folder/02.flac", SizeBytes: 200},
		{Index: 2, Path: "Random Folder/03.flac", SizeBytes: 300},
	}
	tracks := []library.DebridCloudTrack{
		{Title: "Primeira Canção", ArtistName: "Artist", AlbumTitle: "Álbum Misterioso", TrackNumber: 1},
		{Title: "Segunda Canção", ArtistName: "Artist", AlbumTitle: "Álbum Misterioso", TrackNumber: 2},
		{Title: "Terceira Canção", ArtistName: "Artist", AlbumTitle: "Álbum Misterioso", TrackNumber: 3},
	}
	selected, err := ResolveAlbumCloudFiles(files, "Artist - Random Folder", "Álbum Misterioso", "Artist", "Álbum Misterioso", tracks)
	if err != nil {
		t.Fatalf("ResolveAlbumCloudFiles: %v", err)
	}
	if len(selected) != 3 {
		t.Fatalf("selected %d files, want all 3 single-album audio files", len(selected))
	}
	job := library.DebridCloudJob{
		JobID: "j-num", ProviderID: "rd1", InfoHash: strings.Repeat("e", 40),
		AlbumTitle: "Álbum Misterioso", ArtistName: "Artist", Tracklist: tracks,
	}
	matched := MatchDebridJobTracks(job, files)
	if len(matched) != 3 {
		t.Fatalf("matched %d tracks, want all 3 numbered tracks", len(matched))
	}
	seen := map[int32]bool{}
	for _, m := range matched {
		if !m.Matched {
			t.Fatalf("track %q not matched", m.Track.Title)
		}
		if seen[m.File.Index] {
			t.Fatalf("file index %d matched twice", m.File.Index)
		}
		seen[m.File.Index] = true
	}

	// CachedInspectFiles reads the verified .torrent MetaInfoCache with zero network.
	raw, hash := m91AlbumTorrentRaw(9, "Artist - Album")
	cache := NewMetaInfoCache(t.TempDir())
	if _, ok := cache.Put(raw, hash); !ok {
		t.Fatal("MetaInfoCache.Put failed")
	}
	stream := NewStreamResolver(nil, QualityLossless)
	stream.SetMetaInfoCache(cache)
	resolver := NewAlbumSourceResolver(stream)
	cachedFiles, torrentName, _, ok := resolver.CachedInspectFiles(hash)
	if !ok || len(cachedFiles) != 3 || !strings.Contains(torrentName, "Artist - Album") {
		t.Fatalf("CachedInspectFiles = %d files name=%q ok=%v, want 3 files from metainfo cache", len(cachedFiles), torrentName, ok)
	}
	if _, _, _, miss := resolver.CachedInspectFiles(strings.Repeat("f", 40)); miss {
		t.Fatal("CachedInspectFiles must return a miss for an unknown hash")
	}
}
