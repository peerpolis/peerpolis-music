#!/usr/bin/env bash
# Post-commit build for the peerpolis-music repository.
#
# Rebuilds the testable local artifacts after a commit lands:
#   build/lib/libmusiccore.so    (Go C-shared core)
#   build/ui/peerpolis-music     (thin Qt6/QML desktop app)
# A log is written to build/hooks/post-commit-build.log.
#
# Environment:
#   PEERPOLIS_SKIP_POST_COMMIT_BUILD=1   Skip everything (emergency only).
#   PEERPOLIS_POST_COMMIT_BUILD_UI=0     Rebuild only libmusiccore.so, skip the Qt app.
set -euo pipefail

REPO="$(git rev-parse --show-toplevel)"
cd "${REPO}"

if [[ "${PEERPOLIS_SKIP_POST_COMMIT_BUILD:-0}" == "1" ]]; then
  echo "post-commit: build skipped (PEERPOLIS_SKIP_POST_COMMIT_BUILD=1)."
  exit 0
fi

LOG_DIR="build/hooks"
LOG="${LOG_DIR}/post-commit-build.log"
mkdir -p "${LOG_DIR}"

# Go's build cache normally lives outside the repository. Fall back to a
# repo-local cache when it is not writable (read-only sandboxes, CI, etc.).
go_cache="${GOCACHE:-$(go env GOCACHE 2>/dev/null || true)}"
if [[ -z "${go_cache}" ]] || ! mkdir -p "${go_cache}" 2>/dev/null || [[ ! -w "${go_cache}" ]]; then
  go_cache="${REPO}/.gocache"
  mkdir -p "${go_cache}"
fi
export GOCACHE="${go_cache}"

build_ui="${PEERPOLIS_POST_COMMIT_BUILD_UI:-1}"
status=0
{
  echo "post-commit build at $(git rev-parse --short HEAD) ($(git show -s --format=%s HEAD))"
  echo "==> make core-lib"
  make core-lib

  if [[ "${build_ui}" == "1" ]]; then
    if [[ ! -f build/ui/CMakeCache.txt ]]; then
      echo "==> cmake configure build/ui"
      cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
    fi
    echo "==> cmake --build build/ui"
    cmake --build build/ui
  else
    echo "==> UI build skipped (PEERPOLIS_POST_COMMIT_BUILD_UI=0)"
  fi
  echo "post-commit build OK"
} 2>&1 | tee "${LOG}" || status=${PIPESTATUS[0]}

if [[ ${status} -ne 0 ]]; then
  echo "post-commit: BUILD FAILED (log: ${REPO}/${LOG})" >&2
  exit "${status}"
fi

echo "post-commit: refreshed ${REPO}/build/lib/libmusiccore.so"
if [[ "${build_ui}" == "1" ]]; then
  echo "post-commit: refreshed ${REPO}/build/ui/peerpolis-music"
fi
echo "post-commit: log at ${REPO}/${LOG}"
