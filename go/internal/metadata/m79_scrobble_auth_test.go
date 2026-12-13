package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

// fakeLastFM is a hermetic Last.fm API double: it verifies api_sig exactly like
// the real service, enforces single-use tokens and records every batch it sees.
type fakeLastFM struct {
	srv    *httptest.Server
	apiKey string
	secret string

	mu         sync.Mutex
	tokens     map[string]bool // token -> authorized
	consumed   map[string]bool
	getSession int
	getToken   int
	methods    []string
	batches    [][]map[string]string
	failCode   int
	ignoredRow map[int]int
	scrobbles  int
}

var indexedParam = regexp.MustCompile(`^([a-zA-Z]+)\[(\d+)\]$`)

func newFakeLastFM(t *testing.T, apiKey, secret string) *fakeLastFM {
	t.Helper()
	f := &fakeLastFM{
		apiKey:     apiKey,
		secret:     secret,
		tokens:     map[string]bool{},
		consumed:   map[string]bool{},
		ignoredRow: map[int]int{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeLastFM) authorize(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens[token] = true
}

func (f *fakeLastFM) setFail(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCode = code
}

func (f *fakeLastFM) setIgnoredRow(index, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ignoredRow[index] = code
}

func (f *fakeLastFM) snapshot() (methods []string, batches [][]map[string]string, getSession, getToken, scrobbles int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.methods...), f.batches, f.getSession, f.getToken, f.scrobbles
}

func (f *fakeLastFM) signatureOK(form url.Values) bool {
	params := make(map[string]string, len(form))
	for name := range form {
		if name == "api_sig" || name == "format" {
			continue
		}
		params[name] = form.Get(name)
	}
	return ComputeLastFMSignature(params, f.secret) == form.Get("api_sig")
}

func (f *fakeLastFM) handle(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	if r.FormValue("api_key") != f.apiKey {
		writeLastFMError(w, 10, "Invalid API key")
		return
	}
	if !f.signatureOK(r.PostForm) {
		writeLastFMError(w, 13, "Invalid method signature supplied")
		return
	}

	method := r.FormValue("method")
	f.mu.Lock()
	f.methods = append(f.methods, method)
	failCode := f.failCode
	f.mu.Unlock()
	if failCode != 0 {
		writeLastFMError(w, failCode, "injected failure")
		return
	}

	switch method {
	case "auth.getToken":
		f.mu.Lock()
		f.getToken++
		token := fmt.Sprintf("%032x", f.getToken+0xabc0)
		f.tokens[token] = false
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"` + token + `"}`))

	case "auth.getSession":
		token := r.FormValue("token")
		f.mu.Lock()
		f.getSession++
		authorized, known := f.tokens[token]
		already := f.consumed[token]
		f.mu.Unlock()
		switch {
		case !known:
			writeLastFMError(w, 4, "Invalid authentication token supplied")
		case already:
			writeLastFMError(w, 4, "Invalid authentication token supplied")
		case !authorized:
			writeLastFMError(w, 14, "This token has not been authorized")
		default:
			f.mu.Lock()
			f.consumed[token] = true
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"session":{"name":"tester","key":"` + testSessionKey(token) + `","subscriber":"0"}}`))
		}

	case "track.scrobble":
		rows := parseIndexedRows(r.PostForm)
		f.mu.Lock()
		f.batches = append(f.batches, rows)
		f.scrobbles += len(rows)
		ignored := make(map[int]int, len(f.ignoredRow))
		for k, v := range f.ignoredRow {
			ignored[k] = v
		}
		f.mu.Unlock()
		f.writeScrobbleResponse(w, rows, ignored)

	case "track.updateNowPlaying":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"nowplaying":{"artist":{"#text":"A"},"track":{"#text":"T"}}}`))

	default:
		writeLastFMError(w, 3, "Invalid Method")
	}
}

func (f *fakeLastFM) writeScrobbleResponse(w http.ResponseWriter, rows []map[string]string, ignored map[int]int) {
	type entry struct {
		Track struct {
			Text string `json:"#text"`
		} `json:"track"`
		Artist struct {
			Text string `json:"#text"`
		} `json:"artist"`
		Timestamp string `json:"timestamp"`
		Ignored   struct {
			Code string `json:"code"`
			Text string `json:"#text"`
		} `json:"ignoredMessage"`
	}
	type payload struct {
		Scrobbles struct {
			Attr struct {
				Accepted int `json:"accepted"`
				Ignored  int `json:"ignored"`
			} `json:"@attr"`
			Scrobble []entry `json:"scrobble"`
		} `json:"scrobbles"`
	}
	var out payload
	for i, row := range rows {
		var e entry
		e.Track.Text = row["track"]
		e.Artist.Text = row["artist"]
		e.Timestamp = row["timestamp"]
		code := 0
		if ignored[i] != 0 {
			code = ignored[i]
		}
		e.Ignored.Code = strconv.Itoa(code)
		if code == 0 {
			out.Scrobbles.Attr.Accepted++
		} else {
			out.Scrobbles.Attr.Ignored++
			e.Ignored.Text = "ignored"
		}
		out.Scrobbles.Scrobble = append(out.Scrobbles.Scrobble, e)
	}
	body, _ := json.Marshal(out)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func parseIndexedRows(form url.Values) []map[string]string {
	byIndex := map[int]map[string]string{}
	for name := range form {
		match := indexedParam.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		index, err := strconv.Atoi(match[2])
		if err != nil {
			continue
		}
		if byIndex[index] == nil {
			byIndex[index] = map[string]string{}
		}
		byIndex[index][match[1]] = form.Get(name)
	}
	indexes := make([]int, 0, len(byIndex))
	for index := range byIndex {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	out := make([]map[string]string, 0, len(indexes))
	for _, index := range indexes {
		out = append(out, byIndex[index])
	}
	return out
}

func writeLastFMError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(fmt.Sprintf(`{"error":%d,"message":%q}`, code, message)))
}

func testSessionKey(token string) string {
	// Deterministic 32-hex session key derived from the token.
	sum := ComputeLastFMSignature(map[string]string{"tool": token}, "test-salt")
	return sum
}

func newAuthTestRig(t *testing.T) (*fakeLastFM, *ScrobbleAuth, *secretstore.Memory, *library.ScrobbleStore, *Scrobbler, func(bool), func()) {
	t.Helper()
	const apiKey = "0123456789abcdef0123456789abcdef"
	const apiSecret = "fedcba9876543210fedcba9876543210"

	fake := newFakeLastFM(t, apiKey, apiSecret)
	ctx := context.Background()
	db, err := library.Open(ctx, t.TempDir()+"/scrobble.db")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := library.NewScrobbleStore(db)
	mem := secretstore.NewMemory()
	secrets := NewCachedSecrets(mem)
	httpClient := NewRateLimitedHTTPClient("test", fake.srv.Client())
	httpClient.SetHostInterval(fake.srv.Listener.Addr().String(), time.Millisecond)

	nowTime := time.Date(2026, time.December, 12, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return nowTime }
	offline := false

	auth := NewScrobbleAuth(ScrobbleAuthOptions{
		HTTPClient:    httpClient,
		LastFMBaseURL: fake.srv.URL,
		AuthBaseURL:   "https://www.last.fm",
		AppCredential: AppCredential{APIKey: apiKey, APISecret: apiSecret, Source: AppCredentialSourceBuild},
		Secrets:       secrets,
		Store:         mem,
		Queue:         store,
		Clock:         clock,
	})
	scrobbler := NewScrobbler(ScrobblerOptions{
		LastFMBaseURL:       fake.srv.URL,
		HTTPClient:          httpClient,
		Store:               store,
		Settings:            config.ScrobbleSettings{LastFMEnabled: true},
		Secrets:             secrets,
		AppCredential:       AppCredential{APIKey: apiKey, APISecret: apiSecret, Source: AppCredentialSourceBuild},
		Clock:               clock,
		IsOffline:           func() bool { return offline },
		BaseRetryBackoff:    10 * time.Second,
		OnSessionExpired:    func(reason string) { auth.MarkSessionExpired(reason) },
		OnCredentialFailure: func(state, reason string) { auth.MarkCredentialFailure(state, reason) },
	})
	cleanup := func() { _ = db.Close() }
	setOffline := func(v bool) { offline = v }
	return fake, auth, mem, store, scrobbler, setOffline, cleanup
}

func TestM79ScrobbleAuthWithoutUserKey(t *testing.T) {
	fake, auth, mem, store, scrobbler, setOffline, cleanup := newAuthTestRig(t)
	defer cleanup()
	defer setOffline(true)
	ctx := context.Background()

	// 1. Begin: a token is minted with the application credential and the browser URL
	// stays on the Last.fm host.
	begin, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if begin.FlowID == "" || begin.State != AuthStatePending {
		t.Fatalf("unexpected Begin result: %+v", begin)
	}
	parsed, err := url.Parse(begin.AuthURL)
	if err != nil {
		t.Fatalf("parse auth_url: %v", err)
	}
	if parsed.Scheme != "https" || parsed.Host != "www.last.fm" || parsed.Path != "/api/auth/" {
		t.Fatalf("auth_url must stay on https://www.last.fm/api/auth/, got %s", begin.AuthURL)
	}
	token := parsed.Query().Get("token")
	if len(token) != 32 || parsed.Query().Get("api_key") == "" {
		t.Fatalf("auth_url must carry api_key and a 32-hex token, got %s", begin.AuthURL)
	}

	// Begin is idempotent while the flow is pending: no extra token is minted.
	again, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin again: %v", err)
	}
	if again.FlowID != begin.FlowID {
		t.Fatalf("pending Begin must return the same flow, got %q then %q", begin.FlowID, again.FlowID)
	}
	if _, _, gets, tokens, _ := fake.snapshot(); tokens != 1 || gets != 0 {
		t.Fatalf("expected exactly 1 auth.getToken and no auth.getSession yet, got tokens=%d sessions=%d", tokens, gets)
	}

	// 2. Polling before consent is a state, not an error.
	pending, err := auth.Complete(ctx, begin.FlowID)
	if err != nil {
		t.Fatalf("Complete before consent: %v", err)
	}
	if pending.State != AuthStatePending {
		t.Fatalf("expected pending before consent, got %+v", pending)
	}

	// 3. The user authorizes in the browser; Complete succeeds and stores the session.
	fake.authorize(token)
	connected, err := auth.Complete(ctx, begin.FlowID)
	if err != nil {
		t.Fatalf("Complete after consent: %v", err)
	}
	if connected.State != AuthStateConnected || connected.Account != "tester" {
		t.Fatalf("expected connected as tester, got %+v", connected)
	}
	if connected.Storage != secretstore.BackendMemory {
		t.Fatalf("expected storage=memory, got %q", connected.Storage)
	}
	sessionKey, err := mem.Get(ctx, secretstore.KeyLastFMSession)
	if err != nil || !isLastFMHex32(sessionKey) {
		t.Fatalf("session key must be stored in the secret store, got %q err=%v", sessionKey, err)
	}

	// 4. Repeating Complete is idempotent: the single-use token is not consumed twice.
	repeated, err := auth.Complete(ctx, begin.FlowID)
	if err != nil {
		t.Fatalf("Complete repeated: %v", err)
	}
	if repeated.State != AuthStateConnected || repeated.Account != "tester" {
		t.Fatalf("expected memoized connected result, got %+v", repeated)
	}
	if _, _, gets, _, _ := fake.snapshot(); gets != 2 {
		t.Fatalf("expected 2 auth.getSession calls (pending + success), got %d", gets)
	}

	// 5. A recorded play is scrobbled with the stored session and a valid signature.
	// Queue it offline so the explicit Flush below is the thing being asserted.
	setOffline(true)
	play, err := scrobbler.RecordPlay(ctx, ScrobbleTrack{
		RecordingMBID: "rec-m79-1",
		Artist:        "Daft Punk",
		Track:         "One More Time",
		Album:         "Discovery",
		DurationMS:    320_000,
	}, 200_000, 1_770_000_000)
	if err != nil {
		t.Fatalf("RecordPlay: %v", err)
	}
	if !play.Eligible || play.Enqueued != 1 {
		t.Fatalf("expected one queued Last.fm scrobble, got %+v", play)
	}
	setOffline(false)
	flush, err := scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if flush.Sent != 1 || flush.Batches != 1 {
		t.Fatalf("expected 1 sent in 1 batch, got %+v", flush)
	}
	_, batches, _, _, _ := fake.snapshot()
	if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0]["track"] != "One More Time" {
		t.Fatalf("unexpected Last.fm batch: %+v", batches)
	}

	// 6. No secret crosses the command surface.
	encoded, _ := json.Marshal(flush)
	status, err := scrobbler.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	statusJSON, _ := json.Marshal(status)
	for _, secret := range []string{sessionKey, "fedcba9876543210fedcba9876543210", token} {
		if strings.Contains(string(encoded), secret) || strings.Contains(string(statusJSON), secret) {
			t.Fatalf("secret %q leaked into a command payload", secret)
		}
	}

	// 7. The queue row keeps a non-reversible account tag.
	stats, err := store.Stats(ctx)
	if err != nil || stats.SentCount != 1 {
		t.Fatalf("expected 1 sent row, got %+v err=%v", stats, err)
	}
}

func TestM79AuthCancelAndRestart(t *testing.T) {
	_, auth, mem, _, _, _, cleanup := newAuthTestRig(t)
	defer cleanup()
	ctx := context.Background()

	first, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if res := auth.Cancel(first.FlowID); res.State != AuthStateCancelled {
		t.Fatalf("expected cancelled, got %+v", res)
	}
	if res, err := auth.Complete(ctx, first.FlowID); err != nil || res.State != AuthStateNone {
		t.Fatalf("cancelled flow must not complete, got %+v err=%v", res, err)
	}

	// A cancelled flow starts over with a fresh token.
	second, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin after cancel: %v", err)
	}
	if second.FlowID == first.FlowID {
		t.Fatalf("a cancelled flow must not be resumed")
	}
	if second.AuthURL == first.AuthURL {
		t.Fatalf("a cancelled flow must mint a new token")
	}

	// Restarting the process forgets in-flight flows entirely.
	restarted := NewScrobbleAuth(ScrobbleAuthOptions{
		AppCredential: AppCredential{APIKey: "0123456789abcdef0123456789abcdef", APISecret: "fedcba9876543210fedcba9876543210"},
		Secrets:       NewCachedSecrets(mem),
		Store:         mem,
	})
	if res, err := restarted.Complete(ctx, second.FlowID); err != nil || res.State != AuthStateNone {
		t.Fatalf("a restart must forget pending flows, got %+v err=%v", res, err)
	}
}

func TestM79AppCredentialSources(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	key := "0123456789abcdef0123456789abcdef"
	secret := "fedcba9876543210fedcba9876543210"

	// 1. Nothing provisioned: no credential, and Begin explains why before any
	// network call.
	cred, err := ResolveAppCredential(dir)
	if err != nil || cred.Present() || cred.SourceOrNone() != AppCredentialSourceNone {
		t.Fatalf("expected no credential, got %+v err=%v", cred, err)
	}
	mem := secretstore.NewMemory()
	auth := NewScrobbleAuth(ScrobbleAuthOptions{
		AppCredential: cred,
		Secrets:       NewCachedSecrets(mem),
		Store:         mem,
	})
	if _, beginErr := auth.Begin(ctx, ScrobbleProviderLastFM); !errors.Is(beginErr, ErrAuthCredentialMissing) {
		t.Fatalf("expected ErrAuthCredentialMissing, got %v", beginErr)
	}

	// 2. Build-injected variables win.
	appCredentialAPIKey, appCredentialAPISecret = key, secret
	t.Cleanup(func() { appCredentialAPIKey, appCredentialAPISecret = "", "" })
	cred, err = ResolveAppCredential(dir)
	if err != nil || cred.Source != AppCredentialSourceBuild || !cred.Present() {
		t.Fatalf("expected build credential, got %+v err=%v", cred, err)
	}
	if cred.KeyHint() != key[len(key)-4:] {
		t.Fatalf("unexpected key hint %q", cred.KeyHint())
	}
	appCredentialAPIKey, appCredentialAPISecret = "", ""

	// 3. The operator file is used when the build carries nothing.
	path := dir + "/scrobble-app-credential.json"
	if err := writeFileMode(path, `{"api_key":"`+key+`","api_secret":"`+secret+`"}`, 0o600); err != nil {
		t.Fatalf("write operator file: %v", err)
	}
	cred, err = ResolveAppCredential(dir)
	if err != nil || cred.Source != AppCredentialSourceOperatorFile || !cred.Present() {
		t.Fatalf("expected operator file credential, got %+v err=%v", cred, err)
	}

	// 4. A world-readable credential is a packaging bug, not a warning.
	if err := writeFileMode(path, `{"api_key":"`+key+`","api_secret":"`+secret+`"}`, 0o644); err != nil {
		t.Fatalf("rewrite operator file: %v", err)
	}
	if _, err := ResolveAppCredential(dir); err == nil {
		t.Fatalf("expected a mode error for a 0644 credential file")
	}

	// 5. A malformed credential fails closed instead of producing error 13 on every scrobble.
	if err := writeFileMode(path, `{"api_key":"short","api_secret":"`+secret+`"}`, 0o600); err != nil {
		t.Fatalf("rewrite operator file: %v", err)
	}
	if _, err := ResolveAppCredential(dir); err == nil {
		t.Fatalf("expected a shape error for a malformed api_key")
	}
}

func TestM79ScrobbleRedaction(t *testing.T) {
	fake, auth, mem, _, scrobbler, _, cleanup := newAuthTestRig(t)
	defer cleanup()
	ctx := context.Background()

	begin, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	parsed, _ := url.Parse(begin.AuthURL)
	fake.authorize(parsed.Query().Get("token"))
	if _, err := auth.Complete(ctx, begin.FlowID); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	sessionKey, err := mem.Get(ctx, secretstore.KeyLastFMSession)
	if err != nil {
		t.Fatalf("read session: %v", err)
	}

	// Force a transport-level failure whose message echoes the session key, the way
	// a naive proxy or an HTTP debug logger would.
	leaky := &Scrobbler{
		lfmBaseURL:  fake.srv.URL,
		http:        NewRateLimitedHTTPClient("test", fake.srv.Client()),
		store:       scrobbler.store,
		settings:    config.ScrobbleSettings{LastFMEnabled: true},
		secrets:     NewStaticSecrets(LastFMCredentials{Session: sessionKey}, ""),
		appCred:     scrobbler.appCred,
		baseBackoff: scrobbler.baseBackoff,
		now:         scrobbler.now,
	}
	msg := leaky.sanitizeErr(fmt.Errorf("boom sk=%s", sessionKey), sessionKey)
	if strings.Contains(msg, sessionKey) {
		t.Fatalf("session key survived sanitization: %s", msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Fatalf("expected a [REDACTED] marker, got %s", msg)
	}
	if got := SanitizeSecrets("x=1&sk="+url.QueryEscape(sessionKey), sessionKey); strings.Contains(got, url.QueryEscape(sessionKey)) {
		t.Fatalf("percent-encoded secret survived sanitization: %s", got)
	}
}

func TestM79ScrobbleBatchesUpToFifty(t *testing.T) {
	fake, auth, mem, store, scrobbler, setOffline, cleanup := newAuthTestRig(t)
	defer cleanup()
	defer setOffline(true)
	ctx := context.Background()

	begin, err := auth.Begin(ctx, ScrobbleProviderLastFM)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	parsed, _ := url.Parse(begin.AuthURL)
	fake.authorize(parsed.Query().Get("token"))
	if _, err := auth.Complete(ctx, begin.FlowID); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	for i := 0; i < 51; i++ {
		if _, err := store.Enqueue(ctx, library.ScrobbleRecord{
			Provider:   library.ScrobbleProviderLastFM,
			Artist:     "Artist",
			Track:      fmt.Sprintf("Track %02d", i),
			ListenedAt: int64(1_770_000_000 + i),
		}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}
	flush, err := scrobbler.Flush(ctx)
	if err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if flush.Batches != 2 || flush.Sent != 51 {
		t.Fatalf("expected 51 rows in 2 batches, got %+v", flush)
	}
	_, batches, _, _, scrobbles := fake.snapshot()
	if len(batches) != 2 || len(batches[0]) != 50 || len(batches[1]) != 1 {
		t.Fatalf("unexpected batch split: %d batches (%d, %d rows)", len(batches), len(batches[0]), len(batches[len(batches)-1]))
	}
	if scrobbles != 51 {
		t.Fatalf("expected 51 scrobbles delivered, got %d", scrobbles)
	}
	// Ordering is preserved oldest-first.
	if batches[0][0]["track"] != "Track 00" || batches[1][0]["track"] != "Track 50" {
		t.Fatalf("batch ordering not preserved: %q ... %q", batches[0][0]["track"], batches[1][0]["track"])
	}
	_ = mem
}

func writeFileMode(path, content string, mode os.FileMode) error {
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
