import QtQuick
import PeerPolis.Music

// UI Milestone 18 — responsive, keyboard-navigable media grid for the filtered
// Artists/Albums search views.
//
// The wrapper owns the responsive geometry (columns/cell sizes), the 2D keyboard
// model, FocusContext publication and scroll-into-view. The inner GridView is
// non-interactive, is sized to its full content and never scrolls itself: the
// surrounding ScrollView (exposed as `flickable`) owns all scrolling.
FocusScope {
    id: gridRoot

    // Public contract (consumed by SearchView and the M18 tests).
    property var model: null
    property Component delegate: null
    property string listId: "responsiveMediaGrid"
    property string region: "content"
    property string accessibleName: ""
    property var flickable: null
    property var payloadAt: null

    // Responsive geometry (plan section 6.1): 16px gap, 150px min card width,
    // 220px max card width, hard cap of 6 columns.
    readonly property int gap: Theme.spaceMd
    readonly property int minCardWidth: 150
    readonly property int maxCardWidth: 220
    readonly property int cardExtraHeight: 68

    readonly property int columns: Math.min(6, Math.max(1, Math.floor((width + gap) / (minCardWidth + gap))))
    readonly property real cellWidth: Math.min(maxCardWidth, Math.floor((width - (columns - 1) * gap) / Math.max(1, columns)))
    readonly property real cellHeight: cellWidth + cardExtraHeight
    // GridView has no `spacing` property, so the gap is folded into the cell
    // size and the used width is centered with this left margin.
    readonly property real leftMargin: Math.max(0, Math.floor((width - (columns * cellWidth + (columns - 1) * gap)) / 2))
    readonly property int rows: (count > 0 && columns > 0) ? Math.ceil(count / columns) : 0

    readonly property int count: gridView.count

    property int currentIndex: -1
    property var payload: null
    property string lastAnnouncement: ""
    readonly property bool hasAccessibleAnnounce: typeof Accessible.announce === "function"
    readonly property bool keyboardActive: activeFocus

    readonly property string accessibleSummary: {
        if (currentIndex < 0 || count <= 0) return ""
        var d = delegateItem(currentIndex)
        var name = ""
        if (d && typeof d.accessibleName === "string" && d.accessibleName.length > 0) name = d.accessibleName
        else if (d && typeof d.title === "string") name = d.title
        if (name.length === 0) return ""
        return name + ", " + qsTr("%1 of %2").arg(currentIndex + 1).arg(count)
    }

    // The full content height, so the outer ScrollView owns the scrolling and
    // every cell materializes (the grids are small: at most 12 items).
    implicitHeight: rows > 0 ? rows * (cellHeight + gap) - gap : 0
    implicitWidth: 0

    activeFocusOnTab: count > 0
    Accessible.role: Accessible.List
    Accessible.name: accessibleName.length > 0 ? accessibleName : listId
    Accessible.description: qsTr("Use the arrow keys to navigate, %1 to activate, %2 for actions, %3 to leave the grid.")
        .arg(Shortcuts.label("listActivate"))
        .arg(Shortcuts.label("listMenu"))
        .arg(Shortcuts.label("escape"))

    // ---------------------------------------------------------------------
    // Non-interactive content grid
    // ---------------------------------------------------------------------
    GridView {
        id: gridView
        objectName: "responsiveMediaGridView"
        x: gridRoot.leftMargin
        y: 0
        // QQuickGridView derives its column count from floor(width / cellWidth) where
        // cellWidth already includes the gap, so the trailing gap must stay in the view
        // width for wrapping. x:leftMargin centers the visible cards (the trailing gap
        // is empty space and does not shift them).
        width: gridRoot.columns * (gridRoot.cellWidth + gridRoot.gap)
        height: gridRoot.rows > 0 ? (gridRoot.rows * (gridRoot.cellHeight + gridRoot.gap) - gridRoot.gap) : 0
        cellWidth: gridRoot.cellWidth + gridRoot.gap
        cellHeight: gridRoot.cellHeight + gridRoot.gap
        interactive: false
        flow: GridView.FlowLeftToRight
        clip: false
        // Keep every cell materialized even when the outer ScrollView clips the
        // off-screen part: the filtered result grids are small (<= 24 items) and
        // keyboard reveal must work in both directions (M18 T22).
        cacheBuffer: Math.max(0, gridRoot.rows * (gridRoot.cellHeight + gridRoot.gap))
        boundsBehavior: Flickable.StopAtBounds
        model: gridRoot.model
        delegate: gridRoot.delegate
    }

    // ---------------------------------------------------------------------
    // 2D keyboard navigation (plan section 6.2), mirroring the M16 carousels.
    // ---------------------------------------------------------------------
    Keys.onLeftPressed: function(event) {
        gridRoot.step(-1)
        event.accepted = true
    }
    Keys.onRightPressed: function(event) {
        gridRoot.step(1)
        event.accepted = true
    }
    Keys.onUpPressed: function(event) {
        gridRoot.step(-gridRoot.columns)
        event.accepted = true
    }
    Keys.onDownPressed: function(event) {
        gridRoot.step(gridRoot.columns)
        event.accepted = true
    }
    Keys.onPressed: function(event) {
        if (event.key === Qt.Key_Home) {
            gridRoot.setIndex(0)
            event.accepted = true
        } else if (event.key === Qt.Key_End) {
            gridRoot.setIndex(gridRoot.count - 1)
            event.accepted = true
        } else if (event.key === Qt.Key_PageUp) {
            gridRoot.step(-gridRoot.pageStep())
            event.accepted = true
        } else if (event.key === Qt.Key_PageDown) {
            gridRoot.step(gridRoot.pageStep())
            event.accepted = true
        } else if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
            if (event.modifiers & Qt.ShiftModifier) gridRoot.openMenuCurrent()
            else gridRoot.activateCurrent()
            event.accepted = true
        }
    }

    // ---------------------------------------------------------------------
    // Navigation API (also used by Main.focusPrimaryList and the tests)
    // ---------------------------------------------------------------------
    function setIndex(i) {
        if (count <= 0) {
            currentIndex = -1
            return
        }
        var clamped = Math.max(0, Math.min(count - 1, i))
        if (currentIndex === clamped) {
            reveal(clamped)
            return
        }
        currentIndex = clamped
    }

    function step(delta) {
        if (count <= 0) return
        if (currentIndex < 0) {
            setIndex(delta >= 0 ? 0 : count - 1)
            return
        }
        setIndex(currentIndex + delta)
    }

    function pageStep() {
        var viewportHeight = (flickable && flickable.height > 0) ? flickable.height : height
        var rowHeight = Math.max(1, cellHeight + gap)
        return Math.max(1, columns) * Math.max(1, Math.floor(viewportHeight / rowHeight))
    }

    function delegateItem(i) {
        if (i < 0 || i >= count) return null
        return gridView.itemAtIndex(i)
    }

    function activateCurrent() {
        if (currentIndex < 0 || currentIndex >= count) return
        var d = delegateItem(currentIndex)
        if (d) d.clicked()
    }

    function openMenuCurrent() {
        if (currentIndex < 0 || currentIndex >= count) return
        var d = delegateItem(currentIndex)
        if (d) d.menuRequested(d.width / 2, d.height / 2)
    }

    function focusFirst() {
        if (count <= 0) return false
        setIndex(0)
        forceActiveFocus()
        reveal(currentIndex)
        return true
    }

    function focusIndex(i) {
        if (i < 0 || i >= count) return false
        setIndex(i)
        forceActiveFocus()
        reveal(currentIndex)
        return true
    }

    function reset() {
        currentIndex = -1
        payload = null
        if (FocusContext.listId === listId && listId.length > 0) {
            FocusContext.setPayload(null)
        }
    }

    function refreshPayload() {
        if (currentIndex < 0 || currentIndex >= count) {
            payload = null
            return
        }
        payload = (typeof payloadAt === "function") ? payloadAt(currentIndex) : null
    }

    // Identical to KeyboardList.reveal: map the delegate into the outer
    // flickable's contentItem and adjust contentY, clamped to the scroll range.
    function reveal(i) {
        var f = flickable
        if (!f || !f.contentItem) return
        var d = delegateItem(i)
        var margin = 8
        var top = 0
        var bottom = 0
        if (d) {
            var pos = d.mapToItem(f.contentItem, 0, 0)
            top = pos.y - margin
            bottom = pos.y + d.height + margin
        } else {
            // The clipped viewport may have released this delegate before the
            // outer ScrollView scrolled to it. Fall back to the responsive cell
            // geometry so End-from-top and Home-from-bottom both reveal the row.
            var base = gridRoot.mapToItem(f.contentItem, 0, 0)
            var row = Math.floor(i / Math.max(1, columns))
            top = base.y + row * (cellHeight + gap) - margin
            bottom = top + cellHeight + margin * 2
        }
        var viewTop = f.contentY
        var viewBottom = f.contentY + f.height
        var maxY = Math.max(0, f.contentHeight - f.height)
        if (top < viewTop) {
            f.contentY = Math.max(0, Math.min(maxY, top))
        } else if (bottom > viewBottom) {
            f.contentY = Math.max(0, Math.min(maxY, bottom - f.height))
        }
    }

    function scheduleAnnouncement() {
        if (accessibleSummary.length === 0) return
        announceTimer.restart()
    }

    onActiveFocusChanged: {
        if (activeFocus) {
            if (count > 0 && (currentIndex < 0 || currentIndex >= count)) setIndex(0)
            refreshPayload()
            FocusContext.enterList(listId, region, payload)
            if (currentIndex >= 0) {
                reveal(currentIndex)
                scheduleAnnouncement()
            }
        } else {
            announceTimer.stop()
            FocusContext.leaveList(listId)
        }
    }

    onCurrentIndexChanged: {
        if (gridView.currentIndex !== currentIndex) gridView.currentIndex = currentIndex
        refreshPayload()
        if (activeFocus) {
            FocusContext.setPayload(payload)
            if (currentIndex >= 0) {
                reveal(currentIndex)
                scheduleAnnouncement()
            }
        }
    }

    onCountChanged: {
        if (count <= 0) {
            currentIndex = -1
        } else if (currentIndex >= count) {
            currentIndex = count - 1
        }
        refreshPayload()
        if (activeFocus) FocusContext.setPayload(payload)
    }

    onVisibleChanged: {
        if (!visible && FocusContext.listId === listId && listId.length > 0) {
            FocusContext.leaveList(listId)
        }
    }

    Component.onDestruction: {
        if (FocusContext.listId === listId && listId.length > 0) {
            FocusContext.leaveList(listId)
        }
    }

    Timer {
        id: announceTimer
        interval: 150
        repeat: false
        onTriggered: {
            if (!gridRoot.activeFocus) return
            var msg = gridRoot.accessibleSummary
            if (msg.length === 0) return
            gridRoot.lastAnnouncement = msg
            if (typeof gridRoot.Accessible.announce === "function") {
                gridRoot.Accessible.announce(msg)
            }
        }
    }
}
