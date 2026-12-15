import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: lyricsPanel

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property int activeIndex: hasCtrl ? audioController.activeLyricIndex : -1
    property bool userScrolling: false

    // UI Milestone 81: the drawer stays the compact reader; fullscreen is a
    // separate window owned by Main.qml (it never fetches lyrics itself).
    signal fullscreenRequested()

    function focusFirst() {
        if (!syncedList.visible || syncedList.count <= 0) return false
        if (syncedList.currentIndex < 0) {
            syncedList.currentIndex = activeIndex >= 0 && activeIndex < syncedList.count ? activeIndex : 0
        }
        syncedList.forceActiveFocus()
        syncedList.positionViewAtIndex(syncedList.currentIndex, ListView.Contain)
        return true
    }

    Timer {
        id: resumeAutoScrollTimer
        interval: 3500
        repeat: false
        onTriggered: lyricsPanel.userScrolling = false
    }

    onActiveIndexChanged: {
        if (!userScrolling && activeIndex >= 0 && syncedList.count > activeIndex) {
            syncedList.positionViewAtIndex(activeIndex, ListView.Center)
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: Theme.spaceSm

        // UI Milestone 81: explicit entry to the fullscreen karaoke surface.
        RowLayout {
            Layout.fillWidth: true
            visible: lyricsPanel.hasCtrl && (audioController.hasLyrics || audioController.lyricsStatus === "unavailable")
            spacing: Theme.spaceXs

            Item { Layout.fillWidth: true }

            ToolButton {
                id: fullscreenButton
                objectName: "lyricsPanelFullscreenButton"
                implicitWidth: Theme.touchTargetMin
                implicitHeight: Theme.touchTargetMin
                Accessible.name: qsTr("Open fullscreen lyrics")
                Accessible.description: qsTr("Opens the karaoke-style lyrics window on this screen. Escape closes it.")
                onClicked: lyricsPanel.fullscreenRequested()
                contentItem: Icon {
                    name: "fullscreen"
                    size: Theme.iconSm
                    color: Theme.textSecondary
                }
                HoverToolTip {
                    text: qsTr("Open fullscreen karaoke lyrics")
                }
            }
        }

        // Loading state
        RowLayout {
            visible: lyricsPanel.hasCtrl && audioController.lyricsLoading
            Layout.alignment: Qt.AlignHCenter
            Layout.topMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            BusyIndicator {
                running: visible
                implicitWidth: 20
                implicitHeight: 20
            }

            Label {
                text: qsTr("Fetching lyrics via LRCLIB...")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
        }

        // Synced LRC ListView with auto-scroll & click-to-seek
        ListView {
            id: syncedList
            objectName: "syncedLyricsList"
            readonly property bool ownsFocusRing: true
            activeFocusOnTab: visible && count > 0
            visible: lyricsPanel.hasCtrl && !audioController.lyricsLoading && audioController.hasSyncedLyrics
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            spacing: Theme.spaceSm
            model: lyricsPanel.hasCtrl ? audioController.syncedLines : []
            Accessible.role: Accessible.List
            Accessible.name: qsTr("Synced Lyrics")

            onActiveFocusChanged: {
                if (activeFocus && count > 0 && currentIndex < 0) {
                    currentIndex = lyricsPanel.activeIndex >= 0 && lyricsPanel.activeIndex < count ? lyricsPanel.activeIndex : 0
                }
            }
            Keys.onUpPressed: function(event) {
                if (currentIndex > 0) {
                    currentIndex -= 1
                    positionViewAtIndex(currentIndex, ListView.Contain)
                }
                event.accepted = true
            }
            Keys.onDownPressed: function(event) {
                if (currentIndex + 1 < count) {
                    currentIndex += 1
                    positionViewAtIndex(currentIndex, ListView.Contain)
                }
                event.accepted = true
            }
            Keys.onReturnPressed: function(event) {
                if (currentIndex >= 0 && lyricsPanel.hasCtrl) {
                    lyricsPanel.userScrolling = false
                    audioController.seekToLyric(currentIndex)
                }
                event.accepted = true
            }
            Keys.onEnterPressed: function(event) {
                if (currentIndex >= 0 && lyricsPanel.hasCtrl) {
                    lyricsPanel.userScrolling = false
                    audioController.seekToLyric(currentIndex)
                }
                event.accepted = true
            }

            onDragStarted: {
                lyricsPanel.userScrolling = true
                resumeAutoScrollTimer.restart()
            }

            delegate: Rectangle {
                id: lineCard
                required property int index
                required property var modelData
                readonly property bool isActive: lineCard.index === lyricsPanel.activeIndex
                readonly property bool keyboardFocused: syncedList.activeFocus && syncedList.currentIndex === lineCard.index
                readonly property bool selected: syncedList.currentIndex === lineCard.index

                width: syncedList.width
                implicitHeight: lineLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: isActive
                    ? Theme.tintColor(Theme.accent, 0.16)
                    : ((lineHover.containsMouse || lineCard.keyboardFocused) ? Theme.bgElevated : "transparent")

                Accessible.role: Accessible.ListItem
                Accessible.name: lineCard.modelData && lineCard.modelData.text ? String(lineCard.modelData.text) : qsTr("Lyric line")
                Accessible.selected: lineCard.selected

                FocusRing {
                    focused: lineCard.keyboardFocused
                    selected: lineCard.selected
                    radius: lineCard.radius
                }

                Rectangle {
                    visible: lineCard.isActive
                    width: 3
                    anchors.left: parent.left
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.margins: 4
                    radius: 2
                    color: Theme.accent
                }

                Label {
                    id: lineLbl
                    anchors.fill: parent
                    anchors.leftMargin: Theme.spaceMd
                    anchors.rightMargin: Theme.spaceSm
                    anchors.topMargin: Theme.spaceSm
                    anchors.bottomMargin: Theme.spaceSm
                    visible: lineCard.modelData && lineCard.modelData.text
                    text: lineCard.modelData && lineCard.modelData.text ? lineCard.modelData.text : ""
                    color: lineCard.isActive
                        ? Theme.textPrimary
                        : (lineCard.index < lyricsPanel.activeIndex ? Theme.textMuted : Theme.textSecondary)
                    font.pixelSize: lineCard.isActive ? Theme.fontMd : Theme.fontSm
                    font.bold: lineCard.isActive
                    wrapMode: Text.Wrap
                }

                Icon {
                    anchors.centerIn: parent
                    visible: !(lineCard.modelData && lineCard.modelData.text)
                    name: "music_note"
                    size: Theme.iconMd
                    color: Theme.textMuted
                }

                MouseArea {
                    id: lineHover
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: {
                        syncedList.currentIndex = lineCard.index
                        syncedList.forceActiveFocus()
                        lyricsPanel.userScrolling = false
                        if (lyricsPanel.hasCtrl) {
                            audioController.seekToLyric(lineCard.index)
                        }
                    }
                }
            }
        }

        // Instrumental state
        Rectangle {
            visible: lyricsPanel.hasCtrl && !audioController.lyricsLoading
                && !audioController.hasSyncedLyrics && audioController.isInstrumental
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceMd
            implicitHeight: instCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle

            ColumnLayout {
                id: instCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceXs

                Label {
                    text: qsTr("Instrumental Track")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("LRCLIB marks this recording as instrumental.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // Plain-text fallback lyrics
        ScrollView {
            visible: lyricsPanel.hasCtrl && !audioController.lyricsLoading
                && !audioController.hasSyncedLyrics && !audioController.isInstrumental
                && audioController.plainLyrics.length > 0
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            Label {
                width: parent.width
                text: lyricsPanel.hasCtrl ? audioController.plainLyrics : ""
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
                lineHeight: 1.45
            }
        }

        // Unavailable / Idle state
        ColumnLayout {
            visible: !(lyricsPanel.hasCtrl && (audioController.lyricsLoading || audioController.hasLyrics))
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceLg
            spacing: Theme.spaceXs

            Label {
                Layout.fillWidth: true
                text: (lyricsPanel.hasCtrl && audioController.hasCurrentTrack)
                    ? qsTr("Lyrics Unavailable")
                    : qsTr("Synced Lyrics")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
            }

            Label {
                Layout.fillWidth: true
                text: {
                    if (!lyricsPanel.hasCtrl || !audioController.hasCurrentTrack) {
                        return qsTr("Play a track to view time-synced lyrics. Click any lyric line to seek directly.")
                    }
                    // UI Milestone 81: never claim "not found" for a request that
                    // actually failed to reach the lyrics service.
                    if (audioController.lyricsStatus === "unavailable") {
                        return qsTr("Lyrics couldn't be loaded from LRCLIB. Open fullscreen lyrics to try again.")
                    }
                    if (audioController.lyricsStatus === "idle") {
                        return qsTr("Lyrics haven't been loaded for this track yet.")
                    }
                    return qsTr("No synced or plain lyrics were found on LRCLIB for this track.")
                }
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        Item {
            visible: !(lyricsPanel.hasCtrl && (audioController.hasSyncedLyrics || audioController.plainLyrics.length > 0))
            Layout.fillHeight: true
        }
    }
}
