pragma Singleton

import QtQuick

// Ephemeral keyboard-focus state shared across KeyboardList surfaces,
// inline escape blockers, and Main.qml (UI Milestone 16).
// Holds plain values only (never visual Item references) to avoid lifetime leaks.
QtObject {
    id: ctx

    property string listId: ""
    property string region: ""
    property var focusedPayload: null
    property int escapeBlockers: 0

    readonly property bool hasFocusedList: listId.length > 0
    readonly property bool hasFocusedTrack: !!(focusedPayload && focusedPayload.kind === "track" && focusedPayload.track)

    function enterList(id, listRegion, payload) {
        ctx.listId = String(id || "")
        ctx.region = String(listRegion || "content")
        if (payload !== undefined) {
            ctx.focusedPayload = payload
        }
    }

    function leaveList(id) {
        if (id && String(id) !== ctx.listId) return
        ctx.listId = ""
        ctx.region = ""
        ctx.focusedPayload = null
    }

    function setPayload(payload) {
        ctx.focusedPayload = payload !== undefined ? payload : null
    }

    function clearList() {
        ctx.listId = ""
        ctx.region = ""
        ctx.focusedPayload = null
    }

    function pushEscapeBlocker() {
        ctx.escapeBlockers = Math.max(0, ctx.escapeBlockers) + 1
    }

    function popEscapeBlocker() {
        ctx.escapeBlockers = Math.max(0, ctx.escapeBlockers - 1)
    }

    function clearEscapeBlockers() {
        ctx.escapeBlockers = 0
    }
}
