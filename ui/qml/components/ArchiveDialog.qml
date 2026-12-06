import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

OverlayPanel {
    id: archiveDialog
    title: qsTr("Internet Archive")
    minWidth: 360
    preferredWidth: 900
    minHeight: 480
    preferredHeight: 720
    closeObjectName: "archiveDialogClose"
    initialFocusItem: queryField
    readonly property Item windowOverlayRef: Overlay.overlay

    property var items: []
    property var item: ({})
    property var files: []
    property var plan: ({})
    property var jobs: []
    property string message: ""
    property bool busy: false
    property bool archiveSupported: true
    property bool autoCache: false
    property string transport: "torrent"
    property string reqSearchId: ""
    property string reqItemId: ""
    property string reqPlanId: ""
    property string reqDownloadId: ""
    property string reqJobsId: ""
    property string reqCancelId: ""
    property string reqOpenId: ""
    property string reqStatusId: ""
    property string reqConfigId: ""
    property double autoCachePromptBytes: 0
    property var pendingAutoCacheRequest: ({})
    property var pendingPlayFile: ({})
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    function openDialog() {
        message = ""
        if (reqStatusId.length === 0) reqStatusId = coreBridge.callAsyncParams("archive.status", {})
        if (reqConfigId.length === 0) reqConfigId = coreBridge.callAsyncParams("archive.config.get", {})
        if (reqJobsId.length === 0) reqJobsId = coreBridge.callAsyncParams("archive.jobs", { limit: 50 })
        open()
    }

    // Nested modal: take the archive dialog's overlay parent explicitly, because a
    // Popup declared inside another Popup resolves Overlay.overlay to the ancestor.
    function openAutoCachePrompt() {
        autoCachePrompt.overlayParent = archiveDialog.windowOverlayRef
        autoCachePrompt.open()
    }

    function openItem(identifier) {
        if (!identifier) return
        if (!opened) open()
        message = ""
        selectItem(identifier)
    }

    function search() {
        var q = queryField.text.trim()
        if (q.length === 0 || busy) return
        busy = true
        message = qsTr("Searching archive.org…")
        reqSearchId = coreBridge.callAsyncParams("archive.search", { query: q, limit: 30 })
    }

    function selectItem(identifier) {
        if (!identifier) return
        busy = true
        reqItemId = coreBridge.callAsyncParams("archive.item", { identifier: identifier })
        reqPlanId = coreBridge.callAsyncParams("archive.plan", { identifier: identifier })
    }

    function startDownload() {
        if (!item || !item.identifier || busy) return
        var names = []
        for (var i = 0; i < files.length; i++) {
            if (!files[i].private && !files[i].restricted) names.push(files[i].name)
        }
        if (names.length === 0) {
            message = qsTr("No downloadable audio files in this item.")
            return
        }
        var estimate = plan && plan.recommended && plan.recommended.estimated_bytes ? Number(plan.recommended.estimated_bytes) : 0
        if (autoCache && autoCachePromptBytes > 0 && estimate > autoCachePromptBytes) {
            pendingAutoCacheRequest = { names: names, estimate: estimate }
            openAutoCachePrompt()
            return
        }
        startDownloadNow(names)
    }

    function startDownloadNow(names) {
        if (!names || names.length === 0) return
        busy = true
        reqDownloadId = coreBridge.callAsyncParams("archive.download", {
            identifier: item.identifier,
            file_names: names,
            transport: transport === "auto" ? "" : transport,
            pin_kind: autoCache ? "auto_cache" : "deliberate",
            seed: true
        })
    }

    function refreshJobs() {
        reqJobsId = coreBridge.callAsyncParams("archive.jobs", { limit: 50 })
    }

    function playFile(file) {
        if (!file || !file.name || !item.identifier || !hasCtrl) return
        pendingPlayFile = file
        reqOpenId = coreBridge.callAsyncParams("archive.openStream", {
            identifier: item.identifier, file_name: file.name, transport: transport === "auto" ? "" : transport, seed: true
        })
    }

    function cancelJob(jobId) {
        if (!jobId) return
        reqCancelId = coreBridge.callAsyncParams("archive.cancel", { job_id: jobId })
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === archiveDialog.reqConfigId) {
                archiveDialog.reqConfigId = ""
                if (ok && data && data.config) {
                    archiveDialog.autoCachePromptBytes = Number(data.config.auto_cache_prompt_over_bytes || 0)
                }
                return
            }
            if (requestId === archiveDialog.reqStatusId) {
                archiveDialog.reqStatusId = ""
                if (ok && data) {
                    archiveDialog.archiveSupported = !!data.supported
                    if (!data.supported) archiveDialog.message = data.message || qsTr("Archive is unavailable.")
                } else {
                    archiveDialog.message = error
                }
                return
            }
            if (requestId === archiveDialog.reqSearchId) {
                archiveDialog.reqSearchId = ""
                archiveDialog.busy = false
                if (ok && data) {
                    archiveDialog.items = data.items || []
                    archiveDialog.message = data.items && data.items.length > 0 ? "" : qsTr("No archive.org results.")
                } else {
                    archiveDialog.message = error
                }
                return
            }
            if (requestId === archiveDialog.reqItemId) {
                archiveDialog.reqItemId = ""
                if (ok && data) {
                    archiveDialog.item = data.item || {}
                    archiveDialog.files = data.files || []
                } else {
                    archiveDialog.message = error
                }
                return
            }
            if (requestId === archiveDialog.reqPlanId) {
                archiveDialog.reqPlanId = ""
                archiveDialog.busy = false
                if (ok && data) {
                    archiveDialog.plan = data
                    if (data.recommended && data.recommended.kind) {
                        archiveDialog.transport = data.recommended.kind.indexOf("TORRENT") >= 0 ? "torrent" : "http_file"
                    }
                }
                return
            }
            if (requestId === archiveDialog.reqDownloadId) {
                archiveDialog.reqDownloadId = ""
                archiveDialog.busy = false
                if (ok) {
                    archiveDialog.message = qsTr("Download started in peerpolisd.")
                    archiveDialog.refreshJobs()
                } else {
                    archiveDialog.message = error
                }
                return
            }
            if (requestId === archiveDialog.reqJobsId) {
                archiveDialog.reqJobsId = ""
                if (ok && data) archiveDialog.jobs = data.jobs || []
                return
            }
            if (requestId === archiveDialog.reqOpenId) {
                archiveDialog.reqOpenId = ""
                if (ok && data && data.stream_url) {
                    var track = {
                        title: archiveDialog.pendingPlayFile.title || archiveDialog.pendingPlayFile.name || archiveDialog.item.title || "",
                        artist_name: archiveDialog.pendingPlayFile.artist || archiveDialog.item.creator || "",
                        album_title: archiveDialog.pendingPlayFile.album || archiveDialog.item.title || "",
                        duration_ms: archiveDialog.pendingPlayFile.duration_ms || 0,
                        recording_mbid: "archive:" + archiveDialog.item.identifier + ":" + archiveDialog.pendingPlayFile.name
                    }
                    audioController.applyResolvedStream({
                        stream_url: data.stream_url, file_name: data.file_name || archiveDialog.pendingPlayFile.name,
                        mime_type: data.mime_type || archiveDialog.pendingPlayFile.mime_type || "",
                        size_bytes: data.size_bytes || archiveDialog.pendingPlayFile.size_bytes || 0,
                        seedable: data.seedable === true, track: track
                    })
                } else {
                    archiveDialog.message = error || qsTr("Could not open archive stream.")
                }
                return
            }
            if (requestId === archiveDialog.reqCancelId) {
                archiveDialog.reqCancelId = ""
                if (ok) archiveDialog.refreshJobs()
                else archiveDialog.message = error
                return
            }
        }
    }

    OverlayPanel {
        id: autoCachePrompt
        objectName: "archiveAutoCachePrompt"
        title: qsTr("Large archive auto-cache")
        autoHeight: true
        minWidth: 340
        preferredWidth: 460
        minHeight: 200
        preferredHeight: 260
        closeObjectName: "archiveAutoCacheClose"

        body: ColumnLayout {
            x: Theme.spaceMd
            width: parent.width - 2 * Theme.spaceMd
            spacing: Theme.spaceSm
            Label {
                text: qsTr("This archive album is %1 MiB and exceeds the %2 MiB prompt threshold. Download it into the archive auto-cache?")
                    .arg(Math.round((archiveDialog.pendingAutoCacheRequest.estimate || 0) / 1048576))
                    .arg(Math.round(archiveDialog.autoCachePromptBytes / 1048576))
                wrapMode: Text.Wrap
                Layout.preferredWidth: 420
            }
            RowLayout {
                Layout.alignment: Qt.AlignRight
                Button {
                    objectName: "archiveAutoCacheCancel"
                    text: qsTr("Cancel")
                    onClicked: autoCachePrompt.close()
                }
                Button {
                    objectName: "archiveAutoCacheConfirm"
                    text: qsTr("Download and cache")
                    Accessible.description: qsTr("Starts the download and keeps the files cached and seedable for other peers.")
                    onClicked: {
                        autoCachePrompt.close()
                        archiveDialog.startDownloadNow(archiveDialog.pendingAutoCacheRequest.names || [])
                    }
                    HoverToolTip { text: qsTr("Download this album into the archive auto-cache") }
                }
            }
        }
    }

    body: ColumnLayout {
        objectName: "archiveDialogBody"
        anchors.fill: parent
        spacing: Theme.spaceSm
        anchors.margins: Theme.spaceMd

        RowLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceMd
            spacing: Theme.spaceSm

            TextField {
                id: queryField
                objectName: "archiveSearchField"
                Layout.fillWidth: true
                placeholderText: qsTr("Search archive.org (artist, album, title)…")
                Accessible.name: qsTr("Search Internet Archive")
                color: Theme.textPrimary
                onAccepted: archiveDialog.search()
            }
            Button {
                objectName: "archiveSearchButton"
                text: qsTr("Search")
                enabled: !archiveDialog.busy
                onClicked: archiveDialog.search()
            }
        }

        Label {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            text: archiveDialog.message
            visible: archiveDialog.message.length > 0
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        SplitView {
            id: archiveSplit
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.margins: Theme.spaceMd
            orientation: archiveDialog.width < 760 ? Qt.Vertical : Qt.Horizontal

            ScrollView {
                objectName: "archiveDialogItemPane"
                SplitView.preferredWidth: 300
                SplitView.preferredHeight: 180
                SplitView.fillWidth: archiveSplit.orientation === Qt.Vertical
                clip: true
                ListView {
                    model: archiveDialog.items
                    spacing: 2
                    delegate: ItemDelegate {
                        objectName: "archiveItem_" + (modelData.identifier || index)
                        Accessible.name: text
                        width: ListView.view.width
                        text: (modelData.title || modelData.identifier) + "\n" + (modelData.creator || "")
                        onClicked: archiveDialog.selectItem(modelData.identifier)
                    }
                }
            }

            ScrollView {
                objectName: "archiveDialogDetailPane"
                SplitView.fillWidth: archiveSplit.orientation === Qt.Horizontal
                SplitView.fillHeight: archiveSplit.orientation === Qt.Vertical
                clip: true
                ColumnLayout {
                    width: parent.width
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: archiveDialog.item && archiveDialog.item.identifier
                            ? (archiveDialog.item.title || archiveDialog.item.identifier)
                            : qsTr("Select an item")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                        wrapMode: Text.Wrap
                    }
                    Label {
                        Layout.fillWidth: true
                        visible: !!(archiveDialog.item && archiveDialog.item.creator)
                        text: archiveDialog.item && archiveDialog.item.creator ? archiveDialog.item.creator : ""
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }
                    Label {
                        Layout.fillWidth: true
                        visible: !!(archiveDialog.plan && archiveDialog.plan.recommended && archiveDialog.plan.recommended.reason)
                        text: archiveDialog.plan && archiveDialog.plan.recommended
                            ? qsTr("Recommended: %1 — %2").arg(archiveDialog.plan.recommended.kind).arg(archiveDialog.plan.recommended.reason || "")
                            : ""
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        ComboBox {
                            id: transportBox
                            objectName: "archiveTransportComboBox"
                            Layout.preferredWidth: 180
                            Accessible.name: qsTr("Download transport")
                            Accessible.description: qsTr("Chooses how archive files are delivered: torrent, HTTP per file, or HTTP ZIP.")
                            model: [qsTr("Torrent (default)"), qsTr("HTTP per file"), qsTr("HTTP ZIP")]
                            property var kinds: ["torrent", "http_file", "http_zip"]
                            onActivated: archiveDialog.transport = kinds[currentIndex]
                        }
                        Switch {
                            objectName: "archiveAutoCacheSwitch"
                            text: qsTr("Auto-cache")
                            Accessible.description: qsTr("Keeps downloaded archive albums in the auto-cache and seeds them.")
                            checked: archiveDialog.autoCache
                            onToggled: archiveDialog.autoCache = checked
                        }
                        Button {
                            objectName: "archiveDownloadAllButton"
                            text: qsTr("Download all audio")
                            Accessible.description: qsTr("Starts a peerpolisd download for each non-private, non-restricted audio file in this item.")
                            enabled: !archiveDialog.busy && archiveDialog.files.length > 0
                            onClicked: archiveDialog.startDownload()
                            HoverToolTip { text: qsTr("Download every downloadable audio file in this item") }
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Files (%1)").arg(archiveDialog.files.length)
                        color: Theme.textPrimary
                        font.bold: true
                    }
                    Repeater {
                        model: archiveDialog.files
                        delegate: RowLayout {
                            Layout.fillWidth: true
                            Label {
                                Layout.fillWidth: true
                                text: (modelData.name || "") + " • " + (modelData.format || "")
                                    + " • " + Math.round((modelData.size_bytes || 0) / 1048576) + " MiB"
                                    + (modelData.seedable ? " • " + qsTr("seedable") : " • " + qsTr("not seedable"))
                                color: modelData.private || modelData.restricted ? Theme.textMuted : Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                            Button {
                                objectName: "archivePlayButton"
                                text: qsTr("Play")
                                visible: archiveDialog.hasCtrl && !modelData.private && !modelData.restricted
                                onClicked: archiveDialog.playFile(modelData)
                            }
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        Layout.preferredHeight: 1
                        color: Theme.borderSubtle
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Archive downloads")
                        color: Theme.textPrimary
                        font.bold: true
                    }
                    Repeater {
                        model: archiveDialog.jobs
                        delegate: RowLayout {
                            Layout.fillWidth: true
                            Label {
                                Layout.fillWidth: true
                                text: (modelData.identifier || modelData.job_id || "") + " • " + (modelData.state || "")
                                    + " • " + Math.round((modelData.bytes_done || 0) / 1048576) + "/"
                                    + Math.round((modelData.total_bytes || 0) / 1048576) + " MiB"
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }
                            Button {
                                objectName: "archiveCancelButton"
                                text: qsTr("Cancel")
                                visible: modelData.state !== "completed" && modelData.state !== "failed" && modelData.state !== "canceled"
                                onClicked: archiveDialog.cancelJob(modelData.job_id)
                            }
                        }
                    }
                }
            }
        }
    }
}
