//go:build !windows

package library

import "syscall"

// DiskSpace reports free and total bytes for the filesystem holding path.
// ok is false when the platform/filesystem does not support the query.
func DiskSpace(path string) (free, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bsize := uint64(st.Bsize)
	return uint64(st.Bavail) * bsize, uint64(st.Blocks) * bsize, true
}
