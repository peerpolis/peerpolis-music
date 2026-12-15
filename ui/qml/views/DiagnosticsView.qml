import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: diagnosticsView

    signal openSettings()

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool daemonOnline: hasBridge && coreBridge.coreConnected && coreBridge.daemonConnected
    readonly property bool narrowLayout: width < 720

    property string activeSectionTab: "network" // "network" or "debug"
    property bool autoRefreshEnabled: true
    property bool loading: false
    property bool gcRunning: false
    property bool auditRunning: false
    property string errorText: ""
    property string actionBanner: ""
    property bool actionBannerIsError: false

    // UI M74: context handed over from a failed action (e.g. Cache on Debrid).
    property var debugContext: ({})
    readonly property bool hasDebugContext: !!(debugContext && debugContext.source)

    function showContext(ctx) {
        debugContext = ctx && ctx.source ? ctx : ({})
        if (debugContext.source === "debrid_cache") activeSectionTab = "debrid"
    }

    function clearContext() {
        debugContext = ({})
    }

    property string reqDiagId: ""
    property string reqBundlePreviewId: ""
    property string reqBundleSaveId: ""
    property string reqGCId: ""
    property string reqAuditId: ""

    // Live diagnostics state
    property string natReachability: "UNKNOWN"
    property var activeRelayAddrs: []
    property double dcutrUpgradesTotal: 0
    property int dhtRoutingTableSize: 0
    property double dhtAvgLookupMs: 0
    property double ultrapeerHitRatePct: 0
    property double streamCacheBytes: 0
    property double groupPoolBytes: 0
    property double lastGcAt: 0
    property double lastGcReclaimedBytes: 0
    property double lastAuditAt: 0
    property double lastAuditCorruptedChunks: 0
    property double lastAuditRepairedChunks: 0
    property var activeSwarms: []
    property var bandwidthPolicy: null
    property bool headlessSeedbox: false
    property string metricsAddr: ""
    property var castDiagnostics: null

    // Port mapping & internet reachability (UI M25 / Core M16)
    property string internetReachability: "unknown"
    property bool internetReachable: false
    property bool natReachabilityForced: false
    property var portMapping: ({ mappings: [] })

    // Port reachability self-test (UI M25.1 / Core M16.1)
    property bool reachabilitySupported: false
    property bool reachabilityActionEnabled: false
    property string reachabilityDisabledCode: ""
    property string reachabilityDisabledMessage: ""
    property bool reachabilityRunning: false
    property var reachabilityResult: null   // last executed evidence (open/closed/timeout)
    property var reachabilityOutcome: null  // last precondition attempt (cooldown/no_peer/...)
    property string reachabilityError: ""
    property bool reachabilityUnsupportedLatched: false
    property string reqReachabilityId: ""

    // Connection & tracker telemetry (UI M25 / Core M17)
    property string networkDiagnosticsState: "unknown" // unsupported|empty|ok|error
    property var connections: []
    property int connectionsTotal: 0
    property int connectionsLimit: 0
    property var connectionsSummary: ({})
    property var trackers: []
    property int trackersTotal: 0
    property int trackersLimit: 0
    property var trackerStates: []
    property bool loadingMoreConnections: false
    property bool loadingMoreTrackers: false
    property bool connectionsExhausted: false
    property bool trackersExhausted: false
    property string reqConnectionsMoreId: ""
    property string reqTrackersMoreId: ""

    readonly property string networkDiagnosticsCapabilityMessage: {
        if (!hasBridge || !coreBridge.daemonCapabilityMessages) return ""
        return String(coreBridge.daemonCapabilityMessages.network_diagnostics || "")
    }

    readonly property string networkDiagnosticsUpgradeText: networkDiagnosticsCapabilityMessage.length > 0
        ? networkDiagnosticsCapabilityMessage
        : qsTr("Connection and tracker telemetry are not available from this peerpolisd build.")

    function connectionKey(row) {
        return String(row.peer_id || "") + "|" + String(row.remote_addr || "") + "|" + String(row.direction || "")
    }

    function trackerKey(row) {
        return String(row.info_hash_hex || "") + "|" + String(row.tracker_id || "")
    }

    function appendUnique(existing, incoming, keyFn) {
        var seen = ({})
        var out = []
        var base = existing && existing.length !== undefined ? existing : []
        var next = incoming && incoming.length !== undefined ? incoming : []
        for (var i = 0; i < base.length; ++i) {
            var key = keyFn(base[i])
            if (!seen[key]) {
                seen[key] = true
                out.push(base[i])
            }
        }
        for (var j = 0; j < next.length; ++j) {
            var nextKey = keyFn(next[j])
            if (!seen[nextKey]) {
                seen[nextKey] = true
                out.push(next[j])
            }
        }
        return out
    }

    function applyConnectionsPage(data) {
        if (!data) return
        var incoming = data.connections || []
        connections = appendUnique(connections, incoming, connectionKey)
        if (data.connections_total !== undefined && data.connections_total !== null) {
            connectionsTotal = Number(data.connections_total)
        }
        if (incoming.length === 0) {
            connectionsExhausted = true
        }
        loadingMoreConnections = false
    }

    function applyTrackersPage(data) {
        if (!data) return
        var incoming = data.trackers || []
        trackers = appendUnique(trackers, incoming, trackerKey)
        if (data.trackers_total !== undefined && data.trackers_total !== null) {
            trackersTotal = Number(data.trackers_total)
        }
        if (incoming.length === 0) {
            trackersExhausted = true
        }
        loadingMoreTrackers = false
    }

    function loadMoreConnections() {
        if (!hasBridge || !coreBridge.coreConnected || loadingMoreConnections || reqDiagId !== "") return
        if (connections.length >= connectionsTotal || connectionsExhausted) return
        if (connections.length >= 200) {
            connectionsExhausted = true
            return
        }
        loadingMoreConnections = true
        reqConnectionsMoreId = coreBridge.callAsyncParams("diagnostics.get", {
            connections_offset: connections.length,
            connections_limit: 50,
            trackers_offset: 0,
            trackers_limit: 1
        })
    }

    function loadMoreTrackers() {
        if (!hasBridge || !coreBridge.coreConnected || loadingMoreTrackers || reqDiagId !== "") return
        if (trackers.length >= trackersTotal || trackersExhausted) return
        if (trackers.length >= 500) {
            trackersExhausted = true
            return
        }
        loadingMoreTrackers = true
        reqTrackersMoreId = coreBridge.callAsyncParams("diagnostics.get", {
            connections_offset: 0,
            connections_limit: 1,
            trackers_offset: trackers.length,
            trackers_limit: 100
        })
    }

    // Debrid telemetry (UI M19)
    property var debridStats: null
    property bool debridClearing: false
    property string debridBanner: ""
    property bool debridBannerIsError: false
    property string reqDebridStatsId: ""
    property string reqDebridClearId: ""
    property var sourcePeerStats: null
    property string reqSourceStatsId: ""
    property string reqCloudCancelId: ""
    property string reqCloudDeleteId: ""

    function natBadgeColor(nat) {
        switch (nat) {
        case "PUBLIC": return Theme.accent
        case "PRIVATE": return Theme.statusWarning
        case "RELAYED": return Theme.tierPublicGroup
        default: return Theme.textMuted
        }
    }

    function bottleneckColor(b) {
        if (b === "healthy") return Theme.accent
        if (b === "upload_throttled" || b === "download_throttled") return Theme.statusWarning
        if (b === "no_seeders" || b === "no_peers" || b === "stalled") return Theme.statusError
        return Theme.textSecondary
    }

    function formatRate(bps) {
        var n = Number(bps || 0)
        if (n <= 0) return qsTr("Unlimited")
        if (hasBridge) return coreBridge.formatBytes(n) + "/s"
        return Math.round(n / 1024) + " KiB/s"
    }

    function formatLiveSpeed(bps) {
        var n = Number(bps || 0)
        if (n <= 0) return "0 B/s"
        if (hasBridge) return coreBridge.formatBytes(n) + "/s"
        return Math.round(n / 1024) + " KiB/s"
    }

    function refresh() {
        if (!hasBridge || !coreBridge.coreConnected) return
        loading = true
        errorText = ""
        connectionsExhausted = false
        trackersExhausted = false
        var connectionsWindow = Math.min(200, Math.max(50, connections.length))
        var trackersWindow = Math.min(500, Math.max(100, trackers.length))
        reqDiagId = coreBridge.callAsyncParams("diagnostics.get", {
            connections_offset: 0,
            connections_limit: connectionsWindow,
            trackers_offset: 0,
            trackers_limit: trackersWindow
        })
        refreshDebrid()
    }

    function refreshDebrid() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqDebridStatsId !== "") return
        reqDebridStatsId = coreBridge.callAsyncParams("debrid.stats", {})
        if (reqSourceStatsId === "") {
            reqSourceStatsId = coreBridge.callAsyncParams("debrid.source.status", {})
        }
    }

    function clearDebridCache() {
        if (!hasBridge || debridClearing) return
        debridClearing = true
        reqDebridClearId = coreBridge.callAsyncParams("debrid.cache.clear", { provider_id: "" })
    }

    function cancelCloudJob(jobId) {
        if (!hasBridge || jobId.length === 0) return
        reqCloudCancelId = coreBridge.callAsyncParams("debrid.cloud.cancel", { job_id: jobId })
    }

    function deleteCloudJob(jobId) {
        if (!hasBridge || jobId.length === 0) return
        reqCloudDeleteId = coreBridge.callAsyncParams("debrid.cloud.delete", { job_id: jobId })
    }

    function debridJobTitle(job) {
        if (!job) return ""
        return job.album_title && job.album_title.length > 0 ? job.album_title : job.info_hash
    }

    function runStorageGC() {
        if (!daemonOnline || gcRunning) return
        gcRunning = true
        actionBanner = ""
        actionBannerIsError = false
        reqGCId = coreBridge.callAsyncParams("diagnostics.runGC", { dry_run: false })
    }

    function runIntegrityAudit() {
        if (!daemonOnline || auditRunning) return
        auditRunning = true
        actionBanner = ""
        actionBannerIsError = false
        reqAuditId = coreBridge.callAsyncParams("diagnostics.runAudit", { group_id: "", skip_repair: false })
    }

    function runReachabilityTest() {
        if (!daemonOnline || reachabilityRunning || reqReachabilityId !== "") return
        if (!reachabilityActionEnabled || reachabilityUnsupportedLatched) return
        reachabilityRunning = true
        reachabilityError = ""
        reqReachabilityId = coreBridge.callAsyncParams("diagnostics.runReachabilityTest", {})
    }

    function clearReachabilitySession() {
        reachabilityRunning = false
        reqReachabilityId = ""
        reachabilityResult = null
        reachabilityOutcome = null
        reachabilityError = ""
        reachabilityUnsupportedLatched = false
    }

    function applyDiagnostics(data) {
        if (!data) return
        natReachability = data.nat_reachability || "UNKNOWN"
        activeRelayAddrs = data.active_relay_addrs || []
        dcutrUpgradesTotal = Number(data.dcutr_upgrades_total || 0)
        dhtRoutingTableSize = Number(data.dht_routing_table_size || 0)
        dhtAvgLookupMs = Number(data.dht_avg_lookup_ms || 0)
        ultrapeerHitRatePct = Number(data.ultrapeer_hit_rate_pct !== undefined
            ? data.ultrapeer_hit_rate_pct
            : Number(data.ultrapeer_hit_rate || 0) * 100.0)
        streamCacheBytes = Number(data.stream_cache_bytes || 0)
        groupPoolBytes = Number(data.group_pool_bytes || 0)
        lastGcAt = Number(data.last_gc_at || 0)
        lastGcReclaimedBytes = Number(data.last_gc_reclaimed_bytes || 0)
        lastAuditAt = Number(data.last_audit_at || 0)
        lastAuditCorruptedChunks = Number(data.last_audit_corrupted_chunks || 0)
        lastAuditRepairedChunks = Number(data.last_audit_repaired_chunks || 0)
        activeSwarms = data.active_swarms || []
        bandwidthPolicy = data.bandwidth_policy || null
        headlessSeedbox = !!data.headless_seedbox
        metricsAddr = data.metrics_addr || ""
        internetReachability = data.internet_reachability || "unknown"
        internetReachable = !!data.internet_reachable
        natReachabilityForced = !!data.nat_reachability_forced
        portMapping = data.port_mapping || ({ mappings: [] })
        reachabilitySupported = !!data.reachability_test_supported
        reachabilityActionEnabled = !!data.reachability_test_action_enabled
        reachabilityDisabledCode = String(data.reachability_test_disabled_code || "")
        reachabilityDisabledMessage = String(data.reachability_test_disabled_message || "")
        if (data.daemon_connected === false) {
            // The daemon's evidence store is memory-only; a disconnected epoch
            // must never keep a pre-restart result on screen.
            clearReachabilitySession()
        } else {
            var incoming = data.last_reachability_test !== undefined ? data.last_reachability_test : null
            if (incoming) {
                var currentTs = reachabilityResult ? Number(reachabilityResult.tested_at || 0) : -1
                if (Number(incoming.tested_at || 0) >= currentTs) {
                    reachabilityResult = incoming
                }
            }
        }
        networkDiagnosticsState = data.network_diagnostics_state || "unsupported"
        connections = data.connections || []
        connectionsTotal = Number(data.connections_total || 0)
        connectionsLimit = Number(data.connections_limit || 0)
        connectionsSummary = data.connections_summary || ({})
        trackers = data.trackers || []
        trackersTotal = Number(data.trackers_total || 0)
        trackersLimit = Number(data.trackers_limit || 0)
        trackerStates = data.tracker_states || []
        castDiagnostics = data.cast !== undefined ? data.cast : null
    }

    onVisibleChanged: {
        if (visible && hasBridge && coreBridge.coreConnected) {
            refresh()
        }
    }

    Timer {
        id: autoRefreshTimer
        interval: 5000
        repeat: true
        running: diagnosticsView.visible && diagnosticsView.autoRefreshEnabled && diagnosticsView.hasBridge && coreBridge.coreConnected
        onTriggered: diagnosticsView.refresh()
    }

    Connections {
        target: diagnosticsView.hasBridge ? coreBridge : null

        function onDaemonStatusChanged() {
            if (!coreBridge.daemonConnected) {
                diagnosticsView.clearReachabilitySession()
                diagnosticsView.reachabilitySupported = false
                diagnosticsView.reachabilityActionEnabled = false
                return
            }
            if (diagnosticsView.visible) {
                diagnosticsView.refresh()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === diagnosticsView.reqBundlePreviewId && method === "diagnostics.bundle.preview") {
                diagnosticsView.reqBundlePreviewId = ""
                bundleDialog.busy = false
                if (!ok) {
                    bundleDialog.errorText = error || qsTr("Couldn't prepare the diagnostics bundle.")
                    return
                }
                bundleDialog.bundleText = data && data.text ? String(data.text) : ""
                bundleDialog.bundleDigest = data && data.sha256 ? String(data.sha256) : ""
                bundleDialog.defaultPath = data && data.default_path ? String(data.default_path) : ""
                return
            }
            if (requestId === diagnosticsView.reqBundleSaveId && method === "diagnostics.bundle.save") {
                diagnosticsView.reqBundleSaveId = ""
                if (!ok) {
                    bundleDialog.errorText = error || qsTr("Couldn't save the diagnostics bundle there.")
                    return
                }
                bundleDialog.close()
                return
            }
            if (requestId === diagnosticsView.reqDiagId && method === "diagnostics.get") {
                diagnosticsView.reqDiagId = ""
                diagnosticsView.loading = false
                if (!ok) {
                    diagnosticsView.errorText = error || qsTr("Failed to load daemon diagnostics.")
                    diagnosticsView.networkDiagnosticsState = "error"
                    return
                }
                diagnosticsView.applyDiagnostics(data)
            } else if (requestId === diagnosticsView.reqConnectionsMoreId && method === "diagnostics.get") {
                diagnosticsView.reqConnectionsMoreId = ""
                if (!ok) {
                    diagnosticsView.loadingMoreConnections = false
                    diagnosticsView.errorText = error || qsTr("Failed to load more connections.")
                    diagnosticsView.networkDiagnosticsState = "error"
                    return
                }
                diagnosticsView.applyConnectionsPage(data)
            } else if (requestId === diagnosticsView.reqTrackersMoreId && method === "diagnostics.get") {
                diagnosticsView.reqTrackersMoreId = ""
                if (!ok) {
                    diagnosticsView.loadingMoreTrackers = false
                    diagnosticsView.errorText = error || qsTr("Failed to load more trackers.")
                    diagnosticsView.networkDiagnosticsState = "error"
                    return
                }
                diagnosticsView.applyTrackersPage(data)
            } else if (requestId === diagnosticsView.reqGCId && method === "diagnostics.runGC") {
                diagnosticsView.reqGCId = ""
                diagnosticsView.gcRunning = false
                if (!ok) {
                    diagnosticsView.actionBanner = error || qsTr("Storage GC failed.")
                    diagnosticsView.actionBannerIsError = true
                    return
                }
                var reclaimed = diagnosticsView.hasBridge
                    ? coreBridge.formatBytes(Number(data && data.reclaimed_bytes ? data.reclaimed_bytes : 0))
                    : "0 B"
                var files = Number(data && data.reclaimed_files ? data.reclaimed_files : 0)
                diagnosticsView.actionBanner = qsTr("Storage GC complete: reclaimed %1 across %2 file(s).").arg(reclaimed).arg(files)
                diagnosticsView.actionBannerIsError = false
                diagnosticsView.refresh()
            } else if (requestId === diagnosticsView.reqSourceStatsId && method === "debrid.source.status") {
                diagnosticsView.reqSourceStatsId = ""
                if (ok && data) diagnosticsView.sourcePeerStats = data
            } else if (requestId === diagnosticsView.reqDebridStatsId && method === "debrid.stats") {
                diagnosticsView.reqDebridStatsId = ""
                if (ok && data) diagnosticsView.debridStats = data
            } else if (requestId === diagnosticsView.reqDebridClearId && method === "debrid.cache.clear") {
                diagnosticsView.reqDebridClearId = ""
                diagnosticsView.debridClearing = false
                if (!ok) {
                    diagnosticsView.debridBanner = error || qsTr("Could not clear the availability cache.")
                    diagnosticsView.debridBannerIsError = true
                    return
                }
                diagnosticsView.debridStats = data && data.stats ? data.stats : diagnosticsView.debridStats
                diagnosticsView.debridBanner = qsTr("Availability cache cleared.")
                diagnosticsView.debridBannerIsError = false
            } else if (requestId === diagnosticsView.reqCloudCancelId && method === "debrid.cloud.cancel") {
                diagnosticsView.reqCloudCancelId = ""
                diagnosticsView.debridBanner = ok ? qsTr("Debrid job canceled.") : (error || qsTr("Could not cancel the job."))
                diagnosticsView.debridBannerIsError = !ok
                diagnosticsView.refreshDebrid()
            } else if (requestId === diagnosticsView.reqCloudDeleteId && method === "debrid.cloud.delete") {
                diagnosticsView.reqCloudDeleteId = ""
                diagnosticsView.debridBanner = ok ? qsTr("Debrid job deleted.") : (error || qsTr("Could not delete the job."))
                diagnosticsView.debridBannerIsError = !ok
                diagnosticsView.refreshDebrid()
            } else if (requestId === diagnosticsView.reqAuditId && method === "diagnostics.runAudit") {
                diagnosticsView.reqAuditId = ""
                diagnosticsView.auditRunning = false
                if (!ok) {
                    diagnosticsView.actionBanner = error || qsTr("Integrity Audit failed.")
                    diagnosticsView.actionBannerIsError = true
                    return
                }
                diagnosticsView.actionBanner = qsTr("Integrity Audit complete: %1 files, %2 chunks checked • %3 corrupted, %4 repaired.")
                    .arg(Number(data && data.files_checked ? data.files_checked : 0))
                    .arg(Number(data && data.chunks_checked ? data.chunks_checked : 0))
                    .arg(Number(data && data.corrupted_chunks ? data.corrupted_chunks : 0))
                    .arg(Number(data && data.repaired_chunks ? data.repaired_chunks : 0))
                diagnosticsView.actionBannerIsError = false
                diagnosticsView.refresh()
            } else if (requestId === diagnosticsView.reqReachabilityId && method === "diagnostics.runReachabilityTest") {
                diagnosticsView.reqReachabilityId = ""
                diagnosticsView.reachabilityRunning = false
                if (!ok) {
                    if (coreBridge.lastErrorCode === "unsupported") {
                        // A capability that looked supported turned out not to
                        // exist; latch it off for this daemon epoch so a stale
                        // support flag cannot re-enable a failing action.
                        diagnosticsView.reachabilityUnsupportedLatched = true
                    }
                    diagnosticsView.reachabilityError = error || qsTr("The reachability test failed.")
                    return
                }
                if (!data) {
                    diagnosticsView.reachabilityError = qsTr("The daemon returned no reachability result.")
                    return
                }
                diagnosticsView.reachabilityError = ""
                if (data.executed === true) {
                    diagnosticsView.reachabilityResult = data
                    diagnosticsView.reachabilityOutcome = null
                } else {
                    // Preconditions (cooldown, no_peer, no_mapping, disabled,
                    // unsupported) are attempts, not stored evidence: keep the
                    // previous result visible.
                    diagnosticsView.reachabilityOutcome = data
                }
            }
        }
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        // UI M74: context banner for a failed action routed from another surface.
        Rectangle {
            objectName: "diagnosticsContextBanner"
            visible: diagnosticsView.hasDebugContext
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.topMargin: Theme.spaceSm
            implicitHeight: contextCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusWarning, 0.16)
            border.color: Theme.statusWarning
            border.width: 1

            ColumnLayout {
                id: contextCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceXs

                RowLayout {
                    Layout.fillWidth: true
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Debug context: %1").arg(String(diagnosticsView.debugContext.action || diagnosticsView.debugContext.source))
                        color: Theme.textPrimary
                        font.bold: true
                        font.pixelSize: Theme.fontSm
                    }
                    Button {
                        objectName: "diagnosticsContextCloseButton"
                        text: qsTr("Clear")
                        Accessible.name: qsTr("Clear the diagnostics context")
                        onClicked: diagnosticsView.clearContext()
                    }
                }

                Label {
                    objectName: "diagnosticsContextDetail"
                    Layout.fillWidth: true
                    text: {
                        var ctx = diagnosticsView.debugContext
                        var parts = []
                        if (ctx.provider) parts.push(qsTr("provider: %1").arg(String(ctx.provider)))
                        if (ctx.transfer_id) parts.push(qsTr("transfer: %1").arg(String(ctx.transfer_id)))
                        if (ctx.message) parts.push(String(ctx.message))
                        return parts.join(" · ")
                    }
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // Top View Mode Selector: Network & Storage | Debug Console
        RowLayout {
            Layout.fillWidth: true
            Layout.topMargin: Theme.spaceMd
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceXs
            spacing: Theme.spaceSm

            Repeater {
                model: [
                    { key: "network", label: diagnosticsView.narrowLayout ? qsTr("Network") : qsTr("Network & Storage") },
                    { key: "debrid", label: qsTr("Debrid") },
                    { key: "debug", label: diagnosticsView.narrowLayout ? qsTr("Debug") : qsTr("Debug Console") }
                ]

                delegate: Button {
                    id: diagTabBtn
                    objectName: "diagnosticsTab_" + modelData.key
                    required property var modelData
                    readonly property bool selected: diagnosticsView.activeSectionTab === modelData.key

                    implicitHeight: 32
                    text: modelData.label
                    Accessible.role: Accessible.PageTab
                    Accessible.name: text
                    Accessible.selected: diagTabBtn.selected
                    onClicked: diagnosticsView.activeSectionTab = modelData.key
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: diagTabBtn.selected ? Theme.textPrimary : (diagTabBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: diagTabBtn.text
                        color: diagTabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: diagTabBtn.selected
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }

            Item { Layout.fillWidth: true }

            Button {
                objectName: "diagnosticsBundleButton"
                text: qsTr("Save diagnostics bundle…")
                Accessible.name: text
                Accessible.description: qsTr("Previews and saves a redacted diagnostics bundle")
                implicitHeight: 32
                onClicked: bundleDialog.open()
                HoverToolTip { text: qsTr("Preview and save a redacted diagnostics bundle") }
            }
        }

        DebugView {
            visible: diagnosticsView.activeSectionTab === "debug"
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceMd
            embedded: true
        }

        ScrollView {
            id: debridScroll
            visible: diagnosticsView.activeSectionTab === "debrid"
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: debridScroll.availableWidth
                spacing: Theme.spaceLg

                RowLayout {
                    Layout.fillWidth: true
                    Layout.topMargin: Theme.spaceLg
                    Layout.leftMargin: Theme.spaceLg
                    Layout.rightMargin: Theme.spaceLg
                    spacing: Theme.spaceMd

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        Label {
                            text: qsTr("Debrid Diagnostics")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXl
                            font.bold: true
                        }
                        Label {
                            text: qsTr("Provider health, availability cache, server-side cloud jobs and reciprocal seeding.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                            Layout.fillWidth: true
                        }
                    }

                    Button {
                        objectName: "debridRefreshButton"
                        text: qsTr("Refresh")
                        Accessible.name: qsTr("Refresh diagnostics")
                        onClicked: diagnosticsView.refreshDebrid()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }
                }

        Label {
            objectName: "debridBanner"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            visible: diagnosticsView.debridBanner.length > 0
            text: diagnosticsView.debridBanner
            color: diagnosticsView.debridBannerIsError ? Theme.statusError : Theme.accent
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            textFormat: Text.PlainText
        }

        Rectangle {
            objectName: "debridOfflineNotice"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            visible: !diagnosticsView.daemonOnline
            implicitHeight: offlineCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.tintColor(Theme.statusWarning, 0.12)
            border.color: Theme.statusWarning
            ColumnLayout {
                id: offlineCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: 4
                Label { text: qsTr("peerpolisd is offline"); color: Theme.statusWarning; font.pixelSize: Theme.fontSm; font.bold: true }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Local provider, cache and job metrics are still live. Transfer and seeding totals are from the last session.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        Rectangle {
            objectName: "debridProvidersCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: provCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            ColumnLayout {
                id: provCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm
                Label { text: qsTr("Provider Health"); color: Theme.textPrimary; font.pixelSize: Theme.fontMd; font.bold: true }
                Label {
                    Layout.fillWidth: true
                    visible: !diagnosticsView.debridStats || !diagnosticsView.debridStats.providers || diagnosticsView.debridStats.providers.length === 0
                    text: qsTr("No Debrid providers configured. Add one in Addons.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Repeater {
                    model: diagnosticsView.debridStats && diagnosticsView.debridStats.providers ? diagnosticsView.debridStats.providers : []
                    delegate: Rectangle {
                        required property var modelData
                        objectName: "debridProviderHealthCard_" + modelData.provider_id
                        Layout.fillWidth: true
                        implicitHeight: healthCol.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        ColumnLayout {
                            id: healthCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 2
                            RowLayout {
                                Layout.fillWidth: true
                                Label { text: modelData.name || modelData.provider_id; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; font.bold: true }
                                Item { Layout.fillWidth: true }
                                Label {
                                    text: modelData.cloud_supported ? qsTr("Cloud cache") : qsTr("No cloud cache")
                                    color: modelData.cloud_supported ? Theme.accent : Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                }
                            }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Plan: %1 • expires in %2 d • latency %3 ms • jobs %4")
                                        .arg(modelData.plan && modelData.plan.length > 0 ? modelData.plan : qsTr("unknown"))
                                        .arg(modelData.plan_expires_in_days || 0)
                                        .arg(Math.round(modelData.latency_ms_avg_rolling || 0))
                                        .arg((modelData.jobs_active || 0) + (modelData.jobs_ready || 0))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                            Label {
                                objectName: "debridProviderErrors"
                                Layout.fillWidth: true
                                text: qsTr("auth %1 • rate-limited %2 • no-cache %3 • unavailable %4")
                                        .arg(modelData.errors ? modelData.errors.auth : 0)
                                        .arg(modelData.errors ? modelData.errors.rate_limited : 0)
                                        .arg(modelData.errors ? modelData.errors.no_cache : 0)
                                        .arg(modelData.errors ? modelData.errors.unavailable : 0)
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                            Label {
                                Layout.fillWidth: true
                                visible: modelData.rate_limited_until_unix > 0
                                text: qsTr("Rate limited until %1").arg(coreBridge.formatUnixTimestamp(modelData.rate_limited_until_unix))
                                color: Theme.statusWarning
                                font.pixelSize: Theme.fontXs
                            }
                        }
                    }
                }
            }
        }

        Rectangle {
            objectName: "debridAvailabilityCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: availCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            ColumnLayout {
                id: availCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm
                Label { text: qsTr("Availability & Cache"); color: Theme.textPrimary; font.pixelSize: Theme.fontMd; font.bold: true }
                Label {
                    Layout.fillWidth: true
                    readonly property var a: diagnosticsView.debridStats ? diagnosticsView.debridStats.availability : null
                    readonly property var c: diagnosticsView.debridStats ? diagnosticsView.debridStats.cache : null
                    text: qsTr("Hit rate %1% • checks %2 • entries %3 • expired %4")
                            .arg(a ? Math.round(a.hit_rate_pct || 0) : 0)
                            .arg(a ? (a.checks || 0) : 0)
                            .arg(c ? (c.entries || 0) : 0)
                            .arg(c ? (c.expired_entries || 0) : 0)
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }
                    Button {
                        objectName: "debridClearCacheButton"
                        text: diagnosticsView.debridClearing ? qsTr("Clearing…") : qsTr("Clear Availability Cache")
                        Accessible.name: qsTr("Clear availability cache")
                        Accessible.description: qsTr("Deletes cached availability results; the next check sends fresh info hashes to the provider")
                        enabled: !diagnosticsView.debridClearing
                        onClicked: diagnosticsView.clearDebridCache()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                        HoverToolTip { text: qsTr("Delete cached availability; the next check asks the provider") }
                    }
                }
            }
        }

        Rectangle {
            objectName: "debridCloudSummaryCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: cloudCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            ColumnLayout {
                id: cloudCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm
                Label { text: qsTr("Cloud Cache Jobs"); color: Theme.textPrimary; font.pixelSize: Theme.fontMd; font.bold: true }
                Label {
                    Layout.fillWidth: true
                    readonly property var j: diagnosticsView.debridStats ? diagnosticsView.debridStats.cloud.jobs : null
                    readonly property var s: diagnosticsView.debridStats ? diagnosticsView.debridStats.cloud.slots : null
                    text: qsTr("%1 downloading • %2 queued • %3 ready • slots %4/%5")
                            .arg(j ? (j.downloading || 0) : 0)
                            .arg(j ? (j.queued || 0) : 0)
                            .arg(j ? (j.ready || 0) : 0)
                            .arg(s ? (s.global_used || 0) : 0)
                            .arg(s ? (s.global_max || 0) : 0)
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: !diagnosticsView.debridStats || !diagnosticsView.debridStats.cloud || !diagnosticsView.debridStats.cloud.active_jobs || diagnosticsView.debridStats.cloud.active_jobs.length === 0
                    text: qsTr("No cloud cache jobs.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
                Repeater {
                    model: diagnosticsView.debridStats && diagnosticsView.debridStats.cloud && diagnosticsView.debridStats.cloud.active_jobs
                           ? diagnosticsView.debridStats.cloud.active_jobs : []
                    delegate: Rectangle {
                        required property var modelData
                        objectName: "debridCloudJobRow_" + modelData.job_id
                        Layout.fillWidth: true
                        implicitHeight: jobCol.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        ColumnLayout {
                            id: jobCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                text: diagnosticsView.debridJobTitle(modelData) + " • " + modelData.status
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                            }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("%1% • %2 • %3")
                                        .arg(modelData.progress_percent || 0)
                                        .arg(modelData.provider_name || modelData.provider_id)
                                        .arg(modelData.wait_reason && modelData.wait_reason.length > 0 ? modelData.wait_reason : qsTr("active"))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                            Label {
                                Layout.fillWidth: true
                                visible: modelData.error_text && modelData.error_text.length > 0
                                text: modelData.error_text
                                color: Theme.statusError
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                                textFormat: Text.PlainText
                            }
                            RowLayout {
                                Layout.fillWidth: true
                                Item { Layout.fillWidth: true }
                                Button {
                                    objectName: "debridCloudCancelButton_" + modelData.job_id
                                    text: qsTr("Cancel")
                                    Accessible.name: qsTr("Cancel cloud cache job")
                                    onClicked: diagnosticsView.cancelCloudJob(modelData.job_id)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                    HoverToolTip { text: qsTr("Stop this cloud cache job") }
                                }
                                Button {
                                    objectName: "debridCloudDeleteButton_" + modelData.job_id
                                    text: qsTr("Delete")
                                    Accessible.name: qsTr("Delete cloud job record")
                                    Accessible.description: qsTr("Removes this job record from peerpolisd; cached files and provider data are not deleted")
                                    onClicked: diagnosticsView.deleteCloudJob(modelData.job_id)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                    contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                    HoverToolTip { text: qsTr("Delete this cloud job record permanently") }
                                }
                            }
                        }
                    }
                }
            }
        }

        Rectangle {
            objectName: "debridReciprocityCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            implicitHeight: recipCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            ColumnLayout {
                id: recipCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm
                RowLayout {
                    Layout.fillWidth: true
                    Label { text: qsTr("Debrid Reciprocity"); color: Theme.textPrimary; font.pixelSize: Theme.fontMd; font.bold: true }
                    Item { Layout.fillWidth: true }
                    Label {
                        id: debridStaleBadge
                        objectName: "debridStaleBadge"
                        readonly property var r: diagnosticsView.debridStats ? diagnosticsView.debridStats.reciprocity : null
                        property bool hintStateBearing: true
                        readonly property string stateHint: (r && r.stale)
                            ? qsTr("Daemon unreachable: these reciprocity totals are the last known snapshot")
                            : qsTr("Reciprocity totals are current because peerpolisd is connected")
                        readonly property string stateName: (r && r.stale)
                            ? qsTr("Reciprocity totals are stale")
                            : qsTr("Reciprocity totals are current")
                        visible: r ? !!r.stale : false
                        text: qsTr("peerpolisd offline — last known totals")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        HoverToolTip {
                            text: debridStaleBadge.stateHint
                            tooltipEnabled: debridStaleBadge.visible
                        }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: debridStaleBadge.stateName
                        Accessible.description: debridStaleBadge.stateHint
                    }
                }
                Label {
                    objectName: "debridSourceCounters"
                    Layout.fillWidth: true
                    visible: !!(diagnosticsView.sourcePeerStats && diagnosticsView.sourcePeerStats.supported)
                    readonly property var src: diagnosticsView.sourcePeerStats
                    text: {
                        if (!src) return ""
                        if (!src.role_enabled) return qsTr("Source peer: the role is off in peerpolisd.")
                        return qsTr("Source peer: peerpolisd reports %1 completed fills / %2 today • cache %3 of %4 • policy %5")
                            .arg(Number(src.fills_today || 0))
                            .arg(coreBridge.formatBytes(Number(src.bytes_fetched_today || 0)))
                            .arg(coreBridge.formatBytes(Number(src.cache_bytes || 0)))
                            .arg(coreBridge.formatBytes(Number(src.cache_max_bytes || 0)))
                            .arg(src.policy ? String(src.policy) : qsTr("open"))
                    }
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    readonly property var r: diagnosticsView.debridStats ? diagnosticsView.debridStats.reciprocity : null
                    text: qsTr("Streams opened %1 • ingested %2 • in progress %3 • seeded back %4 (estimated)")
                            .arg(r ? (r.streams_opened || 0) : 0)
                            .arg(coreBridge.formatBytes(r ? (r.bytes_ingested_finalized || 0) : 0))
                            .arg(coreBridge.formatBytes(r ? (r.bytes_ingested_pending || 0) : 0))
                            .arg(coreBridge.formatBytes(r ? (r.bytes_seeded_estimated || 0) : 0))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }
            }
        }

        ScrollView {
            id: diagScroll
            visible: diagnosticsView.activeSectionTab === "network"
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

        ColumnLayout {
            width: diagScroll.availableWidth
            spacing: Theme.spaceLg

            // Header Row
            RowLayout {
                Layout.fillWidth: true
                Layout.topMargin: Theme.spaceLg
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 4

                    Label {
                        text: qsTr("Network & Storage Diagnostics")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXl
                        font.bold: true
                    }

                    Label {
                        text: qsTr("Live peerpolisd NAT traversal, DHT/Ultrapeer telemetry, storage hygiene, and active swarm bottlenecks.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        wrapMode: Text.Wrap
                        Layout.fillWidth: true
                    }
                }

                Switch {
                    id: autoRefreshSwitch
                    objectName: "diagnosticsAutoRefreshSwitch"
                    text: qsTr("Auto-Refresh (5s)")
                    checked: diagnosticsView.autoRefreshEnabled
                    Accessible.name: qsTr("Auto-refresh every 5 seconds")
                    onToggled: diagnosticsView.autoRefreshEnabled = checked
                    contentItem: Label {
                        text: autoRefreshSwitch.text
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        leftPadding: autoRefreshSwitch.indicator.width + autoRefreshSwitch.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                }

                Button {
                    id: manualRefreshBtn
                    objectName: "diagnosticsRefreshButton"
                    enabled: !diagnosticsView.loading
                    text: diagnosticsView.loading ? qsTr("Refreshing...") : qsTr("Refresh")
                    Accessible.name: qsTr("Refresh diagnostics")
                    onClicked: diagnosticsView.refresh()
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: manualRefreshBtn.hovered ? Theme.bgHover : Theme.bgElevated
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: manualRefreshBtn.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                    }
                }
            }

            // Disconnected Notice Banner
            Rectangle {
                id: diagnosticsOfflineBanner
                objectName: "diagnosticsOfflineBanner"
                property bool hintStateBearing: true
                readonly property string stateHint: !diagnosticsView.daemonOnline
                    ? qsTr("Diagnostics need a connected peerpolisd; reconnect it in Settings")
                    : qsTr("peerpolisd is online and live diagnostics are available")
                readonly property string stateName: !diagnosticsView.daemonOnline
                    ? qsTr("peerpolisd is offline")
                    : qsTr("peerpolisd is online")
                visible: !diagnosticsView.daemonOnline
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                implicitHeight: offRow.implicitHeight + Theme.spaceMd * 2
                radius: Theme.radiusMd
                color: Theme.tintColor(Theme.statusWarning, 0.16)
                border.color: Theme.statusWarning
                border.width: 1

                RowLayout {
                    id: offRow
                    anchors.fill: parent
                    anchors.margins: Theme.spaceMd
                    spacing: Theme.spaceMd

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("peerpolisd is currently offline. Connect your daemon in Settings to inspect live NAT, DHT, storage pool hygiene, and swarm telemetry.")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        wrapMode: Text.Wrap
                    }

                    Button {
                        objectName: "diagnosticsOpenSettingsButton"
                        text: qsTr("Open Settings")
                        onClicked: diagnosticsView.openSettings()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HoverToolTip {
                    text: diagnosticsOfflineBanner.stateHint
                    tooltipEnabled: diagnosticsOfflineBanner.visible
                }
                Accessible.role: Accessible.StaticText
                Accessible.name: diagnosticsOfflineBanner.stateName
                Accessible.description: diagnosticsOfflineBanner.stateHint
            }

            // Error / Action Result Banners
            Rectangle {
                id: diagnosticsErrorBanner
                objectName: "diagnosticsErrorBanner"
                property bool hintStateBearing: true
                readonly property string stateHint: diagnosticsView.errorText.length > 0
                    ? qsTr("The last diagnostics request failed; refresh once peerpolisd recovers")
                    : qsTr("No diagnostics error is active")
                readonly property string stateName: diagnosticsView.errorText.length > 0
                    ? qsTr("Diagnostics error reported")
                    : qsTr("No diagnostics error")
                visible: diagnosticsView.errorText.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                implicitHeight: diagErrLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: Theme.tintColor(Theme.statusError, 0.18)
                border.color: Theme.statusError

                Label {
                    id: diagErrLbl
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    text: diagnosticsView.errorText
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                HoverToolTip {
                    text: diagnosticsErrorBanner.stateHint
                    tooltipEnabled: diagnosticsErrorBanner.visible
                }
                Accessible.role: Accessible.StaticText
                Accessible.name: diagnosticsErrorBanner.stateName
                Accessible.description: diagnosticsErrorBanner.stateHint
            }

            Rectangle {
                visible: diagnosticsView.actionBanner.length > 0
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                implicitHeight: diagActLbl.implicitHeight + Theme.spaceSm * 2
                radius: Theme.radiusSm
                color: diagnosticsView.actionBannerIsError
                    ? Theme.tintColor(Theme.statusError, 0.18)
                    : Theme.tintColor(Theme.accent, 0.16)
                border.color: diagnosticsView.actionBannerIsError ? Theme.statusError : Theme.accent

                Label {
                    id: diagActLbl
                    anchors.fill: parent
                    anchors.margins: Theme.spaceSm
                    text: diagnosticsView.actionBanner
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            // UPnP / NAT-PMP & internet reachability (UI M25 / Core M16)
            PortMappingCard {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                visible: diagnosticsView.daemonOnline
                portMapping: diagnosticsView.portMapping
                internetReachability: diagnosticsView.internetReachability
                internetReachable: diagnosticsView.internetReachable
                natForced: diagnosticsView.natReachabilityForced
                daemonOnline: diagnosticsView.daemonOnline
                supported: true
                testSupported: diagnosticsView.reachabilitySupported
                testActionEnabled: diagnosticsView.reachabilityActionEnabled && !diagnosticsView.reachabilityUnsupportedLatched
                testDisabledMessage: diagnosticsView.reachabilityDisabledMessage
                testRunning: diagnosticsView.reachabilityRunning
                testResult: diagnosticsView.reachabilityResult
                testOutcome: diagnosticsView.reachabilityOutcome
                testError: diagnosticsView.reachabilityError
                onTestRequested: diagnosticsView.runReachabilityTest()
            }

            // 2x2 Responsive Telemetry Card Grid
            GridLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                columns: diagnosticsView.narrowLayout ? 1 : 2
                columnSpacing: Theme.spaceMd
                rowSpacing: Theme.spaceMd

                // Card 1: NAT & Relay Card
                Rectangle {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: natCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: natCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        RowLayout {
                            Layout.fillWidth: true

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("NAT & Relay Traversal")
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontMd
                                font.bold: true
                            }

                            Rectangle {
                                implicitHeight: 24
                                implicitWidth: natBadgeLbl.implicitWidth + 16
                                radius: Theme.radiusPill
                                color: Theme.tintColor(diagnosticsView.natBadgeColor(diagnosticsView.natReachability), 0.22)
                                border.color: diagnosticsView.natBadgeColor(diagnosticsView.natReachability)

                                Label {
                                    id: natBadgeLbl
                                    anchors.centerIn: parent
                                    text: diagnosticsView.natReachability
                                    color: Theme.textPrimary
                                    font.pixelSize: 10
                                    font.bold: true
                                }
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            Label { text: qsTr("DCUtR Hole-Punch Upgrades:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs; Layout.fillWidth: true }
                            Label { text: String(diagnosticsView.dcutrUpgradesTotal); color: Theme.accent; font.pixelSize: Theme.fontSm; font.bold: true }
                        }

                        Label {
                            text: qsTr("Active Relay Multiaddrs (%1):").arg(diagnosticsView.activeRelayAddrs.length)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }

                        Label {
                            visible: diagnosticsView.activeRelayAddrs.length === 0
                            Layout.fillWidth: true
                            text: qsTr("None (direct connectivity or no active circuit relays)")
                            color: Theme.textMuted
                            font.pixelSize: 11
                            wrapMode: Text.Wrap
                        }

                        Repeater {
                            model: diagnosticsView.activeRelayAddrs

                            delegate: Label {
                                required property var modelData
                                Layout.fillWidth: true
                                text: String(modelData)
                                color: Theme.textPrimary
                                font.pixelSize: 11
                                font.family: "monospace"
                                elide: Text.ElideMiddle
                            }
                        }
                    }
                }

                // Card 2: DHT & Ultrapeer Card
                Rectangle {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: dhtCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: dhtCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("DHT & Ultrapeer Health")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        GridLayout {
                            Layout.fillWidth: true
                            columns: 2
                            columnSpacing: Theme.spaceMd
                            rowSpacing: Theme.spaceXs

                            Label { text: qsTr("DHT Routing Table Size:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label { text: qsTr("%1 peers").arg(diagnosticsView.dhtRoutingTableSize); color: Theme.textPrimary; font.pixelSize: Theme.fontSm; font.bold: true }

                            Label { text: qsTr("Avg DHT Lookup Latency:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label { text: diagnosticsView.dhtAvgLookupMs.toFixed(1) + " ms"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; font.bold: true }

                            Label { text: qsTr("Ultrapeer Hit Rate:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label { text: diagnosticsView.ultrapeerHitRatePct.toFixed(1) + "%"; color: Theme.accent; font.pixelSize: Theme.fontSm; font.bold: true }

                            Label {
                                visible: diagnosticsView.metricsAddr.length > 0
                                text: qsTr("Metrics Endpoint:")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                            }
                            Label {
                                visible: diagnosticsView.metricsAddr.length > 0
                                text: diagnosticsView.metricsAddr
                                color: Theme.textPrimary
                                font.pixelSize: 11
                                font.family: "monospace"
                            }
                        }
                    }
                }

                // Card 3: Storage Pool & Hygiene Card
                Rectangle {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: storageCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: storageCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Storage Pool & Hygiene")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        GridLayout {
                            Layout.fillWidth: true
                            columns: 2
                            columnSpacing: Theme.spaceMd
                            rowSpacing: Theme.spaceXs

                            Label { text: qsTr("Stream Cache Usage:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label { text: diagnosticsView.hasBridge ? coreBridge.formatBytes(diagnosticsView.streamCacheBytes) : "0 B"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; font.bold: true }

                            Label { text: qsTr("Collective Group Pool Usage:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label { text: diagnosticsView.hasBridge ? coreBridge.formatBytes(diagnosticsView.groupPoolBytes) : "0 B"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; font.bold: true }

                            Label { text: qsTr("Last Storage GC:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label {
                                text: (diagnosticsView.hasBridge ? coreBridge.formatUnixTimestamp(diagnosticsView.lastGcAt) : "Never")
                                    + " (" + (diagnosticsView.hasBridge ? coreBridge.formatBytes(diagnosticsView.lastGcReclaimedBytes) : "0 B") + " reclaimed)"
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label { text: qsTr("Last Integrity Audit:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label {
                                text: (diagnosticsView.hasBridge ? coreBridge.formatUnixTimestamp(diagnosticsView.lastAuditAt) : "Never")
                                    + " • " + qsTr("%1 corrupted / %2 repaired").arg(diagnosticsView.lastAuditCorruptedChunks).arg(diagnosticsView.lastAuditRepairedChunks)
                                color: diagnosticsView.lastAuditCorruptedChunks > diagnosticsView.lastAuditRepairedChunks ? Theme.statusWarning : Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Button {
                                id: runGcBtn
                                objectName: "runStorageGcButton"
                                enabled: diagnosticsView.daemonOnline && !diagnosticsView.gcRunning
                                text: diagnosticsView.gcRunning ? qsTr("Running GC...") : qsTr("Run Storage GC")
                                Accessible.name: qsTr("Run storage garbage collection")
                                onClicked: diagnosticsView.runStorageGC()
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: runGcBtn.hovered ? Theme.bgHover : Theme.bgSurface
                                    border.color: Theme.borderSubtle
                                }
                                contentItem: RowLayout {
                                    spacing: 6
                                    BusyIndicator {
                                        visible: diagnosticsView.gcRunning
                                        running: diagnosticsView.gcRunning
                                        implicitWidth: 14
                                        implicitHeight: 14
                                    }
                                    Label {
                                        text: runGcBtn.text
                                        color: runGcBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceSm
                                        rightPadding: Theme.spaceSm
                                    }
                                }
                                HoverToolTip { text: qsTr("Reclaim unused cached storage; deleted files cannot be recovered") }
                            }

                            Button {
                                id: runAuditBtn
                                objectName: "runIntegrityAuditButton"
                                enabled: diagnosticsView.daemonOnline && !diagnosticsView.auditRunning
                                text: diagnosticsView.auditRunning ? qsTr("Auditing...") : qsTr("Run Integrity Audit")
                                Accessible.name: qsTr("Run integrity audit")
                                onClicked: diagnosticsView.runIntegrityAudit()
                                background: Rectangle {
                                    radius: Theme.radiusPill
                                    color: runAuditBtn.enabled ? (runAuditBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface
                                }
                                contentItem: RowLayout {
                                    spacing: 6
                                    BusyIndicator {
                                        visible: diagnosticsView.auditRunning
                                        running: diagnosticsView.auditRunning
                                        implicitWidth: 14
                                        implicitHeight: 14
                                    }
                                    Label {
                                        text: runAuditBtn.text
                                        color: runAuditBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: Theme.spaceSm
                                        rightPadding: Theme.spaceSm
                                    }
                                }
                                HoverToolTip { text: qsTr("Scan cached chunks and repair corrupted ones") }
                            }
                        }
                    }
                }

                // Card 4: Active Bandwidth Governance Summary
                Rectangle {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignTop
                    implicitHeight: bwSnapCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: bwSnapCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceSm

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Active Bandwidth Policy")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        GridLayout {
                            Layout.fillWidth: true
                            columns: 2
                            columnSpacing: Theme.spaceMd
                            rowSpacing: Theme.spaceXs

                            Label { text: qsTr("Active Schedule Window:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label {
                                text: diagnosticsView.bandwidthPolicy ? (diagnosticsView.bandwidthPolicy.active_window_label || "global") : "global"
                                color: Theme.accent
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }

                            Label { text: qsTr("Effective Upload Cap:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label {
                                text: diagnosticsView.formatRate(diagnosticsView.bandwidthPolicy ? diagnosticsView.bandwidthPolicy.effective_upload_bps : 0)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }

                            Label { text: qsTr("Effective Download Cap:"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                            Label {
                                text: diagnosticsView.formatRate(diagnosticsView.bandwidthPolicy ? diagnosticsView.bandwidthPolicy.effective_download_bps : 0)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontSm
                                font.bold: true
                            }
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            Item { Layout.fillWidth: true }

                            Button {
                                objectName: "diagnosticsConfigureLimitsButton"
                                text: qsTr("Configure Limits & Schedules...")
                                onClicked: diagnosticsView.openSettings()
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                            }
                        }
                    }
                }
            }

            // Connection & tracker telemetry (UI M25 / Core M17)
            ColumnLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                spacing: Theme.spaceMd
                visible: diagnosticsView.daemonOnline && diagnosticsView.networkDiagnosticsState !== "unknown"

                Rectangle {
                    objectName: "networkDiagnosticsUnsupportedNotice"
                    visible: diagnosticsView.networkDiagnosticsState === "unsupported"
                    Layout.fillWidth: true
                    implicitHeight: unsupportedCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.tintColor(Theme.statusWarning, 0.12)
                    border.color: Theme.statusWarning
                    border.width: 1
                    Accessible.role: Accessible.Pane
                    Accessible.name: qsTr("Connection and tracker telemetry unsupported")

                    ColumnLayout {
                        id: unsupportedCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: 4
                        Label {
                            text: qsTr("Connection & tracker telemetry")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }
                        Label {
                            Layout.fillWidth: true
                            text: diagnosticsView.networkDiagnosticsUpgradeText
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }
                }

                Rectangle {
                    objectName: "networkDiagnosticsEmptyNotice"
                    visible: diagnosticsView.networkDiagnosticsState === "empty"
                    Layout.fillWidth: true
                    implicitHeight: emptyRow.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1
                    Accessible.role: Accessible.Pane
                    Accessible.name: qsTr("No active connections or external trackers")

                    RowLayout {
                        id: emptyRow
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceMd

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Connected, but no active connections or external trackers.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }

                        Button {
                            objectName: "networkDiagnosticsEmptyRefresh"
                            text: qsTr("Refresh")
                            Accessible.name: qsTr("Refresh network diagnostics")
                            onClicked: diagnosticsView.refresh()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: parent.hovered ? Theme.accentHover : Theme.accent
                            }
                            contentItem: Label {
                                text: parent.text
                                color: Theme.bgCanvas
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                                leftPadding: Theme.spaceMd
                                rightPadding: Theme.spaceMd
                            }
                            HoverToolTip { text: qsTr("Re-request the connection and tracker inventory") }
                        }
                    }
                }

                ConnectionTable {
                    visible: diagnosticsView.networkDiagnosticsState === "ok"
                    Layout.fillWidth: true
                    rows: diagnosticsView.connections
                    summary: diagnosticsView.connectionsSummary
                    total: diagnosticsView.connectionsTotal
                    loaded: diagnosticsView.connections.length
                    loadingMore: diagnosticsView.loadingMoreConnections
                    exhausted: diagnosticsView.connectionsExhausted
                    onLoadMoreRequested: diagnosticsView.loadMoreConnections()
                }

                TrackerTable {
                    visible: diagnosticsView.networkDiagnosticsState === "ok"
                    Layout.fillWidth: true
                    rows: diagnosticsView.trackers
                    stateCounts: diagnosticsView.trackerStates
                    total: diagnosticsView.trackersTotal
                    loaded: diagnosticsView.trackers.length
                    loadingMore: diagnosticsView.loadingMoreTrackers
                    exhausted: diagnosticsView.trackersExhausted
                    onLoadMoreRequested: diagnosticsView.loadMoreTrackers()
                }
            }

            // Active Swarms Bottleneck Table Card
            Rectangle {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                Layout.bottomMargin: Theme.spaceLg
                implicitHeight: swarmsCol.implicitHeight + Theme.spaceLg * 2
                radius: Theme.radiusMd
                color: Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1

                ColumnLayout {
                    id: swarmsCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceLg
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Active Swarms & Bottlenecks (%1)").arg(diagnosticsView.activeSwarms.length)
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Label {
                        visible: diagnosticsView.activeSwarms.length === 0
                        Layout.fillWidth: true
                        text: qsTr("No active swarms right now. Start playing or seeding a release to inspect per-swarm throughput and bottlenecks.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Repeater {
                        model: diagnosticsView.activeSwarms

                        delegate: Rectangle {
                            id: swRowCard
                            required property var modelData

                            Layout.fillWidth: true
                            implicitHeight: swRowLayout.implicitHeight + Theme.spaceSm * 2
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                            border.width: 1

                            ColumnLayout {
                                id: swRowLayout
                                anchors.fill: parent
                                anchors.margins: Theme.spaceSm
                                spacing: 4

                                RowLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceSm

                                    Label {
                                        Layout.fillWidth: true
                                        text: (swRowCard.modelData.group_id || qsTr("public")) + "  •  " + String(swRowCard.modelData.info_hash_v2_hex || "").slice(0, 16)
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        font.family: "monospace"
                                        elide: Text.ElideRight
                                    }

                                    VisibilityBadge {
                                        visibilityMode: swRowCard.modelData.swarm_visibility || ""
                                    }

                                    Rectangle {
                                        implicitHeight: 20
                                        implicitWidth: bnLbl.implicitWidth + 12
                                        radius: Theme.radiusPill
                                        color: Theme.tintColor(diagnosticsView.bottleneckColor(swRowCard.modelData.bottleneck || ""), 0.2)
                                        border.color: diagnosticsView.bottleneckColor(swRowCard.modelData.bottleneck || "")

                                        Label {
                                            id: bnLbl
                                            anchors.centerIn: parent
                                            text: swRowCard.modelData.bottleneck || "healthy"
                                            color: Theme.textPrimary
                                            font.pixelSize: 10
                                            font.bold: true
                                        }
                                    }
                                }

                                RowLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceMd

                                    Label {
                                        text: qsTr("Plane: %1").arg(swRowCard.modelData.client_plane || "private")
                                        color: Theme.textSecondary
                                        font.pixelSize: 11
                                    }

                                    Label {
                                        text: qsTr("Peers: %1 (%2 seeders)")
                                            .arg(swRowCard.modelData.active_peers || 0)
                                            .arg(swRowCard.modelData.connected_seeders || 0)
                                        color: Theme.textSecondary
                                        font.pixelSize: 11
                                    }

                                    RowLayout {
                                        spacing: 2
                                        Icon {
                                            name: "arrow_upward"
                                            size: Theme.iconXs
                                            color: Theme.accent
                                        }
                                        Label {
                                            text: diagnosticsView.formatLiveSpeed(swRowCard.modelData.upload_rate_bps)
                                            color: Theme.accent
                                            font.pixelSize: 11
                                            font.bold: true
                                        }
                                        Label {
                                            text: "•"
                                            color: Theme.accent
                                            font.pixelSize: 11
                                        }
                                        Icon {
                                            name: "arrow_downward"
                                            size: Theme.iconXs
                                            color: Theme.accent
                                        }
                                        Label {
                                            text: diagnosticsView.formatLiveSpeed(swRowCard.modelData.download_rate_bps)
                                            color: Theme.accent
                                            font.pixelSize: 11
                                            font.bold: true
                                        }
                                    }

                                    Item { Layout.fillWidth: true }

                                    Label {
                                        text: diagnosticsView.hasBridge
                                            ? (coreBridge.formatBytes(swRowCard.modelData.completed_bytes || 0) + " / " + coreBridge.formatBytes(swRowCard.modelData.total_bytes || 0))
                                            : ""
                                        color: Theme.textMuted
                                        font.pixelSize: 11
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // UI M66.12: Read-only redacted Casting diagnostics summary card
            // (zero filesystem paths, URLs, tokens, device names, or LAN IPs).
            Rectangle {
                id: castDiagnosticsCard
                objectName: "castDiagnosticsCard"
                visible: diagnosticsView.castDiagnostics !== null
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceLg
                Layout.rightMargin: Theme.spaceLg
                Layout.bottomMargin: Theme.spaceLg
                implicitHeight: castDiagCol.implicitHeight + Theme.spaceLg * 2
                radius: Theme.radiusMd
                color: Theme.bgElevated
                border.color: Theme.borderSubtle
                border.width: 1

                readonly property var castData: diagnosticsView.castDiagnostics || ({})
                readonly property var discoveryData: castData.discovery || ({})
                readonly property var mediaServerData: castData.media_server || ({})
                readonly property var sessionData: castData.session || ({})

                ColumnLayout {
                    id: castDiagCol
                    anchors.fill: parent
                    anchors.margins: Theme.spaceLg
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Casting")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                        Accessible.role: Accessible.StaticText
                    }

                    Label {
                        objectName: "castDiagnosticsSupportLabel"
                        Layout.fillWidth: true
                        wrapMode: Text.Wrap
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        Accessible.role: Accessible.StaticText
                        text: {
                            var enabledText = castDiagnosticsCard.castData.chromecast_enabled ? qsTr("Enabled") : qsTr("Disabled")
                            var supportedText = castDiagnosticsCard.castData.supported ? qsTr("Supported") : qsTr("Unavailable")
                            var gate = String(castDiagnosticsCard.castData.gate_reason || "")
                            var base = qsTr("Chromecast: %1  •  Status: %2").arg(enabledText).arg(supportedText)
                            return gate.length > 0 ? (base + " (" + gate + ")") : base
                        }
                    }

                    Label {
                        objectName: "castDiagnosticsDiscoveryLabel"
                        Layout.fillWidth: true
                        wrapMode: Text.Wrap
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        Accessible.role: Accessible.StaticText
                        text: {
                            var d = castDiagnosticsCard.discoveryData
                            var avahi = d.avahi_active ? qsTr("active") : qsTr("off")
                            var mdns = d.mdns_active ? qsTr("active") : qsTr("off")
                            var ifaces = (d.interfaces && d.interfaces.length > 0) ? d.interfaces.join(", ") : qsTr("none")
                            var base = qsTr("Discovery: Avahi %1  •  mDNS %2  •  Interfaces: %3  •  Devices: %4 (%5 Chromecast, %6 DLNA)")
                                .arg(avahi)
                                .arg(mdns)
                                .arg(ifaces)
                                .arg(Number(d.devices_count || 0))
                                .arg(Number(d.chromecast_count || 0))
                                .arg(Number(d.dlna_count || 0))
                            var errCode = String(d.last_error_code || "")
                            return errCode.length > 0 ? (base + "  •  " + qsTr("Last error: %1").arg(errCode)) : base
                        }
                    }

                    Label {
                        objectName: "castDiagnosticsMediaServerLabel"
                        Layout.fillWidth: true
                        wrapMode: Text.Wrap
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        Accessible.role: Accessible.StaticText
                        text: {
                            var m = castDiagnosticsCard.mediaServerData
                            var daemonPort = Number(m.daemon_port || 0) > 0
                                ? qsTr("port %1").arg(Number(m.daemon_port))
                                : (m.daemon_lan_available ? qsTr("available") : qsTr("unavailable"))
                            var feederPort = Number(m.client_feeder_port || 0) > 0
                                ? qsTr("port %1").arg(Number(m.client_feeder_port))
                                : qsTr("idle")
                            return qsTr("Media ports: Daemon LAN %1  •  Client feeder %2").arg(daemonPort).arg(feederPort)
                        }
                    }

                    Label {
                        objectName: "castDiagnosticsSessionLabel"
                        Layout.fillWidth: true
                        wrapMode: Text.Wrap
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        Accessible.role: Accessible.StaticText
                        text: {
                            var s = castDiagnosticsCard.sessionData
                            var parts = [
                                qsTr("Session: %1").arg(String(s.state || "idle")),
                                s.connected ? qsTr("connected") : qsTr("disconnected")
                            ]
                            if (s.active_kind) parts.push(String(s.active_kind))
                            if (s.transport) parts.push(String(s.transport))
                            var errCode = String(s.last_error_code || "")
                            if (errCode.length > 0) {
                                var detail = Number(s.last_detailed_error_code || 0)
                                parts.push(detail > 0
                                    ? qsTr("last error: %1 (%2)").arg(errCode).arg(detail)
                                    : qsTr("last error: %1").arg(errCode))
                            }
                            return parts.join("  •  ")
                        }
                    }
                }
            }
        }
        }
    }

    DiagnosticsBundleDialog {
        id: bundleDialog
        onPreviewRequested: diagnosticsView.previewBundle()
        onSaveRequested: function(path) { diagnosticsView.saveBundle(path) }
    }
}
