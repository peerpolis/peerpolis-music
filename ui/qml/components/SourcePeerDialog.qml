import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 26: ask a manually configured source peer for one known Tier-4
// file. The dialog only collects a peer ID + optional public multiaddr and the
// candidate identity; all validation, consent rules and RPCs stay in Go.
OverlayPanel {
    id: root
    objectName: "sourcePeerDialog"

    property var candidate: null
    property var track: null
    property var peers: []

    property string oneShotPeerId: ""
    property string oneShotMultiaddr: ""
    property int selectedPeerIndex: 0
    property string statusMessage: ""
    // Optional user-chosen .torrent for a metadata-dead torrent. Only the path is
    // handled here; the Go core reads the bytes and the daemon verifies the hash.
    property string metainfoPath: ""

    readonly property var peerList: peers ? peers : []
    readonly property bool hasTarget: !!(candidate && candidate.info_hash)

    signal askRequested(var payload)

    title: qsTr("Ask a Source Peer")
    minWidth: 360
    preferredWidth: 560
    minHeight: 460
    preferredHeight: 620
    closeObjectName: "sourcePeerDialogClose"
    initialFocusItem: peerCombo.visible ? peerCombo : peerIdField

    function openFor(candidateData, trackData, peerListData) {
        root.candidate = candidateData || null
        root.track = trackData || null
        root.peers = peerListData || []
        root.oneShotPeerId = ""
        root.oneShotMultiaddr = ""
        root.selectedPeerIndex = root.peers.length > 0 ? 0 : -1
        root.statusMessage = ""
        root.metainfoPath = ""
        root.open()
    }

    function selectedPeerValue() {
        if (oneShotPeerId.trim().length > 0) {
            return { peerId: oneShotPeerId.trim(), multiaddr: oneShotMultiaddr.trim() }
        }
        if (selectedPeerIndex >= 0 && selectedPeerIndex < peerList.length) {
            var peer = peerList[selectedPeerIndex]
            return {
                peerId: peer && peer.peer_id ? String(peer.peer_id) : "",
                multiaddr: peer && peer.multiaddr ? String(peer.multiaddr) : ""
            }
        }
        return { peerId: "", multiaddr: "" }
    }

    function submit() {
        if (!hasTarget) {
            statusMessage = qsTr("Choose a source first.")
            return
        }
        var chosen = selectedPeerValue()
        if (chosen.peerId.length === 0) {
            statusMessage = qsTr("Choose a source peer or enter a peer ID.")
            return
        }
        var infoHash = candidate.info_hash ? String(candidate.info_hash) : ""
        if (infoHash.length !== 40) {
            statusMessage = qsTr("Source requests need a v1 info hash.")
            return
        }
        var fileIndex = candidate.file_index !== undefined && candidate.file_index !== null
            ? Number(candidate.file_index) : -1
        if (fileIndex < 0) {
            statusMessage = qsTr("This source has no file index to request.")
            return
        }
        var payload = {
            peer_id: chosen.peerId,
            multiaddr: chosen.multiaddr,
            info_hash: infoHash,
            file_index: fileIndex,
            expected_size: candidate.size_bytes ? Number(candidate.size_bytes) : 0,
            candidate: candidate,
            track: root.track ? root.track : ({}),
            metainfo_path: root.metainfoPath
        }
        root.askRequested(payload)
        root.close()
    }

    body: ColumnLayout {
        anchors.fill: parent
        spacing: 0

        ScrollView {
            id: sourcePeerScroll
            objectName: "sourcePeerDialogBody"
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentWidth: availableWidth
            ScrollBar.vertical.policy: ScrollBar.AsNeeded

            ColumnLayout {
                width: sourcePeerScroll.availableWidth
                spacing: Theme.spaceSm

        Label {
            objectName: "sourcePeerDialogSummary"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            text: {
                if (!root.candidate) return qsTr("No source selected.")
                var title = root.track && root.track.title ? String(root.track.title) : (root.candidate.release_title || qsTr("this file"))
                var size = root.candidate.size_bytes ? coreBridge.formatBytes(Number(root.candidate.size_bytes)) : qsTr("unknown size")
                return qsTr("%1 • file %2 • %3").arg(title).arg(Number(root.candidate.file_index || 0)).arg(size)
            }
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
        }

        ComboBox {
            id: peerCombo
            objectName: "sourcePeerDialogPeerCombo"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.peerList.length > 0
            model: {
                var labels = []
                for (var i = 0; i < root.peerList.length; i++) {
                    var peer = root.peerList[i]
                    labels.push(peer && peer.label && String(peer.label).length > 0
                        ? String(peer.label)
                        : (peer && peer.peer_id ? String(peer.peer_id) : qsTr("Source peer")))
                }
                return labels
            }
            currentIndex: root.selectedPeerIndex
            Accessible.name: qsTr("Configured source peer")
            Accessible.description: qsTr("Selects a configured source peer to receive the request.")
            onActivated: function(index) { root.selectedPeerIndex = index }
        }

        Label {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            text: root.peerList.length > 0
                ? qsTr("Or enter a one-shot peer (not saved):")
                : qsTr("No saved source peers. Enter a peer ID:")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        TextField {
            id: peerIdField
            objectName: "sourcePeerDialogPeerIdField"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            placeholderText: qsTr("Peer ID (base58btc)")
            text: root.oneShotPeerId
            onTextEdited: root.oneShotPeerId = text
            color: Theme.textPrimary
            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            Accessible.name: qsTr("One-shot source peer ID")
        }

        TextField {
            objectName: "sourcePeerDialogMultiaddrField"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            placeholderText: qsTr("Multiaddr (optional, public)")
            text: root.oneShotMultiaddr
            onTextEdited: root.oneShotMultiaddr = text
            color: Theme.textPrimary
            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            Accessible.name: qsTr("One-shot source peer multiaddr")
        }

        ColumnLayout {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            spacing: 2
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    objectName: "sourcePeerDialogMetainfoLabel"
                    text: root.metainfoPath.length > 0
                        ? qsTr("Torrent metadata: %1").arg(root.metainfoPath)
                        : qsTr("Torrent metadata (.torrent, optional)")
                    color: root.metainfoPath.length > 0 ? Theme.textPrimary : Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideMiddle
                    textFormat: Text.PlainText
                }
                Button {
                    objectName: "sourcePeerDialogMetainfoBrowse"
                    text: qsTr("Choose…")
                    Accessible.name: qsTr("Choose a torrent metadata file")
                    onClicked: sourceMetainfoDialog.open()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                }
                Button {
                    objectName: "sourcePeerDialogMetainfoClear"
                    text: qsTr("Clear")
                    visible: root.metainfoPath.length > 0
                    Accessible.name: qsTr("Clear the chosen torrent metadata file")
                    Accessible.description: qsTr("Removes the chosen .torrent path from this request; the file on disk is kept.")
                    onClicked: root.metainfoPath = ""
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    HoverToolTip { text: qsTr("Clear the chosen torrent metadata file") }
                }
            }
            Label {
                Layout.fillWidth: true
                text: qsTr("Metadata-dead torrents need a .torrent file: choose one here and the source peer can verify and seed it. The file is read locally (max 2 MiB) and its bytes are sent to peerpolisd; the path is never shared.")
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }
            Label {
                objectName: "sourcePeerDialogMetainfoFallback"
                Layout.fillWidth: true
                text: qsTr("No .torrent selected? The client tries your local metadata folder and cache, then — if indexer lookups are enabled in Addons — your configured Torznab indexers. If nothing is found, the request is sent hash-only and may still be declined with METAINFO_UNAVAILABLE.")
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }
        }

        Label {
            objectName: "sourcePeerDialogNotice"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            text: qsTr("The source peer will see your account ID, peer ID, IP address and this torrent hash. They may spend their own Debrid quota for your request. The public swarm will also see both peers' IP addresses.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "sourcePeerDialogStatus"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.statusMessage.length > 0
            text: root.statusMessage
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
        }

                }
            }

        RowLayout {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            Layout.topMargin: Theme.spaceSm
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Item { Layout.fillWidth: true }
            Button {
                objectName: "sourcePeerDialogCancel"
                text: qsTr("Cancel")
                Accessible.name: qsTr("Cancel source request")
                onClicked: root.close()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }
            Button {
                objectName: "sourcePeerDialogAsk"
                text: qsTr("Ask this peer")
                Accessible.name: qsTr("Submit the source request")
                Accessible.description: qsTr("Sends a hash-only fill request; the peer sees your account, peer ID, IP address and torrent hash.")
                onClicked: root.submit()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 14; rightPadding: 14 }
                HoverToolTip { text: qsTr("Send a hash-only request to this source peer") }
            }
        }
    }

    FileDialog {
        id: sourceMetainfoDialog
        title: qsTr("Choose torrent metadata")
        nameFilters: [qsTr("Torrent metadata (*.torrent)"), qsTr("All files (*)")]
        onAccepted: {
            var local = coreBridge.toLocalPath(selectedFile)
            if (local.length > 0) root.metainfoPath = local
        }
    }
}
