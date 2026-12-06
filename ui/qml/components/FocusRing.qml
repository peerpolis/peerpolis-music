import QtQuick
import PeerPolis.Music

// Dual-contrast keyboard focus ring (UI Milestone 16, D2).
// Outer light ring + inner dark ring stays legible on dark, tinted, and white fills
// without animation. Non-interactive and ignored by accessibility.
Item {
    id: ring

    property bool focused: false
    property bool selected: false
    property real radius: Theme.radiusSm
    // UI Milestone 29 (D4): focus is only visible for keyboard-like input
    // (keyboard, TV remote, key-mapped gamepad). Pointer and touch keep the
    // selection outline but never show the dual focus ring.
    readonly property bool focusVisible: ring.focused && InputModality.keyboardActive

    anchors.fill: parent
    visible: ring.focusVisible || ring.selected
    enabled: false
    z: 99
    Accessible.ignored: true

    // Persistent dim outline when the row is selected but its list lost focus.
    Rectangle {
        anchors.fill: parent
        visible: !ring.focusVisible && ring.selected
        radius: ring.radius
        color: "transparent"
        border.color: Theme.selectionOutline
        border.width: Theme.selectionOutlineWidth
    }

    // Active dual focus ring: 2 px light outer ring + 1 px dark inner ring.
    Rectangle {
        anchors.fill: parent
        visible: ring.focusVisible
        radius: ring.radius
        color: "transparent"
        border.color: Theme.focusRingLight
        border.width: Theme.focusRingWidth

        Rectangle {
            anchors.fill: parent
            anchors.margins: Theme.focusRingWidth
            radius: Math.max(0, ring.radius - Theme.focusRingWidth)
            color: "transparent"
            border.color: Theme.focusRingDark
            border.width: Theme.focusRingInnerWidth
        }
    }
}
