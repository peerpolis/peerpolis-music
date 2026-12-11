import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 67: duplicate review and conservative merge.
//
// Detection is always a daemon dry run. Merging requires an explicit selection and a
// confirmation: the daemon repoints pins before it deletes the non-canonical copies.
Dialog {
    id: root
    objectName: "duplicateReviewDialog"

    property bool supported: false
    property string gateMessage: ""
    // idle | scanning | ready | merging | done | error
    property string phase: "idle"
    property var groups: []
    property var selected: ({})
    property string errorText: ""
    property string statusText: ""
    property int bytesReclaimed: 0
    readonly property bool busy: phase === "scanning" || phase === "merging"
    readonly property int selectedCount: {
        var n = 0
        for (var key in selected) {
            if (selected[key] === true) n++
        }
        return n
    }
    readonly property bool canMerge: supported && !busy && selectedCount > 0
    readonly property bool hasGroups: groups.length > 0

    function openDialog() {
        selected = ({})
        statusText = ""
        errorText = ""
        bytesReclaimed = 0
        refreshSupport()
        root.open()
        if (groups.length === 0) scan()
    }

    function refreshSupport() {
        if (typeof coreBridge === "undefined" || coreBridge === null) {
            supported = false
            gateMessage = qsTr("Connect to peerpolisd 0.56.0 or newer to review duplicates.")
            return ""
        }
        return coreBridge.callAsyncParams("library.curation.status", {})
    }

    function scan() {
        if (typeof coreBridge === "undefined" || coreBridge === null) return ""
        phase = "scanning"
        errorText = ""
        statusText = qsTr("Scanning the library for duplicates…")
        return coreBridge.callAsyncParams("library.curation.duplicates", { apply: false, all: true })
    }

    function toggleGroup(groupId) {
        var next = ({})
        for (var key in selected) next[key] = selected[key]
        next[String(groupId)] = !(next[String(groupId)] === true)
        selected = next
    }

    function selectedIds() {
        var ids = []
        for (var key in selected) {
            if (selected[key] === true) ids.push(String(key))
        }
        ids.sort()
        return ids
    }

    function mergeSelected() {
        if (!canMerge) return ""
        confirmDialog.open()
        return ""
    }

    function confirmMerge() {
        if (!canMerge) return ""
        confirmDialog.close()
        phase = "merging"
        statusText = qsTr("Merging the selected groups…")
        return coreBridge.callAsyncParams("library.curation.duplicates", {
            apply: true, all: false, group_ids: selectedIds()
        })
    }

    function handleReply(requestId, method, ok, data, error) {
        if (method === "library.curation.status") {
            if (!ok) {
                supported = false
                gateMessage = error
                return
            }
            supported = data && data.supported === true
            gateMessage = data && data.message ? String(data.message) : ""
            return
        }
        if (method !== "library.curation.duplicates") return
        if (!ok) {
            phase = "error"
            errorText = error
            statusText = ""
            return
        }
        var applied = data && data.merged !== undefined && data.merged > 0 && data.applied !== false
        // The daemon returns "merged" only for apply runs; a dry run returns zero.
        if (data && (data.groups_found !== undefined) && data.merged === 0 && phase !== "merging") {
            groups = data.groups ? data.groups : []
            selected = ({})
            phase = "ready"
            statusText = groups.length > 0
                ? qsTr("%1 duplicate group(s) found. Select the ones to merge.").arg(groups.length)
                : qsTr("No duplicate groups found.")
            return
        }
        groups = data && data.groups ? data.groups : []
        bytesReclaimed = data && data.bytes_reclaimed ? Number(data.bytes_reclaimed) : 0
        phase = "done"
        statusText = qsTr("Merged %1 group(s), reclaimed %2.")
            .arg(data && data.merged !== undefined ? Number(data.merged) : 0)
            .arg(coreBridge ? coreBridge.formatBytes(bytesReclaimed) : bytesReclaimed)
        selected = ({})
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge !== null) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            var known = ["library.curation.status", "library.curation.duplicates"]
            if (known.indexOf(String(method)) >= 0) {
                root.handleReply(requestId, String(method), ok, data, error)
            }
        }
    }

    Dialog {
        id: confirmDialog
        title: qsTr("Merge selected duplicates?")
        modal: true
        anchors.centerIn: Overlay.overlay
        standardButtons: Dialog.NoButton
        ColumnLayout {
            spacing: Theme.spaceSm
            Text {
                text: qsTr("Each selected group keeps one canonical copy. Retention pins move to the canonical copy before the other files are deleted. This cannot be undone.")
                color: Theme.textSecondary
                wrapMode: Text.WordWrap
                Layout.maximumWidth: 380
            }
            RowLayout {
                spacing: Theme.spaceSm
                Button {
                    objectName: "m67ConfirmMergeButton"
                    text: qsTr("Merge and delete copies")
                    Accessible.name: qsTr("Confirm merging duplicate groups")
                    Accessible.description: qsTr("Deletes the non-canonical copies after repointing their pins")
                    onClicked: root.confirmMerge()
                }
                Button {
                    objectName: "m67CancelMergeButton"
                    text: qsTr("Cancel")
                    Accessible.name: qsTr("Cancel duplicate merge")
                    Accessible.description: qsTr("Leaves every duplicate copy untouched")
                    onClicked: confirmDialog.close()
                }
            }
        }
    }

    title: qsTr("Duplicate Review")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(760, Overlay.overlay ? Overlay.overlay.width - 40 : 760)
    height: Math.min(620, Overlay.overlay ? Overlay.overlay.height - 40 : 620)
    closePolicy: busy ? Popup.NoAutoClose : (Popup.CloseOnEscape | Popup.CloseOnPressOutside)

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Text {
            text: root.supported
                ? qsTr("Side-by-side comparison of duplicate copies. Nothing is deleted until you confirm.")
                : root.gateMessage
            color: root.supported ? Theme.textSecondary : Theme.statusWarning
            wrapMode: Text.WordWrap
            Layout.fillWidth: true
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            ScrollBar.vertical.policy: ScrollBar.AsNeeded

            ColumnLayout {
                width: parent.width
                spacing: Theme.spaceSm

                Repeater {
                    model: root.groups
                    delegate: Rectangle {
                        Layout.fillWidth: true
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        implicitHeight: groupColumn.implicitHeight + Theme.spaceSm * 2

                        ColumnLayout {
                            id: groupColumn
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceXs

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                CheckBox {
                                    objectName: "m67GroupCheck_" + index
                                    checked: root.selected[String(modelData.group_id)] === true
                                    Accessible.name: qsTr("Select duplicate group %1").arg(index + 1)
                                    Accessible.description: qsTr("Includes this group in the merge")
                                    onToggled: root.toggleGroup(modelData.group_id)
                                }
                                Text {
                                    text: {
                                        var kind = modelData.kind === "encoding_duplicate"
                                            ? qsTr("Same track, different encoding")
                                            : qsTr("Redundant byte copies")
                                        var reclaim = coreBridge ? coreBridge.formatBytes(Number(modelData.reclaimable_bytes || 0)) : ""
                                        return kind + " · " + qsTr("%1 reclaimable").arg(reclaim)
                                    }
                                    color: Theme.textPrimary
                                    Layout.fillWidth: true
                                    elide: Text.ElideRight
                                }
                                Text {
                                    visible: modelData.deletable !== true
                                    text: modelData.reason === "in_use_by_lease"
                                        ? qsTr("In use by a storage lease")
                                        : (modelData.reason === "share_mount_write_denied"
                                           ? qsTr("Protected by a ShareMount")
                                           : qsTr("Protected"))
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Repeater {
                                    model: modelData.members
                                    delegate: ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 2
                                        Text {
                                            text: (modelData.canonical === true ? qsTr("Canonical") : qsTr("Duplicate")) +
                                                  " · " + (modelData.quality || qsTr("unknown quality"))
                                            color: modelData.canonical === true ? Theme.accent : Theme.textSecondary
                                            font.pixelSize: Theme.fontXs
                                            elide: Text.ElideRight
                                        }
                                        Text {
                                            text: modelData.rel_path || ""
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontXs
                                            elide: Text.ElideMiddle
                                            Layout.fillWidth: true
                                        }
                                        Text {
                                            text: modelData.pinned === true ? qsTr("Pinned") : ""
                                            color: Theme.textMuted
                                            font.pixelSize: Theme.fontXs
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        Text {
            visible: root.statusText.length > 0 || root.errorText.length > 0
            text: root.errorText.length > 0 ? root.errorText : root.statusText
            color: root.errorText.length > 0 ? Theme.statusError : Theme.textSecondary
            wrapMode: Text.WordWrap
            Layout.fillWidth: true
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Button {
                objectName: "m67ScanButton"
                text: qsTr("Scan again")
                enabled: root.supported && !root.busy
                Accessible.name: qsTr("Scan for duplicates")
                Accessible.description: qsTr("Re-runs duplicate detection without changing anything")
                onClicked: root.scan()
            }
            Button {
                objectName: "m67MergeButton"
                text: root.selectedCount > 0
                    ? qsTr("Merge %1 selected…").arg(root.selectedCount)
                    : qsTr("Merge selected…")
                enabled: root.canMerge
                Accessible.name: qsTr("Merge selected duplicate groups")
                Accessible.description: qsTr("Opens a confirmation before deleting the non-canonical copies")
                onClicked: root.mergeSelected()
            }
            Item { Layout.fillWidth: true }
            Button {
                objectName: "m67CloseDuplicatesButton"
                text: qsTr("Close")
                Accessible.name: qsTr("Close duplicate review")
                Accessible.description: qsTr("Closes this dialog without merging")
                onClicked: root.close()
            }
        }
    }
}
