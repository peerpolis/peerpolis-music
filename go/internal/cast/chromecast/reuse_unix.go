//go:build unix

package chromecast

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// reuseSocketControl enables SO_REUSEADDR and best-effort SO_REUSEPORT so the
// mDNS listener on UDP :5353 coexists cleanly with avahi-daemon and other
// system mDNS responders.
func reuseSocketControl(_, _ string, c syscall.RawConn) error {
	var setErr error
	if err := c.Control(func(fd uintptr) {
		if err := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
			setErr = err
			return
		}
		_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
	}); err != nil {
		return err
	}
	return setErr
}
