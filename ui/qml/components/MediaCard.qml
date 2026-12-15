import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: card
    objectName: "mediaCard"

    property string title: ""
    property string subtitle: ""
    property url imageSource: ""
    property string accentHex: "#1DB954"
    property bool circular: false
    property string badgeText: ""
    property bool menuEnabled: true
    property bool tabFocusable: true
    property bool keyboardFocused: false
    property bool selected: false

    readonly property bool isMediaCard: true
    readonly property bool ownsFocusRing: true
    readonly property bool effectiveFocused: keyboardFocused || (tabFocusable && activeFocus)
    readonly property bool effectiveSelected: selected || effectiveFocused || ListView.isCurrentItem
    readonly property string accessibleName: card.subtitle.length > 0
        ? (card.title + ", " + card.subtitle)
        : card.title

    signal clicked()
    signal menuRequested(real x, real y)

    activeFocusOnTab: tabFocusable
    implicitWidth: Theme.mediaCardWidth
    implicitHeight: Theme.mediaCardHeight
    radius: Theme.radiusMd
    color: (mouseArea.containsMouse || card.effectiveFocused) ? Theme.bgHover : Theme.bgElevated
    border.color: mouseArea.containsMouse ? Theme.tintColor(card.accentHex, 0.55) : Theme.borderSubtle
    border.width: 1

    Accessible.role: Accessible.ListItem
    Accessible.name: card.accessibleName
    Accessible.selected: card.effectiveSelected

    Behavior on color { ColorAnimation { duration: 120 } }

    FocusRing {
        focused: card.effectiveFocused
        selected: card.effectiveSelected
        radius: card.radius
    }

    Keys.onReturnPressed: function(event) {
        if (event.modifiers & Qt.ShiftModifier) {
            if (card.menuEnabled) card.menuRequested(card.width / 2, card.height / 2)
        } else {
            card.clicked()
        }
        event.accepted = true
    }

    Keys.onEnterPressed: function(event) {
        if (event.modifiers & Qt.ShiftModifier) {
            if (card.menuEnabled) card.menuRequested(card.width / 2, card.height / 2)
        } else {
            card.clicked()
        }
        event.accepted = true
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: Theme.spaceSm + 2
        spacing: Theme.spaceSm

        // Cover artwork or monogram fallback
        Rectangle {
            id: artContainer
            Layout.fillWidth: true
            Layout.preferredHeight: width
            radius: card.circular ? width / 2 : Theme.radiusSm
            color: Theme.tintColor(card.accentHex, 0.25)
            clip: true

            Image {
                id: coverImg
                anchors.fill: parent
                source: card.imageSource
                fillMode: Image.PreserveAspectCrop
                asynchronous: true
                cache: true
                visible: status === Image.Ready
            }

            Label {
                anchors.centerIn: parent
                visible: coverImg.status !== Image.Ready && card.title.length > 0
                text: card.title.charAt(0).toUpperCase()
                color: Theme.textPrimary
                font.pixelSize: 34
                font.bold: true
            }

            Icon {
                anchors.centerIn: parent
                visible: coverImg.status !== Image.Ready && card.title.length === 0
                name: "music_note"
                size: Theme.iconLg
                color: Theme.textPrimary
            }

            Rectangle {
                visible: card.badgeText.length > 0
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.margins: 6
                implicitWidth: badgeLbl.implicitWidth + 10
                implicitHeight: 18
                radius: Theme.radiusPill
                color: "#CC121212"

                Label {
                    id: badgeLbl
                    anchors.centerIn: parent
                    text: card.badgeText
                    color: Theme.textPrimary
                    font.pixelSize: 10
                    font.bold: true
                }
            }
        }

        Label {
            objectName: "mediaCardTitleLabel"
            Layout.fillWidth: true
            text: card.title
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            font.bold: true
            elide: Text.ElideRight
            maximumLineCount: 1
        }

        Label {
            objectName: "mediaCardSubtitleLabel"
            Layout.fillWidth: true
            text: card.subtitle
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
            maximumLineCount: 1
        }
    }

    MouseArea {
        id: mouseArea
        objectName: "mediaCardClickArea"
        anchors.fill: parent
        hoverEnabled: true
        acceptedButtons: Qt.LeftButton | Qt.RightButton
        cursorShape: Qt.PointingHandCursor
        property bool longPressFired: false
        onClicked: function(mouse) {
            if (mouse.button === Qt.RightButton) {
                if (card.menuEnabled) card.menuRequested(mouse.x, mouse.y)
                return
            }
            if (mouseArea.longPressFired) {
                mouseArea.longPressFired = false
                return
            }
            if (card.tabFocusable) {
                card.forceActiveFocus()
            }
            card.clicked()
        }
        onPressAndHold: function(mouse) {
            if (!card.menuEnabled) return
            mouseArea.longPressFired = true
            card.menuRequested(mouse.x, mouse.y)
        }
    }
}
