import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: debugView

    property bool embedded: false
    property string activeTab: "logs" // "logs", "traces", "commands"
    property string levelFilter: "ALL"
    property string componentFilter: "All"
    property string searchQuery: ""
    property bool autoScroll: true

    property var logEntries: []
    property var traceEntries: []
    property var commandEntries: []
    property string formattedLogsText: ""
    property string bannerText: ""
    property bool bannerIsError: false

    property string reqLogsId: ""
    property string reqTracesId: ""
    property string reqCommandsId: ""
    property string reqExportCopyId: ""
    property string reqExportSaveId: ""
    property string reqClearId: ""

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool debugEnabled: hasBridge ? coreBridge.debugMode : false
    readonly property string logFilePath: hasBridge ? coreBridge.debugLogFilePath : ""
    readonly property string logDir: hasBridge ? coreBridge.debugLogDir : ""
    readonly property double logFileSizeBytes: hasBridge ? coreBridge.debugLogFileSizeBytes : 0

    function selectTab(tabName) {
        if (tabName === "traces" || tabName === "commands" || tabName === "logs") {
            activeTab = tabName
            refreshActiveTab()
        }
    }

    function refreshAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        coreBridge.fetchDebugStatus()
        refreshLogs()
        refreshTraces()
        refreshCommands()
    }

    function refreshActiveTab() {
        if (!hasBridge || !coreBridge.coreConnected) return
        coreBridge.fetchDebugStatus()
        if (activeTab === "logs") {
            refreshLogs()
        } else if (activeTab === "traces") {
            refreshTraces()
        } else {
            refreshCommands()
        }
    }

    function refreshLogs() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqLogsId = coreBridge.callAsyncParams("debug.logs", {
            level: levelFilter,
            component: componentFilter,
            search: searchQuery,
            limit: 500
        })
    }

    function refreshTraces() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqTracesId = coreBridge.callAsyncParams("debug.traces", { limit: 20 })
    }

    function refreshCommands() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqCommandsId = coreBridge.callAsyncParams("debug.commands", { limit: 200 })
    }

    function copySnapshot() {
        if (!hasBridge || !coreBridge.coreConnected) return
        bannerText = ""
        bannerIsError = false
        reqExportCopyId = coreBridge.callAsyncParams("debug.export", { write_file: false })
    }

    function exportSnapshotFile() {
        if (!hasBridge || !coreBridge.coreConnected) return
        bannerText = ""
        bannerIsError = false
        reqExportSaveId = coreBridge.callAsyncParams("debug.export", { write_file: true })
    }

    function clearBuffers() {
        if (!hasBridge || !coreBridge.coreConnected) return
        bannerText = ""
        bannerIsError = false
        reqClearId = coreBridge.callAsyncParams("debug.clear", {})
    }

    function formatLogs(entries) {
        if (!entries || entries.length === 0) return ""
        var lines = []
        for (var i = 0; i < entries.length; i++) {
            var e = entries[i]
            var line = (e.timestamp || "") + " [" + (e.level || "INFO") + "] [" + (e.source || "go") + "/" + (e.component || "App") + "] " + (e.message || "")
            if (e.attrs) {
                var keys = Object.keys(e.attrs).sort()
                for (var k = 0; k < keys.length; k++) {
                    line += " " + keys[k] + "=" + String(e.attrs[keys[k]])
                }
            }
            lines.push(line)
        }
        return lines.join("\n")
    }

    function outcomeColor(outcome) {
        if (outcome === "ok") return Theme.accent
        if (outcome === "error") return Theme.statusError
        return Theme.statusWarning
    }

    onVisibleChanged: {
        if (visible && hasBridge && coreBridge.coreConnected) {
            refreshAll()
        }
    }

    Component.onCompleted: {
        if (visible && hasBridge && coreBridge.coreConnected) {
            refreshAll()
        }
    }

    Connections {
        target: debugView.hasBridge ? coreBridge : null

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "debug.updated" && debugView.visible) {
                debugView.refreshActiveTab()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === debugView.reqLogsId && method === "debug.logs") {
                debugView.reqLogsId = ""
                if (ok && data && data.entries) {
                    debugView.logEntries = data.entries
                    debugView.formattedLogsText = debugView.formatLogs(data.entries)
                    if (debugView.autoScroll && logsScroll.ScrollBar.vertical) {
                        logsArea.cursorPosition = logsArea.text.length
                    }
                }
            } else if (requestId === debugView.reqTracesId && method === "debug.traces") {
                debugView.reqTracesId = ""
                if (ok && data && data.traces) {
                    debugView.traceEntries = data.traces
                }
            } else if (requestId === debugView.reqCommandsId && method === "debug.commands") {
                debugView.reqCommandsId = ""
                if (ok && data && data.commands) {
                    debugView.commandEntries = data.commands
                }
            } else if (requestId === debugView.reqExportCopyId && method === "debug.export") {
                debugView.reqExportCopyId = ""
                if (ok && data && data.snapshot_text) {
                    coreBridge.copyToClipboard(data.snapshot_text)
                    debugView.bannerText = qsTr("Copied full redacted debug snapshot to clipboard.")
                    debugView.bannerIsError = false
                } else {
                    debugView.bannerText = error || qsTr("Failed to build debug snapshot.")
                    debugView.bannerIsError = true
                }
            } else if (requestId === debugView.reqExportSaveId && method === "debug.export") {
                debugView.reqExportSaveId = ""
                if (ok && data && data.export_path) {
                    debugView.bannerText = qsTr("Exported debug snapshot to %1").arg(data.export_path)
                    debugView.bannerIsError = false
                } else {
                    debugView.bannerText = error || qsTr("Failed to export debug snapshot.")
                    debugView.bannerIsError = true
                }
            } else if (requestId === debugView.reqClearId && method === "debug.clear") {
                debugView.reqClearId = ""
                if (ok) {
                    debugView.logEntries = []
                    debugView.traceEntries = []
                    debugView.commandEntries = []
                    debugView.formattedLogsText = ""
                    debugView.bannerText = qsTr("Cleared in-memory logs, traces, and command history.")
                    debugView.bannerIsError = false
                }
            }
        }
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: debugView.embedded ? 0 : Theme.spaceLg
        spacing: Theme.spaceMd

        // Header Card: Toggle, Log File Path + Size, and Action Buttons
        Rectangle {
            Layout.fillWidth: true
            implicitHeight: hdrCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: hdrCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2

                        Label {
                            text: qsTr("Debug Console")
                            color: Theme.textPrimary
                            font.pixelSize: debugView.embedded ? Theme.fontLg : Theme.fontXl
                            font.bold: true
                        }

                        Label {
                            Layout.fillWidth: true
                            text: debugView.logFilePath.length > 0
                                ? qsTr("Log file: %1 (%2)")
                                    .arg(debugView.logFilePath)
                                    .arg(debugView.hasBridge ? coreBridge.formatBytes(debugView.logFileSizeBytes) : "0 B")
                                : qsTr("Verbose stderr output, rotated 0600 log file, resolver traces, and CoreBridge RPC telemetry.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideMiddle
                        }
                    }

                    Switch {
                        id: debugModeSwitch
                        objectName: "debugModeSwitch"
                        text: qsTr("Debug Mode")
                        checked: debugView.debugEnabled
                        Accessible.name: qsTr("Enable debug mode")
                        onToggled: {
                            if (debugView.hasBridge) {
                                coreBridge.setDebugMode(checked)
                            }
                        }
                        contentItem: Label {
                            text: debugModeSwitch.text
                            color: debugModeSwitch.checked ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: debugModeSwitch.indicator.width + debugModeSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }

                Flow {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Button {
                        objectName: "debugRefreshButton"
                        text: qsTr("Refresh")
                        Accessible.name: qsTr("Refresh debug data")
                        onClicked: debugView.refreshAll()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                    }

                    Button {
                        objectName: "debugCopySnapshotButton"
                        text: qsTr("Copy All")
                        Accessible.name: qsTr("Copy debug snapshot")
                        onClicked: debugView.copySnapshot()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                        HoverToolTip { text: qsTr("Copy a redacted debug snapshot to the clipboard") }
                    }

                    Button {
                        objectName: "debugExportSnapshotButton"
                        text: qsTr("Export Snapshot")
                        Accessible.name: qsTr("Export debug snapshot")
                        onClicked: debugView.exportSnapshotFile()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.hovered ? Theme.accentHover : Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; font.bold: true; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                        HoverToolTip { text: qsTr("Write a redacted debug snapshot to a file") }
                    }

                    Button {
                        objectName: "debugOpenLogFolderButton"
                        enabled: debugView.logDir.length > 0
                        text: qsTr("Open Log Folder")
                        Accessible.name: qsTr("Open log folder")
                        onClicked: if (debugView.hasBridge && debugView.logDir.length > 0) coreBridge.openLocalPath(debugView.logDir)
                        background: Rectangle { radius: Theme.radiusPill; color: parent.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                    }

                    Button {
                        objectName: "debugClearButton"
                        text: qsTr("Clear")
                        Accessible.name: qsTr("Clear debug buffers")
                        Accessible.description: qsTr("Discards buffered logs, traces, and RPC history; exported files are not affected")
                        onClicked: debugView.clearBuffers()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.hovered ? Theme.tintColor(Theme.statusError, 0.20) : Theme.bgSurface; border.color: Theme.statusError }
                        contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12; verticalAlignment: Text.AlignVCenter }
                        HoverToolTip { text: qsTr("Discard buffered logs, traces, and RPC history") }
                    }
                }

                Label {
                    visible: debugView.bannerText.length > 0
                    Layout.fillWidth: true
                    text: debugView.bannerText
                    color: debugView.bannerIsError ? Theme.statusError : Theme.accent
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // Tab Bar
        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Repeater {
                model: [
                    { key: "logs", label: qsTr("Live Logs (%1)").arg(debugView.logEntries.length) },
                    { key: "traces", label: qsTr("Resolver & Playback Trace (%1)").arg(debugView.traceEntries.length) },
                    { key: "commands", label: qsTr("CoreBridge RPCs (%1)").arg(debugView.commandEntries.length) }
                ]

                delegate: Button {
                    id: tabBtn
                    objectName: "debugTab_" + modelData.key
                    required property var modelData
                    readonly property bool selected: debugView.activeTab === modelData.key

                    text: modelData.label
                    implicitHeight: 32
                    Accessible.role: Accessible.PageTab
                    Accessible.name: text
                    Accessible.selected: tabBtn.selected
                    onClicked: debugView.selectTab(modelData.key)
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: tabBtn.selected ? Theme.textPrimary : (tabBtn.hovered ? Theme.bgHover : Theme.bgElevated)
                        border.color: Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: tabBtn.text
                        color: tabBtn.selected ? Theme.bgCanvas : Theme.textPrimary
                        font.pixelSize: Theme.fontXs
                        font.bold: tabBtn.selected
                        leftPadding: Theme.spaceMd
                        rightPadding: Theme.spaceMd
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }

            Item { Layout.fillWidth: true }
        }

        // =====================================================================
        // TAB 1: Live Logs
        // =====================================================================
        ColumnLayout {
            visible: debugView.activeTab === "logs"
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: Theme.spaceSm

            // Level + Component Filter Bar
            Flow {
                Layout.fillWidth: true
                spacing: Theme.spaceXs

                Repeater {
                    model: ["ALL", "DEBUG", "INFO", "WARN", "ERROR"]

                    delegate: Button {
                        id: lvlPill
                        objectName: "debugLevelFilter_" + modelData
                        required property string modelData
                        readonly property bool active: debugView.levelFilter === modelData

                        implicitHeight: 26
                        text: modelData
                        Accessible.role: Accessible.RadioButton
                        Accessible.name: qsTr("Filter level: %1").arg(modelData)
                        Accessible.selected: lvlPill.active
                        onClicked: {
                            debugView.levelFilter = modelData
                            debugView.refreshLogs()
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: lvlPill.active ? Theme.accent : Theme.bgElevated
                            border.color: lvlPill.active ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: lvlPill.text
                            color: lvlPill.active ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            leftPadding: 10
                            rightPadding: 10
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }

                Item { width: 8; height: 1 }

                Repeater {
                    model: ["All", "Resolver", "Daemon", "Metadata", "Audio", "QML/Qt"]

                    delegate: Button {
                        id: compPill
                        objectName: "debugComponentFilter_" + modelData
                        required property string modelData
                        readonly property bool active: debugView.componentFilter === modelData

                        implicitHeight: 26
                        text: modelData
                        Accessible.role: Accessible.RadioButton
                        Accessible.name: qsTr("Filter component: %1").arg(modelData)
                        Accessible.selected: compPill.active
                        onClicked: {
                            debugView.componentFilter = modelData
                            debugView.refreshLogs()
                        }
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: compPill.active ? Theme.textPrimary : Theme.bgElevated
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: compPill.text
                            color: compPill.active ? Theme.bgCanvas : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: compPill.active
                            leftPadding: 10
                            rightPadding: 10
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                TextField {
                    id: logSearchField
                    objectName: "debugLogSearchField"
                    Layout.fillWidth: true
                    Accessible.name: qsTr("Filter logs")
                    placeholderText: qsTr("Filter logs by text, addon, error, or attribute...")
                    placeholderTextColor: Theme.textMuted
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    text: debugView.searchQuery
                    onTextChanged: {
                        debugView.searchQuery = text
                        searchDebounce.restart()
                    }
                    background: Rectangle {
                        radius: Theme.radiusSm
                        color: Theme.bgElevated
                        border.color: logSearchField.activeFocus ? Theme.accent : Theme.borderSubtle
                    }
                }

                Timer {
                    id: searchDebounce
                    interval: 200
                    repeat: false
                    onTriggered: debugView.refreshLogs()
                }

                Switch {
                    id: autoScrollSwitch
                    objectName: "debugAutoScrollSwitch"
                    text: qsTr("Auto-scroll")
                    checked: debugView.autoScroll
                    Accessible.name: qsTr("Auto-scroll logs")
                    onToggled: debugView.autoScroll = checked
                    contentItem: Label {
                        text: autoScrollSwitch.text
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        leftPadding: autoScrollSwitch.indicator.width + autoScrollSwitch.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                }
            }

            Rectangle {
                Layout.fillWidth: true
                Layout.fillHeight: true
                radius: Theme.radiusMd
                color: Theme.bgCanvas
                border.color: Theme.borderSubtle
                border.width: 1
                clip: true

                ScrollView {
                    id: logsScroll
                    anchors.fill: parent
                    anchors.margins: Theme.spaceXs
                    contentWidth: availableWidth
                    clip: true

                    TextArea {
                        id: logsArea
                        objectName: "debugLogsTextArea"
                        readOnly: true
                        selectByMouse: true
                        Accessible.name: qsTr("Live logs")
                        wrapMode: TextEdit.WrapAnywhere
                        color: Theme.textPrimary
                        font.family: "monospace"
                        font.pixelSize: 11
                        text: debugView.formattedLogsText.length > 0
                            ? debugView.formattedLogsText
                            : qsTr("No log entries match the current filter. Enable Debug Mode above for verbose DEBUG output.")
                        background: Item {}
                    }
                }
            }
        }

        // =====================================================================
        // TAB 2: Resolver & Playback Trace
        // =====================================================================
        ScrollView {
            visible: debugView.activeTab === "traces"
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: parent.width
                spacing: Theme.spaceSm

                Label {
                    visible: debugView.traceEntries.length === 0
                    Layout.fillWidth: true
                    Layout.topMargin: Theme.spaceLg
                    horizontalAlignment: Text.AlignHCenter
                    text: qsTr("No resolver or playback traces captured yet. Play a track or open Sources to inspect Torznab queries, relevance filtering, and TrackMatcher scores.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontSm
                    wrapMode: Text.Wrap
                }

                Repeater {
                    model: debugView.traceEntries

                    delegate: Rectangle {
                        id: traceCard
                        required property var modelData
                        property bool expanded: true

                        Layout.fillWidth: true
                        implicitHeight: traceCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusMd
                        color: Theme.bgElevated
                        border.color: modelData.final_outcome === "error" ? Theme.statusError : Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: traceCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceXs

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Rectangle {
                                    Layout.preferredHeight: 20
                                    Layout.preferredWidth: outLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(debugView.outcomeColor(traceCard.modelData.final_outcome), 0.22)
                                    border.color: debugView.outcomeColor(traceCard.modelData.final_outcome)

                                    Label {
                                        id: outLbl
                                        anchors.centerIn: parent
                                        text: String(traceCard.modelData.trigger || "resolve").toUpperCase() + " • " + String(traceCard.modelData.final_outcome || "ok").toUpperCase()
                                        color: Theme.textPrimary
                                        font.pixelSize: 10
                                        font.bold: true
                                    }
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: (traceCard.modelData.artist || qsTr("Unknown Artist")) + " — " + (traceCard.modelData.title || qsTr("Untitled"))
                                        + (traceCard.modelData.album ? (" (" + traceCard.modelData.album + ")") : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    text: qsTr("kept %1 • discarded %2 • %3 ms")
                                        .arg(Number(traceCard.modelData.kept_candidates || 0))
                                        .arg(Number(traceCard.modelData.discarded_candidates || 0))
                                        .arg(Number(traceCard.modelData.total_duration_ms || 0))
                                    color: Theme.textSecondary
                                    font.pixelSize: 11
                                }

                                ToolButton {
                                    objectName: "debugTraceToggle"
                                    Accessible.name: traceCard.expanded
                                        ? qsTr("Collapse trace details")
                                        : qsTr("Expand trace details")
                                    onClicked: traceCard.expanded = !traceCard.expanded
                                    contentItem: Icon {
                                        name: traceCard.expanded ? "expand_more" : "chevron_right"
                                        size: Theme.iconSm
                                        color: Theme.textSecondary
                                    }
                                    background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                    HoverToolTip {
                                        text: traceCard.expanded
                                            ? qsTr("Collapse trace details")
                                            : qsTr("Expand trace details")
                                    }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: traceCard.modelData.timestamp || ""
                                color: Theme.textMuted
                                font.pixelSize: 10
                            }

                            // Full un-truncated final error (selectable)
                            TextArea {
                                objectName: "debugTraceFinalError"
                                visible: !!(traceCard.modelData.final_error && traceCard.modelData.final_error.length > 0)
                                Layout.fillWidth: true
                                readOnly: true
                                selectByMouse: true
                                Accessible.name: qsTr("Final trace error detail")
                                wrapMode: TextEdit.WrapAnywhere
                                text: traceCard.modelData.final_error || ""
                                color: Theme.statusError
                                font.family: "monospace"
                                font.pixelSize: 11
                                background: Rectangle {
                                    radius: Theme.radiusSm
                                    color: Theme.tintColor(Theme.statusError, 0.10)
                                    border.color: Theme.statusError
                                }
                            }

                            // Expandable details: QuerySteps + OpenAttempts
                            ColumnLayout {
                                visible: traceCard.expanded
                                Layout.fillWidth: true
                                spacing: Theme.spaceXs

                                // Query Steps
                                Repeater {
                                    model: traceCard.modelData.query_steps ? traceCard.modelData.query_steps : []

                                    delegate: Rectangle {
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: qStepCol.implicitHeight + 12
                                        radius: Theme.radiusSm
                                        color: Theme.bgSurface
                                        border.color: Theme.borderSubtle

                                        ColumnLayout {
                                            id: qStepCol
                                            anchors.fill: parent
                                            anchors.margins: 6
                                            spacing: 3

                                            Label {
                                                Layout.fillWidth: true
                                                text: qsTr("[%1] %2  •  HTTP %3  •  raw=%4 kept=%5 discarded=%6  •  /dl/ ok=%7 fail=%8  •  %9 ms")
                                                    .arg(modelData.addon_name || "")
                                                    .arg(modelData.query_label || "")
                                                    .arg(Number(modelData.http_status || 0))
                                                    .arg(Number(modelData.raw_items || 0))
                                                    .arg(Number(modelData.kept_items || 0))
                                                    .arg(Number(modelData.discarded_items || 0))
                                                    .arg(Number(modelData.dl_fetched || 0))
                                                    .arg(Number(modelData.dl_failed || 0))
                                                    .arg(Number(modelData.duration_ms || 0))
                                                color: Theme.textPrimary
                                                font.pixelSize: 11
                                                font.bold: true
                                                wrapMode: Text.Wrap
                                            }

                                            Label {
                                                Layout.fillWidth: true
                                                text: modelData.url || ""
                                                color: Theme.textMuted
                                                font.family: "monospace"
                                                font.pixelSize: 10
                                                wrapMode: Text.WrapAnywhere
                                            }

                                            Label {
                                                visible: !!(modelData.error && modelData.error.length > 0)
                                                Layout.fillWidth: true
                                                text: qsTr("Error: %1").arg(modelData.error || "")
                                                color: Theme.statusError
                                                font.pixelSize: 11
                                                wrapMode: Text.Wrap
                                            }

                                            Repeater {
                                                model: modelData.discard_samples ? modelData.discard_samples : []
                                                delegate: RowLayout {
                                                    required property string modelData
                                                    Layout.fillWidth: true
                                                    spacing: 2
                                                    Icon {
                                                        name: "close"
                                                        size: Theme.iconXs
                                                        color: Theme.textMuted
                                                    }
                                                    Label {
                                                        Layout.fillWidth: true
                                                        text: modelData
                                                        color: Theme.textMuted
                                                        font.pixelSize: 10
                                                        wrapMode: Text.Wrap
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }

                                // Top Candidates
                                ColumnLayout {
                                    visible: !!(traceCard.modelData.top_candidates && traceCard.modelData.top_candidates.length > 0)
                                    Layout.fillWidth: true
                                    spacing: 2

                                    Label {
                                        text: qsTr("Top Ranked Candidates:")
                                        color: Theme.textSecondary
                                        font.pixelSize: 11
                                        font.bold: true
                                    }

                                    Repeater {
                                        model: traceCard.modelData.top_candidates ? traceCard.modelData.top_candidates : []
                                        delegate: Label {
                                            required property string modelData
                                            Layout.fillWidth: true
                                            text: "  • " + modelData
                                            color: Theme.textPrimary
                                            font.family: "monospace"
                                            font.pixelSize: 10
                                            wrapMode: Text.Wrap
                                        }
                                    }
                                }

                                // Open Attempts
                                Repeater {
                                    model: traceCard.modelData.open_attempts ? traceCard.modelData.open_attempts : []

                                    delegate: Rectangle {
                                        required property var modelData
                                        Layout.fillWidth: true
                                        implicitHeight: openCol.implicitHeight + 12
                                        radius: Theme.radiusSm
                                        color: Theme.bgSurface
                                        border.color: modelData.ok ? Theme.accent : Theme.statusError

                                        ColumnLayout {
                                            id: openCol
                                            anchors.fill: parent
                                            anchors.margins: 6
                                            spacing: 3

                                            Label {
                                                Layout.fillWidth: true
                                                text: qsTr("Attempt #%1: %2 [%3]  •  rel=%4/%5 (%6)  •  inspect=%7 files (%8 ms)  •  open=%9 ms  •  %10")
                                                    .arg(Number(modelData.attempt || 1))
                                                    .arg(modelData.release_title || "")
                                                    .arg(modelData.addon_name || modelData.tier || "")
                                                    .arg(Number(modelData.relevance_tier || 0))
                                                    .arg(Number(modelData.relevance_score || 0))
                                                    .arg(modelData.relevance_reason || "")
                                                    .arg(Number(modelData.inspect_files || 0))
                                                    .arg(Number(modelData.inspect_ms || 0))
                                                    .arg(Number(modelData.open_ms || 0))
                                                    .arg(modelData.ok ? "OK" : "FAILED")
                                                color: modelData.ok ? Theme.accent : Theme.statusError
                                                font.pixelSize: 11
                                                font.bold: true
                                                wrapMode: Text.Wrap
                                            }

                                            Label {
                                                visible: !!(modelData.selected_file && modelData.selected_file.length > 0)
                                                Layout.fillWidth: true
                                                text: qsTr("Selected File: %1").arg(modelData.selected_file || "")
                                                color: Theme.textPrimary
                                                font.family: "monospace"
                                                font.pixelSize: 10
                                                wrapMode: Text.WrapAnywhere
                                            }

                                            Repeater {
                                                model: modelData.top_matches ? modelData.top_matches : []
                                                delegate: Label {
                                                    required property var modelData
                                                    Layout.fillWidth: true
                                                    text: qsTr("  TrackMatcher #%1 score=%2 [%3] %4")
                                                        .arg(Number(modelData.file_index || 0))
                                                        .arg(Number(modelData.score || 0).toFixed(1))
                                                        .arg(modelData.format || "")
                                                        .arg(modelData.path || "")
                                                    color: Theme.textSecondary
                                                    font.family: "monospace"
                                                    font.pixelSize: 10
                                                    wrapMode: Text.WrapAnywhere
                                                }
                                            }

                                            Label {
                                                visible: !!(modelData.error && modelData.error.length > 0)
                                                Layout.fillWidth: true
                                                text: modelData.error || ""
                                                color: Theme.statusError
                                                font.family: "monospace"
                                                font.pixelSize: 10
                                                wrapMode: Text.WrapAnywhere
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // =====================================================================
        // TAB 3: CoreBridge RPCs
        // =====================================================================
        ScrollView {
            visible: debugView.activeTab === "commands"
            Layout.fillWidth: true
            Layout.fillHeight: true
            contentWidth: availableWidth
            clip: true

            ColumnLayout {
                width: parent.width
                spacing: 4

                Label {
                    visible: debugView.commandEntries.length === 0
                    Layout.fillWidth: true
                    Layout.topMargin: Theme.spaceLg
                    horizontalAlignment: Text.AlignHCenter
                    text: qsTr("No CoreBridge RPC commands recorded yet.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontSm
                }

                Repeater {
                    model: debugView.commandEntries

                    delegate: Rectangle {
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: cmdCol.implicitHeight + 12
                        radius: Theme.radiusSm
                        color: Theme.bgElevated
                        border.color: modelData.ok ? Theme.borderSubtle : Theme.statusError

                        ColumnLayout {
                            id: cmdCol
                            anchors.fill: parent
                            anchors.margins: 6
                            spacing: 2

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Rectangle {
                                    Layout.preferredHeight: 18
                                    Layout.preferredWidth: 36
                                    radius: Theme.radiusPill
                                    color: modelData.ok ? Theme.tintColor(Theme.accent, 0.22) : Theme.tintColor(Theme.statusError, 0.22)
                                    border.color: modelData.ok ? Theme.accent : Theme.statusError

                                    Label {
                                        anchors.centerIn: parent
                                        text: modelData.ok ? "OK" : "ERR"
                                        color: modelData.ok ? Theme.accent : Theme.statusError
                                        font.pixelSize: 9
                                        font.bold: true
                                    }
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: modelData.command || ""
                                    color: Theme.textPrimary
                                    font.family: "monospace"
                                    font.pixelSize: 11
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    text: qsTr("%1 ms").arg(Number(modelData.duration_ms || 0))
                                    color: Theme.textSecondary
                                    font.family: "monospace"
                                    font.pixelSize: 10
                                }

                                Label {
                                    text: modelData.timestamp || ""
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                }
                            }

                            Label {
                                visible: !!(modelData.request_summary && modelData.request_summary.length > 0)
                                Layout.fillWidth: true
                                text: "req: " + (modelData.request_summary || "")
                                color: Theme.textMuted
                                font.family: "monospace"
                                font.pixelSize: 10
                                elide: Text.ElideRight
                            }

                            Label {
                                visible: !!(modelData.error && modelData.error.length > 0)
                                Layout.fillWidth: true
                                text: "err: " + (modelData.error || "")
                                color: Theme.statusError
                                font.family: "monospace"
                                font.pixelSize: 10
                                wrapMode: Text.WrapAnywhere
                            }
                        }
                    }
                }
            }
        }
    }
}
