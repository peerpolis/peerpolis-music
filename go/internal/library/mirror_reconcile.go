package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MirrorReconcileOptions configures one local library mirror reconciliation pass.
type MirrorReconcileOptions struct {
	MirrorDir    string
	Resolver     OfflineLibraryPinner
	OfflineStore *OfflinePinStore
}

// MirrorReconcileResult summarizes the outcome of offline walk + optional online daemon sync.
type MirrorReconcileResult struct {
	Verified           int      `json:"verified"`
	Reattached         int      `json:"reattached"`
	Missing            int      `json:"missing"`
	Corrupt            int      `json:"corrupt"`
	Orphans            []string `json:"orphans,omitempty"`
	OrphanCount        int      `json:"orphan_count"`
	RenamedFromDaemon  int      `json:"renamed_from_daemon"`
	DaemonMissing      []string `json:"daemon_missing,omitempty"`
	DaemonMissingCount int      `json:"daemon_missing_count"`
}

type mirrorDiskFile struct {
	absPath   string
	relPath   string
	size      int64
	contentID string
}

// Reconcile verifies the local library mirror against disk (re-attaching locally moved
// files by SHA-256, marking missing/corrupt items truthfully without deleting SQLite rows,
// reporting orphans, and updating matching offline_pins) and, when opts.Resolver is provided,
// syncs canonical rel_path renames and daemon-missing reports with the remote daemon.
func (m *MirrorManager) Reconcile(ctx context.Context, opts MirrorReconcileOptions) (MirrorReconcileResult, error) {
	ctx = defaultCtx(ctx)
	if m == nil || m.store == nil {
		return MirrorReconcileResult{}, errors.New("mirror manager is not initialized")
	}

	mirrorRoot := strings.TrimSpace(opts.MirrorDir)
	if mirrorRoot == "" {
		mirrorRoot = m.MirrorDir()
	}
	if err := ValidateMirrorDirPath(mirrorRoot); err != nil {
		return MirrorReconcileResult{}, fmt.Errorf("%w: %v", ErrMirrorUnsafePath, err)
	}
	mirrorRoot = filepath.Clean(mirrorRoot)

	offlineStore := opts.OfflineStore
	if offlineStore == nil {
		offlineStore = m.offlineStore
	}

	var res MirrorReconcileResult
	if err := m.reconcileOfflinePhase(ctx, mirrorRoot, offlineStore, &res); err != nil {
		return res, err
	}

	if opts.Resolver != nil {
		if err := m.reconcileOnlinePhase(ctx, mirrorRoot, opts.Resolver, offlineStore, &res); err != nil {
			return res, err
		}
	}
	return res, nil
}

func (m *MirrorManager) reconcileOfflinePhase(
	ctx context.Context,
	mirrorRoot string,
	offlineStore *OfflinePinStore,
	res *MirrorReconcileResult,
) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	diskByPath := make(map[string]mirrorDiskFile)
	diskByContent := make(map[string][]mirrorDiskFile)

	info, statErr := os.Lstat(mirrorRoot)
	rootExists := false
	switch {
	case statErr == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: mirror root is a symlink", ErrMirrorUnsafePath)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: mirror root is not a directory", ErrMirrorUnsafePath)
		}
		rootExists = true
	case errors.Is(statErr, os.ErrNotExist):
		rootExists = false
	default:
		return fmt.Errorf("stat mirror root: %w", statErr)
	}

	if rootExists {
		walkErr := filepath.WalkDir(mirrorRoot, func(p string, d fs.DirEntry, err error) error {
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
				if p != mirrorRoot && (base == ".mirror-staging" || strings.HasPrefix(base, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if strings.HasPrefix(base, ".") || strings.HasSuffix(strings.ToLower(base), ".tmp") {
				return nil
			}

			relOS, rErr := filepath.Rel(mirrorRoot, p)
			if rErr != nil {
				return nil
			}
			relSlash := filepath.ToSlash(relOS)
			size, shaHex, hErr := hashMirrorFile(ctx, p)
			if hErr != nil {
				return hErr
			}
			cleanAbs := filepath.Clean(p)
			df := mirrorDiskFile{
				absPath:   cleanAbs,
				relPath:   relSlash,
				size:      size,
				contentID: "sha256:" + shaHex,
			}
			diskByPath[cleanAbs] = df
			diskByContent[df.contentID] = append(diskByContent[df.contentID], df)
			return nil
		})
		if walkErr != nil {
			return fmt.Errorf("walk mirror root: %w", walkErr)
		}
	}

	items, err := m.store.ListItems(ctx, "", "")
	if err != nil {
		return err
	}

	claimedPaths := make(map[string]bool)
	for _, it := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if it.State == MirrorStateEvicted {
			continue
		}
		if it.MirrorRoot != "" && filepath.Clean(it.MirrorRoot) != mirrorRoot {
			continue
		}

		cleanLocal := filepath.Clean(it.LocalPath)
		if df, ok := diskByPath[cleanLocal]; ok {
			claimedPaths[df.absPath] = true
			sizeMismatch := it.SizeBytes > 0 && df.size != it.SizeBytes
			hashMismatch := strings.HasPrefix(it.ContentID, "sha256:") && df.contentID != it.ContentID
			if sizeMismatch || hashMismatch {
				if err := m.store.SetItemState(ctx, it.ContentID, MirrorStateCorrupt); err != nil {
					return err
				}
				if offlineStore != nil {
					_ = offlineStore.SyncMirrorContentLocation(ctx, it.ContentID, it.RelPath, mirrorRoot, df.absPath, "missing")
				}
				res.Corrupt++
				continue
			}

			if it.State != MirrorStatePresent {
				if err := m.store.UpdateItemLocation(ctx, it.ContentID, it.RelPath, mirrorRoot, df.absPath, MirrorStatePresent, df.size); err != nil {
					return err
				}
			} else {
				if err := m.store.SetItemState(ctx, it.ContentID, MirrorStatePresent); err != nil {
					return err
				}
			}
			if offlineStore != nil {
				_ = offlineStore.SyncMirrorContentLocation(ctx, it.ContentID, it.RelPath, mirrorRoot, df.absPath, "present")
			}
			res.Verified++
			continue
		}

		// File not at recorded LocalPath: look for a moved copy with matching SHA-256 digest.
		if moved, ok := findUnclaimedDigestMatch(diskByContent[it.ContentID], claimedPaths, it.SizeBytes); ok {
			claimedPaths[moved.absPath] = true
			if err := m.store.UpdateItemLocation(ctx, it.ContentID, moved.relPath, mirrorRoot, moved.absPath, MirrorStatePresent, moved.size); err != nil {
				return err
			}
			if offlineStore != nil {
				_ = offlineStore.SyncMirrorContentLocation(ctx, it.ContentID, moved.relPath, mirrorRoot, moved.absPath, "present")
			}
			res.Reattached++
			continue
		}

		// Not found anywhere inside mirrorRoot: mark missing truthfully without deleting SQLite rows.
		if err := m.store.SetItemState(ctx, it.ContentID, MirrorStateMissing); err != nil {
			return err
		}
		if offlineStore != nil {
			_ = offlineStore.SyncMirrorContentLocation(ctx, it.ContentID, it.RelPath, mirrorRoot, it.LocalPath, "missing")
		}
		res.Missing++
	}

	for absPath, df := range diskByPath {
		if !claimedPaths[absPath] {
			res.Orphans = append(res.Orphans, df.relPath)
		}
	}
	sort.Strings(res.Orphans)
	res.OrphanCount = len(res.Orphans)
	return nil
}

func (m *MirrorManager) reconcileOnlinePhase(
	ctx context.Context,
	mirrorRoot string,
	resolver OfflineLibraryPinner,
	offlineStore *OfflinePinStore,
	res *MirrorReconcileResult,
) error {
	presentItems, err := m.store.ListItems(ctx, MirrorStatePresent, "")
	if err != nil {
		return err
	}
	sort.Slice(presentItems, func(i, j int) bool {
		return presentItems[i].ContentID < presentItems[j].ContentID
	})

	for _, it := range presentItems {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if it.MirrorRoot != "" && filepath.Clean(it.MirrorRoot) != mirrorRoot {
			continue
		}
		dItem, rErr := resolver.ResolveOfflineLibraryItem(ctx, it.ContentID)
		if rErr != nil {
			if errors.Is(rErr, ErrOfflineLibraryUnavailable) {
				break
			}
			continue
		}
		if dItem == nil || strings.EqualFold(strings.TrimSpace(dItem.State), "missing") {
			// Report daemon missing without deleting the local mirror file.
			res.DaemonMissing = append(res.DaemonMissing, it.ContentID)
			continue
		}
		if strings.TrimSpace(dItem.RelPath) == "" {
			continue
		}
		newRel, sErr := SanitizeMirrorRelPath(dItem.RelPath)
		if sErr != nil || newRel == it.RelPath {
			continue
		}

		m.opMu.Lock()
		renamed, moveErr := m.renameMirrorItemLocked(ctx, mirrorRoot, it, newRel, offlineStore)
		m.opMu.Unlock()
		if moveErr != nil {
			return moveErr
		}
		if renamed {
			res.RenamedFromDaemon++
		}
	}

	sort.Strings(res.DaemonMissing)
	res.DaemonMissingCount = len(res.DaemonMissing)
	return nil
}

func (m *MirrorManager) renameMirrorItemLocked(
	ctx context.Context,
	mirrorRoot string,
	it MirrorItem,
	newRel string,
	offlineStore *OfflinePinStore,
) (bool, error) {
	current, found, err := m.store.GetItem(ctx, it.ContentID)
	if err != nil || !found || current == nil || current.State != MirrorStatePresent {
		return false, err
	}
	if !isPathWithinDir(mirrorRoot, current.LocalPath) {
		return false, nil
	}
	info, statErr := os.Lstat(current.LocalPath)
	if statErr != nil || !info.Mode().IsRegular() {
		return false, nil
	}

	destRel, destPath, err := m.resolveSafeDestPathLocked(ctx, mirrorRoot, newRel, current.ContentID)
	if err != nil {
		return false, err
	}
	if filepath.Clean(destPath) == filepath.Clean(current.LocalPath) {
		return false, nil
	}
	if err := os.Rename(current.LocalPath, destPath); err != nil {
		return false, fmt.Errorf("rename mirror file to %q: %w", destPath, err)
	}
	pruneEmptyMirrorDirs(mirrorRoot, filepath.Dir(current.LocalPath))

	if err := m.store.UpdateItemLocation(ctx, current.ContentID, destRel, mirrorRoot, destPath, MirrorStatePresent, info.Size()); err != nil {
		return false, err
	}
	if offlineStore != nil {
		_ = offlineStore.SyncMirrorContentLocation(ctx, current.ContentID, destRel, mirrorRoot, destPath, "present")
	}
	return true, nil
}

func findUnclaimedDigestMatch(candidates []mirrorDiskFile, claimed map[string]bool, expectedSize int64) (mirrorDiskFile, bool) {
	if len(candidates) == 0 {
		return mirrorDiskFile{}, false
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].absPath < candidates[j].absPath
	})
	for _, c := range candidates {
		if claimed[c.absPath] {
			continue
		}
		if expectedSize > 0 && c.size != expectedSize {
			continue
		}
		return c, true
	}
	return mirrorDiskFile{}, false
}

func hashMirrorFile(ctx context.Context, path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", fmt.Errorf("open mirror file %q: %w", path, err)
	}
	defer f.Close()

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, "", err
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
			return total, "", fmt.Errorf("read mirror file %q: %w", path, rErr)
		}
	}
	return total, hex.EncodeToString(hasher.Sum(nil)), nil
}
