package debuglog

import "testing"

func TestM70RemoteCommandsAreSensitive(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"remote.player.get", "remote.player.set", "remote.player.consentGrant",
		"remote.player.consentDeny", "remote.player.consentRevoke", "remote.player.consentRevokeAll",
		"remote.player.statePublish", "remote.player.ownerInput", "remote.player.result",
	} {
		if !IsSensitiveCommand(cmd) {
			t.Fatalf("expected %q to be a sensitive command", cmd)
		}
	}
}
