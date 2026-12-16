import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: queuePanel

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null

    property var pinnedTrackKeys: ({})
    property bool partyActive: false
    property string keyboardRegion: "drawer"
    property string listIdPrefix: ""

    function focusFirst() {
        if (queueManualList.focusFirst()) return true
        if (queueUpNextList.focusFirst()) return true
        return false
    }

    function modelItemAt(modelObj, idx) {
        if (!modelObj || idx < 0) return null
        if (typeof modelObj.get === "function") return modelObj.get(idx)
        return null
    }

    // Menu target: the row that opened the menu (identity is carried in the
    // track map, never as an index, for async actions).
    property string menuSection: "manual"
    property int menuIndex: -1
    property int menuCount: 0
    property var menuTrack: null

    // UI Milestone 65: save the whole queue as a playlist.
    property string saveName: ""
    property bool saveIncludeCurrent: true
    property var saveFolders: []
    property string saveFolderId: ""
    property string saveFoldersRequestId: ""
    property string saveRequestId: ""
    property string saveStatus: ""

    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)

    function reorderManualQueue(fromIndex, toIndex) {
        if (!hasCtrl) return
        var count = audioController.manualQueueCount
        if (count <= 1) return
        var from = Math.max(0, Math.min(count - 1, fromIndex))
        var to = Math.max(0, Math.min(count - 1, toIndex))
        if (from === to) return
        audioController.moveQueueItem(from, to)
    }

    readonly property int focusedManualIndex: (queueManualList && queueManualList.keyboardActive)
        ? queueManualList.currentIndex : -1

    function moveFocused(delta) {
        if (focusedManualIndex < 0) return
        reorderManualQueue(focusedManualIndex, focusedManualIndex + delta)
    }

    function saveFolderOptions() {
        var out = [{ id: "", label: qsTr("Top level") }]
        for (var i = 0; i < (saveFolders ? saveFolders.length : 0); ++i) {
            out.push({ id: String(saveFolders[i].id), label: String(saveFolders[i].name) })
        }
        return out
    }

    function openSaveQueueDialog() {
        saveName = qsTr("Queue — %1").arg(Qt.formatDateTime(new Date(), "yyyy-MM-dd HH:mm"))
        saveIncludeCurrent = true
        saveFolderId = ""
        saveStatus = ""
        saveFolders = []
        saveQueueDialog.open()
        if (hasBridge && coreBridge.coreConnected) {
            saveFoldersRequestId = coreBridge.callAsyncParams("library.folders.list", {})
        }
    }

    function confirmSaveQueue() {
        if (!hasBridge || !coreBridge.coreConnected) {
            saveStatus = qsTr("Not connected to the music core.")
            return
        }
        var tracks = hasCtrl ? audioController.queueSnapshot(saveIncludeCurrent) : []
        if (tracks.length === 0) {
            saveStatus = qsTr("Your queue is empty. Queue something first.")
            return
        }
        saveStatus = qsTr("Saving…")
        saveRequestId = coreBridge.callAsyncParams("playback.queue.saveAsPlaylist", {
            name: saveName.trim(),
            description: "",
            folder_id: saveFolderId,
            tracks: tracks
        })
    }

    function trackKeyFor(track) {
        if (!track) return ""
        if (track.track_key && String(track.track_key).length > 0) return String(track.track_key)
        if (track.recording_mbid && String(track.recording_mbid).length > 0) return String(track.recording_mbid)
        var a = track.artist_name ? String(track.artist_name).toLowerCase().trim() : ""
        var t = track.title ? String(track.title).toLowerCase().trim() : ""
        return "track:" + a + "|" + t
    }

    function isPinnedTrack(track) {
        var key = trackKeyFor(track)
        if (key.length === 0) return false
        return queuePanel.pinnedTrackKeys && queuePanel.pinnedTrackKeys[key] === true
    }

    function openManualMenu(anchor, x, y, index, track, count) {
        queuePanel.menuSection = "manual"
        queuePanel.menuIndex = index
        queuePanel.menuCount = count
        queuePanel.menuTrack = track
        queueMenu.openFor(anchor, MenuActions.queueManual({
            index: index, count: count, track: track,
            isPinned: isPinnedTrack(track), partyActive: queuePanel.partyActive
        }), x, y)
    }

    function openUpNextMenu(anchor, x, y, index, track) {
        queuePanel.menuSection = "upnext"
        queuePanel.menuIndex = index
        queuePanel.menuCount = 0
        queuePanel.menuTrack = track
        queueMenu.openFor(anchor, MenuActions.queueUpNext({ index: index, track: track }), x, y)
    }

    contentWidth: availableWidth
    clip: true

    ColumnLayout {
        width: queuePanel.availableWidth
        spacing: Theme.spaceMd

        // UI M94: Active Auto-Radio context, provider attribution and mode selector.
        Rectangle {
            visible: queuePanel.hasCtrl && audioController.radioActive
            Layout.fillWidth: true
            implicitHeight: radioHeaderCol.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.accent
            border.width: 1

            ColumnLayout {
                id: radioHeaderCol
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Icon {
                        name: "radio_button_checked"
                        size: Theme.iconXs
                        color: Theme.accent
                    }

                    Label {
                        Layout.fillWidth: true
                        text: queuePanel.hasCtrl && audioController.radioSeedLabel.length > 0
                            ? audioController.radioSeedLabel
                            : qsTr("Auto-Radio")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                        elide: Text.ElideRight
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: queuePanel.hasCtrl && audioController.radioProvidersSummary.length > 0
                    text: visible ? qsTr("via %1").arg(audioController.radioProvidersSummary) : ""
                    color: Theme.textMuted
                    font.pixelSize: 10
                    elide: Text.ElideRight
                }

                Label {
                    Layout.fillWidth: true
                    visible: queuePanel.hasCtrl && audioController.radioDegraded
                    text: {
                        if (!queuePanel.hasCtrl) return ""
                        if (audioController.radioWarning.length > 0) return audioController.radioWarning
                        return qsTr("Radio is using a local fallback.")
                    }
                    color: Theme.statusWarning
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Button {
                        objectName: "queueRadioModeFocused"
                        Layout.fillWidth: true
                        text: qsTr("Focused")
                        Accessible.name: qsTr("Focused radio mode")
                        Accessible.description: qsTr("Stay close to the seed artist and top neighbors.")
                        onClicked: if (queuePanel.hasCtrl) audioController.setRadioMode("focused")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: queuePanel.hasCtrl && audioController.radioMode === "focused"
                                ? Theme.tintColor(Theme.accent, 0.25)
                                : (parent.hovered ? Theme.bgHover : "transparent")
                            border.color: queuePanel.hasCtrl && audioController.radioMode === "focused" ? Theme.accent : Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: RowLayout {
                            spacing: 4
                            Icon { name: "radio_button_checked"; size: Theme.iconXs; color: Theme.textPrimary }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Focused")
                                color: Theme.textPrimary
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }
                        }
                        HoverToolTip { text: qsTr("Stay close to the seed artist and top neighbors") }
                    }

                    Button {
                        objectName: "queueRadioModeBalanced"
                        Layout.fillWidth: true
                        text: qsTr("Balanced")
                        Accessible.name: qsTr("Balanced radio mode")
                        Accessible.description: qsTr("Mix seed neighbors with second-hop artists.")
                        onClicked: if (queuePanel.hasCtrl) audioController.setRadioMode("balanced")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: queuePanel.hasCtrl && audioController.radioMode === "balanced"
                                ? Theme.tintColor(Theme.accent, 0.25)
                                : (parent.hovered ? Theme.bgHover : "transparent")
                            border.color: queuePanel.hasCtrl && audioController.radioMode === "balanced" ? Theme.accent : Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: RowLayout {
                            spacing: 4
                            Icon { name: "radio_button_checked"; size: Theme.iconXs; color: Theme.textPrimary }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Balanced")
                                color: Theme.textPrimary
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }
                        }
                        HoverToolTip { text: qsTr("Mix seed neighbors with second-hop artists") }
                    }

                    Button {
                        objectName: "queueRadioModeDiscovery"
                        Layout.fillWidth: true
                        text: qsTr("Discovery")
                        Accessible.name: qsTr("Discovery radio mode")
                        Accessible.description: qsTr("Explore wider second-hop artists for more variety.")
                        onClicked: if (queuePanel.hasCtrl) audioController.setRadioMode("discovery")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: queuePanel.hasCtrl && audioController.radioMode === "discovery"
                                ? Theme.tintColor(Theme.accent, 0.25)
                                : (parent.hovered ? Theme.bgHover : "transparent")
                            border.color: queuePanel.hasCtrl && audioController.radioMode === "discovery" ? Theme.accent : Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: RowLayout {
                            spacing: 4
                            Icon { name: "radio_button_checked"; size: Theme.iconXs; color: Theme.textPrimary }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Discovery")
                                color: Theme.textPrimary
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }
                        }
                        HoverToolTip { text: qsTr("Explore wider second-hop artists for more variety") }
                    }
                }
            }
        }

        // Now Playing section
        ColumnLayout {
            visible: queuePanel.hasCtrl && audioController.hasCurrentTrack
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Label {
                text: qsTr("Now Playing")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.bold: true
            }

            Rectangle {
                Layout.fillWidth: true
                implicitHeight: nowPlayingCol.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.bgElevated
                border.color: Theme.accent
                border.width: 1

                ColumnLayout {
                    id: nowPlayingCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    spacing: 4

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs
                        // UI Milestone 18: nowPlayingActive is the highlight gate (Stop clears
                        // it while the retained track text stays); `paused` is authoritative
                        // and is never derived from !playing.
                        NowPlayingIndicator {
                            active: queuePanel.hasCtrl && audioController.hasCurrentTrack && audioController.nowPlayingActive
                            paused: queuePanel.hasCtrl && audioController.paused
                            // Stop clears the highlight but keeps the retained track text below.
                            visible: queuePanel.hasCtrl && audioController.hasCurrentTrack && audioController.nowPlayingActive
                        }
                        Label {
                            Layout.fillWidth: true
                            text: queuePanel.hasCtrl && audioController.currentTrack.title
                                ? audioController.currentTrack.title
                                : ""
                            color: Theme.accent
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                            elide: Text.ElideRight
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: queuePanel.hasCtrl && audioController.currentTrack.artist_name
                            ? audioController.currentTrack.artist_name
                            : ""
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideRight
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs

                        VisibilityBadge {
                            visibilityMode: queuePanel.hasCtrl ? audioController.streamVisibility : ""
                            seeders: queuePanel.hasCtrl ? audioController.streamSeeders : -1
                            compact: true
                        }

                        Label {
                            objectName: "queueActiveQualityOriginLabel"
                            readonly property string qualityText: queuePanel.hasCtrl
                                ? Theme.formatAudioQuality(
                                      audioController.streamCodec,
                                      audioController.streamBitrateKbps,
                                      audioController.streamSampleRateHz,
                                      audioController.streamBitDepth,
                                      true)
                                : ""
                            readonly property string originText: queuePanel.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                                ? Theme.formatStreamOrigin(
                                      audioController.streamTier,
                                      audioController.streamProviderName,
                                      audioController.streamSourceLabel,
                                      audioController.streamDelivery,
                                      audioController.streamProviderKind,
                                      audioController.streamGroupName,
                                      audioController.streamDebridProviderName,
                                      true)
                                : ""
                            readonly property string summaryText: {
                                var parts = []
                                if (qualityText.length > 0) parts.push(qualityText)
                                if (originText.length > 0) parts.push(originText)
                                return parts.join(" • ")
                            }
                            Layout.fillWidth: true
                            visible: summaryText.length > 0
                            text: summaryText
                            color: Theme.textMuted
                            font.pixelSize: 10
                            font.bold: true
                            elide: Text.ElideRight
                        }
                    }
                }
            }
        }

        // Next in Queue (user-enqueued tracks with reorder & remove)
        ColumnLayout {
            visible: queuePanel.hasCtrl && audioController.manualQueueCount > 0
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            RowLayout {
                Layout.fillWidth: true

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Next in Queue")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Button {
                    id: saveQueueBtn
                    objectName: "queueSaveAsPlaylistButton"
                    text: qsTr("Save as playlist…")
                    enabled: queuePanel.hasCtrl && audioController.queueCount > 0
                    Accessible.name: qsTr("Save the play queue as a playlist")
                    Accessible.description: qsTr("Copies the current, upcoming and queued tracks into a new playlist")
                    onClicked: queuePanel.openSaveQueueDialog()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: saveQueueBtn.hovered ? Theme.bgHover : "transparent"
                    }
                    contentItem: Label {
                        text: saveQueueBtn.text
                        color: saveQueueBtn.enabled ? Theme.accent : Theme.textMuted
                        font.pixelSize: 11
                        leftPadding: 6
                        rightPadding: 6
                    }
                    HoverToolTip {
                        text: qsTr("Save the current and upcoming tracks as a playlist")
                    }
                }

                Button {
                    id: clearQueueBtn
                    objectName: "queueClearButton"
                    text: qsTr("Clear")
                    Accessible.name: qsTr("Clear the play queue")
                    Accessible.description: qsTr("This empties Next in Queue; the current track keeps playing")
                    onClicked: if (queuePanel.hasCtrl) audioController.clearManualQueue()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: clearQueueBtn.hovered ? Theme.bgHover : "transparent"
                    }
                    contentItem: Label {
                        text: clearQueueBtn.text
                        color: Theme.textSecondary
                        font.pixelSize: 11
                        leftPadding: 6
                        rightPadding: 6
                    }

                    HoverToolTip {
                        text: qsTr("Remove every track from the play queue")
                    }
                }
            }

            KeyboardList {
                id: queueManualList
                Layout.fillWidth: true
                listId: queuePanel.listIdPrefix + "queueManual"
                region: queuePanel.keyboardRegion
                accessibleTitle: qsTr("Next in Queue")
                flickable: queuePanel.contentItem
                spacing: Theme.spaceXs
                count: queuePanel.hasCtrl ? audioController.manualQueueCount : 0
                itemAt: function(i) {
                    return queuePanel.hasCtrl ? queuePanel.modelItemAt(audioController.manualQueueModel, i) : null
                }
                payloadAt: function(i) {
                    var it = queuePanel.hasCtrl ? queuePanel.modelItemAt(audioController.manualQueueModel, i) : null
                    if (!it) return null
                    return {
                        kind: "track",
                        track: it,
                        trackKey: queuePanel.trackKeyFor(it),
                        title: it.title ? String(it.title) : "",
                        artist: it.artist_name ? String(it.artist_name) : ""
                    }
                }
                onActivated: function(i, it) {
                    if (queuePanel.hasCtrl) audioController.playQueueItem(i)
                }
                onMenuRequested: function(i, it, rowItem) {
                    if (!rowItem) return
                    queuePanel.openManualMenu(rowItem, rowItem.width / 2, rowItem.height / 2, i, it,
                        queuePanel.hasCtrl ? audioController.manualQueueCount : 0)
                }

                Repeater {
                    model: queuePanel.hasCtrl ? audioController.manualQueueModel : null

                    delegate: Rectangle {
                        id: qRow
                        required property int index
                        required property var item
                        required property string title
                        required property string artistName
                        required property string trackKey

                        // UI Milestone 18: shared reactive identity for the queue row.
                        NowPlayingScope {
                            id: qNowPlaying
                            trackKey: qRow.trackKey
                            recordingMbid: qRow.item && qRow.item.recording_mbid ? String(qRow.item.recording_mbid) : ""
                            artistName: qRow.artistName
                            title: qRow.title
                        }

                        readonly property bool isCurrent: qNowPlaying.isCurrent
                        readonly property bool keyboardFocused: queueManualList.keyboardActive && queueManualList.currentIndex === qRow.index
                        readonly property bool selected: queueManualList.currentIndex === qRow.index
                        readonly property string accessibleName: qRow.artistName.length > 0
                            ? (qRow.title + ", " + qRow.artistName) : qRow.title

                        Layout.fillWidth: true
                        implicitHeight: 46
                        radius: Theme.radiusSm
                        color: qRow.isCurrent ? Theme.tintColor(Theme.accent, 0.10)
                            : (qRow.keyboardFocused ? Theme.bgHover : Theme.bgElevated)
                        border.width: qRow.isCurrent ? 1 : 0
                        border.color: Theme.accent

                        Accessible.role: Accessible.ListItem
                        Accessible.name: qRow.accessibleName
                        Accessible.selected: qRow.selected

                        FocusRing {
                            focused: qRow.keyboardFocused
                            selected: qRow.selected
                            radius: qRow.radius
                        }

                        MouseArea {
                            anchors.fill: parent
                            acceptedButtons: Qt.LeftButton | Qt.RightButton
                            onClicked: function(mouse) {
                                queueManualList.focusIndex(qRow.index)
                                if (mouse.button === Qt.RightButton) {
                                    queuePanel.openManualMenu(qRow, mouse.x, mouse.y, qRow.index, qRow.item,
                                        queuePanel.hasCtrl ? audioController.manualQueueCount : 0)
                                }
                            }
                            onDoubleClicked: {
                                if (queuePanel.hasCtrl) audioController.playQueueItem(qRow.index)
                            }
                        }

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: Theme.spaceSm
                            anchors.rightMargin: Theme.spaceXs
                            spacing: 4

                            // UI Milestone 65: drag handle. Up/Down buttons and the
                            // context menu remain the accessible reorder path.
                            Item {
                                objectName: "queueDragHandle_" + qRow.index
                                Layout.preferredWidth: 16
                                Layout.preferredHeight: 22
                                Accessible.ignored: true

                                Rectangle {
                                    id: queueDragProxy
                                    width: 16
                                    height: 22
                                    radius: 3
                                    color: Theme.tintColor(Theme.accent, 0.35)
                                    visible: queueDragArea.drag.active
                                    z: 100
                                }

                                Icon {
                                    anchors.centerIn: parent
                                    name: "drag_indicator"
                                    size: Theme.iconXs
                                    color: Theme.textMuted
                                }

                                MouseArea {
                                    id: queueDragArea
                                    anchors.fill: parent
                                    cursorShape: Qt.SizeVerCursor
                                    drag.target: queueDragProxy
                                    drag.axis: Drag.YAxis
                                    onReleased: {
                                        var steps = Math.round(queueDragProxy.y / 50)
                                        queueDragProxy.y = 0
                                        queuePanel.reorderManualQueue(qRow.index, qRow.index + steps)
                                    }
                                }
                            }

                            NowPlayingIndicator {
                                Layout.preferredWidth: 16
                                Layout.preferredHeight: 16
                                visible: qRow.isCurrent
                                active: qRow.isCurrent
                                paused: qNowPlaying.isPaused
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 1

                                Label {
                                    Layout.fillWidth: true
                                    text: qRow.title
                                    color: qRow.isCurrent ? Theme.accent : Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: qRow.artistName
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                    elide: Text.ElideRight
                                }
                            }

                            ToolButton {
                                objectName: "queueRowMoveUpButton"
                                implicitWidth: 22
                                implicitHeight: 22
                                Accessible.name: qsTr("Move up in queue")
                                enabled: qRow.index > 0
                                onClicked: if (queuePanel.hasCtrl) audioController.moveQueueItem(qRow.index, qRow.index - 1)
                                contentItem: Icon {
                                    name: "arrow_upward"
                                    size: Theme.iconXs
                                    color: parent.enabled ? Theme.textSecondary : Theme.textMuted
                                }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Move this track up in the queue") }
                            }

                            ToolButton {
                                objectName: "queueRowMoveDownButton"
                                implicitWidth: 22
                                implicitHeight: 22
                                Accessible.name: qsTr("Move down in queue")
                                enabled: queuePanel.hasCtrl && qRow.index + 1 < audioController.manualQueueCount
                                onClicked: if (queuePanel.hasCtrl) audioController.moveQueueItem(qRow.index, qRow.index + 1)
                                contentItem: Icon {
                                    name: "arrow_downward"
                                    size: Theme.iconXs
                                    color: parent.enabled ? Theme.textSecondary : Theme.textMuted
                                }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Move this track down in the queue") }
                            }

                            ToolButton {
                                objectName: "queueRowRemoveButton"
                                implicitWidth: 22
                                implicitHeight: 22
                                text: "×"
                                Accessible.name: qsTr("Remove from queue")
                                Accessible.description: qsTr("Removes this track from Next in Queue; the current track keeps playing")
                                onClicked: if (queuePanel.hasCtrl) audioController.removeFromQueue(qRow.index)
                                contentItem: Label {
                                    text: parent.text
                                    color: Theme.statusError
                                    font.pixelSize: 13
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Remove this track from the queue") }
                            }

                            ToolButton {
                                objectName: "queueRowMenuButton"
                                implicitWidth: 22
                                implicitHeight: 22
                                Accessible.name: qsTr("Queue actions")
                                onClicked: queuePanel.openManualMenu(qRow, width, height, qRow.index, qRow.item,
                                    queuePanel.hasCtrl ? audioController.manualQueueCount : 0)
                                contentItem: Icon {
                                    name: "more_vert"
                                    size: Theme.iconSm
                                    color: Theme.textSecondary
                                }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Queue actions") }
                            }
                        }
                    }
                }
            }
        }

        // Next Up (remaining context tracks)
        ColumnLayout {
            visible: queuePanel.hasCtrl && audioController.upNextCount > 0
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Label {
                text: qsTr("Next Up")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.bold: true
            }

            KeyboardList {
                id: queueUpNextList
                Layout.fillWidth: true
                listId: queuePanel.listIdPrefix + "queueUpNext"
                region: queuePanel.keyboardRegion
                accessibleTitle: qsTr("Next Up")
                flickable: queuePanel.contentItem
                spacing: Theme.spaceXs
                count: queuePanel.hasCtrl ? audioController.upNextCount : 0
                itemAt: function(i) {
                    return queuePanel.hasCtrl ? queuePanel.modelItemAt(audioController.upNextModel, i) : null
                }
                payloadAt: function(i) {
                    var it = queuePanel.hasCtrl ? queuePanel.modelItemAt(audioController.upNextModel, i) : null
                    if (!it) return null
                    return {
                        kind: "track",
                        track: it,
                        trackKey: queuePanel.trackKeyFor(it),
                        title: it.title ? String(it.title) : "",
                        artist: it.artist_name ? String(it.artist_name) : ""
                    }
                }
                onActivated: function(i, it) {
                    if (queuePanel.hasCtrl) audioController.jumpToUpNext(i)
                }
                onMenuRequested: function(i, it, rowItem) {
                    if (!rowItem) return
                    queuePanel.openUpNextMenu(rowItem, rowItem.width / 2, rowItem.height / 2, i, it)
                }

                Repeater {
                    model: queuePanel.hasCtrl ? audioController.upNextModel : null

                    delegate: Rectangle {
                        id: upRow
                        required property int index
                        required property var item
                        required property string title
                        required property string artistName
                        required property string durationText
                        required property string trackKey

                        // UI Milestone 18: shared reactive identity for the up-next row.
                        NowPlayingScope {
                            id: upNowPlaying
                            trackKey: upRow.trackKey
                            recordingMbid: upRow.item && upRow.item.recording_mbid ? String(upRow.item.recording_mbid) : ""
                            artistName: upRow.artistName
                            title: upRow.title
                        }

                        readonly property bool isCurrent: upNowPlaying.isCurrent
                        readonly property bool keyboardFocused: queueUpNextList.keyboardActive && queueUpNextList.currentIndex === upRow.index
                        readonly property bool selected: queueUpNextList.currentIndex === upRow.index
                        readonly property string accessibleName: {
                            var parts = []
                            if (upRow.title.length > 0) parts.push(upRow.title)
                            if (upRow.artistName.length > 0) parts.push(upRow.artistName)
                            if (upRow.durationText.length > 0) parts.push(upRow.durationText)
                            return parts.join(", ")
                        }

                        Layout.fillWidth: true
                        implicitHeight: 44
                        radius: Theme.radiusSm
                        color: upRow.isCurrent ? Theme.tintColor(Theme.accent, 0.10)
                            : ((upMouse.containsMouse || upRow.keyboardFocused) ? Theme.bgHover : "transparent")
                        border.width: upRow.isCurrent ? 1 : 0
                        border.color: Theme.accent

                        Accessible.role: Accessible.ListItem
                        Accessible.name: upRow.accessibleName
                        Accessible.selected: upRow.selected

                        FocusRing {
                            focused: upRow.keyboardFocused
                            selected: upRow.selected
                            radius: upRow.radius
                        }

                        MouseArea {
                            id: upMouse
                            anchors.fill: parent
                            hoverEnabled: true
                            acceptedButtons: Qt.LeftButton | Qt.RightButton
                            cursorShape: Qt.PointingHandCursor
                            onClicked: function(mouse) {
                                queueUpNextList.focusIndex(upRow.index)
                                if (mouse.button !== Qt.LeftButton) return
                                if (queuePanel.hasCtrl) audioController.jumpToUpNext(upRow.index)
                            }
                            onPressAndHold: function(mouse) {
                                queuePanel.openUpNextMenu(upRow, mouse.x, mouse.y, upRow.index, upRow.item)
                            }
                            onPressed: function(mouse) {
                                if (mouse.button === Qt.RightButton) {
                                    queuePanel.openUpNextMenu(upRow, mouse.x, mouse.y, upRow.index, upRow.item)
                                }
                            }
                        }

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: Theme.spaceSm
                            anchors.rightMargin: Theme.spaceSm
                            spacing: Theme.spaceSm

                            NowPlayingIndicator {
                                Layout.preferredWidth: 16
                                Layout.preferredHeight: 16
                                visible: upRow.isCurrent
                                active: upRow.isCurrent
                                paused: upNowPlaying.isPaused
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 1

                                Label {
                                    Layout.fillWidth: true
                                    text: upRow.title
                                    color: upRow.isCurrent ? Theme.accent : Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: upRow.artistName
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                    elide: Text.ElideRight
                                }
                            }

                            Label {
                                text: upRow.durationText
                                color: Theme.textMuted
                                font.pixelSize: 10
                            }
                        }
                    }
                }
            }
        }

        // Empty state
        ColumnLayout {
            visible: !(queuePanel.hasCtrl && (audioController.hasCurrentTrack || audioController.queueCount > 0))
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceLg
            spacing: Theme.spaceXs

            Label {
                Layout.fillWidth: true
                text: qsTr("Your queue is empty")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
            }

            Label {
                Layout.fillWidth: true
                text: qsTr("Play any album, playlist, or track — or use 'Add to Queue' from a track menu.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }
    }

    ContextMenuHelper {
        id: queueMenu
        objectName: "contextMenuQueue"
        onActionTriggered: function(actionId) {
            if (!queuePanel.hasCtrl) return
            var track = queuePanel.menuTrack
            var key = queuePanel.trackKeyFor(track)
            if (actionId === "queue_play_now") {
                if (queuePanel.menuSection === "manual") audioController.playQueueItem(queuePanel.menuIndex)
                else audioController.jumpToUpNext(queuePanel.menuIndex)
            } else if (actionId === "queue_move_top") {
                if (queuePanel.menuSection === "manual") audioController.moveQueueItemToTop(queuePanel.menuIndex)
            } else if (actionId === "queue_move_up") {
                if (queuePanel.menuSection === "manual") audioController.moveQueueItem(queuePanel.menuIndex, queuePanel.menuIndex - 1)
            } else if (actionId === "queue_move_down") {
                if (queuePanel.menuSection === "manual") audioController.moveQueueItem(queuePanel.menuIndex, queuePanel.menuIndex + 1)
            } else if (actionId === "queue_remove") {
                if (queuePanel.menuSection === "manual") audioController.removeFromQueue(queuePanel.menuIndex)
            } else if (actionId === "queue_offline") {
                if (key.length === 0) return
                if (queuePanel.isPinnedTrack(track)) queuePanel.unpinOfflineRequested("track", key, key)
                else queuePanel.pinOfflineRequested("track", key, [track])
            } else if (actionId === "queue_copy") {
                queueMenu.copyViaCore("clipboard.track", {
                    track_key: key,
                    recording_mbid: track && track.recording_mbid ? String(track.recording_mbid) : "",
                    title: track && track.title ? String(track.title) : "",
                    artist_name: track && track.artist_name ? String(track.artist_name) : "",
                    album_title: track && track.album_title ? String(track.album_title) : "",
                    field: "info"
                }, qsTr("Copied track info."))
            }
        }
    }

    Dialog {
        id: saveQueueDialog
        objectName: "queueSaveDialog"
        title: qsTr("Save queue as playlist")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: 420
        standardButtons: Dialog.NoButton

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label { text: qsTr("Name"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            TextField {
                id: saveQueueNameField
                objectName: "queueSaveDialogNameField"
                Layout.fillWidth: true
                text: queuePanel.saveName
                placeholderText: qsTr("Playlist name")
                Accessible.name: qsTr("Playlist name")
                Accessible.description: qsTr("Names the new playlist")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                onTextEdited: queuePanel.saveName = text
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            CheckBox {
                id: saveQueueIncludeCurrent
                objectName: "queueSaveDialogIncludeCurrent"
                checked: queuePanel.saveIncludeCurrent
                text: qsTr("Include the current track")
                Accessible.name: qsTr("Include the current track")
                Accessible.description: qsTr("Adds the playing track at the top of the saved playlist")
                onToggled: queuePanel.saveIncludeCurrent = checked
            }

            Label { text: qsTr("Folder"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            ComboBox {
                id: saveQueueFolderCombo
                objectName: "queueSaveDialogFolderCombo"
                Layout.fillWidth: true
                model: queuePanel.saveFolderOptions()
                textRole: "label"
                Accessible.name: qsTr("Playlist folder")
                Accessible.description: qsTr("Groups the saved playlist inside a folder")
                onActivated: function(index) {
                    var options = queuePanel.saveFolderOptions()
                    queuePanel.saveFolderId = String(options[Math.max(0, Math.min(options.length - 1, index))].id)
                }
            }

            Label {
                Layout.fillWidth: true
                visible: queuePanel.saveStatus.length > 0
                text: queuePanel.saveStatus
                color: Theme.statusError
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm
                Item { Layout.fillWidth: true }
                Button {
                    objectName: "queueSaveDialogCancel"
                    text: qsTr("Cancel")
                    Accessible.name: qsTr("Cancel")
                    onClicked: saveQueueDialog.close()
                }
                Button {
                    objectName: "queueSaveDialogConfirm"
                    text: qsTr("Save")
                    Accessible.name: qsTr("Save the queue as a playlist")
                    Accessible.description: qsTr("Creates the playlist from the current and upcoming tracks")
                    onClicked: queuePanel.confirmSaveQueue()
                }
            }
        }
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === queuePanel.saveFoldersRequestId && method === "library.folders.list") {
                queuePanel.saveFoldersRequestId = ""
                if (ok && data && data.folders) {
                    queuePanel.saveFolders = data.folders
                }
                return
            }
            if (requestId === queuePanel.saveRequestId) {
                queuePanel.saveRequestId = ""
                if (!ok) {
                    queuePanel.saveStatus = String(error || qsTr("The queue could not be saved."))
                    return
                }
                queuePanel.saveStatus = ""
                saveQueueDialog.close()
                ToastService.show(qsTr("Queue saved as a playlist."), "success")
            }
        }
    }
}
