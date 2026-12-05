#!/usr/bin/env bash
# Landing build for the peerpolis-music repository.
#
# Runs from the `post-merge` hook after a fast-forward milestone landing onto
# `main` (scripts/milestone.sh finish) and rebuilds the testable local
# artifacts in the checkout that keeps them:
#   build/lib/libmusiccore.so    (Go C-shared core)
#   build/ui/peerpolis-music     (thin Qt6/QML desktop app)
# A log is written to build/hooks/post-commit-build.log.
#
# There is deliberately no per-commit build: `git rebase` fires `post-commit`
# once per replayed commit and `git commit --amend` fires it too, so a
# per-commit build multiplies rebuilds for content that is already identical.
# Verification builds happen on demand via `make verify`.
#
# Environment:
#   PEERPOLIS_SKIP_POST_COMMIT_BUILD=1   Skip the landing build (emergency only).
#   PEERPOLIS_POST_COMMIT_BUILD_UI=0     Rebuild only libmusiccore.so, skip the Qt app.
set -euo pipefail

REPO="$(git rev-parse --show-toplevel)"
cd "${REPO}"

if [[ "${PEERPOLIS_SKIP_POST_COMMIT_BUILD:-0}" == "1" ]]; then
  echo "landing build: skipped (PEERPOLIS_SKIP_POST_COMMIT_BUILD=1)."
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
  echo "landing build at $(git rev-parse --short HEAD) ($(git show -s --format=%s HEAD))"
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
  echo "landing build OK"
} 2>&1 | tee "${LOG}" || status=${PIPESTATUS[0]}

if [[ ${status} -ne 0 ]]; then
  echo "landing build: BUILD FAILED (log: ${REPO}/${LOG})" >&2
  exit "${status}"
fi

echo "landing build: refreshed ${REPO}/build/lib/libmusiccore.so"
if [[ "${build_ui}" == "1" ]]; then
  echo "landing build: refreshed ${REPO}/build/ui/peerpolis-music"
fi
echo "landing build: log at ${REPO}/${LOG}"
