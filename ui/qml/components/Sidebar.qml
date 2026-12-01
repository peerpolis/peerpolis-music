import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: sidebar

    property bool collapsed: false
    property string activeSection: "Home"
    property bool coreConnected: false

    signal sectionSelected(string sectionId)
    signal toggleCollapsed()

    readonly property var navItems: [
        { id: "Home", shortLabel: "H", label: qsTr("Home"), ready: true },
        { id: "Search", shortLabel: "S", label: qsTr("Search"), ready: true },
        { id: "Library", shortLabel: "L", label: qsTr("Your Library"), ready: false },
        { id: "Groups", shortLabel: "G", label: qsTr("Groups"), ready: false },
        { id: "Channels", shortLabel: "C", label: qsTr("Channels"), ready: false },
        { id: "Addons", shortLabel: "A", label: qsTr("Addons"), ready: false },
        { id: "Settings", shortLabel: "P", label: qsTr("Settings"), ready: true }
    ]

    radius: Theme.radiusMd
    color: Theme.bgSurface
    border.color: Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: Theme.spaceSm
        spacing: Theme.spaceSm

        // Brand header + collapse toggle
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Rectangle {
                width: 32
                height: 32
                radius: Theme.radiusSm
                color: Theme.accent

                Label {
                    anchors.centerIn: parent
                    text: "P"
                    color: Theme.bgCanvas
                    font.bold: true
                    font.pixelSize: Theme.fontMd
                }
            }

            Label {
                visible: !sidebar.collapsed
                Layout.fillWidth: true
                text: qsTr("PeerPolis")
                color: Theme.textPrimary
                font.bold: true
                font.pixelSize: Theme.fontMd
                elide: Text.ElideRight
            }

            ToolButton {
                id: collapseBtn
                text: sidebar.collapsed ? ">" : "<"
                onClicked: sidebar.toggleCollapsed()
                contentItem: Label {
                    text: collapseBtn.text
                    color: Theme.textSecondary
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    font.bold: true
                }
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: collapseBtn.hovered ? Theme.bgHover : "transparent"
                }
            }
        }

        Rectangle {
            Layout.fillWidth: true
            height: 1
            color: Theme.borderSubtle
        }

        // Navigation items
        Repeater {
            model: sidebar.navItems

            delegate: ItemDelegate {
                id: navBtn
                required property var modelData
                readonly property bool isActive: sidebar.activeSection === modelData.id

                Layout.fillWidth: true
                implicitHeight: 40
                onClicked: sidebar.sectionSelected(modelData.id)

                background: Rectangle {
                    radius: Theme.radiusSm
                    color: navBtn.isActive
                        ? Theme.bgHover
                        : (navBtn.hovered ? Theme.bgElevated : "transparent")
                }

                contentItem: RowLayout {
                    spacing: Theme.spaceSm

                    Rectangle {
                        width: 24
                        height: 24
                        radius: Theme.radiusSm
                        color: navBtn.isActive ? Theme.accent : Theme.bgElevated

                        Label {
                            anchors.centerIn: parent
                            text: navBtn.modelData.shortLabel
                            color: navBtn.isActive ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }

                    Label {
                        visible: !sidebar.collapsed
                        Layout.fillWidth: true
                        text: navBtn.modelData.label
                        color: navBtn.isActive
                            ? Theme.textPrimary
                            : (navBtn.modelData.ready ? Theme.textSecondary : Theme.textMuted)
                        font.pixelSize: Theme.fontSm
                        font.bold: navBtn.isActive
                        elide: Text.ElideRight
                    }

                    Label {
                        visible: !sidebar.collapsed && !navBtn.modelData.ready
                        text: qsTr("Soon")
                        color: Theme.textMuted
                        font.pixelSize: 9
                    }
                }
            }
        }

        Item { Layout.fillHeight: true }

        // Go Core status footer
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: 36
            radius: Theme.radiusSm
            color: Theme.bgElevated

            RowLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceSm

                Rectangle {
                    width: 10
                    height: 10
                    radius: 5
                    color: sidebar.coreConnected ? Theme.accent : Theme.statusError
                }

                Label {
                    visible: !sidebar.collapsed
                    Layout.fillWidth: true
                    text: sidebar.coreConnected ? qsTr("Go Core Online") : qsTr("Go Core Offline")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }
        }
    }
}
