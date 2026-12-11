package debuglog

import "testing"

// UI Milestone 68: the diagnostics bundle commands carry the whole bundle in
// both directions, so traces and exports must never retain them.
func TestM68BundleCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"diagnostics.bundle.preview", "diagnostics.bundle.save"} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("%s must be a sensitive command", cmd)
		}
	}
	if IsSensitiveCommand("update.check") {
		t.Fatal("update.check carries no user data and should stay traceable")
	}
}
