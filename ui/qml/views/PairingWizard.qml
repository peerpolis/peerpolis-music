import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Dialog {
    id: pairingWizard

    title: qsTr("Multi-Device Pairing & Linked Devices")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(780, parent ? Math.max(360, parent.width - 32) : 780)
    height: Math.min(680, parent ? Math.max(460, parent.height - 48) : 680)
    standardButtons: Dialog.Close

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.coreConnected && coreBridge.daemonConnected
    readonly property bool narrowLayout: width < 560

    property string activeTab: "host" // "host" | "join" | "devices"
    property string statusMessage: ""
    property bool statusIsError: false

    // Tab 1: Host Pairing state
    property string hostDeviceLabel: ""
    property int hostTtlSeconds: 300
    property var hostSession: null
    property bool hostBusy: false
    property int hostRemainingSec: 0
    property string reqHostCreateId: ""
    property string reqHostPollId: ""
    property string reqHostConfirmId: ""

    // Tab 2: Join Pairing state
    property string joinUriInput: ""
    property string joinDeviceLabel: ""
    property var joinSession: null
    property bool joinBusy: false
    property string reqJoinId: ""
    property string reqJoinPollId: ""
    property string reqJoinConfirmId: ""

    // Tab 3: Linked Devices state
    property bool includeRevoked: false
    property var devicesList: []
    property bool devicesLoading: false
    property string pendingRevokeDeviceId: ""
    property string pendingRevokeDeviceName: ""
    property string revokeReasonInput: ""
    property bool revokeBusy: false
    property string reqDevicesListId: ""
    property string reqDeviceRevokeId: ""

    readonly property var ttlOptions: [
        { seconds: 120, label: qsTr("2 minutes") },
        { seconds: 300, label: qsTr("5 minutes (Default)") },
        { seconds: 600, label: qsTr("10 minutes") },
        { seconds: 900, label: qsTr("15 minutes") },
        { seconds: 1800, label: qsTr("30 minutes") }
    ]

    function isActiveSessionState(stateStr) {
        return stateStr === "WAITING_FOR_PEER" || stateStr === "AWAITING_SAS_CONFIRM"
    }

    function formatCountdown(sec) {
        var s = Math.max(0, Math.floor(sec))
        var m = Math.floor(s / 60)
        var r = s % 60
        return m + ":" + (r < 10 ? "0" + r : String(r))
    }

    function stateColor(stateStr) {
        if (stateStr === "COMPLETED") return Theme.accent
        if (stateStr === "AWAITING_SAS_CONFIRM") return Theme.statusWarning
        if (stateStr === "REJECTED" || stateStr === "EXPIRED" || stateStr === "FAILED") return Theme.statusError
        return Theme.tierPrivateGroup
    }

    function updateCountdown() {
        if (!hostSession || !hostSession.expires_at) {
            hostRemainingSec = 0
            return
        }
        var nowSec = Math.floor(Date.now() / 1000)
        hostRemainingSec = Math.max(0, Number(hostSession.expires_at) - nowSec)
    }

    function createHostPairing() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd first to create a pairing session.")
            statusIsError = true
            return
        }
        hostBusy = true
        statusMessage = ""
        statusIsError = false
        reqHostCreateId = coreBridge.callAsyncParams("identity.pairing.create", {
            ttl_seconds: hostTtlSeconds,
            device_name: hostDeviceLabel.trim()
        })
    }

    function confirmHostSAS(acceptFlag) {
        if (!daemonOnline || !hostSession || !hostSession.session_id) return
        hostBusy = true
        statusMessage = ""
        statusIsError = false
        reqHostConfirmId = coreBridge.callAsyncParams("identity.pairing.confirm", {
            session_id: hostSession.session_id,
            accept: acceptFlag,
            expected_sas: acceptFlag ? (hostSession.sas_numeric || "") : ""
        })
    }

    function startJoinPairing() {
        if (!daemonOnline) {
            statusMessage = qsTr("Connect to peerpolisd first to join an existing identity.")
            statusIsError = true
            return
        }
        if (joinUriInput.trim().length === 0) {
            statusMessage = qsTr("Paste a peerpolis://pair URI from your host device.")
            statusIsError = true
            return
        }
        joinBusy = true
        statusMessage = ""
        statusIsError = false
        reqJoinId = coreBridge.callAsyncParams("identity.pairing.join", {
            pairing_uri: joinUriInput.trim(),
            device_name: joinDeviceLabel.trim()
        })
    }

    function confirmJoinSAS(acceptFlag) {
        if (!daemonOnline || !joinSession || !joinSession.session_id) return
        joinBusy = true
        reqJoinConfirmId = coreBridge.callAsyncParams("identity.pairing.confirm", {
            session_id: joinSession.session_id,
            accept: acceptFlag,
            expected_sas: acceptFlag ? (joinSession.sas_numeric || "") : ""
        })
    }

    function refreshDevices() {
        if (!hasBridge || !coreBridge.coreConnected) return
        devicesLoading = true
        reqDevicesListId = coreBridge.callAsyncParams("identity.devices.list", {
            include_revoked: includeRevoked
        })
    }

    function requestRevokeDevice(deviceId, deviceName) {
        pendingRevokeDeviceId = deviceId
        pendingRevokeDeviceName = deviceName && deviceName.length > 0 ? deviceName : deviceId
        revokeReasonInput = ""
    }

    function confirmRevokeDevice() {
        if (!daemonOnline || pendingRevokeDeviceId.length === 0) return
        revokeBusy = true
        statusMessage = ""
        statusIsError = false
        reqDeviceRevokeId = coreBridge.callAsyncParams("identity.devices.revoke", {
            device_id: pendingRevokeDeviceId,
            reason: revokeReasonInput.trim()
        })
    }

    function pollActiveSessions() {
        if (!opened || !daemonOnline) return
        if (hostSession && hostSession.session_id && isActiveSessionState(hostSession.state) && reqHostPollId.length === 0) {
            reqHostPollId = coreBridge.callAsyncParams("identity.pairing.status", {
                session_id: hostSession.session_id
            })
        }
        if (joinSession && joinSession.session_id && isActiveSessionState(joinSession.state) && reqJoinPollId.length === 0) {
            reqJoinPollId = coreBridge.callAsyncParams("identity.pairing.status", {
                session_id: joinSession.session_id
            })
        }
    }

    onOpened: {
        statusMessage = ""
        statusIsError = false
        pendingRevokeDeviceId = ""
        pendingRevokeDeviceName = ""
        if (hostDeviceLabel.length === 0 && hasBridge && coreBridge.daemonDeviceName.length > 0) {
            hostDeviceLabel = coreBridge.daemonDeviceName
        }
        refreshDevices()
    }

    onClosed: {
        hostSession = null
        joinSession = null
        joinUriInput = ""
        pendingRevokeDeviceId = ""
        revokeReasonInput = ""
        reqHostPollId = ""
        reqJoinPollId = ""
    }

    Timer {
        id: countdownTimer
        interval: 1000
        repeat: true
        running: pairingWizard.opened && pairingWizard.hostSession !== null && pairingWizard.isActiveSessionState(pairingWizard.hostSession.state)
        onTriggered: pairingWizard.updateCountdown()
    }

    Timer {
        id: pollTimer
        interval: 1500
        repeat: true
        running: pairingWizard.opened && pairingWizard.daemonOnline && (
            (pairingWizard.hostSession !== null && pairingWizard.isActiveSessionState(pairingWizard.hostSession.state)) ||
            (pairingWizard.joinSession !== null && pairingWizard.isActiveSessionState(pairingWizard.joinSession.state))
        )
        onTriggered: pairingWizard.pollActiveSessions()
    }

    Connections {
        target: pairingWizard.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === pairingWizard.reqHostCreateId && method === "identity.pairing.create") {
                pairingWizard.reqHostCreateId = ""
                pairingWizard.hostBusy = false
                if (!ok) {
                    pairingWizard.statusMessage = error || qsTr("Failed to create pairing session.")
                    pairingWizard.statusIsError = true
                    return
                }
                pairingWizard.hostSession = data && data.session ? data.session : null
                pairingWizard.updateCountdown()
                pairingWizard.statusMessage = qsTr("Pairing QR code generated. Scan or copy the URI on your new device.")
                pairingWizard.statusIsError = false
            } else if (requestId === pairingWizard.reqHostPollId && method === "identity.pairing.status") {
                pairingWizard.reqHostPollId = ""
                if (ok && data && data.session) {
                    pairingWizard.hostSession = data.session
                    pairingWizard.updateCountdown()
                    if (data.session.state === "COMPLETED") {
                        pairingWizard.statusMessage = qsTr("New device paired successfully.")
                        pairingWizard.statusIsError = false
                        pairingWizard.refreshDevices()
                    }
                }
            } else if (requestId === pairingWizard.reqHostConfirmId && method === "identity.pairing.confirm") {
                pairingWizard.reqHostConfirmId = ""
                pairingWizard.hostBusy = false
                if (!ok) {
                    pairingWizard.statusMessage = error || qsTr("Failed to confirm pairing SAS.")
                    pairingWizard.statusIsError = true
                    return
                }
                pairingWizard.hostSession = data && data.session ? data.session : pairingWizard.hostSession
                if (pairingWizard.hostSession && pairingWizard.hostSession.state === "COMPLETED") {
                    pairingWizard.statusMessage = qsTr("Pairing confirmed! Device certificate issued.")
                    pairingWizard.statusIsError = false
                    pairingWizard.refreshDevices()
                } else if (pairingWizard.hostSession && pairingWizard.hostSession.state === "REJECTED") {
                    pairingWizard.statusMessage = qsTr("Pairing session rejected and aborted.")
                    pairingWizard.statusIsError = false
                }
            } else if (requestId === pairingWizard.reqJoinId && method === "identity.pairing.join") {
                pairingWizard.reqJoinId = ""
                pairingWizard.joinBusy = false
                if (!ok) {
                    pairingWizard.statusMessage = error || qsTr("Failed to join pairing session.")
                    pairingWizard.statusIsError = true
                    return
                }
                pairingWizard.joinSession = data && data.session ? data.session : null
                pairingWizard.joinUriInput = ""
                pairingWizard.statusMessage = qsTr("Connected to host! Compare the verification code on both devices.")
                pairingWizard.statusIsError = false
            } else if (requestId === pairingWizard.reqJoinPollId && method === "identity.pairing.status") {
                pairingWizard.reqJoinPollId = ""
                if (ok && data && data.session) {
                    pairingWizard.joinSession = data.session
                    if (data.session.state === "COMPLETED") {
                        pairingWizard.statusMessage = qsTr("Identity paired! This device is now linked.")
                        pairingWizard.statusIsError = false
                        pairingWizard.refreshDevices()
                    }
                }
            } else if (requestId === pairingWizard.reqJoinConfirmId && method === "identity.pairing.confirm") {
                pairingWizard.reqJoinConfirmId = ""
                pairingWizard.joinBusy = false
                if (!ok) {
                    pairingWizard.statusMessage = error || qsTr("Failed to update pairing session.")
                    pairingWizard.statusIsError = true
                    return
                }
                pairingWizard.joinSession = data && data.session ? data.session : pairingWizard.joinSession
                if (pairingWizard.joinSession && pairingWizard.joinSession.state === "COMPLETED") {
                    pairingWizard.refreshDevices()
                }
            } else if (requestId === pairingWizard.reqDevicesListId && method === "identity.devices.list") {
                pairingWizard.reqDevicesListId = ""
                pairingWizard.devicesLoading = false
                if (ok && data && data.devices) {
                    pairingWizard.devicesList = data.devices
                }
            } else if (requestId === pairingWizard.reqDeviceRevokeId && method === "identity.devices.revoke") {
                pairingWizard.reqDeviceRevokeId = ""
                pairingWizard.revokeBusy = false
                if (!ok) {
                    pairingWizard.statusMessage = error || qsTr("Failed to revoke device.")
                    pairingWizard.statusIsError = true
                    return
                }
                pairingWizard.pendingRevokeDeviceId = ""
                pairingWizard.pendingRevokeDeviceName = ""
                pairingWizard.revokeReasonInput = ""
                var notified = data && data.groups_notified !== undefined ? Number(data.groups_notified) : 0
                var rotated = data && data.groups_rotated !== undefined ? Number(data.groups_rotated) : 0
                pairingWizard.statusMessage = qsTr("Device revoked. Notified %1 group(s) and rotated keys for %2 group(s).")
                    .arg(notified).arg(rotated)
                pairingWizard.statusIsError = false
                pairingWizard.refreshDevices()
            }
        }
    }

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    header: Rectangle {
        implicitHeight: 56
        color: "transparent"

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: Theme.spaceMd
            anchors.rightMargin: Theme.spaceMd
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: pairingWizard.title
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
                elide: Text.ElideRight
            }

            Rectangle {
                implicitHeight: 24
                implicitWidth: pDaemonLbl.implicitWidth + 14
                radius: Theme.radiusPill
                color: pairingWizard.daemonOnline ? Theme.tintColor(Theme.accent, 0.2) : Theme.bgSurface
                border.color: pairingWizard.daemonOnline ? Theme.accent : Theme.borderSubtle

                Label {
                    id: pDaemonLbl
                    anchors.centerIn: parent
                    text: pairingWizard.daemonOnline ? qsTr("Daemon Online") : qsTr("Daemon Offline")
                    color: pairingWizard.daemonOnline ? Theme.accent : Theme.textMuted
                    font.pixelSize: 10
                    font.bold: true
                }
            }
        }

        Rectangle {
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            height: 1
            color: Theme.borderSubtle
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceMd

        // Tab switcher
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Repeater {
                model: [
                    { id: "host", label: qsTr("Link a New Device (Host)") },
                    { id: "join", label: qsTr("Join Existing Identity") },
                    { id: "devices", label: qsTr("Linked Devices") }
                ]

                delegate: Button {
                    id: pTabBtn
                    required property var modelData
                    readonly property bool selected: pairingWizard.activeTab === modelData.id

                    objectName: "pairingTabButton_" + modelData.id
                    Layout.fillWidth: true
                    implicitHeight: 36
                    text: modelData.label
                    Accessible.role: Accessible.PageTab
                    Accessible.name: text
                    Accessible.selected: pTabBtn.selected
                    onClicked: {
                        pairingWizard.activeTab = modelData.id
                        if (modelData.id === "devices") {
                            pairingWizard.refreshDevices()
                        }
                    }

                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: pTabBtn.selected
                            ? Theme.accent
                            : (pTabBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                        border.color: pTabBtn.selected ? Theme.accent : Theme.borderSubtle
                    }

                    contentItem: Label {
                        text: pTabBtn.text
                        color: pTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                    }
                }
            }
        }

        // Status banner
        Rectangle {
            visible: pairingWizard.statusMessage.length > 0
            Layout.fillWidth: true
            implicitHeight: pStatusLbl.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: pairingWizard.statusIsError
                ? Theme.tintColor(Theme.statusError, 0.18)
                : Theme.tintColor(Theme.accent, 0.15)
            border.color: pairingWizard.statusIsError ? Theme.statusError : Theme.accent
            border.width: 1

            Label {
                id: pStatusLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                text: pairingWizard.statusMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        // Scrollable tab content
        ScrollView {
            id: wizardScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: wizardScroll.availableWidth
                spacing: Theme.spaceMd

                // =====================================================
                // TAB 1: Link a New Device (Host)
                // =====================================================
                ColumnLayout {
                    visible: pairingWizard.activeTab === "host"
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Generate a short-lived QR code and pairing URI on this trusted device. Once the new device connects, verify the 6-digit + 4-word SAS code match before releasing a delegated DeviceCertificate.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    GridLayout {
                        Layout.fillWidth: true
                        columns: pairingWizard.narrowLayout ? 1 : 2
                        columnSpacing: Theme.spaceMd
                        rowSpacing: Theme.spaceXs

                        Label {
                            text: qsTr("Host Device Label:")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        TextField {
                            objectName: "pairingHostDeviceLabelField"
                            Layout.fillWidth: true
                            Accessible.name: qsTr("Host device label")
                            Accessible.description: qsTr("Names this trusted device in the pairing session shown to the joining device.")
                            text: pairingWizard.hostDeviceLabel
                            onTextEdited: pairingWizard.hostDeviceLabel = text
                            placeholderText: qsTr("e.g. Studio Workstation")
                            placeholderTextColor: Theme.textMuted
                            color: Theme.textPrimary
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        }

                        Label {
                            text: qsTr("Session Lifetime (TTL):")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        ComboBox {
                            id: ttlCombo
                            objectName: "pairingTtlCombo"
                            Layout.fillWidth: true
                            Accessible.name: qsTr("Session lifetime")
                            Accessible.description: qsTr("How long the pairing link stays valid")
                            model: pairingWizard.ttlOptions
                            textRole: "label"
                            currentIndex: 1
                            onActivated: function(idx) {
                                if (idx >= 0 && idx < pairingWizard.ttlOptions.length) {
                                    pairingWizard.hostTtlSeconds = pairingWizard.ttlOptions[idx].seconds
                                }
                            }
                            HoverToolTip { text: qsTr("How long the pairing link stays valid") }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Button {
                            id: genQrBtn
                            objectName: "pairingGenerateQrButton"
                            enabled: pairingWizard.daemonOnline && !pairingWizard.hostBusy
                            text: pairingWizard.hostBusy ? qsTr("Generating...") : qsTr("Generate Pairing QR")
                            Accessible.name: qsTr("Generate pairing QR code")
                            Accessible.description: qsTr("Anyone who scans or receives this code can attempt to pair until it expires.")
                            onClicked: pairingWizard.createHostPairing()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: genQrBtn.enabled ? (genQrBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                            }
                            contentItem: Label {
                                text: genQrBtn.text
                                color: genQrBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                                verticalAlignment: Text.AlignVCenter
                            }
                            HoverToolTip { text: qsTr("Create a short-lived pairing QR and URI") }
                        }

                        Label {
                            visible: pairingWizard.hostSession !== null && pairingWizard.isActiveSessionState(pairingWizard.hostSession.state)
                            text: qsTr("Expires in %1").arg(pairingWizard.formatCountdown(pairingWizard.hostRemainingSec))
                            color: pairingWizard.hostRemainingSec <= 30 ? Theme.statusWarning : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }

                        Item { Layout.fillWidth: true }
                    }

                    // Active Host Pairing Session Panel
                    Rectangle {
                        visible: pairingWizard.hostSession !== null
                        Layout.fillWidth: true
                        implicitHeight: hostSessCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: pairingWizard.hostSession ? pairingWizard.stateColor(pairingWizard.hostSession.state) : Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: hostSessCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceMd

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Pairing Session: %1").arg(pairingWizard.hostSession ? (pairingWizard.hostSession.session_id || "") : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideMiddle
                                }

                                Rectangle {
                                    implicitHeight: 22
                                    implicitWidth: hostStateLbl.implicitWidth + 14
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(
                                        pairingWizard.hostSession ? pairingWizard.stateColor(pairingWizard.hostSession.state) : Theme.textMuted,
                                        0.2
                                    )
                                    border.color: pairingWizard.hostSession ? pairingWizard.stateColor(pairingWizard.hostSession.state) : Theme.borderSubtle

                                    Label {
                                        id: hostStateLbl
                                        anchors.centerIn: parent
                                        text: pairingWizard.hostSession ? (pairingWizard.hostSession.state || "UNKNOWN") : ""
                                        color: Theme.textPrimary
                                        font.pixelSize: 10
                                        font.bold: true
                                    }
                                }
                            }

                            // Crisp QR PNG image inside white quiet-zone container
                            RowLayout {
                                visible: pairingWizard.hostSession !== null && (pairingWizard.hostSession.qr_png_data_uri || "").length > 0
                                Layout.fillWidth: true
                                spacing: Theme.spaceMd

                                Rectangle {
                                    Layout.preferredWidth: 210
                                    Layout.preferredHeight: 210
                                    radius: Theme.radiusSm
                                    color: "#FFFFFF"
                                    border.color: Theme.borderSubtle
                                    border.width: 1

                                    Image {
                                        id: pairingQrImage
                                        anchors.fill: parent
                                        anchors.margins: 8
                                        source: pairingWizard.hostSession ? (pairingWizard.hostSession.qr_png_data_uri || "") : ""
                                        asynchronous: false
                                        smooth: false
                                        fillMode: Image.PreserveAspectFit
                                    }
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.fillWidth: true
                                        text: qsTr("Pairing URI (copy to new device if camera scanning is unavailable):")
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        wrapMode: Text.Wrap
                                    }

                                    TextField {
                                        objectName: "pairingUriField"
                                        Layout.fillWidth: true
                                        readOnly: true
                                        selectByMouse: true
                                        Accessible.name: qsTr("Pairing URI")
                                        Accessible.description: qsTr("Pairing URI generated for this session; copy it to the new device.")
                                        text: pairingWizard.hostSession ? (pairingWizard.hostSession.pairing_uri || "") : ""
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    }

                                    Button {
                                        id: copyUriBtn
                                        objectName: "copyPairingUriButton"
                                        text: qsTr("Copy Pairing URI")
                                        Accessible.name: qsTr("Copy pairing URI")
                                        Accessible.description: qsTr("Copies the pairing URI to the OS clipboard so it can be pasted on the new device.")
                                        onClicked: {
                                            if (pairingWizard.hasBridge && pairingWizard.hostSession && pairingWizard.hostSession.pairing_uri) {
                                                coreBridge.copyToClipboard(pairingWizard.hostSession.pairing_uri)
                                                pairingWizard.statusMessage = qsTr("Pairing URI copied to clipboard.")
                                                pairingWizard.statusIsError = false
                                            }
                                        }
                                        background: Rectangle {
                                            radius: Theme.radiusPill
                                            color: copyUriBtn.hovered ? Theme.bgHover : Theme.bgElevated
                                            border.color: Theme.borderSubtle
                                        }
                                        contentItem: Label {
                                            text: copyUriBtn.text
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontXs
                                            leftPadding: Theme.spaceMd
                                            rightPadding: Theme.spaceMd
                                        }
                                        HoverToolTip { text: qsTr("Copy the pairing URI to the clipboard") }
                                    }
                                }
                            }

                            // SAS Verification Step (Host side)
                            Rectangle {
                                visible: pairingWizard.hostSession !== null && pairingWizard.hostSession.state === "AWAITING_SAS_CONFIRM"
                                Layout.fillWidth: true
                                implicitHeight: hostSasCol.implicitHeight + Theme.spaceMd * 2
                                radius: Theme.radiusSm
                                color: Theme.tintColor(Theme.statusWarning, 0.14)
                                border.color: Theme.statusWarning
                                border.width: 1

                                ColumnLayout {
                                    id: hostSasCol
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceMd
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.fillWidth: true
                                        text: qsTr("Verify Short Authentication String (SAS) — Peer: %1")
                                            .arg(pairingWizard.hostSession && pairingWizard.hostSession.peer_device_name
                                                ? pairingWizard.hostSession.peer_device_name
                                                : qsTr("Joining Device"))
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        wrapMode: Text.Wrap
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: pairingWizard.hostSession ? (pairingWizard.hostSession.sas_numeric || "") : ""
                                        color: Theme.accent
                                        font.pixelSize: 26
                                        font.bold: true
                                        font.family: "monospace"
                                        horizontalAlignment: Text.AlignHCenter
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: pairingWizard.hostSession ? (pairingWizard.hostSession.sas_words || "") : ""
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontMd
                                        font.bold: true
                                        horizontalAlignment: Text.AlignHCenter
                                        wrapMode: Text.Wrap
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: qsTr("Confirm ONLY if the exact 6-digit code and 4 words above appear identically on the joining device.")
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        wrapMode: Text.Wrap
                                    }

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: Theme.spaceSm

                                        Button {
                                            id: confirmMatchBtn
                                            objectName: "pairingConfirmButton"
                                            enabled: !pairingWizard.hostBusy
                                            text: qsTr("Codes Match — Confirm Pairing")
                                            Accessible.name: qsTr("Confirm pairing")
                                            Accessible.description: qsTr("Issues a device certificate to the joining device; accept only when both screens show the same code.")
                                            onClicked: pairingWizard.confirmHostSAS(true)
                                            background: Rectangle {
                                                radius: Theme.radiusPill
                                                color: confirmMatchBtn.hovered ? Theme.accentHover : Theme.accent
                                            }
                                            contentItem: Label {
                                                text: confirmMatchBtn.text
                                                color: Theme.bgCanvas
                                                font.pixelSize: Theme.fontXs
                                                font.bold: true
                                                leftPadding: Theme.spaceMd
                                                rightPadding: Theme.spaceMd
                                            }
                                            HoverToolTip { text: qsTr("Confirm only when both devices show identical codes") }
                                        }

                                        Button {
                                            id: rejectPairBtn
                                            objectName: "pairingRejectButton"
                                            enabled: !pairingWizard.hostBusy
                                            text: qsTr("Reject / Abort")
                                            Accessible.name: qsTr("Reject this pairing request")
                                            Accessible.description: qsTr("Ends this pairing session without issuing a device certificate.")
                                            onClicked: pairingWizard.confirmHostSAS(false)
                                            background: Rectangle {
                                                radius: Theme.radiusPill
                                                color: rejectPairBtn.hovered ? Theme.statusError : Theme.bgElevated
                                                border.color: Theme.statusError
                                            }
                                            contentItem: Label {
                                                text: rejectPairBtn.text
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontXs
                                                font.bold: true
                                                leftPadding: Theme.spaceMd
                                                rightPadding: Theme.spaceMd
                                            }
                                            HoverToolTip { text: qsTr("Reject this request and end the session") }
                                        }
                                    }
                                }
                            }

                            Label {
                                visible: pairingWizard.hostSession !== null && (pairingWizard.hostSession.error || "").length > 0
                                Layout.fillWidth: true
                                text: pairingWizard.hostSession ? (pairingWizard.hostSession.error || "") : ""
                                color: Theme.statusError
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }

                // =====================================================
                // TAB 2: Join Existing Identity
                // =====================================================
                ColumnLayout {
                    visible: pairingWizard.activeTab === "join"
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Paste the pairing URI generated on your existing trusted device to derive a mutual X25519 session and compare the SAS verification code.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Label {
                        text: qsTr("Pairing URI (peerpolis://pair?...):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextArea {
                        objectName: "pairingJoinUriField"
                        Layout.fillWidth: true
                        implicitHeight: 76
                        Accessible.name: qsTr("Pairing URI")
                        Accessible.description: qsTr("Pairing URI from the host device; it is used once to join and then cleared.")
                        wrapMode: TextArea.WrapAnywhere
                        text: pairingWizard.joinUriInput
                        onTextChanged: pairingWizard.joinUriInput = text
                        placeholderText: qsTr("peerpolis://pair?v=1&d=...")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    GridLayout {
                        Layout.fillWidth: true
                        columns: pairingWizard.narrowLayout ? 1 : 2
                        columnSpacing: Theme.spaceMd
                        rowSpacing: Theme.spaceXs

                        Label {
                            text: qsTr("New Device Label:")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        TextField {
                            objectName: "pairingJoinDeviceLabelField"
                            Layout.fillWidth: true
                            Accessible.name: qsTr("New device label")
                            Accessible.description: qsTr("Names this new device in the pairing session shown to the host.")
                            text: pairingWizard.joinDeviceLabel
                            onTextEdited: pairingWizard.joinDeviceLabel = text
                            placeholderText: qsTr("e.g. Android Phone or Travel Laptop")
                            placeholderTextColor: Theme.textMuted
                            color: Theme.textPrimary
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true

                        Button {
                            id: joinConnectBtn
                            objectName: "pairingConnectButton"
                            enabled: pairingWizard.daemonOnline && !pairingWizard.joinBusy
                            text: pairingWizard.joinBusy ? qsTr("Connecting...") : qsTr("Connect & Compute SAS")
                            Accessible.name: qsTr("Connect and compute verification code")
                            Accessible.description: qsTr("Derives the shared verification code; no identity is linked until the host confirms the match.")
                            onClicked: pairingWizard.startJoinPairing()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: joinConnectBtn.enabled ? (joinConnectBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                            }
                            contentItem: Label {
                                text: joinConnectBtn.text
                                color: joinConnectBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                            HoverToolTip { text: qsTr("Join the host session and compute the verification code") }
                        }

                        Item { Layout.fillWidth: true }
                    }

                    // Active Joiner Session Card
                    Rectangle {
                        visible: pairingWizard.joinSession !== null
                        Layout.fillWidth: true
                        implicitHeight: joinSessCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgSurface
                        border.color: pairingWizard.joinSession ? pairingWizard.stateColor(pairingWizard.joinSession.state) : Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: joinSessCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Join Status: %1").arg(pairingWizard.joinSession ? (pairingWizard.joinSession.state || "") : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }

                                Button {
                                    objectName: "pairingAbortButton"
                                    visible: pairingWizard.joinSession !== null && pairingWizard.isActiveSessionState(pairingWizard.joinSession.state)
                                    text: qsTr("Abort")
                                    Accessible.name: qsTr("Abort pairing")
                                    Accessible.description: qsTr("Ends this join attempt without linking the device.")
                                    onClicked: pairingWizard.confirmJoinSAS(false)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                    contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                                    HoverToolTip { text: qsTr("Abort this join attempt and end the session") }
                                }
                            }

                            Label {
                                visible: pairingWizard.joinSession !== null && (pairingWizard.joinSession.sas_numeric || "").length > 0
                                Layout.fillWidth: true
                                text: pairingWizard.joinSession ? (pairingWizard.joinSession.sas_numeric || "") : ""
                                color: Theme.accent
                                font.pixelSize: 26
                                font.bold: true
                                font.family: "monospace"
                                horizontalAlignment: Text.AlignHCenter
                            }

                            Label {
                                visible: pairingWizard.joinSession !== null && (pairingWizard.joinSession.sas_words || "").length > 0
                                Layout.fillWidth: true
                                text: pairingWizard.joinSession ? (pairingWizard.joinSession.sas_words || "") : ""
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                                horizontalAlignment: Text.AlignHCenter
                                wrapMode: Text.Wrap
                            }

                            Label {
                                visible: pairingWizard.joinSession !== null && pairingWizard.joinSession.state === "AWAITING_SAS_CONFIRM"
                                Layout.fillWidth: true
                                text: qsTr("Verify these codes match the host device, then confirm on the host device to complete pairing.")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label {
                                visible: pairingWizard.joinSession !== null && pairingWizard.joinSession.state === "COMPLETED"
                                Layout.fillWidth: true
                                text: qsTr("Pairing complete! Issued device ID: %1")
                                    .arg(pairingWizard.joinSession && pairingWizard.joinSession.issued_device_id
                                        ? pairingWizard.joinSession.issued_device_id
                                        : qsTr("Active"))
                                color: Theme.accent
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                wrapMode: Text.Wrap
                            }

                            Label {
                                visible: pairingWizard.joinSession !== null && (pairingWizard.joinSession.error || "").length > 0
                                Layout.fillWidth: true
                                text: pairingWizard.joinSession ? (pairingWizard.joinSession.error || "") : ""
                                color: Theme.statusError
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }

                // =====================================================
                // TAB 3: Linked Devices
                // =====================================================
                ColumnLayout {
                    visible: pairingWizard.activeTab === "devices"
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        CheckBox {
                            objectName: "pairingShowRevokedCheckBox"
                            text: qsTr("Show revoked devices")
                            checked: pairingWizard.includeRevoked
                            onToggled: {
                                pairingWizard.includeRevoked = checked
                                pairingWizard.refreshDevices()
                            }
                            contentItem: Label {
                                text: parent.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                leftPadding: parent.indicator.width + parent.spacing
                                verticalAlignment: Text.AlignVCenter
                            }
                        }

                        Item { Layout.fillWidth: true }

                        Button {
                            id: refreshDevBtn
                            objectName: "pairingRefreshDevicesButton"
                            text: pairingWizard.devicesLoading ? qsTr("Refreshing...") : qsTr("Refresh Devices")
                            Accessible.name: qsTr("Refresh linked devices")
                            Accessible.description: qsTr("Reloads the linked-device list from peerpolisd.")
                            onClicked: pairingWizard.refreshDevices()
                            HoverToolTip { text: qsTr("Reload the linked-device list from peerpolisd") }
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: refreshDevBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                border.color: Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: refreshDevBtn.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                        }
                    }

                    // Revoke confirmation guard banner
                    Rectangle {
                        visible: pairingWizard.pendingRevokeDeviceId.length > 0
                        Layout.fillWidth: true
                        implicitHeight: revConfCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusSm
                        color: Theme.tintColor(Theme.statusError, 0.16)
                        border.color: Theme.statusError
                        border.width: 1

                        ColumnLayout {
                            id: revConfCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Confirm Device Revocation: %1").arg(pairingWizard.pendingRevokeDeviceName)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Revoking a device broadcasts a signed DEVICE_REVOKE event and automatically triggers group key rotation across your shared groups so the revoked device cannot decrypt future epochs.")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            TextField {
                                objectName: "pairingRevokeReasonField"
                                Layout.fillWidth: true
                                Accessible.name: qsTr("Revocation reason")
                                Accessible.description: qsTr("Optional reason recorded with the revocation and shared with affected groups.")
                                text: pairingWizard.revokeReasonInput
                                onTextEdited: pairingWizard.revokeReasonInput = text
                                placeholderText: qsTr("Optional revocation reason (e.g. lost laptop)")
                                placeholderTextColor: Theme.textMuted
                                color: Theme.textPrimary
                                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Item { Layout.fillWidth: true }

                                Button {
                                    objectName: "pairingRevokeCancelButton"
                                    text: qsTr("Cancel")
                                    onClicked: pairingWizard.pendingRevokeDeviceId = ""
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                }

                                Button {
                                    id: doRevokeBtn
                                    objectName: "pairingConfirmRevokeButton"
                                    enabled: !pairingWizard.revokeBusy
                                    text: pairingWizard.revokeBusy ? qsTr("Revoking...") : qsTr("Confirm Revoke & Rotate Keys")
                                    Accessible.name: qsTr("Confirm device revocation")
                                    Accessible.description: qsTr("Revokes the device, notifies shared groups and rotates their keys; existing group content is kept.")
                                    onClicked: pairingWizard.confirmRevokeDevice()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.statusError }
                                    contentItem: Label { text: doRevokeBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                                    HoverToolTip { text: qsTr("Revoke this device and rotate shared group keys") }
                                }
                            }
                        }
                    }

                    Label {
                        visible: pairingWizard.devicesList.length === 0
                        Layout.fillWidth: true
                        text: pairingWizard.daemonOnline
                            ? qsTr("No linked devices returned by peerpolisd.")
                            : qsTr("Connect to peerpolisd to inspect and manage linked devices.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Repeater {
                        model: pairingWizard.devicesList

                        delegate: Rectangle {
                            id: devCard
                            required property var modelData
                            readonly property bool isRevoked: modelData.status === "REVOKED"
                            readonly property string deviceLabel: modelData.device_name && modelData.device_name.length > 0
                                ? modelData.device_name
                                : qsTr("Unnamed Device")

                            Accessible.name: qsTr("%1, %2").arg(deviceLabel).arg(modelData.status || "ACTIVE")
                            Layout.fillWidth: true
                            implicitHeight: devRow.implicitHeight + Theme.spaceMd * 2
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: devCard.isRevoked ? Theme.borderSubtle : (modelData.is_current ? Theme.accent : Theme.borderSubtle)
                            border.width: 1

                            RowLayout {
                                id: devRow
                                anchors.fill: parent
                                anchors.margins: Theme.spaceMd
                                spacing: Theme.spaceSm

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 4

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: Theme.spaceSm

                                        Label {
                                            text: devCard.modelData.device_name && devCard.modelData.device_name.length > 0
                                                ? devCard.modelData.device_name
                                                : qsTr("Unnamed Device")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                        }

                                        Rectangle {
                                            implicitHeight: 20
                                            implicitWidth: devStLbl.implicitWidth + 12
                                            radius: Theme.radiusPill
                                            color: devCard.isRevoked
                                                ? Theme.tintColor(Theme.statusError, 0.2)
                                                : Theme.tintColor(Theme.accent, 0.2)
                                            border.color: devCard.isRevoked ? Theme.statusError : Theme.accent

                                            Label {
                                                id: devStLbl
                                                anchors.centerIn: parent
                                                text: devCard.modelData.status || "ACTIVE"
                                                color: devCard.isRevoked ? Theme.statusError : Theme.accent
                                                font.pixelSize: 10
                                                font.bold: true
                                            }
                                        }

                                        Label {
                                            visible: !!devCard.modelData.is_current
                                            text: qsTr("(This Device)")
                                            color: Theme.accent
                                            font.pixelSize: Theme.fontXs
                                            font.bold: true
                                        }
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: qsTr("Device ID: %1").arg(devCard.modelData.device_id || "")
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        font.family: "monospace"
                                        elide: Text.ElideMiddle
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: {
                                            var issued = pairingWizard.hasBridge ? coreBridge.formatUnixTimestamp(devCard.modelData.issued_at || 0) : ""
                                            var msg = qsTr("Issued: %1").arg(issued)
                                            if (devCard.isRevoked && devCard.modelData.revoked_at) {
                                                msg += "  •  " + qsTr("Revoked: %1").arg(pairingWizard.hasBridge ? coreBridge.formatUnixTimestamp(devCard.modelData.revoked_at) : "")
                                            }
                                            return msg
                                        }
                                        color: Theme.textMuted
                                        font.pixelSize: 11
                                    }
                                }

                                Button {
                                    id: revokeRowBtn
                                    objectName: "pairingRevokeDeviceButton"
                                    visible: !devCard.isRevoked
                                    text: qsTr("Revoke Device")
                                    Accessible.name: qsTr("Revoke device")
                                    Accessible.description: qsTr("Starts the revocation confirmation; nothing changes until you confirm.")
                                    onClicked: pairingWizard.requestRevokeDevice(devCard.modelData.device_id, devCard.modelData.device_name)
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: revokeRowBtn.hovered ? Theme.statusError : Theme.bgElevated
                                        border.color: Theme.statusError
                                    }
                                    contentItem: Label {
                                        text: revokeRowBtn.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: Theme.spaceSm
                                        rightPadding: Theme.spaceSm
                                    }
                                    HoverToolTip { text: qsTr("Revoke this device and rotate shared group keys") }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
