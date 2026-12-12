#!/usr/bin/env bash
# Negative fixture harness for scripts/version-check.sh.
#
# Builds one clean standalone copy of the repository's version-bearing files
# (with no .git directory and no sibling ../peerpolis checkout), then clones it
# per test case, mutates a single surface, and verifies both the exit code and
# the expected operator-facing error message.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

BASE="$WORK_DIR/base"
mkdir -p \
  "$BASE/go/internal/version/versiongen" \
  "$BASE/go/internal/app" \
  "$BASE/go/internal/metadata" \
  "$BASE/go/internal/resolvers" \
  "$BASE/ui/cpp" \
  "$BASE/android" \
  "$BASE/packaging/appimage" \
  "$BASE/packaging/flatpak" \
  "$BASE/packaging/linux" \
  "$BASE/scripts"

copy_rel() {
  local rel="$1"
  cp "$ROOT_DIR/$rel" "$BASE/$rel"
}

copy_rel "VERSION"
copy_rel "CMakeLists.txt"
copy_rel "Makefile"
copy_rel "CHANGELOG.md"
copy_rel "RELEASING.md"
copy_rel "go/internal/version/version.go"
copy_rel "go/internal/version/version_gen.go"
copy_rel "go/internal/version/versiongen/main.go"
copy_rel "go/internal/app/router.go"
copy_rel "go/internal/metadata/ratelimit.go"
copy_rel "go/internal/resolvers/http_addon.go"
copy_rel "ui/cpp/main.cpp"
copy_rel "ui/cpp/peerpolis_version.h.in"
copy_rel "android/version.properties"
copy_rel "android/build.gradle"
copy_rel "packaging/appimage/build-appimage.sh"
copy_rel "packaging/flatpak/org.peerpolis.music.yml"
copy_rel "packaging/linux/org.peerpolis.music.metainfo.xml"
copy_rel "scripts/version-check.sh"
copy_rel "scripts/bump-version.sh"
copy_rel "scripts/verify-version-surfaces.sh"
chmod +x "$BASE/scripts/version-check.sh" "$BASE/scripts/bump-version.sh" "$BASE/scripts/verify-version-surfaces.sh" "$BASE/packaging/appimage/build-appimage.sh"

VERSION_VALUE="$(sed -n '1p' "$BASE/VERSION")"
IFS='.' read -r VER_MAJ VER_MIN VER_PAT <<<"$VERSION_VALUE"
NEXT_PATCH="${VER_MAJ}.${VER_MIN}.$((VER_PAT + 1))"
PREV_CODE=$(( VER_MAJ * 1000000 + (VER_MIN > 0 ? VER_MIN - 1 : 0) * 1000 + VER_PAT ))

passed=0
failed=0

new_case_dir() {
  local name="$1"
  local d="$WORK_DIR/case_${name}"
  rm -rf "$d"
  cp -a "$BASE" "$d"
  printf '%s' "$d"
}

assert_pass() {
  local name="$1" dir="$2"
  shift 2
  local out status=0
  out="$("$dir/scripts/version-check.sh" "$@" 2>&1)" || status=$?
  if [[ "$status" -ne 0 ]]; then
    printf 'FAIL [%s]: expected exit 0, got %d\n%s\n' "$name" "$status" "$out" >&2
    failed=$((failed + 1))
  else
    passed=$((passed + 1))
  fi
}

assert_fail() {
  local name="$1" dir="$2" want_status="$3" needle="$4"
  shift 4
  local out status=0
  out="$("$dir/scripts/version-check.sh" "$@" 2>&1)" || status=$?
  if [[ "$status" -ne "$want_status" ]]; then
    printf 'FAIL [%s]: expected exit %d, got %d\n%s\n' "$name" "$want_status" "$status" "$out" >&2
    failed=$((failed + 1))
  elif ! grep -Fq -- "$needle" <<<"$out"; then
    printf 'FAIL [%s]: expected output to contain %q, got:\n%s\n' "$name" "$needle" "$out" >&2
    failed=$((failed + 1))
  else
    passed=$((passed + 1))
  fi
}

# 1. Clean fixture passes.
d="$(new_case_dir 01)"
assert_pass "01_clean_fixture" "$d"

# 2. Matching --tag v<VERSION> passes.
d="$(new_case_dir 02)"
assert_pass "02_matching_tag" "$d" --tag "v${VERSION_VALUE}"

# 3. Mismatched --tag fails.
d="$(new_case_dir 03)"
assert_fail "03_mismatched_tag" "$d" 1 "does not match VERSION" --tag "v${NEXT_PATCH}"

# 4. Tag without leading v fails.
d="$(new_case_dir 04)"
assert_fail "04_tag_no_v" "$d" 1 "must match vMAJOR.MINOR.PATCH" --tag "${VERSION_VALUE}"

# 5. Tag with prerelease suffix fails.
d="$(new_case_dir 05)"
assert_fail "05_tag_suffix" "$d" 1 "must match vMAJOR.MINOR.PATCH" --tag "v${VERSION_VALUE}-rc1"

# 6. Missing VERSION fails.
d="$(new_case_dir 06)"
rm -f "$d/VERSION"
assert_fail "06_missing_version" "$d" 1 "VERSION file not found"

# 7. Leading v in VERSION fails.
d="$(new_case_dir 07)"
printf 'v%s\n' "$VERSION_VALUE" > "$d/VERSION"
assert_fail "07_leading_v" "$d" 1 "bare MAJOR.MINOR.PATCH"

# 8. -dev suffix in VERSION fails.
d="$(new_case_dir 08)"
printf '%s-dev\n' "$VERSION_VALUE" > "$d/VERSION"
assert_fail "08_dash_dev" "$d" 1 "bare MAJOR.MINOR.PATCH"

# 9. +dev suffix in VERSION fails.
d="$(new_case_dir 09)"
printf '%s+dev\n' "$VERSION_VALUE" > "$d/VERSION"
assert_fail "09_plus_dev" "$d" 1 "bare MAJOR.MINOR.PATCH"

# 10a-e. Short / multiline / CRLF / empty / BOM VERSION fail with distinct messages.
d="$(new_case_dir 10a)"
printf '0.5\n' > "$d/VERSION"
assert_fail "10a_short_version" "$d" 1 "bare MAJOR.MINOR.PATCH"

d="$(new_case_dir 10b)"
printf '%s\n%s\n' "$VERSION_VALUE" "$NEXT_PATCH" > "$d/VERSION"
assert_fail "10b_multiline_version" "$d" 1 "exactly one LF-terminated line"

d="$(new_case_dir 10c)"
printf '%s\r\n' "$VERSION_VALUE" > "$d/VERSION"
assert_fail "10c_crlf_version" "$d" 1 "LF line endings"

d="$(new_case_dir 10d)"
: > "$d/VERSION"
assert_fail "10d_empty_version" "$d" 1 "must not be empty"

d="$(new_case_dir 10e)"
printf '\xef\xbb\xbf%s\n' "$VERSION_VALUE" > "$d/VERSION"
assert_fail "10e_bom_version" "$d" 1 "UTF-8 BOM"

# 11. Generated Go constant drift fails.
d="$(new_case_dir 11)"
sed -i "s/const releaseVersion = \"${VERSION_VALUE}\"/const releaseVersion = \"0.4.0\"/" "$d/go/internal/version/version_gen.go"
assert_fail "11_go_gen_drift" "$d" 1 "version_gen.go declares '0.4.0' but VERSION is '${VERSION_VALUE}'"

# 12. Generated Go header removed fails.
d="$(new_case_dir 12)"
sed -i '1d' "$d/go/internal/version/version_gen.go"
assert_fail "12_go_gen_header_removed" "$d" 1 "DO NOT EDIT generated header"

# 13. Go dev default changed to -dev fails.
d="$(new_case_dir 13)"
sed -i 's/+ "+dev"/+ "-dev"/' "$d/go/internal/version/version.go"
assert_fail "13_go_dev_dash_dev" "$d" 1 'must default Version to releaseVersion + "+dev"'

# 14. Android versionName drift fails.
d="$(new_case_dir 14)"
sed -i "s/^versionName=.*/versionName=0.4.0/" "$d/android/version.properties"
assert_fail "14_android_version_name_drift" "$d" 1 "android/version.properties versionName='0.4.0'"

# 15. Android versionCode formula drift fails.
d="$(new_case_dir 15)"
sed -i "s/^versionCode=.*/versionCode=${PREV_CODE}/" "$d/android/version.properties"
assert_fail "15_android_version_code_drift" "$d" 1 "does not match formula"

# 16. CMake hardcoded project(... VERSION 0.3.0 ...) fails.
d="$(new_case_dir 16)"
sed -i 's/project(peerpolis-music.*LANGUAGES CXX)/project(peerpolis-music VERSION 0.3.0 LANGUAGES CXX)/' "$d/CMakeLists.txt"
assert_fail "16_cmake_hardcoded_version" "$d" 1 "CMakeLists.txt must read VERSION before project(...) and must not hardcode it"

# 17. main.cpp missing setApplicationVersion fails.
d="$(new_case_dir 17)"
sed -i '/setApplicationVersion/d' "$d/ui/cpp/main.cpp"
assert_fail "17_main_missing_set_app_version" "$d" 1 "main.cpp must set QGuiApplication::setApplicationVersion"

# 18. AppImage hardcoded default fails.
d="$(new_case_dir 18)"
sed -i '2i VERSION="${VERSION:-0.3.0}"' "$d/packaging/appimage/build-appimage.sh"
assert_fail "18_appimage_hardcoded_default" "$d" 1 "AppImage script still hardcodes a version"

# 19. Flatpak missing -X fails.
d="$(new_case_dir 19)"
sed -i 's|-X github.com/peerpolis/peerpolis-music/go/internal/version.Version=${APP_VERSION}||g' "$d/packaging/flatpak/org.peerpolis.music.yml"
assert_fail "19_flatpak_missing_ldflags_x" "$d" 1 "Flatpak build must inject version.Version from VERSION"

# 20a. Metainfo missing current release fails.
d="$(new_case_dir 20a)"
sed -i "s/version=\"${VERSION_VALUE}\"/version=\"0.4.0\"/" "$d/packaging/linux/org.peerpolis.music.metainfo.xml"
assert_fail "20a_metainfo_missing_release" "$d" 1 "metainfo has no <release version=\"${VERSION_VALUE}\"> entry"

# 20b. +dev in metainfo fails.
d="$(new_case_dir 20b)"
sed -i "s/version=\"${VERSION_VALUE}\"/version=\"${VERSION_VALUE}+dev\"/" "$d/packaging/linux/org.peerpolis.music.metainfo.xml"
assert_fail "20b_metainfo_plus_dev" "$d" 1 "metainfo must not contain +dev or -dev"

# 21. Changelog missing heading fails.
d="$(new_case_dir 21)"
sed -i "s/## \[${VERSION_VALUE}\]/## [0.4.9]/" "$d/CHANGELOG.md"
assert_fail "21_changelog_missing_heading" "$d" 1 "CHANGELOG.md has no '## [${VERSION_VALUE}]' release heading"

# 22. RELEASING.md missing marker fails.
d="$(new_case_dir 22)"
sed -i '/make version-check/d' "$d/RELEASING.md"
assert_fail "22_releasing_missing_marker" "$d" 1 "RELEASING.md must document 'make version-check'"

# 23. UA hardcoded literal fails.
d="$(new_case_dir 23)"
sed -i 's/version.Release()/"0.3.0-draft"/' "$d/go/internal/metadata/ratelimit.go"
assert_fail "23_ua_hardcoded_literal" "$d" 1 "User-Agent fallback must use version.Release()"

# 24. ABI derived from version fails.
d="$(new_case_dir 24)"
sed -i 's/ABIVersion = 1/ABIVersion = version.Release()/' "$d/go/internal/app/router.go"
assert_fail "24_abi_derived_from_version" "$d" 1 "ABIVersion must stay const 1"

# 25. Bump script accepting +dev/downgrade fails.
d="$(new_case_dir 25)"
cat > "$d/scripts/bump-version.sh" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$1" > "$(cd "$(dirname "$0")/.." && pwd)/VERSION"
# versiongen placeholder
EOF
chmod +x "$d/scripts/bump-version.sh"
assert_fail "25_bump_script_accepts_suffix_downgrade" "$d" 1 "bump-version.sh must write VERSION, reject suffixes/downgrades, and run versiongen"

# 26. Standalone fixture with no .git and no sibling passes.
d="$(new_case_dir 26)"
[[ ! -e "$d/.git" && ! -e "$WORK_DIR/peerpolis" ]]
assert_pass "26_standalone_no_git_no_sibling" "$d"

# 27. Unknown flag exits 2.
d="$(new_case_dir 27)"
assert_fail "27_unknown_flag" "$d" 2 "unknown argument" --bogus-flag

# 28. Pre-1.0 policy rejects a 1.0.0 major bump without the stable stage.
d="$(new_case_dir 28)"
printf '1.0.0\n' > "$d/VERSION"
assert_fail "28_pre_release_major_rejected" "$d" 1 "pre-1.0"

printf 'version-check-test: %d passed, %d failed\n' "$passed" "$failed"
[[ "$failed" -eq 0 ]]
