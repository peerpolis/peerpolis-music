#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BUILD_DIR="${ROOT_DIR}/build/appimage-ui"
APPDIR="${ROOT_DIR}/build/AppDir"
OUT_DIR="${ROOT_DIR}/build/dist"

if [[ -n "${VERSION+x}" ]]; then
    echo "error: VERSION environment override is not allowed; VERSION file is the only source." >&2
    exit 1
fi

cd "${ROOT_DIR}"

if [[ ! -f "${ROOT_DIR}/VERSION" ]]; then
    echo "error: VERSION file not found at ${ROOT_DIR}/VERSION" >&2
    exit 1
fi
APP_VERSION="$(tr -d '\n' < "${ROOT_DIR}/VERSION")"
if [[ ! "${APP_VERSION}" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    echo "error: VERSION must be bare MAJOR.MINOR.PATCH (got '${APP_VERSION}'); no leading 'v', '-dev', or '+dev'." >&2
    exit 1
fi

if [[ "${PEERPOLIS_ALLOW_DIRTY:-0}" != "1" ]] && command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    if [[ -n "$(git status --porcelain --untracked-files=no)" ]]; then
        echo "error: refusing to build release AppImage from a dirty tracked worktree (set PEERPOLIS_ALLOW_DIRTY=1 only for non-release experiments)." >&2
        exit 1
    fi
fi

echo "==> Running version drift check..."
"${ROOT_DIR}/scripts/version-check.sh"

echo "==> Building Go core shared library (libmusiccore.so) for ${APP_VERSION}..."
mkdir -p "${ROOT_DIR}/build/lib"
CGO_ENABLED=1 go build -trimpath -buildvcs=false -buildmode=c-shared \
    -ldflags="-s -w -buildid= -X github.com/peerpolis/peerpolis-music/go/internal/version.Version=${APP_VERSION} -extldflags=-Wl,-soname,libmusiccore.so" \
    -o "${ROOT_DIR}/build/lib/libmusiccore.so" ./go/capi

echo "==> Configuring and building Release Qt6/QML binary..."
cmake -S "${ROOT_DIR}" -B "${BUILD_DIR}" -G Ninja \
    -DCMAKE_BUILD_TYPE=Release \
    -DPEERPOLIS_RELEASE_BUILD=ON \
    -DCMAKE_INSTALL_PREFIX=/usr \
    -DCMAKE_INSTALL_LIBDIR=lib \
    -DBUILD_TESTING=OFF
cmake --build "${BUILD_DIR}"

echo "==> Verifying built binary --version surface..."
GOT_VERSION="$("${BUILD_DIR}/peerpolis-music" --version)"
WANT_VERSION="peerpolis-music ${APP_VERSION}"
if [[ "${GOT_VERSION}" != "${WANT_VERSION}" ]]; then
    echo "error: built binary reported '${GOT_VERSION}', want '${WANT_VERSION}'" >&2
    exit 1
fi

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
export OUTPUT="${OUT_DIR}/PeerPolis_Music-${APP_VERSION}-x86_64.AppImage"

echo "==> Running linuxdeploy + linuxdeploy-plugin-qt..."
"${LINUXDEPLOY}" \
    --appdir "${APPDIR}" \
    --desktop-file "${APPDIR}/usr/share/applications/org.peerpolis.music.desktop" \
    --icon-file "${APPDIR}/usr/share/icons/hicolor/scalable/apps/org.peerpolis.music.svg" \
    --plugin qt \
    --output appimage

echo "==> AppImage built: ${OUTPUT}"
