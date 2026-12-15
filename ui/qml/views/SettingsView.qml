import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

Item {
    id: settingsView
    property alias contentItem: contentScroll.contentItem

    function closeInlineOverlays() {
        if (typeof trackerSettings !== "undefined" && trackerSettings) {
            trackerSettings.importOpen = false
        }
    }

    property string pendingSettingsReqId: ""
    property string pendingSaveReqId: ""
    property string pendingStatsReqId: ""
    property string pendingClearReqId: ""
    property string pendingTrackSourceStatsReqId: ""
    property string pendingTrackSourceClearReqId: ""
    property string pendingNetStateReqId: ""
    // UI M78: Core M39 address-family preference.
    property string pendingIPPreferenceGetReqId: ""
    property string pendingIPPreferenceSetReqId: ""
    property string ipPreference: "auto"
    property bool ipPreferenceSupported: true
    property bool ipFallback: false
    property var ipListenFamilies: []
    property var ipAnnounceFamilies: []
    property bool ipRestartRequired: false
    property string ipStatusMessage: ""
    property string pendingAcoustidStatusReqId: ""
    property string pendingScrobbleStatusReqId: ""
    property string pendingScrobbleFlushReqId: ""
    property string pendingBwGetReqId: ""
    property string pendingBwSetReqId: ""
    property string statusMessage: ""
    property bool statusIsError: false
    property bool reconnectAfterSave: false

    // UI M72: settings information architecture — a searchable in-page index with
    // deep links, independent of how the cards are ordered below.
    property string activeSection: "daemon"
    property string sectionQuery: ""
    property string requestedSection: ""
    property int jumpGeneration: 0
    readonly property var settingsSections: [
        { id: "daemon", category: qsTr("Connection"), label: qsTr("Daemon & Connection"), keywords: "grpc socket stream endpoint connection" },
        { id: "identity", category: qsTr("Connection"), label: qsTr("Identity & Devices"), keywords: "pairing recovery revocation device" },
        { id: "bandwidth", category: qsTr("Connection"), label: qsTr("Bandwidth & Schedules"), keywords: "limits upload download schedule" },
        { id: "casting", category: qsTr("Connection"), label: qsTr("Casting"), keywords: "chromecast google tv dlna cast media server" },
        { id: "playback", category: qsTr("Playback"), label: qsTr("Playback & Sources"), keywords: "quality fallback device source order budgets youtube" },
        { id: "audiophile", category: qsTr("Playback"), label: qsTr("Audiophile Playback"), keywords: "gapless crossfade replaygain equalizer eq" },
        { id: "network", category: qsTr("Library & Network"), label: qsTr("Offline & Network"), keywords: "offline metered wifi profile" },
        { id: "library", category: qsTr("Library & Network"), label: qsTr("Content Library"), keywords: "library policy promotion paths" },
        { id: "storage", category: qsTr("Library & Network"), label: qsTr("Daemon Storage"), keywords: "storage pool cache gc paths" },
        { id: "acoustid", category: qsTr("Metadata & Services"), label: qsTr("AcoustID"), keywords: "chromaprint fingerprint enrichment" },
        { id: "scrobbling", category: qsTr("Metadata & Services"), label: qsTr("Scrobbling"), keywords: "listenbrainz lastfm scrobble" },
        { id: "metadata", category: qsTr("Metadata & Services"), label: qsTr("Metadata Providers"), keywords: "musicbrainz cover art fanart deezer lrclib" },
        { id: "cache", category: qsTr("Library & Network"), label: qsTr("Local Cache"), keywords: "sqlite artwork cache database" },
        { id: "desktop", category: qsTr("System"), label: qsTr("Desktop Integration"), keywords: "tray close notifications update crash reports" },
        { id: "shortcuts", category: qsTr("System"), label: qsTr("Keyboard Shortcuts"), keywords: "keys bindings" },
        { id: "diagnostics", category: qsTr("System"), label: qsTr("Diagnostics & Debug"), keywords: "logs debug level metrics" }
    ]
    readonly property var filteredSettingsSections: {
        var q = String(sectionQuery || "").trim().toLowerCase()
        if (q.length === 0) return settingsSections
        var out = []
        for (var i = 0; i < settingsSections.length; ++i) {
            var item = settingsSections[i]
            var hay = (item.label + " " + item.keywords).toLowerCase()
            if (hay.indexOf(q) >= 0) out.push(item)
        }
        return out
    }

    property var settingSearchResults: []

    function sectionLabelFor(id) {
        for (var i = 0; i < settingsSections.length; ++i) {
            if (settingsSections[i].id === id) return settingsSections[i].label
        }
        return id
    }

    function updateSettingSearch() {
        var q = String(sectionQuery || "").trim().toLowerCase()
        if (q.length < 2) { settingSearchResults = []; return }
        var out = []
        function walk(node, sectionId) {
            if (!node || out.length >= 30) return sectionId
            var sid = sectionId
            if (node.objectName && node.objectName.indexOf("settingsSection_") === 0) {
                sid = node.objectName.substring("settingsSection_".length)
            }
            var text = ""
            if (node.text !== undefined) text = String(node.text)
            else if (node.placeholderText !== undefined) text = String(node.placeholderText)
            if (text.length > 0 && sid.length > 0 && text.toLowerCase().indexOf(q) >= 0) {
                out.push({ section: sid, snippet: text.trim(), item: node })
                return sid
            }
            if (node.contentItem && node.contentItem !== node) sid = walk(node.contentItem, sid)
            if (!node.children) return sid
            // A section header and its controls are siblings inside the same
            // layout, so the section id must flow across the sibling scan.
            for (var i = 0; i < node.children.length; ++i) {
                sid = walk(node.children[i], sid) || sid
            }
            return sid
        }
        walk(contentItem, "")
        settingSearchResults = out
    }

    Timer {
        id: settingSearchTimer
        interval: 160
        onTriggered: settingsView.updateSettingSearch()
    }

    // UI M79: the browser flow is polled from the UI (2 s), and the remaining time is
    // recomputed locally every second so the countdown never needs a network call.
    Timer {
        id: scrobbleAuthPollTimer
        interval: 2000
        repeat: true
        running: settingsView.scrobbleWaiting && settingsView.hasBridge && coreBridge.coreConnected
        onTriggered: settingsView.completeScrobbleAuth()
    }

    Timer {
        id: scrobbleAuthCountdownTimer
        interval: 1000
        repeat: true
        running: settingsView.scrobbleWaiting
        onTriggered: settingsView.updateScrobbleCountdown()
    }

    onSectionQueryChanged: settingSearchTimer.restart()

    function clearSettingSearch() {
        sectionQuery = ""
        settingSearchResults = []
        if (searchField) searchField.text = ""
    }

    function findSettingsItem(name) {
        function walk(node) {
            if (!node || !node.children) return null
            for (var i = 0; i < node.children.length; ++i) {
                var child = node.children[i]
                if (child.objectName === name) return child
                var hit = walk(child)
                if (hit) return hit
            }
            return null
        }
        return walk(contentItem)
    }

    function resolveScrollFlick() {
        var flick = contentItem
        if (flick && flick.contentY === undefined && flick.contentItem) flick = flick.contentItem
        return (flick && flick.contentY !== undefined) ? flick : null
    }

    function scrollTargetY(flick, targetItem, topOffset) {
        if (!flick || !targetItem) return 0
        var pad = (topOffset === undefined || topOffset === null) ? 16 : topOffset
        // Map into the scrolled content canvas, never the stationary viewport
        // (Flickable): viewport-relative positions shift with contentY and make
        // the post-layout re-anchor snap back to the top.
        var canvas = flick.contentItem ? flick.contentItem : contentItem
        var p = targetItem.mapToItem(canvas, 0, 0)
        var maxY = Math.max(0, (flick.contentHeight || 0) - (flick.height || 0))
        return Math.min(maxY, Math.max(0, Math.round(p.y - pad)))
    }

    function jumpToTarget(sectionId, targetItem, topOffset, resolveSectionOnSettle) {
        if (!sectionId || !targetItem) return
        jumpGeneration += 1
        var gen = jumpGeneration
        var flick = resolveScrollFlick()
        var targetY = scrollTargetY(flick, targetItem, topOffset)
        if (flick) flick.contentY = targetY
        activeSection = sectionId
        requestedSection = ""
        // Section heights can settle after the first layout pass (help text,
        // async stats); re-anchor once if the user has not scrolled meanwhile.
        var anchor = flick ? flick.contentY : -1
        Qt.callLater(function() {
            if (!flick || gen !== settingsView.jumpGeneration
                || Math.abs(flick.contentY - anchor) > 1
                || settingsView.activeSection !== sectionId) return
            var item2 = resolveSectionOnSettle
                ? settingsView.findSettingsItem("settingsSection_" + sectionId)
                : ((targetItem && targetItem.parent && targetItem.visible)
                    ? targetItem
                    : settingsView.findSettingsItem("settingsSection_" + sectionId))
            if (!item2) return
            var targetY2 = settingsView.scrollTargetY(flick, item2, topOffset)
            if (Math.abs(flick.contentY - targetY2) > 2) {
                flick.contentY = targetY2
            }
        })
    }

    function jumpTo(sectionId) {
        if (!sectionId) return
        var item = findSettingsItem("settingsSection_" + sectionId)
        if (!item) {
            requestedSection = sectionId
            return
        }
        jumpToTarget(sectionId, item, 16, true)
    }

    function jumpToSearchResult(entry) {
        if (!entry || !entry.section) return
        var target = (entry.item && entry.item.parent && entry.item.visible
                      && typeof entry.item.mapToItem === "function")
            ? entry.item
            : findSettingsItem("settingsSection_" + entry.section)
        if (!target) {
            jumpTo(entry.section)
            return
        }
        var isDirectControl = (target === entry.item)
        jumpToTarget(entry.section, target, isDirectControl ? 48 : 16, !isDirectControl)
    }

    function openSectionInternal(sectionId, force) {
        if (!sectionId) return
        // Re-applying the current route must not yank a user who is reading
        // lower in the page back to the section header.
        if (!force && sectionId === activeSection && scrollOffset > 8) {
            requestedSection = ""
            return
        }
        activeSection = sectionId
        requestedSection = sectionId
        var target = sectionId
        // A second click must not be moved by a callback queued for the first
        // section; only jump if this is still the requested target.
        Qt.callLater(function() {
            if (settingsView.requestedSection === target) settingsView.jumpTo(target)
        })
    }

    function openSection(sectionId) {
        openSectionInternal(sectionId, false)
    }

    function openSectionForced(sectionId) {
        openSectionInternal(sectionId, true)
    }

    function scrollToTop() {
        jumpGeneration += 1
        var flick = resolveScrollFlick()
        if (flick) flick.contentY = 0
        requestedSection = ""
    }

    readonly property real scrollOffset: {
        var flick = contentItem
        if (flick && flick.contentY === undefined && flick.contentItem) flick = flick.contentItem
        return (flick && flick.contentY !== undefined) ? flick.contentY : 0
    }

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

    // UI M42: configurable Home Discover shelf preferences
    property bool homeFreshReleasesEnabled: false
    property bool homePopularAllTimeEnabled: true
    property bool homePopularMonthEnabled: true
    property bool homePopularByGenreEnabled: true
    property string homeSelectedGenre: "rock"
    property bool homePopularByDecadeEnabled: true
    property int homeSelectedDecade: 1990
    readonly property var homeGenreChoices: [
        { key: "rock", label: qsTr("Rock") },
        { key: "electronic", label: qsTr("Electronic") },
        { key: "pop", label: qsTr("Pop") },
        { key: "hip hop", label: qsTr("Hip Hop") },
        { key: "jazz", label: qsTr("Jazz") },
        { key: "metal", label: qsTr("Metal") },
        { key: "indie", label: qsTr("Indie") },
        { key: "classical", label: qsTr("Classical") },
        { key: "folk", label: qsTr("Folk") },
        { key: "ambient", label: qsTr("Ambient") },
        { key: "punk", label: qsTr("Punk") },
        { key: "soul", label: qsTr("Soul") }
    ]
    readonly property var homeDecadeChoices: [
        { key: 2020, label: qsTr("2020s") },
        { key: 2010, label: qsTr("2010s") },
        { key: 2000, label: qsTr("2000s") },
        { key: 1990, label: qsTr("1990s") },
        { key: 1980, label: qsTr("1980s") },
        { key: 1970, label: qsTr("1970s") },
        { key: 1960, label: qsTr("1960s") },
        { key: 1950, label: qsTr("1950s") }
    ]

    // Bound daemon & playback settings
    property string daemonGrpcAddr: ""
    property string streamBaseUrlOverride: ""
    property string qualityProfile: "lossless"
    property bool preferPeerPolisGroups: true
    property bool chromecastEnabled: true
    property string externalFallbackMode: "auto"
    property string selectedAudioDeviceId: ""
    property string audioBackendPref: "auto"
    property bool gaplessEnabled: true
    property double crossfadeSec: 0.0
    // UI Milestone 64: persisted playback comforts.
    property double playbackSpeed: 1.0
    property bool silenceSkip: false
    property bool pauseOnMute: false
    property string replayGainMode: "track"
    property double replayGainPreampDb: 0.0
    property bool replayGainPreventClipping: true

    // UI Milestone 11: playback prefetch & album auto-cache
    // UI Milestone 56: playback session persistence (the session itself lives in SQLite;
    // this is only the policy switch and a read-only status line).
    property bool playbackSessionRemember: true
    property string pendingPlaybackSessionReqId: ""
    // UI Milestone 68: desktop integration policy and local crash report state.
    readonly property bool hasDesktopIntegration: typeof desktopIntegration !== "undefined" && desktopIntegration !== null
    property bool desktopTrayEnabled: true
    property bool desktopCloseToTray: true
    property bool desktopNotificationsEnabled: true
    property bool desktopNotifyDownloads: true
    property bool desktopNotifyPlaybackErrors: true
    property bool desktopNotifyUpdates: true
    property bool desktopNotificationTitles: false
    property bool desktopUpdateCheckEnabled: false
    property string desktopUpdateChannel: "stable"
    property string desktopUpdateNoticeDismissedVersion: ""
    property bool desktopCrashReportsEnabled: false
    property string crashReportPreviewText: ""

    function applyDesktopSetting(key, value) {
        switch (key) {
        case "tray_enabled": desktopTrayEnabled = value; break
        case "close_to_tray": desktopCloseToTray = value; break
        case "notifications_enabled": desktopNotificationsEnabled = value; break
        case "notify_downloads": desktopNotifyDownloads = value; break
        case "notify_playback_errors": desktopNotifyPlaybackErrors = value; break
        case "notify_update_available": desktopNotifyUpdates = value; break
        case "notifications_include_titles": desktopNotificationTitles = value; break
        case "crash_reports_enabled": desktopCrashReportsEnabled = value; break
        default: return
        }
        saveSettings()
        if (settingsView.hasDesktopIntegration) {
            desktopIntegration.applyDesktopSettings({
                tray_enabled: desktopTrayEnabled,
                close_to_tray: desktopCloseToTray,
                notifications_enabled: desktopNotificationsEnabled,
                notify_downloads: desktopNotifyDownloads,
                notify_playback_errors: desktopNotifyPlaybackErrors,
                notify_update_available: desktopNotifyUpdates,
                notifications_include_titles: desktopNotificationTitles,
                crash_reports_enabled: desktopCrashReportsEnabled,
                update_check_enabled: desktopUpdateCheckEnabled,
                update_channel: desktopUpdateChannel
            })
        }
    }

    // UI Milestone 71: cross-device continuity policy and muted devices.
    property bool continuityEnabled: true
    property bool continuityPromptOnLaunch: true
    property var continuityNeverAskIds: []
    property var continuityDevices: []
    property string pendingContinuityListReqId: ""
    property string pendingContinuityNeverAskReqId: ""
    readonly property bool continuitySupported: {
        if (!hasBridge || !coreBridge.daemonCapabilities) return false
        var caps = coreBridge.daemonCapabilities.continuity
        return !!(caps && caps.supported === true)
    }
    readonly property string continuityStatusText: {
        if (!hasBridge || !coreBridge.coreConnected) return qsTr("Connect to the core to inspect cross-device continuity.")
        if (!continuitySupported) return qsTr("Cross-device continuity requires a newer PeerPolis Core. Update PeerPolis Core to see and continue playback from your other devices.")
        if (!continuityEnabled) return qsTr("Cross-device continuity is off on this device.")
        if (continuityNeverAskIds.length === 0) return qsTr("Devices you sign in to with this account can continue from here, and this device can continue from them — always paused.")
        return qsTr("%1 device(s) won't offer a launch prompt. You can allow them again below.").arg(continuityNeverAskIds.length)
    }
    // UI Milestone 70: remote playback target policy and controller allow-list.
    property bool remoteControlEnabled: true
    property bool remoteControlToasts: true
    property var remoteControlConsents: []
    property bool remoteControlCapability: false
    property string remoteControlCapabilityMessage: ""
    property bool remoteControlLoaded: false
    property bool remoteControlDaemonKnown: false
    property bool remoteControlConsoleEnabled: false
    property var remoteControlLanUrls: []
    property bool remoteControlLanExposed: false
    property bool remoteControlTlsEnabled: false
    property string pendingRemoteControlReqId: ""
    readonly property string remoteControlStatusText: {
        if (!hasBridge || !coreBridge.coreConnected) return qsTr("Connect to peerpolisd to control this player remotely.")
        if (!remoteControlCapability) {
            return remoteControlCapabilityMessage.length > 0
                ? remoteControlCapabilityMessage
                : qsTr("This daemon does not support remote playback control yet.")
        }
        if (!remoteControlDaemonKnown) return qsTr("Remote control is unavailable on this daemon.")
        if (!remoteControlConsoleEnabled) return qsTr("The remote console is turned off on this daemon. Enable [remote] on peerpolisd to control this player.")
        if (remoteControlLanExposed && !remoteControlTlsEnabled) return qsTr("Remote control is reachable on the LAN over unencrypted HTTP. Anyone with a console token can see what is playing here.")
        if (remoteControlLanUrls.length > 0) return qsTr("Remote console: %1").arg(remoteControlLanUrls[0])
        return qsTr("Remote control is available on this daemon (local only).")
    }
    readonly property string remoteControlConsentSummary: {
        if (!remoteControlLoaded) return qsTr("Loading allowed controllers…")
        if (remoteControlConsents.length === 0) return qsTr("No device has been allowed to control this player.")
        return qsTr("%1 controller(s) can control this player.").arg(remoteControlConsents.length)
    }

    property bool playbackSessionPresent: false
    property int playbackSessionContextCount: 0
    property int playbackSessionManualCount: 0
    property string playbackSessionLastError: ""
    readonly property string playbackSessionStatusText: {
        if (!hasBridge || !coreBridge.coreConnected) return qsTr("Connect to the core to inspect the stored playback session.")
        if (playbackSessionLastError.length > 0) return qsTr("Last save failed (%1). Playback continues; the next change retries.").arg(playbackSessionLastError)
        if (!playbackSessionRemember) return qsTr("Playback sessions are not stored on this device.")
        if (playbackSessionPresent) {
            return qsTr("Stored session: %1 context tracks and %2 queued next. It will reopen paused at the saved position.")
                .arg(playbackSessionContextCount).arg(playbackSessionManualCount)
        }
        return qsTr("No playback session is stored on this device yet.")
    }
    property bool playbackPrefetchEnabled: true
    property bool playbackPrefetchTier4: true
    property bool playbackWarmOnAlbumView: false
    property bool playbackPreferDebrid: true
    property var sourceOrder: ["archive", "debrid_cached", "peerpolis_groups", "public_swarm", "youtube_music"]
    property int weakTorrentMinSeeders: 2
    // UI Milestone 60: independent, live-applied source-resolution budgets.
    property int albumSourceBudgetSec: 45
    property int trackSourceBudgetSec: 10
    readonly property string sourceBudgetSummaryText: {
        var isDefault = albumSourceBudgetSec === 45 && trackSourceBudgetSec === 10
        return qsTr("Album %1 s · Track %2 s%3")
            .arg(albumSourceBudgetSec)
            .arg(trackSourceBudgetSec)
            .arg(isDefault ? qsTr(" (defaults)") : qsTr(" (custom)"))
    }
    property string youtubePreferredFormat: "opus"
    property string pendingYouTubeConfigGetReqId: ""
    property string pendingYouTubeConfigSetReqId: ""
    property bool playbackAlbumAutoCache: false
    property bool networkWifiOnlyAlbumCache: true
    property bool networkPrefetchOnMetered: false
    property string albumCacheSummary: ""
    property string pendingAlbumCacheStatusReqId: ""

    // UI Milestone 11 P2: Daemon storage (peerpolisd)
    // qmllint disable unqualified
    readonly property var storageCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool storageProbed: !!storageCaps.probed
    readonly property bool storageSupported: !!(storageCaps.storage_config && storageCaps.storage_config.supported)
    readonly property bool youtubeSupported: !!(storageCaps.probed && storageCaps.youtube && storageCaps.youtube.supported)
    readonly property string storageCapabilityMessage: {
        if (!hasBridge) return ""
        const msgs = coreBridge.daemonCapabilityMessages
        return msgs && msgs.storage_config ? msgs.storage_config : ""
    }
    // qmllint enable unqualified

    property var storageConfig: ({})
    property bool storageBusy: false
    property bool storageRestartRequired: false
    property bool storageMutationAllowed: true
    property string storageBlockedReason: ""
    property string storagePoolInput: ""
    property string storageCacheInput: ""
    property var storageValidateResult: ({})
    property var storagePendingWarnings: []
    property string storagePendingTarget: ""
    property string storagePendingAction: ""
    property bool storageApplyConfirmVisible: false
    property bool storageValidatingForApply: false
    property bool storageLoaded: false
    property string reqStorageGetId: ""
    property string reqStorageValidateId: ""
    property string reqStorageSetId: ""
    property string reqStorageResetId: ""

    // UI Milestone 7: Network Profiles, AcoustID & Scrobbling
    property string wifiQualityProfile: "lossless"
    property string meteredQualityProfile: "balanced"
    property bool wifiOnlyTier0Sync: true
    property bool wifiOnlyProactiveSeeding: true
    property bool chargingOnlySync: false
    property bool offlineModeForced: false
    property string simConnectionType: "wifi"
    property bool simIsCharging: true
    property string effectiveQualityProfile: "lossless"

    property string acoustidApiKey: ""
    property string acoustidFpcalcPath: ""
    property bool acoustidAvailable: false
    property string acoustidResolvedPath: ""
    property string acoustidHint: ""

    // UI M79: scrobbling credentials live in the OS keyring, never in settings.json
    // or in a QML property. The view only ever sees state, hints and counts.
    property bool scrobbleLbEnabled: false
    property bool scrobbleLbConfigured: false
    property string scrobbleLbHint: ""
    property string scrobbleLbTokenDraft: ""
    property bool scrobbleLfmEnabled: false
    property bool scrobbleLfmConfigured: false
    property string scrobbleLfmAccount: ""
    property string scrobbleLfmState: "disconnected"
    property string scrobbleLfmCredentialSource: "none"
    property string scrobbleLfmCredentialState: "missing"
    property string scrobbleLfmKeyHint: ""
    property bool scrobbleAuthPending: false
    property string scrobbleAuthFlowId: ""
    property int scrobbleAuthExpiresAt: 0
    property int scrobbleAuthRemainingSec: 0
    property bool scrobbleAuthBusy: false
    property string scrobbleAuthError: ""
    property string scrobbleAuthUrl: ""
    property bool scrobbleByoKeyOpen: false
    property bool scrobblePurgeArmed: false
    property string scrobbleByoApiKey: ""
    property string scrobbleByoApiSecret: ""
    property string scrobbleKeyringBackend: "unsupported"
    property bool scrobbleKeyringAvailable: false
    property bool scrobbleFileFallbackConsent: false
    property bool scrobbleAllowFileFallback: false
    property var scrobbleFailedRows: []
    property int scrobblePendingCount: 0
    property int scrobbleSentCount: 0
    property int scrobbleFailedCount: 0
    property string pendingScrobbleAuthBeginReqId: ""
    property string pendingScrobbleAuthCompleteReqId: ""
    property string pendingScrobbleAuthCancelReqId: ""
    property string pendingScrobbleDisconnectReqId: ""
    property string pendingScrobbleTokenReqId: ""
    property string pendingScrobblePurgeReqId: ""
    property string pendingScrobbleUserKeyReqId: ""
    readonly property bool scrobbleConnected: scrobbleLfmState === "connected"
    readonly property bool scrobbleWaiting: scrobbleLfmState === "pending"
    readonly property string scrobbleStateLabel: {
        switch (scrobbleLfmState) {
        case "connected": return qsTr("Connected")
        case "pending": return qsTr("Waiting for browser")
        case "expired": return qsTr("Session expired")
        case "suspended": return qsTr("Application credential suspended")
        case "invalid": return qsTr("Application credential rejected")
        case "credential_missing": return qsTr("No application credential")
        case "keyring_unavailable": return qsTr("No secure storage")
        default: return qsTr("Not connected")
        }
    }

    // UI Milestone 8: Bandwidth Governance & Day/Night Schedules
    property int bwUploadKib: 0
    property int bwDownloadKib: 0
    property var bwSchedules: []
    property double bwEffectiveUploadBps: 0
    property double bwEffectiveDownloadBps: 0
    property string bwActiveWindowLabel: "global"
    property bool bwSaving: false
    readonly property var weekdayLabels: [qsTr("Sun"), qsTr("Mon"), qsTr("Tue"), qsTr("Wed"), qsTr("Thu"), qsTr("Fri"), qsTr("Sat")]

    // UI Milestone 13: client-owned offline downloads directory
    property var offlineDirInfo: ({})
    property string offlineDirInput: ""
    property bool offlineDirBusy: false
    property string pendingOfflineDirReqId: ""
    property string pendingOfflineDirAction: ""

    // UI Milestone 27: daemon-owned unified content library and legacy migration.
    property var libraryConfig: ({})
    property var libraryStats: ({})
    property var libraryMigration: ({})
    property bool libraryLoaded: false
    property bool libraryConnected: false
    property bool librarySupported: true
    property bool libraryLoading: false
    property bool libraryBusy: false
    property bool libraryRestartRequired: false
    property string libraryActiveDir: ""
    property string libraryConfiguredDir: ""
    property string libraryFolderInput: ""
    property string reqLibraryConfigId: ""
    property string reqLibrarySetConfigId: ""
    property string reqLibraryImportId: ""
    property string reqLibraryCleanupId: ""
    // UI M27.1: legacy offline root retirement (client-owned path; explicit action only).
    property var libraryLegacyRoot: ({})
    property bool legacyRootConfirmVisible: false
    property string reqRemoveLegacyRootId: ""
    // UI Milestone 37: auto-promotion policy & promotion/dedupe telemetry.
    property bool libraryPolicySupported: false
    property string libraryPolicyMessage: ""
    property bool libraryPolicyRestartRequired: false
    property double libraryAutoCacheMaxTotalBytes: 0
    property string libraryAutoCacheBudgetAuthority: ""
    property var libraryLoadedPolicy: ({
        autoPromote: true,
        originDebrid: true,
        originExternal: true,
        maxFileMib: 2048,
        maxAlbumMib: 10240,
        maxTotalMib: 20480,
        minFreeMib: 2048,
        minFreePercent: 5,
        pinKind: "auto_cache"
    })
    property string librarySetConfigMode: ""
    property bool _syncingLibraryPolicy: false
    property bool libraryDraftAutoPromote: true
    property bool libraryDraftOriginDebrid: true
    property bool libraryDraftOriginExternal: true
    property int libraryDraftMaxFileMib: 2048
    property int libraryDraftMaxAlbumMib: 10240
    property int libraryDraftMaxTotalMib: 20480
    property int libraryDraftMinFreeMib: 2048
    property int libraryDraftMinFreePercent: 5
    property string libraryDraftPinKind: "auto_cache"
    property string reqLibraryPromotionDiagId: ""
    property bool libraryPromotionLoaded: false
    property bool libraryPromotionSupported: false
    property var libraryPromotionTelemetry: ({})

    // UI Milestone 27.2: Remote-daemon library mirror state & controls.
    property var libraryMirrorStatus: ({})
    property bool libraryMirrorLoaded: false
    property bool libraryMirrorLoading: false
    property bool libraryMirrorBusy: false
    property bool libraryMirrorLocalDaemon: true
    property bool libraryMirrorDaemonConnected: false
    property bool libraryMirrorEnabled: false
    property bool libraryMirrorActive: false
    property string libraryMirrorDir: ""
    property string libraryMirrorDefaultDir: ""
    property string libraryMirrorDirOverride: ""
    property string libraryMirrorDirInput: ""
    property double libraryMirrorMaxBytes: 0
    property double libraryMirrorMinMaxBytes: 268435456
    property int libraryMirrorMaxMibInput: 256
    property var libraryMirrorStats: ({})
    property string libraryMirrorMaintenanceStatus: ""
    property bool libraryMirrorMaintenanceIsError: false
    property string reqLibraryMirrorStatusId: ""
    property string reqLibraryMirrorSetConfigId: ""
    property string reqLibraryMirrorReconcileId: ""
    property string reqLibraryMirrorEvictId: ""
    property bool _syncingMirrorControls: false

    readonly property bool libraryPolicyDirty: libraryPolicySupported && (
        libraryDraftAutoPromote !== !!(libraryLoadedPolicy && libraryLoadedPolicy.autoPromote)
        || libraryDraftOriginDebrid !== !!(libraryLoadedPolicy && libraryLoadedPolicy.originDebrid)
        || libraryDraftOriginExternal !== !!(libraryLoadedPolicy && libraryLoadedPolicy.originExternal)
        || libraryDraftMaxFileMib !== Number(libraryLoadedPolicy && libraryLoadedPolicy.maxFileMib !== undefined ? libraryLoadedPolicy.maxFileMib : 2048)
        || libraryDraftMaxAlbumMib !== Number(libraryLoadedPolicy && libraryLoadedPolicy.maxAlbumMib !== undefined ? libraryLoadedPolicy.maxAlbumMib : 10240)
        || libraryDraftMaxTotalMib !== Number(libraryLoadedPolicy && libraryLoadedPolicy.maxTotalMib !== undefined ? libraryLoadedPolicy.maxTotalMib : 20480)
        || libraryDraftMinFreeMib !== Number(libraryLoadedPolicy && libraryLoadedPolicy.minFreeMib !== undefined ? libraryLoadedPolicy.minFreeMib : 2048)
        || libraryDraftMinFreePercent !== Number(libraryLoadedPolicy && libraryLoadedPolicy.minFreePercent !== undefined ? libraryLoadedPolicy.minFreePercent : 5)
    )
    readonly property string libraryPolicyValidationText: {
        if (libraryDraftMaxFileMib < 1 || libraryDraftMaxAlbumMib < 1
                || libraryDraftMaxTotalMib < 1 || libraryDraftMinFreeMib < 1) {
            return qsTr("Size limits must be at least 1 MiB.")
        }
        if (libraryDraftMinFreePercent < 1 || libraryDraftMinFreePercent > 50) {
            return qsTr("Minimum free disk percentage must be between 1% and 50%.")
        }
        if (libraryDraftMaxFileMib > libraryDraftMaxAlbumMib) {
            return qsTr("Max file size cannot exceed max album size.")
        }
        if (libraryDraftMaxAlbumMib > libraryDraftMaxTotalMib) {
            return qsTr("Max album size cannot exceed total auto-cache budget.")
        }
        if (libraryDraftAutoPromote && !libraryDraftOriginDebrid && !libraryDraftOriginExternal) {
            return qsTr("Select at least one auto-promotion origin (Debrid or External).")
        }
        return ""
    }
    readonly property bool libraryPolicyValid: libraryPolicyValidationText.length === 0

    readonly property int libraryMigrationTotal: Number(libraryMigration && libraryMigration.total !== undefined ? libraryMigration.total : 0)
    readonly property int libraryMigrationPending: Number(libraryMigration && libraryMigration.pending !== undefined ? libraryMigration.pending : 0)
    readonly property int libraryMigrationImported: Number(libraryMigration && libraryMigration.imported !== undefined ? libraryMigration.imported : 0)
    readonly property int libraryMigrationDuplicate: Number(libraryMigration && libraryMigration.duplicate !== undefined ? libraryMigration.duplicate : 0)
    readonly property int libraryMigrationFailed: Number(libraryMigration && libraryMigration.failed !== undefined ? libraryMigration.failed : 0)
    readonly property bool libraryMigrationDone: !!(libraryMigration && libraryMigration.complete === true)
    readonly property bool libraryMigrationVisible: librarySupported
        && (libraryMigrationTotal > 0 || libraryMigrationPending > 0 || libraryBusy)
    readonly property int libraryMigrationPercent: libraryMigrationTotal > 0
        ? Math.max(0, Math.min(100, Math.round((libraryMigrationTotal - libraryMigrationPending) * 100 / libraryMigrationTotal)))
        : 0
    readonly property bool libraryLegacyRootExists: !!(libraryLegacyRoot && libraryLegacyRoot.exists === true)
    readonly property bool libraryLegacyRootEmpty: !!(libraryLegacyRoot && libraryLegacyRoot.empty === true)
    readonly property int libraryLegacyRootFiles: Number(
        libraryLegacyRoot && libraryLegacyRoot.file_count !== undefined ? libraryLegacyRoot.file_count : 0)
    readonly property string libraryLegacyRootPath: libraryLegacyRoot && libraryLegacyRoot.path
        ? String(libraryLegacyRoot.path) : ""
    readonly property bool libraryLegacyRootVisible: librarySupported
        && (libraryLegacyRootExists || libraryMigrationTotal > 0)
    readonly property bool libraryLegacyRootRetirable: librarySupported && libraryLegacyRootExists
        && libraryLegacyRootEmpty && libraryLegacyRoot && libraryLegacyRoot.removable === true
        && libraryMigrationPending === 0 && libraryMigrationTotal > 0

    signal openAddons()
    signal openKeyboardShortcuts()
    signal openEqualizer()
    signal openPairingWizard()
    signal openRecoveryDialog()
    signal openDiagnostics()
    signal openDebug()
    signal openMigrationWizardRequested()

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
    // UI Milestone 55: TrackSourceCache stats & selective clear.
    property int trackSourceCacheTotal: 0
    property var trackSourceCacheByKind: ({})
    property var trackSourceCacheProviders: []

    clip: true

    function refreshPlaybackSessionStatus() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        pendingPlaybackSessionReqId = coreBridge.callAsyncParams("playback.state.get", {})
    }

    signal openContinuityRequested()

    function loadIPPreference() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingIPPreferenceGetReqId = coreBridge.callAsyncParams("network.ip_preference.get", {})
    }

    function applyIPPreference(data) {
        ipPreference = data && data.ip_preference ? String(data.ip_preference) : "auto"
        ipFallback = !!(data && data.ip_fallback)
        ipListenFamilies = data && data.listen_families ? data.listen_families : []
        ipAnnounceFamilies = data && data.announce_families ? data.announce_families : []
        ipPreferenceSupported = true
        ipStatusMessage = ipFallback
            ? qsTr("Preferred family is unavailable; the daemon is using a fallback address.")
            : qsTr("Effective listen: %1 · announce: %2").arg(ipListenFamilies.join(", ")).arg(ipAnnounceFamilies.join(", "))
    }

    function saveIPPreference(preference) {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingIPPreferenceSetReqId = coreBridge.callAsyncParams("network.ip_preference.set", { preference: preference })
    }

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        pendingSettingsReqId = coreBridge.callAsyncParams("settings.get", {})
        refreshPlaybackSessionStatus()
        pendingStatsReqId = coreBridge.callAsyncParams("cache.stats", {})
        pendingTrackSourceStatsReqId = coreBridge.callAsyncParams("cache.trackSources.stats", {})
        pendingNetStateReqId = coreBridge.callAsyncParams("network.state.get", {})
        loadIPPreference()
        pendingAcoustidStatusReqId = coreBridge.callAsyncParams("acoustid.status", {})
        pendingScrobbleStatusReqId = coreBridge.callAsyncParams("scrobble.status", {})
        pendingBwGetReqId = coreBridge.callAsyncParams("network.bandwidth.get", {})
        pendingAlbumCacheStatusReqId = coreBridge.callAsyncParams("cache.album.status", {})
        refreshContinuityDevices()
        loadRemoteControl()
        coreBridge.fetchDaemonStatus()
        trackerSettings.load()
    }

    function refreshContinuityDevices() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingContinuityListReqId = coreBridge.callAsyncParams("continuity.list", { max_age_days: 30 })
    }

    function loadRemoteControl() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingRemoteControlReqId = coreBridge.callAsyncParams("remote.player.get", {})
    }

    function applyRemoteControlData(data) {
        if (!data || typeof data !== "object") return
        remoteControlEnabled = data.enabled === true
        remoteControlToasts = data.show_command_toasts === true
        remoteControlCapability = data.capability === true
        remoteControlCapabilityMessage = data.capability_message ? String(data.capability_message) : ""
        remoteControlConsents = data.consents && data.consents.length !== undefined ? data.consents : []
        var daemon = data.daemon && typeof data.daemon === "object" ? data.daemon : null
        remoteControlDaemonKnown = daemon !== null
        remoteControlConsoleEnabled = !!(daemon && daemon.console_enabled)
        remoteControlLanUrls = daemon && daemon.lan_urls && daemon.lan_urls.length !== undefined ? daemon.lan_urls : []
        remoteControlLanExposed = !!(daemon && daemon.lan_exposed)
        remoteControlTlsEnabled = !!(daemon && daemon.tls_enabled)
        remoteControlLoaded = true
    }

    function saveRemoteControlSettings() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingRemoteControlReqId = coreBridge.callAsyncParams("remote.player.set", {
            enabled: remoteControlEnabled,
            show_command_toasts: remoteControlToasts
        })
    }

    function revokeRemoteConsent(tokenId) {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingRemoteControlReqId = coreBridge.callAsyncParams("remote.player.consentRevoke", {
            token_id: String(tokenId)
        })
        loadRemoteControl()
    }

    function revokeAllRemoteConsents() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingRemoteControlReqId = coreBridge.callAsyncParams("remote.player.consentRevokeAll", {})
        loadRemoteControl()
    }

    function continuityDeviceName(deviceId) {
        for (var i = 0; i < continuityDevices.length; ++i) {
            var device = continuityDevices[i]
            if (device && String(device.device_id) === String(deviceId)) {
                var name = device.device_name ? String(device.device_name).trim() : ""
                if (name.length > 0) return name
            }
        }
        return qsTr("A device you removed")
    }

    function setContinuityNeverAsk(deviceId, never) {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingContinuityNeverAskReqId = coreBridge.callAsyncParams("continuity.setNeverAsk", {
            device_id: String(deviceId),
            never: !!never
        })
    }

    function applyContinuityListData(data) {
        if (!data) return
        continuityDevices = data.devices && data.devices.length !== undefined ? data.devices : []
        continuityNeverAskIds = data.never_ask_device_ids && data.never_ask_device_ids.length !== undefined
            ? data.never_ask_device_ids : []
    }

    function refreshAlbumCacheStatus() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingAlbumCacheStatusReqId = coreBridge.callAsyncParams("cache.album.status", {})
    }

    function applyAlbumCacheStatus(data) {
        if (!data || !data.items || data.items.length === undefined) {
            albumCacheSummary = ""
            return
        }
        var running = 0
        var queued = 0
        var failed = 0
        for (var i = 0; i < data.items.length; i++) {
            var state = data.items[i] && data.items[i].state ? String(data.items[i].state) : ""
            if (state === "running") {
                running++
            } else if (state === "queued") {
                queued++
            } else if (state === "error") {
                failed++
            }
        }
        if (running === 0 && queued === 0 && failed === 0) {
            albumCacheSummary = qsTr("Album cache: idle")
            return
        }
        var parts = []
        if (running > 0) parts.push(qsTr("%1 running").arg(running))
        if (queued > 0) parts.push(qsTr("%1 queued").arg(queued))
        if (failed > 0) parts.push(qsTr("%1 failed").arg(failed))
        albumCacheSummary = qsTr("Album cache: %1").arg(parts.join(", "))
    }

    // ---- Daemon storage (UI Milestone 11 P2 §8.6) ----
    // qmllint disable unqualified
    function loadOfflineDir() {
        if (!hasBridge || !coreBridge.coreConnected) return
        var requestId = coreBridge.callAsyncParams("offline.getDir", {})
        pendingOfflineDirReqId = requestId
        pendingOfflineDirAction = requestId.length > 0 ? "get" : ""
        offlineDirBusy = requestId.length > 0
    }

    function applyOfflineDirData(data) {
        offlineDirInfo = data || ({})
        offlineDirInput = data && data.path ? String(data.path) : ""
    }

    function validateOfflineDir() {
        if (!hasBridge || !coreBridge.coreConnected || offlineDirBusy) return
        if (offlineDirInput.trim().length === 0) return
        var requestId = coreBridge.callAsyncParams("offline.validateDir", {
            path: offlineDirInput.trim(),
            create_if_missing: true
        })
        pendingOfflineDirReqId = requestId
        pendingOfflineDirAction = requestId.length > 0 ? "validate" : ""
        offlineDirBusy = requestId.length > 0
    }

    function applyOfflineDir() {
        if (!hasBridge || !coreBridge.coreConnected || offlineDirBusy) return
        if (offlineDirInput.trim().length === 0) return
        var requestId = coreBridge.callAsyncParams("offline.setDir", {
            path: offlineDirInput.trim(),
            create_if_missing: true
        })
        pendingOfflineDirReqId = requestId
        pendingOfflineDirAction = requestId.length > 0 ? "set" : ""
        offlineDirBusy = requestId.length > 0
    }

    function resetOfflineDir() {
        if (!hasBridge || !coreBridge.coreConnected || offlineDirBusy) return
        var requestId = coreBridge.callAsyncParams("offline.resetDir", {})
        pendingOfflineDirReqId = requestId
        pendingOfflineDirAction = requestId.length > 0 ? "reset" : ""
        offlineDirBusy = requestId.length > 0
    }

    // ---- Unified content library (UI Milestone 27, SPEC §8) ----
    function libraryBytesToMib(value, fallbackMib) {
        var n = Number(value)
        if (!isFinite(n) || n <= 0) return fallbackMib
        return Math.max(1, Math.round(n / 1048576))
    }

    function normalizeLibraryPolicy(data) {
        var pol = (data && data.policy) ? data.policy : (data || ({}))
        var hasPolicyFields = !!(pol && (pol.auto_promote !== undefined
            || pol.auto_promote_origins !== undefined
            || pol.auto_promote_max_file_bytes !== undefined
            || pol.auto_promote_max_album_bytes !== undefined
            || pol.auto_promote_max_total_bytes !== undefined
            || pol.auto_promote_min_free_bytes !== undefined
            || pol.auto_promote_min_free_percent !== undefined))
        var originDebrid = true
        var originExternal = true
        if (hasPolicyFields) {
            var origins = pol.auto_promote_origins
            originDebrid = false
            originExternal = false
            if (origins && origins.length !== undefined && typeof origins !== "string") {
                for (var oi = 0; oi < origins.length; ++oi) {
                    var orig = String(origins[oi])
                    if (orig === "debrid") originDebrid = true
                    else if (orig === "external") originExternal = true
                }
            }
        }
        var rawPct = Number(pol && pol.auto_promote_min_free_percent !== undefined ? pol.auto_promote_min_free_percent : 0)
        var pct = (!isFinite(rawPct) || rawPct <= 0) ? 5 : Math.max(1, Math.min(50, Math.round(rawPct)))
        return {
            autoPromote: pol && pol.auto_promote !== undefined ? !!pol.auto_promote : true,
            originDebrid: originDebrid,
            originExternal: originExternal,
            maxFileMib: libraryBytesToMib(pol ? pol.auto_promote_max_file_bytes : 0, 2048),
            maxAlbumMib: libraryBytesToMib(pol ? pol.auto_promote_max_album_bytes : 0, 10240),
            maxTotalMib: libraryBytesToMib(pol ? pol.auto_promote_max_total_bytes : 0, 20480),
            minFreeMib: libraryBytesToMib(pol ? pol.auto_promote_min_free_bytes : 0, 2048),
            minFreePercent: pct,
            pinKind: pol && pol.auto_promote_pin_kind ? String(pol.auto_promote_pin_kind) : "auto_cache"
        }
    }

    function syncLibraryPolicyControls() {
        _syncingLibraryPolicy = true
        libraryDraftAutoPromote = !!(libraryLoadedPolicy && libraryLoadedPolicy.autoPromote)
        libraryDraftOriginDebrid = !!(libraryLoadedPolicy && libraryLoadedPolicy.originDebrid)
        libraryDraftOriginExternal = !!(libraryLoadedPolicy && libraryLoadedPolicy.originExternal)
        libraryDraftMaxFileMib = Number(libraryLoadedPolicy && libraryLoadedPolicy.maxFileMib !== undefined ? libraryLoadedPolicy.maxFileMib : 2048)
        libraryDraftMaxAlbumMib = Number(libraryLoadedPolicy && libraryLoadedPolicy.maxAlbumMib !== undefined ? libraryLoadedPolicy.maxAlbumMib : 10240)
        libraryDraftMaxTotalMib = Number(libraryLoadedPolicy && libraryLoadedPolicy.maxTotalMib !== undefined ? libraryLoadedPolicy.maxTotalMib : 20480)
        libraryDraftMinFreeMib = Number(libraryLoadedPolicy && libraryLoadedPolicy.minFreeMib !== undefined ? libraryLoadedPolicy.minFreeMib : 2048)
        libraryDraftMinFreePercent = Number(libraryLoadedPolicy && libraryLoadedPolicy.minFreePercent !== undefined ? libraryLoadedPolicy.minFreePercent : 5)
        libraryDraftPinKind = libraryLoadedPolicy && libraryLoadedPolicy.pinKind ? String(libraryLoadedPolicy.pinKind) : "auto_cache"
        if (typeof libraryAutoPromoteSwitch !== "undefined" && libraryAutoPromoteSwitch) {
            libraryAutoPromoteSwitch.checked = libraryDraftAutoPromote
        }
        if (typeof libraryOriginDebridCheck !== "undefined" && libraryOriginDebridCheck) {
            libraryOriginDebridCheck.checked = libraryDraftOriginDebrid
        }
        if (typeof libraryOriginExternalCheck !== "undefined" && libraryOriginExternalCheck) {
            libraryOriginExternalCheck.checked = libraryDraftOriginExternal
        }
        if (typeof libraryPolicyMaxFileMibSpin !== "undefined" && libraryPolicyMaxFileMibSpin) {
            libraryPolicyMaxFileMibSpin.value = libraryDraftMaxFileMib
        }
        if (typeof libraryPolicyMaxAlbumMibSpin !== "undefined" && libraryPolicyMaxAlbumMibSpin) {
            libraryPolicyMaxAlbumMibSpin.value = libraryDraftMaxAlbumMib
        }
        if (typeof libraryPolicyMaxTotalMibSpin !== "undefined" && libraryPolicyMaxTotalMibSpin) {
            libraryPolicyMaxTotalMibSpin.value = libraryDraftMaxTotalMib
        }
        if (typeof libraryPolicyMinFreeMibSpin !== "undefined" && libraryPolicyMinFreeMibSpin) {
            libraryPolicyMinFreeMibSpin.value = libraryDraftMinFreeMib
        }
        if (typeof libraryPolicyMinFreePercentSpin !== "undefined" && libraryPolicyMinFreePercentSpin) {
            libraryPolicyMinFreePercentSpin.value = libraryDraftMinFreePercent
        }
        _syncingLibraryPolicy = false
    }

    function loadLibraryConfig() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy) return
        libraryLoading = true
        reqLibraryConfigId = coreBridge.callAsyncParams("library.config", {})
        reqLibraryPromotionDiagId = coreBridge.callAsyncParams("diagnostics.get", {
            connections_limit: 1,
            trackers_limit: 1
        })
        loadLibraryMirrorStatus()
        if (reqLibraryConfigId.length === 0) libraryLoading = false
    }

    function loadLibraryMirrorStatus() {
        if (!hasBridge || !coreBridge.coreConnected) return
        libraryMirrorLoading = true
        reqLibraryMirrorStatusId = coreBridge.callAsyncParams("library.mirror.status", {})
        if (reqLibraryMirrorStatusId.length === 0) libraryMirrorLoading = false
    }

    function applyLibraryMirrorStatus(data) {
        var st = data || ({})
        libraryMirrorStatus = st
        libraryMirrorLoaded = true
        libraryMirrorLoading = false
        libraryMirrorLocalDaemon = st.local_daemon !== undefined ? !!st.local_daemon : true
        libraryMirrorDaemonConnected = !!st.daemon_connected
        var nextEnabled = !!st.enabled
        libraryMirrorActive = st.mirror_active !== undefined ? !!st.mirror_active : (!libraryMirrorLocalDaemon && nextEnabled)
        var previousDir = libraryMirrorDir
        var previousOverride = libraryMirrorDirOverride
        libraryMirrorDir = st.dir ? String(st.dir) : ""
        libraryMirrorDefaultDir = st.default_dir ? String(st.default_dir) : ""
        libraryMirrorDirOverride = st.dir_override ? String(st.dir_override) : ""
        var minBytes = Number(st.min_max_bytes || 268435456)
        libraryMirrorMinMaxBytes = (isFinite(minBytes) && minBytes >= 268435456) ? minBytes : 268435456
        var maxBytes = Number(st.max_bytes || 0)
        libraryMirrorMaxBytes = (isFinite(maxBytes) && maxBytes > 0) ? maxBytes : 0
        var statsObj = st.stats ? st.stats : ({})
        libraryMirrorStats = statsObj
        var minMib = Math.max(256, Math.round(libraryMirrorMinMaxBytes / 1048576))
        var effectiveMaxBytes = libraryMirrorMaxBytes > 0 ? libraryMirrorMaxBytes : Number(statsObj.max_bytes || 0)
        var maxMib = effectiveMaxBytes > 0 ? Math.max(minMib, Math.round(effectiveMaxBytes / 1048576)) : minMib
        _syncingMirrorControls = true
        libraryMirrorEnabled = nextEnabled
        if (libraryMirrorDirInput.length === 0 || libraryMirrorDirInput === previousDir || libraryMirrorDirInput === previousOverride) {
            libraryMirrorDirInput = libraryMirrorDirOverride.length > 0 ? libraryMirrorDirOverride : libraryMirrorDir
        }
        libraryMirrorMaxMibInput = maxMib
        _syncingMirrorControls = false
    }

    function applyLibraryConfig(data) {
        libraryConfig = data || ({})
        libraryLoaded = true
        libraryConnected = !!(data && data.connected)
        librarySupported = !(data && data.supported === false)
        libraryActiveDir = data && data.active_library_dir ? String(data.active_library_dir) : ""
        var configured = data && data.library_dir ? String(data.library_dir) : ""
        if (configured.length === 0) configured = libraryActiveDir
        var previousConfigured = libraryConfiguredDir
        libraryConfiguredDir = configured
        if (libraryFolderInput.length === 0 || libraryFolderInput === previousConfigured) {
            libraryFolderInput = configured
        }
        libraryRestartRequired = !!(data && data.restart_required)
        libraryStats = data && data.stats ? data.stats : ({})
        libraryMigration = data && data.migration ? data.migration : ({})
        libraryLegacyRoot = data && data.legacy_root ? data.legacy_root : ({})
        libraryPolicySupported = !!(data && data.policy_supported)
        libraryPolicyMessage = data && data.policy_message ? String(data.policy_message) : ""
        libraryPolicyRestartRequired = !!(data && data.policy_restart_required)
        var polSource = (data && data.policy) ? data.policy : (data || ({}))
        var budgetBytes = Number(data && data.auto_cache_max_total_bytes !== undefined
            ? data.auto_cache_max_total_bytes
            : (polSource && polSource.auto_promote_max_total_bytes !== undefined ? polSource.auto_promote_max_total_bytes : 0))
        libraryAutoCacheMaxTotalBytes = (isFinite(budgetBytes) && budgetBytes > 0) ? budgetBytes : 0
        libraryAutoCacheBudgetAuthority = data && data.auto_cache_budget_authority
            ? String(data.auto_cache_budget_authority) : ""
        libraryLoadedPolicy = normalizeLibraryPolicy(data)
        syncLibraryPolicyControls()
        if (data && data.mirror) {
            applyLibraryMirrorStatus(data.mirror)
        } else if (data && data.local_daemon !== undefined) {
            libraryMirrorLocalDaemon = !!data.local_daemon
            libraryMirrorActive = !libraryMirrorLocalDaemon && libraryMirrorEnabled
        }
        libraryLoading = false
    }

    function applyLibraryPromotionDiagnostics(data) {
        libraryPromotionLoaded = true
        libraryPromotionSupported = !!(data && data.library_promotion_supported && data.library_promotion)
        libraryPromotionTelemetry = (libraryPromotionSupported && data && data.library_promotion)
            ? data.library_promotion
            : ({})
    }

    function formatPromotionReasonCounts(entries) {
        if (!entries || entries.length === undefined || typeof entries === "string" || entries.length === 0) {
            return qsTr("None")
        }
        var items = []
        for (var i = 0; i < entries.length; ++i) {
            var item = entries[i]
            if (!item) continue
            var reason = item.reason ? String(item.reason) : ""
            if (reason.length === 0) continue
            items.push({ reason: reason, count: Number(item.count || 0) })
        }
        if (items.length === 0) {
            return qsTr("None")
        }
        items.sort(function(a, b) {
            return a.reason < b.reason ? -1 : (a.reason > b.reason ? 1 : 0)
        })
        var parts = []
        for (var j = 0; j < items.length; ++j) {
            parts.push(items[j].reason + ": " + items[j].count)
        }
        return parts.join(", ")
    }

    function applyLibraryFolder() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy) return
        var target = libraryFolderInput.trim()
        if (target.length === 0 || target === libraryConfiguredDir) return
        libraryBusy = true
        librarySetConfigMode = "folder"
        reqLibrarySetConfigId = coreBridge.callAsyncParams("library.setConfig", { library_dir: target })
        if (reqLibrarySetConfigId.length === 0) {
            libraryBusy = false
            librarySetConfigMode = ""
        }
    }

    function applyLibraryPolicy() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy || !libraryPolicySupported || !libraryPolicyValid) return
        var origins = []
        if (libraryDraftOriginDebrid) origins.push("debrid")
        if (libraryDraftOriginExternal) origins.push("external")
        libraryBusy = true
        librarySetConfigMode = "policy"
        reqLibrarySetConfigId = coreBridge.callAsyncParams("library.setConfig", {
            policy: {
                auto_promote: libraryDraftAutoPromote,
                auto_promote_origins: origins,
                auto_promote_max_file_bytes: Number(libraryDraftMaxFileMib) * 1048576,
                auto_promote_max_album_bytes: Number(libraryDraftMaxAlbumMib) * 1048576,
                auto_promote_max_total_bytes: Number(libraryDraftMaxTotalMib) * 1048576,
                auto_promote_min_free_bytes: Number(libraryDraftMinFreeMib) * 1048576,
                auto_promote_min_free_percent: Number(libraryDraftMinFreePercent),
                auto_promote_pin_kind: libraryDraftPinKind || "auto_cache"
            }
        })
        if (reqLibrarySetConfigId.length === 0) {
            libraryBusy = false
            librarySetConfigMode = ""
        }
    }

    function resetLibraryPolicyDraft() {
        syncLibraryPolicyControls()
    }

    function importLegacyFiles() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy) return
        libraryBusy = true
        reqLibraryImportId = coreBridge.callAsyncParams("library.importLegacy", { batch_size: 50 })
        if (reqLibraryImportId.length === 0) libraryBusy = false
    }

    function cleanupLegacyDuplicates() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy) return
        libraryBusy = true
        reqLibraryCleanupId = coreBridge.callAsyncParams("library.cleanupLegacy", { confirm: true })
        if (reqLibraryCleanupId.length === 0) libraryBusy = false
    }

    // UI M27.1: the empty legacy folder is only ever removed after an explicit
    // confirmation; nothing here runs automatically.
    function openLegacyRootFolder() {
        if (!hasBridge || !coreBridge.coreConnected || libraryLegacyRootPath.length === 0) return
        coreBridge.openLocalPath(libraryLegacyRootPath)
    }

    function requestRemoveLegacyRoot() {
        if (!hasBridge || !coreBridge.coreConnected || libraryBusy || !libraryLegacyRootRetirable) return
        legacyRootConfirmVisible = true
        libraryRemoveLegacyRootDialog.open()
    }

    function confirmRemoveLegacyRoot() {
        if (!hasBridge || !coreBridge.coreConnected) return
        legacyRootConfirmVisible = false
        libraryRemoveLegacyRootDialog.close()
        libraryBusy = true
        reqRemoveLegacyRootId = coreBridge.callAsyncParams("library.removeLegacyRoot", {
            confirm: true,
            path: libraryLegacyRootPath
        })
        if (reqRemoveLegacyRootId.length === 0) libraryBusy = false
    }

    function cancelRemoveLegacyRoot() {
        legacyRootConfirmVisible = false
        libraryRemoveLegacyRootDialog.close()
    }

    function libraryFmtBytes(value) {
        return storageFmtBytes(value)
    }

    function setMirrorEnabled(enabled) {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        libraryMirrorBusy = true
        reqLibraryMirrorSetConfigId = coreBridge.callAsyncParams("library.mirror.setConfig", { enabled: !!enabled })
        if (reqLibraryMirrorSetConfigId.length === 0) libraryMirrorBusy = false
    }

    function applyMirrorDir() {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        var target = libraryMirrorDirInput.trim()
        if (target.length === 0) return
        libraryMirrorBusy = true
        reqLibraryMirrorSetConfigId = coreBridge.callAsyncParams("library.mirror.setConfig", { dir: target })
        if (reqLibraryMirrorSetConfigId.length === 0) libraryMirrorBusy = false
    }

    function resetMirrorDir() {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        libraryMirrorBusy = true
        reqLibraryMirrorSetConfigId = coreBridge.callAsyncParams("library.mirror.setConfig", { dir: "" })
        if (reqLibraryMirrorSetConfigId.length === 0) libraryMirrorBusy = false
    }

    function applyMirrorMaxBytes() {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        var minMib = Math.max(256, Math.round(libraryMirrorMinMaxBytes / 1048576))
        var mib = Math.max(minMib, Number(libraryMirrorMaxMibInput || minMib))
        libraryMirrorBusy = true
        reqLibraryMirrorSetConfigId = coreBridge.callAsyncParams("library.mirror.setConfig", {
            max_bytes: mib * 1048576
        })
        if (reqLibraryMirrorSetConfigId.length === 0) libraryMirrorBusy = false
    }

    function reconcileLibraryMirror() {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        libraryMirrorBusy = true
        reqLibraryMirrorReconcileId = coreBridge.callAsyncParams("library.mirror.reconcile", {
            dry_run: false,
            verify_hashes: true
        })
        if (reqLibraryMirrorReconcileId.length === 0) libraryMirrorBusy = false
    }

    function evictLibraryMirror() {
        if (!hasBridge || !coreBridge.coreConnected || libraryMirrorBusy) return
        libraryMirrorBusy = true
        reqLibraryMirrorEvictId = coreBridge.callAsyncParams("library.mirror.evict", {
            evict_all_cache: true
        })
        if (reqLibraryMirrorEvictId.length === 0) libraryMirrorBusy = false
    }

    function loadStorageConfig() {
        if (!hasBridge || !coreBridge.coreConnected || !storageSupported) return
        reqStorageGetId = coreBridge.callAsyncParams("storage.get", {})
    }

    function storageInputFor(kind) {
        return kind === "CACHE_DIR" ? storageCacheInput : storagePoolInput
    }

    function storagePathKey(kind) {
        return kind === "CACHE_DIR" ? "cache_dir" : "pool_dir"
    }

    function storageResetTarget(kind) {
        return kind === "CACHE_DIR" ? "cache" : "pool"
    }

    function startStorageValidate(kind, forApply) {
        if (!hasBridge || !coreBridge.coreConnected || storageBusy) return
        const params = {}
        params[storagePathKey(kind)] = storageInputFor(kind).trim()
        params.create_if_missing = true
        storagePendingTarget = kind
        storageValidatingForApply = !!forApply
        if (forApply) {
            storagePendingAction = "set"
            storagePendingWarnings = []
        }
        storageBusy = true
        reqStorageValidateId = coreBridge.callAsyncParams("storage.validate", params)
    }

    function beginStorageApply(kind) {
        startStorageValidate(kind, true)
    }

    function beginStorageApplyPool() {
        beginStorageApply("POOL_DIR")
    }

    function beginStorageApplyCache() {
        beginStorageApply("CACHE_DIR")
    }

    function beginStorageReset(kind) {
        if (!hasBridge || !coreBridge.coreConnected || storageBusy || !storageMutationAllowed) return
        storagePendingTarget = kind
        storagePendingAction = "reset"
        storagePendingWarnings = []
        storageValidateResult = ({})
        storageApplyConfirmVisible = true
        storageApplyConfirmDialog.open()
    }

    function beginStorageResetPool() {
        beginStorageReset("POOL_DIR")
    }

    function beginStorageResetCache() {
        beginStorageReset("CACHE_DIR")
    }

    function confirmStorageApply() {
        if (!hasBridge || !coreBridge.coreConnected || !storageMutationAllowed) return
        if (storagePendingAction === "reset") {
            storageBusy = true
            reqStorageResetId = coreBridge.callAsyncParams("storage.reset", {
                targets: [storageResetTarget(storagePendingTarget)]
            })
        } else if (storagePendingAction === "set") {
            const params = { create_if_missing: true }
            params[storagePathKey(storagePendingTarget)] = storageInputFor(storagePendingTarget).trim()
            storageBusy = true
            reqStorageSetId = coreBridge.callAsyncParams("storage.set", params)
        }
        storageApplyConfirmVisible = false
        storageApplyConfirmDialog.close()
    }

    function cancelStorageApply() {
        storageApplyConfirmVisible = false
        storageApplyConfirmDialog.close()
        storageBusy = false
    }

    function applyStorageConfig(data) {
        if (!data) return
        storageConfig = data
        storageRestartRequired = !!data.restart_required
        storageMutationAllowed = data.mutation_allowed !== false && data.local_daemon !== false
        storageBlockedReason = data.mutation_blocked_reason ? String(data.mutation_blocked_reason) : ""
        storagePoolInput = data.configured_pool_dir
            ? String(data.configured_pool_dir)
            : (data.pool && data.pool.path ? String(data.pool.path) : "")
        storageCacheInput = data.configured_cache_dir
            ? String(data.configured_cache_dir)
            : (data.cache && data.cache.path ? String(data.cache.path) : "")
        storageLoaded = true
    }

    function storageFmtBytes(value) {
        const n = Number(value || 0)
        if (hasBridge) return coreBridge.formatBytes(n)
        return String(n) + " B"
    }
    // qmllint enable unqualified

    function formatBandwidthRate(bps) {
        var n = Number(bps || 0)
        if (n <= 0) return qsTr("Unlimited")
        if (hasBridge) return coreBridge.formatBytes(n) + "/s"
        return Math.round(n / 1024) + " KiB/s"
    }

    function parseHHMMToMinutes(str) {
        var parts = String(str || "").trim().split(":")
        if (parts.length !== 2) return -1
        var h = parseInt(parts[0], 10)
        var m = parseInt(parts[1], 10)
        if (isNaN(h) || isNaN(m) || h < 0 || h > 23 || m < 0 || m > 59) return -1
        return h * 60 + m
    }

    function isWindowOvernight(startStr, endStr) {
        var s = parseHHMMToMinutes(startStr)
        var e = parseHHMMToMinutes(endStr)
        return s >= 0 && e >= 0 && s > e
    }

    function applyBandwidthPolicyData(data) {
        if (!data || !data.policy) return
        var p = data.policy
        bwUploadKib = Math.round(Number(p.upload_bps || 0) / 1024)
        bwDownloadKib = Math.round(Number(p.download_bps || 0) / 1024)
        bwEffectiveUploadBps = Number(p.effective_upload_bps || 0)
        bwEffectiveDownloadBps = Number(p.effective_download_bps || 0)
        bwActiveWindowLabel = p.active_window_label || "global"
        var list = []
        var rawSched = p.schedules || []
        for (var i = 0; i < rawSched.length; ++i) {
            var w = rawSched[i]
            list.push({
                label: w.label || "",
                days_of_week: (w.days_of_week || []).slice(),
                start_hhmm: w.start_hhmm || "09:00",
                end_hhmm: w.end_hhmm || "18:00",
                use_utc: !!w.use_utc,
                upload_kib: Math.round(Number(w.upload_bps || 0) / 1024),
                download_kib: Math.round(Number(w.download_bps || 0) / 1024)
            })
        }
        bwSchedules = list
    }

    function addBandwidthSchedule(isOvernightPreset) {
        var copy = bwSchedules.slice()
        if (isOvernightPreset) {
            copy.push({
                label: qsTr("Overnight"),
                days_of_week: [],
                start_hhmm: "23:00",
                end_hhmm: "06:00",
                use_utc: false,
                upload_kib: 0,
                download_kib: 0
            })
        } else {
            copy.push({
                label: qsTr("Work Hours"),
                days_of_week: [1, 2, 3, 4, 5],
                start_hhmm: "09:00",
                end_hhmm: "18:00",
                use_utc: false,
                upload_kib: 128,
                download_kib: 512
            })
        }
        bwSchedules = copy
    }

    function removeBandwidthSchedule(idx) {
        if (idx < 0 || idx >= bwSchedules.length) return
        var copy = bwSchedules.slice()
        copy.splice(idx, 1)
        bwSchedules = copy
    }

    function updateBandwidthScheduleField(idx, field, val) {
        if (idx < 0 || idx >= bwSchedules.length) return
        var copy = bwSchedules.slice()
        var item = Object.assign({}, copy[idx])
        item[field] = val
        copy[idx] = item
        bwSchedules = copy
    }

    function toggleBandwidthScheduleDay(idx, dayNum) {
        if (idx < 0 || idx >= bwSchedules.length) return
        var copy = bwSchedules.slice()
        var item = Object.assign({}, copy[idx])
        var days = (item.days_of_week || []).slice()
        var pos = days.indexOf(dayNum)
        if (pos >= 0) {
            days.splice(pos, 1)
        } else {
            days.push(dayNum)
            days.sort(function(a, b) { return a - b })
        }
        item.days_of_week = days
        copy[idx] = item
        bwSchedules = copy
    }

    function saveBandwidthPolicy() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (!coreBridge.daemonConnected) {
            statusMessage = qsTr("Connect to peerpolisd before applying bandwidth limits.")
            statusIsError = true
            return
        }
        if (bwUploadKib > 0 && bwUploadKib < 16) {
            statusMessage = qsTr("Public Reciprocity Floor: non-zero Upload Cap must be at least 16 KiB/s (or 0 for Unlimited).")
            statusIsError = true
            return
        }
        var schedulesPayload = []
        for (var i = 0; i < bwSchedules.length; ++i) {
            var w = bwSchedules[i]
            if (w.upload_kib > 0 && w.upload_kib < 16) {
                statusMessage = qsTr("Schedule #%1 upload cap must be 0 (Unlimited) or >= 16 KiB/s.").arg(i + 1)
                statusIsError = true
                return
            }
            schedulesPayload.push({
                label: String(w.label || "").trim(),
                days_of_week: w.days_of_week || [],
                start_hhmm: String(w.start_hhmm || "").trim(),
                end_hhmm: String(w.end_hhmm || "").trim(),
                use_utc: !!w.use_utc,
                upload_bps: Math.max(0, Number(w.upload_kib || 0)) * 1024,
                download_bps: Math.max(0, Number(w.download_kib || 0)) * 1024
            })
        }
        bwSaving = true
        statusMessage = qsTr("Applying bandwidth policy to peerpolisd...")
        statusIsError = false
        pendingBwSetReqId = coreBridge.callAsyncParams("network.bandwidth.set", {
            policy: {
                upload_bps: Math.max(0, Number(bwUploadKib || 0)) * 1024,
                download_bps: Math.max(0, Number(bwDownloadKib || 0)) * 1024,
                schedules: schedulesPayload
            }
        })
    }

    function updateSimulatedNetwork(connType, charging) {
        simConnectionType = connType
        simIsCharging = charging
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingNetStateReqId = coreBridge.callAsyncParams("network.state.update", {
            connection_type: connType,
            is_charging: charging
        })
    }

    function setOfflineMode(forced) {
        offlineModeForced = forced
        if (!hasBridge || !coreBridge.coreConnected) return
        coreBridge.callAsyncParams("offline.setMode", {
            offline_mode_forced: forced
        })
    }

    function flushScrobbleQueue() {
        if (!hasBridge || !coreBridge.coreConnected) return
        statusMessage = qsTr("Flushing pending scrobble queue...")
        statusIsError = false
        pendingScrobbleFlushReqId = coreBridge.callAsyncParams("scrobble.flush", {})
    }

    // ----- UI M79: scrobbling authorization (browser flow + secret store) -----

    function refreshScrobbleStatus() {
        if (!hasBridge || !coreBridge.coreConnected) return
        pendingScrobbleStatusReqId = coreBridge.callAsyncParams("scrobble.status", {})
    }

    function applyScrobbleStatus(data) {
        if (!data) return
        var queue = data.queue || ({})
        scrobblePendingCount = Number(queue.pending_count || 0)
        scrobbleSentCount = Number(queue.sent_count || 0)
        scrobbleFailedCount = Number(queue.failed_count || 0)
        scrobbleLbEnabled = !!data.listenbrainz_enabled
        scrobbleLbConfigured = !!(data.listenbrainz && data.listenbrainz.configured)
        scrobbleLbHint = (data.listenbrainz && data.listenbrainz.token_hint) ? String(data.listenbrainz.token_hint) : ""
        scrobbleLfmEnabled = !!data.lastfm_enabled
        var lfm = data.lastfm || ({})
        scrobbleLfmConfigured = !!lfm.configured
        scrobbleLfmState = lfm.state ? String(lfm.state) : "disconnected"
        scrobbleLfmAccount = lfm.account ? String(lfm.account) : ""
        var cred = lfm.credential || ({})
        scrobbleLfmCredentialSource = cred.source ? String(cred.source) : "none"
        scrobbleLfmCredentialState = cred.state ? String(cred.state) : "missing"
        scrobbleLfmKeyHint = cred.key_hint ? String(cred.key_hint) : ""
        var flow = lfm.auth_flow || ({})
        scrobbleAuthPending = !!flow.pending
        scrobbleAuthFlowId = flow.flow_id ? String(flow.flow_id) : ""
        scrobbleAuthExpiresAt = Number(flow.expires_at || 0)
        var keyring = data.keyring || ({})
        scrobbleKeyringBackend = keyring.backend ? String(keyring.backend) : "unsupported"
        scrobbleKeyringAvailable = !!keyring.available
        scrobbleFileFallbackConsent = !!keyring.file_fallback_consent
        updateScrobbleCountdown()
    }

    function updateScrobbleCountdown() {
        if (!scrobbleWaiting || scrobbleAuthExpiresAt <= 0) {
            scrobbleAuthRemainingSec = 0
            return
        }
        var remaining = Math.floor(scrobbleAuthExpiresAt - Date.now() / 1000)
        scrobbleAuthRemainingSec = remaining > 0 ? remaining : 0
    }

    function scrobbleCountdownText() {
        var total = scrobbleAuthRemainingSec
        if (total <= 0) return qsTr("time is up — start over")
        var minutes = Math.floor(total / 60)
        var seconds = total % 60
        return (seconds < 10 ? minutes + ":0" + seconds : minutes + ":" + seconds)
    }

    function scrobbleStorageLabel() {
        switch (scrobbleKeyringBackend) {
        case "secret_service": return qsTr("system keyring (Secret Service)")
        case "windows_credential_manager": return qsTr("Windows Credential Manager")
        case "macos_keychain": return qsTr("macOS Keychain")
        case "file": return qsTr("local 0600 file")
        case "memory": return qsTr("in-memory (tests only)")
        default: return qsTr("unavailable")
        }
    }

    function scrobbleStateExplanation() {
        switch (scrobbleLfmState) {
        case "connected":
            return scrobbleLfmEnabled
                ? qsTr("Scrobbles are queued on this device and sent when online.")
                : qsTr("Authorized, but Last.fm scrobbling is turned off. Turn it on to send plays.")
        case "pending":
            return qsTr("Waiting for you to authorize in the browser. The page must show this app's name, and Last.fm must still be logged in as the account you want.")
        case "expired":
            return qsTr("Last.fm no longer accepts this session (it was revoked elsewhere or expired). Reconnect to resume; queued plays are kept.")
        case "suspended":
            return qsTr("Last.fm suspended this build's application credential. Scrobbling is paused and your queue is kept.")
        case "invalid":
            return qsTr("Last.fm rejected this build's application credential. Scrobbling is paused and your queue is kept.")
        case "credential_missing":
            return qsTr("This build has no Last.fm application credential, so browser sign-in is unavailable. Connect with your own API key, or use ListenBrainz.")
        case "keyring_unavailable":
            return qsTr("No system keyring is available, so a session cannot be stored safely yet.")
        default:
            return qsTr("Authorize once in your browser. PeerPolis Music never sees your Last.fm password.")
        }
    }

    function scrobbleAuthErrorText(errorText) {
        var code = hasBridge ? String(coreBridge.lastErrorCode || "") : ""
        switch (code) {
        case "scrobble_app_credential_missing":
            return qsTr("This build has no Last.fm application credential. Use your own API key or ListenBrainz.")
        case "scrobble_keyring_unavailable":
            return qsTr("No secure storage available. Enable the local file fallback or install a system keyring.")
        case "scrobble_provider_unsupported":
            return qsTr("This provider does not use browser sign-in.")
        default:
            return errorText ? errorText : qsTr("Last.fm connection failed.")
        }
    }

    function beginScrobbleAuth() {
        if (!hasBridge || !coreBridge.coreConnected || scrobbleAuthBusy) return
        scrobbleAuthBusy = true
        scrobbleAuthError = ""
        pendingScrobbleAuthBeginReqId = coreBridge.callAsyncParams("scrobble.auth.begin", { provider: "lastfm" })
    }

    function completeScrobbleAuth() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (scrobbleAuthFlowId.length === 0) return
        if (pendingScrobbleAuthCompleteReqId.length > 0) return
        pendingScrobbleAuthCompleteReqId = coreBridge.callAsyncParams("scrobble.auth.complete", {
            flow_id: scrobbleAuthFlowId
        })
    }

    function cancelScrobbleAuth() {
        if (!hasBridge || !coreBridge.coreConnected) {
            scrobbleAuthPending = false
            scrobbleAuthFlowId = ""
            return
        }
        pendingScrobbleAuthCancelReqId = coreBridge.callAsyncParams("scrobble.auth.cancel", {
            flow_id: scrobbleAuthFlowId
        })
    }

    function disconnectScrobbling(provider, purgeQueue, forgetUserCredential) {
        if (!hasBridge || !coreBridge.coreConnected) return
        scrobbleAuthBusy = true
        pendingScrobbleDisconnectReqId = coreBridge.callAsyncParams("scrobble.auth.disconnect", {
            provider: provider,
            purge_queue: !!purgeQueue,
            forget_user_credential: !!forgetUserCredential
        })
    }

    function saveListenBrainzToken() {
        if (!hasBridge || !coreBridge.coreConnected) return
        var token = String(scrobbleLbTokenDraft || "").trim()
        if (token.length === 0) {
            statusMessage = qsTr("Paste your ListenBrainz user token first.")
            statusIsError = true
            return
        }
        scrobbleAuthBusy = true
        pendingScrobbleTokenReqId = coreBridge.callAsyncParams("scrobble.auth.setToken", {
            provider: "listenbrainz",
            token: token
        })
    }

    function clearListenBrainzToken() {
        if (!hasBridge || !coreBridge.coreConnected) return
        scrobbleLbTokenDraft = ""
        pendingScrobbleTokenReqId = coreBridge.callAsyncParams("scrobble.auth.clearToken", {
            provider: "listenbrainz"
        })
    }

    function purgeScrobbleQueue() {
        if (!hasBridge || !coreBridge.coreConnected) return
        // Destructive: the first click arms the action, the second deletes.
        if (!scrobblePurgeArmed) {
            scrobblePurgeArmed = true
            statusMessage = qsTr("Press Delete Local Queue again to remove the local scrobble history.")
            statusIsError = true
            return
        }
        scrobblePurgeArmed = false
        pendingScrobblePurgeReqId = coreBridge.callAsyncParams("scrobble.queue.purge", {})
    }

    function saveLastFMUserCredential() {
        if (!hasBridge || !coreBridge.coreConnected) return
        var apiKey = String(scrobbleByoApiKey || "").trim()
        var apiSecret = String(scrobbleByoApiSecret || "").trim()
        if (apiKey.length !== 32 || apiSecret.length !== 32) {
            statusMessage = qsTr("A Last.fm API key and secret are both 32 hexadecimal characters.")
            statusIsError = true
            return
        }
        pendingScrobbleUserKeyReqId = coreBridge.callAsyncParams("scrobble.auth.setUserCredential", {
            provider: "lastfm",
            api_key: apiKey,
            api_secret: apiSecret
        })
    }

    function clearLastFMUserCredential() {
        if (!hasBridge || !coreBridge.coreConnected) return
        scrobbleByoApiKey = ""
        scrobbleByoApiSecret = ""
        pendingScrobbleUserKeyReqId = coreBridge.callAsyncParams("scrobble.auth.clearUserCredential", {
            provider: "lastfm"
        })
    }

    function enableFileFallback() {
        scrobbleAllowFileFallback = true
        saveSettings()
    }

    function defaultSourceOrder() {
        return ["archive", "debrid_cached", "peerpolis_groups", "public_swarm", "youtube_music"]
    }

    function normalizeSourceOrder(order) {
        var defaults = defaultSourceOrder()
        var out = []
        var seen = ({})
        if (order && order.length !== undefined) {
            for (var i = 0; i < order.length; ++i) {
                var k = String(order[i] || "").trim().toLowerCase()
                if (defaults.indexOf(k) < 0 || seen[k]) continue
                seen[k] = true
                out.push(k)
            }
        }
        for (var j = 0; j < defaults.length; ++j) {
            if (!seen[defaults[j]]) out.push(defaults[j])
        }
        return out
    }

    function sourceOrderMeta(kind) {
        switch (String(kind || "")) {
        case "archive":
            return {
                title: qsTr("Internet Archive"),
                subtitle: qsTr("Public audio releases and lossless items from archive.org")
            }
        case "debrid_cached":
            return {
                title: qsTr("Debrid Cached"),
                subtitle: qsTr("Instant-cached releases and ready jobs on your Debrid providers")
            }
        case "peerpolis_groups":
            return {
                title: qsTr("PeerPolis Groups"),
                subtitle: qsTr("Joined private, dyadic, and public group swarms")
            }
        case "public_swarm":
            return {
                title: qsTr("Public Swarm"),
                subtitle: qsTr("Uncached external torrents and public P2P swarms")
            }
        case "youtube_music":
            return {
                title: qsTr("YouTube Music"),
                subtitle: qsTr("Audio fallback extracted and cached by peerpolisd via yt-dlp")
            }
        default:
            return { title: String(kind || ""), subtitle: "" }
        }
    }

    function sourceOrderSummaryText() {
        var list = normalizeSourceOrder(sourceOrder)
        var names = [qsTr("Local")]
        for (var i = 0; i < list.length; ++i) {
            names.push(sourceOrderMeta(list[i]).title)
        }
        return qsTr("Active order: %1").arg(names.join(" → "))
    }

    function moveSourceOrder(index, delta) {
        var next = normalizeSourceOrder(sourceOrder).slice(0)
        var target = index + delta
        if (index < 0 || index >= next.length || target < 0 || target >= next.length) return
        var tmp = next[index]
        next[index] = next[target]
        next[target] = tmp
        sourceOrder = next
        saveSettings()
    }

    function resetSourceOrder() {
        sourceOrder = defaultSourceOrder()
        saveSettings()
    }

    function resetSourceBudgets() {
        albumSourceBudgetSec = 45
        trackSourceBudgetSec = 10
        saveSettings()
    }

    function loadYouTubeConfig() {
        if (!hasBridge || !coreBridge.coreConnected || !youtubeSupported) return
        if (pendingYouTubeConfigGetReqId.length === 0) {
            pendingYouTubeConfigGetReqId = coreBridge.callAsyncParams("youtube.config.get", {})
        }
    }

    function setYouTubePreferredFormat(formatPref) {
        if (!hasBridge || !coreBridge.coreConnected || !youtubeSupported) return
        var normalized = String(formatPref || "").toLowerCase() === "m4a" ? "m4a" : "opus"
        youtubePreferredFormat = normalized
        statusMessage = qsTr("Saving YouTube Music audio format...")
        statusIsError = false
        pendingYouTubeConfigSetReqId = coreBridge.callAsyncParams("youtube.config.set", {
            preferred_format: normalized
        })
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
            cast: {
                chromecast_enabled: chromecastEnabled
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
                speed: playbackSpeed,
                silence_skip: silenceSkip,
                pause_on_mute: pauseOnMute,
                replaygain_mode: replayGainMode,
                replaygain_preamp_db: replayGainPreampDb,
                replaygain_prevent_clipping: replayGainPreventClipping,
                prefetch_enabled: playbackPrefetchEnabled,
                prefetch_tier4: playbackPrefetchTier4,
                warm_on_album_view: playbackWarmOnAlbumView,
                prefer_debrid_over_swarm: playbackPreferDebrid,
                source_order: normalizeSourceOrder(sourceOrder),
                weak_torrent_min_seeders: weakTorrentMinSeeders,
                album_source_budget_sec: albumSourceBudgetSec,
                track_source_budget_sec: trackSourceBudgetSec,
                album_auto_cache: playbackAlbumAutoCache
            },
            playback_session: {
                remember_session: playbackSessionRemember
            },
            continuity: {
                enabled: continuityEnabled,
                prompt_on_launch: continuityPromptOnLaunch
            },
            desktop: {
                tray_enabled: desktopTrayEnabled,
                close_to_tray: desktopCloseToTray,
                notifications_enabled: desktopNotificationsEnabled,
                notify_downloads: desktopNotifyDownloads,
                notify_playback_errors: desktopNotifyPlaybackErrors,
                notify_update_available: desktopNotifyUpdates,
                notifications_include_titles: desktopNotificationTitles,
                update_check_enabled: desktopUpdateCheckEnabled,
                update_channel: desktopUpdateChannel,
                update_notice_dismissed_version: desktopUpdateNoticeDismissedVersion,
                crash_reports_enabled: desktopCrashReportsEnabled
            },
            network: {
                wifi_quality_profile: wifiQualityProfile,
                metered_quality_profile: meteredQualityProfile,
                wifi_only_tier0_sync: wifiOnlyTier0Sync,
                wifi_only_proactive_seeding: wifiOnlyProactiveSeeding,
                charging_only_sync: chargingOnlySync,
                offline_mode_forced: offlineModeForced,
                wifi_only_album_cache: networkWifiOnlyAlbumCache,
                prefetch_on_metered: networkPrefetchOnMetered
            },
            acoustid: {
                api_key: acoustidApiKey,
                fpcalc_path: acoustidFpcalcPath
            },
            scrobble: {
                // UI M79: credentials are never part of settings.update. They are
                // written only by scrobble.auth.* and stored in the secret backend.
                listenbrainz_enabled: scrobbleLbEnabled,
                lastfm_enabled: scrobbleLfmEnabled
            },
            home_discover: {
                fresh_releases_enabled: homeFreshReleasesEnabled,
                popular_all_time_enabled: homePopularAllTimeEnabled,
                popular_month_enabled: homePopularMonthEnabled,
                popular_by_genre_enabled: homePopularByGenreEnabled,
                selected_genre: homeSelectedGenre,
                popular_by_decade_enabled: homePopularByDecadeEnabled,
                selected_decade: homeSelectedDecade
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

    function applyTrackSourceStats(stats) {
        var st = stats || ({})
        trackSourceCacheTotal = Number(st.total_entries || 0)
        trackSourceCacheByKind = st.by_source_kind || ({})
        trackSourceCacheProviders = st.by_provider || []
    }

    function clearTrackSourceCache(sourceKind) {
        if (!hasBridge || !coreBridge.coreConnected) {
            return
        }
        statusMessage = qsTr("Clearing track source cache...")
        statusIsError = false
        pendingTrackSourceClearReqId = coreBridge.callAsyncParams("cache.trackSources.clear", {
            source_kind: sourceKind || ""
        })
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
        if (data.cast) {
            chromecastEnabled = data.cast.chromecast_enabled !== undefined
                ? !!data.cast.chromecast_enabled : true
        }
        if (data.playback_session) {
            playbackSessionRemember = data.playback_session.remember_session !== undefined
                ? !!data.playback_session.remember_session : true
        }
        if (data.continuity) {
            continuityEnabled = data.continuity.enabled !== undefined ? !!data.continuity.enabled : true
            continuityPromptOnLaunch = data.continuity.prompt_on_launch !== undefined
                ? !!data.continuity.prompt_on_launch : true
        }
        if (data.desktop) {
            var d = data.desktop
            desktopTrayEnabled = d.tray_enabled !== undefined ? !!d.tray_enabled : true
            desktopCloseToTray = d.close_to_tray !== undefined ? !!d.close_to_tray : true
            desktopNotificationsEnabled = d.notifications_enabled !== undefined ? !!d.notifications_enabled : true
            desktopNotifyDownloads = d.notify_downloads !== undefined ? !!d.notify_downloads : true
            desktopNotifyPlaybackErrors = d.notify_playback_errors !== undefined ? !!d.notify_playback_errors : true
            desktopNotifyUpdates = d.notify_update_available !== undefined ? !!d.notify_update_available : true
            desktopNotificationTitles = d.notifications_include_titles !== undefined ? !!d.notifications_include_titles : false
            desktopUpdateCheckEnabled = d.update_check_enabled !== undefined ? !!d.update_check_enabled : false
            desktopUpdateChannel = d.update_channel === "beta" ? "beta" : "stable"
            desktopUpdateNoticeDismissedVersion = d.update_notice_dismissed_version ? String(d.update_notice_dismissed_version) : ""
            desktopCrashReportsEnabled = d.crash_reports_enabled !== undefined ? !!d.crash_reports_enabled : false
            if (settingsView.hasDesktopIntegration) {
                desktopIntegration.applyDesktopSettings(d)
            }
        }
        if (data.playback) {
            qualityProfile = data.playback.quality_profile ? data.playback.quality_profile : "lossless"
            preferPeerPolisGroups = data.playback.prefer_peerpolis_groups !== undefined ? !!data.playback.prefer_peerpolis_groups : true
            externalFallbackMode = data.playback.external_fallback_mode === "ask" ? "ask" : "auto"
            selectedAudioDeviceId = data.playback.audio_output_device_id ? data.playback.audio_output_device_id : ""
            audioBackendPref = data.playback.audio_backend ? data.playback.audio_backend : "auto"
            gaplessEnabled = data.playback.gapless_enabled !== undefined ? !!data.playback.gapless_enabled : true
            crossfadeSec = data.playback.crossfade_sec !== undefined ? Number(data.playback.crossfade_sec) : 0.0
            playbackSpeed = data.playback.speed !== undefined
                ? Math.max(0.5, Math.min(2.0, Number(data.playback.speed))) : 1.0
            silenceSkip = data.playback.silence_skip !== undefined ? !!data.playback.silence_skip : false
            pauseOnMute = data.playback.pause_on_mute !== undefined ? !!data.playback.pause_on_mute : false
            replayGainMode = data.playback.replaygain_mode ? data.playback.replaygain_mode : "track"
            replayGainPreampDb = data.playback.replaygain_preamp_db !== undefined ? Number(data.playback.replaygain_preamp_db) : 0.0
            replayGainPreventClipping = data.playback.replaygain_prevent_clipping !== undefined ? !!data.playback.replaygain_prevent_clipping : true
            playbackPrefetchEnabled = data.playback.prefetch_enabled !== undefined ? !!data.playback.prefetch_enabled : true
            playbackPrefetchTier4 = data.playback.prefetch_tier4 !== undefined ? !!data.playback.prefetch_tier4 : true
            playbackWarmOnAlbumView = data.playback.warm_on_album_view !== undefined ? !!data.playback.warm_on_album_view : false
            playbackPreferDebrid = data.playback.prefer_debrid_over_swarm !== undefined ? !!data.playback.prefer_debrid_over_swarm : true
            sourceOrder = normalizeSourceOrder(data.playback.source_order)
            weakTorrentMinSeeders = data.playback.weak_torrent_min_seeders !== undefined
                ? Math.max(1, Math.min(10, Number(data.playback.weak_torrent_min_seeders)))
                : 2
            albumSourceBudgetSec = data.playback.album_source_budget_sec !== undefined
                ? Math.max(10, Math.min(120, Number(data.playback.album_source_budget_sec)))
                : 45
            trackSourceBudgetSec = data.playback.track_source_budget_sec !== undefined
                ? Math.max(3, Math.min(30, Number(data.playback.track_source_budget_sec)))
                : 10
            playbackAlbumAutoCache = data.playback.album_auto_cache !== undefined ? !!data.playback.album_auto_cache : false
        }
        if (data.network) {
            var n = data.network
            wifiQualityProfile = n.wifi_quality_profile ? n.wifi_quality_profile : "lossless"
            meteredQualityProfile = n.metered_quality_profile ? n.metered_quality_profile : "balanced"
            wifiOnlyTier0Sync = n.wifi_only_tier0_sync !== undefined ? !!n.wifi_only_tier0_sync : true
            wifiOnlyProactiveSeeding = n.wifi_only_proactive_seeding !== undefined ? !!n.wifi_only_proactive_seeding : true
            chargingOnlySync = !!n.charging_only_sync
            offlineModeForced = !!n.offline_mode_forced
            networkWifiOnlyAlbumCache = n.wifi_only_album_cache !== undefined ? !!n.wifi_only_album_cache : true
            networkPrefetchOnMetered = n.prefetch_on_metered !== undefined ? !!n.prefetch_on_metered : false
        }
        if (data.acoustid) {
            acoustidApiKey = data.acoustid.api_key ? data.acoustid.api_key : ""
            acoustidFpcalcPath = data.acoustid.fpcalc_path ? data.acoustid.fpcalc_path : ""
        }
        if (data.scrobble) {
            // Compressed payload: only toggles and non-secret preferences. Credential
            // presence comes from scrobble.status (secret store), never from settings.
            var s = data.scrobble
            scrobbleLbEnabled = !!s.listenbrainz_enabled
            scrobbleLfmEnabled = !!s.lastfm_enabled
            scrobbleAllowFileFallback = !!s.allow_file_secret_fallback
        }
        if (data.home_discover) {
            var hd = data.home_discover
            homeFreshReleasesEnabled = hd.fresh_releases_enabled !== undefined ? !!hd.fresh_releases_enabled : false
            homePopularAllTimeEnabled = hd.popular_all_time_enabled !== undefined ? !!hd.popular_all_time_enabled : true
            homePopularMonthEnabled = hd.popular_month_enabled !== undefined ? !!hd.popular_month_enabled : true
            homePopularByGenreEnabled = hd.popular_by_genre_enabled !== undefined ? !!hd.popular_by_genre_enabled : true
            homeSelectedGenre = hd.selected_genre ? String(hd.selected_genre).toLowerCase() : "rock"
            homePopularByDecadeEnabled = hd.popular_by_decade_enabled !== undefined ? !!hd.popular_by_decade_enabled : true
            homeSelectedDecade = hd.selected_decade !== undefined && Number(hd.selected_decade) > 0 ? Number(hd.selected_decade) : 1990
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

    Component.onCompleted: {
        loadAll()
        loadOfflineDir()
        loadLibraryConfig()
        if (storageSupported) {
            loadStorageConfig()
        }
        if (youtubeSupported) {
            loadYouTubeConfig()
        }
    }

    Connections {
        target: settingsView.hasBridge ? coreBridge : null
        function onDaemonStatusChanged() {
            // qmllint disable unqualified
            if (!coreBridge.daemonConnected) {
                settingsView.storageLoaded = false
                settingsView.libraryPromotionLoaded = false
                settingsView.libraryPromotionSupported = false
                settingsView.libraryPromotionTelemetry = ({})
                settingsView.libraryPolicySupported = false
            }
            // qmllint enable unqualified
            if (coreBridge.daemonConnected && settingsView.visible) {
                settingsView.pendingBwGetReqId = coreBridge.callAsyncParams("network.bandwidth.get", {})
                settingsView.loadLibraryConfig()
            }
            // qmllint disable unqualified
            if (coreBridge.daemonConnected && settingsView.storageSupported && !settingsView.storageLoaded) {
                settingsView.loadStorageConfig()
            }
            if (coreBridge.daemonConnected && settingsView.youtubeSupported) {
                settingsView.loadYouTubeConfig()
            }
            // qmllint enable unqualified
        }
        function onCoreEvent(eventType, payloadJson) {
            // Only the event type is inspected; the view re-queries cache.album.status,
            // so no JSON is parsed in QML.
            if (eventType === "remote.player.updated") {
                try {
                    settingsView.applyRemoteControlData(JSON.parse(payloadJson))
                } catch (remoteError) {
                    // A malformed event keeps the last known state.
                }
            } else if (eventType === "cache.album.updated") {
                settingsView.refreshAlbumCacheStatus()
            } else if (eventType === "library.mirror.updated") {
                settingsView.loadLibraryMirrorStatus()
            } else if (eventType === "youtube.capability.updated") {
                settingsView.loadYouTubeConfig()
            } else if (eventType === "scrobble.auth.updated") {
                // A background flush can expire the session; re-query the status.
                settingsView.refreshScrobbleStatus()
            }
        }
        function onCallCompleted(requestId, method, ok, data, error) {
            if (typeof debridCloudSettings !== "undefined") {
                debridCloudSettings.handleCompleted(requestId, method, ok, data, error)
            }
            if (requestId === settingsView.pendingIPPreferenceGetReqId && method === "network.ip_preference.get") {
                settingsView.pendingIPPreferenceGetReqId = ""
                if (ok) {
                    settingsView.applyIPPreference(data)
                } else {
                    settingsView.ipPreferenceSupported = false
                    settingsView.ipStatusMessage = error || qsTr("Address-family preference is unavailable.")
                }
            } else if (requestId === settingsView.pendingIPPreferenceSetReqId && method === "network.ip_preference.set") {
                settingsView.pendingIPPreferenceSetReqId = ""
                if (ok) {
                    settingsView.applyIPPreference(data)
                    settingsView.ipRestartRequired = !!(data && data.restart_required)
                    if (settingsView.ipRestartRequired) {
                        settingsView.ipStatusMessage = qsTr("Saved. Restart peerpolisd to apply the new address family.")
                    }
                } else {
                    settingsView.ipStatusMessage = error || qsTr("Could not save the address-family preference.")
                }
            } else if (method === "remote.player.get" || method === "remote.player.set"
                || method === "remote.player.consentRevoke" || method === "remote.player.consentRevokeAll") {
                if (ok) settingsView.applyRemoteControlData(data)
            } else if (requestId === settingsView.pendingSettingsReqId && method === "settings.get") {
                if (ok) settingsView.applySettingsData(data)
            } else if (requestId === settingsView.pendingContinuityListReqId && method === "continuity.list") {
                settingsView.pendingContinuityListReqId = ""
                if (ok) settingsView.applyContinuityListData(data)
            } else if (requestId === settingsView.pendingContinuityNeverAskReqId && method === "continuity.setNeverAsk") {
                settingsView.pendingContinuityNeverAskReqId = ""
                if (ok && data && data.never_ask_device_ids !== undefined) {
                    settingsView.continuityNeverAskIds = data.never_ask_device_ids
                }
            } else if (requestId === settingsView.pendingYouTubeConfigGetReqId && method === "youtube.config.get") {
                settingsView.pendingYouTubeConfigGetReqId = ""
                if (ok && data) {
                    var ytGet = data.config ? data.config : data
                    if (ytGet.preferred_format !== undefined) {
                        settingsView.youtubePreferredFormat = String(ytGet.preferred_format || "").toLowerCase() === "m4a" ? "m4a" : "opus"
                    }
                }
            } else if (requestId === settingsView.pendingYouTubeConfigSetReqId && method === "youtube.config.set") {
                settingsView.pendingYouTubeConfigSetReqId = ""
                if (ok && data) {
                    var ytSet = data.config ? data.config : data
                    if (ytSet.preferred_format !== undefined) {
                        settingsView.youtubePreferredFormat = String(ytSet.preferred_format || "").toLowerCase() === "m4a" ? "m4a" : "opus"
                    }
                    settingsView.statusMessage = qsTr("YouTube Music audio format saved.")
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error || qsTr("Could not update YouTube Music audio format.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingPlaybackSessionReqId && method === "playback.state.get") {
                settingsView.pendingPlaybackSessionReqId = ""
                if (ok && data) {
                    settingsView.playbackSessionPresent = data.present === true
                    settingsView.playbackSessionRemember = data.enabled !== false
                    settingsView.playbackSessionLastError = data.last_error ? String(data.last_error) : ""
                    var session = data.state
                    settingsView.playbackSessionContextCount = session && session.context_tracks
                        ? session.context_tracks.length : 0
                    settingsView.playbackSessionManualCount = session && session.manual_queue
                        ? session.manual_queue.length : 0
                }
            } else if (requestId === settingsView.pendingSaveReqId && method === "settings.update") {
                var shouldReconnect = settingsView.reconnectAfterSave
                settingsView.reconnectAfterSave = false
                if (ok) {
                    settingsView.applySettingsData(data)
                    if (settingsView.hasBridge && coreBridge.coreConnected) {
                        settingsView.pendingAcoustidStatusReqId = coreBridge.callAsyncParams("acoustid.status", {})
                        settingsView.pendingScrobbleStatusReqId = coreBridge.callAsyncParams("scrobble.status", {})
                        settingsView.pendingNetStateReqId = coreBridge.callAsyncParams("network.state.get", {})
                        settingsView.refreshAlbumCacheStatus()
                    }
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
            } else if (requestId === settingsView.pendingTrackSourceStatsReqId && method === "cache.trackSources.stats") {
                if (ok && data) settingsView.applyTrackSourceStats(data.stats)
            } else if (requestId === settingsView.pendingTrackSourceClearReqId && method === "cache.trackSources.clear") {
                if (ok && data) {
                    settingsView.applyTrackSourceStats(data.stats)
                    settingsView.statusMessage = qsTr("Cleared %1 cached track source link(s).").arg(Number(data.deleted || 0))
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error || qsTr("Could not clear track source cache.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingNetStateReqId && (method === "network.state.get" || method === "network.state.update")) {
                if (ok && data) {
                    if (data.state) {
                        settingsView.simConnectionType = data.state.connection_type || "wifi"
                        settingsView.simIsCharging = !!data.state.is_charging
                    }
                    if (data.policy) {
                        settingsView.effectiveQualityProfile = data.policy.effective_quality_profile || "lossless"
                    }
                    if (data.offline_mode_forced !== undefined) {
                        settingsView.offlineModeForced = !!data.offline_mode_forced
                    }
                }
            } else if (requestId === settingsView.pendingAcoustidStatusReqId && method === "acoustid.status") {
                if (ok && data) {
                    settingsView.acoustidAvailable = !!data.available
                    settingsView.acoustidResolvedPath = data.fpcalc_path || ""
                    settingsView.acoustidHint = data.message || ""
                }
            } else if (requestId === settingsView.pendingScrobbleStatusReqId && method === "scrobble.status") {
                if (ok && data && data.queue) {
                    settingsView.applyScrobbleStatus(data)
                }
            } else if (requestId === settingsView.pendingScrobbleAuthBeginReqId && method === "scrobble.auth.begin") {
                settingsView.pendingScrobbleAuthBeginReqId = ""
                settingsView.scrobbleAuthBusy = false
                if (ok && data) {
                    settingsView.scrobbleAuthFlowId = data.flow_id ? String(data.flow_id) : ""
                    settingsView.scrobbleAuthUrl = data.auth_url ? String(data.auth_url) : ""
                    settingsView.scrobbleAuthExpiresAt = Number(data.expires_at || 0)
                    settingsView.scrobbleAuthPending = true
                    settingsView.scrobbleLfmState = "pending"
                    settingsView.scrobbleAuthError = ""
                    settingsView.updateScrobbleCountdown()
                    if (settingsView.hasBridge && data.auth_url) {
                        // Only an https URL on the Last.fm host is ever handed to the
                        // OS; the C++ side re-validates scheme, host and path.
                        var opened = coreBridge.openAuthUrl(String(data.auth_url))
                        settingsView.statusMessage = opened
                            ? qsTr("Authorize PeerPolis Music in your browser, then come back here.")
                            : qsTr("Could not open the browser. Use Copy link and paste it into your browser.")
                        settingsView.statusIsError = !opened
                    }
                } else {
                    settingsView.scrobbleAuthError = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusMessage = settingsView.scrobbleAuthError
                    settingsView.statusIsError = true
                    settingsView.refreshScrobbleStatus()
                }
            } else if (requestId === settingsView.pendingScrobbleAuthCompleteReqId && method === "scrobble.auth.complete") {
                settingsView.pendingScrobbleAuthCompleteReqId = ""
                if (ok && data) {
                    var authState = data.state ? String(data.state) : "none"
                    if (authState === "connected") {
                        settingsView.scrobbleAuthPending = false
                        settingsView.scrobbleAuthFlowId = ""
                        settingsView.scrobbleAuthUrl = ""
                        settingsView.scrobbleLfmState = "connected"
                        settingsView.scrobbleLfmAccount = data.account ? String(data.account) : ""
                        settingsView.scrobbleLfmEnabled = true
                        settingsView.statusMessage = qsTr("Connected to Last.fm as %1.").arg(settingsView.scrobbleLfmAccount)
                        settingsView.statusIsError = false
                        settingsView.refreshScrobbleStatus()
                    } else if (authState === "expired") {
                        settingsView.scrobbleAuthPending = false
                        settingsView.scrobbleAuthFlowId = ""
                        settingsView.scrobbleAuthUrl = ""
                        settingsView.scrobbleLfmState = "expired"
                        settingsView.scrobbleAuthError = qsTr("The authorization window expired. Start over to get a new link.")
                        settingsView.statusMessage = settingsView.scrobbleAuthError
                        settingsView.statusIsError = true
                    } else if (authState === "none") {
                        settingsView.scrobbleAuthPending = false
                        settingsView.scrobbleAuthFlowId = ""
                        settingsView.scrobbleAuthError = qsTr("This authorization request is no longer active. Start over.")
                        settingsView.statusMessage = settingsView.scrobbleAuthError
                        settingsView.statusIsError = true
                    }
                    // "pending" keeps polling; nothing to change.
                } else {
                    settingsView.scrobbleAuthError = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusMessage = settingsView.scrobbleAuthError
                    settingsView.statusIsError = true
                    settingsView.scrobbleAuthPending = false
                }
            } else if (requestId === settingsView.pendingScrobbleAuthCancelReqId && method === "scrobble.auth.cancel") {
                settingsView.pendingScrobbleAuthCancelReqId = ""
                settingsView.scrobbleAuthPending = false
                settingsView.scrobbleAuthFlowId = ""
                settingsView.scrobbleAuthUrl = ""
                settingsView.scrobbleAuthExpiresAt = 0
                settingsView.scrobbleLfmState = settingsView.scrobbleLfmConfigured ? "connected" : "disconnected"
                settingsView.statusMessage = qsTr("Authorization canceled. Nothing was stored.")
                settingsView.statusIsError = false
                settingsView.refreshScrobbleStatus()
            } else if (requestId === settingsView.pendingScrobbleDisconnectReqId && method === "scrobble.auth.disconnect") {
                settingsView.pendingScrobbleDisconnectReqId = ""
                settingsView.scrobbleAuthBusy = false
                if (ok && data) {
                    var retained = Number(data.queue_retained || 0)
                    settingsView.statusMessage = retained > 0
                        ? qsTr("Disconnected. %1 queued scrobbles were kept on this device.").arg(retained)
                        : qsTr("Disconnected. The session was removed from this device.")
                    settingsView.statusIsError = false
                    settingsView.scrobbleLfmState = "disconnected"
                    settingsView.scrobbleLfmAccount = ""
                    settingsView.scrobbleAuthUrl = ""
                    settingsView.refreshScrobbleStatus()
                } else {
                    settingsView.statusMessage = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingScrobbleUserKeyReqId
                       && (method === "scrobble.auth.setUserCredential" || method === "scrobble.auth.clearUserCredential")) {
                settingsView.pendingScrobbleUserKeyReqId = ""
                if (ok) {
                    settingsView.scrobbleByoApiKey = ""
                    settingsView.scrobbleByoApiSecret = ""
                    settingsView.statusMessage = method === "scrobble.auth.setUserCredential"
                        ? qsTr("Your Last.fm API key is stored in the system keyring.")
                        : qsTr("Your Last.fm API key was removed from this device.")
                    settingsView.statusIsError = false
                    settingsView.refreshScrobbleStatus()
                } else {
                    settingsView.statusMessage = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingScrobbleTokenReqId && method === "scrobble.auth.setToken") {
                settingsView.pendingScrobbleTokenReqId = ""
                settingsView.scrobbleAuthBusy = false
                if (ok && data) {
                    settingsView.scrobbleLbTokenDraft = ""
                    settingsView.scrobbleLbConfigured = true
                    settingsView.scrobbleLbHint = data.token_hint ? String(data.token_hint) : ""
                    settingsView.statusMessage = qsTr("ListenBrainz token stored in your system keyring.")
                    settingsView.statusIsError = false
                    settingsView.refreshScrobbleStatus()
                } else {
                    settingsView.statusMessage = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingScrobbleTokenReqId && method === "scrobble.auth.clearToken") {
                settingsView.pendingScrobbleTokenReqId = ""
                settingsView.scrobbleAuthBusy = false
                if (ok) {
                    settingsView.scrobbleLbConfigured = false
                    settingsView.scrobbleLbHint = ""
                    settingsView.scrobbleLbEnabled = false
                    settingsView.statusMessage = qsTr("ListenBrainz token removed from this device.")
                    settingsView.statusIsError = false
                    settingsView.refreshScrobbleStatus()
                } else {
                    settingsView.statusMessage = settingsView.scrobbleAuthErrorText(error)
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingScrobblePurgeReqId && method === "scrobble.queue.purge") {
                settingsView.pendingScrobblePurgeReqId = ""
                if (ok && data) {
                    settingsView.statusMessage = qsTr("Removed %1 local scrobble records.").arg(Number(data.purged || 0))
                    settingsView.statusIsError = false
                    settingsView.refreshScrobbleStatus()
                } else {
                    settingsView.statusMessage = error || qsTr("Could not purge the scrobble queue.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingScrobbleFlushReqId && method === "scrobble.flush") {
                if (ok && data) {
                    if (data.stats) {
                        settingsView.scrobblePendingCount = Number(data.stats.pending_count || 0)
                        settingsView.scrobbleSentCount = Number(data.stats.sent_count || 0)
                        settingsView.scrobbleFailedCount = Number(data.stats.failed_count || 0)
                    }
                    settingsView.statusMessage = data.deferred_offline
                        ? qsTr("Offline — scrobbles remain safely queued in SQLite.")
                        : qsTr("Scrobble flush complete: %1 sent, %2 pending.")
                            .arg(Number(data.sent || 0))
                            .arg(settingsView.scrobblePendingCount)
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error || qsTr("Scrobble flush failed.")
                    settingsView.statusIsError = true
                }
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
            } else if (requestId === settingsView.pendingBwGetReqId && method === "network.bandwidth.get") {
                settingsView.pendingBwGetReqId = ""
                if (ok && data) {
                    settingsView.applyBandwidthPolicyData(data)
                }
            } else if (requestId === settingsView.pendingBwSetReqId && method === "network.bandwidth.set") {
                settingsView.pendingBwSetReqId = ""
                settingsView.bwSaving = false
                if (ok && data) {
                    settingsView.applyBandwidthPolicyData(data)
                    settingsView.statusMessage = qsTr("Bandwidth policy and schedules applied to peerpolisd.")
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error || qsTr("Failed to apply bandwidth policy.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.pendingAlbumCacheStatusReqId && method === "cache.album.status") {
                settingsView.pendingAlbumCacheStatusReqId = ""
                if (ok) settingsView.applyAlbumCacheStatus(data)
            } else if (requestId === settingsView.reqStorageGetId && method === "storage.get") {
                settingsView.reqStorageGetId = ""
                if (ok) {
                    settingsView.applyStorageConfig(data)
                }
            } else if (requestId === settingsView.pendingOfflineDirReqId
                       && (method === "offline.getDir" || method === "offline.validateDir"
                           || method === "offline.setDir" || method === "offline.resetDir")) {
                settingsView.pendingOfflineDirReqId = ""
                settingsView.offlineDirBusy = false
                var offlineAction = settingsView.pendingOfflineDirAction
                settingsView.pendingOfflineDirAction = ""
                if (!ok) {
                    settingsView.offlineDirInfo = Object.assign({}, settingsView.offlineDirInfo, {
                        error: error || qsTr("That folder cannot be used."),
                        valid: false
                    })
                    settingsView.statusMessage = error || qsTr("That folder cannot be used.")
                    settingsView.statusIsError = true
                } else {
                    settingsView.applyOfflineDirData(data)
                    if (offlineAction === "validate") {
                        settingsView.statusMessage = qsTr("Downloads folder checked. Nothing was changed.")
                        settingsView.statusIsError = false
                    } else if (offlineAction === "set" || offlineAction === "reset") {
                        settingsView.statusMessage = data && data.message
                            ? String(data.message) : qsTr("Downloads folder updated.")
                        settingsView.statusIsError = false
                    }
                }
            } else if (requestId === settingsView.reqLibraryConfigId && method === "library.config") {
                settingsView.reqLibraryConfigId = ""
                settingsView.libraryLoading = false
                if (ok) {
                    settingsView.applyLibraryConfig(data)
                } else {
                    settingsView.libraryLoaded = true
                    settingsView.statusMessage = error || qsTr("Could not read the content library configuration.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqLibraryPromotionDiagId && method === "diagnostics.get") {
                settingsView.reqLibraryPromotionDiagId = ""
                if (ok) {
                    settingsView.applyLibraryPromotionDiagnostics(data)
                } else {
                    settingsView.libraryPromotionLoaded = true
                    settingsView.libraryPromotionSupported = false
                    settingsView.libraryPromotionTelemetry = ({})
                }
            } else if (requestId === settingsView.reqLibrarySetConfigId && method === "library.setConfig") {
                var setMode = settingsView.librarySetConfigMode
                settingsView.reqLibrarySetConfigId = ""
                settingsView.librarySetConfigMode = ""
                settingsView.libraryBusy = false
                if (ok && data) {
                    if (setMode === "policy") {
                        if (data.policy_restart_required !== undefined) {
                            settingsView.libraryPolicyRestartRequired = !!data.policy_restart_required
                        }
                        settingsView.statusMessage = data.policy_restart_required
                            ? qsTr("Auto-promotion policy saved. Restart peerpolisd to apply policy changes.")
                            : qsTr("Auto-promotion policy saved.")
                        settingsView.statusIsError = false
                        settingsView.loadLibraryConfig()
                    } else {
                        settingsView.libraryRestartRequired = !!data.restart_required
                        if (data.library_dir) settingsView.libraryConfiguredDir = String(data.library_dir)
                        if (data.active_library_dir) settingsView.libraryActiveDir = String(data.active_library_dir)
                        settingsView.statusMessage = data.restart_required
                            ? qsTr("Library folder saved. Restart peerpolisd to use the new active library.")
                            : qsTr("Library folder updated.")
                        settingsView.statusIsError = false
                        settingsView.loadLibraryConfig()
                    }
                } else {
                    settingsView.statusMessage = error || (setMode === "policy"
                        ? qsTr("Could not save the auto-promotion policy.")
                        : qsTr("Could not change the content library folder."))
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqLibraryImportId && method === "library.importLegacy") {
                settingsView.reqLibraryImportId = ""
                settingsView.libraryBusy = false
                if (ok && data) {
                    settingsView.statusMessage = qsTr("Imported %1 legacy file(s); %2 remaining.")
                        .arg(Number(data.imported || 0))
                        .arg(Number(data.remaining || 0))
                    settingsView.statusIsError = false
                    settingsView.loadLibraryConfig()
                } else {
                    settingsView.statusMessage = error || qsTr("Could not import legacy offline files.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqLibraryCleanupId && method === "library.cleanupLegacy") {
                settingsView.reqLibraryCleanupId = ""
                settingsView.libraryBusy = false
                if (ok && data) {
                    settingsView.statusMessage = qsTr("Deleted %1 verified duplicate(s).").arg(Number(data.deleted || 0))
                    settingsView.statusIsError = false
                    settingsView.loadLibraryConfig()
                } else {
                    settingsView.statusMessage = error || qsTr("Could not delete the verified duplicates.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqRemoveLegacyRootId && method === "library.removeLegacyRoot") {
                settingsView.reqRemoveLegacyRootId = ""
                settingsView.libraryBusy = false
                settingsView.legacyRootConfirmVisible = false
                if (ok && data) {
                    settingsView.statusMessage = qsTr("The empty legacy downloads folder was removed.")
                    settingsView.statusIsError = false
                } else {
                    settingsView.statusMessage = error || qsTr("Could not remove the legacy downloads folder.")
                    settingsView.statusIsError = true
                }
                settingsView.loadLibraryConfig()
            } else if (requestId === settingsView.reqLibraryMirrorStatusId && method === "library.mirror.status") {
                settingsView.reqLibraryMirrorStatusId = ""
                settingsView.libraryMirrorLoading = false
                if (ok && data) {
                    settingsView.applyLibraryMirrorStatus(data)
                } else {
                    settingsView.libraryMirrorLoaded = true
                }
            } else if (requestId === settingsView.reqLibraryMirrorSetConfigId && method === "library.mirror.setConfig") {
                settingsView.reqLibraryMirrorSetConfigId = ""
                settingsView.libraryMirrorBusy = false
                if (ok && data) {
                    settingsView.applyLibraryMirrorStatus(data)
                    settingsView.libraryMirrorMaintenanceStatus = qsTr("Mirror settings saved.")
                    settingsView.libraryMirrorMaintenanceIsError = false
                    settingsView.statusMessage = qsTr("Remote-daemon library mirror settings saved.")
                    settingsView.statusIsError = false
                } else {
                    settingsView.libraryMirrorMaintenanceStatus = error || qsTr("Could not save mirror settings.")
                    settingsView.libraryMirrorMaintenanceIsError = true
                    settingsView.statusMessage = settingsView.libraryMirrorMaintenanceStatus
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqLibraryMirrorReconcileId && method === "library.mirror.reconcile") {
                settingsView.reqLibraryMirrorReconcileId = ""
                settingsView.libraryMirrorBusy = false
                if (ok && data) {
                    if (data.stats) {
                        settingsView.libraryMirrorStats = data.stats
                        settingsView.libraryMirrorStatus = Object.assign({}, settingsView.libraryMirrorStatus, { stats: data.stats })
                    }
                    settingsView.libraryMirrorMaintenanceStatus = qsTr("Reconcile complete: %1 scanned, %2 present, %3 reattached, %4 missing, %5 corrupt, %6 orphan(s).")
                        .arg(Number(data.scanned || 0))
                        .arg(Number(data.present || 0))
                        .arg(Number(data.reattached || 0))
                        .arg(Number(data.missing || 0))
                        .arg(Number(data.corrupt || 0))
                        .arg(Number(data.orphans || 0))
                    settingsView.libraryMirrorMaintenanceIsError = false
                } else {
                    settingsView.libraryMirrorMaintenanceStatus = error || qsTr("Mirror reconcile failed.")
                    settingsView.libraryMirrorMaintenanceIsError = true
                }
            } else if (requestId === settingsView.reqLibraryMirrorEvictId && method === "library.mirror.evict") {
                settingsView.reqLibraryMirrorEvictId = ""
                settingsView.libraryMirrorBusy = false
                if (ok && data) {
                    if (data.stats) {
                        settingsView.libraryMirrorStats = data.stats
                        settingsView.libraryMirrorStatus = Object.assign({}, settingsView.libraryMirrorStatus, { stats: data.stats })
                    }
                    settingsView.libraryMirrorMaintenanceStatus = qsTr("Evicted %1 item(s) (%2 reclaimed). %3 deliberate item(s) protected.")
                        .arg(Number(data.evicted_items || 0))
                        .arg(settingsView.libraryFmtBytes(Number(data.reclaimed_bytes || 0)))
                        .arg(Number(data.protected_deliberate || 0))
                    settingsView.libraryMirrorMaintenanceIsError = false
                } else {
                    settingsView.libraryMirrorMaintenanceStatus = error || qsTr("Mirror eviction failed.")
                    settingsView.libraryMirrorMaintenanceIsError = true
                }
            } else if (requestId === settingsView.reqStorageValidateId && method === "storage.validate") {
                settingsView.reqStorageValidateId = ""
                settingsView.storageBusy = false
                if (!ok) {
                    settingsView.statusMessage = error || qsTr("Storage path validation failed.")
                    settingsView.statusIsError = true
                    settingsView.storageValidatingForApply = false
                    storageApplyConfirmDialog.close()
                    settingsView.storageApplyConfirmVisible = false
                    return
                }
                settingsView.storageValidateResult = data ? data : ({})
                if (settingsView.storageValidatingForApply) {
                    settingsView.storageValidatingForApply = false
                    settingsView.storagePendingWarnings = data && data.warnings ? data.warnings : []
                    settingsView.storageApplyConfirmVisible = true
                    storageApplyConfirmDialog.open()
                } else {
                    settingsView.statusMessage = qsTr("Storage path validated. Nothing was persisted.")
                    settingsView.statusIsError = false
                }
            } else if (requestId === settingsView.reqStorageSetId && method === "storage.set") {
                settingsView.reqStorageSetId = ""
                settingsView.storageBusy = false
                if (ok) {
                    if (data && data.config) settingsView.applyStorageConfig(data.config)
                    settingsView.statusMessage = qsTr("Storage configuration applied. Restart peerpolisd if the restart banner is shown.")
                    settingsView.statusIsError = false
                    settingsView.loadStorageConfig()
                } else {
                    settingsView.statusMessage = error || qsTr("Failed to apply storage configuration.")
                    settingsView.statusIsError = true
                }
            } else if (requestId === settingsView.reqStorageResetId && method === "storage.reset") {
                settingsView.reqStorageResetId = ""
                settingsView.storageBusy = false
                if (ok) {
                    if (data && data.config) settingsView.applyStorageConfig(data.config)
                    settingsView.statusMessage = qsTr("Storage paths reset to the daemon defaults. Restart peerpolisd if the restart banner is shown.")
                    settingsView.statusIsError = false
                    settingsView.loadStorageConfig()
                } else {
                    settingsView.statusMessage = error || qsTr("Failed to reset storage paths.")
                    settingsView.statusIsError = true
                }
            }
        }
    }

    ScrollView {
        id: contentScroll
        anchors.fill: parent
        clip: true
        contentWidth: availableWidth
        ScrollBar.vertical.policy: ScrollBar.AsNeeded

    ColumnLayout {
        width: contentScroll.availableWidth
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

        // UI M72: searchable section index.
        Rectangle {
            objectName: "settingsSectionIndexCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: indexCol.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: indexCol
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Jump to a setting")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    TextField {
                        id: searchField
                        objectName: "settingsIndexSearch"
                        property string helpKey: "settings.index_search"
                        Layout.fillWidth: true
                        text: settingsView.sectionQuery
                        placeholderText: qsTr("Search settings and their controls")
                        Accessible.name: qsTr("Search settings")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        onTextChanged: settingsView.sectionQuery = text
                        Keys.onEscapePressed: {
                            settingsView.clearSettingSearch()
                            event.accepted = true
                        }
                    }

                    ToolButton {
                        id: clearSearchBtn
                        objectName: "settingsIndexSearchClear"
                        property string helpKey: "settings.index_search_clear"
                        visible: settingsView.sectionQuery.length > 0
                        implicitWidth: 30
                        implicitHeight: 30
                        Accessible.name: qsTr("Clear settings search")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        onClicked: settingsView.clearSettingSearch()
                        contentItem: Icon {
                            name: "close"
                            size: Theme.iconSm
                            color: Theme.textSecondary
                        }
                        HoverToolTip { text: qsTr("Clear search") }
                    }
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "settings.index_search"
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "settings.index_search_clear"
                }

                Repeater {
                    model: settingsView.settingSearchResults
                    delegate: ItemDelegate {
                        required property var modelData
                        objectName: "settingsSearchResult"
                        Layout.fillWidth: true
                        implicitHeight: 34
                        text: settingsView.sectionLabelFor(modelData.section) + " · " + modelData.snippet
                        Accessible.name: text
                        onClicked: settingsView.jumpToSearchResult(modelData)
                    }
                }

                ComboBox {
                    id: settingsSectionPicker
                    objectName: "settingsIndexSectionPicker"
                    property string helpKey: "settings.index_picker"
                    Layout.fillWidth: true
                    model: settingsView.filteredSettingsSections
                    textRole: "label"
                    valueRole: "id"
                    Accessible.name: qsTr("Jump to a setting section")
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    onActivated: settingsView.openSectionForced(currentValue)
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "settings.index_picker"
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "settings.back_to_top"
                }

                Label {
                    visible: settingsView.filteredSettingsSections.length === 0
                    text: qsTr("No settings match your search.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }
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
                        objectName: "settingsSection_daemon"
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
                        id: daemonGrpcAddrLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("gRPC Socket / TCP Address:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "settingsDaemonGrpcAddrField"
                        property string helpKey: "daemon.grpc_addr"
                        Accessible.labelledBy: daemonGrpcAddrLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.daemonGrpcAddr
                        onTextEdited: settingsView.daemonGrpcAddr = text
                        placeholderText: qsTr("Auto (discovers running peerpolisd, XDG socket, or 127.0.0.1:17421)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "daemon.grpc_addr"
                    }

                    Label {
                        id: daemonStreamOverrideLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("HTTP Stream Proxy Override:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "settingsDaemonStreamOverrideField"
                        property string helpKey: "daemon.stream_base_url_override"
                        Accessible.labelledBy: daemonStreamOverrideLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.streamBaseUrlOverride
                        onTextEdited: settingsView.streamBaseUrlOverride = text
                        placeholderText: qsTr("Optional (e.g. http://127.0.0.1:17420)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "daemon.stream_base_url_override"
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Item { Layout.fillWidth: true }

                    Button {
                        id: reconnectBtn
                        objectName: "settingsDaemonReconnectButton"
                        property string helpKey: "action.reconnect"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Reconnect Now")
                        onClicked: settingsView.triggerDaemonReconnect()
                        background: Rectangle { radius: Theme.radiusPill; color: reconnectBtn.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: reconnectBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        id: saveDaemonBtn
                        objectName: "settingsDaemonSaveConnectButton"
                        property string helpKey: "action.save_connect"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Save & Connect")
                        onClicked: settingsView.saveAndReconnectDaemon()
                        background: Rectangle { radius: Theme.radiusPill; color: saveDaemonBtn.hovered ? Theme.accentHover : Theme.accent }
                        contentItem: Label { text: saveDaemonBtn.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.reconnect"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.save_connect"
                }
            }
        }

        // Identity, Multi-Device Pairing & Recovery Card (UI Milestone 8)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: identityCardCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: identityCardCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Identity & Linked Devices")
                        objectName: "settingsSection_identity"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: (settingsView.hasBridge && coreBridge.daemonConnected && coreBridge.daemonUserId.length > 0)
                        ? qsTr("Root User ID: %1  •  Device: %2").arg(coreBridge.daemonUserId).arg(coreBridge.daemonDeviceName.length > 0 ? coreBridge.daemonDeviceName : qsTr("Active"))
                        : qsTr("Pair additional devices via QR + SAS verification, revoke lost devices with automatic group key rotation, or back up your identity with a 24-word BIP-39 phrase or Tier 1 Shamir social custodians.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Flow {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: openPairBtn
                        objectName: "settingsIdentityPairButton"
                        property string helpKey: "action.pairing"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Pair / Manage Devices...")
                        onClicked: settingsView.openPairingWizard()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openPairBtn.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: openPairBtn.text
                            color: Theme.bgCanvas
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: openRecBtn
                        objectName: "settingsIdentityRecoveryButton"
                        property string helpKey: "action.recovery"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Backup & Recover Identity...")
                        onClicked: settingsView.openRecoveryDialog()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openRecBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: openRecBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: openDiagBtn
                        objectName: "settingsIdentityDiagnosticsButton"
                        property string helpKey: "action.diagnostics"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Open Network Diagnostics")
                        onClicked: settingsView.openDiagnostics()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openDiagBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: openDiagBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.pairing"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.recovery"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.diagnostics"
                }
            }
        }

        // Bandwidth Governance & Day/Night Schedules Card (UI Milestone 8)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: bwGovCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: bwGovCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Bandwidth Governance & Schedules")
                        objectName: "settingsSection_bandwidth"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 22
                        implicitWidth: bwWinLbl.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: Theme.tintColor(Theme.accent, 0.16)
                        border.color: Theme.accent

                        Label {
                            id: bwWinLbl
                            anchors.centerIn: parent
                            text: qsTr("Active: %1").arg(settingsView.bwActiveWindowLabel)
                            color: Theme.accent
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Effective limits: Upload %1 • Download %2. Set 0 for Unlimited. Public Reciprocity enforces a minimum 16 KiB/s floor on any non-zero upload cap (leech-only mode is disabled by design).")
                        .arg(settingsView.formatBandwidthRate(settingsView.bwEffectiveUploadBps))
                        .arg(settingsView.formatBandwidthRate(settingsView.bwEffectiveDownloadBps))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        id: bandwidthUploadLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 200
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Global Upload Cap (KiB/s, 0=Unlimited):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    SpinBox {
                        id: globalUpSpin
                        objectName: "settingsBandwidthUploadSpin"
                        property string helpKey: "network.bandwidth.upload"
                        Accessible.labelledBy: bandwidthUploadLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        from: 0
                        to: 1048576
                        stepSize: 16
                        editable: true
                        value: settingsView.bwUploadKib
                        onValueModified: settingsView.bwUploadKib = value
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "network.bandwidth.upload"
                    }

                    Label {
                        id: bandwidthDownloadLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 200
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Global Download Cap (KiB/s, 0=Unlimited):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    SpinBox {
                        id: globalDownSpin
                        objectName: "settingsBandwidthDownloadSpin"
                        property string helpKey: "network.bandwidth.download"
                        Accessible.labelledBy: bandwidthDownloadLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        from: 0
                        to: 1048576
                        stepSize: 64
                        editable: true
                        value: settingsView.bwDownloadKib
                        onValueModified: settingsView.bwDownloadKib = value
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "network.bandwidth.download"
                    }
                }

                Label {
                    visible: settingsView.bwUploadKib > 0 && settingsView.bwUploadKib < 16
                    Layout.fillWidth: true
                    text: qsTr("Upload reciprocity floor: non-zero upload caps must be at least 16 KiB/s (or set to 0 for Unlimited).")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Rectangle {
                    Layout.fillWidth: true
                    height: 1
                    color: Theme.borderSubtle
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Day / Night Schedule Windows (%1)").arg(settingsView.bwSchedules.length)
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    Button {
                        objectName: "settingsBandwidthAddScheduleButton"
                        property string helpKey: "network.bandwidth.schedule"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("+ Add Schedule")
                        onClicked: settingsView.addBandwidthSchedule(false)
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 11; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                    }

                    Button {
                        objectName: "settingsBandwidthOvernightButton"
                        property string helpKey: "network.bandwidth.schedule"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("+ Overnight (23:00–06:00)")
                        onClicked: settingsView.addBandwidthSchedule(true)
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 11; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "network.bandwidth.schedule"
                }

                Label {
                    visible: settingsView.bwSchedules.length === 0
                    Layout.fillWidth: true
                    text: qsTr("No schedule windows configured. Global caps apply 24/7.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }

                Repeater {
                    model: settingsView.bwSchedules

                    delegate: Rectangle {
                        id: schedCard
                        required property var modelData
                        required property int index
                        readonly property bool overnightFlag: settingsView.isWindowOvernight(modelData.start_hhmm, modelData.end_hhmm)

                        Layout.fillWidth: true
                        implicitHeight: schedCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: schedCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceSm

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                TextField {
                                    objectName: "settingsScheduleLabelField"
                                    property string helpKey: "network.bandwidth.schedule"
                                    Accessible.name: qsTr("Schedule window label")
                                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                    Layout.fillWidth: true
                                    text: schedCard.modelData.label || ""
                                    onTextEdited: settingsView.updateBandwidthScheduleField(schedCard.index, "label", text)
                                    placeholderText: qsTr("Window label (e.g. Work Hours, Overnight)")
                                    placeholderTextColor: Theme.textMuted
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                }

                                Rectangle {
                                    visible: schedCard.overnightFlag
                                    implicitHeight: 22
                                    implicitWidth: ovLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.tierPublicGroup, 0.22)
                                    border.color: Theme.tierPublicGroup

                                    Label {
                                        id: ovLbl
                                        anchors.centerIn: parent
                                        text: qsTr("Overnight (+1d)")
                                        color: Theme.textPrimary
                                        font.pixelSize: 10
                                        font.bold: true
                                    }
                                }

                                CheckBox {
                                    objectName: "settingsScheduleUtcCheckBox"
                                    property string helpKey: "network.bandwidth.schedule"
                                    Accessible.name: qsTr("Use UTC for this schedule window")
                                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                    text: qsTr("UTC")
                                    checked: !!schedCard.modelData.use_utc
                                    onToggled: settingsView.updateBandwidthScheduleField(schedCard.index, "use_utc", checked)
                                    contentItem: Label {
                                        text: parent.text
                                        color: Theme.textSecondary
                                        font.pixelSize: 11
                                        leftPadding: parent.indicator.width + parent.spacing
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                Button {
                                    objectName: "settingsScheduleRemoveButton"
                                    property string helpKey: "network.bandwidth.schedule"
                                    Accessible.name: qsTr("Remove this schedule window")
                                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                    text: qsTr("Remove")
                                    onClicked: settingsView.removeBandwidthSchedule(schedCard.index)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                    contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: 11; leftPadding: Theme.spaceSm; rightPadding: Theme.spaceSm }
                                }
                            }

                            // Weekday pills (empty = Every Day)
                            Flow {
                                Layout.fillWidth: true
                                spacing: 6

                                Repeater {
                                    model: settingsView.weekdayLabels.length

                                    delegate: Button {
                                        id: dayPill
                                        required property int index
                                        readonly property bool activeDay: (schedCard.modelData.days_of_week || []).indexOf(index) >= 0

                                        objectName: "settingsScheduleDayPill"
                                        property string helpKey: "network.bandwidth.schedule"
                                        Accessible.name: qsTr("Toggle %1 for this schedule window").arg(dayPill.text)
                                        Accessible.checkable: true
                                        Accessible.checked: dayPill.activeDay
                                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                        implicitHeight: 26
                                        text: settingsView.weekdayLabels[index]
                                        onClicked: settingsView.toggleBandwidthScheduleDay(schedCard.index, index)
                                        background: Rectangle {
                                            radius: Theme.radiusPill
                                            color: dayPill.activeDay ? Theme.accent : Theme.bgElevated
                                            border.color: dayPill.activeDay ? Theme.accent : Theme.borderSubtle
                                        }
                                        contentItem: Label {
                                            text: dayPill.text
                                            color: dayPill.activeDay ? Theme.bgCanvas : Theme.textSecondary
                                            font.pixelSize: 10
                                            font.bold: true
                                            leftPadding: 10
                                            rightPadding: 10
                                            verticalAlignment: Text.AlignVCenter
                                        }
                                    }
                                }

                                Label {
                                    visible: (schedCard.modelData.days_of_week || []).length === 0
                                    text: qsTr("(Every Day)")
                                    color: Theme.textMuted
                                    font.pixelSize: 11
                                    topPadding: 5
                                }
                            }

                            GridLayout {
                                Layout.fillWidth: true
                                columns: settingsView.narrowLayout ? 2 : 4
                                columnSpacing: Theme.spaceSm
                                rowSpacing: Theme.spaceXs

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2
                                    Label { id: scheduleStartLabel; text: qsTr("Start (HH:MM)"); color: Theme.textMuted; font.pixelSize: 10 }
                                    TextField {
                                        objectName: "settingsScheduleStartField"
                                        property string helpKey: "network.bandwidth.schedule"
                                        Accessible.labelledBy: scheduleStartLabel
                                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                        Layout.fillWidth: true
                                        text: schedCard.modelData.start_hhmm || "09:00"
                                        onTextEdited: settingsView.updateBandwidthScheduleField(schedCard.index, "start_hhmm", text)
                                        placeholderText: "23:00"
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    }
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2
                                    Label { id: scheduleEndLabel; text: qsTr("End (HH:MM)"); color: Theme.textMuted; font.pixelSize: 10 }
                                    TextField {
                                        objectName: "settingsScheduleEndField"
                                        property string helpKey: "network.bandwidth.schedule"
                                        Accessible.labelledBy: scheduleEndLabel
                                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                        Layout.fillWidth: true
                                        text: schedCard.modelData.end_hhmm || "18:00"
                                        onTextEdited: settingsView.updateBandwidthScheduleField(schedCard.index, "end_hhmm", text)
                                        placeholderText: "06:00"
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontXs
                                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    }
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2
                                    Label { id: scheduleUploadLabel; text: qsTr("Upload KiB/s (0 or >=16)"); color: Theme.textMuted; font.pixelSize: 10 }
                                    SpinBox {
                                        objectName: "settingsScheduleUploadSpin"
                                        property string helpKey: "network.bandwidth.schedule"
                                        Accessible.labelledBy: scheduleUploadLabel
                                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                        Layout.fillWidth: true
                                        from: 0
                                        to: 1048576
                                        stepSize: 16
                                        editable: true
                                        value: Number(schedCard.modelData.upload_kib || 0)
                                        onValueModified: settingsView.updateBandwidthScheduleField(schedCard.index, "upload_kib", value)
                                    }
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 2
                                    Label { id: scheduleDownloadLabel; text: qsTr("Download KiB/s (0=Unl)"); color: Theme.textMuted; font.pixelSize: 10 }
                                    SpinBox {
                                        objectName: "settingsScheduleDownloadSpin"
                                        property string helpKey: "network.bandwidth.schedule"
                                        Accessible.labelledBy: scheduleDownloadLabel
                                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                        Layout.fillWidth: true
                                        from: 0
                                        to: 1048576
                                        stepSize: 64
                                        editable: true
                                        value: Number(schedCard.modelData.download_kib || 0)
                                        onValueModified: settingsView.updateBandwidthScheduleField(schedCard.index, "download_kib", value)
                                    }
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Item { Layout.fillWidth: true }

                    Button {
                        id: applyBwBtn
                        objectName: "settingsBandwidthApplyButton"
                        property string helpKey: "action.apply_bandwidth"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        enabled: !settingsView.bwSaving
                        text: settingsView.bwSaving ? qsTr("Applying...") : qsTr("Apply Bandwidth Policy")
                        onClicked: settingsView.saveBandwidthPolicy()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: applyBwBtn.hovered ? Theme.accentHover : Theme.accent
                        }
                        contentItem: Label {
                            text: applyBwBtn.text
                            color: Theme.bgCanvas
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.apply_bandwidth"
                }
            }
        }

        // Casting Card (UI Milestone 66.2/66.3)
        Rectangle {
            objectName: "settingsSection_casting"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: castingCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: castingCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Casting")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                CheckBox {
                    objectName: "settingsCastChromecastToggle"
                    property string helpKey: "cast.chromecast_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Enable casting to Chromecast and Google TV devices")
                    checked: settingsView.chromecastEnabled
                    onToggled: {
                        settingsView.chromecastEnabled = checked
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "cast.chromecast_enabled"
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
                        objectName: "settingsSection_playback"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                CheckBox {
                    objectName: "settingsPlaybackPreferGroupsToggle"
                    property string helpKey: "playback.prefer_peerpolis_groups"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.prefer_peerpolis_groups"
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        id: playbackQualityLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Quality Profile:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: qualityCombo
                        objectName: "settingsPlaybackQualityCombo"
                        property string helpKey: "playback.quality_profile"
                        Accessible.labelledBy: playbackQualityLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.quality_profile"
                    }

                    Label {
                        id: playbackFallbackLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("External Fallback Mode:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: fallbackCombo
                        objectName: "settingsPlaybackFallbackCombo"
                        property string helpKey: "playback.external_fallback_mode"
                        Accessible.labelledBy: playbackFallbackLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        model: [
                            { key: "auto", label: qsTr("Automatic (Query external addons when local sources cannot play)") },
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.external_fallback_mode"
                    }

                    Label {
                        id: playbackDeviceLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Output Device:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: deviceCombo
                        objectName: "settingsPlaybackDeviceCombo"
                        property string helpKey: "playback.audio_output_device_id"
                        Accessible.labelledBy: playbackDeviceLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.audio_output_device_id"
                    }
                }

                Label {
                    text: qsTr("Source Priority Order")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "playback.source_order"
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Local / Pool on-disk files always play first for instant zero-network startup.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                ColumnLayout {
                    objectName: "settingsSourceOrderList"
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs

                    Repeater {
                        model: settingsView.sourceOrder
                        delegate: Rectangle {
                            id: sourceOrderRow
                            required property int index
                            required property string modelData
                            readonly property var meta: settingsView.sourceOrderMeta(modelData)

                            Layout.fillWidth: true
                            implicitHeight: sourceOrderRowLayout.implicitHeight + Theme.spaceSm * 2
                            radius: Theme.radiusSm
                            color: Theme.bgSurface
                            border.color: Theme.borderSubtle
                            border.width: 1

                            RowLayout {
                                id: sourceOrderRowLayout
                                anchors.fill: parent
                                anchors.margins: Theme.spaceSm
                                spacing: Theme.spaceSm

                                Label {
                                    text: "#" + (sourceOrderRow.index + 1)
                                    color: Theme.accent
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    Layout.preferredWidth: 24
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 1
                                    Label {
                                        Layout.fillWidth: true
                                        text: sourceOrderRow.meta.title
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }
                                    Label {
                                        Layout.fillWidth: true
                                        text: sourceOrderRow.meta.subtitle
                                        color: Theme.textMuted
                                        font.pixelSize: 10
                                        wrapMode: Text.Wrap
                                    }
                                }

                                ToolButton {
                                    objectName: "settingsSourceOrderUp_" + sourceOrderRow.modelData
                                    property string helpKey: "playback.source_order"
                                    implicitWidth: 26
                                    implicitHeight: 26
                                    enabled: sourceOrderRow.index > 0
                                    Accessible.name: qsTr("Move %1 up").arg(sourceOrderRow.meta.title)
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    onClicked: settingsView.moveSourceOrder(sourceOrderRow.index, -1)
                                    contentItem: Icon {
                                        name: "arrow_upward"
                                        size: Theme.iconXs
                                        color: parent.enabled ? Theme.textPrimary : Theme.textMuted
                                    }
                                    background: Rectangle {
                                        radius: 4
                                        color: parent.hovered ? Theme.bgHover : "transparent"
                                    }
                                    HoverToolTip {
                                        text: qsTr("Move %1 higher in source priority").arg(sourceOrderRow.meta.title)
                                    }
                                }

                                ToolButton {
                                    objectName: "settingsSourceOrderDown_" + sourceOrderRow.modelData
                                    property string helpKey: "playback.source_order"
                                    implicitWidth: 26
                                    implicitHeight: 26
                                    enabled: sourceOrderRow.index < settingsView.sourceOrder.length - 1
                                    Accessible.name: qsTr("Move %1 down").arg(sourceOrderRow.meta.title)
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    onClicked: settingsView.moveSourceOrder(sourceOrderRow.index, 1)
                                    contentItem: Icon {
                                        name: "arrow_downward"
                                        size: Theme.iconXs
                                        color: parent.enabled ? Theme.textPrimary : Theme.textMuted
                                    }
                                    background: Rectangle {
                                        radius: 4
                                        color: parent.hovered ? Theme.bgHover : "transparent"
                                    }
                                    HoverToolTip {
                                        text: qsTr("Move %1 lower in source priority").arg(sourceOrderRow.meta.title)
                                    }
                                }
                            }
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: settingsSourceOrderSummaryLbl
                        objectName: "settingsSourceOrderSummary"
                        property bool hintStateBearing: true
                        readonly property string stateHint: qsTr("Current priority order applied to track and album sources")
                        readonly property string stateName: settingsView.sourceOrderSummaryText()
                        Layout.fillWidth: true
                        text: settingsView.sourceOrderSummaryText()
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        HoverToolTip { text: qsTr("Current priority order applied to track and album sources") }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: settingsSourceOrderSummaryLbl.stateName
                        Accessible.description: settingsSourceOrderSummaryLbl.stateHint
                    }

                    Button {
                        id: resetSourceOrderBtn
                        objectName: "settingsSourceOrderResetButton"
                        property string helpKey: "playback.source_order"
                        text: qsTr("Reset Order")
                        Accessible.name: qsTr("Reset source priority order")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        onClicked: settingsView.resetSourceOrder()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: resetSourceOrderBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: resetSourceOrderBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                        HoverToolTip { text: qsTr("Restore the default source priority order") }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: weakTorrentMinSeedersLbl
                        Layout.fillWidth: true
                        text: qsTr("Minimum Swarm Seeders")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    SpinBox {
                        id: weakTorrentMinSeedersSpin
                        objectName: "settingsWeakTorrentMinSeedersSpin"
                        property string helpKey: "playback.weak_torrent_min_seeders"
                        Accessible.labelledBy: weakTorrentMinSeedersLbl
                        Accessible.name: qsTr("Minimum Swarm Seeders")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        from: 1
                        to: 10
                        value: settingsView.weakTorrentMinSeeders
                        onValueModified: {
                            settingsView.weakTorrentMinSeeders = value
                            settingsView.saveSettings()
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "playback.weak_torrent_min_seeders"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: albumSourceBudgetLbl
                        Layout.fillWidth: true
                        text: qsTr("Album Source Budget")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    SpinBox {
                        id: albumSourceBudgetSpin
                        objectName: "settingsAlbumSourceBudgetSpin"
                        property string helpKey: "playback.album_source_budget_sec"
                        Accessible.labelledBy: albumSourceBudgetLbl
                        Accessible.name: qsTr("Album source search budget in seconds")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        from: 10
                        to: 120
                        stepSize: 5
                        value: settingsView.albumSourceBudgetSec
                        onValueModified: {
                            settingsView.albumSourceBudgetSec = value
                            settingsView.saveSettings()
                        }
                    }
                    Label {
                        text: "s"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "playback.album_source_budget_sec"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: trackSourceBudgetLbl
                        Layout.fillWidth: true
                        text: qsTr("Track Source Budget")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    SpinBox {
                        id: trackSourceBudgetSpin
                        objectName: "settingsTrackSourceBudgetSpin"
                        property string helpKey: "playback.track_source_budget_sec"
                        Accessible.labelledBy: trackSourceBudgetLbl
                        Accessible.name: qsTr("Track source search budget in seconds")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        from: 3
                        to: 30
                        stepSize: 1
                        value: settingsView.trackSourceBudgetSec
                        onValueModified: {
                            settingsView.trackSourceBudgetSec = value
                            settingsView.saveSettings()
                        }
                    }
                    Label {
                        text: "s"
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "playback.track_source_budget_sec"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: sourceBudgetSummaryLbl
                        objectName: "settingsSourceBudgetSummary"
                        property bool hintStateBearing: true
                        readonly property string stateHint: qsTr("Effective album and track source search budgets")
                        readonly property string stateName: settingsView.sourceBudgetSummaryText
                        Layout.fillWidth: true
                        text: settingsView.sourceBudgetSummaryText
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        HoverToolTip { text: qsTr("Effective album and track source search budgets") }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: sourceBudgetSummaryLbl.stateName
                        Accessible.description: sourceBudgetSummaryLbl.stateHint
                    }

                    Button {
                        id: resetSourceBudgetsBtn
                        objectName: "settingsSourceBudgetsResetButton"
                        property string helpKey: "playback.album_source_budget_sec"
                        text: qsTr("Reset Budgets")
                        Accessible.name: qsTr("Reset source search budgets")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        onClicked: settingsView.resetSourceBudgets()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: resetSourceBudgetsBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: resetSourceBudgetsBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                        HoverToolTip { text: qsTr("Restore the default album and track budgets") }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: youtubePreferredFormatLbl
                        Layout.fillWidth: true
                        text: qsTr("YouTube Music Audio Format")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }

                    ComboBox {
                        id: settingsYouTubeFormatCombo
                        objectName: "settingsYouTubeFormatCombo"
                        property string helpKey: "playback.youtube_preferred_format"
                        Accessible.labelledBy: youtubePreferredFormatLbl
                        Accessible.name: qsTr("YouTube Music Audio Format")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: settingsView.hasBridge && settingsView.youtubeSupported
                        model: [
                            { key: "opus", label: qsTr("Opus (Default)") },
                            { key: "m4a", label: qsTr("M4A (AAC)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.youtubePreferredFormat === "m4a" ? 1 : 0
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.setYouTubePreferredFormat(model[idx].key)
                            }
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "playback.youtube_preferred_format"
                }

                Label {
                    text: qsTr("Prefetch & Album Cache")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    font.bold: true
                }

                SettingsToggle {
                    objectName: "prefetchToggle"
                    property string helpKey: "playback.prefetch_enabled"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Prefetch the next track (starts ~20 s before the current track ends)")
                    checked: settingsView.playbackPrefetchEnabled
                    onToggled: {
                        settingsView.playbackPrefetchEnabled = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.prefetch_enabled"
                }

                SettingsToggle {
                    objectName: "prefetchTier4Toggle"
                    property string helpKey: "playback.prefetch_tier4"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Include external/Debrid sources in prefetch")
                    checked: settingsView.playbackPrefetchTier4
                    onToggled: {
                        settingsView.playbackPrefetchTier4 = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.prefetch_tier4"
                }

                SettingsToggle {
                    objectName: "warmOnAlbumViewToggle"
                    property string helpKey: "playback.warm_on_album_view"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Warm album sources when an album view opens")
                    checked: settingsView.playbackWarmOnAlbumView
                    onToggled: {
                        settingsView.playbackWarmOnAlbumView = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.warm_on_album_view"
                }

                SettingsToggle {
                    objectName: "preferDebridToggle"
                    property string helpKey: "playback.prefer_debrid_over_swarm"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Prefer Debrid over public swarm for eligible Tier 4 streams")
                    checked: settingsView.playbackPreferDebrid
                    onToggled: {
                        settingsView.playbackPreferDebrid = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.prefer_debrid_over_swarm"
                }

                SettingsToggle {
                    objectName: "albumAutoCacheToggle"
                    property string helpKey: "playback.album_auto_cache"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Auto-cache the full album when a track starts playing")
                    checked: settingsView.playbackAlbumAutoCache
                    onToggled: {
                        settingsView.playbackAlbumAutoCache = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.album_auto_cache"
                }

                SettingsToggle {
                    objectName: "settingsRememberPlaybackSessionSwitch"
                    property string helpKey: "playback.remember_session"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Remember playback session")
                    checked: settingsView.playbackSessionRemember
                    onToggled: {
                        settingsView.playbackSessionRemember = checked
                        settingsView.saveSettings()
                        settingsView.refreshPlaybackSessionStatus()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.remember_session"
                }

                Label {
                    objectName: "settingsPlaybackSessionStatusLabel"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    text: settingsView.playbackSessionStatusText
                    color: settingsView.playbackSessionLastError.length > 0 ? Theme.statusError : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "playback.session_status"
                }

                SettingsToggle {
                    objectName: "settingsContinuityEnabledSwitch"
                    property string helpKey: "continuity.enabled"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Share playback with my other devices")
                    checked: settingsView.continuityEnabled
                    onToggled: {
                        settingsView.continuityEnabled = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "continuity.enabled"
                }

                SettingsToggle {
                    objectName: "settingsContinuityPromptSwitch"
                    property string helpKey: "continuity.prompt"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Offer to continue when I open the app")
                    checked: settingsView.continuityPromptOnLaunch
                    enabled: settingsView.continuityEnabled
                    onToggled: {
                        settingsView.continuityPromptOnLaunch = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "continuity.prompt"
                }

                Label {
                    objectName: "settingsContinuityStatusLabel"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    text: settingsView.continuityStatusText
                    color: settingsView.continuitySupported ? Theme.textSecondary : Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    readonly property string stateName: text
                    readonly property string stateHint: qsTr("Cross-device continuity shares this device's playback through your account's private group so your other devices can continue it, always paused.")
                    Accessible.role: Accessible.StaticText
                    Accessible.name: stateName
                    Accessible.description: stateHint

                    HoverToolTip { text: parent.stateHint }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "continuity.status"
                }

                RowLayout {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    spacing: Theme.spaceSm
                    Button {
                        objectName: "settingsContinuityOpenDevicesButton"
                        property string helpKey: "action.continuity_devices"
                        text: qsTr("Your devices")
                        implicitHeight: Theme.touchTargetMin
                        Accessible.name: qsTr("Your devices")
                        Accessible.description: qsTr("Opens the list of devices that last reported playback")
                        onClicked: settingsView.openContinuityRequested()
                        HoverToolTip { text: qsTr("See and continue from your other devices") }
                    }
                    Item { Layout.fillWidth: true }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "action.continuity_devices"
                }

                // UI Milestone 70: remote playback target
                Label {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    Layout.topMargin: Theme.spaceMd
                    text: qsTr("Remote control")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                    Accessible.role: Accessible.Heading
                    Accessible.name: text
                }

                SettingsToggle {
                    objectName: "settingsRemoteControlToggle"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "remote_control.enabled"
                    Accessible.description: SettingsHelp.describe("remote_control.enabled")
                    toggleText: qsTr("Allow other devices to control playback on this device")
                    checked: settingsView.remoteControlEnabled
                    enabled: settingsView.remoteControlCapability
                    onToggled: {
                        settingsView.remoteControlEnabled = checked
                        settingsView.saveRemoteControlSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "remote_control.enabled"
                }

                Label {
                    objectName: "settingsRemoteControlStatusLabel"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    text: settingsView.remoteControlStatusText
                    color: settingsView.remoteControlCapability ? Theme.textSecondary : Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    readonly property string stateName: text
                    readonly property string stateHint: qsTr("Remote playback control lets a phone browser with a console token drive this player after you allow it. You can revoke access at any time.")
                    Accessible.role: Accessible.StaticText
                    Accessible.name: stateName
                    Accessible.description: stateHint

                    HoverToolTip { text: parent.stateHint }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "remote_control.status"
                }

                SettingsToggle {
                    objectName: "settingsRemoteControlToastsToggle"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "remote_control.toasts"
                    Accessible.description: SettingsHelp.describe("remote_control.toasts")
                    toggleText: qsTr("Notify me when another device controls playback")
                    checked: settingsView.remoteControlToasts
                    enabled: settingsView.remoteControlCapability
                    onToggled: {
                        settingsView.remoteControlToasts = checked
                        settingsView.saveRemoteControlSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "remote_control.toasts"
                }

                Label {
                    objectName: "settingsRemoteControlConsentSummary"
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    text: settingsView.remoteControlConsentSummary
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    visible: settingsView.remoteControlConsents.length > 0
                    spacing: Theme.spaceXs

                    Repeater {
                        model: settingsView.remoteControlConsents

                        delegate: RowLayout {
                            id: remoteConsentRow
                            required property var modelData
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: {
                                    var label = remoteConsentRow.modelData && remoteConsentRow.modelData.label
                                        ? String(remoteConsentRow.modelData.label) : qsTr("Unknown controller")
                                    var scopes = remoteConsentRow.modelData && remoteConsentRow.modelData.scopes
                                        ? remoteConsentRow.modelData.scopes.join(", ") : qsTr("transport")
                                    return qsTr("%1 — %2").arg(label).arg(scopes)
                                }
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }

                            Button {
                                objectName: "settingsRemoteControlRevokeButton_" + (remoteConsentRow.modelData && remoteConsentRow.modelData.token_id
                                                                                     ? remoteConsentRow.modelData.token_id : "")
                                property string helpKey: "action.remote_control_revoke"
                                text: qsTr("Revoke")
                                implicitHeight: Theme.touchTargetMin
                                Accessible.name: qsTr("Revoke remote control for %1").arg(remoteConsentRow.modelData && remoteConsentRow.modelData.label
                                                                                         ? remoteConsentRow.modelData.label : qsTr("this controller"))
                                Accessible.description: qsTr("The controller must ask again before it can control this player")
                                onClicked: settingsView.revokeRemoteConsent(remoteConsentRow.modelData.token_id)
                                HoverToolTip { text: qsTr("Revoke this controller") }
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Button {
                            objectName: "settingsRemoteControlRevokeAll"
                            property string helpKey: "action.remote_control_revoke_all"
                            text: qsTr("Revoke all controllers")
                            implicitHeight: Theme.touchTargetMin
                            Accessible.name: text
                            Accessible.description: qsTr("Every controller must ask again before it can control this player")
                            onClicked: settingsView.revokeAllRemoteConsents()
                            HoverToolTip { text: qsTr("Remove every allowed controller") }
                        }
                        Item { Layout.fillWidth: true }
                    }
                }

                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "action.remote_control_revoke"
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "action.remote_control_revoke_all"
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    visible: settingsView.continuityNeverAskIds.length > 0
                    spacing: Theme.spaceXs

                    Label {
                        objectName: "settingsContinuityNeverAskHeading"
                        Layout.fillWidth: true
                        text: qsTr("Devices that won't offer a launch prompt")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Repeater {
                        model: settingsView.continuityNeverAskIds

                        delegate: RowLayout {
                            id: neverAskRow
                            required property string modelData

                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            Label {
                                Layout.fillWidth: true
                                text: settingsView.continuityDeviceName(neverAskRow.modelData)
                                color: Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideRight
                            }

                            Button {
                                objectName: "continuityNeverAskForget_" + neverAskRow.modelData
                                property string helpKey: "continuity.never_ask"
                                text: qsTr("Ask again")
                                implicitHeight: Theme.touchTargetMin
                                Accessible.name: qsTr("Ask again about %1").arg(settingsView.continuityDeviceName(neverAskRow.modelData))
                                Accessible.description: qsTr("Restores the launch offer for this device")
                                onClicked: settingsView.setContinuityNeverAsk(neverAskRow.modelData, false)
                                HoverToolTip { text: qsTr("Offer this device on launch again") }
                            }
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    visible: settingsView.continuityNeverAskIds.length > 0
                    helpKey: "continuity.never_ask"
                }

                SettingsToggle {
                    objectName: "wifiOnlyAlbumCacheToggle"
                    property string helpKey: "network.wifi_only_album_cache"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Wi-Fi only album cache")
                    checked: settingsView.networkWifiOnlyAlbumCache
                    onToggled: {
                        settingsView.networkWifiOnlyAlbumCache = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.wifi_only_album_cache"
                }

                SettingsToggle {
                    objectName: "prefetchOnMeteredToggle"
                    property string helpKey: "network.prefetch_on_metered"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    toggleText: qsTr("Prefetch on metered networks")
                    checked: settingsView.networkPrefetchOnMetered
                    onToggled: {
                        settingsView.networkPrefetchOnMetered = checked
                        settingsView.saveSettings()
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.prefetch_on_metered"
                }

                DebridCloudSettings {
                    id: debridCloudSettings
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Album caching fills peerpolisd's stream cache for the rest of the album at the lowest priority. It is not an offline download and can be evicted by the daemon.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "albumCacheSummary"
                    Layout.fillWidth: true
                    visible: settingsView.albumCacheSummary.length > 0
                    text: settingsView.albumCacheSummary
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: openAddonsBtn
                        objectName: "settingsPlaybackManageAddonsButton"
                        property string helpKey: "action.manage_addons"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Manage Addons & Search Plugins...")
                        onClicked: settingsView.openAddons()
                        background: Rectangle { radius: Theme.radiusPill; color: openAddonsBtn.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: openAddonsBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.manage_addons"
                }
            }
        }

        // Trackers Card (UI Milestone 14)
        TrackerSettingsSection {
            id: trackerSettings
            objectName: "trackerSettingsSection"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            offlineMode: settingsView.offlineModeForced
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
                        objectName: "settingsSection_audiophile"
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
                        id: audiophileBackendLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Audio Engine Backend:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: backendCombo
                        objectName: "settingsAudiophileBackendCombo"
                        property string helpKey: "playback.audio_backend"
                        Accessible.labelledBy: audiophileBackendLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.audio_backend"
                    }

                    Label {
                        id: audiophileGaplessLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Gapless Playback:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: gaplessSwitch
                        objectName: "settingsAudiophileGaplessSwitch"
                        property string helpKey: "playback.gapless_enabled"
                        Accessible.labelledBy: audiophileGaplessLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.gapless_enabled"
                    }

                    Label {
                        id: audiophileCrossfadeLabel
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
                            objectName: "settingsAudiophileCrossfadeSlider"
                            property string helpKey: "playback.crossfade_sec"
                            Accessible.labelledBy: audiophileCrossfadeLabel
                            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        helpKey: "playback.crossfade_sec"
                    }

                    // UI Milestone 64: persisted playback speed.
                    Label {
                        id: playbackSpeedLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Playback Speed:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Slider {
                            id: playbackSpeedSlider
                            objectName: "settingsPlaybackSpeedSlider"
                            property string helpKey: "playback.speed"
                            Accessible.labelledBy: playbackSpeedLabel
                            Accessible.description: qsTr("Playback rate, from half speed to double speed. It survives track changes and is restored on the next launch.")
                            Layout.fillWidth: true
                            from: 0.5
                            to: 2.0
                            stepSize: 0.05
                            value: settingsView.playbackSpeed
                            onMoved: {
                                settingsView.playbackSpeed = Math.round(value * 20) / 20
                                if (settingsView.hasCtrl) {
                                    audioController.setPlaybackSpeed(settingsView.playbackSpeed)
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
                            text: settingsView.playbackSpeed.toFixed(2) + "×"
                            color: Math.abs(settingsView.playbackSpeed - 1.0) > 0.001 ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            font.bold: Math.abs(settingsView.playbackSpeed - 1.0) > 0.001
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        helpKey: "playback.speed"
                    }

                    // UI Milestone 64: optional silence skipping.
                    Label {
                        id: silenceSkipLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Skip Silence:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: silenceSkipSwitch
                        objectName: "settingsSilenceSkipSwitch"
                        property string helpKey: "playback.silence_skip"
                        Accessible.labelledBy: silenceSkipLabel
                        Accessible.description: qsTr("Trims leading and interior near-silent passages at playback time. Files are never modified. The preference is saved, but it is inactive on the Qt Multimedia fallback, which has no audio filter graph.")
                        enabled: !settingsView.hasCtrl || audioController.supportsSilenceSkip
                        text: qsTr("Skip near-silent passages")
                        checked: settingsView.silenceSkip
                        onToggled: {
                            settingsView.silenceSkip = checked
                            if (settingsView.hasCtrl && audioController.supportsSilenceSkip) {
                                audioController.setSilenceSkipEnabled(checked)
                            }
                            settingsView.saveSettings()
                        }
                        contentItem: Label {
                            text: silenceSkipSwitch.text
                            color: settingsView.silenceSkip ? Theme.textPrimary : Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            leftPadding: silenceSkipSwitch.indicator.width + silenceSkipSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                            wrapMode: Text.Wrap
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.silence_skip"
                    }

                    // UI M84: pause when the user mutes, so silence is intentional.
                    Label {
                        id: pauseOnMuteLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Pause When Muted:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: pauseOnMuteSwitch
                        objectName: "settingsPauseOnMuteSwitch"
                        property string helpKey: "playback.pause_on_mute"
                        Accessible.labelledBy: pauseOnMuteLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Pause playback when muted")
                        checked: settingsView.pauseOnMute
                        onToggled: {
                            settingsView.pauseOnMute = checked
                            if (settingsView.hasCtrl) audioController.pauseOnMute = checked
                            settingsView.saveSettings()
                        }
                        contentItem: Label {
                            text: pauseOnMuteSwitch.text
                            color: settingsView.pauseOnMute ? Theme.textPrimary : Theme.textSecondary
                            font.pixelSize: Theme.fontSm
                            leftPadding: pauseOnMuteSwitch.indicator.width + pauseOnMuteSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                            wrapMode: Text.Wrap
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.pause_on_mute"
                    }

                    Label {
                        objectName: "settingsSilenceSkipStatus"
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        visible: settingsView.hasCtrl && !audioController.supportsSilenceSkip
                        text: qsTr("Inactive with Qt Multimedia: your preference is saved and takes effect when the libmpv backend is active.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        Accessible.name: text
                    }

                    Label {
                        id: audiophileReplayGainLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("ReplayGain Normalization:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: replayGainCombo
                        objectName: "settingsAudiophileReplayGainCombo"
                        property string helpKey: "playback.replaygain_mode"
                        Accessible.labelledBy: audiophileReplayGainLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.replaygain_mode"
                    }

                    Label {
                        id: audiophilePreampLabel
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
                            objectName: "settingsAudiophileReplayGainPreampSlider"
                            property string helpKey: "playback.replaygain_preamp_db"
                            Accessible.labelledBy: audiophilePreampLabel
                            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        helpKey: "playback.replaygain_preamp_db"
                    }

                    Label {
                        id: audiophileClippingLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        Layout.fillWidth: settingsView.narrowLayout
                        text: qsTr("Prevent Clipping:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        id: clipGuardSwitch
                        objectName: "settingsAudiophileClippingSwitch"
                        property string helpKey: "playback.replaygain_prevent_clipping"
                        Accessible.labelledBy: audiophileClippingLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "playback.replaygain_prevent_clipping"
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
                        objectName: "settingsAudiophileEqualizerButton"
                        property string helpKey: "action.equalizer"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.equalizer"
                }
            }
        }

        // Offline & Network Profiles Card (UI Milestone 7)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: networkCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: networkCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                // UI M78: address-family (IPv4/IPv6) preference.
                Rectangle {
                    Layout.fillWidth: true
                    implicitHeight: ipCol.implicitHeight + Theme.spaceMd * 2
                    radius: Theme.radiusMd
                    color: Theme.bgElevated
                    border.color: Theme.borderSubtle
                    border.width: 1

                    ColumnLayout {
                        id: ipCol
                        anchors.fill: parent
                        anchors.margins: Theme.spaceMd
                        spacing: Theme.spaceXs

                        Label {
                            text: qsTr("Address family (IPv6 / IPv4)")
                            color: Theme.textPrimary
                            font.bold: true
                            font.pixelSize: Theme.fontSm
                        }

                        RowLayout {
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm

                            ComboBox {
                                id: ipPreferenceCombo
                                objectName: "settingsIPPreferenceCombo"
                                property string helpKey: "network.ip_preference"
                                Layout.fillWidth: true
                                enabled: settingsView.ipPreferenceSupported
                                model: [
                                    { key: "auto", label: qsTr("Auto (prefer IPv6 when available)") },
                                    { key: "ipv4", label: qsTr("Prefer IPv4") },
                                    { key: "ipv6", label: qsTr("Prefer IPv6") }
                                ]
                                textRole: "label"
                                valueRole: "key"
                                currentIndex: settingsView.ipPreference === "ipv4" ? 1 : (settingsView.ipPreference === "ipv6" ? 2 : 0)
                                Accessible.name: qsTr("Address family preference")
                                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                onActivated: settingsView.ipPreference = currentValue
                            }

                            Button {
                                objectName: "settingsIPPreferenceSave"
                                property string helpKey: "network.ip_preference_save"
                                text: settingsView.pendingIPPreferenceSetReqId.length > 0 ? qsTr("Saving…") : qsTr("Save")
                                enabled: settingsView.ipPreferenceSupported && settingsView.pendingIPPreferenceSetReqId.length === 0
                                Accessible.name: qsTr("Save address family preference")
                                Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                                onClicked: settingsView.saveIPPreference(settingsView.ipPreference)
                            }
                        }

                        HelpText {
                            Layout.fillWidth: true
                            helpKey: "network.ip_preference"
                        }

                        HelpText {
                            Layout.fillWidth: true
                            visible: false
                            helpKey: "network.ip_preference_save"
                        }

                        Label {
                            objectName: "settingsIPPreferenceStatus"
                            Layout.fillWidth: true
                            text: settingsView.ipStatusMessage.length > 0
                                ? settingsView.ipStatusMessage
                                : (settingsView.ipPreferenceSupported ? qsTr("Loading network address families…") : qsTr("Update peerpolisd to choose an address family."))
                            color: settingsView.ipRestartRequired || settingsView.ipFallback ? Theme.statusWarning : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Offline Mode & Network Profiles")
                        objectName: "settingsSection_network"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: netProfileBadge.implicitWidth + 16
                        radius: Theme.radiusPill
                        color: settingsView.offlineModeForced || settingsView.simConnectionType === "offline"
                            ? Theme.tintColor(Theme.statusWarning, 0.22)
                            : Theme.tintColor(Theme.accent, 0.20)
                        border.color: settingsView.offlineModeForced || settingsView.simConnectionType === "offline"
                            ? Theme.statusWarning
                            : Theme.accent

                        Label {
                            id: netProfileBadge
                            anchors.centerIn: parent
                            text: (settingsView.offlineModeForced || settingsView.simConnectionType === "offline")
                                ? qsTr("OFFLINE ONLY")
                                : qsTr("%1 • %2").arg(settingsView.simConnectionType.toUpperCase()).arg(settingsView.effectiveQualityProfile.toUpperCase())
                            color: Theme.textPrimary
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                Switch {
                    id: offlineModeSwitch
                    objectName: "settingsNetworkOfflineModeSwitch"
                    property string helpKey: "network.offline_mode_forced"
                    Accessible.name: qsTr("Offline mode")
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    checked: settingsView.offlineModeForced
                    text: checked ? qsTr("Offline Mode Forced (play pinned local files only; skip remote queries)") : qsTr("Online (resolve local pins + PeerPolis groups)")
                    onToggled: settingsView.setOfflineMode(checked)
                    contentItem: Label {
                        text: offlineModeSwitch.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: offlineModeSwitch.indicator.width + offlineModeSwitch.spacing
                        verticalAlignment: Text.AlignVCenter
                        wrapMode: Text.Wrap
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.offline_mode_forced"
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        id: networkWifiQualityLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        text: qsTr("Wi-Fi Quality Profile:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        objectName: "settingsNetworkWifiQualityCombo"
                        property string helpKey: "network.wifi_quality_profile"
                        Accessible.labelledBy: networkWifiQualityLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        model: [
                            { key: "lossless", label: qsTr("Lossless First (FLAC / WAV)") },
                            { key: "balanced", label: qsTr("Balanced (Opus / MP3 320k)") },
                            { key: "fastest", label: qsTr("Fastest Start (Highest Seeds)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.wifiQualityProfile === "balanced" ? 1 : (settingsView.wifiQualityProfile === "fastest" ? 2 : 0)
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.wifiQualityProfile = model[idx].key
                                settingsView.saveSettings()
                            }
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "network.wifi_quality_profile"
                    }

                    Label {
                        id: networkMeteredQualityLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        text: qsTr("Metered / Cellular Profile:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        objectName: "settingsNetworkMeteredQualityCombo"
                        property string helpKey: "network.metered_quality_profile"
                        Accessible.labelledBy: networkMeteredQualityLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        model: [
                            { key: "lossless", label: qsTr("Lossless First (FLAC / WAV)") },
                            { key: "balanced", label: qsTr("Balanced (Opus / MP3 320k)") },
                            { key: "fastest", label: qsTr("Fastest Start (Highest Seeds)") }
                        ]
                        textRole: "label"
                        currentIndex: settingsView.meteredQualityProfile === "lossless" ? 0 : (settingsView.meteredQualityProfile === "fastest" ? 2 : 1)
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                settingsView.meteredQualityProfile = model[idx].key
                                settingsView.saveSettings()
                            }
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "network.metered_quality_profile"
                    }
                }

                CheckBox {
                    objectName: "settingsNetworkWifiOnlyTier0Toggle"
                    property string helpKey: "network.wifi_only_tier0_sync"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Wi-Fi only for background Tier 0 Self-Group library sync")
                    checked: settingsView.wifiOnlyTier0Sync
                    onToggled: { settingsView.wifiOnlyTier0Sync = checked; settingsView.saveSettings() }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.wifi_only_tier0_sync"
                }

                CheckBox {
                    objectName: "settingsNetworkWifiOnlySeedingToggle"
                    property string helpKey: "network.wifi_only_proactive_seeding"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Wi-Fi only for proactive group/channel pool seeding")
                    checked: settingsView.wifiOnlyProactiveSeeding
                    onToggled: { settingsView.wifiOnlyProactiveSeeding = checked; settingsView.saveSettings() }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.wifi_only_proactive_seeding"
                }

                CheckBox {
                    objectName: "settingsNetworkChargingOnlyToggle"
                    property string helpKey: "network.charging_only_sync"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Only run background sync while device is charging")
                    checked: settingsView.chargingOnlySync
                    onToggled: { settingsView.chargingOnlySync = checked; settingsView.saveSettings() }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "network.charging_only_sync"
                }

                Rectangle { Layout.fillWidth: true; height: 1; color: Theme.borderSubtle }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        text: qsTr("Network State Control:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                    }

                    Repeater {
                        model: [
                            { key: "wifi", label: qsTr("Wi-Fi") },
                            { key: "metered", label: qsTr("Metered") },
                            { key: "offline", label: qsTr("Offline") }
                        ]
                        delegate: Button {
                            id: simNetBtn
                            required property var modelData
                            readonly property bool active: settingsView.simConnectionType === modelData.key
                            objectName: "settingsNetworkSimulatedPill"
                            property string helpKey: "network.state.simulated"
                            Accessible.name: qsTr("Simulate %1 connection").arg(modelData.label)
                            Accessible.checkable: true
                            Accessible.checked: simNetBtn.active
                            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                            text: modelData.label
                            implicitHeight: 28
                            onClicked: settingsView.updateSimulatedNetwork(modelData.key, settingsView.simIsCharging)
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: simNetBtn.active ? Theme.accent : (simNetBtn.hovered ? Theme.bgHover : Theme.bgSurface)
                                border.color: simNetBtn.active ? Theme.accent : Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: simNetBtn.text
                                color: simNetBtn.active ? Theme.bgCanvas : Theme.textPrimary
                                font.pixelSize: Theme.fontXs
                                font.bold: simNetBtn.active
                                leftPadding: 10; rightPadding: 10
                            }
                        }
                    }

                    CheckBox {
                        objectName: "settingsNetworkSimulatedChargingToggle"
                        property string helpKey: "network.state.simulated"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Charging")
                        checked: settingsView.simIsCharging
                        onToggled: settingsView.updateSimulatedNetwork(settingsView.simConnectionType, checked)
                        contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "network.state.simulated"
                }
            }
        }

        // Content Library (peerpolisd) Card (UI Milestone 27)
        Rectangle {
            objectName: "libraryCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: libraryCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: libraryCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Content Library (peerpolisd)")
                        objectName: "settingsSection_library"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Label {
                        visible: settingsView.libraryLoading
                        text: qsTr("Loading…")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    Button {
                        id: libraryRefreshBtn
                        objectName: "libraryRefreshButton"
                        property string helpKey: "action.storage_refresh"
                        Accessible.name: qsTr("Refresh content library information")
                        Accessible.description: qsTr("Re-read the daemon library root, free space, pin counts and migration state")
                        enabled: !settingsView.libraryLoading && !settingsView.libraryBusy
                        text: qsTr("Refresh")
                        HoverToolTip { text: qsTr("Re-read library configuration from peerpolisd") }
                        onClicked: settingsView.loadLibraryConfig()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label {
                            text: libraryRefreshBtn.text
                            color: libraryRefreshBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("peerpolisd owns a single canonical library: deliberate downloads, album auto-cache and prefetch are pins there, never a second client-side copy.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                CapabilityNotice {
                    objectName: "libraryCapabilityNotice"
                    probed: settingsView.libraryLoaded
                    supported: settingsView.librarySupported
                    message: qsTr("This peerpolisd build does not expose the unified content library.")
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    visible: settingsView.librarySupported
                        && (settingsView.libraryLoaded || settingsView.libraryMigrationVisible)
                    spacing: Theme.spaceXs

                    Label {
                        objectName: "libraryActivePath"
                        Layout.fillWidth: true
                        text: qsTr("Active library root: %1").arg(settingsView.libraryActiveDir.length > 0
                            ? settingsView.libraryActiveDir : qsTr("(unknown)"))
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        elide: Text.ElideMiddle
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceLg

                        Label {
                            objectName: "libraryFreeSpace"
                            text: qsTr("Free space: %1").arg(settingsView.libraryFmtBytes(Number(settingsView.libraryConfig.free_bytes || 0)))
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }

                        Label {
                            objectName: "libraryStatsSummary"
                            text: qsTr("Items: %1 • Used: %2")
                                .arg(Number(settingsView.libraryStats.items || 0))
                                .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryStats.bytes || 0)))
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                        }
                    }

                    Label {
                        objectName: "libraryDuplicatesPrevented"
                        Layout.fillWidth: true
                        text: qsTr("Duplicates prevented: %1 reclaimed • %2 dedupe hit(s)")
                            .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryStats.duplicates_prevented_bytes || 0)))
                            .arg(Number(settingsView.libraryStats.dedupe_hits || 0))
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }

                    Label {
                        objectName: "libraryPinsByKind"
                        Layout.fillWidth: true
                        text: qsTr("Offline pins: %1 downloaded • %2 auto-cache • %3 prefetch • %4 missing")
                            .arg(Number(settingsView.libraryStats.pins_deliberate || 0))
                            .arg(Number(settingsView.libraryStats.pins_auto_cache || 0))
                            .arg(Number(settingsView.libraryStats.pins_prefetch || 0))
                            .arg(Number(settingsView.libraryStats.missing || 0))
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Rectangle {
                        objectName: "libraryRestartNotice"
                        visible: settingsView.libraryRestartRequired
                        Layout.fillWidth: true
                        implicitHeight: libraryRestartLabel.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.tintColor(Theme.statusWarning, 0.16)
                        border.color: Theme.statusWarning
                        border.width: 1
                        Label {
                            id: libraryRestartLabel
                            objectName: "libraryRestartNoticeText"
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            text: qsTr("The configured library folder differs from the active one. Restart peerpolisd to apply it.")
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    Label {
                        id: libraryFolderLabel
                        Layout.fillWidth: true
                        text: qsTr("Change library folder:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        TextField {
                            id: libraryFolderField
                            objectName: "libraryFolderField"
                            property string helpKey: "offline.dir"
                            Accessible.labelledBy: libraryFolderLabel
                            Accessible.name: qsTr("Content library folder")
                            Accessible.description: qsTr("Absolute path where peerpolisd stores canonical library files. The daemon validates the path before applying it and may need a restart.")
                            Layout.fillWidth: true
                            text: settingsView.libraryFolderInput
                            selectByMouse: true
                            placeholderText: qsTr("/path/to/library")
                            placeholderTextColor: Theme.textMuted
                            color: Theme.textPrimary
                            onTextEdited: settingsView.libraryFolderInput = text
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        }

                        Button {
                            id: libraryBrowseBtn
                            objectName: "libraryFolderBrowseButton"
                            property string helpKey: "offline.path_actions"
                            Accessible.name: qsTr("Browse for library folder")
                            Accessible.description: qsTr("Pick a folder on this device; nothing is saved until Apply is pressed")
                            enabled: !settingsView.libraryBusy
                            text: qsTr("Browse...")
                            onClicked: libraryFolderDialog.open()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label {
                                text: libraryBrowseBtn.text
                                color: libraryBrowseBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                leftPadding: 10
                                rightPadding: 10
                            }
                        }

                        Button {
                            id: libraryApplyBtn
                            objectName: "libraryApplyButton"
                            property string helpKey: "storage.path_actions"
                            Accessible.name: qsTr("Apply the library folder")
                            Accessible.description: qsTr("Persist the new library root through peerpolisd; the active library moves only after a daemon restart")
                            enabled: !settingsView.libraryBusy && settingsView.libraryFolderInput.trim().length > 0
                                && settingsView.libraryFolderInput.trim() !== settingsView.libraryConfiguredDir
                            text: qsTr("Apply")
                            onClicked: settingsView.applyLibraryFolder()
                            background: Rectangle {
                                radius: Theme.radiusPill
                                color: libraryApplyBtn.enabled ? Theme.accent : Theme.bgElevated
                                border.color: libraryApplyBtn.enabled ? Theme.accent : Theme.borderSubtle
                            }
                            contentItem: Label {
                                text: libraryApplyBtn.text
                                color: libraryApplyBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                font.bold: true
                                font.pixelSize: Theme.fontXs
                                leftPadding: 12
                                rightPadding: 12
                            }
                        }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        helpKey: "offline.dir"
                    }
                    HelpText {
                        Layout.fillWidth: true
                        helpKey: "storage.path_actions"
                    }

                    // UI Milestone 37: auto-promotion policy and promotion/dedupe telemetry.
                    ColumnLayout {
                        Layout.fillWidth: true
                        visible: settingsView.librarySupported && settingsView.libraryLoaded
                        spacing: Theme.spaceXs

                        Rectangle {
                            Layout.fillWidth: true
                            implicitHeight: 1
                            color: Theme.borderSubtle
                        }

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Auto-promotion policy")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }

                        CapabilityNotice {
                            objectName: "libraryPolicyCapabilityNotice"
                            probed: settingsView.libraryLoaded && settingsView.librarySupported
                            supported: settingsView.libraryPolicySupported
                            message: settingsView.libraryPolicyMessage.length > 0
                                ? settingsView.libraryPolicyMessage
                                : qsTr("Auto-promotion policy controls require peerpolisd 0.31.0 or newer.")
                        }

                        ColumnLayout {
                            Layout.fillWidth: true
                            visible: settingsView.libraryPolicySupported
                            spacing: Theme.spaceXs

                            Label {
                                objectName: "libraryPolicyBudgetSummary"
                                Layout.fillWidth: true
                                text: qsTr("Auto-cache budget: %1 (authority: %2)")
                                    .arg(settingsView.libraryFmtBytes(settingsView.libraryAutoCacheMaxTotalBytes))
                                    .arg(settingsView.libraryAutoCacheBudgetAuthority.length > 0
                                        ? settingsView.libraryAutoCacheBudgetAuthority : "library")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Rectangle {
                                objectName: "libraryPolicyRestartNotice"
                                visible: settingsView.libraryPolicyRestartRequired
                                Layout.fillWidth: true
                                implicitHeight: libraryPolicyRestartLabel.implicitHeight + Theme.spaceSm * 2
                                radius: Theme.radiusSm
                                color: Theme.tintColor(Theme.statusWarning, 0.16)
                                border.color: Theme.statusWarning
                                border.width: 1
                                Label {
                                    id: libraryPolicyRestartLabel
                                    anchors.fill: parent
                                    anchors.margins: Theme.spaceSm
                                    text: qsTr("Policy changes were saved, but peerpolisd needs a restart to apply them.")
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }
                            }

                            Switch {
                                id: libraryAutoPromoteSwitch
                                objectName: "libraryAutoPromoteSwitch"
                                property string helpKey: "library.auto_promote"
                                Accessible.name: qsTr("Auto-promote verified external and Debrid fills")
                                Accessible.description: SettingsHelp.describe(helpKey)
                                text: checked
                                    ? qsTr("Auto-promote verified fills into library")
                                    : qsTr("Disabled (keep fills in stream cache only)")
                                checked: settingsView.libraryDraftAutoPromote
                                onToggled: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftAutoPromote = checked
                                onCheckedChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftAutoPromote = checked
                            }
                            HelpText {
                                Layout.fillWidth: true
                                helpKey: "library.auto_promote"
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceMd

                                Label {
                                    text: qsTr("Allowed origins:")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                CheckBox {
                                    id: libraryOriginDebridCheck
                                    objectName: "libraryOriginDebridCheck"
                                    property string helpKey: "library.auto_promote_origins"
                                    Accessible.name: qsTr("Auto-promote Debrid fills")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    text: qsTr("Debrid")
                                    checked: settingsView.libraryDraftOriginDebrid
                                    onToggled: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftOriginDebrid = checked
                                    onCheckedChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftOriginDebrid = checked
                                    contentItem: Label {
                                        text: parent.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        leftPadding: parent.indicator.width + parent.spacing
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                CheckBox {
                                    id: libraryOriginExternalCheck
                                    objectName: "libraryOriginExternalCheck"
                                    property string helpKey: "library.auto_promote_origins"
                                    Accessible.name: qsTr("Auto-promote External fills")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    text: qsTr("External")
                                    checked: settingsView.libraryDraftOriginExternal
                                    onToggled: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftOriginExternal = checked
                                    onCheckedChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftOriginExternal = checked
                                    contentItem: Label {
                                        text: parent.text
                                        color: Theme.textPrimary
                                        font.pixelSize: Theme.fontSm
                                        leftPadding: parent.indicator.width + parent.spacing
                                        verticalAlignment: Text.AlignVCenter
                                    }
                                }

                                Item { Layout.fillWidth: true }
                            }
                            HelpText {
                                Layout.fillWidth: true
                                helpKey: "library.auto_promote_origins"
                            }

                            GridLayout {
                                Layout.fillWidth: true
                                columns: settingsView.narrowLayout ? 1 : 2
                                columnSpacing: Theme.spaceMd
                                rowSpacing: Theme.spaceXs

                                Label {
                                    id: libraryPolicyMaxFileMibLabel
                                    Layout.preferredWidth: settingsView.narrowLayout ? -1 : 220
                                    Layout.fillWidth: settingsView.narrowLayout
                                    text: qsTr("Max file size (MiB):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                SpinBox {
                                    id: libraryPolicyMaxFileMibSpin
                                    objectName: "libraryPolicyMaxFileMibSpin"
                                    property string helpKey: "library.auto_promote_max_file_bytes"
                                    Accessible.labelledBy: libraryPolicyMaxFileMibLabel
                                    Accessible.name: qsTr("Max auto-promoted file size in MiB")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    Layout.fillWidth: true
                                    from: 1
                                    to: 1048576
                                    editable: true
                                    value: settingsView.libraryDraftMaxFileMib
                                    onValueModified: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxFileMib = value
                                    onValueChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxFileMib = value
                                }
                                HelpText {
                                    Layout.fillWidth: true
                                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                                    helpKey: "library.auto_promote_max_file_bytes"
                                }

                                Label {
                                    id: libraryPolicyMaxAlbumMibLabel
                                    Layout.preferredWidth: settingsView.narrowLayout ? -1 : 220
                                    Layout.fillWidth: settingsView.narrowLayout
                                    text: qsTr("Max album size (MiB):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                SpinBox {
                                    id: libraryPolicyMaxAlbumMibSpin
                                    objectName: "libraryPolicyMaxAlbumMibSpin"
                                    property string helpKey: "library.auto_promote_max_album_bytes"
                                    Accessible.labelledBy: libraryPolicyMaxAlbumMibLabel
                                    Accessible.name: qsTr("Max auto-promoted album size in MiB")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    Layout.fillWidth: true
                                    from: 1
                                    to: 1048576
                                    editable: true
                                    value: settingsView.libraryDraftMaxAlbumMib
                                    onValueModified: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxAlbumMib = value
                                    onValueChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxAlbumMib = value
                                }
                                HelpText {
                                    Layout.fillWidth: true
                                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                                    helpKey: "library.auto_promote_max_album_bytes"
                                }

                                Label {
                                    id: libraryPolicyMaxTotalMibLabel
                                    Layout.preferredWidth: settingsView.narrowLayout ? -1 : 220
                                    Layout.fillWidth: settingsView.narrowLayout
                                    text: qsTr("Total auto-cache budget (MiB):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                SpinBox {
                                    id: libraryPolicyMaxTotalMibSpin
                                    objectName: "libraryPolicyMaxTotalMibSpin"
                                    property string helpKey: "library.auto_promote_max_total_bytes"
                                    Accessible.labelledBy: libraryPolicyMaxTotalMibLabel
                                    Accessible.name: qsTr("Total auto-cache budget in MiB")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    Layout.fillWidth: true
                                    from: 1
                                    to: 1048576
                                    editable: true
                                    value: settingsView.libraryDraftMaxTotalMib
                                    onValueModified: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxTotalMib = value
                                    onValueChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMaxTotalMib = value
                                }
                                HelpText {
                                    Layout.fillWidth: true
                                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                                    helpKey: "library.auto_promote_max_total_bytes"
                                }

                                Label {
                                    id: libraryPolicyMinFreeMibLabel
                                    Layout.preferredWidth: settingsView.narrowLayout ? -1 : 220
                                    Layout.fillWidth: settingsView.narrowLayout
                                    text: qsTr("Min free disk space (MiB):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                SpinBox {
                                    id: libraryPolicyMinFreeMibSpin
                                    objectName: "libraryPolicyMinFreeMibSpin"
                                    property string helpKey: "library.auto_promote_min_free_bytes"
                                    Accessible.labelledBy: libraryPolicyMinFreeMibLabel
                                    Accessible.name: qsTr("Minimum free disk space in MiB")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    Layout.fillWidth: true
                                    from: 1
                                    to: 1048576
                                    editable: true
                                    value: settingsView.libraryDraftMinFreeMib
                                    onValueModified: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMinFreeMib = value
                                    onValueChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMinFreeMib = value
                                }
                                HelpText {
                                    Layout.fillWidth: true
                                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                                    helpKey: "library.auto_promote_min_free_bytes"
                                }

                                Label {
                                    id: libraryPolicyMinFreePercentLabel
                                    Layout.preferredWidth: settingsView.narrowLayout ? -1 : 220
                                    Layout.fillWidth: settingsView.narrowLayout
                                    text: qsTr("Min free disk space (%):")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontSm
                                }

                                SpinBox {
                                    id: libraryPolicyMinFreePercentSpin
                                    objectName: "libraryPolicyMinFreePercentSpin"
                                    property string helpKey: "library.auto_promote_min_free_percent"
                                    Accessible.labelledBy: libraryPolicyMinFreePercentLabel
                                    Accessible.name: qsTr("Minimum free disk space percentage")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    Layout.fillWidth: true
                                    from: 1
                                    to: 50
                                    editable: true
                                    value: settingsView.libraryDraftMinFreePercent
                                    onValueModified: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMinFreePercent = value
                                    onValueChanged: if (!settingsView._syncingLibraryPolicy) settingsView.libraryDraftMinFreePercent = value
                                }
                                HelpText {
                                    Layout.fillWidth: true
                                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                                    helpKey: "library.auto_promote_min_free_percent"
                                }
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Label {
                                    text: qsTr("Pin kind:")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                }

                                Label {
                                    objectName: "libraryPolicyPinKindLabel"
                                    text: settingsView.libraryDraftPinKind || "auto_cache"
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                }

                                Item { Layout.fillWidth: true }
                            }

                            Label {
                                objectName: "libraryPolicyValidationError"
                                visible: !settingsView.libraryPolicyValid
                                Layout.fillWidth: true
                                text: settingsView.libraryPolicyValidationText
                                color: Theme.statusError
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Button {
                                    id: libraryPolicyApplyBtn
                                    objectName: "libraryPolicyApplyButton"
                                    property string helpKey: "library.policy_actions"
                                    Accessible.name: qsTr("Apply auto-promotion policy")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    enabled: settingsView.libraryPolicySupported
                                        && settingsView.libraryPolicyDirty
                                        && settingsView.libraryPolicyValid
                                        && !settingsView.libraryBusy
                                    text: qsTr("Apply policy")
                                    onClicked: settingsView.applyLibraryPolicy()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: libraryPolicyApplyBtn.enabled ? Theme.accent : Theme.bgElevated
                                        border.color: libraryPolicyApplyBtn.enabled ? Theme.accent : Theme.borderSubtle
                                    }
                                    contentItem: Label {
                                        text: libraryPolicyApplyBtn.text
                                        color: libraryPolicyApplyBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                                        font.bold: true
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                    }
                                }

                                Button {
                                    id: libraryPolicyResetBtn
                                    objectName: "libraryPolicyResetButton"
                                    property string helpKey: "library.policy_actions"
                                    Accessible.name: qsTr("Reset auto-promotion policy edits")
                                    Accessible.description: SettingsHelp.describe(helpKey)
                                    enabled: settingsView.libraryPolicySupported
                                        && settingsView.libraryPolicyDirty
                                        && !settingsView.libraryBusy
                                    text: qsTr("Reset")
                                    onClicked: settingsView.resetLibraryPolicyDraft()
                                    background: Rectangle {
                                        radius: Theme.radiusPill
                                        color: Theme.bgSurface
                                        border.color: Theme.borderSubtle
                                    }
                                    contentItem: Label {
                                        text: libraryPolicyResetBtn.text
                                        color: libraryPolicyResetBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                    }
                                }

                                Item { Layout.fillWidth: true }
                            }
                            HelpText {
                                Layout.fillWidth: true
                                helpKey: "library.policy_actions"
                            }
                        }

                        Rectangle {
                            Layout.fillWidth: true
                            implicitHeight: 1
                            color: Theme.borderSubtle
                        }

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Auto-promotion & deduplication counters")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }

                        CapabilityNotice {
                            objectName: "libraryPromotionCapabilityNotice"
                            probed: settingsView.libraryLoaded && settingsView.librarySupported && settingsView.libraryPromotionLoaded
                            supported: settingsView.libraryPromotionSupported
                            message: qsTr("Promotion counters require peerpolisd 0.32.0 or newer.")
                        }

                        ColumnLayout {
                            Layout.fillWidth: true
                            visible: settingsView.librarySupported
                                && settingsView.libraryPromotionLoaded
                                && settingsView.libraryPromotionSupported
                            spacing: Theme.spaceXs

                            Label {
                                objectName: "libraryPromotionCountsSummary"
                                Layout.fillWidth: true
                                text: qsTr("Promoted: %1 (%2) • Skipped: %3 • Deferred: %4 • Failed: %5 • Evicted: %6 (%7)")
                                    .arg(Number(settingsView.libraryPromotionTelemetry.promoted_items_total || 0))
                                    .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryPromotionTelemetry.promoted_bytes_total || 0)))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.skipped_items_total || 0))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.deferred_items_total || 0))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.failed_items_total || 0))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.evictions_total || 0))
                                    .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryPromotionTelemetry.evicted_bytes_total || 0)))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "libraryPromotionDedupeSummary"
                                Layout.fillWidth: true
                                text: qsTr("Pre-flight dedupe: %1 (%2) • Ingest duplicates: %3 • Persisted dedupe: %4 (%5) • Active auto-cache pins: %6")
                                    .arg(Number(settingsView.libraryPromotionTelemetry.preflight_dedupe_hits_total || 0))
                                    .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryPromotionTelemetry.preflight_dedupe_bytes_total || 0)))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.duplicate_items_total || 0))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.library_dedupe_hits || 0))
                                    .arg(settingsView.libraryFmtBytes(Number(settingsView.libraryPromotionTelemetry.library_duplicates_prevented_bytes || 0)))
                                    .arg(Number(settingsView.libraryPromotionTelemetry.library_auto_cache_pins || 0))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "libraryPromotionSkipsByReason"
                                Layout.fillWidth: true
                                text: qsTr("Skips by reason: %1")
                                    .arg(settingsView.formatPromotionReasonCounts(settingsView.libraryPromotionTelemetry.skips_by_reason))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Label {
                                objectName: "libraryPromotionFailuresByReason"
                                Layout.fillWidth: true
                                text: qsTr("Failures by reason: %1")
                                    .arg(settingsView.formatPromotionReasonCounts(settingsView.libraryPromotionTelemetry.failures_by_reason))
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }

                    // Legacy flat offline/ migration banner (SPEC §8 UI M27)
                    Rectangle {
                        objectName: "libraryMigrationCard"
                        visible: settingsView.libraryMigrationVisible
                        Layout.fillWidth: true
                        implicitHeight: libraryMigrationCol.implicitHeight + Theme.spaceMd * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: settingsView.libraryMigrationDone ? Theme.accent : Theme.borderSubtle
                        border.width: 1

                        ColumnLayout {
                            id: libraryMigrationCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceMd
                            spacing: Theme.spaceXs

                            RowLayout {
                                Layout.fillWidth: true
                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Legacy offline migration")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }
                                Label {
                                    objectName: "libraryMigrationBusy"
                                    visible: settingsView.libraryBusy
                                    text: qsTr("Working…")
                                    color: Theme.accent
                                    font.pixelSize: Theme.fontXs
                                    font.bold: true
                                }
                            }

                            Label {
                                objectName: "libraryMigrationSummary"
                                Layout.fillWidth: true
                                text: qsTr("%1 of %2 processed • %3 pending • %4 duplicate(s) • %5 failed")
                                    .arg(settingsView.libraryMigrationImported)
                                    .arg(settingsView.libraryMigrationTotal)
                                    .arg(settingsView.libraryMigrationPending)
                                    .arg(settingsView.libraryMigrationDuplicate)
                                    .arg(settingsView.libraryMigrationFailed)
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            ProgressBar {
                                objectName: "libraryMigrationProgress"
                                Layout.fillWidth: true
                                visible: !settingsView.libraryMigrationDone
                                from: 0
                                to: 100
                                value: settingsView.libraryMigrationPercent
                            }

                            Label {
                                objectName: "libraryMigrationComplete"
                                Layout.fillWidth: true
                                visible: settingsView.libraryMigrationDone
                                text: qsTr("Legacy migration complete. Only canonical library copies remain.")
                                color: Theme.accent
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm
                                visible: !settingsView.libraryMigrationDone

                                Button {
                                    id: libraryImportBtn
                                    objectName: "libraryMigrationImportButton"
                                    property string helpKey: "offline.path_actions"
                                    Accessible.name: qsTr("Import legacy offline files")
                                    Accessible.description: qsTr("Send the legacy offline manifest to peerpolisd in batches; duplicates are detected by content hash")
                                    enabled: !settingsView.libraryBusy
                                    text: qsTr("Import legacy files")
                                    HoverToolTip { text: qsTr("Import legacy files into the content library") }
                                    onClicked: settingsView.importLegacyFiles()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                                    contentItem: Label {
                                        text: libraryImportBtn.text
                                        color: libraryImportBtn.enabled ? Theme.accent : Theme.textMuted
                                        font.bold: true
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                    }
                                }

                                Button {
                                    id: libraryCleanupBtn
                                    objectName: "libraryMigrationCleanupButton"
                                    property string helpKey: "offline.path_actions"
                                    Accessible.name: qsTr("Delete verified legacy duplicates")
                                    Accessible.description: qsTr("Delete only legacy files whose canonical library copy was verified; skipped files stay on disk")
                                    enabled: !settingsView.libraryBusy
                                    text: qsTr("Delete verified duplicates")
                                    HoverToolTip { text: qsTr("Delete verified duplicate files only") }
                                    onClicked: settingsView.cleanupLegacyDuplicates()
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label {
                                        text: libraryCleanupBtn.text
                                        color: libraryCleanupBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                        font.pixelSize: Theme.fontXs
                                        leftPadding: 12
                                        rightPadding: 12
                                    }
                                }

                                Item { Layout.fillWidth: true }
                            }

                            // UI M27.1: explicit retirement of the empty legacy folder.
                            // The legacy root is client-owned; nothing is deleted automatically.
                            ColumnLayout {
                                objectName: "libraryLegacyRootSection"
                                Layout.fillWidth: true
                                visible: settingsView.libraryLegacyRootVisible
                                spacing: Theme.spaceXs

                                Label {
                                    Layout.fillWidth: true
                                    text: qsTr("Legacy downloads folder")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: settingsView.libraryLegacyRootPath
                                    color: Theme.textMuted
                                    font.pixelSize: 10
                                    elide: Text.ElideMiddle
                                }

                                Label {
                                    objectName: "libraryLegacyRootEmpty"
                                    Layout.fillWidth: true
                                    visible: settingsView.libraryLegacyRootExists && settingsView.libraryLegacyRootEmpty
                                    text: qsTr("This folder contains no files. Removing it finishes the migration; the peerpolisd library is not affected.")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }

                                Label {
                                    objectName: "libraryLegacyRootItems"
                                    Layout.fillWidth: true
                                    visible: settingsView.libraryLegacyRootExists && !settingsView.libraryLegacyRootEmpty
                                    text: qsTr("This folder still contains %1 item(s), including hidden files or subfolders. Nothing is removed automatically.")
                                        .arg(settingsView.libraryLegacyRootFiles)
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }

                                Label {
                                    objectName: "libraryLegacyRootRemoved"
                                    Layout.fillWidth: true
                                    visible: !settingsView.libraryLegacyRootExists
                                    text: qsTr("The legacy downloads folder is no longer present. It is recreated only if a legacy download needs it.")
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }

                                Label {
                                    Layout.fillWidth: true
                                    visible: settingsView.libraryLegacyRootExists && settingsView.libraryMigrationPending > 0
                                    text: qsTr("Finish importing the pending legacy files before retiring this folder.")
                                    color: Theme.statusWarning
                                    font.pixelSize: Theme.fontXs
                                    wrapMode: Text.Wrap
                                }

                                RowLayout {
                                    Layout.fillWidth: true
                                    spacing: Theme.spaceSm

                                    Button {
                                        id: libraryOpenLegacyRootBtn
                                        objectName: "libraryOpenLegacyRootButton"
                                        property string helpKey: "offline.path_actions"
                                        visible: settingsView.libraryLegacyRootExists && !settingsView.libraryLegacyRootEmpty
                                        Accessible.name: qsTr("Open the legacy downloads folder")
                                        Accessible.description: qsTr("Review the remaining files in your file manager")
                                        enabled: !settingsView.libraryBusy
                                        text: qsTr("Open folder")
                                        HoverToolTip { text: qsTr("Open the legacy folder to review remaining items") }
                                        onClicked: settingsView.openLegacyRootFolder()
                                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                        contentItem: Label { text: libraryOpenLegacyRootBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                                    }

                                    Button {
                                        id: libraryRemoveLegacyRootBtn
                                        objectName: "libraryRemoveLegacyRootButton"
                                        property string helpKey: "offline.path_actions"
                                        visible: settingsView.libraryLegacyRootExists && settingsView.libraryLegacyRootEmpty
                                        Accessible.name: qsTr("Remove the empty legacy downloads folder")
                                        Accessible.description: qsTr("Delete only the empty folder; no file is ever removed")
                                        enabled: settingsView.libraryLegacyRootRetirable && !settingsView.libraryBusy
                                        text: qsTr("Remove empty legacy folder…")
                                        HoverToolTip {
                                            text: settingsView.libraryLegacyRootRetirable
                                                ? qsTr("Remove the empty legacy folder after confirmation")
                                                : qsTr("Wait for the pending migration work to finish")
                                        }
                                        onClicked: settingsView.requestRemoveLegacyRoot()
                                        background: Rectangle {
                                            radius: Theme.radiusPill
                                            color: libraryRemoveLegacyRootBtn.enabled ? Theme.tintColor(Theme.statusError, 0.18) : Theme.bgElevated
                                            border.color: libraryRemoveLegacyRootBtn.enabled ? Theme.statusError : Theme.borderSubtle
                                        }
                                        contentItem: Label {
                                            text: libraryRemoveLegacyRootBtn.text
                                            color: libraryRemoveLegacyRootBtn.enabled ? Theme.textPrimary : Theme.textMuted
                                            font.bold: true
                                            font.pixelSize: Theme.fontXs
                                            leftPadding: 12
                                            rightPadding: 12
                                        }
                                    }

                                    Item { Layout.fillWidth: true }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Legacy files are deleted only after the daemon verifies the canonical copy. Migrated pins keep the deliberate download kind.")
                                color: Theme.textMuted
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }
            }

            FolderDialog {
                id: libraryFolderDialog
                title: qsTr("Select content library folder")
                onAccepted: {
                    // qmllint disable unqualified
                    if (typeof coreBridge !== "undefined" && coreBridge !== null) {
                        settingsView.libraryFolderInput = coreBridge.toLocalPath(selectedFolder)
                    }
                    // qmllint enable unqualified
                }
            }
        }

        // UI Milestone 69: guided library migration entry point.
        Rectangle {
            objectName: "settingsMigrationCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: settingsMigrationCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: settingsMigrationCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Bring Your Library")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Import playlists and liked songs from a Spotify data export or a YouTube Music Takeout, preview exactly what matches, and save playlists back out as M3U8 or JSON.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: migrationWizardButton
                        objectName: "settingsMigrationWizardButton"
                        property string helpKey: "migration.actions"
                        text: qsTr("Bring your library…")
                        enabled: settingsView.hasBridge && coreBridge.coreConnected
                        Accessible.name: qsTr("Open the library migration wizard")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        HoverToolTip { text: qsTr("Guides a Spotify or YouTube Music export import and playlist export") }
                        onClicked: settingsView.openMigrationWizardRequested()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: migrationWizardButton.enabled ? Theme.accent : Theme.borderSubtle }
                        contentItem: Label {
                            text: migrationWizardButton.text
                            color: migrationWizardButton.enabled ? Theme.accent : Theme.textMuted
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Item { Layout.fillWidth: true }
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "migration.actions"
                }
            }
        }

        // Remote-Daemon Library Mirror Card (UI Milestone 27.2)
        Rectangle {
            objectName: "libraryMirrorCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: libraryMirrorCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: libraryMirrorCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Remote-Daemon Library Mirror")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Label {
                        visible: settingsView.libraryMirrorLoading
                        text: qsTr("Loading…")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    Rectangle {
                        id: mirrorModeBadge
                        objectName: "mirrorModeBadge"
                        property bool hintStateBearing: true
                        readonly property string stateName: settingsView.libraryMirrorLocalDaemon
                            ? qsTr("Dormant (co-located)")
                            : (settingsView.libraryMirrorEnabled ? qsTr("Active (remote daemon)") : qsTr("Disabled"))
                        readonly property string stateHint: settingsView.libraryMirrorLocalDaemon
                            ? qsTr("peerpolisd is co-located on this machine, so the mirror stays dormant and never duplicates files.")
                            : (settingsView.libraryMirrorEnabled
                                ? qsTr("Connected to a remote daemon; mirrored tracks are stored locally in the mirror folder.")
                                : qsTr("Remote-daemon mirroring is turned off; tracks stream from the daemon without a local mirror copy."))
                        implicitHeight: 22
                        implicitWidth: mirrorModeBadgeLabel.implicitWidth + 14
                        radius: Theme.radiusPill
                        color: !settingsView.libraryMirrorLocalDaemon && settingsView.libraryMirrorEnabled
                            ? Theme.tintColor(Theme.accent, 0.18)
                            : Theme.bgSurface
                        border.color: !settingsView.libraryMirrorLocalDaemon && settingsView.libraryMirrorEnabled
                            ? Theme.accent
                            : Theme.borderSubtle
                        border.width: 1
                        Accessible.role: Accessible.StaticText
                        Accessible.name: mirrorModeBadge.stateName
                        Accessible.description: mirrorModeBadge.stateHint

                        Label {
                            id: mirrorModeBadgeLabel
                            anchors.centerIn: parent
                            text: mirrorModeBadge.stateName
                            color: !settingsView.libraryMirrorLocalDaemon && settingsView.libraryMirrorEnabled
                                ? Theme.accent
                                : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                            Accessible.ignored: true
                        }

                        HoverToolTip {
                            text: mirrorModeBadge.stateHint
                            tooltipEnabled: true
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: settingsView.libraryMirrorLocalDaemon
                    text: qsTr("Co-located daemon detected: the local mirror stays dormant so files are stored only once in the peerpolisd content library above.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "mirrorActivePathLabel"
                    Layout.fillWidth: true
                    text: qsTr("Mirror folder: %1").arg(settingsView.libraryMirrorDir.length > 0
                        ? settingsView.libraryMirrorDir : qsTr("(not configured)"))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    elide: Text.ElideMiddle
                }

                Label {
                    objectName: "mirrorStatsSummary"
                    Layout.fillWidth: true
                    readonly property double usedBytes: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.total_bytes) || 0)
                    readonly property double maxBytes: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.max_bytes) || settingsView.libraryMirrorMaxBytes || 0)
                    readonly property double freeBytes: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.free_bytes) || 0)
                    readonly property bool spaceOk: !!(settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.space_supported)
                    text: qsTr("Mirror usage: %1 / %2 • Present: %3 of %4 item(s) • Free space: %5")
                        .arg(settingsView.libraryFmtBytes(usedBytes))
                        .arg(settingsView.libraryFmtBytes(maxBytes))
                        .arg(Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.present_items) || 0))
                        .arg(Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.total_items) || 0))
                        .arg(spaceOk ? settingsView.libraryFmtBytes(freeBytes) : qsTr("unknown"))
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    objectName: "mirrorDedupeSummary"
                    Layout.fillWidth: true
                    readonly property int delibItems: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.deliberate_items) || 0)
                    readonly property double delibBytes: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.deliberate_bytes) || 0)
                    readonly property int evictItems: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.evictable_items) || 0)
                    readonly property double evictBytes: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.evictable_bytes) || 0)
                    readonly property int missingCount: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.missing_items) || 0)
                    readonly property int corruptCount: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.corrupt_items) || 0)
                    readonly property int dedupeHits: Number((settingsView.libraryMirrorStats && settingsView.libraryMirrorStats.dedupe_hits) || 0)
                    text: qsTr("Deliberate: %1 (%2) • Evictable cache: %3 (%4) • Dedupe hits: %5 • Missing: %6 • Corrupt: %7")
                        .arg(delibItems)
                        .arg(settingsView.libraryFmtBytes(delibBytes))
                        .arg(evictItems)
                        .arg(settingsView.libraryFmtBytes(evictBytes))
                        .arg(dedupeHits)
                        .arg(missingCount)
                        .arg(corruptCount)
                    color: (missingCount > 0 || corruptCount > 0) ? Theme.statusWarning : Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Switch {
                    id: mirrorEnabledSwitch
                    objectName: "mirrorEnabledSwitch"
                    property string helpKey: "library.mirror_enabled"
                    Accessible.name: qsTr("Enable remote-daemon library mirror")
                    Accessible.description: SettingsHelp.describe(helpKey)
                    enabled: !settingsView.libraryMirrorBusy
                    checked: settingsView.libraryMirrorEnabled
                    text: checked
                        ? qsTr("Remote-daemon library mirror enabled")
                        : qsTr("Remote-daemon library mirror disabled")
                    onToggled: if (!settingsView._syncingMirrorControls) settingsView.setMirrorEnabled(checked)
                    onCheckedChanged: if (!settingsView._syncingMirrorControls && checked !== settingsView.libraryMirrorEnabled) settingsView.setMirrorEnabled(checked)
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "library.mirror_enabled"
                }

                Label {
                    id: mirrorDirLabel
                    Layout.fillWidth: true
                    text: qsTr("Mirror folder:")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    TextField {
                        id: mirrorDirField
                        objectName: "mirrorDirField"
                        property string helpKey: "library.mirror_dir"
                        Accessible.labelledBy: mirrorDirLabel
                        Accessible.name: qsTr("Remote-daemon mirror folder")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        Layout.fillWidth: true
                        text: settingsView.libraryMirrorDirInput
                        selectByMouse: true
                        placeholderText: settingsView.libraryMirrorDefaultDir.length > 0 ? settingsView.libraryMirrorDefaultDir : qsTr("/path/to/mirror")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        onTextEdited: settingsView.libraryMirrorDirInput = text
                        onTextChanged: if (!settingsView._syncingMirrorControls) settingsView.libraryMirrorDirInput = text
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Button {
                        id: mirrorDirBrowseBtn
                        objectName: "mirrorDirBrowseButton"
                        property string helpKey: "library.mirror_actions"
                        Accessible.name: qsTr("Browse for mirror folder")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                        text: qsTr("Browse...")
                        onClicked: mirrorDirFolderDialog.open()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label {
                            text: mirrorDirBrowseBtn.text
                            color: mirrorDirBrowseBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            leftPadding: 10
                            rightPadding: 10
                        }
                    }

                    Button {
                        id: mirrorDirApplyBtn
                        objectName: "mirrorDirApplyButton"
                        property string helpKey: "library.mirror_actions"
                        Accessible.name: qsTr("Apply mirror folder")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                            && settingsView.libraryMirrorDirInput.trim().length > 0
                            && settingsView.libraryMirrorDirInput.trim() !== settingsView.libraryMirrorDir
                        text: qsTr("Apply")
                        onClicked: settingsView.applyMirrorDir()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: mirrorDirApplyBtn.enabled ? Theme.accent : Theme.bgElevated
                            border.color: mirrorDirApplyBtn.enabled ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: mirrorDirApplyBtn.text
                            color: mirrorDirApplyBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Button {
                        id: mirrorDirResetBtn
                        objectName: "mirrorDirResetButton"
                        property string helpKey: "library.mirror_actions"
                        Accessible.name: qsTr("Reset mirror folder to default")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                            && (settingsView.libraryMirrorDirOverride.length > 0
                                || (settingsView.libraryMirrorDefaultDir.length > 0 && settingsView.libraryMirrorDir !== settingsView.libraryMirrorDefaultDir))
                        text: qsTr("Reset to default")
                        onClicked: settingsView.resetMirrorDir()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label {
                            text: mirrorDirResetBtn.text
                            color: mirrorDirResetBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "library.mirror_dir"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "library.mirror_actions"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: mirrorMaxSizeMibLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 190
                        text: qsTr("Max cache size (MiB):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    SpinBox {
                        id: mirrorMaxSizeMibSpin
                        objectName: "mirrorMaxSizeMibSpin"
                        property string helpKey: "library.mirror_max_bytes"
                        Accessible.labelledBy: mirrorMaxSizeMibLabel
                        Accessible.name: qsTr("Maximum mirror cache size in MiB")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        Layout.fillWidth: true
                        from: Math.max(256, Math.round(settingsView.libraryMirrorMinMaxBytes / 1048576))
                        to: 1048576
                        editable: true
                        value: settingsView.libraryMirrorMaxMibInput
                        onValueModified: if (!settingsView._syncingMirrorControls) settingsView.libraryMirrorMaxMibInput = value
                        onValueChanged: if (!settingsView._syncingMirrorControls) settingsView.libraryMirrorMaxMibInput = value
                    }

                    Button {
                        id: mirrorMaxSizeApplyBtn
                        objectName: "mirrorMaxSizeApplyButton"
                        property string helpKey: "library.mirror_max_bytes"
                        Accessible.name: qsTr("Apply mirror cache limit")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                            && settingsView.libraryMirrorMaxMibInput >= Math.max(256, Math.round(settingsView.libraryMirrorMinMaxBytes / 1048576))
                        text: qsTr("Apply limit")
                        onClicked: settingsView.applyMirrorMaxBytes()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: mirrorMaxSizeApplyBtn.enabled ? Theme.accent : Theme.bgElevated
                            border.color: mirrorMaxSizeApplyBtn.enabled ? Theme.accent : Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: mirrorMaxSizeApplyBtn.text
                            color: mirrorMaxSizeApplyBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "library.mirror_max_bytes"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        id: mirrorReconcileBtn
                        objectName: "mirrorReconcileButton"
                        property string helpKey: "library.mirror_maintenance"
                        Accessible.name: qsTr("Reconcile remote-daemon library mirror")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                        text: settingsView.libraryMirrorBusy ? qsTr("Working…") : qsTr("Reconcile mirror")
                        onClicked: settingsView.reconcileLibraryMirror()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.accent }
                        contentItem: Label {
                            text: mirrorReconcileBtn.text
                            color: mirrorReconcileBtn.enabled ? Theme.accent : Theme.textMuted
                            font.bold: true
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Button {
                        id: mirrorEvictBtn
                        objectName: "mirrorEvictButton"
                        property string helpKey: "library.mirror_maintenance"
                        Accessible.name: qsTr("Evict evictable mirror cache")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: !settingsView.libraryMirrorBusy
                        text: qsTr("Evict cache")
                        onClicked: settingsView.evictLibraryMirror()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label {
                            text: mirrorEvictBtn.text
                            color: mirrorEvictBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            leftPadding: 12
                            rightPadding: 12
                        }
                    }

                    Item { Layout.fillWidth: true }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "library.mirror_maintenance"
                }

                Label {
                    objectName: "mirrorMaintenanceStatusLabel"
                    Layout.fillWidth: true
                    visible: settingsView.libraryMirrorMaintenanceStatus.length > 0
                    text: settingsView.libraryMirrorMaintenanceStatus
                    color: settingsView.libraryMirrorMaintenanceIsError ? Theme.statusError : Theme.accent
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }

            FolderDialog {
                id: mirrorDirFolderDialog
                title: qsTr("Select remote-daemon mirror folder")
                onAccepted: {
                    // qmllint disable unqualified
                    if (typeof coreBridge !== "undefined" && coreBridge !== null) {
                        settingsView.libraryMirrorDirInput = coreBridge.toLocalPath(selectedFolder)
                    }
                    // qmllint enable unqualified
                }
            }
        }

        // Offline Downloads (this device) Card (UI Milestone 13)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: offlineDirCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: offlineDirCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Offline Downloads (this device, legacy)")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    objectName: "offlineDirLegacyNotice"
                    Layout.fillWidth: true
                    text: qsTr("Legacy read-only setting. Downloads now pin content in the peerpolisd content library above; this older per-device folder is kept only so existing files and the migration report stay visible. Change the library folder instead.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                OfflineDirCard {
                    objectName: "offlineDirCard"
                    info: settingsView.offlineDirInfo
                    input: settingsView.offlineDirInput
                    configuredPath: settingsView.offlineDirInfo && settingsView.offlineDirInfo.path
                        ? String(settingsView.offlineDirInfo.path) : ""
                    busy: settingsView.offlineDirBusy
                    mutationAllowed: false
                    onInputEdited: function(value) { settingsView.offlineDirInput = value }
                    onValidateRequested: settingsView.validateOfflineDir()
                    onApplyRequested: settingsView.applyOfflineDir()
                    onResetRequested: settingsView.resetOfflineDir()
                }
            }
        }

        // Daemon Storage (peerpolisd) Card (UI Milestone 11 P2)
        // qmllint disable unqualified
        Rectangle {
            objectName: "storageCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: storageCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: storageCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Daemon Storage (peerpolisd)")
                        objectName: "settingsSection_storage"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Button {
                        id: storageRefreshBtn
                        objectName: "storageRefreshButton"
                        property string helpKey: "action.storage_refresh"
                        Accessible.name: qsTr("Refresh daemon storage information")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        enabled: settingsView.storageSupported && !settingsView.storageBusy
                        text: qsTr("Refresh")
                        onClicked: settingsView.loadStorageConfig()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: storageRefreshBtn.text; color: storageRefreshBtn.enabled ? Theme.textPrimary : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.storage_refresh"
                }

                CapabilityNotice {
                    objectName: "storageCapabilityNotice"
                    probed: settingsView.storageProbed
                    supported: settingsView.storageSupported
                    message: settingsView.storageCapabilityMessage
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    visible: settingsView.storageSupported
                    spacing: Theme.spaceMd

                    Rectangle {
                        objectName: "storageRestartBanner"
                        visible: settingsView.storageRestartRequired
                        Layout.fillWidth: true
                        implicitHeight: storageRestartBannerLabel.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.tintColor(Theme.statusWarning, 0.16)
                        border.color: Theme.statusWarning
                        border.width: 1
                        Label {
                            id: storageRestartBannerLabel
                            objectName: "storageRestartBannerText"
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            text: qsTr("Configured paths differ from the running daemon. Restart peerpolisd to apply.")
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    Rectangle {
                        objectName: "storageRemoteNotice"
                        visible: !settingsView.storageMutationAllowed
                        Layout.fillWidth: true
                        implicitHeight: storageRemoteNoticeLabel.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.tintColor(Theme.statusWarning, 0.16)
                        border.color: Theme.statusWarning
                        border.width: 1
                        Label {
                            id: storageRemoteNoticeLabel
                            objectName: "storageRemoteNoticeText"
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            text: qsTr("Storage paths belong to the connected daemon. Path changes are disabled for this daemon.")
                            color: Theme.statusWarning
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    StoragePathCard {
                        objectName: "storagePoolRow"
                        kind: "POOL_DIR"
                        kindLabel: qsTr("Pool directory")
                        info: settingsView.storageConfig.pool ? settingsView.storageConfig.pool : ({})
                        activePath: settingsView.storageConfig.active_pool_dir || ""
                        configuredPath: settingsView.storageConfig.configured_pool_dir || ""
                        input: settingsView.storagePoolInput
                        busy: settingsView.storageBusy
                        mutationAllowed: settingsView.storageMutationAllowed
                        showTrackedBytes: true
                        onInputEdited: function(value) { settingsView.storagePoolInput = value }
                        onValidateRequested: settingsView.startStorageValidate("POOL_DIR", false)
                        onApplyRequested: settingsView.beginStorageApply("POOL_DIR")
                        onResetRequested: settingsView.beginStorageReset("POOL_DIR")
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "storage.pool_dir"
                    }

                    StoragePathCard {
                        objectName: "storageCacheRow"
                        kind: "CACHE_DIR"
                        kindLabel: qsTr("Cache directory")
                        info: settingsView.storageConfig.cache ? settingsView.storageConfig.cache : ({})
                        activePath: settingsView.storageConfig.active_cache_dir || ""
                        configuredPath: settingsView.storageConfig.configured_cache_dir || ""
                        input: settingsView.storageCacheInput
                        busy: settingsView.storageBusy
                        mutationAllowed: settingsView.storageMutationAllowed
                        showTrackedBytes: false
                        onInputEdited: function(value) { settingsView.storageCacheInput = value }
                        onValidateRequested: settingsView.startStorageValidate("CACHE_DIR", false)
                        onApplyRequested: settingsView.beginStorageApply("CACHE_DIR")
                        onResetRequested: settingsView.beginStorageReset("CACHE_DIR")
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "storage.cache_dir"
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "storage.path_actions"
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceMd

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Data directory (read-only)")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                            }
                            Label {
                                objectName: "storageDataPath"
                                Layout.fillWidth: true
                                text: settingsView.storageConfig.data && settingsView.storageConfig.data.path
                                    ? settingsView.storageConfig.data.path : qsTr("(unknown)")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideMiddle
                            }
                        }

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                text: qsTr("Manifests directory (read-only)")
                                color: Theme.textSecondary
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                            }
                            Label {
                                objectName: "storageManifestsPath"
                                Layout.fillWidth: true
                                text: settingsView.storageConfig.manifests && settingsView.storageConfig.manifests.path
                                    ? settingsView.storageConfig.manifests.path : qsTr("(unknown)")
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                elide: Text.ElideMiddle
                            }
                        }
                    }

                    Label {
                        objectName: "storageDataReadOnlyCopy"
                        Layout.fillWidth: true
                        visible: settingsView.storageConfig.data_dir_read_only !== false
                        text: qsTr("The data directory (database, identity, manifests) can only be changed when starting peerpolisd.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Repeater {
                        model: settingsView.storageConfig.warnings ? settingsView.storageConfig.warnings : []
                        delegate: RowLayout {
                            required property var modelData
                            Layout.fillWidth: true
                            spacing: 4
                            Icon {
                                name: "warning"
                                size: Theme.iconXs
                                color: Theme.statusWarning
                            }
                            Label {
                                Layout.fillWidth: true
                                text: modelData
                                color: Theme.statusWarning
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }

                    Repeater {
                        model: settingsView.storageValidateResult && settingsView.storageValidateResult.warnings
                            ? settingsView.storageValidateResult.warnings : []
                        delegate: RowLayout {
                            required property var modelData
                            Layout.fillWidth: true
                            spacing: 4
                            Icon {
                                name: "warning"
                                size: Theme.iconXs
                                color: Theme.statusWarning
                            }
                            Label {
                                Layout.fillWidth: true
                                text: modelData
                                color: Theme.statusWarning
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }
                        }
                    }

                    Label {
                        objectName: "storageDetachedLeases"
                        Layout.fillWidth: true
                        visible: Number(settingsView.storageConfig.detached_lease_bytes || 0) > 0
                        text: qsTr("Detached leases: %1 in the previous folder. Existing pool/cache files are not moved; storage GC will not sweep them.")
                            .arg(settingsView.storageFmtBytes(settingsView.storageConfig.detached_lease_bytes))
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Label {
                        objectName: "storageStoreInfo"
                        Layout.fillWidth: true
                        text: qsTr("Store UUID: %1 • Config: %2")
                            .arg(settingsView.storageConfig.store_uuid ? settingsView.storageConfig.store_uuid : qsTr("(unknown)"))
                            .arg(settingsView.storageConfig.config_path ? settingsView.storageConfig.config_path : qsTr("(unknown)"))
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Label {
                        objectName: "storageBlockedReason"
                        Layout.fillWidth: true
                        visible: settingsView.storageBlockedReason.length > 0
                        text: qsTr("Mutations are blocked: %1").arg(settingsView.storageBlockedReason)
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }
            }
        }
        // qmllint enable unqualified

        // AcoustID / Chromaprint Enricher Card (UI Milestone 7)
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: acoustidCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: acoustidCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("AcoustID / Chromaprint Tag Enricher")
                        objectName: "settingsSection_acoustid"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: fpcalcBadgeLbl.implicitWidth + 16
                        radius: Theme.radiusPill
                        color: settingsView.acoustidAvailable ? Theme.tintColor(Theme.accent, 0.22) : Theme.bgSurface
                        border.color: settingsView.acoustidAvailable ? Theme.accent : Theme.borderSubtle

                        Label {
                            id: fpcalcBadgeLbl
                            anchors.centerIn: parent
                            text: settingsView.acoustidAvailable ? qsTr("fpcalc Ready") : qsTr("fpcalc Not Found")
                            color: settingsView.acoustidAvailable ? Theme.accent : Theme.textMuted
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                Label {
                    visible: settingsView.acoustidHint.length > 0
                    Layout.fillWidth: true
                    text: settingsView.acoustidHint
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: settingsView.narrowLayout ? 1 : 2
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceXs

                    Label {
                        id: acoustidApiKeyLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        text: qsTr("AcoustID API Key:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "settingsAcoustidApiKeyField"
                        property string helpKey: "acoustid.api_key"
                        Accessible.labelledBy: acoustidApiKeyLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.acoustidApiKey
                        onTextEdited: settingsView.acoustidApiKey = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("Optional AcoustID application key (required for online lookup)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "acoustid.api_key"
                    }

                    Label {
                        id: acoustidFpcalcPathLabel
                        Layout.preferredWidth: settingsView.narrowLayout ? -1 : 180
                        text: qsTr("fpcalc Path Override:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "settingsAcoustidFpcalcPathField"
                        property string helpKey: "acoustid.fpcalc_path"
                        Accessible.labelledBy: acoustidFpcalcPathLabel
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.acoustidFpcalcPath
                        onTextEdited: settingsView.acoustidFpcalcPath = text
                        placeholderText: settingsView.acoustidResolvedPath.length > 0
                            ? settingsView.acoustidResolvedPath
                            : qsTr("Auto-detect fpcalc in PATH")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText {
                        Layout.fillWidth: true
                        Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                        helpKey: "acoustid.fpcalc_path"
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }
                    Button {
                        objectName: "settingsAcoustidSaveButton"
                        property string helpKey: "action.save_acoustid"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Save AcoustID Settings")
                        onClicked: settingsView.saveSettings()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.save_acoustid"
                }
            }
        }

        // Scrobbling Card (UI Milestone 79)
        //
        // Credentials never live in this view: the session/token is stored by the Go
        // core in the OS keyring (or a consented 0600 file) and only presence, state
        // and queue counters cross the ABI. The browser step is a single Last.fm
        // authorization; there is no revoke endpoint, so disconnecting is local and
        // the real revocation link is offered explicitly.
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: scrobbleCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: scrobbleCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Scrobbling (Last.fm & ListenBrainz)")
                        objectName: "settingsSection_scrobbling"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Rectangle {
                        implicitHeight: 24
                        implicitWidth: scrobQueueLbl.implicitWidth + 16
                        radius: Theme.radiusPill
                        color: Theme.bgSurface
                        border.color: settingsView.scrobblePendingCount > 0 ? Theme.statusWarning : Theme.borderSubtle

                        Label {
                            id: scrobQueueLbl
                            anchors.centerIn: parent
                            text: qsTr("Queue: %1 pending • %2 sent").arg(settingsView.scrobblePendingCount).arg(settingsView.scrobbleSentCount)
                            color: settingsView.scrobblePendingCount > 0 ? Theme.statusWarning : Theme.textSecondary
                            font.pixelSize: 10
                            font.bold: true
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Rectangle {
                        objectName: "settingsScrobbleStateChip"
                        implicitHeight: 26
                        implicitWidth: scrobStateLbl.implicitWidth + 20
                        radius: Theme.radiusPill
                        color: Theme.bgSurface
                        border.color: settingsView.scrobbleConnected ? Theme.accent
                            : (settingsView.scrobbleWaiting ? Theme.statusWarning : Theme.borderSubtle)
                        Accessible.name: qsTr("Last.fm state: %1").arg(settingsView.scrobbleStateLabel)

                        Label {
                            id: scrobStateLbl
                            anchors.centerIn: parent
                            text: settingsView.scrobbleStateLabel
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: settingsView.scrobbleLfmAccount.length > 0
                            ? qsTr("Account: %1").arg(settingsView.scrobbleLfmAccount)
                            : settingsView.scrobbleStateExplanation()
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: settingsView.scrobbleConnected && settingsView.scrobbleLfmAccount.length > 0
                        ? settingsView.scrobbleStateExplanation()
                        : ""
                    visible: text.length > 0
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Scrobbles are saved locally first and retried with backoff when online. Sent plays are your listening history on the provider — nothing else is shared, and no PeerPolis server is involved in this path.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                // ---- Last.fm connection ----
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        objectName: "settingsScrobbleLastFmConnectButton"
                        property string helpKey: "action.scrobble_lastfm_connect"
                        Accessible.name: qsTr("Connect with Last.fm")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: !settingsView.scrobbleConnected && !settingsView.scrobbleWaiting
                            && settingsView.scrobbleLfmState !== "credential_missing"
                            && settingsView.scrobbleLfmState !== "keyring_unavailable"
                        enabled: settingsView.hasBridge && coreBridge.coreConnected
                            && settingsView.scrobbleLfmState !== "credential_missing"
                            && settingsView.scrobbleLfmState !== "keyring_unavailable"
                        text: qsTr("Connect with Last.fm")
                        onClicked: settingsView.beginScrobbleAuth()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.enabled ? Theme.accent : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleLastFmReconnectButton"
                        property string helpKey: "action.scrobble_lastfm_reconnect"
                        Accessible.name: qsTr("Reconnect Last.fm")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleLfmState === "expired"
                            || settingsView.scrobbleLfmState === "suspended"
                            || settingsView.scrobbleLfmState === "invalid"
                        text: qsTr("Reconnect")
                        onClicked: settingsView.beginScrobbleAuth()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleLastFmCancelButton"
                        property string helpKey: "action.scrobble_auth_cancel"
                        Accessible.name: qsTr("Cancel Last.fm authorization")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleWaiting
                        text: qsTr("Cancel")
                        onClicked: settingsView.cancelScrobbleAuth()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleLastFmCopyLinkButton"
                        property string helpKey: "action.scrobble_auth_copy_link"
                        Accessible.name: qsTr("Copy the authorization link")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleWaiting && settingsView.scrobbleAuthUrl.length > 0
                        text: qsTr("Copy link")
                        onClicked: {
                            if (settingsView.hasBridge && coreBridge.copyToClipboard(settingsView.scrobbleAuthUrl)) {
                                settingsView.statusMessage = qsTr("Authorization link copied. It contains a one-time token — paste it only into www.last.fm.")
                                settingsView.statusIsError = false
                            }
                        }
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleLastFmDisconnectButton"
                        property string helpKey: "action.scrobble_lastfm_disconnect"
                        Accessible.name: qsTr("Disconnect Last.fm on this device")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleLfmConfigured
                        text: qsTr("Disconnect")
                        onClicked: settingsView.disconnectScrobbling("lastfm", false, false)
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleLastFmRevokeButton"
                        property string helpKey: "action.scrobble_lastfm_revoke"
                        Accessible.name: qsTr("Open Last.fm application settings to revoke access")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleConnected
                        text: qsTr("Revoke on Last.fm…")
                        onClicked: {
                            if (settingsView.hasBridge) {
                                coreBridge.openAuthUrl("https://www.last.fm/settings/applications")
                            }
                        }
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Item { Layout.fillWidth: true }
                }

                Label {
                    Layout.fillWidth: true
                    visible: settingsView.scrobbleWaiting
                    text: qsTr("Open the browser window and allow access. Waiting… %1").arg(settingsView.scrobbleCountdownText())
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    visible: settingsView.scrobbleAuthError.length > 0
                    text: settingsView.scrobbleAuthError
                    color: Theme.statusError
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_lastfm_connect"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_lastfm_reconnect"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_auth_cancel"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_auth_copy_link"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_lastfm_disconnect"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_lastfm_revoke"
                }

                CheckBox {
                    objectName: "settingsScrobbleLastFmToggle"
                    property string helpKey: "scrobble.lastfm_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Send plays to Last.fm")
                    checked: settingsView.scrobbleLfmEnabled
                    onToggled: settingsView.scrobbleLfmEnabled = checked
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "scrobble.lastfm_enabled"
                }

                // ---- Storage fallback (explicit consent) ----
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Credential storage: %1%2").arg(settingsView.scrobbleStorageLabel())
                        .arg(settingsView.scrobbleFileFallbackConsent && settingsView.scrobbleKeyringBackend !== "file"
                             ? qsTr(" — with the local 0600 fallback approved") : "")
                    color: settingsView.scrobbleKeyringAvailable ? Theme.textSecondary : Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Button {
                    objectName: "settingsScrobbleFileFallbackButton"
                    property string helpKey: "action.scrobble_file_fallback"
                    Accessible.name: qsTr("Store scrobbling credentials in a local file")
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    visible: !settingsView.scrobbleKeyringAvailable && !settingsView.scrobbleFileFallbackConsent
                    text: qsTr("Use a local file (0600) instead of a keyring")
                    onClicked: settingsView.enableFileFallback()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.scrobble_file_fallback"
                }

                // ---- Bring your own application credential ----
                CheckBox {
                    objectName: "settingsScrobbleByoKeyToggle"
                    property string helpKey: "scrobble.lastfm_byo_key"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Use my own Last.fm API key instead")
                    checked: settingsView.scrobbleByoKeyOpen
                    onToggled: settingsView.scrobbleByoKeyOpen = checked
                    contentItem: Label { text: parent.text; color: Theme.textSecondary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "scrobble.lastfm_byo_key"
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    visible: settingsView.scrobbleByoKeyOpen
                    spacing: Theme.spaceXs

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Current credential source: %1").arg(settingsView.scrobbleLfmCredentialSource)
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                    }

                    TextField {
                        objectName: "settingsScrobbleLastFmApiKeyField"
                        property string helpKey: "scrobble.lastfm_api_key"
                        Accessible.name: qsTr("Last.fm API key")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.scrobbleByoApiKey
                        onTextEdited: settingsView.scrobbleByoApiKey = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("32-character Last.fm API key")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText { Layout.fillWidth: true; helpKey: "scrobble.lastfm_api_key" }

                    TextField {
                        objectName: "settingsScrobbleLastFmApiSecretField"
                        property string helpKey: "scrobble.lastfm_api_secret"
                        Accessible.name: qsTr("Last.fm API secret")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        text: settingsView.scrobbleByoApiSecret
                        onTextEdited: settingsView.scrobbleByoApiSecret = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("32-character Last.fm shared secret")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                    HelpText { Layout.fillWidth: true; helpKey: "scrobble.lastfm_api_secret" }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm

                        Button {
                            objectName: "settingsScrobbleSaveUserKeyButton"
                            property string helpKey: "action.scrobble_save_user_key"
                            Accessible.name: qsTr("Store my Last.fm API key")
                            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                            text: qsTr("Store my key")
                            onClicked: settingsView.saveLastFMUserCredential()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        }

                        Button {
                            objectName: "settingsScrobbleClearUserKeyButton"
                            property string helpKey: "action.scrobble_clear_user_key"
                            Accessible.name: qsTr("Forget my Last.fm API key")
                            Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                            visible: settingsView.scrobbleLfmCredentialSource === "user"
                            text: qsTr("Forget my key")
                            onClicked: settingsView.clearLastFMUserCredential()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        }

                        Item { Layout.fillWidth: true }
                    }
                    HelpText { Layout.fillWidth: true; helpKey: "action.scrobble_save_user_key" }
                    HelpText { Layout.fillWidth: true; helpKey: "action.scrobble_clear_user_key" }
                }

                // ---- ListenBrainz (token, no browser step) ----
                CheckBox {
                    objectName: "settingsScrobbleListenBrainzToggle"
                    property string helpKey: "scrobble.listenbrainz_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                    text: qsTr("Send plays to ListenBrainz")
                    checked: settingsView.scrobbleLbEnabled
                    onToggled: settingsView.scrobbleLbEnabled = checked
                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing; verticalAlignment: Text.AlignVCenter; wrapMode: Text.Wrap }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "scrobble.listenbrainz_enabled"
                }

                Label {
                    Layout.fillWidth: true
                    text: settingsView.scrobbleLbConfigured
                        ? qsTr("Token stored (%1). It never leaves the system keyring.").arg(settingsView.scrobbleLbHint)
                        : qsTr("ListenBrainz uses a user token, not an API key. Create one at listenbrainz.org/settings and paste it here once.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    TextField {
                        objectName: "settingsScrobbleListenBrainzTokenField"
                        property string helpKey: "scrobble.listenbrainz_token"
                        Accessible.name: qsTr("ListenBrainz user token")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        Layout.fillWidth: true
                        enabled: settingsView.scrobbleLbEnabled
                        text: settingsView.scrobbleLbTokenDraft
                        onTextEdited: settingsView.scrobbleLbTokenDraft = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("Paste your ListenBrainz user token")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Button {
                        objectName: "settingsScrobbleSaveListenBrainzButton"
                        property string helpKey: "action.scrobble_save_listenbrainz_token"
                        Accessible.name: qsTr("Store the ListenBrainz token")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        enabled: settingsView.scrobbleLbEnabled && !settingsView.scrobbleAuthBusy
                        text: qsTr("Store token")
                        onClicked: settingsView.saveListenBrainzToken()
                        background: Rectangle { radius: Theme.radiusPill; color: parent.enabled ? Theme.bgSurface : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleClearListenBrainzButton"
                        property string helpKey: "action.scrobble_clear_listenbrainz_token"
                        Accessible.name: qsTr("Forget the ListenBrainz token")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        visible: settingsView.scrobbleLbConfigured
                        text: qsTr("Forget token")
                        onClicked: settingsView.clearListenBrainzToken()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HelpText { Layout.fillWidth: true; helpKey: "scrobble.listenbrainz_token" }
                HelpText { Layout.fillWidth: true; helpKey: "action.scrobble_save_listenbrainz_token" }
                HelpText { Layout.fillWidth: true; helpKey: "action.scrobble_clear_listenbrainz_token" }

                // ---- Queue controls ----
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    Item { Layout.fillWidth: true }

                    Button {
                        objectName: "settingsScrobbleFlushButton"
                        property string helpKey: "action.flush_scrobbles"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Flush Queue Now")
                        enabled: settingsView.hasBridge && coreBridge.coreConnected
                        onClicked: settingsView.flushScrobbleQueue()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobblePurgeButton"
                        property string helpKey: "action.purge_scrobbles"
                        Accessible.name: qsTr("Delete local scrobble records")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: settingsView.scrobblePurgeArmed
                            ? qsTr("Confirm: delete local queue")
                            : qsTr("Delete Local Queue")
                        onClicked: settingsView.purgeScrobbleQueue()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }

                    Button {
                        objectName: "settingsScrobbleSaveButton"
                        property string helpKey: "action.save_scrobbles"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Save Scrobble Settings")
                        onClicked: settingsView.saveSettings()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                        contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.flush_scrobbles"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.purge_scrobbles"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.save_scrobbles"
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
                        objectName: "settingsSection_metadata"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                CheckBox {
                    objectName: "settingsMetadataMusicBrainzToggle"
                    property string helpKey: "metadata.musicbrainz_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "metadata.musicbrainz_enabled"
                }

                CheckBox {
                    objectName: "settingsMetadataCoverArtToggle"
                    property string helpKey: "metadata.coverartarchive_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "metadata.coverartarchive_enabled"
                }

                CheckBox {
                    objectName: "settingsMetadataListenBrainzToggle"
                    property string helpKey: "metadata.listenbrainz_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "metadata.listenbrainz_enabled"
                }

                CheckBox {
                    objectName: "settingsMetadataLrclibToggle"
                    property string helpKey: "metadata.lrclib_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "metadata.lrclib_enabled"
                }

                Rectangle {
                    Layout.fillWidth: true
                    height: 1
                    color: Theme.borderSubtle
                }

                Label {
                    text: qsTr("Home Discover Shelves")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                CheckBox {
                    objectName: "settingsHomePopularAllTimeToggle"
                    property string helpKey: "home_discover.popular_all_time_enabled"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    text: qsTr("Popular Albums (All-Time)")
                    checked: settingsView.homePopularAllTimeEnabled
                    onToggled: settingsView.homePopularAllTimeEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.popular_all_time_enabled"
                }

                CheckBox {
                    objectName: "settingsHomePopularMonthToggle"
                    property string helpKey: "home_discover.popular_month_enabled"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    text: qsTr("Popular This Month (last 30 days)")
                    checked: settingsView.homePopularMonthEnabled
                    onToggled: settingsView.homePopularMonthEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.popular_month_enabled"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        objectName: "settingsHomePopularGenreToggle"
                        property string helpKey: "home_discover.popular_by_genre_enabled"
                        Accessible.description: SettingsHelp.describe(helpKey)
                        text: qsTr("Popular by Genre")
                        checked: settingsView.homePopularByGenreEnabled
                        onToggled: settingsView.homePopularByGenreEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    ComboBox {
                        objectName: "settingsHomePopularGenreCombo"
                        property string helpKey: "home_discover.selected_genre"
                        Accessible.name: qsTr("Default discovery genre")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: settingsView.homePopularByGenreEnabled
                        model: settingsView.homeGenreChoices
                        textRole: "label"
                        currentIndex: {
                            for (var i = 0; i < model.length; ++i) {
                                if (model[i].key === settingsView.homeSelectedGenre) return i
                            }
                            return 0
                        }
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) settingsView.homeSelectedGenre = model[idx].key
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.popular_by_genre_enabled"
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.selected_genre"
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        objectName: "settingsHomePopularDecadeToggle"
                        property string helpKey: "home_discover.popular_by_decade_enabled"
                        Accessible.description: SettingsHelp.describe(helpKey)
                        text: qsTr("Popular by Decade")
                        checked: settingsView.homePopularByDecadeEnabled
                        onToggled: settingsView.homePopularByDecadeEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }

                    ComboBox {
                        objectName: "settingsHomePopularDecadeCombo"
                        property string helpKey: "home_discover.selected_decade"
                        Accessible.name: qsTr("Default discovery decade")
                        Accessible.description: SettingsHelp.describe(helpKey)
                        enabled: settingsView.homePopularByDecadeEnabled
                        model: settingsView.homeDecadeChoices
                        textRole: "label"
                        currentIndex: {
                            for (var i = 0; i < model.length; ++i) {
                                if (model[i].key === settingsView.homeSelectedDecade) return i
                            }
                            return 3
                        }
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) settingsView.homeSelectedDecade = model[idx].key
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.popular_by_decade_enabled"
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.selected_decade"
                }

                CheckBox {
                    objectName: "settingsHomeFreshReleasesToggle"
                    property string helpKey: "home_discover.fresh_releases_enabled"
                    Accessible.description: SettingsHelp.describe(helpKey)
                    text: qsTr("Fresh Community Releases (ListenBrainz)")
                    checked: settingsView.homeFreshReleasesEnabled
                    onToggled: settingsView.homeFreshReleasesEnabled = checked
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "home_discover.fresh_releases_enabled"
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
                        objectName: "settingsMetadataTheAudioDbToggle"
                        property string helpKey: "metadata.theaudiodb_enabled"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                        objectName: "settingsMetadataTheAudioDbKeyField"
                        property string helpKey: "metadata.theaudiodb_api_key"
                        Accessible.name: qsTr("TheAudioDB API key")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.theaudiodb_enabled"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.theaudiodb_api_key"
                }

                // Fanart.tv
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        objectName: "settingsMetadataFanartTvToggle"
                        property string helpKey: "metadata.fanarttv_enabled"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                        objectName: "settingsMetadataFanartTvKeyField"
                        property string helpKey: "metadata.fanarttv_api_key"
                        Accessible.name: qsTr("Fanart.tv API key")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.fanarttv_enabled"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.fanarttv_api_key"
                }

                // Last.fm
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceMd

                    CheckBox {
                        objectName: "settingsMetadataLastFmToggle"
                        property string helpKey: "metadata.lastfm_enabled"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                        objectName: "settingsMetadataLastFmKeyField"
                        property string helpKey: "metadata.lastfm_api_key"
                        Accessible.name: qsTr("Last.fm metadata API key")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.lastfm_enabled"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "metadata.lastfm_api_key"
                }

                // Deezer Public Search
                CheckBox {
                    objectName: "settingsMetadataDeezerToggle"
                    property string helpKey: "metadata.deezer_enabled"
                    Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    Layout.columnSpan: settingsView.narrowLayout ? 1 : 2
                    helpKey: "metadata.deezer_enabled"
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: saveBtn
                        objectName: "settingsMetadataSaveButton"
                        property string helpKey: "action.save_metadata"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.save_metadata"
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
                        objectName: "settingsSection_cache"
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }

                    Button {
                        id: refreshStatsBtn
                        objectName: "settingsCacheRefreshButton"
                        property string helpKey: "action.refresh_cache_stats"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.refresh_cache_stats"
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
                        objectName: "settingsCacheClearAllButton"
                        property string helpKey: "action.clear_cache"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Clear All Cache")
                        onClicked: settingsView.clearCache("all")
                        HoverToolTip { text: qsTr("Delete every cached file; downloads and offline pins are kept") }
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
                        objectName: "settingsCacheClearArtworkButton"
                        property string helpKey: "action.clear_artwork"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Clear Artwork Only")
                        onClicked: settingsView.clearCache("artwork")
                        HoverToolTip { text: qsTr("Delete cached artwork only; audio files and pins are kept") }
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.clear_cache"
                }

                Rectangle {
                    Layout.fillWidth: true
                    height: 1
                    color: Theme.borderSubtle
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Unified Track Source Cache")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontMd
                    font.bold: true
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: 2
                    columnSpacing: Theme.spaceLg
                    rowSpacing: Theme.spaceXs

                    Label { text: qsTr("Cached Track Locators:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label {
                        objectName: "settingsTrackSourceTotalLabel"
                        text: String(settingsView.trackSourceCacheTotal)
                        color: Theme.textPrimary
                        font.bold: true
                        font.pixelSize: Theme.fontSm
                    }

                    Label { text: qsTr("Breakdown by Source:"); color: Theme.textMuted; font.pixelSize: Theme.fontSm }
                    Label {
                        objectName: "settingsTrackSourceBreakdownLabel"
                        Layout.fillWidth: true
                        wrapMode: Text.Wrap
                        text: qsTr("YouTube Music: %1 • Archive: %2 • Debrid: %3 • Swarm: %4 • PeerPolis: %5")
                            .arg(Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.youtube_music) || 0))
                            .arg(Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.archive) || 0))
                            .arg(Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.debrid_cached) || 0))
                            .arg(Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.public_swarm) || 0))
                            .arg(Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.peerpolis_group) || 0))
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                    }
                }

                RowLayout {
                    spacing: Theme.spaceSm

                    Button {
                        id: clearTrackSourcesAllBtn
                        objectName: "settingsTrackSourceClearAllButton"
                        property string helpKey: "action.clear_track_source_cache"
                        Accessible.name: qsTr("Clear Track Source Cache")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Clear Track Source Cache")
                        enabled: settingsView.trackSourceCacheTotal > 0
                        onClicked: settingsView.clearTrackSourceCache("")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: clearTrackSourcesAllBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: clearTrackSourcesAllBtn.text
                            color: clearTrackSourcesAllBtn.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }

                    Button {
                        id: clearTrackSourcesYtBtn
                        objectName: "settingsTrackSourceClearYouTubeButton"
                        property string helpKey: "action.clear_track_source_cache"
                        Accessible.name: qsTr("Clear YouTube Source Links")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Clear YouTube Links")
                        visible: Number((settingsView.trackSourceCacheByKind && settingsView.trackSourceCacheByKind.youtube_music) || 0) > 0
                        onClicked: settingsView.clearTrackSourceCache("youtube_music")
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: clearTrackSourcesYtBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: clearTrackSourcesYtBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.clear_track_source_cache"
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.clear_artwork"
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
                        objectName: "settingsSection_shortcuts"
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: Shortcuts.summary(["playPause", "focusSearch", "toggleQueue", "downloadAlbum", "showShortcuts"], " • ")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }

                    Button {
                        id: openShortcutsBtn
                        objectName: "settingsShortcutsOpenButton"
                        property string helpKey: "action.shortcuts"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        implicitHeight: Theme.touchTargetMin
                        text: qsTr("Open Keyboard Shortcuts Reference (%1)").arg(Shortcuts.label("showShortcuts"))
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
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.shortcuts"
                }
            }
        }

        // Core Runtime & Debug Mode Card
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
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2

                        Label {
                            text: qsTr("Diagnostics & Debug Mode")
                        objectName: "settingsSection_diagnostics"
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontMd
                            font.bold: true
                        }

                        Label {
                            Layout.fillWidth: true
                            text: qsTr("Applies immediately without restart: raises log level to DEBUG on stderr, writes a rotated 0600 log file, and enables the Debug sidebar view.")
                            color: Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                        }
                    }

                    Switch {
                        id: settingsDebugSwitch
                        objectName: "settingsDebugModeSwitch"
                        property string helpKey: "debug.enabled"
                        Accessible.name: qsTr("Debug mode logging")
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        text: qsTr("Debug Mode")
                        checked: settingsView.hasBridge ? coreBridge.debugMode : false
                        onToggled: {
                            if (settingsView.hasBridge) {
                                coreBridge.setDebugMode(checked)
                            }
                        }
                        contentItem: Label {
                            text: settingsDebugSwitch.text
                            color: settingsDebugSwitch.checked ? Theme.accent : Theme.textSecondary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: settingsDebugSwitch.indicator.width + settingsDebugSwitch.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "debug.enabled"
                }

                Label {
                    visible: settingsView.hasBridge && coreBridge.debugLogFilePath.length > 0
                    Layout.fillWidth: true
                    text: qsTr("Debug log file: %1 (%2)")
                        .arg(settingsView.hasBridge ? coreBridge.debugLogFilePath : "")
                        .arg(settingsView.hasBridge ? coreBridge.formatBytes(coreBridge.debugLogFileSizeBytes) : "0 B")
                    color: Theme.textMuted
                    font.family: "monospace"
                    font.pixelSize: 11
                    elide: Text.ElideMiddle
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Client: %1  •  Core: %2  •  ABI: %3  •  Go: %4  •  Status: %5")
                            .arg(Qt.application.version && Qt.application.version.length > 0 ? Qt.application.version : "unknown")
                            .arg(settingsView.hasBridge ? coreBridge.coreVersion : "unknown")
                            .arg(settingsView.hasBridge && coreBridge.abiVersion > 0 ? coreBridge.abiVersion : "unknown")
                            .arg(settingsView.hasBridge ? coreBridge.goVersion : "unknown")
                            .arg(settingsView.hasBridge ? coreBridge.lastPingStatus : "offline")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }

                    Button {
                        id: openDebugBtn
                        objectName: "settingsDebugConsoleButton"
                        property string helpKey: "action.debug_console"
                        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
                        implicitHeight: 32
                        text: qsTr("Open Debug Console")
                        onClicked: settingsView.openDebug()
                        background: Rectangle {
                            radius: Theme.radiusPill
                            color: openDebugBtn.hovered ? Theme.bgHover : Theme.bgSurface
                            border.color: Theme.borderSubtle
                        }
                        contentItem: Label {
                            text: openDebugBtn.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            font.bold: true
                            leftPadding: Theme.spaceMd
                            rightPadding: Theme.spaceMd
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }
                HelpText {
                    Layout.fillWidth: true
                    helpKey: "action.debug_console"
                }
            }
        }

        Label {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            text: qsTr("Desktop Integration")
            objectName: "settingsSection_desktop"
            color: Theme.textPrimary
            font.pixelSize: Theme.fontLg
            font.bold: true
        }

        DesktopSettingsSection {
            id: desktopSettingsSection
            objectName: "desktopSettingsSectionCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            trayAvailable: settingsView.hasDesktopIntegration ? desktopIntegration.trayAvailable : false
            trayEnabled: settingsView.desktopTrayEnabled
            closeToTray: settingsView.desktopCloseToTray
            notificationsEnabled: settingsView.desktopNotificationsEnabled
            notifyDownloads: settingsView.desktopNotifyDownloads
            notifyPlaybackErrors: settingsView.desktopNotifyPlaybackErrors
            notifyUpdates: settingsView.desktopNotifyUpdates
            notificationTitles: settingsView.desktopNotificationTitles
            crashReportsEnabled: settingsView.desktopCrashReportsEnabled
            crashReportAvailable: settingsView.hasDesktopIntegration ? desktopIntegration.crashReportAvailable : false
            crashReportSummary: settingsView.hasDesktopIntegration ? desktopIntegration.crashReportSummary : ""
            notificationBackend: settingsView.hasDesktopIntegration ? desktopIntegration.notificationBackend : "none"
            onSettingChanged: function(key, value) { settingsView.applyDesktopSetting(key, value) }
            onCrashPreviewRequested: {
                if (!settingsView.hasDesktopIntegration) return
                settingsView.crashReportPreviewText = desktopIntegration.previewCrashReport()
                crashReportDialog.reportText = settingsView.crashReportPreviewText
                crashReportDialog.reportSummary = desktopIntegration.crashReportSummary
                crashReportDialog.open()
            }
            onCrashDeleteRequested: {
                if (settingsView.hasDesktopIntegration) desktopIntegration.discardCrashReport()
            }
        }

        UpdateCard {
            id: updateCard
            objectName: "updateCardView"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            state: settingsView.hasDesktopIntegration ? desktopIntegration.updateState : "not_checked"
            reason: settingsView.hasDesktopIntegration ? desktopIntegration.updateReason : ""
            currentVersion: settingsView.hasDesktopIntegration ? desktopIntegration.updateCurrentVersion : ""
            latestVersion: settingsView.hasDesktopIntegration ? desktopIntegration.updateLatestVersion : ""
            signatureStatus: settingsView.hasDesktopIntegration ? desktopIntegration.updateSignatureStatus : ""
            downloadUrl: settingsView.hasDesktopIntegration ? desktopIntegration.updateDownloadUrl : ""
            message: settingsView.hasDesktopIntegration ? desktopIntegration.updateMessage : ""
            autoCheck: settingsView.desktopUpdateCheckEnabled
            channel: settingsView.desktopUpdateChannel
            onCheckRequested: function(force) {
                if (settingsView.hasDesktopIntegration) desktopIntegration.checkForUpdates(force)
            }
            onDownloadRequested: {
                if (settingsView.hasDesktopIntegration) desktopIntegration.openDownloadPage()
            }
            onDismissRequested: function(version) {
                settingsView.desktopUpdateNoticeDismissedVersion = version
                settingsView.saveSettings()
                if (settingsView.hasDesktopIntegration) desktopIntegration.dismissUpdateVersion(version)
            }
            onAutoCheckToggled: function(enabled) {
                settingsView.desktopUpdateCheckEnabled = enabled
                settingsView.saveSettings()
                if (enabled && settingsView.hasDesktopIntegration) desktopIntegration.checkForUpdates(false)
            }
            onUpdateChannelChanged: function(channel) {
                settingsView.desktopUpdateChannel = channel
                settingsView.saveSettings()
            }
        }

        AboutSection {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
        }
    }

    CrashReportDialog {
        id: crashReportDialog
        onSaveRequested: function(path) {
            if (settingsView.hasDesktopIntegration && desktopIntegration.saveCrashReport(path)) {
                settingsView.statusMessage = qsTr("Crash report saved.")
                settingsView.statusIsError = false
            } else {
                settingsView.statusMessage = qsTr("Couldn't save the crash report there.")
                settingsView.statusIsError = true
            }
        }
        onDeleteRequested: {
            if (settingsView.hasDesktopIntegration) desktopIntegration.discardCrashReport()
            crashReportDialog.close()
        }
    }

    // Mandatory pre-apply confirmation: storage.set only rewrites config.toml and does
    // not move existing pool/cache files. This must be acknowledged before persisting.
    // qmllint disable unqualified
    Dialog {
        id: storageApplyConfirmDialog
        objectName: "storageApplyConfirm"
        title: qsTr("Apply storage path change?")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(settingsView.width - 32, 560)
        closePolicy: Popup.CloseOnEscape

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                objectName: "storageApplyConfirmText"
                Layout.fillWidth: true
                text: qsTr("This changes the configured location only. Existing pool/cache files are not moved. After restart, data in the old folder is reported as detached leases and storage GC will not sweep it.")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            Repeater {
                model: settingsView.storagePendingWarnings ? settingsView.storagePendingWarnings : []
                delegate: RowLayout {
                    required property var modelData
                    Layout.fillWidth: true
                    spacing: 4
                    Icon {
                        name: "warning"
                        size: Theme.iconXs
                        color: Theme.statusWarning
                    }
                    Label {
                        Layout.fillWidth: true
                        text: modelData
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }
            }

            Label {
                Layout.fillWidth: true
                text: settingsView.storagePendingAction === "reset"
                    ? qsTr("Reset restores the daemon default paths.")
                    : qsTr("Target: %1").arg(settingsView.storageInputFor(settingsView.storagePendingTarget))
                color: Theme.textSecondary
                font.pixelSize: Theme.fontXs
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Item { Layout.fillWidth: true }

                Button {
                    id: storageApplyConfirmCancelBtn
                    objectName: "settingsStorageApplyConfirmCancelButton"
                    Accessible.name: qsTr("Cancel storage path change")
                    text: qsTr("Cancel")
                    onClicked: settingsView.cancelStorageApply()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: storageApplyConfirmCancelBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }

                Button {
                    id: storageApplyConfirmApplyBtn
                    objectName: "storageApplyConfirmButton"
                    Accessible.name: settingsView.storagePendingAction === "reset"
                        ? qsTr("Reset storage paths to the daemon defaults")
                        : qsTr("Apply the storage path change")
                    enabled: settingsView.storageMutationAllowed && !settingsView.storageBusy
                    text: settingsView.storagePendingAction === "reset" ? qsTr("Reset to default") : qsTr("Apply")
                    Accessible.description: settingsView.storagePendingAction === "reset"
                        ? qsTr("Resets both storage paths to the daemon defaults; files are not deleted")
                        : qsTr("Applies the new storage paths; the daemon moves files after restart")
                    onClicked: settingsView.confirmStorageApply()
                    HoverToolTip {
                        text: settingsView.storagePendingAction === "reset"
                            ? qsTr("Reset both storage paths to the daemon defaults after confirmation")
                            : qsTr("Apply the new storage paths; the daemon moves files after restart")
                    }
                    background: Rectangle { radius: Theme.radiusPill; color: storageApplyConfirmApplyBtn.enabled ? Theme.accent : Theme.bgElevated; border.color: storageApplyConfirmApplyBtn.enabled ? Theme.accent : Theme.borderSubtle }
                    contentItem: Label { text: storageApplyConfirmApplyBtn.text; color: storageApplyConfirmApplyBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: 14; rightPadding: 14 }
                }
            }
        }

        onClosed: {
            settingsView.storageApplyConfirmVisible = false
        }
    }

    // UI M27.1: destructive confirmation for removing the empty legacy folder.
    // There is no automatic path to this dialog: it only opens from the button.
    Dialog {
        id: libraryRemoveLegacyRootDialog
        objectName: "libraryRemoveLegacyRootDialog"
        title: qsTr("Remove the legacy downloads folder?")
        modal: true
        anchors.centerIn: Overlay.overlay
        width: Math.min(settingsView.width - 32, 520)
        closePolicy: Popup.CloseOnEscape

        background: Rectangle {
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
        }

        contentItem: ColumnLayout {
            spacing: Theme.spaceSm

            Label {
                Layout.fillWidth: true
                text: qsTr("This removes %1, which contains no files. The peerpolisd content library is not affected. The folder is only recreated if the app ever needs to store a local copy again.")
                    .arg(settingsView.libraryLegacyRootPath)
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }

            RowLayout {
                Layout.fillWidth: true
                spacing: Theme.spaceSm

                Item { Layout.fillWidth: true }

                Button {
                    id: libraryRemoveLegacyRootCancelBtn
                    objectName: "libraryRemoveLegacyRootCancel"
                    property string helpKey: "offline.path_actions"
                    Accessible.name: qsTr("Keep the legacy downloads folder")
                    Accessible.description: qsTr("Close the dialog without removing anything")
                    text: qsTr("Keep folder")
                    onClicked: settingsView.cancelRemoveLegacyRoot()
                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    contentItem: Label { text: libraryRemoveLegacyRootCancelBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                }

                Button {
                    id: libraryRemoveLegacyRootConfirmBtn
                    objectName: "libraryRemoveLegacyRootConfirm"
                    property string helpKey: "offline.path_actions"
                    Accessible.name: qsTr("Remove the empty legacy downloads folder")
                    Accessible.description: qsTr("Delete only the empty folder; no file is ever removed")
                    enabled: settingsView.libraryLegacyRootRetirable && !settingsView.libraryBusy
                    text: qsTr("Remove folder")
                    onClicked: settingsView.confirmRemoveLegacyRoot()
                    HoverToolTip { text: qsTr("Remove the empty legacy folder; no file is deleted") }
                    background: Rectangle {
                        radius: Theme.radiusPill
                        color: libraryRemoveLegacyRootConfirmBtn.enabled ? Theme.statusError : Theme.bgElevated
                        border.color: libraryRemoveLegacyRootConfirmBtn.enabled ? Theme.statusError : Theme.borderSubtle
                    }
                    contentItem: Label {
                        text: libraryRemoveLegacyRootConfirmBtn.text
                        color: libraryRemoveLegacyRootConfirmBtn.enabled ? Theme.bgCanvas : Theme.textMuted
                        font.bold: true
                        font.pixelSize: Theme.fontXs
                        leftPadding: 14
                        rightPadding: 14
                    }
                }
            }
        }

        onClosed: {
            settingsView.legacyRootConfirmVisible = false
        }
    }
    // qmllint enable unqualified

    // Compact toggle used by the UI Milestone 11 prefetch / album-cache controls.
    component SettingsToggle: CheckBox {
        id: settingsToggle
        property string toggleText: ""
        property string helpKey: ""
        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
        Layout.fillWidth: true
        text: toggleText
        font.pixelSize: Theme.fontSm
        contentItem: Label {
            text: settingsToggle.toggleText
            color: Theme.textPrimary
            font.pixelSize: Theme.fontSm
            leftPadding: settingsToggle.indicator.width + settingsToggle.spacing
            verticalAlignment: Text.AlignVCenter
            wrapMode: Text.Wrap
        }
    }
    }

    // UI M72: floating back-to-top button, only after scrolling away from the index.
    RoundButton {
        id: backToTopButton
        objectName: "settingsBackToTopButton"
        property string helpKey: "settings.back_to_top"
        visible: settingsView.scrollOffset > 320
        width: 48
        height: 48
        // Declared inside SettingsView but moved out of the ScrollView content so
        // it floats over the viewport and the ScrollView keeps one content child.
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.margins: Theme.spaceLg
        z: 50
        Accessible.name: qsTr("Back to top of settings")
        Accessible.description: helpKey.length > 0 ? SettingsHelp.describe(helpKey) : ""
        onClicked: settingsView.scrollToTop()

        contentItem: Icon {
            name: "arrow_upward"
            size: Theme.iconMd
            color: Theme.textPrimary
        }

        HoverToolTip {
            text: qsTr("Back to top")
        }
    }

}
