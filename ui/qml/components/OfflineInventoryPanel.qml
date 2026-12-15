import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music 1.0

// UI Milestone 75: offline inventory panel (Library "Offline" tab).
//
// The panel renders a pure projection produced by
// `library.offline.inventory`; it never derives availability from file names,
// paths or stream URLs. Every row is one track, sourced from this device or from
// the connected device, with the pin-kind badge kept separate from the state
// badge so "Downloaded", "Auto-cache" and "Prefetch" keep their meaning.
Rectangle {
    id: panel
    objectName: "offlineInventoryPanel"

    property var items: []
    property var devices: []
    property var summary: null
    property var freshness: null
    property bool loading: false
    property string errorText: ""
    property bool filteredEmpty: false
    property string selectedDevice: "self"

    signal inspectRequested(var track)
    signal playRequested(var track)
    signal browseRequested()
    signal settingsRequested()
    signal retryRequested()
    signal deviceSelected(string deviceRef)

    color: "transparent"
    implicitHeight: panelContent.implicitHeight
    implicitWidth: panelContent.implicitWidth

    function formatBytes(bytes) {
        var value = Number(bytes || 0)
        if (value <= 0) return qsTr("0 B")
        var units = ["B", "KB", "MB", "GB", "TB"]
        var idx = 0
        while (value >= 1024 && idx < units.length - 1) {
            value = value / 1024
            ++idx
        }
        return (idx === 0 ? Math.round(value) : value.toFixed(1)) + " " + units[idx]
    }

    function stateLabel(state) {
        switch (String(state || "")) {
        case "available_here": return qsTr("On this device")
        case "available_on_device": return qsTr("On other device")
        case "pending": return qsTr("Downloading")
        case "paused": return qsTr("Paused")
        case "missing": return qsTr("Missing")
        case "stale": return qsTr("Needs verification")
        default: return qsTr("Unknown")
        }
    }

    function stateHint(state) {
        switch (String(state || "")) {
        case "available_here": return qsTr("The file was verified present on this device and can play without a network.")
        case "available_on_device": return qsTr("The connected device reported this file present. It has not been downloaded here.")
        case "pending": return qsTr("A download is in progress. It is not available offline until it finishes.")
        case "paused": return qsTr("The download is paused. Resume it to make this available offline.")
        case "missing": return qsTr("The file was present before but is now missing. Download it again to restore offline access.")
        case "stale": return qsTr("The last verification is old and could not be confirmed. Verify it or play it to refresh.")
        default: return qsTr("Presence has never been confirmed for this track.")
        }
    }

    function pinKindLabel(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Downloaded")
        case "auto_cache": return qsTr("Auto-cache")
        case "prefetch": return qsTr("Prefetch")
        default: return ""
        }
    }

    function pinKindHint(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Saved offline on purpose; it stays until you remove it.")
        case "auto_cache": return qsTr("Cached automatically in the background; it can be evicted for space.")
        case "prefetch": return qsTr("Prefetched ahead of playback; it can be evicted for space.")
        default: return ""
        }
    }

    function originText(item) {
        if (!item) return ""
        var label = item.origin_label ? String(item.origin_label) : ""
        return label.length > 0 ? label : qsTr("This device")
    }

    function qualityText(item) {
        if (!item || !item.quality_hint) return ""
        return String(item.quality_hint)
    }

    function isPlayable(item) {
        if (!item) return false
        return item.state === "available_here" || item.state === "available_on_device"
    }

    function availabilityText(item) {
        if (!item) return ""
        if (isPlayable(item)) return qsTr("Available offline")
        return stateLabel(item.state)
    }

    function storageLabel(item) {
        if (!item) return qsTr("Local Library")
        var origin = String(item.origin || "")
        if (origin === "mirror") return qsTr("Mirror")
        if (origin === "daemon_device") return qsTr("Connected device")
        return qsTr("Local Library")
    }

    function originalSourceText(item) {
        if (!item) return qsTr("Local Library (origin unknown)")
        var label = item.original_source_label ? String(item.original_source_label).trim() : ""
        if (label.length > 0) return label
        return qsTr("Local Library (origin unknown)")
    }

    function originalSourceLine(item) {
        return qsTr("Downloaded from %1").arg(originalSourceText(item))
    }

    function seedingSupported() {
        if (!freshness || freshness.daemon_connected !== true) return true
        if (freshness.daemon_seeding_supported === undefined) return true
        return freshness.daemon_seeding_supported === true
    }

    function seedingText(item) {
        if (!item) return ""
        if (item.is_torrent_source !== true) return qsTr("Not a torrent source")
        if (!seedingSupported()) return qsTr("Requires peerpolisd 0.66.0+")
        if (item.seeding_active === true) {
            return qsTr("Seeding reciprocally • %1 shared").arg(Theme.formatSharedBytes(item.uploaded_bytes || 0))
        }
        return qsTr("Not currently seeding")
    }

    function rowCount() { return items ? items.length : 0 }
    function itemAt(index) {
        if (!items || index < 0 || index >= items.length) return ({})
        return items[index]
    }

    readonly property bool showsEmpty: !loading && errorText.length === 0 && rowCount() === 0
    readonly property bool trueEmpty: showsEmpty && !filteredEmpty
        && (!summary || Number(summary.tracks || 0) === 0)
    readonly property bool deviceUnreachable: freshness && freshness.daemon_connected === false

    ColumnLayout {
        id: panelContent
        anchors.fill: parent
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Available offline")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontLg
                font.bold: true
            }

            Label {
                visible: summary !== null && Number(summary.tracks || 0) > 0
                text: summary
                    ? qsTr("%1 track(s) • %2").arg(Number(summary.tracks || 0)).arg(panel.formatBytes(summary.bytes))
                    : ""
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }

            Item { Layout.fillWidth: true }

            Button {
                id: refreshButton
                objectName: "offlineInventoryRefreshButton"
                text: qsTr("Refresh")
                Accessible.name: qsTr("Refresh offline inventory")
                Accessible.description: qsTr("Re-reads what is stored offline on this device and on the connected device.")
                HoverToolTip { text: qsTr("Re-read the offline inventory and its verification state") }
                onClicked: panel.retryRequested()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: refreshButton.hovered ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1
                }
                contentItem: Label {
                    text: refreshButton.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    leftPadding: 12
                    rightPadding: 12
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }

        // Device chips: one per observable device. Labels are sanitized by the core.
        Flow {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            visible: devices !== null && devices.length > 0

            Repeater {
                model: panel.devices

                delegate: Button {
                    id: deviceChip
                    objectName: "offlineInventoryDeviceChip"
                    required property var modelData
                    readonly property string deviceRef: modelData && modelData.device_ref
                        ? String(modelData.device_ref) : "self"
                    readonly property string deviceLabel: modelData && modelData.label
                        ? String(modelData.label) : qsTr("This device")
                    readonly property int deviceCount: modelData ? Number(modelData.available_count || 0) : 0
                    readonly property string deviceState: modelData && modelData.state
                        ? String(modelData.state) : "online"
                    readonly property bool selected: panel.selectedDevice === deviceRef
                    text: deviceLabel + " · " + deviceCount
                    implicitHeight: 26
                    Accessible.name: qsTr("%1: %2 item(s) available offline").arg(deviceLabel).arg(deviceCount)
                    Accessible.description: deviceState === "unavailable"
                        ? qsTr("This device cannot be reached, so its availability cannot be verified.")
                        : qsTr("Shows the offline inventory published by this device.")
                    Accessible.checkable: true
                    Accessible.checked: selected
                    onClicked: panel.deviceSelected(deviceRef)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: deviceChip.selected
                            ? Theme.tintColor(Theme.accent, 0.22)
                            : (deviceChip.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: deviceChip.selected ? Theme.accent : Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: Label {
                        text: deviceChip.text
                        color: deviceChip.selected ? Theme.accent : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: deviceChip.selected
                        leftPadding: 12
                        rightPadding: 12
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                    HoverToolTip { text: qsTr("Show what this device reports as available offline") }
                }
            }
        }

        Rectangle {
            objectName: "offlineInventoryDegradedBanner"
            Layout.fillWidth: true
            visible: panel.deviceUnreachable && panel.rowCount() > 0
            color: Theme.tintColor(Theme.accent, 0.12)
            radius: Theme.radiusSm
            implicitHeight: degradedLabel.implicitHeight + Theme.spaceSm * 2

            Label {
                id: degradedLabel
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                text: qsTr("The connected device is unreachable. Availability on it cannot be verified right now; showing what this device has.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.WordWrap
            }
        }

        Label {
            objectName: "offlineInventoryError"
            Layout.fillWidth: true
            visible: panel.errorText.length > 0
            text: panel.errorText
            color: "#FF6B6B"
            font.pixelSize: Theme.fontSm
            wrapMode: Text.WordWrap
        }

        Label {
            objectName: "offlineInventoryLoading"
            Layout.fillWidth: true
            visible: panel.loading
            text: qsTr("Reading local files…")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
        }

        // Empty state: explains how to make content available offline.
        Rectangle {
            objectName: "offlineInventoryEmpty"
            Layout.fillWidth: true
            visible: panel.showsEmpty
            color: Theme.bgElevated
            radius: Theme.radiusMd
            implicitHeight: emptyColumn.implicitHeight + Theme.spaceLg * 2

            ColumnLayout {
                id: emptyColumn
                anchors.centerIn: parent
                width: parent.width - Theme.spaceLg * 2
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: panel.trueEmpty
                        ? qsTr("Nothing is available offline yet")
                        : qsTr("No offline tracks match this filter")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    wrapMode: Text.WordWrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: panel.trueEmpty
                    text: qsTr("Music becomes available offline when you download an album, enable album auto-cache, or save a playlist for offline listening. Cached and prefetched files count as available but can be evicted to free space.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.WordWrap
                }
                RowLayout {
                    spacing: Theme.spaceSm
                    visible: panel.trueEmpty

                    Button {
                        id: browseButton
                        objectName: "offlineInventoryBrowseButton"
                        text: qsTr("Browse albums")
                        Accessible.name: qsTr("Browse albums")
                        Accessible.description: qsTr("Opens the album list where a download can be started.")
                        HoverToolTip { text: qsTr("Open the album list to download music for offline listening") }
                        onClicked: panel.browseRequested()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label {
                            text: browseButton.text
                            color: Theme.bgCanvas
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 14
                            rightPadding: 14
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    Button {
                        id: settingsButton
                        objectName: "offlineInventorySettingsButton"
                        text: qsTr("Download settings")
                        Accessible.name: qsTr("Open download settings")
                        Accessible.description: qsTr("Opens storage settings where automatic album caching can be enabled.")
                        HoverToolTip { text: qsTr("Open storage and download settings") }
                        onClicked: panel.settingsRequested()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: settingsButton.hovered ? Theme.bgHover : Theme.bgElevated
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: settingsButton.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: 14
                            rightPadding: 14
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        // Rows are plain Items (not controls); their actions live in real buttons
        // so the hint registry can describe them individually.
        Repeater {
            model: panel.items

            delegate: Rectangle {
                objectName: "offlineInventoryRow"
                required property var modelData
                Layout.fillWidth: true
                implicitHeight: rowContent.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.bgElevated
                Accessible.role: Accessible.ListItem
                Accessible.name: {
                    var item = modelData
                    var parts = [String(item.title || ""), qsTr("by %1").arg(String(item.artist || ""))]
                    parts.push(panel.stateLabel(item.state))
                    if (panel.pinKindLabel(item.pin_kind).length > 0) parts.push(panel.pinKindLabel(item.pin_kind))
                    parts.push(panel.formatBytes(item.size_bytes))
                    parts.push(panel.originText(item))
                    return parts.join(", ")
                }
                Accessible.description: panel.stateHint(modelData.state)

                RowLayout {
                    id: rowContent
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    spacing: Theme.spaceSm

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2
                        Label {
                            Layout.fillWidth: true
                            text: String(modelData.title || "")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                            elide: Text.ElideRight
                        }
                        Label {
                            Layout.fillWidth: true
                            text: {
                                var parts = [String(modelData.artist || "")]
                                if (modelData.album) parts.push(String(modelData.album))
                                if (panel.qualityText(modelData).length > 0) parts.push(panel.qualityText(modelData))
                                if (Number(modelData.versions || 1) > 1) parts.push(qsTr("%1 versions").arg(Number(modelData.versions)))
                                return parts.join(" · ")
                            }
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                        Label {
                            objectName: "offlineInventoryAvailabilityLabel"
                            Layout.fillWidth: true
                            text: panel.availabilityText(modelData) + " • " + panel.storageLabel(modelData)
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                        Label {
                            objectName: "offlineInventoryOriginalSourceLabel"
                            Layout.fillWidth: true
                            text: panel.originalSourceLine(modelData)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                        Label {
                            objectName: "offlineInventorySeedingStatus"
                            Layout.fillWidth: true
                            text: panel.seedingText(modelData)
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideRight
                        }
                    }

                    Rectangle {
                        objectName: "offlineInventoryPinBadge"
                        property bool hintStateBearing: true
                        readonly property string kindLabel: panel.pinKindLabel(modelData.pin_kind)
                        readonly property string stateName: kindLabel
                        readonly property string stateHint: panel.pinKindHint(modelData.pin_kind)
                        visible: kindLabel.length > 0
                        implicitHeight: 22
                        implicitWidth: pinBadgeLabel.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: Theme.tintColor(Theme.accent, 0.18)
                        Accessible.role: Accessible.StaticText
                        Accessible.name: stateName
                        Accessible.description: stateHint
                        Label {
                            id: pinBadgeLabel
                            anchors.centerIn: parent
                            text: parent.kindLabel
                            color: Theme.accent
                            font.pixelSize: Theme.fontXs
                            Accessible.ignored: true
                        }
                        HoverToolTip { text: parent.stateHint }
                    }

                    Rectangle {
                        objectName: "offlineInventoryStateBadge"
                        property bool hintStateBearing: true
                        readonly property string stateName: panel.stateLabel(modelData.state)
                        readonly property string stateHint: panel.stateHint(modelData.state)
                        implicitHeight: 22
                        implicitWidth: stateBadgeLabel.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: Theme.bgCanvas
                        border.color: Theme.borderSubtle
                        border.width: 1
                        Accessible.role: Accessible.StaticText
                        Accessible.name: stateName
                        Accessible.description: stateHint
                        Label {
                            id: stateBadgeLabel
                            anchors.centerIn: parent
                            text: parent.stateName
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            Accessible.ignored: true
                        }
                        HoverToolTip { text: parent.stateHint }
                    }

                    Label {
                        text: panel.formatBytes(modelData.size_bytes)
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    Button {
                        id: inspectButton
                        objectName: "offlineInventoryInspectButton"
                        text: qsTr("Files")
                        Accessible.name: qsTr("Inspect local files for %1").arg(String(modelData.title || ""))
                        Accessible.description: qsTr("Lists every local file associated with this track and which one is playing.")
                        HoverToolTip { text: qsTr("Show every local file for this track and which one is playing") }
                        onClicked: panel.inspectRequested(modelData)
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: inspectButton.hovered ? Theme.bgHover : Theme.bgCanvas
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: inspectButton.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: 10
                            rightPadding: 10
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    Button {
                        id: playButton
                        objectName: "offlineInventoryPlayButton"
                        visible: panel.isPlayable(modelData)
                        text: qsTr("Play")
                        Accessible.name: qsTr("Play %1").arg(String(modelData.title || ""))
                        Accessible.description: qsTr("Starts playback of this track from its available local source.")
                        HoverToolTip { text: qsTr("Play this track from the available offline source") }
                        onClicked: panel.playRequested(modelData)
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: playButton.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: playButton.text
                            color: Theme.bgCanvas
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 12
                            rightPadding: 12
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        Label {
            objectName: "offlineInventoryLegend"
            Layout.fillWidth: true
            visible: panel.rowCount() > 0
            text: qsTr("Downloaded files stay until you remove them. Auto-cache and prefetch files are evictable cache, not downloads. “On other device” means the connected device reports the file; it has not been downloaded here.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.WordWrap
        }
    }
}
