// Package chromecast is the CASTV2 transport for UI M66.1+.
//
// It reuses the protocol framing, TLS connection and payload schema of
// github.com/vishen/go-chromecast/cast (Apache-2.0, pinned) and owns the
// context-aware orchestration: receiver launch, Default Media Receiver load
// with metadata and position, 2 s status polling and the lost/ended mapping
// shared with the DLNA session.
//
// Discovery uses a pure-Go stateful RFC 6762 mDNS browser (miekg/dns +
// x/net/ipv4 & ipv6) combined with an opportunistic pure-Go Linux Avahi D-Bus
// listener (godbus/dbus/v5, zero CGo). No CLI package (application, ui, tts,
// http) is imported.
package chromecast
