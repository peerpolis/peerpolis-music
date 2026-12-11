package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type m35CapturedEvent struct {
	eventType string
	payload   string
}

type m35Capture struct {
	mu     sync.Mutex
	events []m35CapturedEvent
	ch     chan m35CapturedEvent
}

func (c *m35Capture) emit(eventType, payload string) {
	ev := m35CapturedEvent{eventType: eventType, payload: payload}
	c.mu.Lock()
	c.events = append(c.events, ev)
	c.mu.Unlock()
	select {
	case c.ch <- ev:
	default:
	}
}

func (c *m35Capture) all() []m35CapturedEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]m35CapturedEvent(nil), c.events...)
}

func startM35Router(t *testing.T) (*Router, *m35Capture) {
	t.Helper()
	base := t.TempDir()
	capture := &m35Capture{ch: make(chan m35CapturedEvent, 128)}
	r := NewRouter(Config{
		LogLevel:      "error",
		ConfigDir:     base + "/config",
		CacheDir:      base + "/cache",
		DataDir:       base + "/data",
		DisableDaemon: true,
	}, capture.emit)
	if _, err := r.Start(context.Background()); err != nil {
		t.Fatalf("start router: %v", err)
	}
	t.Cleanup(r.Stop)
	return r, capture
}

func m35Call(r *Router, payload map[string]any) (bool, map[string]any, string) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return false, nil, err.Error()
	}
	env := r.Call(context.Background(), "stream.resolve", raw)
	var out struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error string         `json:"error"`
		Code  string         `json:"code"`
	}
	if err := json.Unmarshal(env, &out); err != nil {
		return false, nil, err.Error()
	}
	return out.OK, out.Data, firstNonEmpty(out.Code, out.Error)
}

type m35FastProvider struct {
	id       string
	infoHash string
}

func (p *m35FastProvider) ID() string    { return p.id }
func (p *m35FastProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m35FastProvider) Name() string  { return "Fast " + p.id }
func (p *m35FastProvider) Priority() int { return 1 }
func (p *m35FastProvider) Resolve(_ context.Context, _ metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	return []resolvers.StreamCandidate{{
		CandidateID:  "fast-" + p.id,
		Tier:         resolvers.TierExternal,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     p.infoHash,
		ProviderID:   p.id,
		ProviderName: "Fast " + p.id,
		Seeders:      8,
		ReleaseTitle: "M35 Track",
	}}, nil
}

type m35SlowProvider struct {
	release  chan struct{}
	finished atomic.Bool
}

func (p *m35SlowProvider) ID() string    { return "slow" }
func (p *m35SlowProvider) Kind() string  { return resolvers.ProviderKindHTTPAddon }
func (p *m35SlowProvider) Name() string  { return "Slow Provider" }
func (p *m35SlowProvider) Priority() int { return 2 }
func (p *m35SlowProvider) Resolve(ctx context.Context, _ metadata.TrackMeta, _ resolvers.ResolveOptions) ([]resolvers.StreamCandidate, error) {
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.finished.Store(true)
	return []resolvers.StreamCandidate{{
		CandidateID:  "slow-1",
		Tier:         resolvers.TierExternal,
		Visibility:   "PUBLIC_OPEN",
		InfoHash:     strings.Repeat("b", 40),
		ProviderID:   "slow",
		ProviderName: "Slow Provider",
		Seeders:      2,
		ReleaseTitle: "M35 Track",
	}}, nil
}

func TestM35StreamResolveEmitsProviderRowsBeforeSlowProviderCompletes(t *testing.T) {
	r, capture := startM35Router(t)
	slow := &m35SlowProvider{release: make(chan struct{})}
	r.resolver.RegisterExternalResolver(&m35FastProvider{id: "fast", infoHash: strings.Repeat("a", 40)})
	r.resolver.RegisterExternalResolver(slow)

	type result struct {
		ok   bool
		data map[string]any
		msg  string
	}
	done := make(chan result, 1)
	go func() {
		ok, data, msg := m35Call(r, map[string]any{
			"track": map[string]any{
				"recording_mbid": "rec-m35", "title": "M35 Track", "artist_name": "Artist",
			},
			"include_external": true,
			"resolve_token":    "test-1",
		})
		done <- result{ok: ok, data: data, msg: msg}
	}()

	var fastEvent map[string]any
	deadline := time.After(3 * time.Second)
	for fastEvent == nil {
		select {
		case ev := <-capture.ch:
			if ev.eventType != "stream.resolve.progress" {
				continue
			}
			var payload map[string]any
			_ = json.Unmarshal([]byte(ev.payload), &payload)
			if payload["phase"] != "provider" {
				continue
			}
			if candidates, ok := payload["candidates"].([]any); ok {
				for _, raw := range candidates {
					candidate, _ := raw.(map[string]any)
					if candidate["candidate_id"] == "fast-fast" {
						fastEvent = payload
					}
				}
			}
		case <-deadline:
			t.Fatal("no stream.resolve.progress fast-provider event before the slow provider completed")
		}
	}
	if slow.finished.Load() {
		t.Fatal("fast row was not emitted before the slow provider completed")
	}
	if _, err := r.candidateCache.Get("fast-fast", library.CanonicalTrackKey("rec-m35", "Artist", "M35 Track")); err != nil {
		t.Fatalf("fast candidate was not seeded into the candidate cache: %v", err)
	}

	close(slow.release)
	select {
	case res := <-done:
		if !res.ok {
			t.Fatalf("stream.resolve failed: %s", res.msg)
		}
		if complete, _ := res.data["complete"].(bool); !complete {
			t.Fatalf("complete = false, want true: %+v", res.data)
		}
		if token, _ := res.data["resolve_token"].(string); token != "test-1" {
			t.Fatalf("resolve_token = %q, want test-1", token)
		}
		ids := map[string]bool{}
		if candidates, ok := res.data["candidates"].([]any); ok {
			for _, raw := range candidates {
				candidate, _ := raw.(map[string]any)
				if id, _ := candidate["candidate_id"].(string); id != "" {
					ids[id] = true
				}
			}
		}
		if !ids["fast-fast"] || !ids["slow-1"] {
			t.Fatalf("final candidates = %v, want fast-fast and slow-1", ids)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream.resolve did not return after the slow provider was released")
	}

	var phases []string
	for _, ev := range capture.all() {
		if ev.eventType != "stream.resolve.progress" {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal([]byte(ev.payload), &payload)
		if phase, _ := payload["phase"].(string); phase != "" {
			phases = append(phases, phase)
		}
	}
	if len(phases) == 0 || phases[0] != "local" {
		t.Fatalf("phase sequence = %v, want local first", phases)
	}
	foundDone := false
	for _, phase := range phases {
		if phase == "external_done" {
			foundDone = true
		}
	}
	if !foundDone {
		t.Fatalf("phase sequence = %v, want external_done", phases)
	}
}

func TestM35StreamResolveDedupesProviderDeltasByInfoHash(t *testing.T) {
	r, capture := startM35Router(t)
	shared := strings.Repeat("c", 40)
	r.resolver.RegisterExternalResolver(&m35FastProvider{id: "a", infoHash: shared})
	r.resolver.RegisterExternalResolver(&m35FastProvider{id: "b", infoHash: shared})

	done := make(chan bool, 1)
	go func() {
		ok, _, _ := m35Call(r, map[string]any{
			"track":            map[string]any{"recording_mbid": "rec-m35-dup", "title": "M35 Track", "artist_name": "Artist"},
			"include_external": true,
			"resolve_token":    "dup-1",
		})
		done <- ok
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream.resolve did not return")
	}

	total := 0
	for _, ev := range capture.all() {
		if ev.eventType != "stream.resolve.progress" {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal([]byte(ev.payload), &payload)
		if payload["phase"] != "provider" {
			continue
		}
		if candidates, ok := payload["candidates"].([]any); ok {
			total += len(candidates)
		}
	}
	if total != 1 {
		t.Fatalf("emitted %d candidate deltas for one info hash, want 1", total)
	}
}

func TestM35StreamResolveCancelTokenStopsInflight(t *testing.T) {
	r, capture := startM35Router(t)
	slow := &m35SlowProvider{release: make(chan struct{})}
	r.resolver.RegisterExternalResolver(slow)

	done := make(chan bool, 1)
	go func() {
		ok, data, _ := m35Call(r, map[string]any{
			"track":            map[string]any{"recording_mbid": "rec-m35-cancel", "title": "M35 Cancel", "artist_name": "Artist"},
			"include_external": true,
			"resolve_token":    "cancel-1",
		})
		if ok != true {
			done <- false
			return
		}
		complete, _ := data["complete"].(bool)
		done <- !complete
	}()

	// Wait for the local phase so the request is definitely registered.
	deadline := time.After(3 * time.Second)
	registered := false
	for !registered {
		select {
		case ev := <-capture.ch:
			var payload map[string]any
			_ = json.Unmarshal([]byte(ev.payload), &payload)
			if payload["phase"] == "local" {
				registered = true
			}
		case <-deadline:
			t.Fatal("no local progress event before cancel")
		}
	}
	ok, data, msg := m35Call(r, map[string]any{"cancel_token": "cancel-1"})
	if !ok || data["canceled"] != true {
		t.Fatalf("cancel response = ok:%v data:%+v msg:%s", ok, data, msg)
	}
	select {
	case partial := <-done:
		if !partial {
			t.Fatal("resolve returned complete=true after cancel, want a partial result")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("resolve did not return after cancel")
	}
}

// UI Milestone 60 extension: the track response advertises its effective
// deadline, and the provider wait stays inside the external phase budget.
func TestM35StreamResolveExposesDeadline(t *testing.T) {
	r, _ := startM35Router(t)
	plan := m60TestPlan()
	plan.TrackTotal = 300 * time.Millisecond
	plan.TrackExternal = 80 * time.Millisecond
	r.budgetOverride = &plan
	r.coldStart.Store(false) // isolate the plan-deadline assertion from cold-start grace
	gate := make(chan struct{})
	provider := &m60Provider{id: "m35-deadline", kind: resolvers.ProviderKindTorznab, name: "M35 Deadline", gate: gate}
	r.resolver.RegisterExternalResolver(provider)

	start := time.Now()
	ok, data, msg := m35MethodCall(r, "stream.resolve", map[string]any{
		"track":            map[string]any{"recording_mbid": "rec-m35-deadline", "title": "M35 Deadline", "artist_name": "Artist"},
		"include_external": true,
	})
	if !ok {
		t.Fatalf("stream.resolve: %s", msg)
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("track resolve waited %v for a provider blocked past the 80ms phase", elapsed)
	}
	if got := int64(data["deadline_ms"].(float64)); got != 300 {
		t.Fatalf("deadline_ms = %d, want 300", got)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
	close(gate)
}
