package chromecast

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/libp2p/zeroconf/v2"
	"github.com/peerpolis/peerpolis-music/go/internal/cast"
)

const (
	serviceName        = "_googlecast._tcp"
	serviceDomain      = "local."
	defaultBrowse      = 5 * time.Second
	maxBrowse          = 8 * time.Second
	maxDiscoveryDevice = 32
	maxTextLen         = 256
	defaultCastPort    = 8009
)

// Discoverer is the hermetic seam over mDNS. Tests inject canned devices.
type Discoverer interface {
	Browse(ctx context.Context, window time.Duration) ([]cast.Device, error)
}

// MDNS browses _googlecast._tcp.local and returns Chromecast devices.
type MDNS struct{}

// Browse implements Discoverer.
func (m *MDNS) Browse(ctx context.Context, window time.Duration) ([]cast.Device, error) {
	if window <= 0 {
		window = defaultBrowse
	}
	if window < time.Second {
		window = time.Second
	}
	if window > maxBrowse {
		window = maxBrowse
	}
	// The lookup context is intentionally detached from the caller's deadline:
	// browsing must stop when the window closes even if the caller's context
	// outlives it.
	browseCtx, cancel := context.WithTimeout(ctx, window)
	defer cancel()

	entries := make(chan *zeroconf.ServiceEntry, 64)
	go func() {
		_ = zeroconf.Browse(browseCtx, serviceName, serviceDomain, entries)
	}()

	seen := make(map[string]struct{}, 8)
	devices := make([]cast.Device, 0, 8)
	for {
		select {
		case <-browseCtx.Done():
			return devices, nil
		case entry, ok := <-entries:
			if !ok {
				return devices, nil
			}
			if entry == nil {
				continue
			}
			device, ok := deviceFromEntry(entry)
			if !ok {
				continue
			}
			if _, dup := seen[device.UDN]; dup {
				continue
			}
			seen[device.UDN] = struct{}{}
			devices = append(devices, device)
			if len(devices) >= maxDiscoveryDevice {
				return devices, nil
			}
		}
	}
}

// deviceFromEntry validates one mDNS entry and projects it to a Device.
func deviceFromEntry(entry *zeroconf.ServiceEntry) (cast.Device, bool) {
	id := strings.ToLower(txtValue(entry.Text, "id"))
	if !validDeviceID(id) {
		return cast.Device{}, false
	}
	name := boundText(txtValue(entry.Text, "fn"))
	if name == "" {
		name = boundText(unescapeDNSText(entry.Instance))
	}
	if name == "" {
		name = "Chromecast"
	}
	model := boundText(txtValue(entry.Text, "md"))
	ip, ok := pickAddress(entry)
	if !ok {
		return cast.Device{}, false
	}
	port := entry.Port
	if port <= 0 || port > 65535 {
		port = defaultCastPort
	}
	maxAge := time.Until(entry.Expiry)
	if maxAge <= 0 || maxAge > time.Hour {
		maxAge = 30 * time.Minute
	}
	if maxAge < time.Minute {
		maxAge = time.Minute
	}
	return cast.Device{
		Kind:     cast.KindChromecast,
		UDN:      id,
		Addr:     net.JoinHostPort(ip.String(), strconv.Itoa(port)),
		Name:     name,
		Model:    model,
		IP:       ip.String(),
		LastSeen: time.Now(),
		MaxAge:   maxAge,
	}, true
}

// pickAddress prefers a private IPv4 address and falls back to IPv6.
func pickAddress(entry *zeroconf.ServiceEntry) (netip.Addr, bool) {
	for _, raw := range entry.AddrIPv4 {
		if addr, ok := parseLANAddr(raw.String()); ok {
			return addr, true
		}
	}
	for _, raw := range entry.AddrIPv6 {
		if addr, ok := parseLANAddr(raw.String()); ok {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

func parseLANAddr(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if !isLANAddr(addr) {
		return netip.Addr{}, false
	}
	return addr, true
}

// isLANAddr accepts loopback, RFC1918, ULA and link-local addresses only.
func isLANAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// txtValue returns one TXT value by key, bounded to maxTextLen.
func txtValue(text []string, key string) string {
	prefix := key + "="
	for _, entry := range text {
		if strings.HasPrefix(entry, prefix) {
			return boundText(unescapeDNSText(entry[len(prefix):]))
		}
	}
	return ""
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
