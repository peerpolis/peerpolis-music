import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: topBar

    property bool canGoBack: false
    property bool canGoForward: false
    property bool compactLayout: false
    property bool rightDrawerOpen: true
    property string searchText: ""
    property bool coreConnected: false
    property bool daemonConnected: false
    property string daemonState: "disconnected"

    signal backClicked()
    signal forwardClicked()
    signal searchSubmitted(string query)
    signal drawerToggleClicked()
    signal daemonStatusClicked()

    color: "transparent"
    implicitHeight: Theme.topBarHeight

    function setSearchQuerySilently(q) {
        suppressDebounce = true
        searchField.text = q
        suppressDebounce = false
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
        anchors.leftMargin: Theme.spaceMd
        anchors.rightMargin: Theme.spaceMd
        spacing: Theme.spaceSm

        // Back button
        Button {
            id: backBtn
            text: "<"
            enabled: topBar.canGoBack
            implicitWidth: 32
            implicitHeight: 32
            onClicked: topBar.backClicked()
            background: Rectangle {
                radius: Theme.radiusPill
                color: backBtn.enabled
                    ? (backBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                    : Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Label {
                text: backBtn.text
                color: backBtn.enabled ? Theme.textPrimary : Theme.textMuted
                font.bold: true
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }
        }

        // Forward button
        Button {
            id: forwardBtn
            text: ">"
            enabled: topBar.canGoForward
            implicitWidth: 32
            implicitHeight: 32
            onClicked: topBar.forwardClicked()
            background: Rectangle {
                radius: Theme.radiusPill
                color: forwardBtn.enabled
                    ? (forwardBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                    : Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Label {
                text: forwardBtn.text
                color: forwardBtn.enabled ? Theme.textPrimary : Theme.textMuted
                font.bold: true
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }
        }

        // Debounced instant search input
        TextField {
            id: searchField
            Layout.fillWidth: true
            Layout.maximumWidth: 460
            implicitHeight: 38
            text: topBar.searchText
            placeholderText: qsTr("Search artists, albums, or tracks...")
            placeholderTextColor: Theme.textMuted
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            leftPadding: Theme.spaceMd
            rightPadding: clearBtn.visible ? 36 : Theme.spaceMd
            selectByMouse: true

            onTextEdited: {
                if (!topBar.suppressDebounce) {
                    searchDebounce.restart()
                }
            }
            onAccepted: {
                searchDebounce.stop()
                topBar.searchSubmitted(text.trim())
            }

            background: Rectangle {
                radius: Theme.radiusPill
                color: Theme.bgElevated
                border.color: searchField.activeFocus ? Theme.accent : Theme.borderSubtle
                border.width: 1
            }

            ToolButton {
                id: clearBtn
                visible: searchField.text.length > 0
                anchors.right: parent.right
                anchors.rightMargin: 6
                anchors.verticalCenter: parent.verticalCenter
                implicitWidth: 24
                implicitHeight: 24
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
            }
        }

        Item { Layout.fillWidth: true }

        // Daemon / Core status indicator pill
        Rectangle {
            visible: !topBar.compactLayout
            implicitHeight: 30
            implicitWidth: statusRow.implicitWidth + Theme.spaceMd
            radius: Theme.radiusPill
            color: statusPillArea.containsMouse ? Theme.bgHover : Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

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
                    text: topBar.daemonConnected
                        ? qsTr("peerpolisd Connected")
                        : (topBar.daemonState === "reconnecting" || topBar.daemonState === "connecting"
                            ? qsTr("Connecting peerpolisd...")
                            : (topBar.coreConnected ? qsTr("Catalog Only (Daemon Offline)") : qsTr("Core Offline")))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }
            }
        }

        // Toggle Right Context Drawer
        Button {
            id: drawerToggleBtn
            visible: !topBar.compactLayout
            text: topBar.rightDrawerOpen ? qsTr("Hide Drawer") : qsTr("Show Drawer")
            onClicked: topBar.drawerToggleClicked()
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
