# Changelog

All notable changes to PeerPolis Music are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.8.0] - 2026-12-04

### Milestone

UI Milestone 20 — Album Source Selection, End-to-End Download Cancellation &
Unified Downloads Manager
([SPEC.md §8 UI M20](SPEC.md#ui-milestone-20-album-source-selection-end-to-end-download-cancellation--unified-downloads-manager)).

### Added

- Album-level release discovery (`album.sources.resolve`) with coherent
  release grouping, visibility-plane isolation, track coverage, unmatched-track
  disclosure, and bounded in-memory source sessions.
- `AlbumSourcesDialog.qml` with "Choose Source…", per-source download, Debrid
  cache-and-download, coverage/unmatched details, and expiry handling.
- Lazy per-track source opening and single-source `offline.pin` downloads with
  explicit partial/fallback semantics.
- End-to-end `offline.cancel` orchestration over `transfers.close`, linked
  Debrid cloud jobs, temp/orphan cleanup, completed-track retention, and an
  explicit discard option.
- Queue-level `offline.pause` / `offline.resume` for user multi-track downloads.
- `012_download_manager.sql` plus `downloads.list/items/stats/verify/retry/
  trackAction/removeOffline/clearHistory/bulk`.
- `DownloadsView.qml` with Active/Completed/Failed tabs, per-track expansion,
  verification, retry, remove, bulk actions, storage/bandwidth summary, and
  Sidebar badge/`Ctrl+J` navigation.
- Playback-ownership and other-download transfer guards so cancellation never
  closes a transfer that playback or another download still needs.

### Changed

- `offline.pin` now opens selected sources lazily instead of opening every
  track's transfer up front.
- `TransferStatusPopover` exposes "Manage all downloads…" and transfer/cloud
  cancel actions.

## [0.7.0] - 2026-12-04

### Milestone

UI Milestone 17 — Versioning & Release Hygiene
([SPEC.md §8 UI M17](SPEC.md#ui-milestone-17-versioning--release-hygiene)).

### Added

- Repository-root `VERSION` as the single program-version source, with a
  stdlib-only generator (`go/internal/version/versiongen`) producing
  `go/internal/version/version_gen.go` and `android/version.properties` via
  `make version`.
- Early headless `--version` CLI flag (`peerpolis-music <version>`) and
  `QGuiApplication::setApplicationVersion` wiring from CMake's generated
  `peerpolis_version.h`.
- Daemon compatibility evaluation (`go/internal/daemon/compat.go`) treating the
  pre-M15 `0.10.0(-dev)` version string as a legacy sentinel while keeping
  runtime capability probes authoritative.
- Settings → About section (`AboutSection.qml`) displaying Client, Core, C ABI,
  Go runtime, Daemon version, and compatibility summary.
- Offline version drift guard (`scripts/version-check.sh`), 32-case negative
  test harness (`scripts/version-check-test.sh`), runtime surface verifier
  (`scripts/verify-version-surfaces.sh`), and `scripts/bump-version.sh`.
- `RELEASING.md` with the versioning policy, bump checklist, artifact build
  commands, and tagging runbook.

### Changed

- Removed hand-maintained `AppVersion = "0.3.0-draft"` and hardcoded
  User-Agent fallbacks; Go telemetry reports `<version>+dev` in development
  builds (bare in release builds), while outbound HTTP User-Agent headers always
  send the bare release version via `version.Release()`.
- CMake, Android Gradle, AppImage, and Flatpak packaging derive their versions
  from `VERSION` / `android/version.properties` with no hardcoded version
  literals.
- `make check` now runs `version-check` and `version-check-test` ahead of
  protocol, Go, Qt, and packaging checks.

## [0.6.0] - 2026-12-04 (retroactive, untagged)

### Milestone

UI Milestone 19 — Debrid Server-Side Cloud Caching & Debrid Diagnostics Telemetry
([SPEC.md §8 UI M19](SPEC.md#ui-milestone-19-debrid-server-side-cloud-caching--debrid-diagnostics-telemetry)).

### Added

- Server-side Debrid cloud-torrent caching lifecycle (`DebridCloudManager`) for
  Real-Debrid, TorBox, AllDebrid, and generic adapters with SQLite persistence
  (`011_debrid_cloud_jobs.sql`), deduplication, slot-cap governance, and
  `DebridCloudSettings.qml`.
- Redacted Debrid health, latency, instant-cache hit-rate, cloud-job, and
  reciprocal-seeding telemetry inside `DiagnosticsView.qml` (remaining
  functional for local metrics when `peerpolisd` is offline).

## [0.5.0] - 2026-12-04 (retroactive, untagged)

### Milestone

UI Milestone 18 — Reactive Playback Highlighting & Search Filter Integrity
([SPEC.md §8 UI M18](SPEC.md#ui-milestone-18-reactive-playback-highlighting--search-filter-integrity)).

### Added

- Reactive `currentTrackRevision` / `NowPlayingScope` tracking across track
  transitions (Next/Previous, EOF auto-advance, gapless, crossfade, shuffle,
  repeat, stop, and Listening Party) across all tracklist surfaces.
- Fixed the blank `Artists` Search filter and added responsive wrapping category
  grids (`ResponsiveMediaGrid.qml`) with cached query reuse and per-tab result
  counts.

## [0.4.0] - 2026-12-04 (retroactive, untagged)

### Milestone

UI Milestone 16 — Keyboard-first Experience
([SPEC.md §8 UI M16](SPEC.md#ui-milestone-16-keyboard-first-experience)).

### Added

- Keyboard-first focus model (`FocusContext.qml`, `FocusRing.qml`,
  `FocusIndicator.qml`, `KeyboardList.qml`), deterministic `Escape` hierarchy,
  `Enter` activation, context-sensitive action shortcuts, and grouped
  `KeyboardShortcutsDialog.qml`.

## [0.3.0] - 2026-12-01

### Milestone

UI Milestone 15 — Instant Navigation & Predictive Album Warmup
([SPEC.md §8 UI M15](SPEC.md#ui-milestone-15-instant-navigation--predictive-album-warmup)).

### Added

- Immediate artist/album screen reset with skeleton placeholders and stale
  request-ID rejection.
- Predictive album warmup (`album.warmup`) with persistent cache, per-minute
  provider budgets, backoff, and immediate cancellation on navigation.

## [Pre-versioning] — M0–M14 (retroactive summary)

These milestones predate the single-source versioning policy. No historical
tags or release artifacts were rebuilt for them; this table preserves one row
per milestone for traceability.

| Milestone | Summary | SPEC |
| :--- | :--- | :--- |
| UI M0 | Go `c-shared` bridge (`libmusiccore`), Qt6/QML 3-pane shell, and build pipeline | [SPEC.md](SPEC.md) |
| UI M1 | Go metadata aggregation engine (MusicBrainz, CAA, ListenBrainz, LRCLIB) and catalog views | [SPEC.md](SPEC.md) |
| UI M2 | `PeerPolisClient` gRPC integration, SQLite library store, playback, and synced lyrics | [SPEC.md](SPEC.md) |
| UI M3 | External stream addons (Stremio HTTP, Torznab, subprocess plugins) and `TrackMatcher` | [SPEC.md](SPEC.md) |
| UI M4 | PeerPolis social layer: Groups, collective storage pools, Channels, and Tier 0 sync | [SPEC.md](SPEC.md) |
| UI M5 | Desktop shortcuts, Linux MPRIS2 media controls, Flatpak/AppImage, and Android embedded build | [SPEC.md](SPEC.md) |
| UI M6 | Audiophile playback engine: optional `libmpv` backend, gapless, crossfade, ReplayGain, 10-band EQ | [SPEC.md](SPEC.md) |
| UI M7 | Smart offline pinning, network profiles, AcoustID tag enrichment, scrobbling, radio, and stats | [SPEC.md](SPEC.md) |
| UI M8 | Multi-device pairing wizard, identity recovery dialogs, bandwidth schedules, and diagnostics | [SPEC.md](SPEC.md) |
| UI M9 | Group Listening Parties with drift-corrected synchronized playback and collaborative queue | [SPEC.md](SPEC.md) |
| UI M10 | Android packaging baseline and release surface preparation | [SPEC.md](SPEC.md) |
| UI M11 | Debrid providers, proactive next-track prefetch, full-album auto-cache, global shares, and storage settings | [SPEC.md](SPEC.md) |
| UI M12 | Offline download progress feedback, buffering telemetry, now-playing indicators, context menus, and tooltips | [SPEC.md](SPEC.md) |
| UI M13 | Complete context menu coverage, hover tooltips, per-option settings help, and configurable offline directory | [SPEC.md](SPEC.md) |
| UI M14 | Persistent tracker store, observation pipeline, guarded public-swarm injection, and Trackers settings | [SPEC.md](SPEC.md) |
