package app

import "testing"

func TestTelemetryFormatting(t *testing.T) {
	if got := formatSpeedText(2.5 * 1024 * 1024); got != "2.5 MiB/s" {
		t.Fatalf("speed: %q", got)
	}
	if got := formatBytesText(0, 0); got != "" {
		t.Fatalf("empty bytes: %q", got)
	}
	if got := formatETAText(100, 50); got != "2s" {
		t.Fatalf("eta: %q", got)
	}
	if got := stateText("buffering"); got != "Buffering" {
		t.Fatalf("state: %q", got)
	}
	if got := basenameOr("/home/user/track.flac", "Transfer"); got != "track.flac" {
		t.Fatalf("basename: %q", got)
	}
}
