import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 57 + 59.1: playlist import preview and result.
//
// Presentation only: the Go core parses the file or resolves the public YouTube
// Music playlist, matches entries, detects duplicates and persists the
// playlist. This dialog never reads the file, never parses JSON, never parses a
// YouTube URL and never decides a match.
Dialog {
    id: root
    objectName: "playlistImportDialog"

    property var playlists: []
    property string defaultPlaylistId: ""
    property bool bridgeAvailable: false
    property bool fileSourceAllowed: true

    // "file" | "youtube"
    property string sourceMode: "file"
    property bool youtubeImportSupported: true
    property string youtubeImportMessage: ""
    property string youtubeSource: ""
    property string youtubeResolvedSource: ""
    property string youtubeCursor: ""
    property int youtubePage: 0
    property int youtubeLoaded: 0
    property bool youtubeAppending: false

    // idle | previewing | ready | importing | done | error
    property string state: "idle"
    property string selectedPath: ""
    property string errorText: ""
    property var preview: null
    property var importResult: null

    readonly property bool youtubeMode: sourceMode === "youtube"
    readonly property bool busy: state === "previewing" || state === "importing"
    readonly property bool creatingNew: targetCombo.currentIndex <= 0
    readonly property var selectedPlaylist: creatingNew ? null : (targetCombo.currentIndex - 1 < playlists.length ? playlists[targetCombo.currentIndex - 1] : null)
    readonly property string targetPlaylistId: selectedPlaylist ? String(selectedPlaylist.id || "") : ""
    readonly property string targetPlaylistName: creatingNew ? nameField.text.trim() : (selectedPlaylist ? String(selectedPlaylist.name || "") : "")
    readonly property bool sourceReady: youtubeMode ? youtubeResolvedSource.length > 0 : selectedPath.length > 0
    readonly property bool canCommit: state === "ready" && sourceReady
        && (creatingNew ? nameField.text.trim().length > 0 : targetPlaylistId.length > 0)

    signal fileSelected(string localPath)
    signal youtubePreviewRequested(string source, string cursor, int limit)
    signal commitRequested()

    title: root.youtubeMode ? qsTr("Import YouTube Music Playlist") : qsTr("Import Playlist")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(560, Overlay.overlay ? Overlay.overlay.width - 32 : 560)
    height: Math.min(580, Overlay.overlay ? Overlay.overlay.height - 32 : 580)
    closePolicy: busy ? Popup.NoAutoClose : (Popup.CloseOnEscape | Popup.CloseOnPressOutside)

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    function targetLabels() {
        var labels = [qsTr("New playlist")]
        for (var i = 0; i < playlists.length; ++i) {
            labels.push(String(playlists[i].name || ""))
        }
        return labels
    }

    function targetIndexFor(playlistId) {
        if (!playlistId || String(playlistId).length === 0) return 0
        for (var i = 0; i < playlists.length; ++i) {
            if (String(playlists[i].id || "") === String(playlistId)) return i + 1
        }
        return 0
    }

    function openWith(playlistId, mode) {
        sourceMode = String(mode || "") === "youtube" || !fileSourceAllowed ? "youtube" : "file"
        selectedPath = ""
        youtubeSource = ""
        if (typeof youtubeSourceField !== "undefined") youtubeSourceField.text = ""
        youtubeResolvedSource = ""
        youtubeCursor = ""
        youtubePage = 0
        youtubeLoaded = 0
        youtubeAppending = false
        errorText = ""
        preview = null
        importResult = null
        state = "idle"
        nameField.text = ""
        targetCombo.currentIndex = targetIndexFor(playlistId && String(playlistId).length > 0 ? String(playlistId) : defaultPlaylistId)
        root.open()
    }

    function setSourceMode(mode) {
        var next = String(mode || "") === "youtube" ? "youtube" : "file"
        if (next === "file" && !root.fileSourceAllowed) return
        if (next === sourceMode) return
        sourceMode = next
        selectedPath = ""
        youtubeSource = ""
        if (typeof youtubeSourceField !== "undefined") youtubeSourceField.text = ""
        youtubeResolvedSource = ""
        youtubeCursor = ""
        youtubePage = 0
        youtubeLoaded = 0
        youtubeAppending = false
        errorText = ""
        preview = null
        importResult = null
        state = "idle"
    }

    function onFileChosen(localPath) {
        if (!localPath || String(localPath).length === 0) {
            applyError(qsTr("This platform didn't give the app a readable file path. Copy the playlist into a folder PeerPolis Music can read, then try again."))
            return
        }
        selectedPath = String(localPath)
        preview = null
        importResult = null
        errorText = ""
        state = "previewing"
        fileSelected(selectedPath)
    }

    function requestYouTubePreview(append) {
        if (!root.youtubeImportSupported) {
            root.applyError(root.youtubeImportMessage.length > 0
                ? root.youtubeImportMessage
                : qsTr("Update PeerPolis Core to import YouTube Music playlists."))
            return
        }
        var source = append ? root.youtubeResolvedSource : String(root.youtubeSource || "").trim()
        if (source.length === 0) {
            root.applyError(qsTr("Paste a public YouTube Music playlist link or id to preview it."))
            return
        }
        if (append && root.youtubeCursor.length === 0) return
        root.youtubeAppending = !!append
        root.errorText = ""
        root.state = "previewing"
        root.youtubePreviewRequested(source, append ? root.youtubeCursor : "", 50)
    }

    function resetYouTubePreviewForEdit() {
        if (root.state === "previewing" || root.state === "importing") return
        root.youtubeResolvedSource = ""
        root.youtubeCursor = ""
        root.youtubePage = 0
        root.youtubeLoaded = 0
        root.youtubeAppending = false
        root.preview = null
        root.importResult = null
        root.errorText = ""
        root.state = "idle"
    }

    function applyPreview(data) {
        preview = data
        importResult = null
        errorText = ""
        state = "ready"
        if (creatingNew && nameField.text.trim().length === 0 && data && data.suggested_name) {
            nameField.text = String(data.suggested_name)
        }
    }

    function applyYouTubePreview(data) {
        var append = root.youtubeAppending
        root.youtubeAppending = false
        root.preview = data
        root.importResult = null
        root.errorText = ""
        root.state = "ready"
        root.youtubeResolvedSource = String(data && (data.source_playlist_id || data.playlist_id) || root.youtubeResolvedSource)
        root.youtubeCursor = data && data.next_cursor ? String(data.next_cursor) : ""
        root.youtubePage = append ? root.youtubePage + 1 : 1
        root.youtubeLoaded = Number(data && (data.detected_entries || (data.items ? data.items.length : 0)) || 0)
        if (root.creatingNew && nameField.text.trim().length === 0 && data && data.suggested_name) {
            nameField.text = String(data.suggested_name)
        }
    }

    function applyResult(data) {
        preview = data
        importResult = data
        errorText = ""
        state = "done"
    }

    function errorCopyForCode(code) {
        switch (String(code || "")) {
        case "unsupported": return qsTr("Update PeerPolis Core to import YouTube Music playlists.")
        case "invalid_argument": return qsTr("That doesn't look like a YouTube Music playlist link.")
        case "youtube_disabled": return qsTr("YouTube Music is disabled in Settings → Addons.")
        case "youtube_binary_missing": return qsTr("Install yt-dlp to import YouTube Music playlists.")
        case "youtube_restricted": return qsTr("YouTube requires sign-in or an age check for this playlist.")
        case "playlist_unavailable": return qsTr("That playlist is private or no longer exists.")
        case "upstream_unavailable": return qsTr("YouTube Music didn't answer. Try again.")
        case "empty_playlist": return qsTr("That playlist has no tracks to import.")
        case "no_matches": return qsTr("None of these tracks could be matched in your library.")
        default: return ""
        }
    }

    function applyError(message, code) {
        var mapped = root.youtubeMode ? root.errorCopyForCode(code) : ""
        errorText = mapped.length > 0
            ? mapped
            : (message && String(message).length > 0 ? String(message) : qsTr("The import failed unexpectedly. Nothing was changed."))
        youtubeAppending = false
        state = "error"
    }

    function currentData() {
        return importResult ? importResult : preview
    }

    function summaryText() {
        if (state === "error") return errorText
        if (state === "previewing") return root.youtubeMode ? qsTr("Resolving the playlist…") : qsTr("Reading the playlist…")
        if (state === "importing") return qsTr("Importing…")
        var data = currentData()
        if (!data) {
            if (root.youtubeMode) {
                return root.youtubeSource.length > 0
                    ? qsTr("Preview the playlist to see what will be imported.")
                    : qsTr("Paste a public YouTube Music playlist link or id to preview it.")
            }
            return selectedPath.length > 0 ? qsTr("Choose a file to preview it.") : qsTr("Choose an .m3u, .m3u8 or .json playlist file to preview it.")
        }
        var entries = Number(data.detected_entries || 0)
        if (entries === 0) return qsTr("That playlist has no entries.")
        if (state === "done") {
            var added = Number(data.added || 0)
            var duplicates = Number(data.duplicates || 0)
            var unmatched = Number(data.unmatched || 0)
            if (added === 0 && duplicates > 0 && unmatched === 0) {
                return qsTr("Nothing to import: all %1 entries are already in this playlist.").arg(entries)
            }
            if (added === 0 && unmatched === entries) {
                return qsTr("No entries could be matched to your library, so no playlist was created. Check the file and try again.")
            }
            return qsTr("Imported %1 of %2 entries into \"%3\". %4 duplicates skipped, %5 unmatched.")
                .arg(added).arg(entries).arg(targetPlaylistName).arg(duplicates).arg(unmatched)
        }
        if (root.youtubeMode) {
            var heading = root.youtubeHeadingText()
            var pageText = qsTr("page %1: %2 new, %3 duplicate(s), %4 unmatched.")
                .arg(root.youtubePage).arg(Number(data.would_add || 0)).arg(Number(data.duplicates || 0)).arg(Number(data.unmatched || 0))
            return heading.length > 0 ? heading + " — " + pageText : pageText
        }
        return qsTr("%1 entries found: %2 new, %3 duplicate(s), %4 unmatched.")
            .arg(entries).arg(Number(data.would_add || 0)).arg(Number(data.duplicates || 0)).arg(Number(data.unmatched || 0))
    }

    function youtubeHeadingText() {
        var data = currentData()
        if (!data) return ""
        var title = String(data.title || "")
        var channel = String(data.channel || "")
        if (title.length > 0 && channel.length > 0) return qsTr("“%1” by %2").arg(title).arg(channel)
        if (title.length > 0) return qsTr("“%1”").arg(title)
        if (channel.length > 0) return channel
        return ""
    }

    function youtubePageText() {
        var data = currentData()
        if (!data) return ""
        var total = Number(data.total || 0)
        if (total > 0) {
            return qsTr("Page %1 · %2 loaded · %3 in playlist").arg(root.youtubePage).arg(root.youtubeLoaded).arg(total)
        }
        return qsTr("Page %1 · %2 loaded").arg(root.youtubePage).arg(root.youtubeLoaded)
    }

    function actionLabel(action) {
        switch (String(action || "")) {
        case "add": return qsTr("new")
        case "duplicate_in_file": return root.youtubeMode ? qsTr("repeated in playlist") : qsTr("repeated in file")
        case "duplicate_in_playlist": return qsTr("already in playlist")
        default: return qsTr("unmatched")
        }
    }

    function tierLabel(tier) {
        switch (String(tier || "")) {
        case "peerpolis_key": return qsTr("PeerPolis key")
        case "json_mbid": return qsTr("MBID")
        case "provider_id": return qsTr("Provider ID")
        case "library_metadata": return qsTr("library metadata")
        case "track_source_cache": return qsTr("Track Source Cache")
        default: return ""
        }
    }

    function reasonLabel(reason) {
        switch (String(reason || "")) {
        case "url_not_fetched": return qsTr("URL entry, never fetched")
        case "missing_location": return qsTr("no location line")
        case "missing_title": return qsTr("no title or MBID")
        case "metadata_missing": return qsTr("no metadata in this export")
        case "no_local_match": return qsTr("no local match")
        default: return qsTr("no local match")
        }
    }

    function displayText(item) {
        if (!item) return ""
        var display = String(item.display || "")
        if (display.length === 0 && item.artist && item.title) display = String(item.artist) + " - " + String(item.title)
        if (display.length === 0) display = qsTr("(URL entry, not fetched)")
        return display
    }

    function entriesText() {
        var data = currentData()
        if (!data || !data.entries) return ""
        var lines = []
        for (var i = 0; i < data.entries.length; ++i) {
            var entry = data.entries[i]
            var tier = tierLabel(entry.match_tier)
            lines.push((Number(entry.index || 0) + 1) + ". " + actionLabel(entry.action)
                + (tier.length > 0 ? " · " + tier : "") + " — " + displayText(entry))
        }
        if (data.entries_truncated) lines.push(qsTr("… and more entries (preview capped at 50)."))
        return lines.join("\n")
    }

    function unmatchedText() {
        var data = currentData()
        if (!data || !data.unmatched_entries || data.unmatched_entries.length === 0) return ""
        var lines = []
        for (var i = 0; i < data.unmatched_entries.length; ++i) {
            var entry = data.unmatched_entries[i]
            lines.push((Number(entry.index || 0) + 1) + ". " + displayText(entry) + " — " + reasonLabel(entry.reason))
        }
        if (Number(data.unmatched || 0) > data.unmatched_entries.length) {
            lines.push(qsTr("… and %1 more unmatched entries.").arg(Number(data.unmatched || 0) - data.unmatched_entries.length))
        }
        return lines.join("\n")
    }

    function copyUnmatched() {
        var text = unmatchedText()
        if (text.length > 0 && typeof coreBridge !== "undefined" && coreBridge && typeof coreBridge.copyToClipboard === "function") {
            coreBridge.copyToClipboard(text)
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceXs

            Button {
                objectName: "playlistImportSourceFileButton"
                text: qsTr("File")
                visible: root.fileSourceAllowed
                Layout.preferredWidth: visible ? implicitWidth : 0
                enabled: !root.busy
                Accessible.name: qsTr("Import from a playlist file")
                Accessible.description: qsTr("Choose an M3U, M3U8 or JSON playlist from this device")
                HoverToolTip { text: qsTr("Match entries from a local playlist file") }
                onClicked: root.setSourceMode("file")
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: root.youtubeMode ? Theme.bgSurface : Theme.accent
                    border.color: root.youtubeMode ? Theme.borderSubtle : Theme.accent
                }
                contentItem: Label {
                    text: parent.text
                    color: root.youtubeMode ? Theme.textSecondary : Theme.bgCanvas
                    font.pixelSize: Theme.fontXs
                    font.bold: !root.youtubeMode
                    leftPadding: 12
                    rightPadding: 12
                }
            }

            Button {
                objectName: "playlistImportSourceYouTubeButton"
                text: qsTr("YouTube Music")
                enabled: !root.busy
                Accessible.name: qsTr("Import from a public YouTube Music playlist")
                Accessible.description: qsTr("Resolve a public playlist link or id through PeerPolis Core, then match its tracks locally")
                HoverToolTip { text: qsTr("Resolve a public YouTube Music playlist without downloading it") }
                onClicked: root.setSourceMode("youtube")
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: root.youtubeMode ? Theme.accent : Theme.bgSurface
                    border.color: root.youtubeMode ? Theme.accent : Theme.borderSubtle
                }
                contentItem: Label {
                    text: parent.text
                    color: root.youtubeMode ? Theme.bgCanvas : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    font.bold: root.youtubeMode
                    leftPadding: 12
                    rightPadding: 12
                }
            }

            Item { Layout.fillWidth: true }
        }

        RowLayout {
            objectName: "playlistImportFileRow"
            Layout.fillWidth: true
            visible: root.fileSourceAllowed && !root.youtubeMode
            spacing: Theme.spaceSm

            Button {
                objectName: "playlistImportChooseFileButton"
                text: qsTr("Choose File…")
                enabled: root.bridgeAvailable && !root.busy
                Accessible.name: qsTr("Choose a playlist file to import")
                Accessible.description: qsTr("Opens a file picker for .m3u, .m3u8 and .json playlists")
                onClicked: fileDialog.open()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
            }

            Label {
                objectName: "playlistImportFileLabel"
                Layout.fillWidth: true
                text: root.selectedPath.length > 0 ? String(root.selectedPath).split(/[\\/]/).pop() : qsTr("No file chosen")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                elide: Text.ElideMiddle
            }
        }

        RowLayout {
            objectName: "playlistImportYouTubeSourceRow"
            Layout.fillWidth: true
            visible: root.youtubeMode
            spacing: Theme.spaceSm

            TextField {
                id: youtubeSourceField
                objectName: "playlistImportYouTubeSourceField"
                Layout.fillWidth: true
                text: root.youtubeSource
                placeholderText: qsTr("https://music.youtube.com/playlist?list=PL… or PL…")
                enabled: !root.busy && root.youtubeImportSupported
                Accessible.name: qsTr("Public YouTube Music playlist link or id")
                Accessible.description: qsTr("Paste a public playlist URL or a bare PL identifier; private playlists cannot be imported")
                color: Theme.textPrimary
                placeholderTextColor: Theme.textMuted
                background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                onTextChanged: {
                    if (root.youtubeSource !== text) {
                        root.youtubeSource = text
                        root.resetYouTubePreviewForEdit()
                    }
                }
            }

            Button {
                objectName: "playlistImportYouTubePreviewButton"
                text: qsTr("Preview")
                enabled: root.youtubeImportSupported && !root.busy && String(root.youtubeSource || "").trim().length > 0
                Accessible.name: qsTr("Preview the YouTube Music playlist")
                Accessible.description: qsTr("Resolves the first page without downloading anything, then matches it against your library")
                HoverToolTip { text: qsTr("Resolution never downloads, pins or plays a track") }
                onClicked: root.requestYouTubePreview(false)
                background: Rectangle { radius: Theme.radiusPill; color: parent.enabled ? Theme.accent : Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.bgCanvas : Theme.textMuted; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: 12; rightPadding: 12 }
            }
        }

        Label {
            id: youtubeImportNoticeLabel
            objectName: "playlistImportYouTubeNotice"
            property bool hintStateBearing: true
            readonly property string stateName: qsTr("YouTube Music playlist import availability")
            readonly property string stateHint: root.youtubeImportMessage.length > 0
                ? root.youtubeImportMessage : qsTr("Update PeerPolis Core to import YouTube Music playlists.")
            Layout.fillWidth: true
            visible: root.youtubeMode && !root.youtubeImportSupported
            text: stateHint
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.name: stateName
            Accessible.description: stateHint
            HoverToolTip { text: youtubeImportNoticeLabel.stateHint }
        }

        RowLayout {
            objectName: "playlistImportYouTubePageRow"
            Layout.fillWidth: true
            visible: root.youtubeMode && root.currentData() !== null && root.state !== "error"
            spacing: Theme.spaceSm

            Label {
                id: youtubePageLabel
                objectName: "playlistImportYouTubePageLabel"
                property bool hintStateBearing: true
                readonly property string stateName: qsTr("YouTube Music playlist preview page")
                readonly property string stateHint: root.youtubePageText()
                Layout.fillWidth: true
                text: root.youtubePageText()
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                elide: Text.ElideRight
                Accessible.name: stateName
                Accessible.description: stateHint
                HoverToolTip { text: youtubePageLabel.stateHint }
            }

            Button {
                objectName: "playlistImportYouTubeNextButton"
                text: qsTr("Load more")
                visible: root.youtubeCursor.length > 0
                enabled: !root.busy
                Accessible.name: qsTr("Load the next page of the playlist preview")
                Accessible.description: qsTr("Fetches the next page through PeerPolis Core without importing or downloading anything")
                onClicked: root.requestYouTubePreview(true)
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Label {
                text: qsTr("Add to")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }

            ComboBox {
                id: targetCombo
                objectName: "playlistImportTargetCombo"
                Layout.fillWidth: true
                model: root.targetLabels()
                enabled: !root.busy
                Accessible.name: qsTr("Playlist to import into")
                Accessible.description: qsTr("Choose an existing playlist or create a new one from the imported entries")
            }
        }

        TextField {
            id: nameField
            objectName: "playlistImportNameField"
            Layout.fillWidth: true
            visible: root.creatingNew
            placeholderText: qsTr("New playlist name")
            enabled: !root.busy
            Accessible.name: qsTr("New playlist name")
            Accessible.description: root.youtubeMode
                ? qsTr("The name for the playlist created from this YouTube Music playlist")
                : qsTr("The name for the playlist created from this file")
            color: Theme.textPrimary
            placeholderTextColor: Theme.textMuted
            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
        }

        Label {
            objectName: "playlistImportSummaryLabel"
            property bool hintStateBearing: true
            readonly property string stateHint: root.summaryText()
            readonly property string stateName: qsTr("Import status")
            Layout.fillWidth: true
            text: root.summaryText()
            color: root.state === "error" ? Theme.statusError : Theme.textPrimary
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
            Accessible.name: stateName
            Accessible.description: stateHint
            HoverToolTip {
                text: root.youtubeMode
                    ? qsTr("Counts cover the current page; Import scans up to 5,000 entries from the start of the playlist")
                    : qsTr("Counts cover every entry in the file; only the first 50 preview rows are listed below")
            }
        }

        BusyIndicator {
            objectName: "playlistImportBusyIndicator"
            running: root.busy
            visible: root.busy
            Layout.alignment: Qt.AlignHCenter
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            clip: true
            TextArea {
                objectName: "playlistImportPreviewArea"
                readOnly: true
                selectByMouse: true
                text: root.entriesText()
                color: Theme.textPrimary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                Accessible.name: qsTr("Playlist import preview")
                background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
            }
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.preferredHeight: 96
            visible: root.unmatchedText().length > 0
            clip: true
            TextArea {
                objectName: "playlistImportUnmatchedArea"
                readOnly: true
                selectByMouse: true
                text: root.unmatchedText()
                color: Theme.textSecondary
                font.family: "monospace"
                font.pixelSize: Theme.fontXs
                Accessible.name: qsTr("Unmatched playlist entries")
                Accessible.description: qsTr("Entries that could not be matched locally; they are never fetched from the network")
                background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                objectName: "playlistImportCopyUnmatchedButton"
                text: qsTr("Copy unmatched")
                enabled: root.unmatchedText().length > 0
                Accessible.name: qsTr("Copy unmatched playlist entries")
                Accessible.description: qsTr("Copies the unmatched entries to the clipboard so you can fix the file")
                onClicked: root.copyUnmatched()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
            }

            Item { Layout.fillWidth: true }

            Button {
                objectName: "playlistImportCancelButton"
                text: root.state === "done" || root.state === "error" ? qsTr("Close") : qsTr("Cancel")
                enabled: root.state !== "importing"
                Accessible.name: text
                onClicked: root.close()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
            }

            Button {
                objectName: "playlistImportCommitButton"
                text: qsTr("Import")
                enabled: root.canCommit
                Accessible.name: qsTr("Import the matched tracks")
                Accessible.description: qsTr("Adds the matched entries to the chosen playlist; duplicates are skipped")
                HoverToolTip { text: qsTr("Adds every matched entry to the chosen playlist in one transaction") }
                onClicked: {
                    if (!root.canCommit) return
                    root.state = "importing"
                    root.commitRequested()
                }
                background: Rectangle { radius: Theme.radiusPill; color: root.canCommit ? Theme.accent : Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: root.canCommit ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
            }
        }
    }

    FileDialog {
        id: fileDialog
        title: qsTr("Choose a playlist file")
        nameFilters: [
            qsTr("Playlist files (*.m3u *.m3u8 *.json)"),
            qsTr("M3U playlists (*.m3u *.m3u8)"),
            qsTr("JSON playlists (*.json)"),
            qsTr("All files (*)")
        ]
        onAccepted: {
            var local = ""
            if (typeof coreBridge !== "undefined" && coreBridge && typeof coreBridge.toLocalPath === "function") {
                local = coreBridge.toLocalPath(selectedFile)
            }
            root.onFileChosen(local)
        }
    }
}
