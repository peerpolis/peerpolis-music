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
has_go=0
has_embedded_trigger=0
has_ui=0
has_scripts=0
go_dirs=()

while IFS= read -r path; do
  [[ -n "${path}" ]] || continue
  case "${path}" in
    Makefile|CMakeLists.txt|go.mod|go.sum|proto/*|go/capi/*|scripts/verify*|scripts/proto-gate.sh|scripts/post-commit-build.sh|.github/*)
      has_full_trigger=1
      has_non_doc=1
      has_non_version=1
      ;;
    *.md|docs/*)
      ;;
    VERSION|CHANGELOG.md|RELEASING.md|go/internal/version/*|android/*|packaging/*)
      has_non_doc=1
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
      ;;
    go/*|pkg/*)
      has_non_doc=1
      has_non_version=1
      has_go=1
      go_dirs+=("$(dirname "${path}")")
      case "${path}" in
        pkg/*|go/internal/daemon/*|go/capi/*)
          has_embedded_trigger=1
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

if [[ "${has_full_trigger}" -eq 1 ]] || [[ "${has_go}" -eq 1 && "${has_ui}" -eq 1 ]]; then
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

if [[ "${has_ui}" -eq 1 && "${has_go}" -eq 0 ]]; then
  if [[ "${EXPLAIN}" -eq 1 ]]; then
    echo "mode=ui-only"
    exit 0
  fi
  echo "==> verify-smart: UI-only diff; building UI + running parallel ctest"
  make proto-check version-check build-ui test-ui version-surfaces
  exit 0
fi

# Go-only diff: compute affected packages (direct + reverse test closure).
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

compute_affected_pkgs() {
  local mod="github.com/peerpolis/peerpolis-music"
  local direct_raw=""
  local d pkg_dir
  declare -A seen_dirs=()
  for d in "${go_dirs[@]}"; do
    pkg_dir="$(resolve_go_pkg_dir "${d}" || true)"
    [[ -n "${pkg_dir}" ]] || return 0
    [[ -n "${seen_dirs[${pkg_dir}]:-}" ]] && continue
    seen_dirs["${pkg_dir}"]=1
    direct_raw+="${mod}/${pkg_dir}"$'\n'
  done

  local go_scopes=("./go/...")
  if find "${REPO}/pkg" -name '*.go' -print -quit 2>/dev/null | grep -q .; then
    go_scopes=("./pkg/..." "./go/...")
  fi
  go list -f '{{.ImportPath}}|{{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' "${go_scopes[@]}" \
    | awk -v direct="${direct_raw}" '
      BEGIN {
        n = split(direct, arr, "\n")
        for (i = 1; i <= n; i++) {
          if (arr[i] != "") target[arr[i]] = 1
        }
      }
      {
        split($0, parts, "|")
        pkg = parts[1]
        deps[pkg] = parts[2]
        pkgs[++total] = pkg
      }
      END {
        changed = 1
        while (changed) {
          changed = 0
          for (i = 1; i <= total; i++) {
            p = pkgs[i]
            if (target[p]) continue
            m = split(deps[p], darr, " ")
            for (j = 1; j <= m; j++) {
              if (target[darr[j]]) {
                target[p] = 1
                changed = 1
                break
              }
            }
          }
        }
        for (i = 1; i <= total; i++) {
          if (target[pkgs[i]]) print pkgs[i]
        }
      }
    '
}

AFFECTED_PKGS=()
while IFS= read -r pkg; do
  [[ -n "${pkg}" ]] && AFFECTED_PKGS+=("${pkg}")
done < <(compute_affected_pkgs)

if [[ "${#AFFECTED_PKGS[@]}" -eq 0 ]]; then
  run_full
  exit 0
fi

# Filter out ./go/capi (it has CGo exports; covered by core-lib + bridge_smoke).
GO_TEST_PKGS=()
touches_app=0
for pkg in "${AFFECTED_PKGS[@]}"; do
  case "${pkg}" in
    github.com/peerpolis/peerpolis-music/go/capi*) touches_app=1 ;;
    github.com/peerpolis/peerpolis-music/go/internal/app*)
      touches_app=1
      GO_TEST_PKGS+=("${pkg}")
      ;;
    *)
      GO_TEST_PKGS+=("${pkg}")
      ;;
  esac
done

if [[ "${EXPLAIN}" -eq 1 ]]; then
  echo "mode=go-only count=${#GO_TEST_PKGS[@]} embedded=${has_embedded_trigger} bridge=${touches_app}"
  printf 'pkg=%s\n' "${GO_TEST_PKGS[@]}"
  exit 0
fi

echo "==> verify-smart: Go-only diff (${#GO_TEST_PKGS[@]} package(s), embedded=${has_embedded_trigger}, bridge=${touches_app})"
make proto-check version-check
CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
go vet ./pkg/... ./go/...
if [[ "${#GO_TEST_PKGS[@]}" -gt 0 ]]; then
  CGO_ENABLED=0 go test "${GO_TEST_PKGS[@]}"
  go test -race "${GO_TEST_PKGS[@]}"
  if [[ "${has_embedded_trigger}" -eq 1 ]]; then
    CGO_ENABLED=0 go build -tags embedded_node ./pkg/... ./go/internal/...
    CGO_ENABLED=0 go test -tags embedded_node "${GO_TEST_PKGS[@]}"
    go test -race -tags embedded_node "${GO_TEST_PKGS[@]}"
  fi
fi

old_hdr_hash=""
if [[ -f build/lib/libmusiccore.h ]]; then
  old_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
fi
make build-app version-surfaces
new_hdr_hash=""
if [[ -f build/lib/libmusiccore.h ]]; then
  new_hdr_hash="$(sha256sum build/lib/libmusiccore.h | awk '{print $1}')"
fi

if [[ "${touches_app}" -eq 1 || "${new_hdr_hash}" != "${old_hdr_hash}" ]]; then
  cmake --build build/ui --target test_bridge_smoke
  QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui -R '^bridge_smoke$' --output-on-failure
fi
