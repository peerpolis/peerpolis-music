import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 61: one connected peer of a swarm, as reported by Core M32
// (sanitized address, client, progress, per-direction rates, seeder/relay flags).
// The component only renders a row; sorting, caps and redaction live in Go.
Rectangle {
    id: peerRow

    property var peer: ({})
    property int rowNumber: 0

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property int progressPermille: Number(peer.progress_permille || 0)
    readonly property string progressText: (progressPermille / 10).toFixed(1) + "%"
    readonly property string flagsText: {
        var flags = []
        if (peer.seeder === true) flags.push(qsTr("Seeder"))
        if (peer.relayed === true) flags.push(qsTr("Relay"))
        if (peer.encrypted === true) flags.push(qsTr("Encrypted"))
        return flags.join(" · ")
    }

    function rateText(bps) {
        var value = Number(bps || 0)
        if (value <= 0) return "—"
        return (hasBridge ? coreBridge.formatBytes(value) : String(value)) + "/s"
    }

    implicitHeight: peerCol.implicitHeight + 8
    radius: Theme.radiusSm
    color: rowNumber % 2 === 0 ? Theme.bgSurface : Theme.bgSurface
    border.color: Theme.borderSubtle
    border.width: 1

    Accessible.role: Accessible.ListItem
    Accessible.name: qsTr("Peer %1, %2, %3 progress")
        .arg(String(peer.addr || qsTr("unknown address")))
        .arg(String(peer.client || qsTr("unknown client")))
        .arg(progressText)

    ColumnLayout {
        id: peerCol
        anchors.fill: parent
        anchors.margins: 4
        spacing: 1

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Label {
                Layout.fillWidth: true
                text: String(peer.addr || qsTr("unknown address"))
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                elide: Text.ElideMiddle
            }
            Label {
                objectName: "transferPeerClient_" + peerRow.rowNumber
                text: String(peer.client || "")
                color: Theme.textSecondary
                font.pixelSize: 9
                elide: Text.ElideRight
            }
            Label {
                objectName: "transferPeerProgress_" + peerRow.rowNumber
                text: peerRow.progressText
                color: Theme.textSecondary
                font.pixelSize: 9
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            RowLayout {
                objectName: "transferPeerDownRate_" + peerRow.rowNumber
                spacing: 2
                Icon {
                    name: "arrow_downward"
                    size: Theme.iconXs
                    color: Theme.textSecondary
                }
                Label {
                    text: peerRow.rateText(peer.download_bps)
                    color: Theme.textSecondary
                    font.pixelSize: 9
                }
            }
            RowLayout {
                objectName: "transferPeerUpRate_" + peerRow.rowNumber
                spacing: 2
                Icon {
                    name: "arrow_upward"
                    size: Theme.iconXs
                    color: Theme.textSecondary
                }
                Label {
                    text: peerRow.rateText(peer.upload_bps)
                    color: Theme.textSecondary
                    font.pixelSize: 9
                }
            }
            Label {
                Layout.fillWidth: true
                objectName: "transferPeerFlags_" + peerRow.rowNumber
                text: peerRow.flagsText
                color: Theme.textMuted
                font.pixelSize: 9
                elide: Text.ElideRight
            }
        }
    }
}
