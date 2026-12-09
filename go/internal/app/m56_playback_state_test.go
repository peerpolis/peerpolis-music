package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// UI Milestone 56 command tests. Client-local by contract: the router runs with the
// daemon disabled and the tests assert that no push event is emitted by these commands.

type m56Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
	Code  string          `json:"code"`
}

func startM56Router(t *testing.T) (*Router, *int32) {
	t.Helper()
	base := t.TempDir()
	var events int32
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
		OfflineMode:   true,
	}, func(string, string) { atomic.AddInt32(&events, 1) })
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, &events
}

func callM56(t *testing.T, r *Router, method string, req any) m56Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	var env m56Envelope
	if err := json.Unmarshal(r.Call(context.Background(), method, raw), &env); err != nil {
		t.Fatalf("%s: decode envelope: %v", method, err)
	}
	return env
}

func decodeM56[T any](t *testing.T, method string, env m56Envelope) T {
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

func m56RequestState() map[string]any {
	return map[string]any{
		"schema_version": 1,
		"queue_kind":     "context",
		"shuffle":        true,
		"repeat_mode":    "all",
		"order_cursor":   1,
		"play_order":     []int{2, 0, 1},
		"current_index":  0,
		"position_ms":    91000,
		"context_tracks": []map[string]any{
			{"title": "One", "artist_name": "Artist", "duration_ms": 200000, "track_key": "k1", "stream_url": "http://127.0.0.1/secret"},
			{"title": "Two", "artist_name": "Artist", "duration_ms": 210000, "track_key": "k2"},
			{"title": "Three", "artist_name": "Artist", "duration_ms": 220000, "track_key": "k3"},
		},
		"manual_queue": []map[string]any{
			{"title": "Queued", "artist_name": "Artist", "duration_ms": 100000},
		},
	}
}

type m56GetResponse struct {
	Present       bool           `json:"present"`
	Enabled       bool           `json:"enabled"`
	Reason        string         `json:"reason"`
	SchemaVersion int            `json:"schema_version"`
	LastError     string         `json:"last_error"`
	State         map[string]any `json:"state"`
}

type m56SaveResponse struct {
	Saved          bool   `json:"saved"`
	Reason         string `json:"reason"`
	SchemaVersion  int    `json:"schema_version"`
	TracksIncluded bool   `json:"tracks_included"`
	ContextCount   int    `json:"context_count"`
	ManualCount    int    `json:"manual_count"`
	Dropped        struct {
		Context int `json:"context"`
		Manual  int `json:"manual"`
	} `json:"dropped"`
}

type m56ClearResponse struct {
	Cleared int64 `json:"cleared"`
}

func TestM56PlaybackStateCommandSaveRestoreClear(t *testing.T) {
	r, events := startM56Router(t)

	env := callM56(t, r, "playback.state.get", map[string]any{})
	got := decodeM56[m56GetResponse](t, "playback.state.get", env)
	if got.Present || got.Reason != "none" {
		t.Fatalf("fresh store: %+v", got)
	}
	if !got.Enabled {
		t.Fatalf("enabled must default to true")
	}

	env = callM56(t, r, "playback.state.save", map[string]any{
		"state":           m56RequestState(),
		"tracks_included": true,
	})
	saved := decodeM56[m56SaveResponse](t, "playback.state.save", env)
	if !saved.Saved || saved.ContextCount != 3 || saved.ManualCount != 1 {
		t.Fatalf("save response: %+v", saved)
	}
	if saved.SchemaVersion != 1 {
		t.Fatalf("schema version: %d", saved.SchemaVersion)
	}

	env = callM56(t, r, "playback.state.get", map[string]any{})
	got = decodeM56[m56GetResponse](t, "playback.state.get", env)
	if !got.Present || got.Reason != "" || got.State == nil {
		t.Fatalf("get after save: %+v", got)
	}
	if got.State["repeat_mode"] != "all" || got.State["shuffle"] != true {
		t.Fatalf("flags not round-tripped: %+v", got.State)
	}
	position, _ := got.State["position_ms"].(float64)
	if int64(position) != 91000 {
		t.Fatalf("position not round-tripped: %v", got.State["position_ms"])
	}

	// The command layer inherits the store allowlist: no smuggled URL may survive.
	tracks, _ := got.State["context_tracks"].([]any)
	if len(tracks) != 3 {
		t.Fatalf("context tracks: %d", len(tracks))
	}
	first, _ := tracks[0].(map[string]any)
	if _, leaked := first["stream_url"]; leaked {
		t.Fatalf("stream_url leaked through the command layer: %+v", first)
	}

	env = callM56(t, r, "playback.state.clear", map[string]any{})
	cleared := decodeM56[m56ClearResponse](t, "playback.state.clear", env)
	if cleared.Cleared == 0 {
		t.Fatalf("clear reported zero rows")
	}
	env = callM56(t, r, "playback.state.get", map[string]any{})
	if decodeM56[m56GetResponse](t, "playback.state.get", env).Present {
		t.Fatalf("state present after clear")
	}

	// Validation rejects must carry stable codes and leave the store untouched.
	badOrder := m56RequestState()
	badOrder["play_order"] = []int{0, 0, 1}
	env = callM56(t, r, "playback.state.save", map[string]any{"state": badOrder, "tracks_included": true})
	if env.OK || env.Code != "invalid_order" {
		t.Fatalf("expected invalid_order, got ok=%v code=%q error=%q", env.OK, env.Code, env.Error)
	}
	badCursor := m56RequestState()
	badCursor["current_index"] = 2
	env = callM56(t, r, "playback.state.save", map[string]any{"state": badCursor, "tracks_included": true})
	if env.OK || env.Code != "inconsistent_cursor" {
		t.Fatalf("expected inconsistent_cursor, got ok=%v code=%q error=%q", env.OK, env.Code, env.Error)
	}
	env = callM56(t, r, "playback.state.save", map[string]any{"state": m56RequestState(), "tracks_included": false})
	if env.OK || env.Code != "missing_items" {
		t.Fatalf("expected missing_items, got ok=%v code=%q error=%q", env.OK, env.Code, env.Error)
	}
	if decodeM56[m56GetResponse](t, "playback.state.get",
		callM56(t, r, "playback.state.get", map[string]any{})).Present {
		t.Fatalf("rejected writes must not persist a session")
	}

	if atomic.LoadInt32(events) != 0 {
		t.Fatalf("playback.state.* must not emit push events (saw %d)", atomic.LoadInt32(events))
	}
}

func TestM56PlaybackStateDisabledAndSettingsUpdateClears(t *testing.T) {
	r, _ := startM56Router(t)

	if env := callM56(t, r, "playback.state.save", map[string]any{
		"state":           m56RequestState(),
		"tracks_included": true,
	}); !env.OK {
		t.Fatalf("seed save failed: %+v", env)
	}

	env := callM56(t, r, "settings.update", map[string]any{
		"playback_session": map[string]any{"remember_session": false},
	})
	if !env.OK {
		t.Fatalf("settings.update failed: %+v", env)
	}

	got := decodeM56[m56GetResponse](t, "playback.state.get",
		callM56(t, r, "playback.state.get", map[string]any{}))
	if got.Present || got.Reason != "disabled" || got.Enabled {
		t.Fatalf("disabled get: %+v", got)
	}
	if got.State != nil {
		t.Fatalf("disabled get must not return a state")
	}

	env = callM56(t, r, "playback.state.save", map[string]any{
		"state":           m56RequestState(),
		"tracks_included": true,
	})
	saved := decodeM56[m56SaveResponse](t, "playback.state.save", env)
	if saved.Saved || saved.Reason != "disabled" {
		t.Fatalf("disabled save must be an OK envelope with reason disabled: %+v", saved)
	}

	// Re-enabling does not resurrect the cleared rows.
	env = callM56(t, r, "settings.update", map[string]any{
		"playback_session": map[string]any{"remember_session": true},
	})
	if !env.OK {
		t.Fatalf("re-enable failed: %+v", env)
	}
	got = decodeM56[m56GetResponse](t, "playback.state.get",
		callM56(t, r, "playback.state.get", map[string]any{}))
	if got.Present {
		t.Fatalf("re-enable resurrected a stored session")
	}
	if !got.Enabled {
		t.Fatalf("enabled should be true again")
	}
}
