#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BUILD_DIR="${ROOT_DIR}/build/appimage-ui"
APPDIR="${ROOT_DIR}/build/AppDir"
OUT_DIR="${ROOT_DIR}/build/dist"
VERSION="${VERSION:-0.3.0}"

cd "${ROOT_DIR}"

echo "==> Building Go core shared library (libmusiccore.so)..."
mkdir -p "${ROOT_DIR}/build/lib"
CGO_ENABLED=1 go build -buildmode=c-shared -ldflags='-s -w -extldflags=-Wl,-soname,libmusiccore.so' -o "${ROOT_DIR}/build/lib/libmusiccore.so" ./go/capi

echo "==> Configuring and building Release Qt6/QML binary..."
cmake -S "${ROOT_DIR}" -B "${BUILD_DIR}" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX=/usr \
    -DCMAKE_INSTALL_LIBDIR=lib \
    -DBUILD_TESTING=OFF
cmake --build "${BUILD_DIR}"

echo "==> Installing staged FHS tree into ${APPDIR}..."
rm -rf "${APPDIR}"
DESTDIR="${APPDIR}" cmake --install "${BUILD_DIR}"

LINUXDEPLOY="${LINUXDEPLOY:-$(command -v linuxdeploy || command -v linuxdeploy-x86_64.AppImage || true)}"
LINUXDEPLOY_QT="${LINUXDEPLOY_PLUGIN_QT:-$(command -v linuxdeploy-plugin-qt || command -v linuxdeploy-plugin-qt-x86_64.AppImage || true)}"

if [[ -z "${LINUXDEPLOY}" || -z "${LINUXDEPLOY_QT}" ]]; then
    echo "error: linuxdeploy and linuxdeploy-plugin-qt are required to finalize the AppImage." >&2
    echo "  Staged AppDir is ready at: ${APPDIR}" >&2
    echo "  Download both tools from https://github.com/linuxdeploy and set LINUXDEPLOY / LINUXDEPLOY_PLUGIN_QT or add them to PATH." >&2
    exit 1
fi

mkdir -p "${OUT_DIR}"
export QML_SOURCES_PATHS="${ROOT_DIR}/ui/qml"
export EXTRA_QT_PLUGINS="multimedia;tls"
export OUTPUT="${OUT_DIR}/PeerPolis_Music-${VERSION}-x86_64.AppImage"

echo "==> Running linuxdeploy + linuxdeploy-plugin-qt..."
"${LINUXDEPLOY}" \
    --appdir "${APPDIR}" \
    --desktop-file "${APPDIR}/usr/share/applications/org.peerpolis.music.desktop" \
    --icon-file "${APPDIR}/usr/share/icons/hicolor/scalable/apps/org.peerpolis.music.svg" \
    --plugin qt \
    --output appimage

echo "==> AppImage built: ${OUTPUT}"
