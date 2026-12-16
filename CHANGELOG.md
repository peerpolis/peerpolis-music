# Changelog

All notable changes to PeerPolis Music are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.133.0] - 2026-12-16

### Milestone

- [UI M96 — Progressive Artist & Album Streaming Load, Non-Blocking Artwork Pipeline & Similar Artist Portraits](SPEC.md#ui-milestone-96-progressive-artist--album-streaming-load-non-blocking-artwork-pipeline--similar-artist-portraits)

### Added

- Progressive, cancellable catalog streaming for Artist and Album pages:
  `EntityIDRequest` now accepts additive `progressive` and `view_token`
  fields, `catalog.artist` / `catalog.album` return Stage 1 immediately, and
  background enrichment streams `catalog.artist.patch` (`popular_tracks`,
  `popular_availability`, `enrichment`, `similar_artists`,
  `similar_artist_avatar`, active-`albums`-first `album_cover`, `done`) and
  `catalog.album.patch` (`header`, `cover`, `availability`, `done`).
- `catalog.cancel` command plus automatic per-slot job superseding in
  `Router`; `Router.Stop()` cancels active progressive contexts and waits for
  all background goroutines to finish.
- Similar Artists ("Fans Also Like") now receive circular portraits through
  `EnricherSuite.ResolveArtistPortraitURL` and cache-only
  `LookupCachedArtistPortraitURL`, strictly honoring `DeezerEnabled`,
  `TheAudioDBEnabled` and `FanartTVEnabled`; already-cached portraits populate
  immediately without extra HTTP.
- `ArtworkCache.LookupCached` (zero-HTTP disk check), `WithNegativeCache`
  24 h negative cache for permanent 404/410/invalid-image misses (transient
  5xx/429/timeouts are never negative-cached), and a bounded 6 s per-image
  fetch timeout.
- `MusicBrainzClient.GetAlbumWithProgress` for early album `header` emission
  while a cold release tracklist waits on the MusicBrainz rate limit.
- `JsonListModel.patchItemById` for flicker-free in-place row updates via
  `dataChanged` without `modelReset`, scroll jump, or focus loss.
- Progressive QML states in `ArtistView` and `AlbumView`: Stage 1 discography
  and tracklist render immediately, inline popular skeleton replaces a false
  "No popularity data" message while ListenBrainz is in flight, and hint
  artwork is preserved until enriched paths arrive.

### Changed

- `EnricherSuite.EnrichArtist` runs TheAudioDB, Fanart.tv, Last.fm and Deezer
  concurrently with 4 s per-provider sub-contexts and deterministic merging.
- `fetchDeezerArtistPortrait` queries `limit=3`, verifies normalized artist
  names to reject homonyms, caches the resolved URL for 7 days, and prefers
  `picture_big`/`picture_medium`/`picture_xl`.
- `Main.qml` calls `artistView.leaveView()` (mirroring `albumView.leaveView()`)
  when leaving or switching the `Artist` route, cancelling the active job.

### Fixed

- Artist pages no longer block 10–30+ s on sequential ListenBrainz/enricher
  calls, portrait/banner downloads, hidden-tab Cover Art Archive barriers, or
  availability annotation; album pages no longer block on Cover Art Archive
  500 px downloads or availability annotation, and the 500 px cover fetch now
  starts in parallel with the MusicBrainz request.
- Missing Cover Art Archive covers no longer re-trigger slow 404 requests on
  every visit; exact disk lookups and negative caching skip them instantly.
- Similar artist portraits no longer mismatch homonymous artists with
  different names, and protected legacy synchronous `catalog.artist` /
  `catalog.album` callers remain unchanged and fully compatible.

### Verification

- `TestM96ArtworkNegativeCacheAndLookupCached`,
  `TestM96ParallelEnrichersAndDeezerPortraitMatch`,
  `TestM96ProgressiveArtistReturnsFastBeforeSlowCoversAndStreamsPatches`,
  `TestM96ProgressiveAlbumStartsCoverInParallelAndStreamsAvailability`,
  `TestM96ProgressiveCancellationPreventsStalePatches`,
  `TestM96ProgressiveStopCancelsActiveJobs`,
  `TestM96SimilarArtistsPopulatePortraitsRespectingDeezerToggle`,
  `TestM96Ui::patchItemByIdUpdatesInPlaceWithoutModelReset`,
  `TestM96Ui::artistViewStreamsDiscographyCoversAndSimilarPortraits`,
  `TestM96Ui::albumViewStreamsHeaderCoverAndAvailabilityInPlace`; three
  consecutive green runs of `m96_ui`, `m15_ui`, `m15_navigation`, `m23_ui`,
  `m77_ui`, `m80_ui`, `m94_ui`, `m95_ui`, `m24_ui`, `m24_1_ui`, `m76_ui`,
  `m87_ui`; `CGO_ENABLED=0` Go tests and `-race` targeted suites; `go vet`;
  `make cache-status`, `make proto-check`, `make version-check`,
  `make release-check`, `make verify`.

## [0.132.0] - 2026-12-16

### Milestone

- UI Milestone 92.1 — End-to-End Debrid Album Scope Resolution & Zero-Local-BEP9 Cloud Handoff
  ([SPEC.md §8 UI M92.1](SPEC.md#ui-milestone-921-end-to-end-debrid-album-scope-resolution--zero-local-bep9-cloud-handoff)).

### Added

- Additive migration `032_debrid_cloud_scope_mode.sql` and persisted `scope_mode` on `debrid_cloud_jobs` (`""` legacy, `"explicit"`, `"all"`, `"match_album"`): explicit full-discography `cache_all: true` jobs persist `all` and submit every audio file; deferred album jobs persist `match_album` and never widen blindly to a discography.
- `ResolveAlbumCloudFiles` shared helper plus zero-network `AlbumSourceResolver.CachedInspectFiles` (in-memory inspect map, persisted `InspectCache`, verified `MetaInfoCache`): single-album torrents select every audio file (including `01.flac..N.flac` and non-Latin titles), while multi-album discographies only ever select the target album's matched files; an absent album returns `ErrCloudNoAlbumInDiscography`, deletes the waiting remote torrent and fails cleanly with `no_album_in_discography`.
- `CloudTorrentStatus.ProviderFiles`, `DebridFileEntry.ProviderFileID`, the optional `DebridCloudFileSelector` interface and provider-side file lists for Real-Debrid, TorBox, AllDebrid and Generic; Real-Debrid's `GetCloudTorrentStatus` no longer double-fetches `/torrents/info`, selects directly from the already-fetched file list and re-reads once so instant-cached torrents transition straight to ready, and `SelectCloudTorrentFiles` selects exact provider ids.
- Explicit `auto_download_after_cache` semantics: an explicit user submit (`origin = "user"`, e.g. **Download via Debrid** with auto-download pre-checked) always honors its intent despite the global `false` default, while background origins (`playback_auto`, `local_warm`) stay gated by the global setting.

### Fixed

- `"This album's files could not be resolved from the source. Refresh the sources and try again."` (`scope_unresolved`) is gone for uninspected and locally un-inspectable releases: Choose Sources submissions resolve the exact matched files from the live session, fall back to the zero-network local inspection cache, or defer to the provider's server-side file list (`scope: "provider_resolve"`). Partial-merge source-id collisions (reused `src_54`) fall back to `SourceByHash` while unknown source ids still return `scope_unresolved`; single-file FLAC+CUE images are rejected with `single_file_image` and hidden from the Debrid action.
- Local BEP 9 timeouts and zero-peer torrents no longer block Debrid cloud submission or ready-job handoff: `submitJob` bounds the local probe to 8 s and submits provider-side when the daemon is connected, `pollJob` resolves the album selection from the provider's file list, and `runHandoff` uses the persisted `SelectedFiles` directly with zero local BEP 9 (falling back to the provider file list when empty). `markReady` retains `firstNonEmpty(status.TorrentID, job.RemoteTorrentID)`.
- Three-tier provider file matching (normalized relative path + size, normalized basename + size, canonical index + audio extension) eliminates `CD1/01.flac` vs `CD2/01.flac` multi-disc collisions and `resolveCloudLink` verifies `links[0].FileIndex == selected.Index`; handoff track matching now uses `MatchAlbumTracksWithTorrentName` with a single-album numeric-prefix pairing fallback and a 100-track cap.
- `AlbumSourcesDialog.qml`: cached-but-uninspected rows open the Debrid confirmation instead of silently doing nothing, uninspected/failed confirmations show `"Track list will be resolved via <provider> before caching"` instead of `"0 of N tracks matched"`, and `source_expired` / `no_album_in_discography` / `single_file_image` map to specific actionable copy.

### Verification

- `TestM92_1UninspectedSourceSubmitsWithProviderScope`, `TestM92_1FailedInspectSourceSubmitsWithProviderScope`, `TestM92_1ExplicitUserAutoDownloadHonoredDespiteGlobalDefaultFalse`, `TestM92_1PartialMergeSourceIDCollisionFallsBackByHash`, `TestM92_1RealDebridZeroLocalPeersEndToEnd`, `TestM92_1ProviderScopeRespectsM58DiscographySafety`, `TestM92_1CacheAllPersistsAndSubmitsDiscography`, `TestM92_1MultiDiscMatchProviderFileAvoidsCollision`, `TestM92_1SingleAlbumNumberedFilesMatchAndHandoff`, new `test_m92_ui` cases, `go test -race -count=3 ./internal/library ./internal/resolvers ./internal/app -run 'TestM(19|32|33|58|91|92)'`, `m92_ui` + `m91_ui` + `m58_ui` + `m33_ui` + `m22_dialog_ui` + `m24_1_ui`, `CGO_ENABLED=0` build, `gofmt`/`go vet`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

## [0.131.0] - 2026-12-16

### Milestone

- [UI M95 — Responsive Desktop Layout, Wrapping View Toolbars, TrackRow Adaptation & Non-Overflowing PlayerBar](SPEC.md#ui-milestone-95-responsive-desktop-layout-wrapping-view-toolbars-trackrow-adaptation--non-overflowing-playerbar)

### Fixed

- Non-maximized and sub-FullHD desktop windows (`760`–`1366 px`) no longer
  clip list content behind the right drawer: `LibraryView` header actions,
  sub-tabs, Liked Songs toolbar and playlist header actions, `TransfersView`
  tabs/filters/bulk actions, and the `AlbumView`/`ArtistView` metadata and
  action rows now wrap with `Flow` layouts, and narrow heroes stack the cover
  or avatar above metadata.
- `TrackRow` clips to its bounds, adapts title/duration widths below `420 px`
  and folds its availability pill into the row accessibility name; external
  pin-kind/provenance badges hide below `560 px` so track lists keep their
  Like, duration and overflow controls inside the center pane.
- `TagView` sets `contentWidth: availableWidth` and clips overflowing content.
- `TopBar` compresses the daemon status pill below `600 px` and collapses the
  right-drawer toggle to an icon button below `520 px`, preserving full
  accessible names and tooltips.
- `PlayerBar` no longer overflows or overlaps across desktop widths: the left
  zone is clamped to `160..270 px` with restore/continuity chips moved to the
  right status strip, the center zone keeps a `215 px` minimum, and the right
  zone is split into a two-row `ColumnLayout` with a bounded elided source chip
  and width-gated seeding/visibility telemetry.

### Added

- Smart shell breakpoints in `Main.qml`: the left sidebar auto-collapses to the
  `72 px` icon rail when the projected center pane falls below `580 px`
  (preserving manual toggling and auto-restoring on widen), `rightDrawer` uses
  `256 px` below `1100 px`, `SettingsSubSidebar` uses `184 px` below `1200 px`,
  and the center pane enforces `Layout.minimumWidth: 320`.
- `PlayerBar` overflow control: `playerMoreControlsButton` (`more_vert`) at
  `720..1119 px` opens the anchored `playerMoreControlsMenu` above the bar
  with Transfers (narrow only), Playback speed, Sleep timer, Equalizer,
  Sources & Telemetry, Local Files, Synced Lyrics, Fullscreen Lyrics and Your
  Devices; all 13 direct controls remain visible at `>= 1120 px` (including
  `1280 px`). Added schema-v2 HintRegistry entries and updated the TopBar
  drawer toggle hint.

### Verification

- `TestM95Ui::libraryLikedSongsNeverClippedBehindRightDrawer`,
  `TestM95Ui::viewsDoNotOverflowHorizontallyWhenNarrow`,
  `TestM95Ui::playerBarNeverOverflowsAcrossDesktopWidths`,
  `TestM95Ui::playerBarOverflowMenuWorksAtMediumWidth`,
  `TestM95Ui::shellAutoCollapsesLeftSidebarWhenCenterSqueezed` (all proven
  failing on pre-fix `main`), plus three consecutive green runs of `m95_ui`,
  `m94_ui`, `m93_ui`, `m90_ui`, `m89_ui`, `m87_ui`, `m72_ui`, `m64_ui`,
  `m24_ui`, `m24_1_ui`, `m76_ui`, `m16_focus`, `m15_ui`, `m31_ui`, `m80_ui`,
  `make cache-status`, `make proto-check`, `make version-check`,
  `make release-check`, `make verify`.

## [0.130.0] - 2026-12-16

### Milestone

- [UI M94 — Statistical Auto-Radio Overhaul & YouTube Music Automix Provider](SPEC.md#ui-milestone-94-statistical-auto-radio-overhaul--youtube-music-automix-provider)

### Added

- Real MetaBrainz Labs similarity for ListenBrainz (`/similar-artists/json` and
  `/similar-recordings/json` with plural `artist_mbids`/`recording_mbids`,
  normalized raw scores, live `algorithm` fallback and 24 h working-algorithm
  cache), fixing the defunct `/1/similarity/artist/` route for Auto-Radio and
  Artist Similarity.
- Multi-provider statistical radio fusion: ListenBrainz Labs similar recordings
  and artists, optional authenticated ListenBrainz LB Radio (token only in the
  `Authorization` header, never cached), Deezer public radio/related/top tracks
  (no API key), Last.fm similar tracks/artists/top tracks, and Core M45 YouTube
  Music `RDAMVM` automix via the new proto mirror pin (`GetYouTubeAutomix`,
  preserving `youtube_video_id` for exact playback).
- Bounded 2-hop graph-walk radio sessions with deterministic scoring (mode hop
  decay, provider consensus boost, availability tie-break), artist cooldown and
  per-batch caps, base-title dedupe, 30-play history with >24 h relaxation, and
  infinite refill expansion (≤4 s / ≤6 provider calls per refill).
- New `radio.setMode` (`focused`/`balanced`/`discovery`) and in-memory
  `radio.feedback` (`skip_early`/`completed`/`liked`/`thumbs_down`) commands,
  with additive `mode`, `providers_used`, `degraded_reason` fields on radio
  batches.
- Tag-coherent offline/provider-outage fallback through the UI M80
  `HashtagStore` (`offline_tag_radio` / `providers_unavailable_tag_fallback`)
  and honest `no_similar_tracks` degradation instead of unrelated liked songs.
- `PlayerBar` radio badge/stop tooltip & accessibility, `QueuePanel` radio header
  with provider attribution, degraded warning and mode segmented control, and
  `Main.qml` warning/empty-track toast feedback; new schema-v2 HintRegistry
  entries and Settings help copy for ListenBrainz/Deezer/Last.fm enrichment.
- C++ `AudioController` exposes `radioMode`, `radioProvidersSummary`,
  `radioDegraded`, `radioWarning`, `setRadioMode()`, early-skip and natural
  completion feedback hooks.

### Changed

- `DeezerEnabled` now defaults to `true` for fresh installs (public metadata,
  no API key); a persisted `deezer_enabled: false` setting remains respected.
- HTTP errors and radio warnings redact query secrets/API keys and tokens; the
  rate limiter adds host intervals for Labs, Deezer and Last.fm and supports
  custom `RequestOptions` headers.
- Local FTS5 radio matching filters to verified normalized/featured artist
  matches, eliminating unrelated substring hits.

### Verification

- `TestM94ListenBrainzUsesLabsSimilarEndpointsWithAlgorithmFallback`,
  `TestM94RadioTrackSeedUsesSimilarRecordingsAndMultiProviderFusion`,
  `TestM94RadioGraphWalkRefillsBeyondFirstHopAndAppliesFeedback`,
  `TestM94RadioOfflineUsesHashtagCoherenceAndNeverDumpsRandomLikedSongs`,
  `TestM94RadioYouTubeAutomixProviderGatesAndPreservesVideoID`,
  `TestM94RadioSecretRedaction`,
  `TestM94RadioLocalSearchFiltersUnrelatedArtists`,
  `TestM94DefaultSettingsEnableDeezerButRespectPersistedFalse`,
  `TestM94RadioCommandsModeFeedbackAndDegradedFields`,
  `TestM94ResolverPrefersExplicitYouTubeVideoID`,
  `TestAudioController::m94RadioMetadataModeAndEarlySkipFeedback`, offscreen
  `m94_ui`, `audio_controller`, `m24_ui`, `m24_1_ui`, `m76_ui`, `m87_ui`,
  `m93_ui`, `m80_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.

## [0.129.3] - 2026-12-16

### Fixed

- Wheel-driven value changes for playback speed, sleep-timer presets and
  volume are rate-limited per control to one step per 100 ms on both
  PlayerBar and NowPlayingSheet. Rapid trackpad, smooth-scroll or OS-inertia
  wheel bursts still accept the first event immediately, then ignore further
  events on that control until the interval elapses (the event is still
  consumed so the menu/scroll view does not react), keeping the speed button
  (±0.10×), speed rows (±0.10×), timed sleep rows (±5 min) and volume sliders
  (±0.05) controllable.

### Verification

- New offscreen `TestM93Ui::wheelGesturesRateLimitRapidRepeats` sends rapid
  bursts without settling to PlayerBar's speed button, speed row, sleep row
  and volume slider, asserting a single step per burst and the next accepted
  step after the cooldown; `sheetParity` now also bursts the Now Playing
  sheet sleep row, speed row and volume slider. Existing `m93_ui`, `m87_ui`,
  `m64_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.

## [0.129.2] - 2026-12-16

### Fixed

- Mouse-wheel gestures now work reliably on real wheel, touchpad and
  smooth/high-resolution scroll devices: the comfort controls use non-button
  `MouseArea` overlays that read both `angleDelta` and `pixelDelta` instead of
  `WheelHandler`, so the wheel adjusts the speed button (±0.10×), speed popup
  rows (±0.10× except the fixed 1.00× slot), sleep popup timed rows (±5 min),
  the player-bar volume slider (±0.05 with unmute and save), and the Now
  Playing sheet volume slider (±0.05 with unmute), on both surfaces.

### Verification

- Extended offscreen `test_m93_ui` with pixelDelta-only wheel events (the
  path that failed on the pre-fix tree), sleep-row wheel assertions for
  PlayerBar and NowPlayingSheet, and Now Playing sheet volume-wheel coverage;
  `m93_ui`, `m87_ui`, `m64_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`,
  `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.129.1] - 2026-12-16

### Milestone

- UI Milestone 68.1 — Visible Quit Confirmation From the Tray, Hidden-Window
  Quit & Ctrl+Shift+Q Quit Shortcut
  ([SPEC.md §8 UI M68.1](SPEC.md#ui-milestone-681-visible-quit-confirmation-from-the-tray-hidden-window-quit--ctrlshiftq-quit-shortcut)).

### Fixed

- Tray **Quit** while music is playing or downloads are active no longer opens
  an invisible confirmation dialog on a hidden main window: `Main.requestDesktopQuit()`
  surfaces the main window first (closing fullscreen lyrics, hiding the mini
  player and raising/activating the window) and opens `DesktopQuitDialog` only
  when it is not already open. Playback and downloads keep running until the
  user confirms; **Keep running** leaves the now-visible window open.

### Added

- Application-local **Ctrl+Shift+Q** shortcut (`quitApp` registry entry under
  Help, label "Quit PeerPolis Music") that runs the same quit flow from the
  main window, mini player and fullscreen lyrics: it asks before stopping
  playback/downloads and never merely hides the window to the tray. It works
  while typing, in dialogs and over focused controls; it is not an OS-global
  hotkey.

### Changed

- MPRIS `Quit` is routed through `DesktopIntegration::requestQuit()` (emitting
  `quitRequested`) instead of calling `QCoreApplication::quit()` directly, so
  every explicit quit reaches the QML-owned flow.
- The Play Queue drawer no longer uses Ctrl+Shift+Q as an alternate shortcut
  (now Ctrl+Shift+Q quits the app); it keeps Ctrl+Q, and on macOS uses
  Cmd+Option+Q because Cmd+Q is the OS quit and Cmd+Shift+Q is the new in-app
  quit shortcut.

### Verification

- New failing-first `TestM68Ui::trayQuitWithPlaybackShowsConfirmationOnHiddenWindow`
  and `TestM68Ui::hiddenWindowMiniPlayerAndFullscreenClosedBeforeQuitDialog`,
  new `TestM16Shortcuts::quitShortcutQuitsThroughFlow` and
  `TestM16Shortcuts::quitShortcutRegistryAndHelpSection`, and
  `TestM68TrayActionsAndMiniPlayer::desktopIntegrationRequestQuitEmitsSignal`;
  updated shortcut registry counts (37 entries, 27 global, Help has 3 rows);
  existing `m68`/`m16`/`m15`/`m81`/`m72`/`m24`/`m24_1` suites,
  `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.129.0] - 2026-12-15

### Milestone

- UI Milestone 93 — Playback Comforts Presets: Editable Sleep/Speed Rows,
  End-of-Album Sleep Timer, Wheel & Middle-Click Controls
  ([SPEC.md §8 UI M93](SPEC.md#ui-milestone-93-playback-comforts-presets--editable-sleepspeed-rows-end-of-album-sleep-timer-wheel--middle-click-controls)).

### Added

- Persisted sleep-timer and playback-speed preset slots in Go
  `PlaybackSettings` (`sleep_preset_minutes`, four slots defaulting to
  15/30/60/90 min, ±5 min, clamped 5..720; `speed_preset_values`, eight slots
  defaulting to 0.50/0.75/0.90/1.00/1.25/1.50/1.75/2.00, ±0.05×, clamped
  0.5..2.0 with the 1.00× slot fixed), edited through
  `playback.comforts.presets.adjust` / `.reset` with `settings.updated`
  notifications.
- Sleep-timer **End of album** mode in Go and `AudioController` (stops at the
  linear album boundary using equal `album_mbid` or normalized album
  title + artist, including queue end and repeat wraparound).
- Hover-revealed `+`/`-` mini buttons on editable sleep and speed rows, wheel
  editing ±0.10× on speed rows (slot 1.00× ignores wheel), middle-click reset
  on editable rows, middle-click on the sleep button (Sleep off) and speed
  button (1.00×), wheel on the speed button (±0.10×), and wheel on the
  player-bar volume slider (±0.05, unmute + save, disabled while casting).
- HintRegistry v2 pattern entries for all eight new edit-button prefixes.

### Changed

- Both PlayerBar and NowPlayingSheet sleep/speed popups now render editable
  persisted preset rows: the sleep menu gains `End of album` and the 90 min
  default slot, the speed menu gains the 0.90× default slot, and checked rows
  follow the live core state exactly.

### Verification

- New Go tests `TestM93SleepPresetAdjustResetClampAndPersist`,
  `TestM93SpeedPresetAdjustClampFixed1xAndPersist`,
  `TestM93SleepTimerEndOfAlbumModeAndExclusiveSelector`; C++
  `TestAudioController::TestM93EndOfAlbumStopsAtAlbumBoundary`,
  `TestM93EndOfAlbumContinuesWithinSameAlbum`,
  `TestM93PresetSettingsApplyAndShortcuts`; offscreen `test_m93_ui`; existing
  `m87_ui`, `m64_ui`, `m24_1_ui`, `audio_controller`, `CGO_ENABLED=0`,
  `-race`, `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.128.0] - 2026-12-15

### Milestone

- UI Milestone 87.3 — Filled Material Symbols Variant (FILL=1) for
  Active-State Icons
  ([SPEC.md §8 UI M87.3](SPEC.md#ui-milestone-873-filled-material-symbols-variant-fill1-for-active-state-icons)).

### Added

- Second bundled static subset `MaterialSymbolsRoundedFilled.ttf` (FILL=1,
  2,124 bytes, family `Material Symbols Rounded Filled`) built from the same
  pinned Google variable font for the active-state names whose outline and
  filled forms differ (`favorite`, `star`), bringing the total font payload
  to 30,980 bytes (~30.3 KB).
- Frozen `MaterialCodepoints.fillable` name map, a second `FontLoader` in
  `IconFont` (`filledReady`/`filledFamily`) and `Icon.filled: bool`, which
  selects the filled family only for fillable names and falls back to the
  unfilled family otherwise (missing filled font included).
- `scripts/regen-icon-font.sh` / `scripts/icon_font_build.py` now rebuild both
  subsets from the pinned upstream variable font, validate fillable names
  against the map, and rename the filled family; `PROVENANCE.txt` records the
  second artifact and the 2026-12-15 human decision.

### Changed

- Like hearts (track row, player bar, Now Playing sheet) and the rating
  dialog stars render `favorite`/`star` with `filled: <active state>` instead
  of toggling between two names that share one codepoint — the active state
  now shows the filled shape in addition to `Theme.accent`; colors,
  accessibility strings and trigger handlers are unchanged, and the
  smart-playlist `star` badge stays unfilled.

### Fixed

- None claimed.

### Verification

- New `TestM87Ui::filledVariantIsBundledAndLockstep` (filled family
  registered under offscreen and distinct from the unfilled family, every
  fillable name has a glyph in the filled qrc subset and its outline differs
  from the unfilled form, `Icon.filled` selects the family only for fillable
  names) plus the full existing `TestM87Ui` suite, `m64_ui`, `m24_ui`,
  `m24_1_ui`, `m76_ui`, `m22_dialog_ui`, `m23_ui`, `m16_*`, `m15*`,
  `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.127.2] - 2026-12-15

### Milestone

- UI Milestone 72.2 — Settings Body Section Order Matches the Submenu Order
  ([SPEC.md §8 UI M72.2](SPEC.md#ui-milestone-722-settings-body-section-order-matches-the-submenu-order)).

### Fixed

- The Settings body now renders its sections in the same order as the
  `settingsSections`-driven submenu: the Desktop Integration heading
  (`settingsSection_desktop`) and `DesktopSettingsSection` card moved above the
  Keyboard Shortcuts Reference card, so the body order ends `cache, desktop,
  shortcuts, diagnostics` matching the submenu. The other 13 indexed sections
  already matched; the `settingsSections` array, submenu, anchors, bindings,
  search and deep links are unchanged.

### Verification

- New `TestM72Ui::settingsBodyOrderMatchesSubmenuOrder` collects the
  `settingsSection_*` heading anchors, maps their laid-out positions into
  `SettingsView` and asserts the ascending id list equals `settingsSections`
  (fails on the pre-fix tree with `shortcuts, diagnostics, desktop`), plus the
  full `TestM72Ui` suite, `m72_ui`/`m24_ui`/`m24_1_ui`/`m76_ui`/`m87_ui`/
  `m15_ui`/`m15_navigation`, `CGO_ENABLED=0` Go build, `gofmt`/`go vet`,
  `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.127.1] - 2026-12-15

### Milestone

- UI Milestone 87.2 — Collapsed `contentItem: Item` Buttons: Restored
  Implicit Sizing for Play/Follow Actions
  ([SPEC.md §8 UI M87.2](SPEC.md#ui-milestone-872-collapsed-contentitem-item-buttons--restored-implicit-sizing-for-playfollow-actions)).

### Fixed

- Eleven icon+label buttons collapsed by the UI M87 sweep render at their
  intended pill size again: the bare `Item` wrapper (no implicit size;
  `anchors.fill` never propagates one) is removed and the `RowLayout` is the
  `contentItem` directly, with the horizontal insets moved onto the control's
  `leftPadding`/`rightPadding` (the player-bar party-badge pattern). Affected
  views: ArtistView (Play Top Tracks, Follow — the reported defect), AlbumView
  (Play, Shuffle, Favorite), ChannelsView (Play Release), LibraryView
  (Offline Only, Play All, Shuffle, the playlist pill, the playlist Play
  button) and GroupsView (selected-group Listening Party). objectNames,
  accessibility strings, tooltips, state bindings, handlers, colors and
  backgrounds are unchanged; labels now elide so long translations still fit.
  Sized controls (the compact settings button, the group-card party badge, the
  touch-target transports) are untouched.

### Verification

- New `TestM87Ui::collapsedButtonsRenderWithImplicitSize` (ArtistView through
  the m23 harness; content-driven sizes and label containment — on the pre-fix
  tree the buttons measured 16×12 with the label overflowing them) and
  `TestM87Ui::noUnsizedBareItemContentItem` (source gate naming all twelve
  sites on the pre-fix tree, empty on purpose-built wrappers exempt) — plus
  the full existing `TestM87Ui` suite, `m23_ui`, `m24_ui`, `m24_1_ui`,
  `m76_ui`, `m64_ui`, `m16_*`, `m22*`, `m15*`, `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.

## [0.127.0] - 2026-12-15

### Milestone

- UI Milestone 72.1 — Settings Submenu, Search & Section Picker Scroll
  Navigation Fix
  ([SPEC.md §8 UI M72.1](SPEC.md#ui-milestone-721-settings-submenu-search--section-picker-scroll-navigation-fix)).

### Fixed

- Settings navigation (sub-sidebar sections, search results, and the
  `"Jump to a setting"` section picker) no longer snaps back to the top after
  the post-layout `Qt.callLater` re-anchor: `SettingsView` now maps targets
  into the scrolled content canvas (`flick.contentItem`) instead of the
  stationary viewport (`flick`), clamps every target to
  `[0, Math.max(0, contentHeight - height)]`, and guards queued re-anchors with
  a `jumpGeneration` token so manual scrolling or newer jumps always win.
- Clicking a Settings search result scrolls directly to the matched control
  (falling back to `settingsSection_<section>` if the node is hidden or gone)
  while updating `activeSection`; re-selecting the active section in the
  section picker now routes through `openSectionForced` so it scrolls back to
  that section, while non-forced route re-application still preserves the
  reading offset; `contentScroll` and `SettingsSubSidebar`'s `menuScroll` bind
  `contentWidth: availableWidth` so vertical scrollbars never cause horizontal
  overflow.

### Verification

- Failing-first `TestM72Ui::jumpToScrollsAndStaysAtSectionAfterLayoutSettle`,
  `TestM72Ui::subSidebarClickNavigatesSettingsView`,
  `TestM72Ui::searchResultClickScrollsToMatchedControl`, and strengthened
  `TestM72Ui::backToTopButtonAndScrollReset` (all failing on the pre-fix tree)
  plus `m72_ui`, `m24_ui`, `m24_1_ui`, `m76_ui`, and `m87_ui` (3 consecutive
  runs), `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.126.1] - 2026-12-15

### Milestone

- UI Milestone 87.1 — Sleep/Speed Popup Placement Above the Button &
  Right-Aligned Check Marks
  ([SPEC.md §8 UI M87.1](SPEC.md#ui-milestone-871-sleepspeed-popup-placement-above-the-button--right-aligned-check-marks)).

### Fixed

- The sleep-timer and playback-speed popups open anchored above the button
  that spawned them, on both the player bar and the Now Playing sheet,
  instead of at the parent-layout origin covering the button. This Qt build's
  popup positioner only slides a popup to fit the window (it still covered the
  button), so the shipped path is the SPEC fallback's explicit negative-y
  offset — `menu.popup(button, 0, -menu.implicitHeight)` — stable because the
  Instantiator builds the menu items eagerly.
- The checked rate/minutes item shows its check mark at the item's right edge
  (Material `check`, accent-colored, `*_check` objectName) instead of the
  stock left indicator overlapping the replaced label; the delegate's
  `contentItem` is a padded `Label` reserving the check lane so the label and
  the mark never intersect.

### Verification

- New `TestM87Ui::popupOpensAboveButton` (player bar at its real height at the
  window bottom; menu bottom ≤ button top with horizontal overlap, all four
  buttons) and `TestM87Ui::checkedMarkIsRightAlignedAndNeverOverlapsLabel`
  (check in the item's right half, label lane ending before the check, all
  four menus) — both failing on the pre-fix tree — plus the full existing
  `TestM87Ui` suite, `m64_ui`, `m24_ui`, `m24_1_ui`, `m76_ui`, `m22_dialog_ui`,
  `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.126.0] - 2026-12-15

### Milestone

- UI Milestone 92 — Album Choose Sources First-Class Debrid Download UX & Album-Level Internet Archive Resolution
  ([SPEC.md §8 UI M92](SPEC.md#ui-milestone-92-album-choose-sources-first-class-debrid-download-ux--album-level-internet-archive-resolution)).

### Added

- Dedicated footer **`Download via Debrid`** button (`albumSourcesDownloadDebrid`, Material Symbols `cloud_download` icon, `Accessible.name`/description, `HoverToolTip`, HintRegistry schema-v2 entry) beside the primary album-source action: visible for every Debrid-eligible v1 torrent across `cached`, `not_cached`, `unknown`, `rate_limited` and `provider_unsupported` (Real-Debrid); a cached release starts the Debrid download immediately, an uncached/unknown/provider-unsupported release opens the inline confirmation with the new `debridConfirmAutoCheck` checkbox pre-checked (`true`) so caching auto-downloads without reopening the dialog, and a row already `queued`/`downloading` shows a disabled `Caching on Debrid…` label pointing at Transfers.
- Explicit `delivery_mode` (`""`/`"auto"`/`"torrent"`/`"debrid"`) on `offline.pin` (`OfflinePinRequest.DeliveryMode`): `"auto"` preserves the historical cached-Debrid-else-BitTorrent routing, `"torrent"` forces `DeliverySwarm` even when the release is cached, and `"debrid"` forces the Debrid handoff for every matched candidate using the source provider or the highest-priority configured one, rejecting cleanly with `debrid_disabled` / `no_v1_hash` / `invalid_argument`; `AlbumSourcesDialog` → `AlbumView` → `Main` forward the mode and the primary footer action relabels to **`Download via BitTorrent`** on seeded torrents so the two adjacent buttons are never ambiguous.
- Session-scoped `debrid.cloud.submit`: additive `source_session_id` + `album_source_id` resolve the exact matched `ScopeFiles` straight from the live source session (`scope: "session"`, deterministic file order) whenever `files`/`track_candidate_ids` are absent — the dialog no longer silently widens an unscoped request to `cache_all: true`; missing sessions answer `source_expired` and unknown sources `scope_unresolved`.
- Real-Debrid's permanently disabled `/torrents/instantAvailability` endpoint (HTTP 403 `disabled_endpoint`, error code 37) is detected once per session via a status-aware provider HTTP helper, cached in an atomic per-provider flag (`ErrDebridInstantCheckUnsupported`) and short-circuited on every later check; the album row reports the truthful `Debrid: ready (no instant check)` copy with a tooltip explaining the release stays fully downloadable, `albumDebridFinalStatus` maps an all-unsupported ledger to `debrid_status: "unavailable"` + `debrid_check_reason: "provider_unsupported"`, and the row `Cache on Debrid & Download` affordance now also appears on `unknown` and `provider_unsupported` rows whenever Debrid is enabled.
- Album-level Internet Archive resolution (`ResolveArchiveAlbumSources`, `archive_album.go`): at most 3 targeted album queries (creator-scoped, mediatype-scoped, artist+album fallback, early stop at 6 clean items), up to 6 `GetArchiveItem` fetches at bounded concurrency 3, `original` vs `derivative` format deduplication per logical track respecting the quality profile (lossless originals under `highest`, OPUS/OGG/MP3 under `balanced`/`fastest`), synthetic matchable paths from ID3 `disc_no`/`track_no`/`title` for cryptic names, full-tracklist matching via UI M91's `MatchAlbumTracksWithTorrentName` plus Archive artist/duration guards, and unrelated tribute/live decoy rejection — yielding up to 3 `ready` `DeliveryArchive` rows with complete `TrackCandidates`.
- The Archive pass runs in its own dedicated parallel goroutine inside the album-source provider batch (like YouTube Music), never competing for Torznab's 8-call budget, emitting `AlbumSourcesProgress` `phase: "provider"` for `archive_org`, appending its rows before ranking, and at least one matched Archive album survives the top-20 source cap by swapping the lowest-ranked plain torrent tail entry.
- `normalizeArchiveToken` now NFD-folds diacritics (sharing the `normalizeText` chain) and keeps non-ASCII letters, so accented and non-Latin track/album titles match in both single-track and album-level Archive searches.

### Fixed

- Real-Debrid users no longer lose every Debrid action on `unknown` rows: the dedicated footer button and the truthful state line make the release downloadable via Debrid even though the provider no longer answers instant checks.
- High-volume Torznab feeds no longer silently starve Internet Archive out of the album Choose Sources dialog nor push a matched Archive album out of the top-20 cap.

### Verification

- `TestM92OfflinePinRespectsExplicitDeliveryModeAndSessionDebridSubmit`, `TestM92RealDebridDisabledInstantEndpointMapsToUnsupported`, `TestM92ArchiveAlbumSourcesMatchesFullTracklistAndNeverStarvesBehindTorznab`, `TestM92PreserveArchiveSourceInCap`, offscreen `m92_ui` + `m22_dialog_ui` + `m33_ui` + `m58_ui` + `m91_ui` + `m24_1_ui` + `m87_ui`, `CGO_ENABLED=0`, `go test -race -count=3`, `gofmt`, `go vet`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

## [0.125.0] - 2026-12-15

### Milestone

- UI Milestone 91 — Album Choose Sources Inspection Coverage, Honest Downloadability & Track Matching Heuristics
  ([SPEC.md §8 UI M91](SPEC.md#ui-milestone-91-album-choose-sources-inspection-coverage-honest-downloadability--track-matching-heuristics)).

### Added

- Two-tier album inspection queue: all cached/MetaInfoCache-backed torrent rows inspect instantaneously through `InspectExternalTorrentRequest.Metainfo` (with a verified local pure-Go `.torrent` file-list fallback) without consuming the 8-slot BEP 9 network inspection cap; remaining magnet-only rows are bounded and ordered by relevance tier then seeders, and `albumInspectConcurrency` rises from 2 to 4.
- Truthful `InspectState` taxonomy (`inspected`, `ready`, `pending`, `uninspected`, `failed`): non-hash external releases such as Archive.org and YouTube Music are immediately `ready`, skipped magnet rows end as `uninspected` instead of stuck `pending`, and provisional representative-track `1/N` matches are cleared when real file lists are inspected.
- Single-file album image detection (`single_file_image`): a one-audio-file release for a multi-track album with a large continuous file or `.cue` sibling is clearly labeled and disabled with an explicit FLAC+CUE explanation instead of reporting fake missing tracks.
- On-demand `album.sources.inspect` RPC (`{session_id, source_id}`) that inspects one row, updates the live source session in place (including track candidates, coverage, inspect state, single-file image, downloadability and disable reason), and re-applies current Debrid/cloud state; the dialog gains an `"Inspect Files"` / `"Retry Inspect"` action with Material Symbols icon, `Accessible.name`/description, `HoverToolTip`, busy state and a HintRegistry schema-v2 entry.
- Honest downloadability and Debrid precedence: `DebridStatusUnknown`/`DebridStatusRateLimited` never erase inspection or coverage disable reasons, seeded (`Seeders > 0`) inspected `not_cached` public torrents remain downloadable via BitTorrent while keeping the cache action available, zero-seeder `not_cached` rows require Debrid caching, and every non-downloadable row carries a specific reason (never the opaque `"This release cannot be downloaded."` fallback).
- Upgraded `TrackMatcher`/`MatchAlbumTracks` heuristics: single-album and root-level `albumConfidence` from folder/torrent/release names, contraction and apostrophe elision, `&`/`+` ↔ `and`, medley slash handling, expanded Roman numerals (`I`–`XX`), vinyl side prefixes (`A1`/`B2`) with cluster-local side ordering, `"Track 01"`/tight hyphen/underscore separators, broadened symmetric release-noise stripping with verbatim edition tie-breaker bonus, token-level fuzzy Levenshtein matching and subtitle/medley containment, bi-directional multi-disc ↔ flat numbering, Deluxe-safe Pass 2 ordinal recovery, and guarded exact-cardinality positional recovery.
- UI copy for `uninspected`, `failed` and `single_file_image` rows replaces fake `"at least 1/15 tracks • 14 missing"` coverage with truthful track-list status labels.

### Verification

- `TestM91InspectGroupUsesMetaInfoCacheAndInspectsAllCachedRows`, `TestM91DebridUnknownNeverWipesDisabledReasonAndSeededNotCachedRemainsDownloadable`, `TestM91OnDemandInspectUpdatesLiveSessionAndClearsFakeProvisionalMatch`, `TestM91TrackMatcherRealWorldAlbumHeuristics`, offscreen `m91_ui` + `m22_dialog_ui` + `m33_ui` + `m35_ui` + `m60_ui` + `m24_1_ui` + `m87_ui`, `CGO_ENABLED=0`, `go test -race`, `go vet`, `make proto-check`, `make version-check`, `make release-check`, `make verify`.

## [0.124.0] - 2026-12-15

### Milestone

- UI Milestone 90 — Player-Bar Artwork Opens the Current Album
  ([SPEC.md §8 UI M90](SPEC.md#ui-milestone-90-player-bar-artwork-opens-the-current-album)).

### Added

- Dedicated artwork click targets on both player-bar layouts: the compact
  `miniArtImg` rectangle (`playerBarArtworkCompact`) and the wide `artImg`
  rectangle (`playerBarArtworkWide`) each gain a `MouseArea` that emits the
  existing `openAlbum` signal with the exact call shape of the album-title link
  (`album_mbid` plus `{title, artist_name, artist_mbid}` hint), routed by the
  unchanged `Main.qml` `onOpenAlbum → navigateTo("Album")` handler.
- Tracks without a catalog `album_mbid` degrade honestly: the compact artwork
  stays transparent to presses so clicks keep opening the Now Playing sheet
  through the background info-region `MouseArea`, while the wide artwork is
  inert exactly like the equally-disabled album-title link; state-aware
  tooltips and `Accessible` name/description explain both states.
- HintRegistry schema-v2 entries for `playerBarArtworkCompact` and
  `playerBarArtworkWide`.

### Verification

- `TestM90Ui::artworkClickEmitsOpenAlbum` (both layouts emit `openAlbum` with
  the track's `album_mbid` and hint; fails on previous main where the
  objectNames do not exist), `TestM90Ui::artworkWithoutAlbumMbidFallsBackToSheet`
  (compact fallback emits `expandNowPlaying` and never `openAlbum`; wide
  artwork disabled), offscreen `m64_ui`, `m76_ui`, `m24_ui`, `m24_1_ui`,
  `m16_focus`, `m22_ui`, `CGO_ENABLED=0`, `go vet`, `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.

## [0.123.1] - 2026-12-15

### Fixed

- Escape now closes the fullscreen karaoke lyrics window even when the
  Wayland compositor keeps keyboard focus in the main window after ignoring
  the lyrics window's `requestActivate()`. The main-window `handleEscape()`
  closes the visible lyrics surface first, before any underlying popup, list
  focus, text focus, or drawer, while the in-window Escape handler stays for
  the focused-surface case.

### Verification

- `TestM81Ui::escapeInMainWindowClosesFullscreenLyrics` (fails before the fix),
  existing `m81_ui` (open/close/Esc/F11, click-to-seek, fallback states,
  reduced motion/high contrast, no-fetch), `m16_focus`/`m16_shortcuts`,
  `m22_dialog_ui`, `m15_navigation`/`m15_ui`, `make version-check`,
  `make release-check`, `make proto-check`, and `make verify`.

## [0.123.0] - 2026-12-15

### Milestone

- UI Milestone 89 — Download Source Provenance Preservation, Availability/Origin UI Separation & Library Source Quality Analytics
  ([SPEC.md §8 UI M89](SPEC.md#ui-milestone-89-download-source-provenance-preservation-availabilityorigin-ui-separation--library-source-quality-analytics)).

### Added

- Additive client migration `031_provenance_and_source_stats.sql` adding
  sanitized provenance (`origin_provider_kind`, `origin_provider_name`,
  `origin_delivery`, `origin_debrid_provider`, `origin_source_label`,
  `origin_release_title`, `origin_group_name`, internal `origin_info_hash`)
  and probed audio quality (`codec`, `bitrate_kbps`, `sample_rate_hz`,
  `bit_depth`, `channels`) to `offline_pins`, plus an idempotent,
  non-destructive startup backfill from `track_source_affinity`,
  `download_sessions`/`download_session_tracks`, and connected Core M44
  `LibraryItemInfo` provenance.
- Redacted `library.sources.stats` command and Go aggregation merging verified
  `offline_pins` with Core M44 `GetLibrarySourceStats` (deduplicated by
  `library_content_id`), durable download attempts/success rates from
  `download_sessions`, lossless/hi-res/bitrate/codec quality breakdown, and
  reciprocal seeding totals with zero paths, URLs, magnets, info hashes or
  tokens. Older daemons degrade to local sources with
  `daemon_seeding_supported: false`.
- Library Sources & Quality section in MusicTasteView with summary strip,
  share bars, success-rate and quality metrics, reciprocal seeding status and
  accessible Material Symbols sort controls (*Most tracks*, *Best success
  rate*, *Highest audio quality*, *Most shared*).
- `AudioController` stream properties `streamIsLocal`, `streamSeedingActive`
  and `streamUploadedBytes`, and distinct availability/origin/seeding rows in
  `PlayerBar`, `SourcesPanel`, `NowPlayingSheet` and `OfflineInventoryPanel`.
- Daemon client `GetLibrarySourceStats` / `SupportsLibrarySourceStats` wrapper
  with gRPC `Unimplemented` detection for pre-M44 daemons.

### Changed

- Re-pinned the protocol mirror (`proto/peerpolis/v1/` and generated stubs) to
  Core M44 (`0a5f052`) for `LibraryProvenanceHint`, `LibraryItemInfo` fields
  24–27, and `GetLibrarySourceStats`.
- Download paths now carry sanitized provenance and probed audio quality into
  `offline_pins` and the daemon unified library (`OpenExternalPublicStream`,
  `OpenDebridPublicStream`, `PinLibraryItems`, offline pins, Mirror, Archive,
  YouTube, Debrid handoff, and active album-download candidates), never
  overwriting specific provider names with generic tier labels.
- `offlineCandidateFromPin` and `resolveDaemonLocalLibraryCandidate` preserve
  `IsLocal: true` alongside original provider/delivery/quality and live
  reciprocal seeding state, with honest `GetOrigin()` mapping for older daemons
  and `"Local Library (origin unknown)"` only when provenance is genuinely
  unknown.
- `libraryKeyForSource` accepts 40-char BitTorrent v1 info hashes plus
  `file_index` (and `external:`/`debrid:` transfer ids) in addition to v2
  hashes/pieces_root.
- `PlayerBar` keeps a concise `"Offline"` availability pill separate from the
  quality + original source chip; downloaded tracks are never collapsed to
  `"Offline Pin"` / `"Offline Library"` / `"Daemon Library"`.

### Fixed

- UI M88 follow-up: `AudioController::applyCandidateMetadata` no longer
  populates `m_activeSourceAffinity` for ephemeral `temporaryPreview`
  candidates, so a YouTube preview cannot leak affinity into next-track
  prefetch.
- Active album-download playback candidates preserve the real
  `ProviderKind`/`ProviderName`/`Delivery`/`DebridProviderName` instead of
  the generic `"album_download"` label.
- Existing offline pins and offline inventory rows preserve their original
  download source across restarts and report reciprocal seeding state
  separately from offline availability.

### Verification

- `TestM89OfflinePinPreservesOriginalSourceProvenance`,
  `TestM89ExistingPinsBackfillProvenanceFromSessionsAndAffinity`,
  `TestM89DaemonLibraryCandidateMapsProvenanceAndOldDaemonFallback`,
  `TestM89LibrarySourceStatsAggregatesSuccessQualityAndSeeding`, offscreen
  `audio_controller`, `m88_ui`, `m89_ui`, `m24_1_ui`, `m87_ui`,
  `CGO_ENABLED=0`, `go vet`, `-race`, `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.
## [0.122.0] - 2026-12-15

### Milestone

- UI Milestone 88 — Album Download Coalescing, Active-Download Playback Attach, Slow-Download YouTube Preview & Atomic Pin Verification
  ([SPEC.md §8 UI M88](SPEC.md#ui-milestone-88-album-download-coalescing-active-download-playback-attach-slow-download-youtube-preview--atomic-pin-verification)).

### Added

- `ActiveDownloadRegistry` in the app router: per-album and per-track
  registration for Choose Sources/offline-pin, YouTube album, and Debrid cloud
  album downloads, single-flight `(scopeKey, trackKey)` source openers, live
  progress/EWMA rate tracking, and deterministic slow-download detection
  (`elapsed >= 4s`, buffered `< 256 KiB`, rate `< 16 KiB/s`).
- Additive stream candidate flags (`active_album_download`,
  `temporary_preview`, `temporary_preview_reason`), `temporary_preview_fallback`
  resolve option, and `temporary_preview` history-record field.
- Ephemeral YouTube preview resolver using `TriggerAutoCache: false` that never
  promotes to the library, writes `offline_pins`, overwrites
  `track_source_affinity`, cancels the active download, or enqueues auto-cache.
- `AudioController` read-only `temporaryPreview`/`temporaryPreviewReason`
  properties, one-shot startup-stall fallback request, and a subtle read-only
  `PlayerBar` status label with `Accessible.StaticText`.
- `AlbumCacheManager.WithAlbumActiveCheck` and warmup skip/defer paths for
  active user album downloads.

### Changed

- `OfflinePinManager.downloadHTTPToFile` uses a 30 s response-header timeout
  with no total-body timeout plus a 90 s per-read stall watchdog (injectable via
  `WithReadStallTimeout`), strict `written == totalBytes` completeness, audio
  container header validation before atomic rename, per-`track_key` write locks,
  and live track-state observer callbacks.
- Playback resolution now checks active album downloads before competing
  external provider searches, attaching to the exact in-flight transfer or
  invoking the single-flight bound opener for pending album tracks.
- `enqueueAlbumAutoCache`, `AlbumCacheManager.runJob` (before `PlanAlbumWarm`
  and inside the loop), and `albumWarmupManager` skip/defer while any explicit
  user album download is active.

### Fixed

- Truncated or all-zero/HTML/corrupt-header HTTP downloads can no longer be
  atomically renamed into `offline/<track_key><ext>` and marked pinned.
- Concurrent scopes writing the same track key can no longer corrupt or
  clobber an already-valid offline file.
- Playing a track from an album download no longer launches a competing source
  search or duplicate download, and auto-cache/warmup no longer runs in
  parallel with the user's chosen album download.

### Verification

- `TestM88OfflineDownloadRejectsTruncatedAndCorruptFiles`,
  `TestM88PlayWhileAlbumDownloadingAttachesToSameSource`,
  `TestM88SlowAlbumDownloadFallsBackToEphemeralYouTubePreview`,
  `TestM88AlbumAutoCacheAndWarmupSkipActiveUserAlbumDownload`, related
  `TestM12|TestM20|TestM21|TestM47|TestM63|TestM85` suites, offscreen
  `audio_controller`, `m24_1_ui`, `m87_ui`, `m88_ui`, `CGO_ENABLED=0`,
  `go vet`, `-race`, `make proto-check`, `make version-check`,
  `make release-check`, `make verify`.

## [0.121.0] - 2026-12-14

### Milestone

- UI Milestone 87 — Material Symbols Icon System & Sleep/Speed Icon Buttons
  ([SPEC.md §8 UI M87](SPEC.md#ui-milestone-87-material-symbols-icon-system--sleepspeed-icon-buttons)).

### Added

- Bundled Material Symbols Rounded icon font: a 28,856-byte static subset
  (FILL=0, GRAD=0, opsz=24, wght=400) generated from the pinned Google
  variable font by the committed maintainer script
  `scripts/regen-icon-font.sh`, with Apache-2.0 license and provenance
  (URLs, SHA-256, dates, human decision record) beside the artifact. The
  font is bundled offline through the module qrc; nothing is fetched at
  runtime.
- `IconFont` singleton (module-qrc FontLoader, offscreen-ready), the frozen
  `MaterialCodepoints` map (147 sanctioned names copied verbatim from
  Google's published codepoints; never ligature text, never translated) and
  the `Icon` component (readable-name fallback plus one-time warning when
  the font or a name is unavailable).
- `Theme.iconXs/iconSm/iconMd/iconLg` pictogram size tokens.
- Offscreen `m87_ui` gates: font readiness and family registration under
  `QT_QPA_PLATFORM=offscreen`, map/font lockstep over the bundled qrc bytes
  via `QRawFont` (a map entry without a glyph fails CI), Icon glyph/fallback
  behavior, sleep/speed menu driving with the full keyboard path (click,
  arrows, Enter, Escape), and source gates over `ui/qml` (every Icon name
  literal resolves, every icon-only control keeps `Accessible.name` plus
  `HoverToolTip`, and no raw pictogram literals survive outside `Icon.qml`
  beyond sanctioned typography).

### Changed

- Every menu, button, transport and interactive/dynamic control renders its
  pictogram through `Icon`: player bar and mini player transports, Now
  Playing sheet, fullscreen lyrics, queue, track rows, media cards, library
  and sidebar navigation (Material icons replace the mixed letter/glyph
  badges), top bar history, settings, diagnostics, transfers, groups,
  party, channels, addons, recovery and debug surfaces.
- The playback-speed and sleep-timer selectors on the player bar and Now
  Playing sheet are icon buttons (`speed`/`bedtime`, accent when active)
  with popup menus over the same models; the `audioController` contract,
  `hasCtrl` guards, accessible names/descriptions and the live sleep-state
  tooltip (formerly `displayText`) are preserved verbatim, and the checked
  menu item tracks the authoritative core state.
- Typographic characters sanctioned by the sweep rules (`×`, `—`, `–`, `…`,
  `→`, `•`, `·`, `§`, quotes, keycap modifiers) stay text; pictogram chars
  at a control's edge are classified as icons, mid-sentence ones as
  typography.
- Hint registry entries for converted icon actions move to the
  tooltip-required icon-only shape (including stale entries whose real
  hover hints contradicted their declared `forbidden` tooltips:
  `sheetRepeatButton`, `albumPlayButton`, `artistPlayButton`,
  `groupCardPartyButton`, `selectedGroupPartyButton`, `playReleaseButton`,
  `libraryLikedPlayAllButton`, `libraryLikedShuffleButton`,
  `libraryPlaylistPlayButton`).

### Fixed

- None claimed.

### Verification

- `m87_ui` (font readiness, map/font lockstep, sleep/speed keyboard path,
  source sweep gates), rewritten `m64_ui` menu paths, hint suites `m24_ui`,
  `m24_1_ui`, `m76_ui`, `m16_focus`, `m22_dialog_ui` and the full offscreen
  `ctest` ladder, `CGO_ENABLED=0`, `go vet`, `gofmt -s`, `make proto-check`
  (pin `3ce3f11` unchanged), `make version-check`, `make release-check`,
  `make verify`.

## [0.120.0] - 2026-12-14

### Milestone

- UI Milestone 66.13 — Chromecast Cold-Start Resilience, Control Sync
  Self-Healing & Cast Log Observability
  ([SPEC.md §8 UI M66.13](SPEC.md#ui-milestone-6613-chromecast-cold-start-resilience-control-sync-self-healing--cast-log-observability)).

### Added

- Redacted cast lifecycle logging across Go (`slog` wired into `castManager` and
  `chromecast.Session` via `SetLogger`) and C++/Qt (`peerpolis.cast` logging
  category routed in `main.cpp` to `source="cast", component="Cast"` so every
  cast toast, notice, retry, transport error, and lifecycle event appears in
  stderr, the rotated debug log file, the in-app Debug screen, and
  `diagnostics.bundle` with zero URLs, filesystem paths, or tokens).
- `cast.EventIdle` event state and `CastBackend::transportFailed` signal for
  explicit connected-idle notifications and immediate `cast.status` resync on
  rejected `cast.transport` commands.
- `duration_ms` on `cast.start` responses and `connected`/`device_udn` on
  `cast.state` events, forwarded through `GoCastBackend::started` into
  `CastController`.
- Seamless one-click switching between cast devices in
  `CastController::startCast` (stopping the previous device cleanly with
  `reason="switch"` before connecting to the new target).
- Go and offscreen UI tests covering cold TV launch budgets, verify-and-adopt
  after `LOAD` timeout, receiver-level `STOP(sessionId)` confirmation, track-end
  `mediaSessionId` reset & progress sync, reconnect/unsolicited `pollLoop`
  restart, `sendMedia` self-healing, `BUFFERING`/`IDLE` `togglePlayPause`,
  `seekSlider` enablement during cast auto-advance, `peerpolis.cast` log
  capture, and device switching (`TestM66_13*`, `m66_1_ui`, `m66_ui`, `m25_ui`,
  `m24_1_ui`).

### Fixed

- Raised cold-TV budgets (`castConnectTimeout = 30s`, cold `cast.start = 45s`,
  warm `cast.start = 25s`, `launchTimeout = 25s`, `loadTimeout = 15s`) and added
  bounded 2-attempt dial retry (`5s` + `4s` with short backoff) plus
  pre-retry `ensureReceiver` so first-attempt casting to a sleeping Google TV
  succeeds reliably while unreachable hosts still fail fast on TCP dial.
- Eliminated false-positive `"The TV may still be playing..."`
  (`renderer_maybe_playing`) errors on `LOAD` timeouts by probing `GET_STATUS`
  to adopt live `PLAYING`/`BUFFERING` playback (zero error), issuing 1 clean
  recovery `LOAD` when idle, and sending receiver-level `STOP(sessionId)` on
  `receiver-0` during rollback before ever falling back to
  `renderer_maybe_playing`.
- Fixed control & progress bar desync after end-of-track auto-advance and brief
  disconnects by clearing `mediaSessionID`/`activeMediaSessionID` on track
  boundaries, filtering only strictly older superseded session IDs, introducing
  a single-owner `ensurePollLoopLocked()` invoked across `Load`, unsolicited
  `MEDIA_STATUS`, and reconnects, adding a `15s` post-load empty-status grace,
  and self-healing drifted `mediaSessionId` in `sendMedia()`.
- Fixed Play/Pause and seek-slider sync in `PlayerBar.qml`, `MiniPlayer.qml`,
  `NowPlayingSheet.qml`, `FullscreenLyrics.qml`, `TrayController`, and
  `CastController`: `"BUFFERING"` displays active state and toggles to
  `"pause"`, connected-`"IDLE"` Play loads the current track, `seekSlider` binds
  to `playDurationMs > 0` with `castController.durationMs` fallback, stale
  `ended(track_end)` events during transitions are ignored, and `Main.qml`
  forwards cast toast severity to `ToastService.show`.

## [0.119.0] - 2026-12-14

### Milestone

- UI Milestone 66.12 — Cast Cover Art, Rich Metadata & Redacted Diagnostics
  ([SPEC.md §8 UI M66.12](SPEC.md#ui-milestone-6612-cast-cover-art-rich-metadata--redacted-diagnostics)).

### Added

- Shared pure-Go `cast.InferAudioMIME`, `cast.ValidateCoverImageBytes`, and
  `cast.MaxCastCoverBytes` (`512 KiB`) helpers in `go/internal/cast/didl.go`
  plus `AlbumArtist`, `TrackNumber`, and `ArtURL` on `cast.Track`.
- 3-tier cast cover art resolution in `go/internal/app/cast.go` (wired to
  `paths.ArtworkDir` in `router.go`): Tier 1 daemon `/art/tr<hash>` (`HEAD`
  probe with fallback to verified local cover), Tier 2 daemon `/cast-art/<token>`
  via `RegisterCastStream` `art_bytes`/`art_mime` (with single retry without art
  and clean omission on older daemons `< Core M34.4`), and Tier 3 client local
  feeder `/client-art/<token>` after `filepath.EvalSymlinks` containment inside
  `ArtworkDir`.
- Strictly redacted cast diagnostics (`CastDiagnosticsDTO` in `diagnostics.get`
  for both connected and offline modes, `bundleCast` in
  `diagnostics.bundle.preview`/`save`, `Session.DiagnosticsSnapshot()`,
  `MDNS.DiagnosticsSnapshot()`, and a read-only `castDiagnosticsCard` in
  `ui/qml/views/DiagnosticsView.qml`) exposing Avahi/mDNS backend flags,
  interface names, device counts, daemon/client media port hints, and sanitized
  last error / detailed error codes with zero filesystem paths, URLs, tokens,
  device names, or LAN IP addresses.
- Go and offscreen UI tests covering DIDL cover art & MIME, CASTV2
  `MusicTrackMediaMetadata`, 3-tier art registration & containment rejection,
  old-daemon degradation, diagnostics redaction, C++ metadata/cover/codec
  propagation, and `DiagnosticsView` rendering (`TestM66_12*`, `m66_1_ui`,
  `m25_ui`, `m24_1_ui`).

### Changed

- Replaced `vcast.LoadMediaCommand`/`vcast.MediaMetadata` in
  `go/internal/cast/chromecast/session.go` with full CASTV2
  `MusicTrackMediaMetadata` (`metadataType: 3`, `title`, `artist`, `albumName`,
  `albumArtist`, `subtitle`, `trackNumber`, `images: [{url}]`), `media.duration`,
  float `currentTime`, and inferred `contentType`.
- Updated `cast.DIDL` (`go/internal/cast/didl.go`) to emit
  `<upnp:albumArtURI>` and `<upnp:originalTrackNumber>` with accurate inferred
  `protocolInfo` MIME while keeping `parentID="-1"`.
- Hardened `LocalMediaServer.RegisterArt` (`go/internal/cast/local_server.go`)
  to enforce the `512 KiB` cap and JPEG/PNG/WebP magic-byte validation,
  matching Core M34.4 `/cast-art/<token>` invariants.
- Forwarded `album_artist`, `track_number`, normalized `cover_path` (`file://`
  converted to local path), inferred `content_type`, and `codec` across
  `AudioController`, `AudioCastPlayer`, `CastController`, and
  `GoCastBackend::prepare`.

## [0.118.0] - 2026-12-14

### Milestone

- UI Milestone 66.11 — CASTV2 Session Stability, Single-Owner State & Full
  Control Routing
  ([SPEC.md §8 UI M66.11](SPEC.md#ui-milestone-6611-castv2-session-stability-single-owner-state--full-control-routing)).

### Added

- Thin, `context`-aware pure-Go CASTV2 TLS transport
  (`go/internal/cast/chromecast/transport.go`) with serialized 4-byte
  big-endian protobuf framing, outbound 5 s `PING` / 15 s dead-socket `PONG`
  heartbeat on `urn:x-cast:com.google.cast.tp.heartbeat`, incoming `PING` →
  `PONG` responses, and immediate `MsgChan()` closure on TLS EOF or heartbeat
  timeout.
- `CastController::play()` and `CastController::pause()` helpers and optional
  `setCastController(CastController*)` wiring on `TrayController`,
  `DesktopIntegration`, and `MprisController` (`main.cpp`).
- Additive `connected` boolean field on `cast.status` session payload.

### Changed

- Canonicalized cast transport tokens to `"PLAYING"`, `"PAUSED"`, `"BUFFERING"`,
  and `"IDLE"` across both DLNA (`go/internal/cast/session.go`, normalizing
  `"PAUSED_PLAYBACK"` to `"PAUSED"`) and Chromecast.
- Upgraded in-session track switching contract: `cast.start` and `Session.Load`
  seamlessly replace media on the same connected Chromecast (in-session `LOAD`
  without closing `CC1AD845`) or DLNA device (clean `Stop` → `Start`), while
  continuing to refuse starting on a different device with `already_casting`;
  `CastController::next()` and `previous()` no longer call `cast.stop("queue")`.
- Upgraded unconfirmed `lost` recovery policy: after 1 bounded reconnect attempt
  (3 s dial + `GET_STATUS` to re-adopt `CC1AD845`), `CastController` releases
  cast ownership, seeks local playback to `fallback_position_ms`, and leaves
  local playback **paused** instead of auto-calling `playLocal()`, preventing
  simultaneous local + TV playback when only the control socket drops.

### Fixed

- Raised CASTV2 launch timeout to 12 s and `cast.connect` budget to 15 s, waking
  immediately on unsolicited `RECEIVER_STATUS` and surfacing `LAUNCH_ERROR`
  reasons immediately.
- Handled unsolicited `CLOSE`, `RECEIVER_STATUS` preemption, `readLoop` EOF
  (with 1 bounded reconnect attempt), and explicit `LOAD_FAILED` /
  `LOAD_CANCELLED` / `INVALID_REQUEST` / `INVALID_PLAYER_STATE` replies with
  `detailedErrorCode` while keeping healthy connected-idle receiver connections
  open.
- Absorbed transient empty `MEDIA_STATUS` replies (3-poll grace + live
  `CC1AD845` check) and empty `idleReason` frames without closing the receiver,
  and guarded `handleMedia` with `activeMediaSessionID` so late frames from a
  superseded track cannot cascade `EndedTrackEnd`.
- Decoupled `m_discovering` from `CastController::Phase`, generation-tagged
  `cast.status` replies, removed the `CastPicker.onPanelClosed -> refresh()`
  race in `Main.qml`, and honored `chrome.Connected()` in `activeSession()`.
- Made `AudioController` cast-aware for `playTrack`, `playTrackList`,
  `playQueueItem`, and `jumpToUpNext` (resolving silently into
  `castStreamReady`) and guarded `applyResolvedStream` with `m_castActive` so
  local `m_backend->play()` can never fire while casting.
- Fixed paused UI state in `CastPicker.qml` and `CastStatusChip.qml` for
  Chromecast `"PAUSED"` and routed `MiniPlayer.qml`, `NowPlayingSheet.qml`,
  `FullscreenLyrics.qml`, `TrayController`, and `MprisController` transport
  controls through `CastController` while casting.

### Verification

- `TestM66_11HeartbeatPingsAndDetectsDeadSocket`,
  `TestM66_11TransientEmptyMediaStatusDoesNotCloseReceiver`,
  `TestM66_11InSessionLoadReplacesTrackWithoutClosingReceiver`,
  `TestM66_11LoadFailedSurfacesDetailedErrorCode`,
  `TestM66_11CloseAndReceiverStatusHandled`,
  `TestM66_11CanonicalDLNATransportVocabulary`,
  `TestM66_11AppStatusConnectedAndQueueStopKeepsReceiver`,
  `TestM66_11RealAudioCastPlayerForwardsStreamReady`,
  `TestM66_11NextAndPreviousKeepChromecastSessionAlive`,
  `TestM66_11StaleStatusAndPickerCloseNeverForgetActiveCast`,
  `TestM66_11LostNeverTriggersSimultaneousLocalPlayback`,
  `TestM66_11ChromecastPausedStateReflectedInPickerAndChip`,
  `TestM66_11AllControlSurfacesRouteToCast`,
  `TestM66_11MprisRoutesToCastWhenCasting`,
  `TestM66_11TrayRoutesToCastWhenCasting`; offscreen `m66_1_ui`, `m66_ui`,
  `audio_controller`, `mpris_controller`, `m68_desktop`, `m68_ui`, `m81_ui`,
  `m24_1_ui`, `bridge_smoke`; `CGO_ENABLED=0`, `-race`, `make proto-check`,
  `make version-check`, `make release-check`, and `make verify`.

## [0.117.0] - 2026-12-14

### Milestone

- UI Milestone 66.10.1 — Universal Cast Source Resolution & Client Local Media
  Feeder
  ([SPEC.md §8 UI M66.10.1](SPEC.md#ui-milestone-66101-universal-cast-source-resolution--client-local-media-feeder)).

### Added

- Lazy, read-only, LAN-only, token-gated pure-Go HTTP/1.1 media feeder
  (`go/internal/cast/local_server.go`) binding `0.0.0.0:0` on demand with
  128-bit random hex tokens (`/client-cast/<token>`, `/client-art/<token>`),
  2 h TTL, 64-entry cap, RFC 9110 `Range` + full media CORS headers, LAN peer
  guard (never trusting `X-Forwarded-For`), 90 s write-stall deadline (no 30 s
  body timeout), physical-first LAN URL ranking, accurate audio MIME inference,
  and strict `filepath.EvalSymlinks` root containment verification.
- `StreamCandidate.ContentID` (`go/internal/resolvers/types.go`,
  `resolver.go`) propagated through `AudioController`, `CastController`, and
  `GoCastBackend::prepare` alongside `pieces_root`, `candidate_id`, `track_key`,
  and `recording_mbid`.
- `AudioController::resolveCurrentTrackForCast()` for silent cast-only track
  resolution without starting local audio.

### Fixed

- Universal 3-tier `castManager.prepare` chain (daemon `/media/tr<hash>` →
  daemon loopback `/cast/<token>` → client `/client-cast/<token>` verified
  exclusively through `OfflinePinStore`/`MirrorStore`) so daemon library files,
  client offline pins (`deliberate`/`auto_cache`/`prefetch`), local mirror
  files, and streamed sources all cast transparently without arbitrary path
  exposure.
- Offline-capable Chromecast `evaluateGate`: locally stored tracks cast cleanly
  even when `peerpolisd` is disconnected or `[mediaserver] enabled = false`,
  while online-only tracks surface honest offline guidance.
- Wired `AudioController::castStreamReady` inside `AudioCastPlayer` and updated
  `CastController::startCast` to auto-resolve paused/restored tracks with empty
  `currentStreamUrl()` silently without playing locally.
- Relaxed `matchManifest` to fall back from exact `(title, artist, album)` to
  `(title, artist)` and pick the best present version deterministically instead
  of failing on album edition differences or duplicate copies.
- Replaced misleading library-only error copy in `cast.go` and `CastPicker.qml`.

### Verification

- `TestM66_10_1LocalMediaServerRangeCORSAndLANGuard`,
  `TestM66_10_1DaemonLibraryFileURLPropagatesContentID`,
  `TestM66_10_1ClientOfflinePinCastsViaLocalFeeder`,
  `TestM66_10_1ClientMirrorCastsWhenDaemonOffline`,
  `TestM66_10_1ClientLocalFeederRejectsArbitraryPath`,
  `TestM66_10_1MatchManifestHandlesMissingAlbumAndDuplicates`,
  `TestM66_10_1PausedRestoredTrackAutoResolvesAndCasts`; offscreen `m66_1_ui`,
  `m66_ui`, `audio_controller`, `m24_1_ui`, `bridge_smoke`; `CGO_ENABLED=0` and
  `-race` suites; `make proto-check`, `make version-check`, `make release-check`,
  `make verify`.

## [0.116.0] - 2026-12-14

### Milestone

- UI Milestone 66.10 — Reliable Chromecast Discovery (RFC 6762 Stateful mDNS +
  Avahi D-Bus)
  ([SPEC.md §8 UI M66.10](SPEC.md#ui-milestone-6610-reliable-chromecast-discovery-rfc-6762-stateful-mdns--avahi-d-bus)).

### Added

- Pure-Go stateful RFC 6762 mDNS browser (`go/internal/cast/chromecast/mdns_browser.go`)
  built on `github.com/miekg/dns` and `golang.org/x/net/ipv4`/`ipv6` with a
  persistent case-insensitive `PTR`/`SRV`/`TXT`/`A`/`AAAA` cache, active
  `SRV`/`TXT`/`A`/`AAAA` follow-up queries for incomplete replies, `QU`+`QM`
  query bursts (0 ms / 300 ms / 1000 ms), `SO_REUSEADDR`/`SO_REUSEPORT` on
  `:5353`, an ephemeral unicast response socket, and strict IPv4/IPv6 isolation.
- Opportunistic pure-Go Linux Avahi D-Bus listener
  (`go/internal/cast/chromecast/avahi_linux.go`, non-Linux stub `avahi_other.go`)
  using `github.com/godbus/dbus/v5` (zero CGo), decoding raw UTF-8 TXT records
  without double-unescaping and degrading cleanly when Avahi or system D-Bus is
  absent.
- Continuous `LiveDiscoverer` lifecycle wiring in `castManager` that starts/stops
  cleanly with `castManager`, pushes deduplicated `cast.devices` arrivals, and
  updates device IPs in place.

### Fixed

- Dual-stack Chromecast / Google TV devices that announce global-unicast IPv6
  before IPv4 no longer have their IPv4 address suppressed; IPv4 and IPv6
  records merge per normalized device ID (stripping hyphens before 32-hex
  validation), IPv4 always wins, and global-unicast IPv6 is accepted only within
  local host interface prefixes.
- `evaluateGate` now probes all advertised `LANURLs` until one responds instead
  of failing on an unreachable virtual bridge at `LANURLs[0]`, and
  `pickCastMediaBase` matches real host interface subnet masks before falling
  back to `/24` and the first reachable LAN URL.
- Recently-seen cast devices past their 120 s mDNS TTL remain clickable in
  `CastPicker.qml` with a `"Recently seen"` indicator instead of being disabled.

### Verification

- `TestM66_10IPv6FirstGlobalUnicastDoesNotSuppressIPv4`,
  `TestM66_10MDNSAssemblesSplitPacketGoogleTV`,
  `TestM66_10MDNSQueriesSRVAndAForPTROnlyReply`,
  `TestM66_10MDNSIPv4WorksWhenIPv6Unavailable`,
  `TestM66_10AvahiTXTDecodesRawUTF8WithoutDoubleUnescape`,
  `TestM66_10DeviceIPChangeUpdatesInPlace`,
  `TestM66_10PickCastMediaBaseUsesSubnetMaskAndGateProbesAllLANURLs`,
  `TestM66_10LiveDiscoveryLifecyclePushesAndDeduplicates`,
  `TestM66_10StaleDeviceRemainsSelectable`; offscreen `m66_1_ui`, `m66_ui`,
  `m24_1_ui`, `bridge_smoke`; `CGO_ENABLED=0` and `-race` suites;
  `make proto-check`, `make version-check`, `make release-check`, `make verify`.

## [0.115.0] - 2026-12-13

### Changed

- Build caches are shared across sibling worktrees: `GOCACHE` defaults to the
  workspace `.gocache` and `CCACHE_DIR` to `.ccache`, so later milestones reuse
  compiled Go packages and C++ objects. `scripts/cache-status.sh` reports paths,
  writability and ccache hit rate, and warns on per-milestone cache paths.

### Verification

- `make verify`, `make cache-status`, `make version-check`.

## [0.114.0] - 2026-12-13

### Milestone

- UI Milestone 86 — Upload Row Core Display Metadata Adoption
  ([SPEC.md §8 UI M86](SPEC.md#ui-milestone-86-upload-row-core-display-metadata-adoption)).

### Added

- Upload rows that the UI M61.1 local identity index cannot resolve now fall back
  to Core M40's `display_title`, `display_artist` and `display_album` from the
  daemon's already-published manifest. Title precedence is `display_title` →
  `display_album` → `Unknown album`, the subtitle falls back to the short hash,
  and the local index still wins whenever it has an entry.
- Core-filled rows carry `identity_source="core_manifest"` with low confidence,
  no `album_mbid` and `can_open_album=false`; they never enable "Open Album" or
  any navigation, even when a catalog is available. Empty fields (including an
  older daemon) keep the existing `Unknown album` + short-hash fallback.
- The transfer detail sheet labels the daemon-published provenance instead of
  claiming local data, explains that no local album page exists for such a row,
  and keeps the existing copy for local identities and unidentified seeds.
- Mirrored the Core M40 contract (`display_title`/`display_artist`/
  `display_album` on `SwarmBottleneckSummary`, core `0.63.0` at `cf194a7`) and
  regenerated the client stubs; `SwarmBottleneckDTO` exposes the fields to the
  diagnostics payload.

### Verification

- `TestM86UploadRowCoreDisplayMetadata`,
  `TestM86CoreDisplayTitleFallsBackToAlbum`,
  `TestM86LocalIndexWinsOverCoreMetadata`,
  `TestM86CoreDisplayEmptyKeepsFallback`, `TestM86CoreDisplayNeverOpensAlbum`,
  `TestM86OldDaemonKeepsFallback`,
  `TestM86DiagnosticsDTOExposesDisplayFields`; offscreen `m86_ui`; full
  `CGO_ENABLED=0` and `-race` Go suites; `make proto-check`,
  `make version-check`, `make release-check`, `make verify`.

## [0.113.0] - 2026-12-13

### Milestone

UI Milestone 75.1 — Offline Version Actions & Cross-Device Inventory
([SPEC.md §8 UI M75.1](SPEC.md#ui-milestone-751-offline-version-actions--cross-device-inventory)).

### Added

- **Choose the local version:** the playing-track inspector's **Play this version**
  stores only the opaque `file_id` on the queue item; `stream.resolve` resolves it
  server-side to the exact pin/content identity and ranks that file first, falling
  back to normal ranking when the file disappeared. No path or stream URL reaches
  QML.
- **Remove one downloaded version:** `library.files.remove` deletes exactly one
  client-owned file after explicit confirmation. When the file is the active one
  the UI stops playback first; mirror/daemon-library files are refused with an
  explanation because their managers own them, and every other version remains.
- **Cross-device offline inventory (Core M42):** each client publishes a bounded
  (≤ 2 000 entries), path/URL/hash-free snapshot of its verified offline inventory
  to the Tier 0 self-group on startup and on a rate-limited timer, and lists other
  devices' latest snapshots as selectable device chips in the Library Offline tab,
  with `available_on_device`/`stale` states and the publishing device's label.
  Device ids never reach QML: peers are addressed by an opaque per-process token.
  Older daemons degrade to this-device-only inventory.

### Changed

- `daemon` gains the Core M42 `PublishLibraryInventoryState`/`GetLibraryInventoryState`
  wrappers; the proto mirror is synced to core `0.62.0`.
- `ResolveOptions` gains `PreferredPinID`/`PreferredContentID` and the optional
  `PreferredOfflinePinLookup` seam; local candidates are otherwise ranked exactly
  as before.

### Fixed

- `library.offline.inventory` accepts opaque device references (previously only
  `self`/`remote`), returns `unsupported` when the daemon predates Core M42, and
  `not_found` for a device that is not currently publishing an inventory.

### Verification

- `TestM75_1PeerInventoryRequiresNoDeviceID`,
  `TestM75_1PublishInventoryIsBoundedAndSanitized`,
  `TestM75_1UnsupportedDaemonDegrades`,
  `TestM75_1RemoveLocalFileRequiresConfirmAndDeletesPin`,
  `TestM75_1RefusesToRemoveLibraryManagedFile`,
  `TestM75_1PreferredVersionWinsResolution`, offscreen `m75_ui` (8/8), `m62_ui`,
  `m24_1_ui`, `m81_ui`, `bridge_smoke`, `CGO_ENABLED=0`, `-race`,
  `make proto-check`, `make release-check`, `make verify`.

## [0.112.0] - 2026-12-13

### Milestone

UI Milestone 75 — Offline Inventory & Local File Inspector
([SPEC.md §8 UI M75](SPEC.md#ui-milestone-75-offline-inventory--local-file-inspector)).

### Added

- **Derived offline inventory** (`030_offline_inventory.sql`): the Library gains
  an **Offline** tab backed by `library.offline.inventory` and
  `library.offline.summary`. Rows are one track each, deduplicated by content,
  with per-device origin, aggregated size, version count, pin-kind badge and a
  state (`available_here`, `available_on_device`, `pending`, `paused`, `missing`,
  `stale`, `unknown`). The projection is computed from `offline_pins`, the local
  library mirror and the connected daemon's pins; there is no second source of
  truth and no background writer.
- **Local file inspector** for the playing track: `library.files.track` lists
  every local file associated with the track (deliberate pin, auto-cache,
  prefetch, mirrored copy, canonical daemon library file), their release,
  codec/bitrate/sample-rate/bit-depth, size and verification state, and marks
  the one the player actually opened. `library.files.verify` re-checks one file
  and refreshes its state.
- Entry points from Now Playing (`sheetLocalFilesButton`) and the Player Bar
  (`playerLocalFilesButton`), plus the Library panel's **Files** action.
- Empty, filtered-empty, loading, error and "connected device unreachable"
  states; an explicit explanation of how content becomes available offline and
  of the difference between downloaded, auto-cache and prefetch.
- Hint-registry entries and accessible names/descriptions for every new control.

### Changed

- `offline.list` and `offline.pin` no longer serialize `local_path`,
  `root_path` or `rel_path`; a `file_present` boolean replaces them for the
  Transfers "play offline" path. This removes an existing filesystem-path leak
  without changing what the UI can do.
- `library_verified_at` records when a pin's daemon state was last observed, so
  an old observation degrades to `stale` instead of an unverified "available".

### Fixed

- `EnsurePin` now persists `pin_kind`, `daemon_pin_id`, `content_id`,
  `rel_path` and `library_state`; auto-cache and prefetch rows created through
  the pin planner are no longer silently stored as deliberate downloads.
- The migration index set now covers `offline_pins.content_id`/`daemon_pin_id`
  and the inventory ordering, avoiding full scans and per-row lookups.

### Verification

- `TestM75OfflineInventoryList`, `TestM75PlayingTrackLocalFiles`,
  `TestM75EmptyOfflineState`, `TestM75InventoryRedaction`,
  `TestM75InventoryPaginationStable`, `TestM75VerifyUpdatesFreshness`,
  `TestM75StaleAndFailedVerificationAreNotAvailable`,
  `TestM75ClassifyOfflineStatePrecedence`, `TestM75EnsurePinPreservesPinKind`,
  `TestM75InventoryQueryPlanUsesIndexes`, offscreen `m75_ui` (plus `m62_ui`,
  `m24_1_ui`), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

## [0.111.0] - 2026-12-13

### Added

- [UI Milestone 81](SPEC.md#ui-milestone-81-fullscreen-karaoke-lyrics): fullscreen
  karaoke lyrics. A dedicated, non-modal `FullscreenLyrics` window opens on the screen
  that hosts the main window, highlights the line that matches playback, auto-follows
  it, and lets you click (or Enter) a line or drag the seek slider to jump — the drag
  preview uses the controller's own lookup, never a second timestamp search.
- The window degrades truthfully: synced lyrics, plain-only lyrics, instrumental,
  not-found, provider-disabled and unreachable-service states each have their own
  copy and action. Opening or resizing the window performs **no** network request;
  "Load lyrics" and "Try again" are the only verbs that fetch, and only when pressed.
- Accessibility by design: OS reduce-motion and high-contrast preferences are honored
  through a thin `PlatformAccessibility` adapter (Qt 6.10+ contrast, Qt 6.12+ motion;
  `false` on older builds), the active line is emphasized by weight and an indicator
  bar rather than hue alone, the list exposes `Accessible.List`/`ListItem` semantics,
  and screen-reader announcements are throttled to one per line and suppressed while
  reviewing. Chrome and cursor auto-hide while playing and return on any input.
- `F11` (`toggleFullscreenLyrics`, `Ctrl+Meta+F` on macOS) toggles the window from the
  main window; `Esc`, the Close button and the compositor close all exit. `Ctrl+L` and
  the compact drawer keep their existing behavior, and PlayerBar plus the lyrics
  drawer gain explicit fullscreen entries.
- Text-size controls (session-local, bounded), and an explicit "Follow playback"
  affordance appears when you scroll away from the current line.

### Changed

- `AudioController` gains an additive lyrics-state contract (`lyricsStatus`,
  `lyricsErrorCode`, `lyricsErrorMessage`), `reloadLyrics()`, and `lyricLineIndexAt()`
  for seek-drag preview. `activeLyricIndex` now skips empty-text LRC gap markers, so
  the last sung line stays highlighted through instrumental gaps; the raw line index
  is unchanged, so click-to-seek keeps working for every rendered line.
- `catalog.lyrics` failures now carry stable envelope codes: `lyrics_not_found`,
  `lyrics_provider_disabled`, `lyrics_unavailable`, plus `invalid_argument` for
  malformed or incomplete requests. The lyrics drawer no longer claims "no lyrics"
  for a request that actually failed to reach the service.

### Fixed

- LRC `[offset:+/-ms]` is applied file-wide. A tag placed after the lyrics used to
  shift only the lines that followed it; now every timestamp moves, negative offsets
  clamp at zero, and the file stays ordered.
- Gap markers are preserved by the parser but never highlighted, eliminating the
  "blank line flashes as current" behavior during instrumental breaks.

### Verification

- `TestM81KaraokeLineSync`, `TestM81PlainLyricsFallback`, offscreen `m81_ui` (10/10),
  `test_audio_controller`, `m16_shortcuts`, `m24_ui`, `m24_1_ui`, `m76_ui`,
  `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

## [0.110.0] - 2026-12-13

### Fixed

- Desktop Integration help captions sit next to the switch they describe.
- Settings section jumps are race-free: stale queued jumps are ignored and the
  anchor is re-applied after layout settles.
- Desktop Integration is grouped under **System** in the settings sub-sidebar.

### Verification

- `test_m72_ui` 11/11, `test_m24_ui` 14/14, `test_m24_1_ui` 13/13,
  `make verify`.

## [0.109.0] - 2026-12-13

### Milestone

UI Milestone 80 — Hashtag Navigation
([SPEC.md §8 UI M80](SPEC.md#ui-milestone-80-hashtag-navigation)).

### Added

- **Local hashtag index** (`029_hashtag_navigation.sql`): normalized tag
  vocabulary, one navigable reference per artist/album/track, source-ranked
  links, a dirty-entity queue and resumable rebuild state. Tags are derived from
  the MusicBrainz artist genre/tag cache and local `metadata_json` genres; the
  daemon, proto and C ABI are unchanged.
- `library.hashtags.status`, `library.hashtags.list`, `library.hashtags.page`,
  `library.hashtags.forEntities` and `library.hashtags.rebuild`: bounded,
  deterministic, parameterized commands with `invalid_tag`/`invalid_argument`
  errors and an on-demand index for the entities on screen.
- Clickable hashtag chips on artist and album pages and on track rows (album and
  search lists), plus a `Tag` route and `TagView` grouping artists, albums and
  tracks with counts, empty/invalid/indexing/error states, `Load more`, keyboard
  focus and accessible names.
- `docs/hashtag-navigation.md`: source precedence, normalization, command
  contract and privacy notes.

### Changed

- `Main.qml` drives a bounded hashtag index refresh (status + 200-entity
  batches) after startup and after `library.updated`; Tag pages use the existing
  route/back-stack machinery and never duplicate the current tag.
- Track rows accept optional compact chips and expose the same tags in the track
  menu, so keyboard users reach them without focusing every chip.
- The old non-interactive artist genre pills are now a fallback shown only while
  the local index has not indexed that artist yet.

### Verification

- `TestM80HashtagExtractionAndQuery`, `TestM80HashtagNormalization`,
  `TestM80TagPageNavigation`, `TestM80HashtagInvalidTagAndLimits`,
  `TestM80HashtagInjectionAttemptsStayParameterized`,
  `TestM80HashtagIndexMaintenance`, `TestM80HashtagIndexMigration`,
  `TestM80HashtagQueryPlanUsesIndexes`, `TestM80HashtagLabelIsStable`,
  offscreen `m80_ui` (8 cases),
  `m24_1_ui`, `m15_navigation`, `m76_ui`, `m77_ui`, `m72_ui`,

## [0.108.0] - 2026-12-13

### Changed

- Album actions now use **Favorite** terminology throughout: the Album page
  button reads “Favorite” / “Favorited ✓” (with copy clarifying that it does not
  download), the Library section and tab are “Favorite Albums”, and migration/
  sync descriptions use the same wording. Backend command and schema names stay
  `library.savedAlbums.*` for compatibility.

### Verification

- `test_m15_ui` (Favorite button state), `test_m31_ui`, `test_m24_1_ui`,
  `make verify`.

## [0.107.0] - 2026-12-13

### Fixed

- Hover hints appear on plain mouse-over again. `HoverToolTip` now uses a
  hover-only `MouseArea` (`Qt.NoButton`) instead of a `HoverHandler` that only
  activated after a pointer press on some Qt versions; clicks still reach the
  control. Added a mouse-move regression test (`test_m76_ui` 6/6).

### Verification

- `test_m76_ui`, `test_m24_ui` 14/14, `test_m24_1_ui` 13/13, `make verify`.

## [0.106.0] - 2026-12-13

### Fixed

- Hover hints now appear on plain mouse-over again. The tooltip relied on a
  `HoverHandler` that only became active after a pointer press on some Qt
  versions; it is replaced by a hover-only `MouseArea` (`Qt.NoButton`) that
  receives plain hover and lets presses reach the control underneath.
- Added a regression test that moves the mouse over a control and asserts the
  tooltip appears and disappears without any click.

### Verification

- `test_m76_ui` 6/6 (new mouse-over test), `test_m24_ui` 14/14,
  `test_m24_1_ui` 13/13, `make verify`.

## [0.106.0] - 2026-12-12

### Added

- Scrobbling no longer requires a user-created API key: the client ships (or is
  provisioned with) a Last.fm application credential and connects the account through a
  single browser authorization (`scrobble.auth.begin` / `complete` / `cancel`).
- `go/internal/secretstore`: scrobbling session keys and tokens are stored in the OS
  keyring (Secret Service, Windows Credential Manager, macOS Keychain) with an explicit
  consent-gated 0600 file fallback; the backend is injectable and tests never touch the
  real keyring.
- Settings → Scrobbling is a connect/disconnect panel with seven credential states,
  queue counters, a real "Revoke on Last.fm" link and state-driven privacy copy.
- ListenBrainz uses a user token stored in the same secret store (`scrobble.auth.setToken`).
- Batched `track.scrobble` delivery (up to 50 scrobbles per request, ASCII-sorted
  array-notation signature) with a request budget surface.
- `scrobble.auth.setUserCredential` / `clearUserCredential`: bring your own Last.fm API
  key for builds that ship no application credential.
- `scrobble.queue.purge`, `ScrobbleStore.ListFailed`, per-row ignore reasons and
  non-reversible account tags (`migrations/028_scrobble_account_tag.sql`).
- `docs/scrobbling-credential-runbook.md`: provisioning, rotation, suspension response and
  terms checklist for distributors.

### Changed

- `scrobble.status` gained `lastfm`, `listenbrainz`, `keyring` and `request_budget`
  sections; the Milestone 7 flat fields are unchanged.
- Last.fm error codes now drive state: `9` → expired (no retries), `10`/`13`/`26` →
  credential unusable (no retries), `29` → 15-minute floor, per-row `ignoredMessage` codes
  → terminal with a reason.
- Retry backoff gained ±20 % jitter so clients sharing an application credential do not
  retry in lockstep.
- `settings.update` rejects scrobbling credential fields; `settings.get` reports only
  `*_configured` booleans.

### Fixed

- Scrobbling secrets no longer cross the C-ABI into QML properties, and no longer live in
  `settings.json`, logs or diagnostics bundles. Existing credentials are migrated into the
  secret store on first start and the settings file is rewritten without them.
- The Last.fm `now-playing` call no longer omits the session key after the credential
  refactor.

### Security

- Scrobbling credentials are never logged; `scrobble.lastfm_api_secret`,
  `scrobble.lastfm_session_key` and `scrobble.listenbrainz_token` cannot be written
  through `settings.update`. Only `https://www.last.fm/api/auth/` (with `api_key`/`token`)
  and `https://www.last.fm/settings/applications` are accepted by the new
  `CoreBridge::openAuthUrl` allow-list.

### Verification

- Go: `TestM79ScrobbleAuthWithoutUserKey`, `TestM79AuthCancelAndRestart`,
  `TestM79AppCredentialSources`, `TestM79OfflineScrobbleQueue`,
  `TestM79ScrobbleErrorTaxonomy`, `TestM79MultipleAccountQueueTag`,
  `TestM79ScrobbleBatchSignatureSort`, `TestM79ScrobbleBatchesUpToFifty`,
  `TestM79ScrobbleRedaction`, `TestM79FlushResultJSONHasNoSecrets`,
  `TestM79ScrobbleQueueSchemaAndPurge`, `TestM79ScrobbleQueueRerunsRenamedMigration`,
  `TestM79KeyringFallbackAndFailure`, `TestM79SecretStorePromotesToKeyring`,
  `TestM79SecretKeyValidation`, `TestM79MemoryStoreInjection`,
  `TestM79LegacySecretsMigratedAndScrubbed`, `TestM79ScrobbleAuthCommandsWithoutCredential`.
- QML: offscreen `m79_ui`, plus `m24_1_ui`, `m72_ui`, `bridge_smoke` green.
- `CGO_ENABLED=0`, `-race`, `make proto-check`, `make version-check`,
  `make release-check`, `make verify`.

## [0.105.0] - 2026-12-12

### Fixed

- Source affinity is now **persisted per track** (`track_source_affinity`,
  migration `027`) when a provider candidate is opened. A track that later
  becomes a local/library/cache hit still remembers that it came from YouTube,
  torrent, archive or Debrid, so the next-track prefetch keeps using that
  provider instead of resolving locally and falling back to a global search.
- Early next-track prefetch now runs for every source (including local/cached
  current tracks); the stored affinity overrides a local affinity in the
  prefetch manager.
- A prefetched candidate records its own affinity, so the chain continues after
  the track is cached.

### Verification

- `TestM85StoredAffinityOutlivesLocalCandidate`,
  `TestM85CTrackAffinitySurvivesCache`, `TestAudioController` 54/54,
  `CGO_ENABLED=0`, `-race`, `make verify`.

## [0.104.0] - 2026-12-12

### Fixed

- Settings scroll works again: the page is an `Item` with a single `ScrollView`
  content child (real scrollbar); the back-to-top button is pinned outside the
  scroll content.
- A dedicated, scrollable settings sub-sidebar (visible only in Settings)
  replaces the in-app submenu and groups sections by category, including
  Desktop Integration.
- Settings search gains an ✕ clear button and Esc-to-clear; Desktop Integration
  has its own category/submenu.
- The right context drawer is hidden while Settings is displayed.

### Verification

- `test_m72_ui` 9/9, `test_m24_ui` 14/14, `test_m24_1_ui` 13/13, `make verify`.

## [0.103.0] - 2026-12-12

### Fixed

- Settings scroll works again: the page is now an `Item` hosting a single
  `ScrollView` content child (and therefore a real scrollbar); the back-to-top
  button no longer breaks the ScrollView and is pinned to the viewport.
- A dedicated, independently scrollable settings sub-sidebar replaces the
  in-app sidebar submenu; it is visible only while Settings is open and groups
  sections by category (including Desktop Integration).
- Settings search gains an ✕ clear button and Esc-to-clear; **Desktop
  Integration** now has its own category and submenu entry.
- The right context drawer is hidden while Settings is displayed and cannot be
  opened from Settings.

### Verification

- `test_m72_ui` 9/9 (scroll/AX, button, sub-sidebar, component search),
  `test_m24_ui` 14/14, `test_m24_1_ui` 13/13, `make verify`.

## [0.103.0] - 2026-12-12

### Milestone

UI Milestone 69.1 — Provider-ID Matching for Migration
([SPEC.md §8 UI M69.1](SPEC.md#ui-milestone-691-provider-id-matching-for-migration)).

### Added

- **Exact provider-ID tier**: a YouTube Music Takeout playlist row that has only
  a video id is now matched against the client's own
  `track_source_cache.youtube_video_id` and resolved to the local track, with
  `match_tier = provider_id`. The cache lookup is bounded (eight live rows), uses
  the new partial index and never touches `last_used_at`.
- **Takeout rows without library CSV metadata are no longer hidden**: they become
  provider-ID candidates; when the id cannot be resolved they appear in the
  unmatched sample with reason `metadata_missing` (never fetched, never guessed).
- Migration `026_provider_id_matching.sql` with the partial YouTube-index.

### Changed

- Matcher order is now MBID → **provider ID** → PeerPolis key → canonical
  metadata → `track_source_cache` normalized. The provider tier applies only to
  `youtube_music` entries whose cached key is present in the local pools, so a
  provider hit always imports real local metadata.
- M57's import preview now labels the `provider_id` tier and `metadata_missing`
  reason.
- Repaired parallel-landing migration numbering: `024_migration_interop.sql` is
  renamed `025_migration_interop.sql` (idempotent on existing databases, which
  re-run it once and record the new version) because UI M83 already shipped
  `024_recently_played_hidden.sql`.

### Fixed

- Adapter entries now receive stable zero-based indices, so preview lists and the
  unmatched sample number entries correctly instead of showing all rows as `1.`.

### Verification

- `TestM69_1ProviderIDMatchesYouTubeTakeoutPlaylist`,
  `TestM69_1ProviderIDRequiresLocalTrack`, `TestM69_1ProviderTierPrecedence`,
  `TestM69_1SpotifyProviderIDIgnored`,
  `TestM69_1LookupYouTubeVideoIgnoresExpiredAndFailed`,
  `TestM69_1LookupYouTubeVideoDedupesSources`,
  `TestM69_1LookupYouTubeVideoDoesNotTouchLastUsedAt`,
  `TestM69_1LookupErrorIsNonFatal`, `TestM69_1MetadataMissingIsUnmatched`,
  `TestM69_1MigrationNumbering`, `TestM69_1ProviderIndexExists`,
  `TestM69_1ExistingDatabaseRerunsRenamedMigration`,
  `TestM69_1ProviderCommandPreviewAndApply`,
  `TestM69YouTubeMusicExportImportPreview` (updated), `m69_ui`, `m57_ui`,
  `m59_1_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make proto-check`,
  `make version-check`, `make release-check` and `make verify`.

### Changed

- Version policy: pre-1.0 milestones derive the next number with
  `scripts/next-version.sh` (`0.x` → `0.(x+1).0`, fixes → patch). `version-check`
  and the milestone landing gate reject `1.0.0` unless a human sets
  `PEERPOLIS_RELEASE_STAGE=stable`. Tooling-only landings keep `VERSION` with
  `PEERPOLIS_TOOLING_ONLY=1`.

## [0.102.0] - 2026-12-12

### Fixed

- Settings no longer jumps back to the top when the current route is
  re-applied: `openSection` keeps the reader's scroll position unless the
  section was clicked explicitly.
- The settings submenu in the sidebar is now scrollable and grouped under
  category headings, so every title is reachable on short windows.
- Settings search matches the text of labels, switches and fields inside the
  sections (debounced), not just section titles; matching rows jump directly to
  the owning section.
- The floating round **back-to-top** button is pinned to the viewport instead of
  scrolling away with the content.

### Verification

- `test_m72_ui` (9/9, including scroll-guard, component-text search and pinned
  button), `test_m24_ui` 14/14, `test_m24_1_ui` 13/13, `make verify`.

## [0.101.0] - 2026-12-12

### Milestone

- [UI M85 — Source-Affinity Prefetch (Phases 2–3)](SPEC.md#ui-milestone-85-source-affinity-prefetch-phase-1)

### Added

- **Torrent/group/Debrid affinity:** the next track is matched inside the
  playing torrent's file list (`InspectExternalTorrent`, no provider search)
  and opened with the same info hash/magnet and the next `file_index`; Debrid
  keeps the same provider and cached status.
- **Archive affinity:** the next file is matched inside the same
  `archive_identifier` and opened through the archive stream; same-item
  prefetch is no longer resolve-only.
- **Fallback on a pinned-source miss:** if the affinity warm fails or expires,
  the client retries once through the normal resolver path instead of leaving
  the next track silent; no repeated search loop.
- Early prefetch now triggers for every external affinity kind, not only
  YouTube.

### Verification

- `TestM85TorrentAffinityBuildsNextFileCandidate`,
  `TestM85YouTubeAffinityNarrowsPrefetch`,
  `TestM85LocalAffinityNeverQueriesProviders`, `TestAudioController` 54/54,
  existing prefetch tests, `CGO_ENABLED=0`, `-race`, `make verify`.

## [0.100.0] - 2026-12-12

### Milestone

- [UI M85 — Source-Affinity Prefetch (Phase 1)](SPEC.md#ui-milestone-85-source-affinity-prefetch-phase-1)

### Added

- The next queue track is warmed **as soon as the current stream is ready**
  (not 20 s before EOF) when the current source is YouTube Music, with the
  active source pinned: only the YouTube provider is queried, never torrents,
  archive or Debrid.
- `stream.prefetch` accepts `source_affinity` (provider id/kind, info hash,
  magnet, archive id/file, YouTube album, Debrid provider, file index); local
  and offline affinity disable external queries. The affinity payload is ready
  for the torrent/archive/Debrid locator strategies in later phases.
- A warmed non-gapless candidate is retained for instant queue advance instead
  of resolve-only data.

### Verification

- `TestM85YouTubeAffinityNarrowsPrefetch`,
  `TestM85LocalAffinityNeverQueriesProviders`,
  `TestAudioController::m85YoutubeAffinityWarmsNextImmediately`, existing
  prefetch tests, `CGO_ENABLED=0`, `-race`, `make verify`.

### Changed

- Version policy: pre-1.0 milestones derive the next number with
  `scripts/next-version.sh` (`0.x` → `0.(x+1).0`, fixes → patch). `version-check`
  and the milestone landing gate reject `1.0.0` unless a human sets
  `PEERPOLIS_RELEASE_STAGE=stable`. Tooling-only landings keep `VERSION` with
  `PEERPOLIS_TOOLING_ONLY=1`.

## [0.99.0] - 2026-12-12

### Milestone

UI Milestone 69 — Migration & Interop
([SPEC.md §8 UI M69](SPEC.md#ui-milestone-69-migration--interop)).

### Added

- **Spotify data-export import**: `Playlist*.json` and `YourLibrary.json` are
  read locally, matched through the existing UI M57 tiers (exact keys first, no
  fuzzy matching) and previewed with per-playlist matched/duplicate/unmatched
  counts. Podcast episodes, audiobooks, local files and unavailable items are
  reported as skipped, never guessed.
- **YouTube Music Takeout import**: the library CSV, per-playlist CSVs and the
  Takeout `.zip` are read in memory; playlist rows join their video ids against
  the library CSV and rows without metadata are reported as skipped, never
  fetched. Discovery is by header signature, so localized file names do not
  break it.
- **Liked-songs migration**: one transaction adds liked rows idempotently; a
  row that matches a local track is upgraded to it, and an unmatched row is
  added exactly as exported (no synthesized MBID, availability unknown).
  Importing liked songs first lets later playlist previews match that new pool.
- **Six-step "Bring your library" wizard**: source → files → preview → review
  unmatched → apply → report, with back/skip/cancel, per-batch progress, an
  unmatched copy action and a final report. It is reachable from Settings, the
  Library header and the empty-Library banner; the YouTube Music playlist-link
  branch opens the existing M59.1 dialog instead of reimplementing resolution.
- **Import provenance**: migration `024_migration_interop.sql` adds
  `playlist_imports`, mapping `(source, external_id)` to the local playlist so
  re-importing the same export appends to it instead of creating a duplicate.
- **Playlist export to a file**: `library.playlists.exportSave` writes M3U8 or
  JSON to a user-chosen path with validated path rules, no overwrite and an
  atomic write, and is available from the wizard's report step.

### Changed

- `library.import.preview` and `library.import.apply` are new client-local
  commands (no proto, `ABIVersion` unchanged) with bounded batch, file, archive
  and entry caps.
- `PlanPlaylistEntries` now delegates to the shared external playlists planner;
  M57/M59.1 behavior is unchanged.
- Exported M3U8/JSON files now use a deterministic ASCII-safe filename and
  sanitize control characters, so a playlist name can never inject a line.

### Fixed

- Playlist JSON exports no longer serialize the local `cover_path` of the
  playlist or its tracks; exported files contain no filesystem paths.

- A bounded stream open now reports `play_silence_exceeded` when a provider's
  derived deadline fires just before the open deadline, instead of a generic
  `stream_open_failed`; this removes a pre-existing timing flake in the M63
  source-search tests.

### Security

- Provider files are bounded (32 MiB plain, 2 GiB archive, 512 members, 64 MiB
  decompressed), archives are never extracted, unsafe member names and nested
  archives are skipped, and the whole `library.import.*` family plus both export
  commands are fully redacted from debug traces and exports.

### Verification

- `TestM69SpotifyExportImportPreview`, `TestM69YouTubeMusicExportImportPreview`,
  `TestM69PlaylistExportRoundTrip`, `TestM69ImportIsIdempotent`,
  `TestM69ImportProvenanceCascade`, `TestM69UnmatchedReviewSample`,
  `TestM69LikedFirstUnlocksPlaylistMatchesOnEmptyLibrary`,
  `TestM69ImportNeverInventsMetadata`, `TestM69TakeoutZipSafety`,
  `TestM69RejectsUnknownExports`, `TestM69ImportPreviewAndApplyCommandContract`,
  `TestM69LikedApplyCommand`, `TestM69ExportSaveCommandContract`,
  `TestM69ImportErrorsDoNotLeakPaths`, `TestM69ImportAndExportCommandsAreSensitive`,
  offscreen `m69_ui` plus `m57_ui`/`m59_1_ui`/`m24_1_ui`, `CGO_ENABLED=0`,
  `-race`, `make proto-check`, `make version-check`, `make release-check` and
  `make verify`.

## [0.98.0] - 2026-12-12

### Milestone

UI Milestone 66.9 — Cast Session Ownership & Device Retention
([SPEC.md §8 UI M66.9](SPEC.md#ui-milestone-669-cast-session-ownership--device-retention)).

### Fixed

- **Controls stayed local after the handoff.** A `cast.status` with the receiver
  idle-but-connected no longer clears the cast ownership in the UI, and
  end-of-track no longer forgets the active Chromecast. Play/pause/next/previous
  keep acting on the TV, and the progress bar follows the TV position, which is
  now published on every poll.
- **Session dropped on transient silence.** The renderer poller tolerates up to
  five silent polls before declaring the device lost.

### Changed

- **Longer device retention.** Discovered devices stay in the picker for 300 s
  after their last sighting, and for 600 s while they own the live cast, so a
  missed mDNS advertisement no longer removes the TV you are using.

### Verification

- `TestM66_9DeviceRetentionWindows`, `TestM66_9StatusKeepsSessionAfterTrackEnd`,
  `TestM66_9PollerPublishesPosition`, `idleConnectedStatusKeepsOwnership`
  (`m66_1_ui`), the full ctest suite, `CGO_ENABLED=0`, `-race`,
  `make release-check`, `make verify`.

## [0.97.0] - 2026-12-12

### Milestone

UI Milestone 66.8 — Cast Load Reliability & Fast Discovery
([SPEC.md §8 UI M66.8](SPEC.md#ui-milestone-668-cast-load-reliability--fast-discovery)).

### Fixed

- **Receiver closing while idle.** Before every `LOAD` the client now checks that
  the Default Media Receiver is still running, relaunches it when a TV closed it
  while the target sat idle, and reconnects the transport if its id changed. A
  receiver that misses the first `LOAD` gets one retry; the LOAD budget is
  longer, and the rejection error carries the receiver's idle reason.
- **Actionable failure copy.** The cast failure toast now shows the core's
  message (e.g. "This device rejected the track (ERROR).") instead of only
  "Couldn't cast to this device — still playing here."

### Changed

- **Faster Chromecast discovery.** The first mDNS pass is bounded to 1.5 s and
  the picker receives it immediately; a background pass keeps browsing for 3 s
  and pushes late responders through a `cast.devices` event, so the list fills
  in like a native cast app without reopening the sheet.

### Verification

- `TestM66_8LoadRelaunchesClosedReceiver`, `TestM66_8LoadRetriesRejectedOnce`,
  `TestM66_8BackgroundDiscoveryMerges`, the full ctest suite, `CGO_ENABLED=0`,
  `-race`, `make release-check`, `make verify`.

## [0.96.1] - 2026-12-12

### Fixed

- A public torrent with at most **1 seeder** no longer outranks a usable YouTube
  Music stream when auto-selecting a source. The ranking rule overrides quality
  profile/source_order only while that torrent is weak for the configured
  `weak_torrent_min_seeders` (a custom minimum of 1 keeps one seeder usable on
  purpose), so it cannot delay playback that YouTube can start immediately.
  The explicit "play weak torrent anyway" path still opts in.

### Verification

- `TestWeakOneSeederTorrentDefersToYouTube`, `CGO_ENABLED=0`, `-race`,
  `make version-check`, and `make verify` pass.


## [0.96.0] - 2026-12-12

### Milestone

UI Milestone 66.7 — Connect-first Casting
([SPEC.md §8 UI M66.7](SPEC.md#ui-milestone-667-connect-first-casting)).

### Added

- **Connect before you play.** Selecting a cast device now opens the receiver
  immediately (`cast.connect`) even with nothing loaded or while a track is
  still resolving; the old "Wait until the track starts playing, then cast."
  restriction is gone. The device shows as connected, local playback stays
  paused, and the first track the user plays is loaded on that receiver.
- **Persistent cast session.** End of track (and end of queue) keeps the
  receiver connected; the next track is `LOAD`ed on the same session without
  relaunching the receiver, Spotify-style. `Stop cast` disconnects.

### Verification

- `TestM66_7ConnectThenLoadKeepsSession`,
  `TestM66_7ConnectCommandThenStartLoads`, `connectFirstThenPlayStarts`
  (`m66_1_ui`), the full ctest suite, `CGO_ENABLED=0`, `-race`,
  `make release-check`, `make verify`.

## [0.95.1] - 2026-12-12

### Fixed

- YouTube Music is no longer reported as "requires peerpolisd 0.35.0 or newer"
  on a current daemon. The capability probe gave `ProbeYouTube` only 2 s while
  the daemon's yt-dlp probe may take up to 20 s; a timeout was cached as
  unsupported for the whole connection. The probe now allows 12 s for YouTube
  and falls back to the reported daemon version (known, non-legacy, at or above
  the feature minimum) on transient timeout/unavailable.

### Verification

- `TestYouTubeAmbiguousProbeUsesVersionFallback`, `go test ./go/internal/daemon/`,
  `CGO_ENABLED=0`, `-race`, `make version-check`, and `make verify` pass.

## [0.95.0] - 2026-12-12

### Milestone

UI Milestone 66.6 — Cast Discovery & Media URL Fixes
([SPEC.md §8 UI M66.6](SPEC.md#ui-milestone-666-cast-discovery--media-url-fixes)).

### Fixed

- **Accented device names.** mDNS TXT values use DNS presentation escapes for
  non-ASCII bytes; they are now decoded, so "Escritório" no longer appears as
  `Escrit\195\179rio` (same for the instance name).
- **Disappearing Chromecasts.** Discovery now browses for 5 s and keeps devices
  seen in the last 90 s when a refresh misses their advertisement, instead of
  replacing the whole list with a partial response.
- **Unreachable media URL on multi-interface hosts.** The cast stream proxy now
  builds its URL from the LAN interface on the target device's /24 instead of
  the first URL. Hosts with a virbr0/VPN interface were handing the TV an
  address it could not reach, so the receiver opened and closed immediately.

### Verification

- `TestM66_6DiscoveryUnescapesTXTBytes`, `TestM66_6DiscoveryKeepsFreshDevices`,
  `TestM66_6MediaBaseMatchesDeviceSubnet`,
  `TestM66_5NonLibraryTrackUsesCastProxy`, the full ctest suite,
  `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

## [0.94.0] - 2026-12-12

### Milestone

- [UI M84 — Volume Persistence & Mute UX](SPEC.md#ui-milestone-84-volume-persistence--mute-ux)

### Added

- Player restores the last-session volume (`playback.volume.get`), saves changes
  (debounced, flushed on exit) via `playback.volume.set`, clamped to 0–1.
- Visible **Muted** indicator when playback is muted or the volume is zero.
- **Pause when muted** (`playback.pause_on_mute`) Settings switch; when enabled,
  `AudioController` pauses on mute.

### Verification

- `TestM84VolumeRestoredAndClamped`, `TestM84MuteIndicatorAndPauseOnMute`,
  `m84_ui`, `m24_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`,
  `make release-check`, and `make verify` pass.


## [0.93.0] - 2026-12-12

### Milestone

UI Milestone 70 — Remote Playback Control of a Connected Client
([SPEC.md §8 UI M70](SPEC.md#ui-milestone-70-remote-playback-control-of-a-connected-client)).
The daemon half is Core M38 (`0.58.0`).

### Added

- **Remote player target**: the client opens the additive `AttachRemotePlayer`
  stream on its existing daemon connection, announces its daemon-issued device
  id/name, the seven supported actions, a bounded now-playing snapshot and the
  controllers this device allowed, and heartbeats every 5 s. Commands execute
  through the existing `AudioController` and are acked with a truthful
  `remote.player.result` (`applied`, or a rejection for casting, no track, out of
  range or an unsupported action).
- **Consent prompt**: an explicit "ask to control" from the console opens a modal
  on the target. Play/pause/next/previous/seek are always included, volume is an
  opt-in checkbox, and the grant expires after 90 days. The dialog states that
  access can be revoked at any time.
- **Controller allow-list**: grants live in `settings.json` (bounded to 16,
  deduped, expired entries pruned). A generic `settings.update` payload can never
  overwrite them, daemon token revocation removes the grant, and Settings offers
  per-controller and "revoke all" actions.
- **Owner input always wins**: local transport actions report owner input so the
  daemon clears the controller lease immediately. Remote-applied transitions and
  internal seeks are excluded, so applying a remote command never revokes its own
  lease. A **Take back control** action on the player chip does the same
  explicitly.
- **Settings → Remote control**: master switch ("Allow other devices to control
  playback on this device"), notification toggle, console URL/LAN warning and the
  allowed-controller list.
- **Capability gate**: daemons older than Core M38 show an upgrade explanation
  instead of an inert switch; the stream is only opened when the console reports
  enabled and the `remote_player` probe succeeds.

### Changed

- `DaemonStatus` now carries the redacted console status read from
  `GetRemoteControlInfo`, which the player target and Settings use to decide
  whether the console is on and whether it is LAN-exposed.
- Remote playback commands and events use the `remote.player.*` family and are
  fully redacted in debug traces because they carry device names and now-playing
  titles/artists.

### Verification

- `TestM70AttachPlayerRegistersCapabilities`, `TestM70ConsentPromptAndGrant`,
  `TestM70CommandExecutionAcks`, `TestM70OwnerPreemptsController`,
  `TestM70OldDaemonCapabilityGate`, `TestM70ConsentGrantPersistsAndRevokes`,
  `TestM70ConsentRequestExpiryAndScopes`, `TestM70RemoteCommandsAreSensitive`,
  offscreen `m70_ui`, `m24_1_ui`, `m24_ui`, `CGO_ENABLED=0`, `-race`,
  `make proto-check`, `make version-check`, `make release-check`, `make verify`.

## [0.92.0] - 2026-12-12

### Milestone

- [UI M83 — Recently Played Context Actions](SPEC.md#ui-milestone-83-recently-played-context-actions)

### Added

- Recently Played album cards gain **Remove from Recently Played** in their
  context menu. The album is hidden via a `recently_played_hidden` row (migration
  `024`), so play history, counts and other surfaces are untouched.
- Removal refreshes the shelf and shows an inline **Undo** banner that restores
  the album; the hide survives relaunches (persisted in SQLite).

### Verification

- `TestM83RecentlyPlayedRemovalHidesItem`, `TestM83RemovalSurvivesRestart`,
  `m83_ui` (remove/refresh/undo), `m24_ui`, `m24_1_ui`, `CGO_ENABLED=0`,
  `-race`, `make release-check`, and `make verify` pass.

## [0.91.0] - 2026-12-12

### Milestone

- [UI M82 — Discover Inline Genre/Decade & Persistence](SPEC.md#ui-milestone-82-discover-inline-genredecade--persistence)

### Added

- The **Popular in <genre>** and **Popular in the <decade>** shelf titles are now
  interactive: the genre/decade word itself is a combo box in the shelf header,
  with a **Reset** action when the filter differs from the default.
- Changing the inline selector saves `discover.genre`/`discover.decade` through
  `settings.update` and refreshes the shelf immediately after the settings
  round-trip; the remembered selection is applied on load.

### Verification

- `m82_ui` (`TestM82DiscoverInlineSelection`, `TestM82DiscoverSelectionPersists`),
  `m24_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, and
  `make verify` pass.

## [0.90.0] - 2026-12-12

### Milestone

- [UI M78 — Network Preference & Dual-Stack UI](SPEC.md#ui-milestone-78-network-preference--dual-stack-ui)

### Added

- Settings → Offline Mode & Network Profiles exposes the Core M39 **address
  family** selector (Auto / Prefer IPv4 / Prefer IPv6), the daemon's effective
  listen/announce families, a fallback warning, and a restart-required message
  after saving.
- `network.ip_preference.get/set` client commands over
  `GetNetworkPolicy`/`SetNetworkPolicy`; older daemons show "Update peerpolisd".

### Verification

- `m78_ui`, `m24_ui`, `m24_1_ui`, proto gate, `CGO_ENABLED=0`, `-race`,
  `make release-check`, and `make verify` pass.

## [0.89.0] - 2026-12-12

### Milestone

UI Milestone 66.5 — Cast Non-Library Tracks
([SPEC.md §8 UI M66.5](SPEC.md#ui-milestone-665-cast-non-library-tracks)).

### Added

- **Cast the track that is playing locally** even when it is not in the shared
  library. When the library resolve fails, `cast.prepare` registers the player's
  current loopback stream URL through the core's new `RegisterCastStream` RPC,
  builds the LAN `/cast/<token>` URL and casts it with the title/artist/album
  metadata. Library tracks keep using `/media/<id>`.
- The local player's current stream URL and content type now travel through the
  C++ cast prepare payload, so the receiver loads the exact source the local
  player is using.

### Security

- The core proxy only accepts `http://<daemon-stream-base>/stream/...` URLs,
  issues 128-bit tokens, expires them after 2 hours and caps the registry; no
  arbitrary loopback/admin URL is exposed.

### Verification

- `TestM66_5NonLibraryTrackUsesCastProxy`, `nonLibraryTrackCarriesStreamUrl`
  (`m66_1_ui`), the core `TestM34_3*`, the full ctest suite, `CGO_ENABLED=0`,
  `-race`, `make release-check`, `make verify`.

## [0.88.0] - 2026-12-12

### Milestone

- [UI M77 — Artist Popular Tracks](SPEC.md#ui-milestone-77-artist-popular-tracks)

### Added

- The artist page now shows the catalog's popular tracks above the discography:
  the **first ten** in catalog rank order, deduplicated by recording MBID/track
  key, with **"Show N more"** revealing ten at a time until the list is
  exhausted.
- A **Top N** count, a **no-popularity-data** empty state, and a footnote that
  explains rankings come from the catalog while unavailable tracks fall back to
  other sources. No score is invented; catalog order is the stable rank.

### Verification

- `m77_ui` (`TestM77ArtistTopTracksRanking`, `TestM77TopTracksBatchExpansion`,
  empty state), `m24_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`,
  `make release-check`, and `make verify` pass.


## [0.87.0] - 2026-12-12

### Milestone

- [UI M76 — Hover Hint Coverage](SPEC.md#ui-milestone-76-hover-hint-coverage)

### Added

- **Keyboard-focus hints.** `HoverToolTip` shows the same explanation when its
  control gains keyboard focus (`focusEnabled`, `focusDelay`) and hides it on
  focus loss.
- **Coverage inventory test.** `m76_ui` scans every QML file for glyph/icon-only
  `Button`/`ToolButton`/`ItemDelegate` without a `HoverToolTip`; the last
  uncovered control (Now Playing close) now has one.

### Verification

- `m76_ui`, `m24_ui`, `m24_1_ui`, `CGO_ENABLED=0`, `-race`,
  `make release-check`, and `make verify` pass.

## [0.86.0] - 2026-12-12

### Milestone

UI Milestone 66.4 — Cast Queue & Remote Control
([SPEC.md §8 UI M66.4](SPEC.md#ui-milestone-664-cast-queue--remote-control)).

### Added

- **Queue continuation on the renderer**: when the cast track ends, the client
  advances the queue and hands the next track to the same device (repeat-one
  replays the current track; the end of the queue stops the cast). The local
  player never starts during the transition.
- **Remote transport**: Next and Previous act on the renderer while casting
  (Previous restarts the track when past 3 s, matching the local rule), and
  shuffle/repeat drive which track the queue advance picks.
- **Explicit unconfirmed-stop state**: the core reports `renderer_maybe_playing`
  when a failed handoff could not be stopped; the UI then keeps local audio
  paused instead of double-playing.

### Fixed

- A receiver that accepts LOAD but is still BUFFERING is no longer treated as a
  failed handoff; the local player used to resume while the TV was starting,
  producing simultaneous playback.
- A failed handoff now sends STOP/CLOSE and waits briefly for the receiver to
  report IDLE before local playback resumes.

### Verification

- `TestM66_4BufferingStartIsAccepted`, `TestM66_4RejectedLoadStopsRemote`,
  `TestM66_4UnconfirmedStopReportsMaybePlaying`, offscreen
  `queueContinuesOnTrackEnd`, `nextStaysRemote`, `repeatOneReplaysCurrent`,
  `maybePlayingDoesNotResumeLocal`, `m66_ui`, 70/70 ctest, `CGO_ENABLED=0`,
  `-race`, `make release-check`, `make verify`.

## [0.85.0] - 2026-12-12

### Milestone

- [UI M74 — Transfers Failure Debug Affordance](SPEC.md#ui-milestone-74-transfers-failure-debug-affordance)

### Added

- **Actionable transfer errors.** A failed "Cache on Debrid" now shows a
  persistent red banner with **Open diagnostics** (and the message itself is
  tappable). The action routes to Diagnostics, pre-selects the Debrid tab and
  shows a context banner with the provider and transfer hash — nothing is
  uploaded.
- **Redaction before display.** Error text strips URLs, API keys/tokens and
  `Bearer` credentials, and is clamped to 400 characters before it reaches the
  banner or the diagnostics context.

### Verification

- `m74_ui` (`TestM74ErrorDetailsRedacted`, `TestM74DebridErrorNavigatesToDiagnostics`,
  diagnostics context show/clear), `m24_ui`, `m24_1_ui`, `m73_ui`,
  `CGO_ENABLED=0`, `-race`, `make release-check`, and `make verify` pass.


## [0.84.0] - 2026-12-11

### Milestone

- [UI M73 — Interaction & Visual Defect Batch](SPEC.md#ui-milestone-73-interaction--visual-defect-batch)

### Fixed

- **Discography album lists are readable again.** The expanded rows in
  Transfers → Discographies (and alternating peer rows) used `Theme.bgBase`, a
  token that does not exist; Qt fell back to white on the dark theme. Both now use
  `Theme.bgSurface`, with a WCAG AA contrast test.
- **Album-row hit targets are precise.** The artist link in `TrackRow` covered the
  whole subtitle line, so the lower half of a row opened the artist instead of
  playing. The link now spans only the artist-name width.
- **Asynchronous actions acknowledge the press immediately.** `RadioActionButton`
  shows a busy state ("Starting…", disabled) in the same frame and resets after
  3 s if the station never arrives.

### Verification

- `m73_ui` (contrast guard, row hit targets, radio feedback), `m24_ui`,
  `m24_1_ui`, `m72_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, and
  `make verify` pass.


## [0.83.0] - 2026-12-11

### Milestone

UI Milestone 66.3 — Casting Settings
([SPEC.md §8 UI M66.3](SPEC.md#ui-milestone-663-casting-settings)).

### Changed

- The "Enable casting to Chromecast and Google TV devices" switch moved out of the
  Playback card into a dedicated **Casting** section above it, so the opt-out is
  visible without scrolling through playback preferences. The switch stays on by
  default and keeps persisting `cast.chromecast_enabled`.
- The help text now explains that casting uses the LAN media server, which
  peerpolisd enables by default since Core M34.2 (`0.59.0`), and how to turn that
  server off (`[mediaserver] enabled = false`). The opt-out copy points to
  Settings → Casting.

### Fixed

- Casting now works out of the box: Core M34.2 enables the LAN media server by
  default (ephemeral port, DLNA still off, read-only faces). **Restart
  peerpolisd after upgrading** so the new default takes effect; a running daemon
  keeps its previous configuration until restarted.

### Verification

- `m24_1_ui` (hint/help coverage), `m66_1_ui`, `TestM66_2*`, the full ctest
  suite, `make release-check`, `make verify`.

## [0.82.1] - 2026-12-11

### Added

- **Settings submenu in the sidebar.** While Settings is open, the sidebar lists
  the 14 sections underneath the Settings entry; selecting one calls
  `openSettingsSection()` and scrolls to that card. The list is hidden on every
  other screen and while the sidebar is collapsed.
- **Remembered section.** Reopening Settings (including via the sidebar or a deep
  link without a section) restores the last section that was displayed.
- **Floating back-to-top button.** A round button appears after scrolling past
  the index and returns to the top; clicking the sidebar Settings entry while
  Settings is already open also scrolls to the top.

### Verification

- `m72_ui` (submenu only while Settings is open, back-to-top reset), `m24_ui`,
  `m68_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, and `make verify`
  pass.


## [0.82.0] - 2026-12-11

### Milestone

- [UI M72 — Settings Information Architecture](SPEC.md#ui-milestone-72-settings-information-architecture)

### Added

- A searchable "Jump to a setting" index at the top of Settings: 14 named
  sections with labels and keyword aliases, a live filter that reports "No
  settings match your search", and a section picker that scrolls to the chosen
  card and tracks the active section.
- Deep links: `navigateTo("Settings", { section })` / `openSettingsSection()`
  scroll directly to a section, so sidebar entries and future shortcuts can open
  a specific panel instead of the top of the page.

### Changed

- Section headings gained stable anchors (`settingsSection_<id>`); the settings
  cards and their persistence semantics are unchanged.
- New controls have schema-v2 hint entries (`settingsIndexSearch`,
  `settingsIndexSectionPicker`), keeping the `m24_1_ui` inventory green.

### Verification

- `m72_ui` (index coverage, jump/active section, filter, search-field binding),
  `m24_1_ui`, `m68_ui`, `CGO_ENABLED=0`, `-race`, `make release-check`, and
  `make verify` pass.


## [0.81.1] - 2026-12-11

### Fixed

- YouTube playback no longer runs out of time **after** a slow resolve. The
  silence plan reserved 5–10 s for extraction, but a loaded machine needs a
  resolve window (10–15 s) plus an extraction window of its own; a 1-candidate
  YouTube result arrived at 15 s and left only 12 s to open, so yt-dlp was killed
  and the UI showed "YouTube Music took too long to answer". The extraction
  reserve is now **20–25 s** (silence ceiling still 40 s, cold-start grace
  included), so a slow resolve leaves a realistic open window.

### Verification

- `TestM63SilencePlanDerivation` (updated), the M29/M35/M60/M63 budget suites,
  `CGO_ENABLED=0`, `-race`, `make version-check`, and `make verify` pass.

## [0.81.0] - 2026-12-11

### Milestone

UI Milestone 66.2 — Chromecast Opt-out
([SPEC.md §8 UI M66.2](SPEC.md#ui-milestone-662-chromecast-opt-out)).

### Added

- **Settings switch**: "Enable casting to Chromecast and Google TV devices" in
  Playback, on by default and persisted as `cast.chromecast_enabled`. Turning it
  off stops mDNS browsing, removes Chromecast rows (including cached ones), makes
  the gate report `chromecast_disabled`, and rejects a stale prepare token; DLNA
  renderers and the media server keep working, and the change applies without a
  restart (the capability cache is invalidated on save).
- **Aggregate copy**: when Chromecast is off and the media server's DLNA face is
  also off, the picker explains that casting is turned off instead of blaming the
  DLNA face alone.

### Changed

- `SettingsStore.Get`/`Update`/`Mutate` now clone pointer-valued settings so a
  `settings.update` overlay can never mutate the live store through a shared
  pointer (the new `chromecast_enabled` field exposed the aliasing).
- Chromecast casting pairs with **Core M34.1** (`0.57.0`), which publishes the
  CORS contract on the media server's `/media/` and `/art/` faces; older daemons
  still serve media but may be refused by receivers that require CORS.

### Verification

- `TestM66_2ChromecastEnabledByDefault`,
  `TestM66_2ChromecastDisabledGatesAndHidesDevices`,
  `TestM66_2ChromecastDisabledKeepsDLNA`,
  `TestCastChromecastEnabledDefaultAndRoundTrip`, `m24_1_ui`, `m66_1_ui`, the
  full ctest suite, `CGO_ENABLED=0`, `-race`, `make release-check`,
  `make verify`.

## [0.80.1] - 2026-12-11

### Security

- Pinned the first Ed25519 release-signing public key
  (`key_id = ppmusic-release-2026`, OpenSSH fingerprint
  `SHA256:FHIqOQLK3WX0KacRRCuLyIy7+XSlQ6+vOTvJHy2y66M`) in
  `go/internal/app/update_keys.go`. A correctly signed update manifest can now
  be reported as verified instead of always `unverified`; the private key stays
  offline and is never committed. Until a release publishes
  `update-manifest.json` + `.sig`, the check still reports `unverified` or
  `not_published` honestly, and a signature made with any other key is
  rejected as `invalid_signature` without exposing a download link.

### Verification

- `TestM68ReleaseKeyIsPinned` plus the existing M68 Go/C++/QML suites,
  `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check` and
  `make verify`.

## [0.80.0] - 2026-12-11

### Milestone

UI Milestone 66.1 — Chromecast Backend (Casting, part 2)
([SPEC.md §8 UI M66.1](SPEC.md#ui-milestone-661-chromecast-backend-casting-part-2)).

### Added

- **Chromecast casting**: the output picker lists Chromecast and Google TV devices
  discovered over mDNS (`_googlecast._tcp`) next to DLNA renderers, with a
  "Chromecast"/"DLNA" kind label on every row.
- **CASTV2 handoff**: local playback pauses, the playhead is captured, the Default
  Media Receiver is launched when needed, and the current library track is loaded
  with its media URL, MIME type, title/artist/album metadata and position; the
  session only becomes active after PLAYING is verified. Pause, resume, seek and
  stop are driven through the media namespace.
- **Same guarantees as DLNA**: one owner (local transport is refused while
  casting), full local rollback on launch/load/never-playing failures, position
  restored on stop and loss, end-of-track continues locally, and the
  stopped-on-the-TV mapping.
- **Gate split**: Chromecast only needs the LAN media server, so casting now works
  with `dlna = false`; the DLNA face is required only by the DLNA backend.
- **Bounded discovery**: 3 s mDNS window, IPv4 with IPv6 fallback, 32-device cap,
  TXT length limits and a private/link-local address gate.

### Changed

- The C++ backend is now `GoCastBackend`, serving both transports through the
  existing `cast.*` commands; AirPlay remains an explicit unavailable backend.
- `go.mod` adds `github.com/vishen/go-chromecast` (Apache-2.0, pinned) for the
  CASTV2 transport and payloads, and promotes `libp2p/zeroconf` (MIT) to a direct
  dependency for discovery. No CGo.

### Verification

- `TestM66_1ChromecastHandoffKeepsPosition`,
  `TestM66_1ChromecastFailureFallsBackLocally`,
  `TestM66_1ChromecastLostAndEnded`,
  `TestM66_1ChromecastDiscoveryAndGate`, `TestM66_1NoDuplicatePlayback`, the
  `chromecast` package tests, offscreen `m66_1_ui` plus the full 65-test ctest
  suite, `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

## [0.79.0] - 2026-12-11

UI Milestone 68 — Desktop Integration & Update Safety
([SPEC.md §8 UI M68](SPEC.md#ui-milestone-68-desktop-integration--update-safety)).

### Added

- **Tray and mini player**: a system-tray icon with Show / Mini Player /
  Play-Pause / Previous / Next / Quit, a compact mini-player window that shares
  the single `AudioController`, close-to-tray with a one-time hint, a
  quit confirmation when playback or client-driven downloads are active,
  and a per-user single-instance guard (a second launch raises the first).
  Desktops without a status-notifier host keep working: the controls explain
  the degradation and closing the window quits.
- **Actionable OS notifications**: finished and failed downloads, playback
  errors that stop the music, and available updates — with dedupe keys, burst
  aggregation, rate limits and active-window suppression. Album/track names
  are opt-in; paths, URLs and raw daemon errors are never included.
- **Signed update check**: the Go core fetches a signed release manifest,
  verifies a detached Ed25519 signature when a key is pinned, compares SemVer
  (stable/beta channels), and reports `up_to_date`, `update_available`,
  `unverified` or `check_failed` with the constructed GitHub release page.
  There is no auto-download, no installer and no silent update. With no
  release key provisioned the app honestly reports every release as
  **unverified** and never shows a signed badge.
- **Redacted diagnostics bundle**: preview-before-save JSON containing app/Qt/OS
  versions, desktop policy, daemon diagnostics aggregates, an allowlisted
  settings summary and a bounded log tail. Settings secrets, peer identities,
  remote addresses, public IPs, tracker hosts (hashed), group/content hashes,
  device names and library paths are removed; the SHA-256 of the previewed text
  is shown and the save is bound to it. Export is path-safe (`0600`, atomic,
  symlink-refusing).
- **Opt-in local crash reports**: off by default. When enabled, a fatal signal
  saves a bounded local report (signal, versions, redacted last log lines and a
  best-effort stack trace); the next launch offers Preview / Save / Delete.
  Nothing is uploaded and there is no telemetry endpoint.
- A new `[desktop]` settings section (tray, close-to-tray, notifications,
  update channel/auto-check, crash-report consent) with schema-v2 hints and
  help text.

### Changed

- The desktop executable uses `QApplication` (Qt Widgets) only for the tray;
  the UI library and every offscreen test remain on `QGuiApplication`.
- Quit now flushes the existing playback session and continuity marker before
  exit when it is triggered from the tray or the quit dialog.

### Security

- Update metadata is TLS-only, size-capped, redirect-guarded and never read
  from a manifest URL; a signature claim exists only on a successful Ed25519
  verification.
- Diagnostics and crash artifacts are local files with `0600` permissions and
  structural allowlist redaction; `diagnostics.bundle.*` is fully redacted from
  debug traces and exports.
- Flatpak gains only `--talk-name=org.freedesktop.Notifications` and
  `--talk-name=org.kde.StatusNotifierWatcher`.

### Verification

- `TestM68TrayActionsAndMiniPlayer`, `TestM68NotificationsOnlyForActionableEvents`,
  `TestM68UpdateCheckNoSilentInstall`, `TestM68DiagnosticsBundleRedacted`,
  `TestM68UpdateManifestSignatureStates`, `TestM68UpdateNoUserIdentifiers`,
  `TestM68DesktopSettingsDefaultsAndValidation`,
  `TestM68CrashConsentMarkerLifecycle`, `TestM68DiagnosticsBundlePathSafety`,
  `TestM68DiagnosticsBundleSizeCaps`, offscreen `m68_ui`, plus `m68_desktop`,
  `m68_notifications`, `m68_crash`; `CGO_ENABLED=0`, `-race`,
  `make version-check`, `make release-check` and `make verify`.


## [0.78.0] - 2026-12-11

UI Milestone 66 — Casting & Output Devices
([SPEC.md §8 UI M66](SPEC.md#ui-milestone-66-casting--output-devices)).

### Added

- **Cast to a device**: a player-bar button opens an output picker that lists DLNA
  renderers discovered over SSDP (bounded window, deduplicated by UDN), with the
  last-used device first and a refresh action. When the capability gate fails, the
  sheet explains why instead of showing devices.
- **Position-preserving handoff**: local playback pauses, its playhead is captured,
  and the renderer is pointed at the current library track with `REL_TIME` position,
  title/artist metadata and the daemon's LAN media URL before `Play`; the captured
  position is restored locally on every failure.
- **Stop, loss and end-of-track**: stopping a cast leaves local playback paused at
  the renderer's position; losing the device resumes here at the last known position
  with a message; end-of-track continues locally.
- **Library-only, single owner**: casting is limited to tracks the Core M34 media
  server can serve (so nothing is downloaded twice), and local audio transport is
  refused while a cast session owns playback, so both outputs can never play at once.
- Capability copy for a disabled, loopback-only or DLNA-less media server, an older
  peerpolisd and non-library tracks. Chromecast and AirPlay are reported as
  unavailable on this platform rather than faked.
- Thirteen schema-v2 hints, keyboard navigation and accessibility names for the
  picker, its device rows and the player chip.

### Changed

- While casting, play/pause, seek and next/previous drive the renderer (next/previous
  end the cast and continue locally); the progress bar shows the renderer's position;
  volume and mute are disabled with "Use the remote for <device>".

### Fixed

- Nothing user-visible.

### Verification

- `TestM66CastHandoffKeepsPosition`, `TestM66CastFailureFallsBackLocally`,
  `TestM66NoDuplicatePlayback`, `TestM66DiscoveryAndCapabilityGate`,
  `TestM66CastEndsAtTrackEnd`, `TestM66RendererLostFallsBack`, the `go/internal/cast`
  unit tests and offscreen `m66_ui` (plus `m21_ui`, `m24_1_ui`, `m56_ui` and the full
  63-test ctest suite), `CGO_ENABLED=0`, `-race`, `make release-check`, `make verify`.

## [0.77.1] - 2026-12-11

### Fixed

- The first play of a session no longer times out on every source with "Some
  sources could not be queried." The external provider phase was capped at **5 s**,
  below the Torznab client's own 10 s per-query cap and the YouTube extraction
  p95 of 8.8 s, so a cold yt-dlp probe or CPU contention made Torznab and YouTube
  miss the window in the same pass. The phase now floors at 10 s (14 s cap), the
  default track budget rises from 10 s to 15 s, the silence floor from 12 s to
  18 s, and the first interactive resolve of a session gets a 1.5× cold-start
  grace (capped at 30 s total / 25 s external / 40 s silence) until it returns
  candidates. A slow indexer is no longer truncated by the resolver before its
  own timeout can fire.

### Verification

- `TestM63ColdStartGraceWidensFirstResolve`, adjusted M29/M35/M60/M63 budget
  assertions, `CGO_ENABLED=0`, `-race`, `make version-check`, and `make verify`
  pass.

## [0.77.0] - 2026-12-11

### Milestone

- [UI M65 — Smart Playlists & Personal Queue Editing](SPEC.md#ui-milestone-65-smart-playlists--personal-queue-editing)

### Added

- **Smart playlists.** Playlists can now store a rule document instead of a
  snapshot. Rules cover genre, release year, personal rating, last played,
  source tier and offline availability, are validated in Go and compile to
  parameterized SQL over the client's known-track universe. Genre and year are
  materialized into `track_genres`/`track_facets` from the metadata cache so a
  cache eviction never silently changes a playlist.
- **Truthful preview.** `library.playlists.smart.preview` returns the exact
  match count, per-rule standalone counts and the number of tracks whose
  attribute is unknown (for example “49 without genre data”). The dialog shows
  the explanation before saving.
- **Playlist folders.** `playlist_folders` plus `playlists.folder_id` group
  playlists without touching music files. Folders support rename, move, delete
  (direct children move to the top level) and drag-and-drop assignment; a
  recursive guard rejects cycles and depths beyond four.
- **Track ratings.** A new `track_ratings` table stores 0–5 stars per track,
  editable from the track overflow menu and from smart result rows.
- **Save the queue as a playlist.** `playback.queue.saveAsPlaylist` copies the
  current track plus the manual queue and the remaining context queue into one
  atomic `ImportPlaylistTracks` transaction, with duplicate suppression and an
  optional destination folder. Drag reordering uses the existing
  `moveQueueItem`, so there is still one playable queue.

### Changed

- `playlists` gained `kind`, `rules_json` and `folder_id`; `PlaylistSummary`
  exposes `kind`/`folder_id`; smart playlist tracks, export and share evaluate
  the rules instead of reading an empty snapshot.
- `AudioController` gained `queueSnapshot(bool)`; the shared context menu budget
  moved from 16 to 17 rows to make room for the rating action.
- Every new control has an accessible name/description and a schema-v2 hint
  entry; the offscreen `m65_ui` test exercises the dialog, folder tree, queue
  save and rating flows.

### Verification

- `TestM65SmartPlaylistRulesAndPreview`,
  `TestM65SmartPlaylistUpdatesOnLibraryChange`,
  `TestM65QueueReorderPlayNextSave`, `TestM65QueueRestoresAfterRestart`,
  offscreen `m65_ui` (plus `m31_ui`, `m56_ui` and `m24_1_ui`), `CGO_ENABLED=0`,
  `-race`, `make version-check`, `make release-check`, and `make verify`.


## [0.76.1] - 2026-12-11

### Changed

- **Silence skip on the Qt Multimedia fallback is now explicitly inactive rather than
  implicitly unavailable.** The Qt backend exposes no audio-filter graph, so a real
  implementation would require replacing `QMediaPlayer` with a decode/`QAudioSink`
  pipeline; the follow-up instead separates the saved preference from the effective
  state (`AudioController.silenceSkipActive`), keeps the preference across backend
  switches, disables the toggle on both surfaces and shows an inline explanation in
  Settings and Now Playing. The libmpv backend continues to run FFmpeg's
  `silenceremove` stage.
- Documented the backend requirement in `SPEC.md` (UI M64) and `README.md`, and
  extended the `audio_controller` and `m64_ui` tests so the Qt fallback proves it
  never claims to skip silence while the preference remains saved.

### Verification

- `audio_controller` (`m64ComfortsReachBackendAndFadeOut`), offscreen `m64_ui`
  (`qtFallbackExplainsInactiveSilenceSkip`), `m24_1_ui`, `CGO_ENABLED=0`, `-race`,
  `make version-check`, `make release-check`, and `make verify`.

## [0.76.0] - 2026-12-11

### Milestone

UI Milestone 71 — Cross-Device Continuity UI
([SPEC.md §8 UI M71](SPEC.md#ui-milestone-71-cross-device-continuity-ui)).

### Added

- **Your devices**: a player-bar entry point and a Settings entry open a sheet that
  lists the latest playback state per device from the account's Tier 0 self-group:
  device name, "Playing now" only when the report is under five minutes old,
  "Last reported playing", paused position, and the shared queue position. Devices
  that have not reported in 30 days drop off, as do devices removed from the account.
- **Continue on this device**: resolves the sender's track by `content_id`, then
  `pieces_root`, then `recording_mbid` (falling back to a title/artist search when no
  identity was shared), loads the context queue and playhead, and always stays
  **paused** until Play. The first Play seeks to the shared position before the first
  audible frame; unresolved queue entries are skipped and reported.
- **Launch offer**: a non-modal banner offers the freshest other-device session within
  24 hours, with Continue, "Not now" (this session only) and "Never for this device"
  (persisted per device and reversible in Settings).
- **Honest confirmation**: when this device is already playing, or a manual play-next
  queue would be cleared, Continue asks first and states that the other device is not
  affected. No M37.1 RPC can pause, stop or steer another device.
- Publish pipeline on pause, stop, track change, play and seek settle (60 s daemon
  throttle, no periodic publisher); a quit/suspend flush clears a remote "playing now"
  marker. Live radio is published as non-resumable instead of offering a fake position.
- Page and copy for older daemons: continuity requires peerpolisd 0.55.0 or newer and
  the capability gate explains the update instead of showing an empty device list.
- `continuity.publish`, `continuity.list`, `continuity.continue` and
  `continuity.setNeverAsk` ABI commands, plus the `continuity` capability probe.

### Changed

- The M56 restore and the M71 continuation now share one origin-aware queue
  application path. Restore behavior is unchanged; a continuation additionally stops
  the local stream, clears the manual queue, disables shuffle for the restored session
  and persists the continued session so a restart reopens it paused.

### Fixed

- A targeted download retry that was still running when the router stopped could
  dereference the download-session store after shutdown and crash the process (it
  surfaced as a nil-pointer panic in the M41 retry test under the full `make verify`
  load). The finalizer and the retry goroutine now capture the store before the
  shutdown write can clear it.

### Verification

- `TestM71ContinuityListAndFreshness`, `TestM71ContinueResolvesTrackAndQueue`,
  `TestM71ContinueIsPausedUntilPlay`, `TestM71StaleAndUnknownStatesExplained`,
  `TestM71PublishOnPauseStopAndTrackChange`, `TestM71CapabilityGateOlderDaemon`,
  `TestM71NeverAskPersistsPerDevice`, the offscreen `m71_ui` suite, `CGO_ENABLED=0`,
  `-race`, `make proto-check`, `make release-check`, and `make verify` pass.
## [0.75.0] - 2026-12-11

### Milestone

- [UI M64 — Playback Comforts (Sleep Timer, Speed, Silence Skip)](SPEC.md#ui-milestone-64-playback-comforts-sleep-timer-speed-silence-skip)

### Added

- **Sleep timer.** A Go state machine arms either an end-of-track stop or a
  15/30/60-minute deadline; the player and the Now Playing sheet show a live
  countdown and off/end-of-track/deadline modes, and cancellation is one action.
  When the deadline fires the client fades the backend volume out over two
  seconds, pauses cleanly, restores the user volume and never touches the daemon.
  End-of-track mode clears any pre-appended gapless source, stops at the boundary
  and reports it exactly once.
- **Persisted playback speed.** The 0.5×–2.0× preference is stored per device in
  `[playback] speed`, applied to the active backend, re-applied after a backend
  switch and restored on the next launch; a fresh device starts at 1.0×. Controls
  live in the player bar, the Now Playing sheet and the Settings playback section.
- **Optional silence skipping.** `[playback] silence_skip` adds an mpv/FFmpeg
  `silenceremove` stage that trims leading and interior near-silent passages
  without modifying files, with an explanatory toggle. The Qt Multimedia fallback
  reports the limitation and disables the switch.
- Every new control has an accessible name/description, a hint-registry entry and
  help text; the offscreen `m64_ui` test exercises the player bar, Settings and
  Now Playing wiring.

### Changed

- `AudioBackend` gained `setPlaybackSpeed`, `setSilenceSkip` and
  `supportsSilenceSkip`; `AudioController` gained `playbackSpeed`,
  `silenceSkipEnabled`, the sleep-timer state, and `fadeOutAndPause` for the
  timer. The settings bridge payload now carries `speed` and `silence_skip`.

### Verification

- `TestM64SleepTimerStopsAtDeadlineAndEndOfTrack`,
  `TestM64SpeedPersistsAndResetsOnRestart`, `TestM64SilenceSkipToggle`, offscreen
  `m64_ui` (plus `m21_ui`, `m24_1_ui`, `m56_ui`, `m62_ui` and
  `audio_controller`), `CGO_ENABLED=0`, `-race`, `make version-check`,
  `make release-check`, and `make verify`.

## [0.74.0] - 2026-12-11

### Milestone
- [UI M67 — Library Curation UI](SPEC.md#ui-milestone-67-library-curation-ui)

### Added
- **Curate Library dialog (`TagEditDialog`).** Search the daemon library, select a
  track, edit title/artist/album artist/album/track/disc/year with client-side
  validation, preview the exact `old → new` diff, and only then enable **Save
  changes**. Saves go through the Go command layer to Core M36's
  `EditLibraryMetadata` (metadata-only: media bytes, identity and seeding are never
  rewritten) and show whether the album sidecar was written.
- **Artwork replace/remove.** Choose a JPEG/PNG/WebP (validated by magic bytes, 4 MiB
  cap) to replace the album-directory image atomically, or remove it behind an explicit
  confirmation.
- **Duplicate review (`DuplicateReviewDialog`).** Detection always runs as a daemon dry
  run; groups are listed side by side with canonical/duplicate, quality and pin state,
  protected groups (storage lease, active reader, `ShareMount`) are labelled, and
  **Merge selected…** opens a confirmation before any deletion. The daemon repoints
  pins before deleting non-canonical copies; the dialog reports merged groups and bytes
  reclaimed.
- **Go command layer** `library.curation.status|items|edit|artwork|duplicates`, plus a
  `library_curation` daemon capability probed read-only through
  `ExportLibraryManifest`. Older daemons get a clear gate message instead of failing
  calls.
- **LibraryView entry point:** **Curate Library…** beside the playlist actions, hidden
  behind the bridge/connection gate.

### Changed
- Playlist export is not reimplemented: the curation flow reuses the existing
  client-side `library.playlists.export` (M3U/JSON) and the curation status reports
  `playlist_export_reused: true`.

### Verification
- `TestM67TagEditPreviewAndCommit`, `TestM67DuplicateReviewMerge`,
  `TestM67PlaylistExport`, offscreen `m67_ui` (plus `m24_1_ui`), Go
  `CGO_ENABLED=0`/`-race`, `go vet`, `make version-check`, `make release-check`,
  `make verify`.

## [0.73.2] - 2026-12-11

### Fixed

- YouTube candidates now report the configured **OPUS** preference regardless of
  the order the provider lists formats. A list such as `["m4a", "webm"]` used to
  surface "M4A" even when an OPUS stream existed; the codec picker now prefers
  OPUS/WebM across the whole list, then M4A/AAC, then MP3.

### Verification

- `TestBestYouTubeCodecPrefersOpusRegardlessOfOrder`, `CGO_ENABLED=0`,
  `make version-check`, and `make verify` pass.

## [0.73.1] - 2026-12-11

### Fixed

- Playback from slow sources (notably YouTube Music) no longer fails with
  "context deadline exceeded" after a previous attempt: the client kept an
  absolute play deadline from the earlier attempt and forwarded
  `max(1000, remaining)`, so every retry opened with a **1 s** deadline that was
  guaranteed to fail. A stale or nearly exhausted deadline is now dropped
  (manual candidate opens start fresh; automatic plays only forward a remainder
  of at least 3 s), and the deadline is cleared on failure, success and resolve
  errors.
- The Go layer ignores client deadlines below 2 s, so an old client can never
  force a guaranteed timeout, and a YouTube deadline is reported as an actionable
  timeout instead of the raw "context deadline exceeded" text.

### Verification

- `TestM63StaleClientDeadlineIsIgnored`, `TestM38MapYouTubeDeadlineIsFriendly`,
  the existing M63/M38 suites, `CGO_ENABLED=0`, `-race`, `make version-check`,
  `make release-check`, and `make verify` pass.

## [0.73.0] - 2026-12-10

### Milestone

UI Milestone 61.1 — Upload Row Catalog Identity
([SPEC.md §8 UI M61.1](SPEC.md#ui-milestone-611-upload-row-catalog-identity)).

### Added

- Upload/seeding rows now show the album/release title and artist when the swarm's v2 info hash matches
  data this client already owns: live download sessions plus telemetry, Debrid cloud-cache jobs, the
  album auto-cache, the track source cache and discography batches. An **Open Album** action is
  offered when the identity carries an album MBID.
- A bounded, memory-only hash→identity index with a 30 s TTL, deterministic precedence
  (session → cloud job → album cache → track cache → discography), a 2 048-entry cap and four
  bounded store reads (200 cloud jobs, 200 album-cache jobs, 2 000 track-cache rows, 50 discography
  batches). No new RPC and no per-row query.
- The transfer detail sheet shows Album, Artist, the local identity source, and the album action; it
  explains when no local album page is available.
- `022_upload_identity_index.sql`: an additive index on `album_cache_jobs(updated_at DESC)` that keeps
  the album-cache read `LIMIT`ed.

### Changed

- Unresolved seeds now read **`Unknown album`** with the 12-character short hash instead of the hash
  alone; the detail sheet says “Not identified — this seed was not resolved on this device.”
- `transferV2Hashes` accepts only 64-character SHA-256 info hashes; a v1 telemetry hash is no longer
  attached as if it were a v2 swarm key.
- Debug traces fully redact `transfers.list`/`transfers.peers` payloads, which now carry local
  album/artist identity alongside info hashes.

### Verification

- `TestM61_1UploadRowResolvesAlbumIdentity`, `TestM61_1UploadRowFallsBackToHash`,
  `TestM61_1UploadIdentityIndexIsBounded`, `TestM61_1UploadIdentityPrecedence`,
  `TestM61_1UploadIdentityLoaderIsBounded`, `TestM61_1TransferV2HashOnly`,
  `TestM61_1SessionCandidatesCarryAlbumAndTrackTitles`, `TestM61_1TransferPayloadsAreRedacted`,
  offscreen `m61_1_ui` plus the full offscreen suite (59/59, including `m61_ui`, `m62_ui`,
  `m61_2_ui`, `m36_ui` and `m24_1_ui`), `CGO_ENABLED=0`, `-race`, `make version-check`,
  `make release-check`, `make proto-check` and `make verify`.

## [0.72.0] - 2026-12-10

### Milestone

UI Milestone 61.2 — Retire the Downloads Aliases
([SPEC.md §8 UI M61.2](SPEC.md#ui-milestone-612-retire-the-downloads-aliases)).

### Changed

- `TransfersView.qml` is the only Transfers surface. The `DownloadsView.qml` alias shipped in
  `0.68.0` is deleted, removed from `QML_FILES`, and dropped from the UI M24.1 surface manifest.
- `Transfers` is the only route key: the sidebar entry, view visibility, route leave/refresh
  branches, Ctrl+J and every test use it. A stale `navigateTo("Downloads")` deep link is redirected
  to `Transfers`, so old links keep working without keeping the route key alive.
- Ctrl+J keeps opening the surface under the `openTransfers` shortcut id
  (`shortcut_openTransfers`), and every `HintRegistry` `shortcutId` and shortcut-label reference
  follows it.
- The buttons that open the surface from the offline progress card and Choose Source say
  "Transfers".

### Removed (breaking aliases)

- The entire `downloads.*` client command namespace, one release after UI M61 first pointed the
  Transfers surface at `transfers.*`: `downloads.list`, `downloads.items`, `downloads.stats`,
  `downloads.verify`, `downloads.retry`, `downloads.trackAction`, `downloads.removeOffline`,
  `downloads.clearHistory` and `downloads.bulk` now answer `unknown method`. QML and tests issue
  `transfers.items/stats/verify/retry/trackAction/removeOffline/clearHistory/bulk` instead.
- Event names (`downloads.updated`) are not commands and keep their names: they are emitted by the
  Go core as refresh triggers, and merging them into the telemetry `transfers.updated` stream would
  change event semantics rather than retire an alias.

### Verification

- `TestM61_2DownloadsCommandsRetired`, offscreen `m61_2_ui` (alias type and file absent, deep-link
  redirect, shortcut id, and no `downloads.*` command issued from QML) plus the full offscreen suite
  (including `m61_ui`, `m62_ui`, `m63_ui`, `m36_ui`, `m24_1_ui`, `m35_ui`, `m20_ui`, `m32_ui` and
  `m38_ui`), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`,
  `make proto-check` and `make verify`.

## [0.71.0] - 2026-12-10

### Milestone

Milestone 63 — Source Search Policy & Unified External Search
([SPEC.md §8 UI M63](SPEC.md#ui-milestone-63-source-search-policy--unified-external-search)).

### Added

- `stream.resolve` now returns `fallback` (the highest-ranked usable YouTube Music
  candidate from the same window), `stop_reason`, `max_silence_ms`,
  `first_candidate_ms` and `first_playable_ms`. `stream.openCandidate` accepts
  `hedge_candidate`, `deadline_ms`, `resolve_token` and the YouTube capability
  state, and returns `hedge_used`, `hedge_reason`, `play_notice` and
  `max_silence_ms`.
- Hedged direct-YouTube fallback: the resolver races the direct-playback fallback
  against a BEP 9 inspection and keeps the first stream URL that becomes ready,
  cancelling the loser.
- One **Search all sources** action replaces both the dedicated "Search YouTube
  Music" button and the generic addon button, with disabled-state copy and a
  fallback banner in the sources panel.

### Changed

- Every enabled provider — YouTube Music included — starts in one parallel
  window; source order ranks the answer and never decides who is consulted. The
  staged early/YouTube/late fan-out and its gating helpers are gone, for tracks
  and albums.
- Playback has one measured silence ceiling derived from
  `track_source_budget_sec` (`clamp(budget + clamp(budget/2, 3, 8), 12, 40)` =
  15 s at the default). `stream.openCandidate` is bounded by it even for callers
  that send no deadline.
- The automatic play resolve carries a resolve token and publishes its
  candidates, so opening the sources panel attaches to it instead of starting a
  second search; the same token deduplicates repeated passes.

### Fixed

- Unbounded playback opens (measured 60.1 s and 91.8 s of silence that ended in
  "Could not open the stream source.") now stop at the silence deadline with
  copy naming the actual reason.
- Duplicate searches for one track (measured eight real passes in 95 s) are
  prevented by the client guard plus the per-track single-flight.
- A failed automatic search no longer tells the user to open Sources and search
  the addons that were just searched.

### Verification

- `TestM63FanOutStartsAllEnabledProvidersIncludingYouTube`,
  `TestM63LateProviderNotGatedByOrder`,
  `TestM63PriorityPermutationDoesNotGate`, `TestM63SilencePlanDerivation`,
  `TestM63YouTubeFallbackHonorsMaxSilence`,
  `TestM63OpenBoundedWithoutHedge`, `TestM63OpenBoundedForLegacyClient`,
  `TestM63SingleExternalSearchActionNoDuplicate`, offscreen `m63_ui`, the full
  offscreen suite (`m61_ui`, `m62_ui`, `m60_ui`, `m35_ui`, `m38_ui`,
  `m24_1_ui`), `CGO_ENABLED=0`, `-race`, `make version-check`,
  `make release-check` and `make verify` pass.

## [0.70.0] - 2026-12-10

### Milestone

Milestone 62.1 — Offscreen Regression for the Active Classifier
([SPEC.md §8 UI M62.1](SPEC.md#ui-milestone-621-offscreen-regression-for-the-active-classifier)).

### Added

- `m62_ui` offscreen regression: `isRowActive` consumes the Go `transfer_class`,
  `available`/`completed`/`failed` rows are never active, moving/seeding classes stay
  active, the legacy state fallback still works, and the Active count comes from the
  payload.

### Changed

- `TransfersView.qml` no longer re-derives activity from raw state when the Go
  classifier is present; the duplicated boolean logic is gone.

### Verification

- `m62_ui` (new), `m61_ui`, `m36_ui`, `m24_1_ui` and the full offscreen suite,
  `CGO_ENABLED=0`, `make version-check`, `make release-check`, `make verify` pass.

## [0.69.0] - 2026-12-10

### Milestone

Milestone 62 — Active Filter Semantics
([SPEC.md §8 UI M62](SPEC.md#ui-milestone-62-active-filter-semantics-offlineplaying-content)).

### Added

- `transfer_class` on every Transfers/Downloads row (`active`, `queued`, `paused`,
  `seeding`, `available`, `completed`, `failed`) produced by one classifier, so
  filters, tab counts and badges share a single truth.

### Changed

- A row whose tracks are all present locally (including the album currently playing)
  is classified `available` and moved out of **Active** into **Completed**; an
  explicit `available_offline` flag wins over the state.
- Live playback scopes that finished downloading are no longer listed as active
  transfers.
- `downloads.stats` no longer adds seeding rows to `active_tab`; the payload exposes
  a separate `seeding` count (active = downloads that are actually moving).

### Verification

- `TestM62ClassifierExcludesOfflineAndPlayingItems`,
  `TestM62ActiveCountsAndBadgesShareClassifier`, the full `go/internal/app` and
  `go/internal/library` suites, `-race`, `CGO_ENABLED=0`, `make version-check`,
  `make release-check`, and `make verify` pass.

## [0.68.0] - 2026-12-10

### Milestone

UI Milestone 61 — Transfers Surface (P2P Download & Upload)
([SPEC.md §8 UI M61](SPEC.md#ui-milestone-61-transfers-surface-p2p-download--upload)).

### Added

- The former Downloads view is now **Transfers**: the sidebar entry, page title, search/sort copy
  and hints say what the surface is, and the existing pin/download management (pause, cancel,
  retry, verify, remove, tracks, Debrid cache, open album) stays reachable in the same place.
- The Active tab lists both directions. Upload/seeding rows come from the daemon's
  `active_swarms` aggregates and show a direction badge, the current upload rate, connected
  peers/seeders and byte progress; client downloads, daemon archive/YouTube jobs, Debrid cache
  jobs and live stream transfers keep their existing rows. Zero-peer seeding says
  "Seeding — waiting for peers" instead of looking idle, and the Active tab count includes both
  directions.
- `transfers.list` merges downloads with uploads by info hash (the richer download row wins a
  duplicate) and annotates every row with its direction, active rate, source labels, availability
  label and whether peer detail is available. `downloads.list` remains a one-release alias for the
  same command and payload, so existing routes and callers keep working.
- Per-transfer detail sheet (`TransferDetailSheet`) with aggregate down/up rates, peers/seeders,
  sources, availability and pin state, plus the **Core M32** peer table (`TransferPeerRow`):
  sanitized address, client, progress, per-direction rates and seeder/relay/encrypted flags,
  ordered deterministically in Go and capped at 200.
- `transfers.peers` wraps Core M32 (`ListSwarmPeers`) behind a capability gate: an older daemon's
  `Unimplemented` becomes a stable `unsupported` notice in the sheet instead of a failure, and a
  row without a group id and 64-character SHA-256 info hash explains why it has no peer table.
- Schema-v2 `HintRegistry` entries, accessible names/descriptions and state hints for the
  direction, rate, peer-count, detail-sheet and peer-refresh controls, and the new
  `transferDetailButton`, `transferDirection`, `transferRate`, `transferPeers` and detail states.

### Changed

- `transfers.list` (and its `downloads.list` alias) is the single projection for the surface:
  the view no longer reconciles a second `downloads.stats` count, and `downloads.stats` adds
  uploads to its Active count and upload bandwidth so the sidebar badge reflects seeding too.
- UI copy that said "downloads" on the shared surface now says "transfers"; the internal
  `Downloads` route key, shortcut id and `downloads.*` commands stay as aliases for one release.
- The `DownloadsView.qml` component is a thin alias for `TransfersView.qml`.

### Fixed

- Uploading/seeding activity is no longer invisible: the client used to expose only downloads
  even while the daemon was serving swarms.
- A transfer that is downloading and seeding at the same time is listed once instead of twice.

### Verification

- `TestM61TransfersMergesDownloadsAndUploads`, `TestM61TransfersDedupeByInfoHash`,
  `TestM61TransfersCapabilityGateForPeerDetail`, `TestM61TransfersNeverMutatesTransfers`,
  `TestM61TransfersZeroPeerSeedingIsHonest`, `TestM61TransfersAnnotationsAreAdditiveOnly`,
  `TestM61TransfersPeerDetailSortedAndCapped`, `TestM61TransfersPeerLimitClamped`, the offscreen
  Qt/QML suite `m61_ui` (plus `m36_ui`, `m24_1_ui`, `m35_ui`, `m20_ui`, `m32_ui` and `m38_ui`
  stay green), `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`,
  `make proto-check` and `make verify`.

## [0.67.0] - 2026-12-10

### Milestone

UI Milestone 60.1 — Persistent BEP 9/Metainfo Inspection Cache
([SPEC.md §8 UI M60.1](SPEC.md#ui-milestone-601-persistent-bep-9metainfo-inspection-cache)).

### Added

- A bounded, versioned, crash-safe inspection cache at
  `<CacheDir>/album_inspect/inspect-v1.json`: album file lists, torrent name and counts keyed by the
  existing info hash, written atomically with `0600`/`0700` permissions. Magnets, tracker URLs, media
  bytes and tokens are never stored.
- Policy caps (256 entries, 16 MiB total, 2 MiB per entry, 15 000 files per entry, 7-day TTL),
  oldest-first eviction, and a per-entry oversize skip that keeps the inspection usable in memory.
- Daemon-identity binding (version plus node/user id, or `local` without a daemon) and a format
  version, so a different daemon, a changed version or a changed format discards the file instead of
  serving stale file lists. Corrupt or partially written files are ignored, removed and rebuilt.
- `transfers.summary.inspect_cache` client telemetry: `entries`, `bytes`, `evicted`, `cold_inspections`,
  `cache_hits`, `persistent_hits`, `over_budget`, `skipped_for_budget` and `skipped_oversize`.

### Changed

- Album inspection now reads memory first, then the persisted cache, then the daemon. A persisted hit
  still emits the normal `inspect` progress event with real `inspect_done`/`inspect_total`, and a miss
  still reports real progress; the M60 partial/timed-out contract is unchanged.
- The first "Choose Source" after a restart can reuse previous inspection metadata instead of paying
  cold BEP 9 probing again; expired/foreign entries are discarded rather than trusted.

### Fixed

- Restarting the client no longer throws away every inspected album's file list after the in-memory
  10-minute window.

### Verification

- `TestM60_1MetainfoCachePersistsAcrossRestart`, `TestM60_1MetainfoCacheBoundedAndInvalidated`,
  `TestM60_1ColdInspectionRateCounted`, the offscreen Qt/QML suites `m60_ui`, `m35_ui` and `m24_1_ui`
  stay green, `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check`
  and `make verify`.

## [0.66.0] - 2026-12-10

### Milestone

UI Milestone 59.2 — Loudness Metadata for Local Indexing
([SPEC.md §8 UI M59.2](SPEC.md#ui-milestone-592-loudness-metadata-for-local-indexing)).

### Added

- Client-local `audio.replaygain.index`: a bounded, cancellable pass over pinned and locally mirrored
  audio files. It reads existing ReplayGain tags first and persists them as `source='tags'`; only
  files without a usable gain are measured, with EBU R128 saved as `source='ebur128'`.
- EBU R128-to-ReplayGain 2.0 conversion at the -18 LUFS reference, optional true-peak metadata, and
  explicit handling for silent or unmeasurable program.
- A debounced, fire-and-forget trigger in `Main.qml` on core connect and after local library/offline
  updates. It reports counts only, never local paths, titles or file contents.

### Changed

- A candidate whose cache already has a usable track or album gain is skipped before any tag read or
  measurement, so valid loudness values are never recomputed.
- Tags are read through the optional system `ffprobe`; EBU R128 measurement uses the optional system
  `ffmpeg` `ebur128` filter. When `ffmpeg` is absent the pass reports `probe_available=false` and
  leaves the cache untouched. There is no CGo, no network access and no second metadata indexer.
- Playback continues to use `ComputeEffectiveReplayGain` unchanged. No core/proto change and no new
  SQLite migration.

### Verification

- `TestM59_2ReplayGainTagsAtIndexing`, `TestM59_2EBUR128OnlyWhenTagsMissing`,
  `TestM59_2LoudnessNeverRecomputedWhenValid`, `TestM59_2IndexLimitsMissingAndUnavailableProbe`,
  `TestM59_2MirrorItemsUsePiecesRootKey`, the ffprobe/ffmpeg parser tests, the
  `audio.replaygain.index` command contract, the full offscreen Qt/QML suite, `CGO_ENABLED=0`,
  `-race`, `make proto-check`, `make version-check`, `make release-check`, and `make verify`.

## [0.65.0] - 2026-12-09

### Milestone

UI Milestone 59.1 — YouTube Music Public Playlist Import
([SPEC.md §8 UI M59.1](SPEC.md#ui-milestone-591-youtube-music-public-playlist-import-core-m29-adoption)).

### Added

- Client-local `youtube.playlist.capability`, `youtube.playlist.resolve` and
  `youtube.playlist.import` commands. A public `PL…` playlist URL or id is resolved through Core M29,
  converted to the UI M57 `ImportEntry` shape, matched against the local library, and committed
  through the same transactional playlist import path.
- A preview that pages through resolved items with the opaque cursor, reports matched, duplicate and
  unmatched counts for the current page, and never writes, downloads, pins or resolves a stream.
- Import creates a playlist only when at least one track is added, appends to an existing playlist
  with the M57 dedupe rules, re-imports idempotently, and scans up to 5,000 entries when no resolved
  item payload is supplied.
- A `sourceMode="youtube"` branch of `PlaylistImportDialog` with a URL/id field, source toggle, paged
  preview, page counter and the exact stable error copy, plus entry points in `LibraryView` and the
  Addons YouTube card.
- Schema-v2 `HintRegistry` entries and accessible names/descriptions for every new control and state.

### Changed

- The M57 post-parse planner is now reusable as `library.PlanPlaylistEntries`; file imports keep their
  existing behaviour and signature.
- The YouTube playlist action is gated by the Core M29 session RPC: an older daemon hides the action
  and shows an update notice instead of failing mid-flow. The gRPC `Unimplemented` status is the
  authority; no version string is parsed.
- Resolution and import never start a YouTube download, open a stream, add an offline pin or emit
  `library.updated` when nothing changed. The whole `youtube.` command family remains fully redacted
  in debug logs and exports.

### Verification

- `TestM59_1YouTubePlaylistImportCapabilityGate`,
  `TestM59_1YouTubePlaylistImportPreviewAndDedupe`,
  `TestM59_1YouTubePlaylistImportNeverDownloads`,
  `TestM59_1YouTubePlaylistPrivateAndAgeWalled`, the offscreen Qt/QML suite `m59_1_ui` (plus
  `m57_ui`, `m58_ui` and `m24_1_ui` stay green), `CGO_ENABLED=0`, `-race`, `make proto-check`,
  `make version-check`, `make release-check`, and `make verify`.

## [0.64.0] - 2026-12-09

### Milestone

UI Milestone 60 — Measured, Configurable Source-Resolution Budgets
([SPEC.md §8 UI M60](SPEC.md#ui-milestone-60-measured-configurable-source-resolution-budgets)).

### Added

- Client-local `[playback]` budgets `album_source_budget_sec` (10–120 s, default 45) and
  `track_source_budget_sec` (3–30 s, default 10), clamped in Go, exposed through `settings.get` and
  applied live by `settings.update` with no restart.
- `album.sources.resolve` now distinguishes `state="timed_out"`, `partial`, `timed_out`,
  `deadline_ms`, `late_window_ms`, `providers_answered`, `providers_pending[]`, `inspect_done`,
  `inspect_total`, `elapsed_ms` and `timings_ms` per phase; `empty_reason="search_timeout"` replaces
  the misleading provider-failure reason when the budget ended the pass.
- Late provider rows: a timed-out album search runs one bounded pass over the pending providers and
  appends their rows to the live session (and to the open dialog) as `album.sources.progress`
  `phase="late"` upserts, followed by `phase="late_done"`.
- Settings → Sources controls for both budgets, with plain-language help, accessible names, schema-v2
  `HintRegistry` entries and a reset action.

### Changed

- The interactive album search uses a measured 45 s budget with phase reservations (local, parallel
  provider fan-out, YouTube reserve, inspection pool) instead of a fixed 25 s/8 s/8 s; the background
  warm/cache path derives from the same setting.
- The track search uses an independent 10 s budget with a 5 s external phase; the YouTube 18 s escape
  from the 6 s phase is removed, so time-to-first-playable no longer waits for the slowest provider.
- Torznab per-request timeouts are derived from and strictly bounded by the enclosing phase and the
  caller deadline; `SearchInfoHash` follows the same clamp.
- The post-render Debrid check derives its job/provider budgets from the album budget and advertises
  `budget_ms`, which the dialog watchdog now follows instead of a hardcoded 8 s.
- A manual refresh keeps the rows already on screen while recomputing; a failed refresh restores the
  previous rows with a warning instead of blanking the dialog.

### Fixed

- A cold first "Choose Source" no longer renders a timeout as "No sources found"; a zero-row timeout
  shows the budget copy and keeps listening for late results, and rows answered before the deadline
  are never discarded.
- Timed-out or truncated album results are no longer written to (or replayed from) the warm result
  cache; only complete passes are cached, and a budget change invalidates the cache.
- The album result cache no longer rewrites a partial result as complete on read.
- Late source rows receive a live session `source_id`, so they are selectable as soon as they appear.

### Verification

- `TestM60SourceBudgetDefaultsAndClamp`, `TestM60FirstOpenTimeoutReportsPartialNotEmpty`,
  `TestM60LateProviderAppendsAfterDeadline`, `TestM60TrackBudgetIndependentFromAlbumBudget`,
  `TestM60BudgetAppliesLiveWithoutRestart`, `TestM60TorznabTimeoutBoundedByBudget`, the offscreen
  Qt/QML suite `m60_ui` (plus `m24_ui`, `m24_1_ui`, `m34_ui`, `m35_ui` and `m58_ui` stay green),
  `CGO_ENABLED=0`, `-race`, `make version-check`, `make release-check`, `make proto-check`, and
  `make verify`.

## [0.63.0] - 2026-12-09

### Milestone

UI Milestone 58 — Album-Scoped Debrid File Selection
([SPEC.md §8 UI M58](SPEC.md#ui-milestone-58-album-scoped-debrid-file-selection)).

### Added

- `debrid.cloud.submit` accepts an explicit file scope — `files: [{index, path?, size_bytes?}]` or
  `track_candidate_ids: {track_key: candidate_id}` resolved through the source session's candidate
  cache with an exact info-hash check — and reports the effective `scope`
  (`files`/`candidates`/`all`) plus `scope_files_count` in its response.
- Stable refusal codes `scope_required`, `scope_unresolved` and `scope_conflict` with actionable copy,
  so a scope that cannot be resolved fails closed instead of widening to the whole torrent.
- `debrid.cloud.submit` rejects an oversized scope (`MaxCloudScopeFiles = 500`) and normalizes
  duplicate or negative indices.

### Changed

- `DebridCloudManager.Submit` refuses an unscoped submission and rejects reusing a `(provider,
  info_hash)` job whose selection does not cover the requested files; an existing cache-all job still
  covers any album subset.
- The cloud submit scheduler double-checks scope-less rows (including rows persisted before this
  release): selecting every audio file is only allowed when the torrent holds no more audio files than
  the requested tracklist, otherwise the job fails with `scope_required` before any provider call.
- `DebridService.OpenCandidate` treats a discography candidate's selective file set as authoritative:
  a stale file hint outside it is ignored in favour of a fresh inspect, and a match outside it is
  refused with `ErrDebridFileOutsideAlbum` instead of opening another album's file.
- Automatic cache-on-play derives its scope from the candidate's album file set (or the single opened
  file) and does not queue a job when the candidate carries no file identity; manual warm requires a
  recorded file mapping instead of caching the whole torrent.
- `Choose Source` cache confirmation states the scope ("caches this album only" / "caches the full
  discography") and forwards the source's candidate ids for `current_album`; the `Sources` panel
  passes the clicked candidate's `file_index`.
- The whole `debrid.cloud.` command family is now fully redacted in the debug command log and export
  (`go/internal/debuglog/manager.go`): cache submissions carry album titles and torrent file paths
  under keys that are not covered by the sensitive-key list.
- Removed the dead `minVersionDiscographySelect` gate from `go/internal/daemon/compat.go`.

### Fixed

- Caching an album from a discography source on Debrid no longer selects every audio file of the
  torrent (up to 15 000) for provider-side caching.
- A second album of an already-cached torrent no longer silently reuses the first album's file
  selection; the conflict is reported with the cached album's title.
- Per-track playback of a discography can no longer open, verify or promote a file outside the
  album's selective file set.

### Verification

- `TestM58CloudSubmitRequiresScope`, `TestM58CloudSubmitNormalizesScope`,
  `TestM58CloudSubmitRejectsConflictingScope`, `TestM58CloudSubmitCacheAllJobCoversAlbumScope`,
  `TestM58CloudSubmitScopesProviderSelectionToTheAlbum`,
  `TestM58LegacyUnscopedJobNeverSelectsTheWholeDiscography`,
  `TestM58LegacyUnscopedJobAcceptsSingleAlbumTorrent`, `TestM58FileInAlbumSelection`,
  `TestM58DebridCloudSubmitScopesAlbumFromCandidates`, `TestM58DebridCloudSubmitRejectsUnscoped`,
  `TestM58DebridCloudSubmitRejectsUnresolvedCandidates`,
  `TestM58DebridCloudSubmitRejectsCandidateFromAnotherTorrent`,
  `TestM58DebridCloudSubmitAcceptsExplicitFiles`, `TestM58DebridCloudSubmitReportsCacheAll`,
  `TestM58DebridCloudSubmitRejectsOversizedScope`, `TestM58DebridCloudSubmitScopeConflictCode`,
  `TestM58MaybeAutoCacheScopesToCandidateFiles`, the offscreen Qt/QML suite `m58_ui` (plus `m24_ui`,
  `m24_1_ui`, `m33_ui` and `m55_ui` stay green), `CGO_ENABLED=0`, `-race`, `make version-check`,
  `make release-check`, `make proto-check`, and `make verify`.

## [0.62.0] - 2026-12-09

### Milestone

UI Milestone 57 — Playlist Import (M3U / M3U8 / JSON)
([SPEC.md §8 UI M57](SPEC.md#ui-milestone-57-playlist-import-m3u--m3u8--json)).

### Added

- Client-local command `library.playlists.import` (no proto, no gRPC, `ABIVersion` unchanged):
  dry-run preview and transactional commit with matched/duplicate/unmatched counts plus `would_add`
  on preview, a 50-entry preview, up to 200 unmatched samples and stable warning codes.
- M3U/M3U8 and JSON playlist parsers in `go/internal/library/` (BOM/CRLF handling, `#PLAYLIST:`,
  `#EXTINF` durations, `" - "` split with alternate probing, own JSON export round-trip, generic
  `[{artist,title}]` arrays) with 8 MiB/5 000-entry caps and explicit rejection copy.
- Local-only four-tier matcher (explicit PeerPolis key → MBID → exact normalized metadata →
  `TrackSourceCache`) over a one-time bounded identity index; no network, no daemon and no resolver
  access, enforced by a source-import guard and a zero-egress test.
- `PlaylistImportDialog` with file picker, target/name selection, preview, result summary and copyable
  unmatched entries; import buttons beside the M3U/JSON export buttons and next to **+ New Playlist**,
  with schema-v2 hints and accessible names.
- Offscreen QML suite `m57_ui` and Go coverage (`TestM57*`).

### Changed

- `go/internal/library/track_source_cache.go` gains `LookupTrackForMatch`, a non-mutating lookup for
  matching, so `dry_run` and import never touch `last_used_at`.
- `go/internal/debuglog/redact.go` and `manager.go` fully redact the `library.playlists.import` family.

### Fixed

- Playlists exported by PeerPolis Music (and by other players) can be imported without rebuilding them
  by hand.
- Re-importing the same file into the same playlist changes nothing: no duplicate rows and no position
  churn.
- Playlist files full of URLs are never fetched, and their entries are reported as unmatched instead of
  silently disappearing.
- A failed import cannot leave a half-written playlist: the whole import is one transaction and rolls
  back on any error.

### Verification

- `TestM57ParseOwnM3UExportRoundTrip`, `TestM57ParseExtinfDashAmbiguity`,
  `TestM57RejectBinaryAndOversizedFiles`, `TestM57ParseJSONExportAndGenericArray`,
  `TestM57MatchTierOrderAndNormalizationParity`, `TestM57UnmatchedNeverInventsMetadata`,
  `TestM57MatchIndexCapAndDegradation`, `TestM57LookupTrackForMatchDoesNotTouchLastUsedAt`,
  `TestM57ImportDedupeIdempotenceAndPositions`, `TestM57ImportNoNetworkForFileURLs`,
  `TestM57ImporterSourceHasNoNetworkOrDaemonImports`, `TestM57ImportPartialFailureRollback`,
  `TestM57ImportCommandRejectsUnknownAndOversizedPayloads`, `TestM57ImportCommandContract`,
  `TestM57ImportFastPathDeadline`, `TestM57ImportErrorsDoNotLeakPaths`,
  `TestM57ImportEmitsEventOnlyWhenChanged`, `TestM57ImportPayloadsAreRedacted`, `m57_ui`, `m24_ui`,
  `m24_1_ui`, `m36_ui`, `m56_ui`, `make version-check`, `make release-check`, `make proto-check`, and
  `make verify` pass.

## [0.61.0] - 2026-12-09

### Milestone

UI Milestone 56 — Playback Session Persistence & Restore
([SPEC.md §8 UI M56](SPEC.md#ui-milestone-56-playback-session-persistence--restore)).

### Added

- Client-local SQLite playback session (`go/internal/library/migrations/021_playback_state.sql`, `go/internal/library/playback_state.go`): `PlaybackStateStore` with a nine-key display allowlist (`track_key`, `recording_mbid`, `title`, `artist_name`, `artist_mbid`, `album_title`, `album_mbid`, `duration_ms`, `cover_path`), hard caps (2 000 context tracks, 500 manual entries, 16 KiB per item, 30-day expiry) and trimming that never removes the current track.
- Commands `playback.state.get` / `playback.state.save` / `playback.state.clear` in `go/internal/app/playback_state.go` and `go/internal/app/router.go` (no proto, no gRPC), with scalars-only (`tracks_included:false`) saves so a position tick is one small `UPDATE`.
- `AudioController` session capture and strictly one-shot restore (`ui/cpp/audio_controller.{h,cpp}`): queue, resolved shuffle order, cursor, manual queue, repeat mode, current track and playhead restored as a paused, source-less session; the pending resume seeks to the saved position on the first successful stream open only.
- Player-bar restored-session chip (`playerRestoredSessionChip`) with paused / unavailable / unreadable copy, and Settings → Playback session `Remember playback session` switch plus stored-session and last-save status (`ui/qml/views/SettingsView.qml`, `SettingsHelp.qml`, `HintRegistry.qml`).
- Offscreen QML suite `m56_ui` (`ui/tests/test_m56_ui.cpp`) and Go/C++ coverage (`TestM56PlaybackStateStoreRoundTripCapsAndSchema`, `TestM56PlaybackStateSanitizeDropsEverySensitiveKey`, `TestM56PlaybackStatePositionOnlySaveKeepsItems`, `TestM56PlaybackStateCommandSaveRestoreClear`, `TestM56PlaybackStateDisabledAndSettingsUpdateClears`, `TestM56PlaybackStatePayloadsAreFullyRedacted`, `TestM56SessionSnapshotAndRestoreNoAutoplay`, `TestM56SaveTriggerCadence`, `TestM56PendingResumeAbortPaths`).

### Changed

- `go/internal/config/settings.go` gains `PlaybackSessionSettings.RememberSession` (default on); the switch writes through `settings.update`, which deletes stored session rows when it turns off (mirroring `search.history`).
- `ui/cpp/core_bridge.{h,cpp}` gains a quit-only `callBlockingParams`; `ui/cpp/main.cpp` flushes the session on `aboutToQuit` and on Android `ApplicationSuspended`.
- `go/internal/debuglog/redact.go` and `manager.go` treat the whole `playback.state.` family as fully redacted payloads.
- `ui/tests/stub_core_bridge.h` mirrors the three new `AudioController` properties; `ui/tests/test_m24_ui.cpp` expects 112 SettingsHelp keys.

### Fixed

- Opening the app no longer loses the queue, the manual "Play next" list, the actual shuffle order, the repeat mode, the current track or the playhead.
- A restored session is never silently re-shuffled: the resolved `play_order` is stored and restored verbatim.
- Restoring never autoplays, resolves a stream, records play history or scrobbles.

### Verification

- `TestM56PlaybackStateStoreRoundTripCapsAndSchema`, `TestM56PlaybackStateSanitizeDropsEverySensitiveKey`, `TestM56PlaybackStatePositionOnlySaveKeepsItems`, `TestM56PlaybackStateCommandSaveRestoreClear`, `TestM56PlaybackStateDisabledAndSettingsUpdateClears`, `TestM56PlaybackStatePayloadsAreFullyRedacted`, `TestM56SessionSnapshotAndRestoreNoAutoplay`, `TestM56SaveTriggerCadence`, `TestM56PendingResumeAbortPaths`, `m56_ui`, `m24_ui`, `m24_1_ui`, `m36_ui`, `make version-check`, `make release-check`, `make proto-check`, and `make verify` pass.


## [0.60.0] - 2026-12-09

### Milestone

UI Milestone 55 — Discography Batch History & Unified Track Source Cache Management UI
([SPEC.md §8 UI M55](SPEC.md#ui-milestone-55-discography-batch-history--unified-track-source-cache-management-ui)).

### Added

- Store query/cleanup methods in `go/internal/library/` (`DiscographyStore.ListBatches`, `DiscographyStore.DeleteFinishedBatches`, `TrackSourceCache.Stats`, `TrackSourceCache.InvalidateByFilter`) with unit tests (`TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestTrackSourceCacheStatsAndInvalidateByFilter`).
- New app router RPCs (`discography.list`, `discography.clearFinished`, `cache.trackSources.stats`, `cache.trackSources.clear`) in `go/internal/app/discography.go` and `go/internal/app/router.go`, verified in `go/internal/app/m55_discography_ui_test.go`.
- Dedicated **Discographies** tab (`downloadsTab_discographies`) in `ui/qml/views/DownloadsView.qml` listing mapped discography batches, expanding linked artist albums (`discography.status`), opening album pages (`discogOpenAlbum_*`), retrying failed/partial sibling downloads (`discogRetryAlbum_*`), and clearing finished batch history (`downloadsDiscogClearFinished`) while reacting live to `discography.updated`.
- **Unified Track Source Cache** stats & selective invalidation controls (`settingsTrackSourceTotalLabel`, `settingsTrackSourceBreakdownLabel`, `settingsTrackSourceClearAllButton`, `settingsTrackSourceClearYouTubeButton`) in `ui/qml/views/SettingsView.qml` with `SettingsHelp.qml` (`action.clear_track_source_cache`) and `HintRegistry.qml` schema-v2 entries.
- Offscreen Qt/QML test suite `m55_ui` (`ui/tests/test_m55_ui.cpp`) registered in `ui/tests/CMakeLists.txt`.

### Changed

- Updated `ui/tests/test_m24_ui.cpp` `settingsCatalogHasNoOrphans` expected catalog count from `109` to `110` for `action.clear_track_source_cache`.

### Verification

- `TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestTrackSourceCacheStatsAndInvalidateByFilter`, `TestM55DiscographyListClearAndTrackSourceCacheStatsClear`, `m55_ui`, `m24_ui`, `m24_1_ui`, `m36_ui`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.59.0] - 2026-12-09

### Milestone

UI Milestone 54 — Artist Discography Metadata Discovery, Full-Discography Mode & Choose Source Dual Options
([SPEC.md §8 UI M54](SPEC.md#ui-milestone-54-artist-discography-metadata-discovery-full-discography-mode--choose-source-dual-options)).

### Added

- SQLite persistence for discography batch mappings and linked artist albums (`go/internal/library/migrations/020_discography_mappings.sql`, `go/internal/library/discography_store.go`, `DiscographyStore`, `DiscographyScopeCurrentAlbum`, `DiscographyScopeFullDiscography`).
- Artist discography catalog mapper (`go/internal/resolvers/discography_mapper.go`, `MapDiscographyCatalog`) that queries canonical artist releases/tracklists (`GetArtist` / `GetAlbum`), ranks folders against cluster names/years, links every matching sibling album bijectively via `MatchAlbumTracks`, and batch-populates `TrackSourceCache` (`UI M50`) so switching to other albums resolves tracks instantaneously without redundant searches.
- Full-discography orchestration (`go/internal/app/discography.go`) and `discography.status` RPC in `go/internal/app/router.go`: supports `download_scope = "current_album"` (default, selective `AllowedFileIndices` + zero-network opportunistic cached-album linking) vs `download_scope = "full_discography"` (downloads current album plus sequentially downloads discovered sibling albums with per-album `AllowedFileIndices` isolation and deduplication).
- Dual-option `Choose Source` discography panel (`albumSourcesDiscographyScopePanel` with `albumSourcesScopeCurrentAlbum` default and `albumSourcesScopeFullDiscography` radio buttons) and row badge (`albumSourceDiscogBadge_*`) in `ui/qml/components/AlbumSourcesDialog.qml`, wired through `AlbumView.qml` and `Main.qml::pinOfflineFromAlbumSource` plus `HintRegistry.qml`.
- Hermetic integration and offscreen Qt/QML tests (`TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestMapDiscographyCatalogPopulatesTrackSourceCacheAcrossArtistAlbums`, `TestM54DiscographyCurrentAlbumOnlyVsFullDiscography`, `m54_ui`).

### Changed

- Retained audio-only `DiscographyFiles` on `AlbumSource` (`go/internal/resolvers/album_sources.go`) and `ArtistMBID`/`ArtistName` on `sourceSession` (`go/internal/app/source_session.go`, `go/internal/app/album_sources.go`) for zero-redundant-inspect full-discography mapping.
- Extended `OfflinePinRequest` and `OfflinePinResponse` in `go/internal/app/discovery.go` and `go/internal/app/offline_pin_service.go` with `download_scope`, `discography_batch_id`, `discography_mapped_albums`, and `discography_mapped_tracks`.

### Verification

- `TestDiscographyStoreSaveGetUpdateAndScopeNormalize`, `TestMapDiscographyCatalogPopulatesTrackSourceCacheAcrossArtistAlbums`, `TestM54DiscographyCurrentAlbumOnlyVsFullDiscography`, `m54_ui`, `m34_ui`, `m24_ui`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.58.0] - 2026-12-09

### Milestone

UI Milestone 53 — Subtree-Aware Discography TrackMatcher, Full Audio Inspect & Selective Auto-Cache
([SPEC.md §8 UI M53](SPEC.md#ui-milestone-53-subtree-aware-discography-trackmatcher-full-audio-inspect--selective-auto-cache)).

### Added

- Subtree-aware two-phase discography matcher (`go/internal/resolvers/discography_matcher.go`) with `ExtractDiscographyClusters`, `DetectDiscography`, and `MatchAlbumTracks`: cluster scoring, 1-to-1 bijective track assignment (preventing duplicate `FileIndex` collisions), wrong-cluster and live/anthology decoy penalties, sequential multi-disc numbering, and in-cluster ordinal track recovery.
- Core M27 contract compatibility gate (`minVersionDiscographySelect = 0.42.0` in `go/internal/daemon/compat.go`) and 16 MiB gRPC message size ceiling in `go/internal/daemon/client.go`.
- Discography metadata fields (`IsDiscography`, `AudioFileCount`, `MatchedFolder`) on `AlbumSource` and `AlbumSourceDTO`, plus `AllowedFileIndices` on `StreamCandidate` passed through `OpenExternalPublicStreamRequest` for selective Core M27 piece isolation.
- Hermetic unit tests in `go/internal/resolvers/m53_discography_matcher_test.go`.

### Changed

- Upgraded `go/internal/resolvers/track_matcher.go` to recognize additional lossless codecs (`.wv`, `.ape`, `.dsf`, `.dff`), apply symmetric release-noise stripping across catalog titles and candidate filenames (feature credits, remaster suffixes, Roman/Arabic numerals, `&`/`and`, plain folder ordinals), and match `DTT` (`203`) when `fileDisc == track.DiscNumber`.
- Updated `go/internal/resolvers/album_sources.go`, `go/internal/app/album_sources.go`, and `go/internal/app/debrid_cloud.go` to request `AudioOnly: true` during torrent inspection and lift inspected audio file ceilings (`albumSourceMaxFiles = 15000`, `cloudAudioFiles(..., 15000)`).
- Updated `go/internal/resolvers/torznab.go` to fall back to `search_discography` and `search_artist` queries when album/track queries yield zero seeded candidates (`countSeededCandidates(allCandidates) == 0`).

### Verification

- `TestMatchAlbumTracksDiscographySubtreeBijectionAndPast2000Files`, `TestTorznabFallsBackToDiscographyWhenSpecificHitsAreDeadZeroSeeders`, `TestAlbumSourcesRequestsAudioOnlyAndAttachesSelectiveAllowlist`, `go test ./go/internal/daemon/... ./go/internal/resolvers/... ./go/internal/app/...`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.57.0] - 2026-12-09

### Milestone

UI Milestone 52 — YouTube Music Preferred Audio Format (`opus` / `m4a`) & Max Quality Integration
([SPEC.md §8 UI M52](SPEC.md#ui-milestone-52-youtube-music-preferred-audio-format-opus--m4a--max-quality-integration)).

### Added

- Configurable YouTube Music preferred audio format selector (`Opus (Default)` vs `M4A (AAC)`, defaulting to `opus`) in both `AddonsView.qml` (`addonsYouTubeFormatCombo`) and `SettingsView.qml` (`settingsYouTubeFormatCombo`, synced live via `youtube.config.get` / `youtube.config.set` / `youtube.capability.updated`), with help copy (`playback.youtube_preferred_format` in `SettingsHelp.qml`) and `HintRegistry.qml` schema-2 entries.

### Changed

- Removed hardcoded `"opus"` download format overrides in `go/internal/app/youtube.go` (`handleYouTubeDownloadStart`, `startAndWaitYouTubeTrackPin`, `pinYouTubeAlbumCacheTrack`, `startYouTubeAlbumOfflineDownload`) and `go/internal/app/library_pin.go` (`PinOfflineTrack`) via `resolveYouTubeFormatPref`, propagating the user's configured daemon `preferred_format` (`opus` default or `m4a`) across downloads, cache, album auto-cache, and offline pins (paired with Core M26 `-S abr,asr` maximum bitrate and sample rate selection).
- Validated `preferred_format` updates in `handleYouTubeConfigSet` and invalidated `trackSourceCache` when the format preference changes.

### Verification

- `TestM38CapabilityConfigAndDiagnostics`, `m24_ui`, `m24_1_ui`, `m34_ui`, `m38_ui`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.56.0] - 2026-12-09

### Milestone

UI Milestone 51 — Diff-Aware Protobuf Verification Scope
([SPEC.md §8 UI M51](SPEC.md#ui-milestone-51-diff-aware-protobuf-verification-scope)).

### Changed

- Updated `scripts/verify-smart.sh` so `proto/*` and `pkg/protocol/v1/*` diffs run diff-aware Go tests on affected consumers, `go test -race` only on directly edited packages, `go build -tags embedded_node`, `make build-app`, and `bridge_smoke`, skipping full 47-test QML sweeps and unedited `test-go-embedded` `-race` runs unless UI or `embedded_node`/`capi`/`daemon` files also changed.
- Added scenario #10 in `scripts/verify-smart-test.sh` verifying smart `mode=go-only` classification with `bridge=1` and `embedded=0` for `proto/*` syncs.

### Verification

- `make workflow-test`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.55.0] - 2026-12-08

### Milestone

UI Milestone 50 — Unified Track Source Cache & Core M24 Official YouTube Integration
([SPEC.md §8 UI M50](SPEC.md#ui-milestone-50-unified-track-source-cache--core-m24-official-youtube-integration)).

### Added

- Durable SQLite `track_source_cache` migration `019_track_source_cache.sql` and `library.TrackSourceCache` (`go/internal/library/track_source_cache.go`) storing secret-free container locators (`YouTubeVideoID`, `YouTubeAlbumID`, `ArchiveIdentifier`, `ArchiveFileName`, `InfoHash`, `FileIndex`, `GroupID`) with MBID and normalized `(artist, title)` keys, per-provider TTLs, LRU cap (`10000` rows), and two-strike/immediate failure eviction.
- `StreamResolver` Unified Track Source Cache fast-path, `AlbumSourceResolver.Resolve` batch recording (`RecordAlbumTrackSources`), and singleflight background sibling-track expansion (`YouTubeAlbumID` / `ArchiveIdentifier` / multi-file torrents) in `go/internal/resolvers/track_source_cache.go`.
- Core M24 `YouTubeVideoType` (`atv`/`omv`/`ugc`) and `YouTubeOfficialAlbum` candidate mapping and official-track ranking in `go/internal/resolvers/youtube.go`, `youtube_album.go`, and `ranking.go`, plus automatic stale-cache invalidation and live resolution fallback in `go/internal/app/router.go` (`retryOpenAfterCacheMiss`).
- Hermetic unit and router tests in `go/internal/library/track_source_cache_test.go`, `go/internal/resolvers/m50_track_source_cache_test.go`, and `go/internal/app/m50_track_source_cache_test.go`.

### Verification

- `TestTrackSourceCacheUpsertLookupRedactionAndTTL`, `TestTrackSourceCacheFailureEvictionAndRecovery`, `TestYouTubeOfficialATVRankingAndSiblingAlbumContainerCaching`, `TestM50RouterCachedCandidateFailureFallsBackToLiveOpen`, `make proto-check`, `make version-check`, and `make verify` pass.

## [0.54.0] - 2026-12-08

### Milestone

UI Milestone 49 — Home "Recently Played" Album Shortcuts
([SPEC.md §8 UI M49](SPEC.md#ui-milestone-49-home-recently-played-album-shortcuts-album-deduplication)).

### Added

- `LibraryStore.ListRecentAlbums` (`go/internal/library/recent_albums.go`) and `library.history.recentAlbums` (`go/internal/app/recent_albums.go`, `router.go`): bounded newest-first paginated scan over `play_history` deduplicating by `CanonicalAlbumKey` and normalized `(artist_name, album_title)` while preserving newest `played_at_unix` / `last_track_title`, coalescing missing MBID/cover/artist/swarm metadata from older plays, omitting entries without album identity, and performing offline-safe local SQLite enrichment from `saved_albums`, `metadata_cache`, and on-disk artwork (`metadata.ExtractAccentHex`) with zero network calls.
- `HomeView.qml` album shortcut context menu (`contextMenuHomeRecent`, `MenuActions.albumCard`), `playAlbumRequested` / `pinOfflineRequested` / `openAlbumSearchRequested` signals wired in `Main.qml`, and `HintRegistry.qml` registration for `homeRecentAlbumCard` and `contextMenuHomeRecent`.
- Hermetic Go tests (`go/internal/library/recent_albums_test.go`, `go/internal/app/m49_recent_albums_test.go`) and offscreen Qt/QML test `test_m49_ui` (`ui/tests/test_m49_ui.cpp`).

### Changed

- Switched `HomeView.qml`'s **Recently Played** shelf from track-level `library.history.list` (`homeRecentTrackCard`) to deduplicated album shortcuts (`library.history.recentAlbums`, `homeRecentAlbumCard`), navigating directly to `AlbumView` with instant-navigation hints (or falling back to album search when `album_mbid` is empty) while leaving `ListPlayHistory` and `library.history.list` unchanged for existing callers.

### Verification

- `CGO_ENABLED=0 go test -count=1 ./go/internal/library/... ./go/internal/app/...`, `go test -race -count=1 ./go/internal/library/... ./go/internal/app/...`, `m49_ui`, `m24_ui`, `m24_1_ui`, `bridge_smoke`, `make version-check`, `make proto-check`, `make workflow-test`, and `make verify` pass.

## [0.53.0] - 2026-12-08

### Milestone

UI Milestone 48 — Diff-Aware Verification Speed & CMake Version Isolation
([SPEC.md §8 UI M48](SPEC.md#ui-milestone-48-diff-aware-verification-speed--cmake-version-isolation)).

### Changed

- Removed `VERSION` from `CMakeLists.txt`'s `project(...)` declaration while keeping `CMAKE_CONFIGURE_DEPENDS` and `peerpolis_version.h`, preventing milestone version bumps from invalidating and recompiling all QML AOT targets during landing builds.
- Upgraded `scripts/verify-smart.sh`: fixed `TestImports` transitive closure leak, scoped local `go test -race` to directly changed packages (`VERIFY_FULL_RACE=1` / `make verify-full` keeps full `-race`), unified mixed `go+ui` diffs instead of falling back to full `make check`, gated `bridge_smoke` and `embedded_node` strictly on relevant changes, and added `compute_affected_ui_tests` for targeted Qt/CTest runs.

### Verification

- `make workflow-test`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.52.0] - 2026-12-08

### Milestone

UI Milestone 47 — YouTube Music Per-Track Album Download & Live Progress Sync
([SPEC.md §8 UI M47](SPEC.md#ui-milestone-47-youtube-music-per-track-album-download--live-progress-sync)).

### Fixed

- Fixed selecting and downloading a YouTube Music album source from Choose Source (including per-track fallback sources without a structured `YouTubeAlbumID`, paired with Core M22): tracked per-job `OfflineTrackSpec` metadata across `startYouTubeAlbumOfflineDownload` and `onYouTubeJobEvent`, accepted both `"imported"` and `"duplicate"` daemon file states, upserted canonical album track keys (`RecordingMBID`), and emitted live initial/incremental `offline.progress` snapshots for the album progress bar.
- Unwrapped gRPC status messages in `MapYouTubeGRPCError` so sanitized errors avoid leaking raw `rpc error: code = ...` envelopes.

### Verification

- `TestM47YouTubePerTrackAlbumSourcePinAndLiveProgress`, `make version-check`, `make proto-check`, and `make verify` pass.

## [0.51.0] - 2026-12-08

### Milestone

UI Milestone 46 — Album Download Progress & Stale Error State Reconciliation
([SPEC.md §8 UI M46](SPEC.md#ui-milestone-46-album-download-progress--stale-error-state-reconciliation)).

### Fixed

- Reconciled stale per-track `"Network error while downloading."` pin rows and retained album download progress snapshots whenever tracks are already downloaded on device (via per-track downloads, cross-key/YouTube sync, or retry): `OfflinePinStore.FindPresentDeliberatePinByTrack` & `ReconcilePinnedMatchingRows`, `OfflinePinOptions.PreservedTracks`, `Router.reconcileRetainedOfflineScopes`, and `reconcileSessionTracksWithPins` keep SQLite pins, `DownloadSession` rows, `offline.progress` percentages/counts, and `offline.list` coherent.
- Suppressed stale terminal failure badges (`TrackRow.qml`) on tracks already verified `"downloaded"` and added reactive local-truth progress reconciliation (`AlbumView.qml::reconcileProgressSnapshot`) so the album progress bar percentage and track badges never lag behind actual downloaded tracks.

### Verification

- `TestM46ReconcilePinnedMatchingRowsHealsAlbumErrorPin`, `TestM46PinItemsWithOptionsPreservesScopeTracksOnSubsetRetry`, `TestM46ReconcileRetainedOfflineScopesUpdatesAlbumPercentAndClearsError`, `m29_availability_ui` (`albumProgressReconcilesDownloadedTracksAndHidesStaleNetworkError`), `make version-check`, and `make verify` pass.

## [0.50.0] - 2026-12-08

### Milestone

UI Milestone 45 — Remove Persistent Empty Skeleton Rows in Album Tracklist
([SPEC.md §8 UI M45](SPEC.md#ui-milestone-45-remove-persistent-empty-skeleton-rows-in-album-tracklist)).

### Fixed

- Fixed `AlbumView.qml` rendering 6 permanent `albumTrackRowSkeleton` placeholder rows below loaded album tracklists because `visible: albumView.loading && !albumView.loaded` was bound on the non-visual `Repeater` instead of gating `model` count (`(albumView.loading && !albumView.loaded) ? 6 : 0`) and delegate visibility.

### Verification

- `m29_availability_ui` (`albumTracklistHasZeroSkeletonRowsAfterLoad`), `make version-check`, and `make verify` pass.

## [0.49.0] - 2026-12-08

### Milestone

UI Milestone 44 — Specific Active Stream Origin Labels (YouTube Music, Archive.org, BitTorrent, Debrid, Addon & PeerPolis)
([SPEC.md §8 UI M44](SPEC.md#ui-milestone-44-specific-active-stream-origin-labels-youtube-music-archiveorg-bittorrent-debrid-addon--peerpolis)).

### Changed

- Replaced the generic `"Addon"` origin label shown beside the active track's codec and audio quality pill with the actual stream source across `PlayerBar`, `NowPlayingSheet`, `QueuePanel`, and `SourcesPanel` via shared `Theme.formatStreamOrigin(...)`.
- Exposed `streamProviderKind` and `streamDebridProviderName` on `AudioController` (`ui/cpp/audio_controller.h/.cpp`) and ensured `OpenExternalPublicStream`, Torznab candidates, and PeerPolis daemon hits preserve structured `delivery` (`swarm`, `peerpolis`) and `provider_kind` metadata (`YouTube Music`, `Archive.org` / `Internet Archive`, `BitTorrent` / `BitTorrent • <Indexer>`, `<Debrid>`, `<Addon Name>`, `PeerPolis (<Group>)`, `PeerPolis Public`, and local pin origins).

### Verification

- `TestM44OpenExternalTorrentSetsSwarmDeliveryAndPreservesOrigin`, `TestM44TorznabCandidateDefaultsToSwarmDelivery`, `audio_controller` (`multiTierSourcesFallbackAndStreamTelemetry`), `m35_ui` (`m44SpecificOriginLabelsInPlayerBarSheetQueueAndSources`), `make version-check`, and `make verify` pass.

## [0.48.0] - 2026-12-08

### Milestone

UI Milestone 43 — Audio Quality Telemetry (Codec, Bitrate, Sample Rate, Bit Depth)
([SPEC.md §8 UI M43](SPEC.md#ui-milestone-43-audio-quality-telemetry-codec-bitrate-sample-rate-bit-depth)).

### Added

- Technical audio quality telemetry (`codec`, `bitrate_kbps`, `sample_rate_hz`, `bit_depth`, `channels`, `quality_probed`) across `StreamCandidate`, `AlbumSource`, Core M21 (`0.36.0+`) `OpenArchiveStream`/`YouTubeStreamCandidate`/`LibraryItemInfo` mappings, pure-Go local file header probing (`ProbeLocalAudioFile` for FLAC, WAV, Ogg/Opus, MP3), and Torznab release-title hint extraction (`ParseQualityHintsFromText`).
- Live `libmpv` audio stream property observation in `MpvBackend` (`audio-bitrate`, `audio-params/samplerate`, integer `audio-params/format`, `audio-params/channel-count`) wired through `AudioController` (`streamSampleRateHz`, `streamBitDepth`, `streamChannels`, `streamQualityProbed`), upgrading unprobed release hints upon playback confirmation without reporting decoded float/s32 lossy precision as bit depth.
- Unified quality formatting via `Theme.formatAudioQuality` across `PlayerBar`, `NowPlayingSheet`, `QueuePanel`, `SourcesPanel` (Active Stream Telemetry & candidate pills), and `AlbumSourcesDialog`, labeling unprobed title-derived metrics with `(hint)`.

### Verification

- `TestCompatAudioQualityTelemetry`, `TestM43ParseQualityHintsFromText`, `TestM43ProbeLocalAudioFileFLACAndWAV`, `TestM43MapYouTubeCandidateQualityFields`, `TestM43AlbumSourceDominantQualityAndDedupeCopy`, `audio_controller` (`multiTierSourcesFallbackAndStreamTelemetry`, `m43LiveAudioParamsAndHintOverride`), `m35_ui` (`m43QualityDisplayAcrossPlayerAndSources`), `m22_dialog_ui` (`albumSourcesQualityTelemetryAndHintLabel`), `make version-check`, and `make verify` pass.

## [0.47.0] - 2026-12-08

### Milestone

UI Milestone 42 — Configurable Home Discover & Popular / Genre / Decade Shelves
([SPEC.md §8 UI M42](SPEC.md#ui-milestone-42-configurable-home-discover--popular--genre--decade-shelves)).

### Added

- Configurable Home Discover preferences (`HomeDiscoverSettings` in `go/internal/config/settings.go`): toggles for `Popular Albums (All-Time)`, `Popular This Month`, `Popular by Genre` (with `selected_genre`), `Popular by Decade` (with `selected_decade`), and `Fresh Community Releases` (now disabled by default).
- ListenBrainz sitewide popular release-group queries (`GetSitewidePopularReleases` for `all_time` and `this_month`) and MusicBrainz release-group genre/decade discovery (`DiscoverReleaseGroupsByGenre`, `DiscoverReleaseGroupsByDecade`) wired into `MetadataAggregator.GetHomeWithOptions` with SQLite caching, Cover Art Archive thumbnails, and `catalog.home` filter overrides.
- Inline shelf toggle chips and genre/decade selectors in `HomeView.qml`, matching settings controls in `SettingsView.qml` (`Home Discover Shelves`), `SettingsHelp.qml` descriptions, and `HintRegistry.qml` entries.

### Verification

- `TestM42HomeDiscoverShelvesToggleAndFilter`, `TestM42RouterSettingsUpdateAndCatalogHomeShelves`, `m24_ui` (`homeDiscoverControlsPersistPreferences`, `settingsCatalogHasNoOrphans`), `m24_1_ui`, `make version-check`, and `make verify` pass.

## [0.46.0] - 2026-12-08

### Milestone

UI Milestone 41 — Failed Album Dismiss Coherence, Download Track Badge Truthfulness & Per-Track Retry
([SPEC.md §8 UI M41](SPEC.md#ui-milestone-41-failed-album-dismiss-coherence-download-track-badge-truthfulness--per-track-retry)).

### Fixed

- Album "Download failed" dismiss/cancel coherence:
  - Keep `OfflineScopeState` in `"downloading"` while `pending > 0` and keep running `offlineScopeProgress.snapshot()` updates non-terminal until `terminal` is finalized, then release `activeJobs` before emitting the terminal snapshot (`go/internal/library/offline_progress.go`, `offline_pin_m12.go`) so `offline.dismiss` never rejects a `"Download failed"` card with `not_terminal`.
  - Avoid masking an active or paused download snapshot with an optimistic `"error"` card when `offline.pin` fails with `paused_exists`/`pin_busy` (`ui/qml/Main.qml`).
- Downloads -> Tracks truthfulness and per-track Retry:
  - Gate `pin_kind` ("Downloaded" / "Auto-cache" / "Prefetch") across session, YouTube, legacy, and QML Downloads rows/tracks (`go/internal/app/downloads.go`, `youtube.go`, `ui/qml/views/DownloadsView.qml`) so failed, canceled, or pending items never render a green `Downloaded` pill.
  - Add per-track `Retry` action (`downloadTrackRetry_<track_key>` in `DownloadsView.qml`, `HintRegistry.qml`, and `downloads.trackAction` `action: "retry"` in `go/internal/app/downloads.go`) on failed tracks across offline sessions and YouTube jobs.

### Changed

- Build and verification performance across worktrees and landing hooks: `make verify` routes through `scripts/verify-smart.sh` (classifying `docs`, `version`, `scripts`, `ui-only`, `go-only` with `go list` reverse-closure + selective `embedded_node`/`bridge_smoke`, or `full` via `VERIFY_FULL=1` / `make verify-full`), removes hardcoded `-count=1` from local `test-go`/`test-go-embedded`, enables cross-worktree `ccache` (`CCACHE_BASEDIR`, `CCACHE_NOHASHDIR=true`) and parallel `ctest --parallel $(CTEST_JOBS)`, preserves `build/lib/libmusiccore.h` timestamps when C-ABI exports do not change, narrows `validate-packaging`/`version-surfaces` to `build-app`, and updates `scripts/post-commit-build.sh` to skip unaffected `core-lib` builds and build only `--target peerpolis-music` on `main`.

### Verification

- `TestM41OfflineScopeStateKeepsDownloadingWhilePendingAndReleasesBeforeTerminalEmit`, `TestM41FailedTrackOmitsPinKindWhilePinnedKeepsIt`, `TestM41DownloadTrackActionRetryValidationAndLaunch`, offscreen Qt tests (`m36_ui`, `m27_ui`, `m24_1_ui`), `make version-check`, and `make verify` pass.

## [0.45.0] - 2026-12-08

### Milestone

UI Milestone 40 — Local / Cached Playback Fast-Path
([SPEC.md §8 UI M40](SPEC.md#ui-milestone-40-local--cached-playback-fast-path)).

### Changed

- Instant local playback fast-path (`go/internal/resolvers/resolver.go`): check client `offline_pins` and co-located `peerpolisd` library/auto-cache pins (`DaemonLibraryLookup` via `ListLibraryPins` + `ResolveLibraryPath`) before any P2P or external provider query, and short-circuit normal Play (`IncludeExternal == nil && !ForceYouTube`) immediately whenever a verified `file://` `TierLocal` candidate is ready on disk, avoiding `daemon.Search` network stalls and never substituting online streams for cached tracks. Explicit Sources panel lookups (`IncludeExternal != nil`) still query group peers as before.

### Verification

- `TestM40PlayFastPathSkipsRemoteSearchForOfflinePinAndDaemonLibraryCache`, Go test suites (`CGO_ENABLED=0`, `-race`, `-tags embedded_node`), `make version-check`, and `make verify` pass.

## [0.44.0] - 2026-12-08

### Milestone

UI Milestone 39 — Neutral Dark Scrim & Library Palette Fix
([SPEC.md §8 UI M39](SPEC.md#ui-milestone-39-neutral-dark-scrim--library-palette-fix)).

### Fixed

- `Theme.tintColor` (`ui/qml/theme/Theme.qml`): handle QML `color` objects (`Theme.bgCanvas`, `Theme.bgElevated`, `Theme.statusWarning`, `Theme.statusError`, etc.) instead of checking `.length` on non-string values and falling back to `#1DB954` green; restores the dark modal scrim in `OverlayPanel.qml` and neutral card/row backgrounds in `LibrarySectionCard.qml`.
- Regression color assertions in `ui/tests/test_m22d_ui.cpp` and `ui/tests/test_m31_ui.cpp`.

### Verification

- `make version-check`, offscreen Qt tests (`m22d_ui`, `m31_ui`, and full `ctest`), and `make verify` pass.

## [0.43.1] - 2026-12-08

### Fixed

- Addons ↔ Go YouTube wire schema (`ui/qml/views/AddonsView.qml`, `go/internal/app/youtube.go`, `ui/tests/test_m38_ui.cpp`): align `youtube.probe`, `youtube.install`, `youtube.config.get`, and `youtube.config.set` to the canonical Go fields (`state`, `yt_dlp_version`, `yt_dlp_source`, `upgrade`, flat config) with Go compatibility handling for nested `config` and `allow_upgrade`, so toggling YouTube Music Enabled in Addons persists to `peerpolisd`.
- Interactive resolve timeout & YouTube Stage-B budget (`go/internal/app/router.go`, `go/internal/resolvers/resolver.go`): raise `interactiveResolveTimeout` to `24s` and grant Stage B YouTube Music an `18s` provider budget when interactive searches run (preserving `interactiveExternalBudget` for fast Stage A providers), while preserving sanitized YouTube error messages instead of replacing them with `"Provider request failed."`.
- Disabled YouTube capability feedback & Sources fallback (`go/internal/resolvers/youtube.go`, `resolver.go`, `ui/cpp/audio_controller.*`, `ui/qml/components/SourcesPanel.qml`, `HintRegistry.qml`): populate `youtube_capability_state = "disabled"` and hint without emitting `ProviderErrors`, wire `force_youtube: true` through `AudioController::resolveSourcesForTrack` / `searchYouTubeSource()`, and add an explicit **"Search YouTube Music"** action in `SourcesPanel.qml` whenever YouTube Music is supported on `peerpolisd` and Stage B was skipped or returned no candidates.

### Verification

- `make version-check`, Go test suites, offscreen Qt tests (`m38_ui` and full `ctest`), and `make verify` pass.

## [0.43.0] - 2026-12-08

### Milestone

UI Milestone 38 — YouTube Music as a Configurable Content Source
([SPEC.md §8 UI M38](SPEC.md#ui-milestone-38-youtube-music-as-a-configurable-source)).

### Added

- `youtube_music` (`YouTube Music`) as the fifth configurable kind in `config.PlaybackSettings.SourceOrder` (default last) alongside `WeakTorrentMinSeeders` (`1..10`, default `2`) and `NormalizeSourceOrder` / `DefaultSourceOrder` updates.
- Daemon Core M20.3 (`peerpolisd >= 0.35.0`) YouTube RPC bridge (`go/internal/daemon/youtube.go`, `youtube_watcher.go`) and `FeatureYouTube` capability gating (`compat.go`, `capabilities.go`, `ui/cpp/core_bridge.cpp`) — extraction/downloading remains exclusively in `peerpolisd`.
- 3-stage conditional stream & album resolver evaluation around `youtube_music` (`go/internal/resolvers/usability.go`, `youtube.go`, `youtube_album.go`): consults YouTube Music only when earlier sources yield no usable candidate (nothing found or only uncached torrents below `weak_torrent_min_seeders` seeders), with `"Play anyway"` (`allow_weak_torrents`) override and lossless-preservation for weak torrents; fixed external candidate dedupe key hashing (`sha256` on normalized archive/YouTube IDs).
- SQLite migration `018_youtube_source.sql` (`youtube_job_meta` + `album_cache_jobs` source metadata columns) and `library.YouTubeMetaStore` enabling stream cache, prefetch, album auto-cache, co-located and remote-mirror offline pinning (`offline.pin`, `LibraryPinInfo`), and `availability` inference (`downloaded` vs `cached`).
- App command handlers (`youtube.probe`, `youtube.install`, `youtube.config.get`, `youtube.config.set`, `youtube.search`, `youtube.download.start`, `youtube.jobs`, `youtube.job`, `youtube.job.cancel`, `youtube.job.retry`, `youtube.download.remove`), Downloads classifier/list/items/verify/retry/remove parity (`youtube:<job_id>` rows and `parent_session_id` dedupe), and `debuglog` privacy redaction (`youtube.*`, `googlevideo_url`, `yt_dlp_url`, `binary_path`, `ffmpeg_path`, `user_agent`).
- C++ `AudioController` properties/invokables (`streamDelivery`, `weakFallbackOnly`, `youtubeCapabilityState`, `youtubeCapabilityHint`, `playWeakAnyway`, `searchYouTubeSource`) and QML surfaces across `SettingsView.qml`, `AddonsView.qml`, `SourcesPanel.qml`, `AlbumSourcesDialog.qml`, `DownloadsView.qml`, `SettingsHelp.qml`, and `HintRegistry.qml` (plus `m38_ui`, `m34_ui`, and Go test coverage).

## [0.42.0] - 2026-12-08

### Milestone

UI Milestone 27.2 — Remote-Daemon Library Mirror
([SPEC.md §8 UI M27.2](SPEC.md#ui-milestone-272-remote-daemon-library-mirror)).

### Added

- Configurable local mirror settings (`config.MirrorSettings`: `enabled`,
  `dir`, `max_bytes` with 10 GiB default and 256 MiB floor) and lazy
  `Paths.MirrorDir` (`library-mirror`, never pre-created by `EnsureDirs()`).
- SQLite migration `017_library_mirror.sql` (`library_mirror_items` +
  reference-counted `library_mirror_refs` across overlapping scopes) and
  pure-Go `MirrorStore`, `MirrorManager`, and `MirrorReconcile` in
  `go/internal/library/mirror*.go`:
  - Path-traversal-safe `Artist/Album/Track` relative layout (`SanitizeMirrorRelPath`
    plus symlink-escape guards and deterministic collision disambiguation).
  - Single physical copy per `content_id` per machine across album, playlist,
    liked, and track scopes.
  - Trusted daemon HTTP Range stream download (`daemon.Client.TrustedStreamOrigins` /
    `IsTrustedStreamURL`), SHA-256 + byte-size staging verification, and
    atomic promotion into `MirrorDir`.
  - Offline SHA-256 reconciliation (re-attaching locally moved mirror files,
    updating `offline_pins`, and reporting missing/corrupt/orphan items
    truthfully without silent deletions) and online daemon `rel_path` rename sync.
  - Bounded LRU eviction (`max_bytes`) over `auto_cache`/`prefetch`/unreferenced
    items while protecting active deliberate pins and actively playing tracks.
- Router commands `library.mirror.status`, `library.mirror.setConfig`,
  `library.mirror.reconcile`, `library.mirror.evict`, and `library.mirror.items`,
  plus active playback tracking and offline playback directly from the mirror.
- Storage provenance badges (`storage_provenance`: `mirror` vs `daemon_library`
  vs `legacy_offline`), `SettingsView.qml` mirror settings/maintenance card,
  `DownloadsView.qml` `"Locate in mirror"` reconciliation action, `LibraryView.qml`
  mirror status & provenance pills, `SettingsHelp.qml`, and `HintRegistry.qml`
  entries.

### Changed

- Updated `daemonLibraryPinner`, `offline_pin_service.go`, `album_cache_source.go`,
  `discovery.go`, `downloads.go`, and `availability.go` to materialize remote-daemon
  pins and auto-cache items through `MirrorManager` (leaving the legacy flat
  `offline/` directory deprecated and preserving zero-copy canonical `abs_path`
  behavior untouched whenever `LocalDaemon() == true`).
- `downloads.verify` now verifies mirror-backed files directly on disk even
  while offline.
- Updated `ui/tests/test_m24_ui.cpp` `SettingsHelp` catalog count expectation
  from `95` to `100`.

### Verification

- Pure-Go unit and integration tests (`go/internal/config/config_test.go`,
  `go/internal/library/mirror_test.go`, `go/internal/daemon/m27_2_trusted_test.go`,
  `go/internal/app/m27_2_mirror_test.go`) under `CGO_ENABLED=0` and `-race`,
  plus `go vet`.
- Offscreen Qt6/QML tests (`m27_2_ui`, `m27_ui`, `m27_1_ui`, `m31_ui`, `m37_ui`,
  `m24_ui`, `m24_1_ui`, 45/45 `ctest` suite), `make proto-check`,
  `make version-check`, `make release-check`, `make version-surfaces`, and
  `make verify`.

## [0.41.0] - 2026-12-07

### Milestone

UI Milestone 37 — Library Policy & Promotion Counters in Settings
([SPEC.md §8 UI M37](SPEC.md#ui-milestone-37-library-policy--promotion-counters-in-settings)).

### Added

- SemVer compatibility gates in `go/internal/daemon/compat.go` for Core M19.3
  (`LibraryPolicyVersionSupported`, `0.31.0`) and Core M19.4
  (`LibraryPromotionTelemetryVersionSupported`, `0.32.0`).
- `LibraryConfigUpdate` and `(*Client).UpdateLibraryConfig` in
  `go/internal/daemon/library.go` supporting policy-only, `library_dir`-only,
  and combined `SetLibraryConfig` updates (preserving `SetLibraryConfig`
  compatibility).
- `library.config` and `library.setConfig` policy projection and pre-RPC
  validation in `go/internal/app/library_storage.go` (`policy_supported`,
  `policy_message`, normalized `policy`, `auto_cache_max_total_bytes`,
  `auto_cache_budget_authority`, `policy_restart_required`).
- `ReasonCountDTO`, `LibraryPromotionTelemetryDTO`, `library_promotion_supported`,
  and `library_promotion` projection on `diagnostics.get` in
  `go/internal/app/identity_diagnostics.go`.
- Auto-promotion policy editor (MiB/% units, origin toggles, validation, dirty
  gating, Apply/Reset, budget/authority summary, policy restart notice) and
  promotion/dedupe/eviction telemetry counters + sorted reason breakdowns inside
  the **Content Library (peerpolisd)** card in `ui/qml/views/SettingsView.qml`,
  with capability notices for `< 0.31.0` and `< 0.32.0`, `SettingsHelp.qml`
  copy, and `HintRegistry.qml` schema-v2 entries.

### Changed

- `SettingsView.loadLibraryConfig()` now refreshes both `library.config` and
  `diagnostics.get` (`connections_limit: 1, trackers_limit: 1`) so Refresh and
  policy saves update both policy and promotion telemetry.
- Updated `ui/tests/test_m24_ui.cpp` catalog count expectation from `87` to `95`
  for the eight new `library.*` settings help entries.

### Verification

- Go unit tests in `go/internal/daemon/m37_library_policy_test.go` and
  `go/internal/app/m37_library_policy_test.go` (`CGO_ENABLED=0` and `-race`).
- Offscreen QML tests (`m37_ui`, `m27_ui`, `m24_ui`, `m24_1_ui`, full `ctest`)
  with zero QML warnings; `make proto-check`, `make workflow-test`,
  `make version-check`, `make release-check`, `make version-surfaces`, and
  `make verify` pass.

## [0.40.1] - 2026-12-07

### Milestone

UI Milestone 26.6.2 — Version-Gate Pending `[source]` Re-Apply
([SPEC.md §8 UI M26.6.2](SPEC.md#ui-milestone-2662-version-gate-pending-source-re-apply)).

### Added

- `daemon.DiscoverySavePreservesPendingSourceConfig(raw)` in
  `go/internal/daemon/compat.go` gated at `peerpolisd >= 0.29.0` (Core M18.4.1).

### Changed

- `handleDebridSourceDiscoverySet` in `go/internal/app/debrid_source.go` now
  skips `reapplyPendingSourceConfig` when the connected daemon is known to be
  `>= 0.29.0`, avoiding redundant `SetDebridSourceConfig` double writes while
  preserving `pendingSourceConfig` and `config_restart_required = true` until
  daemon restart; `< 0.29.0` and unknown-version daemons keep the re-apply
  workaround.

### Verification

- Table-driven `compat_test.go` cases and app-layer `TestM26_6_2DiscoverySetReapplyVersionGate`
  regression tests (`CGO_ENABLED=0` and `-race`), existing `TestM26_6` /
  `TestM26_6_1` suites, `make proto-check`, `make version-check`,
  `make release-check`, and `make verify`.

## [0.40.0] - 2026-12-07

### Milestone

UI Milestone 31 — Library "All" Tab & Liked Songs Rendering
([SPEC.md §8 UI M31](SPEC.md#ui-milestone-31-library-all-tab--liked-songs-rendering)).

### Added

- `library.overview` command (`go/internal/app/library_overview.go`, registered in
  `go/internal/app/router.go`) returning deterministic, bounded snapshots
  (`liked_songs`, `liked_keys`, `playlists`, `saved_albums`, `followed_artists`),
  section counts (`counts`), clamped `section_limit` (default 20, `1..200`),
  query filtering, non-null empty arrays (`[]`), and `daemon_connected` state.
- `CountLikedSongs` and `sanitizeLikedSong` helpers in `go/internal/library/store.go`
  ensuring `Title` (falling back to `TrackKey`) and `AvailabilityTier` (defaulting
  to `"unknown"`) are always populated on `library.liked.list` and `library.overview`.
- Reusable `LibrarySectionCard` (`ui/qml/components/LibrarySectionCard.qml`) providing
  a section header, live item count badge, per-section collapse/expand toggle
  (`librarySectionCollapse_*`), `"Show all"` jump button (`librarySectionViewAll_*`),
  empty state (`librarySectionEmpty_*`), and filtered-empty state.
- Default **"All"** tab (`libraryTab_all`, `activeTab: "all"`) in `LibraryView.qml`
  displaying **Liked Songs**, **Playlists**, **Saved Albums**, and **Followed Artists**
  simultaneously in bounded preview containers while keeping offline/daemon-disconnected
  SQLite rendering functional and `library.liked.list` compatibility intact.
- Schema-v2 `HintRegistry.qml` entries for `librarySectionCollapse_` and
  `librarySectionViewAll_`, plus `LibrarySectionCard` manifest coverage in
  `test_m24_1_ui.cpp`.

### Fixed

- Fixed blank **Liked Songs** rows in `ui/qml/views/LibraryView.qml` where
  `likedTrackRow` (`TrackRow`) omitted bindings for `title`, `artistName`,
  `albumTitle`, `albumMbid`, `artistMbid`, `coverUrl`, `durationMs`, `durationText`,
  and `availabilityTier` (with safe `item` fallbacks), and restored `TrackRow`'s
  native `Accessible.name` projection.
- Fixed `onUnpinOfflineRequested` signal arity (4 arguments -> 3 arguments) on both
  `likedTrackRow` and `plTrackRowItem` in `LibraryView.qml`.
- Added `onCoreConnectedChanged` retry in `LibraryView.qml` and updated
  `focusActiveList()` to support `"all"` mode.

### Verification

- `go/internal/app/m31_library_test.go` covering `library.overview` and
  `library.liked.list` (empty arrays, newest-first ordering, `section_limit`
  bounds/clamping, query filtering, legacy metadata fallback, and offline mode)
  under `CGO_ENABLED=0` and `-race`.
- Offscreen QML tests (`test_m31_ui`, `test_m16_focus`, `test_m24_1_ui`, full
  43-test `ctest` suite) with zero QML warnings; `make version-check`,
  `make version-check-test`, `make proto-check`, `make version-surfaces`,
  `make release-check`, and `make verify` pass.

## [0.39.0] - 2026-12-07

### Milestone

UI Milestone 34 — Source Ordering Configuration
([SPEC.md §8 UI M34](SPEC.md#ui-milestone-34-source-ordering-configuration)).

### Added

- Persisted `playback.source_order` configuration in `config.PlaybackSettings`
  over canonical remote source kinds (`archive`, `debrid_cached`,
  `peerpolis_groups`, `public_swarm`) with alias normalization, deduplication,
  backfill, and a default placing **Internet Archive** first and **Debrid Cached**
  second (`Local` on-disk files always rank first).
- Unified Go ranking engine (`go/internal/resolvers/ranking.go`: `SourceRankingPolicy`,
  `ClassifyCandidateSourceKind`, `ClassifyAlbumSourceKind`, `DescribeSourceOrder`,
  `RankCandidatesWithPolicy`, `SortAlbumSourcesWithPolicy`) shared across track
  and album source resolution.
- `source_order_applied` and `ordering_summary` on `stream.resolve` and
  `album.sources.resolve`, plus `AudioController.sourcesOrderingSummary`.
- Post-render Debrid re-ranking in `go/internal/app/album_sources_debrid.go`:
  `SortAlbumSourcesDTOs` updates `Rank` and emits `ranked_keys` on
  `album.sources.progress` (`phase: "debrid"`) while preserving `SourceID` and
  `selectedSourceKey`.
- **Source Priority Order** controls (Move Up, Move Down, Reset Order, and active
  order summary) in `SettingsView.qml` (`SettingsHelp` + `HintRegistry` entries),
  and visible active-order banners in `SourcesPanel.qml` and `AlbumSourcesDialog.qml`.

### Changed

- `rankCandidates` and `sortAlbumSources` delegate to `RankCandidatesWithPolicy`
  and `SortAlbumSourcesWithPolicy`, preserving legacy `prefer_peerpolis_groups`
  and `prefer_debrid_over_swarm` compatibility.
- Cached `album.sources.resolve` sessions immediately re-apply the current
  `SourceRankingPolicy` and `ordering_summary` when `playback.source_order` changes.

### Verification

- Table-driven Go ranking, config round-trip, and app-layer cached-session /
  `phase: "debrid"` re-ranking tests (`CGO_ENABLED=0` and `-race`).
- Offscreen QML tests (`test_m34_ui`, `test_m24_ui`, `test_m24_1_ui`, full
  `ctest`) with zero QML warnings; `make proto-check`, `make version-check`,
  `make release-check`, and `make verify` pass.

## [0.38.0] - 2026-12-07

### Milestone

UI Milestone 36 — Downloads State & Track List Truthfulness
([SPEC.md §8 UI M36](SPEC.md#ui-milestone-36-downloads-state--track-list-truthfulness)).

### Added

- `downloads.items` now supports `cloud:` (and `debrid:`) download IDs, projecting
  the landed UI M32 `DebridContentStore` mapping files (`Get`, `LatestByAlbum`,
  `LatestByProviderHash`) with fallback to `job.Tracklist` + `SelectedFiles`
  (`MatchDebridJobTracks`) and `SelectedFiles`, or an explicit
  `"Track list unavailable for this cache job."` notice when no track metadata exists.
- Unified Go download classifier and deduper (`classifyDownloadRow`, `projectDownloads`)
  covering sessions, live telemetry scopes, Debrid cloud jobs, Internet Archive jobs,
  auto-cache jobs, standalone stream transfers, and legacy offline pins across
  Active, Completed, and Failed & Canceled before filtering, sorting, and pagination.
- Truthful Debrid row copy in Downloads: state labels (`Queued on Debrid`,
  `Caching on Debrid`, `Cached on Debrid`, `Preparing download`, `Downloading to device`),
  safe wait-reason/handoff descriptions, and Debrid-specific non-destructive
  remove confirmation copy.

### Changed

- `downloads.list` and `downloads.stats` now compute `counts` from the same
  classified and deduplicated projection; `DownloadsView.qml` and `Main.qml` read
  `counts.active_tab` directly instead of adding `cloud_cache`/`auto_cache`/`transfers`
  on top of `active_tab`.
- `downloads.removeOffline` handles `cloud:<job_id>` via `DebridCloudManager.Delete`
  (marking the M32 mapping stale and optionally removing the remote provider
  torrent without touching local offline downloads); `downloads.bulk` (`clear_finished`)
  leaves `ready` Debrid cloud jobs untouched.
- Consumes the landed UI M32 mapping schema (`016_debrid_content_map.sql`) with no new
  SQLite migration and no new RPC.

### Fixed

- 100% `ready` Debrid cloud jobs no longer stay listed under Downloads → Active;
  they move to Completed (unless an auto-download handoff is actively queued or
  running, or deduped into a completed local session/pin row).
- Finished (`completed`/`seeding`/`error`/`canceled`) `debrid_hybrid` and external
  stream transfers no longer linger in Downloads → Active.
- Clicking **Tracks** on a Debrid download no longer wipes the expanded track list
  with an empty `downloads.items` reply or renders a blank expander; `cloud_cache`
  rows now expose `total_tracks`, `completed_tracks`, `bytes_total`, `artist_name`,
  and `album_mbid` (fixing **Open Album** visibility) while hiding the progress bar
  and **Show in Files** when inapplicable.

### Verification

- Failing-first Go tests (`TestM36ReadyCloudJobMovesFromActiveToCompleted`,
  `TestM36CloudDownloadItemsProjectsMappingAndFallbacks`) plus classifier matrix,
  stats consistency, dedupe precedence, non-destructive `cloud:` removal, and
  search/sort/pagination tests under `CGO_ENABLED=0` and `-race`.
- Offscreen QML suite (`test_m36_ui`, `test_m24_1_ui`, full `ctest`) with zero
  QML warnings; `make proto-check`, `make version-check`, `make release-check`,
  and `make verify` pass.

## [0.37.0] - 2026-12-07

### Milestone

UI Milestone 33 — Debrid-Aware Album Sources
([SPEC.md §8 UI M33](SPEC.md#ui-milestone-33-debrid-aware-album-sources)).

### Added

- Per-source Debrid availability in Album Sources, resolved after the rows render: one
  bounded check job per album/token updates each torrent row through the existing
  `album.sources.progress` stream with `phase:"debrid"` (`checking` → `cached` /
  `not cached`; `unknown` on timeout/error; `rate limited`; `unavailable` with a reason for
  no provider, unsupported provider, disabled Debrid or a v2-only hash).
- "Download via Debrid" for a cached row (Debrid delivery through the existing source
  session) and "Cache on Debrid & Download" for a `not_cached` row, with an explicit
  confirmation showing provider, coverage, release size, cache slots and the real
  automatic-download policy.

### Changed

- The album resolver no longer runs the synchronous per-release Debrid enrichment; the
  response is not delayed by availability checks and rows are never left without a state.
- Debrid availability answers carry provenance and a checked-at timestamp; cache hits show
  how old the answer is, and an explicit refresh re-checks live.
- A fresh cached M32 mapping is used as the Debrid answer (mapping provenance) and is
  demoted to `stale` only by a definitive negative.
- The dialog keeps the cache confirmation open, shows the resulting `caching` state and no
  longer promises an automatic download that the global setting disables.

### Fixed

- `DebridService.Enrich` no longer records a timeout or provider error as `not_cached`; a
  negative is published only when every configured provider answered.
- The Debrid result computed by the album resolver and the DTO it rendered can no longer
  disagree; the group's enriched state is written through to its candidates.
- "Debrid: not checked" and the loading-phase "Debrid: disabled in Settings" are gone;
  every row states what is known and why.

### Security/Privacy

- The check uses the existing client-side provider calls; only the configured provider
  receives a v1 info hash, and only for rows the user is looking at. Nothing new is
  persisted. Events and the audit log contain counts, states and opaque provider ids only.

### Verification

- Failing-first Go test for `checking` before and `cached` after the `debrid` event; timeout
  → `unknown`; mapping short-circuit and demotion; provider priority; cancellation; download
  confirmation; QML offscreen matrix for every state and the confirmation panel; hint
  inventory; `make verify` passes.

## [0.36.0] - 2026-12-07

### Milestone

UI Milestone 26.6.1 — Group Discovery Channel State
([SPEC.md §8 UI M26.6.1](SPEC.md#ui-milestone-2661-group-discovery-channel-state)).

### Added

- The group discovery selector now shows the Core M18.4.2 runtime state of every
  selected group and saved stale ID: Active, Listening, Inactive, Not joined,
  No key material, Topic unavailable, Group state unavailable, Not selected or
  State unavailable, with a last-publish line (relative time, "Not published
  yet", or "Not advertising") and never a fabricated countdown.
- A runtime summary (active/listening/needs-attention/not-selected), a checked-at
  timestamp, an explicit Refresh action and an Open Groups action for selected
  groups the daemon reports as not joined.
- Legacy-selected ineligible groups (personal/public/unknown tier) are now shown
  as "Saved, cannot activate" with a Remove action instead of an unreachable
  selection.
- A compact runtime line on the signed-discovery card (active / needs attention,
  marked "(last known)" while the daemon is offline).

### Changed

- `debrid.source.discovery.groups`, `debrid.source.discovery.set` and
  `debrid.source.status` project the daemon's `group_channels` (stable tokens,
  no topic name or secret); a save response now carries the full refreshed
  selector projection, so runtime badges and counts update without a second
  fetch.
- Daemons older than 0.30.0 keep the selector and static eligibility but show an
  explicit "runtime channel state unavailable" notice; nothing claims Active
  without a daemon token.

### Fixed

- The selector no longer promises "eligible" as if it were active, and cannot
  show a public/personal legacy selection without an explicit removal path.
- Test determinism for the metadata rate limiter: the client now routes every wait through an injectable sleep seam, and `TestRateLimitedHTTPClientEnforcesIntervalAndUserAgent` asserts the computed pacing against a fake clock instead of wall-clock timestamps recorded by the test server. The test is stable under `-race` and full-suite load, so `make verify` no longer needs the `GOFLAGS=-p=1` workaround.
- UI M35 progressive source events (`stream.resolve.progress`, `album.sources.progress`) are excluded from the debug last-event summary, so candidate, magnet and tracker payloads never leak into the debug view or the diagnostic export.

### Verification

- Failing-first Go tests for the channel projection and the old-daemon fallback;
  hermetic tests for every state/reason token, stale rows, missing channels,
  counts/warnings, version gates, set-response projection and offline cache.
- Offscreen QML runtime badge matrix, last-publish formatting, save-refresh,
  refresh-preserves-staged, fallback, legacy removal, Open Groups, offline
  staleness and accessibility; updated M24.1 hint inventory.
- `make proto-check`, `make version-check`, `make release-check` and
  `make verify` pass.

## [0.35.0] - 2026-12-07

### Milestone

UI Milestone 32 — Debrid Remote Cache & Album Content Mapping
([SPEC.md §8 UI M32](SPEC.md#ui-milestone-32-debrid-remote-cache--album-content-mapping)).

### Added

- An opt-in Debrid warm policy for content this peer downloaded locally from a
  public torrent that was not cached: `cache_downloaded_torrents` plus an
  explicit per-provider `cache_provider_ids` allow-list (both default off).
  Completed local downloads record the album/content mapping first and only
  then ask the coordinator whether a provider may be warmed; the warm job always
  persists `auto_download_after_cache=false`, so content that is already on this
  device is never re-downloaded.
- Migration `016_debrid_content_map.sql` with `debrid_content_map` (album key,
  catalog identity, v1/v2 info hash, provider id, provider-opaque torrent id,
  job link, state/attempts/timestamps) and `debrid_content_files` (track key,
  torrent file index, torrent-relative path, size, recording identity). No
  tokens, signed links, URLs, headers, magnets, trackers or local paths.
- A `debrid.cloud.submit` `mapping_id` input that powers the per-download
  **Cache on Debrid** action in Downloads; the server derives provider, hash,
  tracklist and file scope from the client-local mapping and the QML sends only
  the mapping id.
- A synthetic, cached Debrid source in Album Sources built from a fresh mapping
  when the normal album scan no longer finds the torrent, so the album remains
  playable from the provider. Existing sources are annotated with their mapping
  id/state instead of being duplicated.
- Aggregate mapping counters (`rows`, `cached`, `pending`, `failed`, `stale`,
  `files`) in `debrid.stats` and the Debrid diagnostics section.

### Changed

- `debrid_cloud_jobs` gains `origin`, `album_key` and `mapping_id`. Claims now
  order user-origin jobs before `playback_auto`/`local_warm` jobs, automatic
  submissions are bounded to one in-flight job per provider with a six-per-hour
  budget, and automatic paths never delete and recreate a canceled/errored job.
- Debrid playback uses the stored track→file hint (mapping source or an
  album-source candidate inspected during resolution) to skip the torrent
  inspection, with a single inspect+match fallback on a size mismatch; queued or
  downloading cloud jobs fail closed before inspecting.
- Completed download rows expose `debrid_map_id`, `debrid_map_state`,
  `debrid_map_checked_at` and `actions.cache_on_debrid`; Debrid cache rows get a
  mapping-backed track list for the Downloads manager.

### Security/Privacy

- The mapping is client-local and never sent to peerpolisd or a peer. Only the
  provider selected by the user receives the info hash, and only when the warm
  switch (or the explicit per-download action) allows it. Private/isolated group
  content and archive content are never eligible, and mapping rows record no
  provider secrets or local filesystem paths.

### Verification

- New library store/migration tests, resolver claim-order/scope/recreate tests,
  app warm/dedupe/opt-in/manual-action/source-injection tests, and offscreen QML
  tests for the settings consent surface, the downloads action and status copy;
  `make verify` passes.

## [0.34.0] - 2026-12-07

### Milestone

UI Milestone 35 — Sources Responsiveness & Interaction
([SPEC.md §8 UI M35](SPEC.md#ui-milestone-35-sources-responsiveness--interaction)).

### Added

- Progressive source discovery on both source surfaces: `stream.resolve.progress`
  and `album.sources.progress` events stream local/group rows first and provider
  rows as each provider answers, over the existing event bus and the existing
  commands (no new RPC).
- Phase headers with provider counters, per-provider error/timeout chips, a
  "Stop searching" action and a cached-results badge on Track Sources; a
  "Searching addons… / Inspecting releases…" indicator and provisional coverage
  rows on Album Sources.

### Changed

- Source rows are interactive as soon as they render: the context menu, play,
  copy, pin and ask-the-source-peer actions no longer wait for the slowest
  provider, and `sourcesLoading` only drives phase indicators and the refresh
  button.
- Album Sources renders local/group sources and per-provider coverage rows while
  the search continues; coverage is marked provisional until BEP 9 inspection,
  and Download / Cache on Debrid unlock only when the final response creates the
  source session.
- Interactive source budgets: 12 s end-to-end for `stream.resolve` (6 s per
  provider) and 25 s for the album dialog (8 s per provider/inspect); background
  warmup keeps the existing 45 s budget.
- Album source identity is now `source_key`; `source_id` remains the
  session-scoped ordinal and is never used as a merge key (prepares UI M34).

### Fixed

- Opening Sources for a different track no longer shows the previous track's
  candidates; closing the drawer/tab or the album dialog cancels the in-flight
  search, and late results for a superseded request are ignored.
- Album Sources cancellation now uses the same album key as the resolve when the
  album has no MusicBrainz ID.
- A provider failure or timeout no longer blanks the source list; it is shown as
  a provider notice next to the rows that succeeded.

### Verification

- Hermetic Go tests for phase ordering, per-provider deltas/dedupe, cancellation,
  handler deadlines, album provisional/inspect updates and the stable source key;
  C++ controller merge/staleness tests; offscreen QML tests for rows and context
  menus during loading, album progressive rows and zero QML warnings; `m24_1_ui`
  hint inventory green; `make verify` passes.

## [0.33.0] - 2026-12-06

### Milestone

UI Milestone 30 — Search History
([SPEC.md §8 UI M30](SPEC.md#ui-milestone-30-search-history)).

### Added

- A client-local recent-search list on the Search view's empty-query panel: the
  last 20 committed catalog queries, newest first, deduplicated by a normalized
  key (Unicode NFKC + case fold + diacritic removal + whitespace collapse), with
  one-click replay, per-entry removal and a confirmed "Clear all".
- `search.history.list|record|remove|clear|setEnabled` client-local commands
  backed by migration `015_search_history.sql`; they never call `peerpolisd`, a
  peer or a metadata provider, and one-character/symbol queries (`@`, `a`,
  `!!!`) are remembered like any other query.
- A "Remember recent searches" switch (default on) in the Search panel; turning
  it off persists the setting and deletes the searches stored on the device.

### Changed

- Enter in the search field is now a distinct commit from the 320 ms
  instant-search debounce: only explicit submits, primary result activations
  (open artist/album, play track/album, start radio) and history replays are
  remembered, so typing prefixes never enter the history.
- Replaying a recent search runs it with the `All` filter; filters are not
  stored in the history.

### Security

- `search.history.*` and `catalog.search` request/response payloads are fully
  redacted from debug command traces and the diagnostic export; search queries
  are never written to debug logs or telemetry. The history table stores no
  wall-clock timestamps, device identifiers or results, and a delete-generation
  token prevents an in-flight record from resurrecting a cleared entry.

### Verification

- Hermetic Go store/command/redaction tests (`-race`), offscreen QML state
  matrix for the empty-query panel, Enter-vs-debounce commit-point test and
  zero non-local command assertions; `m24_1_ui` hint inventory green;
  `make verify` passes.

## [0.32.0] - 2026-12-06

### Milestone

UI Milestone 26.6 — Group Discovery Selector
([SPEC.md §8 UI M26.6](SPEC.md#ui-milestone-266-group-discovery-selector)).

### Added

- A joined-group selector for group-scoped source discovery: a searchable
  modal with one row per group and separate Discover/Announce toggles,
  per-column select-all/clear with the 32-group limit, selected counts,
  disabled explanations for personal and public groups, and an empty state
  that links to the Groups screen; the user never copies a group ID.
- A `debrid.source.discovery.groups` client command that projects
  `groups.list` plus the live discovery config into eligible/ineligible rows,
  stale saved-ID rows, the current selection arrays, counts and warnings, with
  a Core M18.4 (peerpolisd >= 0.23.0) support gate.
- Explicit stale-ID handling: saved group IDs that the daemon no longer lists
  are shown and removable, never silently dropped or silently re-sent.

### Changed

- The global discovery switches now write the full state (both booleans and
  both group arrays); an omitted array means "keep the current list" and an
  explicit empty array means "clear".
- `debrid.source.status` always reports the discovery lists when loaded and
  adds `discovery_loaded`, `group_discovery_supported`,
  `group_discovery_reason` and a non-sticky `config_restart_required`; an
  offline daemon keeps the last known selection read-only.
- The comma-separated group-ID fields and the "Save groups" button were
  removed; the discovery card now shows a selection summary and opens the
  selector.

### Fixed

- Toggling a global discovery switch silently cleared both group lists (live
  and persisted in `[source]` TOML).
- Saving "Source policy & limits" silently erased the persisted group lists on
  the next daemon restart.
- Saving discovery while a `[source]` policy change was pending restart
  silently reverted the pending policy in TOML.
- The status returned right after a discovery save could show the previous
  selection because the client's discovery cache was not refreshed.
- Older M18.3 daemons no longer present an editable selector that would
  silently ignore the group fields.

### Verification

- Failing-first Go regressions for omitted-array preservation, config-set
  preservation, pending-config re-apply, cache refresh and the version gate.
- Hermetic Go tests for eligibility/ordering/stale rows/counts, dedupe,
  oversize rejection and offline/unsupported states.
- Offscreen QML state matrix (populated, empty, searching, stale, over-limit,
  unsupported, offline, saving, error) plus the no-ID-typing source scan and
  the updated M24.1 hint inventory.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.31.0] - 2026-12-06

### Milestone

UI Milestone 26.7 — Metainfo by Info-Hash for Fills
([SPEC.md §8 UI M26.7](SPEC.md#ui-milestone-267-metainfo-by-info-hash-for-fills)).

### Added

- A hash-keyed, client-local metainfo cache (`<cache>/metainfo/<v1-hash>.torrent`):
  every `.torrent` the client fetches (candidate `download_url`, prefetch, album
  sources, user imports, indexer lookups, previous fills) is verified and cached
  so a later source request or fill can resolve it without any network.
- A bounded info-hash lookup chain shared by the requester pre-flight and the
  owner fill worker: the dual-use metadata folder, the auto-cache, and up to two
  enabled Torznab indexers (`t=search&q=<hash>`), with 10/15 s budgets, a 2 s
  per-provider interval, a 20-request/minute window, negative caching and
  per-hash single-flight.
- A `debrid.source.indexer_lookup.set` command and the "Look up missing metainfo
  on configured indexers" switch (default on) with a privacy note that the info
  hash is sent to the user's configured indexers.
- Owner-side dead-torrent rescue: when the public-swarm inspect fails, the client
  probes the configured indexers, verifies the bytes and re-inspects with the
  metainfo before minting a provider link.

### Changed

- The source metadata folder is now also consulted by the requester before a
  source request, not only by the owner fill worker; the folder explanation copy
  says so.
- A fill with no local metainfo first uses the existing public-swarm inspect and
  only then queries the user's indexers, so alive torrents never leak their hash
  to an indexer for a fill.
- The contract pin now records the last core commit that changed
  `proto/peerpolis/v1/` instead of core HEAD, so a docs-only or tooling commit in
  `peerpolis` no longer drags a no-op mirror sync, a `make proto` run and a
  re-pin into unrelated client commits. A stale pin with identical content is
  repaired alone, and `make proto-check` ignores pin staleness while still
  requiring matching content and generated bindings. `make workflow-test` now
  also runs `scripts/proto-gate-pin-test.sh`.
- Artifact builds are deferred to milestone readiness and landing: `make verify`
  runs the full verification loop and writes a tree-keyed marker,
  `scripts/milestone.sh finish` refuses to land without it, and the `post-merge`
  landing build refreshes `build/lib/libmusiccore.so` and
  `build/ui/peerpolis-music`. The per-commit `post-commit` hook is removed
  because a rebase replays it once per commit (and `git commit --amend` fires it
  too); `PEERPOLIS_SKIP_VERIFY_GATE=1` and
  `PEERPOLIS_SKIP_POST_COMMIT_BUILD=1` remain emergency-only escape hatches.

### Fixed

- Candidate `download_url` metainfo, user-chosen `.torrent` files and owner
  metadata-folder entries were forwarded to the daemon without client-side hash
  verification; all three are now parsed and checked against the requested info
  hash, and unverified bytes are dropped or rejected before the RPC.
- A v2-only `.torrent` is no longer stored or forwarded for a v1 request.

### Verification

- Hermetic Go tests for the verifier, cache eviction/tamper/symlink handling,
  Torznab hash and origin-title searches, lookup budgets, single-flight,
  negative cache, requester/owner integration, mismatch rejection, rate
  limiting, expiry and redaction (`CGO_ENABLED=0`, `-race`, `vet`).
- Offscreen QML tests for the toggle default/command/disabled state, the
  privacy copy, the dialog fallback copy and the M24.1 hint inventory.
- `make proto-check`, `make version-check`, `make release-check` and
  `make verify` pass.

## [0.30.0] - 2026-12-06

### Milestone

UI Milestone 25.1 — Port Reachability Self-Test UI
([SPEC.md §8 UI M25.1](SPEC.md#ui-milestone-251-port-reachability-self-test-ui)).

### Added

- A "Test reachability" action in the UPnP/NAT-PMP diagnostics card, gated by the
  no-side-effect `reachability_test_supported` diagnostics field, with local
  `idle`/`running`/`error` states and the daemon verdicts
  `open|closed|cgnat|timeout|no_peer|cooldown|disabled|no_mapping|unsupported`.
- A persistent evidence panel: per-target transport/endpoint/state/evidence/latency
  rows, tested-at and validity timestamps, the short prober peer id, elapsed time,
  a truncated-target footnote and a stale marker; the last executed evidence
  survives refresh, navigation and a cooldown attempt.
- Per-verdict remediation copy with one concrete next step (enable UPnP/NAT-PMP,
  restart the router, forward manually, CG-NAT explanation, connect an external
  peer, retry after cooldown, enable mapping/NAT, unsupported explanation) and a
  "what this proves" sentence per transport.
- Go projections for the reachability result and the action gate
  (`reachability_test_supported`, `reachability_test_action_enabled`,
  `reachability_test_disabled_code/message`, `last_reachability_test` with the
  client-owned `executed` flag), the `diagnostics.runReachabilityTest` command and
  a bounded 20 s call deadline.
- Hint/accessibility coverage for the new action and both state badges.

### Changed

- The port-mapping card keeps its existing inference badge untouched: a probe
  result is separate, timestamped evidence and never rewrites
  `internet_reachability`/`internet_reachable`.
- The action never runs automatically: no view load, reconnect, refresh tick or
  navigation triggers it; re-testing inside the daemon cooldown renders `cooldown`
  and keeps the previous evidence visible.
- A daemon disconnect clears the client evidence (the daemon store is memory-only),
  so pre-restart results are never presented as current.

### Verification

- Go mock-RPC tests for verdict/target projection, unknown enums, the capability
  gate, `Unimplemented` downgrade, invalid-request zero-call behavior,
  timeout/cancellation, offline projection and redaction; the daemon wrapper test
  pins transports/timeout pass-through.
- New offscreen `m25_1_ui` suite for the deferred-reply running state, every
  verdict and sub-condition, stale evidence, truncation, double-click
  single-flight, refresh non-interference, cooldown evidence retention,
  disconnect/navigation, hint coverage and zero QML warnings; `m25_ui` and
  `m24_1_ui` stay green (36/36 offscreen tests); `make verify` passes.

## [0.29.0] - 2026-12-06

### Milestone

UI Milestone 24.1 — Hint Coverage Completion
([SPEC.md §8 UI M24.1](SPEC.md#ui-milestone-241-hint-coverage-completion)).

### Added

- A source-derived hint inventory (`ui/tests/test_m24_1_ui.cpp`,
  `ui/tests/hint_inventory.h`) that scans every QML control and state element in
  the tree, requires a registry entry for each, checks the tooltip/accessibility
  contract, rejects stale entries and malformed copy, verifies that delegate
  patterns resolve, and loads the main surfaces for a runtime resolution pass.
- State hints (`hintStateBearing`, `stateHint`, `stateName`, accessible
  name/description) for availability, pin-kind, missing, buffering/now-playing,
  share-state, sync/drift, port reachability and diagnostics badges, with
  state fixtures.
- Accessible names and descriptions for glyph-only controls, composite rows and
  cards, and consequential/destructive actions, including the touch-first Now
  Playing sheet.

### Changed

- `HintRegistry` is now schema v2: every entry carries `surface`/`screen`,
  `kind`, a tooltip contract, `consequence`, enum `reason`, `owner`, and
  `pattern`/`states` where applicable. `resolve()` performs exact-then-longest
  prefix matching for dynamic delegates and `validate()` rejects malformed
  entries.
- The M24 glyph-only surface list remains only as a legacy regression; the
  derived inventory is the coverage gate.
- Hint copy states the effect or meaning, never repeats a visible label, never
  describes the widget, and uses `Shortcuts.label()` for real shortcuts.
- `HoverToolTip` remains hover-only and passive; the test asserts that touch
  never opens a hint and that a hint never blocks the control.

### Fixed

- Missing hints and accessible names on the screens, dialogs, sheets, badges and
  dynamic rows reported in UI M24.1, including Home/Library actions, Downloads
  row actions and state badges, Groups mount/global-share actions, Party and
  Channels controls, Archive/Debrid/Source Peer dialogs, Now Playing, and the
  diagnostics badges.

### Verification

- `m24_1_ui` green (13 test slots; source inventory plus runtime resolution,
  state fixtures and touch safety); `m24_ui` Settings/help/shortcut/tooltip
  regressions green; full offscreen suite green (35 tests); zero QML warnings;
  `make version-check`, `make release-check` and `make verify` pass.

## [0.28.0] - 2026-12-06

### Milestone

UI Milestone 27.1 — Library Follow-ups: Missing-State Wiring & Legacy Cleanup
([SPEC.md §8 UI M27.1](SPEC.md#ui-milestone-271-library-follow-ups-missing-wiring--legacy-cleanup)).

### Fixed

- `AlbumView`'s "Missing from library" banner is now fed by the real daemon
  observation. `offline.list` gains a Go-computed `missing_pinned` projection
  (`count`, `keys`, `scopes`) over deliberate pins whose canonical
  `library_state` was observed `missing`, and `Main.qml` passes
  `libraryMissing`, `missingPinnedCount` and `missingPinnedKeys` to the view.
  A `library.scan` re-observes pinned library items before the shell refetches,
  so the banner clears when a scan reattaches the files; `downloads.verify` no
  longer records a false `missing` state while the daemon is unavailable, and
  auto-cache/prefetch or never-observed pins never raise the banner.
- "Download again" now really re-downloads only the missing pinned items:
  missing rows are no longer treated as baseline/skipped by `offline.pin` or by
  `downloads.retry {mode:"missing"}`, and a missing pin is shown as pending in
  the download session instead of already pinned. "Locate in library" and
  "Download again" copy is shared between `AlbumView` and `DownloadsView`.

### Changed

- After a legacy migration has no pending import and its folder contains no
  files, the empty legacy `offline/` folder can be retired from Settings through
  an explicit, confirmed `library.removeLegacyRoot` action. The command removes
  only a provably empty tree (no files, symlinks, hidden or special entries;
  empty subdirectories only), refuses non-empty folders, symlinked roots,
  pending migrations and paths that overlap the peerpolisd library or storage,
  and is idempotent when the folder is already gone. Removal is never automatic.
- The legacy `offline/` folder is no longer pre-created at startup; it is
  created lazily only when a legacy fallback copy actually needs it, and
  Settings reports it as "not created" instead of an error when absent.

### Verification

- New Go tests cover the `missing_pinned` projection (cache/unobserved
  exclusion), scan-driven health refresh, daemon-unavailable verify behavior,
  re-pin of missing pins, retry selection, and the legacy-root inspector/remover
  (non-empty, hidden, symlink, idempotent, pending/overlap/daemon guards,
  `EnsureDirs` / `offline.getDir`).
- New offscreen `m27_1_ui` suite covers banner population from `offline.list`,
  clearing after a reattaching scan, binding survival across route resets,
  explicit-only actions, and the Settings retirement states
  (empty/non-empty/absent/confirm).
- Full client Go suite, embedded build, offscreen UI suite (zero QML
  warnings), `make version-check`, `make release-check`, `make verify`.

## [0.27.0] - 2026-12-06

### Milestone

UI Milestone 28.5 — Archive False-Positive Rejection
([SPEC.md §8 UI M28.5](SPEC.md#ui-milestone-285-archive-false-positive-rejection)).

### Fixed

- Archive file matching no longer admits a candidate from album-name and
  approximate-duration agreement alone. It requires a title/filename token
  match, rejects known artist mismatches (except compilation/Various Artists
  files carrying the track artist), and rejects duration differences beyond
  ±10 s or 5% (capped at 15 s) when both durations are known. This prevents a
  same-named *Deep Cuts* item by another artist from playing the wrong track.
- Album Sources now queries all representative tracks for the archive provider
  so an archive album source requires multiple consistent matches.

### Verification

- Regression tests for same album name/wrong artist, duration mismatch and a
  legitimate Various Artists compilation; resolver, app and client suites;
  `make verify` passes.

## [0.26.0] - 2026-12-06

### Milestone

UI Milestone 29 — Daily-Driver Correctness Batch
([SPEC.md §8 UI M29](SPEC.md#ui-milestone-29-daily-driver-correctness-batch)).

### Fixed

- Track rows now project a truthful device-local state instead of a bare pin flag:
  a deliberate download whose canonical file is present shows the solid `↓`
  "Downloaded to this device" badge, while evictable auto-cache/prefetch content
  and a fully buffered streamed track show a distinct hollow `↓` "Available on
  this device (cache)" badge. The state is computed in Go from the client pin
  store joined with the daemon library pins and transfer telemetry, and is pushed
  live (`library.availability`, `library.availability.buffer`,
  `library.availability.updated`) so a track that reaches a 100% buffer is marked
  without reloading the list. A partially buffered file is never marked local,
  evictable cache is never persisted or labelled as a permanent download, and a
  missing library file or a daemon disconnect clears the claim.
- In `auto` external-fallback mode, external addons are now queried automatically
  on play when the local/group candidates are not currently playable (a stale or
  unseeded group hit no longer suppresses the query), and a local candidate that
  fails at the backend triggers one bounded automatic external resolution instead
  of leaving the manual "Search External Addons" step. The 6 s interactive
  fan-out budget, prefetch warm-candidate dedupe, per-activation one-shot rule and
  cancellation on stop/skip/track change are enforced; `Ask First` keeps
  prompting and never auto-queries, disabled providers are never queried, and
  offline mode still skips external traffic.
- The white focus border around the main window is gone for pointer and touch
  input: a single window-owned input-modality signal (`InputModality`) now gates
  every focus ring, the transient window indicator can no longer target the
  window root or shell containers, and mouse clicks/taps no longer draw rings.
  Keyboard, gamepad and TV-remote input (including remotes/controllers that emit
  key events) keep the existing dual-contrast focus ring, and the ring is cleared
  when the window loses activation.

### Verification

- New Go availability suite covers deliberate vs auto-cache pins, completed
  buffer vs partial, completed transfer, daemon-disconnect clearing, missing
  library state and the daemon pin-kind join; new resolver/router suites cover
  weak vs playable local candidates, ask prompting, disabled providers, warm
  dedupe and the bounded interactive provider budget. All fail on the pre-fix
  tree.
- New C++ controller tests cover the once-per-activation whole-track buffered
  report, the one-shot auto external second phase, stop cancellation and the
  ask-mode prompt/no-query contract. New offscreen QML suites cover the two badge
  states with accessibility wording and the live event update without a list
  reload, plus pointer/touch suppression, window-root focus rejection,
  keyboard/remote ring restore and window deactivation.
- Full offscreen suite (33/33), M12/M16/M18/M21/M22b/M22c/M22d/M26/M27
  regressions, Go zero-CGo and race suites, `make verify`, `version-check` and
  `release-check` pass; no proto, SQLite migration or dependency change.

## [0.25.1] - 2026-12-06

### Fixed

- Added the shared `OverlayPanel` modal shell: every audited popup is parented to
  the window overlay, centered and clamped to the overlay minus a theme margin,
  uses one modal backdrop, is closeable with Escape and an explicit close button,
  and sets/restores initial focus.
- `ArchiveDialog` (both Search and Addons instances) no longer sizes itself from
  the content view. It has minimum dimensions, a responsive split layout (stacked
  below 760 px so the detail pane cannot collapse), an initial focus target and a
  close button; the nested auto-cache prompt opens over the window overlay.
- `DebridSourceConfigDialog` is overlay-parented and clamped to a usable minimum,
  keeps its scrollable body, switches its grid to one column below 520 px, and
  gains shell close/initial focus.
- `SourcePeerDialog` no longer inherits the 268 px Sources drawer: it opens over
  the window at a usable width, scrolls its form body between fixed header and
  footer actions, and gains shell close/initial focus.
- The Downloads remove/clear confirmation popups are overlay-parented, clamped
  and auto-height instead of fixed-width parent-centered popups.
- `AlbumSourcesDialog` now uses the same `OverlayPanel` shell; its M22b/M22c
  geometry, states and focus behavior are preserved.
- Removed instance-level `parent:` assignments that reintroduced view-relative
  sizing, and removed the fixed-width/parent-centered pattern from the audited
  dialogs.

### Verification

- New `m22d_ui` suite asserts overlay parenting, window bounds, centering,
  minimum sizes, non-zero scrollable bodies, visible close controls, modal
  policy, initial focus/Escape and the responsive Archive split at
  480×800/1024×768/1920×1080; a second ctest row repeats the matrix at
  `QT_SCALE_FACTOR=1.5`.
- The new geometry assertions fail on the pre-M22d dialogs (view-sized parents,
  268 px drawer parent, collapsed panes) and pass after the migration.
- Full offscreen suite (31/31), M22b/M22c/M26/M27 regressions, `make verify`,
  `version-check` and `release-check` pass; no Go or protocol changes.

## [0.25.0] - 2026-12-06

### Milestone

UI Milestone 28.4 — Archive Capability Exposure & Album-First Search
([SPEC.md §8 UI M28.4](SPEC.md#ui-milestone-284-archive-capability-exposure--album-first-search)).

### Fixed

- The C++ `daemonCapabilities` feature list now includes `library` and
  `archive`; the Addons Internet Archive card and switch no longer look
  unsupported when Core M20 is enabled.
- `ArchiveResolver` now searches by the album title with fielded archive
  queries (`title:"<album>" AND mediatype:audio`), with artist+album and
  track-title fallbacks and cross-query item deduplication. This finds items
  such as Jupiter Apple's *Plastic Soda* and *Hisscivilization* where the raw
  artist+track query produced no target item.

### Verification

- New resolver query-generation test; client Go suite; full offscreen UI suite;
  manual Core provider checks for the reported albums (torrent + HTTP ZIP
  plans); `make verify` passes.

## [0.24.1] - 2026-12-06

### Fixed

- Choose Source checkbox labels no longer overlap their indicators: the content
  item reserves `indicator.width + spacing` for both “Search external sources”
  and “Fill missing tracks…”.
- The close “×” glyph is now sized and centered to fill its 32×32 button instead
  of rendering as a 15 px glyph inside a larger default button.
- The loading state uses a 56 px spinner that is horizontally and vertically
  centered in the popup body and explicitly running, replacing the 24 px
  right-aligned indicator.
- Source rows now surface Debrid instant-cache information for every external
  release: cached / not cached / cloud state, Debrid provider name, and
  actionable “disabled in Settings” / “no provider configured” / “not checked”
  states. `album.sources.resolve` exposes additive `debrid_enabled` and
  `debrid_providers_available` fields; the golden fixture was regenerated with a
  cached Real-Debrid release.

### Verification

- New `m22c_ui` regressions cover checkbox indicator clearance, close-glyph
  sizing, centered/running spinner geometry, and Debrid info (present,
  unavailable copy), all failing on the pre-fix dialog.
- Full offscreen suite (29/29), `m22b_ui` golden-fixture contract, Go
  zero-CGo/race/vet, and `make verify` pass.

## [0.24.0] - 2026-12-05

### Milestone

UI Milestone 28.3 — Archive Opt-In Enablement & Disabled-State UX
([SPEC.md §8 UI M28.3](SPEC.md#ui-milestone-283-archive-opt-in-enablement--disabled-state-ux)).

### Fixed

- The core archive provider defaults to disabled; the client now exposes an
  Internet Archive enable switch in Addons that writes the full `[archive]`
  config through `archive.config.set` and preserves all other core-owned fields.
- Archive Search and the item dialog read the live config/status, explain that
  the provider is disabled and do not issue search/download RPCs until enabled.
- `ArchiveResolver` treats core `FailedPrecondition` (provider disabled) as an
  empty result instead of a provider error, eliminating the misleading
  "Provider request failed" notice before opt-in.

### Verification

- Disabled-provider resolver regression test; full Go suite; offscreen QML build
  and all 28 UI tests; `make verify` passes.

## [0.23.1] - 2026-12-06

### Fixed

- Choose Source dialog is now overlay-parented and explicitly sized
  (`min 320×360`, up to `780×700`), with measured fixed chrome and a bounded
  source viewport; a `ready` response always renders a real, scrollable source
  list instead of a collapsed zero-height viewport. Pinned and downloading
  albums open the same list as a read-only reference view with a banner instead
  of a list-less state, and `Choose Source…` never returns silently.
- Ask-mode external search is now an explicit per-open opt-in: the first resolve
  lets Go apply the configured policy instead of always forcing
  `include_external`, and the toggle sends the decision explicitly.
- `album.sources.resolve` now explains empty results with stable machine reasons
  (`daemon_offline`, `external_disabled_ask`, `no_external_providers`,
  `all_providers_failed`, `query_budget_exhausted`, `external_not_requested`,
  `no_sources_found`), provider counts, and an actionable `empty_explanation`
  rendered in a visible “Why?” block.
- The dialog regression suite now consumes golden response fixtures generated by
  the real Go handler and asserts shell/list/row geometry, so a state-only or
  hand-written payload can no longer hide an invisible list.

### Verification

- `m22b_ui`, amended `m22_dialog_ui`, `m20_ui`, `m22_ui`, `m22_cache_ui` and the
  full offscreen suite pass with zero QML warnings.
- Go `TestM22b*` contract/golden tests, zero-CGo, race, vet, `make proto-check`,
  `make version-check`, `make release-check`, and `make verify` pass.

## [0.23.0] - 2026-12-05

### Milestone

UI Milestone 28.2 — Archive Resolver Registration Timing
([SPEC.md §8 UI M28.2](SPEC.md#ui-milestone-282-archive-resolver-registration-timing)).

### Fixed

- `ArchiveResolver` is registered whenever the daemon client implements the
  archive bridge, instead of being skipped when `NewStreamResolver` runs before
  the asynchronous capability probe finishes. The resolver still gates each
  search/open on the live `SupportsArchive()` capability, so older daemons fail
  closed with the canonical unsupported message.

### Verification

- New resolver regression test covers registration before the capability probe;
  client Go/UI suites and `make verify` pass.

## [0.22.0] - 2026-12-05

### Milestone

UI Milestone 28.1 — Internet Archive Search, Resolver & Auto-Cache Refinements
([SPEC.md §8 UI M28.1](SPEC.md#ui-milestone-281-internet-archive-search-resolver--auto-cache-refinements)).

### Added

- Dedicated Internet Archive section in Search, loaded on demand and kept
  separate from `catalog.search`/All/counts/Home; opens the archive item dialog.
- `ArchiveResolver` external provider and `DeliveryArchive` playback branch:
  maps core archive files to tracks, opens only the core loopback
  `OpenArchiveStream` URL, and fails closed offline/unsupported.
- Archive candidates participate in external album sources with
  `ArchiveIdentifier` and `Downloadable=true`.
- Auto-cache confirmation prompt above the core
  `auto_cache_prompt_over_bytes` threshold.

### Changed

- Background prefetch never opens archive candidates by default; archive
  playback remains user-triggered/resolve-only in prefetch.
- Mirrored core proto pin advanced to Core M20.2 (`8332f95`, 0.26.0).

### Verification

- Resolver tests for archive search/item mapping and loopback open; client Go
  suite and all 27 offscreen UI tests pass, including the M18 Search
  keyboard/grid regression; `make verify` passes.

## [0.21.0] - 2026-12-05

### Milestone

UI Milestone 28 — Internet Archive Audio Experience (Core-First)
([SPEC.md §8 UI M28](SPEC.md#ui-milestone-28-internet-archive-audio-experience-core-first)).

### Added

- Internet Archive card in Addons with capability/version gating (peerpolisd
  ≥ 0.24.0) and an archive search/item dialog.
- Client proxy commands `archive.status|search|item|plan|openStream|download|jobs|job|cancel|retry|remove|config.get|config.set`,
  forwarding all work to Core M20/M20.1; no client archive network, ZIP or job
  engine.
- Archive source plan rendering: torrent default, HTTP per-file/ZIP fallback,
  format/size/seedability/reason and user transport override.
- Deliberate/auto_cache archive downloads with seeding opt-in, projected into
  the existing Downloads view as `archive:<job_id>` rows; cancel/retry/remove
  route to `archive.*`.
- Per-file archive playback through the core loopback `OpenArchiveStream` URL
  via the existing `audioController.applyResolvedStream` path.
- `FeatureArchive` capability probe (`GetArchiveConfig`) with the canonical
  disabled/upgrade copy; client tests cover ordering and compatibility.

### Changed

- Mirrored core proto advanced to Core M20.1 (`2eaf8da`, 0.25.0, 105 RPCs).
- `downloads.list` is now a projection of local client downloads plus core
  archive jobs; archive content is not mirrored into client `offline_pins`.

### Verification

- Hermetic Go tests with a mock gRPC daemon for archive capability gating and
  every proxy command; client daemon capability/compatibility tests updated;
  offscreen QML build and UI test suite; `make verify` passes.

## [0.20.0] - 2026-12-05

### Milestone

UI Milestone 26.5 — Group-Scoped Source-Peer Discovery
([SPEC.md §8 UI M26.5](SPEC.md#ui-milestone-265-group-scoped-source-peer-discovery)).

### Added

- Group discovery controls in the owner card: `discovery_groups` and
  `advertise_groups` fields saved through the live discovery config RPC and
  persisted by peerpolisd.
- Status projection of both group lists; verified discovered peers already show
  their group ID and can be trusted into the manual list.

### Changed

- Group-scoped advertisements stay inside the secret-derived group topic; the
  client copy states that only joined groups with key material are used.

### Fixed

- Group members can discover each other as source peers without the public
  topic revealing membership or the role.

### Verification

- Hermetic Go tests for the discovery set/status contract with group arrays;
  offscreen QML tests for parsing/sending both group lists and the existing
  trust/grant flows.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.19.0] - 2026-12-05

### Milestone

UI Milestone 26.4 — Signed Source-Peer Discovery
([SPEC.md §8 UI M26.4](SPEC.md#ui-milestone-264-signed-source-peer-discovery)).

### Added

- Opt-in global source-peer discovery controls (find / advertise) with the
  daemon's exposure warnings, default off, hidden on daemons without M18.3.
- A verified discovered-peer list with a "Trust" action that adds the peer to
  the existing manual source-peer list.
- Signed out-of-band grants: create/copy a grant and verify/import a pasted
  grant through `CreateSourcePeerGrant`/`ImportSourcePeerGrant`.
- `debrid.source.status` discovery fields (`discover_global`,
  `advertise_global`, `discovery_editable`, `discovery_warnings`,
  `discovered_peers`).

### Changed

- Nothing is requested automatically from discovered peers: discovery only
  surfaces verified identities and the user explicitly trusts one.

### Fixed

- Source peers no longer require exchanging peer IDs completely blind: signed
  advertisements/grants provide verifiable discovery within the privacy model.

### Verification

- Hermetic Go tests for the discovery status/set/grants/trust commands;
  offscreen QML tests for the switches, grant create/import and trust action.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.18.0] - 2026-12-05

### Milestone

UI Milestone 26.3 — Debrid Source Seeding State & Configuration Editing
([SPEC.md §8 UI M26.3](SPEC.md#ui-milestone-263-debrid-source-seeding-state--configuration-editing)).

### Added

- Owner-editable `[source]` policy and limits through the Core M18.2
  `Get/SetDebridSourceConfig` RPCs: the client validates obvious ranges, asks
  the daemon to write its TOML atomically, shows the normalized values, and
  displays an explicit "restart peerpolisd to apply" notice.
- `debrid.source.status` exposes `source_config`, `config_editable`,
  `config_restart_required` and `config_warnings`; daemons without the RPC keep
  the read-only TOML guidance.
- A "Seeding the public swarm" source-request state.

### Changed

- A retained verified fill reported as `SEEDING` is treated as
  verified-for-copy: the play action stays available, polling continues for
  heartbeats/expiry, and a late requester-side failure cannot downgrade it.
- Owner revocation after seeding is surfaced as "Revoked by the source peer".

### Fixed

- The requester UI no longer loses the play action or falsely times out while
  the owner keeps seeding a retained fill.

### Verification

- Hermetic Go tests cover the SEEDING projection (play retained, failure
  ignored, revocation surfaced) and the config command (probe, validation
  before the daemon RPC, normalized response, restart flag).
- Offscreen QML tests cover the seeding row copy/play gating, the config dialog
  save payload and the restart notice.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.17.0] - 2026-12-05

### Milestone

UI Milestone 26.2 — Debrid Source Metainfo Acquisition
([SPEC.md §8 UI M26.2](SPEC.md#ui-milestone-262-debrid-source-metainfo-acquisition)).

### Added

- An optional `.torrent` file picker in the Ask-a-Source-Peer dialog: the Go
  core reads the file locally (1 byte–2 MiB) and sends the bytes in
  `RequestDebridSourceRequest.metainfo`; the local path never leaves the client.
- Automatic metainfo acquisition from a candidate's indexer `download_url` when
  the user did not choose a file; magnet redirects and fetch failures degrade to
  the hash-only request, and URLs/bodies are never logged or returned.
- An owner-side `debrid_source.metainfo_dir` setting: the fill worker reads
  `<info_hash>.torrent` from that folder when an event carries no resolved path
  and forwards the bytes to `InspectExternalTorrent` for offline verification.
- `has_metainfo` on the requester request DTO and `metainfo_dir` on the source
  status, so the UI can state whether a request carried metadata.

### Changed

- Owner fills with no path but usable local metadata now pass it to the
  inspect fallback and decline `INVALID_METAINFO` if the daemon rejects it,
  instead of a generic provider error.

### Fixed

- Dead-torrent requests no longer always fail with `METAINFO_UNAVAILABLE` when
  the requester or owner can supply hash-verified torrent metadata.

### Verification

- Hermetic Go tests cover user-file forwarding without path leakage,
  `download_url` metainfo fetching, failure degradation, invalid/oversized file
  rejection before the daemon RPC, owner folder fallback/cap, and the
  `metainfo_dir` command/status (`CGO_ENABLED=0`, `-race`, `vet`).
- Offscreen QML tests cover the dialog payload, the owner folder save command
  and the status-driven field.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.16.0] - 2026-12-05

### Milestone

UI Milestone 26.1 — Debrid Source Completion (Core M18.1 Adoption)
([SPEC.md §8 UI M26.1](SPEC.md#ui-milestone-261-debrid-source-completion-core-m181-adoption)).

### Added

- Request cancellation through Core M18.1 `CancelDebridSource`: the Sources
  panel shows "Cancel request" when the local daemon supports it, reports
  truthful stop/retained/local-only/already-terminal/unsupported outcomes, and
  keeps the legacy "Stop waiting" action for older daemons.
- Durable request and owner-activity hydration through
  `ListDebridSourceRequests`, so the lifecycle survives a client restart without
  client-side persistence or requester identities.
- A `requests_cancelable` capability probe (one `ListDebridSourceRequests` call;
  `Unimplemented` disables the new action for the process).
- Copy for `METAINFO_UNAVAILABLE`, `UNVERIFIED`, `INTERRUPTED`,
  `ALREADY_TERMINAL`, `NOT_CANCELLABLE` and `UNSUPPORTED`, plus a
  "Revoked by the source peer" state for retained fills the owner revokes.

### Changed

- Owner fills now use the daemon-resolved `file_path`/`file_size`/`mime_type`
  from `DebridSourceFillEvent` directly and only fall back to
  `InspectExternalTorrent` when the event has no path; metainfo is forwarded to
  the inspect fallback when available.
- A Core M18.1 event with `metadata_source = NONE` that cannot resolve a path
  declines with `METAINFO_UNAVAILABLE` before any provider call instead of a
  misleading `PROVIDER_UNAVAILABLE`; legacy daemon events keep the old category.
- Hydrated active requests resume polling; hydrated terminal rows stop polling.

### Fixed

- The requester no longer claims a source peer stopped when only local tracking
  was removed: retained-copy and unconfirmed outcomes are surfaced explicitly.
- A verified request revoked by the owner is displayed as a revocation instead
  of being silently mapped to a generic cancelled state.

### Verification

- Hermetic Go tests with a mock gRPC daemon and a fake provider cover
  resolved-path fills without inspect, metainfo fallback, metadata-unavailable
  declines without provider calls, legacy-event fallback, cancel projection,
  unsupported-daemon degradation, restart hydration, revocation copy and the
  new error taxonomy (`CGO_ENABLED=0`, `-race`, `vet`).
- Offscreen QML tests cover the cancel/capability gate, the truthful cancel
  banner and the revocation state copy.
- `make verify`, `make proto-check`, `make version-check` and
  `make release-check` pass.

## [0.15.0] - 2026-12-05

### Milestone

UI Milestone 27 — Unified Library Storage & Offline Migration
([SPEC.md §8 UI M27](SPEC.md#ui-milestone-27-unified-library-storage--offline-migration)).

### Added

- A `library` capability probe (`GetLibraryConfig`), a `>= 0.19.0` version
  explanation, and typed Core M19 transport wrappers for library config, stats,
  pins, resolve, scan, pin/unpin, legacy import, and root changes.
- Pin-through-daemon for deliberate offline pins and album auto-cache: the
  client resolves a source, asks `PinLibraryItems` for a canonical item
  (info_hash + file_index when known, otherwise pieces_root), stores the
  returned absolute path, content id, relative path and daemon pin id, and
  writes no file under the legacy offline directory on a co-located daemon.
- Migration `014_library_unification.sql`: truthful `pin_kind`, daemon pin
  identity/content/relative-path/state columns on `offline_pins`, and a
  resumable `library_migrations` journal.
- One-time legacy migration: scans pinned files and orphan audio under the old
  flat `offline/` directory, imports batches through
  `ImportLibraryLegacy`, verifies that the canonical copy exists locally with
  the expected size, and deletes local duplicates only after an explicit
  confirmation; re-runs are idempotent and interrupted runs resume by pin.
- `library.config`, `library.setConfig`, `library.scan`, `library.pins`,
  `library.resolve`, `library.importLegacy`, `library.cleanupLegacy`, and
  `library.migrationStatus` commands, plus `pin_kind`, `canonical_path`,
  `library_state`, and `library_rel_path` on download rows.
- Downloads pin-kind badges and an All / Downloaded / Auto-cache / Prefetch
  filter, canonical-path display and file-manager target, a missing badge with
  "Locate in library" (`library.scan`) and explicit re-download; a Settings
  content-library card with root, free space, item/duplicate counters, pin
  counts, restart notice, folder change, migration banner and verified-duplicate
  cleanup; library pin-kind badges/filter; and an AlbumView missing-pins banner
  with locate and download-again actions.

### Changed

- The old `offline_dir` control is now a read-only legacy setting; new offline
  downloads are canonical daemon-library pins and the folder remains only for
  locating and migrating pre-M27 files.
- Download verification resolves canonical items through the daemon
  (`ResolveLibraryPath`) instead of checking the legacy offline directory;
  unpin removes daemon pins before local bookkeeping and never deletes a
  canonical library file.
- Album auto-cache pins each planned track into the daemon library with pin
  kind `auto_cache` before falling back to the legacy HTTP stream-cache warm
  path on an older daemon.

### Fixed

- Offline pins no longer create a second client-side copy on a co-located
  daemon, and downloaded-file lists report where a file really is and how it
  was saved.
- A moved/missing library item is surfaced as `missing` with explicit recovery
  actions instead of being silently re-downloaded or duplicated.

### Verification

- `CGO_ENABLED=0 go build ./pkg/... ./go/internal/...`, the full Go suite,
  `go test -race ./go/internal/...`, `gofmt`, `go vet`, `make proto-check`,
  `make version-check`, `make release-check`, `make core-lib`, the CMake build,
  and the offscreen QML suite (27/27 tests, including the new `m27_ui`).
- New hermetic Go tests cover daemon-path pins with no local copy, migration
  order/idempotency/confirmation, unsafe-deletion refusal, pin-kind payloads,
  missing-state actions, and the library config/scan/pins commands.

## [0.14.0] - 2026-12-05

### Milestone

UI Milestone 26 — Debrid Source Peer — Owner Contribution & Hash Requests
([SPEC.md §8 UI M26](SPEC.md#ui-milestone-26-debrid-source-peer--owner-contribution--hash-requests)).

### Added

- A `debrid_source` capability probe (`GetDebridSourceInfo`), a `>= 0.18.0`
  version explanation, and distinct unsupported / daemon-role-off /
  role-enabled states; older daemons render a disabled card instead of empty
  source surfaces.
- An owner Debrid source-peer card in Addons: explicit client consent with
  verbatim consequence copy, per-provider `source_serve` opt-in, bounded
  concurrency, `GetDebridSourceInfo` budget/fill/cache counters with an 80%
  warning, the TOML block plus `GetStorageConfig.config_path` guidance when the
  role is off, and a memory-only activity list with requester UserID copy for
  allowlist management.
- A consent-gated, single-flight owner fill worker that validates and dedupes
  `DebridSourceFillEvent`s, resolves the torrent file through
  `InspectExternalTorrent`, mints the link with the existing provider registry,
  hands it to `OpenDebridPublicStream`, and reports failures with the closed
  category vocabulary; revocation declines pending fills and closes started
  transfers with `CloseTransfer`.
- A requester flow: manual source-peer list with libp2p/multiaddr validation
  (public unicast only), "Ask a Source Peer…" on v1 Tier-4 candidates, polled
  request status with truthful queued/fetching/verified/expired/failed/
  cancelled/rejected rows, "Play when verified" through the existing Tier-4
  path with `swarm_hints` as magnet `x.pe`, and a local-only "Stop waiting".
- `debrid.source.fill` / `debrid.source.updated` C-ABI events plus
  `debrid.source.*` commands (status, consent, per-provider serve, peers
  list/save/remove, request, requests list, dismiss, activity clear).
- Offscreen QML coverage (`test_m26_ui`) and hermetic Go coverage for the
  capability probe, fill validation/dedupe/handoff, decline categories,
  revocation, requester validation, no-downgrade polling, retention and
  redaction.

### Changed

- `scripts/proto-gate.sh` and `scripts/sync-proto.sh` now sanitize
  `GIT_DIR`/`GIT_INDEX_FILE`/`GIT_WORK_TREE` before any `git -C ../peerpolis`
  call, so a pre-commit mirror sync records the core commit instead of the
  client's own HEAD in `.synced-from`.
- `debrid_source` is appended to the capability list in Go and the thin C++
  bridge; `debrid.source.fill`/`debrid.source.updated` are excluded from the
  generic last-event summary so requester identifiers are never echoed there.
- `SPEC.md` §8 UI M26 now documents the owner-account model instead of the
  rejected gateway/search design, including the API-gap outcome.
- `debrid.providers.list` project the new non-secret `source_serve`
  flag while tokens remain write-only.

### Fixed

- The requester status surface never downgrades a `VERIFIED` request to
  `FAILED`/`TIMEOUT` on a later poll error (Core M18 does not heartbeat after
  verification), and never renders the unemitted `SEEDING` state.

### Verification

- `make verify` (zero-CGo build/tests, `-race`, `vet`, `make core-lib`, Qt
  build, 26/26 offscreen `ctest`, packaging validation) passes; `make
  proto-check`, `make version-check`, `make release-check` and
  `make workflow-test` pass.
## [0.13.0] - 2026-12-05

### Milestone

UI Milestone 25 — Rich Network Diagnostics UI
([SPEC.md §8 UI M25](SPEC.md#ui-milestone-25-rich-network-diagnostics-ui)).

### Added

- `diagnostics.get` now projects Core M17 connection and tracker telemetry:
  inbound/outbound inventories, transport, relay and limited flags, stream and
  byte counters, discovery sources, the connection summary, sanitized tracker
  hosts and states, totals/effective limits, and tracker-state counters.
- Optional `connections_offset`, `connections_limit`, `trackers_offset`, and
  `trackers_limit` request fields with documented defaults (50/100) and clamps
  (200/500); empty pages keep totals intact and every slice serializes as `[]`.
- A capability-first `network_diagnostics` probe (one-connection request plus
  effective-limit echo), with a documented version fallback for a Core M17+
  daemon that does not echo the limit; older daemons render the upgrade message.
- `PortMappingCard.qml`, `ConnectionTable.qml`, and `TrackerTable.qml` under
  `ui/qml/components/diagnostics/`, wired into `DiagnosticsView.qml` with
  client-side direction/transport/relay and state/origin filters, "Load more"
  pagination that appends and dedupes, and a stable expanded window across
  auto-refresh.
- Truthful `unsupported` / `empty` / `ok` / `error` presentations, per-table
  "showing X of Y" lines, and hints/accessibility entries for every new control.

### Changed

- `DiagnosticsView` requests bounded pagination instead of an unbounded
  snapshot and preserves the loaded window size on the 5-second auto-refresh.
- Tracker hosts are rebuilt from scheme+host and `last_error` is reduced to a
  single sanitized token; no URL, query string, passkey, or raw gateway body
  reaches QML, logs, or JSON.

### Fixed

- Port-mapping errors are defensively re-sanitized and truncated to 120 runes
  before display, including gateway control URLs with embedded credentials.

### Verification

- `make verify` (zero-CGo build/tests, `-race`, embedded tags, `vet`,
  `make core-lib`, Qt build, 25/25 offscreen `ctest`, packaging validation)
  passes; `make proto-check`, `make version-check`, `make release-check`, and
  `make workflow-test` pass.

## [0.12.0] - 2026-12-05

### Milestone

UI Milestone 24 — Comprehensive Hints & Accessibility
([SPEC.md §8 UI M24](SPEC.md#ui-milestone-24-comprehensive-hints--accessibility)).

### Added

- A machine-checkable hint inventory (`HintRegistry.qml`) plus an offscreen
  `test_m24_ui` suite covering glyph-only controls, Settings help mappings,
  tooltip limits, shortcut provenance, mouse-only hover, and zero QML warnings.
- Accessible names, roles, descriptions, and selected/checked state across
  icon-only controls, list rows, cards, status pills, dialogs, and Settings.
- Persistent Settings help for every non-exempt control, with group captions
  for path actions and a visible failure fallback when a help key is missing.

### Changed

- `HoverToolTip` is mouse-only, uses a stable test object name, and all raw
  attached `ToolTip` usages were migrated to it.
- Settings help copy was audited: 6 orphan entries removed, 2 group entries
  added, and 11 vague or overlong entries rewritten around resolve/cache/
  download semantics.
- Misleading hint copy fixed for pinned/saved albums, warmup (resolve-only),
  album caching (not an offline download), and disabled reasons.

### Fixed

- Album pinned/saved actions now describe what clicking actually does, and the
  download shortcut is hidden when it cannot start a download.
- Settings help no longer renders a blank caption for a missing key; it shows a
  visible fallback and fails the inventory test.

### Verification

- `test_m24_ui` (13 cases) and the full offscreen `ctest` suite (24/24) pass
  with zero QML warnings; `make version-check` and `make release-check` pass.

## [0.11.0] - 2026-12-05

### Milestone

UI Milestone 23 — Search, Follow & Music Taste Naming
([SPEC.md §8 UI M23](SPEC.md#ui-milestone-23-search-follow--music-taste-naming)).

### Added

- Symbol/short-query normalization and local-catalog fallback across search
  providers.
- State-aware Follow behavior with pending, error, local-artist, and
  reconnect handling.

### Changed

- Renamed the listening-stats view and navigation to Music Taste while keeping
  route history and the legacy stats alias stable.

### Fixed

- Symbol and one-character artist searches now normalize across providers and
  fall back to the local catalog.

### Verification

- Go search/follow tests and the M23 offscreen QML suite pass.

## [0.10.0] - 2026-12-05

### Milestone

UI Milestone 22 — Album Source & Download Feedback Hardening
([SPEC.md §8 UI M22](SPEC.md#ui-milestone-22-album-source--download-feedback-hardening)).

### Added

- Loading, empty, error, and retry states for the Choose Source dialog.
- Live partial-progress feedback for album downloads and cache jobs.
- Dismissible completion/cache indicators that retain access to Downloads.

### Changed

- Hardened source-session handling against stale replies and offline daemons.

### Fixed

- Partial album downloads keep actionable progress and completion feedback
  instead of disappearing behind a non-dismissible card.

### Verification

- M22 Go command tests and the M22 offscreen suites pass with zero QML errors.

## [0.9.0] - 2026-12-05

### Milestone

UI Milestone 21 — Buffered Playback Visualization & Album Cache Source Coherence
([SPEC.md §8 UI M21](SPEC.md#ui-milestone-21-buffered-playback-visualization--album-cache-source-coherence)).

### Added

- Buffered-range and textual buffering state on the player timeline.
- Single-source album auto-cache reuse and per-track fallback for unmatched
  tracks.

### Changed

- Album cache and warmup telemetry now distinguish stream cache from offline
  downloads.

### Fixed

- Album auto-cache reuses the source that already worked for the played track
  instead of downloading a separate release per track.

### Verification

- M21 Go resolver/cache tests and the M21 offscreen UI suite pass.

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
