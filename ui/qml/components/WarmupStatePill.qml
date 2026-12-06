import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Compact album-source readiness indicator. Resolve-only means "ready" is a
// playable URL and "partial" only has candidates that will open on Play.
Rectangle {
    id: pill
    objectName: "warmupStatePill"
    property bool hintStateBearing: true

    property var warmup: ({})
    readonly property string warmupState: warmup && warmup.state ? String(warmup.state) : "idle"
    readonly property int ready: warmup && warmup.ready_tracks !== undefined ? Number(warmup.ready_tracks) : 0
    readonly property int resolved: warmup && warmup.resolved_tracks !== undefined ? Number(warmup.resolved_tracks) : 0
    readonly property int target: warmup && warmup.target_tracks !== undefined ? Number(warmup.target_tracks) : 0
    readonly property bool visibleState: (warmupState === "warming" && target > 0) || warmupState === "ready" || warmupState === "partial" || warmupState === "failed"

    readonly property string label: {
        switch (warmupState) {
        case "warming":
            return target > 0 ? qsTr("Checking album sources… %1/%2").arg(resolved).arg(target)
                              : qsTr("Checking album sources…")
        case "ready":
            return qsTr("Album sources ready")
        case "partial":
            return qsTr("%1/%2 tracks covered").arg(resolved).arg(target)
        case "failed":
            return qsTr("Album source check unavailable")
        default:
            return ""
        }
    }

    readonly property string stateName: label
    readonly property string stateHint: {
        switch (warmupState) {
        case "warming":
            return qsTr("Checking which album tracks already have a playable source; nothing is downloaded or saved")
        case "ready":
            return qsTr("Every album track has a playable source; resolve-only, so no files are saved for offline use")
        case "partial":
            return qsTr("Some album tracks have no playable source yet; Play resolves each one on demand")
        case "failed":
            return qsTr("The album source check could not run; it repeats when the daemon reports album readiness again")
        default:
            return ""
        }
    }

    visible: visibleState && label.length > 0
    implicitHeight: 22
    implicitWidth: labelText.implicitWidth + 18
    radius: Theme.radiusPill
    color: warmupState === "failed" ? Theme.tintColor(Theme.statusWarning, 0.16) : Theme.tintColor(Theme.accent, 0.14)
    border.color: warmupState === "failed" ? Theme.tintColor(Theme.statusWarning, 0.35) : Theme.tintColor(Theme.accent, 0.35)
    border.width: 1

    Label {
        id: labelText
        anchors.centerIn: parent
        text: pill.label
        color: pill.warmupState === "failed" ? Theme.textMuted : Theme.textSecondary
        font.pixelSize: Theme.fontXs
        elide: Text.ElideRight
        maximumLineCount: 1
    }

    HoverToolTip {
        text: pill.stateHint
        tooltipEnabled: pill.visible
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: pill.stateName
    Accessible.description: pill.stateHint
}
