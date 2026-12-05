import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI M19: server-side Debrid cloud-cache governance. All validation and clamping
// happens in Go; this card only renders the effective values.
Rectangle {
    id: debridCloudSettings
    objectName: "debridCloudSettingsSection"

    property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    property var cloudSettings: ({})
    property string reqGetId: ""
    property string reqSetId: ""
    property string statusMessage: ""
    property bool statusIsError: false
    property bool suppressSave: false

    implicitHeight: cardCol.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle

    function loadSettings() {
        if (!hasBridge) return
        if (reqGetId !== "") return
        reqGetId = coreBridge.callAsyncParams("debrid.cloud.settings", {})
    }

    function saveSettings() {
        if (!hasBridge || suppressSave) return
        reqSetId = coreBridge.callAsyncParams("debrid.cloud.settings.set", {
            mode: debridCloudMode.currentText === qsTr("Automatic") ? "auto" : "manual",
            max_concurrent_jobs: maxJobsSpin.value,
            per_provider_cap: perProviderSpin.value,
            auto_download_after_cache: autoDownloadToggle.checked
        })
    }

    function applySettings(data) {
        if (!data) return
        cloudSettings = data
        suppressSave = true
        debridCloudMode.currentIndex = data.mode === "auto" ? 1 : 0
        maxJobsSpin.value = Number(data.max_concurrent_jobs || 2)
        perProviderSpin.value = Number(data.per_provider_cap || 1)
        autoDownloadToggle.checked = !!data.auto_download_after_cache
        suppressSave = false
    }

    Component.onCompleted: loadSettings()
    function handleCompleted(requestId, method, ok, data, error) {
        if (!requestId || requestId.length === 0) return
        if (requestId === reqGetId && method === "debrid.cloud.settings") {
            reqGetId = ""
            if (ok) applySettings(data)
            else {
                statusMessage = error || qsTr("Could not load cloud cache settings.")
                statusIsError = true
            }
        } else if (requestId === reqSetId && method === "debrid.cloud.settings.set") {
            reqSetId = ""
            if (!ok) {
                statusMessage = error || qsTr("Could not save cloud cache settings.")
                statusIsError = true
                return
            }
            applySettings(data)
            statusMessage = qsTr("Cloud cache settings saved.")
            statusIsError = false
        }
    }


    ColumnLayout {
        id: cardCol
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceSm

        Label {
            text: qsTr("Debrid Cloud Cache")
            color: Theme.textPrimary
            font.pixelSize: Theme.fontMd
            font.bold: true
        }
        Label {
            Layout.fillWidth: true
            text: qsTr("Ask your Debrid provider to download uncached album torrents server-side, then hand them off through peerpolisd.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceMd

            Label { id: modeLabel; text: qsTr("Mode"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            ComboBox {
                id: debridCloudMode
                objectName: "debridCloudModeCombo"
                property string helpKey: "debrid.cloud_mode"
                Accessible.labelledBy: modeLabel
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                Layout.preferredWidth: 180
                model: [qsTr("Manual only (ask)"), qsTr("Automatic")]
                onActivated: debridCloudSettings.saveSettings()
            }
            Item { Layout.fillWidth: true }
        }
        HelpText { Layout.fillWidth: true; helpKey: "debrid.cloud_mode" }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceMd

            Label { id: maxJobsLabel; text: qsTr("Max concurrent jobs"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            SpinBox {
                id: maxJobsSpin
                objectName: "debridCloudMaxJobsSpin"
                property string helpKey: "debrid.max_concurrent_jobs"
                Accessible.labelledBy: maxJobsLabel
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                from: 1
                to: 8
                editable: false
                onValueModified: debridCloudSettings.saveSettings()
            }
            Label { id: perProviderLabel; text: qsTr("Per provider"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
            SpinBox {
                id: perProviderSpin
                objectName: "debridCloudPerProviderCapSpin"
                property string helpKey: "debrid.per_provider_cap"
                Accessible.labelledBy: perProviderLabel
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                from: 1
                to: 4
                editable: false
                onValueModified: debridCloudSettings.saveSettings()
            }
            Item { Layout.fillWidth: true }
        }
        HelpText { Layout.fillWidth: true; helpKey: "debrid.max_concurrent_jobs" }
        HelpText { Layout.fillWidth: true; helpKey: "debrid.per_provider_cap" }

        CheckBox {
            id: autoDownloadToggle
            objectName: "debridCloudAutoDownloadToggle"
            property string helpKey: "debrid.auto_download_after_cache"
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            Layout.fillWidth: true
            text: qsTr("Download fully cached albums to the offline folder")
            onToggled: debridCloudSettings.saveSettings()
            contentItem: Label {
                text: autoDownloadToggle.text
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                leftPadding: autoDownloadToggle.indicator.width + autoDownloadToggle.spacing
                verticalAlignment: Text.AlignVCenter
                wrapMode: Text.Wrap
            }
        }
        HelpText { Layout.fillWidth: true; helpKey: "debrid.auto_download_after_cache" }

        Label {
            objectName: "debridCloudSettingsStatus"
            Layout.fillWidth: true
            visible: debridCloudSettings.statusMessage.length > 0
            text: debridCloudSettings.statusMessage
            color: debridCloudSettings.statusIsError ? Theme.statusError : Theme.accent
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }
    }
}
