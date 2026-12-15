import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: channelsView

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.daemonConnected
    readonly property bool narrowLayout: width < 820

    signal playTrackList(var tracks, int startIndex, bool shuffle)
    signal openSettings()
    signal openGroups()

    property bool loading: false
    property string statusMessage: ""
    property bool statusIsError: false

    property var groupsList: []
    property string activeGroupFilter: "" // "" = All Groups
    property var channelsList: []
    property string selectedChannelId: ""
    property var selectedChannel: null
    property var releasesList: []

    // Publish Release Dialog state
    property string publishChannelId: ""
    property string publishLocalPath: ""
    property string publishReleaseNotes: ""
    property bool publishProactiveSeed: true
    property string publishVisibility: "ISOLATED"
    property bool acoustidScanning: false
    property var acoustidScanResult: null
    property string acoustidError: ""

    // Request IDs
    property string reqGroupsId: ""
    property string reqChannelsId: ""
    property string reqReleasesId: ""
    property string reqCreateChannelId: ""
    property string reqSubscribeId: ""
    property string reqPublishId: ""
    property string reqAcoustidScanId: ""

    readonly property var publishTargetChannel: {
        for (var i = 0; i < channelsList.length; ++i) {
            if (channelsList[i].channel_id === publishChannelId) {
                return channelsList[i]
            }
        }
        return selectedChannel
    }

    // Multi-group visibility governance check mirroring Go's intersection rule:
    // locked to ISOLATED if ANY bound group is GROUP_TIER_SELF or has allow_public_swarm_bridge == false.
    readonly property bool publishVisibilityLocked: {
        var ch = publishTargetChannel
        if (!ch) return true
        if (ch.visibility_locked_isolated !== undefined) {
            return !!ch.visibility_locked_isolated
        }
        var bgs = ch.bound_groups ? ch.bound_groups : []
        if (bgs.length === 0) return true
        for (var i = 0; i < bgs.length; ++i) {
            var g = bgs[i]
            if (g.tier === "GROUP_TIER_SELF") return true
            if (g.tier !== "GROUP_TIER_PUBLIC" && !g.allow_public_swarm_bridge) return true
        }
        return false
    }

    readonly property var publishAllowedVisibilities: {
        var ch = publishTargetChannel
        if (!ch) return ["ISOLATED"]
        if (ch.allowed_visibilities && ch.allowed_visibilities.length > 0) {
            return ch.allowed_visibilities
        }
        if (publishVisibilityLocked) return ["ISOLATED"]
        return ["ISOLATED", "HYBRID_RECIPROCAL"]
    }

    readonly property string publishLockTooltip: {
        var ch = publishTargetChannel
        if (!ch) return qsTr("Select a channel first.")
        if (ch.visibility_lock_reason && ch.visibility_lock_reason.length > 0) {
            return ch.visibility_lock_reason
        }
        if (publishVisibilityLocked) {
            return qsTr("A bound group keeps this channel isolated")
        }
        return ""
    }

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        loading = true
        reqGroupsId = coreBridge.callAsyncParams("groups.list", {})
        reqChannelsId = coreBridge.callAsyncParams("channels.list", { group_id: activeGroupFilter })
    }

    function filterByGroup(groupId) {
        activeGroupFilter = groupId
        if (!hasBridge || !coreBridge.coreConnected) return
        reqChannelsId = coreBridge.callAsyncParams("channels.list", { group_id: activeGroupFilter })
    }

    function selectChannel(chObj) {
        if (!chObj || !chObj.channel_id) return
        selectedChannelId = chObj.channel_id
        selectedChannel = chObj
        refreshReleases()
    }

    function refreshReleases() {
        if (!hasBridge || !coreBridge.coreConnected || !daemonOnline || selectedChannelId.length === 0) return
        reqReleasesId = coreBridge.callAsyncParams("channels.releases", {
            channel_id: selectedChannelId,
            limit: 50
        })
    }

    function openPublishDialog(channelObj) {
        var target = channelObj ? channelObj : selectedChannel
        publishChannelId = target && target.channel_id ? target.channel_id : (channelsList.length > 0 ? channelsList[0].channel_id : "")
        publishLocalPath = ""
        publishReleaseNotes = ""
        publishProactiveSeed = true
        acoustidScanning = false
        acoustidScanResult = null
        acoustidError = ""
        var allowed = publishAllowedVisibilities
        publishVisibility = allowed.length > 0 ? allowed[0] : "ISOLATED"
        publishReleaseDialog.open()
    }

    function scanReleaseFolderAcoustID() {
        var dir = publishLocalPath.trim()
        if (!hasBridge || !coreBridge.coreConnected || dir.length === 0 || acoustidScanning) return
        acoustidScanning = true
        acoustidError = ""
        acoustidScanResult = null
        reqAcoustidScanId = coreBridge.callAsyncParams("acoustid.scanFolder", { dir_path: dir })
    }

    function toggleSubscription(chObj, nextSub, nextAutoSeed) {
        if (!hasBridge || !coreBridge.coreConnected || !chObj || !chObj.channel_id) return
        var effSub = nextSub
        var effSeed = nextAutoSeed
        if (effSeed && !effSub) effSub = true
        if (!effSub) effSeed = false
        reqSubscribeId = coreBridge.callAsyncParams("channels.subscribe", {
            channel_id: chObj.channel_id,
            subscribed: effSub,
            auto_seed: effSeed
        })
    }

    Component.onCompleted: loadAll()

    Connections {
        target: channelsView.hasBridge ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === channelsView.reqGroupsId && method === "groups.list") {
                if (ok && data) {
                    channelsView.groupsList = data.groups ? data.groups : []
                }
                return
            }

            if (requestId === channelsView.reqChannelsId && method === "channels.list") {
                channelsView.loading = false
                if (!ok) {
                    channelsView.statusMessage = error
                    channelsView.statusIsError = true
                    return
                }
                var list = data && data.channels ? data.channels : []
                channelsView.channelsList = list
                if (list.length === 0) {
                    channelsView.selectedChannelId = ""
                    channelsView.selectedChannel = null
                    channelsView.releasesList = []
                    return
                }
                var found = null
                for (var i = 0; i < list.length; ++i) {
                    if (list[i].channel_id === channelsView.selectedChannelId) {
                        found = list[i]
                        break
                    }
                }
                channelsView.selectChannel(found ? found : list[0])
                return
            }

            if (requestId === channelsView.reqReleasesId && method === "channels.releases") {
                if (ok && data) {
                    channelsView.releasesList = data.releases ? data.releases : []
                }
                return
            }

            if (requestId === channelsView.reqCreateChannelId && method === "channels.create") {
                if (ok && data && data.channel) {
                    channelsView.statusMessage = qsTr("Created channel \"%1\".").arg(data.channel.name)
                    channelsView.statusIsError = false
                    channelsView.selectedChannelId = data.channel.channel_id
                    channelsView.loadAll()
                } else {
                    channelsView.statusMessage = error
                    channelsView.statusIsError = true
                }
                return
            }

            if (requestId === channelsView.reqSubscribeId && method === "channels.subscribe") {
                if (ok && data && data.channel) {
                    channelsView.statusMessage = data.channel.auto_seed
                        ? qsTr("Auto-Seed Supporter Mode enabled for \"%1\".").arg(data.channel.name)
                        : (data.channel.subscribed
                            ? qsTr("Subscribed to \"%1\".").arg(data.channel.name)
                            : qsTr("Unsubscribed from \"%1\".").arg(data.channel.name))
                    channelsView.statusIsError = false
                    channelsView.loadAll()
                } else {
                    channelsView.statusMessage = error
                    channelsView.statusIsError = true
                }
                return
            }

            if (requestId === channelsView.reqPublishId && method === "channels.publishRelease") {
                if (ok && data && data.release) {
                    channelsView.statusMessage = qsTr("Published release \"%1\" (#%2).")
                        .arg(data.release.title)
                        .arg(data.release.sequence_number)
                    channelsView.statusIsError = false
                    channelsView.refreshReleases()
                } else {
                    channelsView.statusMessage = error
                    channelsView.statusIsError = true
                }
                return
            }

            if (requestId === channelsView.reqAcoustidScanId && method === "acoustid.scanFolder") {
                channelsView.acoustidScanning = false
                if (!ok) {
                    channelsView.acoustidError = error || qsTr("AcoustID scan failed.")
                    return
                }
                channelsView.acoustidScanResult = data
            }
        }
    }

    // Native FolderDialog for Publish Release
    FolderDialog {
        id: releaseFolderDialog
        title: qsTr("Select Album / Release Folder to Publish")
        onAccepted: {
            if (channelsView.hasBridge) {
                channelsView.publishLocalPath = coreBridge.toLocalPath(selectedFolder)
            }
        }
    }

    // Create Channel Dialog
    Dialog {
        id: createChannelDialog
        title: qsTr("Create Multi-Author Push Channel")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(channelsView.width - 32, 480)
        standardButtons: Dialog.Ok | Dialog.Cancel

        property var selectedGroupIds: ({})

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceMd

            TextField {
                id: chNameField
                objectName: "createChannelNameField"
                Layout.fillWidth: true
                Accessible.name: qsTr("Channel name")
                placeholderText: qsTr("Channel name (e.g. Synthwave Vinyl Drops)")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            TextField {
                id: chDescField
                objectName: "createChannelDescriptionField"
                Layout.fillWidth: true
                Accessible.name: qsTr("Optional description")
                placeholderText: qsTr("Optional description")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            Label {
                text: qsTr("Bind to Groups (select one or more):")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.bold: true
            }

            ScrollView {
                Layout.fillWidth: true
                Layout.preferredHeight: Math.min(140, Math.max(44, channelsView.groupsList.length * 34))
                clip: true

                ColumnLayout {
                    width: parent.width
                    spacing: 4

                    Repeater {
                        model: channelsView.groupsList
                        delegate: CheckBox {
                            id: grpBindCheck
                            required property var modelData
                            objectName: "createChannelBindGroup_" + String(modelData.group_id || "")
                            checked: !!createChannelDialog.selectedGroupIds[modelData.group_id]
                            text: modelData.name + " (" + (modelData.tier_label ? modelData.tier_label : modelData.tier)
                                + (modelData.visibility_locked_isolated ? qsTr(" • 🔒 ISOLATED") : qsTr(" • Bridge OK")) + ")"
                            onToggled: {
                                var copy = Object.assign({}, createChannelDialog.selectedGroupIds)
                                if (checked) copy[modelData.group_id] = true
                                else delete copy[modelData.group_id]
                                createChannelDialog.selectedGroupIds = copy
                            }
                            contentItem: Label {
                                text: grpBindCheck.text
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                leftPadding: grpBindCheck.indicator.width + grpBindCheck.spacing
                                verticalAlignment: Text.AlignVCenter
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }
            }

            TextArea {
                id: chMaintainersField
                objectName: "createChannelMaintainersField"
                Layout.fillWidth: true
                implicitHeight: 68
                Accessible.name: qsTr("Co-maintainer public keys")
                placeholderText: qsTr("Optional co-maintainer Ed25519 public keys (hex or base64, one per line)")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                wrapMode: TextEdit.WrapAnywhere
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }
        }

        onAccepted: {
            var n = chNameField.text.trim()
            if (n.length === 0 || !channelsView.hasBridge) return
            var bound = Object.keys(createChannelDialog.selectedGroupIds)
            if (bound.length === 0) {
                channelsView.statusMessage = qsTr("Select at least one group to bind this channel to.")
                channelsView.statusIsError = true
                return
            }
            var rawKeys = chMaintainersField.text.split(/[\n,]+/)
            var keys = []
            for (var i = 0; i < rawKeys.length; ++i) {
                var k = rawKeys[i].trim()
                if (k.length > 0) keys.push(k)
            }
            channelsView.reqCreateChannelId = coreBridge.callAsyncParams("channels.create", {
                name: n,
                description: chDescField.text.trim(),
                bound_group_ids: bound,
                maintainer_pub_keys: keys
            })
            chNameField.text = ""
            chDescField.text = ""
            chMaintainersField.text = ""
            createChannelDialog.selectedGroupIds = {}
        }
    }

    // Publish Release Dialog
    Dialog {
        id: publishReleaseDialog
        title: qsTr("Publish Channel Release")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(channelsView.width - 32, 500)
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

                Label {
                    Layout.preferredWidth: 110
                    text: qsTr("Channel:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: pubChCombo
                    objectName: "publishChannelCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Channel to publish to")
                    Accessible.description: qsTr("Releases are published into the selected channel's feed")
                    model: channelsView.channelsList
                    textRole: "name"
                    currentIndex: {
                        for (var i = 0; i < channelsView.channelsList.length; ++i) {
                            if (channelsView.channelsList[i].channel_id === channelsView.publishChannelId) return i
                        }
                        return 0
                    }
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < channelsView.channelsList.length) {
                            channelsView.publishChannelId = channelsView.channelsList[idx].channel_id
                            var allowed = channelsView.publishAllowedVisibilities
                            if (allowed.indexOf(channelsView.publishVisibility) < 0) {
                                channelsView.publishVisibility = allowed.length > 0 ? allowed[0] : "ISOLATED"
                            }
                        }
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    objectName: "publishReleasePathField"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Release folder path")
                    Accessible.description: qsTr("Absolute path of the release folder on the connected daemon")
                    text: channelsView.publishLocalPath
                    onTextEdited: channelsView.publishLocalPath = text
                    placeholderText: qsTr("/path/to/album/release/folder")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                Button {
                    objectName: "publishBrowseButton"
                    text: qsTr("Browse...")
                    onClicked: releaseFolderDialog.open()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }
            }

            // Optional AcoustID / Chromaprint Tag Enricher Preview
            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Button {
                    id: chAcoustidBtn
                    objectName: "publishIdentifyTagsButton"
                    enabled: channelsView.publishLocalPath.trim().length > 0 && !channelsView.acoustidScanning && channelsView.hasBridge && coreBridge.coreConnected
                    text: channelsView.acoustidScanning ? qsTr("Scanning Audio...") : qsTr("Identify Tags (AcoustID)")
                    onClicked: channelsView.scanReleaseFolderAcoustID()
                    HoverToolTip { text: qsTr("Scan this folder with AcoustID to fill missing tags") }
                    Accessible.description: qsTr("Runs a local Chromaprint scan; only fingerprints are sent, never audio")
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: chAcoustidBtn.hovered ? Theme.bgHover : Theme.bgSurface
                        border.color: chAcoustidBtn.enabled ? Theme.accent : Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: chAcoustidBtn.text
                        color: chAcoustidBtn.enabled ? Theme.accent : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: 12; rightPadding: 12
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: channelsView.acoustidScanResult !== null || channelsView.acoustidError.length > 0
                    text: {
                        if (channelsView.acoustidError.length > 0) return channelsView.acoustidError
                        var r = channelsView.acoustidScanResult
                        if (!r) return ""
                        if (r.warning && r.warning.length > 0) return r.warning
                        if (r.message && r.message.length > 0 && Number(r.total_files || 0) === 0) return r.message
                        return qsTr("Matched %1 / %2 audio files").arg(Number(r.matched_count || 0)).arg(Number(r.total_files || 0))
                    }
                    color: channelsView.acoustidError.length > 0 ? Theme.statusError : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            Rectangle {
                visible: channelsView.acoustidScanResult && channelsView.acoustidScanResult.files && channelsView.acoustidScanResult.files.length > 0
                Layout.fillWidth: true
                implicitHeight: Math.min(130, chAcoustidCol.implicitHeight + 12)
                radius: Theme.radiusSm
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                clip: true

                ScrollView {
                    anchors.fill: parent
                    anchors.margins: 6
                    contentWidth: availableWidth

                    ColumnLayout {
                        id: chAcoustidCol
                        width: parent.width
                        spacing: 4

                        Repeater {
                            model: channelsView.acoustidScanResult && channelsView.acoustidScanResult.files ? channelsView.acoustidScanResult.files : []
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

            TextArea {
                objectName: "publishReleaseNotesField"
                Layout.fillWidth: true
                implicitHeight: 74
                Accessible.name: qsTr("Release notes")
                Accessible.description: qsTr("Optional notes attached to this release entry")
                text: channelsView.publishReleaseNotes
                onTextChanged: channelsView.publishReleaseNotes = text
                placeholderText: qsTr("Release notes (e.g. 24-bit FLAC master, liner notes...)")
                placeholderTextColor: Theme.textMuted
                color: Theme.textPrimary
                wrapMode: TextEdit.Wrap
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    Layout.preferredWidth: 110
                    text: qsTr("Swarm Visibility:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                ComboBox {
                    id: pubVisCombo
                    objectName: "publishVisibilityCombo"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Swarm visibility")
                    Accessible.description: channelsView.publishLockTooltip
                    model: channelsView.publishAllowedVisibilities
                    enabled: !channelsView.publishVisibilityLocked && channelsView.publishAllowedVisibilities.length > 1
                    currentIndex: Math.max(0, channelsView.publishAllowedVisibilities.indexOf(channelsView.publishVisibility))
                    HoverToolTip {
                        text: channelsView.publishLockTooltip
                        tooltipEnabled: !pubVisCombo.enabled && channelsView.publishLockTooltip.length > 0
                    }
                    onActivated: function(idx) {
                        if (idx >= 0 && idx < channelsView.publishAllowedVisibilities.length) {
                            channelsView.publishVisibility = channelsView.publishAllowedVisibilities[idx]
                        }
                    }
                }
            }

            RowLayout {
                visible: channelsView.publishVisibilityLocked && channelsView.publishLockTooltip.length > 0
                Layout.fillWidth: true
                spacing: 4
                Icon {
                    name: "lock"
                    size: Theme.iconXs
                    color: Theme.visibilityIsolated
                }
                Label {
                    Layout.fillWidth: true
                    text: channelsView.publishLockTooltip
                    color: Theme.visibilityIsolated
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            CheckBox {
                id: pubProactiveCheck
                objectName: "publishProactiveSeedCheckbox"
                checked: channelsView.publishProactiveSeed
                onToggled: channelsView.publishProactiveSeed = checked
                text: qsTr("Request proactive seeding in bound groups' Collective Storage Pools")
                Accessible.name: text
                Accessible.description: qsTr("Requests proactive seeding of this release in each bound group's pool")
                contentItem: Label {
                    text: pubProactiveCheck.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    leftPadding: pubProactiveCheck.indicator.width + pubProactiveCheck.spacing
                    verticalAlignment: Text.AlignVCenter
                    wrapMode: Text.Wrap
                }
            }
        }

        onAccepted: {
            var p = channelsView.publishLocalPath.trim()
            var chId = channelsView.publishChannelId
            if (p.length === 0 || chId.length === 0 || !channelsView.hasBridge) return
            channelsView.reqPublishId = coreBridge.callAsyncParams("channels.publishRelease", {
                channel_id: chId,
                local_path: p,
                release_notes: channelsView.publishReleaseNotes.trim(),
                request_proactive_seed: channelsView.publishProactiveSeed,
                swarm_visibility: channelsView.publishVisibilityLocked ? "ISOLATED" : channelsView.publishVisibility
            })
        }
    }

    // Main Layout
    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // Top Header
        RowLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceSm
            spacing: Theme.spaceSm

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 2

                Label {
                    text: qsTr("Push Channels")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Multi-author music broadcast feeds with Auto-Seed Supporter Mode & one-click album playback")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }

            Button {
                id: createChBtn
                objectName: "createChannelButton"
                enabled: channelsView.daemonOnline && channelsView.groupsList.length > 0
                text: qsTr("+ Create Channel")
                Accessible.name: qsTr("Create channel")
                Accessible.description: enabled ? "" : qsTr("Join or create a group first")
                onClicked: createChannelDialog.open()
                background: Rectangle { radius: Theme.radiusPill; color: createChBtn.enabled ? (createChBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgElevated }
                contentItem: Label { text: createChBtn.text; color: createChBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
            }

            Button {
                id: pubRelBtn
                objectName: "publishReleaseButton"
                enabled: channelsView.daemonOnline && channelsView.channelsList.length > 0
                text: qsTr("Publish Release")
                Accessible.name: qsTr("Publish release")
                Accessible.description: enabled ? "" : qsTr("Create or join a channel first")
                HoverToolTip { text: qsTr("Publish a release to the selected push channel") }
                onClicked: channelsView.openPublishDialog(channelsView.selectedChannel)
                background: Rectangle { radius: Theme.radiusPill; color: pubRelBtn.hovered ? Theme.bgHover : Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: pubRelBtn.text; color: pubRelBtn.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
            }

            Button {
                objectName: "channelsRefreshButton"
                text: qsTr("Refresh")
                onClicked: channelsView.loadAll()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }
        }

        // Group Filter Pills
        Flow {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            spacing: Theme.spaceXs

            Button {
                id: allGroupsPill
                objectName: "channelsAllGroupsFilterButton"
                readonly property bool isSelected: channelsView.activeGroupFilter === ""
                text: qsTr("All Groups")
                Accessible.role: Accessible.PageTab
                Accessible.name: text
                Accessible.selected: allGroupsPill.isSelected
                implicitHeight: 28
                onClicked: channelsView.filterByGroup("")
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: allGroupsPill.isSelected ? Theme.textPrimary : (allGroupsPill.hovered ? Theme.bgHover : Theme.bgElevated)
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: allGroupsPill.text
                    color: allGroupsPill.isSelected ? Theme.bgCanvas : Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    font.bold: allGroupsPill.isSelected
                    leftPadding: 12
                    rightPadding: 12
                    verticalAlignment: Text.AlignVCenter
                }
            }

            Repeater {
                model: channelsView.groupsList
                delegate: Button {
                    id: grpFilterPill
                    required property var modelData
                    objectName: "channelsGroupFilter_" + String(modelData.group_id || "")
                    readonly property bool isSelected: channelsView.activeGroupFilter === modelData.group_id
                    text: modelData.name
                    Accessible.role: Accessible.PageTab
                    Accessible.name: text
                    Accessible.selected: grpFilterPill.isSelected
                    implicitHeight: 28
                    onClicked: channelsView.filterByGroup(modelData.group_id)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: grpFilterPill.isSelected ? Theme.textPrimary : (grpFilterPill.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: grpFilterPill.text
                        color: grpFilterPill.isSelected ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: grpFilterPill.isSelected
                        leftPadding: 12
                        rightPadding: 12
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }
        }

        // Status Feedback Banner
        Rectangle {
            visible: channelsView.statusMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceSm
            implicitHeight: chStatusRow.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: channelsView.statusIsError ? Theme.tintColor(Theme.statusError, 0.18) : Theme.tintColor(Theme.accent, 0.16)
            border.color: channelsView.statusIsError ? Theme.statusError : Theme.accent

            RowLayout {
                id: chStatusRow
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: channelsView.statusMessage
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                ToolButton {
                    objectName: "channelsStatusDismiss"
                    text: "×"
                    Accessible.name: qsTr("Dismiss status message")
                    onClicked: channelsView.statusMessage = ""
                    contentItem: Label { text: parent.text; color: Theme.textSecondary }
                    background: Rectangle { color: "transparent" }
                    HoverToolTip { text: qsTr("Dismiss this message") }
                }
            }
        }

        // Offline Banner
        Rectangle {
            visible: !channelsView.daemonOnline
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            implicitHeight: chOffRow.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.statusWarning

            RowLayout {
                id: chOffRow
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceMd

                Label {
                    Layout.fillWidth: true
                    text: qsTr("peerpolisd is offline. Connect peerpolisd in Settings to browse, subscribe, auto-seed, or publish to PeerPolis Push Channels.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Button {
                    objectName: "channelsOpenSettingsButton"
                    text: qsTr("Open Settings")
                    onClicked: channelsView.openSettings()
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
            columns: channelsView.narrowLayout ? 1 : 2
            columnSpacing: Theme.spaceMd
            rowSpacing: Theme.spaceMd

            // LEFT: Channels List
            Rectangle {
                Layout.fillHeight: !channelsView.narrowLayout
                Layout.fillWidth: channelsView.narrowLayout
                Layout.preferredWidth: channelsView.narrowLayout ? -1 : 310
                Layout.preferredHeight: channelsView.narrowLayout ? 210 : -1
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
                            visible: channelsView.channelsList.length === 0
                            Layout.fillWidth: true
                            Layout.margins: Theme.spaceMd
                            text: channelsView.daemonOnline
                                ? qsTr("No channels discovered yet. Create one or join a group hosting channels.")
                                : qsTr("Waiting for peerpolisd connection...")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }

                        Repeater {
                            model: channelsView.channelsList

                            delegate: Rectangle {
                                id: chCard
                                required property var modelData
                                readonly property bool isSelected: modelData && modelData.channel_id === channelsView.selectedChannelId

                                Layout.fillWidth: true
                                implicitHeight: chCardCol.implicitHeight + Theme.spaceSm * 2
                                radius: Theme.radiusSm
                                color: isSelected ? Theme.bgHover : (chCardMouse.containsMouse ? Theme.bgSurface : "transparent")
                                border.color: isSelected ? Theme.accent : Theme.borderSubtle

                                MouseArea {
                                    id: chCardMouse
                                    objectName: "channelsChannelCard"
                                    anchors.fill: parent
                                    hoverEnabled: true
                                    cursorShape: Qt.PointingHandCursor
                                    Accessible.role: Accessible.ListItem
                                    Accessible.name: qsTr("%1, %2 releases")
                                        .arg(chCard.modelData.name ? chCard.modelData.name : "")
                                        .arg(chCard.modelData.latest_sequence ? chCard.modelData.latest_sequence : 0)
                                    Accessible.selected: chCard.isSelected
                                    onClicked: channelsView.selectChannel(chCard.modelData)
                                }

                                ColumnLayout {
                                    id: chCardCol
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceSm
                                    spacing: 6

                                    RowLayout {
                                        Layout.fillWidth: true
                                        Label {
                                            Layout.fillWidth: true
                                            text: chCard.modelData.name
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }
                                        Label {
                                            text: "#" + (chCard.modelData.latest_sequence ? chCard.modelData.latest_sequence : 0)
                                            color: Theme.textMuted
                                            font.pixelSize: 10
                                        }
                                    }

                                    Label {
                                        visible: chCard.modelData.description && chCard.modelData.description.length > 0
                                        Layout.fillWidth: true
                                        text: chCard.modelData.description ? chCard.modelData.description : ""
                                        color: Theme.textSecondary
                                        font.pixelSize: 11
                                        elide: Text.ElideRight
                                    }

                                    // Subscribe + Auto-Seed Supporter Mode toggles
                                    RowLayout {
                                        Layout.fillWidth: true
                                        spacing: Theme.spaceSm

                                        CheckBox {
                                            id: subChk
                                            objectName: "channelSubscribeCheckbox_" + String(chCard.modelData.channel_id || "")
                                            checked: !!chCard.modelData.subscribed
                                            text: qsTr("Subscribe")
                                            Accessible.name: text
                                            onToggled: channelsView.toggleSubscription(chCard.modelData, checked, chCard.modelData.auto_seed)
                                            contentItem: Label {
                                                text: subChk.text
                                                color: Theme.textPrimary
                                                font.pixelSize: 11
                                                leftPadding: subChk.indicator.width + 4
                                                verticalAlignment: Text.AlignVCenter
                                            }
                                        }

                                        CheckBox {
                                            id: seedChk
                                            objectName: "channelAutoSeedCheckbox_" + String(chCard.modelData.channel_id || "")
                                            checked: !!chCard.modelData.auto_seed
                                            text: qsTr("Auto-Seed")
                                            Accessible.name: text
                                            Accessible.description: qsTr("Auto-Seed Supporter Mode pulls and seeds every new release from this channel")
                                            onToggled: channelsView.toggleSubscription(chCard.modelData, true, checked)
                                            contentItem: Label {
                                                text: seedChk.text
                                                color: seedChk.checked ? Theme.accent : Theme.textSecondary
                                                font.pixelSize: 11
                                                font.bold: seedChk.checked
                                                leftPadding: seedChk.indicator.width + 4
                                                verticalAlignment: Text.AlignVCenter
                                            }
                                            HoverToolTip { text: qsTr("Proactively seed every new release in your pool") }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // RIGHT: Release Feed
            ScrollView {
                Layout.fillWidth: true
                Layout.fillHeight: true
                contentWidth: availableWidth
                clip: true

                ColumnLayout {
                    width: parent.width
                    spacing: Theme.spaceMd

                    // Selected Channel Header
                    Rectangle {
                        visible: channelsView.selectedChannel !== null
                        Layout.fillWidth: true
                        implicitHeight: selChCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: selChCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: 6

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: channelsView.selectedChannel ? channelsView.selectedChannel.name : ""
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontLg
                                    font.bold: true
                                }
                                Button {
                                    objectName: "publishHereButton"
                                    text: qsTr("Publish Here")
                                    onClicked: channelsView.openPublishDialog(channelsView.selectedChannel)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                                    contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                }
                            }

                            Label {
                                visible: channelsView.selectedChannel && channelsView.selectedChannel.description
                                Layout.fillWidth: true
                                text: channelsView.selectedChannel ? channelsView.selectedChannel.description : ""
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                wrapMode: Text.Wrap
                            }

                            Flow {
                                Layout.fillWidth: true
                                spacing: Theme.spaceXs

                                Repeater {
                                    model: channelsView.selectedChannel && channelsView.selectedChannel.bound_groups
                                        ? channelsView.selectedChannel.bound_groups
                                        : []
                                    delegate: Rectangle {
                                        required property var modelData
                                        implicitHeight: 20
                                        implicitWidth: bgLbl.implicitWidth + 12
                                        radius: Theme.radiusPill
                                        color: Theme.bgSurface
                                        border.color: Theme.borderSubtle
                                        Label {
                                            id: bgLbl
                                            anchors.centerIn: parent
                                            text: modelData.name + " (" + (modelData.tier_label ? modelData.tier_label : modelData.tier) + ")"
                                            color: Theme.textSecondary
                                            font.pixelSize: 10
                                        }
                                    }
                                }
                            }

                            RowLayout {
                                visible: channelsView.selectedChannel && channelsView.selectedChannel.visibility_locked_isolated
                                Layout.fillWidth: true
                                spacing: 4
                                Icon {
                                    name: "lock"
                                    size: Theme.iconXs
                                    color: Theme.visibilityIsolated
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: channelsView.selectedChannel && channelsView.selectedChannel.visibility_lock_reason
                                        ? channelsView.selectedChannel.visibility_lock_reason
                                        : qsTr("Releases are locked to ISOLATED.")
                                    color: Theme.visibilityIsolated
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }
                            }
                        }
                    }

                    // Chronological Release Feed Cards
                    Repeater {
                        model: channelsView.releasesList

                        delegate: Rectangle {
                            id: relCard
                            required property var modelData
                            Layout.fillWidth: true
                            implicitHeight: relCol.implicitHeight + Theme.spaceMd * 2
                            radius: Theme.radiusMd
                            color: Theme.bgElevated
                            border.color: Theme.borderSubtle

                            ColumnLayout {
                                id: relCol
                                anchors.fill: parent
                                anchors.margins: Theme.spaceMd
                                spacing: Theme.spaceSm

                                RowLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceSm

                                    ColumnLayout {
                                        Layout.fillWidth: true
                                        spacing: 2

                                        Label {
                                            Layout.fillWidth: true
                                            text: relCard.modelData.title
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontMd
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }

                                        Label {
                                            Layout.fillWidth: true
                                            text: qsTr("Release #%1  •  Maintainer: %2  •  %3")
                                                .arg(relCard.modelData.sequence_number ? relCard.modelData.sequence_number : 1)
                                                .arg(relCard.modelData.maintainer_label ? relCard.modelData.maintainer_label : qsTr("Author"))
                                                .arg(channelsView.hasBridge ? coreBridge.formatUnixTimestamp(relCard.modelData.published_at) : "")
                                            color: Theme.textMuted
                                            font.pixelSize: 11
                                            elide: Text.ElideRight
                                        }
                                    }

                                    VisibilityBadge {
                                        visibilityMode: relCard.modelData.swarm_visibility ? relCard.modelData.swarm_visibility : "ISOLATED"
                                        compact: true
                                    }

                                    Button {
                                        id: playRelBtn
                                        objectName: "playReleaseButton"
                                        enabled: relCard.modelData.tracks && relCard.modelData.tracks.length > 0
                                        Accessible.name: qsTr("Play release")
                                        HoverToolTip { text: qsTr("Play this release from its first track") }
                                        onClicked: channelsView.playTrackList(relCard.modelData.tracks, 0, false)
                                        background: Rectangle {
                                            radius: Theme.radiusPill
                                            color: playRelBtn.enabled ? (playRelBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                                        }
                                        contentItem: Item {
                                            RowLayout {
                                                anchors.fill: parent
                                                anchors.leftMargin: 12
                                                anchors.rightMargin: 12
                                                spacing: 4
                                                Icon {
                                                    name: "play_arrow"
                                                    size: Theme.iconSm
                                                    color: playRelBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                                }
                                                Label {
                                                    text: qsTr("Play Release")
                                                    color: playRelBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                                    font.bold: true
                                                    font.pixelSize: Theme.fontXs
                                                }
                                            }
                                        }
                                    }
                                }

                                Label {
                                    visible: relCard.modelData.release_notes && relCard.modelData.release_notes.length > 0
                                    Layout.fillWidth: true
                                    text: relCard.modelData.release_notes ? relCard.modelData.release_notes : ""
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                    wrapMode: Text.Wrap
                                }

                                // Track List
                                Repeater {
                                    model: relCard.modelData.tracks ? relCard.modelData.tracks : []

                                    delegate: Rectangle {
                                        id: trRow
                                        required property int index
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: 34
                                        radius: Theme.radiusSm
                                        color: trMouse.containsMouse ? Theme.bgHover : Theme.bgSurface

                                        // UI Milestone 18: shared reactive identity; the view never
                                        // calls the C++ predicate directly (grep gate).
                                        NowPlayingScope {
                                            id: trNowPlaying
                                            trackKey: trRow.modelData.track_key ? String(trRow.modelData.track_key) : ""
                                            recordingMbid: trRow.modelData.recording_mbid ? String(trRow.modelData.recording_mbid) : ""
                                            artistName: trRow.modelData.artist_name ? String(trRow.modelData.artist_name) : ""
                                            title: trRow.modelData.title ? String(trRow.modelData.title) : ""
                                        }

                                        readonly property bool isCurrent: trNowPlaying.isCurrent

                                        RowLayout {
                                            anchors.fill: parent
                                            anchors.leftMargin: Theme.spaceSm
                                            anchors.rightMargin: Theme.spaceSm
                                            spacing: Theme.spaceSm

                                            Item {
                                                Layout.preferredWidth: 24
                                                implicitHeight: 18
                                                Label {
                                                    anchors.centerIn: parent
                                                    visible: !trRow.isCurrent
                                                    text: String(trRow.modelData.track_number > 0 ? trRow.modelData.track_number : (trRow.index + 1))
                                                    color: Theme.textMuted
                                                    font.pixelSize: Theme.fontXs
                                                }
                                                NowPlayingIndicator {
                                                    anchors.centerIn: parent
                                                    visible: trRow.isCurrent
                                                    active: trRow.isCurrent
                                                    paused: trNowPlaying.isPaused
                                                }
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                Layout.minimumWidth: 60
                                                text: (trRow.modelData.title || qsTr("Untitled")) + (trRow.modelData.artist_name ? " — " + trRow.modelData.artist_name : "")
                                                color: trRow.isCurrent ? Theme.accent : Theme.textPrimary
                                                font.pixelSize: Theme.fontSm
                                                elide: Text.ElideRight
                                                maximumLineCount: 1
                                            }

                                            Label {
                                                Layout.minimumWidth: 36
                                                horizontalAlignment: Text.AlignRight
                                                text: {
                                                    var dur = Number(trRow.modelData.duration_ms || 0)
                                                    if (dur > 0) {
                                                        return channelsView.hasBridge ? coreBridge.formatDurationMs(dur) : "--:--"
                                                    }
                                                    return channelsView.hasBridge && trRow.modelData.size_bytes > 0
                                                        ? coreBridge.formatBytes(trRow.modelData.size_bytes)
                                                        : "--:--"
                                                }
                                                color: Theme.textMuted
                                                font.pixelSize: Theme.fontXs
                                            }
                                        }

                                        MouseArea {
                                            id: trMouse
                                            objectName: "channelsTrackRow"
                                            anchors.fill: parent
                                            hoverEnabled: true
                                            cursorShape: Qt.PointingHandCursor
                                            Accessible.role: Accessible.ListItem
                                            Accessible.name: qsTr("Play %1 by %2")
                                                .arg(trRow.modelData.title ? trRow.modelData.title : qsTr("Untitled"))
                                                .arg(trRow.modelData.artist_name ? trRow.modelData.artist_name : qsTr("unknown artist"))
                                            onClicked: channelsView.playTrackList(relCard.modelData.tracks, trRow.index, false)
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // Empty Releases State
                    Rectangle {
                        visible: channelsView.selectedChannel !== null && channelsView.releasesList.length === 0
                        Layout.fillWidth: true
                        implicitHeight: 110
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: Theme.borderSubtle

                        Label {
                            anchors.centerIn: parent
                            text: qsTr("No releases published in this channel yet. Click \"Publish Here\" to broadcast a release.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                            horizontalAlignment: Text.AlignHCenter
                            width: parent.width - 32
                        }
                    }

                    Item { implicitHeight: Theme.spaceMd }
                }
            }
        }
    }
}
