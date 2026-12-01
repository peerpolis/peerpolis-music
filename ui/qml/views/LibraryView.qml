import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: libraryView

    property string activeTab: "liked" // "liked", "playlists", "albums", "artists"
    property var likedKeys: ({})
    property string likedFilter: ""
    property string selectedPlaylistId: ""
    property string selectedPlaylistName: ""
    property string selectedPlaylistDesc: ""
    property string statusMessage: ""
    property string exportPreviewTitle: ""
    property string exportPreviewContent: ""

    property string reqLikedId: ""
    property string reqPlaylistsId: ""
    property string reqPlaylistTracksId: ""
    property string reqAlbumsId: ""
    property string reqArtistsId: ""
    property string reqExportId: ""

    signal openArtist(string mbid)
    signal openAlbum(string mbid)
    signal playTrack(var track)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    contentWidth: availableWidth
    clip: true

    JsonListModel { id: likedSongsModel }
    JsonListModel { id: playlistsModel }
    JsonListModel { id: playlistTracksModel }
    JsonListModel { id: savedAlbumsModel }
    JsonListModel { id: followedArtistsModel }

    function refreshAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqLikedId = coreBridge.callAsyncParams("library.liked.list", { query: likedFilter, limit: 200 })
        reqPlaylistsId = coreBridge.callAsyncParams("library.playlists.list", {})
        reqAlbumsId = coreBridge.callAsyncParams("library.savedAlbums.list", {})
        reqArtistsId = coreBridge.callAsyncParams("library.followedArtists.list", {})
        if (selectedPlaylistId.length > 0) {
            loadPlaylistTracks(selectedPlaylistId)
        }
    }

    function loadPlaylistTracks(playlistId) {
        selectedPlaylistId = playlistId
        if (!hasBridge || !coreBridge.coreConnected || playlistId.length === 0) {
            playlistTracksModel.clear()
            return
        }
        reqPlaylistTracksId = coreBridge.callAsyncParams("library.playlists.tracks", { playlist_id: playlistId })
    }

    function modelToTrackList(modelObj) {
        var list = []
        for (var i = 0; i < modelObj.count; ++i) {
            list.push(modelObj.get(i))
        }
        return list
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.track_key ? item.track_key : (item.recording_mbid ? item.recording_mbid : "")
        if (key.length > 0 && likedKeys[key] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return likedKeys["track:" + a + "|" + t] === true
    }

    Component.onCompleted: refreshAll()

    Connections {
        target: hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (!ok) {
                if (requestId === libraryView.reqExportId) {
                    libraryView.statusMessage = error
                }
                return
            }
            if (requestId === libraryView.reqLikedId && method === "library.liked.list") {
                likedSongsModel.setItems(data && data.tracks ? data.tracks : [])
            } else if (requestId === libraryView.reqPlaylistsId && method === "library.playlists.list") {
                var pls = data && data.playlists ? data.playlists : []
                playlistsModel.setItems(pls)
                if (pls.length > 0 && libraryView.selectedPlaylistId.length === 0) {
                    libraryView.loadPlaylistTracks(pls[0].id)
                } else if (pls.length === 0) {
                    libraryView.selectedPlaylistId = ""
                    libraryView.selectedPlaylistName = ""
                    playlistTracksModel.clear()
                }
            } else if (requestId === libraryView.reqPlaylistTracksId && method === "library.playlists.tracks") {
                if (data && data.playlist) {
                    libraryView.selectedPlaylistName = data.playlist.name ? data.playlist.name : ""
                    libraryView.selectedPlaylistDesc = data.playlist.description ? data.playlist.description : ""
                }
                playlistTracksModel.setItems(data && data.tracks ? data.tracks : [])
            } else if (requestId === libraryView.reqAlbumsId && method === "library.savedAlbums.list") {
                savedAlbumsModel.setItems(data && data.albums ? data.albums : [])
            } else if (requestId === libraryView.reqArtistsId && method === "library.followedArtists.list") {
                followedArtistsModel.setItems(data && data.artists ? data.artists : [])
            } else if (requestId === libraryView.reqExportId && method === "library.playlists.export") {
                if (data) {
                    libraryView.exportPreviewTitle = (data.filename ? data.filename : "playlist") + " (" + (data.format ? data.format.toUpperCase() : "") + ")"
                    libraryView.exportPreviewContent = data.content ? data.content : ""
                    exportDialog.open()
                }
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "library.updated") {
                libraryView.refreshAll()
            }
        }
    }

    // Create Playlist Dialog
    Dialog {
        id: createPlaylistDialog
        title: qsTr("Create Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            TextField {
                id: newPlNameField
                Layout.fillWidth: true
                placeholderText: qsTr("Playlist name")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: newPlDescField
                Layout.fillWidth: true
                placeholderText: qsTr("Optional description")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            var n = newPlNameField.text.trim()
            if (n.length > 0 && libraryView.hasBridge) {
                coreBridge.callAsyncParams("library.playlists.create", {
                    name: n,
                    description: newPlDescField.text.trim()
                })
                newPlNameField.text = ""
                newPlDescField.text = ""
            }
        }
    }

    // Rename Playlist Dialog
    Dialog {
        id: renamePlaylistDialog
        title: qsTr("Rename Playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 380
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            TextField {
                id: renamePlNameField
                Layout.fillWidth: true
                text: libraryView.selectedPlaylistName
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: renamePlDescField
                Layout.fillWidth: true
                text: libraryView.selectedPlaylistDesc
                placeholderText: qsTr("Description")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            var n = renamePlNameField.text.trim()
            if (n.length > 0 && libraryView.selectedPlaylistId.length > 0 && libraryView.hasBridge) {
                coreBridge.callAsyncParams("library.playlists.rename", {
                    playlist_id: libraryView.selectedPlaylistId,
                    name: n,
                    description: renamePlDescField.text.trim()
                })
            }
        }
    }

    // Export Preview Dialog (M3U / JSON)
    Dialog {
        id: exportDialog
        title: qsTr("Exported Playlist: %1").arg(libraryView.exportPreviewTitle)
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 520
        height: 380
        standardButtons: Dialog.Close

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ScrollView {
            clip: true
            TextArea {
                readOnly: true
                selectByMouse: true
                text: libraryView.exportPreviewContent
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
            }
        }
    }

    ColumnLayout {
        width: libraryView.availableWidth
        spacing: Theme.spaceLg

        // Header + Sub-tabs
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceMd

            RowLayout {
                Layout.fillWidth: true

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Your Library")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }

                Button {
                    id: newPlaylistBtn
                    text: qsTr("+ New Playlist")
                    onClicked: createPlaylistDialog.open()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: newPlaylistBtn.hovered ? Theme.accentHover : Theme.accent
                    }
                    contentItem: Label {
                        text: newPlaylistBtn.text
                        color: Theme.bgCanvas
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                }
            }

            RowLayout {
                spacing: Theme.spaceSm

                Repeater {
                    model: [
                        { key: "liked", label: qsTr("Liked Songs (%1)").arg(likedSongsModel.count) },
                        { key: "playlists", label: qsTr("Playlists (%1)").arg(playlistsModel.count) },
                        { key: "albums", label: qsTr("Saved Albums (%1)").arg(savedAlbumsModel.count) },
                        { key: "artists", label: qsTr("Followed Artists (%1)").arg(followedArtistsModel.count) }
                    ]

                    delegate: Button {
                        id: libTabBtn
                        required property var modelData
                        readonly property bool selected: libraryView.activeTab === modelData.key

                        text: modelData.label
                        implicitHeight: 32
                        onClicked: libraryView.activeTab = modelData.key

                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: libTabBtn.selected
                                ? Theme.textPrimary
                                : (libTabBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: libTabBtn.text
                            color: libTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: libTabBtn.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        // TAB 1: Liked Songs
        ColumnLayout {
            visible: libraryView.activeTab === "liked"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    id: likedFilterField
                    Layout.fillWidth: true
                    Layout.maximumWidth: 340
                    placeholderText: qsTr("Filter liked songs...")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    onTextEdited: {
                        libraryView.likedFilter = text
                        if (libraryView.hasBridge && coreBridge.coreConnected) {
                            libraryView.reqLikedId = coreBridge.callAsyncParams("library.liked.list", {
                                query: libraryView.likedFilter,
                                limit: 200
                            })
                        }
                    }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle
                    }
                }

                Button {
                    id: playLikedBtn
                    enabled: likedSongsModel.count > 0
                    text: qsTr("▶ Play All")
                    onClicked: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), 0, false)
                    background: Rectangle { radius: Theme.radiusPill; color: playLikedBtn.enabled ? Theme.accent : Theme.bgElevated }
                    contentItem: Label { text: playLikedBtn.text; color: playLikedBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                }

                Button {
                    id: shuffleLikedBtn
                    enabled: likedSongsModel.count > 0
                    text: qsTr("⇄ Shuffle")
                    onClicked: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), 0, true)
                    background: Rectangle { radius: Theme.radiusPill; color: shuffleLikedBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.borderSubtle }
                    contentItem: Label { text: shuffleLikedBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                }
            }

            Repeater {
                model: likedSongsModel
                delegate: TrackRow {
                    required property int index
                    required property var item
                    required property string title
                    required property string artistName
                    required property string artistMbid
                    required property string albumTitle
                    required property url coverUrl
                    required property string durationText
                    required property string availabilityTier

                    Layout.fillWidth: true
                    trackNumber: index + 1
                    showCover: true
                    showAlbum: true
                    isLiked: true
                    onPlayRequested: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), index, false)
                    onClicked: libraryView.playTrackList(libraryView.modelToTrackList(likedSongsModel), index, false)
                    onArtistClicked: if (artistMbid.length > 0) libraryView.openArtist(artistMbid)
                    onLikeToggled: libraryView.toggleLikeTrack(item)
                    onPlayNextRequested: libraryView.playNextTrack(item)
                    onAddToQueueRequested: libraryView.addToQueueTrack(item)
                    onChooseStreamSourceRequested: libraryView.chooseStreamSourceRequested(item)
                    onAddToPlaylistRequested: libraryView.addToPlaylistRequested(item)
                }
            }

            Label {
                visible: likedSongsModel.count === 0
                text: qsTr("No liked songs yet. Click the heart icon on any track to save it here.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        // TAB 2: Custom Playlists
        ColumnLayout {
            visible: libraryView.activeTab === "playlists"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Repeater {
                    model: playlistsModel
                    delegate: Button {
                        id: plPill
                        required property var item
                        required property string title
                        readonly property bool selected: item && item.id === libraryView.selectedPlaylistId

                        text: title + " (" + (item && item.track_count ? item.track_count : 0) + ")"
                        onClicked: if (item && item.id) libraryView.loadPlaylistTracks(item.id)
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: plPill.selected ? Theme.bgHover : Theme.bgElevated
                            border.color: plPill.selected ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: plPill.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: plPill.selected
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
            }

            Rectangle {
                visible: libraryView.selectedPlaylistId.length > 0
                Layout.fillWidth: true
                implicitHeight: plHeaderRow.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.bgElevated
                border.color: Theme.borderSubtle

                RowLayout {
                    id: plHeaderRow
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceSm

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2

                        Label {
                            text: libraryView.selectedPlaylistName
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontLg
                            font.bold: true
                        }

                        Label {
                            visible: libraryView.selectedPlaylistDesc.length > 0
                            text: libraryView.selectedPlaylistDesc
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }
                    }

                    Button {
                        text: qsTr("▶ Play")
                        enabled: playlistTracksModel.count > 0
                        onClicked: libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), 0, false)
                        background: Rectangle { radius: Theme.radiusPill; color: parent.enabled ? Theme.accent : Theme.bgSurface }
                        contentItem: Label { text: parent.text; color: parent.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        text: qsTr("Rename")
                        onClicked: {
                            renamePlNameField.text = libraryView.selectedPlaylistName
                            renamePlDescField.text = libraryView.selectedPlaylistDesc
                            renamePlaylistDialog.open()
                        }
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }

                    Button {
                        text: qsTr("M3U")
                        onClicked: if (libraryView.hasBridge) libraryView.reqExportId = coreBridge.callAsyncParams("library.playlists.export", { playlist_id: libraryView.selectedPlaylistId, format: "m3u" })
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }

                    Button {
                        text: qsTr("JSON")
                        onClicked: if (libraryView.hasBridge) libraryView.reqExportId = coreBridge.callAsyncParams("library.playlists.export", { playlist_id: libraryView.selectedPlaylistId, format: "json" })
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }

                    Button {
                        text: qsTr("Delete")
                        onClicked: {
                            if (libraryView.hasBridge && libraryView.selectedPlaylistId.length > 0) {
                                coreBridge.callAsyncParams("library.playlists.delete", { playlist_id: libraryView.selectedPlaylistId })
                                libraryView.selectedPlaylistId = ""
                            }
                        }
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusError }
                        contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }
                }
            }

            Repeater {
                model: playlistTracksModel
                delegate: RowLayout {
                    id: plTrackRow
                    required property int index
                    required property var item
                    required property string title
                    required property string artistName
                    required property string artistMbid
                    required property string albumTitle
                    required property url coverUrl
                    required property string durationText
                    required property string availabilityTier

                    Layout.fillWidth: true
                    spacing: 4

                    TrackRow {
                        Layout.fillWidth: true
                        trackNumber: plTrackRow.index + 1
                        title: plTrackRow.title
                        artistName: plTrackRow.artistName
                        albumTitle: plTrackRow.albumTitle
                        coverUrl: plTrackRow.coverUrl
                        durationText: plTrackRow.durationText
                        availabilityTier: plTrackRow.availabilityTier
                        isLiked: libraryView.isTrackLiked(plTrackRow.item)
                        onPlayRequested: libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), plTrackRow.index, false)
                        onClicked: libraryView.playTrackList(libraryView.modelToTrackList(playlistTracksModel), plTrackRow.index, false)
                        onArtistClicked: if (plTrackRow.artistMbid.length > 0) libraryView.openArtist(plTrackRow.artistMbid)
                        onLikeToggled: libraryView.toggleLikeTrack(plTrackRow.item)
                        onPlayNextRequested: libraryView.playNextTrack(plTrackRow.item)
                        onAddToQueueRequested: libraryView.addToQueueTrack(plTrackRow.item)
                        onChooseStreamSourceRequested: libraryView.chooseStreamSourceRequested(plTrackRow.item)
                        onAddToPlaylistRequested: libraryView.addToPlaylistRequested(plTrackRow.item)
                    }

                    ToolButton {
                        implicitWidth: 26
                        implicitHeight: 26
                        text: "↑"
                        enabled: plTrackRow.index > 0
                        onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.reorder", {
                            playlist_id: libraryView.selectedPlaylistId,
                            from_index: plTrackRow.index,
                            to_index: plTrackRow.index - 1
                        })
                        contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textSecondary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                    }

                    ToolButton {
                        implicitWidth: 26
                        implicitHeight: 26
                        text: "↓"
                        enabled: plTrackRow.index + 1 < playlistTracksModel.count
                        onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.reorder", {
                            playlist_id: libraryView.selectedPlaylistId,
                            from_index: plTrackRow.index,
                            to_index: plTrackRow.index + 1
                        })
                        contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textSecondary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                    }

                    ToolButton {
                        implicitWidth: 26
                        implicitHeight: 26
                        text: "×"
                        onClicked: if (libraryView.hasBridge) coreBridge.callAsyncParams("library.playlists.removeTrack", {
                            playlist_id: libraryView.selectedPlaylistId,
                            entry_id: plTrackRow.item && plTrackRow.item.entry_id ? plTrackRow.item.entry_id : 0,
                            position: plTrackRow.index
                        })
                        contentItem: Label { text: parent.text; color: Theme.statusError; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                        background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                    }
                }
            }

            Label {
                visible: playlistsModel.count === 0
                text: qsTr("Create your first playlist using '+ New Playlist' above.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        // TAB 3: Saved Albums
        ColumnLayout {
            visible: libraryView.activeTab === "albums"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceMd

                Repeater {
                    model: savedAlbumsModel
                    delegate: MediaCard {
                        required property string itemId
                        required property string title
                        required property string artistName
                        required property string releaseDate
                        required property string releaseType
                        required property url coverUrl
                        required property string accentHex

                        subtitle: releaseDate.length >= 4 && artistName.length > 0
                            ? releaseDate.slice(0, 4) + " • " + artistName
                            : artistName
                        imageSource: coverUrl
                        badgeText: releaseType
                        onClicked: libraryView.openAlbum(itemId)
                    }
                }
            }

            Label {
                visible: savedAlbumsModel.count === 0
                text: qsTr("No saved albums yet. Click 'Save Album' on any Album page.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        // TAB 4: Followed Artists
        ColumnLayout {
            visible: libraryView.activeTab === "artists"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceMd

            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceMd

                Repeater {
                    model: followedArtistsModel
                    delegate: MediaCard {
                        required property string itemId
                        required property string title
                        required property url coverUrl
                        required property string accentHex

                        subtitle: qsTr("Artist")
                        imageSource: coverUrl
                        circular: true
                        onClicked: libraryView.openArtist(itemId)
                    }
                }
            }

            Label {
                visible: followedArtistsModel.count === 0
                text: qsTr("No followed artists yet. Click 'Follow' on any Artist page.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }
}
