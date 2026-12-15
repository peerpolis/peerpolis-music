import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 68: compact player for the tray flow. It shares the single
// AudioController context property with the main window; it has no playback
// state of its own and never starts a second player.
Item {
    id: miniPlayer
    objectName: "miniPlayer"

    signal closeRequested()
    signal openMainRequested()

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool hasCast: typeof castController !== "undefined" && castController !== null
    readonly property bool castActive: hasCast && castController.casting
    readonly property bool playing: castActive
        ? (castController.transport === "PLAYING" || castController.transport === "BUFFERING")
        : (hasCtrl && audioController.playing)
    readonly property bool paused: castActive
        ? (castController.transport === "PAUSED" || castController.transport === "PAUSED_PLAYBACK")
        : (hasCtrl && audioController.paused)
    readonly property var track: hasCtrl ? audioController.currentTrack : ({})
    readonly property string trackTitle: track && track.title ? String(track.title) : qsTr("Nothing playing")
    readonly property string trackArtist: track && track.artist_name ? String(track.artist_name)
        : (track && track.album ? String(track.album) : "")
    readonly property string coverPath: track && track.cover_thumb_path ? String(track.cover_thumb_path) : ""

    Rectangle {
        anchors.fill: parent
        radius: Theme.radiusMd
        color: Theme.bgSurface
        border.color: Theme.borderSubtle
        border.width: 1

        RowLayout {
            anchors.fill: parent
            anchors.margins: Theme.spaceSm
            spacing: Theme.spaceSm

            Rectangle {
                Layout.preferredWidth: 64
                Layout.preferredHeight: 64
                radius: Theme.radiusSm
                color: Theme.bgElevated
                clip: true

                Image {
                    anchors.fill: parent
                    source: miniPlayer.coverPath.length > 0 && typeof coreBridge !== "undefined" && coreBridge !== null
                        ? coreBridge.toFileUrl(miniPlayer.coverPath) : ""
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: true
                }

                Icon {
                    anchors.centerIn: parent
                    visible: miniPlayer.coverPath.length === 0
                    name: "music_note"
                    size: Theme.iconLg
                    color: Theme.textMuted
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 2

                Label {
                    objectName: "miniPlayerTitle"
                    Layout.fillWidth: true
                    text: miniPlayer.trackTitle
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    elide: Text.ElideRight
                }

                Label {
                    objectName: "miniPlayerArtist"
                    Layout.fillWidth: true
                    visible: miniPlayer.trackArtist.length > 0
                    text: miniPlayer.trackArtist
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideRight
                }
            }

            ToolButton {
                objectName: "miniPlayerPrevious"
                Accessible.name: qsTr("Previous track")
                enabled: miniPlayer.hasCtrl && audioController.canGoPrevious
                onClicked: miniPlayer.castActive ? castController.previous() : audioController.previous()
                HoverToolTip { text: qsTr("Previous track") }
                contentItem: Icon {
                    name: "skip_previous"
                    size: Theme.iconSm
                    color: parent.enabled ? Theme.textPrimary : Theme.textMuted
                }
            }

            ToolButton {
                objectName: "miniPlayerPlayPause"
                Accessible.name: miniPlayer.playing ? qsTr("Pause") : qsTr("Play")
                enabled: miniPlayer.castActive || (miniPlayer.hasCtrl && audioController.hasCurrentTrack)
                onClicked: miniPlayer.castActive ? castController.togglePlayPause() : audioController.togglePlayPause()
                HoverToolTip { text: miniPlayer.playing ? qsTr("Pause") : qsTr("Play") }
                contentItem: Icon {
                    name: miniPlayer.playing ? "pause" : "play_arrow"
                    size: Theme.iconMd
                    color: parent.enabled ? Theme.accent : Theme.textMuted
                }
            }

            ToolButton {
                objectName: "miniPlayerNext"
                Accessible.name: qsTr("Next track")
                enabled: miniPlayer.hasCtrl && audioController.canGoNext
                onClicked: miniPlayer.castActive ? castController.next() : audioController.next()
                HoverToolTip { text: qsTr("Next track") }
                contentItem: Icon {
                    name: "skip_next"
                    size: Theme.iconSm
                    color: parent.enabled ? Theme.textPrimary : Theme.textMuted
                }
            }

            ToolButton {
                objectName: "miniPlayerOpenMain"
                Accessible.name: qsTr("Open the main window")
                onClicked: miniPlayer.openMainRequested()
                HoverToolTip { text: qsTr("Open the main window") }
                contentItem: Icon {
                    name: "open_in_full"
                    size: Theme.iconSm
                    color: Theme.textSecondary
                }
            }

            ToolButton {
                objectName: "miniPlayerClose"
                Accessible.name: qsTr("Hide the mini player")
                onClicked: miniPlayer.closeRequested()
                HoverToolTip { text: qsTr("Hide the mini player") }
                contentItem: Icon {
                    name: "close"
                    size: Theme.iconSm
                    color: Theme.textSecondary
                }
            }
        }
    }
}
