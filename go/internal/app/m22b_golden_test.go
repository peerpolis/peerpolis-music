package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

const m22bFixtureDirName = "m22b"

func m22bRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func m22bFixtureDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(m22bRepoRoot(t), "ui", "tests", "fixtures", m22bFixtureDirName)
}

func m22bTracks() []metadata.TrackMeta {
	return []metadata.TrackMeta{
		{RecordingMBID: "rec-1", Title: "One More Time", ArtistName: "Daft Punk", AlbumTitle: "Discovery", DurationMS: 320000},
		{RecordingMBID: "rec-2", Title: "Aerodynamic", ArtistName: "Daft Punk", AlbumTitle: "Discovery", DurationMS: 212000},
		{RecordingMBID: "rec-3", Title: "Digital Love", ArtistName: "Daft Punk", AlbumTitle: "Discovery", DurationMS: 301000},
	}
}

func m22bTrackPayloads() []map[string]any {
	out := make([]map[string]any, 0, 3)
	for _, tr := range m22bTracks() {
		out = append(out, map[string]any{
			"recording_mbid": tr.RecordingMBID,
			"title":          tr.Title,
			"artist_name":    tr.ArtistName,
			"album_title":    tr.AlbumTitle,
			"duration_ms":    tr.DurationMS,
		})
	}
	return out
}

func m22bReadySources() []resolvers.AlbumSource {
	return []resolvers.AlbumSource{
		{
			SourceID: "src_local", ReleaseTitle: "Discovery (Local FLAC)", Tier: 1,
			AvailabilityTier: "local", Visibility: "LOCAL", Codec: "FLAC", Quality: "lossless",
			SizeBytes: 480000000, Seeders: 0, MatchedTracks: 3, TotalTracks: 3,
			Percent: 100, CoverageComplete: true, Downloadable: true,
			TrackCandidates: map[string]resolvers.StreamCandidate{},
		},
		{
			SourceID: "src_group", ReleaseTitle: "Discovery (Group FLAC)", Tier: 2,
			AvailabilityTier: "private_group", Visibility: "HYBRID_RECIPROCAL",
			GroupID: "grp-1", GroupName: "Friends", Codec: "FLAC", Quality: "lossless",
			SizeBytes: 512000000, Seeders: 4, MatchedTracks: 2, TotalTracks: 3,
			Percent: 66, CoverageComplete: false,
			UnmatchedCount: 1, Unmatched: []resolvers.UnmatchedTrack{{TrackKey: "rec-3", Title: "Digital Love", Reason: "not_in_release"}},
			Downloadable: true, TrackCandidates: map[string]resolvers.StreamCandidate{},
		},
		{
			SourceID: "src_ext", ReleaseTitle: "Discovery (2001) [FLAC]", Tier: 4,
			AvailabilityTier: "external", Visibility: "PUBLIC_OPEN",
			ProviderID: "addon-1", ProviderKind: "http_addon", ProviderName: "Demo Addon",
			InfoHash: "0123456789abcdef0123456789abcdef01234567", Codec: "FLAC", Quality: "lossless",
			SizeBytes: 640000000, Seeders: 42, MatchedTracks: 3, TotalTracks: 3,
			Percent: 100, CoverageComplete: true, Downloadable: true,
			DebridStatus: "cached", DebridProviderID: "realdebrid", DebridProvider: "Real-Debrid",
			TrackCandidates: map[string]resolvers.StreamCandidate{},
		},
	}
}

func m22bSeedResolveCache(t *testing.T, r *Router, includeExternal bool, res resolvers.AlbumSourcesResult, trackCount int) {
	t.Helper()
	albumKey := albumKeyFor("alb-ready", "Daft Punk", "Discovery")
	cacheKey := albumSourcesResultCacheKey(albumKey, includeExternal, trackCount)
	r.sourceSessions.PutCached(cacheKey, res)
}

func m22bSetAskMode(t *testing.T, r *Router) {
	t.Helper()
	if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
		s.Playback.ExternalFallbackMode = config.ExternalFallbackAsk
		return nil
	}); err != nil {
		t.Fatalf("set ask mode: %v", err)
	}
}

// normalizeM22bFixture masks volatile response fields so golden files stay
// deterministic while retaining the real handler shape.
func normalizeM22bFixture(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	out, ok := data["data"].(map[string]any)
	if !ok {
		return data // error envelope: keep code/error as-is
	}
	out["session_id"] = "golden-session"
	out["client_token"] = "golden-token"
	out["expires_at_unix_ms"] = float64(1770000000000)
	out["expires_in_ms"] = float64(1800000)
	out["server_time_ms"] = float64(1769998200000)
	return data
}

func m22bCallEnvelope(t *testing.T, r *Router, payload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	env := r.Call(context.Background(), "album.sources.resolve", raw)
	var out map[string]any
	if err := json.Unmarshal(env, &out); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, env)
	}
	return normalizeM22bFixture(t, out)
}

func m22bResolvePayload(includeExternal *bool) map[string]any {
	payload := map[string]any{
		"album_mbid":        "alb-ready",
		"album_title":       "Discovery",
		"artist_name":       "Daft Punk",
		"client_token":      "tok-golden",
		"album_track_count": 3,
		"tracks":            m22bTrackPayloads(),
	}
	if includeExternal != nil {
		payload["include_external"] = *includeExternal
	}
	return payload
}

// m22bGenerateFixtures builds every committed fixture from the real handler.
func m22bGenerateFixtures(t *testing.T) map[string]map[string]any {
	t.Helper()
	fixtures := map[string]map[string]any{}

	// 3 mixed-tier sources, ready.
	r, _ := startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	if _, err := r.settingsStore.Mutate(func(s *config.Settings) error {
		s.Debrid.Enabled = true
		return nil
	}); err != nil {
		t.Fatalf("enable debrid: %v", err)
	}
	res := resolvers.AlbumSourcesResult{
		Sources:               m22bReadySources(),
		TierMix:               map[string]int{"1": 1, "2": 1, "4": 1},
		ProviderQueries:       3,
		ExternalProviderCount: 2,
		DebridProviderCount:   1,
		Warnings:              []string{"One release could not be inspected; coverage may be incomplete."},
	}
	m22bSeedResolveCache(t, r, true, res, 3)
	include := true
	fixtures["resolve_ready_mixed.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(&include))

	// Ask mode, external not requested, providers configured.
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	m22bSetAskMode(t, r)
	m22bSeedResolveCache(t, r, false, resolvers.AlbumSourcesResult{ExternalProviderCount: 2}, 3)
	fixtures["resolve_empty_ask.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(nil))

	// Auto mode, no enabled providers.
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	m22bSeedResolveCache(t, r, true, resolvers.AlbumSourcesResult{ExternalProviderCount: 0}, 3)
	fixtures["resolve_empty_no_providers.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(&include))

	// External providers queried but all failed.
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	m22bSeedResolveCache(t, r, true, resolvers.AlbumSourcesResult{
		ExternalProviderCount: 2,
		ProviderQueries:       2,
		ProviderErrors: []resolvers.ProviderError{{
			ProviderID: "addon-1", ProviderKind: "http_addon", ProviderName: "Demo Addon",
			Error: "Provider request failed.",
		}},
	}, 3)
	fixtures["resolve_empty_provider_error.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(&include))

	// Provider/inspect budget exhausted.
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	m22bSeedResolveCache(t, r, true, resolvers.AlbumSourcesResult{
		ExternalProviderCount: 2,
		ProviderQueries:       8,
		InspectCalls:          8,
	}, 3)
	fixtures["resolve_empty_budget.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(&include))

	// Daemon offline.
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return false }
	m22bSeedResolveCache(t, r, true, resolvers.AlbumSourcesResult{ExternalProviderCount: 2}, 3)
	fixtures["resolve_empty_daemon_offline.json"] = m22bCallEnvelope(t, r, m22bResolvePayload(&include))

	// Expired source session at download start (offline.pin error envelope).
	r, _ = startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	tracks := m22bTracks()
	sess, err := r.sourceSessions.Create("alb-ready", "alb-ready", "tok-golden", tracks, resolvers.AlbumSourcesResult{
		Sources: m22bReadySources(),
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	r.sourceSessions.WithClock(func() time.Time { return time.Now().UTC().Add(31 * time.Minute) })
	pinPayload := map[string]any{
		"scope_type":        "album",
		"scope_id":          "alb-ready",
		"album_source_id":   "src_local",
		"source_session_id": sess.ID,
		"tracks":            m22bTrackPayloads(),
	}
	raw, _ := json.Marshal(pinPayload)
	var env map[string]any
	if err := json.Unmarshal(r.Call(context.Background(), "offline.pin", raw), &env); err != nil {
		t.Fatalf("decode pin envelope: %v", err)
	}
	fixtures["pin_source_expired.json"] = env

	return fixtures
}

func TestM22bGoldenFixturesMatchHandler(t *testing.T) {
	fixtures := m22bGenerateFixtures(t)
	dir := m22bFixtureDir(t)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create fixture dir: %v", err)
		}
		for name, payload := range fixtures {
			encoded, err := json.MarshalIndent(payload, "", "  ")
			if err != nil {
				t.Fatalf("marshal %s: %v", name, err)
			}
			encoded = append(encoded, '\n')
			if err := os.WriteFile(filepath.Join(dir, name), encoded, 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		t.Logf("updated %d golden fixtures in %s", len(fixtures), dir)
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read fixture dir (run UPDATE_GOLDEN=1 to generate): %v", err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		seen[entry.Name()] = true
		want, ok := fixtures[entry.Name()]
		if !ok {
			t.Fatalf("fixture %s has no generator; regenerate with UPDATE_GOLDEN=1", entry.Name())
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		var committed map[string]any
		if err := json.Unmarshal(raw, &committed); err != nil {
			t.Fatalf("decode %s: %v", entry.Name(), err)
		}
		if !reflect.DeepEqual(committed, want) {
			t.Fatalf("golden %s drifted from handler output; regenerate with UPDATE_GOLDEN=1", entry.Name())
		}
	}
	for name := range fixtures {
		if !seen[name] {
			t.Fatalf("missing golden fixture %s; regenerate with UPDATE_GOLDEN=1", name)
		}
	}
}

func TestM22bResolveExplanationContract(t *testing.T) {
	r, _ := startM22Router(t)
	r.daemonConnectedFn = func() bool { return true }
	m22bSetAskMode(t, r)
	m22bSeedResolveCache(t, r, false, resolvers.AlbumSourcesResult{ExternalProviderCount: 2}, 3)

	ok, data, msg := m22Call(t, r, "album.sources.resolve", m22bResolvePayload(nil))
	if !ok {
		t.Fatalf("resolve failed: %s", msg)
	}
	if got := data["external_mode"]; got != config.ExternalFallbackAsk {
		t.Fatalf("external_mode=%v want ask", got)
	}
	if got := data["external_included"]; got != false {
		t.Fatalf("external_included=%v want false", got)
	}
	if got := data["external_providers_available"]; got != float64(2) {
		t.Fatalf("external_providers_available=%v want 2", got)
	}
	if got := data["empty_reason"]; got != albumSourcesEmptyExternalDisabledAsk {
		t.Fatalf("empty_reason=%v want external_disabled_ask", got)
	}
	if got, _ := data["empty_explanation"].(string); got == "" {
		t.Fatal("empty_explanation must be non-empty for external_disabled_ask")
	}
}

func TestM22bEmptyReasonPriority(t *testing.T) {
	cases := []struct {
		name string
		in   albumSourcesEmptyInput
		want string
	}{
		{"sources", albumSourcesEmptyInput{SourceCount: 1}, ""},
		{"daemon", albumSourcesEmptyInput{DaemonConnected: false}, albumSourcesEmptyDaemonOffline},
		{"ask_with_providers", albumSourcesEmptyInput{DaemonConnected: true, ExternalMode: config.ExternalFallbackAsk, ExternalProviders: 2}, albumSourcesEmptyExternalDisabledAsk},
		{"ask_no_providers", albumSourcesEmptyInput{DaemonConnected: true, ExternalMode: config.ExternalFallbackAsk, ExternalProviders: 0}, albumSourcesEmptyNoExternalProviders},
		{"auto_not_included", albumSourcesEmptyInput{DaemonConnected: true, ExternalMode: config.ExternalFallbackAuto, ExternalProviders: 2}, albumSourcesEmptyExternalNotRequested},
		{"no_providers", albumSourcesEmptyInput{DaemonConnected: true, ExternalMode: config.ExternalFallbackAuto, ExternalIncluded: true, ExternalProviders: 0}, albumSourcesEmptyNoExternalProviders},
		{"providers_failed", albumSourcesEmptyInput{DaemonConnected: true, ExternalIncluded: true, ExternalProviders: 2, ProviderQueries: 2, ProviderErrorCount: 1}, albumSourcesEmptyAllProvidersFailed},
		{"budget", albumSourcesEmptyInput{DaemonConnected: true, ExternalIncluded: true, ExternalProviders: 2, ProviderQueries: 8, ProviderQueryLimit: 8}, albumSourcesEmptyQueryBudgetExhausted},
		{"no_sources", albumSourcesEmptyInput{DaemonConnected: true, ExternalIncluded: true, ExternalProviders: 2, ProviderQueries: 2}, albumSourcesEmptyNoSourcesFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, explanation := explainEmptyAlbumSources(tc.in)
			if got != tc.want {
				t.Fatalf("reason=%q want %q", got, tc.want)
			}
			if tc.want != "" && explanation == "" {
				t.Fatal("expected non-empty explanation")
			}
		})
	}
}

func TestM22bPinSourceExpiredEnvelope(t *testing.T) {
	fixtures := m22bGenerateFixtures(t)
	env := fixtures["pin_source_expired.json"]
	if ok, _ := env["ok"].(bool); ok {
		t.Fatalf("expected error envelope, got %+v", env)
	}
	if code, _ := env["code"].(string); code != "source_expired" {
		t.Fatalf("code=%v want source_expired", env["code"])
	}
}
