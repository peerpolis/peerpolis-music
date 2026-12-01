import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ApplicationWindow {
    id: root

    width: 1280
    height: 820
    minimumWidth: 420
    minimumHeight: 560
    visible: true
    title: qsTr("PeerPolis Music")
    color: Theme.bgCanvas

    readonly property bool compactLayout: width < 760
    property bool sidebarCollapsed: false
    property bool rightDrawerOpen: true
    property string activeSection: "Home"
    property string activeDrawerTab: "Queue"

    readonly property var navItems: [
        { id: "Home", shortLabel: "H", label: qsTr("Home") },
        { id: "Search", shortLabel: "S", label: qsTr("Search") },
        { id: "Library", shortLabel: "L", label: qsTr("Your Library") },
        { id: "Groups", shortLabel: "G", label: qsTr("Groups") },
        { id: "Channels", shortLabel: "C", label: qsTr("Channels") },
        { id: "Addons", shortLabel: "A", label: qsTr("Addons") },
        { id: "Settings", shortLabel: "P", label: qsTr("Settings") }
    ]

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Upper 3-pane workspace (Sidebar + Main Viewport + Right Context Drawer)
        RowLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: Theme.spaceSm

            // Left Collapsible Sidebar (Desktop)
            Rectangle {
                id: sidebar
                visible: !root.compactLayout
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.leftMargin: Theme.spaceSm
                Layout.preferredWidth: root.sidebarCollapsed
                    ? Theme.sidebarCollapsedWidth
                    : Theme.sidebarExpandedWidth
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
                            visible: !root.sidebarCollapsed
                            Layout.fillWidth: true
                            text: qsTr("PeerPolis")
                            color: Theme.textPrimary
                            font.bold: true
                            font.pixelSize: Theme.fontMd
                            elide: Text.ElideRight
                        }

                        ToolButton {
                            id: collapseBtn
                            text: root.sidebarCollapsed ? ">" : "<"
                            onClicked: root.sidebarCollapsed = !root.sidebarCollapsed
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
                        model: root.navItems

                        delegate: ItemDelegate {
                            id: navBtn
                            required property var modelData
                            readonly property bool isActive: root.activeSection === modelData.id

                            Layout.fillWidth: true
                            implicitHeight: 40
                            onClicked: root.activeSection = modelData.id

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
                                    visible: !root.sidebarCollapsed
                                    Layout.fillWidth: true
                                    text: navBtn.modelData.label
                                    color: navBtn.isActive ? Theme.textPrimary : Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: navBtn.isActive
                                    elide: Text.ElideRight
                                }
                            }
                        }
                    }

                    Item { Layout.fillHeight: true }

                    // Core connection indicator pill at sidebar bottom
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
                                color: coreBridge && coreBridge.coreConnected
                                    ? Theme.accent
                                    : Theme.statusError
                            }

                            Label {
                                visible: !root.sidebarCollapsed
                                Layout.fillWidth: true
                                text: coreBridge && coreBridge.coreConnected
                                    ? qsTr("Go Core Online")
                                    : qsTr("Go Core Offline")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                        }
                    }
                }
            }

            // Center Column: TopBar + Scrollable Main Viewport
            Rectangle {
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.leftMargin: root.compactLayout ? Theme.spaceSm : 0
                Layout.rightMargin: (!root.rightDrawerOpen || root.compactLayout) ? Theme.spaceSm : 0
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
                clip: true

                // Subtle ambient top gradient matching Theme.accent
                Rectangle {
                    anchors.top: parent.top
                    anchors.left: parent.left
                    anchors.right: parent.right
                    height: 220
                    gradient: Gradient {
                        GradientStop { position: 0.0; color: Theme.accentTint }
                        GradientStop { position: 1.0; color: "transparent" }
                    }
                }

                ColumnLayout {
                    anchors.fill: parent
                    spacing: 0

                    // Top Bar
                    Rectangle {
                        Layout.fillWidth: true
                        Layout.preferredHeight: Theme.topBarHeight
                        color: "transparent"

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: Theme.spaceMd
                            anchors.rightMargin: Theme.spaceMd
                            spacing: Theme.spaceSm

                            // Navigation history placeholder buttons
                            Button {
                                id: backBtn
                                text: "<"
                                enabled: false
                                implicitWidth: 32
                                implicitHeight: 32
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                }
                                contentItem: Label {
                                    text: backBtn.text
                                    color: Theme.textMuted
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }

                            Button {
                                id: forwardBtn
                                text: ">"
                                enabled: false
                                implicitWidth: 32
                                implicitHeight: 32
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                }
                                contentItem: Label {
                                    text: forwardBtn.text
                                    color: Theme.textMuted
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }

                            // Search Input Placeholder
                            TextField {
                                id: searchField
                                Layout.fillWidth: true
                                Layout.maximumWidth: 460
                                implicitHeight: 38
                                placeholderText: qsTr("Search artists, albums, tracks, or PeerPolis groups...")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                    border.color: searchField.activeFocus ? Theme.accent : Theme.borderSubtle
                                    border.width: 1
                                }
                            }

                            Item { Layout.fillWidth: true }

                            // Toggle Right Context Drawer
                            Button {
                                id: drawerToggleBtn
                                visible: !root.compactLayout
                                text: root.rightDrawerOpen ? qsTr("Hide Drawer") : qsTr("Show Drawer")
                                onClicked: root.rightDrawerOpen = !root.rightDrawerOpen
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: drawerToggleBtn.hovered ? Theme.bgHover : Theme.bgElevated
                                    border.color: Theme.borderSubtle
                                    border.width: 1
                                }
                                contentItem: Label {
                                    text: drawerToggleBtn.text
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                    leftPadding: Theme.spaceSm
                                    rightPadding: Theme.spaceSm
                                }
                            }
                        }
                    }

                    // Scrollable Main Viewport
                    ScrollView {
                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        contentWidth: availableWidth
                        clip: true

                        ColumnLayout {
                            width: parent.width
                            spacing: Theme.spaceMd

                            // Section Header
                            ColumnLayout {
                                Layout.fillWidth: true
                                Layout.margins: Theme.spaceLg
                                Layout.bottomMargin: 0
                                spacing: Theme.spaceXs

                                Label {
                                    text: root.activeSection
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXl
                                    font.bold: true
                                }

                                Label {
                                    text: qsTr("UI Milestone 0 — Go c-shared Core Bridge & Qt6/QML Shell")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }
                            }

                            // Live Go Core Bridge Status Card
                            Rectangle {
                                Layout.fillWidth: true
                                Layout.leftMargin: Theme.spaceLg
                                Layout.rightMargin: Theme.spaceLg
                                implicitHeight: statusCardLayout.implicitHeight + Theme.spaceLg * 2
                                radius: Theme.radiusMd
                                color: Theme.bgElevated
                                border.color: Theme.borderSubtle
                                border.width: 1

                                ColumnLayout {
                                    id: statusCardLayout
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceLg
                                    spacing: Theme.spaceSm

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: Theme.spaceSm

                                        Rectangle {
                                            width: 12
                                            height: 12
                                            radius: 6
                                            color: coreBridge && coreBridge.coreConnected
                                                ? Theme.accent
                                                : Theme.statusError
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: qsTr("libmusiccore C-ABI Status")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontLg
                                            font.bold: true
                                        }

                                        Button {
                                            id: pingBtn
                                            text: qsTr("Ping Go Core")
                                            onClicked: if (coreBridge) coreBridge.ping(true)
                                            background: Rectangle {
                                                radius: Theme.radiusPill
                                                color: pingBtn.hovered ? Theme.accentHover : Theme.accent
                                            }
                                            contentItem: Label {
                                                text: pingBtn.text
                                                color: Theme.bgCanvas
                                                font.bold: true
                                                font.pixelSize: Theme.fontSm
                                                horizontalAlignment: Text.AlignHCenter
                                                verticalAlignment: Text.AlignVCenter
                                                leftPadding: Theme.spaceMd
                                                rightPadding: Theme.spaceMd
                                            }
                                        }

                                        Button {
                                            id: versionBtn
                                            text: qsTr("Refresh Version")
                                            onClicked: if (coreBridge) coreBridge.fetchVersion()
                                            background: Rectangle {
                                                radius: Theme.radiusPill
                                                color: versionBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                                border.color: Theme.borderSubtle
                                                border.width: 1
                                            }
                                            contentItem: Label {
                                                text: versionBtn.text
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                horizontalAlignment: Text.AlignHCenter
                                                verticalAlignment: Text.AlignVCenter
                                                leftPadding: Theme.spaceMd
                                                rightPadding: Theme.spaceMd
                                            }
                                        }
                                    }

                                    GridLayout {
                                        Layout.fillWidth: true
                                        columns: 2
                                        columnSpacing: Theme.spaceMd
                                        rowSpacing: Theme.spaceXs

                                        Label {
                                            text: qsTr("Core Version:")
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontSm
                                        }
                                        Label {
                                            Layout.fillWidth: true
                                            text: coreBridge ? coreBridge.coreVersion : qsTr("N/A")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            text: qsTr("Go Runtime:")
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontSm
                                        }
                                        Label {
                                            Layout.fillWidth: true
                                            text: coreBridge ? coreBridge.goVersion : qsTr("N/A")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            text: qsTr("core.ping:")
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontSm
                                        }
                                        Label {
                                            Layout.fillWidth: true
                                            text: coreBridge ? coreBridge.lastPingStatus : qsTr("N/A")
                                            color: Theme.accent
                                            font.pixelSize: Theme.fontSm
                                            wrapMode: Text.Wrap
                                        }

                                        Label {
                                            text: qsTr("Last Push Event:")
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontSm
                                        }
                                        Label {
                                            Layout.fillWidth: true
                                            text: coreBridge ? coreBridge.lastEventSummary : qsTr("N/A")
                                            color: Theme.textSecondary
                                            font.pixelSize: Theme.fontXs
                                            wrapMode: Text.Wrap
                                        }
                                    }

                                    Label {
                                        visible: coreBridge && coreBridge.lastError.length > 0
                                        Layout.fillWidth: true
                                        text: coreBridge ? coreBridge.lastError : ""
                                        color: Theme.statusError
                                        font.pixelSize: Theme.fontSm
                                        wrapMode: Text.Wrap
                                    }
                                }
                            }

                            // Upcoming Milestone Placeholder Cards
                            GridLayout {
                                Layout.fillWidth: true
                                Layout.leftMargin: Theme.spaceLg
                                Layout.rightMargin: Theme.spaceLg
                                Layout.bottomMargin: Theme.spaceLg
                                columns: root.width > 960 ? 3 : 1
                                columnSpacing: Theme.spaceMd
                                rowSpacing: Theme.spaceMd

                                Repeater {
                                    model: [
                                        {
                                            title: qsTr("Catalog & Metadata"),
                                            subtitle: qsTr("MusicBrainz, Cover Art Archive, ListenBrainz & LRCLIB (UI Milestone 1)")
                                        },
                                        {
                                            title: qsTr("PeerPolis Daemon & Audio"),
                                            subtitle: qsTr("gRPC client, Tiers 1-3 resolution & Qt Multimedia FLAC playback (UI Milestone 2)")
                                        },
                                        {
                                            title: qsTr("External Addons & Social"),
                                            subtitle: qsTr("Stremio/Torznab plugins, Groups, Pools & Push Channels (UI Milestones 3-4)")
                                        }
                                    ]

                                    delegate: Rectangle {
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: 112
                                        radius: Theme.radiusMd
                                        color: Theme.bgElevated
                                        border.color: Theme.borderSubtle
                                        border.width: 1

                                        ColumnLayout {
                                            anchors.fill: parent
                                            anchors.margins: Theme.spaceMd
                                            spacing: Theme.spaceXs

                                            Label {
                                                Layout.fillWidth: true
                                                text: modelData.title
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontMd
                                                font.bold: true
                                                elide: Text.ElideRight
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                Layout.fillHeight: true
                                                text: modelData.subtitle
                                                color: Theme.textSecondary
                                                font.pixelSize: Theme.fontXs
                                                wrapMode: Text.Wrap
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Right Context Drawer Placeholder (Queue / Lyrics / Sources)
            Rectangle {
                id: rightDrawer
                visible: root.rightDrawerOpen && !root.compactLayout
                Layout.fillHeight: true
                Layout.topMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.preferredWidth: Theme.drawerWidth
                radius: Theme.radiusMd
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceMd

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceXs

                        Repeater {
                            model: ["Queue", "Lyrics", "Sources"]

                            delegate: Button {
                                id: tabBtn
                                required property string modelData
                                readonly property bool isSelected: root.activeDrawerTab === modelData

                                Layout.fillWidth: true
                                implicitHeight: 32
                                text: modelData
                                onClicked: root.activeDrawerTab = modelData

                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: tabBtn.isSelected ? Theme.bgHover : "transparent"
                                }
                                contentItem: Label {
                                    text: tabBtn.text
                                    color: tabBtn.isSelected ? Theme.textPrimary : Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: tabBtn.isSelected
                                    horizontalAlignment: Text.AlignHCenter
                                    verticalAlignment: Text.AlignVCenter
                                }
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        height: 1
                        color: Theme.borderSubtle
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("%1 Panel Placeholder").arg(root.activeDrawerTab)
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontMd
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Context panels for active playback queue, synced LRCLIB lyrics, and multi-tier stream sources will be wired in UI Milestones 2 and 3.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Item { Layout.fillHeight: true }
                }
            }
        }

        // Compact Navigation Strip (Narrow / Mobile Viewports)
        Rectangle {
            visible: root.compactLayout
            Layout.fillWidth: true
            Layout.preferredHeight: 44
            color: Theme.bgSurface
            border.color: Theme.borderSubtle
            border.width: 1

            RowLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceXs
                spacing: Theme.spaceXs

                Repeater {
                    model: root.navItems.slice(0, 4)

                    delegate: Button {
                        id: mobileNavBtn
                        required property var modelData
                        readonly property bool isActive: root.activeSection === modelData.id

                        Layout.fillWidth: true
                        Layout.fillHeight: true
                        text: modelData.label
                        onClicked: root.activeSection = modelData.id

                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: mobileNavBtn.isActive ? Theme.bgHover : "transparent"
                        }
                        contentItem: Label {
                            text: mobileNavBtn.text
                            color: mobileNavBtn.isActive ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: mobileNavBtn.isActive
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                            elide: Text.ElideRight
                        }
                    }
                }
            }
        }

        // Persistent Bottom PlayerBar Placeholder
        Rectangle {
            id: playerBar
            Layout.fillWidth: true
            Layout.preferredHeight: Theme.playerBarHeight
            color: Theme.bgCanvas
            border.color: Theme.borderSubtle
            border.width: 1

            RowLayout {
                anchors.fill: parent
                anchors.leftMargin: Theme.spaceMd
                anchors.rightMargin: Theme.spaceMd
                spacing: Theme.spaceMd

                // Left: Track / Artwork placeholder
                RowLayout {
                    Layout.preferredWidth: root.compactLayout ? 140 : 240
                    spacing: Theme.spaceSm

                    Rectangle {
                        width: 48
                        height: 48
                        radius: Theme.radiusSm
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle
                        border.width: 1

                        Label {
                            anchors.centerIn: parent
                            text: "♪"
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontLg
                        }
                    }

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Nothing Playing")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("PlayerBar Placeholder")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                    }
                }

                // Center: Transport & Seek placeholders
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    RowLayout {
                        Layout.alignment: Qt.AlignHCenter
                        spacing: Theme.spaceMd

                        Label {
                            text: "|<"
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontSm
                        }

                        Rectangle {
                            width: 34
                            height: 34
                            radius: Theme.radiusPill
                            color: Theme.bgHover

                            Label {
                                anchors.centerIn: parent
                                text: "▶"
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontSm
                            }
                        }

                        Label {
                            text: ">|"
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontSm
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        Layout.maximumWidth: 520
                        Layout.alignment: Qt.AlignHCenter
                        spacing: Theme.spaceSm

                        Label {
                            text: "0:00"
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                        }

                        Slider {
                            Layout.fillWidth: true
                            enabled: false
                            from: 0
                            to: 100
                            value: 0
                        }

                        Label {
                            text: "0:00"
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                        }
                    }
                }

                // Right: Volume placeholder
                RowLayout {
                    visible: !root.compactLayout
                    Layout.preferredWidth: 160
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Vol")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    Slider {
                        Layout.fillWidth: true
                        enabled: false
                        from: 0
                        to: 100
                        value: 80
                    }
                }
            }
        }
    }
}
