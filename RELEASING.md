# Releasing PeerPolis Music

This document is the operational companion to `SPEC.md` §8 UI Milestone 17.
Tags and releases are human actions only; agents never create, move, delete,
or push tags.

## Version policy

- `VERSION` at the repository root is the **only** program-version source. It
  contains one bare LF-terminated `MAJOR.MINOR.PATCH` line (no leading `v`, no
  `-dev`, no `+dev`, no commit or date).
- While `MAJOR` is `0`, each completed UI milestone increments `MINOR` by one.
  Post-release fixes increment `PATCH` only.
- Development builds render `<version>+dev` on runtime surfaces (`core.version`,
  `core.ping`, `StartResult`, `Qt.application.version`, `--version`, and
  Settings → About). Release builds inject the bare version.
- Public protocol and package metadata surfaces — outbound HTTP `User-Agent`,
  Android `versionName`, AppStream `<release>`, and AppImage filenames — are
  always bare and never include `+dev` or `-dev`.
- Never reuse, move, or delete a released tag. Ship a patch release instead.
- `ABIVersion` (`const 1` in `go/internal/app/router.go`) is the C-ABI contract
  version and is completely independent of the program version.
- `packaging/linux/org.peerpolis.music.desktop`'s `Version=1.5` is the Desktop
  Entry specification version, not the application version; do not modify it.
- `SPEC.md`'s version header is a document revision, not the program version.

## Files and ownership

| File | Role | How it is kept in sync |
| :--- | :--- | :--- |
| `VERSION` | Single source of truth | Updated via `make bump-version NEW_VERSION=X.Y.Z`. |
| `go/internal/version/version_gen.go` | Generated Go constant | `make version` (`versiongen`); committed; never hand-edited. |
| `go/internal/version/version.go` | Dev default (`releaseVersion + "+dev"`) & `Release()` | Checked by `make version-check`. |
| `android/version.properties` | Generated Android `versionName` & monotonic `versionCode` | `make version` (`versiongen`); committed; travels with Android package source. |
| `CMakeLists.txt` & `ui/cpp/peerpolis_version.h.in` | Configure-time version read + `PEERPOLIS_RELEASE_BUILD` | Reads `VERSION` directly with `CMAKE_CONFIGURE_DEPENDS`. |
| `android/build.gradle` | Android APK metadata | Reads `android/version.properties`; no hardcoded literals. |
| `packaging/appimage/build-appimage.sh` | AppImage release build | Reads `VERSION`, runs `version-check`, injects `-X` + `-DPEERPOLIS_RELEASE_BUILD=ON`, self-checks `--version`. |
| `packaging/flatpak/org.peerpolis.music.yml` | Flatpak release build | Runs `version-check`, reads `VERSION`, injects `-X` + `-DPEERPOLIS_RELEASE_BUILD=ON`, verifies `--version`. |
| `packaging/linux/org.peerpolis.music.metainfo.xml` | AppStream release notes | Human-edited per release; validated by `make version-check` and `appstreamcli validate --no-net`. |
| `CHANGELOG.md` | Human-readable release history | Human-edited per release; validated by `make version-check`. |
| `RELEASING.md` | This runbook | Updated when the release process changes. |

Android `versionCode` uses the monotonic formula
`major * 1_000_000 + minor * 1_000 + patch` (with `minor < 1000` and
`patch < 1000`). The historical `0.3.0` build used `1`; every generated code
starting at `0.7.0` (`7000`) is strictly greater.

## Bumping the version

1. Run the bump helper with the next bare semantic version:

   ```bash
   make bump-version NEW_VERSION=0.8.0
   ```

   `scripts/bump-version.sh` validates the bare version, enforces a strict
   SemVer increase, writes `VERSION`, and runs `make version` to regenerate
   `go/internal/version/version_gen.go` and `android/version.properties`. It
   never edits prose or metadata files.
2. Add a `## [0.8.0] - YYYY-MM-DD` section to `CHANGELOG.md`.
3. Add a matching top `<release version="0.8.0" date="YYYY-MM-DD">` entry to
   `packaging/linux/org.peerpolis.music.metainfo.xml` (bare version only; no
   `+dev` or `-dev`).
4. Run `make version-check` and `make version-check-test`; resolve any reported
   drift.
5. Commit `VERSION`, the generated files, `CHANGELOG.md`, and the metainfo
   together.

## Development and release rendering

| Surface | Development build | Release build |
| :--- | :--- | :--- |
| `VERSION` | `0.7.0` | `0.7.0` |
| Go `version.Version` (`core.version` / `core.ping` / `StartResult`) | `0.7.0+dev` | `0.7.0` (via `-ldflags -X`) |
| Qt `applicationVersion` / About / `--version` | `0.7.0+dev` | `0.7.0` (via `-DPEERPOLIS_RELEASE_BUILD=ON`) |
| Outbound HTTP `User-Agent` (`version.Release()`) | `PeerPolisMusic/0.7.0 (+https://...)` | `PeerPolisMusic/0.7.0 (+https://...)` |
| Android `versionName` / `versionCode` | `0.7.0` / `7000` (in-app `+dev`) | `0.7.0` / `7000` (in-app bare via `PEERPOLIS_RELEASE_BUILD=1`) |
| AppImage filename | — | `PeerPolis_Music-0.7.0-x86_64.AppImage` |
| AppStream `<release>` | `0.7.0` | `0.7.0` |

## Pre-release checklist

Run from the repository root on the intended clean commit:

```bash
git status --short
make version-check
make version-check-test
go run ./go/internal/version/versiongen -check
make proto-check
make release-check
make check
make version-surfaces
```

Verify that:

- `./build/ui/peerpolis-music --version` prints `peerpolis-music <VERSION>+dev`
  for a dev build.
- `core.version`, `StartResult.version`, and `core.ping` report the same value.
- Settings → About renders matching Client, Core, C ABI (`1`), Go runtime, and
  Daemon compatibility fields.
- `cmake --install build/ui --prefix build/stage` installs the metainfo with
  the current release and `appstreamcli validate --no-net` succeeds.

## Building release artifacts

### AppImage

```bash
./packaging/appimage/build-appimage.sh
```

The script refuses `VERSION` environment overrides, refuses dirty tracked trees
(unless `PEERPOLIS_ALLOW_DIRTY=1` is explicitly set for a non-release test),
runs `scripts/version-check.sh`, compiles `libmusiccore.so` with
`-trimpath -buildvcs=false -buildid=` and `-X ...Version=<VERSION>`, configures
CMake with `-DPEERPOLIS_RELEASE_BUILD=ON`, verifies `./peerpolis-music --version`
matches `peerpolis-music <VERSION>`, and writes
`build/dist/PeerPolis_Music-<VERSION>-x86_64.AppImage`.

### Flatpak

```bash
flatpak-builder --force-clean build/flatpak packaging/flatpak/org.peerpolis.music.yml
```

The manifest runs `./scripts/version-check.sh`, injects `version.Version` from
`VERSION`, passes `-DPEERPOLIS_RELEASE_BUILD=ON`, and verifies `--version`
inside the build sandbox.

### Android APK

```bash
# Development APK (+dev runtime channel, bare package metadata)
make build-android

# Release APK (bare runtime channel + bare package metadata)
make build-android PEERPOLIS_RELEASE_BUILD=1
```

Inspect the resulting APK before publishing:

```bash
aapt dump badging build/android-ui/android-build/build/outputs/apk/release/*.apk | grep -E "versionCode|versionName"
```

Confirm `versionName` equals `VERSION` and `versionCode` matches
`android/version.properties` (and is strictly greater than the previous release).

## Tagging and publishing (human only)

1. Confirm the milestone is merged and the pre-release checklist passed.
2. Confirm `git status --short` is clean and `git tag --points-at HEAD` is empty.
3. Validate the intended tag format (`vMAJOR.MINOR.PATCH`) against `VERSION`:

   ```bash
   ./scripts/version-check.sh --tag v0.7.0
   ```

4. Create a signed (or annotated) tag on that exact commit:

   ```bash
   git tag -s v0.7.0 -m "PeerPolis Music v0.7.0 — UI Milestone 17"
   ```

   Use `git tag -a` only if no signing key is available; never create a
   lightweight tag.
5. Push the branch and tag manually as the human release manager and publish
   the verified release artifacts. Agents never run `git push` or create tags.

## Signing the update manifest (UI M68)

The in-app update check verifies a detached Ed25519 signature before it may
label a release "signed". Signing is a separate, offline step: `release-check`
never requires a private key.

The first key is pinned in `go/internal/app/update_keys.go` as
`key_id = ppmusic-release-2026`, with the raw public key
`sS6RHPzJsVVOV84MWLv0chXWQFHYyXdqO8TC8Q0Q6Og=` (OpenSSH fingerprint
`SHA256:FHIqOQLK3WX0KacRRCuLyIy7+XSlQ6+vOTvJHy2y66M`). The release manager must
confirm that the offline private key matches this fingerprint before signing;
the manifest's `key_id` must be exactly `ppmusic-release-2026`.

1. Build the release artifacts and write `update-manifest.json` for the channel
   (`stable`, or `beta` for a prerelease) with each artifact's `sha256`/`size`.
   No URLs are stored: the app constructs the release page from the version.
2. Sign on the offline machine that holds the private key:

   ```bash
   ./scripts/sign-update-manifest.sh sign update-manifest.json /secure/release-key.txt
   ```

3. Verify with the pinned public key file:

   ```bash
   UPDATE_PUBLIC_KEY_FILE=/secure/release-key.pub      ./scripts/sign-update-manifest.sh verify update-manifest.json update-manifest.json.sig
   ```

4. Attach `update-manifest.json` and `update-manifest.json.sig` to the GitHub
   release (stable asset on the latest stable tag; beta asset on the moving
   `beta` prerelease tag). Record the manifest digest in the release notes.
5. The public key is committed in `go/internal/app/update_keys.go` as a base64
   raw 32-byte key; a build with no pinned key reports every release as
   **unverified** and never shows the signed badge.

## Post-release checks

- Run `--version` on the published desktop artifact and confirm it prints the
  exact bare `peerpolis-music <VERSION>` string.
- Launch the release build and confirm Settings → About reports the bare Client
  and Core versions with C ABI `1`.
- Leave `VERSION` at the released value until the next milestone begins.

## Daemon compatibility note

PeerPolis Core (`peerpolisd`) uses `+dev` build metadata on development builds
and reported `0.10.0-dev` across all pre-M15 milestones. PeerPolis Music parses
`GetNodeStatus.version` leniently, compares only the `MAJOR.MINOR.PATCH` core,
treats `0.10.0` as a pre-versioning legacy sentinel, and keeps runtime
capability probes authoritative. Version comparisons add upgrade hints only when
a known non-legacy daemon is strictly below a feature's minimum version and
never hard-fail playback or RPC calls.

## CI status

GitHub Actions workflows (`.github/workflows/`) are explicitly deferred out of
UI Milestone 17. All version, protocol, Go, Qt, and packaging checks are local,
offline, and deterministic via `make version-check`, `make version-check-test`,
`make release-check`, and `make check`, so future CI workflows can invoke the
exact same targets directly.
