#!/usr/bin/env bash
set -euo pipefail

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

echo "Synced core.proto and api.proto from ${SRC_DIR} -> ${DST_DIR}"
