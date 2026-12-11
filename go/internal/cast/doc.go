// Package cast is the client-side DLNA/UPnP AV control point used by UI M66.
//
// It is deliberately pure Go and standard-library only: SSDP discovery over the
// LAN, bounded device-description parsing, AVTransport:1 SOAP calls and one
// playback-handoff session state machine. It never contacts the daemon, never
// reads settings and never emits UI events; go/internal/app/cast.go composes it
// with the daemon gRPC client.
//
// Security model (see UI_M66_CASTING_OUTPUT_PLAN.md §10):
//   - a description URL must be an http IP literal on the same /24 as the SSDP
//     reply source (or the exact source), which blocks SSRF to unrelated hosts;
//   - every control URL must stay same-origin with the description;
//   - redirects, proxies, cookies and auth headers are never used;
//   - every body, header count, XML depth and token count is bounded, and every
//     request carries a context deadline.
package cast
