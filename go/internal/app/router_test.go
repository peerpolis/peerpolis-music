package app

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

type capturedEvent struct {
	eventType   string
	payloadJSON string
}

func TestRouterPingAndVersion(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		events []capturedEvent
	)

	router := NewRouter(Config{LogLevel: "debug"}, func(eventType, payloadJSON string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, capturedEvent{eventType: eventType, payloadJSON: payloadJSON})
	})

	startRes, err := router.Start(context.Background())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	if startRes.App != AppName || startRes.Version != AppVersion || startRes.ABIVersion != ABIVersion {
		t.Fatalf("unexpected start result: %+v", startRes)
	}

	// core.ping with message and emit_event=true
	rawPing := router.Call(context.Background(), "core.ping", []byte(`{"message":"hello","emit_event":true}`))
	var pingEnv struct {
		OK    bool       `json:"ok"`
		Data  PingResult `json:"data"`
		Error string     `json:"error"`
	}
	if err := json.Unmarshal(rawPing, &pingEnv); err != nil {
		t.Fatalf("unmarshal ping response: %v (raw=%s)", err, string(rawPing))
	}
	if !pingEnv.OK || !pingEnv.Data.Pong || pingEnv.Data.Message != "hello" || pingEnv.Data.Version != AppVersion {
		t.Fatalf("unexpected ping envelope: %+v", pingEnv)
	}

	mu.Lock()
	if len(events) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 emitted event, got %d", len(events))
	}
	gotEvent := events[0]
	mu.Unlock()

	if gotEvent.eventType != "core.pong" {
		t.Fatalf("expected core.pong event, got %q", gotEvent.eventType)
	}
	var eventPayload PingResult
	if err := json.Unmarshal([]byte(gotEvent.payloadJSON), &eventPayload); err != nil {
		t.Fatalf("unmarshal core.pong payload: %v", err)
	}
	if !eventPayload.Pong || eventPayload.Message != "hello" {
		t.Fatalf("unexpected core.pong payload: %+v", eventPayload)
	}

	// core.version with empty request body
	rawVer := router.Call(context.Background(), "core.version", nil)
	var verEnv struct {
		OK    bool          `json:"ok"`
		Data  VersionResult `json:"data"`
		Error string        `json:"error"`
	}
	if err := json.Unmarshal(rawVer, &verEnv); err != nil {
		t.Fatalf("unmarshal version response: %v", err)
	}
	if !verEnv.OK || verEnv.Data.App != AppName || verEnv.Data.Version != AppVersion || verEnv.Data.GoVersion == "" {
		t.Fatalf("unexpected version envelope: %+v", verEnv)
	}
}

func TestRouterErrorHandlingAndLifecycle(t *testing.T) {
	t.Parallel()

	router := NewRouter(Config{}, nil)

	// Calling before Start returns error envelope.
	raw := router.Call(context.Background(), "core.ping", nil)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error before start, got %+v", env)
	}

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Double Start fails.
	if _, err := router.Start(context.Background()); err == nil {
		t.Fatal("expected error on double Start")
	}

	// Unknown method returns error envelope.
	raw = router.Call(context.Background(), "catalog.nonexistent", []byte(`{}`))
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal unknown method envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error for unknown method, got %+v", env)
	}

	// Invalid JSON payload returns error envelope.
	raw = router.Call(context.Background(), "core.ping", []byte(`{not-json`))
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal invalid json envelope: %v", err)
	}
	if env.OK || env.Error == "" {
		t.Fatalf("expected error for invalid json, got %+v", env)
	}

	router.Stop()
	// Stop is idempotent.
	router.Stop()

	// Calling after Stop returns error envelope.
	raw = router.Call(context.Background(), "core.ping", nil)
	env = Envelope{}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal post-stop envelope: %v", err)
	}
	if env.OK {
		t.Fatalf("expected error after Stop, got %+v", env)
	}
}

func TestRouterConcurrentCallsAndEvents(t *testing.T) {
	t.Parallel()

	var (
		mu    sync.Mutex
		count int
	)
	router := NewRouter(Config{}, func(eventType, _ string) {
		if eventType == "core.pong" {
			mu.Lock()
			count++
			mu.Unlock()
		}
	})

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			raw := router.Call(context.Background(), "core.ping", []byte(`{"emit_event":true}`))
			var env Envelope
			if err := json.Unmarshal(raw, &env); err != nil {
				t.Errorf("unmarshal concurrent ping: %v", err)
				return
			}
			if !env.OK {
				t.Errorf("concurrent ping failed: %s", env.Error)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	got := count
	mu.Unlock()
	if got != workers {
		t.Fatalf("expected %d core.pong events, got %d", workers, got)
	}
}
