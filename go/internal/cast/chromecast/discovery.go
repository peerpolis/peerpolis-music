package chromecast

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
)

const (
	serviceName        = "_googlecast._tcp"
	serviceDomain      = "local."
	defaultBrowse      = 5 * time.Second
	minBrowseWindow    = time.Second
	maxBrowse          = 8 * time.Second
	maxDiscoveryDevice = 32
	maxTextLen         = 256
	defaultCastPort    = 8009
)

// Discoverer is the hermetic seam over mDNS. Tests inject canned devices.
type Discoverer interface {
	Browse(ctx context.Context, window time.Duration) ([]cast.Device, error)
}

// LiveDiscoverer is an optional continuous discovery extension implemented by
// the production discovery engine so castManager receives live arrivals.
type LiveDiscoverer interface {
	Discoverer
	Start(ctx context.Context, onUpdate func([]cast.Device))
	Close()
}

// avahiRunner abstracts the opportunistic Linux Avahi D-Bus browser.
type avahiRunner interface {
	Start(ctx context.Context) error
	Close()
}

// rawAnnouncement is one normalized service sighting emitted by either the
// pure-Go RFC 6762 mDNS browser or the Linux Avahi D-Bus listener.
type rawAnnouncement struct {
	SourceKey     string
	InstanceLabel string
	TXT           map[string]string
	Port          int
	IPv4          []netip.Addr
	IPv6          []netip.Addr
	LastSeen      time.Time
	MaxAge        time.Duration
}

// deviceStore merges multi-source and dual-stack Chromecast announcements keyed
// by normalized 32-hex device UDN.
type deviceStore struct {
	mu              sync.Mutex
	entries         map[string]storedAnnouncement
	seq             uint64
	localPrefixesFn func() []netip.Prefix
	nowFn           func() time.Time
}

type storedAnnouncement struct {
	seq      uint64
	udn      string
	name     string
	model    string
	port     int
	ipv4     []netip.Addr
	ipv6     []netip.Addr
	lastSeen time.Time
	maxAge   time.Duration
}

func newDeviceStore(localPrefixesFn func() []netip.Prefix, nowFn func() time.Time) *deviceStore {
	if localPrefixesFn == nil {
		localPrefixesFn = localIPv6Prefixes
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &deviceStore{
		entries:         make(map[string]storedAnnouncement),
		localPrefixesFn: localPrefixesFn,
		nowFn:           nowFn,
	}
}

// Upsert merges one announcement into the store. Even if the announcement only
// carries an unaccepted global-unicast IPv6 address, it never suppresses future
// IPv4 updates for the same device UDN.
func (s *deviceStore) Upsert(ann rawAnnouncement) bool {
	udn, ok := normalizeDeviceID(ann.TXT["id"])
	if !ok {
		return false
	}
	name := boundText(ann.TXT["fn"])
	if name == "" {
		name = boundText(ann.InstanceLabel)
	}
	if name == "" {
		name = "Chromecast"
	}
	model := boundText(ann.TXT["md"])
	port := ann.Port
	if port <= 0 || port > 65535 {
		port = defaultCastPort
	}
	lastSeen := ann.LastSeen
	if lastSeen.IsZero() {
		lastSeen = s.nowFn()
	}
	maxAge := clampMaxAge(ann.MaxAge)
	sourceKey := ann.SourceKey
	if sourceKey == "" {
		sourceKey = "udn|" + udn
	}

	ipv4Copy := make([]netip.Addr, 0, len(ann.IPv4))
	for _, a := range ann.IPv4 {
		a = a.Unmap()
		if a.IsValid() && a.Is4() {
			ipv4Copy = append(ipv4Copy, a)
		}
	}
	ipv6Copy := make([]netip.Addr, 0, len(ann.IPv6))
	for _, a := range ann.IPv6 {
		a = a.Unmap()
		if a.IsValid() && a.Is6() {
			ipv6Copy = append(ipv6Copy, a)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.entries[sourceKey] = storedAnnouncement{
		seq:      s.seq,
		udn:      udn,
		name:     name,
		model:    model,
		port:     port,
		ipv4:     ipv4Copy,
		ipv6:     ipv6Copy,
		lastSeen: lastSeen,
		maxAge:   maxAge,
	}
	return true
}

// Remove deletes one source entry (e.g. mDNS goodbye or Avahi ItemRemove).
func (s *deviceStore) Remove(sourceKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.entries[sourceKey]; !exists {
		return false
	}
	delete(s.entries, sourceKey)
	return true
}

// Snapshot merges all source entries per normalized UDN, preferring private
// IPv4 over IPv6 and updating device IP/Addr in place.
func (s *deviceStore) Snapshot() []cast.Device {
	s.mu.Lock()
	grouped := make(map[string][]storedAnnouncement, len(s.entries))
	for _, entry := range s.entries {
		grouped[entry.udn] = append(grouped[entry.udn], entry)
	}
	localPrefixesFn := s.localPrefixesFn
	s.mu.Unlock()

	localPrefixes := localPrefixesFn()
	devices := make([]cast.Device, 0, len(grouped))
	for udn, list := range grouped {
		// Freshest announcement first so IP changes replace older addresses in place.
		sort.Slice(list, func(i, j int) bool {
			return list[i].seq > list[j].seq
		})
		var (
			ipv4Candidates []netip.Addr
			ipv6Candidates []netip.Addr
			name           string
			model          string
			port           int
			lastSeen       time.Time
			maxAge         time.Duration
		)
		for _, item := range list {
			if name == "" && item.name != "" {
				name = item.name
			}
			if model == "" && item.model != "" {
				model = item.model
			}
			if port == 0 && item.port > 0 {
				port = item.port
			}
			if item.lastSeen.After(lastSeen) {
				lastSeen = item.lastSeen
			}
			if item.maxAge > maxAge {
				maxAge = item.maxAge
			}
			ipv4Candidates = append(ipv4Candidates, item.ipv4...)
			ipv6Candidates = append(ipv6Candidates, item.ipv6...)
		}
		ip, ok := pickBestLANAddr(ipv4Candidates, ipv6Candidates, localPrefixes)
		if !ok {
			continue
		}
		if name == "" {
			name = "Chromecast"
		}
		if port <= 0 || port > 65535 {
			port = defaultCastPort
		}
		devices = append(devices, cast.Device{
			Kind:     cast.KindChromecast,
			UDN:      udn,
			Addr:     net.JoinHostPort(ip.String(), strconv.Itoa(port)),
			Name:     name,
			Model:    model,
			IP:       ip.String(),
			LastSeen: lastSeen,
			MaxAge:   clampMaxAge(maxAge),
		})
	}

	sort.Slice(devices, func(i, j int) bool {
		ni := strings.ToLower(devices[i].Name)
		nj := strings.ToLower(devices[j].Name)
		if ni != nj {
			return ni < nj
		}
		return devices[i].UDN < devices[j].UDN
	})
	if len(devices) > maxDiscoveryDevice {
		devices = devices[:maxDiscoveryDevice]
	}
	return devices
}

// ---------------------------------------------------------------------------
// Composite Chromecast Discoverer (RFC 6762 mDNS + Linux Avahi D-Bus)
// ---------------------------------------------------------------------------

type mdnsOptions struct {
	logger          *slog.Logger
	transport       mdnsTransport
	avahiFactory    func(logger *slog.Logger, now func() time.Time, onRecord func(rawAnnouncement), onRemove func(string)) avahiRunner
	disableAvahi    bool
	localPrefixesFn func() []netip.Prefix
	nowFn           func() time.Time
	burstDelays     []time.Duration
	refreshInterval time.Duration
	minWindow       time.Duration
}

// DiscoveryDiagnostics is a strictly redacted read-only view of Chromecast
// discovery backends (interface names only, zero IPs/URLs/paths/device names).
type DiscoveryDiagnostics struct {
	AvahiActive       bool
	MDNSActive        bool
	ContinuousRunning bool
	Interfaces        []string
	LastErrorCode     string
}

// MDNS discovers _googlecast._tcp.local devices using a continuous pure-Go
// RFC 6762 stateful mDNS browser combined with an opportunistic Linux Avahi
// D-Bus listener. Zero value is ready for production use.
type MDNS struct {
	opts *mdnsOptions

	mu            sync.Mutex
	started       bool
	store         *deviceStore
	browser       *mdnsBrowser
	avahi         avahiRunner
	onUpdate      func([]cast.Device)
	startErr      error
	lastErrorCode string
	cancel        context.CancelFunc
}

func newMDNSWithOptions(opts mdnsOptions) *MDNS {
	cp := opts
	return &MDNS{opts: &cp}
}

func (m *MDNS) options() mdnsOptions {
	if m != nil && m.opts != nil {
		return *m.opts
	}
	return mdnsOptions{}
}

// Start begins continuous Chromecast discovery (pure-Go RFC 6762 mDNS +
// opportunistic Linux Avahi D-Bus) and invokes onUpdate whenever the merged
// device set changes.
func (m *MDNS) Start(ctx context.Context, onUpdate func([]cast.Device)) {
	opts := m.options()
	logger := opts.logger
	if logger == nil {
		logger = slog.Default()
	}

	m.mu.Lock()
	if m.started {
		if onUpdate != nil {
			m.onUpdate = onUpdate
		}
		m.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	store := newDeviceStore(opts.localPrefixesFn, opts.nowFn)
	m.store = store
	m.onUpdate = onUpdate
	m.cancel = cancel
	m.started = true
	m.startErr = nil
	m.mu.Unlock()

	notify := func() {
		m.mu.Lock()
		cb := m.onUpdate
		st := m.store
		m.mu.Unlock()
		if cb != nil && st != nil {
			cb(st.Snapshot())
		}
	}
	onRecord := func(ann rawAnnouncement) {
		if store.Upsert(ann) {
			notify()
		}
	}
	onRemove := func(key string) {
		if store.Remove(key) {
			notify()
		}
	}

	browser := newMDNSBrowser(mdnsBrowserOptions{
		transport:       opts.transport,
		logger:          logger,
		now:             opts.nowFn,
		burstDelays:     opts.burstDelays,
		refreshInterval: opts.refreshInterval,
		onRecord:        onRecord,
		onRemove:        onRemove,
	})

	var (
		startedBackends int
		errs            []error
		mdnsFailed      bool
		avahiFailed     bool
	)

	if err := browser.Start(runCtx); err != nil {
		logger.Warn("chromecast discovery: mDNS browser failed to start", "err", err)
		errs = append(errs, err)
		mdnsFailed = true
	} else {
		startedBackends++
		m.mu.Lock()
		m.browser = browser
		m.mu.Unlock()
	}

	if !opts.disableAvahi {
		factory := opts.avahiFactory
		if factory == nil {
			factory = newAvahiBrowser
		}
		av := factory(logger, opts.nowFn, onRecord, onRemove)
		if av != nil {
			if err := av.Start(runCtx); err != nil {
				logger.Debug("chromecast discovery: avahi backend unavailable", "err", err)
				errs = append(errs, err)
				avahiFailed = true
			} else {
				startedBackends++
				m.mu.Lock()
				m.avahi = av
				m.mu.Unlock()
			}
		}
	}

	m.mu.Lock()
	if startedBackends == 0 && len(errs) > 0 {
		m.startErr = errors.Join(errs...)
		m.lastErrorCode = "discovery_unavailable"
	} else if mdnsFailed {
		m.lastErrorCode = "mdns_bind_failed"
	} else if avahiFailed {
		m.lastErrorCode = "avahi_unavailable"
	} else {
		m.lastErrorCode = ""
	}
	m.mu.Unlock()
}

// Browse implements Discoverer. When the continuous browser is already running,
// it triggers a fresh probe burst and returns the merged snapshot after window.
// When called standalone without Start, it runs a bounded discovery session and
// cleans up all sockets/goroutines before returning.
func (m *MDNS) Browse(ctx context.Context, window time.Duration) ([]cast.Device, error) {
	opts := m.options()
	minWin := opts.minWindow
	if minWin <= 0 {
		minWin = minBrowseWindow
	}
	if window <= 0 {
		window = defaultBrowse
	}
	if window < minWin {
		window = minWin
	}
	if window > maxBrowse {
		window = maxBrowse
	}

	m.mu.Lock()
	alreadyStarted := m.started
	browser := m.browser
	store := m.store
	startErr := m.startErr
	m.mu.Unlock()

	if alreadyStarted {
		if startErr != nil && store != nil && len(store.Snapshot()) == 0 {
			return nil, startErr
		}
		if browser != nil {
			browser.TriggerProbe()
		}
		timer := time.NewTimer(window)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		if store == nil {
			return nil, startErr
		}
		return store.Snapshot(), nil
	}

	// Standalone one-shot Browse: own a temporary continuous instance and tear
	// it down cleanly when the window ends.
	browseCtx, cancel := context.WithTimeout(ctx, window)
	defer cancel()

	ephemeral := newMDNSWithOptions(opts)
	ephemeral.Start(browseCtx, nil)
	defer ephemeral.Close()

	ephemeral.mu.Lock()
	err := ephemeral.startErr
	ephemeralStore := ephemeral.store
	ephemeral.mu.Unlock()
	if err != nil {
		return nil, err
	}

	<-browseCtx.Done()
	if ephemeralStore == nil {
		return nil, nil
	}
	return ephemeralStore.Snapshot(), nil
}

// Snapshot returns the current merged device list without waiting.
func (m *MDNS) Snapshot() []cast.Device {
	m.mu.Lock()
	store := m.store
	m.mu.Unlock()
	if store == nil {
		return nil
	}
	return store.Snapshot()
}

// TriggerProbe triggers an immediate QU+QM query burst on the active mDNS browser.
func (m *MDNS) TriggerProbe() {
	m.mu.Lock()
	browser := m.browser
	m.mu.Unlock()
	if browser != nil {
		browser.TriggerProbe()
	}
}

// DiagnosticsSnapshot returns a strictly redacted view of discovery backend state.
func (m *MDNS) DiagnosticsSnapshot() DiscoveryDiagnostics {
	if m == nil {
		return DiscoveryDiagnostics{}
	}
	m.mu.Lock()
	started := m.started
	browser := m.browser
	avahiActive := m.avahi != nil
	mdnsActive := browser != nil
	lastErr := m.lastErrorCode
	m.mu.Unlock()

	var ifaces []string
	if browser != nil {
		if lister, ok := browser.transport.(interface{ InterfaceNames() []string }); ok {
			ifaces = lister.InterfaceNames()
		}
	}
	return DiscoveryDiagnostics{
		AvahiActive:       avahiActive,
		MDNSActive:        mdnsActive,
		ContinuousRunning: started,
		Interfaces:        ifaces,
		LastErrorCode:     lastErr,
	}
}

// Close stops both the pure-Go mDNS browser and the Avahi D-Bus listener.
func (m *MDNS) Close() {
	m.mu.Lock()
	cancel := m.cancel
	browser := m.browser
	av := m.avahi
	m.cancel = nil
	m.browser = nil
	m.avahi = nil
	m.started = false
	m.onUpdate = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if browser != nil {
		browser.Close()
	}
	if av != nil {
		av.Close()
	}
}

// ---------------------------------------------------------------------------
// Parsing, Normalization & LAN Address Filtering
// ---------------------------------------------------------------------------

// normalizeDeviceID lowercases, strips hyphens, and validates 32 hex chars.
func normalizeDeviceID(raw string) (string, bool) {
	id := strings.ToLower(strings.TrimSpace(raw))
	id = strings.ReplaceAll(id, "-", "")
	if !validDeviceID(id) {
		return "", false
	}
	return id, true
}

// validDeviceID reports whether id is the 32-hex Chromecast device id.
func validDeviceID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func clampMaxAge(maxAge time.Duration) time.Duration {
	if maxAge <= 0 || maxAge > time.Hour {
		return 30 * time.Minute
	}
	if maxAge < time.Minute {
		return time.Minute
	}
	return maxAge
}

// pickBestLANAddr strongly prefers private/LAN IPv4 addresses and falls back to
// allowed IPv6 addresses (loopback, ULA, link-local, or global-unicast inside a
// local host interface prefix).
func pickBestLANAddr(ipv4List, ipv6List []netip.Addr, localPrefixes []netip.Prefix) (netip.Addr, bool) {
	for _, raw := range ipv4List {
		addr := raw.Unmap()
		if addr.Is4() && isAllowedLANAddr(addr, localPrefixes) {
			return addr, true
		}
	}
	for _, raw := range ipv6List {
		addr := raw.Unmap()
		if addr.Is6() && isAllowedLANAddr(addr, localPrefixes) {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

// isLANAddr accepts loopback, RFC1918, ULA, link-local, and local-prefix IPv6 addresses.
func isLANAddr(addr netip.Addr) bool {
	return isAllowedLANAddr(addr, localIPv6Prefixes())
}

// isAllowedLANAddr accepts loopback, RFC1918, ULA, link-local, and (for IPv6)
// global-unicast addresses that belong to one of the host's local interface
// prefixes.
func isAllowedLANAddr(addr netip.Addr, localPrefixes []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return true
	}
	if addr.Is6() && addr.IsGlobalUnicast() {
		for _, prefix := range localPrefixes {
			if prefix.IsValid() && prefix.Addr().Is6() && prefix.Contains(addr) {
				return true
			}
		}
	}
	return false
}

// localIPv6Prefixes enumerates all local host IPv6 interface prefixes (e.g.
// ISP-delegated /64 LAN prefixes such as 2804:d51:5039:e700::/64).
func localIPv6Prefixes() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]netip.Prefix, 0, 4)
	for _, raw := range addrs {
		ipNet, ok := raw.(*net.IPNet)
		if !ok || ipNet == nil || ipNet.IP == nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if !addr.Is6() || addr.IsLoopback() || addr.IsUnspecified() {
			continue
		}
		ones, bits := ipNet.Mask.Size()
		if bits != 128 || ones <= 0 {
			continue
		}
		out = append(out, netip.PrefixFrom(addr, ones).Masked())
	}
	return out
}

// parseDNSTXT parses TXT strings returned by miekg/dns, decoding DNS
// presentation escapes (\DDD, \\, \") and bounding values to maxTextLen.
func parseDNSTXT(records []string) map[string]string {
	out := make(map[string]string, len(records))
	for _, entry := range records {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			continue
		}
		out[key] = boundText(unescapeDNSText(val))
	}
	return out
}

// parseAvahiTXT parses raw UTF-8 TXT byte slices returned by Avahi D-Bus.
// It intentionally does NOT call unescapeDNSText because Avahi already delivers
// unescaped raw UTF-8 bytes.
func parseAvahiTXT(records [][]byte) map[string]string {
	out := make(map[string]string, len(records))
	for _, raw := range records {
		entry := string(raw)
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			continue
		}
		out[key] = boundText(val)
	}
	return out
}

// txtValue returns one TXT value by key from miekg/dns strings, bounded to maxTextLen.
func txtValue(text []string, key string) string {
	return parseDNSTXT(text)[strings.ToLower(strings.TrimSpace(key))]
}

// unescapeDNSText decodes the DNS presentation escapes that miekg/dns applies
// to TXT strings (`\DDD` decimal for every non-ASCII byte, plus `\\` and `\"`).
// Without this, a UTF-8 name such as "Escritório" surfaces as "Escrit\195\179rio".
func unescapeDNSText(value string) string {
	if !strings.Contains(value, "\\") {
		return value
	}
	out := make([]byte, 0, len(value))
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || i+1 >= len(value) {
			out = append(out, value[i])
			continue
		}
		if i+3 < len(value) && isDecimalDigit(value[i+1]) && isDecimalDigit(value[i+2]) && isDecimalDigit(value[i+3]) {
			decoded := int(value[i+1]-'0')*100 + int(value[i+2]-'0')*10 + int(value[i+3]-'0')
			if decoded <= 255 {
				out = append(out, byte(decoded))
				i += 3
				continue
			}
		}
		out = append(out, value[i+1])
		i++
	}
	return string(out)
}

func isDecimalDigit(b byte) bool { return b >= '0' && b <= '9' }

func boundText(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > maxTextLen {
		value = value[:maxTextLen]
	}
	return value
}
