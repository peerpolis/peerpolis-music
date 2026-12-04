import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Popup {
    id: root
    objectName: "albumSourcesDialog"

    property string albumMbid: ""
    property string albumTitle: ""
    property string artistName: ""
    property var tracks: []
    property bool loading: false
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
    property string reqCacheId: ""
    property string pendingCacheSourceId: ""
    property int tokenSeq: 0
    property int listIndex: -1

    signal downloadRequested(string sessionId, string sourceId, bool fillUnmatched)
    signal dialogClosed()

    function openFor(mbid, title, artist, trackList) {
        albumMbid = String(mbid || "")
        albumTitle = String(title || "")
        artistName = String(artist || "")
        tracks = trackList || []
        sources = []
        errorText = ""
        statusText = ""
        sessionId = ""
        selectedSourceId = ""
        fillUnmatched = false
        listIndex = -1
        refresh()
        open()
    }

    function refresh() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        if (albumMbid.length === 0 && albumTitle.length === 0) return
        tokenSeq += 1
        clientToken = "as-" + tokenSeq
        loading = true
        errorText = ""
        statusText = ""
        reqResolveId = coreBridge.callAsyncParams("album.sources.resolve", {
            album_mbid: albumMbid,
            album_title: albumTitle,
            artist_name: artistName,
            album_track_count: tracks ? tracks.length : 0,
            client_token: clientToken,
            include_external: includeExternal,
            tracks: tracks || []
        })
    }

    function selectSource(sourceId) {
        selectedSourceId = String(sourceId || "")
    }

    function canDownload(source) {
        if (!source) return false
        if (source.downloadable === false) return false
        return selectedSourceId.length > 0
    }

    function downloadSelected() {
        var src = selectedSource()
        if (!src || !canDownload(src)) return
        if (!src.downloadable) return
        downloadRequested(sessionId, src.source_id, fillUnmatched)
        close()
    }

    function selectedSource() {
        for (var i = 0; i < sources.length; ++i) {
            if (String(sources[i].source_id || "") === selectedSourceId) return sources[i]
        }
        return null
    }

    function cacheOnDebrid(source) {
        if (!source || !source.info_hash || String(source.info_hash).length !== 40) {
            statusText = qsTr("This source has no usable v1 info hash.")
            return
        }
        if (cacheBusy) return
        cacheBusy = true
        pendingCacheSourceId = String(source.source_id || "")
        var payloadTracks = []
        for (var i = 0; i < tracks.length; ++i) {
            var t = tracks[i]
            payloadTracks.push({
                recording_mbid: t.recording_mbid || "",
                title: t.title || "",
                artist_name: t.artist_name || artistName,
                album_title: t.album_title || albumTitle,
                track_number: t.track_number || 0,
                disc_number: t.disc_number || 0,
                duration_ms: t.duration_ms || 0
            })
        }
        reqCacheId = coreBridge.callAsyncParams("debrid.cloud.submit", {
            provider_id: source.debrid_provider_id || "",
            info_hash: source.info_hash,
            info_hash_v2: source.info_hash_v2 || "",
            album_mbid: albumMbid,
            album_title: albumTitle,
            artist_name: artistName,
            tracks: payloadTracks,
            auto_download_after_cache: true
        })
    }

    function sourceRangeLabel(source) {
        if (!source || !source.coverage) return ""
        var c = source.coverage
        var label = String(c.matched_tracks || 0) + "/" + String(c.total_tracks || 0) + " " + qsTr("tracks")
        if (c.complete === false) label = qsTr("at least ") + label
        return label
    }

    function unmatchedText(source) {
        if (!source || !source.unmatched_tracks) return ""
        var names = []
        for (var u = 0; u < Math.min(5, source.unmatched_tracks.length); ++u) names.push(source.unmatched_tracks[u].title)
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

    width: Math.min(720, parent ? parent.width - 32 : 720)
    height: Math.min(620, parent ? parent.height - 32 : 620)
    modal: true
    focus: true
    closePolicy: Popup.CloseOnEscape
    padding: 0

    onOpened: {
        FocusContext.pushEscapeBlocker()
    }
    onClosed: {
        FocusContext.popEscapeBlocker()
        if (loading && reqResolveId.length > 0 && typeof coreBridge !== "undefined" && coreBridge && coreBridge.coreConnected) {
            coreBridge.callAsyncParams("album.sources.cancel", { album_mbid: albumMbid, client_token: clientToken })
        }
        dialogClosed()
    }

    Timer {
        interval: 1000
        repeat: true
        running: root.opened && root.expiresInMs > 0
        onTriggered: root.expiresInMs = Math.max(0, root.expiresInMs - 1000)
    }

    Connections {
        target: typeof coreBridge !== "undefined" && coreBridge ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (method === "album.sources.resolve" && requestId === root.reqResolveId) {
                root.loading = false
                if (!ok) {
                    root.errorText = error && error.length > 0 ? error : qsTr("Could not load album sources.")
                    return
                }
                root.sources = data && data.sources ? data.sources : []
                root.sessionId = data && data.session_id ? String(data.session_id) : ""
                root.expiresInMs = data && data.expires_in_ms ? Number(data.expires_in_ms) : 0
                if (root.sources.length > 0) {
                    root.selectSource(String(root.sources[0].source_id || ""))
                    root.listIndex = 0
                }
                if (root.sources.length === 0) root.errorText = qsTr("No release covers this album yet.")
                return
            }
            if (method === "album.sources.cancel" && requestId === root.reqResolveId) {
                return
            }
            if (method === "debrid.cloud.submit" && requestId === root.reqCacheId) {
                root.cacheBusy = false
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

    contentItem: ColumnLayout {
        spacing: 8

        RowLayout {
            Layout.fillWidth: true
            Layout.margins: 14
            Label {
                Layout.fillWidth: true
                text: qsTr("Album sources — %1").arg(root.albumTitle.length > 0 ? root.albumTitle : root.albumMbid)
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
                elide: Text.ElideRight
            }
            Label {
                visible: root.expiresInMs > 0
                text: qsTr("Expires in %1s").arg(Math.ceil(root.expiresInMs / 1000))
                color: Theme.textMuted
                font.pixelSize: Theme.fontXs
            }
            Button {
                objectName: "albumSourcesRefresh"
                text: qsTr("Refresh")
                enabled: !root.loading
                onClicked: root.refresh()
            }
            ToolButton {
                text: "×"
                onClicked: root.close()
                contentItem: Label { text: "×"; color: Theme.textMuted; font.pixelSize: Theme.fontMd }
            }
        }

        RowLayout {
            Layout.leftMargin: 14
            Layout.rightMargin: 14
            Layout.fillWidth: true
            CheckBox {
                id: externalCheck
                objectName: "albumSourcesExternal"
                text: qsTr("Search external sources (public/Debrid)")
                checked: root.includeExternal
                onToggled: {
                    root.includeExternal = checked
                    root.refresh()
                }
                contentItem: Label {
                    text: externalCheck.text
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    leftPadding: 4
                }
            }
        }

        Label {
            visible: root.loading
            Layout.fillWidth: true
            Layout.margins: 14
            text: qsTr("Resolving releases…")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontSm
        }
        BusyIndicator {
            visible: root.loading
            running: visible
            Layout.alignment: Qt.AlignHCenter
        }
        Label {
            objectName: "albumSourcesError"
            visible: root.errorText.length > 0 && !root.loading
            Layout.fillWidth: true
            Layout.margins: 14
            text: root.errorText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: 14
            Layout.rightMargin: 14
            clip: true
            contentWidth: availableWidth
            visible: !root.loading && root.sources.length > 0

            ColumnLayout {
                width: parent.width
                spacing: 6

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
                                    + (modelData.size_bytes ? " • " + coreBridge.formatBytes(Number(modelData.size_bytes)) : "")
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
                                    visible: modelData.unmatched_count > 0
                                    text: qsTr("%1 missing").arg(modelData.unmatched_count)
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
                                visible: modelData.unmatched_count > 0 && modelData.unmatched_tracks && modelData.unmatched_tracks.length > 0
                                Layout.fillWidth: true
                                text: root.unmatchedText(modelData)
                                color: Theme.textMuted
                                font.pixelSize: 9
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Button {
                                    objectName: "albumSourceDownload_" + String(modelData.source_id || index)
                                    text: modelData.coverage && modelData.coverage.percent < 100
                                        ? qsTr("Download %1 Matched Tracks").arg(modelData.coverage.matched_tracks)
                                        : qsTr("Download from This Source")
                                    enabled: modelData.downloadable === true && root.selectedSourceId === String(modelData.source_id || "")
                                    onClicked: {
                                        root.selectSource(String(modelData.source_id || ""))
                                        root.downloadSelected()
                                    }
                                }
                                Button {
                                    objectName: "albumSourceCache_" + String(modelData.source_id || index)
                                    visible: modelData.requires_debrid_cache === true || (modelData.debrid_status === "not_cached" && modelData.debrid_cloud_status !== "ready")
                                    text: qsTr("Cache on Debrid & Download")
                                    enabled: modelData.info_hash && String(modelData.info_hash).length === 40 && !root.cacheBusy
                                    onClicked: root.cacheOnDebrid(modelData)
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
        }

        Label {
            objectName: "albumSourcesEmpty"
            visible: !root.loading && root.errorText.length === 0 && root.sources.length === 0
            Layout.fillWidth: true
            Layout.margins: 14
            text: qsTr("No release covers this album yet.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        CheckBox {
            id: fillCheck
            objectName: "albumSourcesFillUnmatched"
            visible: {
                var src = root.selectedSource()
                return !!src && Number(src.unmatched_count || 0) > 0
            }
            text: qsTr("Fill missing tracks from other listed releases (mixed sources)")
            checked: root.fillUnmatched
            onToggled: root.fillUnmatched = checked
            Layout.leftMargin: 14
            Layout.rightMargin: 14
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
            Layout.leftMargin: 14
            Layout.rightMargin: 14
            text: root.statusText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.margins: 14
            Item { Layout.fillWidth: true }
            Button {
                objectName: "albumSourcesClose"
                text: qsTr("Cancel")
                onClicked: root.close()
            }
            Button {
                objectName: "albumSourcesDownloadSelected"
                text: qsTr("Download Selected Source")
                enabled: root.canDownload(root.selectedSource())
                onClicked: root.downloadSelected()
            }
        }
    }

}
