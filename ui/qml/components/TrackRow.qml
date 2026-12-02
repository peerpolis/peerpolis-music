import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: row

    property int trackNumber: 0
    property string title: ""
    property string artistName: ""
    property string albumTitle: ""
    property url coverUrl: ""
    property string durationText: "--:--"
    property string availabilityTier: "unknown"
    property bool showCover: false
    property bool showAlbum: true
    property bool isPlaying: false
    property bool isLiked: false
    property bool isPinned: false
    property bool partyModeActive: false
    property bool partyIsHost: false

    signal clicked()
    signal playRequested()
    signal artistClicked()
    signal likeToggled()
    signal playNextRequested()
    signal addToQueueRequested()
    signal chooseStreamSourceRequested()
    signal addToPlaylistRequested()
    signal pinOfflineRequested()
    signal unpinOfflineRequested()
    signal startRadioRequested()
    signal addToPartyQueueRequested()
    signal playInPartyRequested()

    implicitHeight: 54
    radius: Theme.radiusSm
    color: rowHover.containsMouse ? Theme.bgHover : (row.isPlaying ? Theme.tintColor(Theme.accent, 0.08) : "transparent")

    MouseArea {
        id: rowHover
        anchors.fill: parent
        hoverEnabled: true
        cursorShape: Qt.PointingHandCursor
        onClicked: row.clicked()
        onDoubleClicked: row.playRequested()
    }

    Menu {
        id: trackMenu

        background: Rectangle {
            implicitWidth: 184
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        MenuItem {
            text: qsTr("Play Now")
            onTriggered: row.playRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            text: qsTr("Play Next")
            onTriggered: row.playNextRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            text: qsTr("Add to Queue")
            onTriggered: row.addToQueueRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            text: qsTr("Choose Stream Source...")
            onTriggered: row.chooseStreamSourceRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            text: qsTr("Start Radio")
            onTriggered: row.startRadioRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            text: row.isPinned ? qsTr("Remove Offline Download") : qsTr("Download for Offline")
            onTriggered: row.isPinned ? row.unpinOfflineRequested() : row.pinOfflineRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuSeparator {}
        MenuItem {
            text: qsTr("Add to Playlist...")
            onTriggered: row.addToPlaylistRequested()
            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
        MenuSeparator {
            visible: row.partyModeActive
            height: visible ? implicitHeight : 0
        }
        MenuItem {
            visible: row.partyModeActive
            height: visible ? implicitHeight : 0
            text: qsTr("Add to Party Queue")
            onTriggered: row.addToPartyQueueRequested()
            contentItem: Label { text: parent.text; color: Theme.accent; font.pixelSize: Theme.fontXs; font.bold: true; verticalAlignment: Text.AlignVCenter }
        }
        MenuItem {
            visible: row.partyModeActive
            height: visible ? implicitHeight : 0
            enabled: row.partyIsHost
            text: row.partyIsHost ? qsTr("Play in Party") : qsTr("Play in Party (Host only)")
            onTriggered: row.playInPartyRequested()
            contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; verticalAlignment: Text.AlignVCenter }
        }
    }

    RowLayout {
        anchors.fill: parent
        anchors.leftMargin: Theme.spaceSm
        anchors.rightMargin: Theme.spaceSm
        spacing: Theme.spaceSm

        // Track index / play indicator or small cover thumbnail
        Item {
            Layout.preferredWidth: row.showCover ? 38 : 28
            Layout.preferredHeight: row.showCover ? 38 : 24

            Rectangle {
                visible: row.showCover
                anchors.fill: parent
                radius: 4
                color: Theme.bgElevated
                clip: true

                Image {
                    id: thumbImg
                    anchors.fill: parent
                    source: row.coverUrl
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: true
                    visible: status === Image.Ready
                }

                Label {
                    anchors.centerIn: parent
                    visible: thumbImg.status !== Image.Ready
                    text: row.isPlaying ? "▶" : "♪"
                    color: row.isPlaying ? Theme.accent : Theme.textMuted
                    font.pixelSize: Theme.fontSm
                }
            }

            Label {
                visible: !row.showCover
                anchors.centerIn: parent
                text: rowHover.containsMouse ? "▶" : (row.isPlaying ? "♪" : (row.trackNumber > 0 ? String(row.trackNumber) : "•"))
                color: (row.isPlaying || rowHover.containsMouse) ? Theme.accent : Theme.textMuted
                font.pixelSize: Theme.fontSm
                font.bold: row.isPlaying || rowHover.containsMouse
            }
        }

        // Title + clickable artist name
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 2

            Label {
                Layout.fillWidth: true
                text: row.title
                color: row.isPlaying ? Theme.accent : Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
                elide: Text.ElideRight
            }

            Label {
                Layout.fillWidth: true
                visible: row.artistName.length > 0
                text: row.artistName
                color: artistArea.containsMouse ? Theme.textPrimary : Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.underline: artistArea.containsMouse
                elide: Text.ElideRight

                MouseArea {
                    id: artistArea
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: function(mouse) {
                        mouse.accepted = true
                        row.artistClicked()
                    }
                }
            }
        }

        // Optional album title column
        Label {
            visible: row.showAlbum && row.albumTitle.length > 0 && row.width > 560
            Layout.preferredWidth: 168
            text: row.albumTitle
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
        }

        // Pinned-for-offline indicator badge
        Rectangle {
            visible: row.isPinned
            implicitHeight: 20
            implicitWidth: 20
            radius: Theme.radiusPill
            color: Theme.tintColor(Theme.accent, 0.22)
            border.color: Theme.accent
            border.width: 1

            Label {
                anchors.centerIn: parent
                text: "↓"
                color: Theme.accent
                font.pixelSize: 10
                font.bold: true
            }
        }

        // Source availability pill
        Rectangle {
            implicitHeight: 20
            implicitWidth: tierLbl.implicitWidth + 12
            radius: Theme.radiusPill
            color: Theme.tintColor(Theme.availabilityColor(row.availabilityTier), 0.22)
            border.color: Theme.availabilityColor(row.availabilityTier)
            border.width: 1

            Label {
                id: tierLbl
                anchors.centerIn: parent
                text: Theme.availabilityLabel(row.availabilityTier)
                color: Theme.textPrimary
                font.pixelSize: 10
                font.bold: true
            }
        }

        // Heart / Like toggle
        ToolButton {
            id: heartBtn
            implicitWidth: 28
            implicitHeight: 28
            text: row.isLiked ? "♥" : "♡"
            onClicked: row.likeToggled()
            background: Rectangle {
                radius: Theme.radiusPill
                color: heartBtn.hovered ? Theme.bgElevated : "transparent"
            }
            contentItem: Label {
                text: heartBtn.text
                color: row.isLiked ? Theme.accent : (heartBtn.hovered ? Theme.textPrimary : Theme.textMuted)
                font.pixelSize: Theme.fontSm
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }
        }

        // Duration
        Label {
            Layout.preferredWidth: 42
            horizontalAlignment: Text.AlignRight
            text: row.durationText
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
        }

        // Overflow menu (Play Next / Add to Queue / Add to Playlist)
        ToolButton {
            id: moreBtn
            implicitWidth: 26
            implicitHeight: 26
            text: "⋯"
            onClicked: trackMenu.popup(moreBtn, 0, moreBtn.height)
            background: Rectangle {
                radius: Theme.radiusPill
                color: moreBtn.hovered ? Theme.bgElevated : "transparent"
            }
            contentItem: Label {
                text: moreBtn.text
                color: moreBtn.hovered ? Theme.textPrimary : Theme.textMuted
                font.pixelSize: Theme.fontMd
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }
        }
    }
}
