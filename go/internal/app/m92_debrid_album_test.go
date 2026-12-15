package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

// UI Milestone 92: explicit delivery_mode routing on offline.pin, session-
// scoped debrid.cloud.submit, and Real-Debrid's permanently disabled
// instantAvailability endpoint mapped to provider_unsupported without
// revoking the torrent's Debrid eligibility.

func m92PinSpecs() []library.OfflineTrackSpec {
	return []library.OfflineTrackSpec{
		{RecordingMBID: "m92-rec-1", Title: "One", ArtistName: "M92 Artist", AlbumTitle: "Coração Vagabundo"},
		{RecordingMBID: "m92-rec-2", Title: "Two", ArtistName: "M92 Artist", AlbumTitle: "Coração Vagabundo"},
	}
}

func m92SessionTracks() []metadata.TrackMeta {
	specs := m92PinSpecs()
	out := make([]metadata.TrackMeta, 0, len(specs))
	for _, s := range specs {
		out = append(out, metadata.TrackMeta{
			RecordingMBID: s.RecordingMBID, Title: s.Title, ArtistName: s.ArtistName, AlbumTitle: s.AlbumTitle,
		})
	}
	return out
}

func m92TrackCandidate(fileIndex int32, infoHash string) resolvers.StreamCandidate {
	idx := fileIndex
	return resolvers.StreamCandidate{
		CandidateID: "m92-cand-" + infoHash[:4] + "-" + strings.TrimSpace(string(rune('a'+fileIndex))),
		Tier:        resolvers.TierExternal,
		Visibility:  "PUBLIC_OPEN",
		InfoHash:    infoHash,
		FileIndex:   &idx,
		FileName:    "Album/track-" + strings.TrimSpace(string(rune('a'+fileIndex))) + ".flac",
		SizeBytes:   1000,
	}
}

func m92CreateSourceSession(t *testing.T, r *Router, mutate func(src *resolvers.AlbumSource)) *sourceSession {
	t.Helper()
	tracks := m92SessionTracks()
	trackCands := map[string]resolvers.StreamCandidate{}
	specs := m92PinSpecs()
	for i, spec := range specs {
		trackCands[library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)] = m92TrackCandidate(int32(5+i), strings.Repeat("d", 40))
	}
	src := resolvers.AlbumSource{
		SourceID: "src_1", SourceKey: "external:hash:" + strings.Repeat("d", 40),
		ReleaseTitle: "M92 Artist - Coração Vagabundo [FLAC]",
		Tier:         resolvers.TierExternal, Visibility: "PUBLIC_OPEN",
		ProviderKind: resolvers.ProviderKindTorznab, ProviderName: "Indexer",
		InfoHash:     strings.Repeat("d", 40),
		DebridStatus: resolvers.DebridStatusUnknown,
		Delivery:     resolvers.DeliverySwarm,
		TotalTracks:  len(specs), MatchedTracks: len(specs), Percent: 100,
		Downloadable:    true,
		TrackCandidates: trackCands,
	}
	if mutate != nil {
		mutate(&src)
	}
	sess, err := r.sourceSessions.Create(albumKeyFor("alb-92", "", "Coração Vagabundo"), "alb-92", "tok-92", tracks, resolvers.AlbumSourcesResult{
		Sources: []resolvers.AlbumSource{src},
	})
	if err != nil {
		t.Fatalf("create source session: %v", err)
	}
	return sess
}

func m92BuildPlan(t *testing.T, r *Router, sess *sourceSession, deliveryMode string) (*offlinePinPlan, string, error) {
	t.Helper()
	req := OfflinePinRequest{
		ScopeType: "album", ScopeID: "alb-92",
		SourceSessionID: sess.ID, AlbumSourceID: "src_1",
		DeliveryMode: deliveryMode,
	}
	return r.buildOfflinePinPlan(context.Background(), req, m92PinSpecs(), r.resolver, r.offlineMgr, nil)
}

func m92PlanDelivery(plan *offlinePinPlan, spec library.OfflineTrackSpec) string {
	content, ok := plan.Content[canonicalSpecKey(spec)]
	if !ok {
		return ""
	}
	return content.Delivery
}

func TestM92OfflinePinRespectsExplicitDeliveryModeAndSessionDebridSubmit(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	r := h.router

	t.Run("debrid mode forces the debrid handoff even when the check was unsupported", func(t *testing.T) {
		// Real-Debrid shape: the instant check reported nothing usable
		// (unknown / provider_unsupported), yet an explicit Debrid download
		// must route every matched candidate through the Debrid handoff.
		sess := m92CreateSourceSession(t, r, func(src *resolvers.AlbumSource) {
			src.DebridStatus = resolvers.DebridStatusUnavailable
			src.DebridProviderID = "rd-1"
			src.DebridProvider = "Real-Debrid"
		})
		plan, code, err := m92BuildPlan(t, r, sess, "debrid")
		if err != nil || code != "" {
			t.Fatalf("build plan: code=%q err=%v", code, err)
		}
		for _, spec := range m92PinSpecs() {
			if got := m92PlanDelivery(plan, spec); got != resolvers.DeliveryDebrid {
				t.Fatalf("track %q delivery = %q, want %q (forced debrid)", spec.Title, got, resolvers.DeliveryDebrid)
			}
		}
	})

	t.Run("debrid mode without a source provider falls back to the highest-priority provider", func(t *testing.T) {
		_ = saveM19GenericProvider(t, h, m58UnusedProvider(t))
		sess := m92CreateSourceSession(t, r, nil)
		plan, code, err := m92BuildPlan(t, r, sess, "debrid")
		if err != nil || code != "" {
			t.Fatalf("build plan: code=%q err=%v", code, err)
		}
		for _, spec := range m92PinSpecs() {
			if got := m92PlanDelivery(plan, spec); got != resolvers.DeliveryDebrid {
				t.Fatalf("track %q delivery = %q, want %q", spec.Title, got, resolvers.DeliveryDebrid)
			}
		}
	})

	t.Run("torrent mode forces the swarm even when the release is cached", func(t *testing.T) {
		sess := m92CreateSourceSession(t, r, func(src *resolvers.AlbumSource) {
			src.DebridStatus = resolvers.DebridStatusCached
			src.DebridProviderID = "rd-1"
			src.DebridProvider = "Real-Debrid"
		})
		plan, code, err := m92BuildPlan(t, r, sess, "torrent")
		if err != nil || code != "" {
			t.Fatalf("build plan: code=%q err=%v", code, err)
		}
		for _, spec := range m92PinSpecs() {
			if got := m92PlanDelivery(plan, spec); got != resolvers.DeliverySwarm {
				t.Fatalf("track %q delivery = %q, want %q (forced swarm despite cached)", spec.Title, got, resolvers.DeliverySwarm)
			}
		}
		// Control: the same cached session still auto-promotes to Debrid.
		autoPlan, code, err := m92BuildPlan(t, r, sess, "")
		if err != nil || code != "" {
			t.Fatalf("auto plan: code=%q err=%v", code, err)
		}
		for _, spec := range m92PinSpecs() {
			if got := m92PlanDelivery(autoPlan, spec); got != resolvers.DeliveryDebrid {
				t.Fatalf("auto track %q delivery = %q, want %q (existing behavior)", spec.Title, got, resolvers.DeliveryDebrid)
			}
		}
	})

	t.Run("debrid mode rejects cleanly when disabled, v2-only or unknown", func(t *testing.T) {
		if _, err := r.settingsStore.Mutate(func(next *config.Settings) error {
			next.Debrid.Enabled = false
			return nil
		}); err != nil {
			t.Fatalf("disable debrid: %v", err)
		}
		sess := m92CreateSourceSession(t, r, nil)
		if _, code, err := m92BuildPlan(t, r, sess, "debrid"); err == nil || code != "debrid_disabled" {
			t.Fatalf("disabled debrid mode: code=%q err=%v, want debrid_disabled", code, err)
		}
		if _, err := r.settingsStore.Mutate(func(next *config.Settings) error {
			next.Debrid.Enabled = true
			return nil
		}); err != nil {
			t.Fatalf("re-enable debrid: %v", err)
		}

		v2Only := m92CreateSourceSession(t, r, func(src *resolvers.AlbumSource) {
			src.InfoHash = ""
			src.InfoHashV2 = strings.Repeat("e", 64)
		})
		if _, code, err := m92BuildPlan(t, r, v2Only, "debrid"); err == nil || code != "no_v1_hash" {
			t.Fatalf("v2-only debrid mode: code=%q err=%v, want no_v1_hash", code, err)
		}

		if _, code, err := m92BuildPlan(t, r, sess, "carrier-pigeon"); err == nil || code != "invalid_argument" {
			t.Fatalf("unknown mode: code=%q err=%v, want invalid_argument", code, err)
		}
	})

	t.Run("debrid cloud submit resolves the exact scope from the live session", func(t *testing.T) {
		providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
		sess := m92CreateSourceSession(t, r, nil)

		ok, data, errText, code := h.call(t, "debrid.cloud.submit", map[string]any{
			"provider_id": providerID, "info_hash": strings.Repeat("d", 40),
			"album_title": "Coração Vagabundo", "artist_name": "M92 Artist",
			"tracks": []map[string]any{
				{"title": "One", "artist_name": "M92 Artist"},
				{"title": "Two", "artist_name": "M92 Artist"},
			},
			"source_session_id":         sess.ID,
			"album_source_id":           "src_1",
			"auto_download_after_cache": true,
		})
		if !ok {
			t.Fatalf("session-scoped submit: %s (%s)", errText, code)
		}
		if scope, _ := data["scope"].(string); scope != "session" {
			t.Fatalf("scope = %q, want session", scope)
		}
		if count, _ := data["scope_files_count"].(float64); int(count) != 2 {
			t.Fatalf("scope_files_count = %v, want 2", data["scope_files_count"])
		}
		got := m58FileIndexes(m58JobFiles(t, h, data))
		if len(got) != 2 || got[0] != 5 || got[1] != 6 {
			t.Fatalf("job selection = %v, want [5 6]", got)
		}
	})

	t.Run("debrid cloud submit reports expired sessions and unknown sources", func(t *testing.T) {
		providerID := saveM19GenericProvider(t, h, m58UnusedProvider(t))
		sess := m92CreateSourceSession(t, r, nil)

		ok, _, _, code := h.call(t, "debrid.cloud.submit", map[string]any{
			"provider_id": providerID, "info_hash": strings.Repeat("d", 40),
			"tracks":            []map[string]any{{"title": "One", "artist_name": "M92 Artist"}},
			"source_session_id": sess.ID,
			"album_source_id":   "src_missing",
		})
		if ok || code != "scope_unresolved" {
			t.Fatalf("unknown source: ok=%v code=%s, want scope_unresolved", ok, code)
		}

		// Expire the store clock: the session TTL (30 min) lapses.
		r.sourceSessions.WithClock(func() time.Time { return time.Now().UTC().Add(31 * time.Minute) })
		ok, _, _, code = h.call(t, "debrid.cloud.submit", map[string]any{
			"provider_id": providerID, "info_hash": strings.Repeat("d", 40),
			"tracks":            []map[string]any{{"title": "One", "artist_name": "M92 Artist"}},
			"source_session_id": sess.ID,
			"album_source_id":   "src_1",
		})
		if ok || code != "source_expired" {
			t.Fatalf("expired session: ok=%v code=%s, want source_expired", ok, code)
		}
	})
}

func TestM92RealDebridDisabledInstantEndpointMapsToUnsupported(t *testing.T) {
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/torrents/instantAvailability") {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "disabled_endpoint", "error_code": 37})
			return
		}
		// Any other endpoint answers a plain credential-rejection 403.
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "bad_token"})
	}))
	t.Cleanup(srv.Close)

	provider, err := resolvers.NewDebridProvider(resolvers.DebridProviderConfig{
		ID: "rd-92", Kind: "realdebrid", Name: "Real-Debrid", BaseURL: srv.URL, Token: "tok", Priority: 1,
	})
	if err != nil || provider == nil {
		t.Fatalf("new realdebrid provider: %v", err)
	}
	hash := strings.Repeat("a", 40)

	// The first check detects the permanently disabled endpoint.
	if _, err := provider.CheckAvailability(context.Background(), []string{hash}); !errors.Is(err, resolvers.ErrDebridInstantCheckUnsupported) {
		t.Fatalf("first check error = %v, want ErrDebridInstantCheckUnsupported", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("endpoint hits = %d, want exactly 1", atomic.LoadInt32(&hits))
	}

	// Repeated checks short-circuit for the session without more HTTP calls.
	if _, err := provider.CheckAvailability(context.Background(), []string{strings.Repeat("b", 40)}); !errors.Is(err, resolvers.ErrDebridInstantCheckUnsupported) {
		t.Fatalf("second check error = %v, want ErrDebridInstantCheckUnsupported", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("repeated checks must not re-hit the disabled endpoint (hits = %d)", atomic.LoadInt32(&hits))
	}
	if provider.SupportsInstantCheck() {
		t.Fatal("provider must stop advertising instant checks once the endpoint is known disabled")
	}

	// The torrent stays fully eligible for the Debrid download path.
	if !provider.SupportsPerFileLink() {
		t.Fatal("per-file link support must survive the disabled instant check")
	}
	if _, ok := resolvers.DebridCloudProviderFor(provider); !ok {
		t.Fatal("cloud submit must stay available after the disabled instant check")
	}

	// A plain 403 (bad credentials, not a disabled endpoint) is still auth.
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "bad_token"})
	}))
	t.Cleanup(authSrv.Close)
	authProvider, err := resolvers.NewDebridProvider(resolvers.DebridProviderConfig{
		ID: "rd-auth", Kind: "realdebrid", Name: "Real-Debrid", BaseURL: authSrv.URL, Token: "tok", Priority: 2,
	})
	if err != nil || authProvider == nil {
		t.Fatalf("new auth provider: %v", err)
	}
	if _, err := authProvider.CheckAvailability(context.Background(), []string{hash}); !errors.Is(err, resolvers.ErrDebridAuth) {
		t.Fatalf("plain 403 error = %v, want ErrDebridAuth", err)
	}
	if !authProvider.SupportsInstantCheck() {
		t.Fatal("a credentials 403 must not disable instant checks")
	}

	// Album-level mapping: an all-unsupported ledger reports provider_unsupported.
	status, reason := albumDebridFinalStatus(&albumDebridLedger{unsupported: 1}, 1)
	if status != resolvers.DebridStatusUnavailable || reason != "provider_unsupported" {
		t.Fatalf("final status = %q/%q, want unavailable/provider_unsupported", status, reason)
	}
	// Mixed registries: another provider's definitive negative still wins.
	status, reason = albumDebridFinalStatus(&albumDebridLedger{unsupported: 1, negatives: 1}, 2)
	if status != resolvers.DebridStatusNotCached || reason != "all_negative" {
		t.Fatalf("mixed final status = %q/%q, want not_cached/all_negative", status, reason)
	}
	// Once no checkable provider remains, new rows start at provider_unsupported.
	dto := &AlbumSourceDTO{Tier: resolvers.TierExternal, InfoHash: hash, Delivery: resolvers.DeliverySwarm}
	st, stReason := albumDebridInitialState(dto, albumDebridCapability{Enabled: true, Promise: true, HasProviders: true})
	if st != resolvers.DebridStatusUnavailable || stReason != "provider_unsupported" {
		t.Fatalf("initial state = %q/%q, want unavailable/provider_unsupported", st, stReason)
	}
}
