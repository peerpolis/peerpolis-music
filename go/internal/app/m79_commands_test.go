package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

type m79Router struct {
	router *Router
	store  *secretstore.Memory
	tmp    string
}

func newM79Router(t *testing.T, seedSettings string) *m79Router {
	t.Helper()
	tmp := t.TempDir()
	configDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	if seedSettings != "" {
		if err := os.WriteFile(filepath.Join(configDir, "settings.json"), []byte(seedSettings), 0o600); err != nil {
			t.Fatalf("seed settings: %v", err)
		}
	}
	mem := secretstore.NewMemory()
	router := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     configDir,
		CacheDir:      filepath.Join(tmp, "cache"),
		DataDir:       filepath.Join(tmp, "data"),
		PluginsDir:    filepath.Join(tmp, "plugins"),
		OfflineMode:   true,
		DisableDaemon: true,
		SecretStore:   mem,
	}, nil)
	ctx := context.Background()
	if _, err := router.Start(ctx); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	t.Cleanup(router.Stop)
	return &m79Router{router: router, store: mem, tmp: tmp}
}

func (h *m79Router) call(t *testing.T, method string, payload any) (map[string]any, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", method, err)
		}
		raw = encoded
	}
	resp := h.router.Call(context.Background(), method, raw)
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Code  string         `json:"code"`
		Error string         `json:"error"`
	}
	if err := json.Unmarshal(resp, &env); err != nil {
		t.Fatalf("%s: decode %s: %v", method, string(resp), err)
	}
	if !env.OK {
		return nil, env.Code
	}
	return env.Data, ""
}

func (h *m79Router) mustCall(t *testing.T, method string, payload any) map[string]any {
	t.Helper()
	data, code := h.call(t, method, payload)
	if data == nil {
		t.Fatalf("%s failed with code %q", method, code)
	}
	return data
}

func TestM79ScrobbleAuthCommandsWithoutCredential(t *testing.T) {
	h := newM79Router(t, "")

	// 1. The status is honest about a build that has no application credential.
	status := h.mustCall(t, "scrobble.status", nil)
	lastFM, _ := status["lastfm"].(map[string]any)
	if lastFM == nil {
		t.Fatalf("scrobble.status missing lastfm view: %+v", status)
	}
	if lastFM["state"] != "credential_missing" {
		t.Fatalf("expected credential_missing, got %+v", lastFM)
	}
	credential, _ := lastFM["credential"].(map[string]any)
	if credential == nil || credential["source"] != "none" || credential["state"] != "missing" {
		t.Fatalf("unexpected credential view: %+v", credential)
	}
	keyring, _ := status["keyring"].(map[string]any)
	if keyring == nil || keyring["backend"] == "" {
		t.Fatalf("unexpected keyring view: %+v", status)
	}

	// 2. Begin refuses before doing any network call and says why.
	if data, code := h.call(t, "scrobble.auth.begin", map[string]any{"provider": "lastfm"}); data != nil || code != codeScrobbleAppCredentialMissing {
		t.Fatalf("expected %s, got data=%v code=%q", codeScrobbleAppCredentialMissing, data, code)
	}

	// 3. An unsupported provider is rejected, not silently treated as Last.fm.
	if _, code := h.call(t, "scrobble.auth.begin", map[string]any{"provider": "myspace"}); code != codeScrobbleProviderUnsupported {
		t.Fatalf("expected %s, got %q", codeScrobbleProviderUnsupported, code)
	}

	// 4. A malformed ListenBrainz token is rejected.
	if _, code := h.call(t, "scrobble.auth.setToken", map[string]any{"provider": "listenbrainz", "token": "bad token!"}); code != "invalid_argument" {
		t.Fatalf("expected invalid_argument for a malformed token, got %q", code)
	}

	// 5. A valid token is stored and the provider becomes configured.
	set := h.mustCall(t, "scrobble.auth.setToken", map[string]any{
		"provider": "listenbrainz",
		"token":    "9f2c1f5e-3b44-4f0e-8f8a-1c2d3e4f5a6b",
	})
	if set["configured"] != true || set["token_hint"] == "" {
		t.Fatalf("unexpected setToken response: %+v", set)
	}
	status = h.mustCall(t, "scrobble.status", nil)
	if status["listenbrainz_configured"] != true {
		t.Fatalf("expected listenbrainz_configured, got %+v", status)
	}
	if _, err := h.store.Get(context.Background(), secretstore.KeyListenBrainzToken); err != nil {
		t.Fatalf("token must live in the secret store: %v", err)
	}

	// The token never reaches the settings payload or the settings file.
	settingsPayload := h.mustCall(t, "settings.get", nil)
	encoded, _ := json.Marshal(settingsPayload)
	if strings.Contains(string(encoded), "9f2c1f5e-3b44-4f0e-8f8a-1c2d3e4f5a6b") {
		t.Fatalf("token leaked into settings payload: %s", string(encoded))
	}
	settingsBytes, err := os.ReadFile(filepath.Join(h.tmp, "config", "settings.json"))
	if err != nil {
		t.Fatalf("read settings file: %v", err)
	}
	if strings.Contains(string(settingsBytes), "9f2c1f5e-3b44-4f0e-8f8a-1c2d3e4f5a6b") {
		t.Fatalf("token leaked into settings.json: %s", string(settingsBytes))
	}

	// 6. Purging an empty queue is a no-op, not an error.
	if purge := h.mustCall(t, "scrobble.queue.purge", map[string]any{}); purge["purged"].(float64) != 0 {
		t.Fatalf("unexpected purge result: %+v", purge)
	}

	// 7. Disconnect forgets the token and reports that only Last.fm can revoke.
	disc := h.mustCall(t, "scrobble.auth.disconnect", map[string]any{"provider": "listenbrainz"})
	if disc["disconnected"] != true {
		t.Fatalf("unexpected disconnect result: %+v", disc)
	}
	if _, err := h.store.Get(context.Background(), secretstore.KeyListenBrainzToken); err == nil {
		t.Fatalf("disconnect must delete the ListenBrainz token")
	}
	if status = h.mustCall(t, "scrobble.status", nil); status["listenbrainz_configured"] != false {
		t.Fatalf("expected listenbrainz_configured=false after disconnect: %+v", status)
	}

	// 8. An unknown flow is a normal polling race, not an error.
	complete := h.mustCall(t, "scrobble.auth.complete", map[string]any{"flow_id": "f_does_not_exist"})
	if complete["state"] != "none" {
		t.Fatalf("expected state=none for an unknown flow, got %+v", complete)
	}

	// 9. The diagnostics bundle exposes state without a credential value.
	preview := h.mustCall(t, "diagnostics.bundle.preview", map[string]any{})
	raw, _ := json.Marshal(preview)
	for _, secret := range []string{"9f2c1f5e-3b44-4f0e-8f8a-1c2d3e4f5a6b"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("diagnostics bundle leaked %q", secret)
		}
	}
}

func TestM79LegacySecretsMigratedAndScrubbed(t *testing.T) {
	const (
		legacySession = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		legacyLB      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	seed := `{
	  "scrobble": {
	    "listenbrainz_enabled": true,
	    "listenbrainz_token": "` + legacyLB + `",
	    "lastfm_enabled": true,
	    "lastfm_session_key": "` + legacySession + `"
	  }
	}`
	h := newM79Router(t, seed)
	ctx := context.Background()

	// 1. The legacy credentials are migrated into the secret store.
	if _, err := h.store.Get(ctx, secretstore.KeyLastFMSession); err != nil {
		t.Fatalf("legacy Last.fm session was not migrated: %v", err)
	}
	if _, err := h.store.Get(ctx, secretstore.KeyListenBrainzToken); err != nil {
		t.Fatalf("legacy ListenBrainz token was not migrated: %v", err)
	}

	// 2. settings.json is rewritten without them and the toggles survive.
	settingsBytes, err := os.ReadFile(filepath.Join(h.tmp, "config", "settings.json"))
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	for _, secret := range []string{legacySession, legacyLB} {
		if strings.Contains(string(settingsBytes), secret) {
			t.Fatalf("legacy secret %q survived in settings.json: %s", secret, string(settingsBytes))
		}
	}
	for _, keyName := range []string{"lastfm_session_key", "listenbrainz_token"} {
		if strings.Contains(string(settingsBytes), keyName) {
			t.Fatalf("legacy field %q survived in settings.json: %s", keyName, string(settingsBytes))
		}
	}
	status := h.mustCall(t, "scrobble.status", nil)
	if status["lastfm_configured"] != true || status["listenbrainz_configured"] != true {
		t.Fatalf("migration must keep both providers configured: %+v", status)
	}
	if status["lastfm_enabled"] != true || status["listenbrainz_enabled"] != true {
		t.Fatalf("migration must keep the enable toggles: %+v", status)
	}
	lastFM, _ := status["lastfm"].(map[string]any)
	if lastFM["state"] != "connected" {
		t.Fatalf("expected a connected Last.fm state after migration, got %+v", lastFM)
	}

	// 3. Disconnecting Last.fm keeps the ListenBrainz token and the queue.
	if data, code := h.call(t, "scrobble.auth.disconnect", map[string]any{"provider": "lastfm"}); data == nil {
		t.Fatalf("disconnect lastfm failed: %s", code)
	}
	if _, err := h.store.Get(ctx, secretstore.KeyLastFMSession); err == nil {
		t.Fatalf("Last.fm session must be deleted")
	}
	if _, err := h.store.Get(ctx, secretstore.KeyListenBrainzToken); err != nil {
		t.Fatalf("ListenBrainz token must survive a Last.fm disconnect: %v", err)
	}
}
