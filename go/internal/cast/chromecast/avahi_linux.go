//go:build linux

package chromecast

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	avahiDest         = "org.freedesktop.Avahi"
	avahiServerPath   = dbus.ObjectPath("/")
	avahiServerIface  = "org.freedesktop.Avahi.Server"
	avahiBrowserIface = "org.freedesktop.Avahi.ServiceBrowser"
	avahiIFUnspec     = int32(-1)
	avahiProtoUnspec  = int32(-1)
	avahiDomain       = "local"
	avahiCallTimeout  = 3 * time.Second
	avahiDefaultAge   = 30 * time.Minute
)

// avahiBrowser listens to org.freedesktop.Avahi.ServiceBrowser over the Linux
// system D-Bus using pure-Go godbus/dbus/v5 (zero CGo).
type avahiBrowser struct {
	logger   *slog.Logger
	now      func() time.Time
	onRecord func(rawAnnouncement)
	onRemove func(sourceKey string)

	mu          sync.Mutex
	running     bool
	conn        *dbus.Conn
	browserPath dbus.ObjectPath
	sigCh       chan *dbus.Signal
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

func newAvahiBrowser(logger *slog.Logger, now func() time.Time, onRecord func(rawAnnouncement), onRemove func(string)) avahiRunner {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &avahiBrowser{
		logger:   logger,
		now:      now,
		onRecord: onRecord,
		onRemove: onRemove,
	}
}

func (a *avahiBrowser) Start(ctx context.Context) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()

	conn, err := dbus.SystemBusPrivate()
	if err != nil {
		a.logger.Debug("chromecast avahi: system D-Bus unavailable; using pure-Go mDNS only", "err", err)
		return fmt.Errorf("avahi system bus: %w", err)
	}
	cleanupConn := func() {
		_ = conn.Close()
	}
	if err := conn.Auth(nil); err != nil {
		cleanupConn()
		a.logger.Debug("chromecast avahi: D-Bus auth failed; using pure-Go mDNS only", "err", err)
		return fmt.Errorf("avahi dbus auth: %w", err)
	}
	if err := conn.Hello(); err != nil {
		cleanupConn()
		a.logger.Debug("chromecast avahi: D-Bus hello failed; using pure-Go mDNS only", "err", err)
		return fmt.Errorf("avahi dbus hello: %w", err)
	}

	// Subscribe to ServiceBrowser signals BEFORE calling ServiceBrowserNew so
	// immediately-emitted cached ItemNew signals are never lost.
	if err := conn.AddMatchSignal(
		dbus.WithMatchInterface(avahiBrowserIface),
	); err != nil {
		cleanupConn()
		a.logger.Debug("chromecast avahi: signal match failed; using pure-Go mDNS only", "err", err)
		return fmt.Errorf("avahi match signal: %w", err)
	}
	sigCh := make(chan *dbus.Signal, 128)
	conn.Signal(sigCh)

	callCtx, callCancel := context.WithTimeout(ctx, avahiCallTimeout)
	defer callCancel()

	var browserPath dbus.ObjectPath
	server := conn.Object(avahiDest, avahiServerPath)
	err = server.CallWithContext(
		callCtx,
		avahiServerIface+".ServiceBrowserNew",
		0,
		avahiIFUnspec,
		avahiProtoUnspec,
		serviceName,
		avahiDomain,
		uint32(0),
	).Store(&browserPath)
	if err != nil {
		conn.RemoveSignal(sigCh)
		cleanupConn()
		a.logger.Debug("chromecast avahi: ServiceBrowserNew failed; using pure-Go mDNS only", "err", err)
		return fmt.Errorf("avahi ServiceBrowserNew: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.running = true
	a.conn = conn
	a.browserPath = browserPath
	a.sigCh = sigCh
	a.cancel = cancel
	a.mu.Unlock()

	a.wg.Add(1)
	go a.eventLoop(runCtx, conn, browserPath, sigCh)
	return nil
}

func (a *avahiBrowser) eventLoop(ctx context.Context, conn *dbus.Conn, browserPath dbus.ObjectPath, sigCh chan *dbus.Signal) {
	defer a.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case sig, ok := <-sigCh:
			if !ok {
				return
			}
			if sig == nil || sig.Path != browserPath {
				continue
			}
			switch sig.Name {
			case avahiBrowserIface + ".ItemNew":
				a.handleItemNew(ctx, conn, sig.Body)
			case avahiBrowserIface + ".ItemRemove":
				a.handleItemRemove(sig.Body)
			}
		}
	}
}

func (a *avahiBrowser) handleItemNew(ctx context.Context, conn *dbus.Conn, body []any) {
	iface, proto, name, svcType, domain, ok := parseAvahiItemSignal(body)
	if !ok {
		return
	}
	resolveCtx, cancel := context.WithTimeout(ctx, avahiCallTimeout)
	defer cancel()

	var (
		rIface   int32
		rProto   int32
		rName    string
		rType    string
		rDomain  string
		rHost    string
		rAProto  int32
		rAddress string
		rPort    uint16
		rTXT     [][]byte
		rFlags   uint32
	)
	server := conn.Object(avahiDest, avahiServerPath)
	err := server.CallWithContext(
		resolveCtx,
		avahiServerIface+".ResolveService",
		0,
		iface,
		proto,
		name,
		svcType,
		domain,
		proto,
		uint32(0),
	).Store(&rIface, &rProto, &rName, &rType, &rDomain, &rHost, &rAProto, &rAddress, &rPort, &rTXT, &rFlags)
	if err != nil {
		a.logger.Debug("chromecast avahi: ResolveService failed", "name", name, "proto", proto, "err", err)
		return
	}

	ann, ok := announcementFromAvahiResolved(rIface, rProto, rName, rAddress, int(rPort), rTXT, a.now())
	if !ok {
		return
	}
	if a.onRecord != nil {
		a.onRecord(ann)
	}
}

func (a *avahiBrowser) handleItemRemove(body []any) {
	iface, proto, name, _, _, ok := parseAvahiItemSignal(body)
	if !ok {
		return
	}
	if a.onRemove != nil {
		a.onRemove(avahiSourceKey(iface, proto, name))
	}
}

func (a *avahiBrowser) Close() {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return
	}
	a.running = false
	cancel := a.cancel
	conn := a.conn
	browserPath := a.browserPath
	sigCh := a.sigCh
	a.cancel = nil
	a.conn = nil
	a.browserPath = ""
	a.sigCh = nil
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		if browserPath != "" {
			freeCtx, freeCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = conn.Object(avahiDest, browserPath).CallWithContext(freeCtx, avahiBrowserIface+".Free", 0).Err
			freeCancel()
		}
		if sigCh != nil {
			conn.RemoveSignal(sigCh)
		}
		_ = conn.Close()
	}
	a.wg.Wait()
}

func parseAvahiItemSignal(body []any) (iface int32, proto int32, name, svcType, domain string, ok bool) {
	if len(body) < 5 {
		return 0, 0, "", "", "", false
	}
	iface, ok1 := body[0].(int32)
	proto, ok2 := body[1].(int32)
	name, ok3 := body[2].(string)
	svcType, ok4 := body[3].(string)
	domain, ok5 := body[4].(string)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return 0, 0, "", "", "", false
	}
	return iface, proto, name, svcType, domain, true
}

func avahiSourceKey(iface, proto int32, name string) string {
	return fmt.Sprintf("avahi|%d|%d|%s", iface, proto, strings.ToLower(strings.TrimSpace(name)))
}

func announcementFromAvahiResolved(iface, proto int32, name, address string, port int, rawTXT [][]byte, now time.Time) (rawAnnouncement, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil {
		return rawAnnouncement{}, false
	}
	addr = addr.Unmap()
	var ipv4List, ipv6List []netip.Addr
	if addr.Is4() {
		ipv4List = []netip.Addr{addr}
	} else if addr.Is6() {
		ipv6List = []netip.Addr{addr}
	} else {
		return rawAnnouncement{}, false
	}
	return rawAnnouncement{
		SourceKey:     avahiSourceKey(iface, proto, name),
		InstanceLabel: boundText(name),
		TXT:           parseAvahiTXT(rawTXT),
		Port:          port,
		IPv4:          ipv4List,
		IPv6:          ipv6List,
		LastSeen:      now,
		MaxAge:        avahiDefaultAge,
	}, true
}
