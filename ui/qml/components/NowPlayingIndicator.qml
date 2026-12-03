import QtQuick
import QtQuick.Controls
import PeerPolis.Music

Item {
    id: root
    objectName: "nowPlayingIndicator"

    property bool active: false
    property bool paused: false
    property color color: Theme.accent
    property int barCount: 3
    readonly property bool animating: active && !paused

    implicitWidth: 16
    implicitHeight: 16

    Row {
        anchors.centerIn: parent
        spacing: 2

        Repeater {
            model: root.barCount

            delegate: Rectangle {
                required property int index
                width: 2
                height: root.active ? (root.paused ? 6 : 12) : 6
                radius: 1
                color: root.active ? root.color : Theme.textMuted
                opacity: root.active ? 1.0 : 0.5

                SequentialAnimation on height {
                    loops: Animation.Infinite
                    running: root.animating && root.visible
                    alwaysRunToEnd: false
                    PauseAnimation { duration: 120 + index * 90 }
                    NumberAnimation { to: 14; duration: 260; easing.type: Easing.InOutQuad }
                    NumberAnimation { to: 5; duration: 260; easing.type: Easing.InOutQuad }
                }
            }
        }
    }
}
