import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Reusable disabled-state banner for a peerpolisd feature probe.
// While the feature has not been probed yet (before the first daemon.status, or while
// disconnected), a neutral "Checking peerpolisd..." line is shown so startup and offline
// states never falsely claim that the daemon is too old.
Rectangle {
    id: capabilityNotice

    property bool probed: false
    property bool supported: false
    property string message: ""

    readonly property bool checking: !probed
    readonly property bool unsupported: probed && !supported
    readonly property string noticeText: checking ? qsTr("Checking peerpolisd…") : message

    visible: checking || unsupported
    Layout.fillWidth: true
    implicitHeight: visible ? noticeLabel.implicitHeight + Theme.spaceSm * 2 : 0
    radius: Theme.radiusSm
    color: checking
        ? Theme.bgSurface
        : Theme.tintColor(Theme.statusWarning, 0.14)
    border.color: checking ? Theme.borderSubtle : Theme.statusWarning
    border.width: 1

    Label {
        id: noticeLabel
        objectName: "capabilityNoticeText"
        anchors.fill: parent
        anchors.margins: Theme.spaceSm
        text: capabilityNotice.noticeText
        color: capabilityNotice.checking ? Theme.textMuted : Theme.statusWarning
        font.pixelSize: Theme.fontXs
        wrapMode: Text.Wrap
    }
}
