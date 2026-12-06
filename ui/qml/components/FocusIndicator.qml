import QtQuick
import QtQuick.Window
import PeerPolis.Music

// Window-level focus indicator host (UI Milestone 16, D2).
// Creates a transient FocusRing child on Window.activeFocusItem whenever
// shouldShow(item) returns true, so custom-background Qt Controls get the dual
// focus ring without reparenting the host itself.
Item {
    id: indicator
    objectName: "focusIndicator"

    property var shouldShow: null
    property Item _target: null
    property var _ring: null

    readonly property Item target: _target

    anchors.fill: parent
    z: 10000
    enabled: false
    Accessible.ignored: true

    Component {
        id: ringComponent
        FocusRing {
            objectName: "focusIndicatorRing"
            focused: true
            selected: false
        }
    }

    function clearRing() {
        var old = _ring
        _ring = null
        _target = null
        if (old) {
            old.destroy()
        }
    }

    function syncTarget() {
        clearRing()
        // UI Milestone 29 (D4): a transient ring is a keyboard affordance only.
        // Pointer/touch focus changes get no ring; keyboard (including TV remote
        // and key-mapped gamepad) keeps the M16 dual-contrast ring.
        if (!InputModality.keyboardActive) {
            return
        }
        var win = indicator.Window.window
        if (!win) return
        var item = win.activeFocusItem
        if (!item) return
        if (typeof indicator.shouldShow === "function" && !indicator.shouldShow(item)) {
            return
        }
        var maxR = Math.min(item.width, item.height) / 2
        var r = Theme.radiusSm
        if (item.background && typeof item.background.radius === "number") {
            r = Math.min(item.background.radius, maxR)
        } else if (typeof item.radius === "number") {
            r = Math.min(item.radius, maxR)
        }
        var obj = ringComponent.createObject(item, { radius: Math.max(0, r) })
        if (!obj) return
        _ring = obj
        _target = item
        obj.Component.destruction.connect(function() {
            if (indicator._ring === obj) {
                indicator._ring = null
                indicator._target = null
            }
        })
    }

    Connections {
        target: indicator.Window.window
        function onActiveFocusItemChanged() {
            indicator.syncTarget()
        }
    }

    // A modality flip can happen without a focus change (e.g. pressing a key
    // while an already-focused control is active, or a mouse press on the focused
    // control). Re-evaluate so the ring appears/disappears immediately.
    Connections {
        target: InputModality
        function onModeChanged() {
            indicator.syncTarget()
        }
    }

    Component.onCompleted: syncTarget()
}
