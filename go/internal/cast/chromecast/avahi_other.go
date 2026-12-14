//go:build !linux

package chromecast

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

var errAvahiUnsupported = errors.New("avahi D-Bus discovery is only available on Linux")

type noopAvahiBrowser struct{}

func newAvahiBrowser(_ *slog.Logger, _ func() time.Time, _ func(rawAnnouncement), _ func(string)) avahiRunner {
	return noopAvahiBrowser{}
}

func (noopAvahiBrowser) Start(context.Context) error { return errAvahiUnsupported }
func (noopAvahiBrowser) Close()                      {}
