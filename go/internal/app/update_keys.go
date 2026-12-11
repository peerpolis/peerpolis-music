package app

import "crypto/ed25519"

// UI Milestone 68: pinned Ed25519 public keys for the signed update manifest.
//
// The map is intentionally empty at landing: no release-signing key exists in
// this repository yet, so every check reports "unverified" instead of claiming
// a signature that was never verified. The release-signing follow-up adds the
// base64-decoded public key(s) keyed by the manifest's key_id, generated
// offline by the release manager (see RELEASING.md).
var releaseUpdateKeys = map[string]ed25519.PublicKey{}
