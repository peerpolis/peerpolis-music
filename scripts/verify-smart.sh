#!/usr/bin/env bash
# Smart diff-aware verification runner for peerpolis-music.
#
# Inspects changed files between merge-base(HEAD, main) and HEAD (unless
# VERIFY_FULL=1 or CI=true) and runs only affected builds and tests while
# ensuring build/lib/libmusiccore.so and build/ui/peerpolis-music exist and are
# fresh for verify-state.sh.
#
# Usage:
#   scripts/verify-smart.sh [--explain]
#
# Environment:
#   VERIFY_FULL=1       Force complete check suite (`make check`).
#   VERIFY_FULL_RACE=1  Run `go test -race` across reverse dependents too.
#   VERIFY_RACE=0       Skip `go test -race` locally.
#   VERIFY_BASE=<ref>   Override diff base (default: merge-base with main).
set -euo pipefail

EXPLAIN=0
if [[ "${1:-}" == "--explain" ]]; then
  EXPLAIN=1
fi

REPO="$(git rev-parse --show-toplevel)"
cd "${REPO}"

ensure_app_artifacts() {
  if [[ ! -f "${REPO}/build/lib/libmusiccore.so" ]] || [[ ! -x "${REPO}/build/ui/peerpolis-music" ]]; then
    make build-app
  fi
}

configure_ui_build() {
  local ccache_dir ccache_flags=()
  ccache_dir="$("${REPO}/scripts/resolve-ccache.sh" 2>/dev/null || true)"
  if [[ -n "${ccache_dir}" ]]; then
    local ccache_base
    ccache_base="$(cd "${REPO}/.." && pwd)"
    export CCACHE_DIR="${ccache_dir}"
    export CCACHE_TEMPDIR="${ccache_dir}/tmp"
    export CCACHE_BASEDIR="${CCACHE_BASEDIR:-${ccache_base}}"
    export CCACHE_NOHASHDIR="${CCACHE_NOHASHDIR:-true}"
    export CCACHE_SLOPPINESS="${CCACHE_SLOPPINESS:-time_macros}"
    ccache_flags=(-DCMAKE_C_COMPILER_LAUNCHER=ccache -DCMAKE_CXX_COMPILER_LAUNCHER=ccache)
  fi
  if [[ ! -f build/ui/CMakeCache.txt ]] || { [[ ${#ccache_flags[@]} -gt 0 ]] && ! grep -q '^CMAKE_CXX_COMPILER_LAUNCHER:.*=ccache$' build/ui/CMakeCache.txt 2>/dev/null; }; then
    cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON "${ccache_flags[@]}"
  fi
}

run_full() {
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=full"
    return 0
  fi
  echo "==> verify-smart: full verification"
  make check
}

resolve_base() {
  if [[ -n "${VERIFY_BASE:-}" ]]; then
    git rev-parse --verify "${VERIFY_BASE}" 2>/dev/null || true
    return 0
  fi
  local head_sha main_sha
  head_sha="$(git rev-parse HEAD 2>/dev/null || true)"
  main_sha="$(git rev-parse --verify main 2>/dev/null || true)"
  if [[ -n "${main_sha}" && "${main_sha}" != "${head_sha}" ]]; then
    git merge-base HEAD main 2>/dev/null || true
    return 0
  fi
  git rev-parse --verify HEAD~1 2>/dev/null || true
}

if [[ "${VERIFY_FULL:-0}" == "1" || "${CI:-}" == "true" ]]; then
  run_full
  exit 0
fi

BASE="$(resolve_base)"
if [[ -z "${BASE}" ]]; then
  run_full
  exit 0
fi

CHANGED="$(git diff --name-only "${BASE}..HEAD" 2>/dev/null || true)"
if [[ -z "${CHANGED}" ]]; then
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=docs"
    exit 0
  fi
  echo "==> verify-smart: empty diff vs ${BASE:0:12}; verifying metadata + artifacts"
  make proto-check version-check
  ensure_app_artifacts
  exit 0
fi

has_full_trigger=0
has_non_doc=0
has_non_version=0
has_version=0
has_go=0
has_proto_trigger=0
has_embedded_trigger=0
has_bridge_trigger=0
has_ui=0
has_scripts=0
go_dirs=()
go_closure_dirs=()
ui_paths=()

while IFS= read -r path; do
  [[ -n "${path}" ]] || continue
  case "${path}" in
    Makefile|CMakeLists.txt|go.mod|go.sum|scripts/verify*|scripts/proto-gate.sh|scripts/post-commit-build.sh|.github/*)
      has_full_trigger=1
      has_non_doc=1
      has_non_version=1
      ;;
    proto/*)
      has_non_doc=1
      has_non_version=1
      has_go=1
      has_proto_trigger=1
      has_bridge_trigger=1
      go_closure_dirs+=("pkg/protocol/v1")
      ;;
    pkg/protocol/v1/*)
      has_non_doc=1
      has_non_version=1
      has_go=1
      has_proto_trigger=1
      has_bridge_trigger=1
      go_closure_dirs+=("pkg/protocol/v1")
      ;;
    *.md|docs/*)
      ;;
    VERSION|CHANGELOG.md|RELEASING.md|go/internal/version/*|android/*|packaging/*)
      has_non_doc=1
      has_version=1
      ;;
    scripts/*)
      has_non_doc=1
      has_non_version=1
      has_scripts=1
      ;;
    ui/*)
      has_non_doc=1
      has_non_version=1
      has_ui=1
      ui_paths+=("${path}")
      case "${path}" in
        ui/cpp/core_bridge.*)
          has_bridge_trigger=1
          ;;
      esac
      ;;
    go/capi/*)
      has_non_doc=1
      has_non_version=1
      has_go=1
      has_embedded_trigger=1
      has_bridge_trigger=1
      go_dirs+=("$(dirname "${path}")")
      go_closure_dirs+=("$(dirname "${path}")")
      ;;
    go/*|pkg/*)
      has_non_doc=1
      has_non_version=1
      has_go=1
      go_dirs+=("$(dirname "${path}")")
      go_closure_dirs+=("$(dirname "${path}")")
      case "${path}" in
        pkg/*|go/internal/daemon/*|go/internal/embedded/*)
          has_embedded_trigger=1
          ;;
      esac
      case "${path}" in
        pkg/*)
          has_bridge_trigger=1
          ;;
      esac
      ;;
    *)
      has_full_trigger=1
      has_non_doc=1
      has_non_version=1
      ;;
  esac
done <<< "${CHANGED}"

if [[ "${has_full_trigger}" -eq 1 ]]; then
  run_full
  exit 0
fi

if [[ "${has_non_doc}" -eq 0 ]]; then
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=docs"
    exit 0
  fi
  echo "==> verify-smart: docs-only diff; running proto-check + version-check"
  make proto-check version-check
  ensure_app_artifacts
  exit 0
fi

if [[ "${has_non_version}" -eq 0 ]]; then
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=version"
    exit 0
  fi
  echo "==> verify-smart: version/packaging-only diff"
  make proto-check version-check version-check-test core-lib build-app validate-packaging version-surfaces
  exit 0
fi

if [[ "${has_scripts}" -eq 1 && "${has_go}" -eq 0 && "${has_ui}" -eq 0 ]]; then
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=scripts"
    exit 0
  fi
  echo "==> verify-smart: script diff; running workflow-test + metadata checks"
  make proto-check version-check workflow-test
  ensure_app_artifacts
  exit 0
fi

resolve_go_pkg_dir() {
  local d="$1"
  while [[ "${d}" != "." && "${d}" != "/" ]]; do
    if compgen -G "${REPO}/${d}/*.go" >/dev/null 2>&1; then
      printf '%s\n' "${d}"
      return 0
    fi
    d="$(dirname "${d}")"
  done
  return 1
}

DIRECT_GO_PKGS=()
CLOSURE_BASE_GO_PKGS=()
AFFECTED_GO_PKGS=()

resolve_go_pkg_list() {
  local mod="github.com/peerpolis/peerpolis-music"
  local -n _in_dirs=$1
  local -n _out_pkgs=$2
  local fail_on_missing="${3:-1}"
  local d pkg_dir
  declare -A seen_dirs=()
  for d in "${_in_dirs[@]}"; do
    pkg_dir="$(resolve_go_pkg_dir "${d}" || true)"
    if [[ -z "${pkg_dir}" ]]; then
      if [[ "${fail_on_missing}" -eq 1 ]]; then
        _out_pkgs=()
        return 0
      fi
      continue
    fi
    [[ -n "${seen_dirs[${pkg_dir}]:-}" ]] && continue
    seen_dirs["${pkg_dir}"]=1
    _out_pkgs+=("${mod}/${pkg_dir}")
  done
}

resolve_direct_go_pkgs() {
  resolve_go_pkg_list go_dirs DIRECT_GO_PKGS 1
  resolve_go_pkg_list go_closure_dirs CLOSURE_BASE_GO_PKGS 0
}

compute_affected_go_pkgs() {
  local direct_raw=""
  local p
  for p in "${CLOSURE_BASE_GO_PKGS[@]}"; do
    direct_raw+="${p}"$'\n'
  done
  [[ -n "${direct_raw}" ]] || return 0

  local go_scopes=("./go/...")
  if find "${REPO}/pkg" -name '*.go' -print -quit 2>/dev/null | grep -q .; then
    go_scopes=("./pkg/..." "./go/...")
  fi
  go list -f '{{.ImportPath}}|{{join .Imports " "}}|{{join .TestImports " "}} {{join .XTestImports " "}}' "${go_scopes[@]}" \
    | awk -v direct="${direct_raw}" '
      BEGIN {
        n = split(direct, arr, "\n")
        for (i = 1; i <= n; i++) {
          if (arr[i] != "") lib[arr[i]] = 1
        }
      }
      {
        split($0, parts, "|")
        pkg = parts[1]
        imp[pkg] = parts[2]
        timp[pkg] = parts[3]
        pkgs[++total] = pkg
      }
      END {
        changed = 1
        while (changed) {
          changed = 0
          for (i = 1; i <= total; i++) {
            p = pkgs[i]
            if (lib[p]) continue
            m = split(imp[p], darr, " ")
            for (j = 1; j <= m; j++) {
              if (lib[darr[j]]) {
                lib[p] = 1
                changed = 1
                break
              }
            }
          }
        }
        for (i = 1; i <= total; i++) {
          p = pkgs[i]
          affected = lib[p]
          if (!affected) {
            m = split(timp[p], tarr, " ")
            for (j = 1; j <= m; j++) {
              if (lib[tarr[j]]) {
                affected = 1
                break
              }
            }
          }
          if (affected) print p
        }
      }
    '
}

GO_DIRECT_TEST_PKGS=()
GO_AFFECTED_TEST_PKGS=()

if [[ "${has_go}" -eq 1 ]]; then
  resolve_direct_go_pkgs
  while IFS= read -r pkg; do
    [[ -n "${pkg}" ]] && AFFECTED_GO_PKGS+=("${pkg}")
  done < <(compute_affected_go_pkgs)

  if [[ "${#AFFECTED_GO_PKGS[@]}" -eq 0 ]]; then
    run_full
    exit 0
  fi

  for pkg in "${DIRECT_GO_PKGS[@]}"; do
    case "${pkg}" in
      github.com/peerpolis/peerpolis-music/go/capi*) ;;
      *) GO_DIRECT_TEST_PKGS+=("${pkg}") ;;
    esac
  done
  for pkg in "${AFFECTED_GO_PKGS[@]}"; do
    case "${pkg}" in
      github.com/peerpolis/peerpolis-music/go/capi*) ;;
      *) GO_AFFECTED_TEST_PKGS+=("${pkg}") ;;
    esac
  done
fi

UI_MODE="none"
UI_BUILD_TARGETS=()
UI_CTEST_NAMES=()

compute_affected_ui_tests() {
  local cmake_file="${REPO}/ui/tests/CMakeLists.txt"
  [[ -f "${cmake_file}" ]] || { UI_MODE="full"; return 0; }

  declare -A target_to_tests=()
  declare -A seen_targets=()
  declare -A seen_tests=()
  local total_tests=0
  local line tname cmd_target
  while IFS= read -r line; do
    if [[ "${line}" =~ add_test\([[:space:]]*NAME[[:space:]]+([A-Za-z0-9_]+)[[:space:]]+COMMAND[[:space:]]+([A-Za-z0-9_]+) ]]; then
      tname="${BASH_REMATCH[1]}"
      cmd_target="${BASH_REMATCH[2]}"
      target_to_tests["${cmd_target}"]+="${tname} "
      total_tests=$((total_tests + 1))
    fi
  done < <(tr '\n' ' ' < "${cmake_file}" | sed 's/add_test/\nadd_test/g' | grep '^add_test')

  add_target_match() {
    local tgt="$1"
    [[ -n "${tgt}" && -n "${target_to_tests[${tgt}]:-}" ]] || return 1
    if [[ -z "${seen_targets[${tgt}]:-}" ]]; then
      seen_targets["${tgt}"]=1
      UI_BUILD_TARGETS+=("${tgt}")
    fi
    local tn
    for tn in ${target_to_tests[${tgt}]}; do
      if [[ -z "${seen_tests[${tn}]:-}" ]]; then
        seen_tests["${tn}"]=1
        UI_CTEST_NAMES+=("${tn}")
      fi
    done
    return 0
  }

  local p stem pascal matched parent_qml parent_stem test_file cand_tgt
  for p in "${ui_paths[@]}"; do
    case "${p}" in
      ui/qml/Main.qml|ui/qml/qmldir|ui/qml/theme/*|ui/cpp/core_bridge.*|ui/tests/CMakeLists.txt|ui/tests/*.h|ui/tests/check_cli_version.cmake|ui/resources/*)
        UI_MODE="full"
        return 0
        ;;
      ui/cpp/main.cpp|ui/cpp/peerpolis_version.h.in)
        add_target_match "test_m17_ui" || { UI_MODE="full"; return 0; }
        if [[ -z "${seen_tests[cli_version]:-}" ]]; then
          seen_tests["cli_version"]=1
          UI_CTEST_NAMES+=("cli_version")
        fi
        ;;
      ui/tests/*.cpp)
        stem="$(basename "${p}" .cpp)"
        add_target_match "${stem}" || { UI_MODE="full"; return 0; }
        ;;
      ui/cpp/*.cpp|ui/cpp/*.h)
        stem="$(basename "${p}")"
        stem="${stem%.*}"
        pascal="$(awk -F_ '{for(i=1;i<=NF;i++) printf toupper(substr($i,1,1)) substr($i,2)}' <<<"${stem}")"
        matched=0
        while IFS= read -r test_file; do
          [[ -n "${test_file}" ]] || continue
          cand_tgt="$(basename "${test_file}" .cpp)"
          if add_target_match "${cand_tgt}"; then
            matched=1
          fi
        done < <(grep -rilE "(${stem}\.h|${pascal})" "${REPO}/ui/tests"/*.cpp 2>/dev/null || true)
        [[ "${matched}" -eq 1 ]] || { UI_MODE="full"; return 0; }
        ;;
      ui/qml/*.qml|ui/qml/*/*.qml|ui/qml/*/*/*.qml)
        stem="$(basename "${p}" .qml)"
        matched=0
        search_terms=("${stem}")
        # Expand 1-hop parent QML components/views (excluding root shell Main.qml) that reference this component.
        while IFS= read -r parent_qml; do
          [[ -n "${parent_qml}" ]] || continue
          parent_stem="$(basename "${parent_qml}" .qml)"
          [[ "${parent_stem}" == "Main" ]] && continue
          search_terms+=("${parent_stem}")
        done < <(grep -rlF "${stem}" "${REPO}/ui/qml" 2>/dev/null | grep -v "^${REPO}/${p}$" || true)

        local pat=""
        for t in "${search_terms[@]}"; do
          [[ -z "${pat}" ]] && pat="${t}" || pat="${pat}|${t}"
        done
        while IFS= read -r test_file; do
          [[ -n "${test_file}" ]] || continue
          cand_tgt="$(basename "${test_file}" .cpp)"
          if add_target_match "${cand_tgt}"; then
            matched=1
          fi
        done < <(grep -rilE "(${pat})" "${REPO}/ui/tests"/*.cpp 2>/dev/null || true)
        [[ "${matched}" -eq 1 ]] || { UI_MODE="full"; return 0; }
        ;;
      *)
        UI_MODE="full"
        return 0
        ;;
    esac
  done

  if [[ "${#UI_CTEST_NAMES[@]}" -eq 0 ]]; then
    UI_MODE="full"
    return 0
  fi
  if [[ "${total_tests}" -gt 0 && $(( ${#UI_CTEST_NAMES[@]} * 2 )) -gt "${total_tests}" ]]; then
    UI_MODE="full"
    return 0
  fi
  UI_MODE="targeted"
}

if [[ "${has_ui}" -eq 1 ]]; then
  compute_affected_ui_tests
fi

if [[ "${EXPLAIN}" -eq 1 ]]; then
  if [[ "${has_go}" -eq 1 && "${has_ui}" -eq 1 ]]; then
    echo "mode=go+ui count=${#GO_AFFECTED_TEST_PKGS[@]} direct=${#GO_DIRECT_TEST_PKGS[@]} embedded=${has_embedded_trigger} bridge=${has_bridge_trigger} ui_mode=${UI_MODE} ui_count=${#UI_CTEST_NAMES[@]}"
    printf 'direct=%s\n' "${GO_DIRECT_TEST_PKGS[@]}"
    printf 'pkg=%s\n' "${GO_AFFECTED_TEST_PKGS[@]}"
    if [[ "${UI_MODE}" == "targeted" ]]; then
      printf 'ui_test=%s\n' "${UI_CTEST_NAMES[@]}"
    fi
  elif [[ "${has_ui}" -eq 1 ]]; then
    echo "mode=ui-only ui_mode=${UI_MODE} ui_count=${#UI_CTEST_NAMES[@]} bridge=${has_bridge_trigger}"
    if [[ "${UI_MODE}" == "targeted" ]]; then
      printf 'ui_test=%s\n' "${UI_CTEST_NAMES[@]}"
    fi
  else
    echo "mode=go-only count=${#GO_AFFECTED_TEST_PKGS[@]} direct=${#GO_DIRECT_TEST_PKGS[@]} embedded=${has_embedded_trigger} bridge=${has_bridge_trigger}"
    printf 'direct=%s\n' "${GO_DIRECT_TEST_PKGS[@]}"
    printf 'pkg=%s\n' "${GO_AFFECTED_TEST_PKGS[@]}"
  fi
  exit 0
fi

echo "==> verify-smart: go=${has_go} ui=${has_ui} ui_mode=${UI_MODE} go_direct=${#GO_DIRECT_TEST_PKGS[@]} go_affected=${#GO_AFFECTED_TEST_PKGS[@]} embedded=${has_embedded_trigger} bridge=${has_bridge_trigger}"
make proto-check version-check

old_hdr_hash=""
if [[ -f build/lib/libmusiccore.h ]]; then
  old_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
fi

if [[ "${has_go}" -eq 1 ]]; then
  CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
  go vet ./pkg/... ./go/...
  if [[ "${#GO_AFFECTED_TEST_PKGS[@]}" -gt 0 ]]; then
    CGO_ENABLED=0 go test "${GO_AFFECTED_TEST_PKGS[@]}"
    if [[ "${VERIFY_RACE:-1}" != "0" ]]; then
      if [[ "${VERIFY_FULL_RACE:-0}" == "1" ]]; then
        go test -race "${GO_AFFECTED_TEST_PKGS[@]}"
      elif [[ "${#GO_DIRECT_TEST_PKGS[@]}" -gt 0 ]]; then
        go test -race "${GO_DIRECT_TEST_PKGS[@]}"
      fi
    fi
    if [[ "${has_embedded_trigger}" -eq 1 ]]; then
      CGO_ENABLED=0 go build -tags embedded_node ./pkg/... ./go/internal/...
      CGO_ENABLED=0 go test -tags embedded_node "${GO_AFFECTED_TEST_PKGS[@]}"
      if [[ "${VERIFY_RACE:-1}" != "0" ]]; then
        if [[ "${VERIFY_FULL_RACE:-0}" == "1" ]]; then
          go test -race -tags embedded_node "${GO_AFFECTED_TEST_PKGS[@]}"
        elif [[ "${#GO_DIRECT_TEST_PKGS[@]}" -gt 0 ]]; then
          go test -race -tags embedded_node "${GO_DIRECT_TEST_PKGS[@]}"
        fi
      fi
    elif [[ "${has_proto_trigger}" -eq 1 ]]; then
      CGO_ENABLED=0 go build -tags embedded_node ./pkg/... ./go/internal/...
    fi
  fi
  make core-lib
fi

new_hdr_hash=""
if [[ -f build/lib/libmusiccore.h ]]; then
  new_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
fi
if [[ -n "${old_hdr_hash}" && "${new_hdr_hash}" != "${old_hdr_hash}" ]]; then
  has_bridge_trigger=1
fi

run_bridge_smoke=0
if [[ "${has_bridge_trigger}" -eq 1 && "${UI_MODE}" != "full" ]]; then
  run_bridge_smoke=1
fi

CTEST_JOBS="${CTEST_PARALLEL:-$(nproc 2>/dev/null || echo 4)}"

if [[ "${has_ui}" -eq 1 ]]; then
  if [[ "${UI_MODE}" == "full" ]]; then
    make build-ui test-ui version-surfaces
  else
    make core-lib
    configure_ui_build
    targets=(peerpolis-music "${UI_BUILD_TARGETS[@]}")
    if [[ "${run_bridge_smoke}" -eq 1 ]]; then
      targets+=(test_bridge_smoke)
      UI_CTEST_NAMES+=(bridge_smoke)
    fi
    cmake --build build/ui --target "${targets[@]}"
    ctest_regex="$(IFS='|'; echo "${UI_CTEST_NAMES[*]}")"
    QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --parallel "${CTEST_JOBS}" --output-on-failure -R "^(${ctest_regex})$"
    make version-surfaces
  fi
else
  make build-app version-surfaces
  if [[ "${run_bridge_smoke}" -eq 1 ]]; then
    configure_ui_build
    cmake --build build/ui --target test_bridge_smoke
    QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui -R '^bridge_smoke$' --output-on-failure
  fi
fi

if [[ "${has_version}" -eq 1 && "${UI_MODE}" != "full" ]]; then
  make version-check-test validate-packaging
fi
