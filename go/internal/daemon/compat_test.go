package daemon

import (
	"strings"
	"testing"
)

func TestParseDaemonVersion(t *testing.T) {
	t.Parallel()

	valid := []struct {
		raw      string
		wantCore string
		legacy   bool
	}{
		{"0.10.0-dev", "0.10.0", true},
		{"0.10.0", "0.10.0", true},
		{"0.10.0+dev", "0.10.0", true},
		{"v0.10.0-dev", "0.10.0", true},
		{"0.11.0", "0.11.0", false},
		{"0.14.0", "0.14.0", false},
		{"0.15.0+dev", "0.15.0", false},
		{"v0.15.0", "0.15.0", false},
		{"V1.2.3+dev (commit abc)", "1.2.3", false},
	}
	for _, tc := range valid {
		got, ok := ParseDaemonVersion(tc.raw)
		if !ok {
			t.Fatalf("ParseDaemonVersion(%q) failed, want %s", tc.raw, tc.wantCore)
		}
		if got.String() != tc.wantCore {
			t.Fatalf("ParseDaemonVersion(%q) = %s, want %s", tc.raw, got.String(), tc.wantCore)
		}
		if IsLegacyVersion(got) != tc.legacy {
			t.Fatalf("IsLegacyVersion(%q) = %v, want %v", tc.raw, IsLegacyVersion(got), tc.legacy)
		}
	}

	invalid := []string{"", "   ", "0.15", "junk", "v", "0.01.0", "1.2.3.4"}
	for _, raw := range invalid {
		if got, ok := ParseDaemonVersion(raw); ok {
			t.Fatalf("ParseDaemonVersion(%q) unexpectedly succeeded: %+v", raw, got)
		}
	}
}

func TestCompareCoreIgnoresChannelMarkers(t *testing.T) {
	t.Parallel()

	a, _ := ParseDaemonVersion("0.15.0+dev")
	b, _ := ParseDaemonVersion("0.15.0")
	c, _ := ParseDaemonVersion("0.15.0-dev")
	d, _ := ParseDaemonVersion("0.14.0")

	if CompareCore(a, b) != 0 || CompareCore(b, c) != 0 {
		t.Fatalf("expected core equality across +dev/bare/-dev, got a-b=%d b-c=%d", CompareCore(a, b), CompareCore(b, c))
	}
	if CompareCore(d, b) >= 0 || CompareCore(b, d) <= 0 {
		t.Fatalf("expected 0.14.0 < 0.15.0")
	}
}

func TestFeatureMessageForVersionRespectsLegacyAndMinimums(t *testing.T) {
	t.Parallel()

	// Legacy sentinel must never receive a "requires peerpolisd ..." hint.
	legacyMsg := FeatureMessageForVersion(FeatureGlobalShares, "0.10.0-dev")
	if strings.Contains(legacyMsg, "Connected peerpolisd reports") {
		t.Fatalf("legacy sentinel must not trigger too-old hint: %q", legacyMsg)
	}

	// Known older version strictly below 0.12.0 receives the upgrade hint.
	oldMsg := FeatureMessageForVersion(FeatureGlobalShares, "0.11.0")
	if !strings.Contains(oldMsg, "requires peerpolisd 0.12.0 or newer") {
		t.Fatalf("expected upgrade hint for 0.11.0 global_shares, got %q", oldMsg)
	}

	// Known version >= 0.12.0 keeps generic message (not "too old").
	currentMsg := FeatureMessageForVersion(FeatureGlobalShares, "0.15.0+dev")
	if strings.Contains(currentMsg, "requires peerpolisd 0.12.0 or newer") {
		t.Fatalf("0.15.0+dev must not trigger too-old hint: %q", currentMsg)
	}

	// Unknown/unparseable version keeps generic message.
	unknownMsg := FeatureMessageForVersion(FeatureDebrid, "junk")
	if strings.Contains(unknownMsg, "Connected peerpolisd reports") {
		t.Fatalf("unparseable version must not trigger too-old hint: %q", unknownMsg)
	}

	// External streams are probe-only (no documented minimum).
	extMsg := FeatureMessageForVersion(FeatureExternalStreams, "0.9.0")
	if strings.Contains(extMsg, "Connected peerpolisd reports") {
		t.Fatalf("probe-only feature must not trigger version hint: %q", extMsg)
	}
}

func TestEvaluateCompatibilityStates(t *testing.T) {
	t.Parallel()

	allOK := Capabilities{
		Probed: true,
		Features: map[Feature]bool{
			FeatureExternalStreams:    true,
			FeatureTransfers:          true,
			FeatureDebrid:             true,
			FeatureGlobalShares:       true,
			FeatureStorageConfig:      true,
			FeatureNetworkDiagnostics: true,
			FeatureDebridSource:       true,
			FeatureLibrary:            true,
			FeatureArchive:            true,
			FeatureYouTube:            true,
			FeatureLibraryCuration:    true,
			FeatureContinuity:         true,
			FeatureRemotePlayer:       true,
		},
	}
	missingTwo := Capabilities{
		Probed: true,
		Features: map[Feature]bool{
			FeatureExternalStreams:    true,
			FeatureTransfers:          true,
			FeatureDebrid:             true,
			FeatureGlobalShares:       false,
			FeatureStorageConfig:      false,
			FeatureNetworkDiagnostics: true,
			FeatureDebridSource:       true,
			FeatureLibrary:            true,
			FeatureArchive:            true,
			FeatureYouTube:            true,
			FeatureLibraryCuration:    true,
			FeatureContinuity:         true,
			FeatureRemotePlayer:       true,
		},
	}

	dis := EvaluateCompatibility(false, "", Capabilities{})
	if dis.State != CompatStateDisconnected || dis.Message != "Daemon disconnected." {
		t.Fatalf("unexpected disconnected compat: %+v", dis)
	}

	okCompat := EvaluateCompatibility(true, "0.58.0+dev", allOK)
	if okCompat.State != CompatStateOK || okCompat.ParsedVersion != "0.58.0" || okCompat.Legacy {
		t.Fatalf("unexpected ok compat: %+v", okCompat)
	}
	if okCompat.Message != "Compatible with peerpolisd 0.58.0+dev." {
		t.Fatalf("unexpected ok message: %q", okCompat.Message)
	}

	lim := EvaluateCompatibility(true, "0.11.0", missingTwo)
	if lim.State != CompatStateLimited || len(lim.MissingFeatures) != 2 {
		t.Fatalf("unexpected limited compat: %+v", lim)
	}
	if lim.Message != "Limited: 2 feature(s) unavailable on peerpolisd 0.11.0." {
		t.Fatalf("unexpected limited message: %q", lim.Message)
	}

	leg := EvaluateCompatibility(true, "0.10.0-dev", allOK)
	if leg.State != CompatStateLegacy || !leg.Legacy || leg.ParsedVersion != "0.10.0" {
		t.Fatalf("unexpected legacy compat: %+v", leg)
	}
	if leg.Message != "Legacy peerpolisd build (reports 0.10.0-dev); features are probed individually." {
		t.Fatalf("unexpected legacy message: %q", leg.Message)
	}

	unk := EvaluateCompatibility(true, "custom-build", allOK)
	if unk.State != CompatStateUnknown || unk.Legacy {
		t.Fatalf("unexpected unknown compat: %+v", unk)
	}
	if unk.Message != "peerpolisd did not report a parseable version; features are probed individually." {
		t.Fatalf("unexpected unknown message: %q", unk.Message)
	}
}

// TestCompatGroupDiscoveryMinVersion covers the Core M18.4 gate used by the
// group-scoped discovery selector (UI M26.6).
func TestCompatGroupDiscoveryMinVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.22.0", false, true},
		{"0.23.0", true, true},
		{"0.23.0+dev", true, true},
		{"0.28.0+dev", true, true},
		{"v0.24.0", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"garbage", false, false},
	}
	for _, tc := range cases {
		supported, known := GroupDiscoveryVersionSupported(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("GroupDiscoveryVersionSupported(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}

// TestCompatGroupChannelStateMinVersion covers the Core M18.4.2 gate used by
// the group discovery runtime-state projection (UI M26.6.1).
func TestCompatGroupChannelStateMinVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.29.0", false, true},
		{"0.30.0", true, true},
		{"0.30.0+dev", true, true},
		{"0.28.0+dev", false, true},
		{"v0.31.0", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"garbage", false, false},
	}
	for _, tc := range cases {
		supported, known := GroupChannelStateSupported(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("GroupChannelStateSupported(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}

// TestCompatDiscoverySavePreservesPendingSourceConfig covers the Core M18.4.1
// gate used to skip the redundant [source] policy re-apply on >= 0.29.0 daemons
// (UI M26.6.2).
func TestCompatDiscoverySavePreservesPendingSourceConfig(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.23.0", false, true},
		{"0.28.0", false, true},
		{"0.28.9", false, true},
		{"0.29.0", true, true},
		{"0.29.0+dev", true, true},
		{"v0.29.0", true, true},
		{"0.30.0", true, true},
		{"0.33.0", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"unknown", false, false},
		{"garbage", false, false},
	}
	for _, tc := range cases {
		supported, known := DiscoverySavePreservesPendingSourceConfig(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("DiscoverySavePreservesPendingSourceConfig(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}

func TestCompatAudioQualityTelemetry(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw       string
		supported bool
		known     bool
	}{
		{"0.35.0", false, true},
		{"0.35.9", false, true},
		{"0.36.0", true, true},
		{"0.36.0+dev", true, true},
		{"v0.37.0", true, true},
		{"0.10.0-dev", false, true},
		{"", false, false},
		{"garbage", false, false},
	}
	for _, tc := range cases {
		supported, known := AudioQualityTelemetryVersionSupported(tc.raw)
		if supported != tc.supported || known != tc.known {
			t.Fatalf("AudioQualityTelemetryVersionSupported(%q) = (%v, %v), want (%v, %v)",
				tc.raw, supported, known, tc.supported, tc.known)
		}
	}
}
