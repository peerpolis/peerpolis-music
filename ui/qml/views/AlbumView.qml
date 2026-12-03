import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: albumView

    property string albumMbid: ""
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""

    property string albumTitle: ""
    property string artistMbid: ""
    property string artistName: ""
    property string releaseType: ""
    property string releaseDate: ""
    property string labelName: ""
    property int trackCount: 0
    property double totalDurationMs: 0
    property url coverUrl: ""
    property string coverThumbPath: ""
    property string accentHex: "#1DB954"
    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var pinnedScopes: ({})
    property var pinnedScopeTracks: ({})
    property var offlineScopes: ({})
    property var offlineStarting: ({})
    property bool isSaved: false
    property bool partyModeActive: false
    property bool partyIsHost: false

    signal openArtist(string mbid)
    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)
    signal addToPartyQueueRequested(var track)
    signal playInPartyRequested(var track)
    signal cancelOfflineRequested(string scopeType, string scopeId)
    signal playNextListRequested(var tracks)
    signal addAllToQueueRequested(var tracks)
    signal startRadioFromArtistRequested(string artistMbid, string artistName)

    function albumMenuContext() {
        return {
            mbid: albumView.albumMbid,
            title: albumView.albumTitle,
            artistName: albumView.artistName,
            artistMbid: albumView.artistMbid,
            trackCount: tracklistModel.count,
            loading: albumView.loading,
            isPinned: albumView.isAlbumPinned,
            offlineActive: albumView.offlineActive
        }
    }

    function openAlbumMenu(anchor, x, y) {
        albumMenu.openFor(anchor, MenuActions.album(albumMenuContext()), x, y)
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = item.recording_mbid ? item.recording_mbid : (item.track_key ? item.track_key : "")
        if (key.length > 0 && likedKeys[key] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return likedKeys["track:" + a + "|" + t] === true
    }

    function canonicalTrackKey(item) {
        if (!item) return ""
        if (item.track_key && item.track_key.length > 0) return item.track_key
        if (item.recording_mbid && item.recording_mbid.length > 0) return item.recording_mbid
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }

    function isTrackPinned(item) {
        if (!item || !pinnedTrackKeys) return false
        var key = canonicalTrackKey(item)
        if (key.length > 0 && pinnedTrackKeys[key] === true) return true
        if (item.recording_mbid && pinnedTrackKeys[item.recording_mbid] === true) return true
        var a = item.artist_name ? item.artist_name.toLowerCase().trim() : ""
        var t = item.title ? item.title.toLowerCase().trim() : ""
        return pinnedTrackKeys["track:" + a + "|" + t] === true
    }

    readonly property string albumScopeKey: albumMbid.length > 0 ? ("album:" + albumMbid) : ""
    property var offlineProgress: albumScopeKey.length > 0
        ? (offlineStarting[albumScopeKey] !== undefined ? offlineStarting[albumScopeKey]
            : (offlineScopes[albumScopeKey] !== undefined ? offlineScopes[albumScopeKey] : null))
        : null
    readonly property bool offlineActive: !!offlineProgress && (offlineProgress.scope_state === "starting"
        || offlineProgress.scope_state === "resolving"
        || offlineProgress.scope_state === "downloading"
        || offlineProgress.scope_state === "finalizing")
    readonly property bool isAlbumPinned: {
        if (albumMbid.length === 0 || tracklistModel.count === 0) return false
        var keys = pinnedScopeTracks["album:" + albumMbid] || []
        for (var i = 0; i < tracklistModel.count; ++i) {
            var item = tracklistModel.get(i)
            var key = canonicalTrackKey(item)
            if (keys.indexOf(key) < 0 && (item.recording_mbid || "").length > 0
                && keys.indexOf(item.recording_mbid) < 0) return false
        }
        return true
    }
    readonly property string pinButtonText: {
        if (offlineActive) return qsTr("Downloading…")
        if (offlineProgress && offlineProgress.progress_text) return offlineProgress.progress_text
        return isAlbumPinned ? qsTr("↓ Pinned Offline ✓") : qsTr("↓ Download for Offline")
    }

    function trackProgress(item) {
        if (!offlineProgress || !offlineProgress.tracks) return null
        var key = canonicalTrackKey(item)
        var mbid = item && item.recording_mbid ? item.recording_mbid : ""
        for (var i = 0; i < offlineProgress.tracks.length; ++i) {
            var tr = offlineProgress.tracks[i]
            if (tr.track_key === key || (mbid.length > 0 && tr.track_key === mbid)) return tr
        }
        return null
    }

    function trackDownloadStatus(item) {
        var p = trackProgress(item)
        return p ? String(p.phase || p.status || "") : ""
    }

    function trackDownloadPercent(item) {
        var p = trackProgress(item)
        return p && p.percent !== undefined ? Number(p.percent) : -1
    }

    function trackDownloadText(item) {
        var p = trackProgress(item)
        if (!p) return ""
        if (p.error_text) return p.error_text
        return p.track_progress_text ? String(p.track_progress_text) : ""
    }

    function tracksList() {
        var list = []
        for (var i = 0; i < tracklistModel.count; ++i) {
            list.push(tracklistModel.get(i))
        }
        return list
    }

    function toggleSaveAlbum() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected || albumMbid.length === 0) return
        coreBridge.callAsyncParams("library.savedAlbums.toggle", {
            release_group_mbid: albumMbid,
            title: albumTitle,
            artist_mbid: artistMbid,
            artist_name: artistName,
            release_type: releaseType,
            release_date: releaseDate,
            cover_thumb_path: coverThumbPath,
            accent_hex: accentHex
        })
    }

    contentWidth: availableWidth
    clip: true

    JsonListModel {
        id: tracklistModel
    }

    function loadAlbum(mbid) {
        albumMbid = mbid ? mbid.trim() : ""
        errorMessage = ""
        if (albumMbid.length === 0 || !coreBridge || !coreBridge.coreConnected) {
            return
        }
        loading = true
        pendingRequestId = coreBridge.callAsyncParams("catalog.album", { mbid: albumMbid })
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "library.savedAlbums.toggle" && ok && data && data.album_key === albumView.albumMbid) {
                albumView.isSaved = !!data.saved
                return
            }
            if (requestId !== albumView.pendingRequestId || method !== "catalog.album") {
                return
            }
            albumView.loading = false
            if (!ok) {
                albumView.errorMessage = error
                return
            }
            albumView.errorMessage = ""
            albumView.albumTitle = data && data.title ? data.title : ""
            albumView.artistMbid = data && data.artist_mbid ? data.artist_mbid : ""
            albumView.artistName = data && data.artist_name ? data.artist_name : ""
            albumView.releaseType = data && data.release_type ? data.release_type : "Album"
            albumView.releaseDate = data && data.release_date ? data.release_date : ""
            albumView.labelName = data && data.label ? data.label : ""
            albumView.trackCount = data && data.track_count ? data.track_count : 0
            albumView.totalDurationMs = data && data.total_duration_ms ? data.total_duration_ms : 0
            albumView.accentHex = data && data.accent_hex ? data.accent_hex : "#1DB954"

            var coverPath = data && data.cover_full_path
                ? data.cover_full_path
                : (data && data.cover_thumb_path ? data.cover_thumb_path : "")
            albumView.coverThumbPath = coverPath
            albumView.coverUrl = coverPath.length > 0 ? coreBridge.toFileUrl(coverPath) : ""

            tracklistModel.setItems(data && data.tracks ? data.tracks : [])
        }
    }

    ColumnLayout {
        width: albumView.availableWidth
        spacing: Theme.spaceLg

        // Dynamic Gradient Album Header
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: 256
            color: Theme.bgElevated

            Rectangle {
                anchors.fill: parent
                gradient: Gradient {
                    GradientStop { position: 0.0; color: Theme.tintColor(albumView.accentHex, 0.55) }
                    GradientStop { position: 1.0; color: Theme.bgSurface }
                }
            }

            RowLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceLg

                // High-res Album Cover
                Rectangle {
                    width: 196
                    height: 196
                    radius: Theme.radiusMd
                    color: Theme.tintColor(albumView.accentHex, 0.30)
                    border.color: Theme.borderSubtle
                    border.width: 1
                    clip: true

                    Image {
                        id: coverImg
                        anchors.fill: parent
                        source: albumView.coverUrl
                        fillMode: Image.PreserveAspectCrop
                        visible: status === Image.Ready
                    }

                    Label {
                        anchors.centerIn: parent
                        visible: coverImg.status !== Image.Ready
                        text: albumView.albumTitle.length > 0 ? albumView.albumTitle.charAt(0).toUpperCase() : "♪"
                        color: Theme.textPrimary
                        font.pixelSize: 56
                        font.bold: true
                    }

                    MouseArea {
                        id: coverMenuArea
                        objectName: "albumCoverMenuArea"
                        anchors.fill: parent
                        acceptedButtons: Qt.LeftButton | Qt.RightButton
                        onPressAndHold: function(mouse) {
                            albumView.openAlbumMenu(coverMenuArea, mouse.x, mouse.y)
                        }
                        onClicked: function(mouse) {
                            if (mouse.button === Qt.RightButton) {
                                albumView.openAlbumMenu(coverMenuArea, mouse.x, mouse.y)
                            }
                        }
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignBottom
                    spacing: Theme.spaceXs

                    Label {
                        text: albumView.releaseType.toUpperCase()
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        text: albumView.albumTitle.length > 0
                            ? albumView.albumTitle
                            : (albumView.loading ? qsTr("Loading Album...") : qsTr("Select an Album"))
                        color: Theme.textPrimary
                        font.pixelSize: 32
                        font.bold: true
                        elide: Text.ElideRight
                        maximumLineCount: 2
                        wrapMode: Text.Wrap
                    }

                    RowLayout {
                        spacing: Theme.spaceSm

                        Label {
                            visible: albumView.artistName.length > 0
                            text: albumView.artistName
                            color: artistLinkArea.containsMouse ? Theme.accentHover : Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                            font.underline: artistLinkArea.containsMouse

                            MouseArea {
                                id: artistLinkArea
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: {
                                    if (albumView.artistMbid.length > 0) {
                                        albumView.openArtist(albumView.artistMbid)
                                    }
                                }
                            }
                        }

                        Label {
                            visible: albumView.releaseDate.length >= 4
                            text: "• " + albumView.releaseDate.slice(0, 4)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.trackCount > 0
                            text: "• " + qsTr("%1 tracks").arg(albumView.trackCount)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.totalDurationMs > 0 && coreBridge
                            text: "• " + (coreBridge ? coreBridge.formatDurationMs(albumView.totalDurationMs) : "")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }
                    }

                    Label {
                        visible: albumView.labelName.length > 0
                        text: qsTr("Label: %1").arg(albumView.labelName)
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    RowLayout {
                        visible: albumView.albumTitle.length > 0
                        spacing: Theme.spaceSm
                        Layout.topMargin: Theme.spaceXs

                        Button {
                            id: playAlbumBtn
                            enabled: tracklistModel.count > 0
                            text: qsTr("▶ Play")
                            HoverToolTip { text: qsTr("Play the album") }
                            onClicked: albumView.playTrackList(albumView.tracksList(), 0, false)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: playAlbumBtn.enabled ? (playAlbumBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                            }
                            contentItem: Label {
                                text: playAlbumBtn.text
                                color: playAlbumBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.bold: true
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }

                        Button {
                            id: shuffleAlbumBtn
                            enabled: tracklistModel.count > 0
                            text: qsTr("⇄ Shuffle")
                            HoverToolTip { text: qsTr("Shuffle the album") }
                            onClicked: albumView.playTrackList(albumView.tracksList(), 0, true)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: shuffleAlbumBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                border.color: Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: shuffleAlbumBtn.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }

                        Button {
                            id: saveAlbumBtn
                            text: albumView.isSaved ? qsTr("Saved ✓") : qsTr("Save Album")
                            onClicked: albumView.toggleSaveAlbum()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumView.isSaved ? Theme.bgHover : Theme.bgSurface
                                border.color: albumView.isSaved ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }
                            contentItem: Label {
                                text: saveAlbumBtn.text
                                color: albumView.isSaved ? Theme.accent : Theme.textPrimary
                                font.bold: true
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }

                        Button {
                            id: pinAlbumBtn
                            objectName: "albumPinButton"
                            enabled: albumView.albumMbid.length > 0 && tracklistModel.count > 0 && !albumView.offlineActive
                            text: albumView.pinButtonText
                            HoverToolTip { text: qsTr("Keep this album on disk for offline listening") }
                            onClicked: {
                                if (albumView.isAlbumPinned) {
                                    albumView.unpinOfflineRequested("album", albumView.albumMbid, "")
                                } else {
                                    albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                                }
                            }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumView.isAlbumPinned ? Theme.tintColor(Theme.accent, 0.22) : (pinAlbumBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                                border.color: albumView.isAlbumPinned ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                            }
                            contentItem: Label {
                                text: pinAlbumBtn.text
                                color: albumView.isAlbumPinned ? Theme.accent : Theme.textPrimary
                                font.bold: albumView.isAlbumPinned
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }

                        ToolButton {
                            id: albumMoreBtn
                            objectName: "albumMenuButton"
                            Layout.preferredWidth: 30
                            Layout.preferredHeight: 30
                            text: "⋯"
                            onClicked: albumView.openAlbumMenu(albumMoreBtn, albumMoreBtn.width, albumMoreBtn.height)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: albumMoreBtn.hovered ? Theme.bgHover : "transparent"
                            }
                            contentItem: Label {
                                text: albumMoreBtn.text
                                color: albumMoreBtn.hovered ? Theme.textPrimary : Theme.textMuted
                                font.pixelSize: Theme.fontMd
                                horizontalAlignment: Text.AlignHCenter
                                verticalAlignment: Text.AlignVCenter
                            }
                            HoverToolTip {
                                text: qsTr("Album actions")
                            }
                        }
                    }

                    OfflineDownloadProgress {
                        objectName: "albumOfflineProgress"
                        Layout.fillWidth: true
                        Layout.preferredHeight: implicitHeight
                        scopeKey: albumView.albumScopeKey
                        progress: albumView.offlineProgress
                        starting: !!(albumView.offlineProgress && albumView.offlineProgress.scope_state === "starting")
                        onCancelRequested: albumView.cancelOfflineRequested("album", albumView.albumMbid)
                        onRetryRequested: albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                        onDismissRequested: {
                            var copy = Object.assign({}, albumView.offlineStarting)
                            delete copy[albumView.albumScopeKey]
                            albumView.offlineStarting = copy
                        }
                    }
                }

                BusyIndicator {
                    visible: albumView.loading
                    running: albumView.loading
                    Layout.alignment: Qt.AlignTop
                }
            }
        }

        // Error banner
        Label {
            visible: albumView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: albumView.errorMessage
            color: Theme.statusError
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        // Numbered Tracklist
        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: 2

            // Column headers
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.bottomMargin: Theme.spaceXs
                spacing: Theme.spaceMd

                Label {
                    Layout.preferredWidth: 28
                    horizontalAlignment: Text.AlignHCenter
                    text: "#"
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("TITLE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    text: qsTr("SOURCE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.preferredWidth: 46
                    horizontalAlignment: Text.AlignRight
                    text: qsTr("TIME")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            Rectangle {
                Layout.fillWidth: true
                height: 1
                color: Theme.borderSubtle
                Layout.bottomMargin: Theme.spaceXs
            }

            Repeater {
                model: tracklistModel

                delegate: TrackRow {
                    required property int index
                    required property var item
                    required trackNumber
                    required title
                    required artistName
                    required property string artistMbid
                    required durationMs
                    required durationText
                    required availabilityTier

                    Layout.fillWidth: true
                    rowIndex: index
                    showCover: false
                    showAlbum: false
                    isLiked: albumView.isTrackLiked(item)
                    isPinned: albumView.isTrackPinned(item)
                    albumMbid: albumView.albumMbid
                    recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                    trackKey: albumView.canonicalTrackKey(item)
                    isCurrent: typeof audioController !== "undefined" && audioController
                        && audioController.isCurrentTrack(trackKey, recordingMbid, artistName, title)
                    isCurrentPaused: typeof audioController !== "undefined" && audioController && !audioController.playing
                    downloadStatus: albumView.trackDownloadStatus(item)
                    downloadPercent: albumView.trackDownloadPercent(item)
                    downloadText: albumView.trackDownloadText(item)
                    partyModeActive: albumView.partyModeActive
                    partyIsHost: albumView.partyIsHost
                    onClicked: albumView.playTrackList(albumView.tracksList(), index, false)
                    onPlayRequested: albumView.playTrackList(albumView.tracksList(), index, false)
                    onArtistClicked: {
                        if (artistMbid.length > 0) {
                            albumView.openArtist(artistMbid)
                        }
                    }
                    onLikeToggled: albumView.toggleLikeTrack(item)
                    onPlayNextRequested: albumView.playNextTrack(item)
                    onAddToQueueRequested: albumView.addToQueueTrack(item)
                    onChooseStreamSourceRequested: albumView.chooseStreamSourceRequested(item)
                    onAddToPlaylistRequested: albumView.addToPlaylistRequested(item)
                    onPinOfflineRequested: albumView.pinOfflineRequested("track", albumView.canonicalTrackKey(item), [item])
                    onUnpinOfflineRequested: albumView.unpinOfflineRequested("track", albumView.canonicalTrackKey(item), albumView.canonicalTrackKey(item))
                    onStartRadioRequested: albumView.startRadioFromTrack(item)
                    onAddToPartyQueueRequested: albumView.addToPartyQueueRequested(item)
                    onPlayInPartyRequested: albumView.playInPartyRequested(item)
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }

    ContextMenuHelper {
        id: albumMenu
        objectName: "contextMenuAlbum"
        onActionTriggered: function(actionId) {
            if (actionId === "album_play_all") {
                albumView.playTrackList(albumView.tracksList(), 0, false)
            } else if (actionId === "album_shuffle") {
                albumView.playTrackList(albumView.tracksList(), 0, true)
            } else if (actionId === "album_play_next") {
                albumView.playNextListRequested(albumView.tracksList())
            } else if (actionId === "album_add_queue") {
                albumView.addAllToQueueRequested(albumView.tracksList())
            } else if (actionId === "album_offline") {
                if (albumView.isAlbumPinned) {
                    albumView.unpinOfflineRequested("album", albumView.albumMbid, "")
                } else {
                    albumView.pinOfflineRequested("album", albumView.albumMbid, albumView.tracksList())
                }
            } else if (actionId === "album_radio") {
                albumView.startRadioFromArtistRequested(albumView.artistMbid, albumView.artistName)
            } else if (actionId === "album_go_artist") {
                if (albumView.artistMbid.length > 0) albumView.openArtist(albumView.artistMbid)
            } else if (actionId === "album_copy_title") {
                albumMenu.copyViaCore("clipboard.album", {
                    album_mbid: albumView.albumMbid,
                    title: albumView.albumTitle,
                    artist_name: albumView.artistName,
                    field: "title"
                }, qsTr("Copied album title."))
            } else if (actionId === "album_copy_mbid") {
                albumMenu.copyViaCore("clipboard.album", {
                    album_mbid: albumView.albumMbid,
                    field: "mbid"
                }, qsTr("Copied MusicBrainz ID."))
            }
        }
    }
}
