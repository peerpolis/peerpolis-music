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
#   PEERPOLIS_TOOLING_ONLY=1             Tooling/docs landing: skip the rebuild
#                                        (override with PEERPOLIS_FORCE_LANDING_BUILD=1).
#   PEERPOLIS_POST_COMMIT_BUILD_UI=0     Rebuild only libmusiccore.so, skip the Qt app.
set -euo pipefail

REPO="$(git rev-parse --show-toplevel)"
cd "${REPO}"

if [[ "${PEERPOLIS_SKIP_POST_COMMIT_BUILD:-0}" == "1" ]]; then
  echo "landing build: skipped (PEERPOLIS_SKIP_POST_COMMIT_BUILD=1)."
  exit 0
fi

# Tooling/docs-only landings do not touch shipped code; rebuild is unnecessary.
if [[ "${PEERPOLIS_TOOLING_ONLY:-0}" == "1" && "${PEERPOLIS_FORCE_LANDING_BUILD:-0}" != "1" ]]; then
  echo "landing build: skipped (tooling-only landing; set PEERPOLIS_FORCE_LANDING_BUILD=1 to force)."
  exit 0
fi

LOG_DIR="build/hooks"
LOG="${LOG_DIR}/post-commit-build.log"
mkdir -p "${LOG_DIR}"

# Go's build cache normally lives outside the repository. Fall back to a
# repo-local cache when it is not writable (read-only sandboxes, CI, etc.).
go_cache="${GOCACHE:-$(go env GOCACHE 2>/dev/null || true)}"
if [[ -z "${go_cache}" ]] || ! mkdir -p "${go_cache}" 2>/dev/null || [[ ! -w "${go_cache}" ]]; then
  go_cache="$(cd "${REPO}/.." && pwd)/.gocache"
  mkdir -p "${go_cache}"
fi
export GOCACHE="${go_cache}"

build_ui="${PEERPOLIS_POST_COMMIT_BUILD_UI:-1}"
ccache_dir="$("${REPO}/scripts/resolve-ccache.sh" 2>/dev/null || true)"
if [[ -n "${ccache_dir}" ]]; then
  ccache_base="$(cd "${REPO}/.." && pwd)"
  export CCACHE_DIR="${ccache_dir}"
  export CCACHE_TEMPDIR="${ccache_dir}/tmp"
  export CCACHE_BASEDIR="${CCACHE_BASEDIR:-${ccache_base}}"
  export CCACHE_NOHASHDIR="${CCACHE_NOHASHDIR:-true}"
  export CCACHE_SLOPPINESS="${CCACHE_SLOPPINESS:-time_macros}"
  ccache_flags=(-DCMAKE_C_COMPILER_LAUNCHER=ccache -DCMAKE_CXX_COMPILER_LAUNCHER=ccache)
else
  ccache_flags=()
fi

changed_files=""
has_diff=0
if git rev-parse -q --verify ORIG_HEAD >/dev/null 2>&1; then
  changed_files="$(git diff --name-only ORIG_HEAD HEAD 2>/dev/null || true)"
  if [[ -n "${changed_files}" ]]; then
    has_diff=1
  fi
fi

need_core=0
need_ui=0
if [[ ! -f build/lib/libmusiccore.so ]] || [[ "${has_diff}" -eq 0 ]]; then
  need_core=1
fi
if [[ "${build_ui}" == "1" ]] && { [[ ! -x build/ui/peerpolis-music ]] || [[ "${has_diff}" -eq 0 ]]; }; then
  need_ui=1
fi

if [[ "${has_diff}" -eq 1 ]]; then
  while IFS= read -r path; do
    [[ -n "${path}" ]] || continue
    case "${path}" in
      go/*|pkg/*|proto/*|VERSION|go.mod|go.sum|Makefile)
        need_core=1
        ;;
    esac
    case "${path}" in
      ui/*|CMakeLists.txt|VERSION|packaging/*|Makefile|go/capi/*)
        need_ui=1
        ;;
    esac
  done <<< "${changed_files}"
fi

status=0
{
  echo "landing build at $(git rev-parse --short HEAD) ($(git show -s --format=%s HEAD))"
  old_hdr_hash=""
  if [[ -f build/lib/libmusiccore.h ]]; then
    old_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
  fi

  if [[ "${need_core}" -eq 1 ]]; then
    echo "==> make core-lib"
    make core-lib
  else
    echo "==> make core-lib skipped (no Go/proto/VERSION diff)"
  fi

  if [[ -f build/lib/libmusiccore.h ]]; then
    new_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
    if [[ "${new_hdr_hash}" != "${old_hdr_hash}" ]]; then
      need_ui=1
    fi
  fi

  if [[ "${build_ui}" == "1" ]]; then
    if [[ "${need_ui}" -eq 1 ]]; then
      if [[ ! -f build/ui/CMakeCache.txt ]] || { [[ ${#ccache_flags[@]} -gt 0 ]] && ! grep -q '^CMAKE_CXX_COMPILER_LAUNCHER:.*=ccache$' build/ui/CMakeCache.txt 2>/dev/null; }; then
        echo "==> cmake configure build/ui"
        cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON "${ccache_flags[@]}"
      fi
      echo "==> cmake --build build/ui --target peerpolis-music"
      cmake --build build/ui --target peerpolis-music
    else
      echo "==> cmake --build build/ui --target peerpolis-music skipped (no UI/CMake/header diff)"
    fi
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
