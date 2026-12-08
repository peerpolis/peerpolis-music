package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	AppDirName               = "peerpolis-music"
	DefaultDaemonTCPAddr     = "127.0.0.1:17421"
	DefaultStreamHTTPBaseURL = "http://127.0.0.1:17420"
)

// EnvDaemonGRPCAddr returns an explicit daemon gRPC address configured via
// environment variables (PEERPOLIS_GRPC_ADDR, matching peerpolis-cli, or
// PEERPOLIS_DAEMON_ADDR), or empty string if unset.
func EnvDaemonGRPCAddr() string {
	for _, key := range []string{"PEERPOLIS_GRPC_ADDR", "PEERPOLIS_DAEMON_ADDR"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

// DefaultDaemonGRPCAddr returns the platform default peerpolisd gRPC endpoint:
// unix://$XDG_RUNTIME_DIR/peerpolis.sock on Linux/macOS when XDG_RUNTIME_DIR is set,
// otherwise loopback TCP 127.0.0.1:17421.
func DefaultDaemonGRPCAddr() string {
	if runtime.GOOS != "windows" {
		if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
			return "unix://" + filepath.Join(filepath.Clean(runtimeDir), "peerpolis.sock")
		}
	}
	return DefaultDaemonTCPAddr
}

// Paths holds resolved XDG-compliant filesystem paths for PeerPolis Music.
type Paths struct {
	ConfigDir          string
	SettingsFile       string
	CacheDir           string
	MetadataDBPath     string
	ArtworkDir         string
	DataDir            string
	PluginsDir         string
	OfflineDir         string
	MirrorDir          string
	Tier0SyncDir       string
	SharedPlaylistsDir string
	LogsDir            string
	DebugLogFile       string
}

// ResolvePaths computes XDG-compliant config, cache, and data/plugins paths.
// Optional non-empty overrides bypass XDG discovery (useful for tests).
func ResolvePaths(configDirOverride, cacheDirOverride string) (Paths, error) {
	return ResolvePathsWithOverrides(configDirOverride, cacheDirOverride, "", "")
}

// ResolvePathsWithPlugins computes XDG-compliant paths with an optional explicit plugins directory override.
func ResolvePathsWithPlugins(configDirOverride, cacheDirOverride, pluginsDirOverride string) (Paths, error) {
	return ResolvePathsWithOverrides(configDirOverride, cacheDirOverride, "", pluginsDirOverride)
}

// ResolvePathsWithOverrides computes XDG-compliant paths with optional explicit config, cache,
// data, and plugins directory overrides.
func ResolvePathsWithOverrides(configDirOverride, cacheDirOverride, dataDirOverride, pluginsDirOverride string) (Paths, error) {
	cfgDir := strings.TrimSpace(configDirOverride)
	if cfgDir == "" {
		base, err := resolveXDGDir("XDG_CONFIG_HOME", ".config", os.UserConfigDir)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve config dir: %w", err)
		}
		cfgDir = filepath.Join(base, AppDirName)
	}

	cacheDir := strings.TrimSpace(cacheDirOverride)
	if cacheDir == "" {
		base, err := resolveXDGDir("XDG_CACHE_HOME", ".cache", os.UserCacheDir)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve cache dir: %w", err)
		}
		cacheDir = filepath.Join(base, AppDirName)
	}

	dataDir := strings.TrimSpace(dataDirOverride)
	if dataDir == "" {
		dataBase, err := resolveXDGDir("XDG_DATA_HOME", filepath.Join(".local", "share"), os.UserConfigDir)
		if err != nil {
			return Paths{}, fmt.Errorf("resolve data dir: %w", err)
		}
		dataDir = filepath.Join(dataBase, AppDirName)
	}
	dataDir = filepath.Clean(dataDir)

	pluginsDir := strings.TrimSpace(pluginsDirOverride)
	if pluginsDir == "" {
		pluginsDir = filepath.Join(dataDir, "plugins")
	} else {
		pluginsDir = filepath.Clean(pluginsDir)
	}

	cfgDir = filepath.Clean(cfgDir)
	cacheDir = filepath.Clean(cacheDir)

	logsDir := filepath.Join(dataDir, "logs")

	return Paths{
		ConfigDir:          cfgDir,
		SettingsFile:       filepath.Join(cfgDir, "settings.json"),
		CacheDir:           cacheDir,
		MetadataDBPath:     filepath.Join(cacheDir, "metadata.db"),
		ArtworkDir:         filepath.Join(cacheDir, "artwork"),
		DataDir:            dataDir,
		PluginsDir:         pluginsDir,
		OfflineDir:         filepath.Join(dataDir, "offline"),
		MirrorDir:          filepath.Join(dataDir, "library-mirror"),
		Tier0SyncDir:       filepath.Join(dataDir, "tier0-sync"),
		SharedPlaylistsDir: filepath.Join(dataDir, "shared-playlists"),
		LogsDir:            logsDir,
		DebugLogFile:       filepath.Join(logsDir, "peerpolis-music-debug.log"),
	}, nil
}

// EnsureDirs creates the config, cache, artwork, plugins, sync, and logs directories if absent.
//
// The legacy offline downloads directory is deliberately not pre-created
// (UI M27.1): it is created lazily by the offline pin manager only when a
// client-side fallback copy is actually written, so removing the empty legacy
// folder after migration stays removed across restarts.
func (p Paths) EnsureDirs() error {
	for _, dir := range []string{p.ConfigDir, p.CacheDir, p.ArtworkDir, p.PluginsDir, p.Tier0SyncDir, p.SharedPlaylistsDir, p.LogsDir} {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create directory %q: %w", dir, err)
		}
	}
	return nil
}

func resolveXDGDir(envKey, homeSubdir string, fallbackFn func() (string, error)) (string, error) {
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		return v, nil
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, homeSubdir), nil
	}
	if fallbackFn != nil {
		if dir, err := fallbackFn(); err == nil && strings.TrimSpace(dir) != "" {
			return dir, nil
		}
	}
	return "", fmt.Errorf("unable to determine directory for %s", envKey)
}
