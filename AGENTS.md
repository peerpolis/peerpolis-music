# AGENTS.md — PeerPolis Music (Go Core + Thin Qt6/QML UI) Guidelines

This document governs AI coding agents (including Antigravity) developing **PeerPolis Music**, the cross-platform Spotify-inspired client for the PeerPolis P2P protocol.

---

## 1. Source of Truth & Cross-Repo Contract

* **Local Specification:** `SPEC.md` (v0.3.0-draft) is the single source of truth for the Go-first architecture, C-ABI boundary, metadata engine, external resolvers, QML views, and UI milestones.
* **Core Protocol Contract:** `proto/peerpolis/v1/api.proto` and `proto/peerpolis/v1/core.proto` are mirrored from the sibling core repository (`../peerpolis`).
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
   * Always send `User-Agent: PeerPolisMusic/<version> (+https://github.com/peerpolis/peerpolis-music)` to MusicBrainz, Cover Art Archive, ListenBrainz, and LRCLIB.
   * Strictly enforce the **1 req/sec** rate limit on `musicbrainz.org` in `go/internal/metadata/ratelimit.go` and cache responses aggressively in local SQLite.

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
# 1. Regenerate Go Protobuf & gRPC stubs (required after proto sync)
make proto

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

# 5. Run Qt/C++ & QML offscreen test suite (100% headless & offline)
QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure
```

* **Hermetic Tests Only:** Automated `go test` and `ctest` suites must **never** hit live external APIs (MusicBrainz, LRCLIB, Torznab, or public trackers). Always test metadata providers, rate limiters, Stremio addons, Torznab XML parsers, and subprocess plugins against local fixtures and `httptest.NewServer` in Go.

---

## 5. Agent Execution Workflow

1. **One UI Milestone at a Time:** Follow `SPEC.md` Section 8 strictly (**UI Milestone 0 → UI Milestone 5**).
2. **Plan Before Coding:** Output a concise file-by-file plan before writing code, confirming exact Go packages, C-ABI touchpoints, thin C++ files, QML views, and hermetic Go + Qt tests.
3. **Verify Before Finishing:** Run the full Section 4 verification loop (Go `CGO_ENABLED=0`, Go `-race`, `go vet`, `make core-lib`, CMake build, and offscreen `ctest`). Fix all errors, warnings, or data races before concluding.
4. **Git Staging & Local Commit:**
   * Inspect `git status` and `git diff --stat` to confirm `build/`, `.db` files, and compiled binaries are excluded.
   * Stage files (`git add -A`) and commit locally using Conventional Commits (e.g., `feat(ui-m0): scaffold Go c-shared bridge and Qt6/QML shell`).
   * **DO NOT** run `git push`, `git reset --hard`, or modify `../peerpolis/`.
