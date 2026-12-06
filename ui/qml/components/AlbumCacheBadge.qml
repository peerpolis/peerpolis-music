import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Album auto-cache badge (UI Milestone 22, plan §4.4/§6.3/§7.5).
//
// Read-only pill for the background album auto-cache job (`cache.album.*`). It is
// NOT an offline pin and NOT the resolve-only warmup: the wording follows the
// Settings copy — "fills peerpolisd's stream cache ... can be evicted". Only a
// queued/running/error job is surfaced; `done`/`canceled`/no job hide the badge.
// AlbumView and the Choose Source dialog host the same component, so the copy
// cannot diverge between surfaces.
Rectangle {
    id: root
    objectName: "albumCacheBadge"
    property bool hintStateBearing: true

    // "" | queued | running | done | error | canceled
    property string state: ""
    property var completedTracks: 0
    property var totalTracks: 0
    property string origin: ""

    readonly property string normalizedState: (state === undefined || state === null)
        ? "" : String(state)

    function countOr(value) {
        var n = Number(value)
        return isFinite(n) && n > 0 ? Math.floor(n) : 0
    }

    readonly property int completed: countOr(completedTracks)
    readonly property int total: countOr(totalTracks)

    readonly property string label: {
        switch (normalizedState) {
        case "queued":
            return qsTr("Album caching queued")
        case "running":
            return total > 0 ? qsTr("Caching album in background • %1/%2").arg(completed).arg(total)
                             : qsTr("Caching album in background")
        case "error":
            return qsTr("Background caching failed")
        default:
            return ""
        }
    }

    readonly property bool badgeVisible: label.length > 0
    readonly property color badgeColor: normalizedState === "error" ? Theme.statusWarning : Theme.accent
    readonly property string tooltipText: qsTr("Fills the stream cache; not an offline download.")
    readonly property string stateName: label
    readonly property string stateHint: {
        switch (normalizedState) {
        case "queued":
            return qsTr("Waiting for the running cache job to finish; fills the stream cache, not an offline download")
        case "running":
            return qsTr("Caching tracks for faster playback, not for offline use; it ends when every track finishes")
        case "error":
            return qsTr("The cache job stopped with an error; it retries when album caching is started again")
        default:
            return ""
        }
    }
    readonly property string accessibleName: stateName

    visible: badgeVisible
    implicitHeight: 22
    implicitWidth: root.badgeVisible ? (labelText.implicitWidth + 18) : 0
    radius: Theme.radiusPill
    color: Theme.tintColor(root.badgeColor, normalizedState === "error" ? 0.16 : 0.14)
    border.color: Theme.tintColor(root.badgeColor, 0.35)
    border.width: 1

    Label {
        id: labelText
        anchors.centerIn: parent
        text: root.label
        color: root.normalizedState === "error" ? Theme.textMuted : Theme.textSecondary
        font.pixelSize: Theme.fontXs
        elide: Text.ElideRight
        maximumLineCount: 1
    }

    HoverToolTip {
        objectName: "albumCacheBadgeTooltip"
        text: root.stateHint
        tooltipEnabled: root.visible
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: root.stateName
    Accessible.description: root.stateHint
}
