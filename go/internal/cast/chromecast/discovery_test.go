package chromecast

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// fakeMDNSTransport is a deterministic in-memory packet transport for hermetic
// RFC 6762 unit tests. It never opens real network sockets.
type fakeMDNSTransport struct {
	mu       sync.Mutex
	startErr error
	onPacket func(mdnsPacket)
	started  bool
	closed   bool
	queries  []sentMDNSQuery
	queryCh  chan sentMDNSQuery
}

type sentMDNSQuery struct {
	Msg     *dns.Msg
	Unicast bool
}

func newFakeMDNSTransport() *fakeMDNSTransport {
	return &fakeMDNSTransport{
		queryCh: make(chan sentMDNSQuery, 64),
	}
}

func (f *fakeMDNSTransport) Start(_ context.Context, onPacket func(mdnsPacket)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	f.onPacket = onPacket
	f.started = true
	f.closed = false
	return nil
}

func (f *fakeMDNSTransport) SendQuery(payload []byte, unicast bool) error {
	var msg dns.Msg
	if err := msg.Unpack(payload); err != nil {
		return err
	}
	q := sentMDNSQuery{Msg: &msg, Unicast: unicast}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return net.ErrClosed
	}
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	select {
	case f.queryCh <- q:
	default:
	}
	return nil
}

func (f *fakeMDNSTransport) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeMDNSTransport) Inject(t *testing.T, msg *dns.Msg, from string, isV6 bool) {
	t.Helper()
	payload, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack dns msg: %v", err)
	}
	f.mu.Lock()
	cb := f.onPacket
	f.mu.Unlock()
	if cb == nil {
		t.Fatal("fakeMDNSTransport not started")
	}
	var addr netip.Addr
	if from != "" {
		addr = netip.MustParseAddr(from)
	}
	cb(mdnsPacket{Payload: payload, From: addr, IPv6: isV6})
}

func (f *fakeMDNSTransport) WaitQuery(t *testing.T, pred func(sentMDNSQuery) bool, timeout time.Duration) sentMDNSQuery {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		f.mu.Lock()
		for _, q := range f.queries {
			if pred(q) {
				f.mu.Unlock()
				return q
			}
		}
		f.mu.Unlock()
		rem := time.Until(deadline)
		if rem <= 0 {
			f.mu.Lock()
			got := append([]sentMDNSQuery(nil), f.queries...)
			f.mu.Unlock()
			t.Fatalf("timed out waiting for matching mDNS query; got %d queries: %+v", len(got), got)
		}
		select {
		case q := <-f.queryCh:
			if pred(q) {
				return q
			}
		case <-time.After(min(rem, 10*time.Millisecond)):
		}
	}
}

func makeResponseMsg(answers []dns.RR, extras []dns.RR) *dns.Msg {
	return &dns.Msg{
		MsgHdr: dns.MsgHdr{
			Response:      true,
			Authoritative: true,
		},
		Answer: answers,
		Extra:  extras,
	}
}

func waitDevices(t *testing.T, updates <-chan []cast.Device, pred func([]cast.Device) bool, timeout time.Duration) []cast.Device {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last []cast.Device
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			t.Fatalf("timed out waiting for devices; last=%+v", last)
		}
		select {
		case list := <-updates:
			last = list
			if pred(list) {
				return list
			}
		case <-time.After(min(rem, 10*time.Millisecond)):
		}
	}
}

// fakePacketConn is a minimal in-memory net.PacketConn for testing real
// udpMDNSTransport IPv4/IPv6 isolation without touching real network interfaces.
type fakePacketConn struct {
	mu      sync.Mutex
	closed  bool
	inCh    chan mdnsPacket
	closeCh chan struct{}
	writes  [][]byte
}

func newFakePacketConn() *fakePacketConn {
	return &fakePacketConn{
		inCh:    make(chan mdnsPacket, 16),
		closeCh: make(chan struct{}),
	}
}

func (c *fakePacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case <-c.closeCh:
		return 0, nil, net.ErrClosed
	case pkt := <-c.inCh:
		n := copy(p, pkt.Payload)
		var ip net.IP
		if pkt.From.IsValid() {
			ip = pkt.From.AsSlice()
		}
		return n, &net.UDPAddr{IP: ip, Port: mdnsPort}, nil
	}
}

func (c *fakePacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	cp := make([]byte, len(p))
	copy(cp, p)
	c.writes = append(c.writes, cp)
	return len(p), nil
}

func (c *fakePacketConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.closeCh)
	}
	return nil
}

func (c *fakePacketConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: mdnsPort}
}
func (c *fakePacketConn) SetDeadline(time.Time) error      { return nil }
func (c *fakePacketConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakePacketConn) SetWriteDeadline(time.Time) error { return nil }

// ---------------------------------------------------------------------------
// Required UI M66.10 Tests
// ---------------------------------------------------------------------------

func TestM66_10IPv6FirstGlobalUnicastDoesNotSuppressIPv4(t *testing.T) {
	t.Parallel()

	const cinemaID = "d64ead14980577c6792a1999873f8bb6"
	const instanceFQDN = "Smart-TV-Pro-d64ead14980577c6792a1999873f8bb6._googlecast._tcp.local."
	const targetFQDN = "d64ead14-9805-77c6-792a-1999873f8bb6.local."

	tr := newFakeMDNSTransport()
	updates := make(chan []cast.Device, 16)
	disc := newMDNSWithOptions(mdnsOptions{
		transport:       tr,
		disableAvahi:    true,
		localPrefixesFn: func() []netip.Prefix { return nil }, // Host has no matching IPv6 prefix -> global IPv6 alone is rejected!
		burstDelays:     []time.Duration{0},
		refreshInterval: time.Hour,
		minWindow:       10 * time.Millisecond,
	})
	disc.Start(context.Background(), func(list []cast.Device) {
		select {
		case updates <- list:
		default:
		}
	})
	defer disc.Close()

	// Packet 1: Smart TV Pro announces global-unicast IPv6 first (live LAN capture).
	pktIPv6 := makeResponseMsg(
		[]dns.RR{
			&dns.PTR{
				Hdr: dns.RR_Header{Name: googlecastServiceFQDN, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
				Ptr: instanceFQDN,
			},
		},
		[]dns.RR{
			&dns.SRV{
				Hdr:    dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 120},
				Port:   8009,
				Target: targetFQDN,
			},
			&dns.TXT{
				Hdr: dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 120},
				Txt: []string{"id=" + cinemaID, "fn=Cinema", "md=Smart TV Pro", "ca=264197", "st=0"},
			},
			&dns.AAAA{
				Hdr:  dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 120},
				AAAA: net.ParseIP("2804:d51:5039:e700:4004:4b0c:ed0c:6a69"),
			},
		},
	)
	tr.Inject(t, pktIPv6, "2804:d51:5039:e700:4004:4b0c:ed0c:6a69", true)

	// Because localPrefixes is empty, the global IPv6 packet yields 0 devices —
	// crucially, it must NOT suppress the subsequent IPv4 announcement!
	if got := disc.Snapshot(); len(got) != 0 {
		t.Fatalf("global IPv6 outside local prefixes should not be emitted: %+v", got)
	}

	// Packet 2: IPv4 A record arrives afterward.
	pktIPv4 := makeResponseMsg(
		[]dns.RR{
			&dns.A{
				Hdr: dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
				A:   net.ParseIP("192.168.100.119"),
			},
		},
		nil,
	)
	tr.Inject(t, pktIPv4, "192.168.100.119", false)

	got := waitDevices(t, updates, func(list []cast.Device) bool {
		return len(list) == 1 && list[0].IP == "192.168.100.119"
	}, 2*time.Second)

	dev := got[0]
	if dev.UDN != cinemaID || dev.Name != "Cinema" || dev.Model != "Smart TV Pro" {
		t.Fatalf("unexpected device = %+v", dev)
	}
	if dev.IP != "192.168.100.119" || dev.Addr != "192.168.100.119:8009" {
		t.Fatalf("got IP=%q Addr=%q, want 192.168.100.119 / 192.168.100.119:8009", dev.IP, dev.Addr)
	}
}

func TestM66_10MDNSAssemblesSplitPacketGoogleTV(t *testing.T) {
	t.Parallel()

	const cinemaID = "d64ead14980577c6792a1999873f8bb6"
	const instanceFQDN = "Smart-TV-Pro-d64ead14980577c6792a1999873f8bb6._googlecast._tcp.local."
	// Intentionally mixed-case SRV target vs lowercase A record owner name.
	const mixedTarget = "D64EAD14-9805-77C6-792A-1999873F8BB6.LOCAL."
	const lowerTarget = "d64ead14-9805-77c6-792a-1999873f8bb6.local."

	tr := newFakeMDNSTransport()
	updates := make(chan []cast.Device, 16)
	disc := newMDNSWithOptions(mdnsOptions{
		transport:       tr,
		disableAvahi:    true,
		localPrefixesFn: func() []netip.Prefix { return nil },
		burstDelays:     []time.Duration{0},
		refreshInterval: time.Hour,
		minWindow:       10 * time.Millisecond,
	})
	disc.Start(context.Background(), func(list []cast.Device) {
		select {
		case updates <- list:
		default:
		}
	})
	defer disc.Close()

	// Packet 1: PTR only.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.PTR{
			Hdr: dns.RR_Header{Name: googlecastServiceFQDN, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
			Ptr: instanceFQDN,
		},
	}, nil), "192.168.100.119", false)

	// Packet 2: SRV + TXT with mixed-case target.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.SRV{
			Hdr:    dns.RR_Header{Name: strings.ToUpper(instanceFQDN), Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 120},
			Port:   8009,
			Target: mixedTarget,
		},
		&dns.TXT{
			Hdr: dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 120},
			Txt: []string{"id=" + cinemaID, "fn=Cinema", "md=Smart TV Pro"},
		},
	}, nil), "192.168.100.119", false)

	// Packet 3: A record with lowercase target.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.A{
			Hdr: dns.RR_Header{Name: lowerTarget, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
			A:   net.ParseIP("192.168.100.119"),
		},
	}, nil), "192.168.100.119", false)

	got := waitDevices(t, updates, func(list []cast.Device) bool { return len(list) == 1 }, 2*time.Second)
	if got[0].UDN != cinemaID || got[0].Name != "Cinema" || got[0].Addr != "192.168.100.119:8009" {
		t.Fatalf("assembled device = %+v", got[0])
	}
}

func TestM66_10MDNSQueriesSRVAndAForPTROnlyReply(t *testing.T) {
	t.Parallel()

	const quartoID = "e885bd617ec8fb66f763ce4e9f9f337c"
	const instanceFQDN = "Smart-TV-Pro-e885bd617ec8fb66f763ce4e9f9f337c._googlecast._tcp.local."
	const targetFQDN = "e885bd61-7ec8-fb66-f763-ce4e9f9f337c.local."

	tr := newFakeMDNSTransport()
	updates := make(chan []cast.Device, 16)
	disc := newMDNSWithOptions(mdnsOptions{
		transport:       tr,
		disableAvahi:    true,
		localPrefixesFn: func() []netip.Prefix { return nil },
		burstDelays:     []time.Duration{0},
		refreshInterval: time.Hour,
		minWindow:       10 * time.Millisecond,
	})
	disc.Start(context.Background(), func(list []cast.Device) {
		select {
		case updates <- list:
		default:
		}
	})
	defer disc.Close()

	// Packet 1: PTR only.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.PTR{
			Hdr: dns.RR_Header{Name: googlecastServiceFQDN, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
			Ptr: instanceFQDN,
		},
	}, nil), "192.168.100.128", false)

	// Assert browser sends follow-up SRV+TXT query for the instance.
	tr.WaitQuery(t, func(q sentMDNSQuery) bool {
		var hasSRV, hasTXT bool
		for _, question := range q.Msg.Question {
			if normDNSName(question.Name) == normDNSName(instanceFQDN) {
				if question.Qtype == dns.TypeSRV {
					hasSRV = true
				}
				if question.Qtype == dns.TypeTXT {
					hasTXT = true
				}
			}
		}
		return hasSRV && hasTXT
	}, 2*time.Second)

	// Packet 2: SRV + TXT without A record.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.SRV{
			Hdr:    dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 120},
			Port:   8009,
			Target: targetFQDN,
		},
		&dns.TXT{
			Hdr: dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 120},
			Txt: []string{"id=" + quartoID, "fn=Quarto", "md=Smart TV Pro"},
		},
	}, nil), "192.168.100.128", false)

	// Assert browser sends follow-up A+AAAA query for the SRV target.
	tr.WaitQuery(t, func(q sentMDNSQuery) bool {
		var hasA, hasAAAA bool
		for _, question := range q.Msg.Question {
			if normDNSName(question.Name) == normDNSName(targetFQDN) {
				if question.Qtype == dns.TypeA {
					hasA = true
				}
				if question.Qtype == dns.TypeAAAA {
					hasAAAA = true
				}
			}
		}
		return hasA && hasAAAA
	}, 2*time.Second)

	// Packet 3: A record resolves the device.
	tr.Inject(t, makeResponseMsg([]dns.RR{
		&dns.A{
			Hdr: dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
			A:   net.ParseIP("192.168.100.128"),
		},
	}, nil), "192.168.100.128", false)

	got := waitDevices(t, updates, func(list []cast.Device) bool {
		return len(list) == 1 && list[0].UDN == quartoID
	}, 2*time.Second)
	if got[0].Name != "Quarto" || got[0].Addr != "192.168.100.128:8009" {
		t.Fatalf("device = %+v", got[0])
	}
}

func TestM66_10MDNSIPv4WorksWhenIPv6Unavailable(t *testing.T) {
	t.Parallel()

	const speakerID = "7daaea28d499318f74cd4716b7894f85"
	const instanceFQDN = "X04G-7daaea28d499318f74cd4716b7894f85._googlecast._tcp.local."
	const targetFQDN = "7daaea28-d499-318f-74cd-4716b7894f85.local."

	v4Multi := newFakePacketConn()
	v4Uni := newFakePacketConn()
	v6Multi := newFakePacketConn()
	udpTr := newUDPMDNSTransport(nil, &udpSocketOps{
		listenPacket: func(_ context.Context, _ *net.ListenConfig, network, addr string) (net.PacketConn, error) {
			switch network {
			case "udp6":
				if strings.HasSuffix(addr, ":5353") {
					// Simulate IPv6 socket bind succeeding while multicast join fails.
					return v6Multi, nil
				}
				return nil, errors.New("ipv6 disabled on host")
			case "udp4":
				if strings.HasSuffix(addr, ":5353") {
					return v4Multi, nil
				}
				return v4Uni, nil
			default:
				return nil, errors.New("unexpected network")
			}
		},
		interfaces: func() ([]net.Interface, error) {
			return []net.Interface{{Index: 1, Name: "wlan0", Flags: net.FlagUp | net.FlagMulticast}}, nil
		},
		setupIPv4: func(_ net.PacketConn, _ []net.Interface, _ net.Addr) (*ipv4.PacketConn, []net.Interface, error) {
			return nil, nil, nil
		},
		setupIPv6: func(_ net.PacketConn, _ []net.Interface, _ net.Addr) (*ipv6.PacketConn, []net.Interface, error) {
			return nil, nil, errors.New("ipv6 multicast join unsupported")
		},
	})

	disc := newMDNSWithOptions(mdnsOptions{
		transport:       udpTr,
		disableAvahi:    true,
		localPrefixesFn: func() []netip.Prefix { return nil },
		burstDelays:     []time.Duration{0},
		refreshInterval: time.Hour,
		minWindow:       20 * time.Millisecond,
	})

	reply := makeResponseMsg(
		[]dns.RR{
			&dns.PTR{
				Hdr: dns.RR_Header{Name: googlecastServiceFQDN, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
				Ptr: instanceFQDN,
			},
		},
		[]dns.RR{
			&dns.SRV{
				Hdr:    dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 120},
				Port:   8009,
				Target: targetFQDN,
			},
			&dns.TXT{
				Hdr: dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 120},
				Txt: []string{"id=" + speakerID, `fn=Escrit\195\179rio`, "md=X04G"},
			},
			&dns.A{
				Hdr: dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
				A:   net.ParseIP("192.168.100.127"),
			},
		},
	)
	raw, err := reply.Pack()
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	v4Multi.inCh <- mdnsPacket{Payload: raw, From: netip.MustParseAddr("192.168.100.127")}

	devices, err := disc.Browse(context.Background(), 80*time.Millisecond)
	if err != nil {
		t.Fatalf("Browse failed when IPv6 was unavailable: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("devices = %+v, want 1", devices)
	}
	if devices[0].UDN != speakerID || devices[0].Name != "Escritório" || devices[0].Addr != "192.168.100.127:8009" {
		t.Fatalf("device = %+v", devices[0])
	}
}

func TestM66_10AvahiTXTDecodesRawUTF8WithoutDoubleUnescape(t *testing.T) {
	t.Parallel()

	const speakerID = "7daaea28d499318f74cd4716b7894f85"

	// 1. Avahi raw UTF-8 bytes -> "Escritório" directly without running unescapeDNSText.
	avahiTXT := parseAvahiTXT([][]byte{
		[]byte("id=" + speakerID),
		[]byte("fn=Escritório"),
		[]byte("md=X04G"),
	})
	// 2. miekg/dns presentation-escaped string -> "Escritório" via unescapeDNSText.
	dnsTXT := parseDNSTXT([]string{
		"id=" + speakerID,
		`fn=Escrit\195\179rio`,
		"md=X04G",
	})
	if avahiTXT["fn"] != "Escritório" {
		t.Fatalf("avahi fn = %q, want Escritório", avahiTXT["fn"])
	}
	if dnsTXT["fn"] != "Escritório" {
		t.Fatalf("dns fn = %q, want Escritório", dnsTXT["fn"])
	}
	if avahiTXT["fn"] != dnsTXT["fn"] {
		t.Fatalf("avahi %q != dns %q", avahiTXT["fn"], dnsTXT["fn"])
	}

	// 3. Literal backslash in Avahi raw UTF-8 MUST be preserved (no double-unescape).
	rawWithBackslash := parseAvahiTXT([][]byte{
		[]byte("id=" + speakerID),
		[]byte(`fn=Studio\195\179Box`),
	})
	if rawWithBackslash["fn"] != `Studio\195\179Box` {
		t.Fatalf("avahi literal backslash was mangled: %q", rawWithBackslash["fn"])
	}
}

func TestM66_10DeviceIPChangeUpdatesInPlace(t *testing.T) {
	t.Parallel()

	const cinemaID = "d64ead14980577c6792a1999873f8bb6"
	const instanceFQDN = "Smart-TV-Pro-d64ead14980577c6792a1999873f8bb6._googlecast._tcp.local."
	const targetFQDN = "d64ead14-9805-77c6-792a-1999873f8bb6.local."

	tr := newFakeMDNSTransport()
	updates := make(chan []cast.Device, 16)
	disc := newMDNSWithOptions(mdnsOptions{
		transport:       tr,
		disableAvahi:    true,
		localPrefixesFn: func() []netip.Prefix { return nil },
		burstDelays:     []time.Duration{0},
		refreshInterval: time.Hour,
		minWindow:       10 * time.Millisecond,
	})
	disc.Start(context.Background(), func(list []cast.Device) {
		select {
		case updates <- list:
		default:
		}
	})
	defer disc.Close()

	// Initial announcement at 192.168.100.119.
	tr.Inject(t, makeResponseMsg(
		[]dns.RR{
			&dns.PTR{
				Hdr: dns.RR_Header{Name: googlecastServiceFQDN, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
				Ptr: instanceFQDN,
			},
		},
		[]dns.RR{
			&dns.SRV{
				Hdr:    dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 120},
				Port:   8009,
				Target: targetFQDN,
			},
			&dns.TXT{
				Hdr: dns.RR_Header{Name: instanceFQDN, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 120},
				Txt: []string{"id=" + cinemaID, "fn=Cinema", "md=Smart TV Pro"},
			},
			&dns.A{
				Hdr: dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET | mdnsCacheFlushFlag, Ttl: 120},
				A:   net.ParseIP("192.168.100.119"),
			},
		},
	), "192.168.100.119", false)

	first := waitDevices(t, updates, func(list []cast.Device) bool {
		return len(list) == 1 && list[0].IP == "192.168.100.119"
	}, 2*time.Second)
	if first[0].Addr != "192.168.100.119:8009" {
		t.Fatalf("first addr = %q", first[0].Addr)
	}

	// Same device later re-announces with a new DHCP IP 192.168.100.155.
	tr.Inject(t, makeResponseMsg(
		[]dns.RR{
			&dns.A{
				Hdr: dns.RR_Header{Name: targetFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET | mdnsCacheFlushFlag, Ttl: 120},
				A:   net.ParseIP("192.168.100.155"),
			},
		},
		nil,
	), "192.168.100.155", false)

	updated := waitDevices(t, updates, func(list []cast.Device) bool {
		return len(list) == 1 && list[0].IP == "192.168.100.155"
	}, 2*time.Second)
	if len(updated) != 1 {
		t.Fatalf("expected 1 deduplicated device, got %+v", updated)
	}
	if updated[0].UDN != cinemaID || updated[0].IP != "192.168.100.155" || updated[0].Addr != "192.168.100.155:8009" {
		t.Fatalf("updated device = %+v", updated[0])
	}
}

// ---------------------------------------------------------------------------
// Additional Coverage: UUID normalization, local IPv6 prefix gate, QU+QM burst,
// error surfacing, Avahi dual-stack merge, and clean lifecycle shutdown.
// ---------------------------------------------------------------------------

func TestM66_10HyphenatedUUIDAndGlobalIPv6LocalPrefixGate(t *testing.T) {
	t.Parallel()

	localPrefix := netip.MustParsePrefix("2804:d51:5039:e700::/64")
	store := newDeviceStore(func() []netip.Prefix { return []netip.Prefix{localPrefix} }, time.Now)

	// Hyphenated uppercase UUID must normalize to 32 lowercase hex chars.
	hyphenated := "D64EAD14-9805-77C6-792A-1999873F8BB6"
	if !store.Upsert(rawAnnouncement{
		SourceKey: "avahi|2|1|cinema",
		TXT:       map[string]string{"id": hyphenated, "fn": "Cinema", "md": "Smart TV Pro"},
		Port:      8009,
		IPv6:      []netip.Addr{netip.MustParseAddr("2804:d51:5039:e700:4004:4b0c:ed0c:6a69")},
	}) {
		t.Fatal("hyphenated UUID rejected")
	}

	// Global IPv6 inside local /64 is accepted when no IPv4 is known yet.
	got := store.Snapshot()
	if len(got) != 1 || got[0].UDN != "d64ead14980577c6792a1999873f8bb6" || got[0].IP != "2804:d51:5039:e700:4004:4b0c:ed0c:6a69" {
		t.Fatalf("local-prefix IPv6 device = %+v", got)
	}

	// External/routed global IPv6 outside local prefixes MUST be rejected (SSRF boundary).
	store.Upsert(rawAnnouncement{
		SourceKey: "avahi|2|1|external",
		TXT:       map[string]string{"id": strings.Repeat("12", 16), "fn": "External TV"},
		Port:      8009,
		IPv6:      []netip.Addr{netip.MustParseAddr("2001:4860:4860::8888")},
	})
	if got := store.Snapshot(); len(got) != 1 {
		t.Fatalf("external global IPv6 must be rejected, got %+v", got)
	}

	// Once IPv4 arrives for Cinema (via another source key), IPv4 ALWAYS wins over IPv6.
	store.Upsert(rawAnnouncement{
		SourceKey: "avahi|2|0|cinema",
		TXT:       map[string]string{"id": hyphenated, "fn": "Cinema", "md": "Smart TV Pro"},
		Port:      8009,
		IPv4:      []netip.Addr{netip.MustParseAddr("192.168.100.119")},
	})
	got = store.Snapshot()
	if len(got) != 1 || got[0].IP != "192.168.100.119" || got[0].Addr != "192.168.100.119:8009" {
		t.Fatalf("IPv4 did not win over IPv6: %+v", got)
	}

	// Removing only the IPv6 Avahi entry keeps the IPv4 device intact.
	store.Remove("avahi|2|1|cinema")
	got = store.Snapshot()
	if len(got) != 1 || got[0].IP != "192.168.100.119" {
		t.Fatalf("removing IPv6 entry dropped IPv4 device: %+v", got)
	}
}

func TestM66_10QueryBurstSendsQUThenQMAndSurfacesAllBackendErrors(t *testing.T) {
	t.Parallel()

	tr := newFakeMDNSTransport()
	disc := newMDNSWithOptions(mdnsOptions{
		transport:       tr,
		disableAvahi:    true,
		burstDelays:     []time.Duration{0, 15 * time.Millisecond, 30 * time.Millisecond},
		refreshInterval: time.Hour,
		minWindow:       10 * time.Millisecond,
	})
	disc.Start(context.Background(), nil)

	// Wait for 3 PTR queries: first with QU bit, next two with QM.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr.mu.Lock()
		n := len(tr.queries)
		tr.mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	disc.Close()

	tr.mu.Lock()
	queries := append([]sentMDNSQuery(nil), tr.queries...)
	tr.mu.Unlock()
	if len(queries) < 3 {
		t.Fatalf("expected 3 burst queries, got %d", len(queries))
	}
	if !queries[0].Unicast || queries[0].Msg.Question[0].Qclass != (dns.ClassINET|mdnsQUFlag) {
		t.Fatalf("first burst query must use QU: unicast=%v qclass=%#x", queries[0].Unicast, queries[0].Msg.Question[0].Qclass)
	}
	if queries[1].Unicast || queries[1].Msg.Question[0].Qclass != dns.ClassINET {
		t.Fatalf("second burst query must use QM: unicast=%v qclass=%#x", queries[1].Unicast, queries[1].Msg.Question[0].Qclass)
	}
	if queries[2].Unicast || queries[2].Msg.Question[0].Qclass != dns.ClassINET {
		t.Fatalf("third burst query must use QM: unicast=%v qclass=%#x", queries[2].Unicast, queries[2].Msg.Question[0].Qclass)
	}

	// When ALL discovery backends fail to start, Browse surfaces the error (no silent swallow).
	failTr := newFakeMDNSTransport()
	failTr.startErr = errors.New("all udp sockets blocked")
	failDisc := newMDNSWithOptions(mdnsOptions{
		transport:    failTr,
		disableAvahi: true,
		minWindow:    10 * time.Millisecond,
	})
	if _, err := failDisc.Browse(context.Background(), 20*time.Millisecond); err == nil {
		t.Fatal("expected error when all discovery backends failed to start")
	}
}

func TestM66_10LifecycleCloseReleasesGoroutines(t *testing.T) {
	// Not parallel: measures runtime goroutine baseline cleanly.
	runtime.GC()
	before := runtime.NumGoroutine()

	for i := 0; i < 5; i++ {
		tr := newFakeMDNSTransport()
		disc := newMDNSWithOptions(mdnsOptions{
			transport:       tr,
			disableAvahi:    true,
			burstDelays:     []time.Duration{0, 5 * time.Millisecond},
			refreshInterval: time.Hour,
			minWindow:       5 * time.Millisecond,
		})
		disc.Start(context.Background(), nil)
		disc.TriggerProbe()
		time.Sleep(10 * time.Millisecond)
		disc.Close()
		disc.Close() // idempotent
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= before+2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("goroutines leaked: before=%d after=%d", before, runtime.NumGoroutine())
}
