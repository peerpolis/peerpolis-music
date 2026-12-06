import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: banner

    property bool partyActive: false
    property string groupName: ""
    property int listenerCount: 0
    property bool isLocalHost: false
    property string hostDisplayName: ""
    property bool isPlaying: false
    property double driftMs: 0
    property bool resyncing: false
    property bool compactLayout: false

    signal openRoomClicked()
    signal leaveClicked()

    readonly property bool isSynced: !resyncing && driftMs < 400

    implicitHeight: compactLayout ? 48 : 42
    color: Theme.bgElevated
    border.color: Theme.tintColor(Theme.accent, 0.45)
    border.width: 1

    // Subtle accent top highlight
    Rectangle {
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        height: 2
        color: Theme.accent
    }

    RowLayout {
        anchors.fill: parent
        anchors.leftMargin: Theme.spaceMd
        anchors.rightMargin: Theme.spaceMd
        spacing: Theme.spaceSm

        // Live indicator dot
        Rectangle {
            width: 8
            height: 8
            radius: 4
            color: banner.isSynced ? Theme.accent : Theme.statusWarning

            SequentialAnimation on opacity {
                running: banner.visible && banner.partyActive
                loops: Animation.Infinite
                NumberAnimation { from: 1.0; to: 0.35; duration: 900; easing.type: Easing.InOutSine }
                NumberAnimation { from: 0.35; to: 1.0; duration: 900; easing.type: Easing.InOutSine }
            }
        }

        // Group name & status
        Label {
            text: banner.groupName.length > 0 ? banner.groupName : qsTr("Listening Party")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            font.bold: true
            elide: Text.ElideRight
            Layout.maximumWidth: banner.compactLayout ? 130 : 220
        }

        // Listener count pill
        Rectangle {
            id: listenerPill
            objectName: "partyBannerListenerPill"
            property bool hintStateBearing: true
            implicitHeight: 20
            implicitWidth: listenerLbl.implicitWidth + 12
            radius: Theme.radiusPill
            color: Theme.bgSurface
            border.color: Theme.borderSubtle
            border.width: 1

            readonly property string stateName: qsTr("%1 listening").arg(Math.max(1, banner.listenerCount))
            readonly property string stateHint: Math.max(1, banner.listenerCount) <= 1
                ? qsTr("You are the only listener; the count grows as other members join the party")
                : qsTr("%1 people are in the party; the count changes as members join or leave")
                    .arg(Math.max(1, banner.listenerCount))

            Label {
                id: listenerLbl
                anchors.centerIn: parent
                text: listenerPill.stateName
                color: Theme.textSecondary
                font.pixelSize: 10
                font.bold: true
                Accessible.ignored: true
            }

            HoverToolTip {
                text: listenerPill.stateHint
                tooltipEnabled: listenerPill.visible
            }

            Accessible.role: Accessible.StaticText
            Accessible.name: listenerPill.stateName
            Accessible.description: listenerPill.stateHint
        }

        // Host / Follower badge
        Rectangle {
            id: roleBadge
            objectName: "partyBannerRoleBadge"
            property bool hintStateBearing: true
            visible: !banner.compactLayout
            implicitHeight: 20
            implicitWidth: roleLbl.implicitWidth + 12
            radius: Theme.radiusPill
            color: banner.isLocalHost ? Theme.tintColor(Theme.accent, 0.22) : Theme.tintColor(Theme.tierPrivateGroup, 0.20)
            border.color: banner.isLocalHost ? Theme.accent : Theme.tierPrivateGroup
            border.width: 1

            readonly property string stateName: banner.isLocalHost
                ? qsTr("You are Host")
                : qsTr("Synced with %1").arg(banner.hostDisplayName.length > 0
                                             ? banner.hostDisplayName : qsTr("Host"))
            readonly property string stateHint: banner.isLocalHost
                ? qsTr("You control party playback for everyone; handing off or leaving changes who is host")
                : qsTr("Playback follows the host; it changes when the host hands off or leaves the party")

            Label {
                id: roleLbl
                anchors.centerIn: parent
                text: roleBadge.stateName
                color: Theme.textPrimary
                font.pixelSize: 10
                font.bold: true
                Accessible.ignored: true
            }

            HoverToolTip {
                text: roleBadge.stateHint
                tooltipEnabled: roleBadge.visible
            }

            Accessible.role: Accessible.StaticText
            Accessible.name: roleBadge.stateName
            Accessible.description: roleBadge.stateHint
        }

        // Live Sync Status Indicator
        Rectangle {
            id: syncPill
            objectName: "partyBannerDriftPill"
            property bool hintStateBearing: true
            visible: !banner.compactLayout
            implicitHeight: 20
            implicitWidth: syncPillLbl.implicitWidth + 12
            radius: Theme.radiusPill
            color: banner.isSynced ? Theme.tintColor(Theme.accent, 0.16) : Theme.tintColor(Theme.statusWarning, 0.22)
            border.color: banner.isSynced ? Theme.accent : Theme.statusWarning
            border.width: 1

            readonly property string stateName: banner.isSynced ? qsTr("Synced") : qsTr("Resyncing")
            readonly property string stateHint: banner.isSynced
                ? qsTr("Playback drift is %1 ms, within the 400 ms tolerance; drift above 400 ms starts a resync")
                    .arg(Math.round(banner.driftMs))
                : qsTr("Playback drift is %1 ms, above the 400 ms tolerance; it returns to synced once re-aligned")
                    .arg(Math.round(banner.driftMs))

            Accessible.role: Accessible.StaticText
            Accessible.name: syncPill.stateName
            Accessible.description: syncPill.stateHint

            Label {
                id: syncPillLbl
                anchors.centerIn: parent
                text: banner.isSynced ? qsTr("Synced") : qsTr("Resyncing...")
                color: banner.isSynced ? Theme.accent : Theme.statusWarning
                font.pixelSize: 10
                font.bold: true
                Accessible.ignored: true
            }

            HoverToolTip {
                text: syncPill.stateHint
                tooltipEnabled: syncPill.visible
            }

            MouseArea {
                id: syncTipArea
                anchors.fill: parent
                hoverEnabled: true
            }
        }

        Item { Layout.fillWidth: true }

        // Open Room button
        Button {
            id: openRoomBtn
            objectName: "partyBannerOpenRoomButton"
            implicitHeight: 28
            text: qsTr("Open Room")
            onClicked: banner.openRoomClicked()

            background: Rectangle {
                radius: Theme.radiusPill
                color: openRoomBtn.hovered ? Theme.accentHover : Theme.accent
            }

            contentItem: Label {
                text: openRoomBtn.text
                color: Theme.bgCanvas
                font.pixelSize: Theme.fontXs
                font.bold: true
                leftPadding: 12
                rightPadding: 12
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }
        }

        // Leave button
        Button {
            id: leaveBtn
            objectName: "partyBannerLeaveButton"
            Accessible.name: qsTr("Leave listening party")
            Accessible.description: qsTr("Leave the listening party; playback returns to your own device and synced playback stops")
            implicitHeight: 28
            text: qsTr("Leave")
            onClicked: banner.leaveClicked()

            background: Rectangle {
                radius: Theme.radiusPill
                color: leaveBtn.hovered ? Theme.tintColor(Theme.statusError, 0.25) : Theme.bgSurface
                border.color: leaveBtn.hovered ? Theme.statusError : Theme.borderSubtle
                border.width: 1
            }

            contentItem: Label {
                text: leaveBtn.text
                color: leaveBtn.hovered ? Theme.statusError : Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.bold: true
                leftPadding: 10
                rightPadding: 10
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
            }

            HoverToolTip {
                text: qsTr("Leave the listening party; playback returns to your own device")
            }
        }
    }
}
