package app

import "testing"

// UI M62: offline-available and playing content must never be Active, and every
// consumer (tabs, counts, badges) must read the same classifier.

func TestM62ClassifierExcludesOfflineAndPlayingItems(t *testing.T) {
	row := map[string]any{"state": "active", "total_tracks": 12, "completed_tracks": 12}
	if got := effectiveDownloadTab(downloadTabActive, row); got != downloadTabCompleted {
		t.Fatalf("fully downloaded active row = %s, want completed", got)
	}
	explicit := map[string]any{"state": "active", "available_offline": true}
	if got := effectiveDownloadTab(downloadTabActive, explicit); got != downloadTabCompleted {
		t.Fatalf("available_offline row = %s, want completed", got)
	}
	playing := map[string]any{"state": "active", "completed_tracks": 9, "total_tracks": 9}
	if got := effectiveDownloadTab(downloadTabActive, playing); got != downloadTabCompleted {
		t.Fatalf("playing/complete row = %s, want completed", got)
	}
	// A genuine in-flight download stays active.
	inFlight := map[string]any{"state": "active", "total_tracks": 12, "completed_tracks": 3}
	if got := effectiveDownloadTab(downloadTabActive, inFlight); got != downloadTabActive {
		t.Fatalf("in-flight row = %s, want active", got)
	}
}

func TestM62ActiveCountsAndBadgesShareClassifier(t *testing.T) {
	cases := []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"state": "active", "completed_tracks": 4, "total_tracks": 4}, "available"},
		{map[string]any{"direction": "up", "state": "seeding"}, "seeding"},
		{map[string]any{"state": "active", "completed_tracks": 1, "total_tracks": 4}, "active"},
		{map[string]any{"state": "paused", "completed_tracks": 1, "total_tracks": 4}, "paused"},
		{map[string]any{"state": "completed"}, "completed"},
		{map[string]any{"state": "failed"}, "failed"},
	}
	for i, tc := range cases {
		if got := transferClassFor(tc.row); got != tc.want {
			t.Fatalf("case %d: class = %s, want %s", i, got, tc.want)
		}
	}
	// The row projection used by transfers.list carries the class without mutating input.
	out := withTransferClass(map[string]any{"state": "active", "completed_tracks": 2, "total_tracks": 2})
	if out["transfer_class"] != "available" {
		t.Fatalf("withTransferClass = %v", out["transfer_class"])
	}
}
