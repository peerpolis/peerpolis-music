package resolvers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type fakeSourceProvider struct {
	id      string
	link    DebridLink
	err     error
	mu      sync.Mutex
	calls   int
	lastReq DebridLinkRequest
}

func (p *fakeSourceProvider) ID() string                 { return p.id }
func (p *fakeSourceProvider) Kind() string               { return "fake" }
func (p *fakeSourceProvider) Name() string               { return "Fake " + p.id }
func (p *fakeSourceProvider) Priority() int              { return 1 }
func (p *fakeSourceProvider) SupportsInstantCheck() bool { return true }
func (p *fakeSourceProvider) SupportsPerFileLink() bool  { return true }
func (p *fakeSourceProvider) CheckAvailability(context.Context, []string) (map[string]DebridAvailability, error) {
	return nil, nil
}
func (p *fakeSourceProvider) TestAccount(context.Context) (DebridAccount, error) {
	return DebridAccount{}, nil
}
func (p *fakeSourceProvider) ResolveLink(_ context.Context, req DebridLinkRequest) (DebridLink, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.lastReq = req
	if p.err != nil {
		return DebridLink{}, p.err
	}
	return p.link, nil
}

type fakeSourceControl struct {
	mu sync.Mutex

	inspectResp *pbv1.InspectExternalTorrentResponse
	inspectErr  error
	inspectReqs []*pbv1.InspectExternalTorrentRequest

	openResp *pbv1.OpenDebridPublicStreamResponse
	openErr  error
	openReqs []*pbv1.OpenDebridPublicStreamRequest

	reportReqs []*pbv1.ReportDebridSourceFillRequest
	closeReqs  []*pbv1.CloseTransferRequest

	connected bool
	local     bool
}

func (c *fakeSourceControl) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.inspectReqs = append(c.inspectReqs, req)
	return c.inspectResp, c.inspectErr
}

func (c *fakeSourceControl) OpenDebridPublicStream(_ context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.openReqs = append(c.openReqs, req)
	return c.openResp, c.openErr
}

func (c *fakeSourceControl) ReportDebridSourceFill(_ context.Context, req *pbv1.ReportDebridSourceFillRequest) (*pbv1.ReportDebridSourceFillResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reportReqs = append(c.reportReqs, req)
	return &pbv1.ReportDebridSourceFillResponse{}, nil
}

func (c *fakeSourceControl) CloseTransfer(_ context.Context, req *pbv1.CloseTransferRequest) (*pbv1.CloseTransferResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeReqs = append(c.closeReqs, req)
	return &pbv1.CloseTransferResponse{}, nil
}

func (c *fakeSourceControl) IsConnected() bool { return c.connected }
func (c *fakeSourceControl) LocalDaemon() bool { return c.local }

func newFakeSourceControl() *fakeSourceControl {
	return &fakeSourceControl{
		connected: true,
		local:     true,
		inspectResp: &pbv1.InspectExternalTorrentResponse{
			InfoHash: strings.Repeat("a", 40),
			Files: []*pbv1.ExternalTorrentFile{
				{FileIndex: 0, Path: "Album/01 - Intro.flac", SizeBytes: 111},
				{FileIndex: 2, Path: "Album/02 - Song.flac", SizeBytes: 2222},
			},
		},
		openResp: &pbv1.OpenDebridPublicStreamResponse{TransferId: "debrid:" + strings.Repeat("a", 40) + ":2"},
	}
}

func m26FillEvent(now time.Time) *pbv1.DebridSourceFillEvent {
	return &pbv1.DebridSourceFillEvent{
		RequestId:       "sr_test_1",
		RequesterUserId: "u_test",
		RequesterPeerId: "12D3KooWtest",
		InfoHash:        strings.Repeat("a", 40),
		FileIndex:       2,
		ExpectedSize:    2222,
		CreatedAtMs:     now.Add(-time.Second).UnixMilli(),
		ExpiresAtMs:     now.Add(20 * time.Minute).UnixMilli(),
	}
}

func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

// TestM26FillValidation pins the event validation rules. Invalid events never
// reach a provider.
func TestM26FillValidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		mut  func(*pbv1.DebridSourceFillEvent)
		want string
	}{
		{"missing_request_id", func(e *pbv1.DebridSourceFillEvent) { e.RequestId = "" }, "INTERNAL"},
		{"missing_requester", func(e *pbv1.DebridSourceFillEvent) { e.RequesterUserId = "" }, "INTERNAL"},
		{"bad_hash", func(e *pbv1.DebridSourceFillEvent) { e.InfoHash = "zz" }, "INVALID_HASH"},
		{"v2_only", func(e *pbv1.DebridSourceFillEvent) { e.InfoHash = strings.Repeat("b", 64) }, "PROVIDER_UNAVAILABLE"},
		{"negative_index", func(e *pbv1.DebridSourceFillEvent) { e.FileIndex = -1 }, "INVALID_HASH"},
		{"huge_index", func(e *pbv1.DebridSourceFillEvent) { e.FileIndex = sourceFillMaxFileIndex }, "INVALID_HASH"},
		{"too_large", func(e *pbv1.DebridSourceFillEvent) { e.ExpectedSize = sourceFillMaxExpectedBytes + 1 }, "FILE_TOO_LARGE"},
		{"metainfo_too_large", func(e *pbv1.DebridSourceFillEvent) { e.Metainfo = make([]byte, sourceFillMaxMetainfo+1) }, "INVALID_METAINFO"},
		{"stale_created", func(e *pbv1.DebridSourceFillEvent) { e.CreatedAtMs = now.Add(-time.Hour).UnixMilli() }, "INTERNAL"},
		{"expired", func(e *pbv1.DebridSourceFillEvent) { e.ExpiresAtMs = now.Add(-time.Second).UnixMilli() }, "TIMEOUT"},
		{"no_expiry", func(e *pbv1.DebridSourceFillEvent) { e.ExpiresAtMs = 0 }, "TIMEOUT"},
	}
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil).WithClock(fixedClock(now))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := m26FillEvent(now)
			tc.mut(ev)
			_, category, ok := worker.Begin(ev)
			if ok {
				t.Fatalf("invalid event was claimed")
			}
			if category != tc.want {
				t.Fatalf("category = %q, want %q", category, tc.want)
			}
		})
	}
}

// TestM26FillDedupe proves request-id dedupe and single-flight per file.
func TestM26FillDedupe(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	worker := NewSourceFillWorker(newFakeSourceControl(), nil).WithClock(fixedClock(now))

	job, category, ok := worker.Begin(m26FillEvent(now))
	if !ok || category != "" {
		t.Fatalf("first claim failed: ok=%v category=%q", ok, category)
	}
	defer worker.Finish(job)

	if _, _, ok := worker.Begin(m26FillEvent(now)); ok {
		t.Fatal("duplicate request id or key was claimed")
	}

	// Same key, new request id: still ignored while the first is active.
	other := m26FillEvent(now)
	other.RequestId = "sr_test_2"
	if _, _, ok := worker.Begin(other); ok {
		t.Fatal("single-flight key was claimed twice")
	}
}

// TestM26FillHandoff proves the exact OpenDebridPublicStream payload and that the
// provider link is the only secret passed to the daemon.
func TestM26FillHandoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	control := newFakeSourceControl()
	provider := &fakeSourceProvider{
		id: "rd",
		link: DebridLink{
			URL:       "https://provider.example/dl/secret-link",
			Headers:   map[string]string{"Authorization": "Bearer secret"},
			SizeBytes: 2222,
			MimeType:  "audio/flac",
		},
	}
	worker := NewSourceFillWorker(control, nil).WithClock(fixedClock(now))
	job, category, ok := worker.Begin(m26FillEvent(now))
	if !ok || category != "" {
		t.Fatalf("claim failed: %q", category)
	}
	defer worker.Finish(job)

	out := worker.Execute(context.Background(), job, []DebridProvider{provider})
	if !out.HandedOff() {
		t.Fatalf("outcome = %+v, want handed off", out)
	}
	if out.ProviderID != "rd" {
		t.Fatalf("provider id = %q", out.ProviderID)
	}
	if len(control.inspectReqs) != 1 {
		t.Fatalf("inspect calls = %d, want 1", len(control.inspectReqs))
	}
	if got := control.inspectReqs[0].GetInfoHash(); got != strings.Repeat("a", 40) {
		t.Fatalf("inspect hash = %q", got)
	}
	if len(control.openReqs) != 1 {
		t.Fatalf("open calls = %d, want 1", len(control.openReqs))
	}
	open := control.openReqs[0]
	if open.GetInfoHash() != strings.Repeat("a", 40) || open.GetFileIndex() != 2 {
		t.Fatalf("open identity = %+v", open)
	}
	if open.GetFilePath() != "Album/02 - Song.flac" || open.GetSizeBytes() != 2222 {
		t.Fatalf("open file = %q/%d", open.GetFilePath(), open.GetSizeBytes())
	}
	if open.GetHttpsUrl() != "https://provider.example/dl/secret-link" {
		t.Fatalf("open url = %q", open.GetHttpsUrl())
	}
	if open.GetHttpHeaders()["Authorization"] != "Bearer secret" {
		t.Fatalf("open headers missing")
	}
	if !strings.Contains(open.GetMagnetUri(), "urn:btih:"+strings.Repeat("a", 40)) {
		t.Fatalf("magnet = %q", open.GetMagnetUri())
	}
	if provider.lastReq.FilePath != "Album/02 - Song.flac" {
		t.Fatalf("provider path = %q", provider.lastReq.FilePath)
	}
}

// TestM26FillFailures maps the main failure paths to closed categories.
func TestM26FillFailures(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	hash := strings.Repeat("a", 40)

	run := func(t *testing.T, configure func(*fakeSourceControl), providers []DebridProvider) SourceFillOutcome {
		t.Helper()
		control := newFakeSourceControl()
		if configure != nil {
			configure(control)
		}
		worker := NewSourceFillWorker(control, nil).WithClock(fixedClock(now))
		job, category, ok := worker.Begin(m26FillEvent(now))
		if !ok || category != "" {
			t.Fatalf("claim failed: %q", category)
		}
		defer worker.Finish(job)
		return worker.Execute(context.Background(), job, providers)
	}

	t.Run("no_provider", func(t *testing.T) {
		control := newFakeSourceControl()
		worker := NewSourceFillWorker(control, nil).WithClock(fixedClock(now))
		job, _, ok := worker.Begin(m26FillEvent(now))
		if !ok {
			t.Fatal("claim failed")
		}
		defer worker.Finish(job)
		out := worker.Execute(context.Background(), job, nil)
		if out.Category != "PROVIDER_UNAVAILABLE" || len(control.inspectReqs) != 0 {
			t.Fatalf("outcome=%+v inspect=%d", out, len(control.inspectReqs))
		}
	})

	t.Run("inspect_error", func(t *testing.T) {
		out := run(t, func(c *fakeSourceControl) { c.inspectErr = errors.New("no metadata") }, []DebridProvider{&fakeSourceProvider{id: "rd"}})
		if out.Category != "PROVIDER_UNAVAILABLE" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("inspect_deadline", func(t *testing.T) {
		out := run(t, func(c *fakeSourceControl) { c.inspectErr = context.DeadlineExceeded }, []DebridProvider{&fakeSourceProvider{id: "rd"}})
		if out.Category != "TIMEOUT" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("missing_file_index", func(t *testing.T) {
		out := run(t, func(c *fakeSourceControl) {
			c.inspectResp = &pbv1.InspectExternalTorrentResponse{
				Files: []*pbv1.ExternalTorrentFile{{FileIndex: 0, Path: "x", SizeBytes: 1}},
			}
		}, []DebridProvider{&fakeSourceProvider{id: "rd"}})
		if out.Category != "INVALID_METAINFO" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("size_mismatch", func(t *testing.T) {
		evHash := hash
		_ = evHash
		out := run(t, func(c *fakeSourceControl) {
			c.inspectResp = &pbv1.InspectExternalTorrentResponse{
				Files: []*pbv1.ExternalTorrentFile{{FileIndex: 2, Path: "x", SizeBytes: 999}},
			}
		}, []DebridProvider{&fakeSourceProvider{id: "rd"}})
		if out.Category != "INVALID_METAINFO" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("provider_auth", func(t *testing.T) {
		out := run(t, nil, []DebridProvider{&fakeSourceProvider{id: "rd", err: ErrDebridAuth}})
		if out.Category != "UNAUTHORIZED" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("provider_rate_limited", func(t *testing.T) {
		out := run(t, nil, []DebridProvider{&fakeSourceProvider{id: "rd", err: ErrDebridRateLimited}})
		if out.Category != "PROVIDER_RATE_LIMITED" {
			t.Fatalf("category = %q", out.Category)
		}
	})

	t.Run("fallback_to_second_provider", func(t *testing.T) {
		bad := &fakeSourceProvider{id: "bad", err: ErrDebridNoCache}
		good := &fakeSourceProvider{id: "good", link: DebridLink{URL: "https://provider.example/x", SizeBytes: 2222}}
		out := run(t, nil, []DebridProvider{bad, good})
		if !out.HandedOff() || out.ProviderID != "good" {
			t.Fatalf("outcome = %+v", out)
		}
		if bad.calls != 1 || good.calls != 1 {
			t.Fatalf("calls bad=%d good=%d", bad.calls, good.calls)
		}
	})

	t.Run("open_failure", func(t *testing.T) {
		out := run(t, func(c *fakeSourceControl) { c.openErr = errors.New("daemon refused") },
			[]DebridProvider{&fakeSourceProvider{id: "rd", link: DebridLink{URL: "https://provider.example/x", SizeBytes: 2222}}})
		if out.Category != "PROVIDER_UNAVAILABLE" {
			t.Fatalf("category = %q", out.Category)
		}
	})
}

// TestM26FillLocalDaemonGuard proves the minted link is never sent to a remote
// daemon.
func TestM26FillLocalDaemonGuard(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	control := newFakeSourceControl()
	control.local = false
	worker := NewSourceFillWorker(control, nil).WithClock(fixedClock(now))
	job, _, ok := worker.Begin(m26FillEvent(now))
	if !ok {
		t.Fatal("claim failed")
	}
	defer worker.Finish(job)
	out := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "rd"}})
	if out.Category != "CANCELLED" || len(control.inspectReqs) != 0 || len(control.openReqs) != 0 {
		t.Fatalf("outcome=%+v inspect=%d open=%d", out, len(control.inspectReqs), len(control.openReqs))
	}
}

// TestM26FillExpiryDuringExecute proves the deadline is re-checked before any
// provider spend.
func TestM26FillExpiryDuringExecute(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	clockNow := now
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil).WithClock(func() time.Time { return clockNow })
	job, _, ok := worker.Begin(m26FillEvent(now))
	if !ok {
		t.Fatal("claim failed")
	}
	defer worker.Finish(job)
	clockNow = now.Add(30 * time.Minute)
	out := worker.Execute(context.Background(), job, []DebridProvider{&fakeSourceProvider{id: "rd"}})
	if out.Category != "TIMEOUT" {
		t.Fatalf("category = %q", out.Category)
	}
}

// TestM26FillDeclineAndStopTransfer covers the reporting/close helpers.
func TestM26FillDeclineAndStopTransfer(t *testing.T) {
	t.Parallel()
	control := newFakeSourceControl()
	worker := NewSourceFillWorker(control, nil)
	worker.Decline(context.Background(), "sr_test_1", "PROVIDER_NO_CACHE")
	if len(control.reportReqs) != 1 || control.reportReqs[0].GetReasonCode() != "PROVIDER_NO_CACHE" || control.reportReqs[0].GetAccepted() {
		t.Fatalf("report requests = %+v", control.reportReqs)
	}
	if err := worker.StopTransfer(context.Background(), "debrid:abc:0"); err != nil {
		t.Fatalf("stop transfer: %v", err)
	}
	if len(control.closeReqs) != 1 || control.closeReqs[0].GetTransferId() != "debrid:abc:0" {
		t.Fatalf("close requests = %+v", control.closeReqs)
	}
}

// TestM26FillCategoryMapping pins the closed provider-error vocabulary.
func TestM26FillCategoryMapping(t *testing.T) {
	t.Parallel()
	cases := map[error]string{
		nil:                         "",
		ErrDebridAuth:               "UNAUTHORIZED",
		ErrDebridRateLimited:        "PROVIDER_RATE_LIMITED",
		ErrDebridNoCache:            "PROVIDER_NO_CACHE",
		ErrDebridUnavailable:        "PROVIDER_UNAVAILABLE",
		context.DeadlineExceeded:    "TIMEOUT",
		errors.New("provider boom"): "PROVIDER_UNAVAILABLE",
	}
	for err, want := range cases {
		if got := SourceFillCategoryForError(err); got != want {
			t.Fatalf("category(%v) = %q, want %q", err, got, want)
		}
	}
}
