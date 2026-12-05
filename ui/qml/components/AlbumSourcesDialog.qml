import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Choose Source dialog — explicit state machine (UI Milestone 22, plan §4.1/§7.1).
//
// Single source of truth: `dialogState` plus `openGeneration`. Every entry point
// (openFor, retry, refresh, external toggle) funnels through resolve(); replies are
// applied only when both the request id and the generation still match. The dialog
// therefore always settles in an observable state instead of staying blank/spinning:
// idle | loading | ready | empty | error | offline | no_tracks | local_album |
// inspect_download | inspect_pinned | canceled.
Popup {
    id: root
    objectName: "albumSourcesDialog"

    // ---- Inputs (owned by AlbumView) ---------------------------------------
    property string albumMbid: ""
    property string albumTitle: ""
    property string artistName: ""
    property var tracks: []
    property bool localAlbum: false
    property bool tracklistLoading: false
    property bool daemonOnline: true
    property bool albumPinned: false
    property bool albumDownloadActive: false
    property var downloadProgress: null
    property var warmup: ({})
    property var cacheStatus: null

    // ---- State machine ------------------------------------------------------
    property string dialogState: "idle"
    property int openGeneration: 0
    property string errorCode: ""
    property var resolveWarnings: []
    property var providerErrors: []
    property var queryBudget: ({})
    property bool cachedResult: false
    property int resolveElapsedMs: 0
    property real resolveStartedAt: 0
    property real lastForceRefreshAt: 0
    property bool retryAllowed: true
    property bool daemonOffline: false
    property bool sourcesExpired: false
    property var inspectProgress: null

    readonly property bool loading: dialogState === "loading"
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null

    // ---- M20 public surface (kept for AlbumView/Main and existing tests) ----
    property string errorText: ""
    property var sources: []
    property string sessionId: ""
    property string clientToken: ""
    property int expiresInMs: 0
    property string selectedSourceId: ""
    property bool fillUnmatched: false
    property bool includeExternal: true
    property string statusText: ""
    property bool cacheBusy: false
    property string reqResolveId: ""
    property int reqResolveGeneration: 0
    property string reqCacheId: ""
    property string pendingCacheSourceId: ""
    property int tokenSeq: 0
    property int listIndex: -1

    // Focus targets resolved by state (keyboard/a11y, plan §6.5).
    property Item firstSourceDownloadItem: null
    property Item retryButtonItem: null
    property Item closeButtonItem: null

    signal downloadRequested(string sessionId, string sourceId, bool fillUnmatched)
    signal dialogClosed()
    signal openDownloadsRequested()

    // ---- Derived presentation state ----------------------------------------
    readonly property string cacheState: root.cacheStatus && root.cacheStatus.state !== undefined
                                             ? String(root.cacheStatus.state) : ""
    readonly property int cacheCompleted: root.cacheStatus && root.cacheStatus.completed_tracks !== undefined
                                              ? Number(root.cacheStatus.completed_tracks) : 0
    readonly property int cacheTotal: root.cacheStatus && root.cacheStatus.total_tracks !== undefined
                                          ? Number(root.cacheStatus.total_tracks) : 0
    readonly property string cacheOrigin: root.cacheStatus && root.cacheStatus.origin !== undefined
                                              ? String(root.cacheStatus.origin) : ""
    readonly property bool badgesSurfaceVisible: root.dialogState !== "idle"
                                                 && root.dialogState !== "local_album"
                                                 && root.dialogState !== "no_tracks"
    readonly property bool cacheBadgeVisible: root.badgesSurfaceVisible
                                              && (root.cacheState === "queued"
                                                  || root.cacheState === "running"
                                                  || root.cacheState === "error")

    readonly property string warmupState: root.warmup && root.warmup.state !== undefined
                                              ? String(root.warmup.state) : ""
    readonly property int warmupTarget: root.warmup && root.warmup.target_tracks !== undefined
                                            ? Number(root.warmup.target_tracks) : 0
    readonly property bool warmupPillVisible: root.badgesSurfaceVisible
                                              && ((root.warmupState === "warming" && root.warmupTarget > 0)
                                                  || root.warmupState === "ready"
                                                  || root.warmupState === "partial"
                                                  || root.warmupState === "failed")

    readonly property bool retryVisible: root.dialogState === "error"
                                         || root.dialogState === "offline"
                                         || root.dialogState === "empty"
                                         || root.dialogState === "canceled"
    readonly property bool openDownloadsVisible: root.albumPinned
                                                 || root.dialogState === "inspect_download"
                                                 || root.dialogState === "inspect_pinned"

    readonly property int budgetUsed: {
        if (!root.queryBudget) return 0
        if (root.queryBudget.provider_queries_used !== undefined) return Number(root.queryBudget.provider_queries_used)
        if (root.queryBudget.used !== undefined) return Number(root.queryBudget.used)
        return 0
    }
    readonly property int budgetLimit: {
        if (!root.queryBudget) return 0
        if (root.queryBudget.limit !== undefined) return Number(root.queryBudget.limit)
        if (root.queryBudget.provider_queries_limit !== undefined) return Number(root.queryBudget.provider_queries_limit)
        return 0
    }
    readonly property bool budgetVisible: (root.dialogState === "ready" || root.dialogState === "empty")
                                          && root.budgetLimit > 0
    readonly property bool budgetAtLimit: root.budgetLimit > 0 && root.budgetUsed >= root.budgetLimit
    readonly property string budgetText: root.budgetAtLimit
                                             ? qsTr("Provider budget reached (%1/%2)").arg(root.budgetUsed).arg(root.budgetLimit)
                                             : qsTr("Provider budget %1/%2").arg(root.budgetUsed).arg(root.budgetLimit)

    readonly property int providerErrorCount: root.providerErrors ? root.providerErrors.length : 0
    readonly property int warningCount: root.resolveWarnings ? root.resolveWarnings.length : 0
    readonly property string warningsText: {
        if (root.providerErrorCount === 0 && root.warningCount === 0) return ""
        var names = []
        for (var i = 0; i < root.providerErrorCount && names.length < 2; ++i) {
            var entry = root.providerErrors[i]
            var name = entry && entry.provider_name ? String(entry.provider_name) : ""
            if (name.length > 0) names.push(name)
        }
        var text = qsTr("Some providers were unavailable.")
        if (names.length > 0) text += " " + names.join(", ")
        return text
    }
    readonly property bool warningsVisible: root.warningsText.length > 0
                                            && (root.dialogState === "ready" || root.dialogState === "empty")

    readonly property string emptyExplanation: {
        if (root.dialogState !== "empty") return ""
        if (root.daemonOffline) return qsTr("peerpolisd is offline, so only local and already-downloaded sources could be checked.")
        if (root.budgetAtLimit) return qsTr("No sources found. Provider budget reached (%1/%2); try again later.").arg(root.budgetUsed).arg(root.budgetLimit)
        return ""
    }
    readonly property string noTracksText: root.tracklistLoading
                                                ? qsTr("The tracklist is still loading.")
                                                : qsTr("This album has no tracklist to match yet.")

    readonly property var progressData: root.inspectProgress !== null
                                            ? root.inspectProgress
                                            : (root.downloadProgress !== null ? root.downloadProgress : ({}))
    readonly property var inspectTracks: root.progressData && root.progressData.tracks
                                              ? root.progressData.tracks : []
    readonly property int inspectCompleted: root.progressData && root.progressData.completed_tracks !== undefined
                                                ? Number(root.progressData.completed_tracks) : 0
    readonly property int inspectTotal: root.progressData && root.progressData.total_tracks !== undefined
                                            ? Number(root.progressData.total_tracks)
                                            : (root.tracks ? root.tracks.length : 0)
    readonly property real inspectPercent: root.progressData && root.progressData.percent !== undefined
                                                ? Math.max(0, Math.min(100, Number(root.progressData.percent))) : 0
    readonly property string inspectPercentText: root.inspectPercent > 0
                                                     ? qsTr("%1%").arg(Math.round(root.inspectPercent))
                                                     : ""

    readonly property string accessibleDialogName: qsTr("Album sources for %1").arg(
                                                       root.albumTitle.length > 0 ? root.albumTitle : root.albumMbid)

    // ---- Helpers ------------------------------------------------------------
    function isLocalId(id) {
        return String(id || "").indexOf("local:") === 0
    }

    function formatBytesLabel(bytes) {
        if (root.hasBridge && typeof coreBridge.formatBytes === "function") {
            return coreBridge.formatBytes(Number(bytes))
        }
        var value = Number(bytes)
        if (!isFinite(value) || value <= 0) return ""
        var units = ["B", "KB", "MB", "GB", "TB"]
        var unit = 0
        while (value >= 1024 && unit < units.length - 1) {
            value = value / 1024
            unit += 1
        }
        return (unit === 0 ? String(Math.round(value)) : value.toFixed(1)) + " " + units[unit]
    }

    function errorCopy(code, fallback) {
        switch (String(code || "")) {
        case "core is not started":
            return qsTr("The music core is not connected. Reconnect and try again.")
        case "invalid_argument":
            return qsTr("The tracklist is not loaded yet. Retry after the album finishes loading.")
        case "album_sources_failed":
            return qsTr("Could not check album sources. Check your connection and try again.")
        case "session_error":
            return qsTr("Could not prepare the source list. Try again.")
        case "not_initialized":
            return qsTr("Album source lookup is unavailable in this build.")
        default:
            return fallback && String(fallback).length > 0
                    ? String(fallback)
                    : qsTr("Could not check album sources. Check your connection and try again.")
        }
    }

    function resetForOpen() {
        root.dialogState = "idle"
        root.sources = []
        root.sessionId = ""
        root.selectedSourceId = ""
        root.expiresInMs = 0
        root.errorText = ""
        root.errorCode = ""
        root.statusText = ""
        root.resolveWarnings = []
        root.providerErrors = []
        root.queryBudget = ({})
        root.cachedResult = false
        root.resolveElapsedMs = 0
        root.resolveStartedAt = 0
        root.sourcesExpired = false
        root.reqResolveId = ""
        root.reqResolveGeneration = 0
        root.reqCacheId = ""
        root.pendingCacheSourceId = ""
        root.cacheBusy = false
        root.fillUnmatched = false
        root.listIndex = -1
        root.lastForceRefreshAt = 0
        root.retryAllowed = true
        root.clientToken = ""
        root.firstSourceDownloadItem = null
        root.inspectProgress = null
        root.includeExternal = true
    }

    // `options` is optional: AlbumView calls openFor(..., options) from QML while the
    // M20 regression test calls openFor(mbid, title, artist, tracks) from C++.
    function openFor(mbid, title, artist, trackList) {
        var options = arguments.length > 4 && arguments[4] ? arguments[4] : ({})
        if (root.reqResolveId.length > 0) root.cancelInflight()
        root.openGeneration += 1
        root.resetForOpen()

        root.albumMbid = String(mbid || "")
        root.albumTitle = String(title || "")
        root.artistName = String(artist || "")
        root.tracks = trackList || []

        var online = options.daemonOnline !== undefined ? options.daemonOnline === true : root.daemonOnline
        root.daemonOffline = !online
        root.includeExternal = online
        externalCheck.checked = root.includeExternal
        fillCheck.checked = false

        var localAlbumRequest = options.localAlbum !== undefined ? options.localAlbum === true : root.localAlbum
        var listLoading = options.tracklistLoading !== undefined ? options.tracklistLoading === true : root.tracklistLoading
        var pinned = options.pinned !== undefined ? options.pinned === true : root.albumPinned
        var downloadActive = options.downloadActive !== undefined ? options.downloadActive === true : root.albumDownloadActive
        if (options.progress !== undefined && options.progress !== null) root.inspectProgress = options.progress

        // §4.1 preconditions: never issue a request unless every precondition holds.
        if (!root.hasBridge || !coreBridge.coreConnected) {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (localAlbumRequest || root.isLocalId(root.albumMbid)) {
            root.dialogState = "local_album"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (listLoading || !root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (downloadActive) {
            root.dialogState = "inspect_download"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (pinned) {
            root.dialogState = "inspect_pinned"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.open()
        root.resolve(false)
    }

    function cancelToken() {
        if (root.clientToken.length === 0) return
        if (!root.hasBridge) {
            root.reqResolveId = ""
            return
        }
        var token = root.clientToken
        var mbid = root.albumMbid
        root.reqResolveId = ""
        coreBridge.callAsyncParams("album.sources.cancel", {
            album_mbid: mbid,
            client_token: token
        })
    }

    function cancelInflight() {
        if (root.reqResolveId.length === 0) return
        root.cancelToken()
    }

    function resolve(force) {
        if (!root.hasBridge || !coreBridge.coreConnected) {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            return
        }
        if (!root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            return
        }
        root.cancelToken()
        root.tokenSeq += 1
        root.clientToken = String(root.albumMbid.length > 0 ? root.albumMbid : "album") + ":" + root.tokenSeq
        root.openGeneration += 1
        root.dialogState = "loading"
        root.sources = []
        root.sessionId = ""
        root.selectedSourceId = ""
        root.expiresInMs = 0
        root.errorText = ""
        root.errorCode = ""
        root.statusText = ""
        root.resolveWarnings = []
        root.providerErrors = []
        root.queryBudget = ({})
        root.cachedResult = false
        root.sourcesExpired = false
        root.resolveElapsedMs = 0
        root.resolveStartedAt = Date.now()
        root.firstSourceDownloadItem = null
        root.listIndex = -1
        if (force === true) root.lastForceRefreshAt = Date.now()
        root.reqResolveGeneration = root.openGeneration
        root.reqResolveId = coreBridge.callAsyncParams("album.sources.resolve", {
            album_mbid: root.albumMbid,
            album_title: root.albumTitle,
            artist_name: root.artistName,
            album_track_count: root.tracks ? root.tracks.length : 0,
            client_token: root.clientToken,
            include_external: root.includeExternal && !root.daemonOffline,
            force_refresh: force === true,
            tracks: root.tracks ? root.tracks : []
        })
        Qt.callLater(root.focusInitialTarget)
    }

    function retry() {
        if (root.loading || !root.opened) return
        if (Date.now() - root.lastForceRefreshAt < 3000) return
        if (!root.hasBridge || !coreBridge.coreConnected) {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (!root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            return
        }
        root.resolve(true)
    }

    function refresh() {
        if (root.loading || !root.opened) return
        root.resolve(true)
    }

    function applyResolveResult(data) {
        var payload = data || ({})
        root.sessionId = payload.session_id ? String(payload.session_id) : ""
        root.expiresInMs = payload.expires_in_ms !== undefined ? Number(payload.expires_in_ms) : 0
        root.cachedResult = payload.cached === true
        root.queryBudget = payload.query_budget && typeof payload.query_budget === "object" ? payload.query_budget : ({})
        root.resolveWarnings = payload.warnings && payload.warnings.length !== undefined ? payload.warnings : []
        root.providerErrors = payload.provider_errors && payload.provider_errors.length !== undefined ? payload.provider_errors : []
        var state = payload.state ? String(payload.state) : ""
        var list = payload.sources ? payload.sources : []
        if (state === "canceled") {
            root.dialogState = root.opened ? "canceled" : "idle"
            root.errorText = root.opened ? qsTr("Source check was canceled.") : ""
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (list.length === 0) {
            root.sources = []
            root.sessionId = ""
            root.selectedSourceId = ""
            root.dialogState = "empty"
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.sources = list
        root.dialogState = "ready"
        var firstDownloadable = ""
        var firstAny = ""
        for (var i = 0; i < list.length; ++i) {
            var sourceId = String(list[i].source_id || "")
            if (sourceId.length === 0) continue
            if (firstAny.length === 0) firstAny = sourceId
            if (list[i].downloadable !== false && firstDownloadable.length === 0) firstDownloadable = sourceId
        }
        root.selectedSourceId = firstDownloadable.length > 0 ? firstDownloadable : firstAny
        root.listIndex = 0
        root.retryAllowed = true
        Qt.callLater(root.focusInitialTarget)
    }

    function applyResolveError(error, code) {
        var normalized = String(code || "")
        root.errorCode = normalized
        root.retryAllowed = normalized !== "not_initialized"
        if (normalized === "core is not started") {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.dialogState = "error"
        root.errorText = root.errorCopy(normalized, error)
        Qt.callLater(root.focusInitialTarget)
    }

    function focusInitialTarget() {
        if (!root.opened) return
        if (root.retryVisible && root.retryAllowed && root.retryButtonItem) {
            root.retryButtonItem.forceActiveFocus()
            return
        }
        if (root.dialogState === "ready" && root.firstSourceDownloadItem) {
            root.firstSourceDownloadItem.forceActiveFocus()
            return
        }
        if (root.closeButtonItem) root.closeButtonItem.forceActiveFocus()
    }

    // ---- M20 API (unchanged semantics) -------------------------------------
    function selectSource(sourceId) {
        root.selectedSourceId = String(sourceId || "")
    }

    function canDownload(source) {
        if (!source) return false
        if (root.dialogState !== "ready") return false
        if (root.sourcesExpired) return false
        if (source.downloadable === false) return false
        return root.selectedSourceId.length > 0
    }

    function downloadSelected() {
        var source = root.selectedSource()
        if (!source || !root.canDownload(source)) return
        root.downloadRequested(root.sessionId, String(source.source_id || ""), root.fillUnmatched)
        root.close()
    }

    function selectedSource() {
        for (var i = 0; i < root.sources.length; ++i) {
            if (String(root.sources[i].source_id || "") === root.selectedSourceId) return root.sources[i]
        }
        return null
    }

    function sourceSummary() {
        var source = root.selectedSource()
        if (!source) return ""
        return String(source.release_title || "") + " · " + root.sourceRangeLabel(source)
    }

    function cacheOnDebrid(source) {
        if (!source || !source.info_hash || String(source.info_hash).length !== 40) {
            root.statusText = qsTr("This source has no usable v1 info hash.")
            return
        }
        if (root.cacheBusy) return
        if (!root.hasBridge || !coreBridge.coreConnected) {
            root.statusText = qsTr("The music core is not connected. Reconnect and try again.")
            return
        }
        root.cacheBusy = true
        root.pendingCacheSourceId = String(source.source_id || "")
        var payloadTracks = []
        for (var i = 0; i < root.tracks.length; ++i) {
            var track = root.tracks[i]
            payloadTracks.push({
                recording_mbid: track.recording_mbid || "",
                title: track.title || "",
                artist_name: track.artist_name || root.artistName,
                album_title: track.album_title || root.albumTitle,
                track_number: track.track_number || 0,
                disc_number: track.disc_number || 0,
                duration_ms: track.duration_ms || 0
            })
        }
        root.reqCacheId = coreBridge.callAsyncParams("debrid.cloud.submit", {
            provider_id: source.debrid_provider_id || "",
            info_hash: source.info_hash,
            info_hash_v2: source.info_hash_v2 || "",
            album_mbid: root.albumMbid,
            album_title: root.albumTitle,
            artist_name: root.artistName,
            tracks: payloadTracks,
            auto_download_after_cache: true
        })
    }

    function sourceRangeLabel(source) {
        if (!source || !source.coverage) return ""
        var coverage = source.coverage
        var label = String(coverage.matched_tracks || 0) + "/" + String(coverage.total_tracks || 0) + " " + qsTr("tracks")
        if (coverage.complete === false) label = qsTr("at least ") + label
        return label
    }

    function unmatchedText(source) {
        if (!source || !source.unmatched_tracks) return ""
        var names = []
        for (var i = 0; i < Math.min(5, source.unmatched_tracks.length); ++i) {
            names.push(source.unmatched_tracks[i].title)
        }
        return qsTr("Missing: ") + names.join(", ")
    }

    function sourceTierLabel(tier) {
        switch (Number(tier)) {
        case 1: return qsTr("Local")
        case 2: return qsTr("Private Group")
        case 3: return qsTr("Public Group")
        case 4: return qsTr("External")
        default: return qsTr("Source")
        }
    }

    // ---- Popup lifecycle ---------------------------------------------------
    width: Math.min(720, parent ? parent.width - 32 : 720)
    height: Math.min(620, parent ? parent.height - 32 : 620)
    modal: true
    focus: true
    closePolicy: Popup.CloseOnEscape
    padding: 0

    onOpened: {
        FocusContext.pushEscapeBlocker()
        Qt.callLater(root.focusInitialTarget)
    }
    onClosed: {
        FocusContext.popEscapeBlocker()
        root.cancelInflight()
        root.dialogState = "idle"
        root.reqResolveGeneration = 0
        root.resolveStartedAt = 0
        root.dialogClosed()
    }

    Timer {
        // Elapsed-time hint after 8 s of resolving (§4.1 loading row).
        interval: 1000
        repeat: true
        running: root.opened && root.loading
        onTriggered: root.resolveElapsedMs += 1000
    }

    Timer {
        interval: 1000
        repeat: true
        running: root.opened && root.expiresInMs > 0
        onTriggered: {
            root.expiresInMs = Math.max(0, root.expiresInMs - 1000)
            if (root.expiresInMs === 0) root.sourcesExpired = true
        }
    }

    Connections {
        target: root.hasBridge ? coreBridge : null
        ignoreUnknownSignals: true

        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "album.sources.resolve") {
                if (root.reqResolveId.length === 0 || requestId !== root.reqResolveId) return
                if (root.reqResolveGeneration !== root.openGeneration) return
                root.reqResolveId = ""
                root.resolveElapsedMs = root.resolveStartedAt > 0
                        ? Math.max(0, Date.now() - root.resolveStartedAt) : 0
                root.resolveStartedAt = 0
                if (!ok) {
                    root.applyResolveError(error, root.hasBridge ? coreBridge.lastErrorCode : "")
                    return
                }
                root.applyResolveResult(data)
                return
            }
            if (method === "debrid.cloud.submit" && requestId === root.reqCacheId) {
                root.reqCacheId = ""
                root.cacheBusy = false
                root.pendingCacheSourceId = ""
                if (!ok) {
                    root.statusText = error && error.length > 0 ? error : qsTr("Could not cache on Debrid.")
                    return
                }
                root.statusText = qsTr("Caching on Debrid — this download will start automatically when ready.")
                root.close()
            }
        }
    }

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    contentItem: FocusScope {
        id: contentRoot

        Accessible.role: Accessible.Dialog
        Accessible.name: root.accessibleDialogName

        ColumnLayout {
            anchors.fill: parent
            spacing: 0

            // ---- Header (always visible) -----------------------------------
            RowLayout {
                Layout.fillWidth: true
                Layout.margins: 14
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Album sources — %1").arg(root.albumTitle.length > 0 ? root.albumTitle : root.albumMbid)
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    elide: Text.ElideRight
                }
                Label {
                    objectName: "albumSourcesExpiry"
                    visible: root.dialogState === "ready" && root.expiresInMs > 0 && !root.sourcesExpired
                    text: qsTr("Expires in %1s").arg(Math.ceil(root.expiresInMs / 1000))
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
                Label {
                    visible: root.sourcesExpired
                    text: qsTr("Sources expired. Refresh before downloading.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                }
                Button {
                    objectName: "albumSourcesRefresh"
                    text: qsTr("Refresh")
                    Accessible.name: qsTr("Refresh album sources")
                    enabled: !root.loading && root.dialogState !== "idle"
                    onClicked: root.refresh()
                    HoverToolTip { text: qsTr("Resolve album sources again") }
                }
                ToolButton {
                    id: dismissButton
                    objectName: "albumSourcesDismiss"
                    text: "×"
                    onClicked: root.close()
                    contentItem: Label {
                        text: "×"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontMd
                    }
                    Accessible.name: qsTr("Close album sources")
                    HoverToolTip {
                        text: root.loading
                            ? qsTr("Close the dialog; an active resolve is canceled")
                            : qsTr("Close the dialog")
                    }
                }
            }

            // ---- External sources toggle (disabled while loading / offline) --
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                spacing: Theme.spaceSm

                CheckBox {
                    id: externalCheck
                    objectName: "albumSourcesExternal"
                    focusPolicy: Qt.StrongFocus
                    enabled: !root.loading && !root.daemonOffline && root.daemonOnline
                    text: qsTr("Search external sources (public/Debrid)")
                    Accessible.name: text
                    Accessible.description: qsTr("Also query public and Debrid release sources")
                    checked: root.includeExternal
                    onToggled: {
                        if (root.loading || root.daemonOffline || !root.daemonOnline) {
                            externalCheck.checked = root.includeExternal
                            return
                        }
                        root.includeExternal = externalCheck.checked
                        root.resolve(false)
                    }
                    contentItem: Label {
                        text: externalCheck.text
                        color: externalCheck.enabled ? Theme.textSecondary : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        leftPadding: 4
                    }
                    HoverToolTip {
                        text: qsTr("peerpolisd is offline; external sources are unavailable")
                        tooltipEnabled: !externalCheck.enabled && (root.daemonOffline || !root.daemonOnline)
                    }
                }
                Item { Layout.fillWidth: true }
            }

            // ---- Badges row (warmup / auto-cache / offline pin) ------------
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                Layout.bottomMargin: 6
                spacing: Theme.spaceSm
                visible: root.badgesSurfaceVisible

                WarmupStatePill {
                    objectName: "albumSourcesWarmupPill"
                    warmup: root.warmup
                    visible: root.warmupPillVisible
                    Layout.alignment: Qt.AlignVCenter
                }
                AlbumCacheBadge {
                    objectName: "albumSourcesCacheBadge"
                    state: root.cacheState
                    completedTracks: root.cacheCompleted
                    totalTracks: root.cacheTotal
                    origin: root.cacheOrigin
                    visible: root.cacheBadgeVisible
                    Layout.alignment: Qt.AlignVCenter
                }
                Rectangle {
                    id: pinChip
                    objectName: "albumSourcesPinChip"
                    visible: root.badgesSurfaceVisible && root.albumPinned
                    implicitWidth: pinChipLabel.implicitWidth + 18
                    implicitHeight: 22
                    radius: Theme.radiusPill
                    color: Theme.tintColor(Theme.accent, 0.14)
                    border.color: Theme.tintColor(Theme.accent, 0.35)
                    border.width: 1
                    Label {
                        id: pinChipLabel
                        anchors.centerIn: parent
                        text: qsTr("Pinned offline")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: qsTr("Album is pinned for offline listening")
                }
                Item { Layout.fillWidth: true }
            }

            // ---- Scrollable body (exactly one state block at a time) ------
            ScrollView {
                id: bodyScroll
                objectName: "albumSourcesList"
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                Layout.bottomMargin: 6
                clip: true
                contentWidth: availableWidth
                ScrollBar.vertical.policy: ScrollBar.AsNeeded

                ColumnLayout {
                    width: bodyScroll.availableWidth
                    spacing: 8

                    // Banner row: daemon-offline, cached, budget, provider warnings.
                    Label {
                        objectName: "albumSourcesOfflineBanner"
                        visible: root.daemonOffline
                        Layout.fillWidth: true
                        text: qsTr("peerpolisd is offline — only local and downloaded sources are available.")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        maximumLineCount: 2
                        elide: Text.ElideRight
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        visible: root.cachedResult || root.budgetVisible
                        Label {
                            objectName: "albumSourcesCachedChip"
                            visible: root.cachedResult && root.dialogState === "ready"
                            text: qsTr("Showing cached results")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }
                        Label {
                            objectName: "albumSourcesBudget"
                            visible: root.budgetVisible
                            text: root.budgetText
                            color: root.budgetAtLimit ? Theme.statusWarning : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }
                        Item { Layout.fillWidth: true }
                    }
                    Label {
                        objectName: "albumSourcesWarnings"
                        visible: root.warningsVisible
                        Layout.fillWidth: true
                        text: root.warningsText
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        maximumLineCount: 2
                        elide: Text.ElideRight
                    }

                    // loading
                    ColumnLayout {
                        objectName: "albumSourcesLoading"
                        Layout.fillWidth: true
                        spacing: 6
                        visible: root.loading
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Resolving releases…")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                            }
                            BusyIndicator {
                                running: root.loading
                                Layout.preferredWidth: 24
                                Layout.preferredHeight: 24
                            }
                        }
                        Label {
                            objectName: "albumSourcesElapsed"
                            visible: root.resolveElapsedMs >= 8000
                            text: qsTr("Still checking sources… you can cancel.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                        }
                    }

                    // error
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        visible: root.dialogState === "error"
                        Label {
                            objectName: "albumSourcesError"
                            Layout.fillWidth: true
                            text: root.errorText
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                        Label {
                            visible: root.errorCode.length > 0
                            Layout.fillWidth: true
                            text: root.errorCode
                            color: Theme.textMuted
                            font.pixelSize: 10
                            elide: Text.ElideRight
                        }
                    }

                    // empty
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        visible: root.dialogState === "empty"
                        Label {
                            objectName: "albumSourcesEmpty"
                            Layout.fillWidth: true
                            text: qsTr("No release covers this album yet.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                        Label {
                            visible: root.emptyExplanation.length > 0
                            Layout.fillWidth: true
                            text: root.emptyExplanation
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    // offline (music core unreachable)
                    Label {
                        objectName: "albumSourcesOffline"
                        visible: root.dialogState === "offline"
                        Layout.fillWidth: true
                        text: root.errorText.length > 0
                              ? root.errorText
                              : qsTr("The music core is not connected. Reconnect and try again.")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontSm
                        wrapMode: Text.Wrap
                    }

                    // no tracks
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        visible: root.dialogState === "no_tracks"
                        Label {
                            objectName: "albumSourcesNoTracks"
                            Layout.fillWidth: true
                            text: root.noTracksText
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                        Label {
                            visible: !root.tracklistLoading
                            Layout.fillWidth: true
                            text: qsTr("Load the album first.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    // local album (defense in depth; the header controls stay disabled)
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        visible: root.dialogState === "local_album"
                        Label {
                            objectName: "albumSourcesLocal"
                            Layout.fillWidth: true
                            text: qsTr("This release comes from local file tags. There are no release sources to choose.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                    }

                    // canceled resolve
                    Label {
                        objectName: "albumSourcesCanceled"
                        visible: root.dialogState === "canceled"
                        Layout.fillWidth: true
                        text: qsTr("Source check was canceled.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        wrapMode: Text.Wrap
                    }

                    // inspect active download
                    ColumnLayout {
                        objectName: "albumSourcesInspect"
                        Layout.fillWidth: true
                        spacing: 6
                        visible: root.dialogState === "inspect_download"
                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Download in progress — %1/%2 tracks.").arg(root.inspectCompleted).arg(root.inspectTotal)
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                        ProgressBar {
                            Layout.fillWidth: true
                            from: 0
                            to: 100
                            value: root.inspectPercent
                        }
                        Repeater {
                            model: root.inspectTracks
                            delegate: RowLayout {
                                required property var modelData
                                required property int index
                                objectName: "albumSourcesInspectTrack_" + index
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: (modelData.title ? String(modelData.title) : qsTr("Track"))
                                        + (modelData.status ? " • " + String(modelData.status) : "")
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                    elide: Text.ElideRight
                                }
                                Label {
                                    visible: String(modelData.source_label || "").length > 0
                                    text: String(modelData.source_label || "")
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                    elide: Text.ElideRight
                                }
                                Label {
                                    text: modelData.percent !== undefined && Number(modelData.percent) >= 0
                                          ? qsTr("%1%").arg(Math.round(Number(modelData.percent))) : ""
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                }
                            }
                        }
                    }

                    // inspect pinned
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 4
                        visible: root.dialogState === "inspect_pinned"
                        Label {
                            objectName: "albumSourcesInspectPinned"
                            Layout.fillWidth: true
                            text: qsTr("This album is already downloaded for offline listening. Remove the offline copy to pick a different source.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }
                    }

                    // source list
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 6
                        visible: root.dialogState === "ready" && root.sources.length > 0
                        Repeater {
                            id: sourcesRepeater
                            objectName: "albumSourcesRepeater"
                            model: root.sources
                            delegate: Rectangle {
                                id: sourceCard
                                required property var modelData
                                required property int index
                                objectName: "sourceRow_" + String(modelData.source_id || index)
                                Layout.fillWidth: true
                                implicitHeight: sourceCol.implicitHeight + 16
                                radius: Theme.radiusSm
                                color: root.selectedSourceId === String(modelData.source_id || "") ? Theme.bgHover : Theme.bgSurface
                                border.color: root.selectedSourceId === String(modelData.source_id || "") ? Theme.accent : Theme.borderSubtle
                                border.width: 1
                                Component.onCompleted: {
                                    if (index === 0) root.firstSourceDownloadItem = downloadBtn
                                }

                                Accessible.role: Accessible.ListItem
                                Accessible.name: qsTr("%1, %2, %3")
                                                     .arg(String(modelData.release_title || ""))
                                                     .arg(root.sourceRangeLabel(modelData))
                                                     .arg(root.sourceTierLabel(modelData.tier))
                                Accessible.selected: root.selectedSourceId === String(modelData.source_id || "")

                                MouseArea {
                                    anchors.fill: parent
                                    onClicked: root.selectSource(String(sourceCard.modelData.source_id || ""))
                                }

                                ColumnLayout {
                                    id: sourceCol
                                    anchors.fill: parent
                                    anchors.margins: 8
                                    spacing: 4

                                    RowLayout {
                                        Layout.fillWidth: true
                                        Label {
                                            Layout.fillWidth: true
                                            text: "#" + String(modelData.rank || (index + 1)) + "  " + String(modelData.release_title || "")
                                            color: Theme.textPrimary
                                            font.pixelSize: Theme.fontSm
                                            font.bold: true
                                            elide: Text.ElideRight
                                        }
                                        VisibilityBadge {
                                            visibilityMode: String(modelData.visibility || "")
                                            seeders: modelData.seeders !== undefined ? Number(modelData.seeders) : -1
                                            compact: true
                                        }
                                    }

                                    Label {
                                        Layout.fillWidth: true
                                        text: root.sourceTierLabel(modelData.tier)
                                            + (modelData.provider_name ? " • " + String(modelData.provider_name) : "")
                                            + (modelData.codec ? " • " + String(modelData.codec) : "")
                                            + (modelData.quality ? " • " + String(modelData.quality) : "")
                                            + (modelData.size_bytes ? " • " + root.formatBytesLabel(Number(modelData.size_bytes)) : "")
                                        color: Theme.textSecondary
                                        font.pixelSize: 10
                                        elide: Text.ElideRight
                                    }

                                    RowLayout {
                                        Layout.fillWidth: true
                                        Label {
                                            Layout.fillWidth: true
                                            text: root.sourceRangeLabel(modelData)
                                            color: Theme.textSecondary
                                            font.pixelSize: 10
                                        }
                                        Label {
                                            visible: Number(modelData.unmatched_count || 0) > 0
                                            text: qsTr("%1 missing").arg(Number(modelData.unmatched_count || 0))
                                            color: Theme.statusWarning
                                            font.pixelSize: 10
                                        }
                                        Rectangle {
                                            visible: String(modelData.debrid_status || "").length > 0
                                            implicitWidth: debridLabel.implicitWidth + 10
                                            implicitHeight: 18
                                            radius: Theme.radiusPill
                                            color: Theme.bgElevated
                                            border.color: Theme.borderSubtle
                                            Label {
                                                id: debridLabel
                                                anchors.centerIn: parent
                                                text: modelData.debrid_cloud_status
                                                    ? qsTr("Debrid • %1").arg(modelData.debrid_cloud_status)
                                                    : (modelData.debrid_status === "cached" ? qsTr("Debrid cached") : qsTr("Debrid not cached"))
                                                color: Theme.textSecondary
                                                font.pixelSize: 9
                                            }
                                        }
                                    }

                                    ProgressBar {
                                        Layout.fillWidth: true
                                        from: 0
                                        to: 100
                                        value: modelData.coverage ? Number(modelData.coverage.percent) : 0
                                    }

                                    Label {
                                        visible: Number(modelData.unmatched_count || 0) > 0
                                                 && modelData.unmatched_tracks && modelData.unmatched_tracks.length > 0
                                        Layout.fillWidth: true
                                        text: root.unmatchedText(modelData)
                                        color: Theme.textMuted
                                        font.pixelSize: 9
                                        wrapMode: Text.Wrap
                                    }

                                    RowLayout {
                                        Layout.fillWidth: true
                                        Button {
                                            id: downloadBtn
                                            objectName: "albumSourceDownload_" + String(modelData.source_id || index)
                                            focusPolicy: Qt.StrongFocus
                                            Accessible.name: qsTr("Download from this release")
                                            text: modelData.coverage && modelData.coverage.percent < 100
                                                ? qsTr("Download %1 Matched Tracks").arg(modelData.coverage.matched_tracks)
                                                : qsTr("Download from This Source")
                                            enabled: modelData.downloadable === true
                                                     && root.selectedSourceId === String(modelData.source_id || "")
                                                     && root.dialogState === "ready"
                                                     && !root.sourcesExpired
                                            onClicked: {
                                                root.selectSource(String(modelData.source_id || ""))
                                                root.downloadSelected()
                                            }
                                            HoverToolTip { text: qsTr("Download the matched tracks from this release") }
                                        }
                                        Button {
                                            objectName: "albumSourceCache_" + String(modelData.source_id || index)
                                            focusPolicy: Qt.StrongFocus
                                            Accessible.name: qsTr("Cache on Debrid and download")
                                            visible: modelData.requires_debrid_cache === true
                                                || (modelData.debrid_status === "not_cached" && modelData.debrid_cloud_status !== "ready")
                                            text: qsTr("Cache on Debrid & Download")
                                            enabled: modelData.info_hash && String(modelData.info_hash).length === 40 && !root.cacheBusy
                                            onClicked: root.cacheOnDebrid(modelData)
                                            HoverToolTip { text: qsTr("Ask Debrid to cache this release, then download") }
                                        }
                                        Item { Layout.fillWidth: true }
                                    }

                                    Label {
                                        visible: modelData.downloadable === false && modelData.download_disabled_reason
                                        Layout.fillWidth: true
                                        text: modelData.download_disabled_reason ? String(modelData.download_disabled_reason) : ""
                                        color: Theme.statusWarning
                                        font.pixelSize: 9
                                        wrapMode: Text.Wrap
                                    }
                                }
                            }
                        }
                    }

                    // shared Retry action for error/offline/empty/canceled
                    Button {
                        id: retryBtn
                        objectName: "albumSourcesRetry"
                        focusPolicy: Qt.StrongFocus
                        Layout.alignment: Qt.AlignLeft
                        text: qsTr("Retry")
                        Accessible.name: qsTr("Retry resolving sources")
                        visible: root.retryVisible
                        enabled: root.retryAllowed && !root.loading
                        onClicked: root.retry()
                        Component.onCompleted: root.retryButtonItem = retryBtn
                        HoverToolTip { text: qsTr("Try resolving album sources again") }
                    }

                    Item { Layout.fillHeight: true }
                }
            }

            // ---- Footer (always visible, keyboard-safe at small sizes) -----
            ColumnLayout {
                Layout.fillWidth: true
                Layout.margins: 14
                spacing: 6

                CheckBox {
                    id: fillCheck
                    objectName: "albumSourcesFillUnmatched"
                    Accessible.name: text
                    Accessible.description: qsTr("Also fill missing tracks from other releases")
                    visible: {
                        var source = root.selectedSource()
                        return !!source && Number(source.unmatched_count || 0) > 0
                    }
                    text: qsTr("Fill missing tracks from other listed releases (mixed sources)")
                    onToggled: root.fillUnmatched = checked
                    contentItem: Label {
                        text: fillCheck.text
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        leftPadding: 4
                        wrapMode: Text.Wrap
                    }
                }

                Label {
                    objectName: "albumSourcesStatus"
                    visible: root.statusText.length > 0
                    Layout.fillWidth: true
                    text: root.statusText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        objectName: "albumSourcesOpenDownloads"
                        focusPolicy: Qt.StrongFocus
                        visible: root.openDownloadsVisible
                        text: qsTr("Downloads")
                        Accessible.name: qsTr("Open downloads")
                        onClicked: {
                            root.openDownloadsRequested()
                            root.close()
                        }
                        HoverToolTip {
                            text: qsTr("Open the Downloads view")
                            shortcut: Shortcuts.label("openDownloads")
                        }
                    }
                    Item { Layout.fillWidth: true }
                    Button {
                        id: closeBtn
                        objectName: "albumSourcesClose"
                        focusPolicy: Qt.StrongFocus
                        text: root.loading ? qsTr("Cancel") : qsTr("Close")
                        Accessible.name: root.loading ? qsTr("Cancel and close album sources") : qsTr("Close album sources")
                        onClicked: root.close()
                        Component.onCompleted: root.closeButtonItem = closeBtn
                        HoverToolTip {
                            text: root.loading
                                ? qsTr("Close the dialog; an active resolve is canceled")
                                : qsTr("Close the dialog")
                        }
                    }
                    Button {
                        objectName: "albumSourcesDownloadSelected"
                        focusPolicy: Qt.StrongFocus
                        text: qsTr("Download Selected Source")
                        Accessible.name: qsTr("Download selected source")
                        enabled: root.canDownload(root.selectedSource())
                        onClicked: root.downloadSelected()
                        HoverToolTip { text: qsTr("Download the selected release") }
                    }
                }
            }
        }

    }
}
