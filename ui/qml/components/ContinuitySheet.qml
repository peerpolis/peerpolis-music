import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 71: the devices surface.
//
// It lists the latest state per device from the Tier 0 self-group and offers
// "Continue on this device", which loads the track, queue and playhead here and always
// stays paused until the user presses Play. Nothing in this file can pause, stop or steer
// another device, and no internal identity (device id, content id, pieces root, group id,
// path or URL) is rendered. Continue is emitted upward so the owner can ask for
// confirmation before replacing an active local session.
OverlayPanel {
    id: sheet

    objectName: "continuitySheet"
    title: qsTr("Your devices")
    closeObjectName: "continuitySheetClose"
    minWidth: 360
    preferredWidth: 600
    minHeight: 320
    preferredHeight: 560

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    property bool devicesLoaded: false
    property bool loading: false
    property string errorMessage: ""
    property bool connected: false
    property bool supported: false
    property bool probed: false
    property bool continuityEnabled: true
    property bool promptEnabled: true
    property string selfDeviceName: ""
    property bool selfAmbiguous: false
    property string capabilityMessage: ""
    property var devices: []
    property var neverAskIds: []
    property string pendingListReqId: ""
    property string pendingNeverAskReqId: ""
    property string pendingNeverAskDeviceId: ""

    signal continueRequested(var device)
    signal openSettingsRequested()

    readonly property bool checking: connected && !probed && !devicesLoaded

    function sortedDevices() {
        var list = devices && devices.length !== undefined ? devices.slice() : []
        list.sort(function(a, b) {
            if (!!a.is_self !== !!b.is_self) return a.is_self ? 1 : -1
            return Number(b.updated_at_ms || 0) - Number(a.updated_at_ms || 0)
        })
        return list
    }

    function onlySelf() {
        var list = sortedDevices()
        return list.length === 1 && list[0].is_self === true
    }

    function formatPosition(ms) {
        var value = Math.max(0, Number(ms || 0))
        return sheet.hasBridge ? coreBridge.formatDurationMs(value) : formatLocal(value)
    }

    function formatLocal(ms) {
        var total = Math.floor(Math.max(0, ms) / 1000)
        var minutes = Math.floor(total / 60)
        var seconds = total % 60
        return minutes + ":" + (seconds < 10 ? "0" + seconds : String(seconds))
    }

    function relativeAge(ms) {
        var seconds = Math.floor(Math.max(0, Number(ms || 0)) / 1000)
        if (seconds < 60) return qsTr("just now")
        var minutes = Math.floor(seconds / 60)
        if (minutes < 60) return qsTr("%1 minutes ago").arg(minutes)
        var hours = Math.floor(minutes / 60)
        if (hours < 24) return qsTr("%1 hours ago").arg(hours)
        return qsTr("%1 days ago").arg(Math.floor(hours / 24))
    }

    function deviceName(device) {
        var name = device && device.device_name ? String(device.device_name).trim() : ""
        return name.length > 0 ? name : qsTr("Unnamed device")
    }

    function stateText(device) {
        switch (String(device.state || "")) {
        case "playing_now": return qsTr("Playing now")
        case "playing_stale": return qsTr("Last reported playing")
        case "radio": return qsTr("Live radio")
        case "unknown_track": return qsTr("Track details unavailable")
        case "unknown_time": return qsTr("Last seen: unknown")
        default: return qsTr("Paused")
        }
    }

    function stateHint(device) {
        switch (String(device.state || "")) {
        case "playing_now":
            return qsTr("This device reported playback in the last five minutes.")
        case "playing_stale":
            return qsTr("This device last reported playback a while ago; it may no longer be playing.")
        case "radio":
            return qsTr("A live radio position cannot be resumed.")
        case "unknown_track":
            return qsTr("This device did not share any track details, so there is nothing to continue.")
        case "unknown_time":
            return qsTr("This device did not report a usable timestamp.")
        default:
            return qsTr("Paused at the position below when this device last reported.")
        }
    }

    function detailText(device) {
        var parts = []
        var track = device.track && typeof device.track === "object" ? device.track : ({})
        var title = track.title ? String(track.title).trim() : ""
        var artist = track.artist ? String(track.artist).trim() : ""
        if (title.length > 0) parts.push(artist.length > 0 ? (title + " — " + artist) : title)
        if (Number(device.position_ms || 0) > 0) {
            parts.push(qsTr("at %1").arg(formatPosition(device.position_ms)))
        }
        if (String(device.state || "") === "radio") {
            parts.push(qsTr("live stream"))
        } else if (device.updated_at_ms && Number(device.updated_at_ms) > 0) {
            parts.push(qsTr("last seen %1").arg(relativeAge(Number(device.age_ms || 0))))
        }
        if (device.queue && Number(device.queue.count || 0) > 0) {
            parts.push(qsTr("Track %1 of %2").arg(Number(device.queue.index || 0) + 1).arg(Number(device.queue.count)))
        }
        return parts.join(" · ")
    }

    function canContinue(device) {
        return !!(device && device.resumable === true && device.is_self !== true)
    }

    function canSearch(device) {
        return !!(device && device.searchable === true && device.is_self !== true)
    }

    function isNeverAsk(deviceId) {
        for (var i = 0; i < neverAskIds.length; ++i) {
            if (String(neverAskIds[i]) === String(deviceId)) return true
        }
        return false
    }

    function refresh() {
        errorMessage = ""
        if (!hasBridge || !coreBridge.coreConnected) {
            connected = false
            errorMessage = qsTr("Connect to PeerPolis Core to see your devices.")
            return
        }
        loading = true
        pendingListReqId = coreBridge.callAsyncParams("continuity.list", { max_age_days: 30 })
    }

    function applyListData(data) {
        connected = data.connected === true
        supported = data.supported === true
        probed = data.probed === true
        continuityEnabled = data.enabled !== false
        promptEnabled = data.prompt_enabled !== false
        selfDeviceName = data.self_device_name ? String(data.self_device_name) : ""
        selfAmbiguous = data.self_ambiguous === true
        capabilityMessage = data.message ? String(data.message) : ""
        devices = data.devices && data.devices.length !== undefined ? data.devices : []
        neverAskIds = data.never_ask_device_ids && data.never_ask_device_ids.length !== undefined
            ? data.never_ask_device_ids : []
        devicesLoaded = true
    }

    function setNeverAsk(device, never) {
        if (!hasBridge || !device || !device.device_id) return
        pendingNeverAskDeviceId = String(device.device_id)
        pendingNeverAskReqId = coreBridge.callAsyncParams("continuity.setNeverAsk", {
            device_id: String(device.device_id),
            never: !!never
        })
    }

    function applyNeverAskData(data) {
        neverAskIds = data && data.never_ask_device_ids && data.never_ask_device_ids.length !== undefined
            ? data.never_ask_device_ids : []
    }

    onOpened: refresh()

    body: ColumnLayout {
        spacing: Theme.spaceSm
        anchors.fill: parent
        anchors.margins: Theme.spaceMd

        Label {
            objectName: "continuityHonestyLine"
            Layout.fillWidth: true
            text: qsTr("Nothing starts playing on another device. Continue always starts paused here.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
            Accessible.description: qsTr("Continuing never starts playback until you press Play, and never changes the other device.")
        }

        CapabilityNotice {
            objectName: "continuityCapabilityNotice"
            Layout.fillWidth: true
            visible: sheet.connected && (sheet.checking || !sheet.supported)
            probed: sheet.probed
            supported: sheet.supported
            message: sheet.capabilityMessage.length > 0
                ? sheet.capabilityMessage
                : qsTr("Update PeerPolis Core to use continuity.")
        }

        Label {
            objectName: "continuityDisconnectedState"
            Layout.fillWidth: true
            visible: sheet.devicesLoaded && !sheet.connected
            text: qsTr("Connect to PeerPolis Core to see your devices.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
        }

        Label {
            objectName: "continuityEmptyState"
            Layout.fillWidth: true
            visible: sheet.devicesLoaded && sheet.supported && sheet.continuityEnabled && sheet.devices.length === 0
            text: qsTr("No other devices yet. Play something on another device signed in to this account and it will show up here. Devices that haven't reported in 30 days drop off this list, and devices removed from your account don't appear here.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            readonly property string stateName: qsTr("No devices")
            readonly property string stateHint: qsTr("No other device has shared playback with this account recently.")
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint

            HoverToolTip { text: qsTr("Only devices signed in to this account that reported playback in the last 30 days are listed.") }
        }

        Label {
            objectName: "continuitySelfOnlyState"
            Layout.fillWidth: true
            visible: sheet.devicesLoaded && sheet.supported && sheet.continuityEnabled && sheet.onlySelf()
            text: qsTr("This is the only device on your account.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            Accessible.role: Accessible.StaticText
            Accessible.name: text
        }

        Label {
            objectName: "continuityDisabledState"
            Layout.fillWidth: true
            visible: sheet.devicesLoaded && !sheet.continuityEnabled
            text: qsTr("Cross-device continuity is off. Turn it on in Settings to share and continue playback between your devices.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            readonly property string stateName: qsTr("Cross-device continuity is off")
            readonly property string stateHint: qsTr("Enable it in Settings to share this device's playback and continue from other devices.")
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint

            HoverToolTip { text: parent.stateHint }
        }

        RowLayout {
            Layout.fillWidth: true
            visible: sheet.devicesLoaded && !sheet.continuityEnabled
            spacing: Theme.spaceSm
            Item { Layout.fillWidth: true }
            Button {
                objectName: "continuityOpenSettingsButton"
                text: qsTr("Open Settings")
                implicitHeight: Theme.touchTargetMin
                Accessible.name: qsTr("Open Settings")
                Accessible.description: qsTr("Opens the cross-device continuity settings")
                onClicked: sheet.openSettingsRequested()
                HoverToolTip { text: qsTr("Turn on cross-device continuity") }
            }
        }

        Rectangle {
            objectName: "continuityErrorState"
            Layout.fillWidth: true
            visible: sheet.errorMessage.length > 0
            implicitHeight: errorColumn.implicitHeight + 2 * Theme.spaceSm
            color: Theme.tintColor(Theme.statusError, 0.12)
            radius: Theme.radiusSm
            border.color: Theme.statusError
            border.width: 1
            readonly property string stateName: qsTr("Devices unavailable")
            readonly property string stateHint: qsTr("The device list could not be loaded.")
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: sheet.errorMessage

            ColumnLayout {
                id: errorColumn
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                Label {
                    objectName: "continuityErrorLabel"
                    Layout.fillWidth: true
                    text: qsTr("Couldn't load your devices. %1").arg(sheet.errorMessage)
                    color: Theme.statusError
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }
                    Button {
                        objectName: "continuityRefreshButton"
                        text: qsTr("Try again")
                        implicitHeight: Theme.touchTargetMin
                        Accessible.name: qsTr("Try again")
                        Accessible.description: qsTr("Reloads the device list")
                        onClicked: sheet.refresh()
                        HoverToolTip { text: qsTr("Reload the device list") }
                    }
                }
            }

            HoverToolTip { text: sheet.errorMessage }
        }

        Label {
            objectName: "continuityLoadingState"
            Layout.fillWidth: true
            visible: sheet.loading || sheet.checking
            text: sheet.checking ? qsTr("Checking PeerPolis Core…") : qsTr("Loading your devices…")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            Accessible.role: Accessible.StaticText
            Accessible.name: text
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            visible: sheet.devicesLoaded && sheet.supported && sheet.continuityEnabled && sheet.devices.length > 0
            clip: true
            ScrollBar.vertical.policy: ScrollBar.AsNeeded

            ColumnLayout {
                width: parent.width
                spacing: Theme.spaceSm

                Repeater {
                    model: sheet.sortedDevices()

                    delegate: Rectangle {
                        id: deviceRow
                        required property int index
                        required property var modelData

                        readonly property string rowDeviceName: sheet.deviceName(modelData)
                        readonly property string rowStateText: sheet.stateText(modelData)
                        readonly property string rowDetail: sheet.detailText(modelData)
                        readonly property bool rowSelf: modelData.is_self === true
                        readonly property bool rowNeverAsk: sheet.isNeverAsk(modelData.device_id)
                        readonly property string rowAccessibleName: {
                            var parts = [rowDeviceName, rowStateText]
                            if (rowDetail.length > 0) parts.push(rowDetail)
                            return parts.join(", ")
                        }

                        objectName: "continuityDeviceRow_" + String(modelData.device_id || index)
                        Layout.fillWidth: true
                        implicitHeight: rowColumn.implicitHeight + 2 * Theme.spaceSm
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        Accessible.role: Accessible.ListItem
                        Accessible.name: rowAccessibleName
                        Accessible.description: sheet.stateHint(modelData)

                        ColumnLayout {
                            id: rowColumn
                            anchors.left: parent.left
                            anchors.right: parent.right
                            anchors.top: parent.top
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceXs

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    objectName: "continuityDeviceName_" + String(modelData.device_id || index)
                                    Layout.fillWidth: true
                                    text: deviceRow.rowDeviceName
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Rectangle {
                                    objectName: "continuitySelfBadge_" + String(modelData.device_id || index)
                                    visible: deviceRow.rowSelf
                                    implicitWidth: selfLabel.implicitWidth + 2 * Theme.spaceSm
                                    implicitHeight: selfLabel.implicitHeight + 4
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.accent, 0.18)
                                    border.color: Theme.accent
                                    border.width: 1
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: qsTr("This device")

                                    Label {
                                        id: selfLabel
                                        anchors.centerIn: parent
                                        text: qsTr("This device")
                                        color: Theme.accent
                                        font.pixelSize: Theme.fontXs
                                    }
                                }

                                Label {
                                    objectName: "continuityDeviceState_" + String(modelData.device_id || index)
                                    text: deviceRow.rowStateText
                                    color: String(modelData.state || "") === "playing_now" ? Theme.accent : Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    readonly property string stateName: deviceRow.rowStateText
                                    readonly property string stateHint: sheet.stateHint(modelData)
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: stateName
                                    Accessible.description: stateHint

                                    HoverToolTip { text: parent.stateHint }
                                }
                            }

                            Label {
                                objectName: "continuityDeviceDetail_" + String(modelData.device_id || index)
                                Layout.fillWidth: true
                                text: deviceRow.rowDetail
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "continuityDeviceSelfNote_" + String(modelData.device_id || index)
                                Layout.fillWidth: true
                                visible: deviceRow.rowSelf
                                text: qsTr("This is the device you're using.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }

                            Label {
                                objectName: "continuityDeviceBlockNote_" + String(modelData.device_id || index)
                                Layout.fillWidth: true
                                visible: !deviceRow.rowSelf && (String(modelData.state || "") === "radio"
                                    || String(modelData.state || "") === "unknown_track")
                                text: String(modelData.state || "") === "radio"
                                    ? qsTr("Live radio can't be continued — this device is playing a live station.")
                                    : qsTr("This device didn't share any track details.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Item { Layout.fillWidth: true }

                                Button {
                                    objectName: "continuitySearchButton_" + String(modelData.device_id || index)
                                    visible: sheet.canSearch(modelData)
                                    text: qsTr("Search for “%1”").arg(modelData.track && modelData.track.title
                                        ? String(modelData.track.title) : qsTr("this track"))
                                    implicitHeight: Theme.touchTargetMin
                                    Accessible.name: qsTr("Search for %1").arg(modelData.track && modelData.track.title
                                        ? String(modelData.track.title) : qsTr("this track"))
                                    Accessible.description: qsTr("Track identity wasn't shared; search by title and artist instead")
                                    onClicked: sheet.continueRequested(modelData)
                                    HoverToolTip { text: qsTr("Search by title and artist; track identity wasn't shared") }
                                }

                                Button {
                                    objectName: "continuityContinueButton_" + String(modelData.device_id || index)
                                    visible: sheet.canContinue(modelData)
                                    text: qsTr("Continue on this device")
                                    implicitHeight: Theme.touchTargetMin
                                    highlighted: true
                                    Accessible.name: qsTr("Continue from %1 on this device").arg(deviceRow.rowDeviceName)
                                    Accessible.description: qsTr("Loads that track, queue and position here, paused until you press Play")
                                    onClicked: sheet.continueRequested(modelData)
                                    HoverToolTip { text: qsTr("Loads here paused; %1 is not affected").arg(deviceRow.rowDeviceName) }
                                }

                                Button {
                                    objectName: "continuityNeverAskButton_" + String(modelData.device_id || index)
                                    visible: !deviceRow.rowSelf
                                    text: deviceRow.rowNeverAsk ? qsTr("Ask about this device") : qsTr("Never ask about this")
                                    implicitHeight: Theme.touchTargetMin
                                    enabled: sheet.pendingNeverAskReqId.length === 0
                                    Accessible.name: deviceRow.rowNeverAsk
                                        ? qsTr("Ask about %1 again on launch").arg(deviceRow.rowDeviceName)
                                        : qsTr("Never ask about %1 on launch").arg(deviceRow.rowDeviceName)
                                    Accessible.description: qsTr("Only changes the launch offer; the device stays listed and continuable")
                                    onClicked: sheet.setNeverAsk(modelData, !deviceRow.rowNeverAsk)
                                    HoverToolTip { text: qsTr("Only changes the launch offer; the device stays listed") }
                                }
                            }
                        }
                    }
                }
            }
        }

        Item { Layout.fillHeight: true; visible: !sheet.devicesLoaded || sheet.devices.length === 0 }
    }

    Connections {
        target: sheet.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "continuity.list" && requestId === sheet.pendingListReqId) {
                sheet.pendingListReqId = ""
                sheet.loading = false
                if (!ok) {
                    sheet.errorMessage = error && String(error).length > 0
                        ? String(error)
                        : qsTr("The device list could not be loaded.")
                    return
                }
                sheet.applyListData(data && typeof data === "object" ? data : ({}))
                return
            }
            if (method === "continuity.setNeverAsk" && requestId === sheet.pendingNeverAskReqId) {
                sheet.pendingNeverAskReqId = ""
                sheet.pendingNeverAskDeviceId = ""
                if (!ok) {
                    ToastService.show(error && String(error).length > 0
                        ? String(error)
                        : qsTr("Could not save the device preference."), "error", "continuity-never-ask")
                    return
                }
                sheet.applyNeverAskData(data && typeof data === "object" ? data : ({}))
                return
            }
        }
    }
}
