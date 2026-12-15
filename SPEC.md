# PeerPolis Music Technical Specification (`SPEC.md`)

**Version:** 0.3.0-draft *(document revision only; the client program version lives in `VERSION`)*  
**Status:** Architecture & Product Baseline  
**Target Stack:** Go 1.23+ (Application Core compiled as `c-shared` library), Pure-Go gRPC + SQLite (`modernc.org/sqlite`), Thin C++20 Bridge (~10% LOC), Qt 6 (QML / Qt Quick Controls 2 / Qt Multimedia FFmpeg), CMake + Ninja  
**Core Protocol Contract:** `proto/peerpolis/v1/api.proto` & `core.proto` (mirrored from sibling repo `peerpolis`)

---

## 1. Vision & Product Philosophy

**PeerPolis Music** is a cross-platform, Spotify-grade desktop and mobile music streaming client powered by the decentralized **PeerPolis** protocol (`peerpolisd`) and an extensible **Stremio/qBittorrent-inspired stream resolution engine**.

The project follows two core design commitments:
1. **Go-First Implementation:** Approximately 90% of the application—gRPC client to `peerpolisd`, music metadata aggregation, rate limiting, artwork/color caching, SQLite local library, Stremio/Torznab/subprocess resolvers, and album-to-track matching—is written in **idiomatic Go** (`go/internal/...`). C++ (`ui/cpp/`) is strictly limited to a thin Qt6 adapter (~10%): calling the exported Go C-ABI (`libmusiccore`), feeding `QAbstractListModel`s to QML, and wrapping `QMediaPlayer`.
2. **Catalog-First UX:** Users browse canonical Artists, Albums, Singles, Compilations, Tracklists, High-Res Artwork, Bios, Related Artists, and Synced Lyrics sourced from open music metadata APIs—independent of which files exist locally. Pressing *Play* resolves streams across 4 tiers (Local/Pool → Private Groups → Public Group Ultrapeers → User-Installed External Plugins), delegating all BitTorrent transfers exclusively to `peerpolisd`.

### 1.1. Target Platforms
* **Desktop (Phase 1 — Primary MVP):** Linux (Wayland-first), Windows, and macOS. Connects to local `peerpolisd` via Unix Domain Socket (`unix://$XDG_RUNTIME_DIR/peerpolis.sock`) or loopback TCP (`127.0.0.1:17421`), and streams audio via `http://127.0.0.1:17420/stream/...`.
* **Android (Phase 2):** Uses the exact same Go core (`libmusiccore.so` cross-compiled for `arm64-v8a` with `-buildmode=c-shared -ldflags="-s -w"`) and QML UI. On Android, `libmusiccore.so` can additionally embed `peerpolis/pkg/node` inside an Android Foreground Service exposing loopback gRPC + HTTP Range endpoints.

### 1.2. Domain Rules Inherited from PeerPolis
1. **Collective Benefit Principle:** Group storage pools (`local_pool_cap_bytes`) store only readable, group-shared content so peers proactively seed releases for the collective. Never present group pool storage as a private/blind encrypted vault; personal backup belongs exclusively to **Tier 0 (`GROUP_TIER_SELF`)**.
2. **3-Mode Swarm Visibility Governance:** Clearly display `ISOLATED`, `HYBRID_RECIPROCAL`, and `PUBLIC_OPEN` badges. Disable hybrid/public options whenever a group is `GROUP_TIER_SELF` or has `allow_public_swarm_bridge == false`.
3. **Public Reciprocity (No Leech-Only Mode):** External public torrents resolved via plugins always stream through `peerpolisd`'s `publicClient` with reciprocal seeding permanently active (`NoUpload: false`).
4. **Clean Addon Separation:** This repository ships neutral plugin/addon infrastructure and metadata connectors only—never hardcoding third-party torrent tracker domains or copyrighted content lists.

---

## 2. System Architecture & Go/Qt6 Boundary

```text
+------------------------------------------------------------------------------+
|                      QML Presentation Layer (ui/qml/)                        |
|  Home | Search | Artist | Album | Library | Groups | Channels | Addons       |
|  Persistent PlayerBar + Right Context Drawer (Queue / Lyrics / Sources)      |
+--------------------------------------+---------------------------------------+
                                       | Q_PROPERTY / Signals / QAbstractListModel
+--------------------------------------v---------------------------------------+
|                Thin C++20 Qt6 Bridge (~10% LOC — ui/cpp/)                    |
|  - CoreBridge      : Async worker calling libmusiccore C-ABI + Qt signals    |
|  - JsonListModel   : Thin QAbstractListModel adapters fed by Go JSON         |
|  - AudioController : Qt Multimedia (QMediaPlayer + QAudioOutput + LRC sync)  |
+--------------------------------------+---------------------------------------+
                                       | Minimal C-ABI (libmusiccore.so/.dylib/.dll)
+--------------------------------------v---------------------------------------+
|                  Go Application Core (~90% LOC — go/)                        |
|  go/capi/bridge.go (ONLY CGo file: //export MusicCoreStart/Call/Stop/Free)   |
|  go/internal/ (100% pure Go, CGO_ENABLED=0 testable):                        |
|  +-----------------------+  +-----------------------+  +------------------+  |
|  | metadata/             |  | resolvers/            |  | library/         |  |
|  | - MusicBrainz (MBID)  |  | Tier 1: Local/Pool    |  | - modernc/sqlite |  |
|  | - Cover Art Archive   |  | Tier 2: Private Groups|  | - Liked Songs    |  |
|  | - ListenBrainz        |  | Tier 3: Public Group  |  | - Playlists      |  |
|  | - LRCLIB (Lyrics)     |  | Tier 4: External      |  | - Play History   |  |
|  | - Optional Enrichers  |  |   Stremio / Torznab / |  | - Metadata Cache |  |
|  | - Artwork & Color     |  |   Subprocess Plugins  |  | - Tier 0 Export  |  |
|  | - Rate Limiter        |  | + Album TrackMatcher  |  |                  |  |
|  +-----------------------+  +-----------+-----------+  +------------------+  |
|                                         |                                    |
|  +--------------------------------------v---------------------------------+  |
|  | daemon/ (Native Go gRPC client -> peerpolisd + WatchEvents pump)       |  |
|  +--------------------------------------+---------------------------------+  |
+-----------------------------------------+------------------------------------+
                                          | gRPC (Unix Socket / Loopback)
                                          | + HTTP/1.1 Range URL -> QMediaPlayer
+-----------------------------------------v------------------------------------+
|                        peerpolisd (External Core Daemon)                     |
|  Control Plane (Groups/FTS5/Channels/Ultrapeers) | Data Plane (BT v2/v1+v2)  |
+------------------------------------------------------------------------------+
```

### 2.1. Toolchain Simplicity
Because gRPC, Protobuf, HTTP metadata clients, XML/JSON parsing, and SQLite live entirely in Go:
* **No `grpc++`, no C++ Protobuf codegen, no `Qt6::Network`, and no C++ SQLite libraries** are required in `CMakeLists.txt`.
* CMake links solely against `Qt6::Core`, `Qt6::Gui`, `Qt6::Qml`, `Qt6::Quick`, `Qt6::QuickControls2`, `Qt6::Multimedia`, `Qt6::Test`, and the Go-generated `libmusiccore` shared library.

### 2.2. Minimal C-ABI Contract (`go/capi/bridge.go`)
`go/capi/bridge.go` is the **only** file in the Go tree permitted to `import "C"`. It exposes a tiny, versioned JSON-RPC-style ABI:

```c
// Callback invoked from Go goroutines for push events (WatchEvents, download progress,
// metadata refresh, daemon connection state). C++ MUST copy strings immediately and
// dispatch to the Qt GUI thread via QMetaObject::invokeMethod(..., Qt::QueuedConnection).
typedef void (*MusicCoreEventCallback)(
    const char* event_type,
    const char* payload_json,
    void* user_data
);

// Initializes Go core (SQLite paths, gRPC connection, WatchEvents goroutine).
// Returns heap-allocated JSON envelope: {"ok":true,"data":{...}} or {"ok":false,"error":"..."}.
char* MusicCoreStart(const char* config_json, MusicCoreEventCallback cb, void* user_data);

// Dispatches a command (e.g., "catalog.search", "artist.get", "stream.resolve",
// "groups.list", "channels.publish"). Called from a C++ background worker thread
// so the Qt GUI thread never blocks.
char* MusicCoreCall(const char* method, const char* req_json);

// Gracefully cancels Go contexts, closes gRPC streams, and checkpoints SQLite WAL.
void MusicCoreStop(void);

// Frees any char* returned by MusicCoreStart or MusicCoreCall.
void MusicCoreFree(char* ptr);
```

### 2.3. Threading & Audio Playback
* **Non-Blocking Qt GUI Thread:** `CoreBridge` dispatches every `MusicCoreCall` on a `QThreadPool` worker and emits Qt signals back to QML/models via `Qt::QueuedConnection`.
* **Audio Playback (`ui/cpp/audio_controller`):** Uses `Qt6::Multimedia` (`QMediaPlayer` + `QAudioOutput`) backed by FFmpeg (`qt6-multimedia-ffmpeg` on Linux) for native FLAC, MP3, Opus, and Ogg Vorbis streaming directly from `peerpolisd`'s loopback HTTP Range URLs (`http://127.0.0.1:17420/stream/...`). Manages playback queue, shuffle/repeat, seeking, volume, and time-synced LRC lyric line tracking.

---

## 3. Music Metadata Aggregation Engine (`go/internal/metadata/`)

`MetadataAggregator` anchors all musical entities on **MusicBrainz IDs (MBIDs)** and combines modular Go providers behind a persistent local SQLite cache (`~/.cache/peerpolis-music/metadata.db`) and disk artwork cache (`~/.cache/peerpolis-music/artwork/`).

### 3.1. Provider Stack

| Provider | Role | Auth / Cost | Rate Limit & Caching Policy |
| :--- | :--- | :--- | :--- |
| **MusicBrainz API v2** *(Default, Primary)* | Canonical `ArtistMBID`, `ReleaseGroupMBID`, `ReleaseMBID`, `RecordingMBID`, ISRC, discographies (Albums/EPs/Singles/Compilations), tracklists, durations, genres, artist relations. | Free, no API key required. Requires descriptive `User-Agent`. | Strictly throttled Go token bucket: **max 1 req/sec** (`User-Agent: PeerPolisMusic/<ver> (+https://github.com/peerpolis/peerpolis-music)`). Cached 7–30 days in SQLite. |
| **Cover Art Archive (CAA)** *(Default)* | High-resolution album & single cover art (`250px`, `500px`, `1200px`) keyed by Release / Release-Group MBID. | Free, no API key required. | Downloaded to local disk cache; Go extracts dominant ambient hex color via standard library `image` package for Spotify-style dynamic gradients. |
| **ListenBrainz API** *(Default)* | Artist popular tracks, similar artists, community-driven release radar & discovery recommendations (native MBID integration). | Free, open-source, no key needed for public endpoints. | Cached 24 hours per artist/feed. |
| **LRCLIB API** *(Default)* | Time-synced `.lrc` lyrics and plain lyrics queried by `(artist_name, track_name, album_name, duration_sec)`. | Free, open-source, no API key required. | Cached permanently in SQLite per `(recording_mbid / artist+title)`. Lyrics failures carry stable `catalog.lyrics` error codes (`lyrics_not_found`, `lyrics_provider_disabled`, `lyrics_unavailable`). |
| **TheAudioDB / Fanart.tv** *(Optional / Configurable)* | High-res artist banners/backdrops, artist portraits, biographies. | Free tier key or user-supplied API key in Settings. | Cached 30 days; degrades gracefully to album cover mosaic if absent. |
| **Last.fm API** *(Optional)* | Additional artist bios, similar artists, global track popularity, optional playback scrobbling. | User-supplied API key in Settings. | Cached 7 days. |
| **Deezer Public Search** *(Optional Enricher)* | Fast instant search autocomplete and fallback artist portrait thumbnails (metadata only; never streams from Deezer). | Public read-only JSON endpoint (toggleable in Settings). | Cached 24 hours. |
| **PeerPolis Local Tag Fallback** *(Always On)* | Reads `FileEntry.tags` (`artist`, `album`, `title`, `genre`, `track`, `duration_ms`) from `peerpolisd` for indie, private, or unreleased group/channel content absent from MusicBrainz. | Local gRPC. | Synthesizes virtual Artist/Album views seamlessly alongside MBID catalog entries. |

### 3.2. Canonical Go Domain Types (`go/internal/metadata/types.go`)
* **`ArtistMeta`:** `MBID`, `Name`, `SortName`, `Disambiguation`, `Country`, `Genres`, `Bio`, `AvatarLocalPath`, `BannerLocalPath`, `AccentHex`, `PopularTracks`, `SimilarArtistMBIDs`.
* **`AlbumMeta`:** `ReleaseGroupMBID`, `PreferredReleaseMBID`, `Title`, `ArtistMBID`, `ArtistName`, `ReleaseType` (`Album`, `Single`, `EP`, `Compilation`, `Live`), `ReleaseDate`, `Label`, `CoverThumbPath`, `CoverFullPath`, `AccentHex`, `Tracks`.
* **`TrackMeta`:** `RecordingMBID`, `ISRC`, `Title`, `ArtistMBID`, `ArtistName`, `AlbumMBID`, `AlbumTitle`, `DiscNumber`, `TrackNumber`, `DurationMS`, `CoverPath`, `Explicit`, `AvailabilityTier` (`local`, `private_group`, `public_group`, `external`, `unknown`).
* **`LyricsData`:** `SyncedLines []LyricLine` (`TimestampMS`, `Text`), `PlainText`, `IsInstrumental`.

### 3.3. Rate Limiting & Catalog-to-PeerPolis Binding
* All outbound metadata HTTP calls pass through `go/internal/metadata/ratelimit.go` enforcing per-host limits, `ETag`/`If-Modified-Since` conditional requests, context cancellation, and exponential backoff on HTTP 429/503.
* A background Go matcher links tracks discovered in `peerpolisd`'s FTS5 catalog (`files_catalog`) to canonical `TrackMeta` records via normalized `(artist, album, title)` + duration proximity, surfacing instant availability indicators on Artist and Album views.

---

## 4. Multi-Tier Stream Resolution & External Plugin Engine (`go/internal/resolvers/`)

When a user clicks *Play* or opens the Sources drawer for a `TrackMeta`, `StreamResolver` evaluates providers in strict priority order and outputs ranked `StreamCandidate` structs.

### 4.1. Resolution Priority Tiers

| Priority | Source Tier | Mechanism | Swarm Policy |
| :--- | :--- | :--- | :--- |
| **1** | **Local / Donated Pool** | Already complete on disk (`ShareMount`, `group_pool`, or `stream_cache`) via `peerpolisd`. | Instant zero-network playback. |
| **2** | **Joined Private / Dyadic Groups** | `peerpolisd` gRPC `Search` scoped to joined private groups. | `ISOLATED` or `HYBRID_RECIPROCAL` per group contract. |
| **3** | **PeerPolis Public Group** | `peerpolisd` gRPC `Search` over `GROUP_TIER_PUBLIC` (local + Ultrapeer `/peerpolis/search/1.0.0`). | `PUBLIC_OPEN` (reciprocal). |
| **4** | **External Search Addons & Plugins** *(Fallback / On-Demand)* | Queried automatically if Tiers 1–3 return no satisfactory match (configurable threshold), or manually via **"Show All Sources"**. | Routed strictly to `peerpolisd`'s `publicClient` (`NoUpload: false`, reciprocal public swarm). |

### 4.2. Three Supported External Plugin Mechanisms (All Implemented in Go)

Users install and configure plugins in **Settings → Addons & Search Plugins** (zero hardcoded third-party tracker domains ship in the repository):

1. **Stremio-Style HTTP JSON Addons (`http_addon.go`):**
   * Installed via manifest URL (e.g., `https://example.org/addon/manifest.json`).
   * Supports `GET <base_url>/stream/track/<id>.json` (`mbid:<recording_mbid>`, `isrc:<isrc>`, or URL-encoded `query:<artist> - <title>`), parsing returned `infoHash`, `magnet`, optional `fileIdx`, `codec`, `bitrateKbps`, `seeders`, and `sources`.
2. **Torznab Indexer Connector (`torznab.go` — Jackett / Prowlarr Compatible):**
   * Native Go `encoding/xml` client querying configured Torznab endpoints (`?t=music&artist=...&album=...&q=...`, category `3000` Audio / `3040` Lossless).
3. **qBittorrent-Style Local Search Plugins (`subprocess_plugin.go`):**
   * User-installed executables/scripts in `~/.local/share/peerpolis-music/plugins/<plugin_id>/` with a `plugin.json` manifest.
   * Invoked via `exec.CommandContext` with strict timeout (default 10s), JSON query on `stdin`, and JSON array of `StreamCandidate` magnets/torrents on `stdout`.

### 4.3. Smart Album-to-Track Matching (`track_matcher.go`)
Because public music torrents usually package **complete albums or discographies**:
1. If a candidate lacks a verified `fileIdx`, Go calls `peerpolisd` (`InspectExternalTorrent`) to retrieve the BEP 9 metainfo file list without downloading payload blocks.
2. `TrackMatcher` scores every audio file (`.flac`, `.opus`, `.ogg`, `.mp3`, `.m4a`, `.wav`) in the torrent tree:
   * Normalized string similarity (diacritic-stripped, punctuation-stripped) against `TrackMeta.Title` (+50 pts).
   * Track number prefix match (`03`, `3.`, `1-03`) against `TrackMeta.TrackNumber` (+25 pts).
   * Parent directory similarity against `TrackMeta.AlbumTitle` (+15 pts).
   * Preferred audio codec tie-breaker (user preference: e.g., `FLAC > Opus > MP3`) (+10 pts).
3. The selected `file_index` is passed to `peerpolisd` (`OpenExternalPublicStream`), which prioritizes Head/Tail + 2 MiB sequential read-ahead for that file on `publicClient` (`NoUpload: false`) and returns the loopback HTTP Range stream URL for `QMediaPlayer`.

### 4.4. Ranking & Auto-Play Preferences
* **Prefer PeerPolis Groups over External Swarms** (default: `true`).
* **Quality Profile:** `Lossless First (FLAC)` | `Balanced (Opus/MP3 320k)` | `Fastest Start (Highest Seeds)`.
* **Fallback Mode:** `Automatic` (silently resolve Tier 4 when Tiers 1–3 miss) | `Ask First` (open Sources Drawer before querying external plugins).

---

## 5. Required Core API Extension (`peerpolis` Repository)

To keep **zero BitTorrent code** inside `peerpolis-music`, two minimal RPCs will be added to `../peerpolis/proto/peerpolis/v1/api.proto` (implemented strictly over `publicClient` with `NoUpload: false` and TTL-managed `stream_cache/`):

```protobuf
// Proposed extension in peerpolis/proto/peerpolis/v1/api.proto (Core Repo)
rpc InspectExternalTorrent(InspectExternalTorrentRequest) returns (InspectExternalTorrentResponse);
rpc OpenExternalPublicStream(OpenExternalPublicStreamRequest) returns (OpenExternalPublicStreamResponse);
```

* `InspectExternalTorrent`: Accepts `magnet_uri` (or `info_hash` + `trackers[]`) and `timeout_ms`; fetches BEP 9 metainfo on `publicClient` and returns `repeated ExternalTorrentFile { int32 file_index; string path; uint64 size_bytes; }`.
* `OpenExternalPublicStream`: Accepts `magnet_uri` (or `info_hash` + `trackers[]`) and `file_index`; starts sequential Head/Tail streaming on `publicClient` (`NoUpload: false`) into `stream_cache/` and returns `stream_url` (`http://127.0.0.1:17420/stream/external/{info_hash_hex}/{file_index}`).

*(Until synced into `../peerpolis`, Tiers 1–3 run live against existing RPCs and Tier 4 is unit-tested against Go interfaces/mocks and gracefully feature-gated.)*

The mirror is maintained automatically by `scripts/proto-gate.sh`, which re-syncs from
`../peerpolis` on commit whenever the core contract advances; see §7.1.

---

## 6. Spotify-Grade UI/UX Specification (`ui/qml/`)

### 6.1. Visual Design System (`ui/qml/theme/Theme.qml`)
* **Theme:** Dark-first modern audio aesthetic (`#121212` canvas, `#181818` elevated cards, `#282828` hover/controls, crisp typography, customizable accent color + **dynamic ambient gradient** fed by Go's `AccentHex` artwork sampler).
* **Responsive Layout:** Desktop 3-pane shell (Collapsible Left Sidebar + Scrollable Main Viewport with `<` `>` navigation history + Toggleable Right Drawer for Queue / Lyrics / Sources) + Persistent Bottom `PlayerBar`. Automatically adapts to bottom tab navigation + mini-player on Android/narrow screens.

### 6.2. Complete View Inventory
1. **Home (`HomeView.qml`):** Quick-access recent items grid, **New Releases from Subscribed PeerPolis Channels**, Recently Played, and Recommended / Trending shelf (ListenBrainz + local history).
2. **Search (`SearchView.qml`):** Instant debounced search merging Metadata Providers + PeerPolis FTS5 Catalog; filter chips (`All`, `Tracks`, `Artists`, `Albums`, `Channels`, `Group Files`); Top Result hero card, Songs list with availability pills, and horizontal carousels.
3. **Artist Page (`ArtistView.qml`):** Full-bleed banner with dynamic gradient, Play Top Tracks / Follow actions, Popular Tracks list, tabbed Discography (`Albums`, `Singles & EPs`, `Compilations`, `Appears On`), Bio, and Related Artists.
4. **Album Page (`AlbumView.qml`):** High-res cover art, artist link, year, duration, label, Play/Shuffle/Save buttons, and numbered tracklist with Source Availability Pills and context menu (`Play Now`, `Add to Queue`, `Choose Stream Source...`, `Add to Playlist`).
5. **Your Library (`LibraryView.qml`):** Liked Songs, Custom Playlists (create, rename, reorder, export M3U/JSON, sync across own devices via **Tier 0 `GROUP_TIER_SELF`** or publish to a Group/Channel), Saved Albums, Followed Artists.
6. **Right Context Drawer:**
   * `QueuePanel.qml`: Active queue with reorder/remove.
   * `LyricsPanel.qml`: Auto-scrolling LRCLIB synced lyrics; clicking any line seeks `QMediaPlayer`. It also opens the fullscreen karaoke window (UI Milestone 81).
   * `SourcesPanel.qml`: Stremio-style stream picker displaying all candidates across Tiers 1–4 with visibility badge, codec/bitrate, seeders, and live swarm telemetry. It also hosts the Debrid source-peer request surface: a manual peer list is configured in Addons, and a Tier-4 candidate with a v1 info hash can be requested by hash from a chosen source peer. Rows show queued/fetching/verified/expired/failed/cancelled/rejected, offer "Play when verified" through the normal Tier-4 path, and "Stop waiting" is explicitly local-only because M18 has no requester cancellation RPC.
7. **PeerPolis Social & Network Views:**
   * `GroupsView.qml`: Trust circles (Tier 0/1/N/Public), Create/Invite/Join, **Collective Storage Pool donation slider** (`UpdateGroupPoolCap`), `ShareMounts`, `allow_public_swarm_bridge` lock indicators, contract & reciprocity metrics.
   * `ChannelsView.qml`: Multi-author Push Channels, Subscribe & **Auto-Seed Supporter Mode** toggles, release timeline, Create Channel & Publish Release dialogs.
8. **Addons & Settings (`AddonsView.qml` & `SettingsView.qml`):** Metadata provider toggles/API keys + cache stats; Stremio addon URLs, Torznab (Jackett/Prowlarr) indexers, local search plugins + live test button; daemon socket/TCP config, audio quality profile, fallback mode (`Auto` vs `Ask`), audio output device selector. Debrid source-peer configuration (owner consent, per-provider opt-in, manual source-peer list, budget/policy status and TOML guidance) lives with the Debrid providers in Addons; no credential, minted link or header is ever displayed or copied.
9. **Music Taste (`MusicTasteView.qml`):** Local listening analytics computed entirely on this device — period selector, KPI cards, top genres/artists/albums/tracks, activity timeline, and peak listening hours (renamed in UI Milestone 23).

---

## 7. Repository Directory Structure

```text
peerpolis-music/
├── SPEC.md
├── AGENTS.md
├── Makefile                          # proto, core-lib, build-ui, test-go, test-ui, check
├── CMakeLists.txt                    # Minimal Qt6 + libmusiccore link (NO grpc++/Protobuf/SQLite C++)
├── go.mod
├── go.sum
├── .gitignore
├── scripts/
│   ├── sync-proto.sh                 # Mirrors core.proto & api.proto from ../peerpolis
│   ├── proto-gate.sh                 # Mirror + pin + stubs lock (--check / --hook)
│   ├── post-commit-build.sh          # Landing build: rebuilds libmusiccore.so and the Qt app
│   ├── verify-state.sh               # Verification marker for make verify (write/check/show)
│   └── install-git-hooks.sh          # Sets core.hooksPath=.githooks
├── .githooks/
│   ├── pre-commit                    # -> scripts/proto-gate.sh --hook
│   └── post-merge                    # -> scripts/post-commit-build.sh (landing build)
├── proto/
│   └── peerpolis/v1/
│       ├── core.proto                # Mirrored read-only from core repo
│       └── api.proto                 # Mirrored read-only from core repo
├── pkg/
│   └── protocol/v1/                  # Generated Go Protobuf & gRPC stubs (never hand-edit)
├── go/
│   ├── capi/
│   │   └── bridge.go                 # ONLY CGo file: //export MusicCoreStart/Call/Stop/Free
│   └── internal/
│       ├── config/                   # XDG paths & JSON app settings persistence
│       ├── daemon/                   # Native Go gRPC client -> peerpolisd + WatchEvents pump
│       │   └── library.go            # UI M27 Core M19 unified-library transport wrappers
│       ├── library/                  # modernc.org/sqlite (metadata cache, liked songs, playlists, history)
│       │   ├── library_pin.go        # Daemon library pinner seam + truthful pin kinds
│       │   ├── legacy_migration.go   # Resumable legacy flat-offline import/cleanup journal
│       │   └── migrations/014_library_unification.sql
│       ├── metadata/
│       │   ├── types.go              # ArtistMeta, AlbumMeta, TrackMeta, LyricsData
│       │   ├── ratelimit.go          # Per-host token bucket (1 req/s MusicBrainz)
│       │   ├── artwork.go            # Disk image cache + dominant accent hex extractor
│       │   ├── musicbrainz.go        # MusicBrainz API v2 + Cover Art Archive
│       │   ├── listenbrainz.go       # Popular tracks, similar artists, discovery
│       │   ├── lrclib.go             # Synced .lrc & plain lyrics
│       │   ├── enrichers.go          # Optional TheAudioDB / Fanart.tv / Last.fm / Deezer
│       │   └── aggregator.go         # Unified facade + PeerPolis local tag fallback
│       ├── resolvers/
│       │   ├── types.go              # StreamCandidate, ResolveOptions
│       │   ├── track_matcher.go      # Multi-file album/discography scoring
│       │   ├── http_addon.go         # Stremio-style HTTP JSON addons
│       │   ├── torznab.go            # Jackett / Prowlarr Torznab XML connector
│       │   ├── subprocess_plugin.go  # qBittorrent-style local JSON search plugins
│       │   └── resolver.go           # 4-tier orchestrator & ranking engine
│       └── app/
│           ├── router.go             # Dispatches JSON commands from C-ABI & emits push events
│           ├── library_storage.go    # UI M27 library.config/scan/pins/migration commands
│           ├── library_pin.go        # Pin-through-daemon adapter (no client-side copy)
│           └── debrid_source.go      # UI M26 source-peer consent, fill subscription, requests
└── ui/
    ├── cpp/
    │   ├── main.cpp                  # QGuiApplication, Wayland desktopFileName, QML engine
    │   ├── core_bridge.h/.cpp        # Loads libmusiccore, async QThreadPool calls, Qt signals
    │   ├── json_list_model.h/.cpp    # Thin QAbstractListModel fed by Go JSON arrays
    │   └── audio_controller.h/.cpp   # QMediaPlayer, QAudioOutput, queue, shuffle/repeat, LRC sync
    ├── qml/
    │   ├── Main.qml
    │   ├── theme/
    │   │   └── Theme.qml
    │   ├── components/
    │   │   ├── Sidebar.qml
    │   │   ├── TopBar.qml
    │   │   ├── PlayerBar.qml
    │   │   ├── TrackRow.qml
    │   │   ├── MediaCard.qml
    │   │   ├── VisibilityBadge.qml
    │   │   ├── QueuePanel.qml
    │   │   ├── LyricsPanel.qml
    │   │   ├── SourcesPanel.qml
    │   │   └── SourcePeerDialog.qml
    │   └── views/
    │       ├── HomeView.qml
    │       ├── SearchView.qml
    │       ├── ArtistView.qml
    │       ├── AlbumView.qml
    │       ├── LibraryView.qml
    │       ├── GroupsView.qml
    │       ├── ChannelsView.qml
    │       ├── AddonsView.qml
    │       └── SettingsView.qml
    ├── resources/
    │   └── icons/
    └── tests/
        ├── CMakeLists.txt
        ├── test_bridge_smoke.cpp     # Verifies libmusiccore C-ABI ping + QML Main.qml offscreen load
        ├── test_audio_controller.cpp # Verifies queue, shuffle/repeat, and LRC cursor sync
        └── test_m27_ui.cpp           # UI M27 pin-kind badges, canonical paths, migration banner
```

### 7.1. Automated Contract & Build Gates

Two versioned Git hooks plus `scripts/milestone.sh` keep the client contract-correct, isolated per milestone, and verified before landing; install them once per clone with `./scripts/install-git-hooks.sh` (sets `core.hooksPath = .githooks`, inherited automatically by every linked worktree):

| Hook | Script | Behavior |
| :--- | :--- | :--- |
| `pre-commit` | `scripts/branch-guard.sh` + `scripts/proto-gate.sh --hook` | Blocks accidental direct non-doc commits onto `main` (override: `PEERPOLIS_ALLOW_MAIN_COMMIT=1`), then compares the mirrored `proto/peerpolis/v1/` and `.synced-from` with `../peerpolis`. The pin records the **last core commit that changed `proto/peerpolis/v1/`**, never core HEAD, so docs-only core commits are inert. When the mirrored content actually changed it syncs (`scripts/sync-proto.sh`), regenerates the stubs (`make proto`), and stages the mirror, pin, and `pkg/protocol/v1/`; when only the pin is stale it repairs the pin alone and never regenerates. It refuses to mirror a dirty core contract. |
| `post-merge` | `scripts/post-commit-build.sh` | The only automatic build: rebuilds `build/lib/libmusiccore.so` and `build/ui/peerpolis-music` on `main` after a fast-forward milestone landing (`scripts/milestone.sh finish <id>` / `git merge --ff-only`); logs to `build/hooks/post-commit-build.log`. |

`scripts/milestone.sh` (`start`, `status`, `finish`, `abort`) manages one isolated milestone branch (`milestone/<id>[-<slug>]`) in a **direct sibling** `git worktree` (`../peerpolis-music-<id>`) so `replace github.com/peerpolis/peerpolis => ../peerpolis` in `go.mod` and the default `../peerpolis` core path in `scripts/proto-gate.sh` work identically across parallel milestones. `make proto-check` runs the gate in verify-only mode (hermetic `protoc` output diff, no writes) for CI, agents, and pre-merge checks. `PEERPOLIS_CORE_REPO` overrides the sibling path. `scripts/milestone.sh finish` refuses to land a branch whose tip tree has no matching `make verify` marker (emergency override: `PEERPOLIS_SKIP_VERIFY_GATE=1`). Artifacts are built at exactly two points: `make verify` at milestone readiness (`make check` + the marker) and the `post-merge` landing build on `main` (writes `build/hooks/post-commit-build.log`). There is no `post-commit` build, because `git rebase` fires it once per replayed commit and `git commit --amend` fires it too. `PEERPOLIS_SKIP_POST_COMMIT_BUILD=1` and `PEERPOLIS_POST_COMMIT_BUILD_UI=0` remain emergency-only build escape hatches.

---

## 8. Implementation Roadmap (`peerpolis-music`)

* **UI Milestone 0 — Go `c-shared` Bridge, Qt6/QML Shell & Build Pipeline:** Scaffold `go.mod`, `Makefile`, `pkg/protocol/v1` Go proto codegen, `go/capi/bridge.go` + `go/internal/app/router.go` (`core.ping`, `core.version`), minimal `CMakeLists.txt` linking `build/lib/libmusiccore.so` (with proper `BUILD_RPATH`), thin `CoreBridge`, Wayland-ready `Main.qml` + `Theme.qml` 3-pane Spotify shell, and passing Go + offscreen Qt tests.
* **UI Milestone 1 — Go Metadata Aggregation Engine & Catalog Views (`Home`, `Search`, `Artist`, `Album`):** Implement `go/internal/library` (SQLite cache via `modernc.org/sqlite`), `go/internal/metadata` (rate limiter, MusicBrainz + CAA, ListenBrainz, LRCLIB, artwork/dominant-color cache, optional enrichers), and full QML browsing for Home, Search, Artist (with tabbed discography), and Album views. All Go parsers verified offline with fixture tests.
* **UI Milestone 2 — Go `PeerPolisClient`, Library Store, Playback & Synced Lyrics:** Implement `go/internal/daemon` (Unix socket / loopback gRPC + `WatchEvents` event pump), Liked Songs/Playlists/History in SQLite, Tiers 1–3 resolution against `peerpolisd`, `AudioController` (`QMediaPlayer` + queue + shuffle/repeat + LRC sync), `PlayerBar`, `QueuePanel`, `LyricsPanel`, and `LibraryView`. Verify live FLAC playback and seeking from `peerpolisd`.
* **UI Milestone 3 — External Stream Addons, Torznab & `TrackMatcher` (Stremio / qBittorrent Layer):** Implement `go/internal/resolvers` (`TrackMatcher`, `HttpAddonResolver`, `TorznabResolver`, `SubprocessPluginResolver`, 4-tier `StreamResolver`), `SourcesPanel`, and `AddonsView`. Wire Tier 4 playback through `peerpolisd`'s `InspectExternalTorrent` + `OpenExternalPublicStream` RPCs (enforcing public reciprocity).
* **UI Milestone 4 — PeerPolis Social Layer (`GroupsView` & `ChannelsView`):** Complete Group management (create/join/invite, `allow_public_swarm_bridge` contract enforcement, per-group Collective Storage Pool donation slider, `ShareMounts`), Multi-Author Push Channels (subscribe + Auto-Seed Supporter Mode, publish release dialog), and Tier 0 playlist sync.

* **UI Milestone 5 — Polish, Desktop Packaging & Android Build:** Keyboard shortcuts, MPRIS2 Linux media keys (KDE/Wayland lock-screen controls), Flatpak/AppImage packaging, and Android CMake + `arm64-v8a` `libmusiccore.so` (embedding `peerpolis/pkg/node`) + Foreground Service integration.

### UI Milestone 6: Audiophile Playback Engine (Gapless, Crossfade, ReplayGain & 10-Band EQ)
* **Goal:** Upgrade audio playback to audiophile daily-driver quality with seamless transitions, consistent loudness across heterogeneous sources, and per-device equalization.
* **Packages:** `go/internal/library/` (new sequential migration for EQ profiles & ReplayGain cache), `go/internal/app/router.go`, `ui/cpp/` (`audio_backend.h`, `mpv_backend.h/.cpp`, `qt_multimedia_backend.h/.cpp`, `audio_controller.h/.cpp`), `ui/qml/` (`components/EqualizerDialog.qml`, `views/SettingsView.qml`).
* **Deliverables:**
  * **Pluggable C++ `AudioBackend` Abstraction:** Keep `Qt6::Multimedia` as the baseline fallback while adding an optional `libmpv` desktop backend (`find_package(PkgConfig)` + `#ifdef PEERPOLIS_HAS_MPV`) unlocking true **Gapless Playback** (pre-resolving and pre-buffering the next queue track 15s before EOF) and smooth configurable **Crossfade** (0–12s).
  * **Loudness Normalization (ReplayGain / EBU R128):** Read ReplayGain track/album tags from `peerpolisd` metadata or compute/cache EBU R128 loudness offsets per track in SQLite, applying safe preamp + peak limiter so private-group FLACs and external Opus/MP3 streams play at uniform volume.
  * **10-Band Graphic Equalizer:** Standard ISO bands (`31Hz` to `16kHz`) with built-in presets, custom user presets, and automatic profile switching bound to the active audio output device (e.g., headphones vs. desktop speakers).
  * **Verification:** Go tests for EQ preset/device-binding persistence and ReplayGain preference resolution (`CGO_ENABLED=0` + `-race`); C++ Qt Test verifying gapless pre-buffer trigger timing, crossfade state machine, EQ band clamping, and offscreen QML loading of `EqualizerDialog.qml`.

### UI Milestone 7: Smart Offline Mode, Network Profiles, AcoustID & Discovery Intelligence
* **Goal:** Make daily offline/mobile listening effortless, automate clean metadata tagging on shared folders, and add personal discovery features.
* **Packages:** `go/internal/library/` (new sequential migration for offline pins, scrobble queue, and listening stats), `go/internal/metadata/` (`acoustid.go`, `scrobbler.go`, `radio.go`), `go/internal/config/`, `go/internal/app/router.go`, `ui/qml/views/` (`LibraryView.qml`, `MusicTasteView.qml`, `SettingsView.qml`).
* **Deliverables:**
  * **Explicit Offline Mode & Pinning:** One-click **"Download for Offline"** on Albums, Playlists, and Liked Songs pinning complete files outside `stream_cache` TTL eviction (coordinated via `peerpolisd` `USER_PIN` leases or dedicated offline directory), with an Offline-Only filter toggle in `LibraryView`.
  * **Network-Aware Profiles:** Configurable rules for **Wi-Fi vs. Metered/Cellular** and **Charging-Only** states: defer Tier 0 sync and proactive seeding to Wi-Fi/charging, and automatically prefer `balanced` (Opus/MP3) on cellular while keeping `lossless` (FLAC) on Wi-Fi.
  * **AcoustID / Chromaprint Tag Enricher:** Pure-Go AcoustID client invoking `fpcalc` (when present, via safe timeout-bounded `exec.CommandContext` with zero CGo) before publishing a `ShareMount` or Channel release, fixing incomplete tags and binding tracks to canonical `MBID`s automatically.
  * **Scrobbling, Auto-Radio & Local Stats ("Retrospectiva"):** Offline-queued scrobbling to **ListenBrainz** (and optional **Last.fm**), **Start Radio** from any track/artist generating a continuous queue via ListenBrainz similar artists/recordings, and a privacy-preserving **`MusicTasteView.qml`** computing top artists, albums, tracks, genres, and listening-time charts 100% from local SQLite `play_history`.
  * **Verification:** Hermetic Go tests using `httptest.NewServer` and `TestHelperProcess` (`fpcalc` mock) for AcoustID lookup, offline scrobble queue retry, Auto-Radio queue generation, network-profile quality switching, and SQLite stats aggregation (`CGO_ENABLED=0` + `-race`), plus offscreen QML tests for `MusicTasteView.qml`.

### UI Milestone 8: Multi-Device Pairing, Identity Recovery & Network Diagnostics UI
* **Goal:** Expose Core Milestones 7 and 8 cleanly inside `peerpolis-music` so users never need the CLI for onboarding, recovery, bandwidth limits, or troubleshooting.
* **Dependency:** Requires Core Milestones 7 & 8 RPCs synced via `./scripts/sync-proto.sh ../peerpolis`.
* **Packages:** `go/internal/daemon/` (`identity_ops.go`, `diagnostics.go`), `go/internal/app/router.go`, `ui/qml/views/` (`PairingWizard.qml`, `RecoveryDialog.qml`, `DiagnosticsView.qml`, `SettingsView.qml`).
* **Deliverables:**
  * **Multi-Device Pairing Wizard (`PairingWizard.qml`):** Renders pure-Go generated QR code (SVG/PNG data URI) for linking a new device, scans/pastes pairing payloads, displays the **SAS verification confirmation step**, and lists/revokes linked devices.
  * **Identity Backup & Recovery (`RecoveryDialog.qml`):** Guided 24-word BIP-39 mnemonic export/verification flow and Tier 1 **Shamir Social Recovery** custodian setup/restore dialog.
  * **Bandwidth Governance & Diagnostics (`DiagnosticsView.qml`):** Visual upload/download speed cap controls with day/night schedule editor inside `SettingsView`, plus a live diagnostics panel surfacing NAT status, relay usage, DHT/Ultrapeer latency, storage pool GC status, and a one-click **"Run Integrity Audit"** action.
  * **Verification:** Go tests against an in-process mock gRPC `peerpolisd` covering pairing, revocation, recovery, bandwidth schedules, and diagnostics (`CGO_ENABLED=0` + `-race`); offscreen QML tests validating all new dialogs and views.

### UI Milestone 9: Group Listening Parties (Real-Time Synchronized Social Rooms)
* **Goal:** Deliver a signature decentralized social feature allowing members of any PeerPolis group to listen together in real time without central servers.
* **Dependency:** Requires Core Milestone 9 (`JoinGroupSession`, `SendSessionCommand`, `WatchGroupSession`) synced via `./scripts/sync-proto.sh ../peerpolis`.
* **Packages:** `go/internal/daemon/session.go`, `go/internal/app/router.go`, `ui/cpp/audio_controller.h/.cpp` (soft drift-correction hook), `ui/qml/` (`views/PartyView.qml`, `components/PartyBanner.qml`).
* **Deliverables:**
  * **Live Room Controls:** Start or join an active Listening Party inside any joined group (`GroupsView` / `PartyView`), displaying connected listeners, host badge, and real-time track synchronization.
  * **Drift-Corrected Sync & Collaborative Queue:** Automatic `AudioController` play/pause/seek alignment (ignoring jitter < 400ms to prevent audio stutter, hard-seeking only on larger drift), collaborative "Add to Party Queue" permissions, host handoff when the host leaves, and lightweight ephemeral room reactions/messages.
  * **Verification:** Go tests verifying room state transitions, collaborative queue ordering, and drift calculation (`CGO_ENABLED=0` + `-race`); C++ unit test verifying `AudioController` sync tolerance threshold; offscreen QML test for `PartyView.qml` and `PartyBanner.qml`.

### UI Milestone 10: Production Android APK, MediaSession/Auto & Multi-Platform CI/CD
* **Goal:** Ship a daily-usable Android APK with native system media controls and establish automated multi-platform release pipelines.
* **Packages:** `android/` (Java/Kotlin `MediaSession` bridge, notification controls, Android Auto media browser service, network/battery state listeners), `ui/cpp/android_media_bridge.h/.cpp`, `.github/workflows/`, `packaging/` (`flatpak/`, `appimage/`, `arch/PKGBUILD`, `windows/`, `macos/`).
* **Deliverables:**
  * **Native Android `MediaSession` & Car/Bluetooth Integration:** Full `MediaSessionCompat` / Media3 binding exposing album artwork, track metadata, seek bar, and hardware buttons on the Android lock screen, Bluetooth headsets, car head units, and Android Auto browse tree (Liked Songs, Playlists, Subscribed Channels).
  * **Doze Mode & Battery Tuning:** Adaptive wake-lock / Foreground Service lifecycle tied to active playback or Wi-Fi+charging proactive seeding, pausing background DHT/swarm chatter cleanly when idle on battery.
  * **Automated Multi-Platform Release CI/CD:** GitHub Actions building and attaching release artifacts for Linux (`Flatpak`, `AppImage`, AUR `PKGBUILD`), Windows (`.zip`/installer), macOS (`.dmg`), and Android (`arm64-v8a` signed/unsigned `.apk` embedding `libmusiccore.so` + `peerpolis/pkg/node`).
  * **Verification:** Automated CI build & test matrix (Go `CGO_ENABLED=0`, Go `-race`, `-tags embedded_node`, desktop offscreen `ctest`, staged install checks, and reproducible Android `arm64-v8a` APK build job).

### UI Milestone 11: Debrid Providers, Smart Prefetch Cache, Full-Album Auto-Cache & Global Shares
* **Goal:** Integrate Debrid providers (TorBox, Real-Debrid, AllDebrid) with reciprocal PeerPolis swarm seeding, eliminate track-transition delays via proactive next-track caching, support optional full-album auto-caching, and expose Global Shared Folders + storage directory controls.
* **Dependency:** Sync Core Milestones 11 & 12 RPCs via `./scripts/sync-proto.sh ../peerpolis`.
* **Packages:** `go/internal/resolvers/` (`debrid.go`, `prefetch.go`, `resolver.go`), `go/internal/library/` (new sequential migration for Debrid providers & prefetch state + `offline.go`), `go/internal/daemon/` (`global_shares.go`, `storage_config.go`), `go/internal/config/`, `go/internal/app/router.go`, `ui/cpp/audio_controller.h/.cpp`, `ui/qml/` (`views/AddonsView.qml`, `views/GroupsView.qml`, `views/SettingsView.qml`).
* **Deliverables:**
  * **Debrid Resolver Layer (`debrid.go` — 100% pure Go, `CGO_ENABLED=0`):**
    - Native REST clients (injectable base URLs for offline tests, strict secret redaction in logs) for **Real-Debrid**, **TorBox**, and **AllDebrid** (plus generic compatible Debrid adapter).
    - Checks instant-availability cache for Tier 4 torrent/magnet candidates (`info_hash`), resolves the exact track file via `TrackMatcher`, obtains the direct HTTPS stream link, and invokes `peerpolisd`'s `OpenDebridPublicStream` so playback starts immediately while `peerpolisd` seeds the pieces back to the community swarm.
    - Configurable in `AddonsView.qml` (provider selector, API token, enable/disable, priority order, and Live Test check).
  * **Proactive Next-Track Pre-Cache (`prefetch.go`):**
    - Whenever a queue sequence is active (album, playlist, radio, channel, or custom queue), automatically resolves and warms the stream/cache for the upcoming track (`nextIndex`) ~20 seconds before current EOF (working across BOTH `libmpv` and `QtMultimedia` backends, and respecting `NetworkState` / offline rules).
  * **Optional Full-Album Auto-Cache:**
    - Configurable setting **"Auto-cache full album on track play"** (default `false`; respects Wi-Fi-only policy when enabled): when playing any track belonging to an album, queues low-priority background caching of the remaining album tracks so subsequent tracks play instantaneously.
  * **Global Shared Folders & Storage Settings:**
    - `GroupsView.qml` / `SettingsView.qml`: manage **Global Shared Folders** (shared across all private groups by default, with per-group enable/disable checkboxes inside each group's detail view).
    - `SettingsView.qml`: configure both **Daemon Pool/Cache Directory** (via `GetStorageConfig`/`SetStorageConfig`, showing free disk space and remote-daemon guard) and **Local Offline Music Directory**.
  * **Verification:** Hermetic Go tests (`httptest.NewServer` + mock gRPC server) for Real-Debrid/TorBox/AllDebrid instant-cache resolution + `OpenDebridPublicStream` handoff, next-track prefetch cancellation on skip, full-album auto-cache queueing, global share overrides, and storage path validation (`CGO_ENABLED=0` + `-race`), plus offscreen QML tests.

### UI Milestone 12: Offline Download Feedback, Buffering Telemetry, Now-Playing Indicators, Context Menus & Tooltips
* **Goal:** Polish daily desktop/mobile usability with unmistakable offline download & buffering progress feedback, active-track highlights across all lists, rich context menus, and comprehensive UI tooltips.
* **Packages:** `go/internal/library/offline.go`, `go/internal/daemon/transfers.go`, `go/internal/app/router.go`, `ui/cpp/audio_controller.h/.cpp`, `ui/qml/` (`components/TrackRow.qml`, `components/ContextMenuHelper.qml`, `components/TransferStatusPopover.qml`, `components/PlayerBar.qml`, `components/SourcesPanel.qml`, `views/AlbumView.qml`, `views/ArtistView.qml`, `views/SearchView.qml`, `views/LibraryView.qml`, `views/PartyView.qml`).
* **Deliverables:**
  * **Album & Track Offline Download Fix + Live Progress Feedback:**
    - Diagnose and fix `AlbumView.qml` **"Download Offline"** action end-to-end (`offline.pin` resolving album tracks across Tiers 1–4, downloading into the managed offline folder, and updating SQLite `offline_pins`).
    - Provide immediate visual & written feedback upon clicking "Download Offline": instant status toast/banner (`"Downloading album (0/12 tracks)..."`), inline progress bar + percentage + track count (`4/12 • 38%`) on `AlbumView.qml` and `LibraryView.qml`, per-track download badges on `TrackRow.qml`, and a **"Retry Failed / Cancel"** action.
  * **Visual & Written Buffering & Download Telemetry:**
    - Expose real-time `bufferPercent`, `isBuffering`, `downloadSpeedText`, and `activeDownloadsCount` on `AudioController` / `CoreBridge` (backed by `QMediaPlayer::bufferProgress` / `mpv` `cache-buffering-state` + `peerpolisd` `GetTransferStatus`).
    - Render clear visual + text status in `PlayerBar.qml` (e.g., `"Buffering 64% • 2.4 MB/s"`), `SourcesPanel.qml`, and a clickable **Transfers / Downloads Popover** listing active track/album downloads with byte progress and speeds.
  * **"Now Playing" Visual Indicator Across All Track Lists:**
    - Highlight the currently loaded/playing track across `SearchView`, `AlbumView`, `ArtistView`, `LibraryView`, `ChannelsView`, and `PartyView` with accent typography, subtle row highlight, and an animated playing indicator icon (replacing the track number when active, pausing animation when paused).
  * **Comprehensive Context Menus (`ContextMenuHelper.qml`):**
    - Right-click (and `...` action button) context menus across:
      * **Track Rows (`TrackRow.qml`):** Play Now, Play Next, Add to Queue, Add to Party Queue (when active), Download Offline / Remove Offline, Add to Playlist, Start Radio, Go to Album, Go to Artist, Copy `"Artist - Title"`, Copy MusicBrainz ID (`MBID`).
      * **Albums & Artists (`AlbumView`, `ArtistView`, `SearchView`):** Play All, Play Next, Add All to Queue, Download Album Offline, Start Radio, Copy Title / MBID.
      * **Queue (`QueuePanel.qml`):** Play Now, Move to Top, Remove from Queue, Download Offline, Copy Track Info.
      * **Sources (`SourcesPanel.qml`):** Play This Source, Download Offline from This Source, Copy Magnet / InfoHash, Copy Stream URL, Copy Source Details.
  * **Consistent Tooltips / Hints Across All Controls:**
    - Add accessible, concise `ToolTip` hints (with keyboard shortcut labels where applicable) to all icon buttons, transport controls, `VisibilityBadge` pills (`ISOLATED`, `HYBRID_RECIPROCAL`, `PUBLIC_OPEN`), EQ/Sources/Lyrics/Queue/Transfers buttons, Offline buttons, and Settings controls.
  * **Verification:** Go tests for album multi-track offline download progress events and transfer telemetry (`CGO_ENABLED=0` + `-race`); C++ tests for buffering telemetry properties; offscreen QML tests (`QT_QPA_PLATFORM=offscreen`) verifying active-track highlighting, context menu instantiation, tooltip bindings, and `AlbumView` offline download progress states with zero QML errors.

### UI Milestone 13: Surface Completion — Context Menus, Hints & Downloads Directory
* **Goal:** Complete the interaction surfaces partially delivered in UI Milestones 11 and 12: context menus on every list surface, full tooltip and help coverage, per-option settings help, and a user-configurable client-side offline downloads directory.
* **Packages:** `go/internal/config/`, `go/internal/library/`, `go/internal/app/` (`router.go`, offline directory commands), `ui/qml/components/` (`ContextMenuHelper.qml`, `HoverToolTip.qml`), `ui/qml/views/`.
* **Deliverables:**
  * **Context Menu Coverage (`ContextMenuHelper.qml`):**
    - Extend the menu system beyond `TrackRow.qml` to:
      * `AlbumView.qml` / `ArtistView.qml`: Play All, Play Next, Add All to Queue, Download Album Offline, Start Radio, Copy Title, Copy MBID.
      * `QueuePanel.qml`: Play Now, Move to Top, Remove from Queue, Download Offline, Copy Track Info.
      * `SourcesPanel.qml`: Play This Source, Download Offline from This Source, Copy Magnet / InfoHash, Copy Stream URL, Copy Source Details.
      * `SearchView.qml`: menus on track, album, and artist result cards.
    - Unavailable actions render disabled with a visible reason; every clipboard action routes through `CoreBridge.copyToClipboard` with payloads constructed in Go and passed through the existing redaction path, so tracker credentials, signed URLs, and Debrid tokens are never copied.
  * **Tooltip & Hint Coverage:** migrate remaining ad-hoc `ToolTip` usages to `HoverToolTip.qml` and cover `Sidebar.qml`, `TopBar.qml`, `PlayerBar.qml`, `QueuePanel.qml`, `SourcesPanel.qml`, `SettingsView.qml`, `AlbumView.qml`, `SearchView.qml`, `VisibilityBadge.qml`, and all transport, EQ, offline, and party controls, including keyboard-shortcut labels where a shortcut exists. Hints are hover-only; no tooltip interception on touch targets.
  * **Per-Option Settings Help:** every control in `SettingsView.qml` (daemon, identity, bandwidth, playback, network, Debrid, trackers, storage, offline, diagnostics) receives a concise description and, where relevant, a consequence note (e.g., album caching is not an offline download; relocating daemon storage requires a restart).
  * **Local Offline Downloads Directory:** new client-owned setting `offline_dir` with absolute-path validation, writability probe, automatic creation with safe permissions, free-space display, and "reset to default". Existing offline pins keep their recorded absolute paths and new pins use the new root. This setting is independent from the daemon's `pool_dir`/`cache_dir`, which remain managed exclusively through `storage.get`/`storage.set`.
* **Dependency:** Builds on UI M11 (`storage.*` commands) and UI M12 (`ContextMenuHelper`, `HoverToolTip`, `offline.progress`). No core RPC changes.
* **Verification:** Hermetic Go tests for copy-payload construction and redaction plus offline-directory validation (`CGO_ENABLED=0` + `-race`); offscreen QML tests (`QT_QPA_PLATFORM=offscreen`) for every new menu, tooltip binding, settings help text presence, and offline directory error states, with zero QML errors.

### UI Milestone 14: Tracker Sources & Management
* **Goal:** Let users add trackers manually, learn trackers observed in torrents and magnets into a managed list, and apply them to external public stream resolution without compromising privacy, neutrality, or group isolation.
* **Dependency:** Uses the Settings patterns and help text introduced in UI M13. `peerpolisd` already accepts per-call `trackers[]` on `InspectExternalTorrent`, `OpenExternalPublicStream`, and `OpenDebridPublicStream`; managed injection is enabled only when the daemon reports the additive `GetNodeStatus.tracker_group_merge_guard` capability (approved Option B guard) so request trackers can never merge into an existing group-owned public/hybrid swarm.
* **Packages:** `go/internal/library/migrations/009_trackers.sql`, `go/internal/library/trackers.go`, `go/internal/resolvers/` (`torrent_download.go`, `resolver.go`, `debrid.go`, `tracker_source.go`), `go/internal/app/` (`router.go`, tracker commands), `go/internal/config/settings.go`, `ui/qml/views/SettingsView.qml`, `ui/qml/components/`.
* **Deliverables:**
  * **Persistent Tracker Store:** canonical URL normalization (lowercase scheme/host, default ports and trailing slashes removed, dedupe by SHA-256), origin tracking (`manual`, `magnet`, `metainfo`, `import`), `private` classification, `enabled` flag, `seen_count`, and `first_seen_at`/`last_seen_at`.
  * **Observation Pipeline:** reuse the existing extraction paths (`collectTrackers`, `announce`/`announce-list` parsing in `torrent_download.go`) so every magnet and `.torrent` resolved for `TrackMatcher` feeds the store; repeated sightings increment counters instead of creating duplicates.
  * **Private-Tracker Rule:** trackers containing credentials, passkeys, or userinfo are stored only as a hash plus a redacted display, bound to their originating infohash; they are never enabled, injected, copied, or logged raw. Non-public (loopback/RFC1918/link-local) trackers are stored disabled and can never be auto-enabled, bulk-enabled, added, or imported.
  * **Injection Seam:** `StreamResolver.SetTrackerProvider(...)` merges candidate trackers first and enabled public managed trackers second, deduplicated with a strict per-request cap, and applies only to external public streams (`InspectExternalTorrent`, `OpenExternalPublicStream`, `OpenDebridPublicStream`) when the connected daemon reports the group-merge guard. Group and `ISOLATED` swarms never receive managed trackers; background prefetch/radio opens do not inject.
  * **Settings Section "Trackers":** manual add with validation, per-tracker enable/disable/remove, origin and observation count, a **"Find trackers automatically"** button that mines only locally observed data and presents a summary with one-click enable for open trackers, an optional explicit import from a user-supplied URL (never bundled, never crawled), and an opt-in setting to auto-enable discovered open trackers (default `false`).
  * **Neutrality:** no hardcoded or preinstalled tracker domains, no automatic scraping, and no default third-party tracker list in source code or defaults.
* **Verification:** Hermetic Go tests for normalization, validation, dedupe, private-tracker classification, observation from magnet and metainfo fixtures, injection ordering/cap/exclusions (zero injection into group or `ISOLATED` streams), and redaction; offscreen QML tests for add/toggle/remove/scan flows and empty states (`CGO_ENABLED=0` + `-race`).

### UI Milestone 15: Instant Navigation & Predictive Album Warmup
* **Goal:** Eliminate stale-screen artifacts when navigating between artists and albums, and warm album sources on display so playback starts faster without abusing external providers.
* **Packages:** `go/internal/app/` (`router.go`, `warmup.go`), `go/internal/library/` (`warmup_cache.go`, migration `010_album_warmup.sql`), `go/internal/resolvers/`, `ui/qml/views/` (`ArtistView.qml`, `AlbumView.qml`, `SearchView.qml`), `ui/qml/Main.qml`.
* **Deliverables:**
  * **Immediate Screen Reset:** on artist or album navigation, clear the previous title, artwork, biography, discography, and tracklist immediately; render skeleton/placeholder states; populate the header from navigation context already known (name, title, MBID) before `catalog.artist`/`catalog.album` resolves; discard responses whose `requestId` is stale.
  * **Predictive Album Warmup:** an `album.warmup` command invoked when an album view is displayed, resolving Tier 1–3 candidates and, subject to policy, Tier 4 candidates under a strict budget; results are cached with a per-album TTL, deduplicated, bounded by a minimum interval between scans, cancelled immediately when leaving the view, and respectful of `NetworkPolicy`, disabled providers, and `ExternalFallbackMode = ask`.
  * **Anti-Abuse Controls:** per-minute provider budget, exponential backoff on HTTP 429/503, skipping albums whose tracks are already local, and a user setting to disable display-time warmup entirely.
  * **Warmup Telemetry:** expose warmup state (`idle`, `warming`, `ready`, `failed`) so the album view and sources panel can indicate readiness before Play.
* **Dependency:** Benefits from UI M14 tracker injection; independent of core RPC changes.
* **Verification:** Hermetic Go tests for budget, TTL, dedupe, cancellation, policy handling, cache persistence, and stale-response rejection; offscreen QML tests asserting that no previous-artist metadata is visible during loading and that skeletons render; documented before/after time-to-first-byte measurement for a warmed album (`CGO_ENABLED=0` + `-race`, offscreen `ctest`).

### UI Milestone 16: Keyboard-first Experience
* **Goal:** Make every primary task operable without a mouse, with a predictable focus model and discoverable shortcuts.
* **Packages:** `ui/qml/Main.qml`, `ui/qml/components/KeyboardShortcutsDialog.qml`, `ui/qml/components/HoverToolTip.qml`, `ui/qml/components/TrackRow.qml`, `ui/qml/views/*.qml`, `ui/cpp/audio_controller.h/.cpp` (only if focus-aware playback properties are required).
* **Deliverables:**
  * **Focus Model & `Escape` Hierarchy:** close popover, then dialog, then clear search focus, then exit list keyboard mode, with no conflict against text fields.
  * **`Enter` Activation:** activate the focused item (search result, album, queue row, source).
  * **Action Shortcuts:** download the displayed album and the focused track (context-sensitive, disabled while typing), plus shortcuts for queue, lyrics, EQ, sources, settings, and party actions where missing.
  * **Discoverability:** updated `KeyboardShortcutsDialog.qml` grouped by Playback, Audio, Navigation, and Library & Downloads, with shortcut labels added to the corresponding tooltips.
  * **Accessibility:** shortcuts never fire while a text input has focus, and focus rings remain visible at both desktop and Android densities.
* **Dependency:** Extends the existing shortcut set (`Space`, `Ctrl`/`Shift` arrows, `M`, `Ctrl+K`, `/`, `Ctrl+L`, `Ctrl+Q`, `Alt+Left/Right`, `Escape`, `?`).
* **Verification:** Offscreen Qt tests using `QTest::keyClick` covering each shortcut, the `Escape` hierarchy, focus traversal, and the "no firing while typing" rule, plus a rendering test for the updated dialog with zero QML errors (`CGO_ENABLED=0`, `-race`, offscreen `ctest`).

### UI Milestone 17: Versioning & Release Hygiene
* **Goal:** Make program versions reflect milestones with a single source of truth per repository and guard against version drift.
* **Packages:** `go/internal/app/router.go` (`AppVersion`), `CMakeLists.txt` (`project(... VERSION ...)`), packaging metadata (`packaging/linux/*.metainfo.xml`, desktop entries), `scripts/`, `Makefile`.
* **Deliverables:**
  * **Versioning Policy:** core `0.<minor>.<patch>` increments the minor per core milestone; client `0.<minor>.<patch>` increments the minor per UI milestone; patch releases cover fixes only.
  * **Single Source of Truth:** a `VERSION` file per repository consumed by Go constants, CMake, packaging metadata, and `--version`, replacing duplicated literals (`AppVersion = "0.3.0-draft"`, `project(... VERSION 0.3.0)`, and equivalent core constants).
  * **Bump Tooling:** `scripts/bump-version.sh` plus a `make bump-version` target that updates every consumer idempotently, and a validation target that fails when version sources diverge.
  * **Catch-Up:** one-time alignment so already-shipped milestones are reflected in both programs (core through M12, client through M12).
  * **Compatibility Surface:** show the client version in About/Settings and compare it with `GetNodeStatus.version` to warn about unsupported daemon versions instead of relying on the non-semver `-dev` string.
  * **Release Notes:** changelog entry per milestone; tags and releases remain human actions, and no automated `git push`.
* **Dependency:** The core-side version bump touches the sibling `peerpolis` repository and therefore requires separate explicit approval under the workspace cross-repo rule; client-side consumers can proceed independently.
* **Verification:** The build and test suite fail when duplicated or generated version sources disagree; `peerpolis-cli --version`, `GetNodeStatus.version`, the client About dialog, and packaging metadata report the same semantic version; `make proto-check` and the standard verification loop remain green.

### UI Milestone 18: Reactive Playback Highlighting & Search Filter Integrity
* **Goal:** Fix two high-impact daily-driver regressions—stale "Now Playing" row highlights across track transitions and blank `Artists` filter results in Search—while upgrading category-filtered Search presentation and consistency.
* **Packages:** `ui/cpp/audio_controller.h/.cpp`, `ui/cpp/json_list_model.h/.cpp` (only if role normalization is required), `go/internal/metadata/aggregator.go`, `go/internal/app/router.go`, `ui/qml/components/TrackRow.qml`, `ui/qml/views/` (`AlbumView.qml`, `ArtistView.qml`, `SearchView.qml`, `LibraryView.qml`, `ChannelsView.qml`, `PartyView.qml`), `ui/qml/components/QueuePanel.qml`, `ui/tests/`.
* **Deliverables:**
  * **Reactive "Now Playing" Track Highlighting Across All Surfaces:**
    - Fix the QML non-reactive `Q_INVOKABLE` binding defect where `audioController.isCurrentTrack(...)` fails to re-evaluate when playback advances to the next track. Expose a reactive change signal/property contract on `AudioController` (e.g., monotonic `currentTrackRevision` bound to `NOTIFY currentTrackChanged`, or a reactive QML/C++ helper binding `currentTrackKey` + `currentTrack`) and update every tracklist surface (`AlbumView`, `ArtistView`, `SearchView`, `LibraryView` Liked Songs & Playlists, `ChannelsView`, `PartyView`, and `QueuePanel`).
    - Guarantee live row highlight and animated playing/paused indicator updates across all transition paths: manual track selection, Next/Previous, natural EOF auto-advance, gapless handoff, crossfade completion, shuffle, repeat-one, queue clear/stop, and Listening Party remote track switches.
    - Ensure deterministic track identity matching both when `recording_mbid` is present and when falling back to normalized `(artist, title)` keys.
  * **Search `Artists` Filter Bug Fix & Consistent Category Filtering:**
    - Diagnose and fix the blank `Artists` filter defect end-to-end across `SearchView.qml`, `MetadataAggregator.Search`, and `JsonListModel` so switching to `Artists` always displays matching artists whenever `All` lists them (eliminating hidden/collapsed layouts and phantom empty `GridLayout` spacing when `topResult` is hidden).
    - **Responsive Category Grids & Instant Tab UX:** Render dedicated `Artists` and `Albums` filter views as responsive wrapping grids (rather than single horizontal carousels) while preserving UI M16 keyboard focus/activation navigation; reuse/preserve cached results for the active query or display crisp loading skeletons and per-tab result count badges (`Artists`, `Albums`, `Tracks`) alongside explicit degraded/offline source notices when remote metadata providers are throttled or unavailable.
* **Dependency:** Builds on UI M12 (`TrackRow` now-playing states) and UI M16 (keyboard navigation in `SearchView` and tracklists). No core `peerpolis` RPC changes required.
* **Verification:** Hermetic Go tests for `MetadataAggregator.Search` across `all`, `artists`, `albums`, and `tracks` filters (including local PeerPolis fallback and degraded-provider merging) under `CGO_ENABLED=0` and `-race`; offscreen Qt/C++ & QML tests (`QT_QPA_PLATFORM=offscreen ctest`) proving (a) advancing `AudioController` from track 0 to track 1 (including auto-advance/gapless transition and pause/stop) reactively updates `TrackRow.isCurrent` and `isCurrentPaused` in `AlbumView` without recreating delegates, and (b) toggling `SearchView` from `All` to `Artists` (and `Albums`/`Tracks`) renders non-empty artist cards with zero QML errors.

### UI Milestone 19: Debrid Server-Side Cloud Caching & Debrid Diagnostics Telemetry
* **Goal:** Allow Debrid providers to download and cache uncached album torrents on the Debrid server side with full job tracking, and surface comprehensive Debrid health, cache, and reciprocal-seeding statistics inside `DiagnosticsView.qml`.
* **Packages:** `go/internal/library/migrations/011_debrid_cloud_jobs.sql`, `go/internal/library/` (`debrid_cloud_store.go`, `debrid_stats_store.go`), `go/internal/resolvers/` (`debrid_providers.go`, `debrid.go`, `debrid_cloud.go`), `go/internal/config/settings.go`, `go/internal/app/` (`debrid.go`, `identity_diagnostics.go`, `router.go`), `ui/qml/views/` (`DiagnosticsView.qml`, `AddonsView.qml`, `SettingsView.qml`), `ui/qml/components/` (`SourcesPanel.qml`).
* **Deliverables:**
  * **Server-Side Debrid Album Torrent Caching (`DebridCloudManager`):**
    - Extend the `DebridProvider` interface (or optional `DebridCloudProvider` capability) for **Real-Debrid**, **TorBox**, **AllDebrid**, and the generic adapter with full cloud-torrent lifecycle methods: `SubmitCloudTorrent` (add magnet/infohash and select all audio files without premature deletion on `ErrDebridNoCache`), `GetCloudTorrentStatus`, `ListCloudTorrents`, `DeleteCloudTorrent`, and `ResolveCloudFileLinks`.
    - Persist cloud-cache jobs in SQLite (`011_debrid_cloud_jobs.sql`: `job_id`, `provider_id`, `album_mbid`, `album_title`, `info_hash`, `remote_torrent_id`, `status` [`queued` | `downloading` | `ready` | `error` | `canceled`], `progress_percent`, `seeders`, `speed_bps`, `file_count`, `auto_download_after_cache`, `error_code`, `created_at`, `updated_at`), deduplicating by `(provider_id, info_hash)` and polling active remote jobs with bounded concurrency and exponential backoff.
    - **Governance & Slot Protection:** Ship a configurable setting in `SettingsView`/`AddonsView` defaulting to **Manual only (Ask)** with an opt-in auto-cache toggle and a maximum concurrent cloud-job cap so uncached torrents never silently exhaust user Debrid slots. Expose router commands (`debrid.cloud.submit`, `debrid.cloud.list`, `debrid.cloud.cancel`, `debrid.cloud.delete`) and push events (`debrid.cloud.updated`) so users can trigger **"Cache on Debrid"**, monitor server-side progress, cancel/delete remote jobs, and hand off newly cached album files to `peerpolisd`'s `OpenDebridPublicStream` RPC—preserving **Public Reciprocity** (`NoUpload: false`) and never touching `privateClient` or `ISOLATED` groups.
  * **Debrid Telemetry & Statistics in `DiagnosticsView.qml`:**
    - Enrich `diagnostics.get` (and/or expose `diagnostics.debrid` + `debrid.cache.clear`) with strictly redacted Debrid telemetry (never exposing API tokens, passkeys, or signed HTTPS direct links), remaining functional even when `peerpolisd` is offline for local provider/cache metrics and merging daemon `ORIGIN_DEBRID` transfer stats when connected.
    - Render a dedicated **Debrid** diagnostics section displaying:
      * Per-provider health cards: provider name/kind, priority, cached account plan & expiration countdown, reachability status, rolling average API latency, active rate-limit backoff state, and categorized error counters (`auth`, `rate_limited`, `no_cache`, `unavailable`).
      * Availability & cache performance: instant-cache hit rate (%), total availability checks, local SQLite availability cache entry count, and a one-click **"Clear Availability Cache"** action.
      * Cloud-caching & reciprocity summary: active/queued/completed server-side cloud-cache jobs, total Debrid streams opened, total bytes ingested via Debrid, and total bytes reciprocally seeded back to public swarms from Debrid-ingested transfers.
* **Dependency:** Builds on UI M11 (`debrid_providers.go`, `OpenDebridPublicStream`), UI M8 (`DiagnosticsView.qml`), and Core M11 (`GetTransferStatus` / `WatchTransfers`). No core `peerpolis` RPC changes required.
* **Verification:** Hermetic Go tests using `httptest.NewServer` fakes for Real-Debrid, TorBox, AllDebrid, and generic cloud-torrent endpoints covering submit → poll → ready → per-file link resolution → `OpenDebridPublicStream` handoff, deduplication, slot-cap enforcement, remote cancel/delete, token/URL redaction, and diagnostics stats aggregation (`CGO_ENABLED=0` + `-race`); offscreen QML tests validating the Debrid Diagnostics section (populated, empty, and offline-daemon states) with zero QML errors.

### UI Milestone 20: Album Source Selection, End-to-End Download Cancellation & Unified Downloads Manager
* **Goal:** Give users full release-level control when downloading albums, guarantee immediate end-to-end cancellation of active downloads (including `peerpolisd` transfers), and provide a dedicated Downloads Manager for both active and completed downloads.
* **Packages:** `go/internal/library/migrations/012_download_manager.sql`, `go/internal/library/` (`offline.go`, `downloads_store.go`), `go/internal/resolvers/` (`album_sources.go`, `resolver.go`), `go/internal/daemon/transfers.go`, `go/internal/app/` (`album_sources.go`, `downloads.go`, `offline.go`, `discovery.go`, `transfer_telemetry.go`, `router.go`), `ui/qml/Main.qml`, `ui/qml/components/` (`Sidebar.qml`, `AlbumSourcesDialog.qml`, `TransferStatusPopover.qml`, `OfflineDownloadProgress.qml`, `ContextMenuHelper.qml`, `MenuActions.js`), `ui/qml/views/` (`AlbumView.qml`, `ArtistView.qml`, `SearchView.qml`, `DownloadsView.qml`).
* **Deliverables:**
  * **Album-Level Source Discovery & Selection (`album.sources.resolve`):**
    - Implement a release/pack-level album resolver in Go aggregating candidates across Tiers 1–4: local/pool complete albums, joined Private Group album manifests (with `VisibilityBadge`), Public Group releases, External Torznab/Stremio/Subprocess full-album torrents, and Debrid instant-cache / cloud-cache status (integrating UI M19).
    - Reuse UI M15's `album.warmup` cache and `peerpolisd` `InspectExternalTorrent` + `TrackMatcher` to compute per-release **track coverage** (`matched_tracks / total_tracks`, e.g., `12/12`), dominant codec/quality, total size, seeders, visibility badge, and unmatched-track disclosures.
    - Extend `offline.pin` with an optional `album_source_id` so downloading an album from a selected source resolves every matched track from that **single coherent release** (avoiding mismatched cross-release tracks and N× redundant lookups), with explicit handling for any unmatched tracks.
    - Expose **"Choose Source…"** alongside **"Download Offline"** in `AlbumView.qml` and **"Download Album from Source…"** in album context menus (`AlbumView`, `ArtistView`, `SearchView`), opening `AlbumSourcesDialog.qml` with direct **"Download from This Source"** and **"Cache on Debrid & Download"** (when uncached on Debrid) actions.
  * **End-to-End Album & Transfer Cancellation (Wired to Core M14 `CloseTransfer`):**
    - Replace the disabled `"Downloading…"` state on `AlbumView.qml`'s primary offline button with an active **"Cancel Download"** affordance while downloading, and add **"Cancel Download"** to the Album context menu, `TransferStatusPopover.qml`, and `DownloadsView.qml`.
    - Wire `offline.cancel` and a new `transfers.close` command directly to `peerpolisd`'s Core M14 `CloseTransfer` RPC (passing `drop_cache` when requested) for all active external/Debrid daemon transfers associated with the canceled scope, clean up incomplete temporary/partial files on disk, optionally cancel linked Debrid cloud-cache jobs, and process `TRANSFER_STATE_CANCELED` deterministically.
    - Provide clean partial-album cancellation semantics (preserve already-completed tracks as valid offline files or discard partial album pins cleanly via an explicit option).
  * **Unified Downloads Manager (`DownloadsView.qml` & `downloads.*` API):**
    - Add a top-level **Downloads** navigation item in `Sidebar.qml` (with live active-downloads badge and keyboard shortcut) plus a **"Manage All Downloads…"** action inside `TransferStatusPopover.qml`.
    - Organize all download activity across three filter tabs backed by `012_download_manager.sql` + live telemetry:
      * **Active:** In-progress album downloads (expandable to show per-track phase/progress/speed and individual track retry/skip), single-track offline downloads, Debrid cloud-cache jobs (from UI M19), background album auto-cache jobs, and live daemon external transfers—supporting queue-level **Pause / Resume** (holding remaining pending tracks in a multi-track download) and immediate **Cancel**.
      * **Completed:** Finished offline downloads grouped by **Album**, **Playlist**, and **Single Tracks**, showing codec, source tier/visibility badge, total disk size, completion timestamp, and actions: **Play Offline**, **Open Album**, **Show in File Manager**, **Verify Integrity** (detecting files externally moved/deleted on disk as `missing_on_disk` with one-click re-download), and **Remove Offline Copy** (reporting reclaimed disk space).
      * **Failed & Canceled:** Per-track error reasons, **Retry Failed Tracks Only**, **Choose Different Source…**, and **Dismiss / Clear**.
    - Include a top **Storage & Bandwidth Summary Bar** (`offline_dir` path, used offline bytes, free disk space, aggregate transfer speed, shortcut to Storage Settings) and bulk actions (`Cancel All Active`, `Retry All Failed`, `Clear Finished History`, search & sort by Date, Size, or Title).
* **Dependency:** Builds on Core M14 (`CloseTransfer` RPC & `TRANSFER_STATE_CANCELED`, already mirrored in `proto/peerpolis/v1/api.proto`), UI M13 (`offline_dir` & `ContextMenuHelper`), UI M15 (`album.warmup`), and UI M19 (Debrid cloud caching). No core `peerpolis` RPC changes required.
* **Verification:** Hermetic Go tests covering album-level source grouping & track-coverage scoring, coherent single-source album pinning, `offline.cancel` / `transfers.close` invoking mock gRPC `CloseTransfer` + cleaning `.part` files + handling `TRANSFER_STATE_CANCELED`, queue Pause/Resume, disk integrity verification (`missing_on_disk`), and `downloads.*` pagination/filtering/bulk actions (`CGO_ENABLED=0` + `-race`); offscreen QML tests (`QT_QPA_PLATFORM=offscreen ctest`) verifying `AlbumSourcesDialog.qml`, `AlbumView` active-download Cancel affordance, `TransferStatusPopover.qml` link, and `DownloadsView.qml` Active/Completed/Failed tabs with zero QML errors.

### UI Milestone 21: Buffered Playback Visualization & Album Cache Source Coherence
* **Goal:** Make buffer progress obvious on the timeline and ensure album auto-cache reuses the source that already worked for the played track instead of downloading a separate release per track.
* **Packages:** `ui/cpp/audio_controller.h/.cpp`, `ui/qml/components/PlayerBar.qml`, `go/internal/app/prefetch.go`, `go/internal/library/album_cache.go`, `go/internal/app/album_sources.go`, tests.
* **Deliverables:**
  * **Buffered Timeline:** render a secondary buffered range on the seek bar (plus textual state) from `AudioController` buffered telemetry; hide for local or fully cached tracks; work across Qt Multimedia and mpv.
  * **Album Cache Source Coherence:** verify current behavior and fix auto-cache to resolve one coherent release/source for the album (reuse UI M20 source sessions), warming the remaining tracks from that source; per-track fallback only for unmatched tracks.
  * **No Duplicate Downloads:** tests proving that playing one track does not trigger multiple full-album downloads from different releases.
* **Dependency:** Builds on UI M12 (buffer telemetry) and UI M20 (album source sessions).
* **Verification:** C++/QML tests for buffered fraction and state; Go tests for single-source album caching with fake resolvers; offscreen `ctest` with zero QML errors; `CGO_ENABLED=0` and `-race`.

### UI Milestone 22: Album Source & Download Feedback Hardening
* **Goal:** Fix the Choose Source experience and make album caching/download progress visible and dismissible at every stage.
* **Packages:** `ui/qml/components/AlbumSourcesDialog.qml`, `ui/qml/views/AlbumView.qml`, `ui/qml/views/DownloadsView.qml`, `ui/qml/components/OfflineDownloadProgress.qml`, `go/internal/app/album_sources.go`, `go/internal/app/offline.go`, tests.
* **Deliverables:**
  * **Choose Source Fix:** diagnose and fix the dialog that opens malformed or never loads sources (resolve errors, query budget, visibility, stale session); provide loading, empty, and error states with retry.
  * **Cache-in-Progress Visibility:** when album warmup or auto-cache starts on display, surface it on `AlbumView` and in the Choose Source dialog (badge/state).
  * **Partial Progress:** drive album progress from `offline.progress` in real time so partial downloads are visible before completion.
  * **Completion Cleanup:** make the 100% progress indicator dismissible or hidden after completion, without losing access to the Downloads manager.
* **Dependency:** Builds on UI M20 (source sessions/downloads) and UI M15 (warmup).
* **Verification:** Offscreen QML tests for dialog loading/empty/error, live partial progress, dismiss behavior, and cache-state badges; Go tests for resolve failure paths; zero QML errors.
* **Repair (ui-m22b):** The Choose Source dialog shell is overlay-parented and
  explicitly minimum-sized, with a bounded source viewport that is proven
  visible by geometry assertions. Pinned and downloading albums are read-only
  reference views of the source list rather than list-less states, and the
  caller never refuses silently. Ask mode is an explicit per-open external
  opt-in (the first request lets Go apply the Auto/Ask policy). The existing
  `album.sources.resolve` response carries additive explainability fields
  (`daemon_connected`, `external_mode`, `external_requested`,
  `external_included`, `external_providers_available`, `empty_reason`,
  `empty_explanation`) rendered in a visible “Why?” block, and the QML suite
  consumes golden response fixtures generated by the real Go handler.
* **Polish (ui-m22c):** Checkbox content reserves the indicator width (no more
  label/box overlap), the close and loading affordances are sized and centered
  for the dialog shell, and each external source row surfaces its Debrid
  provider and instant-cache status together with explicit disabled/unconfigured
  states (`debrid_enabled`, `debrid_providers_available`).
* **Shell contract (ui-m22d):** Choose Source also uses the shared
  `OverlayPanel` modal shell (plan §7), so its overlay/centering/focus contract
  is enforced by the same component and geometry suite as the other dialogs.

### UI Milestone 22d: Popup Geometry Audit
* **Goal:** Audit the remaining popups that size or position themselves from their parent item for the same defect fixed in Choose Source (no overlay/centered sizing, zero-height or off-screen content).
* **Packages:** `ui/qml/components/ArchiveDialog.qml`, `DebridSourceConfigDialog.qml`, `SourcePeerDialog.qml`, `ui/tests/test_m22d_ui.cpp`.
* **Deliverable:** every audited popup uses the shared overlay/centered shell with minimum sizes, measured content, and geometry assertions; no parent-relative anchoring can produce an invisible or zero-size popup.
* **Verification:** offscreen tests assert geometry and visible content for each popup with zero QML errors; `make verify` passes.
* **Shell contract (ui-m22d):** every modal popup uses `ui/qml/components/OverlayPanel.qml` (overlay parent, centered clamps, fixed header/footer, scrollable body, initial focus and focus restore); the Archive, Debrid and source-peer dialogs, the Downloads confirmations, the nested auto-cache prompt and the repaired Choose Source dialog all adopt it.

### UI Milestone 23: Search, Follow & Music Taste Naming
* **Goal:** Fix short/symbol artist searches, make the Follow action behave correctly in every state, and rename the listening-stats view to avoid confusion with Diagnostics.
* **Packages:** `go/internal/metadata/` (query building), `go/internal/resolvers/` (`torznab.go`, `http_addon.go`, `debrid.go`), `ui/qml/views/SearchView.qml`, `ArtistView.qml`, `MusicTasteView.qml`, `ui/qml/components/Sidebar.qml`, `ui/qml/Main.qml`, tests.
* **Deliverables:**
  * **Short/Symbol Queries:** normalize and escape queries such as `@` and one-character names across MusicBrainz/Lucene, Torznab, Stremio addons, and Debrid; add a local-catalog fallback and fixtures proving the artist is found.
  * **Follow Action:** disabled until metadata is actionable and working immediately after load; explicit error feedback on failure.
  * **Music Taste Rename:** rename the user-facing "Stats" view to "Music Taste" (labels, route display, docs) while keeping navigation history stable.
* **Verification:** Go tests for query construction across providers; QML tests for follow enabled/disabled/error states and renamed navigation; offscreen zero QML errors.

### UI Milestone 24: Comprehensive Hints & Accessibility
* **Goal:** Ensure every interactive element across the client has a discoverable hint, with special attention to Settings.
* **Packages:** `ui/qml/views/*.qml`, `ui/qml/components/*.qml`, `HoverToolTip.qml`, `Shortcuts.qml`, tests.
* **Deliverables:**
  * **Coverage Matrix:** audit every screen (Home, Search, Artist, Album, Library, Downloads, Music Taste, Groups, Party, Channels, Addons, Diagnostics, Settings, dialogs, PlayerBar, Sidebar) and add concise tooltips/hints with shortcut labels where applicable.
  * **Settings Depth:** every settings control receives a help hint explaining its effect and consequences.
  * **Accessibility:** accessible names/roles for icon-only controls and touch-safe behavior (no hover traps).
* **Verification:** Offscreen QML inventory test asserting each interactive `objectName` has a tooltip/hint; zero QML errors. The glyph-only surface list is superseded by UI M24.1 and must not be reintroduced.

### UI Milestone 24.1: Hint Coverage Completion
* **Goal:** Finish M24's claim: every actionable or state-bearing element has a hint and an accessible name, enforced by the inventory test rather than spot checks.
* **Packages:** `ui/qml/**`, `ui/qml/components/HintRegistry.qml`, `ui/tests/test_m24_ui.cpp`, `ui/tests/test_m24_1_ui.cpp`, `ui/tests/hint_inventory.h`.
* **Deliverable:**
  * **Derived coverage:** a source/instantiated inventory covering every screen, chrome surface, dialog, sheet, popover and delegate state; an unloadable or unnamed surface/control is a test failure, never a skip.
  * **Registry v2:** every actionable or state-bearing element resolves to an entry with `surface`, `kind`, `owner`, tooltip/accessibility contract, `consequence`, enum `reason`, and `pattern`/`states` where applicable; stale entries, duplicate owners and unsatisfied `tooltip: "required"` claims fail.
  * **State contract:** `hintStateBearing`, `stateHint`, `stateName`, accessible name/description, and state fixtures for availability, pin-kind, missing, buffering/now-playing, share-state, sync/drift and diagnostics badges.
  * **Failure set:** unregistered action, stale entry, missing/empty tooltip, glyph accessible name, label-repeating tooltip, missing description for a consequential action, raw attached `ToolTip`, ad-hoc shortcut string, unregistered delegate pattern, missing state hint, duplicate objectName, hover/touch trap, unknown surface/shortcut/helpKey, and QML warnings.
* **Verification:** `test_m24_1_ui` green with a per-surface coverage report; `test_m24_ui` Settings/help/shortcut regressions unchanged; zero QML warnings; `make verify` passes.

### UI Milestone 25: Rich Network Diagnostics UI
* **Goal:** Render connection, tracker, and port-mapping telemetry from the daemon in Diagnostics.
* **Dependency:** Requires Core M16 (port mapping) and Core M17 (connection/tracker telemetry).
* **Packages:** `ui/qml/views/DiagnosticsView.qml`, `go/internal/app/` (diagnostics mapping), `go/internal/daemon/`, tests.
* **Deliverables:** inbound/outbound connection tables (direction, transport, relay, streams), tracker status section (sanitized), UPnP/NAT-PMP card (protocol, external IP, mapped ports, lease, internet reachable), and offline/empty/error states.
* **Verification:** Offscreen QML tests for populated/empty/offline states; no secret leakage; zero QML errors.
* **Capability fallback:** `network_diagnostics` is probed at connect time; when the daemon does not echo pagination limits the client falls back to the daemon version, and an older daemon renders the upgrade message instead of empty tables.

### UI Milestone 25.1: Port Reachability Self-Test UI
* **Goal:** Surface Core M16.1 with an explicit action and truthful states, replacing the bare `UPNP state: error` dead end.
* **Dependency:** Core M16.1 (`RunPortReachabilityTest`, `GetDiagnosticsResponse.last_reachability_test` 29 and `reachability_test_supported` 30; core landed at `2a4bb36` as 0.27.0).
* **Packages:** `ui/qml/views/DiagnosticsView.qml`, `ui/qml/components/diagnostics/PortMappingCard.qml`, `ui/qml/components/HintRegistry.qml`, `go/internal/app/` (diagnostics mapping and command), `go/internal/daemon/`, tests.
* **Deliverables:**
  * **Capability gate:** the action is enabled only when the no-side-effect `reachability_test_supported` flag is true, the daemon is connected, and `port_mapping.disabled_reason` is empty (`off`, `nat_disabled`, `forced_private` disable it with the Go-projected visible reason). The client never calls the RPC to discover support and never adds a side-effecting capability probe.
  * **Action:** a "Test reachability" button in the UPnP/NAT-PMP card footer ("Testing…" while running, "Test again" after a result), dispatched as the async `diagnostics.runReachabilityTest` command with a request id, a single-flight guard, a disabled button while in flight, a bounded 20 s client call deadline (the daemon hard bound is 15 s), stale-response rejection, and no automatic invocation from view load, reconnect, auto-refresh or navigation.
  * **States:** `idle|running`, the landed daemon verdicts `open|closed|cgnat|timeout|no_peer|cooldown|disabled|no_mapping|unsupported`, and a client `error` state. Executed evidence (`open|closed|timeout`) persists across refresh and navigation and is re-projected from `diagnostics.get`; a precondition attempt (`cooldown`, `no_peer`, `no_mapping`, `disabled`, `cgnat`, `unsupported`) is shown without erasing the previous evidence.
  * **Evidence:** per-target transport, `external_ip:external_port → internal_port`, state, evidence kind and latency; tested-at/validity timestamps (300 s TTL); short prober peer id; elapsed time; `targets_truncated` footnote; explicit "(stale)" badge and notice; no full peer id, certificate, nonce or raw gateway error.
  * **Copy:** one headline, remediation block and "what this proves" sentence per verdict/sub-condition (enable UPnP/NAT-PMP, restart the router, manual forward, CG-NAT explanation, connect an external peer, retry after cooldown, enable mapping/NAT, unsupported explanation); unknown verdicts/keys fall back without a success claim; a probe result never changes `internet_reachability`/`internet_reachable`.
  * **Hints/accessibility:** registry entries for the action and state badges, accessible names/descriptions, hover copy, native keyboard activation, no new shortcut, no new QML file.
* **Verification:** Go mock-RPC tests for DTO/verdict mapping, the capability gate, `Unimplemented` downgrade, offline behavior, deadline/cancellation and redaction; offscreen `m25_1_ui` tests for the deferred-reply running state, the full verdict matrix, stale evidence, refresh non-interference, double-click single-flight, cooldown evidence retention, disconnect/navigation, hint coverage and zero QML warnings; `m25_ui` and `m24_1_ui` stay green; `make verify` passes.

### UI Milestone 26: Debrid Source Peer — Owner Contribution & Hash Requests
* **Goal:** Integrate Core M18's owner-account Debrid source peer into the client. The owner's client can opt in to materialise requested hashes with the owner's own provider account and hand the minted link to the local peerpolisd; users can ask a manually configured source peer for one known Tier-4 file by hash. The account key and the minted link never leave the client process except as the loopback `OpenDebridPublicStream` request the handoff already uses; the data plane is the ordinary public BitTorrent swarm.
* **Dependency:** Core M18 or newer (`peerpolis` >= 0.18.0; M18 landed at `e7be9c3`) and its five RPCs (`WatchDebridSourceFills`, `ReportDebridSourceFill`, `RequestDebridSource`, `GetDebridSourceStatus`, `GetDebridSourceInfo`) synced by the pre-commit mirror gate (the mirror tracks the sibling core, recorded in `proto/peerpolis/v1/.synced-from`). Owner contribution additionally requires a **local** peerpolisd; the requester flow works with any reachable M18+ daemon.
* **Packages:** `go/internal/daemon/` (`debrid_source.go`, `capabilities.go`, `compat.go`), `go/internal/app/` (`debrid_source.go`, `router.go`), `go/internal/resolvers/` (`debrid_source_fill.go`), `go/internal/config/settings.go`, `ui/qml/views/` (`AddonsView.qml`, `DiagnosticsView.qml`), `ui/qml/components/` (`SourcesPanel.qml`, `MenuActions.qml`, `SourcePeerDialog.qml`, `HintRegistry.qml`), `ui/cpp/core_bridge.cpp` (event-summary exclusion), tests.
* **Deliverables:**
  * **Capability gate:** `debrid_source` is probed with one unary `GetDebridSourceInfo` call; `codes.Unimplemented` means unsupported, a pre-M18 daemon renders a disabled card with the `>= 0.18.0` upgrade hint and no source sections. The daemon-role-off state (`enabled=false` on an M18 daemon) is distinct from unsupported and shows the TOML guidance.
  * **Owner contribution (actionable only after explicit consent):** a client master consent toggle plus a per-provider "serve source fills" opt-in, with verbatim consequence copy (the owner's provider account spends quota, the owner's IP and the requested hash appear in the public swarm, the client must stay running). `WatchDebridSourceFills` is hosted only while consent, a local daemon and `[source].enabled` all hold; each fill is validated, deduped, single-flighted, resolved through `InspectExternalTorrent`, minted with the existing `DebridProvider.ResolveLink`, and handed to `OpenDebridPublicStream`; failures call `ReportDebridSourceFill` with a category-only reason; revocation cancels the subscription, declines pending fills and closes started transfers with `CloseTransfer`.
  * **Owner read-only status:** `GetDebridSourceInfo` counters (active/queued fills, bytes and fills today against the daily budget, cache bytes against the cache cap, policy) with a warning at 80% of a daily budget. When the role is off, the card shows `GetStorageConfig.config_path` and the exact `[source]` TOML block; the client never writes daemon configuration.
  * **Requester flow:** a manual source-peer list (peer ID plus optional multiaddr, validated, no `UserID` input), an "Ask a Source Peer…" action on Tier-4 candidates that have a v1 info hash and file index, a polled request-status surface with the truthful lifecycle mapping (`queued`/`fetching`/`verified`/`expired`/`failed`/`cancelled`/`rejected`; `SEEDING` is never displayed because Core M18 does not emit it), and "Play when verified" through the existing Tier-4 path, enriching the magnet with the source peer's public `swarm_hints` as `x.pe`. "Stop waiting" is local only and says so: M18 has no requester cancellation RPC.
  * **Events:** `debrid.source.fill` and `debrid.source.updated` are delivered off the Qt thread through the existing C-ABI event hook with documented JSON keys; requester identifiers are excluded from logs, exported debug snapshots and the generic event-summary badge.
  * **Privacy and retention:** owner activity is memory-only and bounded (requester peer IDs dropped on completion; requester UserIDs kept at most one hour or ten completed entries for allowlist management); no request or fill history is persisted; the provider token, minted link and headers never appear in a DTO, QML property, log, clipboard payload or debug export.
* **Refusals (explicit):** no gateway role; no remote search or search routing; no credential, signed-link, tracker or group-identifier transfer; no client-side relay of provider bytes; no automatic enable of the owner role; no UI that displays a provider link, token, header or account quota; no invented RPCs. The API-gap outcome is recorded below and the missing contract items are escalated to the core repository instead of faked in the client.
* **API-gap outcome (as implemented):** `[source]` configuration is read-only/instructive (TOML + config path), because M18 exposes no config RPC; requester cancellation, request enumeration and source-peer discovery are not implemented, because M18 exposes no such RPCs; owner fills require public-swarm metadata because the fill event carries no file path, and v2-only hashes are declined because every bundled provider adapter requires a v1 hash. Two core follow-ups are recommended and not implemented client-side: resolve the fill file path daemon-side (or accept hash-verified metainfo in `InspectExternalTorrent`), and add `CancelDebridSource`/`ListDebridSourceRequests`. Both landed in Core M18.1 and are adopted by UI M26.1.
* **Verification:** hermetic Go tests (mock gRPC daemon + fake `DebridProvider`) cover capability states, fill validation/dedupe/concurrency, `OpenDebridPublicStream` field correctness, decline categories, revocation via `CloseTransfer`, requester peer validation, polling that never downgrades a verified request, redaction and settings normalization (`CGO_ENABLED=0`, `-race`, `vet`); offscreen QML tests cover owner-card and consent states, peer-list validation, request dialog and lifecycle rows, unsupported/empty/offline states, hint inventory, and the absence of tokens, links and requester identifiers; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.1: Debrid Source Completion (Core M18.1 Adoption)
* **Goal:** Consume Core M18.1 in the client so the source-peer experience becomes truly functional: owner fills use the daemon-resolved file identity instead of always inspecting the public swarm, requesters get real cancellation and a durable request list across restarts, and every cancellation outcome is reported honestly (stopped vs retained vs local-only). Dead torrents are declined with a precise metadata category rather than a misleading provider error.
* **Dependency:** Core M18.1 (`peerpolis` >= 0.20.0; landed at `5ac9986`) and its additive surface: `CancelDebridSource`, `ListDebridSourceRequests`, `DebridSourceFillEvent.{file_path,file_size,mime_type,metadata_source,files,files_truncated}`, `InspectExternalTorrentRequest.metainfo`, `GetDebridSourceStatusResponse.cancel_outcome`, and the `METAINFO_UNAVAILABLE`/`UNVERIFIED`/`INTERRUPTED`/`ALREADY_TERMINAL`/`NOT_CANCELLABLE`/`UNSUPPORTED` categories. Legacy daemons (0.18.0/0.19.0) keep the M26 fallbacks.
* **Packages:** `go/internal/daemon/` (`debrid_source.go`), `go/internal/resolvers/` (`debrid_source_fill.go`), `go/internal/app/` (`debrid_source.go`, `router.go`), `ui/qml/components/` (`SourcesPanel.qml`, `HintRegistry.qml`), `ui/tests/` (`test_m26_ui.cpp`), tests.
* **Deliverables:**
  * **Owner fill path:** `SourceFillJob` carries the event's resolved file identity and metainfo. When the daemon supplies `file_path` the worker mints the provider link directly (no `InspectExternalTorrent`); when it does not, the worker falls back to inspect (forwarding metainfo when available). A Core M18.1 `metadata_source = NONE` failure declines with `METAINFO_UNAVAILABLE` before any provider call; a legacy `UNSPECIFIED` event keeps `PROVIDER_UNAVAILABLE`.
  * **Requester cancellation:** a `debrid.source.request.cancel` command calls `CancelDebridSource(role=REQUESTER)` and projects `cancel_confirmed`, `owner_fill_may_continue`, `retention_continues`, `cancel_outcome` and `revoked_after_verified` into the request DTO. Truthful copy: stopped, retained until expiry, local-only, already terminal, or unsupported daemon. The legacy `debrid.source.request.dismiss` remains for older daemons.
  * **Durable request list:** a hydration loop calls `ListDebridSourceRequests` (requester rows for the request list, owner rows for activity) at startup and periodically, restoring the lifecycle after a client restart without client-side persistence or identities. The list is bounded; hydrated active requests resume polling, and terminal states stay truthful.
  * **Capability gating:** `debrid.source.status` exposes `requests_cancelable`, probed once through `ListDebridSourceRequests` (`Unimplemented` => false). The Sources panel shows "Cancel request" only when supported and otherwise keeps the M26 "Stop waiting" action with its explicit local-only copy.
  * **Copy and accessibility:** new category copy for metadata-unavailable, unverified and interrupted outcomes; a revoked verified request is labelled "Revoked by the source peer" instead of a silent state downgrade; the cancel action is registered in the hint inventory as a destructive control.
  * **Refusals:** no new gRPC surface beyond the mirrored Core M18.1 contract; no client-side persistence of request identities; no provider key, link, header, tracker or group identifier in any DTO, log or debug export; no automatic consent or config writes; no invented SEEDING state (the daemon still does not emit it).
* **Verification:** Hermetic Go tests with a mock gRPC daemon and fake provider cover resolved-path fills without inspect, metainfo fallback, `METAINFO_UNAVAILABLE` decline without provider calls, legacy-event fallback, cancel outcome projection, unsupported-daemon degradation, hydration of requester/owner rows after restart, revocation copy and the new error taxonomy (`CGO_ENABLED=0`, `-race`, `vet`); offscreen QML tests cover the cancel button/capability gate, truthful cancel banner and revocation state copy; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.2: Debrid Source Metainfo Acquisition
* **Goal:** Give the client a real metainfo source for metadata-dead torrents so a source-peer request can be verified and seeded offline: the user can attach a local `.torrent`, the client uses an indexer-resolved candidate `download_url` automatically when available, and the owner can point the client at a folder of hash-named `.torrent` files for fills that arrive without metadata.
* **Dependency:** Core M18.1 (`peerpolis` >= 0.20.0) metainfo surface (`RequestDebridSourceRequest.metainfo`, `InspectExternalTorrentRequest.metainfo`, `metadata_source`) — already mirrored and adopted by UI M26.1. No core change.
* **Packages:** `go/internal/resolvers/` (`torrent_download.go`, `debrid_source_fill.go`), `go/internal/app/` (`debrid_source.go`, `router.go`), `go/internal/config/settings.go`, `ui/qml/components/` (`SourcePeerDialog.qml`, `HintRegistry.qml`), `ui/qml/views/AddonsView.qml`, `ui/tests/test_m26_ui.cpp`, tests.
* **Deliverables:**
  * **Requester: user-chosen `.torrent`:** the Ask-a-Source-Peer dialog offers an optional `.torrent` file picker. The Go core reads the file locally (1 byte–2 MiB), sends the bytes in `RequestDebridSourceRequest.metainfo`, and never exposes the local path in DTOs, events, logs or debug exports. Invalid/missing/oversized files fail with an `invalid_metainfo` command error before any daemon RPC.
  * **Requester: indexer-provided metainfo:** when the request carries no user file and the candidate exposes a `download_url`, the core fetches the response as a bounded `.torrent` (existing Torznab download resolver; magnet redirects yield no bytes) and forwards the bytes. Fetch failure silently degrades to the hash-only request so live torrents keep working; the URL, response body and headers are never logged or returned.
  * **Owner: metadata folder fallback:** a new client setting `debrid_source.metainfo_dir` (optional absolute path) is used by the fill worker when an event resolves to no file path: it reads `<info_hash>.torrent` (size capped) and forwards the bytes to `InspectExternalTorrent`, letting peerpolisd verify and seed offline. The folder path stays local and is exposed only in the owner card.
  * **Honest request state:** the request DTO/status exposes `has_metainfo` so the UI copy can say whether a dead-torrent request carried metadata, and the new commands remain additive (`debrid.source.metainfo_dir.set`, `debrid.source.request.metainfo_path` field).
  * **Privacy/refusals:** no automatic metainfo upload anywhere; no provider/account URL is fetched for metainfo (only the candidate's indexer download URL already supplied by the resolver); no new dependency; no core change; no path, URL or body in DTOs, events, logs or debug exports.
* **Verification:** Hermetic Go tests cover user-file forwarding and no-path leakage, `download_url` metainfo fetch (httptest `.torrent`), magnet/HTTP failure degradation, invalid/oversized user files rejected before the daemon RPC, owner folder fallback and cap, and the `metainfo_dir` command/status; offscreen QML tests cover the dialog payload carrying `metainfo_path`, the owner folder save command and the status-driven field; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.3: Debrid Source Seeding State & Configuration Editing
* **Goal:** Adopt Core M18.2: show the truthful `SEEDING` state for retained fills (so a verified source is visibly still seeding and never downgraded by a local timeout), and let the owner edit the daemon `[source]` policy/limits from the client, with explicit restart semantics.
* **Dependency:** Core M18.2 (`peerpolis` >= 0.21.0; landed at `900a003`) and its additive surface: capability-gated wire `SEEDING`, `GetDebridSourceConfig`/`SetDebridSourceConfig`. Older daemons keep the M26/M26.1 behaviour.
* **Packages:** `go/internal/daemon/` (`debrid_source.go`), `go/internal/app/` (`debrid_source.go`, `router.go`), `ui/qml/views/AddonsView.qml`, `ui/qml/components/` (`DebridSourceConfigDialog.qml`, `SourcesPanel.qml`, `HintRegistry.qml`), `ui/tests/test_m26_ui.cpp`, tests.
* **Deliverables:**
  * **Seeding state:** `SEEDING` is treated as verified-for-copy, not terminal: the play action stays available, the request keeps polling for heartbeats/expiry, a late requester-side failure cannot downgrade it, and owner revocation after seeding is surfaced as a revocation. The sources panel copy says "Seeding the public swarm" and hides stop/cancel for that state.
  * **Configuration editing:** the owner card exposes a policy/limits dialog (enabled, policy, allowlist, max file bytes, concurrency, queue, rate limits, budgets, retention, cache, fill timeout, verification grace, history bounds). The client validates obvious ranges, calls `SetDebridSourceConfig`, projects the response's normalized config, and shows "restart peerpolisd to apply" whenever `restart_required` is true. Daemons without the RPC keep the read-only TOML guidance and hide the editor.
  * **Capability/state:** `debrid.source.status` gains `source_config`, `config_editable`, `config_restart_required` and `config_warnings`; a single `GetDebridSourceConfig` probe decides editability.
  * **Refusals:** no live reconfiguration claim; no provider/account data; the daemon remains the validator/writer of its own TOML; no new core surface beyond the mirrored M18.2 contract.
* **Verification:** Hermetic Go tests cover the SEEDING projection (play retained, failure ignored, revocation surfaced) and the config command (probe, validation before RPC, normalized response, restart flag); offscreen QML tests cover the seeding row copy/play gating and the config dialog save path plus restart notice; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.4: Signed Source-Peer Discovery
* **Goal:** Adopt Core M18.3: let the owner opt in to global signed discovery (or stay off), list verified discovered source peers, trust them into the manual peer list, and create/import out-of-band signed grants — without ever enabling remote content search or automatic requests.
* **Dependency:** Core M18.3 (`peerpolis` >= 0.22.0; landed at `ff915aa`) and its `Get/SetDebridSourceDiscoveryConfig`, `ListDiscoveredSourcePeers`, `CreateSourcePeerGrant`/`ImportSourcePeerGrant` RPCs plus the `[source] discover_global`/`advertise_global` fields. Older daemons hide the whole section.
* **Packages:** `go/internal/daemon/` (`debrid_source.go`), `go/internal/app/` (`debrid_source.go`, `router.go`), `ui/qml/views/AddonsView.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/test_m26_ui.cpp`, tests.
* **Deliverables:**
  * **Discovery consent:** two explicit switches (find globally / advertise this peer) default off, disabled until the daemon reports `discovery_editable`, with the daemon's exposure warnings shown verbatim. Advertising is disabled unless the source role itself is enabled.
  * **Verified peer list:** the owner card lists verified, unexpired discovered peers (UserID/peer ID, scope) and a "Trust" action that adds the peer to the existing manual source-peer list (no automatic requests; allowlist/budget unchanged).
  * **Signed grants:** "Create grant" produces a signed out-of-band grant (copyable), and an import field verifies/imports a pasted grant through the daemon, surfacing invalid/expired grants as a truthful error.
  * **State:** `debrid.source.status` gains `discover_global`, `advertise_global`, `discovery_editable`, `discovery_warnings` and `discovered_peers`.
  * **Refusals:** no remote search, no automatic requests, no provider/account data in any advertisement or DTO; daemons < 0.22.0 keep discovery hidden.
* **Verification:** Hermetic Go tests cover the discovery status projection, the set command (warning/restart-free), grant create/import validation and the trust action using the existing manual list; offscreen QML tests cover the switches, grant create/copy/import and the Trust action; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.5: Group-Scoped Source-Peer Discovery
* **Goal:** Adopt Core M18.4: let the owner enable signed discovery inside specific groups, where the topic is derived from the group secret so only members can see the advertisements, without exposing the role or group membership on the public topic.
* **Dependency:** Core M18.4 (`peerpolis` >= 0.23.0; landed at `fb4b0b7`) with `discovery_groups`/`advertise_groups` and the `GROUP` advertisement scope. Older daemons hide the fields.
* **Packages:** `go/internal/daemon/` (`debrid_source.go`), `go/internal/app/` (`debrid_source.go`), `ui/qml/views/AddonsView.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/test_m26_ui.cpp`, tests.
* **Deliverables:**
  * Group discovery configuration in the owner card: comma-separated `discovery_groups` and `advertise_groups` fields with a Save action through `debrid.source.discovery.set`, applied live and persisted by peerpolisd.
  * Status projection includes `discovery_groups`/`advertise_groups`; the verified discovered list already renders the `group_id` for group-scoped entries, so the existing Trust action works unchanged.
  * Copy clarifies that only joined groups with key material are used and that no group membership or role is exposed publicly by this scope.
  * Refusals: no per-group automatic requests, no group secrets ever leave the daemon, and daemons without M18.4 hide the fields.
* **Verification:** Hermetic Go tests keep covering the discovery set/status contract with group arrays; offscreen QML tests cover parsing and sending both group lists plus the existing trust/grant flows; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.6: Group Discovery Selector
* **Goal:** Replace the comma-separated group-ID fields of source-peer discovery with a selector of joined groups and per-group Discover/Announce toggles, so the user never copies a group ID from the Groups screen.
* **Dependency:** Core M18.4 (`peerpolis` >= 0.23.0; landed at core `fb4b0b7`) only; no new core RPC and no core change. Daemons that expose Core M18.3 discovery but report a version below 0.23.0 keep the global switches and show an upgrade notice instead of the selector; the legacy comma fields are removed, never shown as a fallback.
* **Packages:** `go/internal/app/debrid_source.go`, `go/internal/app/debrid_source_discovery_groups.go`, `go/internal/app/router.go`, `go/internal/daemon/compat.go`, `ui/qml/views/AddonsView.qml`, `ui/qml/components/GroupDiscoveryDialog.qml`, `ui/qml/components/HintRegistry.qml`, `ui/qml/Main.qml`, `CMakeLists.txt`, `ui/tests/test_m26_ui.cpp`, `go/internal/app/m26_source_manager_test.go`, tests.
* **Deliverables:**
  * A Go projection (`debrid.source.discovery.groups`) over `groups.list` + `GetDebridSourceDiscoveryConfig`: one row per joined group with name, tier label, member/active counts, eligibility reason and current Discover/Announce flags, plus stale saved-ID rows, per-list counts, a 32-group cap and group-specific warnings.
  * Eligibility: dyadic and private groups are selectable; personal (Tier 0) and public groups are shown disabled with an explanation; unknown tiers are disabled. Ordering is stable: eligible groups by tier rank then name, ineligible after, stale IDs by ID.
  * A searchable modal with one row per group and two toggles, per-column select-all/clear (capped at 32), selected counts, an empty state that links to Groups, and explicit stale-ID removal (never silently dropped).
  * Full-state writes: every `debrid.source.discovery.set` carries both global flags and both arrays; omitted arrays preserve the current lists; more than 32 per list is rejected before the daemon call; unknown IDs pass through until the user removes them.
  * Write-authority fixes: `debrid.source.config.set` preserves the live discovery fields; a discovery save while a `[source]` policy change is pending restart re-applies that pending change; `debrid.source.status` refreshes the discovery cache after saves, exposes `discovery_loaded`/`group_discovery_supported` and keeps the last known selection read-only while the daemon is offline.
  * Copy that explains global (public topic) vs group-scoped (member-only topic) discovery, that the two are independent, and that Announce also joins the topic.
* **Refusals:** no free-text group IDs, no new core RPC/field/proto change, no automatic content requests, no group secret or membership in any DTO/log/UI, no silent clearing or reordering of saved groups, no selector on daemons older than 0.23.0, and no automatic migration step (the legacy comma string was only a rendering).
* **Verification:** failing-first Go regressions for global-toggle preservation, config-set preservation, pending-config re-apply and cache refresh; hermetic Go tests for projection eligibility/ordering/stale rows/counts, dedupe, oversize rejection, version gate and offline/unsupported states; offscreen QML state matrix and no-ID-typing source scan; updated M24.1 hint inventory; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.6.1: Group Discovery Channel State
* **Goal:** Consume Core M18.4.2's per-group discovery channel state so the group discovery selector shows runtime truth (active / listening / inactive / not joined / no key material / topic or group state unavailable) and the last publish, instead of promising eligibility by tier alone.
* **Dependency:** Core M18.4.2 (`peerpolis` >= 0.30.0; landed at core `187d5d4`) with the additive `DebridSourceGroupChannel` fields on both discovery config responses; the mirrored proto/pin is synced by the existing pre-commit gate (no new RPC). Daemons older than 0.30.0 keep the selector and static eligibility with an explicit "runtime state unavailable" notice; no state is inferred.
* **Packages:** `go/internal/daemon/compat.go`, `go/internal/app/debrid_source.go`, `go/internal/app/debrid_source_discovery_groups.go`, `ui/qml/components/GroupDiscoveryDialog.qml`, `ui/qml/views/AddonsView.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/test_m26_ui.cpp`, `go/internal/app/m26_source_manager_test.go`, tests.
* **Deliverables:**
  * Channel projection: `debrid.source.discovery.groups`, `debrid.source.discovery.set` and `debrid.source.status` carry `group_channels[]` with the proto-stable state/reason tokens, topic flags, advertising and `last_publish_ms`, joined per row and stale row in Go; a `channels_supported` version gate (0.30.0), checked-at timestamp and offline-stale marker.
  * Per-row runtime badge and detail with exact copy for Active, Listening, Inactive, Not joined, No key material, Topic unavailable, Group state unavailable, Not selected, State unavailable and Unknown state; last-publish relative copy with no countdown; no client-invented state and never Active without a daemon token.
  * Runtime summary with counts, checked-at time, explicit Refresh and Open Groups actions; the save response carries the refreshed projection so badges update without a second fetch; no polling or timers.
  * Explicit next steps for non-activatable selections: remove actions for stale and legacy-selected ineligible IDs, warnings, and save-with-warning (no hard block).
* **Refusals:** no new core RPC or core change, no derived topic name or group secret in DTO/log/UI, no client-invented runtime state, no polling loop, no silent removal of saved IDs, no per-group runtime displayed from cache while offline, no selector claims on daemons older than 0.30.0.
* **Verification:** failing-first Go tests for channel projection and fallback; hermetic tests for every token, stale rows, missing channels, counts/warnings, version gates, set-response projection, cache/status; offscreen QML badge matrix, time formatting, save-refresh, refresh-preserves-staged, legacy removal, Open Groups, fallback, offline stale and accessibility; updated M24.1 hint inventory; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 26.6.2: Version-Gate Pending `[source]` Re-Apply
* **Goal:** Avoid redundant double writes (`SetDebridSourceConfig` after `SetDebridSourceDiscoveryConfig`) on `peerpolisd >= 0.29.0` (Core M18.4.1 made `SetDebridSourceDiscoveryConfig` patch only the four discovery keys of `[source]`), while retaining the M26.6 pending-policy re-apply workaround strictly for daemons `< 0.29.0` or unknown/unparseable versions.
* **Dependency:** Core M18.4.1 (`peerpolis` >= 0.29.0; landed at core `59a508d`); no core or proto change and no QML/C++ change.
* **Packages:** `go/internal/daemon/compat.go`, `go/internal/daemon/compat_test.go`, `go/internal/app/debrid_source.go`, `go/internal/app/m26_6_2_reapply_gate_test.go`.
* **Deliverables:**
  * `daemon.DiscoverySavePreservesPendingSourceConfig(raw)` gated at `0.29.0` (returns `supported=true, known=true` for `>= 0.29.0` including `+dev`, `false, true` for `< 0.29.0`, and `false, false` for unparseable/empty versions).
  * `handleDebridSourceDiscoverySet` calls `reapplyPendingSourceConfig` only when `!known || !preserves`; on `>= 0.29.0` daemons, only `SetDebridSourceDiscoveryConfig` is called and `pendingSourceConfig` / `config_restart_required = true` remain preserved until daemon restart.
* **Refusals:** no changes to `../peerpolis/`, `proto/peerpolis/v1/`, `ui/qml/`, or `ui/cpp/`, and no change to `< 0.29.0` re-apply semantics.
* **Verification:** table-driven `compat_test.go` cases and failing-first app regression tests across `< 0.29.0`, unknown, and `>= 0.29.0` daemon versions; `make verify`, `make proto-check`, `make version-check`, and `make release-check` pass.

### UI Milestone 26.7: Metainfo by Info-Hash for Fills
* **Goal:** Resolve hash-verified metainfo for a source request or fill when the candidate carries no `download_url` and the user supplies no `.torrent`, from a client-local hash-keyed metainfo cache, the configured metadata folder, and — when the user enables it — the configured Torznab indexers, always verifying the bytes against the requested info hash. A dead torrent with no source is still declined honestly with `METAINFO_UNAVAILABLE`.
* **Dependency:** Core M18.1 (`peerpolis` >= 0.20.0) only; **no core RPC/field change**. Local-only behaviour when the toggle is off or no Torznab indexer is configured.
* **Packages:** `go/internal/resolvers/{torrent_download.go,torznab.go,debrid_source_fill.go,metainfo_lookup.go,metainfo_cache.go}`, `go/internal/app/{debrid_source.go,router.go}`, `go/internal/config/settings.go`, `ui/qml/{views/AddonsView.qml,components/SourcePeerDialog.qml,components/HintRegistry.qml}`, `ui/tests/test_m26_ui.cpp`, tests.
* **Deliverables:** requester pre-flight (user `.torrent` → local folder → cache → existing `download_url` → bounded indexer lookup → hash-only) and owner fill chain (event metainfo → folder → cache → existing swarm inspect → indexer lookup → re-inspect), client-side parse/hash verification (v1/v2/hybrid, 2 MiB cap), auto-populated content-addressed cache (64 MiB / 1024 entries, LRU, no TTL), Torznab hash probe with 2-provider/2-query caps, 10/15 s budgets, 2 s/provider and 20 req/min limits, negative cache, per-hash single-flight, a default-on switch with privacy copy, and a closed local audit taxonomy whose only requester-visible category is `METAINFO_UNAVAILABLE`.
* **Refusals:** no bundled tracker/indexer domains, no remote peer search, no title/artist content search from the UI, no unverified bytes, no new dependency, no core change, no path/URL/token/release title in DTOs, events, logs or debug exports.
* **Verification:** hermetic `httptest` Torznab fixtures and in-process `.torrent` fixtures for match/mismatch/rate-limit/no-match/cache/single-flight; offscreen QML toggle and copy tests; zero live calls; `make verify`, `make proto-check`, `make version-check` and `make release-check` pass.

### UI Milestone 27: Unified Library Storage & Offline Migration
* **Goal:** The client stops owning a second copy of downloaded audio. It pins content in the daemon's unified library, shows canonical artist/album paths, distinguishes deliberate downloads from cache/prefetch, migrates the legacy flat `offline/` directory, and never creates a duplicate file for content the daemon already holds.
* **Dependency:** Core M19 RPCs synced via the pre-commit mirror gate. Co-located daemon only; a remote-daemon mirror keeps the same relative layout and is an explicit follow-up, not part of this milestone.
* **Packages:** `go/internal/library/migrations/014_library_unification.sql`, `go/internal/library/` (`offline.go`, `offline_pin_service.go`, `downloads_store.go`, `album_cache.go`), `go/internal/daemon/library.go`, `go/internal/app/` (`offline*.go`, `downloads.go`, `album_sources.go`, `library_storage.go`), `go/internal/config/`, `ui/qml/views/` (`LibraryView.qml`, `DownloadsView.qml`, `SettingsView.qml`, `AlbumView.qml`), `ui/qml/components/`, tests.
* **Deliverables:**
  * **Pin-through-daemon:** `offline.pin`, album auto-cache, and prefetch resolve to daemon library pins and use the returned canonical path for playback and local-file detection; no client-side copy on a co-located daemon.
  * **Pin kinds & truthful UI:** `deliberate`, `auto_cache`, and `prefetch` are surfaced with badges and filters in `DownloadsView`/`LibraryView`; "Show in file manager" and copy-path target the canonical library path through the existing redaction path.
  * **Legacy migration:** detect flat `offline/*` files, match them to pins, send a legacy-import manifest to the daemon, verify the resulting canonical item, and delete the local duplicate only after confirmation; idempotent, resumable, and reported in Settings until complete. `offline_dir` becomes a read-only legacy setting.
  * **Daemon library settings:** display the library root, free space, and item / duplicate-prevented counters from `GetLibraryConfig` and `GetLibraryStats`; directory changes go through the daemon RPC with a restart notice.
  * **Moved/missing items:** surface the daemon `missing` state with "Locate inside library" (triggers `ScanLibraryRoot`) and "Download again"; never silently re-download when a recoverable copy exists.
* **Verification:** Hermetic Go tests with a mock gRPC daemon for pin resolution, no-local-copy behaviour, legacy import ordering and idempotency, missing-state actions, and pin-kind filtering (`CGO_ENABLED=0`, `-race`); offscreen QML tests for badges, canonical paths, migration banner, and zero QML errors; `make verify` passes.

### UI Milestone 27.1: Library Follow-ups (Missing Wiring & Legacy Cleanup)
* **Goal:** Close two M27 loose ends: AlbumView's missing banner must reflect the daemon-observed state of deliberate pins, and the legacy `offline_dir` must be finalized after migration.
* **Packages:** `ui/qml/Main.qml`, `ui/qml/views/AlbumView.qml`, `ui/qml/views/SettingsView.qml`, `ui/qml/components/OfflineDirCard.qml`, `go/internal/app/` (`discovery.go`, `downloads.go`, `offline_pin_service.go`, `library_storage.go`, `offline_dir.go`, new missing/legacy-root files), `go/internal/library` (pin gates, new legacy-root helper), `go/internal/config/paths.go`, tests.
* **Deliverable:** `offline.list` gains a Go-computed `missing_pinned` projection (`count`/`keys`/`scopes`) over deliberate pins whose canonical `library_state` was observed `missing`; `Main.qml` feeds `libraryMissing`/`missingPinnedCount`/`missingPinnedKeys` to `AlbumView`, which offers "Locate in library" (`library.scan`) and "Download again" (explicit `offline.pin` that re-pins only missing items). A `library.scan` completion re-observes pin health so the banner clears after reattaching, and no cache/prefetch or unobserved pin ever shows a missing state. After migration has no pending work and the folder is provably empty, the legacy root can be retired through an explicit confirmed `library.removeLegacyRoot` client command that removes only an empty tree (no files, symlinks, hidden or special entries; empty directories only), refuses non-empty folders, symlinked roots and paths that overlap the peerpolisd library/storage, and is idempotent. Removal is never automatic; the legacy root is no longer pre-created at startup.
* **Verification:** failing-first Go tests for projection, refresh, re-pin, retry and removal guards; failing-first offscreen QML tests for banner population/clearing and Settings retirement states; zero QML warnings; `make verify` passes.

### UI Milestone 27.2: Remote-Daemon Library Mirror
* **Goal:** Make the unified library usable when `peerpolisd` runs on another machine, without reintroducing the flat duplicate directory.
* **Packages:** `go/internal/library/mirror*.go`, `go/internal/daemon/`, `go/internal/app/`, `ui/qml/views/{LibraryView,DownloadsView,SettingsView}.qml`, new migration, tests.
* **Deliverable:** a mirror root setting with the same relative `Artist/Album/Track` layout, content-id reconciliation, bounded eviction, one copy per machine, and offline playback from the mirror; the co-located path is unchanged.
* **Verification:** hermetic tests for reconciliation, eviction and dedupe; offscreen QML states; `make verify` passes.

### UI Milestone 28: Internet Archive Audio Experience (Core-First)
* **Goal:** Add an opt-in **audio** Internet Archive experience to the client while keeping every archive.org provider, HTTP/torrent/ZIP transport, library ingestion and seeding decision in **Core M20/M20.1** (peerpolisd ≥ 0.24.0). The client renders core state and owns only audio-specific presentation/mapping; it contains no archive network client, limiter, cache, ZIP extractor, download engine, archive schema or archive seeding code.
* **Dependency:** Core M20 (0.24.0) + M20.1 (0.25.0), mirrored proto. The client gates on the Core M20 `GetArchiveConfig` capability probe and shows upgrade copy below 0.24.0.
* **Packages:** `pkg/protocol/v1` (mirrored generated stubs), `go/internal/daemon/archive.go` (typed RPC facade + capability), `go/internal/app/archive.go` (UI proxy commands), `go/internal/app/downloads.go` (archive job projection), `ui/qml/components/ArchiveDialog.qml`, `ui/qml/views/AddonsView.qml`, `ui/qml/views/DownloadsView.qml`, tests.
* **Deliverables:**
  * **Opt-in Addons card:** Internet Archive card with capability/version gating, etiquette/licence/seeding disclosure and a button opening the archive dialog. Core `[archive]` settings stay core-owned; the client does not duplicate them.
  * **Archive discovery and item dialog:** search archive.org through `SearchArchive`, inspect `GetArchiveItem` files/formats/sizes, and render the core `PlanArchiveItem` transport options (torrent default, HTTP per-file/ZIP fallback, seedable/estimated bytes/reason). Restricted/private/dark items are shown unavailable.
  * **Download UX:** start core archive jobs with deliberate or auto_cache pins, transport override and seeding opt-in; project `ListArchiveJobs` into the existing Downloads multi-source rows with `archive:<job_id>` ids and route cancel/retry/remove to the core. The client stores no archive job/session schema.
  * **Playback:** per-file Play calls the core `OpenArchiveStream` and plays the returned loopback `http://` URL through the existing `audioController.applyResolvedStream` path; the client never receives a direct upstream archive URL. Offline and core-unavailable states fail closed.
  * **Library/seeding truth:** imported files live in the daemon unified library with `origin=archive_org`; files not present in the item's `.torrent` are reported not seedable. No client offline pin/copy is created for archive content.
* **Verification:** Hermetic Go tests with a mock gRPC daemon for archive capability gating, search/item/plan/download/jobs/config proxy commands, downloads projection and action routing; offscreen QML load/build of the archive dialog and Addons card with zero QML errors; no live archive.org calls; `make verify` passes.

### UI Milestone 28.1: Internet Archive Search, Resolver & Auto-Cache Refinements
* **Goal:** Close the UX gaps left by M28: a dedicated archive results section in Search, archive playback through the resolver/album-source pipeline with prefetch guardrails, and a user prompt when an auto-cache download exceeds the core prompt threshold.
* **Dependency:** Core M20.2 (0.26.0) mirrored proto; existing M28 core-first architecture remains (no client archive network engine).
* **Packages:** `ui/qml/components/ArchiveSearchSection.qml`, `ui/qml/views/SearchView.qml`, `ui/qml/components/ArchiveDialog.qml`, `go/internal/resolvers/archive.go`, `go/internal/resolvers/resolver.go`, `go/internal/resolvers/archive_test.go`, `go/internal/resolvers/album_sources.go`, `go/internal/resolvers/prefetch.go`, tests.
* **Deliverables:**
  * **Search section:** a separate, opt-in Internet Archive strip inside Search that loads `SearchArchive` results only when the user asks, never merges into `catalog.search`/All/counts/Home, and opens the existing archive item dialog.
  * **Resolver playback:** `ArchiveResolver` (ExternalResolver, provider `archive_org`, delivery `archive`) queries the core search/item APIs, maps audio files to the requested track by tags/filename/duration, and returns candidates with archive identifier/file/transport/seedability but no upstream URL. `openSingleCandidate` opens Core `OpenArchiveStream` and accepts only the loopback HTTP URL; offline/unsupported states fail closed.
  * **Album sources:** archive candidates participate in the external album-source grouping with `ArchiveIdentifier`, `Delivery=archive` and `Downloadable=true` when the daemon archive provider is available.
  * **Prefetch guardrail:** archive candidates are never opened by background prefetch by default; they remain resolve-only until the user plays them.
  * **Auto-cache prompt:** the archive dialog reads `auto_cache_prompt_over_bytes` from `GetArchiveConfig` and asks for confirmation before starting an auto-cache job whose selected estimate exceeds it; cancel keeps deliberate download available.
* **Verification:** Go resolver tests for archive mapping and loopback open; client Go suite; offscreen QML build and full UI test suite (Search section does not regress M18 keyboard/grid tests); no live archive.org calls; `make verify` passes.

### UI Milestone 28.2: Archive Resolver Registration Timing
* **Goal:** Ensure the M28.1 `ArchiveResolver` is actually available in normal startup. `NewStreamResolver` runs before the asynchronous daemon capability probe completes, so registration must not depend on `SupportsArchive()` at construction time.
* **Deliverable:** `NewStreamResolver` registers the archive resolver whenever the daemon client implements the archive bridge; the resolver re-checks `SupportsArchive()` on every search/open so older daemons fail closed with canonical unsupported copy. Regression test proves registration happens before the capability probe.
* **Verification:** resolver unit test, full client Go/UI suites and `make verify` pass.

### UI Milestone 28.3: Archive Opt-In Enablement & Disabled-State UX
* **Goal:** Make the archive.org feature discoverable before it is enabled and stop treating the core's opt-in `[archive] enabled=false` default as a provider failure in Sources / Album Sources.
* **Deliverable:** Addons gains an Internet Archive enable switch bound to the full core `[archive]` config through `archive.config.set` (preserving every other core-owned field). The archive Search section and item dialog read `GetArchiveConfig`/`archive.status`, show "enable in Addons" or capability/upgrade copy, and do not issue archive search/download RPCs while disabled. `ArchiveResolver` treats `FailedPrecondition` (provider disabled) as an empty result rather than a provider error, so no "Provider request failed" notice appears until the user opts in.
* **Verification:** Resolver test for the disabled/silent path; all client Go tests; offscreen QML build and 28 UI tests; `make verify` passes.

### UI Milestone 28.4: Archive Capability Exposure & Album-First Search
* **Goal:** Fix why some archive.org albums never appear in Sources/Album Sources: the bridge's closed capability list hid `archive` (so the Addons card looked unsupported while the core config was enabled), and the resolver searched raw `artist + track title`, which misses items whose archive metadata differs.
* **Deliverable:** add `library` and `archive` to the C++ `daemonCapabilities` feature set; resolve archive items with fielded album-first queries (`title:"<album>" AND mediatype:audio`, plus artist+album and track-title fallbacks), deduplicate items across queries, and keep candidates mapped by track tags/filename/duration. The existing core `SearchArchive`/`GetArchiveItem` APIs are unchanged.
* **Verification:** resolver query-generation tests; client Go build/tests; offscreen QML/C++ build and UI tests; manual core provider checks for the reported items (`Hisscivilization`, `Plastic Soda`, `Kid A`) confirming item retrieval and torrent/HTTP plan; `make verify` passes.

### UI Milestone 29: Daily-Driver Correctness Batch
* **Goal:** Fix three small but visible correctness defects: a fully buffered or locally available track must show the local-available icon; external search addons must be consulted automatically on play; the white focus border must appear for keyboard/gamepad focus only.
* **Packages:** `go/internal/app/` (`availability.go`, `router.go`, `playback_registry.go`), `go/internal/resolvers/` (`resolver.go`, `types.go`), `ui/cpp/` (`audio_controller.*`, `input_modality.*`), `ui/qml/Main.qml`, `ui/qml/components/TrackRow.qml`, `ui/qml/components/FocusRing.qml`, `ui/qml/components/FocusIndicator.qml`, `ui/qml/views/` (`AlbumView.qml`, `ArtistView.qml`, `LibraryView.qml`, `SearchView.qml`, `SettingsView.qml`), tests.
* **Deliverable:** availability derived from local/library/buffer state (100% buffered ⇒ available) with a distinct evictable-cache state that is never labelled as a downloaded copy; auto external resolution on play when the fallback mode is `auto` (weak local candidates and playback failure included, bounded and deduplicated against prefetch); focus ring suppressed for pointer/touch input while preserved for keyboard, gamepad and TV navigation, with the window-root ring removed.
* **Verification:** Go tests for availability and auto-resolution; offscreen QML tests for the icon and the focus ring; `make verify` passes.

### UI Milestone 30: Search History
* **Goal:** Remember recent catalog searches with one-click replay and explicit clearing, without syncing them off-device or adding any network traffic.
* **Dependency:** none (client-only; no core RPC/proto/daemon change). `golang.org/x/text` is already a direct dependency.
* **Packages:** `go/internal/library/migrations/015_search_history.sql`, `go/internal/library/search_history.go`, `go/internal/app/search_history.go`, `go/internal/app/router.go`, `go/internal/config/settings.go`, `go/internal/debuglog/redact.go`, `go/internal/debuglog/manager.go`, `ui/qml/views/SearchView.qml`, `ui/qml/Main.qml`, `ui/qml/components/TopBar.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/test_m30_ui.cpp`, tests.
* **Deliverables:**
  * **Commit point:** records only an explicit submit (Enter), a primary result activation (open artist/album, play track/album, start radio) and a history replay; typing/debounce, filter chips, programmatic route restores and archive searches never record.
  * **Storage:** a `search_history` table in the existing client SQLite DB with a normalized dedupe key (NFKC + case fold + diacritic removal + whitespace collapse), the latest display text and a monotonic recency counter; hard cap 20 with LRU eviction; no timestamps, counts, filters or results; one-character/symbol queries (`@`, `a`, `!!!`) are valid.
  * **Commands:** `search.history.list|record|remove|clear|setEnabled`, client-local and validated; `clear` is a real `DELETE`; `remove` is idempotent; disabling the "Remember recent searches" switch (default on) persists the setting and deletes stored rows; a delete-generation token prevents an in-flight record from resurrecting a cleared/removed query.
  * **UI:** the empty-query Search panel shows "Recent searches" with ordered rows, click-to-replay (filter reset to `All`), per-row remove, a confirmed "Clear all" with the shared `OverlayPanel` shell, empty/disabled/loading/unavailable states, a local-only privacy note, and keyboard/accessibility coverage registered in the hint inventory.
  * **Privacy:** no daemon/peer/provider traffic, no telemetry, no query logging; `search.history.*` and `catalog.search` debug payloads are fully redacted from the RPC ring buffer and diagnostic export; the stored table contains no wall-clock timestamps or device/user identifiers.
* **Refusals:** no daemon RPC or proto change, no cross-device or group sync, no history for the archive search box, no autocomplete/suggestion engine, no wall-clock timestamps or popularity counts, no QML-side normalization/dedupe/capping, no soft-delete ("clear" deletes rows), no rewrite of shipped migrations.
* **Verification:** failing-first store tests (normalization/dedupe, one-character queries, cap/eviction, ordering, remove, clear, delete-generation); command tests with the daemon disabled (local-only, validation, disabled setting, purge); debug-redaction tests (ring/export/disk); offscreen QML matrix for empty/populated/removed/cleared/disabled/unavailable/offline states, the Enter-vs-debounce commit point, and zero non-local commands; `m24_1_ui` hint inventory green; `make verify` passes.

### UI Milestone 28.5: Archive False-Positive Rejection
* **Goal:** Stop archive.org same-name false positives (for example a *Deep Cuts* album by another artist) from being offered as the requested album/track. The resolver must treat album-name agreement as recall only, and admit a file only after strong local evidence.
* **Deliverable:** the archive matcher now requires a real title/filename token match, rejects a known artist mismatch (except `Various Artists`/compilation filenames carrying the track artist), and rejects duration deltas beyond ±10 s or 5% (max 15 s) when both sides are known. Album match is only a score boost. Album Sources queries all representative tracks for the archive provider, so a source needs multiple matched tracks rather than one loose match.
* **Verification:** regression tests for the *Deep Cuts* same-name/wrong-artist case, duration mismatch, and a legitimate `Various Artists` compilation; resolver/album-source/client suites and `make verify` pass.

### UI Milestone 31: Library "All" Tab & Liked Songs Rendering
* **Goal:** Make "Your Library" default to an "All" view that shows Liked Songs, Playlists, Saved Albums and Followed Artists at once, each in its own container, and fix the liked-songs list where rows render without any track information (including the title).
* **Packages:** `ui/qml/views/LibraryView.qml`, shared shelf/card components, `go/internal/app/` library commands, tests.
* **Deliverables:** default "All" filter with per-section containers, counts and empty states; optional per-section collapse; liked-songs rows populated with title, artist, album, duration, artwork and the existing now-playing/availability states; consistent ordering and limits; offline/daemon-disconnected behavior; hints and accessible names for the new filter and rows.
* **Verification:** Go tests for the library payloads (sections, ordering, empty), QML offscreen tests for the All tab and a populated liked-songs row, zero QML errors; `make verify` passes.

### UI Milestone 32: Debrid Remote Cache & Album Content Mapping
* **Goal:** Add an opt-in Debrid option that asks the provider to cache, server-side, content downloaded locally from a torrent that was not cached (improving availability and sometimes download speed), and persist the album↔Debrid content mapping so a cached Debrid source can be reused to play a specific album track.
* **Dependency:** Builds on UI M19 (cloud jobs) and UI M11/M20 (Debrid resolver, downloads manager). Adds client migration `016_debrid_content_map.sql`; renumber during the landing rebase if a parallel milestone claims 016 first.
* **Packages:** `go/internal/library/migrations/016_debrid_content_map.sql`, `go/internal/library/debrid_content_store.go`, `go/internal/resolvers/debrid.go`, `go/internal/resolvers/debrid_cloud_manager.go`, `go/internal/app/offline_pin_service.go`, `go/internal/app/debrid_mapping.go`, `go/internal/app/debrid_warm.go`, `go/internal/app/debrid_sources.go`, `go/internal/app/album_sources.go`, `go/internal/app/downloads.go`, `go/internal/app/debrid_cloud.go`, `go/internal/config/settings.go`, `ui/qml/components/DebridCloudSettings.qml`, `ui/qml/views/DownloadsView.qml`, tests.
* **Deliverables:**
  * **Trigger:** the terminal success (`completed`/`partial`, at least one pinned track) of a user-initiated download whose source candidates are public external torrents. `finalizeDownloadSession` records the mapping in SQLite with no network call and enqueues the decision; the warm switch (`cache_downloaded_torrents`, default off) plus the explicit per-provider `cache_provider_ids` allow-list are re-checked when the coordinator runs.
  * **Availability and queue:** one instant-cache probe per allow-listed provider in priority order; a cached answer records state `cached` and creates no job; otherwise a deduplicated `local_warm` job is submitted with `auto_download_after_cache=false`, file scope narrowed to the downloaded track files, `origin=local_warm`, at most one automatic job in flight per provider and a bounded six-per-hour automatic budget. User-origin jobs always claim provider slots first, and automatic paths never recreate a canceled/errored job.
  * **Mapping:** `debrid_content_map` (unique per provider + v1 info hash + album key; album MBID/title/artist/release, provider torrent id, job link, state, attempts, timestamps) and `debrid_content_files` (track key, recording identity, torrent file index, torrent-relative path, size). States `mapped`, `pending`, `submitted`, `cached`, `failed`, `stale`, `canceled`; cached rows are offered for six hours. No tokens, signed links, URLs, headers, magnets, trackers or local filesystem paths.
  * **Reuse:** Album Sources injects a synthetic cached Debrid source (per-track file indexes) when the scan no longer finds the torrent, annotating existing sources with `debrid_mapping_id`/`debrid_mapping_state` instead of duplicating them; playback resolves the stored track→file hint without re-inspecting, falls back to inspect+match on a size mismatch, and demotes the mapping to `stale` on a provider availability miss. A per-download **Cache on Debrid** action reuses `debrid.cloud.submit` with only a `mapping_id`.
  * **Telemetry:** `debrid.stats` exposes aggregate mapping counts (rows/cached/pending/failed/stale/files) only, plus the mapping state on completed download rows for the Downloads manager.
* **Verification:** hermetic provider fixtures for cached/uncached/auth/rate-limited; tests for default-off sending nothing, already-cached skipping submission, repeated-download dedupe, forced `auto_download_after_cache=false`, user-origin claim priority, bounded attempts, secret-free mapping rows, mapping-backed Album Sources with TTL expiry, downloads-row action/status, migration 016, and offscreen QML consent/action/status states; client Go tests and `make verify` pass.

### UI Milestone 33: Debrid-Aware Album Sources
* **Goal:** Replace the static "Debrid: not checked" label with the real per-source availability of the album's release, checked asynchronously after the list renders (checking → cached / not cached), and allow downloading the album through Debrid.
* **Dependency:** UI M32 (mapping), UI M35 (loading model), UI M19 (cloud jobs).
* **Packages:** `ui/qml/components/AlbumSourcesDialog.qml`, `ui/qml/components/HintRegistry.qml`, `go/internal/app/album_sources.go`, `go/internal/app/album_sources_debrid.go`, `go/internal/resolvers/debrid.go`, `go/internal/resolvers/album_sources.go`, tests.
* **Deliverables:**
  * **Async check:** a post-render `album.sources.progress` `phase:"debrid"` job keyed by the existing `client_token`, started only after the final rows are returned; one batch per provider in priority order, deduped v1 hashes, 2 s/provider and 6 s/job, cancelled by `album.sources.cancel`; no new RPC.
  * **States:** `checking` (initial) → `cached` / `not_cached` / `unknown` / `rate_limited`; `unavailable` for no provider, unsupported provider, disabled Debrid or a v2-only hash; a timeout is `unknown`, never `not_cached`; `not_cached` requires every configured provider to answer negative.
  * **Mapping-first:** a fresh (≤ 6 h) M32 `cached` mapping renders `cached` with mapping provenance and skips the provider call; a definitive negative demotes the mapping to `stale`; absent/old mappings fall back to the check.
  * **Download via Debrid:** a cached row downloads through Debrid delivery (`offline.pin` unchanged); a `not_cached` row offers "Cache on Debrid & Download" with an explicit confirmation (provider, matched tracks, release size, cache slots and whether auto-download is enabled); the submit reuses `debrid.cloud.submit` with the global `auto_download_after_cache` policy, never overrides it, and the dialog stays open showing `caching`.
  * **Copy/degradation:** no "Debrid: not checked" anywhere; explicit copy for every state and reason; rows are never disabled by an unproven negative.
* **Verification:** failing-first Go test (rows render `checking`, the terminal state arrives on the `debrid` phase), timeout→`unknown`, mapping short-circuit, provider priority, cancellation, download confirmation; QML offscreen matrix for every state plus the confirmation sheet; `m24_1_ui` hint inventory green; zero QML errors; `make verify` passes.

### UI Milestone 34: Source Ordering Configuration
* **Goal:** Make the ordering of sources for albums and tracks intentional and configurable (for example Internet Archive first, then Debrid-cached sources, then the rest) instead of an incidental result of resolver concatenation.
* **Dependency:** UI M33 (availability states) and the archive provider (M28).
* **Packages:** resolver ranking (`go/internal/resolvers/`), settings, `SourcesPanel.qml`, `AlbumSourcesDialog.qml`, tests.
* **Deliverables:** a deterministic ranking key (tier → availability → quality profile → seeders → provider priority), user-configurable source-kind order persisted in settings, a visible explanation of the active order, and stable tie-breaking.
* **Verification:** table-driven ranking tests, settings round-trip, QML tests proving the configured order renders; `make verify` passes.

### UI Milestone 35: Sources Responsiveness & Interaction
* **Goal:** Present source results progressively and keep already-rendered rows interactive during the search, instead of returning one blocking response after the slowest provider and every BEP 9 inspection. The measured baseline was a 45 s album-source response after a 1.09 s provider answer and 25 s track resolutions after a 1.5 s fan-out; the fix is additive and needs no daemon RPC change.
* **Packages:** `go/internal/resolvers/` (phase sinks), `go/internal/app/router.go` (`stream.resolve` token/cancel and event emitter), `go/internal/app/album_sources.go` (progressive DTO emission, `source_key`, cancel key), `ui/cpp/audio_controller.*` (progressive merge, token, memo, watchdog), `ui/qml/components/SourcesPanel.qml`, `AlbumSourcesDialog.qml`, `ui/qml/Main.qml`, `HintRegistry.qml`, tests.
* **Deliverables:** `stream.resolve.progress` / `album.sources.progress` on the existing event bus; per-provider deltas deduped by `candidate_id` (Tier 1–3), normalized info hash (Tier 4) and album `source_key`; one final ranked replace (union merge on a partial final); a client-generated `resolve_token` and a `cancel_token` control form on the existing command; phase budgets of 6 s/provider and 12 s end-to-end for tracks, 8 s/provider and 8 s/inspect with a 25 s interactive album cap (45 s for background warmup); immediate row actions (context menu, play, copy, pin, ask the source peer, Debrid cache) while `sourcesLoading` is true; 90 s per-track memo with a cached badge and a local-only revalidation; album provisional coverage, `inspect_state`, a "Checking coverage…" row, a "Searching addons… / Inspecting releases…" indicator, and Download deferred until the final session; cancellation on close, tab change, track switch, refresh and re-resolve; phase headers, counters, provider error chips and skeletons with no layout jumps.
* **Dependencies:** none beyond the existing commands and event bus. M35 defines the loading model UI M33 reuses for per-source Debrid checks and the identity/ordering contract UI M34 must preserve.
* **Verification:** failing-first slow-provider Go tests (fast row emitted before the slow provider completes), album provisional-before-inspect test, per-provider dedupe/cancel/handler-deadline tests, C++ token/memo/cancel tests, offscreen QML tests for rows and context menus during loading, album progressive rows and zero QML warnings; `m24_1_ui` hint inventory green; `make verify` passes.

### UI Milestone 36: Downloads State & Track List Truthfulness
* **Goal:** Completed Debrid downloads must leave "Active" and appear under "Completed", and Debrid-sourced downloads must expose a real track list (as torrent-sourced downloads already do).
* **Dependency:** UI M32 (landed `016_debrid_content_map.sql` and `DebridContentStore`, consumed with no new migration) and the UI M20 downloads manager.
* **Packages:** `go/internal/app/` (`downloads.go`, `downloads_classifier.go`), `go/internal/library/` (`debrid_content_store.go`, `downloads_store.go`), `ui/qml/views/DownloadsView.qml`, `ui/qml/Main.qml`, tests.
* **Deliverables:** one unified classifier and deduper (`classifyDownloadRow` + `projectDownloads`) shared across `downloads.list`, `downloads.stats`, and the sidebar badge (`active_tab`/`completed_tab`/`failed_tab` with no QML double-counting; `ready` cloud jobs and finished `debrid_hybrid` transfers leave Active; `ready` jobs appear under Completed with `total_tracks`/`completed_tracks`/`bytes_total`/`album_mbid`); `downloads.items` `cloud:` handler backed by M32 `DebridContentStore` (`Get`/`LatestByAlbum`/`LatestByProviderHash`) with fallback to `job.Tracklist` + `SelectedFiles` (`MatchDebridJobTracks`) and explicit `"Track list unavailable for this cache job."` copy when empty; non-destructive per-state action matrix (`cancel` active-only, `remove` on `cloud:` routing to `debridCloud.Delete` with Debrid-specific confirmation copy leaving local offline files untouched, `ProgressBar` and `Show in Files` hidden on cloud rows when inapplicable). No new RPC and no new SQLite migration.
* **Verification:** failing-first Go tests for `ready` cloud jobs leaving Active and `downloads.items` `cloud:` projection, plus classifier matrix, stats consistency, dedupe precedence, non-destructive `cloud:` removal, and search/sort/pagination; offscreen QML tests (`m36_ui`, `m24_1_ui`) with zero QML errors; `make verify` passes.

### UI Milestone 37: Library Policy & Promotion Counters in Settings
* **Goal:** Surface the daemon's effective `[library]` auto-promotion policy, unified `auto_cache` budget (`auto_cache_budget_authority = "library"`), live policy editing via `SetLibraryConfig`, and live/persisted promotion & deduplication telemetry (`GetDiagnosticsResponse.library_promotion`) inside the **Content Library (peerpolisd)** Settings card, with truthful capability degradation against daemons `< 0.31.0` and `< 0.32.0`.
* **Dependency:** Core M19.3 (`LibraryPromotionPolicy`, unified `auto_cache` budget authority, `SetLibraryConfigRequest.policy`) and Core M19.4 (`GetDiagnosticsResponse.library_promotion`) synced into `proto/peerpolis/v1/api.proto`. No new RPC and no new SQLite migration.
* **Packages:** `go/internal/daemon/` (`compat.go`, `library.go`), `go/internal/app/` (`library_storage.go`, `identity_diagnostics.go`), `ui/qml/views/SettingsView.qml`, `ui/qml/components/SettingsHelp.qml`, `ui/qml/components/HintRegistry.qml`, Go tests, and offscreen QML/CTest suites (`m37_ui`, `m24_1_ui`).
* **Deliverables:** SemVer gates for Core M19.3 (`0.31.0`) and Core M19.4 (`0.32.0`); `UpdateLibraryConfig` supporting optional `library_dir` and `*pbv1.LibraryPromotionPolicy`; `library.config` projecting `policy_supported`, `policy_message`, normalized `policy`, `auto_cache_max_total_bytes`, `auto_cache_budget_authority`, and `policy_restart_required`; `library.setConfig` validating and persisting policy-only, dir-only, or combined updates; `diagnostics.get` projecting `library_promotion_supported` and `library_promotion` telemetry without fabricating zeros on `< 0.32.0` or disconnected daemons; Settings UI policy editor (MiB/% units, origin checkboxes, validation, dirty gating, Apply/Reset, budget/authority summary, restart notice), runtime/persisted promotion and dedupe counters, skip/failure breakdowns, honest capability notices, help copy, and HintRegistry schema-v2 entries.
* **Verification:** Go tests (`CGO_ENABLED=0` and `-race`) for compat SemVer gates, `UpdateLibraryConfig`, `library.config` / `library.setConfig` validation and projection, and `diagnostics.get` `library_promotion` projection; offscreen QML tests (`m37_ui`, `m27_ui`, `m24_1_ui`) with zero QML warnings; `make proto-check`, `make workflow-test`, and `make verify` pass.

### UI Milestone 38: YouTube Music as a Configurable Source
* **Goal:** Make YouTube Music a first-class source in the user-ordered source priority (default last), consulted when earlier sources produce no usable candidate (nothing found, or only torrents with 0–1 seeders and no Debrid cache). Cache, prefetch, album auto-cache, offline availability and downloads must behave exactly like every other source. Extraction/download stays in Core M20.3 (`go-ytdlp` in `peerpolisd >= 0.35.0`); the client only integrates.
* **Packages:** `go/internal/config/settings.go` (`youtube_music`, `weak_torrent_min_seeders`), `go/internal/resolvers/` (`usability.go`, `youtube.go`, `youtube_album.go`, ranking/prefetch), `go/internal/daemon/` (`youtube.go`, `youtube_watcher.go`, `compat.go`, `capabilities.go`), `go/internal/library/` (`018_youtube_source.sql`, `youtube_meta_store.go`, `offline.go`, `album_cache*.go`), `go/internal/app/` (`youtube.go`, `downloads*.go`, `album_sources*.go`, `offline_pin_service.go`, `availability.go`, `router.go`), `go/internal/debuglog/redact.go`, `ui/cpp/` (`core_bridge.cpp`, `audio_controller.*`), `ui/qml/` (`SettingsView.qml`, `AddonsView.qml`, `SourcesPanel.qml`, `AlbumSourcesDialog.qml`, `DownloadsView.qml`, `SettingsHelp.qml`, `HintRegistry.qml`), Go and QML/CTest tests (`test_m38_ui`).
* **Deliverables:**
  * **Source kind and order:** `youtube_music` added to normalization/defaults/ranking/Settings order UI, default last, movable by the user.
  * **Usability and evaluation:** a `usable` predicate including the configurable weak-torrent rule (`weak_torrent_min_seeders`, default 2) + `"Play anyway"` override, and an ordered/fallback evaluation that consults YouTube only after earlier usable kinds fail, reusing the M35 progressive model and `album.sources.progress` post-Debrid merge.
  * **Core adapter:** search/playback/job/status/cancel/retry/remove and probe/install/config over Core M20.3 RPCs (`0.35.0` SemVer gate) with candidate mapping and sanitized error translation; no client-side extraction.
  * **Parity surfaces:** album-sources rows and album download, Downloads classifier/rows/tracks/actions (`youtube:<job_id>`), offline pins (co-located + remote mirror) and availability, stream cache/prefetch/album auto-cache participation, session dedupe.
  * **Failure/privacy:** capability states (`yt-dlp ready/missing/outdated`) surfaced in Addons & Sources, actionable copy for rate limits/unavailable/expiry, and strict query/URL/path redaction in `debuglog` and UI copy.
* **Verification:** Go (`CGO_ENABLED=0`, `-race`, `-tags embedded_node`, `go vet`) and offscreen QML CTest suites (`m38_ui`, `m34_ui`, `m24_1_ui`, `m24_ui`, `m22b_ui`) with a fake daemon, ordering/weak-torrent/parity/redaction matrices, zero network, zero QML warnings; `make version-check`, `make proto-check`, `make workflow-test`, and `make verify` pass.

### UI Milestone 39: Neutral Dark Scrim & Library Palette Fix
* **Goal:** Eliminate the green tint fallback appearing on modal backdrops (`OverlayPanel` scrims in Choose Source / dialogs) and on Library cards/rows (`LibrarySectionCard`).
* **Packages:** `ui/qml/theme/Theme.qml`, `ui/tests/test_m22d_ui.cpp`, `ui/tests/test_m31_ui.cpp`.
* **Deliverables:**
  * Update `Theme.tintColor(colorVal, alphaValue)` so QML `color` objects (`Theme.bgCanvas`, `Theme.bgElevated`, `Theme.statusError`, etc.) are tinted faithfully instead of failing `.length` checks and falling back to `#1DB954`.
  * Regression assertions in `m22d_ui` and `m31_ui` proving modal scrims and Library section cards render neutral dark channels rather than green fallback.
* **Verification:** `m22d_ui`, `m31_ui`, `m24_1_ui`, `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 40: Local / Cached Playback Fast-Path
* **Goal:** Make pressing Play on tracks already present locally (client `offline_pins`, remote-daemon library mirror, or co-located `peerpolisd` library/auto-cache pins) start instantaneously without blocking on networked `daemon.Search` or external addon queries.
* **Packages:** `go/internal/resolvers/` (`resolver.go`, `m40_fastpath_test.go`).
* **Deliverables:**
  * Optional `DaemonLibraryLookup` interface checked by `StreamResolver` to resolve local `peerpolisd` library/auto-cache pins via `ListLibraryPins` + `ResolveLibraryPath` + `os.Stat` without issuing networked P2P searches.
  * Immediate fast-path return in `StreamResolver.Resolve` when `IncludeExternal == nil && !ForceYouTube` and a verified `TierLocal` (`file://`) candidate is present, keeping `Sources` panel inspection (`IncludeExternal != nil`) unchanged so group peers remain discoverable on demand.
* **Verification:** `TestM40PlayFastPathSkipsRemoteSearchForOfflinePinAndDaemonLibraryCache` (`0` search/external calls on Play, normal `Search` on `IncludeExternal: false`), full Go test suites, and `make verify` pass.

### UI Milestone 41: Failed Album Dismiss Coherence, Download Track Badge Truthfulness & Per-Track Retry
* **Goal:** Guarantee failed album download cards can always be dismissed (never trapped between disabled Cancel and `not_terminal` Dismiss), prevent failed or unfinished tracks/rows in Downloads from displaying misleading green `Downloaded` badges, and provide per-track `Retry` buttons inside expanded track lists.
* **Packages:** `go/internal/library/` (`offline_progress.go`, `offline_pin_m12.go`, `offline_m20_test.go`), `go/internal/app/` (`downloads.go`, `youtube.go`, `m41_downloads_test.go`), `ui/qml/` (`Main.qml`, `views/DownloadsView.qml`, `components/HintRegistry.qml`), `ui/tests/test_m36_ui.cpp`.
* **Deliverables:**
  * Non-terminal `OfflineScopeState` while `pending > 0`, non-terminal `offlineScopeProgress.snapshot()` until `terminal` is set, and active-job release before emitting terminal progress snapshots so immediate `offline.dismiss` never races `ScopeActive()`.
  * Guard `Main.qml` optimistic pin error handling so `paused_exists`/`pin_busy` never masks a live active/paused card with a broken `"error"` overlay.
  * Gate `pin_kind` ("Downloaded"/"Auto-cache"/"Prefetch") across Downloads backend projections (`downloadRow`, `downloadItemsFor`, `legacyDownloadRows`, YouTube rows) and `DownloadsView.qml` helpers so only downloaded/pinned/ready/imported items display green pin-kind badges.
  * Support `downloads.trackAction` (`action: "retry"`) via shared session retry launch + YouTube job retry, wired to `downloadTrackRetry_<track_key>` in `DownloadsView.qml` and registered in `HintRegistry.qml`.
* **Verification:** Go tests (`library`, `app`), offscreen Qt tests (`m36_ui`, `m27_ui`, `m24_1_ui`), `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 42: Configurable Home Discover & Popular / Genre / Decade Shelves
* **Goal:** Replace the unconfigurable `Fresh Community Releases` Home discovery shelf with user-configurable discovery categories including `Popular Albums (All-Time)`, `Popular This Month`, `Popular by Genre`, `Popular by Decade`, and opt-in `Fresh Community Releases`.
* **Packages:** `go/internal/config/` (`settings.go`), `go/internal/metadata/` (`listenbrainz.go`, `musicbrainz.go`, `aggregator.go`, `types.go`, `m42_home_discover_test.go`), `go/internal/app/` (`router.go`, `router_test.go`, `m42_home_discover_test.go`), `ui/qml/views/` (`HomeView.qml`, `SettingsView.qml`), `ui/qml/components/` (`SettingsHelp.qml`, `HintRegistry.qml`), `ui/tests/test_m24_ui.cpp`.
* **Deliverables:**
  * `HomeDiscoverSettings` persisted in `settings.json` (`fresh_releases_enabled` default `false`, `popular_all_time_enabled`/`popular_month_enabled`/`popular_by_genre_enabled`/`popular_by_decade_enabled` default `true`, `selected_genre` default `"rock"`, `selected_decade` default `1990`) with input normalization.
  * ListenBrainz sitewide popular release-group client (`all_time`, `this_month`) and MusicBrainz Lucene genre/decade release-group discovery queries, integrated into `MetadataAggregator.GetHomeWithOptions` with SQLite caching, Cover Art Archive artwork resolution, offline degradation, and per-provider fault isolation.
  * Inline Home Discover toggle pills and Genre/Decade selectors in `HomeView.qml` plus corresponding `Home Discover Shelves` checkboxes/combos in `SettingsView.qml`, `SettingsHelp.qml` docs, and `HintRegistry.qml` schema-v2 entries.
* **Verification:** Go tests (`metadata`, `app`), offscreen Qt tests (`m24_ui`, `m24_1_ui`), `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 43: Audio Quality Telemetry (Codec, Bitrate, Sample Rate, Bit Depth)
* **Goal:** Expose truthful audio quality telemetry (`codec`, `bitrate_kbps`, `sample_rate_hz`, `bit_depth`, `channels`, and `quality_probed`) during active playback and across track/album source listings by combining Core M21 (`0.36.0+`) daemon header probing, pure-Go local file header parsing, Torznab release-title hints (clearly marked as `(hint)` until probed), and live `libmpv` decoder properties (`audio-bitrate`, `audio-params/samplerate`, `audio-params/format`, `audio-params/channel-count`).
* **Packages & Files:** `go/internal/daemon/` (`compat.go`, `compat_test.go`), `go/internal/resolvers/` (`quality.go`, `types.go`, `album_sources.go`, `torznab.go`, `youtube.go`, `youtube_album.go`, `resolver.go`, `m43_quality_test.go`), `ui/cpp/` (`audio_backend.h`, `mpv_backend.h`, `mpv_backend.cpp`, `audio_controller.h`, `audio_controller.cpp`), `ui/qml/` (`theme/Theme.qml`, `components/PlayerBar.qml`, `components/NowPlayingSheet.qml`, `components/QueuePanel.qml`, `components/SourcesPanel.qml`, `components/AlbumSourcesDialog.qml`), `ui/tests/` (`stub_core_bridge.h`, `test_audio_controller.cpp`, `test_m35_ui.cpp`, `test_m22_dialog_ui.cpp`).
* **Deliverables:**
  * Version-gated Core M21 (`>= 0.36.0`) compatibility check (`AudioQualityTelemetryVersionSupported`) and propagation of probed `bitrate_kbps`, `sample_rate_hz`, `bit_depth`, `channels`, and `quality_probed` across Archive, YouTube, daemon `LibraryItemInfo`, and `OpenCandidate` responses.
  * Pure-Go `ProbeLocalAudioFile` (FLAC `STREAMINFO`, WAV `fmt `, Ogg Opus/Vorbis, ID3/MP3 frame headers) for offline pinned and cached local tracks, plus `ParseQualityHintsFromText` (`[24bit-96kHz]`, `16/44.1`, `320kbps`) for Torznab releases (`quality_probed: false`) and dominant album quality aggregation on `AlbumSource`.
  * Live `MpvBackend` property observation (`audio-bitrate`, `audio-params/samplerate`, integer `audio-params/format`, `audio-params/channel-count`), `AudioController` telemetry properties (`streamSampleRateHz`, `streamBitDepth`, `streamChannels`, `streamQualityProbed`) that upgrade unprobed hints when playback starts without inventing fake 32-bit float depth on lossy streams, and shared `Theme.formatAudioQuality` rendering across `PlayerBar`, `NowPlayingSheet`, `QueuePanel`, `SourcesPanel`, and `AlbumSourcesDialog`.
* **Verification:** Go tests (`daemon`, `resolvers`), C++/Qt controller and offscreen QML tests (`audio_controller`, `m35_ui`, `m22_dialog_ui`), `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 44: Specific Active Stream Origin Labels (YouTube Music, Archive.org, BitTorrent, Debrid, Addon & PeerPolis)
* **Goal:** Show the specific source origin alongside active playback audio quality telemetry (`YouTube Music`, `Archive.org` / `Internet Archive`, `BitTorrent` / `BitTorrent • <Indexer>`, `<Debrid>`, `<Addon Name>`, `PeerPolis (<Group>)`, `PeerPolis Public`, or local pin origin) instead of collapsing all external streams into a generic `"Addon"` label.
* **Packages & Files:** `go/internal/resolvers/` (`resolver.go`, `torznab.go`, `m44_origin_test.go`), `ui/cpp/` (`audio_controller.h`, `audio_controller.cpp`), `ui/qml/` (`theme/Theme.qml`, `components/PlayerBar.qml`, `components/NowPlayingSheet.qml`, `components/QueuePanel.qml`, `components/SourcesPanel.qml`), `ui/tests/` (`stub_core_bridge.h`, `test_audio_controller.cpp`, `test_m35_ui.cpp`).
* **Deliverables:**
  * Structured origin metadata propagation: `OpenExternalPublicStream` defaults empty `Delivery` to `DeliverySwarm`, Torznab candidates default to `DeliverySwarm`, PeerPolis daemon hits tag `DeliveryPeerPolis`, and `AudioController` exposes `streamProviderKind` and `streamDebridProviderName`.
  * Shared `Theme.formatStreamOrigin(...)` formatter distinguishing `youtube_music`, `archive_org`, `torznab`/`swarm` (`BitTorrent`), `debrid`, named `http_addon`/`subprocess_plugin`, PeerPolis tiers/groups, and local library/cache pins, rendered across `PlayerBar`, `NowPlayingSheet`, `QueuePanel`, and `SourcesPanel`.
* **Verification:** Go tests (`TestM44*`), C++/Qt controller (`audio_controller`), offscreen QML tests (`m35_ui::m44SpecificOriginLabelsInPlayerBarSheetQueueAndSources`), `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 45: Remove Persistent Empty Skeleton Rows in Album Tracklist
* **Goal:** Eliminate the 6 empty skeleton placeholder rows that stayed visible underneath every loaded album's tracklist in `AlbumView.qml`.
* **Packages & Files:** `ui/qml/views/AlbumView.qml`, `ui/tests/test_m29_availability_ui.cpp`.
* **Deliverables:**
  * Gate the `albumTrackRowSkeleton` `Repeater` `model` (`(albumView.loading && !albumView.loaded) ? 6 : 0`) and move `visible: albumView.loading && !albumView.loaded` onto the delegate `Item` so zero placeholder rows exist or render once an album loads (or fails/empties).
  * Regression test `albumTracklistHasZeroSkeletonRowsAfterLoad` confirming exact `albumTrackRow` count matches the loaded track count and zero visible `albumTrackRowSkeleton` items remain.
* **Verification:** `m29_availability_ui`, `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 46: Album Download Progress & Stale Error State Reconciliation
* **Goal:** Keep album download progress percentages, terminal states, and per-track badges in sync with actual downloaded tracks so already-downloaded tracks never stay stuck displaying `"Network error while downloading."` or undercount album completion.
* **Packages & Files:** `go/internal/library/` (`offline.go`, `offline_pin_m12.go`, `m46_reconcile_test.go`), `go/internal/app/` (`offline_reconcile.go`, `offline_pin_service.go`, `downloads.go`, `discovery.go`, `offline_pause.go`, `youtube.go`, `m46_offline_reconcile_test.go`), `ui/qml/` (`components/TrackRow.qml`, `views/AlbumView.qml`), `ui/tests/test_m29_availability_ui.cpp`.
* **Deliverables:**
  * Cross-scope/cross-key pin healing (`FindPresentDeliberatePinByTrack`, `ReconcilePinnedMatchingRows`) and `OfflinePinOptions.PreservedTracks` so subset retries (`downloads.trackAction`, `downloads.retry`, `offline.resume`), individual track pins, and YouTube imports update existing album rows cleanly.
  * Server-side retained scope + session reconciliation (`reconcileRetainedOfflineScopes`, `reconcileSessionTracksWithPins`) emitting updated `offline.progress` snapshots on pin completion, retry, `offline.list`, and YouTube import.
  * QML projection reconciliation (`TrackRow.qml` stale failure badge guard + `AlbumView.qml::reconcileProgressSnapshot`) so both individual rows and the album progress bar reflect device-local truth immediately.
* **Verification:** Go tests (`library`, `app`), offscreen QML test `m29_availability_ui::albumProgressReconcilesDownloadedTracksAndHidesStaleNetworkError`, `make version-check`, and `make verify` pass with zero QML warnings.

### UI Milestone 47: YouTube Music Per-Track Album Download & Live Progress Sync
* **Goal:** Ensure selecting and downloading a YouTube Music album source (including per-track fallback sources without a structured `YouTubeAlbumID`, paired with Core M22 `TrackVideoIDs` support) starts cleanly without `invalid video_id` errors and streams live per-track `offline.progress` snapshots to `AlbumView`.
* **Packages & Files:** `go/internal/app/` (`router.go`, `youtube.go`, `m47_youtube_album_progress_test.go`), `go/internal/resolvers/youtube.go`.
* **Deliverables:**
  * Track-to-spec mapping (`ytAlbumSpecs` per YouTube job) and `emitInitialYouTubeAlbumProgress` / `updateYouTubeAlbumOfflineProgress` in `go/internal/app/youtube.go`, handling both `"imported"` and `"duplicate"` (`isYouTubeFileReadyState`) daemon file events and upserting canonical `RecordingMBID` / `TrackKey` pins.
  * Clean single-track fallback `VideoId` propagation when `YouTubeAlbumID == "" && len(videoIDs) == 1`, plus gRPC message unwrapping in `MapYouTubeGRPCError`.
  * Regression coverage in `TestM47YouTubePerTrackAlbumSourcePinAndLiveProgress`.
* **Verification:** `go test ./go/internal/app/... ./go/internal/resolvers/...`, `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 48: Diff-Aware Verification Speed & CMake Version Isolation
* **Goal:** Eliminate redundant full-suite fallbacks on mixed Go+UI diffs, avoid transitive `TestImports` inflation and unnecessary `bridge_smoke`/`embedded_node`/`-race` sweeps, target only affected UI CTests, and prevent `VERSION` bumps from forcing QML AOT recompiles at landing.
* **Files & Scripts:** `CMakeLists.txt`, `scripts/verify-smart.sh`, `scripts/verify-smart-test.sh`.
* **Deliverables:**
  * Remove `VERSION ${PEERPOLIS_VERSION}` from `project(peerpolis-music LANGUAGES CXX)` while keeping `CMAKE_CONFIGURE_DEPENDS` and `generated/peerpolis_version.h` so `VERSION` bumps only recompile version-reading translation units (`main.cpp`, `test_m17_ui.cpp`) instead of invalidating all QML targets.
  * Separate transitive library `Imports` closure from 1-hop `TestImports` edges, scope `-race` to directly modified Go packages during local diff verification (`VERIFY_FULL_RACE=1` / `make verify-full` keeps full `-race`), gate `embedded_node` and `bridge_smoke` on actual triggers, and run smart `go+ui` diffs with targeted `compute_affected_ui_tests` CTest selection.
  * Expanded unit coverage in `scripts/verify-smart-test.sh`.
* **Verification:** `make workflow-test`, `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 49: Home "Recently Played" Album Shortcuts (Album Deduplication)
* **Goal:** Turn the Home screen's **"Recently Played"** shelf from a repetitive list of recently played tracks (where playing several tracks from one album shows the same cover repeatedly) into a deduplicated shelf of **recent album shortcuts** where each album appears at most once and opens that album directly.
* **Packages & Files:** `go/internal/library/` (`store.go`, `recent_albums.go`, `library_test.go`), `go/internal/app/` (`router.go`, `recent_albums.go`, `m49_recent_albums_test.go`), `ui/qml/views/HomeView.qml`, `ui/qml/Main.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/` (`test_m24_ui.cpp`, `test_m24_1_ui.cpp`, `test_m49_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * **Album-Level Play History Projection (`LibraryStore.ListRecentAlbums` & `library.history.recentAlbums`):**
    - Preserve track-level `ListPlayHistory(ctx, limit, deduplicate)` and `library.history.list` unchanged for existing callers (`radio.go`, `known_entities.go`, tests).
    - Add `ListRecentAlbums(ctx context.Context, limit int) ([]RecentAlbumEntry, error)` scanning `play_history` newest-first in bounded batches until `limit` unique albums are collected (or history ends), using `CanonicalAlbumKey` plus cross-representation coalescing (collapsing plays that share a `release_group_mbid`/`album_mbid` or normalized `(artist_name, album_title)` into a single entry while keeping the newest `played_at_unix` and coalescing non-empty `album_mbid`, `cover_path`, and `artist_mbid`).
    - Skip standalone entries lacking both `album_mbid` and `album_title`; locally enrich missing `cover_path`, `accent_hex`, `release_date`, and `release_type` from SQLite caches (`saved_albums` / `metadata_cache`) without making any network requests.
    - Expose `library.history.recentAlbums` in `go/internal/app/router.go` returning `RecentAlbumEntry` items compatible with `JsonListModel` roles (`release_group_mbid`, `album_mbid`, `album_key`, `entity_type: "album"`, `title`, `artist_name`, `artist_mbid`, `cover_path`, `accent_hex`, `release_date`, `release_type`, `swarm_visibility`, `played_at_unix`).
  * **Home "Recently Played" Album Cards (`HomeView.qml` & `Main.qml`):**
    - Switch `HomeView.qml`'s `Recently Played` shelf from `library.history.list` to `library.history.recentAlbums` (`{ limit: 12 }`) and refresh on `library.updated` (`section === "history"` or general library refresh).
    - Render each card (`homeRecentAlbumCard`) as an album shortcut (`title`, `artistName`, `coverUrl`, `accentHex`, optional year/visibility badge) that navigates straight to `AlbumView` via `homeView.openAlbum(mbid, hint)` (using UI M15 instant-navigation hints) or falls back to album search when no `album_mbid` exists, plus a standard album context menu (`Play Album`, `Shuffle`, `Download Album Offline`, `Go to Album`, `Copy Album Title`, `Copy MusicBrainz ID`).
    - Update `HintRegistry.qml` for `homeRecentAlbumCard` and `contextMenuHomeRecent` so `test_m24_ui` and `test_m24_1_ui` remain 100% green.
* **Dependency:** Builds on UI M2 (`play_history` / `LibraryStore`), UI M15 (instant `AlbumView` navigation hints), and UI M42 (`HomeView.qml`). No core `peerpolis` RPC changes and no new SQLite migrations required.
* **Verification:** Hermetic Go unit & router tests (`CGO_ENABLED=0` and `-race`) verifying newest-first album deduplication across multi-track album plays, re-playing an older album bubbling it to index 0, coalescing mixed `album_mbid`/empty-MBID rows, skipping trackless-album rows, and zero-network local cache cover enrichment; offscreen Qt/C++ & QML tests (`m49_ui`, `m24_ui`, `m24_1_ui`) verifying one card per album, click opening `AlbumView` with instant hint, and context menu actions with zero QML warnings; `make version-check`, `make proto-check`, `make workflow-test`, and `make verify` pass.

### UI Milestone 50: Unified Track Source Cache & Core M24 Official YouTube Integration
* **Goal:** Consume Core M24's official YouTube Music Art Track (`video_type = "atv"`) and official album signals, and eliminate redundant per-track searches when switching tracks by caching resolved container locators across YouTube Music, Internet Archive, Debrid cached torrents, public BitTorrent releases, and PeerPolis groups.
* **Schema & Packages:** `go/internal/library/migrations/019_track_source_cache.sql`, `go/internal/library/track_source_cache.go`, `go/internal/daemon/compat.go`, `go/internal/resolvers/` (`types.go`, `youtube.go`, `youtube_album.go`, `ranking.go`, `track_source_cache.go`, `resolver.go`, `album_sources.go`), `go/internal/app/` (`router.go`, `album_sources.go`).
* **Deliverables:**
  * `library.TrackSourceCache` backed by SQLite table `track_source_cache` (LRU cap 10,000 rows, dual MBID and normalized `(artist, title)` index keys, strict URL/token redaction, per-provider TTLs: 14 d YouTube Music & Archive, 7 d Public Swarm, 24 h PeerPolis Groups, 6 h Debrid Cached).
  * Core M24 compatibility constant (`minVersionYouTubeOfficial = 0.39.0`) and resolver mapping/ranking prioritizing official `atv` Art Tracks and `OfficialAlbum` (`MPREb_` / `OLAK5uy_`) releases ahead of OMV and UGC uploads.
  * Batch container caching in `ResolveAlbumSources`, opportunistic singleflight sibling-track expansion when single-track playback resolves a container (`YouTubeAlbumID`, `ArchiveIdentifier`, multi-file torrent), instant `StreamResolver.Resolve` cache fast-path (`!ForceYouTube && !BypassTrackSourceCache && IncludeExternal == nil`), and automatic eviction + live fallback in `stream.openCandidate` when a cached candidate fails to open.
* **Verification:** `TestTrackSourceCacheUpsertLookupRedactionAndTTL`, `TestTrackSourceCacheFailureEvictionAndRecovery`, `TestYouTubeOfficialATVRankingAndSiblingAlbumContainerCaching`, `TestM50RouterCachedCandidateFailureFallsBackToLiveOpen`, `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 51: Diff-Aware Protobuf Verification Scope
* **Goal:** Avoid slow full `embedded_node -race` and 47-test QML CTest sweeps when `proto/*` or `pkg/protocol/v1/*` changes do not modify QML, C++ UI, or `embedded_node` code.
* **Scripts:** `scripts/verify-smart.sh`, `scripts/verify-smart-test.sh`.
* **Deliverables:**
  * Classify `proto/*` and `pkg/protocol/v1/*` as Go closure + `bridge_smoke` triggers (with fast `go build -tags embedded_node` compilation verification), keeping `-race` scoped strictly to directly edited Go packages and avoiding `mode=full`.
  * Added case #10 in `scripts/verify-smart-test.sh`.
* **Verification:** `make workflow-test`, `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 52: YouTube Music Preferred Audio Format (`opus` / `m4a`) & Max Quality Integration
* **Goal:** Let users choose their preferred YouTube Music audio format (`opus` by default or `m4a`) across Addons and Settings, propagate that preference uniformly through downloads, auto-cache, and offline pins, and leverage Core M26's highest bitrate and sample rate selection.
* **Dependency:** Core M26 (`peerpolis` `0.41.0`: `DefaultYouTubePreferredFormat = "opus"`, `yt-dlp -S abr,asr`, and `m4a`/`opus` `AudioQuality("0")` extraction). Zero Protobuf or SQLite schema changes required.
* **Packages:** `go/internal/app/` (`youtube.go`, `library_pin.go`, `m38_youtube_test.go`), `ui/qml/views/` (`AddonsView.qml`, `SettingsView.qml`), `ui/qml/components/` (`SettingsHelp.qml`, `HintRegistry.qml`), `ui/tests/` (`test_m24_ui.cpp`, `test_m38_ui.cpp`).
* **Deliverables:**
  * `resolveYouTubeFormatPref` in `go/internal/app/youtube.go` replacing hardcoded `"opus"` overrides in `handleYouTubeDownloadStart`, `startAndWaitYouTubeTrackPin`, `pinYouTubeAlbumCacheTrack`, `startYouTubeAlbumOfflineDownload`, and `library_pin.go::PinOfflineTrack`.
  * `handleYouTubeConfigSet` validation (`opus`, `m4a`, legacy `m4a_or_opus`, `bestaudio`) and automatic `trackSourceCache` invalidation when `preferred_format` changes.
  * Synchronized `ComboBox` controls (`addonsYouTubeFormatCombo` in `AddonsView.qml` and `settingsYouTubeFormatCombo` in `SettingsView.qml`), `SettingsHelp.qml` (`playback.youtube_preferred_format`), and `HintRegistry.qml` entries.
* **Verification:** `TestM38CapabilityConfigAndDiagnostics` (`opus` default, `m4a` propagation, invalid rejection), offscreen Qt/QML suites (`m38_ui`, `m34_ui`, `m24_1_ui`, `m24_ui`), `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 53: Subtree-Aware Discography TrackMatcher, Full Audio Inspect & Selective Auto-Cache
* **Goal:** Significantly improve track matching inside large multi-album discography torrents/archives, remove the 2,000-file inspection blind spot via Core M27 `audio_only` inspect filtering and 16 MiB gRPC message limits, enable healthy seeded discography Torznab fallbacks, and enforce selective `allowed_file_indices` isolation across single-track playback, album downloads, and auto-cache.
* **Dependency:** Core M27 (`peerpolis` `0.42.0`: `InspectExternalTorrentRequest.audio_only`, `total_file_count`, `audio_file_count`, `OpenExternalPublicStreamRequest.allowed_file_indices`, 16 MiB gRPC message limit, and selective `SwarmEngine` piece isolation).
* **Packages:** `proto/peerpolis/v1/`, `pkg/protocol/v1/`, `go/internal/daemon/` (`client.go`, `compat.go`), `go/internal/resolvers/` (`types.go`, `track_matcher.go`, `discography_matcher.go`, `album_sources.go`, `torznab.go`, `debrid_cloud_manager.go`, `resolver.go`, `m53_discography_matcher_test.go`), `go/internal/app/` (`album_sources.go`, `debrid_cloud.go`).
* **Deliverables:**
  * Two-phase subtree-aware `DiscographyMatcher` (`ExtractDiscographyClusters`, `DetectDiscography`, `MatchAlbumTracks`) with folder-cluster scoring, 1-to-1 bijective matching (`FileIndex` collision elimination), wrong-cluster/live/anthology penalties, multi-disc sequential track fallback, and Pass-2 in-cluster ordinal track recovery.
  * Symmetric normalization in `track_matcher.go` (`.wv`, `.ape`, `.dsf`, `.dff` support, `stripTitleReleaseNoise` on both catalog title and filename, Roman/Arabic numeral equivalence, plain folder ordinal stripping, and `DTT` matching).
  * Torznab seeded-candidate fallback (`countSeededCandidates == 0` -> `search_discography` / `search_artist`), full audio inspect ceiling (`15000` files, `AudioOnly: true`, 16 MiB gRPC), and `AllowedFileIndices` propagation plus `IsDiscography`/`AudioFileCount`/`MatchedFolder` metadata on `AlbumSourceDTO`.
* **Verification:** `TestMatchAlbumTracksDiscographySubtreeBijectionAndPast2000Files`, `TestTorznabFallsBackToDiscographyWhenSpecificHitsAreDeadZeroSeeders`, `TestAlbumSourcesRequestsAudioOnlyAndAttachesSelectiveAllowlist`, `go test ./go/internal/daemon/... ./go/internal/resolvers/... ./go/internal/app/...`, `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 54: Artist Discography Metadata Discovery, Full-Discography Mode & Choose Source Dual Options
* **Goal:** Let users choose whether to download only the current album's tracks (ignoring all other files) or download an artist's full discography while discovering and linking the remaining canonical artist albums across metadata, `TrackSourceCache`, and per-album offline downloads.
* **Schema & Packages:** `go/internal/library/migrations/020_discography_mappings.sql`, `go/internal/library/discography_store.go`, `go/internal/resolvers/` (`album_sources.go`, `discography_mapper.go`, `discography_mapper_test.go`), `go/internal/app/` (`discography.go`, `discovery.go`, `offline_pin_service.go`, `source_session.go`, `album_sources.go`, `router.go`, `m54_discography_test.go`), `ui/qml/` (`components/AlbumSourcesDialog.qml`, `components/HintRegistry.qml`, `views/AlbumView.qml`, `Main.qml`), `ui/tests/` (`test_m54_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * `library.DiscographyStore` backed by SQLite tables `discography_batches` and `discography_album_links` (`020_discography_mappings.sql`), plus zero-network cached `metadata_cache` release-group lookup (`ListCachedReleaseGroupIDs`).
  * `resolvers.MapDiscographyCatalog` ranking artist albums (`GetArtist` / `GetAlbum`) against discography folder clusters, matching every album with `MatchAlbumTracks`, attaching per-album `AllowedFileIndices`, and batch-upserting all sibling tracks into `TrackSourceCache` (`UI M50`).
  * Dual-scope `offline.pin` orchestration (`download_scope`: `"current_album"` default vs `"full_discography"`) and `discography.status` RPC (`discography.updated` progress events), plus non-blocking opportunistic cache linking during `"current_album"` / `album.sources.resolve`.
  * Contextual discography row badge (`albumSourceDiscogBadge_*`) and scope selector (`albumSourcesDiscographyScopePanel` with `albumSourcesScopeCurrentAlbum` and `albumSourcesScopeFullDiscography`) in `AlbumSourcesDialog.qml`.
* **Verification:** `TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestMapDiscographyCatalogPopulatesTrackSourceCacheAcrossArtistAlbums`, `TestM54DiscographyCurrentAlbumOnlyVsFullDiscography`, offscreen Qt/QML suites (`m54_ui`, `m34_ui`, `m24_ui`), `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 55: Discography Batch History & Unified Track Source Cache Management UI
* **Goal:** Expose user-facing visibility and controls for mapped discography download batches (`UI M54`) inside `DownloadsView` and per-provider statistics and selective invalidation for `TrackSourceCache` (`UI M50`) inside `SettingsView`.
* **Packages & Files:** `go/internal/library/` (`discography_store.go`, `track_source_cache.go`, tests), `go/internal/app/` (`discography.go`, `router.go`, `m55_discography_ui_test.go`), `ui/qml/views/` (`DownloadsView.qml`, `SettingsView.qml`), `ui/qml/components/` (`SettingsHelp.qml`, `HintRegistry.qml`), `ui/tests/` (`test_m55_ui.cpp`, `test_m24_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * `DiscographyStore.ListBatches` / `DeleteFinishedBatches` and `discography.list` / `discography.clearFinished` RPCs alongside live `discography.updated` event handling.
  * `TrackSourceCache.Stats` / `InvalidateByFilter` and `cache.trackSources.stats` / `cache.trackSources.clear` RPCs with per-source-kind counters (`youtube_music`, `archive`, `debrid_cached`, `public_swarm`, `peerpolis_group`).
  * `DownloadsView.qml` `Discographies` tab showing mapped batch cards, expandable per-album links (`discography.status`), album navigation, `downloads.retry` on failed/partial sibling downloads, and finished-batch cleanup.
  * `SettingsView.qml` `Unified Track Source Cache` panel displaying cached track counts by source kind plus full and YouTube-only clear actions backed by `SettingsHelp.qml` and `HintRegistry.qml`.
* **Verification:** `TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestTrackSourceCacheStatsAndInvalidateByFilter`, `TestM55DiscographyListClearAndTrackSourceCacheStatsClear`, offscreen Qt/QML suites (`m55_ui`, `m24_ui`, `m24_1_ui`, `m36_ui`), `make version-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 56: Playback Session Persistence & Restore
* **Goal:** Make "reopen the app" a non-event: persist the active queue (context + manual "Play next"), the resolved shuffle order, the repeat mode, the current track and the playhead in milliseconds in the client-local SQLite table `playback_state`, written from the `AudioController`/Go boundary, and restore them on launch as a paused, source-less session that plays from the saved position only after the user presses Play.
* **Schema & Packages:** `go/internal/library/migrations/021_playback_state.sql`, `go/internal/library/playback_state.go`, `go/internal/app/playback_state.go`, `go/internal/app/router.go`, `go/internal/config/settings.go`, `go/internal/debuglog/` (`redact.go`, `manager.go`), `ui/cpp/audio_controller.{h,cpp}`, `ui/cpp/core_bridge.{h,cpp}` (quit-time flush only), `ui/cpp/main.cpp`, `ui/qml/components/PlayerBar.qml`, `ui/qml/views/SettingsView.qml`, `ui/qml/components/SettingsHelp.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/` (`test_audio_controller.cpp`, `stub_core_bridge.h`, `test_m56_ui.cpp`, `test_m24_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * `library.PlaybackStateStore` backed by the `playback_state` header table plus `playback_state_order` (resolved play order as context indices) and `playback_state_tracks` (context and manual elements as JSON), with a nine-key display allowlist (`track_key`, `recording_mbid`, `title`, `artist_name`, `artist_mbid`, `album_title`, `album_mbid`, `duration_ms`, `cover_path`), hard caps (2 000 context / 500 manual / 16 KiB per item / 30-day expiry), trimming that never removes the current track, and `schema_version` rejection that is stricter than acceptance.
  * Client-local commands `playback.state.get` / `playback.state.save` / `playback.state.clear` (no proto, no gRPC, `ABIVersion` unchanged), `tracks_included` scalars-only saves so a position tick is a single small `UPDATE`, `PlaybackSessionSettings.RememberSession` (default on) whose switch-off deletes the stored rows, and full-payload debug redaction for the whole `playback.state.` family.
  * `AudioController` session capture (queue/order/mode/current/position triggers plus a 5 000 ms position delta), strictly one-shot restore on core attach with a pristine-state race guard, a pending-resume state machine that applies the saved position on the first successful stream open only, and a synchronous flush on desktop quit / Android suspend.
  * Player-bar restored-session chip (`playerRestoredSessionChip`) with paused, unavailable and unreadable-session copy, and Settings → Playback session `Remember playback session` switch plus stored-session/last-save status, backed by `HintRegistry.qml` schema-v2 entries and `SettingsHelp.qml` help keys.
  * Restore never autoplays, never resolves a stream, never records play history, never scrobbles and never touches the network; a restored track whose sources are gone fails visibly on Play with an action instead of dead-ending.
* **Verification:** `TestM56PlaybackStateStoreRoundTripCapsAndSchema`, `TestM56PlaybackStateSanitizeDropsEverySensitiveKey`, `TestM56PlaybackStatePositionOnlySaveKeepsItems`, `TestM56PlaybackStateCommandSaveRestoreClear`, `TestM56PlaybackStateDisabledAndSettingsUpdateClears`, `TestM56PlaybackStatePayloadsAreFullyRedacted`, `TestM56SessionSnapshotAndRestoreNoAutoplay`, `TestM56SaveTriggerCadence`, `TestM56PendingResumeAbortPaths`, offscreen Qt/QML suites (`m56_ui`, plus `m24_ui`, `m24_1_ui`, `m36_ui` for hints/accessibility stay green), `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.


### UI Milestone 57: Playlist Import (M3U / M3U8 / JSON)
* **Goal:** Let a user bring an existing playlist into PeerPolis Music from `LibraryView` — pick a local `.m3u`, `.m3u8` or `.json` file, see exactly what it contains before committing, and import it into a real `LibraryStore` playlist with duplicates removed and every entry matched to a canonical local track through metadata and the `TrackSourceCache`, without contacting any host named in the file.
* **Schema & Packages:** No migration (reuses `liked_songs`, `playlist_tracks` and `track_source_cache`); `go/internal/library/` (`playlist_import.go`, `playlist_import_match.go`, `playlist_import_store.go`, `track_source_cache.go`, `m57_playlist_import_test.go`), `go/internal/app/` (`playlist_import.go`, `router.go`, `m57_playlist_import_test.go`), `go/internal/debuglog/` (`redact.go`, `manager.go`, `m57_redact_test.go`), `ui/qml/views/LibraryView.qml`, `ui/qml/components/PlaylistImportDialog.qml`, `ui/qml/components/HintRegistry.qml`, root `CMakeLists.txt`, `ui/tests/` (`test_m57_ui.cpp`, `test_m24_1_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * Client-local command `library.playlists.import` (`{local_path, playlist_id?, name?, format?, dry_run}`; no proto, no gRPC, `ABIVersion` unchanged) returning matched/duplicate/unmatched counts plus `would_add` on preview, a 50-entry preview, up to 200 unmatched samples and stable warning codes; the whole `library.playlists.import` family is fully redacted in debug logs and exports, and the request key is `local_path` so the existing sensitive-key coverage applies.
  * M3U/M3U8 parser (BOM, CRLF, comments, `#PLAYLIST:`, `#EXTINF` integer/decimal/`-1` durations, `" - "` display split with alternate-split probing, absolute/relative paths reduced to stems, URL lines treated as text with `url_not_fetched`) and JSON parser (own `version:1` export round-trips identity and track metadata, with device-local cover/availability re-derived locally; generic `[{artist,title}]` arrays; unknown fields ignored; unknown versions rejected).
  * Local-only four-tier matcher (explicit `peerpolis://track/<key>` → JSON MBID → exact normalized `(artist,title)` over `liked_songs`/`playlist_tracks` → `TrackSourceCache` normalized lookup), backed by a one-time bounded identity index (100 000 tracks) and primary-key enrichment; no network, no daemon, no resolver, and a source-level import guard that proves it.
  * Import persistence in a single SQLite transaction: existing-playlist append or new-playlist creation (only when at least one track is added), contiguous `MAX(position)+1`, `metadata_json`, older tombstone clearing, one `updated_at_unix`/cover update, all-or-nothing rollback, and idempotent re-imports that change nothing.
  * `PlaylistImportDialog` with file picker, target/name selection, preview counts, result summary, unmatched copy and `library.updated` refresh, plus import buttons beside the existing export buttons and next to **+ New Playlist**, backed by schema-v2 `HintRegistry` entries and accessible names.
* **Verification:** `TestM57ParseOwnM3UExportRoundTrip`, `TestM57ParseExtinfDashAmbiguity`, `TestM57RejectBinaryAndOversizedFiles`, `TestM57ParseJSONExportAndGenericArray`, `TestM57MatchTierOrderAndNormalizationParity`, `TestM57UnmatchedNeverInventsMetadata`, `TestM57MatchIndexCapAndDegradation`, `TestM57LookupTrackForMatchDoesNotTouchLastUsedAt`, `TestM57ImportDedupeIdempotenceAndPositions`, `TestM57ImportNoNetworkForFileURLs`, `TestM57ImporterSourceHasNoNetworkOrDaemonImports`, `TestM57ImportPartialFailureRollback`, `TestM57ImportCommandRejectsUnknownAndOversizedPayloads`, `TestM57ImportCommandContract`, `TestM57ImportFastPathDeadline`, `TestM57ImportErrorsDoNotLeakPaths`, `TestM57ImportEmitsEventOnlyWhenChanged`, `TestM57ImportPayloadsAreRedacted`, offscreen Qt/QML suite `m57_ui` plus `m24_ui`, `m24_1_ui`, `m36_ui`, `m56_ui`, `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 58: Album-Scoped Debrid File Selection
* **Goal:** When the user chooses "current album" on a discography source, every Debrid path must act on exactly that album's torrent files — the provider-side selection, the cloud cache submission and the per-track stream open — never on the whole catalogue, while "full discography" stays an explicit choice; an unresolvable scope fails closed instead of widening.
* **Schema & Packages:** No migration, no proto change and no re-pin (Core M28 `peerpolis` `0.43.0` exposes no selection field and locks one-stream-one-file; the client mirror stays at core `4ebbec2`). `go/internal/resolvers/` (`debrid_cloud_manager.go`, `debrid_cloud.go`, `debrid.go`), `go/internal/app/` (`debrid_cloud.go`, `debrid_warm.go`), `go/internal/daemon/compat.go`, `ui/qml/components/AlbumSourcesDialog.qml`, `ui/qml/components/SourcesPanel.qml`, `ui/tests/` (`test_m58_ui.cpp`, `CMakeLists.txt`).
* **Deliverables:**
  * `debrid.cloud.submit` gains an explicit scope — `files: [{index, path?, size_bytes?}]` or `track_candidate_ids: {track_key: candidate_id}` resolved through the source session's candidate cache with an exact info-hash check — plus `cache_all` for the deliberate "every audio file" intent; the response reports `scope` (`files`/`candidates`/`all`) and `scope_files_count`.
  * Stable refusals `scope_required`, `scope_unresolved` and `scope_conflict` (naming the album that already owns the torrent) with actionable copy; oversized scopes are `invalid_argument`; negative/duplicate indices are dropped; `MaxCloudScopeFiles = 500`.
  * `DebridCloudManager.Submit` refuses unscoped submissions and reuses a `(provider, info_hash)` job only when its selection covers the request (a cache-all job covers any album subset); the scheduler double-checks legacy scope-less rows and fails them with `scope_required` before any provider call unless the torrent holds no more audio files than the requested tracklist.
  * `DebridService.OpenCandidate` treats a discography candidate's `AllowedFileIndices` as authoritative (stale hints outside the set are re-derived; a final match outside the set returns `ErrDebridFileOutsideAlbum` and marks the content unavailable); automatic cache-on-play derives its scope from that set or the single opened file and skips when the candidate has no file identity, and manual warm requires a recorded mapping.
  * `Choose Source` states the cache scope in the confirmation ("caches this album only" / "caches the full discography") and forwards the source's candidate ids for `current_album`; the `Sources` panel forwards the clicked candidate's `file_index`.
  * Dead `minVersionDiscographySelect` gate removed from `go/internal/daemon/compat.go` (no reader; Core M27 capability is probed through the request fields themselves).
  * The whole `debrid.cloud.` command family is fully redacted in the debug command log and export, because a scope payload carries album titles and torrent file paths under keys outside the sensitive-key list (`go/internal/debuglog/manager.go`).
* **Verification:** `TestM58CloudSubmitRequiresScope`, `TestM58CloudSubmitNormalizesScope`, `TestM58CloudSubmitRejectsConflictingScope`, `TestM58CloudSubmitCacheAllJobCoversAlbumScope`, `TestM58CloudSubmitScopesProviderSelectionToTheAlbum`, `TestM58LegacyUnscopedJobNeverSelectsTheWholeDiscography`, `TestM58LegacyUnscopedJobAcceptsSingleAlbumTorrent`, `TestM58FileInAlbumSelection`, `TestM58DebridCloudSubmitScopesAlbumFromCandidates`, `TestM58DebridCloudSubmitRejectsUnscoped`, `TestM58DebridCloudSubmitRejectsUnresolvedCandidates`, `TestM58DebridCloudSubmitRejectsCandidateFromAnotherTorrent`, `TestM58DebridCloudSubmitAcceptsExplicitFiles`, `TestM58DebridCloudSubmitReportsCacheAll`, `TestM58DebridCloudSubmitRejectsOversizedScope`, `TestM58DebridCloudSubmitScopeConflictCode`, `TestM58MaybeAutoCacheScopesToCandidateFiles`, offscreen Qt/QML suite `m58_ui` plus `m24_ui`, `m24_1_ui`, `m33_ui`, `m55_ui`, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 59: YouTube Music Playlist Import & Loudness Metadata on Local Indexing
* **Goal:** Let a user import a public YouTube Music playlist into a real `LibraryStore` playlist from the client, and make loudness metadata available for locally indexed files — two independent user-visible capabilities that ship under one milestone only if the split below is respected.
* **Split requirement (decide before implementation):** the two halves have different owners. Playlist import depends on the Core M29 public-playlist RPC (`PL…` → ordered items). Loudness metadata depends on where local indices are produced: the daemon's `internal/indexer` extracts media tags and the client only parses supplied ReplayGain tags today (`library.ParseReplayGainTags`, `audio.replaygain.computeEffective`), while `replaygain_cache` already reserves `source='ebur128'` with no writer. The plan must state whether the reading/measurement belongs to the daemon indexer or to a client probe; if it belongs to the daemon, that half becomes a core follow-up and the client only displays and applies the values. Never compute loudness in QML and never duplicate the indexer.
* **Schema & Packages:** No new migration (reuses `playlists`/`playlist_tracks`, `replaygain_cache`); no proto change on the client side (consumes the Core M29 additive RPC after a re-pin). `go/internal/app/` (YouTube playlist import command, ReplayGain plumbing), `go/internal/resolvers/` (M29 client adapter, capability gate), `go/internal/library/` (`replaygain.go`, `audio_prefs.go`), `ui/qml/components/AddonsView.qml` and the playlist import dialog, `ui/qml/views/LibraryView.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/`.
* **Deliverables:**
  * Playlist import: paste a public playlist URL or id (or pick one from the Addons YouTube card) → resolve through Core M29 → preview items with matched/unmatched counts → create or append a playlist reusing the UI M57 import semantics (exact matching, dedupe, explicit report, no download side effect, no automatic offline pin).
  * Capability gate: an older daemon without the M29 RPC hides the import action with a version notice instead of failing mid-flow; private/age-walled/deleted playlists and an absent `yt-dlp` binary each get a specific, non-blaming message.
  * Loudness metadata: read ReplayGain tags at indexing time when present (`source='tags'`), and measure EBU R128 only for files that have no usable tags and only where the owner decision above allows it (`source='ebur128'`), persisting through `SaveReplayGain`; existing valid values are never re-measured, no network is involved, and playback behaviour keeps using `ComputeEffectiveReplayGain` unchanged.
  * Bounded and cancellable: playlist resolution and loudness work never block the UI thread, are capped (item count and per-file budget), and report partial results instead of an empty answer.
* **Verification:** `TestM59YouTubePlaylistImportCapabilityGate`, `TestM59YouTubePlaylistImportPreviewAndDedupe`, `TestM59YouTubePlaylistImportNeverDownloads`, `TestM59YouTubePlaylistPrivateAndAgeWalled`, `TestM59ReplayGainTagsAtIndexing`, `TestM59EBUR128OnlyWhenTagsMissing`, `TestM59LoudnessNeverRecomputedWhenValid`, offscreen Qt/QML suite `m59_ui` (plus `m57_ui`, `m58_ui`, `m24_ui`, `m24_1_ui` stay green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 59.1: YouTube Music Public Playlist Import (Core M29 adoption)
* **Goal:** Import a public YouTube Music `PL…` playlist into a real `LibraryStore` playlist from the client, reusing the UI M57 import semantics (exact matching, dedupe, explicit report, no download side effect), after re-pinning the proto mirror to Core M29.
* **Dependency:** Core M29 `cc74bcb` (`ResolveYouTubePlaylist`) and a **client proto re-pin** to it. An older daemon without the RPC hides the action behind a capability gate.
* **Packages & Files:** `proto/peerpolis/v1/` + `go/pkg/protocol/v1/` (re-pin only), `go/internal/resolvers/` (M29 adapter + capability gate), `go/internal/app/` (import command reusing `library.playlists.import` persistence/matching), `ui/qml/components/` (import dialog, `AddonsView.qml`, `HintRegistry.qml`), `ui/qml/views/LibraryView.qml` (entry point only), `ui/tests/`.
* **Deliverables:** resolve → preview (matched/unmatched counts, ordered items) → create or append a playlist with M57 dedupe/transactional semantics; private/age-walled/deleted playlists, a missing binary and an old daemon each get a specific message; resolution never downloads and never touches offline pins; caps and cursors are enforced server-side and surfaced honestly.
* **Verification:** `TestM59_1YouTubePlaylistImportCapabilityGate`, `TestM59_1YouTubePlaylistImportPreviewAndDedupe`, `TestM59_1YouTubePlaylistImportNeverDownloads`, `TestM59_1YouTubePlaylistPrivateAndAgeWalled`, offscreen `m59_1_ui` (plus `m57_ui`, `m58_ui`, `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 59.2: Loudness Metadata for Local Indexing
* **Goal:** Make ReplayGain/EBU R128 loudness available for locally indexed files without duplicating the indexer.
* **Owner decision (must be made by its plan):** the daemon's `internal/indexer` extracts media tags and the client only parses supplied ReplayGain tags; `replaygain_cache` reserves `source='ebur128'` with no writer. If the reading/measurement belongs to the daemon, this half becomes a **core follow-up** and the client only applies the values; if it belongs to a client probe over library paths, it lives here. No QML loudness math and no second indexer either way.
* **Owner decision (landed in `0.66.0`):** the client owns a bounded loudness probe over the local paths it already knows (offline pins and the local mirror). It reads tags first, measures EBU R128 only when no usable gain tag exists, never recomputes a valid cached value, and delegates DSP to optional system `ffprobe`/`ffmpeg` binaries. No core/proto change, no CGo, no network, no second metadata indexer.
* **Packages & Files (client side):** `go/internal/library/` (`replaygain.go`, `audio_prefs.go`), `go/internal/app/` (`audio.replaygain.*` plumbing), tests; possible core registration separately.
* **Deliverables:** read existing ReplayGain tags at indexing time (`source='tags'`); measure EBU R128 only where allowed and only when tags are missing (`source='ebur128'`); never re-measure valid values; playback keeps using `ComputeEffectiveReplayGain` unchanged; no network.
* **Verification:** `TestM59_2ReplayGainTagsAtIndexing`, `TestM59_2EBUR128OnlyWhenTagsMissing`, `TestM59_2LoudnessNeverRecomputedWhenValid`, `CGO_ENABLED=0`, `-race`, `make version-check`, `make verify`.

### UI Milestone 59 (Old umbrella — superseded by 59.1/59.2)

### UI Milestone 60: Measured, Configurable Source-Resolution Budgets
* **Goal:** Fix the first-open "Choose Source" failure mode — an empty source list produced by a timeout on a cold cache — by measuring where the resolution budget is actually spent, making the album and track budgets measured, user-configurable and independent, and guaranteeing that a timeout is reported as an explicit partial/timeout state with whatever answered, never as "no sources found".
* **Relationship to UI M35:** UI M35 already made rendering progressive and introduced the fixed budgets this milestone replaces (25 s interactive album resolution, 24 s interactive `stream.resolve`, 12 s Torznab default request timeout, 6 s/2 s post-render Debrid check). UI M60 keeps that progressive model and changes the *policy*: it does not re-implement progress rendering, row interactivity or cancellation.
* **Schema & Packages:** No migration, no proto change and no core change. `go/internal/config/settings.go` (`PlaybackSettings` budgets), `go/internal/app/router.go` (`stream.resolve` budget), `go/internal/app/album_sources.go`, `go/internal/app/album_sources_debrid.go`, `go/internal/resolvers/album_sources.go`, `go/internal/resolvers/torznab.go` (per-request timeout relationship), `ui/qml/components/AlbumSourcesDialog.qml`, `ui/qml/views/SettingsView.qml`, `ui/qml/components/SettingsHelp.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/`.
* **Deliverables:**
  * A measurement-first diagnosis of the cold first open: timings for provider fan-out, Torznab requests, the external Stage-B phase, BEP 9/metainfo inspection and the post-render Debrid check, stating which stage consumes the budget and why the first open differs from a warm refresh. The new defaults are derived from those numbers, not from a larger constant.
  * Client-local, live-applied budget policy in `[playback]` (album and track budgets configured independently, with the Torznab per-request timeout bounded by — not equal to — the enclosing budget), clamped to a documented range, persisted via `settings.update` and applied without a restart.
  * A timeout is never an empty answer: the response and the progress events distinguish `partial`/`timed_out` from a genuine "no sources", providers that answer after the deadline are appended while the dialog is open (album scope), and a manual refresh recomputes without discarding rows already shown.
  * Asymmetric urgency: album resolution may wait for late providers because nothing is blocked on it; track playback keeps a separate time-to-first-playable-candidate policy that preserves the existing bounded external fallback instead of making the user wait for the slowest provider.
  * Settings → Sources controls for both budgets with plain-language copy, accessible names, schema-v2 `HintRegistry` entries and `SettingsHelp` documentation of the defaults and the trade-off.
  * Contract refinement (landed): `PlaybackSettings.album_source_budget_sec` (10–120 s, default 45) and `PlaybackSettings.track_source_budget_sec` (3–30 s, default 10); `album.sources.resolve` adds `partial`, `timed_out`, `deadline_ms`, `late_window_ms`, `elapsed_ms`, `providers_answered`, `providers_pending`, `inspect_done`/`inspect_total` and a distinguished `state="timed_out"` with `empty_reason="search_timeout"`; late rows arrive as `album.sources.progress` `phase="late"`/`"late_done"`; the Torznab per-request timeout is derived as `clamp(phase/3, 1 s, 6 s)` (album) and `clamp(phase−1 s, 1 s, 6 s)` (track), always strictly below the enclosing phase and the caller deadline.
* **Verification:** `TestM60SourceBudgetDefaultsAndClamp`, `TestM60FirstOpenTimeoutReportsPartialNotEmpty`, `TestM60LateProviderAppendsAfterDeadline`, `TestM60TrackBudgetIndependentFromAlbumBudget`, `TestM60BudgetAppliesLiveWithoutRestart`, `TestM60TorznabTimeoutBoundedByBudget`, offscreen Qt/QML suite `m60_ui` (plus `m24_ui`, `m24_1_ui`, `m34_ui`, `m35_ui` and `m58_ui` stay green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.

### UI Milestone 60.1: Persistent BEP 9/Metainfo Inspection Cache
* **Goal:** Persist the BEP 9/metainfo inspection results that `album.sources.resolve` keeps only in memory for 10 minutes, so the first "Choose Source" after a client restart does not pay cold inspections again and the album budget is spent on providers instead of redundant probing; measure the cold-inspection rate that still overruns the budget.
* **Relationship to UI M60:** UI M60 made the budgets measured and configurable. This milestone changes only the *cache lifetime* of the inspection stage: it does not re-implement resolution, progress rendering, the timeout contract or the `inspect_done`/`inspect_total` fields.
* **Schema & Packages:** No proto change and no core change. Prefer a bounded file-backed cache under the client data dir; add a SQLite migration only if the plan proves the file cache cannot be made crash-safe. `go/internal/resolvers/album_sources.go` (inspection cache), `go/internal/app/` (wiring/load/flush), `go/internal/config/` (cap, restart-only), tests. No library writes and no stored media bytes — inspection metadata only.
* **Deliverables:**
  * Cache entries keyed by the metainfo identity the resolver already has (info hash / `pieces_root`), with a versioned on-disk format, an explicit maximum entry count and byte size, a TTL, and invalidation when the daemon identity/version or the cache format changes; a corrupt or partially written file is ignored and rebuilt, never fatal.
  * No regression of the honest-state contract: a cache hit may complete `inspect_done` immediately, but a miss still reports the real `inspect_done`/`inspect_total` progress; a timeout still reports `partial`/`timed_out`, never "no sources".
  * Counters for cold inspections and for inspections that overran the album/track budget, exposed through the existing client telemetry surface (no new proto field); a short operator note on what the numbers mean.
  * Settings copy only if the persisted cache becomes user-visible (size to clear); otherwise no UI change.
  * Contract refinement (landed): `<CacheDir>/album_inspect/inspect-v1.json`, envelope `version` (1), `daemon_identity` (`<daemon version>|<node peer id or user id>`, or `local`) and `entries` keyed by info hash; caps 256 entries / 16 MiB / 2 MiB per entry / 15 000 files per entry / 7-day TTL; atomic overwrite, corrupt/foreign entries discarded; counters exposed additively as `transfers.summary.inspect_cache` (`cold_inspections`, `cache_hits`, `persistent_hits`, `over_budget`, `skipped_for_budget`, `skipped_oversize`, `entries`, `bytes`). Cold-inspection rate = `cold / (cold + cache_hits + persistent_hits)`; counters cover album-source inspections only (playback `OpenCandidate` inspections keep their own path). No Settings UI.
* **Verification:** `TestM60_1MetainfoCachePersistsAcrossRestart`, `TestM60_1MetainfoCacheBoundedAndInvalidated`, `TestM60_1ColdInspectionRateCounted`, offscreen `m60_ui` (plus `m35_ui` and `m24_1_ui`) stay green, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.


### UI Milestone 61: Transfers Surface (P2P Download & Upload)
* **Goal:** Make the P2P transfer nature of PeerPolis Music explicit and usable. The former Downloads view becomes a **Transfers** surface that shows what is being downloaded **and uploaded right now**, with per-transfer detail comparable to classic BitTorrent clients (qBittorrent/Tixati): direction, rates, connected peers/seeders, sources and progress, plus the existing pin/download management. The same view keeps the completed/history list.
* **Dependency:** Core **M32** (`ListSwarmPeers`) for the per-peer table; without it the detail shows aggregates only plus an update notice. No other proto change is required: `WatchTransfers`, `GetDiagnostics` (`active_swarms`, `connections`) and the Debrid/archive job surfaces already exist.
* **Packages & Files:** `go/internal/app/transfers.go` (merge transfers + swarm aggregates + peer detail), `go/internal/daemon/` (M32 client adapter and capability gate), `ui/qml/views/TransfersView.qml` (renamed from `DownloadsView.qml`) with `ui/qml/components/TransferDetailSheet.qml` and `TransferPeerRow.qml`, navigation labels, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:**
  * The navigation entry and page title become **Transfers**; the previous Downloads actions (pause/cancel/retry/remove, Tracks, pin badges) remain reachable without a second trip.
  * Active tab shows both directions: downloads (client + daemon transfers, Debrid/archive jobs) and **uploads/seeding** (swarm aggregates from `active_swarms`), each row with a direction badge, rate, peers/seeders and progress where applicable.
  * Detail sheet per transfer: aggregate rates, sources (group/public/Debrid/YouTube/Archive), availability tier, and — when M32 is available — a peer table (address, client, progress, down/up rate, seeder/relay flag), capped and sorted deterministically.
  * Honest empty/offline/unsupported states; uploads with zero peers say "seeding, waiting for peers" instead of looking idle; nothing in the view starts, stops or limits a transfer implicitly.
  * Accessibility names and schema-v2 `HintRegistry` entries for every new control/state.
* **Verification:** `TestM61TransfersMergesDownloadsAndUploads`, `TestM61TransfersDedupeByInfoHash`, `TestM61TransfersCapabilityGateForPeerDetail`, `TestM61TransfersNeverMutatesTransfers`, offscreen `m61_ui` (plus `m36_ui`, `m24_1_ui`, `m35_ui` stay green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 61.2: Transfers Alias Retirement
* **Goal:** Close the one-release compatibility window that UI M61 opened. Exactly one minor after `0.68.0`, the Transfers surface keeps a single identity: one QML component, one route key, one list command and one shortcut id. `0.68.0` shipped `DownloadsView.qml`, the `Downloads` route key, the `downloads.list` command and the `openDownloads` shortcut as aliases; this milestone removes them without changing any transfer behaviour, and updates every deep link, loader and test in the same landing.
* **Schema & Packages:** No migration, no proto change and no core change. `go/internal/app/` (`router.go`, `downloads.go`, `transfers.go`), `ui/qml/Main.qml`, `ui/qml/components/` (`Sidebar.qml`, `Shortcuts.qml`, `HintRegistry.qml`, `OfflineDownloadProgress.qml`, `AlbumSourcesDialog.qml`), `CMakeLists.txt`, `ui/tests/`.
* **Deliverables:**
  * `ui/qml/views/DownloadsView.qml` is deleted and `TransfersView.qml` is the only surface; the `DownloadsView` type no longer resolves.
  * The canonical route key is `Transfers`: the sidebar entry id, view visibility, `applyRoute` leave/refresh branches and the Ctrl+J shortcut all use it, and `navigateTo("Downloads")` no longer reaches the surface.
  * `downloads.list` is removed from the router and answers `unknown method`; `transfers.list` is the only list command. The action commands that operate on downloads (`downloads.items`, `downloads.stats`, `downloads.retry`, `downloads.verify`, `downloads.removeOffline`, `downloads.trackAction`, `downloads.clearHistory`, `downloads.bulk`) are unchanged.
  * The shortcut id and object name become `openTransfers`/`shortcut_openTransfers`, every `HintRegistry` `shortcutId` reference follows, and the two user-visible "Downloads" buttons that open the surface say "Transfers".
  * The UI M24.1 surface manifest and every test or component that loaded `DownloadsView` or asserted the `Downloads` route are migrated in the same commit.
* **Verification:** `TestM61_2DownloadsListAliasRetired`, offscreen `m61_2_ui` (route, shortcut and component absence) plus `m61_ui`, `m36_ui`, `m24_1_ui`, `m35_ui`, `m20_ui`, `m32_ui` and `m38_ui` green, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check` (no mirror change) and `make verify`.

### UI Milestone 62: Active Filter Semantics (Offline/Playing Content)
* **Goal:** Stop showing content that is already available offline (including the album currently playing) as an "Active" transfer. Define one classifier for Active/Queued/Paused/Completed/Seeding and use it in the tab counts, row badges and filters so the Active list means "bytes are moving now (or will move as soon as a slot frees)", never "this item is pinned and playing".
* **Schema & Packages:** No migration and no proto change. `go/internal/app/downloads.go` (single classifier shared by list/stats/badges), `ui/qml/views/TransfersView.qml` filter and copy, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:**
  * One exported classifier with documented inputs (`pin_kind`, `state`, `available_offline`, `active_job`, rate/peer evidence) and precedence; offline-available items are `completed`/`available`, never `active`.
  * The currently playing item does not appear as an active transfer; if it is seeding, it may appear under a **Seeding/Upload** filter with upload evidence, not as a download.
  * Tab counts, badges and the "Active" filter all derive from the classifier (no duplicated boolean logic in QML).
  * Copy explains the terms ("Active", "Seeding", "Available offline") in the empty state/help.
* **Verification:** `TestM62ClassifierExcludesOfflineAndPlayingItems`, `TestM62ActiveCountsAndBadgesShareClassifier`, offscreen `m62_ui` (plus `m36_ui`, `m61_ui`, `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make verify`.


### UI Milestone 61.1: Upload Row Catalog Identity
* **Goal:** Upload/seeding rows currently show only a short info hash because daemon `active_swarms` carries group + info hash. Show the seeded album/artist (or track) and an "Open album" action instead, while keeping the short hash as the honest fallback when the content cannot be identified.
* **Dependency decision (the plan must make it):** prefer a client-side resolution from data the client already owns — `download_sessions` (`TransferIDs`), Debrid cloud jobs (`InfoHash` → album MBID/title), archive/YouTube job mappings and the library catalog — with a bounded in-memory index rebuilt from existing snapshots. Only if that cannot cover group-pool seeding should a core follow-up be registered (additive display title/MBID on `SwarmBottleneckSummary`); no per-row RPC is allowed.
* **Packages & Files:** `go/internal/app/transfers.go` (hash → identity index and row annotation), `go/internal/daemon/` (only if a bounded diagnostics field is already available), `ui/qml/views/TransfersView.qml` + `TransferDetailSheet.qml` (title/artist, "Open album"), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** a documented precedence (session → cloud job → archive/YouTube mapping → library); unresolved rows show `Unknown album` + short hash, never a guessed title; "Open album" is enabled only when a local album/artist page can be opened; the index is bounded (no unbounded scans per refresh) and stale entries expire; no change to what is seeded or announced.
* **Verification:** `TestM61_1UploadRowResolvesAlbumIdentity`, `TestM61_1UploadRowFallsBackToHash`, `TestM61_1UploadIdentityIndexIsBounded`, offscreen `m61_1_ui` (plus `m61_ui`, `m36_ui`, `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.
* **Decision (landed in `0.73.0`):** the client builds a bounded, memory-only hash→identity index from data it already owns, in precedence order session → Debrid cloud job → album auto-cache → track source cache → discography batch, with a 30 s TTL, deterministic tie-breaks and a 2 048-entry cap (four bounded store reads, no per-row query, no new RPC). Unresolved rows keep the honest `Unknown album` + short-hash fallback. Group-pool/other-member seeding that this client never touched stays on that fallback and is **not** covered here; an additive core follow-up (`display_title`/`display_artist`/`display_album` on `SwarmBottleneckSummary`, merged only when the client index has no match and never enabling Open album without an MBID) is proposed as a separate, separately registered milestone. No core file changes in this milestone.

### UI Milestone 61.2: Retire the Downloads Aliases
* **Goal:** Remove the compatibility aliases kept by UI M61 one release later: `ui/qml/views/DownloadsView.qml`, the internal route key `Downloads`, the `downloads.list` command and the `openDownloads` shortcut id, updating deep links and tests in the same landing.
* **Schema & Packages:** No migration, no proto change. QML view/route/shortcut registry, `go/internal/app/router.go` (remove `downloads.*` handlers or keep only the ones still used internally, documented), `ui/tests/`, docs/hints.
* **Deliverables:** every user-facing and internal reference uses Transfers; old deep links map to Transfers with a one-time redirect (no dead ends); no `downloads.*` command is referenced by QML or tests; the removal is listed in the CHANGELOG as a breaking alias removal.
* **Verification:** `grep` proof of no `downloads.list`/`openDownloads`/`DownloadsView` references; `m61_ui`, `m36_ui`, `m24_1_ui` and the full offscreen suite green; `CGO_ENABLED=0`, `make version-check`, `make verify`.

### UI Milestone 62.1: Offscreen Regression for the Active Classifier
* **Goal:** Add the `m62_ui` offscreen test promised by UI M62: an offline/currently-playing album must not appear under Active, the seeding count is separate from `active_tab`, `available` rows render under Completed, and the terms/hints are present.
* **Packages & Files:** `ui/tests/test_m62_ui.cpp`, `ui/tests/CMakeLists.txt`, no product change.
* **Deliverables:** deterministic fake bridge payloads for active/available/seeding rows; assertions on tab contents, counts and copy; `m36_ui`/`m61_ui`/`m24_1_ui` stay green.
* **Verification:** `m62_ui` (new), the full offscreen suite, `make verify`.

### UI Milestone 63: Source Search Policy & Unified External Search
* **Goal:** Make waiting for sources rational and predictable: a bounded wait before falling back to YouTube Music (silence is a bad experience), a **parallel** search across every enabled addon including YouTube, and one unified external-search action instead of a dedicated "Search YouTube Music" button — priority decides which source is used, not whether a provider is searched.
* **Dependency:** UI M60 budgets (measured, configurable) and UI M35 progressive rendering. No core change expected; if the daemon fan-out cannot be made parallel without one, that part becomes a core follow-up.
* **Packages & Files:** `go/internal/app/router.go` (`stream.resolve`/`album.sources.resolve` fan-out and deadline), `go/internal/app/album_sources.go`, `go/internal/resolvers/` (provider scheduling), `go/internal/config/settings.go` (budget knobs, if a new one is needed), `ui/qml/views/SourcesView`/now-playing sources panel (single action), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:**
  * Fan-out starts every enabled provider (including YouTube) within the same budget window; priority only ranks candidates after they arrive. A provider that answers late is appended while the panel is open (M60 rule preserved).
  * A documented maximum silence before YouTube playback is attempted directly (no source found yet), with an explicit "searching / playing from YouTube" state instead of a silent wait; the value is measured, not guessed.
  * One external-search control replaces the dedicated YouTube button; it is disabled/greyed with an explanation when the source is disabled, and it never duplicates an automatic in-flight search.
  * Degradations: no addons enabled, daemon offline, YouTube disabled, all providers slow — each with copy and no double search.
* **Verification:** `TestM63FanOutStartsAllEnabledProvidersIncludingYouTube`, `TestM63YouTubeFallbackHonorsMaxSilence`, `TestM63SingleExternalSearchActionNoDuplicate`, offscreen `m63_ui` (plus `m60_ui`, `m35_ui`, `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.
* **Contract refinement (landed):** fan-out is one window for tracks and albums (the early/YouTube/late staging is gone); `stream.resolve` adds `fallback`, `stop_reason` (`complete|skipped|deadline|canceled`), `max_silence_ms`, `first_candidate_ms`, `first_playable_ms`; `stream.openCandidate` adds `hedge_candidate`/`deadline_ms`/`resolve_token` and returns `hedge_used`/`hedge_reason`/`play_notice`; the play resolve carries a token, publishes its candidates and is single-flighted per canonical track; `stream.openCandidate` is bounded by the silence ceiling even without a client deadline; the ceiling is derived, not configured — `clamp(track_source_budget_sec + clamp(budget/2, 3, 8), 12, 40)` = 15 s at the default; the dedicated "Search YouTube Music" button and the generic addon button are replaced by one action scoped to `ui/qml/components/SourcesPanel.qml` (SPEC's `ui/qml/views/SourcesView` path never existed).


### UI Milestone 64: Playback Comforts (Sleep Timer, Speed, Silence Skip)
* **Goal:** Close the everyday listening gaps: a sleep timer (end of track or after N minutes, with a gentle fade), playback speed (0.5×–2×, persisted per device), and optional silence skipping, all in the player UI without touching the library.
* **Packages & Files:** `go/internal/app/` (timer/speed state over the existing playback-state store), `go/internal/config/settings.go` (`[playback]` speed/silence defaults), `ui/cpp/` (rate + silence-skip in the audio backends), `ui/qml/components/PlayerBar.qml`, `NowPlayingSheet.qml`, `SettingsView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** sleep timer with countdown, cancel and "end of track" mode; speed control that survives track changes and restarts at 1× unless persisted; silence skip with an explanatory toggle; all controls accessible (names/descriptions) and hinted; no audio artifacts at speed changes; timer stops playback cleanly, never the daemon.
* **Backend support:** silence skip is implemented by the libmpv backend with FFmpeg's `silenceremove` filter. Qt Multimedia has no audio-filter graph, so the Qt fallback keeps the persisted preference, disables the control and explains that the feature requires libmpv; speed and the sleep timer work on both backends.
* **Verification:** `TestM64SleepTimerStopsAtDeadlineAndEndOfTrack`, `TestM64SpeedPersistsAndResetsOnRestart`, `TestM64SilenceSkipToggle`, offscreen `m64_ui` (plus `m21_ui`/`m43_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 65: Smart Playlists & Personal Queue Editing
* **Goal:** Make playlists behave like users expect: rule-based smart playlists that update themselves, folders, and a personal queue that can be reordered, "play next"-ed, saved as a playlist and restored — reusing the party-queue patterns rather than a second queue engine.
* **Packages & Files:** `go/internal/library/` (smart-playlist rules + evaluation), `go/internal/app/` (`playlists.smart.*`, `playback.queue.*` commands), `ui/qml/views/LibraryView.qml`, `ui/qml/components/QueuePanel.qml`, `PlaylistDialog.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** rules over genre/year/rating/last-played/source/availability with an explainable preview count; deterministic ordering and limits; folders; queue reorder/remove/play-next and "save queue as playlist"; no duplicate queue implementations between personal and party playback; offline-safe and empty-state copy.
* **Verification:** `TestM65SmartPlaylistRulesAndPreview`, `TestM65SmartPlaylistUpdatesOnLibraryChange`, `TestM65QueueReorderPlayNextSave`, `TestM65QueueRestoresAfterRestart`, offscreen `m65_ui` (plus `m31_ui`/`m56_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make verify`.

### UI Milestone 66: Casting & Output Devices
* **Goal:** Play on the best speaker/TV in the room: an output-device picker for DLNA renderers (via Core M34) and, where the platform allows, Chromecast/AirPlay, handing off the current stream without duplicating downloads.
* **Packages & Files:** `go/internal/app/` (device discovery/selection), `ui/cpp/` (platform cast integrations behind a capability interface), `ui/qml/components/CastPicker.qml`, `PlayerBar.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** discover/select/stop a renderer; hand off the current playback with position; fall back to local output on failure with a clear message; no simultaneous double playback; capability-gated UI when no backend exists; tests with a fake renderer backend.
* **Verification:** `TestM66CastHandoffKeepsPosition`, `TestM66CastFailureFallsBackLocally`, `TestM66NoDuplicatePlayback`, offscreen `m66_ui` (plus `m21_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.1: Chromecast Backend (Casting, part 2)
* **Goal:** Let the output picker cast to Chromecast/Google TV devices as well as DLNA renderers, reusing a proven Go CASTV2 implementation instead of writing the protocol, while keeping the M66 handoff, single-owner and fallback guarantees.
* **Packages & Files:** `go/internal/cast/chromecast/` (mDNS discovery and CASTV2 session over `github.com/vishen/go-chromecast/cast`), `go/internal/app/cast.go` (device kind, per-backend capability gate, session dispatch), `ui/cpp/cast_backend.*` (one Go-backed backend for both device kinds; AirPlay stays unavailable), `ui/qml/components/CastPicker.qml` (device-kind label), `ui/tests/`.
* **Deliverables:** discover Chromecast devices on the LAN and list them beside DLNA renderers; hand off the current library track with its position and title/artist/album metadata through the Default Media Receiver; pause/resume/seek/stop; the same loss, end-of-track and local-fallback semantics with no simultaneous double playback; casting works with the media server's DLNA face off. No core change by default; a CORS header on the M34 `/media/` route is conditional on real-device validation and requires explicit approval plus a registered core milestone. Tests use a fake CASTV2 transport so no test needs a device.
* **Verification:** `TestM66_1ChromecastHandoffKeepsPosition`, `TestM66_1ChromecastFailureFallsBackLocally`, `TestM66_1ChromecastLostAndEnded`, `TestM66_1ChromecastDiscoveryAndGate`, offscreen `m66_1_ui` (plus `m66_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.2: Chromecast Opt-out
* **Goal:** Keep Chromecast casting on by default while letting users turn it off in Settings, without disabling DLNA renderers or the media server.
* **Packages & Files:** `go/internal/config/settings.go` (`cast.chromecast_enabled`, default true), `go/internal/app/cast.go` and `router.go` (capability gate, discovery, cached devices, stale prepare, immediate invalidation), `ui/qml/views/SettingsView.qml`, `ui/qml/components/SettingsHelp.qml`, `ui/qml/components/HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** an "Enable casting to Chromecast and Google TV devices" switch, on by default and persisted; when off, no mDNS browse, no Chromecast rows (including cached ones), the gate reports `chromecast_disabled` (`cast_disabled` when DLNA is also off), and a stale prepare token cannot start; DLNA keep working; the change applies immediately without restart.
* **Verification:** `TestM66_2ChromecastEnabledByDefault`, `TestM66_2ChromecastDisabledGatesAndHidesDevices`, `TestM66_2ChromecastDisabledKeepsDLNA`, `TestCastChromecastEnabledDefaultAndRoundTrip`, `m24_1_ui` (hint coverage), `m66_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.3: Casting Settings
* **Goal:** Make the Chromecast opt-out easy to find and let the client's casting path work out of the box with the Core M34.2 media-server defaults.
* **Packages & Files:** `ui/qml/views/SettingsView.qml` (dedicated Casting card), `ui/qml/components/SettingsHelp.qml`, `go/internal/app/cast.go` (opt-out copy), tests.
* **Deliverables:** the "Enable casting to Chromecast and Google TV devices" switch moves out of the playback card into a dedicated **Casting** section above Playback, on by default; the help text explains that the LAN media server is enabled by default and how to turn it off in peerpolisd; the opt-out copy points to Settings → Casting; discovery, handoff and gate behavior are unchanged.
* **Verification:** `m24_1_ui` (hint/help coverage), `m66_1_ui`, `TestM66_2*`, the full ctest suite, `make release-check`, `make verify`.

### UI Milestone 66.4: Cast Queue & Remote Control
* **Goal:** Keep playback on the cast device across the whole queue, map the local transport controls to the renderer, and never resume local audio when the remote may still be playing.
* **Packages & Files:** `go/internal/cast/chromecast/` (BUFFERING handoff, confirmed STOP), `ui/cpp/audio_controller.*` (silent queue advance and `castStreamReady`), `ui/cpp/cast_controller.*` (queue continuation, remote next/previous, repeat-one), `ui/tests/`.
* **Deliverables:** a receiver that accepts LOAD but is still BUFFERING counts as a successful handoff (no false failure, no local resume); a failed handoff sends STOP/CLOSE and reports `renderer_maybe_playing` when the stop cannot be confirmed (the UI keeps local audio paused); end-of-track advances the queue on the same cast device (repeat-one replays the current track, queue end stops the cast); Next/Previous are remote while casting; shuffle/repeat drive the queue selection; the local player never starts while the queue advances for the cast.
* **Verification:** `TestM66_4BufferingStartIsAccepted`, `TestM66_4RejectedLoadStopsRemote`, `TestM66_4UnconfirmedStopReportsMaybePlaying`, offscreen `queueContinuesOnTrackEnd`, `nextStaysRemote`, `repeatOneReplaysCurrent`, `maybePlayingDoesNotResumeLocal` (`m66_1_ui`), updated `m66_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.5: Cast Non-Library Tracks
* **Goal:** Cast the track that is playing locally even when it is not in the shared library (YouTube, torrent or external source), using the core M34.3 cast stream proxy.
* **Packages & Files:** `go/internal/app/cast.go` (prepare fallback and proxy registration), `go/internal/daemon/library.go` (`RegisterCastStream` wrapper), `ui/cpp/audio_controller.*` (current stream URL and content type), `ui/cpp/cast_controller.*` and `cast_backend.cpp` (carry them into prepare), tests.
* **Deliverables:** when the library resolve fails but the player has a stream URL, `cast.prepare` registers it through the core, builds the LAN `/cast/<token>` URL and casts with the title/artist/album metadata; library tracks keep using `/media/<id>`; the core only exposes the daemon's own `/stream/` URLs; the receiver plays the exact source the local player is using.
* **Verification:** `TestM66_5NonLibraryTrackUsesCastProxy`, `nonLibraryTrackCarriesStreamUrl` (`m66_1_ui`), the core `TestM34_3*`, the full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.6: Cast Discovery & Media URL Fixes
* **Goal:** Fix Chromecast names containing accents, keep every discovered device across refreshes, and hand the receiver a media URL that is reachable from its own subnet.
* **Packages & Files:** `go/internal/cast/chromecast/discovery.go` (DNS TXT unescape, 5 s window), `go/internal/app/cast.go` (fresh-device grace, media base by subnet for the cast stream proxy), tests.
* **Deliverables:** `fn`/`md`/instance TXT values are decoded from the DNS `\DDD` decimal escapes (e.g., "Escritório" instead of `Escrit\195\179rio`); discovery browses 5 s and keeps devices seen in the last 90 s when a refresh misses them; the cast stream proxy URL uses the LAN interface on the target device's /24 instead of the first URL (hosts with virbr0/VPN interfaces were handing TVs an unreachable address).
* **Verification:** `TestM66_6DiscoveryUnescapesTXTBytes`, `TestM66_6DiscoveryKeepsFreshDevices`, `TestM66_6MediaBaseMatchesDeviceSubnet`, `TestM66_5NonLibraryTrackUsesCastProxy`, the full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.7: Connect-first Casting
* **Goal:** Selecting a cast device connects immediately, even with nothing playing; the device stays connected and receives every track the user plays afterwards, Spotify-style.
* **Packages & Files:** `go/internal/cast/chromecast/session.go` (`Connect`/`Load` and a receiver that survives track end), `go/internal/cast/session.go` (DLNA shims), `go/internal/app/cast.go` (`cast.connect`, load-on-connected), `ui/cpp/cast_backend.*`, `ui/cpp/cast_controller.*`, `ui/tests/`.
* **Deliverables:** `cast.connect` launches the Default Media Receiver without media; picking a device no longer requires a loaded/playing track and no longer shows "Wait until the track starts playing"; the device stays connected after a track ends and after the queue ends; the next track the user plays is loaded on the same session (no receiver relaunch); `cast.stop` disconnects.
* **Verification:** `TestM66_7ConnectThenLoadKeepsSession`, `TestM66_7ConnectCommandThenStartLoads`, offscreen `connectFirstThenPlayStarts` (`m66_1_ui`), the full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.8: Cast Load Reliability & Fast Discovery
* **Goal:** Keep a connected-but-idle receiver usable until the first track, and list Chromecast devices as fast as native cast apps.
* **Packages & Files:** `go/internal/cast/chromecast/session.go` (receiver health check before `LOAD`, one retry, longer LOAD budget, idle reason in the error), `go/internal/app/cast.go` (1.5 s first mDNS pass plus a background pass that emits `cast.devices`), `ui/cpp/cast_backend.cpp` (devices event), `ui/cpp/cast_controller.cpp` (surface the core error message), tests.
* **Deliverables:** before every `LOAD` the receiver is checked and relaunched/reconnected when it closed while idle; a rejected first `LOAD` is retried once; the error carries the receiver's idle reason; the picker shows fast responders after ~1.5 s and pushes late arrivals through `cast.devices` without reopening; the failure toast shows the core's message instead of only the generic copy.
* **Verification:** `TestM66_8LoadRelaunchesClosedReceiver`, `TestM66_8LoadRetriesRejectedOnce`, `TestM66_8BackgroundDiscoveryMerges`, the full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.9: Cast Session Ownership & Device Retention
* **Goal:** Keep the renderer as the single owner once connected, keep the device visible much longer, and make the local transport and progress bar follow the TV.
* **Packages & Files:** `go/internal/app/cast.go` (active kind across track end, 300 s/600 s retention, position events), `go/internal/cast/chromecast/session.go` (poll position events, five-failure tolerance), `ui/cpp/cast_controller.cpp` (idle-but-connected status keeps ownership; active/paused status refreshes position), tests.
* **Deliverables:** discovered devices stay 300 s after their last sighting, 600 s while they own the live cast; a connected idle receiver keeps local controls routed to the renderer and the progress bar follows the TV's position on every poll; `cast.status` after end-of-track still reports the connected Chromecast; up to five transient poll failures no longer drop the session.
* **Verification:** `TestM66_9DeviceRetentionWindows`, `TestM66_9StatusKeepsSessionAfterTrackEnd`, `TestM66_9PollerPublishesPosition`, offscreen `idleConnectedStatusKeepsOwnership` (`m66_1_ui`), the full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 66.10: Reliable Chromecast Discovery (RFC 6762 Stateful mDNS + Avahi D-Bus)
* **Goal:** Discover every Chromecast and Google TV on the LAN as reliably as Android — fixing dual-stack IPv6-first suppression, split-packet mDNS drops, single-query loss, and unselectable stale TV rows — without adding CGo.
* **Packages & Files:** `go/internal/cast/chromecast/` (`mdns_browser.go`, `avahi_linux.go`, `avahi_other.go`, `discovery.go`, `discovery_test.go`), `go/internal/app/cast.go` (lifecycle-bound continuous cache, subnet-mask-aware `pickCastMediaBase`, reachable-any `LANURL` gate), `ui/qml/components/CastPicker.qml` (recently-seen devices stay selectable), `ui/tests/test_m66_1_ui.cpp`. **No core change, no proto change, no migration.**
* **Deliverables:** replace `libp2p/zeroconf/v2` for Chromecast with a continuous, lifecycle-managed pure-Go RFC 6762 mDNS browser (`miekg/dns` + `golang.org/x/net/ipv4`/`ipv6`, already in `go.mod`) that merges `PTR`/`SRV`/`TXT`/`A`/`AAAA` across packets with case-insensitive DNS names, sends active `SRV`/`TXT`/`A` follow-ups for `PTR`-only replies, sends `QU`+`QM` bursts at 0/300/1000 ms, binds with `SO_REUSEPORT` where supported, runs IPv4 independently of IPv6 join failures, and logs/surfaces bind errors; add an opportunistic pure-Go Linux Avahi D-Bus listener (`godbus/dbus/v5`, already in `go.mod`, zero CGo) decoding raw UTF-8 TXT bytes without double-unescaping; merge IPv4 and IPv6 records per normalized device ID (stripping hyphens before 32-hex validation), never suppressing IPv4 when global-unicast IPv6 arrives first, strongly preferring IPv4 and accepting global-unicast IPv6 only when inside a local host interface prefix; update device IP/Addr in place on IP change; keep recently-seen devices past their 120 s mDNS TTL clickable in `CastPicker.qml` with a `"Recently seen"` indicator instead of disabling the row; match media server `LANURLs` against real host subnet masks before falling back to `/24` and probe all advertised `LANURLs` in `evaluateGate`.
* **Verification:** `TestM66_10IPv6FirstGlobalUnicastDoesNotSuppressIPv4`, `TestM66_10MDNSAssemblesSplitPacketGoogleTV`, `TestM66_10MDNSQueriesSRVAndAForPTROnlyReply`, `TestM66_10MDNSIPv4WorksWhenIPv6Unavailable`, `TestM66_10AvahiTXTDecodesRawUTF8WithoutDoubleUnescape`, `TestM66_10DeviceIPChangeUpdatesInPlace`, `TestM66_10StaleDeviceRemainsSelectable`, offscreen `m66_1_ui`/`m66_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 66.10.1: Universal Cast Source Resolution & Client Local Media Feeder
* **Goal:** Make every playable track, album, or playlist cast transparently regardless of where its bytes were downloaded or stored (daemon library, daemon stream, client offline pins `deliberate`/`auto_cache`/`prefetch`, client local library mirror, or restored/paused queue), eliminating the orange `"not in your shared library"` and `"can't be cast right now"` failures without touching `peerpolis/`.
* **Depends on:** UI M66.10 (landed `0.116.0`, `22b3094`); Core M34.4 (landed `0.64.0`, `3ce3f11`). **No core change, no proto change, no migration.**
* **Packages & Files:** `go/internal/cast/local_server.go` (new pure-Go lazy read-only LAN-only token-gated HTTP/1.1 Range+CORS media feeder for verified client-owned files), `go/internal/resolvers/types.go` + `resolver.go` (add & populate `StreamCandidate.ContentID`), `go/internal/app/cast.go` + `router.go` (4-tier universal `prepare`: daemon `/media/` → daemon `/cast/` → client `/client-cast/` via `OfflinePinStore`/`MirrorStore`; offline-capable Chromecast `evaluateGate` when local media exists; relaxed `matchManifest`; updated copy), `ui/cpp/audio_controller.h/.cpp` (`m_streamContentId`, `resolveCurrentTrackForCast()`), `ui/cpp/cast_controller.h/.cpp` + `cast_backend.cpp` (wire `AudioCastPlayer` → `AudioController::castStreamReady`; pass `content_id`/`pieces_root`/`candidate_id`/`track_key`/`recording_mbid`; auto-resolve when `currentStreamUrl()` is empty), `ui/qml/components/CastPicker.qml` (updated accessible copy), `ui/tests/` (including real `AudioController` + `AudioCastPlayer` + `CastController` test).
* **Deliverables:** `StreamCandidate.ContentID` populated for daemon library and offline-pin candidates and propagated through `AudioController` → `CastController` → `cast.prepare`; lazy read-only LAN-only `cast.LocalMediaServer` (`/client-cast/<128-bit-token>`, 2 h TTL, 64-entry cap, RFC 9110 Range, full media CORS, LAN peer guard, 90 s write-stall deadline, zero 30 s body cap, accurate MIME inference) serving **only** Go-verified `OfflinePinStore` / `MirrorStore` regular files after `filepath.EvalSymlinks` containment verification (never accepting arbitrary paths from QML/C++/HTTP); offline-capable `evaluateGate` letting locally stored tracks cast even when `peerpolisd` is disconnected or `[mediaserver]` is disabled; `AudioCastPlayer` forwarding `AudioController::castStreamReady` and `CastController::startCast` auto-resolving paused/restored tracks (`stream_url == ""`) silently without local audio; relaxed `matchManifest` handling album-edition mismatches and duplicate versions cleanly; removal of library-only orange copy.
* **Verification:** `TestM66_10_1LocalMediaServerRangeCORSAndLANGuard`, `TestM66_10_1DaemonLibraryFileURLPropagatesContentID`, `TestM66_10_1ClientOfflinePinCastsViaLocalFeeder`, `TestM66_10_1ClientMirrorCastsWhenDaemonOffline`, `TestM66_10_1ClientLocalFeederRejectsArbitraryPath`, `TestM66_10_1MatchManifestHandlesMissingAlbumAndDuplicates`, `TestM66_10_1PausedRestoredTrackAutoResolvesAndCasts`, offscreen `m66_1_ui`/`m66_ui`/`m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 66.11: CASTV2 Session Stability, Single-Owner State & Full Control Routing
* **Goal:** Keep Chromecast sessions alive across playback, pause, and track switches; eliminate simultaneous local+TV playback; fix connect-first, Next/Previous, and track selection in production; and route every UI/OS transport control to the active cast session.
* **Depends on:** UI M66.10.1 (shared `app/cast.go`, `cast_controller.*`, `audio_controller.*`, `CastPicker.qml`); pairs with Core M34.4 for >30 s non-library streaming.
* **Packages & Files:** `go/internal/cast/chromecast/transport.go` (new thin context-aware CASTV2 TLS transport with 5 s `PING` / 15 s `PONG` heartbeat and immediate EOF propagation), `go/internal/cast/chromecast/session.go` (`CLOSE`/`RECEIVER_STATUS`/`LOAD_FAILED`/`LAUNCH_ERROR` handling, 12 s launch timeout / 15 s connect budget, 3-poll grace on transient empty `MEDIA_STATUS`, in-session `Load` replacement across `Idle`/`Active`/`Paused`, `mediaSessionId` guard, 1× bounded reconnect), `go/internal/cast/session.go` (normalize DLNA transport token to `"PAUSED"`), `go/internal/app/cast.go` (`activeSession` honors `chrome.Connected()`, `cast.status` includes `connected`, in-session track switch without `cast.stop("queue")`), `ui/cpp/cast_controller.h/.cpp` (wire `AudioCastPlayer` → `AudioController::castStreamReady`, orthogonal `discovering` bool, generation-tagged `cast.status`, in-session `next()`/`previous()`, safe `lost` leaving local paused), `ui/cpp/audio_controller.cpp` (cast-aware `playTrack`/`playTrackList`/`playQueueItem` + `m_castActive` guard in `applyResolvedStream`), `ui/cpp/mpris_controller.cpp`, `tray_controller.cpp`, `ui/qml/Main.qml` (remove `CastPicker.onPanelClosed -> refresh()` race), `CastPicker.qml`, `CastStatusChip.qml`, `MiniPlayer.qml`, `NowPlayingSheet.qml`, `views/FullscreenLyrics.qml`, `ui/tests/` (including real `AudioController` + `AudioCastPlayer` + `CastController` integration test). **No migration.**
* **Deliverables:** outbound CASTV2 `PING`/`PONG` heartbeat keeping idle/paused sessions alive and detecting TLS EOF immediately; `CLOSE`, `RECEIVER_STATUS`, `LAUNCH_ERROR`, and `LOAD_FAILED` (`detailedErrorCode`) handled explicitly; transient empty `MEDIA_STATUS` absorbed without closing the TV receiver; seamless in-session `LOAD` for Next/Previous/track clicks without tearing down `CC1AD845`; `AudioCastPlayer` forwarding `castStreamReady`; clicking tracks while connected-idle resolves silently and casts without local audio; `applyResolvedStream` never calls `m_backend->play()` while `m_castActive`; stale `cast.status` and picker close never forget an active cast; `lost` attempts 1 bounded reconnect and otherwise leaves local playback **paused** (never auto-playing simultaneously with the TV); canonical `"PLAYING"`/`"PAUSED"`/`"BUFFERING"`/`"IDLE"` tokens across DLNA, Chromecast, `CastPicker`, and `CastStatusChip`; `MiniPlayer`, `NowPlayingSheet`, `FullscreenLyrics`, Tray, and MPRIS routed to `CastController` while casting.
* **Verification:** `TestM66_11HeartbeatPingsAndDetectsDeadSocket`, `TestM66_11TransientEmptyMediaStatusDoesNotCloseReceiver`, `TestM66_11InSessionLoadReplacesTrackWithoutClosingReceiver`, `TestM66_11LoadFailedSurfacesDetailedErrorCode`, `TestM66_11RealAudioCastPlayerForwardsStreamReady`, `TestM66_11NextAndPreviousKeepChromecastSessionAlive`, `TestM66_11StaleStatusAndPickerCloseNeverForgetActiveCast`, `TestM66_11LostNeverTriggersSimultaneousLocalPlayback`, `TestM66_11ChromecastPausedStateReflectedInPickerAndChip`, `TestM66_11AllControlSurfacesRouteToCast`, offscreen `m66_1_ui`/`m66_ui`/`m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 66.12: Cast Cover Art, Rich Metadata & Redacted Diagnostics
* **Goal:** Display album cover art and full track metadata on Chromecast/Google TV and DLNA renderers across all three cast source tiers (daemon library `/media/tr<hash>`, daemon loopback proxy `/cast/<token>`, and client local media feeder `/client-cast/<token>`), preserve accurate `Content-Type` inference, degrade gracefully on older daemons (`< Core M34.4`), and expose strictly redacted cast diagnostics.
* **Depends on:** Core M34.4 (proto mirror already pinned to `3ce3f11` with `art_bytes`/`art_mime`/`art_path` and `/art/tr<hash>`), UI M66.10.1 (`content_id`/`pieces_root` propagation already landed in `c4221e2`), and UI M66.11 (`7367c00`).
* **Packages & Files:** `go/internal/cast/didl.go` (`ArtURL`, `AlbumArtist`, `TrackNumber`, `<upnp:albumArtURI>`, `<upnp:originalTrackNumber>`, `InferAudioMIME`, `ValidateCoverImageBytes`, `MaxCastCoverBytes = 512 KiB`), `go/internal/cast/local_server.go` (`RegisterArt` size & JPEG/PNG/WebP magic-byte enforcement), `go/internal/cast/chromecast/session.go` (`MusicTrackMediaMetadata` with `metadataType: 3`, `albumName`, `albumArtist`, `subtitle`, `trackNumber`, `images[]`, `duration`, accurate `Content-Type`, `Session.DiagnosticsSnapshot()`), `go/internal/cast/chromecast/discovery.go` & `mdns_browser.go` (`MDNS.DiagnosticsSnapshot()` with interface names only and sanitized error codes), `go/internal/app/cast.go`, `router.go`, `identity_diagnostics.go`, `diagnostics_bundle.go` (3-tier `/art/tr<hash>` + `/cast-art/<token>` + `/client-art/<token>` artwork resolution with `EvalSymlinks` `ArtworkDir` containment, old-daemon fallback, and strictly redacted `CastDiagnosticsDTO` / `bundleCast`), `ui/cpp/cast_backend.cpp`, `cast_controller.h/.cpp`, `audio_controller.cpp`, `ui/qml/views/DiagnosticsView.qml` (read-only redacted Casting status card), `ui/tests/`. **No proto change, no migration.**
* **Deliverables:** Chromecast `LOAD` carries `metadataType: 3`, `title`, `artist`, `albumName`, `albumArtist`, `subtitle`, `trackNumber`, `duration`, and `images: [{url}]` pointing to `/art/tr<hash>` (Tier 1), `/cast-art/<token>` (Tier 2, bounded ≤ 512 KiB JPEG/PNG/WebP), or `/client-art/<token>` (Tier 3 offline/local feeder); DLNA DIDL emits `<upnp:albumArtURI>` and `<upnp:originalTrackNumber>` while keeping `parentID="-1"`; accurate `Content-Type` inferred from stream MIME/codec/extension instead of defaulting to `"audio/mpeg"`; redacted cast diagnostics (`diagnostics.get`, `diagnostics.bundle.preview`/`save`, and read-only `DiagnosticsView.qml` card showing Avahi/mDNS backend status, interface names, device counts, daemon/client media port hints, and last error code + detailed error code with zero paths, URLs, tokens, device names, or LAN IPs); graceful degradation on older daemons (< Core M34.4).
* **Verification:** `TestM66_12ChromecastLoadIncludesAlbumNameAndCoverArt`, `TestM66_12NonLibraryCastRegistersArtAndAccurateMime`, `TestM66_12DIDLIncludesAlbumArtURI`, `TestM66_12CastDiagnosticsRedactsURLsAndPaths`, `TestM66_12OldDaemonDegradesWithoutArtPath`, offscreen `m66_1_ui`/`m66_ui`/`m25_ui`/`m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 66.13: Chromecast Cold-Start Resilience, Control Sync Self-Healing & Cast Log Observability
* **Goal:** Make first-attempt casting to a sleeping/cold Google TV succeed reliably, eliminate false-positive `"The TV may still be playing..."` errors via verify-and-adopt + receiver-level `STOP(sessionId)` recovery, keep transport controls and progress bars permanently in sync across end-of-track auto-advances and brief disconnects, and log every cast toast and lifecycle transition (strictly redacted) into stderr, the rotated debug log file, the in-app Debug screen, and `diagnostics.bundle`.
* **Depends on:** UI M66.12 (`1975120`).
* **Packages & Files:** `go/internal/cast/chromecast/transport.go` (bounded dial retry on cold TV wake-up), `go/internal/cast/chromecast/session.go` (extended cold launch/load budgets, `receiverSessionID` tracking, verify-before-rollback `GET_STATUS` adoption + 1× recovery `LOAD` + receiver-level `STOP(sessionId)` before `renderer_maybe_playing`, `mediaSessionID`/`activeMediaSessionID` reset on track boundaries, single-owner `ensurePollLoopLocked()` across `Load`/unsolicited `MEDIA_STATUS`/reconnect, 15 s post-load empty-status grace + idle event notification, self-healing `sendMedia()` with `GET_STATUS` resync + 1× retry, structured redacted logging via `SetLogger`), `go/internal/cast/chromecast/casttest/fake_conn.go`, `go/internal/app/cast.go` (cold `45s` vs warm `25s` `cast.start` and `30s` `cast.connect` budgets, `duration_ms` on `cast.start` reply, structured redacted lifecycle logging), `ui/cpp/main.cpp` (`peerpolis.cast` logging category → `source="cast", component="Cast"`), `ui/cpp/cast_backend.h/.cpp` (`started` carries `duration_ms` + `transport`, `transportFailed` signal + resync on `cast.transport` `ok: false`), `ui/cpp/cast_controller.h/.cpp` (log every `setNotice`/toast and lifecycle event to `peerpolis.cast`, severity-bearing `toastRequested`, `BUFFERING`/`IDLE` `togglePlayPause` handling, seamless device switching, stale `ended` guard during transitions, live-state re-adoption), `ui/qml/Main.qml` (toast severity), `ui/qml/components/PlayerBar.qml` (`playDurationMs` fallback + `seekSlider.enabled` bound to `playDurationMs > 0` + `BUFFERING` active state), `MiniPlayer.qml`, `NowPlayingSheet.qml`, `views/FullscreenLyrics.qml`, `ui/tests/`. **No core change, no proto change, no migration.**
* **Deliverables:** first-attempt cold TV wake/launch/load completes cleanly within phase-aware budgets (`30s` connect / `45s` cold start / `25s` launch / `15s` load + dial retry) while unreachable hosts still fail fast on TCP dial; `LOAD` timeout probes `GET_STATUS` to adopt live TV playback or retry once on idle and uses receiver-level `STOP(sessionId)` so `renderer_maybe_playing` only triggers when a receiver is genuinely silent/unconfirmable (preserving zero simultaneous playback); seamless one-click switching between cast devices in `CastPicker`; `mediaSessionID`/`activeMediaSessionID` reset per track and `ensurePollLoopLocked()` guarantee progress bars and Play/Pause/Seek stay live after end-of-track auto-advance and socket reconnects; `sendMedia()` and `GoCastBackend` self-heal drifted session IDs instead of silently dropping clicks; `BUFFERING` and connected-`IDLE` Play clicks work intuitively; `seekSlider` stays enabled when `castController.durationMs > 0`; every cast toast and lifecycle transition is recorded under `peerpolis.cast` / Go `slog` with zero paths, URLs, or tokens.
* **Verification:** `TestM66_13ColdTVLaunchWithinExtendedBudget`, `TestM66_13LoadTimeoutAdoptsLivePlaybackInsteadOfMaybePlaying`, `TestM66_13IdleLoadTimeoutConfirmsReceiverStopNoFalseMaybePlaying`, `TestM66_13TrackEndAutoAdvanceResetsMediaSessionIDAndSyncsProgress`, `TestM66_13ReconnectAndUnsolicitedPlayingRestartPollLoop`, `TestM66_13TransportSelfHealsMissingMediaSessionID`, `TestM66_13CastLogsLifecycleAndRedactsSecrets`, offscreen `m66_1_ui`/`m66_ui`/`m25_ui`/`m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 67: Library Curation UI
* **Goal:** Let users fix their library without leaving the app: edit tags/artwork, review duplicate groups and merge them, and export playlists — consuming Core M36 and reusing the existing client-side `library.playlists.export` (M3U/JSON) instead of adding a core surface.
* **Packages & Files:** `ui/qml/views/LibraryView.qml`, new `ui/qml/components/TagEditDialog.qml` and `ui/qml/components/DuplicateReviewDialog.qml`, `go/internal/daemon/` RPC wrappers, `go/internal/app/` commands, `HintRegistry.qml`, `ui/tests/test_m67_ui.cpp`.
* **Deliverables:** per-field tag editing with validation and a diff preview before write (metadata-only, never rewriting media bytes); artwork replace/remove; duplicate groups with side-by-side comparison and a conservative merge that confirms before deleting; reuse of the existing client playlist export (M3U/JSON) in the curation flow; every destructive action confirmed and reversible where possible; capability-gated when the daemon is older (`library_curation` probe + clear message).
* **Verification:** `TestM67TagEditPreviewAndCommit`, `TestM67DuplicateReviewMerge`, `TestM67PlaylistExport`, offscreen `m67_ui` (plus `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 68: Desktop Integration & Update Safety
* **Goal:** Make the app a good desktop citizen: tray icon/mini player, OS notifications for finished downloads and playback errors, an update check against signed packages, and a user-triggered diagnostics bundle (with opt-in crash reporting).
* **Packages & Files:** `ui/cpp/` (tray, notifications, updater capability), `ui/qml/Main.qml`, `SettingsView.qml`, `go/internal/app/` (update check metadata, diagnostics export), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** tray with show/hide/play-pause/quit and a mini player; notifications only for actionable events (no spam); update check with version/channel/signature status and a manual "download page" action (no silent install); diagnostics bundle export (redacted) with a preview; opt-in crash report, off by default.
* **Verification:** `TestM68TrayActionsAndMiniPlayer`, `TestM68NotificationsOnlyForActionableEvents`, `TestM68UpdateCheckNoSilentInstall`, `TestM68DiagnosticsBundleRedacted`, offscreen `m68_ui`, plus the dedicated C++/QML suites `m68_desktop`, `m68_notifications` and `m68_crash`; `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.
* **Scope note:** the tray icon, mini player and desktop notifications target the Linux desktop (X11/Wayland, AppImage and Flatpak). On platforms without a system tray the settings explain the degradation, closing the window quits, and in-app messages remain; the update check and the local diagnostics/crash artifacts work on every desktop build.

### UI Milestone 69: Migration & Interop
* **Goal:** Lower the switching cost: import an existing library from Spotify/YouTube Music exports (JSON/CSV/links) through the existing M57/M59 pipelines, export M3U/JSON playlists, and offer a guided "bring your library" wizard.
* **Packages & Files:** `go/internal/library/` (import adapters), `go/internal/app/` (`library.import.*` commands), `ui/qml/components/MigrationWizard.qml`, `SettingsView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** adapters that map external rows to the M57 matching pipeline (exact keys first, no invented metadata); preview with matched/duplicate/unmatched counts; playlist export; wizard steps with back/skip and a final report; no network calls to streaming services without explicit user action.
* **Verification:** `TestM69SpotifyExportImportPreview`, `TestM69YouTubeMusicExportImportPreview`, `TestM69PlaylistExportRoundTrip`, offscreen `m69_ui` (plus `m57_ui`/`m59_1_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 69.1: Provider-ID Matching for Migration
* **Goal:** Close the M69 coverage gap for YouTube Music Takeout playlists: a row that has only a video id is matched exactly against the client's own `track_source_cache.youtube_video_id`, resolved to the local track, and imported with real local metadata; when it cannot be resolved it is reported as unmatched `metadata_missing` instead of being silently skipped. No network, no fuzzy matching, no invented metadata.
* **Schema & Packages:** Repairs the parallel-landing migration numbering by renaming `024_migration_interop.sql` to `025_migration_interop.sql`, and adds `026_provider_id_matching.sql` (partial index on `track_source_cache.youtube_video_id`). `go/internal/library/` (`track_source_cache.go`, `playlist_import.go`, `playlist_import_match.go`, `import_youtube_takeout.go`, `import_spotify.go`, tests), `go/internal/app/` (command test only), `ui/qml/components/PlaylistImportDialog.qml` (tier label). No core or proto change.
* **Deliverables:** exact provider tier in the matcher order (MBID → `provider_id` → PeerPolis key → canonical metadata → `track_source_cache` normalized), applied only to `youtube_music` entries and only when the cached key exists in `liked_songs`/`playlist_tracks`; bounded `TrackSourceCache.LookupYouTubeVideo` (LIMIT 8, live rows, no `last_used_at` touch) sharing the existing 46-column row scan; Takeout rows without library CSV metadata become `MetadataMissing` candidates resolved by the provider tier or reported as `metadata_missing`; adapter entry indices are assigned so preview numbering is 1-based and stable; M57 preview gains the `Provider ID` tier label and the `metadata_missing` reason label.
* **Verification:** `TestM69_1ProviderIDMatchesYouTubeTakeoutPlaylist`, `TestM69_1ProviderIDRequiresLocalTrack`, `TestM69_1ProviderTierPrecedence`, `TestM69_1SpotifyProviderIDIgnored`, `TestM69_1LookupYouTubeVideoIgnoresExpiredAndFailed`, `TestM69_1LookupYouTubeVideoDedupesSources`, `TestM69_1LookupYouTubeVideoDoesNotTouchLastUsedAt`, `TestM69_1LookupErrorIsNonFatal`, `TestM69_1MetadataMissingIsUnmatched`, `TestM69_1MigrationNumbering`, `TestM69_1ProviderIndexExists`, `TestM69_1ExistingDatabaseRerunsRenamedMigration`, `TestM69_1ProviderCommandPreviewAndApply`, updated `TestM69YouTubeMusicExportImportPreview`, offscreen `m69_ui`/`m57_ui`/`m59_1_ui`/`m24_1_ui` green, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 69.2: Library Entity Migration (deferred)
* **Goal:** Import saved albums, followed artists and play history from Spotify/YouTube Music exports **only** when each row resolves to existing local catalog identity (release-group/artist MBID or an existing local key), so the app never fabricates catalog rows from names; unmatched rows are reported.
* **Status:** Registered, not implemented. Depends on a local-match-only policy for albums/artists (the M69 decision rejected name-keyed rows because `saved_albums`/`followed_artists` need MBIDs to open in the catalog UI) and on a dedupe key plus privacy review for play history.
* **Packages & Files (planned):** `go/internal/library/` (entity planners and stores), `go/internal/app/` (`library.import.*` entity fields), `ui/qml/components/MigrationWizard.qml` (entity review), `HintRegistry.qml`, `ui/tests/`.
* **Verification (planned):** `TestM69_2SavedAlbumsLocalMatchOnly`, `TestM69_2FollowedArtistsLocalMatchOnly`, `TestM69_2PlayHistoryDedupe`, `TestM69_2EntityPreviewCounts`, offscreen `m69_ui` (entity review).


### UI Milestone 70: Remote Playback Control of a Connected Client
* **Goal:** The client half of Core M38: attach this desktop player to the daemon's remote-control console as a consented, leased command target, so the M35 browser console can play/pause/next/prev/seek/volume it — and the player's own controls always win.
* **Dependency:** Core M38 (`AttachRemotePlayer`, `ListRemotePlayers` and the daemon-side registry) synced with `./scripts/sync-proto.sh ../peerpolis`; gated by the `remote_player` probe and the `[remote]` console enable flag.
* **Packages & Files:** `go/internal/daemon/` (bidi `AttachRemotePlayer` stream client, heartbeat, consent cache, command executor), `go/internal/app/` (`remote.player.*` status/consent commands), `ui/qml/views/RemoteControlView.qml` (optional client-side controller view), `SettingsView.qml` (console enable/LAN, consent prompts), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** register on startup when the remote console is enabled (device id/name/version/capabilities/state/grants), 5 s heartbeat, 15 s offline handling and reconnect superseding the old session; execute the Core M38 typed commands (`play`, `pause`, `play_pause`, `next`, `prev`, `seek`, `set_volume`) through `AudioController` with idempotent acks and honest terminal statuses; consent prompt for the `transport` and `volume` scopes, rate-limited, stored on this device as a bounded allow-list and cached by the daemon; owner input immediately preempts a controller lease; offline queue limited to `pause`/`set_volume` with TTL, expired entries reported and never applied; capability gate explaining an older daemon or disabled console; no new listener, token or credential.
* **Verification:** `TestM70AttachPlayerRegistersCapabilities`, `TestM70ConsentPromptAndGrant`, `TestM70CommandExecutionAcks`, `TestM70OwnerPreemptsController`, `TestM70OldDaemonCapabilityGate`, `TestM70ConsentGrantPersistsAndRevokes`, `TestM70ConsentRequestExpiryAndScopes`, `TestM70RemoteCommandsAreSensitive`, offscreen `m70_ui` (plus `m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 71: Cross-Device Continuity UI
* **Goal:** Surface Core M37.1: list the user's same-`UserKey` devices with last-seen/playing state, offer "Continue on this device" (track + queue + position), and prompt on launch — always paused until the user presses play, never taking over another device silently.
* **Packages & Files:** `go/internal/app/` (continuity commands over the additive `GetContinuityState` RPC), `go/internal/daemon/` (capability gate for older daemons), `ui/qml/components/ContinuitySheet.qml`, `ui/qml/components/ContinuityPrompt.qml`, `ui/qml/components/ContinuityConfirmDialog.qml`, `ui/qml/Main.qml` (launch prompt), `PlayerBar.qml` (devices entry point and continued-session chip), `SettingsView.qml` (per-device "never ask"), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** device list with `device_name`, last seen, fresh-playing marker (<5 min) and stale (>30 days) states explained; Continue resolves the track by `content_id` → `pieces_root` → `recording_mbid`, best-effort queue (skips unresolved items and reports), starts **paused**; confirmation when this device is already playing; "Not now"/"Never for this device"; capability gate when the daemon predates M37.1; no secrets or raw events displayed.
* **Verification:** `TestM71ContinuityListAndFreshness`, `TestM71ContinueResolvesTrackAndQueue`, `TestM71ContinueIsPausedUntilPlay`, `TestM71StaleAndUnknownStatesExplained`, `TestM71PublishOnPauseStopAndTrackChange`, `TestM71CapabilityGateOlderDaemon`, `TestM71NeverAskPersistsPerDevice`, offscreen `m71_ui` (plus `m56_ui`/`m24_1_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 72: Settings Information Architecture
* **Goal:** Make Settings navigable: a left sub-index for sections, deep links from the main navigation, and a search/filter — so a long settings list becomes a short path to one control.
* **Packages & Files:** `ui/qml/views/SettingsView.qml`, `ui/qml/Main.qml` (navigation), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** section index with anchors and current-location state, direct open to a section (`settings/<section>`), search over control labels/hints, unchanged setting semantics, keyboard and screen-reader support; no settings moved between files in a way that breaks persistence.
* **Verification:** `TestM72SettingsIndexAndDeepLinks`, `TestM72SettingsSearchFilters`, offscreen `m72_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 73: Interaction & Visual Defect Batch
* **Goal:** Fix the batch of concrete interaction defects: unreadable Discography "Albums" rows (white background/contrast), album-row click zones that open the artist instead of playing, and buttons (e.g. Radio) that give no immediate visual feedback.
* **Packages & Files:** `ui/qml/components/` (Discography/Album rows, action buttons, `ToastHost.qml`), theme tokens, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** themed background/foreground with WCAG AA contrast for the album list; row halves have explicit hit targets (play vs artist link); every action button shows an immediate pressed + busy/queued state within one frame; keyboard and screen-reader behavior kept.
* **Verification:** `TestM73AlbumListContrast`, `TestM73AlbumRowHitTargets`, `TestM73ActionButtonFeedback`, offscreen `m73_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 74: Transfers Failure Debug Affordance
* **Goal:** Turn the "Could not cache on debrid" failure into an actionable surface: the red error is clickable and routes to the relevant diagnostics/debug view with the failing transfer and provider context.
* **Packages & Files:** `ui/qml/components/` (Transfers rows/error), `ui/qml/views/DiagnosticsView.qml` (route), `go/internal/app/` (error detail), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** error rows are focusable/clickable, carry an accessible action name, open diagnostics filtered to the transfer/provider, and never leak tokens/URLs; copy explains the next step; non-actionable errors stay static.
* **Verification:** `TestM74DebridErrorNavigatesToDiagnostics`, `TestM74ErrorDetailsRedacted`, offscreen `m74_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 75: Offline Inventory & Local File Inspector
* **Goal:** Show what is actually available offline — discs/tracks on this device and on other devices of the same user — and, for the playing track, list every local file associated with it (including which one is playing) when multiple sources produced versions.
* **Packages & Files:** `go/internal/library/` (offline/pin and local-file queries), `go/internal/app/` (`library.offline.*`, `library.files.*`), `ui/qml/views/LibraryView.qml`, `NowPlayingSheet.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** "Available offline" filter/list with per-device origin and size; playing-track file inspector showing all local matches, the active file, codec/size/path-free labels; empty state explains how to make content offline; no filesystem paths or tokens exposed; other devices' availability respects the Tier 0 sync state.
* **Verification:** `TestM75OfflineInventoryList`, `TestM75PlayingTrackLocalFiles`, `TestM75EmptyOfflineState`, offscreen `m75_ui` (plus `m62_ui`, the M62.1 active-classifier regression), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 75.1: Offline Version Actions & Cross-Device Inventory
* **Goal:** Finish the M75 follow-ups: let the user choose which local version of the playing track is used and remove a downloaded version from the inspector, and show what other devices of the same user report as available offline (Core M42).
* **Packages & Files:** `go/internal/app/` (`library.files.remove`, preferred-file resolution in `stream.resolve`, `library.offline.*` peer devices, `publishOfflineInventory`), `go/internal/resolvers/` (`ResolveOptions.PreferredPinID/PreferredContentID`, `PreferredOfflinePinLookup`), `go/internal/library/` (`FindPinnedTrackByID`, `FindPinnedTrackByContentID`), `go/internal/daemon/` (Core M42 wrappers), `go/internal/app/m75_1_followups_test.go`, `ui/qml/components/LocalFilesSheet.qml`, `OfflineInventoryPanel.qml`, `Main.qml`, `LibraryView.qml`, `HintRegistry.qml`, `ui/tests/test_m75_ui.cpp`.
* **Deliverables:**
  * **Explicit version choice:** the inspector's "Play this version" stores only the opaque `file_id` on the queue item; `stream.resolve` maps it server-side to the exact pin/content identity and ranks that file first, falling back to normal resolution when it is gone. No path or URL crosses to QML.
  * **Remove one version:** `library.files.remove` deletes exactly one client-owned downloaded file after `confirm: true`; the UI warns and stops playback first when the file is the active one; mirror/daemon-library files are refused with an explanation because their managers own them; all other versions stay.
  * **Cross-device inventory:** the client publishes a bounded (≤ 2 000 entries), path/URL/hash-free snapshot of its verified offline inventory through Core M42 on startup and every few minutes (rate-limited, skipped when unchanged), and lists peers' latest snapshots as selectable device chips with a per-device `available_on_device`/`stale` state. Device ids never reach QML; peers are addressed by an opaque per-process reference. Older daemons degrade to this-device-only inventory.
  * Empty/degraded/unsupported states, hint entries and accessible descriptions for every new control.
* **Verification:** `TestM75_1PeerInventoryRequiresNoDeviceID`, `TestM75_1PublishInventoryIsBoundedAndSanitized`, `TestM75_1UnsupportedDaemonDegrades`, `TestM75_1RemoveLocalFileRequiresConfirmAndDeletesPin`, `TestM75_1RefusesToRemoveLibraryManagedFile`, `TestM75_1PreferredVersionWinsResolution`, offscreen `m75_ui` (plus `m62_ui`/`m24_1_ui`/`m81_ui`/`bridge_smoke`), `CGO_ENABLED=0`, `-race`, `make proto-check`, `make release-check`, `make verify`.

### UI Milestone 76: Hover Hint Coverage
* **Goal:** Every interactive element explains itself on hover (and on long-press/focus where hover does not exist), extending the M24 hint system beyond its current coverage.
* **Packages & Files:** `ui/qml/components/HintRegistry.qml` (schema-v2 entries), `ui/qml/components/` controls, `ui/tests/` (coverage inventory).
* **Deliverables:** an inventory-driven audit with no unregistered interactive controls (`m24_1_ui` stays green), hover tooltips with label + purpose for icon-only actions, keyboard-focus equivalents, no hint spam on passive text, localized copy.
* **Verification:** `TestM76HintCoverageInventory`, `TestM76HoverHintsOnIconActions`, offscreen `m76_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 77: Artist Popular Tracks
* **Goal:** On the artist page, show the top 10 popular tracks above the discography, expandable in batches of 10.
* **Packages & Files:** `go/internal/metadata/` / `go/internal/app/` (popularity source), `ui/qml/views/ArtistView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** ranked list with a stable tie-breaker, "Show more" batches of 10, play/queue actions, empty state when no popularity data exists, no invented scores; offline/degraded behavior explained.
* **Verification:** `TestM77ArtistTopTracksRanking`, `TestM77TopTracksBatchExpansion`, offscreen `m77_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 78: Network Preference & Dual-Stack UI
* **Goal:** Expose the Core M39 IPv4/IPv6 preference and its reachability diagnostics, so CGNAT users can choose the working family and see what the daemon is actually doing.
* **Packages & Files:** `go/internal/daemon/` (config + diagnostics), `go/internal/app/` (`network.ip_preference.*`), `ui/qml/views/NetworkView.qml`/`SettingsView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** Auto/IPv4/IPv6 selector with restart/live-apply semantics, current listen/dial families and fallback status, CGNAT/IPv6 hints, capability gate for daemons without M39, no raw addresses leaked beyond what diagnostics already shows.
* **Verification:** `TestM78IPPreferenceRoundTrip`, `TestM78DualStackStatusSurfaced`, offscreen `m78_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 79: Scrobbling Without a User API Key
* **Goal:** Let users scrobble without creating or pasting their own API key: ship an application credential, authenticate the user once (token/web flow), store the token in the OS keyring, and keep offline scrobbles queued.
* **Decision (ADR-79-01, landed in `0.106.0`):** a Last.fm **public-client application credential** is provisioned per distribution — injected at link time by release tooling (`-ldflags -X …appCredentialAPIKey/…APISecret`) or supplied by an operator as `scrobble-app-credential.json` (0600, next to `settings.json`). It is **never committed, never logged, never returned across the ABI**, and it is used for scrobbling only (it is deliberately not wired into the `metadata.lastfm` provider). The credential is treated as a non-confidential client identifier: Last.fm's desktop flow requires `api_secret` in every installation to sign `auth.getToken`/`auth.getSession`, so its secrecy is not a security boundary; the security boundary is the per-user `session_key`, which lives in the OS keyring. A project-operated relay/broker was **rejected for this milestone**: it does not lift the API terms ceiling (50,000 requests/month and 2 req/s aggregated), it concentrates the per-IP rate limit (error `29`), it routes listening history through project infrastructure, and it makes the feature depend on paid servers. The architecture keeps an injectable credential provider so a broker is a configuration change, not a rewrite; adopting one requires the documented triggers (sustained usage above ~40 % of the monthly request budget, a confirmed quota-exhaustion incident, a Last.fm requirement for per-user credentials/commercial terms, or store builds that cannot ship a credential). A source build ships **no** credential and stays fully functional through the user-key fallback and ListenBrainz.
* **Packages & Files:** `go/internal/secretstore/` (new: `Store` interface, OS-keyring adapter via `github.com/zalando/go-keyring` — pure Go, no CGo —, consent-gated 0600 file backend, in-memory fake), `go/internal/metadata/` (`scrobble_credential.go`, `scrobble_secrets.go`, `scrobble_auth.go`, `scrobble_lastfm.go`, batched `scrobbler.go`), `go/internal/library/` (`scrobble_store.go`, `migrations/028_scrobble_account_tag.sql`), `go/internal/config/settings.go` (legacy credential scrub + presence projection), `go/internal/app/` (`scrobble.auth.*`, `scrobble.queue.purge`, diagnostics), `ui/qml/views/SettingsView.qml`, `ui/qml/components/HintRegistry.qml`, `ui/qml/components/SettingsHelp.qml`, `ui/cpp/core_bridge.*` (`openAuthUrl`, allow-listed), `ui/tests/test_m79_ui.cpp`, `docs/scrobbling-credential-runbook.md`.
* **Deliverables:**
  * **Credential distribution:** runtime resolution (build vars → operator file → none) with 32-hex shape validation and a hard refusal of a world-readable operator file; the effective signing credential is the user's own key when present.
  * **One-time browser authorization:** `scrobble.auth.begin` signs `auth.getToken` with the application secret and returns the `https://www.last.fm/api/auth/?api_key=…&token=…` URL; the UI opens it only through the allow-listed bridge call (https, `www.last.fm`, `/api/auth/`, only `api_key`/`token`; `/settings/applications` for revocation). Polling is 2 s, the local deadline is 30 min (token TTL is 60 min), cancel is always available, and a pending `begin` returns the same flow so no token is wasted.
  * **Idempotency:** `complete` memoizes its terminal result for 10 minutes and never consumes the single-use token twice; unknown flows answer `state: none` (a polling race, not an error).
  * **Secret storage:** session key/token never touch `settings.json`, `QSettings`, the `settings.get` payload, logs, diagnostics bundles or crash reports. Backends: Secret Service (Linux/BSD), Credential Manager (Windows), Keychain (macOS), and — only with explicit consent — a 0600 file inside a 0700 directory (mode is re-verified on read; `Android` has no adapter yet and says so). `settings.update` strips every scrobbling credential field.
  * **Migration:** a pre-M79 `settings.json` is migrated once into the secret store (implicit file fallback only when the credentials were already at rest in that 0600 file), then rewritten without the deprecated fields; on total backend failure nothing is deleted and the next start retries.
  * **Connect/disconnect:** disconnect forgets only the local credential, keeps the queue, and reports `remote_revoke: user_action_required` with the Last.fm applications URL (Last.fm exposes no revoke API).
  * **Offline queue:** batching up to 50 scrobbles per `track.scrobble` request (ASCII-sorted array-notation signature), `attempts` incremented once per batch, exponential backoff with ±20 % jitter, `Retry-After`-aware 15 min floor on error `29`, error taxonomy (`9` → expired and stop, `10`/`13`/`26` → credential unusable and stop, per-row `ignoredMessage` codes → terminal with a reason), non-reversible account tags so a queue row is never delivered to a different account, and `scrobble.queue.purge`.
  * **UX/copy:** the seven credential states (disconnected, pending, connected, expired, suspended/invalid, credential-missing, keyring-unavailable) with state-driven copy, queue counters, accessibility (accessible names/descriptions, hint registry entries, focus order), and an explicit privacy statement (what is sent, when, to whom, what stays local, retention, revocation).
* **Verification:** `TestM79ScrobbleAuthWithoutUserKey`, `TestM79AuthCancelAndRestart`, `TestM79AppCredentialSources`, `TestM79OfflineScrobbleQueue`, `TestM79ScrobbleErrorTaxonomy`, `TestM79MultipleAccountQueueTag`, `TestM79ScrobbleBatchSignatureSort`, `TestM79ScrobbleBatchesUpToFifty`, `TestM79ScrobbleRedaction`, `TestM79FlushResultJSONHasNoSecrets`, `TestM79ScrobbleQueueSchemaAndPurge`, `TestM79ScrobbleQueueRerunsRenamedMigration`, `TestM79KeyringFallbackAndFailure`, `TestM79SecretStorePromotesToKeyring`, `TestM79SecretKeyValidation`, `TestM79MemoryStoreInjection`, `TestM79LegacySecretsMigratedAndScrubbed`, `TestM79ScrobbleAuthCommandsWithoutCredential`, offscreen `m79_ui` (plus `m24_1_ui`/`m72_ui`/`bridge_smoke` green), `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 80: Hashtag Navigation
* **Goal:** Browse music by hashtags: clickable tags on artists, albums and tracks lead to more content sharing the tag.
* **Decisions (ADR-80-01..04):** hashtags are always **derived**, never typed. Sources in precedence order: the reserved `curated` layer (priority 100, activated only when a future core patch exposes curated genres; a non-empty list replaces, an empty list hides), local `metadata_json` genres (60), MusicBrainz artist `genres[]` (40) and MusicBrainz `tags[]` only when genres are absent (20). Local file tags, playlist membership and play history are deliberately excluded. A missing source never erases previously indexed links; a readable source that omits a tag replaces only that source's links. `album` tags project the album artist plus its local tracks; `track` tags project the track's local genres plus its artist's tags.
* **Normalization (ADR-80-02):** reject control/format characters, strip leading `#`, NFKC → Unicode case fold → NFD → drop combining marks → keep letters/digits. `Jazz Fusion`, `jazz-fusion` and `#JazzFusion` share the key `jazzfusion`; `Café`→`cafe`, `R&B`→`rb`. Keys are 2–48 runes, labels ≤ 64 runes, at most 12 tags per entity. The canonical label prefers mixed case starting uppercase with word separators, then the binary-smallest variant; there are no hidden aliases or stemming.
* **Packages & Files:** `go/internal/library/migrations/029_hashtag_navigation.sql`, `go/internal/library/hashtag.go`/`hashtag_derive.go` (normalization, derivation, index, resumable rebuild, dirty queue), `go/internal/app/library_hashtags.go` + `router.go` (`library.hashtags.*`), `ui/qml/views/TagView.qml`, `ui/qml/components/HashtagChip.qml`/`HashtagChipRow.qml`, `ArtistView.qml`, `AlbumView.qml`, `TrackRow.qml`, `SearchView.qml`, `Main.qml`, `HintRegistry.qml`, `docs/hashtag-navigation.md`, `ui/tests/test_m80_ui.cpp`.
* **Deliverables:** deterministic tag extraction/normalization from curated metadata; tag pages with artists/albums/tracks, counts and stable pagination; navigation from entity pages through the existing route/back stack; clickable chips on artist pages, album pages and track rows; empty, valid-but-unknown, invalid, indexing and error states; `library.hashtags.forEntities` on-demand indexing bounded to 32 entities; every query parameterized (tag keys are validated letters/digits and the list filter is a prefix range, never `LIKE` interpolation); no labels in logs or diagnostics.
* **Maintenance:** the local write paths (like, playlist add, play history, saved album, followed artist) queue dirty entities; `library.hashtags.page` drains up to 50 before reading; `Main.qml` drives bounded 200-entity rebuild batches after startup and after `library.updated`; a full pass is resumable and idempotent.
* **Verification:** `TestM80HashtagExtractionAndQuery`, `TestM80TagPageNavigation`, `TestM80HashtagQueryIsParameterizedAndBounded`, `TestM80HashtagIndexMaintenance`, `TestM80HashtagIndexMigration`, `TestM80HashtagLabelIsStable`, `TestM80HashtagQueryPlanUsesIndexes`, offscreen `m80_ui` (plus `m24_1_ui`/`m15_navigation`/`m76_ui`/`m77_ui`/`m72_ui` green), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 81: Fullscreen Karaoke Lyrics
* **Goal:** A fullscreen, karaoke-style lyrics view that highlights the current line and follows the playback position.
* **Decision (ADR-81, landed in `0.108.0`):** the karaoke surface is an independent top-level `Window` (`ui/qml/views/FullscreenLyrics.qml`) opened on the screen that currently hosts the main window, non-modal and without an always-on-top hint. It is a renderer only: `AudioController` remains the single source of truth for the active line (`activeLyricIndex`, binary-searched over a stop table that skips empty-text LRC gap markers) and QML never maps timestamps or polls. Opening the window, resizing it or changing tracks **never** starts a lyrics request; the controller fetches once per track activation (an explicit playback action) and the surface exposes a single explicit `reloadLyrics()` verb for "Load lyrics"/"Try again". LRC `[offset:]` is file-wide (a tag after the lyrics now shifts them too), blank timestamped lines are preserved as gap markers that are rendered but never highlighted, and provider failures carry stable codes so the UI can distinguish not-found, provider-disabled and unreachable. Reduced motion and high contrast come from the OS through a thin `PlatformAccessibility` adapter (`QStyleHints::accessibility()`; contrast from Qt 6.10, motion from Qt 6.12, `false` on older builds), while the surface stays legible without either preference (white active line, weight + indicator bar instead of hue alone). Escape and the Close button exit, `F11` (`toggleFullscreenLyrics`) toggles the window from the main window, `Ctrl+L` and the drawer keep their existing behavior, and screen-reader announcements are throttled to one per line and suppressed while reviewing. No changes to the `peerpolis` core repository or the C-ABI are required.
* **Packages & Files:** `ui/qml/views/FullscreenLyrics.qml`, `ui/qml/Main.qml`, `ui/qml/components/PlayerBar.qml`, `ui/qml/components/LyricsPanel.qml`, `ui/qml/components/Shortcuts.qml`, `ui/qml/components/HintRegistry.qml`, `ui/cpp/audio_controller.*` (lyrics status, retry, line stops), `ui/cpp/platform_accessibility.*`, `go/internal/metadata/lrclib.go` (`[offset:]` + typed errors), `go/internal/metadata/aggregator.go`, `go/internal/app/router.go` (error codes), `ui/tests/`.
* **Deliverables:** fullscreen window with line-level timing when available, graceful plain/instrumental/not-found/unavailable/offline fallback, seek/position sync (line click and seek slider with same-algorithm preview), keyboard/escape exit, reduced-motion and high-contrast support, truthful provider states, explicit-only retry, and no network fetch without explicit action.
* **Verification:** `TestM81KaraokeLineSync`, `TestM81PlainLyricsFallback`, offscreen `m81_ui` (open/close/Esc/F11, click-to-seek, all fallback states, reduced motion/high contrast, no-fetch), `m16_shortcuts`/`m24_ui`/`m24_1_ui`/`m76_ui` green, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 82: Discover Inline Genre/Decade & Persistence
* **Goal:** Make the "Popular in <genre>" container title interactive (switch genre/decade in place) and remember the chosen genre and decade across sessions.
* **Packages & Files:** `ui/qml/views/HomeView.qml` (Discover), `go/internal/app/`/settings (persisted selection), `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** inline selector on the container header, immediate shelf refresh, persisted `discover.genre`/`discover.decade` (validated), reset action, empty/offline states, accessibility names.
* **Verification:** `TestM82DiscoverInlineSelection`, `TestM82DiscoverSelectionPersists`, offscreen `m82_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 83: Recently Played Context Actions
* **Goal:** A context-menu action "Remove from Recently Played" without deleting the track or its history for other features.
* **Packages & Files:** `go/internal/library/` (recently-played tombstone/hide), `go/internal/app/` (`library.recentlyPlayed.remove`), `ui/qml/views/HomeView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** context menu on Recently Played items, removal hidden across restarts and refreshes, no effect on play counts elsewhere, undo/toast, empty-state update; no data deletion beyond the surface.
* **Verification:** `TestM83RecentlyPlayedRemovalHidesItem`, `TestM83RemovalSurvivesRestart`, offscreen `m83_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 84: Volume Persistence & Mute UX
* **Goal:** Remember the last session volume, save it on exit, make muted/zero volume visually obvious, and offer "pause when muted" so silence is never mistaken for a playback bug.
* **Packages & Files:** `go/internal/config/` (playback volume persisted), `go/internal/app/` (settings), `ui/cpp/audio_controller.*` (mute state), `ui/qml/components/PlayerBar.qml`, `SettingsView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** persisted volume restored on launch (clamped), save on change/exit, distinct muted/zero-volume indicator, optional pause-on-mute setting with copy, accessibility state, tests for restore/clamp.
* **Verification:** `TestM84VolumeRestoredAndClamped`, `TestM84MuteIndicatorAndPauseOnMute`, offscreen `m84_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

### UI Milestone 85: Source-Affinity Prefetch (Phase 1)

* **Goal:** When the next queue track belongs to the same artist/source as the playing track, warm it from the **same source** as soon as the current stream is ready, so advancing is instant and does not re-run the global source search. Offline/local availability always wins.
* **Packages & Files:** `ui/cpp/audio_controller.*` (active-candidate affinity, early prefetch trigger, handoff), `go/internal/resolvers/prefetch.go` (`source_affinity`, YouTube-only options), `go/internal/resolvers/resolver.go` (provider-kind filter), tests.
* **Deliverables:** Phase 1 covers offline/local (never network) and YouTube Music (only the YouTube provider, `ForceYouTube`); the affinity payload already carries torrent/archive/debrid locators for Phases 2–3. Prefetch starts at stream-ready instead of T-20 s, reuses the existing warm handoff, and keeps the T-20 s path as a fallback.
* **Verification:** `TestM85YouTubeAffinityNarrowsPrefetch`, `TestM85LocalAffinityNeverQueriesProviders`, `TestAudioController::m85YoutubeAffinityWarmsNextImmediately`, existing prefetch tests, `CGO_ENABLED=0`, `-race`, `make verify`.

### UI Milestone 86: Upload Row Core Display Metadata Adoption
* **Goal:** Let an upload/seeding row show the album, artist and title that Core M40 publishes for a group/pool swarm when the UI M61.1 local identity index has no entry, without ever replacing a local identity or enabling "Open album" without a real MBID.
* **Depends on:** Core M40 (`display_title`, `display_artist`, `display_album` on `SwarmBottleneckSummary`, core `0.63.0`, landed in `cf194a7`). No core change and no new RPC.
* **Plan:** `UI_M86_UPLOAD_ROW_CORE_DISPLAY_METADATA_PLAN.md` (workspace root; not tracked by this repository).
* **Packages & Files:** `proto/peerpolis/v1/` + `.synced-from` and `pkg/protocol/v1/` (re-pin), `go/internal/app/transfers.go` (`buildUploadRows`, the pure merge after `applyUploadIdentities`), `go/internal/app/identity_diagnostics.go` (`SwarmBottleneckDTO`), `go/internal/daemon/capabilities.go`/`compat.go` (copy-only feature gate), `ui/qml/components/TransferDetailSheet.qml`, `ui/qml/views/TransfersView.qml`, optional `ui/qml/views/DiagnosticsView.qml`, `HintRegistry.qml`, `ui/tests/`.
* **Deliverables:** the local M61.1 index always wins; core fields fill only a miss as `identity_source="core_manifest"` with low confidence, no `album_mbid` and `can_open_album=false`; the title falls back `display_title` → `display_album` → `Unknown album`, the subtitle `display_artist` → short hash; empty fields (including older daemons) keep today's honest fallback; the detail sheet labels the provenance as the daemon's published manifest rather than local data, and title/album are not duplicated; no path, URL or extra hash is requested or displayed beyond today's short hash.
* **Verification:** `TestM86UploadRowCoreDisplayMetadata`, `TestM86LocalIndexWinsOverCoreMetadata`, `TestM86CoreDisplayEmptyKeepsFallback`, `TestM86CoreDisplayNeverOpensAlbum`, `TestM86DiagnosticsDTOExposesDisplayFields`, `TestM86OldDaemonKeepsFallback`, offscreen `m86_ui`, `make proto-check`, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.

### UI Milestone 87: Material Symbols Icon System & Sleep/Speed Icon Buttons
* **Goal:** Render every pictogram on menus, buttons and interactive/dynamic QML controls from a locally bundled Google Material Symbols Rounded font through one dedicated `Icon` component (codepoint lookup only, never ligature text), and replace the UI M64 playback-speed and sleep-timer `ComboBox`es on `PlayerBar` and `NowPlayingSheet` with icon ToolButtons + popup menus driving the exact same `audioController` contract.
* **Depends on:** UI M64 (playback comforts, `userSetPlaybackSpeed`/`startSleepTimer*`/`cancelSleepTimer`), UI M24/M24.1/M76 (hint-registry schema 2, tooltip and accessibility rules), UI M81 (`FullscreenLyrics.qml`). No core change; the proto pin stays at `3ce3f11`.
* **Plan:** `UI_M87_MATERIAL_SYMBOLS_EXECUTION_PROMPT.md` (workspace root; not tracked by this repository).
* **Packages & Files:** `ui/qml/theme/fonts/` (bundled font + Apache-2.0 license + provenance), `ui/qml/theme/IconFont.qml`, `ui/qml/theme/MaterialCodepoints.qml`, `ui/qml/theme/Theme.qml` (icon size tokens `iconXs/iconSm/iconMd/iconLg`), `ui/qml/components/Icon.qml`, `ui/qml/components/PlayerBar.qml`, `ui/qml/components/NowPlayingSheet.qml`, `ui/qml/components/MiniPlayer.qml`, `ui/qml/components/MenuActions.qml`, `ui/qml/components/ContextMenuHelper.qml`, `ui/qml/components/HintRegistry.qml`, `ui/qml/components/Sidebar.qml`, `ui/qml/components/TopBar.qml`, `ui/qml/views/FullscreenLyrics.qml` and the remaining icon-bearing views/components (`SettingsView`, `LibraryView`, `AddonsView`, `DiagnosticsView`, `AlbumSourcesDialog`, `QueuePanel`, …), `CMakeLists.txt`, `ui/tests/test_m87_ui.cpp`, `ui/tests/test_m64_ui.cpp`, `ui/tests/CMakeLists.txt`.
* **Deliverables:** the font is bundled offline through the module qrc (no runtime network); `Icon` renders the codepoint glyph with a readable-name fallback plus a one-time `console.warn` when the font or a name is missing; sleep/speed selectors become `playerSpeedButton`/`playerSpeedMenu`, `playerSleepTimerButton`/`playerSleepTimerMenu`, `sheetSpeedButton`/`sheetSpeedMenu`, `sheetSleepTimerButton`/`sheetSleepTimerMenu` preserving the M64 trigger logic, live sleep-state tooltips and accessible names/descriptions verbatim, `visible: !playerBar.compactLayout` unchanged, current item checked with `Theme.accent`; every icon-only control keeps `Accessible.name`/description and `HoverToolTip`; HintRegistry schema-2 entries replace the four combo entries; typographic characters (`×`, `—`, `…`) inside prose stay text; icons are never translated, uppercased, elided or bold.
* **Non-goals:** every other `ComboBox` (ArchiveDialog, PlaylistDialog, Debrid settings, diagnostics, GroupsView, EqualizerDialog, …) stays a combo; no theme redesign, no new colors, no layout restructuring, no FILL=1 font variant, no ligature-based icon text, no Go/C++/proto/SQLite-migration change, no `../peerpolis` edit.
* **Verification:** `TestM87Ui::fontReadyAndFamilyExposed` (font ready under offscreen), `TestM87Ui::speedAndSleepButtonsDriveController` (menus drive the controller end-to-end including full keyboard navigation), the m87 source-scan gates (every `Icon` name exists in the codepoint map; every icon-only control declares `Accessible.name` + `HoverToolTip`; no new raw pictogram literals outside `Icon.qml` with an emptied migration allowlist), the rewritten `test_m64_ui` menu paths, hint suites `m24_ui`/`m24_1_ui`/`m76_ui`, `m16_focus`, `m22_dialog_ui`, `make proto-check`, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make verify`.
* **Landed notes (2026-12-14):**
  - **Font artifact decision:** the drafted "~300–400 KB static font" does not exist upstream (Google publishes only a 15.2 MB variable TTF). Measured options — full static unfilled instance 1,784,392 bytes, subset of the mapped codepoints ~20–29 KB — were reported to the human owner, who chose the **subset** on 2026-12-14. `scripts/regen-icon-font.sh` (never build-time) rebuilds it from the pinned variable font; `TestM87Ui::mapAndFontStayInLockstep` fails CI when the map and the bundled font drift. The committed map keeps a small sanctioned reserve of not-yet-referenced names (147 entries, 28,856-byte font) rather than pruning to exactly-referenced names: dynamic lookups (e.g. sidebar `icon:` model fields) make textual pruning unsafe, and the payload difference is negligible.
  - **Sweep inventory:** ~100 standalone icon sites plus ~30 embedded pictograms across 30 files, under the ~150 split gate, so no milestone split was needed. Classification rule: a pictogram char at a control's leading/trailing edge is an icon site; the same char mid-sentence (e.g. `Bandwidth: ↓ 1/s`) is typography. Sanctioned typography (`×`, `—`, `–`, `…`, `→`, `•`, `·`, `§`, quotes, keycap modifiers `⌃⌥⇧⌘`) stays text; ASCII pictograms (`||`, `|<`, `>|`) are icon sites. `MenuActions.qml`/`ContextMenuHelper.qml` carry no pictogram sites (plain translated action labels).
  - **Registry repairs:** converting controls exposed pre-existing entries whose declared `tooltip: "forbidden"` contradicted their real non-empty `HoverToolTip`s; they now use the tooltip-required icon-action shape (`sheetRepeatButton`, `albumPlayButton`, `artistPlayButton`, `groupCardPlayButton`, `selectedGroupPartyButton`, `playReleaseButton`, `libraryLikedPlayAllButton`, `libraryLikedShuffleButton`, `libraryPlaylistPlayButton`).
  - **Sidebar:** the collapsed-nav badges (mixed letters and two glyphs) became full Material navigation icons for every section, in both sidebar modes.
  - **Follow-ups (not dropped):** the second filled font variant (FILL=1) remains undecided; the m87 scan does not gate single ASCII characters like the pre-existing letter badges that were replaced, and it cannot see pictograms returned from JS helpers — both documented limits of the source gate.

### UI Milestone 88: Album Download Coalescing, Active-Download Playback Attach, Slow-Download YouTube Preview & Atomic Pin Verification
* **Goal:** Prevent concurrent conflicting downloads and client-side file truncation when playing tracks from an album being downloaded (via Choose Sources or any album download engine), attach playback directly to the same in-progress album download source (with a clean ephemeral YouTube preview exception when the download is too slow), and suppress redundant parallel album auto-cache and warmup jobs.
* **Depends on:** Core M43 (paired core integrity & single-flight external torrent safety; no proto change required, proto mirror stays at `3ce3f11`).
* **Plan:** `ALBUM_DOWNLOAD_INTEGRITY_AND_PLAYBACK_SYNC_PLAN.md` (workspace root; not tracked by this repository).
* **Packages & Files:** `go/internal/library/offline.go` & `offline_pin_m12.go` (remove 5 m total HTTP timeout in favor of response-header + read-stall watchdog, strict `written == totalBytes` completeness check, audio container magic-byte validation before atomic rename, per-`track_key` write serialization, no-downgrade overwrite protection), `go/internal/app/active_downloads.go` (new `ActiveDownloadRegistry` tracking active album downloads across `OfflinePinManager`, YouTube album downloads, and Debrid cloud album jobs, single-flight per-track opener reuse, and live throughput telemetry), `go/internal/app/discovery.go`, `offline_pin_service.go`, `router.go`, `go/internal/resolvers/resolver.go` & `types.go` (`ActiveAlbumDownload` / `TemporaryPreview` candidate fields, active-download attach before external search, slow-download YouTube preview fallback with `TriggerAutoCache: false`), `go/internal/app/prefetch.go`, `warmup.go`, `go/internal/library/album_cache.go` (suppress/defer `enqueueAlbumAutoCache`, `PlanAlbumWarm`, and `album.warmup` while a user album download is active across all engines), `ui/cpp/audio_controller.h/.cpp` (temporary preview flag, startup-stall fallback to ephemeral YouTube without cancelling the active download or overwriting affinity/auto-cache), `ui/qml/components/PlayerBar.qml` (read-only temporary preview indicator if active, keeping `m24_1_ui` green), tests. **No proto change, no migration.**
* **Deliverables:** `downloadHTTPToFile` never promotes truncated/empty/corrupt files to `offline/<track_key><ext>` and serializes writes per track; playing Track 1 (or any pending track) of an actively downloading album attaches to the exact same chosen album source/transfer with zero duplicate source search or parallel download; if the active download is stalled/crawling (`>= 4s` elapsed with `< 256 KiB` ready and `< 16 KiB/s`, or startup silence budget exceeded), playback falls back to a strictly ephemeral YouTube Music preview (`TriggerAutoCache: false`, never touching `offline_pins`, shared library, or `track_source_affinity`) while the higher-quality album download continues undisturbed; `enqueueAlbumAutoCache`, `AlbumCacheManager` (before `PlanAlbumWarm`), and `album.warmup` never start a competing album download while a user album download is active.
* **Verification:** `TestM88OfflineDownloadRejectsTruncatedAndCorruptFiles`, `TestM88PlayWhileAlbumDownloadingAttachesToSameSource`, `TestM88SlowAlbumDownloadFallsBackToEphemeralYouTubePreview`, `TestM88AlbumAutoCacheAndWarmupSkipActiveUserAlbumDownload`, offscreen `audio_controller` + `m24_1_ui` + `m87_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.
