import QtQuick
import QtQuick.Controls
import QtQuick.Dialogs
import QtQuick.Layouts
import PeerPolis.Music

ScrollView {
    id: addonsView

    signal openGroupsRequested()

    readonly property bool hasBridge: typeof coreBridge !== "undefined" && coreBridge !== null
    readonly property var archiveCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool archiveSupported: !!(archiveCaps.probed && archiveCaps.archive && archiveCaps.archive.supported)
    property string archiveStatusMessage: ""
    property bool archiveEnabled: false
    property var archiveConfig: ({})
    property string reqArchiveStatusId: ""
    property string reqArchiveConfigId: ""
    property string reqArchiveSetId: ""

    readonly property bool youtubeSupported: !!(archiveCaps.probed && archiveCaps.youtube && archiveCaps.youtube.supported)
    property bool youtubeEnabled: false
    property string youtubePreferredFormat: "opus"
    property string youtubeBinaryState: ""
    property string youtubeBinaryVersion: ""
    property string youtubeBinarySource: ""
    property string youtubeStatusMessage: ""
    property bool youtubeInstalling: false
    property var youtubeConfig: ({})
    property string reqYouTubeProbeId: ""
    property string reqYouTubeConfigId: ""
    property string reqYouTubeSetId: ""
    property string reqYouTubeSetMode: ""
    property string reqYouTubeInstallId: ""
    property bool youtubePlaylistImportSupported: false
    property string youtubePlaylistImportMessage: qsTr("Checking YouTube Music playlist import support…")
    property var youtubePlaylistImportPlaylists: []
    property string reqYouTubePlaylistCapabilityId: ""
    property string reqYouTubePlaylistListId: ""
    property string reqYouTubePlaylistResolveId: ""
    property string reqYouTubePlaylistImportId: ""
    property bool youtubePlaylistImportCommitting: false

    property var httpAddons: []
    property var torznabIndexers: []
    property var subprocessPlugins: []
    property var providers: []
    property string pluginsDir: ""
    property bool externalSupportsLiveOpen: false

    readonly property bool hasCtrl: typeof audioController !== "undefined" && audioController !== null

    // Debrid provider configuration (UI Milestone 11)
    property var debridProviders: []
    property string debridMessage: ""
    property string debridFormKind: "realdebrid"
    property string debridFormName: ""
    property string debridFormToken: ""
    property string debridFormBaseUrl: ""
    property bool debridFormEnabled: true
    property string debridEditId: ""
    property var debridTestResults: ({})
    property bool debridTestRunning: false
    property string reqDebridListId: ""
    property string reqDebridSaveId: ""
    property string reqDebridRemoveId: ""
    property string reqDebridToggleId: ""
    property string reqDebridReorderId: ""
    property string reqDebridTestId: ""
    readonly property var debridCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool debridProbed: !!debridCaps.probed
    readonly property bool debridSupported: !!(debridCaps.debrid && debridCaps.debrid.supported)
    readonly property string debridCapabilityMessage: {
        if (!hasBridge) return ""
        var msgs = coreBridge.daemonCapabilityMessages
        return msgs && msgs.debrid ? msgs.debrid : ""
    }

    // Debrid source peer (UI Milestone 26)
    property var sourceStatus: ({})
    property var sourcePeers: []
    property var sourceProviders: []
    property var sourceActivity: []
    property string sourceMessage: ""
    property int sourceConcurrency: 2
    property string sourcePeerLabel: ""
    property string sourcePeerIdInput: ""
    property string sourcePeerMultiaddrInput: ""
    property string reqSourceStatusId: ""
    property string reqSourceConsentId: ""
    property string reqSourcePeerSaveId: ""
    property string reqSourcePeerRemoveId: ""
    property string reqSourceServeId: ""
    property string reqSourceActivityClearId: ""
    property string reqSourceMetainfoId: ""
    property string reqSourceIndexerLookupId: ""
    property string reqSourceConfigSetId: ""
    property string sourceMetainfoDir: ""
    property bool sourceIndexerLookup: true
    property bool sourceIndexerLookupAvailable: false
    property var sourceConfig: ({})
    property bool sourceConfigEditable: false
    property bool sourceConfigRestartRequired: false
    property var sourceConfigWarnings: []
    property bool sourceDiscoverGlobal: false
    property bool sourceAdvertiseGlobal: false
    property bool sourceDiscoveryEditable: false
    property var sourceDiscoveredPeers: []
    property var sourceDiscoveryWarnings: []
    property string reqSourceDiscoveryId: ""
    property string reqSourceGrantCreateId: ""
    property string reqSourceGrantImportId: ""
    property string sourceGrantText: ""
    property real sourceGrantExpiresAt: 0
    property string sourceGrantImportText: ""
    property bool sourceDiscoveryLoaded: false
    property bool sourceGroupDiscoverySupported: false
    property string sourceGroupDiscoveryReason: ""
    property var sourceDiscoveryGroupIds: []
    property var sourceAdvertiseGroupIds: []
    property var sourceGroupOptions: ({})
    property bool sourceGroupOptionsLoaded: false
    property string reqSourceGroupOptionsId: ""
    property string sourceDiscoverySaveSource: ""
    property bool sourceDiscoverGlobalPrev: false
    property bool sourceAdvertiseGlobalPrev: false
    property bool pendingGroupDialogOpen: false
    property bool sourceGroupChannelSupported: false
    property string sourceGroupChannelReason: ""
    property var sourceGroupChannelCounts: ({})
    property real sourceGroupChannelsCheckedAt: 0
    property bool sourceGroupChannelsStale: false
    readonly property var sourceCaps: hasBridge && coreBridge.daemonCapabilities ? coreBridge.daemonCapabilities : ({})
    readonly property bool sourceProbed: !!sourceCaps.probed
    readonly property bool sourceSupported: !!(sourceCaps.debrid_source && sourceCaps.debrid_source.supported)
    readonly property string sourceCapabilityMessage: {
        if (!hasBridge) return ""
        var msgs = coreBridge.daemonCapabilityMessages
        return msgs && msgs.debrid_source ? msgs.debrid_source : ""
    }
    readonly property bool sourceRoleEnabled: !!(sourceStatus && sourceStatus.role_enabled)
    readonly property bool sourceLocalDaemon: !(sourceStatus && sourceStatus.local_daemon === false)
    readonly property bool sourceConsentOn: !!(sourceStatus && sourceStatus.owner_client_enabled)
    readonly property bool sourceDiscoveryBusy: reqSourceDiscoveryId.length > 0
    readonly property bool sourceDaemonConnected: !sourceStatus || sourceStatus.daemon_connected !== false
    readonly property bool sourceGroupDiscoveryAvailable: sourceGroupDiscoverySupported
                                                        && sourceDiscoveryEditable
                                                        && sourceDaemonConnected
    readonly property string sourceGroupSummaryText: {
        if (!sourceSupported) return ""
        if (!sourceDiscoveryLoaded) return qsTr("Group discovery selection unavailable")
        return qsTr("Discovering in %1 group(s) · Announcing in %2 group(s)")
            .arg(sourceDiscoveryGroupIds.length).arg(sourceAdvertiseGroupIds.length)
    }
    readonly property string sourceGroupSupportNoticeText: {
        if (!sourceSupported) return ""
        if (!sourceDaemonConnected)
            return qsTr("peerpolisd is offline. Showing the last known group discovery selection; changes are disabled.")
        if (!sourceDiscoveryEditable) {
            if (sourceGroupDiscoveryReason === "DISCOVERY_UNSUPPORTED")
                return qsTr("Signed discovery needs peerpolisd 0.22.0 or newer.")
            return ""
        }
        if (!sourceGroupDiscoverySupported) {
            if (sourceGroupDiscoveryReason === "DAEMON_TOO_OLD")
                return qsTr("Group-scoped discovery needs peerpolisd 0.23.0 or newer (Core M18.4). This daemon supports global discovery only.")
            if (sourceGroupDiscoveryReason === "VERSION_UNKNOWN")
                return qsTr("Could not confirm this peerpolisd version. Group-scoped discovery is disabled; older daemons would silently ignore the group lists.")
            return qsTr("Group-scoped discovery is unavailable on this peerpolisd.")
        }
        return ""
    }
    readonly property var sourceGroupWarnings: sourceGroupOptions && sourceGroupOptions.warnings
        ? sourceGroupOptions.warnings : []
    readonly property int sourceGroupChannelActiveCount: Number(sourceGroupChannelCounts.active || 0)
    readonly property int sourceGroupChannelNeedsAttentionCount: (sourceGroupChannelCounts.needs_attention !== undefined)
        ? Number(sourceGroupChannelCounts.needs_attention)
        : (Number(sourceGroupChannelCounts.inactive || 0) + Number(sourceGroupChannelCounts.unavailable || 0))
    readonly property string sourceGroupRuntimeSummaryText: {
        if (!sourceGroupChannelSupported || !sourceDiscoveryLoaded) return ""
        var text = qsTr("Active %1 · Needs attention %2")
            .arg(sourceGroupChannelActiveCount).arg(sourceGroupChannelNeedsAttentionCount)
        if (sourceGroupChannelsStale || !sourceDaemonConnected) text += qsTr(" (last known)")
        return text
    }

    property string statusMessage: ""
    property bool statusIsError: false
    property var scanWarnings: []

    // Form fields
    property string httpManifestUrlInput: ""
    property string torznabEditId: ""
    property string torznabNameInput: ""
    property string torznabUrlInput: ""
    property string torznabApiKeyInput: ""
    property string torznabCategoriesInput: "3000,3040"

    // Live Test Query state
    property string testArtistInput: ""
    property string testTitleInput: ""
    property string testAlbumInput: ""
    property string testProviderId: ""
    property bool testRunning: false
    property var testResults: []

    property string reqListId: ""
    property string reqInstallId: ""
    property string reqTorznabAddId: ""
    property string reqScanId: ""
    property string reqReorderId: ""
    property string reqTestId: ""
    property string reqMutateId: ""

    contentWidth: availableWidth
    clip: true

    function loadAll() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqListId = coreBridge.callAsyncParams("addons.list", {})
        refreshArchive()
        refreshYouTube()
    }

    function refreshYouTube() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqYouTubeProbeId.length === 0) reqYouTubeProbeId = coreBridge.callAsyncParams("youtube.probe", {})
        if (reqYouTubeConfigId.length === 0) reqYouTubeConfigId = coreBridge.callAsyncParams("youtube.config.get", {})
        refreshYouTubePlaylistCapability()
    }

    function refreshYouTubePlaylistCapability() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqYouTubePlaylistCapabilityId.length > 0) return
        reqYouTubePlaylistCapabilityId = coreBridge.callAsyncParams("youtube.playlist.capability", {})
    }

    function openYouTubePlaylistImport() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (!youtubePlaylistImportSupported) {
            youtubeStatusMessage = youtubePlaylistImportMessage
            return
        }
        youtubePlaylistImportPlaylists = []
        reqYouTubePlaylistListId = coreBridge.callAsyncParams("library.playlists.list", {})
        youtubePlaylistImportDialog.playlists = []
        youtubePlaylistImportDialog.defaultPlaylistId = ""
        youtubePlaylistImportDialog.openWith("", "youtube")
    }

    function youtubePlaylistTargetParams() {
        var params = {}
        var targetId = youtubePlaylistImportDialog.targetPlaylistId
        var targetName = youtubePlaylistImportDialog.targetPlaylistName
        if (targetId.length > 0) {
            params.target_playlist_id = targetId
        } else if (targetName.length > 0) {
            params.name = targetName
        }
        return params
    }

    function requestYouTubePlaylistPreview(source, cursor, limit) {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqYouTubePlaylistResolveId = coreBridge.callAsyncParams("youtube.playlist.resolve", {
            playlist_id: source,
            cursor: cursor || "",
            limit: limit
        })
    }

    function requestYouTubePlaylistCommit() {
        if (!hasBridge || !coreBridge.coreConnected) return
        var params = youtubePlaylistTargetParams()
        params.playlist_id = youtubePlaylistImportDialog.youtubeResolvedSource
        params.dry_run = false
        youtubePlaylistImportCommitting = true
        reqYouTubePlaylistResolveId = ""
        reqYouTubePlaylistImportId = coreBridge.callAsyncParams("youtube.playlist.import", params)
    }

    function setYouTubeEnabled(enabled) {
        if (!hasBridge || !coreBridge.coreConnected) return
        var cfg = youtubeConfig ? JSON.parse(JSON.stringify(youtubeConfig)) : ({})
        cfg.enabled = !!enabled
        reqYouTubeSetMode = "enabled"
        reqYouTubeSetId = coreBridge.callAsyncParams("youtube.config.set", cfg)
    }

    function setYouTubePreferredFormat(formatPref) {
        if (!hasBridge || !coreBridge.coreConnected) return
        var normalized = String(formatPref || "").toLowerCase() === "m4a" ? "m4a" : "opus"
        youtubePreferredFormat = normalized
        var cfg = youtubeConfig ? JSON.parse(JSON.stringify(youtubeConfig)) : ({})
        cfg.enabled = !!youtubeEnabled
        cfg.preferred_format = normalized
        reqYouTubeSetMode = "format"
        reqYouTubeSetId = coreBridge.callAsyncParams("youtube.config.set", cfg)
    }

    function installYouTubeBinary() {
        if (!hasBridge || !coreBridge.coreConnected || youtubeInstalling) return
        youtubeInstalling = true
        youtubeStatusMessage = qsTr("Installing or updating yt-dlp via peerpolisd...")
        reqYouTubeInstallId = coreBridge.callAsyncParams("youtube.install", { upgrade: true, include_ffmpeg: true })
    }

    function youtubeBinarySummary() {
        if (!hasBridge) return qsTr("Connect to peerpolisd to use YouTube Music.")
        if (!youtubeSupported) return qsTr("Requires peerpolisd 0.35.0 or newer (Core M20.3).")
        if (youtubeInstalling) return qsTr("Installing yt-dlp via peerpolisd...")
        var st = String(youtubeBinaryState || "").toLowerCase()
        if (st === "ready" || st === "BINARY_READY") {
            return youtubeBinaryVersion.length > 0
                ? qsTr("yt-dlp ready (v%1)").arg(youtubeBinaryVersion)
                : qsTr("yt-dlp ready")
        }
        if (st === "outdated" || st === "BINARY_OUTDATED") {
            return youtubeBinaryVersion.length > 0
                ? qsTr("yt-dlp outdated (v%1) — upgrade recommended").arg(youtubeBinaryVersion)
                : qsTr("yt-dlp outdated — upgrade recommended")
        }
        if (st === "missing" || st === "BINARY_MISSING") {
            return qsTr("yt-dlp missing — install via peerpolisd")
        }
        return youtubeStatusMessage.length > 0 ? youtubeStatusMessage : qsTr("Checking yt-dlp capability...")
    }

    function refreshArchive() {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (reqArchiveStatusId.length === 0) reqArchiveStatusId = coreBridge.callAsyncParams("archive.status", {})
        if (reqArchiveConfigId.length === 0) reqArchiveConfigId = coreBridge.callAsyncParams("archive.config.get", {})
    }

    function setArchiveEnabled(enabled) {
        if (!hasBridge || !archiveConfig) return
        var cfg = archiveConfig
        cfg.enabled = !!enabled
        reqArchiveSetId = coreBridge.callAsyncParams("archive.config.set", { config: cfg })
    }

    function applySnapshot(snap) {
        if (!snap) return
        httpAddons = snap.http_addons ? snap.http_addons : []
        torznabIndexers = snap.torznab_indexers ? snap.torznab_indexers : []
        subprocessPlugins = snap.subprocess_plugins ? snap.subprocess_plugins : []
        providers = snap.providers ? snap.providers : []
        if (snap.plugins_dir !== undefined) pluginsDir = snap.plugins_dir
        if (snap.external_supports_live_open !== undefined) externalSupportsLiveOpen = !!snap.external_supports_live_open
    }

    function installHttpAddon() {
        var u = httpManifestUrlInput.trim()
        if (!hasBridge || !coreBridge.coreConnected || u.length === 0) return
        statusMessage = qsTr("Fetching and validating manifest.json...")
        statusIsError = false
        reqInstallId = coreBridge.callAsyncParams("addons.http.install", { manifest_url: u })
    }

    function saveTorznabIndexer() {
        var n = torznabNameInput.trim()
        var u = torznabUrlInput.trim()
        if (!hasBridge || !coreBridge.coreConnected || n.length === 0 || u.length === 0) return
        statusMessage = qsTr("Saving Torznab indexer...")
        statusIsError = false
        var params = {
            name: n,
            base_url: u,
            api_key: torznabApiKeyInput.trim(),
            categories: torznabCategoriesInput.trim().length > 0 ? torznabCategoriesInput.trim() : "3000,3040"
        }
        if (torznabEditId.length > 0) {
            params.id = torznabEditId
        }
        reqTorznabAddId = coreBridge.callAsyncParams("addons.torznab.add", params)
    }

    function clearTorznabForm() {
        torznabEditId = ""
        torznabNameInput = ""
        torznabUrlInput = ""
        torznabApiKeyInput = ""
        torznabCategoriesInput = "3000,3040"
    }

    function scanLocalPlugins() {
        if (!hasBridge || !coreBridge.coreConnected) return
        statusMessage = qsTr("Scanning local plugins directory...")
        statusIsError = false
        reqScanId = coreBridge.callAsyncParams("addons.plugins.scan", {})
    }

    function moveProvider(kind, id, direction) {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqReorderId = coreBridge.callAsyncParams("addons.reorder", {
            kind: kind,
            id: id,
            direction: direction
        })
    }

    function runTestQuery() {
        var artist = testArtistInput.trim()
        var title = testTitleInput.trim()
        if (!hasBridge || !coreBridge.coreConnected || (artist.length === 0 && title.length === 0)) return
        testRunning = true
        testResults = []
        statusMessage = ""
        reqTestId = coreBridge.callAsyncParams("addons.test", {
            artist: artist,
            title: title,
            album: testAlbumInput.trim(),
            provider_id: testProviderId
        })
    }

    function kindLabel(kind) {
        switch (kind) {
        case "http_addon": return qsTr("HTTP ADDON")
        case "torznab": return qsTr("TORZNAB")
        case "subprocess_plugin": return qsTr("PLUGIN")
        default: return kind
        }
    }

    function debridKindLabel(kind) {
        switch (kind) {
        case "realdebrid": return qsTr("REAL-DEBRID")
        case "torbox": return qsTr("TORBOX")
        case "alldebrid": return qsTr("ALLDEBRID")
        case "generic": return qsTr("GENERIC")
        default: return kind ? String(kind).toUpperCase() : qsTr("PROVIDER")
        }
    }

    function debridHostFromUrl(url) {
        var s = url ? String(url).trim() : ""
        var scheme = s.indexOf("://")
        if (scheme >= 0) s = s.substring(scheme + 3)
        var at = s.indexOf("@")
        if (at >= 0) s = s.substring(at + 1)
        var slash = s.indexOf("/")
        if (slash >= 0) s = s.substring(0, slash)
        return s
    }

    function debridPrivacyHost() {
        var host = debridHostFromUrl(debridFormBaseUrl)
        if (host.length > 0) return host
        switch (debridFormKind) {
        case "torbox": return "api.torbox.app"
        case "alldebrid": return "api.alldebrid.com"
        case "realdebrid": return "api.real-debrid.com"
        default: return qsTr("the configured provider host")
        }
    }

    function refreshDebridSource() {
        if (!hasBridge || reqSourceStatusId.length > 0) return
        reqSourceStatusId = coreBridge.callAsyncParams("debrid.source.status", {})
    }

    function applyDebridSourceStatus(data) {
        if (!data) return
        sourceStatus = data
        sourcePeers = data.peers ? data.peers : []
        sourceProviders = data.providers ? data.providers : []
        sourceActivity = data.activity ? data.activity : []
        sourceConcurrency = data.owner_max_concurrent_fills ? Number(data.owner_max_concurrent_fills) : 2
        sourceMetainfoDir = data.metainfo_dir ? String(data.metainfo_dir) : ""
        sourceIndexerLookup = data.indexer_lookup_enabled !== false
        sourceIndexerLookupAvailable = data.indexer_lookup_available === true
        sourceConfig = data.source_config ? data.source_config : ({})
        sourceConfigEditable = data.config_editable === true
        sourceConfigRestartRequired = data.config_restart_required === true
        sourceConfigWarnings = data.config_warnings ? data.config_warnings : []
        sourceDiscoveryEditable = data.discovery_editable === true
        sourceGroupDiscoverySupported = data.group_discovery_supported === true
        sourceGroupDiscoveryReason = data.group_discovery_reason ? String(data.group_discovery_reason) : ""
        sourceGroupChannelSupported = data.group_channel_state_supported === true
        sourceGroupChannelReason = data.group_channel_state_reason ? String(data.group_channel_state_reason) : ""
        sourceGroupChannelCounts = data.group_channel_counts ? data.group_channel_counts : ({})
        sourceGroupChannelsCheckedAt = data.group_channels_checked_at_ms
            ? Number(data.group_channels_checked_at_ms) : 0
        sourceGroupChannelsStale = data.group_channels_stale === true
        if (data.discovery_loaded === true) {
            sourceDiscoveryLoaded = true
            sourceDiscoverGlobal = data.discover_global === true
            sourceAdvertiseGlobal = data.advertise_global === true
            sourceDiscoveryGroupIds = data.discovery_groups ? data.discovery_groups : []
            sourceAdvertiseGroupIds = data.advertise_groups ? data.advertise_groups : []
        }
        sourceDiscoveredPeers = data.discovered_peers ? data.discovered_peers : []
        sourceDiscoveryWarnings = data.discovery_warnings ? data.discovery_warnings : []
        if (sourceGroupDiscoveryAvailable && !sourceGroupOptionsLoaded) refreshSourceGroupOptions()
    }

    function setSourceConsent(enabled) {
        if (!hasBridge) return
        reqSourceConsentId = coreBridge.callAsyncParams("debrid.source.consent.set", {
            enabled: !!enabled,
            max_concurrent_fills: addonsView.sourceConcurrency
        })
    }

    function setSourceConcurrency(value) {
        if (!hasBridge) return
        var v = Math.max(1, Math.min(4, Number(value) || 2))
        reqSourceConsentId = coreBridge.callAsyncParams("debrid.source.consent.set", {
            enabled: addonsView.sourceConsentOn,
            max_concurrent_fills: v
        })
    }

    function editSourceConfig() {
        if (!hasBridge) return
        sourceConfigDialogHandle.openWith(addonsView.sourceConfig)
    }

    function saveSourceConfig(config) {
        if (!hasBridge) return
        reqSourceConfigSetId = coreBridge.callAsyncParams("debrid.source.config.set", {
            config: config
        })
    }

    function setSourceDiscovery(discover, advertise) {
        if (!hasBridge || sourceDiscoveryBusy) return
        sourceDiscoverGlobalPrev = addonsView.sourceDiscoverGlobal
        sourceAdvertiseGlobalPrev = addonsView.sourceAdvertiseGlobal
        sourceDiscoverGlobal = !!discover
        sourceAdvertiseGlobal = !!advertise
        sourceDiscoverySaveSource = "global"
        reqSourceDiscoveryId = coreBridge.callAsyncParams("debrid.source.discovery.set", {
            discover_global: !!discover,
            advertise_global: !!advertise,
            discovery_groups: addonsView.sourceDiscoveryGroupIds,
            advertise_groups: addonsView.sourceAdvertiseGroupIds
        })
    }

    function refreshSourceGroupOptions() {
        if (!hasBridge || reqSourceGroupOptionsId.length > 0) return
        reqSourceGroupOptionsId = coreBridge.callAsyncParams("debrid.source.discovery.groups", {})
    }

    function applySourceGroupOptions(data) {
        sourceGroupOptions = data ? data : ({})
        sourceGroupOptionsLoaded = true
    }

    function openGroupDiscovery() {
        if (!hasBridge || !sourceGroupDiscoveryAvailable) return
        pendingGroupDialogOpen = true
        if (sourceGroupOptionsLoaded) {
            openGroupDiscoveryDialog()
        } else {
            refreshSourceGroupOptions()
        }
    }

    function openGroupDiscoveryDialog() {
        pendingGroupDialogOpen = false
        groupDiscoveryDialogHandle.openWith(addonsView.sourceGroupOptions, addonsView.sourceRoleEnabled)
    }

    function saveDiscoveryGroups(discoverIds, advertiseIds) {
        if (!hasBridge || sourceDiscoveryBusy) return
        sourceDiscoverySaveSource = "groups"
        reqSourceDiscoveryId = coreBridge.callAsyncParams("debrid.source.discovery.set", {
            discover_global: addonsView.sourceDiscoverGlobal,
            advertise_global: addonsView.sourceAdvertiseGlobal,
            discovery_groups: discoverIds,
            advertise_groups: advertiseIds
        })
    }

    function createSourceGrant() {
        if (!hasBridge) return
        reqSourceGrantCreateId = coreBridge.callAsyncParams("debrid.source.grant.create", {})
    }

    function importSourceGrant() {
        if (!hasBridge) return
        var text = String(addonsView.sourceGrantImportText || "").trim()
        if (text.length === 0) {
            addonsView.sourceMessage = qsTr("Paste a source-peer grant first.")
            return
        }
        reqSourceGrantImportId = coreBridge.callAsyncParams("debrid.source.grant.import", { grant: text })
    }

    function addDiscoveredPeer(peer) {
        if (!hasBridge || !peer) return
        var peerId = peer.peer_id ? String(peer.peer_id) : ""
        var addresses = peer.addresses ? peer.addresses : []
        var multiaddr = addresses.length > 0 ? String(addresses[0]) : ""
        reqSourcePeerSaveId = coreBridge.callAsyncParams("debrid.source.peers.save", {
            label: qsTr("Discovered"),
            peer_id: peerId,
            multiaddr: multiaddr
        })
    }

    function saveSourceMetainfoDir(path) {
        if (!hasBridge) return
        reqSourceMetainfoId = coreBridge.callAsyncParams("debrid.source.metainfo_dir.set", {
            path: String(path || "")
        })
    }

    function setSourceIndexerLookup(enabled) {
        if (!hasBridge) return
        sourceIndexerLookup = !!enabled
        reqSourceIndexerLookupId = coreBridge.callAsyncParams("debrid.source.indexer_lookup.set", {
            enabled: !!enabled
        })
    }

    function setProviderSourceServe(providerId, enabled) {
        if (!hasBridge || !providerId) return
        reqSourceServeId = coreBridge.callAsyncParams("debrid.source.serve.set", {
            provider_id: String(providerId), enabled: !!enabled
        })
    }

    function addSourcePeer() {
        if (!hasBridge) return
        if (sourcePeerIdInput.trim().length === 0) {
            sourceMessage = qsTr("Enter a libp2p peer ID.")
            return
        }
        reqSourcePeerSaveId = coreBridge.callAsyncParams("debrid.source.peers.save", {
            label: sourcePeerLabel.trim(),
            peer_id: sourcePeerIdInput.trim(),
            multiaddr: sourcePeerMultiaddrInput.trim()
        })
    }

    function removeSourcePeer(peerRowId) {
        if (!hasBridge || !peerRowId) return
        reqSourcePeerRemoveId = coreBridge.callAsyncParams("debrid.source.peers.remove", { id: String(peerRowId) })
    }

    function copySourceConfigPath() {
        if (!hasBridge) return
        var path = sourceStatus && sourceStatus.config_path ? String(sourceStatus.config_path) : ""
        if (path.length === 0) return
        coreBridge.copyToClipboard(path)
        sourceMessage = qsTr("Copied the peerpolisd config path.")
    }

    function copySourceUserId(userId) {
        if (!hasBridge || !userId) return
        coreBridge.copyToClipboard(String(userId))
        sourceMessage = qsTr("Copied the requester UserID for allowlist management.")
    }

    function clearSourceActivity() {
        if (!hasBridge) return
        reqSourceActivityClearId = coreBridge.callAsyncParams("debrid.source.activity.clear", {})
    }

    function sourceRoleLabel() {
        if (!sourceSupported) return qsTr("Unsupported daemon")
        if (!sourceRoleEnabled) return qsTr("Role off in peerpolisd")
        if (!sourceLocalDaemon) return qsTr("Requires a local peerpolisd")
        if (!sourceConsentOn) return qsTr("This client is not contributing")
        return qsTr("Contributing")
    }

    function sourceBudgetText() {
        if (!sourceStatus) return ""
        var used = Number(sourceStatus.bytes_fetched_today || 0)
        var budget = Number(sourceStatus.budget_bytes_today || 0)
        var fills = Number(sourceStatus.fills_today || 0)
        var maxFills = Number(sourceStatus.max_fills_today || 0)
        var parts = []
        if (!addonsView.hasBridge) return ""
        if (budget > 0) parts.push(qsTr("%1 of %2 today").arg(coreBridge.formatBytes(used)).arg(coreBridge.formatBytes(budget)))
        else parts.push(qsTr("%1 today").arg(coreBridge.formatBytes(used)))
        if (maxFills > 0) parts.push(qsTr("%1 / %2 fills").arg(fills).arg(maxFills))
        else parts.push(qsTr("%1 fills").arg(fills))
        return parts.join(" • ")
    }

    function sourceActivityStateText(row) {
        if (!row) return ""
        if (row.state === "handed_off") return qsTr("Handed off")
        if (row.state === "failed") return qsTr("Failed")
        if (row.state === "received") return qsTr("Received")
        return String(row.state || "")
    }

    function sourceActivitySummary(row) {
        if (!row) return ""
        var parts = []
        var hash = row.info_hash ? String(row.info_hash) : ""
        if (hash.length > 12) hash = hash.substring(0, 8) + "…" + hash.substring(hash.length - 4)
        if (hash.length > 0) parts.push(qsTr("%1 file %2").arg(hash).arg(Number(row.file_index || 0)))
        if (row.error_copy && String(row.error_copy).length > 0) parts.push(String(row.error_copy))
        else if (row.state === "handed_off") parts.push(qsTr("peerpolisd will verify and seed it"))
        if (row.provider_name && String(row.provider_name).length > 0) parts.push(qsTr("via %1").arg(String(row.provider_name)))
        return parts.join(" • ")
    }

    function loadDebrid() {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqDebridListId = coreBridge.callAsyncParams("debrid.providers.list", {})
    }

    function applyDebridSnapshot(data) {
        if (!data) return
        debridProviders = data.providers ? data.providers : []
        if (data.message !== undefined) debridMessage = data.message ? data.message : ""
    }

    function clearDebridForm() {
        debridFormKind = "realdebrid"
        debridFormName = ""
        debridFormToken = ""
        debridFormBaseUrl = ""
        debridFormEnabled = true
        debridEditId = ""
    }

    function beginEditDebrid(provider) {
        if (!provider) return
        debridEditId = provider.id ? provider.id : ""
        debridFormKind = provider.kind ? provider.kind : "realdebrid"
        debridFormName = provider.name ? provider.name : ""
        // The token is write-only: it is never returned or re-rendered after save.
        debridFormToken = ""
        debridFormBaseUrl = provider.base_url ? provider.base_url : ""
        debridFormEnabled = !!provider.enabled
    }

    function saveDebridProvider() {
        if (!hasBridge || !coreBridge.coreConnected) return
        var baseUrl = debridFormBaseUrl.trim()
        if (debridFormKind === "generic" && baseUrl.length === 0) {
            statusMessage = qsTr("A generic Debrid provider requires an https base URL.")
            statusIsError = true
            return
        }
        var params = {
            kind: debridFormKind,
            enabled: debridFormEnabled
        }
        if (debridEditId.length > 0) params.id = debridEditId
        if (debridFormName.trim().length > 0) params.name = debridFormName.trim()
        // An empty token field keeps the stored token (write-only field).
        if (debridFormToken.length > 0) params.token = debridFormToken
        if (baseUrl.length > 0) params.base_url = baseUrl
        statusMessage = qsTr("Saving Debrid provider...")
        statusIsError = false
        reqDebridSaveId = coreBridge.callAsyncParams("debrid.providers.save", params)
    }

    function removeDebridProvider(id) {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqDebridRemoveId = coreBridge.callAsyncParams("debrid.providers.remove", { id: id })
    }

    function toggleDebridProvider(id, enabled) {
        if (!hasBridge || !coreBridge.coreConnected) return
        reqDebridToggleId = coreBridge.callAsyncParams("debrid.providers.toggle", { id: id, enabled: enabled })
    }

    function moveDebridProvider(index, direction) {
        if (!hasBridge || !coreBridge.coreConnected) return
        if (index < 0 || index >= debridProviders.length) return
        var target = direction === "up" ? index - 1 : index + 1
        if (target < 0 || target >= debridProviders.length) return
        var ids = []
        for (var i = 0; i < debridProviders.length; i++) {
            ids.push(debridProviders[i].id)
        }
        var tmp = ids[index]
        ids[index] = ids[target]
        ids[target] = tmp
        reqDebridReorderId = coreBridge.callAsyncParams("debrid.providers.reorder", { ids: ids })
    }

    function testableInfoHash() {
        var list = hasCtrl && audioController.resolvedCandidates ? audioController.resolvedCandidates : []
        if (!list) return ""
        for (var i = 0; i < list.length; i++) {
            var candidate = list[i]
            if (candidate && candidate.tier === 4 && candidate.info_hash && String(candidate.info_hash).length > 0) {
                return String(candidate.info_hash)
            }
        }
        return ""
    }

    function debridTestLabel() {
        return testableInfoHash().length > 0 ? qsTr("Test + cache") : qsTr("Test account")
    }

    function testDebridProvider(id) {
        if (!hasBridge || !coreBridge.coreConnected) return
        var params = { provider_id: id }
        var hash = testableInfoHash()
        if (hash.length > 0) params.info_hash = hash
        debridTestRunning = true
        reqDebridTestId = coreBridge.callAsyncParams("debrid.test", params)
    }

    function applyDebridTestResult(data) {
        if (!data) return
        var providerId = data.provider_id ? String(data.provider_id) : ""
        if (providerId.length === 0) return
        var updated = {}
        for (var key in debridTestResults) {
            updated[key] = debridTestResults[key]
        }
        updated[providerId] = data
        debridTestResults = updated
    }

    function debridTestSummary(providerId) {
        var result = debridTestResults ? debridTestResults[providerId] : null
        if (!result) return ""
        if (result.success) {
            var parts = [qsTr("Account OK")]
            if (result.plan) parts.push(String(result.plan))
            if (result.latency_ms !== undefined && result.latency_ms !== null) parts.push(qsTr("%1 ms").arg(Number(result.latency_ms)))
            var text = parts.join(" • ")
            if (result.instant_cache && result.instant_cache.checked) {
                text += qsTr(" • Instant cache: %1").arg(result.instant_cache.cached ? qsTr("cached") : qsTr("not cached"))
            }
            return text
        }
        switch (result.error_code) {
        case "provider_auth":
            return qsTr("Account test failed: the provider rejected this token. Replace it and try again.")
        case "provider_rate_limited":
            return qsTr("Account test failed: the provider is rate-limiting requests. Try again later.")
        case "provider_unavailable":
            return qsTr("Account test failed: the provider is unreachable right now. Try again later.")
        case "provider_no_cache":
            return qsTr("Instant cache check failed: %1").arg(result.message ? result.message : qsTr("not available in the provider cache"))
        default:
            return result.message ? qsTr("Account test failed: %1").arg(result.message) : qsTr("Account test failed.")
        }
    }

    Component.onCompleted: {
        loadAll()
        loadDebrid()
        refreshDebridSource()
    }

    onVisibleChanged: {
        // Refresh on every visit so groups joined in the Groups screen appear
        // without restarting the app or reopening the dialog twice.
        if (visible && addonsView.sourceGroupDiscoveryAvailable)
            addonsView.refreshSourceGroupOptions()
    }

    Connections {
        target: addonsView.hasBridge ? coreBridge : null

        function onDaemonStatusChanged() {
            // A reconnect can mean new/removed groups; force the projection to
            // refetch after the status refresh below.
            addonsView.sourceGroupOptionsLoaded = false
            addonsView.refreshDebridSource()
        }

        function onCoreEvent(eventType, payloadJson) {
            if (eventType === "debrid.providers.updated" || eventType === "debrid.source.updated") {
                addonsView.refreshDebridSource()
                if (addonsView.sourceGroupDiscoveryAvailable)
                    addonsView.refreshSourceGroupOptions()
            } else if (eventType === "youtube.capability.updated") {
                addonsView.refreshYouTube()
            }
        }

        function onCallCompleted(requestId, method, ok, data, error) {
            if (requestId === addonsView.reqArchiveStatusId) {
                addonsView.reqArchiveStatusId = ""
                if (ok && data) {
                    addonsView.archiveEnabled = !!(data.config && data.config.enabled)
                    if (data.config) addonsView.archiveConfig = data.config
                    addonsView.archiveStatusMessage = data.supported ? "" : (data.message || qsTr("Internet Archive is unavailable on this peerpolisd."))
                } else {
                    addonsView.archiveStatusMessage = error
                }
                return
            }
            if (requestId === addonsView.reqArchiveConfigId) {
                addonsView.reqArchiveConfigId = ""
                if (ok && data && data.config) {
                    addonsView.archiveConfig = data.config
                    addonsView.archiveEnabled = !!data.config.enabled
                }
                return
            }
            if (requestId === addonsView.reqArchiveSetId) {
                addonsView.reqArchiveSetId = ""
                if (ok && data && data.config) {
                    addonsView.archiveConfig = data.config
                    addonsView.archiveEnabled = !!data.config.enabled
                    addonsView.archiveStatusMessage = data.config.enabled ? qsTr("Internet Archive enabled.") : qsTr("Internet Archive disabled.")
                } else {
                    addonsView.archiveStatusMessage = error
                }
                return
            }
            if (requestId === addonsView.reqYouTubePlaylistCapabilityId && method === "youtube.playlist.capability") {
                addonsView.reqYouTubePlaylistCapabilityId = ""
                if (ok && data) {
                    addonsView.youtubePlaylistImportSupported = !!data.supported
                    addonsView.youtubePlaylistImportMessage = data.message
                        ? String(data.message)
                        : (data.supported ? "" : qsTr("Update PeerPolis Core to import YouTube Music playlists."))
                } else {
                    addonsView.youtubePlaylistImportSupported = false
                    addonsView.youtubePlaylistImportMessage = error && String(error).length > 0
                        ? String(error) : qsTr("Update PeerPolis Core to import YouTube Music playlists.")
                }
                return
            }
            if (requestId === addonsView.reqYouTubePlaylistListId && method === "library.playlists.list") {
                addonsView.reqYouTubePlaylistListId = ""
                if (ok && data) {
                    addonsView.youtubePlaylistImportPlaylists = data.playlists ? data.playlists : []
                    addonsView.youtubePlaylistImportDialog.playlists = addonsView.youtubePlaylistImportPlaylists
                }
                return
            }
            if (requestId === addonsView.reqYouTubePlaylistResolveId && method === "youtube.playlist.resolve") {
                addonsView.reqYouTubePlaylistResolveId = ""
                if (ok) {
                    addonsView.youtubePlaylistImportDialog.applyYouTubePreview(data)
                } else {
                    addonsView.youtubePlaylistImportDialog.applyError(error, coreBridge.lastErrorCode)
                    addonsView.youtubeStatusMessage = addonsView.youtubePlaylistImportDialog.errorText
                }
                return
            }
            if (requestId === addonsView.reqYouTubePlaylistImportId && method === "youtube.playlist.import") {
                addonsView.reqYouTubePlaylistImportId = ""
                addonsView.youtubePlaylistImportCommitting = false
                if (ok) {
                    addonsView.youtubePlaylistImportDialog.applyResult(data)
                    addonsView.youtubeStatusMessage = data && data.playlist_id
                        ? qsTr("Imported the YouTube Music playlist into your library.")
                        : qsTr("The YouTube Music playlist import changed nothing.")
                } else {
                    addonsView.youtubePlaylistImportDialog.applyError(error, coreBridge.lastErrorCode)
                    addonsView.youtubeStatusMessage = addonsView.youtubePlaylistImportDialog.errorText
                }
                return
            }
            if (requestId === addonsView.reqYouTubeProbeId) {
                addonsView.reqYouTubeProbeId = ""
                if (ok && data) {
                    var cap = data.capability ? data.capability : data
                    addonsView.youtubeBinaryState = String(cap.state || cap.binary_state || "")
                    addonsView.youtubeBinaryVersion = String(cap.yt_dlp_version || cap.binary_version || "")
                    addonsView.youtubeBinarySource = String(cap.yt_dlp_source || cap.binary_source || "")
                    addonsView.youtubeStatusMessage = cap.message ? String(cap.message) : ""
                    if (cap.enabled !== undefined && addonsView.reqYouTubeConfigId.length === 0 && Object.keys(addonsView.youtubeConfig || {}).length === 0) {
                        addonsView.youtubeEnabled = !!cap.enabled
                    }
                } else {
                    addonsView.youtubeStatusMessage = error
                }
                return
            }
            if (requestId === addonsView.reqYouTubeConfigId) {
                addonsView.reqYouTubeConfigId = ""
                if (ok && data) {
                    var ytCfg = data.config ? data.config : data
                    addonsView.youtubeConfig = ytCfg
                    addonsView.youtubeEnabled = !!ytCfg.enabled
                    if (ytCfg.preferred_format !== undefined) {
                        addonsView.youtubePreferredFormat = String(ytCfg.preferred_format || "").toLowerCase() === "m4a" ? "m4a" : "opus"
                    }
                }
                return
            }
            if (requestId === addonsView.reqYouTubeSetId) {
                var setMode = addonsView.reqYouTubeSetMode
                addonsView.reqYouTubeSetId = ""
                addonsView.reqYouTubeSetMode = ""
                if (ok && data) {
                    var setCfg = data.config ? data.config : data
                    addonsView.youtubeConfig = setCfg
                    addonsView.youtubeEnabled = !!setCfg.enabled
                    if (setCfg.preferred_format !== undefined) {
                        addonsView.youtubePreferredFormat = String(setCfg.preferred_format || "").toLowerCase() === "m4a" ? "m4a" : "opus"
                    }
                    if (setMode === "format") {
                        addonsView.youtubeStatusMessage = addonsView.youtubePreferredFormat === "m4a"
                            ? qsTr("YouTube Music preferred audio format set to M4A.")
                            : qsTr("YouTube Music preferred audio format set to Opus.")
                    } else {
                        addonsView.youtubeStatusMessage = setCfg.enabled ? qsTr("YouTube Music enabled.") : qsTr("YouTube Music disabled.")
                    }
                } else {
                    addonsView.youtubeStatusMessage = error
                }
                return
            }
            if (requestId === addonsView.reqYouTubeInstallId) {
                addonsView.reqYouTubeInstallId = ""
                addonsView.youtubeInstalling = false
                if (ok && data) {
                    var instCap = data.capability ? data.capability : data
                    addonsView.youtubeBinaryState = String(instCap.state || instCap.binary_state || "")
                    addonsView.youtubeBinaryVersion = String(instCap.yt_dlp_version || instCap.binary_version || "")
                    addonsView.youtubeBinarySource = String(instCap.yt_dlp_source || instCap.binary_source || "")
                    addonsView.youtubeStatusMessage = data.message ? String(data.message) : qsTr("yt-dlp ready.")
                } else {
                    addonsView.youtubeStatusMessage = error
                }
                return
            }
            if (requestId === addonsView.reqListId && method === "addons.list") {
                if (ok) addonsView.applySnapshot(data)
                return
            }
            if (requestId === addonsView.reqInstallId && method === "addons.http.install") {
                if (ok) {
                    addonsView.httpManifestUrlInput = ""
                    if (data && data.snapshot) addonsView.applySnapshot(data.snapshot)
                    addonsView.statusMessage = qsTr("Installed HTTP addon: %1").arg(data && data.addon ? data.addon.name : "")
                    addonsView.statusIsError = false
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqTorznabAddId && method === "addons.torznab.add") {
                if (ok) {
                    addonsView.clearTorznabForm()
                    if (data && data.snapshot) addonsView.applySnapshot(data.snapshot)
                    addonsView.statusMessage = qsTr("Saved Torznab indexer.")
                    addonsView.statusIsError = false
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqScanId && method === "addons.plugins.scan") {
                if (ok) {
                    addonsView.scanWarnings = data && data.warnings ? data.warnings : []
                    if (data && data.snapshot) addonsView.applySnapshot(data.snapshot)
                    var cnt = data && data.plugins ? data.plugins.length : 0
                    addonsView.statusMessage = qsTr("Plugin scan complete (%1 discovered).").arg(cnt)
                    addonsView.statusIsError = false
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqReorderId && method === "addons.reorder") {
                if (ok) {
                    addonsView.applySnapshot(data)
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqTestId && method === "addons.test") {
                addonsView.testRunning = false
                if (ok) {
                    addonsView.testResults = data && data.results ? data.results : []
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceStatusId && method === "debrid.source.status") {
                addonsView.reqSourceStatusId = ""
                if (ok && data) addonsView.applyDebridSourceStatus(data)
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceGroupOptionsId && method === "debrid.source.discovery.groups") {
                addonsView.reqSourceGroupOptionsId = ""
                if (ok && data && data.supported !== false) {
                    addonsView.applySourceGroupOptions(data)
                    if (groupDiscoveryDialogHandle.opened)
                        groupDiscoveryDialogHandle.applyRefreshedOptions(data)
                    if (addonsView.pendingGroupDialogOpen) addonsView.openGroupDiscoveryDialog()
                } else if (ok && data) {
                    addonsView.pendingGroupDialogOpen = false
                    addonsView.sourceGroupOptionsLoaded = false
                    addonsView.sourceMessage = data.message
                        ? String(data.message)
                        : qsTr("Group-scoped discovery is unavailable on this peerpolisd.")
                } else {
                    addonsView.pendingGroupDialogOpen = false
                    if (groupDiscoveryDialogHandle.opened)
                        groupDiscoveryDialogHandle.applyRefreshError(error)
                    addonsView.sourceMessage = error || qsTr("Could not load your groups from peerpolisd. Try again.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceDiscoveryId && method === "debrid.source.discovery.set") {
                addonsView.reqSourceDiscoveryId = ""
                var saveSource = addonsView.sourceDiscoverySaveSource
                addonsView.sourceDiscoverySaveSource = ""
                if (ok && data) {
                    if (data.status) addonsView.applyDebridSourceStatus(data.status)
                    if (data.warnings) addonsView.sourceDiscoveryWarnings = data.warnings
                    if (data.options) {
                        addonsView.applySourceGroupOptions(data.options)
                    } else if (saveSource === "groups") {
                        addonsView.sourceGroupOptionsLoaded = false
                    }
                    if (saveSource === "groups") {
                        groupDiscoveryDialogHandle.applySaveSuccess()
                        addonsView.sourceMessage = data.options
                            ? qsTr("Group discovery preferences saved.")
                            : qsTr("Group discovery preferences saved. Reopen the selector to refresh its runtime state.")
                    } else {
                        addonsView.sourceMessage = qsTr("Discovery preferences saved.")
                    }
                } else {
                    if (saveSource === "groups") {
                        groupDiscoveryDialogHandle.applySaveError(error)
                        addonsView.sourceMessage = error || qsTr("Could not save discovery preferences.")
                    } else {
                        addonsView.sourceDiscoverGlobal = addonsView.sourceDiscoverGlobalPrev
                        addonsView.sourceAdvertiseGlobal = addonsView.sourceAdvertiseGlobalPrev
                        addonsView.sourceMessage = error || qsTr("Could not save the discovery switch.")
                    }
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceGrantCreateId && method === "debrid.source.grant.create") {
                addonsView.reqSourceGrantCreateId = ""
                if (ok && data) {
                    addonsView.sourceGrantText = data.grant ? String(data.grant) : ""
                    addonsView.sourceGrantExpiresAt = data.expires_at_ms ? Number(data.expires_at_ms) : 0
                    addonsView.sourceMessage = qsTr("Grant created. Share it only with people you trust as source peers.")
                } else {
                    addonsView.sourceMessage = error || qsTr("Could not create the grant.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceGrantImportId && method === "debrid.source.grant.import") {
                addonsView.reqSourceGrantImportId = ""
                if (ok && data) {
                    if (data.status) addonsView.applyDebridSourceStatus(data.status)
                    addonsView.sourceGrantImportText = ""
                    addonsView.sourceMessage = qsTr("Source-peer grant verified and added to the discovered list.")
                } else {
                    addonsView.sourceMessage = error || qsTr("The source-peer grant is invalid or expired.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceConfigSetId && method === "debrid.source.config.set") {
                addonsView.reqSourceConfigSetId = ""
                if (ok && data) {
                    if (data.status) addonsView.applyDebridSourceStatus(data.status)
                    addonsView.sourceConfigRestartRequired = data.restart_required === true
                    addonsView.sourceConfigWarnings = data.warnings ? data.warnings : []
                    addonsView.sourceMessage = data.restart_required === true
                        ? qsTr("Source configuration saved. Restart peerpolisd to apply it.")
                        : qsTr("Source configuration saved.")
                } else {
                    addonsView.sourceMessage = error || qsTr("Could not save the source configuration.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceMetainfoId && method === "debrid.source.metainfo_dir.set") {
                addonsView.reqSourceMetainfoId = ""
                if (ok && data) {
                    addonsView.applyDebridSourceStatus(data)
                    addonsView.sourceMessage = addonsView.sourceMetainfoDir.length > 0
                        ? qsTr("Torrent metadata folder saved. Fills without metadata will try it before asking the provider.")
                        : qsTr("Torrent metadata folder cleared.")
                } else {
                    addonsView.sourceMessage = error || qsTr("Could not save the metadata folder.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceIndexerLookupId && method === "debrid.source.indexer_lookup.set") {
                addonsView.reqSourceIndexerLookupId = ""
                if (ok && data) {
                    addonsView.applyDebridSourceStatus(data)
                    addonsView.sourceMessage = addonsView.sourceIndexerLookup
                        ? qsTr("Indexer metadata lookup enabled for source requests and fills.")
                        : qsTr("Indexer metadata lookup disabled; only local metadata sources are used.")
                } else {
                    addonsView.applyDebridSourceStatus(addonsView.sourceStatus)
                    addonsView.sourceMessage = error || qsTr("Could not save the indexer lookup preference.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceConsentId && method === "debrid.source.consent.set") {
                addonsView.reqSourceConsentId = ""
                if (ok && data) {
                    addonsView.applyDebridSourceStatus(data)
                    addonsView.sourceMessage = data.owner_client_enabled
                        ? qsTr("This client will now fulfil source fills for the local daemon.")
                        : qsTr("Source-fill contribution stopped.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceServeId && method === "debrid.source.serve.set") {
                addonsView.reqSourceServeId = ""
                if (ok && data) addonsView.applyDebridSourceStatus(data)
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourcePeerSaveId && method === "debrid.source.peers.save") {
                addonsView.reqSourcePeerSaveId = ""
                if (ok) {
                    addonsView.sourcePeers = data && data.peers ? data.peers : []
                    addonsView.sourcePeerLabel = ""
                    addonsView.sourcePeerIdInput = ""
                    addonsView.sourcePeerMultiaddrInput = ""
                    addonsView.sourceMessage = qsTr("Source peer saved.")
                } else {
                    addonsView.sourceMessage = error ? error : qsTr("Could not save the source peer.")
                }
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourcePeerRemoveId && method === "debrid.source.peers.remove") {
                addonsView.reqSourcePeerRemoveId = ""
                if (ok && data) addonsView.sourcePeers = data && data.peers ? data.peers : []
                return
            }
            if (requestId.length > 0 && requestId === addonsView.reqSourceActivityClearId && method === "debrid.source.activity.clear") {
                addonsView.reqSourceActivityClearId = ""
                if (ok) addonsView.sourceActivity = []
                return
            }
            if (requestId === addonsView.reqDebridListId && method === "debrid.providers.list") {
                if (ok) {
                    addonsView.applyDebridSnapshot(data)
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqDebridSaveId && method === "debrid.providers.save") {
                if (ok) {
                    addonsView.clearDebridForm()
                    addonsView.loadDebrid()
                    addonsView.statusMessage = qsTr("Saved Debrid provider.")
                    addonsView.statusIsError = false
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqDebridRemoveId && method === "debrid.providers.remove") {
                if (ok) {
                    addonsView.loadDebrid()
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqDebridToggleId && method === "debrid.providers.toggle") {
                if (ok) {
                    addonsView.loadDebrid()
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqDebridReorderId && method === "debrid.providers.reorder") {
                if (ok) {
                    addonsView.applyDebridSnapshot(data)
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqDebridTestId && method === "debrid.test") {
                addonsView.debridTestRunning = false
                if (ok) {
                    addonsView.applyDebridTestResult(data)
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
                return
            }
            if (requestId === addonsView.reqMutateId) {
                if (ok) {
                    if (data && data.snapshot) addonsView.applySnapshot(data.snapshot)
                } else {
                    addonsView.statusMessage = error
                    addonsView.statusIsError = true
                }
            }
        }
    }

    ColumnLayout {
        width: addonsView.availableWidth
        spacing: Theme.spaceLg

        // Header
        ColumnLayout {
            Layout.fillWidth: true
            Layout.margins: Theme.spaceLg
            Layout.bottomMargin: 0
            spacing: Theme.spaceXs

            Label {
                text: qsTr("Addons & Search Plugins")
                color: Theme.textPrimary
                font.pixelSize: Theme.fontXl
                font.bold: true
            }

            Label {
                Layout.fillWidth: true
                text: qsTr("Configure neutral Tier 4 stream providers (Stremio HTTP JSON addons, Torznab Jackett/Prowlarr indexers, and local subprocess plugins). Zero third-party trackers ship preinstalled; all external streams seed reciprocally via peerpolisd.")
                color: Theme.textSecondary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }
        }

        // Internet Archive (Core M20/M20.1) card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: archiveCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: archiveCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Internet Archive")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Search archive.org and download audio through peerpolisd. Torrent is the default when the item exposes a valid archive torrent; HTTP per-file/ZIP is the fallback. Downloads land in the daemon library; matched bytes can seed the archive swarm.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: addonsView.archiveStatusMessage.length > 0
                    text: addonsView.archiveStatusMessage
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                RowLayout {
                    Switch {
                        objectName: "addonsArchiveEnabledSwitch"
                        text: qsTr("Enabled")
                        checked: addonsView.archiveEnabled
                        enabled: addonsView.archiveSupported
                        onClicked: addonsView.setArchiveEnabled(checked)
                    }
                    Button {
                        objectName: "addonsOpenArchiveButton"
                        text: qsTr("Open Internet Archive")
                        enabled: addonsView.archiveSupported && addonsView.archiveEnabled
                        onClicked: archiveDialog.openDialog()
                    }
                    Label {
                        visible: !addonsView.hasBridge || !addonsView.archiveSupported
                        text: !addonsView.hasBridge ? qsTr("Connect to peerpolisd to use Internet Archive.")
                            : qsTr("Requires peerpolisd 0.24.0 or newer (Core M20/M20.1).")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        Layout.fillWidth: true
                    }
                }
            }
        }

        // YouTube Music (Core M20.3) card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: ytCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: ytCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("YouTube Music")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Audio fallback via peerpolisd when earlier sources in your Source Priority Order yield no usable candidate or only low-seeder torrents. Cached streams, downloads, and offline pins work like every other source.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
                Label {
                    id: addonsYouTubeStatusBadge
                    objectName: "addonsYouTubeStatusBadge"
                    property bool hintStateBearing: true
                    readonly property string stateName: addonsView.youtubeBinarySummary()
                    readonly property string stateHint: qsTr("Daemon yt-dlp binary capability and status")
                    Layout.fillWidth: true
                    text: addonsView.youtubeBinarySummary()
                    color: (addonsView.youtubeBinaryState === "ready" || addonsView.youtubeBinaryState === "BINARY_READY")
                        ? Theme.accent : Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    HoverToolTip { text: addonsYouTubeStatusBadge.stateHint }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: addonsYouTubeStatusBadge.stateName
                    Accessible.description: addonsYouTubeStatusBadge.stateHint
                }
                RowLayout {
                    Switch {
                        objectName: "addonsYouTubeEnabledSwitch"
                        text: qsTr("Enabled")
                        checked: addonsView.youtubeEnabled
                        enabled: addonsView.youtubeSupported
                        onClicked: addonsView.setYouTubeEnabled(checked)
                    }
                    Button {
                        objectName: "addonsYouTubeInstallButton"
                        text: (addonsView.youtubeBinaryState === "missing" || addonsView.youtubeBinaryState === "BINARY_MISSING")
                            ? qsTr("Install yt-dlp")
                            : qsTr("Check / Upgrade yt-dlp")
                        enabled: addonsView.hasBridge && addonsView.youtubeSupported && !addonsView.youtubeInstalling
                        onClicked: addonsView.installYouTubeBinary()
                    }
                    Label {
                        visible: !addonsView.hasBridge || !addonsView.youtubeSupported
                        text: !addonsView.hasBridge ? qsTr("Connect to peerpolisd to use YouTube Music.")
                            : qsTr("Requires peerpolisd 0.35.0 or newer (Core M20.3).")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        Layout.fillWidth: true
                    }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Button {
                        objectName: "addonsYouTubePlaylistImportButton"
                        visible: addonsView.youtubePlaylistImportSupported
                        text: qsTr("Import YouTube Music Playlist…")
                        enabled: addonsView.hasBridge && addonsView.youtubeSupported && !addonsView.youtubePlaylistImportCommitting
                        Accessible.name: qsTr("Import a public YouTube Music playlist")
                        Accessible.description: qsTr("Paste a public playlist link, preview its matched tracks, then create or append a library playlist")
                        HoverToolTip { text: qsTr("Uses PeerPolis Core resolution and local matching; nothing is downloaded or pinned") }
                        onClicked: addonsView.openYouTubePlaylistImport()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: parent.enabled ? Theme.accent : Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: parent.enabled ? Theme.accent : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                    }

                    Label {
                        id: addonsYouTubePlaylistImportNoticeLabel
                        objectName: "addonsYouTubePlaylistImportNotice"
                        property bool hintStateBearing: true
                        readonly property string stateName: qsTr("YouTube Music playlist import availability")
                        readonly property string stateHint: addonsView.youtubePlaylistImportMessage.length > 0
                            ? addonsView.youtubePlaylistImportMessage : qsTr("Update PeerPolis Core to import YouTube Music playlists.")
                        Layout.fillWidth: true
                        visible: !addonsView.youtubePlaylistImportSupported
                        text: stateHint
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                        Accessible.name: stateName
                        Accessible.description: stateHint
                        HoverToolTip { text: addonsYouTubePlaylistImportNoticeLabel.stateHint }
                    }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    Label {
                        id: addonsYouTubeFormatLbl
                        text: qsTr("Preferred Audio Format:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: addonsYouTubeFormatCombo
                        objectName: "addonsYouTubeFormatCombo"
                        Accessible.labelledBy: addonsYouTubeFormatLbl
                        Accessible.name: qsTr("YouTube Music preferred audio format")
                        enabled: addonsView.hasBridge && addonsView.youtubeSupported
                        model: [
                            { key: "opus", label: qsTr("Opus (Default)") },
                            { key: "m4a", label: qsTr("M4A (AAC)") }
                        ]
                        textRole: "label"
                        currentIndex: addonsView.youtubePreferredFormat === "m4a" ? 1 : 0
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                addonsView.setYouTubePreferredFormat(model[idx].key)
                            }
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Always selects highest available bitrate and sample rate.")
                        color: Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }
            }
        }

        // Status Feedback Banner
        Rectangle {
            visible: addonsView.statusMessage.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: statusMsgLbl.implicitHeight + Theme.spaceMd * 2
            radius: Theme.radiusMd
            color: addonsView.statusIsError
                ? Theme.tintColor(Theme.statusError, 0.18)
                : Theme.tintColor(Theme.accent, 0.16)
            border.color: addonsView.statusIsError ? Theme.statusError : Theme.accent
            border.width: 1

            Label {
                id: statusMsgLbl
                anchors.fill: parent
                anchors.margins: Theme.spaceMd
                text: addonsView.statusMessage
                color: Theme.textPrimary
                font.pixelSize: Theme.fontSm
                wrapMode: Text.Wrap
            }
        }

        // Unified Provider Priority Order Card
        Rectangle {
            visible: addonsView.providers.length > 0
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: prioCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: prioCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Tier 4 Provider Priority Order")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Enabled external providers are queried concurrently and ranked using this tie-break priority order.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Repeater {
                    model: addonsView.providers

                    delegate: Rectangle {
                        id: prioRow
                        required property int index
                        required property var modelData

                        Layout.fillWidth: true
                        implicitHeight: 44
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: Theme.spaceSm
                            anchors.rightMargin: Theme.spaceSm
                            spacing: Theme.spaceSm

                            Label {
                                Layout.preferredWidth: 22
                                text: "#" + (prioRow.index + 1)
                                color: Theme.textMuted
                                font.pixelSize: Theme.fontXs
                                font.bold: true
                            }

                            Rectangle {
                                implicitHeight: 20
                                implicitWidth: kindLbl.implicitWidth + 12
                                radius: Theme.radiusPill
                                color: Theme.tintColor(Theme.tierExternal, 0.20)
                                border.color: Theme.tierExternal

                                Label {
                                    id: kindLbl
                                    anchors.centerIn: parent
                                    text: addonsView.kindLabel(prioRow.modelData.kind)
                                    color: Theme.textPrimary
                                    font.pixelSize: 9
                                    font.bold: true
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                text: prioRow.modelData.name + (prioRow.modelData.enabled ? "" : qsTr(" (Disabled)"))
                                color: prioRow.modelData.enabled ? Theme.textPrimary : Theme.textMuted
                                font.pixelSize: Theme.fontSm
                                font.bold: prioRow.modelData.enabled
                                elide: Text.ElideRight
                            }

                            ToolButton {
                                objectName: "addonsProviderMoveUp"
                                implicitWidth: 26
                                implicitHeight: 26
                                text: "↑"
                                Accessible.name: qsTr("Move this provider up")
                                enabled: prioRow.index > 0
                                onClicked: addonsView.moveProvider(prioRow.modelData.kind, prioRow.modelData.id, "up")
                                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Move this provider up") }
                            }

                            ToolButton {
                                objectName: "addonsProviderMoveDown"
                                implicitWidth: 26
                                implicitHeight: 26
                                text: "↓"
                                Accessible.name: qsTr("Move this provider down")
                                enabled: prioRow.index + 1 < addonsView.providers.length
                                onClicked: addonsView.moveProvider(prioRow.modelData.kind, prioRow.modelData.id, "down")
                                contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                HoverToolTip { text: qsTr("Move this provider down") }
                            }
                        }
                    }
                }
            }
        }

        // 1. Stremio-Style HTTP JSON Addons Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: httpCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: httpCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Stremio-Style HTTP JSON Addons")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    TextField {
                        objectName: "httpAddonManifestField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("HTTP addon manifest URL")
                        text: addonsView.httpManifestUrlInput
                        onTextEdited: addonsView.httpManifestUrlInput = text
                        onAccepted: addonsView.installHttpAddon()
                        placeholderText: qsTr("https://example.org/addon/manifest.json")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Button {
                        id: installHttpBtn
                        objectName: "addonsInstallHttpButton"
                        enabled: addonsView.httpManifestUrlInput.trim().length > 0
                        text: qsTr("Install Addon")
                        Accessible.description: qsTr("Validates the manifest at this URL and registers the provider for Tier 4 queries; peerpolisd fetches the URL")
                        onClicked: addonsView.installHttpAddon()
                        background: Rectangle { radius: Theme.radiusPill; color: installHttpBtn.enabled ? (installHttpBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface }
                        contentItem: Label { text: installHttpBtn.text; color: installHttpBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        HoverToolTip { text: qsTr("Fetch this manifest URL and add the provider to Tier 4 searches") }
                    }
                }

                Repeater {
                    model: addonsView.httpAddons

                    delegate: Rectangle {
                        id: httpCard
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: httpItemRow.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        RowLayout {
                            id: httpItemRow
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceSm

                            CheckBox {
                                objectName: "httpAddonEnabledCheckbox"
                                Accessible.name: qsTr("Enable this HTTP addon")
                                checked: !!httpCard.modelData.enabled
                                onToggled: {
                                    if (addonsView.hasBridge) {
                                        addonsView.reqMutateId = coreBridge.callAsyncParams("addons.http.toggle", {
                                            id: httpCard.modelData.id,
                                            enabled: checked
                                        })
                                    }
                                }
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 2

                                Label {
                                    Layout.fillWidth: true
                                    text: httpCard.modelData.name + (httpCard.modelData.version ? " v" + httpCard.modelData.version : "")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: httpCard.modelData.manifest_url
                                    color: Theme.textMuted
                                    font.pixelSize: 11
                                    elide: Text.ElideRight
                                }
                            }

                            Button {
                                objectName: "httpAddonRemoveButton"
                                text: qsTr("Remove")
                                Accessible.name: qsTr("Remove HTTP addon")
                                Accessible.description: qsTr("Removes this HTTP addon from peerpolisd and deletes its saved settings; it stops being queried")
                                onClicked: {
                                    if (addonsView.hasBridge) {
                                        addonsView.reqMutateId = coreBridge.callAsyncParams("addons.http.remove", { id: httpCard.modelData.id })
                                    }
                                }
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                HoverToolTip { text: qsTr("Remove this addon and its saved settings") }
                            }
                        }
                    }
                }

                Label {
                    visible: addonsView.httpAddons.length === 0
                    text: qsTr("No HTTP addons installed.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
            }
        }

        // 2. Torznab Indexers (Jackett / Prowlarr) Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: tzCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: tzCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Torznab Indexers (Jackett / Prowlarr)")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: addonsView.availableWidth > 720 ? 2 : 1
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceSm

                    TextField {
                        objectName: "torznabNameField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Indexer name")
                        text: addonsView.torznabNameInput
                        onTextEdited: addonsView.torznabNameInput = text
                        placeholderText: qsTr("Indexer Name (e.g. Local Jackett)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    TextField {
                        objectName: "torznabUrlField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Torznab base URL")
                        text: addonsView.torznabUrlInput
                        onTextEdited: addonsView.torznabUrlInput = text
                        placeholderText: qsTr("Torznab Base URL (e.g. http://127.0.0.1:9117/api/v2.0/indexers/all/results/torznab/api)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    TextField {
                        objectName: "torznabApiKeyField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Torznab API key")
                        text: addonsView.torznabApiKeyInput
                        onTextEdited: addonsView.torznabApiKeyInput = text
                        echoMode: TextInput.Password
                        placeholderText: qsTr("API Key")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    TextField {
                        objectName: "torznabCategoriesField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Torznab categories")
                        text: addonsView.torznabCategoriesInput
                        onTextEdited: addonsView.torznabCategoriesInput = text
                        placeholderText: qsTr("Categories (default: 3000,3040)")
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
                        objectName: "torznabCancelEditButton"
                        visible: addonsView.torznabEditId.length > 0
                        text: qsTr("Cancel Edit")
                        onClicked: addonsView.clearTorznabForm()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        id: addTzBtn
                        objectName: "torznabSaveButton"
                        enabled: addonsView.torznabNameInput.trim().length > 0 && addonsView.torznabUrlInput.trim().length > 0
                        text: addonsView.torznabEditId.length > 0 ? qsTr("Update Indexer") : qsTr("Add Indexer")
                        Accessible.description: qsTr("Saves the indexer name, URL, API key, and categories in peerpolisd; an edit replaces the existing entry")
                        onClicked: addonsView.saveTorznabIndexer()
                        background: Rectangle { radius: Theme.radiusPill; color: addTzBtn.enabled ? (addTzBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface }
                        contentItem: Label { text: addTzBtn.text; color: addTzBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        HoverToolTip { text: qsTr("Save this indexer and its categories for provider queries") }
                    }
                }

                Repeater {
                    model: addonsView.torznabIndexers

                    delegate: Rectangle {
                        id: tzCard
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: tzItemRow.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        RowLayout {
                            id: tzItemRow
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceSm

                            CheckBox {
                                objectName: "torznabEnabledCheckbox"
                                Accessible.name: qsTr("Enable this Torznab indexer")
                                checked: !!tzCard.modelData.enabled
                                onToggled: {
                                    if (addonsView.hasBridge) {
                                        addonsView.reqMutateId = coreBridge.callAsyncParams("addons.torznab.toggle", {
                                            id: tzCard.modelData.id,
                                            enabled: checked
                                        })
                                    }
                                }
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 2

                                Label {
                                    Layout.fillWidth: true
                                    text: tzCard.modelData.name + "  •  cat " + (tzCard.modelData.categories ? tzCard.modelData.categories : "3000,3040")
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: tzCard.modelData.base_url
                                    color: Theme.textMuted
                                    font.pixelSize: 11
                                    elide: Text.ElideRight
                                }
                            }

                            Button {
                                objectName: "torznabEditButton"
                                text: qsTr("Edit")
                                Accessible.name: qsTr("Edit this Torznab indexer")
                                onClicked: {
                                    addonsView.torznabEditId = tzCard.modelData.id
                                    addonsView.torznabNameInput = tzCard.modelData.name
                                    addonsView.torznabUrlInput = tzCard.modelData.base_url
                                    addonsView.torznabApiKeyInput = tzCard.modelData.api_key ? tzCard.modelData.api_key : ""
                                    addonsView.torznabCategoriesInput = tzCard.modelData.categories ? tzCard.modelData.categories : "3000,3040"
                                }
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            }

                            Button {
                                objectName: "torznabRemoveButton"
                                text: qsTr("Remove")
                                Accessible.name: qsTr("Remove Torznab indexer")
                                Accessible.description: qsTr("Removes this indexer and its saved API key from peerpolisd; searches stop using it immediately")
                                onClicked: {
                                    if (addonsView.hasBridge) {
                                        addonsView.reqMutateId = coreBridge.callAsyncParams("addons.torznab.remove", { id: tzCard.modelData.id })
                                    }
                                }
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                HoverToolTip { text: qsTr("Remove this indexer and its saved API key") }
                            }
                        }
                    }
                }

                Label {
                    visible: addonsView.torznabIndexers.length === 0
                    text: qsTr("No Torznab indexers configured.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
            }
        }

        // 3. Local Subprocess Search Plugins Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: plugCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: plugCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                RowLayout {
                    Layout.fillWidth: true

                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2

                        Label {
                            text: qsTr("Local Subprocess Search Plugins")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontLg
                            font.bold: true
                        }

                        Label {
                            Layout.fillWidth: true
                            text: addonsView.pluginsDir.length > 0
                                ? qsTr("Directory: %1").arg(addonsView.pluginsDir)
                                : qsTr("Directory: ~/.local/share/peerpolis-music/plugins/")
                            color: Theme.textMuted
                            font.pixelSize: Theme.fontXs
                            elide: Text.ElideMiddle
                        }
                    }

                    Button {
                        id: scanPluginsBtn
                        objectName: "scanPluginsButton"
                        text: qsTr("Scan Plugins")
                        Accessible.name: qsTr("Scan for local plugins")
                        onClicked: addonsView.scanLocalPlugins()
                        background: Rectangle { radius: Theme.radiusPill; color: scanPluginsBtn.hovered ? Theme.bgHover : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: scanPluginsBtn.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                    }
                }

                Repeater {
                    model: addonsView.scanWarnings
                    delegate: Label {
                        required property string modelData
                        Layout.fillWidth: true
                        text: "⚠ " + modelData
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                }

                Repeater {
                    model: addonsView.subprocessPlugins

                    delegate: Rectangle {
                        id: plugCard
                        required property var modelData
                        Layout.fillWidth: true
                        implicitHeight: plugRow.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        RowLayout {
                            id: plugRow
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: Theme.spaceSm

                            CheckBox {
                                objectName: "pluginEnabledCheckbox"
                                Accessible.name: qsTr("Enable this local plugin")
                                checked: !!plugCard.modelData.enabled
                                enabled: !!plugCard.modelData.available
                                onToggled: {
                                    if (addonsView.hasBridge) {
                                        addonsView.reqMutateId = coreBridge.callAsyncParams("addons.plugins.toggle", {
                                            id: plugCard.modelData.id,
                                            enabled: checked
                                        })
                                    }
                                }
                            }

                            ColumnLayout {
                                Layout.fillWidth: true
                                spacing: 2

                                Label {
                                    Layout.fillWidth: true
                                    text: plugCard.modelData.name + (plugCard.modelData.version ? " v" + plugCard.modelData.version : "")
                                    color: plugCard.modelData.available ? Theme.textPrimary : Theme.textMuted
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                    elide: Text.ElideRight
                                }

                                Label {
                                    Layout.fillWidth: true
                                    text: plugCard.modelData.id + " • " + plugCard.modelData.executable + (plugCard.modelData.available ? "" : qsTr(" (Missing on disk)"))
                                    color: Theme.textMuted
                                    font.pixelSize: 11
                                    elide: Text.ElideRight
                                }
                            }
                        }
                    }
                }

                Label {
                    visible: addonsView.subprocessPlugins.length === 0
                    text: qsTr("No local plugins discovered. Place a plugin.json manifest and executable inside a subdirectory of the plugins folder, then click 'Scan Plugins'.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // 3b. Debrid Providers Card (UI Milestone 11)
        Rectangle {
            objectName: "debridProvidersCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: debridCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: debridCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Debrid Providers")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Optional Debrid accounts for Tier 4 instant-cache handoff. Providers are only asked about torrents; nothing is added to a provider account without an explicit play action during playback.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                CapabilityNotice {
                    objectName: "debridCapabilityNotice"
                    probed: addonsView.debridProbed
                    supported: addonsView.debridSupported
                    message: addonsView.debridCapabilityMessage
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: addonsView.availableWidth > 720 ? 2 : 1
                    columnSpacing: Theme.spaceMd
                    rowSpacing: Theme.spaceSm

                    Label {
                        text: qsTr("Provider Kind:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    ComboBox {
                        id: debridKindCombo
                        objectName: "debridKindCombo"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Provider kind")
                        model: [
                            { key: "realdebrid", label: qsTr("Real-Debrid") },
                            { key: "torbox", label: qsTr("TorBox") },
                            { key: "alldebrid", label: qsTr("AllDebrid") },
                            { key: "generic", label: qsTr("Generic compatible") }
                        ]
                        textRole: "label"
                        currentIndex: Math.max(0, ["realdebrid", "torbox", "alldebrid", "generic"].indexOf(addonsView.debridFormKind))
                        onActivated: function(idx) {
                            if (idx >= 0 && idx < model.length) {
                                addonsView.debridFormKind = model[idx].key
                            }
                        }
                    }

                    Label {
                        text: qsTr("Display Name (optional):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "debridNameField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Display name")
                        text: addonsView.debridFormName
                        onTextEdited: addonsView.debridFormName = text
                        placeholderText: qsTr("e.g. Real-Debrid main account")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Label {
                        text: qsTr("Token (write-only):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "debridTokenField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Provider API token")
                        text: addonsView.debridFormToken
                        onTextEdited: addonsView.debridFormToken = text
                        echoMode: TextInput.Password
                        selectByMouse: false
                        inputMethodHints: Qt.ImhHiddenText | Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText
                        placeholderText: addonsView.debridEditId.length > 0
                            ? qsTr("Leave empty to keep the saved token")
                            : qsTr("Provider API token")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Label {
                        visible: addonsView.debridFormKind === "generic"
                        text: qsTr("Base URL (https, required):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    TextField {
                        objectName: "debridBaseUrlField"
                        visible: addonsView.debridFormKind === "generic"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Provider base URL")
                        text: addonsView.debridFormBaseUrl
                        onTextEdited: addonsView.debridFormBaseUrl = text
                        placeholderText: qsTr("https://provider.example/api")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    Label {
                        text: qsTr("Enabled:")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }

                    Switch {
                        objectName: "debridFormEnabledSwitch"
                        checked: addonsView.debridFormEnabled
                        text: checked ? qsTr("Enabled") : qsTr("Disabled")
                        Accessible.name: qsTr("Enable this provider")
                        Accessible.description: qsTr("Disabled providers stay saved but are skipped for availability checks and streaming")
                        onToggled: addonsView.debridFormEnabled = checked
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                    }
                }

                Label {
                    objectName: "debridPrivacyNotice"
                    Layout.fillWidth: true
                    text: qsTr("Checking instant availability sends torrent info hashes to %1.").arg(addonsView.debridPrivacyHost())
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    BusyIndicator {
                        visible: addonsView.debridTestRunning
                        running: addonsView.debridTestRunning
                        implicitWidth: 18
                        implicitHeight: 18
                    }

                    Item { Layout.fillWidth: true }

                    Button {
                        objectName: "debridCancelEditButton"
                        visible: addonsView.debridEditId.length > 0
                        text: qsTr("Cancel Edit")
                        onClicked: addonsView.clearDebridForm()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                    }

                    Button {
                        id: debridSaveBtn
                        objectName: "debridSaveProviderButton"
                        text: addonsView.debridEditId.length > 0 ? qsTr("Update Provider") : qsTr("Save Provider")
                        Accessible.description: qsTr("Stores this provider and its token in peerpolisd; an empty token keeps the saved one")
                        onClicked: addonsView.saveDebridProvider()
                        background: Rectangle { radius: Theme.radiusPill; color: debridSaveBtn.hovered ? Theme.accentHover : Theme.accent }
                        contentItem: Label { text: debridSaveBtn.text; color: Theme.bgCanvas; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        HoverToolTip { text: qsTr("Store this provider and token for instant-cache checks") }
                    }
                }

                Repeater {
                    model: addonsView.debridProviders

                    delegate: Rectangle {
                        id: debridRow
                        required property int index
                        required property var modelData

                        objectName: "debridProviderRow_" + (debridRow.modelData && debridRow.modelData.id ? debridRow.modelData.id : debridRow.index)
                        Layout.fillWidth: true
                        implicitHeight: debridRowCol.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: Theme.borderSubtle

                        ColumnLayout {
                            id: debridRowCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 2

                            RowLayout {
                                Layout.fillWidth: true
                                spacing: Theme.spaceSm

                                Rectangle {
                                    implicitHeight: 20
                                    implicitWidth: debridKindBadgeLbl.implicitWidth + 12
                                    radius: Theme.radiusPill
                                    color: Theme.tintColor(Theme.tierExternal, 0.20)
                                    border.color: Theme.tierExternal

                                    Label {
                                        id: debridKindBadgeLbl
                                        anchors.centerIn: parent
                                        text: addonsView.debridKindLabel(debridRow.modelData.kind)
                                        color: Theme.textPrimary
                                        font.pixelSize: 9
                                        font.bold: true
                                    }
                                }

                                ColumnLayout {
                                    Layout.fillWidth: true
                                    spacing: 1

                                    Label {
                                        Layout.fillWidth: true
                                        text: debridRow.modelData.name
                                            ? debridRow.modelData.name
                                            : addonsView.debridKindLabel(debridRow.modelData.kind)
                                        color: debridRow.modelData.enabled ? Theme.textPrimary : Theme.textMuted
                                        font.pixelSize: Theme.fontSm
                                        font.bold: true
                                        elide: Text.ElideRight
                                    }

                                    Label {
                                        objectName: "debridTokenHint_" + (debridRow.modelData.id ? debridRow.modelData.id : "")
                                        Layout.fillWidth: true
                                        text: debridRow.modelData.token_set
                                            ? (qsTr("Saved ••••") + (debridRow.modelData.token_hint ? debridRow.modelData.token_hint : ""))
                                            : qsTr("No token saved")
                                        color: Theme.textMuted
                                        font.pixelSize: 10
                                    }
                                }

                                ToolButton {
                                    objectName: "debridProviderMoveUp_" + (debridRow.modelData.id ? debridRow.modelData.id : debridRow.index)
                                    implicitWidth: 26
                                    implicitHeight: 26
                                    enabled: debridRow.index > 0
                                    text: "↑"
                                    Accessible.name: qsTr("Move this provider up")
                                    onClicked: addonsView.moveDebridProvider(debridRow.index, "up")
                                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                    background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                    HoverToolTip { text: qsTr("Move this provider up") }
                                }

                                ToolButton {
                                    objectName: "debridProviderMoveDown_" + (debridRow.modelData.id ? debridRow.modelData.id : debridRow.index)
                                    implicitWidth: 26
                                    implicitHeight: 26
                                    enabled: debridRow.index + 1 < addonsView.debridProviders.length
                                    text: "↓"
                                    Accessible.name: qsTr("Move this provider down")
                                    onClicked: addonsView.moveDebridProvider(debridRow.index, "down")
                                    contentItem: Label { text: parent.text; color: parent.enabled ? Theme.textPrimary : Theme.textMuted; horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter }
                                    background: Rectangle { radius: 4; color: parent.hovered ? Theme.bgHover : "transparent" }
                                    HoverToolTip { text: qsTr("Move this provider down") }
                                }

                                Switch {
                                    objectName: "debridProviderEnabledSwitch"
                                    checked: !!debridRow.modelData.enabled
                                    Accessible.name: qsTr("Enable this provider")
                                    onToggled: addonsView.toggleDebridProvider(debridRow.modelData.id, checked)
                                }

                                Button {
                                    objectName: "debridTestButton"
                                    enabled: !addonsView.debridTestRunning
                                    text: addonsView.debridTestLabel()
                                    Accessible.name: qsTr("Test Debrid provider")
                                    onClicked: addonsView.testDebridProvider(debridRow.modelData.id)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                                    contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                    HoverToolTip { text: qsTr("Check the account and instant cache for this release") }
                                }

                                Button {
                                    objectName: "debridRemoveButton"
                                    text: qsTr("Remove")
                                    Accessible.name: qsTr("Remove Debrid provider")
                                    Accessible.description: qsTr("Removes this provider and its saved token from peerpolisd; playback falls back to other sources")
                                    onClicked: addonsView.removeDebridProvider(debridRow.modelData.id)
                                    background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.statusError }
                                    contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                                    HoverToolTip { text: qsTr("Remove this provider and its saved token") }
                                }
                            }

                            Label {
                                Layout.fillWidth: true
                                visible: addonsView.debridTestSummary(debridRow.modelData.id).length > 0
                                text: addonsView.debridTestSummary(debridRow.modelData.id)
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                wrapMode: Text.Wrap
                            }
                        }
                    }
                }

                Label {
                    visible: addonsView.debridProviders.length === 0
                    Layout.fillWidth: true
                    text: qsTr("No Debrid providers configured. Add one above to use instant-cache eligible Tier 4 streams.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Reciprocal seeding is always on")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Instant-cache only (no provider downloads)")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }
            }
        }

        // 4. Debrid Source Peer (owner contribution, UI Milestone 26)
        Rectangle {
            objectName: "debridSourceCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: sourceCardCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: sourceCardCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                RowLayout {
                    Layout.fillWidth: true
                    Label {
                        text: qsTr("Debrid Source Peer")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontLg
                        font.bold: true
                    }
                    Item { Layout.fillWidth: true }
                    Label {
                        id: debridSourceRoleChip
                        objectName: "debridSourceRoleChip"
                        property bool hintStateBearing: true
                        readonly property string stateHint: {
                            if (!addonsView.sourceSupported)
                                return qsTr("Source-peer contribution is unavailable on this peerpolisd; update the daemon")
                            if (!addonsView.sourceRoleEnabled)
                                return qsTr("The source-peer role is off in peerpolisd; enable it and restart the daemon")
                            if (!addonsView.sourceLocalDaemon)
                                return qsTr("Contribution needs a local peerpolisd because links cross loopback only")
                            if (!addonsView.sourceConsentOn)
                                return qsTr("Consent is off, so this client serves no source fills; turn it on below")
                            return qsTr("This client is serving source fills while open; consent below stops it")
                        }
                        readonly property string stateName: {
                            if (!addonsView.sourceSupported) return qsTr("Source contributions unsupported")
                            if (!addonsView.sourceRoleEnabled) return qsTr("Source-peer role disabled")
                            if (!addonsView.sourceLocalDaemon) return qsTr("Local daemon required")
                            if (!addonsView.sourceConsentOn) return qsTr("Not contributing source fills")
                            return qsTr("Contributing source fills")
                        }
                        text: addonsView.sourceRoleLabel()
                        color: addonsView.sourceConsentOn && addonsView.sourceRoleEnabled ? Theme.accent : Theme.textMuted
                        font.pixelSize: Theme.fontXs
                        font.bold: true
                        HoverToolTip {
                            text: debridSourceRoleChip.stateHint
                            tooltipEnabled: debridSourceRoleChip.visible
                        }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: debridSourceRoleChip.stateName
                        Accessible.description: debridSourceRoleChip.stateHint
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Fulfil hash-only requests from other peers with your own Debrid account. The API key and the minted link never leave this device; peerpolisd only receives the link over loopback and seeds the result on the public BitTorrent swarm.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                CapabilityNotice {
                    objectName: "debridSourceCapabilityNotice"
                    Layout.fillWidth: true
                    probed: addonsView.sourceProbed
                    supported: addonsView.sourceSupported
                    message: addonsView.sourceCapabilityMessage
                }

                ColumnLayout {
                    objectName: "debridSourceRoleOffNotice"
                    Layout.fillWidth: true
                    spacing: 2
                    visible: addonsView.sourceSupported && !addonsView.sourceRoleEnabled
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("The source-peer role is off in peerpolisd's configuration. Enable it in the daemon TOML and restart peerpolisd:")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    Label {
                        Layout.fillWidth: true
                        text: "[source]\nenabled = true\npolicy = \"allowlist\"   # safer than \"open\"\nallowlist = [\"<verified user id>\"]\ndaily_budget_bytes = 21474836480\ndaily_max_fills = 50"
                        color: Theme.textSecondary
                        font.pixelSize: 10
                        font.family: "monospace"
                        textFormat: Text.PlainText
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Label {
                            Layout.fillWidth: true
                            text: addonsView.sourceStatus && addonsView.sourceStatus.config_path
                                ? qsTr("Config file: %1").arg(String(addonsView.sourceStatus.config_path))
                                : qsTr("Config file path unavailable on this daemon.")
                            color: Theme.textMuted
                            font.pixelSize: 10
                            elide: Text.ElideMiddle
                            textFormat: Text.PlainText
                        }
                        Button {
                            objectName: "debridSourceConfigPathButton"
                            text: qsTr("Copy path")
                            enabled: !!(addonsView.sourceStatus && addonsView.sourceStatus.config_path)
                            Accessible.name: qsTr("Copy peerpolisd config path")
                            onClicked: addonsView.copySourceConfigPath()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Copy the peerpolisd config file path") }
                        }
                    }
                }

                Label {
                    objectName: "debridSourceRemoteNotice"
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported && !addonsView.sourceLocalDaemon
                    text: qsTr("Owner contribution requires a local peerpolisd: the minted provider link is only ever handed over loopback, never to a remote daemon.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Switch {
                    objectName: "debridSourceConsentSwitch"
                    enabled: addonsView.sourceSupported && addonsView.sourceRoleEnabled && addonsView.sourceLocalDaemon
                    checked: addonsView.sourceConsentOn
                    text: checked ? qsTr("Allow this client to fulfil source fills") : qsTr("Do not fulfil source fills")
                    Accessible.name: qsTr("Allow this client to fulfil source fills for this daemon")
                    onToggled: addonsView.setSourceConsent(checked)
                    contentItem: Label {
                        text: parent.text
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        leftPadding: parent.indicator.width + parent.spacing
                        verticalAlignment: Text.AlignVCenter
                    }
                    HoverToolTip { text: qsTr("Explicit consent is required before this client spends your provider quota") }
                }

                Label {
                    objectName: "debridSourceConsequenceText"
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported
                    text: qsTr("When this is on: your provider account spends real quota and may be rate-limited; your IP address and the requested info hash appear in the public BitTorrent swarm while seeding; this client must stay running; only the providers you opt in below are used, and peerpolisd's own policy, queue and daily budget still apply. Turning it off closes transfers this client started.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported && addonsView.sourceConfigEditable
                    spacing: Theme.spaceSm
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Policy and limits can be edited here (peerpolisd writes the TOML and requires a restart):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    Button {
                        objectName: "debridSourceConfigEditButton"
                        text: qsTr("Edit policy & limits…")
                        Accessible.name: qsTr("Edit the source policy and limits")
                        onClicked: addonsView.editSourceConfig()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        HoverToolTip { text: qsTr("Change peerpolisd's source policy and limits; a restart applies them") }
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 2
                    visible: addonsView.sourceConfigRestartRequired || addonsView.sourceConfigWarnings.length > 0
                    Label {
                        objectName: "debridSourceConfigRestartNotice"
                        Layout.fillWidth: true
                        visible: addonsView.sourceConfigRestartRequired
                        text: qsTr("Configuration saved. Restart peerpolisd to apply the new [source] policy and limits.")
                        color: Theme.statusWarning
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    Repeater {
                        model: addonsView.sourceConfigWarnings
                        delegate: Label {
                            required property var modelData
                            Layout.fillWidth: true
                            text: String(modelData)
                            color: Theme.textMuted
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported
                    spacing: Theme.spaceSm
                    Label { text: qsTr("Concurrent fills:"); color: Theme.textSecondary; font.pixelSize: Theme.fontSm }
                    ComboBox {
                        objectName: "debridSourceConcurrencySpin"
                        implicitWidth: 80
                        model: [1, 2, 3, 4]
                        currentIndex: Math.max(0, Math.min(3, addonsView.sourceConcurrency - 1))
                        Accessible.name: qsTr("Maximum concurrent source fills")
                        onActivated: function(idx) { addonsView.setSourceConcurrency(model[idx]) }
                        HoverToolTip { text: qsTr("Bounds simultaneous provider-linked fills (1 to 4)") }
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs
                    visible: addonsView.sourceSupported
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Torrent metadata folder (optional):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontSm
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        TextField {
                            objectName: "debridSourceMetainfoDirField"
                            Layout.fillWidth: true
                            text: addonsView.sourceMetainfoDir
                            placeholderText: qsTr("Folder with <info_hash>.torrent files")
                            color: Theme.textPrimary
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            Accessible.name: qsTr("Torrent metadata folder")
                            onTextEdited: addonsView.sourceMetainfoDir = text
                        }
                        Button {
                            objectName: "debridSourceMetainfoDirBrowse"
                            text: qsTr("Browse…")
                            Accessible.name: qsTr("Choose torrent metadata folder")
                            onClicked: sourceMetainfoFolderDialog.open()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Choose the folder that holds torrent metadata files") }
                        }
                        Button {
                            objectName: "debridSourceMetainfoDirSave"
                            text: qsTr("Save")
                            Accessible.name: qsTr("Save torrent metadata folder")
                            Accessible.description: qsTr("Stores this folder in peerpolisd; fills without verified metadata look for <info_hash>.torrent files here")
                            onClicked: addonsView.saveSourceMetainfoDir(addonsView.sourceMetainfoDir)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                            contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Save this folder for fills that arrive without metadata") }
                        }
                        Button {
                            objectName: "debridSourceMetainfoDirClear"
                            text: qsTr("Clear")
                            visible: addonsView.sourceMetainfoDir.length > 0
                            Accessible.name: qsTr("Clear torrent metadata folder")
                            Accessible.description: qsTr("Removes the saved folder path from peerpolisd; the .torrent files on disk are kept")
                            onClicked: {
                                addonsView.sourceMetainfoDir = ""
                                addonsView.saveSourceMetainfoDir("")
                            }
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Clear the saved folder path; files on disk are kept") }
                        }
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("When a source request or fill has no verified torrent metadata, this client looks for <info_hash>.torrent here and hands its bytes to peerpolisd over loopback. The folder path never leaves this device.")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                    }
                    FolderDialog {
                        id: sourceMetainfoFolderDialog
                        title: qsTr("Choose torrent metadata folder")
                        onAccepted: {
                            addonsView.sourceMetainfoDir = coreBridge.toLocalPath(selectedFolder)
                            addonsView.saveSourceMetainfoDir(addonsView.sourceMetainfoDir)
                        }
                    }
                }

                ColumnLayout {
                    objectName: "debridSourceIndexerLookupCard"
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs
                    visible: addonsView.sourceSupported

                    Switch {
                        objectName: "debridSourceIndexerLookupSwitch"
                        enabled: addonsView.sourceIndexerLookupAvailable
                        checked: addonsView.sourceIndexerLookup
                        text: checked ? qsTr("Look up missing metainfo on configured indexers") : qsTr("Keep metainfo lookup local")
                        Accessible.name: qsTr("Look up missing source metainfo on configured Torznab indexers")
                        Accessible.description: qsTr("When enabled, the requested info hash is sent to the Torznab indexers you configured so the client can find the matching .torrent; local metadata files and the cache never leave this device.")
                        onToggled: addonsView.setSourceIndexerLookup(checked)
                        contentItem: Label {
                            text: parent.text
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            leftPadding: parent.indicator.width + parent.spacing
                            verticalAlignment: Text.AlignVCenter
                        }
                        HoverToolTip { text: qsTr("Bounded hash lookup on the Torznab indexers you configured; the hash leaves this device") }
                    }
                    Label {
                        objectName: "debridSourceIndexerLookupPrivacy"
                        Layout.fillWidth: true
                        text: qsTr("When enabled, the requested info hash is sent to your configured Torznab indexers (with their saved API keys) so the client can find the matching .torrent. For a source request you start, the selected release title is sent only to the indexer that returned that candidate. Local metadata files and the client cache never leave this device.")
                        color: Theme.textMuted
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                    }
                    Label {
                        objectName: "debridSourceIndexerLookupUnavailable"
                        Layout.fillWidth: true
                        visible: !addonsView.sourceIndexerLookupAvailable
                        text: qsTr("Add and enable a Torznab indexer to use this lookup.")
                        color: Theme.statusWarning
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                    }
                }

                ColumnLayout {
                    objectName: "debridSourceDiscoveryCard"
                    Layout.fillWidth: true
                    spacing: Theme.spaceXs
                    visible: addonsView.sourceSupported

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Signed discovery (Core M18.3)")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Global discovery is opt-in and default off. Advertisements carry only your peer ID, UserID and public addresses plus capability flags — never provider, account or budget data.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Switch {
                            objectName: "debridSourceDiscoverGlobalSwitch"
                            enabled: addonsView.sourceDiscoveryEditable
                            checked: addonsView.sourceDiscoverGlobal
                            text: qsTr("Find source peers globally")
                            onToggled: addonsView.setSourceDiscovery(checked, addonsView.sourceAdvertiseGlobal)
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing }
                            HoverToolTip { text: qsTr("Subscribes to the public source-advertisement topic; your IP is visible to other participants") }
                        }
                        Item { Layout.fillWidth: true }
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Switch {
                            objectName: "debridSourceAdvertiseGlobalSwitch"
                            enabled: addonsView.sourceDiscoveryEditable && addonsView.sourceRoleEnabled
                            checked: addonsView.sourceAdvertiseGlobal
                            text: qsTr("Advertise this peer as a source")
                            onToggled: addonsView.setSourceDiscovery(addonsView.sourceDiscoverGlobal, checked)
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontSm; leftPadding: parent.indicator.width + parent.spacing }
                            HoverToolTip { text: qsTr("Publishes your source-peer role publicly; no provider or account data is included") }
                        }
                        Item { Layout.fillWidth: true }
                    }
                    Label {
                        Layout.fillWidth: true
                        Layout.topMargin: Theme.spaceSm
                        text: qsTr("Group-scoped discovery")
                        color: Theme.textPrimary
                        font.pixelSize: Theme.fontSm
                        font.bold: true
                    }
                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Private discovery inside the groups you choose: the topic is derived from each group's current key, so only current members can see the advertisements. This is independent of the global switches above. Announce also joins the group's topic, so an announcing peer can receive advertisements while it announces.")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        wrapMode: Text.Wrap
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Label {
                            id: debridSourceGroupSummary
                            objectName: "debridSourceGroupSummary"
                            property bool hintStateBearing: true
                            readonly property string stateHint: qsTr("Group discovery is separate from the global switches: the summary shows which joined groups are used for private discovery and announcements")
                            readonly property string stateName: addonsView.sourceGroupSummaryText
                            Layout.fillWidth: true
                            text: addonsView.sourceGroupSummaryText
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontXs
                            wrapMode: Text.Wrap
                            HoverToolTip { text: qsTr("Shows which joined groups are used for private discovery and announcements") }
                            Accessible.role: Accessible.StaticText
                            Accessible.name: debridSourceGroupSummary.stateName
                            Accessible.description: debridSourceGroupSummary.stateHint
                        }
                        Button {
                            objectName: "debridSourceGroupManageButton"
                            text: qsTr("Choose groups…")
                            enabled: addonsView.sourceGroupDiscoveryAvailable && !addonsView.sourceDiscoveryBusy
                            onClicked: addonsView.openGroupDiscovery()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                            contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            Accessible.name: qsTr("Choose the groups used for group-scoped discovery")
                            Accessible.description: qsTr("Opens the joined-group selector with separate Discover and Announce toggles for each group.")
                            HoverToolTip { text: qsTr("Choose which joined groups discover and announce inside the group") }
                        }
                    }
                    Label {
                        id: debridSourceGroupSupportNotice
                        objectName: "debridSourceGroupSupportNotice"
                        property bool hintStateBearing: true
                        readonly property string stateHint: addonsView.sourceGroupSupportNoticeText
                        readonly property string stateName: addonsView.sourceGroupSupportNoticeText.length > 0
                            ? qsTr("Group discovery availability notice")
                            : qsTr("Group discovery is available")
                        Layout.fillWidth: true
                        visible: addonsView.sourceGroupSupportNoticeText.length > 0
                        text: addonsView.sourceGroupSupportNoticeText
                        color: Theme.statusWarning
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                        textFormat: Text.PlainText
                        HoverToolTip { text: qsTr("Why group-scoped discovery is disabled or read-only right now") }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: debridSourceGroupSupportNotice.stateName
                        Accessible.description: debridSourceGroupSupportNotice.stateHint
                    }
                    Label {
                        id: debridSourceGroupRuntimeSummary
                        objectName: "debridSourceGroupRuntimeSummary"
                        property bool hintStateBearing: true
                        readonly property string stateHint: qsTr("Runtime discovery channel state reported by peerpolisd for the applied group selection; while offline the last known counts are marked")
                        readonly property string stateName: addonsView.sourceGroupRuntimeSummaryText
                        Layout.fillWidth: true
                        visible: addonsView.sourceGroupRuntimeSummaryText.length > 0
                        text: addonsView.sourceGroupRuntimeSummaryText
                        color: addonsView.sourceGroupChannelNeedsAttentionCount > 0
                            ? Theme.statusWarning : Theme.textSecondary
                        font.pixelSize: 10
                        wrapMode: Text.Wrap
                        textFormat: Text.PlainText
                        HoverToolTip { text: qsTr("Active and needs-attention discovery channels reported by peerpolisd") }
                        Accessible.role: Accessible.StaticText
                        Accessible.name: stateName
                        Accessible.description: stateHint
                    }
                    Repeater {
                        model: addonsView.sourceGroupWarnings
                        delegate: Label {
                            required property var modelData
                            Layout.fillWidth: true
                            text: String(modelData)
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                    }

                    Repeater {
                        model: addonsView.sourceDiscoveryWarnings
                        delegate: Label {
                            required property var modelData
                            Layout.fillWidth: true
                            text: String(modelData)
                            color: Theme.statusWarning
                            font.pixelSize: 10
                            wrapMode: Text.Wrap
                        }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: qsTr("Discovered source peers (verified, unexpired):")
                        color: Theme.textSecondary
                        font.pixelSize: Theme.fontXs
                        visible: addonsView.sourceDiscoveredPeers.length > 0
                    }
                    Repeater {
                        model: addonsView.sourceDiscoveredPeers
                        delegate: RowLayout {
                            required property var modelData
                            required property int index
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm
                            Label {
                                Layout.fillWidth: true
                                text: (modelData.user_id ? String(modelData.user_id) : String(modelData.peer_id)) +
                                      " • " + String(modelData.scope || "")
                                color: Theme.textPrimary
                                font.pixelSize: 10
                                elide: Text.ElideMiddle
                                textFormat: Text.PlainText
                            }
                            Button {
                                objectName: "debridSourceDiscoveredAdd_" + index
                                text: qsTr("Trust")
                                Accessible.name: qsTr("Add this discovered peer to the source list")
                                Accessible.description: qsTr("Adds this verified peer to your manual source-peer list; requests are sent only when you ask")
                                onClicked: addonsView.addDiscoveredPeer(modelData)
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                                HoverToolTip { text: qsTr("Add this verified peer to your source list") }
                            }
                        }
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Button {
                            objectName: "debridSourceGrantCreateButton"
                            text: qsTr("Create grant")
                            Accessible.name: qsTr("Create an out-of-band source-peer grant")
                            onClicked: addonsView.createSourceGrant()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("A signed grant you can share out of band; the receiver can verify and trust this peer") }
                        }
                        TextField {
                            objectName: "debridSourceGrantField"
                            Layout.fillWidth: true
                            readOnly: true
                            text: addonsView.sourceGrantText
                            placeholderText: qsTr("Signed grant appears here")
                            color: Theme.textPrimary
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            Accessible.name: qsTr("Signed source-peer grant")
                        }
                        Button {
                            objectName: "debridSourceGrantCopyButton"
                            text: qsTr("Copy")
                            enabled: addonsView.sourceGrantText.length > 0
                            Accessible.name: qsTr("Copy the signed source-peer grant")
                            Accessible.description: qsTr("Copies the grant to the clipboard; anyone holding it can trust this peer, so share it only with people you trust")
                            onClicked: coreBridge.copyToClipboard(addonsView.sourceGrantText)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgElevated; border.color: Theme.borderSubtle }
                            contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Copy the signed grant; share it only with trusted peers") }
                        }
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        TextField {
                            objectName: "debridSourceGrantImportField"
                            Layout.fillWidth: true
                            text: addonsView.sourceGrantImportText
                            placeholderText: qsTr("Paste a source-peer grant")
                            color: Theme.textPrimary
                            onTextEdited: addonsView.sourceGrantImportText = text
                            background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                            Accessible.name: qsTr("Source-peer grant to import")
                            Accessible.description: qsTr("The pasted grant is verified before the peer is trusted; invalid or expired grants are rejected")
                        }
                        Button {
                            objectName: "debridSourceGrantImportButton"
                            text: qsTr("Import")
                            Accessible.name: qsTr("Verify and import the source-peer grant")
                            Accessible.description: qsTr("Checks the grant signature, then adds that peer to the discovered list; invalid or expired grants are rejected")
                            onClicked: addonsView.importSourceGrant()
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.accent }
                            contentItem: Label { text: parent.text; color: Theme.bgCanvas; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                            HoverToolTip { text: qsTr("Verify the pasted grant and trust that source peer") }
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Providers allowed to serve fills (per-account opt-in):")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    visible: addonsView.sourceSupported
                }

                Repeater {
                    model: addonsView.sourceProviders
                    delegate: RowLayout {
                        required property var modelData
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Label {
                            Layout.fillWidth: true
                            text: (modelData.name ? modelData.name : modelData.id) + (modelData.enabled ? "" : qsTr(" (disabled)"))
                            color: modelData.enabled ? Theme.textPrimary : Theme.textMuted
                            font.pixelSize: Theme.fontSm
                            elide: Text.ElideRight
                        }
                        Switch {
                            objectName: "debridSourceServeToggle_" + (modelData.id ? modelData.id : "")
                            enabled: !!modelData.enabled && !!modelData.token_set
                            checked: !!modelData.source_serve
                            Accessible.name: qsTr("Serve source fills with this provider")
                            onToggled: addonsView.setProviderSourceServe(modelData.id, checked)
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported && addonsView.sourceProviders.length === 0
                    text: qsTr("No Debrid providers configured. Add one above before contributing fills.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                Label {
                    id: debridSourceCounters
                    objectName: "debridSourceCounters"
                    property bool hintStateBearing: true
                    readonly property string stateHint: {
                        if (addonsView.sourceBudgetText().length === 0)
                            return qsTr("Source-fill totals stay blank until peerpolisd reports its status")
                        if (addonsView.sourceStatus && addonsView.sourceStatus.budget_warning)
                            return qsTr("Today's usage is near the daily budget; peerpolisd rejects new fills next")
                        return qsTr("Today's fills counted against the daily budget and fill cap peerpolisd enforces")
                    }
                    readonly property string stateName: {
                        if (addonsView.sourceBudgetText().length === 0)
                            return qsTr("Source-fill usage unavailable")
                        if (addonsView.sourceStatus && addonsView.sourceStatus.budget_warning)
                            return qsTr("Daily source-fill usage is near the budget")
                        return qsTr("Daily source-fill usage: %1").arg(addonsView.sourceBudgetText())
                    }
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported
                    text: addonsView.sourceBudgetText()
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    HoverToolTip {
                        text: debridSourceCounters.stateHint
                        tooltipEnabled: debridSourceCounters.visible
                    }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: debridSourceCounters.stateName
                    Accessible.description: debridSourceCounters.stateHint
                }

                Label {
                    id: debridSourceBudgetWarning
                    objectName: "debridSourceBudgetWarning"
                    property bool hintStateBearing: true
                    readonly property string stateHint: visible
                        ? qsTr("Near the daily budget; peerpolisd rejects new fills once it is reached")
                        : qsTr("Daily source-fill budget is not near its limit")
                    readonly property string stateName: visible
                        ? qsTr("Daily source-fill budget nearly exhausted")
                        : qsTr("Daily source-fill budget within limits")
                    Layout.fillWidth: true
                    visible: !!(addonsView.sourceStatus && addonsView.sourceStatus.budget_warning)
                    text: qsTr("Near the daily source-fill budget: new fills will soon be rejected by peerpolisd.")
                    color: Theme.statusWarning
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    HoverToolTip {
                        text: debridSourceBudgetWarning.stateHint
                        tooltipEnabled: debridSourceBudgetWarning.visible
                    }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: debridSourceBudgetWarning.stateName
                    Accessible.description: debridSourceBudgetWarning.stateHint
                }

                Label {
                    Layout.fillWidth: true
                    text: qsTr("Recent fills (memory only; requester peer IDs are dropped when a fill ends):")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontSm
                    visible: addonsView.sourceSupported
                }

                ColumnLayout {
                    objectName: "debridSourceActivityList"
                    Layout.fillWidth: true
                    spacing: 2
                    visible: addonsView.sourceActivity.length > 0
                    Repeater {
                        model: addonsView.sourceActivity
                        delegate: RowLayout {
                            required property var modelData
                            required property int index
                            Layout.fillWidth: true
                            spacing: Theme.spaceSm
                            Label {
                                text: addonsView.sourceActivityStateText(modelData)
                                color: modelData.state === "failed" ? Theme.statusError : Theme.textPrimary
                                font.pixelSize: 10
                                font.bold: true
                            }
                            Label {
                                Layout.fillWidth: true
                                text: addonsView.sourceActivitySummary(modelData)
                                color: Theme.textSecondary
                                font.pixelSize: 10
                                elide: Text.ElideMiddle
                            }
                            Button {
                                objectName: "debridSourceCopyUserId_" + index
                                visible: !!modelData.requester_user_id
                                text: qsTr("Copy UserID")
                                Accessible.name: qsTr("Copy the verified requester UserID for allowlist management")
                                Accessible.description: qsTr("Copies the verified requester UserID so you can add it to peerpolisd's source allowlist")
                                onClicked: addonsView.copySourceUserId(modelData.requester_user_id)
                                background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                                contentItem: Label { text: parent.text; color: Theme.textPrimary; font.pixelSize: 10; leftPadding: 8; rightPadding: 8 }
                                HoverToolTip { text: qsTr("Copy the verified requester UserID for allowlist management") }
                            }
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    visible: addonsView.sourceSupported && addonsView.sourceActivity.length === 0
                    text: qsTr("No fills served yet.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }

                RowLayout {
                    Layout.fillWidth: true
                    visible: addonsView.sourceActivity.length > 0
                    Button {
                        objectName: "debridSourceClearActivity"
                        text: qsTr("Clear activity")
                        Accessible.name: qsTr("Clear source-fill activity")
                        Accessible.description: qsTr("Removes recent fill rows and requester identifiers from memory; provider and peer settings are unchanged")
                        onClicked: addonsView.clearSourceActivity()
                        background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusError }
                        contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 10; rightPadding: 10 }
                        HoverToolTip { text: qsTr("Remove recent fill rows and requester identifiers from memory") }
                    }
                }

                Label {
                    id: debridSourceBanner
                    objectName: "debridSourceBanner"
                    property bool hintStateBearing: true
                    readonly property string stateHint: text.length > 0
                        ? qsTr("Latest source-peer result; the next action replaces this message")
                        : qsTr("No source-peer result has been reported yet")
                    readonly property string stateName: text.length > 0
                        ? qsTr("Source-peer result available")
                        : qsTr("No source-peer result")
                    Layout.fillWidth: true
                    visible: addonsView.sourceMessage.length > 0
                    text: addonsView.sourceMessage
                    color: Theme.accent
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                    textFormat: Text.PlainText
                    HoverToolTip {
                        text: debridSourceBanner.stateHint
                        tooltipEnabled: debridSourceBanner.visible
                    }
                    Accessible.role: Accessible.StaticText
                    Accessible.name: debridSourceBanner.stateName
                    Accessible.description: debridSourceBanner.stateHint
                }
            }
        }

        // 5. Manual source peers (requester side, UI Milestone 26)
        Rectangle {
            objectName: "sourcePeersCard"
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            implicitHeight: peersCardCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: peersCardCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceSm

                Label {
                    text: qsTr("Source Peers")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }
                Label {
                    Layout.fillWidth: true
                    text: qsTr("Ask peers you trust to fetch a specific torrent with their own Debrid account. Requests are hash-only: no search query is ever sent to the peer. The peer will see your account ID, peer ID, IP address and the requested hash.")
                    color: Theme.textSecondary
                    font.pixelSize: Theme.fontXs
                    wrapMode: Text.Wrap
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm
                    TextField {
                        objectName: "sourcePeerLabelField"
                        Layout.preferredWidth: 140
                        placeholderText: qsTr("Label (optional)")
                        text: addonsView.sourcePeerLabel
                        onTextEdited: addonsView.sourcePeerLabel = text
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        Accessible.name: qsTr("Source peer label")
                    }
                    TextField {
                        objectName: "sourcePeerIdField"
                        Layout.fillWidth: true
                        placeholderText: qsTr("Peer ID (base58btc)")
                        text: addonsView.sourcePeerIdInput
                        onTextEdited: addonsView.sourcePeerIdInput = text
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        Accessible.name: qsTr("Source peer ID")
                        HoverToolTip { text: qsTr("The source peer's libp2p peer ID; the daemon verifies it during the protocol handshake") }
                    }
                    TextField {
                        objectName: "sourcePeerMultiaddrField"
                        Layout.fillWidth: true
                        placeholderText: qsTr("Multiaddr (optional, public)")
                        text: addonsView.sourcePeerMultiaddrInput
                        onTextEdited: addonsView.sourcePeerMultiaddrInput = text
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                        Accessible.name: qsTr("Source peer multiaddr")
                        HoverToolTip { text: qsTr("Optional /ip4|ip6/.../tcp/.../p2p/<peer-id> public address; private and loopback addresses are rejected") }
                    }
                    Button {
                        objectName: "sourcePeerAddButton"
                        text: qsTr("Add")
                        Accessible.name: qsTr("Add source peer")
                        onClicked: addonsView.addSourcePeer()
                        background: Rectangle { radius: Theme.radiusPill; color: addonsView.sourcePeerIdInput.trim().length > 0 ? Theme.accent : Theme.bgSurface; border.color: Theme.borderSubtle }
                        contentItem: Label { text: parent.text; color: addonsView.sourcePeerIdInput.trim().length > 0 ? Theme.bgCanvas : Theme.textMuted; font.pixelSize: Theme.fontXs; leftPadding: 12; rightPadding: 12 }
                        HoverToolTip { text: qsTr("Save this source peer for the request dialog") }
                    }
                }

                Repeater {
                    model: addonsView.sourcePeers
                    delegate: RowLayout {
                        required property var modelData
                        Layout.fillWidth: true
                        spacing: Theme.spaceSm
                        Label {
                            text: modelData.label && String(modelData.label).length > 0 ? String(modelData.label) : qsTr("Source peer")
                            color: Theme.textPrimary
                            font.pixelSize: Theme.fontSm
                            font.bold: true
                        }
                        Label {
                            Layout.fillWidth: true
                            text: String(modelData.peer_id || "")
                            color: Theme.textSecondary
                            font.pixelSize: 10
                            elide: Text.ElideMiddle
                            textFormat: Text.PlainText
                        }
                        Button {
                            objectName: "sourcePeerRemove_" + (modelData.id ? modelData.id : "")
                            text: qsTr("Remove")
                            Accessible.name: qsTr("Remove source peer")
                            Accessible.description: qsTr("Removes this peer from the manual list; existing requests and their transfers keep running")
                            onClicked: addonsView.removeSourcePeer(modelData.id)
                            background: Rectangle { radius: Theme.radiusPill; color: Theme.bgSurface; border.color: Theme.statusError }
                            contentItem: Label { text: parent.text; color: Theme.statusError; font.pixelSize: Theme.fontXs; leftPadding: 8; rightPadding: 8 }
                            HoverToolTip { text: qsTr("Remove this peer from the manual list; existing requests are not affected") }
                        }
                    }
                }

                Label {
                    objectName: "sourcePeersEmpty"
                    Layout.fillWidth: true
                    visible: addonsView.sourcePeers.length === 0
                    text: qsTr("No source peers configured yet.")
                    color: Theme.textMuted
                    font.pixelSize: Theme.fontXs
                }
            }
        }

        // 6. Live Test Query Card
        Rectangle {
            Layout.fillWidth: true
            Layout.leftMargin: Theme.spaceLg
            Layout.rightMargin: Theme.spaceLg
            Layout.bottomMargin: Theme.spaceLg
            implicitHeight: testCol.implicitHeight + Theme.spaceLg * 2
            radius: Theme.radiusMd
            color: Theme.bgElevated
            border.color: Theme.borderSubtle
            border.width: 1

            ColumnLayout {
                id: testCol
                anchors.fill: parent
                anchors.margins: Theme.spaceLg
                spacing: Theme.spaceMd

                Label {
                    text: qsTr("Live Test Query")
                    color: Theme.textPrimary
                    font.pixelSize: Theme.fontLg
                    font.bold: true
                }

                GridLayout {
                    Layout.fillWidth: true
                    columns: addonsView.availableWidth > 720 ? 3 : 1
                    columnSpacing: Theme.spaceSm
                    rowSpacing: Theme.spaceSm

                    TextField {
                        objectName: "addonsTestArtistField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Test artist")
                        text: addonsView.testArtistInput
                        onTextEdited: addonsView.testArtistInput = text
                        placeholderText: qsTr("Artist (e.g. Daft Punk)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    TextField {
                        objectName: "addonsTestTitleField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Test track title")
                        text: addonsView.testTitleInput
                        onTextEdited: addonsView.testTitleInput = text
                        onAccepted: addonsView.runTestQuery()
                        placeholderText: qsTr("Track Title (e.g. Digital Love)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }

                    TextField {
                        objectName: "addonsTestAlbumField"
                        Layout.fillWidth: true
                        Accessible.name: qsTr("Test album")
                        text: addonsView.testAlbumInput
                        onTextEdited: addonsView.testAlbumInput = text
                        placeholderText: qsTr("Album (optional)")
                        placeholderTextColor: Theme.textMuted
                        color: Theme.textPrimary
                        background: Rectangle { radius: Theme.radiusSm; color: Theme.bgSurface; border.color: Theme.borderSubtle }
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Theme.spaceSm

                    BusyIndicator {
                        visible: addonsView.testRunning
                        running: addonsView.testRunning
                        implicitWidth: 20
                        implicitHeight: 20
                    }

                    Item { Layout.fillWidth: true }

                    Button {
                        id: runTestBtn
                        objectName: "addonsRunTestButton"
                        enabled: !addonsView.testRunning && (addonsView.testArtistInput.trim().length > 0 || addonsView.testTitleInput.trim().length > 0)
                        text: qsTr("Run Test Query")
                        Accessible.description: qsTr("Sends these fields to every enabled provider as a search query; results are shown here and nothing is saved")
                        onClicked: addonsView.runTestQuery()
                        background: Rectangle { radius: Theme.radiusPill; color: runTestBtn.enabled ? (runTestBtn.hovered ? Theme.accentHover : Theme.accent) : Theme.bgSurface }
                        contentItem: Label { text: runTestBtn.text; color: runTestBtn.enabled ? Theme.bgCanvas : Theme.textMuted; font.bold: true; font.pixelSize: Theme.fontXs; leftPadding: Theme.spaceMd; rightPadding: Theme.spaceMd }
                        HoverToolTip { text: qsTr("Query every enabled provider with these fields; nothing is saved") }
                    }
                }

                Repeater {
                    model: addonsView.testResults

                    delegate: Rectangle {
                        id: resCard
                        required property var modelData
                        readonly property var cands: modelData && modelData.candidates ? modelData.candidates : []

                        Layout.fillWidth: true
                        implicitHeight: resCol.implicitHeight + Theme.spaceSm * 2
                        radius: Theme.radiusSm
                        color: Theme.bgSurface
                        border.color: (resCard.modelData && resCard.modelData.error) ? Theme.statusError : Theme.borderSubtle

                        ColumnLayout {
                            id: resCol
                            anchors.fill: parent
                            anchors.margins: Theme.spaceSm
                            spacing: 4

                            RowLayout {
                                Layout.fillWidth: true

                                Label {
                                    Layout.fillWidth: true
                                    text: (resCard.modelData.provider_name ? resCard.modelData.provider_name : "")
                                        + " (" + addonsView.kindLabel(resCard.modelData.provider_kind) + ")"
                                    color: Theme.textPrimary
                                    font.pixelSize: Theme.fontSm
                                    font.bold: true
                                }

                                Label {
                                    text: qsTr("%1 candidates • %2 ms").arg(resCard.cands.length).arg(resCard.modelData.duration_ms ? resCard.modelData.duration_ms : 0)
                                    color: Theme.textMuted
                                    font.pixelSize: Theme.fontXs
                                }
                            }

                            Label {
                                visible: !!(resCard.modelData && resCard.modelData.error)
                                Layout.fillWidth: true
                                text: resCard.modelData && resCard.modelData.error ? resCard.modelData.error : ""
                                color: Theme.statusError
                                font.pixelSize: Theme.fontXs
                                wrapMode: Text.Wrap
                            }

                            Repeater {
                                model: Math.min(5, resCard.cands.length)
                                delegate: Label {
                                    required property int index
                                    readonly property var c: resCard.cands[index]
                                    Layout.fillWidth: true
                                    text: "• " + (c.release_title ? c.release_title : c.info_hash)
                                        + (c.codec ? " [" + c.codec + "]" : "")
                                        + " • " + (c.seeders ? c.seeders : 0) + " seeds"
                                    color: Theme.textSecondary
                                    font.pixelSize: Theme.fontXs
                                    elide: Text.ElideRight
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    DebridSourceConfigDialog {
        id: sourceConfigDialogHandle
        onSaveRequested: function(config) { addonsView.saveSourceConfig(config) }
    }

    GroupDiscoveryDialog {
        id: groupDiscoveryDialogHandle
        roleEnabled: addonsView.sourceRoleEnabled
        busy: addonsView.sourceDiscoveryBusy && addonsView.sourceDiscoverySaveSource === "groups"
        refreshBusy: addonsView.reqSourceGroupOptionsId.length > 0
        onRefreshRequested: addonsView.refreshSourceGroupOptions()
        onSaveRequested: function(discoverIds, advertiseIds) {
            addonsView.saveDiscoveryGroups(discoverIds, advertiseIds)
        }
        onOpenGroupsRequested: {
            addonsView.pendingGroupDialogOpen = false
            addonsView.openGroupsRequested()
        }
        onPanelClosed: addonsView.pendingGroupDialogOpen = false
    }

    ArchiveDialog {
        id: archiveDialog
        objectName: "addonsArchiveDialog"
    }

    PlaylistImportDialog {
        id: youtubePlaylistImportDialog
        objectName: "addonsPlaylistImportDialog"
        bridgeAvailable: addonsView.hasBridge && coreBridge.coreConnected
        fileSourceAllowed: false
        youtubeImportSupported: addonsView.youtubePlaylistImportSupported
        youtubeImportMessage: addonsView.youtubePlaylistImportMessage
        onYoutubePreviewRequested: function(source, cursor, limit) {
            addonsView.requestYouTubePlaylistPreview(source, cursor, limit)
        }
        onCommitRequested: addonsView.requestYouTubePlaylistCommit()
    }


}
