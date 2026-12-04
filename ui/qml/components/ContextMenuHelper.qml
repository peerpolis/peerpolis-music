import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Context menu primitive (UI Milestone 12, extended in UI Milestone 13).
//
// Action objects are flat:
//   { id, label, enabled, reason, destructive, separator, shortcut, a11y }
// Disabled actions render `reason` as a visible second line (never a tooltip),
// so the explanation is reachable on touch. Delegates are released when the
// menu closes so a long list does not keep one populated popup per row.
Menu {
    id: helper
    objectName: "contextMenuHelper"
    focus: true

    property var actions: []
    property string pendingCopyId: ""
    property string pendingCopySuccess: ""

    readonly property int rowCount: actions.length
    // Builders must stay at or below this; the M12 TrackRow menu is frozen above it.
    readonly property int maxRows: 16
    property int openGeneration: 0

    signal actionTriggered(string actionId)
    signal copyFailed(string code, string message)

    function openFor(anchorItem, actionList, x, y) {
        openGeneration += 1
        actions = actionList || []
        if (anchorItem && x !== undefined && y !== undefined) {
            popup(anchorItem, x, y)
        } else if (anchorItem) {
            popup(anchorItem)
        }
    }

    function closeMenu() {
        close()
    }

    // Returns false when nothing was requested (offline core, copy in flight).
    function copyViaCore(method, params, successText) {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) {
            ToastService.show("Not connected to the music core.", "error")
            return false
        }
        if (pendingCopyId.length > 0) {
            ToastService.show("A copy is already in progress.", "info")
            return false
        }
        pendingCopySuccess = successText || "Copied to clipboard."
        pendingCopyId = coreBridge.callAsyncParams(method, params)
        return true
    }

    // Release delegates one tick after close so the close animation is not
    // rendered against an empty model, and skip the release if a new menu was
    // opened in the meantime.
    onClosed: {
        var generation = openGeneration
        Qt.callLater(function () {
            if (helper.opened || generation !== helper.openGeneration) return
            helper.actions = []
            helper.pendingCopySuccess = ""
        })
    }

    background: Rectangle {
        implicitWidth: 260
        radius: Theme.radiusSm
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    // Repeater does not instantiate delegates when declared directly inside a
    // Menu (Popup): it has no visual parent item. Create the items explicitly
    // and insert them into the menu instead, which also keeps keyboard
    // navigation working through the menu's own list.
    Instantiator {
        id: actionInstantiator
        model: helper.actions
        active: true

        delegate: Component {
            MenuItem {
                id: item

                property var actionData: null
                readonly property bool isSeparator: actionData ? actionData.separator === true : false
                readonly property bool destructive: actionData ? actionData.destructive === true : false
                readonly property string actionId: actionData && actionData.id ? String(actionData.id) : ""
                readonly property string actionLabel: (isSeparator || !actionData) ? ""
                    : (actionData.label ? String(actionData.label) : "")
                readonly property string actionReason: (actionData && actionData.reason !== undefined)
                    ? String(actionData.reason) : ""
                readonly property string actionShortcut: (actionData && actionData.shortcut)
                    ? String(actionData.shortcut) : ""
                readonly property bool actionEnabled: actionData ? actionData.enabled !== false : true
                readonly property bool hasReason: !isSeparator && !actionEnabled && actionReason.length > 0

                objectName: isSeparator ? "contextMenuSeparator" : ("contextMenuAction_" + actionId)
                text: actionLabel
                enabled: actionEnabled
                hoverEnabled: !isSeparator
                implicitHeight: isSeparator ? 7 : (hasReason ? 54 : 30)

                Accessible.name: isSeparator ? "" : (actionLabel + (hasReason ? ". " + actionReason : ""))
                Accessible.description: hasReason ? actionReason : ""

                contentItem: Item {
                    implicitWidth: 236
                    implicitHeight: item.implicitHeight

                    Rectangle {
                        visible: item.isSeparator
                        anchors.verticalCenter: parent.verticalCenter
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.leftMargin: 8
                        anchors.rightMargin: 8
                        height: 1
                        color: Theme.borderSubtle
                    }

                    Column {
                        visible: !item.isSeparator
                        anchors.fill: parent
                        anchors.leftMargin: 10
                        anchors.rightMargin: 10
                        anchors.topMargin: item.hasReason ? 6 : 4
                        anchors.bottomMargin: 4
                        spacing: 2

                        Item {
                            width: parent.width
                            height: item.hasReason ? 18 : 22

                            Label {
                                id: labelItem
                                anchors.left: parent.left
                                anchors.verticalCenter: parent.verticalCenter
                                width: parent.width - (shortcutLabel.visible ? shortcutLabel.width + 10 : 0)
                                text: item.actionLabel
                                color: item.destructive
                                    ? Theme.statusError
                                    : (item.enabled ? Theme.textPrimary : Theme.textMuted)
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                                maximumLineCount: 1
                            }

                            Label {
                                id: shortcutLabel
                                objectName: "contextMenuShortcut"
                                anchors.right: parent.right
                                anchors.verticalCenter: parent.verticalCenter
                                visible: item.actionShortcut.length > 0
                                text: item.actionShortcut
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }
                        }

                        Label {
                            objectName: "contextMenuReason"
                            visible: item.hasReason
                            width: parent.width
                            text: item.actionReason
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                            maximumLineCount: 2
                            elide: Text.ElideRight
                        }
                    }
                }

                onTriggered: helper.actionTriggered(item.actionId)
            }
        }

        onObjectAdded: function (index, object) {
            // Instantiator delegates do not receive modelData for JS array
            // models, so bind the action explicitly before inserting.
            object.actionData = helper.actions[index]
            helper.insertItem(index, object)
        }
        onObjectRemoved: function (index, object) {
            helper.removeItem(object)
        }
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId !== helper.pendingCopyId) return
            helper.pendingCopyId = ""
            var message = error && error.length > 0 ? error : "Could not copy to clipboard."
            if (!ok || !data || !data.text) {
                ToastService.show(message, "error")
                helper.copyFailed("", message)
                return
            }
            if (coreBridge.copyToClipboard(String(data.text))) {
                ToastService.show(helper.pendingCopySuccess, "success")
            } else {
                var clipboardMessage = "Could not access the clipboard."
                ToastService.show(clipboardMessage, "error")
                helper.copyFailed("", clipboardMessage)
            }
        }
    }
}
