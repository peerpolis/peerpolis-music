import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 71: confirmation before a continuation replaces local playback or the
// manual "Play next" queue. It deliberately states that the other device is not affected:
// no M37.1 RPC can pause, stop or steer it.
Dialog {
    id: dialog

    objectName: "continuityConfirmDialog"
    title: qsTr("Continue from another device?")
    modal: true
    anchors.centerIn: parent
    width: Math.min(440, (parent ? parent.width : 440) - 2 * Theme.spaceLg)
    padding: Theme.spaceMd
    closePolicy: Popup.CloseOnEscape

    property var device: ({})
    property bool replacesPlaying: false
    property int manualQueueCount: 0

    readonly property string deviceName: {
        var name = device && device.device_name ? String(device.device_name).trim() : ""
        return name.length > 0 ? name : qsTr("your other device")
    }
    readonly property string stateName: {
        if (replacesPlaying && manualQueueCount > 0) return qsTr("Replaces playback and the play-next queue")
        if (replacesPlaying) return qsTr("Replaces playback")
        return qsTr("Replaces the play-next queue")
    }
    readonly property string stateHint: {
        if (replacesPlaying && manualQueueCount > 0) {
            return qsTr("Continuing from %1 stops playback on this device and clears the %2 tracks you queued next. %1 keeps playing and is not affected.")
                .arg(deviceName).arg(manualQueueCount)
        }
        if (replacesPlaying) {
            return qsTr("Continuing from %1 stops playback on this device. %1 keeps playing and is not affected.")
                .arg(deviceName)
        }
        return qsTr("Continuing from %1 clears the %2 tracks you queued next. %1 keeps playing and is not affected.")
            .arg(deviceName).arg(manualQueueCount)
    }

    signal confirmed()
    signal cancelled()

    function openFor(deviceData, playing, manualCount) {
        dialog.device = deviceData && typeof deviceData === "object" ? deviceData : ({})
        dialog.replacesPlaying = !!playing
        dialog.manualQueueCount = Math.max(0, Number(manualCount || 0))
        dialog.open()
    }

    background: Rectangle {
        color: Theme.bgElevated
        radius: Theme.radiusMd
        border.color: Theme.borderSubtle
        border.width: 1
    }

    Overlay.modal: Rectangle {
        color: Theme.tintColor(Theme.bgCanvas, 0.55)
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            objectName: "continuityConfirmStateLabel"
            Layout.fillWidth: true
            text: dialog.stateName
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
            wrapMode: Text.Wrap
            readonly property string stateName: dialog.stateName
            readonly property string stateHint: dialog.stateHint
            Accessible.role: Accessible.StaticText
            Accessible.name: dialog.stateName
            Accessible.description: dialog.stateHint

            HoverToolTip {
                text: dialog.stateHint
            }
        }

        Label {
            objectName: "continuityConfirmDetailLabel"
            Layout.fillWidth: true
            text: dialog.stateHint
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceSm
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }

            Button {
                id: cancelButton
                objectName: "continuityConfirmCancel"
                text: qsTr("Cancel")
                implicitHeight: Theme.touchTargetMin
                Accessible.name: qsTr("Cancel continuing from %1").arg(dialog.deviceName)
                Accessible.description: qsTr("Leaves this device's playback and queue unchanged")
                onClicked: {
                    dialog.cancelled()
                    dialog.close()
                }
                HoverToolTip { text: qsTr("Keep this device as it is") }
            }

            Button {
                objectName: "continuityConfirmContinue"
                text: qsTr("Continue")
                implicitHeight: Theme.touchTargetMin
                highlighted: true
                Accessible.name: qsTr("Continue from %1 and replace this device's session").arg(dialog.deviceName)
                Accessible.description: dialog.stateHint
                onClicked: {
                    dialog.confirmed()
                    dialog.close()
                }
                HoverToolTip { text: qsTr("Load %1's track and queue here, paused").arg(dialog.deviceName) }
            }
        }
    }

    onOpened: {
        Qt.callLater(function() {
            cancelButton.forceActiveFocus()
        })
    }
}
