#!/usr/bin/env bash
set -euo pipefail

# When invoked from a pre-commit hook, Git exports GIT_DIR/GIT_INDEX_FILE/GIT_WORK_TREE
# for THIS repository; those variables would redirect `git -C ../peerpolis` to the
# client repository and record a wrong provenance pin. Sanitize before any git call.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

CORE_REPO="${1:-../peerpolis}"
SRC_DIR="${CORE_REPO}/proto/peerpolis/v1"
DST_DIR="proto/peerpolis/v1"

if [[ ! -f "${SRC_DIR}/api.proto" || ! -f "${SRC_DIR}/core.proto" ]]; then
  echo "Error: could not find api.proto and core.proto in ${SRC_DIR}" >&2
  echo "Usage: $0 [path-to-peerpolis-repo]" >&2
  exit 1
fi

mkdir -p "${DST_DIR}"
cp "${SRC_DIR}/core.proto" "${DST_DIR}/core.proto"
cp "${SRC_DIR}/api.proto" "${DST_DIR}/api.proto"

# sha256sum is not available on stock macOS; fall back to shasum.
sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

# The pin identifies the last core commit that actually changed the mirrored contract.
# Using HEAD here would re-pin on every docs-only or tooling commit in the sibling
# repository and drag a no-op sync into unrelated client commits.
core_commit="$(git -C "${CORE_REPO}" rev-list -1 HEAD -- proto/peerpolis/v1)"
if [[ -z "${core_commit}" ]]; then
  core_commit="$(git -C "${CORE_REPO}" rev-parse HEAD)"
  echo "warning: no commit touches proto/peerpolis/v1; pinning HEAD as a fallback" >&2
fi
core_subject="$(git -C "${CORE_REPO}" show -s --format=%s "${core_commit}")"
rpc_count="$(grep -c '^  rpc ' "${DST_DIR}/api.proto" || true)"

# Deterministic provenance: no timestamps or host names, so re-running yields an identical file.
# The automated proto gate (scripts/proto-gate.sh) calls this script whenever the
# sibling core repository advances; the pin below is the audit trail for that sync.
cat > "${DST_DIR}/.synced-from" <<EOF
# Pinned core contract mirrored by scripts/sync-proto.sh. Do not edit by hand.
core_repo=${CORE_REPO}
core_commit=${core_commit}
core_commit_subject=${core_subject}
api_proto_sha256=$(sha256_file "${DST_DIR}/api.proto")
core_proto_sha256=$(sha256_file "${DST_DIR}/core.proto")
rpc_count=${rpc_count}
EOF

echo "Synced core.proto and api.proto from ${SRC_DIR} -> ${DST_DIR}"
echo "Recorded contract pin in ${DST_DIR}/.synced-from (${core_commit})"
