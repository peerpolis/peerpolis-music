import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: topBar
    readonly property string focusRegionId: "topBar"

    property bool canGoBack: false
    property bool canGoForward: false
    property bool compactLayout: false
    property bool rightDrawerOpen: true
    property string searchText: ""
    property bool coreConnected: false
    property bool daemonConnected: false
    property string daemonState: "disconnected"
    property bool offlineModeActive: false
    property string networkConnectionType: "wifi"

    readonly property string networkPillText: (topBar.offlineModeActive || topBar.networkConnectionType === "offline")
        ? qsTr("Offline Mode")
        : qsTr("Metered • Balanced")
    readonly property string networkAccessibleName: qsTr("Network: %1").arg(topBar.networkPillText)
    readonly property string daemonPillText: topBar.daemonConnected
        ? qsTr("peerpolisd Connected")
        : ((topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting")
            ? qsTr("Connecting peerpolisd...")
            : (topBar.coreConnected ? qsTr("Catalog Only (Daemon Offline)") : qsTr("Core Offline")))
    readonly property string daemonStateName: topBar.daemonConnected
        ? qsTr("Connected")
        : ((topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting")
            ? qsTr("Connecting")
            : (topBar.coreConnected ? qsTr("Catalog only, daemon offline") : qsTr("Offline")))
    readonly property string daemonAccessibleName: qsTr("Daemon: %1").arg(topBar.daemonStateName)
    readonly property string daemonCompactText: topBar.daemonConnected
        ? qsTr("Online")
        : ((topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting")
            ? qsTr("Sync…")
            : qsTr("Offline"))
    readonly property bool narrowDesktop: !topBar.compactLayout && topBar.width < 600
    readonly property bool ultraNarrowDesktop: !topBar.compactLayout && topBar.width < 520

    signal backClicked()
    signal forwardClicked()
    signal searchSubmitted(string query)
    // UI M30: explicit submission (Enter) is a distinct commit from the typing
    // debounce above; only this signal may record a recent search.
    signal searchCommitted(string query)
    signal drawerToggleClicked()
    signal daemonStatusClicked()
    signal networkBadgeClicked()

    color: "transparent"
    implicitHeight: Theme.topBarHeight

    function setSearchQuerySilently(q) {
        suppressDebounce = true
        searchField.text = q
        suppressDebounce = false
    }

    function focusSearch() {
        searchField.forceActiveFocus()
        searchField.selectAll()
    }

    property bool suppressDebounce: false

    Timer {
        id: searchDebounce
        interval: 320
        repeat: false
        onTriggered: {
            var q = searchField.text.trim()
            topBar.searchSubmitted(q)
        }
    }

    RowLayout {
        anchors.fill: parent
        anchors.leftMargin: topBar.compactLayout ? Theme.spaceSm : Theme.spaceMd
        anchors.rightMargin: topBar.compactLayout ? Theme.spaceSm : Theme.spaceMd
        spacing: Theme.spaceSm

        // Back button
        Button {
            id: backBtn
            objectName: "topBarBackButton"
            Accessible.name: qsTr("Back")
            enabled: topBar.canGoBack
            implicitWidth: topBar.compactLayout ? Theme.touchTargetMin : 34
            implicitHeight: topBar.compactLayout ? Theme.touchTargetMin : 34
            onClicked: topBar.backClicked()
            background: Rectangle {
                radius: Theme.radiusPill
                color: backBtn.enabled
                    ? (backBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                    : Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Icon {
                name: "arrow_back"
                size: Theme.iconSm
                color: backBtn.enabled ? Theme.textPrimary : Theme.textMuted
            }
            HoverToolTip {
                text: qsTr("Back")
                shortcut: Shortcuts.label("historyBack")
            }
        }

        // Forward button (hidden in compact mode when unavailable to maximize search width)
        Button {
            id: forwardBtn
            objectName: "topBarForwardButton"
            visible: !topBar.compactLayout || topBar.canGoForward
            Accessible.name: qsTr("Forward")
            enabled: topBar.canGoForward
            implicitWidth: topBar.compactLayout ? Theme.touchTargetMin : 34
            implicitHeight: topBar.compactLayout ? Theme.touchTargetMin : 34
            onClicked: topBar.forwardClicked()
            background: Rectangle {
                radius: Theme.radiusPill
                color: forwardBtn.enabled
                    ? (forwardBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                    : Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Icon {
                name: "arrow_forward"
                size: Theme.iconSm
                color: forwardBtn.enabled ? Theme.textPrimary : Theme.textMuted
            }
            HoverToolTip {
                text: qsTr("Forward")
                shortcut: Shortcuts.label("historyForward")
            }
        }

        // Debounced instant search input
        TextField {
            id: searchField
            objectName: "topBarSearchField"
            Accessible.name: qsTr("Search the catalog")
            Layout.fillWidth: true
            Layout.minimumWidth: 100
            Layout.maximumWidth: topBar.compactLayout ? 10000 : 460
            implicitHeight: topBar.compactLayout ? Theme.touchTargetMin : 38
            text: topBar.searchText
            placeholderText: topBar.compactLayout
                ? qsTr("Search music...")
                : qsTr("Search artists, albums, or tracks...")
            placeholderTextColor: Theme.textMuted
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            leftPadding: Theme.spaceMd
            rightPadding: clearBtn.visible ? 40 : Theme.spaceMd
            selectByMouse: true

            onTextEdited: {
                if (!topBar.suppressDebounce) {
                    searchDebounce.restart()
                }
            }
            onAccepted: {
                searchDebounce.stop()
                var submitted = text.trim()
                topBar.searchSubmitted(submitted)
                topBar.searchCommitted(submitted)
            }

            background: Rectangle {
                radius: Theme.radiusPill
                color: Theme.bgElevated
                border.color: searchField.activeFocus ? Theme.accent : Theme.borderSubtle
                border.width: 1
            }

            ToolButton {
                id: clearBtn
                objectName: "topBarClearSearchButton"
                visible: searchField.text.length > 0
                Accessible.name: qsTr("Clear search")
                Accessible.description: qsTr("Clears the search query and results; your browsing history stays intact")
                anchors.right: parent.right
                anchors.rightMargin: 4
                anchors.verticalCenter: parent.verticalCenter
                implicitWidth: 32
                implicitHeight: 32
                text: "×"
                onClicked: {
                    searchDebounce.stop()
                    searchField.text = ""
                    topBar.searchSubmitted("")
                }
                contentItem: Label {
                    text: clearBtn.text
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontMd
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: clearBtn.hovered ? Theme.bgHover : "transparent"
                }

                HoverToolTip {
                    text: qsTr("Clear search")
                }
            }

            HoverToolTip {
                text: qsTr("Search the catalog")
                shortcut: Shortcuts.label("focusSearch")
            }
        }

        Item {
            visible: !topBar.compactLayout
            Layout.fillWidth: true
        }

        // Compact mobile Settings & daemon-status button (>= 44px touch target)
        ToolButton {
            id: compactSettingsBtn
            objectName: "topBarCompactSettingsButton"
            visible: topBar.compactLayout
            Accessible.name: qsTr("Settings and daemon status")
            implicitWidth: Theme.touchTargetMin
            implicitHeight: Theme.touchTargetMin
            onClicked: topBar.daemonStatusClicked()

            background: Rectangle {
                radius: Theme.radiusPill
                color: compactSettingsBtn.hovered ? Theme.bgHover : Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1
            }

            contentItem: Item {
                Icon {
                    anchors.centerIn: parent
                    name: "settings"
                    size: Theme.iconMd
                    color: Theme.textPrimary
                }

                Rectangle {
                    width: 8
                    height: 8
                    radius: 4
                    anchors.top: parent.top
                    anchors.right: parent.right
                    anchors.topMargin: 6
                    anchors.rightMargin: 6
                    color: topBar.daemonConnected
                        ? Theme.accent
                        : (topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting"
                            ? Theme.statusWarning
                            : (topBar.coreConnected ? Theme.textMuted : Theme.statusError))
                }
            }

            HoverToolTip {
                text: qsTr("Settings and daemon status")
            }
        }

        // Subtle Offline / Metered network indicator pill
        Rectangle {
            id: networkPill
            objectName: "topBarNetworkPill"
            visible: !topBar.compactLayout && (topBar.offlineModeActive || topBar.networkConnectionType === "metered" || topBar.networkConnectionType === "offline")
            implicitHeight: 30
            implicitWidth: netPillRow.implicitWidth + Theme.spaceMd
            radius: Theme.radiusPill
            color: topBar.offlineModeActive || topBar.networkConnectionType === "offline"
                ? Theme.tintColor(Theme.statusWarning, 0.22)
                : Theme.tintColor(Theme.tierPrivateGroup, 0.22)
            border.color: topBar.offlineModeActive || topBar.networkConnectionType === "offline"
                ? Theme.statusWarning
                : Theme.tierPrivateGroup
            border.width: 1
            Accessible.name: topBar.networkAccessibleName

            MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: topBar.networkBadgeClicked()
            }

            RowLayout {
                id: netPillRow
                anchors.centerIn: parent
                spacing: 6

                Rectangle {
                    width: 7
                    height: 7
                    radius: 4
                    color: topBar.offlineModeActive || topBar.networkConnectionType === "offline"
                        ? Theme.statusWarning
                        : Theme.tierPrivateGroup
                }

                Label {
                    text: topBar.networkPillText
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            HoverToolTip {
                text: topBar.networkAccessibleName
            }
        }

        // Desktop Daemon / Core status indicator pill
        Rectangle {
            id: daemonPill
            objectName: "topBarDaemonPill"
            visible: !topBar.compactLayout
            implicitHeight: 32
            implicitWidth: topBar.ultraNarrowDesktop ? 28 : statusRow.implicitWidth + Theme.spaceMd
            radius: Theme.radiusPill
            color: statusPillArea.containsMouse ? Theme.bgHover : Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1
            Accessible.name: topBar.daemonAccessibleName

            MouseArea {
                id: statusPillArea
                anchors.fill: parent
                hoverEnabled: true
                cursorShape: Qt.PointingHandCursor
                onClicked: topBar.daemonStatusClicked()
            }

            RowLayout {
                id: statusRow
                anchors.centerIn: parent
                spacing: 6

                Rectangle {
                    width: 8
                    height: 8
                    radius: 4
                    color: topBar.daemonConnected
                        ? Theme.accent
                        : (topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting"
                            ? Theme.statusWarning
                            : (topBar.coreConnected ? Theme.textMuted : Theme.statusError))
                }

                Label {
                    visible: !topBar.ultraNarrowDesktop
                    text: topBar.narrowDesktop ? topBar.daemonCompactText : topBar.daemonPillText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }

            HoverToolTip {
                text: topBar.daemonAccessibleName
            }
        }

        // Toggle Right Context Drawer (Desktop)
        Button {
            id: drawerToggleBtn
            objectName: "topBarDrawerToggleButton"
            visible: !topBar.compactLayout
            text: topBar.rightDrawerOpen ? qsTr("Hide Drawer") : qsTr("Show Drawer")
            readonly property string accessibleName: topBar.rightDrawerOpen
                ? qsTr("Hide right drawer")
                : qsTr("Show right drawer")
            Accessible.name: accessibleName
            onClicked: topBar.drawerToggleClicked()
            background: Rectangle {
                radius: Theme.radiusPill
                color: drawerToggleBtn.hovered ? Theme.bgHover : Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Item {
                implicitWidth: topBar.ultraNarrowDesktop ? 32 : drawerToggleLabel.implicitWidth
                implicitHeight: 30
                Icon {
                    visible: topBar.ultraNarrowDesktop
                    anchors.centerIn: parent
                    name: topBar.rightDrawerOpen ? "chevron_right" : "chevron_left"
                    size: Theme.iconSm
                    color: Theme.textPrimary
                }
                Label {
                    id: drawerToggleLabel
                    visible: !topBar.ultraNarrowDesktop
                    anchors.fill: parent
                    text: drawerToggleBtn.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: Theme.spaceSm
                    rightPadding: Theme.spaceSm
                }
            }
            HoverToolTip {
                text: drawerToggleBtn.accessibleName
            }
        }
    }
}
