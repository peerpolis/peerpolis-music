package cast

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SSDPAddress is the UPnP SSDP multicast group and port.
	SSDPAddress = "239.255.255.250:1900"
	// MediaRendererST is the device search target for AV renderers.
	MediaRendererST = "urn:schemas-upnp-org:device:MediaRenderer:1"

	maxSSDPDatagram   = 2048
	maxSSDPHeaders    = 32
	maxDiscoveryIface = 8
	maxDiscoverySize  = 32
	minDiscovery      = 500 * time.Millisecond
	maxDiscovery      = 6 * time.Second
	defaultDiscovery  = 3 * time.Second
	resendDelay       = 300 * time.Millisecond
)

// SSDPResponse is one validated M-SEARCH reply.
type SSDPResponse struct {
	Location string
	ST       string
	USN      string
	UDN      string
	Server   string
	MaxAge   time.Duration
	SourceIP netip.Addr
}

// Searcher is the hermetic seam over SSDP. Production uses UDPSearcher; tests
// inject a table-backed fake so no test sends a datagram to the LAN.
type Searcher interface {
	Search(ctx context.Context, window time.Duration) ([]SSDPResponse, error)
}

// UDPSearcher sends one M-SEARCH per multicast-capable IPv4 interface and
// collects the unicast replies on the same ephemeral sockets.
type UDPSearcher struct {
	// Interfaces overrides interface enumeration (tests / diagnostics).
	Interfaces []net.Interface
	// Now overrides the clock (tests).
	Now func() time.Time
}

// Search implements Searcher.
func (s *UDPSearcher) Search(ctx context.Context, window time.Duration) ([]SSDPResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if window <= 0 {
		window = defaultDiscovery
	}
	if window < minDiscovery {
		window = minDiscovery
	}
	if window > maxDiscovery {
		window = maxDiscovery
	}
	deadline := s.now().Add(window)

	interfaces := s.Interfaces
	if interfaces == nil {
		var err error
		interfaces, err = net.Interfaces()
		if err != nil {
			return nil, fmt.Errorf("list interfaces: %w", err)
		}
	}
	if len(interfaces) > maxDiscoveryIface {
		interfaces = interfaces[:maxDiscoveryIface]
	}

	payload := buildMSearch()
	group := &net.UDPAddr{IP: net.ParseIP("239.255.255.250"), Port: 1900}
	var (
		conns []*net.UDPConn
		mu    sync.Mutex
		found []SSDPResponse
		seen  = make(map[string]struct{})
		wg    sync.WaitGroup
	)
	defer func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
		wg.Wait()
	}()

	for i := range interfaces {
		ifi := interfaces[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		ip, ok := firstIPv4(&ifi)
		if !ok {
			continue
		}
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip.AsSlice(), Port: 0})
		if err != nil {
			continue
		}
		_ = conn.SetWriteDeadline(deadline)
		if _, err := conn.WriteToUDP(payload, group); err != nil {
			_ = conn.Close()
			continue
		}
		conns = append(conns, conn)
		_ = conn.SetReadDeadline(deadline)
		wg.Add(1)
		go func(c *net.UDPConn) {
			defer wg.Done()
			buf := make([]byte, 4096)
			for {
				n, src, rerr := c.ReadFromUDP(buf)
				if rerr != nil {
					return
				}
				if n <= 0 || n > maxSSDPDatagram {
					continue
				}
				ipAddr, ok := netip.AddrFromSlice(src.IP)
				if !ok {
					continue
				}
				resp, ok := ParseSSDPResponse(buf[:n], ipAddr.Unmap())
				if !ok {
					continue
				}
				key := resp.UDN
				if key == "" {
					key = resp.USN
				}
				if key == "" {
					key = resp.Location
				}
				mu.Lock()
				if _, dup := seen[key]; dup {
					mu.Unlock()
					continue
				}
				seen[key] = struct{}{}
				found = append(found, resp)
				mu.Unlock()
			}
		}(conn)
	}
	if len(conns) == 0 {
		return nil, errors.New("no multicast-capable IPv4 interface for SSDP")
	}

	resend := time.NewTimer(resendDelay)
	defer resend.Stop()
	wait := time.NewTimer(time.Until(deadline))
	defer wait.Stop()
	select {
	case <-ctx.Done():
	case <-resend.C:
		for _, conn := range conns {
			_, _ = conn.WriteToUDP(payload, group)
		}
		select {
		case <-ctx.Done():
		case <-wait.C:
		}
	case <-wait.C:
	}

	// Wake the readers; closing makes the read deadline immediate.
	for _, conn := range conns {
		_ = conn.Close()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	out := append([]SSDPResponse(nil), found...)
	if len(out) > maxDiscoverySize {
		out = out[:maxDiscoverySize]
	}
	return out, nil
}

// ParseSSDPResponse validates one datagram and extracts its headers. It returns
// false for anything malformed, oversized, non-200, non-renderer, or whose
// description URL does not point back at the replying host's LAN.
func ParseSSDPResponse(data []byte, source netip.Addr) (SSDPResponse, bool) {
	if len(data) == 0 || len(data) > maxSSDPDatagram {
		return SSDPResponse{}, false
	}
	text := string(data)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lines[0])), "HTTP/1.1 200") {
		return SSDPResponse{}, false
	}
	if len(lines) > maxSSDPHeaders+1 {
		return SSDPResponse{}, false
	}
	headers := make(map[string]string, len(lines))
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		headers[strings.ToUpper(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	st := headers["ST"]
	if !strings.Contains(strings.ToLower(st), "mediarenderer") {
		return SSDPResponse{}, false
	}
	location := headers["LOCATION"]
	if location == "" || !locationAllowed(location, source) {
		return SSDPResponse{}, false
	}
	udn := headers["UDN"]
	usn := headers["USN"]
	if udn == "" && usn != "" {
		udn = strings.TrimSpace(strings.SplitN(usn, "::", 2)[0])
	}
	return SSDPResponse{
		Location: location,
		ST:       st,
		USN:      usn,
		UDN:      udn,
		Server:   headers["SERVER"],
		MaxAge:   parseMaxAge(headers["CACHE-CONTROL"]),
		SourceIP: source,
	}, true
}

// locationAllowed enforces that LOCATION is an http IP literal in the same /24
// as the SSDP reply source (or exactly that source). It is the SSRF gate.
func locationAllowed(location string, source netip.Addr) bool {
	parsed, err := url.Parse(location)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return false
	}
	addr, err := netip.ParseAddr(parsed.Hostname())
	if err != nil {
		return false // hostnames are rejected: no DNS pivot
	}
	addr = addr.Unmap()
	if !addr.IsPrivate() && !addr.IsLoopback() && !addr.IsLinkLocalUnicast() {
		return false
	}
	if !source.IsValid() {
		return true
	}
	if addr == source {
		return true
	}
	return sameSubnet24(addr, source)
}

// sameSubnet24 reports whether a and b are IPv4 addresses in the same /24.
func sameSubnet24(a, b netip.Addr) bool {
	a, b = a.Unmap(), b.Unmap()
	if !a.Is4() || !b.Is4() {
		return false
	}
	ab, bb := a.As4(), b.As4()
	return ab[0] == bb[0] && ab[1] == bb[1] && ab[2] == bb[2]
}

// parseMaxAge returns the clamped CACHE-CONTROL max-age, defaulting to 30 min.
func parseMaxAge(cacheControl string) time.Duration {
	const def = 1800 * time.Second
	lower := strings.ToLower(cacheControl)
	idx := strings.Index(lower, "max-age")
	if idx < 0 {
		return def
	}
	rest := lower[idx+len("max-age"):]
	eq := strings.Index(rest, "=")
	if eq < 0 {
		return def
	}
	rest = strings.TrimSpace(rest[eq+1:])
	if end := strings.IndexAny(rest, " ,;"); end >= 0 {
		rest = rest[:end]
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil || seconds <= 0 {
		return def
	}
	d := time.Duration(seconds) * time.Second
	if d < 60*time.Second {
		return 60 * time.Second
	}
	if d > 3600*time.Second {
		return 3600 * time.Second
	}
	return d
}

// firstIPv4 returns the first non-loopback IPv4 address of ifi.
func firstIPv4(ifi *net.Interface) (netip.Addr, bool) {
	addrs, err := ifi.Addrs()
	if err != nil {
		return netip.Addr{}, false
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
			continue
		}
		parsed, perr := netip.ParseAddr(ip4.String())
		if perr != nil {
			continue
		}
		return parsed, true
	}
	return netip.Addr{}, false
}

func (s *UDPSearcher) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// buildMSearch renders the exact discovery datagram.
func buildMSearch() []byte {
	return []byte("M-SEARCH * HTTP/1.1\r\n" +
		"HOST: " + SSDPAddress + "\r\n" +
		"MAN: \"ssdp:discover\"\r\n" +
		"MX: 2\r\n" +
		"ST: " + MediaRendererST + "\r\n\r\n")
}
