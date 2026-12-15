import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 61: per-transfer detail sheet.
//
// Aggregate header (direction, state, rates, peers/seeders, sources, availability,
// pin state) plus the Core M32 per-peer table. The peer table is read-only and
// sorted/capped in Go; when the daemon cannot answer (older core or a row without
// a group + SHA-256 info hash) the sheet explains that instead of failing.
OverlayPanel {
    id: sheet

    property var rowData: ({})
    property var peers: []
    property bool peersLoading: false
    property string peersError: ""
    property string peersNotice: ""
    property string reqPeersId: ""
    readonly property int maxPeers: 200

    signal openAlbumRequested(string mbid)

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool isUpload: !!rowData && String(rowData.direction || "") === "up"
    readonly property bool hasPeerIdentity: !!rowData && rowData.has_peer_detail === true
    readonly property bool waitingForPeers: isUpload && Number(rowData.peers || 0) === 0

    objectName: "transferDetail"
    title: qsTr("Transfer details")
    closeObjectName: "transferDetailClose"
    minWidth: 420
    preferredWidth: 660
    minHeight: 320
    preferredHeight: 560

    function formatRate(bps) {
        var value = Number(bps || 0)
        if (value <= 0) return "—"
        return (hasBridge ? coreBridge.formatBytes(value) : String(value)) + "/s"
    }

    function stateText() {
        var state = String(rowData.state || "")
        if (state === "seeding") {
            return waitingForPeers ? qsTr("Seeding — waiting for peers") : qsTr("Seeding")
        }
        switch (state) {
        case "active": return qsTr("Downloading")
        case "downloading": return qsTr("Downloading")
        case "queued": return qsTr("Queued")
        case "paused": return qsTr("Paused")
        case "ready": return qsTr("Cached on Debrid")
        case "completed": return qsTr("Completed")
        case "partial": return qsTr("Partial")
        case "failed": return qsTr("Failed")
        case "canceled": return qsTr("Canceled")
        default: return state.length > 0 ? state : qsTr("Unknown")
        }
    }

    function ratesText() {
        return qsTr("↓ %1 · ↑ %2")
            .arg(formatRate(rowData.download_bps))
            .arg(formatRate(rowData.upload_bps))
    }

    function peersText() {
        return qsTr("%1 peers · %2 seeders")
            .arg(Number(rowData.peers || 0))
            .arg(Number(rowData.seeders || 0))
    }

    function sourcesText() {
        var labels = rowData.source_labels
        if (labels && labels.length > 0) return labels.join(" · ")
        if (String(rowData.source_label || "").length > 0) return String(rowData.source_label)
        return qsTr("Not reported")
    }

    function availabilityText() {
        var label = String(rowData.availability_label || "")
        return label.length > 0 ? label : qsTr("Not reported")
    }

    function identitySource() {
        return String(rowData.identity_source || "none")
    }

    function identityText() {
        var source = identitySource()
        if (source === "none") {
            return qsTr("Not identified — this seed was not resolved on this device.")
        }
        if (source === "core_manifest") {
            return qsTr("Identified from the daemon's published metadata")
        }
        return qsTr("Identified from: %1").arg(String(rowData.identity_label || qsTr("a local source")))
    }

    function identityHint() {
        if (identitySource() === "core_manifest") {
            return qsTr("The daemon matched this seed to metadata its publisher already shared with the group; no path or URL is used")
        }
        return qsTr("The album identity comes from local client data; no hash or title is sent to the daemon or any peer")
    }

    function albumTitleText() {
        var album = String(rowData.album_title || "")
        return album.length > 0 ? album : String(rowData.title || "")
    }

    function albumUnavailableReason() {
        if (rowData.can_open_album === true) return ""
        var source = identitySource()
        if (source === "none") {
            return qsTr("No album page is available for an unidentified seed.")
        }
        if (source === "core_manifest") {
            return qsTr("The daemon can name this release, but there is no local album page for it.")
        }
        return qsTr("No local album page is available for this release.")
    }

    function pinText() {
        switch (String(rowData.pin_kind || "")) {
        case "deliberate": return qsTr("Downloaded offline (kept until you remove it)")
        case "auto_cache": return qsTr("Auto-cached (can be evicted for space)")
        case "prefetch": return qsTr("Prefetched (can be evicted for space)")
        default: return qsTr("Not pinned offline")
        }
    }

    function openFor(row) {
        sheet.rowData = row || ({})
        sheet.peers = []
        sheet.peersError = ""
        sheet.peersNotice = ""
        sheet.peersLoading = false
        sheet.open()
        refreshPeers()
    }

    function refreshPeers() {
        if (!sheet.hasBridge || !sheet.rowData) return
        if (!sheet.hasPeerIdentity) {
            sheet.peers = []
            sheet.peersLoading = false
            sheet.peersNotice = qsTr("This transfer does not report a group and info hash, so the daemon cannot list its peers.")
            return
        }
        sheet.peersLoading = true
        sheet.peersError = ""
        sheet.peersNotice = ""
        sheet.reqPeersId = coreBridge.callAsyncParams("transfers.peers", {
            group_id: String(sheet.rowData.group_id || ""),
            info_hash_v2_hex: String(sheet.rowData.info_hash_v2_hex || ""),
            limit: sheet.maxPeers
        })
        if (sheet.reqPeersId.length === 0) sheet.peersLoading = false
    }

    Connections {
        target: sheet.hasBridge ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method !== "transfers.peers" || requestId !== sheet.reqPeersId) return
            sheet.reqPeersId = ""
            sheet.peersLoading = false
            if (!ok) {
                sheet.peers = []
                if (!sheet.hasBridge || coreBridge.lastErrorCode === "unsupported") {
                    sheet.peersNotice = error || qsTr("Update PeerPolis Core to see connected peers.")
                } else {
                    sheet.peersError = error || qsTr("Could not load connected peers.")
                }
                return
            }
            var rows = data && data.peers ? data.peers : []
            if (rows.length > sheet.maxPeers) rows = rows.slice(0, sheet.maxPeers)
            sheet.peers = rows
            if (data && data.truncated === true) {
                sheet.peersNotice = qsTr("Showing %1 of %2 connected peers.")
                    .arg(rows.length).arg(Number(data.peers_total || rows.length))
            } else if (rows.length === 0) {
                sheet.peersNotice = sheet.waitingForPeers
                    ? qsTr("No peers connected yet. This device is seeding and waiting for peers.")
                    : qsTr("No connected peers right now.")
            }
        }
    }

    body: ColumnLayout {
        x: Theme.spaceMd
        width: parent.width - 2 * Theme.spaceMd
        spacing: Theme.spaceSm

        Label {
            objectName: "transferDetailTitle"
            Layout.fillWidth: true
            text: String(sheet.rowData.title || qsTr("Untitled transfer"))
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
            elide: Text.ElideRight
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            RowLayout {
                objectName: "transferDetailDirection"
                spacing: 4
                Icon {
                    name: sheet.isUpload ? "upload" : "download"
                    size: Theme.iconXs
                    color: sheet.isUpload ? Theme.accent : Theme.textSecondary
                }
                Label {
                    text: sheet.isUpload ? qsTr("Upload") : qsTr("Download")
                    color: sheet.isUpload ? Theme.accent : Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }
            }
            Label {
                objectName: "transferDetailState"
                Layout.fillWidth: true
                text: sheet.stateText()
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
            }
        }

        Label {
            objectName: "transferDetailRates"
            Layout.fillWidth: true
            text: sheet.ratesText()
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
        }

        Label {
            objectName: "transferDetailPeers"
            Layout.fillWidth: true
            text: sheet.peersText()
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
        }

        Label {
            objectName: "transferDetailAlbum"
            Layout.fillWidth: true
            visible: sheet.isUpload && sheet.identitySource() !== "none"
            text: qsTr("Album: %1").arg(sheet.albumTitleText())
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "transferDetailArtist"
            Layout.fillWidth: true
            visible: sheet.isUpload && String(sheet.rowData.artist_name || "").length > 0
            text: qsTr("Artist: %1").arg(String(sheet.rowData.artist_name || ""))
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            id: transferDetailIdentity
            objectName: "transferDetailIdentity"
            property bool hintStateBearing: true
            readonly property string stateName: sheet.identityText()
            readonly property string stateHint: sheet.identityHint()
            Layout.fillWidth: true
            visible: sheet.isUpload
            text: stateName
            color: sheet.identitySource() === "none" ? Theme.textMuted : Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            HoverToolTip {
                text: transferDetailIdentity.stateHint
                tooltipEnabled: transferDetailIdentity.visible
            }
            Accessible.role: Accessible.StaticText
            Accessible.name: transferDetailIdentity.stateName
            Accessible.description: transferDetailIdentity.stateHint
        }

        Label {
            id: transferDetailAlbumUnavailable
            objectName: "transferDetailAlbumUnavailable"
            property bool hintStateBearing: true
            readonly property string stateName: sheet.albumUnavailableReason()
            readonly property string stateHint: qsTr("This release has no local album page to open")
            Layout.fillWidth: true
            visible: sheet.isUpload && stateName.length > 0
            text: stateName
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            HoverToolTip {
                text: transferDetailAlbumUnavailable.stateHint
                tooltipEnabled: transferDetailAlbumUnavailable.visible
            }
            Accessible.role: Accessible.StaticText
            Accessible.name: transferDetailAlbumUnavailable.stateName
            Accessible.description: transferDetailAlbumUnavailable.stateHint
        }

        Button {
            objectName: "transferDetailOpenAlbum"
            visible: sheet.isUpload && sheet.rowData.can_open_album === true
            text: qsTr("Open Album")
            Accessible.name: qsTr("Open the album page for this transfer")
            Accessible.description: qsTr("Opens the album identified for this transfer; nothing is shared or changed")
            HoverToolTip { text: qsTr("Open the album page identified for this transfer") }
            onClicked: sheet.openAlbumRequested(String(sheet.rowData.album_mbid || ""))
        }

        Label {
            objectName: "transferDetailSources"
            Layout.fillWidth: true
            text: qsTr("Sources: %1").arg(sheet.sourcesText())
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "transferDetailAvailability"
            Layout.fillWidth: true
            text: qsTr("Availability: %1").arg(sheet.availabilityText())
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "transferDetailPin"
            Layout.fillWidth: true
            text: qsTr("Pin: %1").arg(sheet.pinText())
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            id: transferDetailSeedingWait
            objectName: "transferDetailSeedingWait"
            property bool hintStateBearing: true
            readonly property string stateName: qsTr("Seeding — waiting for peers")
            readonly property string stateHint: qsTr("This swarm is advertised and this device is ready to upload, but no peer is connected yet")
            Layout.fillWidth: true
            visible: sheet.waitingForPeers
            text: stateName
            color: Theme.accent
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            HoverToolTip {
                text: transferDetailSeedingWait.stateHint
                tooltipEnabled: transferDetailSeedingWait.visible
            }
            Accessible.role: Accessible.StaticText
            Accessible.name: transferDetailSeedingWait.stateName
            Accessible.description: transferDetailSeedingWait.stateHint
        }

        Label {
            id: transferDetailNotice
            objectName: "transferDetailNotice"
            property bool hintStateBearing: true
            readonly property string stateName: sheet.peersError.length > 0
                ? sheet.peersError
                : (sheet.peersNotice.length > 0 ? sheet.peersNotice : qsTr("Connected peers"))
            readonly property string stateHint: sheet.peersError.length > 0
                ? qsTr("Peer detail could not be loaded from the daemon")
                : qsTr("Peer detail state for this transfer")
            Layout.fillWidth: true
            visible: sheet.peersError.length > 0 || sheet.peersNotice.length > 0
            text: stateName
            color: sheet.peersError.length > 0 ? Theme.statusWarning : Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            HoverToolTip {
                text: transferDetailNotice.stateHint
                tooltipEnabled: transferDetailNotice.visible
            }
            Accessible.role: Accessible.StaticText
            Accessible.name: transferDetailNotice.stateName
            Accessible.description: transferDetailNotice.stateHint
        }

        RowLayout {
            Layout.fillWidth: true
            Label {
                Layout.fillWidth: true
                text: qsTr("Connected peers %1").arg(sheet.peers.length)
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
            }
            Button {
                objectName: "transferDetailRefresh"
                text: sheet.peersLoading ? qsTr("Loading…") : qsTr("Refresh peers")
                enabled: !sheet.peersLoading && sheet.hasPeerIdentity
                Accessible.name: qsTr("Refresh connected peers")
                Accessible.description: qsTr("Asks the daemon again for this swarm's connected peers")
                HoverToolTip { text: qsTr("Ask the daemon again for this swarm's connected peers") }
                onClicked: sheet.refreshPeers()
            }
        }

        Label {
            objectName: "transferPeerHeader"
            Layout.fillWidth: true
            text: qsTr("Peer · client · progress · ↓/↑ rate · flags")
            color: Theme.textMuted
            font.pixelSize: 9
            elide: Text.ElideRight
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentWidth: availableWidth
            ColumnLayout {
                width: parent.width
                spacing: 2
                Repeater {
                    model: sheet.peers
                    delegate: TransferPeerRow {
                        required property var modelData
                        required property int index
                        objectName: "transferPeerRow_" + String(index)
                        Layout.fillWidth: true
                        peer: modelData
                        rowNumber: index
                    }
                }
            }
        }
    }
}
