package metadata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func TestScrobbleEligibilityAndLastFMSignature(t *testing.T) {
	// Tracks shorter than 30s are never eligible.
	if IsScrobbleEligible(29_000, 29_000) {
		t.Fatalf("expected 29s track to be ineligible")
	}
	// 180s track requires >= 90s played.
	if IsScrobbleEligible(180_000, 89_000) {
		t.Fatalf("expected 89s/180s to be ineligible")
	}
	if !IsScrobbleEligible(180_000, 90_000) {
		t.Fatalf("expected 90s/180s to be eligible")
	}
	// 600s track requires >= 240s (4 minutes), NOT 300s.
	if IsScrobbleEligible(600_000, 239_000) {
		t.Fatalf("expected 239s/600s to be ineligible")
	}
	if !IsScrobbleEligible(600_000, 240_000) {
		t.Fatalf("expected 240s/600s to be eligible")
	}

	// Deterministic MD5 api_sig check: sorted keys concatenated + secret.
	// Params: api_key=abc, artist=Daft Punk, method=track.scrobble, sk=sess, track=One More Time + secret=shh
	sig := ComputeLastFMSignature(map[string]string{
		"method":  "track.scrobble",
		"api_key": "abc",
		"sk":      "sess",
		"artist":  "Daft Punk",
		"track":   "One More Time",
		"format":  "json", // MUST be excluded from signature per Last.fm spec!
	}, "shh")
	sigNoFormat := ComputeLastFMSignature(map[string]string{
		"method":  "track.scrobble",
		"api_key": "abc",
		"sk":      "sess",
		"artist":  "Daft Punk",
		"track":   "One More Time",
	}, "shh")
	if len(sig) != 32 || sig != sigNoFormat {
		t.Fatalf("unexpected Last.fm api_sig: sig=%q sigNoFormat=%q", sig, sigNoFormat)
	}
}

func TestScrobblerOfflineQueueFlushBackoffAndNowPlaying(t *testing.T) {
	ctx := context.Background()
	db, err := library.Open(ctx, filepath.Join(t.TempDir(), "scrobble.db"))
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	defer db.Close()

	nowTime := time.Date(2026, time.June, 15, 12, 0, 0, 0, time.UTC)
	clockFn := func() time.Time { return nowTime }
	store := library.NewScrobbleStore(db).WithClock(clockFn)

	var lbFail atomic.Bool
	var mu sync.Mutex
	var lbPayloads []map[string]any
	var lfmMethods []string

	lbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/1/submit-listens" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Token secret-lb-token-xyz" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if lbFail.Load() {
			http.Error(w, "upstream overloaded token=secret-lb-token-xyz", http.StatusServiceUnavailable)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		lbPayloads = append(lbPayloads, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer lbSrv.Close()

	lfmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		method := r.FormValue("method")
		if r.FormValue("api_sig") == "" || r.FormValue("sk") != "secret-lfm-sk" {
			http.Error(w, "bad sig", http.StatusBadRequest)
			return
		}
		mu.Lock()
		lfmMethods = append(lfmMethods, method)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"scrobbles":{"@attr":{"accepted":1}}}`))
	}))
	defer lfmSrv.Close()

	offline := true
	httpClient := NewRateLimitedHTTPClient("test", lbSrv.Client())
	httpClient.SetHostInterval(lbSrv.Listener.Addr().String(), time.Millisecond)
	httpClient.SetHostInterval(lfmSrv.Listener.Addr().String(), time.Millisecond)

	scrobbler := NewScrobbler(ScrobblerOptions{
		ListenBrainzBaseURL: lbSrv.URL,
		LastFMBaseURL:       lfmSrv.URL,
		HTTPClient:          httpClient,
		Store:               store,
		Settings: config.ScrobbleSettings{
			ListenBrainzEnabled: true,
			LastFMEnabled:       true,
		},
		// UI M79: credentials come from the secret store, never from settings.
		Secrets: NewStaticSecrets(LastFMCredentials{Session: "secret-lfm-sk"}, "secret-lb-token-xyz"),
		AppCredential: AppCredential{
			APIKey:    "secret-lfm-key",
			APISecret: "secret-lfm-secret",
			Source:    AppCredentialSourceBuild,
		},
		IsOffline:        func() bool { return offline },
		BaseRetryBackoff: 10 * time.Second,
		Clock:            clockFn,
	})

	track := ScrobbleTrack{
		RecordingMBID: "rec-daft-1",
		Artist:        "Daft Punk",
		Track:         "One More Time",
		Album:         "Discovery",
		DurationMS:    320_000,
	}

	// 1. Record play while offline -> persisted to SQLite queue for both providers, not flushed yet.
	recRes, err := scrobbler.RecordPlay(ctx, track, 180_000, nowTime.Unix())
	if err != nil {
		t.Fatalf("RecordPlay offline: %v", err)
	}
	if !recRes.Eligible || recRes.Enqueued != 2 || recRes.Stats.PendingCount != 2 {
		t.Fatalf("expected eligible=true enqueued=2 pending=2, got %+v", recRes)
	}

	flushOff, err := scrobbler.Flush(ctx)
	if err != nil || !flushOff.DeferredOffline || flushOff.Sent != 0 {
		t.Fatalf("expected Flush while offline to defer cleanly, got %+v err=%v", flushOff, err)
	}

	// 2. Come online with ListenBrainz returning 503 -> Last.fm succeeds, ListenBrainz backs off & redacts secret.
	offline = false
	lbFail.Store(true)

	flush1, err := scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush 1: %v", err)
	}
	if flush1.Sent != 1 || flush1.Retried != 1 || flush1.Stats.PendingCount != 1 {
		t.Fatalf("expected 1 sent (Last.fm) & 1 retried (LB), got %+v", flush1)
	}
	if strings.Contains(flush1.Stats.LastError, "secret-lb-token-xyz") {
		t.Fatalf("CRITICAL: raw secret leaked into scrobble last_error: %s", flush1.Stats.LastError)
	}

	// Flushing immediately before next_retry_at must NOT retry yet.
	flushTooEarly, err := scrobbler.Flush(ctx)
	if err != nil || flushTooEarly.Attempted != 0 {
		t.Fatalf("expected 0 attempted before backoff expires, got %+v err=%v", flushTooEarly, err)
	}

	// 3. Advance clock past backoff and recover ListenBrainz -> remaining scrobble delivered!
	nowTime = nowTime.Add(30 * time.Second)
	lbFail.Store(false)

	flush2, err := scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush 2: %v", err)
	}
	if flush2.Sent != 1 || flush2.Stats.PendingCount != 0 || flush2.Stats.SentCount != 2 {
		t.Fatalf("expected final scrobble sent and queue empty, got %+v", flush2)
	}

	// 4. NowPlaying sends non-queued updates to both providers.
	if err := scrobbler.NowPlaying(ctx, track); err != nil {
		t.Fatalf("NowPlaying failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(lbPayloads) != 2 {
		t.Fatalf("expected 2 ListenBrainz requests (single + playing_now), got %d", len(lbPayloads))
	}
	if lbPayloads[0]["listen_type"] != "single" || lbPayloads[1]["listen_type"] != "playing_now" {
		t.Fatalf("unexpected ListenBrainz listen_types: %+v", lbPayloads)
	}
	if len(lfmMethods) != 2 || lfmMethods[0] != "track.scrobble" || lfmMethods[1] != "track.updateNowPlaying" {
		t.Fatalf("unexpected Last.fm methods: %+v", lfmMethods)
	}
}
