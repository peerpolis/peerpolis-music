import QtQuick
import QtQuick.Controls
import PeerPolis.Music

Item {
    id: root
    objectName: "nowPlayingIndicator"
    property bool hintStateBearing: true

    property bool active: false
    property bool paused: false
    property color color: Theme.accent
    property int barCount: 3
    readonly property bool animating: active && !paused
    readonly property string stateName: !active ? qsTr("Not playing")
        : (paused ? qsTr("Paused") : qsTr("Playing"))
    readonly property string stateHint: !active
        ? qsTr("No audio is playing; it changes when a track starts or playback resumes")
        : (paused
            ? qsTr("Playback is paused on the current track; resuming continues from the same position")
            : qsTr("Audio is playing from the current track; pausing or stopping changes this state"))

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

    HoverToolTip {
        text: root.stateHint
        tooltipEnabled: root.visible
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: root.stateName
    Accessible.description: root.stateHint
}
