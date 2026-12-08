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

    signal pinOfflineRequested(string scopeType, string scopeId, var tracks)
    signal unpinOfflineRequested(string scopeType, string scopeId, string trackKey)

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
                                text: "↑"
                                Accessible.name: qsTr("Move up in queue")
                                enabled: qRow.index > 0
                                onClicked: if (queuePanel.hasCtrl) audioController.moveQueueItem(qRow.index, qRow.index - 1)
                                contentItem: Label {
                                    text: parent.text
                                    color: parent.enabled ? Theme.textSecondary : Theme.textMuted
                                    font.pixelSize: 11
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Move this track up in the queue") }
                            }

                            ToolButton {
                                objectName: "queueRowMoveDownButton"
                                implicitWidth: 22
                                implicitHeight: 22
                                text: "↓"
                                Accessible.name: qsTr("Move down in queue")
                                enabled: queuePanel.hasCtrl && qRow.index + 1 < audioController.manualQueueCount
                                onClicked: if (queuePanel.hasCtrl) audioController.moveQueueItem(qRow.index, qRow.index + 1)
                                contentItem: Label {
                                    text: parent.text
                                    color: parent.enabled ? Theme.textSecondary : Theme.textMuted
                                    font.pixelSize: 11
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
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
                                text: "⋮"
                                Accessible.name: qsTr("Queue actions")
                                onClicked: queuePanel.openManualMenu(qRow, width, height, qRow.index, qRow.item,
                                    queuePanel.hasCtrl ? audioController.manualQueueCount : 0)
                                contentItem: Label {
                                    text: "⋮"
                                    color: Theme.textSecondary
                                    font.pixelSize: 13
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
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
}
