package app

import (
	"os"
	"path/filepath"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
)

// UI M68: crash-report consent is mirrored to a marker file because the Qt
// crash handler must know the user's choice before any RPC reply can arrive.
// The path matches what the C++ side derives from QStandardPaths
// (GenericConfigLocation / peerpolis-music / crash-reporting.enabled).

const crashConsentMarkerName = "crash-reporting.enabled"

func crashConsentMarkerPath(configDir string) string {
	return filepath.Join(configDir, crashConsentMarkerName)
}

func crashPendingDir(dataDir string) string {
	return filepath.Join(dataDir, "crash")
}

// syncDesktopCrashConsent writes or removes the consent marker and clears any
// pending crash files when the user withdraws consent. It is best effort: a
// failure never blocks the settings write itself, and the C++ handler fails
// closed (no marker means no capture).
func (r *Router) syncDesktopCrashConsent(enabled bool) {
	if r == nil || r.paths.ConfigDir == "" {
		return
	}
	marker := crashConsentMarkerPath(r.paths.ConfigDir)
	if enabled {
		if err := os.MkdirAll(r.paths.ConfigDir, 0o755); err != nil {
			r.logger.Warn("crash consent: create config dir", "error", err)
			return
		}
		tmp, err := os.CreateTemp(r.paths.ConfigDir, ".crash-consent-*.tmp")
		if err != nil {
			r.logger.Warn("crash consent: create marker", "error", err)
			return
		}
		tmpPath := tmp.Name()
		_, werr := tmp.WriteString("1\n")
		cerr := tmp.Chmod(0o600)
		clerr := tmp.Close()
		if werr != nil || cerr != nil || clerr != nil {
			_ = os.Remove(tmpPath)
			r.logger.Warn("crash consent: write marker", "error", werr)
			return
		}
		if err := os.Rename(tmpPath, marker); err != nil {
			_ = os.Remove(tmpPath)
			r.logger.Warn("crash consent: persist marker", "error", err)
		}
		return
	}
	_ = os.Remove(marker)
	dir := crashPendingDir(r.paths.DataDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || len(entry.Name()) < len("pending-") || entry.Name()[:len("pending-")] != "pending-" {
			continue
		}
		_ = os.Remove(filepath.Join(dir, entry.Name()))
	}
}

// DesktopSettingsForTest returns a copy of the persisted desktop policy. It is
// used by the M68 tests to assert the crash-marker side effect without opening
// the settings JSON.
func (r *Router) DesktopSettingsForTest() config.DesktopSettings {
	if r.settingsStore == nil {
		return config.DesktopSettings{}
	}
	return r.settingsStore.Get().Desktop
}
