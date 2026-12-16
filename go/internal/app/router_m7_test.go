package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

func TestRouterMilestone7AllCommandsAndSecretRedaction(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// Capture router logs to verify zero raw secrets ever leak into logs.
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Mock ListenBrainz & Last.fm HTTP servers for scrobble + radio tests.
	lbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/1/submit-listens":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case r.URL.Path == "/similar-artists/json":
			_, _ = w.Write([]byte(`[{"artist_mbid":"art-sim-1","name":"Justice","score":900,"reference_mbid":"art-seed-1"}]`))
		case r.URL.Path == "/similar-recordings/json":
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-r1b","recording_name":"Aerodynamic","artist_credit_name":"Daft Punk","release_name":"Discovery","score":850,"reference_mbid":"rec-seed"}]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/art-seed-1"):
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-r1","recording_name":"Digital Love","artist_name":"Daft Punk","length":300000}]`))
		case strings.HasPrefix(r.URL.Path, "/1/popularity/top-recordings-for-artist/art-sim-1"):
			_, _ = w.Write([]byte(`[{"recording_mbid":"rec-r2","recording_name":"Genesis","artist_name":"Justice","length":234000}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer lbSrv.Close()

	lfmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = r.ParseForm()
		switch r.FormValue("method") {
		case "auth.getToken":
			_, _ = w.Write([]byte(`{"token":"0123456789abcdef0123456789abcdef"}`))
		case "auth.getSession":
			_, _ = w.Write([]byte(`{"session":{"name":"tester","key":"fedcba9876543210fedcba9876543210"}}`))
		default:
			_, _ = w.Write([]byte(`{"scrobbles":{"@attr":{"accepted":1}}}`))
		}
	}))
	defer lfmSrv.Close()

	// UI M79: the application credential is provisioned by the operator, never
	// committed or typed by the user. A 0600 file next to settings.json is the
	// self-hosted path; release builds inject the same values at link time.
	configDir := filepath.Join(tmp, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	credentialPath := filepath.Join(configDir, "scrobble-app-credential.json")
	if err := os.WriteFile(credentialPath, []byte(`{"api_key":"0123456789abcdef0123456789abcdef","api_secret":"fedcba9876543210fedcba9876543210"}`), 0o600); err != nil {
		t.Fatalf("write operator credential: %v", err)
	}

	router := NewRouter(Config{
		LogLevel:      "debug",
		ConfigDir:     configDir,
		CacheDir:      filepath.Join(tmp, "cache"),
		DataDir:       filepath.Join(tmp, "data"),
		PluginsDir:    filepath.Join(tmp, "plugins"),
		OfflineMode:   true,
		DisableDaemon: true,
		// Never touch the developer's real OS keyring from a test.
		SecretStore: secretstore.NewMemory(),
		Endpoints: metadata.Endpoints{
			ListenBrainz: lbSrv.URL,
			LastFM:       lfmSrv.URL,
		},
	}, nil)
	router.logger = logger

	if _, err := router.Start(ctx); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer router.Stop()

	mustCall := func(method string, payload any) map[string]any {
		t.Helper()
		var rawReq []byte
		if payload != nil {
			var err error
			rawReq, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal %s: %v", method, err)
			}
		}
		rawResp := router.Call(ctx, method, rawReq)
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(rawResp, &env); err != nil || !env.OK {
			t.Fatalf("%s failed: %s", method, string(rawResp))
		}
		return env.Data
	}

	// 1. Extended settings.update with sensitive tokens -> must persist cleanly and NEVER log raw tokens.
	secretLB := "SUPER-SECRET-LB-TOKEN-999"
	secretLFM := "SUPER-SECRET-LFM-SECRET-888"
	secretAcoustID := "SUPER-SECRET-ACOUSTID-777"

	updData := mustCall("settings.update", map[string]any{
		"network": map[string]any{
			"wifi_quality_profile":        "lossless",
			"metered_quality_profile":     "balanced",
			"wifi_only_tier0_sync":        true,
			"wifi_only_proactive_seeding": true,
			"charging_only_sync":          false,
			"offline_mode_forced":         false,
		},
		"acoustid": map[string]any{
			"api_key": secretAcoustID,
		},
		"scrobble": map[string]any{
			"listenbrainz_enabled": true,
			"listenbrainz_token":   secretLB,
			"lastfm_enabled":       true,
			"lastfm_api_key":       "lfm-key-123",
			"lastfm_api_secret":    secretLFM,
			"lastfm_session_key":   "lfm-sk-456",
		},
	})
	if updData["network"] == nil || updData["acoustid"] == nil || updData["scrobble"] == nil {
		t.Fatalf("settings.update missing M7 sections: %+v", updData)
	}

	// UI M79: scrobbling credentials cannot be written through settings.update, and
	// they never appear in the settings payload (the ABI used to carry them).
	getData := mustCall("settings.get", nil)
	rawGet, _ := json.Marshal(getData)
	var loaded config.Settings
	_ = json.Unmarshal(rawGet, &loaded)
	redacted := loaded.RedactedForLog()
	if redacted.AcoustID.APIKey == secretAcoustID {
		t.Fatalf("Settings.RedactedForLog failed to redact the AcoustID key: %+v", redacted)
	}
	scrobbleView, _ := getData["scrobble"].(map[string]any)
	if scrobbleView == nil {
		t.Fatalf("settings payload must keep the scrobble section: %s", string(rawGet))
	}
	for _, keyName := range []string{"lastfm_api_secret", "lastfm_session_key", "listenbrainz_token", "lastfm_api_key"} {
		if _, found := scrobbleView[keyName]; found {
			t.Fatalf("scrobble settings payload must not contain %q: %s", keyName, string(rawGet))
		}
	}
	logsStr := logBuf.String()
	for _, secret := range []string{secretLB, secretLFM, secretAcoustID} {
		if strings.Contains(logsStr, secret) {
			t.Fatalf("CRITICAL: secret %q leaked into router logs:\n%s", secret, logsStr)
		}
	}

	// Nothing is configured until the user authorizes: the status is honest.
	statusBefore := mustCall("scrobble.status", nil)
	if statusBefore["lastfm_configured"] != false || statusBefore["listenbrainz_configured"] != false {
		t.Fatalf("expected no provider configured before authorization: %+v", statusBefore)
	}
	lastFMView, _ := statusBefore["lastfm"].(map[string]any)
	if lastFMView == nil || lastFMView["state"] == "" {
		t.Fatalf("scrobble.status must expose the Last.fm state: %+v", statusBefore)
	}

	// UI M79: opt into the local secret file (no OS keyring in the test sandbox),
	// store the ListenBrainz user token, and authorize Last.fm once in the browser flow.
	_ = mustCall("settings.update", map[string]any{
		"scrobble": map[string]any{"allow_file_secret_fallback": true},
	})
	setToken := mustCall("scrobble.auth.setToken", map[string]any{
		"provider": "listenbrainz",
		"token":    secretLB,
	})
	if setToken["configured"] != true {
		t.Fatalf("expected ListenBrainz token stored: %+v", setToken)
	}
	beginRes := mustCall("scrobble.auth.begin", map[string]any{"provider": "lastfm"})
	flowID, _ := beginRes["flow_id"].(string)
	if flowID == "" || !strings.HasPrefix(beginRes["auth_url"].(string), "https://www.last.fm/api/auth/") {
		t.Fatalf("unexpected scrobble.auth.begin response: %+v", beginRes)
	}
	completeRes := mustCall("scrobble.auth.complete", map[string]any{"flow_id": flowID})
	if completeRes["state"] != "connected" || completeRes["account"] != "tester" {
		t.Fatalf("expected a connected Last.fm session: %+v", completeRes)
	}

	// The stored session never appears in any settings payload either.
	rawAfterAuth, _ := json.Marshal(mustCall("settings.get", nil))
	if strings.Contains(string(rawAfterAuth), "fedcba9876543210fedcba9876543210") {
		t.Fatalf("session key leaked into settings payload: %s", string(rawAfterAuth))
	}

	// 2. network.state.get & network.state.update & offline.setMode
	netGet := mustCall("network.state.get", nil)
	if netGet["policy"] == nil {
		t.Fatalf("network.state.get missing policy: %+v", netGet)
	}
	isChargingFalse := false
	netUpd := mustCall("network.state.update", map[string]any{
		"connection_type": "metered",
		"is_charging":     isChargingFalse,
	})
	polMap := netUpd["policy"].(map[string]any)
	if polMap["effective_quality_profile"] != "balanced" {
		t.Fatalf("expected metered policy balanced, got %+v", polMap)
	}

	modeRes := mustCall("offline.setMode", map[string]any{"offline_mode_forced": true})
	if modeRes["effective_offline"] != true {
		t.Fatalf("expected effective_offline=true after offline.setMode, got %+v", modeRes)
	}

	// 3. offline.pin (even with no source available records error gracefully), offline.list, offline.stats, offline.unpin
	pinRes := mustCall("offline.pin", map[string]any{
		"scope_type": "track",
		"scope_id":   "rec-pin-1",
		"tracks": []map[string]any{
			{"recording_mbid": "rec-pin-1", "title": "Track One", "artist_name": "Daft Punk"},
		},
	})
	if pinRes["scope_type"] != "track" {
		t.Fatalf("unexpected offline.pin response: %+v", pinRes)
	}
	listRes := mustCall("offline.list", map[string]any{"scope_type": "track"})
	if listRes["pins"] == nil || listRes["stats"] == nil {
		t.Fatalf("unexpected offline.list response: %+v", listRes)
	}
	statsRes := mustCall("offline.stats", nil)
	if statsRes["offline_mode_forced"] != true || statsRes["offline_dir"] == "" {
		t.Fatalf("unexpected offline.stats response: %+v", statsRes)
	}
	unpinRes := mustCall("offline.unpin", map[string]any{"scope_type": "track", "scope_id": "rec-pin-1"})
	if unpinRes["removed_pins"].(float64) < 1 {
		t.Fatalf("expected offline.unpin to remove pin, got %+v", unpinRes)
	}

	// 4. acoustid.status & acoustid.scanFolder
	aidStatus := mustCall("acoustid.status", nil)
	if aidStatus["api_key_configured"] != true {
		t.Fatalf("expected acoustid api_key_configured=true, got %+v", aidStatus)
	}
	scanDir := filepath.Join(tmp, "empty-scan")
	_ = os.MkdirAll(scanDir, 0o755)
	scanRes := mustCall("acoustid.scanFolder", map[string]any{"dir_path": scanDir})
	if scanRes["dir_path"] == "" {
		t.Fatalf("unexpected acoustid.scanFolder response: %+v", scanRes)
	}

	// 5. scrobble.recordPlay (offline -> queued) -> go online -> scrobble.flush -> scrobble.nowPlaying & scrobble.status
	scrobRec := mustCall("scrobble.recordPlay", map[string]any{
		"recording_mbid": "rec-scrob-1",
		"artist_name":    "Daft Punk",
		"title":          "One More Time",
		"album_title":    "Discovery",
		"duration_ms":    320000,
		"played_ms":      200000,
		"listened_at":    1770000000,
	})
	if scrobRec["eligible"] != true || scrobRec["enqueued"].(float64) != 2 {
		t.Fatalf("unexpected scrobble.recordPlay response: %+v", scrobRec)
	}

	// Switch back online to Wi-Fi and flush.
	_ = mustCall("offline.setMode", map[string]any{"offline_mode_forced": false})
	_ = mustCall("network.state.update", map[string]any{"connection_type": "wifi"})

	scrobFlush := mustCall("scrobble.flush", nil)
	if scrobFlush["stats"] == nil {
		t.Fatalf("unexpected scrobble.flush response: %+v", scrobFlush)
	}
	scrobStatus := mustCall("scrobble.status", nil)
	if scrobStatus["listenbrainz_configured"] != true || scrobStatus["lastfm_configured"] != true {
		t.Fatalf("unexpected scrobble.status response: %+v", scrobStatus)
	}
	keyringView, _ := scrobStatus["keyring"].(map[string]any)
	if keyringView == nil || keyringView["backend"] == "" {
		t.Fatalf("scrobble.status must report the secret backend: %+v", scrobStatus)
	}
	_ = mustCall("scrobble.nowPlaying", map[string]any{
		"recording_mbid": "rec-scrob-1",
		"artist_name":    "Daft Punk",
		"title":          "One More Time",
		"duration_ms":    320000,
	})

	// 6. radio.start & radio.nextBatch
	radioStart := mustCall("radio.start", map[string]any{
		"seed_type":   "artist",
		"artist_mbid": "art-seed-1",
		"artist_name": "Daft Punk",
		"count":       2,
	})
	sessionID, _ := radioStart["session_id"].(string)
	if sessionID == "" {
		t.Fatalf("expected non-empty radio session_id, got %+v", radioStart)
	}
	radioNext := mustCall("radio.nextBatch", map[string]any{
		"session_id": sessionID,
		"count":      2,
	})
	if radioNext["session_id"] != sessionID {
		t.Fatalf("unexpected radio.nextBatch response: %+v", radioNext)
	}

	// 7. Record local history & query stats.summary
	_ = mustCall("library.history.record", map[string]any{
		"recording_mbid": "rec-stat-1",
		"title":          "Aerodynamic",
		"artist_mbid":    "art-seed-1",
		"artist_name":    "Daft Punk",
		"album_mbid":     "alb-disc",
		"album_title":    "Discovery",
		"duration_ms":    210000,
	})
	statsSum := mustCall("stats.summary", map[string]any{"period": library.StatsPeriod30D})
	if statsSum["total_plays"].(float64) < 1 || statsSum["unique_artists"].(float64) < 1 {
		t.Fatalf("unexpected stats.summary response: %+v", statsSum)
	}
}
