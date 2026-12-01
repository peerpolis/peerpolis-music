//go:build windows

package daemon

import "os"

func currentUID() int {
	return -1
}

func isOwnedByUID(_ os.FileInfo, _ int) bool {
	return true
}
