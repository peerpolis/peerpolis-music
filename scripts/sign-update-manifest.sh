#!/usr/bin/env bash
# UI Milestone 68: sign or verify the detached Ed25519 signature of the update
# manifest. Run this on the offline release machine that holds the private key.
#
# Usage:
#   scripts/sign-update-manifest.sh sign   <manifest.json> <private-key-file>
#   scripts/sign-update-manifest.sh verify <manifest.json> <signature-file>
#
# Verification reads the pinned public key from UPDATE_PUBLIC_KEY_FILE (a file
# containing the base64 raw 32-byte Ed25519 public key).
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

case "${1:-}" in
  sign)
    [[ $# -eq 3 ]] || { echo "usage: $0 sign <manifest.json> <private-key-file>" >&2; exit 2; }
    manifest="$2"
    key="$3"
    [[ -f "$manifest" && -f "$key" ]] || { echo "sign: missing manifest or key file" >&2; exit 1; }
    ( cd "$ROOT_DIR" && go run ./go/cmd/updatesign -mode sign -in "$manifest" -key "$key" -out "${manifest}.sig" )
    ;;
  verify)
    [[ $# -eq 3 ]] || { echo "usage: $0 verify <manifest.json> <signature-file>" >&2; exit 2; }
    manifest="$2"
    signature="$3"
    public="${UPDATE_PUBLIC_KEY_FILE:-}"
    [[ -n "$public" && -f "$public" ]] || {
      echo "verify: set UPDATE_PUBLIC_KEY_FILE to the base64 public key file" >&2
      exit 2
    }
    ( cd "$ROOT_DIR" && go run ./go/cmd/updatesign -mode verify -in "$manifest" -sig "$signature" -pub "$public" )
    ;;
  *)
    echo "usage: $0 sign|verify ..." >&2
    exit 2
    ;;
esac
