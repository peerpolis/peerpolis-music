#!/usr/bin/env bash
# Offline unit tests for scripts/verify-smart.sh diff classification in peerpolis-music.
set -euo pipefail

REPO="$(git rev-parse --show-toplevel)"
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT

DEMO="${tmp}/demo-music"
mkdir -p \
  "${DEMO}/scripts" \
  "${DEMO}/docs" \
  "${DEMO}/ui/qml/views" \
  "${DEMO}/ui/qml/components" \
  "${DEMO}/ui/tests" \
  "${DEMO}/go/internal/alpha" \
  "${DEMO}/go/internal/app" \
  "${DEMO}/go/internal/library/migrations" \
  "${DEMO}/go/internal/daemon" \
  "${DEMO}/go/internal/testconsumer" \
  "${DEMO}/go/internal/downstream" \
  "${DEMO}/go/capi" \
  "${DEMO}/pkg"

git -C "${DEMO}" init -b main >/dev/null
git -C "${DEMO}" config user.name "Verify Test"
git -C "${DEMO}" config user.email "verify-test@example.invalid"

cp "${REPO}/scripts/verify-smart.sh" "${DEMO}/scripts/"
chmod +x "${DEMO}/scripts/verify-smart.sh"

cat >"${DEMO}/go.mod" <<'EOF'
module github.com/peerpolis/peerpolis-music

go 1.23
EOF
cat >"${DEMO}/README.md" <<'EOF'
# Demo
EOF
cat >"${DEMO}/VERSION" <<'EOF'
0.1.0
EOF
cat >"${DEMO}/CHANGELOG.md" <<'EOF'
# Changelog
EOF
cat >"${DEMO}/Makefile" <<'EOF'
all:
EOF
cat >"${DEMO}/ui/qml/Main.qml" <<'EOF'
import QtQuick
Item { AlbumView {} OtherView {} }
EOF
cat >"${DEMO}/ui/qml/views/AlbumView.qml" <<'EOF'
import QtQuick
Item { TrackRow {} }
EOF
cat >"${DEMO}/ui/qml/views/OtherView.qml" <<'EOF'
import QtQuick
Item {}
EOF
cat >"${DEMO}/ui/qml/components/TrackRow.qml" <<'EOF'
import QtQuick
Item {}
EOF
cat >"${DEMO}/ui/tests/CMakeLists.txt" <<'EOF'
add_test(NAME album_ui COMMAND test_album_ui)
add_test(NAME other_ui COMMAND test_other_ui)
add_test(NAME extra1_ui COMMAND test_extra1_ui)
add_test(NAME extra2_ui COMMAND test_extra2_ui)
add_test(NAME extra3_ui COMMAND test_extra3_ui)
EOF
cat >"${DEMO}/ui/tests/test_album_ui.cpp" <<'EOF'
// Exercises AlbumView
EOF
cat >"${DEMO}/ui/tests/test_other_ui.cpp" <<'EOF'
// Exercises OtherView
EOF
cat >"${DEMO}/go/internal/alpha/alpha.go" <<'EOF'
package alpha

func N() int { return 1 }
EOF
cat >"${DEMO}/go/internal/app/app.go" <<'EOF'
package app

import "github.com/peerpolis/peerpolis-music/go/internal/alpha"

func M() int { return alpha.N() }
EOF
cat >"${DEMO}/go/internal/daemon/d.go" <<'EOF'
package daemon

func Ping() bool { return true }
EOF
cat >"${DEMO}/go/internal/library/lib.go" <<'EOF'
package library

func Count() int { return 0 }
EOF
cat >"${DEMO}/go/internal/testconsumer/tc.go" <<'EOF'
package testconsumer

func Helper() int { return 7 }
EOF
cat >"${DEMO}/go/internal/testconsumer/tc_test.go" <<'EOF'
package testconsumer

import (
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/alpha"
)

func TestUsesAlpha(t *testing.T) {
	if alpha.N() != 1 {
		t.Fatal("bad")
	}
}
EOF
cat >"${DEMO}/go/internal/downstream/ds.go" <<'EOF'
package downstream

import "github.com/peerpolis/peerpolis-music/go/internal/testconsumer"

func Call() int { return testconsumer.Helper() }
EOF
cat >"${DEMO}/go/capi/capi.go" <<'EOF'
package main

func main() {}
EOF

git -C "${DEMO}" add -A
git -C "${DEMO}" commit -m "chore: base" >/dev/null

assert_contains() {
  local out="$1"
  local want="$2"
  local label="$3"
  if [[ "${out}" != *"${want}"* ]]; then
    echo "verify-smart-test: FAIL [${label}]: expected '${want}', got: ${out}" >&2
    exit 1
  fi
}

# 1. docs-only branch
git -C "${DEMO}" checkout -b test-docs main >/dev/null
echo "doc" >> "${DEMO}/README.md"
git -C "${DEMO}" commit -am "docs: update" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=docs" "docs-only"

# 2. version-only branch
git -C "${DEMO}" checkout -b test-version main >/dev/null
echo "0.2.0" > "${DEMO}/VERSION"
git -C "${DEMO}" commit -am "chore: version" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=version" "version-only"

# 3. ui-only targeted leaf component (TrackRow.qml -> AlbumView -> album_ui, NOT other_ui)
git -C "${DEMO}" checkout -b test-ui-targeted main >/dev/null
echo "// edit" >> "${DEMO}/ui/qml/components/TrackRow.qml"
git -C "${DEMO}" commit -am "feat(ui): tweak TrackRow" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=ui-only ui_mode=targeted ui_count=1" "ui-targeted"
assert_contains "${out}" "ui_test=album_ui" "ui-targeted test"
[[ "${out}" != *"other_ui"* ]] || { echo "FAIL unrelated other_ui included: ${out}" >&2; exit 1; }

# 3b. ui-only shared Main.qml falls back to ui_mode=full
git -C "${DEMO}" checkout -b test-ui-full main >/dev/null
echo "// edit" >> "${DEMO}/ui/qml/Main.qml"
git -C "${DEMO}" commit -am "feat(ui): edit Main" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=ui-only ui_mode=full" "ui-full"

# 4. Go-only library migration maps up to library; does not force embedded_node or bridge
git -C "${DEMO}" checkout -b test-go-lib main >/dev/null
echo "-- sql" > "${DEMO}/go/internal/library/migrations/001.sql"
git -C "${DEMO}" add go/internal/library/migrations/001.sql
git -C "${DEMO}" commit -m "feat(lib): sql" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=go-only count=1 direct=1 embedded=0 bridge=0" "go-lib-mig"
assert_contains "${out}" "pkg=github.com/peerpolis/peerpolis-music/go/internal/library" "go-lib-mig pkg"

# 5. Go change in alpha triggers reverse Imports (app) + 1-hop TestImports (testconsumer), NOT downstream, keeps bridge=0 & embedded=0
git -C "${DEMO}" checkout -b test-go-alpha main >/dev/null
echo "// touch" >> "${DEMO}/go/internal/alpha/alpha.go"
git -C "${DEMO}" commit -am "feat(alpha): touch" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=go-only count=3 direct=1 embedded=0 bridge=0" "go-alpha"
assert_contains "${out}" "pkg=github.com/peerpolis/peerpolis-music/go/internal/testconsumer" "go-alpha testconsumer"
[[ "${out}" != *"internal/downstream"* ]] || { echo "FAIL TestImports leaked transitively to downstream: ${out}" >&2; exit 1; }

# 6. Daemon change sets embedded=1
git -C "${DEMO}" checkout -b test-go-daemon main >/dev/null
echo "// touch" >> "${DEMO}/go/internal/daemon/d.go"
git -C "${DEMO}" commit -am "feat(daemon): touch" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "embedded=1" "go-daemon"

# 6b. CAPI change sets bridge=1 and embedded=1 cleanly
git -C "${DEMO}" checkout -b test-go-capi main >/dev/null
echo "// capi" >> "${DEMO}/go/capi/capi.go"
git -C "${DEMO}" commit -am "feat(capi): touch" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=go-only count=0 direct=0 embedded=1 bridge=1" "go-capi"

# 7. Mixed Go + UI runs smart go+ui mode instead of full make check
git -C "${DEMO}" checkout -b test-mixed main >/dev/null
echo "// go" >> "${DEMO}/go/internal/alpha/alpha.go"
echo "// qml" >> "${DEMO}/ui/qml/views/AlbumView.qml"
git -C "${DEMO}" commit -am "feat: mixed" >/dev/null
out="$(cd "${DEMO}" && ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=go+ui count=3 direct=1 embedded=0 bridge=0 ui_mode=targeted ui_count=1" "mixed"

# 8. VERIFY_FULL=1 forces full mode
git -C "${DEMO}" checkout test-ui-targeted >/dev/null
out="$(cd "${DEMO}" && VERIFY_FULL=1 ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=full" "verify-full"

# 9. post-commit-build.sh skips unaffected targets and builds only --target peerpolis-music
STUB_BIN="${tmp}/stub-bin"
mkdir -p "${STUB_BIN}" "${DEMO}/build/lib" "${DEMO}/build/ui"
: > "${DEMO}/build/lib/libmusiccore.so"
printf '// unchanged header\n' > "${DEMO}/build/lib/libmusiccore.h"
printf '#!/bin/sh\nexit 0\n' > "${DEMO}/build/ui/peerpolis-music"
chmod +x "${DEMO}/build/ui/peerpolis-music"
printf 'CMAKE_CXX_COMPILER_LAUNCHER:STRING=ccache\n' > "${DEMO}/build/ui/CMakeCache.txt"
cp "${REPO}/scripts/post-commit-build.sh" "${DEMO}/scripts/"
chmod +x "${DEMO}/scripts/post-commit-build.sh"

export DEMO_STUB_LOG="${tmp}/music-pcb.log"
cat >"${STUB_BIN}/make" <<'EOF'
#!/usr/bin/env bash
echo "make:$*" >> "${DEMO_STUB_LOG}"
EOF
cat >"${STUB_BIN}/cmake" <<'EOF'
#!/usr/bin/env bash
echo "cmake:$*" >> "${DEMO_STUB_LOG}"
EOF
chmod +x "${STUB_BIN}/make" "${STUB_BIN}/cmake"

# 9a: ui-only merge skips core-lib and builds only --target peerpolis-music
git -C "${DEMO}" checkout test-ui-targeted >/dev/null
git -C "${DEMO}" update-ref ORIG_HEAD main
: > "${DEMO_STUB_LOG}"
PATH="${STUB_BIN}:${PATH}" bash -c "cd '${DEMO}' && ./scripts/post-commit-build.sh >/dev/null"
pcb_out="$(cat "${DEMO_STUB_LOG}")"
[[ "${pcb_out}" != *"make:core-lib"* ]] || { echo "FAIL pcb ui-only called core-lib: ${pcb_out}" >&2; exit 1; }
[[ "${pcb_out}" == *"cmake:--build build/ui --target peerpolis-music"* ]] || { echo "FAIL pcb ui-only target: ${pcb_out}" >&2; exit 1; }

# 9b: docs-only merge skips both
git -C "${DEMO}" checkout test-docs >/dev/null
git -C "${DEMO}" update-ref ORIG_HEAD main
: > "${DEMO_STUB_LOG}"
PATH="${STUB_BIN}:${PATH}" bash -c "cd '${DEMO}' && ./scripts/post-commit-build.sh >/dev/null"
[[ ! -s "${DEMO_STUB_LOG}" ]] || { echo "FAIL pcb docs-only should build nothing: $(cat "${DEMO_STUB_LOG}")" >&2; exit 1; }

# 10. proto + pkg/protocol/v1 diff runs smart go-only mode (with bridge=1, embedded=0, and direct -race excluding generated pbv1) instead of mode=full
git -C "${DEMO}" checkout -b test-proto-base main >/dev/null
mkdir -p "${DEMO}/proto/peerpolis/v1" "${DEMO}/pkg/protocol/v1"
cat >"${DEMO}/proto/peerpolis/v1/api.proto" <<'EOF'
syntax = "proto3";
EOF
cat >"${DEMO}/pkg/protocol/v1/api.pb.go" <<'EOF'
package pbv1
const Version = 1
EOF
cat >"${DEMO}/go/internal/alpha/proto_use.go" <<'EOF'
package alpha
import pbv1 "github.com/peerpolis/peerpolis-music/pkg/protocol/v1"
func ProtoV() int { return pbv1.Version }
EOF
git -C "${DEMO}" add -A
git -C "${DEMO}" commit -m "chore: proto base" >/dev/null
git -C "${DEMO}" checkout -b test-proto test-proto-base >/dev/null
echo "// v2" >> "${DEMO}/proto/peerpolis/v1/api.proto"
echo "const V2 = 2" >> "${DEMO}/pkg/protocol/v1/api.pb.go"
echo "// touch alpha" >> "${DEMO}/go/internal/alpha/proto_use.go"
git -C "${DEMO}" commit -am "feat: proto sync" >/dev/null
out="$(cd "${DEMO}" && VERIFY_BASE=test-proto-base ./scripts/verify-smart.sh --explain)"
assert_contains "${out}" "mode=go-only count=4 direct=1 embedded=0 bridge=1" "proto-smart"
assert_contains "${out}" "direct=github.com/peerpolis/peerpolis-music/go/internal/alpha" "proto-smart-direct"
assert_contains "${out}" "pkg=github.com/peerpolis/peerpolis-music/pkg/protocol/v1" "proto-smart-pkg"
[[ "${out}" != *"mode=full"* ]] || { echo "FAIL proto change triggered mode=full: ${out}" >&2; exit 1; }
[[ "${out}" != *"direct=github.com/peerpolis/peerpolis-music/pkg/protocol/v1"* ]] || { echo "FAIL proto direct should exclude generated pbv1: ${out}" >&2; exit 1; }

echo "verify-smart-test: PASS"
