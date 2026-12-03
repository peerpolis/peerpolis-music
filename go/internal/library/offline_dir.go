package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Offline directory validation errors. The app layer maps these to stable
// command error codes; the raw error is never returned to QML verbatim.
var (
	ErrOfflineDirEmpty       = errors.New("offline directory is required")
	ErrOfflineDirNotAbsolute = errors.New("offline directory must be an absolute path")
	ErrOfflineDirExpanded    = errors.New("shell shortcuts are not expanded")
	ErrOfflineDirIsRoot      = errors.New("offline directory must not be a filesystem root")
	ErrOfflineDirIsFile      = errors.New("offline directory path is a file")
	ErrOfflineDirMissing     = errors.New("offline directory does not exist")
	ErrOfflineDirCreate      = errors.New("could not create offline directory")
	ErrOfflineDirNotWritable = errors.New("offline directory is not writable")
)

// OfflineDirProbe is the result of validating and probing one candidate folder.
// Error is set instead of returned so a card can render the degraded state.
type OfflineDirProbe struct {
	Path           string
	CleanedPath    string
	Exists         bool
	Created        bool
	IsDir          bool
	Writable       bool
	FreeBytes      uint64
	TotalBytes     uint64
	SpaceSupported bool
	Error          error
}

// ValidateOfflineDirPath performs the platform-independent syntax checks for a
// client-owned offline downloads directory.
func ValidateOfflineDirPath(raw string) error {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ErrOfflineDirEmpty
	}
	if strings.ContainsRune(p, 0) {
		return ErrOfflineDirExpanded
	}
	if strings.HasPrefix(p, "~") || looksLikeShellExpansion(p) {
		return ErrOfflineDirExpanded
	}
	if !filepath.IsAbs(p) {
		return ErrOfflineDirNotAbsolute
	}
	if IsFilesystemRootPath(filepath.Clean(p)) {
		return ErrOfflineDirIsRoot
	}
	return nil
}

func looksLikeShellExpansion(p string) bool {
	for _, marker := range []string{"$HOME", "${", "$USER", "%USERPROFILE%", "%HOME%"} {
		if strings.Contains(p, marker) {
			return true
		}
	}
	return false
}

// IsFilesystemRootPath reports whether clean is a filesystem root ("/" or "C:\\").
func IsFilesystemRootPath(clean string) bool {
	if clean == "" {
		return false
	}
	return filepath.Dir(clean) == clean
}

// ProbeOfflineDir validates, optionally creates (0700), and probes writability
// and free space for a candidate directory. It never chmods an existing folder.
func ProbeOfflineDir(raw string, createIfMissing bool) OfflineDirProbe {
	probe := OfflineDirProbe{Path: strings.TrimSpace(raw)}
	if err := ValidateOfflineDirPath(raw); err != nil {
		probe.Error = err
		return probe
	}
	clean := filepath.Clean(strings.TrimSpace(raw))
	probe.CleanedPath = clean

	info, err := os.Stat(clean)
	switch {
	case err == nil && !info.IsDir():
		probe.Exists = true
		probe.Error = ErrOfflineDirIsFile
		return probe
	case err == nil:
		probe.Exists = true
		probe.IsDir = true
	case errors.Is(err, os.ErrNotExist):
		if !createIfMissing {
			probe.Error = ErrOfflineDirMissing
			return probe
		}
		if mkErr := os.MkdirAll(clean, 0o700); mkErr != nil {
			probe.Error = fmt.Errorf("%w: %w", ErrOfflineDirCreate, mkErr)
			return probe
		}
		probe.Exists = true
		probe.IsDir = true
		probe.Created = true
	default:
		probe.Error = fmt.Errorf("%w: %w", ErrOfflineDirCreate, err)
		return probe
	}

	if writeErr := probeOfflineDirWritable(clean); writeErr != nil {
		probe.Error = ErrOfflineDirNotWritable
		return probe
	}
	probe.Writable = true
	probe.FreeBytes, probe.TotalBytes, probe.SpaceSupported = DiskSpace(clean)
	return probe
}

func probeOfflineDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".peerpolis-offline-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, writeErr := f.WriteString("ok")
	closeErr := f.Close()
	_ = os.Remove(name)
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// IsManagedPinFileName reports whether base is the deterministic file name the
// pin manager would create for trackKey. It is the last line of defence before
// an unpin deletes anything from disk.
func IsManagedPinFileName(base, trackKey string) bool {
	base = strings.TrimSpace(base)
	key := strings.TrimSpace(trackKey)
	if base == "" || key == "" {
		return false
	}
	want := offlineSafeFilename(key)
	if !strings.HasPrefix(base, want) {
		return false
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".flac", ".opus", ".ogg", ".mp3", ".m4a", ".aac", ".wav", ".audio":
		return len(base) > len(want)
	default:
		return false
	}
}

// PathWithinDir reports whether targetPath resolves to a location strictly
// inside baseDir. It resolves symlinks on both sides.
func PathWithinDir(baseDir, targetPath string) bool {
	return isPathWithinDir(baseDir, targetPath)
}
