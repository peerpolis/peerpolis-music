package app

import (
	"crypto/ed25519"
	"encoding/base64"
)

// UI Milestone 68: pinned Ed25519 public keys for the signed update manifest.
//
// The first release key was provisioned offline by the release manager and only
// its public half lives here. The private key never enters the repository, CI
// or a build artifact. A manifest names its key_id; a signature verifies only
// when that id maps to one of these keys. Until a release publishes a signed
// update-manifest.json + .sig, the check honestly reports "unverified" (no
// manifest) or "not_published" (no release asset yet).
//
// Rotation: add the new public key under a new key_id, keep the old entry for
// one release cycle, then remove it. Never reuse a key_id for a different key.
const updateReleaseKeyID = "ppmusic-release-2026"

// updateReleasePublicKeyB64 is the base64 raw 32-byte Ed25519 public key.
// OpenSSH fingerprint for the same key (for the release manager):
// SHA256:FHIqOQLK3WX0KacRRCuLyIy7+XSlQ6+vOTvJHy2y66M
const updateReleasePublicKeyB64 = "sS6RHPzJsVVOV84MWLv0chXWQFHYyXdqO8TC8Q0Q6Og="

var releaseUpdateKeys = loadReleaseUpdateKeys()

func loadReleaseUpdateKeys() map[string]ed25519.PublicKey {
	raw, err := base64.StdEncoding.DecodeString(updateReleasePublicKeyB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return map[string]ed25519.PublicKey{}
	}
	return map[string]ed25519.PublicKey{
		updateReleaseKeyID: ed25519.PublicKey(raw),
	}
}
