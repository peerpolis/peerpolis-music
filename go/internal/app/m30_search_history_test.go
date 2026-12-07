package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// UI Milestone 30 recent-search command tests. Every test runs with the daemon
// disabled: these commands are client-local by contract.

type m30EventCapture struct {
	mu     sync.Mutex
	events []string
}

func (c *m30EventCapture) emit(eventType, payloadJSON string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, eventType)
}

func (c *m30EventCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

func startM30Router(t *testing.T, offline bool) (*Router, *m30EventCapture) {
	t.Helper()
	base := t.TempDir()
	capture := &m30EventCapture{}
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     filepath.Join(base, "config"),
		CacheDir:      filepath.Join(base, "cache"),
		DataDir:       filepath.Join(base, "data"),
		DisableDaemon: true,
		OfflineMode:   offline,
	}, capture.emit)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, capture
}

type m30Envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

func callM30Raw(t *testing.T, r *Router, method string, raw []byte) m30Envelope {
	t.Helper()
	resp := r.Call(context.Background(), method, raw)
	var env m30Envelope
	if err := json.Unmarshal(resp, &env); err != nil {
		t.Fatalf("%s: decode envelope %q: %v", method, resp, err)
	}
	return env
}

func callM30(t *testing.T, r *Router, method string, req any) m30Envelope {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("%s: marshal request: %v", method, err)
	}
	return callM30Raw(t, r, method, raw)
}

func decodeM30[T any](t *testing.T, method string, env m30Envelope) T {
	t.Helper()
	if !env.OK {
		t.Fatalf("%s: ok=false error=%q", method, env.Error)
	}
	var out T
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("%s: decode data %q: %v", method, env.Data, err)
	}
	return out
}

type m30RecordResponse struct {
	Recorded bool   `json:"recorded"`
	Reason   string `json:"reason"`
	Entry    *struct {
		Query string `json:"query"`
	} `json:"entry"`
	Generation uint64 `json:"generation"`
}

type m30ListResponse struct {
	Entries []struct {
		Query string `json:"query"`
	} `json:"entries"`
	Count      int    `json:"count"`
	Cap        int    `json:"cap"`
	Enabled    bool   `json:"enabled"`
	Generation uint64 `json:"generation"`
}

func TestSearchHistoryCommandsAreClientLocal(t *testing.T) {
	t.Parallel()
	r, capture := startM30Router(t, false)

	record := decodeM30[m30RecordResponse](t, "search.history.record",
		callM30(t, r, "search.history.record", map[string]any{"query": "  Björk  "}))
	if !record.Recorded || record.Entry == nil || record.Entry.Query != "Björk" {
		t.Fatalf("record response = %+v", record)
	}

	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	if list.Count != 1 || len(list.Entries) != 1 || list.Entries[0].Query != "Björk" {
		t.Fatalf("list response = %+v", list)
	}
	if !list.Enabled || list.Cap != 20 {
		t.Fatalf("list enabled/cap = %v/%d", list.Enabled, list.Cap)
	}

	removed := decodeM30[struct {
		Removed bool `json:"removed"`
	}](t, "search.history.remove",
		callM30(t, r, "search.history.remove", map[string]any{"query": "BJÖRK"}))
	if !removed.Removed {
		t.Fatal("case/diacritic variant remove must normalize to the same key")
	}

	cleared := decodeM30[struct {
		Cleared int64 `json:"cleared"`
	}](t, "search.history.clear",
		callM30(t, r, "search.history.clear", map[string]any{}))
	if cleared.Cleared != 0 {
		t.Fatalf("cleared = %d, want 0", cleared.Cleared)
	}

	disabled := decodeM30[struct {
		Enabled bool  `json:"enabled"`
		Cleared int64 `json:"cleared"`
	}](t, "search.history.setEnabled",
		callM30(t, r, "search.history.setEnabled", map[string]any{"enabled": false}))
	if disabled.Enabled || disabled.Cleared != 0 {
		t.Fatalf("setEnabled(false) = %+v", disabled)
	}
	blocked := decodeM30[m30RecordResponse](t, "search.history.record",
		callM30(t, r, "search.history.record", map[string]any{"query": "blocked"}))
	if blocked.Recorded || blocked.Reason != "disabled" {
		t.Fatalf("record while disabled = %+v", blocked)
	}

	if capture.count() != 0 {
		t.Fatalf("history commands must not emit events, got %d", capture.count())
	}
}

func TestSearchHistoryHandlersHaveNoNetworkDeps(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("search_history.go")
	if err != nil {
		t.Fatalf("read search_history.go: %v", err)
	}
	source := string(data)
	for _, forbidden := range []string{
		"daemonClient", "metadata.", "resolvers.", "r.Emit(", "net/http", "google.golang.org/grpc",
	} {
		if strings.Contains(source, forbidden) {
			t.Fatalf("search_history.go must stay client-local, found %q", forbidden)
		}
	}
}

func TestSearchHistoryCapAndOrderThroughCommands(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)
	for i := 0; i < 25; i++ {
		env := callM30(t, r, "search.history.record", map[string]any{"query": "query " + strings.Repeat("x", i+1)})
		if !env.OK {
			t.Fatalf("record %d: %+v", i, env)
		}
	}
	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	if list.Count != 20 || len(list.Entries) != 20 {
		t.Fatalf("expected 20 rows, got count=%d entries=%d", list.Count, len(list.Entries))
	}
	if !strings.HasSuffix(list.Entries[0].Query, strings.Repeat("x", 25)) {
		t.Fatalf("newest entry = %q", list.Entries[0].Query)
	}
}

func TestSearchHistoryRecordRespectsDisabledSetting(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)
	if env := callM30(t, r, "search.history.record", map[string]any{"query": "one"}); !env.OK {
		t.Fatalf("record one: %+v", env)
	}
	if env := callM30(t, r, "search.history.record", map[string]any{"query": "two"}); !env.OK {
		t.Fatalf("record two: %+v", env)
	}
	env := decodeM30[struct {
		Enabled bool  `json:"enabled"`
		Cleared int64 `json:"cleared"`
	}](t, "search.history.setEnabled",
		callM30(t, r, "search.history.setEnabled", map[string]any{"enabled": false}))
	if env.Enabled || env.Cleared != 2 {
		t.Fatalf("setEnabled(false) = %+v", env)
	}
	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	if list.Enabled || list.Count != 0 {
		t.Fatalf("list after disable = %+v", list)
	}
	// Re-enabling starts empty and records again.
	reEnabled := decodeM30[struct {
		Enabled bool `json:"enabled"`
	}](t, "search.history.setEnabled",
		callM30(t, r, "search.history.setEnabled", map[string]any{"enabled": true}))
	if !reEnabled.Enabled {
		t.Fatal("expected history re-enabled")
	}
	record := decodeM30[m30RecordResponse](t, "search.history.record",
		callM30(t, r, "search.history.record", map[string]any{"query": "three"}))
	if !record.Recorded {
		t.Fatalf("record after re-enable = %+v", record)
	}
}

func TestSearchHistorySettingsUpdateDisablePurges(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)
	callM30(t, r, "search.history.record", map[string]any{"query": "purge me"})
	env := callM30(t, r, "settings.update", map[string]any{"search": map[string]any{"remember_history": false}})
	if !env.OK {
		t.Fatalf("settings.update: %+v", env)
	}
	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	if list.Enabled || list.Count != 0 {
		t.Fatalf("settings.update disable must purge history, got %+v", list)
	}
}

func TestSearchHistoryClearReportsCount(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)
	for _, q := range []string{"alpha", "beta", "gamma"} {
		callM30(t, r, "search.history.record", map[string]any{"query": q})
	}
	first := decodeM30[struct {
		Cleared int64 `json:"cleared"`
	}](t, "search.history.clear", callM30(t, r, "search.history.clear", map[string]any{}))
	if first.Cleared != 3 {
		t.Fatalf("cleared = %d, want 3", first.Cleared)
	}
	second := decodeM30[struct {
		Cleared int64 `json:"cleared"`
	}](t, "search.history.clear", callM30(t, r, "search.history.clear", map[string]any{}))
	if second.Cleared != 0 {
		t.Fatalf("second clear = %d, want 0", second.Cleared)
	}
}

func TestSearchHistoryInvalidRequests(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)

	for _, tc := range []struct {
		method string
		raw    []byte
		needle string
	}{
		{method: "search.history.record", raw: nil, needle: "requires a JSON body"},
		{method: "search.history.record", raw: []byte(`{"query":42}`), needle: "invalid search.history.record request"},
		{method: "search.history.record", raw: []byte(`{"query":`), needle: "invalid search.history.record request"},
		{method: "search.history.remove", raw: nil, needle: "requires a JSON body"},
		{method: "search.history.setEnabled", raw: []byte(`{}`), needle: "enabled is required"},
		{method: "search.history.list", raw: []byte(`{"limit":"many"}`), needle: "invalid search.history.list request"},
	} {
		env := callM30Raw(t, r, tc.method, tc.raw)
		if env.OK {
			t.Fatalf("%s %q must fail", tc.method, tc.raw)
		}
		if !strings.Contains(env.Error, tc.needle) {
			t.Fatalf("%s error %q does not contain %q", tc.method, env.Error, tc.needle)
		}
		if strings.Contains(env.Error, "Nirvana") {
			t.Fatalf("%s error must not echo a query value: %q", tc.method, env.Error)
		}
	}
}

func TestSearchHistoryClearGenerationThroughCommands(t *testing.T) {
	t.Parallel()
	r, _ := startM30Router(t, false)
	callM30(t, r, "search.history.record", map[string]any{"query": "alpha"})
	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	seen := list.Generation
	callM30(t, r, "search.history.clear", map[string]any{})
	stale := decodeM30[m30RecordResponse](t, "search.history.record",
		callM30(t, r, "search.history.record", map[string]any{"query": "alpha", "generation": seen}))
	if stale.Recorded || stale.Reason != "cleared" {
		t.Fatalf("stale record after clear = %+v", stale)
	}
}

func TestSearchHistoryListIsOfflineSafe(t *testing.T) {
	t.Parallel()
	r, capture := startM30Router(t, true)
	record := decodeM30[m30RecordResponse](t, "search.history.record",
		callM30(t, r, "search.history.record", map[string]any{"query": "offline query"}))
	if !record.Recorded {
		t.Fatalf("record while offline = %+v", record)
	}
	list := decodeM30[m30ListResponse](t, "search.history.list",
		callM30(t, r, "search.history.list", map[string]any{}))
	if list.Count != 1 || !list.Enabled {
		t.Fatalf("offline list = %+v", list)
	}
	if capture.count() != 0 {
		t.Fatalf("offline history commands emitted %d events", capture.count())
	}
}
