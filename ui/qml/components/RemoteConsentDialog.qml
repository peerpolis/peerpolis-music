import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 70: the target-side consent prompt for a remote controller.
// It is shown only when the daemon forwards an explicit "ask to control" request;
// commands themselves never open a dialog.
Dialog {
    id: dialog

    objectName: "remoteConsentDialog"
    title: qsTr("Allow remote control?")
    modal: true
    anchors.centerIn: parent
    width: Math.min(440, (parent ? parent.width : 440) - 2 * Theme.spaceLg)
    padding: Theme.spaceMd
    closePolicy: Popup.CloseOnEscape

    property var request: ({})
    property bool volumeAllowed: false
    property bool busy: false

    readonly property string controllerLabel: {
        if (!request) return qsTr("another device")
        var label = request.controller_label ? String(request.controller_label).trim() : ""
        return label.length > 0 ? label : qsTr("another device")
    }
    readonly property var grantedScopes: {
        var scopes = ["transport"]
        if (volumeAllowed) scopes.push("volume")
        return scopes
    }

    signal allowRequested(var scopes)
    signal denyRequested()

    function openFor(req) {
        request = req && typeof req === "object" ? req : ({})
        volumeAllowed = false
        busy = false
        open()
    }

    onOpened: allowButton.forceActiveFocus()
    onClosed: {
        if (!busy && request && request.request_id) {
            dialog.denyRequested()
        }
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
            objectName: "remoteConsentTitle"
            Layout.fillWidth: true
            text: qsTr("Allow %1 to control playback on this computer?").arg(dialog.controllerLabel)
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
            Accessible.description: qsTr("Only the controls you allow below can be used, and you can revoke access at any time in Settings.")

            HoverToolTip {
                text: qsTr("Another device is asking to control this player. Only the controls you allow below can be used, and you can revoke access at any time.")
            }
        }

        Label {
            objectName: "remoteConsentDetail"
            Layout.fillWidth: true
            text: qsTr("Play, pause, next, previous and seek are always included. Volume is optional. You can revoke this at any time in Settings → Remote control.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        CheckBox {
            id: volumeToggle
            objectName: "remoteConsentVolumeToggle"
            Layout.fillWidth: true
            text: qsTr("Also allow changing the volume")
            checked: dialog.volumeAllowed
            enabled: !dialog.busy
            implicitHeight: Theme.touchTargetMin
            Accessible.name: text
            Accessible.description: qsTr("Lets the controller change this computer's volume")
            onToggled: dialog.volumeAllowed = checked

            HoverToolTip {
                text: qsTr("Lets the controller change the volume here")
            }
        }

        Label {
            objectName: "remoteConsentExpiry"
            Layout.fillWidth: true
            text: qsTr("This request expires in one minute.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceSm
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }

            Button {
                objectName: "remoteConsentDeny"
                text: qsTr("Deny")
                implicitHeight: Theme.touchTargetMin
                enabled: !dialog.busy
                Accessible.name: qsTr("Deny remote control")
                Accessible.description: qsTr("The controller will not be able to control this player")
                onClicked: {
                    dialog.busy = true
                    dialog.denyRequested()
                    dialog.close()
                }
                HoverToolTip { text: qsTr("Do not allow this controller") }
            }

            Button {
                id: allowButton
                objectName: "remoteConsentAllow"
                text: qsTr("Allow")
                implicitHeight: Theme.touchTargetMin
                enabled: !dialog.busy
                Accessible.name: qsTr("Allow %1 to control this player").arg(dialog.controllerLabel)
                Accessible.description: qsTr("Shares the allowed controls with this controller")
                onClicked: {
                    dialog.busy = true
                    dialog.volumeAllowed = volumeToggle.checked
                    dialog.allowRequested(dialog.grantedScopes)
                    dialog.close()
                }
                HoverToolTip { text: qsTr("Allow remote control") }
            }
        }
    }
}
