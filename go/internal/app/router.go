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

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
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
	LogLevel    string             `json:"log_level,omitempty"`
	ConfigDir   string             `json:"config_dir,omitempty"`
	CacheDir    string             `json:"cache_dir,omitempty"`
	OfflineMode bool               `json:"offline_mode,omitempty"`
	Endpoints   metadata.Endpoints `json:"endpoints,omitempty"`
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

// SearchRequest is the request payload for catalog.search.
type SearchRequest struct {
	Query  string `json:"query"`
	Filter string `json:"filter,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// EntityIDRequest is the request payload for catalog.artist and catalog.album.
type EntityIDRequest struct {
	MBID string `json:"mbid"`
	ID   string `json:"id,omitempty"`
}

func (r EntityIDRequest) resolvedID() string {
	if id := strings.TrimSpace(r.MBID); id != "" {
		return id
	}
	return strings.TrimSpace(r.ID)
}

// ClearCacheRequest is the optional request payload for cache.clear.
type ClearCacheRequest struct {
	Target string `json:"target,omitempty"` // "all", "metadata", or "artwork"
}

// ClearCacheResponse returns both cleared counts and refreshed stats.
type ClearCacheResponse struct {
	Cleared metadata.ClearCacheResult  `json:"cleared"`
	Stats   metadata.CacheStatsSummary `json:"stats"`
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

	paths         config.Paths
	settingsStore *config.SettingsStore
	db            *library.DB
	aggregator    *metadata.MetadataAggregator

	searchMu           sync.Mutex
	activeSearchSeq    uint64
	activeSearchCancel context.CancelFunc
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

// Start initializes XDG storage, SQLite metadata cache, artwork cache, and the metadata aggregator.
func (r *Router) Start(ctx context.Context) (StartResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.started {
		return StartResult{}, errors.New("core router already started")
	}

	paths, err := config.ResolvePaths(r.cfg.ConfigDir, r.cfg.CacheDir)
	if err != nil {
		return StartResult{}, fmt.Errorf("resolve xdg paths: %w", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		return StartResult{}, fmt.Errorf("ensure app directories: %w", err)
	}

	settingsStore, err := config.NewSettingsStore(paths.SettingsFile)
	if err != nil {
		return StartResult{}, fmt.Errorf("load settings: %w", err)
	}

	rootCtx, cancel := context.WithCancel(ctx)
	db, err := library.Open(rootCtx, paths.MetadataDBPath)
	if err != nil {
		cancel()
		return StartResult{}, fmt.Errorf("open metadata sqlite db: %w", err)
	}

	metaCache := library.NewMetadataCache(db)
	httpClient := metadata.NewRateLimitedHTTPClient(AppVersion, nil)
	artworkCache := metadata.NewArtworkCache(paths.ArtworkDir, httpClient)
	aggregator := metadata.NewAggregator(metadata.AggregatorOptions{
		Version:     AppVersion,
		Endpoints:   r.cfg.Endpoints,
		Settings:    settingsStore.Get().Metadata,
		Cache:       metaCache,
		Artwork:     artworkCache,
		HTTPClient:  httpClient,
		OfflineMode: r.cfg.OfflineMode,
		Logger:      r.logger,
	})

	r.ctx = rootCtx
	r.cancel = cancel
	r.paths = paths
	r.settingsStore = settingsStore
	r.db = db
	r.aggregator = aggregator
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
		"cache_dir", paths.CacheDir,
		"offline_mode", r.cfg.OfflineMode,
	)

	return res, nil
}

// Stop cancels all active Go contexts, closes/checkpoints SQLite, and disables event delivery.
func (r *Router) Stop() {
	r.searchMu.Lock()
	if r.activeSearchCancel != nil {
		r.activeSearchCancel()
		r.activeSearchCancel = nil
	}
	r.searchMu.Unlock()

	r.mu.Lock()
	cancel := r.cancel
	db := r.db
	wasStarted := r.started
	r.started = false
	r.cancel = nil
	r.ctx = nil
	r.emitter = nil
	r.db = nil
	r.aggregator = nil
	r.settingsStore = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if db != nil {
		if err := db.Close(); err != nil {
			r.logger.Warn("close sqlite db", "error", err)
		}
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
	agg := r.aggregator
	store := r.settingsStore
	r.mu.RUnlock()

	if !started {
		return EncodeError(errors.New("core is not started"))
	}

	callCtx, cancelCall := deriveCallContext(ctx, baseCtx)
	defer cancelCall()

	trimmedMethod := strings.TrimSpace(method)
	switch trimmedMethod {
	case "core.ping":
		return r.handlePing(callCtx, reqJSON, startedAt)
	case "core.version":
		return r.handleVersion(callCtx, reqJSON)
	case "catalog.home":
		return r.handleCatalogHome(callCtx, agg, reqJSON)
	case "catalog.search":
		return r.handleCatalogSearch(callCtx, agg, reqJSON)
	case "catalog.artist":
		return r.handleCatalogArtist(callCtx, agg, reqJSON)
	case "catalog.album":
		return r.handleCatalogAlbum(callCtx, agg, reqJSON)
	case "catalog.lyrics":
		return r.handleCatalogLyrics(callCtx, agg, reqJSON)
	case "settings.get":
		return r.handleSettingsGet(store, reqJSON)
	case "settings.update":
		return r.handleSettingsUpdate(store, agg, reqJSON)
	case "cache.stats":
		return r.handleCacheStats(callCtx, agg, reqJSON)
	case "cache.clear":
		return r.handleCacheClear(callCtx, agg, reqJSON)
	default:
		return EncodeError(fmt.Errorf("unknown method: %s", trimmedMethod))
	}
}

func deriveCallContext(callerCtx, routerCtx context.Context) (context.Context, context.CancelFunc) {
	if callerCtx == nil && routerCtx == nil {
		return context.WithCancel(context.Background())
	}
	if callerCtx == nil {
		return context.WithCancel(routerCtx)
	}
	if routerCtx == nil || callerCtx == routerCtx {
		return context.WithCancel(callerCtx)
	}
	derived, cancel := context.WithCancel(callerCtx)
	stopWatcher := context.AfterFunc(routerCtx, cancel)
	return derived, func() {
		stopWatcher()
		cancel()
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
	if err := validateOptionalObject(reqJSON, "core.version"); err != nil {
		return EncodeError(err)
	}

	return EncodeOK(VersionResult{
		App:        AppName,
		Version:    AppVersion,
		GoVersion:  runtime.Version(),
		ABIVersion: ABIVersion,
	})
}

func (r *Router) handleCatalogHome(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "catalog.home"); err != nil {
		return EncodeError(err)
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	feed, err := agg.GetHome(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.home: %w", err))
	}
	return EncodeOK(feed)
}

func (r *Router) handleCatalogSearch(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req SearchRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.search request: %w", err))
		}
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	// Cancel any previously active search immediately so fast typing never queues stale lookups.
	searchCtx, cancel := context.WithCancel(ctx)
	r.searchMu.Lock()
	if r.activeSearchCancel != nil {
		r.activeSearchCancel()
	}
	r.activeSearchSeq++
	mySeq := r.activeSearchSeq
	r.activeSearchCancel = cancel
	r.searchMu.Unlock()

	defer func() {
		cancel()
		r.searchMu.Lock()
		if r.activeSearchSeq == mySeq {
			r.activeSearchCancel = nil
		}
		r.searchMu.Unlock()
	}()

	results, err := agg.Search(searchCtx, req.Query, req.Filter, req.Limit)
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.search: %w", err))
	}
	return EncodeOK(results)
}

func (r *Router) handleCatalogArtist(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req EntityIDRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.artist request: %w", err))
		}
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	artist, err := agg.GetArtist(ctx, req.resolvedID())
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.artist: %w", err))
	}
	return EncodeOK(artist)
}

func (r *Router) handleCatalogAlbum(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req EntityIDRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.album request: %w", err))
		}
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	album, err := agg.GetAlbum(ctx, req.resolvedID())
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.album: %w", err))
	}
	return EncodeOK(album)
}

func (r *Router) handleCatalogLyrics(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req metadata.LyricsQuery
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.lyrics request: %w", err))
		}
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	lyrics, err := agg.GetLyrics(ctx, req)
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.lyrics: %w", err))
	}
	return EncodeOK(lyrics)
}

func (r *Router) handleSettingsGet(store *config.SettingsStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "settings.get"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	return EncodeOK(store.Get())
}

func (r *Router) handleSettingsUpdate(store *config.SettingsStore, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("settings.update requires a JSON body"))
	}

	// Overlay onto current settings so partial updates preserve unspecified toggles/keys.
	next := store.Get()
	if err := json.Unmarshal(trimmed, &next); err != nil {
		return EncodeError(fmt.Errorf("invalid settings.update request: %w", err))
	}

	updated, err := store.Update(next)
	if err != nil {
		return EncodeError(fmt.Errorf("persist settings: %w", err))
	}
	if agg != nil {
		agg.UpdateSettings(updated.Metadata)
	}
	_ = r.Emit("settings.updated", updated)
	return EncodeOK(updated)
}

func (r *Router) handleCacheStats(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "cache.stats"); err != nil {
		return EncodeError(err)
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	stats, err := agg.CacheStats(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("cache.stats: %w", err))
	}
	return EncodeOK(stats)
}

func (r *Router) handleCacheClear(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req ClearCacheRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid cache.clear request: %w", err))
		}
	}
	if agg == nil {
		return EncodeError(errors.New("metadata aggregator is not initialized"))
	}

	cleared, err := agg.ClearCache(ctx, req.Target)
	if err != nil {
		return EncodeError(fmt.Errorf("cache.clear: %w", err))
	}
	stats, err := agg.CacheStats(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("cache.clear stats: %w", err))
	}
	return EncodeOK(ClearCacheResponse{
		Cleared: cleared,
		Stats:   stats,
	})
}

func validateOptionalObject(reqJSON []byte, method string) error {
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		var unused map[string]any
		if err := json.Unmarshal(trimmed, &unused); err != nil {
			return fmt.Errorf("invalid %s request: %w", method, err)
		}
	}
	return nil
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
