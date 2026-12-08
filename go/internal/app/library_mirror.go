package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

const (
	provenanceMirror        = "mirror"
	provenanceDaemonLibrary = "daemon_library"
	provenanceLegacyOffline = "legacy_offline"
)

type libraryMirrorSetConfigRequest struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Dir      *string `json:"dir,omitempty"`
	MaxBytes *uint64 `json:"max_bytes,omitempty"`
}

type libraryMirrorReconcileRequest struct {
	DryRun       bool `json:"dry_run"`
	VerifyHashes bool `json:"verify_hashes"`
}

type libraryMirrorEvictRequest struct {
	EvictAllCache bool `json:"evict_all_cache"`
}

type libraryMirrorItemsRequest struct {
	State   string `json:"state,omitempty"`
	PinKind string `json:"pin_kind,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Offset  int    `json:"offset,omitempty"`
}

func (r *Router) isLocalDaemon() bool {
	if r == nil || r.daemonClient == nil {
		return true
	}
	return r.daemonClient.LocalDaemon()
}

func (r *Router) isRemoteMirrorMode() bool {
	return !r.isLocalDaemon()
}

func (r *Router) trustedStreamOrigins() []string {
	if r == nil || r.daemonClient == nil {
		return nil
	}
	return r.daemonClient.TrustedStreamOrigins()
}

func (r *Router) isTrustedStreamURL(rawURL string) bool {
	if r != nil && r.daemonClient != nil {
		return r.daemonClient.IsTrustedStreamURL(rawURL)
	}
	return library.IsTrustedStreamURL(rawURL, nil)
}

func (r *Router) effectiveMirrorDir() string {
	if r == nil {
		return ""
	}
	if r.mirrorMgr != nil {
		if d := strings.TrimSpace(r.mirrorMgr.MirrorDir()); d != "" {
			return filepath.Clean(d)
		}
	}
	if r.settingsStore != nil {
		return r.settingsStore.Get().EffectiveMirrorDir(r.paths.MirrorDir)
	}
	return strings.TrimSpace(r.paths.MirrorDir)
}

func (r *Router) mirrorStatusPayload(ctx context.Context) map[string]any {
	localDaemon := r.isLocalDaemon()
	daemonConnected := r != nil && r.daemonClient != nil && r.daemonClient.IsConnected()
	enabled := config.DefaultSettings().Mirror.Enabled
	dirOverride := ""
	defaultDir := ""
	maxBytes := config.DefaultMirrorMaxBytes
	if r != nil {
		defaultDir = r.paths.MirrorDir
		if r.settingsStore != nil {
			ms := r.settingsStore.Get().Mirror
			enabled = ms.Enabled
			dirOverride = strings.TrimSpace(ms.Dir)
			if ms.MaxBytes > 0 {
				maxBytes = ms.MaxBytes
			}
		}
	}
	effectiveDir := r.effectiveMirrorDir()
	var stats library.MirrorStats
	if r != nil && r.mirrorMgr != nil {
		if st, err := r.mirrorMgr.Stats(ctx); err == nil {
			stats = st
			if stats.MirrorDir != "" {
				effectiveDir = stats.MirrorDir
			}
			enabled = stats.Enabled
			if stats.MaxBytes > 0 {
				maxBytes = stats.MaxBytes
			}
		}
	}
	if stats.MirrorDir == "" {
		stats.MirrorDir = effectiveDir
		stats.Enabled = enabled
		stats.MaxBytes = maxBytes
		if r != nil && r.mirrorStore != nil {
			if dbStats, err := r.mirrorStore.Stats(ctx); err == nil {
				dbStats.MirrorDir = effectiveDir
				dbStats.Enabled = enabled
				dbStats.MaxBytes = maxBytes
				stats = dbStats
			}
		}
		if effectiveDir != "" {
			stats.FreeBytes, stats.DiskTotalBytes, stats.SpaceSupported = library.DiskSpace(effectiveDir)
		}
	}

	return map[string]any{
		"local_daemon":     localDaemon,
		"daemon_connected": daemonConnected,
		"mirror_active":    !localDaemon && enabled,
		"enabled":          enabled,
		"dir":              effectiveDir,
		"default_dir":      defaultDir,
		"dir_override":     dirOverride,
		"max_bytes":        maxBytes,
		"min_max_bytes":    config.MinMirrorMaxBytes,
		"stats":            stats,
	}
}

func (r *Router) mirrorContentSet(ctx context.Context) map[string]bool {
	out := make(map[string]bool)
	if r == nil || r.mirrorStore == nil {
		return out
	}
	items, err := r.mirrorStore.ListItems(ctx, "", "")
	if err != nil {
		return out
	}
	for _, it := range items {
		if cid := strings.ToLower(strings.TrimSpace(it.ContentID)); cid != "" {
			out[cid] = true
		}
	}
	return out
}

func (r *Router) pinStorageProvenance(_ context.Context, p library.OfflinePin, mirrorSet map[string]bool) string {
	mirrorDir := r.effectiveMirrorDir()
	if strings.TrimSpace(p.LocalPath) != "" && mirrorDir != "" && library.PathWithinDir(mirrorDir, p.LocalPath) {
		return provenanceMirror
	}
	if strings.TrimSpace(p.RootPath) != "" && mirrorDir != "" && samePath(p.RootPath, mirrorDir) {
		return provenanceMirror
	}
	if cid := strings.ToLower(strings.TrimSpace(p.ContentID)); cid != "" && mirrorSet[cid] {
		return provenanceMirror
	}
	if strings.TrimSpace(p.ContentID) != "" || strings.TrimSpace(p.DaemonPinID) != "" {
		return provenanceDaemonLibrary
	}
	if strings.TrimSpace(p.LocalPath) != "" || strings.TrimSpace(p.RootPath) != "" || p.Status == library.OfflineStatusPinned {
		return provenanceLegacyOffline
	}
	return ""
}

func (r *Router) handleLibraryMirrorStatus(ctx context.Context, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "library.mirror.status"); err != nil {
		return EncodeErrorCode("invalid_argument", err)
	}
	return EncodeOK(r.mirrorStatusPayload(ctx))
}

func (r *Router) handleLibraryMirrorSetConfig(ctx context.Context, reqJSON []byte) []byte {
	if r.settingsStore == nil || r.mirrorMgr == nil {
		return EncodeErrorCode("internal", errors.New("Library mirror is not initialized."))
	}
	var req libraryMirrorSetConfigRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid library.mirror.setConfig request."))
	}
	if req.Enabled == nil && req.Dir == nil && req.MaxBytes == nil {
		return EncodeErrorCode("invalid_argument", errors.New("Provide enabled, dir, or max_bytes."))
	}
	if req.MaxBytes != nil && *req.MaxBytes < config.MinMirrorMaxBytes {
		return EncodeErrorCode("invalid_argument", fmt.Errorf("Mirror storage limit must be at least %d MiB.", config.MinMirrorMaxBytes>>20))
	}

	var (
		hasDirOverride bool
		dirOverride    string
	)
	if req.Dir != nil {
		hasDirOverride = true
		rawDir := strings.TrimSpace(*req.Dir)
		if rawDir != "" {
			if err := library.ValidateMirrorDirPath(rawDir); err != nil {
				code, text := offlineDirProbeError(err)
				return EncodeErrorCode(code, errors.New(text))
			}
			if reject := r.checkMirrorDirContainment(ctx, rawDir); reject != nil {
				return EncodeErrorCode(reject.code, errors.New(reject.text))
			}
			probe := library.ProbeMirrorDir(rawDir, true)
			if probe.Error != nil {
				code, text := offlineDirProbeError(probe.Error)
				return EncodeErrorCode(code, errors.New(text))
			}
			dirOverride = probe.CleanedPath
		}
	}

	// If explicitly enabling the mirror while connected to a remote daemon (and not
	// already probing a custom dir above), probe the effective directory lazily.
	if req.Enabled != nil && *req.Enabled && !hasDirOverride && !r.isLocalDaemon() {
		effective := r.effectiveMirrorDir()
		if err := library.ValidateMirrorDirPath(effective); err != nil {
			code, text := offlineDirProbeError(err)
			return EncodeErrorCode(code, errors.New(text))
		}
		probe := library.ProbeMirrorDir(effective, true)
		if probe.Error != nil {
			code, text := offlineDirProbeError(probe.Error)
			return EncodeErrorCode(code, errors.New(text))
		}
	}

	updated, err := r.settingsStore.Mutate(func(s *config.Settings) error {
		if req.Enabled != nil {
			s.Mirror.Enabled = *req.Enabled
		}
		if hasDirOverride {
			s.Mirror.Dir = dirOverride
		}
		if req.MaxBytes != nil {
			s.Mirror.MaxBytes = *req.MaxBytes
		}
		return nil
	})
	if err != nil {
		return EncodeErrorCode("settings_persist_failed", fmt.Errorf("Could not save mirror settings: %v", err))
	}

	effectiveDir := updated.EffectiveMirrorDir(r.paths.MirrorDir)
	if vErr := library.ValidateMirrorDirPath(effectiveDir); vErr != nil {
		effectiveDir = r.paths.MirrorDir
	}
	r.mirrorMgr.SetConfig(effectiveDir, updated.Mirror.Enabled, updated.Mirror.MaxBytes)

	status := r.mirrorStatusPayload(ctx)
	status["persisted"] = true
	_ = r.Emit("settings.updated", config.SettingsBridgePayload(updated))
	_ = r.Emit("library.mirror.updated", status)
	return EncodeOK(status)
}

func (r *Router) checkMirrorDirContainment(ctx context.Context, raw string) *offlineDirRejection {
	candidate := resolveOfflineDirCandidate(raw)
	offlineDir := r.effectiveOfflineDir()
	if strings.TrimSpace(offlineDir) != "" {
		resolvedOffline := resolveOfflineDirCandidate(offlineDir)
		if library.PathWithinDir(resolvedOffline, candidate) || library.PathWithinDir(candidate, resolvedOffline) {
			return &offlineDirRejection{
				code: "dir_overlap_offline",
				text: "Choose a folder separate from the legacy offline downloads folder.",
			}
		}
	}
	managed := []string{
		r.paths.ConfigDir, r.paths.CacheDir, r.paths.ArtworkDir,
		r.paths.PluginsDir, r.paths.Tier0SyncDir, r.paths.SharedPlaylistsDir,
		r.paths.LogsDir,
	}
	for _, dir := range managed {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		resolved := resolveOfflineDirCandidate(dir)
		if library.PathWithinDir(resolved, candidate) || library.PathWithinDir(candidate, resolved) {
			return &offlineDirRejection{
				code: "dir_inside_managed",
				text: "Choose a folder outside PeerPolis Music's own cache and settings folders.",
			}
		}
	}
	if dataDir := strings.TrimSpace(r.paths.DataDir); dataDir != "" && samePath(resolveOfflineDirCandidate(dataDir), candidate) {
		return &offlineDirRejection{
			code: "dir_inside_managed",
			text: "Choose a folder outside PeerPolis Music's own cache and settings folders.",
		}
	}
	guard := newOfflineDirGuard(r.daemonClient)
	if daemonPaths, err := guard.DaemonStoragePaths(ctx); err == nil {
		for _, dir := range daemonPaths {
			resolved := resolveOfflineDirCandidate(dir)
			if library.PathWithinDir(resolved, candidate) || library.PathWithinDir(candidate, resolved) {
				return &offlineDirRejection{
					code: "dir_inside_daemon_storage",
					text: "This folder is managed by peerpolisd. Pick a separate folder.",
				}
			}
		}
	}
	if mounts, err := guard.ShareMountPaths(ctx); err == nil {
		for _, dir := range mounts {
			resolved := resolveOfflineDirCandidate(dir)
			if library.PathWithinDir(resolved, candidate) || library.PathWithinDir(candidate, resolved) {
				return &offlineDirRejection{
					code: "dir_inside_share_mount",
					text: "This folder belongs to a shared library. Downloads there could be re-indexed or evicted.",
				}
			}
		}
	}
	return nil
}

func (r *Router) handleLibraryMirrorReconcile(ctx context.Context, reqJSON []byte) []byte {
	if r.mirrorMgr == nil || r.mirrorStore == nil {
		return EncodeErrorCode("internal", errors.New("Library mirror is not initialized."))
	}
	var req libraryMirrorReconcileRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.mirror.reconcile request."))
		}
	}
	mirrorDir := r.effectiveMirrorDir()
	if err := library.ValidateMirrorDirPath(mirrorDir); err != nil {
		code, text := offlineDirProbeError(err)
		return EncodeErrorCode(code, errors.New(text))
	}

	var onlineResolver library.OfflineLibraryPinner
	if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary() {
		onlineResolver = newDaemonLibraryPinner(r.daemonClient)
	}

	var (
		res library.MirrorReconcileResult
		err error
	)
	if req.DryRun {
		res, err = r.dryRunMirrorReconcile(ctx, mirrorDir, req.VerifyHashes)
	} else {
		res, err = r.mirrorMgr.Reconcile(ctx, library.MirrorReconcileOptions{
			MirrorDir:    mirrorDir,
			Resolver:     onlineResolver,
			OfflineStore: r.offlineStore,
		})
	}
	if err != nil {
		return EncodeErrorCode("mirror_reconcile_failed", fmt.Errorf("Mirror reconcile failed: %v", err))
	}

	scanned := res.Verified + res.Reattached + res.Missing + res.Corrupt
	present := res.Verified + res.Reattached
	updatedPins := res.Reattached + res.Missing + res.Corrupt + res.RenamedFromDaemon
	orphans := res.Orphans
	if orphans == nil {
		orphans = []string{}
	}
	daemonMissing := res.DaemonMissing
	if daemonMissing == nil {
		daemonMissing = []string{}
	}
	warnings := []string{}
	if onlineResolver == nil {
		warnings = append(warnings, "Remote daemon is not connected; verified local mirror files without daemon rename sync.")
	}
	if res.DaemonMissingCount > 0 {
		warnings = append(warnings, fmt.Sprintf("%d local mirror file(s) are no longer present on the remote daemon.", res.DaemonMissingCount))
	}

	stats, _ := r.mirrorMgr.Stats(ctx)
	if !req.DryRun {
		_ = r.Emit("library.mirror.updated", map[string]any{
			"action":  "reconcile",
			"present": present,
			"missing": res.Missing,
			"corrupt": res.Corrupt,
		})
		if updatedPins > 0 {
			_ = r.Emit("library.updated", map[string]any{"action": "mirror_reconcile"})
			_ = r.Emit("offline.updated", map[string]any{"action": "mirror_reconcile", "missing_count": res.Missing})
			_ = r.Emit("downloads.updated", map[string]any{"action": "mirror_reconcile"})
			_ = r.Emit("library.availability.updated", map[string]any{"reason": "mirror_reconcile"})
		}
	}

	return EncodeOK(map[string]any{
		"scanned":             scanned,
		"verified":            res.Verified,
		"present":             present,
		"reattached":          res.Reattached,
		"renamed_from_daemon": res.RenamedFromDaemon,
		"missing":             res.Missing,
		"corrupt":             res.Corrupt,
		"orphans":             res.OrphanCount,
		"orphan_paths":        orphans,
		"daemon_checked":      onlineResolver != nil && !req.DryRun,
		"daemon_missing":      res.DaemonMissingCount,
		"daemon_missing_ids":  daemonMissing,
		"updated_pins":        updatedPins,
		"warnings":            warnings,
		"dry_run":             req.DryRun,
		"stats":               stats,
	})
}

func (r *Router) dryRunMirrorReconcile(ctx context.Context, mirrorRoot string, verifyHashes bool) (library.MirrorReconcileResult, error) {
	var res library.MirrorReconcileResult
	cleanRoot := filepath.Clean(mirrorRoot)
	diskByPath := make(map[string]string)
	diskByContent := make(map[string][]string)

	if info, err := os.Lstat(cleanRoot); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		if walkErr := filepath.WalkDir(cleanRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			base := filepath.Base(p)
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p != cleanRoot && (base == ".mirror-staging" || strings.HasPrefix(base, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || strings.HasPrefix(base, ".") || strings.HasSuffix(strings.ToLower(base), ".tmp") {
				return nil
			}
			cleanAbs := filepath.Clean(p)
			if verifyHashes {
				if _, hexSum, hErr := hashMirrorLocalFile(ctx, cleanAbs); hErr == nil {
					cid := "sha256:" + hexSum
					diskByPath[cleanAbs] = cid
					diskByContent[cid] = append(diskByContent[cid], cleanAbs)
					return nil
				}
			}
			diskByPath[cleanAbs] = ""
			return nil
		}); walkErr != nil {
			return res, walkErr
		}
	}

	items, err := r.mirrorStore.ListItems(ctx, "", "")
	if err != nil {
		return res, err
	}
	claimed := make(map[string]bool)
	for _, it := range items {
		if it.State == library.MirrorStateEvicted {
			continue
		}
		if it.MirrorRoot != "" && filepath.Clean(it.MirrorRoot) != cleanRoot {
			continue
		}
		cleanLocal := filepath.Clean(it.LocalPath)
		if diskCID, ok := diskByPath[cleanLocal]; ok {
			claimed[cleanLocal] = true
			if verifyHashes && strings.HasPrefix(it.ContentID, "sha256:") && diskCID != it.ContentID {
				res.Corrupt++
			} else {
				res.Verified++
			}
			continue
		}
		if verifyHashes && len(diskByContent[it.ContentID]) > 0 {
			reattached := false
			for _, candidate := range diskByContent[it.ContentID] {
				if !claimed[candidate] {
					claimed[candidate] = true
					reattached = true
					res.Reattached++
					break
				}
			}
			if reattached {
				continue
			}
		}
		res.Missing++
	}
	for absPath := range diskByPath {
		if !claimed[absPath] {
			if rel, rErr := filepath.Rel(cleanRoot, absPath); rErr == nil {
				res.Orphans = append(res.Orphans, filepath.ToSlash(rel))
			}
		}
	}
	sort.Strings(res.Orphans)
	res.OrphanCount = len(res.Orphans)
	return res, nil
}

func (r *Router) handleLibraryMirrorEvict(ctx context.Context, reqJSON []byte) []byte {
	if r.mirrorMgr == nil || r.mirrorStore == nil {
		return EncodeErrorCode("internal", errors.New("Library mirror is not initialized."))
	}
	var req libraryMirrorEvictRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.mirror.evict request."))
		}
	}

	active := r.activeMirrorContentIDs()
	skippedPlaying := 0
	if len(active) > 0 {
		if evictable, err := r.mirrorStore.ListEvictableLRU(ctx); err == nil {
			for _, it := range evictable {
				if active[strings.ToLower(strings.TrimSpace(it.ContentID))] {
					skippedPlaying++
				}
			}
		}
	}

	res, err := r.mirrorMgr.Evict(ctx, r.offlineStore, req.EvictAllCache, active)
	if err != nil {
		return EncodeErrorCode("mirror_evict_failed", fmt.Errorf("Mirror eviction failed: %v", err))
	}
	stats, _ := r.mirrorMgr.Stats(ctx)

	_ = r.Emit("library.mirror.updated", map[string]any{
		"action":          "evict",
		"evicted_items":   res.EvictedItems,
		"reclaimed_bytes": res.ReclaimedBytes,
	})
	_ = r.Emit("offline.updated", map[string]any{"action": "mirror_evict", "evicted_items": res.EvictedItems})
	_ = r.Emit("library.availability.updated", map[string]any{"reason": "mirror_evict"})

	return EncodeOK(map[string]any{
		"evicted_items":        res.EvictedItems,
		"reclaimed_bytes":      res.ReclaimedBytes,
		"remaining_bytes":      res.RemainingBytes,
		"skipped_playing":      skippedPlaying,
		"protected_deliberate": stats.DeliberateItems,
		"stats":                stats,
	})
}

func (r *Router) handleLibraryMirrorItems(ctx context.Context, reqJSON []byte) []byte {
	if r.mirrorStore == nil {
		return EncodeErrorCode("internal", errors.New("Library mirror is not initialized."))
	}
	var req libraryMirrorItemsRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid library.mirror.items request."))
		}
	}
	items, err := r.mirrorStore.ListItems(ctx, req.State, req.PinKind)
	if err != nil {
		return EncodeErrorCode("store_error", fmt.Errorf("Could not list mirror items: %v", err))
	}
	total := len(items)
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	limit := req.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if offset >= total {
		items = []library.MirrorItem{}
	} else {
		end := offset + limit
		if end > total {
			end = total
		}
		items = items[offset:end]
	}
	return EncodeOK(map[string]any{
		"items": items,
		"total": total,
	})
}

func verifyMirrorFileOnDisk(ctx context.Context, path, expectedContentID string, expectedSize int64) (int64, string) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return 0, library.MirrorStateMissing
	}
	if expectedSize > 0 && info.Size() != expectedSize {
		return info.Size(), library.MirrorStateCorrupt
	}
	cid := strings.ToLower(strings.TrimSpace(expectedContentID))
	if strings.HasPrefix(cid, "sha256:") {
		sz, hexSum, hErr := hashMirrorLocalFile(ctx, path)
		if hErr != nil {
			return info.Size(), library.MirrorStateMissing
		}
		if "sha256:"+hexSum != cid {
			return sz, library.MirrorStateCorrupt
		}
		return sz, library.MirrorStatePresent
	}
	return info.Size(), library.MirrorStatePresent
}

func hashMirrorLocalFile(ctx context.Context, path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var total int64
	for {
		if ctx != nil && ctx.Err() != nil {
			return total, "", ctx.Err()
		}
		n, rErr := f.Read(buf)
		if n > 0 {
			total += int64(n)
			_, _ = hasher.Write(buf[:n])
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return total, "", rErr
		}
	}
	return total, hex.EncodeToString(hasher.Sum(nil)), nil
}
