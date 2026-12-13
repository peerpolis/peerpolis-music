import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtQuick.Window
import PeerPolis.Music

// Hover-only tooltip wrapper (UI Milestone 13, D6).
//
// Declare it as a child of the control; it fills the control without accepting
// pointer buttons, so presses still reach the control. The hint surface is a
// non-modal Popup so it is never clipped by a ListView/ScrollView and never
// intercepts input outside its own bounds.
Item {
    id: root

    objectName: "hoverToolTip"
    Accessible.ignored: true

    property string text: ""
    property string shortcut: ""
    property bool tooltipEnabled: true
    property bool focusEnabled: true
    property int delay: 500
    property int focusDelay: 0
    property int timeout: 6000
    property int maxWidth: 320

    readonly property bool hovered: hoverArea.containsMouse
    readonly property bool tooltipShown: tip.visible
    // UI M76: keyboard users get the same explanation a mouse user gets.
    readonly property bool controlFocused: focusEnabled && parent !== null && parent.activeFocus === true
    readonly property int contentWidth: contentLabel.width

    anchors.fill: parent
    z: 1000

    // A HoverHandler here only activated after a pointer press in some Qt
    // versions, so mouse-over hints were effectively dead. A hover-only
    // MouseArea (NoButton) receives plain hover and lets presses reach the
    // control underneath.
    MouseArea {
        id: hoverArea
        objectName: "hoverArea"
        anchors.fill: parent
        hoverEnabled: true
        acceptedButtons: Qt.NoButton
        onEntered: showTimer.restart()
        onExited: {
            showTimer.stop()
            hideTimer.stop()
            tip.visible = false
        }
    }

    onControlFocusedChanged: {
        if (controlFocused) {
            showTimer.interval = Math.max(0, focusDelay)
            showTimer.restart()
        } else {
            // Focus moved away: hide immediately, even if the pointer happens to
            // rest over the control (the keyboard hint belongs to the focus).
            showTimer.stop()
            hideTimer.stop()
            tip.visible = false
        }
    }

    onTooltipEnabledChanged: {
        if (!root.tooltipEnabled) {
            showTimer.stop()
            hideTimer.stop()
            tip.visible = false
        }
    }

    Timer {
        id: showTimer
        interval: Math.max(0, root.delay)
        repeat: false
        onTriggered: {
            if (!root.tooltipEnabled || root.text.length === 0) return
            tip.visible = true
            if (root.timeout > 0) hideTimer.restart()
        }
    }

    Timer {
        id: hideTimer
        interval: Math.max(0, root.timeout)
        repeat: false
        onTriggered: tip.visible = false
    }

    Popup {
        id: tip
        objectName: "hoverToolTipPopup"
        parent: root
        visible: false
        focus: false
        modal: false
        dim: false
        padding: 0
        closePolicy: Popup.NoAutoClose
        x: hintX()
        y: hintY()

        function windowWidth() {
            var w = root.Window.window
            return w ? w.width : 0
        }

        function windowHeight() {
            var h = root.Window.window
            return h ? h.height : 0
        }

        function hintX() {
            var origin = root.mapToItem(null, 0, 0)
            var widthAvailable = windowWidth()
            var desired = (root.width - contentWidth) / 2
            if (widthAvailable > 0) {
                desired = Math.max(8 - origin.x, desired)
                desired = Math.min(widthAvailable - 8 - origin.x - contentWidth, desired)
            }
            return Math.round(desired)
        }

        function hintY() {
            var origin = root.mapToItem(null, 0, 0)
            var heightAvailable = windowHeight()
            var above = -hintContentHeight() - 8
            if (heightAvailable > 0 && origin.y + above < 8) {
                return Math.round(root.height + 8)
            }
            return Math.round(above)
        }

        function hintContentHeight() {
            return contentItem ? contentItem.implicitHeight : 0
        }

        background: Rectangle {
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1
        }

        contentItem: Item {
            implicitWidth: hintRow.implicitWidth
            implicitHeight: hintRow.implicitHeight
            Accessible.ignored: true

            TextMetrics {
                id: hintMetrics
                font: contentLabel.font
                text: root.text
            }

            Row {
                id: hintRow
                spacing: Theme.spaceSm
                Accessible.ignored: true

                Label {
                    id: contentLabel
                    objectName: "hoverToolTipContent"
                    Accessible.ignored: true
                    text: root.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    width: Math.min(Math.ceil(hintMetrics.width) + 20, root.maxWidth)
                    leftPadding: 10
                    rightPadding: 10
                    topPadding: 6
                    bottomPadding: 6
                }

                Rectangle {
                    objectName: "hoverToolTipShortcut"
                    visible: root.shortcut.length > 0
                    implicitWidth: shortcutLabel.implicitWidth + 12
                    implicitHeight: 20
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1

                    Label {
                        id: shortcutLabel
                        anchors.centerIn: parent
                        text: root.shortcut
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }
                }
            }
        }
    }
}
