//go:build !unix

package chromecast

import "syscall"

func reuseSocketControl(_, _ string, _ syscall.RawConn) error {
	return nil
}
