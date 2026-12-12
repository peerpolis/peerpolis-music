import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: sidebar

    property bool collapsed: false
    property string activeSection: "Home"
    // UI M72: settings sub-index, shown only while the Settings screen is open.
    property var settingsSections: []
    property string settingsActiveSection: ""
    readonly property var settingsMenuModel: {
        var out = []
        var lastCategory = ""
        for (var i = 0; i < settingsSections.length; ++i) {
            var item = settingsSections[i]
            var category = String(item.category || "")
            if (category.length > 0 && category !== lastCategory) {
                out.push({ header: true, id: "", label: category })
                lastCategory = category
            }
            out.push({ header: false, id: item.id, label: item.label })
        }
        return out
    }
    readonly property bool settingsOpen: sidebar.activeSection === "Settings"
    property bool coreConnected: false
    property bool daemonConnected: false
    property string daemonState: "disconnected"
    property bool partyActive: false
    property bool debugMode: false
    property int downloadsActive: 0

    readonly property string daemonStatusName: sidebar.daemonConnected
        ? qsTr("Online")
        : ((sidebar.daemonState === "reconnecting" || sidebar.daemonState === "connecting")
            ? qsTr("Reconnecting")
            : qsTr("Offline"))
    readonly property string footerAccessibleName: qsTr("Connection: %1").arg(sidebar.daemonStatusName)

    signal sectionSelected(string sectionId)
    signal settingsSectionSelected(string sectionId)
    signal toggleCollapsed()

    readonly property var navItems: {
        var items = [
            { id: "Home", shortLabel: "H", label: qsTr("Home"), ready: true },
            { id: "Search", shortLabel: "S", label: qsTr("Search"), ready: true },
            { id: "Library", shortLabel: "L", label: qsTr("Your Library"), ready: true },
            { id: "Transfers", shortLabel: "⇅", label: qsTr("Transfers"), ready: true },
            { id: "Taste", shortLabel: "T", label: qsTr("Music Taste"), ready: true },
            { id: "Groups", shortLabel: "G", label: qsTr("Groups"), ready: true },
            { id: "Party", shortLabel: "♫", label: qsTr("Party"), ready: true },
            { id: "Channels", shortLabel: "C", label: qsTr("Channels"), ready: true },
            { id: "Addons", shortLabel: "A", label: qsTr("Addons"), ready: true },
            { id: "Diagnostics", shortLabel: "D", label: qsTr("Diagnostics"), ready: true }
        ]
        if (sidebar.debugMode) {
            items.push({ id: "Debug", shortLabel: "B", label: qsTr("Debug"), ready: true })
        }
        items.push({ id: "Settings", shortLabel: "P", label: qsTr("Settings"), ready: true })
        return items
    }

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
                objectName: "sidebarCollapseButton"
                text: sidebar.collapsed ? ">" : "<"
                Accessible.name: sidebar.collapsed ? qsTr("Expand sidebar") : qsTr("Collapse sidebar")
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
                HoverToolTip {
                    text: sidebar.collapsed ? qsTr("Expand sidebar") : qsTr("Collapse sidebar")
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
                readonly property string navAccessibleName: navBtn.modelData.label

                objectName: "sidebarNav_" + modelData.id
                Layout.fillWidth: true
                implicitHeight: Theme.touchTargetMin
                onClicked: sidebar.sectionSelected(modelData.id)
                Accessible.name: navBtn.navAccessibleName
                Accessible.selected: navBtn.isActive
                HoverToolTip { text: qsTr("Open %1").arg(navBtn.modelData.label) }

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

                        // Live dot on collapsed Party icon
                        Rectangle {
                            visible: sidebar.collapsed && navBtn.modelData.id === "Party" && sidebar.partyActive
                            anchors.top: parent.top
                            anchors.right: parent.right
                            anchors.topMargin: -2
                            anchors.rightMargin: -2
                            width: 8
                            height: 8
                            radius: 4
                            color: Theme.accent
                            border.color: Theme.bgSurface
                            border.width: 1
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

                    // Live indicator dot when a Listening Party is active
                    Rectangle {
                        visible: !sidebar.collapsed && navBtn.modelData.id === "Party" && sidebar.partyActive
                        width: 8
                        height: 8
                        radius: 4
                        color: Theme.accent
                    }

                    Label {
                        visible: !sidebar.collapsed && !navBtn.modelData.ready
                        text: qsTr("Soon")
                        color: Theme.textMuted
                        font.pixelSize: 9
                    }
                }

                HoverToolTip {
                    text: navBtn.modelData.label
                    shortcut: navBtn.modelData.id === "Settings"
                        ? Shortcuts.label("openSettings")
                        : (navBtn.modelData.id === "Party" ? Shortcuts.label("openPartyView") : "")
                    tooltipEnabled: sidebar.collapsed || navBtn.modelData.id === "Settings" || navBtn.modelData.id === "Party"
                }
            }
        }

        // UI M72 fix: settings sub-index, grouped and scrollable so every title
        // remains reachable on short windows.
        ScrollView {
            id: settingsSubnavScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: sidebar.settingsOpen && !sidebar.collapsed
            clip: true
            ScrollBar.vertical.policy: ScrollBar.AsNeeded

            ColumnLayout {
                width: settingsSubnavScroll.width
                spacing: 0

                Repeater {
                    objectName: "settingsSectionsRepeater"
                    model: sidebar.settingsMenuModel

                    delegate: ItemDelegate {
                        id: settingsSubnavBtn
                        required property var modelData
                        readonly property bool isCurrent: !modelData.header && sidebar.settingsActiveSection === modelData.id
                        objectName: "settingsSubnavButton"
                        Layout.fillWidth: true
                        implicitHeight: modelData.header ? 26 : 30
                        enabled: !modelData.header
                        leftPadding: modelData.header
                            ? Theme.spaceSm
                            : Theme.touchTargetMin + Theme.spaceSm
                        text: modelData.header ? String(modelData.label).toUpperCase() : modelData.label
                        font.pixelSize: modelData.header ? Theme.fontXs : Theme.fontSm
                        font.bold: modelData.header
                        Accessible.name: modelData.header ? modelData.label : qsTr("Open %1 settings").arg(modelData.label)
                        Accessible.selected: settingsSubnavBtn.isCurrent
                        onClicked: if (!modelData.header) sidebar.settingsSectionSelected(modelData.id)
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: modelData.header
                                ? "transparent"
                                : (settingsSubnavBtn.isCurrent
                                    ? Theme.bgHover
                                    : (settingsSubnavBtn.hovered ? Theme.bgElevated : "transparent"))
                        }
                    }
                }
            }
        }

        Item { Layout.fillHeight: true }

        // Go Core & peerpolisd status footer (click opens Diagnostics)
        Rectangle {
            id: daemonFooterRect
            objectName: "sidebarDaemonFooter"
            Layout.fillWidth: true
            implicitHeight: sidebar.collapsed ? 36 : 52
            radius: Theme.radiusSm
            color: daemonFooterArea.containsMouse ? Theme.bgHover : Theme.bgElevated
            Accessible.name: sidebar.footerAccessibleName + ", " + (sidebar.coreConnected ? qsTr("Go Core ready") : qsTr("Go Core offline"))

            MouseArea {
                id: daemonFooterArea
                anchors.fill: parent
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onClicked: sidebar.sectionSelected("Diagnostics")
            }

            ColumnLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: 4

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Rectangle {
                        width: 8
                        height: 8
                        radius: 4
                        color: sidebar.daemonConnected
                            ? Theme.accent
                            : (sidebar.daemonState === "connecting" || sidebar.daemonState === "reconnecting"
                                ? Theme.statusWarning
                                : Theme.textMuted)
                    }

                    Label {
                        visible: !sidebar.collapsed
                        Layout.fillWidth: true
                        text: sidebar.daemonConnected
                            ? qsTr("peerpolisd Online")
                            : (sidebar.daemonState === "reconnecting" || sidebar.daemonState === "connecting"
                                ? qsTr("peerpolisd Reconnecting...")
                                : qsTr("peerpolisd Offline"))
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideRight
                    }
                }

                Label {
                    visible: !sidebar.collapsed
                    Layout.fillWidth: true
                    text: sidebar.coreConnected ? qsTr("Go Core Ready") : qsTr("Go Core Offline")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    elide: Text.ElideRight
                }
            }

            HoverToolTip {
                text: sidebar.footerAccessibleName
            }
        }
    }
}
