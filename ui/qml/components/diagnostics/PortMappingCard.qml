import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Core M16 UPnP-IGD / NAT-PMP and internet reachability card (UI M25).
//
// All values are projected by the Go diagnostics mapper. This component never
// derives connectivity claims of its own: an unknown field renders as
// "Unknown"/"Not mapped" rather than a guessed state.
Rectangle {
    id: card

    objectName: "portMappingCard"

    property var portMapping: ({})
    property string internetReachability: "unknown"
    property bool internetReachable: false
    property bool natForced: false
    property bool daemonOnline: false
    property bool supported: true

    readonly property var mappings: {
        var value = portMapping && portMapping.mappings !== undefined ? portMapping.mappings : []
        return value !== null && value !== undefined && value.length !== undefined ? value : []
    }
    readonly property string mode: String(portMapping.mode || "unknown")
    readonly property string protocol: String(portMapping.protocol || "unknown")
    readonly property string state: String(portMapping.state || "unknown")
    readonly property string externalIp: String(portMapping.external_ip || "")
    readonly property string disabledReason: String(portMapping.disabled_reason || "")
    readonly property string lastError: String(portMapping.last_error || "")
    readonly property bool cgnatSuspected: !!portMapping.cgnat_suspected
    readonly property bool showContent: supported && daemonOnline
    // Only claim "disabled" when the daemon actually reported a known state.
    // An older daemon that omits port_mapping leaves the field undefined, which
    // must render as unknown rather than as a fabricated configuration claim.
    readonly property bool mappingDisabled: portMapping.enabled === false && state !== "unknown"

    readonly property string reachabilityLabel: {
        switch (internetReachability) {
        case "reachable_direct": return qsTr("Reachable (direct)")
        case "mapped_unverified": return qsTr("Mapped (unverified)")
        case "relayed_only": return qsTr("Relayed only")
        case "cgnat_suspected": return qsTr("CG-NAT suspected")
        case "unreachable": return qsTr("Unreachable")
        default: return qsTr("Unknown")
        }
    }

    function reachabilityColor(value) {
        switch (value) {
        case "reachable_direct": return Theme.accent
        case "mapped_unverified": return Theme.tierPublicGroup
        case "relayed_only": return Theme.tierPrivateGroup
        case "cgnat_suspected": return Theme.statusWarning
        case "unreachable": return Theme.statusError
        default: return Theme.textMuted
        }
    }

    function stateColor(value) {
        switch (value) {
        case "active": return Theme.accent
        case "pending": return Theme.statusWarning
        case "error": return Theme.statusError
        case "expired": return Theme.textMuted
        default: return Theme.textSecondary
        }
    }

    function formatLease(seconds) {
        var s = Number(seconds || 0)
        if (s <= 0) return qsTr("expired / unknown")
        if (s >= 3600) return qsTr("%1 h").arg((s / 3600).toFixed(1))
        if (s >= 60) return qsTr("%1 min").arg(Math.round(s / 60))
        return qsTr("%1 s").arg(Math.round(s))
    }

    function formatUnix(seconds) {
        var n = Number(seconds || 0)
        if (n <= 0) return qsTr("Never")
        if (typeof coreBridge !== "undefined" && coreBridge !== null && coreBridge.formatUnixTimestamp) {
            return coreBridge.formatUnixTimestamp(n)
        }
        return String(n)
    }

    readonly property string badgeHint: {
        switch (internetReachability) {
        case "reachable_direct":
            return qsTr("Inbound connections reach this node directly; it changes when a mapping or the network path fails")
        case "mapped_unverified":
            return qsTr("A port mapping exists but inbound reachability is not confirmed; it updates once peering verifies it")
        case "relayed_only":
            return qsTr("Traffic reaches peers through relays with no verified inbound mapping; it changes when a mapping succeeds")
        case "cgnat_suspected":
            return qsTr("The external address looks carrier-grade, so direct inbound connections are unlikely; relays stay in use")
        case "unreachable":
            return qsTr("No direct inbound path is available; it changes when a port mapping succeeds or the network changes")
        default:
            return qsTr("peerpolisd has not reported internet reachability yet; it refreshes with each diagnostics update")
        }
    }

    implicitHeight: content.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1
    Accessible.role: Accessible.Pane
    Accessible.name: qsTr("UPnP and NAT-PMP port mapping")

    ColumnLayout {
        id: content
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("UPnP / NAT-PMP Port Mapping")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            Rectangle {
                id: reachabilityBadge
                objectName: "portMappingReachabilityBadge"
                property bool hintStateBearing: true
                implicitHeight: 24
                implicitWidth: reachabilityLabelItem.implicitWidth + 20
                radius: Theme.radiusPill
                color: Theme.tintColor(card.reachabilityColor(card.internetReachability), 0.22)
                border.color: card.reachabilityColor(card.internetReachability)
                border.width: 1

                readonly property string stateName: qsTr("Internet reachability: %1").arg(card.reachabilityLabel)
                readonly property string stateHint: card.badgeHint

                Accessible.role: Accessible.StaticText
                Accessible.name: reachabilityBadge.stateName
                Accessible.description: reachabilityBadge.stateHint

                Label {
                    id: reachabilityLabelItem
                    anchors.centerIn: parent
                    text: card.reachabilityLabel
                    color: Theme.textPrimary
                    font.pixelSize: 10
                    font.bold: true
                    Accessible.ignored: true
                }

                HoverToolTip {
                    text: reachabilityBadge.stateHint
                    tooltipEnabled: reachabilityBadge.visible
                }
            }
        }

        Label {
            objectName: "portMappingUnsupportedNotice"
            visible: !card.supported
            Layout.fillWidth: true
            text: qsTr("This peerpolisd build does not report UPnP/NAT-PMP port mapping. Upgrade peerpolisd to see external reachability and mapped ports.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "portMappingOfflineNotice"
            visible: card.supported && !card.daemonOnline
            Layout.fillWidth: true
            text: qsTr("peerpolisd is offline. Connect the daemon to inspect port mapping and internet reachability.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        ColumnLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            visible: card.showContent

            GridLayout {
                Layout.fillWidth: true
                columns: card.width < 560 ? 2 : 4
                columnSpacing: Theme.spaceMd
                rowSpacing: Theme.spaceXs

                Label { text: qsTr("Mode:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: card.mode
                    color: card.mode === "off" ? Theme.textMuted : Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("Protocol:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: card.protocol
                    color: card.protocol === "unknown" ? Theme.textMuted : Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("State:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: card.state
                    color: card.stateColor(card.state)
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("External IP:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    objectName: "portMappingExternalIp"
                    text: card.externalIp.length > 0 ? card.externalIp : qsTr("Not mapped")
                    color: card.externalIp.length > 0 ? Theme.textPrimary : Theme.textMuted
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    font.family: "monospace"
                    elide: Text.ElideRight
                    Accessible.name: qsTr("External IP address: %1").arg(text)
                }

                Label { text: qsTr("Verified reachable:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: card.internetReachable ? qsTr("Yes") : qsTr("Not verified")
                    color: card.internetReachable ? Theme.accent : Theme.textMuted
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("Renewals:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: String(Number(card.portMapping.renewals_total || 0))
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("Failures:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: String(Number(card.portMapping.failures_total || 0))
                    color: Number(card.portMapping.failures_total || 0) > 0 ? Theme.statusWarning : Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("Attempts:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: String(Number(card.portMapping.attempt_count || 0))
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                Label { text: qsTr("Last success:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                Label {
                    text: card.formatUnix(card.portMapping.last_success_at)
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }
            }

            Label {
                objectName: "portMappingDisabledReason"
                visible: card.disabledReason.length > 0 || card.mappingDisabled
                Layout.fillWidth: true
                text: card.disabledReason.length > 0
                    ? qsTr("Disabled: %1").arg(card.disabledReason)
                    : qsTr("Port mapping is disabled in the daemon configuration.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
            }

            Rectangle {
                objectName: "portMappingCgnatWarning"
                visible: card.cgnatSuspected
                Layout.fillWidth: true
                implicitHeight: cgnatLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.tintColor(Theme.statusWarning, 0.16)
                border.color: Theme.statusWarning
                border.width: 1

                Label {
                    id: cgnatLbl
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    text: qsTr("CG-NAT suspected: the external address looks carrier-grade. Inbound direct connections are likely unavailable; relays remain in use.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            Label {
                objectName: "portMappingForcedNote"
                visible: card.natForced
                Layout.fillWidth: true
                text: qsTr("NAT reachability is forced private by configuration; incoming connections rely on relays.")
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            ColumnLayout {
                objectName: "portMappingRows"
                Layout.fillWidth: true
                spacing: Theme.spaceXs
                Accessible.name: qsTr("Port mapping leases")

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label { text: qsTr("Transport"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 64 }
                    Label { text: qsTr("Purpose"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.fillWidth: true }
                    Label { text: qsTr("Internal → External"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 124 }
                    Label { text: qsTr("Lease"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 88 }
                    Label { text: qsTr("State"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 64 }
                    Label { text: qsTr("Tries"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 40 }
                }

                Repeater {
                    model: card.mappings

                    delegate: Rectangle {
                        id: mappingRow
                        required property var modelData

                        objectName: "portMappingRow"
                        Layout.fillWidth: true
                        implicitHeight: mappingRowCol.implicitHeight + Theme.spaceSm
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1
                        Accessible.role: Accessible.StaticText
                        Accessible.name: qsTr("%1 %2 mapping, internal port %3 to external port %4, state %5")
                            .arg(String(mappingRow.modelData.transport || "unknown"))
                            .arg(String(mappingRow.modelData.purpose || "unknown"))
                            .arg(Number(mappingRow.modelData.internal_port || 0))
                            .arg(Number(mappingRow.modelData.external_port || 0))
                            .arg(String(mappingRow.modelData.state || "unknown"))

                        ColumnLayout {
                            id: mappingRowCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 2

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    text: String(mappingRow.modelData.transport || "unknown")
                                    color: Theme.textPrimary
                                    font.pixelSize: 11
                                    font.bold: true
                                    font.family: "monospace"
                                    Layout.preferredWidth: 64
                                }
                                Label {
                                    text: String(mappingRow.modelData.purpose || "unknown")
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                    elide: Text.ElideRight
                                    Layout.fillWidth: true
                                }
                                Label {
                                    text: Number(mappingRow.modelData.internal_port || 0) + " → " + Number(mappingRow.modelData.external_port || 0)
                                    color: Theme.textPrimary
                                    font.pixelSize: 11
                                    font.family: "monospace"
                                    Layout.preferredWidth: 124
                                }
                                Label {
                                    text: card.formatLease(mappingRow.modelData.lease_seconds)
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                    Layout.preferredWidth: 88
                                }
                                Label {
                                    text: String(mappingRow.modelData.state || "unknown")
                                    color: card.stateColor(String(mappingRow.modelData.state || "unknown"))
                                    font.pixelSize: 11
                                    font.bold: true
                                    Layout.preferredWidth: 64
                                }
                                Label {
                                    text: String(Number(mappingRow.modelData.attempts || 0))
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                    Layout.preferredWidth: 40
                                }
                            }

                            Label {
                                visible: String(mappingRow.modelData.last_error || "").length > 0
                                Layout.fillWidth: true
                                text: String(mappingRow.modelData.last_error || "")
                                color: Theme.statusWarning
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                            }
                        }
                    }
                }

                Label {
                    objectName: "portMappingEmptyNotice"
                    visible: card.mappings.length === 0
                    Layout.fillWidth: true
                    text: qsTr("No active port mappings. The daemon reports no reserved port for this node.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            Label {
                objectName: "portMappingLastError"
                visible: card.lastError.length > 0
                Layout.fillWidth: true
                text: qsTr("Last error: %1").arg(card.lastError)
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    objectName: "portMappingRefreshHint"
                    Layout.fillWidth: true
                    text: qsTr("Updates with the Diagnostics auto-refresh (every 5 seconds).")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                    Accessible.name: qsTr("Port mapping refreshes with the Diagnostics auto-refresh every 5 seconds")
                }

                Label {
                    text: qsTr("Updated: %1").arg(card.formatUnix(card.portMapping.updated_at))
                    color: Theme.textMuted
                    font.pixelSize: 10
                }
            }
        }
    }
}
