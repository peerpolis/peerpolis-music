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
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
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
	LogLevel      string             `json:"log_level,omitempty"`
	ConfigDir     string             `json:"config_dir,omitempty"`
	CacheDir      string             `json:"cache_dir,omitempty"`
	OfflineMode   bool               `json:"offline_mode,omitempty"`
	DaemonAddr    string             `json:"daemon_addr,omitempty"`
	DisableDaemon bool               `json:"disable_daemon,omitempty"`
	Endpoints     metadata.Endpoints `json:"endpoints,omitempty"`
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

// DaemonReconnectRequest is the optional payload for daemon.reconnect.
type DaemonReconnectRequest struct {
	GRPCAddr              string `json:"grpc_addr,omitempty"`
	StreamBaseURLOverride string `json:"stream_base_url_override,omitempty"`
}

// StreamResolveRequest is the payload for stream.resolve.
type StreamResolveRequest struct {
	Track   metadata.TrackMeta       `json:"track"`
	Options resolvers.ResolveOptions `json:"options,omitempty"`
	// Flattened track fields accepted for ergonomic callers.
	RecordingMBID string `json:"recording_mbid,omitempty"`
	Title         string `json:"title,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

func (r StreamResolveRequest) resolvedTrack() metadata.TrackMeta {
	tr := r.Track
	if tr.RecordingMBID == "" {
		tr.RecordingMBID = r.RecordingMBID
	}
	if tr.Title == "" {
		tr.Title = r.Title
	}
	if tr.ArtistName == "" {
		tr.ArtistName = r.ArtistName
	}
	if tr.AlbumTitle == "" {
		tr.AlbumTitle = r.AlbumTitle
	}
	if tr.DurationMS == 0 {
		tr.DurationMS = r.DurationMS
	}
	return tr
}

type LikedListRequest struct {
	Query  string `json:"query,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

type LikedListResponse struct {
	Tracks    []library.LikedSong `json:"tracks"`
	LikedKeys []string            `json:"liked_keys"`
}

type ToggleLikedResponse struct {
	Liked    bool   `json:"liked"`
	TrackKey string `json:"track_key"`
}

type PlaylistsListResponse struct {
	Playlists []library.PlaylistSummary `json:"playlists"`
}

type PlaylistCreateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type PlaylistRenameRequest struct {
	PlaylistID  string `json:"playlist_id"`
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func (r PlaylistRenameRequest) resolvedID() string {
	if s := strings.TrimSpace(r.PlaylistID); s != "" {
		return s
	}
	return strings.TrimSpace(r.ID)
}

type PlaylistIDRequest struct {
	PlaylistID string `json:"playlist_id"`
	ID         string `json:"id,omitempty"`
}

func (r PlaylistIDRequest) resolvedID() string {
	if s := strings.TrimSpace(r.PlaylistID); s != "" {
		return s
	}
	return strings.TrimSpace(r.ID)
}

type PlaylistTracksResponse struct {
	Playlist library.PlaylistSummary `json:"playlist"`
	Tracks   []library.PlaylistTrack `json:"tracks"`
}

type PlaylistAddTrackRequest struct {
	PlaylistID string               `json:"playlist_id"`
	Track      library.LibraryTrack `json:"track"`
}

type PlaylistRemoveTrackRequest struct {
	PlaylistID string `json:"playlist_id"`
	EntryID    int64  `json:"entry_id,omitempty"`
	Position   int    `json:"position"`
	HasPos     *int   `json:"index,omitempty"`
}

type PlaylistReorderRequest struct {
	PlaylistID string `json:"playlist_id"`
	FromIndex  int    `json:"from_index"`
	ToIndex    int    `json:"to_index"`
}

type PlaylistExportRequest struct {
	PlaylistID string `json:"playlist_id"`
	Format     string `json:"format,omitempty"` // "m3u" or "json"
}

type SavedAlbumsListResponse struct {
	Albums []library.SavedAlbum `json:"albums"`
}

type ToggleSavedAlbumResponse struct {
	Saved    bool   `json:"saved"`
	AlbumKey string `json:"album_key"`
}

type FollowedArtistsListResponse struct {
	Artists []library.FollowedArtist `json:"artists"`
}

type ToggleFollowedArtistResponse struct {
	Followed  bool   `json:"followed"`
	ArtistKey string `json:"artist_key"`
}

type HistoryListRequest struct {
	Limit       int   `json:"limit,omitempty"`
	Deduplicate *bool `json:"deduplicate,omitempty"`
}

type HistoryListResponse struct {
	Entries []library.PlayHistoryEntry `json:"entries"`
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
	libraryStore  *library.LibraryStore
	daemonClient  *daemon.Client
	resolver      *resolvers.StreamResolver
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
	libStore := library.NewLibraryStore(db)
	curSettings := settingsStore.Get()

	grpcAddr := strings.TrimSpace(r.cfg.DaemonAddr)
	if grpcAddr == "" {
		grpcAddr = strings.TrimSpace(curSettings.Daemon.GRPCAddr)
	}
	if grpcAddr == "" {
		grpcAddr = config.DefaultDaemonGRPCAddr()
	}

	daemonClient := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:              grpcAddr,
		StreamBaseURLOverride: curSettings.Daemon.StreamBaseURLOverride,
		Logger:                r.logger,
		OnEvent: func(eventType string, payload any) {
			_ = r.Emit(eventType, payload)
		},
	})
	streamResolver := resolvers.NewStreamResolver(daemonClient, curSettings.Playback.QualityProfile)
	localFallback := metadata.NewPeerPolisLocalFallback(daemonClient)

	httpClient := metadata.NewRateLimitedHTTPClient(AppVersion, nil)
	artworkCache := metadata.NewArtworkCache(paths.ArtworkDir, httpClient)
	aggregator := metadata.NewAggregator(metadata.AggregatorOptions{
		Version:               AppVersion,
		Endpoints:             r.cfg.Endpoints,
		Settings:              curSettings.Metadata,
		Cache:                 metaCache,
		Artwork:               artworkCache,
		HTTPClient:            httpClient,
		LocalFallback:         localFallback,
		AvailabilityAnnotator: streamResolver,
		OfflineMode:           r.cfg.OfflineMode,
		Logger:                r.logger,
	})

	r.ctx = rootCtx
	r.cancel = cancel
	r.paths = paths
	r.settingsStore = settingsStore
	r.db = db
	r.libraryStore = libStore
	r.daemonClient = daemonClient
	r.resolver = streamResolver
	r.aggregator = aggregator
	r.startedAt = time.Now().UTC()
	r.started = true

	// Launch non-blocking background daemon connection unless explicitly disabled
	// or running in hermetic offline_mode with no explicit daemon address.
	shouldAutoConnect := !r.cfg.DisableDaemon && (!r.cfg.OfflineMode || strings.TrimSpace(r.cfg.DaemonAddr) != "" || strings.TrimSpace(curSettings.Daemon.GRPCAddr) != "")
	if shouldAutoConnect {
		daemonClient.Start(rootCtx)
	}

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
	daemonClient := r.daemonClient
	wasStarted := r.started
	r.started = false
	r.cancel = nil
	r.ctx = nil
	r.emitter = nil
	r.db = nil
	r.libraryStore = nil
	r.daemonClient = nil
	r.resolver = nil
	r.aggregator = nil
	r.settingsStore = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if daemonClient != nil {
		if err := daemonClient.Close(); err != nil {
			r.logger.Warn("close daemon client", "error", err)
		}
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
	libStore := r.libraryStore
	daemonClient := r.daemonClient
	resolver := r.resolver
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
	case "daemon.status":
		return r.handleDaemonStatus(daemonClient, reqJSON)
	case "daemon.reconnect":
		return r.handleDaemonReconnect(baseCtx, daemonClient, store, reqJSON)
	case "stream.resolve":
		return r.handleStreamResolve(callCtx, resolver, reqJSON)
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
	case "library.liked.list":
		return r.handleLibraryLikedList(callCtx, libStore, reqJSON)
	case "library.liked.toggle":
		return r.handleLibraryLikedToggle(callCtx, libStore, reqJSON)
	case "library.playlists.list":
		return r.handleLibraryPlaylistsList(callCtx, libStore, reqJSON)
	case "library.playlists.create":
		return r.handleLibraryPlaylistsCreate(callCtx, libStore, reqJSON)
	case "library.playlists.rename":
		return r.handleLibraryPlaylistsRename(callCtx, libStore, reqJSON)
	case "library.playlists.delete":
		return r.handleLibraryPlaylistsDelete(callCtx, libStore, reqJSON)
	case "library.playlists.tracks":
		return r.handleLibraryPlaylistsTracks(callCtx, libStore, reqJSON)
	case "library.playlists.addTrack":
		return r.handleLibraryPlaylistsAddTrack(callCtx, libStore, reqJSON)
	case "library.playlists.removeTrack":
		return r.handleLibraryPlaylistsRemoveTrack(callCtx, libStore, reqJSON)
	case "library.playlists.reorder":
		return r.handleLibraryPlaylistsReorder(callCtx, libStore, reqJSON)
	case "library.playlists.export":
		return r.handleLibraryPlaylistsExport(callCtx, libStore, reqJSON)
	case "library.savedAlbums.list":
		return r.handleLibrarySavedAlbumsList(callCtx, libStore, reqJSON)
	case "library.savedAlbums.toggle":
		return r.handleLibrarySavedAlbumsToggle(callCtx, libStore, reqJSON)
	case "library.followedArtists.list":
		return r.handleLibraryFollowedArtistsList(callCtx, libStore, reqJSON)
	case "library.followedArtists.toggle":
		return r.handleLibraryFollowedArtistsToggle(callCtx, libStore, reqJSON)
	case "library.history.record":
		return r.handleLibraryHistoryRecord(callCtx, libStore, reqJSON)
	case "library.history.list":
		return r.handleLibraryHistoryList(callCtx, libStore, reqJSON)
	case "settings.get":
		return r.handleSettingsGet(store, reqJSON)
	case "settings.update":
		return r.handleSettingsUpdate(store, agg, daemonClient, resolver, reqJSON)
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

func (r *Router) handleSettingsUpdate(store *config.SettingsStore, agg *metadata.MetadataAggregator, daemonClient *daemon.Client, resolver *resolvers.StreamResolver, reqJSON []byte) []byte {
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
	if resolver != nil {
		resolver.SetDefaultQuality(updated.Playback.QualityProfile)
	}
	if daemonClient != nil {
		daemonClient.UpdateConfig(updated.Daemon.GRPCAddr, updated.Daemon.StreamBaseURLOverride)
	}
	_ = r.Emit("settings.updated", updated)
	return EncodeOK(updated)
}

func (r *Router) handleDaemonStatus(daemonClient *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "daemon.status"); err != nil {
		return EncodeError(err)
	}
	if daemonClient == nil {
		return EncodeOK(daemon.DaemonStatus{
			State:           daemon.StateDisconnected,
			Connected:       false,
			GRPCAddr:        config.DefaultDaemonGRPCAddr(),
			UpdatedAtUnixMS: time.Now().UTC().UnixMilli(),
		})
	}
	return EncodeOK(daemonClient.Status())
}

func (r *Router) handleDaemonReconnect(baseCtx context.Context, daemonClient *daemon.Client, store *config.SettingsStore, reqJSON []byte) []byte {
	if daemonClient == nil {
		return EncodeError(errors.New("daemon client is not initialized"))
	}
	var req DaemonReconnectRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid daemon.reconnect request: %w", err))
		}
	}

	addr := strings.TrimSpace(req.GRPCAddr)
	override := strings.TrimSpace(req.StreamBaseURLOverride)
	if store != nil {
		cur := store.Get()
		if addr == "" {
			addr = cur.Daemon.GRPCAddr
		}
		if override == "" && !strings.Contains(string(reqJSON), "stream_base_url_override") {
			override = cur.Daemon.StreamBaseURLOverride
		}
	}

	daemonClient.Start(baseCtx)
	st := daemonClient.Reconnect(addr, override)
	return EncodeOK(st)
}

func (r *Router) handleStreamResolve(ctx context.Context, resolver *resolvers.StreamResolver, reqJSON []byte) []byte {
	if resolver == nil {
		return EncodeError(errors.New("stream resolver is not initialized"))
	}
	var req StreamResolveRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid stream.resolve request: %w", err))
		}
	}
	track := req.resolvedTrack()
	if strings.TrimSpace(track.Title) == "" && strings.TrimSpace(track.RecordingMBID) == "" {
		return EncodeError(errors.New("stream.resolve requires track title or recording_mbid"))
	}

	res, err := resolver.Resolve(ctx, track, req.Options)
	if err != nil {
		return EncodeError(fmt.Errorf("stream.resolve: %w", err))
	}
	return EncodeOK(res)
}

func (r *Router) handleLibraryLikedList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req LikedListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.liked.list request: %w", err))
		}
	}
	tracks, err := libStore.ListLikedSongs(ctx, req.Query, req.Limit, req.Offset)
	if err != nil {
		return EncodeError(fmt.Errorf("library.liked.list: %w", err))
	}
	keys, err := libStore.LikedTrackKeys(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.liked.list keys: %w", err))
	}
	return EncodeOK(LikedListResponse{Tracks: tracks, LikedKeys: keys})
}

func (r *Router) handleLibraryLikedToggle(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var track library.LibraryTrack
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &track); err != nil {
		return EncodeError(fmt.Errorf("invalid library.liked.toggle request: %w", err))
	}
	liked, key, err := libStore.ToggleLikedSong(ctx, track)
	if err != nil {
		return EncodeError(fmt.Errorf("library.liked.toggle: %w", err))
	}
	resp := ToggleLikedResponse{Liked: liked, TrackKey: key}
	_ = r.Emit("library.updated", map[string]any{"section": "liked", "track_key": key, "liked": liked})
	return EncodeOK(resp)
}

func (r *Router) handleLibraryPlaylistsList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.playlists.list"); err != nil {
		return EncodeError(err)
	}
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	playlists, err := libStore.ListPlaylists(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.list: %w", err))
	}
	return EncodeOK(PlaylistsListResponse{Playlists: playlists})
}

func (r *Router) handleLibraryPlaylistsCreate(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistCreateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.create request: %w", err))
	}
	pl, err := libStore.CreatePlaylist(ctx, req.Name, req.Description)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.create: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": pl.ID})
	return EncodeOK(pl)
}

func (r *Router) handleLibraryPlaylistsRename(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistRenameRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.rename request: %w", err))
	}
	pl, err := libStore.RenamePlaylist(ctx, req.resolvedID(), req.Name, req.Description)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.rename: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": pl.ID})
	return EncodeOK(pl)
}

func (r *Router) handleLibraryPlaylistsDelete(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.delete request: %w", err))
	}
	id := req.resolvedID()
	if err := libStore.DeletePlaylist(ctx, id); err != nil {
		return EncodeError(fmt.Errorf("library.playlists.delete: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": id, "deleted": true})
	return EncodeOK(map[string]any{"deleted": true, "playlist_id": id})
}

func (r *Router) handleLibraryPlaylistsTracks(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.tracks request: %w", err))
	}
	id := req.resolvedID()
	pl, err := libStore.GetPlaylist(ctx, id)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.tracks: %w", err))
	}
	tracks, err := libStore.GetPlaylistTracks(ctx, id)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.tracks: %w", err))
	}
	return EncodeOK(PlaylistTracksResponse{Playlist: pl, Tracks: tracks})
}

func (r *Router) handleLibraryPlaylistsAddTrack(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistAddTrackRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.addTrack request: %w", err))
	}
	pt, err := libStore.AddTrackToPlaylist(ctx, req.PlaylistID, req.Track)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.addTrack: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": req.PlaylistID})
	return EncodeOK(pt)
}

func (r *Router) handleLibraryPlaylistsRemoveTrack(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistRemoveTrackRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.removeTrack request: %w", err))
	}
	pos := req.Position
	if req.HasPos != nil {
		pos = *req.HasPos
	}
	tracks, err := libStore.RemoveTrackFromPlaylist(ctx, req.PlaylistID, req.EntryID, pos)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.removeTrack: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": req.PlaylistID})
	return EncodeOK(map[string]any{"removed": true, "playlist_id": req.PlaylistID, "tracks": tracks})
}

func (r *Router) handleLibraryPlaylistsReorder(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistReorderRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.reorder request: %w", err))
	}
	tracks, err := libStore.ReorderPlaylistTrack(ctx, req.PlaylistID, req.FromIndex, req.ToIndex)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.reorder: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "playlists", "playlist_id": req.PlaylistID})
	return EncodeOK(map[string]any{"playlist_id": req.PlaylistID, "tracks": tracks})
}

func (r *Router) handleLibraryPlaylistsExport(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req PlaylistExportRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.playlists.export request: %w", err))
	}
	exp, err := libStore.ExportPlaylist(ctx, req.PlaylistID, req.Format)
	if err != nil {
		return EncodeError(fmt.Errorf("library.playlists.export: %w", err))
	}
	return EncodeOK(exp)
}

func (r *Router) handleLibrarySavedAlbumsList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.savedAlbums.list"); err != nil {
		return EncodeError(err)
	}
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	albums, err := libStore.ListSavedAlbums(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.savedAlbums.list: %w", err))
	}
	return EncodeOK(SavedAlbumsListResponse{Albums: albums})
}

func (r *Router) handleLibrarySavedAlbumsToggle(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var album library.SavedAlbum
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &album); err != nil {
		return EncodeError(fmt.Errorf("invalid library.savedAlbums.toggle request: %w", err))
	}
	saved, key, err := libStore.ToggleSavedAlbum(ctx, album)
	if err != nil {
		return EncodeError(fmt.Errorf("library.savedAlbums.toggle: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "albums", "album_key": key, "saved": saved})
	return EncodeOK(ToggleSavedAlbumResponse{Saved: saved, AlbumKey: key})
}

func (r *Router) handleLibraryFollowedArtistsList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.followedArtists.list"); err != nil {
		return EncodeError(err)
	}
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	artists, err := libStore.ListFollowedArtists(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("library.followedArtists.list: %w", err))
	}
	return EncodeOK(FollowedArtistsListResponse{Artists: artists})
}

func (r *Router) handleLibraryFollowedArtistsToggle(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var artist library.FollowedArtist
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &artist); err != nil {
		return EncodeError(fmt.Errorf("invalid library.followedArtists.toggle request: %w", err))
	}
	followed, key, err := libStore.ToggleFollowedArtist(ctx, artist)
	if err != nil {
		return EncodeError(fmt.Errorf("library.followedArtists.toggle: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "artists", "artist_key": key, "followed": followed})
	return EncodeOK(ToggleFollowedArtistResponse{Followed: followed, ArtistKey: key})
}

func (r *Router) handleLibraryHistoryRecord(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var entry library.PlayHistoryEntry
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &entry); err != nil {
		return EncodeError(fmt.Errorf("invalid library.history.record request: %w", err))
	}
	recorded, err := libStore.RecordPlay(ctx, entry)
	if err != nil {
		return EncodeError(fmt.Errorf("library.history.record: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "history", "track_key": recorded.TrackKey})
	return EncodeOK(recorded)
}

func (r *Router) handleLibraryHistoryList(ctx context.Context, libStore *library.LibraryStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	var req HistoryListRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid library.history.list request: %w", err))
		}
	}
	dedup := true
	if req.Deduplicate != nil {
		dedup = *req.Deduplicate
	}
	entries, err := libStore.ListPlayHistory(ctx, req.Limit, dedup)
	if err != nil {
		return EncodeError(fmt.Errorf("library.history.list: %w", err))
	}
	return EncodeOK(HistoryListResponse{Entries: entries})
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
