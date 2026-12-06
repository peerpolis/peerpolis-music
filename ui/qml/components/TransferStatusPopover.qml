import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Popup {
    id: root
    objectName: "transferStatusPopover"

    property var snapshot: ({})
    property bool loading: false

    signal cancelOfflineRequested(string scopeKey)
    signal cancelAlbumCacheRequested(string albumKey)
    signal cancelCloudRequested(string jobId)
    signal cancelTransferRequested(string transferId)
    signal manageAllRequested()

    function refresh() {
        if (typeof coreBridge === "undefined" || !coreBridge || !coreBridge.coreConnected) return
        loading = true
        coreBridge.callAsyncParams("transfers.summary", {})
    }

    onOpened: refresh()
    closePolicy: Popup.CloseOnEscape | Popup.CloseOnPressOutside
    modal: false
    focus: true
    padding: 0
    width: 360
    height: Math.min(520, contentCol.implicitHeight + 24)
    x: parent ? Math.max(8, parent.width - width) : 0
    y: parent ? parent.height - height - 8 : 0
    background: Rectangle {
        radius: Theme.radiusMd
        color: Theme.bgElevated
        border.color: Theme.borderSubtle
        border.width: 1
    }

    contentItem: ColumnLayout {
        id: contentCol
        spacing: 8

        RowLayout {
            Layout.fillWidth: true
            Layout.margins: 12

            Label {
                Layout.fillWidth: true
                text: qsTr("Downloads & Transfers")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontMd
                font.bold: true
            }

            BusyIndicator {
                visible: root.loading
                running: visible
                implicitWidth: 20
                implicitHeight: 20
            }
        }

        Button {
            objectName: "transfersManageAllButton"
            Layout.fillWidth: true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            text: qsTr("Manage all downloads…")
            Accessible.name: qsTr("Manage all downloads")
            Accessible.description: qsTr("Opens Downloads with all active and finished transfers.")
            onClicked: {
                root.close()
                root.manageAllRequested()
            }
            HoverToolTip { text: qsTr("Open the full downloads and transfers manager") }
        }

        CapabilityNotice {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            probed: !!root.snapshot.probed
            supported: !!root.snapshot.transfers_supported
            message: root.snapshot.capability_message ? String(root.snapshot.capability_message) : ""
        }

        Label {
            objectName: "transferEmptyState"
            visible: root.snapshot.rows === undefined || root.snapshot.rows.length === 0
            Layout.fillWidth: true
            Layout.margins: 12
            text: qsTr("No active downloads or transfers.\nAlbum and track downloads will appear here.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.preferredHeight: 360
            clip: true
            contentWidth: availableWidth

            ColumnLayout {
                width: parent.width
                spacing: 6

                Repeater {
                    model: root.snapshot.rows ? root.snapshot.rows : []

                    delegate: Rectangle {
                        id: rowCard
                        required property var modelData
                        objectName: "transferRow_" + String(modelData.row_id || "")
                        Layout.fillWidth: true
                        implicitHeight: rowCol.implicitHeight + 16
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: rowCol
                            anchors.fill: parent
                            anchors.margins: 8
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true

                                Label {
                                    Layout.fillWidth: true
                                    text: modelData.title ? String(modelData.title) : qsTr("Transfer")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Rectangle {
                                    implicitHeight: 18
                                    implicitWidth: badgeLabel.implicitWidth + 10
                                    radius: Theme.radiusPill
                                    color: Theme.bgElevated
                                    border.color: Theme.borderSubtle
                                    Label {
                                        id: badgeLabel
                                        anchors.centerIn: parent
                                        text: modelData.badge ? String(modelData.badge) : ""
                                        color: Theme.textSecondary
                                        font.pixelSize: 9
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: (modelData.state_text ? String(modelData.state_text) : "")
                                    + (modelData.speed_text ? " • " + String(modelData.speed_text) : "")
                                    + (modelData.bytes_text ? " • " + String(modelData.bytes_text) : "")
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }

                            ProgressBar {
                                objectName: "transferProgress_" + String(modelData.row_id || "")
                                Layout.fillWidth: true
                                visible: modelData.progress_percent !== undefined && Number(modelData.progress_percent) >= 0
                                from: 0
                                to: 100
                                value: Math.max(0, Math.min(100, Number(modelData.progress_percent || 0)))
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    visible: !!modelData.error_text
                                    text: modelData.error_text ? String(modelData.error_text) : ""
                                    color: Theme.statusWarning
                                    font.pixelSize: 10
                                    wrapMode: Text.Wrap
                                }
                                Button {
                                    objectName: "transferCancel_" + String(modelData.row_id || "")
                                    visible: !!modelData.cancellable || (String(modelData.kind || "") === "stream" && String(modelData.transfer_id || "").length > 0)
                                    text: qsTr("Cancel")
                                    Accessible.name: qsTr("Cancel this transfer")
                                    Accessible.description: qsTr("Stops this transfer; already downloaded data is kept.")
                                    implicitHeight: 24
                                    onClicked: {
                                        if (modelData.kind === "download") root.cancelOfflineRequested(String(modelData.scope_key || ""))
                                        else if (modelData.kind === "album_cache") root.cancelAlbumCacheRequested(String(modelData.album_key || ""))
                                        else if (modelData.kind === "cloud_cache") root.cancelCloudRequested(String(modelData.job_id || ""))
                                        else if (modelData.kind === "transfer" || modelData.kind === "stream") root.cancelTransferRequested(String(modelData.transfer_id || ""))
                                    }
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: 10 }
                                    HoverToolTip { text: qsTr("Cancel this transfer") }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
