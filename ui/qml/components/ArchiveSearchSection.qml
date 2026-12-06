import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Separate, opt-in Internet Archive results section for Search. It never
// merges into catalog.search and never changes All/counts/Home.
ColumnLayout {
    id: archiveSearchSection
    property string query: ""
    property bool expanded: false
    property bool loading: false
    property string message: ""
    property var results: []
    property string reqId: ""
    property string reqStatusId: ""
    property bool available: false
    property bool archiveEnabled: false
    signal openItemRequested(string identifier)

    visible: expanded || query.length > 0
    onQueryChanged: if (query.length > 0 && reqStatusId === "") refreshStatus()
    Component.onCompleted: refreshStatus()
    Layout.fillWidth: true
    Layout.leftMargin: Theme.spaceLg
    Layout.rightMargin: Theme.spaceLg
    spacing: Theme.spaceSm

    RowLayout {
        Layout.fillWidth: true
        Label {
            text: qsTr("Internet Archive")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
        }
        Item { Layout.fillWidth: true }
        Button {
            objectName: "archiveSearchSectionSearchButton"
            text: archiveSearchSection.loading ? qsTr("Searching…") : qsTr("Search archive.org")
            enabled: archiveSearchSection.query.length > 0 && !archiveSearchSection.loading
            focusPolicy: Qt.NoFocus
            onClicked: archiveSearchSection.search()
        }
    }

    Label {
        Layout.fillWidth: true
        visible: archiveSearchSection.message.length > 0
        text: archiveSearchSection.message
        color: Theme.textMuted
        font.pixelSize: Theme.fontXs
        wrapMode: Text.Wrap
    }

    Repeater {
        model: archiveSearchSection.results
        delegate: Rectangle {
            Layout.fillWidth: true
            implicitHeight: row.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            RowLayout {
                id: row
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                Label {
                    Layout.fillWidth: true
                    text: (modelData.title || modelData.identifier || "") + (modelData.creator ? " • " + modelData.creator : "")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontSm
                    elide: Text.ElideRight
                }
                Label {
                    visible: !!modelData.restricted
                    text: qsTr("restricted")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
                Button {
                    objectName: "archiveSearchSectionOpenButton"
                    text: qsTr("Open")
                    focusPolicy: Qt.NoFocus
                    onClicked: archiveSearchSection.openItemRequested(modelData.identifier)
                }
            }
        }
    }

    function refreshStatus() {
        if (typeof coreBridge === "undefined" || !coreBridge) return
        reqStatusId = coreBridge.callAsyncParams("archive.status", {})
    }

    function search() {
        var q = query.trim()
        if (q.length === 0 || loading) return
        if (!available) {
            message = qsTr("Internet Archive is unavailable on this peerpolisd.")
            return
        }
        if (!archiveEnabled) {
            message = qsTr("Enable Internet Archive in Addons to search archive.org.")
            return
        }
        loading = true
        message = qsTr("Searching archive.org…")
        reqId = coreBridge.callAsyncParams("archive.search", { query: q, limit: 15 })
    }

    Connections {
        target: coreBridge
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === archiveSearchSection.reqStatusId) {
                archiveSearchSection.reqStatusId = ""
                if (ok && data) {
                    archiveSearchSection.available = !!data.supported
                    archiveSearchSection.archiveEnabled = !!(data.config && data.config.enabled)
                    if (!archiveSearchSection.available) {
                        archiveSearchSection.message = data.message || qsTr("Internet Archive is unavailable.")
                    } else if (!archiveSearchSection.archiveEnabled) {
                        archiveSearchSection.message = qsTr("Enable Internet Archive in Addons to search archive.org.")
                    } else {
                        archiveSearchSection.message = ""
                    }
                } else {
                    archiveSearchSection.message = error
                }
                return
            }
            if (requestId !== archiveSearchSection.reqId) return
            archiveSearchSection.reqId = ""
            archiveSearchSection.loading = false
            if (ok && data) {
                archiveSearchSection.results = data.items || []
                archiveSearchSection.message = archiveSearchSection.results.length > 0 ? "" : qsTr("No archive.org results.")
            } else {
                archiveSearchSection.message = error
            }
        }
    }
}
