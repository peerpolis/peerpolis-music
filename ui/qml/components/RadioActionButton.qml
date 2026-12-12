import QtQuick
import QtQuick.Controls
import PeerPolis.Music

// UI M73: actionable buttons acknowledge a press immediately. The network work
// behind "Start Radio" is asynchronous, so the button enters a busy state in the
// same frame instead of looking dead until the station arrives.
Button {
    id: control
    objectName: "radioActionButton"

    property bool actionEnabled: true
    property bool busy: false
    property string idleText: qsTr("◉ Start Radio")
    property string busyText: qsTr("Starting…")

    signal radioRequested()

    text: busy ? busyText : idleText
    enabled: actionEnabled && !busy
    Accessible.name: qsTr("Start radio from this artist")
    Accessible.description: !actionEnabled
        ? qsTr("Artist details are still loading")
        : (busy ? qsTr("Starting radio") : "")

    HoverToolTip {
        text: control.busy ? qsTr("Starting the radio station…") : qsTr("Start a radio station from this artist")
    }

    onClicked: {
        control.busy = true
        control.radioRequested()
    }

    // A failed or very slow station request must not leave the button stuck.
    Timer {
        interval: 3000
        running: control.busy
        onTriggered: control.busy = false
    }

    background: Rectangle {
        radius: Theme.radiusPill
        color: control.hovered ? Theme.bgHover : Theme.bgSurface
        border.color: Theme.accent
        border.width: 1
    }

    contentItem: Label {
        text: control.text
        color: Theme.accent
        font.bold: true
        font.pixelSize: Theme.fontXs
        leftPadding: Theme.spaceMd
        rightPadding: Theme.spaceMd
    }
}
