package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

// UI Milestone 27.1: retire the client-owned legacy offline root.
//
// The legacy folder is not daemon-owned, so removal is a client-local command
// (no daemon RPC) that never deletes files: it only unlinks a provably empty
// directory tree after the migration has no pending work. The path is always
// re-resolved from settings; a request path is only an echo for freshness.

type removeLegacyRootRequest struct {
	Confirm bool   `json:"confirm"`
	Path    string `json:"path,omitempty"`
}

func (r *Router) legacyRootStatus() library.LegacyRootStatus {
	if r == nil {
		return library.LegacyRootStatus{}
	}
	return library.InspectLegacyRoot(r.effectiveOfflineDir())
}

func legacyRootStatusPayload(st library.LegacyRootStatus) map[string]any {
	removable := st.Exists && st.IsDir && !st.IsSymlink && st.Empty &&
		!st.Truncated && st.Error == ""
	return map[string]any{
		"path":       st.Path,
		"exists":     st.Exists,
		"is_dir":     st.IsDir,
		"is_symlink": st.IsSymlink,
		"empty":      st.Empty,
		"file_count": st.FileCount,
		"dir_count":  st.DirCount,
		"truncated":  st.Truncated,
		"removable":  removable,
	}
}

func (r *Router) legacyRootRemovalPayload(path string, removal library.LegacyRootRemoval, alreadyAbsent bool, stats library.MigrationStats) map[string]any {
	return map[string]any{
		"removed":        removal.RemovedDirs > 0 || removal.RootRemoved,
		"already_absent": alreadyAbsent,
		"path":           path,
		"removed_dirs":   removal.RemovedDirs,
		"root_removed":   removal.RootRemoved,
		"migration":      migrationPayload(stats),
		"legacy_root":    legacyRootStatusPayload(r.legacyRootStatus()),
	}
}

// handleRemoveLegacyRoot removes the legacy offline root only when it is
// provably empty and the migration has no pending work. It is idempotent.
func (r *Router) handleRemoveLegacyRoot(ctx context.Context, reqJSON []byte) []byte {
	var req removeLegacyRootRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.removeLegacyRoot request."))
		}
	}
	if !req.Confirm {
		return EncodeErrorCode("confirm_required", errors.New("Confirm removing the empty legacy folder."))
	}

	target := r.effectiveOfflineDir()
	if echo := strings.TrimSpace(req.Path); echo != "" && !samePath(echo, target) {
		return EncodeErrorCode("legacy_path_changed", errors.New("The legacy folder setting changed. Review it again."))
	}
	if err := library.ValidateOfflineDirPath(target); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("The legacy folder path cannot be used."))
	}

	status := library.InspectLegacyRoot(target)
	stats := r.libraryMigrationStats(ctx)
	if !status.Exists {
		return EncodeOK(r.legacyRootRemovalPayload(target, library.LegacyRootRemoval{}, true, stats))
	}
	if status.IsSymlink {
		return EncodeErrorCode("legacy_root_symlink", errors.New("The legacy folder is a link; it is never removed."))
	}
	if !status.IsDir {
		return EncodeErrorCode("legacy_root_not_dir", errors.New("The legacy path is not a folder."))
	}
	if !status.Empty || status.Truncated || status.Error != "" {
		return EncodeErrorCode("legacy_root_not_empty", errors.New("The legacy folder still contains items. Nothing was removed."))
	}
	if r.libraryMigration == nil {
		return EncodeErrorCode("migration_unavailable", errors.New("The migration report is unavailable; try again."))
	}
	if stats.Pending > 0 {
		return EncodeErrorCode("migration_pending", errors.New("Finish importing the pending legacy files first."))
	}
	if stats.Total == 0 {
		return EncodeErrorCode("migration_not_started", errors.New("No legacy migration has run for this folder."))
	}
	if r.offlineMgr != nil && r.offlineMgr.ActiveJobs() > 0 {
		return EncodeErrorCode("legacy_root_busy", errors.New("A download is running; try again when it finishes."))
	}

	// The folder must not live inside a client- or daemon-managed location.
	containmentDeps := offlineDirDeps{
		settings: r.settingsStore, mgr: r.offlineMgr, store: r.offlineStore,
		paths: r.paths, guard: newOfflineDirGuard(r.daemonClient),
	}
	if _, reject := checkOfflineDirContainment(ctx, target, containmentDeps); reject != nil {
		return EncodeErrorCode("legacy_root_conflict", errors.New("This folder overlaps a library-managed location; it was not removed."))
	}

	// Never touch the active daemon library root: the daemon must confirm both
	// its configured and active library paths first.
	if r.daemonClient == nil || !r.daemonClient.IsConnected() || !r.daemonClient.SupportsLibrary() {
		return EncodeErrorCode("daemon_offline", errors.New("Reconnect peerpolisd to verify the folder is not the active library."))
	}
	cfg, err := r.daemonClient.GetLibraryConfig(ctx)
	if err != nil {
		return EncodeErrorCode("daemon_offline", errors.New("Reconnect peerpolisd to verify the folder is not the active library."))
	}
	for _, libraryDir := range []string{cfg.GetLibraryDir(), cfg.GetActiveLibraryDir()} {
		libraryDir = strings.TrimSpace(libraryDir)
		if libraryDir == "" {
			continue
		}
		if samePath(libraryDir, target) || library.PathWithinDir(libraryDir, target) || library.PathWithinDir(target, libraryDir) {
			return EncodeErrorCode("legacy_root_conflict", errors.New("This folder overlaps the peerpolisd library; it was not removed."))
		}
	}

	removal, err := library.RemoveEmptyLegacyRoot(target)
	if err != nil {
		after := library.InspectLegacyRoot(target)
		if after.Exists && (!after.Empty || after.Truncated || after.Error != "") {
			return EncodeErrorCode("legacy_root_not_empty", errors.New("The legacy folder still contains items. Nothing was removed."))
		}
		return EncodeErrorCode("remove_failed", errors.New("The legacy folder could not be removed."))
	}
	return EncodeOK(r.legacyRootRemovalPayload(target, removal, false, stats))
}
