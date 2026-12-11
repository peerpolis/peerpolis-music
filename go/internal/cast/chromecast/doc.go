// Package chromecast is the CASTV2 transport for UI M66.1.
//
// It reuses the protocol framing, TLS connection and payload schema of
// github.com/vishen/go-chromecast/cast (Apache-2.0, pinned) and owns only the
// context-aware orchestration: receiver launch, Default Media Receiver load
// with metadata and position, 2 s status polling and the lost/ended mapping
// shared with the DLNA session.
//
// Discovery is ours (mDNS through libp2p/zeroconf) because the upstream dns
// package depends on a stale zeroconf fork and has open IPv6/macOS discovery
// bugs. No CLI package (application, ui, tts, http) is imported.
package chromecast
