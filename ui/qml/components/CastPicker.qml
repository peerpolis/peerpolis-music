import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 66: the output-device picker.
//
// Presentation only: every decision (capability gate, track resolution, media
// URL, handoff, rollback) happens in Go and in CastController. The sheet never
// builds a URL, never talks to a renderer and never pauses playback itself.
OverlayPanel {
    id: sheet

    objectName: "castPicker"
    title: qsTr("Cast to")
    closeObjectName: "castPickerClose"
    minWidth: 380
    preferredWidth: 560
    minHeight: 360
    preferredHeight: 560
    initialFocusItem: refreshButton

    readonly property bool hasCtrl: typeof castController !== "undefined" && castController !== null
    readonly property var devices: hasCtrl ? castController.devices : []
    readonly property string pickerState: hasCtrl ? String(castController.pickerState) : "unsupported"
    readonly property bool casting: hasCtrl && castController.casting
    readonly property bool busy: hasCtrl && castController.busy
    readonly property string deviceName: hasCtrl ? String(castController.deviceName) : ""
    readonly property string noticeText: hasCtrl ? String(castController.notice) : ""
    readonly property string capabilityText: {
        if (!hasCtrl) return qsTr("Casting needs the peerpolisd LAN media server.")
        return castController.capabilityMessage.length > 0
            ? String(castController.capabilityMessage)
            : qsTr("Casting needs the peerpolisd LAN media server.")
    }
    readonly property bool paused: hasCtrl && (castController.transport === "PAUSED" || castController.transport === "PAUSED_PLAYBACK")
    // Guarded mirror of the live position: binding evaluation must never touch
    // castController when the host did not expose one (stub-based tests).
    readonly property real castPositionMs: hasCtrl ? castController.positionMs : 0

    onOpened: {
        if (hasCtrl) castController.refresh()
    }

    function selectDevice(device) {
        if (!hasCtrl || !device || !device.udn) return
        castController.startCast(String(device.udn))
    }

    function deviceSubtitle(device) {
        if (!device) return ""
        var parts = []
        if (device.kind_label && String(device.kind_label).length > 0) parts.push(String(device.kind_label))
        if (device.model && String(device.model).length > 0) parts.push(String(device.model))
        if (device.ip && String(device.ip).length > 0) parts.push(String(device.ip))
        return parts.join(" · ")
    }

    function formatPosition(ms) {
        if (typeof coreBridge !== "undefined" && coreBridge) return coreBridge.formatDurationMs(ms)
        return ""
    }

    body: ColumnLayout {
        spacing: Theme.spaceSm
        anchors.fill: parent
        anchors.margins: Theme.spaceMd

        CapabilityNotice {
            objectName: "castCapabilityNotice"
            Layout.fillWidth: true
            visible: sheet.pickerState === "unsupported"
            probed: true
            supported: false
            message: sheet.capabilityText
        }

        // Active session card.
        Rectangle {
            objectName: "castActiveDeviceCard"
            Layout.fillWidth: true
            visible: sheet.casting
            implicitHeight: activeColumn.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgSurface
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: activeColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                Label {
                    objectName: "castActiveDeviceLabel"
                    Layout.fillWidth: true
                    text: sheet.deviceName
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    elide: Text.ElideRight
                    Accessible.role: Accessible.StaticText
                    Accessible.name: text
                }
                Label {
                    Layout.fillWidth: true
                    text: sheet.paused
                        ? qsTr("Paused at %1").arg(sheet.formatPosition(sheet.castPositionMs))
                        : qsTr("Playing at %1").arg(sheet.formatPosition(sheet.castPositionMs))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    Accessible.role: Accessible.StaticText
                    Accessible.name: text
                }
                RowLayout {
                    spacing: Theme.spaceXs
                    Layout.fillWidth: true

                    ToolButton {
                        id: pauseButton
                        objectName: "castPickerPauseButton"
                        visible: sheet.casting && !sheet.paused
                        implicitWidth: 32
                        implicitHeight: 28
                        Accessible.name: qsTr("Pause on %1").arg(sheet.deviceName)
                        Accessible.description: qsTr("Pauses playback on the cast device.")
                        onClicked: castController.togglePlayPause()
                        contentItem: Icon {
                            name: "pause"
                            size: Theme.iconSm
                            color: Theme.textSecondary
                        }
                        HoverToolTip { text: qsTr("Pause on %1").arg(sheet.deviceName) }
                    }
                    ToolButton {
                        id: resumeButton
                        objectName: "castPickerResumeButton"
                        visible: sheet.casting && sheet.paused
                        implicitWidth: 32
                        implicitHeight: 28
                        Accessible.name: qsTr("Resume on %1").arg(sheet.deviceName)
                        Accessible.description: qsTr("Resumes playback on the cast device.")
                        onClicked: castController.togglePlayPause()
                        contentItem: Icon {
                            name: "play_arrow"
                            size: Theme.iconSm
                            color: Theme.textSecondary
                        }
                        HoverToolTip { text: qsTr("Resume on %1").arg(sheet.deviceName) }
                    }
                    ToolButton {
                        id: stopButton
                        objectName: "castPickerStopButton"
                        implicitWidth: 96
                        implicitHeight: 28
                        text: qsTr("Stop casting")
                        Accessible.name: text
                        Accessible.description: qsTr("Stops the cast device and leaves playback paused here.")
                        onClicked: {
                            castController.stopCast()
                            sheet.close()
                        }
                        HoverToolTip { text: qsTr("Stops the cast device and leaves playback paused here.") }
                    }
                    Item { Layout.fillWidth: true }
                }
            }
        }

        Label {
            objectName: "castNotCastableNotice"
            Layout.fillWidth: true
            visible: !sheet.casting && sheet.noticeText.length > 0 && sheet.pickerState !== "error"
            text: sheet.noticeText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
            Accessible.description: qsTr("Status notice for the current cast attempt.")
        }

        RowLayout {
            objectName: "castDiscoveringState"
            Layout.fillWidth: true
            visible: sheet.pickerState === "discovering"
            spacing: Theme.spaceSm
            BusyIndicator {
                running: parent.visible
                implicitWidth: 20
                implicitHeight: 20
            }
            Label {
                Layout.fillWidth: true
                text: qsTr("Looking for devices…")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                Accessible.role: Accessible.StaticText
                Accessible.name: text
            }
        }

        Label {
            objectName: "castEmptyState"
            Layout.fillWidth: true
            visible: sheet.pickerState === "empty"
            text: qsTr("No cast devices found.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
            Accessible.description: qsTr("Make sure your TV or speaker is on the same network.")
        }

        Label {
            objectName: "castErrorState"
            Layout.fillWidth: true
            visible: sheet.pickerState === "error"
            text: sheet.noticeText.length > 0 ? sheet.noticeText : qsTr("Couldn't search for cast devices.")
            color: Theme.statusWarning
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
        }

        ListView {
            id: deviceList
            objectName: "castPickerDeviceList"
            Layout.fillWidth: true
            Layout.fillHeight: true
            // Always visible: a Layout item that starts hidden can be laid out at
            // zero height and never recover when it becomes visible later.
            visible: true
            clip: true
            spacing: Theme.spaceXs
            model: sheet.devices
            currentIndex: 0
            boundsBehavior: Flickable.StopAtBounds
            activeFocusOnTab: true
            // Keep the list itself focused: with key navigation disabled the
            // explicit Keys handlers below own Up/Down/Return.
            keyNavigationEnabled: false

            Keys.onUpPressed: function(event) {
                if (currentIndex > 0) currentIndex--
                event.accepted = true
            }
            Keys.onDownPressed: function(event) {
                if (currentIndex < count - 1) currentIndex++
                event.accepted = true
            }
            Keys.onReturnPressed: function(event) {
                if (count > 0) sheet.selectDevice(model[currentIndex])
                event.accepted = true
            }
            Keys.onEnterPressed: function(event) {
                if (count > 0) sheet.selectDevice(model[currentIndex])
                event.accepted = true
            }

            delegate: Button {
                id: deviceRow
                objectName: "castPickerDevice_" + index
                width: ListView.view ? ListView.view.width : 0
                height: 56
                focusPolicy: Qt.NoFocus
                enabled: !sheet.busy
                onClicked: sheet.selectDevice(modelData)
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: deviceRow.hovered && deviceRow.enabled ? Theme.bgHover : Theme.bgSurface
                    border.color: deviceRow.activeFocus ? Theme.accent : Theme.borderSubtle
                    border.width: deviceRow.activeFocus ? 1 : 1
                }
                contentItem: ColumnLayout {
                    spacing: 2
                    Label {
                        Layout.fillWidth: true
                        text: modelData.name ? String(modelData.name) : qsTr("Cast device")
                        color: deviceRow.enabled ? Theme.textPrimary : Theme.textMuted
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                        elide: Text.ElideRight
                    }
                    Label {
                        Layout.fillWidth: true
                        text: sheet.deviceSubtitle(modelData)
                            + (modelData.stale === true ? " · " + qsTr("Recently seen") : "")
                            + (modelData.last_used === true ? " · " + qsTr("Last used") : "")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideRight
                    }
                }
                Accessible.name: modelData.name ? String(modelData.name) : qsTr("Cast device")
                Accessible.description: (modelData.kind_label ? String(modelData.kind_label) + ". " : "")
                    + qsTr("Play the current track on this device, continuing from here.")
                HoverToolTip {
                    text: modelData.stale === true
                        ? qsTr("Play on %1 (recently seen).").arg(modelData.name ? String(modelData.name) : qsTr("this device"))
                        : qsTr("Play on %1, continuing from here.").arg(modelData.name ? String(modelData.name) : qsTr("this device"))
                }
            }

            onCountChanged: {
                if (count > 0 && visible) deviceList.forceActiveFocus()
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("Casting uses the LAN media server; nothing is downloaded twice.")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
                Accessible.role: Accessible.StaticText
                Accessible.name: text
            }

            ToolButton {
                id: refreshButton
                objectName: "castPickerRefreshButton"
                implicitWidth: 32
                implicitHeight: 28
                enabled: !sheet.busy
                Accessible.name: qsTr("Refresh cast devices")
                Accessible.description: qsTr("Searches the local network again.")
                onClicked: if (sheet.hasCtrl) castController.refresh()
                contentItem: Icon {
                    name: "refresh"
                    size: Theme.iconSm
                    color: refreshButton.enabled ? Theme.textSecondary : Theme.textMuted
                }
                HoverToolTip { text: qsTr("Refresh cast devices") }
            }
        }
    }
}
