//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

func currentUID() int {
	return os.Getuid()
}

func isOwnedByUID(info os.FileInfo, uid int) bool {
	if uid < 0 || info == nil {
		return true
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	return int(st.Uid) == uid
}
