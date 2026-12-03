# UI Milestone 12 — Locked Implementation Plan

**Status:** LOCKED specification for the executor session. No decisions remain open inside the
scope defined here; §12 lists the only questions that require the human architect before or
during execution. If the human does not answer before the executor reaches the item, the
executor proceeds with the recommended default.

**Revision:** 1.1 — hostile security/protocol/UI review applied. The concrete corrections are
listed in Appendix C so the executor does not reintroduce a superseded design.

**Planning basis:** `peerpolis-music` @ `0337fb2` (clean), mirrored core contract
`peerpolis` @ `f0301edd61d25d2e85f2f036e3698398feba074f`, 66 RPCs. The audit below was performed
statically against that tree; per the planning rules no build, no test run and no
`sync-proto.sh` execution was performed in this session.

**Scope of this milestone:** UI Milestone 12 of `SPEC.md` §8 — offline download feedback,
buffering/download telemetry, now-playing indicators, context menus and tooltips.

**Non-negotiable execution rules (inherited, restated):**

1. All aggregation, progress math, speed/count formatting, retry/cancel orchestration and
   clipboard payload construction land in `go/internal/...`. C++ exposes properties and observes
   media readiness only; M12 adds no new QML business logic or JSON parsing. (The pre-existing
   M9 `party.*` `JSON.parse` blocks are out of scope; M12 must not copy that pattern.)
2. Only `go/capi/bridge.go` may `import "C"`. This milestone adds **zero** new C exports and does
   not touch that file. `go/internal/...` and `pkg/...` stay `CGO_ENABLED=0` and `-race` clean.
3. No new daemon capability: zero gRPC RPCs, zero daemon flags, zero fields invented in
   `../peerpolis`. The mirror pin stays at `f0301ed`. If a genuine daemon gap is found, stop and
   write a separate core-side diff proposal — never implement it here.
4. No duplicate BitTorrent engine and no bypass of `peerpolisd` for transfers. User-initiated
   Tier 4 downloads go through the resolver's existing open path (Debrid handoff or external
   public stream), and therefore remain reciprocally seeded by `peerpolisd`.
5. Public reciprocity: no "upload off" affordance, no leech-only copy, no download-only switch.
6. Qt thread safety: no blocking call on the GUI thread; push events are copied to `QString`
   before queueing; delivery uses `QMetaObject::invokeMethod(..., Qt::QueuedConnection)`.
7. Every C-ABI `char*` is freed through `MusicCoreFree`; `core_bridge.cpp` keeps RAII ownership.
8. Secrets: signed URLs, Debrid credentials and raw transfer errors never appear in tooltips,
   menus, toasts, popovers or copied text beyond the sanitized daemon payload.
9. Hermetic tests only: `httptest.NewServer`, mock gRPC, local fixtures; no live MusicBrainz,
   LRCLIB, Torznab, Debrid provider or public tracker.
10. Hooks stay authoritative: commit normally (`pre-commit` proto gate, `post-commit` build);
    never `--no-verify`; inspect `build/hooks/post-commit-build.log`.

---

## 1. Gates and scope

### G1 — Contract stability (resolved)

**Result: M12 adds zero proto/RPC surface and the mirror pin does not move.**

Verified in the tree:

- `proto/peerpolis/v1/.synced-from` pins `core_commit=f0301edd61d25d2e85f2f036e3698398feba074f`
  and `rpc_count=66`.
- `grep -c '^  rpc ' proto/peerpolis/v1/api.proto` is 66.
- M12 consumes only already-mirrored messages: `TransferStatus`, `GetTransferStatus`,
  `WatchTransfers`, `DownloadContent`, `OfflinePin`-related local commands (not RPCs),
  `shares.list` and `daemon.status` capabilities.
- No core-side field is required. The two apparent gaps are deliberately handled client-side:
  - `TransferStatus` has no cancel RPC. M12 cancels only **client-owned offline downloads**
    (`offline.cancel`, a Go router command), never daemon transfers. Stream/transfer rows are
    explicitly non-cancellable.
  - `TransferStatus` has no "user-initiated" flag. The client owns that provenance (offline pins
    and album-cache jobs are Go-side state), so no core field is needed.
- A `CancelTransfer`/`AbortTransfer` RPC would be a core milestone, not an M12 change. It is
  listed as deferred, not proposed.

**Mandatory first command for the executor:**

```bash
cd peerpolis-music
git status --porcelain            # must be empty
make proto-check                  # must print the gate success and change no file
grep -qx 'core_commit=f0301edd61d25d2e85f2f036e3698398feba074f' proto/peerpolis/v1/.synced-from
test "$(grep -c '^  rpc ' proto/peerpolis/v1/api.proto)" -eq 66
```

If `make proto-check` wants to sync, stop: the executor must not run `sync-proto.sh` or re-pin
inside M12. Report to the human.

### G2 — M11 dependency audit (resolved)

| M12 deliverable | What M11 already provides | Where it is surfaced today | What is genuinely missing |
| --- | --- | --- | --- |
| Album/track offline feedback | `AlbumView.pinOfflineRequested`, `Main.pinOffline`, `offline.pin/unpin/list/stats/setMode`, `OfflinePinManager.PinTracks`, `offline.progress` (per track, byte-level on the HTTP path), `offline.updated`, `pinnedTrackKeys`/`pinnedScopes`, `TrackRow.isPinned`, Library offline filter/stats | Album button flips only after the whole synchronous `offline.pin` returns and `offline.list` refreshes; `Main.qml:711` turns each `offline.progress` into a full `offline.list` + `network.state.get`; `TrackRow` shows only a pinned badge; `pinned_scopes` marks an album pinned after its **first** track; there is no per-scope track-key map | Tier 4 resolution (adapter hard-disables external), scope snapshot/per-track model, optimistic state, error surface, retry, cancel, idempotency, progress bar/badge, all-pinned scope semantics, `pinned_scope_tracks` |
| Buffering/download telemetry | `AudioController.buffering` bool, Qt Multimedia `mediaStatusChanged`, mpv `paused-for-cache`; `TransferWatcher` with `Snapshot`/`StatusFor`/`Upsert`; `debrid.transfers`; `TransferStatus` has `bytes_downloaded`, `total_bytes`, `buffer_ready_bytes`, `download_bps`; `prefetch.updated`; capability probe | `PlayerBar` shows an undifferentiated spinner for `resolving || buffering`; `prefetchActive/ReadyBytes` exist in C++ but are not rendered; `debrid.transfers` is not called from QML | `bufferPercent`, `isBuffering`, `downloadSpeedText`, `activeDownloadsCount`, Go aggregation/formatting, matched-current-stream selection, Transfers popover, SourcesPanel text |
| Now-playing indicators | `TrackRow.isPlaying` property and partial accent/tint treatment; `AudioController.currentTrack`; `PartyBanner.isPlaying` | `isPlaying` is never bound by any view; only PartyBanner receives a playing bool | Canonical predicate, shared animated indicator, per-view bindings (Search, Album, Artist, Library, Channels, Queue, Party), paused state, prefetched-but-not-playing distinction |
| Context menus | `TrackRow` has an inline partial `Menu` + `...` button; QueuePanel has up/down/remove buttons; SourcesPanel has click-to-play cards; `coreBridge.copyToClipboard` exists | TrackRow menu only (Play Now/Next/Queue/Choose Source/Radio/Offline/Playlist/Party); no right-click or long-press; no album/artist/queue/source menus; clipboard text is built in QML where used | `ContextMenuHelper` component, target action matrix, enabled reasons, destructive styling, right-click/long-press/`...` parity, Go clipboard commands, sanitization |
| Tooltips | 41 `ToolTip` references in 8 files (PlayerBar 18, SourcesPanel 2, VisibilityBadge 3, PartyBanner 2, GroupsView 8, LibraryView 2, PartyView 2, ChannelsView 4) | Ad-hoc attached `ToolTip` with inconsistent delay/max width; no shortcut slot; many icon buttons and transport controls have none | One `HoverToolTip` wrapper, complete control coverage, shortcut labels, accessibility text, hover-only touch policy |
| Toast/banner service | Per-view `statusMessage` banners (Addons, Groups, Library, Settings, Channels, Pairing, Recovery, EQ) and `PartyBanner.notice` | Local banners only; no global transient feedback | `ToastService` singleton + `ToastHost`, queue/dedup/severity, coexistence rule |

**M11 components M12 must reuse (never duplicate):** `daemon.TransferWatcher`,
`daemon.Feature*`/`Capabilities`/`FeatureDisabledMessage`, `OfflinePinManager` +
`OfflineProgressEvent`, `AlbumCacheManager`, `PrefetchManager`, `CoreBridge.coreEvent` and
`prefetchUpdated`, `daemonCapabilities`/`daemonCapabilityMessages`, `TrackRow.isPlaying` (replaced
by `isCurrent`), existing `ToolTip` usages (migrated, not left beside the wrapper).

### G3 — Degradation for older daemons (resolved)

`daemonCapabilities` is probed once per connection and resets on disconnect. Every M12 surface
must render without breaking playback.

| Surface | `transfers` unsupported | `debrid` unsupported | `probed=false` |
| --- | --- | --- | --- |
| PlayerBar buffering | Backend media readiness still drives `isBuffering`/`bufferPercent`; `downloadSpeedText` empty; no stream speed | No change (debrid is not required for playback) | `isBuffering` still works; no "daemon too old" copy until probe completes |
| Transfers button/popover | Button remains visible; badge counts user offline downloads only; popover shows the canonical `FeatureDisabledMessage("transfers")` in a `CapabilityNotice` and hides the Streaming section | Debrid rows absent; offline rows still shown; no error unless the user tries a debrid-only source | Popover header shows "Checking peerpolisd…"; no disabled copy |
| Album/Library offline download | Works unchanged (offline pin is a client download; speed from byte deltas); no live daemon transfer row | Tier 1–3 downloads work; a debrid-only candidate fails with the sanitized `debrid_unavailable` code; Retry stays enabled | Works; no capability banner until probe |
| SourcesPanel | No transfer chip; playback unaffected | Debrid delivery chip absent; candidate list is whatever the resolver returned | "Checking peerpolisd…" |
| Now playing / context menus / tooltips / toasts | Fully functional (no daemon dependency) | Fully functional; source download for debrid candidates disabled with reason | Fully functional |
| Existing playback | Unaffected: no command becomes a hard dependency of `playTrack*`/`stream.resolve` | Unaffected | Unaffected |

Implementers must reuse `FeatureDisabledMessage` (canonical copy) rather than duplicate strings
in QML. The five probe message strings must not change in this milestone.

### G4 — Scope fence (resolved)

**In scope**

- Offline album/track end-to-end fix: Tier 1–4 resolution for `offline.pin`, scope progress
  events, optimistic UI, per-track badges, failure copy, retry, cancel, idempotency, already
  pinned/already local behavior.
- Buffering/download telemetry: Go snapshot + `AudioController` properties, PlayerBar text and
  Transfers popover anchored to PlayerBar, SourcesPanel current-stream text.
- Now-playing indicator component and bindings in Search, Album, Artist, Library, Channels,
  Queue and Party.
- `ContextMenuHelper` and the action matrix for track, album, artist, queue and source targets.
- Shared tooltip wrapper applied to existing and missing controls.
- Global toast service for download/copy/cancel feedback.
- Hermetic Go, C++ and offscreen QML tests for all of the above.

**Deferred (not in M12, may be M13+)**

- Cancel/abort of daemon-owned stream transfers (requires a new core RPC).
- Host transfer telemetry in a Listening Party (no party field; do not invent one).
- A download-manager page, persistent download queue across restarts, bandwidth scheduling for
  downloads, per-track quality/transcoding choices.
- Android foreground-service notifications for download completion.
- Local Offline Music Directory picker (still M11 open question Q3; changing `paths.OfflineDir`
  without a pin migration would orphan files).
- MPRIS/Android media-session changes, new keyboard shortcuts, EQ/settings redesign.

**Excluded (never in this milestone)**

- Any proto/RPC/daemon flag change or a write to `../peerpolis`.
- Provider/Debrid integration work beyond reusing M11's resolver.
- Prefetch policy, thresholds, TTL or queue-kind changes; album-cache policy changes.
- A second BitTorrent engine, direct tracker access or a `peerpolisd` bypass.
- Any upload-disable/leech affordance.
- Moving business logic into QML/C++.

---

## 2. M11 audit table (expanded evidence)

| Artifact | Location | Current behavior | M12 use | Change needed |
| --- | --- | --- | --- | --- |
| `TransferWatcher` | `go/internal/daemon/transfers.go` | One long-lived `WatchTransfers` (750 ms), `GetTransferStatus` seed, 1 s→15 s backoff, in-memory snapshot, 1 s progress throttle, emits `debrid.transfer.updated` | Source of stream/pipeline rows and current buffer telemetry | No change; add a second observer from the app hub |
| `TransferStatusJSON` | `transfers.go:193` | Snake-case projection incl. `buffer_ready_bytes`, `total_bytes`, `download_bps`; no formatted text | App telemetry hub builds rows from `TransferStatus` (not this projection) | Additive formatting only in app; keep this function unchanged for `debrid.transfers` |
| `debrid.transfers` | `go/internal/app/debrid.go:497` | Snapshot from watcher or one `GetTransferStatus`; capability-gated | Not used by M12 popover (new `transfers.summary`); kept for compatibility | No change |
| `debrid.transfer.updated` | watcher emit | `{event_kind, status}` at state change and ≤1 Hz progress | Drives live popover/PlayerBar | No shape change |
| Capabilities | `daemon/capabilities.go` | `transfers`, `debrid`, `external_streams`, `global_shares`, `storage_config`, `probed`, messages; 30 s retry on unsupported | All M12 degradation | No change |
| `CoreBridge.daemonCapabilities` | `core_bridge.h:37` | Parsed from `daemon.status`; constructor initializes every feature | Popover/AlbumView/SourcesPanel notices | No change |
| `coreEvent` | `core_bridge.cpp:375` | Every event copied/queued then emitted to QML | Still emitted; new typed properties avoid QML parsing | Additive event parsing |
| `prefetch.updated` | `resolvers/prefetch.go:478` | `request_token`, `track_key`, `warm_state`, `ready`, `transfer_id`, optional candidate | Background rows and next-track status | Add `title`/`artist_name` (additive) |
| `AudioController` prefetch props | `audio_controller.h:115` | `prefetchActive`, title, ready/total bytes, ready | Source of prefetch label/background row | No change except connect telemetry |
| Album cache | `library/album_cache.go`, `app/prefetch.go` | Durable jobs; `cache.album.updated`; `cache.album.status/cancel`; Settings summary | Popover Background section; cancel | Add `artist_name`/`album_title` to event |
| Offline manager | `library/offline.go` | `PinTracks` synchronous per scope; byte progress on HTTP path; per-track events; no aggregate/cancel | Backbone of D1 | Add scope snapshot, source override, cancel, idempotency |
| `offline.progress` | `offline.go:1065` | Struct with per-track fields, no `scope_key`/phase/percent/error code | UI progress | Additive fields; app enriches text |
| `offline.pin` handler | `app/discovery.go:236` | Expands album/liked/playlist from catalog/store; calls `PinTracks`; emits `offline.updated` at the end | Fix adapter + source/cancel | Edit |
| Offline adapter | `app/discovery.go:23` | `incExt := false`; accepts candidates with `Tier <= TierPublicGroup` only | Must resolve Tier 1–4 | Edit |
| `AlbumView` offline UI | `AlbumView.qml:345` | Button label only; no progress | Progress component | Edit |
| `TrackRow` | `TrackRow.qml` | `isPlaying` unused; partial inline Menu; pinned badge | Indicator, download badge, shared menu | Edit |
| PlayerBar | `PlayerBar.qml:208,453` | Spinner for `resolving || buffering`; no transfer UI | `isBuffering`, buffer text, Transfers button/popover | Edit |
| SourcesPanel | `SourcesPanel.qml:23` | Capability gating for external streams; no transfer text | Current-stream buffer/speed, source menu | Edit |
| Tooltips | 41 references in 8 files | Ad-hoc attached `ToolTip` | Migration | Edit |

---

## 3. Diagnosis — where offline feedback is actually lost

**Primary hypothesis (event drop between `OfflinePinManager` and `CoreBridge`): DISPROVEN.**
The forwarding path is present and synchronous, with no filter:

```
Library.PinTracks
  → m.emitProgress("offline.progress", ev)          offline.go:1065
  → router closure func(...) { r.Emit(...) }        router.go:685-687
  → Router.Emit (marshal; started check)             router.go:884-917
  → capi emitter func(...)                           go/capi/bridge.go:69-83
  → CoreBridge::onGoEventCallback (copy to QString)  core_bridge.cpp:318-335
  → queued handleCoreEvent → emit coreEvent          core_bridge.cpp:375-399
  → Main.qml Connections.onCoreEvent                 Main.qml:711-714
```

`Router.Emit` drops only when the router is stopped or the emitter is nil (not the case during a
user download). `OfflinePinManager.emitProgress` returns only when `m.emit == nil` (not the
case; the router supplies it). The library test already sees `>=2` events
(`offline_test.go:120`). **The missing router-level test is a test gap, not a code drop.**

**Root cause A (functional): `offline.pin` never considers Tier 4.**
`resolverOfflineAdapter.ResolveOfflineSource` hard-codes `incExt := false`
(`discovery.go:27`) and rejects everything above Tier 3 with
`c.Tier <= resolvers.TierPublicGroup` (`discovery.go:42`). For an album that exists only as an
external HTTP addon / Debrid / public torrent, every track returns
`no PeerPolis Tier 1-3 source found`; `PinTracks` records `error`, and the QML never inspects the
failed `offline.pin` response. The button appears to do nothing. This is exactly the gap M11
itself recorded in its D1 "rejected" note (`docs/plans/ui-milestone-11.md`).

**Root cause B (feedback): the event is consumed as a cache-invalidation signal, not as
progress.**
`Main.qml:711` maps every `offline.progress` to `refreshOfflineAndNetworkState()`
(`Main.qml:101-105`), which issues a full `offline.list` plus `network.state.get`. No view reads
the payload; `AlbumView` has only `isAlbumPinned` / `pinnedScopes`
(`AlbumView.qml:73`) and a label (`AlbumView.qml:345`). The UI therefore shows a static button
until the *entire synchronous* `offline.pin` call returns; per-track progress and error details
are discarded at presentation time.

**Root cause C (model): there is no aggregate, per-track state, failure surface, cancel or
retry.** `OfflineProgressEvent` is per-track and lacks `scope_key`, phase, percent, failure code
and a compact track list. There is no `offline.cancel`; `cache.album.cancel` targets the
M11 background cache, not a user pin. Concurrent double-clicks start two `PinTracks` calls
(no per-scope guard). The daemon `DownloadContent` path emits only start/finish, no byte
progress, and the failed call's `error` is never shown because `Main.qml` handles only a handful
of request IDs.

**Root cause D (state semantics): a partially pinned album is reported as fully pinned.**
`OfflinePinStore.PinnedLookupMaps` adds `album:<mbid>` to `pinned_scopes` as soon as **one**
track row is pinned (`offline.go:400-445`), and `IsScopePinned` sets `IsPinned =
PinnedCount > 0` (`offline.go:367-396`). Therefore a failed or canceled album with only one
successful track makes `AlbumView.isAlbumPinned` true (`AlbumView.qml:73`), the button changes to
"Pinned Offline ✓", and the next click unpins the whole scope. This must be fixed together with
the progress UI: a scope is fully pinned only when it has at least one row and **every** row is
`pinned` with a non-empty `local_path`.

**Failing tests that prove the fix (red before implementation, green after):**

1. `go/internal/app/m12_commands_test.go::TestOfflinePinAlbumUsesTier4CandidateAndEmitsScopeProgress`
   — a hermetic router fixture whose only candidate for a track is Tier 4. Currently the adapter
   returns `no source`; after the fix `pinned_count == 1` and the emitter saw
   `offline.progress` with `scope_key`, `scope_state:"done"`, `percent:100`, `tracks[]`.
2. `ui/tests/test_m12_ui.cpp::albumOfflineDownloadShowsImmediateProgressAndFailure` — load
   `AlbumView`, click `albumPinButton`, assert `albumOfflineProgress` appears immediately with
   `"Starting download…"`, then feed `offline.progress` and assert `"0/2 • 0%"`/`"2/2 • 100%"`;
   feed an `offline.pin` failure and assert `"Download failed"` and `albumOfflineRetryButton`;
   currently the object does not exist.
3. `go/internal/library/offline_test.go::TestPinnedScopesRequireEveryTrack` — create the album
   scope with two rows (one `pinned`, one `pending`/`error`, as `PinTracks` now does at job
   start); `PinnedLookupMaps` must **not** return `album:<id>` and `IsScopePinned.IsPinned` must
   be false. Today both are true, which is the partial-album bug.

The following test must be **green before and after** and is the explicit regression pin for the
disproven hypothesis: `TestRouterForwardsOfflineProgressToEmitter` (router emitter receives
`offline.progress` during a pin). Do not delete it because "the event path already works".

---

## 4. Decisions D1–D10

### Decision table (locked)

| ID | Decision | Chosen | Rejected alternative | Why |
| --- | --- | --- | --- | --- |
| D1 | Album/track offline feedback | Go scope snapshot + optimistic QML state + Tier 1–4 resolution + retry/cancel with no schema change | Keep the boolean and poll `offline.list`; add a `canceled` DB status via migration | Fixes the real Tier-4 failure, the partial-album false-pinned bug and gives bounded, typed progress without a migration; cancel keeps the scope's unfinished rows as retryable errors |
| D2 | Buffering source of truth | Go aggregates/formatst; C++ only observes media readiness and selects a matched stream row | Compute/format everything in C++; or put it all in QML | Honors Go-first, keeps C++ thin, and still works when the daemon lacks `transfers` |
| D3 | Transfers popover | `transfers.summary` snapshot + `transfers.updated` events, one merged list, no cancel for daemon rows | Poll `debrid.transfers` from QML; add a `transfers.cancel` command | No daemon cancel RPC exists; polling duplicates Go and hides offline downloads |
| D4 | Now-playing indicator | One `NowPlayingIndicator` + one C++ `isCurrentTrack` predicate; current track only, never prefetch | Per-view JS predicates; per-view components | Prevents drift between views and per-row signal storms; one source of truth |
| D5 | Context menus | One declarative `ContextMenuHelper`; track row owns its menu; right-click + `...` + long-press; Go clipboard commands | Extend each existing inline `Menu`; build clipboard strings in QML | Consistency, testability, and secret-safe clipboard construction |
| D6 | Tooltips | One `HoverToolTip` wrapper (500 ms, 320 px, shortcut slot, hover-only) | Keep ad-hoc `ToolTip`; always-visible hints | Prevents touch obstruction and copy drift; easy to test |
| D7 | Toast service | QML singleton `ToastService` + one `ToastHost` popup, max 3, dedupe key | C++ toast queue; rely on per-view `statusMessage` only | Presentation-only state, no ABI growth; coexists with inline form banners |
| D8 | M11 prefetch/cache coupling | Show as Background, distinct origin, only auto-cache cancellable | Hide them; treat them as user downloads | Truthful telemetry; prefetch/cache are not downloads |
| D9 | Party listening state | Suppress buffering UI during drift correction and 1 s after a party seek; show party state only; never host transfer data | Show local buffering during resync; surface host transfers | Drift is not buffering; host transfer data does not exist in `party.state` |
| D10 | Testability | Injectable clock/interval, interface-based telemetry sources, stub bridge/controller, fixed objectNames | Sleep-based timing; real daemon/network | Deterministic, hermetic, race-safe |

### D1 — Album/track offline download feedback

**Chosen:**

**Progress model.** Add an additive `offline.progress` payload enriched by the app layer. It is
both a per-track event and a compact scope snapshot; one event type is enough.

```json
{
  "scope_key": "album:RG-MBID",
  "scope_type": "album",
  "scope_id": "RG-MBID",
  "scope_state": "starting|resolving|downloading|finalizing|done|partial|error|canceled",
  "phase": "queued|resolving|downloading|finalizing|pinned|failed|canceled|skipped_pinned",
  "status": "pending|downloading|pinned|error|canceled",
  "pin_id": "...",
  "track_key": "REC-MBID",
  "title": "One More Time",
  "percent": 38,
  "track_percent": 62,
  "completed_tracks": 4,
  "failed_tracks": 0,
  "canceled_tracks": 0,
  "total_tracks": 12,
  "bytes_done": 12800000,
  "bytes_total": 42000000,
  "progress_text": "4/12 • 38%",
  "track_progress_text": "62%",
  "speed_text": "2.4 MiB/s",
  "error_code": "",
  "error_text": "",
  "tracks": [
    {"index": 0, "track_key": "REC-MBID", "title": "One More Time",
     "phase": "pinned", "status": "pinned", "percent": 100,
     "error_code": "", "error_text": ""}
  ]
}
```

- The `tracks[]` array is ordered as the request; `index` is stable and is used by the album
  delegate to pass state to `TrackRow` without recomputing identities. Liked/playlist views
  match `tracks[]` by `track_key`, because their model order can change between requests.
- `percent` is scope progress where each track has equal weight, with the active track's byte
  fraction as its sub-weight: `(completed + activeFraction) / total * 100`, clamped 0–100.
  Failure/cancel contribute 0. Unknown byte totals fall back to count-only progress; never
  fabricate bytes.
- `speed_text` is an EWMA (α=0.4) of `bytes_done` deltas over a 2 s window; empty when no sample
  for 2 s. Formatting is in Go (`formatSpeedIEC`): `0 B/s`, `N B/s`, `N.N KiB/s`, `N.N MiB/s`,
  `N.N GiB/s`.
- `scope_state` is `done` only when every requested track is `pinned` or `skipped_pinned`;
  `partial` when ≥1 pinned and ≥1 failed/canceled; `error` when none pinned and ≥1 failed;
  `canceled` when user cancel was the terminal cause.
- `offline.updated` (final) gains `scope_key`, `action:"pin|unpin|cancel"`, `canceled`, and a
  Go-formatted `message` for the toast.

**Event cadence.** State/phase/track-count changes emit immediately. Byte-only progress is
coalesced per scope to at most 2 Hz (500 ms). `tracks[]` is at most ~30 entries for a normal
album; no unbounded event stream. This replaces the current `offline.list` per event.
After the upfront row creation, emit **one** scope snapshot with all tracks `queued` (or
`skipped_pinned` when the file already exists), not one event per pre-created row. Subsequent
events carry the full compact `tracks[]` array (≤30 rows, 2 Hz cap), so CoreBridge can replace
the scope entry atomically and QML never has to merge partial track arrays.

**Immediate optimistic state.** `Main.pinOffline` writes a local `offlineStarting[scopeKey] =
{scope_state:"starting", total_tracks:N}` before invoking the command and shows a generic
"Download started." toast (QML does not format counts). `AlbumView`/`LibraryView` bind
`starting || coreBridge.offlineScopes[scopeKey]`; the button is disabled while
`starting` or `scope_state ∈ {starting,resolving,downloading,finalizing}`. First `offline.progress`
removes the optimistic entry and supplies the Go-formatted `0/N • 0%` text. This gives feedback
within one interaction even though the command itself is synchronous.

`Main.qml` tracks the `offline.pin`/`offline.cancel` request IDs in a map keyed by scope and
handles them **before** its generic `if (!ok) return` branch: an `already_running` success is a
silent no-op, a canceled result shows "Download canceled", and a real failure writes
`offlineErrorText`/shows the toast. This is the exact place where the current UI silently drops
the failed `offline.pin` response.
`offline.unpin` gets the same treatment (a `pin_busy`/permission failure shows a toast instead
of being swallowed by the generic early return).

**Tier 1–4 resolution.** Replace the adapter's hard-coded `incExt=false` with `incExt=true`
(user-initiated download; the resolver still enforces offline/metered policy). Resolution order:
accept the best Tier 1–3 candidate with a stream URL first; otherwise open the best Tier 4
candidate via the existing `OpenBestCandidate` path (Debrid handoff or public swarm), which
yields the loopback `stream_url` and keeps `peerpolisd` seeding. **Every Tier 4 candidate is
opened through `peerpolisd`; no Tier 4 `stream_url` is ever downloaded directly, even if a
provider supplied one.** The manager still supports `file://`, local paths and the daemon
`DownloadContent` fallback for group/infohash sources.

Exact Tier 4 rule: `Tier == TierExternal` always goes through `OpenBestCandidate`; the result
must be a loopback `stream_url` or the pin fails with `tier4_unavailable`/`debrid_unavailable`.
This prevents a torrent candidate from bypassing `peerpolisd`'s reciprocal seeding and avoids
direct provider URLs in the download path. Tier 1–3 candidates must carry a loopback HTTP(S)
or `file://` URL; anything else is rejected as `unsafe_url`.

Resolution and download remain **sequential per scope** (one track at a time), preserving the
existing M11 rate-limit/etiquette behavior; M12 does not fan out provider queries for an album.
The resolver's effective network policy still gates external queries, so offline/metered rules
win over `incExt=true` and yield `offline_mode`/policy failures per track.

The daemon `DownloadContent` fallback (group/infohash only, no stream URL) and the local
`file://` copy path cannot report bytes: `DownloadContent` is a blocking unary call, and
`copyFileAtomic` has no progress callback; M12 does not add a polling RPC. For those paths the
active track has `percent:-1`, `track_progress_text:"…"`, empty `speed_text`, and the scope
progress is count-based (`4/12`); the UI renders an indeterminate bar, not fake bytes. This is
visible feedback, not a silent download. A future core `WatchTransfers`-backed download job or
an `io.Copy` progress loop could improve it, but that is out of scope.

**Source-specific downloads use a server-side candidate cache, never a QML-supplied URL.**
`stream.resolve` already returns candidates with `candidate_id`; the router caches each resolved
candidate for 10 minutes in a bounded (128-entry) in-memory map keyed by `candidate_id`, together
with the canonical track key and expiry. `offline.pin` tracks gain an optional
`"candidate_id": "..."` (not a candidate object). The handler:

1. looks up the ID; missing/expired → command error `candidate_expired` ("Source selection
   expired. Refresh sources and try again.");
2. rejects the ID if the cached track key does not match the requested track
   (`candidate_mismatch`);
3. opens the cached candidate once (`OpenCandidate`, one attempt; Tier 4 uses the exact rule
   above) and passes the resulting `OfflineResolvedSource` to the manager via a new
   `PinTracksWithResolved`/`PinItems` path;
4. validates the final download URL as `file://` or loopback HTTP(S); any other URL is
   `unsafe_url`.

This backs "Download Offline from This Source" without QML ever supplying a URL, and without
putting candidate URLs in `MusicCoreCall` request logs. The cache is cleared in `Router.Stop`.

**Failure taxonomy** (Go classifies; QML only renders `error_text`):

| Code | Trigger | User copy | Retry |
| --- | --- | --- | --- |
| `no_source` | no candidate | "No downloadable source found." | yes, later |
| `tier4_unavailable` | external candidate but daemon lacks `external_streams` | "This peerpolisd build cannot stream external sources." | disabled until upgrade |
| `debrid_unavailable` | debrid delivery/open failed | "Debrid source is unavailable. Check Addons." | yes |
| `candidate_expired` | source-menu `candidate_id` no longer cached | "Source selection expired. Refresh sources and try again." | after refresh |
| `candidate_mismatch` | cached candidate belongs to another track | "This source does not match the selected track." | after refresh |
| `unsafe_url` | resolved source is not `file://`/loopback | "This source is not a local peerpolisd stream." | refresh/other source |
| `offline_mode` | resolver/network policy offline | "Offline mode is on. Turn it off to download." | after toggle |
| `daemon_offline` | `peerpolisd` not connected | "peerpolisd is not connected." | yes |
| `network` | `*url.Error`, timeout, non-2xx | "Network error while downloading." | yes |
| `permission` | `os.IsPermission`/mkdir/write failed | "Cannot write to the offline music folder." | after fixing path |
| `canceled` | user cancel | "Download canceled." | via full re-pin |
| `unknown` | anything else | "Download failed." | yes |

Never render the raw error: `*url.Error` embeds signed URLs, and daemon errors may contain paths.
Tests feed secrets into each branch and scan every emitted string. The legacy `error` field is
also replaced with the sanitized `error_text` before `Router.Emit`; raw resolver/daemon errors
never leave the Go process.

The `offline.pin` command's failure response is also sanitized: the handler maps resolver/open
errors to `{code, message}` and never returns `err.Error()` across the ABI. `Main.qml` displays
the returned `message`/code, not a raw `callCompleted` error string, for this command.

The same rule applies to SQLite: `offline_pins.last_error` stores only the **sanitized code/text**
(for example `canceled`, `network`, `no_source`), never `matErr.Error()` from a resolver, HTTP or
daemon call. The raw error is discarded or written only to Debug Mode through
`debuglog.SanitizeText`; it is never persisted, emitted, or copied. This is a change to the
existing `UpdatePinState(..., matErr.Error(), "")` call sites in `PinTracks`.
The `offline.list` handler also sanitizes every `last_error` it projects, so rows written by an
older M11 build cannot surface a raw URL/path through QML.

**Retry.** "Retry Failed (N)" re-sends the full original scope track list. Already-pinned tracks
take the existing `FindPinnedTrack` fast path (`skipped_pinned`, no network); only failed tracks
resolve. This keeps `total_tracks` truthful and needs no new retry command. If all tracks are
pinned the result is `done` immediately.

**Cancel.** New client-side router command `offline.cancel` (not a daemon RPC), payload
`{scope_type, scope_id}`. `OfflinePinManager` keeps a per-scope `context.CancelFunc` map (not one
global busy flag) so different scopes can download concurrently but a second call for the same
scope returns `already_running`. Cancel:

- cancels the HTTP/context read (temp file cleaned by the existing `cleanup()`),
- removes `.staging/<pin>` for the daemon path,
- marks every `pending`/`downloading` row for that scope as `error` with
  `last_error="canceled"` (new `MarkScopeCanceled` store method), leaving already-pinned rows and
  files untouched. The rows are **kept**, not deleted: they preserve the scope's expected total so
  a partial/canceled scope can never be mistaken for fully pinned, and Retry can reset them,
- emits a final `offline.progress` with `scope_state:"canceled"`, `canceled_tracks:N`,
  `status:"canceled"`, and the Go-formatted message "Download canceled: 4 tracks kept offline.",
- returns `{canceled:true, scope_key, stats, message}`; if there was no active job and no
  unfinished row it returns `{canceled:false, reason:"not_running"}` and the UI does not show an
  error.

If the scope has orphan `pending`/`downloading` rows after a restart (no active job), the handler
still calls `MarkScopeCanceled` and returns `canceled:true` if it changed rows; this lets the
popover clean up an interrupted download instead of offering a dead Cancel button. In that
orphan case the handler emits a synthetic final `offline.progress` with the same scope key,
`scope_state:"canceled"`, `canceled_tracks` and `tracks: []` (there is no live job); CoreBridge
merges the terminal state without inventing per-track progress.

For an **active** job the manager owns the row marking after its `ctx` cancellation; the handler
must not call `MarkScopeCanceled` a second time. This prevents a cancel racing a new pin for the
same scope and marking the new job's pre-created rows canceled.

No SQLite migration is added: `canceled` is an event-only status; the DB row status stays
`error` and the canceled distinction is carried by `last_error="canceled"` plus the event. Retry
re-pins the full scope, which upserts the error rows back to `pending` and re-downloads only the
tracks that are not pinned. `offline.list` consumers that show canceled state map
`last_error=="canceled"` to "Canceled"; `error_count` still counts those rows, and the UI labels
them as canceled rather than a network/source failure.

For a scope-agnostic track unpin, `offline.updated` still carries
`scope_key:"track:<track_key>"` (derived by the handler) so CoreBridge can drop that progress
entry even though the request had no scope fields.

The daemon `DownloadContent` fallback has no abort RPC. Canceling it stops the client wait,
removes staging, and marks the row canceled; the daemon's own copy may finish until its TTL. The
UI copy must not promise that peerpolisd stopped the transfer.

**Scope completion semantics (fix for Root cause D).** `OfflinePinStore.PinnedLookupMaps` must
group by `(scope_type, scope_id)` and emit the scope key only when every row in the group is
`pinned` with a non-empty `local_path`. `IsScopePinned` must set
`IsPinned = TotalCount > 0 && PinnedCount == TotalCount`. `PinTracks` must pre-create all
requested track rows as `pending` before starting downloads so a cancel or early failure leaves
the expected total intact. Pre-creation uses `INSERT ... ON CONFLICT DO NOTHING` (a new
`EnsurePin` method returning the current row): it must never reset an existing `pinned` row to
`pending`, never clear its `local_path`/`size_bytes`, and never lose a completed track on retry.
Existing `error`/`canceled`
rows are reset to `pending` only when their turn starts. Duplicate recordings inside one scope
coalesce on the existing `(scope_type, scope_id, track_key)` unique key; progress counts unique
pins, not duplicate list entries.

`offline.list` gains a global `pinned_scope_tracks` map (`"album:<id>" -> [track_key, recording_mbid,...]`,
`"playlist:<id>" -> [...]`, `"liked:liked" -> [...]`) built from the same rows as
`PinnedLookupMaps` (not from the request-filtered `pins` array). This is the key correction for
scope buttons: checking the global
`pinnedTrackKeys` is wrong because a track pinned individually, in a playlist, or via liked
songs would make an album look fully album-pinned, and "Remove Offline" on the album scope
would then delete nothing while the button stays "Pinned".

`AlbumView.isAlbumPinned` requires `pinned_scope_tracks["album:"+albumMbid]` to contain every
current `tracksList()` track key and the tracklist to be non-empty. LibraryView's **Liked
Songs** and **playlist** buttons apply the same rule to their current models. `pinnedScopes`
remains a "recorded set fully pinned" signal for any surface that needs it, but Library
saved-album cards use `pinned_scope_tracks` only to show a non-committal "Offline" badge; they
must not claim "all tracks". AlbumView is the authoritative all-current-tracks check. An empty
model is never "fully pinned".

`Remove Offline` on an album removes only the album-scope rows. Individually pinned tracks
(track scope) and pins from liked/playlist scopes are not deleted; their row badges stay. The
album button then correctly shows "Download for Offline" and re-pinning fast-paths the tracks
that are still pinned elsewhere.

`Remove Offline` on a **track row** is scope-agnostic: it calls `offline.unpin {track_key}` with
no scope_type, deleting the track's rows in album/liked/playlist/track scopes. Without this, a
track pinned via an album would show a Remove action that deletes nothing and leaves the badge
lit. Album removal remains album-scope-only; the two operations are intentionally different.
Every `TrackRow` call site (Album/Artist/Search/Library/Channels/Queue) must therefore forward
the unpin with empty `scope_type`/`scope_id` and the canonical `track_key`.

Library's saved-album cards have no tracklist, so they cannot prove full-album completeness.
Their badge changes from "Offline ✓" to **"Offline"** when
`pinned_scope_tracks["album:"+id]` is non-empty, with the tooltip "Some tracks are available
offline; open the album to see full status." This removes the false checkmark without adding an
album-tracklist fetch to every card. The "Offline Only" filter uses the same non-empty map
condition, not `pinnedScopes`.

**Idempotency / already pinned / already local.**

- Per-scope active map rejects a second concurrent `offline.pin` with
  `{ok:true, already_running:true}` (no error toast, no second download).
- At most **2** user scopes may be active at once (album + track, or two tracks). A third
  returns `{ok:false,code:"busy"}` with "Another download is already running." This leaves
  C-ABI worker slots for `offline.cancel` and normal playback calls; album auto-cache already
  yields to user pins (`Busy()`).
- Already-pinned tracks use the fast path and count as `skipped_pinned`; no network.
- A track that exists as a local `file://` share is copied into `OfflineDir` (that is the point
  of an offline copy); a file already inside `OfflineDir` is reused.
- Canceling and retrying is safe: unfinished rows are `error`/`canceled`; completed rows are
  reused; retry resets only the unfinished rows.
- `offline.unpin` while **that same scope** is active is refused by the manager (`pin_busy`).
  A scope-agnostic track unpin is refused if any active scope contains that track (in flight or
  queued), because deleting a row would corrupt the active job's expected total.
  Unpinning an unrelated scope/track is allowed. The UI disables "Remove Offline" for an active
  scope/track.

**Rejected:** (a) keeping the boolean and polling `offline.list` per event — heavy, still has no
per-track state, and hides failures; (b) persisting a `canceled` status through a migration —
adds schema churn for a distinction `last_error` already carries; (c) an async `offline.pin`
with a job id — a bigger contract change than M12 needs and it breaks the M7 synchronous
response tests; (d) reusing `cache.album.cancel` — it targets the background album-cache job and
would conflate D8.

### D2 — Buffering telemetry source of truth

**Chosen:** Go computes the authoritative transfer snapshot and all text; C++ observes media
readiness only and selects the stream row that matches the currently playing candidate.

**Go (`TransferTelemetryHub`, `go/internal/app/transfer_telemetry.go`).**

- Maintains the merged snapshot from `TransferWatcher.Snapshot()`, `OfflinePinManager` progress,
  `PrefetchManager.Status(0)`, and `AlbumCacheManager.Status("")` (cached from events; queried on
  demand for `transfers.summary`). On a summary request after restart/reconnect, it also reads
  `offlineStore.ListPins("", "", "downloading")` (and `pending` rows) and labels them
  "Queued"/"Stalled" because the in-memory progress map is empty; this keeps the popover honest
  about interrupted downloads without inventing progress.
- Emits `transfers.updated` at most every 500 ms, always immediately on a state change. Payload
  (both event and `transfers.summary` response):
- Rows are capped at 50 (user downloads first, then newest stream/background); the cap prevents a
  pathological transfer list from dominating the 2 Hz snapshot and the popover.

```json
{
  "probed": true,
  "daemon_connected": true,
  "transfers_supported": true,
  "debrid_supported": true,
  "active_downloads_count": 1,
  "background_count": 1,
  "updated_at_ms": 1760000000000,
  "rows": [
    {
      "row_id": "stream:transfer-123",
      "kind": "stream",
      "origin": "stream",
      "title": "One More Time",
      "subtitle": "Daft Punk",
      "state": "buffering",
      "state_text": "Buffering",
      "progress_percent": 64,
      "progress_text": "64%",
      "buffer_detail_text": "Buffering 64% • 2.4 MiB/s",
      "speed_text": "2.4 MiB/s",
      "bytes_text": "12.3 MiB / 80.0 MiB",
      "eta_text": "28s",
      "cancellable": false,
      "cancel_command": "",
      "badge": "Stream",
      "transfer_id": "transfer-123",
      "pieces_root": "abc...",
      "info_hash": "def...",
      "error_text": ""
    }
  ]
}
```

- `stream` rows use `buffer_ready_bytes/total_bytes` for `progress_percent` (not
  `bytes_downloaded`) and `download_bps` (EWMA) for `speed_text`.
- `offline` rows use the scope progress; `background` rows use prefetch/auto-cache. See D8.
- Row title precedence: matching prefetch title → offline scope title → `filepath.Base(file_path)`
  → "Transfer". The full `file_path` is never displayed.
- All row `error_text` values pass the Go sanitizer; `cache.album.updated.last_error` and
  prefetch errors are never copied verbatim into the popover. A row with an unsanitizable error
  shows "Background task failed."
- `active_downloads_count` counts **user-initiated offline scopes** in
  `starting/resolving/downloading/finalizing`; it excludes prefetch, auto-cache and stream
  buffering.
- `buffer_detail_text` is emitted on each stream row exactly as the UI should show it:
  `"Buffering 64% • 2.4 MiB/s"`, `"Buffering 64%"`, or `"Buffering…"` when bytes are unknown.
  Go owns this formatting.
- If `transfers` is unsupported, `transfers_supported:false`, the canonical
  `FeatureDisabledMessage("transfers")` is included, and rows contain offline downloads only.

**C++ (`AudioController`).** C++ never computes percentages or speed text.

- `AudioBackend` gains `void bufferProgressChanged(qreal fraction)` (0.0–1.0, `-1` unknown).
  - `QtMultimediaBackend` connects `QMediaPlayer::bufferProgressChanged(float)` (Qt ≥ 6.5) and
    emits the fraction; `mediaStatusChanged` continues to emit `bufferingChanged`.
  - `MpvBackend` observes `cache-buffering-state` (MPV_FORMAT_INT64, 0–100) and emits
    `fraction = value/100.0`; `paused-for-cache` continues to emit `bufferingChanged`.
- `AudioController` matches the current stream row by `pieces_root` (preferred; an exact match
  wins even if the row is a just-promoted prefetch). If `pieces_root` is empty (common for
  Tier 4), it matches `info_hash` **and** `file_index` and excludes `origin:"prefetch"` rows;
  matching by `info_hash` alone is wrong for a multi-file torrent whose next-track prefetch
  shares the hash but has a different file index. If the file index is unknown on either side,
  the row is not used for `bufferPercent`/speed (backend media readiness only). It stores the
  Go-produced text, never reformats it.
- `AudioController::applyCandidateMetadata` stores `file_index` alongside `pieces_root`/
  `info_hash`; both are cleared on `currentStreamChanged`/stop. Comparisons are trimmed and
  case-insensitive; the daemon emits lowercase.
- `bufferPercent` semantics:

| Playback source | `bufferPercent` | `isBuffering` | `bufferStatusText` |
| --- | --- | --- | --- |
| Local file / pinned offline file (`file:`) | `100` | `false` | empty |
| Network stream, matched transfer with `total_bytes > 0` | clamped `buffer_ready_bytes/total_bytes*100` | backend `buffering` (unless party guard) | Go row text when buffering |
| Network stream, matched transfer with `total_bytes == 0` | `-1` | backend `buffering` | `"Buffering…"` |
| Network stream, no transfer row (daemon lacks `transfers`) | backend fraction × 100, else `-1` | backend `buffering` | `"Buffering…"` |
| Not playing / stopped | `100` | `false` | empty |

- `isBuffering` is the raw backend buffering state, suppressed when the source is local or
  `partySyncInProgress` / within the party-seek guard (D9). Do not set it from transfer state;
  a slow background download must not animate the play button.
- `downloadSpeedText` is the matched stream row's `speed_text`; empty when not buffering or when
  the daemon cannot report it.
- `activeDownloadsCount` is the snapshot's count; works without `transfers`.
- Smoothing/windowing: Go EWMA over 2 s; C++ media fraction is coalesced to at most 4 Hz by a
  `QTimer`/`m_lastBufferEmit` guard so QMediaPlayer's signal rate cannot repaint PlayerBar.
- Refresh cadence: Go 500 ms max; C++ 250 ms max; PlayerBar text at most 2 Hz.

**Exact `AudioController` surface:**

```cpp
Q_PROPERTY(bool isBuffering READ isBuffering NOTIFY bufferingChanged)
Q_PROPERTY(int bufferPercent READ bufferPercent NOTIFY bufferingChanged)
Q_PROPERTY(QString bufferStatusText READ bufferStatusText NOTIFY transferTelemetryChanged)
Q_PROPERTY(QString downloadSpeedText READ downloadSpeedText NOTIFY transferTelemetryChanged)
Q_PROPERTY(int activeDownloadsCount READ activeDownloadsCount NOTIFY transferTelemetryChanged)
Q_PROPERTY(QString currentTrackKey READ currentTrackKey NOTIFY currentTrackChanged)
// Existing bool buffering kept as a read-only alias; QML migrates to isBuffering.
Q_PROPERTY(bool buffering READ buffering NOTIFY bufferingChanged)

Q_INVOKABLE void applyTransferTelemetry(const QVariantMap& snapshot); // used by CoreBridge + tests
Q_INVOKABLE bool isCurrentTrack(const QString& trackKey, const QString& recordingMbid,
                                const QString& artistName, const QString& title) const;
signals:
    void bufferingChanged();
    void transferTelemetryChanged();
```

**Rejected:** computing the percentage in QML from raw bytes (violates Go-first and duplicates
the EWMA); making C++ the source of truth (cannot see `TransferStatus` without a C++ gRPC
client, which is forbidden); using `bytes_downloaded` for stream buffering (misleading for
range-request playback).

### D3 — Transfers/Downloads popover

**Chosen:** a single `TransferStatusPopover.qml` owned by `PlayerBar`, fed by a new Go command
`transfers.summary` and the `transfers.updated` event. It never polls `debrid.transfers`.

**Data source and lifecycle.**

- On core connection (and once when `PlayerBar` first loads) the client calls
  `transfers.summary` so the PlayerBar badge is correct before any push event; `AudioController`
  issues it from `syncFromCore` and `CoreBridge::handleCallResult` applies it. Duplicate
  startup calls are harmless (same snapshot, no side effects).
- Re-request `transfers.summary` when the daemon capability probe changes from unprobed to
  probed (the `daemon.status` event), so a summary requested before probing is not stuck on the
  "unsupported" fallback.
- On open: `coreBridge.callAsyncParams("transfers.summary", {})`; the response is applied to
  `CoreBridge.transferTelemetry` (same shape as the event) and emitted as
  `transfersUpdated(QVariantMap)`.
- While open: bind to `coreBridge.transferTelemetry`; no timer, no QML polling.
- While closed: `CoreBridge` still applies events so the PlayerBar badge and reopening are
  instant. The popover holds no second copy.
- `transfers.summary` may perform one existing `GetTransferStatus{}` if the watcher is inactive
  and the daemon supports `transfers`; otherwise it reads the in-memory snapshot. No new RPC.
- Staleness: a stream row with `state` active and `updated_at_ms` older than 30 s gets
  `state:"stalled"`/`state_text:"No update for 30 s"`; it stays visible until `ENDED` or a
  resync. If `daemon_connected=false`, stream rows are cleared and the header shows "peerpolisd
  is offline. Local downloads continue."
- `ENDED` rows are removed immediately; terminal offline rows stay 5 s then disappear (Go
  tombstone), so the list does not flicker on completion.
- Empty state: "No active downloads or transfers." with "Album and track downloads will appear
  here." No fake spinner.

**Merge rules.**

- `offline:<scope_type>:<scope_id>` — one row per user download scope (album/playlist/liked/
  track), subtitle "4/12 tracks • 2.4 MiB/s", badge "Offline".
- `stream:<transfer_id>` — daemon rows. If a prefetch entry has the same `transfer_id`, merge it
  into one row with `origin:"prefetch"`, badge "Next track", and keep the stream row's bytes.
- `cache:<album_key>` — auto-cache jobs, badge "Auto-cache".
- `prefetch:<token>` — only when no transfer id yet (`state:"resolving"`), badge "Next track".
- A transfer that matches neither prefetch nor an offline scope is a plain `stream` row.
- Rows are sorted: user downloads first, then streams, then background; within a group newest
  update first.

**Cancellation.**

- Offline row: Cancel emits `cancelOfflineRequested(scopeKey)`; `PlayerBar`/`Main` calls
  `offline.cancel` (D1), disabled while `cancel_in_flight`.
- Auto-cache row: Cancel emits `cancelAlbumCacheRequested(albumKey)`; the owner calls
  `cache.album.cancel`.
- Prefetch row: no cancel (no user-owned job; canceling it could break the next gapless
  transition; no new command).
- Stream row: no cancel. Tooltip/disabled reason: "Managed by peerpolisd; cancellation is not
  supported by this daemon." There is no `transfers.cancel` command.

**Anchor.** `PlayerBar` right cluster gains a `transfersButton` (full layout) and a compact
`transfersButton` in the mini row; `TransferStatusPopover` anchors above the button, opens on
click, closes on Escape/outside click. Object names are in §8.

**Rejected:** polling `debrid.transfers` from QML on a timer (chatty, duplicates Go, misses
offline rows); adding a daemon `CancelTransfer` call (does not exist); a separate
download-manager page (scope fence).

### D4 — Now-playing indicator architecture

**Chosen:** one presentational `NowPlayingIndicator.qml` plus one canonical predicate
`AudioController.isCurrentTrack(trackKey, recordingMbid, artistName, title)`. Views pass their
row's identity to `TrackRow.isCurrent`; no view implements its own comparison.

**Canonical predicate (single implementation in C++):**

```
if currentTrack is empty: false
if trackKey != "" && currentTrack.track_key == trackKey: true
if recordingMbid != "" && currentTrack.recording_mbid == recordingMbid: true
if both artist and title are non-empty:
    casefold(trim(artist)) == casefold(current.artist_name) &&
    casefold(trim(title)) == casefold(current.title)
else false
```

This is presentation identity, not download/transfer business logic; it lives in one C++ method
so eight views cannot drift. `currentTrackKey` exposes the same canonical key for the QueuePanel
and tests. Go's `CanonicalTrackKey` remains the library identity; the fallback rule is identical.

- **Prefetched-but-not-playing:** never highlighted. `prefetchActive`/`prefetchTrackTitle` are a
  separate Background state (D8). Only `currentTrack` lights a row.
- **Paused:** `isCurrent` remains true; `isCurrentPaused = !audioController.playing` freezes the
  bars at low height (no animation). Stopped with a current track keeps the row highlighted
  dimmed; cleared current track removes it.
- **Queue position:** the active track is not an "Up Next" row (it is moved out on advance), so
  identity is sufficient; do not add a second queue-index property. If the same recording appears
  twice in a browsing list, both copies show the indicator; this is accepted and tested.
- **Party:** indicator follows `audioController.currentTrack` (which is the host's active track
  after `applyPartyTrack`); paused state follows `partyState.is_playing`. Drift correction does
  not change the indicator.

**Visual treatment.**

- Replace the track-number cell with `NowPlayingIndicator` (three 2–3 px accent bars, staggered
  height animation) when `isCurrent`; keep the existing row tint `Theme.tintColor(accent, 0.08)`
  and accent title.
- For `showCover: true` rows the indicator overlays the thumbnail's bottom-left corner; the
  track number is already absent in that layout.
- Paused: static bars at 35% height, accent at 70% opacity.
- Size `16×16` in TrackRow, `20×20` in queue/party headers; `objectName:"nowPlayingIndicator"`,
  `property bool animating`.
- Hover still shows the play glyph in the same cell; the indicator wins over hover.

**Coverage audit.**

| View | Track list | Binding | Notes |
| --- | --- | --- | --- |
| SearchView | `TrackRow` | `isCurrent: audioController.isCurrentTrack(item.track_key, item.recording_mbid, item.artist_name, item.title)` | top songs + all results |
| AlbumView | `TrackRow` | same | album tracklist |
| ArtistView | `TrackRow` | same | popular tracks; album cards already navigate |
| LibraryView | `TrackRow` | same | liked + playlist tracks |
| ChannelsView | custom 34 px rows | `isCurrent` on the row; indicator replaces track-number label | release track rows |
| QueuePanel | custom cards | indicator in the "Now Playing" card; up-next rows never current | active entry is not in up-next |
| PartyView | active-track card + party queue | indicator on the host's active card; party queue active entry only | paused follows party state |
| SourcesPanel | no track list | current-source label only | "now playing" is not a track row |

HomeView has no track list (MediaCard grid), so no indicator; do not add one in M12.

**Performance rule.** `currentTrackChanged` is the only trigger for re-evaluation. Rows call one
constant-time C++ method; no model reset, no per-row `Connections`, no timers per row. The
indicator's animation runs only when `active && !paused && visible`; scrolled-out delegates do
not animate even though their `active` state is true.

**Rejected:** per-view JS functions or MBID string comparisons (eight copies drift and violate
the single-source rule); a `Connections` object per row (signal storms); using prefetch status
to light the next row (misleading).

### D5 — Context menu system

**Chosen:** one declarative `ContextMenuHelper.qml` (a themed `Menu`) used by every target.

**API:**

```qml
Menu {
    property var actions: []          // [{id,label,shortcut,enabled,reason,destructive,separatorBefore}]
    signal actionTriggered(string actionId)
    function openFor(anchorItem, actionList, x, y)   // popup at press point / button
    function copyViaCore(method, params, successText) // Go builds text, CoreBridge writes clipboard
}
```

- Rendering: `Repeater` builds `MenuItem`/`MenuSeparator`; disabled items stay visible with
  `ToolTip` reason (no hidden "mystery" actions) unless the whole group is irrelevant (party
  group when no party).
- Destructive items use `Theme.statusError` text; separators group transport / library /
  offline / navigation / copy.
- Keyboard: native Up/Down/Enter/Escape; the shortcut slot is right-aligned.
- `objectName:"contextMenuHelper"`; each item `objectName:"contextMenuAction_<id>"`; a disabled
  reason is exposed as `property string disabledReason` for tests.
- All clipboard actions call `copyViaCore`; success shows a toast. Go commands:
  `clipboard.track`, `clipboard.album`, `clipboard.artist`, `clipboard.source`.
  `copyToClipboard` is still the only Qt clipboard write.

**Input parity.**

- Desktop right-click: extend the existing row/card `MouseArea` with
  `acceptedButtons: Qt.LeftButton | Qt.RightButton`; on right click open at `mouse.x/mouse.y`.
- `...` button: opens the same helper at the button (existing TrackRow moreBtn).
- Android long-press: `onPressAndHold` on the same MouseArea (threshold default), opens the same
  menu; no tooltip is shown on touch. Do not use a full-screen overlay; the `Menu` closes on
  outside press and does not block event delivery to the popup itself.
- Double-click still plays; long-press does not also trigger play (guard `mouse.button` and a
  `longPressFired` flag).

**Action matrix (locked).**

| Target | Actions (exact labels) | Enablement |
| --- | --- | --- |
| Track row | Play Now, Play Next, Add to Queue, Choose Stream Source..., Add to Party Queue, Play in Party, Download for Offline / Remove Offline Download, Add to Playlist..., Start Radio, Go to Album, Go to Artist, Copy "Artist - Title", Copy MusicBrainz ID | Party items visible only when `partyModeActive`; "Play in Party" host-only; Go to Album disabled without `album_mbid` ("No album for this track."); Go to Artist disabled without `artist_mbid`; Copy MBID disabled without `recording_mbid`; Remove Offline is scope-agnostic (`track_key` only) and disabled while downloading ("Download in progress."); Download disabled if no track identity |
| Album (AlbumView header, ArtistView discography card, Search album card, Library album card) | Play All, Play Next, Add All to Queue, Download Album Offline / Remove, Start Radio, Copy Title, Copy MBID | Download disabled while scope active; Remove enabled only when `pinned_scope_tracks["album:"+id]` is non-empty (individual track pins do not make album Remove truthful); Copy MBID disabled without album MBID; Play Next/Add All disabled with zero tracks |
| Artist (ArtistView header, Search artist card) | Play All, Play Next, Add All to Queue, Start Radio, Copy Name, Copy MBID | Play/queue disabled with zero popular tracks; Copy MBID disabled without artist MBID |
| Queue row | Play Now, Move to Top, Remove from Queue, Download Offline, Copy Track Info | Play Now uses `jumpToUpNext` for an up-next row and `playQueueItem` for a manual-queue row; Move to Top disabled at index 0; Remove disabled while a scope for the track is active; Download disabled if already pinned |
| Source candidate | Play This Source, Download Offline from This Source, Copy Magnet Link, Copy InfoHash, Copy Stream URL, Copy Source Details | Play disabled while `openingCandidate`; Download disabled when `candidate_id` is empty/expired or the candidate has no openable stream/infohash; Magnet disabled without a v1 info hash (never copies tracker passkeys); Stream URL disabled when the URL is not loopback; Details always available while the candidate is cached |
| Album/artist cards in Search | same menus via helper | cards must stop navigation when the menu opens (consume the click) |

Source-menu download/copy actions use `modelData.candidate_id` only; if it is empty, they are
disabled. Never fall back to `stream_url` (the existing `SourcesPanel` display fallback is for
active-row comparison only).

Queue actions apply to the **manual queue** rows; the Up Next section only offers Play Now
(`jumpToUpNext`), Download, and Copy (it is the current play order, not a user queue with a
remove operation).

Album/artist **cards** (Search results, Artist discography, Library saved albums) may not have a
tracklist loaded. "Play All"/"Play Next"/"Add All" first fetch `catalog.album` (or
`catalog.artist` for an artist card) through a Main-owned request-id helper, then dispatch; the
card shows a busy/disabled state while fetching and a toast on failure. "Download Album Offline"
does **not** need the fetch: `offline.pin` with `scope_type:"album"`, `scope_id:<mbid>` and an
empty `tracks[]` expands the canonical tracklist in Go (§D1). This keeps the menu truthful
without duplicating catalog logic in QML.

**Clipboard payloads (Go).**

- `clipboard.track`: `field:"info"` → `"Artist - Title"`; `field:"mbid"` → recording MBID.
- `clipboard.album`: `"Title"` or album MBID.
- `clipboard.artist`: `"Name"` or artist MBID.
- `clipboard.source`: `{candidate_id, field:"magnet"|"infohash"|"stream_url"|"details"}`. The Go
  handler looks up the cached candidate by ID (same cache as `offline.pin`), so QML never sends
  a candidate map or URL. `stream_url` is copied only if it is `http(s)://127.0.0.1`,
  `http(s)://[::1]` or `localhost`; otherwise `unsafe_url`. `details` is a multi-line sanitized
  block (title, artist, tier, codec, visibility, group, info hash, pieces root, seeders) with no
  URLs, headers or provider links. Magnet is reconstructed from the public v1 info hash plus a
  URL-escaped title; a provider/pirate magnet's `tr` tracker parameters are **never** copied
  (they may contain a private passkey), and a v2-only or hashless candidate disables Copy Magnet
  (Copy InfoHash remains). Missing/expired ID returns
  `candidate_expired`; the helper prompts the user to refresh sources.
- Copy failure returns `{text:"",reason}`; the helper shows a toast and leaves the clipboard
  unchanged.
- Only one copy request is pending per helper: the request id is stored, later copy triggers are
  ignored until the response arrives, and a response with a stale id is discarded. This prevents
  an older slow `clipboard.source` response from overwriting a newer copy.

**Debug Mode boundary.** `stream.resolve`/`stream.openCandidate` responses can contain
`stream_url`, `download_url`, `magnet_uri` and `trackers`; HTTP addon/indexer URLs may carry a
path/query token, and private tracker announce URLs may carry a passkey. `candidate_id` is also
not guaranteed opaque: the current `buildExternalCandidateID` can embed a magnet/download URL,
so it is redacted too. M12 adds those keys plus `local_path`/`file_path` (user filesystem
privacy) to
`debuglog.IsSensitiveKey`/the JSON redactor, so command summaries show `[REDACTED]`;
`offline.pin` and `clipboard.source` carry only `candidate_id`, never a URL. Tests feed a
path-token URL and a passkey tracker and assert they are absent from `debug.commands`,
`debug.traces`, and the command ring buffer.

**Rejected:** one menu instance per action list copied into every view (drift); building
clipboard strings in QML (secret leaks, violates Go-first); hiding unavailable actions (users
cannot learn why).

### D6 — Tooltips strategy

**Chosen:** one `HoverToolTip.qml` wrapper with consistent theme, delay, width, shortcut slot
and hover-only behavior.

**API:**

```qml
Item {
    property string text
    property string shortcut
    property bool enabled: true
    property int delay: 500
    property int timeout: 6000
    property int maxWidth: 320
    anchors.fill: parent
    z: 1000
    // HoverHandler + attached ToolTip on this item; contentItem wraps at maxWidth.
}
```

- The wrapper fills the target control (declared as its child); `HoverHandler` does not accept
  buttons, so clicks pass through.
- `ToolTip.text` is `shortcut.length > 0 ? text + "  (" + shortcut + ")" : text`.
- Theme: `Theme.bgElevated`, `Theme.textPrimary`, `Theme.borderSubtle`, `Theme.fontXs`.
- Touch: only `hovered` shows a tooltip; long-press opens the context menu. No `onPressed`
  tooltips. This prevents tooltips from obscuring 44 px touch targets.
- Accessibility: every icon-only control gets `Accessible.name` (the verb) and
  `Accessible.description` (the same copy as the tooltip); decorative labels are skipped.
- Disabled controls still show the wrapper with the reason (the wrapper is on the parent Item if
  a disabled `Control` does not emit hover).

**Audit of the existing 41 references and coverage:**

| File | Existing refs | Controls to cover after migration |
| --- | --- | --- |
| `PlayerBar.qml` | 21 | Shuffle, Previous, Play/Pause, Next, Repeat, seek slider, volume, mute, Queue, Lyrics, Sources, EQ, Transfers, active source pill, party pill, error subtitle, like, expand now-playing |
| `SourcesPanel.qml` | 2 | Refresh, Play candidate, Download from source, copy actions, capability chip |
| `VisibilityBadge.qml` | 2 | ISOLATED / HYBRID_RECIPROCAL / PUBLIC_OPEN pills (keep canonical long copy) |
| `PartyBanner.qml` | 2 | Sync/drift chip, open room, leave |
| `GroupsView.qml` | 8 | Create group, lock reasons, party action, tri-state override, share actions |
| `LibraryView.qml` | 2 | Share-target lock, offline filter, playlist/album actions |
| `PartyView.qml` | 2 | Host-only queue controls, reactions |
| `ChannelsView.qml` | 4 | Auto-seed, publish lock, subscribe, play release |
| `TrackRow.qml` | 0 | Like, More, download badge, now-playing indicator |
| `TopBar.qml` / `Sidebar.qml` | 0 | Back, Forward, Search, nav items |
| `EqualizerDialog.qml` / `SettingsView.qml` | 0 | Icon-only reset/apply/remove controls and settings help |

**Locked tooltip copy (shortcut in parentheses):**

- Play/Pause — "Play / Pause (Space)"
- Previous — "Previous Track (Ctrl+←)"
- Next — "Next Track (Ctrl+→)"
- Shuffle — "Shuffle"
- Repeat — "Repeat: Off / All / One" (dynamic)
- Seek — "Seek (Shift+←/→ ±10 s)"
- Volume — "Volume (Ctrl+↑/↓)"
- Mute — "Mute / Unmute (M)"
- Queue — "Play Queue (Ctrl+Q)"
- Lyrics — "Synced Lyrics (Ctrl+L)"
- Sources — "Sources & Swarm Telemetry"
- EQ — "Equalizer"
- Transfers — "Downloads & Transfers"
- Search — "Search (Ctrl+K or /)"
- Back/Forward — "Back (Alt+←)" / "Forward (Alt+→)"
- Offline — "Download for offline listening" / "Remove offline copy"
- Like — "Like / Unlike"
- More — "More actions"
- Visibility pills — existing canonical copy (unchanged)
- Party — "Listening Party: <group> — open room" / "Leave Listening Party"
- Source pill — "Active Stream Source — inspect or switch"

**Secret-copy rule for error tooltips.** The existing PlayerBar error tooltip (mini and desktop
subtitles) is the one tooltip whose text comes from a runtime error. It must only render
`audioController.errorString` after the Go core has sanitized the error. M12 adds a
`sanitizeBridgeError` helper in `go/internal/app` used by `stream.resolve`,
`stream.openCandidate`, `offline.pin`, `clipboard.source` and `transfers.summary`; it maps
`*url.Error`/provider failures to a stable code+message and never forwards `err.Error()`.
`AudioController` must not append a URL to `errorString`, and the QML tooltip must not add one.
The same helper sanitizes `sourcesWarning` and every `providerErrors[].error` before
`stream.resolve` returns them; SourcesPanel only renders those sanitized fields.

**Rejected:** keeping ad-hoc `ToolTip` blocks (inconsistent delay/width, no shortcut slot);
always-on hint text (clutters mobile); tooltips on press (fights context menus).

### D7 — Toast/banner service

**Chosen:** `ToastService.qml` (QML singleton) + `ToastHost.qml` (one non-modal popup), owned by
QML; no C++ class, no new signal.

**API:**

```qml
pragma Singleton
QtObject {
    property var toasts: []
    function show(message, severity, dedupeKey, timeoutMs) // severity: info|success|warning|error
    function dismiss(id)
    function clear()
}
```

- Queue: max 3 visible; new toast evicts the oldest; errors persist 6 s, success 3 s, info 3.5 s.
- Dedupe: same non-empty `dedupeKey` within 1 s replaces the existing item and resets its timer
  instead of stacking.
- `ToastHost` is a transparent non-modal `Popup` over `Overlay.overlay`, horizontally centered
  above `PlayerBar` (or above the bottom nav on compact layouts); one `toastItem_<id>` per toast
  with `severity` and `message` properties; max width 420; close button for errors.
- Coexistence: existing per-view `statusMessage` banners remain for form/validation state. Toasts
  are only for global transient outcomes: download started/progress-complete/failed/canceled,
  copied to clipboard, transfer canceled, offline removed. Do not duplicate the same message in
  both places; if a view has an inline error, use the toast only after the menu/popover action
  that has no inline surface.
- Copy is locked in §8; Go provides counts (`PinResult.message`, snapshot `message`) so QML does
  not format numbers.

**Rejected:** C++ toast service (new ABI/tests for presentation-only state); per-view banners
only (no feedback from context menus/popover); OS notifications (not M12).

### D8 — Coupling with M11 prefetch/album cache

**Chosen:** prefetch and album auto-cache are **Background**, visually distinct and never counted
as user downloads.

| Origin | Detection | Popover badge | PlayerBar `activeDownloadsCount` | Cancellable |
| --- | --- | --- | --- | --- |
| User offline pin | `offline.progress` scope | Offline | yes | `offline.cancel` |
| Album auto-cache | `cache.album.updated` | Auto-cache | no | `cache.album.cancel` |
| Next-track prefetch | `prefetch.updated` (+ `transfer_id` merge) | Next track | no | no |
| Current stream/buffer | `TransferWatcher` row not matched to prefetch | Stream | no | no (no RPC) |
| Debrid stream | same, `source_kind=DEBRID_HYBRID` | Debrid | no | no (no RPC) |

- The popover header shows "Downloads (N)" for user rows and "Background (N)" for the rest.
- PlayerBar's badge and `activeDownloadsCount` count only the Downloads group; the Transfers
  button tooltip adds "· N background" when relevant.
- `AlbumView` progress is for user pins only; auto-cache must never flip the "Pinned Offline"
  state or appear in "Remove Offline".
- Prefetch remains governed by M11 settings; M12 does not change thresholds, TTL, queue kinds or
  network policy. The popover's only prefetch interaction is display.
- If a prefetch `transfer_id` later becomes the currently playing stream, the row moves to
  Stream/buffer but retains its "Next track" origin until `ENDED`; it never becomes an Offline
  row.

**Rejected:** labeling auto-cache as offline (it lives in the daemon stream cache and is evicted
by daemon GC); hiding background activity entirely (users see unexplained disk/network use);
canceling prefetch from the popover (no user-owned token in QML).

### D9 — Party listening state

**Chosen:** party participants see synchronized party state, not local transfer state.

- **Now playing:** `AudioController.currentTrack` is set by `applyPartyTrack`; the same
  `isCurrentTrack` predicate highlights the host's active track in PartyView and other lists.
  Paused state comes from `partyState.is_playing`, not local buffering. A participant whose
  playback is being corrected still shows the track as current.
- **Drift seeking is not buffering:** `syncToPartyState` sets `m_partySyncInProgress` and, when
  it seeks, a monotonic guard (1 s) is started. `isBuffering` returns false while either flag is
  set; `bufferPercent` keeps its numeric value but PlayerBar shows "Syncing with party…" instead
  of "Buffering…". A single-shot timer emits `bufferingChanged()` when the guard expires so the
  UI re-evaluates. The party seek path must not set `errorString`.
- `PartyBanner.resyncing` is bound to `audioController.partySyncInProgress` (not
  `audioController.resolving`), so "Resyncing…" means drift correction, not stream resolution.
- **Host vs participant transfers:** the popover always shows the **local** `peerpolisd`'s
  transfers. `party.state` contains no host transfer fields, and M12 must not invent or display
  them. The host sees their own transfers; participants see their own buffering of the party
  track (if any) and the party sync chip. PartyBanner shows sync/drift, not speeds.
- **Party queue:** the active party-queue row is highlighted by `partyState.active_track`
  identity; it is not a user download row.
- **Cancellation:** a participant canceling an offline download does not affect the party;
  `offline.cancel` is local. A host's transfer cancellation is not exposed.

**Rejected:** mirroring host transfer telemetry into party state (no contract field; would
require a core change); treating a drift seek as buffering (false alarm and double spinner);
using local `playing` instead of party `is_playing` (a paused host would look active).

### D10 — Testability

**Chosen:** deterministic seams at every layer; no sleeps on wall-clock behavior.

**Go.**

- `TransferTelemetryHub` takes interfaces, not concrete types:
  `type transferSnapshotSource interface { Snapshot(string) []*pbv1.TransferStatus; Active() bool }`
  and `type telemetryDaemon interface { IsConnected() bool; Capabilities() daemon.Capabilities }`.
  `*daemon.TransferWatcher` and `*daemon.Client` satisfy them; tests use fakes.
- `WithClock(func() time.Time)`, `WithFlushInterval(time.Duration)`, and `FlushNow()` for tests.
- `candidateCache.WithClock`/`Prune(now)` for deterministic TTL/bound tests; no sleeping.
- `OfflinePinManager` gains `WithClock` (the store already has one) and a fake
  `OfflineSourceResolver`; `httptest` streams delayed chunks to exercise progress/cancel.
- Failure classification tests inject `*url.Error` containing a signed URL and assert the emitted
  `error_text` and all events contain no URL/token.
- Clipboard tests seed the candidate cache with a candidate carrying `https_url`/headers and
  assert those values never appear in the command response, UI text or debug records.

**C++.**

- `AudioController` already accepts `std::unique_ptr<AudioBackend>`; extend `MockAudioBackend`
  with `emitBuffering(bool)`, `emitBufferProgress(qreal)`.
- `applyTransferTelemetry(QVariantMap)` is public so Qt Test can drive snapshots without a bridge.
- Add `setPartyBufferingGuardMsForTesting(int)` (default 1000) so the guard test is fast.
- Test object properties, not timers: `isBuffering`, `bufferPercent`, `bufferStatusText`,
  `downloadSpeedText`, `activeDownloadsCount`, `currentTrackKey`, `isCurrentTrack`.

**QML.**

- Extend `ui/tests/stub_core_bridge.h` with `transferTelemetry`, `offlineScopes`,
  `transfersUpdated`, `offlineScopesChanged`, and recording stubs for
  `transfers.summary`/`offline.cancel`/clipboard.
- Extend `StubAudioController` with `isBuffering`, `bufferPercent`, `bufferStatusText`,
  `downloadSpeedText`, `activeDownloadsCount`, `currentTrackKey`, `isCurrentTrack`,
  `playNextList`, `addToQueueList`, `moveQueueItemToTop`, `playQueueItem`.
- Call `ToastService.clear()` in `init()`/`cleanup()` so singleton toasts do not leak between
  offscreen tests; no test depends on wall-clock toast expiry.
- Every offscreen test captures `QQmlEngine::warnings` and asserts zero (the M11 harness pattern).
- Fixed object names/properties are listed in §8.

**Rejected:** real daemon/polling in tests; `QTest::qWait` for throttle assertions (use the fake
clock); reading visual pixels (assert properties/text/objectNames instead).

---

## 5. Contract inventory

Everything below is client-side. **No new gRPC RPC or proto field is used.** The daemon contract
remains `f0301ed` (66 RPCs). `GetTransferStatus`/`WatchTransfers`/`DownloadContent` are consumed
through M11's existing `daemon.Client`; `offline.*`, `debrid.transfers`, `prefetch.*`,
`cache.album*` are Go router commands/events.

### 5.1 Existing commands consumed

| Command | Request (relevant fields) | Response (relevant fields) | M12 use |
| --- | --- | --- | --- |
| `offline.pin` | `{scope_type, scope_id, tracks:[{track_key,recording_mbid,title,artist_name,artist,album_title,album,duration_ms,candidate_id?}], track?}` | `{scope_type,scope_id,pinned_count,error_count,canceled,already_running,total_bytes,pins[],stats,message}` | Start/pin/retry; `candidate_id` selects a candidate cached by `stream.resolve`; `message` is Go-formatted |
| `offline.unpin` | `{pin_id?,scope_type?,scope_id?,track_key?}` | `{removed_pins,removed_files,stats}` | Existing |
| `offline.list` | `{scope_type?,scope_id?,status?}` | `{pins[],pinned_track_keys[],pinned_scopes[],pinned_scope_tracks{},stats}` | Refresh pinned state after a final event; `pinned_scope_tracks` drives Album/Liked/Playlist completeness |
| `offline.stats` | `{}` | `{total_pins,pinned_count,downloading_count,pending_count,error_count,unique_files,total_bytes,offline_dir,offline_mode_forced,effective_offline,connection_type}` | Library/settings summary |
| `offline.setMode` | `{offline_mode_forced}` | settings/network snapshot | Existing |
| `debrid.transfers` | `{transfer_id?}` | `{transfers[],watcher_active,source_kinds[]}` | Compatibility only; M12 popover uses `transfers.summary` |
| `stream.resolve` | M11 `StreamResolveRequest` | M11 `ResolveResult` with `candidates[]` | Side effect: the router caches returned candidates by `candidate_id` for source-specific pin/copy; no response shape change |
| `stream.prefetch` / `.cancel` / `.status` | M11 shapes | M11 shapes | Read-only background rows; no policy change |
| `cache.album` / `.status` / `.cancel` | M11 shapes | M11 shapes | Background rows/cancel |
| `daemon.status` | `{}` | `{capabilities,capability_messages,...}` | Degradation |
| `settings.get` | `{}` | settings | Playback prefs unchanged |

### 5.2 Events consumed

| Event | Payload (relevant fields) | Producer | M12 use |
| --- | --- | --- | --- |
| `offline.progress` | Extended shape in D1; legacy `scope_type,scope_id,pin_id,track_key,title,status,bytes_done,total_bytes,completed_tracks,total_tracks,error` preserved | `library.OfflinePinManager` → app enrichment | Album/Library/TrackRow progress |
| `offline.updated` | `{action,scope_key,scope_type,scope_id,canceled,stats,message}` | Router handlers | Refresh pinned state; toast |
| `debrid.transfer.updated` | `{event_kind,status}` with `TransferStatusJSON` fields | `daemon.TransferWatcher` | Live stream rows; compatibility |
| `prefetch.updated` | `{request_token,track_key,warm_state,ready,transfer_id,title,artist_name,candidate?}` (title/artist additive) | `resolvers.PrefetchManager` | Background/label |
| `cache.album.updated` | `{album_key,artist_name,album_title,state,last_error,bytes_done,bytes_total}` (title/artist additive) | `library.AlbumCacheManager` | Background/cancel |
| `transfers.updated` | Snapshot shape in D2 | New app hub | PlayerBar/popover |
| `coreEvent` | Every event above (unchanged) | `CoreBridge` | Still emitted; new typed properties drive UI |

### 5.3 New client-side commands (Go router commands, explicitly **not** daemon RPCs)

| Command | Request | Response | Notes |
| --- | --- | --- | --- |
| `offline.cancel` | `{scope_type,scope_id}` | `{canceled,reason,scope_key,stats,message}` | Per-scope cancel; `reason:"not_running"` when nothing was active; no proto/daemon change |
| `transfers.summary` | `{}` | Snapshot shape in D2 | Reads M11 watcher/offline/prefetch/album-cache state; may do one existing `GetTransferStatus` if the watcher is inactive |
| `clipboard.track` | `{track:{...}, field:"info"|"mbid"}` | `{text,label}` | Go builds the payload; C++ writes the clipboard |
| `clipboard.album` | `{album:{...}, field:"title"|"mbid"}` | `{text,label}` | Sanitized |
| `clipboard.artist` | `{artist:{...}, field:"name"|"mbid"}` | `{text,label}` | Sanitized |
| `clipboard.source` | `{candidate_id, field:"magnet"|"infohash"|"stream_url"|"details"}` | `{text,label}` or `{ok:false,code:"unsafe_url|candidate_expired"}` | Resolves the candidate from the Go cache; rejects non-loopback stream URLs; never includes `https_url`/headers |

No `transfers.cancel` command is added. No `offline.retry` command is added (full-scope re-pin).

### 5.4 `TransferStatus` fields consumed (verbatim, unchanged)

`transfer_id`, `group_id`, `pieces_root`, `info_hash`, `file_index`, `file_path`, `source_kind`,
`state`, `bytes_downloaded`, `total_bytes`, `buffer_ready_bytes`, `download_bps`, `upload_bps`,
`seeders`, `peers`, `error_message`, `updated_at_ms`. The UI displays a basename for
`file_path`, never the full path; `error_message` is treated as already sanitized and is still
passed through the Go sanitizer before display.

Daemon RPCs consumed unchanged through M11's `daemon.Client`: `GetTransferStatus`,
`WatchTransfers` (the watcher), `DownloadContent` (offline fallback), and the resolver's
existing `OpenExternalPublicStream` / `OpenDebridPublicStream` paths (Tier 4 offline open).
No new RPC is called.

### 5.5 Core-side proposal

**None.** If the executor finds a hard blocker that genuinely requires a new field/RPC, stop and
write a separate proposal note; do not modify `../peerpolis`, do not hand-edit the mirror, and do
not add a client-side fake field.

---

## 6. C-ABI surface

### 6.1 Go export signatures

**Unchanged.** `go/capi/bridge.go` is untouched: `MusicCoreStart(configJSON, cb, userData)`,
`MusicCoreCall(method, reqJSON)`, `MusicCoreStop()`, `MusicCoreFree(ptr)` keep their exact
signatures. `ABIVersion` is unchanged. The C callback still copies `event_type` and
`payload_json` into `QString` before queueing.

### 6.2 `CoreBridge` additions

```cpp
Q_PROPERTY(QVariantMap transferTelemetry READ transferTelemetry NOTIFY transferTelemetryChanged)
Q_PROPERTY(QVariantMap offlineScopes READ offlineScopes NOTIFY offlineScopesChanged)
signals:
    void transfersUpdated(const QVariantMap& snapshot);
    void transferTelemetryChanged();
    void offlineScopesChanged();
```

- `handleCoreEvent` parses `transfers.updated` into `m_transferTelemetry`, emits
  `transferTelemetryChanged()` and `transfersUpdated(snapshot)`.
- High-frequency events (`transfers.updated`, `offline.progress`) do **not** update
  `lastEventSummary`; that debug string stays for low-frequency events, so a 2 Hz progress stream
  cannot cause extra label repaints. The raw `coreEvent` is still emitted for logging.
- It parses `offline.progress` into `m_offlineScopes[scope_key]`. `offline.updated` is **not**
  allowed to replace a progress snapshot (it carries no `tracks[]`): on `action=="unpin"` the
  scope entry is removed; otherwise only the terminal `message`/stats are merged into the
  existing entry, and the final `offline.progress` remains the source of `scope_state`/counts.
  `offlineScopesChanged()` is emitted. `coreEvent` is still emitted for every event (no consumer
  is broken).
- `m_offlineScopes` is capped at 32 entries; when inserting a new scope, the oldest terminal
  (`done`/`error`/`canceled`) entry is dropped first. Active scopes are never evicted.
- `handleCallResult` applies a `transfers.summary` response to the same map/signal.
- No new `Q_INVOKABLE` is required; commands go through `callAsyncParams`.
- Invalid JSON is ignored (previous value kept); no GUI-thread I/O.
- On `coreConnectedChanged(false)`/stop, clear `m_transferTelemetry` and `m_offlineScopes`
  (and emit the changed signals) so a reconnect never shows stale transfers/progress.

### 6.3 `AudioController` additions

```cpp
Q_PROPERTY(bool isBuffering READ isBuffering NOTIFY bufferingChanged)
Q_PROPERTY(int bufferPercent READ bufferPercent NOTIFY bufferingChanged)
Q_PROPERTY(QString bufferStatusText READ bufferStatusText NOTIFY transferTelemetryChanged)
Q_PROPERTY(QString downloadSpeedText READ downloadSpeedText NOTIFY transferTelemetryChanged)
Q_PROPERTY(int activeDownloadsCount READ activeDownloadsCount NOTIFY transferTelemetryChanged)
Q_PROPERTY(QString currentTrackKey READ currentTrackKey NOTIFY currentTrackChanged)
Q_PROPERTY(bool buffering READ buffering NOTIFY bufferingChanged) // compatibility alias

Q_INVOKABLE void applyTransferTelemetry(const QVariantMap& snapshot);
Q_INVOKABLE bool isCurrentTrack(const QString& trackKey, const QString& recordingMbid,
                                const QString& artistName, const QString& title) const;
Q_INVOKABLE void playNextList(const QVariantList& tracks);
Q_INVOKABLE void addToQueueList(const QVariantList& tracks);
Q_INVOKABLE void moveQueueItemToTop(int index);
Q_INVOKABLE void playQueueItem(int manualQueueIndex);

signals:
    void bufferingChanged();
    void transferTelemetryChanged();
```

`AudioBackend` (C++ only) adds `void bufferProgressChanged(qreal fraction)`. NOTIFY mapping is
exact: `isBuffering`/`bufferPercent`/legacy `buffering` → `bufferingChanged`;
`bufferStatusText`/`downloadSpeedText`/`activeDownloadsCount` → `transferTelemetryChanged`;
`currentTrackKey` → `currentTrackChanged`.

### 6.4 Threading and memory

- Push events are queued to the GUI thread via the existing `onGoEventCallback` path; no new C
  pointer is retained.
- `transfers.summary` is an ordinary async `MusicCoreCall` on `m_workerPool` (no GUI-thread
  block). `offline.pin` remains a worker-pool call; `offline.cancel` uses another worker.
- `QVariantMap` snapshots are copied by value; no shared mutable state across threads.
- Every `char*` still goes through `takeCoreString`/`MusicCoreFree`; no new raw allocation.
- C++ must not call back into Go while holding the bridge's callback lock.
- On core disconnect/stop, `AudioController` resets `downloadSpeedText`, `activeDownloadsCount`,
  `bufferStatusText` and the matched transfer id (buffering percent falls back to media
  readiness), so stale telemetry cannot survive a reconnect.
- On every new `setSource`/`currentStreamChanged`, reset the matched transfer id,
  `bufferPercent` and `bufferStatusText` before applying the backend's first buffer sample, so
  the previous track's speed cannot flash on the new one.

---

## 7. File-by-file plan

One line per file. `(new)` create, `(edit)` modify. **WATCH** marks files already carrying more
responsibility than their name suggests; the containment column is binding.

### 7.1 Go

| File | Action | Purpose | Containment |
| --- | --- | --- | --- |
| `go/internal/library/offline.go` | edit | Per-scope active job map + cancel funcs; pre-create all pin rows; `PinItem`/`PinTracksWithResolved`; source override; cancel marks rows; `PinnedLookupMaps`/`IsScopePinned` all-pinned semantics; `PinnedScopeTracks`; sanitized `last_error` only; `WithClock`; emit hook | WATCH (1190 lines): add ≤190 lines; progress types/helpers in the new file |
| `go/internal/library/offline_progress.go` | new | `OfflineScopeKey`, per-track/scope progress structs, percent math, phase transitions, failure classification, DB-text sanitizer, emit coalescing helper | Pure functions + structs; no I/O |
| `go/internal/library/album_cache.go` | edit | `cache.album.updated` gains `artist_name`/`album_title`; sanitize `last_error` before emit | WATCH (844 lines): signature/event only |
| `go/internal/resolvers/prefetch.go` | edit | `prefetch.updated` gains `title`/`artist_name` from `NextTrack` | No policy/threshold changes |
| `go/internal/app/transfer_telemetry.go` | new | Hub, snapshot merge, EWMA, formatting, `transfers.updated`, `transfers.summary`, capability degradation, fake-clock seams | Own all formatting; no proto |
| `go/internal/app/clipboard.go` | new | Four clipboard commands + sanitization/loopback validation | No secrets in errors |
| `go/internal/app/candidate_cache.go` | new | Bounded 10-minute candidate cache populated by `stream.resolve`; track-key binding, expiry, clear on stop; shared by `offline.pin` and `clipboard.source` | Mutex-protected map, max 128; no URLs in logs |
| `go/internal/app/error_text.go` | new | `sanitizeBridgeError` mapping resolver/daemon errors to code+copy; used by stream resolve/open, offline pin, clipboard and transfer summary | No raw `err.Error()` across ABI |
| `go/internal/app/offline.go` | new | `offline.cancel` handler; source-candidate open helper (cache lookup); progress enrichment callback; toast `message` construction | Calls library/resolver/cache only |
| `go/internal/debuglog/redact.go` | edit | Redact `candidate_id`/`stream_url`/`download_url`/`magnet_uri`/`trackers`/`local_path`/`file_path` in command summaries and traces; source-copy commands carry only IDs | Security-only; no behavior change |
| `go/internal/app/discovery.go` | edit | Adapter Tier 1–4 + open; `offline.pin` `candidate_id` path; cancel/unpin busy codes; `offline.updated` scope_key | WATCH (674 lines): ≤100 lines; helpers in `offline.go` |
| `go/internal/app/router.go` | edit | Register `offline.cancel`, `transfers.summary`, `clipboard.*`; populate the candidate cache after `stream.resolve`; construct/wire/stop hub and cache; capture offline emitter before generic `r.Emit` | WATCH (2442 lines): cases + wiring only, ≤120 lines |
| `go/capi/bridge.go` | untouched | Zero new exports | — |
| `proto/peerpolis/v1/*`, `pkg/protocol/v1/*` | untouched | Pin stays `f0301ed` | `make proto-check` |
| `go/internal/app/m12_commands_test.go` | new | Offline Tier 4, source-specific, cancel, idempotency, progress forwarding, degradation | Hermetic |
| `go/internal/app/transfer_telemetry_test.go` | new | Merge/format/EWMA/throttle/degradation with fake clock/sources | No sleeps |
| `go/internal/app/clipboard_test.go` | new | Secret/URL sanitization, loopback rule, magnet build | No live network |
| `go/internal/app/error_text_test.go` | new | `sanitizeBridgeError` maps URL-bearing failures/warnings/provider errors to stable codes; no `http`, token, userinfo or path token survives in `stream.resolve` response | Error tooltip/SourcesPanel/ABI secret leak |
| `go/internal/app/candidate_cache_test.go` | new | TTL, bound, track binding, clear on stop | No stale candidate |
| `go/internal/debuglog/debuglog_test.go` | edit | Candidate URL/tracker and local-path redaction | Debug Mode secret/privacy leak |
| `go/internal/library/offline_test.go` | edit | Progress phases, cancel cleanup, concurrent scopes, retry fast path | Existing harness extended |

### 7.2 C++

| File | Action | Purpose | Containment |
| --- | --- | --- | --- |
| `ui/cpp/audio_backend.h` | edit | `bufferProgressChanged(qreal)` signal | Additive |
| `ui/cpp/qt_multimedia_backend.h/.cpp` | edit | Connect `QMediaPlayer::bufferProgressChanged`; emit fraction; reset on source/stop | ≤20 lines |
| `ui/cpp/mpv_backend.h/.cpp` | edit | Observe `cache-buffering-state`; emit fraction; reset on stop | ≤30 lines |
| `ui/cpp/audio_controller.h/.cpp` | edit | New properties, telemetry matching, buffering guard, current identity, list queue ops + `playQueueItem` | WATCH (2651 lines): ≤170 lines; no new state machine |
| `ui/cpp/core_bridge.h/.cpp` | edit | `transferTelemetry`/`offlineScopes`, event parsing, summary response, signals | WATCH (551 lines): ≤90 lines |
| `ui/tests/stub_core_bridge.h` | edit | New properties/signals/recording stubs + extended `StubAudioController` | Header-only |
| `ui/tests/test_audio_controller.cpp` | edit | Buffering/telemetry/identity/queue tests | Existing harness |
| `ui/tests/test_m12_ui.cpp` | new | Offscreen QML suite for all M12 surfaces | Zero QML warnings |
| `ui/tests/CMakeLists.txt` | edit | Register `m12_ui` target | Pattern matches `m11_ui` |
| `CMakeLists.txt` | edit | Register new QML files + `ToastService` singleton; no new C++ deps | QML_FILES only |

### 7.3 QML

| File | Action | Purpose | Containment |
| --- | --- | --- | --- |
| `components/ContextMenuHelper.qml` | new | Declarative themed menu + clipboard routing | Single menu implementation |
| `components/TransferStatusPopover.qml` | new | Merged downloads/transfers popover | Presentational; data from bridge |
| `components/NowPlayingIndicator.qml` | new | Animated 3-bar indicator, paused state | No business logic |
| `components/HoverToolTip.qml` | new | Shared tooltip wrapper | All tooltips migrate |
| `components/OfflineDownloadProgress.qml` | new | Scope bar/text/retry/cancel/dismiss | Reused by Album/Library |
| `components/ToastService.qml` | new | Singleton queue/dedup/severity | Pure presentation state |
| `components/ToastHost.qml` | new | Renders toasts above PlayerBar | One instance in Main |
| `components/TrackRow.qml` | edit | Indicator, download badge, shared menu, tooltips, a11y, right-click/long-press | WATCH (345 lines): ≤140 lines |
| `components/PlayerBar.qml` | edit | `isBuffering`/buffer text, Transfers button/popover, tooltips | WATCH (855 lines): ≤170 lines |
| `components/SourcesPanel.qml` | edit | Current-stream buffer/speed, source menu, transfer notice, tooltips | ≤100 lines |
| `components/VisibilityBadge.qml` | edit | Migrate to `HoverToolTip` | Copy unchanged |
| `components/PartyBanner.qml` | edit | Syncing copy, tooltip wrapper | ≤30 lines |
| `components/QueuePanel.qml` | edit | Now-playing indicator in header, row context menu | ≤80 lines |
| `components/TopBar.qml` | edit | Tooltips for back/forward/search | ≤20 lines |
| `components/Sidebar.qml` | edit | Tooltips for nav items | ≤20 lines |
| `views/AlbumView.qml` | edit | Progress component, optimistic/error/retry/cancel, album/track menus, all-current `pinned_scope_tracks` check, capability hint | WATCH (492 lines): ≤170 lines |
| `views/ArtistView.qml` | edit | Indicator, artist/track/album-card menus, card fetch dispatch, tooltips | ≤120 lines |
| `views/SearchView.qml` | edit | Indicator, track/album/artist menus, card fetch dispatch, tooltips | ≤140 lines |
| `views/LibraryView.qml` | edit | Liked/playlist progress + all-current scope checks; saved-album "Offline" (not ✓) badge; indicator, track/album menus, tooltips | WATCH (1260 lines): ≤160 lines; use components |
| `views/PartyView.qml` | edit | Party active indicator, syncing copy, tooltips | WATCH (1360 lines): ≤60 lines |
| `views/ChannelsView.qml` | edit | Release-track indicator, track menu, tooltips | WATCH (1215 lines): ≤100 lines |
| `views/SettingsView.qml` | edit | Tooltip migration only | WATCH (3340 lines): ≤40 lines |
| `views/GroupsView.qml` | edit | Tooltip migration only | WATCH (2958 lines): ≤40 lines |
| `views/AddonsView.qml` | edit | Tooltip migration only | ≤30 lines |
| `components/NowPlayingSheet.qml` | edit | Tooltips/indicator consistency | ≤30 lines |
| `components/EqualizerDialog.qml` | edit | Tooltips for icon-only controls | ≤20 lines |
| `Main.qml` | edit | Optimistic scope map, `pinnedScopeTracks`, offline event routing, album/artist card fetch helper, ToastHost, pass progress/menus, no `offline.list` per progress | WATCH (1408 lines): ≤100 lines |

### 7.4 Docs

| File | Action | Purpose |
| --- | --- | --- |
| `docs/plans/ui-milestone-12.md` | new | This locked plan (the planner's deliverable; executor keeps it and commits it with the milestone) |

---

## 8. QML/UX inventory

### 8.1 Component APIs

**`NowPlayingIndicator.qml`**

```qml
Item {
    property bool active: false
    property bool paused: false
    property color color: Theme.accent
    property int barCount: 3
    readonly property bool animating: active && !paused
    objectName: "nowPlayingIndicator"
}
```

**`HoverToolTip.qml`** — properties `text`, `shortcut`, `enabled`, `delay` (500), `timeout`
(6000), `maxWidth` (320); fills its parent; `objectName:"hoverToolTip"`.

**`OfflineDownloadProgress.qml`**

```qml
Item {
    property string scopeKey: ""
    property var progress: null       // enriched offline.progress / offline.updated
    property bool starting: false
    signal cancelRequested()
    signal retryRequested()
    signal dismissRequested()
    objectName: "offlineDownloadProgress"
}
```

Binds `progress.progress_text`, `progress.scope_state`, `progress.failed_tracks`; shows
`albumOfflineProgressText`, `albumOfflineProgressBar`, `albumOfflineRetryButton`,
`albumOfflineCancelButton`, `albumOfflineError`. It hides itself 8 s after `done`; errors persist
until retry/dismiss.

**`ContextMenuHelper.qml`** — `actions`, `openFor(anchorItem, actions, x, y)`,
`actionTriggered(actionId)`, `copyViaCore(method, params, successText)`; object names as in D5.

**`TransferStatusPopover.qml`**

```qml
Popup {
    property var snapshot: ({})
    property bool loading: false
    signal cancelOfflineRequested(string scopeKey)
    signal cancelAlbumCacheRequested(string albumKey)
    function refresh()   // calls transfers.summary
}
```

**`ToastService.qml`** — singleton API in D7. **`ToastHost.qml`** — popup host; one per app.

**`TrackRow.qml` public properties** (existing + new): `isCurrent`, `isCurrentPaused`,
`downloadStatus` (`""|queued|resolving|downloading|finalizing|pinned|failed|canceled|skipped_pinned`),
`downloadPercent` (int, `-1` unknown), `downloadText`, `trackKey`.

**View test seams.** `AlbumView.qml` exposes `property var offlineProgress`,
`property bool offlineStarting`, `property string offlineErrorText`; `LibraryView.qml` exposes
`offlineProgress`/`offlineStarting` for the selected scope. These are set by `Main.qml` in
production and by `test_m12_ui` directly; they are not business state.

Per-track scope keys reuse the existing M7 `canonicalTrackKey(item)` helper (track key, then
recording MBID, then normalized artist/title), already present in Album/Artist/Library; Search,
Channels and Queue gain the same tiny helper only because they previously had no offline pin.
The `scope_key` carried by `offline.progress` is authoritative for progress display; the helper
is only used to address the pin request.

### 8.2 Per-view bindings

| View | Progress | Indicator | Menus | Tooltips/telemetry |
| --- | --- | --- | --- | --- |
| AlbumView | Header `OfflineDownloadProgress` for `album:<mbid>`; TrackRow badges by `tracks[index]` | each TrackRow `isCurrent` | album header + each track row | download button, play/shuffle/save, tooltips; capability hint |
| LibraryView | Liked header `liked:liked`; playlist header `playlist:<id>`; TrackRow badges | liked/playlist TrackRows | liked track, playlist track, album card | offline filter, sync, share, tooltips |
| ArtistView | per-track `track:<key>` progress badge | popular TrackRows | artist header + track rows + discography album cards | follow/play/radio, tooltips |
| SearchView | per-track `track:<key>` progress badge | track results | track, album card, artist card | filter chips, tooltips |
| ChannelsView | per-track `track:<key>` progress badge | release track rows | release track rows | subscribe/auto-seed/publish, tooltips |
| QueuePanel | per-track `track:<key>` progress badge | "Now Playing" card | queue rows | clear, reorder, tooltips |
| PartyView | none | active-track card + party queue active row | existing host controls (no new M12 menu) | host controls, reactions, tooltips |
| SourcesPanel | current-stream buffer text | active candidate card | candidate cards | refresh, play/download/copy, tooltips |
| PlayerBar | downloads badge/buffer text | n/a | n/a | transport/buttons/tooltips/popover; compact mini-player shows a one-line buffer text when buffering |
| Main | owns `offlineStarting`, `pinnedScopeTracks` (from `offline.list`) + toast host | n/a | n/a | n/a |

### 8.3 Locked offline copy

| State | Text |
| --- | --- |
| Idle, not pinned | "↓ Download for Offline" |
| Starting | "Starting download…" |
| Active | "Downloading 4/12 • 38%" |
| Finalizing | "Finishing 12/12…" |
| Done | "Downloaded 12/12 ✓" |
| Partial | "Downloaded 9/12 • 3 failed" |
| Error | "Download failed • Retry" |
| Canceled | "Canceled • 4 tracks kept offline" |
| Already pinned | "↓ Pinned Offline ✓" |
| Buttons | "Retry Failed (3)", "Cancel Download", "Dismiss" |
| Toast start | "Download started." (the first Go progress event supplies the `0/12 • 0%` text) |
| Toast done | "Download complete: Discovery (12/12 tracks)." |
| Toast partial | "Download finished with 3 failed tracks: Discovery." |
| Toast cancel | "Download canceled: 4 tracks kept offline." |
| Toast unpin | "Removed offline copy." |
| Toast copy | "Copied to clipboard: Artist - Title" |
| Toast transfer cancel | "Download canceled." |

All counts/percent text comes from Go (`progress_text`, `PinResult.message`); QML never builds
these strings. When `isAlbumPinned` is true, the pinned label wins over a stale final progress
label; when it is false, the progress/error label wins. A partial or canceled scope must never
show "Pinned Offline ✓".

### 8.4 Transfers popover copy

- Title: "Downloads & Transfers"; sections "Downloads", "Streaming", "Background".
- Empty: "No active downloads or transfers." / "Album and track downloads will appear here."
- Capability: canonical `FeatureDisabledMessage("transfers")`.
- Stalled: "No update for 30 s — peerpolisd may be busy."
- Daemon offline: "peerpolisd is offline. Local downloads continue."
- Cancel tooltip for stream rows: "Managed by peerpolisd; cancellation is not supported by this daemon."
- Background labels: "Next track", "Auto-cache".
- Badge: `activeDownloadsCount` only.

### 8.5 Tooltips and shortcuts

The exact list is in D6. Shortcuts already exist in `Main.qml`:
`Space`, `Ctrl+←/→`, `Shift+←/→`, `Ctrl+↑/↓`, `M`, `Ctrl+K`, `/`, `Alt+←/→`, `Ctrl+L`,
`Ctrl+Q`, `?`, `Escape`. **M12 adds no new shortcut.** The Transfers button has no shortcut and
its tooltip is just "Downloads & Transfers". Do not invent `Ctrl+T`.

### 8.6 `objectName` inventory (for offscreen tests)

| Object | objectName | Key properties |
| --- | --- | --- |
| Album pin button | `albumPinButton` | `text`, `enabled` |
| Album progress | `albumOfflineProgress` | `visible`, `scopeKey` |
| Album progress text | `albumOfflineProgressText` | `text` |
| Album progress bar | `albumOfflineProgressBar` | `value` (0–100) |
| Album retry/cancel | `albumOfflineRetryButton`, `albumOfflineCancelButton` | `visible`, `enabled` |
| Album error | `albumOfflineError` | `text`, `visible` |
| Track row root | `trackRow` | `isCurrent`, `downloadStatus`, `downloadPercent` |
| Now-playing | `nowPlayingIndicator` | `active`, `paused`, `animating` |
| Track download badge | `trackDownloadBadge` | `text`, `visible` |
| Track download error | `trackDownloadError` | `text`, `visible` |
| Track menu button | `trackMenuButton` | `visible` |
| Context menu | `contextMenuHelper` | `actions`, `openFor` |
| Context action | `contextMenuAction_<id>` | `text`, `enabled`, `disabledReason` |
| Player transfers button | `transfersButton` | `text`, `badgeCount` |
| Buffer status | `bufferStatusLabel` | `text`, `visible` |
| Transfers popover | `transferStatusPopover` | `opened`, `snapshot` |
| Popover empty | `transferEmptyState` | `visible` |
| Popover notice | `transferCapabilityNotice` | `visible`, text child |
| Popover row | `transferRow_<rowId>` | `kind`, `state` |
| Popover progress | `transferProgress_<rowId>` | `value` |
| Popover cancel | `transferCancel_<rowId>` | `enabled`, `visible` |
| Toast host | `toastHost` | `visible` |
| Toast item | `toastItem_<id>` | `severity`, `message` |
| Tooltip wrapper | `hoverToolTip` | `text`, `shortcut`, `delay`, `maxWidth` |
| Lib progress | `libraryOfflineProgress` | `visible` |
| Party sync label | `partySyncStatusLabel` | `text` |
| Sources buffer | `sourcesBufferStatus` | `text`, `visible` |

### 8.7 Accessibility

- Every icon-only `ToolButton`/`Button` gets `Accessible.name` (verb) and
  `Accessible.description` (tooltip text). Menu items get the same text.
- Focus order follows the visual order; the Transfers button is keyboard-focusable and opens
  with Enter/Space.
- Progress components expose `Accessible.role: Accessible.ProgressBar` and
  `Accessible.name: progress.progress_text` where available; error text is reachable in the
  tooltip and the inline error label.
- Color is never the only signal: indicator also changes glyph/shape; error badges include a
  text tooltip.

---

## 9. Test matrix

Every row names the file, the scenario and the regression it catches. All tests are hermetic.

### 9.1 Go

| File | Scenario | Regression caught |
| --- | --- | --- |
| `go/internal/library/offline_test.go` | `TestOfflinePinProgressSnapshotsAndPhases`: delayed `httptest` chunks; inject clock; assert phases (`queued→resolving→downloading→finalizing→pinned`), scope percent/count/text, ≤2 Hz coalescing | Silent/no-progress downloads; wrong percent math; event flood |
| same | `TestOfflinePinCancelMarksUnfinishedAndKeepsPinned`: cancel mid-album; assert canceled event, unfinished rows become `error`/`canceled`, pinned rows/files retained, temp cleaned, final message | Partial/corrupt offline state; temp leaks; false "fully pinned" |
| same | `TestOfflinePinConcurrentScopesAreIsolated`: album + track concurrently; cancel one; assert the other completes | Global cancel/busy regression |
| same | `TestOfflinePinIdempotentAndAlreadyPinned`: double call returns `already_running`; second run fast-paths pinned tracks with no network | Double downloads; duplicate network traffic |
| same | `TestPinnedScopesRequireEveryTrack` (red before fix): two album rows, one pinned and one pending; `PinnedLookupMaps` omits `album:<id>` and `IsScopePinned.IsPinned` is false | Partial album shown as fully pinned; unpin wipes partial state |
| same | `TestPinnedScopeTracksSeparateScopes`: same track pinned via album and track scopes; map has both keys; removing track scope leaves album key intact and vice versa | Cross-scope remove deletes the wrong rows |
| `go/internal/app/m12_commands_test.go` | `TestOfflinePinAlbumUsesTier4CandidateAndEmitsScopeProgress` (red before fix) | Tier-4 hard-disable in the adapter |
| same | `TestOfflinePinFromSourceUsesCachedCandidate`: `stream.resolve` populates the cache; `offline.pin` with `candidate_id` opens exactly that candidate; expired/mismatched IDs return `candidate_expired`/`candidate_mismatch`; no URL appears in the request | Wrong-source downloads; URL injection; cache reuse across tracks |
| same | `TestOfflineCancelCommand`: start slow pin, call `offline.cancel`, assert result/stats/DB | Missing cancel surface |
| same | `TestOfflineUnpinTrackKeyDeletesAllScopes`: same track pinned in album + track scopes; `offline.unpin {track_key}` removes both, files only after last reference | Track Remove that leaves an album pin behind |
| same | `TestRouterForwardsOfflineProgressToEmitter` (green before and after) | Reintroducing an app-layer event drop |
| same | `TestOfflinePinFailureIsSanitized`: source error contains signed URL/token; assert no emitted/copied string contains it | Secret leak in error toast/tooltip |
| `go/internal/app/candidate_cache_test.go` | `TestCandidateCacheExpiryBoundAndTrackBinding`: TTL, 128-entry bound, mismatch rejection, clear on stop | Stale/wrong candidate reuse; unbounded memory |
| `go/internal/debuglog/debuglog_test.go` | `TestStreamCandidateURLsRedacted`: `stream.resolve`/`stream.openCandidate`/`clipboard.source` summaries never contain a path-token/signed URL, tracker passkey, or embedded URL in `candidate_id` | Debug Mode secret leak |
| `go/internal/app/transfer_telemetry_test.go` | `TestTelemetrySnapshotMergeAndFormatting`: offline + stream + prefetch + auto-cache rows; assert merge, sort, counts, speed/bytes/ETA/progress text | Wrong aggregation; duplicate rows |
| same | `TestTelemetryEWMAThrottleAndStaleRows` with fake clock: 2 Hz cap, EWMA, 30 s stalled, ENDED tombstone | Event flood; stale transfers |
| same | `TestTelemetryCapabilityDegradation`: transfers/debrid unsupported/probed=false; assert canonical message and offline rows still present | Older-daemon crash/hard dependency |
| `go/internal/app/clipboard_test.go` | `TestClipboardTrackAlbumArtistSource`: exact text, MBID, magnet/infohash, details; secret/signed URL absent; non-loopback stream URL rejected | Clipboard secret leak; wrong copy |
| `go/internal/daemon/transfers_test.go` | Existing watcher test unchanged; add a snapshot→telemetry row assertion | M11 telemetry regression |
| `go/internal/app/m11_commands_test.go` | Existing `debrid.transfers`/`cache.album` tests unchanged | M11 contract regression |

### 9.2 C++ Qt Test

| File | Scenario | Regression caught |
| --- | --- | --- |
| `ui/tests/test_audio_controller.cpp` | `bufferingTelemetryTransitionsAndLocalSuppression`: mock emits buffering + 0.42; local file forces 100/false; unknown total → `-1` | Misleading percent; local-file spinner |
| same | `transferTelemetryMatchAndFormatting`: two rows sharing an info_hash with different `file_index` (one prefetch); assert matching by pieces_root/file_index and not by hash alone; speed/buffer text/count | Wrong stream/prefetch selected; misleading speed |
| same | `partySeekDoesNotReportBuffering`: guard 50 ms; assert `isBuffering=false` during guard, true after | Party seek rendered as buffering |
| same | `nowPlayingIdentityAndPausedState`: key/MBID/fallback; paused keeps current; prefetch never current | Predicate disagreement |
| same | `queueEnqueueListPreservesOrderMoveToTopAndPlayNow` | Album "Play Next/Add All" ordering; manual-queue Play Now removes the row |
| `ui/tests/test_m12_ui.cpp` | `albumOfflineDownloadShowsImmediateProgressAndFailure` (red before fix) | Silent album download |
| same | `albumOfflineRetryAndCancel` | No recovery from failure |
| same | `albumPinButtonFalseAfterSingleTrackUnpin`: two album-scope tracks, remove one from `pinned_scope_tracks["album:<id>"]`; assert `isAlbumPinned` false and the button offers Download again | Album falsely pinned after per-track removal |
| same | `albumPinIgnoresIndividualTrackPins`: album tracks pinned only via `track:*` scopes; assert the album is not "Pinned" and Remove does not claim success | Album scope removal deletes nothing after individual pins |
| same | `trackRemoveUnpinsAcrossScopes`: track pinned only through an album scope; TrackRow Remove sends `offline.unpin` with `track_key` and no scope, badge clears, album button no longer complete | Remove action that deletes nothing |
| same | `librarySavedAlbumBadgeSaysOfflineNotComplete`: one album-scope track present; saved-album card shows "Offline" (no ✓) and the tooltip points to AlbumView | Library card falsely claims full album |
| same | `likedScopeButtonFalseWhenNewLikedTrackUnpinned`: existing rows pinned + one new liked track with no pin; assert the Liked offline button is not "Pinned" | Scope button lies after liked/playlist membership changes |
| same | `trackRowNowPlayingAndDownloadBadge`: two rows, current/paused, downloading/error badges | No visual feedback |
| same | `playerBarBufferTextAndTransfersPopover`: buffer label text, badge, popover open/empty/degraded rows | Telemetry not surfaced |
| same | `transferPopoverCancelMatrix`: offline cancel enabled, stream/auto-cache/prefetch rules | Wrong cancellation surface |
| same | `contextMenuMatrixAndClipboardRouting`: track/album/artist/queue/source action labels/enabled reasons; copy calls Go then clipboard; toast | Menu drift; QML-built clipboard |
| same | `albumCardPlayAllFetchesCatalogThenPlays`: card without tracks issues `catalog.album`, shows busy, then `playTrackList`; failure toast and no silent play | Menu action playing an empty/incorrect list |
| same | `tooltipWrapperCoversControls`: delay 500, maxWidth 320, shortcut string, hover-only; no touch trigger | Tooltip obscuring touch |
| same | `toastQueueDedupAndDismiss`: max 3, dedupe key, severity timeout | Toast spam |
| same | `partyDriftSeekShowsSyncingNotBuffering` | Party buffering false positive |
| same | `allM12ViewsLoadWithZeroQmlWarnings`: instantiate Album/Library/PlayerBar/Sources/Party/Channels with empty and populated stubs | QML errors/regressions |

### 9.3 Negative tests (mandatory)

- `offline.pin` for a track with a Tier 4 candidate on a daemon with `external_streams=false`
  yields `tier4_unavailable`, not a raw daemon error and not a crash.
- `transfers` unsupported: `transfers.summary` returns `transfers_supported:false`; popover
  renders the canonical notice; PlayerBar still plays.
- `debrid` unsupported: debrid rows absent; source download disabled with reason.
- Clipboard source with `stream_url="https://provider.example/file?sig=SECRET"` is rejected and
  the secret never appears in response/UI/log.
- A resolver/open error carrying `https://user:pass@host/path-token?token=SECRET` is sanitized
  before it reaches `AudioController.errorString`/the PlayerBar tooltip or the ABI response.
- Cancel then immediately retry: no duplicate pins, no temp files, final stats correct.
- Two scopes downloading concurrently: canceling one does not cancel the other.
- QML engine warnings list is empty in every offscreen test.

### 9.4 Acceptance commands (run locally; no CI)

```bash
cd peerpolis-music

make proto-check
CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
CGO_ENABLED=0 go test -count=1 ./go/internal/...
go test -race -count=1 ./go/internal/...
gofmt -s -w ./go
go vet ./pkg/... ./go/...

make core-lib
cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
cmake --build build/ui
QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure
```

Additional M12 checks:

```bash
grep -q 'offline.cancel' go/internal/app/router.go
grep -q 'transfers.summary' go/internal/app/router.go
test "$(grep -c '^  rpc ' proto/peerpolis/v1/api.proto)" -eq 66
git diff --exit-code -- proto/peerpolis/v1 pkg/protocol/v1   # no mirror drift
```

Commit normally (never `--no-verify`), then:

```bash
tail -n 40 build/hooks/post-commit-build.log     # must end with "post-commit build OK"
test -f build/lib/libmusiccore.so
test -x build/ui/peerpolis-music
```

If the post-commit log reports failure, fix the cause and amend/recommit through the hooks; do
not bypass.

---

## 10. Parallelism preview

Maximum 8 workers. A worker owns its files exclusively; shared files have one owner per phase.
No worker commits; the integrator runs §9.4 and makes one `feat(ui-m12)` commit.

### 10.1 Barrier graph

```text
B0 static audit + decisions locked (planner)                  [done]
 └─ B1 Go library contract (OfflineProgress fields/cancel)   (W1)
     ├─ W2 Go app telemetry/clipboard/offline handlers       (needs B1 types)
     └─ W3 C++ backend + AudioController/CoreBridge          (needs B1 schema, B2 names)
         B2 `CGO_ENABLED=0 go test ./go/internal/...` green
          ├─ W4 QML components (helper, popover, indicator, tooltip, toast, progress)
          ├─ W5 QML views (depends on component APIs frozen after W4)
          └─ W6 tests (stubs + test_m12_ui; objectNames frozen at B2)
              B3 full §9.4 green → commit
```

### 10.2 Workers and ownership

| Worker | Owns | May not touch | Starts after |
| --- | --- | --- | --- |
| **W1** Go library | `library/offline.go`, `library/offline_progress.go`, `library/offline_test.go`, `library/album_cache.go` event fields, `resolvers/prefetch.go` event fields | `app/`, `ui/`, proto | B0 |
| **W2** Go app | `app/transfer_telemetry.go`, `app/clipboard.go`, `app/offline.go`, `app/discovery.go`, `app/router.go` (cases/wiring), `app/m12_commands_test.go`, `app/transfer_telemetry_test.go`, `app/clipboard_test.go` | `library/`, `ui/` | B1 |
| **W3** C++ | `ui/cpp/audio_backend.h`, `qt_multimedia_backend.*`, `mpv_backend.*`, `audio_controller.*`, `core_bridge.*`, `ui/tests/test_audio_controller.cpp`, `ui/tests/stub_core_bridge.h` (C++ part) | QML, Go | B1 (names locked) |
| **W4** QML components | `ui/qml/components/{ContextMenuHelper,TransferStatusPopover,NowPlayingIndicator,HoverToolTip,OfflineDownloadProgress,ToastService,ToastHost}.qml`, `CMakeLists.txt` (QML_FILES/singleton) | views, C++, Go | B2 |
| **W5** QML views | `Main.qml`, `TrackRow.qml`, `PlayerBar.qml`, `SourcesPanel.qml`, `VisibilityBadge.qml`, `PartyBanner.qml`, `QueuePanel.qml`, `TopBar.qml`, `Sidebar.qml`, `views/*.qml` | components W4 owns (consume APIs), Go, C++ | W4 APIs frozen |
| **W6** Tests | `ui/tests/test_m12_ui.cpp`, `ui/tests/stub_core_bridge.h` (QML stubs), `ui/tests/CMakeLists.txt` | production QML/C++ | B2 object names; integrates after W5 |

### 10.3 Conflict rules

- `go/internal/app/router.go`: W2 only; add cases + one wiring block. No other worker edits it.
- `library/offline.go` vs `library/offline_progress.go`: W1 owns both; W2 may not add library
  types.
- `ui/qml/Main.qml`: W5 only.
- `CMakeLists.txt`: W4 owns QML file registration; W3/W4 coordinate the `ToastService` singleton
  property line.
- `ui/tests/stub_core_bridge.h`: W3 owns the C++ doubles; W6 appends QML-only members after W3
  finishes. Sequential, not concurrent.
- `ui/tests/CMakeLists.txt`: W6 only.
- Any worker needing a shared type it does not own sends the integrator a patch request; it does
  not edit the file.

### 10.4 Recommended single-agent order

W1 → W2 → B2 Go green → W3 → W4 → W5 → W6 → B3 full green → commit. If parallel, start W3 after
the D1/D2/D5 JSON and property names are frozen (this document), and W6 after W4's component APIs
and §8 objectNames are frozen.

---

## 11. Risk register

| # | Risk | Likelihood / impact | Mitigation | Rollback |
| --- | --- | --- | --- | --- |
| R1 | Progress events flood the UI and repaint lists (HTTP path emits 4 Hz per track; many tracks) | High / Medium | Go coalesces per scope to 2 Hz; state changes immediate; QML updates primitive maps, no model reset; `offline.list` removed from the progress path; `transfers.updated` 2 Hz | Reduce `WithFlushInterval` to 1 s via settings-free constant; UI still correct (slower) |
| R2 | Buffering semantics produce false positives: `bufferPercent` misleads for local files/unknown totals, and party drift seeking looks like buffering | High / Medium | Explicit local/unknown semantics (D2); `100` local, `-1` unknown, "Buffering…" indeterminate; never fake bytes; `partySyncInProgress` + 1 s guard and "Syncing with party…" copy (D9) | Fall back to the existing spinner (`isBuffering` only) and suppress the party guard text; playback/sync unaffected |
| R3 | Context menus block event delivery or fight nested controls on touch | Medium / High | `Menu` popup, no full-screen overlay; `MouseArea` right-click/`onPressAndHold`; long-press guard; outside-click close; tests for menu open/close | Remove long-press, keep right-click + `...`; no data-path impact |
| R4 | Tooltip proliferation obscures touch targets or fires on long-press | Medium / Medium | Hover-only wrapper, 500 ms delay, 320 px max width, never on press; context menu owns long-press | Drop tooltips on compact layouts; keep `Accessible.name` |
| R5 | Now-playing predicate disagrees between views or matches prefetched tracks | Medium / High | One C++ `isCurrentTrack`, unit tests for key/MBID/fallback/paused, all views bind the same property; prefetch never current | Temporarily disable the indicator in the one divergent view; fix the single predicate |
| R6 | M11 transfer telemetry/`debrid.transfers` regression | Medium / High | Keep `debrid.transfers`/`debrid.transfer.updated`/`TransferStatusJSON` unchanged; add only `transfers.summary`/`transfers.updated`; run M11 tests | Remove the new hub from `router.go` wiring; popover falls back to a capability notice while M11 tests stay green |
| R7 | Tier 4 offline bypasses reciprocal seeding or leaks a signed URL/tracker passkey via command/debug/error surfaces | Low / Critical | Open every torrent/Debrid candidate through `OpenBestCandidate`/`OpenDebridPublicStream`; source-specific actions use `candidate_id` from the Go cache, never a QML URL; redact `candidate_id`/`stream_url`/`download_url`/`magnet_uri`/`trackers` in Debug Mode; sanitize all errors; tests scan secrets | Disable Tier 4 for `offline.pin` (Tier 1–3 only) with a capability notice; no data loss |
| R8 | Cancel races with pin completion and mutates a pinned row/temp file | Low / High | Per-scope mutex/cancel map; mark only `pending`/`downloading` as canceled; check `ctx.Err()` before each track; temp cleanup in `cleanup()`/`defer`; concurrency tests | Cancel becomes a no-op after completion; user retries; pinned rows are never mutated |

---

## 12. Open questions for the human architect

Each is binary with a recommended default. If unanswered before the executor reaches the item,
the recommended option is implemented.

| # | Question | Option A (recommended) | Option B | Why it matters |
| --- | --- | --- | --- | --- |
| Q1 | May a user-initiated offline download use Tier 4 (external addon/Debrid) sources? | **A: yes, on explicit user click only.** The resolver opens the candidate through existing seeding paths; no setting change. | B: Tier 1–3 only in M12; Tier 4 deferred until a dedicated setting/consent flow exists. | A fulfills the SPEC "Tiers 1–4" wording and fixes the observed no-op for external-only albums; B is more conservative about provider traffic. |
| Q2 | How should canceled tracks be persisted? | **A: keep unfinished rows as `error` with `last_error="canceled"`; keep completed tracks.** Canceled is an event-only status; retry re-pins the scope and resets those rows. | B: delete unfinished rows entirely; retry re-creates them from the current track list. | A preserves the scope's expected total (necessary to stop a partial album looking fully pinned) and avoids schema churn; B is simpler but loses the partial-scope identity and can make all remaining rows look pinned. A migration for a `canceled` status is rejected either way. |
| Q3 | When the same recording appears twice in a list, which row lights up? | **A: every row with the same canonical identity** (MBID/key, else artist+title). | B: only the first/queue-slot row; requires queue-position plumbing into every list. | A is consistent and cheap; B avoids duplicate highlights but adds per-view state and can mis-highlight after shuffle. |
| Q4 | What does the Transfers button do on a daemon without `transfers`? | **A: stay visible, show a disabled-stream notice, and still list offline downloads.** | B: hide the button entirely; offline downloads appear only in Album/Library. | A teaches the user why live telemetry is missing and keeps one discovery point; B is cleaner but hides local activity. |
| Q5 | Should "Download Offline from This Source" pin the exact chosen candidate? | **A: yes**, via the optional `candidate_id` looked up in the Go-side candidate cache and opened once. | B: always re-resolve the best source and only use the click as a hint. | A makes the menu truthful and testable without putting URLs in QML/command logs; B is simpler but can download a different codec/source than the one shown. |

---

## Appendix A — Source trace for the diagnosis

| Step | File:line | Observation |
| --- | --- | --- |
| UI click | `ui/qml/views/AlbumView.qml:345-350` | Button emits `pinOfflineRequested("album", mbid, tracksList())`; no local progress state |
| UI handler | `ui/qml/Main.qml:269-276` | `offline.pin` call; response ignored |
| Go expansion | `go/internal/app/discovery.go:236-333` | Album tracks expanded from catalog; `PinTracks` called synchronously |
| Offline manager | `go/internal/library/offline.go:670-833` | Per-track upsert/download; events at 735/760/777/795/821 |
| Byte progress | `go/internal/library/offline.go:1014-1040` | HTTP path emits every 250 ms; daemon path has no byte events |
| Emit | `go/internal/library/offline.go:1065-1071` | `m.emit("offline.progress", ev)` |
| Router | `go/internal/app/router.go:680-688` | Offline manager constructed with `func(...) { _ = r.Emit(...) }` |
| `Emit` | `go/internal/app/router.go:884-917` | Marshals and calls the capi emitter; drops only when stopped/nil |
| C ABI | `go/capi/bridge.go:69-83` | Copies to C strings and invokes the registered callback |
| C++ callback | `ui/cpp/core_bridge.cpp:318-335` | Copies to `QString`, queues to GUI thread |
| C++ event | `ui/cpp/core_bridge.cpp:375-399` | Emits `coreEvent` (and `prefetchUpdated` only for prefetch) |
| QML consumer | `ui/qml/Main.qml:711-714` | Calls `refreshOfflineAndNetworkState()`; no view reads the payload |
| Refresh | `ui/qml/Main.qml:101-105` | Full `offline.list` + `network.state.get` per progress event |
| Adapter | `go/internal/app/discovery.go:27,42` | `IncludeExternal=false`; `Tier <= TierPublicGroup` |
| Pinned state | `go/internal/library/offline.go:400-445` | Any pinned row currently adds its scope to `pinned_scopes`; the M12 fix requires every row pinned |

## Appendix B — Definition of done

The milestone is done only when all of the following hold:

1. `make proto-check` passes with no diff; the pin is still `f0301ed` and 66 RPCs.
2. `CGO_ENABLED=0 go build/test`, `go test -race`, `gofmt`, `go vet` pass.
3. `make core-lib` and the CMake build pass; `QT_QPA_PLATFORM=offscreen ctest` passes with zero
   QML warnings.
4. Clicking "Download for Offline" on an album shows "Starting download…" immediately,
   then live `4/12 • 38%`, per-track badges, and a final "Downloaded 12/12 ✓" or an actionable
   error with Retry.
5. Cancel stops the scope, keeps completed tracks, marks unfinished rows `error`/`canceled`, and
   removes temp/staging files; retry completes without duplicates and a partial/canceled album
   is never reported as fully pinned.
6. External-only albums download through Tier 4 through `peerpolisd` (no direct torrent engine),
   and failures degrade cleanly on older daemons.
7. PlayerBar shows `Buffering 64% • 2.4 MiB/s` when applicable; the Transfers popover lists
   user downloads, streams, prefetch and auto-cache distinctly; daemon rows have no cancel.
8. The current track is highlighted with an animated indicator in Search, Album, Artist,
   Library, Channels, Queue and Party; paused freezes it; prefetch never lights a row.
9. Right-click, `...` and long-press open the same context menu per target; copy actions route
   through Go commands and never leak secrets.
10. All icon buttons/transport/pills have the shared tooltip with shortcuts; tooltips do not
    appear on touch/long-press.
11. Commit went through the hooks; `build/hooks/post-commit-build.log` ends with
    "post-commit build OK" and both artifacts exist.
12. A track pinned through an album/liked/playlist scope can be removed from its TrackRow
    without leaving the badge lit; an album only shows "Pinned" when every current track is in
    its own album-scope map, and a Library saved-album card says "Offline" rather than "✓".
13. Source-specific download/copy actions send only a cached `candidate_id`; Debug Mode and the
    clipboard never contain a provider URL, tracker passkey or local path from those actions.

## Appendix C — Hostile review corrections (revision 1.1)

These are deliberate changes from revision 1.0; the body above is authoritative.

| # | Revision 1.0 problem | Revision 1.1 correction |
| --- | --- | --- |
| C1 | `offline.pin` accepted a full `candidate` object from QML, putting URLs/tracker credentials in command requests and Debug Mode. | `offline.pin`/`clipboard.source` accept only `candidate_id`; the router caches `stream.resolve` candidates (128 entries, 10 min, track-bound) and opens the cached candidate. |
| C2 | Debug Mode would have logged `candidate_id`, `stream_url`, `download_url`, `magnet_uri`, `trackers`, `local_path`, `file_path`. | All are added to `debuglog` sensitive keys; tests scan command/trace/ring-buffer output. |
| C3 | Tier 4 allowed a "direct HTTP addon URL" download, a reciprocity/secret grey area. | Every Tier 4 candidate is opened through peerpolisd; only loopback/file results are downloaded. |
| C4 | `AlbumView` checked the global `pinnedTrackKeys`, so individual/other-scope pins could make an album look complete and album Remove could delete nothing. | `offline.list` adds global `pinned_scope_tracks`; Album/Liked/Playlist buttons check their own scope map. |
| C5 | Track-row Remove used track scope even when the pin came from an album/liked/playlist scope, leaving the badge lit. | Track-row Remove is scope-agnostic (`track_key` only); album/liked/playlist Remove remain scope-specific. |
| C6 | Library saved-album card claimed "Offline ✓" without a tracklist to prove completeness. | Card shows "Offline" (no check) for any scope tracks, with a tooltip pointing to AlbumView. |
| C7 | The daemon `DownloadContent` path claimed byte progress without an implementation. | It explicitly emits indeterminate per-active-track progress (`percent:-1`, no fake speed) and count-based scope progress. |
| C8 | `AudioController` matched the current stream by `info_hash` alone, which can select a next-track prefetch sharing the torrent. | Match by `pieces_root`, else `info_hash + file_index`, excluding prefetch fallback rows. |
| C9 | PlayerBar error tooltip could show a raw resolver/daemon URL error. | `sanitizeBridgeError` maps stream/open/offline/clipboard errors to stable code+message before the ABI; `sourcesWarning`/provider errors sanitized. |
| C10 | Album/artist cards had no tracklist, so "Play All"/"Add All" could not work. | Main fetches `catalog.album`/`catalog.artist` for card actions; Download uses empty-track `offline.pin` expansion in Go. |
| C11 | Copy Magnet could copy a provider magnet with private tracker passkeys. | Magnet is rebuilt from the v1 info hash + title; `tr=` trackers are never copied. |
| C12 | Queue "Play Now" had no method for manual-queue rows. | Added `AudioController.playQueueItem(int)`; up-next keeps `jumpToUpNext`. |
