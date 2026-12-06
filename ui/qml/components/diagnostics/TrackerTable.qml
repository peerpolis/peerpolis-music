import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Core M17 sanitized tracker status table (UI M25).
//
// Hosts are already reduced by the Go mapper to scheme+host; this component
// never renders a path, query string, passkey or a fabricated countdown.
Rectangle {
    id: table

    objectName: "trackerTable"

    property var rows: []
    property var stateCounts: []
    property int total: 0
    property int loaded: 0
    property bool loadingMore: false
    property bool exhausted: false
    property string stateFilter: "all"
    property string originFilter: "all"

    signal loadMoreRequested()

    readonly property var filtered: filteredRows()
    readonly property bool filtersActive: stateFilter !== "all" || originFilter !== "all"

    function filteredRows() {
        var out = []
        var source = rows && rows.length !== undefined ? rows : []
        for (var i = 0; i < source.length; ++i) {
            var row = source[i]
            if (stateFilter !== "all" && String(row.state || "unknown") !== stateFilter) continue
            if (originFilter !== "all" && String(row.origin || "unknown") !== originFilter) continue
            out.push(row)
        }
        return out
    }

    function stateColor(value) {
        switch (value) {
        case "active": return Theme.accent
        case "idle": return Theme.textSecondary
        case "error": return Theme.statusError
        case "disabled": return Theme.textMuted
        default: return Theme.textSecondary
        }
    }

    function formatUnix(seconds) {
        var n = Number(seconds || 0)
        if (n <= 0) return qsTr("Never")
        if (typeof coreBridge !== "undefined" && coreBridge !== null && coreBridge.formatUnixTimestamp) {
            return coreBridge.formatUnixTimestamp(n)
        }
        return String(n)
    }

    function nextAnnounceText(value) {
        var n = Number(value || 0)
        return n > 0 ? formatUnix(n) : qsTr("unknown")
    }

    function shortHash(value) {
        var text = String(value || "")
        return text.length > 12 ? text.slice(0, 12) + "…" : text
    }

    function stateSummaryText() {
        var parts = []
        var counts = stateCounts && stateCounts.length !== undefined ? stateCounts : []
        for (var i = 0; i < counts.length; ++i) {
            parts.push(String(counts[i].state || "unknown") + " " + Number(counts[i].count || 0))
        }
        return parts.length > 0 ? qsTr("Loaded window: %1").arg(parts.join(" · ")) : ""
    }

    implicitHeight: content.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1
    Accessible.role: Accessible.Pane
    Accessible.name: qsTr("Tracker status inventory")

    ColumnLayout {
        id: content
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Trackers")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            Label {
                objectName: "trackerShowingLabel"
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
            id: stateCountsLabel
            objectName: "trackerStateCounts"
            property bool hintStateBearing: true
            Layout.fillWidth: true
            visible: table.stateSummaryText().length > 0
            text: table.stateSummaryText()
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap

            readonly property int errorCount: {
                var errors = 0
                var counts = table.stateCounts && table.stateCounts.length !== undefined ? table.stateCounts : []
                for (var i = 0; i < counts.length; ++i) {
                    if (String(counts[i].state || "") === "error") errors += Number(counts[i].count || 0)
                }
                return errors
            }
            readonly property int countTotal: {
                var total = 0
                var counts = table.stateCounts && table.stateCounts.length !== undefined ? table.stateCounts : []
                for (var i = 0; i < counts.length; ++i) {
                    total += Number(counts[i].count || 0)
                }
                return total
            }
            readonly property string stateName: table.stateSummaryText()
            readonly property string stateHint: errorCount > 0
                ? qsTr("%1 of %2 loaded trackers report an error; each announce updates their state")
                    .arg(errorCount).arg(countTotal)
                : qsTr("All %1 loaded trackers report no error; each announce updates their state").arg(countTotal)

            HoverToolTip {
                text: stateCountsLabel.stateHint
                tooltipEnabled: stateCountsLabel.visible
            }

            Accessible.role: Accessible.StaticText
            Accessible.name: stateCountsLabel.stateName
            Accessible.description: stateCountsLabel.stateHint
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            ComboBox {
                id: stateCombo
                objectName: "trackerStateFilter"
                readonly property string filterHint: qsTr("Filters the loaded tracker window; it does not re-fetch")
                Layout.preferredWidth: 150
                model: [
                    { value: "all", label: qsTr("All states") },
                    { value: "active", label: qsTr("Active") },
                    { value: "idle", label: qsTr("Idle") },
                    { value: "error", label: qsTr("Error") },
                    { value: "disabled", label: qsTr("Disabled") }
                ]
                textRole: "label"
                currentIndex: table.stateFilter === "active" ? 1
                    : table.stateFilter === "idle" ? 2
                    : table.stateFilter === "error" ? 3
                    : table.stateFilter === "disabled" ? 4 : 0
                onActivated: table.stateFilter = model[currentIndex].value
                Accessible.name: qsTr("Filter trackers by state")
                HoverToolTip { text: stateCombo.filterHint }
            }

            ComboBox {
                id: originCombo
                objectName: "trackerOriginFilter"
                readonly property string filterHint: qsTr("Filters the loaded tracker window; it does not re-fetch")
                Layout.preferredWidth: 150
                model: [
                    { value: "all", label: qsTr("All origins") },
                    { value: "metainfo", label: qsTr("Metainfo") },
                    { value: "magnet", label: qsTr("Magnet") },
                    { value: "request", label: qsTr("Request") },
                    { value: "config", label: qsTr("Config") }
                ]
                textRole: "label"
                currentIndex: table.originFilter === "metainfo" ? 1
                    : table.originFilter === "magnet" ? 2
                    : table.originFilter === "request" ? 3
                    : table.originFilter === "config" ? 4 : 0
                onActivated: table.originFilter = model[currentIndex].value
                Accessible.name: qsTr("Filter trackers by origin")
                HoverToolTip { text: originCombo.filterHint }
            }

            Item { Layout.fillWidth: true }
        }

        ColumnLayout {
            objectName: "trackerRows"
            Layout.fillWidth: true
            spacing: Theme.spaceXs
            Accessible.name: qsTr("Loaded tracker rows")

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label { text: qsTr("Info hash"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 104 }
                Label { text: qsTr("Host"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.fillWidth: true }
                Label { text: qsTr("Origin"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 76 }
                Label { text: qsTr("State"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 84 }
                Label { text: qsTr("Seed / peer"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 96 }
                Label { text: qsTr("Last result"); color: Theme.textMuted; font.pixelSize: 10; font.bold: true; Layout.preferredWidth: 220 }
            }

            Repeater {
                model: table.filtered

                delegate: Rectangle {
                    id: rowCard
                    required property var modelData
                    required property int index

                    objectName: "trackerRow"
                    Layout.fillWidth: true
                    implicitHeight: rowCol.implicitHeight + Theme.spaceSm
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1
                    Accessible.role: Accessible.StaticText
                    Accessible.name: qsTr("%1 tracker at %2, state %3")
                        .arg(String(modelData.origin || "unknown"))
                        .arg(String(modelData.tracker_host || "unknown host"))
                        .arg(String(modelData.state || "unknown"))

                    ColumnLayout {
                        id: rowCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceSm
                        spacing: 2

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Label {
                                text: table.shortHash(rowCard.modelData.info_hash_hex)
                                color: Theme.textPrimary
                                font.pixelSize: 11
                                font.family: "monospace"
                                Layout.preferredWidth: 104
                                HoverToolTip {
                                    text: qsTr("Full info hash: %1").arg(String(rowCard.modelData.info_hash_hex || ""))
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 4

                                Label {
                                    objectName: "trackerHostLabel"
                                    text: String(rowCard.modelData.tracker_host || qsTr("unknown host"))
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                    elide: Text.ElideMiddle
                                    Layout.fillWidth: true
                                }

                                Rectangle {
                                    id: privateBadge
                                    objectName: "trackerPrivateBadge"
                                    property bool hintStateBearing: true
                                    visible: !!rowCard.modelData.private
                                    implicitHeight: 18
                                    implicitWidth: privateLbl.implicitWidth + 10
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.tierPublicGroup, 0.2)
                                    border.color: Theme.tierPublicGroup
                                    readonly property string stateName: privateBadge.visible
                                        ? qsTr("Private tracker") : qsTr("Public tracker")
                                    readonly property string stateHint: privateBadge.visible
                                        ? qsTr("This tracker URL carries credentials, so only the redacted host is shown; it is never copied")
                                        : qsTr("This tracker URL carries no credentials, so the full host is shown and can be copied")
                                    Label {
                                        id: privateLbl
                                        anchors.centerIn: parent
                                        text: "\uD83D\uDD12 " + qsTr("private")
                                        color: Theme.textPrimary
                                        font.pixelSize: 9
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                    HoverToolTip {
                                        text: privateBadge.stateHint
                                        tooltipEnabled: privateBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: privateBadge.stateName
                                    Accessible.description: privateBadge.stateHint
                                }

                                Rectangle {
                                    id: injectedBadge
                                    objectName: "trackerInjectedBadge"
                                    property bool hintStateBearing: true
                                    visible: !!rowCard.modelData.injected
                                    implicitHeight: 18
                                    implicitWidth: injectedLbl.implicitWidth + 10
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.statusWarning, 0.2)
                                    border.color: Theme.statusWarning
                                    readonly property string stateName: injectedBadge.visible
                                        ? qsTr("Injected tracker") : qsTr("Configured tracker")
                                    readonly property string stateHint: injectedBadge.visible
                                        ? qsTr("Added automatically from the daemon tracker configuration; it leaves the list when that configuration changes")
                                        : qsTr("Added by you or learned from a torrent; it stays in the list until removed")
                                    Label {
                                        id: injectedLbl
                                        anchors.centerIn: parent
                                        text: qsTr("auto")
                                        color: Theme.textPrimary
                                        font.pixelSize: 9
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                    HoverToolTip {
                                        text: injectedBadge.stateHint
                                        tooltipEnabled: injectedBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: injectedBadge.stateName
                                    Accessible.description: injectedBadge.stateHint
                                }
                            }

                            Label {
                                text: String(rowCard.modelData.origin || "unknown")
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                Layout.preferredWidth: 76
                            }

                            Rectangle {
                                implicitHeight: 20
                                implicitWidth: stateLbl.implicitWidth + 14
                                radius: Theme.radiusPill
                                color: Theme.tintColor(table.stateColor(String(rowCard.modelData.state || "unknown")), 0.18)
                                border.color: table.stateColor(String(rowCard.modelData.state || "unknown"))
                                Label {
                                    id: stateLbl
                                    anchors.centerIn: parent
                                    text: String(rowCard.modelData.state || "unknown")
                                    color: Theme.textPrimary
                                    font.pixelSize: 10
                                    font.bold: true
                                    Accessible.ignored: true
                                }
                            }

                            Label {
                                text: String(Number(rowCard.modelData.swarm_seeders || 0)) + " / " + String(Number(rowCard.modelData.swarm_peers || 0))
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                Layout.preferredWidth: 96
                            }

                            Label {
                                text: qsTr("Last: %1 · Next: %2")
                                    .arg(table.formatUnix(rowCard.modelData.last_result_at))
                                    .arg(table.nextAnnounceText(rowCard.modelData.next_announce_estimate))
                                color: Theme.textSecondary
                                font.pixelSize: 11
                                Layout.preferredWidth: 220
                                elide: Text.ElideRight
                            }
                        }

                        Label {
                            visible: String(rowCard.modelData.last_error || "").length > 0
                            Layout.fillWidth: true
                            text: String(rowCard.modelData.last_error || "")
                            color: Theme.statusWarning
                            font.pixelSize: 9
                            wrapMode: Text.Wrap
                            textFormat: Text.PlainText
                        }
                    }
                }
            }

            Label {
                objectName: "trackerEmptyNotice"
                visible: table.filtered.length === 0
                Layout.fillWidth: true
                text: table.filtersActive
                    ? qsTr("No loaded trackers match the current filters.")
                    : qsTr("No external trackers configured for the active swarms.")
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
                text: qsTr("Filters apply to the %1 loaded tracker(s); state counts above also describe the loaded window.").arg(table.loaded)
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }

            Button {
                objectName: "trackerLoadMoreButton"
                visible: table.loaded < table.total && !table.exhausted
                enabled: !table.loadingMore
                text: table.loadingMore ? qsTr("Loading...") : qsTr("Load more trackers")
                Accessible.name: qsTr("Load more trackers")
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
