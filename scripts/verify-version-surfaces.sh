#!/usr/bin/env bash
# Runtime verification of the built peerpolis-music binary --version surface.
#
# Usage:
#   scripts/verify-version-surfaces.sh [--release] [--binary <path>]
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BINARY="$ROOT_DIR/build/ui/peerpolis-music"
RELEASE_MODE=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --release)
      RELEASE_MODE=1
      shift
      ;;
    --binary)
      if [[ $# -lt 2 ]]; then
        printf 'verify-version-surfaces: ERROR: --binary requires a path\n' >&2
        exit 2
      fi
      BINARY="$2"
      shift 2
      ;;
    -h|--help)
      sed -n '2,6p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      printf 'verify-version-surfaces: ERROR: unknown argument: %s\n' "$1" >&2
      exit 2
      ;;
  esac
done

if [[ ! -f "$ROOT_DIR/VERSION" ]]; then
  printf 'verify-version-surfaces: ERROR: VERSION not found at %s\n' "$ROOT_DIR/VERSION" >&2
  exit 1
fi

VERSION_VALUE="$(sed -n '1p' "$ROOT_DIR/VERSION")"
if [[ ! "$VERSION_VALUE" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  printf 'verify-version-surfaces: ERROR: invalid VERSION %q\n' "$VERSION_VALUE" >&2
  exit 1
fi

if [[ ! -x "$BINARY" ]]; then
  printf 'verify-version-surfaces: ERROR: binary not found or not executable: %s\n' "$BINARY" >&2
  exit 1
fi

if [[ "$RELEASE_MODE" -eq 1 ]]; then
  WANT="peerpolis-music ${VERSION_VALUE}"
else
  WANT="peerpolis-music ${VERSION_VALUE}+dev"
fi

GOT="$("$BINARY" --version)"
if [[ "$GOT" != "$WANT" ]]; then
  printf 'verify-version-surfaces: ERROR: %s --version printed %q, want %q\n' "$BINARY" "$GOT" "$WANT" >&2
  exit 1
fi

printf 'verify-version-surfaces: OK (%s)\n' "$GOT"
