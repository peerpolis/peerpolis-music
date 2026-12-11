package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

type m68Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM68Router(t *testing.T) (*Router, string) {
	t.Helper()
	base := t.TempDir()
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
		OfflineMode:   true,
	}, nil)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, base
}

func callM68(t *testing.T, r *Router, method string, req any) m68Envelope {
	t.Helper()
	var raw []byte
	var err error
	if req != nil {
		raw, err = json.Marshal(req)
		if err != nil {
			t.Fatalf("%s: marshal: %v", method, err)
		}
	} else {
		raw = []byte("{}")
	}
	var env m68Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

func decodeM68[T any](t *testing.T, method string, env m68Envelope) T {
	t.Helper()
	if !env.OK {
		t.Fatalf("%s: ok=false code=%q error=%q", method, env.Code, env.Error)
	}
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("%s: decode data: %v", method, err)
	}
	return out
}

type fakeUpdateSource struct {
	manifest       []byte
	signature      []byte
	manifestErr    error
	signatureErr   error
	manifestCalls  int
	signatureCalls int
}

func (f *fakeUpdateSource) FetchManifest(context.Context, string) ([]byte, error) {
	f.manifestCalls++
	if f.manifestErr != nil {
		return nil, f.manifestErr
	}
	return append([]byte(nil), f.manifest...), nil
}

func (f *fakeUpdateSource) FetchSignature(context.Context, string) ([]byte, error) {
	f.signatureCalls++
	if f.signatureErr != nil {
		return nil, f.signatureErr
	}
	return append([]byte(nil), f.signature...), nil
}

func m68Manifest(t *testing.T, channel, keyID string, releases []updateRelease) []byte {
	t.Helper()
	raw, err := json.Marshal(updateManifest{Schema: 1, KeyID: keyID, Channel: channel, Releases: releases})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return raw
}

func m68Sign(priv ed25519.PrivateKey, manifest []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifest)))
}

func m68Release(ver, channel string, pre bool) updateRelease {
	return updateRelease{Version: ver, Channel: channel, Prerelease: pre, Artifacts: []updateArtifact{{
		Name: "PeerPolis_Music-" + ver + "-x86_64.AppImage", SHA256: strings.Repeat("a", 64), Size: 1,
	}}}
}

func m68FixedNow() time.Time { return time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC) }

func TestM68UpdateCheckNoSilentInstall(t *testing.T) {
	t.Parallel()
	r, base := startM68Router(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := m68Manifest(t, "stable", "test-key", []updateRelease{m68Release("0.99.0", "stable", false)})
	sig := m68Sign(priv, manifest)
	source := &fakeUpdateSource{manifest: manifest, signature: sig}
	r.updateSource = source
	r.updateKeys = map[string]ed25519.PublicKey{"test-key": pub}
	r.desktopNow = m68FixedNow

	before := snapshotFiles(t, base)
	env := callM68(t, r, "update.check", map[string]any{"channel": "stable", "force": true})
	got := decodeM68[UpdateCheckResult](t, "update.check", env)
	if got.State != "update_available" || got.Reason != "verified" || got.SignatureStatus != "verified" {
		t.Fatalf("unexpected update result: %+v", got)
	}
	wantURL := "https://github.com/peerpolis/peerpolis-music/releases/tag/v0.99.0"
	if got.DownloadPageURL != wantURL {
		t.Fatalf("download URL = %q, want %q", got.DownloadPageURL, wantURL)
	}
	if source.manifestCalls != 1 || source.signatureCalls != 1 {
		t.Fatalf("expected one manifest + one signature fetch, got %d/%d", source.manifestCalls, source.signatureCalls)
	}
	after := snapshotFiles(t, base)
	if diff := newFiles(before, after); len(diff) != 0 {
		t.Fatalf("update.check wrote files: %v", diff)
	}
	if strings.Contains(string(env.Data), "install") || strings.Contains(string(env.Data), "artifact") {
		t.Fatalf("response leaks install/artifact fields: %s", env.Data)
	}
	for _, method := range []string{"update.install", "update.download"} {
		bad := callM68(t, r, method, map[string]any{})
		if bad.OK || !strings.Contains(bad.Error, "unknown method") {
			t.Fatalf("%s must be unknown, got ok=%v err=%q", method, bad.OK, bad.Error)
		}
	}

	// A forced check inside the 30 s window is served from the cache and does
	// not fetch again.
	cached := decodeM68[UpdateCheckResult](t, "update.check", callM68(t, r, "update.check", map[string]any{"channel": "stable", "force": true}))
	if !cached.FromCache || source.manifestCalls != 1 {
		t.Fatalf("expected cached result without a second fetch, got from_cache=%v calls=%d", cached.FromCache, source.manifestCalls)
	}
}

func TestM68UpdateManifestSignatureStates(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	stable := m68Release("0.99.0", "stable", false)

	cases := []struct {
		name        string
		channel     string
		manifest    []byte
		signature   []byte
		keys        map[string]ed25519.PublicKey
		manifestErr error
		wantState   string
		wantReason  string
		wantSig     string
	}{
		{
			name: "valid", channel: "stable",
			manifest:  m68Manifest(t, "stable", "k1", []updateRelease{stable}),
			signature: m68Sign(priv, m68Manifest(t, "stable", "k1", []updateRelease{stable})),
			keys:      map[string]ed25519.PublicKey{"k1": pub}, wantState: "update_available", wantReason: "verified", wantSig: "verified",
		},
		{
			name: "tampered", channel: "stable",
			manifest: m68Manifest(t, "stable", "k1", []updateRelease{stable}),
			signature: func() []byte {
				other := m68Manifest(t, "stable", "k1", []updateRelease{m68Release("1.2.3", "stable", false)})
				return m68Sign(priv, other)
			}(),
			keys: map[string]ed25519.PublicKey{"k1": pub}, wantState: "check_failed", wantReason: "invalid_signature", wantSig: "invalid",
		},
		{
			name: "unsigned", channel: "stable",
			manifest: m68Manifest(t, "stable", "k1", []updateRelease{stable}),
			keys:     map[string]ed25519.PublicKey{"k1": pub}, wantState: "unverified", wantReason: "no_pinned_key", wantSig: "unverified",
		},
		{
			name: "no pinned key", channel: "stable",
			manifest:  m68Manifest(t, "stable", "k1", []updateRelease{stable}),
			signature: m68Sign(priv, m68Manifest(t, "stable", "k1", []updateRelease{stable})),
			keys:      map[string]ed25519.PublicKey{}, wantState: "unverified", wantReason: "no_pinned_key", wantSig: "unverified",
		},
		{
			name: "unknown key id", channel: "stable",
			manifest:  m68Manifest(t, "stable", "k9", []updateRelease{stable}),
			signature: m68Sign(priv, m68Manifest(t, "stable", "k9", []updateRelease{stable})),
			keys:      map[string]ed25519.PublicKey{"k1": pub}, wantState: "unverified", wantReason: "no_pinned_key", wantSig: "unverified",
		},
		{
			name: "rotation", channel: "stable",
			manifest:  m68Manifest(t, "stable", "k2", []updateRelease{stable}),
			signature: m68Sign(priv2, m68Manifest(t, "stable", "k2", []updateRelease{stable})),
			keys:      map[string]ed25519.PublicKey{"k1": pub, "k2": pub2}, wantState: "update_available", wantReason: "verified", wantSig: "verified",
		},
		{
			name: "bad json", channel: "stable", manifest: []byte("{not json"), wantState: "check_failed", wantReason: "invalid_manifest", wantSig: "unverified",
		},
		{
			name: "wrong schema", channel: "stable", manifest: []byte(`{"schema":2,"key_id":"k1","channel":"stable","releases":[]}`),
			wantState: "check_failed", wantReason: "invalid_manifest", wantSig: "unverified",
		},
		{
			name: "duplicate version", channel: "stable",
			manifest: m68Manifest(t, "stable", "k1", []updateRelease{stable, stable}),
			keys:     map[string]ed25519.PublicKey{"k1": pub}, wantState: "check_failed", wantReason: "invalid_manifest", wantSig: "unverified",
		},
		{
			name: "prerelease on stable", channel: "stable",
			manifest: m68Manifest(t, "stable", "k1", []updateRelease{m68Release("0.99.0-rc.1", "stable", true)}),
			keys:     map[string]ed25519.PublicKey{"k1": pub}, wantState: "check_failed", wantReason: "invalid_manifest", wantSig: "unverified",
		},
		{
			name: "beta on stable", channel: "stable",
			manifest: m68Manifest(t, "stable", "k1", []updateRelease{m68Release("0.99.0", "beta", false)}),
			keys:     map[string]ed25519.PublicKey{"k1": pub}, wantState: "check_failed", wantReason: "invalid_manifest", wantSig: "unverified",
		},
		{
			name: "beta prerelease", channel: "beta",
			manifest:  m68Manifest(t, "beta", "k1", []updateRelease{m68Release("0.99.0-rc.2", "beta", true)}),
			signature: m68Sign(priv, m68Manifest(t, "beta", "k1", []updateRelease{m68Release("0.99.0-rc.2", "beta", true)})),
			keys:      map[string]ed25519.PublicKey{"k1": pub}, wantState: "update_available", wantReason: "verified", wantSig: "verified",
		},
		{
			name: "downgrade", channel: "stable",
			manifest:  m68Manifest(t, "stable", "k1", []updateRelease{m68Release("0.0.1", "stable", false)}),
			signature: m68Sign(priv, m68Manifest(t, "stable", "k1", []updateRelease{m68Release("0.0.1", "stable", false)})),
			keys:      map[string]ed25519.PublicKey{"k1": pub}, wantState: "up_to_date", wantReason: "current", wantSig: "verified",
		},
		{
			name: "not published", channel: "stable", manifestErr: errUpdateNotPublished,
			wantState: "check_failed", wantReason: "not_published", wantSig: "unverified",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := startM68Router(t)
			r.desktopNow = m68FixedNow
			r.updateKeys = tc.keys
			r.updateSource = &fakeUpdateSource{manifest: tc.manifest, signature: tc.signature, manifestErr: tc.manifestErr}
			got := decodeM68[UpdateCheckResult](t, "update.check", callM68(t, r, "update.check", map[string]any{"channel": tc.channel, "force": true}))
			if got.State != tc.wantState || got.Reason != tc.wantReason {
				t.Fatalf("state/reason = %s/%s, want %s/%s (%+v)", got.State, got.Reason, tc.wantState, tc.wantReason, got)
			}
			if tc.wantSig != "" && got.SignatureStatus != tc.wantSig {
				t.Fatalf("signature status = %q, want %q", got.SignatureStatus, tc.wantSig)
			}
			if got.State == "check_failed" && got.DownloadPageURL != "" {
				t.Fatalf("check_failed must not expose a download URL: %+v", got)
			}
		})
	}

	// Oversized manifest and signature are rejected before verification.
	r, _ := startM68Router(t)
	r.desktopNow = m68FixedNow
	r.updateKeys = map[string]ed25519.PublicKey{"k1": pub}
	r.updateSource = &fakeUpdateSource{manifest: make([]byte, updateManifestMaxBytes+1)}
	got := decodeM68[UpdateCheckResult](t, "update.check", callM68(t, r, "update.check", map[string]any{"channel": "stable", "force": true}))
	if got.Reason != "invalid_manifest" {
		t.Fatalf("oversized manifest reason = %q", got.Reason)
	}
}

func TestM68UpdateNoUserIdentifiers(t *testing.T) {
	t.Parallel()
	var gotUA, gotRawQuery string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotRawQuery = r.URL.RawQuery
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/large":
			_, _ = w.Write(make([]byte, 64))
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	source := &httpsUpdateSource{client: srv.Client()}
	body, err := source.fetch(context.Background(), srv.URL+"/manifest", 1024)
	if err != nil || string(body) != "ok" {
		t.Fatalf("fetch: %v body=%q", err, body)
	}
	wantUA := metadata.DefaultUserAgent(version.Release())
	if gotUA != wantUA {
		t.Fatalf("User-Agent = %q, want %q", gotUA, wantUA)
	}
	if gotRawQuery != "" {
		t.Fatalf("update request must not carry query parameters, got %q", gotRawQuery)
	}
	if _, err := source.fetch(context.Background(), srv.URL+"/large", 8); !errors.Is(err, errUpdateResponseTooLarge) {
		t.Fatalf("oversized body error = %v", err)
	}
	if _, err := source.fetch(context.Background(), srv.URL+"/missing", 1024); !errors.Is(err, errUpdateNotPublished) {
		t.Fatalf("404 error = %v", err)
	}
	if _, err := source.fetch(context.Background(), "http://example.com/manifest", 1024); !errors.Is(err, errUpdateUnsafeRedirect) {
		t.Fatalf("insecure URL error = %v", err)
	}
	// Redirect policy: https + GitHub hosts only, at most three hops.
	policy := newHTTPSUpdateSource().client.CheckRedirect
	if err := policy(&http.Request{URL: mustURL(t, "http://github.com/x")}, []*http.Request{{}}); !errors.Is(err, errUpdateUnsafeRedirect) {
		t.Fatalf("http redirect accepted: %v", err)
	}
	if err := policy(&http.Request{URL: mustURL(t, "https://evil.example/x")}, []*http.Request{{}}); !errors.Is(err, errUpdateUnsafeRedirect) {
		t.Fatalf("foreign redirect accepted: %v", err)
	}
	if err := policy(&http.Request{URL: mustURL(t, "https://objects.githubusercontent.com/x")}, []*http.Request{{}}); err != nil {
		t.Fatalf("githubusercontent redirect rejected: %v", err)
	}
	if err := policy(&http.Request{URL: mustURL(t, "https://github.com/x")}, []*http.Request{{}, {}, {}}); !errors.Is(err, errUpdateUnsafeRedirect) {
		t.Fatalf("redirect chain longer than 3 accepted: %v", err)
	}
}

func TestM68UpdateVersionComparison(t *testing.T) {
	t.Parallel()
	ordered := []string{"0.9.0", "0.10.0", "0.10.1-rc.1", "0.10.1-rc.2", "0.10.1"}
	for i := 1; i < len(ordered); i++ {
		a, err := parseUpdateSemver(ordered[i-1])
		if err != nil {
			t.Fatal(err)
		}
		b, err := parseUpdateSemver(ordered[i])
		if err != nil {
			t.Fatal(err)
		}
		if compareUpdateSemver(a, b) >= 0 {
			t.Fatalf("%s must sort before %s", ordered[i-1], ordered[i])
		}
	}
	if a, _ := parseUpdateSemver("1.2.3+build.9"); a.major != 1 || a.minor != 2 || a.patch != 3 {
		t.Fatalf("build metadata not ignored: %+v", a)
	}
	for _, bad := range []string{"", "1", "1.2", "1.2.03", "1.2.3.4", "1.2.1000", "1.2.3-"} {
		if _, err := parseUpdateSemver(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestM68UpdateSigningRoundTrip(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := m68Manifest(t, "stable", "roundtrip", []updateRelease{m68Release("9.9.9", "stable", false)})
	raw := m68Sign(priv, manifest)
	sig, err := decodeUpdateSignature(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(pub, manifest, sig) {
		t.Fatal("valid signature did not verify")
	}
	tampered := append([]byte(nil), manifest...)
	tampered[len(tampered)-1] ^= 0xff
	if ed25519.Verify(pub, tampered, sig) {
		t.Fatal("tampered manifest verified")
	}
	if _, err := decodeUpdateSignature([]byte("not base64")); err == nil {
		t.Fatal("invalid base64 accepted")
	}
	if _, err := decodeUpdateSignature([]byte(base64.StdEncoding.EncodeToString([]byte("short")))); err == nil {
		t.Fatal("short signature accepted")
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func snapshotFiles(t *testing.T, root string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			out[path] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

func newFiles(before, after map[string]bool) []string {
	var diff []string
	for path := range after {
		if !before[path] {
			diff = append(diff, path)
		}
	}
	return diff
}

func TestM68ReleaseKeyIsPinned(t *testing.T) {
	t.Parallel()
	raw, err := base64.StdEncoding.DecodeString(updateReleasePublicKeyB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		t.Fatalf("pinned release key is not a 32-byte Ed25519 key: %v", err)
	}
	if len(releaseUpdateKeys) != 1 {
		t.Fatalf("expected exactly one pinned release key, got %d", len(releaseUpdateKeys))
	}
	pinned, ok := releaseUpdateKeys[updateReleaseKeyID]
	if !ok || !pinned.Equal(ed25519.PublicKey(raw)) {
		t.Fatal("pinned release key does not match updateReleasePublicKeyB64")
	}

	// The production map (not a test override) is authoritative when Router.updateKeys
	// is nil: a manifest naming the pinned key but signed by another key is invalid.
	r, _ := startM68Router(t)
	r.desktopNow = m68FixedNow
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := m68Manifest(t, "stable", updateReleaseKeyID, []updateRelease{m68Release("0.99.0", "stable", false)})
	r.updateSource = &fakeUpdateSource{manifest: manifest, signature: m68Sign(wrongPriv, manifest)}
	got := decodeM68[UpdateCheckResult](t, "update.check", callM68(t, r, "update.check", map[string]any{"channel": "stable", "force": true}))
	if got.State != "check_failed" || got.Reason != "invalid_signature" {
		t.Fatalf("wrong-key signature state = %s/%s, want check_failed/invalid_signature", got.State, got.Reason)
	}
	if got.SignatureStatus != "invalid" || got.DownloadPageURL != "" {
		t.Fatalf("wrong-key signature leaked a download link: %+v", got)
	}

	// Without a signature the pinned key must not be guessed as verified. Use a
	// fresh router so the previous failure is not served from the update cache.
	r2, _ := startM68Router(t)
	r2.desktopNow = m68FixedNow
	r2.updateSource = &fakeUpdateSource{manifest: manifest}
	got = decodeM68[UpdateCheckResult](t, "update.check", callM68(t, r2, "update.check", map[string]any{"channel": "stable", "force": true}))
	if got.State != "unverified" || got.SignatureStatus != "unverified" {
		t.Fatalf("unsigned manifest state = %s/%s, want unverified/unverified", got.State, got.SignatureStatus)
	}
}
