package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// UI Milestone 27.1: safe retirement of the client-owned legacy offline root.
//
// The legacy folder is only ever removed when it is provably empty of user
// data: no regular files, symlinks, FIFOs, sockets or devices, hidden or not.
// Only empty directories are unlinked (deepest first), so a file that appears
// during removal makes the operation fail closed instead of being deleted.
const legacyRootInspectLimit = 5000

var (
	ErrLegacyRootNotEmpty = errors.New("legacy root contains non-directory entries")
	ErrLegacyRootSymlink  = errors.New("legacy root is a symbolic link")
	ErrLegacyRootNotDir   = errors.New("legacy root is not a directory")
)

// LegacyRootStatus is the read-only projection used by Settings.
type LegacyRootStatus struct {
	Path      string
	Exists    bool
	IsDir     bool
	IsSymlink bool
	Empty     bool
	FileCount int
	DirCount  int
	Truncated bool
	Error     string
}

// LegacyRootRemoval summarizes one empty-tree removal.
type LegacyRootRemoval struct {
	RemovedDirs int
	RootRemoved bool
}

// InspectLegacyRoot probes path with Lstat + WalkDir. It never follows
// symlinks and fails closed on walk errors or an oversized tree.
func InspectLegacyRoot(path string) LegacyRootStatus {
	st := LegacyRootStatus{}
	raw := strings.TrimSpace(path)
	if raw == "" {
		return st
	}
	clean := filepath.Clean(raw)
	st.Path = clean
	info, err := os.Lstat(clean)
	if errors.Is(err, os.ErrNotExist) {
		return st
	}
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Exists = true
	if info.Mode()&os.ModeSymlink != 0 {
		st.IsSymlink = true
		return st
	}
	if !info.IsDir() {
		st.IsDir = false
		return st
	}
	st.IsDir = true
	visited := 0
	walkErr := filepath.WalkDir(clean, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		visited++
		if visited > legacyRootInspectLimit {
			st.Truncated = true
			return fs.SkipAll
		}
		if d.IsDir() {
			if p != clean {
				st.DirCount++
			}
			return nil
		}
		st.FileCount++
		return nil
	})
	if walkErr != nil {
		st.Error = walkErr.Error()
	}
	st.Empty = st.FileCount == 0 && !st.Truncated && st.Error == ""
	return st
}

// RemoveEmptyLegacyRoot unlinks the empty directory tree at path, deepest
// first, and the root last. It never unlinks a non-directory entry and never
// follows symlinks. Absent paths are a no-op.
func RemoveEmptyLegacyRoot(path string) (LegacyRootRemoval, error) {
	var out LegacyRootRemoval
	st := InspectLegacyRoot(path)
	if !st.Exists {
		return out, nil
	}
	if st.IsSymlink {
		return out, ErrLegacyRootSymlink
	}
	if !st.IsDir {
		return out, ErrLegacyRootNotDir
	}
	if !st.Empty {
		return out, ErrLegacyRootNotEmpty
	}
	var dirs []string
	if err := filepath.WalkDir(st.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	}); err != nil {
		return out, err
	}
	sort.SliceStable(dirs, func(i, j int) bool {
		return legacyPathDepth(dirs[i]) > legacyPathDepth(dirs[j])
	})
	for _, dir := range dirs {
		if err := os.Remove(dir); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			// A file that appeared mid-removal makes os.Remove fail with
			// ENOTEMPTY; stop and report instead of deleting anything.
			return out, err
		}
		out.RemovedDirs++
	}
	if st.Exists {
		out.RootRemoved = true
	}
	return out, nil
}

func legacyPathDepth(path string) int {
	return strings.Count(filepath.Clean(path), string(filepath.Separator))
}
