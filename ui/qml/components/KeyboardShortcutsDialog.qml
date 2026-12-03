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

    // The section map lives in the Shortcuts singleton, so the advertised
    // bindings and the real ones cannot drift apart.
    readonly property var shortcutSections: Shortcuts.sections()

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
                        model: sectionCol.modelData.rows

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
                                    text: rowCard.modelData.label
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
