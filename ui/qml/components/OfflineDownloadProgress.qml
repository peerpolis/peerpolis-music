import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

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

    readonly property bool active: !!starting || !!(progress && (progress.scope_state === "starting"
        || progress.scope_state === "resolving"
        || progress.scope_state === "downloading"
        || progress.scope_state === "finalizing"))
    readonly property bool paused: !!progress && progress.scope_state === "paused"
    readonly property bool failed: !!progress && (progress.scope_state === "error"
        || progress.scope_state === "partial"
        || progress.scope_state === "canceled")
    readonly property int percent: progress && progress.percent !== undefined ? Number(progress.percent) : -1
    readonly property string stateText: {
        if (starting) return qsTr("Starting download…")
        if (!progress) return ""
        if (progress.progress_text && progress.progress_text.length > 0) return progress.progress_text
        if (progress.scope_state === "done") return qsTr("Downloaded")
        if (progress.scope_state === "paused") return qsTr("Paused")
        if (progress.scope_state === "canceled") return qsTr("Canceled")
        return qsTr("Downloading…")
    }

    visible: !!starting || !!(progress && progress.scope_state !== undefined)
    implicitHeight: visible ? contentCol.implicitHeight + 16 : 0
    radius: Theme.radiusSm
    color: Theme.bgSurface
    border.color: failed ? Theme.statusWarning : Theme.borderSubtle
    border.width: 1

    ColumnLayout {
        id: contentCol
        anchors.fill: parent
        anchors.margins: 8
        spacing: 5

        RowLayout {
            Layout.fillWidth: true
            spacing: 8

            Label {
                objectName: "offlineProgressText"
                Layout.fillWidth: true
                text: root.stateText
                color: root.failed ? Theme.statusWarning : Theme.textPrimary
                font.pixelSize: Theme.fontXs
                font.bold: true
                elide: Text.ElideRight
            }

            Label {
                visible: root.percent >= 0 && !root.starting
                text: root.percent >= 0 ? (root.percent + "%") : ""
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
            }
        }

        ProgressBar {
            objectName: "offlineProgressBar"
            Layout.fillWidth: true
            visible: root.percent >= 0
            from: 0
            to: 100
            value: root.percent >= 0 ? root.percent : 0
        }

        BusyIndicator {
            Layout.alignment: Qt.AlignHCenter
            visible: root.percent < 0
            running: visible
            implicitWidth: 22
            implicitHeight: 22
        }

        Label {
            objectName: "offlineProgressError"
            visible: root.failed && root.progress && root.progress.error_text
            Layout.fillWidth: true
            text: root.progress && root.progress.error_text ? root.progress.error_text : ""
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: 6

            Button {
                objectName: "offlineRetryButton"
                visible: root.failed
                text: qsTr("Retry Failed")
                implicitHeight: 26
                onClicked: root.retryRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
            }

            Button {
                objectName: "offlinePauseButton"
                visible: root.active
                text: qsTr("Pause")
                implicitHeight: 26
                onClicked: root.pauseRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            }

            Button {
                objectName: "offlineResumeButton"
                visible: root.paused
                text: qsTr("Resume")
                implicitHeight: 26
                onClicked: root.resumeRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs }
            }

            Button {
                objectName: "offlineCancelButton"
                visible: root.active || root.paused
                text: qsTr("Cancel Download")
                implicitHeight: 26
                onClicked: root.cancelRequested()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            }

            Item { Layout.fillWidth: true }

            ToolButton {
                visible: root.failed
                text: "×"
                implicitWidth: 24
                implicitHeight: 24
                onClicked: root.dismissRequested()
                contentItem: Label { text: "×"; color: Theme.textMuted; font.pixelSize: Theme.fontSm }
            }
        }
    }
}
