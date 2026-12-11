import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: preview-before-save diagnostics bundle. Everything shown
// here is exactly what will be written; nothing is uploaded.
Dialog {
    id: bundleDialog
    objectName: "diagnosticsBundleDialog"

    property string bundleText: ""
    property string bundleDigest: ""
    property string defaultPath: ""
    property string errorText: ""
    property bool busy: false

    signal previewRequested()
    signal saveRequested(string path)

    title: qsTr("Diagnostics bundle")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(760, Overlay.overlay ? Overlay.overlay.width - 48 : 760)
    height: Math.min(620, Overlay.overlay ? Overlay.overlay.height - 48 : 620)
    standardButtons: Dialog.NoButton

    function saveTo(path) {
        if (path && path.length > 0) {
            bundleDialog.saveRequested(path)
        }
    }

    onOpened: bundleDialog.previewRequested()

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            Layout.fillWidth: true
            text: qsTr("Preview everything before saving. No API keys, tokens, passwords, tracker URLs, device names or library paths are included.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Rectangle {
            Layout.fillWidth: true
            Layout.fillHeight: true
            radius: Theme.radiusSm
            color: Theme.bgCanvas
            border.color: Theme.borderSubtle
            border.width: 1

            ScrollView {
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                clip: true

                TextArea {
                    id: bundlePreviewArea
                    objectName: "bundlePreviewArea"
                    text: bundleDialog.bundleText
                    readOnly: true
                    selectByMouse: true
                    wrapMode: TextArea.NoWrap
                    color: Theme.textPrimary
                    font.family: "monospace"
                    font.pixelSize: Theme.fontXs
                    Accessible.name: qsTr("Diagnostics bundle preview")
                }
            }
        }

        Label {
            objectName: "bundleIntegrityLabel"
            Layout.fillWidth: true
            text: bundleDialog.bundleDigest.length > 0
                ? qsTr("SHA-256 %1 · %2 bytes").arg(bundleDialog.bundleDigest.substring(0, 16)).arg(bundleDialog.bundleText.length)
                : qsTr("Preparing the preview…")
            color: Theme.textMuted
            font.pixelSize: 10
            wrapMode: Text.Wrap
        }

        Label {
            Layout.fillWidth: true
            visible: bundleDialog.errorText.length > 0
            text: bundleDialog.errorText
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }

            Button {
                objectName: "bundleCopyButton"
                text: qsTr("Copy")
                Accessible.name: qsTr("Copy the bundle preview")
                Accessible.description: qsTr("Copies the previewed bundle to the clipboard")
                enabled: bundleDialog.bundleText.length > 0
                onClicked: {
                    if (typeof coreBridge !== "undefined" && coreBridge !== null) {
                        coreBridge.copyToClipboard(bundleDialog.bundleText)
                    }
                }
                HoverToolTip { text: qsTr("Copy the bundle preview") }
            }

            Button {
                objectName: "bundleSaveButton"
                text: qsTr("Save…")
                Accessible.name: qsTr("Save the diagnostics bundle")
                Accessible.description: qsTr("Saves the previewed bundle to a file you choose")
                enabled: bundleDialog.bundleText.length > 0 && !bundleDialog.busy
                onClicked: bundleFileDialog.open()
                HoverToolTip { text: qsTr("Save the previewed bundle to a file") }
            }

            Button {
                objectName: "bundleCancelButton"
                text: qsTr("Close")
                Accessible.name: qsTr("Close the diagnostics bundle")
                onClicked: bundleDialog.close()
            }
        }
    }

    FileDialog {
        id: bundleFileDialog
        title: qsTr("Save diagnostics bundle")
        fileMode: FileDialog.SaveFile
        defaultSuffix: "json"
        currentFile: bundleDialog.defaultPath.length > 0 ? "file://" + bundleDialog.defaultPath : ""
        nameFilters: [qsTr("JSON files (*.json)"), qsTr("All files (*)")]
        onAccepted: {
            var path = selectedFile.toString()
            if (path.indexOf("file://") === 0) path = path.substring(7)
            bundleDialog.saveTo(path)
        }
    }
}
