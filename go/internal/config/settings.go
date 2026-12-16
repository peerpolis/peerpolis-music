package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MetadataSettings controls metadata providers and optional enrichment API keys.
type MetadataSettings struct {
	MusicBrainzEnabled     bool   `json:"musicbrainz_enabled"`
	CoverArtArchiveEnabled bool   `json:"coverartarchive_enabled"`
	ListenBrainzEnabled    bool   `json:"listenbrainz_enabled"`
	LRCLIBEnabled          bool   `json:"lrclib_enabled"`
	TheAudioDBEnabled      bool   `json:"theaudiodb_enabled"`
	TheAudioDBAPIKey       string `json:"theaudiodb_api_key"`
	FanartTVEnabled        bool   `json:"fanarttv_enabled"`
	FanartTVAPIKey         string `json:"fanarttv_api_key"`
	LastFMEnabled          bool   `json:"lastfm_enabled"`
	LastFMAPIKey           string `json:"lastfm_api_key"`
	DeezerEnabled          bool   `json:"deezer_enabled"`
}

// DaemonSettings configures the connection to the local peerpolisd gRPC control API
// and optional HTTP Range streaming base URL override.
type DaemonSettings struct {
	GRPCAddr              string `json:"grpc_addr"`
	StreamBaseURLOverride string `json:"stream_base_url_override"`
}

const (
	ExternalFallbackAuto = "auto"
	ExternalFallbackAsk  = "ask"

	AudioBackendAuto = "auto"
	AudioBackendMPV  = "mpv"
	AudioBackendQt   = "qt"

	ReplayGainOff   = "off"
	ReplayGainTrack = "track"
	ReplayGainAlbum = "album"

	MinCrossfadeSec       = 0.0
	MaxCrossfadeSec       = 12.0
	MinReplayGainPreampDB = -6.0
	MaxReplayGainPreampDB = 6.0

	// UI Milestone 64: persisted playback comfort defaults.
	MinPlaybackSpeed     = 0.5
	MaxPlaybackSpeed     = 2.0
	DefaultPlaybackSpeed = 1.0

	// UI Milestone 93: persisted sleep-timer and playback-speed preset slots.
	SleepPresetSlotCount   = 4
	SleepPresetStepMinutes = 5
	SleepPresetMinMinutes  = 5
	SleepPresetMaxMinutes  = 720
	SpeedPresetSlotCount   = 8
	SpeedPresetStep        = 0.05
	SpeedPresetMin         = MinPlaybackSpeed
	SpeedPresetMax         = MaxPlaybackSpeed
	SpeedPresetFixedSlot   = 3
	SpeedPresetFixedValue  = 1.0

	SourceKindArchive            = "archive"
	SourceKindDebridCached       = "debrid_cached"
	SourceKindPeerPolisGroup     = "peerpolis_groups"
	SourceKindPublicSwarm        = "public_swarm"
	SourceKindYouTubeMusic       = "youtube_music"
	DefaultWeakTorrentMinSeeders = 2
	MaxWeakTorrentMinSeeders     = 10

	// UI Milestone 60: measured, independently configurable source-resolution
	// budgets. They are user-facing seconds; internal phases derive from them.
	DefaultAlbumSourceBudgetSec = 45
	MinAlbumSourceBudgetSec     = 10
	MaxAlbumSourceBudgetSec     = 120
	DefaultTrackSourceBudgetSec = 15
	MinTrackSourceBudgetSec     = 3
	MaxTrackSourceBudgetSec     = 30
)

// DefaultSourceOrder returns the default remote source priority order.
// Local / on-disk sources always rank first outside this list.
func DefaultSourceOrder() []string {
	return []string{
		SourceKindArchive,
		SourceKindDebridCached,
		SourceKindPeerPolisGroup,
		SourceKindPublicSwarm,
		SourceKindYouTubeMusic,
	}
}

// NormalizeSourceOrder canonicalizes a remote source priority list, preserving
// first occurrences, dropping unknown entries, and backfilling any omitted
// canonical kinds in default order so the result always has length 4.
func NormalizeSourceOrder(order []string) []string {
	defaults := DefaultSourceOrder()
	out := make([]string, 0, len(defaults))
	seen := make(map[string]struct{}, len(defaults))
	for _, raw := range order {
		var canonical string
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case SourceKindArchive, "internet_archive", "archive_org", "archive.org":
			canonical = SourceKindArchive
		case SourceKindDebridCached, "debrid", "debrid-cached":
			canonical = SourceKindDebridCached
		case SourceKindPeerPolisGroup, "groups", "peerpolis", "peerpolis-groups":
			canonical = SourceKindPeerPolisGroup
		case SourceKindPublicSwarm, "swarm", "public-swarm":
			canonical = SourceKindPublicSwarm
		case SourceKindYouTubeMusic, "youtube", "yt", "ytm", "youtube-music":
			canonical = SourceKindYouTubeMusic
		default:
			continue
		}
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	for _, kind := range defaults {
		if _, ok := seen[kind]; !ok {
			seen[kind] = struct{}{}
			out = append(out, kind)
		}
	}
	return out
}

// DefaultSleepPresetMinutes and DefaultSpeedPresetValues are the out-of-the-box
// UI M93 preset rows. Callers must treat them as read-only and copy before editing.
var (
	DefaultSleepPresetMinutes = []int{15, 30, 60, 90}
	DefaultSpeedPresetValues  = []float64{0.5, 0.75, 0.9, 1.0, 1.25, 1.5, 1.75, 2.0}
)

// PlaybackSettings configures preferred audio quality, stream resolution preferences,
// output device, default volume, and UI Milestone 6 audiophile playback controls.
type PlaybackSettings struct {
	QualityProfile        string  `json:"quality_profile"`         // "lossless", "balanced", or "fastest"
	PreferPeerPolisGroups bool    `json:"prefer_peerpolis_groups"` // default true
	ExternalFallbackMode  string  `json:"external_fallback_mode"`  // "auto" or "ask"
	AudioOutputDeviceID   string  `json:"audio_output_device_id"`
	Volume                float64 `json:"volume"`
	// PauseOnMute pauses playback when the user mutes the player (UI M84).
	PauseOnMute    bool    `json:"pause_on_mute"`
	AudioBackend   string  `json:"audio_backend"`   // "auto", "mpv", or "qt"
	GaplessEnabled bool    `json:"gapless_enabled"` // default true
	CrossfadeSec   float64 `json:"crossfade_sec"`   // 0..12 seconds, default 0
	Speed          float64 `json:"speed"`           // 0.5..2.0, default 1.0
	SilenceSkip    bool    `json:"silence_skip"`    // default false
	// UI Milestone 93: editable persisted sleep/speed preset slots.
	SleepPresetMinutes        []int     `json:"sleep_preset_minutes"`        // 4 slots, defaults [15 30 60 90]
	SpeedPresetValues         []float64 `json:"speed_preset_values"`         // 8 slots, defaults [0.5 0.75 0.9 1.0 1.25 1.5 1.75 2.0]
	ReplayGainMode            string    `json:"replaygain_mode"`             // "off", "track", or "album"
	ReplayGainPreampDB        float64   `json:"replaygain_preamp_db"`        // -6.0..+6.0 dB, default 0.0
	ReplayGainPreventClipping bool      `json:"replaygain_prevent_clipping"` // default true
	EQEnabled                 bool      `json:"eq_enabled"`                  // default false
	EQActivePresetID          string    `json:"eq_active_preset_id"`         // default "flat"
	PrefetchEnabled           bool      `json:"prefetch_enabled"`            // default true
	PrefetchTier4             bool      `json:"prefetch_tier4"`              // default true
	WarmOnAlbumView           bool      `json:"warm_on_album_view"`          // default false
	AlbumAutoCache            bool      `json:"album_auto_cache"`            // default false
	PreferDebridOverSwarm     bool      `json:"prefer_debrid_over_swarm"`    // default true
	SourceOrder               []string  `json:"source_order"`                // ordered permutation of ["archive", "debrid_cached", "peerpolis_groups", "public_swarm", "youtube_music"]
	WeakTorrentMinSeeders     int       `json:"weak_torrent_min_seeders"`    // 1..10; default 2 (0-1 seeders without Debrid cache treated as unusable)
	// UI Milestone 60: independent, live-applied album/track source budgets.
	AlbumSourceBudgetSec int `json:"album_source_budget_sec"` // 10..120; default 45
	TrackSourceBudgetSec int `json:"track_source_budget_sec"` // 3..30; default 10
}

// NetworkSettings configures Wi-Fi vs. metered quality profiles, sync/seeding constraints,
// and explicit offline mode.
type NetworkSettings struct {
	WiFiQualityProfile       string `json:"wifi_quality_profile"`        // "lossless", "balanced", or "fastest"
	MeteredQualityProfile    string `json:"metered_quality_profile"`     // "lossless", "balanced", or "fastest"
	WiFiOnlyTier0Sync        bool   `json:"wifi_only_tier0_sync"`        // default true
	WiFiOnlyProactiveSeeding bool   `json:"wifi_only_proactive_seeding"` // default true
	ChargingOnlySync         bool   `json:"charging_only_sync"`          // default false
	OfflineModeForced        bool   `json:"offline_mode_forced"`         // default false
	WiFiOnlyAlbumCache       bool   `json:"wifi_only_album_cache"`       // default true
	PrefetchOnMetered        bool   `json:"prefetch_on_metered"`         // default false
}

// OfflineSettings configures the client-owned offline downloads directory.
// Dir is an absolute path override; empty means "use the platform default".
// The value is only written through offline.setDir so it is always validated.
type OfflineSettings struct {
	Dir string `json:"dir"`
}

const (
	// DefaultMirrorMaxBytes is the default 10 GiB storage budget for the remote-daemon library mirror.
	DefaultMirrorMaxBytes uint64 = 10 << 30
	// MinMirrorMaxBytes is the minimum 256 MiB storage budget for the remote-daemon library mirror.
	MinMirrorMaxBytes uint64 = 256 << 20
)

// MirrorSettings configures the client-local library mirror used when connected to a remote peerpolisd.
type MirrorSettings struct {
	Enabled  bool   `json:"enabled"`
	Dir      string `json:"dir"`
	MaxBytes uint64 `json:"max_bytes"`
}

// DebridProviderSettings configures one neutral Debrid provider account.
// Token is a secret: it is never logged, never returned to QML, and only used in
// Authorization headers to the provider's configured base URL.
type DebridProviderSettings struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // realdebrid, torbox, alldebrid, generic
	Name    string `json:"name"`
	BaseURL string `json:"base_url,omitempty"`
	Token   string `json:"token,omitempty"`
	Enabled bool   `json:"enabled"`
	// SourceServe opts this account into the UI M26 owner-account Debrid
	// source-peer role. It never leaves this process and is not sent to a peer.
	SourceServe    bool   `json:"source_serve,omitempty"`
	PriorityOrder  int    `json:"priority_order"`
	AccountLabel   string `json:"account_label,omitempty"`
	Plan           string `json:"plan,omitempty"`
	PlanExpiresAt  int64  `json:"plan_expires_at_unix,omitempty"`
	LastTestAtUnix int64  `json:"last_test_at_unix,omitempty"`
	LastTestOK     bool   `json:"last_test_ok,omitempty"`
	LastError      string `json:"last_error,omitempty"`
}

// DebridCloudSettings configures server-side cloud caching. The zero value must mean
// "manual, conservative": no automatic submissions and one slot per provider.
type DebridCloudSettings struct {
	// Mode is "manual" (default) or "auto". Automatic submission only happens when
	// the user explicitly plays a source that the provider has not cached.
	Mode string `json:"mode"`
	// MaxConcurrentJobs is the global cap on jobs that hold a provider slot (1..8).
	MaxConcurrentJobs int `json:"max_concurrent_jobs"`
	// PerProviderCap is the cap per provider (1..4).
	PerProviderCap int `json:"per_provider_cap"`
	// AutoDownloadAfterCache opts into pulling a fully cached album into the local
	// offline directory once the provider reports ready.
	AutoDownloadAfterCache bool `json:"auto_download_after_cache"`
	// CacheDownloadedTorrents opts into warming the provider's server-side cache
	// for content this peer downloaded locally from a public torrent. Default off.
	CacheDownloadedTorrents bool `json:"cache_downloaded_torrents"`
	// CacheProviderIDs is the explicit per-provider consent list for warming.
	// An empty list means no provider may be warmed automatically.
	CacheProviderIDs []string `json:"cache_provider_ids,omitempty"`
}

// DebridSettings configures the Debrid provider registry.
type DebridSettings struct {
	Enabled   bool                     `json:"enabled"`
	Providers []DebridProviderSettings `json:"providers"`
	Cloud     DebridCloudSettings      `json:"cloud"`
}

// DebridSourcePeer is one manually configured Core M18 source peer. Requests are
// hash-only; the peer ID is validated by the app layer and never used as a
// search transport.
type DebridSourcePeer struct {
	ID            string `json:"id"`
	Label         string `json:"label,omitempty"`
	PeerID        string `json:"peer_id"`
	Multiaddr     string `json:"multiaddr,omitempty"`
	CreatedAtUnix int64  `json:"created_at_unix,omitempty"`
}

// DebridSourceSettings is the client-side consent and requester configuration for
// the Core M18 Debrid source-peer role. The daemon role itself is TOML-only;
// these fields never enable it.
type DebridSourceSettings struct {
	// OwnerClientEnabled is the explicit human consent to fulfil source fills for
	// the local daemon. It is never inferred from the daemon role and defaults off.
	OwnerClientEnabled bool `json:"owner_client_enabled"`
	// OwnerMaxConcurrentFills bounds simultaneous provider-linked fills (1..4).
	OwnerMaxConcurrentFills int `json:"owner_max_concurrent_fills"`
	// RequesterPeers is the manual source-peer list used by the request flow.
	RequesterPeers []DebridSourcePeer `json:"requester_peers"`
	// RequestTimeoutMS overrides the source-request timeout; 0 = daemon default.
	RequestTimeoutMS uint32 `json:"request_timeout_ms"`
	// MetainfoDir is an optional owner-side directory of hash-named .torrent files
	// (<info_hash>.torrent) used as a local metadata source for dead torrents. It
	// is read-only and never sent to the daemon as a path. UI M26.7 also consults
	// it on the requester side before a source request.
	MetainfoDir string `json:"metainfo_dir,omitempty"`
	// IndexerMetainfoLookup allows the client to query the user's configured
	// Torznab indexers for missing .torrent metadata (by info hash). It applies
	// to source requests the user starts and fills this client serves; the hash
	// is sent to those indexers. UI M26.7, defaults on.
	IndexerMetainfoLookup bool `json:"indexer_metainfo_lookup"`
}

// UI M26 Debrid source-peer limits, shared by the app layer, UI copy and tests.
const (
	DefaultDebridSourceConcurrency = 2
	DebridSourceConcurrencyMin     = 1
	DebridSourceConcurrencyMax     = 4
	DebridSourceMaxPeers           = 20
	DebridSourcePeerLabelMax       = 64
	DebridSourceRequestTimeoutMax  = 45 * 60 * 1000
)

// Cloud cache limits, exposed so the UI and handlers agree on the same range.
const (
	DebridCloudModeManual = "manual"
	DebridCloudModeAuto   = "auto"

	DebridCloudMaxConcurrentMin = 1
	DebridCloudMaxConcurrentMax = 8
	DebridCloudPerProviderMin   = 1
	DebridCloudPerProviderMax   = 4
)

// NormalizedCloudMode maps unknown/empty modes to manual.
func NormalizedCloudMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case DebridCloudModeAuto:
		return DebridCloudModeAuto
	default:
		return DebridCloudModeManual
	}
}

// ClampCloudInt clamps v into [min,max]. A value <= 0 means "use fallback".
func ClampCloudInt(v, min, max, fallback int) int {
	if v <= 0 {
		v = fallback
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// NormalizeCloud clamps a cloud settings value into its valid range.
func NormalizeCloud(in DebridCloudSettings) DebridCloudSettings {
	out := in
	out.Mode = NormalizedCloudMode(in.Mode)
	out.MaxConcurrentJobs = ClampCloudInt(in.MaxConcurrentJobs, DebridCloudMaxConcurrentMin, DebridCloudMaxConcurrentMax, 2)
	out.PerProviderCap = ClampCloudInt(in.PerProviderCap, DebridCloudPerProviderMin, DebridCloudPerProviderMax, 1)
	out.CacheProviderIDs = NormalizeCloudProviderIDs(in.CacheProviderIDs)
	return out
}

// DebridCloudMaxWarmProviders bounds the per-provider consent list.
const DebridCloudMaxWarmProviders = 16

// NormalizeCloudProviderIDs trims, drops empty/duplicate ids and caps the list.
func NormalizeCloudProviderIDs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= DebridCloudMaxWarmProviders {
			break
		}
	}
	return out
}

// CloudWarmAllowed reports whether providerID may be warmed automatically.
func CloudWarmAllowed(cloud DebridCloudSettings, providerID string) bool {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return false
	}
	for _, id := range cloud.CacheProviderIDs {
		if id == providerID {
			return true
		}
	}
	return false
}

// AcoustIDSettings configures optional Chromaprint/AcoustID audio fingerprinting.
type AcoustIDSettings struct {
	APIKey     string `json:"api_key"`
	FpcalcPath string `json:"fpcalc_path"`
}

// ScrobbleSettings configures ListenBrainz and Last.fm scrobbling.
//
// UI M79 moved every credential out of settings.json: the session key, the
// ListenBrainz token and a user-supplied Last.fm key/secret live in the OS
// keyring (or, with explicit consent, a 0600 file) behind secretstore. The
// legacy fields below are still parsed so an existing installation migrates
// without losing its session; normalizeSettings immediately moves them into
// LegacySecrets, which is never marshalled, and RedactedForLog/SettingsBridgePayload
// strip them as defence in depth.
type ScrobbleSettings struct {
	ListenBrainzEnabled bool `json:"listenbrainz_enabled"`
	LastFMEnabled       bool `json:"lastfm_enabled"`
	// LastFMAccount is the Last.fm username reported by auth.getSession. It is a
	// display name, not a credential, so it may be persisted for offline display.
	LastFMAccount string `json:"lastfm_account,omitempty"`
	// AllowFileSecretFallback records explicit consent to store credentials in a
	// 0600 file when no OS keyring is available. It is a boolean, never a secret.
	AllowFileSecretFallback bool `json:"allow_file_secret_fallback"`

	// LegacySecrets carries credentials read from a pre-M79 settings.json until
	// the app migrates them into the secret store. Never persisted, never logged,
	// never sent across the ABI.
	LegacySecrets LegacyScrobbleSecrets `json:"-"`

	// Deprecated: parsed only to migrate into the secret store.
	ListenBrainzToken string `json:"listenbrainz_token,omitempty"`
	// Deprecated: parsed only to migrate into the secret store.
	LastFMAPIKey string `json:"lastfm_api_key,omitempty"`
	// Deprecated: parsed only to migrate into the secret store.
	LastFMAPISecret string `json:"lastfm_api_secret,omitempty"`
	// Deprecated: parsed only to migrate into the secret store.
	LastFMSessionKey string `json:"lastfm_session_key,omitempty"`
}

// LegacyScrobbleSecrets is the one-shot payload handed to the migration code.
type LegacyScrobbleSecrets struct {
	ListenBrainzToken string
	LastFMAPIKey      string
	LastFMAPISecret   string
	LastFMSessionKey  string
}

// Present reports whether any legacy credential was found.
func (l LegacyScrobbleSecrets) Present() bool {
	return strings.TrimSpace(l.ListenBrainzToken) != "" ||
		strings.TrimSpace(l.LastFMAPIKey) != "" ||
		strings.TrimSpace(l.LastFMAPISecret) != "" ||
		strings.TrimSpace(l.LastFMSessionKey) != ""
}

// HasLastFMSession reports whether a Last.fm session key was migrated.
func (l LegacyScrobbleSecrets) HasLastFMSession() bool {
	return strings.TrimSpace(l.LastFMSessionKey) != ""
}

// HasLastFMUserCredential reports whether a user-supplied app key/secret was migrated.
func (l LegacyScrobbleSecrets) HasLastFMUserCredential() bool {
	return strings.TrimSpace(l.LastFMAPIKey) != "" && strings.TrimSpace(l.LastFMAPISecret) != ""
}

// TakeLegacySecrets returns the pending legacy credentials found in settings.json.
// The caller migrates them and then clears Settings.Scrobble.LegacySecrets through
// SettingsStore.Mutate, so a failed migration can be retried on the next start.
func (s ScrobbleSettings) TakeLegacySecrets() LegacyScrobbleSecrets {
	return s.LegacySecrets
}

// absorbLegacy moves any credential still present on the deprecated fields into
// LegacySecrets and blanks the fields so they can never be marshalled again.
func (s *ScrobbleSettings) absorbLegacy() {
	if v := strings.TrimSpace(s.ListenBrainzToken); v != "" {
		s.LegacySecrets.ListenBrainzToken = v
	}
	if v := strings.TrimSpace(s.LastFMAPIKey); v != "" {
		s.LegacySecrets.LastFMAPIKey = v
	}
	if v := strings.TrimSpace(s.LastFMAPISecret); v != "" {
		s.LegacySecrets.LastFMAPISecret = v
	}
	if v := strings.TrimSpace(s.LastFMSessionKey); v != "" {
		s.LegacySecrets.LastFMSessionKey = v
	}
	s.ListenBrainzToken = ""
	s.LastFMAPIKey = ""
	s.LastFMAPISecret = ""
	s.LastFMSessionKey = ""
}

// DebugSettings configures persistent verbose debug logging and in-app diagnostics.
type DebugSettings struct {
	Enabled bool `json:"enabled"`
}

// TrackerSettings configures managed tracker preferences. Tracker records live in
// SQLite; settings only carry the two booleans, never URLs or hashes.
type TrackerSettings struct {
	// UseManagedTrackers appends enabled open public trackers to external public
	// stream requests once injection is active. Default true: with an empty store
	// the request is byte-identical to no managed trackers.
	UseManagedTrackers bool `json:"use_managed_trackers"`
	// AutoEnableDiscovered enables newly learned open trackers at insert time.
	// Default false so learned rows wait for explicit review.
	AutoEnableDiscovered bool `json:"auto_enable_discovered"`
}

// DesktopSettings is the UI M68 client-local desktop integration policy. It
// covers the tray/mini player, actionable OS notifications, the update check
// and the opt-in local crash report. It holds no secrets and no paths.
type DesktopSettings struct {
	TrayEnabled                  bool   `json:"tray_enabled"`
	CloseToTray                  bool   `json:"close_to_tray"`
	CloseToTrayHintShown         bool   `json:"close_to_tray_hint_shown"`
	NotificationsEnabled         bool   `json:"notifications_enabled"`
	NotifyDownloads              bool   `json:"notify_downloads"`
	NotifyPlaybackErrors         bool   `json:"notify_playback_errors"`
	NotifyUpdateAvailable        bool   `json:"notify_update_available"`
	NotificationsIncludeTitles   bool   `json:"notifications_include_titles"`
	UpdateCheckEnabled           bool   `json:"update_check_enabled"`
	UpdateChannel                string `json:"update_channel"`
	UpdateNoticeDismissedVersion string `json:"update_notice_dismissed_version"`
	CrashReportsEnabled          bool   `json:"crash_reports_enabled"`
}

// Settings is the persisted JSON application configuration.
type Settings struct {
	Metadata MetadataSettings `json:"metadata"`
	Daemon   DaemonSettings   `json:"daemon"`
	Playback PlaybackSettings `json:"playback"`
	Network  NetworkSettings  `json:"network"`
	Offline  OfflineSettings  `json:"offline"`
	Mirror   MirrorSettings   `json:"mirror"`
	AcoustID AcoustIDSettings `json:"acoustid"`
	Scrobble ScrobbleSettings `json:"scrobble"`
	Debug    DebugSettings    `json:"debug"`
	Debrid   DebridSettings   `json:"debrid"`
	// DebridSource is the UI M26 owner-consent and manual source-peer config for
	// the Core M18 Debrid source-peer role.
	DebridSource DebridSourceSettings `json:"debrid_source"`
	Trackers     TrackerSettings      `json:"trackers"`
	// Search is the UI M30 client-local search convenience configuration.
	Search SearchSettings `json:"search"`
	// PlaybackSession is the UI M56 client-local playback session configuration.
	PlaybackSession PlaybackSessionSettings `json:"playback_session"`
	// Continuity is the UI M71 client-local cross-device continuity configuration.
	Continuity ContinuitySettings `json:"continuity"`
	// RemoteControl is the UI M70 client-local remote playback target policy:
	// the master switch and the controllers this device allowed.
	RemoteControl RemoteControlSettings `json:"remote_control"`
	// Cast is the UI M66 client-local recall of the last used DLNA renderer.
	Cast CastSettings `json:"cast"`
	// Desktop is the UI M68 client-local desktop integration policy.
	Desktop DesktopSettings `json:"desktop"`
	// HomeDiscover configures the optional discovery shelves shown on HomeView (UI M42).
	HomeDiscover HomeDiscoverSettings `json:"home_discover"`
}

// HomeDiscoverSettings configures which shelves appear in Home -> Discover Music.
// CastSettings remembers the last renderer the user cast to so the picker can
// offer it first. It never stores credentials or media URLs: only the device's
// identity and its description/control endpoints (both are LAN metadata).
type CastSettings struct {
	// ChromecastEnabled toggles Chromecast/Google TV discovery and casting.
	// A nil pointer means enabled, so existing settings files keep the default.
	ChromecastEnabled  *bool  `json:"chromecast_enabled,omitempty"`
	LastDeviceKind     string `json:"last_device_kind"`
	LastDeviceUDN      string `json:"last_device_udn"`
	LastDeviceName     string `json:"last_device_name"`
	LastDeviceAddr     string `json:"last_device_addr"`
	LastDescriptionURL string `json:"last_description_url"`
	LastControlURL     string `json:"last_control_url"`
}

const (
	castMaxUDNLen  = 128
	castMaxNameLen = 128
	castMaxURLLen  = 512
)

type HomeDiscoverSettings struct {
	FreshReleasesEnabled   bool   `json:"fresh_releases_enabled"`
	PopularAllTimeEnabled  bool   `json:"popular_all_time_enabled"`
	PopularMonthEnabled    bool   `json:"popular_month_enabled"`
	PopularByGenreEnabled  bool   `json:"popular_by_genre_enabled"`
	SelectedGenre          string `json:"selected_genre"`
	PopularByDecadeEnabled bool   `json:"popular_by_decade_enabled"`
	SelectedDecade         int    `json:"selected_decade"`
}

const (
	DefaultHomeGenre  = "rock"
	DefaultHomeDecade = 1990
	MinHomeDecade     = 1950
	MaxHomeDecade     = 2020
)

// NormalizeHomeGenre trims and lowercases a user-selected genre, falling back
// to "rock" when empty or overly long.
func NormalizeHomeGenre(raw string) string {
	g := strings.ToLower(strings.TrimSpace(raw))
	g = strings.Join(strings.Fields(g), " ")
	if g == "" || len(g) > 48 {
		return DefaultHomeGenre
	}
	return g
}

// NormalizeHomeDecade snaps a year or decade into [1950..2020] decadal multiples.
func NormalizeHomeDecade(decade int) int {
	if decade < MinHomeDecade || decade > MaxHomeDecade+9 {
		return DefaultHomeDecade
	}
	return (decade / 10) * 10
}

// SearchSettings controls client-local search conveniences (UI M30).
type SearchSettings struct {
	// RememberHistory persists submitted search queries on this device. Default true;
	// turning it off deletes the stored rows through search.history.setEnabled.
	RememberHistory bool `json:"remember_history"`
}

// PlaybackSessionSettings controls client-local playback session persistence (UI M56).
type PlaybackSessionSettings struct {
	// RememberSession persists the queue, shuffle order, repeat mode, current track and
	// playhead on this device. Default true; turning it off deletes the stored rows.
	// The session itself lives in SQLite; this flag is a policy switch, never state.
	RememberSession bool `json:"remember_session"`
}

// ContinuitySettings controls the client-local cross-device continuity policy
// (UI M71). The playback state itself lives in the daemon's Tier 0 self-group;
// this struct only decides whether this device shares, lists and prompts.
type ContinuitySettings struct {
	// Enabled is the master switch: it publishes this device's playback state and
	// allows listing and continuing other devices. Default true.
	Enabled bool `json:"enabled"`
	// PromptOnLaunch offers the freshest other-device state as a launch banner.
	// Default true. Turning Enabled off also suppresses the prompt.
	PromptOnLaunch bool `json:"prompt_on_launch"`
	// NeverAskDeviceIDs suppresses the launch prompt for specific daemon device
	// ids. Bounded to ContinuityMaxNeverAsk entries of at most
	// ContinuityMaxNeverAskIDLen characters. Prompts only: the device remains
	// listed and continuable on demand.
	NeverAskDeviceIDs []string `json:"never_ask_device_ids"`
}

const (
	// ContinuityMaxNeverAsk bounds the persisted "never ask" device list.
	ContinuityMaxNeverAsk = 50
	// ContinuityMaxNeverAskIDLen bounds one persisted device id.
	ContinuityMaxNeverAskIDLen = 128
)

// NormalizeContinuityNeverAsk trims, dedupes and bounds a "never ask" device id
// list, preserving insertion order (oldest first) and dropping the oldest id
// when the cap is exceeded. It is applied on every settings write so a caller
// cannot grow the persisted list without bound.
// RemoteControlSettings is the UI M70 client-local remote playback target policy.
// It never stores a token secret: consents are keyed by the public token id.
type RemoteControlSettings struct {
	// Enabled lets other devices control this player after they are allowed.
	// Default true; off detaches the player stream within one heartbeat.
	Enabled bool `json:"enabled"`
	// ShowCommandToasts shows a short notification when another device acts.
	ShowCommandToasts bool `json:"show_command_toasts"`
	// Consents is the bounded controller allow-list.
	Consents []RemoteControlConsent `json:"consents"`
}

// RemoteControlConsent is one controller this device allowed.
type RemoteControlConsent struct {
	TokenID         string   `json:"token_id"`
	Label           string   `json:"label"`
	Scopes          []string `json:"scopes"`
	GrantedAtUnixMS int64    `json:"granted_at_unix_ms"`
	ExpiresAtUnixMS int64    `json:"expires_at_unix_ms"`
}

const (
	// RemoteControlMaxConsents bounds the persisted controller allow-list.
	RemoteControlMaxConsents = 16
	// RemoteControlMaxLabelLen bounds one controller label in runes.
	RemoteControlMaxLabelLen = 64
	// RemoteControlMaxTokenIDLen bounds one controller token id.
	RemoteControlMaxTokenIDLen = 64
	// RemoteControlConsentDays is the consent lifetime; the user can revoke
	// earlier from Settings or from the console.
	RemoteControlConsentDays = 90
)

// NormalizeRemoteControlConsents trims, dedupes, bounds and drops expired
// consents. It runs on every settings write so a stale payload cannot grow the
// list or resurrect an expired grant.
func NormalizeRemoteControlConsents(raw []RemoteControlConsent, nowMS int64) []RemoteControlConsent {
	out := make([]RemoteControlConsent, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, c := range raw {
		id := strings.TrimSpace(c.TokenID)
		if id == "" || len(id) > RemoteControlMaxTokenIDLen || seen[id] {
			continue
		}
		if c.ExpiresAtUnixMS > 0 && c.ExpiresAtUnixMS <= nowMS {
			continue
		}
		seen[id] = true
		label := truncateRunes(strings.TrimSpace(c.Label), RemoteControlMaxLabelLen)
		scopes := make([]string, 0, 2)
		for _, scope := range c.Scopes {
			scope = strings.TrimSpace(scope)
			if (scope == "transport" || scope == "volume") && !containsString(scopes, scope) {
				scopes = append(scopes, scope)
			}
		}
		if !containsString(scopes, "transport") {
			continue
		}
		out = append(out, RemoteControlConsent{
			TokenID:         id,
			Label:           label,
			Scopes:          scopes,
			GrantedAtUnixMS: c.GrantedAtUnixMS,
			ExpiresAtUnixMS: c.ExpiresAtUnixMS,
		})
	}
	if len(out) > RemoteControlMaxConsents {
		out = out[len(out)-RemoteControlMaxConsents:]
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func NormalizeContinuityNeverAsk(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > ContinuityMaxNeverAskIDLen || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) > ContinuityMaxNeverAsk {
		out = out[len(out)-ContinuityMaxNeverAsk:]
	}
	return out
}

// RedactedForLog returns a copy of Settings with all API keys, tokens, and secrets redacted.
func (s Settings) RedactedForLog() Settings {
	redact := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return ""
		}
		return "[REDACTED]"
	}
	s.Metadata.TheAudioDBAPIKey = redact(s.Metadata.TheAudioDBAPIKey)
	s.Metadata.FanartTVAPIKey = redact(s.Metadata.FanartTVAPIKey)
	s.Metadata.LastFMAPIKey = redact(s.Metadata.LastFMAPIKey)
	s.AcoustID.APIKey = redact(s.AcoustID.APIKey)
	s.Scrobble.ListenBrainzToken = redact(s.Scrobble.ListenBrainzToken)
	s.Scrobble.LastFMAPIKey = redact(s.Scrobble.LastFMAPIKey)
	s.Scrobble.LastFMAPISecret = redact(s.Scrobble.LastFMAPISecret)
	s.Scrobble.LastFMSessionKey = redact(s.Scrobble.LastFMSessionKey)
	s.Scrobble.LegacySecrets.ListenBrainzToken = redact(s.Scrobble.LegacySecrets.ListenBrainzToken)
	s.Scrobble.LegacySecrets.LastFMAPIKey = redact(s.Scrobble.LegacySecrets.LastFMAPIKey)
	s.Scrobble.LegacySecrets.LastFMAPISecret = redact(s.Scrobble.LegacySecrets.LastFMAPISecret)
	s.Scrobble.LegacySecrets.LastFMSessionKey = redact(s.Scrobble.LegacySecrets.LastFMSessionKey)
	for i := range s.Debrid.Providers {
		s.Debrid.Providers[i].Token = redact(s.Debrid.Providers[i].Token)
	}
	for i := range s.DebridSource.RequesterPeers {
		s.DebridSource.RequesterPeers[i].PeerID = redact(s.DebridSource.RequesterPeers[i].PeerID)
		s.DebridSource.RequesterPeers[i].Multiaddr = redact(s.DebridSource.RequesterPeers[i].Multiaddr)
	}
	return s
}

// ProviderKinds is the closed set of Debrid adapter kinds.
var ProviderKinds = []string{"realdebrid", "torbox", "alldebrid", "generic"}

// EffectiveOfflineDir resolves the client-owned offline downloads directory:
// the validated override when present, otherwise the platform default.
func (s Settings) EffectiveOfflineDir(defaultDir string) string {
	if override := strings.TrimSpace(s.Offline.Dir); override != "" {
		return filepath.Clean(override)
	}
	return filepath.Clean(strings.TrimSpace(defaultDir))
}

// EffectiveMirrorDir resolves the remote-daemon library mirror directory:
// the validated override when present, otherwise defaultDir.
func (s Settings) EffectiveMirrorDir(defaultDir string) string {
	if override := strings.TrimSpace(s.Mirror.Dir); override != "" {
		return filepath.Clean(override)
	}
	if trimmed := strings.TrimSpace(defaultDir); trimmed != "" {
		return filepath.Clean(trimmed)
	}
	return ""
}

// NormalizeProviderKind maps a user/provider string to a supported kind.
func NormalizeProviderKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "realdebrid", "real-debrid", "rd":
		return "realdebrid"
	case "torbox", "tor-box", "tb":
		return "torbox"
	case "alldebrid", "all-debrid", "ad":
		return "alldebrid"
	case "generic", "compatible":
		return "generic"
	default:
		return ""
	}
}

// DefaultSettings returns the out-of-the-box PeerPolis Music configuration.
func DefaultSettings() Settings {
	return Settings{
		Metadata: MetadataSettings{
			MusicBrainzEnabled:     true,
			CoverArtArchiveEnabled: true,
			ListenBrainzEnabled:    true,
			LRCLIBEnabled:          true,
			TheAudioDBEnabled:      false,
			FanartTVEnabled:        false,
			LastFMEnabled:          false,
			DeezerEnabled:          false,
		},
		Daemon: DaemonSettings{
			GRPCAddr:              "",
			StreamBaseURLOverride: "",
		},
		Playback: PlaybackSettings{
			QualityProfile:            "lossless",
			PreferPeerPolisGroups:     true,
			ExternalFallbackMode:      ExternalFallbackAuto,
			AudioOutputDeviceID:       "",
			Volume:                    0.8,
			PauseOnMute:               false,
			AudioBackend:              AudioBackendAuto,
			GaplessEnabled:            true,
			CrossfadeSec:              0.0,
			Speed:                     DefaultPlaybackSpeed,
			SilenceSkip:               false,
			SleepPresetMinutes:        append([]int(nil), DefaultSleepPresetMinutes...),
			SpeedPresetValues:         append([]float64(nil), DefaultSpeedPresetValues...),
			ReplayGainMode:            ReplayGainTrack,
			ReplayGainPreampDB:        0.0,
			ReplayGainPreventClipping: true,
			EQEnabled:                 false,
			EQActivePresetID:          "flat",
			PrefetchEnabled:           true,
			PrefetchTier4:             true,
			WarmOnAlbumView:           false,
			AlbumAutoCache:            false,
			PreferDebridOverSwarm:     true,
			SourceOrder:               DefaultSourceOrder(),
			WeakTorrentMinSeeders:     DefaultWeakTorrentMinSeeders,
			AlbumSourceBudgetSec:      DefaultAlbumSourceBudgetSec,
			TrackSourceBudgetSec:      DefaultTrackSourceBudgetSec,
		},
		Network: NetworkSettings{
			WiFiQualityProfile:       "lossless",
			MeteredQualityProfile:    "balanced",
			WiFiOnlyTier0Sync:        true,
			WiFiOnlyProactiveSeeding: true,
			ChargingOnlySync:         false,
			OfflineModeForced:        false,
			WiFiOnlyAlbumCache:       true,
			PrefetchOnMetered:        false,
		},
		Offline: OfflineSettings{
			Dir: "",
		},
		Mirror: MirrorSettings{
			Enabled:  true,
			Dir:      "",
			MaxBytes: DefaultMirrorMaxBytes,
		},
		AcoustID: AcoustIDSettings{
			APIKey:     "",
			FpcalcPath: "",
		},
		Scrobble: ScrobbleSettings{
			ListenBrainzEnabled: false,
			ListenBrainzToken:   "",
			LastFMEnabled:       false,
			LastFMAPIKey:        "",
			LastFMAPISecret:     "",
			LastFMSessionKey:    "",
		},
		Debug: DebugSettings{
			Enabled: false,
		},
		Debrid: DebridSettings{
			Enabled:   true,
			Providers: []DebridProviderSettings{},
			Cloud: DebridCloudSettings{
				Mode:                   DebridCloudModeManual,
				MaxConcurrentJobs:      2,
				PerProviderCap:         1,
				AutoDownloadAfterCache: false,
			},
		},
		DebridSource: DebridSourceSettings{
			OwnerClientEnabled:      false,
			OwnerMaxConcurrentFills: DefaultDebridSourceConcurrency,
			RequesterPeers:          []DebridSourcePeer{},
			RequestTimeoutMS:        0,
			IndexerMetainfoLookup:   true,
		},
		Trackers: TrackerSettings{
			UseManagedTrackers:   true,
			AutoEnableDiscovered: false,
		},
		Search: SearchSettings{
			RememberHistory: true,
		},
		PlaybackSession: PlaybackSessionSettings{
			RememberSession: true,
		},
		Continuity: ContinuitySettings{
			Enabled:           true,
			PromptOnLaunch:    true,
			NeverAskDeviceIDs: []string{},
		},
		RemoteControl: RemoteControlSettings{
			Enabled:           true,
			ShowCommandToasts: true,
			Consents:          []RemoteControlConsent{},
		},
		Desktop: DesktopSettings{
			TrayEnabled:                  true,
			CloseToTray:                  true,
			CloseToTrayHintShown:         false,
			NotificationsEnabled:         true,
			NotifyDownloads:              true,
			NotifyPlaybackErrors:         true,
			NotifyUpdateAvailable:        true,
			NotificationsIncludeTitles:   false,
			UpdateCheckEnabled:           false,
			UpdateChannel:                "stable",
			UpdateNoticeDismissedVersion: "",
			CrashReportsEnabled:          false,
		},
		HomeDiscover: HomeDiscoverSettings{
			FreshReleasesEnabled:   false,
			PopularAllTimeEnabled:  true,
			PopularMonthEnabled:    true,
			PopularByGenreEnabled:  true,
			SelectedGenre:          DefaultHomeGenre,
			PopularByDecadeEnabled: true,
			SelectedDecade:         DefaultHomeDecade,
		},
	}
}

func normalizeQualityProfile(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "lossless", "balanced", "fastest":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return fallback
	}
}

// clampIntSetting applies the user-facing fallback for zero/negative values and
// clamps an existing value into [min, max]. It is intentionally permissive: a
// typed but out-of-range settings payload is normalized, never rejected.
func clampIntSetting(value, fallback, min, max int) int {
	if value <= 0 {
		return fallback
	}
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func normalizeSettings(s Settings) Settings {
	s.Metadata.TheAudioDBAPIKey = strings.TrimSpace(s.Metadata.TheAudioDBAPIKey)
	s.Metadata.FanartTVAPIKey = strings.TrimSpace(s.Metadata.FanartTVAPIKey)
	s.Metadata.LastFMAPIKey = strings.TrimSpace(s.Metadata.LastFMAPIKey)

	s.Daemon.GRPCAddr = strings.TrimSpace(s.Daemon.GRPCAddr)
	s.Daemon.StreamBaseURLOverride = strings.TrimRight(strings.TrimSpace(s.Daemon.StreamBaseURLOverride), "/")

	s.Playback.QualityProfile = normalizeQualityProfile(s.Playback.QualityProfile, "lossless")
	switch strings.ToLower(strings.TrimSpace(s.Playback.ExternalFallbackMode)) {
	case ExternalFallbackAsk:
		s.Playback.ExternalFallbackMode = ExternalFallbackAsk
	default:
		s.Playback.ExternalFallbackMode = ExternalFallbackAuto
	}
	s.Playback.AudioOutputDeviceID = strings.TrimSpace(s.Playback.AudioOutputDeviceID)
	if math.IsNaN(s.Playback.Volume) || math.IsInf(s.Playback.Volume, 0) {
		s.Playback.Volume = 0.8
	} else if s.Playback.Volume < 0 {
		s.Playback.Volume = 0
	} else if s.Playback.Volume > 1 {
		s.Playback.Volume = 1
	}

	switch strings.ToLower(strings.TrimSpace(s.Playback.AudioBackend)) {
	case AudioBackendMPV, AudioBackendQt, AudioBackendAuto:
		s.Playback.AudioBackend = strings.ToLower(strings.TrimSpace(s.Playback.AudioBackend))
	default:
		s.Playback.AudioBackend = AudioBackendAuto
	}

	if math.IsNaN(s.Playback.CrossfadeSec) || math.IsInf(s.Playback.CrossfadeSec, 0) {
		s.Playback.CrossfadeSec = 0.0
	} else if s.Playback.CrossfadeSec < MinCrossfadeSec {
		s.Playback.CrossfadeSec = MinCrossfadeSec
	} else if s.Playback.CrossfadeSec > MaxCrossfadeSec {
		s.Playback.CrossfadeSec = MaxCrossfadeSec
	}
	if math.IsNaN(s.Playback.Speed) || math.IsInf(s.Playback.Speed, 0) {
		s.Playback.Speed = DefaultPlaybackSpeed
	} else if s.Playback.Speed < MinPlaybackSpeed {
		s.Playback.Speed = MinPlaybackSpeed
	} else if s.Playback.Speed > MaxPlaybackSpeed {
		s.Playback.Speed = MaxPlaybackSpeed
	}
	s.Playback.SleepPresetMinutes = normalizeSleepPresetMinutes(s.Playback.SleepPresetMinutes)
	s.Playback.SpeedPresetValues = normalizeSpeedPresetValues(s.Playback.SpeedPresetValues)

	switch strings.ToLower(strings.TrimSpace(s.Playback.ReplayGainMode)) {
	case ReplayGainOff, ReplayGainTrack, ReplayGainAlbum:
		s.Playback.ReplayGainMode = strings.ToLower(strings.TrimSpace(s.Playback.ReplayGainMode))
	default:
		s.Playback.ReplayGainMode = ReplayGainTrack
	}

	if math.IsNaN(s.Playback.ReplayGainPreampDB) || math.IsInf(s.Playback.ReplayGainPreampDB, 0) {
		s.Playback.ReplayGainPreampDB = 0.0
	} else if s.Playback.ReplayGainPreampDB < MinReplayGainPreampDB {
		s.Playback.ReplayGainPreampDB = MinReplayGainPreampDB
	} else if s.Playback.ReplayGainPreampDB > MaxReplayGainPreampDB {
		s.Playback.ReplayGainPreampDB = MaxReplayGainPreampDB
	}

	s.Playback.EQActivePresetID = strings.TrimSpace(s.Playback.EQActivePresetID)
	if s.Playback.EQActivePresetID == "" {
		s.Playback.EQActivePresetID = "flat"
	}
	s.Playback.SourceOrder = NormalizeSourceOrder(s.Playback.SourceOrder)
	if s.Playback.WeakTorrentMinSeeders <= 0 {
		s.Playback.WeakTorrentMinSeeders = DefaultWeakTorrentMinSeeders
	} else if s.Playback.WeakTorrentMinSeeders > MaxWeakTorrentMinSeeders {
		s.Playback.WeakTorrentMinSeeders = MaxWeakTorrentMinSeeders
	}
	s.Playback.AlbumSourceBudgetSec = clampIntSetting(s.Playback.AlbumSourceBudgetSec,
		DefaultAlbumSourceBudgetSec, MinAlbumSourceBudgetSec, MaxAlbumSourceBudgetSec)
	s.Playback.TrackSourceBudgetSec = clampIntSetting(s.Playback.TrackSourceBudgetSec,
		DefaultTrackSourceBudgetSec, MinTrackSourceBudgetSec, MaxTrackSourceBudgetSec)

	s.Network.WiFiQualityProfile = normalizeQualityProfile(s.Network.WiFiQualityProfile, "lossless")
	s.Network.MeteredQualityProfile = normalizeQualityProfile(s.Network.MeteredQualityProfile, "balanced")

	s.Offline.Dir = strings.TrimSpace(s.Offline.Dir)

	s.Mirror.Dir = strings.TrimSpace(s.Mirror.Dir)
	if s.Mirror.MaxBytes == 0 {
		s.Mirror.MaxBytes = DefaultMirrorMaxBytes
	} else if s.Mirror.MaxBytes < MinMirrorMaxBytes {
		s.Mirror.MaxBytes = MinMirrorMaxBytes
	}

	s.AcoustID.APIKey = strings.TrimSpace(s.AcoustID.APIKey)
	s.AcoustID.FpcalcPath = strings.TrimSpace(s.AcoustID.FpcalcPath)

	s.Scrobble.LastFMAccount = strings.TrimSpace(s.Scrobble.LastFMAccount)
	s.Scrobble.absorbLegacy()

	if s.Debrid.Providers == nil {
		s.Debrid.Providers = []DebridProviderSettings{}
	}
	seen := make(map[string]struct{}, len(s.Debrid.Providers))
	providers := make([]DebridProviderSettings, 0, len(s.Debrid.Providers))
	for i := range s.Debrid.Providers {
		p := s.Debrid.Providers[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
		p.Token = strings.TrimSpace(p.Token)
		p.AccountLabel = strings.TrimSpace(p.AccountLabel)
		p.LastError = strings.TrimSpace(p.LastError)
		p.Kind = NormalizeProviderKind(p.Kind)
		if p.ID == "" || p.Kind == "" {
			continue
		}
		if _, dup := seen[p.ID]; dup {
			continue
		}
		seen[p.ID] = struct{}{}
		if p.PriorityOrder <= 0 {
			p.PriorityOrder = 100 + i*10
		}
		if p.Name == "" {
			p.Name = p.Kind
		}
		providers = append(providers, p)
	}
	s.Debrid.Providers = providers
	s.Debrid.Cloud = NormalizeCloud(s.Debrid.Cloud)
	for i := range s.Debrid.Providers {
		s.Debrid.Providers[i].Plan = strings.TrimSpace(s.Debrid.Providers[i].Plan)
		if s.Debrid.Providers[i].PlanExpiresAt < 0 {
			s.Debrid.Providers[i].PlanExpiresAt = 0
		}
	}

	// UI M26: Debrid source-peer consent and manual peer list. Invalid peer IDs are
	// dropped here rather than failing startup; the app layer performs strict
	// libp2p/multiaddr validation when the user adds a peer.
	if s.DebridSource.OwnerMaxConcurrentFills <= 0 {
		s.DebridSource.OwnerMaxConcurrentFills = DefaultDebridSourceConcurrency
	}
	if s.DebridSource.OwnerMaxConcurrentFills < DebridSourceConcurrencyMin {
		s.DebridSource.OwnerMaxConcurrentFills = DebridSourceConcurrencyMin
	} else if s.DebridSource.OwnerMaxConcurrentFills > DebridSourceConcurrencyMax {
		s.DebridSource.OwnerMaxConcurrentFills = DebridSourceConcurrencyMax
	}
	if s.DebridSource.RequestTimeoutMS > DebridSourceRequestTimeoutMax {
		s.DebridSource.RequestTimeoutMS = DebridSourceRequestTimeoutMax
	}
	s.DebridSource.MetainfoDir = strings.TrimSpace(s.DebridSource.MetainfoDir)
	if len(s.DebridSource.MetainfoDir) > 4096 {
		s.DebridSource.MetainfoDir = ""
	}
	peers := make([]DebridSourcePeer, 0, len(s.DebridSource.RequesterPeers))
	seenPeers := make(map[string]struct{}, len(s.DebridSource.RequesterPeers))
	for i := range s.DebridSource.RequesterPeers {
		p := s.DebridSource.RequesterPeers[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Label = truncateRunes(strings.TrimSpace(p.Label), DebridSourcePeerLabelMax)
		p.PeerID = strings.TrimSpace(p.PeerID)
		p.Multiaddr = strings.TrimSpace(p.Multiaddr)
		if p.CreatedAtUnix < 0 {
			p.CreatedAtUnix = 0
		}
		// A peer is only useful with a plausible base58btc peer ID; strict
		// decoding happens in the app layer.
		if p.PeerID == "" || len(p.PeerID) > 128 || len(p.Multiaddr) > 512 {
			continue
		}
		if _, dup := seenPeers[p.PeerID]; dup {
			continue
		}
		seenPeers[p.PeerID] = struct{}{}
		peers = append(peers, p)
		if len(peers) >= DebridSourceMaxPeers {
			break
		}
	}
	s.DebridSource.RequesterPeers = peers
	s.HomeDiscover.SelectedGenre = NormalizeHomeGenre(s.HomeDiscover.SelectedGenre)
	s.HomeDiscover.SelectedDecade = NormalizeHomeDecade(s.HomeDiscover.SelectedDecade)
	s.Continuity.NeverAskDeviceIDs = NormalizeContinuityNeverAsk(s.Continuity.NeverAskDeviceIDs)
	s.RemoteControl.Consents = NormalizeRemoteControlConsents(s.RemoteControl.Consents, time.Now().UnixMilli())
	s.Cast = normalizeCastSettings(s.Cast)
	s.Desktop.UpdateChannel = normalizeUpdateChannel(s.Desktop.UpdateChannel)
	s.Desktop.UpdateNoticeDismissedVersion = normalizeDismissedVersion(s.Desktop.UpdateNoticeDismissedVersion)
	return s
}

var semverDismissedRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)

// normalizeUpdateChannel maps an unknown channel to the stable default.
func normalizeUpdateChannel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "beta":
		return "beta"
	default:
		return "stable"
	}
}

// normalizeDismissedVersion keeps only a plausible SemVer value; a malformed
// value is forgotten rather than persisted forever.
func normalizeDismissedVersion(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || !semverDismissedRE.MatchString(v) {
		return ""
	}
	return v
}

// ChromecastCastingEnabled reports whether Chromecast casting is on (default).
func (c CastSettings) ChromecastCastingEnabled() bool {
	return c.ChromecastEnabled == nil || *c.ChromecastEnabled
}

// normalizeCastSettings trims and bounds the persisted last renderer and
// defaults the Chromecast switch to on.
func normalizeCastSettings(c CastSettings) CastSettings {
	if c.ChromecastEnabled == nil {
		enabled := true
		c.ChromecastEnabled = &enabled
	}
	switch c.LastDeviceKind {
	case "dlna", "chromecast":
		// keep
	default:
		c.LastDeviceKind = ""
	}
	c.LastDeviceUDN = boundString(c.LastDeviceUDN, castMaxUDNLen)
	c.LastDeviceName = boundString(c.LastDeviceName, castMaxNameLen)
	c.LastDeviceAddr = boundString(c.LastDeviceAddr, castMaxURLLen)
	c.LastDescriptionURL = boundCastURL(c.LastDescriptionURL)
	c.LastControlURL = boundCastURL(c.LastControlURL)
	return c
}

// boundString trims and truncates to max bytes without splitting a rune.
func boundString(raw string, max int) string {
	raw = strings.TrimSpace(raw)
	if max <= 0 || len(raw) <= max {
		return raw
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(raw[cut]) {
		cut--
	}
	return raw[:cut]
}

// boundCastURL keeps only plain http URLs of bounded length.
func boundCastURL(raw string) string {
	raw = boundString(raw, castMaxURLLen)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return ""
	}
	return raw
}

// truncateRunes bounds a user-provided label without splitting a UTF-8 rune.
func truncateRunes(raw string, max int) string {
	if max <= 0 || raw == "" {
		return raw
	}
	runes := []rune(raw)
	if len(runes) <= max {
		return raw
	}
	return string(runes[:max])
}

// SettingsStore manages thread-safe JSON persistence for application settings.
type SettingsStore struct {
	path    string
	mu      sync.RWMutex
	current Settings
}

// NewSettingsStore loads settings from disk if present, otherwise initializes defaults.
func NewSettingsStore(path string) (*SettingsStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("settings file path must not be empty")
	}

	s := DefaultSettings()
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read settings %q: %w", path, err)
		}
	} else if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, fmt.Errorf("parse settings %q: %w", path, err)
		}
		// Harden a legacy world-readable settings file; Update only chmods the new temp file.
		_ = os.Chmod(path, 0o600)
	}

	return &SettingsStore{
		path:    path,
		current: normalizeSettings(s),
	}, nil
}

// Get returns a snapshot of the current settings.
func (st *SettingsStore) Get() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return cloneSettings(st.current)
}

// cloneSettings isolates pointer-valued fields so a caller can never mutate the
// live store through a snapshot (settings.update overlays decode into a copy).
func cloneSettings(s Settings) Settings {
	if s.Cast.ChromecastEnabled != nil {
		enabled := *s.Cast.ChromecastEnabled
		s.Cast.ChromecastEnabled = &enabled
	}
	if s.Playback.SleepPresetMinutes != nil {
		s.Playback.SleepPresetMinutes = append([]int(nil), s.Playback.SleepPresetMinutes...)
	}
	if s.Playback.SpeedPresetValues != nil {
		s.Playback.SpeedPresetValues = append([]float64(nil), s.Playback.SpeedPresetValues...)
	}
	return s
}

func normalizeSleepPresetMinutes(values []int) []int {
	if len(values) != SleepPresetSlotCount {
		return append([]int(nil), DefaultSleepPresetMinutes...)
	}
	out := make([]int, SleepPresetSlotCount)
	for i, v := range values {
		clamped := v
		if clamped < SleepPresetMinMinutes {
			clamped = SleepPresetMinMinutes
		} else if clamped > SleepPresetMaxMinutes {
			clamped = SleepPresetMaxMinutes
		}
		rounded := int(math.Round(float64(clamped)/float64(SleepPresetStepMinutes))) * SleepPresetStepMinutes
		if rounded < SleepPresetMinMinutes {
			rounded = SleepPresetMinMinutes
		} else if rounded > SleepPresetMaxMinutes {
			rounded = SleepPresetMaxMinutes
		}
		out[i] = rounded
	}
	return out
}

func normalizeSpeedPresetValues(values []float64) []float64 {
	if len(values) != SpeedPresetSlotCount {
		return append([]float64(nil), DefaultSpeedPresetValues...)
	}
	out := make([]float64, SpeedPresetSlotCount)
	for i, v := range values {
		if i == SpeedPresetFixedSlot {
			out[i] = SpeedPresetFixedValue
			continue
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			out[i] = DefaultSpeedPresetValues[i]
			continue
		}
		if v < SpeedPresetMin {
			v = SpeedPresetMin
		} else if v > SpeedPresetMax {
			v = SpeedPresetMax
		}
		out[i] = math.Round(v*100) / 100
	}
	return out
}

// Update validates, persists atomically to disk, and updates in-memory settings.
func (st *SettingsStore) Update(next Settings) (Settings, error) {
	normalized := normalizeSettings(cloneSettings(next))

	st.mu.Lock()
	defer st.mu.Unlock()

	if err := st.writeLocked(normalized); err != nil {
		return Settings{}, err
	}
	st.current = normalized
	return cloneSettings(normalized), nil
}

// Mutate applies fn to a copy of the current settings and persists it under the store lock.
// This is the only safe read-modify-write path when several features edit settings concurrently.
func (st *SettingsStore) Mutate(fn func(*Settings) error) (Settings, error) {
	if fn == nil {
		return Settings{}, errors.New("settings mutation must not be nil")
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	next := cloneSettings(st.current)
	if err := fn(&next); err != nil {
		return Settings{}, err
	}
	normalized := normalizeSettings(next)
	if err := st.writeLocked(normalized); err != nil {
		return Settings{}, err
	}
	st.current = normalized
	return normalized, nil
}

// writeLocked persists normalized settings atomically. Caller must hold st.mu.
func (st *SettingsStore) writeLocked(normalized Settings) error {

	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}

	encoded, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	encoded = append(encoded, '\n')

	tmpFile, err := os.CreateTemp(filepath.Dir(st.path), "settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings file: %w", err)
	}
	tmpPath := tmpFile.Name()

	if _, err := tmpFile.Write(encoded); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp settings file: %w", err)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp settings file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp settings file: %w", err)
	}
	if err := os.Rename(tmpPath, st.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename settings file: %w", err)
	}
	return nil
}

// ScrobblePresence reports which scrobbling credentials are stored, without
// revealing any value. It is derived from the secret store, never persisted.
type ScrobblePresence struct {
	ListenBrainzConfigured bool `json:"listenbrainz_configured"`
	LastFMConfigured       bool `json:"lastfm_configured"`
	LastFMSessionStored    bool `json:"lastfm_session_stored"`
}

// SettingsBridgePayload projects Settings into the JSON shape delivered to QML/Debug Mode.
// Debrid tokens are replaced with token_set/token_hint; the raw token never crosses the ABI.
func SettingsBridgePayload(s Settings) map[string]any {
	return SettingsBridgePayloadWithPresence(s, ScrobblePresence{})
}

// SettingsBridgePayloadWithPresence additionally projects scrobbling credential
// presence. No scrobbling secret is ever included: the four credential fields are
// deleted and replaced with booleans.
func SettingsBridgePayloadWithPresence(s Settings, presence ScrobblePresence) map[string]any {
	raw, err := json.Marshal(s)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	if scrobble, ok := out["scrobble"].(map[string]any); ok {
		delete(scrobble, "listenbrainz_token")
		delete(scrobble, "lastfm_api_key")
		delete(scrobble, "lastfm_api_secret")
		delete(scrobble, "lastfm_session_key")
		scrobble["listenbrainz_configured"] = presence.ListenBrainzConfigured
		scrobble["lastfm_configured"] = presence.LastFMConfigured
		scrobble["lastfm_session_stored"] = presence.LastFMSessionStored
		out["scrobble"] = scrobble
	}
	debrid, _ := out["debrid"].(map[string]any)
	if debrid == nil {
		return out
	}
	providers, _ := debrid["providers"].([]any)
	projected := make([]any, 0, len(providers))
	for _, item := range providers {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		token, _ := p["token"].(string)
		delete(p, "token")
		p["token_set"] = strings.TrimSpace(token) != ""
		if len(token) >= 8 {
			p["token_hint"] = token[len(token)-4:]
		} else {
			p["token_hint"] = ""
		}
		projected = append(projected, p)
	}
	debrid["providers"] = projected
	out["debrid"] = debrid
	return out
}

// TokenHint returns the display hint for a stored token (” when too short).
func TokenHint(token string) string {
	token = strings.TrimSpace(token)
	if len(token) < 8 {
		return ""
	}
	return token[len(token)-4:]
}
