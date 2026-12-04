import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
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
    readonly property bool textInputFocused: {
        var item = root.activeFocusItem
        if (!item) return false
        return (typeof item.cursorPosition === "number") && (item.readOnly !== true)
    }
    readonly property bool nowPlayingOpen: nowPlayingSheet.opened
    readonly property bool shortcutsDialogOpen: shortcutsDialog.opened
    readonly property bool equalizerDialogOpen: equalizerDialog.opened
    readonly property bool pairingWizardOpen: pairingWizard.opened
    readonly property bool recoveryDialogOpen: recoveryDialog.opened

    property bool sidebarCollapsed: false
    property bool rightDrawerOpen: true
    property string activeDrawerTab: "Queue"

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
    property var pinnedScopes: ({})
    property var pinnedScopeTracks: ({})
    property var offlineStats: null
    property var offlineStarting: ({})
    property var offlinePinRequests: ({})
    readonly property var offlineScopes: hasBridge ? coreBridge.offlineScopes : ({})
    property string reqOfflineListId: ""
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
        if (currentRoute.view === "Artist" || currentRoute.view === "Album") {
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

    function refreshSharedLibraryState() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqLikedKeysId = coreBridge.callAsyncParams("library.liked.list", { limit: 1 })
        reqPlaylistsListId = coreBridge.callAsyncParams("library.playlists.list", {})
        refreshOfflineAndNetworkState()
    }

    function refreshOfflineAndNetworkState() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqOfflineListId = coreBridge.callAsyncParams("offline.list", {})
        reqNetStateId = coreBridge.callAsyncParams("network.state.get", {})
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
        var starting = Object.assign({}, root.offlineStarting)
        starting[key] = { scope_state: "starting", total_tracks: list.length, tracks: [] }
        root.offlineStarting = starting
        ToastService.show(qsTr("Download started."), "info", "offline-start:" + key)
        var requestId = coreBridge.callAsyncParams("offline.pin", {
            scope_type: scopeType,
            scope_id: scopeId,
            tracks: list
        })
        var requests = Object.assign({}, root.offlinePinRequests)
        requests[requestId] = { action: "pin", scopeKey: key }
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

    function offlineProgressFor(scopeKey) {
        if (root.offlineStarting[scopeKey] !== undefined) return root.offlineStarting[scopeKey]
        if (root.offlineScopes[scopeKey] !== undefined) return root.offlineScopes[scopeKey]
        return null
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

    function openSourcesForTrack(track) {
        activeDrawerTab = "Sources"
        if (compactLayout) {
            nowPlayingSheet.openTab("Sources")
        } else {
            rightDrawerOpen = true
        }
        if (hasCtrl && track) {
            audioController.resolveSourcesForTrack(track, false)
        }
    }

    function focusSearchBar() {
        if (nowPlayingSheet.opened) {
            nowPlayingSheet.close()
        }
        topBar.focusSearch()
    }

    function toggleDrawerTab(tabName) {
        if (compactLayout) {
            if (nowPlayingSheet.opened && nowPlayingSheet.activeTab === tabName) {
                nowPlayingSheet.close()
            } else {
                activeDrawerTab = tabName
                nowPlayingSheet.openTab(tabName)
            }
            return
        }
        if (rightDrawerOpen && activeDrawerTab === tabName) {
            rightDrawerOpen = false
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

    function adjustVolume(delta) {
        if (!hasCtrl) return
        if (delta > 0 && audioController.muted) {
            audioController.setMuted(false)
        }
        audioController.setVolume(audioController.volume + delta)
    }

    function handleEscape() {
        if (pairingWizard.opened) {
            pairingWizard.close()
            return
        }
        if (recoveryDialog.opened) {
            recoveryDialog.close()
            return
        }
        if (equalizerDialog.opened) {
            equalizerDialog.close()
            return
        }
        if (shortcutsDialog.opened) {
            shortcutsDialog.close()
            return
        }
        if (addToPlaylistDialog.opened) {
            addToPlaylistDialog.close()
            return
        }
        if (nowPlayingSheet.opened) {
            nowPlayingSheet.close()
            return
        }
        if (textInputFocused) {
            root.contentItem.forceActiveFocus()
            return
        }
        if (rightDrawerOpen && !compactLayout) {
            rightDrawerOpen = false
        }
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
            accent_hex: accent
        }
    }

    function applyRoute(route) {
        var prev = currentRoute
        if (prev && prev.view === "Album" && (route.view !== "Album" || route.id !== prev.id)) {
            albumView.leaveView()
        }
        currentRoute = route
        if (route.view === "Search") {
            topBar.setSearchQuerySilently(route.query ? route.query : "")
            searchView.runSearch(route.query ? route.query : "")
        } else if (route.view === "Artist") {
            artistView.loadArtist(route.id ? route.id : "", route.hint ? route.hint : null)
        } else if (route.view === "Album") {
            albumView.loadAlbum(route.id ? route.id : "", route.hint ? route.hint : null)
        } else if (route.view === "Library") {
            libraryView.refreshAll()
        } else if (route.view === "Stats") {
            statsView.loadStats(statsView.selectedPeriod)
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
            settingsView.loadAll()
        } else if (route.view === "Home") {
            homeView.refresh()
        }
    }

    function navigateTo(viewName, params) {
        var nextRoute = {
            view: viewName,
            id: params && params.id ? params.id : "",
            query: params && params.query ? params.query : "",
            hint: sanitizeHint(params ? params.hint : null)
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

    // -----------------------------------------------------------------------
    // Centralized Focus-Safe Keyboard Shortcuts
    // -----------------------------------------------------------------------
    Shortcut {
        sequence: Shortcuts.sequence("playPause")
        enabled: !root.textInputFocused && !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: {
            if (root.partyActive) root.partyTogglePlayPause()
            else if (root.hasCtrl) audioController.togglePlayPause()
        }
    }

    Shortcut {
        sequence: Shortcuts.sequence("focusSearch")
        enabled: !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        sequence: Shortcuts.sequence("focusSearchSlash")
        enabled: !root.textInputFocused && !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        sequence: Shortcuts.sequence("historyBack")
        enabled: !shortcutsDialog.opened && !addToPlaylistDialog.opened
        onActivated: root.goBack()
    }

    Shortcut {
        sequence: Shortcuts.sequence("historyForward")
        enabled: !shortcutsDialog.opened && !addToPlaylistDialog.opened
        onActivated: root.goForward()
    }

    Shortcut {
        sequence: Shortcuts.sequence("prevTrack")
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.previous()
    }

    Shortcut {
        sequence: Shortcuts.sequence("nextTrack")
        enabled: !root.textInputFocused
        onActivated: {
            if (root.partyActive) root.partyNext()
            else if (root.hasCtrl) audioController.next()
        }
    }

    Shortcut {
        sequence: Shortcuts.sequence("seekBack")
        enabled: !root.textInputFocused
        onActivated: {
            if (root.partyActive) root.partySeekRelativeMs(-10000)
            else if (root.hasCtrl) audioController.seekRelativeMs(-10000)
        }
    }

    Shortcut {
        sequence: Shortcuts.sequence("seekForward")
        enabled: !root.textInputFocused
        onActivated: {
            if (root.partyActive) root.partySeekRelativeMs(10000)
            else if (root.hasCtrl) audioController.seekRelativeMs(10000)
        }
    }

    Shortcut {
        sequence: Shortcuts.sequence("volumeUp")
        onActivated: root.adjustVolume(0.05)
    }

    Shortcut {
        sequence: Shortcuts.sequence("volumeDown")
        onActivated: root.adjustVolume(-0.05)
    }

    Shortcut {
        sequence: Shortcuts.sequence("mute")
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.toggleMute()
    }

    Shortcut {
        sequence: Shortcuts.sequence("toggleLyrics")
        onActivated: root.toggleDrawerTab("Lyrics")
    }

    Shortcut {
        sequences: Shortcuts.sequences("toggleQueue")
        onActivated: root.toggleDrawerTab("Queue")
    }

    Shortcut {
        sequences: Shortcuts.sequences("showShortcuts")
        enabled: !root.textInputFocused
        onActivated: {
            if (shortcutsDialog.opened) {
                shortcutsDialog.close()
            } else {
                shortcutsDialog.open()
            }
        }
    }

    Shortcut {
        sequence: Shortcuts.sequence("escape")
        onActivated: root.handleEscape()
    }

    Connections {
        target: root.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "offline.pin" || method === "offline.unpin" || method === "offline.cancel") {
                var req = root.offlinePinRequests[requestId]
                if (req) {
                    var requests = Object.assign({}, root.offlinePinRequests)
                    delete requests[requestId]
                    root.offlinePinRequests = requests
                    var starting = Object.assign({}, root.offlineStarting)
                    if (req.action === "pin") {
                        delete starting[req.scopeKey]
                    }
                    if (!ok) {
                        starting[req.scopeKey] = {
                            scope_state: "error", progress_text: "", error_text: error || qsTr("Download failed."),
                            tracks: []
                        }
                        ToastService.show(error || qsTr("Download failed."), "error")
                    } else if (data && data.canceled) {
                        ToastService.show(data.message || qsTr("Download canceled."), "info")
                    } else if (data && data.already_running) {
                        // no-op
                    } else if (req.action === "pin") {
                        ToastService.show(data && data.message ? data.message : qsTr("Download complete."), "success")
                    } else if (req.action === "unpin") {
                        ToastService.show(qsTr("Removed offline copy."), "success")
                    } else if (req.action === "cancel") {
                        ToastService.show(data && data.message ? data.message : qsTr("Download canceled."), "info")
                    }
                    root.offlineStarting = starting
                    root.refreshOfflineAndNetworkState()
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
            } else if (requestId === root.reqOfflineListId && method === "offline.list") {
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
                if (root.hasCtrl && data && data.tracks && data.tracks.length > 0) {
                    audioController.startRadioQueue(
                        data.seed || ({}),
                        data.seed_label || qsTr("Auto-Radio"),
                        data.tracks,
                        data.session_id || ""
                    )
                }
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "library.updated") {
                root.refreshSharedLibraryState()
            } else if (eventType === "offline.progress") {
                // CoreBridge owns the per-scope progress snapshot; no list refresh per byte event.
            } else if (eventType === "offline.updated") {
                root.refreshOfflineAndNetworkState()
            } else if (eventType === "network.state.updated" || eventType === "settings.updated") {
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
            } else if (eventType === "daemon.status") {
                if (root.hasBridge && coreBridge.daemonConnected) {
                    homeView.refreshChannelReleases()
                    root.refreshPartyStatus()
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
        parent: Overlay.overlay
    }

    // 10-Band Graphic Equalizer Modal (UI Milestone 6)
    EqualizerDialog {
        id: equalizerDialog
        parent: Overlay.overlay
    }

    // Multi-Device Pairing & Linked Devices Modal (UI Milestone 8)
    PairingWizard {
        id: pairingWizard
        parent: Overlay.overlay
    }

    // Identity Backup & Recovery Modal (UI Milestone 8)
    RecoveryDialog {
        id: recoveryDialog
        parent: Overlay.overlay
    }

    // Mobile Full-Screen Now Playing Sheet
    NowPlayingSheet {
        id: nowPlayingSheet
        parent: Overlay.overlay
        accentHex: root.ambientAccentHex
        likedKeys: root.likedKeys
        onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
        onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
        onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
        onOpenAddons: root.navigateTo("Addons", {})
    }

    // Shared Add-to-Playlist Dialog
    Dialog {
        id: addToPlaylistDialog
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
                    Layout.fillWidth: true
                    implicitHeight: Theme.touchTargetMin
                    text: modelData.name + " (" + (modelData.track_count ? modelData.track_count : 0) + ")"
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
                Layout.preferredWidth: root.sidebarCollapsed
                    ? Theme.sidebarCollapsedWidth
                    : Theme.sidebarExpandedWidth
                collapsed: root.sidebarCollapsed
                activeSection: root.activeSection
                coreConnected: root.hasBridge ? coreBridge.coreConnected : false
                daemonConnected: root.hasBridge ? coreBridge.daemonConnected : false
                daemonState: root.hasBridge ? coreBridge.daemonState : "disconnected"
                partyActive: root.partyActive
                debugMode: root.hasBridge ? coreBridge.debugMode : false
                onSectionSelected: function(sectionId) {
                    root.navigateTo(sectionId, {})
                }
                onToggleCollapsed: root.sidebarCollapsed = !root.sidebarCollapsed
            }

            // Center Column: TopBar + Main Views
            Rectangle {
                Layout.fillWidth: true
                Layout.fillHeight: true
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
                                root.currentRoute = { view: "Search", id: "", query: q }
                                searchView.runSearch(q)
                            } else if (q.length > 0) {
                                root.navigateTo("Search", { query: q })
                            }
                        }
                    }

                    // Active View Container
                    Item {
                        Layout.fillWidth: true
                        Layout.fillHeight: true

                        HomeView {
                            id: homeView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Home"
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenSearch: root.navigateTo("Search", {})
                            onOpenSettings: root.navigateTo("Settings", {})
                            onOpenChannels: root.navigateTo("Channels", {})
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                        }

                        SearchView {
                            id: searchView
                            objectName: "searchView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Search"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                            onStartRadioFromArtist: function(mbid, name) { root.startRadioFromArtist(mbid, name) }
                            onPlayAlbumRequested: function(mbid, shuffle) { root.playAlbumById(mbid, shuffle) }
                        }

                        ArtistView {
                            id: artistView
                            objectName: "artistView"
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Artist"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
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
                            pinnedScopes: root.pinnedScopes
                            pinnedScopeTracks: root.pinnedScopeTracks
                            offlineScopes: root.offlineScopes
                            offlineStarting: root.offlineStarting
                            partyModeActive: root.partyActive
                            partyIsHost: root.partyIsHost
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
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
                            onStartRadioFromArtistRequested: function(mbid, name) { root.startRadioFromArtist(mbid, name) }
                            onPlayNextListRequested: function(tracks) { if (root.hasCtrl) audioController.playNextList(tracks) }
                            onAddAllToQueueRequested: function(tracks) { if (root.hasCtrl) audioController.addToQueueList(tracks) }
                            onAddToPartyQueueRequested: function(track) { root.partyAddToQueue(track) }
                            onPlayInPartyRequested: function(track) { root.partySetTrack(track) }
                        }

                        LibraryView {
                            id: libraryView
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
                        }

                        StatsView {
                            id: statsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Stats"
                            onOpenArtist: function(mbid, hint) { root.navigateTo("Artist", { id: mbid, hint: hint }) }
                            onOpenAlbum: function(mbid, hint) { root.navigateTo("Album", { id: mbid, hint: hint }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                        }

                        AddonsView {
                            id: addonsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Addons"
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
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Settings"
                            onOpenAddons: root.navigateTo("Addons", {})
                            onOpenKeyboardShortcuts: root.openShortcutsDialog()
                            onOpenEqualizer: root.openEqualizerDialog()
                            onOpenPairingWizard: root.openPairingWizard()
                            onOpenRecoveryDialog: root.openRecoveryDialog()
                            onOpenDiagnostics: root.navigateTo("Diagnostics", {})
                            onOpenDebug: {
                                debugView.selectTab("logs")
                                root.navigateTo("Debug", {})
                            }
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
                visible: root.rightDrawerOpen && !root.compactLayout
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.preferredWidth: Theme.drawerWidth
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

                                Layout.fillWidth: true
                                implicitHeight: 32
                                text: modelData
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
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Queue"
                            pinnedTrackKeys: root.pinnedTrackKeys
                            partyActive: root.partyActive
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                        }

                        LyricsPanel {
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Lyrics"
                        }

                        SourcesPanel {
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
        PlayerBar {
            id: playerBar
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
                        required property var modelData
                        readonly property bool isActive: root.activeSection === modelData.id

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

    ToastHost {
        id: toastHost
    }
}
