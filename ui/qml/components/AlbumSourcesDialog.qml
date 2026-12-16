import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Choose Source dialog (UI M22b repair — plan §5 D1–D6/D10, §6–§8).
//
// Single source of truth: `dialogState` plus `openGeneration`. Every entry point
// (openFor, tracksUpdated, retry, refresh, external opt-in) funnels through
// resolve(); replies are applied only when both the request id and the generation
// still match, and only the latest request may change `dialogState`. The dialog is
// overlay-parented (never sized from the album-header item that declares it), has
// one bounded body viewport (list OR text, never both, never blank), and every
// state renders copy and at least one action.
//
// States: idle | loading | ready | empty | timed_out | error | offline | no_album |
//         no_tracks | local_album | reference_downloading | reference_pinned | canceled.
// Reference modes (already offline / download running) still resolve cache-first
// and render the source list read-only with an explanatory banner.
OverlayPanel {
    id: root
    objectName: "albumSourcesDialog"

    // ---- Inputs (owned by AlbumView) ---------------------------------------
    property string albumMbid: ""
    property string albumTitle: ""
    property string artistName: ""
    property string artistMbid: ""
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
    // UI Milestone 35: progressive search state (upsert rows keyed by source_key).
    property string searchPhase: ""
    property int searchProvidersTotal: 0
    property int searchProvidersDone: 0
    property int searchProvidersFailed: 0
    property var searchProviderStates: []
    property int inspectDoneCount: 0
    property int inspectTotalCount: 0
    property string selectedSourceKey: ""
    property int closedGeneration: 0

    // UI Milestone 60: measured budget truth and late-provider appends.
    property bool timedOut: false
    property bool partialResult: false
    property int deadlineMs: 0
    property int lateWindowMs: 0
    property bool lateRunning: false
    property bool lateDone: false
    property var providersPending: []
    property int providersAnswered: 0
    property int inspectDoneReported: 0
    property int inspectTotalReported: 0
    property int debridBudgetMs: 6000
    property bool refreshing: false
    property var previousSnapshot: null

    // "" | "downloading" | "pinned" — resolves first, renders reference list.
    property string referenceMode: ""

    // Explainability mirrored from the additive Go response fields (plan §5 D5).
    property string emptyReason: ""
    property string emptyExplanation: ""
    property string externalMode: ""
    property int externalProvidersAvailable: 0
    property bool debridEnabled: false
    property int debridProvidersAvailable: 0
    property bool providersReported: false
    property bool daemonReportedOnline: true

    // UI Milestone 33: post-render Debrid availability. Rows arrive on the existing
    // album.sources.progress stream with phase="debrid"; they are buffered until the final
    // response has been applied so a fast event can never be overwritten by the final list.
    property var debridUpdates: ({})
    property var debridRankedKeys: []
    property bool debridFinalApplied: false
    property string orderingSummary: ""
    property int debridProvidersDone: 0
    property int debridProvidersTotal: 0
    property var debridConfirmSource: null
    property string debridConfirmProviderID: ""
    property string debridConfirmProviderName: ""
    property var debridSlots: ({})
    property bool debridAutoDownload: false
    // UI M92: opened from the "Download via Debrid" intent the confirmation
    // pre-checks auto-download (the user already asked for the files).
    property bool debridConfirmPrecheckAuto: false
    property bool debridSettingsReady: false
    property string debridConfirmError: ""
    property string reqDebridSettingsId: ""
    property string reqDebridSlotsId: ""

    // Presentation only.
    property bool whyExpanded: false
    property bool focusPending: false
    property bool suppressExternalToggle: false
    property bool updatingFromResponse: false

    // ---- M20/M22 public surface (kept for AlbumView/Main and existing tests) ----
    property string errorText: ""
    property var sources: []
    property string sessionId: ""
    property string clientToken: ""
    property int expiresInMs: 0
    property string selectedSourceId: ""
    property bool fillUnmatched: false
    property string downloadScope: "current_album"
    property bool includeExternal: true
    // True only after the user explicitly toggled "Search external sources";
    // the first resolve always omits include_external so Go applies Auto/Ask.
    property bool externalExplicit: false
    property string statusText: ""
    property bool cacheBusy: false
    property string reqResolveId: ""
    property int reqResolveGeneration: 0
    property string reqCacheId: ""
    property string pendingCacheSourceId: ""
    property string reqInspectId: ""
    property string inspectingSourceId: ""
    property bool inspectBusy: reqInspectId.length > 0
    property int tokenSeq: 0
    property int listIndex: -1

    // Focus targets resolved by state (keyboard/a11y, plan §6.2 invariant 8).
    property Item firstSourceDownloadItem: null
    property Item retryButtonItem: null
    property Item closeButtonItem: null
    property Item openDownloadsButtonItem: null

    // UI M92: optional explicit delivery intent forwarded to offline.pin.
    // "" and "auto" keep the historical routing; "torrent" forces BitTorrent;
    // "debrid" forces the Debrid handoff. Existing 4-arg connections keep
    // working (QML fills missing signal arguments with undefined).
    signal downloadRequested(string sessionId, string sourceId, bool fillUnmatched, string downloadScope, string deliveryMode)
    signal dialogClosed()
    signal openDownloadsRequested()
    // Additive: lets the caller navigate to Settings → Addons / Diagnostics for
    // the actionable empty-state actions (wired by AlbumView; safe if unconnected).
    signal settingsRequested(string section)

    // ---- Derived presentation state ----------------------------------------
    readonly property bool loading: dialogState === "loading"
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool bridgeReady: hasBridge && coreBridge.coreConnected === true
    readonly property bool progressiveActive: dialogState === "loading" && sources.length > 0
    readonly property bool listStateActive: dialogState === "ready"
                                            || dialogState === "reference_downloading"
                                            || dialogState === "reference_pinned"
                                            || progressiveActive
    readonly property bool referenceActive: referenceMode.length > 0
    readonly property bool daemonOfflineEffective: daemonOffline || !daemonReportedOnline
    readonly property bool textStateActive: !listStateActive && dialogState !== "idle"
    readonly property bool narrowFooter: width <= 560
    readonly property bool badgesSurfaceVisible: dialogState !== "idle"
                                                  && dialogState !== "local_album"
                                                  && dialogState !== "no_tracks"
                                                  && dialogState !== "no_album"
    readonly property bool badgesRowVisible: badgesSurfaceVisible && height > 420

    readonly property string cacheState: root.cacheStatus && root.cacheStatus.state !== undefined
                                             ? String(root.cacheStatus.state) : ""
    readonly property int cacheCompleted: root.cacheStatus && root.cacheStatus.completed_tracks !== undefined
                                              ? Number(root.cacheStatus.completed_tracks) : 0
    readonly property int cacheTotal: root.cacheStatus && root.cacheStatus.total_tracks !== undefined
                                          ? Number(root.cacheStatus.total_tracks) : 0
    readonly property string cacheOrigin: root.cacheStatus && root.cacheStatus.origin !== undefined
                                              ? String(root.cacheStatus.origin) : ""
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
                                         || root.dialogState === "timed_out"
                                         || root.dialogState === "canceled"
    // UI M92: the dedicated footer Debrid download action is offered for every
    // Debrid-eligible v1 torrent (cached, not_cached, unknown, rate_limited and
    // provider_unsupported like Real-Debrid), never for YouTube/Archive/group rows.
    readonly property bool debridFooterVisible: root.listStateActive
                                                 && root.debridEnabled
                                                 && root.debridProvidersAvailable > 0
                                                 && root.canUseDebrid(root.selectedSource())
    readonly property bool openDownloadsVisible: root.albumPinned || root.referenceActive
    readonly property bool whyVisible: root.dialogState === "empty"
                                       || root.dialogState === "timed_out"
                                       || root.dialogState === "error"
                                       || root.dialogState === "offline"

    readonly property bool externalToggleEnabled: !root.loading
                                                  && root.bridgeReady
                                                  && !root.daemonOfflineEffective
                                                  && root.dialogState !== "idle"
                                                  && root.dialogState !== "offline"
                                                  && root.dialogState !== "no_album"
                                                  && root.dialogState !== "no_tracks"
                                                  && root.dialogState !== "local_album"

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
    readonly property bool budgetVisible: (root.listStateActive
                                           || root.dialogState === "empty"
                                           || root.dialogState === "error")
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
    readonly property bool warningsVisible: root.warningsText.length > 0 && root.listStateActive
    readonly property bool providerCountVisible: root.providersReported
                                                 && root.width > 560
                                                 && root.dialogState !== "idle"
    readonly property bool cachedChipVisible: root.cachedResult && root.listStateActive
    readonly property bool expiryVisible: root.listStateActive && root.expiresInMs > 0 && !root.sourcesExpired

    readonly property bool whyHasDetails: root.emptyReason.length > 0
                                          || root.emptyExplanation.length > 0
                                          || root.providersReported
                                          || root.externalMode.length > 0
                                          || root.providerErrorCount > 0
                                          || root.warningCount > 0
                                          || root.budgetLimit > 0
                                          || root.errorCode.length > 0
                                          || root.daemonOfflineEffective

    readonly property string externalModeHint: {
        if (root.daemonOfflineEffective) return qsTr("peerpolisd is offline; external sources are unavailable.")
        if (root.externalMode === "ask") {
            return root.includeExternal
                    ? qsTr("Ask mode: external search is on for this check.")
                    : qsTr("Ask mode: external search is off until you enable it.")
        }
        if (root.externalMode === "auto") return qsTr("Auto mode: external search follows your Playback setting.")
        return qsTr("External search follows your Playback setting (Auto or Ask).")
    }
    readonly property string providerCountText: qsTr("%1 external providers").arg(root.externalProvidersAvailable)
    readonly property string searchPhaseText: {
        if (!root.progressiveActive) return ""
        if (root.searchPhase === "inspect") {
            return qsTr("Inspecting releases… %1 of %2").arg(root.inspectDoneCount).arg(root.inspectTotalCount)
        }
        if (root.searchPhase === "provider" || root.searchPhase === "external_done") {
            return qsTr("Searching %1 addons… %2 of %3 done")
                .arg(root.searchProvidersTotal).arg(root.searchProvidersDone).arg(root.searchProvidersTotal)
        }
        return qsTr("Searching local, group and external sources…")
    }

    readonly property string noTracksText: root.tracklistLoading
                                               ? qsTr("The tracklist is still loading.")
                                               : qsTr("This album has no tracklist to match yet.")

    // UI Milestone 60: the partial/late banner never claims "no sources".
    readonly property string partialBannerText: {
        if (root.dialogState === "idle") return ""
        var seconds = Math.max(1, Math.round(root.deadlineMs / 1000))
        if (root.lateRunning) {
            return qsTr("Partial results — the %1 s budget ended; still listening for late results…").arg(seconds)
        }
        if (root.timedOut && root.sources.length > 0) {
            return qsTr("Search finished with %1 sources.").arg(root.sources.length)
        }
        if (root.partialResult) {
            return qsTr("Partial results — some providers did not answer in time.")
        }
        return ""
    }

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

    readonly property string referenceBannerText: root.referenceMode === "downloading"
                                                      ? qsTr("Download in progress — sources shown for reference.")
                                                      : qsTr("Already offline — sources shown for reference. Remove the offline copy to change the source.")

    readonly property string stateTitle: {
        switch (root.dialogState) {
        case "loading":
            return root.referenceActive ? qsTr("Checking sources for reference…") : qsTr("Checking album sources…")
        case "ready":
            return qsTr("Album sources")
        case "empty":
            return qsTr("No sources found")
        case "timed_out":
            return qsTr("Source search timed out")
        case "error":
            return qsTr("Couldn't check sources")
        case "offline":
            return qsTr("Can't check sources")
        case "no_album":
            return qsTr("Album unavailable")
        case "no_tracks":
            return qsTr("Tracklist unavailable")
        case "local_album":
            return qsTr("Local album")
        case "reference_downloading":
            return qsTr("Sources — download in progress")
        case "reference_pinned":
            return qsTr("Sources — already offline")
        case "canceled":
            return qsTr("Source check canceled")
        default:
            return qsTr("Album sources")
        }
    }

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

    // Debug instrumentation (plan D10): only in debug mode, and never with titles,
    // hashes, magnets, URLs, or client tokens.
    function logStage(stage, extra) {
        if (!root.hasBridge) return
        if (coreBridge.debugMode !== true) return
        if (typeof coreBridge.appendClientLog !== "function") return
        var parts = ["stage=" + String(stage || "")]
        if (extra && typeof extra === "object") {
            for (var key in extra) {
                if (!extra.hasOwnProperty(key)) continue
                parts.push(String(key) + "=" + String(extra[key]))
            }
        }
        coreBridge.appendClientLog("DEBUG", "qml", "AlbumSourcesDialog", parts.join(" "))
    }

    // Keeps the checkbox in sync with policy state without re-entering onToggled.
    function setExternalChecked(value) {
        root.suppressExternalToggle = true
        if (externalCheck) externalCheck.checked = value === true
        root.suppressExternalToggle = false
    }

    function resetForOpen() {
        root.dialogState = "idle"
        root.sources = []
        root.sessionId = ""
        root.selectedSourceId = ""
        root.selectedSourceKey = ""
        root.searchPhase = ""
        root.searchProvidersTotal = 0
        root.searchProvidersDone = 0
        root.searchProvidersFailed = 0
        root.searchProviderStates = []
        root.inspectDoneCount = 0
        root.inspectTotalCount = 0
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
        root.reqInspectId = ""
        root.inspectingSourceId = ""
        root.cacheBusy = false
        root.fillUnmatched = false
        root.downloadScope = "current_album"
        root.listIndex = -1
        root.lastForceRefreshAt = 0
        root.retryAllowed = true
        root.clientToken = ""
        root.firstSourceDownloadItem = null
        root.inspectProgress = null
        root.includeExternal = true
        root.externalExplicit = false
        root.referenceMode = ""
        root.emptyReason = ""
        root.emptyExplanation = ""
        root.externalMode = ""
        root.externalProvidersAvailable = 0
        root.debridEnabled = false
        root.debridProvidersAvailable = 0
        root.debridUpdates = ({})
        root.debridRankedKeys = []
        root.debridFinalApplied = false
        root.orderingSummary = ""
        root.debridProvidersDone = 0
        root.debridProvidersTotal = 0
        root.debridConfirmSource = null
        root.debridConfirmProviderID = ""
        root.debridConfirmProviderName = ""
        root.debridSlots = ({})
        root.debridAutoDownload = false
        root.debridConfirmPrecheckAuto = false
        root.debridSettingsReady = false
        root.debridConfirmError = ""
        root.reqDebridSettingsId = ""
        root.reqDebridSlotsId = ""
        root.providersReported = false
        root.daemonReportedOnline = true
        root.whyExpanded = false
        root.focusPending = false
        root.setExternalChecked(true)
        if (fillCheck) fillCheck.checked = false
    }

    // `options` is optional: AlbumView calls openFor(..., options) from QML while the
    // M20/M22 regression tests call openFor(mbid, title, artist, tracks) from C++.
    // Keep exactly four declared parameters and read the optional fifth from arguments.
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
        root.daemonReportedOnline = true

        var localAlbumRequest = options.localAlbum !== undefined ? options.localAlbum === true : root.localAlbum
        var listLoading = options.tracklistLoading !== undefined ? options.tracklistLoading === true : root.tracklistLoading
        var pinned = options.pinned !== undefined ? options.pinned === true : root.albumPinned
        var downloadActive = options.downloadActive !== undefined ? options.downloadActive === true : root.albumDownloadActive
        if (options.progress !== undefined && options.progress !== null) root.inspectProgress = options.progress

        // §6.1 target state machine: preconditions short-circuit with copy; a valid
        // album with tracks resolves (reference modes resolve cache-first as well).
        var branch = "resolve"
        if (!root.hasBridge || !root.bridgeReady) {
            branch = "offline"
        } else if (root.albumMbid.length === 0) {
            branch = "no_album"
        } else if (localAlbumRequest || root.isLocalId(root.albumMbid)) {
            branch = "local_album"
        } else if (listLoading || !root.tracks || root.tracks.length === 0) {
            branch = "no_tracks"
        } else if (downloadActive) {
            branch = "reference_downloading"
            root.referenceMode = "downloading"
        } else if (pinned) {
            branch = "reference_pinned"
            root.referenceMode = "pinned"
        }

        root.logStage("openFor", {
            mbid_present: root.albumMbid.length > 0 ? "true" : "false",
            track_count: root.tracks ? root.tracks.length : 0,
            branch: branch
        })

        if (branch === "offline") {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (branch === "no_album") {
            root.dialogState = "no_album"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (branch === "local_album") {
            root.dialogState = "local_album"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (branch === "no_tracks") {
            // No request without a tracklist; tracksUpdated() re-evaluates later.
            root.dialogState = "no_tracks"
            root.open()
            Qt.callLater(root.focusInitialTarget)
            return
        }

        root.dialogState = "loading"
        root.open()
        Qt.callLater(root.focusInitialTarget)
        root.resolve(false)
    }

    // Defensive re-evaluation (plan D2): the caller may open before the tracklist
    // snapshot arrives; when tracks become available resolve exactly once.
    function tracksUpdated(trackList) {
        if (!root.opened) return
        if (root.dialogState !== "no_tracks") return
        root.tracks = trackList || []
        root.logStage("tracksUpdated", { track_count: root.tracks ? root.tracks.length : 0 })
        if (root.albumMbid.length === 0) {
            root.dialogState = "no_album"
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (root.localAlbum || root.isLocalId(root.albumMbid)) {
            root.dialogState = "local_album"
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (!root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            Qt.callLater(root.focusInitialTarget)
            return
        }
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
            album_title: root.albumTitle,
            artist_name: root.artistName,
            client_token: token
        })
    }

    function cancelInflight() {
        if (root.reqResolveId.length === 0) return
        root.cancelToken()
    }

    function resolve(force) {
        if (!root.hasBridge || !root.bridgeReady) {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (!root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.cancelToken()
        // UI M60: a manual refresh recomputes without discarding visible rows.
        var keepRows = force === true && root.sources.length > 0
        if (keepRows) {
            root.previousSnapshot = {
                sources: root.sources.slice(0),
                sessionId: root.sessionId,
                selectedSourceKey: root.selectedSourceKey
            }
        } else {
            root.previousSnapshot = null
        }
        root.refreshing = keepRows
        root.tokenSeq += 1
        root.clientToken = String(root.albumMbid.length > 0 ? root.albumMbid : "album") + ":" + root.tokenSeq
        root.openGeneration += 1
        root.dialogState = "loading"
        if (!keepRows) {
            root.sources = []
            root.sessionId = ""
            root.selectedSourceId = ""
        }
        root.expiresInMs = 0
        root.errorText = ""
        root.errorCode = ""
        root.statusText = ""
        root.resolveWarnings = []
        root.providerErrors = []
        root.queryBudget = ({})
        root.cachedResult = false
        root.sourcesExpired = false
        root.emptyReason = ""
        root.emptyExplanation = ""
        root.externalMode = ""
        root.externalProvidersAvailable = 0
        root.debridUpdates = ({})
        root.debridRankedKeys = []
        root.debridFinalApplied = false
        root.orderingSummary = ""
        root.debridProvidersDone = 0
        root.debridProvidersTotal = 0
        root.debridConfirmSource = null
        root.debridConfirmError = ""
        root.debridAutoDownload = false
        root.debridConfirmPrecheckAuto = false
        root.debridSettingsReady = false
        root.reqDebridSettingsId = ""
        root.reqDebridSlotsId = ""
        root.reqInspectId = ""
        root.inspectingSourceId = ""
        root.providersReported = false
        root.daemonReportedOnline = true
        root.resolveElapsedMs = 0
        root.resolveStartedAt = Date.now()
        root.firstSourceDownloadItem = null
        root.listIndex = -1
        root.whyExpanded = false
        root.retryAllowed = true
        root.timedOut = false
        root.partialResult = false
        root.deadlineMs = 0
        root.lateWindowMs = 0
        root.lateRunning = false
        root.lateDone = false
        root.providersPending = []
        root.providersAnswered = 0
        root.inspectDoneReported = 0
        root.inspectTotalReported = 0
        root.debridBudgetMs = 6000
        if (force === true) root.lastForceRefreshAt = Date.now()
        root.reqResolveGeneration = root.openGeneration

        var params = {
            album_mbid: root.albumMbid,
            album_title: root.albumTitle,
            artist_name: root.artistName,
            artist_mbid: root.artistMbid,
            album_track_count: root.tracks ? root.tracks.length : 0,
            client_token: root.clientToken,
            force_refresh: force === true,
            tracks: root.tracks ? root.tracks : []
        }
        // Ask mode is explicit (plan D4): the first resolve omits include_external
        // so Go applies the configured Auto/Ask policy; only a user toggle sends it.
        if (root.externalExplicit) params.include_external = root.includeExternal

        root.reqResolveId = coreBridge.callAsyncParams("album.sources.resolve", params)
        root.logStage("resolve", {
            request_id: root.reqResolveId,
            generation: root.reqResolveGeneration,
            force_refresh: force === true ? "true" : "false",
            external_explicit: root.externalExplicit ? "true" : "false",
            reference: root.referenceMode.length > 0 ? root.referenceMode : "none"
        })
        Qt.callLater(root.focusInitialTarget)
    }

    function retryCooldownMs() {
        return root.emptyReason === "query_budget_exhausted" ? 30000 : 3000
    }

    function retry() {
        if (root.loading || !root.opened) return
        if (Date.now() - root.lastForceRefreshAt < root.retryCooldownMs()) return
        if (!root.hasBridge || !root.bridgeReady) {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (!root.tracks || root.tracks.length === 0) {
            root.dialogState = "no_tracks"
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.logStage("retry", { cooldown_ms: root.retryCooldownMs() })
        root.resolve(true)
    }

    function refresh() {
        if (root.loading || !root.opened) return
        if (Date.now() - root.lastForceRefreshAt < 3000) return
        root.logStage("refresh", { dialog_state: root.dialogState })
        root.resolve(true)
    }

    function applyProgress(payload) {
        if (!payload || !root.opened) return
        if (String(payload.client_token || "") !== root.clientToken) return
        if (root.reqResolveGeneration !== root.openGeneration) return
        var phase = String(payload.phase || "")
        if (phase === "debrid") {
            root.applyDebridEvent(payload)
            return
        }
        if (phase === "late" || phase === "late_done") {
            root.applyLateEvent(payload)
            return
        }
        if (payload.deadline_ms !== undefined) root.deadlineMs = Number(payload.deadline_ms)
        if (payload.late_window_ms !== undefined) root.lateWindowMs = Number(payload.late_window_ms)
        if (payload.providers_pending !== undefined) root.providersPending = payload.providers_pending
        if (phase === "timeout") {
            root.timedOut = true
            root.partialResult = true
            if (root.lateWindowMs > 0) root.lateRunning = true
        }
        if (phase.length > 0) root.searchPhase = phase
        root.searchProvidersTotal = Number(payload.providers_total || 0)
        root.searchProvidersDone = Math.max(root.searchProvidersDone, Number(payload.providers_done || 0))
        root.searchProvidersFailed = Math.max(root.searchProvidersFailed, Number(payload.providers_failed || 0))
        root.inspectDoneCount = Number(payload.inspect_done || 0)
        root.inspectTotalCount = Number(payload.inspect_total || 0)

        var provider = payload.provider
        if (provider && provider.id) {
            var states = root.searchProviderStates.slice(0)
            var replaced = false
            for (var s = 0; s < states.length; ++s) {
                if (String(states[s].id || "") === String(provider.id)) {
                    states[s] = provider
                    replaced = true
                    break
                }
            }
            if (!replaced) states.push(provider)
            root.searchProviderStates = states
        }

        var rows = payload.sources && payload.sources.length !== undefined ? payload.sources : []
        var next = root.sources.slice(0)
        for (var i = 0; i < rows.length; ++i) {
            var row = rows[i]
            if (!row) continue
            var key = String(row.source_key || "")
            if (key.length === 0) continue
            var found = -1
            for (var j = 0; j < next.length; ++j) {
                if (String(next[j].source_key || "") === key) {
                    found = j
                    break
                }
            }
            if (found >= 0) next[found] = row
            else next.push(row)
        }
        root.sources = next
        root.providersReported = true
        root.logStage("progress", { phase: phase, source_count: next.length })
    }

    // UI Milestone 60: late provider rows are appended while the dialog is
    // open. They carry a session source_id, so they are immediately selectable.
    function applyLateEvent(payload) {
        if (payload.deadline_ms !== undefined) root.deadlineMs = Number(payload.deadline_ms)
        if (payload.late_window_ms !== undefined) root.lateWindowMs = Number(payload.late_window_ms)
        if (payload.providers_pending !== undefined) root.providersPending = payload.providers_pending
        if (String(payload.phase || "") === "late_done") {
            root.lateRunning = false
            root.lateDone = true
            root.partialResult = true
            root.logStage("late_done", { source_count: root.sources.length })
            return
        }
        var rows = payload.sources && payload.sources.length !== undefined ? payload.sources : []
        var next = root.sources.slice(0)
        for (var i = 0; i < rows.length; ++i) {
            var row = rows[i]
            if (!row) continue
            var key = String(row.source_key || "")
            if (key.length === 0) continue
            var found = -1
            for (var j = 0; j < next.length; ++j) {
                if (String(next[j].source_key || "") === key) {
                    found = j
                    break
                }
            }
            if (found >= 0) next[found] = row
            else next.push(row)
        }
        root.sources = next
        root.partialResult = true
        root.timedOut = true
        root.lateRunning = true
        if ((root.dialogState === "timed_out" || root.dialogState === "empty") && next.length > 0) {
            root.dialogState = "ready"
            root.emptyReason = ""
            root.emptyExplanation = ""
            for (var k = 0; k < next.length; ++k) {
                var id = String(next[k].source_id || "")
                if (id.length > 0) {
                    root.selectedSourceId = id
                    root.selectedSourceKey = String(next[k].source_key || "")
                    break
                }
            }
            Qt.callLater(root.focusInitialTarget)
        }
        root.logStage("late", { source_count: next.length })
    }

    // UI M33: buffer debrid rows until the final response is applied, then merge by
    // source_key. A late event after the final merges immediately.
    function applyDebridEvent(payload) {
        root.debridProvidersTotal = Math.max(root.debridProvidersTotal, Number(payload.debrid_providers_total || 0))
        root.debridProvidersDone = Math.max(root.debridProvidersDone, Number(payload.debrid_providers_done || 0))
        var rows = payload.sources && payload.sources.length !== undefined ? payload.sources : []
        if (rows.length > 0) {
            var updates = {}
            for (var k in root.debridUpdates) updates[k] = root.debridUpdates[k]
            for (var i = 0; i < rows.length; ++i) {
                var row = rows[i]
                if (!row) continue
                var key = String(row.source_key || "")
                if (key.length === 0) continue
                updates[key] = row
            }
            root.debridUpdates = updates
        }
        if (payload.ranked_keys && payload.ranked_keys.length !== undefined) {
            root.debridRankedKeys = payload.ranked_keys
        }
        if (root.debridFinalApplied) root.mergeDebridUpdates()
        root.logStage("debrid", {
            rows: rows.length,
            done: payload.debrid_done === true ? "true" : "false",
            providers: root.debridProvidersDone + "/" + root.debridProvidersTotal
        })
    }

    function mergeDebridUpdates() {
        var updates = root.debridUpdates || ({})
        var keys = Object.keys(updates)
        var ranked = root.debridRankedKeys && root.debridRankedKeys.length !== undefined
            ? root.debridRankedKeys : []
        if (keys.length === 0 && ranked.length === 0) return
        var next = root.sources.slice(0)
        var changed = false
        var appliedKeys = ({})
        for (var i = 0; i < next.length; ++i) {
            var key = String(next[i].source_key || "")
            if (key.length === 0 || !updates[key]) continue
            next[i] = updates[key]
            appliedKeys[key] = true
            changed = true
        }
        for (var kIdx = 0; kIdx < keys.length; ++kIdx) {
            var addKey = keys[kIdx]
            if (appliedKeys[addKey] || !updates[addKey]) continue
            next.push(updates[addKey])
            changed = true
        }
        if (ranked.length > 0) {
            var byKey = ({})
            for (var r = 0; r < next.length; ++r) {
                var rKey = String(next[r].source_key || "")
                if (rKey.length > 0) byKey[rKey] = next[r]
            }
            var reordered = []
            var used = ({})
            for (var p = 0; p < ranked.length; ++p) {
                var rk = String(ranked[p] || "")
                if (rk.length === 0 || !byKey[rk] || used[rk]) continue
                reordered.push(byKey[rk])
                used[rk] = true
            }
            for (var t = 0; t < next.length; ++t) {
                var tk = String(next[t].source_key || "")
                if (tk.length > 0 && used[tk]) continue
                reordered.push(next[t])
            }
            for (var u = 0; u < reordered.length; ++u) {
                var copy = ({})
                for (var prop in reordered[u]) copy[prop] = reordered[u][prop]
                copy.rank = u + 1
                reordered[u] = copy
            }
            next = reordered
            changed = true
        }
        root.debridUpdates = ({})
        root.debridRankedKeys = []
        if (changed) {
            root.sources = next
            if (root.selectedSourceKey.length > 0) {
                for (var s = 0; s < next.length; ++s) {
                    if (String(next[s].source_key || "") === root.selectedSourceKey) {
                        var sid = String(next[s].source_id || "")
                        if (sid.length > 0) root.selectedSourceId = sid
                        break
                    }
                }
            }
        }
    }

    function hasCheckingRows() {
        for (var i = 0; i < root.sources.length; ++i) {
            if (String(root.sources[i].debrid_status || "") === "checking") return true
        }
        return false
    }

    function debridWatchdogFired() {
        var next = root.sources.slice(0)
        var changed = false
        for (var i = 0; i < next.length; ++i) {
            if (String(next[i].debrid_status || "") !== "checking") continue
            var row = {}
            for (var k in next[i]) row[k] = next[i][k]
            row.debrid_status = "unknown"
            row.debrid_check_reason = "no_answer"
            next[i] = row
            changed = true
        }
        if (changed) {
            root.sources = next
            root.logStage("debrid_timeout", {})
        }
    }

    function applyResolveResult(data) {
        var payload = data && typeof data === "object" ? data : ({})
        root.updatingFromResponse = true
        root.sessionId = payload.session_id ? String(payload.session_id) : ""
        root.expiresInMs = payload.expires_in_ms !== undefined ? Number(payload.expires_in_ms) : 0
        root.cachedResult = payload.cached === true
        root.queryBudget = payload.query_budget && typeof payload.query_budget === "object" ? payload.query_budget : ({})
        root.resolveWarnings = payload.warnings && payload.warnings.length !== undefined ? payload.warnings : []
        root.providerErrors = payload.provider_errors && payload.provider_errors.length !== undefined ? payload.provider_errors : []
        root.emptyReason = payload.empty_reason ? String(payload.empty_reason) : ""
        root.emptyExplanation = payload.empty_explanation ? String(payload.empty_explanation) : ""
        root.externalMode = payload.external_mode ? String(payload.external_mode) : ""
        root.orderingSummary = payload.ordering_summary ? String(payload.ordering_summary) : ""
        root.debridEnabled = payload.debrid_enabled === true
        root.timedOut = payload.timed_out === true
        root.partialResult = payload.partial === true
        root.deadlineMs = payload.deadline_ms !== undefined ? Number(payload.deadline_ms) : root.deadlineMs
        root.lateWindowMs = payload.late_window_ms !== undefined ? Number(payload.late_window_ms) : 0
        root.providersAnswered = payload.providers_answered !== undefined ? Number(payload.providers_answered) : root.providersAnswered
        root.providersPending = payload.providers_pending !== undefined ? payload.providers_pending : []
        root.inspectDoneReported = payload.inspect_done !== undefined ? Number(payload.inspect_done) : root.inspectDoneReported
        root.inspectTotalReported = payload.inspect_total !== undefined ? Number(payload.inspect_total) : root.inspectTotalReported
        root.refreshing = false
        if (payload.debrid_providers_available !== undefined) {
            root.debridProvidersAvailable = Number(payload.debrid_providers_available)
        }
        if (payload.debrid_check && payload.debrid_check.scheduled === true) {
            root.debridProvidersTotal = Number(payload.debrid_check.providers || 0)
            if (payload.debrid_check.budget_ms !== undefined) {
                root.debridBudgetMs = Math.max(2000, Number(payload.debrid_check.budget_ms))
            }
        }
        if (payload.external_providers_available !== undefined) {
            root.externalProvidersAvailable = Number(payload.external_providers_available)
            root.providersReported = true
        }
        if (payload.daemon_connected !== undefined) {
            root.daemonReportedOnline = payload.daemon_connected === true
        }
        if (payload.external_included !== undefined) {
            root.includeExternal = payload.external_included === true
            root.setExternalChecked(root.includeExternal)
        }
        root.updatingFromResponse = false

        var state = payload.state ? String(payload.state) : ""
        var list = payload.sources && payload.sources.length !== undefined ? payload.sources : []
        var complete = payload.complete !== false
        root.debridFinalApplied = true

        if (!complete) {
            // A timed-out resolve may omit rows that already streamed; keep the
            // union keyed by source_key so no visible row disappears.
            var merged = list.slice(0)
            var seen = ({})
            for (var m = 0; m < merged.length; ++m) {
                seen[String(merged[m].source_key || "")] = true
            }
            for (var p = 0; p < root.sources.length; ++p) {
                var existing = root.sources[p]
                var existingKey = String(existing.source_key || "")
                if (existingKey.length === 0 || seen[existingKey]) continue
                merged.push(existing)
            }
            list = merged
        }
        root.searchPhase = "done"

        root.logStage("reply", {
            state: state.length > 0 ? state : "absent",
            source_count: list.length,
            empty_reason: root.emptyReason.length > 0 ? root.emptyReason : "none",
            cached: root.cachedResult ? "true" : "false",
            generation: root.reqResolveGeneration
        })

        if (state === "canceled") {
            root.debridUpdates = ({})
            root.dialogState = root.opened ? "canceled" : "idle"
            root.errorText = root.opened ? qsTr("The request was canceled.") : ""
            root.logStage("final", { dialog_state: root.dialogState })
            Qt.callLater(root.focusInitialTarget)
            return
        }

        // Contract checks: state is authoritative for ready/partial/empty, but an
        // empty reply that still carries sources (or a ready reply without any)
        // is a violation rendered as an explicit error, never a blank panel.
        if (complete && state === "empty" && list.length > 0) {
            root.debridUpdates = ({})
            root.sources = []
            root.sessionId = ""
            root.selectedSourceId = ""
            root.dialogState = "error"
            root.errorCode = "contract_violation"
            root.errorText = qsTr("The source response was inconsistent. Try again.")
            root.logStage("contract_violation", { state: state, source_count: list.length })
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (state === "error" && list.length === 0) {
            root.debridUpdates = ({})
            root.sources = []
            root.sessionId = ""
            root.selectedSourceId = ""
            root.dialogState = "error"
            root.errorCode = "album_sources_failed"
            root.errorText = root.errorCopy("album_sources_failed", payload.error)
            Qt.callLater(root.focusInitialTarget)
            return
        }
        if (list.length === 0) {
            if (state === "timed_out" || root.timedOut) {
                root.debridUpdates = ({})
                root.sources = []
                root.selectedSourceId = ""
                root.dialogState = "timed_out"
                root.partialResult = true
                root.timedOut = true
                root.lateRunning = root.lateWindowMs > 0
                root.lateDone = root.lateWindowMs <= 0
                if (root.emptyReason.length === 0) root.emptyReason = "search_timeout"
                root.retryAllowed = true
                root.focusPending = true
                root.logStage("final", { dialog_state: root.dialogState })
                Qt.callLater(root.focusInitialTarget)
                return
            }
            root.debridUpdates = ({})
            root.sources = []
            root.sessionId = ""
            root.selectedSourceId = ""
            root.dialogState = "empty"
            root.retryAllowed = true
            root.focusPending = true
            root.logStage("final", { dialog_state: root.dialogState })
            Qt.callLater(root.focusInitialTarget)
            return
        }

        root.sources = list
        root.mergeDebridUpdates()
        root.lateRunning = root.timedOut && root.lateWindowMs > 0
        root.lateDone = root.timedOut && root.lateWindowMs <= 0
        if (root.referenceMode === "downloading") root.dialogState = "reference_downloading"
        else if (root.referenceMode === "pinned") root.dialogState = "reference_pinned"
        else root.dialogState = "ready"
        var preferredKey = root.selectedSourceKey
        var selectedByKey = ""
        var firstDownloadable = ""
        var firstAny = ""
        for (var i = 0; i < list.length; ++i) {
            var sourceId = String(list[i].source_id || "")
            var sourceKey = String(list[i].source_key || "")
            if (sourceId.length === 0) continue
            if (firstAny.length === 0) firstAny = sourceId
            if (selectedByKey.length === 0 && preferredKey.length > 0 && sourceKey === preferredKey) {
                selectedByKey = sourceId
            }
            if (list[i].downloadable !== false && firstDownloadable.length === 0) firstDownloadable = sourceId
        }
        root.selectedSourceId = selectedByKey.length > 0 ? selectedByKey
            : (firstDownloadable.length > 0 ? firstDownloadable : firstAny)
        root.selectedSourceKey = ""
        for (var k = 0; k < list.length; ++k) {
            if (String(list[k].source_id || "") === root.selectedSourceId) {
                root.selectedSourceKey = String(list[k].source_key || "")
                break
            }
        }
        root.listIndex = 0
        root.retryAllowed = true
        root.focusPending = true
        root.logStage("final", { dialog_state: root.dialogState, source_count: list.length })
        Qt.callLater(root.focusInitialTarget)
    }

    function applyResolveError(error, code) {
        var normalized = String(code || "")
        root.refreshing = false
        // UI M60: a failed refresh restores the rows the user was looking at.
        if (root.previousSnapshot && root.previousSnapshot.sources
                && root.previousSnapshot.sources.length > 0) {
            root.sources = root.previousSnapshot.sources
            root.sessionId = root.previousSnapshot.sessionId
            root.selectedSourceKey = root.previousSnapshot.selectedSourceKey
            root.resolveWarnings = [qsTr("Refresh failed; showing the previous sources.")]
            root.dialogState = "ready"
            root.errorCode = ""
            root.errorText = ""
            root.logStage("refresh_failed", { error_code: normalized })
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.errorCode = normalized
        root.retryAllowed = normalized !== "not_initialized"
        if (normalized === "core is not started") {
            root.dialogState = "offline"
            root.errorText = qsTr("The music core is not connected. Reconnect and try again.")
            root.logStage("final", { dialog_state: root.dialogState, error_code: normalized })
            Qt.callLater(root.focusInitialTarget)
            return
        }
        root.dialogState = "error"
        root.errorText = root.errorCopy(normalized, error)
        root.logStage("final", { dialog_state: root.dialogState, error_code: normalized })
        Qt.callLater(root.focusInitialTarget)
    }

    function focusInitialTarget() {
        if (!root.opened) return
        // Plan §6.2 invariant 8: first row's Download in list states, Close otherwise.
        // Reference lists are read-only, so their Download button cannot take focus.
        if (root.listStateActive && !root.referenceActive
                && root.firstSourceDownloadItem && root.firstSourceDownloadItem.enabled) {
            root.focusPending = false
            root.firstSourceDownloadItem.forceActiveFocus()
            // The Popup's own focus handling may run after the first delegate
            // completion; re-assert once on the next event-loop turn so the
            // documented initial focus (first row's Download) wins.
            Qt.callLater(root.reapplyListFocus)
            return
        }
        if (root.closeButtonItem) {
            root.focusPending = false
            root.closeButtonItem.forceActiveFocus()
        }
    }

    function reapplyListFocus() {
        if (!root.opened || !root.listStateActive || root.referenceActive) return
        if (root.firstSourceDownloadItem && root.firstSourceDownloadItem.enabled)
            root.firstSourceDownloadItem.forceActiveFocus()
    }

    function emptyPrimaryCopy() {
        switch (root.emptyReason) {
        case "search_timeout":
            return qsTr("The source search timed out before any provider answered.")
        case "daemon_offline":
            return qsTr("peerpolisd is offline, so local and group sources couldn't be checked.")
        case "external_disabled_ask":
            return qsTr("No local or group release matched. External search is set to Ask.")
        case "no_external_providers":
            return qsTr("No enabled external providers are configured.")
        case "all_providers_failed":
            return qsTr("External providers were queried but all failed.")
        case "query_budget_exhausted":
            return root.budgetLimit > 0
                    ? qsTr("Provider budget reached (%1/%2). Try again later.").arg(root.budgetUsed).arg(root.budgetLimit)
                    : qsTr("Provider budget reached. Try again later.")
        case "external_not_requested":
            return qsTr("External search is off. Enable it to look for public releases.")
        case "no_sources_found":
            return qsTr("No release matched this album in the checked sources.")
        default:
            return qsTr("No release covers this album yet.")
        }
    }

    function emptyReasonDetail() {
        if (root.emptyExplanation.length > 0) return root.emptyExplanation
        return root.emptyPrimaryCopy()
    }

    function warningsDetailText() {
        if (!root.resolveWarnings || root.resolveWarnings.length === 0) return ""
        var parts = []
        for (var i = 0; i < root.resolveWarnings.length && parts.length < 4; ++i) {
            var line = root.resolveWarnings[i] ? String(root.resolveWarnings[i]) : ""
            if (line.length > 0) parts.push(line)
        }
        return parts.join(" · ")
    }

    function providerErrorDetail(entry) {
        if (!entry) return qsTr("Provider unavailable.")
        var name = entry.provider_name ? String(entry.provider_name) : ""
        var detail = entry.error ? String(entry.error) : ""
        if (name.length > 0 && detail.length > 0) return name + ": " + detail
        if (name.length > 0) return name
        return detail.length > 0 ? detail : qsTr("Provider unavailable.")
    }

    function downloadBlockedReason(source) {
        if (root.referenceMode === "downloading") {
            return qsTr("Read-only: a download is in progress. Manage it in Downloads.")
        }
        if (root.refreshing) return qsTr("Refreshing sources…")
        if (root.referenceMode === "pinned") {
            return qsTr("Read-only: this album is already offline. Remove the offline copy to change the source.")
        }
        if (root.progressiveActive) return qsTr("Available when the source search finishes.")
        if (root.sourcesExpired) return qsTr("Sources expired. Refresh before downloading.")
        if (source && source.downloadable === false) {
            var reason = source.download_disabled_reason ? String(source.download_disabled_reason) : ""
            if (reason.length > 0) return reason
            if (source.single_file_image === true) {
                return qsTr("Single-file album image (CUE/FLAC); individual tracks are not split.")
            }
            switch (String(source.inspect_state || "")) {
            case "pending":
                return qsTr("Available when the source search finishes.")
            case "uninspected":
                return qsTr("File list not inspected yet. Click Inspect Files to check tracks.")
            case "failed":
                return qsTr("Could not read torrent file list (no peers responded). Retry Inspect Files.")
            }
            if (String(source.inspect_state || "") === "inspected"
                    && source.coverage
                    && Number(source.coverage.matched_tracks || 0) === 0) {
                return qsTr("No audio files in this release matched the album tracklist.")
            }
            if (String(source.debrid_status || "") === "not_cached"
                    && Number(source.seeders || 0) <= 0) {
                return qsTr("Not cached on Debrid and has 0 torrent seeders. Cache on Debrid to download.")
            }
            return qsTr("This release cannot be downloaded.")
        }
        return ""
    }

    function canInspectSource(source) {
        if (!source) return false
        var state = String(source.inspect_state || "")
        return state === "uninspected" || state === "failed"
    }

    function inspectButtonText(source) {
        if (!source) return qsTr("Inspect Files")
        return String(source.inspect_state || "") === "failed"
                ? qsTr("Retry Inspect")
                : qsTr("Inspect Files")
    }

    function inspectButtonName(source) {
        return String(source && source.inspect_state || "") === "failed"
                ? qsTr("Retry inspecting this release's files")
                : qsTr("Inspect the files in this release")
    }

    function sourceCoverageReliable(source) {
        if (!source) return false
        if (source.single_file_image === true) return false
        var state = String(source.inspect_state || "")
        return state !== "pending" && state !== "uninspected" && state !== "failed"
    }

    function replaceSourceRow(updated) {
        if (!updated) return false
        var updatedId = String(updated.source_id || "")
        var updatedKey = String(updated.source_key || "")
        var next = root.sources.slice(0)
        for (var i = 0; i < next.length; ++i) {
            var rowId = String(next[i].source_id || "")
            var rowKey = String(next[i].source_key || "")
            if ((updatedId.length > 0 && rowId === updatedId)
                    || (updatedKey.length > 0 && rowKey === updatedKey)) {
                var merged = {}
                for (var k in updated) merged[k] = updated[k]
                merged.rank = Number(next[i].rank || updated.rank || (i + 1))
                next[i] = merged
                root.sources = next
                if (root.selectedSourceKey.length === 0 && updatedKey.length > 0) {
                    root.selectedSourceKey = updatedKey
                }
                if (root.selectedSourceId.length === 0 && updatedId.length > 0) {
                    root.selectedSourceId = updatedId
                }
                return true
            }
        }
        return false
    }

    function inspectSource(source) {
        if (!source || root.inspectBusy) return
        if (root.referenceActive) return
        if (root.sourcesExpired) {
            root.statusText = qsTr("Sources expired. Refresh before inspecting.")
            return
        }
        if (root.dialogState !== "ready") return
        if (!root.hasBridge || !root.bridgeReady) {
            root.statusText = qsTr("The music core is not connected. Reconnect and try again.")
            return
        }
        var sourceId = String(source.source_id || "")
        if (sourceId.length === 0 || root.sessionId.length === 0) {
            root.statusText = qsTr("Sources expired. Refresh before inspecting.")
            return
        }
        root.selectSource(sourceId)
        root.inspectingSourceId = sourceId
        root.statusText = qsTr("Inspecting files…")
        root.reqInspectId = coreBridge.callAsyncParams("album.sources.inspect", {
            session_id: root.sessionId,
            source_id: sourceId
        })
        root.logStage("inspect", { source_id: sourceId })
    }

    // UI M33: the Debrid line is a pure function of the row state. The legacy static
    // label no longer exists; an unknown or legacy state renders as unknown.
    function isDebridCandidate(source) {
        if (!source) return false
        if (Number(source.tier || 0) < 4) return false
        var deliv = String(source.delivery || "")
        if (deliv === "archive" || deliv === "youtube_music") return false
        if (String(source.archive_identifier || "").length > 0) return false
        if (String(source.youtube_album_id || source.youtube_video_id || "").length > 0) return false
        return true
    }

    function debridAgeText(ts) {
        var value = Number(ts || 0)
        if (value <= 0) return ""
        var secs = Math.max(0, Math.floor((Date.now() - value) / 1000))
        if (secs < 60) return qsTr("just now")
        var mins = Math.floor(secs / 60)
        if (mins < 60) return qsTr("%1m ago").arg(mins)
        var hours = Math.floor(mins / 60)
        return qsTr("%1h ago").arg(hours)
    }

    function debridState(source) {
        var none = { kind: "none", text: "", detail: "", cached: false }
        if (!root.isDebridCandidate(source)) return none
        var cloud = String(source.debrid_cloud_status || "")
        var provider = String(source.debrid_provider_name || "")
        var status = String(source.debrid_status || "")
        var pct = Number(source.debrid_cloud_progress_pct || 0)
        if (cloud === "ready") {
            return {
                kind: "cached_cloud",
                text: qsTr("Debrid: cached in cloud"),
                detail: qsTr("The cloud job finished; this release can be downloaded through Debrid."),
                cached: true
            }
        }
        if (cloud === "downloading" || cloud === "queued") {
            return {
                kind: "caching",
                text: pct > 0 ? qsTr("Debrid: caching %1%").arg(pct) : qsTr("Debrid: caching"),
                detail: qsTr("The provider is caching this release. Download unlocks when it finishes."),
                cached: false
            }
        }
        var age = root.debridAgeText(source.debrid_checked_at_unix_ms)
        var providerLabel = provider.length > 0 ? provider : qsTr("your provider")
        switch (status) {
        case "cached":
            var cachedDetail = String(source.debrid_state_source || "") === "mapping"
                ? qsTr("Cached on %1 by an earlier download. Last confirmed %2.").arg(providerLabel).arg(age.length > 0 ? age : qsTr("recently"))
                : qsTr("Cached on %1. Checked %2.").arg(providerLabel).arg(age.length > 0 ? age : qsTr("just now"))
            return {
                kind: "cached",
                text: provider.length > 0 ? qsTr("Debrid: cached · %1").arg(provider) : qsTr("Debrid: cached"),
                detail: cachedDetail,
                cached: true
            }
        case "not_cached":
            return {
                kind: "not_cached",
                text: qsTr("Debrid: not cached"),
                detail: qsTr("Checked %1: none of your Debrid providers has this release cached. Cache it to download through Debrid.")
                    .arg(age.length > 0 ? age : qsTr("just now")),
                cached: false
            }
        case "checking":
            return {
                kind: "checking",
                text: qsTr("Debrid: checking"),
                detail: qsTr("Checking whether your Debrid provider has this release cached."),
                cached: false
            }
        case "rate_limited":
            return {
                kind: "rate_limited",
                text: qsTr("Debrid: rate limited"),
                detail: qsTr("The provider asked us to slow down. Try again in a moment."),
                cached: false
            }
        case "unavailable":
            var reason = String(source.debrid_check_reason || "")
            if (reason === "provider_unsupported") {
                // Truthful copy (UI M92): Real-Debrid's disabled instant check
                // does not make the release unusable — the download still works.
                return {
                    kind: "provider_unsupported",
                    text: qsTr("Debrid: ready (no instant check)"),
                    detail: qsTr("Your provider does not report instant cache status, but you can still download via Debrid."),
                    cached: false
                }
            }
            var unavailableDetail = qsTr("This release cannot be checked with Debrid.")
            if (reason === "no_provider") unavailableDetail = qsTr("Add a Debrid provider in Settings to check this release.")
            else if (reason === "disabled") unavailableDetail = qsTr("Debrid is disabled in Settings.")
            else if (reason === "v2_only") unavailableDetail = qsTr("This release only has a v2 info hash; Debrid cannot check it.")
            else if (reason === "no_v1_hash") unavailableDetail = qsTr("This release has no Debrid-checkable info hash.")
            return {
                kind: "unavailable",
                text: qsTr("Debrid: unavailable"),
                detail: unavailableDetail,
                cached: false
            }
        default:
            return {
                kind: "unknown",
                text: qsTr("Debrid: unknown"),
                detail: qsTr("A provider did not answer in time. You can still download from the swarm, or refresh to check again."),
                cached: false
            }
        }
    }

    function debridSummary(source) {
        return root.debridState(source).text
    }

    function debridIsCached(source) {
        return root.debridState(source).cached
    }

    function debridDetailText(source) {
        return root.debridState(source).detail
    }

    function canToggleExternal() {
        return root.externalToggleEnabled
    }

    function setExternalOptIn(enabled) {
        if (!root.externalToggleEnabled) return
        root.externalExplicit = true
        root.includeExternal = enabled === true
        root.setExternalChecked(root.includeExternal)
        root.logStage("external_toggle", { include_external: root.includeExternal ? "true" : "false" })
        if (root.loading || !root.tracks || root.tracks.length === 0) return
        root.resolve(false)
    }

    function toggleWhy() {
        root.whyExpanded = !root.whyExpanded
    }

    // ---- M20 API (unchanged semantics; reference modes are read-only) -------
    function selectSource(sourceId) {
        root.selectedSourceId = String(sourceId || "")
        for (var i = 0; i < root.sources.length; ++i) {
            if (String(root.sources[i].source_id || "") === root.selectedSourceId) {
                root.selectedSourceKey = String(root.sources[i].source_key || "")
                return
            }
        }
    }

    function selectSourceByKey(sourceKey) {
        var key = String(sourceKey || "")
        for (var i = 0; i < root.sources.length; ++i) {
            if (String(root.sources[i].source_key || "") === key) {
                root.selectedSourceKey = key
                root.selectedSourceId = String(root.sources[i].source_id || "")
                return
            }
        }
    }

    function canDownload(source) {
        if (!source) return false
        if (root.referenceActive) return false
        if (root.dialogState !== "ready") return false
        if (root.sourcesExpired) return false
        var cloud = String(source.debrid_cloud_status || "")
        if (cloud === "queued" || cloud === "downloading") return false
        if (source.downloadable === false) return false
        return root.selectedSourceId.length > 0
    }

    // UI M92: the row is Debrid-downloadable when it is a v1 external torrent
    // (40-char info hash). This stays true across cached, not_cached, unknown,
    // rate_limited and provider_unsupported — Real-Debrid can always receive
    // the magnet and cache it.
    function canUseDebrid(source) {
        if (!root.listStateActive) return false
        if (!root.isDebridCandidate(source)) return false
        // UI M92.1: a single-file FLAC+CUE album image cannot be split into
        // per-track files, so it is never offered the Debrid path.
        if (source.single_file_image === true) return false
        return String(source.info_hash || "").length === 40
    }

    function downloadSelected() {
        // Historical callers (row button, tests) keep auto routing.
        root.downloadSelectedWithMode("")
    }

    // UI M92: the footer primary action names its delivery explicitly when a
    // seeded torrent also offers the Debrid path, so the two adjacent buttons
    // are never ambiguous.
    function primaryDeliveryMode() {
        var source = root.selectedSource()
        if (source && root.debridFooterVisible && Number(source.seeders || 0) > 0) return "torrent"
        return "auto"
    }

    function downloadSelectedWithMode(deliveryMode) {
        if (root.referenceActive) return
        var source = root.selectedSource()
        if (!source || !root.canDownload(source)) return
        var mode = String(deliveryMode || "auto")
        if (mode !== "debrid" && mode !== "torrent") mode = "auto"
        var scope = (source.is_discography === true) ? root.downloadScope : "current_album"
        root.logStage("download", { source_id: String(source.source_id || ""), fill_unmatched: root.fillUnmatched ? "true" : "false", download_scope: scope, delivery_mode: mode })
        root.downloadRequested(root.sessionId, String(source.source_id || ""), root.fillUnmatched, scope, mode)
        root.close()
    }

    // UI M92: the dedicated footer Debrid action. Cached releases download
    // immediately; anything else opens the inline confirmation with
    // auto-download pre-checked; an already-caching release points at Transfers.
    // UI M92.1: a cached row that is not directly downloadable (for example
    // inspect_state "uninspected") must not silently no-op — it opens the
    // confirmation so the provider resolves the file list and auto-downloads.
    function downloadViaDebrid() {
        if (root.referenceActive) return
        var source = root.selectedSource()
        if (!source || !root.canUseDebrid(source)) return
        var cloud = String(source.debrid_cloud_status || "")
        if (cloud === "queued" || cloud === "downloading") return
        if (root.debridIsCached(source) && root.canDownload(source)) {
            root.downloadSelectedWithMode("debrid")
            return
        }
        root.openDebridConfirm(source, true)
    }

    function debridFooterText() {
        var source = root.selectedSource()
        var cloud = source ? String(source.debrid_cloud_status || "") : ""
        if (cloud === "queued" || cloud === "downloading") {
            var pct = Number(source ? source.debrid_cloud_progress_pct : 0)
            return pct > 0 ? qsTr("Caching on Debrid %1%…").arg(pct) : qsTr("Caching on Debrid…")
        }
        return qsTr("Download via Debrid")
    }

    function debridFooterDescription() {
        var source = root.selectedSource()
        var cloud = source ? String(source.debrid_cloud_status || "") : ""
        if (cloud === "queued" || cloud === "downloading")
            return qsTr("This release is already caching on Debrid. Follow the progress in Transfers.")
        if (source && root.debridIsCached(source))
            return qsTr("Downloads the matched tracks through your Debrid provider immediately.")
        return qsTr("Caches the release on Debrid, then downloads it to this device automatically.")
    }

    function debridFooterEnabled() {
        if (!root.debridFooterVisible) return false
        var source = root.selectedSource()
        if (!source) return false
        var cloud = String(source.debrid_cloud_status || "")
        if (cloud === "queued" || cloud === "downloading") return false
        return !root.referenceActive && !root.sourcesExpired && root.dialogState === "ready" && !root.cacheBusy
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

    // UI M33: explicit cache-then-download. The confirmation shows the provider, coverage,
    // release size, client cache slots and the auto-download policy before any
    // provider call is made. UI M92 adds an optional second argument from QML
    // (read via `arguments`, so the C++ metaobject signature stays single-arg):
    // opening from the "Download via Debrid" intent pre-checks auto-download
    // because the user already asked for the files.
    function openDebridConfirm(source) {
        var precheckAuto = arguments.length > 1 && arguments[1] === true
        if (root.referenceActive) {
            root.statusText = qsTr("This view is read-only while the album is pinned or downloading.")
            return
        }
        if (!source || String(source.info_hash || "").length !== 40) {
            root.statusText = qsTr("This source has no usable v1 info hash.")
            return
        }
        if (root.cacheBusy) return
        if (!root.hasBridge || !root.bridgeReady) {
            root.statusText = qsTr("The music core is not connected. Reconnect and try again.")
            return
        }
        root.debridConfirmSource = source
        root.debridConfirmProviderID = String(source.debrid_provider_id || "")
        root.debridConfirmProviderName = String(source.debrid_provider_name || "")
        root.debridSlots = ({})
        root.debridConfirmPrecheckAuto = precheckAuto
        root.debridAutoDownload = precheckAuto
        root.debridSettingsReady = false
        root.debridConfirmError = ""
        root.reqDebridSettingsId = coreBridge.callAsyncParams("debrid.cloud.settings", {})
        root.reqDebridSlotsId = coreBridge.callAsyncParams("debrid.cloud.list", { limit: 1 })
        root.logStage("debrid_confirm_open", { source_id: String(source.source_id || ""), precheck_auto: root.debridConfirmPrecheckAuto ? "true" : "false" })
        Qt.callLater(function() {
            if (debridConfirmStartBtn) debridConfirmStartBtn.forceActiveFocus()
        })
    }

    function closeDebridConfirm() {
        if (root.cacheBusy) return
        root.debridConfirmSource = null
        root.debridConfirmError = ""
        root.debridConfirmPrecheckAuto = false
        root.debridSettingsReady = false
        root.reqDebridSettingsId = ""
        root.reqDebridSlotsId = ""
    }

    function debridConfirmProviderLabel() {
        return root.debridConfirmProviderName.length > 0
            ? root.debridConfirmProviderName : qsTr("Your Debrid provider")
    }

    function debridConfirmProviderText() {
        var source = root.debridConfirmSource
        if (!source) return ""
        var title = String(source.release_title || qsTr("this release"))
        return qsTr("%1 will cache “%2”.").arg(root.debridConfirmProviderLabel()).arg(title)
    }

    function debridConfirmTracksText() {
        var source = root.debridConfirmSource
        if (!source) return ""
        var text
        if (!root.sourceCoverageReliable(source)) {
            // UI M92.1: uninspected / failed rows resolve their track list
            // provider-side; never claim "0 of N tracks matched".
            text = qsTr("Track list will be resolved via %1 before caching").arg(root.debridConfirmProviderLabel())
        } else {
            var matched = source.coverage ? Number(source.coverage.matched_tracks || 0) : 0
            var total = source.coverage ? Number(source.coverage.total_tracks || 0) : 0
            text = qsTr("%1 of %2 tracks matched").arg(matched).arg(total)
        }
        if (Number(source.size_bytes || 0) > 0) text += qsTr(" · about %1").arg(root.formatBytesLabel(Number(source.size_bytes)))
        if (source.is_discography === true) {
            text += (root.downloadScope === "full_discography")
                ? qsTr(" · caches the full discography")
                : qsTr(" · caches this album only")
        }
        return text
    }

    function debridConfirmSlotsText() {
        var slots = root.debridSlots || ({})
        if (slots.global_max === undefined) return ""
        return qsTr("Cache slots: %1 of %2 in use.").arg(Number(slots.global_used || 0)).arg(Number(slots.global_max || 0))
    }

    function debridConfirmAutoText() {
        if (!root.debridSettingsReady) return qsTr("Reading your Debrid settings…")
        if (root.debridAutoDownload) return qsTr("The album downloads to this device as soon as caching finishes.")
        return qsTr("Caching does not download the album. Once it is ready, reopen this dialog and choose Download via Debrid.")
    }

    function startDebridCache() {
        var source = root.debridConfirmSource
        if (!source || root.cacheBusy) return
        if (!root.hasBridge || !root.bridgeReady) {
            root.debridConfirmError = qsTr("The music core is not connected. Reconnect and try again.")
            return
        }
        if (root.sourcesExpired || root.dialogState !== "ready") {
            root.debridConfirmError = root.sourcesExpired
                ? qsTr("Sources expired. Refresh before downloading.")
                : qsTr("Wait for the source search to finish.")
            return
        }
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
        root.cacheBusy = true
        root.debridConfirmError = ""
        root.pendingCacheSourceId = String(source.source_key || "")
        var params = {
            provider_id: root.debridConfirmProviderID,
            info_hash: source.info_hash,
            info_hash_v2: source.info_hash_v2 || "",
            album_mbid: root.albumMbid,
            album_title: root.albumTitle,
            artist_name: root.artistName,
            tracks: payloadTracks,
            auto_download_after_cache: root.debridAutoDownload
        }
        // UI M58: the provider must be told exactly which files this cache request
        // covers. "Current album" forwards the per-track candidate ids resolved for
        // this source when present; otherwise UI M92 pins the scope to the live
        // (session_id, source_id) pair so Go resolves the exact matched files. The
        // full discography is the only path that asks for every audio file, and it
        // must be explicit (the session scope never silently widens to cache_all).
        var candidateIDs = source.track_candidate_ids ? source.track_candidate_ids : ({})
        if (root.downloadScope === "full_discography" && source.is_discography === true) {
            params.cache_all = true
        } else {
            params.source_session_id = root.sessionId
            params.album_source_id = String(source.source_id || "")
            if (candidateIDs && Object.keys(candidateIDs).length > 0) {
                params.track_candidate_ids = candidateIDs
            }
        }
        root.reqCacheId = coreBridge.callAsyncParams("debrid.cloud.submit", params)
    }

    function applyDebridCloudJob(sourceKey, job) {
        if (!sourceKey || !job) return
        var next = root.sources.slice(0)
        for (var i = 0; i < next.length; ++i) {
            if (String(next[i].source_key || "") !== sourceKey) continue
            var row = {}
            for (var k in next[i]) row[k] = next[i][k]
            row.debrid_cloud_status = String(job.status || "queued")
            row.debrid_cloud_job_id = String(job.job_id || "")
            row.debrid_cloud_progress_pct = Number(job.progress_percent || 0)
            row.debrid_status = ""
            next[i] = row
            break
        }
        root.sources = next
    }

    function debridSubmitErrorCopy(error) {
        var code = root.hasBridge ? String(coreBridge.lastErrorCode || "") : ""
        switch (code) {
        case "cloud_disabled":
            return qsTr("Debrid is disabled in Settings.")
        case "no_provider":
        case "provider_not_found":
            return qsTr("No Debrid provider can cache this release. Add one in Settings.")
        case "queue_full":
            return qsTr("All cache slots are busy. Try again in a moment.")
        case "provider_auth":
            return qsTr("Your Debrid provider rejected the saved credentials. Update them in Settings.")
        case "provider_rate_limited":
            return qsTr("The provider asked us to slow down. Try again shortly.")
        case "cloud_unsupported":
            return qsTr("Your provider does not support server-side caching.")
        case "scope_required":
            return qsTr("This release holds more than one album. Choose the album's tracks or the full discography.")
        case "scope_unresolved":
            return qsTr("This album's files could not be resolved from the source. Refresh the sources and try again.")
        case "source_expired":
            return qsTr("The source selection expired. Refresh the album sources and try again.")
        case "no_album_in_discography":
            return qsTr("This discography does not contain this album's tracks. Pick another source or choose Full Discography.")
        case "single_file_image":
            return qsTr("This release is a single-file album image (CUE/FLAC); individual tracks are not split.")
        case "scope_conflict":
            return error && error.length > 0
                ? String(error)
                : qsTr("This torrent is already cached on Debrid for another album.")
        }
        return error && error.length > 0 ? String(error) : qsTr("Could not start caching. Try again.")
    }

    function sourceRangeLabel(source) {
        if (!source) return ""
        if (source.single_file_image === true) return qsTr("Single-file album image (FLAC+CUE)")
        switch (String(source.inspect_state || "")) {
        case "uninspected":
            return qsTr("Track list not inspected yet")
        case "failed":
            return qsTr("Could not read track list")
        case "pending":
            return qsTr("Checking track list…")
        }
        if (!source.coverage) return ""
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
    title: ""
    // The cache confirmation owns Escape while it is open; closing the dialog would
    // discard the confirmation without submitting.
    closePolicy: root.debridConfirmSource !== null ? Popup.NoAutoClose : Popup.CloseOnEscape
    minWidth: 320
    preferredWidth: 780
    minHeight: 360
    preferredHeight: 700

    onOpened: {
        FocusContext.pushEscapeBlocker()
        Qt.callLater(root.focusInitialTarget)
    }
    onClosed: {
        FocusContext.popEscapeBlocker()
        // Plan §7.1: cancel the previous token on close (no-op when none was issued).
        if (root.reqResolveId.length > 0 || root.clientToken.length > 0) root.cancelToken()
        root.dialogState = "idle"
        root.referenceMode = ""
        root.reqResolveGeneration = 0
        root.closedGeneration = root.openGeneration
        root.searchPhase = ""
        root.lateRunning = false
        root.refreshing = false
        root.resolveStartedAt = 0
        root.firstSourceDownloadItem = null
        root.focusPending = false
        root.reqInspectId = ""
        root.inspectingSourceId = ""
        root.logStage("close", {})
        root.dialogClosed()
    }

    Timer {
        // Elapsed-time hint after 8 s of resolving (plan §7.1 timeout copy).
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

    Timer {
        // UI M33: a lost debrid event must not leave a row on "checking" forever. The Go job
        // advertises its budget in debrid_check.budget_ms; this guard follows it
        // (plus a small slack) and never contacts a provider.
        objectName: "albumSourcesDebridWatchdog"
        interval: root.debridBudgetMs + 2000
        repeat: false
        running: root.opened && root.debridFinalApplied && root.hasCheckingRows()
        onTriggered: root.debridWatchdogFired()
    }

    Timer {
        // UI M60: a lost late_done must not leave "still listening" forever.
        objectName: "albumSourcesLateWatchdog"
        interval: root.lateWindowMs + 2000
        repeat: false
        running: root.opened && root.lateRunning
        onTriggered: {
            root.lateRunning = false
            root.lateDone = true
            root.logStage("late_timeout", {})
        }
    }

    Connections {
        target: root.hasBridge ? coreBridge : null
        ignoreUnknownSignals: true

        function onCoreEvent(eventType, payloadJson) {
            if (eventType !== "album.sources.progress") return
            if (!root.opened) return
            if (root.closedGeneration > 0 && root.closedGeneration === root.openGeneration) return
            var payload = null
            try {
                payload = JSON.parse(payloadJson)
            } catch (e) {
                return
            }
            root.applyProgress(payload)
        }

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
            if (method === "album.sources.inspect") {
                if (root.reqInspectId.length === 0 || requestId !== root.reqInspectId) return
                root.reqInspectId = ""
                var inspectedSourceId = root.inspectingSourceId
                root.inspectingSourceId = ""
                if (!ok) {
                    var inspectCode = root.hasBridge ? String(coreBridge.lastErrorCode || "") : ""
                    if (inspectCode === "session_expired" || inspectCode === "source_not_found") {
                        root.sourcesExpired = true
                        root.statusText = qsTr("Sources expired. Refresh before inspecting.")
                        root.logStage("inspect_expired", { error_code: inspectCode })
                        return
                    }
                    var failedRows = root.sources.slice(0)
                    var foundFailed = false
                    for (var fi = 0; fi < failedRows.length; ++fi) {
                        if (String(failedRows[fi].source_id || "") !== inspectedSourceId) continue
                        var failedRow = {}
                        for (var fk in failedRows[fi]) failedRow[fk] = failedRows[fi][fk]
                        failedRow.inspect_state = "failed"
                        failedRow.single_file_image = false
                        failedRow.downloadable = false
                        failedRow.requires_debrid_cache = false
                        failedRow.download_disabled_reason = qsTr("Could not read torrent file list (no peers responded). Retry Inspect Files.")
                        failedRows[fi] = failedRow
                        foundFailed = true
                        break
                    }
                    if (foundFailed) root.sources = failedRows
                    root.statusText = qsTr("Could not inspect the file list. Try again.")
                    root.logStage("inspect_failed", { error_code: inspectCode })
                    return
                }
                var updatedSource = data && data.source ? data.source : null
                if (updatedSource) {
                    root.replaceSourceRow(updatedSource)
                    root.statusText = ""
                } else {
                    root.statusText = qsTr("Could not inspect the file list. Try again.")
                }
                return
            }
            if (method === "debrid.cloud.settings" && requestId === root.reqDebridSettingsId) {
                root.reqDebridSettingsId = ""
                if (ok && data) {
                    // The "Download via Debrid" intent pre-checks auto-download;
                    // the global policy only fills the checkbox otherwise.
                    if (!root.debridConfirmPrecheckAuto) {
                        root.debridAutoDownload = data.auto_download_after_cache === true
                    }
                    if (root.debridConfirmProviderID.length === 0
                            && data.cache_candidates && data.cache_candidates.length !== undefined) {
                        for (var c = 0; c < data.cache_candidates.length; ++c) {
                            var candidate = data.cache_candidates[c]
                            if (!candidate || candidate.capable !== true || candidate.enabled === false) continue
                            root.debridConfirmProviderID = String(candidate.provider_id || "")
                            root.debridConfirmProviderName = String(candidate.name || "")
                            break
                        }
                    }
                }
                root.debridSettingsReady = true
                return
            }
            if (method === "debrid.cloud.list" && requestId === root.reqDebridSlotsId) {
                root.reqDebridSlotsId = ""
                if (ok && data && data.slots) root.debridSlots = data.slots
                return
            }
            if (method === "debrid.cloud.submit" && requestId === root.reqCacheId) {
                root.reqCacheId = ""
                root.cacheBusy = false
                if (!ok) {
                    root.debridConfirmError = root.debridSubmitErrorCopy(error)
                    root.pendingCacheSourceId = ""
                    return
                }
                var job = data && data.job ? data.job : ({})
                root.applyDebridCloudJob(root.pendingCacheSourceId, job)
                root.pendingCacheSourceId = ""
                root.closeDebridConfirm()
                root.statusText = qsTr("Caching on Debrid — track progress in Downloads.")
                if (typeof ToastService !== "undefined" && ToastService) {
                    ToastService.show(root.statusText, "info", "debrid-cache:" + String(job.job_id || root.albumMbid))
                }
                root.logStage("debrid_submit", { job_id: String(job.job_id || ""), status: String(job.status || "") })
            }
        }
    }

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    body: FocusScope {
        anchors.fill: parent
        id: contentRoot

        Accessible.role: Accessible.Dialog
        Accessible.name: root.accessibleDialogName

        ColumnLayout {
            anchors.fill: parent
            spacing: 0

            // ---- Header (fixed 52) ----------------------------------------
            RowLayout {
                Layout.fillWidth: true
                implicitHeight: 52
                Layout.preferredHeight: 52
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                spacing: Theme.spaceSm

                Label {
                    objectName: "albumSourcesTitle"
                    Layout.fillWidth: true
                    text: root.listStateActive
                          ? qsTr("Album sources — %1").arg(root.albumTitle.length > 0 ? root.albumTitle : root.stateTitle)
                          : (root.albumTitle.length > 0
                             ? qsTr("%1 — %2").arg(root.stateTitle).arg(root.albumTitle)
                             : root.stateTitle)
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    elide: Text.ElideRight
                }
                Label {
                    objectName: "albumSourcesExpiry"
                    visible: root.expiryVisible && root.width > 560
                    text: qsTr("Expires in %1s").arg(Math.ceil(root.expiresInMs / 1000))
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
                Label {
                    objectName: "albumSourcesExpired"
                    visible: root.sourcesExpired
                    text: qsTr("Sources expired. Refresh before downloading.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                }
                Button {
                    objectName: "albumSourcesRefresh"
                    text: qsTr("Refresh")
                    focusPolicy: Qt.StrongFocus
                    Accessible.name: qsTr("Refresh album sources")
                    enabled: !root.loading && root.dialogState !== "idle"
                    onClicked: root.refresh()
                    HoverToolTip { text: qsTr("Resolve album sources again") }
                }
                ToolButton {
                    id: dismissButton
                    objectName: "albumSourcesDismiss"
                    text: "×"
                    focusPolicy: Qt.StrongFocus
                    implicitWidth: 32
                    implicitHeight: 32
                    onClicked: root.close()
                    contentItem: Label {
                        text: "×"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                    Accessible.name: qsTr("Close album sources")
                    HoverToolTip { text: root.loading ? qsTr("Close the dialog; an active resolve is canceled") : qsTr("Close the dialog") }
                }
            }

            // UI Milestone 60: partial/timeout banner. A timeout is never
            // rendered as "No sources found".
            Label {
                objectName: "albumSourcesPartialBanner"
                visible: root.partialBannerText.length > 0 && (root.partialResult || root.timedOut)
                Layout.fillWidth: true
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                text: root.partialBannerText
                color: Theme.statusWarning
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            // ---- Controls row: explicit external opt-in + mode hint -------
            RowLayout {
                Layout.fillWidth: true
                implicitHeight: 32
                Layout.preferredHeight: 32
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                spacing: Theme.spaceSm

                CheckBox {
                    id: externalCheck
                    objectName: "albumSourcesExternal"
                    focusPolicy: Qt.StrongFocus
                    text: qsTr("Search external sources")
                    enabled: root.externalToggleEnabled
                    spacing: 6
                    padding: 0
                    implicitHeight: 28
                    Accessible.name: qsTr("Search external sources")
                    Accessible.description: qsTr("Also query public and Debrid release sources")
                    onToggled: {
                        if (root.suppressExternalToggle) return
                        if (!root.externalToggleEnabled) {
                            root.suppressExternalToggle = true
                            externalCheck.checked = root.includeExternal
                            root.suppressExternalToggle = false
                            return
                        }
                        root.externalExplicit = true
                        root.includeExternal = externalCheck.checked
                        root.logStage("external_toggle", { include_external: root.includeExternal ? "true" : "false" })
                        if (root.loading || !root.tracks || root.tracks.length === 0) return
                        root.resolve(false)
                    }
                    contentItem: Label {
                        text: externalCheck.text
                        color: externalCheck.enabled ? Theme.textSecondary : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        // Reserve the indicator's slot: AbstractButton lays the
                        // content item out from the control's padding edge, so a
                        // small fixed leftPadding renders the label over the box.
                        leftPadding: externalCheck.indicator.width + externalCheck.spacing
                        rightPadding: externalCheck.rightPadding
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                    }
                    HoverToolTip {
                        text: qsTr("peerpolisd is offline; external sources are unavailable")
                        tooltipEnabled: !externalCheck.enabled && root.daemonOfflineEffective
                    }
                }
                Label {
                    objectName: "albumSourcesExternalMode"
                    Layout.fillWidth: true
                    text: root.externalModeHint
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                    visible: root.width > 480
                }
                Label {
                    objectName: "albumSourcesProviderCount"
                    visible: root.providerCountVisible
                    text: root.providerCountText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                }
                Label {
                    objectName: "albumSourcesCachedChip"
                    visible: root.cachedChipVisible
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
            }

            // ---- Badges row (fixed 28; collapsed at very small heights) ---
            RowLayout {
                Layout.fillWidth: true
                implicitHeight: 28
                Layout.preferredHeight: 28
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                spacing: Theme.spaceSm
                visible: root.badgesRowVisible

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

            // ---- Body (the only fillHeight child, minimum 160) ------------
            ColumnLayout {
                id: bodyArea
                objectName: "albumSourcesBody"
                Layout.fillWidth: true
                Layout.fillHeight: true
                Layout.minimumHeight: 160
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                Layout.bottomMargin: 4
                spacing: 4

                Label {
                    objectName: "albumSourcesOfflineBanner"
                    visible: root.daemonOfflineEffective
                    Layout.fillWidth: true
                    text: qsTr("peerpolisd is offline — only local and downloaded sources are available.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }

                Rectangle {
                    objectName: "albumSourcesReferenceBanner"
                    visible: root.referenceActive
                    Layout.fillWidth: true
                    implicitHeight: referenceBannerCol.implicitHeight + 12
                    radius: Theme.radiusSm
                    color: Theme.tintColor(Theme.accent, 0.12)
                    border.color: Theme.tintColor(Theme.accent, 0.35)
                    border.width: 1

                    ColumnLayout {
                        id: referenceBannerCol
                        anchors.fill: parent
                        anchors.margins: 6
                        spacing: 2
                        Label {
                            Layout.fillWidth: true
                            text: root.referenceBannerText
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                            maximumLineCount: 2
                            elide: Text.ElideRight
                        }
                        Label {
                            objectName: "albumSourcesInspectPinned"
                            visible: root.referenceMode === "pinned"
                            Layout.fillWidth: true
                            text: qsTr("Download and Cache actions are disabled while the offline copy exists.")
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                            maximumLineCount: 1
                            elide: Text.ElideRight
                        }
                        Label {
                            visible: root.referenceMode === "downloading"
                            Layout.fillWidth: true
                            text: qsTr("Download progress — %1/%2 tracks.").arg(root.inspectCompleted).arg(root.inspectTotal)
                            color: Theme.textSecondary
                            font.pixelSize: 10
                        }
                    }
                }

                // UI M33: explicit confirmation before any provider cache slot is spent.
                Rectangle {
                    id: debridConfirmPanel
                    objectName: "albumSourcesDebridConfirm"
                    visible: root.debridConfirmSource !== null
                    Layout.fillWidth: true
                    implicitHeight: debridConfirmCol.implicitHeight + 12
                    radius: Theme.radiusSm
                    color: Theme.tintColor(Theme.accent, 0.10)
                    border.color: Theme.tintColor(Theme.accent, 0.40)
                    border.width: 1
                    Accessible.role: Accessible.Grouping
                    Accessible.name: qsTr("Cache this album on Debrid?")
                    Keys.onEscapePressed: {
                        event.accepted = true
                        root.closeDebridConfirm()
                    }

                    ColumnLayout {
                        id: debridConfirmCol
                        anchors.fill: parent
                        anchors.margins: 6
                        spacing: 3
                        Label {
                            objectName: "albumSourcesDebridConfirmTitle"
                            Layout.fillWidth: true
                            text: qsTr("Cache this album on Debrid?")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmProvider"
                            Layout.fillWidth: true
                            text: root.debridConfirmProviderText()
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmTracks"
                            Layout.fillWidth: true
                            text: root.debridConfirmTracksText()
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmSlots"
                            visible: text.length > 0
                            Layout.fillWidth: true
                            text: root.debridConfirmSlotsText()
                            color: Theme.textSecondary
                            font.pixelSize: 10
                        }
                        // UI M92: explicit auto-download consent, pre-checked when the
                        // panel was opened from the "Download via Debrid" intent.
                        CheckBox {
                            id: debridConfirmAutoCheck
                            objectName: "debridConfirmAutoCheck"
                            focusPolicy: Qt.StrongFocus
                            spacing: 6
                            padding: 0
                            implicitHeight: 24
                            checked: root.debridAutoDownload
                            enabled: !root.cacheBusy
                            Accessible.name: qsTr("Download automatically as soon as Debrid is ready")
                            Accessible.description: qsTr("When caching finishes, the album downloads to this device without reopening this dialog.")
                            text: qsTr("Download automatically as soon as Debrid is ready")
                            onToggled: root.debridAutoDownload = checked
                            HoverToolTip {
                                text: debridConfirmAutoCheck.checked
                                    ? qsTr("The album downloads to this device automatically once the provider finishes caching")
                                    : qsTr("Caching only prepares the release; you download it after it is ready")
                            }
                            contentItem: Label {
                                text: debridConfirmAutoCheck.text
                                color: debridConfirmAutoCheck.enabled ? Theme.textSecondary : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                leftPadding: debridConfirmAutoCheck.indicator.width + debridConfirmAutoCheck.spacing
                                rightPadding: debridConfirmAutoCheck.rightPadding
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                            }
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmAuto"
                            Layout.fillWidth: true
                            text: root.debridConfirmAutoText()
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmPrivacy"
                            Layout.fillWidth: true
                            text: qsTr("Only your Debrid provider receives this release's info hash.")
                            color: Theme.textMuted
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                        Label {
                            objectName: "albumSourcesDebridConfirmError"
                            visible: text.length > 0
                            Layout.fillWidth: true
                            text: root.debridConfirmError
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                        RowLayout {
                            spacing: Theme.spaceSm
                            Button {
                                id: debridConfirmStartBtn
                                objectName: "albumSourcesDebridConfirmStart"
                                text: qsTr("Cache on Debrid")
                                focusPolicy: Qt.StrongFocus
                                Layout.preferredHeight: 26
                                enabled: !root.cacheBusy && !root.sourcesExpired && root.dialogState === "ready"
                                Accessible.name: qsTr("Cache this album on Debrid")
                                Accessible.description: qsTr("Starts a provider-side cache job and uses one cache slot.")
                                onClicked: root.startDebridCache()
                                HoverToolTip { text: qsTr("Ask your Debrid provider to cache this release") }
                            }
                            Button {
                                objectName: "albumSourcesDebridConfirmCancel"
                                text: qsTr("Cancel")
                                focusPolicy: Qt.StrongFocus
                                Layout.preferredHeight: 26
                                enabled: !root.cacheBusy
                                Accessible.name: qsTr("Cancel caching this album")
                                Accessible.description: qsTr("Closes this confirmation without caching anything.")
                                onClicked: root.closeDebridConfirm()
                                HoverToolTip { text: qsTr("Close this confirmation without caching") }
                            }
                            Item { Layout.fillWidth: true }
                        }
                    }
                }

                Label {
                    id: albumSourcesOrderingSummaryLbl
                    objectName: "albumSourcesOrderingSummary"
                    property bool hintStateBearing: true
                    readonly property string stateHint: qsTr("Active source priority order configured in Settings")
                    readonly property string stateName: root.orderingSummary.length > 0
                        ? root.orderingSummary
                        : qsTr("Local → Internet Archive → Debrid Cached → PeerPolis Groups → Public Swarm")
                    visible: root.listStateActive
                    Layout.fillWidth: true
                    text: qsTr("Order: %1").arg(albumSourcesOrderingSummaryLbl.stateName)
                    color: Theme.textMuted
                    font.pixelSize: 10
                    wrapMode: Text.Wrap
                    HoverToolTip { text: qsTr("Active source priority order configured in Settings") }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: albumSourcesOrderingSummaryLbl.stateName
                    Accessible.description: albumSourcesOrderingSummaryLbl.stateHint
                }

                ListView {
                    id: sourcesListView
                    objectName: "albumSourcesList"
                    visible: root.listStateActive
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    Layout.minimumHeight: 160
                    clip: true
                    spacing: 6
                    model: root.sources
                    boundsBehavior: Flickable.StopAtBounds
                    ScrollBar.vertical: ScrollBar { policy: ScrollBar.AsNeeded }

                    header: ColumnLayout {
                        width: sourcesListView.width
                        spacing: 4

                        Label {
                            objectName: "albumSourcesSearching"
                            visible: root.progressiveActive
                            Layout.fillWidth: true
                            text: root.searchPhaseText
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }

                        Label {
                            objectName: "albumSourcesDebridProgress"
                            visible: root.debridProvidersTotal > 0 && root.hasCheckingRows()
                            Layout.fillWidth: true
                            text: qsTr("Checking Debrid availability… %1 of %2 providers")
                                .arg(root.debridProvidersDone).arg(root.debridProvidersTotal)
                            color: Theme.textMuted
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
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

                        ColumnLayout {
                            objectName: "albumSourcesInspect"
                            visible: root.referenceMode === "downloading"
                            Layout.fillWidth: true
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Download in progress — %1/%2 tracks.").arg(root.inspectCompleted).arg(root.inspectTotal)
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }
                                Label {
                                    text: root.inspectPercentText
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                }
                                BusyIndicator {
                                    running: root.referenceMode === "downloading"
                                    Layout.preferredWidth: 20
                                    Layout.preferredHeight: 20
                                }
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
                                    spacing: 4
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
                    }

                    delegate: Rectangle {
                        id: sourceCard
                        required property var modelData
                        required property int index
                        objectName: "sourceRow_" + String(modelData.source_id || index)
                        width: sourcesListView.width
                        implicitHeight: 118
                        radius: Theme.radiusSm
                        color: root.selectedSourceId === String(modelData.source_id || "") ? Theme.bgHover : Theme.bgSurface
                        border.color: root.selectedSourceId === String(modelData.source_id || "") ? Theme.accent : Theme.borderSubtle
                        border.width: 1
                        Component.onCompleted: {
                            if (index === 0) {
                                root.firstSourceDownloadItem = downloadBtn
                                if (root.focusPending && root.opened) Qt.callLater(root.focusInitialTarget)
                            }
                        }

                        Accessible.role: Accessible.ListItem
                        Accessible.name: qsTr("%1, %2, %3")
                                             .arg(String(modelData.release_title || ""))
                                             .arg(root.sourceRangeLabel(modelData))
                                             .arg(root.sourceTierLabel(modelData.tier))
                        Accessible.selected: root.selectedSourceId === String(modelData.source_id || "")

                        MouseArea {
                            anchors.fill: parent
                            onClicked: root.selectSourceByKey(String(sourceCard.modelData.source_key || ""))
                        }

                        ColumnLayout {
                            anchors.fill: parent
                            anchors.margins: 6
                            spacing: 3

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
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
                                readonly property string qualitySummary: Theme.formatAudioQuality(
                                    modelData.codec,
                                    modelData.bitrate_kbps,
                                    modelData.sample_rate_hz,
                                    modelData.bit_depth,
                                    false)
                                readonly property bool isQualityHint: !Boolean(modelData.quality_probed)
                                    && (Number(modelData.bitrate_kbps || 0) > 0
                                        || Number(modelData.sample_rate_hz || 0) > 0
                                        || Number(modelData.bit_depth || 0) > 0)
                                Layout.fillWidth: true
                                text: modelData.inspect_state === "pending"
                                      ? qsTr("Checking track list…")
                                      : (root.downloadBlockedReason(modelData).length > 0
                                          ? root.downloadBlockedReason(modelData)
                                          : (root.sourceTierLabel(modelData.tier)
                                             + (modelData.provider_name ? " • " + String(modelData.provider_name) : "")
                                             + (qualitySummary.length > 0 ? " • " + qualitySummary + (isQualityHint ? " " + qsTr("(hint)") : "") : "")
                                             + (modelData.quality ? " • " + String(modelData.quality) : "")
                                             + (modelData.size_bytes ? " • " + root.formatBytesLabel(Number(modelData.size_bytes)) : "")))
                                color: modelData.inspect_state === "pending"
                                       ? Theme.textSecondary
                                       : (root.downloadBlockedReason(modelData).length > 0 ? Theme.statusWarning : Theme.textSecondary)
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Label {
                                    objectName: "albumSourceRange_" + String(modelData.source_id || index)
                                    text: root.sourceRangeLabel(modelData)
                                    color: (modelData.single_file_image === true
                                            || modelData.inspect_state === "uninspected"
                                            || modelData.inspect_state === "failed")
                                           ? Theme.statusWarning : Theme.textSecondary
                                    font.pixelSize: 10
                                }
                                Label {
                                    objectName: "albumSourceMissing_" + String(modelData.source_id || index)
                                    readonly property bool canShow: root.sourceCoverageReliable(modelData)
                                        && Number(modelData.unmatched_count || 0) > 0
                                    visible: canShow
                                    text: canShow ? qsTr("%1 missing").arg(Number(modelData.unmatched_count || 0)) : ""
                                    color: Theme.statusWarning
                                    font.pixelSize: 10
                                }
                                Label {
                                    objectName: "albumSourceDiscogBadge_" + String(modelData.source_id || index)
                                    visible: modelData.is_discography === true
                                    text: qsTr("Discography · %1 audio files").arg(Number(modelData.audio_file_count || 0))
                                          + (modelData.matched_folder ? " · " + String(modelData.matched_folder) : "")
                                    color: Theme.accent
                                    font.pixelSize: 10
                                    elide: Text.ElideMiddle
                                    Layout.maximumWidth: 260
                                }
                                Item { Layout.fillWidth: true }
                            }

                            Label {
                                id: debridLine
                                objectName: "albumSourceDebrid_" + String(modelData.source_id || index)
                                Layout.fillWidth: true
                                visible: text.length > 0
                                text: root.debridSummary(modelData)
                                color: root.debridIsCached(modelData) ? Theme.accent : Theme.textSecondary
                                font.pixelSize: 10
                                font.bold: root.debridIsCached(modelData)
                                elide: Text.ElideRight
                                Accessible.role: Accessible.StaticText
                                Accessible.name: text
                                Accessible.description: root.debridDetailText(modelData)
                                HoverToolTip {
                                    text: root.debridDetailText(modelData)
                                    tooltipEnabled: root.isDebridCandidate(modelData)
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Button {
                                    id: inspectBtn
                                    objectName: "albumSourceInspect_" + String(modelData.source_id || index)
                                    visible: root.canInspectSource(modelData)
                                    focusPolicy: Qt.StrongFocus
                                    Layout.preferredHeight: 26
                                    Accessible.name: root.inspectButtonName(modelData)
                                    Accessible.description: qsTr("Reads this release's file list and matches its tracks against the album.")
                                    text: !visible ? ""
                                        : ((root.inspectBusy && root.inspectingSourceId === String(modelData.source_id || ""))
                                           ? qsTr("Inspecting…")
                                           : root.inspectButtonText(modelData))
                                    enabled: !root.inspectBusy
                                             && !root.referenceActive
                                             && !root.sourcesExpired
                                             && root.dialogState === "ready"
                                             && String(modelData.source_id || "").length > 0
                                    onClicked: root.inspectSource(modelData)
                                    contentItem: RowLayout {
                                        spacing: 4
                                        Icon {
                                            name: String(modelData.inspect_state || "") === "failed" ? "refresh" : "search"
                                            size: Theme.iconSm
                                            color: inspectBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                        }
                                        Label {
                                            text: inspectBtn.text
                                            color: inspectBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                            font.pixelSize: Theme.fontXs
                                        }
                                    }
                                    HoverToolTip {
                                        text: String(modelData.inspect_state || "") === "failed"
                                            ? qsTr("Try reading this release's file list again")
                                            : qsTr("Read this release's file list and match its tracks")
                                    }
                                }
                                Button {
                                    id: downloadBtn
                                    objectName: "albumSourceDownload_" + String(modelData.source_id || index)
                                    focusPolicy: Qt.StrongFocus
                                    Layout.preferredHeight: 26
                                    Accessible.name: root.debridIsCached(modelData)
                                        ? qsTr("Download the album via Debrid")
                                        : qsTr("Download from this release")
                                    text: root.debridIsCached(modelData)
                                        ? qsTr("Download via Debrid")
                                        : (root.sourceCoverageReliable(modelData)
                                           && modelData.coverage && modelData.coverage.percent < 100
                                           ? qsTr("Download %1 Matched Tracks").arg(modelData.coverage.matched_tracks)
                                           : qsTr("Download from This Source"))
                                    enabled: root.canDownload(modelData)
                                             && root.selectedSourceId === String(modelData.source_id || "")
                                    onClicked: {
                                        root.selectSource(String(modelData.source_id || ""))
                                        root.downloadSelected()
                                    }
                                    HoverToolTip {
                                        text: root.downloadBlockedReason(modelData).length > 0
                                            ? root.downloadBlockedReason(modelData)
                                            : (root.debridIsCached(modelData)
                                               ? qsTr("Download the matched tracks through your Debrid provider")
                                               : qsTr("Download the matched tracks from this release"))
                                    }
                                }
                                Button {
                                    objectName: "albumSourceCache_" + String(modelData.source_id || index)
                                    focusPolicy: Qt.StrongFocus
                                    Layout.preferredHeight: 26
                                    Accessible.name: qsTr("Cache on Debrid and download")
                                    visible: {
                                        if (String(modelData.debrid_cloud_status || "").length > 0) return false
                                        if (modelData.requires_debrid_cache === true) return true
                                        var state = root.debridState(modelData)
                                        if (state.kind === "not_cached") return true
                                        // UI M92: unknown and provider_unsupported rows
                                        // (Real-Debrid) keep the cache-then-download
                                        // affordance whenever Debrid is usable at all.
                                        return root.debridEnabled
                                                && root.debridProvidersAvailable > 0
                                                && (state.kind === "unknown" || state.kind === "provider_unsupported")
                                    }
                                    text: qsTr("Cache on Debrid & Download")
                                    enabled: !root.referenceActive
                                             && !root.sourcesExpired
                                             && root.dialogState === "ready"
                                             && String(modelData.info_hash || "").length === 40
                                             && !root.cacheBusy
                                    onClicked: root.openDebridConfirm(modelData)
                                    HoverToolTip {
                                        text: root.referenceActive
                                            ? root.downloadBlockedReason(modelData)
                                            : qsTr("Ask Debrid to cache this release, then download")
                                    }
                                }
                                Item { Layout.fillWidth: true }
                            }
                        }
                    }
                }

                // Loading gets its own centered layer so a big spinner is
                // vertically and horizontally centered in the popup body
                // instead of sitting tiny at the right edge of a text row.
                Item {
                    id: loadingLayer
                    objectName: "albumSourcesLoading"
                    visible: root.loading && root.sources.length === 0
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    Layout.minimumHeight: 160

                    ColumnLayout {
                        anchors.centerIn: parent
                        width: Math.min(parent.width - 24, 380)
                        spacing: 10
                        BusyIndicator {
                            objectName: "albumSourcesSpinner"
                            Layout.alignment: Qt.AlignHCenter
                            implicitWidth: 56
                            implicitHeight: 56
                            running: root.loading && root.opened
                            visible: root.loading
                        }
                        Label {
                            objectName: "albumSourcesLoadingText"
                            Layout.fillWidth: true
                            horizontalAlignment: Text.AlignHCenter
                            text: root.referenceActive
                                  ? qsTr("Checking sources for reference…")
                                  : qsTr("Resolving releases…")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }
                        Label {
                            Layout.fillWidth: true
                            horizontalAlignment: Text.AlignHCenter
                            text: qsTr("Resolving local, group, and external releases…")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                        Label {
                            objectName: "albumSourcesElapsed"
                            visible: root.resolveElapsedMs >= 8000
                            Layout.fillWidth: true
                            horizontalAlignment: Text.AlignHCenter
                            text: qsTr("Still checking sources… you can cancel.")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                        }
                    }
                }

                ScrollView {
                    id: textScroll
                    objectName: "albumSourcesTextBody"
                    visible: root.textStateActive && !root.loading
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    Layout.minimumHeight: 160
                    clip: true
                    contentWidth: availableWidth
                    ScrollBar.vertical.policy: ScrollBar.AsNeeded

                    ColumnLayout {
                        width: textScroll.availableWidth
                        spacing: 8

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
                            visible: root.dialogState === "empty" || root.dialogState === "timed_out"
                            Label {
                                objectName: "albumSourcesEmpty"
                                Layout.fillWidth: true
                                text: root.emptyPrimaryCopy()
                                color: Theme.textSecondary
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
                            Label {
                                visible: root.providersReported
                                Layout.fillWidth: true
                                text: root.providerCountText
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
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

                        // no album identity
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 4
                            visible: root.dialogState === "no_album"
                            Label {
                                objectName: "albumSourcesNoAlbum"
                                Layout.fillWidth: true
                                text: qsTr("This album has no identifier to search sources for.")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontSm
                                wrapMode: Text.Wrap
                            }
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Open an album from your library to pick a release source.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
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
                                Layout.fillWidth: true
                                text: root.tracklistLoading
                                      ? qsTr("The album details are still arriving.")
                                      : qsTr("Open the album once its tracklist finishes loading.")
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
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Keep the local files, or download a release from a peer or external provider when one is available for the same album.")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }

                        // canceled resolve
                        Label {
                            objectName: "albumSourcesCanceled"
                            visible: root.dialogState === "canceled"
                            Layout.fillWidth: true
                            text: qsTr("The request was canceled.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            wrapMode: Text.Wrap
                        }

                        // actions for non-list states
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm
                            visible: root.retryVisible

                            Button {
                                id: retryBtn
                                objectName: "albumSourcesRetry"
                                focusPolicy: Qt.StrongFocus
                                text: qsTr("Retry")
                                Accessible.name: qsTr("Retry resolving sources")
                                visible: root.retryVisible
                                enabled: root.retryAllowed && !root.loading
                                onClicked: root.retry()
                                Component.onCompleted: root.retryButtonItem = retryBtn
                                HoverToolTip { text: qsTr("Try resolving album sources again") }
                            }
                            Button {
                                objectName: "albumSourcesSearchExternal"
                                focusPolicy: Qt.StrongFocus
                                text: qsTr("Search external sources")
                                Accessible.name: qsTr("Enable external search and try again")
                                visible: root.dialogState === "empty"
                                         && (root.emptyReason === "external_disabled_ask"
                                             || root.emptyReason === "external_not_requested")
                                onClicked: root.setExternalOptIn(true)
                                HoverToolTip { text: qsTr("Query public and Debrid release sources for this album") }
                            }
                            Button {
                                objectName: "albumSourcesOpenAddons"
                                focusPolicy: Qt.StrongFocus
                                text: qsTr("Open Addons")
                                Accessible.name: qsTr("Open Addons settings")
                                visible: root.dialogState === "empty"
                                         && (root.emptyReason === "no_external_providers"
                                             || root.emptyReason === "all_providers_failed")
                                onClicked: {
                                    root.statusText = qsTr("Enable or fix external providers in Settings → Addons.")
                                    root.settingsRequested("addons")
                                }
                                HoverToolTip { text: qsTr("Configure external providers") }
                            }
                            Button {
                                objectName: "albumSourcesOpenDiagnostics"
                                focusPolicy: Qt.StrongFocus
                                text: qsTr("Diagnostics")
                                Accessible.name: qsTr("Open diagnostics")
                                visible: root.dialogState === "empty"
                                         && (root.emptyReason === "daemon_offline"
                                             || root.emptyReason === "all_providers_failed")
                                onClicked: {
                                    root.statusText = qsTr("Daemon and provider diagnostics are available in Settings → Diagnostics.")
                                    root.settingsRequested("diagnostics")
                                }
                                HoverToolTip { text: qsTr("Inspect daemon and provider status") }
                            }
                            Item { Layout.fillWidth: true }
                        }

                        // "Why?" disclosure (plan D10): reason copy + diagnostics,
                        // inside the bounded body so it can never be clipped to 0.
                        ColumnLayout {
                            objectName: "albumSourcesWhy"
                            visible: root.whyVisible
                            Layout.fillWidth: true
                            spacing: 2
                            Accessible.role: Accessible.StaticText
                            Accessible.name: qsTr("Diagnostic details for the album source check")

                            Button {
                                objectName: "albumSourcesWhyToggle"
                                focusPolicy: Qt.StrongFocus
                                flat: true
                                text: root.whyExpanded ? qsTr("Hide Why?") : qsTr("Why?")
                                Accessible.name: qsTr("Why no sources were found")
                                onClicked: root.toggleWhy()
                                HoverToolTip { text: qsTr("Show diagnostic details for this result") }
                            }
                            ColumnLayout {
                                objectName: "albumSourcesWhyDetails"
                                visible: root.whyExpanded
                                Layout.fillWidth: true
                                spacing: 2

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Reason: %1").arg(root.emptyReason.length > 0 ? root.emptyReason : qsTr("unknown"))
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.dialogState === "empty" || root.dialogState === "timed_out"
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: root.emptyReasonDetail()
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.dialogState === "empty" || root.dialogState === "timed_out"
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("External mode: %1. %2")
                                              .arg(root.externalMode.length > 0 ? root.externalMode : qsTr("unknown"))
                                              .arg(root.providersReported ? qsTr("%1 providers configured.").arg(root.externalProvidersAvailable) : qsTr("Provider count unavailable."))
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.providersReported || root.externalMode.length > 0
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: root.budgetText
                                    color: root.budgetAtLimit ? Theme.statusWarning : Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.budgetLimit > 0
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("peerpolisd is offline.")
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                    visible: root.daemonOfflineEffective
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Warnings: %1").arg(root.warningsDetailText())
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.warningCount > 0
                                }
                                Repeater {
                                    objectName: "albumSourcesRepeater"
                                    model: root.providerErrors
                                    delegate: Label {
                                        required property var modelData
                                        required property int index
                                        Layout.fillWidth: true
                                        text: root.providerErrorDetail(modelData)
                                        color: Theme.statusWarning
                                        font.pixelSize: Theme.fontXs
                                        wrapMode: Text.Wrap
                                    }
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Error code: %1").arg(root.errorCode)
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                    visible: root.errorCode.length > 0
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("No additional diagnostics were reported.")
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                    visible: !root.whyHasDetails
                                }
                            }
                        }

                        Item { Layout.fillHeight: true }
                    }
                }
            }

            // ---- Footer (fixed 72; buttons wrap at narrow widths) ---------
            ColumnLayout {
                id: footerArea
                Layout.fillWidth: true
                implicitHeight: 72
                Layout.preferredHeight: 72
                Layout.leftMargin: 14
                Layout.rightMargin: 14
                Layout.topMargin: 2
                Layout.bottomMargin: 4
                spacing: 2

                Rectangle {
                    id: discogScopePanel
                    objectName: "albumSourcesDiscographyScopePanel"
                    Layout.fillWidth: true
                    implicitHeight: discogScopeCol.implicitHeight + 12
                    radius: Theme.radiusSm
                    color: Theme.bgSurface
                    border.width: 1
                    border.color: Theme.borderSubtle
                    visible: {
                        var source = root.selectedSource()
                        return root.listStateActive && !!source && source.is_discography === true
                    }

                    ButtonGroup { id: discogScopeGroup }

                    ColumnLayout {
                        id: discogScopeCol
                        anchors.fill: parent
                        anchors.margins: 6
                        spacing: 2

                        Label {
                            Layout.fillWidth: true
                            text: {
                                var source = root.selectedSource()
                                return qsTr("Discography source detected (%1 audio files)")
                                    .arg(Number(source ? (source.audio_file_count || 0) : 0))
                            }
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            elide: Text.ElideRight
                        }

                        RadioButton {
                            id: scopeCurrentRadio
                            objectName: "albumSourcesScopeCurrentAlbum"
                            ButtonGroup.group: discogScopeGroup
                            focusPolicy: Qt.StrongFocus
                            spacing: 6
                            padding: 0
                            implicitHeight: 22
                            checked: root.downloadScope !== "full_discography"
                            enabled: !root.referenceActive && !root.sourcesExpired
                            text: qsTr("Download only this album's tracks (ignore other files)")
                            Accessible.name: text
                            onToggled: if (checked) root.downloadScope = "current_album"
                            contentItem: Label {
                                text: scopeCurrentRadio.text
                                color: scopeCurrentRadio.enabled ? Theme.textSecondary : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                leftPadding: scopeCurrentRadio.indicator.width + scopeCurrentRadio.spacing
                                rightPadding: scopeCurrentRadio.rightPadding
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                            }
                        }

                        RadioButton {
                            id: scopeFullRadio
                            objectName: "albumSourcesScopeFullDiscography"
                            ButtonGroup.group: discogScopeGroup
                            focusPolicy: Qt.StrongFocus
                            spacing: 6
                            padding: 0
                            implicitHeight: 22
                            checked: root.downloadScope === "full_discography"
                            enabled: !root.referenceActive && !root.sourcesExpired
                            text: qsTr("Download full discography & link artist albums")
                            Accessible.name: text
                            onToggled: if (checked) root.downloadScope = "full_discography"
                            contentItem: Label {
                                text: scopeFullRadio.text
                                color: scopeFullRadio.enabled ? Theme.textSecondary : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                leftPadding: scopeFullRadio.indicator.width + scopeFullRadio.spacing
                                rightPadding: scopeFullRadio.rightPadding
                                verticalAlignment: Text.AlignVCenter
                                elide: Text.ElideRight
                            }
                        }
                    }
                }

                CheckBox {
                    id: fillCheck
                    objectName: "albumSourcesFillUnmatched"
                    focusPolicy: Qt.StrongFocus
                    spacing: 6
                    padding: 0
                    implicitHeight: 24
                    Accessible.name: text
                    Accessible.description: qsTr("Also fill missing tracks from other releases")
                    visible: {
                        var source = root.selectedSource()
                        return root.listStateActive && !!source
                                && root.sourceCoverageReliable(source)
                                && Number(source.unmatched_count || 0) > 0
                    }
                    enabled: !root.referenceActive && !root.sourcesExpired
                    text: qsTr("Fill missing tracks from other listed releases")
                    onToggled: root.fillUnmatched = checked
                    contentItem: Label {
                        text: fillCheck.text
                        color: fillCheck.enabled ? Theme.textSecondary : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        leftPadding: fillCheck.indicator.width + fillCheck.spacing
                        rightPadding: fillCheck.rightPadding
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                    }
                }

                Label {
                    objectName: "albumSourcesStatus"
                    visible: root.statusText.length > 0
                    Layout.fillWidth: true
                    text: root.statusText
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: root.narrowFooter ? 2 : (root.debridFooterVisible ? 5 : 4)
                    columnSpacing: Theme.spaceSm
                    rowSpacing: 2

                    Button {
                        id: openDownloadsBtn
                        objectName: "albumSourcesOpenDownloads"
                        focusPolicy: Qt.StrongFocus
                        visible: root.openDownloadsVisible
                        text: qsTr("Transfers")
                        Accessible.name: qsTr("Open downloads")
                        Layout.fillWidth: root.narrowFooter
                        onClicked: {
                            root.openDownloadsRequested()
                            root.close()
                        }
                        Component.onCompleted: root.openDownloadsButtonItem = openDownloadsBtn
                        HoverToolTip {
                            text: qsTr("Open the Downloads view")
                            shortcut: Shortcuts.label("openTransfers")
                        }
                    }
                    Item {
                        visible: !root.narrowFooter
                        Layout.fillWidth: true
                    }
                    // UI M92: dedicated Debrid download action beside the primary
                    // button, offered for every Debrid-eligible v1 torrent across
                    // cached / not_cached / unknown / rate_limited / provider_unsupported.
                    Button {
                        id: albumSourcesDownloadDebridBtn
                        objectName: "albumSourcesDownloadDebrid"
                        focusPolicy: Qt.StrongFocus
                        Layout.fillWidth: true
                        visible: root.debridFooterVisible
                        text: root.debridFooterText()
                        Accessible.name: qsTr("Download the album via Debrid")
                        Accessible.description: root.debridFooterDescription()
                        enabled: root.debridFooterEnabled()
                        onClicked: root.downloadViaDebrid()
                        contentItem: RowLayout {
                            spacing: 4
                            Icon {
                                name: "cloud_download"
                                size: Theme.iconSm
                                color: albumSourcesDownloadDebridBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            }
                            Label {
                                Layout.fillWidth: true
                                text: albumSourcesDownloadDebridBtn.text
                                color: albumSourcesDownloadDebridBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                        }
                        HoverToolTip {
                            text: {
                                var source = root.selectedSource()
                                var cloud = source ? String(source.debrid_cloud_status || "") : ""
                                if (cloud === "queued" || cloud === "downloading")
                                    return qsTr("Already caching on Debrid — follow the progress in Transfers")
                                if (source && root.debridIsCached(source))
                                    return qsTr("Downloads the matched tracks through your Debrid provider immediately")
                                return qsTr("Caches the release on Debrid, then downloads it to this device automatically")
                            }
                        }
                    }
                    Button {
                        id: closeBtn
                        objectName: "albumSourcesClose"
                        focusPolicy: Qt.StrongFocus
                        Layout.alignment: Qt.AlignRight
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
                        Layout.fillWidth: true
                        Layout.columnSpan: root.narrowFooter ? 2 : 1
                        // UI M92: when the Debrid action is also offered on a
                        // seeded torrent, name the BitTorrent delivery explicitly
                        // so the two adjacent buttons are never ambiguous.
                        text: {
                            var source = root.selectedSource()
                            if (source && root.debridFooterVisible && Number(source.seeders || 0) > 0)
                                return qsTr("Download via BitTorrent")
                            return qsTr("Download Selected Source")
                        }
                        Accessible.name: {
                            var source = root.selectedSource()
                            if (source && root.debridFooterVisible && Number(source.seeders || 0) > 0)
                                return qsTr("Download via BitTorrent")
                            return qsTr("Download selected source")
                        }
                        enabled: root.canDownload(root.selectedSource())
                        onClicked: root.downloadSelectedWithMode(root.primaryDeliveryMode())
                        HoverToolTip {
                            text: root.downloadBlockedReason(root.selectedSource()).length > 0
                                ? root.downloadBlockedReason(root.selectedSource())
                                : qsTr("Download the selected release")
                        }
                    }
                }
            }
        }
    }
}
