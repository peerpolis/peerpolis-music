package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
)

// PlaybackSettings configures preferred audio quality, stream resolution preferences,
// output device, default volume, and UI Milestone 6 audiophile playback controls.
type PlaybackSettings struct {
	QualityProfile            string  `json:"quality_profile"`         // "lossless", "balanced", or "fastest"
	PreferPeerPolisGroups     bool    `json:"prefer_peerpolis_groups"` // default true
	ExternalFallbackMode      string  `json:"external_fallback_mode"`  // "auto" or "ask"
	AudioOutputDeviceID       string  `json:"audio_output_device_id"`
	Volume                    float64 `json:"volume"`
	AudioBackend              string  `json:"audio_backend"`               // "auto", "mpv", or "qt"
	GaplessEnabled            bool    `json:"gapless_enabled"`             // default true
	CrossfadeSec              float64 `json:"crossfade_sec"`               // 0..12 seconds, default 0
	ReplayGainMode            string  `json:"replaygain_mode"`             // "off", "track", or "album"
	ReplayGainPreampDB        float64 `json:"replaygain_preamp_db"`        // -6.0..+6.0 dB, default 0.0
	ReplayGainPreventClipping bool    `json:"replaygain_prevent_clipping"` // default true
	EQEnabled                 bool    `json:"eq_enabled"`                  // default false
	EQActivePresetID          string  `json:"eq_active_preset_id"`         // default "flat"
}

// Settings is the persisted JSON application configuration.
type Settings struct {
	Metadata MetadataSettings `json:"metadata"`
	Daemon   DaemonSettings   `json:"daemon"`
	Playback PlaybackSettings `json:"playback"`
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
			AudioBackend:              AudioBackendAuto,
			GaplessEnabled:            true,
			CrossfadeSec:              0.0,
			ReplayGainMode:            ReplayGainTrack,
			ReplayGainPreampDB:        0.0,
			ReplayGainPreventClipping: true,
			EQEnabled:                 false,
			EQActivePresetID:          "flat",
		},
	}
}

func normalizeSettings(s Settings) Settings {
	s.Metadata.TheAudioDBAPIKey = strings.TrimSpace(s.Metadata.TheAudioDBAPIKey)
	s.Metadata.FanartTVAPIKey = strings.TrimSpace(s.Metadata.FanartTVAPIKey)
	s.Metadata.LastFMAPIKey = strings.TrimSpace(s.Metadata.LastFMAPIKey)

	s.Daemon.GRPCAddr = strings.TrimSpace(s.Daemon.GRPCAddr)
	s.Daemon.StreamBaseURLOverride = strings.TrimRight(strings.TrimSpace(s.Daemon.StreamBaseURLOverride), "/")

	switch strings.ToLower(strings.TrimSpace(s.Playback.QualityProfile)) {
	case "lossless", "balanced", "fastest":
		s.Playback.QualityProfile = strings.ToLower(strings.TrimSpace(s.Playback.QualityProfile))
	default:
		s.Playback.QualityProfile = "lossless"
	}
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
	return s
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
	return st.current
}

// Update validates, persists atomically to disk, and updates in-memory settings.
func (st *SettingsStore) Update(next Settings) (Settings, error) {
	normalized := normalizeSettings(next)

	st.mu.Lock()
	defer st.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return Settings{}, fmt.Errorf("create settings dir: %w", err)
	}

	encoded, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return Settings{}, fmt.Errorf("marshal settings: %w", err)
	}
	encoded = append(encoded, '\n')

	tmpFile, err := os.CreateTemp(filepath.Dir(st.path), "settings-*.tmp")
	if err != nil {
		return Settings{}, fmt.Errorf("create temp settings file: %w", err)
	}
	tmpPath := tmpFile.Name()

	if _, err := tmpFile.Write(encoded); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return Settings{}, fmt.Errorf("write temp settings file: %w", err)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return Settings{}, fmt.Errorf("chmod temp settings file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return Settings{}, fmt.Errorf("close temp settings file: %w", err)
	}
	if err := os.Rename(tmpPath, st.path); err != nil {
		_ = os.Remove(tmpPath)
		return Settings{}, fmt.Errorf("rename settings file: %w", err)
	}

	st.current = normalized
	return normalized, nil
}
