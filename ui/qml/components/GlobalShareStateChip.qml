import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Presentation-only chip + canonical body copy for one global-share group state
// (UI Milestone 11 §8.7). It contains no JSON parsing and no state machine: the
// daemon's state string and exclusion reason are only mapped to the locked copy.
// PENDING is deliberately never rendered as progress toward success.
ColumnLayout {
    id: stateChip
    objectName: "globalShareStateChipRoot"
    property bool hintStateBearing: true

    Layout.fillWidth: true
    spacing: 2

    // Named `globalShareState` instead of `state` because QQuickItem already owns
    // a `state` property (QML state machine); overriding it emits a lint warning.
    property string globalShareState: ""
    property string exclusionReason: ""
    property string lastError: ""
    property string warning: ""
    property int pendingCount: 0

    readonly property bool pending: globalShareState === "PENDING"
    readonly property bool active: globalShareState === "ACTIVE"
    readonly property bool excluded: globalShareState === "EXCLUDED"
    readonly property bool errorState: globalShareState === "ERROR"
    readonly property bool unspecified: !pending && !active && !excluded && !errorState

    readonly property string chipText: {
        if (pending) return qsTr("Indexing…")
        if (active) return qsTr("Active")
        if (excluded) return qsTr("Excluded")
        if (errorState) return qsTr("Error")
        return qsTr("Unknown")
    }

    readonly property color chipColor: {
        if (pending) return Theme.statusWarning
        if (active) return Theme.accent
        if (errorState) return Theme.statusError
        return Theme.textMuted
    }

    function exclusionReasonText(reason) {
        switch (reason) {
        case "NONE": return qsTr("No exclusion.")
        case "TIER_SELF": return qsTr("Personal (Tier 0) groups never receive global folders. This is permanent.")
        case "TIER_PUBLIC_NOT_OPTED_IN": return qsTr("Public groups are off by default. Switch this group to Forced on to share the folder here.")
        case "DISABLED_BY_OVERRIDE": return qsTr("Disabled for this group by your override. Choose Inherited to return to the default.")
        case "SHADOWED_BY_EXPLICIT_MOUNT": return qsTr("An explicit share mount already covers this path in this group. Remove that mount to let the global folder apply.")
        case "POLICY_VIOLATION": return qsTr("The group contract does not allow this folder's visibility. Check the group's swarm visibility and public bridge setting.")
        case "NOT_A_MEMBER": return qsTr("You are not (or no longer) a member of this group.")
        case "PROTECTED_PATH": return qsTr("This path is protected by the daemon (for example the data or configuration directory) and cannot be shared.")
        default: return qsTr("Unknown exclusion reason from peerpolisd. Refresh; if it persists, check the daemon version.")
        }
    }

    readonly property string bodyText: {
        if (pending) {
            return qsTr("The daemon is indexing this folder for the group. This is not success yet; it refreshes automatically.")
        }
        if (active) {
            return qsTr("Indexed and published. Group members can find and seed this folder.")
        }
        if (errorState) {
            const retry = qsTr("The daemon retries automatically. Toggle the override or re-add the folder if it persists.")
            return lastError.length > 0 ? lastError + " " + retry : retry
        }
        if (excluded) {
            return exclusionReasonText(exclusionReason)
        }
        return qsTr("Unknown state from peerpolisd. Refresh; if it persists, check the daemon version.")
    }

    readonly property string stateName: chipText
    readonly property string stateHint: {
        var text = ""
        if (pending) {
            text = qsTr("The daemon is indexing this folder for the group; this is not success yet and it refreshes automatically")
        } else if (active) {
            text = qsTr("Indexed and published, so group members can find and seed this folder")
        } else if (errorState) {
            text = qsTr("The daemon retries automatically; toggle the override or re-add the folder if it persists")
        } else if (excluded) {
            text = exclusionReasonText(exclusionReason)
        } else {
            text = qsTr("Unknown state from peerpolisd; refresh, and check the daemon version if it persists")
        }
        return text.charAt(text.length - 1) === "." ? text.slice(0, text.length - 1) : text
    }

    RowLayout {
        Layout.fillWidth: true
        spacing: Theme.spaceXs

        Rectangle {
            objectName: stateChip.pending ? "globalSharePendingChip" : "globalShareStateChip"
            implicitWidth: chipRow.implicitWidth + Theme.spaceSm * 2
            implicitHeight: 22
            radius: Theme.radiusPill
            color: Theme.tintColor(stateChip.chipColor, 0.20)
            border.color: stateChip.chipColor
            border.width: 1

            RowLayout {
                id: chipRow
                anchors.centerIn: parent
                spacing: 4

                BusyIndicator {
                    visible: stateChip.pending
                    running: stateChip.pending
                    implicitWidth: 14
                    implicitHeight: 14
                    padding: 0
                }

                Label {
                    objectName: "globalShareStateChipText"
                    text: stateChip.chipText
                    color: stateChip.chipColor
                    font.pixelSize: 10
                    font.bold: true
                }
            }

            HoverToolTip {
                text: stateChip.stateHint
                tooltipEnabled: stateChip.visible
            }
        }

        Label {
            objectName: "globalSharePendingCount"
            visible: stateChip.pendingCount > 0
            text: qsTr("%1 pending").arg(stateChip.pendingCount)
            color: Theme.textMuted
            font.pixelSize: 10
            Accessible.name: qsTr("%1 pending group changes").arg(stateChip.pendingCount)
        }

        Item { Layout.fillWidth: true }
    }

    Label {
        objectName: "globalShareStateChipBody"
        Layout.fillWidth: true
        text: stateChip.warning.length > 0 ? stateChip.bodyText + " " + stateChip.warning : stateChip.bodyText
        color: Theme.textSecondary
        font.pixelSize: Theme.fontXs
        wrapMode: Text.Wrap
    }

    Accessible.role: Accessible.StaticText
    Accessible.name: stateChip.stateName
    Accessible.description: stateChip.stateHint
}
