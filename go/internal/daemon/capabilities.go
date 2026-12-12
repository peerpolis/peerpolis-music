package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Feature identifies a peerpolisd capability area that this client probes at runtime.
// Runtime probes remain authoritative; semantic version comparison is an explanation
// layer only and treats the pre-M15 0.10.0(-dev) string as a legacy sentinel.
type Feature string

const (
	FeatureExternalStreams Feature = "external_streams"
	FeatureTransfers       Feature = "transfers"
	FeatureDebrid          Feature = "debrid"
	FeatureGlobalShares    Feature = "global_shares"
	FeatureStorageConfig   Feature = "storage_config"
	// FeatureNetworkDiagnostics gates connection and tracker telemetry. It is
	// appended so existing feature order (messages, compatibility output) stays
	// stable. The mirrored Core M16 contract cannot probe it yet; see
	// probeCapabilities for the activation precondition.
	FeatureNetworkDiagnostics Feature = "network_diagnostics"
	// FeatureDebridSource gates the optional Core M18 owner-account source-peer
	// role (fill event stream, hash-only request submission and owner counters).
	// Appended last so existing feature ordering stays stable.
	FeatureDebridSource Feature = "debrid_source"
	// FeatureLibrary gates Core M19's unified content library RPCs. Appended
	// last so existing feature ordering stays stable.
	FeatureLibrary Feature = "library"
	// FeatureArchive gates Core M20/M20.1 archive.org provider RPCs. Appended
	// last so existing feature ordering stays stable.
	FeatureArchive Feature = "archive"
	// FeatureYouTube gates Core M20.3 YouTube Music search, streaming, and
	// download RPCs. Appended last so existing feature ordering stays stable.
	FeatureYouTube Feature = "youtube"
	// FeatureLibraryCuration gates the Core M36 curation RPCs (metadata edit,
	// artwork, duplicate merge). Appended last so existing feature ordering stays
	// stable.
	FeatureLibraryCuration Feature = "library_curation"
	// FeatureContinuity gates Core M37.1's durable cross-device continuity RPCs.
	// Appended last so existing feature ordering stays stable.
	FeatureContinuity Feature = "continuity"
	// FeatureRemotePlayer gates Core M38's remote player stream and registry
	// (the daemon half of UI M70).
	FeatureRemotePlayer Feature = "remote_player"
)

// AllFeatures is the stable order used for messages and UI flags.
var AllFeatures = []Feature{
	FeatureExternalStreams,
	FeatureTransfers,
	FeatureDebrid,
	FeatureGlobalShares,
	FeatureStorageConfig,
	FeatureNetworkDiagnostics,
	FeatureDebridSource,
	FeatureLibrary,
	FeatureArchive,
	FeatureYouTube,
	FeatureLibraryCuration,
	FeatureContinuity,
	FeatureRemotePlayer,
}

// Capabilities is the per-connection capability snapshot exposed in daemon.status.
type Capabilities struct {
	Probed         bool             `json:"probed"`
	DaemonVersion  string           `json:"daemon_version,omitempty"`
	ProbedAtUnixMS int64            `json:"probed_at_unix_ms,omitempty"`
	Features       map[Feature]bool `json:"features"`
}

// Supports reports whether a feature exists on the connected daemon.
func (c Capabilities) Supports(f Feature) bool {
	if c.Features == nil {
		return false
	}
	return c.Features[f]
}

// Messages expands the capability snapshot into the canonical per-feature copy used by QML.
// When a feature is unsupported and the daemon reported a known non-legacy version below
// the feature minimum, an upgrade hint is appended; supported probes never emit warnings.
func (c Capabilities) Messages() map[string]string {
	out := make(map[string]string, len(AllFeatures))
	for _, f := range AllFeatures {
		if c.Supports(f) {
			out[string(f)] = ""
			continue
		}
		out[string(f)] = FeatureMessageForVersion(f, c.DaemonVersion)
	}
	return out
}

// FeatureUnsupportedError is returned when a call (or a probe) hits codes.Unimplemented.
type FeatureUnsupportedError struct {
	Feature       Feature
	DaemonVersion string
	DaemonAddr    string
}

func (e *FeatureUnsupportedError) Error() string {
	msg := FeatureDisabledMessage(e.Feature)
	if strings.TrimSpace(e.DaemonVersion) != "" || strings.TrimSpace(e.DaemonAddr) != "" {
		return fmt.Sprintf("%s (connected daemon version=%q at %s)", msg, e.DaemonVersion, e.DaemonAddr)
	}
	return msg
}

// Unwrap lets errors.Is(err, ErrFeatureUnsupported) match every feature area.
func (e *FeatureUnsupportedError) Unwrap() error { return ErrFeatureUnsupported }

// ErrFeatureUnsupported is the sentinel for a capability gap on the connected daemon.
var ErrFeatureUnsupported = errors.New("daemon feature unsupported")

// IsFeatureUnsupported extracts the feature from an unsupported error.
func IsFeatureUnsupported(err error) (Feature, bool) {
	var fe *FeatureUnsupportedError
	if errors.As(err, &fe) {
		return fe.Feature, true
	}
	return "", errors.Is(err, ErrFeatureUnsupported)
}

// FeatureDisabledMessage is the single source of truth for disabled-state copy in Go and QML.
func FeatureDisabledMessage(f Feature) string {
	switch f {
	case FeatureExternalStreams:
		return "External torrent streaming is unavailable: this peerpolisd build does not expose the external stream RPCs. Upgrade peerpolisd to enable Tier 4 playback."
	case FeatureDebrid:
		return "Debrid handoff is unavailable: this peerpolisd build does not expose the Debrid stream RPCs. Providers can still be configured, but they will be ignored until peerpolisd is upgraded."
	case FeatureTransfers:
		return "Live transfer progress is unavailable from this peerpolisd build. Prefetch still works; readiness and byte counters are not reported."
	case FeatureGlobalShares:
		return "Global shared folders require peerpolisd with Milestone 12. This daemon is older; per-group share mounts still work."
	case FeatureStorageConfig:
		return "Daemon storage settings require peerpolisd with Milestone 12. Paths cannot be changed from this client on this daemon."
	case FeatureNetworkDiagnostics:
		return "Connection and tracker telemetry require peerpolisd 0.17.0 or newer. This daemon does not report them; NAT reachability, port mapping and swarm diagnostics remain available."
	case FeatureDebridSource:
		return "The Debrid source-peer role requires peerpolisd 0.18.0 or newer. This daemon does not expose the source RPCs; owner contribution and hash requests are unavailable until peerpolisd is upgraded."
	case FeatureLibrary:
		return "The unified content library requires peerpolisd 0.19.0 or newer. This daemon stores offline downloads client-side; upgrade peerpolisd to pin content in the daemon library."
	case FeatureArchive:
		return "Internet Archive search and downloads require peerpolisd 0.24.0 or newer (Core M20/M20.1). Upgrade peerpolisd to browse and download archive.org items."
	case FeatureYouTube:
		return "YouTube Music fallback search and downloads require peerpolisd 0.35.0 or newer (Core M20.3). Upgrade peerpolisd to enable YouTube Music sources."
	case FeatureLibraryCuration:
		return "Library curation (tag editing, artwork and duplicate merge) requires peerpolisd 0.56.0 or newer (Core M36). This daemon keeps its library read-only from the client."
	case FeatureContinuity:
		return "Cross-device continuity requires peerpolisd 0.55.0 or newer (Core M37.1). Update PeerPolis Core to see and continue playback from your other devices."
	case FeatureRemotePlayer:
		return "Remote playback control requires peerpolisd 0.58.0 or newer (Core M38). This daemon cannot accept commands for this player."
	default:
		return "This peerpolisd build does not support the requested feature. Upgrade peerpolisd."
	}
}

// Capabilities returns the cached snapshot for the current connection epoch.
func (c *Client) Capabilities() Capabilities {
	c.mu.RLock()
	defer c.mu.RUnlock()
	cp := Capabilities{
		Probed:         c.capabilities.Probed,
		DaemonVersion:  c.capabilities.DaemonVersion,
		ProbedAtUnixMS: c.capabilities.ProbedAtUnixMS,
		Features:       make(map[Feature]bool, len(AllFeatures)),
	}
	for _, f := range AllFeatures {
		cp.Features[f] = c.capabilities.Features != nil && c.capabilities.Features[f]
	}
	return cp
}

// SupportsFeature is a cached read for the current connection epoch. It never performs I/O;
// probing happens once per connection before daemon.status is emitted.
func (c *Client) SupportsFeature(_ context.Context, f Feature) bool {
	return c.Capabilities().Supports(f)
}

// SupportsExternalStreams is the hot-path capability read used by StreamResolver.
func (c *Client) SupportsExternalStreams() bool {
	return c.SupportsFeature(context.Background(), FeatureExternalStreams)
}

// SupportsTransfers reports whether WatchTransfers/GetTransferStatus are available.
func (c *Client) SupportsTransfers() bool {
	return c.SupportsFeature(context.Background(), FeatureTransfers)
}

// SupportsContinuity reports whether Get/PublishContinuityState are available.
func (c *Client) SupportsContinuity() bool {
	return c.SupportsFeature(context.Background(), FeatureContinuity)
}

// SupportsDebridStreams reports whether OpenDebridPublicStream is available.
func (c *Client) SupportsDebridStreams() bool {
	return c.SupportsFeature(context.Background(), FeatureDebrid)
}

// TrackerGroupMergeGuard reports the connected daemon's G6 merge-guard signal.
// Managed tracker injection stays gated unless this is true; an older daemon that
// does not expose the status field reports false.
func (c *Client) TrackerGroupMergeGuard() bool {
	st := c.Status()
	return st.Connected && st.TrackerGroupMergeGuard
}

// localDaemon reports whether the connected endpoint is local by construction.
// It is a heuristic: a tunneled daemon reached through loopback is indistinguishable.
func (c *Client) LocalDaemon() bool {
	st := c.Status()
	return isLocalDaemonAddr(st.GRPCAddr)
}

// isLocalDaemonAddr classifies unix sockets and loopback hosts as local.
func isLocalDaemonAddr(addr string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(addr))
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "unix://") || strings.HasPrefix(trimmed, "unix:") {
		return true
	}
	if i := strings.LastIndex(trimmed, "://"); i >= 0 {
		trimmed = trimmed[i+3:]
	}
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	host := trimmed
	if i := strings.LastIndex(host, ":"); i >= 0 && !strings.HasPrefix(host, "[") {
		host = host[:i]
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "", "127.0.0.1", "::1", "localhost", "0.0.0.0":
		return true
	}
	return strings.HasPrefix(host, "127.")
}

// probeCapabilities runs one minimal request per feature and caches the result for this
// connection epoch. It must be called after setConnectedStatus releases c.mu.
func (c *Client) probeCapabilities(ctx context.Context, svc pbv1.DaemonServiceClient, version string) {
	if svc == nil {
		return
	}
	// YouTube extraction can be slow on a loaded machine (the daemon allows up
	// to 20 s for the yt-dlp probe); give the probe batch enough room instead of
	// misclassifying a transient timeout as an old daemon.
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	type result struct {
		feature Feature
		ok      bool
	}
	type probe struct {
		feature Feature
		call    func(context.Context) error
	}
	// FeatureNetworkDiagnostics is intentionally absent from this list: the
	// mirrored Core M16 contract has neither the pagination request fields nor the
	// effective-limit echo that make the capability-first probe possible. Until
	// the client mirror advances to Core M17, the feature stays unsupported and
	// the Diagnostics view renders the upgrade message instead of empty tables.
	probes := []probe{
		{FeatureExternalStreams, func(ctx context.Context) error {
			_, err := svc.InspectExternalTorrent(ctx, &pbv1.InspectExternalTorrentRequest{})
			return err
		}},
		{FeatureTransfers, func(ctx context.Context) error {
			_, err := svc.GetTransferStatus(ctx, &pbv1.GetTransferStatusRequest{})
			return err
		}},
		{FeatureDebrid, func(ctx context.Context) error {
			_, err := svc.OpenDebridPublicStream(ctx, &pbv1.OpenDebridPublicStreamRequest{})
			return err
		}},
		{FeatureLibrary, func(ctx context.Context) error {
			_, err := svc.GetLibraryConfig(ctx, &pbv1.GetLibraryConfigRequest{})
			return err
		}},
		{FeatureArchive, func(ctx context.Context) error {
			_, err := svc.GetArchiveConfig(ctx, &pbv1.GetArchiveConfigRequest{})
			return err
		}},
		{FeatureYouTube, func(ctx context.Context) error {
			_, err := svc.ProbeYouTube(ctx, &pbv1.ProbeYouTubeRequest{})
			return err
		}},
		{FeatureGlobalShares, func(ctx context.Context) error {
			_, err := svc.ListGlobalShareMounts(ctx, &pbv1.ListGlobalShareMountsRequest{})
			return err
		}},
		{FeatureStorageConfig, func(ctx context.Context) error {
			_, err := svc.GetStorageConfig(ctx, &pbv1.GetStorageConfigRequest{})
			return err
		}},
		{FeatureDebridSource, func(ctx context.Context) error {
			// The only M18 RPC that is cheap, unary and succeeds while the role is
			// disabled. It separates "daemon too old" (Unimplemented) from "role
			// off" (enabled=false) without opening the fill stream.
			_, err := svc.GetDebridSourceInfo(ctx, &pbv1.GetDebridSourceInfoRequest{})
			return err
		}},
		{FeatureLibraryCuration, func(ctx context.Context) error {
			// Read-only M36 page: it proves the curation RPCs exist without writing.
			_, err := svc.ExportLibraryManifest(ctx, &pbv1.ExportLibraryManifestRequest{
				Section: pbv1.ManifestSection_MANIFEST_SECTION_TRACKS,
				Limit:   1,
			})
			return err
		}},
		{FeatureContinuity, func(ctx context.Context) error {
			// Cheap, unary, and successful even with no published state: it
			// separates "daemon predates M37.1" (Unimplemented) from an empty
			// account without touching the event log.
			_, err := svc.GetContinuityState(ctx, &pbv1.GetContinuityStateRequest{MaxAgeDays: 1})
			return err
		}},
		{FeatureRemotePlayer, func(ctx context.Context) error {
			// Cheap, unary, and successful even when the console is disabled:
			// it separates "daemon predates M38" (Unimplemented) from an
			// intentionally disabled console (enabled=false).
			_, err := svc.ListRemotePlayers(ctx, &pbv1.ListRemotePlayersRequest{})
			return err
		}},
	}

	results := make(chan result, len(probes)+1)
	run := func(p probe) {
		go func() {
			callTimeout := 2 * time.Second
			if p.feature == FeatureYouTube {
				callTimeout = 12 * time.Second
			}
			callCtx, callCancel := context.WithTimeout(probeCtx, callTimeout)
			defer callCancel()
			err := p.call(callCtx)
			if err == nil {
				results <- result{feature: p.feature, ok: true}
				return
			}
			code := status.Code(err)
			if code == codes.Unimplemented {
				results <- result{feature: p.feature, ok: false}
				return
			}
			if p.feature == FeatureDebridSource && code == codes.FailedPrecondition {
				// The handler exists but no source service is wired (e.g. an
				// embedded node without the role). Treat it as unsupported rather
				// than claiming a capability every call would fail.
				results <- result{feature: p.feature, ok: false}
				return
			}
			if code == codes.Unavailable || code == codes.DeadlineExceeded || code == codes.Canceled {
				// Ambiguous transport/probe failure. A daemon whose reported
				// version proves the feature exists must not be downgraded just
				// because one probe was slow (e.g. ProbeYouTube under CPU load).
				results <- result{feature: p.feature, ok: ambiguousProbeSupport(p.feature, version)}
				return
			}
			// Any other status proves the RPC exists (InvalidArgument, FailedPrecondition, ...).
			results <- result{feature: p.feature, ok: true}
		}()
	}

	for _, p := range probes {
		run(p)
	}

	// Capability-first Core M17 probe: request one connection and require the
	// effective limit to be echoed. An M16 daemon ignores the unknown request
	// field and reports 0. The landed M17 contract echoes the limit, so the probe
	// path decides; the version fallback below exists only for a Core M17+
	// contract that reports a known version but stops echoing the limit. It is
	// never used for a transport/ambiguous error or a legacy 0.10.0 sentinel.
	go func() {
		callCtx, callCancel := context.WithTimeout(probeCtx, 2*time.Second)
		defer callCancel()
		resp, err := svc.GetDiagnostics(callCtx, &pbv1.GetDiagnosticsRequest{ConnectionsLimit: 1})
		ok := err == nil && resp.GetConnectionsLimit() > 0
		if !ok && err == nil {
			if parsed, parsedOK := ParseDaemonVersion(version); parsedOK && !IsLegacyVersion(parsed) &&
				CompareCore(parsed, minVersionNetworkDiagnostics) >= 0 {
				ok = true
			}
		}
		results <- result{
			feature: FeatureNetworkDiagnostics,
			ok:      ok,
		}
	}()

	features := make(map[Feature]bool, len(AllFeatures))
	probeCount := len(probes) + 1
	for done := 0; done < probeCount; done++ {
		select {
		case res := <-results:
			features[res.feature] = res.ok
		case <-probeCtx.Done():
			done = probeCount
		}
	}
	for _, f := range AllFeatures {
		if _, ok := features[f]; !ok {
			features[f] = false
		}
	}

	c.mu.Lock()
	c.capabilities = Capabilities{
		Probed:         true,
		DaemonVersion:  version,
		ProbedAtUnixMS: time.Now().UTC().UnixMilli(),
		Features:       features,
	}
	c.status.Capabilities = c.capabilities
	c.status.CapabilityMessages = c.capabilities.Messages()
	c.status.Compatibility = EvaluateCompatibility(c.status.Connected, version, c.capabilities)
	c.mu.Unlock()
}

// resetCapabilities clears the snapshot on disconnect/reconnect.
func (c *Client) resetCapabilities() {
	c.mu.Lock()
	c.capabilities = Capabilities{Features: map[Feature]bool{}}
	c.status.Capabilities = c.capabilities
	c.status.CapabilityMessages = c.capabilities.Messages()
	c.status.Compatibility = EvaluateCompatibility(false, "", c.capabilities)
	c.mu.Unlock()
}

// ambiguousProbeSupport decides whether a probe that failed for transport/timing
// reasons should still count as supported. It only trusts the semantic version
// when the daemon reported a known, non-legacy version at or above the feature
// minimum; otherwise the feature stays unprobed.
func ambiguousProbeSupport(feature Feature, daemonVersion string) bool {
	min, known := FeatureMinimumVersion(feature)
	if !known {
		return false
	}
	parsed, ok := ParseDaemonVersion(daemonVersion)
	if !ok || IsLegacyVersion(parsed) {
		return false
	}
	return CompareCore(parsed, min) >= 0
}
