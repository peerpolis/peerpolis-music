# PeerPolis Music

**A cross-platform, catalog-first music player for the decentralized
[PeerPolis](https://github.com/peerpolis/peerpolis) network — built as a direct
alternative to the commercial streaming model.**

> **Status: early development (alpha).**
> PeerPolis Music is **not ready for general use**. Features are incomplete, interfaces
> change without notice, and you should expect crashes, regressions, and rough edges.
> Do not rely on it for a production library, and keep backups of anything you pin
> offline.
>
> **Developers and advanced users are very welcome** to build it, test it, report bugs,
> and request improvements. Testing on real devices and real group setups is exactly
> what the project needs right now.

---

## Vision

PeerPolis Music is the reference client for a network built on a simple belief: **people
can organize their own collaboration**. Music and culture can move directly from person
to person, inside communities that define their own rules, without a platform owning the
catalog, renting access back to listeners, or ranking culture through opaque algorithms.

The player is intentionally a **counterpoint to the commercial streaming industry**:

- No central catalog owner, no rented access, no attention economy.
- Your library lives with you and your groups, not on someone else's server.
- Storage and bandwidth can be contributed to a group so that releases stay available
  for everyone in it.
- Sharing is organized in **groups** with explicit contracts and visibility rules, not
  in an anonymous free-for-all.

### The name: Peer + Polis

**Peer** is the equal — a participant connecting directly to another, without a
hierarchy in between.

**Polis** (Greek *πόλις*) is the city: the community of citizens who govern their own
shared space. From it come *politics* and *policy* — the idea that a community makes its
own rules instead of receiving them from above.

**PeerPolis** is therefore a community of equals: self-governed groups deciding their
membership, contracts, visibility, and reciprocity. The name is a statement about
**decentralized power, autonomy, and collective collaboration** — the opposite of a
platform that owns the square.

---

## What it is

A Spotify-inspired desktop and mobile client that talks to a local `peerpolisd` daemon.
It is **Go-first**: roughly 90% of the application (gRPC client, metadata aggregation,
stream resolution, library database, caching, prefetching) is idiomatic Go compiled as
`libmusiccore`. The C++/Qt layer is deliberately thin: it exposes the C ABI to QML,
models list data, and drives audio playback.

### Features today

- **Catalog-first browsing:** Home, Search, Artist, Album, and Library views anchored on
  MusicBrainz IDs, merged with PeerPolis local tags for private or unreleased content.
- **Metadata:** MusicBrainz, Cover Art Archive, ListenBrainz, LRCLIB synced lyrics, plus
  optional enrichers (TheAudioDB, Fanart.tv, Last.fm, Deezer) and a persistent cache.
- **Four-tier resolution:**
  1. local files / donated pool,
  2. joined private and dyadic groups,
  3. the public PeerPolis group,
  4. external addons (Stremio-style HTTP, Torznab/Jackett/Prowlarr, subprocess plugins),
     optionally with Debrid instant-cache handoff.
- **Reciprocal streaming:** every external stream is played through `peerpolisd` with
  reciprocal seeding enabled. There is no leech-only mode.
- **Playback:** Qt Multimedia by default, with an optional **libmpv** backend for
  gapless playback, crossfade, ReplayGain/EBU R128 loudness normalization, and a
  10-band equalizer. Playback speed (0.5×–2×) and the sleep timer work on both
  backends; optional silence skipping requires libmpv because Qt Multimedia
  exposes no audio-filter graph (the preference is kept and the control explains
  why it is inactive on the fallback).
- **Offline:** per-track and per-album pinning, full-album auto-cache, configurable
  downloads directory, and a reusable offline database.
- **Prefetch:** the next track is resolved and warmed shortly before the current one
  ends.
- **Instant navigation:** switching artists or albums immediately clears the previous
  screen and renders skeleton placeholders instead of stale metadata.
- **Predictive album warmup:** opening an album resolves and warms its sources under a
  strict provider budget, with cancellation when you leave the view.
- **Social:** groups with contracts, multi-author channels with releases, global shared
  folders with per-group overrides, and synchronized group Listening Parties.
- **Trackers:** a managed tracker list learned from observed torrents and magnets,
  applied only to external public streams.
- **Keyboard-first navigation:** predictable focus rings, deterministic `Escape`
  hierarchy, `Enter` activation, context-sensitive shortcuts, and a grouped shortcuts
  reference dialog.
- **Reactive playback & search:** live now-playing row indicators across all tracklist
  transitions and responsive wrapping category grids for Artists and Albums in Search.
- **Debrid cloud caching & diagnostics:** server-side album torrent caching with slot
  governance, plus redacted provider health, cache hit-rate, and reciprocal-seeding
  telemetry in the Diagnostics view.
- **Diagnostics:** connection state, transfer telemetry, buffering feedback, debug mode
  with log redaction, an in-app diagnostics view, and **Settings → About** with
  Client/Core/ABI/Go versions and daemon compatibility summary.
- **Versioning & release hygiene:** single-source `VERSION` file driving Go, CMake,
  Android, AppImage, and Flatpak metadata, headless `peerpolis-music --version`, and
  offline drift verification (`make version-check`, `make release-check`).

### Planned

- Album source selection, end-to-end download cancellation, and a unified Downloads
  Manager (UI M20).
- Mature Android integration (MediaSession, Android Auto, doze/battery tuning).

---

## Architecture

```text
┌──────────────────────────────────────────────────────────────┐
│  QML presentation (ui/qml)                                   │
│  Home · Search · Artist · Album · Library · Groups · Party   │
├──────────────────────────────────────────────────────────────┤
│  Thin C++20 bridge (ui/cpp)                                  │
│  CoreBridge · JsonListModel · AudioController                │
├──────────────────────────────────────────────────────────────┤
│  libmusiccore.so  (Go, c-shared; only go/capi imports C)     │
│  daemon client · metadata · resolvers · library · prefetch   │
├──────────────────────────────────────────────────────────────┤
│  peerpolisd (separate daemon)                                │
│  control plane (libp2p) · data plane (BitTorrent v2)         │
│  gRPC on loopback/unix socket · HTTP Range on 127.0.0.1:17420│
└──────────────────────────────────────────────────────────────┘
```

The client **never embeds a BitTorrent engine**. All swarm work, indexing, seeding, and
streaming is delegated to `peerpolisd` over gRPC and loopback HTTP Range URLs. This keeps
the UI process small, auditable, and consistent with the daemon's isolation rules.

---

## Requirements

- **Go**: the toolchain version declared in `go.mod` (currently Go 1.26.6).
- **protoc** with `protoc-gen-go` and `protoc-gen-go-grpc` (for protocol regeneration).
- **CMake 3.21+**, **Ninja**, and a **C++20** compiler.
- **Qt 6**: Core, Gui, Qml, Quick, QuickControls2, Multimedia
  (and Qt Test when building the test suite).
- **Optional:** `libmpv` development files for the audiophile backend
  (`pkg-config --exists mpv`). Without it the player falls back to Qt Multimedia.
- Linux, macOS, Windows, or Android (see `packaging/android/README.md`).

Typical Linux packages (names vary by distribution):

```bash
# Debian/Ubuntu
sudo apt install build-essential cmake ninja-build pkg-config protobuf-compiler \
                 qt6-base-dev qt6-declarative-dev qt6-multimedia-dev libmpv-dev

# Arch Linux
sudo pacman -S base-devel cmake ninja pkgconf protobuf qt6-base qt6-declarative \
               qt6-multimedia mpv
```

The Go core itself stays pure Go (`CGO_ENABLED=0`); CGo is used only to produce
`libmusiccore.so` and by Qt, never inside `go/internal/`.

---

## Build

The client and the daemon are two independent Git repositories. The recommended layout is
a shared parent directory:

```text
peerpolis-org/
├── peerpolis/          # core daemon
└── peerpolis-music/    # this repository
```

```bash
git clone https://github.com/peerpolis/peerpolis.git
git clone https://github.com/peerpolis/peerpolis-music.git
cd peerpolis-music

# 1. Install the versioned Git hooks (proto gate + landing build).
./scripts/install-git-hooks.sh

# 2. Regenerate the bindings from the mirrored protocol contract.
#    When ../peerpolis advances, the pre-commit hook syncs the mirror and pin first.
make proto

# 3. Build the Go shared core and the Qt/QML application.
make build

# 4. Run it.
./build/ui/peerpolis-music
```

`make build` is equivalent to `make core-lib build-ui`. To configure CMake manually:

```bash
make core-lib
cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
cmake --build build/ui
```

Disable the optional mpv backend with `-DPEERPOLIS_ENABLE_MPV=OFF`.

> If `../peerpolis` is not present, the committed proto mirror is still used and
> `make proto-check` verifies it against its recorded pin. The pre-commit hook syncs the
> mirror automatically whenever the core contract advances.

### Android (experimental)

```bash
export ANDROID_NDK_ROOT=$HOME/Android/Sdk/ndk/<version>
export QT_ANDROID_DIR=$HOME/Qt/<version>/android_arm64_v8a
make build-android
```

See [`packaging/android/README.md`](packaging/android/README.md) for the full toolchain
setup.

---

## Running

Start the daemon first:

```bash
cd ../peerpolis
make bin
export PEERPOLIS_PASSPHRASE='a long passphrase you will not lose'
./bin/peerpolisd
```

Then launch the player. It connects by default to
`unix://$XDG_RUNTIME_DIR/peerpolis.sock`, or `127.0.0.1:17421` when no runtime directory
exists. You can override the endpoint in **Settings → PeerPolis Daemon** or with
`PEERPOLIS_GRPC_ADDR`.

If you only want to evaluate the UI, the daemon can be omitted — catalog browsing still
works, but playback, groups, and libraries will report a disconnected state.

### Local data

| Purpose | Location |
| :--- | :--- |
| Settings | `$XDG_CONFIG_HOME/peerpolis-music/settings.json` |
| Cache (metadata, artwork, lyrics) | `$XDG_CACHE_HOME/peerpolis-music/` |
| Data (offline library, plugins) | `$XDG_DATA_HOME/peerpolis-music/` |

The offline downloads directory is configurable in the app; storage belonging to the
daemon (`pool_dir`, `cache_dir`) is managed separately through the daemon's storage
settings and is never rewritten by the client.

---

## Tests

```bash
make version-check      # offline version drift guard
make version-check-test # 31-case version drift negative test harness
make test-go            # pure-Go packages, CGO_ENABLED=0
make test-go-embedded   # embedded-node build tags
make test-ui            # Qt/C++ and QML tests, offscreen
make version-surfaces   # runtime --version check against VERSION
make release-check      # release-manager version & packaging gate
make check              # full local verification loop
```

UI tests run headless with `QT_QPA_PLATFORM=offscreen` and must complete with zero QML
errors. Automated tests never call live metadata providers, trackers, or external
services; fixtures and local HTTP servers are used instead.

---

## Repository layout

```text
peerpolis-music/
├── SPEC.md                  # Product and architecture specification
├── AGENTS.md                # Engineering rules for contributors and AI agents
├── CMakeLists.txt           # Thin Qt6 application (no gRPC/C++ protobuf/SQLite)
├── Makefile                 # proto, core-lib, build-ui, tests, packaging
├── proto/peerpolis/v1/      # Read-only mirror of the core contract (+ pin)
├── pkg/protocol/v1/         # Generated protobuf/gRPC stubs
├── go/
│   ├── capi/bridge.go       # The only CGo file (C ABI)
│   └── internal/
│       ├── app/             # JSON command router and C-ABI surface
│       ├── daemon/          # gRPC client, events, transfers, sessions
│       ├── metadata/        # MusicBrainz, CAA, ListenBrainz, LRCLIB, enrichers
│       ├── resolvers/       # 4-tier resolver, addons, Torznab, Debrid, prefetch
│       ├── library/         # modernc SQLite: cache, library, offline, trackers
│       └── config/          # XDG paths, settings, network profiles
├── ui/
│   ├── cpp/                 # CoreBridge, JsonListModel, AudioController
│   └── qml/                 # Views, components, theme
└── ui/tests/                # Offscreen Qt/QML test binaries
```

---

## Relationship with the core

- `peerpolis/proto/peerpolis/v1/*.proto` is canonical. **Never invent RPCs** here; if
  the daemon lacks something, propose the contract change in the core repository.
- The mirror under `proto/peerpolis/v1/` and its `.synced-from` pin are maintained by the
  pre-commit gate; `make proto-check` verifies them without writing.
- The two repositories produce separate commits and releases. The client's versioning
  policy is tracked as UI Milestone 17.

---

## Contributing

Bug reports, feature requests, protocol critique, and testing on real setups are all
valuable. When reporting a bug, include the client version, daemon version, OS/session
(Wayland/X11/Android), reproduction steps, and relevant log excerpts with secrets
redacted.

Engineering rules are in [`AGENTS.md`](AGENTS.md): Go-first business logic, a strict CGo
boundary, thin C++/QML, hermetic tests, English in code and documentation, and no pushes
or history rewrites without human approval.

Please report security-sensitive issues privately to the maintainers instead of opening a
public issue.

---

## Legal and ethical note

PeerPolis Music is neutral player software: it ships no content, no catalog, and no
tracker domains. It is meant for music people have the right to access and share. Users
and communities are responsible for what they share and for following the laws that
apply to them.

---

## License

PeerPolis Music is free software, distributed under the terms of the **GNU General
Public License v3.0 or later**, matching the PeerPolis core.
