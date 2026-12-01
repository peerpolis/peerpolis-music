import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: lyricsPanel

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property int activeIndex: hasCtrl ? audioController.activeLyricIndex : -1
    property bool userScrolling: false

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
            visible: lyricsPanel.hasCtrl && !audioController.lyricsLoading && audioController.hasSyncedLyrics
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            spacing: Theme.spaceSm
            model: lyricsPanel.hasCtrl ? audioController.syncedLines : []

            onDragStarted: {
                lyricsPanel.userScrolling = true
                resumeAutoScrollTimer.restart()
            }

            delegate: Rectangle {
                id: lineCard
                required property int index
                required property var modelData
                readonly property bool isActive: lineCard.index === lyricsPanel.activeIndex

                width: syncedList.width
                implicitHeight: lineLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: isActive
                    ? Theme.tintColor(Theme.accent, 0.16)
                    : (lineHover.containsMouse ? Theme.bgElevated : "transparent")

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
                    text: lineCard.modelData && lineCard.modelData.text ? lineCard.modelData.text : "♪"
                    color: lineCard.isActive
                        ? Theme.textPrimary
                        : (lineCard.index < lyricsPanel.activeIndex ? Theme.textMuted : Theme.textSecondary)
                    font.pixelSize: lineCard.isActive ? Theme.fontMd : Theme.fontSm
                    font.bold: lineCard.isActive
                    wrapMode: Text.Wrap
                }

                MouseArea {
                    id: lineHover
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: {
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
                text: (lyricsPanel.hasCtrl && audioController.hasCurrentTrack)
                    ? qsTr("No synced or plain lyrics were found on LRCLIB for this track.")
                    : qsTr("Play a track to view time-synced lyrics. Click any lyric line to seek directly.")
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
