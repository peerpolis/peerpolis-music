import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Menu {
    id: helper
    objectName: "contextMenuHelper"

    property var actions: []
    property string pendingCopyId: ""
    property string pendingCopySuccess: ""

    signal actionTriggered(string actionId)

    function openFor(anchorItem, actionList, x, y) {
        actions = actionList || []
        if (anchorItem && x !== undefined && y !== undefined) {
            popup(anchorItem, x, y)
        } else if (anchorItem) {
            popup(anchorItem)
        }
    }

    function copyViaCore(method, params, successText) {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        if (pendingCopyId.length > 0) return
        pendingCopySuccess = successText || "Copied to clipboard."
        pendingCopyId = coreBridge.callAsyncParams(method, params)
    }

    background: Rectangle {
        implicitWidth: 232
        radius: Theme.radiusSm
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    Repeater {
        model: helper.actions

        delegate: MenuItem {
            id: item
            required property var modelData
            readonly property bool isSeparator: modelData && modelData.separator === true
            text: isSeparator ? "" : (modelData && modelData.label ? String(modelData.label) : "")
            enabled: !isSeparator && (!modelData || modelData.enabled !== false)
            implicitHeight: isSeparator ? 7 : 30
            hoverEnabled: !isSeparator
            contentItem: Label {
                text: {
                    if (item.isSeparator) return ""
                    var base = item.text
                    if (item.modelData && item.modelData.shortcut)
                        base += "    " + item.modelData.shortcut
                    return base
                }
                color: item.isSeparator
                    ? "transparent"
                    : (item.modelData && item.modelData.destructive
                        ? Theme.statusError
                        : (item.enabled ? Theme.textPrimary : Theme.textMuted))
                font.pixelSize: Theme.fontXs
                verticalAlignment: Text.AlignVCenter
                leftPadding: 8
            }
            onTriggered: helper.actionTriggered(item.modelData ? item.modelData.id : "")
            ToolTip.visible: hovered && !enabled && !isSeparator && item.modelData && item.modelData.reason
            ToolTip.text: item.modelData && item.modelData.reason ? String(item.modelData.reason) : ""
        }
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId !== helper.pendingCopyId) return
            helper.pendingCopyId = ""
            if (!ok || !data || !data.text) {
                ToastService.show(error && error.length > 0 ? error : "Could not copy to clipboard.", "error")
                return
            }
            if (coreBridge.copyToClipboard(String(data.text))) {
                ToastService.show(helper.pendingCopySuccess, "success")
            } else {
                ToastService.show("Could not access the clipboard.", "error")
            }
        }
    }
}
