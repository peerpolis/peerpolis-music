import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: searchView

    property string query: ""
    property string activeFilter: "all"
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""
    property var topResult: null
    property string accentHex: "#1DB954"
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})

    signal openArtist(string mbid, var hint)
    signal openAlbum(string mbid, var hint)

    function resultHint(result) {
        if (!result) return null
        return {
            title: result.name ? result.name : (result.title ? result.title : ""),
            subtitle: result.disambiguation ? result.disambiguation : "",
            artist_name: result.artist_name ? result.artist_name : "",
            artist_mbid: result.artist_mbid ? result.artist_mbid : "",
            cover_thumb_path: result.avatar_local_path ? result.avatar_local_path : (result.cover_thumb_path ? result.cover_thumb_path : ""),
            accent_hex: result.accent_hex ? result.accent_hex : ""
        }
    }
    signal playTrack(var track)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)
    signal startRadioFromArtist(string mbid, string name)
    signal playAlbumRequested(string mbid, bool shuffle)

    // Card / hero menu target (updated when a card requests its menu).
    property string menuCardKind: ""
    property string menuCardMbid: ""
    property string menuCardTitle: ""

    function canonicalTrackKey(item) {
        if (!item) return ""
        if (item.track_key && String(item.track_key).length > 0) return String(item.track_key)
        if (item.recording_mbid && String(item.recording_mbid).length > 0) return String(item.recording_mbid)
        var a = item.artist_name ? String(item.artist_name).toLowerCase().trim() : ""
        var t = item.title ? String(item.title).toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }

    function openHeroMenu(anchor, x, y) {
        if (!searchView.topResult) return
        searchView.menuCardKind = String(searchView.topResult.entity_type || "track")
        searchView.menuCardMbid = String(searchView.topResult.id || "")
        searchView.menuCardTitle = String(searchView.topResult.title || "")
        searchMenu.openFor(anchor, MenuActions.hero({
            entityType: searchView.topResult.entity_type,
            id: searchView.topResult.id,
            title: searchView.topResult.title,
            subtitle: searchView.topResult.subtitle,
            albumMbid: searchView.topResult.album_mbid,
            artistMbid: searchView.topResult.artist_mbid,
            loading: searchView.loading
        }), x, y)
    }

    function openCardMenu(anchor, x, y, kind, itemId, title) {
        searchView.menuCardKind = kind
        searchView.menuCardMbid = itemId
        searchView.menuCardTitle = title
        if (kind === "album") {
            searchMenu.openFor(anchor, MenuActions.albumCard({
                mbid: itemId, title: title, loading: searchView.loading
            }), x, y)
        } else {
            searchMenu.openFor(anchor, MenuActions.artistCard({
                mbid: itemId, name: title, loading: searchView.loading
            }), x, y)
        }
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.recording_mbid ? item.recording_mbid : (item.track_key ? item.track_key : "")
        if (key.length > 0 && likedKeys[key] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return likedKeys["track:" + a + "|" + t] === true
    }

    contentWidth: availableWidth
    clip: true

    readonly property var filterOptions: [
        { key: "all", label: qsTr("All") },
        { key: "tracks", label: qsTr("Tracks") },
        { key: "artists", label: qsTr("Artists") },
        { key: "albums", label: qsTr("Albums") }
    ]

    JsonListModel { id: tracksModel }
    JsonListModel { id: artistsModel }
    JsonListModel { id: albumsModel }

    function focusTracks() {
        return searchTracksList.focusFirst()
    }

    function runSearch(q, filter) {
        if (q !== undefined) {
            query = q.trim()
        }
        if (filter !== undefined) {
            activeFilter = filter
        }
        errorMessage = ""
        loading = false
        pendingRequestId = ""
        topResult = null
        tracksModel.clear()
        artistsModel.clear()
        albumsModel.clear()
        searchTracksList.reset()
        accentHex = "#1DB954"
        if (contentItem) {
            contentItem.contentY = 0
            contentItem.contentX = 0
        }
        if (query.length === 0) {
            return
        }
        if (!coreBridge || !coreBridge.coreConnected) {
            errorMessage = qsTr("Search is unavailable while the Go core is disconnected.")
            return
        }
        loading = true
        pendingRequestId = coreBridge.callAsyncParams("catalog.search", {
            query: query,
            filter: activeFilter,
            limit: 12
        })
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId !== searchView.pendingRequestId || method !== "catalog.search") {
                return
            }
            searchView.loading = false
            if (!ok) {
                searchView.errorMessage = error
                searchView.pendingRequestId = ""
                return
            }
            searchView.errorMessage = ""
            searchView.pendingRequestId = ""
            searchView.topResult = data && data.top_result ? data.top_result : null
            if (searchView.topResult && searchView.topResult.accent_hex) {
                searchView.accentHex = searchView.topResult.accent_hex
            } else {
                searchView.accentHex = "#1DB954"
            }
            tracksModel.setItems(data && data.tracks ? data.tracks : [])
            artistsModel.setItems(data && data.artists ? data.artists : [])
            albumsModel.setItems(data && data.albums ? data.albums : [])
        }
    }

    ColumnLayout {
        width: searchView.availableWidth
        spacing: Theme.spaceLg

        // Header + Filter Chips
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceSm

            Label {
                text: searchView.query.length > 0
                    ? qsTr("Results for \"%1\"").arg(searchView.query)
                    : qsTr("Search Catalog")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXl
                font.bold: true
                elide: Text.ElideRight
                Layout.fillWidth: true
            }

            RowLayout {
                spacing: Theme.spaceSm

                Repeater {
                    model: searchView.filterOptions

                    delegate: Button {
                        id: chipBtn
                        required property var modelData
                        readonly property bool selected: searchView.activeFilter === modelData.key

                        text: modelData.label
                        implicitHeight: 32
                        onClicked: searchView.runSearch(searchView.query, modelData.key)
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: chipBtn.selected
                                ? Theme.textPrimary
                                : (chipBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                            border.color: chipBtn.selected ? Theme.textPrimary : Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: chipBtn.text
                            color: chipBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: chipBtn.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }

                Item { Layout.fillWidth: true }

                BusyIndicator {
                    visible: searchView.loading
                    running: searchView.loading
                    implicitWidth: 22
                    implicitHeight: 22
                }
            }
        }

        // Error state
        Rectangle {
            visible: searchView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: errLbl.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusError, 0.16)
            border.color: Theme.statusError
            border.width: 1

            Label {
                id: errLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                text: searchView.errorMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }
        }

        // Empty prompt state
        Rectangle {
            visible: searchView.query.length === 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: 132
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                anchors.centerIn: parent
                spacing: Theme.spaceXs

                Label {
                    Layout.alignment: Qt.AlignHCenter
                    text: qsTr("Find your favorite artists, albums, and tracks")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                Label {
                    Layout.alignment: Qt.AlignHCenter
                    text: qsTr("Type in the search bar above — searches are rate-limited and cached locally in SQLite.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }
            }
        }

        // Top Result + Songs split row
        GridLayout {
            visible: searchView.query.length > 0 && (searchView.topResult !== null || tracksModel.count > 0)
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            columns: searchView.availableWidth > 860 ? 2 : 1
            columnSpacing: Theme.spaceLg
            rowSpacing: Theme.spaceLg

            // Top Result Hero Card
            ColumnLayout {
                visible: searchView.topResult !== null && searchView.activeFilter === "all"
                Layout.fillWidth: true
                Layout.preferredWidth: 320
                Layout.alignment: Qt.AlignTop
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Top Result")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Rectangle {
                    id: heroCard
                    Layout.fillWidth: true
                    implicitHeight: 204
                    radius: Theme.radiusMd
                    color: heroMouse.containsMouse ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    MouseArea {
                        id: heroMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        acceptedButtons: Qt.LeftButton | Qt.RightButton
                        cursorShape: Qt.PointingHandCursor
                        property bool longPressFired: false
                        onClicked: function(mouse) {
                            if (mouse.button === Qt.RightButton) {
                                searchView.openHeroMenu(heroMouse, mouse.x, mouse.y)
                                return
                            }
                            if (heroMouse.longPressFired) {
                                heroMouse.longPressFired = false
                                return
                            }
                            if (!searchView.topResult) return
                            if (searchView.topResult.entity_type === "artist") {
                                searchView.openArtist(searchView.topResult.id, resultHint(searchView.topResult))
                            } else if (searchView.topResult.entity_type === "album") {
                                searchView.openAlbum(searchView.topResult.id, resultHint(searchView.topResult))
                            } else if (searchView.topResult.album_mbid) {
                                searchView.openAlbum(searchView.topResult.album_mbid, resultHint(searchView.topResult))
                            } else if (searchView.topResult.artist_mbid) {
                                searchView.openArtist(searchView.topResult.artist_mbid, resultHint(searchView.topResult))
                            }
                        }
                        onPressAndHold: function(mouse) {
                            heroMouse.longPressFired = true
                            searchView.openHeroMenu(heroMouse, mouse.x, mouse.y)
                        }
                    }

                    ColumnLayout {
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Rectangle {
                            width: 84
                            height: 84
                            radius: searchView.topResult && searchView.topResult.entity_type === "artist" ? 42 : Theme.radiusSm
                            color: Theme.tintColor(searchView.accentHex, 0.3)
                            clip: true

                            Image {
                                id: heroImg
                                anchors.fill: parent
                                source: searchView.topResult && searchView.topResult.cover_path && coreBridge
                                    ? coreBridge.toFileUrl(searchView.topResult.cover_path)
                                    : ""
                                fillMode: Image.PreserveAspectCrop
                                visible: status === Image.Ready
                            }

                            Label {
                                anchors.centerIn: parent
                                visible: heroImg.status !== Image.Ready
                                text: searchView.topResult && searchView.topResult.title
                                    ? searchView.topResult.title.charAt(0).toUpperCase()
                                    : "♪"
                                color: Theme.textPrimary
                                font.pixelSize: 30
                                font.bold: true
                            }
                        }

                        Label {
                            Layout.fillWidth: true
                            text: searchView.topResult ? searchView.topResult.title : ""
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontLg
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        RowLayout {
                            spacing: Theme.spaceSm

                            Label {
                                text: searchView.topResult ? searchView.topResult.subtitle : ""
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                elide: Text.ElideRight
                            }

                            Rectangle {
                                implicitHeight: 20
                                implicitWidth: typeLbl.implicitWidth + 14
                                radius: Theme.radiusPill
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                Label {
                                    id: typeLbl
                                    anchors.centerIn: parent
                                    text: searchView.topResult ? searchView.topResult.entity_type.toUpperCase() : ""
                                    color: Theme.textPrimary
                                    font.pixelSize: 10
                                    font.bold: true
                                }
                            }
                        }
                    }
                }
            }

            // Songs List
            ColumnLayout {
                visible: tracksModel.count > 0 && (searchView.activeFilter === "all" || searchView.activeFilter === "tracks")
                Layout.fillWidth: true
                Layout.alignment: Qt.AlignTop
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Songs")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                KeyboardList {
                    id: searchTracksList
                    Layout.fillWidth: true
                    listId: "searchTracks"
                    region: "content"
                    accessibleTitle: qsTr("Search Songs")
                    flickable: searchView.contentItem
                    count: tracksModel.count
                    itemAt: function(i) { return tracksModel.get(i) }
                    payloadAt: function(i) {
                        var it = tracksModel.get(i)
                        if (!it) return null
                        return {
                            kind: "track",
                            track: it,
                            trackKey: searchView.canonicalTrackKey(it),
                            title: it.title ? String(it.title) : "",
                            artist: it.artist_name ? String(it.artist_name) : ""
                        }
                    }
                    onActivated: function(i, it) {
                        if (it) searchView.playTrack(it)
                    }
                    onMenuRequested: function(i, it, rowItem) {
                        if (rowItem && typeof rowItem.openTrackMenu === "function") {
                            rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                        }
                    }

                    Repeater {
                        model: tracksModel

                        delegate: TrackRow {
                            required property int index
                            required property var item
                            required title
                            required artistName
                            required property string artistMbid
                            required albumTitle
                            required property string albumMbid
                            required coverUrl
                            required durationMs
                            required durationText
                            required availabilityTier

                            visible: searchView.activeFilter === "tracks" || index < 5
                            Layout.fillWidth: true
                            rowIndex: index
                            trackNumber: index + 1
                            showCover: true
                            showAlbum: searchView.activeFilter === "tracks"
                            keyboardFocused: searchTracksList.keyboardActive && searchTracksList.currentIndex === index
                            selected: searchTracksList.currentIndex === index
                            isLiked: searchView.isTrackLiked(item)
                            isPinned: searchView.pinnedTrackKeys && (searchView.pinnedTrackKeys[item.recording_mbid] === true
                                || searchView.pinnedTrackKeys[item.track_key] === true)
                            recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                            trackKey: searchView.canonicalTrackKey(item)
                            isCurrent: typeof audioController !== "undefined" && audioController
                                && audioController.isCurrentTrack(trackKey, recordingMbid, artistName, title)
                            isCurrentPaused: typeof audioController !== "undefined" && audioController && !audioController.playing
                            onClicked: {
                                searchTracksList.focusIndex(index)
                                searchView.playTrack(item)
                            }
                            onPlayRequested: searchView.playTrack(item)
                            onArtistClicked: {
                                if (artistMbid.length > 0) {
                                    searchView.openArtist(artistMbid, null)
                                }
                            }
                            onLikeToggled: searchView.toggleLikeTrack(item)
                            onPlayNextRequested: searchView.playNextTrack(item)
                            onAddToQueueRequested: searchView.addToQueueTrack(item)
                            onChooseStreamSourceRequested: searchView.chooseStreamSourceRequested(item)
                            onAddToPlaylistRequested: searchView.addToPlaylistRequested(item)
                            onPinOfflineRequested: searchView.pinOfflineRequested("track", searchView.canonicalTrackKey(item), [item])
                            onUnpinOfflineRequested: searchView.unpinOfflineRequested("track", searchView.canonicalTrackKey(item), searchView.canonicalTrackKey(item))
                            onStartRadioRequested: searchView.startRadioFromTrack(item)
                            onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) searchView.openAlbum(mbid, hint) }
                            onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) searchView.openArtist(mbid, hint) }
                        }
                    }
                }
            }
        }

        // Artists Carousel
        ColumnLayout {
            visible: artistsModel.count > 0 && (searchView.activeFilter === "all" || searchView.activeFilter === "artists")
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Artists")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ListView {
                id: artistsCarousel
                objectName: "searchArtistsCarousel"
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: artistsModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Artists")

                onActiveFocusChanged: {
                    if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                }
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) {
                        currentIndex -= 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) {
                        currentIndex += 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0
                        positionViewAtIndex(0, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) {
                            if (event.modifiers & Qt.ShiftModifier) {
                                currentItem.menuRequested(currentItem.width / 2, currentItem.height / 2)
                            } else {
                                currentItem.clicked()
                            }
                        }
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    id: artistCardDelegate
                    required property int index
                    required property string itemId
                    required title
                    required property var item
                    required property url coverUrl
                    required property string coverPath
                    required accentHex

                    tabFocusable: false
                    keyboardFocused: artistsCarousel.activeFocus && artistsCarousel.currentIndex === index
                    selected: artistsCarousel.currentIndex === index
                    subtitle: item && item.disambiguation ? item.disambiguation : qsTr("Artist")
                    imageSource: coverUrl
                    circular: true
                    onClicked: {
                        artistsCarousel.currentIndex = index
                        artistsCarousel.forceActiveFocus()
                        searchView.openArtist(itemId, { title: title, subtitle: item && item.disambiguation ? item.disambiguation : "", cover_thumb_path: coverPath, accent_hex: accentHex })
                    }
                    onMenuRequested: function(x, y) {
                        searchView.openCardMenu(artistCardDelegate, x, y, "artist", itemId, title)
                    }
                }
            }
        }

        // Albums Carousel
        ColumnLayout {
            visible: albumsModel.count > 0 && (searchView.activeFilter === "all" || searchView.activeFilter === "albums")
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Albums")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            ListView {
                id: albumsCarousel
                objectName: "searchAlbumsCarousel"
                readonly property bool isCarousel: true
                readonly property bool ownsFocusRing: true
                activeFocusOnTab: count > 0
                Layout.fillWidth: true
                implicitHeight: Theme.mediaCardHeight + 8
                orientation: ListView.Horizontal
                spacing: Theme.spaceMd
                clip: true
                model: albumsModel
                Accessible.role: Accessible.List
                Accessible.name: qsTr("Albums")

                onActiveFocusChanged: {
                    if (activeFocus && count > 0 && currentIndex < 0) currentIndex = 0
                }
                Keys.onLeftPressed: function(event) {
                    if (currentIndex > 0) {
                        currentIndex -= 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onRightPressed: function(event) {
                    if (currentIndex + 1 < count) {
                        currentIndex += 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                    }
                    event.accepted = true
                }
                Keys.onPressed: function(event) {
                    if (event.key === Qt.Key_Home && count > 0) {
                        currentIndex = 0
                        positionViewAtIndex(0, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_End && count > 0) {
                        currentIndex = count - 1
                        positionViewAtIndex(currentIndex, ListView.Contain)
                        event.accepted = true
                    } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        if (currentItem) {
                            if (event.modifiers & Qt.ShiftModifier) {
                                currentItem.menuRequested(currentItem.width / 2, currentItem.height / 2)
                            } else {
                                currentItem.clicked()
                            }
                        }
                        event.accepted = true
                    }
                }

                delegate: MediaCard {
                    id: albumCardDelegate
                    required property int index
                    required property string itemId
                    required title
                    required property string artistName
                    required property string releaseDate
                    required property string releaseType
                    required property url coverUrl
                    required property string coverPath
                    required accentHex

                    tabFocusable: false
                    keyboardFocused: albumsCarousel.activeFocus && albumsCarousel.currentIndex === index
                    selected: albumsCarousel.currentIndex === index
                    subtitle: releaseDate.length >= 4 && artistName.length > 0
                        ? releaseDate.slice(0, 4) + " • " + artistName
                        : artistName
                    imageSource: coverUrl
                    badgeText: releaseType
                    onClicked: {
                        albumsCarousel.currentIndex = index
                        albumsCarousel.forceActiveFocus()
                        searchView.openAlbum(itemId, { title: title, subtitle: releaseDate, artist_name: artistName, cover_thumb_path: coverPath, accent_hex: accentHex })
                    }
                    onMenuRequested: function(x, y) {
                        searchView.openCardMenu(albumCardDelegate, x, y, "album", itemId, title)
                    }
                }
            }
        }

        // No results state
        Label {
            visible: searchView.query.length > 0 && !searchView.loading && searchView.errorMessage.length === 0
                && tracksModel.count === 0 && artistsModel.count === 0 && albumsModel.count === 0
            Layout.alignment: Qt.AlignHCenter
            Layout.topMargin: Theme.spaceLg
            text: qsTr("No catalog matches found for \"%1\".").arg(searchView.query)
            color: Theme.textSecondary
            font.pixelSize: Theme.fontMd
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: searchMenu
        objectName: "contextMenuSearch"
        onActionTriggered: function(actionId) {
            if (actionId === "card_album_play") {
                searchView.playAlbumRequested(searchView.menuCardMbid, false)
            } else if (actionId === "card_album_shuffle") {
                searchView.playAlbumRequested(searchView.menuCardMbid, true)
            } else if (actionId === "card_album_offline") {
                searchView.pinOfflineRequested("album", searchView.menuCardMbid, [])
            } else if (actionId === "card_album_go") {
                if (searchView.menuCardMbid.length > 0) searchView.openAlbum(searchView.menuCardMbid, { title: searchView.menuCardTitle })
            } else if (actionId === "card_album_copy_title") {
                searchMenu.copyViaCore("clipboard.album", {
                    album_mbid: searchView.menuCardMbid,
                    title: searchView.menuCardTitle,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "card_album_copy_mbid") {
                searchMenu.copyViaCore("clipboard.album", {
                    album_mbid: searchView.menuCardMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "card_artist_radio") {
                searchView.startRadioFromArtist(searchView.menuCardMbid, searchView.menuCardTitle)
            } else if (actionId === "card_artist_go") {
                if (searchView.menuCardMbid.length > 0) searchView.openArtist(searchView.menuCardMbid, { title: searchView.menuCardTitle })
            } else if (actionId === "card_artist_copy_name") {
                searchMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: searchView.menuCardMbid,
                    name: searchView.menuCardTitle,
                    field: "name"
                }, qsTr("Copied artist name."))
            } else if (actionId === "card_artist_copy_mbid") {
                searchMenu.copyViaCore("clipboard.artist", {
                    artist_mbid: searchView.menuCardMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            } else if (actionId === "hero_go_album") {
                if (searchView.topResult && searchView.topResult.album_mbid) {
                    searchView.openAlbum(searchView.topResult.album_mbid, resultHint(searchView.topResult))
                }
            } else if (actionId === "hero_go_artist") {
                if (searchView.topResult && searchView.topResult.artist_mbid) {
                    searchView.openArtist(searchView.topResult.artist_mbid, resultHint(searchView.topResult))
                }
            }
        }
    }
}
