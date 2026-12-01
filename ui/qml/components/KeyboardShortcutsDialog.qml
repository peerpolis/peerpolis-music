import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Dialog {
    id: shortcutsDialog

    title: qsTr("Keyboard Shortcuts")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(540, parent ? Math.max(320, parent.width - 32) : 540)
    height: Math.min(560, parent ? Math.max(360, parent.height - 48) : 560)
    standardButtons: Dialog.Close

    readonly property var shortcutSections: [
        {
            title: qsTr("Playback & Seeking"),
            items: [
                { keys: "Space", desc: qsTr("Play / Pause") },
                { keys: "Ctrl + Left / Right", desc: qsTr("Previous / Next track") },
                { keys: "Shift + Left / Right", desc: qsTr("Seek backward / forward 10 seconds") }
            ]
        },
        {
            title: qsTr("Audio & Volume"),
            items: [
                { keys: "Ctrl + Up / Down", desc: qsTr("Volume +5% / -5%") },
                { keys: "M", desc: qsTr("Toggle mute") }
            ]
        },
        {
            title: qsTr("Navigation & Drawers"),
            items: [
                { keys: "Ctrl + K  or  /", desc: qsTr("Focus top search bar") },
                { keys: "Alt + Left / Right", desc: qsTr("Navigate history Back / Forward") },
                { keys: "Ctrl + L", desc: qsTr("Toggle Synced Lyrics drawer") },
                { keys: "Ctrl + Q", desc: qsTr("Toggle Play Queue drawer") },
                { keys: "?", desc: qsTr("Open this Keyboard Shortcuts reference") },
                { keys: "Escape", desc: qsTr("Close active dialog, sheet, drawer, or search focus") }
            ]
        }
    ]

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    header: Rectangle {
        implicitHeight: 52
        color: "transparent"

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: Theme.spaceMd
            anchors.rightMargin: Theme.spaceMd
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: shortcutsDialog.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Label {
                text: qsTr("Single-key shortcuts pause while typing")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                visible: shortcutsDialog.width >= 440
            }
        }

        Rectangle {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            height: 1
            color: Theme.borderSubtle
        }
    }

    contentItem: ScrollView {
        id: scroll
        contentWidth: availableWidth
        clip: true

        ColumnLayout {
            width: scroll.availableWidth
            spacing: Theme.spaceMd

            Repeater {
                model: shortcutsDialog.shortcutSections

                delegate: ColumnLayout {
                    id: sectionCol
                    required property var modelData
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Label {
                        Layout.fillWidth: true
                        text: sectionCol.modelData.title
                        color: Theme.accent
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Repeater {
                        model: sectionCol.modelData.items

                        delegate: Rectangle {
                            id: rowCard
                            required property var modelData
                            Layout.fillWidth: true
                            implicitHeight: Math.max(38, rowLayout.implicitHeight + Theme.spaceSm * 2)
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                            border.width: 1

                            RowLayout {
                                id: rowLayout
                                anchors.fill: parent
                                anchors.leftMargin: Theme.spaceSm
                                anchors.rightMargin: Theme.spaceSm
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.fillWidth: true
                                    text: rowCard.modelData.desc
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    wrapMode: Text.Wrap
                                }

                                Rectangle {
                                    implicitHeight: 26
                                    implicitWidth: keyLbl.implicitWidth + Theme.spaceMd
                                    radius: Theme.radiusSm
                                    color: Theme.bgElevated
                                    border.color: Theme.borderSubtle
                                    border.width: 1

                                    Label {
                                        id: keyLbl
                                        anchors.centerIn: parent
                                        text: rowCard.modelData.keys
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
