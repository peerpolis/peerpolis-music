package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	AppName    = "PeerPolis Music"
	AppVersion = "0.3.0-draft"
	ABIVersion = 1
)

// EventEmitter delivers push events from Go to the host UI layer.
type EventEmitter func(eventType string, payloadJSON string)

// Config holds startup configuration passed from the host UI via MusicCoreStart.
type Config struct {
	LogLevel string `json:"log_level,omitempty"`
}

// Envelope is the canonical JSON response wrapper across the C-ABI boundary.
type Envelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// StartResult describes the initialized Go core state returned by Start.
type StartResult struct {
	App             string `json:"app"`
	Version         string `json:"version"`
	GoVersion       string `json:"go_version"`
	ABIVersion      int    `json:"abi_version"`
	StartedAtUnixMS int64  `json:"started_at_unix_ms"`
}

// PingRequest is the optional request payload for core.ping.
type PingRequest struct {
	Message   string `json:"message,omitempty"`
	EmitEvent bool   `json:"emit_event,omitempty"`
}

// PingResult is the response payload for core.ping.
type PingResult struct {
	Pong            bool   `json:"pong"`
	Message         string `json:"message,omitempty"`
	Version         string `json:"version"`
	TimestampUnixMS int64  `json:"timestamp_unix_ms"`
	UptimeMS        int64  `json:"uptime_ms"`
}

// VersionResult is the response payload for core.version.
type VersionResult struct {
	App        string `json:"app"`
	Version    string `json:"version"`
	GoVersion  string `json:"go_version"`
	ABIVersion int    `json:"abi_version"`
}

// Router dispatches JSON commands from the C-ABI and manages push event emission.
type Router struct {
	mu        sync.RWMutex
	cfg       Config
	emitter   EventEmitter
	logger    *slog.Logger
	ctx       context.Context
	cancel    context.CancelFunc
	started   bool
	startedAt time.Time
}

// NewRouter creates a new pure-Go command router.
func NewRouter(cfg Config, emitter EventEmitter) *Router {
	return &Router{
		cfg:     cfg,
		emitter: emitter,
		logger:  newLogger(cfg.LogLevel),
	}
}

func newLogger(levelStr string) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(levelStr)) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

// ParseConfig unmarshals an optional JSON configuration string. Empty input yields defaults.
func ParseConfig(raw []byte) (Config, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Config{}, nil
	}
	var cfg Config
	if err := json.Unmarshal(trimmed, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config json: %w", err)
	}
	return cfg, nil
}

// Start initializes the router lifecycle and context.
func (r *Router) Start(ctx context.Context) (StartResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.started {
		return StartResult{}, errors.New("core router already started")
	}

	r.ctx, r.cancel = context.WithCancel(ctx)
	r.startedAt = time.Now().UTC()
	r.started = true

	res := StartResult{
		App:             AppName,
		Version:         AppVersion,
		GoVersion:       runtime.Version(),
		ABIVersion:      ABIVersion,
		StartedAtUnixMS: r.startedAt.UnixMilli(),
	}

	r.logger.Info("peerpolis music core started",
		"version", res.Version,
		"go_version", res.GoVersion,
		"abi_version", res.ABIVersion,
	)

	return res, nil
}

// Stop cancels the router context and disables further push event delivery.
func (r *Router) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	wasStarted := r.started
	r.started = false
	r.cancel = nil
	r.ctx = nil
	r.emitter = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if wasStarted {
		r.logger.Info("peerpolis music core stopped")
	}
}

// Emit serializes payload to JSON and delivers it via the configured EventEmitter hook.
func (r *Router) Emit(eventType string, payload any) error {
	if strings.TrimSpace(eventType) == "" {
		return errors.New("event type must not be empty")
	}

	var payloadJSON string
	switch v := payload.(type) {
	case nil:
		payloadJSON = "{}"
	case json.RawMessage:
		if len(bytes.TrimSpace(v)) == 0 {
			payloadJSON = "{}"
		} else {
			payloadJSON = string(v)
		}
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("marshal event %q payload: %w", eventType, err)
		}
		payloadJSON = string(encoded)
	}

	r.mu.RLock()
	emitter := r.emitter
	started := r.started
	r.mu.RUnlock()

	if !started || emitter == nil {
		return nil
	}

	emitter(eventType, payloadJSON)
	return nil
}

// Call dispatches a JSON command method and always returns a JSON Envelope.
func (r *Router) Call(ctx context.Context, method string, reqJSON []byte) []byte {
	r.mu.RLock()
	started := r.started
	startedAt := r.startedAt
	baseCtx := r.ctx
	r.mu.RUnlock()

	if !started {
		return EncodeError(errors.New("core is not started"))
	}

	if ctx == nil {
		ctx = baseCtx
	}
	if ctx == nil {
		ctx = context.Background()
	}

	trimmedMethod := strings.TrimSpace(method)
	switch trimmedMethod {
	case "core.ping":
		return r.handlePing(ctx, reqJSON, startedAt)
	case "core.version":
		return r.handleVersion(ctx, reqJSON)
	default:
		return EncodeError(fmt.Errorf("unknown method: %s", trimmedMethod))
	}
}

func (r *Router) handlePing(_ context.Context, reqJSON []byte, startedAt time.Time) []byte {
	var req PingRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid core.ping request: %w", err))
		}
	}

	now := time.Now().UTC()
	res := PingResult{
		Pong:            true,
		Message:         req.Message,
		Version:         AppVersion,
		TimestampUnixMS: now.UnixMilli(),
		UptimeMS:        max(int64(0), now.Sub(startedAt).Milliseconds()),
	}

	if req.EmitEvent {
		if err := r.Emit("core.pong", res); err != nil {
			return EncodeError(fmt.Errorf("emit core.pong event: %w", err))
		}
	}

	return EncodeOK(res)
}

func (r *Router) handleVersion(_ context.Context, reqJSON []byte) []byte {
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		var unused map[string]any
		if err := json.Unmarshal(trimmed, &unused); err != nil {
			return EncodeError(fmt.Errorf("invalid core.version request: %w", err))
		}
	}

	return EncodeOK(VersionResult{
		App:        AppName,
		Version:    AppVersion,
		GoVersion:  runtime.Version(),
		ABIVersion: ABIVersion,
	})
}

// EncodeOK marshals a successful response envelope to JSON.
func EncodeOK(data any) []byte {
	b, err := json.Marshal(Envelope{
		OK:   true,
		Data: data,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("marshal response envelope: %w", err))
	}
	return b
}

// EncodeError marshals an error response envelope to JSON.
func EncodeError(err error) []byte {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	b, marshalErr := json.Marshal(Envelope{
		OK:    false,
		Error: msg,
	})
	if marshalErr != nil {
		return []byte(`{"ok":false,"error":"failed to marshal error envelope"}`)
	}
	return b
}
