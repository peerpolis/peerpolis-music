import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 57: playlist import preview and result.
//
// Presentation only: the Go core parses the file, matches entries, detects
// duplicates and persists the playlist. This dialog never reads the file, never
// parses JSON and never decides a match.
Dialog {
    id: root
    objectName: "playlistImportDialog"

    property var playlists: []
    property string defaultPlaylistId: ""
    property bool bridgeAvailable: false

    // idle | previewing | ready | importing | done | error
    property string state: "idle"
    property string selectedPath: ""
    property string errorText: ""
    property var preview: null
    property var importResult: null

    readonly property bool busy: state === "previewing" || state === "importing"
    readonly property bool creatingNew: targetCombo.currentIndex <= 0
    readonly property var selectedPlaylist: creatingNew ? null : (targetCombo.currentIndex - 1 < playlists.length ? playlists[targetCombo.currentIndex - 1] : null)
    readonly property string targetPlaylistId: selectedPlaylist ? String(selectedPlaylist.id || "") : ""
    readonly property string targetPlaylistName: creatingNew ? nameField.text.trim() : (selectedPlaylist ? String(selectedPlaylist.name || "") : "")
    readonly property bool canCommit: state === "ready" && selectedPath.length > 0
        && (creatingNew ? nameField.text.trim().length > 0 : targetPlaylistId.length > 0)

    signal fileSelected(string localPath)
    signal commitRequested()

    title: qsTr("Import Playlist")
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

    function openWith(playlistId) {
        selectedPath = ""
        errorText = ""
        preview = null
        importResult = null
        state = "idle"
        nameField.text = ""
        targetCombo.currentIndex = targetIndexFor(playlistId && String(playlistId).length > 0 ? String(playlistId) : defaultPlaylistId)
        root.open()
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

    function applyPreview(data) {
        preview = data
        importResult = null
        errorText = ""
        state = "ready"
        if (creatingNew && nameField.text.trim().length === 0 && data && data.suggested_name) {
            nameField.text = String(data.suggested_name)
        }
    }

    function applyResult(data) {
        preview = data
        importResult = data
        errorText = ""
        state = "done"
    }

    function applyError(message) {
        errorText = message && String(message).length > 0 ? String(message) : qsTr("The import failed unexpectedly. Nothing was changed.")
        state = "error"
    }

    function currentData() {
        return importResult ? importResult : preview
    }

    function summaryText() {
        if (state === "error") return errorText
        if (state === "previewing") return qsTr("Reading the playlist…")
        if (state === "importing") return qsTr("Importing…")
        var data = currentData()
        if (!data) return selectedPath.length > 0 ? qsTr("Choose a file to preview it.") : qsTr("Choose an .m3u, .m3u8 or .json playlist file to preview it.")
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
        return qsTr("%1 entries found: %2 new, %3 duplicate(s), %4 unmatched.")
            .arg(entries).arg(Number(data.would_add || 0)).arg(Number(data.duplicates || 0)).arg(Number(data.unmatched || 0))
    }

    function actionLabel(action) {
        switch (String(action || "")) {
        case "add": return qsTr("new")
        case "duplicate_in_file": return qsTr("repeated in file")
        case "duplicate_in_playlist": return qsTr("already in playlist")
        default: return qsTr("unmatched")
        }
    }

    function tierLabel(tier) {
        switch (String(tier || "")) {
        case "peerpolis_key": return qsTr("PeerPolis key")
        case "json_mbid": return qsTr("MBID")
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
            Accessible.description: qsTr("The name for the playlist created from this file")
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
            HoverToolTip { text: qsTr("Counts cover every entry in the file; only the first 50 preview rows are listed below") }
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
