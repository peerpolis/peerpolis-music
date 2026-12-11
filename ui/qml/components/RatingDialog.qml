import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI Milestone 65: rate the current track from the track overflow menu.
// Ratings are device-local (0 = unrated, 1..5 stars).
Dialog {
    id: dlg

    property string trackKey: ""
    property string trackTitle: ""
    property int selectedRating: 0
    property int loadedRating: 0
    property string pendingGetId: ""
    property string pendingSetId: ""
    property string statusText: ""

    signal rated(string trackKey, int rating)

    title: qsTr("Rate track")
    modal: true
    anchors.centerIn: Overlay.overlay
    width: 360
    standardButtons: Dialog.NoButton

    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
    }

    function openFor(track) {
        trackKey = track && track.track_key ? String(track.track_key) : ""
        trackTitle = track && track.title ? String(track.title) : ""
        selectedRating = 0
        loadedRating = 0
        statusText = ""
        open()
        if (trackKey.length > 0 && typeof coreBridge !== "undefined" && coreBridge) {
            pendingGetId = coreBridge.callAsyncParams("library.ratings.get", { track_key: trackKey })
        }
    }

    function save() {
        if (trackKey.length === 0 || typeof coreBridge === "undefined" || !coreBridge) return
        pendingSetId = coreBridge.callAsyncParams("library.ratings.set", {
            track_key: trackKey,
            rating: selectedRating
        })
    }

    Connections {
        target: (typeof coreBridge !== "undefined" && coreBridge) ? coreBridge : null

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === dlg.pendingGetId && method === "library.ratings.get") {
                dlg.pendingGetId = ""
                if (ok && data) {
                    dlg.loadedRating = Number(data.rating || 0)
                    dlg.selectedRating = dlg.loadedRating
                }
                return
            }
            if (requestId === dlg.pendingSetId && method === "library.ratings.set") {
                dlg.pendingSetId = ""
                if (!ok) {
                    dlg.statusText = String(error || qsTr("The rating could not be saved."))
                    return
                }
                dlg.rated(dlg.trackKey, dlg.selectedRating)
                dlg.close()
            }
        }
    }

    contentItem: ColumnLayout {
        spacing: Theme.spaceSm

        Label {
            Layout.fillWidth: true
            text: qsTr("Rate “%1”").arg(dlg.trackTitle.length > 0 ? dlg.trackTitle : qsTr("this track"))
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            font.bold: true
            wrapMode: Text.Wrap
            Accessible.name: text
        }

        RowLayout {
            Layout.alignment: Qt.AlignHCenter
            spacing: Theme.spaceXs

            Repeater {
                model: 5

                delegate: Button {
                    required property int index
                    objectName: "trackRatingStar_" + index
                    Component.onCompleted: objectName = "trackRatingStar_" + index
                    implicitWidth: 42
                    implicitHeight: 42
                    text: index < dlg.selectedRating ? "★" : "☆"
                    Accessible.name: qsTr("Rate %1 star").arg(index + 1)
                    Accessible.description: qsTr("Sets a %1-star rating for this track").arg(index + 1)
                    Accessible.checkable: true
                    Accessible.checked: index < dlg.selectedRating
                    onClicked: dlg.selectedRating = index + 1
                    HoverToolTip { text: qsTr("Rate %1 star").arg(index + 1) }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: parent.hovered ? Theme.bgHover : "transparent"
                    }
                    contentItem: Label {
                        text: parent.text
                        color: index < dlg.selectedRating ? Theme.accent : Theme.textMuted
                        font.pixelSize: 22
                        horizontalAlignment: Text.AlignHCenter
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }
        }

        Label {
            Layout.fillWidth: true
            text: dlg.selectedRating === 0 ? qsTr("Unrated") : qsTr("%1 of 5 stars").arg(dlg.selectedRating)
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            horizontalAlignment: Text.AlignHCenter
        }

        Label {
            Layout.fillWidth: true
            visible: dlg.statusText.length > 0
            text: dlg.statusText
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                objectName: "trackRatingClearButton"
                text: qsTr("Clear rating")
                enabled: dlg.selectedRating !== 0 || dlg.loadedRating !== 0
                Accessible.name: qsTr("Clear rating")
                Accessible.description: qsTr("Removes the stars from this track")
                onClicked: dlg.selectedRating = 0
            }
            Item { Layout.fillWidth: true }
            Button {
                objectName: "trackRatingCancelButton"
                text: qsTr("Cancel")
                Accessible.name: qsTr("Cancel")
                onClicked: dlg.close()
            }
            Button {
                objectName: "trackRatingSaveButton"
                text: qsTr("Save")
                Accessible.name: qsTr("Save rating")
                Accessible.description: qsTr("Stores this rating on the device")
                onClicked: dlg.save()
            }
        }
    }
}
