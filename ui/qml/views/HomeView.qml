import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: homeView

    property bool loading: false
    property bool offline: false
    property string errorMessage: ""
    property string pendingRequestId: ""
    property string pendingDiscoverSaveReqId: ""
    property string pendingHistoryReqId: ""
    property string pendingChannelReleasesReqId: ""
    property var warnings: []
    property string accentHex: "#1DB954"
    property string menuMbid: ""
    property string menuTitle: ""
    property string menuArtistName: ""
    property string menuArtistMbid: ""
    property string menuCoverPath: ""
    property string menuAccentHex: ""
    property string menuRecentAlbumKey: ""

    // UI M42: configurable Home Discover shelf toggles & filters
    property bool freshReleasesEnabled: false
    property bool popularAllTimeEnabled: true
    property bool popularMonthEnabled: true
    property bool popularByGenreEnabled: true
    property string selectedGenre: "rock"
    property bool popularByDecadeEnabled: true
    property int selectedDecade: 1990

    readonly property var genreChoices: [
        { key: "rock", label: qsTr("Rock") },
        { key: "electronic", label: qsTr("Electronic") },
        { key: "pop", label: qsTr("Pop") },
        { key: "hip hop", label: qsTr("Hip Hop") },
        { key: "jazz", label: qsTr("Jazz") },
        { key: "metal", label: qsTr("Metal") },
        { key: "indie", label: qsTr("Indie") },
        { key: "classical", label: qsTr("Classical") },
        { key: "folk", label: qsTr("Folk") },
        { key: "ambient", label: qsTr("Ambient") },
        { key: "punk", label: qsTr("Punk") },
        { key: "soul", label: qsTr("Soul") }
    ]
    readonly property var decadeChoices: [
        { key: 2020, label: qsTr("2020s") },
        { key: 2010, label: qsTr("2010s") },
        { key: 2000, label: qsTr("2000s") },
        { key: 1990, label: qsTr("1990s") },
        { key: 1980, label: qsTr("1980s") },
        { key: 1970, label: qsTr("1970s") },
        { key: 1960, label: qsTr("1960s") },
        { key: 1950, label: qsTr("1950s") }
    ]

    signal openAlbum(string mbid, var hint)
    signal openArtist(string mbid, var hint)
    signal openSearch()
    signal openSettings()
    signal openChannels()
    signal playTrack(var track)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal playAlbumRequested(string mbid, bool shuffle)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal openAlbumSearchRequested(string query)

    contentWidth: availableWidth
    clip: true

    JsonListModel {
        id: shelvesModel
    }

    JsonListModel {
        id: recentHistoryModel
    }

    JsonListModel {
        id: channelReleasesModel
    }

    function openRecentAlbumMenu(anchor, x, y, mbid, title, artistName, artistMbid, coverPath, accentHex, albumKey) {
        homeView.menuMbid = String(mbid || "")
        homeView.menuTitle = String(title || "")
        homeView.menuArtistName = String(artistName || "")
        homeView.menuArtistMbid = String(artistMbid || "")
        homeView.menuCoverPath = String(coverPath || "")
        homeView.menuAccentHex = String(accentHex || "")
        homeView.menuRecentAlbumKey = String(albumKey || "")
        homeRecentMenu.openFor(anchor, MenuActions.albumCard({
            mbid: homeView.menuMbid,
            title: homeView.menuTitle,
            artistName: homeView.menuArtistName,
            recentAlbumKey: String(albumKey || ""),
            loading: false
        }), x, y)
    }

    function refreshChannelReleases() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            return
        }
        pendingChannelReleasesReqId = coreBridge.callAsyncParams("channels.recentReleases", { limit: 12 })
    }

    function genreIndexFor(key) {
        var norm = String(key || "rock").toLowerCase().trim()
        for (var i = 0; i < genreChoices.length; ++i) {
            if (genreChoices[i].key === norm) return i
        }
        return 0
    }

    function decadeIndexFor(decade) {
        var val = Number(decade || 1990)
        for (var i = 0; i < decadeChoices.length; ++i) {
            if (decadeChoices[i].key === val) return i
        }
        return 3
    }

    function applyHomeConfig(cfg) {
        if (!cfg) return
        if (cfg.fresh_releases_enabled !== undefined) freshReleasesEnabled = !!cfg.fresh_releases_enabled
        if (cfg.popular_all_time_enabled !== undefined) popularAllTimeEnabled = !!cfg.popular_all_time_enabled
        if (cfg.popular_month_enabled !== undefined) popularMonthEnabled = !!cfg.popular_month_enabled
        if (cfg.popular_by_genre_enabled !== undefined) popularByGenreEnabled = !!cfg.popular_by_genre_enabled
        if (cfg.selected_genre) selectedGenre = String(cfg.selected_genre).toLowerCase()
        if (cfg.popular_by_decade_enabled !== undefined) popularByDecadeEnabled = !!cfg.popular_by_decade_enabled
        if (cfg.selected_decade !== undefined && Number(cfg.selected_decade) > 0) selectedDecade = Number(cfg.selected_decade)
    }

    function saveHomeDiscoverPreferences() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        pendingDiscoverSaveReqId = coreBridge.callAsyncParams("settings.update", {
            home_discover: {
                fresh_releases_enabled: freshReleasesEnabled,
                popular_all_time_enabled: popularAllTimeEnabled,
                popular_month_enabled: popularMonthEnabled,
                popular_by_genre_enabled: popularByGenreEnabled,
                selected_genre: selectedGenre,
                popular_by_decade_enabled: popularByDecadeEnabled,
                selected_decade: selectedDecade
            }
        })
    }

    property var recentUndoAlbum: null
    property string recentRemoveReqId: ""
    property string recentRestoreReqId: ""

    function removeRecentAlbum(albumKey, title) {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        if (String(albumKey || "").length === 0) return
        recentUndoAlbum = { album_key: String(albumKey), title: String(title || "") }
        recentRemoveReqId = coreBridge.callAsyncParams("library.recentlyPlayed.remove", { album_key: String(albumKey) })
    }

    function undoRemoveRecentAlbum() {
        if (!recentUndoAlbum || typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        recentRestoreReqId = coreBridge.callAsyncParams("library.recentlyPlayed.restore", { album_key: recentUndoAlbum.album_key })
    }

    function resetDiscoverGenre() {
        selectedGenre = "rock"
        saveHomeDiscoverPreferences()
    }

    function resetDiscoverDecade() {
        selectedDecade = 1990
        saveHomeDiscoverPreferences()
    }

    function toggleShelfPref(key) {
        if (key === "fresh") freshReleasesEnabled = !freshReleasesEnabled
        else if (key === "all_time") popularAllTimeEnabled = !popularAllTimeEnabled
        else if (key === "month") popularMonthEnabled = !popularMonthEnabled
        else if (key === "genre") popularByGenreEnabled = !popularByGenreEnabled
        else if (key === "decade") popularByDecadeEnabled = !popularByDecadeEnabled
        saveHomeDiscoverPreferences()
    }

    function refreshHomeOnly() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            return
        }
        loading = true
        errorMessage = ""
        pendingRequestId = coreBridge.callAsyncParams("catalog.home", {
            genre: selectedGenre,
            decade: selectedDecade
        })
    }

    function refresh() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            return
        }
        refreshHomeOnly()
        pendingHistoryReqId = coreBridge.callAsyncParams("library.history.recentAlbums", { limit: 12 })
        pendingChannelReleasesReqId = coreBridge.callAsyncParams("channels.recentReleases", { limit: 12 })
    }

    Component.onCompleted: refresh()

    Connections {
        target: typeof coreBridge !== "undefined" ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === homeView.recentRemoveReqId && method === "library.recentlyPlayed.remove") {
                homeView.recentRemoveReqId = ""
                if (ok) {
                    ToastService.show(qsTr("Removed from Recently Played"), "success", "recent-remove")
                    homeView.pendingHistoryReqId = coreBridge.callAsyncParams("library.history.recentAlbums", { limit: 12 })
                } else {
                    homeView.recentUndoAlbum = null
                    ToastService.show(error || qsTr("Could not remove that album."), "error")
                }
                return
            }
            if (requestId === homeView.recentRestoreReqId && method === "library.recentlyPlayed.restore") {
                homeView.recentRestoreReqId = ""
                if (ok) {
                    ToastService.show(qsTr("Restored to Recently Played"), "success", "recent-restore")
                    homeView.recentUndoAlbum = null
                    homeView.pendingHistoryReqId = coreBridge.callAsyncParams("library.history.recentAlbums", { limit: 12 })
                } else {
                    ToastService.show(error || qsTr("Could not restore that album."), "error")
                }
                return
            }
            if (requestId === homeView.pendingHistoryReqId && method === "library.history.recentAlbums") {
                if (ok) {
                    recentHistoryModel.setItems(data && data.albums ? data.albums : [])
                }
                return
            }
            if (requestId === homeView.pendingChannelReleasesReqId && method === "channels.recentReleases") {
                if (ok) {
                    channelReleasesModel.setItems(data && data.releases ? data.releases : [])
                }
                return
            }
            if (requestId === homeView.pendingDiscoverSaveReqId && method === "settings.update") {
                homeView.pendingDiscoverSaveReqId = ""
                if (ok) {
                    if (data && data.home_discover) homeView.applyHomeConfig(data.home_discover)
                    homeView.refreshHomeOnly()
                }
                return
            }
            if (requestId !== homeView.pendingRequestId || method !== "catalog.home") {
                return
            }
            homeView.loading = false
            if (!ok) {
                homeView.errorMessage = error
                return
            }
            homeView.errorMessage = ""
            homeView.offline = data && data.offline ? true : false
            homeView.warnings = data && data.warnings ? data.warnings : []
            if (data && data.config) homeView.applyHomeConfig(data.config)
            var shelves = data && data.shelves ? data.shelves : []
            shelvesModel.setItems(shelves)
        }
        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "library.updated" && typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected) {
                var shouldRefreshHistory = true
                if (payloadJson && String(payloadJson).trim().length > 0) {
                    try {
                        var libPayload = JSON.parse(payloadJson)
                        if (libPayload && libPayload.section && String(libPayload.section) !== "history") {
                            shouldRefreshHistory = false
                        }
                    } catch (e) {}
                }
                if (shouldRefreshHistory) {
                    homeView.pendingHistoryReqId = coreBridge.callAsyncParams("library.history.recentAlbums", { limit: 12 })
                }
            } else if (eventType === "channels.updated") {
                homeView.refreshChannelReleases()
            } else if (eventType === "settings.updated") {
                try {
                    var parsed = JSON.parse(payloadJson)
                    if (parsed && parsed.home_discover) {
                        homeView.applyHomeConfig(parsed.home_discover)
                        homeView.refreshHomeOnly()
                    }
                } catch (e) {}
            }
        }
    }

    ColumnLayout {
        width: homeView.availableWidth
        spacing: Theme.spaceLg

        // Header banner
        RowLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceMd

            ColumnLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceXs

                Label {
                    text: qsTr("Discover Music")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }

                Label {
                    text: qsTr("Open catalog powered by MusicBrainz, Cover Art Archive, ListenBrainz & LRCLIB")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                    Layout.fillWidth: true
                }
            }

            Button {
                id: refreshBtn
                objectName: "homeRefreshButton"
                text: homeView.loading ? qsTr("Refreshing...") : qsTr("Refresh")
                enabled: !homeView.loading
                onClicked: homeView.refresh()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: refreshBtn.hovered ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1
                }
                contentItem: Label {
                    text: refreshBtn.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }

        // Configurable Home Discover shelf filters (UI M42)
        Flow {
            id: homeDiscoverControls
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Repeater {
                model: [
                    { key: "all_time", label: qsTr("Popular All-Time"), active: homeView.popularAllTimeEnabled },
                    { key: "month", label: qsTr("Popular This Month"), active: homeView.popularMonthEnabled },
                    { key: "genre", label: qsTr("By Genre"), active: homeView.popularByGenreEnabled },
                    { key: "decade", label: qsTr("By Decade"), active: homeView.popularByDecadeEnabled },
                    { key: "fresh", label: qsTr("Fresh Releases"), active: homeView.freshReleasesEnabled }
                ]
                delegate: Button {
                    required property var modelData
                    objectName: "homeShelfToggle_" + modelData.key
                    text: modelData.label
                    checkable: true
                    checked: modelData.active
                    implicitHeight: 28
                    Accessible.name: qsTr("Toggle %1 shelf").arg(modelData.label)
                    onClicked: homeView.toggleShelfPref(modelData.key)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: modelData.active ? Theme.tintColor(Theme.accent, 0.22) : Theme.bgElevated
                        border.color: modelData.active ? Theme.accent : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: Label {
                        text: modelData.label
                        color: modelData.active ? Theme.accent : Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: modelData.active
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }

        }

        // Offline / warning banner
        Rectangle {
            visible: homeView.offline || homeView.errorMessage.length > 0 || homeView.warnings.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: bannerRow.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: homeView.errorMessage.length > 0 ? Theme.tintColor(Theme.statusError, 0.16) : Theme.bgElevated
            border.color: homeView.errorMessage.length > 0 ? Theme.statusError : Theme.statusWarning
            border.width: 1

            RowLayout {
                id: bannerRow
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceMd

                Label {
                    Layout.fillWidth: true
                    text: homeView.errorMessage.length > 0
                        ? homeView.errorMessage
                        : (homeView.warnings.length > 0 ? homeView.warnings[0] : qsTr("Offline mode active."))
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Button {
                    id: settingsHintBtn
                    objectName: "homeProvidersButton"
                    text: qsTr("Providers")
                    Accessible.name: qsTr("Open provider settings")
                    HoverToolTip { text: qsTr("Open provider settings") }
                    onClicked: homeView.openSettings()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: settingsHintBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: settingsHintBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        leftPadding: Theme.spaceSm
                        rightPadding: Theme.spaceSm
                    }
                }
            }
        }

        // Loading indicator
        RowLayout {
            visible: homeView.loading && shelvesModel.count === 0
            Layout.alignment: Qt.AlignHCenter
            Layout.topMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            BusyIndicator {
                running: homeView.loading
                implicitWidth: 24
                implicitHeight: 24
            }

            Label {
                text: qsTr("Loading discovery shelves...")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        // New Releases from Subscribed PeerPolis Channels
        ColumnLayout {
            visible: channelReleasesModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            RowLayout {
                Layout.fillWidth: true
                Label {
                    Layout.fillWidth: true
                    text: qsTr("New Releases from Subscribed PeerPolis Channels")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }
                Button {
                    objectName: "homeViewChannelsButton"
                    text: qsTr("View Channels")
                    onClicked: homeView.openChannels()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }
            }

            ListView {
                id: channelsCarousel
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: channelReleasesModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("New Releases from Subscribed PeerPolis Channels")

                onActiveFocusChanged: if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) { currentIndex -= 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) { currentIndex += 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0; positionViewAtIndex(0, ListView.Contain); event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1; positionViewAtIndex(currentIndex, ListView.Contain); event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) currentItem.clicked()
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    required property int index
                    required property var item
                    required title

                    objectName: "homeChannelReleaseCard"
                    Accessible.name: item && item.tracks && item.tracks.length > 0
                        ? qsTr("Channel release %1, play recent tracks").arg(title)
                        : qsTr("Channel release %1, open channels").arg(title)
                    tabFocusable: false
                    keyboardFocused: channelsCarousel.activeFocus && channelsCarousel.currentIndex === index
                    selected: channelsCarousel.currentIndex === index
                    subtitle: {
                        var ch = item && item.channel_name ? item.channel_name : qsTr("PeerPolis Channel")
                        var tc = item && item.track_count ? item.track_count : 0
                        return tc > 0 ? ch + " • " + qsTr("%1 tracks").arg(tc) : ch
                    }
                    badgeText: item && item.swarm_visibility ? item.swarm_visibility : "ISOLATED"
                    accentHex: "#A371F7"
                    HoverToolTip {
                        text: item && item.tracks && item.tracks.length > 0
                            ? qsTr("Play this channel's recent tracks")
                            : qsTr("Open channels")
                    }
                    onClicked: {
                        channelsCarousel.currentIndex = index
                        channelsCarousel.forceActiveFocus()
                        if (item && item.tracks && item.tracks.length > 0) {
                            homeView.playTrackList(item.tracks, 0, false)
                        } else {
                            homeView.openChannels()
                        }
                    }
                }
            }
        }

        // Recently Played Shelf (from local SQLite play_history — works offline too)
        ColumnLayout {
            visible: recentHistoryModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Recently Played")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            RowLayout {
                objectName: "recentlyPlayedUndoBanner"
                visible: homeView.recentUndoAlbum !== null
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Removed \"%1\" from Recently Played.").arg(homeView.recentUndoAlbum && homeView.recentUndoAlbum.title ? homeView.recentUndoAlbum.title : "")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }

                Button {
                    objectName: "recentlyPlayedUndoButton"
                    text: qsTr("Undo")
                    Accessible.name: qsTr("Undo the Recently Played removal")
                    onClicked: homeView.undoRemoveRecentAlbum()
                }
            }

            ListView {
                id: recentCarousel
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: recentHistoryModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Recently Played")

                onActiveFocusChanged: if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) { currentIndex -= 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) { currentIndex += 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0; positionViewAtIndex(0, ListView.Contain); event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1; positionViewAtIndex(currentIndex, ListView.Contain); event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) currentItem.clicked()
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    id: recentAlbumCard

                    required property int index
                    required property var item
                    required property string itemId
                    required title
                    required property string artistName
                    required property string artistMbid
                    required property string albumMbid
                    required property string coverPath
                    required property url coverUrl
                    required accentHex
                    required property string releaseDate
                    required property string releaseType

                    objectName: "homeRecentAlbumCard"
                    Accessible.name: artistName.length > 0
                        ? qsTr("Album %1 by %2, open album").arg(title).arg(artistName)
                        : qsTr("Album %1, open album").arg(title)
                    tabFocusable: false
                    keyboardFocused: recentCarousel.activeFocus && recentCarousel.currentIndex === index
                    selected: recentCarousel.currentIndex === index
                    subtitle: releaseDate.length >= 4 && artistName.length > 0
                        ? (artistName + " • " + releaseDate.slice(0, 4))
                        : artistName
                    imageSource: coverUrl
                    badgeText: item && item.swarm_visibility ? item.swarm_visibility : (releaseType.length > 0 && releaseType !== "Album" ? releaseType : "")
                    HoverToolTip { text: qsTr("Open album") }
                    onClicked: {
                        recentCarousel.currentIndex = index
                        recentCarousel.forceActiveFocus()
                        var mbid = albumMbid.length > 0 ? albumMbid : (itemId.indexOf("album:") !== 0 ? itemId : "")
                        if (mbid.length > 0) {
                            homeView.openAlbum(mbid, {
                                title: title,
                                artist_name: artistName,
                                artist_mbid: artistMbid,
                                cover_thumb_path: coverPath,
                                accent_hex: accentHex
                            })
                        } else {
                            var q = artistName.length > 0 ? (artistName + " " + title) : title
                            homeView.openAlbumSearchRequested(q)
                        }
                    }
                    onMenuRequested: function(x, y) {
                        var mbid = albumMbid.length > 0 ? albumMbid : (itemId.indexOf("album:") !== 0 ? itemId : "")
                        homeView.openRecentAlbumMenu(recentAlbumCard, x, y, mbid, title, artistName, artistMbid, coverPath, accentHex,
                                                     item && item.album_key ? String(item.album_key) : "")
                    }
                }
            }
        }

        // Discovery shelves
        Repeater {
            objectName: "homeShelvesRepeater"
            model: shelvesModel

            delegate: ColumnLayout {
                id: shelfDelegate
                required property string title
                required property string subtitle
                required property var items

                readonly property bool isGenreShelf: title.indexOf("Popular in ") === 0 && title.indexOf("Popular in the ") !== 0
                readonly property bool isDecadeShelf: title.indexOf("Popular in the ") === 0

                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceSm

                JsonListModel {
                    id: shelfItemsModel
                }

                Component.onCompleted: shelfItemsModel.setItems(shelfDelegate.items ? shelfDelegate.items : [])
                onItemsChanged: shelfItemsModel.setItems(shelfDelegate.items ? shelfDelegate.items : [])

                RowLayout {
                    visible: shelfDelegate.isGenreShelf || shelfDelegate.isDecadeShelf
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        text: shelfDelegate.isDecadeShelf ? qsTr("Popular in the") : qsTr("Popular in")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    ComboBox {
                        objectName: "homeShelfGenreCombo"
                        visible: shelfDelegate.isGenreShelf
                        implicitHeight: 30
                        model: homeView.genreChoices
                        textRole: "label"
                        currentIndex: homeView.genreIndexFor(homeView.selectedGenre)
                        Accessible.name: qsTr("Change the genre for this shelf")
                        onActivated: function(idx) {
                            if (idx < 0 || idx >= homeView.genreChoices.length) return
                            homeView.selectedGenre = homeView.genreChoices[idx].key
                            homeView.saveHomeDiscoverPreferences()
                        }
                    }

                    ComboBox {
                        objectName: "homeShelfDecadeCombo"
                        visible: shelfDelegate.isDecadeShelf
                        implicitHeight: 30
                        model: homeView.decadeChoices
                        textRole: "label"
                        currentIndex: homeView.decadeIndexFor(homeView.selectedDecade)
                        Accessible.name: qsTr("Change the decade for this shelf")
                        onActivated: function(idx) {
                            if (idx < 0 || idx >= homeView.decadeChoices.length) return
                            homeView.selectedDecade = homeView.decadeChoices[idx].key
                            homeView.saveHomeDiscoverPreferences()
                        }
                    }

                    Button {
                        objectName: "homeShelfResetGenre"
                        visible: shelfDelegate.isGenreShelf && homeView.selectedGenre !== "rock"
                        text: qsTr("Reset")
                        implicitHeight: 30
                        Accessible.name: qsTr("Reset the genre shelf filter")
                        onClicked: homeView.resetDiscoverGenre()
                    }

                    Button {
                        objectName: "homeShelfResetDecade"
                        visible: shelfDelegate.isDecadeShelf && homeView.selectedDecade !== 1990
                        text: qsTr("Reset")
                        implicitHeight: 30
                        Accessible.name: qsTr("Reset the decade shelf filter")
                        onClicked: homeView.resetDiscoverDecade()
                    }
                }

                Label {
                    visible: !shelfDelegate.isGenreShelf && !shelfDelegate.isDecadeShelf
                    text: shelfDelegate.title
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    visible: shelfDelegate.subtitle.length > 0
                    text: shelfDelegate.subtitle
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }

                ListView {
                    id: shelfCarousel
                    readonly property bool isCarousel: true
                    readonly property bool ownsFocusRing: true
                    activeFocusOnTab: count > 0
                    Layout.fillWidth: true
                    implicitHeight: Theme.mediaCardHeight + 8
                    orientation: ListView.Horizontal
                    spacing: Theme.spaceMd
                    clip: true
                    model: shelfItemsModel
                    Accessible.role: Accessible.List
                    Accessible.name: shelfDelegate.title

                    onActiveFocusChanged: if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                    Keys.onLeftPressed: function(event) {
                        if (currentIndex > 0) { currentIndex -= 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                        event.accepted = true
                    }
                    Keys.onRightPressed: function(event) {
                        if (currentIndex + 1 < count) { currentIndex += 1; positionViewAtIndex(currentIndex, ListView.Contain) }
                        event.accepted = true
                    }
                    Keys.onPressed: function(event) {
                        if (event.key === Qt.Key_Home && count > 0) {
                            currentIndex = 0; positionViewAtIndex(0, ListView.Contain); event.accepted = true
                        } else if (event.key === Qt.Key_End && count > 0) {
                            currentIndex = count - 1; positionViewAtIndex(currentIndex, ListView.Contain); event.accepted = true
                        } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                            if (currentItem) currentItem.clicked()
                            event.accepted = true
                        }
                    }

                    delegate: MediaCard {
                        required property int index
                        required property string itemId
                        required property string entityType
                        required title
                        required property var item
                        required property url coverUrl
                        required accentHex
                        required property string releaseDate

                        objectName: "homeShelfCard"
                        Accessible.name: entityType === "artist"
                            ? qsTr("Artist %1, open artist").arg(title)
                            : qsTr("Album %1, open album").arg(title)
                        tabFocusable: false
                        keyboardFocused: shelfCarousel.activeFocus && shelfCarousel.currentIndex === index
                        selected: shelfCarousel.currentIndex === index
                        subtitle: {
                            var sub = item && item.subtitle ? item.subtitle : ""
                            return releaseDate.length >= 4 && sub.length > 0
                                ? sub + " • " + releaseDate.slice(0, 4)
                                : sub
                        }
                        imageSource: coverUrl
                        circular: entityType === "artist"
                        onClicked: {
                            shelfCarousel.currentIndex = index
                            shelfCarousel.forceActiveFocus()
                            if (entityType === "artist") {
                                homeView.openArtist(itemId, null)
                            } else {
                                homeView.openAlbum(itemId, null)
                            }
                        }
                    }
                }
            }
        }

        // Empty state when no shelves are returned
        Rectangle {
            visible: !homeView.loading && shelvesModel.count === 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            implicitHeight: emptyCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: emptyCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Start Exploring the Catalog")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("All discovery shelves are currently disabled or unavailable. Enable shelves above, adjust them in Settings, or use Search to explore MusicBrainz.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    spacing: Theme.spaceSm
                    Layout.topMargin: Theme.spaceXs

                    Button {
                        id: startSearchBtn
                        objectName: "homeOpenSearchButton"
                        text: qsTr("Open Search")
                        onClicked: homeView.openSearch()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: startSearchBtn.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: startSearchBtn.text
                            color: Theme.bgCanvas
                            font.bold: true
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: openSettingsBtn
                        objectName: "homeConfigureProvidersButton"
                        text: qsTr("Configure Providers")
                        onClicked: homeView.openSettings()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openSettingsBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: openSettingsBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: homeRecentMenu
        objectName: "contextMenuHomeRecent"
        onActionTriggered: function(actionId) {
            if (actionId === "card_album_recent_remove") {
                homeView.removeRecentAlbum(homeView.menuRecentAlbumKey, homeView.menuTitle)
            } else if (actionId === "card_album_play") {
                homeView.playAlbumRequested(homeView.menuMbid, false)
            } else if (actionId === "card_album_shuffle") {
                homeView.playAlbumRequested(homeView.menuMbid, true)
            } else if (actionId === "card_album_offline") {
                homeView.pinOfflineRequested("album", homeView.menuMbid, [])
            } else if (actionId === "card_album_sources") {
                if (homeView.menuMbid.length > 0) {
                    homeView.openAlbum(homeView.menuMbid, {
                        title: homeView.menuTitle,
                        artist_name: homeView.menuArtistName,
                        artist_mbid: homeView.menuArtistMbid,
                        cover_thumb_path: homeView.menuCoverPath,
                        accent_hex: homeView.menuAccentHex,
                        open_sources: true
                    })
                }
            } else if (actionId === "card_album_go") {
                if (homeView.menuMbid.length > 0) {
                    homeView.openAlbum(homeView.menuMbid, {
                        title: homeView.menuTitle,
                        artist_name: homeView.menuArtistName,
                        artist_mbid: homeView.menuArtistMbid,
                        cover_thumb_path: homeView.menuCoverPath,
                        accent_hex: homeView.menuAccentHex
                    })
                }
            } else if (actionId === "card_album_copy_title") {
                homeRecentMenu.copyViaCore("clipboard.album", {
                    album_mbid: homeView.menuMbid,
                    title: homeView.menuTitle,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "card_album_copy_mbid") {
                homeRecentMenu.copyViaCore("clipboard.album", {
                    album_mbid: homeView.menuMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            }
        }
    }
}
