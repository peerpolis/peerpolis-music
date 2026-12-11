import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: explicit quit when playback or client-driven downloads are
// still running. Cancel keeps everything exactly as it was.
Dialog {
    id: quitDialog
    objectName: "desktopQuitDialog"

    property bool playing: false
    property int activeDownloads: 0

    signal confirmed()
    signal cancelled()

    title: qsTr("Quit PeerPolis Music?")
    modal: true
    width: 480
    anchors.centerIn: Overlay.overlay
    standardButtons: Dialog.NoButton

    onClosed: quitDialog.cancelled()

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            Layout.fillWidth: true
            text: quitDialog.activeDownloads > 0
                ? qsTr("Playback will stop. %1 active download(s) will stop and can be resumed when you reopen the app.").arg(quitDialog.activeDownloads)
                : qsTr("Playback will stop.")
            color: Theme.textPrimary
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.alignment: Qt.AlignRight
            spacing: Theme.spaceSm

            Button {
                objectName: "desktopQuitCancelButton"
                text: qsTr("Keep running")
                Accessible.name: text
                Accessible.description: qsTr("Keeps playback and downloads running")
                onClicked: quitDialog.close()
            }

            Button {
                objectName: "desktopQuitConfirmButton"
                text: qsTr("Quit")
                Accessible.name: qsTr("Quit PeerPolis Music")
                Accessible.description: qsTr("Stops playback and closes the app")
                onClicked: {
                    quitDialog.close()
                    quitDialog.confirmed()
                }
            }
        }
    }
}
