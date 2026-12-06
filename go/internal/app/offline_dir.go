package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// errOfflineDirGuardUnavailable means the daemon-side containment check could
// not run (daemon offline, remote daemon, or older contract). Validation then
// degrades to client-only checks and reports a warning.
var errOfflineDirGuardUnavailable = errors.New("daemon guard unavailable")

// offlineDirGuard abstracts the daemon-sourced paths that the client-owned
// downloads folder must never overlap.
type offlineDirGuard interface {
	DaemonStoragePaths(ctx context.Context) ([]string, error)
	ShareMountPaths(ctx context.Context) ([]string, error)
}

type daemonOfflineDirGuard struct {
	client *daemon.Client
}

func newOfflineDirGuard(client *daemon.Client) offlineDirGuard {
	return &daemonOfflineDirGuard{client: client}
}

// usable reports whether the daemon can answer for paths on *this* filesystem.
// A remote daemon's pool/cache paths are meaningless on the client machine.
func (g *daemonOfflineDirGuard) usable() bool {
	return g != nil && g.client != nil && g.client.IsConnected() && g.client.LocalDaemon()
}

func (g *daemonOfflineDirGuard) DaemonStoragePaths(ctx context.Context) ([]string, error) {
	if !g.usable() {
		return nil, errOfflineDirGuardUnavailable
	}
	cfg, err := g.client.GetStorageConfig(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range []string{
		cfg.GetActivePoolDir(), cfg.GetActiveCacheDir(),
		cfg.GetConfiguredPoolDir(), cfg.GetConfiguredCacheDir(),
		cfg.GetPool().GetPath(), cfg.GetCache().GetPath(), cfg.GetData().GetPath(),
	} {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func (g *daemonOfflineDirGuard) ShareMountPaths(ctx context.Context) ([]string, error) {
	if !g.usable() {
		return nil, errOfflineDirGuardUnavailable
	}
	resp, err := g.client.ListShareMounts(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range resp.GetMounts() {
		if m == nil {
			continue
		}
		if s := strings.TrimSpace(m.GetLocalPath()); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

type offlineDirDeps struct {
	settings *config.SettingsStore
	mgr      *library.OfflinePinManager
	store    *library.OfflinePinStore
	paths    config.Paths
	guard    offlineDirGuard
}

type offlineDirRequest struct {
	Path            string `json:"path"`
	CreateIfMissing *bool  `json:"create_if_missing,omitempty"`
}

func (r offlineDirRequest) create() bool {
	if r.CreateIfMissing == nil {
		return true
	}
	return *r.CreateIfMissing
}

// offlineDirRejection is a guard failure with its stable command error code.
type offlineDirRejection struct {
	code string
	text string
}

func (r *Router) handleOfflineGetDir(deps offlineDirDeps) []byte {
	if deps.settings == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	current := deps.settings.Get().EffectiveOfflineDir(deps.paths.OfflineDir)
	probe := library.ProbeOfflineDir(current, false)
	if errors.Is(probe.Error, library.ErrOfflineDirMissing) {
		// UI M27.1: the legacy folder is created lazily, so an absent folder is
		// the normal retired state rather than an error for the read projection.
		probe = library.OfflineDirProbe{Path: current, CleanedPath: current}
		payload := deps.snapshot(current, probe, []string{
			"The legacy folder does not exist. It is created only if a legacy download needs it.",
		})
		payload["valid"] = true
		return EncodeOK(payload)
	}
	return EncodeOK(deps.snapshot(current, probe, nil))
}

func (r *Router) handleOfflineValidateDir(deps offlineDirDeps, reqJSON []byte) []byte {
	if deps.settings == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	req, err := decodeOfflineDirRequest(reqJSON)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if code, text := offlineDirSyntaxError(req.Path); code != "" {
		return EncodeErrorCode(code, errors.New(text))
	}
	warnings, reject := checkOfflineDirContainment(context.Background(), req.Path, deps)
	if reject != nil {
		return EncodeErrorCode(reject.code, errors.New(reject.text))
	}
	probe := library.ProbeOfflineDir(req.Path, req.create())
	if probe.Error != nil {
		code, text := offlineDirProbeError(probe.Error)
		return EncodeErrorCode(code, errors.New(text))
	}
	return EncodeOK(deps.snapshot(probe.CleanedPath, probe, warnings))
}

func (r *Router) handleOfflineSetDir(deps offlineDirDeps, reqJSON []byte) []byte {
	if deps.settings == nil || deps.mgr == nil {
		return EncodeError(errors.New("offline state is not initialized"))
	}
	req, err := decodeOfflineDirRequest(reqJSON)
	if err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	if code, text := offlineDirSyntaxError(req.Path); code != "" {
		return EncodeErrorCode(code, errors.New(text))
	}
	warnings, reject := checkOfflineDirContainment(context.Background(), req.Path, deps)
	if reject != nil {
		return EncodeErrorCode(reject.code, errors.New(reject.text))
	}
	probe := library.ProbeOfflineDir(req.Path, req.create())
	if probe.Error != nil {
		code, text := offlineDirProbeError(probe.Error)
		return EncodeErrorCode(code, errors.New(text))
	}

	previous := deps.mgr.OfflineDir()
	continuing := deps.mgr.ActiveJobs()
	if applyErr := deps.mgr.SetOfflineDir(probe.CleanedPath); applyErr != nil {
		return EncodeErrorCode("dir_create_failed", errors.New("Could not use that folder."))
	}
	if _, persistErr := deps.settings.Mutate(func(s *config.Settings) error {
		s.Offline.Dir = probe.CleanedPath
		return nil
	}); persistErr != nil {
		_ = deps.mgr.SetOfflineDir(previous)
		return EncodeErrorCode("settings_persist_failed", errors.New("The folder was checked but your settings could not be saved. Nothing changed."))
	}
	return r.finalizeOfflineDirChange(deps, probe, warnings, continuing, "Downloads folder updated.")
}

func (r *Router) handleOfflineResetDir(deps offlineDirDeps) []byte {
	if deps.settings == nil || deps.mgr == nil {
		return EncodeError(errors.New("offline state is not initialized"))
	}
	defaultDir := deps.paths.OfflineDir
	probe := library.ProbeOfflineDir(defaultDir, true)
	if probe.Error != nil {
		code, text := offlineDirProbeError(probe.Error)
		return EncodeErrorCode(code, errors.New(text))
	}
	previous := deps.mgr.OfflineDir()
	continuing := deps.mgr.ActiveJobs()
	if applyErr := deps.mgr.SetOfflineDir(probe.CleanedPath); applyErr != nil {
		return EncodeErrorCode("dir_create_failed", errors.New("Could not use the default downloads folder."))
	}
	if _, persistErr := deps.settings.Mutate(func(s *config.Settings) error {
		s.Offline.Dir = ""
		return nil
	}); persistErr != nil {
		_ = deps.mgr.SetOfflineDir(previous)
		return EncodeErrorCode("settings_persist_failed", errors.New("The folder was checked but your settings could not be saved. Nothing changed."))
	}
	return r.finalizeOfflineDirChange(deps, probe, nil, continuing, "Using the default downloads folder again.")
}

func (r *Router) finalizeOfflineDirChange(deps offlineDirDeps, probe library.OfflineDirProbe, warnings []string, continuing int, message string) []byte {
	updated := deps.settings.Get()
	_ = r.Emit("offline.dir.updated", map[string]any{
		"path":             probe.CleanedPath,
		"default_path":     deps.paths.OfflineDir,
		"override":         updated.Offline.Dir,
		"applied_at_ms":    time.Now().UTC().UnixMilli(),
		"active_downloads": continuing,
	})
	_ = r.Emit("settings.updated", config.SettingsBridgePayload(updated))
	if continuing > 0 {
		message = message + " " + pluralizeDownloads(continuing) + " continue in the previous folder."
	}
	payload := deps.snapshot(probe.CleanedPath, probe, warnings)
	payload["applied"] = true
	payload["applied_at_ms"] = time.Now().UTC().UnixMilli()
	payload["active_downloads_continuing"] = continuing
	payload["message"] = message
	return EncodeOK(payload)
}

func pluralizeDownloads(n int) string {
	if n == 1 {
		return "1 download"
	}
	return strconv.Itoa(n) + " downloads"
}

func (deps offlineDirDeps) snapshot(path string, probe library.OfflineDirProbe, warnings []string) map[string]any {
	settings := deps.settings.Get()
	override := strings.TrimSpace(settings.Offline.Dir)
	source := "default"
	if override != "" {
		source = "settings"
	}
	pinCount, pinnedBytes := 0, int64(0)
	outside, outsideBytes := 0, int64(0)
	if deps.store != nil {
		if stats, err := deps.store.Stats(context.Background()); err == nil {
			pinCount = stats.PinnedCount
			pinnedBytes = stats.TotalBytes
		}
		outside, outsideBytes, _ = deps.store.StatsForDir(context.Background(), path)
	}
	active := 0
	if deps.mgr != nil {
		active = deps.mgr.ActiveJobs()
	}
	errorCode, errorText := "", ""
	if probe.Error != nil {
		errorCode, errorText = offlineDirProbeError(probe.Error)
	}
	if warnings == nil {
		warnings = []string{}
	}
	return map[string]any{
		"path":               path,
		"default_path":       deps.paths.OfflineDir,
		"override":           override,
		"source":             source,
		"exists":             probe.Exists,
		"writable":           probe.Writable,
		"created":            probe.Created,
		"free_bytes":         probe.FreeBytes,
		"total_bytes":        probe.TotalBytes,
		"space_supported":    probe.SpaceSupported,
		"pin_count":          pinCount,
		"pinned_bytes":       pinnedBytes,
		"pins_outside_dir":   outside,
		"pins_outside_bytes": outsideBytes,
		"active_downloads":   active,
		"valid":              probe.Error == nil,
		"warnings":           warnings,
		"error_code":         errorCode,
		"error":              errorText,
	}
}

func decodeOfflineDirRequest(reqJSON []byte) (offlineDirRequest, error) {
	var req offlineDirRequest
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) == 0 {
		return req, errors.New("offline directory request requires a JSON body")
	}
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return req, errors.New("invalid offline directory request")
	}
	return req, nil
}

func offlineDirSyntaxError(raw string) (code, text string) {
	if err := library.ValidateOfflineDirPath(raw); err != nil {
		return offlineDirProbeError(err)
	}
	return "", ""
}

func offlineDirProbeError(err error) (code, text string) {
	switch {
	case errors.Is(err, library.ErrOfflineDirEmpty):
		return "invalid_argument", "Enter a folder path."
	case errors.Is(err, library.ErrOfflineDirNotAbsolute):
		return "dir_not_absolute", "Enter an absolute path, for example /home/you/Music/PeerPolis."
	case errors.Is(err, library.ErrOfflineDirExpanded):
		return "dir_not_supported", "Shell shortcuts (~ and environment variables) are not expanded here."
	case errors.Is(err, library.ErrOfflineDirIsRoot):
		return "dir_is_root", "Pick a folder, not a whole drive."
	case errors.Is(err, library.ErrOfflineDirIsFile):
		return "dir_is_file", "That path is a file, not a folder."
	case errors.Is(err, library.ErrOfflineDirMissing):
		return "dir_missing", "That folder does not exist."
	case errors.Is(err, library.ErrOfflineDirCreate):
		return "dir_create_failed", "Could not create that folder."
	case errors.Is(err, library.ErrOfflineDirNotWritable):
		return "dir_not_writable", "That folder is not writable."
	default:
		return "invalid_argument", "That folder cannot be used."
	}
}

// checkOfflineDirContainment rejects folders that the client or the daemon own.
// The candidate is resolved through symlinks first so a link cannot smuggle the
// downloads folder into a managed directory.
func checkOfflineDirContainment(ctx context.Context, raw string, deps offlineDirDeps) (warnings []string, reject *offlineDirRejection) {
	candidate := resolveOfflineDirCandidate(raw)
	managed := []string{
		deps.paths.ConfigDir, deps.paths.CacheDir, deps.paths.ArtworkDir,
		deps.paths.PluginsDir, deps.paths.Tier0SyncDir, deps.paths.SharedPlaylistsDir,
		deps.paths.LogsDir,
	}
	for _, dir := range managed {
		if strings.TrimSpace(dir) != "" && library.PathWithinDir(dir, candidate) {
			return nil, &offlineDirRejection{
				code: "dir_inside_managed",
				text: "Choose a folder outside PeerPolis Music's own cache and settings folders.",
			}
		}
	}
	if dataDir := strings.TrimSpace(deps.paths.DataDir); dataDir != "" && samePath(dataDir, candidate) {
		return nil, &offlineDirRejection{
			code: "dir_inside_managed",
			text: "Choose a folder outside PeerPolis Music's own cache and settings folders.",
		}
	}
	if deps.guard == nil {
		return []string{}, nil
	}
	if daemonPaths, err := deps.guard.DaemonStoragePaths(ctx); err != nil {
		warnings = append(warnings, "peerpolisd is offline; daemon storage folders could not be checked.")
	} else {
		for _, dir := range daemonPaths {
			if library.PathWithinDir(dir, candidate) || samePath(dir, candidate) {
				return nil, &offlineDirRejection{
					code: "dir_inside_daemon_storage",
					text: "This folder is managed by peerpolisd. Pick a separate folder.",
				}
			}
		}
	}
	if mounts, err := deps.guard.ShareMountPaths(ctx); err != nil {
		if len(warnings) == 0 {
			warnings = append(warnings, "peerpolisd is offline; shared folders could not be checked.")
		}
	} else {
		for _, dir := range mounts {
			if library.PathWithinDir(dir, candidate) || samePath(dir, candidate) {
				return nil, &offlineDirRejection{
					code: "dir_inside_share_mount",
					text: "This folder belongs to a shared library. Downloads there could be re-indexed or evicted.",
				}
			}
		}
	}
	return warnings, nil
}

func resolveOfflineDirCandidate(raw string) string {
	p := filepath.Clean(strings.TrimSpace(raw))
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	rem := ""
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		if rem == "" {
			rem = filepath.Base(cur)
		} else {
			rem = filepath.Join(filepath.Base(cur), rem)
		}
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rem)
		}
	}
	return p
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}
