import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 80: hashtag page.
//
// Lists every artist, album and track the local derived index knows for one tag.
// Go owns normalization, the index and every query; this view only renders the
// payload and routes the existing navigation/playback signals.
ScrollView {
    id: tagView

    contentWidth: availableWidth
    clip: true

    property string rawTag: ""
    property string tagKey: ""
    property string tagLabel: ""
    property bool loading: false
    property bool loaded: false
    property bool known: false
    property bool indexing: false
    property string errorMessage: ""
    property string errorCode: ""
    property string pendingRequestId: ""
    property int pageLimit: 50

    property int artistCount: 0
    property int albumCount: 0
    property int trackCount: 0
    property int totalCount: 0

    property var likedKeys: ({})
    property var pinnedTrackKeys: ({})
    property var localTrackStates: ({})

    readonly property bool bridgeReady: typeof coreBridge !== "undefined"
        && coreBridge !== null && coreBridge.coreConnected
    readonly property bool showInvalid: tagView.errorCode === "invalid_tag"
    readonly property bool showError: tagView.errorMessage.length > 0 && !tagView.showInvalid
    readonly property bool showEmpty: tagView.loaded && !tagView.showError && !tagView.showInvalid
        && !tagView.known
    readonly property bool showContent: tagView.loaded && tagView.known && !tagView.showError
    readonly property bool truncated: tagView.known
        && (tagView.artistCount > tagView.pageLimit
            || tagView.albumCount > tagView.pageLimit
            || tagView.trackCount > tagView.pageLimit)
    readonly property string displayTag: {
        var value = tagView.tagLabel.length > 0 ? tagView.tagLabel : tagView.rawTag
        return value.replace(/[\u0000-\u001F\u007F-\u009F\u202A-\u202E\u2066-\u2069]/g, "").slice(0, 64)
    }
    readonly property string countsText: tagView.known
        ? qsTr("%1 · %2 · %3")
            .arg(tagView.artistCountText)
            .arg(tagView.albumCountText)
            .arg(tagView.trackCountText)
        : ""
    readonly property string artistCountText: tagView.artistCount === 1
        ? qsTr("1 artist") : qsTr("%1 artists").arg(tagView.artistCount)
    readonly property string albumCountText: tagView.albumCount === 1
        ? qsTr("1 album") : qsTr("%1 albums").arg(tagView.albumCount)
    readonly property string trackCountText: tagView.trackCount === 1
        ? qsTr("1 track") : qsTr("%1 tracks").arg(tagView.trackCount)

    signal openArtist(string mbid, var hint)
    signal openAlbum(string mbid, var hint)
    signal openHashtag(string key)
    signal playTrack(var track)
    signal toggleLikeTrack(var track)
    signal playNextTrack(var track)
    signal addToQueueTrack(var track)
    signal chooseStreamSourceRequested(var track)
    signal addToPlaylistRequested(var track)
    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)
    signal startRadioFromTrack(var track)

    JsonListModel { id: artistsModel; objectName: "tagArtistsModel" }
    JsonListModel { id: albumsModel; objectName: "tagAlbumsModel" }
    JsonListModel { id: tracksModel; objectName: "tagTracksModel" }

    function resetState() {
        loading = false
        loaded = false
        known = false
        indexing = false
        errorMessage = ""
        errorCode = ""
        pendingRequestId = ""
        tagKey = ""
        tagLabel = ""
        artistCount = 0
        albumCount = 0
        trackCount = 0
        totalCount = 0
        artistsModel.clear()
        albumsModel.clear()
        tracksModel.clear()
    }

    function loadTag(raw) {
        var next = raw === undefined || raw === null ? "" : String(raw)
        if (next === tagView.rawTag && tagView.loaded && tagView.errorMessage.length === 0) return
        tagView.rawTag = next
        tagView.resetState()
        if (next.trim().length === 0) {
            tagView.loaded = true
            tagView.errorCode = "invalid_tag"
            tagView.errorMessage = qsTr("That tag is not valid.")
            return
        }
        if (!tagView.bridgeReady) {
            tagView.loaded = true
            tagView.errorMessage = qsTr("Tags are unavailable while the Go core is disconnected.")
            return
        }
        tagView.loading = true
        tagView.pendingRequestId = coreBridge.callAsyncParams("library.hashtags.page", {
            tag: next,
            limit: tagView.pageLimit
        })
    }

    function reload() {
        if (tagView.rawTag.length === 0) return
        if (tagView.pendingRequestId.length > 0) return
        var next = tagView.rawTag
        tagView.rawTag = ""
        tagView.loadTag(next)
    }

    function loadMore() {
        tagView.pageLimit = Math.min(tagView.pageLimit + 50, 200)
        tagView.reload()
    }

    function applyPage(data) {
        var tag = data && data.tag ? data.tag : ({})
        tagView.tagKey = tag.key ? String(tag.key) : ""
        tagView.tagLabel = tag.label ? String(tag.label) : ""
        tagView.known = tag.known === true
        tagView.artistCount = Number(tag.artist_count || 0)
        tagView.albumCount = Number(tag.album_count || 0)
        tagView.trackCount = Number(tag.track_count || 0)
        tagView.totalCount = Number(tag.total_count || 0)
        tagView.indexing = data && data.indexing === true
        artistsModel.setItems(data && data.artists ? data.artists : [])
        albumsModel.setItems(data && data.albums ? data.albums : [])
        tracksModel.setItems(data && data.tracks ? data.tracks : [])
        tagView.loading = false
        tagView.loaded = true
        tagView.errorCode = ""
        tagView.errorMessage = ""
        tagView.pendingRequestId = ""
    }

    function canonicalTrackKey(item) {
        if (!item) return ""
        if (item.track_key && String(item.track_key).length > 0) return String(item.track_key)
        if (item.recording_mbid && String(item.recording_mbid).length > 0) return String(item.recording_mbid)
        return ""
    }

    function isTrackLiked(item) {
        if (!item || !likedKeys) return false
        var key = canonicalTrackKey(item)
        if (key.length > 0 && likedKeys[key] === true) return true
        var mbid = item.recording_mbid ? String(item.recording_mbid) : ""
        return mbid.length > 0 && likedKeys[mbid] === true
    }

    function isTrackPinned(item) {
        if (!item || !pinnedTrackKeys) return false
        var key = canonicalTrackKey(item)
        if (key.length > 0 && pinnedTrackKeys[key] === true) return true
        var mbid = item.recording_mbid ? String(item.recording_mbid) : ""
        return mbid.length > 0 && pinnedTrackKeys[mbid] === true
    }

    function localStateFor(item) {
        if (!item || !localTrackStates) return ""
        var key = canonicalTrackKey(item)
        if (key.length > 0 && localTrackStates[key] !== undefined) return String(localTrackStates[key])
        var mbid = item.recording_mbid ? String(item.recording_mbid) : ""
        if (mbid.length > 0 && localTrackStates[mbid] !== undefined) return String(localTrackStates[mbid])
        return ""
    }

    function focusPrimary() {
        if (tagView.showContent) {
            if (tagArtistsList.count > 0 && tagArtistsList.focusFirst()) return true
            if (tagAlbumsList.count > 0 && tagAlbumsList.focusFirst()) return true
            if (tagTracksList.count > 0 && tagTracksList.focusFirst()) return true
        }
        if (tagViewRetryButton.visible) {
            tagViewRetryButton.forceActiveFocus()
            return true
        }
        return false
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method !== "library.hashtags.page" || requestId !== tagView.pendingRequestId) return
            if (!ok) {
                tagView.pendingRequestId = ""
                tagView.loading = false
                tagView.loaded = false
                tagView.errorCode = coreBridge.lastErrorCode ? String(coreBridge.lastErrorCode) : ""
                tagView.errorMessage = error
                return
            }
            tagView.applyPage(data)
        }

        function onCoreEvent(eventType) {
            if (eventType !== "hashtags.indexed") return
            if (tagView.rawTag.length === 0 || tagView.errorCode === "invalid_tag") return
            if (tagView.pendingRequestId.length > 0) return
            tagView.reload()
        }
    }

    ColumnLayout {
        width: tagView.availableWidth
        spacing: Theme.spaceLg

        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.topMargin: Theme.spaceLg
            spacing: Theme.spaceXs

            Label {
                objectName: "tagViewTitle"
                Layout.fillWidth: true
                text: "#" + tagView.displayTag
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXl
                font.bold: true
                elide: Text.ElideRight
                Accessible.role: Accessible.Heading
                Accessible.name: tagView.known
                    ? qsTr("Hashtag %1, %2 items").arg(tagView.displayTag).arg(tagView.totalCount)
                    : qsTr("Hashtag %1").arg(tagView.displayTag)
            }

            Label {
                objectName: "tagViewCounts"
                Layout.fillWidth: true
                visible: tagView.countsText.length > 0
                text: tagView.countsText
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }

            Label {
                objectName: "tagViewIndexingNotice"
                Layout.fillWidth: true
                visible: tagView.indexing
                text: qsTr("Indexing tags… results update as the library is scanned.")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.WordWrap
            }
        }

        // Invalid input is distinct from "no items for this tag".
        Rectangle {
            objectName: "tagViewInvalidState"
            visible: tagView.showInvalid
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: invalidColumn.implicitHeight + Theme.spaceLg
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle

            ColumnLayout {
                id: invalidColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("That tag is not valid.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    wrapMode: Text.WordWrap
                }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Tags are 2 to 48 letters or digits after #. Spaces, hyphens and underscores are ignored when matching.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.WordWrap
                }
            }
        }

        Rectangle {
            objectName: "tagViewEmptyState"
            visible: tagView.showEmpty
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: emptyColumn.implicitHeight + Theme.spaceLg
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle

            ColumnLayout {
                id: emptyColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("No items are tagged #%1 yet.").arg(tagView.displayTag)
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    wrapMode: Text.WordWrap
                }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Tags come from MusicBrainz genres and tags already stored on this device. Open an artist or album to index it.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.WordWrap
                }
            }
        }

        Rectangle {
            objectName: "tagViewErrorState"
            visible: tagView.showError
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: errorColumn.implicitHeight + Theme.spaceLg
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.statusError

            ColumnLayout {
                id: errorColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Could not load this tag.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }
                Label {
                    objectName: "tagViewErrorText"
                    Layout.fillWidth: true
                    text: tagView.errorMessage
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.WordWrap
                }
            }
        }

        Button {
            id: tagViewRetryButton
            objectName: "tagViewRetryButton"
            visible: tagView.showEmpty || tagView.showError
            Layout.leftMargin: Theme.spaceLg
            text: qsTr("Retry")
            Accessible.name: qsTr("Retry loading this tag")
            Accessible.description: qsTr("Re-reads the local tag index for this tag.")
            HoverToolTip { text: qsTr("Retry loading this tag") }
            onClicked: tagView.reload()
            background: Rectangle {
                radius: Theme.radiusPill
                color: tagViewRetryButton.hovered ? Theme.bgHover : Theme.bgSurface
                border.color: Theme.borderSubtle
            }
            contentItem: Label {
                text: tagViewRetryButton.text
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                leftPadding: Theme.spaceMd
                rightPadding: Theme.spaceMd
                verticalAlignment: Text.AlignVCenter
            }
        }

        // Artists
        ColumnLayout {
            visible: tagView.showContent && artistsModel.count > 0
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

            Item {
                objectName: "tagArtistsList"
                Layout.fillWidth: true
                implicitHeight: tagArtistsList.implicitHeight
                readonly property int count: tagArtistsList.count
                readonly property int currentIndex: tagArtistsList.currentIndex
                function focusFirst() { return tagArtistsList.focusFirst() }

                KeyboardList {
                    id: tagArtistsList
                    anchors.fill: parent
                    listId: "tagArtists"
                    region: "content"
                    accessibleTitle: qsTr("Artists tagged %1").arg(tagView.displayTag)
                    flickable: tagView.contentItem
                    count: artistsModel.count
                    itemAt: function(i) { return artistsModel.get(i) }
                    payloadAt: function(i) {
                        var it = artistsModel.get(i)
                        if (!it) return null
                        return { kind: "artist", itemId: String(it.mbid || ""), title: String(it.name || "") }
                    }
                    onActivated: function(i, it) {
                        if (it && it.mbid) tagView.openArtist(String(it.mbid), { title: String(it.name || "") })
                    }

                    Repeater {
                        objectName: "tagArtistsRepeater"
                        model: artistsModel

                        delegate: Rectangle {
                            required property int index
                            required property var item
                            required property string itemId
                            required property string title
                            required property string subtitle
                            required property string accentHex

                            objectName: "tagArtistRow_" + itemId
                            Layout.fillWidth: true
                            implicitHeight: 52
                            radius: Theme.radiusSm
                            color: (artistMouse.containsMouse
                                || (tagArtistsList.keyboardActive && tagArtistsList.currentIndex === index))
                                ? Theme.bgHover : "transparent"
                            Accessible.role: Accessible.Link
                            Accessible.name: qsTr("Artist %1, open artist").arg(title)
                            Accessible.description: qsTr("Opens the artist page for %1").arg(title)

                            Rectangle {
                                anchors.left: parent.left
                                anchors.verticalCenter: parent.verticalCenter
                                width: 36
                                height: 36
                                radius: 18
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle
                                Label {
                                    anchors.centerIn: parent
                                    text: (title && title.length > 0) ? title.charAt(0).toUpperCase() : "?"
                                    color: accentHex.length > 0 ? accentHex : Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }
                            }

                            ColumnLayout {
                                anchors.left: parent.left
                                anchors.leftMargin: 48
                                anchors.right: parent.right
                                anchors.verticalCenter: parent.verticalCenter
                                spacing: 2
                                Label {
                                    Layout.fillWidth: true
                                    text: title
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    elide: Text.ElideRight
                                }
                                Label {
                                    Layout.fillWidth: true
                                    visible: subtitle.length > 0
                                    text: subtitle
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }

                            MouseArea {
                                id: artistMouse
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: tagView.openArtist(itemId, { title: title, subtitle: subtitle, accent_hex: accentHex })
                            }
                        }
                    }
                }
            }
        }

        // Albums
        ColumnLayout {
            visible: tagView.showContent && albumsModel.count > 0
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

            Item {
                objectName: "tagAlbumsList"
                Layout.fillWidth: true
                implicitHeight: tagAlbumsList.implicitHeight
                readonly property int count: tagAlbumsList.count
                readonly property int currentIndex: tagAlbumsList.currentIndex
                function focusFirst() { return tagAlbumsList.focusFirst() }

                KeyboardList {
                    id: tagAlbumsList
                    anchors.fill: parent
                    listId: "tagAlbums"
                    region: "content"
                    accessibleTitle: qsTr("Albums tagged %1").arg(tagView.displayTag)
                    flickable: tagView.contentItem
                    count: albumsModel.count
                    itemAt: function(i) { return albumsModel.get(i) }
                    payloadAt: function(i) {
                        var it = albumsModel.get(i)
                        if (!it) return null
                        return { kind: "album", itemId: String(it.release_group_mbid || ""), title: String(it.title || "") }
                    }
                    onActivated: function(i, it) {
                        if (it && it.release_group_mbid) {
                            tagView.openAlbum(String(it.release_group_mbid), {
                                title: String(it.title || ""),
                                artist_name: String(it.artist_name || ""),
                                cover_thumb_path: String(it.cover_thumb_path || ""),
                                accent_hex: String(it.accent_hex || "")
                            })
                        }
                    }

                    Repeater {
                        objectName: "tagAlbumsRepeater"
                        model: albumsModel

                        delegate: Rectangle {
                            required property int index
                            required property var item
                            required property string itemId
                            required property string title
                            required property string artistName
                            required property string coverUrl
                            required property string accentHex

                            objectName: "tagAlbumRow_" + itemId
                            Layout.fillWidth: true
                            implicitHeight: 58
                            radius: Theme.radiusSm
                            color: (albumMouse.containsMouse
                                || (tagAlbumsList.keyboardActive && tagAlbumsList.currentIndex === index))
                                ? Theme.bgHover : "transparent"
                            Accessible.role: Accessible.Link
                            Accessible.name: artistName.length > 0
                                ? qsTr("Album %1 by %2, open album").arg(title).arg(artistName)
                                : qsTr("Album %1, open album").arg(title)
                            Accessible.description: qsTr("Opens the album page for %1").arg(title)

                            Rectangle {
                                anchors.left: parent.left
                                anchors.verticalCenter: parent.verticalCenter
                                width: 42
                                height: 42
                                radius: Theme.radiusSm
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle
                                clip: true
                                Image {
                                    anchors.fill: parent
                                    source: coverUrl
                                    fillMode: Image.PreserveAspectCrop
                                    visible: status === Image.Ready
                                }
                            }

                            ColumnLayout {
                                anchors.left: parent.left
                                anchors.leftMargin: 54
                                anchors.right: parent.right
                                anchors.verticalCenter: parent.verticalCenter
                                spacing: 2
                                Label {
                                    Layout.fillWidth: true
                                    text: title
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    elide: Text.ElideRight
                                }
                                Label {
                                    Layout.fillWidth: true
                                    visible: artistName.length > 0
                                    text: artistName
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }

                            MouseArea {
                                id: albumMouse
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: tagView.openAlbum(itemId, {
                                    title: title,
                                    artist_name: artistName,
                                    cover_thumb_path: String(item.cover_thumb_path || ""),
                                    accent_hex: accentHex
                                })
                            }
                        }
                    }
                }
            }
        }

        // Tracks
        ColumnLayout {
            visible: tagView.showContent && tracksModel.count > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Tracks")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Item {
                objectName: "tagTracksList"
                Layout.fillWidth: true
                implicitHeight: tagTracksList.implicitHeight
                readonly property int count: tagTracksList.count
                readonly property int currentIndex: tagTracksList.currentIndex
                function focusFirst() { return tagTracksList.focusFirst() }

                KeyboardList {
                    id: tagTracksList
                    anchors.fill: parent
                    listId: "tagTracks"
                    region: "content"
                    accessibleTitle: qsTr("Tracks tagged %1").arg(tagView.displayTag)
                    flickable: tagView.contentItem
                    count: tracksModel.count
                    itemAt: function(i) { return tracksModel.get(i) }
                    payloadAt: function(i) {
                        var it = tracksModel.get(i)
                        if (!it) return null
                        return {
                            kind: "track",
                            track: it,
                            trackKey: tagView.canonicalTrackKey(it),
                            title: it.title ? String(it.title) : "",
                            artist: it.artist_name ? String(it.artist_name) : ""
                        }
                    }
                    onActivated: function(i, it) {
                        if (it) tagView.playTrack(it)
                    }
                    onMenuRequested: function(i, it, rowItem) {
                        if (rowItem && typeof rowItem.openTrackMenu === "function") {
                            rowItem.openTrackMenu(rowItem.width / 2, rowItem.height / 2)
                        }
                    }

                    Repeater {
                        model: tracksModel

                        delegate: TrackRow {
                            objectName: "tagTrackRow"
                            Accessible.name: artistName.length > 0
                                ? qsTr("%1 by %2, play track").arg(title).arg(artistName)
                                : qsTr("%1, play track").arg(title)
                            required property int index
                            required property var item
                            required property string title
                            required property string artistName
                            required property string artistMbid
                            required property string albumTitle
                            required property string albumMbid
                            required property string coverUrl
                            required property int durationMs
                            required property string durationText
                            required property string availabilityTier

                            Layout.fillWidth: true
                            rowIndex: index
                            trackNumber: index + 1
                            showCover: true
                            showAlbum: true
                            showHashtags: false
                            keyboardFocused: tagTracksList.keyboardActive && tagTracksList.currentIndex === index
                            selected: tagTracksList.currentIndex === index
                            isLiked: tagView.isTrackLiked(item)
                            isPinned: tagView.isTrackPinned(item)
                            localState: tagView.localStateFor(item)
                            recordingMbid: item && item.recording_mbid ? String(item.recording_mbid) : ""
                            trackKey: tagView.canonicalTrackKey(item)
                            onClicked: {
                                tagTracksList.focusIndex(index)
                                tagView.playTrack(item)
                            }
                            onPlayRequested: tagView.playTrack(item)
                            onArtistClicked: {
                                if (artistMbid.length > 0) tagView.openArtist(artistMbid, null)
                            }
                            onLikeToggled: tagView.toggleLikeTrack(item)
                            onPlayNextRequested: tagView.playNextTrack(item)
                            onAddToQueueRequested: tagView.addToQueueTrack(item)
                            onChooseStreamSourceRequested: tagView.chooseStreamSourceRequested(item)
                            onAddToPlaylistRequested: tagView.addToPlaylistRequested(item)
                            onPinOfflineRequested: tagView.pinOfflineRequested("track", tagView.canonicalTrackKey(item), [item])
                            onUnpinOfflineRequested: tagView.unpinOfflineRequested("track", tagView.canonicalTrackKey(item), tagView.canonicalTrackKey(item))
                            onStartRadioRequested: tagView.startRadioFromTrack(item)
                            onOpenAlbumRequested: function(mbid, hint) { if (mbid.length > 0) tagView.openAlbum(mbid, hint) }
                            onOpenArtistRequested: function(mbid, hint) { if (mbid.length > 0) tagView.openArtist(mbid, hint) }
                        }
                    }
                }
            }
        }

        Button {
            id: tagViewLoadMore
            objectName: "tagViewLoadMore"
            visible: tagView.showContent && tagView.truncated
            Layout.leftMargin: Theme.spaceLg
            Layout.topMargin: Theme.spaceSm
            Layout.bottomMargin: Theme.spaceLg
            text: qsTr("Load more")
            Accessible.name: qsTr("Load more tagged items")
            Accessible.description: qsTr("Adds 50 more items to each group on this tag page.")
            HoverToolTip { text: qsTr("Load more tagged items") }
            onClicked: tagView.loadMore()
            background: Rectangle {
                radius: Theme.radiusPill
                color: tagViewLoadMore.hovered ? Theme.bgHover : Theme.bgSurface
                border.color: Theme.borderSubtle
            }
            contentItem: Label {
                text: tagViewLoadMore.text
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                leftPadding: Theme.spaceMd
                rightPadding: Theme.spaceMd
                verticalAlignment: Text.AlignVCenter
            }
        }
    }
}
