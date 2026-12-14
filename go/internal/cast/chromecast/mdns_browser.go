package chromecast

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const (
	googlecastServiceFQDN = "_googlecast._tcp.local."
	mdnsPort              = 5353
	mdnsIPv4Multicast     = "224.0.0.251"
	mdnsIPv6Multicast     = "ff02::fb"
	mdnsQUFlag            = 0x8000
	mdnsCacheFlushFlag    = 0x8000
	mdnsFollowUpCooldown  = time.Second
	mdnsRefreshInterval   = 60 * time.Second
	mdnsMaxPacketBytes    = 65535
)

var defaultBurstDelays = []time.Duration{
	0,
	300 * time.Millisecond,
	1000 * time.Millisecond,
}

// mdnsPacket is one incoming UDP mDNS payload.
type mdnsPacket struct {
	Payload []byte
	From    netip.Addr
	IPv6    bool
}

// mdnsTransport abstracts UDP multicast/unicast socket I/O so tests can drive
// the RFC 6762 state machine deterministically without touching the real LAN.
type mdnsTransport interface {
	Start(ctx context.Context, onPacket func(mdnsPacket)) error
	SendQuery(payload []byte, unicast bool) error
	Close() error
}

// udpSocketOps allows unit tests to simulate IPv6 bind/join failures while
// exercising the real udpMDNSTransport isolation logic.
type udpSocketOps struct {
	listenPacket func(ctx context.Context, cfg *net.ListenConfig, network, addr string) (net.PacketConn, error)
	interfaces   func() ([]net.Interface, error)
	setupIPv4    func(pc net.PacketConn, ifaces []net.Interface, group net.Addr) (*ipv4.PacketConn, []net.Interface, error)
	setupIPv6    func(pc net.PacketConn, ifaces []net.Interface, group net.Addr) (*ipv6.PacketConn, []net.Interface, error)
}

func defaultUDPSocketOps() udpSocketOps {
	return udpSocketOps{
		listenPacket: func(ctx context.Context, cfg *net.ListenConfig, network, addr string) (net.PacketConn, error) {
			if cfg == nil {
				cfg = &net.ListenConfig{}
			}
			return cfg.ListenPacket(ctx, network, addr)
		},
		interfaces: net.Interfaces,
		setupIPv4: func(pc net.PacketConn, ifaces []net.Interface, group net.Addr) (*ipv4.PacketConn, []net.Interface, error) {
			p4 := ipv4.NewPacketConn(pc)
			joined := make([]net.Interface, 0, len(ifaces))
			var lastErr error
			for _, iface := range ifaces {
				if err := p4.JoinGroup(&iface, group); err != nil {
					lastErr = err
					continue
				}
				joined = append(joined, iface)
			}
			if len(joined) == 0 {
				if err := p4.JoinGroup(nil, group); err != nil {
					if lastErr != nil {
						return nil, nil, lastErr
					}
					return nil, nil, err
				}
			}
			_ = p4.SetMulticastLoopback(true)
			_ = p4.SetMulticastTTL(255)
			return p4, filterNamedInterfaces(joined), nil
		},
		setupIPv6: func(pc net.PacketConn, ifaces []net.Interface, group net.Addr) (*ipv6.PacketConn, []net.Interface, error) {
			p6 := ipv6.NewPacketConn(pc)
			joined := make([]net.Interface, 0, len(ifaces))
			var lastErr error
			for _, iface := range ifaces {
				if err := p6.JoinGroup(&iface, group); err != nil {
					lastErr = err
					continue
				}
				joined = append(joined, iface)
			}
			if len(joined) == 0 {
				if err := p6.JoinGroup(nil, group); err != nil {
					if lastErr != nil {
						return nil, nil, lastErr
					}
					return nil, nil, err
				}
			}
			_ = p6.SetMulticastLoopback(true)
			_ = p6.SetMulticastHopLimit(255)
			return p6, filterNamedInterfaces(joined), nil
		},
	}
}

type udpMDNSTransport struct {
	logger *slog.Logger
	ops    udpSocketOps

	mu        sync.Mutex
	writeMu   sync.Mutex
	started   bool
	closed    bool
	v4Multi   net.PacketConn
	v4Packet  *ipv4.PacketConn
	v4Ifaces  []net.Interface
	v6Multi   net.PacketConn
	v6Packet  *ipv6.PacketConn
	v6Ifaces  []net.Interface
	v4Uni     net.PacketConn
	v6Uni     net.PacketConn
	wg        sync.WaitGroup
	stopWatch chan struct{}
}

func newUDPMDNSTransport(logger *slog.Logger, ops *udpSocketOps) *udpMDNSTransport {
	if logger == nil {
		logger = slog.Default()
	}
	resolvedOps := defaultUDPSocketOps()
	if ops != nil {
		if ops.listenPacket != nil {
			resolvedOps.listenPacket = ops.listenPacket
		}
		if ops.interfaces != nil {
			resolvedOps.interfaces = ops.interfaces
		}
		if ops.setupIPv4 != nil {
			resolvedOps.setupIPv4 = ops.setupIPv4
		}
		if ops.setupIPv6 != nil {
			resolvedOps.setupIPv6 = ops.setupIPv6
		}
	}
	return &udpMDNSTransport{
		logger: logger,
		ops:    resolvedOps,
	}
}

func (t *udpMDNSTransport) Start(ctx context.Context, onPacket func(mdnsPacket)) error {
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return nil
	}
	t.started = true
	t.closed = false
	t.stopWatch = make(chan struct{})
	t.mu.Unlock()

	ifaces, ifErr := t.ops.interfaces()
	if ifErr != nil {
		t.logger.Debug("chromecast mdns: interface enumeration failed", "err", ifErr)
	}
	mcastIfaces := eligibleMulticastInterfaces(ifaces)
	reuseCfg := &net.ListenConfig{Control: reuseSocketControl}
	plainCfg := &net.ListenConfig{}

	var (
		errs      []error
		boundAny  bool
		v4Group   = &net.UDPAddr{IP: net.ParseIP(mdnsIPv4Multicast), Port: mdnsPort}
		v6Group   = &net.UDPAddr{IP: net.ParseIP(mdnsIPv6Multicast), Port: mdnsPort}
		openConns []struct {
			conn net.PacketConn
			ipv6 bool
		}
	)

	// 1. IPv4 multicast listener (:5353) — independent of IPv6.
	if pc4, err := t.ops.listenPacket(ctx, reuseCfg, "udp4", fmt.Sprintf("0.0.0.0:%d", mdnsPort)); err != nil {
		t.logger.Debug("chromecast mdns: ipv4 multicast bind failed", "err", err)
		errs = append(errs, fmt.Errorf("ipv4 multicast bind: %w", err))
	} else {
		p4, joined, jerr := t.ops.setupIPv4(pc4, mcastIfaces, v4Group)
		if jerr != nil {
			t.logger.Debug("chromecast mdns: ipv4 multicast join failed", "err", jerr)
			_ = pc4.Close()
			errs = append(errs, fmt.Errorf("ipv4 multicast join: %w", jerr))
		} else {
			t.mu.Lock()
			t.v4Multi = pc4
			t.v4Packet = p4
			t.v4Ifaces = joined
			t.mu.Unlock()
			openConns = append(openConns, struct {
				conn net.PacketConn
				ipv6 bool
			}{conn: pc4, ipv6: false})
			boundAny = true
		}
	}

	// 2. IPv4 ephemeral unicast socket (:0) for QU unicast responses.
	if uc4, err := t.ops.listenPacket(ctx, plainCfg, "udp4", "0.0.0.0:0"); err != nil {
		t.logger.Debug("chromecast mdns: ipv4 unicast bind failed", "err", err)
		errs = append(errs, fmt.Errorf("ipv4 unicast bind: %w", err))
	} else {
		t.mu.Lock()
		t.v4Uni = uc4
		t.mu.Unlock()
		openConns = append(openConns, struct {
			conn net.PacketConn
			ipv6 bool
		}{conn: uc4, ipv6: false})
		boundAny = true
	}

	// 3. IPv6 multicast listener (:5353) — strictly isolated from IPv4.
	if pc6, err := t.ops.listenPacket(ctx, reuseCfg, "udp6", fmt.Sprintf("[::]:%d", mdnsPort)); err != nil {
		t.logger.Debug("chromecast mdns: ipv6 multicast bind failed; continuing with ipv4", "err", err)
		errs = append(errs, fmt.Errorf("ipv6 multicast bind: %w", err))
	} else {
		p6, joined, jerr := t.ops.setupIPv6(pc6, mcastIfaces, v6Group)
		if jerr != nil {
			t.logger.Debug("chromecast mdns: ipv6 multicast join failed; continuing with ipv4", "err", jerr)
			_ = pc6.Close()
			errs = append(errs, fmt.Errorf("ipv6 multicast join: %w", jerr))
		} else {
			t.mu.Lock()
			t.v6Multi = pc6
			t.v6Packet = p6
			t.v6Ifaces = joined
			t.mu.Unlock()
			openConns = append(openConns, struct {
				conn net.PacketConn
				ipv6 bool
			}{conn: pc6, ipv6: true})
			boundAny = true
		}
	}

	// 4. IPv6 ephemeral unicast socket (:0) — best-effort, never aborts IPv4.
	if uc6, err := t.ops.listenPacket(ctx, plainCfg, "udp6", "[::]:0"); err != nil {
		t.logger.Debug("chromecast mdns: ipv6 unicast bind failed; continuing", "err", err)
		errs = append(errs, fmt.Errorf("ipv6 unicast bind: %w", err))
	} else {
		t.mu.Lock()
		t.v6Uni = uc6
		t.mu.Unlock()
		openConns = append(openConns, struct {
			conn net.PacketConn
			ipv6 bool
		}{conn: uc6, ipv6: true})
		boundAny = true
	}

	if !boundAny {
		return errors.Join(errs...)
	}

	for _, entry := range openConns {
		t.wg.Add(1)
		go t.readLoop(entry.conn, entry.ipv6, onPacket)
	}

	stopWatch := t.stopWatch
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		select {
		case <-ctx.Done():
			t.closeSockets()
		case <-stopWatch:
		}
	}()
	return nil
}

func (t *udpMDNSTransport) readLoop(conn net.PacketConn, isV6 bool, onPacket func(mdnsPacket)) {
	defer t.wg.Done()
	buf := make([]byte, mdnsMaxPacketBytes)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			t.mu.Lock()
			closed := t.closed
			t.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			return
		}
		if n <= 0 || onPacket == nil {
			continue
		}
		payload := make([]byte, n)
		copy(payload, buf[:n])
		var from netip.Addr
		if udpAddr, ok := addr.(*net.UDPAddr); ok && udpAddr != nil {
			if parsed, ok := netip.AddrFromSlice(udpAddr.IP); ok {
				from = parsed.Unmap()
			}
		}
		onPacket(mdnsPacket{
			Payload: payload,
			From:    from,
			IPv6:    isV6,
		})
	}
}

func (t *udpMDNSTransport) SendQuery(payload []byte, unicast bool) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return net.ErrClosed
	}
	v4Multi, v4Packet, v4Ifaces := t.v4Multi, t.v4Packet, append([]net.Interface(nil), t.v4Ifaces...)
	v6Multi, v6Packet, v6Ifaces := t.v6Multi, t.v6Packet, append([]net.Interface(nil), t.v6Ifaces...)
	v4Uni, v6Uni := t.v4Uni, t.v6Uni
	t.mu.Unlock()

	v4Dst := &net.UDPAddr{IP: net.ParseIP(mdnsIPv4Multicast), Port: mdnsPort}
	v6Dst := &net.UDPAddr{IP: net.ParseIP(mdnsIPv6Multicast), Port: mdnsPort}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	var (
		sentAny bool
		lastErr error
	)

	sendV4Multi := func() bool {
		if v4Multi == nil {
			return false
		}
		if v4Packet == nil || len(v4Ifaces) == 0 {
			if _, err := v4Multi.WriteTo(payload, v4Dst); err != nil {
				lastErr = err
				return false
			}
			return true
		}
		ok := false
		for i := range v4Ifaces {
			iface := v4Ifaces[i]
			if err := v4Packet.SetMulticastInterface(&iface); err != nil {
				lastErr = err
				continue
			}
			if _, err := v4Packet.WriteTo(payload, nil, v4Dst); err != nil {
				lastErr = err
				continue
			}
			ok = true
		}
		return ok
	}

	sendV6Multi := func() bool {
		if v6Multi == nil {
			return false
		}
		if v6Packet == nil || len(v6Ifaces) == 0 {
			if _, err := v6Multi.WriteTo(payload, v6Dst); err != nil {
				lastErr = err
				return false
			}
			return true
		}
		ok := false
		for i := range v6Ifaces {
			iface := v6Ifaces[i]
			if err := v6Packet.SetMulticastInterface(&iface); err != nil {
				lastErr = err
				continue
			}
			if _, err := v6Packet.WriteTo(payload, nil, v6Dst); err != nil {
				lastErr = err
				continue
			}
			ok = true
		}
		return ok
	}

	if unicast {
		if v4Uni != nil {
			if _, err := v4Uni.WriteTo(payload, v4Dst); err == nil {
				sentAny = true
			} else {
				lastErr = err
			}
		} else if sendV4Multi() {
			sentAny = true
		}
		if v6Uni != nil {
			if _, err := v6Uni.WriteTo(payload, v6Dst); err == nil {
				sentAny = true
			} else {
				lastErr = err
			}
		} else if sendV6Multi() {
			sentAny = true
		}
	} else {
		if sendV4Multi() {
			sentAny = true
		} else if v4Uni != nil {
			if _, err := v4Uni.WriteTo(payload, v4Dst); err == nil {
				sentAny = true
			} else {
				lastErr = err
			}
		}
		if sendV6Multi() {
			sentAny = true
		} else if v6Uni != nil {
			if _, err := v6Uni.WriteTo(payload, v6Dst); err == nil {
				sentAny = true
			} else {
				lastErr = err
			}
		}
	}

	if !sentAny && lastErr != nil {
		return lastErr
	}
	return nil
}

func (t *udpMDNSTransport) closeSockets() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	conns := []net.PacketConn{t.v4Multi, t.v6Multi, t.v4Uni, t.v6Uni}
	t.v4Multi, t.v4Packet = nil, nil
	t.v6Multi, t.v6Packet = nil, nil
	t.v4Uni, t.v6Uni = nil, nil
	stopWatch := t.stopWatch
	t.stopWatch = nil
	t.mu.Unlock()

	if stopWatch != nil {
		close(stopWatch)
	}
	for _, c := range conns {
		if c != nil {
			_ = c.Close()
		}
	}
}

func (t *udpMDNSTransport) Close() error {
	t.closeSockets()
	t.wg.Wait()
	return nil
}

// InterfaceNames returns the sorted, deduplicated names of joined multicast
// interfaces (interface names only, never IP addresses).
func (t *udpMDNSTransport) InterfaceNames() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	seen := make(map[string]struct{}, len(t.v4Ifaces)+len(t.v6Ifaces))
	out := make([]string, 0, len(t.v4Ifaces)+len(t.v6Ifaces))
	add := func(ifaces []net.Interface) {
		for _, iface := range ifaces {
			name := strings.TrimSpace(iface.Name)
			if name == "" {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	add(t.v4Ifaces)
	add(t.v6Ifaces)
	sort.Strings(out)
	return out
}

func eligibleMulticastInterfaces(ifaces []net.Interface) []net.Interface {
	out := make([]net.Interface, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		out = append(out, iface)
	}
	return out
}

func filterNamedInterfaces(ifaces []net.Interface) []net.Interface {
	out := make([]net.Interface, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Index > 0 || iface.Name != "" {
			out = append(out, iface)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Stateful RFC 6762 mDNS Browser
// ---------------------------------------------------------------------------

type mdnsBrowserOptions struct {
	transport       mdnsTransport
	logger          *slog.Logger
	now             func() time.Time
	burstDelays     []time.Duration
	refreshInterval time.Duration
	onRecord        func(rawAnnouncement)
	onRemove        func(sourceKey string)
}

type mdnsInstance struct {
	fullName     string
	displayInst  string
	target       string
	port         int
	hasSRV       bool
	hasTXT       bool
	txt          map[string]string
	ptrExpiry    time.Time
	srvExpiry    time.Time
	txtExpiry    time.Time
	lastSeen     time.Time
	maxTTL       time.Duration
	lastFollowUp time.Time
}

type mdnsHostAddr struct {
	addr   netip.Addr
	expiry time.Time
}

type mdnsHost struct {
	ipv4         []mdnsHostAddr
	ipv6         []mdnsHostAddr
	lastFollowUp time.Time
}

type mdnsBrowser struct {
	transport       mdnsTransport
	logger          *slog.Logger
	now             func() time.Time
	burstDelays     []time.Duration
	refreshInterval time.Duration
	onRecord        func(rawAnnouncement)
	onRemove        func(sourceKey string)

	mu        sync.Mutex
	instances map[string]*mdnsInstance
	hosts     map[string]*mdnsHost
	running   bool
	cancel    context.CancelFunc
	probeCh   chan struct{}
	wg        sync.WaitGroup
}

func newMDNSBrowser(opts mdnsBrowserOptions) *mdnsBrowser {
	logger := opts.logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := opts.now
	if nowFn == nil {
		nowFn = time.Now
	}
	transport := opts.transport
	if transport == nil {
		transport = newUDPMDNSTransport(logger, nil)
	}
	delays := opts.burstDelays
	if len(delays) == 0 {
		delays = append([]time.Duration(nil), defaultBurstDelays...)
	}
	refresh := opts.refreshInterval
	if refresh <= 0 {
		refresh = mdnsRefreshInterval
	}
	return &mdnsBrowser{
		transport:       transport,
		logger:          logger,
		now:             nowFn,
		burstDelays:     delays,
		refreshInterval: refresh,
		onRecord:        opts.onRecord,
		onRemove:        opts.onRemove,
		instances:       make(map[string]*mdnsInstance),
		hosts:           make(map[string]*mdnsHost),
		probeCh:         make(chan struct{}, 1),
	}
}

// Start binds the underlying transport, listens for mDNS packets continuously,
// and triggers the initial QU+QM probe burst.
func (b *mdnsBrowser) Start(ctx context.Context) error {
	b.mu.Lock()
	if b.running {
		b.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.running = true
	b.mu.Unlock()

	if err := b.transport.Start(runCtx, b.handlePacket); err != nil {
		cancel()
		b.mu.Lock()
		b.running = false
		b.cancel = nil
		b.mu.Unlock()
		return err
	}

	b.wg.Add(1)
	go b.probeLoop(runCtx)
	return nil
}

// TriggerProbe requests an immediate QU+QM query burst on a running browser.
func (b *mdnsBrowser) TriggerProbe() {
	b.mu.Lock()
	running := b.running
	b.mu.Unlock()
	if !running {
		return
	}
	select {
	case b.probeCh <- struct{}{}:
	default:
	}
}

// Snapshot returns all currently assembled announcements in the RFC 6762 cache.
func (b *mdnsBrowser) Snapshot() []rawAnnouncement {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	out := make([]rawAnnouncement, 0, len(b.instances))
	for _, inst := range b.instances {
		if ann, ok := b.projectInstanceLocked(inst, now); ok {
			out = append(out, ann)
		}
	}
	return out
}

// Close stops the probe loop and closes all sockets cleanly.
func (b *mdnsBrowser) Close() {
	b.mu.Lock()
	cancel := b.cancel
	b.cancel = nil
	b.running = false
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	_ = b.transport.Close()
	b.wg.Wait()
}

func (b *mdnsBrowser) probeLoop(ctx context.Context) {
	defer b.wg.Done()
	b.runBurst(ctx)

	ticker := time.NewTicker(b.refreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.probeCh:
			b.runBurst(ctx)
		case <-ticker.C:
			b.sendPTRQuery(false)
		}
	}
}

func (b *mdnsBrowser) runBurst(ctx context.Context) {
	var prev time.Duration
	for idx, delay := range b.burstDelays {
		wait := delay - prev
		prev = delay
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		// First probe sets QU (unicast response bit); subsequent probes use QM.
		b.sendPTRQuery(idx == 0)
	}
}

func (b *mdnsBrowser) sendPTRQuery(unicast bool) {
	payload, err := packMDNSQuery([]dns.Question{
		{
			Name:   googlecastServiceFQDN,
			Qtype:  dns.TypePTR,
			Qclass: mdnsQueryClass(unicast),
		},
	})
	if err != nil {
		return
	}
	if err := b.transport.SendQuery(payload, unicast); err != nil && !errors.Is(err, net.ErrClosed) {
		b.logger.Debug("chromecast mdns: send PTR query failed", "unicast", unicast, "err", err)
	}
}

func (b *mdnsBrowser) handlePacket(pkt mdnsPacket) {
	if len(pkt.Payload) == 0 {
		return
	}
	var msg dns.Msg
	if err := msg.Unpack(pkt.Payload); err != nil {
		return
	}
	if !msg.Response && len(msg.Answer) == 0 && len(msg.Extra) == 0 {
		return
	}

	now := b.now()
	var (
		followUpPayloads [][]byte
		updates          []rawAnnouncement
		removals         []string
	)

	b.mu.Lock()
	touchedInstances := make(map[string]struct{})
	touchedHosts := make(map[string]struct{})
	flushedA := make(map[string]bool)
	flushedAAAA := make(map[string]bool)

	ingestRR := func(rr dns.RR) {
		if rr == nil {
			return
		}
		hdr := rr.Header()
		ttl := time.Duration(hdr.Ttl) * time.Second
		flush := hdr.Class&mdnsCacheFlushFlag != 0

		switch v := rr.(type) {
		case *dns.PTR:
			if normDNSName(hdr.Name) != googlecastServiceFQDN {
				return
			}
			instName := normDNSName(v.Ptr)
			if instName == "" {
				return
			}
			if hdr.Ttl == 0 {
				if _, exists := b.instances[instName]; exists {
					delete(b.instances, instName)
					removals = append(removals, mdnsSourceKey(instName))
				}
				return
			}
			inst := b.getOrCreateInstanceLocked(instName, now)
			if label := extractInstanceLabel(v.Ptr); label != "" {
				inst.displayInst = label
			}
			inst.ptrExpiry = now.Add(ttl)
			inst.lastSeen = now
			if ttl > inst.maxTTL {
				inst.maxTTL = ttl
			}
			touchedInstances[instName] = struct{}{}

		case *dns.SRV:
			instName := normDNSName(hdr.Name)
			if !strings.HasSuffix(instName, "."+googlecastServiceFQDN) {
				return
			}
			if hdr.Ttl == 0 {
				if inst, ok := b.instances[instName]; ok {
					inst.hasSRV = false
					inst.target = ""
				}
				return
			}
			inst := b.getOrCreateInstanceLocked(instName, now)
			if inst.displayInst == "" {
				inst.displayInst = extractInstanceLabel(hdr.Name)
			}
			inst.target = normDNSName(v.Target)
			inst.port = int(v.Port)
			inst.hasSRV = true
			inst.srvExpiry = now.Add(ttl)
			inst.lastSeen = now
			if ttl > inst.maxTTL {
				inst.maxTTL = ttl
			}
			touchedInstances[instName] = struct{}{}

		case *dns.TXT:
			instName := normDNSName(hdr.Name)
			if !strings.HasSuffix(instName, "."+googlecastServiceFQDN) {
				return
			}
			if hdr.Ttl == 0 {
				if inst, ok := b.instances[instName]; ok {
					inst.hasTXT = false
					inst.txt = nil
				}
				return
			}
			inst := b.getOrCreateInstanceLocked(instName, now)
			if inst.displayInst == "" {
				inst.displayInst = extractInstanceLabel(hdr.Name)
			}
			inst.txt = parseDNSTXT(v.Txt)
			inst.hasTXT = true
			inst.txtExpiry = now.Add(ttl)
			inst.lastSeen = now
			if ttl > inst.maxTTL {
				inst.maxTTL = ttl
			}
			touchedInstances[instName] = struct{}{}

		case *dns.A:
			hostName := normDNSName(hdr.Name)
			if hostName == "" || v.A == nil {
				return
			}
			addr, ok := netip.AddrFromSlice(v.A.To4())
			if !ok {
				return
			}
			addr = addr.Unmap()
			host := b.getOrCreateHostLocked(hostName)
			if hdr.Ttl == 0 {
				host.ipv4 = removeHostAddr(host.ipv4, addr)
				touchedHosts[hostName] = struct{}{}
				return
			}
			if flush && !flushedA[hostName] {
				host.ipv4 = nil
				flushedA[hostName] = true
			}
			host.ipv4 = upsertHostAddr(host.ipv4, addr, now.Add(ttl))
			touchedHosts[hostName] = struct{}{}

		case *dns.AAAA:
			hostName := normDNSName(hdr.Name)
			if hostName == "" || v.AAAA == nil {
				return
			}
			addr, ok := netip.AddrFromSlice(v.AAAA)
			if !ok {
				return
			}
			addr = addr.Unmap()
			host := b.getOrCreateHostLocked(hostName)
			if hdr.Ttl == 0 {
				host.ipv6 = removeHostAddr(host.ipv6, addr)
				touchedHosts[hostName] = struct{}{}
				return
			}
			if flush && !flushedAAAA[hostName] {
				host.ipv6 = nil
				flushedAAAA[hostName] = true
			}
			host.ipv6 = upsertHostAddr(host.ipv6, addr, now.Add(ttl))
			touchedHosts[hostName] = struct{}{}
		}
	}

	for _, rr := range msg.Answer {
		ingestRR(rr)
	}
	for _, rr := range msg.Extra {
		ingestRR(rr)
	}

	// Link updated host A/AAAA records back to all instances targeting them.
	for hostName := range touchedHosts {
		for instName, inst := range b.instances {
			if inst.hasSRV && inst.target == hostName {
				inst.lastSeen = now
				touchedInstances[instName] = struct{}{}
			}
		}
	}

	// Active RFC 6762 follow-up queries for incomplete records.
	for instName := range touchedInstances {
		inst, ok := b.instances[instName]
		if !ok {
			continue
		}
		if !inst.hasSRV || !inst.hasTXT {
			if inst.lastFollowUp.IsZero() || now.Sub(inst.lastFollowUp) >= mdnsFollowUpCooldown {
				inst.lastFollowUp = now
				qs := make([]dns.Question, 0, 2)
				if !inst.hasSRV {
					qs = append(qs, dns.Question{
						Name:   inst.fullName,
						Qtype:  dns.TypeSRV,
						Qclass: mdnsQueryClass(true),
					})
				}
				if !inst.hasTXT {
					qs = append(qs, dns.Question{
						Name:   inst.fullName,
						Qtype:  dns.TypeTXT,
						Qclass: mdnsQueryClass(true),
					})
				}
				if payload, err := packMDNSQuery(qs); err == nil {
					followUpPayloads = append(followUpPayloads, payload)
				}
			}
		}
		if inst.hasSRV && inst.target != "" {
			host := b.getOrCreateHostLocked(inst.target)
			if !hasFreshHostAddr(host.ipv4, now) {
				if host.lastFollowUp.IsZero() || now.Sub(host.lastFollowUp) >= mdnsFollowUpCooldown {
					host.lastFollowUp = now
					qs := []dns.Question{
						{
							Name:   inst.target,
							Qtype:  dns.TypeA,
							Qclass: mdnsQueryClass(true),
						},
						{
							Name:   inst.target,
							Qtype:  dns.TypeAAAA,
							Qclass: mdnsQueryClass(true),
						},
					}
					if payload, err := packMDNSQuery(qs); err == nil {
						followUpPayloads = append(followUpPayloads, payload)
					}
				}
			}
		}
		if ann, ok := b.projectInstanceLocked(inst, now); ok {
			updates = append(updates, ann)
		}
	}
	b.mu.Unlock()

	for _, payload := range followUpPayloads {
		if err := b.transport.SendQuery(payload, true); err != nil && !errors.Is(err, net.ErrClosed) {
			b.logger.Debug("chromecast mdns: send follow-up query failed", "err", err)
		}
	}
	if b.onRemove != nil {
		for _, key := range removals {
			b.onRemove(key)
		}
	}
	if b.onRecord != nil {
		for _, ann := range updates {
			b.onRecord(ann)
		}
	}
}

func (b *mdnsBrowser) getOrCreateInstanceLocked(instName string, now time.Time) *mdnsInstance {
	inst, ok := b.instances[instName]
	if !ok {
		inst = &mdnsInstance{
			fullName: instName,
			lastSeen: now,
		}
		b.instances[instName] = inst
	}
	return inst
}

func (b *mdnsBrowser) getOrCreateHostLocked(hostName string) *mdnsHost {
	host, ok := b.hosts[hostName]
	if !ok {
		host = &mdnsHost{}
		b.hosts[hostName] = host
	}
	return host
}

func (b *mdnsBrowser) projectInstanceLocked(inst *mdnsInstance, now time.Time) (rawAnnouncement, bool) {
	if inst == nil || !inst.hasSRV || !inst.hasTXT || inst.target == "" {
		return rawAnnouncement{}, false
	}
	host := b.hosts[inst.target]
	if host == nil {
		return rawAnnouncement{}, false
	}
	ipv4Addrs := collectHostAddrs(host.ipv4, now)
	ipv6Addrs := collectHostAddrs(host.ipv6, now)
	if len(ipv4Addrs) == 0 && len(ipv6Addrs) == 0 {
		return rawAnnouncement{}, false
	}
	txtCopy := make(map[string]string, len(inst.txt))
	for k, v := range inst.txt {
		txtCopy[k] = v
	}
	return rawAnnouncement{
		SourceKey:     mdnsSourceKey(inst.fullName),
		InstanceLabel: inst.displayInst,
		TXT:           txtCopy,
		Port:          inst.port,
		IPv4:          ipv4Addrs,
		IPv6:          ipv6Addrs,
		LastSeen:      inst.lastSeen,
		MaxAge:        inst.maxTTL,
	}, true
}

func mdnsSourceKey(instName string) string {
	return "mdns|" + instName
}

func mdnsQueryClass(unicast bool) uint16 {
	if unicast {
		return dns.ClassINET | mdnsQUFlag
	}
	return dns.ClassINET
}

func packMDNSQuery(questions []dns.Question) ([]byte, error) {
	msg := new(dns.Msg)
	msg.Question = questions
	msg.RecursionDesired = false
	return msg.Pack()
}

func normDNSName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(dns.Fqdn(name))
}

func extractInstanceLabel(full string) string {
	fqdn := dns.Fqdn(strings.TrimSpace(full))
	lower := strings.ToLower(fqdn)
	suffix := "." + googlecastServiceFQDN
	if strings.HasSuffix(lower, suffix) {
		raw := fqdn[:len(fqdn)-len(suffix)]
		return boundText(unescapeDNSText(raw))
	}
	return boundText(unescapeDNSText(strings.TrimSuffix(fqdn, ".")))
}

func upsertHostAddr(list []mdnsHostAddr, addr netip.Addr, expiry time.Time) []mdnsHostAddr {
	// Put the newest announcement first so DHCP/IP changes take effect immediately.
	out := make([]mdnsHostAddr, 0, len(list)+1)
	out = append(out, mdnsHostAddr{addr: addr, expiry: expiry})
	for _, existing := range list {
		if existing.addr == addr {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func removeHostAddr(list []mdnsHostAddr, addr netip.Addr) []mdnsHostAddr {
	out := make([]mdnsHostAddr, 0, len(list))
	for _, existing := range list {
		if existing.addr == addr {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func hasFreshHostAddr(list []mdnsHostAddr, now time.Time) bool {
	for _, item := range list {
		if item.expiry.IsZero() || item.expiry.After(now) {
			return true
		}
	}
	return false
}

func collectHostAddrs(list []mdnsHostAddr, now time.Time) []netip.Addr {
	fresh := make([]netip.Addr, 0, len(list))
	for _, item := range list {
		if item.expiry.IsZero() || item.expiry.After(now) {
			fresh = append(fresh, item.addr)
		}
	}
	if len(fresh) > 0 {
		return fresh
	}
	// If all cached A/AAAA records passed their short TTL (e.g. 120 s on Google TV),
	// keep the last known addresses so recently-seen devices remain dialable.
	fallback := make([]netip.Addr, 0, len(list))
	for _, item := range list {
		fallback = append(fallback, item.addr)
	}
	return fallback
}
