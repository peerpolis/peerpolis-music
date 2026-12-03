# UI Milestone 13 — Surface Completion (Menus, Hints, Settings Help, Downloads Directory)

**Decision-complete implementation plan (no code changes in this document).**

Target repo: `peerpolis-music/` (thin Qt6/QML client over `libmusiccore`).
Authoritative contract: `peerpolis-music/SPEC.md:426-441` (UI Milestone 13, approved).
Document scope: complete context-menu coverage, tooltip/hint migration, per-option settings
help, and a user-configurable client-owned offline downloads directory.

Tree inspected read-only at `d2bf8f8` (`chore(proto): re-pin mirror to core b513e99`),
working tree clean before this document was written.

---

## 0. Verification basis (current tree)

Every claim below was re-checked in this checkout; the two premises in the milestone brief
that turned out to be **false** are called out explicitly because they change the plan.

| Claim | Confirmed evidence |
|---|---|
| UI M12 shipped; client clean at `d2bf8f8` | `git -C peerpolis-music status --porcelain` empty, `git log -1` = `d2bf8f8` |
| Context menus exist only in `TrackRow` | `grep -rn "ContextMenuHelper" ui/qml` → only `TrackRow.qml:148`; no other instance |
| `ContextMenuHelper` contract | `ContextMenuHelper.qml:10` `actions`, `:16` `openFor`, `:25` `copyViaCore`, `:14` `actionTriggered`, `:43-71` flat delegate |
| Disabled reason is hover-only inside the menu | `ContextMenuHelper.qml:69-70` `ToolTip.visible: hovered && !enabled` |
| `TrackRow` already ships 13 menu actions | `TrackRow.qml:88-115` (`play_now`, `play_next`, `add_queue`, `choose_source`, party×2, `offline`, `playlist`, `radio`, `go_album`, `go_artist`, `copy_info`, `copy_mbid`) |
| `HoverToolTip` used in only 3 places | `TrackRow.qml:375,407`; `PlayerBar.qml:734` |
| 43 remaining `ToolTip.*` attachment lines = 21 tooltip instances in 9 files | `PlayerBar` 18 lines / 9 instances (`:168,339,592,696,756,791,815,839,863`), `GroupsView` 8/4, `ChannelsView` 4/2, `VisibilityBadge` 3/1, `ContextMenuHelper` 2/1 (reason), `LibraryView` 2/1, `PartyView` 2/1, `SourcesPanel` 2/1, `PartyBanner` 2/1 |
| `HoverToolTip.maxWidth` is dead | declared `HoverToolTip.qml:15`, never bound; `:24-28` only set visible/delay/timeout/text |
| `SettingsView` has zero per-option help | `grep -n "ToolTip\|HoverToolTip\|ⓘ" ui/qml/views/SettingsView.qml` → no match; only section prose (e.g. `:1679`, `:1170`) |
| Storage path UI precedent | `StoragePathCard.qml` (278 lines) + two instances `SettingsView.qml:2301,2318` + confirm dialog `:3243-3321` |
| `clipboard.album\|artist\|source` exist in Go | `go/internal/app/clipboard.go:70,95,117`; dispatch `router.go:1200,1202,1204` |
| …but have **zero** QML callers | the only copy invocations in the whole UI are `copyViaCore("clipboard.track", …)` at `TrackRow.qml:165,171`; nothing calls `clipboard.album\|artist\|source` |
| `clipboard.source` already covers 4 fields | `clipboard.go:131-163` `infohash`, `magnet`, `stream_url`, `details`; existing redaction test `m12_commands_test.go:29-57` |
| **Premise correction #1:** `offline.pin` *does* expose per-candidate source selection | `discovery.go:107` `CandidateID` on `OfflinePinTrackInput`, `:297-310` builds `candidateIDs`, `:366-415` resolves via `resolver.OpenCandidate` into `library.OfflinePinItem{Spec, Source}`. The brief's "does not expose an explicit per-candidate source selection" is incorrect. |
| **Premise correction #2:** the resolved-source override is not on `OfflineTrackSpec` | `library/offline.go:123-137`: `OfflineTrackSpec` has no source field; `OfflinePinItem{Spec, Source *OfflineResolvedSource}` carries it, consumed by `offline_pin_m12.go:161-174` |
| Offline root is immutable today | `library/offline.go:674-706` (`offlineDir string` field, set only in constructor `:699`), getter `:725`; reads at `:753,763,821,949,1002,1042,1062` and `offline_pin_m12.go:136,146` |
| Pins store absolute paths | schema `migrations/006_offline_scrobble_stats.sql:1-17` (`local_path`), written at `offline.go:1002,1062`; `isPathWithinDir` guard `offline.go:949-951` |
| Migration ladder ends at 007 | `ls go/internal/library/migrations` → `001…007`; no `008` |
| `offline.stats` reports the default root only | `discovery.go:496-528`, `"offline_dir": paths.OfflineDir` at `:523` |
| No `offline` section in persisted settings | `config/settings.go:134-144` (`Settings` struct: metadata, daemon, playback, network, acoustid, scrobble, debug, debrid) |
| `settings.update` already strips a reserved section | `router.go:1521-1530` deletes `debrid` before overlaying |
| Queue rows are index-only; identity APIs exist but are unused from QML | `QueuePanel.qml:138` `required property int index`, handlers `:180,196,211,259`; `audio_controller.h:237-238,273` `moveQueueItemToTop`, `playQueueItem`, `jumpToUpNext`; `grep` shows **zero** QML callers of the first two |
| Sources rows are candidate-id based; no offline action | `SourcesPanel.qml:341` `candId`, `:363` `selectStreamCandidate`; `grep offline` in file → none |
| `MediaCard` has no context hook | `MediaCard.qml:103-109` left-click `MouseArea` only |
| No central shortcut map | 16 `Shortcut {}` in `Main.qml:555-662`; independent literal table in `KeyboardShortcutsDialog.qml:16-43`; no `Shortcuts.qml`; only singletons are `Theme` and `ToastService` |
| No free-space helper for local paths | `grep Statfs go/internal` → none; free space only arrives from the daemon (`storage_config.go:23,72`) |
| Zero C++ change is possible | every command used goes through `CoreBridge.callAsyncParams` + `callCompleted`; clipboard write via `copyToClipboard`; directory picker via `toLocalPath` |
| QML test harness pattern | `ui/tests/test_m12_ui.cpp` (`Harness`, `Host`, `findItems`, `renderedTexts`, `verifyNoWarnings`), doubles in `ui/tests/stub_core_bridge.h` (`callAsyncParams:106`, `copyToClipboard:125`, `formatBytes:128`) |
| QML module file list is explicit | root `CMakeLists.txt:122-175` `qt_add_qml_module(... QML_FILES ...)`; singletons need `QT_QML_SINGLETON_TYPE` (`:114,:118`) |

---

## 1. Gates & scope

### G1 — Contract stability (RESOLVED: no proto/RPC change, no core edit)

UI M13 requires **zero** changes under `proto/`, `pkg/protocol/`, or `../peerpolis/`.
Every menu action maps onto a command that already exists in this tree:

| Menu action family | Existing command | Notes |
|---|---|---|
| Copy track / album / artist | `clipboard.track\|album\|artist` | built + redacted in Go (`clipboard.go`) |
| Copy magnet / infohash / stream URL / details | `clipboard.source` | candidate resolved from the in-process `candidateCache` |
| Download track / album / playlist / liked | `offline.pin` | album/playlist/liked expand server-side; `candidate_id` selects an explicit source |
| Download **from a specific source** | `offline.pin` + `tracks[].candidate_id` | already implemented (`discovery.go:366-415`); **no `offline.pinSource` command is needed** |
| Unpin / cancel / list / stats | `offline.unpin\|cancel\|list\|stats` | unchanged; `stats` gains additive fields (see §4) |
| Directory picker | `settings.get` (read projection) | new `offline.*Dir` commands are client-side router commands, not RPCs |
| Guard rails for the new folder | `storage.get`, `shares.list` | **read-only reuse** to detect daemon-managed roots and share mounts |
| Playback / queue / radio / navigation | existing `AudioController` invokables + QML signals | no command traffic |

**Consequence for the executor:** `make proto-check` must pass unchanged, and the pinned
contract (`proto/peerpolis/v1/.synced-from` = `b513e99`) must not move. If the pre-commit gate
re-pins because core advanced independently, stop and re-read this plan (nothing in M13
depends on a new RPC).

### G2 — Menu architecture (RESOLVED: one helper per view; `TrackRow` keeps its own)

Two coexisting shapes, deliberately:

1. **View-scoped singleton helper** for every non-row surface: `AlbumView`, `ArtistView`,
   `SearchView` (cards + hero), `QueuePanel`, `SourcesPanel`. Exactly one `Menu` per view,
   opened with `openFor(anchorRow, actions, x, y)`.
2. **Row-owned helper** stays in `TrackRow` (one per row instance, `ContextMenuHelper.qml:6`).
   Justification: the action set is row-local and `TrackRow` is embedded by four views at five
   call sites (`AlbumView`, `ArtistView`, `SearchView`, `LibraryView` ×2); hoisting would force
   every host view to route a chosen action back to the originating row.

The proliferation smell is neutralised without a refactor: `ContextMenuHelper` clears
`actions = []` on `closed` (`ContextMenuHelper.qml`, new `onClosed` handler), so a row's menu
holds **zero** `MenuItem` delegates while closed. The only permanent per-row cost is one empty
`Menu` object and its background rectangle; delegate churn is deferred to first open. This also
caps live delegates at one menu's worth per view at any instant.

Rejected: hoisting `TrackRow`'s menu into a view-level host. It requires passing a JS action
callback through `onMenuRequested`, touches all four host views, and weakens the M12 test
contract (`test_m12_ui.cpp:168-174` invokes `openTrackMenu` on the row itself).

### G3 — Settings help pattern (RESOLVED: always-visible compact captions, no hover icon)

Every settings control gets an inline caption rendered by a new `HelpText.qml`
(`fontXs`, `Theme.textMuted`, one line elided on wide layouts, up to two wrapped lines when
`narrowLayout`). Options with a consequence get a second, warning-tinted line.

Rejected: help icon + `HoverToolTip` as the only affordance — invisible on touch, and the
milestone explicitly targets mobile. Rejected: multi-line paragraphs under every control —
unbounded vertical growth in a 3340-line view. Rejected: a global "show help" toggle — hidden
help does not satisfy "every control receives a description", and it introduces an unrequested
setting.

### G4 — Offline directory lifecycle (RESOLVED: hot-swap, per-job root snapshot)

`OfflinePinManager` gains a mutex-guarded `SetOfflineDir(dir) error`. Contracts:

| Situation | Behaviour |
|---|---|
| Active download during change | The job snapshots the root when it starts (`PinItems`), so in-flight files finish in the **old** root. The set-dir response reports `active_downloads_continuing`; toast: "New downloads will use the new folder. N download(s) continue in the previous folder." |
| Existing pin on the old path | Rows keep their absolute `local_path`; nothing is moved, rewritten, or deleted. Playback still finds them (`resolvers/resolver.go:2135-2170` stats the file). `offline.stats` reports `pins_outside_dir`. |
| Directory becomes unavailable later | Probe fails → new pins fail fast with `dir_unavailable`; existing pins stay listed; the offline Tier-1 playback candidate is silently skipped because the resolver `os.Stat`s the file; when the path returns, everything works again with **no repair step**. |
| Unpin after a change | A pin is deleted only if its file lives inside the root **recorded on that pin** (`offline_pins.root_path`, migration 008) or, for pre-M13 rows, inside the constructor's default root. Never inside an arbitrary current directory. |
| Reset to default | Clears the setting, re-applies `config.Paths.OfflineDir`, same rules; returns `applied: true`. |

Rejected: restart-required. SPEC M13 says "new pins use the new root" and the card precedent
(`storage.*`) only needs a restart because the *daemon* owns the path; the client owns this one.

### G5 — "Copy link" semantics (RESOLVED: there is no link; menus copy text, hashes or loopback URLs)

PeerPolis Music has **no** custom URI scheme and no share-URL command. Therefore:

| Surface | Copy actions | What is actually copied |
|---|---|---|
| Track | "Copy \"Artist - Title\"", "Copy MusicBrainz ID" | plain text / recording MBID. **No URL is ever copied from a track menu.** |
| Album, artist | "Copy Title"/"Copy Name", "Copy MusicBrainz ID" | plain text / release-group or artist MBID |
| Source | "Copy Magnet Link", "Copy Info Hash", "Copy Stream URL", "Copy Source Details" | `magnet:?xt=urn:btih:<v1>` **rebuilt** from the 40-hex v1 hash (never from `candidate.magnet_uri`, which may carry `&tr=` passkeys); bare infohash; `http://127.0.0.1:17420/…` **only after** `library.IsLoopbackStreamURL`; a redacted multi-line summary |
| Search cards | same as album/artist | same |

Never copied: `candidate.HTTPSURL`, `candidate.HTTPHeaders`, `candidate.download_url`,
`candidate.Trackers`, Debrid tokens, `candidate.MagnetURI` verbatim. `clipboard.source`
already enforces this (`clipboard.go:140-161`) and is covered by
`TestClipboardSourceUsesCacheAndStripsTrackers` (`m12_commands_test.go:29`), which M13 extends.

### In scope

* `ContextMenuHelper` contract extension (reason sublabel, a11y name, action objectNames,
  delegate release on close) and one helper per view listed in G2.
* Menus for: album header, artist header, search album card, search artist card, search top
  result, queue manual rows, queue Up-Next rows, sources candidates.
* `MediaCard` gains a context-menu trigger and its host views own the single helper.
* Tooltip migration for the M13-named files to `HoverToolTip`, plus new hints on controls that
  currently have none (`Sidebar`, `TopBar`, `QueuePanel`, `AlbumView`, `SearchView`).
* A single authoritative shortcut map (`Shortcuts.qml`) consumed by `Main.qml`, the shortcuts
  dialog and tooltip key labels.
* Per-option settings help for every control in `SettingsView` (catalog in `SettingsHelp.qml`).
* `offline.dir` setting + `offline.getDir|validateDir|setDir|resetDir` commands +
  `OfflineDirCard.qml` in Settings → Offline, with validation, creation, free space, reset.
* `offline_pins.root_path` migration and per-pin containment on unpin.
* Drive-by fixes listed in D11.7 (they are one-line defects discovered during this audit).

### Excluded (explicitly)

| Excluded | Reason |
|---|---|
| "Download Artist Offline" | `offline_pins.scope_type` CHECK is `track\|album\|playlist\|liked` (`006_offline_scrobble_stats.sql:3`); an artist scope is a schema change, not M13 |
| Any "Share" action | no share command, no URI scheme (G5) |
| Submenus ("Copy ▸"), icons, section headers in menus | D1 |
| Party queue menus, party collaborative actions | owned by `PartyView`; M13 only adds tooltips on party *controls* |
| Keyboard navigation/focus ring inside menus | UI M16 (this plan only guarantees the flat contract M16 needs) |
| Trackers management | UI M14 |
| Splitting `SettingsView.qml` into per-section components | refactor deferred; M13 extracts only the new offline card and help component |
| New daemon RPCs, `../peerpolis/` edits | hard constraint |
| C++ changes beyond a new test translation unit | M13 is Go + QML only |

### Spec-first check

SPEC M13 lists four deliverable bullets. Mapping: bullet 1 (menus) → §3 D1–D5, §7.1–7.6;
bullet 2 (tooltips) → D6, §7.8; bullet 3 (settings help) → D7, §7.9; bullet 4 (offline dir) →
D8, §4.3, §6.7. Nothing in this plan lacks a SPEC bullet, and no SPEC bullet is dropped.

---

## 2. Surface matrix (completeness oracle)

Legend: **✎** = action exists in a menu after M13; **＋** = newly added menu/hint;
**—** = not applicable. "Reason" = disabled items carry a visible reason (D10).

| Surface | Context menu (post-M13) | Tooltip status | Help status |
|---|---|---|---|
| **TrackRow** (used by Album, Artist, Search, Library; 5 call sites) | **✎ frozen** 13 actions from M12 (Play Now, Play Next, Add to Queue, Choose Stream Source…, ＋party×2 when active, Download/Remove Offline, Add to Playlist…, Start Radio, Go to Album, Go to Artist, Copy "Artist - Title", Copy MusicBrainz ID). Gains: visible reason sublabel, a11y names, per-item objectName, delegate release on close | **✎** 2/2 migrated (heart, overflow "More actions"); overflow anchor fixed to open under the button | — |
| **AlbumView header** | **＋** Play All, Shuffle, Play Next, Add All to Queue, Download Album Offline / Remove Offline Download, Start Radio, Go to Artist, Copy Title, Copy MusicBrainz ID (9 actions, 3 separators) | **＋** Play/Shuffle/pin buttons get hints; cover/artist link unchanged | — |
| **AlbumView track rows** | via `TrackRow` | via `TrackRow` | — |
| **ArtistView header** | **＋** Play Top Tracks, Shuffle Top Tracks, Play Next, Add Top Tracks to Queue, Start Radio, Copy Name, Copy MusicBrainz ID (7 actions). No artist-wide download (excluded) | **＋** Play/Follow/Radio buttons get hints | — |
| **ArtistView discography/related cards** | **＋** same builders as Search cards: album card = Play All, Shuffle, Download Album Offline, Go to Album, Copy Title, Copy MusicBrainz ID; artist card = Start Radio, Go to Artist, Copy Name, Copy MusicBrainz ID. The view's single `contextMenuArtist` helper serves the header **and** its cards (G2: one helper per view) | card hover shows title (native `ToolTip` → wrapper) | — |
| **SearchView track rows** | via `TrackRow`; `Start Radio` becomes functional (handler added) | via `TrackRow` | — |
| **SearchView album card** | **＋** Play All, Shuffle, Download Album Offline, Go to Album, Copy Title, Copy MusicBrainz ID (6 actions) | **＋** card hint | — |
| **SearchView artist card** | **＋** Start Radio, Go to Artist, Copy Name, Copy MusicBrainz ID (4 actions) | **＋** card hint | — |
| **SearchView top result** | **＋** entity-dependent: album → album-card menu, artist → artist-card menu, track → Go to Album / Go to Artist only | **＋** hero hint | — |
| **QueuePanel — Now Playing card** | none (single item) | **＋** current-track badge hint | — |
| **QueuePanel — manual queue rows** | **＋** Play Now, Move to Top, Move Up, Move Down, Remove from Queue (destructive), Download Offline, Copy Track Info (7 actions, 1 separator) | **＋** `⋮` row button hint ("Queue actions") | — |
| **QueuePanel — Up Next rows** | **＋** Play Now, ─, Download Offline, Copy Track Info (3 actions, 1 separator). No Move/Remove items: the list is derived from the current context, so the section hint explains why instead of showing dead rows | **＋** same | — |
| **SourcesPanel candidates** | **＋** Play This Source, Download Offline from This Source, Copy Magnet Link, Copy Info Hash, Copy Stream URL, Copy Source Details (6 actions, 1 separator) | **✎** refresh button migrated; **＋** candidate cards get a hint line ("Right-click for actions") | — |
| **PlayerBar** | none | **✎** 9 attached-`ToolTip` sites migrated (mini + desktop subtitles, party pill, source pill, EQ, sources, lyrics, queue, mute); the existing transfers wrapper is kept and gains a shortcut badge; 3 migrated hints carry shortcuts (mute, lyrics, queue) and the **new** transport hints add Space / Ctrl+← / Ctrl+→ | — |
| **VisibilityBadge** | none | **✎** 1 site migrated; text stays data-driven from `visibility` | — |
| **PartyBanner / PartyView** | none | **✎** 2 sites migrated (badge drift, ">\|" next) | — |
| **LibraryView** | `TrackRow` menus only (already M12). Its `MediaCard`s emit `menuRequested` after the M13 `MediaCard` change, but `LibraryView` does not handle it — no menu, no regression (out of M13 scope) | **✎** 1 site migrated (share-target lock reason) | — |
| **Sidebar / TopBar** | none | **＋** every nav button + history buttons get hints | — |
| **SettingsView** | none | **＋** none by design (help is inline, not hover) | **＋** help caption under **every** control, 12 sections, plus consequence notes (D7) |
| **Offline downloads directory** | — | — | **＋** `OfflineDirCard` with path field, Browse, Validate, Apply, Reset to default, exists/writable/free-space, pins-outside-dir note, validation errors |
| **Hint-only controls** (EQ, transfers, offline toggles, party) | — | **＋** hints wherever a control has no text label | — |

Deferred to a later milestone (inventoried, not migrated in M13): `GroupsView` (4 sites:
public-swarm checkbox, share visibility combo, party button, tri-state combo), `ChannelsView`
(2 sites: publish visibility combo, auto-seed checkbox). Both are mostly *lock-reason tooltips
on disabled combos*, and hover delivery to a disabled control is not guaranteed across Qt Quick
Controls styles/versions (the current code assumes `hovered` becomes true). They need the
visible-caption treatment, which belongs with the M14 tracker/visibility work. This is stated
again in §7.8 and in the risk register.

---

## 3. Decision table (D1–D11)

| # | Decision | Rejected alternative | Why |
|---|---|---|---|
| **D1** | **Keep the flat action contract; extend it additively**: `{id, label, enabled, reason, destructive, separator, shortcut, a11y}`. No groups, no icons, no submenus. Disabled items render `reason` as a **visible second line**. Each item gets `objectName: "contextMenuAction_<id>"`. Menu builders are capped at **12 rows** (TrackRow's M12 menu is frozen at 16 and flagged for M16). | (a) Nested submenus incl. "Copy ▸"; (b) `icon` field; (c) section-header rows | Submenus add a nested popup grab on long-press (bad for touch) and a second focus scope that UI M16 would have to traverse; the flat list is exactly what Qt's `Menu` keyboard traversal already handles. Icons are pointless here: the app ships **no icon set**, only glyph text (`⋯`, `♥`, `↓`), and icon+label doubles row width on mobile. Section headers duplicate separators. The 12-row cap keeps a menu under ~360 px so it fits a 640 px phone. |
| **D2** | **Album menu**: Play All · Shuffle · Play Next · Add All to Queue · Download Album Offline (destructive when pinned) · Start Radio · ─ · Go to Artist · ─ · Copy Title · Copy MusicBrainz ID. **Artist menu**: Play Top Tracks · Shuffle Top Tracks · Play Next · Add Top Tracks to Queue · Start Radio · ─ · Copy Name · Copy MusicBrainz ID. Loading → all disabled, reason "Loading album…"/"Loading artist…". Empty tracklist → Play/Shuffle/Play Next/Queue/Download disabled, reason "This album has no tracks." Copy stays enabled if the title is known. Virtual artists (`local:artist:*`) and local albums: Copy MBID **disabled** with reason "This artist comes from local file tags and has no MusicBrainz ID." `local:` ids are never copied as MBIDs. No Share action (G5). No artist-wide download (excluded). | (a) Disable the whole menu while loading; (b) allow "Copy MBID" and copy the synthetic `local:` id; (c) add "Download Artist Offline" with a new scope; (d) seed radio from the album instead of the artist | (a) hides Copy actions the user may want; (b) silently prints a non-MBID where a MBID is promised; (c) requires a schema/daemon change; (d) `radio.start` only accepts `seed_type` track/artist (`RadioStartRequest`, `discovery.go:207-213`) — inventing an album seed would be a contract lie. |
| **D3** | **Queue identity is split by action type**: *local synchronous* actions use the model index (`Play Now` → `playQueueItem(index)`, `Move to Top` → `moveQueueItemToTop(index)`, `Move Up/Down` → `moveQueueItem(index∓1)`, `Remove` → `removeFromQueue(index)`); *asynchronous/identity* actions use the row's track data (`Download Offline` → `offline.pin` with `scope_type:"track"` + `track_key`/metadata; `Copy Track Info` → `clipboard.track`). Up Next rows use `jumpToUpNext(index)` for Play Now and expose only Play/Download/Copy — move/remove are **omitted**, not disabled, because the list is derived and dead rows add noise; the panel's section hint says "Up Next follows the current album, playlist or radio." A currently-playing manual row keeps Play Now (restarts) and shows the now-playing indicator. Party queues are untouched (no actions in `QueuePanel`); while a party is active, Play Now alone is disabled because the host controls playback, while local edits and downloads stay available. | (a) Track-key-only identity everywhere (needs new `AudioController` methods); (b) index everywhere; (c) client-side mirror queue | (a) is C++ work with no Go benefit and the C++ index APIs are already correct for synchronous mutations — every mutating call ends in a synchronous `beginResetModel`, so an index cannot go stale between menu open and trigger; (b) breaks the async offline/copy calls under reorder; (c) duplicates `AudioController` state. |
| **D4** | **No new Go command.** "Download Offline from This Source" calls the existing `offline.pin` with `scope_type:"track"`, one `tracks[]` entry, and `candidate_id`. Candidate identity is `candidate_id`; the cache guards track binding (`discovery.go:375-382`). Tier-4 fallback message is the existing mapped code: `tier4_unavailable` → "This peerpolisd build cannot stream external sources."; `debrid_unavailable` → "Debrid source is unavailable. Check Addons."; `candidate_expired` → "Source selection expired. Refresh sources and try again."; `unsafe_url` → "This source is not a local peerpolisd stream." Debrid `not_cached` candidates disable the download action with reason "This Debrid source is not cached yet — play it once or pick another source." | (a) New `offline.pinSource` command mirroring `candidate_id`; (b) restricting to candidates the resolver can reproduce (Tier 1–3 only); (c) persisting the candidate | (a) duplicates an implemented path and adds a command to maintain; (b) drops a Tier-4 capability users explicitly select; (c) the cache is an in-memory 10-min/128-entry projection (`candidate_cache.go:35-36`) — persist the *selection*, not the ID. |
| **D5** | **Search reuses `TrackRow` for songs and adds view-level menus on `MediaCard`** (album/artist cards, hero). Cards never duplicate track actions: they expose only entity-level actions (Play All/Shuffle for albums via `catalog.album` → `playTrackList`; Download Offline by MBID; Go to; Copy). Artist cards intentionally have **no Play** (no tracklist on the card; `Start Radio` is the discovery action). `MediaCard` stays presentation-only: it emits `menuRequested(x, y)`; the host view owns the single helper and builds actions. | (a) Give `MediaCard` its own `ContextMenuHelper`; (b) add Play/Download to artist cards with a hidden `catalog.artist` fetch; (c) convert cards to `TrackRow` | (a) multiplies popups across horizontal carousels; (b) hides latency and creates a second "play" path; (c) loses the artwork card layout. |
| **D6** | **New `Shortcuts.qml` singleton is the single authority** (`id`, `section`, `label`, `sequence`, `alternates`, `scope`). `Main.qml` binds its existing 16 `Shortcut{}` sequences from the map (handlers unchanged); `KeyboardShortcutsDialog` renders rows from the map; tooltips that reference a key use `shortcut: Shortcuts.label(id)`. Controls that get a shortcut label: PlayerBar previous / play-pause / next / mute / lyrics / queue, TopBar back / forward / search. No M13 menu action has a global binding, so menu `shortcut` fields stay empty (the field is supported and exercised by a helper test, and M16 will populate it). Migration order: (1) map + `Main.qml` bindings, (2) dialog, (3) PlayerBar hints, (4) TopBar/Sidebar hints, (5) remaining hints. Files in the M13 tooltip list migrate to `HoverToolTip`; `GroupsView`/`ChannelsView` deferred (see §2). | (a) No map; keep ad-hoc strings; (b) a C++ shortcut registry | (a) already drifted: the dialog omits two implemented sequences (`Ctrl+Shift+Q`, `Shift+/`) and documents party overrides nowhere; (b) shortcuts are QML `Shortcut` items; a C++ registry would need `QShortcut` plumbing for zero gain. |
| **D7** | **Help strings live in QML** in a `SettingsHelp.qml` singleton catalog keyed by `feature.control` — the settings JSON path where one exists (`"playback.album_auto_cache"`), otherwise a stable key (`"storage.pool_dir"`, `"action.clear_cache"`) — consumed by `HelpText.qml` (`helpKey`). Length: description ≤ 90 chars (1 line elided wide, ≤ 2 wrapped narrow); consequence ≤ 140 chars, warning tint, only for the sensitive entries. Not returned by `settings.get`. | (a) Go settings-schema `description` surfaced through `settings.get`; (b) inline literals at each of ~60 controls | (a) puts translatable UI copy in the core payload, cannot use `qsTr`/`lupdate`, and makes copy changes a Go rebuild; (b) bloats an already 3340-line view and makes coverage untestable. |
| **D8** | **`offline.dir` in a new `offline` settings section** (json `{"offline":{"dir":""}}`), effective dir = override or `config.Paths.OfflineDir`. New commands `offline.getDir`, `offline.validateDir`, `offline.setDir`, `offline.resetDir`. `settings.update` **strips** `offline` exactly like `debrid` (`router.go:1521`), so the validated path is the only way in. Validation in Go: absolute (no `~`, no `$VAR`), reject filesystem root, reject existing non-directory, create with `0700` when missing (never chmod an existing dir), writability probe via temp file, reject paths inside client-managed dirs (`config dir`, `cache dir`, `artwork`, `plugins`, `tier0-sync`, `shared-playlists`, `logs`) **and** inside daemon `pool_dir`/`cache_dir` (from `storage.get`, best effort) **and** inside any `shares.list` mount. Free space/total via a new pure-Go `statfs` helper (unix build tag; zeros elsewhere, UI hides the line). Hot-swap per G4; `stats` extended additively. | (a) `settings.update` with a validator inside `normalizeSettings`; (b) restart-required; (c) reject only on "not writable" | (a) `normalizeSettings` is pure and cannot probe the filesystem or the daemon, and a batch save could persist an invalid path; (b) needless restart for a client-owned folder and contradicts "new pins use the new root"; (c) lets users point downloads into the daemon pool (double-managed storage) or into a share mount (the daemon may sweep them). |
| **D9** | **Reuse the four `clipboard.*` commands unchanged**, with one Go-side addition: `field:"mbid"` rejects synthetic `local:*` ids with code `not_a_mbid` ("This item has no MusicBrainz ID."). Success/failure feedback through `ToastService.show` inside `ContextMenuHelper.copyViaCore` (single place): success uses the caller's text, failure maps `missing_field`/`not_a_mbid`/`candidate_expired`/`unsafe_url`/`invalid_argument` messages from Go, and an offline core shows "Not connected to the music core." (today the helper returns silently at `ContextMenuHelper.qml:26`). | (a) Build copy strings in QML; (b) a new `clipboard.any` command; (c) silent failure | (a) violates Go-first and the redaction constraint; (b) the four commands already cover every field; (c) silent failure is the current defect being fixed. |
| **D10** | **Disabled actions show `reason` as a visible second line** inside the menu item (not a tooltip), `Theme.textMuted`, wrapped to 2 lines; the item grows to ~52 px only when it has a reason. `Accessible.name` includes the reason. Touch users see it without hover; keyboard users skip disabled items. Reason strings always end with a period and never exceed 90 chars. | (a) Hover tooltip only; (b) click-on-disabled shows a toast; (c) hide disabled actions | (a) unreachable on touch and unreliable on disabled `MenuItem`s (Qt does not guarantee hover events there — today's `ContextMenuHelper.qml:69` is likely dead); (b) disabled items do not emit `clicked`, so this cannot work without faking enablement — which then makes them look actionable; (c) removes the explanation of *why*. |
| **D11** | **Testability contract**: distinct `objectName` for every menu (`contextMenuAlbum`, `contextMenuArtist`, `contextMenuSearch`, `contextMenuQueue`, `contextMenuSources`; TrackRow keeps `contextMenuHelper`), every item (`contextMenuAction_<id>`), every migrated tooltip (`tip<Control>`), every help caption (`settingsHelpText` + `helpKey` property), and the offline card (`offlineDirCard`, `offlineDirField`, `offlineDirValidateButton`, `offlineDirApplyButton`, `offlineDirResetButton`, `offlineDirStatus`, `offlineDirError`). Assertions target the `actions` array (data) **and** rendered text (pixels), never internals. Every offscreen test ends with `verifyNoWarnings`. See §8. | (a) Assert via `findChild` on private delegates only; (b) skip QML-level tests because Go tests cover the data | (a) brittle and skips rendering; (b) misses exactly the M13 regressions (reason invisible, tooltip eating clicks, menu not instantiated). |

### D11.7 — Drive-by fixes folded into M13 (each is one line, each gets a test)

These are defects found while auditing; leaving them would make M13's "complete surfaces"
claim false:

1. `SearchView.qml` has no `onStartRadioRequested` handler → the `TrackRow` menu item
   "Start Radio" silently does nothing there. Add the handler (mirrors `AlbumView.qml:565`).
2. `ArtistView.qml:462` calls `openArtist(mbid)` without an emptiness guard (Search/Album
   guard it) → navigation to an empty route.
3. `AlbumView.qml:564` passes 4 arguments to the 3-parameter `onUnpinOfflineRequested`
   (`AlbumView.qml:43`) → the track key is silently dropped.
4. `TrackRow.qml:395` anchors the overflow menu at `(moreBtn.width, moreBtn.height)` inside
   the row, so the menu opens offset instead of under the button.
5. `HoverToolTip.maxWidth` is declared but never applied (D6/tooltip work owns this).
6. `SearchView.qml:395` sets `trackKey: recordingMbid` (empty for local tracks) while
   `AlbumView` uses `canonicalTrackKey` → offline pins from search can collide.
7. `Main.qml` advertises a shortcut set that differs from the implementation; the map in D6
   removes the drift (dialog rows are generated, not hand-written).

---

## 4. Command / ABI inventory

### 4.1 Reused commands (unchanged wire format)

| Command | Caller (post-M13) | Request | Response (fields consumed) | Error codes relied on | Redaction note |
|---|---|---|---|---|---|
| `clipboard.track` | `TrackRow` copy actions; queue "Copy Track Info" | `{track_key?, recording_mbid?, title?, artist_name?, album_title?, field:"info"\|"mbid"}` | `{text, label}` | `invalid_argument`, `missing_field` (+ new `not_a_mbid`) | text only; no URL, no headers |
| `clipboard.album` | Album header/menu, search album card | `{album_mbid?, title?, artist_name?, field:"title"\|"mbid"}` | `{text, label}` | same | text only |
| `clipboard.artist` | Artist header/menu, search artist card | `{artist_mbid?, name?, field:"name"\|"mbid"}` | `{text, label}` | same | text only |
| `clipboard.source` | Sources menu | `{candidate_id, field:"magnet"\|"infohash"\|"stream_url"\|"details"}` | `{text, label}` | `candidate_expired`, `candidate_mismatch`, `missing_field`, `unsafe_url`, `invalid_argument` | magnet rebuilt from the 40-hex v1 hash; stream URL only after `IsLoopbackStreamURL`; `details` prints label/tier/codec/visibility/group/infohash/pieces-root/seeders — never `MagnetURI`, `Trackers`, `HTTPSURL`, `HTTPHeaders`, `download_url` |
| `offline.pin` | Album menu, track rows, queue rows, **sources menu** | `{scope_type:"track"\|"album"\|"playlist"\|"liked", scope_id?, track?, tracks?:[{track_key?, recording_mbid?, title, artist_name, album_title?, duration_ms?, candidate_id?}]}` | `PinResult` (`scope_key`, `pins`, `stats`, `already_running`, `message`) | `invalid_argument`, `busy`, `pin_busy`, `candidate_expired`, `candidate_mismatch`, `no_source`, `tier4_unavailable`, `debrid_unavailable`, `unsafe_url`, `offline_mode`, `daemon_offline`, `network`, `permission` | source is resolved **inside** the core and opened as a loopback stream only |
| `offline.unpin` | track/album menus | `{pin_id?, scope_type?, scope_id?, track_key?}` | `{removed_pins, removed_files, stats}` | `pin_busy`, `invalid_argument` | deletes only files inside a recorded root (§5, D8) |
| `offline.cancel` | album menu (existing) | `{scope_type, scope_id}` | `{canceled, reason, scope_key, stats}` | `invalid_argument` | — |
| `offline.list`, `offline.stats` | `Main.qml`, offline card | `{}` | see §4.4 | — | — |
| `settings.get` | `SettingsView` | `{}` | `data.offline.dir` (new, read-only projection) | — | returns the *configured* value; the *effective* value comes from `offline.getDir` |
| `storage.get` | offline-dir guard + `SettingsView` | `{}` | `pool.path`, `cache.path`, `active_pool_dir`, `active_cache_dir`, `mutation_allowed` | — | read-only; never used to mutate daemon storage |
| `shares.list` | offline-dir guard | `{group_id?}` | `mounts[].local_path` | `daemon offline` (ignored by the guard) | read-only |

### 4.2 New client-side commands (router commands — **not** daemon RPCs)

All four are registered in `router.go` next to the existing `offline.*` cases (`:1186-1196`)
and return the standard envelope `{"ok":true,"data":…}` / `{"ok":false,"code":…,"error":…}`.

#### `offline.getDir`

Request: `{}` (object optional).

```json
{
  "path": "/home/u/.local/share/peerpolis-music/offline",
  "default_path": "/home/u/.local/share/peerpolis-music/offline",
  "override": "",
  "source": "default",
  "exists": true,
  "writable": true,
  "free_bytes": 81234567890,
  "total_bytes": 512110190592,
  "pin_count": 42,
  "pinned_bytes": 9876543210,
  "pins_outside_dir": 3,
  "pins_outside_bytes": 12345678,
  "active_downloads": 1,
  "error_code": "",
  "error": ""
}
```

Never fails for a missing folder: `exists:false` + `error_code:"dir_unavailable"` is a valid
response, so the card can render the degraded state instead of an error banner.
`pin_count`/`pinned_bytes` are the same figures as `offline.stats`'
`total_pins`/`total_bytes` (computed from the same store query), included here so the card can
render "Downloaded tracks: N" without a second call.

#### `offline.validateDir`

Request: `{"path": "/mnt/music/offline", "create_if_missing": true}` (`create_if_missing`
defaults to `true`; the card always sends `true` for a typed path because SPEC M13 requires
"automatic creation").

Response on success: the same shape as `offline.getDir` plus `"valid": true`,
`"created": true|false`, `"warnings": ["…"]` (max 3).

Errors (primary code in `code`, human copy in `error`), one per attempt:

| Code | Trigger | User copy |
|---|---|---|
| `dir_not_absolute` | `filepath.IsAbs` false | "Enter an absolute path, for example /home/you/Music/PeerPolis." |
| `dir_not_supported` | contains `~`, `$`, `%VAR%`, or NUL | "Shell shortcuts (~ and environment variables) are not expanded here." |
| `dir_is_root` | cleaned path is a filesystem root | "Pick a folder, not a whole drive." |
| `dir_is_file` | exists and is not a directory | "That path is a file, not a folder." |
| `dir_missing` | missing and `create_if_missing:false` | "That folder does not exist." |
| `dir_create_failed` | `os.MkdirAll` failed | "Could not create that folder: <sanitized reason>." |
| `dir_not_writable` | temp-file probe failed | "That folder is not writable." |
| `settings_persist_failed` | `SettingsStore.Mutate` failed after a successful probe (`offline.setDir` / `offline.resetDir` only) | "The folder was checked but your settings could not be saved. Nothing changed." |
| `dir_inside_managed` | inside the client config/cache/data dirs (D8 rule list) | "Choose a folder outside PeerPolis Music's own cache and settings folders." |
| `dir_inside_daemon_storage` | inside/equal to daemon `pool_dir` or `cache_dir` | "This folder is managed by peerpolisd. Pick a separate folder." |
| `dir_inside_share_mount` | inside a `shares.list` mount | "This folder belongs to a shared library. Downloads there could be re-indexed or evicted." |

**Degradation rule:** the daemon guard (`storage.get`, `shares.list`) is best-effort. If the
daemon is offline, validation proceeds with client-path + filesystem checks and returns
`warnings: ["peerpolisd is offline; daemon storage folders could not be checked."]`. The
daemon is never required to change a *client-owned* folder.

#### `offline.setDir`

Request: `{"path": "/mnt/music/offline", "create_if_missing": true}`.
Response: validate response **plus** `"applied": true`, `"applied_at_ms": 1760000000000`,
`"active_downloads_continuing": 1`, `"message": "Downloads folder updated. 1 download continues in the previous folder."`

Order of operations (all under the handler): (1) validate + create + probe, (2) apply to the
live manager via `SetOfflineDir`, (3) persist via `SettingsStore.Mutate`, (4) emit
`offline.dir.updated` and `settings.updated`, (5) return. If (3) fails, the handler restores
the previous directory on the manager and returns `settings_persist_failed`; the on-disk
settings file is the source of truth after a restart, so a failed persist must not leave the
manager on a path the user cannot see.

#### `offline.resetDir`

Request: `{}`. Clears the override (`Offline.Dir = ""`), re-applies `config.Paths.OfflineDir`,
returns the `offline.getDir` shape + `"applied": true`, `"active_downloads_continuing": N`,
`"message": "Using the default downloads folder again."`. Never deletes anything.

### 4.3 `settings` schema delta

```json
{
  "offline": { "dir": "" }
}
```

* `config.OfflineSettings{Dir string `json:"dir"`}`, added to `config.Settings` as
  `Offline OfflineSettings `json:"offline"``.
* `DefaultSettings()` → `Dir: ""` (= use the platform default).
* `normalizeSettings` trims only; it **never** validates the filesystem (D8).
* `Settings.EffectiveOfflineDir(defaultDir string) string` — single resolution helper used by
  the router constructor, `offline.getDir`, and `offline.stats`.
* `settings.update` deletes the `offline` key from the incoming envelope before overlay,
  exactly like `debrid` (`router.go:1521-1530`), so the only write path is `offline.setDir`.
* `SettingsBridgePayload` needs no redaction (a path is not a secret); it is returned so the
  debug view and other consumers can display the configured value.

### 4.4 `offline.stats` delta (additive, backward compatible)

Existing keys stay byte-identical (`total_pins`, `pinned_count`, `downloading_count`,
`pending_count`, `error_count`, `unique_files`, `total_bytes`, `offline_mode_forced`,
`effective_offline`, `connection_type`). `offline_dir` now reports the **effective** dir
(previously always `paths.OfflineDir`). New keys:

| Key | Meaning |
|---|---|
| `default_offline_dir` | platform default (`config.Paths.OfflineDir`) |
| `pins_outside_dir` | count of pinned rows whose `local_path` is not inside the effective dir |
| `pins_outside_bytes` | bytes held by those rows |
| `dir_exists`, `dir_writable` | last probe result for the effective dir |

`router_m7_test.go:176` only asserts `offline_dir != ""`; it keeps passing.

### 4.5 Events emitted

| Event | Payload | Consumer |
|---|---|---|
| `offline.dir.updated` (new) | `{path, default_path, override, applied_at_ms}` | `OfflineDirCard`, `SettingsView` status banner |
| `offline.updated` (existing) | unchanged pin/unpin/cancel payloads | M12 progress UI |
| `settings.updated` (existing) | full `SettingsBridgePayload`, now including `offline.dir` | `SettingsView` |

### 4.6 C-ABI / C++ surface

**None.** No new `CoreBridge` method, no new Q_PROPERTY, no `audio_controller` change.
Everything flows through `callAsyncParams` / `callCompleted` / `copyToClipboard` / `toLocalPath`
and the existing `AudioController` invokables (`playTrackList`, `playTrack`, `playNextList`,
`addToQueueList`, `playQueueItem`, `moveQueueItem`, `moveQueueItemToTop`, `removeFromQueue`,
`jumpToUpNext`, `selectStreamCandidate`). The only C++ file touched is a new test unit.

---

## 5. File-by-file plan

Approximate deltas are for sizing, not a contract. "★" marks a file whose responsibility grows
beyond its current one (see §5.15).

### 5.1 `go/internal/config/settings.go` (+~25)

`OfflineSettings`, `Settings.Offline`, default, trim in `normalizeSettings`,
`EffectiveOfflineDir`. No filesystem calls.

### 5.2 `go/internal/library/offline_dir.go` (new, ~180)

Pure filesystem probe, no app/daemon knowledge:

```go
type OfflineDirProbe struct {
    Path, CleanedPath      string
    Exists, Created, IsDir bool
    Writable               bool
    FreeBytes, TotalBytes  uint64 // 0 when unsupported
    Error                  error
}

func ProbeOfflineDir(path string, createIfMissing bool) OfflineDirProbe
func ValidateOfflineDirPath(path string) error // absolute / no shell shorthand / not root / no NUL
func DiskSpace(path string) (free, total uint64, err error) // build-tagged impl
```

Sentinel errors map 1:1 to the codes in §4.2. `createIfMissing` creates with `0700`; an existing
directory is **never** chmod-ed.

### 5.3 `go/internal/library/diskusage_unix.go` (new, ~35) and `diskusage_windows.go` (new, ~15)

`//go:build !windows` uses `syscall.Statfs` (works on Linux, Android, macOS); the Windows build
returns `ErrDiskSpaceUnsupported`, and the UI hides the free-space line rather than lying with
zeros. No new module dependency (`golang.org/x/sys` is currently indirect and stays untouched).

### 5.4 `go/internal/library/offline.go` (+~120, surgical)

* `OfflinePinManager` gains `dirMu sync.RWMutex` and `legacyDir string` (the constructor's
  default root, used for pre-M13 rows).
* `SetOfflineDir(dir string) error` — trim/clean, reject `""`/`"."`, `os.MkdirAll(0o700)`,
  swap under `dirMu`, emit nothing (the app layer emits).
* `ActiveJobs() int` — `jobMu`-guarded `len(m.activeJobs)`, used by `offline.getDir`
  (`active_downloads`) and by `offline.setDir` (`active_downloads_continuing`). `Busy()` stays
  as the boolean façade so existing callers (`albumCacheMgr.WithPinPriority`) are untouched.
* Private `rootDir() string`; every direct `m.offlineDir` read is replaced. Sites:
  `:753`, `:763`, `:821`, `:949`, `:1002`, `:1042`, `:1062` and `offline_pin_m12.go:136,146`.
* `OfflinePin` gains a `RootPath string` field with json tag `root_path,omitempty`.
* `Unpin` allows deletion when `isPathWithinDir(pinRoot, p)` for the path's recorded root,
  falling back to `legacyDir` when `root_path` is empty. It obtains the roots **before**
  deleting rows via `store.DistinctPinRoots(ctx)` + a candidate-path→root lookup built from
  `store.ListPins` (bounded by the pin count).
* `pinTracksLegacy` also writes `RootPath`.
* Lock order: `mu` → `dirMu` only (`Unpin` may call `rootDir()` while holding `mu`);
  `SetOfflineDir` takes `dirMu` alone, so no cycle exists.

### 5.5 `go/internal/library/offline_pin_m12.go` (+~25)

`PinItems` snapshots `root := m.rootDir()` after validation and passes it to materialization
instead of reading `m.offlineDir` mid-job; `materializeTrack*` takes a `root string` parameter.
This is what makes the "active download keeps the old folder" contract true.

### 5.6 `go/internal/library/offline_store_m12.go` / SQL in `offline.go` (+~50)

`UpsertPin`/`EnsurePin` INSERT/UPDATE include `root_path`; `ListPins` and `FindPinnedTrack`
scans read it (treat empty as "legacy"); `DeletePins` is unchanged. New
`DistinctPinRoots(ctx)` and `StatsForDir(ctx, dir)`; the latter returns the outside-root pin
count and byte total.

### 5.7 `go/internal/library/migrations/008_offline_pin_root.sql` (new, 2 lines)

```sql
ALTER TABLE offline_pins ADD COLUMN root_path TEXT NOT NULL DEFAULT '';
```

Legacy rows keep `''`, which §5.4 maps to `legacyDir`; no data backfill is needed and no row is
rewritten on upgrade.

### 5.8 `go/internal/app/offline_dir.go` (new, ~240)

The four handlers + `offlineDirGuard` (client paths, daemon `storage.get`, `shares.list`).
Guard is an interface so tests inject fakes:

```go
type offlineDirGuard interface {
    DaemonStoragePaths(ctx context.Context) (reasons []string, err error)
    ShareMountPaths(ctx context.Context) ([]string, error)
}
```

### 5.9 `go/internal/app/router.go` (+~12)

Four `case` lines next to `:1186-1196`; manager construction uses
`config.EffectiveOfflineDir(settingsStore.Get(), paths)`; `handleSettingsUpdate` deletes the
`offline` envelope key alongside `debrid`. No other edits.

### 5.10 `go/internal/app/discovery.go` (+~20)

`handleOfflineStats` takes the manager (for the active-dir probe and `active_downloads`) and
reports `pins_outside_dir`/`pins_outside_bytes`. The counting itself lives in `library`
(`Store.StatsForDir(ctx, dir)` using the existing unexported `isPathWithinDir`) so the app layer
never re-implements path containment.

### 5.11 `go/internal/app/clipboard.go` (+~12)

`isSyntheticLocalID(id)` → `strings.HasPrefix(id, "local:")`; `field:"mbid"` in
`clipboard.track|album|artist` returns `not_a_mbid` for synthetic ids.

### 5.12 QML — components

| File | Change | Δ |
|---|---|---|
| `components/ContextMenuHelper.qml` ★ | New delegate: two-line content (label + reason), shortcut badge, `Accessible.name`, `objectName`, `closed → actions = []` (deferred one tick), toast when the core is offline, `copyViaCore` returns `bool`. Keeps `openFor`/`copyViaCore`/`actionTriggered` signatures. | 90 → ~135 |
| `components/HoverToolTip.qml` ★ | Real `maxWidth` (wrapped content item), themed background, shortcut badge, `z` stays 1000, still `HoverHandler`-only (never accepts buttons). | 30 → ~60 |
| `components/Shortcuts.qml` (new singleton) | `bindings` array, `label(id)`, `sequence(id)`, `sequences(id)`, `sections()`. | ~90 |
| `components/MenuActions.qml` (new singleton) | `album(ctx)`, `artist(ctx)`, `albumCard(ctx)`, `artistCard(ctx)`, `hero(ctx)`, `queueManual(ctx)`, `queueUpNext(ctx)`, `source(ctx)`. Pure functions over a plain context object; all `qsTr` labels + reasons live here. | ~230 |
| `components/SettingsHelp.qml` (new singleton) | `catalog` keyed by `feature.control` (D7); `entry(key)` returns `{text, note, noteLevel}`. | ~190 |
| `components/HelpText.qml` (new) | `helpKey`, `noteKey`, renders one elided description line (+ optional warning line); `objectName: "settingsHelpText"`; exposes `helpKey` for tests. | ~55 |
| `components/OfflineDirCard.qml` (new) | Sibling of `StoragePathCard` following the same intent-signal contract, with offline-specific copy and states. | ~260 |
| `components/TrackRow.qml` | Visible reason line + a11y names/objectNames for its 13 unchanged actions, fixed overflow anchor. No action added, removed or renamed; no menu shortcut labels. | +18 |
| `components/MediaCard.qml` | `menuRequested(real x, real y)`, right-click + long-press on the existing `MouseArea`, no popup. | +22 |
| `components/QueuePanel.qml` ★ | `queueMenu` + menu target state, extra model roles (`item`, `trackKey`, `recordingMbid`, `albumMbid`, `artistMbid`), now-playing marker in manual rows, menu trigger button. | 323 → ~460 |
| `components/SourcesPanel.qml` ★ | `sourceMenu`, per-candidate actions, hint line, `pinSourceRequested` signal. | 608 → ~700 |
| `components/PlayerBar.qml` | 9 attached-`ToolTip` sites → `HoverToolTip` (3 carry shortcuts: mute, lyrics, queue); transfers wrapper gains a badge; 3 new transport hints (Space, Ctrl+←, Ctrl+→). | +~30 |
| `components/Sidebar.qml`, `components/TopBar.qml` | New hints on nav/history buttons. | +~45 / +~30 |
| `components/VisibilityBadge.qml`, `components/PartyBanner.qml`, `components/PartyView.qml`, `views/LibraryView.qml` | One tooltip site each → wrapper. | ±10 each |
| `components/KeyboardShortcutsDialog.qml` ★ | Rows generated from `Shortcuts.sections()`; drop the literal table. | 165 → ~150 |

### 5.13 QML — views

| File | Change | Δ |
|---|---|---|
| `views/AlbumView.qml` ★ | `albumMenu` + `MenuActions.album(ctx)`, handler switch, hint on Play/Shuffle/pin, drive-by arg fix (`:564`). | 574 → ~670 |
| `views/ArtistView.qml` ★ | `artistMenu` for the header + card menus, `MenuActions.artist/albumCard/artistCard`, `playAlbumRequested(mbid)` signal, radio wiring, MBID guard fix (`:462`). | 620 → ~730 |
| `views/SearchView.qml` ★ | `searchMenu` for hero + album/artist cards, `MenuActions.albumCard/artistCard/hero`, `playAlbumRequested(mbid)` signal, `onStartRadioRequested`, pin props on `TrackRow`, `canonicalTrackKey` fix (`:395`). | 513 → ~640 |
| `views/SettingsView.qml` ★★ | `HelpText` under ~60 controls (§7.9 catalog), `OfflineDirCard` + 5 handlers (`loadOfflineDir`, validate, apply, reset, browse), status copy. | 3340 → ~3660 |
| `Main.qml` ★ | Bind 16 `Shortcut` sequences from `Shortcuts`; `playAlbumById(mbid)` (the single `catalog.album` → `playTrackList` path, wired to `onPlayAlbumRequested` in `SearchView` and `ArtistView`); `pinOffline(..., candidateId)` 4th argument; `SourcesPanel.onPinSourceRequested`; `SearchView.onStartRadioRequested`. | +~60 |

### 5.14 Build files

| File | Change |
|---|---|
| `CMakeLists.txt` (root) | Add 5 QML files to `QML_FILES` (`Shortcuts.qml`, `MenuActions.qml`, `SettingsHelp.qml`, `HelpText.qml`, `OfflineDirCard.qml`); add 3 `set_source_files_properties(... QT_QML_SINGLETON_TYPE TRUE)` blocks. |
| `ui/tests/CMakeLists.txt` | New `test_m13_ui` executable + `add_test(NAME m13_ui ...)`, mirroring the `test_m12_ui` block, with `stub_core_bridge.h` in the sources for AUTOMOC. |

### 5.15 Responsibility check

| File | Verdict |
|---|---|
| `views/SettingsView.qml` | **Already over responsibility** (3340 lines, 13 sections). M13 makes it worse by ~280 lines. Mitigation: the new offline UI is extracted into `OfflineDirCard.qml` and every help string lives in `SettingsHelp.qml`, so SettingsView only gains anchors and handlers. A future milestone should split it into per-section components; that refactor is explicitly **out of scope** here and recorded as debt. |
| `components/QueuePanel.qml` | Grows from 323 to ~460 because it gains a third interaction layer (menu + identity roles). Acceptable; if it exceeds ~500 lines, extract the row delegate into `QueueRow.qml` (not required by M13). |
| `components/SourcesPanel.qml` | 608 → ~700; the candidate card is already the largest delegate in the file. Menu logic is delegated to `MenuActions.source`, so growth is view glue only. |
| `go/internal/library/offline.go` | 1280 lines and already the offline god-file. M13 adds ~120. Flag: the directory lifecycle belongs in a future `offline_dir.go` *manager* file; only `SetOfflineDir`/`rootDir` touch the manager here to avoid a risky split. |
| `ContextMenuHelper.qml` | 90 → ~135 is the right place for the reason sublabel; no new file needed. |

---

## 6. Component APIs

### 6.1 `ContextMenuHelper.qml` (extended, contract-compatible)

```qml
Menu {
    id: helper
    objectName: "contextMenuHelper"        // TrackRow keeps this; each view overrides

    // existing
    property var actions: []               // frozen schema below
    property string pendingCopyId: ""
    property string pendingCopySuccess: ""
    signal actionTriggered(string actionId)
    function openFor(anchorItem, actionList, x, y)
    function copyViaCore(method, params, successText)   // now returns bool

    // new
    readonly property int rowCount: actions.length
    signal copyFailed(string code, string message)      // observable in tests
    function closeMenu()

    // delegate release (G2); deferred one tick so the close animation is not
    // rendered against an empty model
    onClosed: Qt.callLater(function() { helper.actions = [] })
}
```

**Action object schema (frozen):**

| Field | Type | Required | Semantics |
|---|---|---|---|
| `id` | string | yes (unless separator) | stable dispatch id; also `objectName: "contextMenuAction_" + id` |
| `label` | string | yes | `qsTr` label |
| `enabled` | bool | no (default `true`) | when `false`, item is non-interactive |
| `reason` | string | no | rendered as a second line when `enabled === false`; ignored otherwise |
| `destructive` | bool | no (default `false`) | `Theme.statusError` label |
| `separator` | bool | no | renders a 7 px rule; `id`/`label` ignored |
| `shortcut` | string | no | right-aligned muted key cap; only set where a real global binding exists |
| `a11y` | string | no | overrides `Accessible.name` (defaults to `label` + reason) |

**Rendering rules:** normal row 30 px; disabled-with-reason 52 px (label + wrapped reason,
`fontXs`, `Theme.textMuted`, max 2 lines); separators 7 px; menu width 260 px; item background
inherits `Theme.bgElevated` with the standard hover highlight. Disabled items never emit
`actionTriggered`.

**Failure behaviour:** `copyViaCore` returns `false` and shows
`ToastService.show("Not connected to the music core.", "error")` when the bridge is absent or
`coreConnected` is false (today it returns silently, `:26`). On a core error it maps known codes
to their Go-provided message; on success it calls `coreBridge.copyToClipboard(data.text)` and
shows the caller's success text.

### 6.2 `HoverToolTip.qml` (extended)

| Member | Type | Default | Note |
|---|---|---|---|
| `text` | string | `""` | body; wrapped |
| `shortcut` | string | `""` | rendered as a key cap from `Shortcuts.label(id)` |
| `tooltipEnabled` | bool | `true` | keep |
| `delay` / `timeout` | int | 500 / 6000 | keep |
| `maxWidth` | int | 320 | **now enforced** on the content item |
| `hovered` (read-only) | bool | — | exposed for tests |

Internal objectNames: `hoverToolTipContent`, `hoverToolTipShortcut`. Still an `Item` with only a
`HoverHandler` — no `MouseArea`, no `TapHandler`, so it can never intercept a press.

### 6.3 `MediaCard.qml` (extended)

```qml
property bool menuEnabled: true
signal menuRequested(real x, real y)
```

Right-click (`Qt.RightButton` in the existing `MouseArea`) and `onPressAndHold` emit
`menuRequested`; a right-click must **not** also emit `clicked()`. No popup, no action data —
the host view owns the single helper (D5).

### 6.4 `MenuActions.qml` (new singleton)

```qml
pragma Singleton
// pure builders: plain context object in, frozen action array out
function album(ctx)        // {mbid, title, artistName, artistMbid, trackCount, loading, isPinned, offlineActive}
function artist(ctx)       // {mbid, name, hasTracks, loading}
function albumCard(ctx)    // {mbid, title, artistName, loading}
function artistCard(ctx)   // {mbid, name, loading}
function hero(ctx)         // {entityType, id, albumMbid, artistMbid}
function queueManual(ctx)  // {index, count, track, partyActive}
function queueUpNext(ctx)  // {index, track}
function source(ctx)       // {candidate, hasTargetTrack}
function isLocalId(id)     // true for "local:*" synthetic ids
```

Every builder returns `[]` with all items disabled and a `reason` when `ctx.loading` is true.
Labels are `qsTr`; reasons end with a period. Builders never mutate `ctx` and never call the
bridge, which is what makes them directly testable (§8).

### 6.5 `Shortcuts.qml` (new singleton)

```qml
pragma Singleton
readonly property var bindings: [
    // id                section      sequence        alternates
    // playPause         Playback     "Space"         []
    // prevTrack         Playback     "Ctrl+Left"     []
    // nextTrack         Playback     "Ctrl+Right"    []
    // seekBack          Playback     "Shift+Left"    []
    // seekForward       Playback     "Shift+Right"   []
    // volumeUp          Playback     "Ctrl+Up"       []
    // volumeDown        Playback     "Ctrl+Down"     []
    // mute              Playback     "M"             []
    // focusSearch       Navigation   "Ctrl+K"        []
    // focusSearchSlash  Navigation   "/"             []
    // historyBack       Navigation   "Alt+Left"      []
    // historyForward    Navigation   "Alt+Right"     []
    // toggleLyrics      Drawers      "Ctrl+L"        []
    // toggleQueue       Drawers      "Ctrl+Q"        ["Ctrl+Shift+Q"]
    // showShortcuts     Help         "?"             ["Shift+/"]
    // escape            Help         "Escape"        []
]
function label(id)                 // "Ctrl + L"
function sequence(id)              // "Ctrl+L"
function sequences(id)             // ["Ctrl+Q", "Ctrl+Shift+Q"]  (used by Main.qml)
function sections()                // [{title, rows:[{keys, label}]}] for the dialog
function entry(id)                 // {id, section, label, sequence, alternates}
```

`Main.qml` binds each existing `Shortcut` as
`sequence: Shortcuts.sequence("toggleLyrics")` / `sequences: Shortcuts.sequences("toggleQueue")`;
handler bodies are untouched. The dialog iterates `sections()`, so advertised and real bindings
can no longer drift.

### 6.6 `SettingsHelp.qml` + `HelpText.qml` (new)

```qml
// SettingsHelp.qml (singleton)
readonly property var catalog: ({ "playback.album_auto_cache": { text: "…", note: "…", noteLevel: "warning" } })
function entry(key)      // {text, note, noteLevel} or null
function has(key)        // bool
function keys()          // string[] (test surface)

// HelpText.qml
property string helpKey: ""
property bool showNote: true
readonly property var entry: SettingsHelp.entry(helpKey)
objectName: "settingsHelpText"   // plus the helpKey property for assertions
```

`HelpText` renders one `Label` at `Theme.fontXs`/`Theme.textMuted`, `elide: Text.ElideRight`,
`maximumLineCount: narrowLayout ? 2 : 1`; when `entry.note` is set and `showNote`, a second
`Label` at `Theme.fontXs` in `Theme.statusWarning` wraps to 3 lines. Height is
`implicitHeight` (no fixed spacing) so a hidden entry costs 0 px.

### 6.7 `OfflineDirCard.qml` (new) — follows the `StoragePathCard` precedent

```qml
property var info: ({})            // offline.getDir | offline.validateDir response
property string input: ""          // typed / browsed path (the source of truth before Apply)
property string configuredPath: "" // info.path (effective)
property bool busy: false
property bool mutationAllowed: true

signal inputEdited(string value)
signal validateRequested()
signal applyRequested()
signal resetRequested()

readonly property bool applyEnabled:  mutationAllowed && !busy && input.trim().length > 0
                                      && input.trim() !== configuredPath
readonly property bool resetEnabled:  mutationAllowed && !busy
                                      && info.override !== undefined && String(info.override).length > 0
function fmtBytes(value)
```

Identical interaction shape to `StoragePathCard` (typed path always works; the native
`FolderDialog` is a convenience; **all validation and persistence in Go**). Rendered states:

| State | Rendering |
|---|---|
| Loading | subdued "Reading downloads folder…" status line, buttons disabled via `busy` |
| Valid | "exists • writable • used X of Y (free Z)" plus "Downloaded tracks: N (X GB)" |
| Created | adds "Created this folder with owner-only permissions." |
| Invalid | red `offlineDirError` label with the Go message; Apply disabled |
| Pins elsewhere | warning line "N downloaded tracks stay in the previous folder (%1)." |
| Active downloads | info line "N download(s) continue in the previous folder." after Apply |
| Dir unavailable | warning line "This folder is unavailable right now. New downloads will fail until it returns." |

Object names: `offlineDirCard`, `offlineDirField`, `offlineDirBrowseButton`,
`offlineDirValidateButton`, `offlineDirApplyButton`, `offlineDirResetButton`,
`offlineDirStatus`, `offlineDirError`, `offlineDirHint`.

---

## 7. QML/UX inventory (English copy)

**Styling rules used throughout:** destructive actions (Remove Offline Download, Remove from
Queue) render in `Theme.statusError`; disabled actions render label + reason in
`Theme.textMuted`; separators are 7 px rules with no text; shortcut hints are right-aligned
`Theme.textMuted` key caps at `fontXs`; menu surfaces are `Theme.bgElevated` with a
`Theme.borderSubtle` 1 px border and `Theme.radiusSm`.

### 7.1 Album menu — `contextMenuAlbum` (`AlbumView` header, `⋯` button + right-click/long-press)

| id | Label | Enabled when | Reason when disabled | Destructive |
|---|---|---|---|---|
| `album_play_all` | Play All | `!loading && trackCount > 0` | "This album has no tracks to play." | no |
| `album_shuffle` | Shuffle | same | same | no |
| `album_play_next` | Play Next | same | same | no |
| `album_add_queue` | Add All to Queue | same | same | no |
| — | *(separator)* | | | |
| `album_offline` | Download Album Offline / Remove Offline Download | `!loading && trackCount > 0 && !offlineActive` | "A download is already running for this album." | when pinned |
| `album_radio` | Start Radio | `!loading && (artistMbid \|\| artistName)` | "This album has no artist to seed radio from." | no |
| — | *(separator)* | | | |
| `album_go_artist` | Go to Artist | `artistMbid.length > 0` | "This album has no artist link." | no |
| — | *(separator)* | | | |
| `album_copy_title` | Copy Album Title | `title.length > 0` | "Album details are still loading." | no |
| `album_copy_mbid` | Copy MusicBrainz ID | `mbid.length > 0 && !isLocalId(mbid)` | "This release comes from local file tags and has no MusicBrainz ID." | no |

When `loading`, `album_copy_title`/`album_copy_mbid` are the only items whose enablement can be
true (if a previous album's data is still on screen, all copy actions are disabled with
"Album details are still loading.").

### 7.2 Artist menu — `contextMenuArtist` (`ArtistView`: header + card menus)

| id | Label | Enabled when | Reason |
|---|---|---|---|
| `artist_play_top` | Play Top Tracks | `!loading && hasTracks` | "No popular tracks for this artist yet." |
| `artist_shuffle_top` | Shuffle Top Tracks | same | same |
| `artist_play_next` | Play Next | same | same |
| `artist_add_queue` | Add Top Tracks to Queue | same | same |
| — | *(separator)* | | |
| `artist_radio` | Start Radio | `!loading && (mbid \|\| name)` | "This artist cannot seed a radio station." |
| — | *(separator)* | | |
| `artist_copy_name` | Copy Artist Name | `name.length > 0` | "Artist details are still loading." |
| `artist_copy_mbid` | Copy MusicBrainz ID | `mbid.length > 0 && !isLocalId(mbid)` | "This artist comes from local file tags and has no MusicBrainz ID." |

7 actions, 2 separators, 9 rows. No download action (excluded).

The **same helper instance** also serves the discography and "Fans Also Like" cards, using the
shared `albumCard(ctx)` / `artistCard(ctx)` builders from §7.3 — one helper per view (G2), one
card vocabulary for the same entity type regardless of which view renders it.

### 7.3 Search menus — `contextMenuSearch`

**Album card** (`MediaCard`): `card_album_play` "Play All", `card_album_shuffle` "Shuffle",
`card_album_offline` "Download Album Offline", ─, `card_album_go` "Go to Album",
`card_album_copy_title` "Copy Album Title", `card_album_copy_mbid` "Copy MusicBrainz ID".

Play All / Shuffle emit `playAlbumRequested(mbid)`; **`Main.qml` owns the single implementation**
(`catalog.album` → `playTrackList`), so SearchView and ArtistView do not each grow an async
fetch path. Download uses the existing `pinOfflineRequested("album", mbid, [])` signal —
`offline.pin` expands the tracklist server-side, so the card needs no fetch.

**Artist card**: `card_artist_radio` "Start Radio", `card_artist_go` "Go to Artist", ─,
`card_artist_copy_name` "Copy Artist Name", `card_artist_copy_mbid` "Copy MusicBrainz ID".
No "Play" (D5).

**Top result** (entity-dependent): album → album-card menu; artist → artist-card menu;
track → `hero_go_album` "Go to Album" (enabled if `album_mbid`), `hero_go_artist`
"Go to Artist" (enabled if `artist_mbid`).

### 7.4 Queue menus — `contextMenuQueue`

**Manual rows** (`⋮` button + right-click/long-press; `objectName: "queueRowMenuButton"`):

| id | Label | Enabled when | Reason |
|---|---|---|---|
| `queue_play_now` | Play Now | always | — |
| `queue_move_top` | Move to Top | `index > 0` | "Already at the top of the queue." |
| `queue_move_up` | Move Up | `index > 0` | same |
| `queue_move_down` | Move Down | `index + 1 < count` | "Already at the end of the queue." |
| `queue_remove` | Remove from Queue | always | — (**destructive**) |
| — | *(separator)* | | |
| `queue_offline` | Download for Offline / Remove Offline Download | `track` known | "This queue entry has no track details." |
| `queue_copy` | Copy Track Info | `track.title` known | same |

**Up Next rows**: `queue_play_now` "Play Now", ─, `queue_offline`, `queue_copy`. The move and
remove actions are **omitted** (not disabled), because this list is derived from the current
album/playlist/radio; the section hint reads "Up Next follows the current album, playlist or
radio."

**Now Playing card**: no menu; the row shows the `NowPlayingIndicator` plus a hint
"Playing now".

**Party interaction:** while a listening party is active (`partyModeActive`), `queue_play_now`
is disabled with "The party host controls playback." The other queue edits (move/remove) and
`queue_offline` stay enabled because they only touch this client's queue and local disk. This
mirrors the existing `play_party` rule in `TrackRow.qml:98-99`.

### 7.5 Sources menu — `contextMenuSources`

| id | Label | Enabled when | Reason |
|---|---|---|---|
| `source_play` | Play This Source | `hasTargetTrack && candidate_id` | "No track is waiting for a source." |
| `source_offline` | Download Offline from This Source | `hasTargetTrack && debrid_status !== "not_cached"` | "This Debrid source is not cached yet — play it once or pick another source." |
| — | *(separator)* | | |
| `source_copy_magnet` | Copy Magnet Link | v1 infohash is 40 hex chars | "This source has no v1 info hash for a magnet link." |
| `source_copy_infohash` | Copy Info Hash | any infohash | "This source has no info hash." |
| `source_copy_stream_url` | Copy Stream URL | `stream_url` is loopback | "This source has no shareable local stream URL." |
| `source_copy_details` | Copy Source Details | `candidate_id` | "Source selection expired. Refresh sources and try again." |

### 7.6 TrackRow menu (frozen labels, M12)

Labels stay exactly as `TrackRow.qml:88-115`; M13 only adds `theme`-consistent reason lines
(already present as data, now rendered as a sublabel), `Accessible.name` and item objectNames,
and fixes the `⋯` anchor. No action is renamed, added or removed — M12 tests and user muscle
memory stay valid.

**Controls that display a shortcut label** (all sourced from `Shortcuts.label(id)`): PlayerBar
previous / play-pause / next / mute / lyrics / queue, and TopBar back / forward / search. Every
other control shows text only; no ad-hoc `"(Ctrl+…)"` strings remain in QML.

### 7.7 Tooltip copy (new and migrated)

| Control | Text | Shortcut |
|---|---|---|
| PlayerBar previous / play-pause / next | "Previous track" / "Play or pause" / "Next track" | `Ctrl + ←` / `Space` / `Ctrl + →` |
| PlayerBar shuffle / repeat / volume | "Shuffle queue" / "Repeat mode: %1" / "Volume %1%" | — |
| PlayerBar sources / lyrics / queue / mute / EQ / transfers | existing texts preserved | `Ctrl+L` / `Ctrl+Q` / `M` (others —) |
| PlayerBar party pill, source pill, error subtitle | existing texts preserved | — |
| Sidebar items | "Home", "Search", "Your Library", "Groups", "Channels", "Addons", "Stats", "Diagnostics" (nav hints; the rows already show labels, so the hint is only added to the collapse button) | — |
| Sidebar collapse button | "Collapse sidebar" / "Expand sidebar" | — |
| TopBar back / forward / search | "Back (Alt + ←)" / "Forward (Alt + →)" / "Search the catalog (Ctrl + K)" | map |
| QueuePanel clear / row menu | "Clear the manual queue" / "Queue actions" | — |
| SourcesPanel refresh / candidate card | "Refresh stream sources" / "Right-click for source actions" | — |
| VisibilityBadge | existing three sentences preserved | — |
| PartyBanner / PartyView next | existing texts preserved | — |
| LibraryView share target | existing lock reason preserved | — |
| AlbumView play / shuffle / pin | "Play the album" / "Shuffle the album" / existing pin text | — |
| SearchView search field / cards | "Search artists, albums and tracks" / "Right-click for album actions" / "Right-click for artist actions" | map |

### 7.8 Migration order and deferred sites

1. `Shortcuts.qml` + `Main.qml` bindings (no visual change, unlocks step 3).
2. `HoverToolTip` capability work (`maxWidth`, themed background, shortcut badge).
3. `PlayerBar` (9 migrations + 6 new hints) — highest user-visible value.
4. `TrackRow` (2), `VisibilityBadge` (1), `PartyBanner` (1), `PartyView` (1), `LibraryView` (1),
   `SourcesPanel` (1 + new card hint).
5. New hints: `Sidebar`, `TopBar`, `QueuePanel`, `AlbumView`, `SearchView`.
6. `KeyboardShortcutsDialog` (map-driven).

Deferred with reason: `GroupsView` (4 sites: `:1193`, `:1586`, `:1938`, `:2667`) and
`ChannelsView` (2 sites: `:581`, `:932`). Four of those six are lock-reason tooltips attached to
**disabled** `ComboBox`/`CheckBox` controls, where hover delivery is not guaranteed; converting
them to `HoverToolTip` would either change behaviour (the wrapper's handler is not disabled) or
stay dead. They need the visible-caption treatment, which belongs to the M14 tracker/visibility work.
`ContextMenuHelper`'s own reason tooltip (`:69`) is replaced by the sublabel, not migrated.

### 7.9 Settings help catalog (complete)

Every entry renders under its control via `HelpText { helpKey: "…" }`. ⚠ marks a consequence
note (`noteLevel: "warning"`).

| Key | Description | Note |
|---|---|---|
| `daemon.grpc_addr` | "Unix socket or TCP address used to reach peerpolisd." | — |
| `daemon.stream_base_url_override` | "HTTP base URL used for stream playback." | "Leave empty to use the address peerpolisd reports." |
| `daemon.identity` | "Device identity reported by the daemon." | — |
| `action.reconnect` | "Reconnect to peerpolisd with the values above." | — |
| `action.save_connect` | "Save these settings and reconnect now." | — |
| `action.pairing` | "Link another device by scanning a QR code." | — |
| `action.recovery` | "Export or restore your 24-word recovery phrase." | ⚠ "Anyone with this phrase can take over your identity." |
| `action.diagnostics` | "Inspect NAT, relay, DHT and storage health." | — |
| `network.bandwidth.upload` | "Maximum upload speed for seeding and transfers (KiB/s)." | ⚠ "Public reciprocity enforces a 16 KiB/s floor on any non-zero cap." |
| `network.bandwidth.download` | "Maximum download speed (KiB/s). 0 means unlimited." | — |
| `network.bandwidth.schedule` | "Optional time windows with their own caps and weekdays." | — |
| `action.apply_bandwidth` | "Apply these caps to peerpolisd now." | — |
| `playback.prefer_peerpolis_groups` | "Try local and group sources before external addons." | — |
| `playback.quality_profile` | "Preferred audio quality when several sources exist." | — |
| `playback.external_fallback_mode` | "Automatic resolves external sources silently; Ask opens Sources first." | — |
| `playback.audio_output_device_id` | "Audio device used for playback." | — |
| `playback.prefetch_enabled` | "Resolve and warm the next track before it starts." | — |
| `playback.prefetch_tier4` | "Let prefetch use external public sources." | — |
| `playback.prefer_debrid_over_swarm` | "Use a Debrid link when the provider has it cached." | — |
| `playback.album_auto_cache` | "Cache the rest of the album at low priority when a track plays." | ⚠ "Album caching fills peerpolisd's stream cache and can be evicted. It is not an offline download." |
| `network.wifi_only_album_cache` | "Only auto-cache albums while on Wi-Fi." | — |
| `network.prefetch_on_metered` | "Allow prefetch on metered connections." | ⚠ "Prefetch can use significant mobile data." |
| `playback.audio_backend` | "Audio engine: MPV adds gapless and crossfade; Qt is the fallback." | — |
| `playback.gapless_enabled` | "Remove silence between tracks that belong together." | — |
| `playback.crossfade_sec` | "Blend the end of one track into the next (0 disables it)." | — |
| `playback.replaygain_mode` | "Normalize loudness using track or album gain." | — |
| `playback.replaygain_preamp_db` | "Adjust normalized loudness up or down." | — |
| `playback.replaygain_prevent_clipping` | "Lower the peak when gain would clip." | — |
| `action.equalizer` | "Open the 10-band equalizer and device presets." | — |
| `action.manage_addons` | "Install and order search addons and Debrid providers." | — |
| `network.offline_mode_forced` | "Stop all network access and play pinned downloads only." | ⚠ "Downloads, prefetch and scrobbling pause until you turn this off." |
| `network.wifi_quality_profile` | "Quality preference while on Wi-Fi." | — |
| `network.metered_quality_profile` | "Quality preference on mobile or metered links." | — |
| `network.wifi_only_tier0_sync` | "Sync your personal (Tier 0) library only on Wi-Fi." | — |
| `network.wifi_only_proactive_seeding` | "Seed proactively only on Wi-Fi." | — |
| `network.charging_only_sync` | "Only sync while the device is charging." | — |
| `network.state.simulated` | "Simulate a connection type to test the rules above." | "Simulation affects this client only." |
| `storage.pool_dir` | "Folder peerpolisd uses for the shared group pool." | ⚠ "Changing this needs a peerpolisd restart. Existing files are not moved." |
| `storage.cache_dir` | "Folder peerpolisd uses for the stream cache." | ⚠ "Changing this needs a peerpolisd restart. Cached files are not moved." |
| `storage.data_dir` | "Daemon data folder." | "Read-only here; managed by peerpolisd." |
| `storage.manifests` | "Daemon manifest folder." | "Read-only here; managed by peerpolisd." |
| `action.storage_refresh` | "Re-read the daemon's storage configuration." | — |
| `acoustid.api_key` | "Key used to look up audio fingerprints on AcoustID." | — |
| `acoustid.fpcalc_path` | "Path to the fpcalc binary. Empty uses PATH." | — |
| `action.save_acoustid` | "Save these AcoustID settings." | — |
| `scrobble.listenbrainz_enabled` | "Send your listening history to ListenBrainz." | — |
| `scrobble.listenbrainz_token` | "User token from your ListenBrainz settings." | ⚠ "Stored locally in settings.json with owner-only permissions." |
| `scrobble.lastfm_enabled` | "Send your listening history to Last.fm." | — |
| `scrobble.lastfm_api_key` | "Last.fm API key." | ⚠ "Stored locally; never shown again after saving." |
| `scrobble.lastfm_api_secret` | "Last.fm API secret." | ⚠ "Stored locally; never shown again after saving." |
| `scrobble.lastfm_session_key` | "Last.fm session key from the authorization flow." | ⚠ "Stored locally; never shown again after saving." |
| `action.flush_scrobbles` | "Send queued scrobbles now." | — |
| `action.save_scrobbles` | "Save these scrobbling credentials." | — |
| `metadata.musicbrainz_enabled` | "Canonical artists, releases and tracklists." | — |
| `metadata.coverartarchive_enabled` | "High-resolution cover art." | — |
| `metadata.listenbrainz_enabled` | "Popular tracks, similar artists and discovery." | — |
| `metadata.lrclib_enabled` | "Time-synced and plain lyrics." | — |
| `metadata.theaudiodb_enabled` | "Artist banners and biographies from TheAudioDB." | — |
| `metadata.theaudiodb_api_key` | "TheAudioDB API key." | — |
| `metadata.fanarttv_enabled` | "Artist artwork from Fanart.tv." | — |
| `metadata.fanarttv_api_key` | "Fanart.tv API key." | — |
| `metadata.lastfm_enabled` | "Extra biographies and popularity from Last.fm." | — |
| `metadata.lastfm_api_key` | "Last.fm API key for metadata." | — |
| `metadata.deezer_enabled` | "Fast search suggestions and artist portraits." | — |
| `action.save_metadata` | "Save the provider switches and keys." | — |
| `action.refresh_cache_stats` | "Recompute local cache usage." | — |
| `action.clear_cache` | "Delete cached metadata and artwork." | ⚠ "Artwork downloads again on next view; no library data is removed." |
| `action.clear_artwork` | "Delete cached artwork only." | — |
| `action.shortcuts` | "Open the keyboard shortcuts reference." | — |
| `debug.enabled` | "Write a verbose debug log and enable the Debug view." | ⚠ "Applies immediately and creates an owner-only log file." |
| `action.debug_console` | "Open command and event traces." | — |
| `offline.dir` | "Folder where downloaded tracks are stored." | ⚠ "Changing this does not move or delete existing downloads; new downloads use the new folder." |
| `action.offline_validate` | "Check the folder exists, is writable and is allowed." | — |
| `action.offline_apply` | "Use this folder for new downloads." | — |
| `action.offline_reset` | "Go back to the default downloads folder." | — |

`HelpText` also renders under the bandwidth schedule rows (`network.bandwidth.schedule`), the
two storage cards (`storage.pool_dir` / `storage.cache_dir`) and the offline card
(`offline.dir`), so no control is left without a description.

---

## 8. Test matrix

Every Go test is hermetic (no daemon, no network; fake guards and temp dirs only). Every QML
test runs with `QT_QPA_PLATFORM=offscreen` and ends with `verifyNoWarnings(harness.warnings)`,
so a single warning fails the case — zero QML errors is asserted per test, not just once.

**Red-before-green proof (each of these fails at `d2bf8f8`):** `contextMenuReasonVisibleWithoutHover`
(no menu exposes a visible reason), `albumMenuWiring` / `artistMenuWiring` / `searchCardMenus` /
`queueManualVsUpNext` / `sourceMenuWiring` (those menus do not exist), `hoverToolTipMaxWidthAndShortcut`
(`maxWidth` is never applied), `shortcutsMapMatchesDialog` (no map), `settingsHelpCoverage`
(zero help captions), `offlineDirCardStates` / `offlineDirSection` (no card), and every test in
§8.1–8.3 (no `offline.*Dir` commands, no `root_path`, no `not_a_mbid`). The executor should
confirm this by running the new tests against the unmodified tree first.

### 8.1 Go — offline directory (`go/internal/app/m13_offline_dir_test.go`, new)

| Scenario | Assertion | Regression caught |
|---|---|---|
| Relative path `"Downloads"` | `code == "dir_not_absolute"` | UI accepting a CWD-relative folder |
| `"~/Music"` and `"$HOME/x"` | `code == "dir_not_supported"` | silently creating a literal `~` folder |
| `"/"` | `code == "dir_is_root"` | writing pins into the filesystem root |
| Path is an existing regular file | `code == "dir_is_file"` | mkdir failing with a raw error |
| Missing path + `create_if_missing:true` | `valid`, `created:true`, `os.Stat` mode `0700` | world-readable downloads |
| Existing dir with `0500` | `code == "dir_not_writable"` (skip when `os.Geteuid()==0`) | discovering unwritable only at first pin |
| Inside `paths.CacheDir` / `ArtworkDir` / `LogsDir` | `code == "dir_inside_managed"` | downloads mixed into the artwork cache |
| Inside fake daemon `pool_dir` | `code == "dir_inside_daemon_storage"` | double-managed storage that GC sweeps |
| Inside fake share mount | `code == "dir_inside_share_mount"` | downloads re-indexed by the daemon |
| Daemon offline (guard returns error) | `valid:true` + one warning | blocking a client-local change on daemon health |
| `offline.setDir` happy path | settings file contains `offline.dir`, manager `OfflineDir()` == new path, `applied:true` | persistence/apply divergence |
| `offline.setDir` with unwritable dir | `ok:false`, settings unchanged, manager unchanged | half-applied state |
| `offline.resetDir` | `override == ""`, manager back to `paths.OfflineDir` | stale override |
| `settings.update` with `offline.dir` | value unchanged | bypassing validation through the batch save |
| `offline.stats` after a root change | `offline_dir` = new, `default_offline_dir` = old, `pins_outside_dir` = N | stats lying after a change |

### 8.2 Go — offline manager (`go/internal/library/offline_dir_test.go`, new)

| Scenario | Assertion | Regression caught |
|---|---|---|
| `SetOfflineDir` then `PinTracks` | file lands in the new root, `root_path` recorded | new pins using the old root |
| Pin starts (blocking resolver), then `SetOfflineDir` | pinned file lands in the **old** root; manager reports the new root | mid-flight scatter across roots |
| Unpin a pin recorded under root A while current root is B | file deleted from A | orphaned downloads after a folder change |
| Unpin a legacy row (`root_path = ''`) | file deleted from the constructor's default root | breaking existing users' unpin |
| Unpin a row whose `local_path` is outside every known root | `removed_files == 0`, file intact | deleting a user's ShareMount file |
| DB created at migration 007, then opened with 008 | rows preserved, `root_path == ''`, pins still list | destructive migration |
| `ProbeOfflineDir` on an existing dir | never `chmod`s it (mode unchanged) | silently changing permissions of a user folder |

### 8.3 Go — clipboard (`go/internal/app/m13_clipboard_test.go`, new)

| Scenario | Assertion | Regression caught |
|---|---|---|
| `clipboard.album\|artist\|track` with `field:"mbid"` and `local:*` id | `code == "not_a_mbid"` | copying a synthetic id as a MusicBrainz ID |
| `clipboard.source` `magnet` with `MagnetURI` containing `&tr=…passkey=SECRET` | output has no `tr=`, no `passkey`, no host | leaking tracker credentials |
| `clipboard.source` `stream_url` with `https://debrid.example/signed?token=…` | `code == "unsafe_url"` | copying a signed, expiring URL |
| `clipboard.source` `details` | no `http`, `token`, `header`, `passkey`, `magnet_uri`, `download_url` substrings | details leaking a secret |
| `clipboard.track` `info` with empty artist | text == title, no leading `" - "` | malformed copy text |
| `clipboard.source` expired candidate | `code == "candidate_expired"` | relying on a stale menu |

### 8.4 C++/QML (`ui/tests/test_m13_ui.cpp`, new)

| Test slot | Scenario | Regression caught |
|---|---|---|
| `menuActionsAlbumStates` | `MenuActions.album(ctx)` for normal / loading / empty / `local:` album | wrong enablement or a missing reason |
| `menuActionsRowCap` | every builder ≤ 12 rows; `TrackRow` still exposes ≥ 13 actions | menu overflow on phones; accidental M12 drift |
| `contextMenuReasonVisibleWithoutHover` | open a menu with a disabled action + reason; assert `actions` data **and** that `renderedTexts` contains the reason | reason hidden behind hover (the D10 defect) |
| `contextMenuClearsDelegatesOnClose` | open → close → `actions` is empty, `rowCount == 0` | per-row popup proliferation (G2) |
| `contextMenuCopyRoundTrip` | trigger a copy action, `bridge.reply(..., {text:"X"})`; assert `copyToClipboard` received `"X"` and a success toast is queued | broken copy wiring |
| `contextMenuCopyFailure` | `bridge.fail(..., "candidate_expired")`; assert `copyFailed` emitted with the Go message | silent copy failure |
| `hoverToolTipMaxWidthAndShortcut` | `maxWidth:120`, long text + `shortcut:"Ctrl + L"`; content width ≤ 120, badge text visible | dead `maxWidth` (today's bug) |
| `hoverToolTipDoesNotSwallowClicks` | a `ToolButton` with a `HoverToolTip` child; `QTest::mouseClick` at its centre; `clicked` fired exactly once | tooltip layer eating presses |
| `shortcutsMapMatchesDialog` | `Shortcuts.sequence("playPause") == "Space"`; dialog rows == `Shortcuts.sections()` count and first row text | dialog/implementation drift |
| `albumMenuWiring` | open `contextMenuAlbum` on a loaded album; trigger Play All → `playTrackList` called with the track list; trigger Copy Title → `clipboard.album` with `field:"title"` | menu exists but does nothing |
| `albumMenuLocalMbid` | album MBID `local:album:…`; `album_copy_mbid` disabled with the local-tags reason | promising a MBID that does not exist |
| `artistMenuWiring` | trigger Start Radio → `radio.start` with `seed_type:"artist"`; Follow/Play buttons unchanged | radio regression |
| `searchCardMenus` | right-click an album `MediaCard` → `contextMenuSearch` opens; Play All triggers exactly one `catalog.album`, then `playTrackList` with its tracks; Download calls `offline.pin` with `scope_type:"album"` and no fetch | cards with no menu / duplicated track logic / double fetch |
| `searchStartRadioWired` | `TrackRow` in `SearchView` emits `startRadioRequested` → `radio.start` (drive-by #1) | dead menu item |
| `queueManualVsUpNext` | manual row: Move to Top → `moveQueueItemToTop(index)`; Up Next menu has no move/remove ids at all; Play Now → `jumpToUpNext(index)` | index actions applied to the wrong list |
| `queueOfflineUsesPayload` | Download Offline from a queue row → `offline.pin` carries `track_key`/`title`, never the index | stale index downloading the wrong track |
| `sourceMenuWiring` | Copy Magnet → `clipboard.source` `field:"magnet"`; Download → `offline.pin` with `candidate_id`; Debrid `not_cached` disabled with reason | missing D4 wiring / unsafe copy |
| `offlineDirCardStates` | three `info` fixtures (ok, created, error) → status/error labels, Apply/Reset enablement, objectNames | card rendering the wrong state |
| `settingsHelpCoverage` | instantiate `SettingsView`; collect every `helpKey` from `settingsHelpText` items and assert it is a superset of a literal 45-key list (one per control); spot-check text/notes for `offline.dir`, `playback.album_auto_cache`, `storage.pool_dir` | a section silently losing help |
| `offlineDirSection` | `SettingsView` contains `offlineDirCard`; Validate emits `offline.validateDir`; Apply emits `offline.setDir`; Reset emits `offline.resetDir` | card present but not wired |
| `allComponentsLoad` | load `ContextMenuHelper`, `HoverToolTip`, `MenuActions`, `Shortcuts`, `SettingsHelp`, `HelpText`, `OfflineDirCard`, `TrackRow`, `MediaCard`, `QueuePanel`, `SourcesPanel`, `AlbumView`, `ArtistView`, `SearchView`, `PlayerBar`, `SettingsView` | any QML error / missing CMake registration |

### 8.5 Cross-cutting verification (executor)

1. `make proto-check` — must report no drift (no proto touched).
2. `CGO_ENABLED=0 go build ./pkg/... ./go/internal/...` and
   `CGO_ENABLED=0 go test -count=1 ./go/internal/...`.
3. `go test -race -count=1 ./go/internal/...` — mandatory because `SetOfflineDir` and the
   per-job root snapshot add shared state.
4. `gofmt -s -w ./go && go vet ./pkg/... ./go/...`.
5. `make core-lib`, `cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON`,
   `cmake --build build/ui`.
6. `QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure` — includes
   `m13_ui`, and must keep `m11_ui`, `m12_ui`, `bridge_smoke`, `audio_controller` green.
7. Commit through the hooks (no `--no-verify`); inspect `build/hooks/post-commit-build.log`.

**Migration safety check (one extra, manual, before commit):** copy an existing
`metadata.db` into a temp dir, open it with the new binary, confirm `schema_migrations` gains
`008` and `SELECT count(*) FROM offline_pins` is unchanged.

---

## 9. Parallelism preview

Six parallel write scopes (W0–W5) plus an integrator (W6), and three barriers (B1–B3). The rule
that keeps this safe: **`Main.qml`,
`SettingsView.qml`, `CMakeLists.txt`, and `go/internal/library/offline.go` each have exactly
one owner.**

| Worker | Owns (exclusive write scope) | Produces | Blocked by |
|---|---|---|---|
| **W0 — Go offline dir + settings** | `go/internal/config/settings.go`, `go/internal/library/offline*.go`, `go/internal/library/diskusage_*.go`, `go/internal/library/migrations/008_*.sql`, `go/internal/app/offline_dir.go`, `go/internal/app/router.go`, `go/internal/app/discovery.go`, `go/internal/app/clipboard.go`, `go/internal/app/m13_*_test.go` | §4.2–4.5 commands, §5.1–5.11 | — (starts immediately) |
| **W1 — menu & tooltip primitives** | `ContextMenuHelper.qml`, `HoverToolTip.qml`, `Shortcuts.qml`, `MenuActions.qml`, `MediaCard.qml`, `TrackRow.qml`, `KeyboardShortcutsDialog.qml`, `Main.qml` | §6.1–6.5, G2, D1/D6/D10, Main shortcut wiring + `pinOffline` candidate arg | — |
| **W2 — album / artist / search** | `views/AlbumView.qml`, `views/ArtistView.qml`, `views/SearchView.qml` | D2, D5, §7.1–7.3 | **B1** = W1 lands `MenuActions` + `MediaCard` + `ContextMenuHelper` contract |
| **W3 — queue / sources** | `components/QueuePanel.qml`, `components/SourcesPanel.qml` | D3, D4, §7.4–7.5 | **B1** |
| **W4 — settings + offline card** | `views/SettingsView.qml`, `components/OfflineDirCard.qml`, `components/SettingsHelp.qml`, `components/HelpText.qml` | D7, D8 UI, §6.6–6.7, §7.9 | **B2** = W0 lands `offline.*Dir` (catalog authoring can start earlier) |
| **W5 — tooltip sweep (non-Main)** | `PlayerBar.qml`, `Sidebar.qml`, `TopBar.qml`, `VisibilityBadge.qml`, `PartyBanner.qml`, `PartyView.qml`, `LibraryView.qml` | D6 migration waves 3–5 | **B1** (needs `Shortcuts` + final `HoverToolTip`) |
| **W6 — integrator/tests** | root `CMakeLists.txt`, `ui/tests/CMakeLists.txt`, `ui/tests/test_m13_ui.cpp` | §8.4, module registration | **B3** = W1–W5 complete; W6 then runs the full gate |

**Barriers and sequencing**
* `B0` (not a wait): W0 and W1 start in parallel; they share no file.
* `B1` freezes the QML API: `ContextMenuHelper` action schema, `MenuActions` signatures,
  `MediaCard.menuRequested`, `Shortcuts` ids, `HoverToolTip` properties. After B1, W2/W3/W5 can
  work concurrently without touching each other's files.
* `B2` freezes the command names/payloads from §4.2. W4 must not invent a field; if the Go
  payload needs a change, W0 edits it and re-freezes.
* `B3` is the single CMake edit. **Root `CMakeLists.txt` is edited once, by W6**, after all five
  new QML files exist; nobody else touches it (adding a file earlier would break the build for
  everyone). Likewise `ui/tests/CMakeLists.txt`.

**Conflict notes**
* `Main.qml` is W1's alone. W2/W3 need new signal handlers in it (`onPinSourceRequested`,
  `onPlayAlbumRequested`, `onStartRadioRequested` for search). Rather than letting three workers
  edit it, W1 adds **all** Main.qml handlers for M13 up front (they are inert until the emitting
  view exists). If W2/W3 need a change, they report it and W1 applies it.
* `SettingsView.qml` is W4's alone; W0 never edits QML.
* `TrackRow.qml` is W1's alone; W2 only *uses* it (no edits), which is why the search-side
  `canonicalTrackKey` fix lands in `SearchView.qml`, not `TrackRow.qml`.

**Merge order:** W0 → W1 → (W2, W3, W4, W5 in any order) → W6 → full gate. Each merge is a
single commit; the pre-commit hook may re-pin if core advanced (stop and re-read §1).

---

## 10. Risk register

| # | Risk | Likelihood | Impact | Mitigation | Verification |
|---|---|---|---|---|---|
| **R1** | **Per-row popup proliferation.** A 100-row search result would materialize 100 `Menu` objects; the M12 design already does this for every `TrackRow`. | High | Medium (memory, first-open jank) | `ContextMenuHelper` drops `actions` to `[]` on `closed`, so delegates exist only while a menu is open; view-level surfaces use exactly one helper; menus never nest. | `contextMenuClearsDelegatesOnClose`; code review asserts one helper per view |
| **R2** | **Tooltip layer swallowing clicks.** The wrapper is a full-size `Item` at `z:1000`; a future `MouseArea`/`TapHandler` inside it (or a change to `HoverHandler`) would eat presses. | Medium | High (dead buttons) | Wrapper stays `HoverHandler`-only, documented in the file header; no `enabled`-dependent hit testing; every migrated control keeps its own click handler. | `hoverToolTipDoesNotSwallowClicks` (synthetic click) |
| **R3** | **Settings help clutter on mobile.** ~60 captions could add ~950 px of scroll and squeeze controls at `W = 360` (usable text ≈ 264 px). | High | Medium | One line at `fontXs` + elide on wide layouts, ≤ 2 wrapped lines when `narrowLayout` (`width < 600`); zero height when an entry is missing; consequence notes only for the ⚠ entries; no icon columns. | `settingsHelpCoverage` counts keys; manual 360 px screenshot in the PR |
| **R4** | **Hot-swapping the offline dir during active downloads.** Files could scatter across roots or a job could write into a folder the user just abandoned. | Medium | High (misplaced files, confusing progress) | `PinItems` snapshots the root at job start; `SetOfflineDir` takes `dirMu`; set-dir response/toast reports `active_downloads_continuing`; no file is ever moved. | `TestSetOfflineDirDuringActivePin`, `TestSetOfflineDirAffectsOnlyNewPins` |
| **R5** | **Stale queue indices.** Reorder/removal resets the model (`JsonListModel::setItems` → `beginResetModel`); a queued action could hit the wrong track. | Medium | High (wrong track removed/downloaded) | Synchronous index actions use the index *at trigger time* (models reset synchronously); asynchronous actions (`offline.pin`, `clipboard.track`) never send an index — they send `track_key`/metadata; Up Next exposes no move/remove at all. | `queueManualVsUpNext`, `queueOfflineUsesPayload`; `-race` Go tests |
| **R6** | **Copied signed URLs / tracker credentials leaking.** A magnet built from `MagnetURI`, a Debrid `download_url`, or an `https` stream could carry a passkey or token. | Medium | High (credential leak) | Magnet is rebuilt from the 40-hex v1 hash only; `stream_url` requires `IsLoopbackStreamURL`; `HTTPSURL`/`HTTPHeaders` are `json:"-"` and never serialized; `details` prints a fixed whitelist of fields. | `TestClipboardSourceUsesCacheAndStripsTrackers` (extended), full `m13_clipboard_test.go` matrix |
| **R7** | **Action duplication between menus and buttons.** Album/artist screens already have Play/Shuffle/Radio/Follow buttons; a menu that reimplements them drifts. | High | Medium | Both entry points call the **same view function** (`playAll()`, `playShuffled()`, `togglePin()`); `MenuActions` only decides labels/enablement/reasons, never behaviour; buttons keep their labels. | Reviewer checklist; `albumMenuWiring` asserts the same invokables the buttons use |

**Residual risks accepted:** `GroupsView`/`ChannelsView` keep their (partly unreachable) tooltips
until M14/M16; `TrackRow`'s 16-row menu stays above the new 12-row guideline until M16.

---

## 11. Open questions for the human architect (max 5, binary)

1. **Mount-point handling for the downloads folder.** M13 hard-rejects daemon-managed folders
   and share mounts, and only *warns* for other removable/network filesystems (no mount-point
   detection, to stay portable and dependency-free).
   *Recommendation:* Option A, warn-only. *Option B:* add mount detection and hard-reject any
   mount point — more platform code, and it blocks users who keep music on an external SSD.

2. **Settings help visibility.** Always-visible compact captions (one elided line, 2 lines when
   narrow), no toggle.
   *Recommendation:* Option A (always visible; satisfies "every control receives help" and works
   on touch). *Option B:* add a "Show option help" switch that hides captions on mobile — needs
   a new persisted setting and weakens the acceptance criterion.

3. **`TrackRow` menu ownership.** Keep the row-owned menu and release its delegates on close;
   hoisting it to a view-level singleton is deferred to UI M16.
   *Recommendation:* Option A (keep + clear; no churn in the four host views, M12 tests untouched).
   *Option B:* hoist now (cleaner single popup per view, but cross-view closure plumbing and a
   rewrite of every `TrackRow` host).

4. **Album "Start Radio" semantics.** Seed `radio.start` with `seed_type:"artist"` using the
   album's artist (the only supported seed types are track and artist).
   *Recommendation:* Option A (artist-seeded radio, labelled "Start Radio"). *Option B:* omit the
   action from the album menu until the core supports album seeds.

5. **Scope of the seven drive-by fixes in D11.7.** Include them in M13.
   *Recommendation:* Option A (include; each is one line and each has a test — leaving them makes
   "complete surfaces" false). *Option B:* file them separately and keep M13 strictly additive.
