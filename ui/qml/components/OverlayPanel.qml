import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI M22d shared modal shell (plan §7).
//
// Every modal panel is parented to the window overlay, centered on it, and
// clamped to the overlay minus a margin. Dialogs keep their own content as
// `body` (one root Item, typically a ColumnLayout with anchors.fill: parent);
// the shell owns geometry, modality, backdrop, Escape/close and focus.
//
// The shell never reads its lexical parent's size: `parent` is the overlay and
// the available geometry comes from the overlay/window. When the overlay is not
// ready yet (component creation before the window exists), it falls back to the
// hosting window and finally to the preferred size, never below/above the
// window when one is available.
Popup {
    id: panel

    property string title: ""
    property string closeObjectName: "overlayPanelClose"
    property real minWidth: 320
    property real preferredWidth: 620
    property real maxWidth: 0
    property real minHeight: 360
    property real preferredHeight: 620
    property real maxHeight: 0
    property real overlayMargin: Theme.spaceLg
    property bool autoHeight: false
    property bool restoreFocusOnClose: true
    property Item initialFocusItem: null
    // The dialog's single body root (usually a ColumnLayout with anchors.fill).
    property alias body: bodyHost.data

    signal panelClosed()

    readonly property var hostWindow: contentItem ? contentItem.Window.window : null
    readonly property real maxUsableW: Math.max(240, (Overlay.overlay ? Overlay.overlay.width
                                                           : (hostWindow ? hostWindow.width : preferredWidth)) - 2 * overlayMargin)
    readonly property real maxUsableH: Math.max(240, (Overlay.overlay ? Overlay.overlay.height
                                                           : (hostWindow ? hostWindow.height : preferredHeight)) - 2 * overlayMargin)
    readonly property real automaticHeight: headerRow.visible
            ? headerRow.implicitHeight + bodyHost.childrenRect.height
            : bodyHost.childrenRect.height

    property Item previousFocus: null
    // Nested panels declared inside another Popup resolve Overlay.overlay to the
    // ancestor popup; such panels set overlayParent to the ancestor's overlay.
    property Item overlayParent: null

    objectName: "overlayPanel"
    parent: overlayParent ? overlayParent : Overlay.overlay
    anchors.centerIn: parent
    modal: true
    focus: true
    closePolicy: Popup.CloseOnEscape
    padding: 0
    width: Math.min(maxUsableW, Math.max(minWidth, Math.min(preferredWidth, maxWidth > 0 ? maxWidth : maxUsableW)))
    height: autoHeight
            ? Math.min(maxUsableH, Math.max(minHeight, automaticHeight))
            : Math.min(maxUsableH, Math.max(minHeight, Math.min(preferredHeight, maxHeight > 0 ? maxHeight : maxUsableH)))
    implicitHeight: automaticHeight

    background: Rectangle {
        color: Theme.bgElevated
        radius: Theme.radiusMd
        border.color: Theme.borderSubtle
        border.width: 1
    }

    Overlay.modal: Rectangle {
        color: Theme.tintColor(Theme.bgCanvas, 0.55)
    }

    contentItem: FocusScope {
        id: contentScope
        implicitHeight: automaticHeight

        RowLayout {
            id: headerRow
            anchors.top: parent.top
            anchors.left: parent.left
            anchors.right: parent.right
            height: visible ? 52 : 0
            visible: panel.title.length > 0
            spacing: Theme.spaceSm

            Label {
                objectName: "overlayPanelTitle"
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceMd
                text: panel.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
                elide: Text.ElideRight
            }
            ToolButton {
                objectName: panel.closeObjectName
                Layout.rightMargin: Theme.spaceMd
                implicitWidth: 32
                implicitHeight: 32
                text: "×"
                focusPolicy: Qt.StrongFocus
                Accessible.name: qsTr("Close dialog")
                onClicked: panel.close()
                contentItem: Label {
                    text: "×"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                HoverToolTip { text: qsTr("Close this dialog") }
            }
        }

        Item {
            id: bodyHost
            objectName: "overlayPanelBodyHost"
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.top: headerRow.visible ? headerRow.bottom : parent.top
        }
    }

    // Connections (not onOpened/onClosed handlers) so dialogs can declare their
    // own onOpened/onClosed without shadowing the shell's focus saving.
    Connections {
        target: panel
        function onOpened() {
            panel.previousFocus = contentItem && contentItem.Window.window
                    ? contentItem.Window.window.activeFocusItem : null
            Qt.callLater(panel.focusInitial)
        }
        function onClosed() {
            if (panel.restoreFocusOnClose && panel.previousFocus
                    && panel.previousFocus.visible && panel.previousFocus.enabled) {
                panel.previousFocus.forceActiveFocus()
            }
            panel.previousFocus = null
            panel.panelClosed()
        }
    }

    function focusInitial() {
        if (!panel.opened) return
        if (panel.initialFocusItem && panel.initialFocusItem.visible && panel.initialFocusItem.enabled) {
            panel.initialFocusItem.forceActiveFocus()
            return
        }
        var target = panel.firstFocusable(bodyHost)
        if (target) {
            target.forceActiveFocus()
            return
        }
        if (headerRow.visible) {
            var close = panel.firstFocusable(headerRow)
            if (close) close.forceActiveFocus()
        }
    }

    function firstFocusable(item) {
        if (!item) return null
        var children = item.children
        for (var i = 0; i < children.length; ++i) {
            var c = children[i]
            if (!c.visible || !c.enabled) continue
            if (c.activeFocusOnTab === true
                    || (c.focusPolicy !== undefined && c.focusPolicy !== Qt.NoFocus)) {
                return c
            }
            var nested = panel.firstFocusable(c)
            if (nested) return nested
        }
        return null
    }
}
