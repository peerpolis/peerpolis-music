#!/usr/bin/env bash
# Proto gate for the peerpolis-music repository.
#
# proto/peerpolis/v1/*.proto is a read-only mirror of the canonical contract in the
# sibling core repository (../peerpolis). This gate keeps three things in lockstep:
#
#   1. the mirrored .proto files        (scripts/sync-proto.sh)
#   2. the provenance pin               (proto/peerpolis/v1/.synced-from)
#   3. the generated Go bindings        (pkg/protocol/v1/, make proto)
#
# Usage:
#   scripts/proto-gate.sh --check   Verify only; never writes (CI/agents).
#   scripts/proto-gate.sh --hook    Pre-commit: sync/regenerate and stage when needed.
#   scripts/proto-gate.sh           Same as --hook.
#
# Environment:
#   PEERPOLIS_CORE_REPO   Path to the sibling core repository (default: ../peerpolis).
#
# Safety rule: the gate never mirrors a dirty contract. If the core repository has
# uncommitted changes under proto/peerpolis/v1/, it stops and asks for a decision.
# In standalone checkouts (no sibling repo) it verifies the mirror against its own
# .synced-from pin instead of syncing.
set -euo pipefail

MODE="hook"
case "${1:-}" in
  --check) MODE="check" ;;
  --hook)  MODE="hook" ;;
  "")
    ;;
  -h|--help)
    sed -n '2,23p' "$0" | sed 's/^# \{0,1\}//'
    exit 0
    ;;
  *)
    echo "proto-gate: unknown argument: $1" >&2
    exit 2
    ;;
esac

# The pre-commit hook exports GIT_DIR/GIT_INDEX_FILE for this repository; sanitize so all
# `git -C "${CORE_REPO}"` provenance/status calls address the core repository.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

REPO="$(git rev-parse --show-toplevel)"
cd "${REPO}"

MIRROR_DIR="proto/peerpolis/v1"
PIN_FILE="${MIRROR_DIR}/.synced-from"
GEN_DIR="pkg/protocol/v1"
PROTO_FILES=(core.proto api.proto)
MODULE="github.com/peerpolis/peerpolis-music"
PROTO_PKG="${MODULE}/pkg/protocol/v1;pbv1"

for f in "${PROTO_FILES[@]}"; do
  [[ -f "${MIRROR_DIR}/${f}" ]] || { echo "proto-gate: missing ${MIRROR_DIR}/${f}" >&2; exit 1; }
done

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

pin_value() {
  sed -n "s/^$1=//p" "${PIN_FILE}" 2>/dev/null | head -n1
}

die() {
  echo "proto-gate: $*" >&2
  exit 1
}

CORE_REPO="${PEERPOLIS_CORE_REPO:-${REPO}/../peerpolis}"
if [[ -d "${CORE_REPO}/proto/peerpolis/v1" ]]; then
  CORE_REPO="$(cd "${CORE_REPO}" && pwd)"
else
  CORE_REPO=""
fi

drift=0
drift_reasons=()

if [[ -n "${CORE_REPO}" ]]; then
  core_git() {
    env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR git -C "${CORE_REPO}" "$@"
  }
  if [[ -n "$(core_git status --porcelain -- proto/peerpolis/v1)" ]]; then
    die "core repository has uncommitted proto changes; commit or revert them in ${CORE_REPO} first (the gate never mirrors a dirty contract)."
  fi

  # The contract commit is the last core commit that changed proto/peerpolis/v1.
  # Comparing against core HEAD would treat every docs-only core commit as contract
  # movement and re-pin an identical mirror.
  contract_commit="$(core_git rev-list -1 HEAD -- proto/peerpolis/v1)"
  if [[ -z "${contract_commit}" ]]; then
    contract_commit="$(core_git rev-parse HEAD)"
  fi
  contract_subject="$(core_git show -s --format=%s "${contract_commit}")"

  content_drift=0
  for f in "${PROTO_FILES[@]}"; do
    if ! cmp -s "${CORE_REPO}/proto/peerpolis/v1/${f}" "${MIRROR_DIR}/${f}"; then
      drift=1
      content_drift=1
      drift_reasons+=("${MIRROR_DIR}/${f} differs from the core repository")
    fi
    expected="$(pin_value "${f%.proto}_proto_sha256")"
    actual="$(sha256_file "${MIRROR_DIR}/${f}")"
    if [[ "${expected}" != "${actual}" ]]; then
      drift=1
      content_drift=1
      drift_reasons+=("${PIN_FILE} is missing or has a stale ${f} hash")
    fi
  done

  pinned_commit="$(pin_value core_commit || true)"
  pin_repair=0
  if [[ "${pinned_commit}" != "${contract_commit}" ]]; then
    if [[ ${content_drift} -eq 1 ]]; then
      drift=1
      drift_reasons+=("${PIN_FILE} is pinned to ${pinned_commit:-missing} but the contract commit is ${contract_commit}")
    else
      # Content is already correct: only the provenance pin is stale (for example a
      # pin recorded before this rule existed, or a rebased contract commit). Repair
      # the pin without regenerating bindings.
      pin_repair=1
    fi
  fi

  if [[ ${drift} -eq 1 ]]; then
    if [[ "${MODE}" == "check" ]]; then
      echo "proto-gate: FAIL — the mirror is not in sync with the core contract." >&2
      printf '  - %s\n' "${drift_reasons[@]}" >&2
      echo "proto-gate: run './scripts/sync-proto.sh ${CORE_REPO} && make proto'." >&2
      exit 1
    fi

    echo "proto-gate: core contract moved to ${contract_commit} (${contract_subject})."
    printf '  - %s\n' "${drift_reasons[@]}"
    echo "proto-gate: syncing mirror and regenerating bindings..."
    ./scripts/sync-proto.sh "${CORE_REPO}"
    make proto >/dev/null
    git add -- "${MIRROR_DIR}" "${GEN_DIR}"
    echo "proto-gate: staged ${MIRROR_DIR}, ${PIN_FILE} and ${GEN_DIR} (re-pinned to ${contract_commit})."
  elif [[ ${pin_repair} -eq 1 && "${MODE}" == "hook" ]]; then
    echo "proto-gate: pin repaired (${pinned_commit:-missing} -> ${contract_commit}); protos unchanged."
    ./scripts/sync-proto.sh "${CORE_REPO}" >/dev/null
    git add -- "${PIN_FILE}"
    echo "proto-gate: staged ${PIN_FILE}."
  fi
else
  if [[ "${MODE}" == "check" ]]; then
    [[ -f "${PIN_FILE}" ]] || die "missing ${PIN_FILE} and no sibling core repository at ${PEERPOLIS_CORE_REPO:-../peerpolis}."
    for f in "${PROTO_FILES[@]}"; do
      expected="$(pin_value "${f%.proto}_proto_sha256")"
      actual="$(sha256_file "${MIRROR_DIR}/${f}")"
      [[ "${expected}" == "${actual}" ]] || die "mirror hash mismatch for ${f} (pin=${expected:-missing}, actual=${actual})."
    done
    echo "proto-gate: mirror matches ${PIN_FILE} (core repository not available)."
  else
    die "sibling core repository not found; set PEERPOLIS_CORE_REPO to sync the contract."
  fi
fi

# --- Generated bindings must match the mirrored protos -----------------------
for tool in protoc protoc-gen-go protoc-gen-go-grpc; do
  command -v "${tool}" >/dev/null 2>&1 || die "${tool} not found in PATH; install the protoc Go toolchain."
done

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

protoc -I proto \
  --go_out="${tmp}" \
  --go_opt=module="${MODULE}" \
  --go_opt="Mpeerpolis/v1/core.proto=${PROTO_PKG}" \
  --go_opt="Mpeerpolis/v1/api.proto=${PROTO_PKG}" \
  --go-grpc_out="${tmp}" \
  --go-grpc_opt=module="${MODULE}" \
  --go-grpc_opt="Mpeerpolis/v1/core.proto=${PROTO_PKG}" \
  --go-grpc_opt="Mpeerpolis/v1/api.proto=${PROTO_PKG}" \
  proto/peerpolis/v1/core.proto proto/peerpolis/v1/api.proto

generated="${tmp}/pkg/protocol/v1"
[[ -d "${generated}" ]] || die "protoc produced no output"

if diff -ru "${generated}" "${GEN_DIR}" >/dev/null 2>&1; then
  echo "proto-gate: ${GEN_DIR} matches ${MIRROR_DIR}/."
  exit 0
fi

if [[ "${MODE}" == "check" ]]; then
  echo "proto-gate: FAIL — generated bindings are stale relative to the mirrored protos." >&2
  diff -ru "${generated}" "${GEN_DIR}" >&2 || true
  echo "proto-gate: run 'make proto' and commit ${GEN_DIR}/." >&2
  exit 1
fi

echo "proto-gate: regenerating stale bindings (make proto)..."
make proto >/dev/null
git add -- "${GEN_DIR}"

if diff -ru "${generated}" "${GEN_DIR}" >/dev/null 2>&1; then
  echo "proto-gate: regenerated and staged ${GEN_DIR}."
  exit 0
fi

echo "proto-gate: FAIL — bindings still differ from protoc output after 'make proto'." >&2
diff -ru "${generated}" "${GEN_DIR}" >&2 || true
exit 1
