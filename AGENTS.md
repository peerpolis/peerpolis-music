# AGENTS.md — PeerPolis Music (Go Core + Thin Qt6/QML UI) Guidelines

This document governs AI coding agents (including Antigravity) developing **PeerPolis Music**, the cross-platform Spotify-inspired client for the PeerPolis P2P protocol.

---

## 1. Source of Truth & Cross-Repo Contract

* **Local Specification:** `SPEC.md` (v0.3.0-draft) is the single source of truth for the Go-first architecture, C-ABI boundary, metadata engine, external resolvers, QML views, and UI milestones.
* **Core Protocol Contract (Automated Mirror):** `proto/peerpolis/v1/api.proto` and `proto/peerpolis/v1/core.proto` are a read-only mirror of the sibling core repository (`../peerpolis`). Never hand-edit them. The versioned pre-commit gate (`scripts/proto-gate.sh`, installed by `./scripts/install-git-hooks.sh`) compares the mirror and `proto/peerpolis/v1/.synced-from` against the core repository on every commit. The pin records the last core commit that **changed `proto/peerpolis/v1/`**, not core HEAD, so docs-only or tooling commits in the sibling repository never re-pin this client. When the mirrored content changed and the core proto tree is committed, the gate runs `./scripts/sync-proto.sh ../peerpolis`, `make proto`, and stages the mirrored protos, the pin, and `pkg/protocol/v1/`; when only the pin is stale it repairs the pin alone without regenerating bindings. If the core repository has uncommitted proto changes the gate stops and asks for a decision. Standalone checkouts (no sibling repo, e.g. CI) verify the mirror against its own pin instead. `make proto-check` runs the gate without writing and ignores pin staleness (content and generated bindings remain mandatory).
* **Read-Only Reference:** You may read `../peerpolis/SPEC.md` and `../peerpolis/proto/peerpolis/v1/*.proto` to verify daemon behavior, **but NEVER edit files inside `../peerpolis/` from this repository session**.
* **API Gap Rule:** Never invent gRPC RPCs or fields that do not exist in `proto/peerpolis/v1/api.proto`. When implementing Tier 4 external torrent streaming (UI Milestone 3), if `InspectExternalTorrent` / `OpenExternalPublicStream` are not yet present in `proto/peerpolis/v1/api.proto`, stop and report the exact proto diff needed in `../peerpolis` (or keep Tier 4 cleanly interface-gated and unit-tested with Go mocks until synced).
* **Language (Strict English Output):** All source code, QML, CMake, comments, log/error messages, tests, commit messages, and docs must be written strictly in **English**, regardless of the language used in user prompts.

---

## 2. Non-Negotiable Architecture & Domain Invariants

1. **Go-First Discipline (Keep C++ Strictly Thin):**
   * All business logic—gRPC client (`daemon/`), metadata providers (`metadata/`), rate limiting, artwork/color caching, SQLite persistence (`library/` using `modernc.org/sqlite`), Stremio/Torznab/subprocess resolvers, and `TrackMatcher` (`resolvers/`)—MUST be written in **Go** under `go/internal/`.
   * **NEVER** add `grpc++`, C++ Protobuf codegen, `Qt6::Network`, or C++ SQLite dependencies to `CMakeLists.txt`.
   * Keep `ui/cpp/` strictly limited to Qt6 bootstrapping (`main.cpp`), the async `libmusiccore` C-ABI adapter (`core_bridge`), thin `QAbstractListModel` wrappers (`json_list_model`), and Qt Multimedia playback (`audio_controller`).
2. **Strict CGo Boundary:**
   * `go/capi/bridge.go` is the **ONLY** Go file allowed to `import "C"`.
   * Every package under `go/internal/...` and `pkg/...` MUST remain 100% pure Go and compile/test cleanly under `CGO_ENABLED=0` (as well as `go test -race`).
   * Every `char*` returned across the C-ABI (`MusicCoreStart`, `MusicCoreCall`) MUST be freed by C++ via `MusicCoreFree` (use RAII smart pointers in `core_bridge.cpp` so memory leaks are impossible).
3. **Catalog-First UX:** Never degrade the UI into a raw filename browser. Artists, Albums, Tracks, Artwork, and Lyrics come from `go/internal/metadata` (anchored on MusicBrainz IDs), seamlessly merged with PeerPolis local `FileEntry.tags` for private/unreleased content.
4. **Zero Hardcoded Piracy Trackers:** The external resolver engine (`http_addon.go`, `torznab.go`, `subprocess_plugin.go`) must remain 100% neutral infrastructure. **NEVER** hardcode third-party torrent tracker URLs, scraping domains, or copyrighted catalog links in source code or default settings.
5. **Zero Duplicate BitTorrent Engines:** Never embed libtorrent or `anacrolix/torrent` inside `peerpolis-music`. All torrent inspection and streaming (Tiers 1–4) must be delegated to `peerpolisd` via gRPC + loopback HTTP Range streaming.
6. **Public Reciprocity & Collective Benefit:**
   * Never expose toggles to disable uploading on public/hybrid swarms.
   * Never describe group pool storage as a private/blind encrypted vault; donated pool space hosts group-readable shared content for collective seeding.
   * Always enforce `GroupContract.allow_public_swarm_bridge` in sharing/publishing dialogs (`GROUP_TIER_SELF` is permanently `ISOLATED`).
7. **External API Etiquette:**
   * Always send `User-Agent: PeerPolisMusic/<version> (+https://github.com/peerpolis/peerpolis-music)` to MusicBrainz, Cover Art Archive, ListenBrainz, and LRCLIB using the bare release version (`version.Release()` — never `+dev` or `-dev`).
   * Strictly enforce the **1 req/sec** rate limit on `musicbrainz.org` in `go/internal/metadata/ratelimit.go` and cache responses aggressively in local SQLite.
8. **Single-Source Versioning & Release Hygiene:**
   * `VERSION` at the repository root is the sole source of truth for the client program version (bare `MAJOR.MINOR.PATCH`, LF-terminated). Never duplicate program version literals in Go, CMake, Gradle, or packaging scripts.
   * Never hand-edit generated files `go/internal/version/version_gen.go` or `android/version.properties`; regenerate them via `make version` (or bump via `make bump-version NEW_VERSION=X.Y.Z`, then update `CHANGELOG.md` and `packaging/linux/org.peerpolis.music.metainfo.xml`).
   * Keep `ABIVersion = 1` in `go/internal/app/router.go` independent of the program version.
   * Development builds report `<version>+dev` (`core.version`, `core.ping`, `StartResult`, `peerpolis-music --version`, and Settings → About); release packaging injects the bare version.
   * Never create, move, delete, or push Git tags; see `RELEASING.md`.
   * **Pre-1.0 policy (hard):** `VERSION` stays `0.x` until a human explicitly starts stabilization. The next UI milestone is `0.(MINOR+1).0`; fix-only releases are `0.MINOR.(PATCH+1)`. Use `scripts/next-version.sh minor|patch` instead of choosing a number, and **never infer or land `1.0.0` from a completed milestone**. A major bump requires explicit human instruction plus `PEERPOLIS_RELEASE_STAGE=stable` for that landing; `scripts/version-check.sh` and `scripts/milestone.sh finish` enforce it.
   * **One minor per landed UI milestone:** every landed UI milestone increments `VERSION` by one minor in **landing order** (`0.<n+1>.0`), runs `make version`, adds exactly one `CHANGELOG.md` section for it (Milestone link to `SPEC.md` §8, Added, Changed, Fixed, Verification), adds the matching release entry to `packaging/linux/org.peerpolis.music.metainfo.xml`, and passes `make version-check` plus `make release-check`. A milestone is never reported complete with a stale `VERSION` or a missing changelog section.
   * **In-flight drafting:** while a milestone is being developed, write its changelog content under `## [Unreleased]`; the landing promotes it to the new version heading. Deferred bumps are allowed **only** for parallel in-flight milestones and MUST be reconciled inside the worktree during `git rebase main`, never left for later.
   * **Catch-up:** a UI milestone that already landed without its record is repaired by the next landing with one retrospective `## [x.y.z] - YYYY-MM-DD (retroactive, untagged)` section per missed milestone, in landing order, never collapsed into a single bump.
   * **Backlog reconciliation:** every landing updates the workspace-root `../TODO.md` per the workspace `AGENTS.md` "Living Documentation & Backlog Hygiene" rule: check off closed client items annotated `(UI M<N>)`, narrow partial deliveries to what remains, and add new follow-ups. `TODO.md` belongs to neither repository and is untracked, so this edit is explicitly permitted and is never committed.
   * **Gate limit:** `make version-check` proves that `VERSION`, `CHANGELOG.md`, generated files, `android/version.properties`, and packaging agree; it cannot detect a milestone that landed without any bump. That is a process violation repaired by the catch-up rule.
   * **Tooling-only changes:** hooks, scripts, CI, and docs do not bump `VERSION`; they land with a `## [Unreleased]` entry in `CHANGELOG.md`. Use `make verify-tooling` and land with `PEERPOLIS_TOOLING_ONLY=1`; `milestone.sh finish` refuses it unless every changed path is `scripts/`, docs, `Makefile`, `.githooks/`, or `.github/`, then runs the offline version/tooling checks instead of the full Go/C++/UI suite. Never use it for code changes.

---

## 3. Coding Conventions (Go, C++20, QML)

* **Go (`go/internal/...`):**
  * Target Go `1.23+`. Use `context.Context` as first argument for all I/O, wrapped errors (`fmt.Errorf("...: %w", err)`), `log/slog` structured logging, and `modernc.org/sqlite` with `WAL` + `foreign_keys=ON`.
  * Never hand-edit generated files under `pkg/protocol/v1/`. Regenerate via `make proto`.
* **C++20 (`ui/cpp/`):**
  * Target `CMAKE_CXX_STANDARD 20` with `-Wall -Wextra`.
  * **Never block the Qt GUI thread:** Dispatch every `MusicCoreCall` on a `QThreadPool` worker and deliver results/events back to QML via `QMetaObject::invokeMethod(..., Qt::QueuedConnection)`.
  * In the `MusicCoreEventCallback` invoked from Go, immediately copy `event_type` and `payload_json` into `QString` values before queueing onto the Qt thread (never retain C pointers past callback return).
  * Set `QGuiApplication::setDesktopFileName("org.peerpolis.music")` in `ui/cpp/main.cpp` for proper Wayland integration.
  * Configure `BUILD_RPATH` in `CMakeLists.txt` so `peerpolis-music` and `ctest` binaries locate `build/lib/libmusiccore.so` automatically without `LD_LIBRARY_PATH`.
* **QML (`ui/qml/`):**
  * Use Qt Quick Controls 2 styled through `ui/qml/theme/Theme.qml` with responsive layouts suitable for both desktop Wayland windows and Android screens.
  * Keep business logic, JSON parsing, MBID matching, and stream scoring in Go (`go/internal/`), NOT in QML JavaScript.

---

## 4. Build & Verification Commands

Maintain these exact `Makefile` targets (scaffolded in UI Milestone 0) and run the full check before concluding any milestone:

```bash
# 0. Verify single-source version surfaces and offline drift tests
make version-check
make version-check-test

# 1. Regenerate Go Protobuf & gRPC stubs (required after proto sync)
make proto

# Verify mirror, pin, and generated stubs without writing (CI/agents)
make proto-check

# 2. Verify pure-Go internal packages compile & test cleanly under Zero-CGo AND -race
CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
CGO_ENABLED=0 go test -count=1 ./go/internal/...
go test -race -count=1 ./go/internal/...
gofmt -s -w ./go
go vet ./pkg/... ./go/...

# 3. Build the Go C-shared core library (generates build/lib/libmusiccore.so + .h)
make core-lib

# 4. Configure & build the thin Qt6/QML desktop app + C++ tests
cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
cmake --build build/ui

# 5. Run Qt/C++ & QML offscreen test suite (100% headless & offline) + runtime --version check
QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure
make version-surfaces
make release-check

# 6. Verify parallel milestone branch/worktree automation & hooks offline
make workflow-test

# Full verification loop + artifacts; writes the marker milestone.sh finish requires
# Must run on a clean, committed tree.
make verify

# Milestone branch + sibling worktree lifecycle
make milestone-start ID=<id> SLUG=<slug>
make milestone-status
make milestone-finish ID=<id>
```

* **Hermetic Tests Only:** Automated `go test` and `ctest` suites must **never** hit live external APIs (MusicBrainz, LRCLIB, Torznab, or public trackers). Always test metadata providers, rate limiters, Stremio addons, Torznab XML parsers, and subprocess plugins against local fixtures and `httptest.NewServer` in Go.

### 4.1. Automated Commit & Merge Gates (Git Hooks)

`./scripts/install-git-hooks.sh` installs the versioned hooks in `.githooks/` (sets `core.hooksPath`, inherited automatically by every linked `git worktree`):

* **`pre-commit` → `scripts/branch-guard.sh` + `scripts/proto-gate.sh --hook`:**
  * `branch-guard.sh` blocks accidental direct non-doc commits onto `main` so `main` stays permanently clean as the integration branch for parallel milestone worktrees (doc-only commits `*.md`, real merges, and explicit human override `PEERPOLIS_ALLOW_MAIN_COMMIT=1` are allowed).
  * `proto-gate.sh --hook` keeps the mirrored contract and generated stubs in lockstep with `../peerpolis` as described in Section 1. It stages exactly `proto/peerpolis/v1/` (including `.synced-from`) and `pkg/protocol/v1/`, and it never mirrors a dirty core contract.
* **`post-merge` → `scripts/post-commit-build.sh` (landing build):** the only automatic build: rebuilds `build/lib/libmusiccore.so` (`make core-lib`) and `build/ui/peerpolis-music` (`cmake --build build/ui`) on `main` immediately after a fast-forward milestone landing (`./scripts/milestone.sh finish <id>` / `git merge --ff-only`). Log: `build/hooks/post-commit-build.log`.
* **No `post-commit` hook:** commits, amends, and rebase replays do not build. Git fires `post-commit` once per replayed commit during a rebase (and on amend), which multiplies rebuilds for identical content; run `make verify` at milestone readiness instead.
* Rebuild the same artifacts on demand with `make build` (`core-lib` + `build-ui`); `make verify` and the landing build perform the equivalent.
* Escape hatches (emergency only, must be reported): `PEERPOLIS_SKIP_VERIFY_GATE=1` skips the verification gate; `PEERPOLIS_SKIP_POST_COMMIT_BUILD=1` skips the whole landing build; `PEERPOLIS_POST_COMMIT_BUILD_UI=0` rebuilds only the Go core.
* Never use `git commit --no-verify` unless a human explicitly asks; fix the failure instead.

---

## 5. Agent Execution Workflow (Branch + Sibling Worktree Isolated)

1. **Start Every UI Milestone in an Isolated Branch + Direct Sibling Worktree:**
   * Keep the primary `peerpolis-music/` checkout **permanently clean on `main`** (the integration branch). Never develop milestone code directly inside `peerpolis-music/` on `main`.
   * Start each milestone from clean `main` using `./scripts/milestone.sh start ui-m<N> [slug]` (or `make milestone-start ID=ui-m<N> SLUG=<slug>`), which creates branch `milestone/ui-m<N>[-<slug>]` checked out in the **direct sibling** directory `../peerpolis-music-ui-m<N>` and ensures `.githooks` are installed.
   * **Sibling-Directory Invariant:** Every worktree MUST live directly beside `peerpolis/` inside `peerpolis-org/` (never nested under a subfolder) so `replace github.com/peerpolis/peerpolis => ../peerpolis` in `go.mod` and the default `../peerpolis` path in `scripts/proto-gate.sh` resolve identically across all parallel milestones.
   * Run all edits, builds, tests, and commits exclusively inside `../peerpolis-music-ui-m<N>`. Inspect active worktrees anytime with `./scripts/milestone.sh status` (`make milestone-status`).
2. **One UI Milestone at a Time:** Follow `SPEC.md` Section 8 strictly for the active UI milestone.
3. **Plan Before Coding:** Output a concise file-by-file plan before writing code, confirming exact Go packages, C-ABI touchpoints, thin C++ files, QML views, and hermetic Go + Qt tests.
4. **Verify Inside the Worktree Before Finishing:** Run the full Section 4 verification loop (Go `CGO_ENABLED=0`, Go `-race`, `go vet`, `make core-lib`, CMake build, offscreen `ctest`, `make version-check`, `make release-check`) inside the milestone worktree. Fix all errors, warnings, or data races before concluding.
5. **Parallel Hotspot Discipline, Rebase & Fast-Forward Landing:**
   * When multiple UI milestones run concurrently, defer `VERSION` / `go/internal/version/version_gen.go` / `android/version.properties` / `CHANGELOG.md` / `packaging/linux/org.peerpolis.music.metainfo.xml` bumps and reconcile sequential SQLite migration numbering (`go/internal/library/migrations/`) during the final rebase onto `main` inside the worktree so parallel branches never collide on shared counters.
   * Inside the milestone worktree, inspect `git status` and `git diff --stat` to confirm `build/`, `.db` files, and compiled binaries are excluded, stage files (`git add -A`), and commit locally using Conventional Commits (e.g., `feat(<id>): ...`). The installed `pre-commit` hook runs automatically; never pass `--no-verify`.
   * Run the full Section 4 verification loop on the committed tree and record it with `make verify` (writes the marker that `milestone.sh finish` requires). Re-run `make verify` after any rebase that changed content.
   * If `main` advanced while you worked, rebase inside the worktree (`git rebase main`), resolve any conflicts/migrations/version bumps there, and **re-run the full Section 4 verification loop** before landing.
   * Land onto `main` via `./scripts/milestone.sh finish ui-m<N>` (or `make milestone-finish ID=ui-m<N>`). This verifies clean worktree & clean `main`, requires fast-forward eligibility (`git merge --ff-only`), refuses to land without a fresh `make verify` marker (emergency override: `PEERPOLIS_SKIP_VERIFY_GATE=1`, human-approved only), triggers `.githooks/post-merge` to rebuild `build/lib/libmusiccore.so` and `build/ui/peerpolis-music` on `main` (the landing build), removes the sibling worktree, and safely deletes the merged branch (`git branch -d`).
   * **DO NOT** run `git push`, `git reset --hard`, commit milestone code directly to `main`, or modify `../peerpolis/`.
