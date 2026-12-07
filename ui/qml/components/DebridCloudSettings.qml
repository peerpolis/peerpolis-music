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
    property var cacheCandidates: []
    property var warmSelection: []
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
            auto_download_after_cache: autoDownloadToggle.checked,
            cache_downloaded_torrents: warmToggle.checked,
            cache_provider_ids: selectedWarmProviders()
        })
    }

    function selectedWarmProviders() {
        var out = []
        for (var i = 0; i < warmSelection.length; ++i) {
            var id = String(warmSelection[i])
            for (var j = 0; j < cacheCandidates.length; ++j) {
                if (String(cacheCandidates[j].provider_id) === id && cacheCandidates[j].capable === true) {
                    out.push(id)
                    break
                }
            }
        }
        return out
    }

    function isWarmSelected(providerID) {
        for (var i = 0; i < warmSelection.length; ++i) {
            if (String(warmSelection[i]) === String(providerID)) return true
        }
        return false
    }

    function setWarmSelected(providerID, selected) {
        var next = []
        for (var i = 0; i < warmSelection.length; ++i) {
            if (String(warmSelection[i]) !== String(providerID)) next.push(String(warmSelection[i]))
        }
        if (selected) next.push(String(providerID))
        warmSelection = next
    }

    function applySettings(data) {
        if (!data) return
        cloudSettings = data
        suppressSave = true
        debridCloudMode.currentIndex = data.mode === "auto" ? 1 : 0
        maxJobsSpin.value = Number(data.max_concurrent_jobs || 2)
        perProviderSpin.value = Number(data.per_provider_cap || 1)
        autoDownloadToggle.checked = !!data.auto_download_after_cache
        warmToggle.checked = !!data.cache_downloaded_torrents
        cacheCandidates = data.cache_candidates || []
        warmSelection = []
        var ids = data.cache_provider_ids || []
        for (var i = 0; i < ids.length; ++i) warmSelection.push(String(ids[i]))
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
            Layout.fillWidth: true
            text: qsTr("This remote-first option downloads albums this device does not have. It is never used when caching content you already downloaded.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Rectangle { Layout.fillWidth: true; height: 1; color: Theme.borderSubtle }

        CheckBox {
            id: warmToggle
            objectName: "debridCloudWarmToggle"
            property string helpKey: "debrid.cache_downloaded_torrents"
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            Layout.fillWidth: true
            text: qsTr("Cache downloaded torrents on Debrid for other listeners")
            onToggled: debridCloudSettings.saveSettings()
            contentItem: Label {
                text: warmToggle.text
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                leftPadding: warmToggle.indicator.width + warmToggle.spacing
                verticalAlignment: Text.AlignVCenter
                wrapMode: Text.Wrap
            }
        }
        HelpText { Layout.fillWidth: true; helpKey: "debrid.cache_downloaded_torrents" }

        Label {
            Layout.fillWidth: true
            visible: warmToggle.checked
            text: qsTr("Allow these providers:")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
        }
        ColumnLayout {
            Layout.fillWidth: true
            visible: warmToggle.checked
            spacing: 2
            Repeater {
                model: debridCloudSettings.cacheCandidates
                delegate: CheckBox {
                    id: warmProviderCheck
                    objectName: "debridCloudWarmProvider_" + String(modelData.provider_id || "")
                    Layout.fillWidth: true
                    checked: debridCloudSettings.isWarmSelected(modelData.provider_id)
                    enabled: modelData.capable === true && modelData.enabled === true
                    text: String(modelData.name || modelData.provider_id || "")
                    Accessible.name: text
                    Accessible.description: modelData.reason ? String(modelData.reason) : qsTr("Uses this provider's quota")
                    onToggled: {
                        debridCloudSettings.setWarmSelected(modelData.provider_id, checked)
                        debridCloudSettings.saveSettings()
                    }
                    contentItem: Label {
                        text: warmProviderCheck.text
                        color: warmProviderCheck.enabled ? Theme.textSecondary : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        leftPadding: warmProviderCheck.indicator.width + warmProviderCheck.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }
            }
        }
        Label {
            Layout.fillWidth: true
            visible: warmToggle.checked && debridCloudSettings.cacheCandidates.length === 0
            text: qsTr("No Debrid provider is configured yet.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }
        Label {
            objectName: "debridCloudWarmCostNote"
            Layout.fillWidth: true
            visible: warmToggle.checked
            text: qsTr("Automatic caching spends your Debrid account's traffic. At most one automatic job runs per provider at a time, and your own cloud jobs always go first.")
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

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
