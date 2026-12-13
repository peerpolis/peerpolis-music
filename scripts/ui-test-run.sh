#!/usr/bin/env bash
# Cached + sharded UI test runner.
#
# - Skips a test when the exact executable and libmusiccore.so already passed
#   (content-addressed marker under build/ui-test-cache/).
# - Splits the configured long tests by QTest function across worker processes,
#   so their wall time drops without changing what is exercised.
#
# Usage:
#   scripts/ui-test-run.sh --all
#   scripts/ui-test-run.sh m78_ui m24_ui
#
# Environment:
#   UI_TEST_CACHE=0       Disable result caching.
#   UI_SHARD_TESTS=...    Space-separated test names to shard.
#   UI_SHARDS=4           Shards per long test.
#   CTEST_JOBS=N          Parallelism for the regular ctest batch.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"
BUILD_DIR="build/ui"
CACHE_DIR="build/ui-test-cache"
CACHE_VERSION="v1"
CACHE="${UI_TEST_CACHE:-1}"
JOBS="${CTEST_JOBS:-$(nproc 2>/dev/null || echo 4)}"
SHARD_TESTS="${UI_SHARD_TESTS:-m16_focus m22_dialog_ui}"
SHARDS="${UI_SHARDS:-4}"
[[ "${SHARDS}" -ge 2 ]] || SHARDS=2

if [[ ! -f "${BUILD_DIR}/CTestTestfile.cmake" ]]; then
  printf 'ui-test-run: %s is not configured; run make build-ui first\n' "${BUILD_DIR}" >&2
  exit 2
fi

ALL=0
SELECTED=()
for arg in "$@"; do
  case "$arg" in
    --all) ALL=1 ;;
    -h|--help) sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) printf 'ui-test-run: unknown flag %s\n' "$arg" >&2; exit 2 ;;
    *) SELECTED+=("$arg") ;;
  esac
done

mapfile -t TEST_ROWS < <(
  ctest --test-dir "${BUILD_DIR}" --show-only=json-v1 2>/dev/null \
    | python3 -c '
import json,sys
d=json.load(sys.stdin)
for t in d.get("tests", []):
    cmd=t.get("command") or []
    if cmd:
        print(t["name"] + "\t" + cmd[0])
'
)
if [[ "${#TEST_ROWS[@]}" -eq 0 ]]; then
  printf 'ui-test-run: no tests discovered in %s\n' "${BUILD_DIR}" >&2
  exit 2
fi

declare -A TEST_BIN=()
ALL_NAMES=()
for row in "${TEST_ROWS[@]}"; do
  name="${row%%$'\t'*}"
  bin="${row#*$'\t'}"
  [[ "${bin}" == /* ]] || bin="$(cd "${BUILD_DIR}" && pwd)/${bin}"
  TEST_BIN["${name}"]="${bin}"
  ALL_NAMES+=("${name}")
done

if [[ "${ALL}" -eq 1 ]]; then
  SELECTED=("${ALL_NAMES[@]}")
fi
[[ "${#SELECTED[@]}" -gt 0 ]] || { printf 'ui-test-run: give --all or test names\n' >&2; exit 2; }

for name in "${SELECTED[@]}"; do
  [[ -n "${TEST_BIN[${name}]:-}" ]] || { printf 'ui-test-run: unknown test %s\n' "${name}" >&2; exit 2; }
done

mkdir -p "${CACHE_DIR}"
LIB_STAMP="$(stat -c '%y:%s' "${ROOT_DIR}/build/lib/libmusiccore.so" 2>/dev/null || true)"
[[ -n "${LIB_STAMP}" ]] || { printf 'ui-test-run: libmusiccore.so missing\n' >&2; exit 2; }

is_shard_test() {
  local name="$1" candidate
  for candidate in ${SHARD_TESTS}; do
    [[ "${candidate}" == "${name}" ]] && return 0
  done
  return 1
}

marker_for() {
  local name="$1" bin="${TEST_BIN[$1]}"
  local key
  key="$( { printf '%s\n' "${CACHE_VERSION}" "${LIB_STAMP}" "${QT_QPA_PLATFORM:-offscreen}" "${name}" "$(stat -c '%y:%s' "${bin}")"; } | sha256sum | awk '{print $1}' )"
  printf '%s/%s/%s.pass\n' "${CACHE_DIR}" "${name}" "${key}"
}

cached() {
  [[ "${CACHE}" == "1" ]] && [[ -f "$(marker_for "$1")" ]]
}

mark_passed() {
  [[ "${CACHE}" == "1" ]] || return 0
  local marker
  marker="$(marker_for "$1")"
  mkdir -p "$(dirname "${marker}")"
  : >"${marker}"
}

UNCACHED=()
for name in "${SELECTED[@]}"; do
  if cached "${name}"; then
    printf 'ui-test-run: cached %s\n' "${name}"
  else
    UNCACHED+=("${name}")
  fi
done
if [[ "${#UNCACHED[@]}" -eq 0 ]]; then
  printf 'ui-test-run: all %d selected tests cached\n' "${#SELECTED[@]}"
  exit 0
fi

REGULAR=()
SHARDED=()
for name in "${UNCACHED[@]}"; do
  if is_shard_test "${name}"; then SHARDED+=("${name}"); else REGULAR+=("${name}"); fi
done

status=0
if [[ "${#REGULAR[@]}" -gt 0 ]]; then
  regex="$(IFS='|'; echo "${REGULAR[*]}")"
  printf 'ui-test-run: running %d test(s) via ctest\n' "${#REGULAR[@]}"
  if QT_QPA_PLATFORM=offscreen ctest --test-dir "${BUILD_DIR}" --parallel "${JOBS}" \
      --output-on-failure -R "^(${regex})$"; then
    for name in "${REGULAR[@]}"; do mark_passed "${name}"; done
  else
    status=1
  fi
fi

for name in "${SHARDED[@]}"; do
  bin="${TEST_BIN[${name}]}"
  mapfile -t FUNCS < <(QT_QPA_PLATFORM=offscreen "${bin}" -functions 2>/dev/null | sed 's/()$//' | grep -E '^[A-Za-z_][A-Za-z0-9_]*$' | grep -vE '^(initTestCase|cleanupTestCase)$' || true)
  if [[ "${#FUNCS[@]}" -lt 2 ]]; then
    printf 'ui-test-run: %s has no shardable functions; running whole binary\n' "${name}"
    if QT_QPA_PLATFORM=offscreen "${bin}" >"${CACHE_DIR}/${name}.log" 2>&1; then
      mark_passed "${name}"
    else
      tail -80 "${CACHE_DIR}/${name}.log" >&2 || true
      status=1
    fi
    continue
  fi
  printf 'ui-test-run: sharding %s (%d functions, %d shards)\n' "${name}" "${#FUNCS[@]}" "${SHARDS}"
  pids=()
  logs=()
  for ((shard = 0; shard < SHARDS; shard++)); do
    shard_funcs=()
    for ((i = shard; i < ${#FUNCS[@]}; i += SHARDS)); do
      shard_funcs+=("${FUNCS[i]}")
    done
    [[ "${#shard_funcs[@]}" -gt 0 ]] || continue
    log="${CACHE_DIR}/${name}.shard${shard}.log"
    logs+=("${log}")
    ( QT_QPA_PLATFORM=offscreen "${bin}" "${shard_funcs[@]}" >"${log}" 2>&1 ) &
    pids+=($!)
  done
  shard_failed=0
  for pid in "${pids[@]}"; do
    wait "${pid}" || shard_failed=1
  done
  if [[ "${shard_failed}" -eq 0 ]]; then
    mark_passed "${name}"
  else
    printf 'ui-test-run: %s shard failed; tailing logs\n' "${name}" >&2
    for log in "${logs[@]}"; do tail -40 "${log}" >&2 || true; done
    status=1
  fi
done

exit "${status}"
