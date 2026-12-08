#!/usr/bin/env bash
# Prints a writable ccache directory or exits non-zero if ccache is unavailable.
# Prefers an existing writable CCACHE_DIR / XDG cache, falling back to the
# sibling workspace root (../.ccache) or repo-local build/.ccache inside
# read-only sandboxes so worktrees share compiled objects safely.
set -euo pipefail

command -v ccache >/dev/null 2>&1 || exit 1

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PARENT_CACHE="$(cd "${REPO}/.." && pwd)/.ccache"
LOCAL_CACHE="${REPO}/build/.ccache"
DEFAULT_CACHE="${CCACHE_DIR:-${XDG_CACHE_HOME:-${HOME}/.cache}/ccache}"

is_writable_dir() {
  local d="$1"
  mkdir -p "${d}/tmp" 2>/dev/null || return 1
  local probe="${d}/tmp/.write-test.$$"
  { : > "${probe}"; } 2>/dev/null || return 1
  rm -f "${probe}"
  return 0
}

for candidate in "${DEFAULT_CACHE}" "${PARENT_CACHE}" "${LOCAL_CACHE}"; do
  if is_writable_dir "${candidate}"; then
    printf '%s\n' "${candidate}"
    exit 0
  fi
done

exit 1
