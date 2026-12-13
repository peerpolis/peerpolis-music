import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 69: guided "bring your library" wizard.
//
// Presentation only: the Go core detects the export, matches entries and writes
// them. This dialog never parses a file, never decides a match and never
// contacts a network service. The YouTube Music link is handed to the existing
// M59.1 dialog instead of being reimplemented here.

Dialog {
    id: root
    objectName: "migrationWizard"

    property bool bridgeAvailable: false
    // idle | previewing | applying | ready | done | error
    property string phase: "idle"
    // 0 source, 1 files, 2 preview, 3 review, 4 apply, 5 report
    property int step: 0
    property string sourceMode: ""
    property var files: []
    property var previews: []
    property var reviewData: null
    property string reviewTitle: ""
    property int reviewIndex: -1
    property var applySessions: []
    property int applyDone: 0
    property int applyTotal: 0
    property string errorText: ""
    property string exportErrorText: ""
    property var playlists: []
    property var exportSaved: null

    signal previewRequested()
    signal reviewRequested(string path, int playlistIndex)
    signal applyRequested()
    signal exportRequested(string playlistId, string format, string path)
    signal youtubeLinkRequested()

    readonly property bool busy: phase === "previewing" || phase === "applying"
    readonly property bool canPreview: files.length > 0 && bridgeAvailable && !busy
    readonly property bool canApply: previews.length > 0 && bridgeAvailable && !busy
    readonly property bool hasUnmatched: unmatchedText().length > 0

    function openWizard() {
        step = 0
        sourceMode = ""
        files = []
        previews = []
        reviewData = null
        reviewTitle = ""
        reviewIndex = -1
        applySessions = []
        applyDone = 0
        applyTotal = 0
        errorText = ""
        exportErrorText = ""
        exportSaved = null
        phase = "idle"
        root.open()
    }

    function resetForSource(mode) {
        sourceMode = mode
        files = []
        previews = []
        reviewData = null
        errorText = ""
        phase = "idle"
        step = 1
    }

    function addLocalFiles(paths) {
        var next = files.slice()
        for (var i = 0; i < paths.length; ++i) {
            var path = String(paths[i] || "")
            if (path.length === 0) continue
            var duplicate = false
            for (var j = 0; j < next.length; ++j) {
                if (next[j].path === path) { duplicate = true; break }
            }
            if (!duplicate) next.push({ path: path, name: baseName(path) })
        }
        files = next
        previews = []
        reviewData = null
        errorText = ""
        phase = "idle"
    }

    function removeFiles() {
        files = []
        previews = []
        reviewData = null
        errorText = ""
        phase = "idle"
    }

    function baseName(path) {
        var parts = String(path).split(/[\\/]/)
        return parts.length > 0 ? parts[parts.length - 1] : String(path)
    }

    function fileListText() {
        if (files.length === 0) return qsTr("No files chosen yet.")
        var lines = []
        for (var i = 0; i < files.length; ++i) lines.push(String(i + 1) + ". " + files[i].name)
        return lines.join("\n")
    }

    function stepTitle() {
        switch (step) {
        case 0: return qsTr("Where are you coming from?")
        case 1: return qsTr("Choose your export files")
        case 2: return qsTr("Preview")
        case 3: return qsTr("Review unmatched")
        case 4: return qsTr("Import")
        case 5: return qsTr("Report")
        default: return qsTr("Bring your library")
        }
    }

    function stepText() {
        return qsTr("Step %1 of 6 · %2").arg(step + 1).arg(stepTitle())
    }

    function sourceName() {
        switch (sourceMode) {
        case "spotify": return qsTr("Spotify export")
        case "youtube_takeout": return qsTr("YouTube Music Takeout")
        case "playlist_file": return qsTr("Playlist file")
        default: return qsTr("Migration")
        }
    }

    function sourceHint() {
        switch (sourceMode) {
        case "spotify": return qsTr("Pick Playlist*.json and YourLibrary.json from your Spotify data export.")
        case "youtube_takeout": return qsTr("Pick music library songs.csv, the per-playlist CSVs, or the Takeout .zip.")
        case "playlist_file": return qsTr("Pick an .m3u, .m3u8, or PeerPolis .json playlist.")
        default: return qsTr("Choose a source first.")
        }
    }

    function allPlaylists() {
        var out = []
        for (var i = 0; i < previews.length; ++i) {
            var data = previews[i].data
            if (!data || !data.playlists) continue
            for (var j = 0; j < data.playlists.length; ++j) {
                var item = data.playlists[j]
                out.push({
                    path: previews[i].path,
                    sourceName: previews[i].name,
                    index: Number(item.index),
                    name: String(item.name || ""),
                    wouldAdd: Number(item.would_add || 0),
                    duplicates: Number(item.duplicates_in_playlist || 0) + Number(item.duplicates_in_file || 0),
                    unmatched: Number(item.unmatched || 0),
                    skipped: 0
                })
            }
        }
        return out
    }

    function hasLikedPreview() {
        for (var i = 0; i < previews.length; ++i) {
            if (previews[i].data && previews[i].data.liked) return true
        }
        return false
    }

    function total(field) {
        var sum = 0
        for (var i = 0; i < previews.length; ++i) {
            var data = previews[i].data
            if (!data || !data.totals) continue
            sum += Number(data.totals[field] || 0)
        }
        return sum
    }

    function likedTotals(field) {
        var sum = 0
        for (var i = 0; i < previews.length; ++i) {
            var data = previews[i].data
            if (!data || !data.liked) continue
            sum += Number(data.liked[field] || 0)
        }
        return sum
    }

    function summaryText() {
        if (phase === "previewing") return qsTr("Reading the export files…")
        if (phase === "applying") return qsTr("Importing…")
        if (errorText.length > 0) return errorText
        if (previews.length === 0) return qsTr("Choose files, then preview them. Nothing has been imported yet.")
        var lines = []
        var liked = likedTotals("detected")
        if (liked > 0) {
            lines.push(qsTr("Liked songs: %1 found · %2 match your library · %3 already liked · %4 new · %5 added without a local match")
                .arg(liked)
                .arg(likedTotals("matched"))
                .arg(likedTotals("duplicates"))
                .arg(likedTotals("new"))
                .arg(likedTotals("identity_only")))
        }
        var rows = allPlaylists()
        for (var i = 0; i < rows.length; ++i) {
            lines.push(qsTr("“%1” — %2 new · %3 already present · %4 unmatched")
                .arg(rows[i].name).arg(rows[i].wouldAdd).arg(rows[i].duplicates).arg(rows[i].unmatched))
        }
        if (lines.length === 0) lines.push(qsTr("No tracks could be read from these files."))
        lines.push(qsTr("Nothing has been imported yet. Counts include duplicates."))
        return lines.join("\n")
    }

    function warningsText() {
        var codes = []
        for (var i = 0; i < previews.length; ++i) {
            var data = previews[i].data
            if (!data) continue
            if (data.warnings) {
                for (var j = 0; j < data.warnings.length; ++j) {
                    if (codes.indexOf(data.warnings[j]) < 0) codes.push(data.warnings[j])
                }
            }
            if (data.files) {
                for (var k = 0; k < data.files.length; ++k) {
                    // no per-file warnings are exposed separately
                }
            }
        }
        var lines = []
        if (codes.indexOf("matching_limited") >= 0) lines.push(qsTr("Your library is large, so matching was limited to the first 100,000 tracks."))
        if (codes.indexOf("unsafe_member") >= 0) lines.push(qsTr("Some files in that archive were skipped because their names are unsafe."))
        if (codes.indexOf("mixed_sources") >= 0) lines.push(qsTr("The archive contains more than one source; every readable file was previewed."))
        if (codes.indexOf("missing_provider_id") >= 0) lines.push(qsTr("Some rows had no provider id; they can still match by artist and title."))
        if (codes.indexOf("unsupported_member") >= 0) lines.push(qsTr("Some files in that archive were not an export this app understands."))
        return lines.join("\n")
    }

    function emptyLibraryNotice() {
        if (previews.length === 0 || phase === "error") return ""
        var matched = total("matched")
        var unmatched = total("unmatched")
        if (matched === 0 && unmatched > 0) {
            return qsTr("None of these entries match your library yet. Liked songs can be imported as new entries; playlist tracks need a local match. Import liked songs first, then preview the playlists again.")
        }
        return ""
    }

    function reviewLabels() {
        var rows = allPlaylists()
        var labels = []
        for (var i = 0; i < rows.length; ++i) {
            labels.push(rows[i].name + " (" + rows[i].sourceName + ")")
        }
        if (labels.length === 0) labels.push(qsTr("No playlists"))
        return labels
    }

    function selectReview(index) {
        var rows = allPlaylists()
        if (index < 0 || index >= rows.length) return
        reviewIndex = index
        reviewTitle = rows[index].name
        reviewRequested(rows[index].path, rows[index].index)
    }

    function unmatchedText() {
        var data = reviewData
        if (!data) return ""
        var lines = []
        if (data.liked && data.liked.skipped) {
            for (var i = 0; i < data.liked.skipped.length; ++i) {
                var skip = data.liked.skipped[i]
                lines.push(qsTr("Skipped %1 liked rows: %2").arg(skip.count).arg(reasonLabel(skip.reason)))
            }
        }
        var skipRow = null
        if (data.playlists) {
            for (var p = 0; p < data.playlists.length; ++p) {
                if (Number(data.playlists[p].index) === reviewIndex) skipRow = data.playlists[p]
            }
        }
        if (skipRow) {
            for (var w = 0; w < skipRow.warnings.length; ++w) {
                // warnings are already surfaced on the preview step
            }
        }
        if (data.unmatched_entries) {
            for (var u = 0; u < data.unmatched_entries.length; ++u) {
                var entry = data.unmatched_entries[u]
                lines.push((Number(entry.index || 0) + 1) + ". " + displayText(entry) + " — " + reasonLabel(entry.reason))
            }
            if (Number(data.unmatched || 0) > data.unmatched_entries.length) {
                lines.push(qsTr("… and %1 more unmatched entries.").arg(Number(data.unmatched || 0) - data.unmatched_entries.length))
            }
        }
        if (lines.length === 0) return qsTr("No unmatched entries in this playlist.")
        return lines.join("\n")
    }

    function displayText(item) {
        if (!item) return ""
        var text = String(item.display || "")
        if (text.length === 0 && item.artist && item.title) text = String(item.artist) + " - " + String(item.title)
        if (text.length === 0) text = qsTr("(no title)")
        return text
    }

    function reasonLabel(reason) {
        switch (String(reason || "")) {
        case "no_local_match": return qsTr("no local match")
        case "missing_title": return qsTr("no title or MBID")
        case "metadata_missing": return qsTr("no metadata in this export")
        case "local_file": return qsTr("local file")
        case "podcast_episode": return qsTr("podcast episode")
        case "audiobook": return qsTr("audiobook")
        case "unavailable_item": return qsTr("unavailable item")
        case "missing_provider_id": return qsTr("no provider id")
        case "url_not_fetched": return qsTr("URL entry, never fetched")
        case "missing_location": return qsTr("no location line")
        default: return qsTr("no local match")
        }
    }

    function copyUnmatched() {
        var text = unmatchedText()
        if (text.length > 0) root.copyText(text)
    }

    function copyReport() {
        var text = reportText()
        if (text.length > 0) root.copyText(text)
    }

    function copyText(text) {
        if (typeof coreBridge !== "undefined" && coreBridge && typeof coreBridge.copyToClipboard === "function") {
            coreBridge.copyToClipboard(text)
        }
    }

    function reportText() {
        if (applySessions.length === 0) return qsTr("Nothing has been imported yet.")
        var lines = []
        var addedPlaylists = 0
        var addedTracks = 0
        var addedLikes = 0
        var duplicates = 0
        var unmatched = 0
        for (var i = 0; i < applySessions.length; ++i) {
            var data = applySessions[i].data
            if (!data) continue
            if (data.liked) {
                addedLikes += Number(data.liked.added || 0)
                duplicates += Number(data.liked.duplicates || 0)
            }
            if (data.results) {
                for (var j = 0; j < data.results.length; ++j) {
                    var result = data.results[j]
                    if (result.status === "ok") {
                        if (Number(result.added) > 0) addedPlaylists += 1
                        addedTracks += Number(result.added || 0)
                        duplicates += Number(result.duplicates_in_playlist || 0) + Number(result.duplicates_in_file || 0)
                        unmatched += Number(result.unmatched || 0)
                    } else if (result.status === "failed") {
                        lines.push(qsTr("“%1” failed: %2").arg(String(result.name || "")).arg(errorCopy(result.error_code)))
                    } else if (result.status === "not_attempted") {
                        lines.push(qsTr("“%1” was not attempted.").arg(String(result.name || "")))
                    }
                }
            }
        }
        lines.unshift(qsTr("Imported %1 playlists (%2 tracks) and %3 liked songs. %4 tracks were already present, %5 didn't match.")
            .arg(addedPlaylists).arg(addedTracks).arg(addedLikes).arg(duplicates).arg(unmatched))
        if (addedPlaylists === 0 && addedTracks === 0 && addedLikes === 0) {
            lines[0] = qsTr("Nothing new was imported: every readable row was already present.")
        }
        lines.push(qsTr("Favorite albums, followed artists and play history aren't imported yet."))
        return lines.join("\n")
    }

    function errorCopy(code) {
        switch (String(code || "")) {
        case "file_changed": return qsTr("The file changed since the preview")
        case "playlist_not_found": return qsTr("The playlist no longer exists")
        case "playlist_not_static": return qsTr("Smart playlists can't receive imported tracks")
        case "file_too_large": return qsTr("The file is too large")
        case "too_many_entries": return qsTr("The file has too many entries")
        case "permission_denied": return qsTr("The file can't be read")
        default: return qsTr("The import failed unexpectedly")
        }
    }

    function applyFatal() {
        for (var i = 0; i < applySessions.length; ++i) {
            var data = applySessions[i].data
            if (!data || !data.failed) continue
            for (var j = 0; j < data.failed.length; ++j) {
                var code = String(data.failed[j].error_code || "")
                if (code === "store_error" || code === "permission_denied" || code === "file_changed" || code === "unsafe_path") return true
            }
        }
        return false
    }

    // --- host callbacks -----------------------------------------------------

    function completePreview(results) {
        previews = results
        phase = "ready"
        errorText = ""
        step = 2
    }

    function failPreview(message) {
        phase = "error"
        errorText = String(message || qsTr("The preview failed unexpectedly. Nothing was changed."))
    }

    function beginApply(totalBatches) {
        applySessions = []
        applyDone = 0
        applyTotal = Math.max(1, totalBatches)
        phase = "applying"
        errorText = ""
        step = 4
    }

    function applyProgress(done) {
        applyDone = done
    }

    function addApplySession(path, data) {
        var next = applySessions.slice()
        next.push({ path: path, data: data })
        applySessions = next
    }

    function completeApply() {
        phase = "done"
        step = 5
    }

    function failApply(message) {
        phase = "error"
        errorText = String(message || qsTr("The import failed unexpectedly. Nothing was changed for the current playlist."))
    }

    function exportFinished(ok, data, message) {
        if (ok && data) {
            exportErrorText = ""
            exportSaved = data
        } else {
            exportSaved = null
            exportErrorText = String(message || qsTr("We couldn't save the export. Check free space and try again."))
        }
    }

    function exportStatusText() {
        if (exportSaved) return qsTr("Saved %1 (%2 bytes).").arg(String(exportSaved.filename || "")).arg(Number(exportSaved.bytes || 0))
        if (exportErrorText.length > 0) return exportErrorText
        return qsTr("Choose a playlist and a format, then save it to a file.")
    }

    function selectedExportPlaylistId() {
        var index = exportPlaylistCombo.currentIndex
        if (index < 0 || index >= playlists.length) return ""
        return String(playlists[index].id || "")
    }

    function exportFormat() {
        return exportFormatCombo.currentIndex === 1 ? "json" : "m3u"
    }

    function suggestedExportName() {
        var index = exportPlaylistCombo.currentIndex
        var name = index >= 0 && index < playlists.length ? String(playlists[index].name || "playlist") : "playlist"
        var safe = name.replace(/[^A-Za-z0-9_-]+/g, "_")
        if (safe.length === 0) safe = "playlist"
        return safe + "." + (exportFormatCombo.currentIndex === 1 ? "json" : "m3u8")
    }

    function applyLabel() {
        if (phase === "applying") return qsTr("Importing…")
        if (phase === "done") return qsTr("Imported")
        return qsTr("Import")
    }

    title: qsTr("Bring your library")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(760, Overlay.overlay ? Overlay.overlay.width - 32 : 760)
    height: Math.min(680, Overlay.overlay ? Overlay.overlay.height - 32 : 680)
    closePolicy: busy ? Popup.NoAutoClose : (Popup.CloseOnEscape | Popup.CloseOnPressOutside)

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            id: stepLabel
            objectName: "migrationStepIndicator"
            property bool hintStateBearing: true
            readonly property string stateName: qsTr("Migration step")
            readonly property string stateHint: root.stepText()
            Layout.fillWidth: true
            text: root.stepText()
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
            Accessible.name: stateName
            Accessible.description: stateHint
            HoverToolTip { text: stepLabel.stateHint }
        }

        StackLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            currentIndex: root.step

            // Step 0: source.
            ColumnLayout {
                spacing: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Import playlists and liked songs from a Spotify data export or a YouTube Music Takeout. Nothing is uploaded and no streaming service is contacted.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }
                Button {
                    objectName: "migrationSourceSpotifyButton"
                    Layout.fillWidth: true
                    text: qsTr("Spotify")
                    Accessible.name: qsTr("Import from a Spotify data export")
                    Accessible.description: qsTr("Reads Playlist*.json and YourLibrary.json from a Spotify account export")
                    HoverToolTip { text: qsTr("Reads Playlist*.json and YourLibrary.json from a Spotify account export") }
                    onClicked: root.resetForSource("spotify")
                }
                Button {
                    objectName: "migrationSourceYouTubeTakeoutButton"
                    Layout.fillWidth: true
                    text: qsTr("YouTube Music Takeout")
                    Accessible.name: qsTr("Import from a YouTube Music Takeout")
                    Accessible.description: qsTr("Reads the library CSV, per-playlist CSVs and ZIP from a Google Takeout")
                    HoverToolTip { text: qsTr("Reads the library CSV, per-playlist CSVs and ZIP from a Google Takeout") }
                    onClicked: root.resetForSource("youtube_takeout")
                }
                Button {
                    objectName: "migrationSourcePlaylistFileButton"
                    Layout.fillWidth: true
                    text: qsTr("Playlist file")
                    Accessible.name: qsTr("Import a playlist file")
                    Accessible.description: qsTr("Reads an M3U, M3U8 or PeerPolis JSON playlist")
                    HoverToolTip { text: qsTr("Reads an M3U, M3U8 or PeerPolis JSON playlist") }
                    onClicked: root.resetForSource("playlist_file")
                }
                Button {
                    objectName: "migrationSourceYouTubeLinkButton"
                    Layout.fillWidth: true
                    text: qsTr("YouTube Music playlist link")
                    Accessible.name: qsTr("Import a public YouTube Music playlist link")
                    Accessible.description: qsTr("Opens the existing YouTube Music import, which contacts YouTube only after you press Preview")
                    HoverToolTip { text: qsTr("Opens the existing YouTube Music import, which contacts YouTube only after you press Preview") }
                    onClicked: root.youtubeLinkRequested()
                }
                Item { Layout.fillHeight: true }
            }

            // Step 1: files.
            ColumnLayout {
                spacing: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: root.sourceHint()
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Button {
                        objectName: "migrationChooseFilesButton"
                        text: qsTr("Choose Files…")
                        enabled: root.bridgeAvailable && !root.busy
                        Accessible.name: qsTr("Choose export files")
                        Accessible.description: qsTr("Opens a file picker for Spotify, YouTube Music Takeout and playlist files")
                        HoverToolTip { text: qsTr("Opens a file picker for Spotify, YouTube Music Takeout and playlist files") }
                        onClicked: fileDialog.open()
                    }
                    Button {
                        objectName: "migrationClearFilesButton"
                        text: qsTr("Clear")
                        enabled: root.files.length > 0 && !root.busy
                        Accessible.name: qsTr("Clear the chosen files")
                        onClicked: root.removeFiles()
                    }
                    Item { Layout.fillWidth: true }
                }
                TextArea {
                    objectName: "migrationFileList"
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    readOnly: true
                    selectByMouse: true
                    text: root.fileListText()
                    color: Theme.textPrimary
                    font.family: "monospace"
                    font.pixelSize: Theme.fontXs
                    Accessible.name: qsTr("Chosen export files")
                    Accessible.description: qsTr("The files that will be previewed; nothing has been imported yet")
                    background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
                }
            }

            // Step 2: preview.
            ColumnLayout {
                spacing: Theme.spaceSm
                TextArea {
                    objectName: "migrationPreviewArea"
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    readOnly: true
                    selectByMouse: true
                    text: root.summaryText()
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    Accessible.name: qsTr("Migration preview")
                    Accessible.description: qsTr("Per-playlist matched, duplicate, unmatched and skipped counts")
                    background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
                }
                Label {
                    id: emptyNotice
                    objectName: "migrationEmptyLibraryNotice"
                    property bool hintStateBearing: true
                    readonly property string stateName: qsTr("Empty library guidance")
                    readonly property string stateHint: root.emptyLibraryNotice()
                    Layout.fillWidth: true
                    visible: stateHint.length > 0
                    text: stateHint
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    Accessible.name: stateName
                    Accessible.description: stateHint
                    HoverToolTip { text: emptyNotice.stateHint }
                }
                Label {
                    id: warningsLabel
                    objectName: "migrationWarningsLabel"
                    property bool hintStateBearing: true
                    readonly property string stateName: qsTr("Migration warnings")
                    readonly property string stateHint: root.warningsText()
                    Layout.fillWidth: true
                    visible: stateHint.length > 0
                    text: stateHint
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    Accessible.name: stateName
                    Accessible.description: stateHint
                    HoverToolTip { text: warningsLabel.stateHint }
                }
                Label {
                    id: previewSummary
                    objectName: "migrationPreviewSummaryLabel"
                    property bool hintStateBearing: true
                    readonly property string stateName: qsTr("Preview status")
                    readonly property string stateHint: root.phase === "previewing" ? qsTr("Reading the export files…") : qsTr("Preview ready")
                    Layout.fillWidth: true
                    visible: root.phase === "previewing"
                    text: stateHint
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    Accessible.name: stateName
                    Accessible.description: stateHint
                    HoverToolTip { text: previewSummary.stateHint }
                }
            }

            // Step 3: review unmatched.
            ColumnLayout {
                spacing: Theme.spaceSm
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Label {
                        text: qsTr("Playlist")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }
                    ComboBox {
                        id: reviewCombo
                        objectName: "migrationReviewEntityCombo"
                        Layout.fillWidth: true
                        model: root.reviewLabels()
                        enabled: !root.busy
                        Accessible.name: qsTr("Playlist to review")
                        Accessible.description: qsTr("Chooses which imported playlist's unmatched entries are shown")
                        onActivated: function(index) { root.selectReview(index) }
                    }
                }
                TextArea {
                    objectName: "migrationUnmatchedArea"
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    readOnly: true
                    selectByMouse: true
                    text: root.unmatchedText()
                    color: Theme.textSecondary
                    font.family: "monospace"
                    font.pixelSize: Theme.fontXs
                    Accessible.name: qsTr("Unmatched entries")
                    Accessible.description: qsTr("Entries without a local match; they are never fetched from the network and are not imported")
                    background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Button {
                        objectName: "migrationCopyUnmatchedButton"
                        text: qsTr("Copy unmatched")
                        enabled: root.hasUnmatched
                        Accessible.name: qsTr("Copy unmatched entries")
                        Accessible.description: qsTr("Copies the unmatched entries to the clipboard so you can fix the export")
                        HoverToolTip { text: qsTr("Copies the unmatched entries to the clipboard so you can fix the export") }
                        onClicked: root.copyUnmatched()
                    }
                    Item { Layout.fillWidth: true }
                    Button {
                        objectName: "migrationSkipReviewButton"
                        text: qsTr("Skip review")
                        enabled: !root.busy
                        Accessible.name: qsTr("Skip unmatched review")
                        Accessible.description: qsTr("Continues to import without reviewing the unmatched sample")
                        HoverToolTip { text: qsTr("Continues to import without reviewing the unmatched sample") }
                        onClicked: root.step = 4
                    }
                }
            }

            // Step 4: apply.
            ColumnLayout {
                spacing: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Review the counts above, then import. Liked songs are imported first so playlist tracks can match them. Cancel stops after the current batch.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }
                Label {
                    id: applyProgressLabel
                    objectName: "migrationApplyProgress"
                    property bool hintStateBearing: true
                    readonly property string stateName: qsTr("Import progress")
                    readonly property string stateHint: root.phase === "applying"
                        ? qsTr("Importing batch %1 of %2…").arg(root.applyDone + 1).arg(root.applyTotal)
                        : qsTr("Ready to import")
                    Layout.fillWidth: true
                    text: stateHint
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    Accessible.name: stateName
                    Accessible.description: stateHint
                    HoverToolTip { text: applyProgressLabel.stateHint }
                }
                ProgressBar {
                    Layout.fillWidth: true
                    from: 0
                    to: Math.max(1, root.applyTotal)
                    value: root.applyDone
                }
                Item { Layout.fillHeight: true }
            }

            // Step 5: report.
            ColumnLayout {
                spacing: Theme.spaceSm
                TextArea {
                    objectName: "migrationReportArea"
                    Layout.fillWidth: true
                    Layout.fillHeight: true
                    readOnly: true
                    selectByMouse: true
                    text: root.reportText()
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    Accessible.name: qsTr("Import report")
                    Accessible.description: qsTr("What was imported, skipped or failed; no file paths are shown")
                    background: Rectangle { color: Theme.bgSurface; radius: Theme.radiusSm }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Button {
                        objectName: "migrationCopyReportButton"
                        text: qsTr("Copy report")
                        Accessible.name: qsTr("Copy the import report")
                        Accessible.description: qsTr("Copies the counts and playlist names to the clipboard")
                        HoverToolTip { text: qsTr("Copies the counts and playlist names to the clipboard") }
                        onClicked: root.copyReport()
                    }
                    Item { Layout.fillWidth: true }
                    Label {
                        id: migrationExportStatusLabel
                        objectName: "migrationExportStatusLabel"
                        property bool hintStateBearing: true
                        readonly property string stateName: qsTr("Export status")
                        readonly property string stateHint: root.exportStatusText()
                        text: stateHint
                        color: root.exportErrorText.length > 0 ? Theme.statusError : Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        Accessible.name: stateName
                        Accessible.description: stateHint
                        HoverToolTip { text: migrationExportStatusLabel.stateHint }
                    }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    ComboBox {
                        id: exportPlaylistCombo
                        objectName: "migrationExportPlaylistCombo"
                        Layout.fillWidth: true
                        model: root.playlists
                        textRole: "name"
                        Accessible.name: qsTr("Playlist to export")
                        Accessible.description: qsTr("Chooses which local playlist is written to a file")
                    }
                    ComboBox {
                        id: exportFormatCombo
                        objectName: "migrationExportFormatCombo"
                        Layout.preferredWidth: 140
                        model: [qsTr("M3U8"), qsTr("JSON")]
                        Accessible.name: qsTr("Export format")
                        Accessible.description: qsTr("M3U8 re-imports into PeerPolis; JSON is the versioned PeerPolis format")
                    }
                    Button {
                        objectName: "migrationExportSaveButton"
                        text: qsTr("Save…")
                        enabled: root.playlists.length > 0
                        Accessible.name: qsTr("Save the exported playlist")
                        Accessible.description: qsTr("Choose a folder and file name; an existing file is never overwritten")
                        HoverToolTip { text: qsTr("Choose a folder and file name; an existing file is never overwritten") }
                        onClicked: exportFileDialog.open()
                    }
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                objectName: "migrationBackButton"
                text: qsTr("Back")
                enabled: !root.busy && root.step > 0 && root.step < 5
                Accessible.name: qsTr("Back")
                onClicked: {
                    if (root.step === 2) root.previews = []
                    if (root.step > 0) root.step = root.step - 1
                }
            }

            Item { Layout.fillWidth: true }

            Button {
                objectName: "migrationCancelApplyButton"
                text: qsTr("Stop after this batch")
                visible: root.phase === "applying"
                enabled: root.phase === "applying"
                Accessible.name: qsTr("Stop importing after the current batch")
                Accessible.description: qsTr("Finishes the current batch, then stops; what was imported stays")
                HoverToolTip { text: qsTr("Finishes the current batch, then stops; what was imported stays") }
                onClicked: root.cancelApplyRequested()
            }

            Button {
                objectName: "migrationNextButton"
                text: {
                    if (root.phase === "applying") return root.applyLabel()
                    if (root.step === 1) return qsTr("Preview")
                    if (root.step === 2) return qsTr("Review")
                    if (root.step === 3) return qsTr("Continue")
                    if (root.step === 4) return root.applyLabel()
                    return qsTr("Import")
                }
                enabled: {
                    if (root.phase === "applying") return false
                    if (root.step === 1) return root.canPreview
                    if (root.step === 2) return root.previews.length > 0 && root.phase !== "previewing"
                    if (root.step === 3) return true
                    if (root.step === 4) return root.canApply
                    return false
                }
                Accessible.name: text
                Accessible.description: qsTr("Advances the migration wizard or starts the import")
                HoverToolTip { text: qsTr("Advances the migration wizard or starts the import") }
                onClicked: root.advance()
            }

            Button {
                objectName: "migrationCloseButton"
                text: qsTr("Close")
                enabled: !root.busy
                Accessible.name: qsTr("Close the wizard")
                onClicked: root.close()
            }
        }

        Label {
            id: errorLabel
            objectName: "migrationErrorLabel"
            property bool hintStateBearing: true
            readonly property string stateName: qsTr("Migration error")
            readonly property string stateHint: root.errorText
            Layout.fillWidth: true
            visible: stateHint.length > 0
            text: stateHint
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.name: stateName
            Accessible.description: stateHint
            HoverToolTip { text: errorLabel.stateHint }
        }
    }

    signal cancelApplyRequested()

    function advance() {
        if (step === 1) {
            phase = "previewing"
            previewRequested()
        } else if (step === 2) {
            step = 3
            if (allPlaylists().length > 0) selectReview(0)
        } else if (step === 3) {
            step = 4
        } else if (step === 4) {
            applyRequested()
        }
    }

    FileDialog {
        id: fileDialog
        title: qsTr("Choose export files")
        fileMode: FileDialog.OpenFiles
        nameFilters: [
            qsTr("Export files (*.json *.csv *.m3u *.m3u8 *.zip)"),
            qsTr("Spotify exports (*.json)"),
            qsTr("YouTube Music Takeout (*.csv *.zip)"),
            qsTr("Playlist files (*.m3u *.m3u8 *.json)"),
            qsTr("All files (*)")
        ]
        onAccepted: {
            var paths = []
            for (var i = 0; i < selectedFiles.length; ++i) {
                if (typeof coreBridge !== "undefined" && coreBridge && typeof coreBridge.toLocalPath === "function") {
                    paths.push(coreBridge.toLocalPath(selectedFiles[i]))
                }
            }
            root.addLocalFiles(paths)
        }
    }

    FileDialog {
        id: exportFileDialog
        title: qsTr("Save playlist export")
        fileMode: FileDialog.SaveFile
        nameFilters: [qsTr("Playlist export (*.m3u8 *.json)"), qsTr("All files (*)")]
        onAccepted: {
            var path = ""
            if (typeof coreBridge !== "undefined" && coreBridge && typeof coreBridge.toLocalPath === "function") {
                path = coreBridge.toLocalPath(selectedFile)
            }
            if (path.length > 0) {
                root.exportRequested(root.selectedExportPlaylistId(), root.exportFormat(), path)
            }
        }
    }
}
