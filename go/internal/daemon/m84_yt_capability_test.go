package daemon

import "testing"

// The YouTube capability probe can time out while the daemon still reports a
// version that proves the feature exists; it must not be downgraded.
func TestYouTubeAmbiguousProbeUsesVersionFallback(t *testing.T) {
	if !ambiguousProbeSupport(FeatureYouTube, "0.61.0+dev") {
		t.Fatal("0.61.0 must keep YouTube supported on a transient probe failure")
	}
	if ambiguousProbeSupport(FeatureYouTube, "0.30.0") {
		t.Fatal("0.30.0 predates the YouTube minimum and must stay unsupported")
	}
	if ambiguousProbeSupport(FeatureYouTube, "0.10.0-dev") {
		t.Fatal("legacy sentinel must stay unsupported")
	}
	if !ambiguousProbeSupport(FeatureContinuity, "0.61.0") {
		t.Fatal("version fallback should work for other features too")
	}
}
