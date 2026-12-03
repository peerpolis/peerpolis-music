import QtQuick
import QtQuick.Controls
import PeerPolis.Music

// Hover-only tooltip wrapper. Declare it as a child of the control; it fills the
// control without accepting mouse buttons, so clicks still reach the control.
Item {
    id: root

    property string text: ""
    property string shortcut: ""
    property bool tooltipEnabled: true
    property int delay: 500
    property int timeout: 6000
    property int maxWidth: 320

    anchors.fill: parent
    z: 1000

    HoverHandler {
        id: hover
    }

    ToolTip.visible: root.tooltipEnabled && root.text.length > 0 && hover.hovered
    ToolTip.delay: root.delay
    ToolTip.timeout: root.timeout
    ToolTip.text: root.shortcut.length > 0
        ? root.text + "  (" + root.shortcut + ")"
        : root.text
}
