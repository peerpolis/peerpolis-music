import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ApplicationWindow {
    id: root

    width: 1280
    height: 820
    minimumWidth: 420
    minimumHeight: 560
    visible: true
    title: qsTr("PeerPolis Music")
    color: Theme.bgCanvas

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool compactLayout: width < 760
    property bool sidebarCollapsed: false
    property bool rightDrawerOpen: true
    property string activeDrawerTab: "Queue"

    // Shared reactive library state across views
    property var likedKeys: ({})
    property var playlistsList: []
    property var pendingAddTrack: null
    property string reqLikedKeysId: ""
    property string reqPlaylistsListId: ""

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
        rightDrawerOpen = true
        if (hasCtrl && track) {
            audioController.resolveSourcesForTrack(track, false)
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
        } else if (route.view === "Groups") {
            groupsView.loadAll()
        } else if (route.view === "Channels") {
            channelsView.loadAll()
        } else if (route.view === "Addons") {
            addonsView.loadAll()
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
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "library.updated") {
                root.refreshSharedLibraryState()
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
            } else if (eventType === "daemon.status") {
                if (root.hasBridge && coreBridge.daemonConnected) {
                    homeView.refreshChannelReleases()
                    if (root.currentRoute.view === "Groups") groupsView.loadAll()
                    else if (root.currentRoute.view === "Channels") channelsView.loadAll()
                    else if (root.currentRoute.view === "Library") libraryView.refreshSyncStatus()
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
            root.rightDrawerOpen = true
        }
    }

    // Shared Add-to-Playlist Dialog
    Dialog {
        id: addToPlaylistDialog
        title: qsTr("Add to Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 360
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
                    implicitHeight: 36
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
            spacing: Theme.spaceSm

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
                Layout.topMargin: Theme.spaceSm
                Layout.leftMargin: root.compactLayout ? Theme.spaceSm : 0
                Layout.rightMargin: (!root.rightDrawerOpen || root.compactLayout) ? Theme.spaceSm : 0
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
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
                        onBackClicked: root.goBack()
                        onForwardClicked: root.goForward()
                        onDrawerToggleClicked: root.rightDrawerOpen = !root.rightDrawerOpen
                        onDaemonStatusClicked: root.navigateTo("Settings", {})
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
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                        }

                        AlbumView {
                            id: albumView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Album"
                            likedKeys: root.likedKeys
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                        }

                        LibraryView {
                            id: libraryView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Library"
                            likedKeys: root.likedKeys
                            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
                            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
                            onPlayTrack: function(track) { if (root.hasCtrl) audioController.playTrack(track) }
                            onPlayTrackList: function(tracks, idx, shuf) { if (root.hasCtrl) audioController.playTrackList(tracks, idx, shuf) }
                            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
                            onPlayNextTrack: function(track) { if (root.hasCtrl) audioController.playNext(track) }
                            onAddToQueueTrack: function(track) { if (root.hasCtrl) audioController.addToQueue(track) }
                            onChooseStreamSourceRequested: function(track) { root.openSourcesForTrack(track) }
                            onAddToPlaylistRequested: function(track) { root.openAddToPlaylistDialog(track) }
                        }

                        AddonsView {
                            id: addonsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Addons"
                        }

                        SettingsView {
                            id: settingsView
                            anchors.fill: parent
                            visible: root.currentRoute.view === "Settings"
                            onOpenAddons: root.navigateTo("Addons", {})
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

            // Right Context Drawer (Queue & Synced Lyrics live in M2; Sources picker in M3)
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

        // Compact Navigation Strip (Narrow / Mobile Viewports)
        Rectangle {
            visible: root.compactLayout
            Layout.fillWidth: true
            Layout.preferredHeight: 44
            color: Theme.bgSurface
            border.color: Theme.borderSubtle
            border.width: 1

            RowLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceXs
                spacing: Theme.spaceXs

                Repeater {
                    model: [
                        { id: "Home", label: qsTr("Home") },
                        { id: "Search", label: qsTr("Search") },
                        { id: "Library", label: qsTr("Library") },
                        { id: "Groups", label: qsTr("Groups") },
                        { id: "Channels", label: qsTr("Channels") },
                        { id: "Settings", label: qsTr("Settings") }
                    ]

                    delegate: Button {
                        id: mobileNavBtn
                        required property var modelData
                        readonly property bool isActive: root.activeSection === modelData.id

                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        text: modelData.label
                        onClicked: root.navigateTo(modelData.id, {})

                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: mobileNavBtn.isActive ? Theme.bgHover : "transparent"
                        }
                        contentItem: Label {
                            text: mobileNavBtn.text
                            color: mobileNavBtn.isActive ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: mobileNavBtn.isActive
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                            elide: Text.ElideRight
                        }
                    }
                }
            }
        }

        // Persistent Bottom PlayerBar
        PlayerBar {
            id: playerBar
            Layout.fillWidth: true
            Layout.preferredHeight: Theme.playerBarHeight
            compactLayout: root.compactLayout
            rightDrawerOpen: root.rightDrawerOpen
            activeDrawerTab: root.activeDrawerTab
            likedKeys: root.likedKeys
            onOpenArtist: function(mbid) { root.navigateTo("Artist", { id: mbid }) }
            onOpenAlbum: function(mbid) { root.navigateTo("Album", { id: mbid }) }
            onToggleLikeTrack: function(track) { root.toggleLikeTrack(track) }
            onToggleDrawerTab: function(tabName) {
                if (root.rightDrawerOpen && root.activeDrawerTab === tabName) {
                    root.rightDrawerOpen = false
                } else {
                    root.activeDrawerTab = tabName
                    root.rightDrawerOpen = true
                }
            }
        }
    }
}
