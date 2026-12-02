import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: settingsView

    property string pendingSettingsReqId: ""
    property string pendingSaveReqId: ""
    property string pendingStatsReqId: ""
    property string pendingClearReqId: ""
    property string statusMessage: ""
    property bool statusIsError: false
    property bool reconnectAfterSave: false

    // Bound metadata provider fields
    property bool musicbrainzEnabled: true
    property bool coverArtArchiveEnabled: true
    property bool listenbrainzEnabled: true
    property bool lrclibEnabled: true
    property bool theAudioDBEnabled: false
    property string theAudioDBApiKey: ""
    property bool fanartTVEnabled: false
    property string fanartTVApiKey: ""
    property bool lastFMEnabled: false
    property string lastFMApiKey: ""
    property bool deezerEnabled: false

    // Bound daemon & playback settings
    property string daemonGrpcAddr: ""
    property string streamBaseUrlOverride: ""
    property string qualityProfile: "lossless"
    property bool preferPeerPolisGroups: true
    property string externalFallbackMode: "auto"
    property string selectedAudioDeviceId: ""
    property string audioBackendPref: "auto"
    property bool gaplessEnabled: true
    property double crossfadeSec: 0.0
    property string replayGainMode: "track"
    property double replayGainPreampDb: 0.0
    property bool replayGainPreventClipping: true

    signal openAddons()
    signal openKeyboardShortcuts()
    signal openEqualizer()

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null
    readonly property bool narrowLayout: width < 600

    // Cache stats
    property int metadataEntries: 0
    property int expiredEntries: 0
    property double metadataDbBytes: 0
    property int artworkFiles: 0
    property double artworkBytes: 0
    property double totalCacheBytes: 0

    contentWidth: availableWidth
    clip: true

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        pendingSettingsReqId = coreBridge.callAsyncParams("settings.get", {})
        pendingStatsReqId = coreBridge.callAsyncParams("cache.stats", {})
        coreBridge.fetchDaemonStatus()
    }

    function saveSettings() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        statusMessage = qsTr("Saving settings...")
        statusIsError = false
        pendingSaveReqId = coreBridge.callAsyncParams("settings.update", {
            metadata: {
                musicbrainz_enabled: musicbrainzEnabled,
                coverartarchive_enabled: coverArtArchiveEnabled,
                listenbrainz_enabled: listenbrainzEnabled,
                lrclib_enabled: lrclibEnabled,
                theaudiodb_enabled: theAudioDBEnabled,
                theaudiodb_api_key: theAudioDBApiKey,
                fanarttv_enabled: fanartTVEnabled,
                fanarttv_api_key: fanartTVApiKey,
                lastfm_enabled: lastFMEnabled,
                lastfm_api_key: lastFMApiKey,
                deezer_enabled: deezerEnabled
            },
            daemon: {
                grpc_addr: daemonGrpcAddr,
                stream_base_url_override: streamBaseUrlOverride
            },
            playback: {
                quality_profile: qualityProfile,
                prefer_peerpolis_groups: preferPeerPolisGroups,
                external_fallback_mode: externalFallbackMode,
                audio_output_device_id: selectedAudioDeviceId,
                audio_backend: audioBackendPref,
                gapless_enabled: gaplessEnabled,
                crossfade_sec: crossfadeSec,
                replaygain_mode: replayGainMode,
                replaygain_preamp_db: replayGainPreampDb,
                replaygain_prevent_clipping: replayGainPreventClipping
            }
        })
    }

    function saveAndReconnectDaemon() {
        reconnectAfterSave = true
        saveSettings()
    }

    function triggerDaemonReconnect() {
        if (hasBridge && coreBridge.coreConnected) {
            coreBridge.callAsyncParams("daemon.reconnect", {
                grpc_addr: daemonGrpcAddr.trim(),
                stream_base_url_override: streamBaseUrlOverride.trim()
            })
        }
    }

    function clearCache(targetMode) {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        statusMessage = qsTr("Clearing cache...")
        statusIsError = false
        pendingClearReqId = coreBridge.callAsyncParams("cache.clear", { target: targetMode })
    }

    function applySettingsData(data) {
        if (!data) return
        if (data.metadata) {
            var m = data.metadata
            musicbrainzEnabled = m.musicbrainz_enabled !== undefined ? m.musicbrainz_enabled : true
            coverArtArchiveEnabled = m.coverartarchive_enabled !== undefined ? m.coverartarchive_enabled : true
            listenbrainzEnabled = m.listenbrainz_enabled !== undefined ? m.listenbrainz_enabled : true
            lrclibEnabled = m.lrclib_enabled !== undefined ? m.lrclib_enabled : true
            theAudioDBEnabled = !!m.theaudiodb_enabled
            theAudioDBApiKey = m.theaudiodb_api_key ? m.theaudiodb_api_key : ""
            fanartTVEnabled = !!m.fanarttv_enabled
            fanartTVApiKey = m.fanarttv_api_key ? m.fanarttv_api_key : ""
            lastFMEnabled = !!m.lastfm_enabled
            lastFMApiKey = m.lastfm_api_key ? m.lastfm_api_key : ""
            deezerEnabled = !!m.deezer_enabled
        }
        if (data.daemon) {
            daemonGrpcAddr = data.daemon.grpc_addr ? data.daemon.grpc_addr : ""
            streamBaseUrlOverride = data.daemon.stream_base_url_override ? data.daemon.stream_base_url_override : ""
        }
        if (data.playback) {
            qualityProfile = data.playback.quality_profile ? data.playback.quality_profile : "lossless"
            preferPeerPolisGroups = data.playback.prefer_peerpolis_groups !== undefined ? !!data.playback.prefer_peerpolis_groups : true
            externalFallbackMode = data.playback.external_fallback_mode === "ask" ? "ask" : "auto"
            selectedAudioDeviceId = data.playback.audio_output_device_id ? data.playback.audio_output_device_id : ""
            audioBackendPref = data.playback.audio_backend ? data.playback.audio_backend : "auto"
            gaplessEnabled = data.playback.gapless_enabled !== undefined ? !!data.playback.gapless_enabled : true
            crossfadeSec = data.playback.crossfade_sec !== undefined ? Number(data.playback.crossfade_sec) : 0.0
            replayGainMode = data.playback.replaygain_mode ? data.playback.replaygain_mode : "track"
            replayGainPreampDb = data.playback.replaygain_preamp_db !== undefined ? Number(data.playback.replaygain_preamp_db) : 0.0
            replayGainPreventClipping = data.playback.replaygain_prevent_clipping !== undefined ? !!data.playback.replaygain_prevent_clipping : true
        }
    }

    function applyCacheStats(stats) {
        if (!stats) return
        metadataEntries = stats.metadata_entries ? stats.metadata_entries : 0
        expiredEntries = stats.expired_entries ? stats.expired_entries : 0
        metadataDbBytes = stats.metadata_db_bytes ? stats.metadata_db_bytes : 0
        artworkFiles = stats.artwork_files ? stats.artwork_files : 0
        artworkBytes = stats.artwork_bytes ? stats.artwork_bytes : 0
        totalCacheBytes = stats.total_bytes ? stats.total_bytes : 0
    }

    Component.onCompleted: loadAll()

    Connections {
        target: settingsView.hasBridge ? coreBridge : null
        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === settingsView.pendingSettingsReqId && method === "settings.get") {
                if (ok) settingsView.applySettingsData(data)
            } else if (requestId === settingsView.pendingSaveReqId && method === "settings.update") {
                var shouldReconnect = settingsView.reconnectAfterSave
                settingsView.reconnectAfterSave = false
                if (ok) {
                    settingsView.applySettingsData(data)
                    if (shouldReconnect) {
                        settingsView.statusMessage = qsTr("Daemon settings saved. Reconnecting...")
                        settingsView.triggerDaemonReconnect()
                    } else {
                        settingsView.statusMessage = qsTr("Settings saved.")
                    }
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingStatsReqId && method === "cache.stats") {
                if (ok) settingsView.applyCacheStats(data)
            } else if (requestId === settingsView.pendingClearReqId && method === "cache.clear") {
                if (ok) {
                    if (data && data.stats) {
                        settingsView.applyCacheStats(data.stats)
                    }
                    settingsView.statusMessage = qsTr("Local metadata and artwork cache cleared.")
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error
                    settingsView.statusIsError = true
                }
            }
        }
    }

    ColumnLayout {
        width: settingsView.availableWidth
        spacing: Theme.spaceLg

        // Header
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceXs

            Label {
                text: qsTr("Settings")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXl
                font.bold: true
            }

            Label {
                text: qsTr("Configure open music metadata providers, optional enrichment API keys, and local SQLite/artwork caches.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
                Layout.fillWidth: true
            }
        }

        // Status Feedback Banner
        Rectangle {
            visible: settingsView.statusMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: statusLbl.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: settingsView.statusIsError
                ? Theme.tintColor(Theme.statusError, 0.18)
                : Theme.tintColor(Theme.accent, 0.16)
            border.color: settingsView.statusIsError ? Theme.statusError : Theme.accent
            border.width: 1

            Label {
                id: statusLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                text: settingsView.statusMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
            }
        }

        // PeerPolis Daemon (peerpolisd) Connection Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: daemonCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: daemonCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("PeerPolis Daemon (peerpolisd)")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: daemonBadgeLbl.implicitWidth + 16
                        radius: Theme.radiusPill
                        color: (settingsView.hasBridge && coreBridge.daemonConnected)
                            ? Theme.tintColor(Theme.accent, 0.22)
                            : Theme.bgSurface
                        border.color: (settingsView.hasBridge && coreBridge.daemonConnected) ? Theme.accent : Theme.borderSubtle

                        Label {
                            id: daemonBadgeLbl
                            anchors.centerIn: parent
                            text: (settingsView.hasBridge && coreBridge.daemonConnected)
                                ? qsTr("Connected (%1)").arg(coreBridge.daemonVersion.length > 0 ? coreBridge.daemonVersion : "v1")
                                : (settingsView.hasBridge ? coreBridge.daemonState.toUpperCase() : "OFFLINE")
                            color: Theme.textPrimary
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                Label {
                    visible: settingsView.hasBridge && coreBridge.daemonConnected && coreBridge.daemonAddr.length > 0
                    Layout.fillWidth: true
                    text: {
                        if (!settingsView.hasBridge) return ""
                        var parts = [qsTr("Endpoint: %1").arg(coreBridge.daemonAddr)]
                        if (coreBridge.daemonDeviceName.length > 0) {
                            parts.push(qsTr("Device: %1").arg(coreBridge.daemonDeviceName))
                        }
                        if (coreBridge.daemonStreamBaseUrl.length > 0) {
                            parts.push(qsTr("HTTP Stream: %1").arg(coreBridge.daemonStreamBaseUrl))
                        }
                        return parts.join("  •  ")
                    }
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    visible: settingsView.hasBridge && coreBridge.daemonError.length > 0 && !coreBridge.daemonConnected
                    Layout.fillWidth: true
                    text: settingsView.hasBridge ? coreBridge.daemonError : ""
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("gRPC Socket / TCP Address:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        Layout.fillWidth: true
                        text: settingsView.daemonGrpcAddr
                        onTextEdited: settingsView.daemonGrpcAddr = text
                        placeholderText: qsTr("Auto (discovers running peerpolisd, XDG socket, or 127.0.0.1:17421)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("HTTP Stream Proxy Override:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        Layout.fillWidth: true
                        text: settingsView.streamBaseUrlOverride
                        onTextEdited: settingsView.streamBaseUrlOverride = text
                        placeholderText: qsTr("Optional (e.g. http://127.0.0.1:17420)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Item { Layout.fillWidth: true }

                    Button {
                        id: reconnectBtn
                        text: qsTr("Reconnect Now")
                        onClicked: settingsView.triggerDaemonReconnect()
                        background: Rectangle { radius: Theme.radiusPill; color: reconnectBtn.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: reconnectBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        id: saveDaemonBtn
                        text: qsTr("Save & Connect")
                        onClicked: settingsView.saveAndReconnectDaemon()
                        background: Rectangle { radius: Theme.radiusPill; color: saveDaemonBtn.hovered ? Theme.accentHover : Theme.accent }
                        contentItem: Label { text: saveDaemonBtn.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
            }
        }

        // Playback & Audio Output Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: playbackCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: playbackCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Playback & Stream Resolution Preferences")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                CheckBox {
                    text: qsTr("Prefer PeerPolis Groups over External Addons (Tiers 1-3 before Tier 4)")
                    checked: settingsView.preferPeerPolisGroups
                    onToggled: {
                        settingsView.preferPeerPolisGroups = checked
                        settingsView.saveSettings()
                    }
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Quality Profile:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: qualityCombo
                        Layout.fillWidth: true
                        model: [
                            { key: "lossless", label: qsTr("Lossless First (FLAC / WAV)") },
                            { key: "balanced", label: qsTr("Balanced (Opus / MP3 320k)") },
                            { key: "fastest", label: qsTr("Fastest Start (Highest Seeds)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.qualityProfile === "balanced" ? 1 : (settingsView.qualityProfile === "fastest" ? 2 : 0)
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.qualityProfile = model[idx].key
                                settingsView.saveSettings()
                            }
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("External Fallback Mode:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: fallbackCombo
                        Layout.fillWidth: true
                        model: [
                            { key: "auto", label: qsTr("Automatic (Query external addons if PeerPolis misses)") },
                            { key: "ask", label: qsTr("Ask First (Open Sources drawer before querying external addons)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.externalFallbackMode === "ask" ? 1 : 0
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.externalFallbackMode = model[idx].key
                                settingsView.saveSettings()
                            }
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Output Device:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: deviceCombo
                        Layout.fillWidth: true
                        model: settingsView.hasCtrl ? audioController.audioDevices : []
                        textRole: "description"
                        onActivated: function(idx) {
                            if (settingsView.hasCtrl && idx >= 0 && idx < audioController.audioDevices.length) {
                                var dev = audioController.audioDevices[idx]
                                settingsView.selectedAudioDeviceId = dev.id
                                audioController.selectAudioDevice(dev.id)
                                settingsView.saveSettings()
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: openAddonsBtn
                        text: qsTr("Manage Addons & Search Plugins...")
                        onClicked: settingsView.openAddons()
                        background: Rectangle { radius: Theme.radiusPill; color: openAddonsBtn.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: openAddonsBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
            }
        }

        // Audiophile Playback Engine Card (UI Milestone 6)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: audiophileCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: audiophileCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Audiophile Playback")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: backendBadgeLbl.implicitWidth + 16
                        radius: Theme.radiusPill
                        color: (settingsView.hasCtrl && audioController.activeBackendName === "mpv")
                            ? Theme.tintColor(Theme.accent, 0.2)
                            : Theme.bgSurface
                        border.color: (settingsView.hasCtrl && audioController.activeBackendName === "mpv")
                            ? Theme.accent
                            : Theme.borderSubtle

                        Label {
                            id: backendBadgeLbl
                            anchors.centerIn: parent
                            text: {
                                if (!settingsView.hasCtrl) return qsTr("Active: Qt Multimedia")
                                return audioController.activeBackendName === "mpv"
                                    ? qsTr("Active: libmpv (Gapless + EQ)")
                                    : qsTr("Active: Qt Multimedia")
                            }
                            color: Theme.textPrimary
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceSm

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Engine Backend:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: backendCombo
                        Layout.fillWidth: true
                        model: [
                            { key: "auto", label: qsTr("Auto (libmpv when available)") },
                            { key: "mpv", label: qsTr("libmpv (Audiophile DSP)") },
                            { key: "qt", label: qsTr("Qt Multimedia (Baseline Fallback)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.audioBackendPref === "mpv" ? 1 : (settingsView.audioBackendPref === "qt" ? 2 : 0)
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.audioBackendPref = model[idx].key
                                if (settingsView.hasCtrl) {
                                    audioController.setAudioBackendPreference(model[idx].key)
                                }
                                settingsView.saveSettings()
                            }
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Gapless Playback:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: gaplessSwitch
                        checked: settingsView.gaplessEnabled
                        text: checked ? qsTr("Enabled (pre-buffers next track 15s before EOF)") : qsTr("Disabled")
                        onToggled: {
                            settingsView.gaplessEnabled = checked
                            if (settingsView.hasCtrl) {
                                audioController.setGaplessEnabled(checked)
                            }
                            settingsView.saveSettings()
                        }
                        contentItem: Label {
                            text: gaplessSwitch.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: gaplessSwitch.indicator.width + gaplessSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                            wrapMode: Text.Wrap
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Crossfade Duration:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Slider {
                            id: crossfadeSlider
                            Layout.fillWidth: true
                            from: 0
                            to: 12
                            stepSize: 1
                            value: settingsView.crossfadeSec
                            onMoved: {
                                settingsView.crossfadeSec = Math.round(value)
                                if (settingsView.hasCtrl) {
                                    audioController.setCrossfadeSec(settingsView.crossfadeSec)
                                }
                            }
                            onPressedChanged: {
                                if (!pressed) {
                                    settingsView.saveSettings()
                                }
                            }
                        }

                        Label {
                            Layout.preferredWidth: 52
                            horizontalAlignment: Text.AlignRight
                            text: settingsView.crossfadeSec <= 0 ? qsTr("Off") : qsTr("%1s").arg(Math.round(settingsView.crossfadeSec))
                            color: settingsView.crossfadeSec > 0 ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            font.bold: settingsView.crossfadeSec > 0
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("ReplayGain Normalization:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: replayGainCombo
                        Layout.fillWidth: true
                        model: [
                            { key: "off", label: qsTr("Off (Original Mastering Level)") },
                            { key: "track", label: qsTr("Track (Uniform Loudness Per Song)") },
                            { key: "album", label: qsTr("Album (Preserve Album Dynamics)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.replayGainMode === "off" ? 0 : (settingsView.replayGainMode === "album" ? 2 : 1)
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.replayGainMode = model[idx].key
                                if (settingsView.hasCtrl) {
                                    audioController.setReplayGainMode(model[idx].key)
                                }
                                settingsView.saveSettings()
                            }
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("ReplayGain Preamp:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Slider {
                            id: rgPreampSlider
                            Layout.fillWidth: true
                            from: -6.0
                            to: 6.0
                            stepSize: 0.5
                            value: settingsView.replayGainPreampDb
                            onMoved: {
                                settingsView.replayGainPreampDb = value
                                if (settingsView.hasCtrl) {
                                    audioController.setReplayGainPreampDb(value)
                                }
                            }
                            onPressedChanged: {
                                if (!pressed) {
                                    settingsView.saveSettings()
                                }
                            }
                        }

                        Label {
                            Layout.preferredWidth: 62
                            horizontalAlignment: Text.AlignRight
                            text: (settingsView.replayGainPreampDb > 0 ? "+" : "") + settingsView.replayGainPreampDb.toFixed(1) + " dB"
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                        }
                    }

                    Label {
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Prevent Clipping:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: clipGuardSwitch
                        checked: settingsView.replayGainPreventClipping
                        text: checked ? qsTr("Peak limiter & anti-clipping active") : qsTr("Off")
                        onToggled: {
                            settingsView.replayGainPreventClipping = checked
                            if (settingsView.hasCtrl) {
                                audioController.setReplayGainPreventClipping(checked)
                            }
                            settingsView.saveSettings()
                        }
                        contentItem: Label {
                            text: clipGuardSwitch.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: clipGuardSwitch.indicator.width + clipGuardSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                            wrapMode: Text.Wrap
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: settingsView.hasCtrl && audioController.eqEnabled && audioController.supportsEqualizer
                            ? qsTr("10-Band EQ active (preset: %1)").arg(audioController.eqActivePresetId)
                            : qsTr("Configure 10-band ISO graphic EQ presets and per-device profiles.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Button {
                        id: openEqBtn
                        implicitHeight: Theme.touchTargetMin
                        text: qsTr("Open 10-Band Equalizer")
                        onClicked: settingsView.openEqualizer()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openEqBtn.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: openEqBtn.text
                            color: Theme.bgCanvas
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        // Core Metadata Providers Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: providersCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: providersCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Metadata Providers")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                CheckBox {
                    text: qsTr("MusicBrainz API v2 (Primary canonical catalog, rate-limited to 1 req/s)")
                    checked: settingsView.musicbrainzEnabled
                    onToggled: settingsView.musicbrainzEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                CheckBox {
                    text: qsTr("Cover Art Archive (Album artwork + ambient color extraction)")
                    checked: settingsView.coverArtArchiveEnabled
                    onToggled: settingsView.coverArtArchiveEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                CheckBox {
                    text: qsTr("ListenBrainz (Artist popular tracks, similar artists & fresh releases)")
                    checked: settingsView.listenbrainzEnabled
                    onToggled: settingsView.listenbrainzEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                CheckBox {
                    text: qsTr("LRCLIB (Time-synced .lrc & plain lyrics, cached permanently)")
                    checked: settingsView.lrclibEnabled
                    onToggled: settingsView.lrclibEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                Rectangle {
                    Layout.fillWidth: true
                    height: 1
                    color: Theme.borderSubtle
                }

                Label {
                    text: qsTr("Optional Enrichers")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                // TheAudioDB
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        text: qsTr("TheAudioDB")
                        checked: settingsView.theAudioDBEnabled
                        onToggled: settingsView.theAudioDBEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    TextField {
                        Layout.fillWidth: true
                        enabled: settingsView.theAudioDBEnabled
                        text: settingsView.theAudioDBApiKey
                        onTextEdited: settingsView.theAudioDBApiKey = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("Optional TheAudioDB API key")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                    }
                }

                // Fanart.tv
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        text: qsTr("Fanart.tv")
                        checked: settingsView.fanartTVEnabled
                        onToggled: settingsView.fanartTVEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    TextField {
                        Layout.fillWidth: true
                        enabled: settingsView.fanartTVEnabled
                        text: settingsView.fanartTVApiKey
                        onTextEdited: settingsView.fanartTVApiKey = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("Optional Fanart.tv API key")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                    }
                }

                // Last.fm
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        text: qsTr("Last.fm")
                        checked: settingsView.lastFMEnabled
                        onToggled: settingsView.lastFMEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    TextField {
                        Layout.fillWidth: true
                        enabled: settingsView.lastFMEnabled
                        text: settingsView.lastFMApiKey
                        onTextEdited: settingsView.lastFMApiKey = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("Optional Last.fm API key")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle {
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                    }
                }

                // Deezer Public Search
                CheckBox {
                    text: qsTr("Deezer Public Search Enricher (metadata & artist portraits only; no audio streaming)")
                    checked: settingsView.deezerEnabled
                    onToggled: settingsView.deezerEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: saveBtn
                        text: qsTr("Save Provider Settings")
                        onClicked: settingsView.saveSettings()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: saveBtn.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: saveBtn.text
                            color: Theme.bgCanvas
                            font.bold: true
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
            }
        }

        // Local Cache Statistics & Purge Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: cacheCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: cacheCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Local SQLite & Artwork Cache")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Button {
                        id: refreshStatsBtn
                        text: qsTr("Refresh Stats")
                        onClicked: settingsView.loadAll()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: refreshStatsBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: refreshStatsBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: 2
                    columnSpacing: Theme.spaceLg
                    rowSpacing: Theme.spaceXs

                    Label { text: qsTr("SQLite Metadata Entries:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label { text: String(settingsView.metadataEntries) + " (" + settingsView.expiredEntries + " expired)"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm }

                    Label { text: qsTr("SQLite Database Size:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label { text: coreBridge ? coreBridge.formatBytes(settingsView.metadataDbBytes) : "0 B"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm }

                    Label { text: qsTr("Cached Artwork Files:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label { text: String(settingsView.artworkFiles); color: Theme.textPrimary; font.pixelSize: Theme.fontSm }

                    Label { text: qsTr("Artwork Cache Size:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label { text: coreBridge ? coreBridge.formatBytes(settingsView.artworkBytes) : "0 B"; color: Theme.textPrimary; font.pixelSize: Theme.fontSm }

                    Label { text: qsTr("Total Cache Usage:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label { text: coreBridge ? coreBridge.formatBytes(settingsView.totalCacheBytes) : "0 B"; color: Theme.accent; font.bold: true; font.pixelSize: Theme.fontSm }
                }

                RowLayout {
                    spacing: Theme.spaceSm

                    Button {
                        id: clearAllBtn
                        text: qsTr("Clear All Cache")
                        onClicked: settingsView.clearCache("all")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: clearAllBtn.hovered ? Theme.statusError : Theme.bgSurface
                            border.color: Theme.statusError
                            border.width: 1
                        }
                        contentItem: Label {
                            text: clearAllBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: clearArtBtn
                        text: qsTr("Clear Artwork Only")
                        onClicked: settingsView.clearCache("artwork")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: clearArtBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: clearArtBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
            }
        }

        // Keyboard Shortcuts Reference Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: shortcutsCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: shortcutsCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Keyboard Shortcuts")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Space (Play/Pause) • Ctrl+K or / (Search) • Alt+Left/Right (History) • Ctrl+Left/Right (Prev/Next) • Shift+Left/Right (Seek ±10s) • Ctrl+Up/Down & M (Volume/Mute) • Ctrl+L (Lyrics) • Ctrl+Q (Queue) • ? (Reference).")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: openShortcutsBtn
                        implicitHeight: Theme.touchTargetMin
                        text: qsTr("Open Keyboard Shortcuts Reference (?)")
                        onClicked: settingsView.openKeyboardShortcuts()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openShortcutsBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: openShortcutsBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            horizontalAlignment: Text.AlignHCenter
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
            }
        }

        // Core Runtime Diagnostics Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            implicitHeight: diagCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: diagCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceXs

                Label {
                    text: qsTr("Go Core Runtime")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                Label {
                    text: qsTr("Version: %1  •  Go: %2  •  Status: %3")
                        .arg(settingsView.hasBridge ? coreBridge.coreVersion : "unknown")
                        .arg(settingsView.hasBridge ? coreBridge.goVersion : "unknown")
                        .arg(settingsView.hasBridge ? coreBridge.lastPingStatus : "offline")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    Layout.fillWidth: true
                }
            }
        }
    }
}
