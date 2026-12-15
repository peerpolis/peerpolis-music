import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Core M17 connection inventory (UI M25).
//
// Filters and "Load more" are client-side over the loaded window; the parent
// appends pages and keeps the window size stable across auto-refresh.
Rectangle {
    id: table

    objectName: "connectionTable"

    property var rows: []
    property var summary: ({})
    property int total: 0
    property int loaded: 0
    property bool loadingMore: false
    property bool exhausted: false
    property string directionFilter: "all"
    property string transportFilter: "all"
    property string relayFilter: "all"

    signal loadMoreRequested()

    readonly property var filtered: filteredRows()
    readonly property bool filtersActive: directionFilter !== "all" || transportFilter !== "all" || relayFilter !== "all"

    function filteredRows() {
        var out = []
        var source = rows && rows.length !== undefined ? rows : []
        for (var i = 0; i < source.length; ++i) {
            var row = source[i]
            if (directionFilter !== "all" && String(row.direction || "unknown") !== directionFilter) continue
            if (transportFilter !== "all" && String(row.transport || "unknown") !== transportFilter) continue
            if (relayFilter === "direct" && !!row.relayed) continue
            if (relayFilter === "relayed" && !row.relayed) continue
            out.push(row)
        }
        return out
    }

    function formatBytes(value) {
        var n = Number(value || 0)
        if (typeof coreBridge !== "undefined" && coreBridge !== null && coreBridge.formatBytes) {
            return coreBridge.formatBytes(n)
        }
        if (n < 1024) return n + " B"
        if (n < 1048576) return (n / 1024).toFixed(1) + " KiB"
        if (n < 1073741824) return (n / 1048576).toFixed(1) + " MiB"
        return (n / 1073741824).toFixed(1) + " GiB"
    }

    function formatRate(value) {
        return formatBytes(value) + "/s"
    }

    function transportLabel(value) {
        var v = String(value || "unknown")
        if (v === "webtransport") return qsTr("WebTransport")
        if (v === "tcp") return qsTr("TCP")
        if (v === "quic") return qsTr("QUIC")
        if (v === "other") return qsTr("Other")
        return qsTr("Unknown")
    }

    function directionColor(value) {
        return value === "inbound" ? Theme.tierPrivateGroup : Theme.accent
    }

    implicitHeight: content.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1
    Accessible.role: Accessible.Pane
    Accessible.name: qsTr("Peer connection inventory")

    ColumnLayout {
        id: content
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Connections")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            Label {
                objectName: "connectionShowingLabel"
                text: qsTr("showing %1 of %2").arg(table.filtered.length).arg(table.total)
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                Accessible.name: text
            }

            Item { Layout.fillWidth: true }

            BusyIndicator {
                visible: table.loadingMore
                running: table.loadingMore
                implicitWidth: 18
                implicitHeight: 18
            }
        }

        Label {
            Layout.fillWidth: true
            text: qsTr("%1 inbound · %2 outbound · %3 relayed · %4 in / %5 out")
                .arg(Number(table.summary.inbound || 0))
                .arg(Number(table.summary.outbound || 0))
                .arg(Number(table.summary.relayed || 0))
                .arg(table.formatBytes(table.summary.bytes_in_total))
                .arg(table.formatBytes(table.summary.bytes_out_total))
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            ComboBox {
                id: directionCombo
                objectName: "connectionDirectionFilter"
                readonly property string filterHint: qsTr("Filters the loaded connection window; it does not re-fetch")
                Layout.preferredWidth: 150
                model: [
                    { value: "all", label: qsTr("All directions") },
                    { value: "inbound", label: qsTr("Inbound") },
                    { value: "outbound", label: qsTr("Outbound") }
                ]
                textRole: "label"
                currentIndex: table.directionFilter === "inbound" ? 1 : table.directionFilter === "outbound" ? 2 : 0
                onActivated: table.directionFilter = model[currentIndex].value
                Accessible.name: qsTr("Filter connections by direction")
                Accessible.description: qsTr("Filters the loaded connection window; it does not re-fetch from the daemon")
                HoverToolTip { text: directionCombo.filterHint }
            }

            ComboBox {
                id: transportCombo
                objectName: "connectionTransportFilter"
                readonly property string filterHint: qsTr("Filters the loaded connection window; it does not re-fetch")
                Layout.preferredWidth: 150
                model: [
                    { value: "all", label: qsTr("All transports") },
                    { value: "tcp", label: qsTr("TCP") },
                    { value: "quic", label: qsTr("QUIC") },
                    { value: "webtransport", label: qsTr("WebTransport") },
                    { value: "other", label: qsTr("Other") }
                ]
                textRole: "label"
                currentIndex: table.transportFilter === "tcp" ? 1
                    : table.transportFilter === "quic" ? 2
                    : table.transportFilter === "webtransport" ? 3
                    : table.transportFilter === "other" ? 4 : 0
                onActivated: table.transportFilter = model[currentIndex].value
                Accessible.name: qsTr("Filter connections by transport")
                Accessible.description: qsTr("Filters the loaded connection window; it does not re-fetch from the daemon")
                HoverToolTip { text: transportCombo.filterHint }
            }

            ComboBox {
                id: relayCombo
                objectName: "connectionRelayFilter"
                readonly property string filterHint: qsTr("Filters the loaded connection window; it does not re-fetch")
                Layout.preferredWidth: 140
                model: [
                    { value: "all", label: qsTr("All paths") },
                    { value: "direct", label: qsTr("Direct only") },
                    { value: "relayed", label: qsTr("Relayed only") }
                ]
                textRole: "label"
                currentIndex: table.relayFilter === "direct" ? 1 : table.relayFilter === "relayed" ? 2 : 0
                onActivated: table.relayFilter = model[currentIndex].value
                Accessible.name: qsTr("Filter connections by relay path")
                Accessible.description: qsTr("Filters the loaded connection window; it does not re-fetch from the daemon")
                HoverToolTip { text: relayCombo.filterHint }
            }

            Item { Layout.fillWidth: true }
        }

        ColumnLayout {
            objectName: "connectionRows"
            Layout.fillWidth: true
            spacing: Theme.spaceXs
            Accessible.name: qsTr("Loaded connection rows")

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label { text: qsTr("Peer"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 104 }
                Label { text: qsTr("Direction"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 84 }
                Label { text: qsTr("Transport"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 132 }
                Label { text: qsTr("Source"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 92 }
                Label { text: qsTr("Streams"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 64 }
                Label { text: qsTr("Bytes in / out"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.fillWidth: true }
                Label { text: qsTr("Rates"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 140 }
            }

            Repeater {
                model: table.filtered

                delegate: Rectangle {
                    id: rowCard
                    required property var modelData
                    required property int index

                    objectName: "connectionRow"
                    Layout.fillWidth: true
                    implicitHeight: rowCol.implicitHeight + Theme.spaceSm
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1
                    Accessible.role: Accessible.StaticText
                    Accessible.name: qsTr("%1 connection to %2 over %3")
                        .arg(String(modelData.direction || "unknown"))
                        .arg(String(modelData.peer_id_short || modelData.peer_id || "unknown peer"))
                        .arg(table.transportLabel(modelData.transport))

                    ColumnLayout {
                        id: rowCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceSm
                        spacing: 2

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Label {
                                text: String(rowCard.modelData.peer_id_short || String(rowCard.modelData.peer_id || "").slice(0, 8) || qsTr("unknown"))
                                color: Theme.textPrimary
                                font.pixelSize: 11
                                font.bold: true
                                font.family: "monospace"
                                elide: Text.ElideRight
                                Layout.preferredWidth: 104
                                HoverToolTip {
                                    text: qsTr("Full peer ID: %1").arg(String(rowCard.modelData.peer_id || ""))
                                }
                            }

                            Rectangle {
                                implicitHeight: 20
                                implicitWidth: directionLbl.implicitWidth + 14
                                radius: Theme.radiusPill
                                color: Theme.tintColor(table.directionColor(String(rowCard.modelData.direction || "unknown")), 0.18)
                                border.color: table.directionColor(String(rowCard.modelData.direction || "unknown"))
                                Label {
                                    id: directionLbl
                                    anchors.centerIn: parent
                                    text: String(rowCard.modelData.direction || "unknown")
                                    color: Theme.textPrimary
                                    font.pixelSize: 10
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                            }

                            RowLayout {
                                Layout.preferredWidth: 132
                                spacing: 4
                                Label {
                                    text: table.transportLabel(rowCard.modelData.transport)
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                }
                                Rectangle {
                                    id: relayBadge
                                    objectName: "connectionRelayBadge"
                                    property bool hintStateBearing: true
                                    visible: !!rowCard.modelData.relayed
                                    implicitHeight: 18
                                    implicitWidth: relayLbl.implicitWidth + 10
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.tierPublicGroup, 0.2)
                                    border.color: Theme.tierPublicGroup
                                    readonly property string stateName: relayBadge.visible
                                        ? qsTr("Relayed connection") : qsTr("Direct connection")
                                    readonly property string stateHint: relayBadge.visible
                                        ? qsTr("Traffic reaches this peer through a relay over %1; it becomes direct when a direct path opens")
                                            .arg(table.transportLabel(rowCard.modelData.transport))
                                        : qsTr("Traffic reaches this peer directly over %1; it becomes relayed when no direct path works")
                                            .arg(table.transportLabel(rowCard.modelData.transport))
                                    Label {
                                        id: relayLbl
                                        anchors.centerIn: parent
                                        text: qsTr("relay")
                                        color: Theme.textPrimary
                                        font.pixelSize: 9
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                    HoverToolTip {
                                        text: relayBadge.stateHint
                                        tooltipEnabled: relayBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: relayBadge.stateName
                                    Accessible.description: relayBadge.stateHint
                                }
                                Rectangle {
                                    id: limitedBadge
                                    objectName: "connectionLimitedBadge"
                                    property bool hintStateBearing: true
                                    visible: !!rowCard.modelData.limited
                                    implicitHeight: 18
                                    implicitWidth: limitedLbl.implicitWidth + 10
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.statusWarning, 0.2)
                                    border.color: Theme.statusWarning
                                    readonly property string stateName: limitedBadge.visible
                                        ? qsTr("Resource-limited connection") : qsTr("Unlimited connection")
                                    readonly property string stateHint: limitedBadge.visible
                                        ? qsTr("The daemon limits this %1 connection to protect local resources; the limit lifts when pressure drops")
                                            .arg(table.transportLabel(rowCard.modelData.transport))
                                        : qsTr("This %1 connection is not resource-limited")
                                            .arg(table.transportLabel(rowCard.modelData.transport))
                                    Label {
                                        id: limitedLbl
                                        anchors.centerIn: parent
                                        text: qsTr("limited")
                                        color: Theme.textPrimary
                                        font.pixelSize: 9
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                    HoverToolTip {
                                        text: limitedBadge.stateHint
                                        tooltipEnabled: limitedBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: limitedBadge.stateName
                                    Accessible.description: limitedBadge.stateHint
                                }
                            }

                            Label {
                                text: String(rowCard.modelData.discovery_source || "unknown")
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                Layout.preferredWidth: 92
                                elide: Text.ElideRight
                            }

                            Label {
                                text: String(Number(rowCard.modelData.active_streams || 0))
                                color: Theme.textPrimary
                                font.pixelSize: 11
                                Layout.preferredWidth: 64
                                HoverToolTip {
                                    text: {
                                        var protocols = rowCard.modelData.protocols
                                        if (!protocols || protocols.length === 0) return qsTr("No open protocol streams")
                                        return qsTr("Open protocols:\n%1").arg(protocols.join("\n"))
                                    }
                                }
                            }

                            Label {
                                text: table.formatBytes(rowCard.modelData.bytes_in) + " / " + table.formatBytes(rowCard.modelData.bytes_out)
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                Layout.fillWidth: true
                                elide: Text.ElideRight
                            }

                            RowLayout {
                                spacing: 2
                                Layout.preferredWidth: 140
                                Icon {
                                    name: "arrow_downward"
                                    size: Theme.iconXs
                                    color: Theme.accent
                                }
                                Label {
                                    text: table.formatRate(rowCard.modelData.rate_in_bps)
                                    color: Theme.accent
                                    font.pixelSize: 11
                                    font.bold: true
                                }
                                Icon {
                                    name: "arrow_upward"
                                    size: Theme.iconXs
                                    color: Theme.accent
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: table.formatRate(rowCard.modelData.rate_out_bps)
                                    color: Theme.accent
                                    font.pixelSize: 11
                                    font.bold: true
                                    elide: Text.ElideRight
                                }
                            }
                        }

                        Label {
                            visible: String(rowCard.modelData.remote_addr || "").length > 0
                            Layout.fillWidth: true
                            text: String(rowCard.modelData.remote_addr || "")
                            color: Theme.textMuted
                            font.pixelSize: 9
                            font.family: "monospace"
                            elide: Text.ElideMiddle
                        }
                    }
                }
            }

            Label {
                objectName: "connectionEmptyNotice"
                visible: table.filtered.length === 0
                Layout.fillWidth: true
                text: table.filtersActive
                    ? qsTr("No loaded connections match the current filters.")
                    : qsTr("No active peer connections.")
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
                Accessible.name: text
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                visible: table.filtersActive
                text: qsTr("Filters apply to the %1 loaded connection(s), not to the full swarm.").arg(table.loaded)
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }

            Button {
                objectName: "connectionLoadMoreButton"
                visible: table.loaded < table.total && !table.exhausted
                enabled: !table.loadingMore
                text: table.loadingMore ? qsTr("Loading...") : qsTr("Load more connections")
                Accessible.name: qsTr("Load more connections")
                Accessible.description: qsTr("Loads the next page of connections and appends it to the loaded window")
                onClicked: table.loadMoreRequested()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: parent.hovered ? Theme.bgHover : Theme.bgSurface
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: parent.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                }
                HoverToolTip { text: qsTr("Loads the next page and appends it to the loaded window") }
            }
        }
    }
}
