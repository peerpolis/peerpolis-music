import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Rectangle {
    id: badge

    property string visibilityMode: ""
    property int seeders: -1
    property bool compact: false

    readonly property string normalizedLabel: Theme.visibilityLabel(visibilityMode)
    readonly property color badgeColor: Theme.visibilityColor(visibilityMode)
    readonly property string displayText: {
        if (normalizedLabel.length === 0) {
            return ""
        }
        var label = normalizedLabel
        if (compact) {
            if (label === "HYBRID_RECIPROCAL") label = "HYBRID"
            else if (label === "PUBLIC_OPEN") label = "PUBLIC"
        }
        if (seeders >= 0) {
            return label + " • " + seeders + (seeders === 1 ? " seed" : " seeds")
        }
        return label
    }

    visible: normalizedLabel.length > 0
    implicitHeight: 22
    implicitWidth: badgeRow.implicitWidth + 14
    radius: Theme.radiusPill
    color: Theme.tintColor(badgeColor, 0.22)
    border.color: badgeColor
    border.width: 1

    RowLayout {
        id: badgeRow
        anchors.centerIn: parent
        spacing: 5

        Rectangle {
            width: 6
            height: 6
            radius: 3
            color: badge.badgeColor
        }

        Label {
            text: badge.displayText
            color: Theme.textPrimary
            font.pixelSize: 10
            font.bold: true
        }
    }

    HoverToolTip {
        text: {
            switch (badge.normalizedLabel) {
            case "ISOLATED":
                return qsTr("Private isolated group swarm (zero public DHT/tracker announcements)")
            case "HYBRID_RECIPROCAL":
                return qsTr("Private group control plane with reciprocal public BitTorrent swarm")
            case "PUBLIC_OPEN":
                return qsTr("Open PeerPolis public swarm with reciprocal seeding")
            default:
                return ""
            }
        }
        delay: 400
        tooltipEnabled: badge.normalizedLabel.length > 0
    }
}
