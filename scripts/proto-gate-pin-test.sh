#!/usr/bin/env bash
# Hermetic tests for the contract pin semantics of scripts/proto-gate.sh and
# scripts/sync-proto.sh.
#
# The pin must identify the last core commit that changed proto/peerpolis/v1, never
# the core repository's HEAD. A docs-only core commit must produce no sync, no
# `make proto`, and no staged paths; a stale pin with identical content must be
# repaired without regenerating bindings.
#
# Offline and toolchain-free: temporary git repositories, stubbed make/protoc.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "${WORK}"' EXIT

passed=0
failed=0
ok() { echo "proto-gate-pin-test: ok — $*"; passed=$((passed + 1)); }
fail() { echo "proto-gate-pin-test: FAIL — $*" >&2; failed=$((failed + 1)); }
require() { [[ "$1" == "$2" ]] || fail "$3 (expected '$2', got '$1')"; }

# --- stubs -------------------------------------------------------------------
STUB_BIN="${WORK}/bin"
mkdir -p "${STUB_BIN}"

cat > "${STUB_BIN}/make" <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "${MAKE_LOG:?MAKE_LOG is required}"
exit 0
EOF
chmod +x "${STUB_BIN}/make"

cat > "${STUB_BIN}/protoc" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
out=""
for arg in "$@"; do
  case "${arg}" in
    --go_out=*) out="${arg#--go_out=}" ;;
  esac
done
[[ -n "${out}" ]] || { echo "stub protoc: missing --go_out" >&2; exit 1; }
mkdir -p "${out}/pkg/protocol/v1"
if [[ -n "${STUB_GEN_SRC:-}" && -d "${STUB_GEN_SRC}" ]]; then
  cp -a "${STUB_GEN_SRC}/." "${out}/pkg/protocol/v1/"
fi
EOF
chmod +x "${STUB_BIN}/protoc"
for tool in protoc-gen-go protoc-gen-go-grpc; do
  printf '#!/usr/bin/env bash\nexit 0\n' > "${STUB_BIN}/${tool}"
  chmod +x "${STUB_BIN}/${tool}"
done
export PATH="${STUB_BIN}:${PATH}"

# --- fixtures ----------------------------------------------------------------
CORE=""
CLIENT=""
MAKE_LOG=""
PROTO_COMMIT=""
DOCS_COMMIT=""

write_protos() {
  local dir="$1" marker="$2"
  mkdir -p "${dir}/proto/peerpolis/v1"
  printf 'syntax = "proto3";\npackage peerpolis.v1;\n\n// api %s\n' "${marker}" \
    > "${dir}/proto/peerpolis/v1/api.proto"
  printf 'syntax = "proto3";\npackage peerpolis.v1;\n\n// core %s\n' "${marker}" \
    > "${dir}/proto/peerpolis/v1/core.proto"
}

init_repo() {
  git init -q -b main "$1"
  git -C "$1" config user.name "proto-gate-pin-test"
  git -C "$1" config user.email "proto-gate-pin-test@example.invalid"
}

new_core() {
  local dir="$1" marker="$2"
  init_repo "${dir}"
  write_protos "${dir}" "${marker}"
  git -C "${dir}" add -A
  git -C "${dir}" commit -qm "feat: contract ${marker}"
  PROTO_COMMIT="$(git -C "${dir}" rev-parse HEAD)"
  echo "note" > "${dir}/README.md"
  git -C "${dir}" add -A
  git -C "${dir}" commit -qm "docs: readme after the contract"
  DOCS_COMMIT="$(git -C "${dir}" rev-parse HEAD)"
}

new_client() {
  local core="$1" dir="$2"
  init_repo "${dir}"
  mkdir -p "${dir}/scripts" "${dir}/pkg/protocol/v1" "${dir}/proto/peerpolis/v1"
  cp "${ROOT}/scripts/proto-gate.sh" "${ROOT}/scripts/sync-proto.sh" "${dir}/scripts/"
  chmod +x "${dir}/scripts/"*.sh
  ( cd "${dir}" && ./scripts/sync-proto.sh "${core}" >/dev/null )
  git -C "${dir}" add -A
  git -C "${dir}" commit -qm "chore: seed mirrored contract"
}

setup() {
  local tag="$1" marker="$2"
  CORE="${WORK}/core-${tag}"
  CLIENT="${WORK}/client-${tag}"
  MAKE_LOG="${WORK}/make-${tag}.log"
  : > "${MAKE_LOG}"
  new_core "${CORE}" "${marker}"
  new_client "${CORE}" "${CLIENT}"
  export PEERPOLIS_CORE_REPO="${CORE}"
  export MAKE_LOG
  export STUB_GEN_SRC="${CLIENT}/pkg/protocol/v1"
}

pin_field() { sed -n "s/^$1=//p" "${CLIENT}/proto/peerpolis/v1/.synced-from" | head -n1; }
make_calls() { grep -c . "${MAKE_LOG}" || true; }
client_status() { git -C "${CLIENT}" status --porcelain; }

run_gate() {
  local mode="$1"
  ( cd "${CLIENT}" && ./scripts/proto-gate.sh "${mode}" )
}

make_legacy_pin() {
  local pin="${CLIENT}/proto/peerpolis/v1/.synced-from"
  sed -i "s/^core_commit=.*/core_commit=${DOCS_COMMIT}/" "${pin}"
  sed -i "s/^core_commit_subject=.*/core_commit_subject=docs: readme after the contract/" "${pin}"
  git -C "${CLIENT}" add -A
  git -C "${CLIENT}" commit -qm "chore: legacy pin recorded a docs commit"
}

# --- T0: the pin records the contract commit, not the docs commit -------------
setup t0 v1
require "$(pin_field core_commit)" "${PROTO_COMMIT}" "T0 pin must record the contract commit"
require "$(pin_field core_commit_subject)" "feat: contract v1" "T0 pin subject must be the contract commit subject"
[[ "$(pin_field core_commit)" != "${DOCS_COMMIT}" ]] \
  || fail "T0 pin must not record a docs-only commit"
ok "T0 pin records the contract commit, not HEAD"

# --- T1: a docs-only core commit produces no sync, no build, no staging ------
setup t1 v1
printf 'more docs\n' >> "${CORE}/README.md"
git -C "${CORE}" add -A
git -C "${CORE}" commit -qm "docs: another note"
before_pin="$(sha256sum "${CLIENT}/proto/peerpolis/v1/.synced-from" | awk '{print $1}')"

run_gate --hook
after_pin="$(sha256sum "${CLIENT}/proto/peerpolis/v1/.synced-from" | awk '{print $1}')"
require "$(make_calls)" "0" "T1 must not run make proto"
require "${after_pin}" "${before_pin}" "T1 must not rewrite the pin"
require "$(client_status)" "" "T1 must not stage anything"
ok "T1 docs-only core commit is inert"

# --- T2: a real contract change syncs and re-pins to the contract commit -----
setup t2 v1
printf '// changed\n' >> "${CORE}/proto/peerpolis/v1/api.proto"
git -C "${CORE}" add -A
git -C "${CORE}" commit -qm "feat: contract v2"
new_contract="$(git -C "${CORE}" rev-parse HEAD)"
echo "note" >> "${CORE}/README.md"
git -C "${CORE}" add -A
git -C "${CORE}" commit -qm "docs: note after v2"

run_gate --hook
require "$(make_calls)" "1" "T2 must regenerate bindings exactly once"
require "$(pin_field core_commit)" "${new_contract}" "T2 pin must move to the new contract commit"
require "$(cat "${CLIENT}/proto/peerpolis/v1/api.proto")" \
  "$(cat "${CORE}/proto/peerpolis/v1/api.proto")" "T2 mirror must match the core contract"
status="$(client_status)"
[[ "${status}" == *".synced-from"* ]] || fail "T2 must stage the pin"
[[ "${status}" == *"api.proto"* ]] || fail "T2 must stage the changed mirror proto"
ok "T2 contract change syncs and re-pins to the contract commit"

# --- T3: a legacy pin at a docs commit is repaired without regenerating ------
setup t3 v1
make_legacy_pin

run_gate --hook
require "$(make_calls)" "0" "T3 pin-only repair must not run make proto"
require "$(pin_field core_commit)" "${PROTO_COMMIT}" "T3 must repair the pin to the contract commit"
stage_count="$(client_status | wc -l | tr -d ' ')"
require "${stage_count}" "1" "T3 must stage exactly the pin"
require "$(client_status)" "M  proto/peerpolis/v1/.synced-from" "T3 must stage only .synced-from"
ok "T3 legacy pin is repaired without touching the protos"

# --- T4: --check tolerates a stale pin when content matches ------------------
setup t4 v1
make_legacy_pin

run_gate --check
require "$(make_calls)" "0" "T4 check must not run make proto"
require "$(client_status)" "" "T4 check must not write"
require "$(pin_field core_commit)" "${DOCS_COMMIT}" "T4 check must not repair the pin"
ok "T4 --check ignores pin staleness and writes nothing"

# --- T5: a dirty core contract is still refused ------------------------------
setup t5 v1
printf '// dirty\n' >> "${CORE}/proto/peerpolis/v1/api.proto"
if run_gate --hook 2>"${WORK}/t5.err"; then
  fail "T5 must refuse a dirty core contract"
fi
[[ "$(cat "${WORK}/t5.err")" == *"uncommitted proto changes"* ]] \
  || fail "T5 must explain the dirty contract"
require "$(make_calls)" "0" "T5 must not build"
ok "T5 dirty core contract is refused"

# --- T6: the pin is deterministic -------------------------------------------
setup t6 v1
( cd "${CLIENT}" && ./scripts/sync-proto.sh "${CORE}" >/dev/null )
first="$(sha256sum "${CLIENT}/proto/peerpolis/v1/.synced-from" | awk '{print $1}')"
( cd "${CLIENT}" && ./scripts/sync-proto.sh "${CORE}" >/dev/null )
second="$(sha256sum "${CLIENT}/proto/peerpolis/v1/.synced-from" | awk '{print $1}')"
require "${second}" "${first}" "T6 repeated syncs must produce identical pins"
ok "T6 pin is deterministic"

# --- T7: sync falls back to HEAD with a warning when no commit touches proto --
CORE="${WORK}/core-t7"
init_repo "${CORE}"
echo "no protos yet" > "${CORE}/README.md"
git -C "${CORE}" add -A
git -C "${CORE}" commit -qm "chore: empty contract"
write_protos "${CORE}" "untracked"
t7_client="${WORK}/client-t7"
init_repo "${t7_client}"
mkdir -p "${t7_client}/proto/peerpolis/v1" "${t7_client}/scripts"
cp "${ROOT}/scripts/sync-proto.sh" "${t7_client}/scripts/"
chmod +x "${t7_client}/scripts/sync-proto.sh"
( cd "${t7_client}" && ./scripts/sync-proto.sh "${CORE}" 2>"${WORK}/t7.err" >/dev/null )
[[ "$(cat "${WORK}/t7.err")" == *"pinning HEAD as a fallback"* ]] \
  || fail "T7 must warn about the HEAD fallback"
require "$(sed -n 's/^core_commit=//p' "${t7_client}/proto/peerpolis/v1/.synced-from")" \
  "$(git -C "${CORE}" rev-parse HEAD)" "T7 must pin HEAD as a fallback"
ok "T7 sync falls back to HEAD with a warning"

# --- T8: missing sibling core verifies against the pin (check mode) ----------
setup t8 v1
( cd "${CLIENT}" && PEERPOLIS_CORE_REPO="${WORK}/does-not-exist" ./scripts/proto-gate.sh --check )
require "$(make_calls)" "0" "T8 check must not build"
ok "T8 check works without a sibling core"

# --- T9: GIT_* exported by the pre-commit hook does not poison the pin ------
setup t9 v1
pin_client="${CLIENT}/proto/peerpolis/v1/.synced-from"
( cd "${CLIENT}" && GIT_DIR="${CLIENT}/.git" GIT_INDEX_FILE="${CLIENT}/.git/index" \
    ./scripts/sync-proto.sh "${CORE}" >/dev/null )
require "$(pin_field core_commit)" "${PROTO_COMMIT}" "T9 pin must survive exported GIT_* variables"
ok "T9 exported GIT_* variables do not poison the pin"

# --- summary -----------------------------------------------------------------
echo "proto-gate-pin-test: ${passed} passed, ${failed} failed"
[[ ${failed} -eq 0 ]] || exit 1
