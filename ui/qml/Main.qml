import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window
import PeerPolis.Music

ApplicationWindow {
    id: root

    width: 1280
    height: 820
    minimumWidth: 360
    minimumHeight: 560
    visible: true
    title: qsTr("PeerPolis Music")
    color: Theme.bgCanvas

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool compactLayout: width < Theme.compactBreakpoint
    // UI Milestone 68: desktop integration (tray, notifications, updates, crash).
    readonly property bool hasDesktopIntegration: typeof desktopIntegration !== "undefined" && desktopIntegration !== null
    readonly property bool closeToTrayEffective: hasDesktopIntegration && desktopIntegration.closeToTray
    readonly property bool desktopUpdateCheckEnabled: desktopPolicy.update_check_enabled === true
    property var desktopPolicy: ({})
    property string desktopSettingsReqId: ""
    property bool lastCloseHidToTray: false

    function applyDesktopPolicy(policy) {
        desktopPolicy = policy && typeof policy === "object" ? policy : ({})
        if (hasDesktopIntegration) {
            desktopIntegration.applyDesktopSettings(desktopPolicy)
        }
        if (desktopUpdateCheckEnabled) {
            updateCheckTimer.restart()
        } else {
            updateCheckTimer.stop()
        }
    }

    function showMainWindowFromTray() {
        if (fullscreenLyrics.visible) fullscreenLyrics.requestClose()
        miniPlayerWindow.visible = false
        root.show()
        root.raise()
        root.requestActivate()
    }

    function toggleMiniPlayerFromTray() {
        if (fullscreenLyrics.visible) fullscreenLyrics.requestClose()
        if (miniPlayerWindow.visible) {
            miniPlayerWindow.visible = false
            return
        }
        root.hide()
        miniPlayerWindow.visible = true
        miniPlayerWindow.raise()
        miniPlayerWindow.requestActivate()
    }

    function requestDesktopQuit() {
        var busy = root.hasCtrl && (audioController.playing || audioController.activeDownloadsCount > 0)
        if (!busy) {
            Qt.quit()
            return
        }
        // UI Milestone 68.1: the confirmation dialog renders in this window's
        // overlay. Surface the window first (closing karaoke lyrics, hiding the
        // mini player) so the prompt is never opened on a hidden or covered
        // window.
        if (!root.visible || miniPlayerWindow.visible || fullscreenLyrics.visible) {
            showMainWindowFromTray()
        } else {
            root.raise()
            root.requestActivate()
        }
        if (!quitDialog.opened) {
            quitDialog.open()
        }
    }

    onClosing: function(close) {
        if (root.closeToTrayEffective) {
            close.accepted = false
            root.lastCloseHidToTray = true
            root.hide()
            if (!root.desktopPolicy.close_to_tray_hint_shown) {
                if (root.hasDesktopIntegration) {
                    desktopIntegration.notifyCloseToTrayHint()
                }
                if (root.hasBridge) {
                    coreBridge.callAsyncParams("settings.update", {
                        desktop: { close_to_tray_hint_shown: true }
                    })
                }
                root.applyDesktopPolicy(Object.assign({}, root.desktopPolicy, { close_to_tray_hint_shown: true }))
            }
        } else {
            root.lastCloseHidToTray = false
            close.accepted = true
            // UI M68: quitOnLastWindowClosed is disabled on desktop so a hidden
            // main window survives; an explicit close is therefore an explicit quit.
            Qt.quit()
        }
    }

    onActiveChanged: {
        if (root.hasDesktopIntegration) {
            desktopIntegration.setWindowActive(root.active)
        }
    }

    // G5: Ancestor-aware text-input and IME composition detection (readOnly fields count).
    function isTextInputItem(item) {
        var p = item
        while (p) {
            if (typeof p.cursorPosition === "number" && typeof p.text === "string") return true
            if (p.inputMethodComposing === true) return true
            p = p.parent
        }
        return false
    }

    function isComposingItem(item) {
        var p = item
        while (p) {
            if (p.inputMethodComposing === true) return true
            p = p.parent
        }
        return false
    }

    function isItemInOverlay(item) {
        if (!item || !root.overlay) return false
        var p = item
        while (p) {
            if (p === root.overlay) return true
            p = p.parent
        }
        return false
    }

    function isInteractiveControl(item) {
        if (!item) return false
        if (item === root.contentItem || item === contentFocusScope) return false
        if (isTextInputItem(item)) return false
        if (typeof item.listId === "string" && item.listId.length > 0) return false
        if (typeof item.focusRegionId === "string" && item.focusRegionId.length > 0) return false
        if (typeof item.isMediaCard === "boolean" && item.isMediaCard) return true
        if (typeof item.isCarousel === "boolean" && item.isCarousel) return true
        if (typeof item.clicked === "function" || typeof item.toggled === "function" || typeof item.moved === "function") return true
        if (typeof item.checked === "boolean" || typeof item.down === "boolean" || typeof item.value === "number") return true
        return false
    }

    function shouldShowFocusIndicator(item) {
        if (!item || !item.visible) return false
        if (item === root.contentItem || item === root.overlay) return false
        if (root.overlay && item.parent === root.overlay) return false
        // UI Milestone 29 (D5): the window's root visual item (Qt's fallback
        // focused item on window activation) and every shell container above
        // contentFocusScope are not controls and must never be ringed.
        if (item === root.windowRootItem) return false
        if (root.isShellContainer(item)) return false
        // Defensive: never ring anything that fills the whole window.
        if (item.width >= root.width - 2 && item.height >= root.height - 2) return false
        if (isTextInputItem(item)) return false
        if (typeof item.ownsFocusRing === "boolean" && item.ownsFocusRing) return false
        if (typeof item.focusRegionId === "string" && item.focusRegionId.length > 0) return false
        return true
    }

    // Walk the contentFocusScope ancestry: any ancestor of it is app shell, not
    // a focusable control (the window root item is always one of them).
    function isShellContainer(item) {
        if (!item) return false
        var p = contentFocusScope
        while (p) {
            if (p === item) return true
            p = p.parent
        }
        return false
    }

    // The window's visual root (QQuickWindow::contentItem), which is distinct
    // from ApplicationWindow.contentItem and can become the active focus item
    // when the window is activated with no focused control.
    readonly property Item windowRootItem: rootShell.Window.contentItem

    readonly property bool textInputFocused: isTextInputItem(root.activeFocusItem)
    readonly property bool inputMethodComposing: isComposingItem(root.activeFocusItem)
    readonly property bool focusInOverlay: isItemInOverlay(root.activeFocusItem)
    readonly property bool controlFocused: isInteractiveControl(root.activeFocusItem)
    readonly property bool nowPlayingOpen: nowPlayingSheet.opened
    readonly property bool shortcutsDialogOpen: shortcutsDialog.opened
    readonly property bool equalizerDialogOpen: equalizerDialog.opened
    readonly property bool pairingWizardOpen: pairingWizard.opened
    readonly property bool recoveryDialogOpen: recoveryDialog.opened
    readonly property bool modalLayerActive: shortcutsDialog.opened
        || equalizerDialog.opened
        || pairingWizard.opened
        || recoveryDialog.opened
        || addToPlaylistDialog.opened
        || nowPlayingSheet.opened
        || root.focusInOverlay

    readonly property var shortcutContext: ({
        typing: root.textInputFocused,
        composing: root.inputMethodComposing,
        modal: root.modalLayerActive,
        controlFocused: root.controlFocused,
        hasAlbum: root.currentRoute.view === "Album" && albumView.canDownloadAlbum,
        hasFocusedTrack: FocusContext.hasFocusedTrack
    })

    property bool userSidebarCollapsed: false
    property bool narrowSidebarExpandedOverride: false
    readonly property int effectiveDrawerWidth: root.width < 1100 ? 256 : Theme.drawerWidth
    readonly property int effectiveSettingsSubWidth: root.width < 1200 ? 184 : 220
    readonly property bool settingsSubVisible: !root.compactLayout && root.currentRoute.view === "Settings"
    readonly property int projectedCenterWithExpandedSidebar: root.width
        - Theme.sidebarExpandedWidth
        - (root.rightDrawerOpen ? root.effectiveDrawerWidth : 0)
        - (root.settingsSubVisible ? root.effectiveSettingsSubWidth : 0)
        - 32
    readonly property bool autoCollapseSidebar: !root.compactLayout
        && root.projectedCenterWithExpandedSidebar < 580
    readonly property bool effectiveSidebarCollapsed: root.autoCollapseSidebar
        ? !root.narrowSidebarExpandedOverride
        : root.userSidebarCollapsed
    readonly property bool sidebarCollapsed: root.effectiveSidebarCollapsed
    onAutoCollapseSidebarChanged: {
        if (!autoCollapseSidebar) narrowSidebarExpandedOverride = false
    }
    function toggleSidebarCollapsed() {
        if (root.autoCollapseSidebar) {
            root.narrowSidebarExpandedOverride = !root.narrowSidebarExpandedOverride
        } else {
            root.userSidebarCollapsed = !root.userSidebarCollapsed
        }
    }
    property bool rightDrawerOpen: true
    property string activeDrawerTab: "Queue"

    // UI Milestone 81: OS accessibility hints for the fullscreen karaoke surface.
    // The adapter is absent in older Qt builds and in most offscreen harnesses,
    // where the surface falls back to its always-accessible presentation.
    readonly property bool hasPlatformAccessibility: typeof platformAccessibility !== "undefined"
        && platformAccessibility !== null
    readonly property bool platformReduceMotion: hasPlatformAccessibility ? platformAccessibility.reduceMotion : false
    readonly property bool platformHighContrast: hasPlatformAccessibility ? platformAccessibility.highContrast : false
    readonly property bool fullscreenLyricsOpen: fullscreenLyrics.visible

    function openFullscreenLyrics() {
        if (nowPlayingSheet.opened) nowPlayingSheet.close()
        fullscreenLyrics.requestOpen()
    }

    function closeFullscreenLyrics() {
        fullscreenLyrics.requestClose()
    }

    function toggleFullscreenLyrics() {
        if (fullscreenLyrics.visible) fullscreenLyrics.requestClose()
        else openFullscreenLyrics()
    }

    // Shared reactive library state across views
    property var likedKeys: ({})
    property var playlistsList: []
    property var pendingAddTrack: null
    property string reqLikedKeysId: ""
    property string reqPlaylistsListId: ""

    // UI Milestone 7: Reactive Offline, Network Profile & Auto-Radio state
    property bool offlineModeForced: false
    property string networkConnectionType: "wifi"
    property var pinnedTrackKeys: ({})
    // UI Milestone 29: truthful device-local availability map (canonical key -> downloaded|cached).
    property var localTrackStates: ({})
    property string reqAvailabilityId: ""
    property double lastAvailabilityRefreshMs: 0
    property var pinnedScopes: ({})
    property var pinnedScopeTracks: ({})
    property var offlineStats: null
    property int downloadsActiveCount: 0
    property string reqDownloadsStatsId: ""
    property var offlineStarting: ({})
    property var offlinePinRequests: ({})
    // UI Milestone 22: watchdog for an optimistic "starting" entry that never sees a snapshot.
    property int offlineStartingWatchdogMs: 90000
    readonly property var offlineScopes: hasBridge ? coreBridge.offlineScopes : ({})
    property string reqOfflineListId: ""
    // UI Milestone 75: local file inspector request ids.
    property string reqLocalFilesId: ""
    property string reqLocalFilesVerifyId: ""
    property string reqLocalFilesRemoveId: ""
    // UI Milestone 59.2: one bounded, debounced loudness-index request. Go owns
    // tag parsing, EBU R128 measurement and the never-remeasure invariant.
    property string reqReplayGainIndexId: ""
    property bool replayGainIndexPending: false
    // UI Milestone 27.1: daemon-observed missing state for deliberate pins.
    // Aggregation lives in Go (offline.list.missing_pinned); QML only maps it.
    property var missingPinnedKeys: ({})
    property var missingPinnedScopes: ({})
    readonly property string currentAlbumScopeKey:
        (currentRoute && currentRoute.view === "Album" && currentRoute.id) ? "album:" + currentRoute.id : ""
    readonly property bool currentAlbumLibraryMissing:
        !!root.missingPinnedScopes[root.currentAlbumScopeKey]
    readonly property int currentAlbumMissingCount:
        Number(root.missingPinnedScopes[root.currentAlbumScopeKey] || 0)
    property string reqNetStateId: ""
    property string reqRadioStartId: ""
    property string reqPlayAlbumId: ""
    property bool pendingPlayAlbumShuffle: false

    // UI Milestone 9: Reactive Group Listening Party state (ephemeral, never persisted)
    property bool partyActive: false
    property var partyState: null
    property var partyReactions: []
    property string partyNotice: ""
    property string partyError: ""
    property double partySnapshotRecvMs: 0
    property var partyJoinedGroups: []
    property string lastSyncedPartyTrackKey: ""
    property string lastSyncedPartyStreamUrl: ""
    property string reqPartyStatusId: ""
    property string reqPartyJoinId: ""
    property string reqPartyGroupsId: ""

    readonly property bool partyIsHost: partyActive && partyState && !!partyState.is_local_host
    readonly property string partyGroupId: partyActive && partyState && partyState.group_id ? partyState.group_id : ""
    readonly property string partyGroupName: partyActive && partyState && partyState.group_name ? partyState.group_name : ""
    readonly property string partyHostDisplayName: partyActive && partyState && partyState.host_display_name ? partyState.host_display_name : ""
    readonly property int partyListenerCount: {
        if (!partyActive || !partyState) return 0
        if (partyState.participants && partyState.participants.length > 0) return partyState.participants.length
        return partyState.participant_count ? Number(partyState.participant_count) : 0
    }

    // Navigation history stack
    property var backStack: []
    property var forwardStack: []
    property var currentRoute: ({ view: "Home", id: "", query: "", hint: null })
    readonly property string activeSection: {
        if (currentRoute.view === "Artist" || currentRoute.view === "Album"
                || currentRoute.view === "Tag") {
            return "Search"
        }
        return currentRoute.view
    }

    property string ambientAccentHex: {
        if (currentRoute.view === "Artist") return artistView.accentHex
        if (currentRoute.view === "Album") return albumView.accentHex
        if (currentRoute.view === "Search") return searchView.accentHex
        return "#1DB954"
    }

    function refreshDownloadsBadge() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqDownloadsStatsId = coreBridge.callAsyncParams("transfers.stats", {})
    }

    function refreshSharedLibraryState() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqLikedKeysId = coreBridge.callAsyncParams("library.liked.list", { limit: 1 })
        reqPlaylistsListId = coreBridge.callAsyncParams("library.playlists.list", {})
        refreshOfflineAndNetworkState()
    }

    function refreshOfflineAndNetworkState() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqOfflineListId.length > 0) return
        reqOfflineListId = coreBridge.callAsyncParams("offline.list", {})
        reqNetStateId = coreBridge.callAsyncParams("network.state.get", {})
    }

    function scheduleReplayGainIndex(delayMs) {
        if (!hasBridge || !coreBridge.coreConnected) return
        replayGainIndexTimer.interval = delayMs && delayMs > 0 ? delayMs : 1500
        replayGainIndexTimer.restart()
    }

    function runReplayGainIndex() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqReplayGainIndexId.length > 0) {
            replayGainIndexPending = true
            return
        }
        reqReplayGainIndexId = coreBridge.callAsyncParams("audio.replaygain.index", { limit: 200 })
    }

    // UI Milestone 29: availability projection refresh (Go owns the truth).
    function refreshLocalAvailability(force) {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqAvailabilityId.length > 0) return
        var nowMs = Date.now()
        if (force !== true && nowMs - lastAvailabilityRefreshMs < 1500) return
        lastAvailabilityRefreshMs = nowMs
        reqAvailabilityId = coreBridge.callAsyncParams("library.availability", {})
    }

    // UI Milestone 75: local file inspector. The core resolves every local file
    // for the track and maps the opened candidate id to the active one; QML only
    // forwards the identity it already has and renders the sanitized labels.
    function normalizeInspectorTrack(track) {
        var source = track && typeof track === "object" ? track : ({})
        return {
            track_key: source.track_key ? String(source.track_key) : "",
            recording_mbid: source.recording_mbid ? String(source.recording_mbid) : "",
            title: source.title ? String(source.title) : (source.name ? String(source.name) : ""),
            artist: source.artist ? String(source.artist) : (source.artist_name ? String(source.artist_name) : ""),
            artist_name: source.artist_name ? String(source.artist_name) : (source.artist ? String(source.artist) : ""),
            album: source.album ? String(source.album) : (source.album_title ? String(source.album_title) : ""),
            album_title: source.album_title ? String(source.album_title) : (source.album ? String(source.album) : ""),
            duration_ms: source.duration_ms ? Number(source.duration_ms) : 0,
            cover_path: source.cover_path ? String(source.cover_path) : ""
        }
    }

    function openLocalFiles(track) {
        var normalized = normalizeInspectorTrack(track)
        if (normalized.title.length === 0 && normalized.track_key.length === 0
                && normalized.recording_mbid.length === 0) {
            return
        }
        localFilesSheet.openFor(normalized)
        refreshLocalFiles()
    }

    function refreshLocalFiles() {
        if (!localFilesSheet.opened || !hasBridge || !coreBridge.coreConnected) return
        localFilesSheet.loading = true
        localFilesSheet.errorText = ""
        var track = localFilesSheet.track
        reqLocalFilesId = coreBridge.callAsyncParams("library.files.track", {
            track_key: track.track_key || "",
            recording_mbid: track.recording_mbid || "",
            title: track.title || "",
            artist: track.artist || track.artist_name || "",
            album: track.album || track.album_title || "",
            active_candidate_id: hasCtrl ? String(audioController.activeCandidateId || "") : ""
        })
    }

    function removeLocalFile(fileId, track, active) {
        if (!hasBridge || !coreBridge.coreConnected || String(fileId).length === 0) return
        // Deleting the file the player is currently reading would leave a dead
        // playback handle; stop first so the next play resolves another version.
        if (active && hasCtrl) audioController.stop()
        var normalized = normalizeInspectorTrack(track)
        reqLocalFilesRemoveId = coreBridge.callAsyncParams("library.files.remove", {
            file_id: String(fileId),
            track_key: normalized.track_key,
            recording_mbid: normalized.recording_mbid,
            title: normalized.title,
            artist: normalized.artist,
            album: normalized.album,
            confirm: true,
            active_candidate_id: hasCtrl ? String(audioController.activeCandidateId || "") : ""
        })
    }

    function playLocalVersion(track, fileId) {
        if (!hasCtrl || String(fileId).length === 0) return
        var chosen = normalizeInspectorTrack(track)
        chosen.preferred_file_id = String(fileId)
        audioController.playTrack(chosen)
        localFilesSheet.close()
    }

    function verifyLocalFile(fileId, track) {
        if (!hasBridge || !coreBridge.coreConnected || String(fileId).length === 0) return
        var normalized = normalizeInspectorTrack(track)
        reqLocalFilesVerifyId = coreBridge.callAsyncParams("library.files.verify", {
            file_id: String(fileId),
            track_key: normalized.track_key,
            recording_mbid: normalized.recording_mbid,
            title: normalized.title,
            artist: normalized.artist,
            album: normalized.album
        })
    }

    function applyAvailabilityDelta(payloadJson) {
        var payload = null
        try {
            payload = JSON.parse(payloadJson)
        } catch (e) {
            return
        }
        if (!payload) return
        var next = Object.assign({}, root.localTrackStates)
        var upserts = payload.upserts ? payload.upserts : []
        for (var i = 0; i < upserts.length; ++i) {
            var entry = upserts[i]
            if (!entry || !entry.state) continue
            if (entry.track_key) next[entry.track_key] = entry.state
            if (entry.recording_mbid) next[entry.recording_mbid] = entry.state
        }
        var removes = payload.removes ? payload.removes : []
        for (var j = 0; j < removes.length; ++j) {
            delete next[removes[j]]
        }
        root.localTrackStates = next
    }

    function localStateFor(item) {
        if (!item) return ""
        var candidates = [item.track_key, item.recording_mbid]
        var a = item.artist_name ? String(item.artist_name).toLowerCase().trim() : ""
        var t = item.title ? String(item.title).toLowerCase().trim() : ""
        if (a.length > 0 || t.length > 0) candidates.push("track:" + a + "|" + t)
        for (var i = 0; i < candidates.length; ++i) {
            var key = candidates[i]
            if (key && root.localTrackStates[key]) return root.localTrackStates[key]
        }
        return ""
    }

    function refreshPartyStatus() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqPartyStatusId = coreBridge.callAsyncParams("party.status", {})
    }

    function refreshPartyEligibleGroups() {
        if (!hasBridge || !coreBridge.coreConnected || !coreBridge.daemonConnected) return
        reqPartyGroupsId = coreBridge.callAsyncParams("groups.list", {})
    }

    function partyTrackIdentity(tr) {
        if (!tr) return ""
        return [
            tr.group_id || "",
            tr.manifest_id || "",
            tr.pieces_root_hex || "",
            tr.recording_mbid || "",
            (tr.artist || tr.artist_name || "").toLowerCase(),
            (tr.title || "").toLowerCase()
        ].join("|")
    }

    function applyPartyStateSnapshot(st) {
        if (!st || !st.active) {
            clearLocalPartyState()
            return
        }
        partyActive = true
        partyState = st
        partySnapshotRecvMs = Date.now()
        if ((!partyReactions || partyReactions.length === 0) && st.recent_reactions && st.recent_reactions.length > 0) {
            partyReactions = st.recent_reactions.slice(-50)
        }
        if (hasCtrl) {
            audioController.setPartyMode(true, !!st.is_local_host)
            var tr = st.active_track ? st.active_track : null
            var targetPos = st.target_pos_ms ? Number(st.target_pos_ms) : 0
            var isPlay = !!st.is_playing
            if (!tr) {
                if (lastSyncedPartyTrackKey.length > 0 || lastSyncedPartyStreamUrl.length > 0) {
                    lastSyncedPartyTrackKey = ""
                    lastSyncedPartyStreamUrl = ""
                    audioController.applyPartyTrack(({}), ({}), false, 0, 400)
                }
            } else {
                var key = partyTrackIdentity(tr)
                var url = tr.stream_url ? String(tr.stream_url) : ""
                var cand = tr.resolved_candidate ? Object.assign({}, tr.resolved_candidate) : ({})
                if (url.length > 0 && !cand.stream_url) {
                    cand.stream_url = url
                }
                if (key !== lastSyncedPartyTrackKey || url !== lastSyncedPartyStreamUrl) {
                    lastSyncedPartyTrackKey = key
                    lastSyncedPartyStreamUrl = url
                    audioController.applyPartyTrack(tr, cand, isPlay, targetPos, 400)
                } else {
                    audioController.syncToPartyState(isPlay, targetPos, 400)
                }
            }
        }
    }

    function clearLocalPartyState() {
        partyActive = false
        partyState = null
        partyReactions = []
        partyNotice = ""
        partyError = ""
        partySnapshotRecvMs = 0
        lastSyncedPartyTrackKey = ""
        lastSyncedPartyStreamUrl = ""
        if (hasCtrl) {
            audioController.clearPartyMode()
        }
    }

    function joinGroupParty(groupId) {
        if (!hasBridge || !coreBridge.coreConnected || !groupId || groupId.length === 0) return
        partyError = ""
        partyNotice = ""
        reqPartyJoinId = coreBridge.callAsyncParams("party.join", { group_id: groupId })
        navigateTo("Party", {})
    }

    function leaveParty() {
        if (!hasBridge || !coreBridge.coreConnected) {
            clearLocalPartyState()
            return
        }
        coreBridge.callAsyncParams("party.leave", {})
        clearLocalPartyState()
    }

    function partyPlay() {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost) return
        var params = {}
        if (hasCtrl && audioController.positionMs > 0) {
            params.position_ms = Math.round(audioController.positionMs)
        }
        coreBridge.callAsyncParams("party.play", params)
    }

    function partyPause() {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost) return
        var params = {}
        if (hasCtrl && audioController.positionMs > 0) {
            params.position_ms = Math.round(audioController.positionMs)
        }
        coreBridge.callAsyncParams("party.pause", params)
    }

    function partyTogglePlayPause() {
        if (!partyActive || !partyIsHost) return
        if (partyState && partyState.is_playing) partyPause()
        else partyPlay()
    }

    function partySeekToMs(posMs) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost) return
        coreBridge.callAsyncParams("party.seek", { position_ms: Math.max(0, Math.round(posMs)) })
    }

    function partySeekRelativeMs(deltaMs) {
        if (!hasCtrl || !partyActive || !partyIsHost) return
        partySeekToMs(Math.max(0, audioController.positionMs + deltaMs))
    }

    function partyNext() {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost) return
        coreBridge.callAsyncParams("party.queue.next", {})
    }

    function partySetTrack(track) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost || !track) return
        coreBridge.callAsyncParams("party.setTrack", { track: track, position_ms: 0 })
    }

    function partyAddToQueue(track) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !track) return
        coreBridge.callAsyncParams("party.queue.add", { track: track })
    }

    function partyRemoveQueueItem(idx) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive) return
        coreBridge.callAsyncParams("party.queue.remove", { queue_index: idx })
    }

    function partyReorderQueueItem(fromIdx, toIdx) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive) return
        coreBridge.callAsyncParams("party.queue.reorder", { queue_index: fromIdx, target_index: toIdx })
    }

    function partySendReaction(emoji, text) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive) return
        coreBridge.callAsyncParams("party.react", { emoji: emoji || "", text: text || "" })
    }

    function partyTransferHost(targetPeerId) {
        if (!hasBridge || !coreBridge.coreConnected || !partyActive || !partyIsHost || !targetPeerId) return
        coreBridge.callAsyncParams("party.transferHost", { target_peer_id: targetPeerId })
    }

    function offlineScopeKey(scopeType, scopeId, trackKey) {
        var st = String(scopeType || "").toLowerCase()
        var sid = String(scopeId || "")
        if (st === "track" && sid.length === 0) sid = String(trackKey || "")
        return st.length > 0 ? (st + ":" + sid) : ""
    }

    function pinOffline(scopeType, scopeId, tracks) {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var key = offlineScopeKey(scopeType, scopeId)
        var list = tracks || []
        var startedAt = Date.now()
        var requestId = coreBridge.callAsyncParams("offline.pin", {
            scope_type: scopeType,
            scope_id: scopeId,
            tracks: list
        })
        var starting = Object.assign({}, root.offlineStarting)
        starting[key] = {
            scope_state: "starting",
            total_tracks: list.length,
            tracks: [],
            request_id: requestId,
            started_at_ms: startedAt
        }
        root.offlineStarting = starting
        ToastService.show(qsTr("Download started."), "info", "offline-start:" + key)
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "pin", scopeKey: key, startedAtMS: startedAt }
        root.offlinePinRequests = requests
        return requestId
    }

    function unpinOffline(scopeType, scopeId, trackKey) {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var params = {}
        if (scopeType && scopeType.length > 0) params.scope_type = scopeType
        if (scopeId && scopeId.length > 0) params.scope_id = scopeId
        if (trackKey && trackKey.length > 0) params.track_key = trackKey
        var requestId = coreBridge.callAsyncParams("offline.unpin", params)
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "unpin", scopeKey: offlineScopeKey(scopeType, scopeId, trackKey) }
        root.offlinePinRequests = requests
        return requestId
    }

    // "Download Offline from This Source": the candidate id binds the pin to the
    // exact source the user picked; offline.pin resolves it through the cache.
    function pinOfflineFromSource(track, candidateId) {
        if (!track || !candidateId || String(candidateId).length === 0) return ""
        var key = track.track_key ? String(track.track_key)
            : (track.recording_mbid ? String(track.recording_mbid) : "")
        var entry = {
            track_key: key,
            recording_mbid: track.recording_mbid ? String(track.recording_mbid) : "",
            title: track.title ? String(track.title) : "",
            artist_name: track.artist_name ? String(track.artist_name) : "",
            album_title: track.album_title ? String(track.album_title) : "",
            duration_ms: track.duration_ms ? Number(track.duration_ms) : 0,
            candidate_id: String(candidateId)
        }
        return root.pinOffline("track", key, [entry])
    }

    // §4.2 run freshness: a stored snapshot wins only when it is strictly newer than the
    // optimistic entry's started_at_ms; otherwise the optimistic entry is returned.
    function offlineProgressFor(scopeKey) {
        var optimistic = root.offlineStarting[scopeKey]
        var snapshot = root.offlineScopes[scopeKey]
        if (snapshot !== undefined && (optimistic === undefined
                || Number(snapshot.updated_at_ms || 0) > Number(optimistic.started_at_ms || 0))) {
            return snapshot
        }
        if (optimistic !== undefined) return optimistic
        return null
    }

    function offlineStartingHasFreshSnapshot(scopeKey, entry) {
        var snapshot = root.offlineScopes[scopeKey]
        if (snapshot === undefined) return false
        return Number(snapshot.updated_at_ms || 0) > Number(entry && entry.started_at_ms ? entry.started_at_ms : 0)
    }

    function clearOfflineStarting(scopeKey) {
        if (!scopeKey || scopeKey.length === 0) return
        if (root.offlineStarting[scopeKey] === undefined) return
        var starting = Object.assign({}, root.offlineStarting)
        delete starting[scopeKey]
        root.offlineStarting = starting
    }

    readonly property bool hasOptimisticStarting: {
        for (var key in root.offlineStarting) {
            var entry = root.offlineStarting[key]
            if (entry && entry.scope_state === "starting") return true
        }
        return false
    }

    // Converts a snapshot-less "starting" entry into a dismissible/retryable error card once
    // offlineStartingWatchdogMs elapses without any offline.progress event for that scope.
    function checkOfflineStartingWatchdog() {
        if (!root.hasOptimisticStarting) return
        var now = Date.now()
        var watchdogMs = Math.max(1, Number(root.offlineStartingWatchdogMs))
        var starting = null
        var requests = null
        for (var key in root.offlineStarting) {
            var entry = root.offlineStarting[key]
            if (!entry || entry.scope_state !== "starting") continue
            var startedAt = Number(entry.started_at_ms || 0)
            if (now - startedAt < watchdogMs) continue
            if (root.offlineStartingHasFreshSnapshot(key, entry)) continue
            if (starting === null) starting = Object.assign({}, root.offlineStarting)
            starting[key] = {
                scope_state: "error",
                error_code: "start_timeout",
                error_text: qsTr("Download did not start. Retry."),
                progress_text: "",
                total_tracks: entry.total_tracks !== undefined ? entry.total_tracks : 0,
                tracks: [],
                request_id: entry.request_id !== undefined ? entry.request_id : "",
                started_at_ms: startedAt
            }
            if (entry.request_id && entry.request_id.length > 0) {
                if (requests === null) requests = Object.assign({}, root.offlinePinRequests)
                delete requests[entry.request_id]
            }
        }
        if (starting !== null) root.offlineStarting = starting
        if (requests !== null) root.offlinePinRequests = requests
    }

    // §4.3/§5.1: dismiss is owned by Main so it can clear both the QML-only optimistic entry and
    // the Go snapshot (offline.dismiss). It never touches pins, downloads rows, or files.
    function dismissOfflineProgress(scopeType, scopeId, trackKey) {
        if (!scopeType || scopeType.length === 0) return ""
        var key = offlineScopeKey(scopeType, scopeId, trackKey)
        if (key.length === 0) return ""
        root.clearOfflineStarting(key)
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var params = { scope_type: scopeType, scope_id: scopeId }
        if (trackKey && trackKey.length > 0) params.track_key = trackKey
        var requestId = coreBridge.callAsyncParams("offline.dismiss", params)
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "dismiss", scopeKey: key }
        root.offlinePinRequests = requests
        return requestId
    }

    function pinOfflineFromAlbumSource(sessionId, sourceId, fillUnmatched, tracks, downloadScope, deliveryMode) {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var list = tracks || []
        var key = offlineScopeKey("album", albumView.albumMbid)
        var startedAt = Date.now()
        // UI M92: explicit delivery intent ("auto" preserves the historical
        // cached-Debrid-else-BitTorrent routing; "torrent"/"debrid" force one).
        var mode = String(deliveryMode || "auto")
        if (mode !== "debrid" && mode !== "torrent") mode = "auto"
        var requestId = coreBridge.callAsyncParams("offline.pin", {
            scope_type: "album",
            scope_id: albumView.albumMbid,
            album_source_id: sourceId,
            source_session_id: sessionId,
            fill_unmatched: fillUnmatched === true,
            download_scope: downloadScope || "current_album",
            delivery_mode: mode,
            tracks: list
        })
        var starting = Object.assign({}, root.offlineStarting)
        starting[key] = {
            scope_state: "starting",
            total_tracks: list.length,
            tracks: [],
            request_id: requestId,
            started_at_ms: startedAt
        }
        root.offlineStarting = starting
        ToastService.show(qsTr("Download started."), "info", "offline-start:" + key)
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "pin", scopeKey: key, startedAtMS: startedAt }
        root.offlinePinRequests = requests
        return requestId
    }

    function resumeOffline(scopeType, scopeId) {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var key = offlineScopeKey(scopeType, scopeId)
        var requestId = coreBridge.callAsyncParams("offline.resume", {
            scope_type: scopeType, scope_id: scopeId
        })
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "resume", scopeKey: key }
        root.offlinePinRequests = requests
        return requestId
    }

    function cancelOffline(scopeType, scopeId) {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        var key = offlineScopeKey(scopeType, scopeId)
        var requestId = coreBridge.callAsyncParams("offline.cancel", {
            scope_type: scopeType, scope_id: scopeId
        })
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "cancel", scopeKey: key }
        root.offlinePinRequests = requests
        return requestId
    }

    function startRadioFromTrack(track) {
        if (!hasBridge || !coreBridge.coreConnected || !track) return
        reqRadioStartId = coreBridge.callAsyncParams("radio.start", {
            seed_type: "track",
            track: track,
            count: 18
        })
    }

    function startRadioFromArtist(artistMbid, artistName) {
        if (!hasBridge || !coreBridge.coreConnected) return
        if ((!artistMbid || artistMbid.length === 0) && (!artistName || artistName.length === 0)) return
        reqRadioStartId = coreBridge.callAsyncParams("radio.start", {
            seed_type: "artist",
            artist_mbid: artistMbid || "",
            artist_name: artistName || "",
            count: 18
        })
    }

    // Single album-card play path: fetch the tracklist once, then play it.
    function playAlbumById(albumMbid, shuffle) {
        if (!hasBridge || !coreBridge.coreConnected || !hasCtrl) return
        if (!albumMbid || String(albumMbid).length === 0) return
        if (reqPlayAlbumId.length > 0) return
        pendingPlayAlbumShuffle = shuffle === true
        reqPlayAlbumId = coreBridge.callAsyncParams("catalog.album", { mbid: albumMbid })
    }

    function toggleLikeTrack(track) {
        if (!hasBridge || !coreBridge.coreConnected || !track) return
        coreBridge.callAsyncParams("library.liked.toggle", track)
    }

    function openAddToPlaylistDialog(track) {
        pendingAddTrack = track
        refreshSharedLibraryState()
        addToPlaylistDialog.open()
    }

    function openRatingDialog(track) {
        ratingDialog.openFor(track)
    }

    function openSourcesForTrack(track) {
        activeDrawerTab = "Sources"
        if (compactLayout) {
            nowPlayingSheet.openTab("Sources")
        } else {
            rightDrawerOpen = true
        }
        if (hasCtrl && track) {
            // UI Milestone 63: attach to the automatic play pass instead of
            // cancelling it and starting a duplicate search.
            if (!audioController.sourcesSearching) {
                audioController.resolveSourcesForTrack(track, false)
            }
        }
    }

    function cancelSourceSearch() {
        if (hasCtrl && audioController.sourcesSearching) audioController.cancelSourceResolve()
    }

    function focusSearchBar() {
        if (nowPlayingSheet.opened) {
            nowPlayingSheet.close()
        }
        topBar.focusSearch()
    }

    function toggleDrawerTab(tabName) {
        if (root.currentRoute.view === "Settings") return
        if (compactLayout) {
            if (nowPlayingSheet.opened && nowPlayingSheet.activeTab === tabName) {
                if (tabName === "Sources") cancelSourceSearch()
                nowPlayingSheet.close()
            } else {
                activeDrawerTab = tabName
                nowPlayingSheet.openTab(tabName)
            }
            return
        }
        if (rightDrawerOpen && activeDrawerTab === tabName) {
            var wasInDrawer = regionOf(root.activeFocusItem) === "drawer"
            if (tabName === "Sources") cancelSourceSearch()
            rightDrawerOpen = false
            if (wasInDrawer) {
                contentFocusScope.forceActiveFocus()
            }
        } else {
            activeDrawerTab = tabName
            rightDrawerOpen = true
        }
    }

    function openNowPlaying(tabName) {
        nowPlayingSheet.openTab(tabName && tabName.length > 0 ? tabName : "Player")
    }

    function openShortcutsDialog() {
        shortcutsDialog.open()
    }

    function openEqualizerDialog() {
        equalizerDialog.open()
    }

    function openPairingWizard() {
        pairingWizard.open()
    }

    function openRecoveryDialog() {
        recoveryDialog.open()
    }

    function openMigrationWizard() {
        if (!root.hasBridge || !coreBridge.coreConnected) return
        migrationWizardHost.openWizard()
    }

    function adjustVolume(delta) {
        if (!hasCtrl) return
        if (delta > 0 && audioController.muted) {
            audioController.setMuted(false)
        }
        audioController.setVolume(audioController.volume + delta)
    }

    function regionOf(item) {
        var p = item
        while (p) {
            if (typeof p.focusRegionId === "string" && p.focusRegionId.length > 0) {
                return p.focusRegionId
            }
            p = p.parent
        }
        return ""
    }

    function ensureVisibleFocus() {
        var item = root.activeFocusItem
        if (!item) {
            contentFocusScope.forceActiveFocus()
            return
        }
        var p = item
        while (p) {
            if (p.visible === false) {
                contentFocusScope.forceActiveFocus()
                return
            }
            p = p.parent
        }
    }

    function focusPrimaryList() {
        if (currentRoute.view === "Album" && albumView.focusTracks()) return true
        if (currentRoute.view === "Search" && searchView.focusPrimaryResult()) return true
        if (currentRoute.view === "Artist" && artistView.focusPopular()) return true
        if (currentRoute.view === "Tag" && tagView.focusPrimary()) return true
        if (currentRoute.view === "Library" && libraryView.focusActiveList()) return true
        contentFocusScope.forceActiveFocus()
        return true
    }

    function focusDrawerRegion() {
        if (compactLayout || !rightDrawerOpen) return false
        if (activeDrawerTab === "Queue") return queuePanel.focusFirst()
        if (activeDrawerTab === "Sources") return sourcesPanel.focusFirst()
        if (activeDrawerTab === "Lyrics") return lyricsPanel.focusFirst()
        return false
    }

    function focusRegion(name) {
        if (name === "topBar") {
            topBar.focusSearch()
            return true
        }
        if (name === "content") return focusPrimaryList()
        if (name === "drawer") return focusDrawerRegion()
        if (name === "player") return playerBar.focusTransport()
        return false
    }

    function cycleFocusRegion(delta) {
        var order = ["topBar", "content", "drawer", "player"]
        var step = delta >= 0 ? 1 : -1
        var cur = regionOf(root.activeFocusItem)
        var idx = order.indexOf(cur)
        var start = idx < 0 ? (step > 0 ? 0 : order.length - 1) : ((idx + step + order.length) % order.length)
        for (var i = 0; i < order.length; ++i) {
            var candidate = order[(start + i * step + order.length * 4) % order.length]
            if (focusRegion(candidate)) return true
        }
        return false
    }

    function downloadDisplayedAlbum() {
        if (!hasBridge || !coreBridge.coreConnected) {
            ToastService.show(qsTr("Not connected to the music core."), "error")
            return
        }
        if (currentRoute.view !== "Album" || !albumView.canDownloadAlbum) return
        if (albumView.isAlbumPinned) {
            ToastService.show(qsTr("Album is already available offline."), "info")
            return
        }
        if (albumView.offlineActive) {
            ToastService.show(qsTr("Album download is already in progress."), "info")
            return
        }
        root.pinOffline("album", albumView.albumMbid, albumView.tracksList())
    }

    function downloadFocusedTrack() {
        if (!hasBridge || !coreBridge.coreConnected) {
            ToastService.show(qsTr("Not connected to the music core."), "error")
            return
        }
        var payload = FocusContext.focusedPayload
        if (!payload || payload.kind !== "track" || !payload.track) return
        var key = payload.trackKey ? String(payload.trackKey) : ""
        if (key.length === 0) return
        if (root.pinnedTrackKeys && root.pinnedTrackKeys[key] === true) {
            ToastService.show(qsTr("Track is already available offline."), "info")
            return
        }
        var prog = root.offlineProgressFor("track:" + key)
        if (prog && (prog.scope_state === "starting" || prog.scope_state === "resolving"
                || prog.scope_state === "downloading")) {
            ToastService.show(qsTr("Download already in progress."), "info")
            return
        }
        root.pinOffline("track", key, [payload.track])
    }

    function popupOverlayIndex(popupObj) {
        if (!popupObj || !root.overlay) return -1
        var pi = popupObj.contentItem ? popupObj.contentItem.parent
            : (popupObj.background ? popupObj.background.parent : null)
        while (pi && pi.parent && pi.parent !== root.overlay) {
            pi = pi.parent
        }
        if (!pi || pi.parent !== root.overlay) return -1
        var kids = root.overlay.children
        for (var i = 0; i < kids.length; ++i) {
            if (kids[i] === pi) return i
        }
        return -1
    }

    function isClosableEscapePopup(obj) {
        if (!obj || obj.opened !== true || typeof obj.close !== "function") return false
        if (obj.closePolicy === Popup.NoAutoClose) return false
        return obj.focus === true || obj.modal === true || obj.objectName === "transferStatusPopover"
    }

    function topEscapePopup() {
        var best = null
        var bestZ = -1e9
        var bestIdx = -1
        var seen = []

        function consider(obj) {
            if (!obj || seen.indexOf(obj) >= 0) return
            seen.push(obj)
            if (isClosableEscapePopup(obj)) {
                var idx = popupOverlayIndex(obj)
                var zVal = typeof obj.z === "number" ? obj.z : 0
                if (!best || zVal > bestZ || (zVal === bestZ && idx >= bestIdx)) {
                    best = obj
                    bestZ = zVal
                    bestIdx = idx
                }
            }
            if (obj.data && obj.data.length !== undefined) {
                for (var i = 0; i < obj.data.length; ++i) {
                    consider(obj.data[i])
                }
            }
            if (obj.children && obj.children.length !== undefined) {
                for (var c = 0; c < obj.children.length; ++c) {
                    consider(obj.children[c])
                }
            }
            if (obj.resources && obj.resources.length !== undefined) {
                for (var r = 0; r < obj.resources.length; ++r) {
                    consider(obj.resources[r])
                }
            }
        }

        consider(root)
        if (root.overlay) consider(root.overlay)
        if (root.contentItem) consider(root.contentItem)
        return best
    }

    function exitListFocus(region) {
        FocusContext.clearList()
        if (region === "sheet" && nowPlayingSheet.opened) {
            nowPlayingSheet.focusRest()
            return
        }
        if (region === "drawer" && rightDrawer.visible) {
            rightDrawer.forceActiveFocus()
            return
        }
        contentFocusScope.forceActiveFocus()
    }

    function handleEscape() {
        if (root.inputMethodComposing) return
        if (FocusContext.escapeBlockers > 0) return
        // 0. The fullscreen lyrics window covers the whole screen: Escape closes it
        // before anything underneath (which the user cannot see or click).
        if (root.fullscreenLyricsOpen) {
            closeFullscreenLyrics()
            return
        }
        // 1. A list inside the Now Playing sheet yields before closing the sheet.
        if (FocusContext.listId !== "" && FocusContext.region === "sheet" && nowPlayingSheet.opened) {
            exitListFocus("sheet")
            return
        }
        // 2. Topmost open popup/menu/dialog/sheet that is closable.
        var popup = topEscapePopup()
        if (popup) {
            popup.close()
            return
        }
        // 3. A focused list in content or the right drawer.
        if (FocusContext.listId !== "") {
            exitListFocus(FocusContext.region)
            return
        }
        // 4. A focused text input: blur to content, preserving query/text.
        if (root.textInputFocused) {
            contentFocusScope.forceActiveFocus()
            return
        }
        // 5. The desktop right drawer.
        if (root.rightDrawerOpen && !root.compactLayout) {
            if (root.activeDrawerTab === "Sources") root.cancelSourceSearch()
            root.rightDrawerOpen = false
            contentFocusScope.forceActiveFocus()
            return
        }
        // 6. No-op.
    }

    function sanitizeHint(hint) {
        if (!hint) return null
        var accent = hint.accent_hex ? String(hint.accent_hex) : ""
        if (!/^#[0-9a-fA-F]{6}$/.test(accent)) accent = ""
        return {
            title: hint.title ? String(hint.title).slice(0, 512) : "",
            subtitle: hint.subtitle ? String(hint.subtitle).slice(0, 256) : "",
            artist_name: hint.artist_name ? String(hint.artist_name).slice(0, 256) : "",
            artist_mbid: hint.artist_mbid ? String(hint.artist_mbid).slice(0, 128) : "",
            cover_thumb_path: hint.cover_thumb_path ? String(hint.cover_thumb_path).slice(0, 1024) : "",
            accent_hex: accent,
            open_sources: hint.open_sources === true
        }
    }

    // Legacy route redirects: "Stats" became "Taste" (UI M23) and the Downloads
    // surface became "Transfers" (UI M61). UI M61.2 removed the Downloads route
    // key, but an old deep link still lands on Transfers instead of a dead end.
    function normalizeRouteView(view) {
        if (view === "Downloads") return "Transfers"
        return view === "Stats" ? "Taste" : view
    }

    function applyRoute(route) {
        var routeView = normalizeRouteView(route.view)
        if (routeView !== route.view) {
            route = { view: routeView, id: route.id, query: route.query, hint: route.hint }
        }
        var prev = currentRoute
        if (prev && prev.view === "Album" && (route.view !== "Album" || route.id !== prev.id)) {
            albumView.leaveView()
        }
        if (prev && prev.view === "Artist" && (route.view !== "Artist" || route.id !== prev.id)) {
            artistView.leaveView()
        }
        if (prev && prev.view === "Settings" && route.view !== "Settings") {
            settingsView.closeInlineOverlays()
            FocusContext.clearEscapeBlockers()
        }
        if (prev && prev.view === "Transfers" && route.view !== "Transfers") {
            transfersView.leaveView()
        }
        currentRoute = route
        if (route.view === "Search") {
            topBar.setSearchQuerySilently(route.query ? route.query : "")
            searchView.runSearch(route.query ? route.query : "")
        } else if (route.view === "Artist") {
            artistView.loadArtist(route.id ? route.id : "", route.hint ? route.hint : null)
        } else if (route.view === "Album") {
            albumView.loadAlbum(route.id ? route.id : "", route.hint ? route.hint : null)
            // UI M27.1: keep the album missing state fresh when entering the route.
            root.refreshOfflineAndNetworkState()
        } else if (route.view === "Tag") {
            tagView.loadTag(route.id ? route.id : "")
        } else if (route.view === "Library") {
            libraryView.refreshAll()
        } else if (route.view === "Transfers") {
            transfersView.refresh()
        } else if (route.view === "Taste") {
            musicTasteView.loadStats(musicTasteView.selectedPeriod)
        } else if (route.view === "Groups") {
            groupsView.loadAll()
        } else if (route.view === "Party") {
            refreshPartyStatus()
            refreshPartyEligibleGroups()
        } else if (route.view === "Channels") {
            channelsView.loadAll()
        } else if (route.view === "Addons") {
            addonsView.loadAll()
        } else if (route.view === "Diagnostics") {
            diagnosticsView.refresh()
        } else if (route.view === "Settings") {
            root.rightDrawerOpen = false
            settingsView.loadAll()
            settingsView.openSection(route.section ? route.section : root.lastSettingsSection)
        } else if (route.view === "Home") {
            homeView.refresh()
        }
        root.ensureVisibleFocus()
    }

    Connections {
        target: settingsView
        function onActiveSectionChanged() {
            if (settingsView.activeSection.length > 0) root.lastSettingsSection = settingsView.activeSection
        }
    }

    // UI Milestone 70: remote playback target state (consent prompt + controller chip).
    property var remoteConsentRequest: ({})
    property bool remoteControlled: false
    property string remoteControllerLabel: ""

    function allowRemoteControl(scopes) {
        var req = root.remoteConsentRequest
        if (!req || !req.request_id || !hasBridge) return
        coreBridge.callAsyncParams("remote.player.consentGrant", {
            request_id: String(req.request_id),
            scopes: scopes && scopes.length > 0 ? scopes : ["transport"]
        })
        root.remoteConsentRequest = ({})
        ToastService.show(qsTr("Remote control allowed"), "info", "remote")
    }

    function denyRemoteControl() {
        var req = root.remoteConsentRequest
        if (!req || !req.request_id || !hasBridge) return
        coreBridge.callAsyncParams("remote.player.consentDeny", { request_id: String(req.request_id) })
        root.remoteConsentRequest = ({})
    }

    // UI Milestone 71: launch continuation offer and the continuation flow.
    property var continuityPromptCandidate: ({})
    property bool continuityPromptDismissed: false
    // UI M72: last settings section, restored when Settings is reopened.
    property string lastSettingsSection: "daemon"
    property string continuityListReqId: ""
    property int continuityListRetries: 0
    property string continuityContinueReqId: ""
    property bool continuityContinueBusy: false
    property var continuityPendingDevice: null

    function refreshContinuityList() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        continuityListReqId = coreBridge.callAsyncParams("continuity.list", { max_age_days: 30 })
    }

    function continuityLocalSessionMatchesCandidate() {
        if (!hasCtrl || !audioController.hasCurrentTrack) return false
        var candidate = continuityPromptCandidate
        var track = candidate && candidate.track ? candidate.track : null
        if (!track || !track.title) return false
        var local = audioController.currentTrack
        if (!local) return false
        var sameTitle = String(local.title || "").toLowerCase().trim()
            === String(track.title || "").toLowerCase().trim()
        var sameArtist = String(local.artist_name || "").toLowerCase().trim()
            === String(track.artist || "").toLowerCase().trim()
        var delta = Math.abs(Number(candidate.position_ms || 0) - Number(audioController.positionMs || 0))
        return sameTitle && sameArtist && delta <= 5000
    }

    function continuityPromptOffered() {
        if (!hasBridge || !hasCtrl) return false
        if (continuityPromptDismissed) return false
        if (!audioController.sessionRestoreSettled) return false
        if (audioController.playing) return false
        if (nowPlayingSheet.opened || continuitySheet.opened) return false
        var candidate = continuityPromptCandidate
        if (!candidate || candidate.allowed !== true) return false
        return !continuityLocalSessionMatchesCandidate()
    }

    function openContinuitySheet() {
        continuitySheet.open()
    }

    readonly property bool hasCastCtrl: typeof castController !== "undefined" && castController !== null
    function openCastSheet() {
        if (!hasCastCtrl) return
        castSheet.open()
    }

    function requestContinuityContinue(device) {
        if (!device) return
        if (root.hasCtrl && audioController.partyModeActive) {
            ToastService.show(qsTr("Leave the listening party to continue from another device."),
                              "info", "continuity-party")
            return
        }
        var playing = root.hasCtrl && audioController.playing
        var manual = root.hasCtrl ? audioController.manualQueueCount : 0
        root.continuityPendingDevice = device
        if (playing || manual > 0) {
            continuityConfirm.openFor(device, playing, manual)
            return
        }
        root.performContinuityContinue(device)
    }

    function performContinuityContinue(device) {
        continuityPendingDevice = null
        if (!device || !hasBridge || !coreBridge.coreConnected) return
        if (continuityContinueBusy) return
        continuityContinueBusy = true
        continuityContinueReqId = coreBridge.callAsyncParams("continuity.continue", {
            device_id: String(device.device_id || "")
        })
    }

    function setContinuityNeverAsk(device, never) {
        if (!device || !hasBridge || !coreBridge.coreConnected) return
        coreBridge.callAsyncParams("continuity.setNeverAsk", {
            device_id: String(device.device_id || ""),
            never: !!never
        })
        continuityPromptDismissed = true
        if (never) {
            var name = String(device.device_name || "").trim()
            if (name.length === 0) name = qsTr("that device")
            ToastService.show(qsTr("You won't be asked about %1 again. You can change this in Settings.").arg(name),
                              "info", "continuity-never-ask")
        }
    }

    function navigateTo(viewName, params) {
        var nextRoute = {
            view: normalizeRouteView(viewName),
            id: params && params.id ? params.id : "",
            query: params && params.query ? params.query : "",
            hint: sanitizeHint(params ? params.hint : null),
            section: params && params.section ? params.section : ""
        }
        if (currentRoute.view === nextRoute.view &&
            currentRoute.id === nextRoute.id &&
            currentRoute.query === nextRoute.query) {
            currentRoute = nextRoute
            applyRoute(nextRoute)
            return
        }
        var nextBack = backStack.slice()
        nextBack.push(currentRoute)
        backStack = nextBack
        forwardStack = []
        applyRoute(nextRoute)
    }

    // UI M72: direct navigation to one settings section (sidebar/search/deep link).
    function openSettingsSection(section) {
        var target = (section && section.length > 0) ? section : root.lastSettingsSection
        if (root.currentRoute.view === "Settings") {
            settingsView.openSectionForced(target)
            return
        }
        navigateTo("Settings", { section: target })
    }

    // UI Milestone 80: hashtag navigation shares the existing route/back stack.
    // Clicking the tag you are already on is a no-op so the stack never grows.
    function navigateToHashtag(key) {
        var trimmed = String(key === undefined || key === null ? "" : key).trim().slice(0, 128)
        if (trimmed.length === 0) return
        if (root.currentRoute.view === "Tag" && root.currentRoute.id === trimmed) return
        root.navigateTo("Tag", { id: trimmed })
    }

    // Hashtag index driver: status first, then bounded rebuild batches, mirroring
    // the existing ReplayGain index loop. It never blocks the UI and never runs
    // while the core is disconnected.
    property string hashtagStatusRequestId: ""
    property string hashtagRebuildRequestId: ""
    property int hashtagIndexRounds: 0

    function refreshHashtagIndex() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (hashtagStatusRequestId.length > 0 || hashtagRebuildRequestId.length > 0) return
        hashtagStatusRequestId = coreBridge.callAsyncParams("library.hashtags.status", {})
    }

    function runHashtagRebuild() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (hashtagRebuildRequestId.length > 0) return
        if (hashtagIndexRounds >= 40) return
        hashtagIndexRounds += 1
        hashtagRebuildRequestId = coreBridge.callAsyncParams("library.hashtags.rebuild", { limit: 200 })
    }

    function scheduleHashtagIndex() {
        if (!hasBridge || !coreBridge.coreConnected) return
        hashtagIndexTimer.restart()
    }

    function goBack() {
        if (backStack.length === 0) return
        var nextBack = backStack.slice()
        var prev = nextBack.pop()
        var nextFwd = forwardStack.slice()
        nextFwd.push(currentRoute)
        backStack = nextBack
        forwardStack = nextFwd
        applyRoute(prev)
    }

    function goForward() {
        if (forwardStack.length === 0) return
        var nextFwd = forwardStack.slice()
        var next = nextFwd.pop()
        var nextBack = backStack.slice()
        nextBack.push(currentRoute)
        backStack = nextBack
        forwardStack = nextFwd
        applyRoute(next)
    }

    Component.onCompleted: {
        refreshSharedLibraryState()
        refreshPartyStatus()
        refreshDownloadsBadge()
        refreshLocalAvailability(true)
        scheduleReplayGainIndex(2500)
        hashtagStartupTimer.start()
        if (root.hasDesktopIntegration) {
            desktopIntegration.setWindowActive(root.active)
        }
        if (root.hasBridge) {
            root.desktopSettingsReqId = coreBridge.callAsyncParams("settings.get", {})
        }
    }

    Timer {
        id: replayGainIndexTimer
        interval: 1500
        repeat: false
        onTriggered: root.runReplayGainIndex()
    }

    // UI Milestone 80: deferred, bounded hashtag index maintenance.
    Timer {
        id: hashtagStartupTimer
        interval: 3000
        repeat: false
        onTriggered: root.refreshHashtagIndex()
    }

    Timer {
        id: hashtagIndexTimer
        interval: 1500
        repeat: false
        onTriggered: root.refreshHashtagIndex()
    }

    Timer {
        id: hashtagBatchTimer
        interval: 50
        repeat: false
        onTriggered: root.runHashtagRebuild()
    }

    // UI Milestone 29: bounded fallback poll only while downloads are active; live
    // availability updates arrive as library.availability.updated events.
    Timer {
        id: availabilityPollTimer
        interval: 60000
        repeat: true
        running: root.hasBridge && root.downloadsActiveCount > 0
        onTriggered: root.refreshLocalAvailability(true)
    }

    // Periodic soft drift reconciliation while a Listening Party is playing
    Timer {
        id: partyDriftTimer
        interval: 2000
        repeat: true
        running: root.partyActive && root.partyState && !!root.partyState.is_playing &&
                 root.hasCtrl && !audioController.buffering && !audioController.resolving
        onTriggered: {
            if (!root.partyState || !root.hasCtrl) return
            var basePos = root.partyState.target_pos_ms ? Number(root.partyState.target_pos_ms) : 0
            var elapsed = root.partySnapshotRecvMs > 0 ? Math.max(0, Date.now() - root.partySnapshotRecvMs) : 0
            audioController.syncToPartyState(true, Math.round(basePos + elapsed), 400)
        }
    }

    // UI Milestone 22 (§3.2): shared watchdog for every optimistic offline "starting" entry.
    // Runs only while a snapshot-less start is pending; `offlineStartingWatchdogMs` is testable.
        Timer {
        id: continuityListRetryTimer
        interval: 1200
        repeat: false
        onTriggered: root.refreshContinuityList()
    }

Timer {
        id: offlineStartingWatchdogTimer
        objectName: "offlineStartingWatchdogTimer"
        interval: Math.max(10, root.offlineStartingWatchdogMs)
        repeat: true
        running: root.hasOptimisticStarting
        onTriggered: root.checkOfflineStartingWatchdog()
    }

    // -----------------------------------------------------------------------
    // Centralized Focus-Safe Keyboard Shortcuts (24 global bindings from Shortcuts)
    // -----------------------------------------------------------------------
    Shortcut {
        objectName: "shortcut_playPause"
        sequences: Shortcuts.sequences("playPause")
        enabled: Shortcuts.isEnabled("playPause", root.shortcutContext)
        onActivated: {
            if (root.hasCastCtrl && castController.casting) castController.togglePlayPause()
            else if (root.partyActive) root.partyTogglePlayPause()
            else if (root.hasCtrl) audioController.togglePlayPause()
        }
    }

    Shortcut {
        objectName: "shortcut_prevTrack"
        sequences: Shortcuts.sequences("prevTrack")
        enabled: Shortcuts.isEnabled("prevTrack", root.shortcutContext)
        onActivated: {
            if (root.hasCastCtrl && castController.casting) castController.previous()
            else if (root.hasCtrl) audioController.previous()
        }
    }

    Shortcut {
        objectName: "shortcut_nextTrack"
        sequences: Shortcuts.sequences("nextTrack")
        enabled: Shortcuts.isEnabled("nextTrack", root.shortcutContext)
        onActivated: {
            if (root.hasCastCtrl && castController.casting) castController.next()
            else if (root.partyActive) root.partyNext()
            else if (root.hasCtrl) audioController.next()
        }
    }

    Shortcut {
        objectName: "shortcut_seekBack"
        sequences: Shortcuts.sequences("seekBack")
        enabled: Shortcuts.isEnabled("seekBack", root.shortcutContext)
        onActivated: {
            if (root.hasCastCtrl && castController.casting)
                castController.seekToMs(Math.max(0, castController.positionMs - 10000))
            else if (root.partyActive) root.partySeekRelativeMs(-10000)
            else if (root.hasCtrl) audioController.seekRelativeMs(-10000)
        }
    }

    Shortcut {
        objectName: "shortcut_seekForward"
        sequences: Shortcuts.sequences("seekForward")
        enabled: Shortcuts.isEnabled("seekForward", root.shortcutContext)
        onActivated: {
            if (root.hasCastCtrl && castController.casting)
                castController.seekToMs(castController.positionMs + 10000)
            else if (root.partyActive) root.partySeekRelativeMs(10000)
            else if (root.hasCtrl) audioController.seekRelativeMs(10000)
        }
    }

    Shortcut {
        objectName: "shortcut_volumeUp"
        sequences: Shortcuts.sequences("volumeUp")
        enabled: Shortcuts.isEnabled("volumeUp", root.shortcutContext)
        onActivated: root.adjustVolume(0.05)
    }

    Shortcut {
        objectName: "shortcut_volumeDown"
        sequences: Shortcuts.sequences("volumeDown")
        enabled: Shortcuts.isEnabled("volumeDown", root.shortcutContext)
        onActivated: root.adjustVolume(-0.05)
    }

    Shortcut {
        objectName: "shortcut_queueMoveUp"
        sequences: Shortcuts.sequences("queueMoveUp")
        enabled: root.activeDrawerTab === "Queue" && queuePanel.focusedManualIndex > 0
        onActivated: queuePanel.moveFocused(-1)
    }

    Shortcut {
        objectName: "shortcut_queueMoveDown"
        sequences: Shortcuts.sequences("queueMoveDown")
        enabled: root.activeDrawerTab === "Queue"
                 && queuePanel.focusedManualIndex >= 0
                 && queuePanel.focusedManualIndex + 1 < (root.hasCtrl ? audioController.manualQueueCount : 0)
        onActivated: queuePanel.moveFocused(1)
    }

    Shortcut {
        objectName: "shortcut_mute"
        sequences: Shortcuts.sequences("mute")
        enabled: Shortcuts.isEnabled("mute", root.shortcutContext)
        onActivated: if (root.hasCtrl) audioController.toggleMute()
    }

    Shortcut {
        objectName: "shortcut_openEqualizer"
        sequences: Shortcuts.sequences("openEqualizer")
        enabled: Shortcuts.isEnabled("openEqualizer", root.shortcutContext)
        onActivated: root.openEqualizerDialog()
    }

    Shortcut {
        objectName: "shortcut_focusSearch"
        sequences: Shortcuts.sequences("focusSearch")
        enabled: Shortcuts.isEnabled("focusSearch", root.shortcutContext)
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        objectName: "shortcut_focusSearchSlash"
        sequences: Shortcuts.sequences("focusSearchSlash")
        enabled: Shortcuts.isEnabled("focusSearchSlash", root.shortcutContext)
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        objectName: "shortcut_historyBack"
        sequences: Shortcuts.sequences("historyBack")
        enabled: Shortcuts.isEnabled("historyBack", root.shortcutContext)
        onActivated: root.goBack()
    }

    Shortcut {
        objectName: "shortcut_historyForward"
        sequences: Shortcuts.sequences("historyForward")
        enabled: Shortcuts.isEnabled("historyForward", root.shortcutContext)
        onActivated: root.goForward()
    }

    Shortcut {
        objectName: "shortcut_openSettings"
        sequences: Shortcuts.sequences("openSettings")
        enabled: Shortcuts.isEnabled("openSettings", root.shortcutContext)
        onActivated: root.navigateTo("Settings", {})
    }

    Shortcut {
        objectName: "shortcut_openPartyView"
        sequences: Shortcuts.sequences("openPartyView")
        enabled: Shortcuts.isEnabled("openPartyView", root.shortcutContext)
        onActivated: root.navigateTo("Party", {})
    }

    Shortcut {
        objectName: "shortcut_cycleFocusNext"
        sequences: Shortcuts.sequences("cycleFocusNext")
        enabled: Shortcuts.isEnabled("cycleFocusNext", root.shortcutContext)
        onActivated: root.cycleFocusRegion(1)
    }

    Shortcut {
        objectName: "shortcut_cycleFocusPrev"
        sequences: Shortcuts.sequences("cycleFocusPrev")
        enabled: Shortcuts.isEnabled("cycleFocusPrev", root.shortcutContext)
        onActivated: root.cycleFocusRegion(-1)
    }

    Shortcut {
        objectName: "shortcut_toggleLyrics"
        sequences: Shortcuts.sequences("toggleLyrics")
        enabled: Shortcuts.isEnabled("toggleLyrics", root.shortcutContext)
        onActivated: root.toggleDrawerTab("Lyrics")
    }

    Shortcut {
        objectName: "shortcut_toggleFullscreenLyrics"
        sequences: Shortcuts.sequences("toggleFullscreenLyrics")
        enabled: Shortcuts.isEnabled("toggleFullscreenLyrics", root.shortcutContext)
        onActivated: root.toggleFullscreenLyrics()
    }

    Shortcut {
        objectName: "shortcut_toggleQueue"
        sequences: Shortcuts.sequences("toggleQueue")
        enabled: Shortcuts.isEnabled("toggleQueue", root.shortcutContext)
        onActivated: root.toggleDrawerTab("Queue")
    }

    Shortcut {
        objectName: "shortcut_toggleSources"
        sequences: Shortcuts.sequences("toggleSources")
        enabled: Shortcuts.isEnabled("toggleSources", root.shortcutContext)
        onActivated: root.toggleDrawerTab("Sources")
    }

    Shortcut {
        objectName: "shortcut_downloadAlbum"
        sequences: Shortcuts.sequences("downloadAlbum")
        enabled: Shortcuts.isEnabled("downloadAlbum", root.shortcutContext)
        onActivated: root.downloadDisplayedAlbum()
    }

    Shortcut {
        objectName: "shortcut_downloadTrack"
        sequences: Shortcuts.sequences("downloadTrack")
        enabled: Shortcuts.isEnabled("downloadTrack", root.shortcutContext)
        onActivated: root.downloadFocusedTrack()
    }

    Shortcut {
        objectName: "shortcut_openTransfers"
        sequences: Shortcuts.sequences("openTransfers")
        enabled: Shortcuts.isEnabled("openTransfers", root.shortcutContext)
        onActivated: root.navigateTo("Transfers", {})
    }

    Shortcut {
        objectName: "shortcut_showShortcuts"
        sequences: Shortcuts.sequences("showShortcuts")
        enabled: Shortcuts.isEnabled("showShortcuts", root.shortcutContext) && !shortcutsDialog.opened
        onActivated: {
            if (shortcutsDialog.opened) {
                shortcutsDialog.close()
            } else {
                shortcutsDialog.open()
            }
        }
    }

    Shortcut {
        objectName: "shortcut_quitApp"
        sequences: Shortcuts.sequences("quitApp")
        enabled: Shortcuts.isEnabled("quitApp", root.shortcutContext)
        onActivated: root.requestDesktopQuit()
    }

    Shortcut {
        objectName: "shortcut_escape"
        sequences: Shortcuts.sequences("escape")
        enabled: FocusContext.escapeBlockers === 0 && !root.inputMethodComposing && !nowPlayingSheet.opened
        onActivated: root.handleEscape()
    }

    Connections {
        target: root.hasBridge ? coreBridge : null

        function onCoreConnectedChanged() {
            if (coreBridge.coreConnected) {
                root.scheduleReplayGainIndex(1500)
                root.scheduleHashtagIndex()
                // UI Milestone 71: capability probing is asynchronous, so a first list that
                // arrives unprobed is retried by the reply handler.
                root.continuityListRetries = 0
                root.refreshContinuityList()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === root.reqLocalFilesId && method === "library.files.track") {
                root.reqLocalFilesId = ""
                localFilesSheet.loading = false
                if (ok && data) {
                    localFilesSheet.files = data.files ? data.files : []
                    localFilesSheet.activeFileId = data.active ? String(data.active.file_id || "") : ""
                    localFilesSheet.activeDeterminedBy = data.active
                        ? String(data.active.determined_by || "none") : "none"
                    if (data.track) localFilesSheet.track = root.normalizeInspectorTrack(data.track)
                    localFilesSheet.errorText = ""
                } else {
                    localFilesSheet.errorText = error && String(error).length > 0
                        ? String(error) : qsTr("Could not read the local files for this track.")
                }
                return
            }
            if (requestId === root.reqLocalFilesRemoveId && method === "library.files.remove") {
                root.reqLocalFilesRemoveId = ""
                if (!ok) {
                    ToastService.show(error && String(error).length > 0
                        ? String(error) : qsTr("Could not remove the local file."), "error")
                    return
                }
                ToastService.show(qsTr("Local file removed."), "info")
                root.refreshLocalFiles()
                root.refreshLocalAvailability(true)
                return
            }
            if (requestId === root.reqLocalFilesVerifyId && method === "library.files.verify") {
                root.reqLocalFilesVerifyId = ""
                if (!ok) {
                    ToastService.show(error && String(error).length > 0
                        ? String(error) : qsTr("Could not verify the local file."), "error")
                    return
                }
                ToastService.show(qsTr("Local file verified."), "info")
                root.refreshLocalFiles()
                return
            }
            if (method === "library.hashtags.status" && requestId === root.hashtagStatusRequestId) {
                root.hashtagStatusRequestId = ""
                if (ok && data && data.stale === true) root.runHashtagRebuild()
                return
            }
            if (method === "library.hashtags.rebuild" && requestId === root.hashtagRebuildRequestId) {
                root.hashtagRebuildRequestId = ""
                if (!ok) return
                if (data && data.done === true) {
                    root.hashtagIndexRounds = 0
                } else {
                    hashtagBatchTimer.restart()
                }
                return
            }
            if (requestId === root.desktopSettingsReqId && method === "settings.get") {
                root.desktopSettingsReqId = ""
                if (ok && data && data.desktop) {
                    root.applyDesktopPolicy(data.desktop)
                }
                return
            }
            // UI Milestone 71: keep the launch offer in sync with settings changes and
            // per-device muting performed from the sheet or Settings.
            if (ok && (method === "settings.update" || method === "continuity.setNeverAsk")) {
                root.refreshContinuityList()
            }
            // UI Milestone 71: launch offer and continuation replies.
            if (requestId === root.continuityListReqId) {
                root.continuityListReqId = ""
                if (!ok) return
                var continuityData = data && typeof data === "object" ? data : ({})
                root.continuityPromptCandidate = continuityData.prompt && typeof continuityData.prompt === "object"
                    ? continuityData.prompt : ({})
                if (continuityData.connected === true && continuityData.probed !== true
                        && root.continuityListRetries < 2) {
                    root.continuityListRetries += 1
                    continuityListRetryTimer.restart()
                }
                return
            }
            if (requestId === root.continuityContinueReqId) {
                root.continuityContinueReqId = ""
                root.continuityContinueBusy = false
                if (!ok) {
                    ToastService.show(error && String(error).length > 0
                        ? String(error)
                        : qsTr("Couldn't reach your other device's playback."), "error", "continuity-continue")
                    return
                }
                var continuityResult = data && typeof data === "object" ? data : ({})
                if (continuityResult.deferred_search === true) {
                    continuitySheet.close()
                    root.navigateTo("Search", { query: String(continuityResult.search_query || "") })
                    ToastService.show(qsTr("Track identity wasn't shared; searching by title and artist."),
                                      "info", "continuity-search")
                    return
                }
                if (continuityResult.session && typeof continuityResult.session === "object") {
                    if (root.hasCtrl) {
                        audioController.applyContinuitySession(continuityResult.session,
                                                               String(continuityResult.device_name || ""))
                    }
                    continuitySheet.close()
                    var sourceName = String(continuityResult.device_name || "").trim()
                    if (sourceName.length === 0) sourceName = qsTr("your other device")
                    var posText = coreBridge.formatDurationMs(Number(continuityResult.session.position_ms || 0))
                    var continueMessage = qsTr("Continued from %1. Press Play to resume at %2.").arg(sourceName).arg(posText)
                    var skipped = Number(continuityResult.session.skipped_count || 0)
                    if (skipped > 0) {
                        continueMessage += " " + qsTr("%1 tracks weren't found and were skipped.").arg(skipped)
                    }
                    ToastService.show(continueMessage, "success", "continuity-continue")
                    return
                }
                ToastService.show(qsTr("That device's playback is no longer available."),
                                  "error", "continuity-continue")
                return
            }
            if (requestId === root.reqReplayGainIndexId) {
                root.reqReplayGainIndexId = ""
                if (root.replayGainIndexPending) {
                    root.replayGainIndexPending = false
                    root.scheduleReplayGainIndex(1200)
                }
                return
            }
            if (method === "offline.pin" || method === "offline.unpin" || method === "offline.cancel"
                    || method === "offline.resume" || method === "offline.pause" || method === "offline.dismiss") {
                var req = root.offlinePinRequests[requestId]
                if (!req) return
                var requests = Object.assign({}, root.offlinePinRequests)
                delete requests[requestId]
                root.offlinePinRequests = requests
                var starting = Object.assign({}, root.offlineStarting)
                if (req.action === "pin") {
                    delete starting[req.scopeKey]
                }
                var errorCode = root.hasBridge ? String(coreBridge.lastErrorCode || "") : ""
                if (req.action === "dismiss") {
                    // §4.3: a rejected dismissal never removes the snapshot; explain the stable code.
                    if (!ok) {
                        if (errorCode === "not_terminal") {
                            ToastService.show(qsTr("Finish or cancel the download before dismissing it."),
                                              "error", "offline-dismiss-not-terminal")
                        } else if (errorCode === "invalid_argument") {
                            ToastService.show(qsTr("Unsupported offline scope_type."),
                                              "error", "offline-dismiss-invalid")
                        } else {
                            ToastService.show(error || qsTr("Could not dismiss the download details."),
                                              "error", "offline-dismiss-error")
                        }
                    }
                    root.offlineStarting = starting
                    root.refreshOfflineAndNetworkState()
                    return
                }
                if (!ok) {
                    // Only a failed pin gets an optimistic error card, and never over a live
                    // active/paused snapshot (so Cancel/Resume/Dismiss stay consistent with Go).
                    var existingSnap = root.offlineScopes[req.scopeKey]
                    var hasLiveSnap = !!existingSnap && (existingSnap.scope_state === "starting"
                        || existingSnap.scope_state === "resolving"
                        || existingSnap.scope_state === "downloading"
                        || existingSnap.scope_state === "paused")
                    if (req.action === "pin" && errorCode !== "paused_exists" && errorCode !== "pin_busy" && !hasLiveSnap) {
                        starting[req.scopeKey] = {
                            scope_state: "error",
                            error_code: errorCode,
                            error_text: error || qsTr("Download failed."),
                            progress_text: "",
                            tracks: [],
                            request_id: requestId,
                            started_at_ms: req.startedAtMS !== undefined ? req.startedAtMS : Date.now()
                        }
                    }
                    ToastService.show(error || qsTr("Download failed."), "error")
                    if (req.action === "pin" && root.hasDesktopIntegration) {
                        desktopIntegration.notifyDownloadFailed({ scope_key: req.scopeKey })
                    }
                } else if (data && data.canceled) {
                    ToastService.show(data.message || qsTr("Download canceled."), "info")
                } else if (data && data.already_running) {
                    // no-op
                } else if (req.action === "pin") {
                    ToastService.show(data && data.message ? data.message : qsTr("Download complete."), "success")
                    if (root.hasDesktopIntegration) {
                        desktopIntegration.notifyDownloadFinished({ scope_key: req.scopeKey })
                    }
                } else if (req.action === "unpin") {
                    ToastService.show(qsTr("Removed offline copy."), "success")
                } else if (req.action === "cancel") {
                    ToastService.show(data && data.message ? data.message : qsTr("Download canceled."), "info")
                } else if (req.action === "resume") {
                    ToastService.show(data && data.message ? data.message : qsTr("Download resumed."), "info")
                }
                root.offlineStarting = starting
                root.refreshOfflineAndNetworkState()
                return
            }
            if (method === "transfers.stats" && requestId === root.reqDownloadsStatsId) {
                root.reqDownloadsStatsId = ""
                if (ok && data && data.counts) {
                    root.downloadsActiveCount = Number(data.counts.active_tab || 0)
                }
                return
            }
            if (!ok) {
                if (method.indexOf("party.") === 0 && error && error.length > 0) {
                    root.partyError = error
                }
                return
            }
            if (requestId === root.reqPartyStatusId && method === "party.status") {
                root.reqPartyStatusId = ""
                if (data && data.active) {
                    root.applyPartyStateSnapshot(data)
                } else if (root.partyActive) {
                    root.clearLocalPartyState()
                }
                return
            } else if (requestId === root.reqPartyJoinId && method === "party.join") {
                root.reqPartyJoinId = ""
                root.partyError = ""
                if (data && data.active) {
                    root.applyPartyStateSnapshot(data)
                }
                return
            } else if (requestId === root.reqPartyGroupsId && method === "groups.list") {
                root.reqPartyGroupsId = ""
                root.partyJoinedGroups = data && data.groups ? data.groups : []
                return
            } else if (method.indexOf("party.") === 0 && method !== "party.leave" && data && data.active) {
                root.partyError = ""
                root.applyPartyStateSnapshot(data)
                return
            }
            if (requestId === root.reqLikedKeysId && method === "library.liked.list") {
                var nextMap = {}
                var keys = data && data.liked_keys ? data.liked_keys : []
                for (var i = 0; i < keys.length; ++i) {
                    nextMap[keys[i]] = true
                }
                root.likedKeys = nextMap
            } else if (requestId === root.reqPlaylistsListId && method === "library.playlists.list") {
                root.playlistsList = data && data.playlists ? data.playlists : []
            } else if (method === "library.liked.toggle" && data && data.track_key) {
                var copy = Object.assign({}, root.likedKeys)
                if (data.liked) {
                    copy[data.track_key] = true
                } else {
                    delete copy[data.track_key]
                }
                root.likedKeys = copy
            } else if (requestId === root.reqPlayAlbumId && method === "catalog.album") {
                root.reqPlayAlbumId = ""
                var albumTracks = data && data.tracks ? data.tracks : []
                if (ok && albumTracks.length > 0 && root.hasCtrl) {
                    audioController.playTrackList(albumTracks, 0, root.pendingPlayAlbumShuffle)
                } else if (!ok) {
                    ToastService.show(error && error.length > 0 ? error : "Could not load that album.", "error")
                } else {
                    ToastService.show("This album has no tracks to play.", "error")
                }
            } else if (requestId === root.reqAvailabilityId && method === "library.availability") {
                root.reqAvailabilityId = ""
                if (!ok) {
                    return
                }
                var avEntries = data && data.entries ? data.entries : []
                var avNext = {}
                for (var ai = 0; ai < avEntries.length; ++ai) {
                    var avEntry = avEntries[ai]
                    if (!avEntry || !avEntry.state) continue
                    if (avEntry.track_key) avNext[avEntry.track_key] = avEntry.state
                    if (avEntry.recording_mbid) avNext[avEntry.recording_mbid] = avEntry.state
                }
                root.localTrackStates = avNext
            } else if (requestId === root.reqOfflineListId && method === "offline.list") {
                root.reqOfflineListId = ""
                var nextTrackPins = {}
                var tKeys = data && data.pinned_track_keys ? data.pinned_track_keys : []
                for (var ti = 0; ti < tKeys.length; ++ti) {
                    nextTrackPins[tKeys[ti]] = true
                }
                var nextScopePins = {}
                var sKeys = data && data.pinned_scopes ? data.pinned_scopes : []
                for (var si = 0; si < sKeys.length; ++si) {
                    nextScopePins[sKeys[si]] = true
                }
                root.pinnedTrackKeys = nextTrackPins
                root.pinnedScopes = nextScopePins
                root.pinnedScopeTracks = data && data.pinned_scope_tracks ? data.pinned_scope_tracks : ({})
                root.offlineStats = data && data.stats ? data.stats : null
                var missingProjection = data && data.missing_pinned ? data.missing_pinned : ({})
                root.missingPinnedKeys = missingProjection.keys ? missingProjection.keys : ({})
                root.missingPinnedScopes = missingProjection.scopes ? missingProjection.scopes : ({})
            } else if (requestId === root.reqNetStateId && method === "network.state.get") {
                if (data) {
                    if (data.state && data.state.connection_type) {
                        root.networkConnectionType = data.state.connection_type
                    }
                    if (data.offline_mode_forced !== undefined) {
                        root.offlineModeForced = !!data.offline_mode_forced
                    }
                }
            } else if (requestId === root.reqRadioStartId && method === "radio.start") {
                root.reqRadioStartId = ""
                var radioTracks = (data && data.tracks) ? data.tracks : []
                var radioWarning = (data && data.warning) ? String(data.warning) : ""
                if (root.hasCtrl && radioTracks.length > 0) {
                    audioController.startRadioQueue(
                        data.seed || ({}),
                        data.seed_label || qsTr("Auto-Radio"),
                        radioTracks,
                        data.session_id || "",
                        data.mode || "balanced",
                        data.providers_used || [],
                        !!data.degraded,
                        radioWarning
                    )
                }
                if (radioWarning.length > 0) {
                    ToastService.show(radioWarning, radioTracks.length > 0 ? "warning" : "error", "radio-start")
                } else if (radioTracks.length === 0) {
                    ToastService.show(qsTr("No radio tracks found for this seed."), "warning", "radio-start")
                }
            }
        }

        // §5.4: CoreBridge emits this after storing a valid offline.progress snapshot, so Main
        // clears the optimistic entry exactly on the first live event (no JSON parsing in QML).
        function onOfflineScopeUpdated(scopeKey) {
            root.clearOfflineStarting(scopeKey)
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "remote.player.consentRequest") {
                var consentPayload = ({})
                try { consentPayload = JSON.parse(payloadJson) } catch (consentError) { consentPayload = ({}) }
                root.remoteConsentRequest = consentPayload
                remoteConsentDialog.openFor(consentPayload)
                return
            }
            if (eventType === "remote.player.lease") {
                var leasePayload = ({})
                try { leasePayload = JSON.parse(payloadJson) } catch (leaseError) { leasePayload = ({}) }
                root.remoteControlled = !!(leasePayload && leasePayload.active)
                root.remoteControllerLabel = leasePayload && leasePayload.label ? String(leasePayload.label) : ""
                return
            }
            if (eventType === "remote.command.result") {
                var resultPayload = ({})
                try { resultPayload = JSON.parse(payloadJson) } catch (resultError) { resultPayload = ({}) }
                if (resultPayload && resultPayload.status === "applied") {
                    ToastService.show(qsTr("Controlled by %1").arg(resultPayload.controller_label || qsTr("another device")), "info", "remote")
                }
                return
            }
            if (eventType === "library.updated") {
                root.refreshSharedLibraryState()
                root.refreshLocalAvailability(false)
                root.scheduleReplayGainIndex(1800)
                root.scheduleHashtagIndex()
            } else if (eventType === "library.availability.updated") {
                root.applyAvailabilityDelta(payloadJson)
                if (localFilesSheet.opened) root.refreshLocalFiles()
            } else if (eventType === "offline.progress") {
                // CoreBridge owns the per-scope progress snapshot; no list refresh per byte event.
            } else if (eventType === "offline.updated") {
                root.refreshOfflineAndNetworkState()
                root.refreshDownloadsBadge()
                root.refreshLocalAvailability(false)
                root.scheduleReplayGainIndex(1800)
                if (localFilesSheet.opened) root.refreshLocalFiles()
            } else if (eventType === "library.mirror.updated") {
                root.scheduleReplayGainIndex(1800)
                if (localFilesSheet.opened) root.refreshLocalFiles()
            } else if (eventType === "downloads.updated" || eventType === "debrid.cloud.updated" || eventType === "transfers.updated") {
                root.refreshDownloadsBadge()
            } else if (eventType === "settings.updated") {
                root.refreshOfflineAndNetworkState()
                try {
                    var settingsPayload = JSON.parse(payloadJson)
                    if (settingsPayload && settingsPayload.desktop) {
                        root.applyDesktopPolicy(settingsPayload.desktop)
                    }
                } catch (settingsError) {
                    // Malformed settings events are ignored; the last applied policy stays.
                }
            } else if (eventType === "network.state.updated") {
                root.refreshOfflineAndNetworkState()
            } else if (eventType === "library.sync.updated") {
                libraryView.refreshSyncStatus()
            } else if (eventType === "groups.updated") {
                if (root.currentRoute.view === "Groups") {
                    groupsView.loadAll()
                }
            } else if (eventType === "channels.updated") {
                homeView.refreshChannelReleases()
                if (root.currentRoute.view === "Channels") {
                    channelsView.loadAll()
                }
            } else if (eventType === "bandwidth.updated") {
                if (root.currentRoute.view === "Diagnostics") diagnosticsView.refresh()
            } else if (eventType === "party.state") {
                var pst = null
                try { pst = JSON.parse(payloadJson) } catch (e) { return }
                if (pst) root.applyPartyStateSnapshot(pst)
            } else if (eventType === "party.reaction") {
                var preact = null
                try { preact = JSON.parse(payloadJson) } catch (e) { return }
                if (preact) {
                    var nextReacts = (root.partyReactions || []).slice()
                    nextReacts.push(preact)
                    if (nextReacts.length > 50) {
                        nextReacts = nextReacts.slice(nextReacts.length - 50)
                    }
                    root.partyReactions = nextReacts
                }
            } else if (eventType === "party.hostChanged") {
                var phc = null
                try { phc = JSON.parse(payloadJson) } catch (e) { return }
                if (phc) {
                    root.partyNotice = phc.is_local_host
                        ? qsTr("Host handoff: you are now the Listening Party host.")
                        : qsTr("Host handoff: %1 is now the host.").arg(phc.host_display_name || qsTr("another listener"))
                }
            } else if (eventType === "party.ended") {
                root.clearLocalPartyState()
            } else if (eventType === "party.error") {
                var perr = null
                try { perr = JSON.parse(payloadJson) } catch (e) { return }
                if (perr && perr.error) {
                    root.partyError = perr.error
                }
            } else if (eventType === "debrid.source.fill" || eventType === "debrid.source.updated") {
                if (typeof addonsView !== "undefined" && addonsView) addonsView.refreshDebridSource()
                if (typeof sourcesPanel !== "undefined" && sourcesPanel) sourcesPanel.refreshSourceRequests()
            } else if (eventType === "daemon.status") {
                if (root.hasBridge && coreBridge.daemonConnected) {
                    homeView.refreshChannelReleases()
                    root.refreshPartyStatus()
                    if (typeof addonsView !== "undefined" && addonsView) addonsView.refreshDebridSource()
                    if (root.currentRoute.view === "Groups") groupsView.loadAll()
                    else if (root.currentRoute.view === "Party") root.refreshPartyEligibleGroups()
                    else if (root.currentRoute.view === "Channels") channelsView.loadAll()
                    else if (root.currentRoute.view === "Library") libraryView.refreshSyncStatus()
                    else if (root.currentRoute.view === "Diagnostics") diagnosticsView.refresh()
                }
            } else if (eventType === "daemon.event") {
                var ev = null
                try {
                    ev = JSON.parse(payloadJson)
                } catch (e) {
                    return
                }
                if (!ev) return
                var evType = ev.event_type ? ev.event_type : ""
                if (ev.kind === "channel_release" || evType === "CHANNEL_RELEASE" || evType === "CHANNEL_UPSERT") {
                    homeView.refreshChannelReleases()
                    if (root.currentRoute.view === "Channels") {
                        if (evType === "CHANNEL_UPSERT") channelsView.loadAll()
                        else channelsView.refreshReleases()
                    }
                } else if (evType === "MANIFEST_PUBLISH" || evType === "MANIFEST_REVOKE" ||
                           evType === "MEMBER_UPDATE" || evType === "CONTRACT_UPDATE") {
                    if (root.currentRoute.view === "Groups") {
                        groupsView.refreshSelectedGroup()
                    }
                }
            }
        }
    }

    Connections {
        target: root.hasCtrl ? audioController : null

        function onExternalFallbackRequested(track) {
            root.activeDrawerTab = "Sources"
            if (root.compactLayout) {
                nowPlayingSheet.openTab("Sources")
            } else {
                root.rightDrawerOpen = true
            }
        }

        function onPartyTrackEnded() {
            if (root.partyActive && root.partyIsHost) {
                root.partyNext()
            }
        }

        function onPartyTransportRequested(action, positionMs) {
            if (!root.partyActive || !root.partyIsHost) return
            if (action === "play") root.partyPlay()
            else if (action === "pause") root.partyPause()
            else if (action === "seek") root.partySeekToMs(positionMs)
            else if (action === "next") root.partyNext()
        }
    }

    // Keyboard Shortcuts Reference Modal
    KeyboardShortcutsDialog {
        id: shortcutsDialog
        objectName: "shortcutsDialog"
        parent: Overlay.overlay
    }

    // 10-Band Graphic Equalizer Modal (UI Milestone 6)
    EqualizerDialog {
        id: equalizerDialog
        objectName: "equalizerDialog"
        parent: Overlay.overlay
    }

    // Multi-Device Pairing & Linked Devices Modal (UI Milestone 8)
    PairingWizard {
        id: pairingWizard
        objectName: "pairingWizard"
        parent: Overlay.overlay
    }

    // Identity Backup & Recovery Modal (UI Milestone 8)
    RecoveryDialog {
        id: recoveryDialog
        objectName: "recoveryDialog"
        parent: Overlay.overlay
    }

    // UI Milestone 69: guided migration wizard (Spotify / YouTube Music exports).
    MigrationWizardHost {
        id: migrationWizardHost
        objectName: "migrationWizardHostMain"
        parent: Overlay.overlay
        onYoutubeLinkRequested: {
            root.navigateTo("Library", {})
            libraryView.openYouTubeImportDialog("")
        }
        onMigrationApplied: function(section) { root.refreshSharedLibraryState() }
    }

    // UI Milestone 71: cross-device continuity devices sheet and its confirmation.
    ContinuitySheet {
        id: continuitySheet
        objectName: "continuitySheetHost"
        parent: Overlay.overlay
        onContinueRequested: function(device) { root.requestContinuityContinue(device) }
        onOpenSettingsRequested: {
            continuitySheet.close()
            root.navigateTo("Settings", {})
        }
        onPanelClosed: root.refreshContinuityList()
    }

    CastPicker {
        id: castSheet
        objectName: "castPickerHost"
        parent: Overlay.overlay
    }

    Connections {
        target: root.hasCastCtrl ? castController : null
        function onToastRequested(message, severity) {
            ToastService.show(String(message), String(severity || "info"), "cast")
        }
    }

    ContinuityConfirmDialog {
        id: continuityConfirm
        parent: Overlay.overlay
        onConfirmed: {
            var device = root.continuityPendingDevice
            root.continuityPendingDevice = null
            root.performContinuityContinue(device)
        }
        onCancelled: root.continuityPendingDevice = null
    }

    RemoteConsentDialog {
        id: remoteConsentDialog
        parent: Overlay.overlay
        onAllowRequested: function(scopes) { root.allowRemoteControl(scopes) }
        onDenyRequested: root.denyRemoteControl()
    }

    // Mobile Full-Screen Now Playing Sheet
    NowPlayingSheet {
        id: nowPlayingSheet
        objectName: "nowPlayingSheet"
        parent: Overlay.overlay
        accentHex: root.ambientAccentHex
        likedKeys: root.likedKeys
        onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
        onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
        onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
        onOpenAddons: root.navigateTo("Addons", {})
        onOpenLocalFilesRequested: function(track) { root.openLocalFiles(track) }
        onEscapePressed: root.handleEscape()
    }

    // UI Milestone 75: local file inspector for the current track.
    LocalFilesSheet {
        id: localFilesSheet
        objectName: "localFilesSheetHost"
        parent: Overlay.overlay
        onPlayFileRequested: function(track, fileId) { root.playLocalVersion(track, fileId) }
        onVerifyRequested: function(fileId, track) { root.verifyLocalFile(fileId, track) }
        onRemoveRequested: function(fileId, track, active) { root.removeLocalFile(fileId, track, active) }
        onPanelClosed: root.reqLocalFilesId = ""
    }

    Connections {
        target: root.hasCtrl ? audioController : null
        ignoreUnknownSignals: true
        function onActiveCandidateIdChanged() {
            if (localFilesSheet.opened) root.refreshLocalFiles()
        }
        function onCurrentTrackChanged() {
            if (!localFilesSheet.opened) return
            var next = root.normalizeInspectorTrack(audioController.currentTrack)
            if (next.track_key !== localFilesSheet.track.track_key
                    || next.recording_mbid !== localFilesSheet.track.recording_mbid) {
                localFilesSheet.track = next
                localFilesSheet.files = []
                localFilesSheet.activeFileId = ""
                root.refreshLocalFiles()
            }
        }
    }

    // Shared Add-to-Playlist Dialog
    Dialog {
        id: addToPlaylistDialog
        objectName: "addToPlaylistDialog"
        title: qsTr("Add to Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(360, root.width - 32)
        standardButtons: Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: root.pendingAddTrack && root.pendingAddTrack.title
                    ? qsTr("Add \"%1\" to:").arg(root.pendingAddTrack.title)
                    : qsTr("Select a playlist:")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                elide: Text.ElideRight
            }

            Repeater {
                model: root.playlistsList
                delegate: Button {
                    id: pickPlBtn
                    required property var modelData
                    readonly property int trackCount: modelData.track_count ? Number(modelData.track_count) : 0
                    objectName: "playlistPickerRow_" + String(modelData.id)
                    Layout.fillWidth: true
                    implicitHeight: Theme.touchTargetMin
                    text: modelData.name + " (" + (modelData.track_count ? modelData.track_count : 0) + ")"
                    Accessible.name: qsTr("%1, %2 tracks").arg(String(modelData.name || "")).arg(pickPlBtn.trackCount)
                    onClicked: {
                        if (root.hasBridge && root.pendingAddTrack) {
                            coreBridge.callAsyncParams("library.playlists.addTrack", {
                                playlist_id: modelData.id,
                                track: root.pendingAddTrack
                            })
                        }
                        addToPlaylistDialog.close()
                    }
                    background: Rectangle {
                        radius: Theme.radiusSm
                        color: pickPlBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: pickPlBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        verticalAlignment: Text.AlignVCenter
                        leftPadding: Theme.spaceSm
                    }
                }
            }

            Label {
                visible: root.playlistsList.length === 0
                Layout.fillWidth: true
                text: qsTr("No playlists yet. Create one in Your Library.")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }
    }

    ColumnLayout {
        id: rootShell
        anchors.fill: parent
        spacing: 0

        // Upper 3-pane workspace (Sidebar + Main Viewport + Right Context Drawer)
        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: root.compactLayout ? 0 : Theme.spaceSm

            // Left Collapsible Sidebar (Desktop)
            Sidebar {
                id: sidebar
                visible: !root.compactLayout
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.leftMargin: Theme.spaceSm
                Layout.preferredWidth: root.effectiveSidebarCollapsed
                    ? Theme.sidebarCollapsedWidth
                    : Theme.sidebarExpandedWidth
                collapsed: root.effectiveSidebarCollapsed
                activeSection: root.activeSection
                coreConnected: root.hasBridge ? coreBridge.coreConnected : false
                daemonConnected: root.hasBridge ? coreBridge.daemonConnected : false
                daemonState: root.hasBridge ? coreBridge.daemonState : "disconnected"
                partyActive: root.partyActive
                debugMode: root.hasBridge ? coreBridge.debugMode : false
                downloadsActive: root.downloadsActiveCount
                settingsSections: settingsView.filteredSettingsSections
                settingsActiveSection: settingsView.activeSection
                onSectionSelected: function(sectionId) {
                    if (sectionId === "Settings") {
                        if (root.currentRoute.view === "Settings") {
                            settingsView.scrollToTop()
                            return
                        }
                        root.openSettingsSection(root.lastSettingsSection)
                        return
                    }
                    root.navigateTo(sectionId, {})
                }
                onSettingsSectionSelected: function(sectionId) {
                    root.openSettingsSection(sectionId)
                }
                onToggleCollapsed: root.toggleSidebarCollapsed()
            }

            SettingsSubSidebar {
                id: settingsSubSidebar
                visible: root.settingsSubVisible
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.preferredWidth: root.effectiveSettingsSubWidth
                sections: settingsView.filteredSettingsSections
                activeSection: settingsView.activeSection
                onSectionSelected: function(sectionId) { root.openSettingsSection(sectionId) }
            }

            // Center Column: TopBar + Main Views
            Rectangle {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.minimumWidth: 320
                Layout.topMargin: root.compactLayout ? 0 : Theme.spaceSm
                Layout.leftMargin: 0
                Layout.rightMargin: (!root.rightDrawerOpen && !root.compactLayout) ? Theme.spaceSm : 0
                radius: root.compactLayout ? 0 : Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: root.compactLayout ? 0 : 1
                clip: true

                // Subtle ambient top gradient matching active view's AccentHex
                Rectangle {
                    anchors.top: parent.top
                    anchors.left: parent.left
                    anchors.right: parent.right
                    height: 220
                    gradient: Gradient {
                        GradientStop { position: 0.0; color: Theme.tintColor(root.ambientAccentHex, 0.16) }
                        GradientStop { position: 1.0; color: "transparent" }
                    }
                }

                ColumnLayout {
                    anchors.fill: parent
                    spacing: 0

                    TopBar {
                        id: topBar
                        Layout.fillWidth: true
                        Layout.preferredHeight: Theme.topBarHeight
                        canGoBack: root.backStack.length > 0
                        canGoForward: root.forwardStack.length > 0
                        compactLayout: root.compactLayout
                        rightDrawerOpen: root.rightDrawerOpen
                        coreConnected: root.hasBridge ? coreBridge.coreConnected : false
                        daemonConnected: root.hasBridge ? coreBridge.daemonConnected : false
                        daemonState: root.hasBridge ? coreBridge.daemonState : "disconnected"
                        offlineModeActive: root.offlineModeForced
                        networkConnectionType: root.networkConnectionType
                        onBackClicked: root.goBack()
                        onForwardClicked: root.goForward()
                        onDrawerToggleClicked: root.rightDrawerOpen = !root.rightDrawerOpen
                        onDaemonStatusClicked: root.navigateTo((root.hasBridge && coreBridge.daemonConnected) ? "Diagnostics" : "Settings", {})
                        onNetworkBadgeClicked: root.navigateTo("Settings", {})
                        onSearchSubmitted: function(q) {
                            if (root.currentRoute.view === "Search") {
                                // Submitting the same query again forces a refresh
                                // (Enter = revalidate); a different query starts a
                                // fresh search. The active filter is preserved.
                                var force = q === searchView.query
                                root.currentRoute = { view: "Search", id: "", query: q }
                                searchView.runSearch(q, undefined, force)
                            } else if (q.length > 0) {
                                root.navigateTo("Search", { query: q })
                            }
                        }
                        onSearchCommitted: function(q) {
                            // UI M30: only an explicit submit is a committed search;
                            // the debounced onSearchSubmitted above never records.
                            if (q.length > 0) searchView.recordSearch(q)
                        }
                    }

                    // Active View Container
                    FocusScope {
                        id: contentFocusScope
                        objectName: "contentFocusScope"
                        readonly property string focusRegionId: "content"
                        Layout.fillWidth: true
                        Layout.fillHeight: true

                        HomeView {
                            id: homeView
                            objectName: "homeView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Home"
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenSearch: root.navigateTo("Search", {})
                            onOpenSettings: root.navigateTo("Settings", {})
                            onOpenChannels: root.navigateTo("Channels", {})
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onPlayAlbumRequested: function(mbid, shuf) { root.playAlbumById(mbid, shuf) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onOpenAlbumSearchRequested: function(q) { root.navigateTo("Search", { query: q }) }
                        }

                        SearchView {
                            id: searchView
                            objectName: "searchView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Search"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            localTrackStates: root.localTrackStates
                            // UI M30: opening or playing a result confirms the query
                            // that produced it; follow-up actions (like/queue/pin/...) do not.
                            onOpenArtist: function(mbid, hint) { searchView.recordCurrentSearch(); root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { searchView.recordCurrentSearch(); root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onOpenHashtag: function(key) { root.navigateToHashtag(key) }
                            onPlayTrack: function(track) { searchView.recordCurrentSearch(); if (root.hasCtrl) audioController.playTrack(track) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onStartRadioFromTrack: function(track) { searchView.recordCurrentSearch(); root.startRadioFromTrack(track) }
                            onStartRadioFromArtist: function(mbid, name) { searchView.recordCurrentSearch(); root.startRadioFromArtist(mbid, name) }
                            onPlayAlbumRequested: function(mbid, shuffle) { searchView.recordCurrentSearch(); root.playAlbumById(mbid, shuffle) }
                            onSearchQueryReplayed: function(q) {
                                topBar.setSearchQuerySilently(q)
                                root.currentRoute = { view: "Search", id: "", query: q }
                            }
                        }

                        ArtistView {
                            id: artistView
                            objectName: "artistView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Artist"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            localTrackStates: root.localTrackStates
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onOpenHashtag: function(key) { root.navigateToHashtag(key) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onStartRadioFromArtist: function(mbid, name) { root.startRadioFromArtist(mbid, name) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onPlayAlbumRequested: function(mbid, shuffle) { root.playAlbumById(mbid, shuffle) }
                            onPlayNextListRequested: function(tracks) { if (root.hasCtrl) audioController.playNextList(tracks) }
                            onAddAllToQueueRequested: function(tracks) { if (root.hasCtrl) audioController.addToQueueList(tracks) }
                        }

                        AlbumView {
                            id: albumView
                            objectName: "albumView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Album"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            localTrackStates: root.localTrackStates
                            pinnedScopes: root.pinnedScopes
                            pinnedScopeTracks: root.pinnedScopeTracks
                            offlineScopes: root.offlineScopes
                            offlineStarting: root.offlineStarting
                            // UI M27.1: shell-owned missing state (externally owned inputs).
                            libraryMissing: root.currentAlbumLibraryMissing
                            missingPinnedCount: root.currentAlbumMissingCount
                            missingPinnedKeys: root.missingPinnedKeys
                            partyModeActive: root.partyActive
                            partyIsHost: root.partyIsHost
                            onLibraryRefreshRequested: root.refreshOfflineAndNetworkState()
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenHashtag: function(key) { root.navigateToHashtag(key) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onCancelOfflineRequested: function(st, sid) { root.cancelOffline(st, sid) }
                            onResumeOfflineRequested: function(st, sid) { root.resumeOffline(st, sid) }
                            onPinAlbumFromSourceRequested: function(sessionId, sourceId, fill, tracks, scope, deliveryMode) { root.pinOfflineFromAlbumSource(sessionId, sourceId, fill, tracks, scope, deliveryMode) }
                            onDismissOfflineProgressRequested: function(st, sid) { root.dismissOfflineProgress(st, sid, "") }
                            onOpenDownloadsRequested: root.navigateTo("Transfers", {})
                            onAlbumNoticeRequested: function(message, severity) { ToastService.show(message, severity || "info") }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                            onStartRadioFromArtistRequested: function(mbid, name) { root.startRadioFromArtist(mbid, name) }
                            onPlayNextListRequested: function(tracks) { if (root.hasCtrl) audioController.playNextList(tracks) }
                            onAddAllToQueueRequested: function(tracks) { if (root.hasCtrl) audioController.addToQueueList(tracks) }
                            onAddToPartyQueueRequested: function(track) { root.partyAddToQueue(track) }
                            onPlayInPartyRequested: function(track) { root.partySetTrack(track) }
                        }

                        TagView {
                            id: tagView
                            objectName: "tagView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Tag"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            localTrackStates: root.localTrackStates
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onOpenHashtag: function(key) { root.navigateToHashtag(key) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                        }

                        LibraryView {
                            id: libraryView
                            objectName: "libraryView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Library"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            pinnedScopes: root.pinnedScopes
                            pinnedScopeTracks: root.pinnedScopeTracks
                            offlineScopes: root.offlineScopes
                            offlineStarting: root.offlineStarting
                            offlineStats: root.offlineStats
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onCancelOfflineRequested: function(st, sid) { root.cancelOffline(st, sid) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                            onOpenMigrationWizardRequested: root.openMigrationWizard()
                            onInspectTrackFilesRequested: function(track) { root.openLocalFiles(track) }
                            onOpenDownloadSettingsRequested: root.navigateTo("Settings", {})
                        }

                        TransfersView {
                            id: transfersView
                            objectName: "transfersView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Transfers"
                            onActiveCountChanged: function(n) { root.downloadsActiveCount = n }
                            onPlayOfflineRequested: function(tracks) {
                                if (root.hasCtrl && tracks && tracks.length > 0) audioController.playTrackList(tracks, 0, false)
                            }
                            onOpenSettingsRequested: root.navigateTo("Settings", {})
                            onOpenAlbumRequested: function(mbid) { if (mbid.length > 0) root.navigateTo("Album", { id: mbid }) }
                            onOpenDiagnosticsRequested: function(context) {
                                diagnosticsView.showContext(context)
                                root.navigateTo("Diagnostics", {})
                            }
                        }

                        MusicTasteView {
                            id: musicTasteView
                            objectName: "musicTasteView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Taste"
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                        }

                        AddonsView {
                            id: addonsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Addons"
                            onOpenGroupsRequested: root.navigateTo("Groups", {})
                        }

                        DiagnosticsView {
                            id: diagnosticsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Diagnostics"
                            onOpenSettings: root.navigateTo("Settings", {})
                        }

                        DebugView {
                            id: debugView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Debug"
                        }

                        SettingsView {
                            id: settingsView
                            objectName: "settingsView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Settings"
                            onOpenAddons: root.navigateTo("Addons", {})
                            onOpenContinuityRequested: root.openContinuitySheet()
                            onOpenKeyboardShortcuts: root.openShortcutsDialog()
                            onOpenEqualizer: root.openEqualizerDialog()
                            onOpenPairingWizard: root.openPairingWizard()
                            onOpenRecoveryDialog: root.openRecoveryDialog()
                            onOpenDiagnostics: root.navigateTo("Diagnostics", {})
                            onOpenDebug: {
                                debugView.selectTab("logs")
                                root.navigateTo("Debug", {})
                            }
                            onOpenMigrationWizardRequested: root.openMigrationWizard()
                        }

                        GroupsView {
                            id: groupsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Groups"
                            partyActive: root.partyActive
                            activePartyGroupId: root.partyGroupId
                            onOpenSettings: root.navigateTo("Settings", {})
                            onJoinPartyRequested: function(groupId) { root.joinGroupParty(groupId) }
                        }

                        PartyView {
                            id: partyView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Party"
                            partyActive: root.partyActive
                            partyState: root.partyState
                            partyReactions: root.partyReactions
                            partyNotice: root.partyNotice
                            partyError: root.partyError
                            joinedGroups: root.partyJoinedGroups
                            compactLayout: root.compactLayout
                            onJoinGroupPartyRequested: function(groupId) { root.joinGroupParty(groupId) }
                            onLeavePartyRequested: root.leaveParty()
                            onPlayRequested: root.partyPlay()
                            onPauseRequested: root.partyPause()
                            onSeekRequested: function(posMs) { root.partySeekToMs(posMs) }
                            onNextRequested: root.partyNext()
                            onSetTrackRequested: function(track) { root.partySetTrack(track) }
                            onAddTrackToQueueRequested: function(track) { root.partyAddToQueue(track) }
                            onRemoveQueueItemRequested: function(idx) { root.partyRemoveQueueItem(idx) }
                            onReorderQueueItemRequested: function(fromIdx, toIdx) { root.partyReorderQueueItem(fromIdx, toIdx) }
                            onSendReactionRequested: function(emoji, text) { root.partySendReaction(emoji, text) }
                            onTransferHostRequested: function(peerId) { root.partyTransferHost(peerId) }
                            onOpenGroupsRequested: root.navigateTo("Groups", {})
                            onClearNoticeRequested: {
                                root.partyNotice = ""
                                root.partyError = ""
                            }
                        }

                        ChannelsView {
                            id: channelsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Channels"
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onOpenSettings: root.navigateTo("Settings", {})
                            onOpenGroups: root.navigateTo("Groups", {})
                        }
                    }
                }
            }

            // Right Context Drawer (Desktop: Queue / Synced Lyrics / Sources)
            Rectangle {
                id: rightDrawer
                objectName: "rightDrawer"
                readonly property string focusRegionId: "drawer"
                visible: root.rightDrawerOpen && !root.compactLayout
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.preferredWidth: root.effectiveDrawerWidth
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceMd

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs

                        Repeater {
                            model: ["Queue", "Lyrics", "Sources"]

                            delegate: Button {
                                id: tabBtn
                                required property string modelData
                                readonly property bool isSelected: root.activeDrawerTab === modelData

                                objectName: "drawerTab_" + modelData
                                Layout.fillWidth: true
                                implicitHeight: 32
                                text: modelData
                                Accessible.name: qsTr("Show %1 drawer").arg(modelData)
                                Accessible.checkable: true
                                Accessible.checked: tabBtn.isSelected
                                onClicked: root.activeDrawerTab = modelData

                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: tabBtn.isSelected ? Theme.bgHover : "transparent"
                                }
                                contentItem: Label {
                                    text: tabBtn.text
                                    color: tabBtn.isSelected ? Theme.textPrimary : Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: tabBtn.isSelected
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        height: 1
                        color: Theme.borderSubtle
                    }

                    Item {
                        Layout.fillWidth: true
                        Layout.fillHeight: true

                        QueuePanel {
                            id: queuePanel
                            objectName: "queuePanel"
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Queue"
                            pinnedTrackKeys: root.pinnedTrackKeys
                            partyActive: root.partyActive
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                        }

                        LyricsPanel {
                            id: lyricsPanel
                            objectName: "lyricsPanel"
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Lyrics"
                            onFullscreenRequested: root.openFullscreenLyrics()
                        }

                        SourcesPanel {
                            id: sourcesPanel
                            objectName: "sourcesPanel"
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Sources"
                            albumWarmup: root.currentRoute.view === "Album" ? albumView.albumWarmup : ({})
                            onOpenAddons: root.navigateTo("Addons", {})
                            onPinSourceRequested: function(track, candidateId) {
                                root.pinOfflineFromSource(track, candidateId)
                            }
                        }
                    }
                }
            }
        }

        // Global Listening Party Banner (visible across all views except PartyView)
        PartyBanner {
            id: partyBanner
            visible: root.partyActive && root.currentRoute.view !== "Party"
            Layout.fillWidth: true
            partyActive: root.partyActive
            groupName: root.partyGroupName
            listenerCount: root.partyListenerCount
            isLocalHost: root.partyIsHost
            hostDisplayName: root.partyHostDisplayName
            isPlaying: root.partyState && !!root.partyState.is_playing
            driftMs: root.hasCtrl ? audioController.partyDriftMs : 0
            resyncing: root.hasCtrl && audioController.partySyncInProgress
            compactLayout: root.compactLayout
            onOpenRoomClicked: root.navigateTo("Party", {})
            onLeaveClicked: root.leaveParty()
        }

        // Persistent Bottom PlayerBar (Compact Mini-Player sits ABOVE mobile bottom nav bar)
        ContinuityPrompt {
            id: continuityPromptBanner
            Layout.fillWidth: true
            visible: root.continuityPromptOffered()
            candidate: root.continuityPromptCandidate
            onContinueRequested: root.requestContinuityContinue(root.continuityPromptCandidate)
            onNotNowRequested: root.continuityPromptDismissed = true
            onNeverAskRequested: root.setContinuityNeverAsk(root.continuityPromptCandidate, true)
        }

        PlayerBar {
            id: playerBar
            objectName: "playerBar"
            Layout.fillWidth: true
            Layout.preferredHeight: root.compactLayout ? Theme.miniPlayerHeight : Theme.playerBarHeight
            compactLayout: root.compactLayout
            rightDrawerOpen: root.rightDrawerOpen
            activeDrawerTab: root.activeDrawerTab
            likedKeys: root.likedKeys
            offlineModeActive: root.offlineModeForced || root.networkConnectionType === "offline"
            partyActive: root.partyActive
            partyIsHost: root.partyIsHost
            partyGroupName: root.partyGroupName
            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
            onToggleDrawerTab: function(tabName) { root.toggleDrawerTab(tabName) }
            onOpenFullscreenLyricsRequested: root.openFullscreenLyrics()
            onExpandNowPlaying: root.openNowPlaying("Player")
            onOpenEqualizer: root.openEqualizerDialog()
            onOpenPartyView: root.navigateTo("Party", {})
            onPartyTogglePlayPause: root.partyTogglePlayPause()
            onPartySeekToMs: function(posMs) { root.partySeekToMs(posMs) }
            onPartyNext: root.partyNext()
            onOpenDebugTraceRequested: {
                debugView.selectTab("traces")
                root.navigateTo("Debug", {})
            }
            onOpenDownloadsRequested: root.navigateTo("Transfers", {})
            onOpenContinuityRequested: root.openContinuitySheet()
            onOpenCastRequested: root.openCastSheet()
            onOpenLocalFilesRequested: function(track) { root.openLocalFiles(track) }
            remoteControlled: root.remoteControlled
            remoteControllerLabel: root.remoteControllerLabel
        }

        // Mobile Bottom Navigation Bar (Compact / Narrow Viewports < 720px)
        Rectangle {
            id: mobileBottomNav
            visible: root.compactLayout
            Layout.fillWidth: true
            Layout.preferredHeight: Theme.bottomNavHeight
            color: Theme.bgCanvas
            border.color: Theme.borderSubtle
            border.width: 1

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: Theme.spaceXs
                anchors.rightMargin: Theme.spaceXs
                spacing: 2

                Repeater {
                    model: [
                        { id: "Home", glyph: "⌂", label: qsTr("Home") },
                        { id: "Search", glyph: "⌕", label: qsTr("Search") },
                        { id: "Library", glyph: "♪", label: qsTr("Library") },
                        { id: "Groups", glyph: "◎", label: qsTr("Groups") },
                        { id: "Channels", glyph: "◈", label: qsTr("Channels") }
                    ]

                    delegate: Button {
                        id: mobileNavBtn
                        objectName: "mobileNav_" + modelData.id
                        required property var modelData
                        readonly property bool isActive: root.activeSection === modelData.id
                        Accessible.name: modelData.label
                        HoverToolTip { text: qsTr("Open %1").arg(modelData.label) }

                        Layout.fillWidth: true
                        Layout.minimumHeight: Theme.touchTargetMin
                        Layout.fillHeight: true
                        onClicked: root.navigateTo(modelData.id, {})

                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: mobileNavBtn.isActive ? Theme.bgSurface : "transparent"
                        }

                        contentItem: ColumnLayout {
                            spacing: 2

                            Label {
                                Layout.fillWidth: true
                                text: mobileNavBtn.modelData.glyph
                                color: mobileNavBtn.isActive ? Theme.accent : Theme.textSecondary
                                font.pixelSize: Theme.fontMd
                                font.bold: mobileNavBtn.isActive
                                horizontalAlignment: Text.AlignHCenter
                            }

                            Label {
                                Layout.fillWidth: true
                                text: mobileNavBtn.modelData.label
                                color: mobileNavBtn.isActive ? Theme.accent : Theme.textSecondary
                                font.pixelSize: 10
                                font.bold: mobileNavBtn.isActive
                                horizontalAlignment: Text.AlignHCenter
                                elide: Text.ElideRight
                            }
                        }
                    }
                }
            }
        }
    }

    Connections {
        target: root.hasDesktopIntegration ? desktopIntegration : null

        function onShowMainWindowRequested() {
            root.showMainWindowFromTray()
        }

        function onToggleMiniPlayerRequested() {
            root.toggleMiniPlayerFromTray()
        }

        function onQuitRequested() {
            root.requestDesktopQuit()
        }
    }

    Connections {
        target: root.hasCtrl ? audioController : null

        function onPlaybackStateChanged() {
            if (audioController.playing) {
                playbackErrorNotifyTimer.stop()
            }
        }

        function onErrorStringChanged() {
            if (audioController.errorString.length > 0 && !audioController.playing) {
                playbackErrorNotifyTimer.restart()
            }
        }
    }

    Timer {
        id: playbackErrorNotifyTimer
        interval: 3000
        repeat: false
        onTriggered: {
            if (root.hasCtrl && !audioController.playing
                    && audioController.errorString.length > 0
                    && root.hasDesktopIntegration) {
                desktopIntegration.notifyPlaybackError()
            }
        }
    }

    Timer {
        id: updateCheckTimer
        interval: 15000
        repeat: false
        onTriggered: {
            if (root.hasDesktopIntegration && root.desktopUpdateCheckEnabled) {
                desktopIntegration.checkForUpdates(false)
            }
        }
    }

    // UI Milestone 81: independent fullscreen karaoke window. It shares the one
    // AudioController and never fetches lyrics by itself.
    FullscreenLyrics {
        id: fullscreenLyrics
        targetScreen: root.screen
        offline: root.offlineModeForced || root.networkConnectionType === "offline"
        reduceMotion: root.platformReduceMotion
        highContrast: root.platformHighContrast
        onClosed: {
            if (root.visible) {
                root.raise()
                root.requestActivate()
                playerBar.focusLyricsEntry()
            }
        }
        onOpenSettingsRequested: {
            fullscreenLyrics.requestClose()
            root.navigateTo("Settings", {})
        }
    }

    Window {
        id: miniPlayerWindow
        objectName: "miniPlayerWindow"
        width: 380
        height: 132
        visible: false
        color: "transparent"
        title: qsTr("PeerPolis Music mini player")
        flags: Qt.Tool | Qt.FramelessWindowHint

        MiniPlayer {
            anchors.fill: parent
            onCloseRequested: miniPlayerWindow.visible = false
            onOpenMainRequested: root.showMainWindowFromTray()
        }

        Shortcut {
            objectName: "shortcut_quitApp"
            sequences: Shortcuts.sequences("quitApp")
            enabled: Shortcuts.isEnabled("quitApp", root.shortcutContext)
            onActivated: root.requestDesktopQuit()
        }
    }

    DesktopQuitDialog {
        id: quitDialog
        playing: root.hasCtrl && audioController.playing
        activeDownloads: root.hasCtrl ? audioController.activeDownloadsCount : 0
        onConfirmed: Qt.quit()
    }

    ToastHost {
        id: toastHost
    }

    RatingDialog {
        id: ratingDialog
    }

    FocusIndicator {
        id: focusIndicator
        shouldShow: function(item) { return root.shouldShowFocusIndicator(item) }
    }
}
