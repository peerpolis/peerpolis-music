import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: albumView

    property string albumMbid: ""
    property bool loading: false
    property string errorMessage: ""
    property string pendingRequestId: ""

    property string albumTitle: ""
    property string artistMbid: ""
    property string artistName: ""
    property string releaseType: ""
    property string releaseDate: ""
    property string labelName: ""
    property int trackCount: 0
    property double totalDurationMs: 0
    property url coverUrl: ""
    property string accentHex: "#1DB954"

    signal openArtist(string mbid)

    contentWidth: availableWidth
    clip: true

    JsonListModel {
        id: tracklistModel
    }

    function loadAlbum(mbid) {
        albumMbid = mbid ? mbid.trim() : ""
        errorMessage = ""
        if (albumMbid.length === 0 || !coreBridge || !coreBridge.coreConnected) {
            return
        }
        loading = true
        pendingRequestId = coreBridge.callAsyncParams("catalog.album", { mbid: albumMbid })
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId !== albumView.pendingRequestId || method !== "catalog.album") {
                return
            }
            albumView.loading = false
            if (!ok) {
                albumView.errorMessage = error
                return
            }
            albumView.errorMessage = ""
            albumView.albumTitle = data && data.title ? data.title : ""
            albumView.artistMbid = data && data.artist_mbid ? data.artist_mbid : ""
            albumView.artistName = data && data.artist_name ? data.artist_name : ""
            albumView.releaseType = data && data.release_type ? data.release_type : "Album"
            albumView.releaseDate = data && data.release_date ? data.release_date : ""
            albumView.labelName = data && data.label ? data.label : ""
            albumView.trackCount = data && data.track_count ? data.track_count : 0
            albumView.totalDurationMs = data && data.total_duration_ms ? data.total_duration_ms : 0
            albumView.accentHex = data && data.accent_hex ? data.accent_hex : "#1DB954"

            var coverPath = data && data.cover_full_path
                ? data.cover_full_path
                : (data && data.cover_thumb_path ? data.cover_thumb_path : "")
            albumView.coverUrl = coverPath.length > 0 ? coreBridge.toFileUrl(coverPath) : ""

            tracklistModel.setItems(data && data.tracks ? data.tracks : [])
        }
    }

    ColumnLayout {
        width: albumView.availableWidth
        spacing: Theme.spaceLg

        // Dynamic Gradient Album Header
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: 256
            color: Theme.bgElevated

            Rectangle {
                anchors.fill: parent
                gradient: Gradient {
                    GradientStop { position: 0.0; color: Theme.tintColor(albumView.accentHex, 0.55) }
                    GradientStop { position: 1.0; color: Theme.bgSurface }
                }
            }

            RowLayout {
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceLg

                // High-res Album Cover
                Rectangle {
                    width: 196
                    height: 196
                    radius: Theme.radiusMd
                    color: Theme.tintColor(albumView.accentHex, 0.30)
                    border.color: Theme.borderSubtle
                    border.width: 1
                    clip: true

                    Image {
                        id: coverImg
                        anchors.fill: parent
                        source: albumView.coverUrl
                        fillMode: Image.PreserveAspectCrop
                        visible: status === Image.Ready
                    }

                    Label {
                        anchors.centerIn: parent
                        visible: coverImg.status !== Image.Ready
                        text: albumView.albumTitle.length > 0 ? albumView.albumTitle.charAt(0).toUpperCase() : "♪"
                        color: Theme.textPrimary
                        font.pixelSize: 56
                        font.bold: true
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.alignment: Qt.AlignBottom
                    spacing: Theme.spaceXs

                    Label {
                        text: albumView.releaseType.toUpperCase()
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Label {
                        Layout.fillWidth: true
                        text: albumView.albumTitle.length > 0
                            ? albumView.albumTitle
                            : (albumView.loading ? qsTr("Loading Album...") : qsTr("Select an Album"))
                        color: Theme.textPrimary
                        font.pixelSize: 32
                        font.bold: true
                        elide: Text.ElideRight
                        maximumLineCount: 2
                        wrapMode: Text.Wrap
                    }

                    RowLayout {
                        spacing: Theme.spaceSm

                        Label {
                            visible: albumView.artistName.length > 0
                            text: albumView.artistName
                            color: artistLinkArea.containsMouse ? Theme.accentHover : Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                            font.underline: artistLinkArea.containsMouse

                            MouseArea {
                                id: artistLinkArea
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: Qt.PointingHandCursor
                                onClicked: {
                                    if (albumView.artistMbid.length > 0) {
                                        albumView.openArtist(albumView.artistMbid)
                                    }
                                }
                            }
                        }

                        Label {
                            visible: albumView.releaseDate.length >= 4
                            text: "• " + albumView.releaseDate.slice(0, 4)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.trackCount > 0
                            text: "• " + qsTr("%1 tracks").arg(albumView.trackCount)
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }

                        Label {
                            visible: albumView.totalDurationMs > 0 && coreBridge
                            text: "• " + (coreBridge ? coreBridge.formatDurationMs(albumView.totalDurationMs) : "")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                        }
                    }

                    Label {
                        visible: albumView.labelName.length > 0
                        text: qsTr("Label: %1").arg(albumView.labelName)
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }
                }

                BusyIndicator {
                    visible: albumView.loading
                    running: albumView.loading
                    Layout.alignment: Qt.AlignTop
                }
            }
        }

        // Error banner
        Label {
            visible: albumView.errorMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: albumView.errorMessage
            color: Theme.statusError
            font.pixelSize: Theme.fontSm
            wrapMode: Text.Wrap
        }

        // Numbered Tracklist
        ColumnLayout {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            spacing: 2

            // Column headers
            RowLayout {
                Layout.fillWidth: true
                Layout.leftMargin: Theme.spaceSm
                Layout.rightMargin: Theme.spaceSm
                Layout.bottomMargin: Theme.spaceXs
                spacing: Theme.spaceMd

                Label {
                    Layout.preferredWidth: 28
                    horizontalAlignment: Text.AlignHCenter
                    text: "#"
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("TITLE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    text: qsTr("SOURCE")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }

                Label {
                    Layout.preferredWidth: 46
                    horizontalAlignment: Text.AlignRight
                    text: qsTr("TIME")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                }
            }

            Rectangle {
                Layout.fillWidth: true
                height: 1
                color: Theme.borderSubtle
                Layout.bottomMargin: Theme.spaceXs
            }

            Repeater {
                model: tracklistModel

                delegate: TrackRow {
                    required property int trackNumber
                    required property string title
                    required property string artistName
                    required property string artistMbid
                    required property string durationText
                    required property string availabilityTier

                    Layout.fillWidth: true
                    showCover: false
                    showAlbum: false
                    onArtistClicked: {
                        if (artistMbid.length > 0) {
                            albumView.openArtist(artistMbid)
                        }
                    }
                }
            }
        }

        Item { implicitHeight: Theme.spaceLg }
    }
}
