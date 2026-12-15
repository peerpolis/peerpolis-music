import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: groupsView

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.daemonConnected
    readonly property bool narrowLayout: width < 820

    signal openSettings()
    signal joinPartyRequested(string groupId)

    property bool partyActive: false
    property string activePartyGroupId: ""

    property bool loading: false
    property string statusMessage: ""
    property bool statusIsError: false

    property var groupsList: []
    property string selectedGroupId: ""
    property var selectedGroup: null
    property var activeContract: null
    property double contractPoolCapBytes: 0
    property double contractPoolUsedBytes: 0
    property int contractLeaseCount: 0
    property var peerAccountingList: []
    property var leasesList: []
    property var shareMountsList: []
    property var membersList: []

    // Interactive pool donation slider value (GiB)
    property int sliderPoolCapGiB: 0

    // Invite dialog state
    property string generatedInviteToken: ""
    property double generatedInviteExpiresAt: 0

    // ShareMount add dialog state
    property string addSharePathInput: ""
    property string addShareTitleInput: ""
    property string addShareVisibility: "ISOLATED"
    property bool addShareProactiveSeed: false
    property bool acoustidScanning: false
    property var acoustidScanResult: null
    property string acoustidError: ""

    // Request IDs
    property string reqGroupsListId: ""
    property string reqGroupGetId: ""
    property string reqContractId: ""
    property string reqLeasesId: ""
    property string reqAccountingId: ""
    property string reqSharesId: ""
    property string reqMembersId: ""
    property string reqCreateGroupId: ""
    property string reqInviteId: ""
    property string reqJoinId: ""
    property string reqPoolCapId: ""
    property string reqAddShareId: ""
    property string reqRemoveShareId: ""
    property string reqRotateKeyId: ""
    property string reqAcoustidScanId: ""

    // UI Milestone 11 P2: Global Shared Folders (M12 contract, plan §8.5)
    // qmllint disable unqualified
    readonly property var globalShareCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool globalSharesProbed: !!globalShareCaps.probed
    readonly property bool globalSharesSupported: !!(globalShareCaps.global_shares && globalShareCaps.global_shares.supported)
    readonly property string globalSharesCapabilityMessage: {
        if (!hasBridge) return ""
        const msgs = coreBridge.daemonCapabilityMessages
        return msgs && msgs.global_shares ? msgs.global_shares : ""
    }
    // The gRPC address is the only locality signal this view receives; it mirrors the
    // Go guard (unix:// or loopback host). A tunneled daemon looks local, so every
    // string below says "the connected daemon" and never claims to verify the host.
    readonly property bool globalShareLocalDaemon: {
        if (!hasBridge) return true
        const addr = coreBridge.daemonAddr ? String(coreBridge.daemonAddr) : ""
        if (addr.length === 0) return true
        if (addr.indexOf("unix://") === 0) return true
        return addr.indexOf("127.0.0.1") >= 0 || addr.indexOf("[::1]") >= 0
            || addr.indexOf("::1") >= 0 || addr.indexOf("localhost") >= 0
    }
    // qmllint enable unqualified

    property var globalShares: []
    property var globalShareGroups: []
    property string selectedGlobalShareId: ""
    property string globalSharesMessage: ""
    property bool globalShareBusy: false
    property bool globalSharePreviewMode: false
    property var globalSharePreviewResult: ({})
    property string globalShareFormPath: ""
    property string globalShareFormTitle: ""
    property bool globalShareFormProactiveSeed: true
    property bool globalShareFormKeepManifests: false
    property string removeGlobalShareId: ""
    property bool globalShareCommitDone: false
    property bool globalSharesLoaded: false
    property int globalShareGroupsRevision: 0
    property string reqGlobalSharesListId: ""
    property string reqGlobalSharePreviewId: ""
    property string reqGlobalShareAddId: ""
    property string reqGlobalShareRemoveId: ""
    property string reqGlobalShareOverrideId: ""

    readonly property var globalSharePreviewGroups: globalSharePreviewResult && globalSharePreviewResult.groups ? globalSharePreviewResult.groups : []
    readonly property var globalShareWarnings: globalSharePreviewResult && globalSharePreviewResult.warnings ? globalSharePreviewResult.warnings : []
    readonly property var globalShareGroupsForSelectedGroup: {
        const out = []
        const groups = globalShareGroups || []
        for (let i = 0; i < groups.length; ++i) {
            if (groups[i] && groups[i].group_id === selectedGroupId) out.push(groups[i])
        }
        return out
    }

    readonly property bool selectedGroupLockedIsolated: {
        if (!selectedGroup) return true
        if (selectedGroup.tier === "GROUP_TIER_SELF") return true
        if (selectedGroup.visibility_locked_isolated !== undefined) {
            return !!selectedGroup.visibility_locked_isolated
        }
        if (activeContract && activeContract.allow_public_swarm_bridge !== undefined) {
            return !activeContract.allow_public_swarm_bridge
        }
        return !selectedGroup.allow_public_swarm_bridge && selectedGroup.tier !== "GROUP_TIER_PUBLIC"
    }

    readonly property var selectedGroupAllowedVisibilities: {
        if (!selectedGroup) return ["ISOLATED"]
        if (selectedGroup.allowed_visibilities && selectedGroup.allowed_visibilities.length > 0) {
            return selectedGroup.allowed_visibilities
        }
        if (selectedGroupLockedIsolated) return ["ISOLATED"]
        if (selectedGroup.tier === "GROUP_TIER_PUBLIC") return ["PUBLIC_OPEN", "ISOLATED"]
        return ["ISOLATED", "HYBRID_RECIPROCAL"]
    }

    readonly property string selectedGroupLockTooltip: {
        if (!selectedGroup) return ""
        if (selectedGroup.visibility_lock_reason && selectedGroup.visibility_lock_reason.length > 0) {
            return selectedGroup.visibility_lock_reason
        }
        if (selectedGroup.tier === "GROUP_TIER_SELF") {
            return qsTr("Tier 0 Self-Groups stay isolated permanently")
        }
        if (selectedGroupLockedIsolated) {
            return qsTr("Isolated by the active group contract")
        }
        return ""
    }

    function tierBadgeColor(tier) {
        switch (tier) {
        case "GROUP_TIER_SELF": return Theme.tierLocal
        case "GROUP_TIER_DYADIC": return Theme.tierPrivateGroup
        case "GROUP_TIER_PRIVATE": return Theme.tierPrivateGroup
        case "GROUP_TIER_PUBLIC": return Theme.tierPublicGroup
        default: return Theme.tierUnknown
        }
    }

    function leaseBadgeColor(label) {
        switch (label) {
        case "PROACTIVE_POOL": return Theme.accent
        case "REDUNDANCY_HEAL": return Theme.statusWarning
        case "CHANNEL_AUTO_SEED": return Theme.tierPublicGroup
        case "SELF_BACKUP": return Theme.tierPrivateGroup
        default: return Theme.textSecondary
        }
    }

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        loading = true
        reqGroupsListId = coreBridge.callAsyncParams("groups.list", {})
    }

    function selectGroup(groupObj) {
        if (!groupObj || !groupObj.group_id) return
        selectedGroupId = groupObj.group_id
        selectedGroup = groupObj
        var capBytes = groupObj.local_pool_cap_bytes ? Number(groupObj.local_pool_cap_bytes) : 0
        sliderPoolCapGiB = Math.max(0, Math.min(100, Math.round(capBytes / (1024 * 1024 * 1024))))
        refreshSelectedGroup()
    }

    function refreshSelectedGroup() {
        if (!hasBridge || !coreBridge.coreConnected || !daemonOnline || selectedGroupId.length === 0) return
        var params = { group_id: selectedGroupId }
        reqGroupGetId = coreBridge.callAsyncParams("groups.get", params)
        reqContractId = coreBridge.callAsyncParams("groups.contractStatus", params)
        reqLeasesId = coreBridge.callAsyncParams("groups.leases", params)
        reqAccountingId = coreBridge.callAsyncParams("groups.accounting", params)
        reqSharesId = coreBridge.callAsyncParams("shares.list", params)
        reqMembersId = coreBridge.callAsyncParams("groups.members", params)
    }

    function openAddShareDialog() {
        addSharePathInput = ""
        addShareTitleInput = ""
        addShareProactiveSeed = false
        acoustidScanning = false
        acoustidScanResult = null
        acoustidError = ""
        var allowed = selectedGroupAllowedVisibilities
        addShareVisibility = allowed.length > 0 ? allowed[0] : "ISOLATED"
        addShareDialog.open()
    }

    function scanShareFolderAcoustID() {
        var dir = addSharePathInput.trim()
        if (!hasBridge || !coreBridge.coreConnected || dir.length === 0 || acoustidScanning) return
        acoustidScanning = true
        acoustidError = ""
        acoustidScanResult = null
        reqAcoustidScanId = coreBridge.callAsyncParams("acoustid.scanFolder", { dir_path: dir })
    }

    // ---- Global Shared Folders (UI Milestone 11 P2) ----
    // qmllint disable unqualified
    function loadGlobalShares() {
        if (!hasBridge || !coreBridge.coreConnected || !globalSharesSupported) return
        globalShareBusy = true
        reqGlobalSharesListId = coreBridge.callAsyncParams("globalShares.list", {})
    }

    function openGlobalShareDialog() {
        globalShareFormPath = ""
        globalShareFormTitle = ""
        globalShareFormProactiveSeed = true
        globalShareFormKeepManifests = false
        globalSharePreviewMode = false
        globalSharePreviewResult = ({})
        globalShareCommitDone = false
        globalShareDialog.open()
    }

    function previewGlobalShare() {
        const path = globalShareFormPath.trim()
        if (!hasBridge || !coreBridge.coreConnected || path.length === 0 || globalShareBusy) return
        globalShareBusy = true
        globalShareCommitDone = false
        reqGlobalSharePreviewId = coreBridge.callAsyncParams("globalShares.preview", {
            local_path: path,
            title: globalShareFormTitle.trim(),
            request_proactive_seed: globalShareFormProactiveSeed
        })
    }

    function commitGlobalShare() {
        const path = globalShareFormPath.trim()
        if (!hasBridge || !coreBridge.coreConnected || path.length === 0 || globalShareBusy) return
        if (!globalShareLocalDaemon) {
            statusMessage = qsTr("Shared-folder paths belong to the connected daemon. Add is disabled for a remote daemon.")
            statusIsError = true
            return
        }
        globalShareBusy = true
        reqGlobalShareAddId = coreBridge.callAsyncParams("globalShares.add", {
            local_path: path,
            title: globalShareFormTitle.trim(),
            request_proactive_seed: globalShareFormProactiveSeed,
            skip_materialization: false
        })
    }

    function beginRemoveGlobalShare(globalShareId) {
        removeGlobalShareId = globalShareId
        globalShareFormKeepManifests = false
        removeGlobalShareDialog.open()
    }

    function removeGlobalShare(globalShareId, keepManifests) {
        if (!hasBridge || !coreBridge.coreConnected || globalShareBusy) return
        if (String(globalShareId || "").length === 0) return
        globalShareBusy = true
        reqGlobalShareRemoveId = coreBridge.callAsyncParams("globalShares.remove", {
            global_share_id: globalShareId,
            keep_manifests: !!keepManifests
        })
    }

    function setShareOverride(globalShareId, groupId, action) {
        if (!hasBridge || !coreBridge.coreConnected || globalShareBusy) return
        if (String(globalShareId || "").length === 0 || String(groupId || "").length === 0) return
        globalShareBusy = true
        reqGlobalShareOverrideId = coreBridge.callAsyncParams("globalShares.setOverride", {
            global_share_id: globalShareId,
            group_id: groupId,
            action: action
        })
    }

    function globalShareTitle(globalShareId) {
        const shares = globalShares || []
        for (let i = 0; i < shares.length; ++i) {
            if (shares[i] && shares[i].global_share_id === globalShareId) {
                return shares[i].title && shares[i].title.length > 0 ? shares[i].title : shares[i].local_path
            }
        }
        return ""
    }

    function globalShareExclusionCopy(reason) {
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

    // `preview` states are always PENDING; only enabled+exclusion_reason are a plan.
    function globalSharePlanText(groupState) {
        if (!groupState) return ""
        if (groupState.enabled) return qsTr("Will be included")
        return qsTr("Excluded — %1").arg(globalShareExclusionCopy(groupState.exclusion_reason))
    }

    function overrideIndexFor(groupState) {
        if (!groupState || !groupState.overridden) return 0
        return groupState.enabled ? 1 : 2
    }

    function overrideActionForIndex(index) {
        if (index === 1) return "ENABLE"
        if (index === 2) return "DISABLE"
        return "CLEAR"
    }

    // CoreBridge exposes only the error message (not the envelope code); mirror the Go
    // handler's remove_aborted detection so the "nothing was removed" copy is shown.
    function isRemoveAbortedError(message) {
        const m = String(message || "").toLowerCase()
        return m.indexOf("remove_aborted") >= 0 || m.indexOf("revoke") >= 0 || m.indexOf("manifest") >= 0
    }

    function replaceGroupInList(list, groupState) {
        const out = []
        const source = list || []
        for (let i = 0; i < source.length; ++i) {
            if (groupState && source[i] && source[i].global_share_id === groupState.global_share_id
                    && source[i].group_id === groupState.group_id) {
                out.push(groupState)
            } else {
                out.push(source[i])
            }
        }
        return out
    }
    // qmllint enable unqualified

    Component.onCompleted: {
        loadAll()
        if (globalSharesSupported) {
            loadGlobalShares()
        }
    }

    Connections {
        target: groupsView.hasBridge ? coreBridge : null

        function onDaemonStatusChanged() {
            if (!groupsView.hasBridge) return
            // qmllint disable unqualified
            if (!coreBridge.daemonConnected) {
            // qmllint enable unqualified
                groupsView.globalSharesLoaded = false
                return
            }
            if (groupsView.globalSharesSupported && !groupsView.globalSharesLoaded && !groupsView.globalShareBusy) {
                groupsView.loadGlobalShares()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === groupsView.reqGroupsListId && method === "groups.list") {
                groupsView.loading = false
                if (!ok) {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                    return
                }
                var list = data && data.groups ? data.groups : []
                groupsView.groupsList = list
                if (list.length === 0) {
                    groupsView.selectedGroupId = ""
                    groupsView.selectedGroup = null
                    groupsView.activeContract = null
                    groupsView.leasesList = []
                    groupsView.shareMountsList = []
                    groupsView.membersList = []
                    groupsView.peerAccountingList = []
                    return
                }
                var matched = null
                for (var i = 0; i < list.length; ++i) {
                    if (list[i].group_id === groupsView.selectedGroupId) {
                        matched = list[i]
                        break
                    }
                }
                groupsView.selectGroup(matched ? matched : list[0])
                return
            }

            if (requestId === groupsView.reqGroupGetId && method === "groups.get") {
                if (ok && data) {
                    if (data.group) {
                        groupsView.selectedGroup = data.group
                        var cap = data.group.local_pool_cap_bytes ? Number(data.group.local_pool_cap_bytes) : 0
                        groupsView.sliderPoolCapGiB = Math.max(0, Math.min(100, Math.round(cap / (1024 * 1024 * 1024))))
                    }
                    if (data.contract) {
                        groupsView.activeContract = data.contract
                    }
                }
                return
            }

            if (requestId === groupsView.reqContractId && method === "groups.contractStatus") {
                if (ok && data) {
                    if (data.contract) groupsView.activeContract = data.contract
                    groupsView.contractPoolCapBytes = data.local_pool_cap_bytes ? Number(data.local_pool_cap_bytes) : 0
                    groupsView.contractPoolUsedBytes = data.pool_used_bytes ? Number(data.pool_used_bytes) : 0
                    groupsView.contractLeaseCount = data.lease_count ? Number(data.lease_count) : 0
                    if (data.peer_accounting && data.peer_accounting.length > 0) {
                        groupsView.peerAccountingList = data.peer_accounting
                    }
                }
                return
            }

            if (requestId === groupsView.reqLeasesId && method === "groups.leases") {
                if (ok && data) {
                    groupsView.leasesList = data.leases ? data.leases : []
                }
                return
            }

            if (requestId === groupsView.reqAccountingId && method === "groups.accounting") {
                if (ok && data) {
                    groupsView.peerAccountingList = data.records ? data.records : []
                }
                return
            }

            if (requestId === groupsView.reqSharesId && method === "shares.list") {
                if (ok && data) {
                    groupsView.shareMountsList = data.mounts ? data.mounts : []
                }
                return
            }

            if (requestId === groupsView.reqMembersId && method === "groups.members") {
                if (ok && data) {
                    groupsView.membersList = data.members ? data.members : []
                }
                return
            }

            if (requestId === groupsView.reqCreateGroupId && method === "groups.create") {
                if (ok && data && data.group) {
                    groupsView.statusMessage = qsTr("Created group \"%1\".").arg(data.group.name)
                    groupsView.statusIsError = false
                    groupsView.selectedGroupId = data.group.group_id
                    groupsView.loadAll()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqInviteId && method === "groups.invite") {
                if (ok && data) {
                    groupsView.generatedInviteToken = data.invite_token ? data.invite_token : ""
                    groupsView.generatedInviteExpiresAt = data.expires_at ? Number(data.expires_at) : 0
                    inviteDialog.open()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqJoinId && method === "groups.join") {
                if (ok && data && data.group) {
                    groupsView.statusMessage = qsTr("Joined group \"%1\".").arg(data.group.name)
                    groupsView.statusIsError = false
                    groupsView.selectedGroupId = data.group.group_id
                    groupsView.loadAll()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqPoolCapId && method === "groups.setPoolCap") {
                if (ok && data) {
                    var reclaimed = data.reclaimed_bytes ? Number(data.reclaimed_bytes) : 0
                    groupsView.statusMessage = reclaimed > 0
                        ? qsTr("Updated collective pool donation (reclaimed %1).").arg(coreBridge.formatBytes(reclaimed))
                        : qsTr("Updated collective pool donation quota.")
                    groupsView.statusIsError = false
                    groupsView.loadAll()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqAddShareId && method === "shares.add") {
                if (ok) {
                    groupsView.statusMessage = qsTr("Mounted shared folder to group.")
                    groupsView.statusIsError = false
                    groupsView.refreshSelectedGroup()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqRemoveShareId && method === "shares.remove") {
                if (ok) {
                    groupsView.statusMessage = qsTr("Removed share mount.")
                    groupsView.statusIsError = false
                    groupsView.refreshSelectedGroup()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqRotateKeyId && method === "groups.rotateKey") {
                if (ok && data) {
                    groupsView.statusMessage = qsTr("Rotated group key to epoch %1 (%2 recipients sealed).")
                        .arg(data.new_key_epoch ? data.new_key_epoch : 0)
                        .arg(data.recipients_sealed ? data.recipients_sealed : 0)
                    groupsView.statusIsError = false
                    groupsView.loadAll()
                } else {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                }
                return
            }

            if (requestId === groupsView.reqAcoustidScanId && method === "acoustid.scanFolder") {
                groupsView.acoustidScanning = false
                if (!ok) {
                    groupsView.acoustidError = error || qsTr("AcoustID scan failed.")
                    return
                }
                groupsView.acoustidScanResult = data
                return
            }

            if (requestId === groupsView.reqGlobalSharesListId && method === "globalShares.list") {
                groupsView.globalShareBusy = false
                groupsView.reqGlobalSharesListId = ""
                if (!ok) {
                    groupsView.globalSharesMessage = error
                    return
                }
                groupsView.globalShares = data && data.shares ? data.shares : []
                groupsView.globalShareGroups = data && data.groups ? data.groups : []
                groupsView.globalSharesMessage = data && data.message ? data.message : ""
                groupsView.globalSharesLoaded = true
                groupsView.globalShareGroupsRevision += 1
                return
            }

            if (requestId === groupsView.reqGlobalSharePreviewId && method === "globalShares.preview") {
                groupsView.globalShareBusy = false
                groupsView.reqGlobalSharePreviewId = ""
                if (!ok) {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                    return
                }
                groupsView.globalSharePreviewResult = data ? data : ({})
                groupsView.globalSharePreviewMode = true
                groupsView.globalShareCommitDone = false
                return
            }

            if (requestId === groupsView.reqGlobalShareAddId && method === "globalShares.add") {
                groupsView.globalShareBusy = false
                groupsView.reqGlobalShareAddId = ""
                if (!ok) {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                    return
                }
                groupsView.globalSharePreviewResult = data ? data : ({})
                groupsView.globalShareCommitDone = true
                if (data && data.share && data.share.global_share_id) {
                    groupsView.selectedGlobalShareId = data.share.global_share_id
                }
                groupsView.statusMessage = data && data.timed_out
                    ? qsTr("Folder added. Indexing is still running; the list refreshes automatically.")
                    : qsTr("Global shared folder added.")
                groupsView.statusIsError = false
                groupsView.loadGlobalShares()
                groupsView.refreshSelectedGroup()
                return
            }

            if (requestId === groupsView.reqGlobalShareRemoveId && method === "globalShares.remove") {
                groupsView.globalShareBusy = false
                groupsView.reqGlobalShareRemoveId = ""
                removeGlobalShareDialog.close()
                if (!ok) {
                    groupsView.statusMessage = groupsView.isRemoveAbortedError(error)
                        ? qsTr("Removal was cancelled because a group manifest could not be revoked. Nothing was removed. Refresh and retry; if it persists, check the group's state.")
                        : error
                    groupsView.statusIsError = true
                    return
                }
                const revoked = data && data.revoked_group_count !== undefined ? Number(data.revoked_group_count) : 0
                groupsView.statusMessage = qsTr("Removed global shared folder (%1 group manifests revoked).").arg(revoked)
                groupsView.statusIsError = false
                groupsView.selectedGlobalShareId = ""
                groupsView.loadGlobalShares()
                groupsView.refreshSelectedGroup()
                return
            }

            if (requestId === groupsView.reqGlobalShareOverrideId && method === "globalShares.setOverride") {
                groupsView.globalShareBusy = false
                groupsView.reqGlobalShareOverrideId = ""
                if (!ok) {
                    groupsView.statusMessage = error
                    groupsView.statusIsError = true
                    return
                }
                if (data && data.group) {
                    groupsView.globalShareGroups = groupsView.replaceGroupInList(groupsView.globalShareGroups, data.group)
                    const updatedPreview = Object.assign({}, groupsView.globalSharePreviewResult)
                    updatedPreview.groups = groupsView.replaceGroupInList(updatedPreview.groups, data.group)
                    groupsView.globalSharePreviewResult = updatedPreview
                    groupsView.globalShareGroupsRevision += 1
                }
                groupsView.statusMessage = qsTr("Group share override updated.")
                groupsView.statusIsError = false
                groupsView.loadGlobalShares()
                groupsView.refreshSelectedGroup()
                return
            }
        }
    }

    // Native FolderDialog for ShareMounts
    FolderDialog {
        id: shareFolderDialog
        title: qsTr("Select Folder to Share with Group")
        onAccepted: {
            if (groupsView.hasBridge) {
                groupsView.addSharePathInput = coreBridge.toLocalPath(selectedFolder)
            }
        }
    }

    // Native FolderDialog for the global shared folder wizard (hidden on remote daemons).
    FolderDialog {
        id: globalShareFolderDialog
        title: qsTr("Select Folder to Share Globally")
        onAccepted: {
            // qmllint disable unqualified
            if (groupsView.hasBridge) {
                groupsView.globalShareFormPath = coreBridge.toLocalPath(selectedFolder)
            }
            // qmllint enable unqualified
        }
    }

    // Two-step global shared folder wizard: preview (plan) → add (materialize).
    // qmllint disable unqualified
    Dialog {
        id: globalShareDialog
        objectName: "globalShareAddDialog"
        title: qsTr("Add Global Shared Folder")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 560)
        closePolicy: Popup.CloseOnEscape

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            // Step 1: path + metadata, then Preview.
            ColumnLayout {
                visible: !groupsView.globalSharePreviewMode
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Index a folder on the connected daemon as a global shared folder. It is materialized in every eligible group, so indexing can take a while. Public groups stay off until you explicitly opt in.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    TextField {
                        id: globalSharePathField
                        objectName: "globalSharePathField"
                        Accessible.name: qsTr("Global folder path")
                        Accessible.description: qsTr("Absolute path on the connected daemon; shared with every eligible group")
                        Layout.fillWidth: true
                        text: groupsView.globalShareFormPath
                        onTextEdited: groupsView.globalShareFormPath = text
                        placeholderText: qsTr("/path/to/music/folder")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Button {
                        id: globalShareBrowseBtn
                        objectName: "globalShareBrowseButton"
                        visible: groupsView.globalShareLocalDaemon
                        enabled: groupsView.globalShareLocalDaemon && !groupsView.globalShareBusy
                        text: qsTr("Browse...")
                        Accessible.description: qsTr("Chooses a folder on the connected daemon; nothing is shared until you add it")
                        onClicked: globalShareFolderDialog.open()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: globalShareBrowseBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }
                }

                TextField {
                    id: globalShareTitleField
                    objectName: "globalShareTitleField"
                    Accessible.name: qsTr("Global folder display title")
                    Accessible.description: qsTr("Optional title shown for this folder in every group")
                    Layout.fillWidth: true
                    text: groupsView.globalShareFormTitle
                    onTextEdited: groupsView.globalShareFormTitle = text
                    placeholderText: qsTr("Optional display title")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                CheckBox {
                    id: globalShareProactiveCheck
                    objectName: "globalShareProactiveSeedCheckbox"
                    Accessible.description: qsTr("Requests proactive seeding of this folder in each eligible group's pool")
                    checked: groupsView.globalShareFormProactiveSeed
                    onToggled: groupsView.globalShareFormProactiveSeed = checked
                    text: qsTr("Request proactive seeding in each group's Collective Storage Pool")
                    contentItem: Label {
                        text: globalShareProactiveCheck.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: globalShareProactiveCheck.indicator.width + globalShareProactiveCheck.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: !groupsView.globalShareLocalDaemon
                    text: qsTr("Shared-folder paths belong to the connected daemon. The folder picker is hidden and adding is disabled for this daemon; typed paths and Preview stay available.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Item { Layout.fillWidth: true }

                    Button {
                        id: globalShareCancelBtn1
                        objectName: "globalShareCancelButton"
                        text: qsTr("Cancel")
                        onClicked: globalShareDialog.close()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: globalShareCancelBtn1.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        id: globalSharePreviewBtn
                        objectName: "globalSharePreviewButton"
                        enabled: groupsView.globalShareFormPath.trim().length > 0 && !groupsView.globalShareBusy && groupsView.hasBridge
                        text: qsTr("Preview")
                        Accessible.description: qsTr("Indexes the folder without persisting anything; no group is changed")
                        HoverToolTip { text: qsTr("Preview how this folder will be shared across groups") }
                        onClicked: groupsView.previewGlobalShare()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label { text: globalSharePreviewBtn.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 14; rightPadding: 14 }
                    }
                }
            }

            // Step 2: planned-outcome table (preview) or persisted result (after add).
            ColumnLayout {
                visible: groupsView.globalSharePreviewMode
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        objectName: "globalSharePreviewHeading"
                        Layout.fillWidth: true
                        text: groupsView.globalShareCommitDone
                            ? qsTr("Added (persisted)")
                            : qsTr("Planned (not persisted)")
                        color: groupsView.globalShareCommitDone ? Theme.accent : Theme.statusWarning
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    Label {
                        objectName: "globalShareBusyLabel"
                        visible: groupsView.globalShareBusy && !groupsView.globalShareCommitDone
                        text: qsTr("Indexing %1 groups…").arg(groupsView.globalSharePreviewGroups.length)
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                    }
                }

                ScrollView {
                    objectName: "globalSharePreviewTable"
                    Layout.fillWidth: true
                    Layout.preferredHeight: Math.min(240, Math.max(60, globalSharePreviewCol.implicitHeight))
                    contentWidth: availableWidth
                    clip: true

                    ColumnLayout {
                        id: globalSharePreviewCol
                        width: parent.width
                        spacing: 2

                        Repeater {
                            model: groupsView.globalSharePreviewGroups

                            delegate: Rectangle {
                                id: globalSharePreviewRow
                                required property var modelData
                                Layout.fillWidth: true
                                implicitHeight: globalSharePreviewRowLayout.implicitHeight + Theme.spaceXs * 2
                                radius: Theme.radiusSm
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                RowLayout {
                                    id: globalSharePreviewRowLayout
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceXs
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.fillWidth: true
                                        text: globalSharePreviewRow.modelData.group_name && globalSharePreviewRow.modelData.group_name.length > 0
                                            ? globalSharePreviewRow.modelData.group_name
                                            : globalSharePreviewRow.modelData.group_id
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        text: globalSharePreviewRow.modelData.tier || ""
                                        color: Theme.textMuted
                                        font.pixelSize: 10
                                    }

                                    Label {
                                        objectName: "globalSharePreviewOutcome"
                                        Layout.preferredWidth: 230
                                        text: groupsView.globalSharePlanText(globalSharePreviewRow.modelData)
                                        color: globalSharePreviewRow.modelData.enabled ? Theme.accent : Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        wrapMode: Text.Wrap
                                    }

                                    Button {
                                        id: globalShareForceOnBtn
                                        objectName: "globalShareForceOnButton"
                                        visible: groupsView.globalShareCommitDone
                                            && globalSharePreviewRow.modelData.tier === "PUBLIC"
                                            && !globalSharePreviewRow.modelData.enabled
                                        enabled: !groupsView.globalShareBusy
                                        text: qsTr("Force on in this group")
                                        Accessible.name: qsTr("Force global folder on in this group")
                                        Accessible.description: qsTr("Overrides the exclusion so this group receives the folder")
                                        onClicked: groupsView.setShareOverride(globalSharePreviewRow.modelData.global_share_id,
                                                                               globalSharePreviewRow.modelData.group_id, "ENABLE")
                                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                        contentItem: Label { text: globalShareForceOnBtn.text; color: Theme.accent; font.bold: true; font.pixelSize: 10; leftPadding: 10; rightPadding: 10 }
                                        HoverToolTip { text: qsTr("Share this folder in this group even if it is excluded") }
                                    }
                                }
                            }
                        }

                        Label {
                            visible: groupsView.globalSharePreviewGroups.length === 0
                            Layout.fillWidth: true
                            text: qsTr("No eligible groups were returned for this folder.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }
                }

                Repeater {
                    model: groupsView.globalShareWarnings
                    delegate: RowLayout {
                        required property var modelData
                        Layout.fillWidth: true
                        spacing: 4
                        Icon {
                            name: "warning"
                            size: Theme.iconXs
                            color: Theme.statusWarning
                        }
                        Label {
                            Layout.fillWidth: true
                            text: modelData
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: !groupsView.globalShareCommitDone
                    text: qsTr("Materializing indexes this folder in every eligible group and can take a while. Nothing is persisted until you add the folder.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    visible: !groupsView.globalShareLocalDaemon
                    text: qsTr("Shared-folder paths belong to the connected daemon. Adding is disabled for this daemon; Preview and typed paths stay available.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Item { Layout.fillWidth: true }

                    Button {
                        id: globalShareBackBtn
                        objectName: "globalShareBackButton"
                        visible: !groupsView.globalShareCommitDone
                        enabled: !groupsView.globalShareBusy
                        text: qsTr("Back")
                        onClicked: groupsView.globalSharePreviewMode = false
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: globalShareBackBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        id: globalShareCancelBtn2
                        objectName: "globalShareDoneButton"
                        text: groupsView.globalShareCommitDone ? qsTr("Done") : qsTr("Cancel")
                        onClicked: globalShareDialog.close()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: globalShareCancelBtn2.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        id: globalShareAddBtn
                        objectName: "globalShareAddButton"
                        visible: !groupsView.globalShareCommitDone
                        enabled: !groupsView.globalShareBusy && groupsView.globalShareLocalDaemon
                            && groupsView.globalShareFormPath.trim().length > 0
                        text: qsTr("Add folder")
                        Accessible.description: qsTr("Indexes this folder in every eligible group and persists it for all of them")
                        HoverToolTip { text: qsTr("Add this folder to every eligible group") }
                        onClicked: groupsView.commitGlobalShare()
                        background: Rectangle { radius: Theme.radiusPill; color: globalShareAddBtn.enabled ? Theme.accent : Theme.bgElevated; border.color: globalShareAddBtn.enabled ? Theme.accent : Theme.borderSubtle }
                        contentItem: Label { text: globalShareAddBtn.text; color: globalShareAddBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 14; rightPadding: 14 }
                    }
                }
            }
        }

        onClosed: {
            groupsView.globalSharePreviewMode = false
            groupsView.globalSharePreviewResult = ({})
            groupsView.globalShareCommitDone = false
        }
    }

    // Global shared folder removal confirmation (removal affects every group).
    Dialog {
        id: removeGlobalShareDialog
        objectName: "globalShareRemoveDialog"
        title: qsTr("Remove Global Shared Folder")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 520)

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("Removing a global shared folder affects every group. The daemon revokes the group catalog manifests first; if one cannot be revoked, nothing is removed.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            CheckBox {
                id: keepManifestsCheck
                objectName: "globalShareKeepManifestsCheckbox"
                Accessible.description: qsTr("Keeps group catalog entries that point at content this client stops seeding")
                checked: groupsView.globalShareFormKeepManifests
                onToggled: groupsView.globalShareFormKeepManifests = checked
                text: qsTr("Keep group catalog manifests")
                contentItem: Label {
                    text: keepManifestsCheck.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    leftPadding: keepManifestsCheck.indicator.width + keepManifestsCheck.spacing
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                }
            }

            Label {
                Layout.fillWidth: true
                visible: groupsView.globalShareFormKeepManifests
                text: qsTr("Keeping manifests leaves group catalog entries pointing at content this client will stop seeding. Only do this if another member seeds it.")
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Item { Layout.fillWidth: true }

                Button {
                    id: removeGlobalShareCancelBtn
                    objectName: "globalShareRemoveCancelButton"
                    text: qsTr("Cancel")
                    onClicked: removeGlobalShareDialog.close()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: removeGlobalShareCancelBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }

                Button {
                    id: removeGlobalShareConfirmBtn
                    objectName: "globalShareRemoveConfirmButton"
                    enabled: !groupsView.globalShareBusy
                    text: qsTr("Remove")
                    Accessible.description: qsTr("Removes the folder for every group; group catalog manifests are revoked first")
                    HoverToolTip { text: qsTr("Remove this global folder from every group") }
                    onClicked: groupsView.removeGlobalShare(groupsView.removeGlobalShareId,
                                                           groupsView.globalShareFormKeepManifests)
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                    contentItem: Label { text: removeGlobalShareConfirmBtn.text; color: Theme.statusError; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 14; rightPadding: 14 }
                }
            }
        }
    }

    // qmllint enable unqualified

    // Core M12 emits no global-share events; the client mandates a 20 s refresh.
    Timer {
        objectName: "globalSharesRefreshTimer"
        interval: 20000
        repeat: true
        running: groupsView.visible && !groupsView.globalShareBusy && groupsView.globalSharesSupported
        onTriggered: groupsView.loadGlobalShares()
    }

    // Create Group Dialog
    Dialog {
        id: createGroupDialog
        title: qsTr("Create PeerPolis Group")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 460)
        standardButtons: Dialog.Ok | Dialog.Cancel

        property string groupTier: "GROUP_TIER_PRIVATE"
        property bool allowBridge: false
        property string defaultVis: "ISOLATED"
        property int initPoolGiB: 2

        readonly property bool isSelfTier: groupTier === "GROUP_TIER_SELF"
        readonly property bool isPublicTier: groupTier === "GROUP_TIER_PUBLIC"
        readonly property var validVisOptions: {
            if (isSelfTier) return ["ISOLATED"]
            if (isPublicTier) return ["PUBLIC_OPEN", "ISOLATED"]
            if (allowBridge) return ["ISOLATED", "HYBRID_RECIPROCAL"]
            return ["ISOLATED"]
        }

        function syncVisibilityConstraints() {
            if (isSelfTier) {
                allowBridge = false
                defaultVis = "ISOLATED"
            } else if (isPublicTier) {
                allowBridge = true
                if (defaultVis !== "PUBLIC_OPEN" && defaultVis !== "ISOLATED") {
                    defaultVis = "PUBLIC_OPEN"
                }
            } else if (!allowBridge) {
                defaultVis = "ISOLATED"
            } else if (defaultVis === "PUBLIC_OPEN") {
                defaultVis = "HYBRID_RECIPROCAL"
            }
        }

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            TextField {
                id: createGrpNameField
                objectName: "createGroupNameField"
                Layout.fillWidth: true
                Accessible.name: qsTr("Group name")
                placeholderText: qsTr("Group name (e.g. Vinyl Collective)")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 130
                    text: qsTr("Trust Circle Tier:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: createTierCombo
                    objectName: "createGroupTierCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Trust Circle tier")
                    model: [
                        { key: "GROUP_TIER_SELF", label: qsTr("Self / Tier 0 (Own Devices Only)") },
                        { key: "GROUP_TIER_DYADIC", label: qsTr("Dyadic / Tier 1 (1-to-1)") },
                        { key: "GROUP_TIER_PRIVATE", label: qsTr("Private / Tier N (Invite-Only)") },
                        { key: "GROUP_TIER_PUBLIC", label: qsTr("Public (Open Network)") }
                    ]
                    textRole: "label"
                    currentIndex: 2
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < model.length) {
                            createGroupDialog.groupTier = model[idx].key
                            createGroupDialog.syncVisibilityConstraints()
                        }
                    }
                }
            }

            CheckBox {
                id: createBridgeCheck
                objectName: "createGroupBridgeCheckbox"
                readonly property string bridgeReason: createGroupDialog.isSelfTier
                    ? qsTr("Tier 0 Self-Groups always stay isolated")
                    : qsTr("Public groups always join the open reciprocal swarm")
                Layout.fillWidth: true
                checked: createGroupDialog.isSelfTier ? false : createGroupDialog.allowBridge
                enabled: !createGroupDialog.isSelfTier && !createGroupDialog.isPublicTier
                text: qsTr("Allow Public Swarm Bridge (HYBRID_RECIPROCAL)")
                Accessible.name: text
                Accessible.description: createBridgeCheck.enabled ? "" : createBridgeCheck.bridgeReason
                onToggled: {
                    createGroupDialog.allowBridge = checked
                    createGroupDialog.syncVisibilityConstraints()
                }
                contentItem: Label {
                    text: createBridgeCheck.text
                    color: createBridgeCheck.enabled ? Theme.textPrimary : Theme.textMuted
                    font.pixelSize: Theme.fontSm
                    leftPadding: createBridgeCheck.indicator.width + createBridgeCheck.spacing
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                }
                HoverToolTip {
                    text: createBridgeCheck.bridgeReason
                    tooltipEnabled: !createBridgeCheck.enabled
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 130
                    text: qsTr("Default Visibility:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: createVisCombo
                    objectName: "createGroupVisibilityCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Default visibility")
                    model: createGroupDialog.validVisOptions
                    enabled: createGroupDialog.validVisOptions.length > 1
                    currentIndex: Math.max(0, createGroupDialog.validVisOptions.indexOf(createGroupDialog.defaultVis))
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < createGroupDialog.validVisOptions.length) {
                            createGroupDialog.defaultVis = createGroupDialog.validVisOptions[idx]
                        }
                    }
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 4

                RowLayout {
                    Layout.fillWidth: true
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Initial Collective Pool Donation:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }
                    Label {
                        text: createGroupDialog.initPoolGiB + " GiB"
                        color: Theme.accent
                        font.bold: true
                        font.pixelSize: Theme.fontSm
                    }
                }

                Slider {
                    objectName: "createGroupPoolSlider"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Initial Collective Pool donation in gigabytes")
                    from: 0
                    to: 50
                    stepSize: 1
                    value: createGroupDialog.initPoolGiB
                    onMoved: createGroupDialog.initPoolGiB = Math.round(value)
                }
            }
        }

        onAccepted: {
            var n = createGrpNameField.text.trim()
            if (n.length === 0 || !groupsView.hasBridge) return
            groupsView.reqCreateGroupId = coreBridge.callAsyncParams("groups.create", {
                name: n,
                tier: createGroupDialog.groupTier,
                allow_public_swarm_bridge: createGroupDialog.isSelfTier ? false : createGroupDialog.allowBridge,
                default_swarm_visibility: createGroupDialog.defaultVis,
                local_pool_cap_bytes: createGroupDialog.initPoolGiB * 1024 * 1024 * 1024
            })
            createGrpNameField.text = ""
        }
    }

    // Invite Token Dialog
    Dialog {
        id: inviteDialog
        title: qsTr("Group Invite Token")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 480)
        standardButtons: Dialog.Close

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            Label {
                Layout.fillWidth: true
                text: groupsView.selectedGroup
                    ? qsTr("Share this invite token privately to add a member to \"%1\".").arg(groupsView.selectedGroup.name)
                    : qsTr("Share this invite token privately.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            TextArea {
                objectName: "groupsInviteTokenArea"
                Accessible.name: qsTr("Generated group invite token")
                Accessible.description: qsTr("Anyone with this token can join the group; share it only with intended members")
                Layout.fillWidth: true
                implicitHeight: 96
                readOnly: true
                selectByMouse: true
                wrapMode: TextEdit.WrapAnywhere
                text: groupsView.generatedInviteToken
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: groupsView.generatedInviteExpiresAt > 0 && groupsView.hasBridge
                        ? qsTr("Expires: %1").arg(coreBridge.formatUnixTimestamp(groupsView.generatedInviteExpiresAt))
                        : ""
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }

                Button {
                    id: copyInviteBtn
                    objectName: "copyInviteTokenButton"
                    text: qsTr("Copy Token")
                    Accessible.name: qsTr("Copy invite token")
                    Accessible.description: qsTr("Anyone with this token can join the group until it expires")
                    HoverToolTip { text: qsTr("Copy the invite token to the clipboard") }
                    enabled: groupsView.generatedInviteToken.length > 0
                    onClicked: {
                        if (groupsView.hasBridge && coreBridge.copyToClipboard(groupsView.generatedInviteToken)) {
                            groupsView.statusMessage = qsTr("Invite token copied to clipboard.")
                            groupsView.statusIsError = false
                        }
                    }
                    background: Rectangle { radius: Theme.radiusPill; color: copyInviteBtn.hovered ? Theme.accentHover : Theme.accent }
                    contentItem: Label { text: copyInviteBtn.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                }
            }
        }
    }

    // Join Group Dialog
    Dialog {
        id: joinGroupDialog
        title: qsTr("Join PeerPolis Group")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 460)
        standardButtons: Dialog.Ok | Dialog.Cancel

        property bool joinPublicMode: false

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            CheckBox {
                id: joinPublicCheck
                objectName: "joinPublicGroupCheckbox"
                Accessible.description: qsTr("Joins the canonical public group without an invite token; membership is public")
                checked: joinGroupDialog.joinPublicMode
                text: qsTr("Join canonical PeerPolis Public Group (no invite token needed)")
                onToggled: joinGroupDialog.joinPublicMode = checked
                contentItem: Label {
                    text: joinPublicCheck.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    leftPadding: joinPublicCheck.indicator.width + joinPublicCheck.spacing
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                }
            }

            TextArea {
                id: joinTokenField
                objectName: "joinGroupTokenField"
                visible: !joinGroupDialog.joinPublicMode
                Layout.fillWidth: true
                implicitHeight: 90
                Accessible.name: qsTr("Invite token")
                Accessible.description: qsTr("Token from a group admin; it is sent to the connected daemon when you join")
                placeholderText: qsTr("Paste PeerPolis invite token...")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                wrapMode: TextEdit.WrapAnywhere
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: joinBootstrapField
                objectName: "joinGroupBootstrapField"
                visible: joinGroupDialog.joinPublicMode
                Layout.fillWidth: true
                readonly property string bootstrapHint: qsTr("Comma-separated peer addresses used to find the group")
                Accessible.name: qsTr("Bootstrap peer addresses")
                Accessible.description: bootstrapHint
                placeholderText: qsTr("Optional bootstrap peer addresses (comma-separated)")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                HoverToolTip { text: joinBootstrapField.bootstrapHint }
            }
        }

        onAccepted: {
            if (!groupsView.hasBridge) return
            if (joinGroupDialog.joinPublicMode) {
                var rawAddrs = joinBootstrapField.text.split(",")
                var cleaned = []
                for (var i = 0; i < rawAddrs.length; ++i) {
                    var a = rawAddrs[i].trim()
                    if (a.length > 0) cleaned.push(a)
                }
                groupsView.reqJoinId = coreBridge.callAsyncParams("groups.join", {
                    public_group: true,
                    bootstrap_addrs: cleaned
                })
                joinBootstrapField.text = ""
            } else {
                var tok = joinTokenField.text.trim()
                if (tok.length === 0) return
                groupsView.reqJoinId = coreBridge.callAsyncParams("groups.join", {
                    invite_token: tok
                })
                joinTokenField.text = ""
            }
        }
    }

    // Add ShareMount Dialog
    Dialog {
        id: addShareDialog
        title: qsTr("Mount Shared Folder")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 480)
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    objectName: "addSharePathField"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Folder path")
                    Accessible.description: qsTr("Absolute path on the connected daemon; it is shared with this group only")
                    text: groupsView.addSharePathInput
                    onTextEdited: groupsView.addSharePathInput = text
                    placeholderText: qsTr("/path/to/music/folder")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                Button {
                    objectName: "addShareBrowseButton"
                    text: qsTr("Browse...")
                    onClicked: shareFolderDialog.open()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }
            }

            // Optional AcoustID / Chromaprint Tag Enricher Preview
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Button {
                    id: grpAcoustidBtn
                    objectName: "addShareIdentifyTagsButton"
                    enabled: groupsView.addSharePathInput.trim().length > 0 && !groupsView.acoustidScanning && groupsView.hasBridge && coreBridge.coreConnected
                    text: groupsView.acoustidScanning ? qsTr("Scanning Audio...") : qsTr("Identify Tags (AcoustID)")
                    onClicked: groupsView.scanShareFolderAcoustID()
                    HoverToolTip { text: qsTr("Scan this folder with AcoustID to fill missing tags") }
                    Accessible.description: qsTr("Runs a local Chromaprint scan; only fingerprints are sent, never audio")
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: grpAcoustidBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: grpAcoustidBtn.enabled ? Theme.accent : Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: grpAcoustidBtn.text
                        color: grpAcoustidBtn.enabled ? Theme.accent : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: 12; rightPadding: 12
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: groupsView.acoustidScanResult !== null || groupsView.acoustidError.length > 0
                    text: {
                        if (groupsView.acoustidError.length > 0) return groupsView.acoustidError
                        var r = groupsView.acoustidScanResult
                        if (!r) return ""
                        if (r.warning && r.warning.length > 0) return r.warning
                        if (r.message && r.message.length > 0 && Number(r.total_files || 0) === 0) return r.message
                        return qsTr("Matched %1 / %2 audio files").arg(Number(r.matched_count || 0)).arg(Number(r.total_files || 0))
                    }
                    color: groupsView.acoustidError.length > 0 ? Theme.statusError : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            Rectangle {
                visible: groupsView.acoustidScanResult && groupsView.acoustidScanResult.files && groupsView.acoustidScanResult.files.length > 0
                Layout.fillWidth: true
                implicitHeight: Math.min(130, grpAcoustidCol.implicitHeight + 12)
                radius: Theme.radiusSm
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                clip: true

                ScrollView {
                    anchors.fill: parent
                    anchors.margins: 6
                    contentWidth: availableWidth

                    ColumnLayout {
                        id: grpAcoustidCol
                        width: parent.width
                        spacing: 4

                        Repeater {
                            model: groupsView.acoustidScanResult && groupsView.acoustidScanResult.files ? groupsView.acoustidScanResult.files : []
                            delegate: Label {
                                required property var modelData
                                Layout.fillWidth: true
                                text: modelData.matched
                                    ? qsTr("✓ %1 → %2 — %3 (MBID %4 • %5%)")
                                        .arg(modelData.relative_path || modelData.file_path || "")
                                        .arg(modelData.artist_name || "")
                                        .arg(modelData.title || "")
                                        .arg((modelData.recording_mbid || "").slice(0, 8))
                                        .arg(Math.round(Number(modelData.confidence || 0) * 100))
                                    : qsTr("• %1: %2").arg(modelData.relative_path || modelData.file_path || "").arg(modelData.error || qsTr("no match"))
                                color: modelData.matched ? Theme.accent : Theme.textMuted
                                font.pixelSize: 11
                                elide: Text.ElideRight
                            }
                        }
                    }
                }
            }

            TextField {
                objectName: "addShareTitleField"
                Layout.fillWidth: true
                Accessible.name: qsTr("Share title")
                Accessible.description: qsTr("Optional title shown for this shared folder in this group")
                text: groupsView.addShareTitleInput
                onTextEdited: groupsView.addShareTitleInput = text
                placeholderText: qsTr("Optional share title")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 120
                    text: qsTr("Swarm Visibility:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: shareVisCombo
                    objectName: "addShareVisibilityCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Swarm visibility")
                    Accessible.description: groupsView.selectedGroupLockTooltip
                    model: groupsView.selectedGroupAllowedVisibilities
                    enabled: !groupsView.selectedGroupLockedIsolated && groupsView.selectedGroupAllowedVisibilities.length > 1
                    currentIndex: Math.max(0, groupsView.selectedGroupAllowedVisibilities.indexOf(groupsView.addShareVisibility))
                    HoverToolTip {
                        text: groupsView.selectedGroupLockTooltip
                        tooltipEnabled: !shareVisCombo.enabled && groupsView.selectedGroupLockTooltip.length > 0
                    }
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < groupsView.selectedGroupAllowedVisibilities.length) {
                            groupsView.addShareVisibility = groupsView.selectedGroupAllowedVisibilities[idx]
                        }
                    }
                }
            }

            RowLayout {
                visible: groupsView.selectedGroupLockedIsolated && groupsView.selectedGroupLockTooltip.length > 0
                Layout.fillWidth: true
                spacing: 4
                Icon {
                    name: "lock"
                    size: Theme.iconXs
                    color: Theme.visibilityIsolated
                }
                Label {
                    Layout.fillWidth: true
                    text: groupsView.selectedGroupLockTooltip
                    color: Theme.visibilityIsolated
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            CheckBox {
                id: shareProactiveCheck
                objectName: "addShareProactiveSeedCheckbox"
                Accessible.description: qsTr("Asks group members to seed this folder from their collective storage")
                checked: groupsView.addShareProactiveSeed
                onToggled: groupsView.addShareProactiveSeed = checked
                text: qsTr("Request proactive seeding in group's Collective Storage Pool (Push-to-Pool)")
                contentItem: Label {
                    text: shareProactiveCheck.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    leftPadding: shareProactiveCheck.indicator.width + shareProactiveCheck.spacing
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                }
            }
        }

        onAccepted: {
            var p = groupsView.addSharePathInput.trim()
            if (p.length === 0 || !groupsView.hasBridge || groupsView.selectedGroupId.length === 0) return
            groupsView.reqAddShareId = coreBridge.callAsyncParams("shares.add", {
                group_id: groupsView.selectedGroupId,
                local_path: p,
                title: groupsView.addShareTitleInput.trim(),
                swarm_visibility: groupsView.selectedGroupLockedIsolated ? "ISOLATED" : groupsView.addShareVisibility,
                request_proactive_seed: groupsView.addShareProactiveSeed
            })
        }
    }

    // Rotate Group Key Dialog
    Dialog {
        id: rotateKeyDialog
        title: qsTr("Rotate Group Key")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(groupsView.width - 32, 420)
        standardButtons: Dialog.Ok | Dialog.Cancel

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("Generates a new XChaCha20-Poly1305 GroupSecret (epoch + 1) and distributes it to remaining members.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            TextField {
                id: revokeMemberField
                objectName: "rotateKeyRevokeMemberField"
                Layout.fillWidth: true
                Accessible.name: qsTr("Optional user ID to expel on key rotation")
                Accessible.description: qsTr("Optional user ID removed from the group when the new key is distributed")
                placeholderText: qsTr("Optional UserID to expel on key rotation")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            if (!groupsView.hasBridge || groupsView.selectedGroupId.length === 0) return
            groupsView.reqRotateKeyId = coreBridge.callAsyncParams("groups.rotateKey", {
                group_id: groupsView.selectedGroupId,
                revoked_user_id: revokeMemberField.text.trim()
            })
            revokeMemberField.text = ""
        }
    }

    // Main Layout
    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Top Header Bar
        RowLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            spacing: Theme.spaceSm

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 2

                Label {
                    text: qsTr("PeerPolis Groups")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Trust circles (Tier 0 / 1 / N / Public), Collective Storage Pools, Contracts & ShareMounts")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }

            Button {
                id: createGrpBtn
                objectName: "createGroupButton"
                enabled: groupsView.daemonOnline
                text: qsTr("+ Create Group")
                onClicked: {
                    createGroupDialog.syncVisibilityConstraints()
                    createGroupDialog.open()
                }
                background: Rectangle { radius: Theme.radiusPill; color: createGrpBtn.enabled ? (createGrpBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgElevated }
                contentItem: Label { text: createGrpBtn.text; color: createGrpBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
            }

            Button {
                id: joinGrpBtn
                objectName: "joinGroupButton"
                enabled: groupsView.daemonOnline
                text: qsTr("Join Group")
                onClicked: joinGroupDialog.open()
                background: Rectangle { radius: Theme.radiusPill; color: joinGrpBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: joinGrpBtn.text; color: joinGrpBtn.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
            }

            Button {
                objectName: "groupsRefreshButton"
                text: qsTr("Refresh")
                onClicked: groupsView.loadAll()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }
        }

        // Status Feedback Banner
        Rectangle {
            visible: groupsView.statusMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceSm
            implicitHeight: grpStatusRow.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: groupsView.statusIsError ? Theme.tintColor(Theme.statusError, 0.18) : Theme.tintColor(Theme.accent, 0.16)
            border.color: groupsView.statusIsError ? Theme.statusError : Theme.accent

            RowLayout {
                id: grpStatusRow
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: groupsView.statusMessage
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                ToolButton {
                    objectName: "groupsStatusDismiss"
                    text: "×"
                    Accessible.name: qsTr("Dismiss status message")
                    onClicked: groupsView.statusMessage = ""
                    contentItem: Label { text: parent.text; color: Theme.textSecondary }
                    background: Rectangle { color: "transparent" }
                    HoverToolTip { text: qsTr("Dismiss this message") }
                }
            }
        }

        // Offline Banner
        Rectangle {
            visible: !groupsView.daemonOnline
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            implicitHeight: offRow.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.statusWarning

            RowLayout {
                id: offRow
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceMd

                Label {
                    Layout.fillWidth: true
                    text: qsTr("peerpolisd is offline. Start peerpolisd or configure its gRPC socket in Settings to manage PeerPolis groups and collective storage pools.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Button {
                    objectName: "groupsOpenSettingsButton"
                    text: qsTr("Open Settings")
                    onClicked: groupsView.openSettings()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }
            }
        }

        // Master-Detail Split
        GridLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            columns: groupsView.narrowLayout ? 1 : 2
            columnSpacing: Theme.spaceMd
            rowSpacing: Theme.spaceMd

            // LEFT: Master Group List
            Rectangle {
                Layout.fillHeight: !groupsView.narrowLayout
                Layout.fillWidth: groupsView.narrowLayout
                Layout.preferredWidth: groupsView.narrowLayout ? -1 : 290
                Layout.preferredHeight: groupsView.narrowLayout ? 200 : -1
                radius: Theme.radiusMd
                color: Theme.bgElevated
                border.color: Theme.borderSubtle

                ScrollView {
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    contentWidth: availableWidth
                    clip: true

                    ColumnLayout {
                        width: parent.width
                        spacing: Theme.spaceSm

                        Label {
                            visible: groupsView.groupsList.length === 0
                            Layout.fillWidth: true
                            Layout.margins: Theme.spaceMd
                            text: groupsView.daemonOnline
                                ? qsTr("No groups joined yet. Create a group or join via invite token.")
                                : qsTr("Waiting for peerpolisd connection...")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }

                        Repeater {
                            model: groupsView.groupsList

                            delegate: Rectangle {
                                id: grpRowCard
                                required property var modelData
                                readonly property bool isSelected: modelData && modelData.group_id === groupsView.selectedGroupId
                                readonly property bool isPartyGroup: groupsView.partyActive && modelData && modelData.group_id === groupsView.activePartyGroupId
                                readonly property bool supportsParty: modelData && modelData.tier !== "GROUP_TIER_SELF"

                                Layout.fillWidth: true
                                implicitHeight: grpItemCol.implicitHeight + Theme.spaceSm * 2
                                radius: Theme.radiusSm
                                color: isSelected ? Theme.bgHover : (grpRowMouse.containsMouse ? Theme.bgSurface : "transparent")
                                border.color: isSelected ? Theme.accent : Theme.borderSubtle

                                MouseArea {
                                    id: grpRowMouse
                                    objectName: "groupsGroupCard"
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    Accessible.role: Accessible.ListItem
                                    Accessible.name: qsTr("%1, %2, %3 members")
                                        .arg(grpRowCard.modelData.name ? grpRowCard.modelData.name : "")
                                        .arg(grpRowCard.modelData.tier_label
                                            ? grpRowCard.modelData.tier_label
                                            : (grpRowCard.modelData.tier ? grpRowCard.modelData.tier : ""))
                                        .arg(grpRowCard.modelData.member_count ? grpRowCard.modelData.member_count : 0)
                                    Accessible.selected: grpRowCard.isSelected
                                    onClicked: groupsView.selectGroup(grpRowCard.modelData)
                                }

                                ColumnLayout {
                                    id: grpItemCol
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceSm
                                    spacing: 4

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: 6

                                        Label {
                                            Layout.fillWidth: true
                                            text: grpRowCard.modelData.name
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }

                                        Rectangle {
                                            implicitHeight: 18
                                            implicitWidth: tierPillLbl.implicitWidth + 10
                                            radius: Theme.radiusPill
                                            color: Theme.tintColor(groupsView.tierBadgeColor(grpRowCard.modelData.tier), 0.22)
                                            border.color: groupsView.tierBadgeColor(grpRowCard.modelData.tier)

                                            Label {
                                                id: tierPillLbl
                                                anchors.centerIn: parent
                                                text: grpRowCard.modelData.tier_label ? grpRowCard.modelData.tier_label : grpRowCard.modelData.tier
                                                color: Theme.textPrimary
                                                font.pixelSize: 9
                                                font.bold: true
                                            }
                                        }
                                    }

                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: 6

                                        VisibilityBadge {
                                            visibilityMode: grpRowCard.modelData.default_swarm_visibility ? grpRowCard.modelData.default_swarm_visibility : "ISOLATED"
                                            compact: true
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: qsTr("%1 members • %2 peers")
                                                .arg(grpRowCard.modelData.member_count ? grpRowCard.modelData.member_count : 0)
                                                .arg(grpRowCard.modelData.active_peer_count ? grpRowCard.modelData.active_peer_count : 0)
                                            color: Theme.textMuted
                                            font.pixelSize: 10
                                            elide: Text.ElideRight
                                        }

                                        Button {
                                            id: grpCardPartyBtn
                                            objectName: "groupCardPartyButton"
                                            visible: grpRowCard.supportsParty
                                            enabled: groupsView.daemonOnline
                                            implicitHeight: 22
                                            Accessible.name: grpRowCard.isPartyGroup
                                                ? qsTr("Open active Listening Party")
                                                : qsTr("Start or join a Listening Party")
                                            onClicked: groupsView.joinPartyRequested(grpRowCard.modelData.group_id)
                                            background: Rectangle {
                                                radius: Theme.radiusPill
                                                color: grpRowCard.isPartyGroup
                                                    ? Theme.accent
                                                    : (grpCardPartyBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                                                border.color: grpRowCard.isPartyGroup ? Theme.accent : Theme.borderSubtle
                                            }
                                            contentItem: Item {
                                                RowLayout {
                                                    anchors.fill: parent
                                                    anchors.leftMargin: 8
                                                    anchors.rightMargin: 8
                                                    spacing: 4
                                                    Icon {
                                                        name: grpRowCard.isPartyGroup ? "sync" : "celebration"
                                                        size: Theme.iconXs
                                                        color: grpRowCard.isPartyGroup ? Theme.bgCanvas : Theme.textPrimary
                                                    }
                                                    Label {
                                                        text: grpRowCard.isPartyGroup ? qsTr("Live") : qsTr("Party")
                                                        color: grpRowCard.isPartyGroup ? Theme.bgCanvas : Theme.textPrimary
                                                        font.pixelSize: 9
                                                        font.bold: true
                                                        verticalAlignment: Text.AlignVCenter
                                                    }
                                                }
                                            }
                                            HoverToolTip {
                                                text: grpRowCard.isPartyGroup
                                                    ? qsTr("Open active Listening Party")
                                                    : qsTr("Start / Join Listening Party")
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // RIGHT: Selected Group Detail Pane
            ScrollView {
                Layout.fillWidth: true
                Layout.fillHeight: true
                contentWidth: availableWidth
                clip: true

                ColumnLayout {
                    width: parent.width
                    spacing: Theme.spaceMd

                    // Empty detail state
                    Rectangle {
                        visible: !groupsView.selectedGroup
                        Layout.fillWidth: true
                        implicitHeight: 120
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        Label {
                            anchors.centerIn: parent
                            text: qsTr("Select a group on the left to inspect its Collective Storage Pool, Contract, ShareMounts, and Members.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                            horizontalAlignment: Text.AlignHCenter
                            width: parent.width - 32
                        }
                    }

                    // 1. Selected Group Header Card
                    Rectangle {
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: selHeaderCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: selHeaderCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.fillWidth: true
                                    text: groupsView.selectedGroup ? groupsView.selectedGroup.name : ""
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontLg
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                VisibilityBadge {
                                    visibilityMode: groupsView.selectedGroup && groupsView.selectedGroup.default_swarm_visibility
                                        ? groupsView.selectedGroup.default_swarm_visibility
                                        : "ISOLATED"
                                }

                                Button {
                                    id: startPartyHdrBtn
                                    objectName: "selectedGroupPartyButton"
                                    visible: groupsView.selectedGroup && groupsView.selectedGroup.tier !== "GROUP_TIER_SELF"
                                    enabled: groupsView.daemonOnline
                                    readonly property bool isCurrentParty: groupsView.partyActive && groupsView.selectedGroupId === groupsView.activePartyGroupId
                                    Accessible.name: isCurrentParty
                                        ? qsTr("Open the active Listening Party")
                                        : qsTr("Start or join a Listening Party")
                                    onClicked: {
                                        if (groupsView.selectedGroupId.length > 0) {
                                            groupsView.joinPartyRequested(groupsView.selectedGroupId)
                                        }
                                    }
                                    HoverToolTip {
                                        text: startPartyHdrBtn.isCurrentParty
                                            ? qsTr("Open the party room for this group")
                                            : qsTr("Open the room to listen together in sync")
                                    }
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: startPartyHdrBtn.isCurrentParty
                                            ? Theme.accent
                                            : (startPartyHdrBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                                        border.color: Theme.accent
                                        border.width: 1
                                    }
                                    contentItem: Item {
                                        RowLayout {
                                            anchors.fill: parent
                                            anchors.leftMargin: 12
                                            anchors.rightMargin: 12
                                            spacing: 4
                                            Icon {
                                                name: "celebration"
                                                size: Theme.iconSm
                                                color: startPartyHdrBtn.isCurrentParty ? Theme.bgCanvas : Theme.accent
                                            }
                                            Label {
                                                text: startPartyHdrBtn.isCurrentParty ? qsTr("Open Listening Party") : qsTr("Start / Join Listening Party")
                                                color: startPartyHdrBtn.isCurrentParty ? Theme.bgCanvas : Theme.accent
                                                font.bold: true
                                                font.pixelSize: Theme.fontXs
                                            }
                                        }
                                    }
                                }

                                Button {
                                    objectName: "generateInviteButton"
                                    visible: groupsView.selectedGroup && groupsView.selectedGroup.tier !== "GROUP_TIER_PUBLIC"
                                    text: qsTr("Generate Invite")
                                    Accessible.name: qsTr("Generate invite token")
                                    Accessible.description: qsTr("The token lets one new member join and expires after 24 hours")
                                    onClicked: {
                                        if (groupsView.hasBridge && groupsView.selectedGroupId.length > 0) {
                                            groupsView.reqInviteId = coreBridge.callAsyncParams("groups.invite", {
                                                group_id: groupsView.selectedGroupId,
                                                ttl_seconds: 86400
                                            })
                                        }
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                                    contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                    HoverToolTip { text: qsTr("Create an invite token that expires in 24 hours") }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: groupsView.selectedGroup
                                    ? qsTr("ID: %1  •  Tier: %2  •  Key Epoch: %3  •  Events: %4")
                                        .arg(groupsView.selectedGroup.group_id)
                                        .arg(groupsView.selectedGroup.tier_label ? groupsView.selectedGroup.tier_label : groupsView.selectedGroup.tier)
                                        .arg(groupsView.selectedGroup.key_epoch ? groupsView.selectedGroup.key_epoch : 1)
                                        .arg(groupsView.selectedGroup.event_count ? groupsView.selectedGroup.event_count : 0)
                                    : ""
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }

                    // 2. Collective Storage Pool Card (Collective Benefit Principle)
                    Rectangle {
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: poolCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: poolCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            Label {
                                text: qsTr("Collective Storage Pool")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Collective Benefit Principle: Donated pool space hosts readable, group-shared releases so peers proactively seed content for the collective—never private unreadable backups (personal multi-device sync belongs in Tier 0 Self-Group).")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    text: qsTr("Pool Donation Quota:")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                Label {
                                    text: groupsView.sliderPoolCapGiB + " GiB"
                                    color: Theme.accent
                                    font.bold: true
                                    font.pixelSize: Theme.fontSm
                                }

                                Item { Layout.fillWidth: true }

                                Label {
                                    text: groupsView.hasBridge
                                        ? qsTr("Used: %1 / %2 (%3 leases)")
                                            .arg(coreBridge.formatBytes(groupsView.contractPoolUsedBytes))
                                            .arg(coreBridge.formatBytes(groupsView.contractPoolCapBytes))
                                            .arg(groupsView.leasesList.length)
                                        : ""
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Slider {
                                    id: poolCapSlider
                                    objectName: "groupPoolCapSlider"
                                    Layout.fillWidth: true
                                    Accessible.name: qsTr("Pool donation quota in gigabytes")
                                    from: 0
                                    to: 100
                                    stepSize: 1
                                    value: groupsView.sliderPoolCapGiB
                                    onMoved: groupsView.sliderPoolCapGiB = Math.round(value)
                                }

                                Button {
                                    objectName: "applyPoolQuotaButton"
                                    text: qsTr("Apply Quota")
                                    Accessible.description: qsTr("Changes how much disk space this client donates to this group's pool")
                                    HoverToolTip { text: qsTr("Save this pool donation quota for this group") }
                                    onClicked: {
                                        if (groupsView.hasBridge && groupsView.selectedGroupId.length > 0) {
                                            groupsView.reqPoolCapId = coreBridge.callAsyncParams("groups.setPoolCap", {
                                                group_id: groupsView.selectedGroupId,
                                                local_pool_cap_bytes: groupsView.sliderPoolCapGiB * 1024 * 1024 * 1024
                                            })
                                        }
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                    contentItem: Label { text: parent.text; color: Theme.accent; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                }
                            }

                            // Active Storage Leases List
                            Label {
                                text: qsTr("Active Storage Leases (%1)").arg(groupsView.leasesList.length)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                                Layout.topMargin: Theme.spaceXs
                            }

                            Repeater {
                                model: groupsView.leasesList

                                delegate: Rectangle {
                                    id: leaseRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: leaseRowLayout.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: Theme.borderSubtle

                                    RowLayout {
                                        id: leaseRowLayout
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: Theme.spaceSm

                                        Rectangle {
                                            implicitHeight: 20
                                            implicitWidth: leaseLbl.implicitWidth + 10
                                            radius: Theme.radiusPill
                                            color: Theme.tintColor(groupsView.leaseBadgeColor(leaseRow.modelData.lease_type_label), 0.22)
                                            border.color: groupsView.leaseBadgeColor(leaseRow.modelData.lease_type_label)

                                            Label {
                                                id: leaseLbl
                                                anchors.centerIn: parent
                                                text: leaseRow.modelData.lease_type_label ? leaseRow.modelData.lease_type_label : "LEASE"
                                                color: Theme.textPrimary
                                                font.pixelSize: 9
                                                font.bold: true
                                            }
                                        }

                                        ColumnLayout {
                                            Layout.fillWidth: true
                                            spacing: 2
                                            Label {
                                                Layout.fillWidth: true
                                                text: leaseRow.modelData.local_disk_path
                                                    ? leaseRow.modelData.local_disk_path
                                                    : leaseRow.modelData.info_hash_v2_hex
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontXs
                                                elide: Text.ElideMiddle
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                text: (groupsView.hasBridge ? coreBridge.formatBytes(leaseRow.modelData.size_bytes) : "")
                                                    + " • " + qsTr("%1 serves").arg(leaseRow.modelData.serve_count ? leaseRow.modelData.serve_count : 0)
                                                    + (leaseRow.modelData.expires_at > 0 && groupsView.hasBridge
                                                        ? " • " + qsTr("Expires %1").arg(coreBridge.formatUnixTimestamp(leaseRow.modelData.expires_at))
                                                        : "")
                                                color: Theme.textMuted
                                                font.pixelSize: 10
                                                elide: Text.ElideRight
                                            }
                                        }
                                    }
                                }
                            }

                            Label {
                                visible: groupsView.leasesList.length === 0
                                text: qsTr("No active pool leases in this group yet.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }

                    // 3. Contract & Reciprocity Telemetry Card
                    Rectangle {
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: contractCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: contractCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Group Contract & Reciprocity Telemetry")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontMd
                                    font.bold: true
                                }
                                Rectangle {
                                    implicitHeight: 22
                                    implicitWidth: lockBadgeLbl.implicitWidth + 14
                                    radius: Theme.radiusPill
                                    color: groupsView.selectedGroupLockedIsolated
                                        ? Theme.tintColor(Theme.visibilityIsolated, 0.22)
                                        : Theme.tintColor(Theme.visibilityHybrid, 0.22)
                                    border.color: groupsView.selectedGroupLockedIsolated ? Theme.visibilityIsolated : Theme.visibilityHybrid

                                    Label {
                                        id: lockBadgeLbl
                                        anchors.centerIn: parent
                                        text: groupsView.selectedGroupLockedIsolated
                                            ? qsTr("🔒 Bridge Locked (ISOLATED)")
                                            : qsTr("Public Bridge Permitted")
                                        color: Theme.textPrimary
                                        font.pixelSize: 10
                                        font.bold: true
                                    }
                                }
                            }

                            GridLayout {
                                visible: groupsView.activeContract !== null
                                Layout.fillWidth: true
                                columns: groupsView.width > 980 ? 3 : 2
                                columnSpacing: Theme.spaceMd
                                rowSpacing: Theme.spaceXs

                                Label {
                                    text: groupsView.activeContract
                                        ? qsTr("Proactive Seed Target: %1 peers").arg(groupsView.activeContract.proactive_seed_target)
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: groupsView.activeContract
                                        ? qsTr("Redundancy Factor: %1x").arg(groupsView.activeContract.target_redundancy_factor)
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: groupsView.activeContract
                                        ? qsTr("Ratio Policy: %1").arg(groupsView.activeContract.ratio_policy)
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: groupsView.activeContract && groupsView.hasBridge
                                        ? qsTr("Min Pool Floor: %1").arg(coreBridge.formatBytes(groupsView.activeContract.min_pool_storage_bytes))
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: groupsView.activeContract
                                        ? qsTr("Eviction Policy: %1").arg(groupsView.activeContract.eviction_policy)
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: groupsView.activeContract
                                        ? qsTr("Storage Audits: %1 (max %2 missed)")
                                            .arg(groupsView.activeContract.enable_storage_audits ? qsTr("Enabled") : qsTr("Off"))
                                            .arg(groupsView.activeContract.max_missed_audits)
                                        : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                            }

                            Label {
                                text: qsTr("Peer Accounting (%1)").arg(groupsView.peerAccountingList.length)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                                Layout.topMargin: Theme.spaceXs
                            }

                            Repeater {
                                model: groupsView.peerAccountingList

                                delegate: Rectangle {
                                    id: acctRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: acctLayout.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: acctRow.modelData.credit_revoked ? Theme.statusError : Theme.borderSubtle

                                    RowLayout {
                                        id: acctLayout
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: Theme.spaceSm

                                        Label {
                                            Layout.fillWidth: true
                                            text: acctRow.modelData.user_id
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontXs
                                            font.bold: true
                                            elide: Text.ElideMiddle
                                        }

                                        Label {
                                            text: groupsView.hasBridge
                                                ? qsTr("↑ %1  ↓ %2  •  %3 GB-h  •  Missed audits: %4")
                                                    .arg(coreBridge.formatBytes(acctRow.modelData.bytes_uploaded))
                                                    .arg(coreBridge.formatBytes(acctRow.modelData.bytes_downloaded))
                                                    .arg(Number(acctRow.modelData.gb_hours_seeded ? acctRow.modelData.gb_hours_seeded : 0).toFixed(2))
                                                    .arg(acctRow.modelData.missed_audits ? acctRow.modelData.missed_audits : 0)
                                                : ""
                                            color: Theme.textSecondary
                                            font.pixelSize: 11
                                        }
                                    }
                                }
                            }

                            Label {
                                visible: groupsView.peerAccountingList.length === 0
                                text: qsTr("No reciprocity accounting records recorded yet.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }

                    // 4. Global Shared Folders (UI Milestone 11 P2)
                    // qmllint disable unqualified
                    Rectangle {
                        objectName: "globalSharesSection"
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: globalSharesCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: globalSharesCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Global Shared Folders")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontMd
                                    font.bold: true
                                }

                                Button {
                                    id: globalShareAddFolderBtn
                                    objectName: "globalShareAddFolderButton"
                                    visible: groupsView.globalSharesSupported
                                    enabled: groupsView.daemonOnline && !groupsView.globalShareBusy
                                    text: qsTr("+ Add folder")
                                    Accessible.description: qsTr("Opens a form that picks and persists the folder for every eligible group")
                                    HoverToolTip { text: qsTr("Add a global folder that every eligible group indexes") }
                                    onClicked: groupsView.openGlobalShareDialog()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                    contentItem: Label { text: globalShareAddFolderBtn.text; color: globalShareAddFolderBtn.enabled ? Theme.accent : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                }
                            }

                            CapabilityNotice {
                                objectName: "globalSharesCapabilityNotice"
                                probed: groupsView.globalSharesProbed
                                supported: groupsView.globalSharesSupported
                                message: groupsView.globalSharesCapabilityMessage
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: groupsView.globalSharesSupported && groupsView.globalShares.length === 0
                                text: qsTr("No global shared folders yet. Add a folder to index it in every eligible group.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Repeater {
                                model: groupsView.globalSharesSupported ? groupsView.globalShares : []

                                delegate: Rectangle {
                                    id: globalShareRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: globalShareRowCol.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: groupsView.selectedGlobalShareId === globalShareRow.modelData.global_share_id
                                        ? Theme.accent
                                        : Theme.borderSubtle

                                    ColumnLayout {
                                        id: globalShareRowCol
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: 2

                                        RowLayout {
                                            Layout.fillWidth: true
                                            spacing: Theme.spaceSm

                                            Label {
                                                Layout.fillWidth: true
                                                text: globalShareRow.modelData.title && globalShareRow.modelData.title.length > 0
                                                    ? globalShareRow.modelData.title
                                                    : globalShareRow.modelData.local_path
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                font.bold: true
                                                elide: Text.ElideRight
                                            }

                                            Button {
                                                id: globalShareRemoveBtn
                                                objectName: "globalShareRemoveButton"
                                                enabled: !groupsView.globalShareBusy
                                                text: qsTr("Remove")
                                                Accessible.name: qsTr("Remove global shared folder")
                                                Accessible.description: qsTr("Revokes group catalog manifests first; unrevokable groups abort the removal")
                                                onClicked: groupsView.beginRemoveGlobalShare(globalShareRow.modelData.global_share_id)
                                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                                contentItem: Label { text: globalShareRemoveBtn.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                                HoverToolTip { text: qsTr("Remove this folder from every group and revoke its manifests") }
                                            }
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: globalShareRow.modelData.local_path
                                            color: Theme.textSecondary
                                            font.pixelSize: Theme.fontXs
                                            elide: Text.ElideMiddle
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: (globalShareRow.modelData.request_proactive_seed
                                                    ? qsTr("Proactive seed requested")
                                                    : qsTr("On-demand seeding"))
                                                + " • "
                                                + qsTr("%1 active • %2 pending • %3 error • %4 excluded groups")
                                                    .arg(Number(globalShareRow.modelData.active_group_count || 0))
                                                    .arg(Number(globalShareRow.modelData.pending_group_count || 0))
                                                    .arg(Number(globalShareRow.modelData.error_group_count || 0))
                                                    .arg(Number(globalShareRow.modelData.excluded_group_count || 0))
                                            color: Theme.textMuted
                                            font.pixelSize: 10
                                            wrapMode: Text.Wrap
                                        }
                                    }
                                }
                            }

                            Rectangle {
                                Layout.fillWidth: true
                                Layout.topMargin: Theme.spaceXs
                                implicitHeight: 1
                                color: Theme.borderSubtle
                                visible: groupsView.globalSharesSupported
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: groupsView.globalSharesSupported
                                text: qsTr("Global folders in this group")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: groupsView.globalSharesSupported
                                    && groupsView.globalShares.length > 0
                                    && groupsView.globalShareGroupsForSelectedGroup.length === 0
                                text: qsTr("This group has no global-folder state yet. Refresh the list; a newly added folder may still be indexing.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Repeater {
                                model: groupsView.globalSharesSupported ? groupsView.globalShareGroupsForSelectedGroup : []

                                delegate: Rectangle {
                                    id: globalShareGroupRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: globalShareGroupCol.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: Theme.borderSubtle

                                    function syncOverrideIndex() {
                                        if (triStateCombo) {
                                            triStateCombo.currentIndex = groupsView.overrideIndexFor(modelData)
                                        }
                                    }

                                    onModelDataChanged: syncOverrideIndex()
                                    Component.onCompleted: syncOverrideIndex()

                                    // A user selection breaks a one-way currentIndex binding, so the
                                    // index is re-synced from daemon data after every list refresh.
                                    Connections {
                                        target: groupsView
                                        function onGlobalShareGroupsRevisionChanged() {
                                            globalShareGroupRow.syncOverrideIndex()
                                        }
                                    }

                                    ColumnLayout {
                                        id: globalShareGroupCol
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: 2

                                        RowLayout {
                                            Layout.fillWidth: true
                                            spacing: Theme.spaceSm

                                            Label {
                                                Layout.fillWidth: true
                                                text: groupsView.globalShareTitle(globalShareGroupRow.modelData.global_share_id)
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                elide: Text.ElideRight
                                            }

                                            Label {
                                                text: globalShareGroupRow.modelData.tier || ""
                                                color: Theme.textMuted
                                                font.pixelSize: 10
                                            }
                                        }

                                        GlobalShareStateChip {
                                            globalShareState: globalShareGroupRow.modelData.state ? globalShareGroupRow.modelData.state : ""
                                            exclusionReason: globalShareGroupRow.modelData.exclusion_reason
                                                ? globalShareGroupRow.modelData.exclusion_reason : ""
                                            lastError: globalShareGroupRow.modelData.last_error
                                                ? globalShareGroupRow.modelData.last_error : ""
                                            warning: globalShareGroupRow.modelData.warning
                                                ? globalShareGroupRow.modelData.warning : ""
                                        }

                                        RowLayout {
                                            Layout.fillWidth: true
                                            spacing: Theme.spaceSm

                                            RowLayout {
                                                Layout.fillWidth: true
                                                visible: globalShareGroupRow.modelData.tier === "SELF"
                                                spacing: 4
                                                Icon {
                                                    name: "lock"
                                                    size: Theme.iconXs
                                                    color: Theme.textSecondary
                                                }
                                                Label {
                                                    Layout.fillWidth: true
                                                    text: qsTr("Personal (Tier 0) groups never receive global folders")
                                                    color: Theme.textSecondary
                                                    font.pixelSize: Theme.fontXs
                                                    wrapMode: Text.Wrap
                                                }
                                            }

                                            ComboBox {
                                                id: triStateCombo
                                                objectName: "groupOverrideTriState"
                                                Layout.preferredWidth: 180
                                                readonly property string overrideHint: currentIndex === 0
                                                    ? qsTr("Use the daemon default for this group")
                                                    : (currentIndex === 1
                                                        ? qsTr("Share this folder in this group even if the default excludes it")
                                                        : qsTr("Never share this folder in this group"))
                                                enabled: globalShareGroupRow.modelData.tier !== "SELF" && !groupsView.globalShareBusy
                                                Accessible.name: qsTr("Global folder override for this group")
                                                Accessible.description: overrideHint
                                                model: [qsTr("Inherited"), qsTr("Forced on"), qsTr("Forced off")]
                                                onActivated: function(index) {
                                                    groupsView.setShareOverride(globalShareGroupRow.modelData.global_share_id,
                                                                               globalShareGroupRow.modelData.group_id,
                                                                               groupsView.overrideActionForIndex(index))
                                                }
                                                HoverToolTip { text: triStateCombo.overrideHint }
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // qmllint enable unqualified

                    // 5. ShareMounts Manager Card
                    Rectangle {
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: sharesCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: sharesCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Shared Folders (ShareMounts)")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontMd
                                    font.bold: true
                                }

                                Button {
                                    objectName: "addShareMountButton"
                                    text: qsTr("+ Add Folder")
                                    onClicked: groupsView.openAddShareDialog()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                    contentItem: Label { text: parent.text; color: Theme.accent; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                }
                            }

                            Repeater {
                                model: groupsView.shareMountsList

                                delegate: Rectangle {
                                    id: mountRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: mountRowLayout.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: Theme.borderSubtle

                                    RowLayout {
                                        id: mountRowLayout
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: Theme.spaceSm

                                        // qmllint disable unqualified
                                        ColumnLayout {
                                            Layout.fillWidth: true
                                            spacing: 2
                                            Label {
                                                Layout.fillWidth: true
                                                text: mountRow.modelData.origin === "GLOBAL"
                                                    ? qsTr("From global folder “%1”").arg(groupsView.globalShareTitle(mountRow.modelData.global_share_id))
                                                    : mountRow.modelData.local_path
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                elide: Text.ElideMiddle
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                visible: mountRow.modelData.origin === "GLOBAL"
                                                text: mountRow.modelData.local_path
                                                color: Theme.textSecondary
                                                font.pixelSize: 10
                                                elide: Text.ElideMiddle
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                text: (mountRow.modelData.request_proactive_seed ? qsTr("Proactive Push • ") : "")
                                                    + (mountRow.modelData.info_hash_v2_hex ? qsTr("v2: %1").arg(mountRow.modelData.info_hash_v2_hex.slice(0, 16)) : "")
                                                color: Theme.textMuted
                                                font.pixelSize: 10
                                                elide: Text.ElideRight
                                            }
                                        }

                                        Rectangle {
                                            id: mountGlobalBadge
                                            objectName: "mountGlobalBadge"
                                            property bool hintStateBearing: true
                                            readonly property string mountOrigin: String(mountRow.modelData.origin || "")
                                            readonly property string stateName: mountOrigin === "GLOBAL"
                                                ? qsTr("Global folder")
                                                : qsTr("Group folder")
                                            readonly property string stateHint: mountOrigin === "GLOBAL"
                                                ? qsTr("Shared from a global folder; disable it here or remove it globally")
                                                : qsTr("Shared from a folder mounted directly in this group")
                                            visible: mountRow.modelData.origin === "GLOBAL"
                                            implicitWidth: mountGlobalBadgeText.implicitWidth + 12
                                            implicitHeight: 20
                                            radius: Theme.radiusPill
                                            color: Theme.tintColor(Theme.accent, 0.18)
                                            border.color: Theme.accent
                                            Label {
                                                id: mountGlobalBadgeText
                                                anchors.centerIn: parent
                                                text: qsTr("Global folder")
                                                color: Theme.accent
                                                font.pixelSize: 10
                                                font.bold: true
                                            }
                                            HoverToolTip {
                                                text: mountGlobalBadge.stateHint
                                                tooltipEnabled: mountGlobalBadge.visible
                                            }
                                            Accessible.role: Accessible.StaticText
                                            Accessible.name: mountGlobalBadge.stateName
                                            Accessible.description: mountGlobalBadge.stateHint
                                        }

                                        VisibilityBadge {
                                            visibilityMode: mountRow.modelData.swarm_visibility ? mountRow.modelData.swarm_visibility : "ISOLATED"
                                            compact: true
                                        }

                                        // A derived (GLOBAL-origin) mount is never removed from here:
                                        // removal is global and affects every group.
                                        Button {
                                            id: mountDisableBtn
                                            objectName: "mountDisableInGroupButton"
                                            visible: mountRow.modelData.origin === "GLOBAL"
                                            enabled: !groupsView.globalShareBusy
                                            text: qsTr("Disable in this group")
                                            Accessible.description: qsTr("Stops sharing this global folder in this group; other groups keep it")
                                            HoverToolTip { text: qsTr("Stop sharing this folder in this group") }
                                            onClicked: groupsView.setShareOverride(mountRow.modelData.global_share_id,
                                                                                  groupsView.selectedGroupId, "DISABLE")
                                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusWarning }
                                            contentItem: Label { text: mountDisableBtn.text; color: mountDisableBtn.enabled ? Theme.statusWarning : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                        }

                                        Button {
                                            id: mountManageBtn
                                            objectName: "mountManageGlobalButton"
                                            visible: mountRow.modelData.origin === "GLOBAL"
                                            text: qsTr("Manage global folder")
                                            onClicked: groupsView.selectedGlobalShareId = mountRow.modelData.global_share_id
                                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                            contentItem: Label { text: mountManageBtn.text; color: Theme.accent; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                        }

                                        // qmllint enable unqualified

                                        Button {
                                            id: mountRemoveBtn
                                            objectName: "mountRemoveButton"
                                            visible: mountRow.modelData.origin !== "GLOBAL"
                                            text: qsTr("Remove")
                                            Accessible.name: qsTr("Remove shared folder from group")
                                            Accessible.description: qsTr("Unshares the folder in this group and revokes its catalog manifest")
                                            onClicked: {
                                                if (groupsView.hasBridge) {
                                                    groupsView.reqRemoveShareId = coreBridge.callAsyncParams("shares.remove", {
                                                        group_id: groupsView.selectedGroupId,
                                                        mount_id: mountRow.modelData.mount_id,
                                                        local_path: mountRow.modelData.local_path,
                                                        revoke_manifest: true
                                                    })
                                                }
                                            }
                                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                            contentItem: Label { text: mountRemoveBtn.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                            HoverToolTip { text: qsTr("Unshare this folder and revoke its manifest") }
                                        }
                                    }
                                }
                            }

                            Label {
                                visible: groupsView.shareMountsList.length === 0
                                text: qsTr("No local folders shared in this group yet.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }

                    // 6. Members Panel Card
                    Rectangle {
                        visible: groupsView.selectedGroup !== null
                        Layout.fillWidth: true
                        implicitHeight: membersCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: membersCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Members (%1)").arg(groupsView.membersList.length)
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontMd
                                    font.bold: true
                                }

                                Button {
                                    objectName: "rotateGroupKeyButton"
                                    visible: groupsView.selectedGroup && groupsView.selectedGroup.tier !== "GROUP_TIER_PUBLIC"
                                    text: qsTr("Rotate Group Key")
                                    Accessible.name: qsTr("Rotate group key")
                                    onClicked: rotateKeyDialog.open()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusWarning }
                                    contentItem: Label { text: parent.text; color: Theme.statusWarning; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                    HoverToolTip { text: qsTr("Replace the group key and re-encrypt membership") }
                                }
                            }

                            Repeater {
                                model: groupsView.membersList

                                delegate: Rectangle {
                                    id: memRow
                                    required property var modelData
                                    Layout.fillWidth: true
                                    implicitHeight: memRowLayout.implicitHeight + Theme.spaceSm * 2
                                    radius: Theme.radiusSm
                                    color: Theme.bgSurface
                                    border.color: Theme.borderSubtle

                                    RowLayout {
                                        id: memRowLayout
                                        anchors.fill: parent
                                        anchors.margins: Theme.spaceSm
                                        spacing: Theme.spaceSm

                                        Rectangle {
                                            width: 8
                                            height: 8
                                            radius: 4
                                            color: memRow.modelData.online ? Theme.accent : Theme.textMuted
                                        }

                                        ColumnLayout {
                                            Layout.fillWidth: true
                                            spacing: 1
                                            Label {
                                                Layout.fillWidth: true
                                                text: memRow.modelData.display_name ? memRow.modelData.display_name : memRow.modelData.user_id
                                                color: Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                font.bold: true
                                                elide: Text.ElideRight
                                            }
                                            Label {
                                                Layout.fillWidth: true
                                                text: memRow.modelData.user_id + (memRow.modelData.contract_accepted ? qsTr(" • Contract accepted") : qsTr(" • Pending contract"))
                                                color: Theme.textMuted
                                                font.pixelSize: 10
                                                elide: Text.ElideMiddle
                                            }
                                        }

                                        Rectangle {
                                            implicitHeight: 20
                                            implicitWidth: roleLbl.implicitWidth + 12
                                            radius: Theme.radiusPill
                                            color: memRow.modelData.role === "ADMIN" ? Theme.tintColor(Theme.statusWarning, 0.22) : Theme.bgElevated
                                            border.color: memRow.modelData.role === "ADMIN" ? Theme.statusWarning : Theme.borderSubtle

                                            Label {
                                                id: roleLbl
                                                anchors.centerIn: parent
                                                text: memRow.modelData.role ? memRow.modelData.role : "MEMBER"
                                                color: Theme.textPrimary
                                                font.pixelSize: 9
                                                font.bold: true
                                            }
                                        }
                                    }
                                }
                            }

                            Label {
                                visible: groupsView.membersList.length === 0
                                text: qsTr("No member records loaded.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }

                    Item { implicitHeight: Theme.spaceMd }
                }
            }
        }
    }
}
