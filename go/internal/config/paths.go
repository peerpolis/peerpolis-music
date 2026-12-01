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
	ConfigDir      string
	SettingsFile   string
	CacheDir       string
	MetadataDBPath string
	ArtworkDir     string
	DataDir        string
	PluginsDir     string
}

// ResolvePaths computes XDG-compliant config, cache, and data/plugins paths.
// Optional non-empty overrides bypass XDG discovery (useful for tests).
func ResolvePaths(configDirOverride, cacheDirOverride string) (Paths, error) {
	return ResolvePathsWithPlugins(configDirOverride, cacheDirOverride, "")
}

// ResolvePathsWithPlugins computes XDG-compliant paths with an optional explicit plugins directory override.
func ResolvePathsWithPlugins(configDirOverride, cacheDirOverride, pluginsDirOverride string) (Paths, error) {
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

	dataBase, err := resolveXDGDir("XDG_DATA_HOME", filepath.Join(".local", "share"), os.UserConfigDir)
	if err != nil {
		return Paths{}, fmt.Errorf("resolve data dir: %w", err)
	}
	dataDir := filepath.Clean(filepath.Join(dataBase, AppDirName))

	pluginsDir := strings.TrimSpace(pluginsDirOverride)
	if pluginsDir == "" {
		pluginsDir = filepath.Join(dataDir, "plugins")
	} else {
		pluginsDir = filepath.Clean(pluginsDir)
	}

	cfgDir = filepath.Clean(cfgDir)
	cacheDir = filepath.Clean(cacheDir)

	return Paths{
		ConfigDir:      cfgDir,
		SettingsFile:   filepath.Join(cfgDir, "settings.json"),
		CacheDir:       cacheDir,
		MetadataDBPath: filepath.Join(cacheDir, "metadata.db"),
		ArtworkDir:     filepath.Join(cacheDir, "artwork"),
		DataDir:        dataDir,
		PluginsDir:     pluginsDir,
	}, nil
}

// EnsureDirs creates the config, cache, artwork, and plugins directories if absent.
func (p Paths) EnsureDirs() error {
	for _, dir := range []string{p.ConfigDir, p.CacheDir, p.ArtworkDir, p.PluginsDir} {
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
