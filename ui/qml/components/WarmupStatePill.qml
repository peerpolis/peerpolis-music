import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Compact album-source readiness indicator. Resolve-only means "ready" is a
// playable URL and "partial" only has candidates that will open on Play.
Rectangle {
    id: pill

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

    objectName: "warmupStatePill"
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
        text: qsTr("Album sources are checked, not downloaded")
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: pill.label
    Accessible.description: qsTr("Resolve-only: no files are saved for offline use.")
}
