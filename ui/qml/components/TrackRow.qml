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

    signal clicked()
    signal artistClicked()

    implicitHeight: 54
    radius: Theme.radiusSm
    color: rowHover.containsMouse ? Theme.bgHover : "transparent"

    MouseArea {
        id: rowHover
        anchors.fill: parent
        hoverEnabled: true
        cursorShape: Qt.PointingHandCursor
        onClicked: row.clicked()
    }

    RowLayout {
        anchors.fill: parent
        anchors.leftMargin: Theme.spaceSm
        anchors.rightMargin: Theme.spaceSm
        spacing: Theme.spaceMd

        // Track index or small cover thumbnail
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
                    text: "♪"
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontSm
                }
            }

            Label {
                visible: !row.showCover
                anchors.centerIn: parent
                text: row.trackNumber > 0 ? String(row.trackNumber) : "•"
                color: Theme.textMuted
                font.pixelSize: Theme.fontSm
            }
        }

        // Title + clickable artist name
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 2

            Label {
                Layout.fillWidth: true
                text: row.title
                color: Theme.textPrimary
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
            visible: row.showAlbum && row.albumTitle.length > 0 && row.width > 540
            Layout.preferredWidth: 180
            text: row.albumTitle
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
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

        // Duration
        Label {
            Layout.preferredWidth: 46
            horizontalAlignment: Text.AlignRight
            text: row.durationText
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
        }
    }
}
