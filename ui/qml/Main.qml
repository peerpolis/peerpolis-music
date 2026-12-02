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
    property var offlineStats: null
    property string reqOfflineListId: ""
    property string reqNetStateId: ""
    property string reqRadioStartId: ""

    // Navigation history stack
    property var backStack: []
    property var forwardStack: []
    property var currentRoute: ({ view: "Home", id: "", query: "" })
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

    function pinOffline(scopeType, scopeId, tracks) {
        if (!hasBridge || !coreBridge.coreConnected) return
        coreBridge.callAsyncParams("offline.pin", {
            scope_type: scopeType,
            scope_id: scopeId,
            tracks: tracks || []
        })
    }

    function unpinOffline(scopeType, scopeId, trackKey) {
        if (!hasBridge || !coreBridge.coreConnected) return
        var params = { scope_type: scopeType, scope_id: scopeId }
        if (trackKey && trackKey.length > 0) {
            params.track_key = trackKey
        }
        coreBridge.callAsyncParams("offline.unpin", params)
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

    function applyRoute(route) {
        currentRoute = route
        if (route.view === "Search") {
            topBar.setSearchQuerySilently(route.query ? route.query : "")
            searchView.runSearch(route.query ? route.query : "")
        } else if (route.view === "Artist") {
            artistView.loadArtist(route.id ? route.id : "")
        } else if (route.view === "Album") {
            albumView.loadAlbum(route.id ? route.id : "")
        } else if (route.view === "Library") {
            libraryView.refreshAll()
        } else if (route.view === "Stats") {
            statsView.loadStats(statsView.selectedPeriod)
        } else if (route.view === "Groups") {
            groupsView.loadAll()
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
            query: params && params.query ? params.query : ""
        }
        if (currentRoute.view === nextRoute.view &&
            currentRoute.id === nextRoute.id &&
            currentRoute.query === nextRoute.query) {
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

    Component.onCompleted: refreshSharedLibraryState()

    // -----------------------------------------------------------------------
    // Centralized Focus-Safe Keyboard Shortcuts
    // -----------------------------------------------------------------------
    Shortcut {
        sequence: "Space"
        enabled: !root.textInputFocused && !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: if (root.hasCtrl) audioController.togglePlayPause()
    }

    Shortcut {
        sequence: "Ctrl+K"
        enabled: !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        sequence: "/"
        enabled: !root.textInputFocused && !shortcutsDialog.opened && !equalizerDialog.opened && !addToPlaylistDialog.opened && !pairingWizard.opened && !recoveryDialog.opened
        onActivated: root.focusSearchBar()
    }

    Shortcut {
        sequence: "Alt+Left"
        enabled: !shortcutsDialog.opened && !addToPlaylistDialog.opened
        onActivated: root.goBack()
    }

    Shortcut {
        sequence: "Alt+Right"
        enabled: !shortcutsDialog.opened && !addToPlaylistDialog.opened
        onActivated: root.goForward()
    }

    Shortcut {
        sequence: "Ctrl+Left"
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.previous()
    }

    Shortcut {
        sequence: "Ctrl+Right"
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.next()
    }

    Shortcut {
        sequence: "Shift+Left"
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.seekRelativeMs(-10000)
    }

    Shortcut {
        sequence: "Shift+Right"
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.seekRelativeMs(10000)
    }

    Shortcut {
        sequence: "Ctrl+Up"
        onActivated: root.adjustVolume(0.05)
    }

    Shortcut {
        sequence: "Ctrl+Down"
        onActivated: root.adjustVolume(-0.05)
    }

    Shortcut {
        sequence: "M"
        enabled: !root.textInputFocused
        onActivated: if (root.hasCtrl) audioController.toggleMute()
    }

    Shortcut {
        sequence: "Ctrl+L"
        onActivated: root.toggleDrawerTab("Lyrics")
    }

    Shortcut {
        sequences: ["Ctrl+Q", "Ctrl+Shift+Q"]
        onActivated: root.toggleDrawerTab("Queue")
    }

    Shortcut {
        sequences: ["?", "Shift+/"]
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
        sequence: "Escape"
        onActivated: root.handleEscape()
    }

    Connections {
        target: root.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (!ok) return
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
            } else if (eventType === "offline.updated" || eventType === "offline.progress") {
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
            } else if (eventType === "daemon.status") {
                if (root.hasBridge && coreBridge.daemonConnected) {
                    homeView.refreshChannelReleases()
                    if (root.currentRoute.view === "Groups") groupsView.loadAll()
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
        onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
        onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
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
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenSearch: root.navigateTo("Search", {})
                            onOpenSettings: root.navigateTo("Settings", {})
                            onOpenChannels: root.navigateTo("Channels", {})
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                        }

                        SearchView {
                            id: searchView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Search"
                            likedKeys: root.likedKeys
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                        }

                        ArtistView {
                            id: artistView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Artist"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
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
                        }

                        AlbumView {
                            id: albumView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Album"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            pinnedScopes: root.pinnedScopes
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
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
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Library"
                            likedKeys: root.likedKeys
                            pinnedTrackKeys: root.pinnedTrackKeys
                            pinnedScopes: root.pinnedScopes
                            offlineStats: root.offlineStats
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                            onPinOfflineRequested: function(st, sid, trs) { root.pinOffline(st, sid, trs) }
                            onUnpinOfflineRequested: function(st, sid, tk) { root.unpinOffline(st, sid, tk) }
                            onStartRadioFromTrack: function(track) { root.startRadioFromTrack(track) }
                        }

                        StatsView {
                            id: statsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Stats"
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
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
                        }

                        GroupsView {
                            id: groupsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Groups"
                            onOpenSettings: root.navigateTo("Settings", {})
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
                        }

                        LyricsPanel {
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Lyrics"
                        }

                        SourcesPanel {
                            anchors.fill: parent
                            visible: root.activeDrawerTab === "Sources"
                            onOpenAddons: root.navigateTo("Addons", {})
                        }
                    }
                }
            }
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
            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
            onToggleDrawerTab: function(tabName) { root.toggleDrawerTab(tabName) }
            onExpandNowPlaying: root.openNowPlaying("Player")
            onOpenEqualizer: root.openEqualizerDialog()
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
}
