import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: downloadsView

    property string activeTab: "active"
    property var rows: []
    property var counts: ({})
    property var storage: ({})
    property var bandwidth: ({})
    property bool loading: false
    property string errorText: ""
    property string query: ""
    property string sort: "date_desc"
    property string expandedId: ""
    property var expandedItems: []
    property string removeArmedId: ""
    property string reqListId: ""
    property string reqStatsId: ""
    property string reqItemsId: ""
    property string reqPlayId: ""
    property bool dirty: false
    property int refreshGeneration: 0

    signal activeCountChanged(int count)
    signal playOfflineRequested(var tracks)
    signal openSettingsRequested()
    signal openAlbumRequested(string mbid)

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    objectName: "downloadsView"

    function tabRows(tab) {
        return rows
    }

    function refresh() {
        if (!hasBridge || !coreBridge.coreConnected) return
        refreshGeneration += 1
        loading = rows.length === 0
        reqListId = coreBridge.callAsyncParams("downloads.list", {
            tab: activeTab, query: query, sort: sort, limit: 50
        })
        reqStatsId = coreBridge.callAsyncParams("downloads.stats", {})
    }

    function refreshStats() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqStatsId = coreBridge.callAsyncParams("downloads.stats", {})
    }

    function leaveView() {
        refreshGeneration += 1
        dirty = false
    }

    function switchTab(tab) {
        activeTab = tab
        expandedId = ""
        expandedItems = []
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
            return
        }
        expandedId = id
        expandedItems = row.items ? row.items : []
        reqItemsId = coreBridge.callAsyncParams("downloads.items", {
            download_id: id, offset: 0, limit: 100
        })
    }

    function cancelRow(row) {
        if (!row) return
        if (String(row.download_id || "").indexOf("cloud:") === 0) {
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
        coreBridge.callAsyncParams("downloads.retry", {
            download_id: row.download_id,
            mode: Number(row.unmatched_tracks || 0) > 0 ? "missing" : "failed"
        })
    }

    function verifyRow(row) {
        if (!row) return
        coreBridge.callAsyncParams("downloads.verify", { download_id: row.download_id })
    }

    function armRemove(row) {
        if (!row) return
        removeArmedId = String(row.download_id || "")
        removeConfirm.open()
    }

    function confirmRemove() {
        if (removeArmedId.length === 0) return
        coreBridge.callAsyncParams("downloads.removeOffline", { download_id: removeArmedId, confirm: true })
        removeConfirm.close()
        removeArmedId = ""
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
            coreBridge.callAsyncParams("downloads.bulk", { action: "cancel_all" })
        } else if (action === "retry_all") {
            coreBridge.callAsyncParams("downloads.bulk", { action: "retry_all_failed" })
        } else if (action === "clear") {
            clearConfirm.open()
        }
    }

    function countFor(tab) {
        if (!counts) return 0
        if (tab === "active") return Number(counts.active_tab || 0) + Number(counts.cloud_cache || 0) + Number(counts.auto_cache || 0) + Number(counts.transfers || 0)
        if (tab === "completed") return Number(counts.completed_tab || 0)
        return Number(counts.failed_tab || 0)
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
        case "ready": return qsTr("Ready")
        default: return String(state || "")
        }
    }

    Connections {
        target: hasBridge ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "downloads.list" && requestId === downloadsView.reqListId) {
                downloadsView.loading = false
                if (!ok) {
                    downloadsView.errorText = error || qsTr("Could not load downloads.")
                    return
                }
                downloadsView.errorText = ""
                downloadsView.rows = data && data.rows ? data.rows : []
                downloadsView.counts = data && data.counts ? data.counts : ({})
                downloadsView.storage = data && data.storage ? data.storage : ({})
                downloadsView.bandwidth = data && data.bandwidth ? data.bandwidth : ({})
                var active = downloadsView.countFor("active")
                downloadsView.activeCountChanged(active)
                return
            }
            if (method === "downloads.stats" && requestId === downloadsView.reqStatsId) {
                if (ok && data) {
                    downloadsView.counts = data.counts ? data.counts : downloadsView.counts
                    downloadsView.storage = data.storage ? data.storage : downloadsView.storage
                    downloadsView.bandwidth = data.bandwidth ? data.bandwidth : downloadsView.bandwidth
                    downloadsView.activeCountChanged(downloadsView.countFor("active"))
                }
                return
            }
            if (method === "downloads.items" && requestId === downloadsView.reqItemsId) {
                if (ok && data) downloadsView.expandedItems = data.items ? data.items : []
                return
            }
            if (method === "offline.list" && requestId === downloadsView.reqPlayId) {
                if (!ok || !data || !data.pins) return
                var playable = []
                var pins = data.pins
                for (var i = 0; i < pins.length; ++i) {
                    var p = pins[i]
                    if (p.status !== "pinned" || !p.local_path) continue
                    playable.push({
                        recording_mbid: p.recording_mbid || "",
                        track_key: p.track_key || "",
                        title: p.title || "",
                        artist_name: p.artist || "",
                        album_title: p.album || "",
                        duration_ms: 0,
                        local_path: p.local_path
                    })
                }
                if (playable.length > 0) downloadsView.playOfflineRequested(playable)
                return
            }
            if (method === "downloads.retry" || method === "downloads.verify" ||
                method === "downloads.removeOffline" || method === "downloads.clearHistory" ||
                method === "downloads.bulk" || method === "offline.cancel" ||
                method === "offline.pause" || method === "offline.resume") {
                if (method === "downloads.retry" && ok && data && data.started === false) {
                    ToastService.show(data.message || qsTr("Nothing to retry."), "info")
                }
                downloadsView.refresh()
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "offline.updated" || eventType === "downloads.updated" ||
                eventType === "debrid.cloud.updated" || eventType === "transfers.updated") {
                downloadsView.dirty = true
                refreshDebounce.restart()
            }
        }
    }

    Timer {
        id: refreshDebounce
        interval: 600
        repeat: false
        onTriggered: if (downloadsView.visible) downloadsView.refresh()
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
                    text: qsTr("Downloads")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXl
                    font.bold: true
                }
                Button {
                    objectName: "downloadsSettingsButton"
                    text: qsTr("Storage settings")
                    onClicked: downloadsView.openSettingsRequested()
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
                            text: qsTr("Offline folder: %1").arg(String(downloadsView.storage.offline_dir || ""))
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            elide: Text.ElideMiddle
                        }
                        Label {
                            text: qsTr("Used %1 • Free %2")
                                .arg(coreBridge ? coreBridge.formatBytes(Number(downloadsView.storage.used_bytes || 0)) : "")
                                .arg(coreBridge ? coreBridge.formatBytes(Number(downloadsView.storage.free_bytes || 0)) : "")
                            color: Theme.textSecondary
                            font.pixelSize: 10
                        }
                        Label {
                            visible: Number(downloadsView.storage.pins_outside_dir || 0) > 0
                            text: qsTr("%1 files outside the folder").arg(downloadsView.storage.pins_outside_dir)
                            color: Theme.statusWarning
                            font.pixelSize: 10
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Bandwidth: %1/s").arg(coreBridge ? coreBridge.formatBytes(Number(downloadsView.bandwidth.download_bps || 0)) : "")
                        color: Theme.textMuted
                        font.pixelSize: 10
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: 6
                Repeater {
                    model: [
                        { id: "active", label: qsTr("Active") },
                        { id: "completed", label: qsTr("Completed") },
                        { id: "failed", label: qsTr("Failed & Canceled") }
                    ]
                    delegate: Button {
                        required property var modelData
                        objectName: "downloadsTab_" + modelData.id
                        text: modelData.label + " " + downloadsView.countFor(modelData.id)
                        checkable: true
                        checked: downloadsView.activeTab === modelData.id
                        onClicked: downloadsView.switchTab(modelData.id)
                    }
                }
                Item { Layout.fillWidth: true }
                TextField {
                    id: searchField
                    objectName: "downloadsSearch"
                    Layout.preferredWidth: 200
                    placeholderText: qsTr("Search downloads…")
                    Accessible.name: qsTr("Search downloads")
                    onTextChanged: {
                        downloadsView.query = text
                        searchDebounce.restart()
                    }
                }
                ComboBox {
                    id: sortBox
                    objectName: "downloadsSort"
                    Layout.preferredWidth: 130
                    model: [qsTr("Newest"), qsTr("Oldest"), qsTr("Largest"), qsTr("Smallest"), qsTr("Title")]
                    Accessible.name: qsTr("Sort downloads")
                    onActivated: {
                        var values = ["date_desc", "date_asc", "size_desc", "size_asc", "title_asc"]
                        downloadsView.sort = values[Math.max(0, Math.min(values.length - 1, index))]
                        downloadsView.refresh()
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: 6
                Button {
                    objectName: "downloadsCancelAll"
                    text: qsTr("Cancel All Active")
                    enabled: downloadsView.activeTab === "active"
                    Accessible.description: qsTr("Partial files from stopped downloads are removed from this device")
                    HoverToolTip { text: qsTr("Stop every active download; partial files are removed") }
                    onClicked: downloadsView.bulk("cancel_all")
                }
                Button {
                    objectName: "downloadsRetryAll"
                    text: qsTr("Retry All Failed")
                    enabled: downloadsView.activeTab === "failed"
                    onClicked: downloadsView.bulk("retry_all")
                }
                Button {
                    objectName: "downloadsClearFinished"
                    text: qsTr("Clear Finished History")
                    enabled: downloadsView.activeTab !== "active"
                    Accessible.description: qsTr("Only the history list is cleared; downloaded files stay on disk")
                    HoverToolTip { text: qsTr("Remove finished and failed entries; files stay on disk") }
                    onClicked: downloadsView.bulk("clear")
                }
                Item { Layout.fillWidth: true }
            }
        }

        Rectangle { Layout.fillWidth: true; height: 1; color: Theme.borderSubtle }

        Label {
            objectName: "downloadsEmpty"
            visible: !downloadsView.loading && downloadsView.rows.length === 0
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            text: downloadsView.activeTab === "active" ? qsTr("No active downloads. Album and track downloads will appear here.")
                : (downloadsView.activeTab === "completed" ? qsTr("Nothing downloaded yet. Use Download Offline or Choose Source… on an album.")
                                                           : qsTr("No failed downloads."))
            color: Theme.textMuted
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }
        Label {
            objectName: "downloadsError"
            visible: downloadsView.errorText.length > 0
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            text: downloadsView.errorText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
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
                    id: rowsRepeater
                    objectName: "downloadsRepeater"
                    model: downloadsView.rows
                    delegate: Rectangle {
                        id: rowCard
                        required property var modelData
                        objectName: "downloadRow_" + String(modelData.download_id || "")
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
                                Label {
                                    Layout.fillWidth: true
                                    text: String(modelData.title || qsTr("Download")) + (modelData.subtitle ? " • " + String(modelData.subtitle) : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }
                                Label {
                                    text: downloadsView.stateLabel(modelData.state)
                                    color: modelData.state === "failed" || modelData.state === "canceled" ? Theme.statusWarning : Theme.textSecondary
                                    font.pixelSize: 10
                                }
                                Label {
                                    visible: !!modelData.attempt_count && Number(modelData.attempt_count) > 1
                                    text: qsTr("attempt %1").arg(modelData.attempt_count)
                                    color: Theme.textMuted
                                    font.pixelSize: 9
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
                                visible: modelData.state === "active" || modelData.state === "paused" || modelData.kind === "cloud_cache" || modelData.kind === "auto_cache"
                                from: 0
                                to: 100
                                value: modelData.progress ? Number(modelData.progress.percent || 0) : Number(modelData.progress_percent || 0)
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: 6
                                Button {
                                    objectName: "downloadExpand_" + String(modelData.download_id || "")
                                    text: downloadsView.expandedId === String(modelData.download_id || "") ? qsTr("Hide tracks") : qsTr("Tracks")
                                    implicitHeight: 24
                                    onClicked: downloadsView.toggleExpand(modelData)
                                }
                                Button {
                                    objectName: "downloadPause_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.pause === true
                                    text: qsTr("Pause")
                                    implicitHeight: 24
                                    onClicked: downloadsView.pauseRow(modelData)
                                }
                                Button {
                                    objectName: "downloadResume_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.resume === true
                                    text: qsTr("Resume")
                                    implicitHeight: 24
                                    onClicked: downloadsView.resumeRow(modelData)
                                }
                                Button {
                                    objectName: "downloadCancel_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.cancel === true
                                    text: qsTr("Cancel")
                                    implicitHeight: 24
                                    Accessible.description: qsTr("Partial files for this download are removed from this device")
                                    HoverToolTip { text: qsTr("Cancel this download; partial files are removed") }
                                    onClicked: downloadsView.cancelRow(modelData)
                                }
                                Button {
                                    objectName: "downloadRetry_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.retry === true
                                    text: qsTr("Retry")
                                    implicitHeight: 24
                                    onClicked: downloadsView.retryRow(modelData)
                                }
                                Button {
                                    objectName: "downloadVerify_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.verify === true
                                    text: qsTr("Verify")
                                    implicitHeight: 24
                                    HoverToolTip { text: qsTr("Check that this download's files still exist on disk") }
                                    onClicked: downloadsView.verifyRow(modelData)
                                }
                                Button {
                                    objectName: "downloadPlay_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.verify === true
                                    text: qsTr("Play Offline")
                                    implicitHeight: 24
                                    onClicked: downloadsView.playRow(modelData)
                                }
                                Button {
                                    objectName: "downloadOpenAlbum_" + String(modelData.download_id || "")
                                    visible: String(modelData.album_mbid || "").length > 0
                                    text: qsTr("Open Album")
                                    implicitHeight: 24
                                    onClicked: downloadsView.openAlbumRequested(String(modelData.album_mbid || ""))
                                }
                                Button {
                                    objectName: "downloadShowFolder_" + String(modelData.download_id || "")
                                    visible: downloadsView.storage && String(downloadsView.storage.offline_dir || "").length > 0
                                    text: qsTr("Show in Files")
                                    implicitHeight: 24
                                    HoverToolTip { text: qsTr("Open the offline folder in the file manager") }
                                    onClicked: if (hasBridge) coreBridge.openLocalPath(String(downloadsView.storage.offline_dir || ""))
                                }
                                Button {
                                    objectName: "downloadRemove_" + String(modelData.download_id || "")
                                    visible: modelData.actions && modelData.actions.remove === true
                                    text: qsTr("Remove")
                                    implicitHeight: 24
                                    Accessible.description: qsTr("Only PeerPolis-managed offline files are deleted")
                                    HoverToolTip { text: qsTr("Remove the offline copy from this device") }
                                    onClicked: downloadsView.armRemove(modelData)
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
                                visible: downloadsView.expandedId === String(modelData.download_id || "")
                                spacing: 2
                                Repeater {
                                    model: downloadsView.expandedItems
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
                                            text: downloadsView.stateLabel(modelData.state)
                                            color: modelData.error_text ? Theme.statusWarning : Theme.textMuted
                                            font.pixelSize: 9
                                        }
                                        Button {
                                            objectName: "downloadTrackSkip_" + String(modelData.track_key || "")
                                            visible: modelData.state === "pending" && rowCard.modelData.state === "active"
                                            text: qsTr("Skip")
                                            implicitHeight: 22
                                            HoverToolTip { text: qsTr("Skip this track and continue the album download") }
                                            onClicked: coreBridge.callAsyncParams("downloads.trackAction", {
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
        onTriggered: downloadsView.refresh()
    }

    Popup {
        id: removeConfirm
        objectName: "downloadRemoveConfirm"
        modal: true
        focus: true
        anchors.centerIn: parent
        width: 420
        contentItem: ColumnLayout {
            spacing: 8
            Label {
                Layout.fillWidth: true
                text: qsTr("Remove the offline copy? This deletes only PeerPolis-managed offline files. Your shared folders are not touched.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }
            RowLayout {
                Layout.fillWidth: true
                Item { Layout.fillWidth: true }
                Button { text: qsTr("Cancel"); onClicked: removeConfirm.close() }
                Button {
                    objectName: "downloadRemoveConfirmButton"
                    text: qsTr("Remove")
                    onClicked: downloadsView.confirmRemove()
                }
            }
        }
        background: Rectangle { radius: Theme.radiusMd; color: Theme.bgElevated; border.color: Theme.borderSubtle }
    }

    Popup {
        id: clearConfirm
        objectName: "downloadsClearConfirm"
        modal: true
        focus: true
        anchors.centerIn: parent
        width: 420
        contentItem: ColumnLayout {
            spacing: 8
            Label {
                Layout.fillWidth: true
                text: qsTr("Clear finished history? Offline files are kept.")
                color: Theme.textPrimary
                wrapMode: Text.Wrap
            }
            RowLayout {
                Layout.fillWidth: true
                Item { Layout.fillWidth: true }
                Button { text: qsTr("Cancel"); onClicked: clearConfirm.close() }
                Button {
                    objectName: "downloadsClearConfirmButton"
                    text: qsTr("Clear History")
                    onClicked: {
                        coreBridge.callAsyncParams("downloads.bulk", { action: "clear_finished" })
                        clearConfirm.close()
                    }
                }
            }
        }
        background: Rectangle { radius: Theme.radiusMd; color: Theme.bgElevated; border.color: Theme.borderSubtle }
    }
}
