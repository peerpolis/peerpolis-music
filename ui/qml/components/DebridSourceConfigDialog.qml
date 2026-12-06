import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// UI M26.3: edit the daemon [source] policy and limits through the Core M18.2
// configuration RPC. The daemon validates and writes the TOML atomically; every
// save requires a daemon restart, which the response states explicitly.
OverlayPanel {
    id: root
    objectName: "debridSourceConfigDialog"

    property var config: ({})
    signal saveRequested(var config)

    title: qsTr("Source policy & limits")
    minWidth: 360
    preferredWidth: 620
    minHeight: 420
    preferredHeight: 640
    closeObjectName: "debridSourceConfigDialogClose"
    initialFocusItem: enabledSwitch

    function openWith(configData) {
        root.config = configData || ({})
        enabledSwitch.checked = !!root.config.enabled
        policyCombo.currentIndex = String(root.config.policy || "open") === "allowlist" ? 1 : 0
        allowlistField.text = root.config.allowlist ? root.config.allowlist.join(", ") : ""
        maxFileField.text = String(Number(root.config.max_file_bytes || 8589934592))
        concurrencyField.text = String(Number(root.config.max_concurrent_fills || 4))
        queueField.text = String(Number(root.config.queue_size || 32))
        rpmField.text = String(Number(root.config.requests_per_minute || 2))
        perDayField.text = String(Number(root.config.max_requests_per_day || 60))
        budgetField.text = String(Number(root.config.daily_budget_bytes || 21474836480))
        dailyFillsField.text = String(Number(root.config.daily_max_fills || 50))
        retentionField.text = String(Number(root.config.retention_seconds || 86400))
        cacheField.text = String(Number(root.config.max_cache_bytes || 21474836480))
        timeoutField.text = String(Number(root.config.fill_timeout_seconds || 1800))
        graceField.text = String(Number(root.config.verification_grace_seconds || 300))
        historyRetentionField.text = String(Number(root.config.history_retention_seconds || 604800))
        historyEntriesField.text = String(Number(root.config.history_max_entries || 2000))
        root.open()
    }

    function submit() {
        var allowlist = []
        var parts = String(allowlistField.text || "").split(",")
        for (var i = 0; i < parts.length; i++) {
            var id = parts[i].trim()
            if (id.length > 0) allowlist.push(id)
        }
        root.saveRequested({
            enabled: enabledSwitch.checked,
            policy: policyCombo.currentIndex === 1 ? "allowlist" : "open",
            allowlist: allowlist,
            max_file_bytes: Number(maxFileField.text || 0),
            max_concurrent_fills: Number(concurrencyField.text || 0),
            queue_size: Number(queueField.text || 0),
            requests_per_minute: Number(rpmField.text || 0),
            max_requests_per_day: Number(perDayField.text || 0),
            daily_budget_bytes: Number(budgetField.text || 0),
            daily_max_fills: Number(dailyFillsField.text || 0),
            retention_seconds: Number(retentionField.text || 0),
            max_cache_bytes: Number(cacheField.text || 0),
            fill_timeout_seconds: Number(timeoutField.text || 0),
            verification_grace_seconds: Number(graceField.text || 0),
            history_retention_seconds: Number(historyRetentionField.text || 0),
            history_max_entries: Number(historyEntriesField.text || 0)
        })
        root.close()
    }

    body: ColumnLayout {
        objectName: "debridSourceConfigBody"
        anchors.fill: parent
        spacing: Theme.spaceSm

        Label {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.fillWidth: true
            text: qsTr("peerpolisd writes these values to the [source] table of its config and requires a restart to apply them. Nothing is applied live.")
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        ScrollView {
            Layout.fillWidth: true
            Layout.fillHeight: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            clip: true
            ColumnLayout {
                width: parent.width
                spacing: Theme.spaceXs

                Switch {
                    id: enabledSwitch
                    objectName: "debridSourceConfigEnabled"
                    text: qsTr("Enable the source-peer role after restart")
                    Accessible.name: qsTr("Enable source-peer role after restart")
                    Accessible.description: qsTr("Enables the source role in the written config; peerpolisd applies it only after a restart.")
                    checked: false
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Label { text: qsTr("Policy:"); color: Theme.textSecondary; font.pixelSize: Theme.fontSm }
                    ComboBox {
                        id: policyCombo
                        objectName: "debridSourceConfigPolicy"
                        Layout.fillWidth: true
                        model: [qsTr("open"), qsTr("allowlist")]
                        Accessible.name: qsTr("Source request policy")
                        Accessible.description: qsTr("Chooses whether any peer or only allowlisted UserIDs may request fills; applied after restart.")
                    }
                }

                Label { Layout.fillWidth: true; text: qsTr("Allowlist (comma-separated UserIDs, used when policy is allowlist):"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs; wrapMode: Text.Wrap }
                TextField {
                    id: allowlistField
                    objectName: "debridSourceConfigAllowlist"
                    Layout.fillWidth: true
                    placeholderText: qsTr("userid1, userid2")
                    Accessible.name: qsTr("Allowlist UserIDs")
                    Accessible.description: qsTr("Comma-separated UserIDs allowed to request fills when the policy is allowlist.")
                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: root.width < 520 ? 1 : 2
                    columnSpacing: Theme.spaceSm
                    rowSpacing: Theme.spaceXs

                    Label { text: qsTr("Max file bytes"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: maxFileField
                        objectName: "debridSourceConfigMaxFile"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Max file bytes")
                        Accessible.description: qsTr("Largest file peerpolisd will fetch from a source peer, in bytes.")
                    }

                    Label { text: qsTr("Concurrent fills"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: concurrencyField
                        objectName: "debridSourceConfigConcurrency"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Concurrent fills")
                        Accessible.description: qsTr("Number of source fills peerpolisd may run at once, from 1 to 64.")
                        validator: IntValidator { bottom: 1; top: 64 }
                    }

                    Label { text: qsTr("Queue size"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: queueField
                        objectName: "debridSourceConfigQueue"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Queue size")
                        Accessible.description: qsTr("Maximum pending fill requests peerpolisd keeps, from 1 to 4096.")
                        validator: IntValidator { bottom: 1; top: 4096 }
                    }

                    Label { text: qsTr("Requests / minute"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: rpmField
                        objectName: "debridSourceConfigRPM"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Requests per minute")
                        Accessible.description: qsTr("Source request limit per minute, from 1 to 600.")
                        validator: IntValidator { bottom: 1; top: 600 }
                    }

                    Label { text: qsTr("Requests / day"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: perDayField
                        objectName: "debridSourceConfigPerDay"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Requests per day")
                        Accessible.description: qsTr("Source request limit per day, from 1 to 100000.")
                        validator: IntValidator { bottom: 1; top: 100000 }
                    }

                    Label { text: qsTr("Daily budget bytes"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: budgetField
                        objectName: "debridSourceConfigBudget"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Daily budget bytes")
                        Accessible.description: qsTr("Daily transfer budget for source fills, in bytes.")
                    }

                    Label { text: qsTr("Daily max fills"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: dailyFillsField
                        objectName: "debridSourceConfigDailyFills"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Daily max fills")
                        Accessible.description: qsTr("Maximum source fills started per day, from 1 to 100000.")
                        validator: IntValidator { bottom: 1; top: 100000 }
                    }

                    Label { text: qsTr("Retention seconds"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: retentionField
                        objectName: "debridSourceConfigRetention"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Retention seconds")
                        Accessible.description: qsTr("How long fetched content stays retained, from 60 to 2592000 seconds.")
                        validator: IntValidator { bottom: 60; top: 2592000 }
                    }

                    Label { text: qsTr("Max cache bytes"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: cacheField
                        objectName: "debridSourceConfigCache"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Max cache bytes")
                        Accessible.description: qsTr("Upper bound on source cache storage, in bytes.")
                    }

                    Label { text: qsTr("Fill timeout seconds"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: timeoutField
                        objectName: "debridSourceConfigTimeout"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Fill timeout seconds")
                        Accessible.description: qsTr("Per-fill time limit, from 60 to 21600 seconds.")
                        validator: IntValidator { bottom: 60; top: 21600 }
                    }

                    Label { text: qsTr("Verification grace seconds"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: graceField
                        objectName: "debridSourceConfigGrace"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Verification grace seconds")
                        Accessible.description: qsTr("Grace period for verifying a finished fill, from 1 to 21600 seconds.")
                        validator: IntValidator { bottom: 1; top: 21600 }
                    }

                    Label { text: qsTr("History retention seconds"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: historyRetentionField
                        objectName: "debridSourceConfigHistoryRetention"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("History retention seconds")
                        Accessible.description: qsTr("How long source history is kept, from 60 to 7776000 seconds.")
                        validator: IntValidator { bottom: 60; top: 7776000 }
                    }

                    Label { text: qsTr("History max entries"); color: Theme.textSecondary; font.pixelSize: Theme.fontXs }
                    TextField {
                        id: historyEntriesField
                        objectName: "debridSourceConfigHistoryEntries"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("History max entries")
                        Accessible.description: qsTr("Maximum source history entries kept, from 1 to 100000.")
                        validator: IntValidator { bottom: 1; top: 100000 }
                    }
                }
            }
        }

        RowLayout {
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            Layout.fillWidth: true
            spacing: Theme.spaceSm
            Item { Layout.fillWidth: true }
            Button {
                objectName: "debridSourceConfigDialogCancel"
                text: qsTr("Cancel")
                onClicked: root.close()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: 12; rightPadding: 12 }
            }
            Button {
                objectName: "debridSourceConfigDialogSave"
                text: qsTr("Save (restart required)")
                Accessible.description: qsTr("Writes the [source] table to peerpolisd's config; the new values apply only after the daemon restarts.")
                onClicked: root.submit()
                background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontSm; leftPadding: 12; rightPadding: 12 }
                HoverToolTip { text: qsTr("Save source policy and limits to the daemon config") }
            }
        }
    }
}
