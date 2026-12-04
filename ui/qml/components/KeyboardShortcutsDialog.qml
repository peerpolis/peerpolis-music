import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Dialog {
    id: shortcutsDialog
    objectName: "shortcutsDialog"

    title: qsTr("Keyboard Shortcuts")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(580, parent ? Math.max(320, parent.width - 32) : 580)
    height: Math.min(620, parent ? Math.max(360, parent.height - 48) : 620)
    standardButtons: Dialog.Close

    // The section map lives in the Shortcuts singleton, so the advertised
    // bindings and the real ones cannot drift apart.
    readonly property var shortcutSections: Shortcuts.sections()
    readonly property string accessibleName: shortcutsDialog.title
    readonly property string headerRuleText: qsTr("Shortcuts pause while typing or inside modals")
    readonly property string footerRuleText: qsTr("Typing pauses single-key and action shortcuts (except search focus, region cycling, and Escape). While a modal dialog is open, only Escape and this reference stay active. List keys work while a list has focus; Escape dismisses one layer at a time.")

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
                objectName: "shortcutsHeaderNote"
                text: shortcutsDialog.headerRuleText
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
        Accessible.role: Accessible.Dialog
        Accessible.name: shortcutsDialog.accessibleName

        Shortcut {
            objectName: "shortcut_showShortcuts"
            sequences: Shortcuts.sequences("showShortcuts")
            enabled: shortcutsDialog.opened
            onActivated: shortcutsDialog.close()
        }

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

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2

                                    Label {
                                        Layout.fillWidth: true
                                        text: rowCard.modelData.label
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        wrapMode: Text.Wrap
                                    }

                                    Label {
                                        objectName: "shortcutRowNote"
                                        visible: !!(rowCard.modelData.note && String(rowCard.modelData.note).length > 0)
                                        Layout.fillWidth: true
                                        text: rowCard.modelData.note ? String(rowCard.modelData.note) : ""
                                        color: Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        wrapMode: Text.Wrap
                                    }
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

            Label {
                objectName: "shortcutsFooterNote"
                Layout.fillWidth: true
                Layout.topMargin: Theme.spaceXs
                Layout.bottomMargin: Theme.spaceSm
                text: shortcutsDialog.footerRuleText
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }
    }
}
