package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/debuglog"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

// UI Milestone 68: user-triggered, redacted diagnostics bundle.
//
// The bundle is composed in Go from data the client already has (daemon
// diagnostics, the debug log ring buffer and an allowlisted settings summary).
// It is previewed before saving; save writes exactly the previewed text,
// bound to its SHA-256 so the file cannot drift from what the user reviewed.
// Nothing is uploaded.

const (
	bundleVersion         = 1
	bundleMaxBytes        = 256 << 10
	bundleMaxLogEntries   = 200
	bundleMaxLogBytes     = 48 << 10
	bundleMaxLogLineRunes = 512
	bundleMaxTextRunes    = 128
	bundlePreviewTTL      = 5 * time.Minute
)

var (
	errBundlePreviewExpired = errors.New("the diagnostics preview expired")
	errBundleUnsafePath     = errors.New("unsafe diagnostics export path")
	bundlePathRE            = regexp.MustCompile(`(?:[A-Za-z]:\\[^\s"'<>]+|/(?:[^\s"'<>/]+/)+[^\s"'<>]*)`)
)

type bundleApplication struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Build     string `json:"build"`
	QtVersion string `json:"qt_version"`
	OS        string `json:"os"`
	Session   string `json:"session"`
	Desktop   string `json:"desktop"`
	Package   string `json:"package"`
}

type bundleDesktop struct {
	TrayAvailable        bool   `json:"tray_available"`
	TrayEnabled          bool   `json:"tray_enabled"`
	CloseToTray          bool   `json:"close_to_tray"`
	NotificationsEnabled bool   `json:"notifications_enabled"`
	NotificationBackend  string `json:"notification_backend"`
	UpdateCheckEnabled   bool   `json:"update_check_enabled"`
	UpdateChannel        string `json:"update_channel"`
	CrashReportsEnabled  bool   `json:"crash_reports_enabled"`
}

type bundlePortMapping struct {
	Enabled      bool   `json:"enabled"`
	Mode         string `json:"mode"`
	Protocol     string `json:"protocol"`
	State        string `json:"state"`
	ExternalIP   string `json:"external_ip"`
	MappingCount int    `json:"mapping_count"`
}

type bundleConnectionSummary struct {
	Total    uint32 `json:"total"`
	Inbound  uint32 `json:"inbound"`
	Outbound uint32 `json:"outbound"`
	Relayed  uint32 `json:"relayed"`
}

type bundleProtocolCount struct {
	Protocol    string `json:"protocol"`
	Connections uint32 `json:"connections"`
}

type bundleConnections struct {
	Total      uint32                  `json:"total"`
	Limit      uint32                  `json:"limit"`
	Summary    bundleConnectionSummary `json:"summary"`
	ByProtocol []bundleProtocolCount   `json:"by_protocol,omitempty"`
}

type bundleTrackerState struct {
	State string `json:"state"`
	Count uint32 `json:"count"`
}

type bundleTrackers struct {
	Total  uint32               `json:"total"`
	States []bundleTrackerState `json:"states"`
	Hosts  []string             `json:"hosts,omitempty"`
}

type bundleDHT struct {
	RoutingTableSize uint32  `json:"routing_table_size"`
	AvgLookupMS      float64 `json:"avg_lookup_ms"`
}

type bundleStorage struct {
	StreamCacheBytes   uint64 `json:"stream_cache_bytes"`
	GroupPoolBytes     uint64 `json:"group_pool_bytes"`
	LastGCAt           int64  `json:"last_gc_at"`
	LastReclaimedBytes uint64 `json:"last_reclaimed_bytes"`
}

type bundleSwarms struct {
	Count            int    `json:"count"`
	ActivePeers      uint32 `json:"active_peers"`
	ConnectedSeeders uint32 `json:"connected_seeders"`
	UploadRateBps    uint64 `json:"upload_rate_bps"`
	DownloadRateBps  uint64 `json:"download_rate_bps"`
}

type bundleDebridProvider struct {
	Kind      string `json:"kind"`
	Enabled   bool   `json:"enabled"`
	Reachable bool   `json:"reachable"`
}

type bundleDebrid struct {
	Enabled    bool                   `json:"enabled"`
	Configured bool                   `json:"configured"`
	Degraded   bool                   `json:"degraded"`
	Providers  []bundleDebridProvider `json:"providers,omitempty"`
}

type bundleYouTube struct {
	Enabled             bool   `json:"enabled"`
	CapabilityState     string `json:"capability_state"`
	ActiveJobs          uint64 `json:"active_jobs"`
	SearchFailuresTotal uint64 `json:"search_failures_total"`
}

type bundleDaemon struct {
	Connected            bool              `json:"connected"`
	NATReachability      string            `json:"nat_reachability"`
	InternetReachability string            `json:"internet_reachability"`
	PortMapping          bundlePortMapping `json:"port_mapping"`
	Connections          bundleConnections `json:"connections"`
	Trackers             bundleTrackers    `json:"trackers"`
	DHT                  bundleDHT         `json:"dht"`
	Storage              bundleStorage     `json:"storage"`
	Swarms               bundleSwarms      `json:"swarms"`
	Debrid               *bundleDebrid     `json:"debrid,omitempty"`
	YouTube              *bundleYouTube    `json:"youtube,omitempty"`
}

type bundlePlaybackSettings struct {
	QualityProfile       string  `json:"quality_profile"`
	AudioBackend         string  `json:"audio_backend"`
	GaplessEnabled       bool    `json:"gapless_enabled"`
	Speed                float64 `json:"speed"`
	SilenceSkip          bool    `json:"silence_skip"`
	AlbumSourceBudgetSec int     `json:"album_source_budget_sec"`
	TrackSourceBudgetSec int     `json:"track_source_budget_sec"`
}

type bundleNetworkSettings struct {
	OfflineModeForced bool `json:"offline_mode_forced"`
	WiFiOnlyTier0Sync bool `json:"wifi_only_tier0_sync"`
}

type bundleMirrorSettings struct {
	Enabled  bool   `json:"enabled"`
	MaxBytes uint64 `json:"max_bytes"`
}

type bundleContinuitySettings struct {
	Enabled        bool `json:"enabled"`
	PromptOnLaunch bool `json:"prompt_on_launch"`
}

type bundleMetadataEnabled struct {
	MusicBrainz     bool `json:"musicbrainz"`
	CoverArtArchive bool `json:"coverartarchive"`
	LRCLIB          bool `json:"lrclib"`
	TheAudioDB      bool `json:"theaudiodb"`
	FanartTV        bool `json:"fanarttv"`
	LastFM          bool `json:"lastfm"`
	Deezer          bool `json:"deezer"`
}

type bundleScrobbleEnabled struct {
	ListenBrainz bool `json:"listenbrainz"`
	LastFM       bool `json:"lastfm"`
}

// bundleScrobbleAuth reports scrobbling authorization state without any credential
// value and without the Connected account identifier (which is user PII).
type bundleScrobbleAuth struct {
	LastFMState         string `json:"lastfm_state"`
	CredentialSource    string `json:"credential_source"`
	CredentialState     string `json:"credential_state"`
	SecretBackend       string `json:"secret_backend"`
	SecretAvailable     bool   `json:"secret_available"`
	FileFallbackConsent bool   `json:"file_fallback_consent"`
}

type bundleDebridSettings struct {
	Enabled       bool `json:"enabled"`
	ProviderCount int  `json:"provider_count"`
}

type bundleSettings struct {
	Playback        bundlePlaybackSettings   `json:"playback"`
	Network         bundleNetworkSettings    `json:"network"`
	Mirror          bundleMirrorSettings     `json:"mirror"`
	Continuity      bundleContinuitySettings `json:"continuity"`
	MetadataEnabled bundleMetadataEnabled    `json:"metadata_enabled"`
	ScrobbleEnabled bundleScrobbleEnabled    `json:"scrobble_enabled"`
	ScrobbleAuth    bundleScrobbleAuth       `json:"scrobble_auth"`
	Debrid          bundleDebridSettings     `json:"debrid"`
}

type bundleLogEntry struct {
	Seq       int64  `json:"seq"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Component string `json:"component"`
	Message   string `json:"message"`
}

type bundleLogs struct {
	Included  int              `json:"included"`
	Dropped   int              `json:"dropped"`
	Truncated bool             `json:"truncated"`
	Entries   []bundleLogEntry `json:"entries"`
}

type bundleIntegrity struct {
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
}

type bundleCastDiscovery struct {
	AvahiActive       bool     `json:"avahi_active"`
	MDNSActive        bool     `json:"mdns_active"`
	ContinuousRunning bool     `json:"continuous_running"`
	Interfaces        []string `json:"interfaces,omitempty"`
	DevicesCount      int      `json:"devices_count"`
	ChromecastCount   int      `json:"chromecast_count"`
	DLNACount         int      `json:"dlna_count"`
	LastErrorCode     string   `json:"last_error_code,omitempty"`
}

type bundleCastMediaServer struct {
	DaemonLANAvailable  bool `json:"daemon_lan_available"`
	DaemonPort          int  `json:"daemon_port,omitempty"`
	ClientFeederRunning bool `json:"client_feeder_running"`
	ClientFeederPort    int  `json:"client_feeder_port,omitempty"`
}

type bundleCastSession struct {
	ActiveKind            string `json:"active_kind,omitempty"`
	State                 string `json:"state"`
	Connected             bool   `json:"connected"`
	Transport             string `json:"transport,omitempty"`
	LastErrorCode         string `json:"last_error_code,omitempty"`
	LastDetailedErrorCode int    `json:"last_detailed_error_code,omitempty"`
}

type bundleCast struct {
	ChromecastEnabled bool                  `json:"chromecast_enabled"`
	Supported         bool                  `json:"supported"`
	GateReason        string                `json:"gate_reason,omitempty"`
	Discovery         bundleCastDiscovery   `json:"discovery"`
	MediaServer       bundleCastMediaServer `json:"media_server"`
	Session           bundleCastSession     `json:"session"`
}

type diagnosticsBundle struct {
	BundleVersion int               `json:"bundle_version"`
	GeneratedAt   string            `json:"generated_at"`
	Application   bundleApplication `json:"application"`
	Desktop       bundleDesktop     `json:"desktop"`
	Daemon        bundleDaemon      `json:"daemon"`
	Cast          *bundleCast       `json:"cast,omitempty"`
	Settings      bundleSettings    `json:"settings"`
	Logs          bundleLogs        `json:"logs"`
	Integrity     bundleIntegrity   `json:"integrity"`
}

type bundlePreviewCache struct {
	text    string
	digest  string
	expires time.Time
}

type bundleClientRequest struct {
	QtVersion string `json:"qt_version,omitempty"`
	OS        string `json:"os,omitempty"`
	Session   string `json:"session,omitempty"`
	Desktop   string `json:"desktop,omitempty"`
	Package   string `json:"package,omitempty"`
}

type bundlePreviewResponse struct {
	Text        string `json:"text"`
	SHA256      string `json:"sha256"`
	Bytes       int    `json:"bytes"`
	DefaultPath string `json:"default_path"`
	Truncated   bool   `json:"truncated"`
}

func (r *Router) handleDiagnosticsBundlePreview(store *config.SettingsStore, reqJSON []byte) []byte {
	var req struct {
		Client bundleClientRequest `json:"client,omitempty"`
	}
	if err := decodeOptionalObject(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	now := time.Now
	if r.desktopNow != nil {
		now = r.desktopNow
	}
	nowTime := now().UTC()

	bundle := r.buildDiagnosticsBundle(store, req.Client, nowTime)
	body := bundle
	body.Integrity = bundleIntegrity{}
	canonical, err := json.Marshal(body)
	if err != nil {
		return EncodeError(fmt.Errorf("diagnostics.bundle.preview: %w", err))
	}
	sum := sha256.Sum256(canonical)
	bundle.Integrity = bundleIntegrity{Algorithm: "sha256", Digest: hex.EncodeToString(sum[:])}
	pretty, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return EncodeError(fmt.Errorf("diagnostics.bundle.preview: %w", err))
	}
	text := string(pretty) + "\n"

	r.bundleMu.Lock()
	r.bundlePreview = &bundlePreviewCache{
		text:    text,
		digest:  bundle.Integrity.Digest,
		expires: nowTime.Add(bundlePreviewTTL),
	}
	r.bundleMu.Unlock()

	dir := filepath.Join(r.paths.DataDir, "diagnostics")
	defaultPath := filepath.Join(dir, fmt.Sprintf("peerpolis-music-diagnostics-%s.json", nowTime.Format("20060102-150405")))
	return EncodeOK(bundlePreviewResponse{
		Text:        text,
		SHA256:      bundle.Integrity.Digest,
		Bytes:       len(text),
		DefaultPath: defaultPath,
		Truncated:   bundle.Logs.Truncated,
	})
}

func (r *Router) handleDiagnosticsBundleSave(reqJSON []byte) []byte {
	var req struct {
		SHA256 string `json:"sha256"`
		Path   string `json:"path"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(reqJSON))), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid diagnostics.bundle.save request: %w", err))
	}
	digest := strings.ToLower(strings.TrimSpace(req.SHA256))
	if len(digest) != 64 || !isLowerHex(digest) {
		return EncodeErrorCode("invalid_argument", errors.New("sha256 must be 64 lowercase hex characters"))
	}
	now := time.Now
	if r.desktopNow != nil {
		now = r.desktopNow
	}
	r.bundleMu.Lock()
	preview := r.bundlePreview
	if preview == nil || preview.digest != digest || now().After(preview.expires) {
		r.bundleMu.Unlock()
		return EncodeErrorCode("preview_expired", errBundlePreviewExpired)
	}
	text := preview.text
	r.bundleMu.Unlock()

	clean, err := validateBundleSavePath(strings.TrimSpace(req.Path))
	if err != nil {
		return EncodeErrorCode("unsafe_path", err)
	}
	if err := writeBundleFile(clean, []byte(text)); err != nil {
		return EncodeError(fmt.Errorf("diagnostics.bundle.save: %w", err))
	}
	return EncodeOK(map[string]any{
		"path":   clean,
		"bytes":  len(text),
		"sha256": digest,
	})
}

func validateBundleSavePath(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", fmt.Errorf("%w: path must be absolute", errBundleUnsafePath)
	}
	clean := filepath.Clean(raw)
	if clean == string(filepath.Separator) || clean == "." {
		return "", fmt.Errorf("%w: invalid target", errBundleUnsafePath)
	}
	if _, err := os.Lstat(clean); err == nil {
		if info, serr := os.Lstat(clean); serr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: target is a symlink", errBundleUnsafePath)
		}
	}
	dir := filepath.Dir(clean)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: parent directory does not exist", errBundleUnsafePath)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("%w: cannot resolve parent directory", errBundleUnsafePath)
	}
	if resolved != dir {
		return "", fmt.Errorf("%w: parent directory is a symlink", errBundleUnsafePath)
	}
	return clean, nil
}

func writeBundleFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".peerpolis-bundle-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func (r *Router) buildDiagnosticsBundle(store *config.SettingsStore, client bundleClientRequest, now time.Time) diagnosticsBundle {
	appVersion := version.Version
	build := "release"
	if strings.Contains(appVersion, "+dev") {
		build = "dev"
	}
	b := diagnosticsBundle{
		BundleVersion: bundleVersion,
		GeneratedAt:   now.Format(time.RFC3339),
		Application: bundleApplication{
			Name:      AppName,
			Version:   appVersion,
			Build:     build,
			QtVersion: boundBundleText(client.QtVersion),
			OS:        boundBundleText(client.OS),
			Session:   boundBundleText(client.Session),
			Desktop:   boundBundleText(client.Desktop),
			Package:   boundBundleText(client.Package),
		},
	}
	for _, field := range []*string{&b.Application.QtVersion, &b.Application.OS, &b.Application.Session, &b.Application.Desktop, &b.Application.Package} {
		if *field == "" {
			*field = "unknown"
		}
	}

	if store != nil {
		s := store.Get()
		b.Desktop = bundleDesktop{
			TrayEnabled:          s.Desktop.TrayEnabled,
			CloseToTray:          s.Desktop.CloseToTray,
			NotificationsEnabled: s.Desktop.NotificationsEnabled,
			UpdateCheckEnabled:   s.Desktop.UpdateCheckEnabled,
			UpdateChannel:        s.Desktop.UpdateChannel,
			CrashReportsEnabled:  s.Desktop.CrashReportsEnabled,
		}
		b.Settings = bundleSettings{
			Playback: bundlePlaybackSettings{
				QualityProfile:       s.Playback.QualityProfile,
				AudioBackend:         s.Playback.AudioBackend,
				GaplessEnabled:       s.Playback.GaplessEnabled,
				Speed:                s.Playback.Speed,
				SilenceSkip:          s.Playback.SilenceSkip,
				AlbumSourceBudgetSec: s.Playback.AlbumSourceBudgetSec,
				TrackSourceBudgetSec: s.Playback.TrackSourceBudgetSec,
			},
			Network: bundleNetworkSettings{
				OfflineModeForced: s.Network.OfflineModeForced,
				WiFiOnlyTier0Sync: s.Network.WiFiOnlyTier0Sync,
			},
			Mirror: bundleMirrorSettings{
				Enabled:  s.Mirror.Enabled,
				MaxBytes: s.Mirror.MaxBytes,
			},
			Continuity: bundleContinuitySettings{
				Enabled:        s.Continuity.Enabled,
				PromptOnLaunch: s.Continuity.PromptOnLaunch,
			},
			MetadataEnabled: bundleMetadataEnabled{
				MusicBrainz:     s.Metadata.MusicBrainzEnabled,
				CoverArtArchive: s.Metadata.CoverArtArchiveEnabled,
				LRCLIB:          s.Metadata.LRCLIBEnabled,
				TheAudioDB:      s.Metadata.TheAudioDBEnabled,
				FanartTV:        s.Metadata.FanartTVEnabled,
				LastFM:          s.Metadata.LastFMEnabled,
				Deezer:          s.Metadata.DeezerEnabled,
			},
			ScrobbleEnabled: bundleScrobbleEnabled{
				ListenBrainz: s.Scrobble.ListenBrainzEnabled,
				LastFM:       s.Scrobble.LastFMEnabled,
			},
			ScrobbleAuth: r.scrobbleAuthBundle(),
			Debrid: bundleDebridSettings{
				Enabled:       s.Debrid.Enabled,
				ProviderCount: len(s.Debrid.Providers),
			},
		}
	}

	var dto *DiagnosticsDTO
	if r.bundleDiagnosticsOverride != nil {
		dto = r.bundleDiagnosticsOverride
	} else {
		dto = r.collectBundleDiagnostics()
	}
	if dto != nil {
		b.Daemon = bundleDaemon{
			Connected:            dto.DaemonConnected,
			NATReachability:      dto.NATReachability,
			InternetReachability: dto.InternetReachability,
			PortMapping: bundlePortMapping{
				Enabled:      dto.PortMapping.Enabled,
				Mode:         dto.PortMapping.Mode,
				Protocol:     dto.PortMapping.Protocol,
				State:        dto.PortMapping.State,
				ExternalIP:   redactBundleIP(dto.PortMapping.ExternalIP),
				MappingCount: len(dto.PortMapping.Mappings),
			},
			Connections: bundleConnections{
				Total: dto.ConnectionsTotal,
				Limit: dto.ConnectionsLimit,
				Summary: bundleConnectionSummary{
					Total:    dto.ConnectionSummary.Total,
					Inbound:  dto.ConnectionSummary.Inbound,
					Outbound: dto.ConnectionSummary.Outbound,
					Relayed:  dto.ConnectionSummary.Relayed,
				},
			},
			DHT: bundleDHT{
				RoutingTableSize: dto.DHTRoutingTableSize,
				AvgLookupMS:      dto.DHTAvgLookupMS,
			},
			Storage: bundleStorage{
				StreamCacheBytes:   dto.StreamCacheBytes,
				GroupPoolBytes:     dto.GroupPoolBytes,
				LastGCAt:           dto.LastGCAt,
				LastReclaimedBytes: dto.LastGCReclaimedBytes,
			},
			Swarms: bundleSwarms{Count: len(dto.ActiveSwarms)},
		}
		for _, proto := range dto.ConnectionSummary.ByProtocol {
			b.Daemon.Connections.ByProtocol = append(b.Daemon.Connections.ByProtocol, bundleProtocolCount{
				Protocol:    boundBundleText(proto.Protocol),
				Connections: proto.Connections,
			})
		}
		for _, state := range dto.TrackerStates {
			b.Daemon.Trackers.States = append(b.Daemon.Trackers.States, bundleTrackerState{
				State: boundBundleText(state.State),
				Count: state.Count,
			})
		}
		seenTracker := make(map[string]bool, len(dto.Trackers))
		for _, tracker := range dto.Trackers {
			hashed := hashBundleTrackerHost(tracker.TrackerHost)
			if hashed == "" || seenTracker[hashed] || len(b.Daemon.Trackers.Hosts) >= 32 {
				continue
			}
			seenTracker[hashed] = true
			b.Daemon.Trackers.Hosts = append(b.Daemon.Trackers.Hosts, hashed)
		}
		b.Daemon.Trackers.Total = dto.TrackersTotal
		for _, swarm := range dto.ActiveSwarms {
			b.Daemon.Swarms.ActivePeers += swarm.ActivePeers
			b.Daemon.Swarms.ConnectedSeeders += swarm.ConnectedSeeders
			b.Daemon.Swarms.UploadRateBps += swarm.UploadRateBps
			b.Daemon.Swarms.DownloadRateBps += swarm.DownloadRateBps
		}
		if dto.Debrid != nil {
			deb := &bundleDebrid{
				Enabled:    dto.Debrid.Enabled,
				Configured: dto.Debrid.Configured,
				Degraded:   dto.Debrid.Degraded,
			}
			for _, provider := range dto.Debrid.Providers {
				deb.Providers = append(deb.Providers, bundleDebridProvider{
					Kind:      boundBundleText(provider.Kind),
					Enabled:   provider.Enabled,
					Reachable: provider.Reachable,
				})
			}
			b.Daemon.Debrid = deb
		}
		if dto.YouTube != nil {
			b.Daemon.YouTube = &bundleYouTube{
				Enabled:             dto.YouTube.Enabled,
				CapabilityState:     boundBundleText(dto.YouTube.CapabilityState),
				ActiveJobs:          dto.YouTube.ActiveJobs,
				SearchFailuresTotal: dto.YouTube.SearchFailuresTotal,
			}
		}
		if dto.Cast != nil {
			ifaces := make([]string, 0, len(dto.Cast.Discovery.Interfaces))
			for _, name := range dto.Cast.Discovery.Interfaces {
				clean := sanitizeCastDiagCode(name)
				if clean != "" {
					ifaces = append(ifaces, clean)
				}
			}
			b.Cast = &bundleCast{
				ChromecastEnabled: dto.Cast.ChromecastEnabled,
				Supported:         dto.Cast.Supported,
				GateReason:        sanitizeCastDiagCode(dto.Cast.GateReason),
				Discovery: bundleCastDiscovery{
					AvahiActive:       dto.Cast.Discovery.AvahiActive,
					MDNSActive:        dto.Cast.Discovery.MDNSActive,
					ContinuousRunning: dto.Cast.Discovery.ContinuousRunning,
					Interfaces:        ifaces,
					DevicesCount:      dto.Cast.Discovery.DevicesCount,
					ChromecastCount:   dto.Cast.Discovery.ChromecastCount,
					DLNACount:         dto.Cast.Discovery.DLNACount,
					LastErrorCode:     sanitizeCastDiagCode(dto.Cast.Discovery.LastErrorCode),
				},
				MediaServer: bundleCastMediaServer{
					DaemonLANAvailable:  dto.Cast.MediaServer.DaemonLANAvailable,
					DaemonPort:          dto.Cast.MediaServer.DaemonPort,
					ClientFeederRunning: dto.Cast.MediaServer.ClientFeederRunning,
					ClientFeederPort:    dto.Cast.MediaServer.ClientFeederPort,
				},
				Session: bundleCastSession{
					ActiveKind:            sanitizeCastDiagCode(dto.Cast.Session.ActiveKind),
					State:                 sanitizeCastDiagCode(dto.Cast.Session.State),
					Connected:             dto.Cast.Session.Connected,
					Transport:             sanitizeCastDiagCode(dto.Cast.Session.Transport),
					LastErrorCode:         sanitizeCastDiagCode(dto.Cast.Session.LastErrorCode),
					LastDetailedErrorCode: dto.Cast.Session.LastDetailedErrorCode,
				},
			}
		}
	}

	b.Logs = r.buildBundleLogs()
	return b
}

func (r *Router) collectBundleDiagnostics() *DiagnosticsDTO {
	raw := r.handleDiagnosticsGet(context.Background(), r.daemonClient, nil)
	var env struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		return nil
	}
	var dto DiagnosticsDTO
	if err := json.Unmarshal(env.Data, &dto); err != nil {
		return nil
	}
	return &dto
}

func (r *Router) buildBundleLogs() bundleLogs {
	var entries []debuglog.LogEntry
	if r.bundleLogs != nil {
		entries = r.bundleLogs()
	} else if r.debugMgr != nil {
		entries = r.debugMgr.Logs(debuglog.LogFilter{})
	}
	out := bundleLogs{Entries: []bundleLogEntry{}}
	if len(entries) > bundleMaxLogEntries {
		out.Dropped = len(entries) - bundleMaxLogEntries
		out.Truncated = true
		entries = entries[len(entries)-bundleMaxLogEntries:]
	}
	used := 0
	for _, entry := range entries {
		line := bundleLogEntry{
			Seq:       entry.Seq,
			Timestamp: boundBundleText(entry.Timestamp),
			Level:     boundBundleText(entry.Level),
			Source:    boundBundleText(entry.Source),
			Component: boundBundleText(entry.Component),
			Message:   sanitizeBundleLogLine(entry.Message),
		}
		used += len(line.Message) + 64
		if used > bundleMaxLogBytes {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, line)
	}
	out.Included = len(out.Entries)
	return out
}

const bundleRedactedPath = "[redacted-path]"
const bundleRedactedIP = "[redacted-ip]"

func boundBundleText(raw string) string {
	text := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(text)
	if len(runes) > bundleMaxTextRunes {
		text = string(runes[:bundleMaxTextRunes])
	}
	return text
}

func sanitizeBundleLogLine(raw string) string {
	text := debuglog.SanitizeText(strings.TrimSpace(raw))
	text = diagnosticURLRE.ReplaceAllString(text, "[redacted-url]")
	text = bundlePathRE.ReplaceAllString(text, bundleRedactedPath)
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > bundleMaxLogLineRunes {
		text = string(runes[:bundleMaxLogLineRunes])
	}
	return text
}

func redactBundleIP(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	return bundleRedactedIP
}

func hashBundleTrackerHost(host string) string {
	text := strings.ToLower(strings.TrimSpace(host))
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return "tracker-" + hex.EncodeToString(sum[:4])
}

func (r *Router) resetBundlePreviewForTest() {
	r.bundleMu.Lock()
	r.bundlePreview = nil
	r.bundleMu.Unlock()
}

// scrobbleAuthBundle projects the authorization state for the diagnostics bundle.
// It never includes a session key, token, secret, or the Last.fm username.
func (r *Router) scrobbleAuthBundle() bundleScrobbleAuth {
	auth := r.scrobbleAuthValue()
	if auth == nil {
		return bundleScrobbleAuth{LastFMState: metadata.AuthStateDisconnected}
	}
	status := auth.Status(context.Background(), true)
	return bundleScrobbleAuth{
		LastFMState:         status.LastFM.State,
		CredentialSource:    status.LastFM.Credential.Source,
		CredentialState:     status.LastFM.Credential.State,
		SecretBackend:       status.Keyring.Backend,
		SecretAvailable:     status.Keyring.Available,
		FileFallbackConsent: status.Keyring.FileFallbackConsent,
	}
}
