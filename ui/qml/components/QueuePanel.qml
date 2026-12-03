import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: queuePanel

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null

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
                        NowPlayingIndicator {
                            active: queuePanel.hasCtrl && audioController.hasCurrentTrack
                            paused: queuePanel.hasCtrl && !audioController.playing
                            visible: queuePanel.hasCtrl && audioController.hasCurrentTrack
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
                            visible: queuePanel.hasCtrl && audioController.streamCodec.length > 0
                            text: queuePanel.hasCtrl ? audioController.streamCodec : ""
                            color: Theme.textMuted
                            font.pixelSize: 10
                            font.bold: true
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
                    text: qsTr("Clear")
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
                }
            }

            Repeater {
                model: queuePanel.hasCtrl ? audioController.manualQueueModel : null

                delegate: Rectangle {
                    id: qRow
                    required property int index
                    required property string title
                    required property string artistName

                    Layout.fillWidth: true
                    implicitHeight: 46
                    radius: Theme.radiusSm
                    color: Theme.bgElevated

                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: Theme.spaceSm
                        anchors.rightMargin: Theme.spaceXs
                        spacing: 4

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 1

                            Label {
                                Layout.fillWidth: true
                                text: qRow.title
                                color: Theme.textPrimary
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
                            implicitWidth: 22
                            implicitHeight: 22
                            text: "↑"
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
                        }

                        ToolButton {
                            implicitWidth: 22
                            implicitHeight: 22
                            text: "↓"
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
                        }

                        ToolButton {
                            implicitWidth: 22
                            implicitHeight: 22
                            text: "×"
                            onClicked: if (queuePanel.hasCtrl) audioController.removeFromQueue(qRow.index)
                            contentItem: Label {
                                text: parent.text
                                color: Theme.statusError
                                font.pixelSize: 13
                                horizontalAlignment: Text.AlignHCenter
                                verticalAlignment: Text.AlignVCenter
                            }
                            background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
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

            Repeater {
                model: queuePanel.hasCtrl ? audioController.upNextModel : null

                delegate: Rectangle {
                    id: upRow
                    required property int index
                    required property string title
                    required property string artistName
                    required property string durationText

                    Layout.fillWidth: true
                    implicitHeight: 44
                    radius: Theme.radiusSm
                    color: upMouse.containsMouse ? Theme.bgHover : "transparent"

                    MouseArea {
                        id: upMouse
                        anchors.fill: parent
                        hoverEnabled: true
                        cursorShape: Qt.PointingHandCursor
                        onClicked: if (queuePanel.hasCtrl) audioController.jumpToUpNext(upRow.index)
                    }

                    RowLayout {
                        anchors.fill: parent
                        anchors.leftMargin: Theme.spaceSm
                        anchors.rightMargin: Theme.spaceSm
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 1

                            Label {
                                Layout.fillWidth: true
                                text: upRow.title
                                color: Theme.textPrimary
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
}
