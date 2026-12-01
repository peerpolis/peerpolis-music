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
}

// ResolvePaths computes XDG-compliant config and cache paths.
// Optional non-empty overrides bypass XDG discovery (useful for tests).
func ResolvePaths(configDirOverride, cacheDirOverride string) (Paths, error) {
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

	cfgDir = filepath.Clean(cfgDir)
	cacheDir = filepath.Clean(cacheDir)

	return Paths{
		ConfigDir:      cfgDir,
		SettingsFile:   filepath.Join(cfgDir, "settings.json"),
		CacheDir:       cacheDir,
		MetadataDBPath: filepath.Join(cacheDir, "metadata.db"),
		ArtworkDir:     filepath.Join(cacheDir, "artwork"),
	}, nil
}

// EnsureDirs creates the config, cache, and artwork directories if absent.
func (p Paths) EnsureDirs() error {
	for _, dir := range []string{p.ConfigDir, p.CacheDir, p.ArtworkDir} {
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
