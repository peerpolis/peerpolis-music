package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
)

func TestM94RadioCommandsModeFeedbackAndDegradedFields(t *testing.T) {
	ctx := context.Background()
	cfg := isolatedConfig(t, metadata.Endpoints{})
	cfg.OfflineMode = true
	router := NewRouter(cfg, nil)
	if _, err := router.Start(ctx); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer router.Stop()

	callOK := func(method string, payload any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(payload)
		resp := router.Call(ctx, method, raw)
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(resp, &env); err != nil || !env.OK {
			t.Fatalf("%s failed: %s", method, string(resp))
		}
		return env.Data
	}
	callErr := func(method string, payload any) string {
		t.Helper()
		raw, _ := json.Marshal(payload)
		resp := router.Call(ctx, method, raw)
		var env struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(resp, &env); err != nil || env.OK {
			t.Fatalf("%s expected error, got: %s", method, string(resp))
		}
		return env.Error
	}

	// Default mode balanced, explicit mode focused, degraded fields present offline.
	start := callOK("radio.start", map[string]any{
		"seed_type": "artist", "artist_mbid": "art-seed", "artist_name": "Seed Artist", "count": 4, "mode": "focused",
	})
	sessionID, _ := start["session_id"].(string)
	if sessionID == "" || start["mode"] != "focused" {
		t.Fatalf("radio.start mode/session = %+v", start)
	}
	if _, ok := start["tracks"]; !ok {
		t.Fatalf("radio.start missing tracks array: %+v", start)
	}
	if _, ok := start["providers_used"]; !ok {
		t.Fatalf("radio.start missing providers_used: %+v", start)
	}
	if degraded, _ := start["degraded"].(bool); !degraded {
		t.Fatalf("offline radio.start should report degraded=true: %+v", start)
	}
	if reason, _ := start["degraded_reason"].(string); reason != metadata.RadioDegradedNoSimilarTracks {
		t.Fatalf("degraded_reason = %q, want %q", reason, metadata.RadioDegradedNoSimilarTracks)
	}
	if warning, _ := start["warning"].(string); warning == "" {
		t.Fatalf("offline no-match radio.start must include actionable warning: %+v", start)
	}
	if msg := callErr("radio.start", map[string]any{
		"seed_type": "artist", "artist_name": "Seed Artist", "mode": "bogus",
	}); !strings.Contains(msg, "focused") {
		t.Fatalf("invalid mode error = %q", msg)
	}

	// radio.setMode updates a live session and validates input.
	setMode := callOK("radio.setMode", map[string]any{"session_id": sessionID, "mode": "discovery"})
	if setMode["mode"] != "discovery" || setMode["session_id"] != sessionID {
		t.Fatalf("radio.setMode = %+v", setMode)
	}
	_ = callErr("radio.setMode", map[string]any{"session_id": sessionID, "mode": "bogus"})
	_ = callErr("radio.setMode", map[string]any{"session_id": "radio-missing", "mode": "focused"})

	// radio.feedback mutates in-memory weights and validates actions.
	fb := callOK("radio.feedback", map[string]any{
		"session_id": sessionID, "artist_name": "Seed Artist", "recording_mbid": "rec-1", "action": "skip_early",
	})
	if fb["action"] != "skip_early" {
		t.Fatalf("radio.feedback = %+v", fb)
	}
	if weight, _ := fb["artist_weight"].(float64); weight < 0.49 || weight > 0.51 {
		t.Fatalf("skip_early weight = %v", fb["artist_weight"])
	}
	_ = callErr("radio.feedback", map[string]any{"session_id": sessionID, "artist_name": "A", "action": "bogus"})

	// radio.nextBatch mode override and additive fields round-trip.
	next := callOK("radio.nextBatch", map[string]any{"session_id": sessionID, "count": 2, "mode": "balanced"})
	if next["mode"] != "balanced" || next["session_id"] != sessionID {
		t.Fatalf("radio.nextBatch = %+v", next)
	}
	for _, field := range []string{"mode", "providers_used", "degraded_reason", "warning"} {
		if _, ok := next[field]; !ok {
			t.Fatalf("radio.nextBatch missing additive field %q: %+v", field, next)
		}
	}
	rawResp := router.Call(ctx, "radio.feedback", []byte(`{"session_id":"`+sessionID+`","artist_name":"A","action":"bogus"}`))
	if !strings.Contains(string(rawResp), "unknown feedback action") {
		t.Fatalf("unexpected bogus feedback response: %s", string(rawResp))
	}
}
