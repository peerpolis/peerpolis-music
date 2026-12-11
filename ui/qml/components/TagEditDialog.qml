import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 67: library curation (tag edit, artwork, duplicate review entry).
//
// Presentation only: the Go core validates fields, gates on the daemon capability and
// performs the Core M36 RPCs. Every write is preview-first: the user sees old -> new
// values before "Save changes" is enabled.
Dialog {
    id: root
    objectName: "tagEditDialog"

    property bool supported: false
    property string gateMessage: ""
    property string contentId: ""
    property var currentItem: ({})
    property var items: []
    property string query: ""
    // idle | loading | ready | saving | saved | error
    property string phase: "idle"
    property var changes: []
    property string errorText: ""
    property string statusText: ""
    property string sidecarStatus: ""
    property bool busy: phase === "loading" || phase === "saving"
    readonly property bool hasSelection: contentId.length > 0
    readonly property bool hasDrafts: hasSelection
    readonly property bool canPreview: supported && hasSelection && !busy
    readonly property bool canSave: supported && hasSelection && !busy && changes.length > 0 && phase === "ready"

    property string draftTitle: ""
    property string draftArtist: ""
    property string draftAlbumArtist: ""
    property string draftAlbum: ""
    property string draftTrack: ""
    property string draftDisc: ""
    property string draftYear: ""
    property string artworkStatus: ""

    signal duplicateReviewRequested()
    signal saved()

    title: qsTr("Curate Library")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(720, Overlay.overlay ? Overlay.overlay.width - 40 : 720)
    height: Math.min(640, Overlay.overlay ? Overlay.overlay.height - 40 : 640)
    closePolicy: busy ? Popup.NoAutoClose : (Popup.CloseOnEscape | Popup.CloseOnPressOutside)

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    function openFor(item) {
        if (item && item.content_id) {
            selectItem(item)
        } else {
            currentItem = ({})
            contentId = ""
            items = []
            query = ""
            phase = "idle"
            changes = []
            errorText = ""
            statusText = ""
            artworkStatus = ""
        }
        refreshSupport()
        root.open()
        if (!hasSelection) loadItems()
    }

    function refreshSupport() {
        if (typeof coreBridge === "undefined" || coreBridge === null) {
            supported = false
            gateMessage = qsTr("Connect to peerpolisd 0.56.0 or newer to curate the library.")
            return ""
        }
        return coreBridge.callAsyncParams("library.curation.status", {})
    }

    function loadItems() {
        if (typeof coreBridge === "undefined" || coreBridge === null) return ""
        phase = "loading"
        return coreBridge.callAsyncParams("library.curation.items", { query: query, limit: 50 })
    }

    function selectItem(item) {
        currentItem = item || ({})
        contentId = currentItem.content_id ? String(currentItem.content_id) : ""
        draftTitle = currentItem.title ? String(currentItem.title) : ""
        draftArtist = currentItem.artist ? String(currentItem.artist) : ""
        draftAlbumArtist = currentItem.album_artist ? String(currentItem.album_artist) : ""
        draftAlbum = currentItem.album ? String(currentItem.album) : ""
        draftTrack = currentItem.track_no ? String(currentItem.track_no) : ""
        draftDisc = currentItem.disc_no ? String(currentItem.disc_no) : ""
        draftYear = currentItem.year ? String(currentItem.year) : ""
        changes = []
        phase = "ready"
        errorText = ""
        statusText = ""
        artworkStatus = ""
    }

    function draftFields() {
        // Only send fields the user actually changed: the daemon treats absent fields
        // as "leave unchanged".
        var fields = ({})
        if (draftTitle !== String(currentItem.title || "")) fields.title = draftTitle
        if (draftArtist !== String(currentItem.artist || "")) fields.artist = draftArtist
        if (draftAlbumArtist !== String(currentItem.album_artist || "")) fields.album_artist = draftAlbumArtist
        if (draftAlbum !== String(currentItem.album || "")) fields.album = draftAlbum
        if (draftTrack !== String(currentItem.track_no || "")) fields.track_no = parseInt(draftTrack, 10) || 0
        if (draftDisc !== String(currentItem.disc_no || "")) fields.disc_no = parseInt(draftDisc, 10) || 0
        if (draftYear !== String(currentItem.year || "")) fields.year = parseInt(draftYear, 10) || 0
        return fields
    }

    function preview() {
        if (typeof coreBridge === "undefined" || coreBridge === null) return ""
        var fields = draftFields()
        if (Object.keys(fields).length === 0) {
            errorText = qsTr("Change at least one field before previewing.")
            return ""
        }
        phase = "loading"
        errorText = ""
        var request = { content_id: contentId, fields: fields, apply: false }
        return coreBridge.callAsyncParams("library.curation.edit", request)
    }

    function save() {
        if (!canSave) return ""
        var fields = draftFields()
        if (Object.keys(fields).length === 0) {
            errorText = qsTr("Change at least one field before saving.")
            return ""
        }
        phase = "saving"
        errorText = ""
        return coreBridge.callAsyncParams("library.curation.edit", { content_id: contentId, fields: fields, apply: true })
    }

    function chooseArtwork() {
        artworkDialog.open()
    }

    function stageArtwork(url) {
        if (typeof coreBridge === "undefined" || coreBridge === null) return ""
        var localPath = coreBridge.toLocalPath(url)
        if (!localPath || localPath.length === 0) return ""
        artworkStatus = qsTr("Replacing album artwork…")
        return coreBridge.callAsyncParams("library.curation.artwork", {
            content_id: contentId, local_path: localPath, remove: false, apply: true
        })
    }

    function removeArtwork() {
        if (typeof coreBridge === "undefined" || coreBridge === null) return ""
        removeConfirm.open()
    }

    function confirmRemoveArtwork() {
        removeConfirm.close()
        artworkStatus = qsTr("Removing album artwork…")
        return coreBridge.callAsyncParams("library.curation.artwork", {
            content_id: contentId, remove: true, apply: true
        })
    }

    function handleReply(requestId, method, ok, data, error) {
        if (method === "library.curation.status") {
            if (!ok) {
                supported = false
                gateMessage = error
                return
            }
            supported = data && data.supported === true
            gateMessage = data && data.message ? String(data.message) : ""
            if (supported && !hasSelection && items.length === 0) loadItems()
            return
        }
        if (method === "library.curation.items") {
            if (!ok) {
                phase = "error"
                errorText = error
                return
            }
            items = data && data.items ? data.items : []
            if (phase === "loading") phase = "idle"
            return
        }
        if (method === "library.curation.edit") {
            if (!ok) {
                phase = "error"
                errorText = error
                return
            }
            var applied = data && data.applied === true
            if (!applied) {
                changes = data && data.changes ? data.changes : []
                phase = changes.length > 0 ? "ready" : "ready"
                statusText = changes.length > 0
                    ? qsTr("%1 field(s) will change.").arg(changes.length)
                    : qsTr("No changes.")
            } else {
                changes = []
                phase = "saved"
                sidecarStatus = data && data.sidecar_status ? String(data.sidecar_status) : ""
                statusText = sidecarStatus === "written"
                    ? qsTr("Saved to the library and its album sidecar.")
                    : qsTr("Saved to the library (sidecar not written).")
                root.saved()
            }
            return
        }
        if (method === "library.curation.artwork") {
            if (!ok) {
                artworkStatus = error
                return
            }
            if (data && data.changed === true) {
                artworkStatus = data.applied === true
                    ? qsTr("Album artwork updated.")
                    : qsTr("Artwork is ready to apply.")
            } else {
                artworkStatus = data && data.warnings && data.warnings.length > 0
                    ? qsTr("No album artwork to change.")
                    : qsTr("No change.")
            }
        }
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge !== null) ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            var known = ["library.curation.status", "library.curation.items",
                         "library.curation.edit", "library.curation.artwork"]
            if (known.indexOf(String(method)) >= 0) {
                root.handleReply(requestId, String(method), ok, data, error)
            }
        }
    }

    FileDialog {
        id: artworkDialog
        title: qsTr("Choose album artwork")
        nameFilters: [qsTr("Images (*.jpg *.jpeg *.png *.webp)")]
        onAccepted: root.stageArtwork(selectedFile)
    }

    Dialog {
        id: removeConfirm
        objectName: "m67RemoveArtConfirm"
        title: qsTr("Remove album artwork?")
        modal: true
        anchors.centerIn: Overlay.overlay
        standardButtons: Dialog.NoButton
        ColumnLayout {
            spacing: Theme.spaceSm
            Text {
                text: qsTr("The album will show the generated placeholder until new artwork is added.")
                color: Theme.textSecondary
                wrapMode: Text.WordWrap
                Layout.maximumWidth: 360
            }
            RowLayout {
                spacing: Theme.spaceSm
                Button {
                    objectName: "m67ConfirmRemoveArtButton"
                    text: qsTr("Remove artwork")
                    Accessible.name: qsTr("Remove album artwork")
                    Accessible.description: qsTr("Deletes the album-directory image; this cannot be undone")
                    onClicked: root.confirmRemoveArtwork()
                }
                Button {
                    objectName: "m67CancelRemoveArtButton"
                    text: qsTr("Cancel")
                    Accessible.name: qsTr("Cancel artwork removal")
                    Accessible.description: qsTr("Keeps the current album artwork")
                    onClicked: removeConfirm.close()
                }
            }
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Text {
            text: root.supported
                ? qsTr("Edit tags and artwork, then review duplicate copies.")
                : root.gateMessage
            color: root.supported ? Theme.textSecondary : Theme.statusWarning
            wrapMode: Text.WordWrap
            Layout.fillWidth: true
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            TextField {
                id: searchField
                objectName: "m67SearchField"
                Layout.fillWidth: true
                placeholderText: qsTr("Search the library")
                Accessible.name: qsTr("Search library items")
                Accessible.description: qsTr("Filters the daemon library by title, artist or album")
                onAccepted: root.loadItems()
            }
            Button {
                objectName: "m67SearchButton"
                text: qsTr("Search")
                enabled: root.supported
                Accessible.name: qsTr("Search library items")
                Accessible.description: qsTr("Runs the library search")
                onClicked: root.loadItems()
            }
        }

        ListView {
            Layout.fillWidth: true
            Layout.preferredHeight: root.hasSelection ? 0 : 160
            Layout.maximumHeight: root.hasSelection ? 0 : 160
            clip: true
            model: root.items
            visible: !root.hasSelection
            delegate: Button {
                objectName: "m67ItemButton_" + index
                width: ListView.view ? ListView.view.width : 0
                text: (modelData.title || qsTr("Untitled")) + " — " + (modelData.artist || qsTr("Unknown artist"))
                Accessible.name: text
                Accessible.description: qsTr("Selects this library item for curation")
                onClicked: root.selectItem(modelData)
            }
        }

        GridLayout {
            Layout.fillWidth: true
            columns: 2
            rowSpacing: Theme.spaceXs
            columnSpacing: Theme.spaceSm

            Text { text: qsTr("Title"); color: Theme.textSecondary }
            TextField {
                id: titleField
                objectName: "m67TitleField"
                Layout.fillWidth: true
                text: root.draftTitle
                onTextChanged: root.draftTitle = text
                Accessible.name: qsTr("Track title")
                Accessible.description: qsTr("Curated title shown inside PeerPolis")
            }
            Text { text: qsTr("Artist"); color: Theme.textSecondary }
            TextField {
                objectName: "m67ArtistField"
                Layout.fillWidth: true
                text: root.draftArtist
                onTextChanged: root.draftArtist = text
                Accessible.name: qsTr("Track artist")
                Accessible.description: qsTr("Curated track artist")
            }
            Text { text: qsTr("Album artist"); color: Theme.textSecondary }
            TextField {
                objectName: "m67AlbumArtistField"
                Layout.fillWidth: true
                text: root.draftAlbumArtist
                onTextChanged: root.draftAlbumArtist = text
                Accessible.name: qsTr("Album artist")
                Accessible.description: qsTr("Album-level artist used for grouping")
            }
            Text { text: qsTr("Album"); color: Theme.textSecondary }
            TextField {
                objectName: "m67AlbumField"
                Layout.fillWidth: true
                text: root.draftAlbum
                onTextChanged: root.draftAlbum = text
                Accessible.name: qsTr("Album title")
                Accessible.description: qsTr("Curated album title")
            }
            Text { text: qsTr("Track"); color: Theme.textSecondary }
            TextField {
                objectName: "m67TrackField"
                Layout.fillWidth: true
                text: root.draftTrack
                inputMethodHints: Qt.ImhDigitsOnly
                onTextChanged: root.draftTrack = text
                Accessible.name: qsTr("Track number")
                Accessible.description: qsTr("Track position inside the disc (0 to 999)")
            }
            Text { text: qsTr("Disc"); color: Theme.textSecondary }
            TextField {
                objectName: "m67DiscField"
                Layout.fillWidth: true
                text: root.draftDisc
                inputMethodHints: Qt.ImhDigitsOnly
                onTextChanged: root.draftDisc = text
                Accessible.name: qsTr("Disc number")
                Accessible.description: qsTr("Disc number for multi-disc albums (0 to 999)")
            }
            Text { text: qsTr("Year"); color: Theme.textSecondary }
            TextField {
                objectName: "m67YearField"
                Layout.fillWidth: true
                text: root.draftYear
                inputMethodHints: Qt.ImhDigitsOnly
                onTextChanged: root.draftYear = text
                Accessible.name: qsTr("Release year")
                Accessible.description: qsTr("Four-digit release year (0 to 9999)")
            }
        }

        Text {
            visible: root.changes.length > 0
            text: {
                var lines = []
                for (var i = 0; i < root.changes.length; ++i) {
                    lines.push(String(root.changes[i].field) + ": " + String(root.changes[i].old_value) +
                               " → " + String(root.changes[i].new_value))
                }
                return lines.join("\n")
            }
            color: Theme.textPrimary
            wrapMode: Text.WordWrap
            Layout.fillWidth: true
        }
        Text {
            visible: root.hasSelection
            text: root.currentItem.rel_path ? String(root.currentItem.rel_path) : ""
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            elide: Text.ElideMiddle
            Layout.fillWidth: true
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Button {
                objectName: "m67PreviewButton"
                text: qsTr("Preview changes")
                enabled: root.canPreview
                Accessible.name: qsTr("Preview tag changes")
                Accessible.description: qsTr("Shows the old and new values without writing anything")
                onClicked: root.preview()
            }
            Button {
                objectName: "m67SaveButton"
                text: qsTr("Save changes")
                enabled: root.canSave
                Accessible.name: qsTr("Save tag changes")
                Accessible.description: qsTr("Writes the curated tags to the library and its album sidecar")
                onClicked: root.save()
            }
            Button {
                objectName: "m67DuplicatesButton"
                text: qsTr("Review duplicates…")
                enabled: root.supported
                Accessible.name: qsTr("Review duplicate tracks")
                Accessible.description: qsTr("Opens the duplicate review dialog")
                onClicked: root.duplicateReviewRequested()
            }
            Item { Layout.fillWidth: true }
            Button {
                objectName: "m67ChooseArtButton"
                text: qsTr("Choose artwork…")
                enabled: root.supported && root.hasSelection
                Accessible.name: qsTr("Choose album artwork")
                Accessible.description: qsTr("Replaces the album-directory image with the selected JPEG, PNG or WebP")
                onClicked: root.chooseArtwork()
            }
            Button {
                objectName: "m67RemoveArtButton"
                text: qsTr("Remove artwork")
                enabled: root.supported && root.hasSelection
                Accessible.name: qsTr("Remove album artwork")
                Accessible.description: qsTr("Opens a confirmation before deleting the album-directory image")
                onClicked: root.removeArtwork()
            }
        }

        Text {
            visible: root.statusText.length > 0 || root.errorText.length > 0 || root.artworkStatus.length > 0
            text: root.errorText.length > 0 ? root.errorText
                  : (root.artworkStatus.length > 0 ? root.artworkStatus : root.statusText)
            color: root.errorText.length > 0 ? Theme.statusError : Theme.textSecondary
            wrapMode: Text.WordWrap
            Layout.fillWidth: true
        }
    }
}
