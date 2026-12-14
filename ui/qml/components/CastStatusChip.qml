import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 66: compact "casting" indicator for the player bar.
//
// It is display-only: transport and stop live in CastPicker. When the cast
// controller is absent (stub-based tests) the chip is not created at all.
Rectangle {
    id: chip

    objectName: "playerCastChip"

    readonly property bool hasCtrl: typeof castController !== "undefined" && castController !== null
    readonly property string deviceName: hasCtrl ? String(castController.deviceName) : ""
    readonly property bool paused: hasCtrl && (castController.transport === "PAUSED" || castController.transport === "PAUSED_PLAYBACK")
    readonly property string stateText: {
        if (!hasCtrl || deviceName.length === 0) return ""
        return paused ? qsTr("Paused on %1").arg(deviceName) : qsTr("Playing on %1").arg(deviceName)
    }

    visible: hasCtrl && castController.casting
    implicitWidth: visible ? chipRow.implicitWidth + Theme.spaceSm : 0
    implicitHeight: 24
    radius: Theme.radiusPill
    color: Theme.tintColor(Theme.accent, 0.14)
    border.color: Theme.accent
    border.width: 1

    RowLayout {
        id: chipRow
        anchors.centerIn: parent
        spacing: Theme.spaceXs

        Label {
            text: "▸"
            color: Theme.accent
            font.pixelSize: Theme.fontXs
            font.bold: true
        }
        Label {
            id: chipLabel
            text: chip.stateText
            color: Theme.textPrimary
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
            Layout.maximumWidth: 180
        }
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: chip.stateText
    Accessible.description: qsTr("Playback is controlled by the cast device.")

    HoverToolTip {
        text: qsTr("Casting. Open Cast to pause, seek or stop.")
    }
}
