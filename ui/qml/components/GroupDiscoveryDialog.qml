import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI M26.6: group-scoped source-peer discovery selector.
//
// Presentation only: the Go layer computes eligibility, ordering, stale rows,
// counts and warnings, and builds the full-state request. The dialog keeps the
// staged selection as explicit group ID arrays and emits it on Save; it never
// talks to the daemon and never accepts a typed group ID.
OverlayPanel {
    id: root
    objectName: "groupDiscoveryDialog"

    property var options: ({})
    property bool roleEnabled: true
    property bool busy: false
    property string errorText: ""
    property string filterText: ""
    property bool dirty: false
    property var discoverIds: []
    property var advertiseIds: []
    property string partialNotice: ""
    property bool refreshBusy: false

    readonly property int maxGroups: (options && Number(options.max_groups) > 0) ? Number(options.max_groups) : 32
    readonly property int discoverCount: discoverIds.length
    readonly property int advertiseCount: advertiseIds.length
    readonly property int discoverOverBy: Math.max(0, discoverCount - maxGroups)
    readonly property int advertiseOverBy: Math.max(0, advertiseCount - maxGroups)
    readonly property bool overLimit: discoverOverBy > 0 || advertiseOverBy > 0
    readonly property bool canSave: dirty && !busy && !overLimit
    readonly property int eligibleTotal: groupsFor(true, false).length
    readonly property var eligibleRows: groupsFor(true, true)
    readonly property var ineligibleRows: groupsFor(false, true)
    readonly property var staleRows: staleForFilter()
    readonly property bool hasNoEligibleGroups: eligibleTotal === 0
    readonly property bool filterActive: String(filterText).trim().length > 0
    readonly property string limitText: {
        if (overLimit) {
            return qsTr("Select at most %1 groups per list. Remove %2 selected group(s) to save.")
                .arg(maxGroups).arg(Math.max(discoverOverBy, advertiseOverBy))
        }
        return partialNotice
    }

    readonly property bool channelsSupported: !!(options && options.channels_supported === true)
    readonly property var runtimeCounts: (options && options.runtime_counts) ? options.runtime_counts : ({})
    readonly property int channelsCheckedAtMs: (options && Number(options.channels_checked_at_ms) > 0)
        ? Number(options.channels_checked_at_ms) : 0
    readonly property int runtimeActiveCount: Number(runtimeCounts.active || 0)
    readonly property int runtimeListeningCount: Number(runtimeCounts.joined || 0)
    readonly property int runtimeNeedsAttentionCount: (runtimeCounts.needs_attention !== undefined)
        ? Number(runtimeCounts.needs_attention)
        : (Number(runtimeCounts.inactive || 0) + Number(runtimeCounts.unavailable || 0))
    readonly property int runtimeNotSelectedCount: Number(runtimeCounts.not_selected || 0)
    readonly property string runtimeSummaryText: qsTr("Active %1 · Listening %2 · Needs attention %3 · Not selected %4")
        .arg(runtimeActiveCount).arg(runtimeListeningCount).arg(runtimeNeedsAttentionCount).arg(runtimeNotSelectedCount)
    readonly property string runtimeCheckedText: {
        if (!root.channelsSupported || root.channelsCheckedAtMs <= 0) return ""
        var text = qsTr("State checked %1").arg(Qt.formatDateTime(new Date(root.channelsCheckedAtMs), "HH:mm:ss"))
        if (Date.now() - root.channelsCheckedAtMs > 5 * 60 * 1000) {
            text += qsTr(" — may be stale, refresh")
        }
        return text
    }
    readonly property bool runtimeNeedsOpenGroups: root.checkNeedsOpenGroups()

    signal saveRequested(var discoverIds, var advertiseIds)
    signal openGroupsRequested()
    signal refreshRequested()

    title: qsTr("Group discovery")
    minWidth: 560
    preferredWidth: 760
    minHeight: 460
    preferredHeight: 660
    closeObjectName: "groupDiscoveryClose"
    initialFocusItem: searchField

    function openWith(optionsData, roleEnabledData) {
        root.options = optionsData || ({})
        root.roleEnabled = roleEnabledData !== false
        root.discoverIds = normalizedIds(root.options.discover_ids)
        root.advertiseIds = normalizedIds(root.options.advertise_ids)
        root.filterText = ""
        root.partialNotice = ""
        root.errorText = ""
        root.dirty = false
        root.open()
    }

    function normalizedIds(value) {
        var out = []
        if (!value || !value.length) return out
        for (var i = 0; i < value.length; ++i) {
            var id = String(value[i] || "").trim()
            if (id.length > 0 && out.indexOf(id) < 0) out.push(id)
        }
        return out
    }

    function groupList() {
        return (root.options && root.options.groups) ? root.options.groups : []
    }

    function staleList() {
        return (root.options && root.options.stale_groups) ? root.options.stale_groups : []
    }

    function matchesFilter(text) {
        var query = String(root.filterText).trim().toLowerCase()
        if (query.length === 0) return true
        return String(text || "").toLowerCase().indexOf(query) >= 0
    }

    function groupsFor(eligible, applyFilter) {
        var out = []
        var source = root.groupList()
        for (var i = 0; i < source.length; ++i) {
            var g = source[i]
            if (!g) continue
            if ((g.eligible === true) !== eligible) continue
            if (applyFilter && !root.matchesFilter(g.name)) continue
            out.push(g)
        }
        return out
    }

    function staleForFilter() {
        var out = []
        var source = root.staleList()
        for (var i = 0; i < source.length; ++i) {
            var s = source[i]
            if (!s) continue
            if (!root.matchesFilter(s.group_id)) continue
            out.push(s)
        }
        return out
    }

    function hasId(ids, groupId) {
        if (!ids) return false
        for (var i = 0; i < ids.length; ++i) {
            if (String(ids[i]) === String(groupId)) return true
        }
        return false
    }

    function isEligible(groupId) {
        var source = root.groupList()
        for (var i = 0; i < source.length; ++i) {
            if (source[i] && String(source[i].group_id) === String(groupId)) {
                return source[i].eligible === true
            }
        }
        return false
    }

    function withoutId(ids, groupId) {
        var out = []
        for (var i = 0; i < ids.length; ++i) {
            if (String(ids[i]) !== String(groupId)) out.push(ids[i])
        }
        return out
    }

    function withId(ids, groupId) {
        var out = ids.slice()
        out.push(groupId)
        return out
    }

    function setDiscoverSelected(groupId, selected) {
        if (root.busy) return
        if (selected && !root.isEligible(groupId)) return
        if (selected) {
            if (root.hasId(root.discoverIds, groupId)) return
            if (root.discoverCount >= root.maxGroups) return
            root.discoverIds = root.withId(root.discoverIds, groupId)
        } else {
            if (!root.hasId(root.discoverIds, groupId)) return
            root.discoverIds = root.withoutId(root.discoverIds, groupId)
        }
        root.partialNotice = ""
        root.dirty = true
    }

    function setAdvertiseSelected(groupId, selected) {
        if (root.busy) return
        if (selected && !root.isEligible(groupId)) return
        if (selected) {
            if (root.hasId(root.advertiseIds, groupId)) return
            if (root.advertiseCount >= root.maxGroups) return
            root.advertiseIds = root.withId(root.advertiseIds, groupId)
        } else {
            if (!root.hasId(root.advertiseIds, groupId)) return
            root.advertiseIds = root.withoutId(root.advertiseIds, groupId)
        }
        root.partialNotice = ""
        root.dirty = true
    }

    function selectAll(column) {
        if (root.busy) return
        var rows = root.eligibleRows
        var current = column === "advertise" ? root.advertiseIds : root.discoverIds
        var ids = current.slice()
        var added = 0
        var skipped = 0
        for (var i = 0; i < rows.length; ++i) {
            var gid = rows[i].group_id
            if (root.hasId(ids, gid)) continue
            if (ids.length >= root.maxGroups) {
                skipped++
                continue
            }
            ids.push(gid)
            added++
        }
        if (added === 0 && skipped === 0) return
        if (column === "advertise") root.advertiseIds = ids
        else root.discoverIds = ids
        root.dirty = true
        root.partialNotice = skipped > 0
            ? qsTr("Selected %1; %2 did not fit the %3-group limit.").arg(added).arg(skipped).arg(root.maxGroups)
            : ""
    }

    function clearColumn(column) {
        if (root.busy) return
        var ids = column === "advertise" ? root.advertiseIds : root.discoverIds
        if (ids.length === 0) return
        if (column === "advertise") root.advertiseIds = []
        else root.discoverIds = []
        root.partialNotice = ""
        root.dirty = true
    }

    function removeStale(groupId) {
        if (root.busy) return
        root.discoverIds = root.withoutId(root.discoverIds, groupId)
        root.advertiseIds = root.withoutId(root.advertiseIds, groupId)
        root.partialNotice = ""
        root.dirty = true
    }

    function removeAllStale() {
        if (root.busy) return
        var stale = root.staleList()
        for (var i = 0; i < stale.length; ++i) {
            if (!stale[i]) continue
            root.discoverIds = root.withoutId(root.discoverIds, stale[i].group_id)
            root.advertiseIds = root.withoutId(root.advertiseIds, stale[i].group_id)
        }
        root.partialNotice = ""
        root.dirty = true
    }

    function save() {
        if (!root.canSave) return
        root.errorText = ""
        root.saveRequested(root.discoverIds.slice(), root.advertiseIds.slice())
    }

    function applySaveSuccess() {
        root.dirty = false
        root.errorText = ""
        root.partialNotice = ""
        root.close()
    }

    function applySaveError(text) {
        root.errorText = String(text || "").length > 0
            ? String(text)
            : qsTr("Could not save discovery preferences. Your selection was kept.")
    }

    function applyRefreshedOptions(data) {
        root.options = data ? data : ({})
        root.errorText = ""
    }

    function applySavedOptions(data) {
        root.options = data ? data : ({})
        root.discoverIds = root.normalizedIds(root.options.discover_ids)
        root.advertiseIds = root.normalizedIds(root.options.advertise_ids)
        root.dirty = false
    }

    function applyRefreshError(text) {
        root.errorText = String(text || "").length > 0
            ? String(text)
            : qsTr("Could not refresh the discovery runtime state. Your selection was kept.")
    }

    function removeIneligible(groupId) {
        if (root.busy) return
        root.discoverIds = root.withoutId(root.discoverIds, groupId)
        root.advertiseIds = root.withoutId(root.advertiseIds, groupId)
        root.partialNotice = ""
        root.dirty = true
    }

    function hasSelected(groupId) {
        return root.hasId(root.discoverIds, groupId) || root.hasId(root.advertiseIds, groupId)
    }

    function checkNeedsOpenGroups() {
        if (!root.channelsSupported) return false
        var rows = root.eligibleRows.concat(root.staleRows)
        for (var i = 0; i < rows.length; ++i) {
            var row = rows[i]
            if (!row) continue
            if (row.runtime_state !== "unavailable" || row.runtime_reason !== "not_joined") continue
            if (root.hasSelected(row.group_id)) return true
        }
        return false
    }

    function qualifierText(row) {
        var discover = root.hasId(root.discoverIds, row.group_id)
        var advertise = root.hasId(root.advertiseIds, row.group_id)
        if (discover && advertise) return qsTr("Discover + announce")
        if (advertise) return qsTr("Announce only")
        return qsTr("Discover only")
    }

    function formatRelativePublish(ms) {
        var delta = Math.max(0, Date.now() - Number(ms))
        if (delta < 60 * 1000) return qsTr("Last published just now")
        if (delta < 60 * 60 * 1000) return qsTr("Last published %1 min ago").arg(Math.floor(delta / (60 * 1000)))
        if (delta < 24 * 60 * 60 * 1000) return qsTr("Last published %1 h ago").arg(Math.floor(delta / (60 * 60 * 1000)))
        return qsTr("Last published %1 d ago").arg(Math.floor(delta / (24 * 60 * 60 * 1000)))
    }

    function lastPublishText(row) {
        if (row.runtime_advertising !== true) return qsTr("Not advertising")
        var ms = Number(row.runtime_last_publish_ms || 0)
        if (!(ms > 0)) return qsTr("Not published yet")
        return root.formatRelativePublish(ms)
    }

    function runtimeBadgeText(row) {
        if (!root.channelsSupported) return ""
        var state = String(row.runtime_state || "")
        var reason = String(row.runtime_reason || "")
        if (state.length === 0) {
            return root.hasSelected(row.group_id) ? qsTr("State unavailable") : qsTr("Not selected")
        }
        switch (state) {
        case "active":
            return qsTr("Active")
        case "joined":
            return qsTr("Listening")
        case "inactive":
            return qsTr("Inactive")
        case "unavailable":
            switch (reason) {
            case "not_joined":
                return qsTr("Not joined")
            case "no_secret":
                return qsTr("No key material")
            case "topic_unavailable":
                return qsTr("Topic unavailable")
            case "groups_unavailable":
                return qsTr("Group state unavailable")
            default:
                return qsTr("Unavailable")
            }
        default:
            return qsTr("Unknown state")
        }
    }

    function runtimeBadgeColor(row) {
        if (!root.channelsSupported) return Theme.textMuted
        var state = String(row.runtime_state || "")
        if (state === "active") return Theme.accent
        if (state === "joined") return Theme.tierPrivateGroup
        if (state.length === 0) return Theme.textMuted
        return Theme.statusWarning
    }

    function runtimeDetailText(row) {
        if (!root.channelsSupported) return ""
        var state = String(row.runtime_state || "")
        var reason = String(row.runtime_reason || "")
        var parts = []
        if (state.length === 0) {
            if (!root.hasSelected(row.group_id)) return ""
            parts.push(qsTr("peerpolisd did not report a discovery channel for this selected group."))
        } else if (state === "active") {
            parts.push(root.qualifierText(row))
            parts.push(root.lastPublishText(row))
        } else if (state === "joined") {
            parts.push(qsTr("Topic joined; announcements are off."))
            parts.push(root.lastPublishText(row))
        } else if (state === "inactive") {
            parts.push(qsTr("Eligible, but the private discovery topic is not joined right now. peerpolisd may retry."))
        } else if (state === "unavailable") {
            switch (reason) {
            case "not_joined":
                parts.push(qsTr("This peerpolisd is not joined to the group (or has no active group runtime). Join it in Groups or remove it from discovery."))
                break
            case "no_secret":
                parts.push(qsTr("The group has no group key, so a private discovery topic cannot be derived."))
                break
            case "topic_unavailable":
                parts.push(qsTr("The private discovery topic could not be derived right now."))
                break
            case "groups_unavailable":
                parts.push(qsTr("peerpolisd cannot read group membership and discovery topics right now."))
                break
            default:
                parts.push(qsTr("This group cannot use private discovery right now."))
                break
            }
        } else {
            parts.push(qsTr("This peerpolisd reported a discovery state this client does not know; it is never treated as active."))
        }
        return parts.join(" · ")
    }

    function runtimeStateName(row) {
        return qsTr("%1: %2").arg(root.runtimeBadgeText(row)).arg(String(row.name || row.group_id || ""))
    }

    function runtimeStateHint(row) {
        var detail = root.runtimeDetailText(row)
        if (detail.length > 0) {
            return qsTr("%1 Reflects the last applied selection; unsaved edits update after Save.").arg(detail)
        }
        return root.reasonText(row.reason_code)
    }

    function runtimeTooltip(row) {
        if (!root.channelsSupported) return qsTr("Runtime channel state is unavailable from this peerpolisd")
        return qsTr("%1: discovery channel state reported by peerpolisd for the last applied selection")
            .arg(root.runtimeBadgeText(row))
    }

    function visibleRowCount() {
        return root.eligibleRows.length + root.ineligibleRows.length + root.staleRows.length
    }

    function reasonText(code) {
        switch (String(code || "")) {
        case "SELF_TIER":
            return qsTr("Personal (Tier 0) groups connect your own devices only; there are no other members to discover.")
        case "PUBLIC_TIER":
            return qsTr("Public groups use the open swarm and have no group key, so they cannot derive a private discovery topic.")
        case "UNKNOWN_TIER":
            return qsTr("This group tier is not supported by this client version for private discovery.")
        default:
            return qsTr("This group cannot use group-scoped discovery.")
        }
    }

    function staleFlags(row) {
        var discover = root.hasId(root.discoverIds, row.group_id)
        var advertise = root.hasId(root.advertiseIds, row.group_id)
        if (discover && advertise) return qsTr("Discover and Announce")
        if (discover) return qsTr("Discover")
        if (advertise) return qsTr("Announce")
        return qsTr("Not selected")
    }

    function shortId(groupId) {
        var text = String(groupId || "")
        return text.length > 8 ? text.substring(0, 8) + "…" : text
    }

    function memberMeta(row) {
        return qsTr("%1 members · %2 online").arg(Number(row.member_count || 0)).arg(Number(row.active_peer_count || 0))
    }

    function groupAccessibleName(row) {
        return qsTr("Discover source peers in %1").arg(String(row.name || ""))
    }

    function advertiseAccessibleName(row) {
        return qsTr("Announce this peer in %1").arg(String(row.name || ""))
    }

    body: ColumnLayout {
        objectName: "groupDiscoveryBody"
        anchors.fill: parent
        spacing: Theme.spaceSm

        Label {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            text: qsTr("Choose the groups where this peer finds source peers (Discover) and where it announces itself as a source peer (Announce). Only current members can derive a group's private discovery topic. Announce also joins the topic, so it can receive advertisements while it announces.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            TextField {
                id: searchField
                objectName: "groupDiscoverySearchField"
                Layout.fillWidth: true
                placeholderText: qsTr("Search your groups")
                text: root.filterText
                color: Theme.textPrimary
                onTextEdited: root.filterText = text
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                Accessible.name: qsTr("Search your joined groups")
                Accessible.description: qsTr("Filters the group list by name; it never changes the staged selection.")
            }

            Label {
                objectName: "groupDiscoveryDiscoverCount"
                property bool hintStateBearing: true
                readonly property string stateHint: qsTr("Groups selected for group-scoped discovery, capped at %1").arg(root.maxGroups)
                readonly property string stateName: qsTr("Discover: %1 of %2 groups selected").arg(root.discoverCount).arg(root.maxGroups)
                text: qsTr("Discover: %1 / %2").arg(root.discoverCount).arg(root.maxGroups)
                color: root.discoverOverBy > 0 ? Theme.statusWarning : Theme.textSecondary
                font.pixelSize: Theme.fontSm
                HoverToolTip { text: qsTr("Number of groups selected for group-scoped discovery") }
                Accessible.role: Accessible.StaticText
                Accessible.name: stateName
                Accessible.description: stateHint
            }
            Label {
                objectName: "groupDiscoveryAdvertiseCount"
                property bool hintStateBearing: true
                readonly property string stateHint: qsTr("Groups selected for group-scoped announcements, capped at %1").arg(root.maxGroups)
                readonly property string stateName: qsTr("Announce: %1 of %2 groups selected").arg(root.advertiseCount).arg(root.maxGroups)
                text: qsTr("Announce: %1 / %2").arg(root.advertiseCount).arg(root.maxGroups)
                color: root.advertiseOverBy > 0 ? Theme.statusWarning : Theme.textSecondary
                font.pixelSize: Theme.fontSm
                HoverToolTip { text: qsTr("Number of groups selected for group-scoped announcements") }
                Accessible.role: Accessible.StaticText
                Accessible.name: stateName
                Accessible.description: stateHint
            }
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: Theme.spaceSm

            Button {
                objectName: "groupDiscoverySelectAllDiscoverButton"
                text: qsTr("Select all Discover")
                enabled: !root.busy && root.eligibleRows.length > 0
                onClicked: root.selectAll("discover")
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                Accessible.name: qsTr("Select all visible groups for Discover")
                Accessible.description: qsTr("Adds every visible eligible group to the Discover list, stopping at the 32-group limit.")
                HoverToolTip { text: qsTr("Select every visible group for group-scoped discovery") }
            }
            Button {
                objectName: "groupDiscoveryClearDiscoverButton"
                text: qsTr("Clear Discover")
                enabled: !root.busy && root.discoverCount > 0
                onClicked: root.clearColumn("discover")
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                Accessible.name: qsTr("Clear every group from the Discover list")
                Accessible.description: qsTr("Removes every selected group from the Discover list, including groups hidden by the search filter.")
                HoverToolTip { text: qsTr("Clear every group from the Discover list") }
            }
            Item { Layout.fillWidth: true }
            Button {
                objectName: "groupDiscoverySelectAllAdvertiseButton"
                text: qsTr("Select all Announce")
                enabled: !root.busy && root.eligibleRows.length > 0
                onClicked: root.selectAll("advertise")
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                Accessible.name: qsTr("Select all visible groups for Announce")
                Accessible.description: qsTr("Adds every visible eligible group to the Announce list, stopping at the 32-group limit.")
                HoverToolTip { text: qsTr("Select every visible group for group-scoped announcements") }
            }
            Button {
                objectName: "groupDiscoveryClearAdvertiseButton"
                text: qsTr("Clear Announce")
                enabled: !root.busy && root.advertiseCount > 0
                onClicked: root.clearColumn("advertise")
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                Accessible.name: qsTr("Clear every group from the Announce list")
                Accessible.description: qsTr("Removes every selected group from the Announce list, including groups hidden by the search filter.")
                HoverToolTip { text: qsTr("Clear every group from the Announce list") }
            }
        }

        Label {
            objectName: "groupDiscoveryFilterStatus"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("The group list is filtered by the search text; selections are unchanged")
            readonly property string stateName: root.filterActive
                ? qsTr("Showing %1 of %2 groups").arg(root.visibleRowCount()).arg(root.groupList().length + root.staleList().length)
                : qsTr("Showing all groups")
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.filterActive
            text: stateName
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap
            HoverToolTip { text: qsTr("How many groups match the search filter") }
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint
        }

        ColumnLayout {
            objectName: "groupDiscoveryRuntimePanel"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            spacing: 2
            visible: root.channelsSupported

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    objectName: "groupDiscoveryRuntimeSummary"
                    property bool hintStateBearing: true
                    readonly property string stateHint: qsTr("Runtime channel state reported by peerpolisd for the groups in the applied selection")
                    readonly property string stateName: root.runtimeSummaryText
                    Layout.fillWidth: true
                    text: root.runtimeSummaryText
                    color: root.runtimeNeedsAttentionCount > 0 ? Theme.statusWarning : Theme.textSecondary
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                    HoverToolTip { text: qsTr("Active, listening and needs-attention discovery channels reported by peerpolisd") }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: stateName
                    Accessible.description: stateHint
                }
                Button {
                    objectName: "groupDiscoveryRefreshButton"
                    text: qsTr("Refresh state")
                    enabled: !root.busy && !root.refreshBusy
                    onClicked: root.refreshRequested()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                    Accessible.name: qsTr("Refresh the discovery runtime state")
                    Accessible.description: qsTr("Re-reads the per-group discovery channel state from peerpolisd; the staged selection is kept.")
                    HoverToolTip { text: qsTr("Re-read per-group discovery channel state from peerpolisd") }
                }
                Button {
                    objectName: "groupDiscoveryRuntimeOpenGroupsButton"
                    text: qsTr("Open Groups")
                    visible: root.runtimeNeedsOpenGroups
                    enabled: !root.busy
                    onClicked: {
                        root.close()
                        root.openGroupsRequested()
                    }
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusWarning }
                    contentItem: Label { text: parent.text; color: Theme.statusWarning; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                    Accessible.name: qsTr("Open the Groups screen to join a group that is not joined")
                    Accessible.description: qsTr("Closes the selector and opens Groups so the user can join the selected group reported as not joined.")
                    HoverToolTip { text: qsTr("Open Groups to join a selected group peerpolisd reports as not joined") }
                }
            }

            Label {
                objectName: "groupDiscoveryRuntimeChecked"
                property bool hintStateBearing: true
                readonly property string stateHint: qsTr("Checked-at timestamp of the runtime channel state; older than five minutes is marked stale")
                readonly property string stateName: root.runtimeCheckedText
                Layout.fillWidth: true
                visible: root.runtimeCheckedText.length > 0
                text: root.runtimeCheckedText
                color: Theme.textMuted
                font.pixelSize: 9
                wrapMode: Text.Wrap
                HoverToolTip { text: qsTr("When the runtime channel state was last read from peerpolisd") }
                Accessible.role: Accessible.StaticText
                Accessible.name: stateName
                Accessible.description: stateHint
            }
        }

        Label {
            objectName: "groupDiscoveryRuntimeFallbackNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("Runtime channel state needs peerpolisd 0.30.0 or newer; static eligibility still applies")
            readonly property string stateName: qsTr("Runtime channel state unavailable")
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: !root.channelsSupported
            text: qsTr("Runtime channel state is unavailable from this peerpolisd (Core M18.4.2 requires peerpolisd 0.30.0 or newer). Toggles still apply; eligibility is shown without runtime confirmation.")
            color: Theme.statusWarning
            font.pixelSize: 10
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
            HoverToolTip { text: qsTr("Why per-group runtime state is unavailable from this peerpolisd") }
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint
        }

        Repeater {
            model: (root.options && root.options.warnings) ? root.options.warnings : []

            delegate: Label {
                required property var modelData
                required property int index
                objectName: "groupDiscoveryRuntimeWarning_" + index
                property bool hintStateBearing: true
                readonly property string stateHint: String(modelData)
                readonly property string stateName: qsTr("Discovery runtime warning")
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                Layout.fillWidth: true
                text: String(modelData)
                color: Theme.statusWarning
                font.pixelSize: 10
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
                HoverToolTip { text: qsTr("Runtime discovery warning reported by peerpolisd") }
                Accessible.role: Accessible.StaticText
                Accessible.name: stateName
                Accessible.description: stateHint
            }
        }

        ScrollView {
            id: listScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            clip: true
            contentWidth: availableWidth

            ColumnLayout {
                width: listScroll.availableWidth
                spacing: Theme.spaceXs

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Group")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        font.bold: true
                    }
                    Label {
                        Layout.preferredWidth: 90
                        text: qsTr("Discover")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                    }
                    Label {
                        Layout.preferredWidth: 90
                        text: qsTr("Announce")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                    }
                }

                Repeater {
                    model: root.eligibleRows

                    RowLayout {
                        required property var modelData
                        required property int index
                        objectName: "groupDiscoveryRow_" + index
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 0
                            Label {
                                Layout.fillWidth: true
                                text: String(modelData.name || "")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                elide: Text.ElideRight
                                textFormat: Text.PlainText
                            }
                            Label {
                                Layout.fillWidth: true
                                text: String(modelData.tier_label || "") + " · " + root.memberMeta(modelData)
                                color: Theme.textMuted
                                font.pixelSize: 10
                                elide: Text.ElideRight
                                textFormat: Text.PlainText
                            }
                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceXs
                                visible: root.channelsSupported

                                Label {
                                    objectName: "groupDiscoveryRuntimeBadge_" + index
                                    property bool hintStateBearing: true
                                    readonly property string stateHint: root.runtimeStateHint(modelData)
                                    readonly property string stateName: root.runtimeStateName(modelData)
                                    text: root.runtimeBadgeText(modelData)
                                    color: root.runtimeBadgeColor(modelData)
                                    font.pixelSize: 9
                                    font.bold: true
                                    leftPadding: 6
                                    rightPadding: 6
                                    topPadding: 2
                                    bottomPadding: 2
                                    textFormat: Text.PlainText
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: Theme.tintColor(root.runtimeBadgeColor(modelData), 0.18)
                                        border.color: root.runtimeBadgeColor(modelData)
                                        border.width: 1
                                    }
                                    HoverToolTip { text: root.runtimeTooltip(modelData) }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: stateName
                                    Accessible.description: stateHint
                                }
                                Label {
                                    objectName: "groupDiscoveryRuntimeDetail_" + index
                                    property bool hintStateBearing: true
                                    readonly property string stateHint: root.runtimeStateHint(modelData)
                                    readonly property string stateName: root.runtimeStateName(modelData)
                                    Layout.fillWidth: true
                                    visible: text.length > 0
                                    text: root.runtimeDetailText(modelData)
                                    color: Theme.textMuted
                                    font.pixelSize: 9
                                    elide: Text.ElideRight
                                    textFormat: Text.PlainText
                                    HoverToolTip { text: root.runtimeTooltip(modelData) }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: stateName
                                    Accessible.description: stateHint
                                }
                            }
                        }

                        Switch {
                            objectName: "groupDiscoveryDiscoverToggle_" + index
                            Layout.preferredWidth: 90
                            enabled: !root.busy
                                && (root.hasId(root.discoverIds, modelData.group_id) || root.discoverCount < root.maxGroups)
                            checked: root.hasId(root.discoverIds, modelData.group_id)
                            onToggled: root.setDiscoverSelected(modelData.group_id, checked)
                            contentItem: Item {}
                            Accessible.name: root.groupAccessibleName(modelData)
                            Accessible.description: qsTr("Subscribes to this group's private discovery topic; only current members can see the advertisements.")
                            HoverToolTip { text: qsTr("Find source peers inside this group's private discovery topic") }
                        }
                        Switch {
                            objectName: "groupDiscoveryAdvertiseToggle_" + index
                            Layout.preferredWidth: 90
                            enabled: root.roleEnabled && !root.busy
                                && (root.hasId(root.advertiseIds, modelData.group_id) || root.advertiseCount < root.maxGroups)
                            checked: root.hasId(root.advertiseIds, modelData.group_id)
                            onToggled: root.setAdvertiseSelected(modelData.group_id, checked)
                            contentItem: Item {}
                            Accessible.name: root.advertiseAccessibleName(modelData)
                            Accessible.description: qsTr("Announces this peer inside the group's private topic; the announcement also subscribes to the topic.")
                            HoverToolTip { text: qsTr("Announce this peer inside this group's private discovery topic") }
                        }
                    }
                }

                Label {
                    objectName: "groupDiscoveryEmptyNotice"
                    property bool hintStateBearing: true
                    readonly property string stateHint: qsTr("No eligible joined group is available for private source discovery")
                    readonly property string stateName: qsTr("No group supports group-scoped discovery")
                    Layout.fillWidth: true
                    visible: root.hasNoEligibleGroups
                    text: qsTr("You have not joined any group that supports group-scoped discovery. Personal (Tier 0) and public groups cannot use a private discovery topic.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    HoverToolTip { text: qsTr("Join a private or dyadic group to discover source peers inside it") }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: stateName
                    Accessible.description: stateHint
                }
                Button {
                    objectName: "groupDiscoveryOpenGroupsButton"
                    visible: root.hasNoEligibleGroups
                    Layout.preferredWidth: 140
                    text: qsTr("Open Groups")
                    onClicked: {
                        root.close()
                        root.openGroupsRequested()
                    }
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                    contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    Accessible.name: qsTr("Open the Groups screen")
                }
                Label {
                    Layout.fillWidth: true
                    visible: root.filterActive && !root.hasNoEligibleGroups && root.eligibleRows.length === 0
                    text: qsTr("No group matches your search.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "groupDiscoveryIneligibleHeader"
                    Layout.topMargin: Theme.spaceSm
                    Layout.fillWidth: true
                    visible: root.ineligibleRows.length > 0
                    text: qsTr("Not available for group discovery (%1)").arg(root.ineligibleRows.length)
                    color: Theme.textMuted
                    font.pixelSize: 10
                    font.bold: true
                }

                Repeater {
                    model: root.ineligibleRows

                    RowLayout {
                        required property var modelData
                        required property int index
                        objectName: "groupDiscoveryIneligibleRow_" + index
                        property bool hintStateBearing: true
                        readonly property bool savedSelected: root.hasSelected(modelData.group_id)
                        readonly property string stateHint: root.reasonText(modelData.reason_code)
                            + (savedSelected
                                ? qsTr(" This saved selection cannot activate; remove it to stop sending the group ID.")
                                : "")
                        readonly property string stateName: savedSelected
                            ? qsTr("%1 is saved but cannot activate").arg(String(modelData.name || ""))
                            : qsTr("%1 cannot use group-scoped discovery").arg(String(modelData.name || ""))
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        opacity: 0.75

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 0
                            Label {
                                Layout.fillWidth: true
                                text: String(modelData.name || "")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                elide: Text.ElideRight
                                textFormat: Text.PlainText
                            }
                            Label {
                                Layout.fillWidth: true
                                text: String(modelData.tier_label || "") + " · " + root.reasonText(modelData.reason_code)
                                color: Theme.textMuted
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                                HoverToolTip { text: qsTr("Reason this joined group cannot use group-scoped source discovery") }
                            }
                            Label {
                                objectName: "groupDiscoveryIneligibleSaved_" + index
                                property bool hintStateBearing: true
                                readonly property string stateHint: qsTr("This saved group cannot activate because its tier cannot derive a private discovery topic; remove it to stop sending the group ID")
                                readonly property string stateName: qsTr("Saved but cannot activate")
                                Layout.fillWidth: true
                                visible: root.hasSelected(modelData.group_id)
                                text: qsTr("Saved, cannot activate")
                                color: Theme.statusWarning
                                font.pixelSize: 9
                                textFormat: Text.PlainText
                                HoverToolTip { text: qsTr("A saved group whose tier cannot derive a private discovery topic") }
                                Accessible.role: Accessible.StaticText
                                Accessible.name: stateName
                                Accessible.description: stateHint
                            }
                        }
                        Switch {
                            objectName: "groupDiscoveryIneligibleDiscoverToggle_" + index
                            Layout.preferredWidth: 90
                            enabled: false
                            checked: root.hasId(root.discoverIds, modelData.group_id)
                            contentItem: Item {}
                            Accessible.name: qsTr("Discover in %1 is unavailable").arg(String(modelData.name || ""))
                            Accessible.description: root.reasonText(modelData.reason_code)
                            HoverToolTip { text: qsTr("This group cannot use group-scoped discovery; the reason is shown on the row") }
                        }
                        Switch {
                            objectName: "groupDiscoveryIneligibleAdvertiseToggle_" + index
                            Layout.preferredWidth: 90
                            enabled: false
                            checked: root.hasId(root.advertiseIds, modelData.group_id)
                            contentItem: Item {}
                            Accessible.name: qsTr("Announce in %1 is unavailable").arg(String(modelData.name || ""))
                            Accessible.description: root.reasonText(modelData.reason_code)
                            HoverToolTip { text: qsTr("This group cannot use group-scoped discovery; the reason is shown on the row") }
                        }
                        Button {
                            objectName: "groupDiscoveryIneligibleRemove_" + index
                            text: qsTr("Remove")
                            visible: root.hasSelected(modelData.group_id)
                            enabled: !root.busy
                            onClicked: root.removeIneligible(modelData.group_id)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusWarning }
                            contentItem: Label { text: parent.text; color: Theme.statusWarning; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                            Accessible.name: qsTr("Remove the saved group %1 from the discovery lists").arg(String(modelData.name || ""))
                            Accessible.description: qsTr("Deletes this ineligible saved group ID from both lists in the staged selection.")
                            HoverToolTip { text: qsTr("Remove this saved group ID from both discovery lists") }
                        }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: stateName
                        Accessible.description: stateHint
                    }
                }

                RowLayout {
                    Layout.topMargin: Theme.spaceSm
                    Layout.fillWidth: true
                    visible: root.staleRows.length > 0
                    spacing: Theme.spaceSm

                    Label {
                        objectName: "groupDiscoveryStaleHeader"
                        Layout.fillWidth: true
                        text: qsTr("Saved groups this peerpolisd does not list (%1)").arg(root.staleRows.length)
                        color: Theme.statusWarning
                        font.pixelSize: 10
                        font.bold: true
                        wrapMode: Text.Wrap
                    }
                    Button {
                        objectName: "groupDiscoveryRemoveAllStaleButton"
                        text: qsTr("Remove all")
                        enabled: !root.busy
                        onClicked: root.removeAllStale()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                        Accessible.name: qsTr("Remove all saved group IDs this peerpolisd does not list")
                        Accessible.description: qsTr("Deletes every unknown saved group ID from both lists in the staged selection.")
                        HoverToolTip { text: qsTr("Remove every saved group ID this peerpolisd does not list") }
                    }
                }

                Repeater {
                    model: root.staleRows

                    RowLayout {
                        required property var modelData
                        required property int index
                        objectName: "groupDiscoveryStaleRow_" + index
                        property bool hintStateBearing: true
                        readonly property string runtimeText: (root.channelsSupported
                            && String(modelData.runtime_state || "").length > 0)
                            ? root.runtimeBadgeText(modelData) + " · " + root.runtimeDetailText(modelData)
                            : ""
                        readonly property string stateHint: runtimeText.length > 0
                            ? runtimeText
                            : qsTr("This ID was saved earlier but is not one of your joined groups now. Remove it to stop sending it.")
                        readonly property string stateName: qsTr("Unknown saved group %1").arg(root.shortId(modelData.group_id))
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 0
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Unknown group · %1").arg(root.shortId(modelData.group_id))
                                color: Theme.statusWarning
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                                textFormat: Text.PlainText
                            }
                            Label {
                                objectName: "groupDiscoveryStaleRuntime_" + index
                                property bool hintStateBearing: true
                                readonly property string stateHint: root.runtimeStateHint(modelData)
                                readonly property string stateName: root.runtimeStateName(modelData)
                                Layout.fillWidth: true
                                visible: runtimeText.length > 0
                                text: runtimeText
                                color: root.runtimeBadgeColor(modelData)
                                font.pixelSize: 9
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                                HoverToolTip { text: root.runtimeTooltip(modelData) }
                                Accessible.role: Accessible.StaticText
                                Accessible.name: stateName
                                Accessible.description: stateHint
                            }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Saved in: %1. Remove it to stop sending this ID.").arg(root.staleFlags(modelData))
                                color: Theme.textMuted
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                                HoverToolTip { text: qsTr("Saved group ID that is no longer in this peerpolisd group list") }
                            }
                        }
                        Button {
                            objectName: "groupDiscoveryStaleRemove_" + index
                            text: qsTr("Remove")
                            enabled: !root.busy
                            onClicked: root.removeStale(modelData.group_id)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                            Accessible.name: qsTr("Remove saved group %1 from the discovery lists").arg(root.shortId(modelData.group_id))
                            Accessible.description: qsTr("Deletes this unknown saved group ID from both lists in the staged selection.")
                            HoverToolTip { text: qsTr("Remove this saved group ID from both discovery lists") }
                        }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: stateName
                        Accessible.description: stateHint
                    }
                }
            }
        }

        Label {
            objectName: "groupDiscoveryLimitNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("Each discovery list accepts at most %1 groups; the save is blocked while a list is over the limit").arg(root.maxGroups)
            readonly property string stateName: root.overLimit
                ? qsTr("Selection over the group limit")
                : (root.partialNotice.length > 0 ? qsTr("Selection stopped at the group limit") : qsTr("Selection within the group limit"))
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.limitText.length > 0
            text: root.limitText
            color: root.overLimit ? Theme.statusWarning : Theme.textSecondary
            font.pixelSize: 10
            wrapMode: Text.Wrap
            HoverToolTip { text: qsTr("Selection limit for each group discovery list") }
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint
        }

        Label {
            objectName: "groupDiscoveryDirtyNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("The staged group selection is not saved yet; Save or Cancel to finish")
            readonly property string stateName: qsTr("Group discovery selection has unsaved changes")
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.dirty
            text: qsTr("Unsaved changes")
            color: Theme.textSecondary
            font.pixelSize: 10
            HoverToolTip { text: qsTr("The staged group selection is not saved yet") }
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint
        }

        Label {
            objectName: "groupDiscoveryErrorNotice"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("The latest group discovery save or refresh failed; the staged selection was kept")
            readonly property string stateName: qsTr("Group discovery operation failed")
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.errorText.length > 0
            text: root.errorText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            HoverToolTip { text: qsTr("Latest group discovery save error") }
            Accessible.role: Accessible.StaticText
            Accessible.name: stateName
            Accessible.description: stateHint
        }

        Label {
            objectName: "groupDiscoveryBusyNotice"
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            visible: root.busy
            text: qsTr("Saving discovery preferences…")
            color: Theme.accent
            font.pixelSize: 10
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
        }

        RowLayout {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }
            Button {
                objectName: "groupDiscoveryCancelButton"
                text: qsTr("Cancel")
                enabled: !root.busy
                onClicked: root.close()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: 12; rightPadding: 12 }
                Accessible.name: qsTr("Cancel group discovery changes")
            }
            Button {
                objectName: "groupDiscoverySaveButton"
                text: qsTr("Save group discovery")
                enabled: root.canSave
                onClicked: root.save()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontSm; leftPadding: 12; rightPadding: 12 }
                Accessible.name: qsTr("Save the group discovery selection")
                Accessible.description: qsTr("Writes both group discovery lists and both global switches to peerpolisd.")
                HoverToolTip { text: qsTr("Save both group discovery lists to peerpolisd") }
            }
        }
    }
}
