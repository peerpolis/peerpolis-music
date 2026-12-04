import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window
import PeerPolis.Music

// Reusable keyboard-navigable wrapper for Repeater-based vertical lists (UI Milestone 16, D1).
// Owns currentIndex, list-local Shortcuts from the Shortcuts registry, FocusContext
// publication, Flickable scroll reveal, and debounced Accessible announcements.
FocusScope {
    id: list

    default property alias contentData: innerColumn.data

    property string listId: ""
    property string region: "content"
    property string accessibleTitle: ""
    property var flickable: null
    property var payloadAt: null
    property var itemAt: null
    property Repeater repeater: null
    property int count: 0
    property int currentIndex: -1
    property var payload: null
    property real spacing: 2

    // Non-empty lists draw per-row rings via FocusRing; empty lists fall through to
    // the window FocusIndicator so the empty list container still shows a visible ring.
    readonly property bool ownsFocusRing: list.count > 0

    property Item _lastChildFocus: null
    readonly property bool keyboardActive: list.activeFocus
        && list.Window.window !== null
        && list.Window.window.activeFocusItem === list

    property string lastAnnouncement: ""
    readonly property bool hasAccessibleAnnounce: typeof Accessible.announce === "function"
    readonly property string accessibleSummary: {
        if (currentIndex < 0 || count <= 0) return ""
        var title = ""
        var artist = ""
        if (payload) {
            if (payload.title) title = String(payload.title)
            if (payload.artist) artist = String(payload.artist)
        }
        if (title.length === 0) {
            var d = delegateItem(currentIndex)
            if (d && typeof d.accessibleName === "string" && d.accessibleName.length > 0) {
                return d.accessibleName + ", " + qsTr("%1 of %2").arg(currentIndex + 1).arg(count)
            }
            if (d && typeof d.title === "string") title = d.title
        }
        var parts = []
        if (title.length > 0) parts.push(title)
        if (artist.length > 0) parts.push(artist)
        parts.push(qsTr("%1 of %2").arg(currentIndex + 1).arg(count))
        return parts.join(", ")
    }
    readonly property string baseAccessibleName: accessibleTitle.length > 0 ? accessibleTitle : listId
    readonly property string accessibleName: hasAccessibleAnnounce
        ? baseAccessibleName
        : (accessibleSummary.length > 0 ? (baseAccessibleName + ": " + accessibleSummary) : baseAccessibleName)

    objectName: listId.length > 0 ? ("keyboardList_" + listId) : "keyboardList"
    activeFocusOnTab: true
    implicitWidth: innerColumn.implicitWidth
    implicitHeight: innerColumn.implicitHeight

    Accessible.role: Accessible.List
    Accessible.name: list.accessibleName
    Accessible.description: qsTr("Use Up and Down to navigate, %1 to activate, %2 for actions, %3 to leave the list.")
        .arg(Shortcuts.label("listActivate"))
        .arg(Shortcuts.label("listMenu"))
        .arg(Shortcuts.label("escape"))

    signal activated(int index, var item)
    signal menuRequested(int index, var item, var delegateItem)

    function _repeater() {
        if (list.repeater) return list.repeater
        for (var i = 0; i < innerColumn.children.length; ++i) {
            var c = innerColumn.children[i]
            if (c && typeof c.itemAt === "function") return c
        }
        return null
    }

    function delegateItem(i) {
        if (i < 0 || i >= list.count) return null
        var rep = _repeater()
        return rep ? rep.itemAt(i) : null
    }

    function isRowVisible(i) {
        if (i < 0 || i >= list.count) return false
        var d = delegateItem(i)
        return d ? d.visible : true
    }

    function firstVisibleIndex() {
        for (var i = 0; i < list.count; ++i) {
            if (isRowVisible(i)) return i
        }
        return -1
    }

    function lastVisibleIndex() {
        for (var i = list.count - 1; i >= 0; --i) {
            if (isRowVisible(i)) return i
        }
        return -1
    }

    function refreshPayload() {
        if (list.currentIndex < 0 || list.currentIndex >= list.count || !isRowVisible(list.currentIndex)) {
            list.payload = null
            return
        }
        if (typeof list.payloadAt === "function") {
            list.payload = list.payloadAt(list.currentIndex)
        } else {
            list.payload = null
        }
    }

    function focusScopeDirectly() {
        if (list._lastChildFocus) {
            list._lastChildFocus.focus = false
            list._lastChildFocus = null
        }
        list.forceActiveFocus()
    }

    function focusFirst() {
        if (!list.visible || list.count <= 0) return false
        var idx = firstVisibleIndex()
        if (idx < 0) return false
        list.currentIndex = idx
        focusScopeDirectly()
        reveal(idx)
        return true
    }

    function focusLast() {
        if (!list.visible || list.count <= 0) return false
        var idx = lastVisibleIndex()
        if (idx < 0) return false
        list.currentIndex = idx
        focusScopeDirectly()
        reveal(idx)
        return true
    }

    function focusIndex(idx) {
        if (idx < 0 || idx >= list.count) return false
        if (!isRowVisible(idx)) return false
        list.currentIndex = idx
        focusScopeDirectly()
        reveal(idx)
        return true
    }

    function move(delta) {
        if (list.count <= 0) {
            list.currentIndex = -1
            return
        }
        if (list.currentIndex < 0 || list.currentIndex >= list.count || !isRowVisible(list.currentIndex)) {
            var edge = delta >= 0 ? firstVisibleIndex() : lastVisibleIndex()
            list.currentIndex = edge
            if (edge >= 0) reveal(edge)
            return
        }
        var step = delta >= 0 ? 1 : -1
        var remaining = Math.max(1, Math.abs(delta))
        var cur = list.currentIndex
        var lastGood = cur
        while (remaining > 0) {
            var next = cur + step
            while (next >= 0 && next < list.count && !isRowVisible(next)) {
                next += step
            }
            if (next < 0 || next >= list.count) break
            cur = next
            lastGood = cur
            remaining -= 1
        }
        list.currentIndex = lastGood
        reveal(lastGood)
    }

    function pageStep() {
        if (list.flickable && list.flickable.height > 0) {
            var sample = delegateItem(list.currentIndex >= 0 ? list.currentIndex : firstVisibleIndex())
            var rowH = sample && sample.height > 0 ? sample.height + list.spacing : 54
            return Math.max(1, Math.floor(list.flickable.height / Math.max(24, rowH)))
        }
        return 6
    }

    function reset() {
        list.currentIndex = -1
        list.payload = null
        if (FocusContext.listId === list.listId && list.listId.length > 0) {
            FocusContext.setPayload(null)
        }
    }

    function reveal(i) {
        var f = list.flickable
        if (!f || !f.contentItem) return
        var d = delegateItem(i)
        if (!d) return
        var pos = d.mapToItem(f.contentItem, 0, 0)
        var margin = 8
        var top = pos.y - margin
        var bottom = pos.y + d.height + margin
        var viewTop = f.contentY
        var viewBottom = f.contentY + f.height
        var maxY = Math.max(0, f.contentHeight - f.height)
        if (top < viewTop) {
            f.contentY = Math.max(0, Math.min(maxY, top))
        } else if (bottom > viewBottom) {
            f.contentY = Math.max(0, Math.min(maxY, bottom - f.height))
        }
    }

    function resolveItem(idx) {
        if (typeof list.itemAt === "function") return list.itemAt(idx)
        if (list.payload && list.payload.track) return list.payload.track
        if (list.payload && list.payload.item) return list.payload.item
        return list.payload
    }

    function activateCurrent() {
        if (list.currentIndex < 0 || list.currentIndex >= list.count) return
        if (!isRowVisible(list.currentIndex)) return
        list.activated(list.currentIndex, resolveItem(list.currentIndex))
    }

    function openMenuCurrent() {
        if (list.currentIndex < 0 || list.currentIndex >= list.count) return
        if (!isRowVisible(list.currentIndex)) return
        list.menuRequested(list.currentIndex, resolveItem(list.currentIndex), delegateItem(list.currentIndex))
    }

    function scheduleAnnouncement() {
        if (list.accessibleSummary.length === 0) return
        announceTimer.restart()
    }

    onActiveFocusChanged: {
        var win = list.Window.window
        if (list.activeFocus && win && win.activeFocusItem && win.activeFocusItem !== list) {
            list._lastChildFocus = win.activeFocusItem
        } else if (!list.activeFocus && list._lastChildFocus) {
            list._lastChildFocus.focus = false
            list._lastChildFocus = null
        }
    }

    onKeyboardActiveChanged: {
        if (list.keyboardActive) {
            if (list.count > 0 && (list.currentIndex < 0 || list.currentIndex >= list.count || !isRowVisible(list.currentIndex))) {
                var first = firstVisibleIndex()
                if (first >= 0) list.currentIndex = first
            }
            refreshPayload()
            FocusContext.enterList(list.listId, list.region, list.payload)
            if (list.currentIndex >= 0) {
                reveal(list.currentIndex)
                scheduleAnnouncement()
            }
        } else {
            var win = list.Window.window
            if (list.activeFocus && win && win.activeFocusItem && win.activeFocusItem !== list) {
                list._lastChildFocus = win.activeFocusItem
            }
            announceTimer.stop()
            FocusContext.leaveList(list.listId)
        }
    }

    onCurrentIndexChanged: {
        refreshPayload()
        if (list.keyboardActive) {
            FocusContext.setPayload(list.payload)
            if (list.currentIndex >= 0) {
                scheduleAnnouncement()
            }
        }
    }

    onCountChanged: {
        if (list.count <= 0) {
            list.currentIndex = -1
        } else if (list.currentIndex >= list.count) {
            list.currentIndex = lastVisibleIndex()
        } else if (list.currentIndex >= 0 && !isRowVisible(list.currentIndex)) {
            list.currentIndex = firstVisibleIndex()
        }
        refreshPayload()
        if (list.keyboardActive) {
            FocusContext.setPayload(list.payload)
        }
    }

    onVisibleChanged: {
        if (!list.visible && FocusContext.listId === list.listId && list.listId.length > 0) {
            FocusContext.leaveList(list.listId)
        }
    }

    Component.onDestruction: {
        if (FocusContext.listId === list.listId && list.listId.length > 0) {
            FocusContext.leaveList(list.listId)
        }
    }

    data: [
        ColumnLayout {
            id: innerColumn
            width: list.width
            spacing: list.spacing
        },

        Timer {
            id: announceTimer
            interval: 150
            repeat: false
            onTriggered: {
                if (!list.keyboardActive) return
                var msg = list.accessibleSummary
                if (msg.length === 0) return
                list.lastAnnouncement = msg
                if (typeof list.Accessible.announce === "function") {
                    list.Accessible.announce(msg)
                }
            }
        },

        Connections {
            target: list.Window.window
            function onActiveFocusItemChanged() {
                var win = list.Window.window
                if (!win) return
                if (list.activeFocus && win.activeFocusItem && win.activeFocusItem !== list) {
                    list._lastChildFocus = win.activeFocusItem
                }
            }
        },

        Shortcut {
            objectName: "shortcut_listUp"
            sequences: Shortcuts.sequences("listUp")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.move(-1)
        },

        Shortcut {
            objectName: "shortcut_listDown"
            sequences: Shortcuts.sequences("listDown")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.move(1)
        },

        Shortcut {
            objectName: "shortcut_listFirst"
            sequences: Shortcuts.sequences("listFirst")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: {
                var idx = list.firstVisibleIndex()
                if (idx >= 0) {
                    list.currentIndex = idx
                    list.reveal(idx)
                }
            }
        },

        Shortcut {
            objectName: "shortcut_listLast"
            sequences: Shortcuts.sequences("listLast")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: {
                var idx = list.lastVisibleIndex()
                if (idx >= 0) {
                    list.currentIndex = idx
                    list.reveal(idx)
                }
            }
        },

        Shortcut {
            objectName: "shortcut_listPageUp"
            sequences: Shortcuts.sequences("listPageUp")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.move(-list.pageStep())
        },

        Shortcut {
            objectName: "shortcut_listPageDown"
            sequences: Shortcuts.sequences("listPageDown")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.move(list.pageStep())
        },

        Shortcut {
            objectName: "shortcut_listActivate"
            sequences: Shortcuts.sequences("listActivate")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.activateCurrent()
        },

        Shortcut {
            objectName: "shortcut_listMenu"
            sequences: Shortcuts.sequences("listMenu")
            enabled: list.keyboardActive && list.visible && list.count > 0
            onActivated: list.openMenuCurrent()
        }
    ]
}
