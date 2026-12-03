//go:build windows

package library

// DiskSpace is not implemented for Windows in this milestone; callers must
// treat ok == false as "free space unavailable" and hide the figure.
func DiskSpace(path string) (free, total uint64, ok bool) {
	return 0, 0, false
}
