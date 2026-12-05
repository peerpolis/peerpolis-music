import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// One managed-tracker row (UI Milestone 14, plan §6.3).
//
// Presentation only: it renders a `trackers.list` record and emits intent
// signals. It never normalizes, classifies, dedupes or persists tracker data.
// Private and local rows expose no enable switch and no copy action; their
// tooltips explain why.
Rectangle {
    id: row

    property var record: ({})
    property bool busy: false

    signal toggleRequested(string id, bool enabled)
    signal removeRequested(string id)
    signal copyRequested(string id)

    // qmllint disable unqualified
    readonly property bool isPrivate: !!(record && record.private)
    readonly property bool isLocal: !!(record && record.local)
    readonly property bool enableable: !isPrivate && !isLocal
    readonly property bool copyable: enableable && !!(record && record.url)
    readonly property string trackerId: record && record.id ? String(record.id) : ""
    readonly property string originLabel: {
        var origin = record && record.origin ? String(record.origin) : ""
        if (origin === "manual") return qsTr("MANUAL")
        if (origin === "magnet") return qsTr("MAGNET")
        if (origin === "metainfo") return qsTr("TORRENT")
        if (origin === "inspect") return qsTr("INSPECT")
        if (origin === "import") return qsTr("IMPORTED")
        return qsTr("TRACKER")
    }
    readonly property color originColor: {
        var origin = record && record.origin ? String(record.origin) : ""
        if (origin === "manual" || origin === "import") return Theme.accent
        if (origin === "magnet" || origin === "metainfo" || origin === "inspect") return Theme.tierExternal
        return Theme.textMuted
    }
    readonly property bool discovered: !!(record && record.discovered)
    readonly property string displayUrl: record && record.display_url ? String(record.display_url) : ""
    readonly property string hostText: record && record.host ? String(record.host) : ""
    readonly property int seenCount: record && record.seen_count !== undefined ? Number(record.seen_count) : 0
    readonly property string lastSeenText: {
        if (!(record && record.last_seen_at_unix !== undefined)) return ""
        var ts = Number(record.last_seen_at_unix)
        if (ts <= 0) return ""
        if (typeof coreBridge !== "undefined" && coreBridge !== null) return coreBridge.formatUnixTimestamp(ts)
        return String(ts)
    }
    readonly property string boundPrefix: {
        if (!(record && record.bound_infohash)) return ""
        var infohash = String(record.bound_infohash)
        return infohash.length > 8 ? infohash.substring(0, 8) : infohash
    }
    readonly property string subline: {
        var parts = []
        if (hostText.length > 0) parts.push(hostText)
        parts.push(qsTr("seen %1×").arg(seenCount))
        if (lastSeenText.length > 0) parts.push(qsTr("last seen %1").arg(lastSeenText))
        if (isPrivate && boundPrefix.length > 0) parts.push(qsTr("bound to %1…").arg(boundPrefix))
        return parts.join(" • ")
    }
    readonly property string lockedLabel: isPrivate ? qsTr("Private only") : qsTr("Local only")
    readonly property string lockedTooltip: isPrivate
        ? qsTr("Private trackers are never injected into other torrents or copied.")
        : qsTr("Local-network tracker addresses cannot be enabled in the managed list.")
    readonly property string trackerLabel: hostText.length > 0 ? hostText : displayUrl
    readonly property string accessibleName: {
        var parts = [qsTr("Tracker %1").arg(trackerLabel)]
        if (isPrivate) parts.push(qsTr("private"))
        else if (isLocal) parts.push(qsTr("local network"))
        parts.push((record && record.enabled) ? qsTr("enabled") : qsTr("disabled"))
        return parts.join(", ")
    }
    // qmllint enable unqualified

    objectName: "trackerRow"
    Accessible.role: Accessible.ListItem
    Accessible.name: row.accessibleName
    implicitHeight: rowLayout.implicitHeight + Theme.spaceSm * 2
    radius: Theme.radiusSm
    color: (record && record.enabled) ? Theme.tintColor(Theme.accent, 0.10) : Theme.bgSurface
    border.color: (record && record.enabled) ? Theme.tintColor(Theme.accent, 0.45) : Theme.borderSubtle
    border.width: 1

    // Compact badge chip used for origin / learned / privacy / host scope.
    component TrackerBadge: Rectangle {
        id: badge
        property string label: ""
        property color tone: Theme.textMuted
        implicitWidth: badgeLabel.implicitWidth + 12
        implicitHeight: 18
        radius: Theme.radiusPill
        color: Qt.rgba(badge.tone.r, badge.tone.g, badge.tone.b, 0.18)
        border.color: badge.tone
        border.width: 1
        Label {
            id: badgeLabel
            anchors.centerIn: parent
            text: badge.label
            color: badge.tone
            font.pixelSize: 9
            font.bold: true
        }
    }

    RowLayout {
        id: rowLayout
        anchors.fill: parent
        anchors.margins: Theme.spaceSm
        spacing: Theme.spaceSm

        ColumnLayout {
            Layout.fillWidth: true
            spacing: 2

            RowLayout {
                Layout.fillWidth: true
                spacing: 4

                TrackerBadge {
                    objectName: "trackerRowOriginBadge"
                    label: row.originLabel
                    tone: row.originColor
                }

                TrackerBadge {
                    objectName: "trackerRowLearnedBadge"
                    visible: row.discovered
                    label: qsTr("LEARNED")
                    tone: Theme.accent
                }

                TrackerBadge {
                    objectName: "trackerRowPrivateBadge"
                    visible: row.isPrivate
                    label: qsTr("PRIVATE")
                    tone: Theme.tierPrivateGroup
                }

                TrackerBadge {
                    objectName: "trackerRowLocalBadge"
                    visible: row.isLocal
                    label: qsTr("LOCAL")
                    tone: Theme.statusWarning
                }

                Item { Layout.fillWidth: true }
            }

            Label {
                objectName: "trackerRowUrl"
                Layout.fillWidth: true
                text: row.displayUrl
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.family: "monospace"
                elide: Text.ElideMiddle
            }

            Label {
                objectName: "trackerRowSubline"
                Layout.fillWidth: true
                text: row.subline
                color: Theme.textMuted
                font.pixelSize: 10
                elide: Text.ElideRight
            }

            Label {
                objectName: "trackerRowPrivateNote"
                visible: row.isPrivate
                Layout.fillWidth: true
                text: qsTr("Private trackers are stored only as a hash and a redacted host, bound to the torrent they came from.")
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
                maximumLineCount: 2
                elide: Text.ElideRight
            }
        }

        Label {
            objectName: "trackerRowLockedLabel"
            visible: !row.enableable
            Layout.alignment: Qt.AlignVCenter
            text: row.lockedLabel
            color: Theme.textMuted
            font.pixelSize: 10
            HoverToolTip {
                objectName: "trackerRowLockedTooltip"
                text: row.lockedTooltip
            }
        }

        Item {
            Layout.preferredWidth: enableSwitch.visible ? enableSwitch.implicitWidth : 0
            Layout.preferredHeight: 40
            Layout.alignment: Qt.AlignVCenter

            Switch {
                id: enableSwitch
                objectName: "trackerRowSwitch"
                Accessible.name: (row.record && row.record.enabled)
                    ? qsTr("Disable tracker %1").arg(row.trackerLabel)
                    : qsTr("Enable tracker %1").arg(row.trackerLabel)
                anchors.centerIn: parent
                visible: row.enableable
                enabled: !row.busy
                checked: !!(row.record && row.record.enabled)
                onToggled: row.toggleRequested(row.trackerId, checked)
            }

            HoverToolTip {
                objectName: "trackerRowSwitchTooltip"
                text: qsTr("Enable this tracker for external public streams.")
            }
        }

        Button {
            id: copyButton
            objectName: "trackerRowCopy"
            Accessible.name: qsTr("Copy tracker URL")
            visible: row.copyable
            enabled: !row.busy
            implicitHeight: 26
            text: qsTr("Copy")
            onClicked: row.copyRequested(row.trackerId)
            background: Rectangle {
                radius: Theme.radiusSm
                color: copyButton.hovered ? Theme.bgHover : Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Label {
                text: copyButton.text
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
                leftPadding: Theme.spaceSm
                rightPadding: Theme.spaceSm
            }
            HoverToolTip {
                objectName: "trackerRowCopyTooltip"
                text: qsTr("Copy tracker URL")
            }
        }

        Button {
            id: removeButton
            objectName: "trackerRowRemove"
            Accessible.name: qsTr("Remove tracker %1").arg(row.trackerLabel)
            Accessible.description: qsTr("Remove this tracker from the managed list")
            enabled: !row.busy
            implicitHeight: 26
            text: qsTr("Remove")
            onClicked: row.removeRequested(row.trackerId)
            background: Rectangle {
                radius: Theme.radiusSm
                color: removeButton.hovered ? Theme.bgHover : Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1
            }
            contentItem: Label {
                text: removeButton.text
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
                leftPadding: Theme.spaceSm
                rightPadding: Theme.spaceSm
            }
            HoverToolTip {
                objectName: "trackerRowRemoveTooltip"
                text: qsTr("Remove this tracker from the managed list")
            }
        }
    }
}
