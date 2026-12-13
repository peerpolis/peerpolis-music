package metadata

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

const (
	m79APIKey    = "0123456789abcdef0123456789abcdef"
	m79APISecret = "fedcba9876543210fedcba9876543210"
)

type m79Harness struct {
	fake      *fakeLastFM
	auth      *ScrobbleAuth
	mem       *secretstore.Memory
	secrets   *CachedSecrets
	scrobbler *Scrobbler
	dbPath    string
	offline   bool
	now       time.Time
	close     func()
}

func newM79Harness(t *testing.T) *m79Harness {
	t.Helper()
	fake := newFakeLastFM(t, m79APIKey, m79APISecret)
	h := &m79Harness{
		fake:   fake,
		dbPath: filepath.Join(t.TempDir(), "scrobble.db"),
		now:    time.Date(2026, time.December, 12, 12, 0, 0, 0, time.UTC),
	}
	h.open(t)
	t.Cleanup(func() { h.close() })
	return h
}

func (h *m79Harness) open(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	db, err := library.Open(ctx, h.dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := library.NewScrobbleStore(db)
	if h.mem == nil {
		h.mem = secretstore.NewMemory()
	}
	secrets := NewCachedSecrets(h.mem)
	httpClient := NewRateLimitedHTTPClient("test", h.fake.srv.Client())
	httpClient.SetHostInterval(h.fake.srv.Listener.Addr().String(), time.Millisecond)
	clock := func() time.Time { return h.now }
	h.secrets = secrets
	h.auth = NewScrobbleAuth(ScrobbleAuthOptions{
		HTTPClient:    httpClient,
		LastFMBaseURL: h.fake.srv.URL,
		AuthBaseURL:   "https://www.last.fm",
		AppCredential: AppCredential{APIKey: m79APIKey, APISecret: m79APISecret, Source: AppCredentialSourceBuild},
		Secrets:       secrets,
		Store:         h.mem,
		Queue:         store,
		Clock:         clock,
	})
	h.scrobbler = NewScrobbler(ScrobblerOptions{
		LastFMBaseURL:       h.fake.srv.URL,
		HTTPClient:          httpClient,
		Store:               store,
		Settings:            config.ScrobbleSettings{LastFMEnabled: true},
		Secrets:             secrets,
		AppCredential:       AppCredential{APIKey: m79APIKey, APISecret: m79APISecret, Source: AppCredentialSourceBuild},
		IsOffline:           func() bool { return h.offline },
		Clock:               clock,
		BaseRetryBackoff:    10 * time.Second,
		OnSessionExpired:    func(reason string) { h.auth.MarkSessionExpired(reason) },
		OnCredentialFailure: func(state, reason string) { h.auth.MarkCredentialFailure(state, reason) },
	})
	h.close = func() { _ = db.Close() }
}

func (h *m79Harness) restart(t *testing.T) {
	t.Helper()
	h.close()
	h.open(t)
}

func (h *m79Harness) connect(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	begin, err := h.auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	parsed, err := url.Parse(begin.AuthURL)
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	h.fake.authorize(parsed.Query().Get("token"))
	if _, err := h.auth.Complete(ctx, begin.FlowID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
}

func (h *m79Harness) enqueue(t *testing.T, track string, listenedAt int64) {
	t.Helper()
	ctx := context.Background()
	creds, err := h.secrets.LastFM(ctx)
	if err != nil {
		t.Fatalf("read secrets: %v", err)
	}
	if _, err := h.scrobbler.store.Enqueue(ctx, library.ScrobbleRecord{
		Provider:   library.ScrobbleProviderLastFM,
		Artist:     "Artist",
		Track:      track,
		Album:      "Album",
		DurationMS: 320_000,
		ListenedAt: listenedAt,
		AccountTag: accountTagFor(creds.Session),
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
}

func TestM79OfflineScrobbleQueue(t *testing.T) {
	h := newM79Harness(t)
	ctx := context.Background()
	h.connect(t)

	// 1. Offline plays are persisted, not dropped.
	h.offline = true
	for i := 0; i < 3; i++ {
		res, err := h.scrobbler.RecordPlay(ctx, ScrobbleTrack{
			Artist:     "Artist",
			Track:      fmt.Sprintf("Track %d", i),
			Album:      "Album",
			DurationMS: 320_000,
		}, 200_000, int64(1_770_000_000+i*300))
		if err != nil {
			t.Fatalf("RecordPlay %d: %v", i, err)
		}
		if !res.Eligible || res.Enqueued != 1 || res.Stats.PendingCount != int64(i+1) {
			t.Fatalf("expected eligible row %d queued, got %+v", i, res)
		}
	}

	// 2. A duplicate play (same provider/artist/track/timestamp) is not enqueued twice.
	h.enqueue(t, "Track 0", 1_770_000_000)
	if stats, _ := h.scrobbler.store.Stats(ctx); stats.PendingCount != 3 {
		t.Fatalf("duplicate enqueue must be ignored, pending=%d", stats.PendingCount)
	}

	// 3. Deferred flush while offline reports the reason and keeps rows.
	if res, err := h.scrobbler.Flush(ctx); err != nil || !res.DeferredOffline || res.DeferredReason != DeferredOffline {
		t.Fatalf("expected offline deferral, got %+v err=%v", res, err)
	}

	// 4. The queue survives a process restart.
	h.restart(t)
	h.offline = true
	if stats, err := h.scrobbler.store.Stats(ctx); err != nil || stats.PendingCount != 3 {
		t.Fatalf("queue must survive restart, got %+v err=%v", stats, err)
	}

	// 5. Coming back online drains everything in one batch, oldest first.
	h.offline = false
	flush, err := h.scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush online: %v", err)
	}
	if flush.Sent != 3 || flush.Batches != 1 || flush.Stats.PendingCount != 0 {
		t.Fatalf("expected 3 rows in 1 batch, got %+v", flush)
	}
	_, batches, _, _, scrobbles := h.fake.snapshot()
	if scrobbles != 3 || len(batches) != 1 {
		t.Fatalf("expected a single batch of 3, got %d batches %d scrobbles", len(batches), scrobbles)
	}
	if batches[0][0]["track"] != "Track 0" || batches[0][2]["track"] != "Track 2" {
		t.Fatalf("order not preserved over restart: %+v", batches[0])
	}
}

func TestM79ScrobbleErrorTaxonomy(t *testing.T) {
	ctx := context.Background()

	// 1. Invalid session (error 9) moves to expired, keeps every row and stops retrying.
	t.Run("session_expired", func(t *testing.T) {
		h := newM79Harness(t)
		h.connect(t)
		h.offline = true
		h.enqueue(t, "Track A", 1_770_000_000)
		h.offline = false
		h.fake.setFail(9)

		flush, err := h.scrobbler.Flush(ctx)
		if err != nil {
			t.Fatalf("Flush: %v", err)
		}
		if flush.DeferredReason != DeferredSessionExpired || flush.Retried != 0 || flush.Sent != 0 {
			t.Fatalf("expected auth_expired with no retries, got %+v", flush)
		}
		if stats, _ := h.scrobbler.store.Stats(ctx); stats.PendingCount != 1 || stats.FailedCount != 0 {
			t.Fatalf("rows must be kept untouched, got %+v", stats)
		}
		st := h.auth.Status(ctx, true)
		if st.LastFM.State != AuthStateExpired {
			t.Fatalf("expected expired state, got %+v", st.LastFM)
		}
	})

	// 2. Suspended application credential (error 26) is terminal and visible.
	t.Run("credential_suspended", func(t *testing.T) {
		h := newM79Harness(t)
		h.connect(t)
		h.offline = true
		h.enqueue(t, "Track B", 1_770_000_000)
		h.offline = false
		h.fake.setFail(26)

		flush, err := h.scrobbler.Flush(ctx)
		if err != nil {
			t.Fatalf("Flush: %v", err)
		}
		if flush.DeferredReason != DeferredCredentialDead {
			t.Fatalf("expected credential_dead, got %+v", flush)
		}
		st := h.auth.Status(ctx, true)
		if st.LastFM.State != AuthStateSuspended || st.LastFM.Credential.State != CredentialStateSuspended {
			t.Fatalf("expected suspended credential, got %+v", st.LastFM)
		}
	})

	// 3. Rate limit (error 29) backs off far enough to stop burning quota.
	t.Run("rate_limited", func(t *testing.T) {
		h := newM79Harness(t)
		h.connect(t)
		h.offline = true
		h.enqueue(t, "Track C", 1_770_000_000)
		h.offline = false
		h.fake.setFail(29)

		flush, err := h.scrobbler.Flush(ctx)
		if err != nil {
			t.Fatalf("Flush: %v", err)
		}
		if flush.DeferredReason != "rate_limited" || flush.Retried != 1 {
			t.Fatalf("expected a rate-limited retry, got %+v", flush)
		}
		due, err := h.scrobbler.store.ListDuePending(ctx, h.now.Add(5*time.Minute).Unix(), 10)
		if err != nil {
			t.Fatalf("ListDuePending: %v", err)
		}
		if len(due) != 0 {
			t.Fatalf("row must not be due 5 minutes after a rate limit, got %d", len(due))
		}
	})

	// 4. A row the provider permanently ignores is failed with a reason, never retried.
	t.Run("ignored_row", func(t *testing.T) {
		h := newM79Harness(t)
		h.connect(t)
		h.offline = true
		h.enqueue(t, "Track D", 1_770_000_000)
		h.offline = false
		h.fake.setIgnoredRow(0, 3)

		flush, err := h.scrobbler.Flush(ctx)
		if err != nil {
			t.Fatalf("Flush: %v", err)
		}
		if flush.Ignored != 1 || flush.Sent != 0 {
			t.Fatalf("expected one ignored row, got %+v", flush)
		}
		failed, err := h.scrobbler.store.ListFailed(ctx, 10)
		if err != nil {
			t.Fatalf("ListFailed: %v", err)
		}
		if len(failed) != 1 || failed[0].IgnoreReason != "timestamp_too_old" {
			t.Fatalf("expected a timestamp_too_old failure, got %+v", failed)
		}
	})
}

func TestM79MultipleAccountQueueTag(t *testing.T) {
	h := newM79Harness(t)
	ctx := context.Background()

	// Account A records a play while offline.
	h.connect(t)
	credsA, err := h.secrets.LastFM(ctx)
	if err != nil {
		t.Fatalf("read secrets: %v", err)
	}
	h.offline = true
	h.enqueue(t, "Track From A", 1_770_000_000)
	h.offline = false

	// Switch to account B, then queue and flush a B play.
	if _, err := h.auth.Disconnect(ctx, DisconnectOptions{Provider: ScrobbleProviderLastFM}); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	h.connect(t)
	credsB, err := h.secrets.LastFM(ctx)
	if err != nil {
		t.Fatalf("read secrets B: %v", err)
	}
	if credsA.Session == credsB.Session {
		t.Fatalf("test setup error: the second connect reused the same session")
	}
	h.enqueue(t, "Track From B", 1_770_000_900)

	flush, err := h.scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if flush.Sent != 1 || flush.Orphaned != 1 {
		t.Fatalf("expected B sent and A orphaned, got %+v", flush)
	}
	_, batches, _, _, _ := h.fake.snapshot()
	if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0]["track"] != "Track From B" {
		t.Fatalf("A's row must never be delivered as B, got %+v", batches)
	}
	if stats, _ := h.scrobbler.store.Stats(ctx); stats.PendingCount != 1 {
		t.Fatalf("A's row must stay queued for account A, got %+v", stats)
	}
}

func TestM79ScrobbleBatchSignatureSort(t *testing.T) {
	rows := make([]lastFMBatchRow, 0, 11)
	for i := 0; i < 11; i++ {
		rows = append(rows, lastFMBatchRow{
			Artist:     "Artist",
			Track:      fmt.Sprintf("Track %d", i),
			Album:      "Album",
			DurationMS: 240_000,
			ListenedAt: int64(1_770_000_000 + i),
		})
	}
	params := buildLastFMBatchParams(rows, "key", "session")
	names := sortedParamNames(params)

	indexOf := func(name string) int {
		for i, candidate := range names {
			if candidate == name {
				return i
			}
		}
		t.Fatalf("parameter %q not found", name)
		return -1
	}
	// Last.fm requires ASCII ordering: artist[10] sorts before artist[1].
	if indexOf("artist[10]") >= indexOf("artist[1]") {
		t.Fatalf("parameter names are not ASCII-sorted: %v", names)
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("parameter names are not sorted: %v", names)
	}

	// The signature must match a hand-built concatenation in ASCII order.
	var b strings.Builder
	for _, name := range names {
		b.WriteString(name)
		b.WriteString(params[name])
	}
	b.WriteString("secret")
	sum := md5.Sum([]byte(b.String()))
	want := hex.EncodeToString(sum[:])
	if got := ComputeLastFMSignature(params, "secret"); got != want {
		t.Fatalf("signature mismatch: got %s want %s", got, want)
	}
	if params["artist[0]"] != "Artist" || params["timestamp[10]"] != "1770000010" {
		t.Fatalf("unexpected batch params: %+v", params)
	}
	// method + api_key + sk, plus artist/track/timestamp/album/duration per row.
	if len(params) != 3+11*5 {
		t.Fatalf("unexpected parameter count %d", len(params))
	}
}

func TestM79FlushResultJSONHasNoSecrets(t *testing.T) {
	h := newM79Harness(t)
	ctx := context.Background()
	h.connect(t)
	h.offline = true
	h.enqueue(t, "Track", 1_770_000_000)
	h.offline = false
	flush, err := h.scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	session, err := h.mem.Get(ctx, secretstore.KeyLastFMSession)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}
	encoded, _ := json.Marshal(flush)
	if strings.Contains(string(encoded), session) || strings.Contains(string(encoded), m79APISecret) {
		t.Fatalf("flush payload leaked a credential: %s", string(encoded))
	}
}
