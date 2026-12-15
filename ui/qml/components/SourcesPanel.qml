import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: sourcesPanel

    signal openAddons()
    signal pinSourceRequested(var track, string candidateId)

    property string reqCacheDebridId: ""
    property string debridBanner: ""

    // UI M26 source-peer requests
    property var sourceRequests: []
    property string sourceRequestBanner: ""
    property string reqSourceRequestsId: ""
    property string reqSourceAskId: ""
    property string reqSourceDismissId: ""
    property string reqSourcePeersId: ""
    property string reqSourceStatusId: ""
    property string reqSourceCancelId: ""
    property string cancelRequestId: ""
    // Core M18.1 lifecycle: true when the local daemon can actually cancel a
    // requester request (CancelDebridSource). False keeps legacy "Stop waiting".
    property bool sourceRequestsCancelable: false
    property var sourcePeerList: []
    readonly property var sourceCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool sourceFeatureSupported: !!(sourceCaps.probed && sourceCaps.debrid_source && sourceCaps.debrid_source.supported)
    readonly property int sourceRequestActiveCount: {
        var count = 0
        for (var i = 0; i < sourcesPanel.sourceRequests.length; i++) {
            var req = sourcesPanel.sourceRequests[i]
            if (req && !req.dismissed && req.state !== "VERIFIED" && req.state !== "SEEDING" && req.state !== "EXPIRED" &&
                req.state !== "FAILED" && req.state !== "CANCELLED" && req.state !== "REJECTED") count++
        }
        return count
    }

    property var menuCandidate: null
    property string keyboardRegion: "drawer"
    property string listIdPrefix: ""

    function focusFirst() {
        return sourcesCandidatesList.focusFirst()
    }

    function cacheOnDebrid(candidate) {
        if (!hasBridge || !candidate) return
        var infoHash = candidate.info_hash ? String(candidate.info_hash) : ""
        if (infoHash.length !== 40) {
            sourcesPanel.debridBanner = qsTr("This source has no v1 info hash.")
            return
        }
        var track = sourcesPanel.targetTrack
        var tracks = []
        if (track && track.title) {
            tracks.push({
                recording_mbid: track.recording_mbid || "",
                title: track.title,
                artist_name: track.artist_name || "",
                album_title: track.album_title || "",
                track_number: track.track_number || 0,
                disc_number: track.disc_number || 0,
                duration_ms: track.duration_ms || 0
            })
        }
        var params = {
            info_hash: infoHash,
            album_mbid: track && track.album_mbid ? track.album_mbid : "",
            album_title: track && track.album_title ? track.album_title : "",
            artist_name: track && track.artist_name ? track.artist_name : "",
            tracks: tracks
        }
        if (candidate.debrid_provider_id) params.provider_id = String(candidate.debrid_provider_id)
        // UI M58: cache exactly this track. The candidate already identifies the
        // torrent file; without it the request stays unscoped and the core refuses
        // rather than caching every audio file of the torrent.
        if (candidate.file_index !== undefined && candidate.file_index !== null && Number(candidate.file_index) >= 0) {
            params.files = [{ index: Number(candidate.file_index) }]
        }
        sourcesPanel.debridBanner = qsTr("Requesting server-side cache...")
        sourcesPanel.reqCacheDebridId = coreBridge.callAsyncParams("debrid.cloud.submit", params)
    }

    function openSourceMenu(anchor, x, y, candidate) {
        sourcesPanel.menuCandidate = candidate
        sourceMenu.openFor(anchor, MenuActions.source({
            candidate: candidate,
            hasTargetTrack: sourcesPanel.hasTargetTrack,
            sourceRequestsSupported: sourcesPanel.sourceFeatureSupported
        }), x, y)
    }

    function refreshSourceRequests() {
        if (!hasBridge || reqSourceRequestsId.length > 0) return
        reqSourceRequestsId = coreBridge.callAsyncParams("debrid.source.requests.list", {})
    }

    function applySourceRequests(data) {
        if (data && data.requests !== undefined) sourcesPanel.sourceRequests = data.requests ? data.requests : []
    }

    function askSourcePeer(candidate) {
        if (!hasBridge || !candidate) return
        sourcesPanel.reqSourcePeersId = coreBridge.callAsyncParams("debrid.source.peers.list", {})
        sourcePeerDialogHandle.openFor(candidate, sourcesPanel.targetTrack, sourcesPanel.sourcePeerList)
    }

    function submitSourceRequest(payload) {
        if (!hasBridge) return
        sourcesPanel.sourceRequestBanner = qsTr("Asking the source peer...")
        sourcesPanel.reqSourceAskId = coreBridge.callAsyncParams("debrid.source.request", payload)
    }

    function dismissSourceRequest(requestId) {
        if (!hasBridge || !requestId) return
        sourcesPanel.reqSourceDismissId = coreBridge.callAsyncParams("debrid.source.request.dismiss", {
            request_id: String(requestId)
        })
    }

    function refreshSourceCancelability() {
        if (!hasBridge) return
        sourcesPanel.reqSourceStatusId = coreBridge.callAsyncParams("debrid.source.status", {})
    }

    function cancelSourceRequest(requestId) {
        if (!hasBridge || !requestId) return
        sourcesPanel.sourceRequestBanner = qsTr("Asking the source peer to cancel...")
        sourcesPanel.cancelRequestId = String(requestId)
        sourcesPanel.reqSourceCancelId = coreBridge.callAsyncParams("debrid.source.request.cancel", {
            request_id: String(requestId)
        })
    }

    function cancelBannerCopy(request) {
        if (!request) return qsTr("Tracking stopped on this device.")
        if (request.retention_continues) {
            return qsTr("Tracking stopped. The source peer keeps the retained copy until it expires.")
        }
        if (request.owner_fill_may_continue) {
            return qsTr("Tracking stopped on this device. The source peer may still be working on this request.")
        }
        if (request.cancel_confirmed) {
            return qsTr("Request cancelled. The source peer stopped working on it.")
        }
        return qsTr("Tracking stopped on this device.")
    }

    function playSourceRequest(request) {
        if (!sourcesPanel.hasCtrl || !request || !request.play_candidate) return
        audioController.selectStreamCandidate(request.play_candidate, request.track ? request.track : sourcesPanel.targetTrack)
    }

    function sourceRequestStateText(request) {
        if (!request) return ""
        switch (request.state) {
        case "QUEUED": return qsTr("Waiting for the source peer")
        case "FETCHING": return qsTr("Source peer is fetching")
        case "VERIFIED": return qsTr("Ready to stream")
        case "SEEDING": return qsTr("Seeding the public swarm")
        case "EXPIRED": return qsTr("Source peer stopped retaining it")
        case "FAILED": return qsTr("Failed")
        case "CANCELLED": return request && request.revoked_after_verified
            ? qsTr("Revoked by the source peer")
            : qsTr("Cancelled")
        case "REJECTED": return qsTr("Declined by the source peer")
        default: return String(request.state || "")
        }
    }

    function sourceRequestSummary(request) {
        if (!request) return ""
        var parts = []
        if (request.error_copy && String(request.error_copy).length > 0) parts.push(String(request.error_copy))
        var hash = request.info_hash ? String(request.info_hash) : ""
        if (hash.length > 12) hash = hash.substring(0, 8) + "…" + hash.substring(hash.length - 4)
        if (hash.length > 0) parts.push(qsTr("%1 file %2").arg(hash).arg(Number(request.file_index || 0)))
        if (request.state === "VERIFIED") parts.push(qsTr("retained by the source peer for a limited time"))
        return parts.join(" • ")
    }

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    property var albumWarmup: ({})
    readonly property var targetTrack: {
        if (!hasCtrl) return ({})
        if (audioController.inspectedTrack && audioController.inspectedTrack.title) {
            return audioController.inspectedTrack
        }
        return audioController.currentTrack ? audioController.currentTrack : ({})
    }
    readonly property string targetAlbumMbid: targetTrack && targetTrack.album_mbid ? String(targetTrack.album_mbid) : ""
    readonly property bool albumWarmupVisible: {
        if (!albumWarmup || !albumWarmup.state) return false
        if (albumWarmup.state !== "warming" && albumWarmup.state !== "ready" && albumWarmup.state !== "partial" && albumWarmup.state !== "failed") return false
        return targetAlbumMbid.length > 0 && albumWarmup.album_mbid === targetAlbumMbid
    }
    readonly property bool hasTargetTrack: !!(targetTrack && (targetTrack.title || targetTrack.recording_mbid))
    readonly property var candidatesList: hasCtrl && audioController.resolvedCandidates ? audioController.resolvedCandidates : []
    readonly property string orderingSummaryText: {
        if (hasCtrl && audioController.sourcesOrderingSummary && String(audioController.sourcesOrderingSummary).length > 0) {
            return String(audioController.sourcesOrderingSummary)
        }
        return qsTr("Local → Internet Archive → Debrid Cached → PeerPolis Groups → Public Swarm → YouTube Music")
    }
    readonly property var providerErrorsList: hasCtrl && audioController.providerErrors ? audioController.providerErrors : []
    // UI Milestone 35: progressive phase copy. These helpers tolerate the test
    // double and older cores by treating unknown phases as "resolving".
    readonly property bool sourcesSearchActive: hasCtrl && (audioController.sourcesLoading || audioController.sourcesPartial)
    readonly property string sourcesPhaseText: {
        if (!hasCtrl) return ""
        var phase = audioController.sourcesPhase ? String(audioController.sourcesPhase) : ""
        if (phase === "local" || phase === "resolving") {
            return qsTr("Searching local & group sources… %1 found").arg(candidatesList.length)
        }
        if (phase === "provider") {
            var total = Number(audioController.sourcesProvidersTotal || 0)
            var done = Number(audioController.sourcesProvidersDone || 0)
            if (total > 0) {
                return qsTr("Searching %1 addons… %2 of %3 done").arg(total).arg(done).arg(total)
            }
            return qsTr("Searching external addons… %1 found").arg(candidatesList.length)
        }
        if (phase === "external_done") {
            return qsTr("Search complete — %1 sources found").arg(candidatesList.length)
        }
        if (phase === "timeout" || phase === "partial") {
            return qsTr("Search timed out — showing the sources found so far.")
        }
        if (phase === "canceled") {
            return qsTr("Search canceled — showing the sources found so far.")
        }
        return qsTr("Resolving stream sources across tiers…")
    }
    readonly property string sourcesCachedText: {
        if (!hasCtrl || !audioController.sourcesCached) return ""
        var ageSec = Math.max(0, Math.round(Number(audioController.sourcesCachedAgeMs || 0) / 1000))
        return qsTr("Cached · %1s ago").arg(ageSec)
    }
    function providerStatesText() {
        if (!hasCtrl || !audioController.sourcesProviderStates) return ""
        var parts = []
        var states = audioController.sourcesProviderStates
        for (var i = 0; i < states.length; ++i) {
            var entry = states[i]
            if (!entry) continue
            var name = entry.name ? String(entry.name) : qsTr("Addon")
            var state = entry.state ? String(entry.state) : ""
            var suffix = state === "ok" ? qsTr("%1 results").arg(Number(entry.candidate_count || 0))
                       : (state === "timeout" ? qsTr("timed out")
                       : (state === "error" ? qsTr("failed")
                       : (state === "skipped" ? qsTr("skipped") : qsTr("searching"))))
            parts.push(name + " · " + suffix)
        }
        return parts.join("  •  ")
    }
    readonly property var daemonCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool externalStreamsProbed: !!daemonCaps.probed
    readonly property bool externalStreamsSupported: !!(daemonCaps.external_streams && daemonCaps.external_streams.supported)
    readonly property bool youtubeSupported: !!(daemonCaps.probed && daemonCaps.youtube && daemonCaps.youtube.supported)
    // UI Milestone 63 (D5): the unified action is disabled only when no external
    // source at all can answer; a disabled YouTube Music alone keeps it enabled.
    readonly property bool coreOnline: hasBridge && coreBridge.coreConnected
    readonly property bool hasAnyExternalSource: (hasCtrl && audioController.externalAvailable) || youtubeSupported
    readonly property bool canSearchAll: hasCtrl && coreOnline && hasAnyExternalSource
    readonly property string searchAllDisabledReason: {
        if (!hasCtrl) return qsTr("Go core is not connected.")
        if (!coreOnline) return qsTr("peerpolisd is offline — start it to search addons.")
        if (!hasAnyExternalSource) return qsTr("No external sources are enabled. Add one in Settings → Addons.")
        return ""
    }
    readonly property bool hasYouTubeCandidate: {
        for (var i = 0; i < candidatesList.length; ++i) {
            var c = candidatesList[i]
            if (c && (c.delivery === "youtube_music" || c.provider_kind === "youtube_music")) {
                return true
            }
        }
        return false
    }
    readonly property string externalStreamsMessage: {
        if (!hasBridge) return ""
        var msgs = coreBridge.daemonCapabilityMessages
        return msgs && msgs.external_streams ? msgs.external_streams : ""
    }

    // Managed tracker usage chip (UI Milestone 14). The panel only renders the
    // `trackers.usage` projection; no tracker URL is ever shown here.
    property var trackerUsage: ({})
    property string trackerUsageReqId: ""
    property bool trackerUsageDirty: false
    readonly property string trackerMasterState: trackerUsage && trackerUsage.injection_mode
        ? String(trackerUsage.injection_mode) : ""
    readonly property bool trackerGated: trackerMasterState === "gated"
    readonly property int trackerUsageTotal: trackerUsage && trackerUsage.total !== undefined
        ? Number(trackerUsage.total) : 0
    readonly property int trackerUsageEnabledOpen: trackerUsage && trackerUsage.enabled_open !== undefined
        ? Number(trackerUsage.enabled_open) : 0
    readonly property bool trackerMasterOn: trackerUsage && trackerUsage.use_managed_trackers !== undefined
        ? !!trackerUsage.use_managed_trackers : true
    readonly property string trackerChipText: {
        if (!hasBridge || !coreBridge.coreConnected) return ""
        if (trackerUsageTotal <= 0) return ""
        if (trackerGated) return qsTr("Managed trackers: paused")
        if (trackerUsageEnabledOpen > 0 && trackerMasterOn && trackerMasterState === "active") {
            return qsTr("Managed trackers: %1").arg(trackerUsageEnabledOpen)
        }
        if (!trackerMasterOn) return qsTr("Managed trackers: off")
        return ""
    }
    readonly property bool trackerChipVisible: trackerChipText.length > 0
    readonly property string trackerChipTooltip: trackerGated
        ? qsTr("Managed tracker injection is paused until peerpolisd can guarantee group isolation.")
        : qsTr("Open public trackers enabled in Settings are appended to external public stream requests when they are not already in the source.")

    function refreshTrackerUsage() {
        if (!hasBridge || !coreBridge.coreConnected) {
            trackerUsage = ({})
            return
        }
        if (trackerUsageReqId.length > 0) {
            trackerUsageDirty = true
            return
        }
        trackerUsageDirty = false
        trackerUsageReqId = coreBridge.callAsyncParams("trackers.usage", {})
    }

    function tierBadgeColor(tier, availTier) {
        if (availTier && availTier.length > 0) {
            return Theme.availabilityColor(availTier)
        }
        switch (tier) {
        case 1: return Theme.tierLocal
        case 2: return Theme.tierPrivateGroup
        case 3: return Theme.tierPublicGroup
        case 4: return Theme.tierExternal
        default: return Theme.tierUnknown
        }
    }

    function tierDisplayLabel(tier, sourceLabel) {
        if (sourceLabel && sourceLabel.length > 0) return sourceLabel
        switch (tier) {
        case 1: return qsTr("Local / Pool")
        case 2: return qsTr("Private Group")
        case 3: return qsTr("Public Group")
        case 4: return qsTr("External Addon")
        default: return qsTr("Source")
        }
    }

    function formatCodecPill(codec, bitrateKbps, sampleRateHz, bitDepth, compact, qualityProbed) {
        var text = Theme.formatAudioQuality(codec, bitrateKbps, sampleRateHz, bitDepth, compact === true)
        if (text.length === 0) return ""
        var hasDetails = Number(bitrateKbps || 0) > 0
            || Number(sampleRateHz || 0) > 0
            || Number(bitDepth || 0) > 0
        if (qualityProbed === false && hasDetails) {
            return text + " " + qsTr("(hint)")
        }
        return text
    }

    function deliveryChipText(candidate) {
        if (!candidate) return qsTr("Debrid")
        var provider = candidate.debrid_provider_name ? candidate.debrid_provider_name
            : (candidate.debrid_provider_id ? candidate.debrid_provider_id : "")
        return provider.length > 0 ? qsTr("Debrid • %1").arg(provider) : qsTr("Debrid")
    }

    contentWidth: availableWidth
    clip: true

    ColumnLayout {
        width: sourcesPanel.availableWidth
        spacing: Theme.spaceMd

        Label {
            objectName: "sourcesDebridBanner"
            Layout.fillWidth: true
            visible: sourcesPanel.debridBanner.length > 0
            text: sourcesPanel.debridBanner
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
        }

        ColumnLayout {
            objectName: "sourcesRequestSection"
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceSm
            visible: sourcesPanel.sourceFeatureSupported && sourcesPanel.sourceRequests.length > 0
            spacing: 2

            Label {
                Layout.fillWidth: true
                text: qsTr("Source requests")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
            }

            Repeater {
                model: sourcesPanel.sourceRequests
                delegate: Rectangle {
                    required property var modelData
                    required property int index
                    Layout.fillWidth: true
                    implicitHeight: requestRow.implicitHeight + Theme.spaceXs * 2
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.color: Theme.borderSubtle

                    RowLayout {
                        id: requestRow
                        anchors.fill: parent
                        anchors.leftMargin: Theme.spaceSm
                        anchors.rightMargin: Theme.spaceSm
                        spacing: Theme.spaceSm

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 0
                            Label {
                                text: sourcesPanel.sourceRequestStateText(modelData)
                                color: modelData.state === "VERIFIED" ? Theme.accent
                                     : (modelData.state === "FAILED" || modelData.state === "REJECTED" ? Theme.statusError : Theme.textPrimary)
                                font.pixelSize: 10
                                font.bold: true
                            }
                            Label {
                                Layout.fillWidth: true
                                text: sourcesPanel.sourceRequestSummary(modelData)
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                elide: Text.ElideMiddle
                                textFormat: Text.PlainText
                            }
                        }

                        Button {
                            objectName: "sourceRequestPlay_" + index
                            visible: (modelData.state === "VERIFIED" || modelData.state === "SEEDING") && !!modelData.play_candidate
                            text: qsTr("Play")
                            Accessible.name: qsTr("Play the verified source request")
                            onClicked: sourcesPanel.playSourceRequest(modelData)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                            contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: 10; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Stream from the source peer's public swarm") }
                        }

                        Button {
                            objectName: sourcesPanel.sourceRequestsCancelable ? "sourceRequestCancel_" + index : "sourceRequestStopWaiting_" + index
                            visible: !modelData.dismissed && modelData.state !== "VERIFIED" &&
                                     modelData.state !== "SEEDING" && modelData.state !== "EXPIRED" && modelData.state !== "FAILED" &&
                                     modelData.state !== "CANCELLED" && modelData.state !== "REJECTED"
                            text: sourcesPanel.sourceRequestsCancelable ? qsTr("Cancel request") : qsTr("Stop waiting")
                            Accessible.name: sourcesPanel.sourceRequestsCancelable
                                ? qsTr("Cancel this source request")
                                : qsTr("Stop tracking this source request")
                            Accessible.description: sourcesPanel.sourceRequestsCancelable
                                ? qsTr("Asks the source peer to stop; a retained verified copy may stay available until it expires")
                                : qsTr("Stops tracking on this device only; the source peer may still spend provider quota on this request")
                            onClicked: sourcesPanel.sourceRequestsCancelable
                                ? sourcesPanel.cancelSourceRequest(modelData.request_id)
                                : sourcesPanel.dismissSourceRequest(modelData.request_id)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                            HoverToolTip {
                                text: sourcesPanel.sourceRequestsCancelable
                                    ? qsTr("Asks the source peer to stop; a retained verified copy may stay available until it expires")
                                    : qsTr("Stops tracking on this device only; the source peer may still spend provider quota on this request")
                            }
                        }
                    }
                }
            }

            Label {
                objectName: "sourcesSourceRequestBanner"
                Layout.fillWidth: true
                visible: sourcesPanel.sourceRequestBanner.length > 0
                text: sourcesPanel.sourceRequestBanner
                color: Theme.textSecondary
                font.pixelSize: 10
                wrapMode: Text.Wrap
                textFormat: Text.PlainText
            }
        }

        // Header + Refresh
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 2

                Label {
                    Layout.fillWidth: true
                    text: sourcesPanel.hasTargetTrack
                        ? (sourcesPanel.targetTrack.title ? sourcesPanel.targetTrack.title : qsTr("Selected Track"))
                        : qsTr("Stream Sources")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    elide: Text.ElideRight
                }

                Label {
                    Layout.fillWidth: true
                    visible: sourcesPanel.hasTargetTrack && !!(sourcesPanel.targetTrack.artist_name)
                    text: sourcesPanel.targetTrack.artist_name ? sourcesPanel.targetTrack.artist_name : ""
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }

            ToolButton {
                id: refreshSourcesBtn
                objectName: "sourcesRefreshButton"
                visible: sourcesPanel.hasTargetTrack
                enabled: sourcesPanel.hasCtrl
                implicitWidth: 28
                implicitHeight: 28
                Accessible.name: qsTr("Refresh stream sources")
                onClicked: {
                    if (sourcesPanel.hasCtrl) {
                        if (audioController.sourcesSearching) {
                            audioController.cancelSourceResolve()
                        }
                        audioController.resolveSourcesForTrack(
                            sourcesPanel.targetTrack,
                            audioController.externalQueried
                        )
                    }
                }
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: refreshSourcesBtn.hovered ? Theme.bgHover : Theme.bgElevated
                }
                contentItem: Icon {
                    name: "refresh"
                    size: Theme.iconSm
                    color: refreshSourcesBtn.enabled ? Theme.textPrimary : Theme.textMuted
                }
                HoverToolTip {
                    text: qsTr("Refresh stream sources")
                }
            }
        }

        Label {
            id: sourcesOrderingSummaryLbl
            objectName: "sourcesOrderingSummary"
            property bool hintStateBearing: true
            readonly property string stateHint: qsTr("Active source priority order configured in Settings")
            readonly property string stateName: sourcesPanel.orderingSummaryText
            visible: sourcesPanel.hasTargetTrack || sourcesPanel.candidatesList.length > 0
            Layout.fillWidth: true
            text: qsTr("Order: %1").arg(sourcesPanel.orderingSummaryText)
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap
            HoverToolTip { text: qsTr("Active source priority order configured in Settings") }
            Accessible.role: Accessible.StaticText
            Accessible.name: sourcesOrderingSummaryLbl.stateName
            Accessible.description: sourcesOrderingSummaryLbl.stateHint
        }

        // Managed tracker usage chip (shared Settings state, no tracker URLs).
        Rectangle {
            id: trackerUsageChip
            objectName: "trackerUsageChip"
            visible: sourcesPanel.trackerChipVisible
            Layout.alignment: Qt.AlignLeft
            implicitHeight: 22
            implicitWidth: trackerUsageChipLabel.implicitWidth + 16
            radius: Theme.radiusPill
            color: Theme.bgSurface
            border.color: sourcesPanel.trackerGated ? Theme.statusWarning : Theme.borderSubtle
            border.width: 1

            Label {
                id: trackerUsageChipLabel
                objectName: "trackerUsageChipText"
                anchors.centerIn: parent
                text: sourcesPanel.trackerChipText
                color: sourcesPanel.trackerGated ? Theme.statusWarning : Theme.textSecondary
                font.pixelSize: 10
                font.bold: true
            }

            HoverToolTip {
                objectName: "trackerUsageChipTooltip"
                text: sourcesPanel.trackerChipTooltip
            }
        }

        Item {
            objectName: "albumWarmupChip"
            visible: sourcesPanel.albumWarmupVisible
            Layout.alignment: Qt.AlignLeft
            implicitHeight: 24
            implicitWidth: 260
            WarmupStatePill {
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                warmup: sourcesPanel.albumWarmup
            }
        }

        Label {
            objectName: "sourcesBufferStatus"
            visible: sourcesPanel.hasCtrl && audioController.isBuffering
            Layout.fillWidth: true
            text: sourcesPanel.hasCtrl ? audioController.bufferStatusText : ""
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            elide: Text.ElideRight
        }

        // Active Stream Telemetry Card
        Rectangle {
            visible: sourcesPanel.hasCtrl && audioController.currentStreamUrl.toString().length > 0
            Layout.fillWidth: true
            implicitHeight: telemetryCol.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.accent
            border.width: 1

            ColumnLayout {
                id: telemetryCol
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: 4

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Active Stream Telemetry")
                        color: Theme.accent
                        font.pixelSize: 10
                        font.bold: true
                    }

                    Label {
                        objectName: "sourcesActiveQualityText"
                        readonly property string qualityText: sourcesPanel.hasCtrl
                            ? sourcesPanel.formatCodecPill(
                                  audioController.streamCodec,
                                  audioController.streamBitrateKbps,
                                  audioController.streamSampleRateHz,
                                  audioController.streamBitDepth,
                                  false,
                                  audioController.streamQualityProbed)
                            : ""
                        visible: qualityText.length > 0
                        text: qualityText
                        color: Theme.textPrimary
                        font.pixelSize: 10
                        font.bold: true
                    }
                }

                Label {
                    objectName: "sourcesActiveOriginText"
                    readonly property string formattedOrigin: sourcesPanel.hasCtrl
                        ? Theme.formatStreamOrigin(
                              audioController.streamTier,
                              audioController.streamProviderName,
                              audioController.streamSourceLabel,
                              audioController.streamDelivery,
                              audioController.streamProviderKind,
                              audioController.streamGroupName,
                              audioController.streamDebridProviderName,
                              false)
                        : ""
                    Layout.fillWidth: true
                    text: sourcesPanel.hasCtrl
                        ? (formattedOrigin.length > 0
                            ? formattedOrigin
                            : (sourcesPanel.tierDisplayLabel(audioController.streamTier, audioController.streamSourceLabel)
                                + (audioController.streamProviderName.length > 0
                                    && audioController.streamProviderName !== sourcesPanel.tierDisplayLabel(audioController.streamTier, audioController.streamSourceLabel)
                                    ? " • " + audioController.streamProviderName : "")))
                        : ""
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }

                // UI Milestone 89: availability/storage is separate from the
                // original download source and reciprocal seeding state.
                Label {
                    objectName: "sourcesActiveAvailability"
                    visible: sourcesPanel.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                        && audioController.streamIsLocal
                    Layout.fillWidth: true
                    text: qsTr("Available offline • Local Library")
                    color: Theme.statusWarning
                    font.pixelSize: 10
                    font.bold: true
                }

                Label {
                    objectName: "sourcesActiveOriginalSource"
                    visible: sourcesPanel.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                        && audioController.streamIsLocal
                    readonly property string originText: sourcesPanel.hasCtrl
                        ? Theme.formatStreamOrigin(
                              audioController.streamTier,
                              audioController.streamProviderName,
                              audioController.streamSourceLabel,
                              audioController.streamDelivery,
                              audioController.streamProviderKind,
                              audioController.streamGroupName,
                              audioController.streamDebridProviderName,
                              false)
                        : ""
                    Layout.fillWidth: true
                    text: originText.length > 0
                        ? qsTr("Downloaded from %1").arg(originText)
                        : qsTr("Local Library (origin unknown)")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }

                Label {
                    objectName: "sourcesActiveSeedingStatus"
                    visible: sourcesPanel.hasCtrl && audioController.currentStreamUrl.toString().length > 0
                        && audioController.streamIsLocal
                    Layout.fillWidth: true
                    text: sourcesPanel.hasCtrl && audioController.streamIsLocal
                        ? Theme.formatSeedingStatus(audioController.streamSeedingActive,
                                                    audioController.streamUploadedBytes,
                                                    audioController.streamProviderKind,
                                                    audioController.streamDelivery,
                                                    true)
                        : ""
                    color: Theme.textSecondary
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    VisibilityBadge {
                        visibilityMode: sourcesPanel.hasCtrl ? audioController.streamVisibility : ""
                        seeders: sourcesPanel.hasCtrl ? audioController.streamSeeders : -1
                        compact: true
                    }

                    Label {
                        visible: sourcesPanel.hasCtrl && (audioController.streamLeechers > 0 || audioController.streamActivePeers > 0)
                        text: sourcesPanel.hasCtrl
                            ? qsTr("%1 leech • %2 peers").arg(audioController.streamLeechers).arg(audioController.streamActivePeers)
                            : ""
                        color: Theme.textMuted
                        font.pixelSize: 10
                    }
                }

                Label {
                    visible: sourcesPanel.hasCtrl && (audioController.streamDelivery === "youtube_music" || audioController.streamTier === 3 || audioController.streamTier === 4 || audioController.streamVisibility === "PUBLIC_OPEN")
                    Layout.fillWidth: true
                    text: (sourcesPanel.hasCtrl && audioController.streamDelivery === "youtube_music")
                        ? qsTr("Streamed via peerpolisd loopback proxy.")
                        : qsTr("Reciprocal public seeding active via peerpolisd.")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }
            }
        }

        // UI Milestone 35: progressive phase header. It never disables rows; it
        // only reports what is still being searched and offers a bounded stop.
        ColumnLayout {
            visible: sourcesPanel.hasCtrl && (sourcesPanel.sourcesSearchActive || audioController.openingCandidate)
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                BusyIndicator {
                    running: sourcesPanel.hasCtrl
                             && (sourcesPanel.sourcesSearchActive || audioController.openingCandidate)
                    implicitWidth: 18
                    implicitHeight: 18
                }

                Label {
                    objectName: "sourcesPhaseText"
                    Layout.fillWidth: true
                    text: (sourcesPanel.hasCtrl && audioController.openingCandidate)
                        ? qsTr("Inspecting torrent & matching track via peerpolisd...")
                        : sourcesPanel.sourcesPhaseText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Button {
                    id: stopSourcesBtn
                    objectName: "sourcesStopSearchButton"
                    visible: sourcesPanel.hasCtrl && audioController.sourcesSearching && !audioController.openingCandidate
                    Layout.preferredWidth: 58
                    implicitHeight: 24
                    text: qsTr("Stop")
                    Accessible.name: qsTr("Stop searching for sources")
                    onClicked: if (sourcesPanel.hasCtrl) audioController.cancelSourceResolve()
                    background: Rectangle {
                        radius: Theme.radiusSm
                        color: stopSourcesBtn.hovered ? Theme.bgHover : Theme.bgElevated
                        border.color: Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: Label {
                        text: stopSourcesBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }

            Label {
                objectName: "sourcesProviderStates"
                Layout.fillWidth: true
                visible: text.length > 0
                text: sourcesPanel.providerStatesText()
                color: Theme.textMuted
                font.pixelSize: 10
                wrapMode: Text.Wrap
            }

            ColumnLayout {
                visible: sourcesPanel.hasCtrl && sourcesPanel.candidatesList.length === 0
                         && audioController.sourcesSearching
                Layout.fillWidth: true
                spacing: Theme.spaceXs

                Repeater {
                    model: 3
                    delegate: Skeleton {
                        Layout.fillWidth: true
                        implicitHeight: 54
                        variant: "block"
                    }
                }
            }
        }

        // External stream capability notice (daemon probe)
        CapabilityNotice {
            objectName: "sourcesCapabilityNotice"
            probed: sourcesPanel.externalStreamsProbed
            supported: sourcesPanel.externalStreamsSupported
            message: sourcesPanel.externalStreamsMessage
        }

        // UI Milestone 63 (D5): one external-search action. It replaces both the
        // dedicated "Search YouTube Music" button and the generic addon button;
        // the automatic pass already searches every enabled provider, so this is
        // only needed for an explicit refresh or after a terminal state.
        Rectangle {
            objectName: "sourcesSearchAllBox"
            visible: sourcesPanel.hasTargetTrack && sourcesPanel.hasCtrl
                && !sourcesPanel.sourcesSearchActive && !audioController.openingCandidate
            Layout.fillWidth: true
            implicitHeight: searchAllCol.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: searchAllCol
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                Label {
                    Layout.fillWidth: true
                    text: sourcesPanel.hasCtrl && audioController.externalFallbackNeeded
                        ? qsTr("No PeerPolis group sources matched. Search every configured addon?")
                        : qsTr("Search every enabled addon at once (YouTube Music included).")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Button {
                    id: searchAllSourcesBtn
                    objectName: "sourcesSearchAllButton"
                    Layout.fillWidth: true
                    enabled: sourcesPanel.canSearchAll
                    text: qsTr("Search all sources")
                    Accessible.name: text
                    onClicked: if (sourcesPanel.hasCtrl) audioController.searchAllSources()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: searchAllSourcesBtn.enabled
                            ? (searchAllSourcesBtn.hovered ? Theme.accentHover : Theme.accent)
                            : Theme.bgElevated
                        border.color: Theme.borderSubtle
                        border.width: searchAllSourcesBtn.enabled ? 0 : 1
                    }
                    contentItem: Label {
                        text: searchAllSourcesBtn.text
                        color: searchAllSourcesBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                    HoverToolTip {
                        text: qsTr("Search every enabled addon at once, YouTube Music included. It never starts a second search while one is already running.")
                    }
                }

                Label {
                    objectName: "sourcesSearchAllReason"
                    Layout.fillWidth: true
                    visible: text.length > 0
                    text: sourcesPanel.canSearchAll ? "" : sourcesPanel.searchAllDisabledReason
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }
            }
        }

        // UI Milestone 63 (D3): the direct-YouTube fallback says so instead of
        // leaving the user with an unexplained spinner.
        Label {
            objectName: "sourcesFallbackBanner"
            visible: sourcesPanel.hasCtrl && audioController.playFallbackNotice.length > 0
            Layout.fillWidth: true
            text: sourcesPanel.hasCtrl ? audioController.playFallbackNotice : ""
            color: Theme.tierExternal
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "sourcesNoAudioReason"
            visible: sourcesPanel.hasCtrl && audioController.noAudioReason.length > 0
            Layout.fillWidth: true
            text: sourcesPanel.hasCtrl ? audioController.noAudioReason : ""
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        // Warning banner
        Label {
            visible: sourcesPanel.hasCtrl && audioController.sourcesWarning.length > 0
            Layout.fillWidth: true
            text: sourcesPanel.hasCtrl ? audioController.sourcesWarning : ""
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        // UI M38: Weak-torrent notice with explicit "Play anyway" override
        Rectangle {
            objectName: "sourcesWeakFallbackBanner"
            visible: sourcesPanel.hasCtrl && audioController.weakFallbackOnly
            Layout.fillWidth: true
            implicitHeight: weakBannerCol.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.tintColor(Theme.statusWarning, 0.14)
            border.color: Theme.statusWarning
            border.width: 1

            ColumnLayout {
                id: weakBannerCol
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Only low-seeder torrents (no Debrid cache) matched earlier sources.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Button {
                    id: playWeakAnywayBtn
                    objectName: "sourcesPlayWeakAnywayButton"
                    Layout.fillWidth: true
                    text: qsTr("Play anyway")
                    onClicked: if (sourcesPanel.hasCtrl) audioController.playWeakAnyway()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: playWeakAnywayBtn.hovered ? Theme.bgHover : Theme.bgElevated
                        border.color: Theme.borderSubtle
                        border.width: 1
                    }
                    contentItem: Label {
                        text: playWeakAnywayBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }
        }

        // UI M38: YouTube Music capability notice (missing/outdated/disabled yt-dlp)
        Label {
            visible: sourcesPanel.hasCtrl && audioController.youtubeCapabilityHint.length > 0
            Layout.fillWidth: true
            text: sourcesPanel.hasCtrl ? audioController.youtubeCapabilityHint : ""
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        // Candidate List (Tiers 1-4)
        ColumnLayout {
            visible: sourcesPanel.candidatesList.length > 0
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Label {
                objectName: "sourcesCachedChip"
                visible: sourcesPanel.sourcesCachedText.length > 0
                text: sourcesPanel.sourcesCachedText
                color: Theme.textSecondary
                font.pixelSize: 10
            }

            Label {
                text: qsTr("Available Sources (%1)").arg(sourcesPanel.candidatesList.length)
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                font.bold: true
            }

            KeyboardList {
                id: sourcesCandidatesList
                Layout.fillWidth: true
                listId: sourcesPanel.listIdPrefix + "sourcesCandidates"
                region: sourcesPanel.keyboardRegion
                accessibleTitle: qsTr("Available Sources")
                flickable: sourcesPanel.contentItem
                spacing: Theme.spaceXs
                count: sourcesPanel.candidatesList.length
                itemAt: function(i) {
                    return (i >= 0 && i < sourcesPanel.candidatesList.length) ? sourcesPanel.candidatesList[i] : null
                }
                payloadAt: function(i) {
                    var c = (i >= 0 && i < sourcesPanel.candidatesList.length) ? sourcesPanel.candidatesList[i] : null
                    if (!c) return null
                    return {
                        kind: "source",
                        item: c,
                        title: sourcesPanel.tierDisplayLabel(c.tier || 0, c.source_label || ""),
                        artist: c.provider_name ? String(c.provider_name) : (c.group_name ? String(c.group_name) : "")
                    }
                }
                onActivated: function(i, it) {
                    if (sourcesPanel.hasCtrl && !audioController.openingCandidate && it) {
                        audioController.selectStreamCandidate(it, sourcesPanel.targetTrack)
                    }
                }
                onMenuRequested: function(i, it, rowItem) {
                    if (rowItem && it) {
                        sourcesPanel.openSourceMenu(rowItem, rowItem.width / 2, rowItem.height / 2, it)
                    }
                }

                Repeater {
                    model: sourcesPanel.candidatesList

                    delegate: Rectangle {
                        id: candCard
                        objectName: "sourcesCandidateCard"
                        required property int index
                        required property var modelData
                        readonly property string candId: modelData && modelData.candidate_id ? modelData.candidate_id : (modelData && modelData.stream_url ? modelData.stream_url : "")
                        readonly property bool isActive: sourcesPanel.hasCtrl && candId.length > 0 && audioController.activeCandidateId === candId
                        readonly property color tierColor: sourcesPanel.tierBadgeColor(modelData ? modelData.tier : 0, modelData ? modelData.availability_tier : "")
                        readonly property string codecText: sourcesPanel.formatCodecPill(
                            modelData ? modelData.codec : "",
                            modelData ? modelData.bitrate_kbps : 0,
                            modelData ? modelData.sample_rate_hz : 0,
                            modelData ? modelData.bit_depth : 0,
                            true,
                            modelData ? modelData.quality_probed : true)
                        readonly property bool keyboardFocused: sourcesCandidatesList.keyboardActive && sourcesCandidatesList.currentIndex === candCard.index
                        readonly property bool selected: sourcesCandidatesList.currentIndex === candCard.index
                        readonly property string accessibleName: {
                            var parts = [sourcesPanel.tierDisplayLabel(candCard.modelData ? candCard.modelData.tier : 0, candCard.modelData ? candCard.modelData.source_label : "")]
                            if (candCard.codecText.length > 0) parts.push(candCard.codecText)
                            if (candCard.modelData && candCard.modelData.provider_name) parts.push(String(candCard.modelData.provider_name))
                            else if (candCard.modelData && candCard.modelData.group_name) parts.push(String(candCard.modelData.group_name))
                            if (candCard.modelData && Number(candCard.modelData.seeders) > 0) parts.push(qsTr("%1 seeders").arg(Number(candCard.modelData.seeders)))
                            if (candCard.isActive) parts.push(qsTr("Active"))
                            return parts.join(", ")
                        }

                        Layout.fillWidth: true
                        implicitHeight: candCol.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: candCard.isActive
                            ? Theme.tintColor(Theme.accent, 0.14)
                            : ((candHover.containsMouse || candCard.keyboardFocused) ? Theme.bgHover : Theme.bgElevated)
                        border.color: candCard.isActive ? Theme.accent : Theme.borderSubtle
                        border.width: 1

                        Accessible.role: Accessible.ListItem
                        Accessible.name: candCard.accessibleName
                        Accessible.selected: candCard.selected

                        FocusRing {
                            focused: candCard.keyboardFocused
                            selected: candCard.selected
                            radius: candCard.radius
                        }

                        MouseArea {
                            id: candHover
                            anchors.fill: parent
                            hoverEnabled: true
                            acceptedButtons: Qt.LeftButton | Qt.RightButton
                            cursorShape: Qt.PointingHandCursor
                            enabled: sourcesPanel.hasCtrl && !audioController.openingCandidate
                            onClicked: function(mouse) {
                                sourcesCandidatesList.focusIndex(candCard.index)
                                if (mouse.button === Qt.RightButton) {
                                    sourcesPanel.openSourceMenu(candCard, mouse.x, mouse.y, candCard.modelData)
                                    return
                                }
                                if (sourcesPanel.hasCtrl && candCard.modelData) {
                                    audioController.selectStreamCandidate(candCard.modelData, sourcesPanel.targetTrack)
                                }
                            }
                            onPressAndHold: function(mouse) {
                                sourcesPanel.openSourceMenu(candCard, mouse.x, mouse.y, candCard.modelData)
                            }
                        }

                    ColumnLayout {
                        id: candCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceSm
                        spacing: 4

                        // Top row: Tier badge + Active tag + Codec pill
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 4

                            Rectangle {
                                implicitHeight: 18
                                implicitWidth: tierPillLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.tintColor(candCard.tierColor, 0.24)
                                border.color: candCard.tierColor
                                border.width: 1

                                Label {
                                    id: tierPillLbl
                                    anchors.centerIn: parent
                                    text: sourcesPanel.tierDisplayLabel(candCard.modelData ? candCard.modelData.tier : 0, candCard.modelData ? candCard.modelData.source_label : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Rectangle {
                                visible: candCard.codecText.length > 0
                                implicitHeight: 18
                                implicitWidth: codecPillLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle

                                Label {
                                    id: codecPillLbl
                                    anchors.centerIn: parent
                                    text: candCard.codecText
                                    color: Theme.textPrimary
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Rectangle {
                                objectName: "sourcesDeliveryChip"
                                visible: !!(candCard.modelData && candCard.modelData.delivery === "debrid")
                                implicitHeight: 18
                                implicitWidth: deliveryChipLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.tierExternal, 0.22)
                                border.color: Theme.tierExternal
                                border.width: 1

                                Label {
                                    id: deliveryChipLbl
                                    objectName: "sourcesDeliveryChipText"
                                    anchors.centerIn: parent
                                    text: sourcesPanel.deliveryChipText(candCard.modelData)
                                    color: Theme.textPrimary
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Rectangle {
                                objectName: "sourcesNotCachedChip"
                                visible: !!(candCard.modelData && candCard.modelData.debrid_status === "not_cached")
                                implicitHeight: 18
                                implicitWidth: notCachedChipLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.bgSurface
                                border.color: Theme.borderSubtle
                                border.width: 1

                                Label {
                                    id: notCachedChipLbl
                                    objectName: "sourcesNotCachedChipText"
                                    anchors.centerIn: parent
                                    text: qsTr("Not cached")
                                    color: Theme.textMuted
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Rectangle {
                                objectName: "sourcesWeakChip"
                                visible: !!(candCard.modelData && candCard.modelData.usability_state === "weak")
                                implicitHeight: 18
                                implicitWidth: weakChipLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.statusWarning, 0.18)
                                border.color: Theme.statusWarning
                                border.width: 1

                                Label {
                                    id: weakChipLbl
                                    anchors.centerIn: parent
                                    text: qsTr("Weak swarm")
                                    color: Theme.statusWarning
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Rectangle {
                                objectName: "sourcesYouTubeChip"
                                visible: !!(candCard.modelData && candCard.modelData.delivery === "youtube_music")
                                implicitHeight: 18
                                implicitWidth: ytChipLbl.implicitWidth + 10
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.accent, 0.18)
                                border.color: Theme.accent
                                border.width: 1

                                Label {
                                    id: ytChipLbl
                                    anchors.centerIn: parent
                                    text: qsTr("YouTube Music")
                                    color: Theme.accent
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Item { Layout.fillWidth: true }

                            Label {
                                visible: candCard.isActive
                                text: qsTr("ACTIVE")
                                color: Theme.accent
                                font.pixelSize: 9
                                font.bold: true
                            }
                        }

                        // Provider / Group & Release / Filename
                        Label {
                            Layout.fillWidth: true
                            text: {
                                var pName = candCard.modelData && candCard.modelData.provider_name ? candCard.modelData.provider_name : ""
                                var gName = candCard.modelData && candCard.modelData.group_name ? candCard.modelData.group_name : ""
                                return pName.length > 0 ? pName : gName
                            }
                            visible: text.length > 0
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        Label {
                            Layout.fillWidth: true
                            text: {
                                if (!candCard.modelData) return ""
                                if (candCard.modelData.release_title && candCard.modelData.release_title.length > 0) return candCard.modelData.release_title
                                if (candCard.modelData.file_name && candCard.modelData.file_name.length > 0) return candCard.modelData.file_name
                                return ""
                            }
                            visible: text.length > 0
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            elide: Text.ElideRight
                        }

                        // Bottom telemetry row: VisibilityBadge + seeders/leechers + file size
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: 6

                            VisibilityBadge {
                                visibilityMode: candCard.modelData && candCard.modelData.visibility ? candCard.modelData.visibility : ""
                                seeders: candCard.modelData && candCard.modelData.seeders !== undefined ? candCard.modelData.seeders : -1
                                compact: true
                            }

                            Label {
                                visible: candCard.modelData && candCard.modelData.leechers > 0
                                text: qsTr("%1 leech").arg(candCard.modelData ? candCard.modelData.leechers : 0)
                                color: Theme.textMuted
                                font.pixelSize: 10
                            }

                            Item { Layout.fillWidth: true }

                            Label {
                                visible: candCard.modelData && candCard.modelData.size_bytes > 0 && sourcesPanel.hasBridge
                                text: (sourcesPanel.hasBridge && candCard.modelData) ? coreBridge.formatBytes(candCard.modelData.size_bytes) : ""
                                color: Theme.textMuted
                                font.pixelSize: 10
                            }
                        }
                    }
                }
            }
            }
        }

        // Per-provider isolated warnings
        ColumnLayout {
            visible: sourcesPanel.providerErrorsList.length > 0
            Layout.fillWidth: true
            spacing: 4

            Label {
                text: qsTr("Provider Notices")
                color: Theme.statusWarning
                font.pixelSize: 10
                font.bold: true
            }

            Repeater {
                model: sourcesPanel.providerErrorsList
                delegate: Label {
                    required property var modelData
                    Layout.fillWidth: true
                    text: (modelData.provider_name ? modelData.provider_name : "Addon") + ": " + (modelData.error ? modelData.error : "")
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                }
            }
        }

        // Empty state + Manage Addons shortcut
        ColumnLayout {
            visible: !sourcesPanel.hasTargetTrack || (sourcesPanel.candidatesList.length === 0 && !(sourcesPanel.hasCtrl && (audioController.sourcesLoading || audioController.sourcesPartial || audioController.externalFallbackNeeded)))
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceSm
            spacing: Theme.spaceXs

            Label {
                Layout.fillWidth: true
                text: !sourcesPanel.hasTargetTrack
                    ? qsTr("Sources & Swarm Telemetry")
                    : ((sourcesPanel.hasCtrl && audioController.externalQueried)
                        ? qsTr("No matching stream sources found")
                        : qsTr("No stream sources listed yet"))
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                font.bold: true
            }

            Label {
                Layout.fillWidth: true
                text: !sourcesPanel.hasTargetTrack
                    ? qsTr("Play any track or open its ⋯ menu and pick 'Choose Stream Source...' to compare PeerPolis and External Addon streams.")
                    : ((sourcesPanel.hasCtrl && audioController.externalQueried)
                        ? qsTr("No PeerPolis groups or configured addons returned playable sources for this track. Check Provider Notices above or configure additional indexers in Addons.")
                        : qsTr("PeerPolis searches Local/Pool, Private Groups, Public Group, and any External Addons you configure."))
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            Button {
                id: manageAddonsBtn
                objectName: "sourcesManageAddonsButton"
                Layout.topMargin: Theme.spaceXs
                text: qsTr("Manage External Addons")
                onClicked: sourcesPanel.openAddons()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: manageAddonsBtn.hovered ? Theme.bgHover : Theme.bgElevated
                    border.color: Theme.borderSubtle
                }
                contentItem: Label {
                    text: manageAddonsBtn.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
            }
        }
    }

    Component.onCompleted: {
        sourcesPanel.refreshTrackerUsage()
        sourcesPanel.refreshSourceRequests()
        sourcesPanel.refreshSourceCancelability()
    }

    // The panel owns its tracker-usage subscription; Main.qml does not route it.
    Connections {
        target: sourcesPanel.hasBridge ? coreBridge : null

        function onCoreConnectedChanged() {
            sourcesPanel.refreshTrackerUsage()
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId.length > 0 && requestId === sourcesPanel.reqCacheDebridId) {
                sourcesPanel.reqCacheDebridId = ""
                sourcesPanel.debridBanner = ok
                    ? qsTr("Caching on Debrid queued.")
                    : (error || qsTr("Could not queue the Debrid cache."))
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourceRequestsId && method === "debrid.source.requests.list") {
                sourcesPanel.reqSourceRequestsId = ""
                if (ok) sourcesPanel.applySourceRequests(data)
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourcePeersId && method === "debrid.source.peers.list") {
                sourcesPanel.reqSourcePeersId = ""
                if (ok && data) sourcesPanel.sourcePeerList = data.peers ? data.peers : []
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourceAskId && method === "debrid.source.request") {
                sourcesPanel.reqSourceAskId = ""
                if (ok) {
                    sourcesPanel.applySourceRequests(data)
                    sourcesPanel.sourceRequestBanner = qsTr("Request sent. The source peer may spend provider quota if it accepts.")
                } else {
                    sourcesPanel.sourceRequestBanner = error ? error : qsTr("Could not send the source request.")
                }
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourceStatusId && method === "debrid.source.status") {
                sourcesPanel.reqSourceStatusId = ""
                if (ok && data) sourcesPanel.sourceRequestsCancelable = data.requests_cancelable === true
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourceCancelId && method === "debrid.source.request.cancel") {
                sourcesPanel.reqSourceCancelId = ""
                if (ok) {
                    sourcesPanel.applySourceRequests(data)
                    var request = data && data.request ? data.request : null
                    if (data && data.requests && !request) {
                        for (var i = 0; i < data.requests.length; i++) {
                            if (String(data.requests[i].request_id) === String(sourcesPanel.cancelRequestId)) request = data.requests[i]
                        }
                    }
                    sourcesPanel.sourceRequestBanner = sourcesPanel.cancelBannerCopy(request)
                } else {
                    sourcesPanel.sourceRequestBanner = error ? error : qsTr("Could not cancel the source request.")
                }
                return
            }
            if (requestId.length > 0 && requestId === sourcesPanel.reqSourceDismissId && method === "debrid.source.request.dismiss") {
                sourcesPanel.reqSourceDismissId = ""
                if (ok) sourcesPanel.applySourceRequests(data)
                return
            }
            if (requestId.length === 0 || requestId !== sourcesPanel.trackerUsageReqId) return
            if (method !== "trackers.usage") return
            sourcesPanel.trackerUsageReqId = ""
            if (ok && data) sourcesPanel.trackerUsage = data
            if (sourcesPanel.trackerUsageDirty) {
                sourcesPanel.trackerUsageDirty = false
                sourcesPanel.refreshTrackerUsage()
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "trackers.updated" || eventType === "settings.updated") {
                sourcesPanel.refreshTrackerUsage()
            }
            if (eventType === "debrid.source.updated") {
                sourcesPanel.refreshSourceRequests()
            }
        }
    }

    SourcePeerDialog {
        id: sourcePeerDialogHandle
        onAskRequested: function(payload) { sourcesPanel.submitSourceRequest(payload) }
    }

    ContextMenuHelper {
        id: sourceMenu
        objectName: "contextMenuSources"
        onActionTriggered: function(actionId) {
            var cand = sourcesPanel.menuCandidate
            if (!cand) return
            var candidateId = cand.candidate_id ? String(cand.candidate_id) : ""
            if (actionId === "source_play") {
                if (sourcesPanel.hasCtrl) audioController.selectStreamCandidate(cand, sourcesPanel.targetTrack)
            } else if (actionId === "source_request_peer") {
                sourcesPanel.askSourcePeer(cand)
            } else if (actionId === "source_cache_debrid") {
                sourcesPanel.cacheOnDebrid(cand)
            } else if (actionId === "source_offline") {
                sourcesPanel.pinSourceRequested(sourcesPanel.targetTrack, candidateId)
            } else if (actionId === "source_copy_magnet") {
                sourceMenu.copyViaCore("clipboard.source", {
                    candidate_id: candidateId, field: "magnet"
                }, qsTr("Copied magnet link."))
            } else if (actionId === "source_copy_infohash") {
                sourceMenu.copyViaCore("clipboard.source", {
                    candidate_id: candidateId, field: "infohash"
                }, qsTr("Copied info hash."))
            } else if (actionId === "source_copy_stream_url") {
                sourceMenu.copyViaCore("clipboard.source", {
                    candidate_id: candidateId, field: "stream_url"
                }, qsTr("Copied stream URL."))
            } else if (actionId === "source_copy_details") {
                sourceMenu.copyViaCore("clipboard.source", {
                    candidate_id: candidateId, field: "details"
                }, qsTr("Copied source details."))
            }
        }
    }
}
