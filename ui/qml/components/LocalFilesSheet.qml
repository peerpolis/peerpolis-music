import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music 1.0

// UI Milestone 75: local file inspector for the playing track.
//
// Lists every local file the core associates with the current track, which one
// the player opened, and the version metadata (release, codec, size). The core
// answers with path-free, URL-free, hash-free labels; this sheet only renders
// them. It never derives the active file from a file name or a URL.
OverlayPanel {
    id: sheet
    objectName: "localFilesSheet"
    title: qsTr("Local files")
    closeObjectName: "localFilesCloseButton"
    minWidth: 420
    preferredWidth: 660
    minHeight: 320
    preferredHeight: 520

    property var track: ({})
    property var files: []
    property string activeFileId: ""
    property string activeDeterminedBy: "none"
    property bool loading: false
    property string errorText: ""

    signal playFileRequested(var track, string fileId)
    signal verifyRequested(string fileId, var track)
    signal removeRequested(string fileId, var track, bool active)

    // Explicit confirmation: deleting the currently playing file stops playback.
    property string pendingRemoveFileId: ""
    property bool pendingRemoveActive: false

    readonly property string trackTitle: track && track.title ? String(track.title) : qsTr("Nothing playing")
    readonly property string trackArtist: track && track.artist ? String(track.artist) : ""
    readonly property int fileCount: files ? files.length : 0
    readonly property bool hasActive: activeFileId.length > 0

    function openFor(trackData) {
        track = trackData ? trackData : ({})
        files = []
        activeFileId = ""
        activeDeterminedBy = "none"
        errorText = ""
        open()
    }

    function formatBytes(bytes) {
        var value = Number(bytes || 0)
        if (value <= 0) return qsTr("0 B")
        var units = ["B", "KB", "MB", "GB", "TB"]
        var idx = 0
        while (value >= 1024 && idx < units.length - 1) {
            value = value / 1024
            ++idx
        }
        return (idx === 0 ? Math.round(value) : value.toFixed(1)) + " " + units[idx]
    }

    function qualityText(file) {
        if (!file || !file.quality) return ""
        var q = file.quality
        var parts = []
        if (q.codec) parts.push(String(q.codec))
        if (Number(q.bit_depth || 0) > 0 && Number(q.sample_rate_hz || 0) > 0) {
            parts.push(q.bit_depth + "-bit/" + Math.round(Number(q.sample_rate_hz) / 1000) + " kHz")
        } else if (Number(q.bitrate_kbps || 0) > 0) {
            parts.push(Number(q.bitrate_kbps) + " kbps")
        }
        return parts.join(" ")
    }

    function stateLabel(state) {
        switch (String(state || "")) {
        case "available_here": return qsTr("On this device")
        case "available_on_device": return qsTr("On other device")
        case "missing": return qsTr("Missing")
        case "stale": return qsTr("Needs verification")
        case "pending": return qsTr("Downloading")
        case "paused": return qsTr("Paused")
        default: return qsTr("Unknown")
        }
    }

    function verificationLabel(value) {
        switch (String(value || "")) {
        case "verified": return qsTr("Verified")
        case "assumed": return qsTr("Last known")
        case "stale": return qsTr("Not verified recently")
        case "missing": return qsTr("Unreadable")
        default: return ""
        }
    }

    function pinKindLabel(kind) {
        switch (String(kind || "")) {
        case "deliberate": return qsTr("Downloaded")
        case "auto_cache": return qsTr("Auto-cache")
        case "prefetch": return qsTr("Prefetch")
        default: return ""
        }
    }

    function fileAt(index) {
        if (!files || index < 0 || index >= files.length) return ({})
        return files[index]
    }

    function activeFile() {
        for (var i = 0; i < files.length; ++i) {
            if (String(files[i].file_id) === activeFileId) return files[i]
        }
        return ({})
    }

    body: ColumnLayout {
        anchors.fill: parent
        spacing: Theme.spaceSm

        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            Layout.topMargin: Theme.spaceSm
            spacing: 2
            Label {
                objectName: "localFilesTrackTitle"
                Layout.fillWidth: true
                text: sheet.trackTitle
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
                elide: Text.ElideRight
            }
            Label {
                Layout.fillWidth: true
                visible: sheet.trackArtist.length > 0
                text: sheet.trackArtist
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                elide: Text.ElideRight
            }
            Label {
                objectName: "localFilesActiveSummary"
                Layout.fillWidth: true
                text: {
                    if (sheet.loading) return qsTr("Reading local files…")
                    if (sheet.fileCount === 0) return qsTr("No local file for this track.")
                    if (!sheet.hasActive) return qsTr("%1 local file(s). The active file is not identified.").arg(sheet.fileCount)
                    return qsTr("%1 local file(s). One is playing now.").arg(sheet.fileCount)
                }
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.WordWrap
            }
        }

        Label {
            objectName: "localFilesError"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            visible: sheet.errorText.length > 0
            text: sheet.errorText
            color: "#FF6B6B"
            font.pixelSize: Theme.fontXs
            wrapMode: Text.WordWrap
        }

        ScrollView {
            id: filesScroll
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            clip: true

            ColumnLayout {
                width: filesScroll.availableWidth
                spacing: Theme.spaceSm

                Repeater {
                    model: sheet.files

                    delegate: Rectangle {
                        objectName: "localFilesRow"
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: fileRow.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgCanvas
                        border.color: String(modelData.file_id) === sheet.activeFileId
                            ? Theme.accent : Theme.borderSubtle
                        border.width: String(modelData.file_id) === sheet.activeFileId ? 2 : 1
                        Accessible.role: Accessible.ListItem
                        Accessible.selected: String(modelData.file_id) === sheet.activeFileId
                        Accessible.name: {
                            var parts = [sheet.stateLabel(modelData.state)]
                            var kind = sheet.pinKindLabel(modelData.pin_kind)
                            if (kind.length > 0) parts.push(kind)
                            var quality = sheet.qualityText(modelData)
                            if (quality.length > 0) parts.push(quality)
                            parts.push(sheet.formatBytes(modelData.size_bytes))
                            parts.push(String(modelData.origin_label || ""))
                            if (String(modelData.file_id) === sheet.activeFileId) parts.push(qsTr("playing now"))
                            return parts.join(", ")
                        }
                        Accessible.description: String(modelData.release_label || "")

                        ColumnLayout {
                            id: fileRow
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceXs

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    Layout.fillWidth: true
                                    text: String(modelData.release_label || qsTr("Release unknown"))
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Rectangle {
                                    objectName: "localFilesActiveBadge"
                                    visible: String(modelData.file_id) === sheet.activeFileId
                                    implicitHeight: 22
                                    implicitWidth: activeBadgeLabel.implicitWidth + 14
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.accent, 0.22)
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: qsTr("Playing now")
                                    Accessible.description: qsTr("This is the local file the player opened for the current track.")
                                    Label {
                                        id: activeBadgeLabel
                                        anchors.centerIn: parent
                                        text: qsTr("Playing now")
                                        color: Theme.accent
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        Accessible.ignored: true
                                    }
                                }

                                Rectangle {
                                    objectName: "localFilesStateBadge"
                                    implicitHeight: 22
                                    implicitWidth: fileStateLabel.implicitWidth + 14
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                    border.color: Theme.borderSubtle
                                    border.width: 1
                                    Accessible.role: Accessible.StaticText
                                    Accessible.name: sheet.stateLabel(modelData.state)
                                    Label {
                                        id: fileStateLabel
                                        anchors.centerIn: parent
                                        text: sheet.stateLabel(modelData.state)
                                        color: Theme.textSecondary
                                        font.pixelSize: Theme.fontXs
                                        Accessible.ignored: true
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: {
                                    var parts = []
                                    var quality = sheet.qualityText(modelData)
                                    if (quality.length > 0) parts.push(quality)
                                    parts.push(sheet.formatBytes(modelData.size_bytes))
                                    var verification = sheet.verificationLabel(modelData.verification)
                                    if (verification.length > 0) parts.push(verification)
                                    parts.push(String(modelData.origin_label || ""))
                                    return parts.join(" · ")
                                }
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }

                            RowLayout {
                                spacing: Theme.spaceSm

                                Button {
                                    id: playFileButton
                                    objectName: "localFilesPlayButton"
                                    text: qsTr("Play this version")
                                    visible: String(modelData.state) === "available_here"
                                        || String(modelData.state) === "available_on_device"
                                    Accessible.name: qsTr("Play this version")
                                    Accessible.description: qsTr("Plays this exact local file for the track instead of whichever version would normally be chosen.")
                                    HoverToolTip { text: qsTr("Use this exact local file when the track plays") }
                                    onClicked: sheet.playFileRequested(sheet.track, String(modelData.file_id))
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: playFileButton.hovered ? Theme.accentHover : Theme.accent
                                    }
                                    contentItem: Label {
                                        text: playFileButton.text
                                        color: Theme.bgCanvas
                                        font.pixelSize: Theme.fontXs
                                        font.bold: true
                                        leftPadding: 12
                                        rightPadding: 12
                                        horizontalAlignment: Text.AlignHCenter
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                Button {
                                    id: verifyFileButton
                                    objectName: "localFilesVerifyButton"
                                    text: qsTr("Verify")
                                    visible: modelData.verifiable === true
                                    Accessible.name: qsTr("Verify this local file")
                                    Accessible.description: qsTr("Checks that the file still exists and refreshes its availability state.")
                                    HoverToolTip { text: qsTr("Re-check that this file still exists and is playable") }
                                    onClicked: sheet.verifyRequested(String(modelData.file_id), sheet.track)
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: verifyFileButton.hovered ? Theme.bgHover : Theme.bgElevated
                                        border.color: Theme.borderSubtle
                                        border.width: 1
                                    }
                                    contentItem: Label {
                                        text: verifyFileButton.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                        horizontalAlignment: Text.AlignHCenter
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                Button {
                                    id: removeFileButton
                                    objectName: "localFilesRemoveButton"
                                    text: qsTr("Remove")
                                    visible: String(modelData.storage) === "pin"
                                    Accessible.name: qsTr("Remove this local file")
                                    Accessible.description: qsTr("Deletes this downloaded copy from this device after confirmation. Other versions stay available.")
                                    HoverToolTip { text: qsTr("Delete this downloaded copy from this device") }
                                    onClicked: {
                                        sheet.pendingRemoveFileId = String(modelData.file_id)
                                        sheet.pendingRemoveActive = String(modelData.file_id) === sheet.activeFileId
                                        removeFileDialog.open()
                                    }
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: removeFileButton.hovered ? Theme.bgHover : Theme.bgElevated
                                        border.color: Theme.borderSubtle
                                        border.width: 1
                                    }
                                    contentItem: Label {
                                        text: removeFileButton.text
                                        color: "#FF8A8A"
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                        horizontalAlignment: Text.AlignHCenter
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                Item { Layout.fillWidth: true }
                            }
                        }
                    }
                }

                // Empty state: no local file at all.
                Rectangle {
                    objectName: "localFilesEmpty"
                    Layout.fillWidth: true
                    visible: !sheet.loading && sheet.errorText.length === 0 && sheet.fileCount === 0
                    color: Theme.bgCanvas
                    radius: Theme.radiusSm
                    implicitHeight: emptyStack.implicitHeight + Theme.spaceLg * 2

                    ColumnLayout {
                        id: emptyStack
                        anchors.centerIn: parent
                        width: parent.width - Theme.spaceLg * 2
                        spacing: Theme.spaceXs
                        Label {
                            Layout.fillWidth: true
                            text: qsTr("No local files for this track")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }
                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Download it from the album page, or let album auto-cache store it while it plays. Streamed tracks are not local files.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.WordWrap
                        }
                    }
                }
            }
        }

        Dialog {
            id: removeFileDialog
            objectName: "localFilesRemoveDialog"
            modal: true
            title: sheet.pendingRemoveActive
                ? qsTr("Remove the file that is playing?")
                : qsTr("Remove this local file?")
            standardButtons: Dialog.NoButton
            anchors.centerIn: Overlay.overlay

            contentItem: ColumnLayout {
                spacing: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: sheet.pendingRemoveActive
                        ? qsTr("This file is playing right now. Playback stops and the copy is deleted from this device; other versions of the track stay available.")
                        : qsTr("The downloaded copy is deleted from this device. Other versions of the track stay available.")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.WordWrap
                }
                RowLayout {
                    spacing: Theme.spaceSm
                    Item { Layout.fillWidth: true }
                    Button {
                        id: removeCancelButton
                        objectName: "localFilesRemoveCancelButton"
                        text: qsTr("Cancel")
                        Accessible.name: qsTr("Cancel removal")
                        Accessible.description: qsTr("Keeps the local file.")
                        HoverToolTip { text: qsTr("Keep this local file") }
                        onClicked: removeFileDialog.close()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: removeCancelButton.hovered ? Theme.bgHover : Theme.bgElevated
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: removeCancelButton.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                    Button {
                        id: removeConfirmButton
                        objectName: "localFilesRemoveConfirmButton"
                        text: qsTr("Remove file")
                        Accessible.name: qsTr("Remove the file")
                        Accessible.description: qsTr("Deletes the file from this device. This cannot be undone.")
                        HoverToolTip { text: qsTr("Delete this file from this device") }
                        onClicked: {
                            removeFileDialog.close()
                            sheet.removeRequested(sheet.pendingRemoveFileId, sheet.track, sheet.pendingRemoveActive)
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: "#B3261E"
                        }
                        contentItem: Label {
                            text: removeConfirmButton.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: 12
                            rightPadding: 12
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        Label {
            objectName: "localFilesLegend"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceMd
            Layout.rightMargin: Theme.spaceMd
            Layout.bottomMargin: Theme.spaceSm
            visible: sheet.fileCount > 0
            text: qsTr("Versions come from different sources. “Playing now” is the file the player actually opened; it is never inferred from a file name.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.WordWrap
        }
    }
}
