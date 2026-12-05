import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Popup {
    id: host
    objectName: "toastHost"

    parent: Overlay.overlay
    modal: false
    focus: false
    closePolicy: Popup.NoAutoClose
    padding: 0
    width: Math.min(420, parent ? parent.width - 32 : 420)
    height: contentCol.implicitHeight
    x: parent ? (parent.width - width) / 2 : 0
    y: parent ? parent.height - height - 104 : 0
    visible: ToastService.toasts.length > 0
    background: Item {}

    contentItem: Column {
        id: contentCol
        spacing: 6

        Repeater {
            model: ToastService.toasts

            delegate: Rectangle {
                id: toastCard
                required property var modelData
                objectName: "toastItem_" + modelData.id
                width: host.width
                implicitHeight: toastRow.implicitHeight + 16
                radius: Theme.radiusSm
                color: Theme.bgElevated
                border.width: 1
                border.color: modelData.severity === "error"
                    ? Theme.statusError
                    : (modelData.severity === "warning" ? Theme.statusWarning : Theme.accent)

                property string severity: modelData.severity
                property string message: modelData.message

                Accessible.role: Accessible.StaticText
                Accessible.name: toastCard.message

                RowLayout {
                    id: toastRow
                    anchors.fill: parent
                    anchors.margins: 8
                    spacing: 8

                    Label {
                        Layout.fillWidth: true
                        text: toastCard.message
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    ToolButton {
                        objectName: "toastDismissButton"
                        visible: toastCard.severity === "error"
                        text: "×"
                        Accessible.name: qsTr("Dismiss notification")
                        implicitWidth: 24
                        implicitHeight: 24
                        onClicked: ToastService.dismiss(toastCard.modelData.id)
                        contentItem: Label {
                            text: "×"
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }

                        HoverToolTip {
                            text: qsTr("Dismiss notification")
                        }
                    }
                }

                Timer {
                    interval: toastCard.modelData.timeoutMs
                    running: true
                    repeat: false
                    onTriggered: ToastService.dismiss(toastCard.modelData.id)
                }
            }
        }
    }
}
