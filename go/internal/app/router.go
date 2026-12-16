package app

import (
	"bytes"
	"container/list"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/embedded"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	AppName    = "PeerPolis Music"
	ABIVersion = 1
)

// EventEmitter delivers push events from Go to the host UI layer.
type EventEmitter func(eventType string, payloadJSON string)

// Config holds startup configuration passed from the host UI via MusicCoreStart.
type Config struct {
	LogLevel               string             `json:"log_level,omitempty"`
	DebugMode              bool               `json:"debug_mode,omitempty"`
	ConfigDir              string             `json:"config_dir,omitempty"`
	CacheDir               string             `json:"cache_dir,omitempty"`
	DataDir                string             `json:"data_dir,omitempty"`
	PluginsDir             string             `json:"plugins_dir,omitempty"`
	OfflineMode            bool               `json:"offline_mode,omitempty"`
	DaemonAddr             string             `json:"daemon_addr,omitempty"`
	DisableDaemon          bool               `json:"disable_daemon,omitempty"`
	EmbeddedMode           bool               `json:"embedded_mode,omitempty"`
	EmbeddedDataDir        string             `json:"embedded_data_dir,omitempty"`
	EmbeddedGRPCAddr       string             `json:"embedded_grpc_addr,omitempty"`
	EmbeddedHTTPStreamAddr string             `json:"embedded_http_stream_addr,omitempty"`
	EmbeddedDeviceName     string             `json:"embedded_device_name,omitempty"`
	EmbeddedPassphrase     string             `json:"embedded_passphrase,omitempty"`
	EmbeddedDisableNetwork bool               `json:"embedded_disable_network,omitempty"`
	Endpoints              metadata.Endpoints `json:"endpoints,omitempty"`
	// SecretStore overrides the scrobbling secret backend. Production leaves it nil
	// (OS keyring, then the consented 0600 file); tests inject an in-memory store so
	// they never touch the real keyring.
	SecretStore secretstore.Store `json:"-"`
}

// EmbeddedStartRequest is the optional payload for embedded.start.
type EmbeddedStartRequest struct {
	DataDir        string `json:"data_dir,omitempty"`
	GRPCAddr       string `json:"grpc_addr,omitempty"`
	HTTPStreamAddr string `json:"http_stream_addr,omitempty"`
	DeviceName     string `json:"device_name,omitempty"`
	Passphrase     string `json:"passphrase,omitempty"`
	DisableNetwork *bool  `json:"disable_network,omitempty"`
}

// Envelope is the canonical JSON response wrapper across the C-ABI boundary.
type Envelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

// StartResult describes the initialized Go core state returned by Start.
type StartResult struct {
	App               string `json:"app"`
	Version           string `json:"version"`
	GoVersion         string `json:"go_version"`
	ABIVersion        int    `json:"abi_version"`
	StartedAtUnixMS   int64  `json:"started_at_unix_ms"`
	EmbeddedSupported bool   `json:"embedded_supported"`
	EmbeddedRunning   bool   `json:"embedded_running"`
	DebugMode         bool   `json:"debug_mode"`
	DebugLogFile      string `json:"debug_log_file,omitempty"`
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
	MBID        string `json:"mbid"`
	ID          string `json:"id,omitempty"`
	Progressive bool   `json:"progressive,omitempty"`
	ViewToken   string `json:"view_token,omitempty"`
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
// Omitting grpc_addr preserves the current configured address or Auto-Discovery mode;
// explicitly passing grpc_addr="" switches to Auto-Discovery mode.
type DaemonReconnectRequest struct {
	GRPCAddr              *string `json:"grpc_addr,omitempty"`
	StreamBaseURLOverride *string `json:"stream_base_url_override,omitempty"`
}

// StreamResolveRequest is the payload for stream.resolve.
type StreamResolveRequest struct {
	Track                    metadata.TrackMeta       `json:"track"`
	Options                  resolvers.ResolveOptions `json:"options,omitempty"`
	IncludeExternal          *bool                    `json:"include_external,omitempty"`
	PreferPeerPolisGroups    *bool                    `json:"prefer_peerpolis_groups,omitempty"`
	SourceOrder              []string                 `json:"source_order,omitempty"`
	MinTorrentSeeders        int                      `json:"min_torrent_seeders,omitempty"`
	AllowWeakTorrents        bool                     `json:"allow_weak_torrents,omitempty"`
	ForceYouTube             bool                     `json:"force_youtube,omitempty"`
	TemporaryPreviewFallback bool                     `json:"temporary_preview_fallback,omitempty"`
	ExternalFallbackMode     string                   `json:"external_fallback_mode,omitempty"`
	// UI Milestone 35: client-correlated progressive resolve. ResolveToken is
	// opaque and echoed in every progress event; CancelToken is the control form
	// that cancels the in-flight resolve carrying that token.
	ResolveToken string `json:"resolve_token,omitempty"`
	CancelToken  string `json:"cancel_token,omitempty"`
	// Flattened track fields accepted for ergonomic callers.
	RecordingMBID string `json:"recording_mbid,omitempty"`
	ISRC          string `json:"isrc,omitempty"`
	Title         string `json:"title,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	TrackNumber   int    `json:"track_number,omitempty"`
	DiscNumber    int    `json:"disc_number,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

func (r StreamResolveRequest) resolvedTrack() metadata.TrackMeta {
	tr := r.Track
	if tr.RecordingMBID == "" {
		tr.RecordingMBID = r.RecordingMBID
	}
	if tr.ISRC == "" {
		tr.ISRC = r.ISRC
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
	if tr.TrackNumber == 0 {
		tr.TrackNumber = r.TrackNumber
	}
	if tr.DiscNumber == 0 {
		tr.DiscNumber = r.DiscNumber
	}
	if tr.DurationMS == 0 {
		tr.DurationMS = r.DurationMS
	}
	return tr
}

func (r StreamResolveRequest) resolvedOptions() resolvers.ResolveOptions {
	opts := r.Options
	if opts.IncludeExternal == nil && r.IncludeExternal != nil {
		opts.IncludeExternal = r.IncludeExternal
	}
	if opts.PreferPeerPolisGroups == nil && r.PreferPeerPolisGroups != nil {
		opts.PreferPeerPolisGroups = r.PreferPeerPolisGroups
	}
	if len(opts.SourceOrder) == 0 && len(r.SourceOrder) > 0 {
		opts.SourceOrder = append([]string(nil), r.SourceOrder...)
	}
	if opts.MinTorrentSeeders <= 0 && r.MinTorrentSeeders > 0 {
		opts.MinTorrentSeeders = r.MinTorrentSeeders
	}
	if !opts.AllowWeakTorrents && r.AllowWeakTorrents {
		opts.AllowWeakTorrents = true
	}
	if !opts.ForceYouTube && r.ForceYouTube {
		opts.ForceYouTube = true
	}
	if r.TemporaryPreviewFallback {
		opts.TemporaryPreviewFallback = true
	}
	if opts.ExternalFallbackMode == "" && r.ExternalFallbackMode != "" {
		opts.ExternalFallbackMode = r.ExternalFallbackMode
	}
	return opts
}

// StreamOpenCandidateRequest is the payload for stream.openCandidate.
type StreamOpenCandidateRequest struct {
	Candidate          resolvers.StreamCandidate   `json:"candidate"`
	FallbackCandidates []resolvers.StreamCandidate `json:"fallback_candidates,omitempty"`
	MaxAttempts        int                         `json:"max_attempts,omitempty"`
	Track              metadata.TrackMeta          `json:"track"`
	QualityProfile     string                      `json:"quality_profile,omitempty"`
	// UI Milestone 63: one silence deadline shared with stream.resolve, the
	// direct-playback fallback to race against an inspection, and the resolve
	// token so Stop can cancel an in-flight open.
	HedgeCandidate         *resolvers.StreamCandidate `json:"hedge_candidate,omitempty"`
	DeadlineMS             int64                      `json:"deadline_ms,omitempty"`
	ResolveToken           string                     `json:"resolve_token,omitempty"`
	YouTubeCapabilityState string                     `json:"youtube_capability_state,omitempty"`
}

// streamOpenCandidateResponse adds the playback-policy projection to the open
// result without changing the resolver DTO.
type streamOpenCandidateResponse struct {
	resolvers.OpenCandidateResult
	PlayNotice    string `json:"play_notice,omitempty"`
	MaxSilenceMS  int64  `json:"max_silence_ms,omitempty"`
	NoAudioReason string `json:"no_audio_reason,omitempty"`
}

type AddonsListResponse struct {
	library.AddonsSnapshot
	PluginsDir               string `json:"plugins_dir"`
	ExternalSupportsLiveOpen bool   `json:"external_supports_live_open"`
}

type AddonHTTPInstallRequest struct {
	ManifestURL string `json:"manifest_url"`
}

type AddonIDRequest struct {
	ID string `json:"id"`
}

type AddonToggleRequest struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}

type TorznabAddRequest struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	BaseURL    string `json:"base_url"`
	APIKey     string `json:"api_key,omitempty"`
	Categories string `json:"categories,omitempty"`
}

type AddonsReorderRequest struct {
	Providers []library.ExternalProviderRef `json:"providers,omitempty"`
	Kind      string                        `json:"kind,omitempty"`
	ID        string                        `json:"id,omitempty"`
	Direction string                        `json:"direction,omitempty"` // "up" or "down"
}

type AddonsTestRequest struct {
	Track         metadata.TrackMeta `json:"track,omitempty"`
	Artist        string             `json:"artist,omitempty"`
	Title         string             `json:"title,omitempty"`
	Album         string             `json:"album,omitempty"`
	RecordingMBID string             `json:"recording_mbid,omitempty"`
	ISRC          string             `json:"isrc,omitempty"`
	ProviderID    string             `json:"provider_id,omitempty"`
}

func (r AddonsTestRequest) resolvedTrack() metadata.TrackMeta {
	tr := r.Track
	if tr.ArtistName == "" {
		tr.ArtistName = strings.TrimSpace(r.Artist)
	}
	if tr.Title == "" {
		tr.Title = strings.TrimSpace(r.Title)
	}
	if tr.AlbumTitle == "" {
		tr.AlbumTitle = strings.TrimSpace(r.Album)
	}
	if tr.RecordingMBID == "" {
		tr.RecordingMBID = strings.TrimSpace(r.RecordingMBID)
	}
	if tr.ISRC == "" {
		tr.ISRC = strings.TrimSpace(r.ISRC)
	}
	return tr
}

type AddonsTestResponse struct {
	QueryTrack metadata.TrackMeta             `json:"query_track"`
	Results    []resolvers.ProviderTestResult `json:"results"`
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
	FolderID    string `json:"folder_id,omitempty"`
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
	Smart    *smartPlaylistInfo      `json:"smart,omitempty"`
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
	// coldStart stays true until an interactive resolve returns candidates; the
	// first play of a session gets a wider provider window (UI playback fix).
	coldStart atomic.Bool

	paths              config.Paths
	settingsStore      *config.SettingsStore
	netTracker         *config.NetworkStateTracker
	debugMgr           *debuglog.Manager
	defaultLogger      *slog.Logger
	db                 *library.DB
	libraryStore       *library.LibraryStore
	hashtagStore       *library.HashtagStore
	searchHistoryStore *library.SearchHistoryStore
	audioPrefsStore    *library.AudioPrefsStore
	replayGainIndexer  *library.ReplayGainIndexer
	// playbackStateStore owns the UI M56 playback session rows (client-local SQLite).
	playbackStateStore *library.PlaybackStateStore
	// playbackComforts owns the UI M64 sleep timer and speed/silence state.
	playbackComforts   *playbackComforts
	offlineStore       *library.OfflinePinStore
	offlineMgr         *library.OfflinePinManager
	activeDownloads    *ActiveDownloadRegistry
	mirrorStore        *library.MirrorStore
	mirrorMgr          *library.MirrorManager
	debridAvailability *library.DebridAvailabilityStore
	debridCloudStore   *library.DebridCloudJobStore
	debridContentStore *library.DebridContentStore
	trackSourceCache   *library.TrackSourceCache
	discographyStore   *library.DiscographyStore
	discographyWG      sync.WaitGroup
	debridStatsStore   *library.DebridStatsStore
	debridMetrics      *resolvers.DebridMetrics
	debridCloud        *resolvers.DebridCloudManager
	debridWarm         *debridWarmManager
	albumCache         *library.AlbumCacheManager
	prefetchMgr        *resolvers.PrefetchManager
	transferWatcher    *daemon.TransferWatcher
	scrobbleStore      *library.ScrobbleStore
	tier0Sync          *library.Tier0SyncManager
	addonsStore        *library.AddonsStore
	metainfoCache      *resolvers.MetaInfoCache
	metainfoLookup     *resolvers.MetaInfoLookup
	trackerStore       *library.TrackerStore
	trackerRuntime     *trackerRuntime
	addonHTTPClient    *http.Client
	embeddedCtrl       *embedded.Controller
	daemonClient       *daemon.Client
	// curationClient is the Core M36 curation surface (UI M67). Nil means "use the
	// live daemon adapter"; tests inject a fake.
	curationClient    curationRPCClient
	debridSource      *debridSourceManager
	partyMgr          *daemon.PartySessionManager
	resolver          *resolvers.StreamResolver
	aggregator        *metadata.MetadataAggregator
	acoustidClient    *metadata.AcoustIDClient
	daemonConnectedFn func() bool
	scrobbler         *metadata.Scrobbler
	// UI M79: browser authorization flows and credential state for scrobbling.
	scrobbleAuth   *metadata.ScrobbleAuth
	radioGen       *metadata.RadioGenerator
	candidateCache *candidateCache
	telemetry      *transferTelemetryHub
	albumWarmup    *albumWarmupManager
	albumSources   *resolvers.AlbumSourceResolver
	// UI M61.1: bounded hash -> album identity index for upload/seeding rows.
	uploadIdentity    uploadIdentityCache
	uploadIdentityNow func() time.Time
	sourceSessions    *sourceSessionStore
	downloadsStore    *library.DownloadSessionStore
	ytMetaStore       *library.YouTubeMetaStore
	libraryMigration  *library.LibraryMigrationStore
	availability      *availabilityTracker
	// UI M70: daemon-reported player lease and the bounded set of pending
	// consent prompts the target must answer.
	remoteLease    daemon.RemoteLease
	remoteRequests map[string]daemon.RemoteConsentRequest
	// UI M71: bounded pieces_root -> content_id cache used when publishing a
	// continuity state for a track that is already in the daemon library.
	continuityMu     sync.Mutex
	continuityByRoot map[string]string
	// UI M66: casting gate, discovery cache, prepare tokens and renderer session.
	castMgr *castManager

	ytAlbumSpecsMu sync.Mutex
	ytAlbumSpecs   map[string]map[string]library.OfflineTrackSpec

	albumSourcesInflightMu sync.Mutex
	albumSourcesInflight   map[string]*albumSourcesInflight

	// UI Milestone 60: test-only effective-budget override. Nil means "read the
	// user's settings for every call" (production).
	budgetOverride *sourceBudgetPlan

	// UI Milestone 33: post-render Debrid checks and the terminal answers the
	// download path consumes without mutating source sessions.
	albumDebridInflightMu sync.Mutex
	albumDebridInflight   map[string]context.CancelFunc
	debridStates          *debridStateCache

	// UI Milestone 35: track-resolve cancellation registry. A resolve token is
	// client-generated; a cancel_token control call cancels exactly that context.
	resolveInflightMu sync.Mutex
	resolveInflight   map[string]context.CancelFunc

	// UI Milestone 63: one interactive search per canonical track. A repeated
	// token is deduped; a different token supersedes and cancels the old pass.
	searchPassMu sync.Mutex
	searchPasses map[string]*searchPass

	playbackMu sync.Mutex

	// UI Milestone 75.1: cross-device inventory publication state.
	inventoryPublishMu          sync.Mutex
	inventoryPublishAt          time.Time
	inventoryPublishSum         [32]byte
	inventoryPublishUnsupported bool
	inventoryPublisherWG        sync.WaitGroup
	playbackTransfers           []playbackTransfer
	activeMirrorContentID       string
	activeMirrorPath            string

	daemonDialer func(context.Context, string) (net.Conn, error)

	// searchMu guards the catalog.search result cache, its LRU list, the
	// in-flight single-flight set, the cache generation counter, and searchNow.
	searchMu       sync.Mutex
	searchCache    map[searchCacheKey]*searchCacheEntry
	searchLRU      *list.List // *searchCacheKey values; front is most recently used
	searchFlights  map[searchCacheKey]*searchFlight
	searchCacheGen uint64
	searchNow      func() time.Time

	// UI M96: one active background progressive catalog job per view slot.
	catalogMu       sync.Mutex
	catalogStopping bool
	activeArtistJob *progressiveCatalogJob
	activeAlbumJob  *progressiveCatalogJob
	catalogWG       sync.WaitGroup
	catalogViewSeq  atomic.Uint64

	// UI M68: deterministic desktop clock, update-check cache/seams and the
	// diagnostics-bundle preview cache/seams. All are test-only overrides when
	// nil except desktopNow (defaults to time.Now).
	desktopNow                func() time.Time
	updateMu                  sync.Mutex
	updateCache               map[string]updateCacheEntry
	updateSource              updateSource
	updateKeys                map[string]ed25519.PublicKey
	bundleMu                  sync.Mutex
	bundlePreview             *bundlePreviewCache
	bundleLogs                func() []debuglog.LogEntry
	bundleDiagnosticsOverride *DiagnosticsDTO
}

// NewRouter creates a new pure-Go command router.
func NewRouter(cfg Config, emitter EventEmitter) *Router {
	defLogger := newLogger(cfg.LogLevel)
	r := &Router{
		cfg:                  cfg,
		emitter:              emitter,
		logger:               defLogger,
		defaultLogger:        defLogger,
		candidateCache:       newCandidateCache(),
		searchCache:          make(map[searchCacheKey]*searchCacheEntry),
		searchLRU:            list.New(),
		searchFlights:        make(map[searchCacheKey]*searchFlight),
		searchNow:            time.Now,
		desktopNow:           time.Now,
		updateCache:          make(map[string]updateCacheEntry),
		albumSourcesInflight: make(map[string]*albumSourcesInflight),
		albumDebridInflight:  make(map[string]context.CancelFunc),
		debridStates:         newDebridStateCache(),
		resolveInflight:      make(map[string]context.CancelFunc),
		searchPasses:         make(map[string]*searchPass),
		activeDownloads:      newActiveDownloadRegistry(),
	}
	r.coldStart.Store(true)
	return r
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
	r.catalogMu.Lock()
	r.catalogStopping = false
	r.catalogMu.Unlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.started {
		return StartResult{}, errors.New("core router already started")
	}

	dataDirOverride := strings.TrimSpace(r.cfg.DataDir)
	if dataDirOverride == "" && strings.TrimSpace(r.cfg.ConfigDir) != "" {
		dataDirOverride = filepath.Join(strings.TrimSpace(r.cfg.ConfigDir), "data")
	}
	pluginsDirOverride := strings.TrimSpace(r.cfg.PluginsDir)
	if pluginsDirOverride == "" && strings.TrimSpace(r.cfg.ConfigDir) != "" {
		pluginsDirOverride = filepath.Join(strings.TrimSpace(r.cfg.ConfigDir), "plugins")
	}
	paths, err := config.ResolvePathsWithOverrides(r.cfg.ConfigDir, r.cfg.CacheDir, dataDirOverride, pluginsDirOverride)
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
	searchHistoryStore := library.NewSearchHistoryStore(db)
	audioPrefsStore := library.NewAudioPrefsStore(db)
	playbackStateStore := library.NewPlaybackStateStore(db)
	offlineStore := library.NewOfflinePinStore(db)
	scrobbleStore := library.NewScrobbleStore(db)
	addonsStore := library.NewAddonsStore(db)
	curSettings := settingsStore.Get()
	netTracker := config.NewNetworkStateTracker(false)

	var extraHandler slog.Handler
	if r.logger != nil && r.logger != r.defaultLogger {
		extraHandler = r.logger.Handler()
	}
	debugEnabled := r.cfg.DebugMode || strings.EqualFold(strings.TrimSpace(r.cfg.LogLevel), "debug") || envDebugEnabled() || curSettings.Debug.Enabled
	debugMgr := debuglog.NewManager(debuglog.Options{
		Enabled:      debugEnabled,
		LogFilePath:  paths.DebugLogFile,
		Stderr:       os.Stderr,
		ExtraHandler: extraHandler,
		Emit: func(eventType string, payload any) {
			_ = r.Emit(eventType, payload)
		},
	})
	r.debugMgr = debugMgr
	r.logger = debugMgr.Logger()

	// Tracker store + runtime adapter: the store owns records, the runtime reads
	// the two preferences live and starts gated until a guard-capable daemon is
	// connected (Option B).
	trackerStore := library.NewTrackerStore(db)
	trackerRuntime := newTrackerRuntime(trackerStore, settingsStore, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	}, r.logger)

	// Sync any already-installed local subprocess search plugins on startup.
	if discovered, _, scanErr := resolvers.ScanSubprocessPlugins(paths.PluginsDir); scanErr == nil {
		_, _ = addonsStore.SyncSubprocessPlugins(rootCtx, discovered)
	}

	embeddedCtrl := embedded.NewController(r.logger)
	embeddedRunning := false
	grpcAddr := strings.TrimSpace(r.cfg.DaemonAddr)
	streamBaseOverride := curSettings.Daemon.StreamBaseURLOverride

	if r.cfg.EmbeddedMode {
		embDataDir := strings.TrimSpace(r.cfg.EmbeddedDataDir)
		if embDataDir == "" {
			embDataDir = filepath.Join(paths.DataDir, "peerpolis-node")
		}
		embStatus, embErr := embeddedCtrl.Start(rootCtx, embedded.Config{
			DataDir:        embDataDir,
			GRPCAddr:       r.cfg.EmbeddedGRPCAddr,
			HTTPStreamAddr: r.cfg.EmbeddedHTTPStreamAddr,
			DeviceName:     r.cfg.EmbeddedDeviceName,
			Passphrase:     r.cfg.EmbeddedPassphrase,
			DisableNetwork: r.cfg.OfflineMode || r.cfg.EmbeddedDisableNetwork,
			Logger:         r.logger,
		})
		if embErr != nil {
			_ = db.Close()
			cancel()
			return StartResult{}, fmt.Errorf("start embedded peerpolis node: %w", embErr)
		}
		embeddedRunning = embStatus.Running
		grpcAddr = embStatus.GRPCAddr
		streamBaseOverride = ""
	}

	if grpcAddr == "" && !r.cfg.OfflineMode && !r.cfg.DisableDaemon {
		grpcAddr = config.EnvDaemonGRPCAddr()
	}
	if grpcAddr == "" {
		grpcAddr = strings.TrimSpace(curSettings.Daemon.GRPCAddr)
	}

	daemonClient := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:              grpcAddr,
		StreamBaseURLOverride: streamBaseOverride,
		ContextDialer:         r.daemonDialer,
		Logger:                r.logger,
		OnEvent: func(eventType string, payload any) {
			// daemon.status carries the G6 guard signal and the probe epoch; gate
			// managed-tracker injection before the UI sees the new status.
			if eventType == "daemon.status" {
				r.syncTrackerInjectionFromDaemonEvent()
				// Copy the optional managers under the router lock: Stop nils them
				// under the same lock while this callback can still fire during
				// daemon-client shutdown (caught by the embedded -race suite).
				r.mu.RLock()
				debridSource := r.debridSource
				availability := r.availability
				offlineStore := r.offlineStore
				daemonClient := r.daemonClient
				r.mu.RUnlock()
				if debridSource != nil {
					debridSource.Notify()
				}
				if availability != nil {
					if st, ok := payload.(daemon.DaemonStatus); ok {
						availability.OnDaemonStatus(st)
						if st.Connected {
							go r.backfillOfflinePinProvenance(rootCtx, offlineStore, daemonClient)
						}
					}
				}
			}
			_ = r.Emit(eventType, payload)
		},
	})
	addonHTTPClient := &http.Client{Timeout: 20 * time.Second}
	addonUserAgent := metadata.DefaultUserAgent(version.Release())
	providerLoader := resolvers.NewStoreProviderLoader(addonsStore, addonHTTPClient, addonUserAgent).WithLogger(r.logger)
	metainfoCache := resolvers.NewMetaInfoCache(filepath.Join(paths.CacheDir, "metainfo"))
	providerLoader.WithMetaInfoCache(metainfoCache)
	metainfoLookup := resolvers.NewMetaInfoLookup(metainfoCache, providerLoader, r.logger)
	r.metainfoCache = metainfoCache
	r.metainfoLookup = metainfoLookup
	streamResolver := resolvers.NewStreamResolver(daemonClient, curSettings.Playback.QualityProfile)
	streamResolver.SetSourceAffinityStore(libStore)
	streamResolver.SetLogger(r.logger)
	streamResolver.SetTrackerProvider(trackerRuntime)
	streamResolver.SetTrackerObserver(trackerRuntime)
	streamResolver.SetTrackerInjectionEnabled(false)
	streamResolver.SetDebugManager(debugMgr)
	streamResolver.SetDownloadHTTPClient(addonHTTPClient, addonUserAgent)
	streamResolver.SetPreferences(
		curSettings.Playback.QualityProfile,
		curSettings.Playback.PreferPeerPolisGroups,
		curSettings.Playback.ExternalFallbackMode,
	)
	streamResolver.SetSourceOrder(curSettings.Playback.SourceOrder)
	streamResolver.SetMinTorrentSeeders(curSettings.Playback.WeakTorrentMinSeeders)
	streamResolver.SetOfflinePinLookup(offlineStore)
	streamResolver.SetExternalProviderLoader(providerLoader)
	streamResolver.SetMetaInfoCache(metainfoCache)
	debridAvailability := library.NewDebridAvailabilityStore(db)
	reg, regErr := buildDebridRegistry(curSettings, addonUserAgent, nil)
	if regErr == nil {
		streamResolver.SetDebridRegistry(reg)
	} else {
		r.logger.Warn("debrid registry initialization failed", "error", regErr)
		reg = &resolvers.DebridProviderRegistry{}
	}
	streamResolver.SetDebridPreferences(curSettings.Debrid.Enabled, curSettings.Playback.PreferDebridOverSwarm)
	debridSvc := streamResolver.DebridService()
	debridSvc.SetCache(debridAvailability)
	debridSvc.SetLogger(r.logger)
	sourceMgr := newDebridSourceManager(daemonClient, settingsStore, r.logger, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	sourceMgr.SetMetainfoLookup(metainfoLookup, func() bool {
		return settingsStore.Get().DebridSource.IndexerMetainfoLookup
	})
	if reg != nil {
		sourceMgr.SetRegistry(reg)
	}
	prefetchMgr := resolvers.NewPrefetchManager(streamResolver, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	prefetchMgr.SetPreferences(resolvers.PrefetchPreferences{
		Enabled:      curSettings.Playback.PrefetchEnabled,
		Tier4Enabled: curSettings.Playback.PrefetchTier4,
		AllowMetered: curSettings.Network.PrefetchOnMetered,
	})
	streamResolver.SetPrefetchManager(prefetchMgr)
	partyMgr := daemon.NewPartySessionManager(
		daemonClient,
		newPartyStreamAdapter(streamResolver, daemonClient),
		func(eventType string, payload any) {
			_ = r.Emit(eventType, payload)
		},
		r.logger,
	)
	localFallback := metadata.NewPeerPolisLocalFallback(daemonClient)

	httpClient := metadata.NewRateLimitedHTTPClient(version.Release(), nil)
	artworkCache := metadata.NewArtworkCache(paths.ArtworkDir, httpClient)
	initialOffline := r.cfg.OfflineMode || curSettings.Network.OfflineModeForced
	aggregator := metadata.NewAggregator(metadata.AggregatorOptions{
		Version:               version.Release(),
		Endpoints:             r.cfg.Endpoints,
		Settings:              curSettings.Metadata,
		HomeDiscover:          curSettings.HomeDiscover,
		Cache:                 metaCache,
		Artwork:               artworkCache,
		HTTPClient:            httpClient,
		LocalFallback:         localFallback,
		KnownEntities:         newKnownEntitySource(libStore),
		AvailabilityAnnotator: streamResolver,
		OfflineMode:           initialOffline,
		Logger:                r.logger,
	})

	endpoints := r.cfg.Endpoints.MergeDefaults()
	acoustidClient := metadata.NewAcoustIDClient(endpoints.AcoustID, curSettings.AcoustID.APIKey, curSettings.AcoustID.FpcalcPath, httpClient)

	isOfflineFn := func() bool {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		return dec.EffectiveOffline
	}
	// UI M79: credentials live in the OS keyring (or an explicitly consented 0600
	// file), never in settings.json or the C-ABI payload.
	var scrobbleSecretStore secretstore.Store
	if r.cfg.SecretStore != nil {
		scrobbleSecretStore = r.cfg.SecretStore
	} else {
		scrobbleSecretStore = secretstore.Resolve(paths.ConfigDir, func() bool {
			return settingsStore.Get().Scrobble.AllowFileSecretFallback
		})
	}
	scrobbleSecrets := metadata.NewCachedSecrets(scrobbleSecretStore)
	r.migrateLegacyScrobbleSecrets(rootCtx, settingsStore, scrobbleSecretStore, scrobbleSecrets)

	appCredential, appCredentialErr := metadata.ResolveAppCredential(paths.ConfigDir)
	if appCredentialErr != nil {
		// Never echo the credential; the error only names the file and the rule.
		r.logWarn("scrobble application credential is unusable; Last.fm connect is disabled", "error", appCredentialErr)
	}
	var scrobbleAuth *metadata.ScrobbleAuth
	scrobbler := metadata.NewScrobbler(metadata.ScrobblerOptions{
		ListenBrainzBaseURL: endpoints.ListenBrainz,
		LastFMBaseURL:       endpoints.LastFM,
		HTTPClient:          httpClient,
		Store:               scrobbleStore,
		Settings:            curSettings.Scrobble,
		Secrets:             scrobbleSecrets,
		AppCredential:       appCredential,
		IsOffline:           isOfflineFn,
		OnSessionExpired: func(reason string) {
			if scrobbleAuth != nil {
				scrobbleAuth.MarkSessionExpired(reason)
			}
		},
		OnCredentialFailure: func(state, reason string) {
			if scrobbleAuth != nil {
				scrobbleAuth.MarkCredentialFailure(state, reason)
			}
		},
	})
	scrobbleAuth = metadata.NewScrobbleAuth(metadata.ScrobbleAuthOptions{
		HTTPClient:    httpClient,
		LastFMBaseURL: endpoints.LastFM,
		AppCredential: appCredential,
		Secrets:       scrobbleSecrets,
		Store:         scrobbleSecretStore,
		Queue:         scrobbleStore,
		Emit: func(eventType string, payload any) {
			_ = r.Emit(eventType, payload)
		},
	})
	hashtagStore := library.NewHashtagStore(db)
	trackSourceCache := library.NewTrackSourceCache(db)
	radioGen := metadata.NewRadioGenerator(metadata.RadioOptions{
		ListenBrainz:  aggregator.ListenBrainzClient(),
		MusicBrainz:   aggregator.MusicBrainzClient(),
		LocalFallback: localFallback,
		History:       libStore,
		Annotator:     streamResolver,
		IsOffline: func() bool {
			_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
			if dec.EffectiveOffline {
				return true
			}
			return r.cfg.OfflineMode && strings.TrimSpace(r.cfg.Endpoints.ListenBrainz) == ""
		},
		Settings:       func() config.MetadataSettings { return settingsStore.Get().Metadata },
		Enrichers:      metadata.NewEnricherSuite(endpoints, httpClient, metaCache),
		Secrets:        scrobbleSecrets,
		Hashtags:       hashtagStore,
		YouTubeAutomix: &radioYouTubeAutomixSource{client: daemonClient, cache: trackSourceCache},
	})

	activeDownloads := r.activeDownloads
	if activeDownloads == nil {
		activeDownloads = newActiveDownloadRegistry()
		r.activeDownloads = activeDownloads
	}
	effectiveOfflineDir := settingsStore.Get().EffectiveOfflineDir(paths.OfflineDir)
	if vErr := library.ValidateOfflineDirPath(effectiveOfflineDir); vErr != nil {
		r.logger.Warn("offline directory override is invalid; using the default", "error", vErr)
		effectiveOfflineDir = paths.OfflineDir
	}
	mirrorStore := library.NewMirrorStore(db)
	effectiveMirrorDir := curSettings.EffectiveMirrorDir(paths.MirrorDir)
	if vErr := library.ValidateMirrorDirPath(effectiveMirrorDir); vErr != nil {
		r.logger.Warn("mirror directory override is invalid; using the default", "error", vErr)
		effectiveMirrorDir = paths.MirrorDir
	}
	mirrorMgr := library.NewMirrorManager(
		mirrorStore,
		effectiveMirrorDir,
		curSettings.Mirror.Enabled,
		curSettings.Mirror.MaxBytes,
	).
		WithOfflineStore(offlineStore).
		WithRemoteMode(r.isRemoteMirrorMode).
		WithTrustedOrigins(r.trustedStreamOrigins).
		WithActiveContentIDs(r.activeMirrorContentIDs)
	r.mirrorStore = mirrorStore
	r.mirrorMgr = mirrorMgr

	ytMetaStore := library.NewYouTubeMetaStore(db)
	r.ytMetaStore = ytMetaStore
	offlineMgr := library.NewOfflinePinManager(
		offlineStore,
		effectiveOfflineDir,
		&resolverOfflineAdapter{resolver: streamResolver, trustedOrigins: r.trustedStreamOrigins},
		daemonClient,
		func(eventType string, payload any) {
			_ = r.Emit(eventType, payload)
		},
	).
		WithLibraryPinner(newDaemonLibraryPinner(daemonClient).WithYouTubeMetaStore(ytMetaStore)).
		WithMirror(mirrorMgr).
		WithTrustedOrigins(r.trustedStreamOrigins).
		WithTrackObserver(activeDownloads.OnOfflineTrackUpdate).
		WithTransferCloser(func(ctx context.Context, transferID string) error {
			if r.isPlaybackTransfer(transferID) || daemonClient == nil || !daemonClient.IsConnected() {
				return nil
			}
			_, err := daemonClient.CloseTransfer(ctx, &pbv1.CloseTransferRequest{TransferId: transferID, DropCache: false})
			return err
		})

	tier0Sync := library.NewTier0SyncManager(
		libStore,
		daemonClient,
		paths.Tier0SyncDir,
		filepath.Join(paths.CacheDir, "tier0-remote"),
	).WithNetworkPolicy(func() config.NetworkPolicyDecision {
		_, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		return dec
	})

	// UI M21: the album-source resolver and the source/result store must exist before the
	// album cache manager starts so the coherent warm planner can be wired before Start.
	// The router fields assigned below reuse these exact instances (no duplicate stores).
	// Start deliberately performs no Kick: recovery jobs run on the first later kick, once
	// every dependency below has been assigned.
	albumSourceResolver := resolvers.NewAlbumSourceResolver(streamResolver).WithInspectCache(
		resolvers.NewInspectCache(filepath.Join(paths.CacheDir, "album_inspect"), func() string {
			// UI Milestone 60.1: bind the persisted inspection cache to this
			// daemon instance. A version or node/user change starts a new
			// generation; "local" covers embedded/offline runs.
			if daemonClient == nil {
				return "local"
			}
			st := daemonClient.Status()
			if !st.Connected || strings.TrimSpace(st.Version) == "" {
				return "local"
			}
			identity := strings.TrimSpace(st.Version)
			if id := strings.TrimSpace(st.NodePeerID); id != "" {
				return identity + "|" + id
			}
			if id := strings.TrimSpace(st.UserID); id != "" {
				return identity + "|" + id
			}
			return identity
		}),
	)
	sourceSessions := newSourceSessionStore()

	albumCacheMgr := library.NewAlbumCacheManager(library.NewAlbumCacheStore(db), &albumWarmAdapter{resolver: streamResolver})
	albumCacheMgr.WithTracklists(&albumTracklistAdapter{agg: aggregator})
	albumCacheMgr.WithPinLookup(func(ctx context.Context, spec library.OfflineTrackSpec) (bool, error) {
		pin, ok, err := offlineStore.FindPinnedTrack(ctx, spec.TrackKey, spec.RecordingMBID, spec.ArtistName, spec.Title)
		return ok && pin != nil, err
	})
	albumCacheMgr.WithPolicy(func() (bool, bool) {
		state, dec, _ := r.currentNetworkDecision(settingsStore, netTracker)
		metered := config.NormalizeConnectionType(state.ConnectionType) == config.ConnMetered &&
			settingsStore.Get().Network.WiFiOnlyAlbumCache
		return dec.EffectiveOffline, metered
	})
	albumCacheMgr.WithPinPriority(func() bool {
		return offlineMgr.Busy() || activeDownloads.HasAnyUserDownload()
	})
	albumCacheMgr.WithAlbumActiveCheck(func(albumKey, albumMBID string) bool {
		return activeDownloads.HasActiveAlbum(albumKey, albumMBID)
	})
	albumCacheMgr.WithEnabled(func() bool { return settingsStore.Get().Playback.AlbumAutoCache })
	albumCacheMgr.WithSourcePlanner(r.newAlbumCacheSourcePlanner(albumSourceResolver, sourceSessions, streamResolver))
	albumCacheMgr.WithEmitter(func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	albumCacheMgr.Start(rootCtx)

	transferWatcher := daemon.NewTransferWatcher(daemonClient, r.logger, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	// UI M19: Debrid cloud-cache jobs, telemetry and handoff.
	debridCloudStore := library.NewDebridCloudJobStore(db)
	debridContentStore := library.NewDebridContentStore(db)
	contentSink := newDebridContentSink(debridContentStore)
	debridStatsStore := library.NewDebridStatsStore(db)
	debridMetrics := resolvers.NewDebridMetrics()
	_ = debridMetrics.Load(rootCtx, debridStatsStore)

	telemetryHub := newTransferTelemetryHub(transferWatcher, offlineMgr, offlineStore, prefetchMgr, albumCacheMgr, daemonClient, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	}, debridMetrics)
	r.telemetry = telemetryHub
	cloudMgr := resolvers.NewDebridCloudManager(resolvers.DebridCloudDeps{
		Store: debridCloudStore,
		Providers: func() []resolvers.DebridProvider {
			return debridSvc.RegistryProviders()
		},
		Settings: func() resolvers.DebridCloudRuntime {
			cur := settingsStore.Get()
			cloud := config.NormalizeCloud(cur.Debrid.Cloud)
			return resolvers.DebridCloudRuntime{
				Enabled: cur.Debrid.Enabled, Mode: cloud.Mode,
				MaxConcurrentJobs: cloud.MaxConcurrentJobs, PerProviderCap: cloud.PerProviderCap,
				AutoDownloadAfterCache: cloud.AutoDownloadAfterCache,
			}
		},
		Metrics: debridMetrics,
		Logger:  r.logger,
		Inspect: func(ctx context.Context, req resolvers.CloudInspectRequest) (resolvers.CloudInspectResult, error) {
			return inspectForCloud(ctx, daemonClient, req)
		},
		Emit: func(eventType string, payload any) {
			if eventType == "debrid.cloud.updated" {
				r.onDebridCloudEvent(payload)
			}
			_ = r.Emit(eventType, payload)
		},
		ActiveTransfer: func(id string) bool {
			if transferWatcher == nil || !transferWatcher.Active() {
				return false
			}
			st, ok := transferWatcher.StatusFor(id)
			return ok && !isTerminalTransfer(st.GetState())
		},
		CloseTransfer: func(ctx context.Context, transferID string) bool {
			if daemonClient == nil || !daemonClient.IsConnected() {
				return false
			}
			_, err := daemonClient.CloseTransfer(ctx, &pbv1.CloseTransferRequest{TransferId: transferID, DropCache: false})
			return err == nil
		},
		CancelHandoffScope: func(jobID, scopeKey string) {
			cancelCloudHandoffScope(offlineMgr, jobID, scopeKey)
		},
		Mapping:   contentSink,
		Persister: debridStatsStore,
		Handoff:   newCloudHandoffSink(streamResolver, offlineMgr, daemonClient),
	})
	regWithMetrics, regMetricsErr := buildDebridRegistry(curSettings, addonUserAgent, debridMetrics)
	if regMetricsErr == nil {
		reg = regWithMetrics
		streamResolver.SetDebridRegistry(reg)
	}
	cloudMgr.SetRegistry(reg)
	debridSvc.SetCloudJobs(debridCloudStore)
	debridSvc.SetMetrics(debridMetrics)
	debridSvc.SetContentRecorder(&debridPlaybackRecorder{content: debridContentStore})
	warmMgr := newDebridWarmManager(debridWarmDeps{
		content: debridContentStore, jobs: debridCloudStore, cloud: cloudMgr,
		debrid: debridSvc, settings: settingsStore, logger: r.logger,
		emit: func(eventType string, payload any) { _ = r.Emit(eventType, payload) },
	})
	warmMgr.Start(rootCtx)
	albumWarmupMgr := newAlbumWarmupManager(albumWarmupDeps{
		prefetch:        prefetchMgr,
		store:           library.NewAlbumWarmupStore(db),
		settings:        settingsStore,
		resolver:        streamResolver,
		albumCache:      albumCacheMgr,
		pins:            offlineStore,
		activeAlbum:     activeDownloads.HasActiveAlbum,
		daemonConnected: func() bool { return daemonClient != nil && daemonClient.IsConnected() },
		emit:            func(eventType string, payload any) { _ = r.Emit(eventType, payload) },
	})
	albumWarmupMgr.Start(rootCtx)
	libraryMigration := library.NewLibraryMigrationStore(db)
	r.libraryMigration = libraryMigration
	r.downloadsStore = library.NewDownloadSessionStore(db)
	_, _ = r.downloadsStore.MarkActiveInterrupted(rootCtx)
	r.availability = newAvailabilityTracker(func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	go daemonClient.PumpYouTubeJobEvents(rootCtx, 250, r.onYouTubeJobEvent)
	transferWatcher.WithObserver(func(kind string, st *pbv1.TransferStatus) {
		prefetchMgr.OnTransferStatus(kind, st)
		telemetryHub.OnTransfer(kind, st)
		if r.availability != nil {
			r.availability.OnTransfer(kind, st)
		}
	})
	offlineMgr.WithEmitter(func(eventType string, payload any) {
		if eventType == "offline.progress" {
			if ev, ok := payload.(library.OfflineProgressEvent); ok {
				enriched, forward := telemetryHub.OnOffline(ev)
				if !forward {
					return
				}
				payload = enriched
			}
		}
		_ = r.Emit(eventType, payload)
	})
	prefetchMgr.WithEmitter(func(eventType string, payload any) {
		switch eventType {
		case "prefetch.provider_error":
			if pressure, ok := payload.(resolvers.ProviderPressure); ok {
				albumWarmupMgr.OnProviderPressure(pressure)
			}
			return // internal only; never forwarded to QML
		case "prefetch.updated":
			if update, ok := payload.(resolvers.PrefetchUpdate); ok {
				albumWarmupMgr.OnPrefetchUpdate(update)
			}
		}
		telemetryHub.OnPrefetch(eventType, payload)
		_ = r.Emit(eventType, payload)
	})
	albumCacheMgr.WithEmitter(func(eventType string, payload any) {
		telemetryHub.OnAlbumCache(eventType, payload)
		_ = r.Emit(eventType, payload)
	})

	r.applyEffectiveNetworkPolicy(settingsStore, netTracker, streamResolver, aggregator)

	streamResolver.SetTrackSourceCache(trackSourceCache)
	streamResolver.SetAlbumTracksLookup(func(lookupCtx context.Context, albumMBID, artistName, albumTitle string) []metadata.TrackMeta {
		if strings.TrimSpace(albumMBID) == "" || aggregator == nil {
			return nil
		}
		alb, aerr := aggregator.GetAlbum(lookupCtx, albumMBID)
		if aerr != nil || alb == nil || len(alb.Tracks) == 0 {
			return nil
		}
		return alb.Tracks
	})

	r.ctx = rootCtx
	r.cancel = cancel
	r.paths = paths
	// UI M68: mirror the crash-reporting consent to the marker the C++ handler
	// reads before any RPC reply can arrive (and clean up on withdrawal).
	r.syncDesktopCrashConsent(settingsStore.Get().Desktop.CrashReportsEnabled)
	r.settingsStore = settingsStore
	r.netTracker = netTracker
	r.db = db
	r.libraryStore = libStore
	r.hashtagStore = hashtagStore
	r.searchHistoryStore = searchHistoryStore
	r.audioPrefsStore = audioPrefsStore
	r.replayGainIndexer = library.NewReplayGainIndexer(audioPrefsStore, offlineStore, mirrorStore, library.NewFFmpegLoudnessProbe())
	r.playbackStateStore = playbackStateStore
	r.playbackComforts = newPlaybackComforts(settingsStore, r.Emit)
	r.offlineStore = offlineStore
	r.offlineMgr = offlineMgr
	r.debridAvailability = debridAvailability
	r.debridCloudStore = debridCloudStore
	r.debridContentStore = debridContentStore
	r.trackSourceCache = trackSourceCache
	r.discographyStore = library.NewDiscographyStore(db)
	r.debridWarm = warmMgr
	r.debridStatsStore = debridStatsStore
	r.debridMetrics = debridMetrics
	r.debridCloud = cloudMgr
	r.albumCache = albumCacheMgr
	r.albumWarmup = albumWarmupMgr
	r.albumSources = albumSourceResolver
	r.sourceSessions = sourceSessions
	r.prefetchMgr = prefetchMgr
	r.transferWatcher = transferWatcher
	r.scrobbleStore = scrobbleStore
	r.scrobbleAuth = scrobbleAuth
	r.tier0Sync = tier0Sync
	r.addonsStore = addonsStore
	r.trackerStore = trackerStore
	r.trackerRuntime = trackerRuntime
	r.addonHTTPClient = addonHTTPClient
	r.embeddedCtrl = embeddedCtrl
	r.daemonClient = daemonClient
	// UI M70: the local remote-playback policy and controller allow-list are
	// announced by the player stream the daemon client opens per session.
	daemonClient.SetRemotePlayerEnabled(curSettings.RemoteControl.Enabled)
	daemonClient.SetRemotePlayerGrants(remoteGrantsFromSettings(curSettings.RemoteControl.Consents))
	daemonClient.SetRemotePlayerHandler(remotePlayerEventHandler{router: r})
	r.castMgr = newCastManager(daemonCastClient{client: daemonClient}, settingsStore, r.logger, func(eventType string, payload any) {
		_ = r.Emit(eventType, payload)
	})
	r.castMgr.setLocalLibrary(newStoreCastLocalLibrary(offlineStore, offlineMgr, mirrorStore, mirrorMgr))
	r.castMgr.setArtworkDir(paths.ArtworkDir)
	r.daemonConnectedFn = func() bool { return daemonClient != nil && daemonClient.IsConnected() }
	r.debridSource = sourceMgr
	r.partyMgr = partyMgr
	r.resolver = streamResolver
	r.aggregator = aggregator
	r.acoustidClient = acoustidClient
	r.scrobbler = scrobbler
	r.radioGen = radioGen
	r.startedAt = time.Now().UTC()
	r.started = true

	// Launch non-blocking background daemon connection unless explicitly disabled
	// or running in hermetic offline_mode with no explicit daemon address.
	shouldAutoConnect := embeddedRunning || (!r.cfg.DisableDaemon && (!r.cfg.OfflineMode || strings.TrimSpace(r.cfg.DaemonAddr) != "" || strings.TrimSpace(curSettings.Daemon.GRPCAddr) != ""))
	if shouldAutoConnect {
		daemonClient.Start(rootCtx)
		transferWatcher.Start(rootCtx)
	}
	r.backfillOfflinePinProvenance(rootCtx, offlineStore, daemonClient)
	cloudMgr.Start(rootCtx)
	sourceMgr.Start(rootCtx)
	// UI Milestone 75.1: keep this device's offline inventory published to the
	// Tier 0 self-group so other devices can show it (Core M42).
	r.inventoryPublisherWG.Add(1)
	go func() {
		defer r.inventoryPublisherWG.Done()
		r.offlineInventoryPublisher(rootCtx)
	}()

	res := StartResult{
		App:               AppName,
		Version:           version.Version,
		GoVersion:         runtime.Version(),
		ABIVersion:        ABIVersion,
		StartedAtUnixMS:   r.startedAt.UnixMilli(),
		EmbeddedSupported: embedded.Supported(),
		EmbeddedRunning:   embeddedRunning,
		DebugMode:         debugMgr.IsEnabled(),
		DebugLogFile:      paths.DebugLogFile,
	}

	daemonAddrLog := grpcAddr
	if daemonAddrLog == "" {
		daemonAddrLog = "auto"
	}
	r.logger.Info("peerpolis music core started",
		"version", res.Version,
		"go_version", res.GoVersion,
		"abi_version", res.ABIVersion,
		"cache_dir", paths.CacheDir,
		"daemon_addr", daemonAddrLog,
		"offline_mode", r.cfg.OfflineMode,
		"embedded_running", embeddedRunning,
		"debug_mode", res.DebugMode,
		"debug_log_file", res.DebugLogFile,
	)

	return res, nil
}

// Stop cancels all active Go contexts, closes/checkpoints SQLite, and disables event delivery.
func (r *Router) Stop() {
	// Stop the inventory publisher before any store or daemon field is cleared:
	// a publish reads those fields and must not race the shutdown sequence.
	r.mu.RLock()
	earlyCancel := r.cancel
	r.mu.RUnlock()
	if earlyCancel != nil {
		earlyCancel()
	}
	r.inventoryPublisherWG.Wait()
	// UI M96: cancel in-flight progressive catalog jobs and wait for their
	// goroutines before tearing down stores and closing SQLite.
	r.stopProgressiveCatalog()

	if r.debridSource != nil {
		r.debridSource.Close()
	}
	if r.debridWarm != nil {
		r.debridWarm.Stop()
	}
	if r.debridCloud != nil {
		r.debridCloud.Stop()
	}
	if r.telemetry != nil {
		r.telemetry.Stop()
	}
	if r.candidateCache != nil {
		r.candidateCache.Clear()
	}
	if r.sourceSessions != nil {
		r.sourceSessions.Clear()
	}
	if r.transferWatcher != nil {
		r.transferWatcher.Stop()
	}
	if r.albumCache != nil {
		r.albumCache.Stop()
	}
	if r.albumWarmup != nil {
		r.albumWarmup.Stop()
	}
	if r.prefetchMgr != nil {
		r.prefetchMgr.CancelAll()
	}
	r.searchMu.Lock()
	for _, flight := range r.searchFlights {
		if flight.cancel != nil {
			flight.cancel()
		}
	}
	r.searchFlights = nil
	r.searchCache = make(map[searchCacheKey]*searchCacheEntry)
	r.searchLRU = list.New()
	r.searchCacheGen++
	r.searchMu.Unlock()

	r.resolveInflightMu.Lock()
	for _, resolveCancel := range r.resolveInflight {
		resolveCancel()
	}
	r.resolveInflight = make(map[string]context.CancelFunc)
	r.resolveInflightMu.Unlock()

	r.mu.Lock()
	cancel := r.cancel
	db := r.db
	comforts := r.playbackComforts
	debridStatsStore := r.debridStatsStore
	debridMetrics := r.debridMetrics
	embeddedCtrl := r.embeddedCtrl
	daemonClient := r.daemonClient
	castMgr := r.castMgr
	partyMgr := r.partyMgr
	debugMgr := r.debugMgr
	wasStarted := r.started
	r.started = false
	r.cancel = nil
	r.ctx = nil
	r.emitter = nil
	r.db = nil
	r.debugMgr = nil
	r.libraryStore = nil
	r.hashtagStore = nil
	r.searchHistoryStore = nil
	r.audioPrefsStore = nil
	r.replayGainIndexer = nil
	r.playbackStateStore = nil
	r.playbackComforts = nil
	r.offlineStore = nil
	r.offlineMgr = nil
	r.mirrorStore = nil
	r.mirrorMgr = nil
	r.scrobbleStore = nil
	r.tier0Sync = nil
	r.addonsStore = nil
	r.trackerStore = nil
	r.trackerRuntime = nil
	r.addonHTTPClient = nil
	r.embeddedCtrl = nil
	r.daemonClient = nil
	r.castMgr = nil
	r.daemonConnectedFn = nil
	r.debridSource = nil
	r.partyMgr = nil
	r.resolver = nil
	r.aggregator = nil
	r.acoustidClient = nil
	r.scrobbler = nil
	r.radioGen = nil
	r.candidateCache = nil
	r.telemetry = nil
	r.albumWarmup = nil
	r.albumSources = nil
	r.sourceSessions = nil
	r.downloadsStore = nil
	r.playbackMu.Lock()
	r.playbackTransfers = nil
	r.activeMirrorContentID = ""
	r.activeMirrorPath = ""
	r.playbackMu.Unlock()
	r.netTracker = nil
	r.settingsStore = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if comforts != nil {
		comforts.Stop()
	}
	r.discographyWG.Wait()
	r.mu.Lock()
	r.discographyStore = nil
	r.mu.Unlock()
	// Close party session manager before daemonClient so WatchGroupSession drains and
	// best-effort LeaveGroupSession completes while the gRPC connection is still open.
	if partyMgr != nil {
		partyMgr.Close()
	}
	// UI M66: stop any live renderer before the daemon goes away so a TV never
	// keeps playing a session this process can no longer control.
	if castMgr != nil {
		castMgr.Close()
	}
	// Close daemonClient before stopping the embedded node so gRPC WatchEvents and
	// client streams drain cleanly before the in-process gRPC server shuts down.
	if daemonClient != nil {
		if err := daemonClient.Close(); err != nil {
			r.logger.Warn("close daemon client", "error", err)
		}
	}
	if embeddedCtrl != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := embeddedCtrl.Stop(stopCtx); err != nil {
			r.logger.Warn("stop embedded peerpolis node", "error", err)
		}
		stopCancel()
	}
	if debridMetrics != nil && debridStatsStore != nil {
		_ = debridMetrics.Flush(context.Background(), debridStatsStore)
	}
	if db != nil {
		if err := db.Close(); err != nil {
			r.logger.Warn("close sqlite db", "error", err)
		}
	}
	if wasStarted {
		r.logger.Info("peerpolis music core stopped")
	}
	if debugMgr != nil {
		_ = debugMgr.Close()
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
	paths := r.paths
	agg := r.aggregator
	store := r.settingsStore
	netTracker := r.netTracker
	libStore := r.libraryStore
	hashtagStore := r.hashtagStore
	trackSourceCache := r.trackSourceCache
	searchHistoryStore := r.searchHistoryStore
	audioPrefsStore := r.audioPrefsStore
	replayGainIndexer := r.replayGainIndexer
	playbackStateStore := r.playbackStateStore
	comforts := r.playbackComforts
	offlineStore := r.offlineStore
	offlineMgr := r.offlineMgr
	tier0Sync := r.tier0Sync
	addonsStore := r.addonsStore
	trackerStore := r.trackerStore
	trackerRuntime := r.trackerRuntime
	addonHTTPClient := r.addonHTTPClient
	embeddedCtrl := r.embeddedCtrl
	daemonClient := r.daemonClient
	partyMgr := r.partyMgr
	resolver := r.resolver
	acoustidClient := r.acoustidClient
	scrobbler := r.scrobbler
	radioGen := r.radioGen
	debugMgr := r.debugMgr
	r.mu.RUnlock()

	if !started {
		return EncodeError(errors.New("core is not started"))
	}

	callCtx, cancelCall := deriveCallContext(ctx, baseCtx)
	defer cancelCall()

	trackerDepsValue := trackerDeps{
		store:    trackerStore,
		settings: store,
		runtime:  trackerRuntime,
		resolver: resolver,
		daemon:   daemonClient,
	}

	trimmedMethod := strings.TrimSpace(method)
	callStart := time.Now()
	respBytes := func() []byte {
		switch trimmedMethod {
		case "core.ping":
			return r.handlePing(callCtx, reqJSON, startedAt)
		case "core.version":
			return r.handleVersion(callCtx, reqJSON)
		case "embedded.status":
			return r.handleEmbeddedStatus(embeddedCtrl, reqJSON)
		case "embedded.start":
			return r.handleEmbeddedStart(callCtx, baseCtx, embeddedCtrl, daemonClient, paths, reqJSON)
		case "embedded.stop":
			return r.handleEmbeddedStop(callCtx, embeddedCtrl, reqJSON)
		case "daemon.status":
			return r.handleDaemonStatus(daemonClient, trackerDepsValue, reqJSON)
		case "daemon.reconnect":
			return r.handleDaemonReconnect(baseCtx, daemonClient, store, resolver, trackerRuntime, reqJSON)
		case "stream.resolve":
			return r.handleStreamResolve(callCtx, resolver, audioPrefsStore, reqJSON)
		case "stream.openCandidate":
			return r.handleStreamOpenCandidate(callCtx, resolver, reqJSON)
		case "audio.eq.presets.list":
			return r.handleAudioEQPresetsList(callCtx, audioPrefsStore, reqJSON)
		case "audio.eq.presets.save":
			return r.handleAudioEQPresetsSave(callCtx, audioPrefsStore, reqJSON)
		case "audio.eq.presets.delete":
			return r.handleAudioEQPresetsDelete(callCtx, audioPrefsStore, store, reqJSON)
		case "audio.eq.deviceBindings.list":
			return r.handleAudioEQDeviceBindingsList(callCtx, audioPrefsStore, reqJSON)
		case "audio.eq.deviceBindings.set":
			return r.handleAudioEQDeviceBindingsSet(callCtx, audioPrefsStore, reqJSON)
		case "audio.eq.deviceBindings.remove":
			return r.handleAudioEQDeviceBindingsRemove(callCtx, audioPrefsStore, reqJSON)
		case "audio.eq.resolveForDevice":
			return r.handleAudioEQResolveForDevice(callCtx, audioPrefsStore, store, reqJSON)
		case "audio.replaygain.get":
			return r.handleAudioReplayGainGet(callCtx, audioPrefsStore, reqJSON)
		case "audio.replaygain.save":
			return r.handleAudioReplayGainSave(callCtx, audioPrefsStore, reqJSON)
		case "audio.replaygain.computeEffective":
			return r.handleAudioReplayGainComputeEffective(callCtx, audioPrefsStore, store, reqJSON)
		case "audio.replaygain.index":
			return r.handleAudioReplayGainIndex(callCtx, replayGainIndexer, reqJSON)
		case "addons.list":
			return r.handleAddonsList(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.http.install":
			return r.handleAddonsHTTPInstall(callCtx, addonsStore, addonHTTPClient, daemonClient, paths, reqJSON)
		case "addons.http.remove":
			return r.handleAddonsHTTPRemove(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.http.toggle":
			return r.handleAddonsHTTPToggle(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.torznab.add":
			return r.handleAddonsTorznabAdd(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.torznab.remove":
			return r.handleAddonsTorznabRemove(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.torznab.toggle":
			return r.handleAddonsTorznabToggle(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.plugins.scan":
			return r.handleAddonsPluginsScan(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.plugins.toggle":
			return r.handleAddonsPluginsToggle(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.reorder":
			return r.handleAddonsReorder(callCtx, addonsStore, daemonClient, paths, reqJSON)
		case "addons.test":
			return r.handleAddonsTest(callCtx, resolver, reqJSON)
		case "catalog.home":
			return r.handleCatalogHome(callCtx, agg, reqJSON)
		case "catalog.search":
			return r.handleCatalogSearch(callCtx, agg, reqJSON)
		case "catalog.artist":
			return r.handleCatalogArtist(callCtx, agg, reqJSON)
		case "catalog.album":
			return r.handleCatalogAlbum(callCtx, agg, reqJSON)
		case "catalog.cancel":
			return r.handleCatalogCancel(reqJSON)
		case "catalog.lyrics":
			return r.handleCatalogLyrics(callCtx, agg, reqJSON)
		case "library.overview":
			return r.handleLibraryOverview(callCtx, libStore, reqJSON)
		case "library.hashtags.status":
			return r.handleLibraryHashtagsStatus(callCtx, hashtagStore, reqJSON)
		case "library.hashtags.list":
			return r.handleLibraryHashtagsList(callCtx, hashtagStore, reqJSON)
		case "library.hashtags.page":
			return r.handleLibraryHashtagsPage(callCtx, hashtagStore, reqJSON)
		case "library.hashtags.forEntities":
			return r.handleLibraryHashtagsForEntities(callCtx, hashtagStore, reqJSON)
		case "library.hashtags.rebuild":
			return r.handleLibraryHashtagsRebuild(callCtx, hashtagStore, reqJSON)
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
		case "library.playlists.exportSave":
			return r.handleLibraryPlaylistsExportSave(callCtx, libStore, reqJSON)
		case "library.playlists.import":
			return r.handleLibraryPlaylistsImport(callCtx, libStore, trackSourceCache, reqJSON)
		case "library.import.preview":
			return r.handleLibraryImportPreview(callCtx, libStore, trackSourceCache, reqJSON)
		case "library.import.apply":
			return r.handleLibraryImportApply(callCtx, libStore, trackSourceCache, reqJSON)
		case "library.playlists.smart.preview":
			return r.handleLibraryPlaylistsSmartPreview(callCtx, libStore, reqJSON)
		case "library.playlists.smart.create":
			return r.handleLibraryPlaylistsSmartCreate(callCtx, libStore, reqJSON)
		case "library.playlists.smart.update":
			return r.handleLibraryPlaylistsSmartUpdate(callCtx, libStore, reqJSON)
		case "library.playlists.smart.get":
			return r.handleLibraryPlaylistsSmartGet(callCtx, libStore, reqJSON)
		case "library.playlists.smart.materialize":
			return r.handleLibraryPlaylistsSmartMaterialize(callCtx, libStore, reqJSON)
		case "library.playlists.move":
			return r.handleLibraryPlaylistsMove(callCtx, libStore, reqJSON)
		case "library.folders.list":
			return r.handleLibraryPlaylistsFoldersList(callCtx, libStore, reqJSON)
		case "library.folders.create":
			return r.handleLibraryPlaylistsFoldersCreate(callCtx, libStore, reqJSON)
		case "library.folders.rename":
			return r.handleLibraryPlaylistsFoldersRename(callCtx, libStore, reqJSON)
		case "library.folders.move":
			return r.handleLibraryPlaylistsFoldersMove(callCtx, libStore, reqJSON)
		case "library.folders.delete":
			return r.handleLibraryPlaylistsFoldersDelete(callCtx, libStore, reqJSON)
		case "library.ratings.get":
			return r.handleLibraryRatingsGet(callCtx, libStore, reqJSON)
		case "library.ratings.set":
			return r.handleLibraryRatingsSet(callCtx, libStore, reqJSON)
		case "library.savedAlbums.list":
			return r.handleLibrarySavedAlbumsList(callCtx, libStore, reqJSON)
		case "library.savedAlbums.toggle":
			return r.handleLibrarySavedAlbumsToggle(callCtx, libStore, reqJSON)
		case "library.followedArtists.list":
			return r.handleLibraryFollowedArtistsList(callCtx, libStore, reqJSON)
		case "library.followedArtists.toggle":
			return r.handleLibraryFollowedArtistsToggle(callCtx, libStore, reqJSON)
		case "library.followedArtists.status":
			return r.handleLibraryFollowedArtistsStatus(callCtx, libStore, reqJSON)
		case "library.history.record":
			return r.handleLibraryHistoryRecord(callCtx, libStore, r.albumCache, r.settingsStore, reqJSON)
		case "library.history.list":
			return r.handleLibraryHistoryList(callCtx, libStore, reqJSON)
		case "library.recentlyPlayed.remove":
			return r.handleRecentlyPlayedRemove(callCtx, libStore, reqJSON)
		case "library.recentlyPlayed.restore":
			return r.handleRecentlyPlayedRestore(callCtx, libStore, reqJSON)
		case "library.history.recentAlbums":
			return r.handleLibraryHistoryRecentAlbums(callCtx, libStore, r.db, r.paths, agg, reqJSON)
		case "search.history.list":
			return r.handleSearchHistoryList(callCtx, searchHistoryStore, store, reqJSON)
		case "search.history.record":
			return r.handleSearchHistoryRecord(callCtx, searchHistoryStore, store, reqJSON)
		case "search.history.remove":
			return r.handleSearchHistoryRemove(callCtx, searchHistoryStore, reqJSON)
		case "search.history.clear":
			return r.handleSearchHistoryClear(callCtx, searchHistoryStore, reqJSON)
		case "search.history.setEnabled":
			return r.handleSearchHistorySetEnabled(callCtx, searchHistoryStore, store, reqJSON)
		case "playback.state.get":
			return r.handlePlaybackStateGet(callCtx, playbackStateStore, store, reqJSON)
		case "playback.state.save":
			return r.handlePlaybackStateSave(callCtx, playbackStateStore, store, reqJSON)
		case "playback.state.clear":
			return r.handlePlaybackStateClear(callCtx, playbackStateStore, reqJSON)
		case "playback.queue.saveAsPlaylist":
			return r.handlePlaybackQueueSaveAsPlaylist(callCtx, libStore, reqJSON)
		case "playback.volume.get":
			return r.handlePlaybackVolumeGet(store, reqJSON)
		case "playback.volume.set":
			return r.handlePlaybackVolumeSet(store, reqJSON)
		case "playback.comforts.get":
			return r.handlePlaybackComfortsGet(comforts, reqJSON)
		case "playback.comforts.set":
			return r.handlePlaybackComfortsSet(comforts, reqJSON)
		case "playback.comforts.sleep_timer.set":
			return r.handlePlaybackComfortsSleepTimerSet(comforts, reqJSON)
		case "playback.comforts.sleep_timer.cancel":
			return r.handlePlaybackComfortsSleepTimerCancel(comforts, reqJSON)
		case "playback.comforts.track_ended":
			return r.handlePlaybackComfortsTrackEnded(comforts, reqJSON)
		case "playback.comforts.presets.adjust":
			return r.handlePlaybackComfortsPresetAdjust(store, reqJSON)
		case "playback.comforts.presets.reset":
			return r.handlePlaybackComfortsPresetReset(store, reqJSON)
		case "continuity.publish":
			return r.handleContinuityPublish(callCtx, daemonClient, store, reqJSON)
		case "continuity.list":
			return r.handleContinuityList(callCtx, daemonClient, store, reqJSON)
		case "continuity.continue":
			return r.handleContinuityContinue(callCtx, daemonClient, store, reqJSON)
		case "continuity.setNeverAsk":
			return r.handleContinuitySetNeverAsk(store, reqJSON)
		case "remote.player.get":
			return r.handleRemoteControlGet(daemonClient, store, reqJSON)
		case "remote.player.set":
			return r.handleRemoteControlSet(daemonClient, store, reqJSON)
		case "remote.player.consentGrant":
			return r.handleRemoteConsentGrant(daemonClient, store, reqJSON)
		case "remote.player.consentDeny":
			return r.handleRemoteConsentDeny(daemonClient, store, reqJSON)
		case "remote.player.consentRevoke":
			return r.handleRemoteConsentRevoke(daemonClient, store, reqJSON)
		case "remote.player.consentRevokeAll":
			return r.handleRemoteConsentRevokeAll(daemonClient, store, reqJSON)
		case "remote.player.statePublish":
			return r.handleRemoteStatePublish(daemonClient, reqJSON)
		case "remote.player.ownerInput":
			return r.handleRemoteOwnerInput(daemonClient, reqJSON)
		case "remote.player.result":
			return r.handleRemoteCommandResult(daemonClient, reqJSON)
		case "cast.status":
			return r.handleCastStatus(callCtx, reqJSON)
		case "cast.devices":
			return r.handleCastDevices(callCtx, reqJSON)
		case "cast.discover":
			return r.handleCastDiscover(callCtx, reqJSON)
		case "cast.prepare":
			return r.handleCastPrepare(callCtx, reqJSON)
		case "cast.connect":
			return r.handleCastConnect(callCtx, reqJSON)
		case "cast.start":
			return r.handleCastStart(callCtx, reqJSON)
		case "cast.transport":
			return r.handleCastTransport(callCtx, reqJSON)
		case "cast.stop":
			return r.handleCastStop(callCtx, reqJSON)
		case "cast.forget":
			return r.handleCastForget(callCtx, reqJSON)
		case "library.sync.status":
			return r.handleLibrarySyncStatus(callCtx, tier0Sync, reqJSON)
		case "library.sync.run":
			return r.handleLibrarySyncRun(callCtx, tier0Sync, reqJSON)
		case "archive.status":
			return r.handleArchiveStatus(callCtx, daemonClient, reqJSON)
		case "archive.search":
			return r.handleArchiveSearch(callCtx, daemonClient, reqJSON)
		case "archive.item":
			return r.handleArchiveItem(callCtx, daemonClient, reqJSON)
		case "archive.plan":
			return r.handleArchivePlan(callCtx, daemonClient, reqJSON)
		case "archive.openStream":
			return r.handleArchiveOpenStream(callCtx, daemonClient, reqJSON)
		case "archive.download":
			return r.handleArchiveDownload(callCtx, daemonClient, reqJSON)
		case "archive.jobs":
			return r.handleArchiveJobs(callCtx, daemonClient, reqJSON)
		case "archive.job":
			return r.handleArchiveJob(callCtx, daemonClient, reqJSON)
		case "archive.cancel":
			return r.handleArchiveCancel(callCtx, daemonClient, reqJSON)
		case "archive.retry":
			return r.handleArchiveRetry(callCtx, daemonClient, reqJSON)
		case "archive.remove":
			return r.handleArchiveRemove(callCtx, daemonClient, reqJSON)
		case "archive.config.get":
			return r.handleArchiveGetConfig(callCtx, daemonClient, reqJSON)
		case "archive.config.set":
			return r.handleArchiveSetConfig(callCtx, daemonClient, reqJSON)
		case "youtube.probe":
			return r.handleYouTubeProbe(callCtx, daemonClient, reqJSON)
		case "youtube.playlist.capability":
			return r.handleYouTubePlaylistCapability(callCtx, daemonClient)
		case "youtube.playlist.resolve":
			return r.handleYouTubePlaylistResolve(callCtx, libStore, trackSourceCache, daemonClient, reqJSON)
		case "youtube.playlist.import":
			return r.handleYouTubePlaylistImport(callCtx, libStore, trackSourceCache, daemonClient, reqJSON)
		case "youtube.install":
			return r.handleYouTubeInstall(callCtx, daemonClient, reqJSON)
		case "youtube.config.get":
			return r.handleYouTubeConfigGet(callCtx, daemonClient, reqJSON)
		case "youtube.config.set":
			return r.handleYouTubeConfigSet(callCtx, daemonClient, reqJSON)
		case "youtube.download.start":
			return r.handleYouTubeDownloadStart(callCtx, daemonClient, reqJSON)
		case "youtube.jobs":
			return r.handleYouTubeJobs(callCtx, daemonClient, reqJSON)
		case "youtube.job":
			return r.handleYouTubeJob(callCtx, daemonClient, reqJSON)
		case "youtube.job.cancel":
			return r.handleYouTubeJobCancel(callCtx, daemonClient, reqJSON)
		case "youtube.job.retry":
			return r.handleYouTubeJobRetry(callCtx, daemonClient, reqJSON)
		case "youtube.download.remove":
			return r.handleYouTubeDownloadRemove(callCtx, daemonClient, reqJSON)
		case "library.playlists.shareToGroup":
			return r.handleLibraryPlaylistsShareToGroup(callCtx, libStore, daemonClient, store, netTracker, paths, reqJSON)
		case "groups.list":
			return r.handleGroupsList(callCtx, daemonClient, reqJSON)
		case "groups.get":
			return r.handleGroupsGet(callCtx, daemonClient, reqJSON)
		case "groups.create":
			return r.handleGroupsCreate(callCtx, daemonClient, reqJSON)
		case "groups.invite":
			return r.handleGroupsInvite(callCtx, daemonClient, reqJSON)
		case "groups.join":
			return r.handleGroupsJoin(callCtx, daemonClient, reqJSON)
		case "groups.members":
			return r.handleGroupsMembers(callCtx, daemonClient, reqJSON)
		case "groups.rotateKey":
			return r.handleGroupsRotateKey(callCtx, daemonClient, reqJSON)
		case "groups.setPoolCap":
			return r.handleGroupsSetPoolCap(callCtx, daemonClient, reqJSON)
		case "groups.contractStatus":
			return r.handleGroupsContractStatus(callCtx, daemonClient, reqJSON)
		case "groups.leases":
			return r.handleGroupsLeases(callCtx, daemonClient, reqJSON)
		case "groups.accounting":
			return r.handleGroupsAccounting(callCtx, daemonClient, reqJSON)
		case "shares.list":
			return r.handleSharesList(callCtx, daemonClient, reqJSON)
		case "shares.add":
			return r.handleSharesAdd(callCtx, daemonClient, store, netTracker, reqJSON)
		case "shares.remove":
			return r.handleSharesRemove(callCtx, daemonClient, reqJSON)
		case "debrid.providers.list":
			return r.handleDebridProvidersList(r.settingsStore, r.daemonClient, reqJSON)
		case "debrid.providers.save":
			return r.handleDebridProvidersSave(callCtx, r.settingsStore, resolver, reqJSON)
		case "debrid.providers.remove":
			return r.handleDebridProvidersRemove(callCtx, r.settingsStore, reqJSON)
		case "debrid.providers.toggle":
			return r.handleDebridProvidersToggle(callCtx, r.settingsStore, reqJSON)
		case "debrid.providers.reorder":
			return r.handleDebridProvidersReorder(callCtx, r.settingsStore, reqJSON)
		case "debrid.test":
			return r.handleDebridTest(callCtx, r.settingsStore, reqJSON)
		case "debrid.transfers":
			return r.handleDebridTransfers(callCtx, resolver, r.transferWatcher, r.daemonClient, reqJSON)
		case "debrid.cloud.submit":
			return r.handleDebridCloudSubmit(callCtx, reqJSON)
		case "debrid.cloud.list":
			return r.handleDebridCloudList(callCtx, reqJSON)
		case "debrid.cloud.status":
			return r.handleDebridCloudStatus(callCtx, reqJSON)
		case "debrid.cloud.cancel":
			return r.handleDebridCloudCancel(callCtx, reqJSON)
		case "debrid.cloud.delete":
			return r.handleDebridCloudDelete(callCtx, reqJSON)
		case "debrid.cloud.settings":
			return r.handleDebridCloudSettingsGet(reqJSON)
		case "debrid.cloud.settings.set":
			return r.handleDebridCloudSettingsSet(reqJSON)
		case "debrid.stats":
			return r.handleDebridStats(reqJSON)
		case "debrid.cache.clear":
			return r.handleDebridCacheClear(callCtx, reqJSON)
		case "debrid.source.status":
			return r.handleDebridSourceStatus(callCtx)
		case "debrid.source.consent.set":
			return r.handleDebridSourceConsentSet(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.serve.set":
			return r.handleDebridSourceServeSet(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.metainfo_dir.set":
			return r.handleDebridSourceMetainfoDirSet(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.indexer_lookup.set":
			return r.handleDebridSourceIndexerLookupSet(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.config.set":
			return r.handleDebridSourceConfigSet(callCtx, reqJSON)
		case "debrid.source.discovery.set":
			return r.handleDebridSourceDiscoverySet(callCtx, reqJSON)
		case "debrid.source.discovery.groups":
			return r.handleDebridSourceDiscoveryGroups(callCtx, reqJSON)
		case "debrid.source.grant.create":
			return r.handleDebridSourceGrantCreate(callCtx, reqJSON)
		case "debrid.source.grant.import":
			return r.handleDebridSourceGrantImport(callCtx, reqJSON)
		case "debrid.source.peers.list":
			return r.handleDebridSourcePeersList()
		case "debrid.source.peers.save":
			return r.handleDebridSourcePeerSave(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.peers.remove":
			return r.handleDebridSourcePeerRemove(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.request":
			return r.handleDebridSourceRequest(callCtx, r.settingsStore, reqJSON)
		case "debrid.source.requests.list":
			return r.handleDebridSourceRequestsList()
		case "debrid.source.request.dismiss":
			return r.handleDebridSourceRequestDismiss(reqJSON)
		case "debrid.source.request.cancel":
			return r.handleDebridSourceRequestCancel(callCtx, reqJSON)
		case "debrid.source.activity.clear":
			return r.handleDebridSourceActivityClear()
		case "transfers.close":
			return r.handleTransfersClose(callCtx, r.daemonClient, reqJSON)
		case "transfers.summary":
			return r.handleTransfersSummary(callCtx, r.telemetry)
		case "stream.prefetch":
			return r.handleStreamPrefetch(r.prefetchMgr, reqJSON)
		case "stream.prefetch.cancel":
			return r.handleStreamPrefetchCancel(r.prefetchMgr, reqJSON)
		case "stream.prefetch.status":
			return r.handleStreamPrefetchStatus(r.prefetchMgr, reqJSON)
		case "album.warmup":
			return r.albumWarmup.handleWarmup(reqJSON)
		case "album.warmup.cancel":
			return r.albumWarmup.handleCancel(reqJSON)
		case "album.sources.resolve":
			return r.handleAlbumSourcesResolve(callCtx, reqJSON)
		case "album.sources.inspect":
			return r.handleAlbumSourcesInspect(callCtx, reqJSON)
		case "album.sources.cancel":
			return r.handleAlbumSourcesCancel(reqJSON)
		case "discography.status":
			return r.handleDiscographyStatus(callCtx, reqJSON)
		case "discography.list":
			return r.handleDiscographyList(callCtx, reqJSON)
		case "discography.clearFinished":
			return r.handleDiscographyClearFinished(callCtx)
		case "cache.trackSources.stats":
			return r.handleTrackSourceCacheStats(callCtx)
		case "cache.trackSources.clear":
			return r.handleTrackSourceCacheClear(callCtx, reqJSON)
		case "cache.album":
			return r.handleCacheAlbum(r.albumCache, reqJSON)
		case "cache.album.status":
			return r.handleCacheAlbumStatus(r.albumCache, reqJSON)
		case "cache.album.cancel":
			return r.handleCacheAlbumCancel(r.albumCache, reqJSON)
		case "globalShares.list":
			return r.handleGlobalSharesList(callCtx, r.daemonClient, reqJSON)
		case "globalShares.preview":
			return r.handleGlobalSharesPreview(callCtx, r.daemonClient, reqJSON)
		case "globalShares.add":
			return r.handleGlobalSharesAdd(callCtx, r.daemonClient, reqJSON)
		case "globalShares.remove":
			return r.handleGlobalSharesRemove(callCtx, r.daemonClient, reqJSON)
		case "globalShares.setOverride":
			return r.handleGlobalSharesSetOverride(callCtx, r.daemonClient, reqJSON)
		case "storage.get":
			return r.handleStorageGet(callCtx, r.daemonClient)
		case "storage.validate":
			return r.handleStorageValidate(callCtx, r.daemonClient, reqJSON)
		case "storage.set":
			return r.handleStorageSet(callCtx, r.daemonClient, reqJSON)
		case "storage.reset":
			return r.handleStorageReset(callCtx, r.daemonClient, reqJSON)
		case "library.config":
			return r.handleLibraryConfig(callCtx)
		case "library.setConfig":
			return r.handleLibrarySetConfig(callCtx, reqJSON)
		case "library.scan":
			return r.handleLibraryScan(callCtx, reqJSON)
		case "library.pins":
			return r.handleLibraryPins(callCtx, reqJSON)
		case "library.availability":
			return r.handleLibraryAvailability(callCtx)
		case "library.availability.buffer":
			return r.handleAvailabilityBuffer(reqJSON)
		case "library.resolve":
			return r.handleLibraryResolve(callCtx, reqJSON)
		case "library.curation.status":
			return r.handleLibraryCurationStatus(callCtx, reqJSON)
		case "library.curation.items":
			return r.handleLibraryCurationItems(callCtx, reqJSON)
		case "library.curation.edit":
			return r.handleLibraryCurationEdit(callCtx, reqJSON)
		case "library.curation.artwork":
			return r.handleLibraryCurationArtwork(callCtx, reqJSON)
		case "library.curation.duplicates":
			return r.handleLibraryCurationDuplicates(callCtx, reqJSON)
		case "library.importLegacy":
			return r.handleLibraryImportLegacy(callCtx, reqJSON)
		case "library.cleanupLegacy":
			return r.handleLibraryCleanupLegacy(callCtx, reqJSON)
		case "library.removeLegacyRoot":
			return r.handleRemoveLegacyRoot(callCtx, reqJSON)
		case "library.migrationStatus":
			return r.handleLibraryMigrationStatus(callCtx)
		case "library.mirror.status":
			return r.handleLibraryMirrorStatus(callCtx, reqJSON)
		case "library.mirror.setConfig":
			return r.handleLibraryMirrorSetConfig(callCtx, reqJSON)
		case "library.mirror.reconcile":
			return r.handleLibraryMirrorReconcile(callCtx, reqJSON)
		case "library.mirror.evict":
			return r.handleLibraryMirrorEvict(callCtx, reqJSON)
		case "library.mirror.items":
			return r.handleLibraryMirrorItems(callCtx, reqJSON)
		case "library.offline.inventory":
			return r.handleLibraryOfflineInventory(callCtx, reqJSON)
		case "library.offline.summary":
			return r.handleLibraryOfflineSummary(callCtx, reqJSON)
		case "library.sources.stats":
			return r.handleLibrarySourceStats(callCtx, reqJSON)
		case "library.files.track":
			return r.handleLibraryFilesTrack(callCtx, reqJSON)
		case "library.files.verify":
			return r.handleLibraryFilesVerify(callCtx, reqJSON)
		case "library.files.remove":
			return r.handleLibraryFilesRemove(callCtx, reqJSON)
		case "channels.list":
			return r.handleChannelsList(callCtx, daemonClient, reqJSON)
		case "channels.create":
			return r.handleChannelsCreate(callCtx, daemonClient, reqJSON)
		case "channels.releases":
			return r.handleChannelsReleases(callCtx, daemonClient, reqJSON)
		case "channels.subscribe":
			return r.handleChannelsSubscribe(callCtx, daemonClient, store, netTracker, reqJSON)
		case "channels.publishRelease":
			return r.handleChannelsPublishRelease(callCtx, daemonClient, store, netTracker, reqJSON)
		case "channels.recentReleases":
			return r.handleChannelsRecentReleases(callCtx, daemonClient, reqJSON)
		case "offline.pin":
			return r.handleOfflinePin(callCtx, offlineMgr, resolver, libStore, agg, reqJSON)
		case "offline.cancel":
			return r.handleOfflineCancel(callCtx, offlineMgr, offlineStore, reqJSON)
		case "offline.pause":
			return r.handleOfflinePause(callCtx, reqJSON)
		case "offline.resume":
			return r.handleOfflineResume(callCtx, reqJSON)
		case "offline.dismiss":
			return r.handleOfflineDismiss(r.offlineMgr, r.telemetry, reqJSON)
		case "offline.unpin":
			return r.handleOfflineUnpin(callCtx, offlineMgr, reqJSON)
		case "offline.list":
			return r.handleOfflineList(callCtx, offlineStore, reqJSON)
		case "offline.stats":
			return r.handleOfflineStats(callCtx, offlineStore, offlineMgr, store, netTracker, paths, reqJSON)
		case "offline.setMode":
			return r.handleOfflineSetMode(store, netTracker, resolver, agg, reqJSON)
		case "transfers.list":
			return r.handleTransfersList(ctx, reqJSON)
		case "transfers.peers":
			return r.handleTransfersPeers(ctx, reqJSON)
		case "transfers.items":
			return r.handleDownloadsItems(callCtx, reqJSON)
		case "transfers.stats":
			return r.handleDownloadsStats(callCtx)
		case "transfers.verify":
			return r.handleDownloadsVerify(callCtx, reqJSON)
		case "transfers.retry":
			return r.handleDownloadRetry(callCtx, reqJSON)
		case "transfers.trackAction":
			return r.handleDownloadTrackAction(callCtx, reqJSON)
		case "transfers.removeOffline":
			return r.handleDownloadRemoveOffline(callCtx, reqJSON)
		case "transfers.clearHistory":
			return r.handleDownloadClearHistory(callCtx, reqJSON)
		case "transfers.bulk":
			return r.handleDownloadsBulk(callCtx, reqJSON)
		case "offline.getDir":
			return r.handleOfflineGetDir(offlineDirDeps{
				settings: store, mgr: offlineMgr, store: offlineStore, paths: paths,
				guard: newOfflineDirGuard(daemonClient),
			})
		case "offline.validateDir":
			return r.handleOfflineValidateDir(offlineDirDeps{
				settings: store, mgr: offlineMgr, store: offlineStore, paths: paths,
				guard: newOfflineDirGuard(daemonClient),
			}, reqJSON)
		case "offline.setDir":
			return r.handleOfflineSetDir(offlineDirDeps{
				settings: store, mgr: offlineMgr, store: offlineStore, paths: paths,
				guard: newOfflineDirGuard(daemonClient),
			}, reqJSON)
		case "offline.resetDir":
			return r.handleOfflineResetDir(offlineDirDeps{
				settings: store, mgr: offlineMgr, store: offlineStore, paths: paths,
				guard: newOfflineDirGuard(daemonClient),
			})
		case "clipboard.track":
			return r.handleClipboardTrack(reqJSON)
		case "clipboard.album":
			return r.handleClipboardAlbum(reqJSON)
		case "clipboard.artist":
			return r.handleClipboardArtist(reqJSON)
		case "clipboard.source":
			return r.handleClipboardSource(reqJSON)
		case "clipboard.tracker":
			return r.handleClipboardTracker(callCtx, trackerDepsValue, reqJSON)
		case "trackers.list":
			return r.handleTrackersList(callCtx, trackerDepsValue, reqJSON)
		case "trackers.add":
			return r.handleTrackersAdd(callCtx, trackerDepsValue, reqJSON)
		case "trackers.remove":
			return r.handleTrackersRemove(callCtx, trackerDepsValue, reqJSON)
		case "trackers.toggle":
			return r.handleTrackersToggle(callCtx, trackerDepsValue, reqJSON)
		case "trackers.scan":
			return r.handleTrackersScan(callCtx, trackerDepsValue, reqJSON)
		case "trackers.enableAll":
			return r.handleTrackersEnableAll(callCtx, trackerDepsValue, reqJSON)
		case "trackers.import":
			return r.handleTrackersImport(callCtx, trackerDepsValue, reqJSON)
		case "trackers.usage":
			return r.handleTrackersUsage(callCtx, trackerDepsValue, reqJSON)
		case "network.state.get":
			return r.handleNetworkStateGet(store, netTracker, reqJSON)
		case "network.state.update":
			return r.handleNetworkStateUpdate(baseCtx, store, netTracker, resolver, agg, scrobbler, reqJSON)
		case "acoustid.status":
			return r.handleAcoustIDStatus(acoustidClient, reqJSON)
		case "acoustid.scanFolder":
			return r.handleAcoustIDScanFolder(callCtx, acoustidClient, reqJSON)
		case "scrobble.nowPlaying":
			return r.handleScrobbleNowPlaying(callCtx, scrobbler, reqJSON)
		case "scrobble.recordPlay":
			return r.handleScrobbleRecordPlay(callCtx, scrobbler, reqJSON)
		case "scrobble.flush":
			return r.handleScrobbleFlush(callCtx, scrobbler, reqJSON)
		case "scrobble.status":
			return r.handleScrobbleStatus(callCtx, scrobbler, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.begin":
			return r.handleScrobbleAuthBegin(callCtx, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.complete":
			return r.handleScrobbleAuthComplete(callCtx, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.cancel":
			return r.handleScrobbleAuthCancel(r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.disconnect":
			return r.handleScrobbleAuthDisconnect(callCtx, store, scrobbler, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.setUserCredential":
			return r.handleScrobbleAuthSetUserCredential(callCtx, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.clearUserCredential":
			return r.handleScrobbleAuthClearUserCredential(callCtx, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.setToken":
			return r.handleScrobbleAuthSetToken(callCtx, store, scrobbler, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.auth.clearToken":
			return r.handleScrobbleAuthClearToken(callCtx, store, scrobbler, r.scrobbleAuthValue(), reqJSON)
		case "scrobble.queue.purge":
			return r.handleScrobbleQueuePurge(callCtx, r.scrobbleAuthValue(), reqJSON)
		case "radio.start":
			return r.handleRadioStart(callCtx, radioGen, reqJSON)
		case "radio.nextBatch":
			return r.handleRadioNextBatch(callCtx, radioGen, reqJSON)
		case "radio.setMode":
			return r.handleRadioSetMode(callCtx, radioGen, reqJSON)
		case "radio.feedback":
			return r.handleRadioFeedback(callCtx, radioGen, reqJSON)
		case "stats.summary":
			return r.handleStatsSummary(callCtx, libStore, reqJSON)
		case "identity.pairing.create":
			return r.handleIdentityPairingCreate(callCtx, daemonClient, reqJSON)
		case "identity.pairing.join":
			return r.handleIdentityPairingJoin(callCtx, daemonClient, reqJSON)
		case "identity.pairing.confirm":
			return r.handleIdentityPairingConfirm(callCtx, daemonClient, reqJSON)
		case "identity.pairing.status":
			return r.handleIdentityPairingStatus(callCtx, daemonClient, reqJSON)
		case "identity.devices.list":
			return r.handleIdentityDevicesList(callCtx, daemonClient, reqJSON)
		case "identity.devices.revoke":
			return r.handleIdentityDevicesRevoke(callCtx, daemonClient, reqJSON)
		case "identity.recovery.exportMnemonic":
			return r.handleIdentityRecoveryExportMnemonic(callCtx, daemonClient, reqJSON)
		case "identity.recovery.recoverMnemonic":
			return r.handleIdentityRecoveryRecoverMnemonic(callCtx, daemonClient, reqJSON)
		case "identity.recovery.createSocialShares":
			return r.handleIdentityRecoveryCreateSocialShares(callCtx, daemonClient, reqJSON)
		case "identity.recovery.recoverSocialShares":
			return r.handleIdentityRecoveryRecoverSocialShares(callCtx, daemonClient, reqJSON)
		case "network.bandwidth.get":
			return r.handleNetworkBandwidthGet(callCtx, daemonClient, reqJSON)
		case "network.bandwidth.set":
			return r.handleNetworkBandwidthSet(callCtx, daemonClient, reqJSON)
		case "diagnostics.get":
			return r.handleDiagnosticsGet(callCtx, daemonClient, reqJSON)
		case "diagnostics.runGC":
			return r.handleDiagnosticsRunGC(callCtx, daemonClient, reqJSON)
		case "diagnostics.runAudit":
			return r.handleDiagnosticsRunAudit(callCtx, daemonClient, reqJSON)
		case "network.ip_preference.get":
			return r.handleNetworkIPPreferenceGet(callCtx, daemonClient, reqJSON)
		case "network.ip_preference.set":
			return r.handleNetworkIPPreferenceSet(callCtx, daemonClient, reqJSON)
		case "diagnostics.runReachabilityTest":
			return r.handleDiagnosticsRunReachabilityTest(callCtx, daemonClient, reqJSON)
		case "update.check":
			return r.handleUpdateCheck(store, reqJSON)
		case "diagnostics.bundle.preview":
			return r.handleDiagnosticsBundlePreview(store, reqJSON)
		case "diagnostics.bundle.save":
			return r.handleDiagnosticsBundleSave(reqJSON)
		case "party.join":
			return r.handlePartyJoin(callCtx, partyMgr, reqJSON)
		case "party.leave":
			return r.handlePartyLeave(callCtx, partyMgr, reqJSON)
		case "party.status":
			return r.handlePartyStatus(callCtx, partyMgr, reqJSON)
		case "party.play":
			return r.handlePartyPlay(callCtx, partyMgr, reqJSON)
		case "party.pause":
			return r.handlePartyPause(callCtx, partyMgr, reqJSON)
		case "party.seek":
			return r.handlePartySeek(callCtx, partyMgr, reqJSON)
		case "party.setTrack":
			return r.handlePartySetTrack(callCtx, partyMgr, daemonClient, resolver, reqJSON)
		case "party.queue.add":
			return r.handlePartyQueueAdd(callCtx, partyMgr, daemonClient, resolver, reqJSON)
		case "party.queue.remove":
			return r.handlePartyQueueRemove(callCtx, partyMgr, reqJSON)
		case "party.queue.reorder":
			return r.handlePartyQueueReorder(callCtx, partyMgr, reqJSON)
		case "party.queue.next":
			return r.handlePartyQueueNext(callCtx, partyMgr, reqJSON)
		case "party.react":
			return r.handlePartyReact(callCtx, partyMgr, reqJSON)
		case "party.transferHost":
			return r.handlePartyTransferHost(callCtx, partyMgr, reqJSON)
		case "settings.get":
			return r.handleSettingsGet(store, reqJSON)
		case "settings.update":
			return r.handleSettingsUpdate(store, netTracker, agg, embeddedCtrl, daemonClient, resolver, trackerRuntime, acoustidClient, scrobbler, debugMgr, reqJSON)
		case "cache.stats":
			return r.handleCacheStats(callCtx, agg, reqJSON)
		case "cache.clear":
			return r.handleCacheClear(callCtx, agg, reqJSON)
		case "debug.status":
			return r.handleDebugStatus(debugMgr, reqJSON)
		case "debug.setEnabled":
			return r.handleDebugSetEnabled(debugMgr, store, reqJSON)
		case "debug.logs":
			return r.handleDebugLogs(debugMgr, reqJSON)
		case "debug.traces":
			return r.handleDebugTraces(debugMgr, reqJSON)
		case "debug.commands":
			return r.handleDebugCommands(debugMgr, reqJSON)
		case "debug.clear":
			return r.handleDebugClear(debugMgr, reqJSON)
		case "debug.appendClientLog":
			return r.handleDebugAppendClientLog(debugMgr, reqJSON)
		case "debug.export":
			return r.handleDebugExport(debugMgr, reqJSON)
		default:
			return EncodeError(fmt.Errorf("unknown method: %s", trimmedMethod))
		}
	}()

	if debugMgr != nil {
		var env struct {
			OK    bool            `json:"ok"`
			Data  json.RawMessage `json:"data,omitempty"`
			Error string          `json:"error,omitempty"`
		}
		_ = json.Unmarshal(respBytes, &env)
		debugMgr.RecordCommand(trimmedMethod, time.Since(callStart), env.OK, env.Error, reqJSON, env.Data)
	}
	return respBytes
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
		Version:         version.Version,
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
		Version:    version.Version,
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
	var opts metadata.HomeRequestOptions
	if len(bytes.TrimSpace(reqJSON)) > 0 {
		if err := json.Unmarshal(reqJSON, &opts); err != nil {
			return EncodeError(fmt.Errorf("invalid catalog.home request: %w", err))
		}
	}

	feed, err := agg.GetHomeWithOptions(ctx, &opts)
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.home: %w", err))
	}
	return EncodeOK(feed)
}

const (
	// searchCacheMaxEntries bounds the router-level catalog.search result cache.
	searchCacheMaxEntries = 32
	// searchCacheTTL is how long a successful search result is reused.
	searchCacheTTL = 60 * time.Second
	// searchCacheDegradedTTL is the shorter TTL for partial/offline results so a
	// recovered provider is retried quickly.
	searchCacheDegradedTTL = 10 * time.Second
)

// searchCacheKey identifies one cached catalog.search result. The query is
// trimmed, the filter normalized, and the limit clamped so every equivalent
// request maps to the same entry (and to the same single-flight group).
type searchCacheKey struct {
	Query  string
	Filter string
	Limit  int
}

func newSearchCacheKey(req SearchRequest) searchCacheKey {
	return searchCacheKey{
		Query:  strings.TrimSpace(req.Query),
		Filter: metadata.NormalizeSearchFilter(req.Filter),
		Limit:  metadata.ClampSearchLimit(req.Limit),
	}
}

// searchCacheEntry is one cached catalog.search response with its own TTL.
type searchCacheEntry struct {
	results  metadata.SearchResults
	storedAt time.Time
	ttl      time.Duration
	elem     *list.Element
}

// searchFlight is one in-flight aggregation shared by every caller with the
// identical cache key. Waiters block on done; the leader owns the provider call.
type searchFlight struct {
	cancel  context.CancelFunc
	done    chan struct{}
	waiters int
	results metadata.SearchResults
	err     error
}

// ensureSearchCacheLocked lazily allocates the cache structures (Stop clears
// them) and must be called with searchMu held.
func (r *Router) ensureSearchCacheLocked() {
	if r.searchCache == nil {
		r.searchCache = make(map[searchCacheKey]*searchCacheEntry)
	}
	if r.searchLRU == nil {
		r.searchLRU = list.New()
	}
	if r.searchFlights == nil {
		r.searchFlights = make(map[searchCacheKey]*searchFlight)
	}
}

// searchClockLocked returns the injectable cache clock; tests install a fake to
// make TTL/LRU behavior deterministic. Must be called with searchMu held.
func (r *Router) searchClockLocked() time.Time {
	if r.searchNow == nil {
		return time.Now()
	}
	return r.searchNow()
}

// searchCacheLookupLocked returns a live cache entry and marks it most recently
// used. Must be called with searchMu held.
func (r *Router) searchCacheLookupLocked(key searchCacheKey) (metadata.SearchResults, bool) {
	entry, ok := r.searchCache[key]
	if !ok {
		return metadata.SearchResults{}, false
	}
	if r.searchClockLocked().Sub(entry.storedAt) >= entry.ttl {
		r.searchCacheDeleteLocked(key, entry)
		return metadata.SearchResults{}, false
	}
	r.searchLRU.MoveToFront(entry.elem)
	return entry.results, true
}

func (r *Router) searchCacheDeleteLocked(key searchCacheKey, entry *searchCacheEntry) {
	delete(r.searchCache, key)
	if entry != nil && entry.elem != nil {
		r.searchLRU.Remove(entry.elem)
		entry.elem = nil
	}
}

// searchCacheStoreLocked inserts a successful result, evicting the least
// recently used entry beyond the bound. gen guards against a result that was
// already in flight when the cache was invalidated.
func (r *Router) searchCacheStoreLocked(key searchCacheKey, results metadata.SearchResults, gen uint64) {
	if gen != r.searchCacheGen {
		return
	}
	ttl := searchCacheTTL
	if results.Degraded {
		ttl = searchCacheDegradedTTL
	}
	now := r.searchClockLocked()
	if entry, ok := r.searchCache[key]; ok {
		entry.results = results
		entry.storedAt = now
		entry.ttl = ttl
		r.searchLRU.MoveToFront(entry.elem)
		return
	}
	entry := &searchCacheEntry{results: results, storedAt: now, ttl: ttl}
	entry.elem = r.searchLRU.PushFront(key)
	r.searchCache[key] = entry
	for r.searchLRU.Len() > searchCacheMaxEntries {
		oldest := r.searchLRU.Back()
		if oldest == nil {
			break
		}
		oldKey, _ := oldest.Value.(searchCacheKey)
		r.searchLRU.Remove(oldest)
		delete(r.searchCache, oldKey)
	}
}

// invalidateSearchCache drops every cached result and bumps the generation so
// results still in flight cannot repopulate a stale entry. Called on
// settings.update, cache.clear (metadata/all), daemon.reconnect and Stop.
func (r *Router) invalidateSearchCache() {
	r.searchMu.Lock()
	defer r.searchMu.Unlock()
	r.searchCache = make(map[searchCacheKey]*searchCacheEntry)
	r.searchLRU = list.New()
	r.searchCacheGen++
}

// cancelSupersededSearchesLocked cancels in-flight searches for a different
// query (typing responsiveness) while preserving same-query filter switches and
// leaders that currently have waiters. Must be called with searchMu held.
func (r *Router) cancelSupersededSearchesLocked(query string) {
	for key, flight := range r.searchFlights {
		if key.Query == query || flight.waiters > 0 || flight.cancel == nil {
			continue
		}
		flight.cancel()
	}
}

// runSearch serves catalog.search from the result cache, joins an identical
// in-flight search, or becomes the single-flight leader. Successful (including
// degraded) results are cached under the normalized key.
func (r *Router) runSearch(ctx context.Context, agg *metadata.MetadataAggregator, key searchCacheKey) (metadata.SearchResults, error) {
	r.searchMu.Lock()
	r.ensureSearchCacheLocked()
	if results, ok := r.searchCacheLookupLocked(key); ok {
		r.cancelSupersededSearchesLocked(key.Query)
		r.searchMu.Unlock()
		return results, nil
	}
	if flight, ok := r.searchFlights[key]; ok {
		// Duplicate request: join the leader instead of hitting providers again.
		flight.waiters++
		r.searchMu.Unlock()
		defer func() {
			r.searchMu.Lock()
			flight.waiters--
			r.searchMu.Unlock()
		}()
		select {
		case <-flight.done:
			return flight.results, flight.err
		case <-ctx.Done():
			return metadata.SearchResults{}, ctx.Err()
		}
	}

	flightCtx, cancel := context.WithCancel(ctx)
	flight := &searchFlight{cancel: cancel, done: make(chan struct{})}
	gen := r.searchCacheGen
	r.searchFlights[key] = flight
	r.cancelSupersededSearchesLocked(key.Query)
	r.searchMu.Unlock()

	defer func() {
		cancel()
		r.searchMu.Lock()
		if r.searchFlights[key] == flight {
			delete(r.searchFlights, key)
		}
		close(flight.done)
		r.searchMu.Unlock()
	}()

	results, err := agg.Search(flightCtx, key.Query, key.Filter, key.Limit)
	flight.results, flight.err = results, err
	if err == nil {
		r.searchMu.Lock()
		r.ensureSearchCacheLocked()
		r.searchCacheStoreLocked(key, results, gen)
		r.searchMu.Unlock()
	}
	return results, err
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

	results, err := r.runSearch(ctx, agg, newSearchCacheKey(req))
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
	if req.Progressive {
		return r.handleCatalogArtistProgressive(ctx, agg, req)
	}

	artist, err := agg.GetArtist(ctx, req.resolvedID())
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.artist: %w", err))
	}
	followed := false
	if r.libraryStore != nil {
		if v, ferr := r.libraryStore.IsArtistFollowed(ctx, artist.MBID, artist.Name); ferr == nil {
			followed = v
		}
	}
	return EncodeOK(struct {
		*metadata.ArtistMeta
		IsFollowed bool `json:"is_followed"`
	}{ArtistMeta: artist, IsFollowed: followed})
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
	if req.Progressive {
		return r.handleCatalogAlbumProgressive(ctx, agg, req)
	}

	album, err := agg.GetAlbum(ctx, req.resolvedID())
	if err != nil {
		return EncodeError(fmt.Errorf("catalog.album: %w", err))
	}
	saved := false
	if r.libraryStore != nil {
		if v, serr := r.libraryStore.IsAlbumSaved(ctx, album.ReleaseGroupMBID, album.ArtistName, album.Title); serr == nil {
			saved = v
		}
	}
	return EncodeOK(struct {
		*metadata.AlbumMeta
		IsSaved bool `json:"is_saved"`
	}{AlbumMeta: album, IsSaved: saved})
}

func (r *Router) handleCatalogLyrics(ctx context.Context, agg *metadata.MetadataAggregator, reqJSON []byte) []byte {
	var req metadata.LyricsQuery
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", fmt.Errorf("invalid catalog.lyrics request: %w", err))
		}
	}
	if agg == nil {
		return EncodeErrorCode("not_initialized", errors.New("metadata aggregator is not initialized"))
	}
	// UI Milestone 81: provider outcomes carry stable codes so the lyrics surface
	// can tell "not found" from "unreachable" from "turned off" without parsing
	// English messages.
	if strings.TrimSpace(req.ArtistName) == "" || strings.TrimSpace(req.TrackName) == "" {
		return EncodeErrorCode("invalid_argument",
			errors.New("catalog.lyrics requires artist_name and track_name"))
	}

	lyrics, err := agg.GetLyrics(ctx, req)
	if err != nil {
		wrapped := fmt.Errorf("catalog.lyrics: %w", err)
		switch {
		case errors.Is(err, metadata.ErrLyricsNotFound):
			return EncodeErrorCode("lyrics_not_found", wrapped)
		case errors.Is(err, metadata.ErrLyricsProviderDisabled):
			return EncodeErrorCode("lyrics_provider_disabled", wrapped)
		default:
			return EncodeErrorCode("lyrics_unavailable", wrapped)
		}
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
	// UI M79: credentials never cross the ABI; only presence booleans do.
	return EncodeOK(config.SettingsBridgePayloadWithPresence(store.Get(), r.scrobblePresence()))
}

func (r *Router) handleSettingsUpdate(
	store *config.SettingsStore,
	netTracker *config.NetworkStateTracker,
	agg *metadata.MetadataAggregator,
	embeddedCtrl *embedded.Controller,
	daemonClient *daemon.Client,
	resolver *resolvers.StreamResolver,
	trackerRuntime *trackerRuntime,
	acoustidClient *metadata.AcoustIDClient,
	scrobbler *metadata.Scrobbler,
	debugMgr *debuglog.Manager,
	reqJSON []byte,
) []byte {
	if store == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return EncodeError(errors.New("settings.update requires a JSON body"))
	}

	before := store.Get()
	// Overlay onto current settings so partial updates preserve unspecified toggles/keys.
	// The debrid section is intentionally ignored: provider CRUD is exclusive to debrid.providers.*,
	// so a stale full-settings payload cannot overwrite credentials or priorities.
	payload := trimmed
	var envelopeMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &envelopeMap); err == nil {
		delete(envelopeMap, "debrid")
		// offline.dir is only writable through offline.setDir so every value
		// that reaches the pin manager has been validated first.
		delete(envelopeMap, "offline")
		// remote_control is only writable through remote.player.set and the
		// remote.consent.* commands, so a stale full-settings payload can never
		// overwrite the controller allow-list.
		delete(envelopeMap, "remote_control")
		// scrobbling credentials are only writable through scrobble.auth.*; strip
		// them from a (possibly stale) full-settings payload so settings.json can
		// never become a credential store again.
		if rawScrobble, ok := envelopeMap["scrobble"]; ok {
			var scrobbleFields map[string]json.RawMessage
			if jerr := json.Unmarshal(rawScrobble, &scrobbleFields); jerr == nil {
				delete(scrobbleFields, "listenbrainz_token")
				delete(scrobbleFields, "lastfm_api_key")
				delete(scrobbleFields, "lastfm_api_secret")
				delete(scrobbleFields, "lastfm_session_key")
				if re, jerr := json.Marshal(scrobbleFields); jerr == nil {
					envelopeMap["scrobble"] = re
				}
			} else {
				delete(envelopeMap, "scrobble")
			}
		}
		if reb, rerr := json.Marshal(envelopeMap); rerr == nil {
			payload = reb
		}
	}
	next := store.Get()
	if err := json.Unmarshal(payload, &next); err != nil {
		return EncodeError(fmt.Errorf("invalid settings.update request: %w", err))
	}

	updated, err := store.Update(next)
	if err != nil {
		return EncodeError(fmt.Errorf("persist settings: %w", err))
	}
	// UI M66.2: a Chromecast switch change must apply immediately, not after the
	// cast capability cache expires.
	if mgr := r.castManagerOrNil(); mgr != nil &&
		before.Cast.ChromecastCastingEnabled() != updated.Cast.ChromecastCastingEnabled() {
		mgr.invalidateGate()
	}
	if before.Desktop.CrashReportsEnabled != updated.Desktop.CrashReportsEnabled {
		r.syncDesktopCrashConsent(updated.Desktop.CrashReportsEnabled)
	}
	if r.playbackComforts != nil {
		r.playbackComforts.ApplySettings(updated.Playback)
	}
	// UI M30: disabling recent-search history must also delete the stored rows, even
	// when the flag is written through a generic settings.update instead of
	// search.history.setEnabled.
	if before.Search.RememberHistory && !updated.Search.RememberHistory && r.searchHistoryStore != nil {
		if _, clearErr := r.searchHistoryStore.Clear(context.Background()); clearErr != nil {
			return EncodeError(fmt.Errorf("clear recent searches after disabling: %w", clearErr))
		}
	}
	// UI M56: disabling playback session persistence must also delete the stored rows,
	// so a later re-enable never resurrects a session the user asked us to forget.
	if before.PlaybackSession.RememberSession && !updated.PlaybackSession.RememberSession && r.playbackStateStore != nil {
		if _, clearErr := r.playbackStateStore.Clear(context.Background()); clearErr != nil {
			return EncodeError(fmt.Errorf("clear playback session after disabling: %w", clearErr))
		}
	}
	// Provider toggles/keys/metadata settings changed: cached search results may
	// no longer match the active configuration.
	r.invalidateSearchCache()
	// UI Milestone 60: a budget change invalidates album-result cache entries so
	// the next search actually uses the new deadline (live apply, no restart).
	if before.Playback.AlbumSourceBudgetSec != updated.Playback.AlbumSourceBudgetSec ||
		before.Playback.TrackSourceBudgetSec != updated.Playback.TrackSourceBudgetSec {
		if r.sourceSessions != nil {
			r.sourceSessions.InvalidateCached()
		}
	}
	if agg != nil {
		agg.UpdateSettings(updated.Metadata)
		agg.UpdateHomeDiscover(updated.HomeDiscover)
	}
	if resolver != nil {
		resolver.SetPreferences(
			updated.Playback.QualityProfile,
			updated.Playback.PreferPeerPolisGroups,
			updated.Playback.ExternalFallbackMode,
		)
		resolver.SetSourceOrder(updated.Playback.SourceOrder)
		resolver.SetMinTorrentSeeders(updated.Playback.WeakTorrentMinSeeders)
		if reg, regErr := buildDebridRegistry(updated, metadata.DefaultUserAgent(version.Release()), r.debridMetrics); regErr == nil {
			resolver.SetDebridRegistry(reg)
			if r.debridCloud != nil {
				r.debridCloud.SetRegistry(reg)
				r.debridCloud.Kick()
			}
		}
		resolver.SetDebridPreferences(updated.Debrid.Enabled, updated.Playback.PreferDebridOverSwarm)
		if svc := resolver.DebridService(); svc != nil {
			oldProviders := make(map[string]config.DebridProviderSettings, len(before.Debrid.Providers))
			for _, p := range before.Debrid.Providers {
				oldProviders[p.ID] = p
			}
			for _, p := range updated.Debrid.Providers {
				if old, ok := oldProviders[p.ID]; !ok || old.Token != p.Token || old.BaseURL != p.BaseURL {
					svc.InvalidateProvider(context.Background(), p.ID)
					if r.debridAvailability != nil {
						_ = r.debridAvailability.DeleteProvider(context.Background(), p.ID)
					}
				}
				delete(oldProviders, p.ID)
			}
			for id := range oldProviders {
				svc.InvalidateProvider(context.Background(), id)
				if r.debridAvailability != nil {
					_ = r.debridAvailability.DeleteProvider(context.Background(), id)
				}
			}
		}
	}
	if r.prefetchMgr != nil {
		r.prefetchMgr.SetPreferences(resolvers.PrefetchPreferences{
			Enabled:      updated.Playback.PrefetchEnabled,
			Tier4Enabled: updated.Playback.PrefetchTier4,
			AllowMetered: updated.Network.PrefetchOnMetered,
		})
	}
	if r.albumWarmup != nil {
		r.albumWarmup.OnSettingsChanged(updated)
	}
	if r.albumCache != nil && updated.Playback.AlbumAutoCache {
		r.albumCache.Kick()
	}
	// A daemon address/override change reconnects to a possibly different daemon
	// epoch: forget inspect-compat evidence and stay gated until the new status
	// reports the G6 guard. Preference-only updates need no resolver call because
	// trackerRuntime reads settings live.
	daemonConfigChanged := before.Daemon.GRPCAddr != updated.Daemon.GRPCAddr ||
		before.Daemon.StreamBaseURLOverride != updated.Daemon.StreamBaseURLOverride
	if daemonConfigChanged {
		r.resetTrackerInjectionGate(resolver, trackerRuntime)
	}
	if acoustidClient != nil {
		acoustidClient.UpdateConfig(updated.AcoustID.APIKey, updated.AcoustID.FpcalcPath)
	}
	if scrobbler != nil {
		scrobbler.UpdateSettings(updated.Scrobble)
	}
	if debugMgr != nil {
		_ = debugMgr.SetEnabled(updated.Debug.Enabled)
	}
	state, dec := r.applyEffectiveNetworkPolicy(store, netTracker, resolver, agg)
	if daemonClient != nil {
		effectiveGRPCAddr := strings.TrimSpace(updated.Daemon.GRPCAddr)
		effectiveOverride := updated.Daemon.StreamBaseURLOverride
		if effectiveGRPCAddr == "" && embeddedCtrl != nil {
			if embAddr := embeddedCtrl.GRPCAddr(); embAddr != "" {
				effectiveGRPCAddr = embAddr
				effectiveOverride = ""
			}
		}
		if effectiveGRPCAddr == "" {
			effectiveGRPCAddr = strings.TrimSpace(r.cfg.DaemonAddr)
		}
		if effectiveGRPCAddr == "" && !r.cfg.OfflineMode && !r.cfg.DisableDaemon {
			effectiveGRPCAddr = config.EnvDaemonGRPCAddr()
		}
		daemonClient.UpdateConfig(effectiveGRPCAddr, effectiveOverride)
	}
	if r.mirrorMgr != nil {
		effectiveMirrorDir := updated.EffectiveMirrorDir(r.paths.MirrorDir)
		if vErr := library.ValidateMirrorDirPath(effectiveMirrorDir); vErr != nil {
			effectiveMirrorDir = r.paths.MirrorDir
		}
		r.mirrorMgr.SetConfig(effectiveMirrorDir, updated.Mirror.Enabled, updated.Mirror.MaxBytes)
		if before.Mirror != updated.Mirror {
			_ = r.Emit("library.mirror.updated", r.mirrorStatusPayload(r.ctxOrBackground()))
		}
	}
	redacted := updated.RedactedForLog()
	r.logger.Debug("settings updated",
		"offline_mode_forced", redacted.Network.OfflineModeForced,
		"wifi_quality", redacted.Network.WiFiQualityProfile,
		"metered_quality", redacted.Network.MeteredQualityProfile,
		"acoustid_key_set", redacted.AcoustID.APIKey != "",
		"listenbrainz_scrobble", redacted.Scrobble.ListenBrainzEnabled,
		"lastfm_scrobble", redacted.Scrobble.LastFMEnabled,
	)
	_ = r.Emit("settings.updated", config.SettingsBridgePayloadWithPresence(updated, r.scrobblePresence()))
	_ = r.Emit("network.state.updated", map[string]any{
		"state":               state,
		"policy":              dec,
		"offline_mode_forced": updated.Network.OfflineModeForced,
	})
	return EncodeOK(config.SettingsBridgePayloadWithPresence(updated, r.scrobblePresence()))
}

func (r *Router) handleEmbeddedStatus(embeddedCtrl *embedded.Controller, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "embedded.status"); err != nil {
		return EncodeError(err)
	}
	if embeddedCtrl == nil {
		return EncodeOK(embedded.Status{
			Supported: embedded.Supported(),
			Running:   false,
		})
	}
	return EncodeOK(embeddedCtrl.Status())
}

func (r *Router) handleEmbeddedStart(ctx, baseCtx context.Context, embeddedCtrl *embedded.Controller, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if embeddedCtrl == nil {
		return EncodeError(errors.New("embedded controller is not initialized"))
	}
	var req EmbeddedStartRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid embedded.start request: %w", err))
		}
	}

	dataDir := strings.TrimSpace(req.DataDir)
	if dataDir == "" {
		dataDir = strings.TrimSpace(r.cfg.EmbeddedDataDir)
	}
	if dataDir == "" {
		dataDir = filepath.Join(paths.DataDir, "peerpolis-node")
	}
	disableNet := r.cfg.OfflineMode || r.cfg.EmbeddedDisableNetwork
	if req.DisableNetwork != nil {
		disableNet = *req.DisableNetwork
	}

	st, err := embeddedCtrl.Start(ctx, embedded.Config{
		DataDir:        dataDir,
		GRPCAddr:       firstNonEmpty(req.GRPCAddr, r.cfg.EmbeddedGRPCAddr),
		HTTPStreamAddr: firstNonEmpty(req.HTTPStreamAddr, r.cfg.EmbeddedHTTPStreamAddr),
		DeviceName:     firstNonEmpty(req.DeviceName, r.cfg.EmbeddedDeviceName),
		Passphrase:     firstNonEmpty(req.Passphrase, r.cfg.EmbeddedPassphrase),
		DisableNetwork: disableNet,
		Logger:         r.logger,
	})
	if err != nil {
		return EncodeError(err)
	}

	if daemonClient != nil && st.GRPCAddr != "" {
		addr := st.GRPCAddr
		emptyOverride := ""
		daemonClient.Start(baseCtx)
		daemonClient.ReconnectMode(&addr, &emptyOverride)
	}
	_ = r.Emit("embedded.status", st)
	return EncodeOK(st)
}

func (r *Router) handleEmbeddedStop(ctx context.Context, embeddedCtrl *embedded.Controller, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "embedded.stop"); err != nil {
		return EncodeError(err)
	}
	if embeddedCtrl == nil {
		return EncodeOK(embedded.Status{
			Supported: embedded.Supported(),
			Running:   false,
		})
	}
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := embeddedCtrl.Stop(stopCtx); err != nil {
		return EncodeError(err)
	}
	st := embeddedCtrl.Status()
	_ = r.Emit("embedded.status", st)
	return EncodeOK(st)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (r *Router) handleDaemonStatus(daemonClient *daemon.Client, deps trackerDeps, reqJSON []byte) []byte {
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
	r.syncTrackerInjectionFromDaemon(deps)
	return EncodeOK(daemonClient.Status())
}

func (r *Router) handleDaemonReconnect(baseCtx context.Context, daemonClient *daemon.Client, _ *config.SettingsStore, resolver *resolvers.StreamResolver, trackerRuntime *trackerRuntime, reqJSON []byte) []byte {
	if daemonClient == nil {
		return EncodeError(errors.New("daemon client is not initialized"))
	}
	var req DaemonReconnectRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid daemon.reconnect request: %w", err))
		}
	}

	var addrPtr *string
	if req.GRPCAddr != nil {
		trimmed := strings.TrimSpace(*req.GRPCAddr)
		addrPtr = &trimmed
	}
	var overridePtr *string
	if req.StreamBaseURLOverride != nil {
		trimmed := strings.TrimSpace(*req.StreamBaseURLOverride)
		overridePtr = &trimmed
	}

	// A reconnect may land on a different daemon epoch: forget compat evidence and
	// gate injection before the reconnect starts so a status event that arrives
	// mid-reconnect cannot be undone by a later reset.
	r.resetTrackerInjectionGate(resolver, trackerRuntime)
	// Local PeerPolis fallback results are daemon-scoped, so reconnects must not
	// reuse search results assembled against the previous daemon session.
	r.invalidateSearchCache()
	daemonClient.Start(baseCtx)
	st := daemonClient.ReconnectMode(addrPtr, overridePtr)
	return EncodeOK(st)
}

// interactiveExternalBudget bounds the total external-provider fan-out of a
// user-initiated resolution (UI Milestone 29). Providers run in parallel, so the
// whole phase is capped at this value.
const (
	// interactiveExternalBudget is the settings-less fallback for the track
	// external phase (UI M60 derives the effective value from
	// track_source_budget_sec per call). It matches the cold-start phase, which
	// must clear the Torznab 10 s per-query cap (playback timeout fix).
	interactiveExternalBudget = 15 * time.Second
)

func (r *Router) registerTrackResolve(token string, cancel context.CancelFunc) {
	if r == nil || token == "" || cancel == nil {
		return
	}
	r.resolveInflightMu.Lock()
	if previous := r.resolveInflight[token]; previous != nil {
		previous()
	}
	r.resolveInflight[token] = cancel
	r.resolveInflightMu.Unlock()
}

func (r *Router) unregisterTrackResolve(token string) {
	if r == nil || token == "" {
		return
	}
	r.resolveInflightMu.Lock()
	delete(r.resolveInflight, token)
	r.resolveInflightMu.Unlock()
}

func (r *Router) cancelTrackResolve(token string) bool {
	if r == nil || token == "" {
		return false
	}
	r.resolveInflightMu.Lock()
	cancel := r.resolveInflight[token]
	delete(r.resolveInflight, token)
	r.resolveInflightMu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (r *Router) handleStreamResolve(ctx context.Context, resolver *resolvers.StreamResolver, audioStore *library.AudioPrefsStore, reqJSON []byte) []byte {
	if resolver == nil {
		return EncodeError(errors.New("stream resolver is not initialized"))
	}
	var req StreamResolveRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid stream.resolve request: %w", err))
		}
	}
	if strings.TrimSpace(req.CancelToken) != "" {
		// UI M35 control form of the existing command: cancel exactly the
		// in-flight resolve with this client-generated token.
		canceled := r.cancelTrackResolve(strings.TrimSpace(req.CancelToken))
		return EncodeOK(map[string]any{"canceled": canceled, "resolve_token": req.CancelToken})
	}
	track := req.resolvedTrack()
	if strings.TrimSpace(track.Title) == "" && strings.TrimSpace(track.RecordingMBID) == "" {
		return EncodeError(errors.New("stream.resolve requires track title or recording_mbid"))
	}

	resolveOpts := req.resolvedOptions()
	if preferred := preferredOfflineFileID(reqJSON); preferred != "" {
		pinID, contentID := r.offlinePreferredReference(ctx, preferred, track)
		resolveOpts.PreferredPinID = pinID
		resolveOpts.PreferredContentID = contentID
	}
	// UI Milestone 29 (D3): interactive stream.resolve calls are bounded so an
	// automatic external phase (weak local candidates or a post-failure retry)
	// can never stall the play interaction; background prefetch/album warmup call
	// the resolver directly with their own longer budget.
	budgets := r.sourceBudgets()
	if r.coldStart.Load() {
		budgets = coldStartGrace(budgets)
		resolveOpts.ProviderTimeout = budgets.TrackExternal
	}
	if resolveOpts.ProviderTimeout <= 0 {
		resolveOpts.ProviderTimeout = budgets.TrackExternal
	}
	resolveOpts.WarmFirst = resolveOpts.IncludeExternal == nil

	runCtx, runCancel := context.WithTimeout(ctx, budgets.TrackTotal)
	defer runCancel()
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	// UI M88: active album download attach and slow-download temporary YouTube
	// preview happen before any competing external provider search.
	if handled := r.handleActiveAlbumDownloadResolve(runCtx, resolver, track, trackKey, resolveOpts, req.ResolveToken, budgets); handled != nil {
		return handled
	}
	// UI Milestone 63 (D5/Q7): one interactive search per track. The client never
	// re-sends a pass, so this reaches only retrying or older callers; it also
	// guarantees the two RPCs of one play cannot fan out twice.
	if r.beginSearchPass(trackKey, strings.TrimSpace(req.ResolveToken), runCancel) {
		return EncodeOK(map[string]any{
			"deduped":        true,
			"resolve_token":  req.ResolveToken,
			"track_key":      trackKey,
			"max_silence_ms": budgets.MaxSilence.Milliseconds(),
			"stop_reason":    resolvers.ResolveStopComplete,
		})
	}
	defer r.endSearchPass(trackKey, strings.TrimSpace(req.ResolveToken))
	if strings.TrimSpace(req.ResolveToken) != "" {
		r.registerTrackResolve(req.ResolveToken, runCancel)
		defer r.unregisterTrackResolve(req.ResolveToken)
		emitter := newStreamResolveProgressEmitter(req.ResolveToken, trackKey, r.Emit, func(candidate resolvers.StreamCandidate) {
			if r.candidateCache != nil {
				r.candidateCache.Put(candidate, trackKey)
			}
		})
		resolveOpts.Progress = emitter.handle
	}

	res, err := resolver.Resolve(runCtx, track, resolveOpts)
	if err == nil && len(res.Candidates) > 0 {
		r.coldStart.Store(false)
	}
	if err != nil {
		if runCtx.Err() != nil {
			res.Warning = "Source search timed out; showing partial results."
			res.Complete = false
			res.Partial = true
			res.TimedOut = true
			res.StopReason = resolvers.ResolveStopDeadline
			res.DeadlineMS = budgets.TrackTotal.Milliseconds()
			res.MaxSilenceMS = budgets.MaxSilence.Milliseconds()
			res.ResolveToken = req.ResolveToken
			return EncodeOK(res)
		}
		return EncodeErrorCode("stream_resolve_failed", errors.New("Stream resolution failed."))
	}
	res.ResolveToken = req.ResolveToken
	res.MaxSilenceMS = budgets.MaxSilence.Milliseconds()
	// UI Milestone 63: partial/timed_out describe a deadline, not an early answer.
	res.TimedOut = res.StopReason == resolvers.ResolveStopDeadline
	res.Partial = res.TimedOut || res.StopReason == resolvers.ResolveStopCanceled
	res.DeadlineMS = budgets.TrackTotal.Milliseconds()
	if r.candidateCache != nil {
		for _, candidate := range res.Candidates {
			r.candidateCache.Put(candidate, trackKey)
		}
	}
	if res.Warning != "" && res.Complete {
		res.Warning = "Some sources could not be queried."
	}
	for i := range res.ProviderErrors {
		if res.ProviderErrors[i].ProviderKind == resolvers.ProviderKindYouTubeMusic {
			sanitized := resolvers.SanitizeYouTubeErrorText(res.ProviderErrors[i].Error)
			if sanitized != "" {
				res.ProviderErrors[i].Error = sanitized
				continue
			}
		}
		res.ProviderErrors[i].Error = "Provider request failed."
	}
	if r.availability != nil && req.IncludeExternal == nil && res.Best != nil && res.Best.Tier > 0 && res.Best.Tier < resolvers.TierExternal {
		r.availability.NoteResolvedSource(track, availabilitySourceFromCandidate(*res.Best))
	}
	if audioStore != nil && res.Best != nil {
		key := library.CanonicalReplayGainKey(track.RecordingMBID, res.Best.PiecesRoot, track.ArtistName, track.Title)
		if key != "" && key != "track:|" {
			if res.Best.ReplayGain != nil {
				rec := *res.Best.ReplayGain
				rec.TrackKey = key
				if saved, sErr := audioStore.SaveReplayGain(ctx, rec); sErr == nil {
					res.Best.ReplayGain = &saved
				}
			} else if cached, found, gErr := audioStore.GetReplayGain(ctx, key); gErr == nil && found {
				res.Best.ReplayGain = &cached
			}
		}
	}
	return EncodeOK(res)
}

func (r *Router) handleStreamOpenCandidate(ctx context.Context, resolver *resolvers.StreamResolver, reqJSON []byte) []byte {
	if resolver == nil {
		return EncodeError(errors.New("stream resolver is not initialized"))
	}
	var req StreamOpenCandidateRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid stream.openCandidate request: %w", err))
	}
	budgets := r.sourceBudgets()
	// UI Milestone 63 (D2): the open runs under the same silence deadline the
	// client started at the play action. A missing deadline (older caller) still
	// gets the derived ceiling instead of today's unbounded inspection chain.
	deadline := silenceDeadline(budgets, req.DeadlineMS)
	openCtx, cancelOpen := context.WithDeadline(ctx, deadline)
	defer cancelOpen()
	if token := strings.TrimSpace(req.ResolveToken); token != "" {
		r.registerTrackResolve(token, cancelOpen)
		defer r.unregisterTrackResolve(token)
	}

	// UI M88: active-album and temporary-preview candidates already carry their
	// exact opened StreamURL (and may be Tier 4). Never re-open them or cancel
	// the active album download; return the same candidate immediately.
	if (req.Candidate.ActiveAlbumDownload || req.Candidate.TemporaryPreview) &&
		strings.TrimSpace(req.Candidate.StreamURL) != "" && r.isTrustedStreamURL(req.Candidate.StreamURL) {
		if !req.Candidate.TemporaryPreview {
			r.recordPlaybackTransfer(resolvers.OpenCandidateResult{Candidate: req.Candidate, AttemptedCount: 1}, req.Track)
		}
		return EncodeOK(streamOpenCandidateResponse{
			OpenCandidateResult: resolvers.OpenCandidateResult{Candidate: req.Candidate, AttemptedCount: 1},
			MaxSilenceMS:        budgets.MaxSilence.Milliseconds(),
		})
	}
	queue := make([]resolvers.StreamCandidate, 0, 1+len(req.FallbackCandidates))
	queue = append(queue, req.Candidate)
	queue = append(queue, req.FallbackCandidates...)
	maxAttempts := req.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if maxAttempts > len(queue) {
		maxAttempts = len(queue)
	}
	budget := resolvers.OpenBudget{
		Deadline:       deadline,
		MaxAttempts:    maxAttempts,
		HedgeCandidate: req.HedgeCandidate,
	}
	if req.HedgeCandidate != nil {
		budget.HedgeAfter = hedgeAfter(budgets, deadline)
	}

	res, err := resolver.OpenBestCandidateBudgeted(openCtx, queue, req.Track, req.QualityProfile, budget)
	if err != nil {
		// A provider's derived deadline can fire a few microseconds before the
		// open context's own deadline. Both mean the silence budget expired, so
		// report the bounded failure instead of a generic stream-open error.
		if openCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			reason := noAudioCopy(strings.TrimSpace(req.YouTubeCapabilityState), req.HedgeCandidate != nil)
			return EncodeErrorCode("play_silence_exceeded", errors.New(reason))
		}
		r.invalidateFailedPrefetched(resolver, req.Track, queue)
		if liveRes, ok := r.retryOpenAfterCacheMiss(openCtx, resolver, req, queue); ok {
			return EncodeOK(streamOpenCandidateResponse{
				OpenCandidateResult: liveRes,
				PlayNotice:          playSilenceNotice(liveRes),
				MaxSilenceMS:        budgets.MaxSilence.Milliseconds(),
			})
		}
		if len(req.FallbackCandidates) == 0 {
			if mapped := r.noCacheOrPending(ctx, req.Candidate, req.Track, err); mapped != nil {
				return mapped
			}
		}
		return EncodeErrorCode("stream_open_failed", errors.New("Could not open the stream source."))
	}
	// Remember the original provider even if this track later becomes a local
	// library/cache hit, so the next-track prefetch can stay on that provider.
	// UI M88: a temporary YouTube preview is strictly ephemeral and must never
	// overwrite the album's chosen source affinity.
	if !res.Candidate.TemporaryPreview {
		resolver.StoreTrackAffinity(ctx, req.Track, res.Candidate)
	}
	r.recordPlaybackTransfer(res, req.Track)
	return EncodeOK(streamOpenCandidateResponse{
		OpenCandidateResult: res,
		PlayNotice:          playSilenceNotice(res),
		MaxSilenceMS:        budgets.MaxSilence.Milliseconds(),
	})
}

func (r *Router) retryOpenAfterCacheMiss(
	ctx context.Context,
	resolver *resolvers.StreamResolver,
	req StreamOpenCandidateRequest,
	failed []resolvers.StreamCandidate,
) (resolvers.OpenCandidateResult, bool) {
	if resolver == nil {
		return resolvers.OpenCandidateResult{}, false
	}
	hadCacheHit := false
	failedKeys := make(map[string]bool, len(failed))
	for _, c := range failed {
		if c.SourceCacheHit {
			hadCacheHit = true
		}
		if c.SourceCacheKey != "" {
			failedKeys[c.SourceCacheKey] = true
		}
	}
	if !hadCacheHit {
		return resolvers.OpenCandidateResult{}, false
	}
	liveRes, err := resolver.Resolve(ctx, req.Track, resolvers.ResolveOptions{
		QualityProfile:         req.QualityProfile,
		BypassTrackSourceCache: true,
	})
	if err != nil || len(liveRes.Candidates) == 0 {
		return resolvers.OpenCandidateResult{}, false
	}
	liveQueue := make([]resolvers.StreamCandidate, 0, len(liveRes.Candidates))
	for _, c := range liveRes.Candidates {
		if c.SourceCacheKey != "" && failedKeys[c.SourceCacheKey] {
			continue
		}
		liveQueue = append(liveQueue, c)
	}
	if len(liveQueue) == 0 {
		return resolvers.OpenCandidateResult{}, false
	}
	opened, err := resolver.OpenBestCandidate(ctx, liveQueue, req.Track, req.QualityProfile, 3)
	if err != nil {
		return resolvers.OpenCandidateResult{}, false
	}
	r.recordPlaybackTransfer(opened, req.Track)
	return opened, true
}

// invalidateFailedPrefetched cancels live warm entries for a track after an open failure.
// It is safe to call for non-prefetched candidates; only a prefetched candidate triggers it.
func (r *Router) invalidateFailedPrefetched(resolver *resolvers.StreamResolver, track metadata.TrackMeta, candidates []resolvers.StreamCandidate) {
	if resolver == nil {
		return
	}
	prefetched := false
	for _, cand := range candidates {
		if cand.Prefetched {
			prefetched = true
			break
		}
	}
	if !prefetched {
		return
	}
	trackKey := library.CanonicalTrackKey(track.RecordingMBID, track.ArtistName, track.Title)
	if trackKey == "" {
		return
	}
	resolver.InvalidatePrefetched(trackKey)
}

func buildAddonsListResponse(snap library.AddonsSnapshot, daemonClient *daemon.Client, paths config.Paths) AddonsListResponse {
	liveOpen := daemonClient != nil && daemonClient.IsConnected() && daemonClient.SupportsExternalStreams()
	return AddonsListResponse{
		AddonsSnapshot:           snap,
		PluginsDir:               paths.PluginsDir,
		ExternalSupportsLiveOpen: liveOpen,
	}
}

func (r *Router) handleAddonsList(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "addons.list"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.list: %w", err))
	}
	return EncodeOK(buildAddonsListResponse(snap, daemonClient, paths))
}

func (r *Router) handleAddonsHTTPInstall(ctx context.Context, store *library.AddonsStore, httpClient *http.Client, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonHTTPInstallRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.http.install request: %w", err))
	}
	ua := metadata.DefaultUserAgent(version.Release())
	manifest, err := resolvers.FetchHTTPAddonManifest(ctx, httpClient, ua, req.ManifestURL)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.http.install: %w", err))
	}
	rec, err := store.UpsertHTTPAddon(ctx, library.HTTPAddonRecord{
		ID:           manifest.ID,
		Name:         manifest.Name,
		ManifestURL:  manifest.ManifestURL,
		BaseURL:      manifest.BaseURL,
		Version:      manifest.Version,
		Description:  manifest.Description,
		IDPrefixes:   manifest.IDPrefixes,
		ManifestJSON: manifest.RawJSON,
		Enabled:      true,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("addons.http.install persist: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.http.install reload: %w", err))
	}
	resp := buildAddonsListResponse(snap, daemonClient, paths)
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindHTTPAddon, "id": rec.ID, "action": "install"})
	return EncodeOK(map[string]any{
		"addon":    rec,
		"snapshot": resp,
	})
}

func (r *Router) handleAddonsHTTPRemove(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.http.remove request: %w", err))
	}
	if err := store.RemoveHTTPAddon(ctx, req.ID); err != nil {
		return EncodeError(fmt.Errorf("addons.http.remove: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.http.remove reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindHTTPAddon, "id": req.ID, "action": "remove"})
	return EncodeOK(map[string]any{
		"removed":  true,
		"id":       req.ID,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsHTTPToggle(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonToggleRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.http.toggle request: %w", err))
	}
	if err := store.SetHTTPAddonEnabled(ctx, req.ID, req.Enabled); err != nil {
		return EncodeError(fmt.Errorf("addons.http.toggle: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.http.toggle reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindHTTPAddon, "id": req.ID, "enabled": req.Enabled})
	return EncodeOK(map[string]any{
		"id":       req.ID,
		"enabled":  req.Enabled,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsTorznabAdd(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req TorznabAddRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.torznab.add request: %w", err))
	}
	normURL, effectiveKey, err := resolvers.NormalizeTorznabConfig(req.BaseURL, req.APIKey)
	if err != nil {
		return EncodeError(errors.New("addons.torznab.add requires a valid http or https base_url"))
	}
	rec, err := store.UpsertTorznabIndexer(ctx, library.TorznabIndexerRecord{
		ID:         req.ID,
		Name:       req.Name,
		BaseURL:    normURL,
		APIKey:     effectiveKey,
		Categories: req.Categories,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.add: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.add reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindTorznab, "id": rec.ID, "action": "upsert"})
	return EncodeOK(map[string]any{
		"indexer":  rec,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsTorznabRemove(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonIDRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.torznab.remove request: %w", err))
	}
	if err := store.RemoveTorznabIndexer(ctx, req.ID); err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.remove: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.remove reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindTorznab, "id": req.ID, "action": "remove"})
	return EncodeOK(map[string]any{
		"removed":  true,
		"id":       req.ID,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsTorznabToggle(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonToggleRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.torznab.toggle request: %w", err))
	}
	if err := store.SetTorznabIndexerEnabled(ctx, req.ID, req.Enabled); err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.toggle: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.torznab.toggle reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindTorznab, "id": req.ID, "enabled": req.Enabled})
	return EncodeOK(map[string]any{
		"id":       req.ID,
		"enabled":  req.Enabled,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsPluginsScan(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "addons.plugins.scan"); err != nil {
		return EncodeError(err)
	}
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	discovered, warnings, err := resolvers.ScanSubprocessPlugins(paths.PluginsDir)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.plugins.scan: %w", err))
	}
	plugins, err := store.SyncSubprocessPlugins(ctx, discovered)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.plugins.scan sync: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.plugins.scan reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindSubprocessPlugin, "action": "scan", "count": len(plugins)})
	return EncodeOK(map[string]any{
		"plugins":     plugins,
		"warnings":    warnings,
		"plugins_dir": paths.PluginsDir,
		"snapshot":    buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsPluginsToggle(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonToggleRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.plugins.toggle request: %w", err))
	}
	if err := store.SetSubprocessPluginEnabled(ctx, req.ID, req.Enabled); err != nil {
		return EncodeError(fmt.Errorf("addons.plugins.toggle: %w", err))
	}
	snap, err := store.ListAll(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.plugins.toggle reload: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"kind": library.ProviderKindSubprocessPlugin, "id": req.ID, "enabled": req.Enabled})
	return EncodeOK(map[string]any{
		"id":       req.ID,
		"enabled":  req.Enabled,
		"snapshot": buildAddonsListResponse(snap, daemonClient, paths),
	})
}

func (r *Router) handleAddonsReorder(ctx context.Context, store *library.AddonsStore, daemonClient *daemon.Client, paths config.Paths, reqJSON []byte) []byte {
	if store == nil {
		return EncodeError(errors.New("addons store is not initialized"))
	}
	var req AddonsReorderRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.reorder request: %w", err))
	}
	var (
		snap library.AddonsSnapshot
		err  error
	)
	if len(req.Providers) > 0 {
		snap, err = store.ReorderProviders(ctx, req.Providers)
	} else if strings.TrimSpace(req.Kind) != "" && strings.TrimSpace(req.ID) != "" && strings.TrimSpace(req.Direction) != "" {
		snap, err = store.MoveProvider(ctx, req.Kind, req.ID, req.Direction)
	} else {
		return EncodeError(errors.New("addons.reorder requires either providers list or kind, id, and direction"))
	}
	if err != nil {
		return EncodeError(fmt.Errorf("addons.reorder: %w", err))
	}
	_ = r.Emit("addons.updated", map[string]any{"action": "reorder"})
	return EncodeOK(buildAddonsListResponse(snap, daemonClient, paths))
}

func (r *Router) handleAddonsTest(ctx context.Context, resolver *resolvers.StreamResolver, reqJSON []byte) []byte {
	if resolver == nil {
		return EncodeError(errors.New("stream resolver is not initialized"))
	}
	var req AddonsTestRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid addons.test request: %w", err))
	}
	track := req.resolvedTrack()
	if strings.TrimSpace(track.Title) == "" && strings.TrimSpace(track.ArtistName) == "" && strings.TrimSpace(track.RecordingMBID) == "" {
		return EncodeError(errors.New("addons.test requires title, artist, or recording_mbid"))
	}
	results, err := resolver.TestExternalProviders(ctx, track, req.ProviderID)
	if err != nil {
		return EncodeError(fmt.Errorf("addons.test: %w", err))
	}
	return EncodeOK(AddonsTestResponse{
		QueryTrack: track,
		Results:    results,
	})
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
	if folder := strings.TrimSpace(req.FolderID); folder != "" {
		if moveErr := libStore.MovePlaylistToFolder(ctx, pl.ID, folder); moveErr != nil {
			_ = libStore.DeletePlaylist(ctx, pl.ID)
			return encodeSmartCommandError("library.playlists.create", moveErr)
		}
		if refreshed, getErr := libStore.GetPlaylist(ctx, pl.ID); getErr == nil {
			pl = refreshed
		}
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
	if pl.Kind == library.PlaylistKindSmart {
		evaluated, preview, smartTracks, evalErr := libStore.EvaluateSmartPlaylist(ctx, id, 0)
		if evalErr != nil {
			return encodeSmartCommandError("library.playlists.tracks", evalErr)
		}
		rules, _, rulesErr := libStore.GetSmartPlaylistRules(ctx, id)
		if rulesErr != nil {
			return encodeSmartCommandError("library.playlists.tracks", rulesErr)
		}
		if smartTracks == nil {
			smartTracks = []library.PlaylistTrack{}
		}
		return EncodeOK(PlaylistTracksResponse{
			Playlist: evaluated,
			Tracks:   smartTracks,
			Smart:    &smartPlaylistInfo{Rules: rules, Preview: preview},
		})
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
		return encodeSmartCommandError("library.playlists.addTrack", err)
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
		return encodeSmartCommandError("library.playlists.removeTrack", err)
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
		return encodeSmartCommandError("library.playlists.reorder", err)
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

func (r *Router) handleLibraryHistoryRecord(ctx context.Context, libStore *library.LibraryStore, albumCache *library.AlbumCacheManager, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if libStore == nil {
		return EncodeError(errors.New("library store is not initialized"))
	}
	// UI M21: the payload is additive (nested `source` hint). The hint is deliberately
	// NOT persisted to play_history; it only seeds the durable album-cache job, so a
	// future reader must not add a play_history migration for it.
	var req historyRecordRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid library.history.record request: %w", err))
	}
	recorded, err := libStore.RecordPlay(ctx, req.PlayHistoryEntry)
	if err != nil {
		return EncodeError(fmt.Errorf("library.history.record: %w", err))
	}
	_ = r.Emit("library.updated", map[string]any{"section": "history", "track_key": recorded.TrackKey})
	if req.TemporaryPreview {
		// UI M88: an ephemeral YouTube preview must never enqueue a competing
		// album auto-cache job for the album whose chosen download is still running.
		return EncodeOK(recorded)
	}
	var hint library.AlbumSourceHint
	if parsed, ok := parsePlaybackSourceHint(req.Source); ok {
		hint = parsed
	} else if len(bytes.TrimSpace(req.Source)) > 0 && r.logger != nil {
		r.logger.Debug("ignoring malformed playback source hint")
	}
	enqueueAlbumAutoCache(ctx, albumCache, settingsStore, r.logger, recorded, hint, func(albumKey, albumMBID string) bool {
		if mbid := strings.TrimSpace(albumMBID); mbid != "" && r.offlineMgr != nil && r.offlineMgr.ScopeActive(library.OfflineScopeAlbum, mbid) {
			return true
		}
		if r.activeDownloads != nil && r.activeDownloads.HasActiveAlbum(albumKey, albumMBID) {
			return true
		}
		return false
	})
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
	// Metadata (or "all") cache clears must also drop the router-level search
	// result cache so the next search reflects the cleared provider cache.
	if target := strings.ToLower(strings.TrimSpace(req.Target)); target == "" || target == "all" || target == "metadata" {
		r.invalidateSearchCache()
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
// EncodeErrorCode marshals an error envelope with a stable machine code.
func EncodeErrorCode(code string, err error) []byte {
	msg := "unknown error"
	if err != nil {
		msg = err.Error()
	}
	b, marshalErr := json.Marshal(Envelope{OK: false, Error: msg, Code: code})
	if marshalErr != nil {
		return []byte(`{"ok":false,"error":"failed to marshal error envelope"}`)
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
