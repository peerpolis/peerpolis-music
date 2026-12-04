#!/usr/bin/env bash
# Bumps repository-root VERSION to a strictly greater bare SemVer and
# regenerates committed derived version files (go/internal/version/version_gen.go
# and android/version.properties). Never edits CHANGELOG.md or metainfo prose.
#
# Usage:
#   scripts/bump-version.sh <MAJOR.MINOR.PATCH>
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

if [[ $# -ne 1 ]]; then
  printf 'usage: %s <MAJOR.MINOR.PATCH>\n' "$0" >&2
  exit 2
fi

NEW_VERSION="$1"
if [[ ! "$NEW_VERSION" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  printf 'bump-version: ERROR: new version must be bare MAJOR.MINOR.PATCH (got %q); no leading v, -dev, or +dev\n' "$NEW_VERSION" >&2
  exit 1
fi

IFS='.' read -r new_maj new_min new_pat <<<"$NEW_VERSION"
if (( new_min >= 1000 || new_pat >= 1000 )); then
  printf 'bump-version: ERROR: minor (%d) and patch (%d) must be < 1000 for Android versionCode formula\n' "$new_min" "$new_pat" >&2
  exit 1
fi
if (( new_maj == 0 && new_min == 0 && new_pat == 0 )); then
  printf 'bump-version: ERROR: version must be greater than 0.0.0\n' >&2
  exit 1
fi

VERSION_PATH="$ROOT_DIR/VERSION"
if [[ -f "$VERSION_PATH" ]]; then
  CUR_VERSION="$(sed -n '1p' "$VERSION_PATH")"
  if [[ "$CUR_VERSION" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    IFS='.' read -r cur_maj cur_min cur_pat <<<"$CUR_VERSION"
    cur_code=$(( cur_maj * 1000000 + cur_min * 1000 + cur_pat ))
    new_code=$(( new_maj * 1000000 + new_min * 1000 + new_pat ))
    if (( new_code <= cur_code )); then
      printf 'bump-version: ERROR: new version %s must be strictly greater than current VERSION %s\n' "$NEW_VERSION" "$CUR_VERSION" >&2
      exit 1
    fi
  fi
fi

printf '%s\n' "$NEW_VERSION" > "$VERSION_PATH"

if [[ -n "${PEERPOLIS_VERSIONGEN_CMD:-}" ]]; then
  ( cd "$ROOT_DIR" && $PEERPOLIS_VERSIONGEN_CMD )
else
  ( cd "$ROOT_DIR" && go run ./go/internal/version/versiongen )
fi

cat <<EOF
bump-version: updated VERSION to ${NEW_VERSION} and regenerated committed version files.
Next human steps:
  1. Add '## [${NEW_VERSION}] - YYYY-MM-DD' to CHANGELOG.md
  2. Add '<release version="${NEW_VERSION}" date="YYYY-MM-DD">' to packaging/linux/org.peerpolis.music.metainfo.xml
  3. Run 'make version-check' and 'make version-check-test'
EOF
