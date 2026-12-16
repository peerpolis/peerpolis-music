import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: transfersView

    // UI Milestone 61: the former Downloads view is the P2P Transfers surface.
    // Every row carries a direction ("down"/"up"); uploads come from the daemon's
    // active_swarms aggregates and stay read-only here — this view never starts,
    // stops or limits a transfer on its own.
    property string activeTab: "active"
    property var rows: []
    property var counts: ({})
    property var storage: ({})
    property var bandwidth: ({})
    property bool loading: false
    property string errorText: ""
    // UI M74: the failing action and its redacted context, so the error banner
    // can jump to the diagnostics surface instead of being a dead red string.
    property var errorContext: ({})
    readonly property bool errorHasContext: !!(errorContext && errorContext.source)

    function sanitizeTransferError(text) {
        var out = String(text || "")
        out = out.replace(/https?:\/\/[^\s"']+/gi, "[redacted-url]")
        out = out.replace(/((?:api[_-]?key|apikey|token|secret|password)\s*[=:]\s*)[^\s&,;]+/gi, "$1[redacted]")
        out = out.replace(/Bearer\s+[A-Za-z0-9._-]+/gi, "Bearer [redacted]")
        if (out.length > 400) out = out.slice(0, 397) + "…"
        return out
    }

    function showTransferFailure(message, context) {
        errorText = sanitizeTransferError(message)
        errorContext = context && context.source ? context : ({})
    }
    property string query: ""
    property string sort: "date_desc"
    // UI Milestone 27: unified library pin kinds and canonical paths.
    property string pinKindFilter: "all" // "all" | "deliberate" | "auto_cache" | "prefetch"
    property bool scanBusy: false
    property string expandedId: ""
    property var expandedItems: []
    property bool itemsLoading: false
    property string expandedUnavailableReason: ""
    property string removeArmedId: ""
    property string removeArmedKind: ""
    property string reqListId: ""
    property string reqStatsId: ""
    property string reqItemsId: ""
    property string reqPlayId: ""
    property string reqScanId: ""
    property string reqMirrorReconcileId: ""
    property string reqCacheId: ""
    property bool cacheBusy: false
    property bool dirty: false
    property int refreshGeneration: 0
    // UI Milestone 55: discography batches & linked album status.
    property var discographyBatches: []
    property var discographyCounts: ({})
    property string expandedBatchId: ""
    property var expandedBatchLinks: []
    property bool batchLinksLoading: false
    property string reqDiscogListId: ""
    property string reqDiscogStatusId: ""
    property string reqDiscogClearId: ""
    // UI Milestone 61: per-transfer detail sheet (aggregates + Core M32 peers).
    property var detailRow: ({})

    signal activeCountChanged(int count)
    signal playOfflineRequested(var tracks)
    signal openSettingsRequested()
    signal openDiagnosticsRequested(var context)
    signal openAlbumRequested(string mbid)

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    objectName: "transfersView"

    // Client-side pin-kind filter: rows keep every field the daemon reports; the
    // filter only decides which rows are laid out (UI Milestone 27, SPEC §8).
    readonly property var filteredRows: {
        if (pinKindFilter === "all") return rows
        var out = []
        for (var i = 0; i < rows.length; ++i) {
            if (rowMatchesPinKind(rows[i])) out.push(rows[i])
        }
        return out
    }

    function tabRows(tab) {
        return rows
    }

    function refresh() {
        if (!hasBridge || !coreBridge.coreConnected) return
        refreshGeneration += 1
        loading = rows.length === 0
        reqListId = coreBridge.callAsyncParams("transfers.list", {
            tab: activeTab, query: query, sort: sort, limit: 50
        })
        reqStatsId = coreBridge.callAsyncParams("transfers.stats", {})
        if (expandedId.length > 0) {
            reqItemsId = coreBridge.callAsyncParams("transfers.items", {
                download_id: expandedId, offset: 0, limit: 100
            })
        }
        reqDiscogListId = coreBridge.callAsyncParams("discography.list", { limit: 50 })
        if (expandedBatchId.length > 0) {
            reqDiscogStatusId = coreBridge.callAsyncParams("discography.status", { batch_id: expandedBatchId })
        }
    }

    function refreshStats() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqStatsId = coreBridge.callAsyncParams("transfers.stats", {})
    }

    function leaveView() {
        refreshGeneration += 1
        dirty = false
    }

    function switchTab(tab) {
        activeTab = tab
        expandedId = ""
        expandedItems = []
        expandedUnavailableReason = ""
        itemsLoading = false
        reqItemsId = ""
        refresh()
    }

    function rowById(id) {
        for (var i = 0; i < rows.length; ++i) {
            if (String(rows[i].download_id || "") === String(id)) return rows[i]
        }
        return null
    }

    function toggleExpand(row) {
        if (!row) return
        var id = String(row.download_id || "")
        if (expandedId === id) {
            expandedId = ""
            expandedItems = []
            expandedUnavailableReason = ""
            itemsLoading = false
            reqItemsId = ""
            return
        }
        expandedId = id
        expandedItems = row.items ? row.items : []
        expandedUnavailableReason = row.track_list_reason ? String(row.track_list_reason) : ""
        itemsLoading = true
        reqItemsId = coreBridge.callAsyncParams("transfers.items", {
            download_id: id, offset: 0, limit: 100
        })
    }

    function cancelRow(row) {
        if (!row) return
        if (String(row.download_id || "").indexOf("archive:") === 0) {
            coreBridge.callAsyncParams("archive.cancel", { job_id: String(row.download_id || "").substring(8) })
        } else if (String(row.download_id || "").indexOf("youtube:") === 0) {
            coreBridge.callAsyncParams("youtube.job.cancel", { job_id: String(row.download_id || "").substring(8) })
        } else if (String(row.download_id || "").indexOf("cloud:") === 0) {
            coreBridge.callAsyncParams("debrid.cloud.cancel", { job_id: String(row.cloud_job_id || "") })
        } else if (String(row.download_id || "").indexOf("transfer:") === 0) {
            coreBridge.callAsyncParams("transfers.close", { transfer_id: String(row.transfer_id || "") })
        } else if (String(row.download_id || "").indexOf("auto:") === 0) {
            coreBridge.callAsyncParams("cache.album.cancel", { album_key: String(row.scope_key || "").replace("auto:", "") })
        } else {
            coreBridge.callAsyncParams("offline.cancel", {
                scope_type: String(row.scope_type || ""), scope_id: String(row.scope_id || "")
            })
        }
    }

    function pauseRow(row) {
        if (!row) return
        coreBridge.callAsyncParams("offline.pause", { scope_type: row.scope_type, scope_id: row.scope_id })
    }

    function resumeRow(row) {
        if (!row) return
        coreBridge.callAsyncParams("offline.resume", {
            scope_type: row.scope_type, scope_id: row.scope_id, download_id: row.download_id
        })
    }

    function retryRow(row) {
        if (!row) return
        if (String(row.download_id || "").indexOf("archive:") === 0) {
            coreBridge.callAsyncParams("archive.retry", { job_id: String(row.download_id || "").substring(8) })
            return
        }
        if (String(row.download_id || "").indexOf("youtube:") === 0) {
            coreBridge.callAsyncParams("youtube.job.retry", { job_id: String(row.download_id || "").substring(8) })
            return
        }
        coreBridge.callAsyncParams("transfers.retry", {
            download_id: row.download_id,
            mode: Number(row.unmatched_tracks || 0) > 0 ? "missing" : "failed"
        })
    }

    function verifyRow(row) {
        if (!row) return
        coreBridge.callAsyncParams("transfers.verify", { download_id: row.download_id })
    }

    function cacheOnDebrid(row) {
        if (!row || cacheBusy) return
        var mappingID = String(row.debrid_map_id || "")
        if (mappingID.length === 0) return
        cacheBusy = true
        reqCacheId = coreBridge.callAsyncParams("debrid.cloud.submit", { mapping_id: mappingID })
    }

    function debridMapStatus(row) {
        if (!row) return ""
        switch (String(row.debrid_map_state || "")) {
        case "pending": return qsTr("Waiting to cache on Debrid…")
        case "submitted": return qsTr("Caching on Debrid…")
        case "cached": return qsTr("Cached on Debrid")
        case "failed": return qsTr("Could not cache on Debrid")
        case "stale": return qsTr("No longer cached on Debrid")
        case "canceled": return qsTr("Caching on Debrid was canceled")
        default: return ""
        }
    }

    function armRemove(row) {
        if (!row) return
        removeArmedId = String(row.download_id || "")
        removeArmedKind = String(row.kind || "")
        removeConfirm.open()
    }

    function confirmRemove() {
        if (removeArmedId.length === 0) return
        if (removeArmedId.indexOf("archive:") === 0) {
            coreBridge.callAsyncParams("archive.remove", { job_id: removeArmedId.substring(8) })
        } else if (removeArmedId.indexOf("youtube:") === 0) {
            coreBridge.callAsyncParams("youtube.download.remove", { job_id: removeArmedId.substring(8) })
        } else {
            coreBridge.callAsyncParams("transfers.removeOffline", { download_id: removeArmedId, confirm: true })
        }
        removeConfirm.close()
        removeArmedId = ""
        removeArmedKind = ""
    }

    function playRow(row) {
        if (!row) return
        if (String(row.download_id || "").indexOf("legacy:") === 0) {
            var key = String(row.scope_key || "")
            var parts = key.split(":")
            if (parts.length >= 2) {
                reqPlayId = coreBridge.callAsyncParams("offline.list", { scope_type: parts[0], scope_id: parts.slice(1).join(":") })
            }
        } else {
            reqPlayId = coreBridge.callAsyncParams("offline.list", { scope_type: row.scope_type, scope_id: row.scope_id })
        }
    }

    function bulk(action) {
        if (action === "cancel_all") {
            coreBridge.callAsyncParams("transfers.bulk", { action: "cancel_all" })
        } else if (action === "retry_all") {
            coreBridge.callAsyncParams("transfers.bulk", { action: "retry_all_failed" })
        } else if (action === "clear") {
            clearConfirm.open()
        }
    }

    function countFor(tab) {
        if (tab === "discographies") return Number((discographyCounts && discographyCounts.total) || 0)
        if (!counts) return 0
        if (tab === "active") return Number(counts.active_tab || 0)
        if (tab === "completed") return Number(counts.completed_tab || 0)
        return Number(counts.failed_tab || 0)
    }

    function toggleBatchExpand(batch) {
        if (!batch) return
        var id = String(batch.batch_id || "")
        if (expandedBatchId === id) {
            expandedBatchId = ""
            expandedBatchLinks = []
            batchLinksLoading = false
            reqDiscogStatusId = ""
            return
        }
        expandedBatchId = id
        expandedBatchLinks = []
        batchLinksLoading = true
        reqDiscogStatusId = coreBridge.callAsyncParams("discography.status", { batch_id: id })
    }

    function clearFinishedDiscographies() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqDiscogClearId = coreBridge.callAsyncParams("discography.clearFinished", {})
    }

    function stateLabel(state) {
        switch (String(state || "")) {
        case "active": return qsTr("Downloading")
        case "paused": return qsTr("Paused")
        case "completed": return qsTr("Completed")
        case "partial": return qsTr("Partial")
        case "canceled": return qsTr("Canceled")
        case "failed": return qsTr("Failed")
        case "interrupted": return qsTr("Interrupted")
        case "queued": return qsTr("Queued")
        case "downloading": return qsTr("Downloading")
        case "ready": return qsTr("Cached on Debrid")
        case "pinned": return qsTr("Downloaded")
        case "pending": return qsTr("Pending")
        case "unmatched": return qsTr("Not in release")
        case "matched": return qsTr("Matched")
        case "seeding": return qsTr("Seeding")
        default: return String(state || "")
        }
    }

    function rowStateLabel(row) {
        if (!row) return ""
        if (String(row.kind || "") === "cloud_cache") {
            var st = String(row.state || "")
            var ho = String(row.handoff_state || "")
            if (st === "queued") return qsTr("Queued on Debrid")
            if (st === "downloading") return qsTr("Caching on Debrid")
            if (st === "ready") {
                if (ho === "queued") return qsTr("Preparing download")
                if (ho === "running") return qsTr("Downloading to device")
                if (ho === "error") return qsTr("Download failed")
                if (ho === "canceled") return qsTr("Canceled")
                return qsTr("Cached on Debrid")
            }
            if (st === "error") return qsTr("Failed")
            if (st === "canceled") return qsTr("Canceled")
        }
        return stateLabel(row.state)
    }

    function isRowActive(row) {
        if (!row) return false
        // UI M62: the Go classifier is authoritative when present. Available offline
        // and finished content is never "active", even if a stale state says otherwise.
        var cls = String(row.transfer_class || "")
        if (cls === "available" || cls === "completed" || cls === "failed") return false
        if (cls === "active" || cls === "queued" || cls === "paused" || cls === "seeding") return true
        var st = String(row.state || "")
        if (st === "active" || st === "paused" || st === "queued" || st === "downloading"
                || st === "running" || st === "seeding") {
            return true
        }
        if (String(row.kind || "") === "cloud_cache" && st === "ready") {
            var ho = String(row.handoff_state || "")
            return ho === "queued" || ho === "running"
        }
        return false
    }

    function isUploadRow(row) {
        return !!row && String(row.direction || "") === "up"
    }

    function directionName(row) {
        return isUploadRow(row) ? qsTr("Upload") : qsTr("Download")
    }

    function directionGlyph(row) {
        return isUploadRow(row) ? "↑" : "↓"
    }

    function rateText(row) {
        if (!row) return ""
        var bps = Number(row.rate_bps || 0)
        if (bps <= 0) return ""
        var formatted = hasBridge ? coreBridge.formatBytes(bps) : String(bps)
        return directionGlyph(row) + " " + formatted + "/s"
    }

    function peersText(row) {
        if (!row) return ""
        var peers = Number(row.peers || 0)
        var seeders = Number(row.seeders || 0)
        if (!isUploadRow(row) && peers === 0 && seeders === 0) return ""
        return qsTr("%1 peers · %2 seeders").arg(peers).arg(seeders)
    }

    // Zero-peer seeding is a real state, never "idle": say what is happening.
    function seedingWaitText(row) {
        if (!isUploadRow(row) || Number(row.peers || 0) > 0) return ""
        return qsTr("Seeding — waiting for peers")
    }

    function sourceText(row) {
        if (!row) return ""
        var labels = row.source_labels
        if (!labels || labels.length === 0) return String(row.source_label || "")
        return labels.join(" · ")
    }

    function openDetail(row) {
        detailRow = row || ({})
        transferDetail.openFor(detailRow)
    }

    function cloudDetailText(row) {
        if (!row || String(row.kind || "") !== "cloud_cache") return ""
        var st = String(row.state || "")
        var ho = String(row.handoff_state || "")
        if (st === "ready") {
            if (ho === "queued") return qsTr("Cached on Debrid; queued to download to this device…")
            if (ho === "running") return qsTr("Cached on Debrid; downloading to this device…")
            if (ho === "error") return qsTr("Cached on Debrid, but the local download failed.")
            if (ho === "canceled") return qsTr("Cached on Debrid; local download was canceled.")
        }
        switch (String(row.wait_reason || "")) {
        case "slot": return qsTr("Waiting for a Debrid cache slot…")
        case "backoff": return qsTr("Provider busy; retrying shortly…")
        case "awaiting_metadata": return qsTr("Waiting for torrent metadata…")
        case "stalled": return qsTr("Torrent appears stalled on the provider…")
        case "provider_auth": return qsTr("Provider authentication failed; check Settings.")
        case "account_expired": return qsTr("Debrid account expired or inactive.")
        case "daemon_offline": return qsTr("Waiting for peerpolisd to connect…")
        case "daemon_unsupported": return qsTr("This peerpolisd build cannot inspect torrents.")
        default: return ""
        }
    }

    function isDownloadedTrackState(state) {
        var st = String(state || "").toLowerCase()
        return st === "pinned" || st === "completed" || st === "ready" || st === "imported"
    }

    function trackPinKind(item) {
        if (!item || !isDownloadedTrackState(item.state)) return ""
        return String(item.pin_kind || "")
    }

    function rowPinKind(row) {
        if (!row) return ""
        var st = String(row.state || "").toLowerCase()
        if (st === "completed" || st === "partial" || st === "ready" || st === "imported"
                || Number(row.completed_tracks || 0) > 0) {
            return String(row.pin_kind || "")
        }
        return ""
    }

    function pinKindOf(row) {
        return rowPinKind(row)
    }

    function pinKindLabel(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Downloaded")
        case "auto_cache": return qsTr("Auto-cache")
        case "prefetch": return qsTr("Prefetch")
        default: return ""
        }
    }

    function pinKindHint(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Saved offline on purpose; it stays until you remove it")
        case "auto_cache": return qsTr("Cached automatically in the background; it can be evicted for space")
        case "prefetch": return qsTr("Prefetched ahead of playback; it can be evicted for space")
        default: return ""
        }
    }

    function provenanceLabel(prov) {
        switch (String(prov || "")) {
        case "mirror": return qsTr("Mirrored locally")
        case "daemon_library": return qsTr("Daemon library")
        case "legacy_offline": return qsTr("Legacy folder")
        default: return ""
        }
    }

    function provenanceHint(prov) {
        switch (String(prov || "")) {
        case "mirror": return qsTr("Saved in the local remote-daemon library mirror on this device")
        case "daemon_library": return qsTr("Stored directly in the co-located peerpolisd content library with zero client copy")
        case "legacy_offline": return qsTr("Stored in the deprecated per-device offline folder")
        default: return ""
        }
    }

    function isMirrorProvenance(row) {
        return !!row && String(row.storage_provenance || "") === "mirror"
    }

    function rowMatchesPinKind(row) {
        if (pinKindFilter === "all") return true
        return pinKindOf(row) === pinKindFilter
    }

    function locateInLibrary() {
        if (!hasBridge || !coreBridge.coreConnected || scanBusy) return
        scanBusy = true
        reqScanId = coreBridge.callAsyncParams("library.scan", { dry_run: false })
        if (reqScanId.length === 0) scanBusy = false
    }

    function locateItem(row) {
        if (!hasBridge || !coreBridge.coreConnected || scanBusy) return
        scanBusy = true
        if (isMirrorProvenance(row)) {
            reqMirrorReconcileId = coreBridge.callAsyncParams("library.mirror.reconcile", { dry_run: false })
            if (reqMirrorReconcileId.length === 0) scanBusy = false
        } else {
            reqScanId = coreBridge.callAsyncParams("library.scan", { dry_run: false })
            if (reqScanId.length === 0) scanBusy = false
        }
    }

    // Explicit user action only: a missing canonical copy is never re-downloaded silently.
    function downloadAgain(row) {
        if (!row) return
        var id = String(row.download_id || "")
        if (id.length === 0) return
        coreBridge.callAsyncParams("transfers.retry", { download_id: id, mode: "missing" })
    }

    Connections {
        target: hasBridge ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "transfers.list" && requestId === transfersView.reqListId) {
                transfersView.loading = false
                if (!ok) {
                    transfersView.errorText = error || qsTr("Could not load transfers.")
                    return
                }
                transfersView.errorText = ""
                transfersView.rows = data && data.rows ? data.rows : []
                transfersView.counts = data && data.counts ? data.counts : ({})
                transfersView.storage = data && data.storage ? data.storage : ({})
                transfersView.bandwidth = data && data.bandwidth ? data.bandwidth : ({})
                var active = transfersView.countFor("active")
                transfersView.activeCountChanged(active)
                return
            }
            if (method === "transfers.stats" && requestId === transfersView.reqStatsId) {
                if (ok && data) {
                    // The list payload is authoritative for rows, counts and both
                    // directions on this surface; stats only refreshes storage.
                    transfersView.storage = data.storage ? data.storage : transfersView.storage
                }
                return
            }
            if (method === "transfers.items" && requestId === transfersView.reqItemsId) {
                transfersView.itemsLoading = false
                if (ok && data) {
                    transfersView.expandedItems = data.items ? data.items : []
                    transfersView.expandedUnavailableReason = data.track_list_reason ? String(data.track_list_reason) : ""
                } else if (!ok && transfersView.expandedItems.length === 0) {
                    transfersView.expandedUnavailableReason = qsTr("Track list unavailable for this download.")
                }
                return
            }
            if (method === "offline.list" && requestId === transfersView.reqPlayId) {
                if (!ok || !data || !data.pins) return
                var playable = []
                var pins = data.pins
                for (var i = 0; i < pins.length; ++i) {
                    var p = pins[i]
                    // UI M75: the core no longer serializes local paths; a
                    // playable pin is reported through file_present instead.
                    if (p.status !== "pinned" || !p.file_present) continue
                    playable.push({
                        recording_mbid: p.recording_mbid || "",
                        track_key: p.track_key || "",
                        title: p.title || "",
                        artist_name: p.artist || "",
                        album_title: p.album || "",
                        duration_ms: 0
                    })
                }
                if (playable.length > 0) transfersView.playOfflineRequested(playable)
                return
            }
            if (method === "library.scan" && requestId === transfersView.reqScanId) {
                transfersView.reqScanId = ""
                transfersView.scanBusy = false
                if (ok && data) {
                    var reattached = Number(data.reattached || 0)
                    var stillMissing = Number(data.missing || 0)
                    ToastService.show(reattached > 0
                        ? qsTr("Library scan reattached %1 item(s). %2 still missing.").arg(reattached).arg(stillMissing)
                        : qsTr("Library scan finished; %1 item(s) still missing.").arg(stillMissing), "info")
                } else if (!ok) {
                    ToastService.show(error || qsTr("Library scan failed."), "error")
                }
                transfersView.refresh()
                return
            }
            if (method === "library.mirror.reconcile" && requestId === transfersView.reqMirrorReconcileId) {
                transfersView.reqMirrorReconcileId = ""
                transfersView.scanBusy = false
                if (ok && data) {
                    var mirrorReattached = Number(data.reattached || 0)
                    var mirrorMissing = Number(data.missing || 0)
                    ToastService.show(mirrorReattached > 0
                        ? qsTr("Mirror reconcile reattached %1 item(s). %2 still missing.").arg(mirrorReattached).arg(mirrorMissing)
                        : qsTr("Mirror reconcile finished; %1 item(s) still missing.").arg(mirrorMissing), "info")
                } else if (!ok) {
                    ToastService.show(error || qsTr("Mirror reconcile failed."), "error")
                }
                transfersView.refresh()
                return
            }
            if (method === "debrid.cloud.submit" && requestId === transfersView.reqCacheId) {
                transfersView.reqCacheId = ""
                transfersView.cacheBusy = false
                if (ok) {
                    ToastService.show(qsTr("Caching on Debrid…"), "info")
                } else {
                    var cacheError = error || qsTr("Could not cache on Debrid.")
                    transfersView.showTransferFailure(cacheError, {
                        source: "debrid_cache",
                        provider: data && data.provider_id ? String(data.provider_id) : "",
                        transfer_id: data && data.info_hash ? String(data.info_hash) : ""
                    })
                    ToastService.show(cacheError, "error")
                }
                transfersView.refresh()
                return
            }
            if (method === "discography.list" && requestId === transfersView.reqDiscogListId) {
                if (ok && data) {
                    transfersView.discographyBatches = data.batches ? data.batches : []
                    transfersView.discographyCounts = data.counts ? data.counts : ({})
                }
                return
            }
            if (method === "discography.status" && requestId === transfersView.reqDiscogStatusId) {
                transfersView.batchLinksLoading = false
                if (ok && data) {
                    transfersView.expandedBatchLinks = data.links ? data.links : []
                }
                return
            }
            if (method === "discography.clearFinished" && requestId === transfersView.reqDiscogClearId) {
                if (ok && data) {
                    transfersView.discographyBatches = data.batches ? data.batches : []
                    transfersView.discographyCounts = data.counts ? data.counts : ({})
                    transfersView.expandedBatchId = ""
                    transfersView.expandedBatchLinks = []
                    ToastService.show(qsTr("Finished discography batches cleared."), "info")
                }
                return
            }
            if (method === "transfers.retry" || method === "transfers.trackAction" ||
                method === "transfers.verify" || method === "transfers.removeOffline" ||
                method === "transfers.clearHistory" || method === "transfers.bulk" ||
                method === "offline.cancel" || method === "offline.pause" ||
                method === "offline.resume" || method === "debrid.cloud.cancel" ||
                method === "debrid.cloud.delete") {
                if ((method === "transfers.retry" || method === "transfers.trackAction") && ok && data && data.started === false) {
                    ToastService.show(data.message || qsTr("Nothing to retry."), "info")
                } else if (method === "transfers.trackAction" && !ok) {
                    ToastService.show(error || qsTr("Track action failed."), "error")
                }
                transfersView.refresh()
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "offline.updated" || eventType === "downloads.updated" ||
                eventType === "debrid.cloud.updated" || eventType === "transfers.updated" ||
                eventType === "library.mirror.updated" || eventType === "discography.updated") {
                transfersView.dirty = true
                refreshDebounce.restart()
            }
        }
    }

    Timer {
        id: refreshDebounce
        interval: 600
        repeat: false
        onTriggered: if (transfersView.visible) transfersView.refresh()
    }

    Component.onCompleted: refresh()

    ColumnLayout {
        anchors.fill: parent
        spacing: 0

        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            spacing: 8

            RowLayout {
                Layout.fillWidth: true
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Transfers")
                    objectName: "transfersTitle"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }
                Button {
                    objectName: "downloadsSettingsButton"
                    text: qsTr("Storage settings")
                    HoverToolTip { text: qsTr("Open storage and download folder settings") }
                    onClicked: transfersView.openSettingsRequested()
                }
            }

            Rectangle {
                Layout.fillWidth: true
                implicitHeight: storageCol.implicitHeight + 12
                radius: Theme.radiusSm
                color: Theme.bgSurface
                border.color: Theme.borderSubtle
                border.width: 1
                ColumnLayout {
                    id: storageCol
                    anchors.fill: parent
                    anchors.margins: 8
                    spacing: 2
                    RowLayout {
                        Layout.fillWidth: true
                        Label {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            text: qsTr("Offline folder: %1").arg(String(transfersView.storage.offline_dir || ""))
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            elide: Text.ElideMiddle
                        }
                        Label {
                            Layout.minimumWidth: 0
                            text: qsTr("Used %1 • Free %2")
                                .arg(coreBridge ? coreBridge.formatBytes(Number(transfersView.storage.used_bytes || 0)) : "")
                                .arg(coreBridge ? coreBridge.formatBytes(Number(transfersView.storage.free_bytes || 0)) : "")
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            elide: Text.ElideRight
                        }
                        Label {
                            Layout.minimumWidth: 0
                            visible: Number(transfersView.storage.pins_outside_dir || 0) > 0
                            text: qsTr("%1 files outside the folder").arg(transfersView.storage.pins_outside_dir)
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            elide: Text.ElideRight
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Bandwidth: ↓ %1/s · ↑ %2/s")
                            .arg(coreBridge ? coreBridge.formatBytes(Number(transfersView.bandwidth.download_bps || 0)) : "")
                            .arg(coreBridge ? coreBridge.formatBytes(Number(transfersView.bandwidth.upload_bps || 0)) : "")
                        color: Theme.textMuted
                        font.pixelSize: 10
                    }
                }
            }

            Flow {
                Layout.fillWidth: true
                spacing: 6
                Repeater {
                    model: [
                        { id: "active", label: qsTr("Active") },
                        { id: "completed", label: qsTr("Completed") },
                        { id: "failed", label: qsTr("Failed & Canceled") },
                        { id: "discographies", label: qsTr("Discographies") }
                    ]
                    delegate: Button {
                        required property var modelData
                        objectName: "downloadsTab_" + modelData.id
                        text: modelData.label + " " + transfersView.countFor(modelData.id)
                        checkable: true
                        checked: transfersView.activeTab === modelData.id
                        onClicked: transfersView.switchTab(modelData.id)
                    }
                }
                TextField {
                    id: searchField
                    objectName: "downloadsSearch"
                    width: parent ? Math.min(200, parent.width) : 200
                    placeholderText: qsTr("Search transfers…")
                    Accessible.name: qsTr("Search transfers")
                    onTextChanged: {
                        transfersView.query = text
                        searchDebounce.restart()
                    }
                }
                ComboBox {
                    id: pinKindFilterBox
                    objectName: "downloadsPinKindFilter"
                    width: 140
                    model: [qsTr("All"), qsTr("Downloaded"), qsTr("Auto-cache"), qsTr("Prefetch")]
                    Accessible.name: qsTr("Filter transfers by pin kind")
                    Accessible.description: qsTr("Show only items saved offline as a deliberate download, an auto-cache, or a prefetch")
                    HoverToolTip { text: qsTr("Filter by how this item was saved offline") }
                    onActivated: {
                        var values = ["all", "deliberate", "auto_cache", "prefetch"]
                        transfersView.pinKindFilter = values[Math.max(0, Math.min(values.length - 1, index))]
                    }
                }
                ComboBox {
                    id: sortBox
                    objectName: "downloadsSort"
                    width: 130
                    model: [qsTr("Newest"), qsTr("Oldest"), qsTr("Largest"), qsTr("Smallest"), qsTr("Title")]
                    Accessible.name: qsTr("Sort transfers")
                    onActivated: {
                        var values = ["date_desc", "date_asc", "size_desc", "size_asc", "title_asc"]
                        transfersView.sort = values[Math.max(0, Math.min(values.length - 1, index))]
                        transfersView.refresh()
                    }
                }
            }

            Flow {
                Layout.fillWidth: true
                spacing: 6
                Button {
                    objectName: "downloadsCancelAll"
                    text: qsTr("Cancel All Active")
                    enabled: transfersView.activeTab === "active"
                    Accessible.description: qsTr("Partial files from stopped downloads are removed from this device")
                    HoverToolTip { text: qsTr("Stop every active download; partial files are removed") }
                    onClicked: transfersView.bulk("cancel_all")
                }
                Button {
                    objectName: "downloadsRetryAll"
                    text: qsTr("Retry All Failed")
                    enabled: transfersView.activeTab === "failed"
                    onClicked: transfersView.bulk("retry_all")
                }
                Button {
                    objectName: "downloadsClearFinished"
                    visible: transfersView.activeTab !== "discographies"
                    text: qsTr("Clear Finished History")
                    enabled: transfersView.activeTab !== "active"
                    Accessible.description: qsTr("Only the history list is cleared; downloaded files stay on disk")
                    HoverToolTip { text: qsTr("Remove finished and failed entries; files stay on disk") }
                    onClicked: transfersView.bulk("clear")
                }
                Button {
                    objectName: "downloadsDiscogClearFinished"
                    visible: transfersView.activeTab === "discographies"
                    text: qsTr("Clear Finished Batches")
                    enabled: transfersView.discographyBatches.length > 0
                    Accessible.description: qsTr("Only the finished discography batch history is cleared; downloaded files stay on disk")
                    HoverToolTip { text: qsTr("Clear completed and failed discography batches; active batches and files stay") }
                    onClicked: transfersView.clearFinishedDiscographies()
                }
            }
        }

        Rectangle { Layout.fillWidth: true; height: 1; color: Theme.borderSubtle }

        Label {
            objectName: "downloadsEmpty"
            visible: transfersView.activeTab !== "discographies" && !transfersView.loading && transfersView.filteredRows.length === 0
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            text: transfersView.rows.length > 0 && transfersView.pinKindFilter !== "all"
                ? qsTr("No transfers match this pin-kind filter.")
                : (transfersView.activeTab === "active" ? qsTr("No active transfers. Downloads, uploads (seeding), and Debrid or archive jobs will appear here.")
                    : (transfersView.activeTab === "completed" ? qsTr("Nothing downloaded or cached yet. Use Download Offline or Choose Source… on an album.")
                                                               : qsTr("No failed or canceled transfers.")))
            color: Theme.textMuted
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }
        Label {
            objectName: "downloadsDiscogEmpty"
            visible: transfersView.activeTab === "discographies" && transfersView.discographyBatches.length === 0
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            text: qsTr("No mapped discography downloads yet. Use Choose Source… on an album and pick Full Discography.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }
        ColumnLayout {
            objectName: "downloadsErrorBanner"
            visible: transfersView.errorText.length > 0
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            spacing: Theme.spaceXs

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Label {
                    id: transfersErrorLabel
                    objectName: "downloadsError"
                    Layout.fillWidth: true
                    text: transfersView.errorText
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                    Accessible.name: transfersView.errorHasContext
                        ? qsTr("Transfer error: %1. Open diagnostics for details.").arg(transfersView.errorText)
                        : qsTr("Transfer error: %1").arg(transfersView.errorText)
                    Accessible.role: transfersView.errorHasContext ? Accessible.Link : Accessible.StaticText
                    TapHandler {
                        enabled: transfersView.errorHasContext
                        onTapped: transfersView.openDiagnosticsRequested(transfersView.errorContext)
                    }
                }

                Button {
                    objectName: "downloadsErrorDiagnosticsButton"
                    visible: transfersView.errorHasContext
                    text: qsTr("Open diagnostics")
                    Accessible.name: qsTr("Open diagnostics for this transfer error")
                    HoverToolTip { text: qsTr("Show the relevant diagnostics and logs") }
                    onClicked: transfersView.openDiagnosticsRequested(transfersView.errorContext)
                }
            }

            Label {
                visible: transfersView.errorHasContext
                text: qsTr("Diagnostics is filtered to this transfer and provider; nothing is uploaded.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            contentWidth: availableWidth
            ColumnLayout {
                width: parent.width
                spacing: 6
                Repeater {
                    id: discogBatchRepeater
                    objectName: "downloadsDiscogRepeater"
                    model: transfersView.activeTab === "discographies" ? transfersView.discographyBatches : []
                    delegate: Rectangle {
                        id: discogCard
                        required property var modelData
                        objectName: "discogBatch_" + String(modelData.batch_id || "")
                        Layout.fillWidth: true
                        implicitHeight: discogCol.implicitHeight + 16
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: discogCol
                            anchors.fill: parent
                            anchors.margins: 8
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: String(modelData.release_title || qsTr("Discography"))
                                        + (modelData.artist_name ? " • " + String(modelData.artist_name) : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }
                                Label {
                                    text: transfersView.stateLabel(modelData.status)
                                    color: modelData.status === "completed"
                                        ? Theme.accent
                                        : (modelData.status === "failed" || modelData.status === "partial" ? Theme.statusWarning : Theme.textSecondary)
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("%1 linked albums · %2 matched tracks · %3 folders")
                                        .arg(Number(modelData.mapped_albums || 0))
                                        .arg(Number(modelData.mapped_tracks || 0))
                                        .arg(Number(modelData.total_clusters || 0))
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                                Button {
                                    objectName: "discogExpand_" + String(modelData.batch_id || "")
                                    text: transfersView.expandedBatchId === String(modelData.batch_id || "")
                                        ? qsTr("Hide Albums")
                                        : qsTr("Albums")
                                    Accessible.name: qsTr("Toggle linked artist albums for %1").arg(String(modelData.release_title || qsTr("discography")))
                                    HoverToolTip {
                                        text: transfersView.expandedBatchId === String(modelData.batch_id || "")
                                            ? qsTr("Hide the linked albums in this discography batch")
                                            : qsTr("Show the linked albums in this discography batch")
                                    }
                                    onClicked: transfersView.toggleBatchExpand(modelData)
                                }
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: transfersView.expandedBatchId === String(modelData.batch_id || "")
                                spacing: 4
                                Repeater {
                                    objectName: "discographyAlbumLinks"
                                    model: transfersView.expandedBatchLinks
                                    delegate: Rectangle {
                                        required property var modelData
                                        required property int index
                                        objectName: "discographyAlbumRow"
                                        Layout.fillWidth: true
                                        implicitHeight: linkRow.implicitHeight + 10
                                        radius: Theme.radiusSm
                                        color: Theme.bgSurface
                                        border.color: Theme.borderSubtle
                                        border.width: 1
                                        RowLayout {
                                            id: linkRow
                                            anchors.fill: parent
                                            anchors.margins: 5
                                            spacing: Theme.spaceSm
                                            ColumnLayout {
                                                Layout.fillWidth: true
                                                spacing: 1
                                                Label {
                                                    objectName: "discographyAlbumTitle"
                                                    Layout.fillWidth: true
                                                    text: String(modelData.album_title || qsTr("Album"))
                                                        + " (" + String(modelData.matched_tracks || 0) + "/" + String(modelData.total_tracks || 0) + ")"
                                                    color: Theme.textPrimary
                                                    font.pixelSize: Theme.fontXs
                                                    font.bold: true
                                                    elide: Text.ElideRight
                                                }
                                                Label {
                                                    visible: !!modelData.matched_folder && String(modelData.matched_folder).length > 0
                                                    Layout.fillWidth: true
                                                    text: String(modelData.matched_folder || "")
                                                    color: Theme.textMuted
                                                    font.pixelSize: 10
                                                    elide: Text.ElideMiddle
                                                }
                                            }
                                            Label {
                                                text: transfersView.stateLabel(modelData.state)
                                                color: modelData.state === "completed" ? Theme.accent : Theme.textSecondary
                                                font.pixelSize: 10
                                            }
                                            Button {
                                                objectName: "discogOpenAlbum_" + String(index)
                                                visible: !!modelData.album_mbid && String(modelData.album_mbid).length > 0
                                                text: qsTr("Open Album")
                                                Accessible.name: qsTr("Open album %1").arg(String(modelData.album_title || ""))
                                                onClicked: transfersView.openAlbumRequested(String(modelData.album_mbid || ""))
                                            }
                                            Button {
                                                objectName: "discogRetryAlbum_" + String(index)
                                                visible: !!modelData.download_id && String(modelData.download_id).length > 0
                                                    && (modelData.state === "failed" || modelData.state === "partial")
                                                text: qsTr("Retry")
                                                Accessible.name: qsTr("Retry failed tracks in %1").arg(String(modelData.album_title || ""))
                                                onClicked: coreBridge.callAsyncParams("transfers.retry", {
                                                    download_id: String(modelData.download_id || ""),
                                                    mode: "failed"
                                                })
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                Repeater {
                    id: rowsRepeater
                    objectName: "downloadsRepeater"
                    model: transfersView.activeTab === "discographies" ? [] : transfersView.filteredRows
                    delegate: Rectangle {
                        id: rowCard
                        required property var modelData
                        objectName: "downloadRow_" + String(modelData.download_id || "")
                        Accessible.role: Accessible.ListItem
                        Accessible.name: qsTr("%1, %2, %3")
                            .arg(String(modelData.title || qsTr("Untitled")))
                            .arg(transfersView.rowStateLabel(modelData))
                            .arg(transfersView.pinKindLabel(transfersView.rowPinKind(modelData)).length > 0
                                ? transfersView.pinKindLabel(transfersView.rowPinKind(modelData))
                                : (modelData.kind === "cloud_cache" ? qsTr("Debrid cache") : qsTr("offline copy")))
                        Layout.fillWidth: true
                        implicitHeight: rowCol.implicitHeight + 16
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: rowCol
                            anchors.fill: parent
                            anchors.margins: 8
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true
                                Rectangle {
                                    id: transferDirectionBadge
                                    objectName: "transferDirection_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property bool isUpload: transfersView.isUploadRow(modelData)
                                    readonly property string stateName: transfersView.directionName(modelData)
                                    readonly property string stateHint: isUpload
                                        ? qsTr("This transfer is uploading data to other peers")
                                        : qsTr("This transfer is downloading data from peers")
                                    implicitHeight: 20
                                    implicitWidth: directionBadgeLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: isUpload ? Theme.tintColor(Theme.accent, 0.18) : Theme.bgElevated
                                    border.color: isUpload ? Theme.accent : Theme.borderSubtle
                                    border.width: 1
                                    Label {
                                        id: directionBadgeLbl
                                        anchors.centerIn: parent
                                        text: transfersView.directionGlyph(modelData) + " " + transferDirectionBadge.stateName
                                        color: transferDirectionBadge.isUpload ? Theme.accent : Theme.textSecondary
                                        font.pixelSize: 9
                                        font.bold: true
                                    }
                                    HoverToolTip {
                                        text: transferDirectionBadge.stateHint
                                        tooltipEnabled: transferDirectionBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: transferDirectionBadge.stateName
                                    Accessible.description: transferDirectionBadge.stateHint
                                }
                                Label {
                                    objectName: "transferRowTitle_" + String(modelData.download_id || "")
                                    Layout.fillWidth: true
                                    text: String(modelData.title || qsTr("Download")) + (modelData.subtitle ? " • " + String(modelData.subtitle) : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }
                                Label {
                                    visible: !!modelData.source_label && String(modelData.source_label).length > 0
                                    text: String(modelData.source_label || "")
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                }
                                Label {
                                    text: transfersView.rowStateLabel(modelData)
                                    color: modelData.state === "failed" || modelData.state === "canceled" || modelData.state === "error" || modelData.handoff_state === "error" ? Theme.statusWarning : Theme.textSecondary
                                    font.pixelSize: 10
                                }
                                Label {
                                    id: transferRateLabel
                                    objectName: "transferRate_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property string stateName: transfersView.rateText(modelData)
                                    readonly property string stateHint: transfersView.isUploadRow(modelData)
                                        ? qsTr("Current upload rate for this swarm")
                                        : qsTr("Current download rate for this transfer")
                                    visible: stateName.length > 0
                                    text: stateName
                                    color: Theme.textSecondary
                                    font.pixelSize: 10
                                    HoverToolTip {
                                        text: transferRateLabel.stateHint
                                        tooltipEnabled: transferRateLabel.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: stateName
                                    Accessible.description: stateHint
                                }
                                Label {
                                    id: transferPeersLabel
                                    objectName: "transferPeers_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property string stateName: transfersView.peersText(modelData)
                                    readonly property string stateHint: transfersView.isUploadRow(modelData)
                                        ? qsTr("Connected peers and seeders that this device is uploading to or downloading from")
                                        : qsTr("Connected peers and seeders for this transfer")
                                    visible: stateName.length > 0
                                    text: stateName
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                    HoverToolTip {
                                        text: transferPeersLabel.stateHint
                                        tooltipEnabled: transferPeersLabel.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: stateName
                                    Accessible.description: stateHint
                                }
                                Label {
                                    visible: !!modelData.attempt_count && Number(modelData.attempt_count) > 1
                                    text: qsTr("attempt %1").arg(modelData.attempt_count)
                                    color: Theme.textMuted
                                    font.pixelSize: 9
                                }
                                Rectangle {
                                    id: downloadPinKindBadge
                                    objectName: "downloadPinKindBadge_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property string stateName: transfersView.pinKindLabel(transfersView.rowPinKind(modelData))
                                    readonly property string stateHint: transfersView.pinKindHint(transfersView.rowPinKind(modelData))
                                    visible: transfersView.pinKindLabel(transfersView.rowPinKind(modelData)).length > 0
                                    implicitHeight: 20
                                    implicitWidth: pinKindBadgeLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.accent, 0.18)
                                    border.color: Theme.accent
                                    border.width: 1
                                    Label {
                                        id: pinKindBadgeLbl
                                        anchors.centerIn: parent
                                        text: transfersView.pinKindLabel(transfersView.rowPinKind(modelData))
                                        color: Theme.accent
                                        font.pixelSize: 9
                                        font.bold: true
                                    }
                                    HoverToolTip {
                                        text: downloadPinKindBadge.stateHint
                                        tooltipEnabled: downloadPinKindBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: downloadPinKindBadge.stateName
                                    Accessible.description: downloadPinKindBadge.stateHint
                                }
                                Rectangle {
                                    id: downloadProvenanceBadge
                                    objectName: "downloadProvenanceBadge_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property string stateName: transfersView.provenanceLabel(modelData.storage_provenance)
                                    readonly property string stateHint: transfersView.provenanceHint(modelData.storage_provenance)
                                    visible: stateName.length > 0
                                    implicitHeight: 20
                                    implicitWidth: provenanceBadgeLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                    border.color: String(modelData.storage_provenance || "") === "legacy_offline" ? Theme.statusWarning : Theme.borderSubtle
                                    border.width: 1
                                    Label {
                                        id: provenanceBadgeLbl
                                        anchors.centerIn: parent
                                        text: downloadProvenanceBadge.stateName
                                        color: String(modelData.storage_provenance || "") === "legacy_offline" ? Theme.statusWarning : Theme.textSecondary
                                        font.pixelSize: 9
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                    HoverToolTip {
                                        text: downloadProvenanceBadge.stateHint
                                        tooltipEnabled: downloadProvenanceBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: downloadProvenanceBadge.stateName
                                    Accessible.description: downloadProvenanceBadge.stateHint
                                }
                                Rectangle {
                                    id: downloadMissingBadge
                                    objectName: "downloadMissingBadge_" + String(modelData.download_id || "")
                                    property bool hintStateBearing: true
                                    readonly property bool isMissing: String(modelData.library_state || "") === "missing"
                                    readonly property string stateName: isMissing ? qsTr("Missing") : qsTr("File present")
                                    readonly property string stateHint: isMissing
                                        ? qsTr("Missing file; Locate in library or Download again restores access")
                                        : qsTr("The file is present at its library path")
                                    visible: isMissing
                                    implicitHeight: 20
                                    implicitWidth: missingBadgeLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.statusWarning, 0.20)
                                    border.color: Theme.statusWarning
                                    border.width: 1
                                    Label {
                                        id: missingBadgeLbl
                                        anchors.centerIn: parent
                                        text: qsTr("Missing")
                                        color: Theme.statusWarning
                                        font.pixelSize: 9
                                        font.bold: true
                                    }
                                    HoverToolTip {
                                        text: downloadMissingBadge.stateHint
                                        tooltipEnabled: downloadMissingBadge.visible
                                    }
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: downloadMissingBadge.stateName
                                    Accessible.description: downloadMissingBadge.stateHint
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: Number(modelData.total_tracks || 0) > 0
                                text: qsTr("%1/%2 tracks%3")
                                    .arg(Number(modelData.completed_tracks || 0))
                                    .arg(Number(modelData.total_tracks || 0))
                                    .arg(Number(modelData.unmatched_tracks || 0) > 0 ? qsTr(" • %1 not in release").arg(modelData.unmatched_tracks) : "")
                                color: Theme.textSecondary
                                font.pixelSize: 10
                            }

                            ProgressBar {
                                Layout.fillWidth: true
                                visible: transfersView.isRowActive(modelData)
                                from: 0
                                to: 100
                                value: modelData.progress ? Number(modelData.progress.percent || 0) : Number(modelData.progress_percent || 0)
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: transfersView.cloudDetailText(modelData).length > 0
                                text: transfersView.cloudDetailText(modelData)
                                color: modelData.handoff_state === "error" ? Theme.statusWarning : Theme.textSecondary
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "transferSeedingWait_" + String(modelData.download_id || "")
                                Layout.fillWidth: true
                                visible: transfersView.seedingWaitText(modelData).length > 0
                                text: transfersView.seedingWaitText(modelData)
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "downloadCanonicalPath_" + String(modelData.download_id || "")
                                Layout.fillWidth: true
                                visible: String(modelData.canonical_path || "").length > 0
                                text: qsTr("Library: %1").arg(String(modelData.canonical_path || ""))
                                color: Theme.textMuted
                                font.pixelSize: 9
                                elide: Text.ElideMiddle
                            }

                            Label {
                                objectName: "downloadDebridMap_" + String(modelData.download_id || "")
                                visible: transfersView.debridMapStatus(modelData).length > 0
                                text: transfersView.debridMapStatus(modelData)
                                color: String(modelData.debrid_map_state || "") === "failed"
                                    ? Theme.statusError : Theme.accent
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 6
                                Button {
                                    objectName: "transferDetailButton_" + String(modelData.download_id || "")
                                    text: qsTr("Details")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Show transfer details")
                                    Accessible.description: qsTr("Opens aggregate rates, sources and the connected peer table for this transfer")
                                    HoverToolTip { text: qsTr("Open rates, sources and connected peers for this transfer") }
                                    onClicked: transfersView.openDetail(modelData)
                                }
                                Button {
                                    objectName: "uploadOpenAlbum_" + String(modelData.download_id || "")
                                    visible: transfersView.isUploadRow(modelData) && modelData.can_open_album === true
                                    text: qsTr("Open Album")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Open the album page for this seeded release")
                                    Accessible.description: qsTr("Opens the album identified for this upload; nothing is shared or changed")
                                    HoverToolTip { text: qsTr("Open the album page for this seeded release") }
                                    onClicked: transfersView.openAlbumRequested(String(modelData.album_mbid || ""))
                                }
                                Button {
                                    objectName: "downloadExpand_" + String(modelData.download_id || "")
                                    visible: Number(modelData.total_tracks || 0) > 0 || (modelData.items && modelData.items.length > 0) || modelData.kind === "cloud_cache"
                                    text: transfersView.expandedId === String(modelData.download_id || "") ? qsTr("Hide tracks") : qsTr("Tracks")
                                    implicitHeight: 24
                                    Accessible.name: transfersView.expandedId === String(modelData.download_id || "")
                                        ? qsTr("Hide tracks for this download")
                                        : qsTr("Show tracks for this download")
                                    HoverToolTip {
                                        text: transfersView.expandedId === String(modelData.download_id || "")
                                            ? qsTr("Hide this download's track list")
                                            : qsTr("Show this download's track list")
                                    }
                                    onClicked: transfersView.toggleExpand(modelData)
                                }
                                Button {
                                    objectName: "downloadPause_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.pause === true
                                    text: qsTr("Pause")
                                    implicitHeight: 24
                                    onClicked: transfersView.pauseRow(modelData)
                                }
                                Button {
                                    objectName: "downloadResume_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.resume === true
                                    text: qsTr("Resume")
                                    implicitHeight: 24
                                    onClicked: transfersView.resumeRow(modelData)
                                }
                                Button {
                                    objectName: "downloadCancel_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.cancel === true
                                    text: qsTr("Cancel")
                                    implicitHeight: 24
                                    Accessible.description: qsTr("Partial files for this download are removed from this device")
                                    HoverToolTip { text: qsTr("Cancel this download; partial files are removed") }
                                    onClicked: transfersView.cancelRow(modelData)
                                }
                                Button {
                                    objectName: "downloadRetry_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.retry === true
                                    text: qsTr("Retry")
                                    implicitHeight: 24
                                    onClicked: transfersView.retryRow(modelData)
                                }
                                Button {
                                    objectName: "downloadVerify_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.verify === true
                                    text: qsTr("Verify")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Verify this download")
                                    Accessible.description: qsTr("Checks that the downloaded files still exist on disk")
                                    HoverToolTip { text: qsTr("Check that this download's files still exist on disk") }
                                    onClicked: transfersView.verifyRow(modelData)
                                }
                                Button {
                                    objectName: "downloadCacheDebrid_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.cache_on_debrid === true
                                    enabled: !transfersView.cacheBusy
                                    text: qsTr("Cache on Debrid")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Cache this download on Debrid")
                                    Accessible.description: qsTr("Ask your Debrid provider to keep a server-side copy of this album. Uses your provider quota.")
                                    HoverToolTip { text: qsTr("Keep a server-side copy so other listeners can stream this album") }
                                    onClicked: transfersView.cacheOnDebrid(modelData)
                                }
                                Button {
                                    objectName: "downloadPlay_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.verify === true
                                    text: qsTr("Play Offline")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Play this item offline")
                                    onClicked: transfersView.playRow(modelData)
                                }
                                Button {
                                    objectName: "downloadLocate_" + String(modelData.download_id || "")
                                    visible: String(modelData.library_state || "") === "missing"
                                    enabled: !transfersView.scanBusy
                                    text: transfersView.scanBusy ? qsTr("Locating…") : (transfersView.isMirrorProvenance(modelData) ? qsTr("Locate in mirror") : qsTr("Locate in library"))
                                    implicitHeight: 24
                                    Accessible.name: transfersView.isMirrorProvenance(modelData) ? qsTr("Locate this item inside the local mirror") : qsTr("Locate this item inside the content library")
                                    Accessible.description: transfersView.isMirrorProvenance(modelData) ? qsTr("Reconcile the local remote-daemon mirror and reattach files that were moved or renamed") : qsTr("Scan the content library and reattach files that were moved or renamed")
                                    HoverToolTip { text: transfersView.isMirrorProvenance(modelData) ? qsTr("Reconcile the local mirror and reattach moved files") : qsTr("Scan the library and reattach moved files") }
                                    onClicked: transfersView.locateItem(modelData)
                                }
                                Button {
                                    objectName: "downloadAgain_" + String(modelData.download_id || "")
                                    visible: String(modelData.library_state || "") === "missing"
                                    text: qsTr("Download again")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Download this item again")
                                    Accessible.description: qsTr("Explicitly re-download the missing files; nothing is replaced silently")
                                    HoverToolTip { text: qsTr("Download the missing files again") }
                                    onClicked: transfersView.downloadAgain(modelData)
                                }
                                Button {
                                    objectName: "downloadOpenAlbum_" + String(modelData.download_id || "")
                                    visible: String(modelData.album_mbid || "").length > 0
                                    text: qsTr("Open Album")
                                    implicitHeight: 24
                                    onClicked: transfersView.openAlbumRequested(String(modelData.album_mbid || ""))
                                }
                                Button {
                                    objectName: "downloadShowFolder_" + String(modelData.download_id || "")
                                    visible: String(modelData.canonical_path || "").length > 0
                                        || (modelData.kind !== "cloud_cache" && transfersView.storage && String(transfersView.storage.offline_dir || "").length > 0)
                                    text: qsTr("Show in Files")
                                    implicitHeight: 24
                                    Accessible.name: qsTr("Show this item in the file manager")
                                    HoverToolTip { text: qsTr("Open the library or offline folder in the file manager") }
                                    onClicked: {
                                        if (!hasBridge) return
                                        var target = String(modelData.canonical_path || "")
                                        if (target.length === 0) target = String(transfersView.storage.offline_dir || "")
                                        if (target.length > 0) coreBridge.openLocalPath(target)
                                    }
                                }
                                Button {
                                    objectName: "downloadRemove_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.remove === true
                                    text: qsTr("Remove")
                                    implicitHeight: 24
                                    Accessible.description: modelData.kind === "cloud_cache"
                                        ? qsTr("Removes this Debrid cache entry without deleting local offline downloads")
                                        : qsTr("Only PeerPolis-managed offline files are deleted")
                                    HoverToolTip {
                                        text: modelData.kind === "cloud_cache"
                                            ? qsTr("Remove this Debrid cache entry; local downloads stay untouched")
                                            : qsTr("Remove the offline copy from this device")
                                    }
                                    onClicked: transfersView.armRemove(modelData)
                                }
                                Item { Layout.fillWidth: true }
                            }

                            Label {
                                visible: !!modelData.error_text
                                Layout.fillWidth: true
                                text: modelData.error_text ? String(modelData.error_text) : ""
                                color: Theme.statusWarning
                                font.pixelSize: 9
                                wrapMode: Text.Wrap
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                visible: transfersView.expandedId === String(modelData.download_id || "")
                                spacing: 2
                                Label {
                                    Layout.fillWidth: true
                                    visible: transfersView.expandedItems.length === 0
                                    text: transfersView.itemsLoading
                                        ? qsTr("Loading tracks…")
                                        : (transfersView.expandedUnavailableReason.length > 0
                                            ? transfersView.expandedUnavailableReason
                                            : (rowCard.modelData.kind === "cloud_cache"
                                                ? qsTr("Track list unavailable for this cache job.")
                                                : qsTr("No track details available.")))
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                    wrapMode: Text.Wrap
                                }
                                Repeater {
                                    model: transfersView.expandedItems
                                    delegate: RowLayout {
                                        required property var modelData
                                        Layout.fillWidth: true
                                        Label {
                                            Layout.fillWidth: true
                                            text: String(modelData.title || "")
                                            color: Theme.textSecondary
                                            font.pixelSize: 10
                                            elide: Text.ElideRight
                                        }
                                        Label {
                                            text: transfersView.stateLabel(modelData.state)
                                            color: modelData.error_text ? Theme.statusWarning : Theme.textMuted
                                            font.pixelSize: 9
                                        }
                                        Rectangle {
                                            id: downloadTrackPinKindBadge
                                            objectName: "downloadTrackPinKindBadge_" + String(modelData.track_key || "")
                                            property bool hintStateBearing: true
                                            readonly property string stateName: transfersView.pinKindLabel(transfersView.trackPinKind(modelData))
                                            readonly property string stateHint: transfersView.pinKindHint(transfersView.trackPinKind(modelData))
                                            visible: transfersView.pinKindLabel(transfersView.trackPinKind(modelData)).length > 0
                                            implicitHeight: 18
                                            implicitWidth: trackPinKindLbl.implicitWidth + 10
                                            radius: Theme.radiusPill
                                            color: Theme.tintColor(Theme.accent, 0.18)
                                            border.color: Theme.accent
                                            border.width: 1
                                            Label {
                                                id: trackPinKindLbl
                                                anchors.centerIn: parent
                                                text: transfersView.pinKindLabel(transfersView.trackPinKind(modelData))
                                                color: Theme.accent
                                                font.pixelSize: 9
                                                font.bold: true
                                            }
                                            HoverToolTip {
                                                text: downloadTrackPinKindBadge.stateHint
                                                tooltipEnabled: downloadTrackPinKindBadge.visible
                                            }
                                            Accessible.role: Accessible.StaticText
                                            Accessible.name: downloadTrackPinKindBadge.stateName
                                            Accessible.description: downloadTrackPinKindBadge.stateHint
                                        }
                                        Button {
                                            objectName: "downloadTrackRetry_" + String(modelData.track_key || "")
                                            visible: String(modelData.state || "") === "failed"
                                                && !transfersView.isRowActive(rowCard.modelData)
                                                && String(rowCard.modelData.download_id || "").indexOf("legacy:") !== 0
                                                && (!rowCard.modelData.actions || rowCard.modelData.actions.retry === true
                                                    || String(rowCard.modelData.download_id || "").indexOf("youtube:") === 0)
                                            text: qsTr("Retry")
                                            implicitHeight: 22
                                            Accessible.name: qsTr("Retry this track")
                                            Accessible.description: qsTr("Retries downloading this failed track")
                                            HoverToolTip { text: qsTr("Retry downloading this failed track") }
                                            onClicked: coreBridge.callAsyncParams("transfers.trackAction", {
                                                download_id: rowCard.modelData.download_id,
                                                track_keys: [modelData.track_key],
                                                action: "retry"
                                            })
                                        }
                                        Button {
                                            objectName: "downloadTrackSkip_" + String(modelData.track_key || "")
                                            visible: modelData.state === "pending" && rowCard.modelData.state === "active"
                                            text: qsTr("Skip")
                                            implicitHeight: 22
                                            Accessible.name: qsTr("Skip this track")
                                            Accessible.description: qsTr("Skips this track and continues with the rest of the album download")
                                            HoverToolTip { text: qsTr("Skip this track and continue the album download") }
                                            onClicked: coreBridge.callAsyncParams("transfers.trackAction", {
                                                download_id: rowCard.modelData.download_id,
                                                track_keys: [modelData.track_key], action: "skip"
                                            })
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    Timer {
        id: searchDebounce
        interval: 400
        repeat: false
        onTriggered: transfersView.refresh()
    }

    OverlayPanel {
        id: removeConfirm
        objectName: "downloadRemoveConfirm"
        title: transfersView.removeArmedKind === "cloud_cache"
            ? qsTr("Remove Debrid cache entry?")
            : qsTr("Remove offline copy?")
        autoHeight: true
        minWidth: 320
        preferredWidth: 420
        minHeight: 160
        preferredHeight: 220
        closeObjectName: "downloadRemoveConfirmClose"
        initialFocusItem: removeConfirmCancel
        onClosed: {
            transfersView.removeArmedId = ""
            transfersView.removeArmedKind = ""
        }
        body: ColumnLayout {
            x: Theme.spaceMd
            width: parent.width - 2 * Theme.spaceMd
            spacing: Theme.spaceSm
            Label {
                Layout.fillWidth: true
                text: transfersView.removeArmedKind === "cloud_cache"
                    ? qsTr("Remove this Debrid cache entry? If the torrent is still on your Debrid provider, PeerPolis will ask the provider to delete it. Local offline downloads on this device are not touched.")
                    : qsTr("Remove the offline copy? This deletes only PeerPolis-managed offline files. Your shared folders are not touched.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }
            RowLayout {
                Layout.fillWidth: true
                Item { Layout.fillWidth: true }
                Button {
                    id: removeConfirmCancel
                    objectName: "downloadRemoveConfirmCancel"
                    text: qsTr("Cancel")
                    onClicked: removeConfirm.close()
                }
                Button {
                    objectName: "downloadRemoveConfirmButton"
                    text: qsTr("Remove")
                    Accessible.description: transfersView.removeArmedKind === "cloud_cache"
                        ? qsTr("Removes the Debrid cache entry without touching local offline files")
                        : qsTr("Deletes only PeerPolis-managed offline files, never shared folders")
                    HoverToolTip {
                        text: transfersView.removeArmedKind === "cloud_cache"
                            ? qsTr("Remove this Debrid cache entry; local downloads stay untouched")
                            : qsTr("Delete this offline copy; shared folders stay untouched")
                    }
                    onClicked: transfersView.confirmRemove()
                }
            }
        }
    }

    OverlayPanel {
        id: clearConfirm
        objectName: "downloadsClearConfirm"
        title: qsTr("Clear finished history?")
        autoHeight: true
        minWidth: 320
        preferredWidth: 420
        minHeight: 160
        preferredHeight: 220
        closeObjectName: "downloadsClearConfirmClose"
        initialFocusItem: clearConfirmCancel
        body: ColumnLayout {
            x: Theme.spaceMd
            width: parent.width - 2 * Theme.spaceMd
            spacing: Theme.spaceSm
            Label {
                Layout.fillWidth: true
                text: qsTr("Clear finished history? Offline files are kept.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }
            RowLayout {
                Layout.fillWidth: true
                Item { Layout.fillWidth: true }
                Button {
                    id: clearConfirmCancel
                    objectName: "downloadsClearConfirmCancel"
                    text: qsTr("Cancel")
                    onClicked: clearConfirm.close()
                }
                Button {
                    objectName: "downloadsClearConfirmButton"
                    text: qsTr("Clear History")
                    Accessible.description: qsTr("Clears finished and failed history entries; downloaded files stay on disk")
                    HoverToolTip { text: qsTr("Clear the history list; downloaded files stay on disk") }
                    onClicked: {
                        coreBridge.callAsyncParams("transfers.bulk", { action: "clear_finished" })
                        clearConfirm.close()
                    }
                }
            }
        }
    }

    TransferDetailSheet {
        id: transferDetail
        objectName: "transferDetailSheet"
        onOpenAlbumRequested: function(mbid) {
            if (String(mbid).length > 0) transfersView.openAlbumRequested(String(mbid))
        }
    }
}
