import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

// Managed trackers settings card (UI Milestone 14, plan §5.6 / §6).
//
// Presentation only. It renders the `trackers.list` and `trackers.usage`
// projections, sends raw user input to the Go commands, and never normalizes,
// classifies, dedupes or persists tracker records itself. "Enable All" and the
// scan summary are exactly what the Go app reports; private/local rows are
// never enabled, copied or injected by this component.
Rectangle {
    id: trackerSection

    // ---- projections from trackers.list / trackers.usage -------------------
    property var rows: []
    property var counts: ({})
    property bool useManagedTrackers: true
    property bool autoEnableDiscovered: false
    property string inspectLearning: "unknown"
    property string injectionMode: "unknown"
    property string injectionReason: ""
    property int enabledLimit: 32

    // ---- local presentation state -----------------------------------------
    property bool listBusy: false
    property bool usageBusy: false
    property bool mutationBusy: false
    property bool loaded: false
    property bool offlineMode: false
    property string addText: ""
    property string addError: ""
    property bool includePrivate: false
    property bool importOpen: false
    property bool _escapeBlocked: false

    onImportOpenChanged: {
        if (importOpen) {
            if (!_escapeBlocked) {
                _escapeBlocked = true
                FocusContext.pushEscapeBlocker()
            }
            if (typeof importField !== "undefined" && importField) {
                importField.forceActiveFocus()
            }
        } else {
            if (_escapeBlocked) {
                _escapeBlocked = false
                FocusContext.popEscapeBlocker()
            }
        }
    }

    Component.onDestruction: {
        if (_escapeBlocked) {
            _escapeBlocked = false
            FocusContext.popEscapeBlocker()
        }
    }
    property string importDraft: ""
    property string importSummary: ""
    property var scanSummary: ({})
    property bool reloadDirty: false
    property string pendingListReqId: ""
    property string pendingUsageReqId: ""
    property string pendingMutationReqId: ""
    property string pendingMutationKind: ""
    property string pendingCopyReqId: ""
    property string pendingPrefsReqId: ""
    property bool prefsDirty: false

    // qmllint disable unqualified
    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool coreOnline: hasBridge && !!coreBridge.coreConnected
    readonly property bool busy: listBusy || usageBusy || mutationBusy
    readonly property bool gated: injectionMode === "gated"
    readonly property int totalCount: counts && counts.total !== undefined ? Number(counts.total) : 0
    readonly property int enabledCount: counts && counts.enabled !== undefined ? Number(counts.enabled) : 0
    readonly property int privateCount: counts && counts.private !== undefined ? Number(counts.private) : 0
    readonly property int localCount: counts && counts.local !== undefined ? Number(counts.local) : 0
    readonly property int discoveredCount: counts && counts.discovered !== undefined ? Number(counts.discovered) : 0
    readonly property int discoveredOpenDisabled: counts && counts.discovered_open_disabled !== undefined
        ? Number(counts.discovered_open_disabled) : 0
    readonly property int maxEnabled: counts && counts.max_enabled !== undefined ? Number(counts.max_enabled) : enabledLimit
    readonly property int maxRecords: counts && counts.max_records !== undefined ? Number(counts.max_records) : 256
    readonly property int foundCount: scanSummary && scanSummary.found !== undefined ? Number(scanSummary.found) : 0
    readonly property var daemonCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool externalStreamsProbed: !!daemonCaps.probed
    readonly property bool externalStreamsSupported: !!(daemonCaps.external_streams && daemonCaps.external_streams.supported)
    readonly property string externalStreamsMessage: {
        if (!hasBridge) return ""
        var messages = coreBridge.daemonCapabilityMessages
        return messages && messages.external_streams ? String(messages.external_streams) : ""
    }
    // qmllint enable unqualified

    readonly property string countsText: qsTr("%1 enabled • %2 learned • %3 private • %4 local • limit %5")
        .arg(enabledCount).arg(discoveredCount).arg(privateCount).arg(localCount).arg(maxEnabled)
    readonly property string emptyText: (privateCount > 0 && !includePrivate)
        ? qsTr("No open trackers. %1 private trackers are kept out of sharing.").arg(privateCount)
        : qsTr("No trackers yet. Add one above, or play an external magnet/.torrent source to learn trackers automatically.")
    readonly property string scanSummaryText: {
        if (scanSummary && scanSummary.found !== undefined) {
            var found = Number(scanSummary.found)
            if (found === 0) {
                return qsTr("No unreviewed open trackers found. %1 already enabled.")
                    .arg(Number(scanSummary.already_enabled !== undefined ? scanSummary.already_enabled : 0))
            }
            return qsTr("Found %1 public open trackers (%2 new). %3 already enabled • %4 private • %5 local.")
                .arg(found)
                .arg(Number(scanSummary.new !== undefined ? scanSummary.new : 0))
                .arg(Number(scanSummary.already_enabled !== undefined ? scanSummary.already_enabled : 0))
                .arg(Number(scanSummary.private !== undefined ? scanSummary.private : 0))
                .arg(Number(scanSummary.local !== undefined ? scanSummary.local : 0))
        }
        if (discoveredOpenDisabled > 0) {
            return qsTr("Review %1 learned trackers.").arg(discoveredOpenDisabled)
        }
        return ""
    }
    readonly property string gatedNoteText: qsTr("Managed tracker injection is paused until peerpolisd can guarantee group isolation.")
    readonly property string compatNoteText: qsTr("This peerpolisd version does not report trackers from torrent inspection. Trackers from magnets and .torrent files are still learned. Managed injection is subject to the G6 group-safety gate.")
    readonly property string offlineNoteText: qsTr("Managed trackers are not applied while offline mode is active.")
    readonly property string disconnectedText: qsTr("Start the music core to manage trackers.")

    objectName: "trackerSettingsSection"
    Layout.fillWidth: true
    implicitHeight: cardColumn.implicitHeight + Theme.spaceLg * 2
    radius: Theme.radiusMd
    color: Theme.bgElevated
    border.color: Theme.borderSubtle
    border.width: 1

    function callCommand(method, params) {
        if (!hasBridge) return ""
        return coreBridge.callAsyncParams(method, params ? params : ({}))
    }

    // Loads the list/usage pair. While a pair is in flight the request is
    // coalesced into one reload so the guaranteed Component.onCompleted path
    // and SettingsView.loadAll() cannot duplicate work.
    function load() {
        if (!hasBridge || !coreBridge.coreConnected) {
            loaded = false
            return
        }
        if (pendingListReqId.length > 0 || pendingUsageReqId.length > 0) {
            reloadDirty = true
            return
        }
        reloadDirty = false
        listBusy = true
        usageBusy = true
        pendingListReqId = callCommand("trackers.list", { "include_private": includePrivate })
        pendingUsageReqId = callCommand("trackers.usage", {})
        if (pendingListReqId.length === 0) listBusy = false
        if (pendingUsageReqId.length === 0) usageBusy = false
        if (pendingListReqId.length === 0 && pendingUsageReqId.length === 0) finishSync()
    }

    function finishSync() {
        if (pendingListReqId.length > 0 || pendingUsageReqId.length > 0) return
        listBusy = false
        usageBusy = false
        if (reloadDirty) {
            reloadDirty = false
            load()
        }
    }

    function applySettings(settings) {
        if (!settings) return
        var values = settings.trackers ? settings.trackers : settings
        if (values.use_managed_trackers !== undefined) useManagedTrackers = !!values.use_managed_trackers
        if (values.auto_enable_discovered !== undefined) autoEnableDiscovered = !!values.auto_enable_discovered
    }

    function applyList(data) {
        var payload = data ? data : ({})
        rows = payload.trackers !== undefined && payload.trackers !== null ? payload.trackers : []
        counts = payload.counts ? payload.counts : ({})
        applySettings(payload.settings)
        loaded = true
    }

    function applyUsage(data) {
        var payload = data ? data : ({})
        inspectLearning = payload.inspect_learning ? String(payload.inspect_learning) : "unknown"
        injectionMode = payload.injection_mode ? String(payload.injection_mode) : "unknown"
        injectionReason = payload.injection_reason ? String(payload.injection_reason) : ""
        if (payload.enabled_limit !== undefined) enabledLimit = Number(payload.enabled_limit)
        if (payload.use_managed_trackers !== undefined) useManagedTrackers = !!payload.use_managed_trackers
        if (payload.auto_enable_discovered !== undefined) autoEnableDiscovered = !!payload.auto_enable_discovered
    }

    function savePreferences() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (pendingPrefsReqId.length > 0) {
            prefsDirty = true
            return
        }
        pendingPrefsReqId = callCommand("settings.update", {
            "trackers": {
                "use_managed_trackers": useManagedTrackers,
                "auto_enable_discovered": autoEnableDiscovered
            }
        })
        if (pendingPrefsReqId.length === 0) return
    }

    function startMutation(kind, method, params) {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (mutationBusy) return
        mutationBusy = true
        pendingMutationKind = kind
        pendingMutationReqId = callCommand(method, params)
        if (pendingMutationReqId.length === 0) {
            mutationBusy = false
            pendingMutationKind = ""
        }
    }

    function addTracker() {
        if (!hasBridge || !coreBridge.coreConnected || mutationBusy) return
        var url = addText.trim()
        if (url.length === 0) {
            addError = qsTr("Enter a tracker URL beginning with http://, https://, or udp://.")
            return
        }
        addError = ""
        startMutation("add", "trackers.add", { "url": url, "enabled": true })
    }

    function removeTracker(id) {
        if (typeof id === "undefined" || id === null || String(id).length === 0) return
        startMutation("remove", "trackers.remove", { "id": String(id) })
    }

    function toggleTracker(id, enabled) {
        if (typeof id === "undefined" || id === null || String(id).length === 0) return
        startMutation("toggle", "trackers.toggle", { "id": String(id), "enabled": !!enabled })
    }

    function scan() {
        startMutation("scan", "trackers.scan", {})
    }

    function enableAll() {
        if (foundCount <= 0) return
        startMutation("enable_all", "trackers.enableAll", { "scope": "discovered_open" })
    }

    function importText() {
        if (!hasBridge || !coreBridge.coreConnected || mutationBusy) return
        var text = importDraft.trim()
        if (text.length === 0) {
            importSummary = qsTr("Paste at least one tracker URL or a magnet link.")
            return
        }
        importSummary = ""
        startMutation("import", "trackers.import", { "text": text, "enabled": true })
    }

    function copyTracker(id) {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (typeof id === "undefined" || id === null || String(id).length === 0) return
        if (pendingCopyReqId.length > 0) return
        pendingCopyReqId = callCommand("clipboard.tracker", { "id": String(id) })
    }

    function setPrivateFilter(show) {
        var next = !!show
        if (includePrivate === next) return
        includePrivate = next
        load()
    }

    function importSummaryText(data) {
        var payload = data ? data : ({})
        return qsTr("Imported %1 trackers. %2 duplicates skipped, %3 private skipped, %4 local skipped, %5 invalid.")
            .arg(Number(payload.imported !== undefined ? payload.imported : 0))
            .arg(Number(payload.duplicates !== undefined ? payload.duplicates : 0))
            .arg(Number(payload.private_skipped !== undefined ? payload.private_skipped : 0))
            .arg(Number(payload.local_skipped !== undefined ? payload.local_skipped : 0))
            .arg(Number(payload.invalid_skipped !== undefined ? payload.invalid_skipped : 0))
    }

    function applyMutationCounts(data) {
        if (data && data.counts && data.counts.total !== undefined) counts = data.counts
    }

    function handleMutation(ok, data, error) {
        var kind = pendingMutationKind
        pendingMutationKind = ""
        mutationBusy = false
        var payload = data ? data : ({})
        if (!ok) {
            var message = error && String(error).length > 0 ? String(error) : qsTr("The tracker list could not be updated.")
            if (kind === "add") {
                addError = message
            } else if (kind === "import") {
                importSummary = message
            } else if (kind === "toggle") {
                ToastService.show(qsTr("The tracker could not be updated."), "error")
            } else {
                ToastService.show(message, "error")
            }
            load()
            return
        }
        applyMutationCounts(payload)
        if (kind === "add") {
            addText = ""
            addError = ""
            if (!!payload.cap_reached) {
                ToastService.show(qsTr("Tracker added, but the 32-tracker enable limit is reached. Disable one to turn it on."), "warning")
            } else if (payload.created === false) {
                ToastService.show(qsTr("That tracker is already in the list."), "info")
            } else {
                ToastService.show(qsTr("Tracker added."), "success")
            }
        } else if (kind === "remove") {
            ToastService.show(qsTr("Tracker removed."), "success")
        } else if (kind === "scan") {
            scanSummary = payload
            if (Number(payload.found !== undefined ? payload.found : 0) === 0) {
                ToastService.show(qsTr("No new trackers found."), "info")
            }
        } else if (kind === "enable_all") {
            var enabled = Number(payload.enabled !== undefined ? payload.enabled : 0)
            if (!!payload.cap_reached) {
                ToastService.show(qsTr("Enabled %1 trackers. The 32-tracker limit was reached.").arg(enabled), "warning")
            } else {
                ToastService.show(qsTr("Enabled %1 trackers.").arg(enabled), "success")
            }
        } else if (kind === "import") {
            importSummary = importSummaryText(payload)
            var imported = Number(payload.imported !== undefined ? payload.imported : 0)
            if (imported === 0 && Number(payload.duplicates !== undefined ? payload.duplicates : 0) === 0) {
                ToastService.show(qsTr("No valid trackers were found."), "info")
            } else {
                ToastService.show(qsTr("Imported %1 trackers.").arg(imported), "success")
            }
        }
        load()
    }

    function handleCopy(ok, data, error) {
        if (!ok || !data || data.text === undefined) {
            var message = error && String(error).length > 0 ? String(error) : qsTr("Could not copy the tracker URL.")
            ToastService.show(message, "error")
            return
        }
        if (hasBridge && coreBridge.copyToClipboard(String(data.text))) {
            ToastService.show(qsTr("Copied tracker URL."), "success")
        } else {
            ToastService.show(qsTr("Could not access the clipboard."), "error")
        }
    }

    Component.onCompleted: {
        if (trackerSection.coreOnline) trackerSection.load()
    }

    Connections {
        target: trackerSection.hasBridge ? coreBridge : null

        function onCoreConnectedChanged() {
            if (trackerSection.coreOnline) {
                trackerSection.load()
            } else {
                trackerSection.loaded = false
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === trackerSection.pendingListReqId && method === "trackers.list") {
                trackerSection.pendingListReqId = ""
                if (ok) trackerSection.applyList(data)
                trackerSection.finishSync()
            } else if (requestId === trackerSection.pendingUsageReqId && method === "trackers.usage") {
                trackerSection.pendingUsageReqId = ""
                if (ok) trackerSection.applyUsage(data)
                trackerSection.finishSync()
            } else if (requestId.length > 0 && requestId === trackerSection.pendingMutationReqId) {
                trackerSection.pendingMutationReqId = ""
                trackerSection.handleMutation(ok, data, error)
            } else if (requestId.length > 0 && requestId === trackerSection.pendingCopyReqId) {
                trackerSection.pendingCopyReqId = ""
                trackerSection.handleCopy(ok, data, error)
            } else if (requestId.length > 0 && requestId === trackerSection.pendingPrefsReqId && method === "settings.update") {
                trackerSection.pendingPrefsReqId = ""
                if (ok) {
                    trackerSection.applySettings(data)
                } else {
                    ToastService.show(qsTr("The tracker settings could not be saved."), "error")
                    trackerSection.load()
                }
                if (trackerSection.prefsDirty) {
                    trackerSection.prefsDirty = false
                    trackerSection.savePreferences()
                }
            }
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType !== "trackers.updated") return
            if (trackerSection.visible) {
                trackerSection.load()
            } else {
                trackerSection.reloadDirty = true
            }
        }
    }

    ColumnLayout {
        id: cardColumn
        anchors.fill: parent
        anchors.margins: Theme.spaceLg
        spacing: Theme.spaceMd

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            ColumnLayout {
                Layout.fillWidth: true
                spacing: 2

                Label {
                    objectName: "trackerSettingsTitle"
                    Layout.fillWidth: true
                    text: qsTr("Trackers")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    objectName: "trackerSettingsDescription"
                    Layout.fillWidth: true
                    text: qsTr("Manage trackers used for external public streams. Only public trackers can be enabled.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            BusyIndicator {
                objectName: "trackerBusyIndicator"
                visible: trackerSection.busy
                running: trackerSection.busy
                implicitWidth: 22
                implicitHeight: 22
            }
        }

        CapabilityNotice {
            objectName: "trackerCapabilityNotice"
            Layout.fillWidth: true
            probed: trackerSection.externalStreamsProbed
            supported: trackerSection.externalStreamsSupported
            message: trackerSection.externalStreamsMessage
        }

        Label {
            objectName: "trackerInspectCompatNote"
            visible: trackerSection.inspectLearning === "unsupported"
            Layout.fillWidth: true
            text: trackerSection.compatNoteText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "trackerDisconnectedNote"
            visible: !trackerSection.coreOnline
            Layout.fillWidth: true
            text: trackerSection.disconnectedText
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "trackerOfflineNote"
            visible: trackerSection.offlineMode
            Layout.fillWidth: true
            text: trackerSection.offlineNoteText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        CheckBox {
            id: useManagedToggle
            objectName: "trackerUseManagedToggle"
            property string helpKey: "trackers.use_managed_trackers"
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            Layout.fillWidth: true
            text: qsTr("Use managed trackers for external public streams")
            checked: trackerSection.useManagedTrackers
            enabled: trackerSection.coreOnline && !trackerSection.gated
            onToggled: {
                trackerSection.useManagedTrackers = checked
                trackerSection.savePreferences()
            }
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "trackers.use_managed_trackers"
        }

        Label {
            objectName: "trackerInjectionGatedNote"
            visible: trackerSection.gated
            Layout.fillWidth: true
            text: trackerSection.gatedNoteText
            color: Theme.statusWarning
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        CheckBox {
            id: autoEnableToggle
            objectName: "trackerAutoEnableToggle"
            property string helpKey: "trackers.auto_enable_discovered"
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            Layout.fillWidth: true
            text: qsTr("Automatically enable newly discovered open trackers")
            checked: trackerSection.autoEnableDiscovered
            enabled: trackerSection.coreOnline
            onToggled: {
                trackerSection.autoEnableDiscovered = checked
                trackerSection.savePreferences()
            }
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "trackers.auto_enable_discovered"
        }

        Label {
            objectName: "trackerCountsLabel"
            Layout.fillWidth: true
            text: trackerSection.countsText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            TextField {
                id: addField
                objectName: "trackerAddField"
                property string helpKey: "trackers.add_url"
                Accessible.name: qsTr("Tracker announce URL")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                Layout.fillWidth: true
                enabled: trackerSection.coreOnline && !trackerSection.busy
                placeholderText: qsTr("https://tracker.example/announce")
                text: trackerSection.addText
                selectByMouse: true
                onTextChanged: if (text !== trackerSection.addText) trackerSection.addText = text
                onAccepted: trackerSection.addTracker()
            }

            Button {
                id: addButton
                objectName: "trackerAddButton"
                property string helpKey: "trackers.add_url"
                Accessible.name: qsTr("Add tracker")
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: trackerSection.coreOnline && !trackerSection.busy
                implicitHeight: 30
                text: qsTr("Add")
                onClicked: trackerSection.addTracker()
                background: Rectangle {
                    radius: Theme.radiusSm
                    color: addButton.hovered ? Theme.accentHover : Theme.accent
                }
                contentItem: Label {
                    text: addButton.text
                    color: Theme.bgCanvas
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                }
            }
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "trackers.add_url"
        }

        Label {
            objectName: "trackerAddError"
            visible: trackerSection.addError.length > 0
            Layout.fillWidth: true
            text: trackerSection.addError
            color: Theme.statusError
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                id: scanButton
                objectName: "trackerScanButton"
                property string helpKey: "action.find_trackers"
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: trackerSection.coreOnline && !trackerSection.busy
                implicitHeight: 30
                text: qsTr("Find Trackers Automatically")
                onClicked: trackerSection.scan()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: scanButton.hovered ? Theme.bgHover : Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1
                }
                contentItem: Label {
                    text: scanButton.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                }
            }

            Item { Layout.fillWidth: true }

            Button {
                id: enableAllButton
                objectName: "trackerEnableAllButton"
                property string helpKey: "action.enable_all_trackers"
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                visible: trackerSection.foundCount > 0
                enabled: trackerSection.coreOnline && !trackerSection.busy
                implicitHeight: 30
                text: qsTr("Enable All Open Trackers")
                onClicked: trackerSection.enableAll()
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: enableAllButton.hovered ? Theme.accentHover : Theme.accent
                }
                contentItem: Label {
                    text: enableAllButton.text
                    color: Theme.bgCanvas
                    font.pixelSize: Theme.fontXs
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                }
            }
        }

        Label {
            objectName: "trackerScanSummary"
            visible: trackerSection.scanSummaryText.length > 0
            Layout.fillWidth: true
            text: trackerSection.scanSummaryText
            color: Theme.textSecondary
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        Label {
            objectName: "trackerEnableAllNote"
            visible: trackerSection.foundCount > 0
            Layout.fillWidth: true
            text: qsTr("Enables learned public open trackers up to the 32-tracker limit. Local-network rows are skipped. Only enable trackers you trust.")
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "action.find_trackers"
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "action.enable_all_trackers"
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: Theme.spaceSm

            Button {
                id: importToggleButton
                objectName: "trackerImportButton"
                property string helpKey: "action.import_trackers"
                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                enabled: trackerSection.coreOnline && !trackerSection.busy
                implicitHeight: 30
                text: qsTr("Import Trackers…")
                onClicked: trackerSection.importOpen = !trackerSection.importOpen
                background: Rectangle {
                    radius: Theme.radiusPill
                    color: importToggleButton.hovered ? Theme.bgHover : Theme.bgSurface
                    border.color: Theme.borderSubtle
                    border.width: 1
                }
                contentItem: Label {
                    text: importToggleButton.text
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontXs
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                    leftPadding: Theme.spaceMd
                    rightPadding: Theme.spaceMd
                }
            }

            Item { Layout.fillWidth: true }
        }

        Rectangle {
            id: importPanel
            objectName: "trackerImportPanel"
            visible: trackerSection.importOpen
            Layout.fillWidth: true
            implicitHeight: importColumn.implicitHeight + Theme.spaceSm * 2
            radius: Theme.radiusSm
            color: Theme.bgSurface
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: importColumn
                anchors.fill: parent
                anchors.margins: Theme.spaceSm
                spacing: Theme.spaceXs

                TextArea {
                    id: importField
                    objectName: "trackerImportField"
                    property string helpKey: "action.import_trackers"
                    Accessible.name: qsTr("Tracker URLs to import")
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    Layout.fillWidth: true
                    Layout.preferredHeight: 66
                    enabled: trackerSection.coreOnline && !trackerSection.busy
                    placeholderText: qsTr("Paste tracker URLs or a magnet link, one per line")
                    text: trackerSection.importDraft
                    selectByMouse: true
                    wrapMode: TextArea.Wrap
                    onTextChanged: if (text !== trackerSection.importDraft) trackerSection.importDraft = text
                    Keys.onEscapePressed: trackerSection.importOpen = false
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: importSubmitButton
                        objectName: "trackerImportSubmit"
                        property string helpKey: "action.import_trackers"
                        Accessible.name: qsTr("Import pasted trackers")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        enabled: trackerSection.coreOnline && !trackerSection.busy
                        implicitHeight: 28
                        text: qsTr("Import")
                        onClicked: trackerSection.importText()
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: importSubmitButton.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: importSubmitButton.text
                            color: Theme.bgCanvas
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: importCloseButton
                        objectName: "trackerImportClose"
                        property string helpKey: "action.import_trackers"
                        Accessible.name: qsTr("Close tracker import panel")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        implicitHeight: 28
                        text: qsTr("Close")
                        onClicked: trackerSection.importOpen = false
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: importCloseButton.hovered ? Theme.bgHover : Theme.bgElevated
                            border.color: Theme.borderSubtle
                            border.width: 1
                        }
                        contentItem: Label {
                            text: importCloseButton.text
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Item { Layout.fillWidth: true }
                }

                Label {
                    objectName: "trackerImportSummary"
                    visible: trackerSection.importSummary.length > 0
                    Layout.fillWidth: true
                    text: trackerSection.importSummary
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.import_trackers"
                }
            }
        }

        CheckBox {
            id: privateFilter
            objectName: "trackerPrivateFilter"
            property string helpKey: "trackers.private"
            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
            visible: trackerSection.privateCount > 0 || trackerSection.includePrivate
            Layout.fillWidth: true
            text: qsTr("Show private trackers (%1)").arg(trackerSection.privateCount)
            checked: trackerSection.includePrivate
            enabled: trackerSection.coreOnline && !trackerSection.busy
            onToggled: trackerSection.setPrivateFilter(checked)
        }

        ListView {
            id: trackerList
            objectName: "trackerList"
            Accessible.role: Accessible.List
            Accessible.name: qsTr("Managed trackers")
            visible: trackerSection.rows.length > 0
            Layout.fillWidth: true
            Layout.preferredHeight: Math.min(trackerList.contentHeight, 360)
            clip: true
            spacing: Theme.spaceXs
            boundsBehavior: Flickable.StopAtBounds
            model: trackerSection.rows

            delegate: TrackerRow {
                required property var modelData
                record: modelData
                busy: trackerSection.busy
                onToggleRequested: function(trackerId, enabledState) {
                    trackerSection.toggleTracker(trackerId, enabledState)
                }
                onRemoveRequested: function(trackerId) {
                    trackerSection.removeTracker(trackerId)
                }
                onCopyRequested: function(trackerId) {
                    trackerSection.copyTracker(trackerId)
                }
            }
        }

        Label {
            objectName: "trackerEmptyLabel"
            visible: trackerSection.coreOnline && trackerSection.rows.length === 0 && !trackerSection.listBusy
            Layout.fillWidth: true
            text: trackerSection.emptyText
            color: Theme.textMuted
            font.pixelSize: Theme.fontXs
            wrapMode: Text.Wrap
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "trackers.private"
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "trackers.local"
        }

        HelpText {
            Layout.fillWidth: true
            helpKey: "action.injection_gated"
        }
    }
}
