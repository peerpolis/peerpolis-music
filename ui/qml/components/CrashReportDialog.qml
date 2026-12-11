import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: preview/save/delete for the opt-in local crash report.
Dialog {
    id: crashDialog
    objectName: "crashReportDialog"

    property string reportText: ""
    property string reportSummary: ""

    signal saveRequested(string path)
    signal deleteRequested()

    title: qsTr("Crash report")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: Math.min(720, Overlay.overlay ? Overlay.overlay.width - 48 : 720)
    height: Math.min(560, Overlay.overlay ? Overlay.overlay.height - 48 : 560)
    standardButtons: Dialog.NoButton

    function saveTo(path) {
        if (path && path.length > 0) {
            crashDialog.saveRequested(path)
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            Layout.fillWidth: true
            text: qsTr("This report is stored on this computer and is never uploaded. Attach it to a bug report if you want to share it.")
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
                    id: crashPreviewArea
                    objectName: "crashPreviewArea"
                    text: crashDialog.reportText
                    readOnly: true
                    selectByMouse: true
                    wrapMode: TextArea.NoWrap
                    color: Theme.textPrimary
                    font.family: "monospace"
                    font.pixelSize: Theme.fontXs
                    Accessible.name: qsTr("Crash report preview")
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Item { Layout.fillWidth: true }

            Button {
                objectName: "crashSaveButton"
                text: qsTr("Save…")
                Accessible.name: qsTr("Save the crash report")
                Accessible.description: qsTr("Saves the previewed report to a file you choose")
                enabled: crashDialog.reportText.length > 0
                onClicked: crashFileDialog.open()
                HoverToolTip { text: qsTr("Save the crash report to a file") }
            }

            Button {
                objectName: "crashDeleteButton"
                text: qsTr("Delete")
                Accessible.name: qsTr("Delete the crash report")
                Accessible.description: qsTr("Deletes the stored crash report")
                onClicked: crashDialog.deleteRequested()
                HoverToolTip { text: qsTr("Delete the stored crash report") }
            }

            Button {
                objectName: "crashCloseButton"
                text: qsTr("Close")
                Accessible.name: qsTr("Close the crash report")
                onClicked: crashDialog.close()
            }
        }
    }

    FileDialog {
        id: crashFileDialog
        title: qsTr("Save crash report")
        fileMode: FileDialog.SaveFile
        defaultSuffix: "txt"
        nameFilters: [qsTr("Text files (*.txt)"), qsTr("All files (*)")]
        onAccepted: {
            var path = selectedFile.toString()
            if (path.indexOf("file://") === 0) path = path.substring(7)
            crashDialog.saveTo(path)
        }
    }
}
