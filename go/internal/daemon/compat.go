package daemon

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	CompatStateDisconnected = "disconnected"
	CompatStateUnknown      = "unknown"
	CompatStateLegacy       = "legacy"
	CompatStateOK           = "ok"
	CompatStateLimited      = "limited"
)

// SemVer is a parsed daemon semantic version. Precedence comparisons use only
// Major, Minor, and Patch; Prerelease and Build are kept as descriptive markers.
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
	Build      string
}

// String returns the bare MAJOR.MINOR.PATCH core string.
func (v SemVer) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// DaemonCompatibility is the JSON-serializable compatibility projection exposed
// inside daemon.status. Runtime capability probes remain authoritative; version
// comparison serves only as an explanation layer and never hard-fails calls.
type DaemonCompatibility struct {
	State           string   `json:"state"`
	DaemonVersion   string   `json:"daemon_version,omitempty"`
	ParsedVersion   string   `json:"parsed_version,omitempty"`
	Legacy          bool     `json:"legacy"`
	MissingFeatures []string `json:"missing_features,omitempty"`
	Message         string   `json:"message"`
}

var (
	semverCoreRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

	// Documented peerpolisd minimum versions by feature area (UI M17 §9.1).
	// External streams are pre-versioning (probe-only).
	minVersionDebrid             = SemVer{Major: 0, Minor: 11, Patch: 0}
	minVersionTransfers          = SemVer{Major: 0, Minor: 11, Patch: 0}
	minVersionGlobalShares       = SemVer{Major: 0, Minor: 12, Patch: 0}
	minVersionStorageConfig      = SemVer{Major: 0, Minor: 12, Patch: 0}
	minVersionNetworkDiagnostics = SemVer{Major: 0, Minor: 17, Patch: 0}
	minVersionDebridSource       = SemVer{Major: 0, Minor: 18, Patch: 0}
	minVersionLibrary            = SemVer{Major: 0, Minor: 19, Patch: 0}
	minVersionArchive            = SemVer{Major: 0, Minor: 24, Patch: 0}
	minVersionYouTube            = SemVer{Major: 0, Minor: 35, Patch: 0}
	// minVersionGroupDiscovery is Core M18.4 (group-scoped signed source-peer
	// discovery). It is a version gate only because an M18.3 daemon answers the
	// discovery RPC with no group fields, which is indistinguishable on the wire
	// from an M18.4 daemon with empty group lists.
	minVersionGroupDiscovery = SemVer{Major: 0, Minor: 23, Patch: 0}
	// minVersionGroupChannelState is Core M18.4.2 (per-group discovery channel
	// state). The additive proto fields are indistinguishable from absent on the
	// wire, so an older daemon that ignores them must be detected by version.
	minVersionGroupChannelState = SemVer{Major: 0, Minor: 30, Patch: 0}
	// minVersionDiscoveryKeyScopedPatch is Core M18.4.1
	// (SetDebridSourceDiscoveryConfig patches only the four discovery keys of
	// [source], preserving any pending policy change awaiting restart).
	minVersionDiscoveryKeyScopedPatch = SemVer{Major: 0, Minor: 29, Patch: 0}
	// minVersionLibraryPolicy is Core M19.3 (structured library auto-promotion
	// policy & unified auto_cache budget authority).
	minVersionLibraryPolicy = SemVer{Major: 0, Minor: 31, Patch: 0}
	// minVersionLibraryPromotionTelemetry is Core M19.4 (library promotion and
	// deduplication telemetry in GetDiagnosticsResponse.library_promotion).
	minVersionLibraryPromotionTelemetry = SemVer{Major: 0, Minor: 32, Patch: 0}
	// minVersionAudioQuality is Core M21 (probed audio codec, bitrate, sample rate,
	// bit depth, and channel count on SearchHit, LibraryItemInfo, Archive, and YouTube).
	minVersionAudioQuality = SemVer{Major: 0, Minor: 36, Patch: 0}
	// minVersionYouTubeOfficial is Core M24 (YouTube Music official ATV/OMV video_type,
	// official_album signal, InnerTube WEB_REMIX search/browse, and studio/live filtering).
	minVersionYouTubeOfficial = SemVer{Major: 0, Minor: 39, Patch: 0}
	// minVersionContinuity is Core M37.1 (durable cross-device continuity:
	// Publish/GetContinuityState and CONTINUITY_STATE self-group events).
	minVersionRemotePlayer = SemVer{Major: 0, Minor: 58, Patch: 0}
	minVersionContinuity   = SemVer{Major: 0, Minor: 55, Patch: 0}

	// Non-probed protocol milestones documented for reference:
	//   Tracker inspection (InspectExternalTorrent.trackers / tracker_group_merge_guard): 0.13.0
	//   CloseTransfer (detected at call time via ErrCloseTransferUnsupported): 0.14.0
	//   Discography selective inspect/isolation (Core M27, audio_only +
	//   allowed_file_indices): 0.42.0 — never gated by version; the capability is
	//   probed through the request fields themselves (UI M58 removed the dead
	//   minVersionDiscographySelect constant).
)

// ParseDaemonVersion leniently extracts MAJOR.MINOR.PATCH from a peerpolisd
// version string, tolerating an optional leading v/V, trailing tokens,
// -prerelease, and +build suffixes.
func ParseDaemonVersion(raw string) (SemVer, bool) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return SemVer{}, false
	}
	token := fields[0]
	if strings.HasPrefix(token, "v") || strings.HasPrefix(token, "V") {
		token = token[1:]
	}

	var build string
	if idx := strings.IndexByte(token, '+'); idx >= 0 {
		build = token[idx+1:]
		token = token[:idx]
	}

	var prerelease string
	if idx := strings.IndexByte(token, '-'); idx >= 0 {
		prerelease = token[idx+1:]
		token = token[:idx]
	}

	m := semverCoreRE.FindStringSubmatch(token)
	if m == nil {
		return SemVer{}, false
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return SemVer{}, false
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return SemVer{}, false
	}
	patch, err := strconv.Atoi(m[3])
	if err != nil {
		return SemVer{}, false
	}
	return SemVer{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: prerelease,
		Build:      build,
	}, true
}

// CompareCore compares only MAJOR.MINOR.PATCH, ignoring prerelease and build
// metadata (so +dev/-dev channel markers do not invert ordering).
func CompareCore(a, b SemVer) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	return 0
}

// IsLegacyVersion reports whether v matches the pre-M15 peerpolisd sentinel
// (0.10.0, with or without -dev/+dev). All pre-M15 core milestones reported
// 0.10.0-dev regardless of feature set, so it must never be used to claim a
// daemon is too old.
func IsLegacyVersion(v SemVer) bool {
	return v.Major == 0 && v.Minor == 10 && v.Patch == 0
}

// GroupDiscoveryVersionSupported reports whether the connected peerpolisd
// version is new enough for Core M18.4 group-scoped discovery. Runtime probes
// remain authoritative for signed discovery itself; this gate exists because an
// older daemon silently ignores the discovery group fields. `known` is false
// when the version string cannot be parsed, in which case callers must not claim
// the feature works.
func GroupDiscoveryVersionSupported(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionGroupDiscovery) >= 0, true
}

// GroupChannelStateSupported reports whether the connected peerpolisd reports
// Core M18.4.2 per-group discovery channel state. Like the M18.4 gate this is a
// version check because an older daemon silently ignores the additive
// group_channels fields, which is indistinguishable from a newer daemon with no
// configured groups. `known` is false when the version cannot be parsed, in
// which case callers must not claim runtime state.
func GroupChannelStateSupported(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionGroupChannelState) >= 0, true
}

// DiscoverySavePreservesPendingSourceConfig reports whether the connected
// peerpolisd version preserves pending [source] policy changes across a
// discovery save (Core M18.4.1, >= 0.29.0). When known is false, callers must
// keep the conservative client re-apply workaround.
func DiscoverySavePreservesPendingSourceConfig(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionDiscoveryKeyScopedPatch) >= 0, true
}

// LibraryPolicyVersionSupported reports whether the connected peerpolisd
// version supports Core M19.3 library auto-promotion policy controls. `known`
// is false when the version string cannot be parsed.
func LibraryPolicyVersionSupported(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionLibraryPolicy) >= 0, true
}

// LibraryPromotionTelemetryVersionSupported reports whether the connected
// peerpolisd version supports Core M19.4 library promotion telemetry in
// GetDiagnosticsResponse. `known` is false when the version string cannot be
// parsed.
func LibraryPromotionTelemetryVersionSupported(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionLibraryPromotionTelemetry) >= 0, true
}

// AudioQualityTelemetryVersionSupported reports whether the connected peerpolisd
// version exposes Core M21 audio quality metadata (codec, bitrate_kbps,
// sample_rate_hz, bit_depth, channels). `known` is false when unparseable.
func AudioQualityTelemetryVersionSupported(raw string) (supported bool, known bool) {
	parsed, ok := ParseDaemonVersion(raw)
	if !ok {
		return false, false
	}
	return CompareCore(parsed, minVersionAudioQuality) >= 0, true
}

// FeatureMinimumVersion returns the documented minimum peerpolisd version for
// a probed feature, or false when the feature is probe-only.
func FeatureMinimumVersion(f Feature) (SemVer, bool) {
	switch f {
	case FeatureDebrid:
		return minVersionDebrid, true
	case FeatureTransfers:
		return minVersionTransfers, true
	case FeatureGlobalShares:
		return minVersionGlobalShares, true
	case FeatureStorageConfig:
		return minVersionStorageConfig, true
	case FeatureNetworkDiagnostics:
		return minVersionNetworkDiagnostics, true
	case FeatureDebridSource:
		return minVersionDebridSource, true
	case FeatureLibrary:
		return minVersionLibrary, true
	case FeatureArchive:
		return minVersionArchive, true
	case FeatureYouTube:
		return minVersionYouTube, true
	case FeatureContinuity:
		return minVersionContinuity, true
	case FeatureRemotePlayer:
		return minVersionRemotePlayer, true
	default:
		return SemVer{}, false
	}
}

// FeatureMessageForVersion builds the disabled-state copy for an unavailable
// feature, appending a version upgrade hint only when the daemon reported a
// known, non-legacy SemVer strictly below the feature's minimum version.
func FeatureMessageForVersion(f Feature, daemonVersion string) string {
	base := FeatureDisabledMessage(f)
	minVer, hasMin := FeatureMinimumVersion(f)
	if !hasMin {
		return base
	}
	parsed, ok := ParseDaemonVersion(daemonVersion)
	if !ok || IsLegacyVersion(parsed) {
		return base
	}
	if CompareCore(parsed, minVer) < 0 {
		return fmt.Sprintf("%s (Connected peerpolisd reports %s; this feature requires peerpolisd %s or newer.)",
			base, strings.TrimSpace(daemonVersion), minVer.String())
	}
	return base
}

// EvaluateCompatibility computes the single-line compatibility summary for
// daemon.status and Settings -> About. Probes remain authoritative.
func EvaluateCompatibility(connected bool, daemonVersion string, caps Capabilities) DaemonCompatibility {
	if !connected {
		return DaemonCompatibility{
			State:   CompatStateDisconnected,
			Message: "Daemon disconnected.",
		}
	}

	trimmed := strings.TrimSpace(daemonVersion)
	var missing []string
	if caps.Probed {
		for _, f := range AllFeatures {
			if !caps.Supports(f) {
				missing = append(missing, string(f))
			}
		}
	}

	parsed, ok := ParseDaemonVersion(trimmed)
	if !ok {
		return DaemonCompatibility{
			State:           CompatStateUnknown,
			DaemonVersion:   trimmed,
			Legacy:          false,
			MissingFeatures: missing,
			Message:         "peerpolisd did not report a parseable version; features are probed individually.",
		}
	}

	if IsLegacyVersion(parsed) {
		return DaemonCompatibility{
			State:           CompatStateLegacy,
			DaemonVersion:   trimmed,
			ParsedVersion:   parsed.String(),
			Legacy:          true,
			MissingFeatures: missing,
			Message:         fmt.Sprintf("Legacy peerpolisd build (reports %s); features are probed individually.", trimmed),
		}
	}

	if len(missing) > 0 {
		return DaemonCompatibility{
			State:           CompatStateLimited,
			DaemonVersion:   trimmed,
			ParsedVersion:   parsed.String(),
			Legacy:          false,
			MissingFeatures: missing,
			Message:         fmt.Sprintf("Limited: %d feature(s) unavailable on peerpolisd %s.", len(missing), trimmed),
		}
	}

	return DaemonCompatibility{
		State:         CompatStateOK,
		DaemonVersion: trimmed,
		ParsedVersion: parsed.String(),
		Legacy:        false,
		Message:       fmt.Sprintf("Compatible with peerpolisd %s.", trimmed),
	}
}
