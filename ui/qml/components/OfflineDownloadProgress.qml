import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Offline pin download feedback card (UI Milestone 22, plan §4.2/§6.2/§7.4).
//
// Presentation only: every value comes from a Go offline snapshot. A single
// derived `phase` normalises `starting` + `progress.scope_state` + the per-track
// payload into the eight user-visible states, so labels and action visibility are
// decided in exactly one place. `done` collapses immediately to a compact
// one-line summary (no timer, no full-width bar) and stays dismissible. The card
// never mutates maps itself; it only emits intent signals.
Rectangle {
    id: root
    objectName: "offlineDownloadProgress"

    property string scopeKey: ""
    property var progress: null
    property bool starting: false
    property string errorText: ""

    signal cancelRequested()
    signal pauseRequested()
    signal resumeRequested()
    signal retryRequested()
    signal dismissRequested()
    signal sourceDetailsRequested()
    signal openDownloadsRequested()

    function numberOr(value, fallback) {
        var n = Number(value)
        return isFinite(n) ? n : fallback
    }

    readonly property string snapshotState: (progress && progress.scope_state !== undefined
        && progress.scope_state !== null) ? String(progress.scope_state) : ""

    readonly property int totalTracks: progress ? numberOr(progress.total_tracks, 0) : 0
    readonly property int completedTracks: progress ? numberOr(progress.completed_tracks, 0) : 0
    readonly property var tracks: (progress && progress.tracks !== undefined
        && progress.tracks !== null) ? progress.tracks : []

    // Only the pre-snapshot optimistic state is indeterminate; every snapshot
    // (including a truthful 0%) is determinate.
    readonly property int percent: starting ? -1 : (progress ? numberOr(progress.percent, -1) : -1)

    // Derived "resolving" label: a downloading snapshot that has not completed a
    // single track yet and whose track rows are still queued/resolving (§4.2).
    readonly property bool resolvingSnapshot: {
        if (snapshotState !== "downloading") return false
        if (completedTracks > 0) return false
        if (!tracks || tracks.length === 0) return false
        for (var i = 0; i < tracks.length; ++i) {
            var track = tracks[i]
            if (track && numberOr(track.percent, -1) >= 0) return false
        }
        for (var j = 0; j < tracks.length; ++j) {
            var queued = tracks[j]
            if (!queued) continue
            if (queued.phase === "resolving" || queued.phase === "queued") return true
        }
        return false
    }

    readonly property string phase: {
        if (starting) return "starting"
        switch (snapshotState) {
        case "downloading": return resolvingSnapshot ? "resolving" : "downloading"
        case "paused": return "paused"
        case "done": return "done"
        case "partial": return "partial"
        case "error": return "error"
        case "canceled": return "canceled"
        // Defensive only: a QML-local optimistic entry may still carry a UI-only
        // state, which is rendered with the matching derived copy.
        case "starting": return "starting"
        case "resolving": return "resolving"
        default: return ""
        }
    }

    readonly property bool compactDone: phase === "done"
    readonly property bool failed: phase === "partial" || phase === "error" || phase === "canceled"
    readonly property bool terminal: phase === "done" || phase === "partial"
        || phase === "error" || phase === "canceled"

    readonly property bool showPause: phase === "resolving" || phase === "downloading"
    readonly property bool showResume: phase === "paused"
    readonly property bool showCancel: phase === "starting" || phase === "resolving"
        || phase === "downloading" || phase === "paused"
    readonly property bool showRetry: phase === "partial" || phase === "error" || phase === "canceled"
    readonly property bool showSourceDetails: phase === "resolving" || phase === "downloading"
        || phase === "paused" || phase === "done" || phase === "partial"
    readonly property bool showDownloads: phase === "done" || phase === "partial"

    readonly property bool showPercent: phase !== "" && phase !== "starting" && !compactDone && percent >= 0
    readonly property bool showBar: phase !== "" && phase !== "starting" && !compactDone && percent >= 0
    readonly property bool showSpinner: phase === "starting"

    readonly property string countsText: totalTracks > 0
        ? qsTr("%1/%2").arg(completedTracks).arg(totalTracks) : ""

    readonly property string stateText: {
        switch (phase) {
        case "starting":
            return qsTr("Starting download…")
        case "resolving":
            return qsTr("Preparing download…")
        case "downloading":
            if (progress && progress.progress_text !== undefined && progress.progress_text !== null
                && String(progress.progress_text).length > 0) {
                return String(progress.progress_text)
            }
            return countsText.length > 0 ? qsTr("%1 • %2%").arg(countsText).arg(percent)
                                         : qsTr("Downloading…")
        case "paused":
            return countsText.length > 0 ? qsTr("Paused • %1").arg(countsText) : qsTr("Paused")
        case "done":
            return countsText.length > 0 ? qsTr("Downloaded • %1").arg(countsText) : qsTr("Downloaded")
        case "partial":
            return countsText.length > 0 ? qsTr("Downloaded with gaps • %1").arg(countsText)
                                         : qsTr("Downloaded with gaps")
        case "error":
            return qsTr("Download failed")
        case "canceled":
            return qsTr("Download canceled")
        default:
            return ""
        }
    }

    readonly property string detailText: {
        if (phase === "partial") {
            var failedTracks = 0
            var unmatchedTracks = 0
            for (var i = 0; i < tracks.length; ++i) {
                var track = tracks[i]
                if (!track) continue
                if (track.phase === "failed" || track.phase === "error") ++failedTracks
                if (track.phase === "unmatched" || track.unmatched === true) ++unmatchedTracks
            }
            var parts = []
            if (failedTracks > 0) parts.push(qsTr("%1 failed").arg(failedTracks))
            if (unmatchedTracks > 0) parts.push(qsTr("%1 not in release").arg(unmatchedTracks))
            return parts.join(" · ")
        }
        if (phase === "canceled" && completedTracks > 0 && totalTracks > 0) {
            return qsTr("%1 of %2 tracks kept").arg(completedTracks).arg(totalTracks)
        }
        return ""
    }

    readonly property string effectiveErrorText: {
        if (progress && progress.error_text !== undefined && progress.error_text !== null
            && String(progress.error_text).length > 0) {
            return String(progress.error_text)
        }
        return errorText
    }
    readonly property bool showError: failed && effectiveErrorText.length > 0

    readonly property string accessibleName: {
        if (phase === "") return ""
        if (compactDone) return stateText
        if (percent >= 0) return qsTr("%1, %2 percent").arg(stateText).arg(percent)
        return stateText
    }

    visible: !!starting || !!(progress && progress.scope_state !== undefined)
    implicitHeight: visible ? contentCol.implicitHeight + 16 : 0
    radius: Theme.radiusSm
    color: Theme.bgSurface
    border.color: failed ? Theme.statusWarning : Theme.borderSubtle
    border.width: 1

    Accessible.role: Accessible.ProgressBar
    Accessible.name: root.accessibleName

    ColumnLayout {
        id: contentCol
        anchors.fill: parent
        anchors.margins: 8
        spacing: 5

        RowLayout {
            id: actionRow
            Layout.fillWidth: true
            spacing: 6

            Label {
                objectName: "offlineProgressText"
                visible: root.phase !== "" && !root.compactDone
                Layout.fillWidth: true
                text: root.stateText
                color: root.failed ? Theme.statusWarning : Theme.textPrimary
                font.pixelSize: Theme.fontXs
                font.bold: true
                elide: Text.ElideRight
                Accessible.name: root.stateText
            }

            // Compact completion summary: one line, no bar, no timer (§4.2/D8).
            Label {
                objectName: "offlineProgressDoneSummary"
                visible: root.compactDone
                Layout.fillWidth: true
                text: root.stateText
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXs
                font.bold: true
                elide: Text.ElideRight
                Accessible.name: root.stateText
            }

            Label {
                objectName: "offlineProgressPercent"
                visible: root.showPercent
                text: root.percent >= 0 ? (root.percent + "%") : ""
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                Accessible.name: qsTr("%1 percent complete").arg(root.percent)
            }

            Button {
                id: retryBtn
                objectName: "offlineRetryButton"
                visible: root.showRetry
                text: qsTr("Retry Failed")
                Accessible.name: qsTr("Retry failed tracks")
                implicitHeight: 26
                onClicked: root.retryRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: retryBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
                HoverToolTip { text: qsTr("Retry the tracks that failed") }
            }

            Button {
                id: pauseBtn
                objectName: "offlinePauseButton"
                visible: root.showPause
                text: qsTr("Pause")
                implicitHeight: 26
                onClicked: root.pauseRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: pauseBtn.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            }

            Button {
                id: resumeBtn
                objectName: "offlineResumeButton"
                visible: root.showResume
                text: qsTr("Resume")
                implicitHeight: 26
                onClicked: root.resumeRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: resumeBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
            }

            Button {
                id: cancelBtn
                objectName: "offlineCancelButton"
                visible: root.showCancel
                text: qsTr("Cancel Download")
                Accessible.name: qsTr("Cancel download")
                implicitHeight: 26
                onClicked: root.cancelRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: cancelBtn.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                HoverToolTip { text: qsTr("Stop this download; finished tracks stay offline") }
            }

            Button {
                id: sourceDetailsBtn
                objectName: "offlineProgressSourceDetails"
                visible: root.showSourceDetails
                text: qsTr("Source details")
                Accessible.name: qsTr("Open source details")
                implicitHeight: 26
                onClicked: root.sourceDetailsRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: sourceDetailsBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
                HoverToolTip { text: qsTr("Inspect the release sources for this download") }
            }

            Button {
                id: downloadsBtn
                objectName: "offlineProgressDownloads"
                visible: root.showDownloads
                text: qsTr("Downloads")
                Accessible.name: qsTr("Open downloads")
                implicitHeight: 26
                onClicked: root.openDownloadsRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: downloadsBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
                HoverToolTip {
                    text: qsTr("Open the Downloads view")
                    shortcut: Shortcuts.label("openDownloads")
                }
            }

            ToolButton {
                id: dismissBtn
                objectName: "offlineProgressDismiss"
                visible: root.terminal
                text: "×"
                implicitWidth: 24
                implicitHeight: 24
                Accessible.name: qsTr("Dismiss download details")
                HoverToolTip { text: qsTr("Dismiss download details") }
                onClicked: root.dismissRequested()
                contentItem: Label { text: dismissBtn.text; color: Theme.textMuted; font.pixelSize: Theme.fontSm }
            }
        }

        ProgressBar {
            objectName: "offlineProgressBar"
            Layout.fillWidth: true
            visible: root.showBar
            from: 0
            to: 100
            value: root.percent >= 0 ? root.percent : 0
        }

        BusyIndicator {
            id: spinner
            objectName: "offlineProgressSpinner"
            Layout.alignment: Qt.AlignHCenter
            visible: root.showSpinner
            running: visible
            implicitWidth: 22
            implicitHeight: 22
        }

        Label {
            objectName: "offlineProgressError"
            visible: root.showError
            Layout.fillWidth: true
            text: root.effectiveErrorText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.name: qsTr("Download error: %1").arg(root.effectiveErrorText)
        }

        Label {
            objectName: "offlineProgressDetail"
            visible: !root.compactDone && root.detailText.length > 0
            Layout.fillWidth: true
            text: root.detailText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
            Accessible.name: root.detailText
        }
    }
}
