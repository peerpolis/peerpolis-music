package metadata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

func TestRateLimitedHTTPClientEnforcesIntervalAndUserAgent(t *testing.T) {
	t.Parallel()

	var (
		mu         sync.Mutex
		userAgents []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		userAgents = append(userAgents, r.Header.Get("User-Agent"))
		mu.Unlock()
		w.Header().Set("ETag", `"abc-123"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}

	client := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	// Verify default MusicBrainz interval is strictly >= 1s.
	mbURL, _ := url.Parse("https://musicbrainz.org/ws/2/artist")
	if _, got := client.getLimiter(mbURL); got < time.Second {
		t.Fatalf("musicbrainz.org interval = %v, want >= 1s", got)
	}

	// Pacing is asserted against a fake clock advanced only by the injected sleep, so
	// scheduling jitter can never make this test flaky.
	const testInterval = 120 * time.Millisecond
	now := time.Unix(1_700_000_000, 0)
	var sleeps []time.Duration
	client.now = func() time.Time { return now }
	client.sleep = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		now = now.Add(d)
		return nil
	}
	client.SetHostInterval(u.Host, testInterval)

	for i := 0; i < 3; i++ {
		resp, err := client.Get(context.Background(), srv.URL+"/ws/2/artist", RequestOptions{})
		if err != nil {
			t.Fatalf("request %d failed: %v", i, err)
		}
		if resp.ETag != `"abc-123"` {
			t.Fatalf("expected ETag, got %q", resp.ETag)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(userAgents) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(userAgents))
	}
	for i, ua := range userAgents {
		if !strings.HasPrefix(ua, "PeerPolisMusic/0.3.0-test ") || !strings.Contains(ua, "peerpolis-music") {
			t.Fatalf("request %d invalid User-Agent: %q", i, ua)
		}
	}
	if len(sleeps) != 2 {
		t.Fatalf("expected 2 pacing waits, got %d (%v)", len(sleeps), sleeps)
	}
	for i, wait := range sleeps {
		if wait != testInterval {
			t.Fatalf("pacing wait %d = %v, want %v", i, wait, testInterval)
		}
	}
}

func TestRateLimitedHTTPClientConditionalETagAnd429Retry(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/etag" {
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.Header().Set("ETag", `"v1"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(`{"data":"fresh"}`))
			return
		}

		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"recovered":true}`))
	}))
	defer srv.Close()

	client := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	client.SetRetryPolicy(3, 10*time.Millisecond)

	// Conditional 304 Not Modified
	resp304, err := client.Get(context.Background(), srv.URL+"/etag", RequestOptions{ETag: `"v1"`})
	if err != nil {
		t.Fatalf("304 request failed: %v", err)
	}
	if !resp304.NotModified || resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected NotModified=true, got %+v", resp304)
	}

	// Retry on 429 and 503
	respRetry, err := client.Get(context.Background(), srv.URL+"/flaky", RequestOptions{})
	if err != nil {
		t.Fatalf("retry request failed: %v", err)
	}
	if string(respRetry.Body) != `{"recovered":true}` {
		t.Fatalf("unexpected retry body: %s", string(respRetry.Body))
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}
}

func TestRateLimitedHTTPClientImmediateContextCancellation(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	client := NewRateLimitedHTTPClient("0.3.0-test", srv.Client())
	// Configure a long interval so a second call must wait unless cancelled.
	client.SetHostInterval(u.Host, 2*time.Second)

	// First request succeeds immediately and arms the 2s pacing window.
	if _, err := client.Get(context.Background(), srv.URL+"/first", RequestOptions{}); err != nil {
		t.Fatalf("first request failed: %v", err)
	}

	// Second request cancels after 40ms and must return promptly without waiting 2s.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.Get(ctx, srv.URL+"/second", RequestOptions{})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("cancelled request waited too long: %v", elapsed)
	}
}

func TestDefaultUserAgentUsesBareRelease(t *testing.T) {
	t.Parallel()

	got := DefaultUserAgent("")
	want := "PeerPolisMusic/" + version.Release() + " (+https://github.com/peerpolis/peerpolis-music)"
	if got != want {
		t.Fatalf("DefaultUserAgent(\"\") = %q, want %q", got, want)
	}
	if strings.Contains(got, "+dev") || strings.Contains(got, "-dev") {
		t.Fatalf("DefaultUserAgent(\"\") must be bare, got %q", got)
	}

	explicit := DefaultUserAgent("1.2.3")
	if explicit != "PeerPolisMusic/1.2.3 (+https://github.com/peerpolis/peerpolis-music)" {
		t.Fatalf("DefaultUserAgent(\"1.2.3\") = %q", explicit)
	}
}
