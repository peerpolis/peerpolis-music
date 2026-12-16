#!/usr/bin/env bash
# UI Milestone 87: regenerate the bundled Material Symbols Rounded icon fonts.
#
# Maintainer tool. NEVER runs at build time and is never invoked by CMake,
# make targets, or CI: the checked-in font binaries under
# ui/qml/theme/fonts/ are the artifacts this script produces, and the
# offscreen test suite (test_m87_ui) fails CI when the fonts and
# ui/qml/theme/MaterialCodepoints.qml drift apart.
#
# When to run: after adding, removing or renaming entries in
# ui/qml/theme/MaterialCodepoints.qml (map for the unfilled font, fillable
# for the UI M87.3 filled variant). The script:
#   1. downloads the pinned Google variable font + codepoints file,
#   2. validates every name in MaterialCodepoints.qml against the published
#      codepoints (a miss is fatal: names are never hand-invented),
#   3. instances the static unfilled set (FILL=0, GRAD=0, opsz=24, wght=400)
#      and the filled set (FILL=1) for the frozen fillable names,
#   4. subsets each to its mapped codepoints (the filled family is renamed
#      Material Symbols Rounded Filled so both load side by side),
#   5. writes both TTFs and prints their SHA-256/size for PROVENANCE.txt.
#
# Requirements: bash, curl, python3, fonttools (pip install fonttools).
# After running, update ui/qml/theme/fonts/PROVENANCE.txt (output hash/size
# and the regeneration date) and commit font + provenance together.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MAP_QML="${REPO_ROOT}/ui/qml/theme/MaterialCodepoints.qml"
FONT_OUT="${REPO_ROOT}/ui/qml/theme/fonts/MaterialSymbolsRounded.ttf"
FILLED_OUT="${REPO_ROOT}/ui/qml/theme/fonts/MaterialSymbolsRoundedFilled.ttf"

# Pinned upstream sources. Bump these two hashes together, deliberately,
# when adopting a newer upstream release.
VARIABLE_FONT_URL="https://raw.githubusercontent.com/google/material-design-icons/master/variablefont/MaterialSymbolsRounded%5BFILL%2CGRAD%2Copsz%2Cwght%5D.ttf"
CODEPOINTS_URL="https://raw.githubusercontent.com/google/material-design-icons/master/variablefont/MaterialSymbolsRounded%5BFILL%2CGRAD%2Copsz%2Cwght%5D.codepoints"
VARIABLE_FONT_SHA256="7e74e36533ccee12c2b81e75bfcf3ccf123d3bb7e7e46d65d94445f23db0c97c"
CODEPOINTS_SHA256="a7404d9e5a1b63f496cf05ace45d386075886b5a7f123fba9f29527cb6006fde"

WORKDIR="$(mktemp -d)"
trap 'rm -rf "${WORKDIR}"' EXIT

echo "Downloading pinned upstream artifacts..."
curl -sSL --fail -o "${WORKDIR}/variable.ttf" "${VARIABLE_FONT_URL}"
curl -sSL --fail -o "${WORKDIR}/codepoints.txt" "${CODEPOINTS_URL}"

check_sha() {
    local file="$1" expected="$2"
    local actual
    actual="$(sha256sum "${file}" | cut -d' ' -f1)"
    if [ "${actual}" != "${expected}" ]; then
        echo "ERROR: ${file} SHA-256 mismatch." >&2
        echo "  expected ${expected}" >&2
        echo "  actual   ${actual}" >&2
        echo "Upstream moved; verify the new artifact deliberately and update the pins in this script." >&2
        exit 1
    fi
}
check_sha "${WORKDIR}/variable.ttf" "${VARIABLE_FONT_SHA256}"
check_sha "${WORKDIR}/codepoints.txt" "${CODEPOINTS_SHA256}"

python3 "${REPO_ROOT}/scripts/icon_font_build.py" \
    --map "${MAP_QML}" \
    --codepoints "${WORKDIR}/codepoints.txt" \
    --variable-font "${WORKDIR}/variable.ttf" \
    --output "${FONT_OUT}" \
    --filled-output "${FILLED_OUT}"

echo
echo "Wrote ${FONT_OUT} and ${FILLED_OUT}"
sha256sum "${FONT_OUT}" "${FILLED_OUT}"
ls -l "${FONT_OUT}" "${FILLED_OUT}"
echo "Reminder: refresh ui/qml/theme/fonts/PROVENANCE.txt (output hash, size, date)."
