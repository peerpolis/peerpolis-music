import QtQuick
import PeerPolis.Music

// UI Milestone 69: command wiring for the migration wizard.
//
// This is the only place the wizard talks to the Go core. It owns the request
// ids, runs previews sequentially, applies liked songs before playlists, and
// stops between batches when the user cancels.

Item {
    id: host
    objectName: "migrationWizardHost"

    property bool bridgeAvailable: typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected
    property var previewQueue: []
    property var previewResults: []
    property string previewCurrentPath: ""
    property var applyQueue: []
    property int appliedBatches: 0
    property string applyCurrentPath: ""
    property bool cancelled: false
    property bool fatalFailure: false
    property string reqPlaylistsId: ""
    property string reqPreviewId: ""
    property string reqReviewId: ""
    property string reqApplyId: ""
    property string reqExportId: ""

    readonly property int step: wizard.step
    readonly property string phase: wizard.phase

    signal youtubeLinkRequested()
    signal migrationApplied(string section)

    function baseName(path) {
        var parts = String(path).split(/[\\/]/)
        return parts.length > 0 ? parts[parts.length - 1] : String(path)
    }

    function openWizard() {
        wizard.openWizard()
        reqPlaylistsId = ""
        refreshPlaylists()
    }

    function refreshPlaylists() {
        if (!bridgeAvailable) return
        reqPlaylistsId = coreBridge.callAsyncParams("library.playlists.list", {})
    }

    function setFiles(paths) {
        wizard.addLocalFiles(paths)
    }

    function startPreview() {
        if (!bridgeAvailable) {
            wizard.failPreview(qsTr("PeerPolis Core isn't ready, so imports can't run right now."))
            return
        }
        if (wizard.files.length === 0) return
        previewQueue = wizard.files.slice()
        previewResults = []
        cancelled = false
        fatalFailure = false
        sendNextPreview()
    }

    function sendNextPreview() {
        if (previewQueue.length === 0) {
            wizard.completePreview(previewResults)
            return
        }
        var file = previewQueue.shift()
        previewCurrentPath = String(file.path)
        reqPreviewId = coreBridge.callAsyncParams("library.import.preview", {
            local_path: previewCurrentPath,
            entity: "auto",
            all: true
        })
    }

    function requestReview(path, playlistIndex) {
        if (!bridgeAvailable) return
        reqReviewId = coreBridge.callAsyncParams("library.import.preview", {
            local_path: path,
            entity: "playlists",
            all: false,
            playlist_index: playlistIndex
        })
    }

    function startApply() {
        if (!bridgeAvailable) {
            wizard.failApply(qsTr("PeerPolis Core isn't ready, so imports can't run right now."))
            return
        }
        var queue = []
        for (var i = 0; i < previewResults.length; ++i) {
            var likedData = previewResults[i].data
            if (likedData && likedData.liked && Number(likedData.liked.detected || 0) > 0) {
                queue.push({ path: previewResults[i].path, entity: "liked", indices: [], fingerprint: likedData.source_fingerprint || "" })
            }
        }
        for (var j = 0; j < previewResults.length; ++j) {
            var data = previewResults[j].data
            if (!data || !data.playlists) continue
            var indices = []
            for (var k = 0; k < data.playlists.length; ++k) indices.push(Number(data.playlists[k].index))
            for (var start = 0; start < indices.length; start += 25) {
                queue.push({
                    path: previewResults[j].path,
                    entity: "playlists",
                    indices: indices.slice(start, start + 25),
                    fingerprint: data.source_fingerprint || ""
                })
            }
        }
        applyQueue = queue
        appliedBatches = 0
        cancelled = false
        fatalFailure = false
        wizard.beginApply(queue.length)
        sendNextApply()
    }

    function sendNextApply() {
        if (cancelled || fatalFailure || applyQueue.length === 0) {
            refreshPlaylists()
            wizard.completeApply()
            return
        }
        var job = applyQueue.shift()
        applyCurrentPath = String(job.path)
        reqApplyId = coreBridge.callAsyncParams("library.import.apply", {
            local_path: applyCurrentPath,
            entity: job.entity,
            playlist_indices: job.indices,
            expected_source_fingerprint: job.fingerprint
        })
    }

    function cancelApply() {
        cancelled = true
        wizard.applyProgress(appliedBatches)
    }

    function hasFatalFailure(data) {
        if (!data || !data.failed) return false
        for (var i = 0; i < data.failed.length; ++i) {
            var code = String(data.failed[i].error_code || "")
            if (code === "store_error" || code === "permission_denied" || code === "file_changed" || code === "unsafe_path") return true
        }
        return false
    }

    function saveExport(path) {
        if (!bridgeAvailable || !path) return
        var playlistId = wizard.selectedExportPlaylistId()
        if (!playlistId) {
            wizard.exportFinished(false, null, qsTr("Choose a playlist to export."))
            return
        }
        reqExportId = coreBridge.callAsyncParams("library.playlists.exportSave", {
            playlist_id: playlistId,
            format: wizard.exportFormat(),
            path: path
        })
    }

    MigrationWizard {
        id: wizard
        bridgeAvailable: host.bridgeAvailable
        onPreviewRequested: host.startPreview()
        onReviewRequested: function(path, playlistIndex) { host.requestReview(path, playlistIndex) }
        onApplyRequested: host.startApply()
        onCancelApplyRequested: host.cancelApply()
        onYoutubeLinkRequested: host.youtubeLinkRequested()
        onExportRequested: function(playlistId, format, path) {
            if (!host.bridgeAvailable) return
            host.reqExportId = coreBridge.callAsyncParams("library.playlists.exportSave", {
                playlist_id: playlistId,
                format: format,
                path: path
            })
        }
    }

    Connections {
        target: typeof coreBridge !== "undefined" ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === host.reqPlaylistsId && method === "library.playlists.list") {
                host.reqPlaylistsId = ""
                if (ok && data) wizard.playlists = data.playlists ? data.playlists : []
                return
            }
            if (requestId === host.reqPreviewId && method === "library.import.preview") {
                host.reqPreviewId = ""
                if (!ok) {
                    wizard.failPreview(error)
                    return
                }
                var next = host.previewResults.slice()
                next.push({ path: host.previewCurrentPath, name: host.baseName(host.previewCurrentPath), data: data })
                host.previewResults = next
                host.sendNextPreview()
                return
            }
            if (requestId === host.reqReviewId && method === "library.import.preview") {
                host.reqReviewId = ""
                if (ok && data) {
                    wizard.reviewData = data
                } else {
                    wizard.reviewData = null
                    wizard.phase = "error"
                    wizard.errorText = String(error || qsTr("The review failed unexpectedly."))
                }
                return
            }
            if (requestId === host.reqApplyId && method === "library.import.apply") {
                host.reqApplyId = ""
                if (!ok) {
                    wizard.failApply(error)
                    return
                }
                wizard.addApplySession(host.applyCurrentPath, data)
                host.appliedBatches += 1
                wizard.applyProgress(host.appliedBatches)
                host.migrationApplied(data && data.entity === "liked" ? "liked" : "playlists")
                if (host.hasFatalFailure(data)) host.fatalFailure = true
                host.sendNextApply()
                return
            }
            if (requestId === host.reqExportId && method === "library.playlists.exportSave") {
                host.reqExportId = ""
                wizard.exportFinished(ok, data, error)
                return
            }
        }
    }
}
