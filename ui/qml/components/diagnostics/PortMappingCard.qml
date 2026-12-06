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

    // Port reachability self-test (UI M25.1 / Core M16.1). The card is still a
    // projection: DiagnosticsView owns the RPC, request id and persistence; the
    // card emits testRequested() and renders the properties passed down.
    property bool testSupported: false
    property bool testActionEnabled: false
    property string testDisabledMessage: ""
    property bool testRunning: false
    property var testResult: null
    property var testOutcome: null
    property string testError: ""

    signal testRequested()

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

    // ------------------------------------------------------------------
    // Port reachability self-test projection helpers (UI M25.1). These only
    // localize stable daemon keys; verdicts, gating, staleness and the
    // remediation key are computed by Go/the daemon.
    // ------------------------------------------------------------------
    readonly property var activeStatus: testOutcome !== null ? testOutcome : testResult
    readonly property string activeVerdict: testRunning
        ? "running"
        : (testError.length > 0
            ? "error"
            : (activeStatus !== null && activeStatus !== undefined
                ? String(activeStatus.verdict || "unknown")
                : "idle"))
    readonly property var evidence: testResult
    readonly property bool evidenceStale: evidence !== null && evidence !== undefined && evidence.stale === true
    readonly property int cooldownSeconds: (activeStatus !== null && activeStatus !== undefined)
        ? Number(activeStatus.retry_after_seconds || 0)
        : 0
    readonly property string testButtonLabel: testRunning
        ? qsTr("Testing…")
        : ((testResult !== null || testOutcome !== null) ? qsTr("Test again") : qsTr("Test reachability"))

    function verdictSymbol(value) {
        switch (value) {
        case "open": return "✓"
        case "closed": return "✕"
        case "cgnat": return "!"
        case "timeout": return "…"
        case "no_peer": return "!"
        case "cooldown": return "↻"
        case "disabled": return "–"
        case "no_mapping": return "!"
        case "unsupported": return "–"
        case "error": return "!"
        case "running": return "…"
        case "idle": return "·"
        default: return "?"
        }
    }

    function verdictLabel(value) {
        switch (value) {
        case "open": return qsTr("Reachable")
        case "closed": return qsTr("Not reachable")
        case "cgnat": return qsTr("CG-NAT")
        case "timeout": return qsTr("Timed out")
        case "no_peer": return qsTr("No peer")
        case "cooldown": return qsTr("Cooling down")
        case "disabled": return qsTr("Test disabled")
        case "no_mapping": return qsTr("No mapping")
        case "unsupported": return qsTr("Not testable")
        case "error": return qsTr("Test failed")
        case "running": return qsTr("Testing")
        case "idle": return qsTr("Not tested")
        default: return qsTr("Unknown result")
        }
    }

    function verdictHint(value) {
        switch (value) {
        case "open":
            return qsTr("A peer reached this device's mapped port at the tested time; it changes when you test again or the evidence expires")
        case "closed":
            return qsTr("The mapped port did not verify; it changes when the router, mapping or network changes and you test again")
        case "cgnat":
            return qsTr("The gateway address is private, so forwarding cannot work; it changes when the network gets a public IPv4 address")
        case "timeout":
            return qsTr("The test did not finish in time; it changes when you test again")
        case "no_peer":
            return qsTr("No authenticated external peer was available; it changes when a peer connects")
        case "cooldown":
            return qsTr("A test ran recently; it changes when the cooldown elapses")
        case "disabled":
            return qsTr("The test is disabled by the daemon configuration; the remediation below says what changes it")
        case "no_mapping":
            return qsTr("There is no active mapping to test; it changes when the router grants a mapping")
        case "unsupported":
            return qsTr("This endpoint cannot be tested in the current configuration; the remediation below says what changes it")
        case "error":
            return qsTr("The client could not finish the test; it changes when you test again")
        case "running":
            return qsTr("A peer is dialing the mapped port now; the result replaces this badge when the test finishes")
        default:
            return qsTr("No reachability test has run in this session; it changes when you run a test")
        }
    }

    function verdictColor(value) {
        switch (value) {
        case "open": return Theme.accent
        case "closed":
        case "error": return Theme.statusError
        case "cgnat":
        case "timeout":
        case "no_peer":
        case "no_mapping": return Theme.statusWarning
        case "cooldown":
        case "disabled":
        case "unsupported": return Theme.textSecondary
        default: return Theme.textMuted
        }
    }

    function transportLabel(value) {
        switch (value) {
        case "libp2p_tcp": return qsTr("libp2p TCP")
        case "libp2p_quic": return qsTr("libp2p QUIC (UDP)")
        case "public_bt_tcp": return qsTr("BitTorrent TCP")
        default: return qsTr("Unknown transport")
        }
    }

    function evidenceLabel(value) {
        switch (value) {
        case "libp2p_handshake": return qsTr("peer identity handshake")
        case "tcp_connect_accepted": return qsTr("TCP connect + local accept match")
        case "tcp_connect": return qsTr("TCP connect (not locally corroborated)")
        case "none": return qsTr("no evidence")
        default: return qsTr("unknown evidence")
        }
    }

    function targetStateLabel(value) {
        switch (value) {
        case "open": return qsTr("open")
        case "closed": return qsTr("closed")
        case "timeout": return qsTr("timed out")
        case "unsupported": return qsTr("not testable")
        default: return qsTr("unknown")
        }
    }

    function formatLatency(ms) {
        var n = Number(ms || 0)
        if (n <= 0) return "—"
        if (n < 1000) return qsTr("%1 ms").arg(Math.round(n))
        return qsTr("%1 s").arg((n / 1000).toFixed(1))
    }

    function formatElapsed(ms) {
        var n = Number(ms || 0)
        if (n <= 0) return ""
        if (n < 1000) return qsTr("took %1 ms").arg(Math.round(n))
        return qsTr("took %1 s").arg((n / 1000).toFixed(1))
    }

    function targetEndpoint(row) {
        if (!row) return ""
        var ip = String(row.external_ip || "")
        if (ip.length === 0) return qsTr("external endpoint unknown")
        return ip + ":" + Number(row.external_port || 0) + " → " + Number(row.internal_port || 0)
    }

    function firstOpenTarget(result) {
        if (!result || !result.targets) return null
        for (var i = 0; i < result.targets.length; ++i) {
            if (String(result.targets[i].state || "") === "open") return result.targets[i]
        }
        return result.targets.length > 0 ? result.targets[0] : null
    }

    function provesForTransport(transport) {
        switch (transport) {
        case "libp2p_tcp":
            return qsTr("This proves that mapped external endpoint completed a libp2p identity handshake and reached this device's TCP listener at that time. It does not prove relay/hole-punching paths, that other peers can reach it, or that the internet is configured.")
        case "libp2p_quic":
            return qsTr("This proves that mapped external endpoint completed a QUIC handshake and reached this device's UDP listener at that time. It does not prove bare-UDP reachability or any other service.")
        case "public_bt_tcp":
            return qsTr("This proves the mapped external TCP port reached this daemon's public BitTorrent listener and the accept was matched locally. It does not prove BitTorrent transfers, seeding, or uTP/UDP reachability.")
        default:
            return qsTr("This proves the listed endpoint accepted a connection from an external peer at the tested time.")
        }
    }

    function remediationKeyFor(status) {
        if (!status) return ""
        var key = String(status.remediation_key || "")
        if (key.length > 0) return key
        // Defensive fallback only; the landed Core M16.1 contract always sends
        // remediation_key. Never derive a success claim here.
        switch (String(status.verdict || "unknown")) {
        case "open": return "none"
        case "closed": return "enable_upnp_natpmp"
        case "cgnat": return "cgnat"
        case "timeout": return "enable_upnp_natpmp"
        case "no_peer": return "connect_peer"
        case "cooldown": return "retry_later"
        case "disabled": return "enable_nat"
        case "no_mapping": return "enable_mapping"
        case "unsupported": return "unsupported_config"
        default: return "unknown_result"
        }
    }

    function remediationText(status) {
        if (!status) return ""
        var key = remediationKeyFor(status)
        switch (key) {
        case "none":
            return ""
        case "enable_upnp_natpmp":
            if (String(status.verdict || "") === "timeout") {
                return qsTr("Check the router firewall and UPnP/NAT-PMP settings; if the router is slow, wait a few seconds and test again.")
            }
            return qsTr("Enable UPnP or NAT-PMP on your router, restart the router, or forward the mapped port to this device manually, then test again.")
        case "restart_router":
            return qsTr("Restart the router so it recreates the mapping, then test again.")
        case "manual_forward":
            return qsTr("Forward the mapped external port to this device manually in the router, then test again.")
        case "router_identity":
            return qsTr("The mapping may point at another device or be stale. Restart peerpolisd or the router to refresh the mapping, then test again.")
        case "port_conflict":
            return qsTr("Another service or device may be using that external port. Re-map the port or restart the router, then test again.")
        case "cgnat":
            return qsTr("Ask your ISP for a public IPv4 address, or rely on relay/hole-punching. No router setting can fix CG-NAT.")
        case "connect_peer":
            return qsTr("Connect to a group or invite a peer outside your network (a peer on your own LAN cannot test this), then test again.")
        case "retry_later":
            return qsTr("Try again in about %1 seconds. The previous evidence stays visible below.").arg(cooldownSeconds)
        case "enable_nat":
            if (String(status.error_code || "") === "disabled_off") {
                return qsTr("Enable port mapping ([network] port_mapping = auto, upnp or natpmp), then test again.")
            }
            if (String(status.error_code || "") === "disabled_nat") {
                return qsTr("Restart peerpolisd without --disable-nat to test reachability.")
            }
            return qsTr("Enable port mapping or NAT traversal in the daemon configuration, then test again.")
        case "forced_private":
            return qsTr("Reachability is forced private by configuration; the external test is intentionally disabled.")
        case "enable_mapping":
            return qsTr("The router rejected the mapping (check the last mapping error above). Enable UPnP/NAT-PMP, restart the router, or forward the port manually, then test again.")
        case "unsupported_config":
            switch (String(status.error_code || "")) {
            case "bt_listener_untraced":
                return qsTr("The public BitTorrent listener cannot be traced in this daemon build; libp2p reachability is still testable.")
            case "relay_not_allowed":
            case "private_path":
                return qsTr("The test needs a direct connection to a peer on a different network; a relay or same-LAN peer cannot verify your port.")
            case "external_ip_missing":
                return qsTr("The router did not report a public address; check the port mapping state first.")
            case "external_ip_not_global":
                return qsTr("The reported external address is not globally routable; the port cannot be tested from the internet.")
            default:
                return qsTr("No supported transport could be tested. Check the mapping state and the daemon build, then test again.")
            }
        default:
            return qsTr("The daemon returned a reachability result this client does not understand. Upgrade the client or peerpolisd, then test again.")
        }
    }

    function errorRemediationText() {
        if (testDisabledMessage.length > 0 && testSupported) {
            return testDisabledMessage
        }
        return qsTr("peerpolisd did not answer in time or the connection dropped. The port mapping state is unchanged; test again.")
    }

    function headlineFor(status) {
        if (testRunning) return qsTr("Testing the mapped port from outside…")
        if (testError.length > 0) return qsTr("The reachability test failed.")
        if (!status) return qsTr("No reachability test has run in this session.")
        switch (String(status.verdict || "unknown")) {
        case "open": return qsTr("Your mapped port accepted a connection from outside.")
        case "closed": return qsTr("The port is mapped, but a direct connection was refused.")
        case "cgnat": return qsTr("Your router's WAN address is private (CG-NAT), so port forwarding cannot work.")
        case "timeout": return qsTr("The reachability test timed out.")
        case "no_peer": return qsTr("No authenticated peer is available to run the external test.")
        case "cooldown": return qsTr("A reachability test ran recently.")
        case "disabled": return qsTr("Port mapping is disabled.")
        case "no_mapping": return qsTr("There is no active port mapping to test.")
        case "unsupported": return qsTr("This port cannot be verified in the current configuration.")
        default: return qsTr("The daemon returned an unknown reachability result.")
        }
    }

    function openEvidenceText(status) {
        if (!status) return ""
        var target = firstOpenTarget(status)
        var transport = target ? String(target.transport || "") : ""
        var endpoint = targetEndpoint(target)
        var prober = String(status.prober_peer_id_short || "")
        var at = formatUnix(Number(status.tested_at || 0))
        var pieces = []
        if (prober.length > 0) {
            pieces.push(qsTr("Verified by peer %1 at %2 on %3.").arg(prober).arg(at).arg(endpoint))
        } else {
            pieces.push(qsTr("Verified at %1 on %2.").arg(at).arg(endpoint))
        }
        pieces.push(provesForTransport(transport))
        return pieces.join(" ")
    }

    function reachabilityFooterText(result) {
        if (!result) return ""
        var parts = [qsTr("Tested at %1").arg(formatUnix(Number(result.tested_at || 0)))]
        if (Number(result.valid_until || 0) > 0) {
            parts.push(qsTr("valid until %1").arg(formatUnix(Number(result.valid_until || 0))))
        }
        var prober = String(result.prober_peer_id_short || "")
        if (prober.length > 0) {
            parts.push(qsTr("verified by peer %1").arg(prober))
        }
        var elapsed = formatElapsed(Number(result.elapsed_ms || 0))
        if (elapsed.length > 0) {
            parts.push(elapsed)
        }
        return parts.join(" · ")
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

            ColumnLayout {
                objectName: "reachabilityTestSection"
                Layout.fillWidth: true
                spacing: Theme.spaceXs
                visible: card.showContent

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: testReachabilityBtn
                        objectName: "testReachabilityButton"
                        enabled: card.testActionEnabled && !card.testRunning
                        activeFocusOnTab: true
                        text: card.testButtonLabel
                        Accessible.name: qsTr("Test port reachability")
                        Accessible.description: card.testActionEnabled
                            ? qsTr("Asks one connected peer to dial this device's mapped port from the internet; it runs only when you choose it and takes up to 15 seconds")
                            : (card.testDisabledMessage.length > 0
                                ? card.testDisabledMessage
                                : qsTr("Reachability test is unavailable from this daemon."))
                        onClicked: {
                            if (card.testRunning || !card.testActionEnabled) return
                            card.testRequested()
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: testReachabilityBtn.enabled
                                ? (testReachabilityBtn.hovered ? Theme.accentHover : Theme.accent)
                                : Theme.bgSurface
                        }
                        contentItem: RowLayout {
                            spacing: 6
                            BusyIndicator {
                                visible: card.testRunning
                                running: card.testRunning
                                implicitWidth: 14
                                implicitHeight: 14
                            }
                            Label {
                                text: testReachabilityBtn.text
                                color: testReachabilityBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: Theme.spaceSm
                                rightPadding: Theme.spaceSm
                            }
                        }
                        HoverToolTip {
                            text: qsTr("Asks one connected peer to dial this device's mapped port from the internet; it takes up to 15 seconds")
                        }
                    }

                    Rectangle {
                        id: reachabilityTestStatusBadge
                        objectName: "reachabilityTestStatusBadge"
                        property bool hintStateBearing: true
                        visible: card.testSupported
                        implicitHeight: 24
                        implicitWidth: statusBadgeLabel.implicitWidth + 20
                        radius: Theme.radiusPill
                        color: Theme.tintColor(card.verdictColor(card.activeVerdict), 0.22)
                        border.color: card.verdictColor(card.activeVerdict)
                        border.width: 1

                        readonly property string stateName: qsTr("Reachability test: %1").arg(card.verdictLabel(card.activeVerdict))
                        readonly property string stateHint: card.verdictHint(card.activeVerdict)

                        Accessible.role: Accessible.StaticText
                        Accessible.name: reachabilityTestStatusBadge.stateName
                        Accessible.description: reachabilityTestStatusBadge.stateHint

                        Label {
                            id: statusBadgeLabel
                            anchors.centerIn: parent
                            text: card.verdictSymbol(card.activeVerdict) + " " + card.verdictLabel(card.activeVerdict)
                                + (card.evidenceStale ? qsTr(" (stale)") : "")
                            color: Theme.textPrimary
                            font.pixelSize: 10
                            font.bold: true
                            Accessible.ignored: true
                        }
                        HoverToolTip {
                            text: reachabilityTestStatusBadge.stateHint
                            tooltipEnabled: reachabilityTestStatusBadge.visible
                        }
                    }

                    Item { Layout.fillWidth: true }
                }

                Label {
                    objectName: "reachabilityTestDisabledNotice"
                    visible: !card.testActionEnabled
                    Layout.fillWidth: true
                    text: card.testDisabledMessage.length > 0
                        ? card.testDisabledMessage
                        : qsTr("Reachability test is unavailable from this daemon.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    textFormat: Text.PlainText
                }

                Label {
                    objectName: "reachabilityTestErrorNotice"
                    visible: card.testError.length > 0
                    Layout.fillWidth: true
                    text: card.testError
                    color: Theme.statusError
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    textFormat: Text.PlainText
                }

                Label {
                    objectName: "reachabilityTestHeadline"
                    Layout.fillWidth: true
                    visible: card.testSupported
                    text: card.headlineFor(card.activeStatus)
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Label {
                    id: reachabilityTestRemediation
                    objectName: "reachabilityTestRemediation"
                    Layout.fillWidth: true
                    visible: card.testSupported && text.length > 0
                    text: card.activeVerdict === "open"
                        ? card.openEvidenceText(card.activeStatus)
                        : (card.testError.length > 0
                            ? card.errorRemediationText()
                            : card.remediationText(card.activeStatus))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "reachabilityTestRunningNote"
                    Layout.fillWidth: true
                    visible: card.testRunning && card.testResult !== null
                    text: qsTr("Previous result; testing again now.")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    visible: card.evidence !== null && card.testOutcome !== null
                    text: qsTr("Last verified test")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    font.bold: true
                }

                ColumnLayout {
                    objectName: "reachabilityTestEvidence"
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs
                    visible: card.evidence !== null

                    Repeater {
                        model: card.evidence && card.evidence.targets ? card.evidence.targets : []

                        delegate: Rectangle {
                            id: reachabilityTargetRow
                            required property var modelData
                            objectName: "reachabilityTargetRow"
                            Layout.fillWidth: true
                            implicitHeight: targetRowLabel.implicitHeight + Theme.spaceSm
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                            border.width: 1
                            Accessible.role: Accessible.StaticText
                            Accessible.name: qsTr("%1 mapping, external port %2 to internal port %3, %4, %5, %6")
                                .arg(card.transportLabel(String(reachabilityTargetRow.modelData.transport || "")))
                                .arg(Number(reachabilityTargetRow.modelData.external_port || 0))
                                .arg(Number(reachabilityTargetRow.modelData.internal_port || 0))
                                .arg(card.targetStateLabel(String(reachabilityTargetRow.modelData.state || "")))
                                .arg(card.evidenceLabel(String(reachabilityTargetRow.modelData.evidence || "")))
                                .arg(card.formatLatency(Number(reachabilityTargetRow.modelData.latency_ms || 0)))

                            Label {
                                id: targetRowLabel
                                anchors.fill: parent
                                anchors.margins: Theme.spaceSm
                                text: card.transportLabel(String(reachabilityTargetRow.modelData.transport || ""))
                                    + "  " + card.targetEndpoint(reachabilityTargetRow.modelData)
                                    + "  · " + card.targetStateLabel(String(reachabilityTargetRow.modelData.state || ""))
                                    + "  · " + card.evidenceLabel(String(reachabilityTargetRow.modelData.evidence || ""))
                                    + "  · " + card.formatLatency(Number(reachabilityTargetRow.modelData.latency_ms || 0))
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                font.family: "monospace"
                                wrapMode: Text.Wrap
                            }
                        }
                    }

                    Label {
                        objectName: "reachabilityTestFooter"
                        Layout.fillWidth: true
                        text: card.reachabilityFooterText(card.evidence)
                        color: Theme.textMuted
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                        Accessible.name: text
                    }

                    Label {
                        objectName: "reachabilityTestTruncatedNote"
                        Layout.fillWidth: true
                        visible: card.evidence !== null && card.evidence.targets_truncated === true
                        text: qsTr("Only the first mapped endpoints were tested; the daemon caps a run at four targets.")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                    }
                }

                Rectangle {
                    id: reachabilityTestStaleBadge
                    objectName: "reachabilityTestStaleBadge"
                    property bool hintStateBearing: true
                    visible: card.evidenceStale
                    implicitHeight: 22
                    implicitWidth: staleBadgeLabel.implicitWidth + 16
                    radius: Theme.radiusPill
                    color: Theme.tintColor(Theme.textMuted, 0.18)
                    border.color: Theme.textMuted
                    border.width: 1

                    readonly property string stateName: qsTr("Reachability evidence: stale")
                    readonly property string stateHint: qsTr("The evidence is older than five minutes and is not current reachability; it refreshes when you test again")

                    Accessible.role: Accessible.StaticText
                    Accessible.name: reachabilityTestStaleBadge.stateName
                    Accessible.description: reachabilityTestStaleBadge.stateHint

                    Label {
                        id: staleBadgeLabel
                        anchors.centerIn: parent
                        text: qsTr("stale")
                        color: Theme.textSecondary
                        font.pixelSize: 10
                        font.bold: true
                        Accessible.ignored: true
                    }
                    HoverToolTip {
                        text: reachabilityTestStaleBadge.stateHint
                        tooltipEnabled: reachabilityTestStaleBadge.visible
                    }
                }

                Label {
                    objectName: "reachabilityTestStaleNotice"
                    Layout.fillWidth: true
                    visible: card.evidenceStale
                    text: qsTr("This evidence is older than the 5-minute validity window and is not current reachability. Test again to refresh it.")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }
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
